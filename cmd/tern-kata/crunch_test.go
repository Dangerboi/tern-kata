package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/model"
)

func crunchPlanOf(t *testing.T, env map[string]string, args ...string) LaunchPlan {
	t.Helper()
	plan, err := PlanLaunch(append([]string{"crunch"}, args...), peerEnv(env), "test")
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return plan
}

func TestCrunchReadsFlagsAndWordsInAnyOrder(t *testing.T) {
	two, zero := 2, 0
	for _, tc := range []struct {
		args      []string
		word      string
		flags     model.CrunchFlags
		placement model.AgentPlacement
	}{
		{nil, "", model.CrunchFlags{}, model.AgentTab},
		{[]string{"--priority", "P2", "--verify", "--background"}, "", model.CrunchFlags{Priority: &two, Verify: true}, model.AgentBackground},
		{[]string{"--priority=p2"}, "", model.CrunchFlags{Priority: &two}, model.AgentTab},
		{[]string{"--priority", "2", "--tab"}, "", model.CrunchFlags{Priority: &two}, model.AgentTab},
		{[]string{"--priority", "P0"}, "", model.CrunchFlags{Priority: &zero}, model.AgentTab},
		{[]string{"--parallel", "2", "--all", "--limit=5", "--label", "-urgent"}, "", model.CrunchFlags{All: true, Limit: 5, Parallel: 2, Label: "-urgent"}, model.AgentTab},
		{[]string{"--label=--odd", "--split"}, "", model.CrunchFlags{Label: "--odd"}, model.AgentSplit},
		{[]string{"--json", "status"}, "status", model.CrunchFlags{}, model.AgentTab},
		{[]string{"stop"}, "stop", model.CrunchFlags{}, model.AgentTab},
		{[]string{"pause"}, "pause", model.CrunchFlags{}, model.AgentTab},
	} {
		plan := crunchPlanOf(t, map[string]string{"TERN_PANE": "42"}, tc.args...)
		if plan.Crunch.Word != tc.word || !reflect.DeepEqual(plan.Crunch.Flags, tc.flags) || plan.StartPlacement != tc.placement {
			t.Errorf("%v: word %q flags %+v placement %q", tc.args, plan.Crunch.Word, plan.Crunch.Flags, plan.StartPlacement)
		}
		if want := map[bool]string{true: "42"}[tc.placement == model.AgentSplit]; plan.PaneBlock != want {
			t.Errorf("%v: starter block %q, want %q", tc.args, plan.PaneBlock, want)
		}
	}
}

func TestCrunchRefusesABadCommandLineWithItsUsage(t *testing.T) {
	for _, args := range [][]string{
		{"--nope"}, {"go"}, {"-x"}, {"stop", "now"}, {"pause", "stop"},
		{"--all", "--all"}, {"--limit", "1", "--limit=2"}, {"--tab", "--tab"},
		{"--label"}, {"--label", "--all"}, {"--label="}, {"--limit="}, {"--limit", "0"}, {"--limit", "1.5"}, {"--limit", "-1"},
		{"--parallel", "none"}, {"--priority", "P5"}, {"--priority", "high"}, {"--priority", "-1"}, {"--all=yes"},
		{"--all", "--priority", "P1"}, {"--tab", "--background"}, {"--split"},
		{"stop", "--label", "x"}, {"pause", "--tab"}, {"status", "--all"}, {"--json"}, {"--as", "bob"},
	} {
		_, err := PlanLaunch(append([]string{"crunch"}, args...), peerEnv(nil), "test")
		switch {
		case err == nil:
			t.Errorf("%v was accepted", args)
		case exitStatus(err) != 2:
			t.Errorf("%v: exit %d for %v", args, exitStatus(err), err)
		case strings.Count(err.Error(), crunchUsage) != 1:
			t.Errorf("%v: %q does not show the usage once", args, err)
		}
	}
}

func TestCrunchFullAgentsFlag(t *testing.T) {
	if plan := crunchPlanOf(t, nil, "--full-agents"); !plan.Crunch.Flags.FullAgents {
		t.Errorf("flags %+v", plan.Crunch.Flags)
	}
}

