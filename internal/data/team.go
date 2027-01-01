package data

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/guardedfile"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
	"github.com/Dangerboi/tern-kata/internal/teammate"
	"github.com/Dangerboi/tern-kata/internal/worktree"
	gen "go.kenn.io/kata/pkg/client/generated"
)

// TeamsFile is the Team record in tern-kata's state folder, beside agents.json: one record per team (model.Team).
const TeamsFile = "teams.json"

type teamsDoc struct {
	Teams []model.Team `json:"teams"`
}

// TeamSidecarFile is beside teams.json and keeps what a Pane of an older tern-kata drops when it rewrites teams.json with the fields it
// knows: a team's worktree mode and the renewals of its children's claims. It never reads this file, so both survive, and the next
// read or update of a newer Pane puts them back (applyTeamSidecar). A line belongs to one team instance, the parent and the
// coordinator's block, so a line an older Pane left behind never reaches a later team on the same parent.
const TeamSidecarFile = "teams-sidecar.json"

type teamSidecarDoc struct {
	Teams []teamSidecarLine `json:"teams"`
}

type teamSidecarLine struct {
	ParentUID        string        `json:"parent_uid"`
	CoordinatorBlock string        `json:"coordinator_block"`
	RecordedAt       time.Time     `json:"recorded_at,omitzero"`
	Worktree         bool          `json:"worktree,omitempty"`
	Renewals         []teamRenewal `json:"renewals,omitempty"`
}

// teamRenewal is the last renewal of the claim a child's start holds, the child named by its Issue and the start's time.
type teamRenewal struct {
	UID       string    `json:"uid"`
	StartedAt time.Time `json:"started_at"`
	RenewedAt time.Time `json:"renewed_at"`
}

func teamSidecarPath(teamsPath string) string {
	return filepath.Join(filepath.Dir(teamsPath), TeamSidecarFile)
}

func (l teamSidecarLine) isTeam(t model.Team) bool {
	return l.ParentUID == t.ParentUID && l.CoordinatorBlock == t.CoordinatorBlock
}

func (r teamRenewal) isStartOf(c model.TeamChild) bool {
	return r.UID == c.UID && r.StartedAt.Equal(c.StartedAt)
}

// applyTeamSidecar restores from the sidecar the worktree mode and the claim renewals of the teams it has a line for; what the
// record holds stays.
func applyTeamSidecar(path string, teams []model.Team) error {
	doc, err := readJSONDoc[teamSidecarDoc](teamSidecarPath(path))
	if err != nil {
		return err
	}
	for i := range teams {
		t := &teams[i]
		k := slices.IndexFunc(doc.Teams, func(l teamSidecarLine) bool { return l.isTeam(*t) })
		if k < 0 {
			continue
		}
		line := doc.Teams[k]
		t.Worktree = t.Worktree || line.Worktree
		for j := range t.Children {
			c := &t.Children[j]
			if r := slices.IndexFunc(line.Renewals, func(r teamRenewal) bool { return r.isStartOf(*c) }); r >= 0 && c.Block == "" && line.Renewals[r].RenewedAt.After(c.RenewedAt) {
				c.RenewedAt = line.Renewals[r].RenewedAt
			}
		}
	}
	return nil
}

// editTeamSidecar applies edit to the sidecar as the guarded write finds it, so what another Pane wrote between is kept. A file that
// edit leaves as it is is not written.
func editTeamSidecar(path string, edit func(*teamSidecarDoc)) error {
	sidecar := teamSidecarPath(path)
	edited := func(token guardedfile.Token) (before, after teamSidecarDoc, err error) {
		if before, err = jsonDoc[teamSidecarDoc](sidecar, token); err != nil {
			return before, after, err
		}
		after, err = jsonDoc[teamSidecarDoc](sidecar, token)
		if err != nil {
			return before, after, err
		}
		edit(&after)
		after.Teams = slices.DeleteFunc(after.Teams, func(l teamSidecarLine) bool { return !l.Worktree && len(l.Renewals) == 0 })
		slices.SortFunc(after.Teams, func(a, b teamSidecarLine) int {
			return cmp.Or(cmp.Compare(a.ParentUID, b.ParentUID), cmp.Compare(a.CoordinatorBlock, b.CoordinatorBlock))
		})
		return before, after, nil
	}
	token, err := guardedfile.Read(sidecar)
	if err != nil {
		return err
	}
	before, after, err := edited(token)
	if err != nil || len(before.Teams) == 0 && len(after.Teams) == 0 || reflect.DeepEqual(before.Teams, after.Teams) {
		return err
	}
	return updateJSONDoc(sidecar, func(token guardedfile.Token) (teamSidecarDoc, error) {
		_, after, err := edited(token)
		return after, err
	})
}

// lineOf is the sidecar line of t, made when it has none. It deletes nothing: which lines are stale is known only once teams.json is
// written (pruneTeamSidecar).
func (d *teamSidecarDoc) lineOf(t model.Team, now time.Time) *teamSidecarLine {
	if k := slices.IndexFunc(d.Teams, func(l teamSidecarLine) bool { return l.isTeam(t) }); k >= 0 {
		return &d.Teams[k]
	}
	d.Teams = append(d.Teams, teamSidecarLine{ParentUID: t.ParentUID, CoordinatorBlock: t.CoordinatorBlock, RecordedAt: now.UTC()})
	return &d.Teams[len(d.Teams)-1]
}

// recordTeamSidecar adds to the sidecar what the teams of next hold: the worktree mode and the renewed claims of their children. It
// runs before teams.json is written, so the sidecar never lacks what the record holds.
func recordTeamSidecar(path string, now time.Time, next []model.Team) error {
	return editTeamSidecar(path, func(doc *teamSidecarDoc) {
		for _, t := range next {
			line := doc.lineOf(t, now)
			line.Worktree = t.Worktree
			for _, c := range t.Children {
				if c.Block != "" || c.RenewedAt.IsZero() {
					continue
				}
				if r := slices.IndexFunc(line.Renewals, func(r teamRenewal) bool { return r.isStartOf(c) }); r < 0 {
					line.Renewals = append(line.Renewals, teamRenewal{UID: c.UID, StartedAt: c.StartedAt, RenewedAt: c.RenewedAt})
				} else if c.RenewedAt.After(line.Renewals[r].RenewedAt) {
					line.Renewals[r].RenewedAt = c.RenewedAt
				}
			}
		}
	})
}

