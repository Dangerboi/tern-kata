package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// The daemon answers the read `start` makes: the short id aa11 of a folder bound to demo names demo#aa11. Every verb that takes a ref
// then matches entries, remote agents and teams by that Issue's uid alone; no name is compared.
func demoIssue() *model.Issue {
	return &model.Issue{UID: "uid-demo-aa11", QualifiedID: "demo#aa11", ProjectID: 3, ProjectName: "demo", Status: "open"}
}

func localOther() model.AgentEntry {
	a := omp("other#aa11", "2", "dana/omp-2")
	a.IssueUID = "uid-other-aa11"
	return a
}

func remoteDemo() model.IssueAgent {
	return model.IssueAgent{AgentEntry: model.AgentEntry{IssueUID: "uid-demo-aa11", IssueRef: "demo#aa11", ProjectID: 3, Block: "9", Teammate: "omp", Address: "sam/omp-9", MessageFrom: "dana"}, Host: "desk", HostID: "feed0001"}
}

func TestStopByShortIdWithTheDaemonUpIsTheBoundIssueAndNeverAnotherProjectsAgent(t *testing.T) {
	f := newStopFake()
	f.issue = *demoIssue()
	f.hostAgents = running(localOther())
	f.remote = []model.IssueAgent{remoteDemo()}
	_, err := runStopFakeIn(t, boundWorkspace(t, "demo"), f, nil, "aa11")
	if err == nil || !strings.Contains(err.Error(), "desk") || len(f.sentOf("StopAgent")) != 0 {
		t.Fatalf("err %v, sent %+v, want the refusal as a remote agent and no stop", err, f.sent)
	}
	// the Binding is not read on this path: a folder bound to another name reaches the same Issue
	f = newStopFake()
	f.issue = *demoIssue()
	f.hostAgents = running(localOther())
	f.remote = []model.IssueAgent{remoteDemo()}
	if _, err := runStopFakeIn(t, boundWorkspace(t, "renamed"), f, nil, "aa11"); err == nil || len(f.sentOf("StopAgent")) != 0 {
		t.Fatalf("renamed Binding: err %v, sent %+v", err, f.sent)
	}
}

func TestAgentsByShortIdWithTheDaemonUpListsTheBoundIssuesAgentsOnly(t *testing.T) {
	s := &sender{target: demoIssue(), remote: []model.IssueAgent{remoteDemo()}}
	var out bytes.Buffer
	if err := runAgents(LaunchPlan{TargetRef: "aa11"}, boundWorkspace(t, "demo"), running(localOther()), s.send, &out); err != nil || strings.Contains(out.String(), "omp-2") || !strings.Contains(out.String(), "omp-9") {
		t.Errorf("agents aa11: %q, %v", out.String(), err)
	}
}

func TestMessageByShortIdWithTheDaemonUpReachesTheBoundIssuesAgentsOnly(t *testing.T) {
	s := &sender{target: demoIssue(), remote: []model.IssueAgent{remoteDemo()}, verified: true, account: "dana"}
	var out bytes.Buffer
	plan := message(t, map[string]string{"KATA_AUTHOR": "dana"}, "aa11", "-m", "hi")
	if err := runMessage(plan, boundWorkspace(t, "demo"), running(localOther()), s.send, &out); err != nil || len(s.sent) != 1 || s.sent[0].Address != "sam/omp-9" {
		t.Errorf("message aa11: %q, %v, sent %+v, want only demo#aa11's agent", out.String(), err, s.sent)
	}
}

// A daemon that answers that the short id names no Issue in the bound Project is up: every verb refuses, as `start` does, and
// never falls back to another Project's local entry of the same short id.
func TestShortIdTheDaemonSaysNamesNoIssueIsRefusedByEveryVerb(t *testing.T) {
	ws := boundWorkspace(t, "demo")
	notFound := func(cmd model.Cmd) model.Msg {
		if _, ok := cmd.(model.LoadAgentTarget); ok {
			return model.AgentTarget{Err: errors.New(`issue "aa11" not found`), NotFound: true}
		}
		panic("unexpected command")
	}
	want := "not found"
	f := newStopFake()
	f.hostAgents = running(localOther())
	f.loadErr = errors.New(`issue "aa11" not found`)
	f.notFound = true
	if _, err := runStopFakeIn(t, ws, f, nil, "aa11"); err == nil || !strings.Contains(err.Error(), want) || len(f.sentOf("StopAgent")) != 0 {
		t.Errorf("stop: %v, sent %+v", err, f.sent)
	}
	var out bytes.Buffer
	if err := runAgents(LaunchPlan{TargetRef: "aa11"}, ws, running(localOther()), notFound, &out); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(out.String(), "omp-2") {
		t.Errorf("agents: %q, %v", out.String(), err)
	}
	plan := message(t, map[string]string{"KATA_AUTHOR": "dana"}, "aa11", "-m", "hi")
	if err := runMessage(plan, ws, running(localOther()), notFound, &out); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("message: %v", err)
	}
	team, _, _, _ := teamFixture()
	other := team
	other.ParentUID, other.ParentRef = "uid-other-aa11", "other#aa11"
	if _, _, found, err := teamOnRef([]model.Team{other}, "aa11", reaches("d1"), ws, notFound); err == nil || found || !strings.Contains(err.Error(), want) {
		t.Errorf("team: %v, %v", found, err)
	}
}
