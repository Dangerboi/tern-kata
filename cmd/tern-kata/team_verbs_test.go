package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func teamPlan(t *testing.T, env map[string]string, args ...string) LaunchPlan {
	t.Helper()
	plan, err := PlanLaunch(append([]string{"team"}, args...), peerEnv(env), "test")
	if err != nil {
		t.Fatalf("team %v: %v", args, err)
	}
	return plan
}

func TestTeamVerbsPlanTheirFlags(t *testing.T) {
	env := map[string]string{"TERN_PANE": " 42 ", "KATA_AUTHOR": "dana"}
	for name, tc := range map[string]struct {
		args      []string
		verb      string
		limit     int
		noTrees   bool
		placement model.AgentPlacement
		block     string
	}{
		"start defaults":         {[]string{"start", "demo#aa11"}, "start", 2, false, model.AgentBackground, ""},
		"flags before the verb":  {[]string{"--limit", "8", "start", "demo#aa11"}, "start", 8, false, model.AgentBackground, ""},
		"lowest limit":           {[]string{"start", "demo#aa11", "--limit=1"}, "start", 1, false, model.AgentBackground, ""},
		"no worktrees":           {[]string{"start", "demo#aa11", "--no-worktrees"}, "start", 2, true, model.AgentBackground, ""},
		"split names the caller": {[]string{"start", "demo#aa11", "--split"}, "start", 2, false, model.AgentSplit, "42"},
		"tab has no starter":     {[]string{"start", "demo#aa11", "--tab"}, "start", 2, false, model.AgentTab, ""},
		"pause":                  {[]string{"pause", "demo#aa11"}, "pause", 0, false, "", ""},
		"resume":                 {[]string{"resume", "aa11", "--json"}, "resume", 0, false, "", ""},
	} {
		plan := teamPlan(t, env, tc.args...)
		if plan.TeamVerb != tc.verb || plan.TeamLimit != tc.limit || plan.NoWorktrees != tc.noTrees || plan.StartPlacement != tc.placement || plan.PaneBlock != tc.block ||
			plan.Subcommand != "team" || plan.Drive || plan.Actor != "dana" {
			t.Errorf("%s: plan %+v", name, plan)
		}
	}
	if plan := teamPlan(t, env, "start", "demo#aa11", "--as", "bob", "--daemon", "home", "--json"); plan.Actor != "bob" || plan.Daemon != "home" || !plan.JSON || plan.TargetRef != "demo#aa11" {
		t.Errorf("as, daemon and json: %+v", plan)
	}
}

// A lone `start` is the read of the Issue whose short id is "start"; the other verbs are no short id, so alone they are a usage error.
func TestTeamStartAloneStillReadsARef(t *testing.T) {
	if plan := teamPlan(t, nil, "start"); plan.TeamVerb != "" || plan.TargetRef != "start" {
		t.Errorf("team start: %+v", plan)
	}
	if plan := teamPlan(t, nil, "demo#aa11", "--json"); plan.TeamVerb != "" || !plan.JSON {
		t.Errorf("team <ref> --json: %+v", plan)
	}
}

