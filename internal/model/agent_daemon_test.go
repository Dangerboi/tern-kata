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
	m.Daemon = model.Daemon{Name: "away", Kind: model.DaemonRemote, UID: current}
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
		m, cmds := model.Update(m, model.AgentStopped{Block: "11", Agents: rest, HoldHandOff: true})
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
	want := model.ReconcileAgents{Connection: m.Connection + 1, Workspace: m.Workspace, PaneBlock: m.PaneBlock}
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

func refreshed(m model.Model) (model.Model, []model.Cmd) {
	return model.Update(m, model.AgentsRefreshed{Agents: m.AgentMapping})
}

func readsUID(cmds []model.Cmd) []model.ReadDaemonUID {
	var got []model.ReadDaemonUID
	for _, c := range cmds {
		if r, ok := c.(model.ReadDaemonUID); ok {
			got = append(got, r)
		}
	}
	return got
}

// While the Pane does not know its daemon's uid it asks at each refresh, one read at a time; the answer that carries a uid runs what was
// held (the reconcile a switch runs) and the markers go from "not known yet" to the daemon.
func TestAPaneThatDoesNotKnowItsDaemonAsksAgainAndHealsWhenItAnswers(t *testing.T) {
	m := onDaemon("")
	m, cmds := refreshed(m)
	if got := readsUID(cmds); len(got) != 1 || got[0].Connection != m.Connection {
		t.Fatalf("cmds %v, want one read of the daemon's uid", cmds)
	}
	if _, cmds = refreshed(m); len(readsUID(cmds)) != 0 {
		t.Fatalf("a second read asked while one is out: %v", cmds)
	}
	entry := m.AgentMapping[0]
	if got := m.AgentDaemonLine(entry); got != "daemon not known yet" {
		t.Errorf("marker %q while the daemon is unknown", got)
	}
	m, cmds = model.Update(m, model.DaemonUIDRead{UID: "", Connection: m.Connection})
	if len(cmds) != 0 {
		t.Fatalf("an answer with no uid ran %v", cmds)
	}
	if _, cmds = refreshed(m); len(readsUID(cmds)) != 1 {
		t.Fatalf("after a failed read the next refresh asked %v, want another read", cmds)
	}
	m, _ = refreshed(m)
	m, cmds = model.Update(m, model.DaemonUIDRead{UID: "uidB", Connection: m.Connection})
	if want := (model.ReconcileAgents{Connection: m.Connection, Workspace: m.Workspace, PaneBlock: m.PaneBlock}); !hasCmd(cmds, want) {
		t.Fatalf("cmds %v, want the reconcile %v", cmds, want)
	}
	if m.Daemon.UID != "uidB" || m.AgentDaemonLine(entry) != "on daemon home" {
		t.Errorf("uid %q, marker %q after the read answered", m.Daemon.UID, m.AgentDaemonLine(entry))
	}
	if _, cmds = refreshed(m); len(readsUID(cmds)) != 0 {
		t.Fatalf("a Pane that knows its daemon asked again: %v", cmds)
	}
}

func TestADaemonUIDAnswerOfAnOlderConnectionChangesNothing(t *testing.T) {
	m, _ := refreshed(onDaemon(""))
	m, _ = model.Update(m, model.DaemonUIDRead{UID: "uidB", Connection: m.Connection + 1})
	if m.Daemon.UID != "" {
		t.Fatalf("uid %q from another connection's answer", m.Daemon.UID)
	}
}

func TestTheMessageCardSaysItCannotTellYetWhileTheDaemonIsUnknown(t *testing.T) {
	m := openCard("open", st("11", model.AgentWorking, ""))
	m.AgentMapping[0].DaemonUID = "uidA"
	if got := m.AgentCardUnavailable(model.AgentCardMessage); got != "cannot tell yet which daemon this Pane is on; try again in a moment" {
		t.Errorf("refusal %q", got)
	}
}

