package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func startPlan(t *testing.T, env map[string]string, args ...string) LaunchPlan {
	t.Helper()
	plan, err := PlanLaunch(append([]string{"start"}, args...), peerEnv(env), "test")
	if err != nil {
		t.Fatalf("start %v: %v", args, err)
	}
	return plan
}

func TestStartPlansItsPlacementWorktreeAndStarterBlock(t *testing.T) {
	pane := map[string]string{"TERN_PANE": " 42 ", "KATA_AUTHOR": "dana"}
	for name, tc := range map[string]struct {
		args      []string
		placement model.AgentPlacement
		worktree  bool
		block     string
	}{
		"no flag is the background": {[]string{"demo#aa11"}, model.AgentBackground, false, ""},
		"background":                {[]string{"demo#aa11", "--background"}, model.AgentBackground, false, ""},
		"split names the caller":    {[]string{"--split", "demo#aa11"}, model.AgentSplit, false, "42"},
		"tab has no starter":        {[]string{"demo#aa11", "--tab", "--worktree"}, model.AgentTab, true, ""},
	} {
		plan := startPlan(t, pane, tc.args...)
		if plan.StartPlacement != tc.placement || plan.Worktree != tc.worktree || plan.PaneBlock != tc.block || plan.TargetRef != "demo#aa11" || plan.Actor != "dana" {
			t.Errorf("%s: plan %+v", name, plan)
		}
	}
	if plan := startPlan(t, pane, "aa11", "--daemon", "home", "--json", "--as", "bob"); plan.Daemon != "home" || !plan.JSON || plan.Actor != "bob" {
		t.Errorf("daemon, json and as: %+v", plan)
	}
}

func TestStartRefusesABadCommandLineAsUsage(t *testing.T) {
	for _, args := range [][]string{
		{"start"}, {"start", ""}, {"start", "a", "b"}, {"start", "a", "--split", "--tab"}, {"start", "a", "--tab", "--tab"},
		{"start", "a", "--daemon"}, {"start", "a", "--json=yes"}, {"start", "a", "--nope"}, {"start", "--issue", "a"},
	} {
		_, err := PlanLaunch(args, peerEnv(nil), "test")
		if _, ok := errors.AsType[usageError](err); !ok {
			t.Errorf("%v: err %v, want a usage error (exit 2)", args, err)
		} else if exitStatus(err) != 2 {
			t.Errorf("%v: exit %d", args, exitStatus(err))
		}
	}
	if plan, err := PlanLaunch([]string{"start", "--help"}, peerEnv(nil), "test"); err != nil || !plan.Help {
		t.Errorf("--help: %+v, %v", plan, err)
	}
}

func TestStartRunsAsTheAgentOwnerOfAnAgentCaller(t *testing.T) {
	env := map[string]string{"KATA_INBOX_USER": "dana/omp-7", "KATA_REF": "demo#up11", "KATA_AUTHOR": "someone"}
	if plan := startPlan(t, env, "aa11"); plan.Actor != "dana" {
		t.Errorf("agent caller: actor %q, want its owner", plan.Actor)
	}
	if plan := startPlan(t, env, "aa11", "--as", "bob"); plan.Actor != "bob" {
		t.Errorf("--as: actor %q", plan.Actor)
	}
	if plan := startPlan(t, map[string]string{"KATA_INBOX_USER": "dana", "KATA_AUTHOR": "pat"}, "aa11"); plan.Actor != "pat" {
		t.Errorf("a person's inbox: actor %q", plan.Actor)
	}
}

// startFake answers the commands of a start; sent lists them in order.
type startFake struct {
	issue     model.Issue
	loadErr   error
	switchErr error
	verified  bool
	started   model.AgentStarted
	sent      []model.Cmd
}

