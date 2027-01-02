package model

import "strings"

type Action string

const (
	MoveDown                   Action = "down"
	MoveUp                     Action = "up"
	MoveFirst                  Action = "first"
	MoveLast                   Action = "last"
	PageUp                     Action = "page-up"
	PageDown                   Action = "page-down"
	ScrollUp                   Action = "scroll-up"
	ScrollDown                 Action = "scroll-down"
	QuitAction                 Action = "quit"
	QuitNowAction              Action = "quit-now"
	ConfirmQuitAction          Action = "confirm-quit"
	StayAction                 Action = "stay"
	DrillIn                    Action = "drill-in"
	DrillOut                   Action = "drill-out"
	MenuBack                   Action = "menu-back"
	ToggleDetail               Action = "toggle-detail"
	FocusDetail                Action = "focus-detail"
	NextActivityTab            Action = "next-activity-tab"
	PreviousActivityTab        Action = "previous-activity-tab"
	ToggleHelp                 Action = "help"
	CloseHelp                  Action = "close-help"
	ToggleExpansion            Action = "toggle-expansion"
	OpenRow                    Action = "open-row"
	ExpandIssue                Action = "expand"
	CollapseIssue              Action = "collapse"
	ToggleAllExpansion         Action = "toggle-all-expansion"
	ToggleIssueView            Action = "toggle-issue-view"
	ToggleGraphOrder           Action = "toggle-graph-order"
	RetryAction                Action = "retry"
	SelectIssueAction          Action = "select-issue"
	AgentStatesAction          Action = "agent-states"
	WrapUpSweepAction          Action = "wrap-up-sweep"
	ShowHeldRunsAction         Action = "show-held-runs"
	ShowJobsAction             Action = "show-jobs"
	SearchIssues               Action = "search"
	SearchPage                 Action = "search-page"
	PageSearchKeep             Action = "page-search-keep"
	PageSearchClear            Action = "page-search-clear"
	SearchEnter                Action = "search-enter"
	ToggleSearchMeaning        Action = "toggle-search-meaning"
	TurnOnSearchMeaning        Action = "turn-on-search-meaning"
	SearchBack                 Action = "search-back"
	SearchQuery                Action = "search-query"
	DeleteInput                Action = "delete-input"
	ClearInput                 Action = "clear-input"
	CycleStatus                Action = "cycle-status"
	OpenFilterForm             Action = "filter-form"
	ApplyFilters               Action = "apply-filters"
	CancelFilters              Action = "cancel-filters"
	SaveFilterDefault          Action = "save-filter-default"
	NextField                  Action = "next-field"
	PreviousField              Action = "previous-field"
	NextChoice                 Action = "next-choice"
	PreviousChoice             Action = "previous-choice"
	OpenChoice                 Action = "open-choice"
	ResetFilterForm            Action = "reset-filter-form"
	ClearFilters               Action = "clear-filters"
	InputSpace                 Action = "input-space"
	ToggleBoard                Action = "toggle-board"
	ShowIssuesPage             Action = "show-issues-page"
	ShowBoardPage              Action = "show-board-page"
	ShowJobsPage               Action = "show-jobs-page"
	ToggleArchivedJobs         Action = "toggle-archived-jobs"
	ReloadJobs                 Action = "reload-jobs"
	OpenJobParent              Action = "open-job-parent"
	FocusJobInspector          Action = "focus-job-inspector"
	JobInspectorBack           Action = "job-inspector-back"
	PreviousLane               Action = "previous-lane"
	NextLane                   Action = "next-lane"
	MoveCardLeft               Action = "move-card-left"
	MoveCardRight              Action = "move-card-right"
	OpenLane                   Action = "open-lane"
	SelectParent               Action = "select-parent"
	ShowRunsPage               Action = "show-runs-page"
	ReloadRuns                 Action = "reload-runs"
	OlderRuns                  Action = "older-runs"
	FilterRunsByJob            Action = "filter-runs-by-job"
	CycleRunStatus             Action = "cycle-run-status"
	ToggleRunsTimeline         Action = "toggle-runs-timeline"
	MarkRunsSeen               Action = "mark-runs-seen"
	OpenRunIssue               Action = "open-run-issue"
	RunsOfJob                  Action = "runs-of-job"
	RunJobNowAction            Action = "run-job-now"
	ResumeJobAction            Action = "resume-job"
	OpenRunSessionAction       Action = "open-run-session"
	ResumeRunAction            Action = "resume-run"
	AbandonRunAction           Action = "abandon-run"
	ReapRunAction              Action = "reap-run"
	RunInspectorBack           Action = "run-inspector-back"
	ShowWorkflowsPage          Action = "show-workflows-page"
	OpenWorkflow               Action = "open-workflow"
	NewWorkflow                Action = "new-workflow"
	EditWorkflow               Action = "edit-workflow"
	ArchiveWorkflowAction      Action = "archive-workflow"
	RestoreWorkflowAction      Action = "restore-workflow"
	ToggleArchivedWorkflows    Action = "toggle-archived-workflows"
	ShowAttentionPage          Action = "show-attention-page"
	OpenAttentionRequest       Action = "open-attention-request"
	ClearAttentionRequest      Action = "clear-attention-request"
	ReloadAttention            Action = "reload-attention"
	ShowCredentialsPage        Action = "show-credentials-page"
	RefreshCredentials         Action = "refresh-credentials" //nolint:gosec // G101: an action name, not a credential
	LetteredBack               Action = "lettered-back"
	ShowFederationPage         Action = "show-federation-page"
	ShowDaemonsPage            Action = "show-daemons-page"
	ShowConfigPage             Action = "show-config-page"
	OpenConfigFile             Action = "open-config-file"
	EditAgentConfig            Action = "edit-agent-config"
	ConfigSetUp                Action = "config-set-up"
	ConfirmSwitchDocbankAction Action = "confirm-switch-docbank"
	KeepDocbankAction          Action = "keep-docbank"
	SwitchDaemonAction         Action = "switch-daemon"
	RefreshFederation          Action = "refresh-federation"
	OpenFederationDetail       Action = "open-federation-detail"
	StartFederationLeave       Action = "start-federation-leave"
	ToggleFederationArchive    Action = "toggle-federation-archive"
	ToggleFederationLocal      Action = "toggle-federation-local-only"
	RunFederationLeave         Action = "run-federation-leave"
	CancelFederationLeave      Action = "cancel-federation-leave"
	FederationLeaveDismiss     Action = "dismiss-federation-leave"
	StartFederationEnroll      Action = "start-federation-enroll"
	StartFederationBrowse      Action = "start-federation-browse"
	FederationChoose           Action = "federation-choose"
	FederationChoiceBack       Action = "federation-choice-back"
	FederationBrowseBack       Action = "federation-browse-back"
	RunFederationEnroll        Action = "run-federation-enroll"
	FederationPreviewBack      Action = "federation-preview-back"
	FederationAdoptConfirm     Action = "federation-adopt-confirm"
	FederationAdoptCancel      Action = "federation-adopt-cancel"
	NameFederationSpoke        Action = "name-federation-spoke"
	NameFederationEnroll       Action = "name-federation-enroll"
	FederationNameSave         Action = "federation-name-save"
	FederationNameCancel       Action = "federation-name-cancel"
	RevealFederationJoin       Action = "reveal-federation-join"
	FederationRecoveryBack     Action = "federation-recovery-back"
)

