package model_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// onDaemon is addressPane with every agent started on daemon uidA, and the Pane connected to current.
func onDaemon(current string) model.Model {
	m := addressPane()
	for i := range m.AgentMapping {
		m.AgentMapping[i].DaemonUID, m.AgentMapping[i].DaemonName = "uidA", "home"
	}
	m.Daemon = model.Daemon{Name: "away", UID: current}
	return m
}

func isConnectionWrite(c model.Cmd) bool {
	switch c.(type) {
	case model.ClearAgentAddress, model.RaiseAgentAttention, model.ClearAgentAttention, model.HandOffAgent:
		return true
	}
	return false
}

// An agent started on A that exits while the Pane is on B has nothing written to B, and its clear is not marked done: back on A the
// sweep asks again, and the exit request follows.
func TestAnAgentOfAnotherDaemonThatExitsGetsNoClearOrExitRequestUntilThePaneIsBackOnItsDaemon(t *testing.T) {
	m, _ := relay(t, onDaemon("uidB"), st("11", "working", ""))
	m, cmds := relay(t, m, st("11", "exited", ""))
	if got := slices.DeleteFunc(slices.Clone(cmds), func(c model.Cmd) bool { return !isConnectionWrite(c) }); len(got) != 0 {
		t.Fatalf("the Pane on B wrote %v for an agent of A", got)
	}
	m.Daemon.UID = "uidA"
	_, cmds = model.Update(m, model.StreamEvent{})
	if want := clearAddress("u1", 3, "11", "dana/omp-11"); !hasCmd(cmds, want) {
		t.Fatalf("back on A the sweep wrote %v, want %v", cmds, want)
	}
	if want := raise("u1", 3, "agent exited without closing kata-u1"); !hasCmd(cmds, want) {
		t.Fatalf("back on A the Pane wrote %v, want the exit request %v", cmds, want)
	}
}

// An agent with no tag, or a Pane that could not read its daemon's uid, is not another daemon's: the writes go as before.
func TestAnUntaggedAgentOrAnUnreadDaemonCountsAsTheCurrentDaemons(t *testing.T) {
	for name, m := range map[string]model.Model{"untagged agent": onDaemon("uidB"), "unread daemon": onDaemon("")} {
		if name == "untagged agent" {
			for i := range m.AgentMapping {
				m.AgentMapping[i].DaemonUID = ""
			}
		}
		m, _ = relay(t, m, st("11", "working", ""))
		if _, cmds := relay(t, m, st("11", "exited", "")); !hasCmd(cmds, clearAddress("u1", 3, "11", "dana/omp-11")) {
			t.Errorf("%s: %v, want the clear written", name, cmds)
		}
	}
}

// Stopping an agent of A from a Pane on B writes no hand-off to B; the hand-off waits and goes out on A.
func TestStoppingAnAgentOfAnotherDaemonHoldsItsHandOffUntilThePaneIsBackOnItsDaemon(t *testing.T) {
	m := openCard("open", st("11", model.AgentWorking, ""))
	for i := range m.AgentMapping {
		m.AgentMapping[i].DaemonUID = "uidA"
	}
	m.Daemon.UID = "uidB"
	rest := slices.Delete(slices.Clone(m.AgentMapping), 0, 1)
	m, cmds := model.Update(m, model.AgentStopped{Block: "11", Agents: rest})
	if got := slices.DeleteFunc(slices.Clone(cmds), func(c model.Cmd) bool { return !isConnectionWrite(c) }); len(got) != 0 {
		t.Fatalf("the stop on B wrote %v for an agent of A", got)
	}
	if _, cmds = model.Update(m, model.StreamEvent{}); slices.ContainsFunc(cmds, func(c model.Cmd) bool { _, ok := c.(model.HandOffAgent); return ok }) {
		t.Fatalf("a later pass on B wrote the hand-off: %v", cmds)
	}
	m.Daemon.UID = "uidA"
	_, cmds = model.Update(m, model.StreamEvent{})
	if want := handOff(false); !hasCmd(cmds, want) {
		t.Fatalf("back on A the cmds are %v, want the hand-off %v", cmds, want)
	}
}

// A daemon switch asks the Gateway to reconcile the agent records of the daemon it reached, carrying the new connection.
func TestASwitchReconcilesTheAgentRecordsOfTheNewDaemon(t *testing.T) {
	m, ask := switchDaemon(t, onDaemon("uidA"))
	_, cmds := model.Update(m, model.DaemonSwitched{Request: ask.Request, Name: "other", Daemon: model.Daemon{Name: "other", UID: "uidB"}})
	want := model.ReconcileAgents{Connection: m.Connection + 1, Workspace: m.Workspace}
	if !hasCmd(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
}

// A start the Gateway refused because the Pane switched daemons is named in the switch Notice, and a start answered on the old
// connection after the switch changes nothing.
func TestAStartNotSentIsNamedInTheSwitchNotice(t *testing.T) {
	m, ask := switchDaemon(t, onDaemon("uidA"))
	m, _ = model.Update(m, model.AgentStarted{IssueRef: "demo#ab12", Err: errors.New("changed"), NotSent: true, Connection: m.Connection})
	m, _ = model.Update(m, model.TeamStarted{IssueRef: "demo#cd34", Err: errors.New("changed"), NotSent: true, Connection: m.Connection})
	m, _ = model.Update(m, model.DaemonSwitched{Request: ask.Request, Name: "other"})
	for _, want := range []string{"starting an agent on demo#ab12", "starting a team on demo#cd34", "were not sent"} {
		if !strings.Contains(m.Notice, want) {
			t.Errorf("notice %q lacks %q", m.Notice, want)
		}
	}
}

func TestAnAgentStartedAnsweredOnAnOlderConnectionIsDropped(t *testing.T) {
	m, ask := switchDaemon(t, onDaemon("uidA"))
	old := m.Connection
	m, _ = model.Update(m, model.DaemonSwitched{Request: ask.Request, Name: "other"})
	before := len(m.AgentMapping)
	m, _ = model.Update(m, model.AgentStarted{IssueRef: "demo#ab12", Entry: model.AgentEntry{Block: "99", IssueUID: "u9"}, Connection: old})
	if len(m.AgentMapping) != before {
		t.Fatalf("an answer of the old connection mapped %+v", m.AgentMapping)
	}
}