func (f *startFake) send(cmd model.Cmd) model.Msg {
	f.sent = append(f.sent, cmd)
	switch cmd.(type) {
	case model.SwitchDaemon:
		return model.DaemonSwitched{Err: f.switchErr}
	case model.LoadAgentTarget:
		return model.AgentTarget{Issue: f.issue, HostID: "00aa00aa", Err: f.loadErr}
	case model.LoadAuthCapabilities:
		return model.AuthCapabilitiesLoaded{VerifiedSenders: f.verified, Actor: "account-dana"}
	case model.StartAgent:
		return f.started
	}
	panic("unexpected command")
}

func (f *startFake) sentStart(t *testing.T) model.StartAgent {
	t.Helper()
	for _, c := range f.sent {
		if s, ok := c.(model.StartAgent); ok {
			return s
		}
	}
	t.Fatalf("no StartAgent in %+v", f.sent)
	return model.StartAgent{}
}

func newStartFake() *startFake {
	return &startFake{
		issue: model.Issue{UID: "uid-aa11", QualifiedID: "demo#aa11", Title: "Fix login", Status: "open", ProjectID: 3, ProjectName: "demo",
			Metadata: map[string]any{model.WorkBranchKey: "omp/aa11-fix-login"}},
		started: model.AgentStarted{IssueRef: "demo#aa11", Placement: model.AgentBackground, Entry: model.AgentEntry{Block: "77", Address: "dana/omp-77"}},
	}
}

func runStartFake(t *testing.T, f *startFake, env map[string]string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	plan := startPlan(t, env, args...)
	if reason := startRefusal(plan); reason != "" {
		return "", errors.New(reason)
	}
	err := runStartCommand(plan, "/w", f.send, &out)
	return out.String(), err
}

func TestStartSendsTheCardsStartAgentInTheBackgroundByDefault(t *testing.T) {
	f := newStartFake()
	out, err := runStartFake(t, f, map[string]string{"KATA_AUTHOR": "dana", "TERN_PANE": "42"}, "demo#aa11")
	if err != nil {
		t.Fatal(err)
	}
	want := model.StartAgent{Placement: model.AgentBackground, IssueUID: "uid-aa11", IssueRef: "demo#aa11", IssueTitle: "Fix login", ProjectID: 3, ProjectName: "demo",
		Actor: "dana", WorkBranch: "omp/aa11-fix-login"}
	if got := f.sentStart(t); got.Workspace != "" || got.PaneBlock != "" || got.Worktree || got.Placement != want.Placement || got.Actor != want.Actor ||
		got.IssueUID != want.IssueUID || got.IssueRef != want.IssueRef || got.IssueTitle != want.IssueTitle || got.ProjectID != 3 || got.ProjectName != "demo" || got.WorkBranch != want.WorkBranch {
		t.Errorf("sent %+v, want %+v with no Workspace and no starter", got, want)
	}
	if out != "Started an agent on demo#aa11 in the background.\n" {
		t.Errorf("output %q", out)
	}
}

func TestStartPlacesAndShapesTheStart(t *testing.T) {
	for name, tc := range map[string]struct {
		args  []string
		check func(model.StartAgent) bool
		said  string
	}{
		"split beside the caller": {[]string{"--split"}, func(s model.StartAgent) bool { return s.Placement == model.AgentSplit && s.PaneBlock == "42" }, "in a split"},
		"tab":                     {[]string{"--tab"}, func(s model.StartAgent) bool { return s.Placement == model.AgentTab && s.PaneBlock == "" }, "in a new tab"},
		"worktree":                {[]string{"--worktree"}, func(s model.StartAgent) bool { return s.Worktree && s.Placement == model.AgentBackground }, "in the background"},
	} {
		f := newStartFake()
		f.started.Placement = map[string]model.AgentPlacement{"--split": model.AgentSplit, "--tab": model.AgentTab, "--worktree": model.AgentBackground}[tc.args[0]]
		out, err := runStartFake(t, f, map[string]string{"KATA_AUTHOR": "dana", "TERN_PANE": "42"}, append([]string{"demo#aa11"}, tc.args...)...)
		if err != nil || !tc.check(f.sentStart(t)) || !strings.Contains(out, tc.said) {
			t.Errorf("%s: sent %+v, out %q, err %v", name, f.sent, out, err)
		}
	}
}

