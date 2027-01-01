package model

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

type AgentTone string

const (
	AgentTonePending AgentTone = "pending"
	AgentToneWarning AgentTone = "warning"
	AgentToneMuted   AgentTone = "muted"
)

// IssueAgent is an agent the Agent mapping holds for an Issue, with the state the last relay gave its block. State is "" when
// no relay has listed the block (no relay yet, no plugin, or the block is not an agent block yet).
type IssueAgent struct {
	AgentEntry
	State AgentStateWord
	// Unread is the first line of the message the Issue's metadata holds at the agent's address, which the agent has not cleared;
	// "" when the slot is empty, does not read as a request, or the agent has exited.
	Unread string
	// Host and HostID are the display name and the Host id of the host of an agent another host published (an Agent record);
	// both are "" for an agent this host started.
	Host, HostID string
}

func pressing(state AgentStateWord) int {
	switch state.Shown() {
	case AgentWaitingInput:
		return 0
	case AgentWorking:
		return 1
	case AgentIdle:
		return 2
	case AgentExited:
		return 3
	}
	return 4
}

func (m Model) IssueAgents(issueUID string) []IssueAgent {
	var agents []IssueAgent
	for _, entry := range m.AgentMapping {
		if entry.IssueUID == issueUID {
			agents = append(agents, agentWithState(entry, m.Agents.States))
		}
	}
	if issue := m.issueByUID(issueUID); issue != nil {
		markUnread(agents, issue)
	}
	return agents
}

func markUnread(agents []IssueAgent, issue *Issue) {
	for i := range agents {
		if agents[i].State != AgentExited {
			agents[i].Unread = unreadMessage(issue.Metadata, agents[i].Address)
		}
	}
}

func agentWithState(entry AgentEntry, states []AgentState) IssueAgent {
	agent := IssueAgent{AgentEntry: entry}
	for _, s := range states {
		if s.Block == entry.Block {
			agent.State = s.State
			break
		}
	}
	return agent
}

func AgentStateWords(state AgentStateWord) (string, AgentTone) {
	switch state.Shown() {
	case AgentWaitingInput:
		return AgentWaitingMessage, AgentToneWarning
	case AgentWorking:
		return "agent working", AgentTonePending
	case AgentIdle:
		return "agent idle", AgentToneMuted
	case AgentExited:
		return "agent exited", AgentToneMuted
	}
	return "agent", AgentToneMuted
}

// AgentStateLabel is the state alone, for a label that already says "Agent": no "agent" prefix. A state no relay gave reads as unknown.
func AgentStateLabel(state AgentStateWord) string {
	switch state.Shown() {
	case AgentWaitingInput:
		return "waiting for you"
	case AgentWorking:
		return "working"
	case AgentIdle:
		return "idle"
	case AgentExited:
		return "exited"
	}
	return "state unknown"
}

const UnreadMessageWords = "message unread"

// unreadMessage is the first line of the message the metadata holds at address as a request, "" when the address is empty, holds
// nothing, or holds something that does not read as one (kata reads a slot without a sender or message as no request, and a reply
// notice is not a message to act on). The metadata is what the Pane already loaded, so no read is made.
func unreadMessage(metadata map[string]any, address string) string {
	if address == "" {
		return ""
	}
	slot, _ := metadata[NotificationKey(address)].(map[string]any)
	from, _ := slot["from"].(string)
	message, _ := slot["message"].(string)
	if kind, _ := slot["kind"].(string); kind != "" || strings.TrimSpace(from) == "" {
		return ""
	}
	return firstLine(message)
}

// AgentBadge is what the Agent badge says about an Issue's agents and the one agent a click on it focuses.
type AgentBadge struct {
	// Text is the badge in a row or card, which has no label: "agent working". Word is the state alone for the detail's Agent row.
	Text, Word string
	Tone       AgentTone
	Block      string
	// Unread says some agent of the Issue has a message the Issue's metadata still holds; the view draws it as a second badge.
	Unread bool
	// Daemon is "on daemon home" when the agent the badge names was started on another daemon than the Pane's; "" otherwise.
	Daemon string
}

