package model

import (
	"slices"

	"github.com/Dangerboi/tern-kata/internal/program"
)

// The Agent card opens when `w` is pressed on an Issue: it lists the Issue's agents, goes to one, sends one to the background, or
// starts a new agent in a split, a tab or the background.

const ModeAgentCard Mode = "agent-card"

// agentStarts are the Agent card's six start actions: where each places the agent, and whether it works in the Issue worktree.
var agentStarts = map[Action]struct {
	placement AgentPlacement
	worktree  bool
}{
	AgentCardSplit:              {AgentSplit, false},
	AgentCardTab:                {AgentTab, false},
	AgentCardNewBackground:      {AgentBackground, false},
	AgentCardWorktreeSplit:      {AgentSplit, true},
	AgentCardWorktreeTab:        {AgentTab, true},
	AgentCardWorktreeBackground: {AgentBackground, true},
}

// isAgentStart says action starts an agent from the Agent card.
func isAgentStart(action Action) bool {
	_, ok := agentStarts[action]
	return ok
}

// The Agent card's own actions; its cursor keys are MoveDown, MoveUp, MoveFirst and MoveLast. The three that start an agent
// are AgentCardSplit, AgentCardTab and AgentCardNewBackground, and their Shift forms AgentCardWorktreeSplit, AgentCardWorktreeTab and
// AgentCardWorktreeBackground start it in the Issue worktree; AgentCardBackground sends the selected agent to the background.
const (
	AgentCardGo                 Action = "agent-card-go"
	AgentCardSplit              Action = "agent-card-split"
	AgentCardTab                Action = "agent-card-tab"
	AgentCardNewBackground      Action = "agent-card-new-background"
	AgentCardWorktreeSplit      Action = "agent-card-worktree-split"
	AgentCardWorktreeTab        Action = "agent-card-worktree-tab"
	AgentCardWorktreeBackground Action = "agent-card-worktree-background"
	AgentCardBackground         Action = "agent-card-background"
	AgentCardMessage            Action = "agent-card-message"
	AgentCardInterrupt          Action = "agent-card-interrupt"
	AgentCardStop               Action = "agent-card-stop"
	AgentCardCancel             Action = "agent-card-cancel"
)

// ModeAgentCardStop is the Agent card asking whether to stop the selected agent; AgentCardStopConfirm stops it and
// AgentCardStopKeep goes back to the list.
const (
	ModeAgentCardStop    Mode   = "agent-card-stop"
	AgentCardStopConfirm Action = "agent-card-stop-confirm"
	AgentCardStopKeep    Action = "agent-card-stop-keep"
)

// ModeAgentCardForget is the Agent card asking whether to forget the record of the selected agent on another host;
// AgentCardForgetConfirm removes it and AgentCardForgetKeep goes back to the list. AgentCardForget opens the question.
const (
	ModeAgentCardForget    Mode   = "agent-card-forget"
	AgentCardForget        Action = "agent-card-forget"
	AgentCardForgetConfirm Action = "agent-card-forget-confirm"
	AgentCardForgetKeep    Action = "agent-card-forget-keep"
)

// Why the Agent card's Interrupt and Stop are off for the selected agent.
const (
	AgentCardExitedReason  = "That agent has exited."
	AgentCardNotOmpReason  = program.OtherInterrupt
	agentCardInterruptSent = "Interrupt sent."
)

type AgentCardState struct {
	Open     bool
	IssueUID string
	IssueRef string
	Cursor   int
	// Stopping is the block the card asks about stopping; "" while it shows the list.
	Stopping string
	// StoppingPrompt is the prompt file of the agent it asks about: another one may take the block while the question is open.
	StoppingPrompt string
	// Forgetting is the key of the remote agent's record the card asks about forgetting; "" while it shows the list.
	Forgetting string
	// RemovingWorktree is set while the card asks whether to remove the Issue worktree.
	RemovingWorktree bool
	// Team is the team start dialog, which `c` opens.
	Team TeamDialog
}

func (m Model) AgentCardRows() []IssueAgent {
	if !m.AgentCard.Open {
		return nil
	}
	return m.IssueAgents(m.AgentCard.IssueUID)
}