// pruneTeamSidecar drops from the sidecar what teams.json no longer holds once next is written, which is when it is known that the
// write took place: the line of a team that left the list from current, a line that no team holds and that was made longer ago
// than model.TeamPendingMaxAge (what another Pane records just before its own write of teams.json stays), and the renewals of
// children that have a block or are gone. A line is never dropped for what next holds on its parent: next may be stale by the time
// it is written, and the age rule collects the line of an instance that is gone.
func pruneTeamSidecar(path string, now time.Time, current, next []model.Team) error {
	return editTeamSidecar(path, func(doc *teamSidecarDoc) {
		doc.Teams = slices.DeleteFunc(doc.Teams, func(l teamSidecarLine) bool {
			if slices.ContainsFunc(next, l.isTeam) {
				return false
			}
			return slices.ContainsFunc(current, l.isTeam) ||
				now.Sub(l.RecordedAt) > model.TeamPendingMaxAge
		})
		for i := range doc.Teams {
			line := &doc.Teams[i]
			k := slices.IndexFunc(next, line.isTeam)
			if k < 0 {
				continue
			}
			line.Renewals = slices.DeleteFunc(line.Renewals, func(r teamRenewal) bool {
				return !slices.ContainsFunc(next[k].Children, func(c model.TeamChild) bool { return c.Block == "" && r.isStartOf(c) })
			})
		}
	})
}

func ReadTeams(path string) ([]model.Team, error) {
	doc, err := readJSONDoc[teamsDoc](path)
	if err != nil {
		return doc.Teams, err
	}
	return doc.Teams, applyTeamSidecar(path, doc.Teams)
}

// updateTeams reads teams.json again, lets change return the new list, and writes it only while the file is still what was read,
// as UpdateAgents does for agents.json: when another Pane changed the file in between, the whole change runs again on the new
// list, so change must tolerate being called more than once and must start its own results afresh. A file that keeps changing is
// an error wrapping guardedfile.ErrChanged. The fields of a record this binary does not know are written back as they were, and
// the worktree mode and claim renewals an older Pane dropped are restored from TeamSidecarFile. A sidecar that could not be
// cleaned up after the write is not an error: teams.json is written, and a later update drops the line: that of a team no longer on
// file once it is older than model.TeamPendingMaxAge: the failure comes back as note. The line's age is read on the Gateway's clock.
func (g *Gateway) updateTeams(path string, change func([]model.Team) []model.Team) (next []model.Team, note, err error) {
	var current []model.Team
	err = updateJSONDoc(path, func(token guardedfile.Token) (teamsDoc, error) {
		doc, err := jsonDoc[teamsDoc](path, token)
		if err != nil {
			return teamsDoc{}, err
		}
		if err := applyTeamSidecar(path, doc.Teams); err != nil {
			return teamsDoc{}, err
		}
		current = cloneTeams(doc.Teams)
		next = change(cloneTeams(doc.Teams))
		if err := recordTeamSidecar(path, g.now(), next); err != nil {
			return teamsDoc{}, err
		}
		return teamsDoc{Teams: next}, nil
	})
	if err != nil {
		return nil, nil, err
	}
	if err := pruneTeamSidecar(path, g.now(), current, next); err != nil {
		note = err
	}
	return next, note, nil
}

// noteTeamWrite puts the sidecar clean-up that failed after teams.json was written, if it did, in out as the Notice to show.
func noteTeamWrite(out *model.TeamsDriven, note error) {
	out.Note = joinNotes(out.Note, teamWriteNote(note))
}

// joinNotes is two notes of a drive as one, either of them "" for none; what a already says is not said again.
func joinNotes(a, b string) string {
	if strings.Contains(a, b) {
		return a
	}
	return strings.TrimSpace(a + " " + b)
}

// teamWriteNote words the failed sidecar clean-up for a Notice, "" when there was none.
func teamWriteNote(note error) string {
	if note == nil {
		return ""
	}
	return fmt.Sprintf("Wrote the teams, but %s was not cleaned up: %s.", TeamSidecarFile, model.Reason(note))
}

func cloneTeams(list []model.Team) []model.Team {
	out := slices.Clone(list)
	for i := range out {
		out[i].Children = slices.Clone(out[i].Children)
		out[i].Extra = maps.Clone(out[i].Extra)
	}
	return out
}

func (g *Gateway) teamPaths() (teams, agents string, err error) {
	state, err := g.stateDir()
	if err != nil {
		return "", "", err
	}
	return filepath.Join(state, TeamsFile), filepath.Join(state, AgentsFile), nil
}

// teamRefusal is why the agent settings cannot make a team, "" when they can: a coordinator directs children by message, so it
// needs an agent of a program that can lead one, with an Agent address, and a child needs a name for which <name>-<block id> is a teammate: without one it
// cannot tell its coordinator from the person.
func teamRefusal(settings AgentSettings, actor string) string {
	if reason := program.Of(settings.Command).Missing(program.LeadsTeam); reason != "" {
		return reason
	}
	if actor == "" {
		return "A team needs an actor: agents have no address without one."
	}
	// A block id has up to 20 digits.
	if settings.Name == "" || !teammate.Valid(settings.Name+"-"+strings.Repeat("9", 20)) {
		return fmt.Sprintf("The agent name %q cannot be a teammate: <name>-<block id> must be at most 64 bytes.", settings.Name)
	}
	return ""
}