// ChooseAgent is the agent a badge names: the most pressing state (waiting, working, idle, exited, none), the newest start on a tie.
func ChooseAgent(agents []IssueAgent) (IssueAgent, bool) {
	if len(agents) == 0 {
		return IssueAgent{}, false
	}
	best := agents[0]
	for _, a := range agents[1:] {
		rank, bestRank := pressing(a.State), pressing(best.State)
		if rank < bestRank || rank == bestRank && !a.StartedAt.Before(best.StartedAt) {
			best = a
		}
	}
	return best, true
}

// AgentBadgeFor is the Agent badge of an Issue: the chosen agent's state, plus " · N" for N > 1 mapped agents. ok is false
// when no agent is mapped to the Issue; a closed Issue keeps its badge.
func (m Model) AgentBadgeFor(issueUID string) (AgentBadge, bool) {
	agents := m.IssueAgents(issueUID)
	badge, ok := badgeOf(agents, m.RemoteAgents(issueUID))
	if best, local := ChooseAgent(agents); ok && local {
		badge.Daemon = m.AgentDaemonLine(best.AgentEntry)
	}
	return badge, ok
}

// badgeOf is the badge of an Issue's local and remote agents: the state word comes from the local ones, the count includes the
// remote ones, and an Issue with only remote agents says where they run. Its Block is "" then, for no local block can be focused.
func badgeOf(agents []IssueAgent, remote []RemoteAgent) (AgentBadge, bool) {
	best, ok := ChooseAgent(agents)
	if !ok && len(remote) == 0 {
		return AgentBadge{}, false
	}
	badge := AgentBadge{Tone: AgentToneMuted}
	countless := false // "agents on N hosts" already counts
	if ok {
		badge.Block = best.Block
		badge.Text, badge.Tone = AgentStateWords(best.State)
		badge.Word = AgentStateLabel(best.State)
	} else {
		badge.Text = RemoteBadgeWords(remote)
		badge.Word = strings.TrimPrefix(badge.Text, "agent ")
		countless = strings.HasPrefix(badge.Text, "agents on")
	}
	if n := len(agents) + len(remote); n > 1 && !countless {
		badge.Text += fmt.Sprintf(" · %d", n)
		if !countless {
			badge.Word += fmt.Sprintf(" · %d", n)
		}
	}
	if slices.ContainsFunc(agents, func(a IssueAgent) bool { return a.Unread != "" }) || slices.ContainsFunc(remote, func(r RemoteAgent) bool { return r.Unread != "" }) {
		badge.Unread = true
	}
	return badge, true
}

// AgentBadgeIndex answers AgentBadgeFor for many Issues: each Issue's agents, with their relayed states, gathered in one pass,
// so a row costs a lookup rather than a scan of the Agent mapping and the relayed states.
type AgentBadgeIndex struct {
	agents map[string][]IssueAgent
	remote map[string][]RemoteAgent
}

func (m Model) AgentBadges() AgentBadgeIndex {
	states := make(map[string]AgentStateWord, len(m.Agents.States))
	for _, s := range m.Agents.States {
		if _, seen := states[s.Block]; !seen {
			states[s.Block] = s.State
		}
	}
	agents := make(map[string][]IssueAgent)
	for _, entry := range m.AgentMapping {
		agents[entry.IssueUID] = append(agents[entry.IssueUID], IssueAgent{AgentEntry: entry, State: states[entry.Block]})
	}
	remote := make(map[string][]RemoteAgent)
	index := func(issue *Issue, shown bool) {
		markUnread(agents[issue.UID], issue)
		if r := remoteAgentsIn(issue.Metadata, m.HostID); len(r) > 0 {
			remote[issue.UID] = r
		} else if shown {
			delete(remote, issue.UID)
		}
	}
	for i := range m.Issues {
		index(&m.Issues[i], false)
	}
	if shown := m.shownIssue(); shown != nil {
		index(shown, true)
	}
	return AgentBadgeIndex{agents: agents, remote: remote}
}

func (x AgentBadgeIndex) For(issueUID string) (AgentBadge, bool) {
	return badgeOf(x.agents[issueUID], x.remote[issueUID])
}

// AgentJumpMsg is a click on an Agent badge: Block is the agent it names, as decimal text.
type AgentJumpMsg struct{ Block string }