func (m Model) AgentCardRemoteRows() []RemoteAgent {
	if !m.AgentCard.Open {
		return nil
	}
	return m.RemoteAgents(m.AgentCard.IssueUID)
}

func (m Model) AgentCardCursor() int {
	return max(0, min(m.AgentCard.Cursor, len(m.AgentCardRows())+len(m.AgentCardRemoteRows())-1))
}

func (m Model) AgentCardSelectedLocal() (IssueAgent, bool) {
	rows := m.AgentCardRows()
	if i := m.AgentCardCursor(); i < len(rows) {
		return rows[i], true
	}
	return IssueAgent{}, false
}

func (m Model) AgentCardSelectedRemote() (RemoteAgent, bool) {
	remote := m.AgentCardRemoteRows()
	if i := m.AgentCardCursor() - len(m.AgentCardRows()); i >= 0 && i < len(remote) {
		return remote[i], true
	}
	return RemoteAgent{}, false
}

func (m Model) AgentCardForgetTarget() (RemoteAgent, bool) {
	for _, r := range m.AgentCardRemoteRows() {
		if r.Key() == m.AgentCard.Forgetting {
			return r, true
		}
	}
	return RemoteAgent{}, false
}

func AgentWhere(a AgentEntry) string {
	if a.Background && a.Open {
		return "open"
	}
	placement := a.Placement
	if a.Background {
		placement = AgentBackground
	}
	name, _ := placement.words()
	return name
}

func openAgentCard(m Model, issue Issue) Model {
	m.AgentCard = AgentCardState{Open: true, IssueUID: issue.UID, IssueRef: issue.QualifiedID}
	return m
}

func (m Model) AgentCardMode() Mode {
	if m.AgentCard.Team.Open {
		return ModeAgentCardTeam
	}
	if m.AgentCard.Stopping != "" {
		return ModeAgentCardStop
	}
	if m.AgentCard.Forgetting != "" {
		return ModeAgentCardForget
	}
	if m.AgentCard.RemovingWorktree {
		return ModeAgentCardWorktreeRemove
	}
	return ModeAgentCard
}

func (m Model) AgentCardStopTarget() (AgentEntry, bool) {
	for _, e := range m.AgentMapping {
		if e.Block == m.AgentCard.Stopping && e.PromptFile == m.AgentCard.StoppingPrompt {
			return e, true
		}
	}
	return AgentEntry{}, false
}

// AgentLabel names an agent in a sentence: its teammate name and block, or the block alone for an agent started before names were kept.
func AgentLabel(e AgentEntry) string {
	if e.Teammate != "" {
		return e.Teammate + " (block " + e.Block + ")"
	}
	return "the agent in block " + e.Block
}