func TestTeamRefusesABadCommandLineAsUsage(t *testing.T) {
	for _, args := range [][]string{
		{"team", "pause"}, {"team", "resume"}, {"team", "start", "a", "b"}, {"team", "pause", "a", "b"}, {"team", "a", "b"},
		{"team", "start", "a", "--limit", "0"}, {"team", "start", "a", "--limit", "9"}, {"team", "start", "a", "--limit", "two"}, {"team", "start", "a", "--limit"},
		{"team", "start", "a", "--split", "--tab"}, {"team", "start", "a", "--background", "--background"},
		{"team", "a", "--limit", "3"}, {"team", "a", "--no-worktrees"}, {"team", "a", "--tab"}, {"team", "a", "--as", "bob"},
		{"team", "pause", "a", "--limit", "3"}, {"team", "resume", "a", "--no-worktrees"}, {"team", "pause", "a", "--split"}, {"team", "pause", "a", "--as", "bob"},
		{"team", "drive", "--json"}, {"team", "drive", "--limit", "3"}, {"team", "start", "a", "--worktree"}, {"team", "start", "a", "--no-worktrees=yes"},
	} {
		_, err := PlanLaunch(args, peerEnv(nil), "test")
		if _, ok := errors.AsType[usageError](err); !ok {
			t.Errorf("%v: err %v, want a usage error (exit 2)", args, err)
		} else if exitStatus(err) != 2 {
			t.Errorf("%v: exit %d", args, exitStatus(err))
		}
	}
	if plan, err := PlanLaunch([]string{"team", "start", "a", "--limit", "--help"}, peerEnv(nil), "test"); err == nil && !plan.Help {
		t.Errorf("--help after --limit: %+v", plan)
	}
}

// teamVerbFake answers the commands of the team verbs; sent lists them in order.
type teamVerbFake struct {
	issue   model.Issue
	teams   []model.Team
	kids    []model.TeamKid
	started model.TeamStarted
	paused  model.TeamPausedSet
	driven  model.TeamsDriven
	// onStart is the team the start leaves in teams.json.
	onStart model.Team
	// onDrive is the team the drive leaves in teams.json, when it changes it.
	onDrive *model.Team
	sent    []model.Cmd
	// daemonUID is what CurrentDaemon answers.
	daemonUID string
}

func newTeamVerbFake() *teamVerbFake {
	_, _, _, kids := teamFixture()
	return &teamVerbFake{
		issue: model.Issue{UID: "uid-aa11", QualifiedID: "demo#aa11", Title: "Parent", Status: "open", ProjectID: 3, ProjectName: "demo"},
		kids:  kids,
		started: model.TeamStarted{IssueRef: "demo#aa11", Placement: model.AgentBackground,
			Entry: model.AgentEntry{Block: "1", Address: "dana/omp-1"}},
		onStart: model.Team{ParentUID: "uid-aa11", ParentRef: "demo#aa11", ProjectID: 3, Project: "demo", CoordinatorBlock: "1", CoordinatorAddress: "dana/omp-1",
			Limit: 2, State: model.TeamRunning, Worktree: true},
		paused: model.TeamPausedSet{ParentRef: "demo#aa11"},
	}
}

func (f *teamVerbFake) send(cmd model.Cmd) model.Msg {
	f.sent = append(f.sent, cmd)
	switch cmd := cmd.(type) {
	case model.SwitchDaemon:
		return model.DaemonSwitched{}
	case model.LoadAgentTarget:
		return model.AgentTarget{Issue: f.issue, HostID: "00aa00aa", DaemonUID: f.daemonUID}
	case model.LoadAuthCapabilities:
		return model.AuthCapabilitiesLoaded{}
	case model.LoadTeamKids:
		if cmd.ProjectID != 3 || cmd.ParentUID != "uid-aa11" {
			panic("read the children of the wrong Issue")
		}
		return model.TeamKidsLoaded{Kids: f.kids}
	case model.StartTeam:
		if f.started.Err == nil {
			f.teams = append(f.teams, f.onStart)
		}
		return f.started
	case model.SetTeamPaused:
		return f.paused
	case model.DriveTeams:
		if f.onDrive != nil {
			f.teams = []model.Team{*f.onDrive}
		}
		return f.driven
	}
	panic("unexpected command")
}

func (f *teamVerbFake) files() ([]model.Team, []model.AgentEntry, []model.AgentState, error) {
	_, entries, states, _ := teamFixture()
	return f.teams, entries, states, nil
}

func (f *teamVerbFake) run(t *testing.T, env map[string]string, args ...string) (string, error) {
	t.Helper()
	plan, err := PlanLaunch(append([]string{"team"}, args...), peerEnv(env), "test")
	if err != nil {
		t.Fatalf("team %v: %v", args, err)
	}
	var out bytes.Buffer
	err = runTeamCommand(plan, "/w", func() string { return f.daemonUID }, f.files, teamNow, f.send, &out)
	return out.String(), err
}

