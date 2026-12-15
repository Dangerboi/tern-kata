package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func stopPlan(t *testing.T, env map[string]string, args ...string) LaunchPlan {
	t.Helper()
	plan, err := PlanLaunch(append([]string{"stop"}, args...), peerEnv(env), "test")
	if err != nil {
		t.Fatalf("stop %v: %v", args, err)
	}
	return plan
}

func worktreePlan(t *testing.T, args ...string) LaunchPlan {
	t.Helper()
	plan, err := PlanLaunch(append([]string{"worktree"}, args...), peerEnv(nil), "test")
	if err != nil {
		t.Fatalf("worktree %v: %v", args, err)
	}
	return plan
}

func TestStopAndWorktreePlanTheirOperandsAndFlags(t *testing.T) {
	plan := stopPlan(t, map[string]string{"KATA_AUTHOR": "dana"}, "demo#aa11", "--hand-off", "--json")
	if plan.Subcommand != "stop" || plan.TargetRef != "demo#aa11" || !plan.HandOff || !plan.JSON || plan.Actor != "dana" {
		t.Errorf("stop plan %+v", plan)
	}
	if plan := stopPlan(t, nil, " 77 ", "--as", "bob"); plan.TargetRef != "77" || plan.HandOff || plan.JSON || plan.Actor != "bob" {
		t.Errorf("stop by block %+v", plan)
	}
	if plan := stopPlan(t, map[string]string{"KATA_INBOX_USER": "dana/omp-7", "KATA_REF": "demo#up11"}, "aa11"); plan.Actor != "dana" {
		t.Errorf("an agent caller hands off as its owner: %q", plan.Actor)
	}
	if plan := worktreePlan(t, "remove", "demo#aa11", "--json"); plan.Subcommand != "worktree" || plan.TargetRef != "demo#aa11" || !plan.JSON {
		t.Errorf("worktree plan %+v", plan)
	}
}

func TestStopAndWorktreeRefuseABadCommandLineAsUsage(t *testing.T) {
	for _, args := range [][]string{
		{"stop"}, {"stop", ""}, {"stop", "  "}, {"stop", "a", "b"}, {"stop", "a", "--nope"}, {"stop", "a", "--hand-off=yes"}, {"stop", "a", "--as"},
		{"worktree"}, {"worktree", "remove"}, {"worktree", "remove", ""}, {"worktree", "remove", "a", "b"}, {"worktree", "a"}, {"worktree", "remove", "a", "--as", "bob"},
		{"worktree", "remove", "a", "--hand-off"},
	} {
		_, err := PlanLaunch(args, peerEnv(nil), "test")
		if _, ok := errors.AsType[usageError](err); !ok || exitStatus(err) != 2 {
			t.Errorf("%v: err %v, want a usage error (exit 2)", args, err)
		}
	}
	for _, args := range [][]string{{"stop", "--help"}, {"worktree", "--help"}} {
		if plan, err := PlanLaunch(args, peerEnv(nil), "test"); err != nil || !plan.Help {
			t.Errorf("%v: %+v, %v", args, plan, err)
		}
	}
}

// stopFake answers the commands of a stop; sent lists them in order.
type stopFake struct {
	issue       model.Issue
	loadErr     error
	notFound    bool
	unreachable bool
	remote      []model.IssueAgent
	remoteErr   error
	stopped     model.AgentStopped
	handedOff   model.AgentHandedOff
	verified    bool
	sent        []model.Cmd
	hostAgents  []model.IssueAgent
}

func newStopFake() *stopFake {
	return &stopFake{
		issue:   model.Issue{UID: "uid-aa11", QualifiedID: "demo#aa11", Title: "Fix login", Status: "open", ProjectID: 3, ProjectName: "demo", Labels: []string{"ready-for-agent"}},
		stopped: model.AgentStopped{Block: "77"},
		hostAgents: []model.IssueAgent{
			{AgentEntry: model.AgentEntry{IssueUID: "uid-aa11", IssueRef: "demo#aa11", ProjectID: 3, Block: "77", Teammate: "omp", Address: "dana/omp-77"}, State: model.AgentWorking},
		},
	}
}

