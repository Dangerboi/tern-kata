package model

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// The Attention Page lists the open Issues across every Project on the daemon that need attention, grouped as kata's web UI
// groups them: Stuck, Needs a human, Requests (held for the Pane's Inbox address) and Needs review. It acts on no Project: its
// state survives Project and Collection changes, and it is one full-width list.

// AttentionRequest is one Issue that needs attention. Group is the kind of its first reason, which places it under a heading;
// Reasons are all of them. Priority, Labels, Metadata and Revision are what a move of its card needs. Slot is the first request
// reason's notification slot as the shared slot reader decodes it, its Raw the stored value as read; it is empty when the
// Issue has none.
type AttentionRequest struct {
	IssueUID    string
	ProjectID   int64
	ProjectName string
	ShortID     string
	Title       string
	Updated     time.Time
	Group       string
	Reasons     []AttentionReason
	Priority    *int64
	Labels      []string
	Metadata    map[string]any
	Revision    int64
	Slot        NotificationSlot
}

func (r AttentionRequest) QualifiedID() string { return r.ProjectName + "#" + r.ShortID }

// Sender is who sent the Issue's request, empty when it holds none.
func (r AttentionRequest) Sender() string {
	if r.Slot.From == "" {
		return ""
	}
	if r.Slot.Teammate == "" {
		return ActorName(r.Slot.From)
	}
	return ActorName(r.Slot.From) + "/" + r.Slot.Teammate
}

// Issue is the Issue as far as the attention rules and a move of its card read it.
func (r AttentionRequest) Issue() Issue {
	return Issue{UID: r.IssueUID, Status: "open", Labels: r.Labels, Metadata: r.Metadata, Priority: r.Priority, Revision: r.Revision, ProjectID: r.ProjectID}
}

const commentHandleLen = 6

func (r AttentionRequest) CommentHandle() string {
	return CommentHandle(r.Slot.Re)
}

// CommentHandle is the handle of the comment with the ULID (or handle) id as kata prints it: "c:" and the last six characters of
// the ULID in lower case; empty for a blank id.
func CommentHandle(id string) string {
	handle := strings.ToLower(strings.TrimSpace(id))
	if handle == "" {
		return ""
	}
	if len(handle) > commentHandleLen {
		handle = handle[len(handle)-commentHandleLen:]
	}
	return "c:" + handle
}

func (r AttentionRequest) FirstLine() string {
	return firstLine(r.Slot.Message)
}

// LoadAttention asks for every open Issue of the daemon that needs attention for the viewer Actor reading Address. Request numbers
// the asks: an answer to an older one is dropped.
type LoadAttention struct {
	Workspace string
	Address   string
	Actor     string
	Request   int64
}

func (LoadAttention) cmd() {}

// AttentionLoaded holds the requests in the order the Page lists them: by group, then priority, title and uid.
type AttentionLoaded struct {
	Request  int64
	Requests []AttentionRequest
	Err      error
}

func (AttentionLoaded) msg() {}

// ClearAttention marks an Issue handled: Plan (the attention signals cleared, nothing claimed or released) is applied as a Board
// move is, guarded on the Issue's Revision as the Page read it. The write is attributed to Actor.
type ClearAttention struct {
	Connection int
	Workspace  string
	ProjectID  int64
	UID        string
	Revision   int64
	Plan       BoardMovePlan
	Actor      string
}

func (ClearAttention) cmd() {}

// AttentionCleared answers ClearAttention for the Issue with UID. Changed says the Issue changed since the Page showed it, so
// the clear stopped.
type AttentionCleared struct {
	Connection int
	UID        string
	Changed    bool
	Err        error
	// NotSent says the Gateway never sent the write: the Pane had switched daemons since it was asked. It counts as answered and is
	// no failure, and costs no read.
	NotSent bool
}

func (AttentionCleared) msg() {}

const AttentionChangedNotice = "Cannot mark it handled: it changed meanwhile."

type AttentionSelectMsg struct{ UID string }

func (AttentionSelectMsg) msg() {}

type AttentionOpenMsg struct{ UID string }

func (AttentionOpenMsg) msg() {}

// AttentionState is the Attention Page's state. It is not saved: a Pane starts on the Issues Page.
type AttentionState struct {
	Requests []AttentionRequest
	// Loaded says a read has answered well; Err is the last read's failure, with Requests kept.
	Loaded   bool
	Err      error
	Selected string
	Loading  bool
	// throttled says a count read went out while the Page was hidden and its pause has not ended; owed says an event came meanwhile,
	// so one more read follows the pause. tickSeq numbers the pauses.
	throttled, owed bool
	tickSeq         int
	// Clearing holds the Issue uids of the requests whose clear is out; keys on those rows wait.
	Clearing []string
	// reads numbers the reads asked for; one more follows an answer when events arrived while a read was out.
	reads Latest
}