// The coordinator runs with TERN_KATA_COORDINATING=1; the children start from DriveTeams.
func (g *Gateway) startTeam(ctx context.Context, cmd model.StartTeam) model.TeamStarted {
	failed := func(err error) model.TeamStarted {
		return model.TeamStarted{Placement: cmd.Placement, IssueRef: cmd.IssueRef, Err: err}
	}
	if cmd.Limit < model.TeamMinLimit || cmd.Limit > model.TeamMaxLimit {
		return failed(fmt.Errorf("children at once must be %d to %d", model.TeamMinLimit, model.TeamMaxLimit))
	}
	dirs, err := g.workerDirs()
	if dirs.Config == "" || dirs.State == "" {
		return failed(cmp.Or(err, errors.New("tern-kata's folders are not known")))
	}
	cfg, err := ReadAgentConfig(filepath.Join(dirs.Config, AgentConfigFile))
	if err != nil {
		return failed(err)
	}
	settings := cfg.For(cmd.ProjectName)
	if reason := teamRefusal(settings, cmd.Actor); reason != "" {
		return failed(errors.New(reason))
	}
	if err := g.checkConnection(ctx); err != nil {
		return failed(err)
	}
	teamsFile, agentsFile, err := g.teamPaths()
	if err != nil {
		return failed(err)
	}
	teams, err := ReadTeams(teamsFile)
	if err != nil {
		return failed(err)
	}
	if slices.ContainsFunc(teams, func(t model.Team) bool { return t.ParentUID == cmd.IssueUID }) {
		return failed(errors.New(model.TeamExistsReason))
	}
	var children []model.TeamChildRef
	if _, err := g.call(ctx, cmd.Workspace, func(ctx context.Context, c *Client) (model.Msg, error) {
		shown, err := c.showIssue(ctx, cmd.ProjectID, cmd.IssueUID)
		if err != nil {
			return nil, daemonError(err)
		}
		for _, child := range shown.Children {
			if child.ProjectID == cmd.ProjectID && child.Status == "open" {
				children = append(children, model.TeamChildRef{Ref: child.QualifiedID, Title: child.Title})
			}
		}
		return nil, nil
	}); err != nil {
		return failed(err)
	}
	if len(children) == 0 {
		return failed(fmt.Errorf("%s has no open child in the Project %s", cmd.IssueRef, cmd.ProjectName))
	}
	// A team in worktree mode needs a checkout that can host worktrees; the coordinator stays in the checkout, so it would start before the first child found out.
	if cmd.Worktree {
		dir, err := AgentDir(cmd.Workspace, cmd.ProjectName, settings, dirs.ConfigPath())
		if err != nil {
			return failed(err)
		}
		if err := g.worktrees.Check(ctx, worktree.Request{Dir: dir, GitOnly: settings.GitOnly}); err != nil {
			return failed(fmt.Errorf("worktree mode needs a checkout that can host worktrees: %w", err))
		}
	}
	started := g.startAgent(ctx, model.StartAgent{Placement: cmd.Placement, IssueUID: cmd.IssueUID, IssueRef: cmd.IssueRef, IssueTitle: cmd.IssueTitle,
		ProjectID: cmd.ProjectID, ProjectName: cmd.ProjectName, Workspace: cmd.Workspace, PaneBlock: cmd.PaneBlock, Actor: cmd.Actor, Coordinating: true,
		Role: model.TeamRole{Children: children, Limit: cmd.Limit, Worktree: cmd.Worktree}})
	if started.Err != nil {
		return failed(started.Err)
	}
	entry := started.Entry
	team := model.Team{ParentUID: cmd.IssueUID, ParentRef: cmd.IssueRef, ProjectID: cmd.ProjectID, Project: cmd.ProjectName,
		CoordinatorBlock: entry.Block, CoordinatorAddress: entry.Address, Actor: cmd.Actor, Limit: cmd.Limit, State: model.TeamRunning, Worktree: cmd.Worktree, Children: []model.TeamChild{},
		DaemonUID: entry.DaemonUID, DaemonName: entry.DaemonName}
	recorded := false
	_, _, err = g.updateTeams(teamsFile, func(list []model.Team) []model.Team {
		recorded = !slices.ContainsFunc(list, func(t model.Team) bool { return t.ParentUID == cmd.IssueUID })
		if recorded {
			list = append(list, team)
		}
		return list
	})
	if err == nil && !recorded {
		err = errors.New(model.TeamExistsReason)
	}
	if err != nil {
		_, closeErr := g.closeAndForget(ctx, agentsFile, entry.Block)
		return failed(closeStartError("coordinator", entry.Block, "the team could not be recorded", err, closeErr))
	}
	return model.TeamStarted{Placement: cmd.Placement, IssueRef: cmd.IssueRef, Entry: entry, Note: started.Note}
}

// setTeamPaused writes paused or running for the team through updateTeams. A team that is gone, stopping or ending is refused
// and left as it is; a team already in the asked state is not an error.
func (g *Gateway) setTeamPaused(cmd model.SetTeamPaused) model.TeamPausedSet {
	out := model.TeamPausedSet{ParentRef: cmd.ParentRef, Paused: cmd.Paused}
	teamsFile, _, err := g.teamPaths()
	if err != nil {
		out.Err = err
		return out
	}
	var note error
	out.Teams, note, out.Err = g.writeTeamPaused(teamsFile, cmd.ParentUID, cmd.Paused)
	out.Note = teamWriteNote(note)
	return out
}

// writeTeamPaused is the guarded write of the pause key, which the drive uses when a child's worktree is refused: the team on parentUID turns paused or
// running through updateTeams. A team that is gone, stopping or ending is refused and left as it is.
func (g *Gateway) writeTeamPaused(teamsFile, parentUID string, paused bool) (teams []model.Team, note, err error) {
	var refusal string
	teams, note, err = g.updateTeams(teamsFile, func(list []model.Team) []model.Team {
		refusal = ""
		i := teamIndex(list, parentUID)
		switch {
		case i < 0:
			refusal = model.TeamNoneReason
		case list[i].State == model.TeamStopping:
			refusal = model.TeamStoppingReason
		case list[i].State == model.TeamEnding:
			refusal = model.TeamEndingReason
		case paused:
			list[i].State = model.TeamPaused
		default:
			list[i].State = model.TeamRunning
		}
		return list
	})
	if err == nil && refusal != "" {
		err = teamRefused(refusal)
	}
	return teams, note, err
}