func (f *stopFake) send(cmd model.Cmd) model.Msg {
	f.sent = append(f.sent, cmd)
	switch cmd := cmd.(type) {
	case model.LoadAgentTarget:
		return model.AgentTarget{Issue: f.issue, HostID: "00aa00aa", Err: f.loadErr, NotFound: f.notFound, Unreachable: f.unreachable}
	case model.LoadRemoteAgents:
		return model.RemoteAgentsLoaded{Agents: f.remote, Err: f.remoteErr}
	case model.LoadAuthCapabilities:
		return model.AuthCapabilitiesLoaded{VerifiedSenders: f.verified, Actor: "account-dana"}
	case model.StopAgent:
		msg := f.stopped
		msg.Block, msg.HoldHandOff = cmd.Block, cmd.HoldHandOff
		return msg
	case model.HandOffAgent:
		return f.handedOff
	}
	panic("unexpected command")
}

func (f *stopFake) sentOf(name string) (found []model.Cmd) {
	for _, c := range f.sent {
		if strings.TrimPrefix(fmt.Sprintf("%T", c), "model.") == name {
			found = append(found, c)
		}
	}
	return found
}

// reaches is a command's ReachedDaemon for a daemon that answers uid.
func reaches(uid string) func() string { return func() string { return uid } }

func runStopFake(t *testing.T, f *stopFake, env map[string]string, args ...string) (string, error) {
	t.Helper()
	return runStopFakeIn(t, "/w", f, env, args...)
}

func runStopFakeIn(t *testing.T, workspace string, f *stopFake, env map[string]string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	plan := stopPlan(t, env, args...)
	plan.ReachedDaemon = reaches("d1")
	err := runStop(plan, workspace, f.hostAgents, f.send, &out)
	return out.String(), err
}

func TestStopByBlockSendsOnlyTheStop(t *testing.T) {
	f := newStopFake()
	out, err := runStopFake(t, f, nil, "77")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != 1 {
		t.Fatalf("sent %+v, want the StopAgent alone", f.sent)
	}
	if got, ok := f.sent[0].(model.StopAgent); !ok || got.Block != "77" || got.Connection != 0 || got.HoldHandOff {
		t.Errorf("sent %+v", f.sent[0])
	}
	if out != "Stopped omp (block 77).\n" {
		t.Errorf("output %q", out)
	}
}

func TestStopByRefFindsTheOneAgentOfThisHost(t *testing.T) {
	for _, ref := range []string{"demo#aa11", "aa11", "uid-aa11", "demo/aa11"} {
		f := newStopFake()
		if _, err := runStopFake(t, f, nil, ref); err != nil {
			t.Fatalf("%s: %v", ref, err)
		}
		if stops := f.sentOf("StopAgent"); len(stops) != 1 || stops[0].(model.StopAgent).Block != "77" {
			t.Errorf("%s: sent %+v", ref, f.sent)
		}
	}
}

func TestStopReadsAllDigitsAsABlockOnlyWhenOneIsListed(t *testing.T) {
	f := newStopFake()
	f.hostAgents = append(f.hostAgents, model.IssueAgent{AgentEntry: model.AgentEntry{IssueUID: "uid-1234", IssueRef: "demo#1234", ProjectID: 3, Block: "88"}, State: model.AgentIdle})
	f.issue.UID = "uid-1234"
	if _, err := runStopFake(t, f, nil, "1234"); err != nil {
		t.Fatal(err)
	}
	if got := f.sentOf("StopAgent")[0].(model.StopAgent).Block; got != "88" {
		t.Errorf("stopped block %q, want the agent of the Issue 1234", got)
	}
	f = newStopFake()
	if _, err := runStopFake(t, f, nil, "77"); err != nil || f.sent[0].(model.StopAgent).Block != "77" {
		t.Errorf("a listed block is a block: %v %+v", err, f.sent)
	}
}

