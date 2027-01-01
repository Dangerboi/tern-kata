package model

import (
	"cmp"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Dangerboi/tern-kata/internal/program"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

type AgentPlacement string

const (
	// AgentSplit is the Agent card's `s`: a split right of the kata Pane.
	AgentSplit AgentPlacement = "split"
	// AgentTab is the Agent card's `t`: a new tab.
	AgentTab AgentPlacement = "tab"
	// AgentBackground is the Agent card's `g`: a tab of the hidden session AgentSession, until the user opens it.
	AgentBackground AgentPlacement = "background"
)

// words is the placement's name, as the Agent card's where column writes it, and as a Notice says where the agent went. A
// placement not kept ("") reads as a split.
func (p AgentPlacement) words() (name, notice string) {
	switch p {
	case AgentTab:
		return string(AgentTab), "a new tab"
	case AgentBackground:
		return string(AgentBackground), "the background"
	}
	return string(AgentSplit), "a split"
}

const AgentSession = "kata agents"

// OpenAgentCardAction is `w`: it opens the Agent card on the selected Issue. On a closed Issue `w` first asks for the Issue's worktree
// and opens the card only when it has one (IssueRefusal still names the refusal when it has none); the context menu's Agents row,
// which acts as `w`, therefore skips IssueRefusal (view/context_menu.go) and leaves the answer to `w`.
const OpenAgentCardAction Action = "open-agent-card"

// AgentEntry is one line of agents.json, the Agent mapping: an agent this host's Panes started, found again by its block id.
type AgentEntry struct {
	IssueUID string `json:"issue_uid"`
	IssueRef string `json:"issue_ref"`
	// ProjectID is the Issue's Project, which the Attention request's write needs; 0 in an entry written before it was kept.
	ProjectID int64     `json:"project_id,omitempty"`
	Block     string    `json:"block"`
	StartedAt time.Time `json:"started_at"`
	// PromptFile is the file the agent was started with; it goes when the entry does.
	PromptFile string `json:"prompt_file"`
	// Teammate is the agent's name from agent.toml when it started, which its Attention requests carry; "" in an entry written before it was kept.
	Teammate string `json:"teammate,omitempty"`
	// PaneBlock is the block id of the kata Pane that started the agent; "" when that Pane could not name itself.
	PaneBlock string `json:"pane_block"`
	// Background says the agent belongs in the hidden session; Open says it is out of it right now.
	Background bool `json:"background"`
	Open       bool `json:"open"`
	// MovedFrom is the block the agent was started in while its entry is in another, where its line was run again; "" otherwise.
	// The exit of any block but the entry's is then that of an earlier run.
	MovedFrom string `json:"moved_from,omitempty"`
	// Placement is where the agent was started, split or tab; "" in an entry written before it was kept, which reads as a split.
	Placement AgentPlacement `json:"placement,omitempty"`
	// Program is the agent's program, "" for omp and in an entry written before it was kept; Runs reads it.
	Program program.Program `json:"program,omitempty"`
	// SessionID is the session the program was started with, "" when it chooses its own.
	SessionID string `json:"session_id,omitempty"`
	// Address is the agent's own Agent address, <actor>/<name>-<block>, when it loads tern-kata's omp extension, which delivers what
	// is written to it; "" when it does not.
	Address string `json:"address,omitempty"`
	// NoAddress says why an agent has no Address; "" in an entry that has one or was written before it was kept.
	NoAddress AgentNoAddress `json:"no_address,omitempty"`
	// MessageFrom is the actors, besides the agent's own, whose messages it acts on (agent.toml's message_from when it started),
	// comma-separated as the wrapper passes them to its extension, so an entry stays comparable; MessageFromActors lists them. The
	// sender rule checks a message's sender against them.
	MessageFrom string `json:"message_from,omitempty"`
	// Actor is the Pane's actor when it started the agent, the one its Agent address and its record carry; "" in an entry written before it was kept.
	Actor string `json:"actor,omitempty"`
	// AddressUsedBy is the host name of another host whose Agent record already held this agent's Address when it started, so the agent
	// published no record of its own and stays local; "" when it published one.
	AddressUsedBy string `json:"address_used_by,omitempty"`
	// Coordinator is the Agent address of the coordinator of the team that started the agent as a child; "" for an agent no team started.
	Coordinator string `json:"coordinator,omitempty"`
	// Worktree, Branch and Backend say where an agent started in an Issue worktree works: the worktree folder, its branch and the
	// backend that made it (`git` or `ovnfs`); "" for an agent in the shared checkout and in an entry written before they were kept.
	Worktree string        `json:"worktree,omitempty"`
	Branch   string        `json:"branch,omitempty"`
	Backend  worktree.Kind `json:"backend,omitempty"`
	// WorktreeCheckout is the Issue's checkout the worktree was made from; "" in an entry written before it was kept, and in one an older
	// Pane rewrote agents.json without (it does not know the key and drops it). The cleanup then finds the ovnfs worktree by its name and
	// branch alone, without the test that it was made from the Issue's checkout.
	WorktreeCheckout string `json:"worktree_checkout,omitempty"`
	// DaemonUID and DaemonName say which kata daemon the agent was started on: its instance uid, which compares, and the catalog
	// name it was reached by, which only displays. Every kata write for the agent goes to that daemon alone. "" in an entry written
	// before they were kept, or when the instance read failed at the start: such an entry counts as the current daemon's.
	DaemonUID  string `json:"daemon_uid,omitempty"`
	DaemonName string `json:"daemon_name,omitempty"`
	// MissingSince is when a drive with no Pane first found the agent's block missing from Tern's listing; nil while the block is
	// listed. The drive retires the entry only once the block has stayed missing for HeadlessRetireAfter, so a listing that lacks
	// windows (Tern restoring its panes after a restart, a closed keyed window that keeps its sessions) retires nothing.
	MissingSince *time.Time `json:"missing_since,omitempty"`
	// Extra holds the fields of the entry this binary does not know, so that rewriting agents.json keeps what a newer Pane wrote (the
	// daemon tags, before this binary knew them).
	Extra map[string]json.RawMessage `json:"-"`
}

// HeadlessRetireAfter is how long a block must stay missing from Tern's listing, and how long the host half must have been loaded
// (a drive that does not know when it was is no host half's poll and retires nothing), before a drive with no Pane retires the entry
// of the block or counts it as exited for a Team.
const HeadlessRetireAfter = time.Minute

// agentEntryRecord is AgentEntry without its JSON methods.
type agentEntryRecord AgentEntry

var agentEntryFields = sync.OnceValue(func() map[string]bool { return JSONFieldNames(reflect.TypeFor[agentEntryRecord]()) })

func (e *AgentEntry) UnmarshalJSON(raw []byte) error {
	extra, err := UnmarshalKeepingExtra(raw, (*agentEntryRecord)(e), agentEntryFields())
	e.Extra = extra
	return err
}

func (e AgentEntry) MarshalJSON() ([]byte, error) {
	return MarshalWithExtra(agentEntryRecord(e), e.Extra)
}

// OtherDaemon says tag, the instance uid an agent or team was started on, names a daemon other than current. An untagged entry is the
// current daemon's. A tagged entry while current is empty (the Pane could not read its daemon's uid) counts as another's, so its
// writes wait until the uid is known.
func OtherDaemon(tag, current string) bool { return tag != "" && tag != current }

// OnOtherDaemon says the agent was started on a daemon other than the one whose instance uid is current (see OtherDaemon).
func (e AgentEntry) OnOtherDaemon(current string) bool { return OtherDaemon(e.DaemonUID, current) }

// DaemonLabel is how a daemon is named to a person: its catalog name, or "the unnamed default daemon" for a connection that is not a
// catalog entry.
func DaemonLabel(name string) string { return cmp.Or(oneLine(name), "the unnamed default daemon") }

// daemonWords is "daemon home", or "the unnamed default daemon" for one with no name.
func daemonWords(name string) string {
	if name == "" {
		return DaemonLabel("")
	}
	return "daemon " + DaemonLabel(name)
}

// OtherDaemonRefusal is why `tern-kata message` and `team` do not reach an agent or team of another daemon: it runs on the daemon
// called name, which `--daemon` selects. A daemon that is no catalog entry has no name to select it by.
func OtherDaemonRefusal(name string) string {
	if name == "" {
		return "it runs on another daemon than this one (unnamed)"
	}
	return "it runs on daemon " + DaemonLabel(name) + "; use --daemon " + DaemonLabel(name)
}

// OtherDaemonMessageRefusal is why the Message card and a broadcast do not write to an agent of another daemon.
func OtherDaemonMessageRefusal(name string) string {
	if name == "" {
		return "it runs on another daemon than this one (unnamed): switch to it to message it"
	}
	return "it runs on daemon " + DaemonLabel(name) + ": switch to it to message it"
}

// OnDaemonLine is the marker of an agent started on another daemon, "on daemon home".
func (e AgentEntry) OnDaemonLine() string { return "on " + daemonWords(e.DaemonName) }

// MessageFromActors is the actors in MessageFrom, none for ""; a zero or legacy entry takes messages from its own actor only.
func (e AgentEntry) MessageFromActors() []string {
	if e.MessageFrom == "" {
		return nil
	}
	return strings.Split(e.MessageFrom, ",")
}

// AgentNoAddress is why an agent has no Agent address, so no message reaches it.
type AgentNoAddress string

const (
	// AgentNoMessages is an agent whose program took no messages when it started. The stored word dates from when only omp did.
	AgentNoMessages AgentNoAddress = "not-omp"
)

// runs is the program of an agent from what its entry or record holds: program, else omp, unless no messages reach it, which
// then is a program nobody named.
func runs(p program.Program, noAddress AgentNoAddress) program.Program {
	switch {
	case p != "":
		return p
	case noAddress == AgentNoMessages:
		return program.Other
	}
	return program.Omp
}

// Runs is the agent's program.
func (e AgentEntry) Runs() program.Program { return runs(e.Program, e.NoAddress) }

// StartAgent asks the gateway to start an interactive agent on an Issue. Workspace is the Pane's workspace when the Issue's
// Project is the Binding and "" otherwise; the gateway picks the directory from it, agent.toml and worker.toml. Actor is the
// Pane's actor, the one the agent's Attention requests come from and the only sender whose messages it acts on.
type StartAgent struct {
	// Connection is the daemon connection the start was asked on; the Gateway refuses it once another daemon is installed.
	Connection                        int
	Placement                         AgentPlacement
	IssueUID, IssueRef, IssueTitle    string
	ProjectID                         int64
	ProjectName, Workspace, PaneBlock string
	Actor                             string
	// Coordinator is the Agent address of the coordinator of the team the agent is a child of; Coordinating marks the agent as a
	// team's coordinator (see AgentMessaging).
	Coordinator  string
	Coordinating bool
	// Role carries what the prompt says of the team: the parent's ref for a child, the children and the limit for the coordinator.
	Role TeamRole
	// Worktree starts the agent in the Issue worktree, making it on the first start. WorkBranch is the Issue's `work.branch` as the Pane last
	// read it, "" when it has none.
	Worktree   bool
	WorkBranch string
	// RemoteBranches are the branches the Agent records of other hosts on the Issue name: evidence that work on the Issue's branch
	// happened elsewhere.
	RemoteBranches []string
	// Lead marks the agent as the lead of a Crunch run, started on the run's Issue; nil for every other agent.
	Lead *CrunchLead
	// Worker marks the agent as the one a Crunch run with full agents starts for an Issue, in the worktree the run made for it;
	// nil for every other agent.
	Worker *CrunchWorker
}

// CrunchWorker is what the worker of a Crunch run's Issue is started with.
type CrunchWorker struct {
	// RunUID is the run it works for, and Name the name the run knows it by.
	RunUID, Name string
	// Brief is what the lead wrote for it, Lines the run's fixed lines for the Issue.
	Brief, Lines string
	// LeadAddress is where it reports, "" when the lead has none.
	LeadAddress string
	Worktree    worktree.Result
}

// CrunchLead names the run an agent leads by the uid of the run's Issue.
type CrunchLead struct {
	RunUID string
	// PR and Merge are the run's flags, which change the rules the lead is given.
	PR, Merge bool
}

func (StartAgent) cmd() {}

type AgentStarted struct {
	// Connection is the connection the start was asked on; an answer from an older one is dropped. NotSent says the Gateway refused
	// the start because the Pane had switched daemons since (the agent was not started, or was closed again).
	Connection int
	NotSent    bool
	Placement  AgentPlacement
	IssueRef   string
	Entry      AgentEntry
	// Note is what the start has to add, steps after it that failed included; the agent runs. Problem is those failed steps alone,
	// which the team drive says of a child.
	Note    string
	Problem string
	Err     error
}

func (AgentStarted) msg() {}

// ReconcileAgents asks the Gateway to settle the agent records of the daemon the Pane has just switched to: it publishes the records
// of the agents started on that daemon, and runs the record removals that waited for it. Pane start does the same inside PruneAgents.
// It carries the connection the Pane was switched to, so a switch that lands meanwhile does not send it to the next daemon.
type ReconcileAgents struct {
	Connection int
	Workspace  string
	// PaneBlock is the Pane's block: the exits held for the daemon of agents this Pane, or a Pane that is gone, started come back to it.
	PaneBlock string
	// HeldOnly runs what is kept for the daemon and publishes nothing: the periodic retry of held items.
	HeldOnly bool
}

func (ReconcileAgents) cmd() {}

// AgentsReconciled answers ReconcileAgents. The Pane shows nothing of it: a record that could not be written is written again by the
// next reconcile.
type AgentsReconciled struct {
	// Exited are the agents of this daemon that went while the Pane was on another one (their exit request was held, and now is due).
	Exited     []AgentEntry
	Err        error
	Connection int
	NotSent    bool
}

func (AgentsReconciled) msg() {}

// PruneAgents asks for agents.json to lose the entries whose block `tern ls --json` no longer lists; the Pane sends it once, at start.
// PaneBlock is this Pane's block: an entry whose starting Pane is no longer a live block is adopted by it ("" adopts nothing).
// Seq numbers the request in the order the Pane asked; the answer echoes it.
type PruneAgents struct {
	// Workspace is the Pane's: the records of this host id on the open Issues of its Project are reconciled with agents.json.
	Workspace string
	PaneBlock string
	Seq       int64
}

func (PruneAgents) cmd() {}

// AgentsPruned answers PruneAgents with the entries that remain, or the reason they could not be read.
type AgentsPruned struct {
	// UID is the instance uid of the daemon the Pane start synced the records with, "" when it could not say it or its sync failed.
	UID string
	// Exited is AgentsReconciled's.
	Exited []AgentEntry
	Agents []AgentEntry
	Err    error
	Seq    int64
}

func (AgentsPruned) msg() {}

// ClosedIssueRefusal is why the buttons that start an agent on a closed Issue are off; `w` shows it in the toast's Cannot sentence.
const ClosedIssueRefusal = "The Issue is closed."

// ClosedAlreadyRefusal is why Close is off on a closed Issue; `x` shows it in the Notice's Cannot sentence.
const ClosedAlreadyRefusal = "The Issue is already closed."

// IssueRefusal is why action cannot run on issue, or "" when it can: the closed-Issue rules that the Notices of `w` and `x` and the
// Agent card's buttons follow. Messaging an agent that still runs is not refused: closing the Issue does not stop its agents. A closed
// Issue refuses OpenAgentCardAction here; the context menu does not ask it for that row (see OpenAgentCardAction).
func IssueRefusal(issue Issue, action Action) string {
	if !IsClosed(issue) {
		return ""
	}
	switch {
	case action == OpenAgentCardAction || action == AgentCardTeam || isAgentStart(action):
		return ClosedIssueRefusal
	case action == OpenClose:
		return ClosedAlreadyRefusal
	}
	return ""
}

// openAgent is `w`: the Agent card for the selected Issue, with or without agents. A closed Issue gets the card only when it still has
// an Issue worktree on this host, which the Pane asks for first, and the refusal and no card otherwise.
func openAgent(m Model) (Model, []Cmd) {
	issue := m.fieldIssue()
	if issue == nil {
		return m, nil
	}
	if IssueRefusal(*issue, OpenAgentCardAction) != "" {
		m, ask := askIssueWorktree(m, *issue, "")
		m.IssueWorktrees.opening, m.IssueWorktrees.openingRequest, m.IssueWorktrees.openingMode = issue.UID, ask.Request, m.CurrentMode()
		return m, []Cmd{ask}
	}
	return showAgentCard(m, *issue, false)
}

// refuseClosedAgentCard is the toast of `w` on a closed Issue that has no worktree here.
func refuseClosedAgentCard(m Model, issue Issue) (Model, []Cmd) {
	m, wait := m.raiseToast(Toast{Text: Refused("start", "an agent on "+m.RefOf(issue.QualifiedID), Clause(IssueRefusal(issue, OpenAgentCardAction))), Label: "Reopen", Chord: "r", UID: issue.UID})
	return m, []Cmd{wait}
}

// showAgentCard opens the card on issue; haveWorktree says the Issue worktree was just read, so the card does not ask again. agents.json
// is read again as it opens, since another Pane may have sent an agent to the background since the last relay.
func showAgentCard(m Model, issue Issue, haveWorktree bool) (Model, []Cmd) {
	m = openAgentCard(m, issue)
	m.IssueWorktrees.opening = ""
	var worktree []Cmd
	if !haveWorktree {
		m.IssueWorktrees.IssueUID, m.IssueWorktrees.Worktree = "", IssueWorktree{}
		var ask Cmd
		m, ask = askIssueWorktree(m, issue, "")
		worktree = []Cmd{ask}
	}
	m, sessions := askAgentSessions(m)
	m, driven := driveTeams(m, true)
	sessions = append(append(sessions, driven...), worktree...)
	if m.Agents.inFlight {
		m.Agents.again = true
		return m, sessions
	}
	m.Agents.inFlight = true
	m, ask := m.askRefresh(nil)
	return m, append([]Cmd{ask}, sessions...)
}

// startAgent starts an agent on the Agent card's Issue, with the Issue's work.branch as the Pane last read it; worktree makes the Issue
// worktree when there is none, and without it the gateway still starts in one this host has.
func startAgent(m Model, action Action, placement AgentPlacement, worktree bool) (Model, []Cmd) {
	reason := m.AgentCardUnavailable(action)
	notice := m.agentCardNotice(action, reason)
	issue := m.issueByUID(m.AgentCard.IssueUID)
	m.AgentCard = AgentCardState{}
	if reason != "" {
		return m.fail(notice), nil
	}
	cmd := NewStartAgent(*issue, AgentStartAsk{Connection: m.Connection, Placement: placement, Worktree: worktree, Workspace: m.issueWorkspace(*issue),
		PaneBlock: m.PaneBlock, Actor: m.MessageActor(), HostID: m.HostID})
	m = m.say(Progress("Starting", "an agent on "+m.RefOf(issue.QualifiedID)))
	return m, []Cmd{cmd}
}

func agentStarted(m Model, msg AgentStarted) Model {
	m = m.learnReadOnly(msg.Err)
	if msg.Err != nil {
		return m.fail(Cannot("start", "an agent on "+m.RefOf(msg.IssueRef), msg.Err))
	}
	m = m.mapStarted(msg.Entry)
	return m.say(msg.Sentence(m.RefOf(msg.IssueRef)))
}

// NoteSentence is a note the gateway wrote in lower case, as a sentence: its first letter capital and a period at the end.
func NoteSentence(note string) string {
	note = strings.TrimSuffix(strings.TrimSpace(note), ".")
	r, size := utf8.DecodeRuneInString(note)
	return string(unicode.ToUpper(r)) + note[size:] + "."
}

// RefOf names an Issue given as "project#short", as RefName does; text with no "#" is returned as it is.
func (m Model) RefOf(qualified string) string {
	project, short, found := strings.Cut(qualified, "#")
	if !found {
		return qualified
	}
	return m.RefName(project, short)
}

// agentsPruned takes in the entries even when tern could not be asked: they are the file as read, as a later refresh keeps them.
func agentsPruned(m Model, msg AgentsPruned) (Model, []Cmd) {
	m = m.withExited(msg.Exited)
	m.prunedUID = msg.UID
	left := m.cardAgentLeft(msg.Agents)
	next, m := m.keepFresh(msg.Agents, msg.Seq)
	m = m.forgetReplaced(next)
	m.AgentMapping = next
	m.agentsPruned = true
	m.Agents = m.Agents.trimmed(m.agentMapped)
	m, raised := raiseAgentAttention(m, false)
	m, raised = askWorktreeAfterLeft(m, left, raised)
	m, swept := runPendingSweep(m)
	m, driven := driveTeams(m, false)
	return m, append(append(raised, swept...), driven...)
}
