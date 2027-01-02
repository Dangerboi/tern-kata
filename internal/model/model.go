package model

import (
	"fmt"
	"slices"
	"time"
)

type Issue struct {
	AssignmentExpiresOn *time.Time
	Attribution         Attribution
	Author              string
	Body                string
	ClosedAt            *time.Time
	ClosedReason        *string
	CreatedAt           time.Time
	CronOccurrence      *CronOccurrence
	DeadlineOnDate      *string
	ID                  int64
	CommentCount        int64
	Labels              []string
	Metadata            map[string]any
	Owner               *string
	Priority            *int64
	ProjectID           int64
	ProjectName         string
	ProjectUID          *string
	QualifiedID         string
	RecurrenceID        *int64
	Revision            int64
	ScheduledOnDate     *string
	ShortID             string
	Status              string
	Title               string
	UID                 string
	UpdatedAt           time.Time
	// Below says the Collection does not list the Issue: it is drawn only under its parent.
	Below bool
}

func (i Issue) Qualified() string {
	if i.QualifiedID != "" || i.ProjectName == "" || i.ShortID == "" {
		return i.QualifiedID
	}
	return i.ProjectName + "#" + i.ShortID
}

func IsClosed(issue Issue) bool { return issue.Status == "closed" }

type Project struct {
	ID       int64
	Name     string
	Revision int64
	UID      string
	// Archived says kata has archived the Project: Issues cannot move into it.
	Archived bool
	// Inbox says the Project's metadata role is "inbox": the Project capture lands in, whose Issues the Inbox Collection lists.
	Inbox bool
}

