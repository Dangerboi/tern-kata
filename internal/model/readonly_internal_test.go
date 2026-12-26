package model

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// handlerDecides are the Actions that write for some of what they act on: the handler refuses that part on a read-only connection.
var handlerDecides = []Action{
	AbandonRunAction, RunJobNowAction, ConfigSetUp,
}

// cardSubmits send the write of a Popup card. Only an Action in writingActions opens the card, so on a read-only connection none
// opens; one opened before the daemon's answer arrived shows kata's refusal on submit.
var cardSubmits = []Action{
	AgentCardForgetConfirm, AgentMessageSend, AgentMessageReplace, AgentQuickReplyOne, AgentQuickReplyTwo, AgentQuickReplyThree, CloseSave,
	CloseQuick, DatesSubmit, DeleteSubmit, FieldSubmit, JobSave, JobOverwrite, BackfillCreate, BackfillLatest, MoveProjectSend,
	MoveProjectSingle, ProjectSubmit, RecurrenceSave, RecurrenceStopConfirm, TokenSubmit, RevokeConfirm, SaveDraftAction, SendReplyAnyway,
	CreateAnyway, OverwriteDraft,
}

// readingActions write nothing to kata: they read, move about, or change files and processes of this machine.
var readingActions = []Action{
	OpenAgentCardAction, AgentCardGo, AgentCardBackground, AgentCardInterrupt, AgentCardStop, AgentCardCancel, AgentCardStopConfirm,
	AgentCardStopKeep, AgentCardForgetKeep, AgentMessageCancel, AgentMessageKeep, AgentCardTeamSplit, AgentCardTeamTab,
	AgentCardTeamBackground, AgentCardTeamMore, AgentCardTeamLess, AgentCardTeamWorktree, AgentCardTeamCancel, AgentCardPause,
	AgentCardWorktreeRemove, AgentCardWorktreeRemoveConfirm, AgentCardWorktreeRemoveKeep, OpenAttachmentBesideAction,
	OpenAttachmentSystemAction, SaveAttachmentAction, CopyAttachmentAction, KeepAttachmentAction, AttachmentCopyClose, BackfillCancel,
	ShowCalendar, PickDate, HideCalendar, DateDayBefore, DateDayAfter, DateWeekBefore, DateWeekAfter, DropdownNext, DropdownPrevious,
	DropdownPick, DropdownClose, DropdownEraseQuery, DropdownClearQuery, CloseCancel, NextCommentLink, PrevCommentLink, CreateComplete,
	NewDaemon, EditDaemon, RemoveDaemonAction, DaemonSubmit, DaemonCancel, DaemonRemoveConfirm, DaemonRemoveCancel, DatesCancel, DeleteCancel,
	CycleReplyKind, CancelDraft, DiscardDraft, KeepDraft, ExternalEditorAction, EditorUndo, EditorBackspace, EditorDelete, EditorNewline,
	EditorSelectAll, EditorLeft, EditorRight, EditorUp, EditorDown, EditorHome, EditorEnd, FieldCancel, FieldComplete, FieldNext,
	FieldPrevious, JobNewline, JobCancel, JobTakeNewer, JobDiscard, MoveDown, MoveUp, MoveFirst, MoveLast, PageUp, PageDown, ScrollUp,
	ScrollDown, QuitAction, QuitNowAction, ConfirmQuitAction, StayAction, DrillIn, DrillOut, MenuBack, ToggleDetail, FocusDetail,
	NextActivityTab, PreviousActivityTab, ToggleHelp, CloseHelp, ToggleExpansion, OpenRow, ExpandIssue, CollapseIssue, ToggleAllExpansion,
	ToggleIssueView, ToggleGraphOrder, RetryAction, SelectIssueAction, AgentStatesAction, ShowHeldRunsAction, ShowJobsAction, SearchIssues,
	SearchPage, PageSearchKeep, PageSearchClear, SearchEnter, ToggleSearchMeaning, SearchBack, SearchQuery, DeleteInput, ClearInput,
	CycleStatus, OpenFilterForm, ApplyFilters, CancelFilters, SaveFilterDefault, NextField, PreviousField, NextChoice, PreviousChoice,
	OpenChoice, ResetFilterForm, ClearFilters, InputSpace, ToggleBoard, ShowIssuesPage, ShowBoardPage, ShowJobsPage, ToggleArchivedJobs,
	ReloadJobs, OpenJobParent, FocusJobInspector, JobInspectorBack, PreviousLane, NextLane, OpenLane, SelectParent, ShowRunsPage, ReloadRuns,
	OlderRuns, FilterRunsByJob, CycleRunStatus, ToggleRunsTimeline, MarkRunsSeen, OpenRunIssue, RunsOfJob, ResumeJobAction,
	OpenRunSessionAction, ResumeRunAction, RunInspectorBack, ShowWorkflowsPage, OpenWorkflow, ToggleArchivedWorkflows, ShowAttentionPage,
	OpenAttentionRequest, ReloadAttention, ShowCredentialsPage, RefreshCredentials, LetteredBack, ShowFederationPage, ShowDaemonsPage,
	ShowConfigPage, OpenConfigFile, EditAgentConfig, ConfirmSwitchDocbankAction, KeepDocbankAction, SwitchDaemonAction, RefreshFederation,
	OpenFederationDetail, ToggleFederationArchive, ToggleFederationLocal, RunFederationLeave, CancelFederationLeave, FederationLeaveDismiss,
	StartFederationBrowse, FederationChoose, FederationChoiceBack, FederationBrowseBack, RunFederationEnroll, FederationPreviewBack,
	FederationAdoptConfirm, FederationAdoptCancel, NameFederationEnroll, FederationNameSave, FederationNameCancel, RevealFederationJoin,
	FederationRecoveryBack, MoveProjectChoose, MoveProjectBack, MoveProjectClose, ProjectCancel, OpenPicker, ShowMenu, OpenProjects, OpenInbox,
	ClosePicker, PickCollection, RecurrenceCancel, RecurrenceStop, RecurrenceStopKeep, TurnOnEmbeddingsDecline, EmbeddingsCardClose,
	RestartDaemonDecline, TokenCancel, RevokeCancel, DeclineNoticeRestartAction, SaveViewForm, CancelViewForm, EditViewAction, AskDeleteView,
	ConfirmDeleteViewAction, KeepViewAction, OpenWorkerCard, WorkerSave, WorkerCancel, WorkerRestartIdle, WorkerRestartNow, WorkerLeave,
	WorkerEdit, WorkerSupervision, WorkerOffIdle, WorkerOffNow, WorkerOffCancel, WorkflowStepAdd, WorkflowStepRemove, WorkflowStepMoveUp,
	WorkflowStepMoveDown,
}