// --merge takes --pr with it, so naming both is naming --merge.
func TestCrunchPullRequestFlags(t *testing.T) {
	for _, tc := range []struct {
		args      []string
		pr, merge bool
	}{{nil, false, false}, {[]string{"--pr"}, true, false}, {[]string{"--merge"}, true, true}, {[]string{"--pr", "--merge"}, true, true}} {
		plan, err := PlanLaunch(append([]string{"crunch"}, tc.args...), peerEnv(nil), "test")
		if err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		if got := plan.Crunch.Flags; got.PR != tc.pr || got.Merge != tc.merge {
			t.Errorf("%v: pr %v, merge %v", tc.args, got.PR, got.Merge)
		}
	}
}

// crunchFake answers what `crunch` sends; sent holds the commands that reach for a run, not the reads before them.
type crunchFake struct {
	runs      map[int64]model.CrunchRun
	plan      model.CrunchPlan
	planErr   error
	project   model.Project
	started   model.CrunchStarted
	set       model.CrunchStateSet
	previewed model.CrunchPreviewed
	sent      []model.Cmd
}

func (f *crunchFake) send(cmd model.Cmd) model.Msg {
	switch cmd.(type) {
	case model.LoadProject:
		return model.ProjectLoaded{Project: f.project}
	case model.LoadAuthCapabilities:
		return model.AuthCapabilitiesLoaded{}
	}
	f.sent = append(f.sent, cmd)
	switch cmd.(type) {
	case model.StartCrunch:
		return f.started
	case model.SetCrunchState:
		return f.set
	case model.PreviewCrunch:
		return f.previewed
	}
	panic("unexpected command")
}

func (f *crunchFake) status(projectID int64) (model.CrunchRun, bool, model.CrunchPlan, error) {
	run, found := f.runs[projectID]
	return run, found, f.plan, f.planErr
}

func boundFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".kata.toml"), []byte("version = 1\n[project]\nname = \"demo\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func newCrunchFake() *crunchFake {
	return &crunchFake{project: model.Project{ID: 3, Name: "demo"}, runs: map[int64]model.CrunchRun{},
		started: model.CrunchStarted{Run: model.CrunchRun{IssueUID: "u1", IssueRef: "demo#r1"}, Lead: model.AgentEntry{Block: "12"}}}
}

func (f *crunchFake) run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	plan := crunchPlanOf(t, map[string]string{"KATA_AUTHOR": "dana", "TERN_PANE": "42"}, args...)
	var out bytes.Buffer
	err := runCrunch(plan, boundFolder(t), f.status, f.send, &out)
	for _, cmd := range f.sent {
		switch c := cmd.(type) {
		case model.StartCrunch:
			c.Workspace = ""
			f.sent[0] = c
		case model.SetCrunchState:
			c.Workspace = ""
			f.sent[0] = c
		case model.PreviewCrunch:
			c.Workspace = ""
			f.sent[0] = c
		}
	}
	return out.String(), err
}

func crunchRun(state model.CrunchState) model.CrunchRun {
	return model.CrunchRun{IssueUID: "u1", IssueRef: "demo#r1", ProjectID: 3, State: state, LeadBlock: "7"}
}

func TestCrunchStartsARunInATabAndSaysWhatHappensToFinishedWork(t *testing.T) {
	f := newCrunchFake()
	out, err := f.run(t, "--limit", "2")
	if err != nil {
		t.Fatal(err)
	}
	want := model.StartCrunch{Actor: "dana", ProjectID: 3, ProjectName: "demo", Flags: model.CrunchFlags{Limit: 2}, Placement: model.AgentTab}
	if len(f.sent) != 1 || !reflect.DeepEqual(f.sent[0], want) {
		t.Fatalf("sent %+v, want %+v", f.sent, want)
	}
	for _, part := range []string{"demo#r1", "in a new tab (block 12)", "stays on its branch", "do not start until it is merged", "crunch status", "crunch stop"} {
		if !strings.Contains(out, part) {
			t.Errorf("printed %q without %q", out, part)
		}
	}
}

func TestCrunchSaysWhatARunWithPullRequestsDoesWithFinishedWork(t *testing.T) {
	for _, c := range []struct {
		flags    model.CrunchFlags
		mayMerge bool
		want     string
	}{
		{model.CrunchFlags{PR: true}, false, "which you merge"},
		{model.CrunchFlags{PR: true, Merge: true}, false, "which you merge"},
		{model.CrunchFlags{PR: true, Merge: true}, true, "merges it once its checks pass"},
	} {
		got := crunchFinishedWork(model.CrunchRun{Flags: c.flags, MayMerge: c.mayMerge})
		if !strings.Contains(got, c.want) || strings.Contains(got, "pushes nothing") {
			t.Errorf("%+v, may merge %v: %q", c.flags, c.mayMerge, got)
		}
	}
}