func TestStartSplitWithoutTernPaneSendsNothing(t *testing.T) {
	f := newStartFake()
	_, err := runStartFake(t, f, map[string]string{"KATA_AUTHOR": "dana"}, "demo#aa11", "--split")
	if err == nil || !strings.Contains(err.Error(), "TERN_PANE") || len(f.sent) != 0 {
		t.Errorf("err %v, sent %+v", err, f.sent)
	}
	if exitStatus(subcommandError{err}) != 1 {
		t.Errorf("a refusal exits 1")
	}
}

func TestStartRefusesAClosedIssueWithTheCardsWordsAndWritesNothing(t *testing.T) {
	f := newStartFake()
	f.issue.Status = "closed"
	out, err := runStartFake(t, f, map[string]string{"KATA_AUTHOR": "dana"}, "demo#aa11")
	if err == nil || err.Error() != "Cannot start an agent on demo#aa11: the Issue is closed." || out != "" {
		t.Errorf("err %v, out %q", err, out)
	}
	for _, c := range f.sent {
		if _, started := c.(model.StartAgent); started {
			t.Errorf("sent a start after a refusal: %+v", f.sent)
		}
	}
	if _, ok := errors.AsType[subcommandError](err); !ok {
		t.Errorf("a refusal is a subcommandError (exit 1): %T", err)
	}
}

func TestStartReportsALoadOrStartFailureOnOneLine(t *testing.T) {
	f := newStartFake()
	f.loadErr = errors.New("kata Project \"nope\" not found")
	if _, err := runStartFake(t, f, nil, "nope#aa11"); err == nil || !strings.Contains(err.Error(), "not found") || len(f.sent) != 1 {
		t.Errorf("load: err %v, sent %+v", err, f.sent)
	}
	f = newStartFake()
	f.started.Err = errors.New("no checkout is known for Project \"demo\"; add [projects.demo] checkout to agent.toml")
	_, err := runStartFake(t, f, map[string]string{"KATA_AUTHOR": "dana"}, "demo#aa11")
	if err == nil || !strings.HasPrefix(err.Error(), "Cannot start an agent on demo#aa11: no checkout is known") || strings.Contains(err.Error(), "\n") {
		t.Errorf("start failure: %v", err)
	}
}

func TestStartWritesAsTheAccountOfADaemonThatVerifiesActors(t *testing.T) {
	f := newStartFake()
	f.verified = true
	if _, err := runStartFake(t, f, map[string]string{"KATA_AUTHOR": "dana"}, "demo#aa11"); err != nil {
		t.Fatal(err)
	}
	if got := f.sentStart(t).Actor; got != "account-dana" {
		t.Errorf("actor %q, want the daemon's account", got)
	}
}

func TestStartNamesTheRemoteBranchesOfOtherHostsAgents(t *testing.T) {
	f := newStartFake()
	f.issue.Metadata = map[string]any{
		model.WorkBranchKey:                   "omp/aa11-fix-login",
		model.AgentRecordKey("feed0001", "9"): map[string]any{"address": "dana/omp-9", "host": "desk", "host_id": "feed0001", "block": "9", "branch": "omp/aa11-elsewhere"},
	}
	if _, err := runStartFake(t, f, map[string]string{"KATA_AUTHOR": "dana"}, "demo#aa11"); err != nil {
		t.Fatal(err)
	}
	if got := f.sentStart(t).RemoteBranches; len(got) != 1 || got[0] != "omp/aa11-elsewhere" {
		t.Errorf("remote branches %v", got)
	}
}

