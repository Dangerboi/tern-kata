package model_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// addressPane is exitedPane with an Agent address on every agent: dana/omp-<block>.
func addressPane() model.Model {
	m := exitedPane("open")
	for i := range m.AgentMapping {
		m.AgentMapping[i].Address = "dana/omp-" + m.AgentMapping[i].Block
	}
	return m
}

func addressClears(cmds []model.Cmd) []model.Cmd {
	return slices.DeleteFunc(slices.Clone(cmds), func(c model.Cmd) bool { _, ok := c.(model.ClearAgentAddress); return !ok })
}

// The exit removed the record: run again in its block it is published at once, and its next exit clears anew.
func TestAnExitedAgentRunAgainIsPublishedAgain(t *testing.T) {
	published := func(cmds []model.Cmd) (blocks []string) {
		for _, c := range cmds {
			if p, ok := c.(model.PublishAgentRecord); ok {
				blocks = append(blocks, p.Entry.Block)
			}
		}
		return blocks
	}
	m, _ := relay(t, addressPane(), st("11", "working", ""))
	m, _ = relay(t, m, st("11", "exited", ""))
	// The run again reaches the Pane before the clear is answered: the record would be removed after it.
	m, cmds := relay(t, m, st("11", "", ""))
	if got := published(cmds); got != nil {
		t.Fatalf("published %v while the clear was out", got)
	}
	// The answer itself publishes: no further relay may come.
	m, cmds = model.Update(m, model.AgentAddressCleared{UID: "u1", Block: "11"})
	if got := published(cmds); !slices.Equal(got, []string{"11"}) {
		t.Fatalf("published %v, want the agent run again", got)
	}
	entry := m.AgentMapping[slices.IndexFunc(m.AgentMapping, func(e model.AgentEntry) bool { return e.Block == "11" })]
	// A write kata refused is asked again at the next sweep.
	m, _ = model.Update(m, model.AgentRecordPublished{Entry: entry, Err: errors.New("daemon down")})
	m, cmds = relay(t, m, st("11", "working", ""))
	if got := published(cmds); !slices.Equal(got, []string{"11"}) {
		t.Fatalf("published %v after a failure", got)
	}
	m, cmds = relay(t, m, st("11", "working", ""))
	if got := published(cmds); got != nil {
		t.Fatalf("published twice: %v", got)
	}
	// It exits while the write is out: the clear follows the answer, so the write cannot land after it.
	m, cmds = relay(t, m, st("11", "exited", ""))
	if got := addressClears(cmds); len(got) != 0 {
		t.Fatalf("cleared %v while the write was out", got)
	}
	_, cmds = model.Update(m, model.AgentRecordPublished{Entry: entry})
	if got, want := addressClears(cmds), []model.Cmd{clearAddress("u1", 3, "11", "dana/omp-11")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("a second exit cleared %v", got)
	}
}