// declaredActions reads every Action constant from the package's source, by name.
func declaredActions(t *testing.T) map[string]Action {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	declared := map[string]Action{}
	set := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(set, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			if kind, ok := spec.Type.(*ast.Ident); !ok || kind.Name != "Action" {
				return true
			}
			for i, name := range spec.Names {
				if i >= len(spec.Values) {
					continue
				}
				literal, ok := spec.Values[i].(*ast.BasicLit)
				if !ok {
					t.Errorf("%s: %s is not a string literal, so this test cannot read it", file, name.Name)
					continue
				}
				value, err := strconv.Unquote(literal.Value)
				if err != nil {
					t.Fatal(err)
				}
				declared[name.Name] = Action(value)
			}
			return true
		})
	}
	return declared
}

func TestEveryActionIsDecidedForAReadOnlyConnection(t *testing.T) {
	declared := declaredActions(t)
	if declared["NewIssue"] != NewIssue || declared["ToggleHelp"] != ToggleHelp {
		t.Fatalf("the source scan is broken: it found %d Actions", len(declared))
	}
	for name, action := range declared {
		places := 0
		if writingActions[action] {
			places++
		}
		for _, set := range [][]Action{handlerDecides, cardSubmits, readingActions} {
			if slices.Contains(set, action) {
				places++
			}
		}
		if places != 1 {
			t.Errorf("%s (%q) is in %d of writingActions, handlerDecides, cardSubmits and readingActions; want exactly 1", name, action, places)
		}
	}
}

func TestTheMenuRowsAndTheDaemonNoticeAreRefusedOnAReadOnlyConnection(t *testing.T) {
	m := Model{ReadOnly: true, Cols: 160, Workspace: "/repo", Daemon: Daemon{Kind: DaemonLocal, Version: "0.27.0"}, Versions: Versions{KataCLI: "0.28.0"}}
	for name, kind := range map[string]EntryKind{"New Project": EntryNewProject, "Restore a deleted Issue": EntryRestore} {
		after, cmds := openEntry(m, PickerEntry{Kind: kind}, false)
		if after.ProjectForm.Open || after.FieldForm.Open || after.Notice != ReadOnlyRefusal || len(cmds) != 0 {
			t.Errorf("%s: notice %q, cmds %#v", name, after.Notice, cmds)
		}
	}
	if _, ok := m.NoticeOf(NoticeOldDaemon); !ok {
		t.Fatal("the daemon notice does not hold")
	}
	after, _ := openNotice(m, NoticeOldDaemon)
	if after.Versions.askRestart || after.Notice != ReadOnlyRefusal {
		t.Errorf("daemon restart: asked %v, notice %q", after.Versions.askRestart, after.Notice)
	}
}

func TestTheCapabilityAnswerSetsReadOnlyAndAFailedReadLeavesThePaneWritable(t *testing.T) {
	m := Model{}
	ask := askAccount(&m).(LoadAuthCapabilities)
	m = accountCapabilities(m, AuthCapabilitiesLoaded{Request: ask.Request, Account: true, ReadOnly: true})
	if !m.ReadOnly {
		t.Fatal("a read-only answer was not taken")
	}
	ask = askAccount(&m).(LoadAuthCapabilities)
	if m = accountCapabilities(m, AuthCapabilitiesLoaded{Request: ask.Request, Account: true, ReadOnly: true, Err: ErrDisconnected}); m.ReadOnly {
		t.Error("a failed read left the Pane read-only")
	}
}

func TestAReadOnlyPaneAsksForNoReconcile(t *testing.T) {
	m := Model{ReadOnly: true, PaneBlock: "9"}
	if _, cmds := daemonUIDRead(m, DaemonUIDRead{UID: "d"}); len(cmds) != 0 {
		t.Errorf("cmds %#v", cmds)
	}
}
