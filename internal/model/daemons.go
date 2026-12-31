package model

import (
	"errors"
	"slices"
)

// The Daemons Page is a Lettered Page: it lists the daemons named in kata's client configuration, as kata tui lists them, and Enter
// switches this Pane to the one under the cursor. A switch lives in this Pane only and persists nothing.

type DaemonEntry struct {
	Name string
	// Endpoint is "local" for a local entry, else the host of the entry's url.
	Endpoint string
	// Token says the entry has a token (inline, in a file or by environment variable) and AllowInsecure that it allows an unencrypted url.
	Token, AllowInsecure bool
	Current              bool
	// URL is the remote entry's address, Local says a local entry, TokenEnv names the variable that holds its token and InlineToken
	// says its token is in the file itself. The secret is never read into the Pane.
	URL, TokenEnv string
	Local         bool
	InlineToken   bool
	// TokenFile says its token is in a file its token_file names; the card keeps the line and the path is never read into the Pane.
	TokenFile bool
	// TokenSig is an opaque digest of the entry's token keys, which a save compares with the file's to refuse keeping a token the card never showed.
	TokenSig string
}

// LoadDaemons asks for the catalog. Request numbers the asks: an answer to an older one is dropped. Workspace is the one whose
// connection the Page marks Current.
type LoadDaemons struct {
	Request   int64
	Workspace string
}

func (LoadDaemons) cmd() {}

// DaemonsLoaded answers LoadDaemons. ConfigPath is the file the catalog is read from, which the empty Page names.
type DaemonsLoaded struct {
	Request    int64
	Entries    []DaemonEntry
	ConfigPath string
	Err        error
}

func (DaemonsLoaded) msg() {}

// SwitchDaemon asks the Daemon gateway to drop its connection and connect to the catalog entry called Name, starting a stopped
// local daemon first. Request numbers the asks.
type SwitchDaemon struct {
	Workspace string
	Request   int64
	Name      string
	// Connection is the number the Pane's connection has once the switch succeeds (Model.Connection stepped), which the Gateway
	// records so it can refuse a write asked on an older one.
	Connection int
}

func (SwitchDaemon) cmd() {}

// DaemonSwitched answers SwitchDaemon. Daemon is the connection the Pane now has. A failed switch (Err) leaves the old connection
// in place.
type DaemonSwitched struct {
	Request int64
	Name    string
	Daemon  Daemon
	Err     error
}

func (DaemonSwitched) msg() {}

// DaemonsState is the Daemons Page's state. The list is read again on every entry.
type DaemonsState struct {
	Loading    bool
	Err        error
	Entries    []DaemonEntry
	ConfigPath string
	Cursor     int
	// Switching is the daemon being connected to, "" when no switch is out. It outlives leaving the Page, because the answer still
	// changes the Pane's connection.
	Switching string
	// focusName is the entry the cursor goes to when the next read lands, set by a write.
	focusName string
	// reads numbers the list reads, switches the switches and writes the writes to kata's config; an answer to another is dropped.
	reads, switches, writes Latest
}

func (m Model) OnDaemons() bool { return m.Page == PageDaemons }

var daemonsMode = sidebarMode(ModeDaemons)

func enterDaemons(m Model) (Model, []Cmd) {
	d := m.Daemons
	m.Daemons = DaemonsState{reads: d.reads, Loading: true, Switching: d.Switching, switches: d.switches, writes: d.writes}
	return m, []Cmd{LoadDaemons{Request: m.Daemons.reads.Ask(), Workspace: m.Workspace}}
}

// clearDaemons drops what the Page held and every list read still out; a switch still out is kept.
func clearDaemons(m Model) Model {
	d := m.Daemons
	m.Daemons = DaemonsState{reads: d.reads.Discarded(), Switching: d.Switching, switches: d.switches, writes: d.writes}
	return m
}

// errDaemonSwitching is why a federation run does not start while a daemon switch is out: the switch's answer would drop the run's.
var errDaemonSwitching = errors.New("a daemon switch is still connecting; wait for it before changing federation")

// switchSelectedDaemon is Enter: it connects this Pane to the daemon under the cursor. A switch already out is waited for.
func switchSelectedDaemon(m Model) (Model, []Cmd) {
	d := &m.Daemons
	entry := m.SelectedDaemon()
	if entry == nil || d.Switching != "" {
		return m, nil
	}
	if m.federationOut > 0 {
		return m.fail("Wait for the federation run to finish."), nil
	}
	d.Switching = entry.Name
	return m, []Cmd{SwitchDaemon{Workspace: m.Workspace, Request: d.switches.Ask(), Name: entry.Name, Connection: m.Connection + 1}}
}

