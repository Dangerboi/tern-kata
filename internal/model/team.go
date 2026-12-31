package model

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

// A Team is one coordinator agent on a parent Issue and a queue of Background agents on its ready children, at most Limit running
// at once. teams.json, beside agents.json, holds one record per team; any Pane on the host drives every record (DriveTeams).

type TeamState string

const (
	// TeamRunning starts children while fewer than the limit run.
	TeamRunning TeamState = "running"
	// TeamPaused starts nothing and never ends by itself.
	TeamPaused TeamState = "paused"
	// TeamStopping is a team whose coordinator exited: nothing new starts and the record goes once none of its children runs.
	TeamStopping TeamState = "stopping"
	// TeamEnding is a team with no child left to start and none running whose end message waits for the coordinator's unread
	// message to clear.
	TeamEnding TeamState = "ending"
)

// The children a team runs at once: the start dialog's range and default.
const (
	TeamMinLimit     = 1
	TeamMaxLimit     = 8
	TeamDefaultLimit = 2
)

// TeamChild is a child the team started. Block is "" while the start is recorded and the agent not yet started.
type TeamChild struct {
	UID       string    `json:"uid"`
	Ref       string    `json:"ref"`
	Block     string    `json:"block"`
	StartedAt time.Time `json:"started_at"`
	// RenewedAt is when the Pane that is starting the child last said the start goes on, while its worktree is made; zero when it never did.
	RenewedAt time.Time `json:"renewed_at,omitzero"`
	// Extra holds the fields of the child this binary does not know, so that rewriting teams.json keeps what a newer Pane wrote.
	Extra map[string]json.RawMessage `json:"-"`
}

// teamChildRecord is TeamChild without its JSON methods.
type teamChildRecord TeamChild

func (c *TeamChild) UnmarshalJSON(raw []byte) error {
	extra, err := UnmarshalKeepingExtra(raw, (*teamChildRecord)(c), teamChildFields())
	c.Extra = extra
	return err
}

func (c TeamChild) MarshalJSON() ([]byte, error) {
	return MarshalWithExtra(teamChildRecord(c), c.Extra)
}

// ClaimExpired says the child was recorded without a block for TeamPendingMaxAge or longer without its start being renewed: a Pane
// died between the record and the start, so the child counts as neither running nor started.
func (c TeamChild) ClaimExpired(now time.Time) bool {
	live := c.StartedAt
	if !c.RenewedAt.IsZero() && c.RenewedAt.After(live) {
		live = c.RenewedAt
	}
	return c.Block == "" && now.Sub(live) >= TeamPendingMaxAge
}

type TeamChildRef struct{ Ref, Title string }

// TeamRole is what an agent's prompt says of its team. A coordinator has Coordinating, the Project's open Children at the start
// and the Limit; a child has Coordinator (the coordinator's Agent address) and Parent (the parent's qualified ref). The zero value
// is an agent on no team.
type TeamRole struct {
	Coordinating bool
	Coordinator  string
	Parent       string
	Children     []TeamChildRef
	Limit        int
	// Worktree says the team runs in worktree mode: each child works and merges on its own branch, in its own Issue's worktree.
	Worktree bool
}

// Team is one record of teams.json. The coordinator runs on the parent Issue (ParentUID) in the block CoordinatorBlock, at the
// Agent address CoordinatorAddress. Project is the parent's Project: only its children are started.
type Team struct {
	ParentUID          string `json:"parent_uid"`
	ParentRef          string `json:"parent_ref"`
	ProjectID          int64  `json:"project_id"`
	Project            string `json:"project"`
	CoordinatorBlock   string `json:"coordinator_block"`
	CoordinatorAddress string `json:"coordinator_address"`
	// Actor is the Pane's actor that started the team; only a Pane of that actor drives it. "" in a record written before it was kept, which any Pane drives.
	Actor string    `json:"actor,omitempty"`
	Limit int       `json:"limit"`
	State TeamState `json:"state"`
	// Worktree is the team's worktree mode: every child starts in its own Issue's worktree. Absent (a team recorded before the mode, or one in the
	// shared checkout) reads as false.
	Worktree bool        `json:"worktree,omitempty"`
	Children []TeamChild `json:"children"`
	// DaemonUID and DaemonName are AgentEntry's: the daemon the team was started on, whose children and end message only that daemon
	// takes. A Pane on another daemon leaves the team paused, waiting for it. "" in a record written before they were kept.
	DaemonUID  string `json:"daemon_uid,omitempty"`
	DaemonName string `json:"daemon_name,omitempty"`
	// Extra holds the fields of the record this binary does not know, so that rewriting teams.json keeps what a newer Pane wrote.
	Extra map[string]json.RawMessage `json:"-"`
}

