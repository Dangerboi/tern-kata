package model

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Dangerboi/tern-kata/internal/program"
)

// What the Agent card shows of each omp agent besides its relayed state comes from the agent's session file: its model, the tool
// calls so far, the tool it is running now and the cost so far. The Pane reads a bounded tail of the file while the card is open.

const AgentSessionEvery = 2 * time.Second

// AgentSessionAsk names one agent whose session is to be read: its block, the prompt file the session path file sits beside, its
// program (left out for omp) and the session id its start chose. Asked about are omp agents and those whose program shows a waiting question or
// reports a provider error.
type AgentSessionAsk struct {
	Block      string
	PromptFile string
	Program    program.Program
	SessionID  string
}

type ReadAgentSessions struct {
	Request int64
	Agents  []AgentSessionAsk
}

func (ReadAgentSessions) cmd() {}

// WaitAgentSessions is the pause of AgentSessionEvery between two reads of an open Agent card. It reads nothing; its answer
// AgentSessionTick lets the model decide whether the card still wants a read. Request is the number of the loop it belongs to.
type WaitAgentSessions struct{ Request int64 }

func (WaitAgentSessions) cmd() {}

type AgentSessionTick struct{ Request int64 }

func (AgentSessionTick) msg() {}

// AgentSessionFacts is what one agent's session file says. Reason is why it says nothing ("" when it does); a muted line the card
// shows in place of the facts.
type AgentSessionFacts struct {
	Block  string
	Reason string
	Model  string
	// ToolCalls is the number of tool calls in the tail read; CurrentTool the tool of the last call with no result after it.
	ToolCalls   int
	CurrentTool string
	// Cost is the sum of the assistant messages' usage.cost.total in the tail read; HasCost is false when none reported it.
	Cost    float64
	HasCost bool
	// Partial says the file was longer than the tail read, so ToolCalls and Cost count only what the tail held.
	Partial bool
	// Approval names the tool call waiting on the user's approval, with the first line of its command or its path, for the Agent
	// card; ApprovalAsk names it by its tool alone, which is all kata gets. Both are "" when none waits.
	Approval    string
	ApprovalAsk string
	// Program is set for an agent that is not omp, which has no session summary: only the three below.
	Program program.Program
	// Question is what the waiting agent asks, ProviderError the refusal it stopped on and Note what else its program says.
	Question      string
	ProviderError string
	Note          string
}

type AgentSessionsRead struct {
	Request  int64
	Sessions []AgentSessionFacts
}

func (AgentSessionsRead) msg() {}

// agentSessionState is what the Agent card knows of the agents' sessions. It outlives the card so that an answer to a read the
// card asked for before it closed is told from the current one.
type agentSessionState struct {
	reads Latest
	// looping says a read is out or scheduled, so its answer will ask the next; a refresh of the mapping starts the loop only
	// when it is false.
	looping  bool
	Sessions []AgentSessionFacts
}

func (m Model) AgentSessionFor(block string) (AgentSessionFacts, bool) {
	i := slices.IndexFunc(m.AgentSessions.Sessions, func(s AgentSessionFacts) bool { return s.Block == block })
	if i < 0 {
		return AgentSessionFacts{}, false
	}
	return m.AgentSessions.Sessions[i], true
}

// askAgentSessions reads the sessions of the Agent card's agents now; it supersedes any read or pause out, and asks for
// nothing when no agent has anything to say.
func askAgentSessions(m Model) (Model, []Cmd) {
	var asks []AgentSessionAsk
	for _, a := range m.AgentCardRows() {
		// omp's facts come from its session file, so this asks for omp by name; the others answer for their abilities.
		abilities := a.Runs().Abilities()
		if a.Runs() == program.Omp || abilities.Has(program.ShowsQuestion) || abilities.Has(program.ReportsProviderError) {
			ask := AgentSessionAsk{Block: a.Block, PromptFile: a.PromptFile}
			if a.Runs() != program.Omp {
				ask.Program, ask.SessionID = a.Runs(), a.SessionID
			}
			asks = append(asks, ask)
		}
	}
	if len(asks) == 0 {
		m.AgentSessions.looping = false
		return m, nil
	}
	m.AgentSessions.looping = true
	return m, []Cmd{ReadAgentSessions{Request: m.AgentSessions.reads.Ask(), Agents: asks}}
}

// restartAgentSessions starts the read loop of an open Agent card when the mapping brought it an omp agent and no read is out
// or scheduled; with a loop running, or no omp agent listed, it changes nothing.
func restartAgentSessions(m Model, cmds []Cmd) (Model, []Cmd) {
	if !m.AgentCard.Open || m.AgentSessions.looping {
		return m, cmds
	}
	m, reads := askAgentSessions(m)
	return m, append(cmds, reads...)
}

// agentSessionsRead keeps the newest answer and, while the card is open, waits for the next read. A card closed meanwhile waits
// for nothing: the reads stop with it.
func agentSessionsRead(m Model, msg AgentSessionsRead) (Model, []Cmd) {
	if !m.AgentSessions.reads.IsCurrent(msg.Request) {
		return m, nil
	}
	if !m.AgentCard.Open {
		m.AgentSessions.looping = false
		return m, nil
	}
	m.AgentSessions.Sessions = slices.Clone(msg.Sessions)
	return m, []Cmd{WaitAgentSessions{Request: msg.Request}}
}

// agentSessionTick asks the next read when the pause ended while the card is open and the pause belongs to the current loop; a
// card closed meanwhile ends the loop and reads nothing. The answer of a superseded pause is dropped.
func agentSessionTick(m Model, msg AgentSessionTick) (Model, []Cmd) {
	if !m.AgentSessions.reads.IsCurrent(msg.Request) {
		return m, nil
	}
	if !m.AgentCard.Open {
		m.AgentSessions.looping = false
		return m, nil
	}
	return askAgentSessions(m)
}

// agentLastLineMax bounds the last message's first line so a long one never widens the card.
const agentLastLineMax = 100

// AgentLastLine is the first non-blank line of the agent's last message as the relay gave it, "" when it has none.
func (m Model) AgentLastLine(block string) string {
	for _, s := range m.Agents.States {
		if s.Block != block {
			continue
		}
		for line := range strings.SplitSeq(s.LastMessage, "\n") {
			if line = oneLine(line); line != "" {
				return truncateRunes(line, agentLastLineMax)
			}
		}
	}
	return ""
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// sessionSummary is "model · N tool calls · running bash · $0.34". A tail that cut the file marks the count "at least" and the cost approximate.
func sessionSummary(s AgentSessionFacts) string {
	parts := make([]string, 0, 4)
	if s.Model != "" {
		parts = append(parts, s.Model)
	} else {
		parts = append(parts, "model unknown")
	}
	calls := "no tool calls"
	switch {
	case s.ToolCalls == 1:
		calls = "1 tool call"
	case s.ToolCalls > 1:
		calls = strconv.Itoa(s.ToolCalls) + " tool calls"
	}
	if s.Partial && s.ToolCalls > 0 {
		calls = "at least " + calls
	}
	parts = append(parts, calls)
	if s.CurrentTool != "" {
		parts = append(parts, "running "+s.CurrentTool)
	} else {
		parts = append(parts, "no tool running")
	}
	if s.HasCost {
		cost := fmt.Sprintf("$%.2f", s.Cost)
		if s.Partial {
			cost = "~" + cost
		}
		parts = append(parts, cost)
	}
	return strings.Join(parts, " · ")
}