func TestStartJSONIsOneObjectWithGoFieldNames(t *testing.T) {
	f := newStartFake()
	f.started.Entry = model.AgentEntry{Block: "77", Address: "dana/omp-77", Worktree: "/w/aa11", Branch: "omp/aa11-fix-login"}
	f.started.Note = "the tab was not named"
	out, err := runStartFake(t, f, map[string]string{"KATA_AUTHOR": "dana"}, "demo#aa11", "--tab", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil || strings.Count(out, "\n") != 1 {
		t.Fatalf("output %q: %v", out, err)
	}
	want := map[string]string{"Issue": "demo#aa11", "Block": "77", "Placement": "tab", "Worktree": "/w/aa11", "Branch": "omp/aa11-fix-login", "Address": "dana/omp-77", "Note": "the tab was not named"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q (output %s)", k, got[k], v, out)
		}
	}
	if len(got) != len(want) {
		t.Errorf("fields %v", got)
	}
}

func TestStartSaysTheNoteAndTheWorktreeAfterTheStart(t *testing.T) {
	f := newStartFake()
	f.started.Entry.Branch = "omp/aa11-fix-login"
	f.started.Note = "the tab was not named: tern said no"
	out, err := runStartFake(t, f, map[string]string{"KATA_AUTHOR": "dana"}, "demo#aa11", "--worktree")
	if err != nil || out != "Started an agent on demo#aa11 in the background, in worktree omp/aa11-fix-login. The tab was not named: tern said no.\n" {
		t.Errorf("out %q, err %v", out, err)
	}
}

func TestStartDaemonSwitchesBeforeTheLoadAndTheStart(t *testing.T) {
	f := newStartFake()
	if _, err := runStartFake(t, f, map[string]string{"KATA_AUTHOR": "dana"}, "demo#aa11", "--daemon", "home"); err != nil {
		t.Fatal(err)
	}
	if len(f.sent) < 3 {
		t.Fatalf("sent %+v", f.sent)
	}
	if sw, ok := f.sent[0].(model.SwitchDaemon); !ok || sw.Name != "home" || sw.Workspace != "/w" {
		t.Errorf("first command %+v, want the switch to home", f.sent[0])
	}
	if _, ok := f.sent[1].(model.LoadAgentTarget); !ok {
		t.Errorf("second command %T, want the load", f.sent[1])
	}
	if _, ok := f.sent[len(f.sent)-1].(model.StartAgent); !ok {
		t.Errorf("last command %T, want the start", f.sent[len(f.sent)-1])
	}
	if f := newStartFake(); true {
		if _, err := runStartFake(t, f, map[string]string{"KATA_AUTHOR": "dana"}, "demo#aa11"); err != nil {
			t.Fatal(err)
		}
		for _, c := range f.sent {
			if _, switched := c.(model.SwitchDaemon); switched {
				t.Errorf("a start without --daemon switched daemons")
			}
		}
	}
}

func TestStartDaemonThatCannotBeReachedSendsNothingElse(t *testing.T) {
	f := newStartFake()
	f.switchErr = errors.New("no daemon called nope")
	_, err := runStartFake(t, f, map[string]string{"KATA_AUTHOR": "dana"}, "demo#aa11", "--daemon", "nope")
	if err == nil || err.Error() != `daemon "nope": no daemon called nope` || len(f.sent) != 1 {
		t.Errorf("err %v, sent %+v", err, f.sent)
	}
}

func TestStartRefusalAfterTheSwitchAndLoadSendsNothingMore(t *testing.T) {
	f := newStartFake()
	f.issue.Status = "closed"
	if _, err := runStartFake(t, f, map[string]string{"KATA_AUTHOR": "dana"}, "demo#aa11", "--daemon", "home"); err == nil {
		t.Fatal("a closed Issue was started")
	}
	if len(f.sent) != 2 {
		t.Errorf("sent %+v, want only the switch and the load", f.sent)
	}
}
