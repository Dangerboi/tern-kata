package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

const teamUsage = "usage: tern-kata team <ref> [--json] [--daemon <name>] | tern-kata team start <ref> [--limit <1-8>] [--no-worktrees] [--background|--split|--tab] [--json] [--daemon <name>] [--as <actor>] | tern-kata team pause|resume <ref> [--json] [--daemon <name>] | tern-kata team drive [--daemon <name>]"

// HostLoadedEnv is the variable the host half sets, in Unix seconds, to the time it was loaded, for the drives it asks for.
const HostLoadedEnv = "TERN_KATA_HOST_LOADED_AT"

// teamVerbs are the verbs that name a parent Issue and write: a lone one is no verb but the ref of that spelling.
var teamVerbs = []string{"start", "pause", "resume"}

// teamFlags is the flag table of `team`: its parser and both completions read it. --limit is kept as written for planTeam to judge.
var teamFlags = slices.Concat(placementFlags, []tableFlag{
	{"limit", true, "children that run at once, 1 to 8 (default 2)", func(p *LaunchPlan, v string) { p.limitRaw = v }},
	{"no-worktrees", false, "start the children in the shared checkout, not in a worktree each", func(p *LaunchPlan, _ string) { p.NoWorktrees = true }},
	{"daemon", true, "a daemon catalog name", func(p *LaunchPlan, v string) { p.Daemon = v }},
	{"json", false, "print the team as JSON", func(p *LaunchPlan, _ string) { p.JSON = true }},
	{"as", true, "an actor", func(p *LaunchPlan, v string) { p.fallbackAuthor = v }},
})

// planTeam parses `tern-kata team`: `team <ref>` reads a team, `team drive` drives them with no Pane, and `team start|pause|resume
// <ref>` write. Only `start` takes the limit, worktree mode, placement and actor flags; a verb needs its ref, so `team start a b`
// and `team a b` are refused, while `team start` alone reads the ref "start". The starter block is the caller's TERN_PANE, kept for
// --split only.
func planTeam(args []string, lookup func(string) (string, bool)) (LaunchPlan, error) {
	plan := LaunchPlan{Subcommand: "team"}
	operands, err := scanOperands(args, flagReader("team", args, &plan))
	if err != nil {
		return LaunchPlan{}, fmt.Errorf("%w; %s", err, teamUsage)
	}
	switch {
	case len(operands) == 0:
		return LaunchPlan{}, errors.New(teamUsage)
	case operands[0] == "drive": // it has an i and a u, which no short id has, so it names no Issue
		if len(operands) != 1 {
			return LaunchPlan{}, fmt.Errorf("team: unexpected argument %s; %s", operands[1], teamUsage)
		}
		plan.Drive = true
		// The host half sets the time it was loaded once per load (teamdrive.luau); a drive from a shell has none.
		if v, ok := lookup(HostLoadedEnv); ok && strings.TrimSpace(v) != "" {
			secs, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil || secs <= 0 {
				return LaunchPlan{}, fmt.Errorf("team: %s is not a Unix time in seconds: %q", HostLoadedEnv, v)
			}
			plan.HostLoadedAt = time.Unix(secs, 0)
		}
	case len(operands) == 2 && slices.Contains(teamVerbs, operands[0]):
		plan.TeamVerb, plan.TargetRef = operands[0], operands[1]
	case len(operands) == 1 && slices.Contains(teamVerbs, operands[0]) && operands[0] != "start": // pause and resume are no short id
		return LaunchPlan{}, fmt.Errorf("team: %s needs the parent Issue's ref; %s", operands[0], teamUsage)
	case len(operands) == 1:
		plan.TargetRef = operands[0]
	default:
		return LaunchPlan{}, fmt.Errorf("team: unexpected argument %s; %s", operands[1], teamUsage)
	}
	if !plan.Drive && strings.TrimSpace(plan.TargetRef) == "" {
		return LaunchPlan{}, errors.New(teamUsage)
	}
	startOnly := plan.limitRaw != "" || plan.NoWorktrees || len(plan.Placements) > 0 || plan.fallbackAuthor != ""
	switch {
	case startOnly && plan.TeamVerb != "start":
		return LaunchPlan{}, fmt.Errorf("team: --limit, --no-worktrees, --background, --split, --tab and --as apply to `tern-kata team start` only; %s", teamUsage)
	case plan.Drive && plan.JSON:
		return LaunchPlan{}, fmt.Errorf("team: --json applies to `tern-kata team <ref>` and its verbs, not to drive; %s", teamUsage)
	}
	if plan.TeamVerb == "" {
		return plan, nil
	}
	plan.Actor, plan.InboxUser = callerActor(plan.fallbackAuthor, lookup)
	if plan.TeamVerb != "start" {
		return plan, nil
	}
	plan.TeamLimit = model.TeamDefaultLimit
	if plan.limitRaw != "" {
		limit, err := strconv.Atoi(plan.limitRaw)
		if err != nil || limit < model.TeamMinLimit || limit > model.TeamMaxLimit {
			return LaunchPlan{}, fmt.Errorf("team: --limit takes a number from %d to %d, not %q; %s", model.TeamMinLimit, model.TeamMaxLimit, plan.limitRaw, teamUsage)
		}
		plan.TeamLimit = limit
	}
	if err := placementOf(&plan, "team start", teamUsage, lookup); err != nil {
		return LaunchPlan{}, err
	}
	return plan, nil
}

