package model_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func attentionPane() model.Model {
	return model.Model{
		Actor: "dana", Workspace: "/w", PaneBlock: "10",
		AgentMapping: []model.AgentEntry{
			{IssueUID: "u1", ProjectID: 3, Block: "11", PaneBlock: "10"},
			{IssueUID: "u1", ProjectID: 3, Block: "12", PaneBlock: "10"},
			{IssueUID: "u1", ProjectID: 3, Block: "21", PaneBlock: "20"},
			{IssueUID: "u2", ProjectID: 4, Block: "13", PaneBlock: "10"},
		},
	}
}

// relay feeds one relayed list and returns the commands but the re-reads of agents.json and Issue statuses and the save of the
// relay, which these tests are not about.
func relay(t *testing.T, m model.Model, states ...model.AgentState) (model.Model, []model.Cmd) {
	t.Helper()
	m, cmds := relayed(m, states...)
	return m, slices.DeleteFunc(cmds, func(c model.Cmd) bool {
		switch c.(type) {
		case model.RefreshAgents, model.ReadAgentIssue:
			return true
		}
		return false
	})
}

func st(block string, state model.AgentStateWord, last string) model.AgentState {
	return model.AgentState{Block: block, State: state, LastMessage: last}
}

func raise(uid string, project int64, message string) model.RaiseAgentAttention {
	return model.RaiseAgentAttention{Workspace: "/w", ProjectID: project, UID: uid, Actor: "dana", Address: "dana", Message: message}
}

func clearOf(uid string, project int64, messages ...string) model.ClearAgentAttention {
	return model.ClearAgentAttention{Workspace: "/w", ProjectID: project, UID: uid, Actor: "dana", From: "dana", Address: "dana", Messages: messages}
}

// issueIs is attentionPane with Issue u1 listed as status.
func issueIs(status string) model.Model {
	m := attentionPane()
	m.Issues = []model.Issue{{UID: "u1", Status: status}, {UID: "u2", Status: "open"}}
	return m
}

func TestAWaitingAgentOnAClosedIssueRaisesNothing(t *testing.T) {
	m, cmds := relay(t, issueIs("closed"), st("11", "waiting_input", "which table?"))
	if len(attentionWrites(cmds)) != 0 || len(m.AgentAttention) != 0 {
		t.Fatalf("cmds %v, raised %v", cmds, m.AgentAttention)
	}
}

func TestAnIssueThatClosesAndLeavesTheCollectionDoesNotRaiseAgainForAWaitingAgent(t *testing.T) {
	m, _ := relay(t, issueIs("open"), st("11", "waiting_input", "which table?"))
	for _, issues := range [][]model.Issue{{{UID: "u1", Status: "closed"}}, nil} {
		m.Issues = issues
		var cmds []model.Cmd
		m, cmds = relay(t, m, st("11", "waiting_input", "which table?"))
		if len(cmds) != 0 || len(m.AgentAttention) != 1 || m.Notice != "" {
			t.Fatalf("Issues %v: cmds %v, raised %v, notice %q; want the record kept and nothing raised", issues, cmds, m.AgentAttention, m.Notice)
		}
	}
}

func TestARaiseAnsweredAfterItsClearIsClearedAsTheSenderKataWrote(t *testing.T) {
	m, _ := relay(t, attentionPane(), st("11", "waiting_input", "a"))
	m, cmds := relay(t, m, st("11", "working", ""))
	if want := []model.Cmd{clearOf("u1", 3, "a")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want the clear as the Pane's actor", cmds)
	}
	late := model.AgentAttentionWritten{UID: "u1", Raise: raise("u1", 3, "a"), From: "account"}
	want := clearOf("u1", 3, "a")
	want.From = "account"
	if _, cmds = model.Update(m, late); !reflect.DeepEqual(cmds, []model.Cmd{want}) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
	late.From = "dana"
	want.From = "dana"
	if _, cmds = model.Update(m, late); !reflect.DeepEqual(cmds, []model.Cmd{want}) {
		t.Fatalf("an answer naming the Pane's actor queued %v, want %v", cmds, want)
	}
	late.From = ""
	if _, cmds = model.Update(m, late); len(cmds) != 0 {
		t.Fatalf("an answer with no slot queued %v", cmds)
	}
}

func TestTheClearsOfARaiseTakeTheSenderKataWroteAndOtherwiseThePanesActor(t *testing.T) {
	m, _ := relay(t, attentionPane(), st("11", "waiting_input", "a"))
	if want := []model.Cmd{clearOf("u1", 3, "a")}; !reflect.DeepEqual(m.QuitAgentAttention(), want) {
		t.Fatalf("quit cmds %v, want a clear as the Pane's actor before kata's answer", m.QuitAgentAttention())
	}
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u1", From: "account"})
	want := clearOf("u1", 3, "a")
	want.From = "account"
	if got := m.QuitAgentAttention(); !reflect.DeepEqual(got, []model.Cmd{want}) {
		t.Fatalf("quit cmds %v, want %v", got, want)
	}
	if m, _ = relay(t, m, st("11", "waiting_input", "a"), st("12", "waiting_input", "b")); m.AgentAttention[0].From != "account" {
		t.Fatalf("a second raise forgot the sender: %+v", m.AgentAttention)
	}
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u1"})
	if m.AgentAttention[0].From != "account" {
		t.Fatalf("an answer without a slot erased the sender: %+v", m.AgentAttention)
	}
}