func (f *teamVerbFake) kinds() []string {
	var kinds []string
	for _, c := range f.sent {
		kinds = append(kinds, reflect.TypeOf(c).Name())
	}
	return kinds
}

func (f *teamVerbFake) sentStart(t *testing.T) model.StartTeam {
	t.Helper()
	for _, c := range f.sent {
		if s, ok := c.(model.StartTeam); ok {
			return s
		}
	}
	t.Fatalf("no StartTeam in %v", f.kinds())
	return model.StartTeam{}
}

var dana = map[string]string{"KATA_AUTHOR": "dana", "TERN_PANE": "42"}

func TestTeamStartSendsTheCardsStartTeamThenOneHeadlessDrive(t *testing.T) {
	f := newTeamVerbFake()
	f.driven = model.TeamsDriven{Started: []model.AgentEntry{{IssueRef: "demo#c1c1", Block: "11"}}}
	out, err := f.run(t, dana, "start", "demo#aa11")
	if err != nil {
		t.Fatal(err)
	}
	want := model.StartTeam{Placement: model.AgentBackground, IssueUID: "uid-aa11", IssueRef: "demo#aa11", IssueTitle: "Parent", ProjectID: 3, ProjectName: "demo",
		Workspace: "", PaneBlock: "", Actor: "dana", Limit: 2, Worktree: true}
	if got := f.sentStart(t); got != want {
		t.Errorf("sent %+v, want %+v", got, want)
	}
	last := f.sent[len(f.sent)-1]
	if !reflect.DeepEqual(last, model.DriveTeams{Workspace: "/w", Headless: true}) {
		t.Errorf("last command %+v, want the headless drive from the working folder", last)
	}
	if want := "Started a team on demo#aa11: its coordinator is in the background.\nStarted an agent on demo#c1c1 for its team.\n"; out != want {
		t.Errorf("printed %q, want %q", out, want)
	}
}

func TestTeamStartTakesItsLimitWorktreeModeAndPlacement(t *testing.T) {
	for name, tc := range map[string]struct {
		args  []string
		check func(model.StartTeam) bool
	}{
		"limit":        {[]string{"--limit", "5"}, func(s model.StartTeam) bool { return s.Limit == 5 && s.Worktree }},
		"no worktrees": {[]string{"--no-worktrees"}, func(s model.StartTeam) bool { return !s.Worktree && s.Limit == 2 }},
		"split":        {[]string{"--split"}, func(s model.StartTeam) bool { return s.Placement == model.AgentSplit && s.PaneBlock == "42" }},
		"tab":          {[]string{"--tab"}, func(s model.StartTeam) bool { return s.Placement == model.AgentTab && s.PaneBlock == "" }},
		"background":   {[]string{"--background"}, func(s model.StartTeam) bool { return s.Placement == model.AgentBackground && s.PaneBlock == "" }},
	} {
		f := newTeamVerbFake()
		if _, err := f.run(t, dana, append([]string{"start", "demo#aa11"}, tc.args...)...); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := f.sentStart(t); !tc.check(got) || got.Workspace != "" {
			t.Errorf("%s: sent %+v", name, got)
		}
	}
}

func TestTeamStartSplitWithoutTernPaneSendsNothing(t *testing.T) {
	f := newTeamVerbFake()
	_, err := f.run(t, map[string]string{"KATA_AUTHOR": "dana"}, "start", "demo#aa11", "--split")
	if err == nil || !strings.Contains(err.Error(), "TERN_PANE") || len(f.sent) != 0 {
		t.Errorf("err %v, sent %v", err, f.kinds())
	}
}