func (m Model) OnAttention() bool { return m.Page == PageAttention }

// NeedsYou is what the Pane puts on Tern's needs-you card: Items are one per request on it, its Issue and its words, so a new
// request on an Issue already on the card is a new item; Line is the card's one line and Title the label Tern puts before the
// line in the Notification Center and a system notification. No Items means no card.
type NeedsYou struct {
	Items       []string
	Line, Title string
}

// NeedsCardTern is the oldest Tern that draws a needs-you card; the Pane reports none to an older one.
const NeedsCardTern = "v0.9.52"

// NeedsYou is the card for the requests held for the Inbox address, the Attention Page's Requests, which include every held or
// failed run the worker reports to its Issue's owner (or author). An Issue that is only stuck, needs a human or needs review
// carries no request for anyone in particular and makes no card, and neither does the request this Pane raised for an agent of
// its own that waits, which Tern shows a card for itself. The line names the Issue updated last: its ref and the first line of
// its request, after the count when there are several; the title names the daemon. Until a read of the Page has answered on the
// current daemon there is no card.
func (m Model) NeedsYou() NeedsYou {
	needs := NeedsYou{Title: "kata Attention"}
	if daemon := cmp.Or(oneLine(m.Daemon.Name), string(m.Daemon.Kind)); daemon != "" {
		needs.Title += " · " + daemon
	}
	if !m.Attention.Loaded {
		return needs
	}
	var newest *AttentionRequest
	var why string
	for i := range m.Attention.Requests {
		request := &m.Attention.Requests[i]
		at := slices.IndexFunc(request.Reasons, func(r AttentionReason) bool { return r.Kind == AttentionRequestKind })
		if at < 0 || m.raisedForWaitingAgent(*request) {
			continue
		}
		needs.Items = append(needs.Items, request.IssueUID+"\n"+request.Reasons[at].Message)
		if newest == nil || request.Updated.After(newest.Updated) {
			newest, why = request, request.Reasons[at].Message
		}
	}
	if newest == nil {
		return needs
	}
	needs.Line = newest.QualifiedID() + ": " + firstLine(why)
	if n := len(needs.Items); n > 1 {
		needs.Line = Count(n, "Issue", "") + " need you. Newest, " + needs.Line
	}
	return needs
}

// NeedsVersion changes whenever an input of NeedsYou does, so a caller that shows the card recomputes it only when this differs
// from the version it last showed.
func (m Model) NeedsVersion() uint64 { return m.needsVersion }

// needsInputsChanged says the step from prev to next changed what NeedsYou reads: the daemon's name and kind, the Page's Loaded
// flag and Requests, the writes out (agentWrites) and the Pane's AgentAttention records. Requests and agentWrites are only ever
// replaced by a copy (every writer clones before it changes one), so a different backing array or length is a change; the
// records are compared by value, as they are few and changed in place after a clone.
func needsInputsChanged(prev, next Model) bool {
	return prev.Daemon.Name != next.Daemon.Name || prev.Daemon.Kind != next.Daemon.Kind ||
		prev.Attention.Loaded != next.Attention.Loaded ||
		!sameBacking(prev.Attention.Requests, next.Attention.Requests) ||
		!sameBacking(prev.agentWrites, next.agentWrites) ||
		!slices.EqualFunc(prev.AgentAttention, next.AgentAttention, func(a, b RaisedAttention) bool {
			return a.UID == b.UID && a.ProjectID == b.ProjectID && a.Message == b.Message && a.Exited == b.Exited && a.Failed == b.Failed && a.GaveUp == b.GaveUp &&
				a.From == b.From && slices.Equal(a.Seen, b.Seen)
		})
}

func sameBacking[T any](a, b []T) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// raisedForWaitingAgent says the Issue's request holds words this Pane wrote for an agent of its own: words of a raise or clear
// kata has not answered yet (agentWrite), or of the raise it keeps for an agent that waits (its own words, or another Pane's
// agent's seen waiting on the Issue). The request for an agent that exited leaving its Issue open is not left off once the writes
// are answered, as no agent is left to show a card for it; the waiting words it replaces still are, until a read shows the
// replacement.
func (m Model) raisedForWaitingAgent(request AttentionRequest) bool {
	words := request.Slot.Message
	if slices.ContainsFunc(m.agentWrites, func(w agentWrite) bool { return w.UID == request.IssueUID && slices.Contains(w.Words, words) }) {
		return true
	}
	i := m.raisedIndex(request.IssueUID)
	if i < 0 {
		return false
	}
	r := m.AgentAttention[i]
	return slices.Contains(r.shown(), words) && !(r.Exited && words == r.Message)
}