func TestAgentEnteringWaitingRaisesTheRequestOnce(t *testing.T) {
	m, cmds := relay(t, attentionPane(), st("11", "working", ""))
	if len(cmds) != 0 {
		t.Fatalf("a working agent raised %v", cmds)
	}
	m, cmds = relay(t, m, st("11", "waiting_input", "which table?"))
	if want := []model.Cmd{raise("u1", 3, "which table?")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
	if _, cmds = relay(t, m, st("11", "waiting_input", "which table?")); len(cmds) != 0 {
		t.Fatalf("an agent that kept waiting wrote again: %v", cmds)
	}
}

func TestAnotherPanesAgentRaisesNothingHere(t *testing.T) {
	m, cmds := relay(t, attentionPane(), st("21", "waiting_input", "mine? no"))
	if len(cmds) != 0 || len(m.AgentAttention) != 0 {
		t.Fatalf("cmds %v, raised %v", cmds, m.AgentAttention)
	}
}

func TestEveryNewlyWaitingAgentWritesItsOwnMessage(t *testing.T) {
	m, _ := relay(t, attentionPane(), st("11", "waiting_input", "first"))
	_, cmds := relay(t, m, st("11", "waiting_input", "first"), st("12", "waiting_input", "second"))
	if want := []model.Cmd{raise("u1", 3, "second")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
}

func TestRequestStaysWhileAnyMappedAgentOnTheIssueWaits(t *testing.T) {
	m, _ := relay(t, attentionPane(), st("11", "waiting_input", "a"), st("12", "waiting_input", "b"), st("21", "waiting_input", "c"))
	m, cmds := relay(t, m, st("11", "working", ""), st("12", "waiting_input", "b"), st("21", "waiting_input", "c"))
	if len(cmds) != 0 {
		t.Fatalf("cleared while two agents wait: %v", cmds)
	}
	m, cmds = relay(t, m, st("11", "working", ""), st("12", "exited", ""), st("21", "waiting_input", "c"))
	if len(attentionWrites(cmds)) != 0 {
		t.Fatalf("cleared while another Pane's agent waits: %v", cmds)
	}
	_, cmds = relay(t, m, st("11", "working", ""), st("12", "exited", ""), st("21", "working", ""))
	if want := []model.Cmd{clearOf("u1", 3, "b", "a", "c")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want the clear once no mapped agent on the Issue waits", cmds)
	}
}

func TestClearsOnlyTheIssueWhoseAgentsStoppedWaiting(t *testing.T) {
	m, _ := relay(t, attentionPane(), st("11", "waiting_input", "a"), st("13", "waiting_input", "b"))
	m, cmds := relay(t, m, st("11", "waiting_input", "a"), st("13", "working", ""))
	if want := []model.Cmd{clearOf("u2", 4, "b")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
	if want := []model.RaisedAttention{{UID: "u1", ProjectID: 3, Message: "a", Seen: []string{"a"}}}; !reflect.DeepEqual(m.AgentAttention, want) {
		t.Fatalf("raised %v, want %v", m.AgentAttention, want)
	}
}

func TestQuitClearsWhatThePaneRaisedUnlessAnotherPanesAgentWaits(t *testing.T) {
	m, _ := relay(t, attentionPane(), st("11", "waiting_input", "a"), st("13", "waiting_input", "b"))
	if want := []model.Cmd{clearOf("u1", 3, "a"), clearOf("u2", 4, "b")}; !reflect.DeepEqual(m.QuitAgentAttention(), want) {
		t.Fatalf("quit cmds %v, want %v", m.QuitAgentAttention(), want)
	}
	m, _ = relay(t, m, st("11", "waiting_input", "a"), st("13", "waiting_input", "b"), st("21", "waiting_input", "c"))
	if want := []model.Cmd{clearOf("u2", 4, "b")}; !reflect.DeepEqual(m.QuitAgentAttention(), want) {
		t.Fatalf("quit cmds %v, want only the Issue no other Pane's agent waits on", m.QuitAgentAttention())
	}
	if cmds := attentionPane().QuitAgentAttention(); len(cmds) != 0 {
		t.Fatalf("a Pane that raised nothing clears %v", cmds)
	}
}

func TestBlankMessageBecomesTheFixedText(t *testing.T) {
	for _, last := range []string{"", " \n\t"} {
		_, cmds := relay(t, attentionPane(), st("11", "waiting_input", last))
		if want := []model.Cmd{raise("u1", 3, "agent waiting for you")}; !reflect.DeepEqual(cmds, want) {
			t.Fatalf("%q: cmds %v, want %v", last, cmds, want)
		}
	}
}

func TestLongMessageIsCutAt1024BytesOnARuneBoundary(t *testing.T) {
	long := strings.Repeat("a", 1023) + "é" // the 2-byte rune straddles byte 1024
	_, cmds := relay(t, attentionPane(), st("11", "waiting_input", long))
	got := cmds[0].(model.RaiseAgentAttention).Message
	if got != strings.Repeat("a", 1023) {
		t.Fatalf("message of %d bytes, want the 1023 a's without half a rune", len(got))
	}
	exact := strings.Repeat("é", 512)
	_, cmds = relay(t, attentionPane(), st("11", "waiting_input", exact+"x"))
	if got := cmds[0].(model.RaiseAgentAttention).Message; got != exact {
		t.Fatalf("message of %d bytes, want 1024", len(got))
	}
}

func TestRefusedInboxAddressWritesNothing(t *testing.T) {
	m := attentionPane()
	m.InboxUser = strings.Repeat("x", 129)
	m, cmds := relay(t, m, st("11", "waiting_input", "a"))
	if len(cmds) != 0 || len(m.AgentAttention) != 0 || len(m.QuitAgentAttention()) != 0 {
		t.Fatalf("cmds %v, raised %v", cmds, m.AgentAttention)
	}
}

func TestEntryWithoutAProjectUsesTheModelsIssue(t *testing.T) {
	m := attentionPane()
	m.AgentMapping = []model.AgentEntry{{IssueUID: "u9", Block: "11", PaneBlock: "10"}}
	_, cmds := relay(t, m, st("11", "waiting_input", "a"))
	if len(cmds) != 0 {
		t.Fatalf("no Project known, yet wrote %v", cmds)
	}
	m.Issues = []model.Issue{{UID: "u9", ProjectID: 7}}
	_, cmds = relay(t, m, st("11", "waiting_input", "a"))
	if want := []model.Cmd{raise("u9", 7, "a")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
}

func TestAgentWaitingBeforeItsEntryIsMappedRaisesOneRequestWhenTheMappingArrives(t *testing.T) {
	pane := attentionPane()
	mapping := pane.AgentMapping
	pane.AgentMapping = nil
	m, cmds := relay(t, pane, st("11", "waiting_input", "which table?"))
	if len(cmds) != 0 {
		t.Fatalf("an unmapped agent raised %v", cmds)
	}
	m, cmds = model.Update(m, model.AgentsRefreshed{Agents: mapping})
	if want := []model.Cmd{raise("u1", 3, "which table?")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
	if _, cmds = relay(t, m, st("11", "waiting_input", "which table?")); len(cmds) != 0 {
		t.Fatalf("a second request: %v", cmds)
	}
	if _, cmds = model.Update(m, model.AgentsRefreshed{Agents: mapping}); len(cmds) != 0 {
		t.Fatalf("a reload raised again: %v", cmds)
	}
}

func TestAgentWaitingWhenItsEntryIsMappedFirstRaisesOneRequest(t *testing.T) {
	m, cmds := model.Update(attentionPane(), model.AgentsRefreshed{Agents: attentionPane().AgentMapping})
	if len(cmds) != 0 {
		t.Fatalf("no relay yet, yet %v", cmds)
	}
	m, cmds = relay(t, m, st("11", "waiting_input", "which table?"))
	if want := []model.Cmd{raise("u1", 3, "which table?")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
	if _, cmds = relay(t, m, st("11", "waiting_input", "which table?")); len(cmds) != 0 {
		t.Fatalf("a second request: %v", cmds)
	}
}

func TestAdoptedWaitingAgentRaisesARequestWhenThePaneAdoptsIt(t *testing.T) {
	m := attentionPane()
	m.AgentMapping = []model.AgentEntry{{IssueUID: "u1", ProjectID: 3, Block: "21", PaneBlock: "20"}}
	m, _ = relay(t, m, st("21", "waiting_input", "q?"))
	adopted := []model.AgentEntry{{IssueUID: "u1", ProjectID: 3, Block: "21", PaneBlock: "10"}}
	_, cmds := model.Update(m, model.AgentsPruned{Agents: adopted})
	if want := []model.Cmd{raise("u1", 3, "q?")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
}

func TestDroppingAWaitingAgentsEntryClearsItsRequestWithoutAnotherRelay(t *testing.T) {
	m, _ := relay(t, attentionPane(), st("13", "waiting_input", "b"))
	m, cmds := model.Update(m, model.AgentsRefreshed{Agents: attentionPane().AgentMapping[:3]})
	// The Issue is not in the Collection, so the gone agent's Issue status is read for the exit request.
	cmds = slices.DeleteFunc(cmds, func(c model.Cmd) bool { _, ok := c.(model.ReadAgentIssue); return ok })
	cmds = attentionWrites(cmds)
	if want := []model.Cmd{clearOf("u2", 4, "b")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
	if len(m.AgentAttention) != 0 {
		t.Fatalf("raised %v", m.AgentAttention)
	}
}

func TestTwoAgentsWaitingOnOneIssueInOneRelayRaiseOneRequest(t *testing.T) {
	m, cmds := relay(t, attentionPane(), st("11", "waiting_input", "a"), st("12", "waiting_input", "b"))
	if want := []model.Cmd{raise("u1", 3, "b")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want one raise carrying the recorded message", cmds)
	}
	if want := []model.RaisedAttention{{UID: "u1", ProjectID: 3, Message: "b", Seen: []string{"a", "b"}}}; !reflect.DeepEqual(m.AgentAttention, want) {
		t.Fatalf("raised %v, want %v", m.AgentAttention, want)
	}
}

func TestTheClearTakesTheMessageOfAnotherPanesAgentThatOverwroteTheRequest(t *testing.T) {
	m, _ := relay(t, attentionPane(), st("11", "waiting_input", "msgA"), st("21", "waiting_input", "msgB"))
	m, cmds := relay(t, m, st("21", "working", ""))
	if len(cmds) != 0 {
		t.Fatalf("an agent still waits, yet %v", cmds)
	}
	// The other Pane's agent was answered before this Pane re-read anything; the slot may hold either message.
	_, cmds = relay(t, m, st("11", "working", ""))
	if want := []model.Cmd{clearOf("u1", 3, "msgA", "msgB")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want the clear to accept both messages", cmds)
	}
}

func TestAdoptingAnAgentWritesNothingOverAnotherRequest(t *testing.T) {
	m, _ := relay(t, attentionPane(), st("11", "waiting_input", "msgA"), st("21", "waiting_input", "msgB"))
	adopted := append(slices.Clone(attentionPane().AgentMapping[:2]), model.AgentEntry{IssueUID: "u1", ProjectID: 3, Block: "21", PaneBlock: "10"})
	m, cmds := model.Update(m, model.AgentsPruned{Agents: adopted})
	if len(cmds) != 0 {
		t.Fatalf("cmds %v, want no write", cmds)
	}
	_, cmds = relay(t, m, st("11", "working", ""), st("21", "working", ""))
	if want := []model.Cmd{clearOf("u1", 3, "msgA", "msgB")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
}

func exitedPane(status string) model.Model {
	m := attentionPane()
	for i := range m.AgentMapping {
		m.AgentMapping[i].IssueRef = "kata-" + m.AgentMapping[i].IssueUID
	}
	m.Issues = []model.Issue{{UID: "u1", Status: status}, {UID: "u2", Status: "open"}}
	return m
}

func TestAgentExitingWithItsIssueOpenRaisesTheRequestOnce(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "working", ""))
	m, cmds := relay(t, m, st("11", "exited", ""))
	if want := []model.Cmd{raise("u1", 3, "agent exited without closing kata-u1")}; !reflect.DeepEqual(attentionWrites(cmds), want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
	if _, cmds = relay(t, m, st("11", "exited", "")); len(cmds) != 0 {
		t.Fatalf("a relay of the same state wrote again: %v", cmds)
	}
}

func TestARelayFromASecondWindowDoesNotRaiseTheExitRequestTwice(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "working", ""))
	m, _ = relay(t, m, st("11", "exited", ""))
	for range 2 {
		var cmds []model.Cmd
		if m, cmds = relay(t, m, st("11", "exited", ""), st("13", "working", "")); len(cmds) != 0 {
			t.Fatalf("cmds %v", cmds)
		}
	}
}

func TestARelayWithNoWordKeepsTheStateOfAnAgentUnlessItHadExited(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "waiting_input", ""))
	if m, cmds := relay(t, m, st("11", "", "")); len(cmds) != 0 || m.Agents.States[0].State != model.AgentWaitingInput {
		t.Fatalf("cmds %v, states %+v", cmds, m.Agents.States)
	}
	m, _ = relay(t, m, st("11", "exited", ""))
	// The agent is run again in its block, in a window that has no word of the new run.
	if m, _ = relay(t, m, st("11", "", "")); m.Agents.States[0].State != "" {
		t.Fatalf("states %+v", m.Agents.States)
	}
}

func TestAgentExitingWithItsIssueClosedRaisesNothing(t *testing.T) {
	m, _ := relay(t, exitedPane("closed"), st("11", "working", ""))
	if m, cmds := relay(t, m, st("11", "exited", "")); len(attentionWrites(cmds)) != 0 || len(m.AgentAttention) != 0 {
		t.Fatalf("cmds %v, raised %v", cmds, m.AgentAttention)
	}
}

func TestAnIdleAgentRaisesNoExitRequest(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "working", ""))
	if m, cmds := relay(t, m, st("11", "idle", "")); len(cmds) != 0 || len(m.AgentAttention) != 0 {
		t.Fatalf("cmds %v, raised %v", cmds, m.AgentAttention)
	}
}

func TestAnotherPanesExitedAgentRaisesNothingHere(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("21", "working", ""))
	if m, cmds := relay(t, m, st("21", "exited", "")); len(cmds) != 0 || len(m.AgentAttention) != 0 {
		t.Fatalf("cmds %v, raised %v", cmds, m.AgentAttention)
	}
}

func TestClosingTheIssueClearsTheExitRequest(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "exited", ""))
	if len(m.AgentAttention) != 1 {
		t.Fatalf("raised %v", m.AgentAttention)
	}
	m.Issues = []model.Issue{{UID: "u1", Status: "closed"}}
	m, cmds := model.Update(m, model.StreamEvent{})
	want := clearOf("u1", 3, "agent exited without closing kata-u1")
	if !hasCmd(cmds, want) || len(m.AgentAttention) != 0 {
		t.Fatalf("cmds %v, raised %v", cmds, m.AgentAttention)
	}
}