// An end guessed from a shell pane is shown and nothing more; the block's own exit clears and refuses, and a living or really
// exited entry of the same prompt file wins over the guess.
func TestAGuessedEndClearsNothingAndRefusesNoMessage(t *testing.T) {
	m, _ := relay(t, addressPane(), st("11", "working", ""))
	m, cmds := relay(t, m, st("11", "ended", ""))
	if got := addressClears(cmds); len(got) != 0 {
		t.Fatalf("a guess cleared %v", got)
	}
	for _, c := range attentionWrites(cmds) {
		if _, raised := c.(model.RaiseAgentAttention); raised {
			t.Fatalf("a guess raised %v", c)
		}
	}
	rows := m.IssueAgents("u1")
	if len(rows) == 0 || model.AgentStateLabel(rows[0].State) != "exited" || model.AgentCardStateWords(rows[0].State) != "exited" {
		t.Fatalf("shown as %+v", rows)
	}
	if !slices.ContainsFunc(model.RunningAgents(m.AgentMapping, m.Agents.States), func(a model.IssueAgent) bool { return a.Block == "11" }) {
		t.Fatal("`message` does not find an agent that only looks exited")
	}
	sending := m
	sending.AgentMessage = model.AgentMessageState{Open: true, Sending: true, IssueUID: "u1", Agent: "omp", Address: "dana/omp-11"}
	if sent, _ := model.Update(sending, model.AgentMessageSent{UID: "u1"}); !strings.HasSuffix(sent.Notice, model.LooksExitedNote) {
		t.Errorf("the sender reads %q", sent.Notice)
	}
	// No word is a run again, which has not exited.
	again, _ := relay(t, m, st("11", "", ""))
	if got := again.IssueAgents("u1")[0].State; got != "" {
		t.Fatalf("run again reads %q", got)
	}
	// In one relay, the shell's guess beside the dead block it first ran in, and a living word beside that exit.
	for _, c := range []struct {
		states []model.AgentState
		want   model.AgentStateWord
	}{
		{[]model.AgentState{st("11", "exited", ""), st("11", "ended", "")}, model.AgentEnded},
		{[]model.AgentState{st("11", "ended", ""), st("11", "exited", "")}, model.AgentEnded},
		{[]model.AgentState{st("11", "working", ""), st("11", "exited", "")}, model.AgentWorking},
	} {
		got, _ := relay(t, m, c.states...)
		if state := got.IssueAgents("u1")[0].State; state != c.want {
			t.Errorf("%v reads %q, want %q", c.states, state, c.want)
		}
	}
	m, cmds = relay(t, m, st("11", "exited", ""))
	if got := addressClears(cmds); len(got) != 1 {
		t.Fatalf("the block's own exit cleared %v", got)
	}
	// The guess does not take back the block's own exit.
	m, _ = relay(t, m, st("11", "ended", ""))
	if got := m.IssueAgents("u1")[0].State; got != model.AgentExited {
		t.Fatalf("reads %q after a guess", got)
	}
}

// The dead start block's exit is an earlier run's while another pane has the agent: nothing is cleared for the shell that
// runs it again, also once that is guessed to have ended. With no other pane the block's exit counts.
func TestADeadStartBlockClearsNothingWhileAShellHasTheAgent(t *testing.T) {
	m, _ := relay(t, addressPane(), st("11", "working", ""))
	m, cmds := relay(t, m, st("11", "exited", ""), st("11", "ended", ""))
	if got := addressClears(cmds); len(got) != 0 {
		t.Fatalf("cleared %v", got)
	}
	m, cmds = relay(t, m, st("11", "exited", ""))
	if got, want := addressClears(cmds), []model.Cmd{clearAddress("u1", 3, "11", "dana/omp-11")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("its own block's exit cleared %v", got)
	}
	if slices.ContainsFunc(model.RunningAgents(m.AgentMapping, m.Agents.States), func(a model.IssueAgent) bool { return a.Block == "11" }) {
		t.Error("`message` still finds it")
	}
}

func clearAddress(uid string, project int64, block, address string) model.ClearAgentAddress {
	return model.ClearAgentAddress{Workspace: "/w", ProjectID: project, UID: uid, Actor: "dana", Block: block, Address: address}
}

func TestAnAgentThatExitsHasWhatIsLeftAtItsAddressClearedOnce(t *testing.T) {
	m, cmds := relay(t, addressPane(), st("11", "working", ""), st("21", "working", ""))
	if got := addressClears(cmds); len(got) != 0 {
		t.Fatalf("working agents cleared %v", got)
	}
	m, cmds = relay(t, m, st("11", "exited", ""), st("21", "exited", ""))
	if got, want := addressClears(cmds), []model.Cmd{clearAddress("u1", 3, "11", "dana/omp-11")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("clears %v, want this Pane's exited agent only", got)
	}
	if got, want := attentionWrites(cmds), []model.Cmd{raise("u1", 3, "agent exited without closing kata-u1")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("attention writes %v, want %v", got, want)
	}
	m, cmds = relay(t, m, st("11", "exited", ""), st("21", "exited", ""))
	if got := addressClears(cmds); len(got) != 0 {
		t.Fatalf("a second relay of the same exit cleared again: %v", got)
	}
	if _, cmds = pruned(m, "11"); len(addressClears(cmds)) != 0 {
		t.Fatalf("the block of a cleared agent going cleared again: %v", cmds)
	}
}

