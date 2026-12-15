package main

import (
	"bytes"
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