func TestANewlyWaitingAgentOnTheIssueReplacesTheExitRequest(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "exited", ""), st("12", "working", ""))
	m, cmds := relay(t, m, st("11", "exited", ""), st("12", "waiting_input", "which table?"))
	if want := []model.Cmd{raise("u1", 3, "which table?")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
	m, cmds = relay(t, m, st("11", "exited", ""), st("12", "working", ""))
	if want := []model.Cmd{raise("u1", 3, "agent exited without closing kata-u1")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("once the waiting agent works again: cmds %v, want %v", cmds, want)
	}
	if want := []string{"agent exited without closing kata-u1"}; len(m.AgentAttention) != 1 || m.AgentAttention[0].Message != want[0] {
		t.Fatalf("raised %v", m.AgentAttention)
	}
}

func TestAnExitOnAnIssueTheCollectionDoesNotListReadsItsStatusFirst(t *testing.T) {
	m := exitedPane("open")
	m.Issues = nil
	m, cmds := model.Update(m, model.AgentStatesMsg{States: []model.AgentState{st("11", "exited", "")}})
	if got := reads(cmds); len(got) != 1 || len(m.AgentAttention) != 0 {
		t.Fatalf("cmds %v, raised %v", cmds, m.AgentAttention)
	}
	m, cmds = model.Update(m, model.AgentIssueRead{UID: "u1", Status: "open"})
	if want := raise("u1", 3, "agent exited without closing kata-u1"); !hasCmd(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
}

func TestQuitClearsTheExitRequest(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "exited", ""))
	if want := []model.Cmd{clearOf("u1", 3, "agent exited without closing kata-u1")}; !reflect.DeepEqual(m.QuitAgentAttention(), want) {
		t.Fatalf("quit cmds %v, want %v", m.QuitAgentAttention(), want)
	}
}