func updateAgentCardKey(m Model, msg KeyMsg) (Model, []Cmd) {
	if m.AgentCard.Team.Open {
		return updateTeamDialogKey(m, msg)
	}
	binding, bound := LookupBindingForMode(msg.Chord, m.AgentCardMode())
	if !bound {
		return m, nil
	}
	if m.AgentCard.Stopping != "" {
		block, prompt := m.AgentCard.Stopping, m.AgentCard.StoppingPrompt
		m.AgentCard.Stopping, m.AgentCard.StoppingPrompt = "", ""
		if binding.Action == AgentCardStopConfirm {
			m.AgentCard = AgentCardState{}
			hold := false
			if i := slices.IndexFunc(m.AgentMapping, func(e AgentEntry) bool { return e.Block == block }); i >= 0 {
				hold = m.onOtherDaemon(m.AgentMapping[i])
			}
			return m, []Cmd{StopAgent{Connection: m.Connection, Block: block, PromptFile: prompt, HoldHandOff: hold}}
		}
		return m, nil
	}
	if m.AgentCard.Forgetting != "" {
		target, found := m.AgentCardForgetTarget()
		m.AgentCard.Forgetting = ""
		if binding.Action != AgentCardForgetConfirm || !found {
			return m, nil
		}
		issue := m.issueByUID(m.AgentCard.IssueUID)
		if issue == nil {
			return m, nil
		}
		m.AgentCard = AgentCardState{}
		return m, []Cmd{ForgetAgentRecord{Connection: m.Connection, Workspace: m.Workspace, ProjectID: issue.ProjectID, UID: issue.UID, Actor: m.Actor, HostID: target.HostID,
			Block: target.Block, Address: target.Address, Host: target.HostLabel()}}
	}
	if m.AgentCard.RemovingWorktree {
		m.AgentCard.RemovingWorktree = false
		if binding.Action != AgentCardWorktreeRemoveConfirm {
			return m, nil
		}
		return confirmWorktreeRemoval(m)
	}
	if start, ok := agentStarts[binding.Action]; ok {
		return startAgent(m, binding.Action, start.placement, start.worktree)
	}
	rows := m.AgentCardRows()
	cursor := m.AgentCardCursor()
	remote, onRemote := m.AgentCardSelectedRemote()
	if needsAgent(binding.Action) && len(rows)+len(m.AgentCardRemoteRows()) == 0 {
		// An agent just started may not be listed yet, so the key is answered and the card stays for the next one.
		m = m.fail(m.agentCardNotice(binding.Action, noAgentReason))
		return m, nil
	}
	switch binding.Action {
	case AgentCardCancel:
		m.AgentCard = AgentCardState{}
	case AgentCardGo, AgentCardBackground, AgentCardInterrupt, AgentCardStop:
		if onRemote {
			m = m.fail(m.agentCardNotice(binding.Action, RemoteAgentRefusal(remote.HostLabel())))
			return m, nil
		}
		return updateLocalAgentKey(m, binding.Action)
	case AgentCardForget:
		if reason := m.AgentCardUnavailable(AgentCardForget); reason != "" {
			m = m.fail(m.agentCardNotice(AgentCardForget, reason))
			return m, nil
		}
		m.AgentCard.Forgetting = remote.Key()
		return m, nil
	case AgentCardMessage, AgentCardQuickReply:
		return openAgentCardMessage(m, binding.Action == AgentCardQuickReply)
	case AgentCardTeam:
		return openTeamDialog(m)
	case AgentCardPause:
		return pauseTeam(m)
	case AgentCardWorktreeRemove:
		return removeIssueWorktree(m)
	case MoveDown, MoveUp, MoveFirst, MoveLast:
		m.AgentCard.Cursor = cursor
		moveCursor(&m.AgentCard.Cursor, len(rows)+len(m.AgentCardRemoteRows()), binding.Action)
	}
	return m, nil
}

// needsAgent says action acts on the agent selected on the card.
func needsAgent(action Action) bool {
	switch action {
	case AgentCardGo, AgentCardBackground, AgentCardMessage, AgentCardQuickReply, AgentCardInterrupt, AgentCardStop, AgentCardForget:
		return true
	}
	return false
}

// updateLocalAgentKey runs action on the selected agent, which is one of this host's.
func updateLocalAgentKey(m Model, action Action) (Model, []Cmd) {
	rows := m.AgentCardRows()
	cursor := m.AgentCardCursor()
	switch action {
	case AgentCardGo:
		block := rows[cursor].Block
		m.AgentCard = AgentCardState{}
		return jumpToAgent(m, block)
	case AgentCardBackground:
		return sendToBackground(m, rows[cursor].AgentEntry)
	case AgentCardInterrupt:
		return interruptAgent(m, rows[cursor].AgentEntry)
	case AgentCardStop:
		if reason := m.AgentCardUnavailable(AgentCardStop); reason != "" {
			m.AgentCard = AgentCardState{}
			m = m.fail(m.agentCardNotice(AgentCardStop, reason))
			return m, nil
		}
		m.AgentCard.Stopping, m.AgentCard.StoppingPrompt = rows[cursor].Block, rows[cursor].PromptFile
	}
	return m, nil
}

// sendToBackground is `b`: an agent in view goes to the hidden session, through the step going back uses. One already in the
// background and not open stays there; the card closes with the card's reason as a Notice.
func sendToBackground(m Model, e AgentEntry) (Model, []Cmd) {
	reason := m.AgentCardUnavailable(AgentCardBackground)
	notice := m.agentCardNotice(AgentCardBackground, reason)
	m.AgentCard = AgentCardState{}
	if reason != "" {
		m = m.fail(notice)
		return m, nil
	}
	return placeAgent(m, e.Block), []Cmd{SendAgentBack{Block: e.Block, IssueRef: e.IssueRef, Asked: true}}
}

