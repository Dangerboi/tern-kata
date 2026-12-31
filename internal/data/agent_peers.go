package data

import (
	"context"
	"path/filepath"

	"github.com/Dangerboi/tern-kata/internal/guardedfile"
	"github.com/Dangerboi/tern-kata/internal/model"
)

// AgentStatesFile is the latest relay of agent states in tern-kata's state folder, beside agents.json: a Pane writes it, and
// `tern-kata agents` (which runs without a Pane, so hears no relay) reads it.
const AgentStatesFile = "agent-states.json"

type agentStatesDoc struct {
	States []agentStateRecord `json:"states"`
}

type agentStateRecord struct {
	Block string               `json:"block"`
	State model.AgentStateWord `json:"state"`
}

// saveAgentStates merges the relay's states into agent-states.json by block. Another Pane's window may see agent blocks this
// one's does not, so blocks the relay does not list keep the state the file has for them while agents.json still maps them; the
// file stays bounded by that. The read-merge-write runs under guardedfile.Update, so Panes writing at once lose nothing and a
// reader never sees a half-written file.
func (g *Gateway) saveAgentStates(cmd model.SaveAgentStates) model.AgentStatesSaved {
	file, err := g.agentsFile()
	if err != nil {
		return model.AgentStatesSaved{Err: err}
	}
	entries, err := ReadAgents(file)
	if err != nil {
		return model.AgentStatesSaved{Err: err}
	}
	mapped := make(map[string]bool, len(entries))
	for _, e := range entries {
		mapped[e.Block] = true
	}
	path := filepath.Join(filepath.Dir(file), AgentStatesFile)
	err = updateJSONDoc(path, func(token guardedfile.Token) (agentStatesDoc, error) {
		doc := agentStatesDoc{States: make([]agentStateRecord, 0, len(cmd.States))}
		listed := make(map[string]bool, len(cmd.States))
		for _, s := range cmd.States {
			listed[s.Block] = true
			doc.States = append(doc.States, agentStateRecord{Block: s.Block, State: s.State})
		}
		// A file that does not read is replaced, not kept.
		old, _ := jsonDoc[agentStatesDoc](path, token)
		for _, r := range old.States {
			if !listed[r.Block] && mapped[r.Block] {
				doc.States = append(doc.States, r)
			}
		}
		return doc, nil
	})
	return model.AgentStatesSaved{Err: err}
}

// ReadRunningAgents is what `tern-kata agents` and `tern-kata message` work from: the agents of agents.json that the latest
// relay has not shown exited, each with its state. With no relay file every agent reads with no state.
func (g *Gateway) ReadRunningAgents() ([]model.IssueAgent, error) {
	entries, states, err := g.readAgentsAndStates(context.Background())
	if err != nil {
		return nil, err
	}
	return model.RunningAgents(entries, states), nil
}

// ReadAllAgents is every entry of agents.json with its state, the ones the latest relay shows exited too: `tern-kata stop` and
// `worktree remove` need them, `agents` and `message` do not.
func (g *Gateway) ReadAllAgents() ([]model.IssueAgent, error) {
	entries, states, err := g.readAgentsAndStates(context.Background())
	if err != nil {
		return nil, err
	}
	return model.AllAgents(entries, states), nil
}

func (g *Gateway) readAgentsAndStates(ctx context.Context) ([]model.AgentEntry, []model.AgentState, error) {
	file, err := g.agentsFile()
	if err != nil {
		return nil, nil, err
	}
	entries, err := ReadAgents(file)
	if err != nil {
		return nil, nil, err
	}
	states, err := g.agentStates(ctx, file, entries)
	return entries, states, err
}

func readAgentStates(path string) ([]model.AgentState, error) {
	doc, err := readJSONDoc[agentStatesDoc](path)
	if err != nil {
		return nil, err
	}
	states := make([]model.AgentState, len(doc.States))
	for i, r := range doc.States {
		states[i] = model.AgentState{Block: r.Block, State: r.State}
	}
	return states, nil
}