type Model struct {
	// Connection is the number of the daemon connection the Pane holds, stepped by each successful switch. Answers to ProjectLoaded, ClearAttention and token creation echo the number they were asked on, and an older one is dropped.
	Connection int
	// IssueScoped says the connection's credential is limited to one Issue, as the daemon's auth capabilities report. kata refuses
	// delete and restore to such an account, so the Pane does not offer them. It is false until an answer says so; a failed read keeps it.
	IssueScoped bool
	// VerifiedSenders says the daemon derives the actor of every write from the credential (kata's identity mode), as the Pane's own
	// capability read reports. A message from another actor or to another host is refused until it does; false until an answer says so, and a failed read keeps it.
	VerifiedSenders bool
	accountReads    Latest
	// ReadOnly says kata refuses every write on this connection, as the daemon's auth capabilities report, or as a refused
	// agent write or start showed (any other write refused as read-only makes the Pane ask again). It is false until one of them
	// says so and with a daemon older than read-only tokens; a failed read keeps it.
	ReadOnly bool
	// accountAnswered says the last read of them succeeded, so the stream opening again asks no more unless ReadOnly is set.
	accountAnswered bool
	LiveState
	IssueDetail
	Create     CreateState
	Agents     AgentStatesRelay
	AgentClose agentCloseState
	// pending is the Issue Create just made, selected as soon as a snapshot lists it.
	pending        string
	etag           string
	etagQuery      SnapshotQuery
	CloseForm      CloseFormState
	DatesForm      DatesFormState
	DateCalendar   CalendarState
	DeleteForm     DeleteFormState
	TokenForm      TokenFormState
	RevokeCard     RevokeState
	DaemonForm     DaemonFormState
	DaemonRemove   DaemonRemoveState
	AgentCard      AgentCardState
	AgentSessions  agentSessionState
	IssueWorktrees issueWorktreeState
	RecurrenceForm RecurrenceFormState
	JobForm        JobFormState
	Backfill       BackfillState
	// Now is the instant the Pane driver last stepped the model at: the model reads no clock, so what it counts against the
	// time, as the runs a job missed, counts against this.
	Now   time.Time
	Actor string
	// InboxUser is KATA_INBOX_USER as read at launch: the Inbox address when not blank, else the actor is.
	InboxUser string
	// Host is this machine's host name, which the worker card offers as the Executor name.
	Host string
	// HostID is this host's Host id (tern-kata's state folder, ADR-0018): Agent records that carry another one are remote agents. "" when it could not be read, which lists none.
	HostID    string
	FieldForm FieldFormState
	// Notice reports a write that has nothing to show in the Issues, and goes at the next key.
	Notice string
	// NoticeKind says whether the Notice is a failure, which is drawn in the error tone.
	NoticeKind NoticeKind
	// StaleSince is the step the Pane went stale at: the Issues on screen are as of that time.
	StaleSince time.Time
	// Toast is a Notice with one button (a key it presses, or an Issue it opens). It is drawn from the step that raised it until
	// ToastExpired for its Seq, so a client that attaches late never gets a stale button. ToastSeq counts the toasts raised: the
	// view keys the node on it, so each message shows once and the same message twice shows twice.
	Toast       *Toast
	ToastSeq    int
	MoveProject MoveProjectState
	// afterMove is the Issue just moved to another Project and its neighbouring row, until a snapshot stops listing it.
	afterMove *movedIssue
	Workspace string
	// InPlaceBody is set when the client this Pane runs in draws a doc: the Issue body is drawn as one, edited in place. Without it (a renderer that is not Tern and draws none) the body stays Markdown.
	InPlaceBody bool
	// NativeMenu is set when the client draws a menu: the Board card's … button is Tern's menu. Without it (the Herdr mod) it is a button that opens the Pane's own overlay.
	NativeMenu bool
	// docEdit is the in-place edit of the Issue body the user has open in the doc, nil when none, and docEnded the one that ended last
	// (what a change that comes late is written against), until the doc begins another; a daemon switch clears both.
	docEdit, docEnded *docEdit
	// reapTokens numbers the reaps asked for, across Project and daemon switches, so an answer is matched to the press that asked it.
	reapTokens int64
	// PaneBlock is the block id of this kata Pane ($TERN_PANE), "" when Tern did not say; agents split beside it.
	PaneBlock string
	// AgentMapping is agents.json as this Pane last read or changed it: the agents Panes on this host started.
	AgentMapping []AgentEntry
	// Teams is teams.json as the last DriveTeams answered; teamDrive keeps one of them in flight.
	Teams     []Team
	teamDrive teamDriveState
	// Crunch is the Crunch card. CrunchRuns is crunch.json as the last drive, start or change answered; crunchDrive keeps one drive in
	// flight and crunchOut is the start or change that has not answered.
	Crunch      CrunchCardState
	CrunchRuns  []CrunchRun
	crunchDrive teamDriveState
	crunchOut   *crunchSent
	// CrunchPage is the Crunch Page's selection and what it has read.
	CrunchPage CrunchPageState
	// AgentAttention are the Attention requests this Pane raised for waiting agents and has not cleared.
	AgentAttention []RaisedAttention
	// agentWrites are the Issues this Pane has raises or clears of an agent's request out for (see agentWrite).
	agentWrites []agentWrite
	// agentSender is the sender kata reported on an answered raise of this connection, "" until one is. kata writes the same
	// sender (the credential's account) on every request this Pane raises, so the clear of a request whose own raise was never
	// answered uses it.
	agentSender string
	// AgentGone are the entries of agents this Pane started whose block went (pruned from agents.json) without a relay showing them
	// exited, until the exit request for their Issue is decided.
	AgentGone    []AgentEntry
	AgentMessage AgentMessageState
	// goneAgentClears says, by block, how far the clear of an exited agent's Agent address and record has got: asked, or done (kept
	// while the agent is mapped or gone). A failed clear is dropped, so the next sweep asks again.
	goneAgentClears map[string]goneAgentClear
	// uidAsked says a ReadDaemonUID is out: the Pane could not read its daemon's uid when it connected, and asks again at an agents refresh.
	uidAsked bool
	// prunedUID is the uid the Pane-start prune synced the records for: a reconcile for that uid is not asked again when it becomes known.
	prunedUID string
	// notSent names the actions a daemon switch refused that have no card to show it (see refused); the switch's Notice names them.
	notSent []string
	// lateNotSent names the actions whose refusal arrived after the switch was stepped; switchNotice is that switch's Notice, which
	// the late Notice follows.
	lateNotSent, lateFailed           []string
	switchNotice, lateShown, lateBase string
	// old holds the names the last switch cleared (see oldNames).
	old *oldNames
	// failedSwitch is the Notice of the last switch that failed, which a late answer never follows.
	failedSwitch string
	// federationOut counts the federation runs (leave, enroll, rename) asked and not yet answered. Unlike the Federation Page's own
	// flags it survives esc and leaving the Page, so a daemon switch waits for the run's answer.
	federationOut int
	// agentFresh are the agents started since a request was asked, by block, with the number of the last request asked before the
	// start: an answer that read the file before the start wrote the entry does not hold it, and that is no sign the agent is gone.
	// Only an answer to a later request settles it.
	agentFresh map[string]int64
	agentAsks  int64
	// agentsPruned says the first PruneAgents answer is in; sweepPending holds a wrap-up sweep asked for before it and the first
	// relay were both in.
	agentsPruned bool
	sweepPending bool
	Project      Project
	Daemon       Daemon
	// Versions is what the Pane knows of the programs on its session host, which the top bar's version and notices read.
	Versions      Versions
	Snapshot      Snapshot
	Relationships RelationshipIndex
	Issues        []Issue
	SelectedUID   string
	Loading       bool
	Err           error
	Cols          int
	Rows          int
	Quitting      bool
	AskQuit       bool
	// QuitAtOnce is kata's [tui].confirm_quit = false, read at launch: q quits without asking.
	QuitAtOnce       bool
	Collection       Collection
	Collections      []Collection
	CollectionCursor int
	SidebarLevel     MenuLevel
	Bound            bool
	Picker           PickerState
	Views            ViewsState
	ViewForm         ViewFormState
	ActiveView       ActiveView
	ProjectForm      ProjectFormState
	WorkerCard       WorkerCardState
	// Embeddings is the connected daemon's search by meaning status as last read, wherever it was asked for; EmbeddingsCard is the
	// Search by meaning card that shows it.
	Embeddings     EmbeddingsSetup
	EmbeddingsCard EmbeddingsCardState
	// AskUnlink is the question whether to unlink an Attachment, and AttachmentCopy the card with its path and kata command.
	AskUnlink      *UnlinkAsk
	AttachmentCopy AttachmentCopyState
	Dropdown       Dropdown
	// shownSelect is the select the Pane draws open (showSelect); zero when it draws none open.
	shownSelect selectRef
	// openedWith holds, for each open popup card that has input, what that input held when the card opened (see noteTyped). A card
	// beneath another keeps its entry. The map is never changed in place: Model is copied by value.
	openedWith     map[Card]string
	Focus          Column
	Groups         []IssueGroup
	Calendar       PaneCalendar
	HelpOpen       bool
	LegendOpen     bool // the key legend shows its grid; legendMode is the mode it was opened in
	legendMode     Mode
	Flat           bool
	GraphOrder     GraphOrder // how nested siblings are ordered; Pane state, never saved
	ExpandedUIDs   map[string]bool
	Drafts         map[string]Draft
	EditorUID      string
	Filters        Filters
	DefaultFilters Filters
	Search         SearchState
	PageSearch     PageSearchState
	IDSearch       IDSearch
	Ranked         RankedSearch // kata's last ranked answer to a search by meaning
	rankedReads    Latest       // numbers those reads
	rankedAsked    rankedAsk    // the last ranked search asked, answered or not
	FilterForm     FilterFormState
	Page           Page
	// pageDetailHidden is the detail column's hidden flag from before the current Page took its place; leavePage restores it.
	pageDetailHidden bool
	Board            BoardState
	Jobs             JobsState
	Runs             RunsState
	// Credentials is the Credentials Page's state; letteredFrom is the Page a Lettered Page was opened from, which its back key returns to.
	Credentials  CredentialsState
	Federation   FederationState
	Daemons      DaemonsState
	ConfigPage   ConfigPageState
	letteredFrom Page
	Worker       WorkerState
	Workflows    WorkflowsState
	// Attention is the Attention Page's state, which no Project or Collection change resets.
	Attention AttentionState
	// Moving is the Issue whose Move is in flight; further Moves wait for its result.
	Moving string
	// moveAnswered says the daemon has answered the move Moving names; the snapshot read after that answer ends Moving.
	moveAnswered bool
	Undo         UndoHistory
	// nonce is the random per-run prefix of every idempotency key and keys counts the keys minted.
	nonce string
	keys  int
	// parked holds the create-issue acts that came before the Project catalog loaded; see quick_create.go.
	parked     []QuickIssue
	collection collectionRows
	// startPage is Start.Page until the first Project load applies it.
	startPage string
}

