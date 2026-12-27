package model

import (
	"encoding/json"
	"reflect"
	"slices"
	"sync"
	"time"
)

// What tern-kata owes a daemon the Pane is not connected to is kept in agents.json, keyed by that daemon's instance uid, and runs when
// the Pane is next on it. Each kept item holds the fields this binary does not know (Extra), so a rewrite keeps what a newer Pane wrote.

// ClaimExpiry is how long a claim on a kept item holds against other Panes when the claiming Pane cannot be shown to be gone.
const ClaimExpiry = 5 * time.Minute

// HeldExpiry is how long an item is kept for a daemon no Pane reaches again: older ones are dropped when the list is read.
const HeldExpiry = 30 * 24 * time.Hour

// Claim marks a kept item a Pane is running: the item stays in agents.json until it is done, so a Pane that dies loses nothing.
// Another Pane may take it once the claiming block is no longer live, or the claim is older than ClaimExpiry.
type Claim struct {
	ClaimedBy string    `json:"claimed_by,omitempty"`
	ClaimedAt time.Time `json:"claimed_at,omitzero"`
}

// Claimed says some Pane claimed the item.
func (c Claim) Claimed() bool { return !c.ClaimedAt.IsZero() }

// Takeable says a Pane may claim the item now: it is not claimed, or its claim has expired, or its claimer is a block that is no longer
// live (live is nil when Tern could not be asked, which never frees a claim before it expires).
func (c Claim) Takeable(now time.Time, live map[string]bool, isBlock func(string) bool) bool {
	switch {
	case !c.Claimed(), now.Sub(c.ClaimedAt) >= ClaimExpiry:
		return true
	}
	return live != nil && c.ClaimedBy != "" && isBlock(c.ClaimedBy) && !live[c.ClaimedBy]
}

// Take marks the item claimed by the Pane with block (which may be "") at now.
func (c *Claim) Take(block string, now time.Time) { c.ClaimedBy, c.ClaimedAt = block, now }

// Release lets go of a claim the Pane with block holds.
func (c *Claim) Release(block string) {
	if c.ClaimedBy == block {
		*c = Claim{}
	}
}

// PendingExit is the entry of an agent that went while the Pane was on another daemon: its exit request is due when a Pane is on that
// daemon again. It stays claimed until the Pane that took it has taken it into its model (ConfirmExits).
type PendingExit struct {
	Entry  AgentEntry `json:"entry"`
	HeldAt time.Time  `json:"held_at,omitzero"`
	Claim
	Extra map[string]json.RawMessage `json:"-"`
}

type pendingExitRecord PendingExit

var pendingExitFields = sync.OnceValue(func() map[string]bool { return JSONFieldNames(reflect.TypeFor[pendingExitRecord]()) })

func (p *PendingExit) UnmarshalJSON(raw []byte) (err error) {
	p.Extra, err = UnmarshalKeepingExtra(raw, (*pendingExitRecord)(p), pendingExitFields())
	return err
}
func (p PendingExit) MarshalJSON() ([]byte, error) {
	return MarshalWithExtra(pendingExitRecord(p), p.Extra)
}

// ConfirmExits tells the Gateway the Pane has taken in the exits it was handed, which are then removed from agents.json.
type ConfirmExits struct{ Exits []AgentEntry }

func (ConfirmExits) cmd() {}

// ExitsConfirmed answers ConfirmExits.
type ExitsConfirmed struct{ Err error }

func (ExitsConfirmed) msg() {}

// PendingWrites is everything agents.json keeps for daemons, for `tern-kata agents`.
type PendingWrites struct {
	Removals []PendingRemoval
	HandOffs []PendingHandOff
	Exits    []PendingExit
	Clears   []PendingClear
	Branches []PendingBranch
}

// PendingRemoval is the removal of an agent's kata record that waits for the daemon the agent was started on: the agent's entry is
// gone from agents.json, and its Agent address and record are on a daemon the Pane is not connected to. It is keyed by the daemon,
// the block and the Issue.
type PendingRemoval struct {
	DaemonUID  string `json:"daemon_uid"`
	DaemonName string `json:"daemon_name,omitempty"`
	ProjectID  int64  `json:"project_id"`
	IssueUID   string `json:"issue_uid"`
	Block      string `json:"block"`
	// Address is the agent's Agent address, whose slot is cleared first; "" for an agent with none.
	Address string    `json:"address,omitempty"`
	HeldAt  time.Time `json:"held_at,omitzero"`
	Claim
	Extra map[string]json.RawMessage `json:"-"`
}