// Binding is one chord in one mode, as the lookup, the footer and the help sheet read it. A binding of
// a main-surface action carries its entry; a Popup card's binding has none, the card handles its keys.
type Binding struct {
	Chord        string
	Key          string
	Action       Action
	Help         string
	Mode         Mode
	ShowInFooter bool
	// twin marks a card binding on a ctrl+ chord that the headless Tern delivers as meta+ too; buildKeymap adds that row.
	twin  bool
	entry *actionEntry
}

func withHeadlessTwins(rows []Binding) []Binding {
	out := make([]Binding, 0, len(rows)*2)
	for _, b := range rows {
		twin := b.twin
		b.twin = false
		out = append(out, b)
		if twin {
			chord := "meta+" + strings.TrimPrefix(b.Chord, "ctrl+")
			out = append(out, Binding{Chord: chord, Key: chord, Action: b.Action, Help: b.Help + headlessNote, Mode: b.Mode})
		}
	}
	return out
}

func CardKeys(mode Mode, action Action) []Binding {
	var keys []Binding
	for _, b := range Keymap {
		if b.Mode == mode && b.Action == action && !b.Headless() {
			keys = append(keys, b)
		}
	}
	return keys
}

// headlessNote ends the help of a chord only the headless Tern delivers; Headless tells such bindings apart.
const headlessNote = " (Tern headless)"

// Headless says the binding is a chord only the headless Tern delivers, which no footer or help sheet shows.
func (b Binding) Headless() bool { return strings.HasSuffix(b.Help, headlessNote) }

type Mode string

const (
	ModeList               Mode = "list"
	ModeHelp               Mode = "help"
	ModeError              Mode = "error"
	ModeDetail             Mode = "detail"
	ModeCollections        Mode = "collections"
	ModeSearch             Mode = "search"
	ModeSearchResults      Mode = "search-results"
	ModePageSearch         Mode = "page-search"
	ModeFilterForm         Mode = "filter-form"
	ModeBoard              Mode = "board"
	ModeLane               Mode = "lane"
	ModeJobs               Mode = "jobs"
	ModeJobInspector       Mode = "job-inspector"
	ModeRuns               Mode = "runs"
	ModeRunInspector       Mode = "run-inspector"
	ModeWorkflows          Mode = "workflows"
	ModeAttention          Mode = "attention"
	ModeCredentials        Mode = "credentials"
	ModeQuit               Mode = "quit"
	ModeFederation         Mode = "federation"
	ModeDaemons            Mode = "daemons"
	ModeConfig             Mode = "config"
	ModeSwitchDocbank      Mode = "switch-docbank"
	ModeFederationLeave    Mode = "federation-leave"
	ModeFederationResult   Mode = "federation-result"
	ModeFederationPick     Mode = "federation-pick"
	ModeFederationBrowse   Mode = "federation-browse"
	ModeFederationPreview  Mode = "federation-preview"
	ModeFederationAdopt    Mode = "federation-adopt"
	ModeFederationName     Mode = "federation-name"
	ModeFederationRecovery Mode = "federation-recovery"
)