func TestStopRefusesSeveralAgentsAndListsTheirBlocks(t *testing.T) {
	f := newStopFake()
	f.hostAgents = append(f.hostAgents, model.IssueAgent{AgentEntry: model.AgentEntry{IssueUID: "uid-aa11", IssueRef: "demo#aa11", Block: "91", Address: "dana/omp-91"}, State: model.AgentIdle})
	out, err := runStopFake(t, f, nil, "demo#aa11")
	if err == nil || out != "" || len(f.sent) != 0 {
		t.Fatalf("err %v, out %q, sent %+v", err, out, f.sent)
	}
	for _, want := range []string{"Cannot stop an agent on demo#aa11", "77", "91", "tern-kata stop <block>"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q misses %q", err, want)
		}
	}
	if _, ok := errors.AsType[subcommandError](err); !ok {
		t.Errorf("exit 1 needs a subcommandError: %T", err)
	}
}

func TestStopOfARunningAgentIgnoresAnExitedOneOnTheSameIssue(t *testing.T) {
	f := newStopFake()
	f.hostAgents = append(f.hostAgents, model.IssueAgent{AgentEntry: model.AgentEntry{IssueUID: "uid-aa11", IssueRef: "demo#aa11", Block: "91"}, State: model.AgentExited})
	if _, err := runStopFake(t, f, nil, "demo#aa11"); err != nil || f.sent[0].(model.StopAgent).Block != "77" {
		t.Errorf("err %v, sent %+v", err, f.sent)
	}
}

func TestStopRefusesAnExitedAgentWithTheCardsWords(t *testing.T) {
	for _, ref := range []string{"77", "demo#aa11"} {
		f := newStopFake()
		f.hostAgents[0].State = model.AgentExited
		_, err := runStopFake(t, f, nil, ref)
		if err == nil || err.Error() != "Cannot stop an agent on demo#aa11: that agent has exited." || len(f.sent) != 0 {
			t.Errorf("%s: err %v, sent %+v", ref, err, f.sent)
		}
	}
}

func TestStopRefusesAnAgentOfAnotherHostWithTheCardsReason(t *testing.T) {
	f := newStopFake()
	f.hostAgents = nil
	f.remote = []model.IssueAgent{{AgentEntry: model.AgentEntry{IssueRef: "demo#aa11", Block: "9"}, Host: "desk", HostID: "feed0001"}}
	_, err := runStopFake(t, f, nil, "demo#aa11")
	want := "Cannot stop an agent on demo#aa11: " + model.Clause(model.RemoteAgentRefusal("desk"))
	if err == nil || err.Error() != want {
		t.Errorf("err %v, want %q", err, want)
	}
	for _, c := range f.sent {
		if _, isStop := c.(model.StopAgent); isStop {
			t.Errorf("sent a stop: %+v", f.sent)
		}
	}
}

func TestStopOfALocalAgentNeverAsksForOtherHosts(t *testing.T) {
	f := newStopFake()
	f.remote = []model.IssueAgent{{AgentEntry: model.AgentEntry{IssueRef: "demo#aa11", Block: "9"}, Host: "desk", HostID: "feed0001"}}
	if _, err := runStopFake(t, f, nil, "demo#aa11"); err != nil || len(f.sent) != 1 {
		t.Errorf("err %v, sent %+v", err, f.sent)
	}
}