// interruptAgent is `i`: Escape ends the agent's current turn. The card stays open, since a correction (`m`) or a Stop (`x`) is
// the usual next key; it closes with the card's reason as a Notice when the interrupt cannot run.
func interruptAgent(m Model, e AgentEntry) (Model, []Cmd) {
	if reason := m.AgentCardUnavailable(AgentCardInterrupt); reason != "" {
		m.AgentCard = AgentCardState{}
		m = m.fail(m.agentCardNotice(AgentCardInterrupt, reason))
		return m, nil
	}
	m = m.say(agentCardInterruptSent)
	return m, []Cmd{InterruptAgent{Block: e.Block, Program: e.Program}}
}

// AgentCardSelected is a click on an agent of the card's list; Block is its block id, or the record's key for an agent on another host.
type AgentCardSelected struct{ Block string }

func (AgentCardSelected) msg() {}

func agentCardSelected(m Model, msg AgentCardSelected) Model {
	rows := m.AgentCardRows()
	for i, a := range rows {
		if a.Block == msg.Block {
			m.AgentCard.Cursor = i
		}
	}
	for i, r := range m.AgentCardRemoteRows() {
		if r.Key() == msg.Block {
			m.AgentCard.Cursor = len(rows) + i
		}
	}
	return m
}

// AgentCardUnavailable is why action cannot run on the Agent card now, or "" when it can. The card's handlers refuse with this
// reason as a Notice, and the card's buttons are drawn disabled with it. A key that needs an
// agent says noAgentReason on a card that lists none, also on a read-only connection, and the card stays open.
func (m Model) AgentCardUnavailable(action Action) string {
	if m.Refuses(action) {
		return ReadOnlyRefusal
	}
	local, isLocal := m.AgentCardSelectedLocal()
	remote, isRemote := m.AgentCardSelectedRemote()
	if needsAgent(action) && !isLocal && !isRemote {
		return noAgentReason
	}
	if isAgentStart(action) {
		return StartRefusal(m.issueByUID(m.AgentCard.IssueUID), action)
	}
	switch action {
	case AgentCardWorktreeRemove:
		return m.worktreeReason()
	case AgentCardGo:
		if isRemote {
			return RemoteAgentRefusal(remote.HostLabel())
		}
	case AgentCardBackground:
		if isRemote {
			return RemoteAgentRefusal(remote.HostLabel())
		}
		if local.Background && !local.Open {
			return "That agent is already in the background."
		}
	case AgentCardMessage, AgentCardQuickReply:
		if isRemote {
			return m.remoteMessageRefusal(remote)
		}
		return m.agentMessageRefusal(local.AgentEntry)
	case AgentCardForget:
		if isLocal {
			return AgentForgetLocalReason
		}
	case AgentCardInterrupt, AgentCardStop:
		if isRemote {
			return RemoteAgentRefusal(remote.HostLabel())
		}
		e := local
		switch {
		case e.State == AgentExited:
			return AgentCardExitedReason
		case action == AgentCardStop:
		default:
			return e.Runs().Missing(program.Interrupt)
		}
	case AgentCardTeam:
		issue := m.issueByUID(m.AgentCard.IssueUID)
		if issue == nil {
			return IssueNotLoadedReason
		}
		return m.teamRefusal(*issue)
	case AgentCardPause:
		return m.teamPauseRefusal(m.AgentCard.IssueUID)
	}
	return ""
}

const noAgentReason = "No agent on this Issue yet."