// teamRefused is a team that cannot be paused or resumed as it stands: gone, stopping or ending.
type teamRefused string

func (e teamRefused) Error() string { return string(e) }

func agentAlive(entries []model.AgentEntry, exited []string, block, uid string) bool {
	return block != "" && slices.ContainsFunc(entries, func(e model.AgentEntry) bool { return e.Block == block && e.IssueUID == uid }) && !slices.Contains(exited, block)
}

func issueHasAgent(entries []model.AgentEntry, exited []string, uid string) bool {
	return slices.ContainsFunc(entries, func(e model.AgentEntry) bool { return e.IssueUID == uid && !slices.Contains(exited, e.Block) })
}

// countRunning counts the children of t that hold a place of the team now: the agent is mapped and has not exited, or the start is
// recorded without a block and recent. A child whose agent exited or whose block closed has freed its place.
func countRunning(t model.Team, entries []model.AgentEntry, exited []string, now time.Time) int {
	n := 0
	for _, c := range t.Children {
		if c.Block == "" && !c.ClaimExpired(now) || c.Block != "" && agentAlive(entries, exited, c.Block, c.UID) {
			n++
		}
	}
	return n
}

func runningChildren(agentsFile string, exited []string, t model.Team, now time.Time) (int, error) {
	entries, err := ReadAgents(agentsFile)
	return countRunning(t, entries, exited, now), err
}

func teamIndex(list []model.Team, uid string) int {
	return slices.IndexFunc(list, func(t model.Team) bool { return t.ParentUID == uid })
}

// driveTeams moves every team of teams.json forward (see model.DriveTeams). Pane-wide failures are Err; a team whose parent the
// daemon cannot show (another daemon's, or kata unreachable) is left as it is.
func (g *Gateway) driveTeams(ctx context.Context, cmd model.DriveTeams) model.TeamsDriven {
	if cmd.Headless {
		return g.headlessDrive(ctx, cmd)
	}
	return g.driveListedTeams(ctx, cmd)
}

// driveListedTeams drives every team of teams.json as cmd asks. A Pane stops at the first team that fails; the headless drive
// goes on to the next, for no Pane is there to be shown the failure and have the others wait on it.
func (g *Gateway) driveListedTeams(ctx context.Context, cmd model.DriveTeams) model.TeamsDriven {
	teamsFile, agentsFile, err := g.teamPaths()
	if err != nil {
		return model.TeamsDriven{Err: err}
	}
	teams, err := ReadTeams(teamsFile)
	if err != nil {
		return model.TeamsDriven{Err: err}
	}
	// A team of another daemon is left as it is, but for the local bookkeeping of a coordinator that exited: its children and its end
	// message are kata writes of its own daemon, which the Pane writes once it is connected to it again.
	daemon, _, err := g.daemonOf(ctx, cmd.Workspace)
	if err != nil {
		return model.TeamsDriven{Err: err}
	}
	// On a read-only connection kata refuses a child's claim and the end message, so no child is claimed or started and nothing is
	// written; a team still retires locally. Asked before any claim, which would otherwise hold the child for TeamPendingMaxAge. A
	// read that fails refuses nothing.
	readOnly := false
	if len(teams) > 0 {
		refused, err := g.readOnlyConnection(ctx, cmd.Workspace)
		readOnly = err == nil && refused
	}
	var out model.TeamsDriven
	for _, t := range teams {
		if err := g.driveTeam(ctx, cmd, teamsFile, agentsFile, t.ParentUID, daemon, readOnly, &out); err != nil {
			if refused, ok := errors.AsType[refusedTeamWrite](err); ok {
				out.Refused = refused.what
			}
			out.Err = cmp.Or(out.Err, err)
			if !cmd.Headless || out.Refused != "" {
				return out
			}
		}
	}
	teams, err = ReadTeams(teamsFile)
	out.Teams, out.Err = teams, cmp.Or(out.Err, err)
	return out
}

// refusedTeamWrite is the Gateway's refusal of a team write (a connection the Pane left), with what the write was for, in the words the
// switch's Notice names it by.
type refusedTeamWrite struct {
	what string
	error
}

func (e refusedTeamWrite) Unwrap() error { return e.error }

func (g *Gateway) driveTeam(ctx context.Context, cmd model.DriveTeams, teamsFile, agentsFile, uid, daemon string, readOnly bool, out *model.TeamsDriven) error {
	teams, err := ReadTeams(teamsFile)
	if err != nil {
		return err
	}
	i := teamIndex(teams, uid)
	if i < 0 {
		return nil
	}
	t := teams[i]
	// Any Pane retires a team (coordinator exited, stopping, gone); only the Pane of the actor that started it starts its children
	// (under another actor they would carry the wrong Agent address) and writes its end message.
	// A headless drive has no Pane to fall back on: a record without an actor is left to a Pane, as every team of another actor is.
	own := t.Actor == cmd.Actor && t.Actor != "" || t.Actor == "" && !cmd.Headless
	entries, err := ReadAgents(agentsFile)
	if err != nil {
		return err
	}
	now := g.now()
	if t.State != model.TeamStopping && !agentAlive(entries, cmd.Exited, t.CoordinatorBlock, t.ParentUID) {
		after, _, err := g.updateTeams(teamsFile, func(list []model.Team) []model.Team {
			if i := teamIndex(list, uid); i >= 0 {
				list[i].State = model.TeamStopping
			}
			return list
		})
		if err != nil {
			return err
		}
		if i := teamIndex(after, uid); i >= 0 {
			t = after[i]
		}
	}
	switch t.State {
	case model.TeamStopping:
		_, note, err := g.updateTeams(teamsFile, func(list []model.Team) []model.Team {
			i := teamIndex(list, uid)
			if i < 0 || list[i].State != model.TeamStopping {
				return list
			}
			if n, err := runningChildren(agentsFile, cmd.Exited, list[i], now); err != nil || n > 0 {
				return list
			}
			return slices.Delete(list, i, i+1)
		})
		noteTeamWrite(out, note)
		return err
	case model.TeamEnding, model.TeamRunning:
		if !own || readOnly || t.OnOtherDaemon(daemon) {
			return nil
		}
		if t.State == model.TeamEnding {
			return g.writeEndMessage(ctx, cmd, teamsFile, uid, out)
		}
		return g.queueTeam(ctx, cmd, teamsFile, agentsFile, t, entries, out)
	}
	return nil
}