// withoutStaleRow takes uid off the Attention Page when its request holds one of words that no raise this Pane keeps holds (an
// exited agent's request is kept, and so are words a raise still carries), as a successful clear does there.
func (m Model) withoutStaleRow(uid string, words []string) Model {
	kept := func(message string) bool {
		r := m.raisedIndex(uid)
		return r >= 0 && slices.Contains(m.AgentAttention[r].shown(), message)
	}
	i := slices.IndexFunc(m.Attention.Requests, func(q AttentionRequest) bool {
		return q.IssueUID == uid && slices.Contains(words, q.Slot.Message) && !kept(q.Slot.Message)
	})
	if i < 0 {
		return m
	}
	row := max(m.attentionIndex(), 0)
	m.Attention.Requests = slices.Delete(slices.Clone(m.Attention.Requests), i, i+1)
	if m.Attention.Selected == uid {
		m.Attention.Selected = ""
	}
	return m.settleAttentionSelection(row)
}

// InboxAddress is the address whose requests the Page reads: KATA_INBOX_USER when it is not blank, else the Pane's actor, checked
// by kata's recipient rules. The error names why it is refused.
func (m Model) InboxAddress() (string, error) {
	raw := strings.TrimSpace(m.InboxUser)
	if raw == "" {
		raw = m.Actor
	}
	return NormalizeRecipient(raw)
}

// AttentionHeader is the scope the Page's heading adds to its count: whose requests these are. It is empty when the address is
// refused.
func (m Model) AttentionHeader() string {
	address, err := m.InboxAddress()
	if err != nil {
		return ""
	}
	return "for " + address
}

func (m Model) SelectedAttention() (AttentionRequest, bool) {
	i := m.attentionIndex()
	if i < 0 {
		return AttentionRequest{}, false
	}
	return m.Attention.Requests[i], true
}

func (m Model) attentionIndex() int {
	return slices.IndexFunc(m.Attention.Requests, func(r AttentionRequest) bool { return r.IssueUID == m.Attention.Selected })
}

// askAttention reads the requests again, whatever asked (entering the Page, ctrl+r, a clear's answer, a daemon change, the stream
// opening): at most one read is out, and a request meanwhile costs one more read after its answer. A refused address reads nothing.
func askAttention(m Model) (Model, []Cmd) {
	address, err := m.InboxAddress()
	if err != nil {
		return m, nil
	}
	request, ok := m.Attention.reads.Queue()
	if !ok {
		return m, nil
	}
	m.Attention.Loading = true
	return m, []Cmd{LoadAttention{Workspace: m.Workspace, Address: address, Actor: m.Actor, Request: request}}
}

// attentionChangesTheCount says a stream event of this type can add, change or clear a request: any Issue or Project event, and
// the stream's reset.
func attentionChangesTheCount(eventType string) bool {
	return strings.HasPrefix(eventType, "issue.") || strings.HasPrefix(eventType, "project.") || eventType == "sync.reset_required" || eventType == OversizedEvent
}

// attentionLoaded applies the answer to the latest read. A failed read keeps the requests held; a good one replaces them and
// keeps the selection on the same Issue, else on the row now at its place.
func attentionLoaded(m Model, msg AttentionLoaded) (Model, []Cmd) {
	current, again := m.Attention.reads.Answer(msg.Request)
	if !current {
		if again {
			return askAttentionAgain(m)
		}
		return m, nil
	}
	m.Attention.Loading = false
	m.Attention.Err = msg.Err
	if msg.Err == nil {
		row := max(m.attentionIndex(), 0)
		m.Attention.Requests, m.Attention.Loaded = msg.Requests, true
		m = m.settleAttentionSelection(row)
	}
	if again {
		return askAttentionAgain(m)
	}
	return m, nil
}

func (m Model) settleAttentionSelection(row int) Model {
	switch {
	case len(m.Attention.Requests) == 0:
		m.Attention.Selected = ""
	case m.attentionIndex() < 0:
		m.Attention.Selected = m.Attention.Requests[min(row, len(m.Attention.Requests)-1)].IssueUID
	}
	return m
}