func updateDaemons(m Model, msg Msg) (Model, []Cmd, bool) {
	switch msg := msg.(type) {
	case DaemonsLoaded:
		d := &m.Daemons
		if !d.reads.IsCurrent(msg.Request) {
			return m, nil, true
		}
		d.Loading, d.Err = false, msg.Err
		if msg.Err != nil {
			return m, nil, true
		}
		d.Entries, d.ConfigPath = slices.Clone(msg.Entries), msg.ConfigPath
		d.Cursor = max(slices.IndexFunc(d.Entries, func(e DaemonEntry) bool { return e.Current }), 0)
		if d.focusName != "" {
			d.Cursor = max(slices.IndexFunc(d.Entries, func(e DaemonEntry) bool { return e.Name == d.focusName }), 0)
		}
		d.focusName = ""
		return m, nil, true
	case DaemonSwitched:
		next, cmds := daemonSwitched(m, msg)
		return next, cmds, true
	}
	return updateDaemonWrites(m, msg)
}

// daemonSwitched ends a switch. A failure says why and changes nothing else. A success starts the Pane over on the new daemon: what
// it held of the old one (the Collection and Pages, every cache, every card and form, the Drafts, the Undo history, the event
// stream) goes, and the Project is read again, which reads the first snapshot and follows the new daemon's events. Every request
// counter steps, so an answer asked of the old daemon is dropped when it arrives. Drafts live in memory only and are keyed by an
// Issue's uid, which a replica shares with its hub, so one kept would send the old daemon's text to the new one: they are dropped,
// and the Notice names them, with every other card that held typed work and each action that was not sent.
func daemonSwitched(m Model, msg DaemonSwitched) (Model, []Cmd) {
	if !m.Daemons.switches.IsCurrent(msg.Request) {
		return m, nil
	}
	m.Daemons.Switching = ""
	if msg.Err != nil {
		m = m.fail(Cannot("connect to", oneLine(msg.Name), msg.Err))
		m.failedSwitch = m.Notice
		return m, nil
	}
	work, refused := m.typedWork(), m.notSent
	old := m.namesBefore()
	m.Connection++
	m = m.leavePage()
	m.Create, m.pending, m.etag, m.etagQuery = CreateState{}, "", "", SnapshotQuery{}
	m.CloseForm, m.DatesForm, m.RecurrenceForm, m.JobForm, m.Backfill = CloseFormState{}, DatesFormState{}, RecurrenceFormState{}, JobFormState{}, BackfillState{}
	m.FieldForm, m.MoveProject, m.afterMove, m.Moving, m.moveAnswered = FieldFormState{}, MoveProjectState{}, nil, "", false
	m.DeleteForm, m.TokenForm, m.RevokeCard, m.AgentCard, m.AgentMessage = DeleteFormState{}, TokenFormState{}, RevokeState{}, AgentCardState{}, AgentMessageState{}
	m.DaemonForm, m.DaemonRemove = DaemonFormState{}, DaemonRemoveState{}
	m.Embeddings, m.EmbeddingsCard = m.Embeddings.forDaemon(), EmbeddingsCardState{}
	m.Versions = m.Versions.forDaemon()
	m.AskUnlink, m.AttachmentCopy = nil, AttachmentCopyState{}
	m.Drafts, m.docEdit, m.docEnded = nil, nil, nil
	m.Project, m.Bound, m.Daemon = Project{}, false, msg.Daemon
	m.Snapshot, m.Relationships, m.Issues, m.SelectedUID, m.Groups, m.ExpandedUIDs = Snapshot{}, nil, nil, "", nil, nil
	m.Loading, m.Err = true, nil
	m.Collection, m.Collections, m.CollectionCursor, m.SidebarLevel = InboxCollection(), nil, 0, MenuViews
	m.Picker, m.ProjectForm = PickerState{}, ProjectFormState{}
	m.ViewForm, m.ActiveView, m.Views.Deleting = ViewFormState{}, ActiveView{}, "" // views.toml is the machine's, not the daemon's
	m.Focus, m.HelpOpen, m.EditorUID = ColumnList, false, ""
	m.Filters, m.DefaultFilters, m.Search, m.IDSearch, m.FilterForm = Filters{}, Filters{}, SearchState{}, IDSearch{}, FilterFormState{}
	m = m.withoutRanked()
	m.IssueDetail = m.IssueDetail.cleared()
	m.Board = BoardState{menuGen: m.Board.menuGen} // a menu node key Tern may still hold open is not drawn again
	for _, def := range pageDefs {
		if def.reset != nil {
			m = def.reset(m, "")
		}
	}
	// Jobs.Writing waits on an answer the old daemon's write never brings to the new one. goneAgentClears stays: it is per host, and what it
	// holds as cleared must not be asked again.
	m.Jobs.Writing, m.notSent, m.lateNotSent, m.lateFailed, m.lateShown, m.lateBase, m.old = "", nil, nil, nil, "", "", old
	m.Attention = AttentionState{reads: m.Attention.reads.Discarded()}
	// The writes out on agents' requests went to the old daemon, so the new daemon's Attention Page does not wait on them: their
	// answers then find nothing counted. An answer asked on the old connection (staleConnection) changes nothing: it sends no clear to the new
	// daemon and costs it no Attention read. The sender the old daemon wrote on a request is not the new one's either.
	m.agentWrites, m.agentSender = nil, ""
	// A drive out on the old daemon is answered as an older connection's and dropped: it no longer holds the next drive back.
	m.teamDrive = teamDriveState{}
	// The same for runs: what was asked of the old daemon changes nothing on the new one.
	m.Crunch, m.crunchDrive, m.crunchOut = CrunchCardState{}, teamDriveState{}, nil
	m.CrunchPage = CrunchPageState{}
	m.uidAsked = false
	// A failed exit raise is for an Issue of the old daemon; its statuses are gone, so no retry may go to the new one.
	m.AgentAttention = slices.Clone(m.AgentAttention)
	for i := range m.AgentAttention {
		m.AgentAttention[i].Failed, m.AgentAttention[i].Fails = false, 0
	}
	m.AgentClose = m.AgentClose.forDaemon()
	m = clearCredentials(clearFederation(m))
	m.IssueScoped, m.VerifiedSenders, m.ReadOnly, m.accountAnswered, m.accountReads = false, false, false, false, m.accountReads.Discarded()
	m.Undo = UndoHistory{nextID: m.Undo.nextID}.cleared("connected to a different daemon")
	m.LiveState = LiveState{
		StreamGeneration: m.StreamGeneration + 1, snapshotReads: m.snapshotReads.Discarded(),
		wakeGeneration: m.wakeGeneration, resubscribe: true,
	}
	m = m.say(switchNotice(msg.Name, work, refused))
	m.switchNotice = m.Notice
	account := askAccount(&m)
	// The agents the Pane started on the daemon it is back on get their records and their waiting removals; the ones of the daemon it
	// left wait for the next switch to them.
	return m, []Cmd{LoadProject{Workspace: m.Workspace, Switched: true, Connection: m.Connection}, ReconcileAgents{Connection: m.Connection, Workspace: m.Workspace, PaneBlock: m.PaneBlock}, account}
}

