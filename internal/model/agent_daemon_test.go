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

// An agent with no tag is the current daemon's, whatever the Pane knows of its daemon: the writes go as before. A tagged agent while
// the Pane cannot read its daemon's uid is held like another daemon's, and goes out once the uid is known.
func TestAnUntaggedAgentIsTheCurrentDaemonsAndATaggedOneWaitsForAnUnknownUid(t *testing.T) {
	for _, current := range []string{"uidB", ""} {
		m := onDaemon(current)
		for i := range m.AgentMapping {
			m.AgentMapping[i].DaemonUID = ""
		}
		m, _ = relay(t, m, st("11", "working", ""))
		if _, cmds := relay(t, m, st("11", "exited", "")); !hasCmd(cmds, clearAddress("u1", 3, "11", "dana/omp-11")) {
			t.Errorf("untagged, uid %q: %v, want the clear written", current, cmds)
		}
	}
	m, _ := relay(t, onDaemon(""), st("11", "working", ""))
	m, cmds := relay(t, m, st("11", "exited", ""))
	if got := slices.DeleteFunc(slices.Clone(cmds), func(c model.Cmd) bool { return !isConnectionWrite(c) }); len(got) != 0 {
		t.Fatalf("a tagged agent was written for while the daemon is unknown: %v", got)
	}
	m.Daemon.UID = "uidA"
	if _, cmds = model.Update(m, model.StreamEvent{}); !hasCmd(cmds, clearAddress("u1", 3, "11", "dana/omp-11")) {
		t.Fatalf("once the uid is known the sweep wrote %v", cmds)
	}
}

// Stopping an agent of A from a Pane on B writes no hand-off to B: the Gateway keeps it for A (data's pending hand-offs).
func TestStoppingAnAgentOfAnotherDaemonWritesNoHandOffToTheCurrentOne(t *testing.T) {
	for _, current := range []string{"uidB", ""} {
		m := openCard("open", st("11", model.AgentWorking, ""))
		for i := range m.AgentMapping {
			m.AgentMapping[i].DaemonUID = "uidA"
		}
		m.Daemon.UID = current
		rest := slices.Delete(slices.Clone(m.AgentMapping), 0, 1)
		m, cmds := model.Update(m, model.AgentStopped{Block: "11", Agents: rest})
		if got := slices.DeleteFunc(slices.Clone(cmds), func(c model.Cmd) bool { return !isConnectionWrite(c) }); len(got) != 0 {
			t.Fatalf("uid %q: the stop wrote %v for an agent of A", current, got)
		}
		if _, cmds = model.Update(m, model.StreamEvent{}); slices.ContainsFunc(cmds, func(c model.Cmd) bool { _, ok := c.(model.HandOffAgent); return ok }) {
			t.Fatalf("uid %q: a later pass wrote the hand-off: %v", current, cmds)
		}
	}
}

// The Message card refuses an agent of another daemon, a broadcast and the wrap-up skip it and count it.
func TestAnAgentOfAnotherDaemonIsNotMessagedAndBroadcastsCountIt(t *testing.T) {
	m := openCard("open", st("11", model.AgentWorking, ""))
	m.AgentMapping[0].DaemonUID, m.AgentMapping[0].DaemonName = "uidA", "home"
	m.Daemon.UID = "uidB"
	if got, want := m.AgentCardUnavailable(model.AgentCardMessage), "it runs on daemon home: switch to it to message it"; got != want {
		t.Errorf("Message card refusal %q, want %q", got, want)
	}
	m.AgentMapping[0].DaemonName = ""
	if got := m.AgentCardUnavailable(model.AgentCardMessage); !strings.Contains(got, "another daemon than this one (unnamed): switch to it") {
		t.Errorf("unnamed refusal %q", got)
	}
	targets := m.BroadcastTargets("u1", "kata-u1")
	skipped := 0
	for _, t := range targets {
		if t.OtherDaemon && t.Skipped != "" {
			skipped++
		}
	}
	if skipped != 1 {
		t.Fatalf("targets %+v, want the agent of A skipped as another daemon's", targets)
	}
	m.AgentMessage.Targets = targets
	if n := m.AgentMessage.BroadcastOtherDaemon(); n != 1 {
		t.Errorf("counted %d agents of another daemon, want 1", n)
	}
}