func TestStopNamesAnIssueWithNoAgent(t *testing.T) {
	f := newStopFake()
	f.hostAgents = nil
	_, err := runStopFake(t, f, nil, "demo#aa11")
	if err == nil || err.Error() != "Cannot stop an agent on demo#aa11: no agent runs on it." {
		t.Errorf("err %v", err)
	}
	f = newStopFake()
	f.hostAgents = nil
	_, err = runStopFake(t, f, nil, "99")
	if err == nil || !strings.Contains(err.Error(), "no agent runs on it") {
		t.Errorf("an unlisted block: %v", err)
	}
	for _, c := range f.sent {
		if _, isStop := c.(model.StopAgent); isStop {
			t.Errorf("an unknown block closed something: %+v", f.sent)
		}
	}
	f = newStopFake()
	f.hostAgents = nil
	f.remoteErr = errors.New("kata is down")
	if _, err := runStopFake(t, f, nil, "demo#aa11"); err == nil || !strings.Contains(err.Error(), "kata is down") {
		t.Errorf("a failed read of other hosts: %v", err)
	}
}

func TestStopReportsAFailedCloseAndAnEntryThatWasAlreadyGone(t *testing.T) {
	f := newStopFake()
	f.stopped.Err = errors.New("tern close: no such block")
	_, err := runStopFake(t, f, nil, "77", "--hand-off")
	if err == nil || err.Error() != "Cannot stop omp (block 77): tern close: no such block." || len(f.sentOf("HandOffAgent")) != 0 {
		t.Errorf("err %v, sent %+v", err, f.sent)
	}
	f = newStopFake()
	f.stopped.Gone = true
	out, err := runStopFake(t, f, nil, "77", "--hand-off")
	if err == nil || err.Error() != "Cannot stop omp (block 77): it was already gone." || out != "" || len(f.sentOf("HandOffAgent")) != 0 {
		t.Errorf("gone: err %v, out %q, sent %+v", err, out, f.sent)
	}
}

func TestStopWithoutHandOffWritesNothingToTheIssue(t *testing.T) {
	f := newStopFake()
	if _, err := runStopFake(t, f, nil, "demo#aa11"); err != nil {
		t.Fatal(err)
	}
	if len(f.sentOf("HandOffAgent"))+len(f.sentOf("LoadAgentTarget")) != 0 {
		t.Errorf("sent %+v", f.sent)
	}
}

func TestStopHandOffFollowsTheStopAndSwapsTheLabels(t *testing.T) {
	f := newStopFake()
	out, err := runStopFake(t, f, map[string]string{"KATA_AUTHOR": "dana"}, "77", "--hand-off")
	if err != nil {
		t.Fatal(err)
	}
	stopAt, handAt := -1, -1
	for i, c := range f.sent {
		switch c.(type) {
		case model.StopAgent:
			stopAt = i
		case model.HandOffAgent:
			handAt = i
		}
	}
	if stopAt < 0 || handAt < stopAt {
		t.Fatalf("order %+v: the hand-off must follow the stop", f.sent)
	}
	load := f.sentOf("LoadAgentTarget")
	if len(load) != 1 || load[0].(model.LoadAgentTarget).Ref != "uid-aa11" {
		t.Errorf("the Issue is read by its uid: %+v", load)
	}
	want := model.HandOffAgent{Workspace: "/w", ProjectID: 3, UID: "uid-aa11", Actor: "dana", Message: model.AgentStopHandOffMessage, SwapLabels: true}
	if got := f.sent[handAt].(model.HandOffAgent); got != want {
		t.Errorf("hand-off %+v, want %+v", got, want)
	}
	if out != "Stopped omp (block 77). Handed demo#aa11 to a human.\n" {
		t.Errorf("output %q", out)
	}
	f = newStopFake()
	f.issue.Labels = []string{"bug"}
	if _, err := runStopFake(t, f, nil, "77", "--hand-off"); err != nil || f.sentOf("HandOffAgent")[0].(model.HandOffAgent).SwapLabels {
		t.Errorf("labels swapped without ready-for-agent: %v %+v", err, f.sent)
	}
}

func TestStopHandOffWritesAsTheAccountOfAVerifyingDaemon(t *testing.T) {
	f := newStopFake()
	f.verified = true
	if _, err := runStopFake(t, f, map[string]string{"KATA_AUTHOR": "dana"}, "77", "--hand-off"); err != nil {
		t.Fatal(err)
	}
	if got := f.sentOf("HandOffAgent")[0].(model.HandOffAgent).Actor; got != "account-dana" {
		t.Errorf("actor %q", got)
	}
}

func TestStopHandOffSaysWhyItWroteNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		set  func(*stopFake)
		said string
	}{
		"closed Issue":     {func(f *stopFake) { f.issue.Status = "closed" }, "the Issue is closed"},
		"older entry":      {func(f *stopFake) { f.hostAgents[0].ProjectID = 0 }, "older tern-kata"},
		"another daemon's": {func(f *stopFake) { f.hostAgents[0].DaemonUID = "d2"; f.hostAgents[0].DaemonName = "work" }, "daemon work"},
	} {
		f := newStopFake()
		tc.set(f)
		out, err := runStopFake(t, f, nil, "77", "--hand-off")
		if err != nil || !strings.Contains(out, "Stopped omp (block 77).") || !strings.Contains(out, "No hand-off") || !strings.Contains(out, tc.said) || len(f.sentOf("HandOffAgent")) != 0 {
			t.Errorf("%s: out %q, err %v, sent %+v", name, out, err, f.sent)
		}
	}
	f := newStopFake()
	f.hostAgents[0].DaemonUID, f.hostAgents[0].DaemonName = "d2", "work"
	if _, err := runStopFake(t, f, nil, "77", "--hand-off"); err != nil || !f.sent[0].(model.StopAgent).HoldHandOff {
		t.Errorf("an agent of another daemon holds the hand-off it was asked for: %v %+v", err, f.sent)
	}
	f = newStopFake()
	f.hostAgents[0].DaemonUID, f.hostAgents[0].DaemonName = "d2", "work"
	if _, err := runStopFake(t, f, nil, "77"); err != nil || f.sent[0].(model.StopAgent).HoldHandOff {
		t.Errorf("a stop without --hand-off holds no hand-off for the other daemon's Pane to write: %v %+v", err, f.sent)
	}
}

func TestStopHandOffFailuresAfterTheStopExitOne(t *testing.T) {
	f := newStopFake()
	f.loadErr = errors.New("kata is down")
	out, err := runStopFake(t, f, nil, "77", "--hand-off")
	if err == nil || !strings.Contains(err.Error(), "the agent was stopped but no hand-off was written") || !strings.Contains(err.Error(), "kata is down") || !strings.Contains(out, "Stopped omp (block 77).") {
		t.Errorf("load: out %q, err %v", out, err)
	}
	f = newStopFake()
	f.handedOff.Err = errors.New("kata refused")
	out, err = runStopFake(t, f, nil, "77", "--hand-off")
	if err == nil || !strings.Contains(err.Error(), "kata refused") || !strings.Contains(out, "Stopped omp (block 77).") {
		t.Errorf("write: out %q, err %v", out, err)
	}
	f = newStopFake()
	f.handedOff.NotSent = true
	if _, err := runStopFake(t, f, nil, "77", "--hand-off"); err == nil {
		t.Errorf("a hand-off the gateway did not send is a failure")
	}
}

func TestStopJSONIsOneObjectWithGoFieldNames(t *testing.T) {
	f := newStopFake()
	out, err := runStopFake(t, f, nil, "demo#aa11", "--hand-off", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil || strings.Count(out, "\n") != 1 {
		t.Fatalf("output %q: %v", out, err)
	}
	want := map[string]any{"Issue": "demo#aa11", "Block": "77", "Stopped": true, "HandedOff": true, "Note": ""}
	if len(got) != len(want) {
		t.Errorf("fields %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v (output %s)", k, got[k], v, out)
		}
	}
	f = newStopFake()
	f.issue.Status = "closed"
	out, _ = runStopFake(t, f, nil, "77", "--hand-off", "--json")
	if !strings.Contains(out, `"HandedOff":false`) || !strings.Contains(out, "the Issue is closed") {
		t.Errorf("skipped hand-off: %s", out)
	}
	f = newStopFake()
	f.hostAgents[0].State = model.AgentExited
	if out, _ := runStopFake(t, f, nil, "77", "--json"); out != "" {
		t.Errorf("a refusal prints nothing on stdout: %q", out)
	}
}