// JSONFieldNames are the JSON names the struct type t carries.
func JSONFieldNames(t reflect.Type) map[string]bool {
	known := make(map[string]bool, t.NumField())
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct:
			for n := range JSONFieldNames(f.Type) {
				known[n] = true
			}
		case name != "" && name != "-":
			known[name] = true
		}
	}
	return known
}

var (
	teamFields      = sync.OnceValue(func() map[string]bool { return JSONFieldNames(reflect.TypeFor[teamRecord]()) })
	teamChildFields = sync.OnceValue(func() map[string]bool { return JSONFieldNames(reflect.TypeFor[teamChildRecord]()) })
)

// UnmarshalKeepingExtra decodes raw into record (a pointer to a struct type without JSON methods) and returns the fields of raw
// whose names are not in known.
func UnmarshalKeepingExtra(raw []byte, record any, known map[string]bool) (map[string]json.RawMessage, error) {
	if err := json.Unmarshal(raw, record); err != nil {
		return nil, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	var extra map[string]json.RawMessage
	for name, value := range all {
		if !known[name] {
			if extra == nil {
				extra = map[string]json.RawMessage{}
			}
			extra[name] = value
		}
	}
	return extra, nil
}

// MarshalWithExtra encodes record and adds the extra fields whose names record does not write.
func MarshalWithExtra(record any, extra map[string]json.RawMessage) ([]byte, error) {
	raw, err := json.Marshal(record)
	if err != nil || len(extra) == 0 {
		return raw, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	for name, value := range extra {
		if _, known := all[name]; !known {
			all[name] = value
		}
	}
	return json.Marshal(all)
}

// teamRecord is Team without its JSON methods.
type teamRecord Team

func (t *Team) UnmarshalJSON(raw []byte) error {
	extra, err := UnmarshalKeepingExtra(raw, (*teamRecord)(t), teamFields())
	t.Extra = extra
	return err
}

func (t Team) MarshalJSON() ([]byte, error) { return MarshalWithExtra(teamRecord(t), t.Extra) }

// OnOtherDaemon says the team was started on a daemon other than the one whose instance uid is current.
func (t Team) OnOtherDaemon(current string) bool { return OtherDaemon(t.DaemonUID, current) }

// WaitsLine is the line a team of another daemon shows, "waits for daemon home".
func (t Team) WaitsLine() string { return "waits for " + daemonWords(t.DaemonName) }

func (t Team) Started(uid string) bool {
	return slices.ContainsFunc(t.Children, func(c TeamChild) bool { return c.UID == uid })
}

func (m Model) TeamOn(uid string) (Team, bool) {
	for _, t := range m.Teams {
		if t.ParentUID == uid {
			return t, true
		}
	}
	return Team{}, false
}

// StartTeam asks the gateway to start a team on the Issue: the coordinator where Placement says, then the record in teams.json.
// The fields besides Limit are StartAgent's. The gateway also refuses what only agent.toml and the Issue's children can tell:
// a command that is not omp, an agent name too long for a teammate, no open child in the Issue's own Project.
type StartTeam struct {
	// Connection is the daemon connection the start was asked on (see StartAgent).
	Connection                        int
	Placement                         AgentPlacement
	IssueUID, IssueRef, IssueTitle    string
	ProjectID                         int64
	ProjectName, Workspace, PaneBlock string
	Actor                             string
	Limit                             int
	// Worktree starts the team in worktree mode: the coordinator stays in the checkout, each child starts in its own Issue's worktree.
	Worktree bool
}

func (StartTeam) cmd() {}

type TeamStarted struct {
	Placement AgentPlacement
	IssueRef  string
	Entry     AgentEntry
	Note      string
	Err       error
	// Connection and NotSent are StartAgent's.
	Connection int
	NotSent    bool
}

func (TeamStarted) msg() {}

// DriveTeams asks the gateway to move every team in teams.json forward: end the record of a team whose coordinator exited,
// start the next ready child while fewer than the limit run, write the end message. Exited are the blocks the latest relay
// listed as exited; the entries come from agents.json as it stands. Workspace reaches the daemon, BoundProjectID is the Project
// of the Pane's Binding (0 when unbound), whose children start in the Pane's workspace.
type DriveTeams struct {
	// Connection is the daemon connection the drive was asked on (see StartAgent).
	Connection     int
	Workspace      string
	PaneBlock      string
	Actor          string
	BoundProjectID int64
	Exited         []string
	// Headless is the drive of no Pane (`tern-kata team drive`): the Gateway asks Tern which blocks exited or closed, retires the
	// entries of those that closed, and drives each team under its recorded Actor; Actor, PaneBlock, BoundProjectID and Exited are
	// not read.
	Headless bool
	// HostLoadedAt is when the host half that asks for the drive was loaded; the zero time when the drive is not one of its polls
	// (`team start`, `team resume`, a `team drive` run by hand). A headless drive retires nothing within HeadlessRetireAfter of it, nor
	// with no load time at all: Tern lists only some of its blocks while it restores them, and only the host half knows when it began.
	// Such a drive still marks and clears missing_since.
	HostLoadedAt time.Time
}

func (DriveTeams) cmd() {}

// TeamsDriven answers DriveTeams: the records as they stand now, the agents it started (Background children) and what went
// wrong. Err is teams.json or agents.json failing; Failures are children that could not start, each worded for a Notice. Note is
// worded for a Notice too, for something that went wrong after the record was written and stopped nothing.
type TeamsDriven struct {
	Teams    []Team
	Started  []AgentEntry
	Failures []string
	Note     string
	Err      error
	// Refused says what a drive the Gateway did not send was for, in the words a Notice follows "was not sent" with ("the end message
	// of team demo#ab12"); "" for any other.
	Refused string
	// Connection and NotSent are StartAgent's.
	Connection int
	NotSent    bool
}

func (TeamsDriven) msg() {}

// teamDriveState keeps one DriveTeams in flight at a time; a trigger that arrives meanwhile is answered by one more drive.
type teamDriveState struct {
	inFlight, again bool
}

// driveTeams asks, at the same moments, for the Crunch runs to be driven (driveCrunch) and for a DriveTeams once the Pane knows the agents (the mapping and the first relay), or marks that one more is
// owed when one is out. A relay (probe false) drives only a Pane that knows of a team; a stream event, the Agent card opening and
// a team starting (probe true) also look for teams another Pane wrote, so a Pane with no team adds no command to a relay.
func driveTeams(m Model, probe bool) (Model, []Cmd) {
	m, runs := driveCrunch(m, probe)
	m, teams := driveTeamRecords(m, probe)
	return m, append(teams, runs...)
}

func driveTeamRecords(m Model, probe bool) (Model, []Cmd) {
	if !m.agentsKnown() || m.Actor == "" || m.ReadOnly || !probe && len(m.Teams) == 0 {
		return m, nil
	}
	if m.teamDrive.inFlight {
		m.teamDrive.again = true
		return m, nil
	}
	m.teamDrive.inFlight = true
	cmd := DriveTeams{Connection: m.Connection, Workspace: m.Workspace, PaneBlock: m.PaneBlock, Actor: m.MessageActor()}
	if m.Bound {
		cmd.BoundProjectID = m.Project.ID
	}
	for _, s := range m.Agents.States {
		if s.State == AgentExited {
			cmd.Exited = append(cmd.Exited, s.Block)
		}
	}
	return m, []Cmd{cmd}
}

func teamsDriven(m Model, msg TeamsDriven) (Model, []Cmd) {
	m.teamDrive.inFlight = false
	if msg.Err == nil {
		m.Teams = msg.Teams
	}
	for _, e := range msg.Started {
		m = m.mapStarted(e)
	}
	switch {
	case len(msg.Failures) > 0:
		text := msg.Failures[0]
		if msg.Note != "" {
			text += " " + msg.Note
		}
		m = m.fail(text)
	case msg.Err != nil:
		text := Cannot("drive", "the teams", msg.Err)
		if msg.Note != "" {
			text += " " + msg.Note
		}
		m = m.fail(text)
	case msg.Note != "":
		m = m.say(msg.Note)
	}
	var cmds []Cmd
	if m.teamDrive.again {
		m.teamDrive.again = false
		m, cmds = driveTeamRecords(m, true)
	}
	return restartAgentSessions(m, cmds)
}

// mapStarted files a freshly started agent in the mapping, so a refresh asked before it started keeps it.
func (m Model) mapStarted(e AgentEntry) Model {
	if m.agentMapped(e.Block) {
		return m
	}
	m.AgentMapping = append(slices.Clone(m.AgentMapping), e)
	m.agentFresh = maps.Clone(m.agentFresh)
	if m.agentFresh == nil {
		m.agentFresh = map[string]int64{}
	}
	m.agentFresh[e.Block] = m.agentAsks
	return m
}

// Sentence is what a team start says when it succeeded, as the Agent card's Notice and `tern-kata team start` print it.
func (msg TeamStarted) Sentence() string {
	_, where := msg.Placement.words()
	text := fmt.Sprintf("Started a team on %s: its coordinator is in %s.", msg.IssueRef, where)
	if msg.Note != "" {
		text += " But " + msg.Note
	}
	return text
}

func teamStarted(m Model, msg TeamStarted) (Model, []Cmd) {
	m = m.learnReadOnly(msg.Err)
	if msg.Err != nil {
		m = m.fail(Cannot("start", "a team on "+msg.IssueRef, msg.Err))
		return m, nil
	}
	m = m.mapStarted(msg.Entry)
	m = m.say(msg.Sentence())
	m, cmds := driveTeams(m, true)
	return restartAgentSessions(m, cmds)
}