// teamJSON is the Team as `team <ref> --json` and the write verbs print it: Go field names, one object. The read and every verb
// print this one shape, built from the same rows `team <ref>` tabulates.
type teamJSON struct {
	ParentRef   string
	State       string
	Limit       int
	Coordinator string
	Worktree    bool
	Children    []teamChildJSON
	// Note says why the children are not listed (no daemon answered) and, after a write, what went wrong beside it.
	Note string `json:",omitempty"`
}

type teamChildJSON struct {
	Ref     string
	State   string
	Address string
	Branch  string
}

// teamNeedsDaemon is said in place of the children of a team named by the Binding alone: only the daemon lists them.
const teamNeedsDaemon = "The children need the daemon, which did not answer."

// teamRead is a team with the rows the read and the verbs print for it; note says why there are none when no daemon answered.
type teamRead struct {
	team model.Team
	rows []model.TeamRow
	note string
}

// readTeam is the team plan.TargetRef names with its rows, as the read prints it. A team of another daemon is refused.
func readTeam(plan LaunchPlan, workspace string, files func() ([]model.Team, []model.AgentEntry, []model.AgentState, error), now time.Time, send func(model.Cmd) model.Msg) (teamRead, error) {
	teams, entries, states, err := files()
	if err != nil {
		return teamRead{}, subcommandError{err}
	}
	t, verdict, found, err := teamOnRef(teams, plan.TargetRef, plan.ReachedDaemon, workspace, send)
	if err != nil {
		return teamRead{}, subcommandError{err}
	}
	if !found {
		return teamRead{}, subcommandError{fmt.Errorf("no team on %s; `tern-kata agents` lists the running agents", plan.TargetRef)}
	}
	if verdict.other(teamEntry(t)) {
		return teamRead{}, subcommandError{fmt.Errorf("the team on %s: %s", t.ParentRef, verdict.refusal(plan.Daemon, t.DaemonName))}
	}
	return teamWithRows(t, verdict.bindingOnly, workspace, entries, states, now, send)
}

// teamWithRows lists the children of t. A team that only the folder's Binding named has no daemon to list them: it prints without
// them, with the note that they need the daemon.
func teamWithRows(t model.Team, bindingOnly bool, workspace string, entries []model.AgentEntry, states []model.AgentState, now time.Time, send func(model.Cmd) model.Msg) (teamRead, error) {
	if bindingOnly {
		return teamRead{team: t, note: teamNeedsDaemon}, nil
	}
	loaded := send(model.LoadTeamKids{Workspace: workspace, ProjectID: t.ProjectID, ParentUID: t.ParentUID}).(model.TeamKidsLoaded)
	if loaded.Err != nil {
		return teamRead{}, subcommandError{fmt.Errorf("cannot read the children of %s: %w", t.ParentRef, loaded.Err)}
	}
	return teamRead{team: t, rows: model.TeamRows(t, entries, states, loaded.Kids, now)}, nil
}

