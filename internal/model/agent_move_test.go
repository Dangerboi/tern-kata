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
	after.Block, after.Address, after.Background, after.Moved = "44", "dana/omp-44", false, true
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