func (AgentJumpMsg) msg() {}

// jumpToAgent is the one way to go to an agent (a badge click or the Agent card): a background agent that is not open is opened beside this Pane,
// any other agent is focused. Opening is only ever the user's act, so nothing but a jump runs it.
func jumpToAgent(m Model, block string) (Model, []Cmd) {
	for _, e := range m.AgentMapping {
		if e.Block == block && e.Background && !e.Open {
			return placeAgent(m, block), []Cmd{OpenAgent{Block: block, PaneBlock: m.PaneBlock}}
		}
	}
	return m, []Cmd{FocusAgent{Block: block}}
}

type FocusAgent struct{ Block string }

func (FocusAgent) cmd() {}

// AgentFocused answers FocusAgent; Err carries Tern's own words.
type AgentFocused struct{ Err error }

func (AgentFocused) msg() {}

func agentFocused(m Model, msg AgentFocused) Model {
	if msg.Err != nil {
		m = m.fail(Cannot("focus", "the agent", msg.Err))
	}
	return m
}

// RefreshAgents asks for agents.json to be read again. Suspects are mapped blocks some relay listed before and the latest relay
// does not list: that is no proof they are gone, for another window may simply not see them, so the gateway drops an entry (and
// its prompt file) only when `tern ls --json` does not list its block either. PaneBlock is this Pane's block: an entry whose starting Pane is no longer
// a live block is adopted by it ("" adopts nothing).
type RefreshAgents struct {
	Suspects  []string
	PaneBlock string
	// Seq numbers the request in the order the Pane asked; the answer echoes it.
	Seq int64
}

func (RefreshAgents) cmd() {}

type AgentsRefreshed struct {
	Agents []AgentEntry
	Err    error
	Seq    int64
}

func (AgentsRefreshed) msg() {}

func (m Model) askRefresh(suspects []string) (Model, RefreshAgents) {
	m.agentAsks++
	return m, RefreshAgents{Suspects: suspects, PaneBlock: m.PaneBlock, Seq: m.agentAsks}
}

func (m Model) agentMapped(block string) bool {
	return slices.ContainsFunc(m.AgentMapping, func(e AgentEntry) bool { return e.Block == block })
}

// noteGoneAgents files the entries of this Pane's agents that next no longer holds: their block is gone, which for the exit request
// is an exit like any other (a clean exit closes the block and no exited state ever arrives).
func (m Model) noteGoneAgents(next []AgentEntry) Model {
	if m.PaneBlock == "" {
		return m
	}
	for _, e := range m.AgentMapping {
		// An agent is its prompt file's: one whose line was run in another shell has its entry in another block, and one that
		// run replaced had this block.
		if e.PaneBlock == m.PaneBlock && !slices.ContainsFunc(next, func(n AgentEntry) bool {
			if e.PromptFile == "" {
				return n.Block == e.Block
			}
			return n.PromptFile == e.PromptFile
		}) &&
			!slices.ContainsFunc(m.AgentGone, func(g AgentEntry) bool { return g.Block == e.Block }) {
			m.AgentGone = append(slices.Clone(m.AgentGone), e)
		}
	}
	return m
}

// remap takes next, agents.json as read, for the mapping. What was kept of an agent's block that next gives to another is
// dropped: the state of the block, and for an entry that is now in another block, where it was looked for.
func (m Model) remap(next []AgentEntry) Model {
	for _, e := range m.AgentMapping {
		if e.PromptFile == "" {
			continue
		}
		if i := slices.IndexFunc(next, func(n AgentEntry) bool { return n.PromptFile == e.PromptFile }); i >= 0 && next[i].Block != e.Block {
			m.Agents.elsewhere = slices.DeleteFunc(slices.Clone(m.Agents.elsewhere), func(k string) bool { return strings.HasPrefix(k, e.PromptFile+"\x00") })
		}
		if slices.ContainsFunc(next, func(n AgentEntry) bool { return n.Block == e.Block && n.PromptFile != e.PromptFile }) {
			m.Agents.States = slices.DeleteFunc(slices.Clone(m.Agents.States), func(s AgentState) bool { return s.Block == e.Block })
		}
	}
	m.AgentMapping = next
	return m
}