func attentionWrites(cmds []model.Cmd) []model.Cmd {
	return slices.DeleteFunc(slices.Clone(cmds), func(c model.Cmd) bool {
		switch c.(type) {
		case model.RaiseAgentAttention, model.ClearAgentAttention:
			return false
		}
		return true
	})
}

func TestRaisedRequestNamesTheWaitingAgentAndItsClearIsUnchanged(t *testing.T) {
	m := attentionPane()
	m.AgentMapping[0].Teammate = "builder"
	m.AgentMapping[1].Teammate = "reviewer"
	m, cmds := relay(t, m, st("11", "waiting_input", "which table?"))
	want := raise("u1", 3, "which table?")
	want.Teammate = "builder"
	if !reflect.DeepEqual(cmds, []model.Cmd{want}) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
	// The other agent on the Issue waits next: its request names it, so the two read as two senders.
	m, cmds = relay(t, m, st("11", "waiting_input", "which table?"), st("12", "waiting_input", "which column?"))
	want = raise("u1", 3, "which column?")
	want.Teammate = "reviewer"
	if !reflect.DeepEqual(cmds, []model.Cmd{want}) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
	_, cmds = relay(t, m, st("11", "working", ""), st("12", "working", ""))
	if want := []model.Cmd{clearOf("u1", 3, "which column?", "which table?")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
}

// pruned feeds the answer of a refresh that no longer holds the entries of the given blocks.
func pruned(m model.Model, blocks ...string) (model.Model, []model.Cmd) {
	var left []model.AgentEntry
	for _, e := range m.AgentMapping {
		if !slices.Contains(blocks, e.Block) {
			left = append(left, e)
		}
	}
	m, cmds := model.Update(m, model.AgentsRefreshed{Agents: left})
	return m, slices.DeleteFunc(cmds, func(c model.Cmd) bool { _, ok := c.(model.RefreshAgents); return ok })
}

func TestAgentWhoseBlockIsGoneRaisesTheExitRequestOnce(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "working", ""))
	m, cmds := pruned(m, "11")
	if want := []model.Cmd{raise("u1", 3, "agent exited without closing kata-u1")}; !reflect.DeepEqual(attentionWrites(cmds), want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
	if _, cmds = pruned(m, "11"); len(attentionWrites(cmds)) != 0 {
		t.Fatalf("a second refresh wrote again: %v", cmds)
	}
}

func TestAgentWhoseBlockIsGoneWithItsIssueClosedRaisesNothing(t *testing.T) {
	m, _ := relay(t, exitedPane("closed"), st("11", "working", ""))
	if m, cmds := pruned(m, "11"); len(attentionWrites(cmds)) != 0 || len(m.AgentAttention) != 0 {
		t.Fatalf("cmds %v, raised %v", cmds, m.AgentAttention)
	}
}

func TestExitRequestSurvivesPruningTheEntryAndClearsWhenTheIssueCloses(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "exited", ""))
	m, cmds := pruned(m, "11")
	if len(cmds) != 0 || len(m.AgentAttention) != 1 {
		t.Fatalf("pruning the entry: cmds %v, raised %v", cmds, m.AgentAttention)
	}
	m, cmds = relay(t, m, st("13", "working", ""))
	if len(attentionWrites(cmds)) != 0 || len(m.AgentAttention) != 1 {
		t.Fatalf("a later relay: cmds %v, raised %v", cmds, m.AgentAttention)
	}
	m.Issues = []model.Issue{{UID: "u1", Status: "closed"}}
	m, cmds = model.Update(m, model.StreamEvent{})
	if want := clearOf("u1", 3, "agent exited without closing kata-u1"); !hasCmd(cmds, want) || len(m.AgentAttention) != 0 {
		t.Fatalf("cmds %v, raised %v", cmds, m.AgentAttention)
	}
}

func TestClosingTheIssueAnExitRequestHoldsOutsideTheCollectionIsFoundByReadingIt(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "exited", ""))
	m, _ = pruned(m, "11")
	m.Issues = nil
	m, cmds := model.Update(m, model.StreamEvent{})
	if got := reads(cmds); len(got) != 1 {
		t.Fatalf("cmds %v", cmds)
	}
	m, cmds = model.Update(m, model.AgentIssueRead{UID: "u1", Status: "closed"})
	if want := clearOf("u1", 3, "agent exited without closing kata-u1"); !hasCmd(cmds, want) || len(m.AgentAttention) != 0 {
		t.Fatalf("cmds %v, raised %v", cmds, m.AgentAttention)
	}
}