// Update applies one message.
func Update(m Model, msg Msg) (Model, []Cmd) {
	m = m.federationAnswered(msg)
	if a, ok := lateOutcome(m, msg); ok {
		return m.late(a), nil
	}
	if cleared, ok := msg.(AgentAddressCleared); ok && cleared.Connection != m.Connection && (cleared.NotSent || cleared.Err != nil) {
		// A clear of an old connection that did not land: its mark goes, so the sweep asks again on the daemon the agent lives on.
		clears := m.clonedGoneAgentClears()
		delete(clears, cleared.Block)
		m.goneAgentClears = clears
		return m, nil
	}
	if staleConnection(m, msg) {
		return m, nil
	}
	next, released := notSentAnswer(m, msg)
	if released {
		return next, nil
	}
	m = next // an answer a handler releases itself still leaves its refusal remembered
	if _, ok := msg.(ToggleLegendMsg); ok {
		return toggleLegend(m), nil
	}
	if _, ok := msg.(OutsideMsg); ok {
		if !m.outsideIsEsc() {
			return m, nil
		}
		msg = KeyMsg{Chord: "escape"}
	}
	prev, pointer := m, selectPointerMsg(msg)
	if press, ok := msg.(ButtonPressMsg); ok {
		m.DateCalendar, m.Dropdown = CalendarState{}, Dropdown{}
		msg = KeyMsg{Chord: press.Chord}
	}
	var taken bool
	if m, taken = closeCardMenu(m, msg); taken {
		return foldLegend(msg, retireCardMenu(prev, m, msg)), nil
	}
	if _, ok := msg.(KeyMsg); ok {
		m = m.clearNotice()
	}
	next, cmds := updateWithDetail(m, msg)
	cmds = append(cmds, askAfterRefusedWrite(&next, msg)...)
	if _, ok := next.CardMenu(); !ok {
		next.Board.menu = ""
	}
	if !prev.Stale && next.Stale {
		next.StaleSince = next.Now
	}
	switch msg.(type) {
	case SnapshotLoaded, StreamEvent:
		var raised, ended []Cmd
		next, raised = attentionOnIssues(next)
		next, ended = closeFinishedAgents(next, closeOnIssues)
		cmds = append(append(cmds, raised...), ended...)
	}
	next = next.recordWrite(msg).noteWrites(cmds).federationAsked(cmds)
	next = next.cancelPending(m, msg).settleDropdown()
	next, cmds = next.showSelect(prev, pointer, cmds)
	next = retireCardMenu(prev, next, msg)
	cmds = next.followCrunchProject(prev, cmds)
	next, cmds = next.followCrunchPage(prev, cmds)
	return foldLegend(msg, next.settleCalendar().settleCrunchPreview().withCollectionRows().noteTyped()), cmds
}