func (g *Gateway) queueTeam(ctx context.Context, cmd model.DriveTeams, teamsFile, agentsFile string, t model.Team, entries []model.AgentEntry, out *model.TeamsDriven) error {
	settled, _, err := g.updateTeams(teamsFile, func(list []model.Team) []model.Team {
		if i := teamIndex(list, t.ParentUID); i >= 0 {
			settleClaims(&list[i], entries, g.now())
		}
		return list
	})
	if err != nil {
		return err
	}
	if i := teamIndex(settled, t.ParentUID); i >= 0 {
		t = settled[i]
	}
	hostID, err := g.thisHostID()
	if err != nil {
		return err
	}
	var parent *gen.ShowIssueResponseBody
	var ready []gen.IssueOut
	if _, err := g.call(ctx, cmd.Workspace, func(ctx context.Context, c *Client) (model.Msg, error) {
		var err error
		parent, ready, err = c.readTeamParent(ctx, t.ProjectID, t.ParentUID)
		return nil, err
	}); err != nil {
		if notSent(err) {
			return refusedTeamWrite{"starting the next agent of team " + t.ParentRef, err}
		}
		return nil // the parent is not on this daemon, or kata is not reachable now: the team waits for the next trigger
	}
	childOf := make(map[string]bool, len(parent.Children))
	// A child another host's record holds is neither startable nor finished: the team waits for that agent (Forget on the card
	// clears a dead one) instead of ending with the child never run.
	remoteHeld := false
	for _, c := range parent.Children {
		childOf[c.UID] = true
		if c.Status != "closed" && c.ProjectID == t.ProjectID && !t.Started(c.UID) && model.RemoteHostOn(c.Metadata, hostID) != "" {
			remoteHeld = true
		}
	}
	var candidates []gen.IssueOut
	// A ready child with an agent here (one a person started by hand) is not startable either, and it is not finished: the team
	// waits for that agent instead of ending while it works.
	localHeld := false
	for _, c := range ready {
		if !childOf[c.UID] || c.ProjectID != t.ProjectID || t.Started(c.UID) || model.RemoteHostOn(c.Metadata, hostID) != "" {
			continue
		}
		if issueHasAgent(entries, cmd.Exited, c.UID) {
			localHeld = true
		} else {
			candidates = append(candidates, c)
		}
	}
	held := false
	failed := false
	// A drive with no Pane starts children in the checkout agent.toml or worker.toml names. Without one every claim would fail and
	// stay for model.TeamPendingMaxAge, keeping a Pane bound to the Project from starting that child meanwhile: the team is left to a Pane.
	if cmd.Headless && len(candidates) > 0 && countRunning(t, entries, cmd.Exited, g.now()) < t.Limit {
		if _, err := g.issueCheckout("", t.Project); err != nil {
			out.Failures = append(out.Failures, model.Cannot("start", "an agent for the team on "+t.ParentRef, err))
			return nil
		}
	}
	for _, c := range candidates {
		claimed, full, err := g.claimChild(teamsFile, agentsFile, cmd.Exited, t.ParentUID, c, g.now())
		if err != nil {
			return err
		}
		if full {
			held = true
			break
		}
		if !claimed {
			continue
		}
		start := model.StartAgent{Placement: model.AgentBackground, IssueUID: c.UID, IssueRef: c.QualifiedID, IssueTitle: c.Title,
			ProjectID: c.ProjectID, ProjectName: t.Project, PaneBlock: cmd.PaneBlock, Actor: cmd.Actor, Coordinator: t.CoordinatorAddress,
			Role: model.TeamRole{Parent: t.ParentRef, Worktree: t.Worktree}, Worktree: t.Worktree}
		// A child that another host's record holds is not a candidate (above), so there are no other-host branches to name in a note.
		start.WorkBranch, _ = c.Metadata[model.WorkBranchKey].(string)
		if cmd.BoundProjectID == t.ProjectID {
			start.Workspace = cmd.Workspace
		}
		stopRenewing := g.renewClaim(ctx, teamsFile, t.ParentUID, c.UID)
		started := g.startAgent(ctx, start)
		stopRenewing()
		if notSent(started.Err) {
			// The Pane switched daemons under the start: it was rolled back, and the child is not claimed, so it starts when the
			// team's daemon is back.
			g.dropClaim(teamsFile, t.ParentUID, c.UID)
			return refusedTeamWrite{"starting the next agent of team " + t.ParentRef, started.Err}
		}
		if started.Err != nil {
			failed = true
			out.Failures = append(out.Failures, model.Cannot("start", "an agent on "+c.QualifiedID+" for the team on "+t.ParentRef, started.Err))
			// The claim stays: it expires after model.TeamPendingMaxAge, so a failing start is not retried on every event.
			if _, refused := errors.AsType[checkoutRefusal](started.Err); refused {
				// The checkout cannot host any child's worktree (a detached HEAD, not git, git or ovnfs failing): pause the team instead of
				// failing child after child. A refusal that belongs to this child alone (its branch name, a folder in its way) is its failure
				// and the drive goes on to the next. A team that stopped or ended meanwhile is left as it is.
				_, note, err := g.writeTeamPaused(teamsFile, t.ParentUID, true)
				noteTeamWrite(out, note)
				if err != nil {
					if _, gone := errors.AsType[teamRefused](err); !gone {
						out.Failures = append(out.Failures, model.Cannot("pause", "the team on "+t.ParentRef, err))
					}
				}
				break
			}
			continue
		}
		if started.Problem != "" {
			out.Note = joinNotes(out.Note, "The agent on "+c.QualifiedID+" started, but "+started.Problem+".")
		}
		if err := g.setChildBlock(teamsFile, t.ParentUID, c.UID, started.Entry.Block); err != nil {
			return err
		}
		out.Started = append(out.Started, started.Entry)
	}
	if held || failed || remoteHeld || localHeld {
		return nil
	}
	// Read the record again: children another Pane started are in it now.
	after, err := ReadTeams(teamsFile)
	if err != nil {
		return err
	}
	i := teamIndex(after, t.ParentUID)
	if i < 0 {
		return nil
	}
	if n, err := runningChildren(agentsFile, cmd.Exited, after[i], g.now()); err != nil || n > 0 {
		return err
	}
	return g.endTeam(ctx, cmd, teamsFile, t.ParentUID, out)
}