func TestANewlyWaitingAgentReplacesAnExitRequestWhoseEntryIsPruned(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "exited", ""), st("12", "working", ""))
	m, _ = pruned(m, "11")
	_, cmds := relay(t, m, st("12", "waiting_input", "which table?"))
	if want := []model.Cmd{raise("u1", 3, "which table?")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
}

func TestQuitClearsAnExitRequestWhoseEntryIsPruned(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "exited", ""))
	m, _ = pruned(m, "11")
	if want := []model.Cmd{clearOf("u1", 3, "agent exited without closing kata-u1")}; !reflect.DeepEqual(m.QuitAgentAttention(), want) {
		t.Fatalf("quit cmds %v, want %v", m.QuitAgentAttention(), want)
	}
}

func TestAFailedStatusReadOfAGoneAgentsIssueRaisesNothingAndIsNotRepeated(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "working", ""))
	m.Issues = nil
	m, cmds := pruned(m, "11")
	if got := reads(cmds); len(got) != 1 {
		t.Fatalf("cmds %v", cmds)
	}
	m, cmds = model.Update(m, model.AgentIssueRead{UID: "u1", Err: errors.New("daemon down")})
	if len(cmds) != 0 || len(m.AgentGone) != 0 || len(m.AgentAttention) != 0 {
		t.Fatalf("cmds %v, gone %v, raised %v", cmds, m.AgentGone, m.AgentAttention)
	}
	for _, msg := range []model.Msg{model.StreamEvent{}, model.SnapshotLoaded{}} {
		if m, cmds = model.Update(m, msg); len(reads(cmds)) != 0 {
			t.Fatalf("%T read again: %v", msg, cmds)
		}
	}
}

func TestAFailedStatusReadOfAnExitRequestsIssueIsNotRepeated(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "exited", ""))
	m, _ = pruned(m, "11")
	m.Issues = nil
	m, cmds := model.Update(m, model.StreamEvent{})
	if len(reads(cmds)) != 1 {
		t.Fatalf("cmds %v", cmds)
	}
	m, _ = model.Update(m, model.AgentIssueRead{UID: "u1", Err: errors.New("daemon down")})
	for _, msg := range []model.Msg{model.StreamEvent{}, model.SnapshotLoaded{}} {
		if m, cmds = model.Update(m, msg); len(reads(cmds)) != 0 {
			t.Fatalf("%T read again: %v", msg, cmds)
		}
	}
	if len(m.AgentAttention) != 1 {
		t.Fatalf("the request went: %v", m.AgentAttention)
	}
}

func TestARefreshThatReadTheFileBeforeAnAgentStartedDoesNotMarkItGone(t *testing.T) {
	m := exitedPane("open")
	started := model.AgentEntry{Block: "14", IssueUID: "u1", IssueRef: "kata-u1", PaneBlock: m.PaneBlock, ProjectID: 3}
	m, _ = model.Update(m, model.AgentStarted{Placement: model.AgentSplit, IssueRef: "kata-u1", Entry: started})
	before := len(m.AgentMapping)
	m, cmds := model.Update(m, model.AgentsRefreshed{Agents: m.AgentMapping[:before-1]})
	if len(attentionWrites(cmds)) != 0 || len(m.AgentGone) != 0 || len(m.AgentAttention) != 0 {
		t.Fatalf("cmds %v, gone %v, raised %v", cmds, m.AgentGone, m.AgentAttention)
	}
	if m.AgentMapping[len(m.AgentMapping)-1].Block != "14" {
		t.Fatalf("mapping %v", m.AgentMapping)
	}
}

func prunesAsked(t *testing.T, m model.Model) (model.Model, int64) {
	t.Helper()
	m, cmds := model.Update(m, model.Start{Workspace: "/repo"})
	for _, c := range cmds {
		if p, ok := c.(model.PruneAgents); ok {
			return m, p.Seq
		}
	}
	t.Fatalf("no PruneAgents asked: %v", cmds)
	return m, 0
}

func TestTwoRequestsInFlightBeforeAQuickStartMarkNothingGoneAndALaterOneDoes(t *testing.T) {
	m := exitedPane("open")
	m, first := prunesAsked(t, m)
	m, second := prunesAsked(t, m)
	started := model.AgentEntry{Block: "14", IssueUID: "u1", IssueRef: "kata-u1", PaneBlock: m.PaneBlock, ProjectID: 3}
	m, _ = model.Update(m, model.AgentStarted{Placement: model.AgentSplit, IssueRef: "kata-u1", Entry: started})
	without := slices.DeleteFunc(slices.Clone(m.AgentMapping), func(e model.AgentEntry) bool { return e.Block == "14" })
	// The answers arrive newest first; neither read the file after the start.
	for _, seq := range []int64{second, first} {
		m, _ = model.Update(m, model.AgentsRefreshed{Agents: without, Seq: seq})
		if len(m.AgentGone) != 0 || !slices.ContainsFunc(m.AgentMapping, func(e model.AgentEntry) bool { return e.Block == "14" }) {
			t.Fatalf("answer %d: gone %v, mapping %v", seq, m.AgentGone, m.AgentMapping)
		}
	}
	// A request asked after the start that lacks the entry: the agent really is gone.
	m, third := prunesAsked(t, m)
	m, _ = model.Update(m, model.AgentsRefreshed{Agents: without, Seq: third})
	if slices.ContainsFunc(m.AgentMapping, func(e model.AgentEntry) bool { return e.Block == "14" }) {
		t.Fatalf("later answer: gone %v, mapping %v", m.AgentGone, m.AgentMapping)
	}
}