func moveAttention(m Model, action Action) Model {
	count := len(m.Attention.Requests)
	if count == 0 {
		return m
	}
	m.Attention.Selected = m.Attention.Requests[movedIndex(m.attentionIndex(), count, listPage, action)].IssueUID
	return m
}

func clearAttention(m Model) (Model, []Cmd) {
	request, ok := m.SelectedAttention()
	if !ok || m.attentionClearing(request.IssueUID) {
		return m, nil
	}
	plan := ClearSignals(request.Issue(), ColumnOpen, m.BoardViewer())
	m.Attention.Clearing = slices.Concat(m.Attention.Clearing, []string{request.IssueUID})
	return m, []Cmd{ClearAttention{Workspace: m.Workspace, ProjectID: request.ProjectID, UID: request.IssueUID, Revision: request.Revision, Plan: plan, Actor: m.Actor, Connection: m.Connection}}
}

func (m Model) attentionClearing(uid string) bool { return slices.Contains(m.Attention.Clearing, uid) }

// attentionCleared applies the answer to a clear. Success takes the row off the list; a request changed meanwhile, or a failure,
// says so in a Notice. All but success read again, which shows what is held now, and so does success, to confirm.
func attentionCleared(m Model, msg AttentionCleared) (Model, []Cmd) {
	m.Attention.Clearing = slices.DeleteFunc(slices.Clone(m.Attention.Clearing), func(uid string) bool { return uid == msg.UID })
	if msg.NotSent {
		return m, nil
	}
	switch {
	case msg.Err != nil:
		m = m.fail(Cannot("mark", "it handled", msg.Err))
	case msg.Changed:
		m = m.fail(AttentionChangedNotice)
	default:
		// A read already out may have been answered before the clear landed, and would put the row back: its answer is dropped,
		// and the read below goes out at once instead of after it.
		m.Attention.reads.Supersede()
		row := max(m.attentionIndex(), 0)
		m.Attention.Requests = slices.DeleteFunc(slices.Clone(m.Attention.Requests), func(r AttentionRequest) bool { return r.IssueUID == msg.UID })
		if m.Attention.Selected == msg.UID {
			m.Attention.Selected = ""
		}
		m = m.settleAttentionSelection(row)
	}
	return askAttention(m)
}

func openAttention(m Model) (Model, []Cmd) {
	request, ok := m.SelectedAttention()
	if !ok || m.attentionClearing(request.IssueUID) {
		return m, nil
	}
	m = m.leavePage()
	// A request that names a comment opens on its Comments tab with that comment under the cursor, the landing a Reply's
	// reference to its parent comment uses: a comment that is gone leaves the cursor on the first comment.
	var landing *jumpEntry
	if request.Slot.Re != "" {
		landing = &jumpEntry{tab: TabComments, row: rowID{RowComment, request.Slot.Re}, hasRow: true}
	}
	if m.SelectedUID == request.IssueUID {
		return m.landHere(landing).focusDetail(), nil
	}
	if target, listed := m.catalogProject(request.ProjectID); listed && !(m.Collection.IsProject() && m.Collection.ProjectUID == target.Project.UID) {
		return m.crossJump(request.IssueUID, target, landing)
	}
	return m.jumpWithin(request.IssueUID, landing), nil
}

// landHere puts the cursor on a landing in the Issue already selected: at once when its detail is shown and holds the landing's
// row, else when the Issue arrives. A row the shown detail lacks may have been added since it was read, so the landing stays
// pending through a fresh read, which alone decides that the row is gone.
func (m Model) landHere(landing *jumpEntry) Model {
	if landing == nil {
		return m
	}
	landing.uid, m.landedOn = m.SelectedUID, m.SelectedUID
	m.tab, m.landing = landing.tab, landing
	if m.DetailIssueUID() != m.SelectedUID {
		return m
	}
	if landing.hasRow && !m.withRows().hasRow(landing.row) {
		m.stale = true
		return m
	}
	return m.arrived(rowID{}, false)
}

func (m Model) hasRow(id rowID) bool {
	return slices.ContainsFunc(m.rows.items, func(r DetailItem) bool { return r.Kind == id.kind && r.Key == id.key })
}

func (m Model) catalogProject(id int64) (CatalogProject, bool) {
	for _, entry := range m.Snapshot.Catalog {
		if entry.Project.ID == id {
			return entry, true
		}
	}
	return CatalogProject{}, false
}

// WaitAttention is the pause of AttentionCountEvery after a read of the Attention count while the Page is hidden; its answer
// AttentionTick lets the next one go.
type WaitAttention struct{ Seq int }