func TestTeamStartRefusalsSendNothingAfterTheLoads(t *testing.T) {
	existing := model.Team{ParentUID: "uid-aa11", ParentRef: "demo#aa11", State: model.TeamRunning}
	for name, tc := range map[string]struct {
		setup func(*teamVerbFake)
		want  string
	}{
		"closed parent": {func(f *teamVerbFake) { f.issue.Status = "closed" }, model.ClosedIssueRefusal},
		"team exists":   {func(f *teamVerbFake) { f.teams = []model.Team{existing} }, model.TeamExistsReason},
		"no open child": {func(f *teamVerbFake) {
			f.kids = []model.TeamKid{{UID: "k1", ProjectID: 3, Closed: true}, {UID: "k2", ProjectID: 4}}
		}, model.TeamNoChildReason},
	} {
		f := newTeamVerbFake()
		tc.setup(f)
		out, err := f.run(t, dana, "start", "demo#aa11")
		if err == nil || !refusedWith(err, tc.want) || out != "" {
			t.Errorf("%s: err %v, printed %q", name, err, out)
		}
		for _, c := range f.sent {
			switch c.(type) {
			case model.StartTeam, model.DriveTeams, model.SetTeamPaused:
				t.Errorf("%s: sent %v", name, f.kinds())
			}
		}
	}
}

func TestTeamStartFailureIsOneErrorAndDrivesNothing(t *testing.T) {
	f := newTeamVerbFake()
	f.started = model.TeamStarted{IssueRef: "demo#aa11", Err: errors.New("no omp")}
	out, err := f.run(t, dana, "start", "demo#aa11")
	if err == nil || !strings.Contains(err.Error(), "no omp") || strings.Contains(err.Error(), "\n") || out != "" {
		t.Errorf("err %v, printed %q", err, out)
	}
	if slicesHas(f.sent, func(c model.Cmd) bool { _, ok := c.(model.DriveTeams); return ok }) {
		t.Errorf("drove after a failed start: %v", f.kinds())
	}
}

func slicesHas(cmds []model.Cmd, is func(model.Cmd) bool) bool {
	for _, c := range cmds {
		if is(c) {
			return true
		}
	}
	return false
}

func TestTeamStartKeepsWhatItStartedWhenTheDriveFails(t *testing.T) {
	f := newTeamVerbFake()
	f.driven = model.TeamsDriven{Failures: []string{"Cannot start an agent on demo#c1c1: no checkout."}}
	out, err := f.run(t, dana, "start", "demo#aa11")
	if !strings.HasPrefix(out, "Started a team on demo#aa11") || err == nil || !strings.Contains(err.Error(), "no checkout") {
		t.Errorf("printed %q, err %v: the team is recorded, so its line stays and the drive's failure is the exit", out, err)
	}
}

func TestTeamDaemonSwitchesConnectionZeroFirstForEveryVerb(t *testing.T) {
	for _, args := range [][]string{{"start", "demo#aa11"}, {"pause", "demo#aa11"}, {"resume", "demo#aa11"}, {"demo#aa11"}} {
		f := newTeamVerbFake()
		f.teams = []model.Team{f.onStart}
		_, _ = f.run(t, dana, append(args, "--daemon", "home")...)
		if len(f.sent) == 0 || f.sent[0] != (model.SwitchDaemon{Workspace: "/w", Name: "home"}) {
			t.Errorf("%v: sent %v, want the switch first", args, f.kinds())
		}
	}
	f := newTeamVerbFake()
	if _, err := f.run(t, dana, "start", "demo#aa11"); err != nil || slicesHas(f.sent, func(c model.Cmd) bool { _, ok := c.(model.SwitchDaemon); return ok }) {
		t.Errorf("a switch without --daemon: %v, %v", f.kinds(), err)
	}
}