// agentCardNotice is the Notice for action refused with reason on the Agent card: "Cannot <verb> <thing>: <reason>.". The reason
// is the clause the button's tooltip shows as a sentence.
func (m Model) agentCardNotice(action Action, reason string) string {
	if reason == ReadOnlyRefusal {
		return reason
	}
	var verb, thing string
	switch action {
	case AgentCardGo:
		verb, thing = "go to", "the agent"
	case AgentCardBackground:
		verb, thing = "send", "the agent to the background"
	case AgentCardInterrupt:
		verb, thing = "interrupt", "the agent"
	case AgentCardStop:
		verb, thing = "stop", "the agent"
	case AgentCardForget:
		verb, thing = "forget", "the agent"
	case AgentCardMessage, AgentCardQuickReply:
		verb, thing = "message", "the agent"
	case AgentCardTeam:
		verb, thing = "start", "a team"
	case AgentCardWorktreeRemove:
		verb, thing = "remove", "the worktree"
	case AgentCardPause:
		verb, thing = "pause or resume", "the team"
	default:
		verb, thing = "do", "that"
		if isAgentStart(action) {
			verb, thing = "start", "an agent"
		}
	}
	if isAgentStart(action) || action == AgentCardTeam {
		if issue := m.issueByUID(m.AgentCard.IssueUID); issue != nil {
			thing += " on " + m.RefOf(issue.QualifiedID)
		}
	}
	return Refused(verb, thing, Clause(reason))
}

// AgentCardStateWords is the state word of an agent's row on the card: what the relay last said of it, in the words a person
// uses. An agent the relay has not listed reads "running", the one thing known of it.
func AgentCardStateWords(state AgentStateWord) string {
	switch state.Shown() {
	case AgentWorking:
		return "working"
	case AgentWaitingInput:
		return "waiting for you"
	case AgentIdle:
		return "idle"
	case AgentExited:
		return "exited"
	}
	return "running"
}

// AgentCardFact is one labelled row under the Agent card's list for the selected agent.
type AgentCardFact struct {
	Label, Text string
	Muted       bool
}

// AgentCardFacts are the facts the card shows for the agent in block, each only when there is something to say: the session's
// model, tool calls, current tool and cost under Session, the tool call waiting on the user's approval under Approval while the relay
// shows the agent waiting, the folder and backend of its Issue worktree under Worktree, and the first
// line of the agent's last message under Last message. An agent whose session is not read yet, or is not omp, has no Session row; the
// card's disabled buttons say why.
func (m Model) AgentCardFacts(block string) []AgentCardFact {
	var facts []AgentCardFact
	if s, ok := m.AgentSessionFor(block); ok {
		switch {
		case s.Program != "":
			// The question is what a waiting agent asks: once it works again, what was recorded has been answered.
			waits := agentWaiting(m.Agents.States, block)
			question := s.Question
			if !waits {
				question = ""
			}
			for _, f := range []AgentCardFact{{Label: "Waiting for", Text: question}, {Label: "Provider error", Text: s.ProviderError}, {Label: "Note", Text: s.Note}} {
				if f.Text != "" {
					f.Text = truncateRunes(f.Text, agentLastLineMax)
					facts = append(facts, f)
				}
			}
			// What the program cannot do is said where its row would stand. The disabled buttons say why for messages and Interrupt.
			for _, missing := range []struct {
				label   string
				ability program.Abilities
				shown   bool
			}{{"Waiting for", program.ShowsQuestion, waits}, {"Provider error", program.ReportsProviderError, true}, {"Resume", program.Resume, true}} {
				if why := s.Program.Missing(missing.ability); why != "" && missing.shown {
					facts = append(facts, AgentCardFact{Label: missing.label, Text: why, Muted: true})
				}
			}
		case s.Reason != "":
			facts = append(facts, AgentCardFact{Label: "Session", Text: s.Reason, Muted: true})
		default:
			facts = append(facts, AgentCardFact{Label: "Session", Text: sessionSummary(s)})
		}
		// The session file keeps a request a killed omp left open; only a waiting agent has a dialog up.
		if s.Approval != "" && agentWaiting(m.Agents.States, block) {
			facts = append(facts, AgentCardFact{Label: "Approval", Text: truncateRunes(s.Approval, agentLastLineMax)})
		}
	}
	if e, ok := m.AgentCardSelectedLocal(); ok && e.Block == block && e.Worktree != "" {
		facts = append(facts, AgentCardFact{Label: "Worktree", Text: string(e.Backend) + " · " + e.Worktree})
	}
	if last := m.AgentLastLine(block); last != "" {
		facts = append(facts, AgentCardFact{Label: "Last message", Text: last})
	}
	return facts
}