func printTeamJSON(out io.Writer, read teamRead) error {
	t := read.team
	team := teamJSON{ParentRef: t.ParentRef, State: string(t.State), Limit: t.Limit, Coordinator: t.CoordinatorAddress, Worktree: t.Worktree, Children: []teamChildJSON{}, Note: read.note}
	for _, r := range read.rows {
		team.Children = append(team.Children, teamChildJSON{Ref: r.Ref, State: r.State, Address: r.Address, Branch: r.Branch})
	}
	line, err := json.Marshal(team)
	if err != nil {
		return subcommandError{err}
	}
	_, err = fmt.Fprintln(out, string(line))
	return err
}

// runTeam is `team <ref>`: the team's state, limit and coordinator, then a row for each child; read-only.
func runTeam(plan LaunchPlan, workspace string, files func() ([]model.Team, []model.AgentEntry, []model.AgentState, error), now time.Time, send func(model.Cmd) model.Msg, out io.Writer) error {
	read, err := readTeam(plan, workspace, files, now, send)
	if err != nil {
		return err
	}
	return printTeam(out, plan.JSON, read)
}

func printTeam(out io.Writer, asJSON bool, read teamRead) error {
	if asJSON {
		return printTeamJSON(out, read)
	}
	report := model.TeamReport(read.team, read.rows)
	if read.note != "" {
		report = model.TeamHeader(read.team) + read.note + "\n"
	}
	_, err := io.WriteString(out, report)
	return err
}

// runTeamCommand is `team` as the dispatcher runs it for every form but drive: --daemon's switch on connection 0 first (the writes
// are asked on it), then the form; the daemon it reached is asked, once, when a verb needs it for the other-daemon refusal.
func runTeamCommand(plan LaunchPlan, workspace string, currentDaemon func() string, files func() ([]model.Team, []model.AgentEntry, []model.AgentState, error), now time.Time, send func(model.Cmd) model.Msg, out io.Writer) error {
	if plan.TeamVerb == "start" {
		if reason := startRefusal(plan); reason != "" {
			return subcommandError{errors.New(reason)}
		}
	}
	if err := switchDaemon(plan, workspace, send); err != nil {
		return err
	}
	plan.ReachedDaemon = currentDaemon
	switch plan.TeamVerb {
	case "start":
		return runTeamStart(plan, workspace, files, now, send, out)
	case "pause", "resume":
		return runTeamPause(plan, workspace, files, now, send, out)
	}
	return runTeam(plan, workspace, files, now, send, out)
}