func TestAnAgentWhoseBlockIsGoneHasItsAddressCleared(t *testing.T) {
	m, _ := relay(t, addressPane(), st("11", "working", ""), st("13", "working", ""))
	m.AgentMapping[3].Address = "" // an agent that is not omp has no address to clear, only a record to remove
	m, cmds := pruned(m, "11", "13")
	if got, want := addressClears(cmds), []model.Cmd{clearAddress("u1", 3, "11", "dana/omp-11"), clearAddress("u2", 4, "13", "")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("clears %v, want %v", got, want)
	}
	if _, cmds = model.Update(m, model.StreamEvent{}); len(addressClears(cmds)) != 0 {
		t.Fatalf("the next pass cleared again: %v", cmds)
	}
}

func TestAFailedClearIsAskedAgainAndASuccessfulOneIsNot(t *testing.T) {
	m, _ := relay(t, addressPane(), st("11", "working", ""))
	m, cmds := relay(t, m, st("11", "exited", ""))
	if len(addressClears(cmds)) != 1 {
		t.Fatalf("clears %v, want one", cmds)
	}
	if _, cmds = model.Update(m, model.StreamEvent{}); len(addressClears(cmds)) != 0 {
		t.Fatalf("asked again while the first is unanswered: %v", cmds)
	}
	m, _ = model.Update(m, model.AgentAddressCleared{UID: "u1", Block: "11", Err: errors.New("daemon down")})
	m, cmds = model.Update(m, model.StreamEvent{})
	if got, want := addressClears(cmds), []model.Cmd{clearAddress("u1", 3, "11", "dana/omp-11")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after a failure clears %v, want %v", got, want)
	}
	m, _ = model.Update(m, model.AgentAddressCleared{UID: "u1", Block: "11"})
	if _, cmds = model.Update(m, model.StreamEvent{}); len(addressClears(cmds)) != 0 {
		t.Fatalf("asked again after a success: %v", cmds)
	}
}

func TestAFinishedBackgroundAgentThatIsEndedHasItsAddressCleared(t *testing.T) {
	entry := finishedEntry("5", "a")
	entry.Address = "dana/omp-5"
	m := closePane([]model.Issue{closed("a")}, entry)
	m.Actor = "dana"
	m, cmds := relayed(m, model.AgentState{Block: "5", State: "idle"})
	if len(closes(cmds)) != 1 {
		t.Fatalf("cmds %#v, want the close", cmds)
	}
	_, cmds = model.Update(m, model.AgentClosed{Block: "5"})
	if got, want := addressClears(cmds), []model.Cmd{clearAddress("a", 3, "5", "dana/omp-5")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("clears %v, want %v", got, want)
	}
}

// A daemon that verifies actors records the credential's account as the actor of every write, and the agent's extension delivers a
// live slot only when that actor is its from.
func TestAMessageIsSentAsTheAccountOfADaemonThatVerifiesActors(t *testing.T) {
	for name, tc := range map[string]struct {
		verified bool
		account  string
		want     string
	}{
		"verified, with an account":       {true, "dana", "dana"},
		"verified, without an account":    {true, "", "dangerboi"},
		"an account that is not verified": {false, "dana", "dangerboi"},
	} {
		m := addressPane()
		m.Actor, m.VerifiedSenders, m.Daemon = "dangerboi", tc.verified, model.Daemon{Account: tc.account}
		if got := m.MessageActor(); got != tc.want {
			t.Errorf("%s: sender %q, want %q", name, got, tc.want)
		}
	}
}