// staleConnection reports an answer asked of a daemon the Pane has since switched away from: it changes nothing.
func staleConnection(m Model, msg Msg) bool {
	switch msg := msg.(type) {
	case ProjectLoaded:
		return msg.Connection != m.Connection
	case CrunchStarted:
		return msg.Connection != m.Connection
	case CrunchStateSet:
		return msg.Connection != m.Connection
	case CrunchSettled:
		return msg.Connection != m.Connection
	case CrunchDriven:
		return msg.Connection != m.Connection
	case CrunchLoaded:
		return msg.Connection != m.Connection
	case CrunchPreviewed:
		return msg.Connection != m.Connection
	case AttentionCleared:
		return msg.Connection != m.Connection
	case AgentAttentionWritten:
		return msg.Connection != m.Connection
	case BoardCardMoved:
		return msg.Connection != m.Connection
	case TokenCreated:
		return msg.Connection != m.Connection
	case EmbeddingsTurnedOn:
		return msg.Connection != m.Connection
	case KataDaemonRestarted:
		return msg.Connection != m.Connection
	case FederationLeft:
		return msg.Connection != m.Connection
	case FederationEnrolled:
		return msg.Connection != m.Connection
	case FederationSpokeNamed:
		return msg.Connection != m.Connection
	case DraftSaved:
		return msg.Connection != m.Connection
	case DraftFailed:
		return msg.Connection != m.Connection
	case DraftConflict:
		return msg.Connection != m.Connection
	case IssueCreated:
		return msg.Connection != m.Connection
	case CloseResultMsg:
		return msg.Connection != m.Connection
	case ProjectMoveAnswer:
		return msg.Connection != m.Connection
	case FieldWritten:
		return msg.Connection != m.Connection
	case FileAttached:
		return msg.Connection != m.Connection
	case AttachmentUnlinked:
		return msg.Connection != m.Connection
	case DatesResultMsg:
		return msg.Connection != m.Connection
	case IssueDeleted:
		return msg.Connection != m.Connection
	case IssueRestored:
		return msg.Connection != m.Connection
	case RecurrenceResultMsg:
		return msg.Connection != m.Connection
	case ProjectSaved:
		return msg.Connection != m.Connection
	case TokenRevoked:
		return msg.Connection != m.Connection
	case JobWritten:
		return msg.Connection != m.Connection
	case JobRunAsked:
		return msg.Connection != m.Connection
	case RunCancelAsked:
		return msg.Connection != m.Connection
	case RunReaped:
		return msg.Connection != m.Connection
	case WorkflowWritten:
		return msg.Connection != m.Connection
	case AgentMessageSent:
		return msg.Connection != m.Connection
	case AgentRecordForgotten:
		return msg.Connection != m.Connection
	case AgentHandedOff:
		return msg.Connection != m.Connection
	case AgentStarted:
		return msg.Connection != m.Connection
	case TeamStarted:
		return msg.Connection != m.Connection
	case TeamsDriven:
		return msg.Connection != m.Connection
	case AgentsReconciled:
		return msg.Connection != m.Connection
	case AgentIssueRead:
		return msg.Connection != m.Connection
	case DaemonUIDRead:
		return msg.Connection != m.Connection
	case AgentAddressCleared:
		return msg.Connection != m.Connection
	case ChangeUndone:
		return msg.Connection != m.Connection
	}
	return false
}