// PendingHandOff is the hand-off to a person of an Issue whose agent was stopped from the Agent card while the Pane was on another
// daemon: it waits for the agent's daemon, where the Issue is read and, when it is open and no agent started since runs on it,
// handed off as a stop does. StoppedAt is when the agent was stopped.
type PendingHandOff struct {
	DaemonUID  string    `json:"daemon_uid"`
	DaemonName string    `json:"daemon_name,omitempty"`
	ProjectID  int64     `json:"project_id"`
	IssueUID   string    `json:"issue_uid"`
	Block      string    `json:"block"`
	Actor      string    `json:"actor,omitempty"`
	StoppedAt  time.Time `json:"stopped_at,omitzero"`
	HeldAt     time.Time `json:"held_at,omitzero"`
	Claim
	Extra map[string]json.RawMessage `json:"-"`
}

// PendingClear is the clear of a request the Pane raised on a daemon for a waiting agent, which the Pane quit before it could clear
// because it was connected to another daemon.
type PendingClear struct {
	DaemonUID  string    `json:"daemon_uid"`
	DaemonName string    `json:"daemon_name,omitempty"`
	ProjectID  int64     `json:"project_id"`
	IssueUID   string    `json:"issue_uid"`
	Actor      string    `json:"actor,omitempty"`
	From       string    `json:"from,omitempty"`
	Address    string    `json:"address,omitempty"`
	Messages   []string  `json:"messages,omitempty"`
	HeldAt     time.Time `json:"held_at,omitzero"`
	Claim
	Extra map[string]json.RawMessage `json:"-"`
}

// PendingBranch is the work.branch of an Issue that an agent's start could not record on the agent's daemon.
type PendingBranch struct {
	DaemonUID  string `json:"daemon_uid"`
	DaemonName string `json:"daemon_name,omitempty"`
	ProjectID  int64  `json:"project_id"`
	IssueUID   string `json:"issue_uid"`
	Actor      string `json:"actor,omitempty"`
	Branch     string `json:"branch"`
	// Was is the Issue's work.branch when the item was kept: it is written only while the Issue still holds it, so a branch someone
	// set meanwhile is not overwritten.
	Was    string    `json:"was"`
	HeldAt time.Time `json:"held_at,omitzero"`
	Claim
	Extra map[string]json.RawMessage `json:"-"`
}

type (
	pendingRemovalRecord PendingRemoval
	pendingHandOffRecord PendingHandOff
	pendingClearRecord   PendingClear
	pendingBranchRecord  PendingBranch
)

var (
	pendingRemovalFields = sync.OnceValue(func() map[string]bool { return JSONFieldNames(reflect.TypeFor[pendingRemovalRecord]()) })
	pendingHandOffFields = sync.OnceValue(func() map[string]bool { return JSONFieldNames(reflect.TypeFor[pendingHandOffRecord]()) })
	pendingClearFields   = sync.OnceValue(func() map[string]bool { return JSONFieldNames(reflect.TypeFor[pendingClearRecord]()) })
	pendingBranchFields  = sync.OnceValue(func() map[string]bool { return JSONFieldNames(reflect.TypeFor[pendingBranchRecord]()) })
)

func (p *PendingRemoval) UnmarshalJSON(raw []byte) (err error) {
	p.Extra, err = UnmarshalKeepingExtra(raw, (*pendingRemovalRecord)(p), pendingRemovalFields())
	return err
}
func (p PendingRemoval) MarshalJSON() ([]byte, error) {
	return MarshalWithExtra(pendingRemovalRecord(p), p.Extra)
}

func (p *PendingHandOff) UnmarshalJSON(raw []byte) (err error) {
	p.Extra, err = UnmarshalKeepingExtra(raw, (*pendingHandOffRecord)(p), pendingHandOffFields())
	return err
}
func (p PendingHandOff) MarshalJSON() ([]byte, error) {
	return MarshalWithExtra(pendingHandOffRecord(p), p.Extra)
}

func (p *PendingClear) UnmarshalJSON(raw []byte) (err error) {
	p.Extra, err = UnmarshalKeepingExtra(raw, (*pendingClearRecord)(p), pendingClearFields())
	return err
}
func (p PendingClear) MarshalJSON() ([]byte, error) {
	return MarshalWithExtra(pendingClearRecord(p), p.Extra)
}

func (p *PendingBranch) UnmarshalJSON(raw []byte) (err error) {
	p.Extra, err = UnmarshalKeepingExtra(raw, (*pendingBranchRecord)(p), pendingBranchFields())
	return err
}
func (p PendingBranch) MarshalJSON() ([]byte, error) {
	return MarshalWithExtra(pendingBranchRecord(p), p.Extra)
}