// When the agent stops waiting the Pane clears its request. kata may apply the Pane's raise and clear in any order, so until it has
// answered every write the Pane sent on that request, a read can still show it: here the clear is answered before the raise,
// whose late answer sends the clear again. The last answer takes the row off the Page and asks a read.
func TestTheLastAnswerOnAnAgentRequestTakesItsRowOff(t *testing.T) {
	ours := model.AttentionRequest{IssueUID: "u2", ProjectName: "tk", ShortID: "b2", Group: model.AttentionRequestKind,
		Reasons: []model.AttentionReason{{Kind: model.AttentionRequestKind, Message: "which table?"}},
		Slot:    model.NotificationSlot{From: "dana", Teammate: "omp", Message: "which table?"}}
	other := model.AttentionRequest{IssueUID: "u9", ProjectName: "tk", ShortID: "c3", Group: model.AttentionRequestKind,
		Reasons: []model.AttentionReason{{Kind: model.AttentionRequestKind, Message: "please decide"}},
		Slot:    model.NotificationSlot{From: "sam", Message: "please decide"}}
	find := func(cmds []model.Cmd, kind string) model.Cmd {
		t.Helper()
		for _, c := range cmds {
			switch c.(type) {
			case model.LoadAttention:
				if kind == "load" {
					return c
				}
			case model.WaitAttention:
				if kind == "wait" {
					return c
				}
			}
		}
		t.Fatalf("no %s in %v", kind, cmds)
		return nil
	}
	m, raised := relay(t, attentionPane(), st("13", "waiting_input", "which table?"))
	m, cmds := model.Update(m, model.StreamOpened{Generation: m.StreamGeneration})
	m, _ = model.Update(m, model.AttentionLoaded{Request: find(cmds, "load").(model.LoadAttention).Request, Requests: []model.AttentionRequest{ours, other}})

	m, cmds = relay(t, m, st("13", "working", ""))
	if want := []model.Cmd{clearOf("u2", 4, "which table?")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want the clear", cmds)
	}
	// The clear is answered first; the raise has not landed yet, and a read then shows it.
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u2", Clear: true})
	m, cmds = model.Update(m, model.StreamEvent{Generation: m.StreamGeneration, ID: 1, Type: "issue.metadata_updated"})
	pause := find(cmds, "wait").(model.WaitAttention)
	m, _ = model.Update(m, model.AttentionLoaded{Request: find(cmds, "load").(model.LoadAttention).Request, Requests: []model.AttentionRequest{ours, other}})
	if !slices.ContainsFunc(m.Attention.Requests, func(r model.AttentionRequest) bool { return r.IssueUID == "u2" }) {
		t.Fatal("with the raise still out the read's request left the Page")
	}

	// The raise's answer comes after its record went: the Pane clears again.
	m, cmds = model.Update(m, model.AgentAttentionWritten{UID: "u2", Raise: raised[0].(model.RaiseAgentAttention), From: "dana"})
	if want := []model.Cmd{clearOf("u2", 4, "which table?")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("after the late raise answer cmds %v, want the clear again", cmds)
	}
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u2", Clear: true})
	if slices.ContainsFunc(m.Attention.Requests, func(r model.AttentionRequest) bool { return r.IssueUID == "u2" }) {
		t.Fatal("the request is still on the Page after kata answered every write on it")
	}
	_, cmds = model.Update(m, model.AttentionTick(pause))
	find(cmds, "load")
}

// answerReads answers every Attention read in cmds with requests and returns the model and the commands that followed.
func answerReads(m model.Model, cmds []model.Cmd, requests ...model.AttentionRequest) (model.Model, []model.Cmd) {
	var more []model.Cmd
	for _, c := range cmds {
		if load, ok := c.(model.LoadAttention); ok {
			var next []model.Cmd
			m, next = model.Update(m, model.AttentionLoaded{Request: load.Request, Requests: requests})
			more = append(more, next...)
		}
	}
	return m, more
}

func agentRequest(uid, words string) model.AttentionRequest {
	return model.AttentionRequest{IssueUID: uid, ProjectName: "tk", ShortID: uid, Group: model.AttentionRequestKind,
		Reasons: []model.AttentionReason{{Kind: model.AttentionRequestKind, Message: words}},
		Slot:    model.NotificationSlot{From: "dana", Teammate: "omp", Message: words}}
}

// Two agents waiting on one Issue in one relay send one raise, counted once: when it and the clear that follows are answered, the
// Issue has no write out, so quitting sends no clear for it.
func TestTwoAgentsWaitingInOneRelayCountOneRaise(t *testing.T) {
	m, cmds := relay(t, attentionPane(), st("11", "waiting_input", "a"), st("12", "waiting_input", "b"))
	if len(attentionWrites(cmds)) != 1 {
		t.Fatalf("cmds %v, want one raise", cmds)
	}
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u1", Raise: attentionWrites(cmds)[0].(model.RaiseAgentAttention), From: "dana"})
	m, _ = relay(t, m, st("11", "working", ""), st("12", "working", ""))
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u1", Clear: true})
	if quit := m.QuitAgentAttention(); slices.ContainsFunc(quit, func(c model.Cmd) bool { cl, ok := c.(model.ClearAgentAttention); return ok && cl.UID == "u1" }) {
		t.Fatalf("after every write was answered the quit sends %v, want no clear for the Issue", quit)
	}
}

// A raise answered while its agent still waits releases its Issue's writes, and the row stays on the Page: the record of the raise
// still holds its words.
func TestAnAnsweredRaiseWhoseAgentStillWaitsKeepsItsRow(t *testing.T) {
	m, cmds := relay(t, attentionPane(), st("13", "waiting_input", "which table?"))
	raise := attentionWrites(cmds)[0].(model.RaiseAgentAttention)
	m, cmds = model.Update(m, model.StreamOpened{Generation: m.StreamGeneration})
	m, _ = answerReads(m, cmds, agentRequest("u2", "which table?"))
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u2", Raise: raise, From: "dana"})
	if !slices.ContainsFunc(m.Attention.Requests, func(r model.AttentionRequest) bool { return r.IssueUID == "u2" }) {
		t.Fatal("the row of a raise still kept left the Page")
	}
}

// A read asked before the last of an Issue's writes was answered may show what kata held in between: the release drops its answer.
func TestTheReleaseDropsAReadAskedBeforeIt(t *testing.T) {
	m, cmds := relay(t, attentionPane(), st("13", "waiting_input", "which table?"))
	raise := attentionWrites(cmds)[0].(model.RaiseAgentAttention)
	m, cmds = model.Update(m, model.StreamOpened{Generation: m.StreamGeneration})
	m, _ = answerReads(m, cmds, agentRequest("u2", "which table?"))
	m, _ = relay(t, m, st("13", "working", ""))
	m, early := model.Update(m, model.StreamEvent{Generation: m.StreamGeneration, ID: 1, Type: "issue.metadata_updated"})
	// The raise is answered after its record went, which sends the clear again: three writes, all answered before the read.
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u2", Raise: raise, From: "dana"})
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u2", Clear: true})
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u2", Clear: true})
	m, _ = answerReads(m, early, agentRequest("u2", "which table?"))
	if slices.ContainsFunc(m.Attention.Requests, func(r model.AttentionRequest) bool { return r.IssueUID == "u2" }) {
		t.Fatal("the answer to a read asked before the release put the cleared request back on the Page")
	}
}