// cardBindings are the keys of the Popup cards. Each card's handler reads them by mode; the
// main-surface keys are registered in mainActions.
var cardBindings = []Binding{
	{Chord: "ctrl+o", Key: "ctrl+o", Action: SaveDraftAction, Help: "create Issue", Mode: ModeCreate, twin: true},
	{Chord: "escape", Key: "esc", Action: CancelDraft, Help: "discard?", Mode: ModeCreate},
	{Chord: "ctrl+f", Key: "ctrl+f", Action: CreateAnyway, Help: "create anyway", Mode: ModeCreate, twin: true},
	{Chord: "ctrl+space", Key: "ctrl+space", Action: CreateComplete, Help: "complete label", Mode: ModeCreate, ShowInFooter: true},
	{Chord: "ctrl+d", Key: "ctrl+d", Action: ShowCalendar, Help: "calendar", Mode: ModeCreate, twin: true, ShowInFooter: true},
	{Chord: "ctrl+o", Key: "ctrl+o", Action: SaveDraftAction, Help: "save Draft", Mode: ModeEditor, twin: true},
	{Chord: "ctrl+e", Key: "ctrl+e", Action: ExternalEditorAction, Help: "$VISUAL/$EDITOR", Mode: ModeEditor, twin: true},
	{Chord: "ctrl+r", Key: "ctrl+r", Action: CycleReplyKind, Help: "reply kind", Mode: ModeEditor, twin: true, ShowInFooter: true},
	{Chord: "ctrl+f", Key: "ctrl+f", Action: SendReplyAnyway, Help: "send reply anyway", Mode: ModeEditor, twin: true},
	{Chord: "escape", Key: "esc", Action: CancelDraft, Help: "discard?", Mode: ModeEditor},
	{Chord: "ctrl+z", Key: "ctrl+z", Action: EditorUndo, Help: "undo", Mode: ModeEditor, twin: true, ShowInFooter: true},
	{Chord: "ctrl+o", Key: "ctrl+o", Action: SaveDraftAction, Help: "save workflow", Mode: ModeWorkflowForm, twin: true},
	{Chord: "ctrl+e", Key: "ctrl+e", Action: ExternalEditorAction, Help: "open in editor", Mode: ModeWorkflowForm, twin: true},
	{Chord: "ctrl+n", Key: "ctrl+n", Action: WorkflowStepAdd, Help: "add step", Mode: ModeWorkflowForm, twin: true, ShowInFooter: true},
	{Chord: "ctrl+x", Key: "ctrl+x", Action: WorkflowStepRemove, Help: "remove step", Mode: ModeWorkflowForm, twin: true},
	{Chord: "ctrl+up", Key: "ctrl+up", Action: WorkflowStepMoveUp, Help: "move step up", Mode: ModeWorkflowForm, ShowInFooter: true},
	{Chord: "ctrl+down", Key: "ctrl+down", Action: WorkflowStepMoveDown, Help: "move step down", Mode: ModeWorkflowForm},
	{Chord: "escape", Key: "esc", Action: CancelDraft, Help: "cancel", Mode: ModeWorkflowForm},
	{Chord: "space", Key: "space", Action: InputSpace, Help: "next choice / space", Mode: ModeWorkflowForm},
	{Chord: "y", Key: "y", Action: DiscardDraft, Help: "discard Draft", Mode: ModeDiscard},
	{Chord: "n", Key: "n", Action: KeepDraft, Help: "keep editing", Mode: ModeDiscard},
	{Chord: "escape", Key: "esc", Action: KeepDraft, Help: "keep editing", Mode: ModeDiscard},
	{Chord: "o", Key: "o", Action: OverwriteDraft, Help: "overwrite new version", Mode: ModeConflict},
	{Chord: "d", Key: "d", Action: DiscardDraft, Help: "discard Draft", Mode: ModeConflict},
	{Chord: "backspace", Key: "backspace", Action: EditorBackspace, Help: "delete before caret", Mode: ModeEditor},
	{Chord: "delete", Key: "delete", Action: EditorDelete, Help: "delete after caret", Mode: ModeEditor},
	{Chord: "enter", Key: "enter", Action: EditorNewline, Help: "newline", Mode: ModeEditor},
	{Chord: "left", Key: "left", Action: EditorLeft, Help: "caret left", Mode: ModeEditor},
	{Chord: "right", Key: "right", Action: EditorRight, Help: "caret right", Mode: ModeEditor},
	{Chord: "up", Key: "up", Action: EditorUp, Help: "caret up", Mode: ModeEditor},
	{Chord: "down", Key: "down", Action: EditorDown, Help: "caret down", Mode: ModeEditor},
	{Chord: "home", Key: "home", Action: EditorHome, Help: "line start", Mode: ModeEditor},
	{Chord: "end", Key: "end", Action: EditorEnd, Help: "line end", Mode: ModeEditor},
	{Chord: "shift+left", Key: "shift+left", Action: EditorLeft, Help: "select left", Mode: ModeEditor},
	{Chord: "shift+right", Key: "shift+right", Action: EditorRight, Help: "select right", Mode: ModeEditor},
	{Chord: "shift+up", Key: "shift+up", Action: EditorUp, Help: "select up", Mode: ModeEditor},
	{Chord: "shift+down", Key: "shift+down", Action: EditorDown, Help: "select down", Mode: ModeEditor},
	{Chord: "shift+home", Key: "shift+home", Action: EditorHome, Help: "select to line start", Mode: ModeEditor},
	{Chord: "shift+end", Key: "shift+end", Action: EditorEnd, Help: "select to line end", Mode: ModeEditor},
	{Chord: "ctrl+a", Key: "ctrl+a", Action: EditorSelectAll, Help: "select all", Mode: ModeEditor, twin: true},
	{Chord: "ctrl+o", Key: "ctrl+o", Action: ApplyFilters, Help: "apply filters", Mode: ModeFilterForm},
	{Chord: "ctrl+s", Key: "ctrl+s", Action: ApplyFilters, Help: "apply filters", Mode: ModeFilterForm},
	{Chord: "ctrl+d", Key: "ctrl+d", Action: SaveFilterDefault, Help: "save as default", Mode: ModeFilterForm, twin: true},
	{Chord: "escape", Key: "esc", Action: CancelFilters, Help: "cancel", Mode: ModeFilterForm},
	{Chord: "space", Key: "space", Action: InputSpace, Help: "next choice / space", Mode: ModeFilterForm},
	{Chord: "ctrl+r", Key: "ctrl+r", Action: ResetFilterForm, Help: "reset form", Mode: ModeFilterForm},
	{Chord: "ctrl+o", Key: "ctrl+o", Action: SaveViewForm, Help: "save view", Mode: ModeViewForm, twin: true},
	{Chord: "ctrl+s", Key: "ctrl+s", Action: SaveViewForm, Help: "save view", Mode: ModeViewForm},
	{Chord: "escape", Key: "esc", Action: CancelViewForm, Help: "cancel", Mode: ModeViewForm},
	{Chord: "space", Key: "space", Action: InputSpace, Help: "next choice / space", Mode: ModeViewForm},
	{Chord: "ctrl+o", Key: "ctrl+o", Action: CloseSave, Help: "close", Mode: ModeCloseForm},
	{Chord: "ctrl+d", Key: "ctrl+d", Action: CloseQuick, Help: "quick done", Mode: ModeCloseForm},
	{Chord: "escape", Key: "esc", Action: CloseCancel, Help: "cancel", Mode: ModeCloseForm},
	{Chord: "space", Key: "space", Action: InputSpace, Help: "toggle attachment, or step the Reason choice", Mode: ModeCloseForm},
	{Chord: "enter", Key: "enter", Action: DatesSubmit, Help: "save", Mode: ModeDatesForm},
	{Chord: "ctrl+s", Key: "ctrl+s", Action: DatesSubmit, Help: "save", Mode: ModeDatesForm},
	{Chord: "escape", Key: "esc", Action: DatesCancel, Help: "cancel", Mode: ModeDatesForm},
	{Chord: "left", Key: "←→↑↓", Action: DateDayBefore, Help: "move", Mode: ModeCalendar, ShowInFooter: true},
	{Chord: "right", Key: "→", Action: DateDayAfter, Help: "next day", Mode: ModeCalendar},
	{Chord: "up", Key: "↑", Action: DateWeekBefore, Help: "previous week", Mode: ModeCalendar},
	{Chord: "down", Key: "↓", Action: DateWeekAfter, Help: "next week", Mode: ModeCalendar},
	{Chord: "enter", Key: "enter", Action: PickDate, Help: "pick", Mode: ModeCalendar, ShowInFooter: true},
	{Chord: "escape", Key: "esc", Action: HideCalendar, Help: "close", Mode: ModeCalendar, ShowInFooter: true},
	{Chord: "up", Key: "↑", Action: DropdownPrevious, Help: "previous choice", Mode: ModeDropdown, ShowInFooter: true},
	{Chord: "down", Key: "↓", Action: DropdownNext, Help: "next choice", Mode: ModeDropdown, ShowInFooter: true},
	{Chord: "enter", Key: "enter", Action: DropdownPick, Help: "pick choice", Mode: ModeDropdown, ShowInFooter: true},
	{Chord: "escape", Key: "esc", Action: DropdownClose, Help: "close choices", Mode: ModeDropdown, ShowInFooter: true},
	{Chord: "backspace", Key: "backspace", Action: DropdownEraseQuery, Help: "erase search", Mode: ModeDropdown},
	{Chord: "ctrl+u", Key: "ctrl+u", Action: DropdownClearQuery, Help: "clear search", Mode: ModeDropdown},
	{Chord: "ctrl+d", Key: "ctrl+d", Action: ShowCalendar, Help: "calendar", Mode: ModeDatesForm, twin: true, ShowInFooter: true},
	{Chord: "enter", Key: "enter", Action: DeleteSubmit, Help: "delete", Mode: ModeDeleteForm},
	{Chord: "ctrl+s", Key: "ctrl+s", Action: DeleteSubmit, Help: "delete", Mode: ModeDeleteForm},
	{Chord: "escape", Key: "esc", Action: DeleteCancel, Help: "cancel", Mode: ModeDeleteForm},
	{Chord: "enter", Key: "enter", Action: TokenSubmit, Help: "create token", Mode: ModeTokenForm},
	{Chord: "ctrl+s", Key: "ctrl+s", Action: TokenSubmit, Help: "create token", Mode: ModeTokenForm},
	{Chord: "escape", Key: "esc", Action: TokenCancel, Help: "cancel", Mode: ModeTokenForm},
	{Chord: "space", Key: "space", Action: InputSpace, Help: "next choice / space", Mode: ModeTokenForm},
	{Chord: "enter", Key: "enter", Action: DaemonSubmit, Help: "save daemon", Mode: ModeDaemonForm},
	{Chord: "ctrl+s", Key: "ctrl+s", Action: DaemonSubmit, Help: "save daemon", Mode: ModeDaemonForm},
	{Chord: "escape", Key: "esc", Action: DaemonCancel, Help: "cancel", Mode: ModeDaemonForm},
	{Chord: "space", Key: "space", Action: InputSpace, Help: "next choice / space", Mode: ModeDaemonForm},
	{Chord: "y", Key: "y", Action: DaemonRemoveConfirm, Help: "remove daemon", Mode: ModeDaemonRemove},
	{Chord: "n", Key: "n", Action: DaemonRemoveCancel, Help: "keep daemon", Mode: ModeDaemonRemove},
	{Chord: "escape", Key: "esc", Action: DaemonRemoveCancel, Help: "keep daemon", Mode: ModeDaemonRemove},
	{Chord: "y", Key: "y", Action: RevokeConfirm, Help: "revoke token", Mode: ModeRevokeToken},
	{Chord: "n", Key: "n", Action: RevokeCancel, Help: "keep token", Mode: ModeRevokeToken},
	{Chord: "escape", Key: "esc", Action: RevokeCancel, Help: "keep token", Mode: ModeRevokeToken},
	{Chord: "down", Key: "↓", Action: MoveDown, Help: "next Project", Mode: ModeMoveProject, ShowInFooter: true},
	{Chord: "up", Key: "↑", Action: MoveUp, Help: "previous Project", Mode: ModeMoveProject, ShowInFooter: true},
	{Chord: "j", Key: "j", Action: MoveDown, Help: "next Project (empty filter)", Mode: ModeMoveProject},
	{Chord: "k", Key: "k", Action: MoveUp, Help: "previous Project (empty filter)", Mode: ModeMoveProject},
	{Chord: "home", Key: "home", Action: MoveFirst, Help: "first Project", Mode: ModeMoveProject},
	{Chord: "end", Key: "end", Action: MoveLast, Help: "last Project", Mode: ModeMoveProject},
	{Chord: "enter", Key: "enter", Action: MoveProjectChoose, Help: "preview the move", Mode: ModeMoveProject, ShowInFooter: true},
	{Chord: "escape", Key: "esc", Action: MoveProjectClose, Help: "cancel", Mode: ModeMoveProject},
	{Chord: "enter", Key: "enter", Action: MoveProjectSend, Help: "move", Mode: ModeMoveConfirm},
	{Chord: "o", Key: "o", Action: MoveProjectSingle, Help: "only this Issue", Mode: ModeMoveConfirm, ShowInFooter: true},
	{Chord: "escape", Key: "esc", Action: MoveProjectBack, Help: "other Project", Mode: ModeMoveConfirm},
	{Chord: "down", Key: "↑↓", Action: MoveDown, Help: "agent", Mode: ModeAgentCard, ShowInFooter: true},
	{Chord: "up", Key: "↑", Action: MoveUp, Help: "previous agent", Mode: ModeAgentCard},
	{Chord: "j", Key: "j", Action: MoveDown, Help: "next agent", Mode: ModeAgentCard},
	{Chord: "k", Key: "k", Action: MoveUp, Help: "previous agent", Mode: ModeAgentCard},
	{Chord: "home", Key: "home", Action: MoveFirst, Help: "first agent", Mode: ModeAgentCard},
	{Chord: "end", Key: "end", Action: MoveLast, Help: "last agent", Mode: ModeAgentCard},
	{Chord: "enter", Key: "enter", Action: AgentCardGo, Help: "go to agent", Mode: ModeAgentCard},
	{Chord: "s", Key: "s", Action: AgentCardSplit, Help: "new agent in a split", Mode: ModeAgentCard},
	{Chord: "t", Key: "t", Action: AgentCardTab, Help: "new agent in a tab", Mode: ModeAgentCard},
	{Chord: "g", Key: "g", Action: AgentCardNewBackground, Help: "new agent in the background", Mode: ModeAgentCard},
	{Chord: "shift+s", Key: "⇧S", Action: AgentCardWorktreeSplit, Help: "new agent in a split, in the Issue worktree", Mode: ModeAgentCard},
	{Chord: "shift+t", Key: "⇧T", Action: AgentCardWorktreeTab, Help: "new agent in a tab, in the Issue worktree", Mode: ModeAgentCard},
	{Chord: "shift+g", Key: "⇧G", Action: AgentCardWorktreeBackground, Help: "new agent in the background, in the Issue worktree", Mode: ModeAgentCard},
	{Chord: "shift+w", Key: "⇧W", Action: AgentCardWorktreeRemove, Help: "remove the Issue worktree", Mode: ModeAgentCard},
	{Chord: "c", Key: "c", Action: AgentCardTeam, Help: "start a team", Mode: ModeAgentCard},
	// Crunch card with no run: its text fields take letters, so what starts or previews a run is on ctrl chords.
	{Chord: "ctrl+s", Key: "ctrl+s", Action: CrunchCardSplit, Help: "start in a split", Mode: ModeCrunch, twin: true},
	{Chord: "ctrl+t", Key: "ctrl+t", Action: CrunchCardTab, Help: "start in a tab", Mode: ModeCrunch, twin: true},
	{Chord: "ctrl+g", Key: "ctrl+g", Action: CrunchCardBackground, Help: "start in the background", Mode: ModeCrunch, twin: true},
	{Chord: "ctrl+r", Key: "ctrl+r", Action: CrunchCardPreview, Help: "preview", Mode: ModeCrunch, twin: true},
	{Chord: "ctrl+space", Key: "ctrl+space", Action: CrunchCardComplete, Help: "complete label", Mode: ModeCrunch, twin: true, ShowInFooter: true},
	{Chord: "down", Key: "↓", Action: MoveDown, Help: "next label / scroll the preview", Mode: ModeCrunch},
	{Chord: "up", Key: "↑", Action: MoveUp, Help: "previous label / scroll the preview back", Mode: ModeCrunch},
	{Chord: "space", Key: "space", Action: InputSpace, Help: "next choice / space", Mode: ModeCrunch},
	{Chord: "escape", Key: "esc", Action: CrunchCardCancel, Help: "cancel", Mode: ModeCrunch},
	{Chord: "p", Key: "p", Action: CrunchCardPause, Help: "pause or continue", Mode: ModeCrunchRun},
	{Chord: "s", Key: "s", Action: CrunchCardContinueSplit, Help: "continue in a split", Mode: ModeCrunchRun},
	{Chord: "t", Key: "t", Action: CrunchCardContinueTab, Help: "continue in a tab", Mode: ModeCrunchRun},
	{Chord: "g", Key: "g", Action: CrunchCardContinueBackground, Help: "continue in the background", Mode: ModeCrunchRun},
	{Chord: "x", Key: "x", Action: CrunchCardStop, Help: "stop the run", Mode: ModeCrunchRun},
	{Chord: "enter", Key: "enter", Action: CrunchCardGo, Help: "go to the lead", Mode: ModeCrunchRun},
	{Chord: "j", Key: "j", Action: MoveDown, Help: "move down", Mode: ModeCrunchRun},
	{Chord: "down", Key: "↓", Action: MoveDown, Help: "move down", Mode: ModeCrunchRun},
	{Chord: "k", Key: "k", Action: MoveUp, Help: "move up", Mode: ModeCrunchRun},
	{Chord: "up", Key: "↑", Action: MoveUp, Help: "move up", Mode: ModeCrunchRun},
	{Chord: "escape", Key: "esc", Action: CrunchCardCancel, Help: "close", Mode: ModeCrunchRun},
	{Chord: "y", Key: "y", Action: CrunchCardStopConfirm, Help: "stop the run", Mode: ModeCrunchStop},
	{Chord: "n", Key: "n", Action: CrunchCardStopKeep, Help: "keep running", Mode: ModeCrunchStop},
	{Chord: "escape", Key: "esc", Action: CrunchCardStopKeep, Help: "keep running", Mode: ModeCrunchStop},
	{Chord: "p", Key: "p", Action: AgentCardPause, Help: "pause or resume the team", Mode: ModeAgentCard},
	{Chord: "b", Key: "b", Action: AgentCardBackground, Help: "send to background", Mode: ModeAgentCard},
	{Chord: "m", Key: "m", Action: AgentCardMessage, Help: "message agent", Mode: ModeAgentCard},
	{Chord: "i", Key: "i", Action: AgentCardInterrupt, Help: "interrupt", Mode: ModeAgentCard},
	{Chord: "x", Key: "x", Action: AgentCardStop, Help: "stop agent", Mode: ModeAgentCard},
	{Chord: "r", Key: "r", Action: AgentCardQuickReply, Help: "quick reply", Mode: ModeAgentCard},
	{Chord: "f", Key: "f", Action: AgentCardForget, Help: "forget agent on another host", Mode: ModeAgentCard},
	{Chord: "escape", Key: "esc", Action: AgentCardCancel, Help: "cancel", Mode: ModeAgentCard},
	{Chord: "s", Key: "s", Action: AgentCardTeamSplit, Help: "coordinator in a split", Mode: ModeAgentCardTeam, ShowInFooter: true},
	{Chord: "t", Key: "t", Action: AgentCardTeamTab, Help: "coordinator in a tab", Mode: ModeAgentCardTeam, ShowInFooter: true},
	{Chord: "g", Key: "g", Action: AgentCardTeamBackground, Help: "coordinator in the background", Mode: ModeAgentCardTeam, ShowInFooter: true},
	{Chord: "up", Key: "↑", Action: AgentCardTeamMore, Help: "more children at once", Mode: ModeAgentCardTeam, ShowInFooter: true},
	{Chord: "down", Key: "↓", Action: AgentCardTeamLess, Help: "fewer children at once", Mode: ModeAgentCardTeam, ShowInFooter: true},
	{Chord: "right", Key: "→", Action: AgentCardTeamMore, Help: "more children at once", Mode: ModeAgentCardTeam},
	{Chord: "left", Key: "←", Action: AgentCardTeamLess, Help: "fewer children at once", Mode: ModeAgentCardTeam},
	{Chord: "w", Key: "w", Action: AgentCardTeamWorktree, Help: "worktrees for the children, on or off", Mode: ModeAgentCardTeam, ShowInFooter: true},
	{Chord: "enter", Key: "enter", Action: AgentCardTeamStart, Help: "start the team", Mode: ModeAgentCardTeam},
	{Chord: "escape", Key: "esc", Action: AgentCardTeamCancel, Help: "cancel", Mode: ModeAgentCardTeam},
	{Chord: "y", Key: "y", Action: AgentCardStopConfirm, Help: "stop agent", Mode: ModeAgentCardStop},
	{Chord: "n", Key: "n", Action: AgentCardStopKeep, Help: "keep agent", Mode: ModeAgentCardStop},
	{Chord: "escape", Key: "esc", Action: AgentCardStopKeep, Help: "keep agent", Mode: ModeAgentCardStop},
	{Chord: "y", Key: "y", Action: AgentCardWorktreeRemoveConfirm, Help: "remove worktree", Mode: ModeAgentCardWorktreeRemove},
	{Chord: "n", Key: "n", Action: AgentCardWorktreeRemoveKeep, Help: "keep worktree", Mode: ModeAgentCardWorktreeRemove},
	{Chord: "escape", Key: "esc", Action: AgentCardWorktreeRemoveKeep, Help: "keep worktree", Mode: ModeAgentCardWorktreeRemove},
	{Chord: "y", Key: "y", Action: AgentCardForgetConfirm, Help: "forget agent", Mode: ModeAgentCardForget},
	{Chord: "n", Key: "n", Action: AgentCardForgetKeep, Help: "keep record", Mode: ModeAgentCardForget},
	{Chord: "escape", Key: "esc", Action: AgentCardForgetKeep, Help: "keep record", Mode: ModeAgentCardForget},
	// Message card: one message field, so every other key is typed; once kata holds an unread message, it asks before replacing it.
	{Chord: "enter", Key: "enter", Action: AgentMessageSend, Help: "send", Mode: ModeAgentMessage},
	{Chord: "ctrl+s", Key: "ctrl+s", Action: AgentMessageSend, Help: "send", Mode: ModeAgentMessage},
	{Chord: "escape", Key: "esc", Action: AgentMessageCancel, Help: "cancel", Mode: ModeAgentMessage},
	{Chord: "enter", Key: "enter", Action: AgentMessageReplace, Help: "replace it", Mode: ModeAgentMessageReplace},
	{Chord: "escape", Key: "esc", Action: AgentMessageKeep, Help: "keep editing", Mode: ModeAgentMessageReplace},
	// Broadcast outcome: who the message reached and who it skipped; either key closes the card.
	{Chord: "enter", Key: "enter", Action: AgentMessageCancel, Help: "close", Mode: ModeAgentBroadcastOutcome},
	{Chord: "escape", Key: "esc", Action: AgentMessageCancel, Help: "close", Mode: ModeAgentBroadcastOutcome},
	// Quick-reply picker: 1, 2 or 3 sends that canned message through the Message card's send.
	{Chord: "1", Key: "1", Action: AgentQuickReplyOne, Help: "continue", Mode: ModeAgentQuickReply},
	{Chord: "2", Key: "2", Action: AgentQuickReplyTwo, Help: "wrap up", Mode: ModeAgentQuickReply},
	{Chord: "3", Key: "3", Action: AgentQuickReplyThree, Help: "commit and close", Mode: ModeAgentQuickReply},
	{Chord: "escape", Key: "esc", Action: AgentMessageCancel, Help: "cancel", Mode: ModeAgentQuickReply},
	{Chord: "enter", Key: "enter", Action: CrunchOwnSend, Help: "send answer", Mode: ModeCrunchAnswer},
	{Chord: "escape", Key: "esc", Action: CrunchOwnCancel, Help: "cancel", Mode: ModeCrunchAnswer},
	{Chord: "enter", Key: "enter", Action: FederationNameSave, Help: "save name", Mode: ModeFederationName},
	{Chord: "escape", Key: "esc", Action: FederationNameCancel, Help: "cancel", Mode: ModeFederationName},
	{Chord: "enter", Key: "enter", Action: FederationAdoptConfirm, Help: "adopt", Mode: ModeFederationAdopt},
	{Chord: "escape", Key: "esc", Action: FederationAdoptCancel, Help: "back", Mode: ModeFederationAdopt},
	{Chord: "ctrl+o", Key: "ctrl+o", Action: RecurrenceSave, Help: "save recurrence", Mode: ModeRecurrenceForm, twin: true},
	{Chord: "ctrl+x", Key: "ctrl+x", Action: RecurrenceStop, Help: "stop recurring", Mode: ModeRecurrenceForm, twin: true},
	{Chord: "ctrl+d", Key: "ctrl+d", Action: ShowCalendar, Help: "calendar", Mode: ModeRecurrenceForm, twin: true, ShowInFooter: true},
	{Chord: "y", Key: "y", Action: RecurrenceStopConfirm, Help: "stop recurring", Mode: ModeRecurrenceStop},
	{Chord: "n", Key: "n", Action: RecurrenceStopKeep, Help: "keep editing", Mode: ModeRecurrenceStop},
	{Chord: "escape", Key: "esc", Action: RecurrenceStopKeep, Help: "keep editing", Mode: ModeRecurrenceStop},
	{Chord: "escape", Key: "esc", Action: RecurrenceCancel, Help: "cancel", Mode: ModeRecurrenceForm},
	{Chord: "space", Key: "space", Action: InputSpace, Help: "next choice / toggle / space", Mode: ModeRecurrenceForm},
	{Chord: "ctrl+o", Key: "ctrl+o", Action: JobSave, Help: "save job", Mode: ModeJobForm, twin: true},
	{Chord: "escape", Key: "esc", Action: JobCancel, Help: "cancel", Mode: ModeJobForm},
	{Chord: "space", Key: "space", Action: InputSpace, Help: "next choice / space", Mode: ModeJobForm},
	{Chord: "enter", Key: "enter", Action: JobNewline, Help: "new line (in the prompt)", Mode: ModeJobForm},
	{Chord: "o", Key: "o", Action: JobOverwrite, Help: "save over the newer job", Mode: ModeJobConflict},
	{Chord: "u", Key: "u", Action: JobTakeNewer, Help: "use the newer job", Mode: ModeJobConflict},
	{Chord: "d", Key: "d", Action: JobDiscard, Help: "discard draft", Mode: ModeJobConflict},
	{Chord: "c", Key: "c", Action: BackfillCreate, Help: "create the missed runs", Mode: ModeBackfill},
	{Chord: "l", Key: "l", Action: BackfillLatest, Help: "switch to latest", Mode: ModeBackfill},
	{Chord: "escape", Key: "esc", Action: BackfillCancel, Help: "cancel", Mode: ModeBackfill},
	{Chord: "enter", Key: "enter", Action: FieldSubmit, Help: "save", Mode: ModeFieldForm},
	{Chord: "ctrl+o", Key: "ctrl+o", Action: FieldSubmit, Help: "save", Mode: ModeFieldForm},
	{Chord: "ctrl+s", Key: "ctrl+s", Action: FieldSubmit, Help: "save", Mode: ModeFieldForm},
	{Chord: "escape", Key: "esc", Action: FieldCancel, Help: "cancel", Mode: ModeFieldForm},
	{Chord: "tab", Key: "tab", Action: FieldComplete, Help: "complete name", Mode: ModeFieldForm, ShowInFooter: true},
	{Chord: "down", Key: "down", Action: FieldNext, Help: "next completion", Mode: ModeFieldForm},
	{Chord: "up", Key: "up", Action: FieldPrevious, Help: "previous completion", Mode: ModeFieldForm},
	{Chord: "down", Key: "↑↓", Action: MoveDown, Help: "move", Mode: ModePicker, ShowInFooter: true},
	{Chord: "up", Key: "↑", Action: MoveUp, Help: "previous", Mode: ModePicker},
	{Chord: "j", Key: "j", Action: MoveDown, Help: "next Collection (empty filter)", Mode: ModePicker},
	{Chord: "k", Key: "k", Action: MoveUp, Help: "previous Collection (empty filter)", Mode: ModePicker},
	{Chord: "home", Key: "home", Action: MoveFirst, Help: "first Collection", Mode: ModePicker},
	{Chord: "end", Key: "end", Action: MoveLast, Help: "last Collection", Mode: ModePicker},
	{Chord: "enter", Key: "enter", Action: PickCollection, Help: "open", Mode: ModePicker, ShowInFooter: true},
	{Chord: "f2", Key: "f2", Action: EditViewAction, Help: "edit view", Mode: ModePicker, ShowInFooter: true},
	{Chord: "ctrl+d", Key: "ctrl+d", Action: AskDeleteView, Help: "delete view", Mode: ModePicker, twin: true, ShowInFooter: true},
	{Chord: "escape", Key: "esc", Action: ClosePicker, Help: "close", Mode: ModePicker, ShowInFooter: true},
	// New Project form: one name field, so every other key is typed.
	{Chord: "enter", Key: "enter", Action: ProjectSubmit, Help: "create Project", Mode: ModeProjectForm},
	{Chord: "ctrl+o", Key: "ctrl+o", Action: ProjectSubmit, Help: "create Project", Mode: ModeProjectForm},
	{Chord: "ctrl+s", Key: "ctrl+s", Action: ProjectSubmit, Help: "create Project", Mode: ModeProjectForm},
	{Chord: "escape", Key: "esc", Action: ProjectCancel, Help: "cancel", Mode: ModeProjectForm},
	// Worker card. s (supervision) is typed while the card draws fields.
	{Chord: "s", Key: "s", Action: WorkerSupervision, Help: "supervision off / on", Mode: ModeWorkerCard},
	{Chord: "e", Key: "e", Action: WorkerEdit, Help: "edit worker.toml", Mode: ModeWorkerCard},
	{Chord: "ctrl+o", Key: "ctrl+o", Action: WorkerSave, Help: "save worker config", Mode: ModeWorkerCard, twin: true},
	{Chord: "escape", Key: "esc", Action: WorkerCancel, Help: "close", Mode: ModeWorkerCard},
	{Chord: "space", Key: "space", Action: InputSpace, Help: "toggle choice / space", Mode: ModeWorkerCard},
	{Chord: "s", Key: "s", Action: WorkerSupervision, Help: "supervision off / on", Mode: ModeWorkerRead},
	{Chord: "e", Key: "e", Action: WorkerEdit, Help: "edit worker.toml", Mode: ModeWorkerRead},
	{Chord: "escape", Key: "esc", Action: WorkerCancel, Help: "close", Mode: ModeWorkerRead},
	{Chord: "i", Key: "i", Action: WorkerRestartIdle, Help: "restart when idle", Mode: ModeWorkerRestart},
	{Chord: "enter", Key: "enter", Action: WorkerRestartIdle, Help: "restart when idle", Mode: ModeWorkerRestart},
	{Chord: "n", Key: "n", Action: WorkerRestartNow, Help: "restart now", Mode: ModeWorkerRestart},
	{Chord: "escape", Key: "esc", Action: WorkerLeave, Help: "leave it running", Mode: ModeWorkerRestart},
	{Chord: "i", Key: "i", Action: WorkerOffIdle, Help: "stop when idle", Mode: ModeWorkerOff},
	{Chord: "enter", Key: "enter", Action: WorkerOffIdle, Help: "stop when idle", Mode: ModeWorkerOff},
	{Chord: "n", Key: "n", Action: WorkerOffNow, Help: "stop now", Mode: ModeWorkerOff},
	{Chord: "escape", Key: "esc", Action: WorkerOffCancel, Help: "keep supervision", Mode: ModeWorkerOff},
	// Search by meaning card: y and n answer the question; s asks it again where kata would take a turn-on; esc closes the card.
	{Chord: "y", Key: "y", Action: TurnOnEmbeddingsConfirm, Help: "turn on", Mode: ModeEmbeddingsAsk},
	{Chord: "n", Key: "n", Action: TurnOnEmbeddingsDecline, Help: "not now", Mode: ModeEmbeddingsAsk},
	{Chord: "escape", Key: "esc", Action: TurnOnEmbeddingsDecline, Help: "not now", Mode: ModeEmbeddingsAsk},
	{Chord: "s", Key: "s", Action: TurnOnEmbeddingsAsk, Help: "turn on…", Mode: ModeEmbeddingsOff},
	{Chord: "escape", Key: "esc", Action: EmbeddingsCardClose, Help: "close", Mode: ModeEmbeddingsOff},
	{Chord: "escape", Key: "esc", Action: EmbeddingsCardClose, Help: "close", Mode: ModeEmbeddings},
	{Chord: "y", Key: "y", Action: RestartDaemonConfirm, Help: "restart", Mode: ModeEmbeddingsRestart},
	{Chord: "n", Key: "n", Action: RestartDaemonDecline, Help: "not now", Mode: ModeEmbeddingsRestart},
	{Chord: "escape", Key: "esc", Action: RestartDaemonDecline, Help: "not now", Mode: ModeEmbeddingsRestart},
	{Chord: "escape", Key: "esc", Action: AttachmentCopyClose, Help: "close", Mode: ModeAttachmentCopy},
}