func TestTeamPauseAndResumeSendSetTeamPaused(t *testing.T) {
	for verb, paused := range map[string]bool{"pause": true, "resume": false} {
		f := newTeamVerbFake()
		f.teams = []model.Team{f.onStart}
		f.paused = model.TeamPausedSet{ParentRef: "demo#aa11", Paused: paused, Note: "Its sidecar was not cleaned."}
		out, err := f.run(t, dana, verb, "aa11")
		if err != nil {
			t.Fatalf("%s: %v", verb, err)
		}
		var got *model.SetTeamPaused
		var drove bool
		for _, c := range f.sent {
			switch c := c.(type) {
			case model.SetTeamPaused:
				got = &c
			case model.DriveTeams:
				drove = true
			}
		}
		if got == nil || *got != (model.SetTeamPaused{ParentUID: "uid-aa11", ParentRef: "demo#aa11", Paused: paused}) {
			t.Errorf("%s: sent %+v", verb, got)
		}
		if drove == paused {
			t.Errorf("%s: drove %v: only a resume drives", verb, drove)
		}
		word := map[bool]string{true: "Paused", false: "Resumed"}[paused]
		if !strings.HasPrefix(out, word+" the team on demo#aa11. Its sidecar was not cleaned.\n") {
			t.Errorf("%s: printed %q", verb, out)
		}
	}
}

func TestTeamPauseRefusalsSendNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		team *model.Team
		want string
	}{
		"no team":  {nil, model.TeamNoneReason},
		"stopping": {&model.Team{ParentUID: "uid-aa11", ParentRef: "demo#aa11", State: model.TeamStopping}, model.TeamStoppingReason},
		"ending":   {&model.Team{ParentUID: "uid-aa11", ParentRef: "demo#aa11", State: model.TeamEnding}, model.TeamEndingReason},
		"another daemon": {&model.Team{ParentUID: "uid-aa11", ParentRef: "demo#aa11", State: model.TeamRunning, DaemonUID: "uid-away", DaemonName: "away"},
			model.OtherDaemonRefusal("away")},
	} {
		for _, verb := range []string{"pause", "resume"} {
			f := newTeamVerbFake()
			f.daemonUID = "uid-home"
			if tc.team != nil {
				f.teams = []model.Team{*tc.team}
			}
			out, err := f.run(t, dana, verb, "demo#aa11")
			if err == nil || !refusedWith(err, tc.want) || out != "" {
				t.Errorf("%s %s: err %v, printed %q", name, verb, err, out)
			}
			if slicesHas(f.sent, func(c model.Cmd) bool { _, ok := c.(model.SetTeamPaused); return ok }) {
				t.Errorf("%s %s: wrote: %v", name, verb, f.kinds())
			}
		}
	}
}

func TestTeamPausedWriteFailureIsOneErrorLine(t *testing.T) {
	f := newTeamVerbFake()
	f.teams = []model.Team{f.onStart}
	f.paused = model.TeamPausedSet{ParentRef: "demo#aa11", Paused: true, Err: errors.New("teams.json: damaged")}
	out, err := f.run(t, dana, "pause", "demo#aa11")
	if err == nil || !strings.Contains(err.Error(), "damaged") || out != "" {
		t.Errorf("err %v, printed %q", err, out)
	}
}

// teamJSONKeys decodes one JSON object per verb and the read to the same shape.
func decodeTeamJSON(t *testing.T, out string) map[string]any {
	t.Helper()
	if strings.Count(out, "\n") != 1 {
		t.Fatalf("want one line of JSON, got %q", out)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(out), &obj); err != nil {
		t.Fatalf("%q: %v", out, err)
	}
	return obj
}