// An answer from a daemon the Pane has switched away from changes no count, sends no clear and asks no read.
func TestAnAgentAttentionAnswerFromAnOlderConnectionChangesNothing(t *testing.T) {
	m, cmds := relay(t, attentionPane(), st("11", "waiting_input", "a"))
	raised := attentionWrites(cmds)[0].(model.RaiseAgentAttention)
	m, _ = relay(t, m, st("11", "working", ""))
	m.Connection = 2
	m.Attention.Loaded = true
	m.Attention.Requests = []model.AttentionRequest{agentRequest("u1", "a")}

	for _, late := range []model.AgentAttentionWritten{
		{Connection: 1, UID: "u1", Raise: raised, From: "account"},
		{Connection: 1, UID: "u1", Clear: true},
		{Connection: 1, UID: "u1", Err: errors.New("down")},
	} {
		got, cmds := model.Update(m, late)
		if len(cmds) != 0 || got.Notice != m.Notice || len(got.Attention.Requests) != 1 {
			t.Fatalf("%+v: cmds %v, notice %q, rows %v; want nothing changed", late, cmds, got.Notice, got.Attention.Requests)
		}
	}
	// The same answer on the current connection still re-clears.
	if _, cmds := model.Update(m, model.AgentAttentionWritten{Connection: 2, UID: "u1", Raise: raised, From: "account"}); len(attentionWrites(cmds)) != 1 {
		t.Fatalf("a current answer queued %v, want the re-clear", cmds)
	}
}

// A raise still out when the Pane quits (its agent stopped and the clear went first) is cleared at quit too, with every word of
// the writes out, since kata may apply the raise after that clear.
func TestQuitClearsAnIssueWhoseRaiseIsStillOut(t *testing.T) {
	m, _ := relay(t, attentionPane(), st("13", "waiting_input", "which table?"))
	m, _ = relay(t, m, st("13", "working", ""))
	if len(m.AgentAttention) != 0 {
		t.Fatalf("record %v, want it gone with the agent", m.AgentAttention)
	}
	if want := []model.Cmd{clearOf("u2", 4, "which table?")}; !reflect.DeepEqual(m.QuitAgentAttention(), want) {
		t.Fatalf("quit cmds %v, want %v", m.QuitAgentAttention(), want)
	}
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u2"})
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u2", Clear: true})
	if got := m.QuitAgentAttention(); len(got) != 0 {
		t.Fatalf("after every write was answered quit cmds %v, want none", got)
	}
}

func TestAFailedExitRaiseIsRaisedAgainOnTheNextPass(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "working", ""))
	m, cmds := relay(t, m, st("11", "exited", ""))
	want := raise("u1", 3, "agent exited without closing kata-u1")
	if !hasCmd(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u1", Raise: want, Err: errors.New("refused")})
	if m, cmds = relay(t, m, st("11", "exited", "")); !hasCmd(cmds, want) {
		t.Fatalf("the next pass wrote %v, want the failed raise again", cmds)
	}
	// An answer that succeeded stays raised once.
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u1", Raise: want, From: "dana"})
	if _, cmds = relay(t, m, st("11", "exited", "")); len(attentionWrites(cmds)) != 0 {
		t.Fatalf("after a successful answer the pass wrote %v", cmds)
	}
}

func loads(cmds []model.Cmd) int {
	n := 0
	for _, c := range cmds {
		if _, ok := c.(model.LoadAttention); ok {
			n++
		}
	}
	return n
}

// Two Issues' writes released while an Attention read is out (a relay flapping between windows) cost one more read, asked once the
// read out answers, and the answer of the read out is dropped.
func TestReleasesWhileAnAttentionReadIsOutCostOneMoreRead(t *testing.T) {
	m, cmds := relay(t, attentionPane(), st("13", "waiting_input", "a"), st("11", "waiting_input", "b"))
	writes := attentionWrites(cmds)
	if len(writes) != 2 {
		t.Fatalf("cmds %v, want two raises", cmds)
	}
	m, opened := model.Update(m, model.StreamOpened{Generation: m.StreamGeneration})
	if loads(opened) != 1 {
		t.Fatalf("opening the stream asked %v, want one read", opened)
	}
	asked := 0
	for _, w := range writes {
		var more []model.Cmd
		m, more = model.Update(m, model.AgentAttentionWritten{UID: w.(model.RaiseAgentAttention).UID, Raise: w.(model.RaiseAgentAttention), From: "dana"})
		asked += loads(more)
	}
	if asked != 0 {
		t.Fatalf("the releases asked %d reads while one was out, want none", asked)
	}
	m, more := answerReads(m, opened, agentRequest("u2", "a"))
	if loads(more) != 1 {
		t.Fatalf("the read out answered with %v, want one more read", more)
	}
	if slices.ContainsFunc(m.Attention.Requests, func(r model.AttentionRequest) bool { return r.IssueUID == "u2" }) {
		t.Fatal("the answer of the read asked before the releases was applied")
	}
}