func moveDaemon(m Model, action Action) Model {
	moveCursor(&m.Daemons.Cursor, len(m.Daemons.Entries), action)
	return m
}

func (m Model) SelectedDaemon() *DaemonEntry { return rowAt(m.Daemons.Entries, m.Daemons.Cursor) }

// DaemonsNotice is what stands in place of the list. Empty says the catalog names no daemon, which the view draws as an empty
// state; Err says a failure and Pending that the text is a line of progress.
type DaemonsNotice struct {
	Text, Detail        string
	Err, Empty, Pending bool
}

// Notice is what stands in place of the list: loading, a failed read, or the empty catalog; false when the list is shown.
func (d DaemonsState) Notice() (DaemonsNotice, bool) {
	switch {
	case d.Loading:
		return DaemonsNotice{Text: Progress("Loading", "daemons"), Pending: true}, true
	case d.Err != nil:
		return DaemonsNotice{Text: Cannot("read", "the daemon catalog", d.Err), Err: true}, true
	case len(d.Entries) == 0:
		return DaemonsNotice{Text: "No named daemons", Detail: "A daemon is a kata server you can switch to.", Empty: true}, true
	}
	return DaemonsNotice{}, false
}

// SwitchingLine is what the Page says while a switch is out, "" when none is.
func (d DaemonsState) SwitchingLine() string {
	if d.Switching == "" {
		return ""
	}
	return Progress("Connecting to", oneLine(d.Switching))
}

// Label is the entry's name on one line, as the table's Name cell shows it.
func (e DaemonEntry) Label() string { return oneLine(e.Name) }

// Where is the entry's endpoint on one line, as the table's Endpoint cell shows it.
func (e DaemonEntry) Where() string { return oneLine(e.Endpoint) }

// Auth is the entry's authentication in words: "token" or "no token".
func (e DaemonEntry) Auth() string {
	if e.Token {
		return "token"
	}
	return "no token"
}

// State is the table's State cell: "current" for the daemon this Pane talks to, else empty.
func (e DaemonEntry) State() string {
	if e.Current {
		return "current"
	}
	return ""
}

func daemonSelected(m Model) bool { return m.SelectedDaemon() != nil }

var daemonsRows = []actionEntry{
	{action: NewDaemon, modes: []Mode{ModeDaemons}, keys: keys("n", "n"), help: "new", footer: []Mode{ModeDaemons}, sheet: []sheetLine{{sheetLettered, 11, "Add a daemon"}}, handle: newDaemonForm},
	{action: EditDaemon, modes: []Mode{ModeDaemons}, keys: keys("e", "e"), help: "edit", footer: []Mode{ModeDaemons}, sheet: []sheetLine{{sheetLettered, 12, "Edit the daemon"}}, handle: editDaemonForm, when: daemonSelected},
	{action: RemoveDaemonAction, modes: []Mode{ModeDaemons}, keys: keys("x", "x"), help: "remove", footer: []Mode{ModeDaemons}, sheet: []sheetLine{{sheetLettered, 13, "Remove the daemon"}}, handle: askRemoveDaemon, when: daemonSelected},
	{action: SwitchDaemonAction, modes: []Mode{ModeDaemons}, keys: keys("enter", "enter"), help: "switch", footer: []Mode{ModeDaemons}, footerKey: "enter", sheet: []sheetLine{{sheetLettered, 10, "Switch to this daemon"}}, handle: switchSelectedDaemon},
	letteredBackRow(ModeDaemons, letteredBack),
}