// The Pane decides whether a stop's hand-off is kept for the agent's daemon: the command says so, and the answer's echo decides whether the
// Pane writes it. A stop the Pane took for its own daemon's is written by the Pane though the entry reads as another's by the time it
// answers, and one it took for another's is never written by it.
func TestTheStopHandOffIsDecidedByTheModelAndEchoed(t *testing.T) {
	for _, c := range []struct {
		current string
		hold    bool
	}{{"uidB", true}, {"uidA", false}, {"", true}} {
		m := openCard("open", st("11", model.AgentWorking, ""))
		m.AgentMapping[0].DaemonUID = "uidA"
		m.Daemon.UID = c.current
		m, _ = press(m, "x")
		_, cmds := press(m, "y")
		if want := []model.Cmd{model.StopAgent{Block: "11", HoldHandOff: c.hold}}; !slices.Equal(cmds, want) {
			t.Errorf("uid %q: cmds %#v, want %#v", c.current, cmds, want)
		}
	}
	m := openCard("open", st("11", model.AgentWorking, ""))
	m.AgentMapping[0].DaemonUID = "uidA"
	m.Daemon.UID = "uidB"
	rest := slices.Delete(slices.Clone(m.AgentMapping), 0, 1)
	// Asked as the current daemon's (the flag is off): the Pane writes the hand-off, however the entry reads now.
	if _, cmds := model.Update(m, model.AgentStopped{Block: "11", Agents: rest, HoldHandOff: false}); !slices.ContainsFunc(cmds, func(c model.Cmd) bool { _, ok := c.(model.HandOffAgent); return ok }) {
		t.Errorf("a stop asked without the hold wrote no hand-off: %v", cmds)
	}
}

// The agents that went while the Pane was on another daemon come back when it is on that daemon again, and their exit requests are
// raised as for any exit.
func TestExitsHeldForADaemonAreRaisedWhenTheyComeBack(t *testing.T) {
	m := exitedPane("open")
	m.Daemon.UID = "uidA"
	gone := m.AgentMapping[0]
	gone.DaemonUID = "uidA"
	m, cmds := model.Update(m, model.AgentsReconciled{Exited: []model.AgentEntry{gone}, Connection: m.Connection})
	if want := raise("u1", 3, "agent exited without closing kata-u1"); !hasCmd(cmds, want) {
		t.Fatalf("cmds %v, want the exit request %v", cmds, want)
	}
	if want := (model.ConfirmExits{Exits: []model.AgentEntry{gone}}); !hasCmd(cmds, want) {
		t.Fatalf("cmds %v, want the Gateway told the exits are taken: %v", cmds, want)
	}
}

// Quitting on another daemon keeps the clears of the requests raised on the one the Pane left.
func TestQuittingKeepsTheClearsOfRequestsRaisedOnAnotherDaemon(t *testing.T) {
	m := attentionPane()
	m.Daemon = model.Daemon{Name: "home", UID: "uidA"}
	m, _ = relay(t, m, st("11", "waiting_input", "which table?"))
	if held := m.QuitHeldClears(); len(held.Clears) != 0 {
		t.Fatalf("on its own daemon the Pane kept %+v", held)
	}
	m.Daemon = model.Daemon{Name: "away", UID: "uidB"}
	held := m.QuitHeldClears()
	if len(held.Clears) != 1 || held.Clears[0].DaemonUID != "uidA" || held.Clears[0].DaemonName != "home" || held.Clears[0].IssueUID != "u1" || held.Clears[0].ProjectID != 3 ||
		!slices.Contains(held.Clears[0].Messages, "which table?") {
		t.Fatalf("held %+v, want the raised request's clear for daemon A", held)
	}
}

// A clear of an exited agent's address that came back refused or failed from the connection the Pane left drops its mark, so the sweep
// asks again, on the daemon the agent is on.
func TestALateClearThatDidNotLandIsAskedAgain(t *testing.T) {
	for name, answer := range map[string]model.AgentAddressCleared{
		"refused": {UID: "u1", Block: "11", Err: errors.New("changed"), NotSent: true},
		"failed":  {UID: "u1", Block: "11", Err: errors.New("down")},
	} {
		m, _ := relay(t, addressPane(), st("11", "working", ""))
		m, _ = relay(t, m, st("11", "exited", ""))
		old := m.Connection
		m, ask := switchDaemon(t, m)
		m, _ = model.Update(m, model.DaemonSwitched{Request: ask.Request, Name: "other"})
		answer.Connection = old
		m, _ = model.Update(m, answer)
		if _, cmds := model.Update(m, model.StreamEvent{}); !slices.ContainsFunc(cmds, func(c model.Cmd) bool { _, ok := c.(model.ClearAgentAddress); return ok }) {
			t.Errorf("%s: the sweep wrote %v, want the clear asked again", name, cmds)
		}
	}
}