// claimChild records c as started by the team, before its agent starts, so two Panes never start the same child. claimed is false
// when the team already has the child or the record is gone; full says the limit is reached or the team no longer runs, so no
// other candidate can start either. A recorded start with no block is completed by forgetChild.
func (g *Gateway) claimChild(teamsFile, agentsFile string, exited []string, uid string, c gen.IssueOut, now time.Time) (claimed, full bool, err error) {
	_, _, err = g.updateTeams(teamsFile, func(list []model.Team) []model.Team {
		claimed, full = false, false
		i := teamIndex(list, uid)
		if i < 0 || list[i].State != model.TeamRunning {
			full = true
			return list
		}
		t := &list[i]
		entries, readErr := ReadAgents(agentsFile)
		if readErr != nil {
			full = true
			return list
		}
		settleClaims(t, entries, now)
		if t.Started(c.UID) {
			return list
		}
		running := countRunning(*t, entries, exited, now)
		if running >= t.Limit {
			full = true
			return list
		}
		t.Children = append(t.Children, model.TeamChild{UID: c.UID, Ref: c.QualifiedID, StartedAt: now.UTC().Truncate(time.Second)})
		claimed = true
		return list
	})
	return claimed && err == nil, full && err == nil, err
}

// claimRenewEvery is how often a start in progress renews its child's claim: well inside model.TeamPendingMaxAge, which a start that
// makes a worktree (ovnfs new alone may take minutes) can outlast.
var claimRenewEvery = model.TeamPendingMaxAge / 4

