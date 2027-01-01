package model

import "slices"

type AgentStateWord string

const (
	AgentIdle         AgentStateWord = "idle"
	AgentWorking      AgentStateWord = "working"
	AgentWaitingInput AgentStateWord = "waiting_input"
	AgentExited       AgentStateWord = "exited"
	// AgentEnded is an agent typed into a shell whose line ended with an error or a signal. The window reads that off the shell,
	// and the agent may run again in a way it cannot see, so it is shown as exited (Shown) and a wrap-up sweep counts it as
	// finished, but nothing is cleared, closed or refused for it: only AgentExited, the word of a block's own program, does that.
	AgentEnded AgentStateWord = "ended"
)

// AgentSeen says whether a relayed agent's tab is in the hidden session: a window half that does not say (an older one, or one
// that could not tell) leaves it unknown, which never changes anything.
type AgentSeen uint8

const (
	SeenUnknown AgentSeen = iota
	SeenHidden
	SeenShown
)

// AgentState is one agent block as the window half relays it: Block is the block id as decimal text, State is
// Tern's word for it (idle, working, waiting_input, exited) and LastMessage the agent's last assistant text, or for an omp agent waiting for you what it waits on (its pending ask question, else its last message; "" when it has none), which the window half takes from its transcript. Command is the agent
// block's command line ("" when Tern gives none): a window on another machine numbers panes differently from the session host, so
// the command, which names the agent's prompt file, is how the Pane finds the agent's entry. Once matched, Block is the entry's block.
// Hidden says whether the agent's tab is in the hidden session "kata agents".
type AgentState struct {
	Block       string
	State       AgentStateWord
	LastMessage string
	Command     string
	Hidden      AgentSeen
}

// Shown is the word a state is shown as: a guessed end reads as an exit.
func (s AgentStateWord) Shown() AgentStateWord {
	if s == AgentEnded {
		return AgentExited
	}
	return s
}

// liveness ranks what two panes of one relay say of one agent: a block's exit, then the guessed end of the shell that ran it
// again, then a living word.
func (s AgentStateWord) liveness() int {
	switch s {
	case AgentExited:
		return 0
	case AgentEnded:
		return 1
	}
	return 2
}

// AgentStatesMsg carries one window half's latest list of the agent blocks it sees in the session, kata Panes included. Several
// windows attach to the session and each relays its own list, so one relay is never the whole truth.
type AgentStatesMsg struct {
	States []AgentState
}

func (AgentStatesMsg) msg() {}

// AgentChange is a state a relay changed: Block went from From to To. From is "" for a block no relay had listed before.
type AgentChange struct {
	Block    string
	From, To AgentStateWord
}

// AgentStatesRelay merges the relayed lists by block. Received says a relay has arrived (an empty list is "no agents", no relay
// at all is "no state yet"). States holds the last known state of each block any relay listed, and a relay leaves the blocks it
// does not list as they were. Listed are the blocks the latest relay listed, and Changes the real transitions that relay caused:
// a second window reporting a state the first one already reported changes nothing. States stays bounded: a block that is
// neither mapped nor in the latest relay is dropped. A relayed state "" is a window with no word of a living agent: it keeps
// the last state, unless that was exited, which the agent run again is not.
type AgentStatesRelay struct {
	Received bool
	States   []AgentState
	Listed   []string
	Changes  []AgentChange

	// inFlight says a RefreshAgents is out; again says a relay arrived meanwhile that wants one, with the suspects it named.
	inFlight bool
	again    bool
	suspects []string
	// asked holds the prompt files whose unknown agent already made a re-read, so each asks once.
	asked []string
	// flagging holds the blocks whose open flag is being written; placing those with an OpenAgent or SendAgentBack out.
	flagging []string
	placing  []string
	// recheck holds the blocks of this Pane's agents that no entry calls background and whose user answered them: when agents.json
	// is read again, one that another Pane has since sent to the background goes back at once.
	recheck []string
	// elsewhere is where the last relays showed an agent alive in another pane than its entry's block, by prompt file, pane
	// and state, so that only a change of it has agents.json read again.
	elsewhere []string
}

func (r AgentStatesRelay) apply(msg AgentStatesMsg, mapped func(block string) bool) AgentStatesRelay {
	next := slices.Clone(r.States)
	r.Received = true
	r.Listed = make([]string, 0, len(msg.States))
	r.Changes = nil
	for _, s := range msg.States {
		r.Listed = append(r.Listed, s.Block)
		i := slices.IndexFunc(next, func(o AgentState) bool { return o.Block == s.Block })
		switch {
		case i < 0:
			next = append(next, s)
			r.Changes = append(r.Changes, AgentChange{Block: s.Block, To: s.State})
		default:
			// No word keeps the last state, unless that was an end: the agent run again has not exited. A guess does not replace the
			// block's own exit.
			if s.State == "" && next[i].State != AgentExited && next[i].State != AgentEnded ||
				s.State == AgentEnded && next[i].State == AgentExited {
				s.State = next[i].State
			}
			if next[i].State != s.State {
				r.Changes = append(r.Changes, AgentChange{Block: s.Block, From: next[i].State, To: s.State})
			}
			next[i] = s
		}
	}
	r.States = next
	return r.trimmed(mapped)
}

func (r AgentStatesRelay) trimmed(mapped func(block string) bool) AgentStatesRelay {
	r.States = slices.DeleteFunc(slices.Clone(r.States), func(s AgentState) bool {
		return !mapped(s.Block) && !slices.Contains(r.Listed, s.Block)
	})
	return r
}

func (r AgentStatesRelay) listedStates() []AgentState {
	return slices.DeleteFunc(slices.Clone(r.States), func(s AgentState) bool { return !slices.Contains(r.Listed, s.Block) })
}

func (r AgentStatesRelay) entered(block string, state AgentStateWord) bool {
	return slices.ContainsFunc(r.Changes, func(c AgentChange) bool { return c.Block == block && c.To == state })
}

func (r AgentStatesRelay) enteredFinished(block string) bool {
	return r.entered(block, AgentIdle) || r.entered(block, AgentExited)
}

func (r AgentStatesRelay) seenShown(block string) bool {
	return slices.ContainsFunc(r.States, func(s AgentState) bool { return s.Block == block && s.Hidden == SeenShown })
}

func (r AgentStatesRelay) answered(block string) bool {
	return slices.ContainsFunc(r.Changes, func(c AgentChange) bool {
		return c.Block == block && c.From == AgentWaitingInput && c.To == AgentWorking
	})
}
