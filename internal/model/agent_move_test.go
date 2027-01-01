package model_test

import (
	"slices"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// A Pane that read the entry before its agent was run in another shell.
func TestAPaneFollowsAnAgentRunInAnotherShell(t *testing.T) {
	const command = "tern-kata agent -- omp @/s/agent-prompts/prompt-10-1.md"
	before := model.AgentEntry{IssueUID: "u1", ProjectID: 3, Block: "11", PaneBlock: "10", Address: "dana/omp-11", Background: true,
		PromptFile: "/s/agent-prompts/prompt-10-1.md"}
	after := before
	after.Block, after.Address, after.Background, after.MovedFrom = "44", "dana/omp-44", false, "11"
	old := model.AgentState{Block: "11", State: model.AgentExited, Command: command}
	there := func(state model.AgentStateWord) model.AgentState {
		return model.AgentState{Block: "44", State: state, Command: command}
	}
	aboutTheMoved := func(cmds []model.Cmd) {
		t.Helper()
		for _, c := range cmds {
			switch c := c.(type) {
			case model.ClearAgentAddress:
				if c.Block == "44" || c.Address == "dana/omp-44" {
					t.Errorf("cleared %+v", c)
				}
			case model.RaiseAgentAttention:
				t.Errorf("raised %+v", c)
			}
		}
	}

	quiet := model.Model{Actor: "dana", Workspace: "/w", PaneBlock: "10", AgentMapping: []model.AgentEntry{before}}
	// The Pane heard no end of the old block, as after a second move out of a shell.
	quiet, _ = relayed(quiet, model.AgentState{Block: "11", State: model.AgentWorking, Command: command})
	_, said := model.Update(quiet, model.AgentsRefreshed{Agents: []model.AgentEntry{after}})
	for _, c := range said {
		switch c.(type) {
		case model.ClearAgentAddress, model.RaiseAgentAttention:
			t.Errorf("the entry that moved was taken for gone: %+v", c)
		}
	}

	m := model.Model{Actor: "dana", Workspace: "/w", PaneBlock: "10", AgentMapping: []model.AgentEntry{before}}
	m, _ = relayed(m, old)
	// The other shell's run is listed under the entry's block: the Pane reads agents.json again.
	m, cmds := relayed(m, old, there(model.AgentWorking))
	i := slices.IndexFunc(cmds, func(c model.Cmd) bool { _, ok := c.(model.RefreshAgents); return ok })
	if i < 0 {
		t.Fatalf("no read of agents.json: %v", cmds)
	}
	// The entry left its block, which is not a block that went: no exit is said of it.
	m, cmds = model.Update(m, model.AgentsRefreshed{Agents: []model.AgentEntry{after}, Seq: cmds[i].(model.RefreshAgents).Seq})
	aboutTheMoved(cmds)
	for _, c := range cmds {
		if c, ok := c.(model.ClearAgentAddress); ok {
			t.Errorf("cleared %+v", c)
		}
	}
	// Suspended or quit there, only the old block's exit is relayed.
	m, cmds = relayed(m, old, there(model.AgentIdle))
	aboutTheMoved(cmds)
	m, cmds = relayed(m, old)
	aboutTheMoved(cmds)
	if state := m.IssueAgents("u1")[0].State; state == model.AgentExited {
		t.Errorf("the moved agent reads exited")
	}
}

// A Pane whose last word of the shell the agent quit in is idle, and one that did not start the agent.
func TestAPaneReadsAgentsAgainOnceForEachOtherPaneAnAgentLivesIn(t *testing.T) {
	const prompt = "/s/agent-prompts/prompt-10-1.md"
	entry := model.AgentEntry{IssueUID: "u1", ProjectID: 3, Block: "44", PaneBlock: "10", PromptFile: prompt, MovedFrom: "11"}
	in := func(pane string) model.AgentState {
		return model.AgentState{Block: pane, State: model.AgentIdle, Command: "tern-kata agent -- omp @" + prompt}
	}
	reads := func(cmds []model.Cmd) (got []model.RefreshAgents) {
		for _, c := range cmds {
			if c, ok := c.(model.RefreshAgents); ok {
				got = append(got, c)
			}
		}
		return got
	}
	m := model.Model{Actor: "dana", Workspace: "/w", PaneBlock: "90", AgentMapping: []model.AgentEntry{entry}}
	m, _ = relayed(m, in("44"))
	read := func(m model.Model, entry model.AgentEntry, seq int64) model.Model {
		m, _ = model.Update(m, model.AgentsRefreshed{Agents: []model.AgentEntry{entry}, Seq: seq})
		return m
	}
	// Moved to 55, back to 44, and to 55 again: each is read, though 55 was looked for before.
	for _, pane := range []string{"55", "44", "55"} {
		var cmds []model.Cmd
		m, cmds = relayed(m, in(pane))
		asked := reads(cmds)
		if len(asked) != 1 {
			t.Fatalf("run in %s: %v", pane, cmds)
		}
		// The file still has the entry where it was, as for a second window's own pane number: that is not asked again.
		m = read(m, m.AgentMapping[0], asked[0].Seq)
		if _, again := relayed(m, in(pane)); len(reads(again)) != 0 {
			t.Errorf("asked again for %s: %v", pane, again)
		}
		moved := m.AgentMapping[0]
		moved.Block = pane
		m = read(m, moved, asked[0].Seq+1)
	}
}

// The agent's start block is where its entry is again: that block's exit is this run's, whatever the window numbers it.
func TestTheExitOfTheEntrysBlockCountsAfterAReturn(t *testing.T) {
	const command = "tern-kata agent -- omp @/s/agent-prompts/prompt-10-1.md"
	m := model.Model{Actor: "dana", Workspace: "/w", PaneBlock: "10", AgentMapping: []model.AgentEntry{
		{IssueUID: "u1", ProjectID: 3, Block: "11", PaneBlock: "10", PromptFile: "/s/agent-prompts/prompt-10-1.md"}}}
	m, _ = relayed(m, model.AgentState{Block: "1052771002302467", State: model.AgentExited, Command: command})
	if state := m.IssueAgents("u1")[0].State; state != model.AgentExited {
		t.Errorf("reads %q", state)
	}
}

// Another agent's line run in a shell replaces the entry that had it.
func TestAnAgentThatReplacedAnotherInItsBlock(t *testing.T) {
	const old, next = "/s/agent-prompts/prompt-10-1.md", "/s/agent-prompts/prompt-10-2.md"
	before := model.AgentEntry{IssueUID: "u1", ProjectID: 3, IssueRef: "demo#a", Block: "44", PaneBlock: "10", PromptFile: old, Address: "dana/omp-44"}
	after := model.AgentEntry{IssueUID: "u2", ProjectID: 3, Block: "44", PaneBlock: "10", PromptFile: next, MovedFrom: "11"}
	m := model.Model{Actor: "dana", Workspace: "/w", PaneBlock: "10", AgentMapping: []model.AgentEntry{before}}
	m, _ = relayed(m, model.AgentState{Block: "44", State: model.AgentEnded, Command: "tern-kata agent -- codex @" + old})
	m, cmds := model.Update(m, model.AgentsRefreshed{Agents: []model.AgentEntry{after}})
	// The replaced agent went, as one whose block closed: what is left at its address is cleared.
	if !slices.ContainsFunc(cmds, func(c model.Cmd) bool { x, ok := c.(model.ClearAgentAddress); return ok && x.UID == "u1" }) {
		t.Errorf("the replaced agent did not go: %v", cmds)
	}
	if state := m.IssueAgents("u2")[0].State; state != "" {
		t.Errorf("the new agent shows the old one's %q", state)
	}
}

// Another Issue's agent has the lead's block: the Crunch card says the lead is gone.
func TestAnotherIssuesAgentInTheLeadsBlockIsNotTheLead(t *testing.T) {
	run := model.CrunchRun{IssueUID: "run", State: model.CrunchRunning, LeadBlock: "44"}
	for uid, gone := range map[string]bool{"run": false, "other": true} {
		m, _ := model.Update(model.Model{PaneBlock: "10"}, model.AgentsPruned{Agents: []model.AgentEntry{{IssueUID: uid, Block: "44"}}})
		m, _ = relayed(m)
		if got := m.CrunchLeadGone(run); got != gone {
			t.Errorf("an agent on %s: gone %v", uid, got)
		}
	}
}

// The same relay again asks nothing; the agent's state changing in that pane does, as when the entry was not written yet.
func TestAPaneReadsAgentsAgainWhenTheOtherPaneChanges(t *testing.T) {
	const prompt = "/s/agent-prompts/prompt-10-1.md"
	entry := model.AgentEntry{IssueUID: "u1", ProjectID: 3, Block: "31", PaneBlock: "10", PromptFile: prompt}
	in := func(pane string, state model.AgentStateWord) model.AgentState {
		return model.AgentState{Block: pane, State: state, Command: "tern-kata agent -- omp @" + prompt}
	}
	m := model.Model{Actor: "dana", Workspace: "/w", PaneBlock: "90", AgentMapping: []model.AgentEntry{entry}}
	asks := func(states ...model.AgentState) bool {
		var cmds []model.Cmd
		m, cmds = relayed(m, states...)
		i := slices.IndexFunc(cmds, func(c model.Cmd) bool { _, ok := c.(model.RefreshAgents); return ok })
		if i >= 0 {
			m, _ = model.Update(m, model.AgentsRefreshed{Agents: []model.AgentEntry{entry}, Seq: cmds[i].(model.RefreshAgents).Seq})
		}
		return i >= 0
	}
	at := in("31", model.AgentIdle)
	if !asks(at, in("55", "")) || asks(at, in("55", "")) {
		t.Fatal("a refused copy is read for once")
	}
	// A window that numbers panes as the entry does relays the agent in its block alone, and the other window again after it.
	if asks(at) || asks(in("55", "")) {
		t.Error("two windows in turn are read for at every relay")
	}
	if !asks(at, in("55", model.AgentWorking)) {
		t.Error("a change in the other pane is not read for")
	}
	// The copy quits and the agent with it; the line is then run in the same pane again.
	asks(model.AgentState{Block: "31", State: model.AgentExited, Command: at.Command})
	if !asks(in("55", model.AgentWorking)) {
		t.Error("the pane an earlier copy ran in is not read for")
	}
}

// Every answer that brings a new mapping forgets what was kept of the blocks it changed.
func TestACloseOrStopAnswerForgetsAsARefreshDoes(t *testing.T) {
	const old, next = "/s/agent-prompts/prompt-10-1.md", "/s/agent-prompts/prompt-10-2.md"
	before := model.AgentEntry{IssueUID: "u1", Block: "44", PaneBlock: "10", PromptFile: old}
	after := []model.AgentEntry{{IssueUID: "u2", Block: "44", PaneBlock: "10", PromptFile: next}}
	for name, msg := range map[string]model.Msg{"close": model.AgentClosed{Block: "9", Agents: after, Kept: true}, "stop": model.AgentStopped{Block: "9", Agents: after}} {
		m := model.Model{Actor: "dana", Workspace: "/w", PaneBlock: "10", AgentMapping: []model.AgentEntry{before}}
		m, _ = relayed(m, model.AgentState{Block: "44", State: model.AgentEnded, Command: "tern-kata agent -- codex @" + old})
		m, _ = model.Update(m, msg)
		if state := m.IssueAgents("u2")[0].State; state != "" {
			t.Errorf("%s: the new agent shows the old one's %q", name, state)
		}
	}
}

// The address or record a replaced agent had may be the one the agent now in its block has.
func TestAPaneClearsNothingThatAMappedAgentHas(t *testing.T) {
	const old, next = "/s/agent-prompts/prompt-10-1.md", "/s/agent-prompts/prompt-10-2.md"
	before := model.AgentEntry{IssueUID: "u1", ProjectID: 3, Block: "44", PaneBlock: "10", PromptFile: old, Address: "dana/omp-44"}
	for name, after := range map[string]model.AgentEntry{
		"the same address":    {IssueUID: "u2", ProjectID: 3, Block: "44", PaneBlock: "10", PromptFile: next, Address: "dana/omp-44"},
		"the same record key": {IssueUID: "u1", ProjectID: 3, Block: "44", PaneBlock: "10", PromptFile: next, Address: "dana/codex-44"},
	} {
		m := model.Model{Actor: "dana", Workspace: "/w", PaneBlock: "10", AgentMapping: []model.AgentEntry{before}}
		_, cmds := model.Update(m, model.AgentsRefreshed{Agents: []model.AgentEntry{after}})
		for _, c := range cmds {
			if c, ok := c.(model.ClearAgentAddress); ok {
				t.Errorf("%s: cleared %+v", name, c)
			}
		}
	}
}