// renewClaim keeps the claim of the child a start is under way for from expiring until the returned stop is called, which waits for
// the last renewal to finish. Another Pane that drives the team sees a claim that is renewed as a start in progress, so it does not
// start a second agent for the child. A renewal that fails is tried again at the next tick.
func (g *Gateway) renewClaim(ctx context.Context, teamsFile, parentUID, childUID string) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(claimRenewEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				_, _, _ = g.updateTeams(teamsFile, func(list []model.Team) []model.Team {
					if i := teamIndex(list, parentUID); i >= 0 {
						for j := range list[i].Children {
							if c := &list[i].Children[j]; c.UID == childUID && c.Block == "" {
								c.RenewedAt = g.now().UTC().Truncate(time.Second)
							}
						}
					}
					return list
				})
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// dropClaim removes the claim of the child a start did not make (a child with a block is the team's).
func (g *Gateway) dropClaim(teamsFile, parentUID, childUID string) {
	_, _, _ = g.updateTeams(teamsFile, func(list []model.Team) []model.Team {
		if i := teamIndex(list, parentUID); i >= 0 {
			list[i].Children = slices.DeleteFunc(list[i].Children, func(c model.TeamChild) bool { return c.UID == childUID && c.Block == "" })
		}
		return list
	})
}

func (g *Gateway) setChildBlock(teamsFile, parentUID, childUID, block string) error {
	_, _, err := g.updateTeams(teamsFile, func(list []model.Team) []model.Team {
		i := teamIndex(list, parentUID)
		if i < 0 {
			return list
		}
		t := &list[i]
		for j := range t.Children {
			if t.Children[j].UID == childUID {
				t.Children[j].Block = block
			}
		}
		return list
	})
	return err
}

func (g *Gateway) endTeam(ctx context.Context, cmd model.DriveTeams, teamsFile, uid string, out *model.TeamsDriven) error {
	claimed := false
	if _, _, err := g.updateTeams(teamsFile, func(list []model.Team) []model.Team {
		claimed = false
		if i := teamIndex(list, uid); i >= 0 && list[i].State == model.TeamRunning {
			list[i].State = model.TeamEnding
			claimed = true
		}
		return list
	}); err != nil || !claimed {
		return err
	}
	return g.writeEndMessage(ctx, cmd, teamsFile, uid, out)
}

// writeEndMessage writes the end message of an ending team to its coordinator's address, from the Pane's actor with no teammate, and
// removes the record once it is written. A message the coordinator has not cleared is never replaced: the record stays ending
// and a later drive writes the message once the address is clear.
func (g *Gateway) writeEndMessage(ctx context.Context, cmd model.DriveTeams, teamsFile, uid string, out *model.TeamsDriven) error {
	teams, err := ReadTeams(teamsFile)
	if err != nil {
		return err
	}
	i := teamIndex(teams, uid)
	if i < 0 || teams[i].State != model.TeamEnding {
		return nil
	}
	t := teams[i]
	var sent model.AgentMessageSent
	_, err = g.call(ctx, cmd.Workspace, func(ctx context.Context, c *Client) (model.Msg, error) {
		shown, err := c.showIssue(ctx, t.ProjectID, t.ParentUID)
		if err != nil {
			return nil, daemonError(err)
		}
		sent, err = c.SendAgentMessage(ctx, model.SendAgentMessage{ProjectID: t.ProjectID, UID: t.ParentUID, Actor: cmd.Actor,
			Address: t.CoordinatorAddress, Message: TeamEndMessage(t, shown.Children)})
		return nil, err
	})
	if notSent(err) {
		return refusedTeamWrite{"the end message of team " + t.ParentRef, err}
	}
	if err != nil || sent.Held != "" {
		return nil //nolint:nilerr // the next drive tries again
	}
	_, note, err := g.updateTeams(teamsFile, func(list []model.Team) []model.Team {
		if i := teamIndex(list, uid); i >= 0 && list[i].State == model.TeamEnding {
			return slices.Delete(list, i, i+1)
		}
		return list
	})
	noteTeamWrite(out, note)
	return err
}

func TeamEndMessage(t model.Team, children []gen.IssueOut) string {
	var closed, open []string
	for _, c := range children {
		label := c.QualifiedID + " " + c.Title
		if c.Status == "closed" {
			closed = append(closed, label)
		} else {
			open = append(open, label)
		}
	}
	list := func(items []string) string {
		if len(items) == 0 {
			return "none"
		}
		return strings.Join(items, "; ")
	}
	return fmt.Sprintf("The team on %s has no child left to start and none is running. Children closed (%d): %s. Children still open (%d): %s.",
		t.ParentRef, len(closed), list(closed), len(open), list(open))
}

func (g *Gateway) ReadTeamFiles() ([]model.Team, []model.AgentEntry, []model.AgentState, error) {
	teamsFile, agentsFile, err := g.teamPaths()
	if err != nil {
		return nil, nil, nil, err
	}
	teams, err := ReadTeams(teamsFile)
	if err != nil {
		return nil, nil, nil, err
	}
	entries, err := ReadAgents(agentsFile)
	if err != nil {
		return nil, nil, nil, err
	}
	states, err := g.agentStates(context.Background(), agentsFile, entries)
	return teams, entries, states, err
}

// readTeamParent reads a team's parent Issue with its children, and the Project's ready Issues that nobody owns, which the queue
// and the Team page read alike.
func (c *Client) readTeamParent(ctx context.Context, projectID int64, parentUID string) (*gen.ShowIssueResponseBody, []gen.IssueOut, error) {
	shown, err := c.showIssue(ctx, projectID, parentUID)
	if err != nil {
		return nil, nil, daemonError(err)
	}
	unowned := true
	r, err := c.ReadyIssuesWithResponse(ctx, &gen.ReadyIssuesRequestOptions{
		PathParams: &gen.ReadyIssuesPath{ProjectID: projectID}, Query: &gen.ReadyIssuesQuery{Unowned: &unowned}})
	if err != nil {
		return nil, nil, daemonError(err)
	}
	return shown, r.JSON200.Issues, nil
}

func (c *Client) ReadTeamKids(ctx context.Context, hostID string, cmd model.LoadTeamKids) (model.TeamKidsLoaded, error) {
	shown, issues, err := c.readTeamParent(ctx, cmd.ProjectID, cmd.ParentUID)
	if err != nil {
		return model.TeamKidsLoaded{}, err
	}
	ready := make(map[string]bool, len(issues))
	for _, i := range issues {
		ready[i.UID] = true
	}
	kids := make([]model.TeamKid, 0, len(shown.Children))
	for _, i := range shown.Children {
		kids = append(kids, model.TeamKid{UID: i.UID, Ref: i.QualifiedID, ProjectID: i.ProjectID, Closed: i.Status == "closed", Ready: ready[i.UID],
			RemoteHost: model.RemoteHostOn(i.Metadata, hostID)})
	}
	return model.TeamKidsLoaded{Kids: kids}, nil
}

func (c *Client) ResolveComment(ctx context.Context, cmd model.ResolveComment) (model.CommentResolved, error) {
	shown, err := c.showIssue(ctx, cmd.ProjectID, cmd.UID)
	if err != nil {
		return model.CommentResolved{}, daemonError(err)
	}
	want := model.CommentHandle(cmd.Handle)
	for _, comment := range shown.Comments {
		if model.CommentHandle(comment.UID) == want {
			return model.CommentResolved{CommentUID: comment.UID}, nil
		}
	}
	return model.CommentResolved{}, model.ErrNoSuchComment
}

// settleClaims resolves the children recorded without a block for longer than model.TeamPendingMaxAge: a Pane that died after starting
// the agent but before recording its block left one whose agent runs, which takes that agent's block (an entry on the child's Issue
// that this team's coordinator started after the claim; an agent a person started by hand is not the team's); a claim with no such
// agent goes, so the child can be started.
func settleClaims(t *model.Team, entries []model.AgentEntry, now time.Time) {
	for j := range t.Children {
		child := &t.Children[j]
		if !child.ClaimExpired(now) {
			continue
		}
		if k := slices.IndexFunc(entries, func(e model.AgentEntry) bool {
			return e.IssueUID == child.UID && t.CoordinatorAddress != "" && e.Coordinator == t.CoordinatorAddress && !e.StartedAt.Before(child.StartedAt)
		}); k >= 0 {
			child.Block = entries[k].Block
		}
	}
	t.Children = slices.DeleteFunc(t.Children, func(child model.TeamChild) bool { return child.ClaimExpired(now) })
}

// errNoBlocksListed is the headless drive's refusal of a Tern that lists no block at all: no window is attached, or Tern did not say,
// and every agent would look closed.
var errNoBlocksListed = errors.New("Tern lists no blocks, so no agent can be judged closed; nothing was changed")

// headlessDrive is the drive of no Pane (see model.DriveTeams.Headless): the blocks Tern lists as exited and the entries of agents.json
// whose block it no longer lists are what a Pane's relays would say, the entries of closed blocks are retired as a Pane retires them,
// and every team is driven under its own recorded actor. With no team and no entry it asks nobody. A listing that fails, or lists no
// block, changes nothing.
func (g *Gateway) headlessDrive(ctx context.Context, cmd model.DriveTeams) model.TeamsDriven {
	teamsFile, agentsFile, err := g.teamPaths()
	if err != nil {
		return model.TeamsDriven{Err: err}
	}
	teams, err := ReadTeams(teamsFile)
	if err != nil {
		return model.TeamsDriven{Err: err}
	}
	entries, err := ReadAgents(agentsFile)
	if err != nil {
		return model.TeamsDriven{Err: err}
	}
	if len(teams) == 0 && len(entries) == 0 {
		return model.TeamsDriven{}
	}
	exited, err := g.headlessExited(ctx, agentsFile, cmd.HostLoadedAt, entries)
	if err != nil {
		return model.TeamsDriven{Err: err}
	}
	// No Pane starts the children: they have no starting Pane, and start in the checkout agent.toml or worker.toml names.
	cmd.Exited, cmd.PaneBlock, cmd.BoundProjectID = exited, "", 0
	// One drive per actor the records name: a team is driven only by its own, and the retirement a drive does repeats harmlessly.
	var actors []string
	for _, t := range teams {
		if t.Actor != "" && !slices.Contains(actors, t.Actor) {
			actors = append(actors, t.Actor)
		}
	}
	if len(actors) == 0 {
		actors = []string{""}
	}
	var out model.TeamsDriven
	for _, actor := range actors {
		cmd.Actor = actor
		driven := g.driveListedTeams(ctx, cmd)
		out.Teams, out.Refused = driven.Teams, cmp.Or(out.Refused, driven.Refused)
		out.Started = append(out.Started, driven.Started...)
		out.Failures = append(out.Failures, driven.Failures...)
		out.Note = joinNotes(out.Note, driven.Note)
		out.Err = cmp.Or(out.Err, driven.Err)
	}
	return out
}

// headlessExited is what a drive with no Pane takes as the exited blocks, for the Teams' drive and the Crunch runs' alike: those
// Tern lists as exited, and those of the entries retired now as a Pane retires them. entries are the ones the drive read first. A
// listing that fails, or lists no block, changes nothing and is an error.
func (g *Gateway) headlessExited(ctx context.Context, agentsFile string, hostLoadedAt time.Time, entries []model.AgentEntry) ([]string, error) {
	listed, _, err := g.blockListing(ctx, true)
	if err != nil {
		return nil, fmt.Errorf("cannot ask Tern which blocks are open: %w", err)
	}
	if len(listed.live) == 0 {
		return nil, errNoBlocksListed
	}
	// A block missing from the listing is marked missing_since on the first drive that finds it so, and its entry is retired only by
	// a drive at least HeadlessRetireAfter later (and that long after the host half loaded) that finds it missing again on the
	// confirming listing: a listing that lacks windows is not proof that an agent is gone. Absent blocks count as exited only once
	// retired; a block Tern lists as exited counts at once.
	kept := entries
	if len(entries) > 0 {
		if err := g.markMissing(agentsFile, entries, listed); err != nil {
			return nil, err
		}
		marked, err := ReadAgents(agentsFile)
		if err != nil {
			return nil, err
		}
		now := g.now()
		retirable := !hostLoadedAt.IsZero() && now.Sub(hostLoadedAt) >= model.HeadlessRetireAfter
		overdue := make(map[string]bool, len(marked))
		for _, e := range marked {
			overdue[e.Block] = retirable && e.MissingSince != nil && now.Sub(*e.MissingSince) >= model.HeadlessRetireAfter
		}
		// Whatever the cached listing says is confirmed with a fresh one before an entry goes (reconcileAgents), and what is judged
		// exited rests on that confirming listing: a block the first one omitted may be alive in it.
		current, confirmed, askErr, err := g.reconcileAgentsListed(ctx, agentsFile, "", false, true, func(block string) bool { return overdue[block] })
		if err != nil || askErr != nil {
			return nil, cmp.Or(err, askErr)
		}
		kept = current
		if confirmed.live != nil {
			listed = confirmed
			if err := g.markMissing(agentsFile, entries, listed); err != nil {
				return nil, err
			}
		}
	}
	exited := slices.Sorted(maps.Keys(listed.exited))
	for _, e := range entries {
		retired := !slices.ContainsFunc(kept, func(k model.AgentEntry) bool { return k.Block == e.Block })
		if retired && !listed.live[e.Block] && !slices.Contains(exited, e.Block) {
			exited = append(exited, e.Block)
		}
	}
	return exited, nil
}

// markMissing sets missing_since, from the gateway's clock, on the entries of agents.json whose block listed does not show and have
// none, and clears it on those it shows: the mark keeps the time of the first miss across drives. Only the entries of known (those the
// drive read first) are judged, since a block started since is in no listing yet; what is marked now is read from the file each time,
// so the confirming listing undoes what the first one marked.
func (g *Gateway) markMissing(file string, known []model.AgentEntry, listed blockListing) error {
	current, err := ReadAgents(file)
	if err != nil {
		return err
	}
	judged := make(map[string]bool, len(known))
	for _, e := range known {
		judged[e.Block] = true
	}
	changed := false
	for _, e := range current {
		if judged[e.Block] && listed.live[e.Block] == (e.MissingSince != nil) {
			changed = true
		}
	}
	if !changed {
		return nil
	}
	now := g.now().UTC().Truncate(time.Second)
	_, err = UpdateAgents(file, func(list []model.AgentEntry) []model.AgentEntry {
		for i := range list {
			e := &list[i]
			switch {
			case !judged[e.Block]:
			case listed.live[e.Block]:
				e.MissingSince = nil
			case e.MissingSince == nil:
				e.MissingSince = &now
			}
		}
		return list
	})
	return err
}