func TestCrunchResumesAPausedRunWithItsOwnFlags(t *testing.T) {
	f := newCrunchFake()
	f.runs[3] = crunchRun(model.CrunchPaused)
	f.started.Resumed, f.started.Lead = true, model.AgentEntry{}
	f.started.Run = f.runs[3]
	out, err := f.run(t, "--background")
	if err != nil {
		t.Fatal(err)
	}
	want := model.StartCrunch{Actor: "dana", ProjectID: 3, ProjectName: "demo", Placement: model.AgentBackground, Resume: true}
	if len(f.sent) != 1 || !reflect.DeepEqual(f.sent[0], want) || !strings.HasPrefix(out, "Resumed Crunch on demo#r1: its lead is in block 7.") {
		t.Fatalf("sent %+v, printed %q", f.sent, out)
	}
}

func TestCrunchBesideARunSendsNothing(t *testing.T) {
	for _, tc := range []struct {
		state model.CrunchState
		args  []string
		fails bool
		says  string
	}{
		{model.CrunchPaused, []string{"--all"}, true, "crunch stop"},
		{model.CrunchPaused, []string{"--label", "x"}, true, "crunch stop"},
		{model.CrunchRunning, nil, false, "already running in demo, on demo#r1; its lead is in block 7"},
		{model.CrunchRunning, []string{"--verify"}, true, "crunch stop"},
		{model.CrunchPaused, []string{"--pr"}, true, "crunch stop"},
		{model.CrunchPaused, []string{"--merge"}, true, "crunch stop"},
		{model.CrunchPaused, []string{"--full-agents"}, true, "crunch stop"},
		{model.CrunchStopping, nil, true, "is stopping"},
	} {
		f := newCrunchFake()
		f.runs[3] = crunchRun(tc.state)
		out, err := f.run(t, tc.args...)
		text := out
		if err != nil {
			text = err.Error()
		}
		if (err != nil) != tc.fails || tc.fails && exitStatus(err) != 1 || !strings.Contains(text, tc.says) || len(f.sent) != 0 {
			t.Errorf("%s %v: printed %q, error %v, sent %+v", tc.state, tc.args, out, err, f.sent)
		}
	}
}

func TestCrunchPauseAndStopNeedARunOfTheFoldersProject(t *testing.T) {
	for _, word := range []string{"pause", "stop"} {
		f := newCrunchFake()
		f.runs[9] = crunchRun(model.CrunchRunning) // another Project's
		_, err := f.run(t, word)
		if err == nil || exitStatus(err) != 1 || !strings.Contains(err.Error(), "no Crunch run in demo") || len(f.sent) != 0 {
			t.Errorf("%s: error %v, sent %+v", word, err, f.sent)
		}
	}
	other := crunchRun(model.CrunchRunning)
	other.IssueUID, other.IssueRef = "u9", "other#r9"
	for _, tc := range []struct {
		word  string
		stop  bool
		ended bool
		pause model.CrunchPause
		says  string
	}{
		{"pause", false, false, "", "Paused Crunch on demo#r1"},
		{"stop", true, false, "", "demo#r1 is stopping"},
		{"stop", true, false, model.CrunchPauseLeadGone, "its lead is gone"},
		{"stop", true, true, "", "it has ended.\nClosed: one\n"},
	} {
		f := newCrunchFake()
		mine := crunchRun(model.CrunchRunning)
		mine.Pause = tc.pause
		f.runs[3], f.runs[9] = mine, other
		f.planErr = errors.New("kata is down") // the record is enough to pause or stop
		f.set = model.CrunchStateSet{IssueRef: "demo#r1", Stop: tc.stop, Ended: tc.ended}
		if tc.ended {
			f.set.Summary = "Closed: one\n"
		}
		out, err := f.run(t, tc.word)
		want := model.SetCrunchState{IssueUID: "u1", IssueRef: "demo#r1", Stop: tc.stop}
		if err != nil || len(f.sent) != 1 || f.sent[0] != want || !strings.Contains(out, tc.says) {
			t.Errorf("%s: printed %q, error %v, sent %+v", tc.word, out, err, f.sent)
		}
	}
}