// worktreeFake answers the commands of `worktree remove`.
type worktreeFake struct {
	issue   model.Issue
	loadErr error
	read    model.IssueWorktreeRead
	removed model.IssueWorktreeRemoved
	agents  []model.IssueAgent
	sent    []model.Cmd
}

func newWorktreeFake() *worktreeFake {
	return &worktreeFake{
		issue: model.Issue{UID: "uid-aa11", QualifiedID: "demo#aa11", Title: "Fix login", Status: "open", ProjectID: 3, ProjectName: "demo",
			Metadata: map[string]any{model.WorkBranchKey: "omp/aa11-fix-login"}},
		read:    model.IssueWorktreeRead{Worktree: model.IssueWorktree{Found: true, Path: "/wt/aa11", Branch: "omp/aa11-fix-login", Merged: true}},
		removed: model.IssueWorktreeRemoved{Branch: "omp/aa11-fix-login"},
	}
}

func (f *worktreeFake) send(cmd model.Cmd) model.Msg {
	f.sent = append(f.sent, cmd)
	switch cmd.(type) {
	case model.LoadAgentTarget:
		return model.AgentTarget{Issue: f.issue, HostID: "00aa00aa", Err: f.loadErr}
	case model.ReadIssueWorktree:
		return f.read
	case model.RemoveIssueWorktree:
		return f.removed
	}
	panic("unexpected command")
}

func (f *worktreeFake) removal(t *testing.T) model.RemoveIssueWorktree {
	t.Helper()
	for _, c := range f.sent {
		if r, ok := c.(model.RemoveIssueWorktree); ok {
			return r
		}
	}
	t.Fatalf("no RemoveIssueWorktree in %+v", f.sent)
	return model.RemoveIssueWorktree{}
}

func runWorktreeFake(t *testing.T, f *worktreeFake, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := runWorktree(worktreePlan(t, append([]string{"remove"}, args...)...), "/w", f.agents, f.send, &out)
	return out.String(), err
}

func TestWorktreeRemoveReadsThenRemovesAsTheCardDoes(t *testing.T) {
	f := newWorktreeFake()
	out, err := runWorktreeFake(t, f, "demo#aa11")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != 3 {
		t.Fatalf("sent %+v, want the load, the read and the removal", f.sent)
	}
	read := f.sent[1].(model.ReadIssueWorktree)
	if read.IssueUID != "uid-aa11" || read.IssueRef != "demo#aa11" || read.IssueTitle != "Fix login" || !read.Wait || read.Workspace != "" || read.ProjectName != "demo" || read.WorkBranch != "omp/aa11-fix-login" {
		t.Errorf("read %+v", read)
	}
	want := model.RemoveIssueWorktree{IssueUID: "uid-aa11", IssueRef: "demo#aa11", WorktreeSite: model.WorktreeSite{ProjectName: "demo", WorkBranch: "omp/aa11-fix-login"}, Path: "/wt/aa11"}
	if got := f.removal(t); got != want {
		t.Errorf("removal %+v, want %+v", got, want)
	}
	if out != "Removed worktree omp/aa11-fix-login and its branch.\n" {
		t.Errorf("output %q", out)
	}
}

func TestWorktreeRemoveSaysWhenTheBranchWasKept(t *testing.T) {
	f := newWorktreeFake()
	f.removed.BranchKept = true
	out, err := runWorktreeFake(t, f, "demo#aa11")
	if err != nil || out != "Removed worktree omp/aa11-fix-login; branch omp/aa11-fix-login kept: not merged.\n" {
		t.Errorf("out %q, err %v", out, err)
	}
}