// runTeamStart is `team start`: it loads the parent, asks the refusals the Agent card asks (the open children are counted from the
// parent's own Project, as the gateway counts them), sends the StartTeam the card's dialog sends, then runs one headless drive so
// the first child starts at once. Workspace is "" so the gateway takes the checkout from agent.toml or worker.toml.
func runTeamStart(plan LaunchPlan, workspace string, files func() ([]model.Team, []model.AgentEntry, []model.AgentState, error), now time.Time, send func(model.Cmd) model.Msg, out io.Writer) error {
	target, err := loadAgentTarget(workspace, plan.TargetRef, send)
	if err != nil {
		return subcommandError{err}
	}
	issue := target.Issue
	teams, _, _, err := files()
	if err != nil {
		return subcommandError{err}
	}
	loaded := send(model.LoadTeamKids{Workspace: workspace, ProjectID: issue.ProjectID, ParentUID: issue.UID}).(model.TeamKidsLoaded)
	if loaded.Err != nil {
		return subcommandError{fmt.Errorf("cannot read the children of %s: %w", issue.QualifiedID, loaded.Err)}
	}
	open := 0
	for _, k := range loaded.Kids {
		if !k.Closed && k.ProjectID == issue.ProjectID {
			open++
		}
	}
	if reason := model.TeamStartRefusal(issue, teams, open); reason != "" {
		return subcommandError{errors.New(model.Refused("start", "a team on "+issue.QualifiedID, model.Clause(reason)))}
	}
	started, ok := send(model.StartTeam{Placement: plan.StartPlacement, IssueUID: issue.UID, IssueRef: issue.QualifiedID, IssueTitle: issue.Title,
		ProjectID: issue.ProjectID, ProjectName: issue.ProjectName, PaneBlock: plan.PaneBlock, Actor: verifiedActor(plan.Actor, daemonVerified(workspace, send)),
		Limit: plan.TeamLimit, Worktree: !plan.NoWorktrees}).(model.TeamStarted)
	if !ok {
		return subcommandError{errors.New("the start was not answered")}
	}
	if started.Err != nil {
		return subcommandError{errors.New(model.Cannot("start", "a team on "+issue.QualifiedID, started.Err))}
	}
	note := ""
	if started.Note != "" {
		note = model.NoteSentence(started.Note)
	}
	return finishTeamWrite(plan, workspace, started.Sentence(), note, true, false, issue.UID, files, now, send, out)
}

// runTeamPause is `team pause` and `team resume`: the team is found in teams.json, refused as the card refuses it, and the verb
// names the state it writes, so a repeat is a write of the same state. A resume drives once, as the card's resume does.
func runTeamPause(plan LaunchPlan, workspace string, files func() ([]model.Team, []model.AgentEntry, []model.AgentState, error), now time.Time, send func(model.Cmd) model.Msg, out io.Writer) error {
	teams, _, _, err := files()
	if err != nil {
		return subcommandError{err}
	}
	paused := plan.TeamVerb == "pause"
	t, verdict, found, err := teamOnRef(teams, plan.TargetRef, plan.ReachedDaemon, workspace, send)
	if err != nil {
		return subcommandError{errors.New(model.Cannot(plan.TeamVerb, "the team on "+plan.TargetRef, err))}
	}
	refuse := func(reason string) error {
		return subcommandError{errors.New(model.Refused(plan.TeamVerb, "the team on "+plan.TargetRef, model.Clause(reason)))}
	}
	switch {
	case !found:
		return refuse(model.TeamNoneReason)
	case verdict.other(teamEntry(t)):
		return subcommandError{fmt.Errorf("the team on %s: %s", t.ParentRef, verdict.refusal(plan.Daemon, t.DaemonName))}
	}
	if reason := model.TeamPauseRefusal(teams, t.ParentUID); reason != "" {
		return refuse(reason)
	}
	set, ok := send(model.SetTeamPaused{ParentUID: t.ParentUID, ParentRef: t.ParentRef, Paused: paused}).(model.TeamPausedSet)
	if !ok {
		return subcommandError{errors.New("the write was not answered")}
	}
	if set.Err != nil {
		text := model.Cannot(plan.TeamVerb, "the team on "+t.ParentRef, set.Err)
		if set.Note != "" {
			text += " " + set.Note
		}
		return subcommandError{errors.New(text)}
	}
	sentence := set.Sentence()
	if verdict.bindingOnly && !paused {
		sentence += " " + teamNoDriveNeedsDaemon
	}
	return finishTeamWrite(plan, workspace, sentence, set.Note, !paused, verdict.bindingOnly, t.ParentUID, files, now, send, out)
}

// teamNoDriveNeedsDaemon is said after a resume that only the Binding named: no daemon answered, so no child was started now.
const teamNoDriveNeedsDaemon = "No daemon answered, so no child was started now."