// Stop is pressed on the Pane's own daemon, the Pane switches while `tern close` runs, and the answer comes back: it carries the connection
// the stop was asked on, so the Pane builds no hand-off (the Gateway kept it for the agent's daemon); without a switch it builds it.
func TestAStopAnsweredAfterASwitchBuildsNoHandOff(t *testing.T) {
	for _, switched := range []bool{false, true} {
		m := openCard("open", st("11", model.AgentWorking, ""))
		m.Daemon = model.Daemon{Name: "home", Kind: model.DaemonRemote, UID: "uidA"}
		m.AgentMapping[0].DaemonUID = "uidA"
		m, _ = press(m, "x")
		m, cmds := press(m, "y")
		stop := cmds[0].(model.StopAgent)
		if switched {
			// The Pane moved to another connection while the stop ran (the Issue's status is still known here, so a hand-off could be built).
			m.Connection++
		}
		rest := slices.Delete(slices.Clone(m.AgentMapping), 0, 1)
		_, cmds = model.Update(m, model.AgentStopped{Block: "11", Agents: rest, Connection: stop.Connection})
		wrote := slices.ContainsFunc(cmds, func(c model.Cmd) bool { _, ok := c.(model.HandOffAgent); return ok })
		if wrote == switched {
			t.Errorf("switched %v: hand-off written %v: %v", switched, wrote, cmds)
		}
	}
}

// The uid that becomes known by any path runs what was held, once: a Project load that could not read it asks again, the retry that
// reads it reconciles, and a later load does not reconcile again nor forget the uid.
func TestAUidThatBecomesKnownByARetryRunsTheHeldItemsOnce(t *testing.T) {
	m := model.Model{Actor: "dana", Workspace: "/w", PaneBlock: "10"}
	m, _ = model.Update(m, model.AgentsPruned{})
	down := model.ProjectLoaded{Daemon: model.Daemon{Name: "home", Kind: model.DaemonRemote}}
	m, cmds := model.Update(m, down)
	if len(readsUID(cmds)) != 1 {
		t.Fatalf("a load that could not read the uid asked %v, want one read", cmds)
	}
	up := model.ProjectLoaded{Daemon: model.Daemon{Name: "home", Kind: model.DaemonRemote, UID: "uidA"}}
	m, cmds = model.Update(m, up)
	reconcile := model.ReconcileAgents{Connection: m.Connection, Workspace: "/w", PaneBlock: "10"}
	count := func(cmds []model.Cmd) int {
		n := 0
		for _, c := range cmds {
			if c == model.Cmd(reconcile) {
				n++
			}
		}
		return n
	}
	if count(cmds) != 1 || m.Daemon.UID != "uidA" {
		t.Fatalf("the retry that read the uid ran %v, want one reconcile", cmds)
	}
	m, cmds = model.Update(m, up)
	if count(cmds) != 0 {
		t.Fatalf("a later load reconciled again: %v", cmds)
	}
	if m, _ = model.Update(m, down); m.Daemon.UID != "uidA" {
		t.Fatalf("a load that could not read the uid forgot it: %q", m.Daemon.UID)
	}
}

// An exit raised from the Pane's memory and handed back from the file raises once, and the Pane tells the Gateway it is decided.
func TestAnExitInMemoryAndInTheFileIsRaisedOnce(t *testing.T) {
	m := exitedPane("open")
	m.Daemon = model.Daemon{Name: "home", Kind: model.DaemonRemote, UID: "uidA"}
	gone := m.AgentMapping[0]
	gone.DaemonUID = "uidA"
	m.AgentGone = []model.AgentEntry{gone}
	m, cmds := model.Update(m, model.StreamEvent{})
	want := raise("u1", 3, "agent exited without closing kata-u1")
	if !hasCmd(cmds, want) || !hasCmd(cmds, model.ConfirmExits{Exits: []model.AgentEntry{gone}}) {
		t.Fatalf("the raise from memory wrote %v, want the exit request and its confirmation", cmds)
	}
	_, cmds = model.Update(m, model.AgentsReconciled{Exited: []model.AgentEntry{gone}, Connection: m.Connection})
	if hasCmd(cmds, want) {
		t.Fatalf("the exit handed back from the file raised again: %v", cmds)
	}
	if !hasCmd(cmds, model.ConfirmExits{Exits: []model.AgentEntry{gone}}) {
		t.Fatalf("the exit handed back was not confirmed once decided: %v", cmds)
	}
}