func failExitRaise(t *testing.T, m model.Model, cmds []model.Cmd) model.Model {
	t.Helper()
	want := raise("u1", 3, "agent exited without closing kata-u1")
	if !hasCmd(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u1", Raise: want, Err: errors.New("refused")})
	return m
}

// A failed exit raise is written again from its record, whether its agent's entry went with AgentGone or was pruned later.
func TestAFailedExitRaiseOfAnAgentWhoseBlockWentIsRaisedAgainOnTheNextPass(t *testing.T) {
	m, _ := relay(t, exitedPane("open"), st("11", "working", ""))
	m, cmds := pruned(m, "11")
	m = failExitRaise(t, m, cmds)
	if _, cmds = pruned(m, "11"); !hasCmd(cmds, raise("u1", 3, "agent exited without closing kata-u1")) {
		t.Fatalf("the next pass wrote %v, want the failed raise again", cmds)
	}
}

func TestAFailedExitRaiseWhoseEntryWasPrunedIsRaisedAgainOnTheNextPass(t *testing.T) {
	m, cmds := relay(t, exitedPane("open"), st("11", "exited", ""))
	m = failExitRaise(t, m, cmds)
	m, cmds = pruned(m, "11")
	m = failExitRaise(t, m, cmds) // the retry fails too, and now no entry of the agent is left anywhere
	if _, cmds = relay(t, m, st("13", "working", "")); !hasCmd(cmds, raise("u1", 3, "agent exited without closing kata-u1")) {
		t.Fatalf("the next pass wrote %v, want the failed raise again", cmds)
	}
}

// A refusal that does not pass is written three more times, noticed once, and then left.
func TestAFailedExitRaiseIsRetriedThreeTimesAndNoticedOnce(t *testing.T) {
	m, cmds := relay(t, exitedPane("open"), st("11", "exited", ""))
	for attempt := 1; attempt <= 4; attempt++ {
		m.Notice = ""
		m = failExitRaise(t, m, cmds)
		if (m.Notice != "") != (attempt == 1) {
			t.Fatalf("failure %d: notice %q, want one on the first failure only", attempt, m.Notice)
		}
		m, cmds = relay(t, m, st("11", "exited", ""))
		if sent := len(attentionWrites(cmds)); (sent == 1) != (attempt < 4) || sent > 1 {
			t.Fatalf("after failure %d the next pass wrote %v", attempt, cmds)
		}
	}
	if _, cmds = relay(t, m, st("11", "exited", "")); len(attentionWrites(cmds)) != 0 {
		t.Fatalf("a later pass wrote %v", cmds)
	}
}

// kata writes the credential's account as the sender of every request: a raise of another Issue answered tells the quit clear of one
// whose own raise is still out whose request it is to take.
func TestQuitClearsARequestWhoseRaiseIsOutAsTheSenderAnotherRaiseAnswered(t *testing.T) {
	m, cmds := relay(t, attentionPane(), st("13", "waiting_input", "a"), st("11", "waiting_input", "b"))
	for _, w := range attentionWrites(cmds) {
		if r := w.(model.RaiseAgentAttention); r.UID == "u1" {
			m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u1", Raise: r, From: "account"})
		}
	}
	m, _ = relay(t, m, st("13", "working", ""), st("11", "waiting_input", "b"))
	want := clearOf("u2", 4, "a")
	want.From = "account"
	if !hasCmd(m.QuitAgentAttention(), want) {
		t.Fatalf("quit cmds %v, want %v", m.QuitAgentAttention(), want)
	}
}

// An older raise still out may land after the record's: the quit clear of its Issue takes that raise's words too.
func TestQuitClearTakesTheWordsOfAnOlderRaiseStillOut(t *testing.T) {
	m, _ := relay(t, attentionPane(), st("11", "waiting_input", "A"))
	m, _ = relay(t, m, st("11", "working", ""))
	m, _ = relay(t, m, st("12", "waiting_input", "B"))
	want := clearOf("u1", 3, "B", "A")
	if got := m.QuitAgentAttention(); !hasCmd(got, want) {
		t.Fatalf("quit cmds %v, want %v", got, want)
	}
}

// Every exit raise failed, so kata still holds the agent's waiting request: when the waiting raise, still out through the
// retries, is answered at last, its row stays on the Attention Page.
func TestAWaitingRaiseAnsweredAfterSpentExitRetriesKeepsItsRow(t *testing.T) {
	m, cmds := relay(t, exitedPane("open"), st("11", "waiting_input", "which table?"), st("12", "working", ""))
	waiting := cmds[0].(model.RaiseAgentAttention)
	m, cmds = relay(t, m, st("11", "exited", ""), st("12", "working", ""))
	for attempt := 1; attempt <= 4; attempt++ {
		m = failExitRaise(t, m, cmds)
		m, cmds = relay(t, m, st("11", "exited", ""), st("12", "working", ""))
	}
	if len(attentionWrites(cmds)) != 0 {
		t.Fatalf("after the fourth failure the pass wrote %v", cmds)
	}
	m.Attention = model.AttentionState{Loaded: true, Requests: []model.AttentionRequest{agentRequest("u1", "which table?")}}
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u1", Raise: waiting, From: "dana"})
	if !slices.ContainsFunc(m.Attention.Requests, func(r model.AttentionRequest) bool { return r.IssueUID == "u1" }) {
		t.Fatal("the waiting request kata still holds left the Page")
	}
}

// An exit request whose retries are spent stops raising, while the quit clear still carries the waiting words it replaced; the
// exit of another agent on the Issue is raised afresh.
func TestSpentExitRetriesKeepTheQuitClearAndAnotherExitRaisesAgain(t *testing.T) {
	m, cmds := relay(t, exitedPane("open"), st("11", "waiting_input", "which table?"), st("12", "working", ""))
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u1", Raise: cmds[0].(model.RaiseAgentAttention), From: "dana"})
	m, cmds = relay(t, m, st("11", "exited", ""), st("12", "working", ""))
	for attempt := 1; attempt <= 4; attempt++ {
		m = failExitRaise(t, m, cmds)
		m, cmds = relay(t, m, st("11", "exited", ""), st("12", "working", ""))
	}
	if len(attentionWrites(cmds)) != 0 {
		t.Fatalf("after the fourth failure the pass wrote %v", cmds)
	}
	if want := clearOf("u1", 3, "agent exited without closing kata-u1", "which table?"); !hasCmd(m.QuitAgentAttention(), want) {
		t.Fatalf("quit cmds %v, want %v", m.QuitAgentAttention(), want)
	}
	_, cmds = relay(t, m, st("11", "exited", ""), st("12", "exited", ""))
	if !hasCmd(cmds, raise("u1", 3, "agent exited without closing kata-u1")) {
		t.Fatalf("a later exit wrote %v, want a raise", cmds)
	}
}

// A failed exit raise is not retried on another daemon, whose Issues the statuses it was raised for no longer describe.
func TestAFailedExitRaiseIsNotRetriedAfterADaemonSwitch(t *testing.T) {
	m, cmds := relay(t, exitedPane("open"), st("11", "exited", ""))
	m = failExitRaise(t, m, cmds)
	m, ask := switchDaemon(t, m)
	m, _ = model.Update(m, model.DaemonSwitched{Request: ask.Request, Name: "other"})
	if _, cmds = relay(t, m, st("11", "exited", "")); len(attentionWrites(cmds)) != 0 {
		t.Fatalf("after the switch the pass wrote %v", cmds)
	}
}

// A write the Gateway never sent (the Pane switched daemons meanwhile) is answered without a notice or a failure mark on the
// exit raise.
func TestAWriteNeverSentIsNoFailure(t *testing.T) {
	m, cmds := relay(t, exitedPane("open"), st("11", "exited", ""))
	want := raise("u1", 3, "agent exited without closing kata-u1")
	if !hasCmd(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u1", Raise: want, Err: errors.New("not sent"), NotSent: true})
	if m.Notice != "" {
		t.Fatalf("a write never sent raised the notice %q", m.Notice)
	}
	if _, cmds = relay(t, m, st("11", "exited", "")); len(attentionWrites(cmds)) != 0 {
		t.Fatalf("a write never sent marked the raise failed: the next pass wrote %v", cmds)
	}
}

// The last write answered as never sent costs no Attention read, where an answered one does.
func TestANotSentWriteAsksNoAttentionRead(t *testing.T) {
	for _, notSent := range []bool{false, true} {
		m, cmds := relay(t, attentionPane(), st("11", "waiting_input", "a"))
		writes := attentionWrites(cmds)
		if len(writes) != 1 {
			t.Fatalf("cmds %v, want one raise", cmds)
		}
		_, got := model.Update(m, model.AgentAttentionWritten{UID: "u1", Raise: writes[0].(model.RaiseAgentAttention), NotSent: notSent})
		if want := map[bool]int{false: 1, true: 0}[notSent]; loads(got) != want {
			t.Errorf("notSent=%v: the answer asked %v, want %d read(s)", notSent, got, want)
		}
	}
}