func TestWorktreeRemoveOnAClosedIssueStillRemoves(t *testing.T) {
	f := newWorktreeFake()
	f.issue.Status = "closed"
	if _, err := runWorktreeFake(t, f, "demo#aa11"); err != nil {
		t.Fatal(err)
	}
	f.removal(t)
}

func TestWorktreeRemoveRefusalsSendNoRemoval(t *testing.T) {
	running := model.IssueAgent{AgentEntry: model.AgentEntry{IssueUID: "uid-aa11", IssueRef: "demo#aa11", Block: "77", Worktree: "/wt/aa11"}, State: model.AgentWorking}
	exited := running
	exited.State = model.AgentExited
	elsewhere := running
	elsewhere.Worktree = "/wt/other"
	for name, tc := range map[string]struct {
		set    func(*worktreeFake)
		reason string
	}{
		"agent running":  {func(f *worktreeFake) { f.agents = []model.IssueAgent{running} }, model.WorktreeRunningReason},
		"no worktree":    {func(f *worktreeFake) { f.read.Worktree = model.IssueWorktree{} }, model.NoWorktreeReason},
		"busy":           {func(f *worktreeFake) { f.read.Busy = true; f.read.Worktree.Busy = true }, model.WorktreeBusyReason},
		"busy by answer": {func(f *worktreeFake) { f.read.Busy = true }, model.WorktreeBusyReason},
	} {
		f := newWorktreeFake()
		tc.set(f)
		out, err := runWorktreeFake(t, f, "demo#aa11")
		want := "Cannot remove the worktree on demo#aa11: " + model.Clause(tc.reason)
		if err == nil || err.Error() != want || out != "" {
			t.Errorf("%s: err %v, out %q, want %q", name, err, out, want)
		}
		for _, c := range f.sent {
			if _, removed := c.(model.RemoveIssueWorktree); removed {
				t.Errorf("%s: sent a removal %+v", name, f.sent)
			}
		}
		if _, ok := errors.AsType[subcommandError](err); !ok {
			t.Errorf("%s: a refusal is a subcommandError (exit 1): %T", name, err)
		}
	}
	for name, agents := range map[string][]model.IssueAgent{"an exited agent": {exited}, "an agent in another folder": {elsewhere}} {
		f := newWorktreeFake()
		f.agents = agents
		if _, err := runWorktreeFake(t, f, "demo#aa11"); err != nil {
			t.Errorf("%s refuses the removal: %v", name, err)
		}
	}
}

func TestWorktreeRemoveReportsLoadReadAndRemovalFailuresOnOneLine(t *testing.T) {
	f := newWorktreeFake()
	f.loadErr = errors.New("kata Project \"nope\" not found")
	if _, err := runWorktreeFake(t, f, "nope#aa11"); err == nil || !strings.Contains(err.Error(), "not found") || len(f.sent) != 1 {
		t.Errorf("load: err %v, sent %+v", err, f.sent)
	}
	f = newWorktreeFake()
	f.read.Err = errors.New("no checkout is known for Project \"demo\"")
	if _, err := runWorktreeFake(t, f, "demo#aa11"); err == nil || err.Error() != "Cannot remove the worktree on demo#aa11: no checkout is known for Project \"demo\"." || len(f.sent) != 2 {
		t.Errorf("read: err %v, sent %+v", err, f.sent)
	}
	f = newWorktreeFake()
	f.removed.Err = errors.New("the tree has uncommitted changes")
	if _, err := runWorktreeFake(t, f, "demo#aa11"); err == nil || err.Error() != "Cannot remove worktree omp/aa11-fix-login: the tree has uncommitted changes." {
		t.Errorf("removal: err %v", err)
	}
}