// keepFresh is an answer's entries with those of agents started since the request was asked that it lacks added from the current
// mapping: the answer may have read the file before they were written. An agent started after the request with number seq was asked
// is settled only by an answer to a request asked after its start, whichever order the answers arrive in.
func (m Model) keepFresh(answer []AgentEntry, seq int64) ([]AgentEntry, Model) {
	next := answer
	settled := false
	for b, after := range m.agentFresh {
		if seq > after {
			settled = true
			continue
		}
		if slices.ContainsFunc(answer, func(e AgentEntry) bool { return e.Block == b }) {
			continue
		}
		if i := slices.IndexFunc(m.AgentMapping, func(e AgentEntry) bool { return e.Block == b }); i >= 0 {
			next = append(slices.Clip(next), m.AgentMapping[i])
		}
	}
	if settled {
		m.agentFresh = maps.Clone(m.agentFresh)
		maps.DeleteFunc(m.agentFresh, func(_ string, after int64) bool { return seq > after })
	}
	return next, m
}

func agentsRefreshed(m Model, msg AgentsRefreshed) (Model, []Cmd) {
	freed, left := false, false
	if msg.Err == nil {
		var next []AgentEntry
		next, m = m.keepFresh(msg.Agents, msg.Seq)
		freed, left = m.freesTeamPlace(next), m.cardAgentLeft(next)
		m = m.noteGoneAgents(next)
		m = m.remap(next)
		m.Agents = m.Agents.trimmed(m.agentMapped)
	}
	m.Agents.inFlight = false
	m, raised := raiseAgentAttention(m, false)
	var asked []Cmd
	m, asked = askDaemonUID(m)
	raised = append(raised, asked...)
	m, raised = askWorktreeAfterLeft(m, left, raised)
	if freed {
		var driven []Cmd
		m, driven = driveTeams(m, false)
		raised = append(raised, driven...)
	}
	if msg.Err == nil && !m.Agents.again {
		var followed []Cmd
		m, followed = followBackground(m)
		raised = append(raised, followed...)
	}
	if !m.Agents.again {
		return m, raised
	}
	suspects := slices.DeleteFunc(m.Agents.suspects, func(b string) bool { return !m.agentMapped(b) })
	m.Agents.again, m.Agents.suspects, m.Agents.inFlight = false, nil, true
	m, ask := m.askRefresh(suspects)
	return m, append(raised, ask)
}

// promptFiles finds the prompt files of a tern-kata agent in a command line: each part from the agent-prompts folder on, the same
// whole-path rule as the plugin's (promptfile.luau) and the omp extension's. The path stands as omp's `@<path>` word or as the
// wrapper's `--prompt-file=<path>` flag, which a reopened chat's line keeps. A tab or background agent's is
// `prompt-<starter>-<random>.md`, a split agent's `prompt-<random>.md`. `<prompt>.md.token` is a secret file beside one, not one.
var promptFiles = regexp.MustCompile(`(agent-prompts[/\\]prompt-[\w-]+\.md)(?:$|[^\w.])`)

func promptTails(command string) []string {
	var tails []string
	for _, m := range promptFiles.FindAllStringSubmatch(command, -1) {
		tails = append(tails, m[1])
	}
	return tails
}