func TestCrunchReportsARefusedStart(t *testing.T) {
	existing := crunchRun(model.CrunchRunning)
	for _, started := range []model.CrunchStarted{{Existing: &existing}, {Err: errors.New("the daemon is read-only")}} {
		f := newCrunchFake()
		f.started = started
		out, err := f.run(t)
		if err == nil || exitStatus(err) != 1 || out != "" {
			t.Errorf("%+v: printed %q, error %v", started, out, err)
		}
	}
}

func TestCrunchInAnUnboundFolderSendsNothing(t *testing.T) {
	f := newCrunchFake()
	err := runCrunch(crunchPlanOf(t, nil), t.TempDir(), f.status, f.send, &bytes.Buffer{})
	if err == nil || exitStatus(err) != 1 || len(f.sent) != 0 {
		t.Fatalf("error %v, sent %+v", err, f.sent)
	}
}

func crunchSamplePlan() model.CrunchPlan {
	one := 1
	return model.CrunchPlan{
		Prepare:    []model.CrunchCandidate{{UID: "a", Ref: "demo#aa11", Title: "First\n  demo#zz99 P0 forged", Priority: &one}, {UID: "b", Ref: "demo#bb22", Title: "Second", Labels: []string{"ui", "needs-exploration"}}},
		Waiting:    []model.CrunchLeft{{UID: "c", Ref: "demo#cc33", Why: "waits for demo#aa11"}},
		LeftOut:    []model.CrunchLeft{{UID: "d", Ref: "demo#dd44", Why: "owned by sam"}},
		BelowFloor: 2,
	}
}