func TestTeamReadAndVerbsShareOneUntaggedJSONShape(t *testing.T) {
	team, _, _, _ := teamFixture()
	read := newTeamVerbFake()
	read.teams = []model.Team{team}
	readOut, err := read.run(t, dana, "aa11", "--json")
	if err != nil {
		t.Fatal(err)
	}
	obj := decodeTeamJSON(t, readOut)
	keys := map[string]bool{}
	for k := range obj {
		keys[k] = true
	}
	if !reflect.DeepEqual(keys, map[string]bool{"ParentRef": true, "State": true, "Limit": true, "Coordinator": true, "Worktree": true, "Children": true}) {
		t.Errorf("keys %v", keys)
	}
	if obj["ParentRef"] != "demo#aa11" || obj["State"] != "running" || obj["Limit"] != float64(2) || obj["Coordinator"] != "dana/omp-1" || obj["Worktree"] != false {
		t.Errorf("fields %v", obj)
	}
	children := obj["Children"].([]any)
	first := children[0].(map[string]any)
	if len(children) != 8 || first["Ref"] != "demo#c1c1" || first["State"] != "agent working" || first["Address"] != "dana/omp-11" || first["Branch"] != "omp/c1c1-fix-login" || len(first) != 4 {
		t.Errorf("children %v", children)
	}

	// The verbs print what the read prints once they have written.
	start := newTeamVerbFake()
	start.onStart = team
	startOut, err := start.run(t, dana, "start", "demo#aa11", "--json")
	if err != nil || startOut != readOut {
		t.Errorf("start --json: %q, %v; want the read's %q", startOut, err, readOut)
	}
	pause := newTeamVerbFake()
	pause.teams = []model.Team{team}
	pause.paused = model.TeamPausedSet{ParentRef: "demo#aa11", Paused: true}
	pausedOut, err := pause.run(t, dana, "pause", "demo#aa11", "--json")
	if err != nil || pausedOut != readOut {
		t.Errorf("pause --json: %q, %v", pausedOut, err)
	}
	resume := newTeamVerbFake()
	resume.teams = []model.Team{team}
	resumedOut, err := resume.run(t, dana, "resume", "demo#aa11", "--json")
	if err != nil || resumedOut != readOut {
		t.Errorf("resume --json: %q, %v", resumedOut, err)
	}
}

func TestTeamStartJSONSaysWhatWentWrongBesideTheStart(t *testing.T) {
	f := newTeamVerbFake()
	f.started.Note, f.driven.Note = "cannot name its tab: no block", "The agent on demo#c1c1 started, but cannot keep it awake."
	out, err := f.run(t, dana, "start", "demo#aa11", "--json")
	if want := "Cannot name its tab: no block. " + f.driven.Note; err != nil || decodeTeamJSON(t, out)["Note"] != want {
		t.Errorf("start --json: %q, %v; want the Note %q", out, err, want)
	}
}

func TestTeamStartJSONShowsTheTeamAfterTheDrive(t *testing.T) {
	f := newTeamVerbFake()
	after := f.onStart
	after.Children = []model.TeamChild{{UID: "uid-c1", Ref: "demo#c1c1", Block: "11", StartedAt: teamNow}}
	f.onDrive = &after
	f.driven = model.TeamsDriven{Started: []model.AgentEntry{{IssueRef: "demo#c1c1", Block: "11"}}}
	out, err := f.run(t, dana, "start", "demo#aa11", "--json")
	if err != nil {
		t.Fatal(err)
	}
	children := decodeTeamJSON(t, out)["Children"].([]any)
	if len(children) == 0 || children[0].(map[string]any)["Ref"] != "demo#c1c1" {
		t.Errorf("children %v: the drive's child is missing", children)
	}
}

func TestTeamJSONOfATeamWithNoChildrenIsAnEmptyList(t *testing.T) {
	f := newTeamVerbFake()
	f.teams = []model.Team{f.onStart}
	f.kids = nil
	out, err := f.run(t, dana, "demo#aa11", "--json")
	if err != nil || !strings.Contains(out, `"Children":[]`) {
		t.Errorf("%q, %v", out, err)
	}
}

// refusedWith reports whether err carries reason, as a refusal words it (the first letter of the clause lowercased) or whole.
func refusedWith(err error, reason string) bool {
	return err != nil && (strings.Contains(err.Error(), model.Clause(reason)) || strings.Contains(err.Error(), reason))
}