// A request raised on A is not cleared on B, at a pass or at a quit; it is cleared once the Pane is back on A. The uid the Pane holds
// comes from the switch's answer.
func TestARaisedRequestIsClearedOnlyOnTheDaemonItWasRaisedOn(t *testing.T) {
	m := attentionPane()
	m.Daemon.UID = "uidA"
	m, cmds := relay(t, m, st("11", "waiting_input", "which table?"))
	if !hasCmd(cmds, raise("u1", 3, "which table?")) || m.AgentAttention[0].DaemonUID != "uidA" {
		t.Fatalf("cmds %v, raised %+v, want a raise tagged with daemon A", cmds, m.AgentAttention)
	}
	m, ask := switchDaemon(t, m)
	m, _ = model.Update(m, model.DaemonSwitched{Request: ask.Request, Name: "other", Daemon: model.Daemon{Name: "other", UID: "uidB"}})
	if m.Daemon.UID != "uidB" {
		t.Fatalf("the switch left the uid %q", m.Daemon.UID)
	}
	_, cmds = relay(t, m, st("11", "working", ""))
	if len(attentionWrites(cmds)) != 0 {
		t.Fatalf("the Pane on B wrote %v for a request raised on A", cmds)
	}
	if quit := m.QuitAgentAttention(); len(quit) != 0 {
		t.Fatalf("quitting on B wrote %v", quit)
	}
	m.Daemon.UID = "uidA"
	_, cmds = relay(t, m, st("11", "working", ""))
	if len(attentionWrites(cmds)) != 1 {
		t.Fatalf("back on A the Pane wrote %v, want the clear", cmds)
	}
}

// A clear of an exited agent's address that the Gateway did not send leaves no mark, so the sweep asks again; its answer on an older
// connection changes nothing.
func TestAClearNotSentIsAskedAgain(t *testing.T) {
	m, _ := relay(t, addressPane(), st("11", "working", ""))
	m, cmds := relay(t, m, st("11", "exited", ""))
	clear := clearAddress("u1", 3, "11", "dana/omp-11")
	if !hasCmd(cmds, clear) {
		t.Fatalf("cmds %v", cmds)
	}
	m, _ = model.Update(m, model.AgentAddressCleared{UID: "u1", Block: "11", Err: errors.New("changed"), NotSent: true, Connection: m.Connection})
	if m.Notice != "" && strings.Contains(m.Notice, "Cannot") {
		t.Fatalf("a refused clear showed a failure: %q", m.Notice)
	}
	if _, cmds = model.Update(m, model.StreamEvent{}); !hasCmd(cmds, clear) {
		t.Fatalf("after the refusal the sweep wrote %v, want the clear again", cmds)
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

// A drive refused at its end message is named as that, not as starting an agent.
func TestARefusedEndMessageIsNamedInTheSwitchNotice(t *testing.T) {
	m, ask := switchDaemon(t, onDaemon("uidA"))
	m, _ = model.Update(m, model.TeamsDriven{Err: errors.New("changed"), NotSent: true, Connection: m.Connection, Refused: "the end message of team demo#ab12"})
	m, _ = model.Update(m, model.DaemonSwitched{Request: ask.Request, Name: "other"})
	if !strings.Contains(m.Notice, "the end message of team demo#ab12 was not sent") || strings.Contains(m.Notice, "starting the next agent") {
		t.Errorf("notice %q", m.Notice)
	}
}

// A daemon that is no catalog entry reads as "the unnamed default daemon".
func TestAnUnnamedDaemonReadsAsTheUnnamedDefaultDaemon(t *testing.T) {
	if got := model.DaemonLabel(""); got != "the unnamed default daemon" {
		t.Errorf("label %q", got)
	}
	e := model.AgentEntry{DaemonUID: "uidA"}
	if got := e.OnDaemonLine(); got != "on the unnamed default daemon" {
		t.Errorf("marker %q", got)
	}
	if got := (model.Team{DaemonUID: "uidA"}).WaitsLine(); got != "waits for the unnamed default daemon" {
		t.Errorf("team line %q", got)
	}
	if got := (model.Team{DaemonUID: "uidA", DaemonName: "home"}).WaitsLine(); got != "waits for daemon home" {
		t.Errorf("named team line %q", got)
	}
}