// finishTeamWrite is what a team write ends with: the drive of no Pane when drive is set (a start and a resume; a team that only the
// Binding named has no daemon to drive with, so none), then what was said and what the drive started, or with --json the team as it
// stands, found again by its parent's uid and with the verdict the write was made under, never resolved a second time. A failing
// drive is the exit status, after the lines of what was written and started: the write itself stays. note is what went wrong beside
// the write; sentence says it too, and --json gives it as Note.
func finishTeamWrite(plan LaunchPlan, workspace, sentence, note string, drive, bindingOnly bool, parentUID string, files func() ([]model.Team, []model.AgentEntry, []model.AgentState, error), now time.Time, send func(model.Cmd) model.Msg, out io.Writer) error {
	var driveErr error
	var lines []string
	if drive && !bindingOnly {
		var driven model.TeamsDriven
		driven, driveErr = driveTeamsNow(workspace, time.Time{}, send)
		lines = driveReport(driven)
		if !strings.Contains(note, driven.Note) {
			note += " " + driven.Note
		}
	}
	if plan.JSON {
		teams, entries, states, err := files()
		if err != nil {
			return subcommandError{err}
		}
		i := slices.IndexFunc(teams, func(t model.Team) bool { return t.ParentUID == parentUID })
		if i < 0 {
			return subcommandError{errors.New("the team is gone")}
		}
		read, err := teamWithRows(teams[i], bindingOnly, workspace, entries, states, now, send)
		if err != nil {
			return err
		}
		if drive && bindingOnly {
			read.note += " " + teamNoDriveNeedsDaemon
		}
		read.note = strings.TrimSpace(read.note + " " + strings.TrimSpace(note))
		if err := printTeamJSON(out, read); err != nil {
			return err
		}
		return driveErr
	}
	for _, line := range append([]string{sentence}, lines...) {
		if _, err := fmt.Fprintln(out, line); err != nil {
			return err
		}
	}
	return driveErr
}

// teamOnRef is the team whose Issue the ref names, matched per daemon: a team of this daemon is found first; only when none of
// this daemon's teams answers is a team of another daemon returned, for the verbs to refuse by daemon. A team of another daemon with
// the same short id never shadows this daemon's. The ref is read as the agents' is (issueMatcher), over the teams of every daemon
// together: a short id is the Issue the daemon says it names, so another Project's team of the same short id is neither taken
// for it nor refused as the team "on daemon X"; with the daemon unreachable the folder's Binding decides: one team is taken, and
// several (of different daemons) are refused, naming the daemons.
func teamOnRef(teams []model.Team, ref string, reached func() string, workspace string, send func(model.Cmd) model.Msg) (model.Team, issueRef, bool, error) {
	entries := make([]model.AgentEntry, len(teams))
	for i, t := range teams {
		entries[i] = teamEntry(t)
	}
	match, err := issueMatcher(workspace, ref, reached, entries, send)
	if err != nil {
		return model.Team{}, issueRef{}, false, err
	}
	if match.bindingOnly {
		var daemons []string
		var first model.Team
		for i, t := range teams {
			if match.names(entries[i]) {
				if len(daemons) == 0 {
					first = t
				}
				daemons = append(daemons, model.DaemonLabel(t.DaemonName))
			}
		}
		switch len(daemons) {
		case 0:
			return model.Team{}, match, false, nil
		case 1:
			return first, match, true, nil
		}
		return model.Team{}, match, false, fmt.Errorf("%d teams on %s match, and no daemon answered to say which is meant (teams of: %s); try again when it answers", len(daemons), ref, strings.Join(daemons, ", "))
	}
	for _, away := range []bool{false, true} {
		for i, t := range teams {
			if match.names(entries[i]) && match.other(entries[i]) == away {
				return t, match, true, nil
			}
		}
	}
	return model.Team{}, match, false, nil
}

// teamEntry is the entry the ref matchers read a team as: its parent Issue and the daemon it runs on.
func teamEntry(t model.Team) model.AgentEntry {
	return model.AgentEntry{IssueUID: t.ParentUID, IssueRef: t.ParentRef, DaemonUID: t.DaemonUID}
}