// HoldAgentClears asks the Gateway to keep clears in agents.json for the daemons they belong to: what a quitting Pane could not send
// because it is connected to another daemon.
type HoldAgentClears struct{ Clears []PendingClear }

func (HoldAgentClears) cmd() {}

// AgentClearsHeld answers HoldAgentClears.
type AgentClearsHeld struct{ Err error }

func (AgentClearsHeld) msg() {}

// ReadDaemonUID asks the Gateway for the instance uid of the daemon the Pane is on, which the Pane could not read when it connected.
// The answer carries the connection it was asked on.
type ReadDaemonUID struct {
	Connection int
	Workspace  string
}

func (ReadDaemonUID) cmd() {}

// DaemonUIDRead answers ReadDaemonUID; UID is "" while the daemon still does not say.
type DaemonUIDRead struct {
	UID        string
	Connection int
}

func (DaemonUIDRead) msg() {}

// withExited takes in the agents that went while the Pane was on another daemon and whose daemon the Pane is on again: their exit
// requests are due, and go through the same pass as the exits seen here (AgentGone). The Gateway keeps each exit, claimed, until the
// pass has decided it (confirmExited), so one the Pane never gets to is handed back after the claim expires.
func (m Model) withExited(exited []AgentEntry) Model {
	for _, e := range exited {
		if !slices.ContainsFunc(m.AgentGone, func(g AgentEntry) bool { return g.Block == e.Block }) {
			m.AgentGone = append(slices.Clone(m.AgentGone), e)
		}
	}
	return m
}

func agentsReconciled(m Model, msg AgentsReconciled) (Model, []Cmd) {
	if len(msg.Exited) == 0 {
		return m, nil
	}
	return raiseAgentAttention(m.withExited(msg.Exited), false)
}

// confirmExited tells the Gateway about the exits of before (the Pane's AgentGone) that the pass has decided and dropped, which it then
// removes from agents.json: an exit raised, one whose Issue is closed or gone, one another agent's request covers. An exit dropped only
// because its Issue could not be read (undecided) stays kept. Only agents that have a daemon were kept there.
func (m Model) confirmExited(before []AgentEntry, cmds []Cmd, undecided []string) []Cmd {
	var decided []AgentEntry
	for _, e := range before {
		if e.DaemonUID != "" && !slices.Contains(undecided, e.Block) && !slices.ContainsFunc(m.AgentGone, func(g AgentEntry) bool { return g.Block == e.Block }) {
			decided = append(decided, e)
		}
	}
	if len(decided) == 0 {
		return cmds
	}
	return append(cmds, ConfirmExits{Exits: decided})
}

// askDaemonUID asks the Gateway for the uid of the Pane's daemon while the Pane does not know it, once at a time. A daemon that
// answers one lets the Pane run what was held for it (daemonUIDRead). It is asked at each agents refresh, after each Project load and at
// each version check, so a quiet Pane heals too.
func askDaemonUID(m Model) (Model, []Cmd) {
	if m.Daemon.UID != "" || m.Daemon.Kind == "" || m.uidAsked || m.PaneBlock == "" {
		return m, nil
	}
	m.uidAsked = true
	return m, []Cmd{ReadDaemonUID{Connection: m.Connection, Workspace: m.Workspace}}
}

func daemonUIDRead(m Model, msg DaemonUIDRead) (Model, []Cmd) {
	m.uidAsked = false
	if msg.UID == "" || m.Daemon.UID != "" {
		return m, nil
	}
	m.Daemon.UID = msg.UID
	if m.ReadOnly {
		return m, nil
	}
	return m, []Cmd{m.reconcile()}
}

func (m Model) reconcile() Cmd {
	return ReconcileAgents{Connection: m.Connection, Workspace: m.Workspace, PaneBlock: m.PaneBlock}
}

// withDaemon takes in the Daemon a load of the Project read. A uid the Pane did not know and now does runs what was held for the
// daemon (once: later loads find it known), whichever path brought it: a retry of the load, the answer to the Pane's own ask, a switch.
// A load that could not read the uid does not forget one the Pane has.
func (m Model) withDaemon(d Daemon) (Model, []Cmd) {
	had := m.Daemon.UID
	if d.UID == "" {
		d.UID = had
	}
	m.Daemon = d
	if had == "" && d.UID != "" && m.agentsPruned && m.prunedUID != d.UID && !m.ReadOnly {
		return m, []Cmd{m.reconcile()}
	}
	return askDaemonUID(m)
}