func update(m Model, msg Msg) (Model, []Cmd) {
	switch msg := msg.(type) {
	case FocusFieldMsg:
		return focusField(m, msg.Field), nil
	case CalendarDayMsg:
		if entry, ok := m.topEntry(); ok && calendarOpen(m, entry) {
			return pickDay(m, msg.Day), nil
		}
		return m, nil
	case ChooseMsg:
		return chooseField(m, msg.Field, msg.Index), nil
	case SwitchMsg:
		return switchField(m, msg.Field, msg.On)
	case DropdownToggleMsg:
		return toggleDropdown(m, msg.Field, msg.Open), nil
	case KeyMsg:
		if next, cmds, handled := updateTopCardKey(m, msg); handled {
			return next, cmds
		}
	case EditMsg:
		if next, handled := editBody(m, msg.Target, func(e TextEditor) TextEditor {
			return e.ApplyEdit(msg.From, msg.To, msg.Text, msg.Cursor, msg.Len)
		}); handled {
			return next, nil
		}
	case UndoMsg:
		if next, handled := editBody(m, msg.Target, TextEditor.Undo); handled {
			return next, nil
		}
	}
	if next, cmds, handled := updateEmbeddings(m, msg); handled {
		return next, cmds
	}
	if next, cmds, handled := updateCreate(m, msg); handled {
		return next, cmds
	}
	if next, cmds, handled := updatePages(m, msg); handled {
		return next, cmds
	}
	if next, cmds, handled := workerEditorClosed(m, msg); handled {
		return next, cmds
	}
	if next, cmds, handled := updateEditor(m, msg); handled {
		return next, cmds
	}
	if next, cmds, handled := updateProjectForm(m, msg); handled {
		return next, cmds
	}
	switch msg := msg.(type) {
	case CloseFieldMsg, CloseResultMsg:
		return updateClose(m, msg)
	case RecurrenceResultMsg:
		return updateRecurrence(m, msg)
	case DatesResultMsg:
		return updateDates(m, msg)
	case IssueDeleted:
		return updateDelete(m, msg)
	case DeletedLooked:
		return deletedLooked(m, msg), nil
	case IssueRestored:
		return issueRestored(m, msg)
	case ProjectMoveAnswer:
		return updateMoveProject(m, msg)
	case AgentCardSelected:
		return agentCardSelected(m, msg), nil
	case MoveTargetSelected:
		return moveTargetSelected(m, msg.Key)
	case ToastPressMsg:
		return pressToast(m, msg.Seq)
	case VersionsChecked:
		return versionsChecked(m, msg)
	case WhatsNewShown:
		return whatsNewShown(m, msg), nil
	}
	if msg, ok := msg.(PickerSelected); ok {
		return pickCollectionKey(m, msg.Key)
	}
	switch msg := msg.(type) {
	case FieldValueMsg:
		if m.FieldForm.Open && !m.FieldForm.Saving {
			m.FieldForm.Value = msg.Value
			m.FieldForm.Err = nil
			m.FieldForm.Suggestion = 0
			m.FieldForm.Found = nil
		}
	case FieldLabelsLoaded:
		m = crunchLabelsLoaded(m, msg)
		if m.FieldForm.Open && m.FieldForm.UID == msg.UID {
			m.FieldForm.Labels = msg.Labels
			if m.FieldForm.Err == nil {
				m.FieldForm.Err = msg.Err
			}
		}
	case MoveCardMsg:
		return moveCardPicked(m, msg)
	case ShowMoreDoneMsg:
		return showMoreDone(m)
	case BoardCardMoved:
		return updateBoardMoved(m, msg)
	case CardDropped:
		return cardDropped(m, msg)
	case ChangeUndone:
		return undoDone(m, msg)
	case FieldWritten:
		return fieldWritten(m, msg.UID, "", msg.Err)
	case FileAttached:
		report := ""
		if issue := m.issueByUID(msg.UID); issue != nil {
			report = fmt.Sprintf("Attached %s to %s", msg.Name, issue.ShortID)
		}
		return fieldWritten(m, msg.UID, report, msg.Err)
	case AttachmentUnlinked:
		return attachmentUnlinked(m, msg)
	case AttachmentOpened:
		return attachmentOpened(m, msg)
	case Start:
		m.Workspace = msg.Workspace
		m.nonce = msg.Nonce
		m.startPage = msg.Page
		m = m.openRequested(msg.IssueRef)
		m.Loading = true
		m.Err = nil
		m.agentAsks++
		account := askAccount(&m)
		cmds := []Cmd{LoadProject{Workspace: msg.Workspace}, LoadViews{}, PruneAgents{Workspace: msg.Workspace, PaneBlock: m.PaneBlock, Seq: m.agentAsks}, account, askVersions(&m, 0)}
		if m.Versions.Running != "" {
			cmds = append(cmds, ShowWhatsNew{Version: m.Versions.Running, PaneBlock: m.PaneBlock})
		}
		return m, cmds
	case ProjectLoaded:
		return updateProject(m, msg)
	case AgentStarted:
		m, cmds := askStartedWorktree(agentStarted(m, msg), msg)
		return restartAgentSessions(m, cmds)
	case IssueWorktreeRead:
		return issueWorktreeRead(m, msg)
	case IssueWorktreeRemoved:
		return issueWorktreeRemoved(m, msg)
	case AgentsPruned:
		return agentsPruned(m, msg)
	case FiltersSaved:
		return filtersSaved(m, msg)
	case ViewsLoaded:
		return viewsLoaded(m, msg), nil
	case ViewSaved:
		return viewSaved(m, msg)
	case ViewDeleted:
		return viewDeleted(m, msg)
	case WorkerLoaded:
		return workerLoaded(m, msg)
	case WorkerSetupLoaded:
		m = workerSetupLoaded(m, msg)
	case WorkerSetupSaved:
		return workerSetupSaved(m, msg)
	case WorkerEdited:
		return workerEdited(m, msg)
	case WorkerStopped:
		return workerStopped(m, msg)
	case WorkerSupervisionSet:
		return workerSupervisionSet(m, msg)
	case LocalRunLoaded:
		m = localRunLoaded(m, msg)
	case JobRunRequested:
		return jobRunRequested(m, msg)
	case JobRunAsked:
		return jobRunAsked(m, msg)
	case RunCancelAsked:
		return runCancelAsked(m, msg)
	case RunReaped:
		return runReaped(m, msg)
	case JobResumed:
		return jobResumed(m, msg)
	case LocalRunMoved:
		return localRunMoved(m, msg)
	case DetailLoaded:
		m = m.detailLoaded(msg)
	case DetailFailed:
		m = m.detailFailed(msg)
	case JumpIssueMsg:
		return m.jumpTo(msg.UID, nil)
	case ToggleClosedChildrenMsg:
		if msg.UID != "" && msg.UID == m.DetailIssueUID() {
			m = m.focusDetail().toggleClosedChildren() // a click on a detail row focuses the detail, as on any other row
		}
	case ShowCardMsg:
		return showCard(m, msg.UID)
	case FocusColumnMsg:
		if msg.Column <= ColumnDetail {
			m.Focus = msg.Column
			if m.Focus == ColumnDetail && !m.OnJobs() && !m.OnRuns() {
				m = m.focusDetail()
			}
		}
	case ActivityTabMsg:
		if msg.Tab < TabCount {
			m = m.chooseTab(msg.Tab)
		}
	case DetailItemMsg:
		if msg.Tab < TabCount {
			m = m.chooseRow(msg.Tab, msg.Key)
			if row, ok := m.withRows().cursorRow(); ok && row.Kind == RowAttachment && row.Key == msg.Key {
				return m.openCursorRow() // an Attachment opens on a click as it does on enter
			}
		}
	case CollectionSelected:
		return updateCollection(m, msg)
	case CollectionPointerSelected:
		for _, entry := range m.SidebarEntries() {
			if msg.Key == entry.Key() {
				var reload []Cmd
				if m.Focus != ColumnCollections { // the click enters the Menu as esc does
					reload = reloadViews()
				}
				if entry.Kind == EntryProjects || entry.Kind == EntryViews || entry.Kind == EntryBack {
					m.Focus = ColumnCollections
				}
				m, cmds := openEntry(m, entry, false)
				return m, append(reload, cmds...)
			}
		}
	case Failed:
		m.Loading = false
		m.Err = msg.Err
		return quickParkedFailed(m, msg.Err)
	case AgentStatesMsg:
		m, cmds := relayAgents(m, msg)
		m, tracked := trackSweep(m)
		m, back := sendAgentsBack(m)
		m, flagged := followAgents(m, m.Agents.listedStates())
		m, raised := raiseAgentAttention(m, true)
		m, ended := closeFinishedAgents(m, closeOnRelay)
		m, swept := runPendingSweep(m)
		m, driven := driveTeams(m, false)
		cmds = append(append(append(append(append(append(cmds, tracked...), back...), flagged...), raised...), ended...), swept...)
		// `tern-kata agents` runs without a Pane, so the Pane that heard the relay leaves it where the command line reads it.
		return m, append(append(cmds, driven...), SaveAgentStates{States: m.Agents.States})
	case SweepCommentsRead:
		m = sweepCommentsRead(m, msg)
	case AgentSessionsRead:
		return agentSessionsRead(m, msg)
	case AgentSessionTick:
		return agentSessionTick(m, msg)
	case ToastExpired:
		return toastExpired(m, msg), nil
	case AgentHandedOff:
		m = agentHandedOff(m, msg)
	case AgentsReconciled:
		return agentsReconciled(m, msg)
	case DaemonUIDRead:
		return daemonUIDRead(m, msg)
	case AgentClearsHeld:
		return m, nil
	case AgentIssueRead:
		return agentIssueRead(m, msg)
	case TeamStarted:
		return teamStarted(m, msg)
	case TeamsDriven:
		return teamsDriven(m, msg)
	case CrunchStarted:
		return crunchStarted(m, msg)
	case CrunchStateSet:
		return crunchStateSet(m, msg)
	case CrunchDriven:
		return crunchDriven(m, msg)
	case CrunchPreviewed:
		return crunchPreviewed(m, msg)
	case TeamPausedSet:
		return teamPausedSet(m, msg)
	case AgentClosed:
		return agentClosed(m, msg)
	case AgentStopped:
		return agentStopped(m, msg)
	case AgentInterrupted:
		m = agentInterrupted(m, msg)
	case AgentAttentionWritten:
		return agentAttentionWritten(m, msg)
	case AgentAddressCleared:
		m = agentAddressCleared(m, msg)
		if msg.Err != nil {
			return m, nil
		}
		// The agent may have been run again while the clear was out, and no relay may follow.
		return sweepGoneAgents(m)
	case AgentRecordPublished:
		return agentRecordPublished(m, msg)
	case AgentRecordForgotten:
		return agentRecordForgotten(m, msg), nil
	case AgentJumpMsg:
		return jumpToAgent(m, msg.Block)
	case AgentPlaced:
		m = agentPlaced(m, msg)
	case AgentOpenSet:
		m = agentOpenSet(m, msg)
	case AgentFocused:
		m = agentFocused(m, msg)
	case AgentsRefreshed:
		m, cmds := agentsRefreshed(m, msg)
		return restartAgentSessions(m, cmds)
	case ActionMsg:
		switch msg.Action {
		case SelectIssueAction:
			m.then = nil
			return openIssue(m, msg.Value)
		case WrapUpSweepAction:
			return sweepAgents(m)
		case ShowHeldRunsAction:
			return showPageAct(PageAttention)(m)
		case CreateIssueAction:
			return quickCreate(m, msg.Value)
		case ShowJobsAction:
			return showPageAct(PageJobs)(m)
		case CommentIssueAction, CloseIssueAction, ClaimIssueAction:
			return issueActOn(m, msg.Action, msg.Value)
		// resume-run and abandon-run here are the worker widget's buttons, which carry the run's uid: they share their names with the
		// keymap Actions of the selected run's u and A, and run their own handlers.
		case ResumeRunAction:
			return resumeHeldRunByUID(m, msg.Value)
		case AbandonRunAction:
			return abandonHeldRunByUID(m, msg.Value)
		case ToggleExpansion:
			return toggleRow(m, msg.Value)
		case OpenRow:
			return openRow(m, msg.Value)
		case OpenPicker:
			m = openPicker(m)
			if msg.Value == MenuOnNotice && m.Picker.Open {
				m.Picker.Cursor = max(0, slices.IndexFunc(m.PickerEntries(), func(e PickerEntry) bool { return e.Kind == EntryNotice }))
			}
			return m, reloadViews()
		}
	case IssueOpened:
		m, cmds := m.openByReference(msg.Ref, msg.Selected)
		return m.runPendingAct(msg, cmds)
	case IssueOpenFailed:
		if msg.Ref == m.OpenIssueRef() {
			m = m.openFailed(msg.Ref)
			m.Err = msg.Err
		}
	case KeyMsg:
		if next, cmds, ran := runChord(m, msg.Chord, m.CurrentMode()); ran {
			return next, cmds
		}
		if inputMode(m.CurrentMode()) {
			return updateFilterText(m, msg)
		}
	case SelectMsg:
		return selectRow(m, msg.UID), nil
	case CardMenuMsg:
		return cardMenu(m, msg), nil
	case ShowLaneMsg:
		return showLane(m, msg.Lane), nil
	case ContextMenuPickMsg:
		if msg.Row != "" {
			return attachmentMenuPick(m, msg)
		}
		// A pick is a click on its row and then the key: the list takes the focus even when the row is already selected, so a key
		// that depends on the focus (enter) acts on the row, never on the detail's cursor row.
		if !m.covered() {
			m = selectRow(m, msg.UID)
		}
		return runChordOn(m, msg.UID, msg.Chord, msg.Mode)
	case DetailFactPressMsg:
		return pressDetailFact(m, msg)
	case ResizeMsg:
		m.Cols, m.Rows = msg.Cols, msg.Rows
	case PaneRowsMsg:
		m.Rows = msg.Rows
	default:
		return updateLive(m, msg)
	}
	return m, nil
}

// runChord runs the binding of chord in mode, if there is one; ran is false when none is bound and m comes back unchanged.
func runChord(m Model, chord string, mode Mode) (next Model, cmds []Cmd, ran bool) {
	binding, ok := LookupBindingForMode(chord, mode)
	if !ok || binding.entry == nil {
		return m, nil, false
	}
	next, cmds = binding.run(m)
	return next, cmds, true
}

// runChordOn runs the binding of chord in mode on Issue uid, selecting it first when the selection has moved off it, whatever mode
// the Pane's list, Board or search line is in now: a context menu pick and a toast's button. An empty uid acts on no Issue. It does
// nothing when the selection has moved off uid and uid no longer shows as a row, or while a card, a question or help covers the Pane.
func runChordOn(m Model, uid, chord string, mode Mode) (Model, []Cmd) {
	if m.covered() {
		return m, nil
	}
	if uid != "" && m.SelectedUID != uid {
		if m = selectRow(m, uid); m.SelectedUID != uid {
			return m, nil
		}
	}
	m = m.clearNotice()
	next, cmds, _ := runChord(m, chord, mode)
	return next, cmds
}