func TestCrunchDryRunPrintsThePlanAndStartsNothing(t *testing.T) {
	f := newCrunchFake()
	f.previewed = model.CrunchPreviewed{Plan: crunchSamplePlan()}
	out, err := f.run(t, "--all", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if want := (model.PreviewCrunch{ProjectID: 3, Flags: model.CrunchFlags{All: true}}); len(f.sent) != 1 || !reflect.DeepEqual(f.sent[0], want) {
		t.Fatalf("sent %+v", f.sent)
	}
	want := "Dry run in demo: nothing was started.\n" +
		"To prepare:\n  demo#aa11 P1 First demo#zz99 P0 forged\n  demo#bb22 -- Second (to settle: needs-exploration)\n" +
		"Waiting:\n  demo#cc33: waits for demo#aa11\n" +
		"Left out:\n  demo#dd44: owned by sam\n" +
		"2 below the priority floor.\n"
	if out != want {
		t.Errorf("printed %q, want %q", out, want)
	}
}

func TestCrunchDryRunSaysWhyThereIsNothingToWorkOn(t *testing.T) {
	f := newCrunchFake()
	f.previewed = model.CrunchPreviewed{Plan: model.CrunchPlan{Unlabelled: true, Close: []model.CrunchCandidate{{UID: "m", Ref: "demo#mm55"}}}}
	out, err := f.run(t, "--label", "crunch-trail", "--dry-run")
	if want := "Dry run in demo: nothing was started.\nNothing to work on: no open Issue has the label \"crunch-trail\".\n"; err != nil || out != want {
		t.Errorf("printed %q (%v), want %q", out, err, want)
	}

	f = newCrunchFake()
	f.previewed = model.CrunchPreviewed{Plan: model.CrunchPlan{LeftOut: []model.CrunchLeft{{Ref: "demo#dd44", Why: "owned by sam"}}, BelowFloor: 2}}
	out, err = f.run(t, "--dry-run")
	want := "Dry run in demo: nothing was started.\nNothing to work on: no Issue at P3 or above is ready (demo#dd44: owned by sam); left out for a lower priority or none: 2.\nLeft out:\n  demo#dd44: owned by sam\n"
	if err != nil || out != want {
		t.Errorf("printed %q (%v), want %q", out, err, want)
	}
}

func TestCrunchStatusPrintsTheRunAndItsPlan(t *testing.T) {
	run := crunchRun(model.CrunchPaused)
	run.Pause, run.PauseNote, run.Started = model.CrunchPauseQuota, "429 from the provider", 1
	run.Issues = []model.CrunchIssue{{UID: "x", Ref: "demo#xx00", Stage: model.CrunchSkipped, Reason: "tests"}}
	run.Questions = []model.CrunchQuestion{{ID: "q1", Text: "Which way?"}}
	f := newCrunchFake()
	f.runs[3], f.plan = run, model.CrunchPlan{Working: []string{"demo#ww00"}, Ask: []string{"q1"}, Holds: map[string][]string{"q1": {"demo#aa11"}}}
	out, err := f.run(t, "status")
	want := "Crunch on demo#r1 in demo: paused, 1 started.\n" +
		"Paused because the agent's usage limit is reached (429 from the provider). `tern-kata crunch` resumes it.\n" +
		"Ended in this run:\n  demo#xx00 skipped: tests\n" +
		"Working:\n  demo#ww00\n" +
		"To ask you:\n  q1 Which way? (holds up demo#aa11)\n"
	if err != nil || out != want || len(f.sent) != 0 {
		t.Fatalf("printed %q, want %q; error %v, sent %+v", out, want, err, f.sent)
	}

	f.plan = crunchSamplePlan()
	out, err = f.run(t, "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Run  map[string]any `json:"run"`
		Plan map[string]any `json:"plan"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%q: %v", out, err)
	}
	if got.Run["issue_ref"] != "demo#r1" || got.Plan["below_floor"] != float64(2) {
		t.Errorf("printed %s", out)
	}
	for _, key := range []string{"prepare", "start", "ask", "holds", "close", "working", "waiting", "left_out", "done"} {
		if got.Plan[key] == nil {
			t.Errorf("plan has no %q: %s", key, out)
		}
	}

	f.planErr = errors.New("kata is down")
	out, err = f.run(t, "status")
	if err == nil || exitStatus(err) != 1 || !strings.Contains(out, "demo#r1") || strings.Contains(out, "To prepare") {
		t.Errorf("without a plan: printed %q, error %v", out, err)
	}

	empty := newCrunchFake()
	if out, err := empty.run(t, "status"); err != nil || !strings.Contains(out, "No Crunch run in demo") {
		t.Errorf("no run: %q, %v", out, err)
	}
}

func TestCrunchStatusSaysWhatTheRunWaitsForFromItsLead(t *testing.T) {
	run := crunchRun(model.CrunchRunning)
	run.Issues = []model.CrunchIssue{{UID: "x", Ref: "demo#xx00", Stage: model.CrunchClosed, Owed: model.CrunchOwesAccept}}
	f := newCrunchFake()
	f.runs[3] = run
	out, err := f.run(t, "status")
	if err != nil || !strings.Contains(out, "demo#xx00: it reads each report and runs `tern-kata crunch-lead finish <ref>`") {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestTheTextsOfACrunchNamedByItsProjectNameItAgain(t *testing.T) {
	running, paused := newCrunchFake(), newCrunchFake()
	running.runs[3], paused.runs[3] = crunchRun(model.CrunchRunning), crunchRun(model.CrunchPaused)
	paused.set = model.CrunchStateSet{}
	for name, tc := range map[string]struct {
		fake *crunchFake
		args []string
		want []string
	}{
		"start":   {newCrunchFake(), nil, []string{"`tern-kata crunch status --project demo`", "`tern-kata crunch pause --project demo`", "`tern-kata crunch stop --project demo`"}},
		"running": {running, nil, []string{"`tern-kata crunch status --project demo`", "`tern-kata crunch stop --project demo`"}},
		"none":    {newCrunchFake(), []string{"status"}, []string{"`tern-kata crunch --dry-run --project demo`"}},
		"paused":  {paused, []string{"status"}, []string{"`tern-kata crunch --project demo` resumes it"}},
		"pause":   {paused, []string{"pause"}, []string{"`tern-kata crunch --project demo` resumes it"}},
	} {
		out, err := tc.fake.run(t, append(tc.args, "--project", "demo")...)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		for _, want := range tc.want {
			if !strings.Contains(out, want) {
				t.Errorf("%s: no %s in %q", name, want, out)
			}
		}
	}
	if got := data.CrunchCmd("my $app", "stop"); got != "`tern-kata crunch stop --project 'my $app'`" {
		t.Errorf("a name the shell would read: %s", got)
	}
}