func (WaitAttention) cmd() {}

type AttentionTick struct{ Seq int }

func (AttentionTick) msg() {}

// AttentionCountEvery is how often at most the hidden Attention count reads the daemon's open Issues.
const AttentionCountEvery = 10 * time.Second

// askAttentionCount is askAttention for an event while the Page may be hidden: the read of every open Issue goes out at once, and
// further events wait for one trailing read after AttentionCountEvery. The shown Page reads on every event.
func askAttentionCount(m Model) (Model, []Cmd) {
	if m.OnAttention() {
		return askAttention(m)
	}
	if m.Attention.throttled {
		m.Attention.owed = true
		return m, nil
	}
	m, cmds := askAttention(m)
	if len(cmds) > 0 {
		m.Attention.throttled = true
		m.Attention.tickSeq++
		cmds = append(cmds, WaitAttention{Seq: m.Attention.tickSeq})
	}
	return m, cmds
}

// askAttentionAgain is the read an answer owes for what was asked while it was out. A hidden Page waits out the pause first, so a
// steady stream of events never reads more than once per AttentionCountEvery.
func askAttentionAgain(m Model) (Model, []Cmd) {
	if m.OnAttention() || !m.Attention.throttled {
		return askAttentionCount(m)
	}
	m.Attention.owed = true
	return m, nil
}

func attentionTick(m Model, msg AttentionTick) (Model, []Cmd) {
	if msg.Seq != m.Attention.tickSeq {
		return m, nil
	}
	m.Attention.throttled = false
	if m.Attention.owed {
		m.Attention.owed = false
		return askAttentionCount(m)
	}
	return m, nil
}

func updateAttention(m Model, msg Msg) (Model, []Cmd, bool) {
	switch msg := msg.(type) {
	case AttentionLoaded:
		next, cmds := attentionLoaded(m, msg)
		return next, cmds, true
	case AttentionCleared:
		next, cmds := attentionCleared(m, msg)
		return next, cmds, true
	case AttentionTick:
		next, cmds := attentionTick(m, msg)
		return next, cmds, true
	case AgentMessageSent:
		next, cmds := agentMessageSent(m, msg)
		return next, cmds, true
	case AttentionSelectMsg:
		m.Attention.Selected, m.Focus = msg.UID, ColumnList
		return m, nil, true
	case AttentionOpenMsg:
		if m.CurrentMode() == ModeAttention && slices.ContainsFunc(m.Attention.Requests, func(r AttentionRequest) bool { return r.IssueUID == msg.UID }) {
			m.Attention.Selected, m.Focus = msg.UID, ColumnList
			next, cmds := openAttention(m)
			return next, cmds, true
		}
		return m, nil, true
	}
	return m, nil, false
}

var attentionRows = []actionEntry{
	{action: OpenAttentionRequest, modes: []Mode{ModeAttention}, keys: keys("enter", "enter"), help: "open", footer: []Mode{ModeAttention}, footerKey: "enter", sheet: []sheetLine{{sheetAttention, 3, "Open the request's Issue"}}, handle: openAttention},
	{action: ClearAttentionRequest, modes: []Mode{ModeAttention}, keys: keys("c", "c"), help: "handled", footer: []Mode{ModeAttention}, sheet: []sheetLine{{sheetAttention, 4, "Mark the Issue handled"}}, handle: clearAttention},
	{action: MessageAgent, modes: []Mode{ModeAttention}, keys: keys("m", "m"), help: "message agent", footer: []Mode{ModeAttention}, sheet: []sheetLine{{sheetAttention, 5, "Message the agent"}}, handle: openAgentMessage},
	{action: QuickReplyAgent, modes: []Mode{ModeAttention}, keys: keys("r", "r"), help: "quick reply", footer: []Mode{ModeAttention}, sheet: []sheetLine{{sheetAttention, 6, "Send a quick reply"}}, handle: openAgentQuickReply},
	{action: UndoAction, modes: []Mode{ModeAttention}, keys: keys("u", "u"), help: "undo", footer: []Mode{ModeAttention}, sheet: []sheetLine{{sheetAttention, 8, "Undo the delete"}}, handle: startUndo, when: newestUndoIsDelete},
	{action: ReloadAttention, modes: []Mode{ModeAttention}, keys: keys("ctrl+r", "ctrl+r", "meta+r", ""), help: "reload", sheet: []sheetLine{{sheetAttention, 7, "Read the requests again"}}, handle: askAttention},
}