// A reconcile for the uid the Pane-start prune synced is not asked again when the uid becomes known.
func TestTheReconcileIsSkippedForTheUidThePaneStartSynced(t *testing.T) {
	for _, pruned := range []string{"uidA", ""} {
		m := model.Model{Actor: "dana", Workspace: "/w", PaneBlock: "10"}
		m, _ = model.Update(m, model.AgentsPruned{UID: pruned})
		_, cmds := model.Update(m, model.ProjectLoaded{Daemon: model.Daemon{Name: "home", Kind: model.DaemonRemote, UID: "uidA"}})
		got := slices.ContainsFunc(cmds, func(c model.Cmd) bool { _, ok := c.(model.ReconcileAgents); return ok })
		if got != (pruned == "") {
			t.Errorf("prune synced %q: reconcile asked %v", pruned, got)
		}
	}
}

// At each version check the Pane retries what is kept for its daemon, which publishes nothing.
func TestAVersionCheckRetriesWhatIsKeptForTheDaemon(t *testing.T) {
	m := model.Model{Actor: "dana", PaneBlock: "10"}
	m, started := model.Update(m, model.Start{Workspace: "/w"})
	var check model.CheckVersions
	for _, c := range started {
		if v, ok := c.(model.CheckVersions); ok {
			check = v
		}
	}
	m.Daemon = model.Daemon{Name: "home", Kind: model.DaemonRemote, UID: "uidA"}
	_, cmds := model.Update(m, model.VersionsChecked{Request: check.Request, Connection: m.Connection})
	if want := (model.ReconcileAgents{Workspace: "/w", PaneBlock: "10", HeldOnly: true}); !hasCmd(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
}

func goneOnA(t *testing.T) (model.Model, model.AgentEntry) {
	t.Helper()
	m := exitedPane("open")
	m.Daemon = model.Daemon{Name: "home", Kind: model.DaemonRemote, UID: "uidA"}
	gone := m.AgentMapping[0]
	gone.DaemonUID = "uidA"
	m.AgentGone = []model.AgentEntry{gone}
	m.Issues = nil // the Issue is not listed: its status is read
	return m, gone
}

func confirmed(cmds []model.Cmd) bool {
	return slices.ContainsFunc(cmds, func(c model.Cmd) bool { _, ok := c.(model.ConfirmExits); return ok })
}

// An exit is confirmed (removed from the file) only when the agent's own daemon answered that the Issue is not there. A read that failed
// any other way (a timeout) leaves it kept, also when the exit is handed back and met again; an answer from a connection the Pane left
// changes nothing.
func TestAnUnreadableIssueConfirmsAnExitOnlyWhenItIsGone(t *testing.T) {
	m, gone := goneOnA(t)
	failed, cmds := model.Update(m, model.AgentIssueRead{UID: "u1", Err: errors.New("timeout"), Connection: m.Connection})
	if confirmed(cmds) {
		t.Fatalf("a read that timed out confirmed the exit: %v", cmds)
	}
	if _, cmds = model.Update(failed, model.AgentsReconciled{Exited: []model.AgentEntry{gone}, Connection: failed.Connection}); confirmed(cmds) {
		t.Fatalf("the exit handed back for an unreadable Issue was confirmed: %v", cmds)
	}
	if _, cmds = model.Update(m, model.AgentIssueRead{UID: "u1", Err: errors.New("not found"), Gone: true, Connection: m.Connection}); !confirmed(cmds) {
		t.Fatalf("an Issue the daemon says is gone did not confirm the exit: %v", cmds)
	}
	stale, cmds := model.Update(m, model.AgentIssueRead{UID: "u1", Err: errors.New("not found"), Gone: true, Connection: m.Connection + 1})
	if confirmed(cmds) || len(stale.AgentGone) != 1 {
		t.Fatalf("an answer of another connection changed things: %v, gone %v", cmds, stale.AgentGone)
	}
}