func TestWorktreeRemoveJSONIsOneObjectWithGoFieldNames(t *testing.T) {
	f := newWorktreeFake()
	f.removed.BranchKept = true
	out, err := runWorktreeFake(t, f, "demo#aa11", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil || strings.Count(out, "\n") != 1 {
		t.Fatalf("output %q: %v", out, err)
	}
	want := map[string]any{"Issue": "demo#aa11", "Branch": "omp/aa11-fix-login", "BranchKept": true}
	if len(got) != len(want) {
		t.Errorf("fields %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	f = newWorktreeFake()
	f.read.Worktree = model.IssueWorktree{}
	if out, _ := runWorktreeFake(t, f, "demo#aa11", "--json"); out != "" {
		t.Errorf("a refusal prints nothing on stdout: %q", out)
	}
}

// `stop <short id>` reads the Issue the short id names, as `start` does, and stops the agent on that Issue by uid: with the short id
// on two Projects the Issue of the daemon's answer picks the agent, whatever name the Binding or the entries carry.
func TestStopByShortIdStopsTheAgentOfTheIssueTheDaemonNames(t *testing.T) {
	other := model.IssueAgent{AgentEntry: model.AgentEntry{IssueUID: "uid-other-aa11", IssueRef: "other#aa11", ProjectID: 4, Block: "88", Teammate: "omp"}, State: model.AgentWorking}
	for _, ws := range []string{boundWorkspace(t, "demo"), boundWorkspace(t, "renamed")} {
		f := newStopFake()
		f.hostAgents = append([]model.IssueAgent{other}, f.hostAgents...)
		if _, err := runStopFakeIn(t, ws, f, nil, "aa11"); err != nil || len(f.sentOf("StopAgent")) != 1 || f.sentOf("StopAgent")[0].(model.StopAgent).Block != "77" {
			t.Fatalf("%s: err %v, sent %+v, want the stop of block 77 alone", ws, err, f.sent)
		}
	}
	// the Issue the daemon names has no agent here: another Project's agent of the same short id is not stopped
	f := newStopFake()
	f.hostAgents = []model.IssueAgent{other}
	if _, err := runStopFakeIn(t, boundWorkspace(t, "demo"), f, nil, "aa11"); err == nil || !strings.Contains(err.Error(), "no agent runs on it") || len(f.sentOf("StopAgent")) != 0 {
		t.Fatalf("err %v, sent %+v, want no stop", err, f.sent)
	}
}

// With the daemon unreachable `stop <short id>` matches by the folder's Binding: it still stops the agent of the Binding's Project;
// in a folder with no Binding it takes the one Project that has the short id, and with two it asks for <project>#<short id> and
// stops nothing.
func TestStopByShortIdWorksWithTheDaemonDown(t *testing.T) {
	f := newStopFake()
	f.loadErr, f.remoteErr, f.unreachable = errors.New("the daemon is down"), errors.New("the daemon is down"), true
	if _, err := runStopFake(t, f, nil, "aa11"); err != nil || len(f.sentOf("StopAgent")) != 1 || len(f.sentOf("LoadRemoteAgents")) != 0 {
		t.Fatalf("err %v, sent %+v, want the stop of block 77", err, f.sent)
	}
	f = newStopFake()
	f.loadErr, f.remoteErr, f.unreachable = errors.New("the daemon is down"), errors.New("the daemon is down"), true
	f.hostAgents = append(f.hostAgents, model.IssueAgent{AgentEntry: model.AgentEntry{IssueUID: "uid-other-aa11", IssueRef: "other#aa11", ProjectID: 4, Block: "88", Teammate: "omp"}, State: model.AgentWorking})
	_, err := runStopFake(t, f, nil, "aa11")
	if err == nil || !strings.Contains(err.Error(), "<project>#aa11") || len(f.sentOf("StopAgent")) != 0 {
		t.Fatalf("err %v, sent %+v, want the ask for <project>#aa11", err, f.sent)
	}
	if _, err := runStopFakeIn(t, boundWorkspace(t, "demo"), f, nil, "aa11"); err != nil || len(f.sentOf("StopAgent")) != 1 || f.sentOf("StopAgent")[0].(model.StopAgent).Block != "77" {
		t.Fatalf("bound to demo: err %v, sent %+v, want the stop of block 77", err, f.sent)
	}
}
