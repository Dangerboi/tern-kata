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
	// Going to the lead writes nothing, but the Crunch card offers a read-only connection only the preview.
	CrunchCardGo,
	AbandonRunAction, RunJobNowAction, ConfigSetUp,
}

// cardSubmits send the write of a Popup card. Only an Action in writingActions opens the card, so on a read-only connection none
// opens; one opened before the daemon's answer arrived shows kata's refusal on submit.
var cardSubmits = []Action{
	AgentCardForgetConfirm, AgentMessageSend, AgentMessageReplace, AgentQuickReplyOne, AgentQuickReplyTwo, AgentQuickReplyThree, CloseSave,
	CloseQuick, DatesSubmit, DeleteSubmit, FieldSubmit, JobSave, JobOverwrite, BackfillCreate, BackfillLatest, MoveProjectSend,
	MoveProjectSingle, ProjectSubmit, RecurrenceSave, RecurrenceStopConfirm, TokenSubmit, RevokeConfirm, SaveDraftAction, SendReplyAnyway,
	CreateAnyway, OverwriteDraft, FederationNameSave, FederationAdoptConfirm, RunFederationEnroll, RunFederationLeave,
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
	OpenFederationDetail, ToggleFederationArchive, ToggleFederationLocal, CancelFederationLeave, FederationLeaveDismiss,
	StartFederationBrowse, FederationChoose, FederationChoiceBack, FederationBrowseBack, FederationPreviewBack,
	FederationAdoptCancel, NameFederationEnroll, FederationNameCancel, RevealFederationJoin,
	FederationRecoveryBack, MoveProjectChoose, MoveProjectBack, MoveProjectClose, ProjectCancel, OpenPicker, ShowMenu, OpenProjects, OpenInbox,
	ClosePicker, PickCollection, RecurrenceCancel, RecurrenceStop, RecurrenceStopKeep, TurnOnEmbeddingsDecline, EmbeddingsCardClose,
	RestartDaemonDecline, TokenCancel, RevokeCancel, DeclineNoticeRestartAction, SaveViewForm, CancelViewForm, EditViewAction, AskDeleteView,
	ConfirmDeleteViewAction, KeepViewAction, OpenWorkerCard, WorkerSave, WorkerCancel, WorkerRestartIdle, WorkerRestartNow, WorkerLeave,
	WorkerEdit, WorkerSupervision, WorkerOffIdle, WorkerOffNow, WorkerOffCancel, WorkflowStepAdd, WorkflowStepRemove, WorkflowStepMoveUp,
	WorkflowStepMoveDown, OpenCrunchCard, CrunchNewRun, CrunchNextRun, CrunchCardCancel, CrunchCardPreview, CrunchCardComplete, CrunchCardStopKeep,
	ShowCrunchPage, CrunchNextChoice, CrunchPreviousChoice, CrunchOwnCancel,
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

func TestTheCapabilityAnswerSetsReadOnlyAndAFailedReadKeepsIt(t *testing.T) {
	m := Model{}
	ask := askAccount(&m).(LoadAuthCapabilities)
	m = accountCapabilities(m, AuthCapabilitiesLoaded{Request: ask.Request, Account: true, ReadOnly: true})
	if !m.ReadOnly {
		t.Fatal("a read-only answer was not taken")
	}
	ask = askAccount(&m).(LoadAuthCapabilities)
	if m = accountCapabilities(m, AuthCapabilitiesLoaded{Request: ask.Request, Account: true, Err: ErrDisconnected}); !m.ReadOnly {
		t.Error("a failed read turned the writes back on")
	}
}

func TestAReadOnlyPaneAsksForNoReconcile(t *testing.T) {
	m := Model{ReadOnly: true, PaneBlock: "9"}
	if _, cmds := daemonUIDRead(m, DaemonUIDRead{UID: "d"}); len(cmds) != 0 {
		t.Errorf("cmds %#v", cmds)
	}
}

func TestAReadOnlyPaneAsksAgainAtEachReconnect(t *testing.T) {
	m := Model{}
	ask := askAccount(&m).(LoadAuthCapabilities)
	m = accountCapabilities(m, AuthCapabilitiesLoaded{Request: ask.Request, Account: true, ReadOnly: true})
	if cmds := reaskAccount(&m); len(cmds) != 1 {
		t.Fatalf("read-only: cmds %#v, want the account asked again", cmds)
	} else {
		ask = cmds[0].(LoadAuthCapabilities)
	}
	m = accountCapabilities(m, AuthCapabilitiesLoaded{Request: ask.Request, Account: true})
	if m.ReadOnly || len(reaskAccount(&m)) != 0 {
		t.Errorf("writable again: ReadOnly %v, or the account is still asked", m.ReadOnly)
	}
}

func TestAReadOnlyDisconnectedPaneSaysItIsReadOnly(t *testing.T) {
	m := Model{ReadOnly: true, Issues: []Issue{{UID: "a"}}}
	m.Stale = true
	if got, _, _, ok := movable(m, "a"); ok || got.Notice != ReadOnlyRefusal {
		t.Errorf("move: %q", got.Notice)
	}
	if got, _ := sweepAgents(m); got.Notice != ReadOnlyRefusal {
		t.Errorf("sweep: %q", got.Notice)
	}
	if got, _ := m.sendQuickCreate(QuickIssue{Title: "New"}); got.Toast == nil || got.Toast.Text != ReadOnlyRefusal {
		t.Errorf("Quick-create: %+v", got.Toast)
	}
}

func TestAnAutomaticWriteRefusedAsReadOnlySaysNothing(t *testing.T) {
	if got, _ := agentAttentionWritten(Model{}, AgentAttentionWritten{UID: "u", Err: ErrReadOnly}); got.Notice != "" {
		t.Errorf("request: %q", got.Notice)
	}
	if got := agentAddressCleared(Model{}, AgentAddressCleared{UID: "u", Block: "1", Err: ErrReadOnly}); got.Notice != "" {
		t.Errorf("address: %q", got.Notice)
	}
}

func TestTheSearchByMeaningCardAndConfigRefuseTheirWrites(t *testing.T) {
	m := Model{ReadOnly: true}
	if got, cmds := turnOnEmbeddings(m); got.Notice != ReadOnlyRefusal || got.EmbeddingsCard.Open || len(cmds) != 0 {
		t.Errorf("Turn on: notice %q, cmds %#v", got.Notice, cmds)
	}
	asking := m
	asking.EmbeddingsCard = EmbeddingsCardState{Open: true, Asking: true}
	if got, cmds := embeddingsCardKey(asking, KeyMsg{Chord: "y"}); got.EmbeddingsCard.Err == nil || got.EmbeddingsCard.Err.Error() != ReadOnlyRefusal || len(cmds) != 0 {
		t.Errorf("y: card %+v, cmds %#v", got.EmbeddingsCard, cmds)
	}
	config := m
	config.Page = PageConfig
	config.ConfigPage.Files = []ConfigFile{{Key: ConfigEmbeddings, Actions: []ConfigAction{ConfigRestart}}}
	if got, cmds := configClicked(config, ConfigActMsg{Key: ConfigEmbeddings, Action: ConfigRestart}); got.Notice != ReadOnlyRefusal || got.EmbeddingsCard.Open || len(cmds) != 0 {
		t.Errorf("Restart: notice %q, cmds %#v", got.Notice, cmds)
	}
}

func TestACommentOnASelectionAndAPendingActAreRefused(t *testing.T) {
	m := Model{ReadOnly: true, InPlaceBody: true}
	if got, _ := selectionComment(m, SelectionComment{UID: "a", Quote: "q", Note: "n"}); got.Toast == nil || got.Toast.Text != ReadOnlyRefusal || len(got.Drafts) != 0 {
		t.Errorf("selection: toast %+v", got.Toast)
	}
	pending := m
	pending.then = &pendingAct{ref: "work/a", action: CloseIssueAction}
	got, _ := pending.runPendingAct(IssueOpened{Ref: "work/a", Selected: &IssueDetailData{Issue: &Issue{UID: "a"}}}, nil)
	if got.CloseForm.Open || got.Toast == nil || got.Toast.Text != ReadOnlyRefusal {
		t.Errorf("pending close: toast %+v, card open %v", got.Toast, got.CloseForm.Open)
	}
}

// What is held for the daemon is not asked for again while the connection refuses writes.
func TestAReadOnlyPaneRetriesNothingAndReconcilesOnNoLoad(t *testing.T) {
	m := Model{ReadOnly: true, PaneBlock: "9", Daemon: Daemon{Kind: DaemonLocal, UID: "d"}}
	ask := askVersions(&m, 0).(CheckVersions)
	_, cmds := versionsChecked(m, VersionsChecked{Request: ask.Request})
	for _, cmd := range cmds {
		if _, ok := cmd.(ReconcileAgents); ok {
			t.Errorf("a version check asked for %#v", cmd)
		}
	}
	loaded := Model{ReadOnly: true, PaneBlock: "9", agentsPruned: true}
	_, cmds = loaded.withDaemon(Daemon{UID: "d"})
	for _, cmd := range cmds {
		if _, ok := cmd.(ReconcileAgents); ok {
			t.Errorf("a load asked for %#v", cmd)
		}
	}
}

func TestAnAnswerRefusedAsReadOnlyMakesThePaneReadOnly(t *testing.T) {
	raised, _ := agentAttentionWritten(Model{}, AgentAttentionWritten{UID: "u", Err: ErrReadOnly})
	started, _ := teamStarted(Model{}, TeamStarted{IssueRef: "work#a", Err: ErrReadOnly})
	for name, m := range map[string]Model{
		"a request":  raised,
		"an address": agentAddressCleared(Model{}, AgentAddressCleared{UID: "u", Block: "1", Err: ErrReadOnly}),
		"an agent":   agentStarted(Model{}, AgentStarted{IssueRef: "work#a", Err: ErrReadOnly}),
		"a team":     started,
	} {
		if !m.ReadOnly {
			t.Errorf("%s: the Pane stays writable", name)
		}
	}
	if m := agentStarted(Model{}, AgentStarted{IssueRef: "work#a", Err: ErrDisconnected}); m.ReadOnly {
		t.Error("another failure made the Pane read-only")
	}
}

// A daemon run with --insecure-readonly refuses the event stream, so the Pane never sees it open.
func TestADroppedStreamAsksTheAccountNoReadHasAnswered(t *testing.T) {
	asks := func(m Model) int {
		_, cmds := streamLost(m, ErrDisconnected)
		n := 0
		for _, cmd := range cmds {
			if _, ok := cmd.(LoadAuthCapabilities); ok {
				n++
			}
		}
		return n
	}
	unanswered := Model{}
	if got := asks(unanswered); got != 1 {
		t.Errorf("unanswered: %d asks, want 1", got)
	}
	out := Model{}
	askAccount(&out)
	if got := asks(out); got != 0 {
		t.Errorf("one out: %d asks, want none", got)
	}
	answered := Model{}
	ask := askAccount(&answered).(LoadAuthCapabilities)
	answered = accountCapabilities(answered, AuthCapabilitiesLoaded{Request: ask.Request, Account: true, ReadOnly: true})
	if got := asks(answered); got != 0 {
		t.Errorf("answered: %d asks, want none", got)
	}
}
