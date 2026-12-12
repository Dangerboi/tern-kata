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
	Address string                     `json:"address,omitempty"`
	Extra   map[string]json.RawMessage `json:"-"`
}

// PendingHandOff is the hand-off to a person of an Issue whose agent was stopped from the Agent card while the Pane was on another
// daemon: it waits for the agent's daemon, where the Issue is read and, when it is open and no agent started since runs on it,
// handed off as a stop does. StoppedAt is when the agent was stopped.
type PendingHandOff struct {
	DaemonUID  string                     `json:"daemon_uid"`
	DaemonName string                     `json:"daemon_name,omitempty"`
	ProjectID  int64                      `json:"project_id"`
	IssueUID   string                     `json:"issue_uid"`
	Block      string                     `json:"block"`
	Actor      string                     `json:"actor,omitempty"`
	StoppedAt  time.Time                  `json:"stopped_at,omitzero"`
	Extra      map[string]json.RawMessage `json:"-"`
}

// PendingClear is the clear of a request the Pane raised on a daemon for a waiting agent, which the Pane quit before it could clear
// because it was connected to another daemon.
type PendingClear struct {
	DaemonUID  string                     `json:"daemon_uid"`
	DaemonName string                     `json:"daemon_name,omitempty"`
	ProjectID  int64                      `json:"project_id"`
	IssueUID   string                     `json:"issue_uid"`
	Actor      string                     `json:"actor,omitempty"`
	From       string                     `json:"from,omitempty"`
	Address    string                     `json:"address,omitempty"`
	Messages   []string                   `json:"messages,omitempty"`
	Extra      map[string]json.RawMessage `json:"-"`
}

// PendingBranch is the work.branch of an Issue that an agent's start could not record on the agent's daemon.
type PendingBranch struct {
	DaemonUID  string                     `json:"daemon_uid"`
	DaemonName string                     `json:"daemon_name,omitempty"`
	ProjectID  int64                      `json:"project_id"`
	IssueUID   string                     `json:"issue_uid"`
	Actor      string                     `json:"actor,omitempty"`
	Branch     string                     `json:"branch"`
	Extra      map[string]json.RawMessage `json:"-"`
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
// requests are due, and go through the same pass as the exits seen here (AgentGone).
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
	m = m.withExited(msg.Exited)
	return raiseAgentAttention(m, false)
}

// askDaemonUID asks the Gateway for the uid of the Pane's daemon while the Pane does not know it, once at a time. A daemon that
// answers one lets the Pane run what was held for it (daemonUIDRead).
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
	return m, []Cmd{ReconcileAgents{Connection: m.Connection, Workspace: m.Workspace, PaneBlock: m.PaneBlock}}
}