var slashes = strings.NewReplacer(`\`, "/")

// resolveAgent gives a relayed agent the block of the entry it belongs to: the entry whose prompt file its command names, else the
// entry whose block is its pane id. A window on another machine numbers panes differently from the session host, so only the
// command is common to all windows. An agent no entry claims keeps its own id.
func (m Model) resolveAgent(s AgentState) AgentState {
	tails := promptTails(s.Command)
	for _, e := range m.AgentMapping {
		file := slashes.Replace(e.PromptFile)
		for _, tail := range tails {
			if e.PromptFile != "" && strings.HasSuffix(file, slashes.Replace(tail)) {
				s.Block = e.Block
				return s
			}
		}
	}
	return s
}

// relayAgents takes in a relayed list by merging it into the last known states, each agent filed under the block of its entry
// (see resolveAgent), so every window's relay agrees on one block per agent. A block the relay does not list keeps its state.
// agents.json is read again, once per prompt file, when a relayed agent's command names a tern-kata prompt file no entry has
// (another kata Pane on this host may just have started it), or when a mapped block some relay listed before is missing from it.
// That block is only a suspect: the gateway drops its entry when Tern no longer lists the block. One refresh is out at a time;
// a relay that wants one meanwhile gets it when the answer is in.
func relayAgents(m Model, msg AgentStatesMsg) (Model, []Cmd) {
	before := m.Agents.States
	// One entry may be listed twice, by a shell that runs its prompt file again and by the dead block it first ran in: a living
	// agent wins over an end, and the shell's guessed end over the dead block's exit, which is an earlier run's.
	states := make([]AgentState, 0, len(msg.States))
	unmapped := false
	var elsewhere, atHome []string
	for _, s := range msg.States {
		pane := s.Block
		s = m.resolveAgent(s)
		if i := slices.IndexFunc(m.AgentMapping, func(e AgentEntry) bool { return e.Block == s.Block }); i >= 0 {
			e, alive := m.AgentMapping[i], s.State.liveness() > AgentEnded.liveness()
			switch {
			case pane == s.Block:
				if alive {
					atHome = append(atHome, e.PromptFile+"\x00")
				}
			case s.State == AgentExited && e.MovedFrom != "":
				continue
			case alive:
				// It lives in another pane than its entry's block: the entry may have moved there since it was read.
				key := e.PromptFile + "\x00" + pane + "\x00" + string(s.State)
				elsewhere = append(elsewhere, key)
				unmapped = unmapped || !slices.Contains(m.Agents.elsewhere, key)
			}
		}
		switch i := slices.IndexFunc(states, func(o AgentState) bool { return o.Block == s.Block }); {
		case i < 0:
			states = append(states, s)
		case s.State.liveness() >= states[i].State.liveness():
			states[i] = s
		}
	}
	// A relay that shows it in its block alone, as a window that numbers panes as the entry does, says nothing of the others.
	for _, key := range m.Agents.elsewhere {
		prompt := key[:strings.IndexByte(key, 0)+1]
		if slices.Contains(atHome, prompt) && !slices.ContainsFunc(elsewhere, func(k string) bool { return strings.HasPrefix(k, prompt) }) {
			elsewhere = append(elsewhere, key)
		}
	}
	m.Agents = m.Agents.apply(AgentStatesMsg{States: states}, m.agentMapped)
	m.Agents.elsewhere = elsewhere
	var suspects []string
	for _, s := range before {
		if !slices.Contains(m.Agents.Listed, s.Block) && m.agentMapped(s.Block) {
			suspects = append(suspects, s.Block)
		}
	}
	for _, s := range states {
		if m.agentMapped(s.Block) {
			continue
		}
		for _, tail := range promptTails(s.Command) {
			if !slices.Contains(m.Agents.asked, tail) {
				m.Agents.asked = append(slices.Clone(m.Agents.asked), tail)
				unmapped = true
			}
		}
	}
	// A split or tab agent of this Pane that was answered or finished may have been sent to the background by another Pane, which
	// no relay shows; agents.json says so.
	moved := false
	for _, e := range m.AgentMapping {
		if e.PaneBlock != m.PaneBlock || e.Background || m.PaneBlock == "" {
			continue
		}
		if m.Agents.answered(e.Block) && !slices.Contains(m.Agents.recheck, e.Block) {
			m.Agents.recheck = append(slices.Clone(m.Agents.recheck), e.Block)
		}
		moved = moved || m.Agents.answered(e.Block) || m.Agents.enteredFinished(e.Block) || m.Agents.entered(e.Block, AgentEnded)
	}
	if len(suspects) == 0 && !unmapped && !moved {
		return m, nil
	}
	if m.Agents.inFlight {
		m.Agents.again = true
		for _, b := range suspects {
			if !slices.Contains(m.Agents.suspects, b) {
				m.Agents.suspects = append(slices.Clone(m.Agents.suspects), b)
			}
		}
		return m, nil
	}
	m.Agents.inFlight = true
	m, ask := m.askRefresh(suspects)
	return m, []Cmd{ask}
}
