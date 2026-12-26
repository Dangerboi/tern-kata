package model

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

// AgentWaitingMessage is the request's text when the waiting agent said nothing, and the words the badge gives a waiting agent.
const AgentWaitingMessage = "agent waiting for you"

// agentAttentionMaxBytes is the longest message kata notify takes.
const agentAttentionMaxBytes = 1024

// RaisedAttention is an Attention request this Pane wrote for a waiting agent and has not cleared.
type RaisedAttention struct {
	UID       string
	ProjectID int64
	// DaemonUID is the instance uid of the daemon the request was raised on ("" when the Pane did not know it). Its clear goes only
	// to that daemon: while the Pane is on another, the record is kept and the clear waits.
	DaemonUID  string
	DaemonName string
	Message    string
	// Exited says the request is the one for an agent that exited leaving its Issue open. It lives with the Issue, not with the
	// agent's entry in the mapping: pruning the entry leaves it, and only the Issue closing, another agent on the Issue waiting
	// (its request replaces this one) or the Pane quitting clears it.
	Exited bool
	// Failed says kata refused or failed the raise of Message, so the next pass writes it again.
	Failed bool
	// Fails counts the failed raises of an exit request's Message, which the next pass writes again until maxExitRaiseRetries
	// retries have failed too. Teammate is what the retry names.
	Fails    int
	Teammate string
	// GaveUp says the retries are spent: only the exit raise of an agent not in Tried is written again. Tried are the blocks whose
	// exit this record's raises were written for.
	GaveUp bool
	Tried  []string
	// Seen are the messages of the agents on the Issue, this Pane's or another Pane's, seen waiting while this Pane held the
	// record, in the order seen. Another Pane's request may have replaced Message in the slot, and this Pane's clear takes any.
	Seen []string
	// From is the sender kata wrote on the request, taken from its answer to the raise; "" until that answer arrives or when it
	// held no slot. kata's notify route writes the credential's account (or a federated spoke's bound actor), not the actor the
	// Pane sent, and the clear only takes a request that reads as this sender, so it must match what kata holds.
	From string
}

// maxExitRaiseRetries bounds the raises of one exit request written again after kata failed them, so a refusal that will not pass
// (a token that may not notify) is not sent, noticed and re-read on every relay event.
const maxExitRaiseRetries = 3

// messages are the words a request this record raised may hold: its Message, the Seen words it replaced (which kata still holds
// while the replacing raise has not landed, or after it failed), and another Pane's words that replaced its Message.
func (r RaisedAttention) messages() []string {
	out := []string{r.Message}
	for _, s := range r.Seen {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// RaiseAgentAttention writes the Attention request for Address on an Issue, replacing any earlier one. Actor is sent as the writer;
// kata decides who the request reads as written by (see RaisedAttention.From).
type RaiseAgentAttention struct {
	// Connection is the daemon connection the raise was asked on; its answer echoes it.
	Connection int
	Workspace  string
	ProjectID  int64
	UID        string
	Actor      string
	// Teammate is the waiting agent's name, written as the request's teammate; "" writes none.
	Teammate string
	Address  string
	Message  string
	// PromptFile is the waiting agent's, "" for an exit request: when its session file holds a tool approval still waiting, the
	// request names that instead of Message.
	PromptFile string
}

func (RaiseAgentAttention) cmd() {}

// ClearAgentAttention clears the request for Address on an Issue when it still reads as From wrote it with one of Messages; a
// request someone else wrote since, or one of From's with another message, is left alone. Actor writes the clear.
type ClearAgentAttention struct {
	Connection int
	Workspace  string
	ProjectID  int64
	UID        string
	Actor      string
	From       string
	Address    string
	Messages   []string
}

func (ClearAgentAttention) cmd() {}

// AgentAttentionWritten is the answer to a raise or a clear. From, on a raise, is the sender kata wrote on the request, "" when
// its answer held no readable one or kata refused the request because the Issue is closed. Raise is the raise answered, for a
// clear that has to follow it.
type AgentAttentionWritten struct {
	// Connection is the daemon connection the write was asked on; an answer from an older one is dropped.
	Connection int
	UID        string
	Raise      RaiseAgentAttention
	From       string
	// Written is what a raise sent in place of Raise.Message; "" when it sent that.
	Written string
	Clear   bool
	Err     error
	// NotSent says the Gateway never sent the write: the Pane had switched daemons since it was asked. It counts as answered and is
	// no failure, and costs no Attention read.
	NotSent bool
}

func (AgentAttentionWritten) msg() {}

func agentAttentionMessage(last string) string {
	if strings.TrimSpace(last) == "" {
		return AgentWaitingMessage
	}
	if len(last) <= agentAttentionMaxBytes {
		return last
	}
	cut := agentAttentionMaxBytes
	for cut > 0 && !utf8.RuneStart(last[cut]) {
		cut--
	}
	return last[:cut]
}

func agentWaiting(states []AgentState, block string) bool {
	for _, s := range states {
		if s.Block == block {
			return s.State == AgentWaitingInput
		}
	}
	return false
}

func (m Model) agentWaitingOn(uid string) bool {
	for _, e := range m.AgentMapping {
		if e.IssueUID == uid && agentWaiting(m.Agents.States, e.Block) {
			return true
		}
	}
	return false
}

// onOtherDaemon says e was started on a daemon other than the one the Pane is connected to. An entry with no tag, or a Pane that
// did not read its daemon's uid, counts as the current daemon's.
func (m Model) onOtherDaemon(e AgentEntry) bool { return e.OnOtherDaemon(m.Daemon.UID) }

// DaemonUnknownWords is what a marker says while the Pane cannot tell which daemon it is on.
const DaemonUnknownWords = "daemon not known yet"

// AgentDaemonLine is the marker of an agent started on another daemon, or while the Pane's daemon is not known "daemon not known yet";
// "" for an agent the Pane need not mark.
func (m Model) AgentDaemonLine(e AgentEntry) string {
	switch {
	case !m.onOtherDaemon(e):
		return ""
	case m.Daemon.UID == "":
		return DaemonUnknownWords
	}
	return e.OnDaemonLine()
}

// TeamWaitsLine is the line of a team that waits for its daemon, "" for a team the Pane need not mark.
func (m Model) TeamWaitsLine(t Team) string {
	switch {
	case !t.OnOtherDaemon(m.Daemon.UID):
		return ""
	case m.Daemon.UID == "":
		return "waits: " + DaemonUnknownWords
	}
	return t.WaitsLine()
}

// OnOtherDaemon is onOtherDaemon for the view: the agent runs on a daemon the Pane is not connected to.
func (m Model) OnOtherDaemon(e AgentEntry) bool { return m.onOtherDaemon(e) }

func (m Model) projectOf(e AgentEntry) int64 {
	if e.ProjectID != 0 {
		return e.ProjectID
	}
	if issue := m.issueByUID(e.IssueUID); issue != nil {
		return issue.ProjectID
	}
	return 0
}

// heldRaise says the request r was raised on a daemon other than the one the Pane is on (or one it cannot identify), so its clear
// waits for that daemon.
func (m Model) heldRaise(r RaisedAttention) bool { return OtherDaemon(r.DaemonUID, m.Daemon.UID) }

func (m Model) raised(uid string) bool { return m.raisedIndex(uid) >= 0 }

func (m Model) raisedIndex(uid string) int {
	return slices.IndexFunc(m.AgentAttention, func(r RaisedAttention) bool { return r.UID == uid })
}

// raiseAgentAttention applies the relay just received (relayed) or the mapping just reloaded: an agent this Pane started that
// entered waiting in that relay raises the request with its message, as does one that waits while its Issue holds no request
// from this Pane (the Pane learned of it late); a request this Pane raised is cleared once no mapped agent on its Issue waits.
// An Issue gets at most one raise per pass, the last, so the record is what lands in kata. The record keeps the message of
// every agent on its Issue seen waiting, which the clear accepts. An Inbox address kata refuses writes nothing.
func raiseAgentAttention(m Model, relayed bool) (Model, []Cmd) {
	return attentionPass(m, relayed, false)
}

// attentionOnIssues is the pass for the Issues changing: the status of an Issue the Collection does not list, last read for an
// agent that exited, is read again, so closing the Issue clears the request.
func attentionOnIssues(m Model) (Model, []Cmd) {
	return attentionPass(m, false, true)
}

func attentionPass(m Model, relayed, reread bool) (Model, []Cmd) {
	if m.PaneBlock == "" || m.ReadOnly {
		return m, nil
	}
	// The exits this pass reads (AgentGone, the relay's exited agents) are also when an agent's address is left unread for good; it
	// is cleared first, while raiseExitedAttention has not yet trimmed AgentGone.
	m, cmds := sweepGoneAgents(m)
	address, err := m.InboxAddress()
	if err != nil {
		return m, cmds
	}
	for _, e := range m.AgentMapping {
		if e.PaneBlock != m.PaneBlock || !agentWaiting(m.Agents.States, e.Block) || m.onOtherDaemon(e) {
			continue
		}
		if !(relayed && m.Agents.entered(e.Block, AgentWaitingInput)) && m.raised(e.IssueUID) {
			continue
		}
		project := m.projectOf(e)
		if project == 0 || m.issueStatus(e.IssueUID) == "closed" {
			continue
		}
		var last string
		for _, s := range m.Agents.States {
			if s.Block == e.Block {
				last = s.LastMessage
			}
		}
		m, cmds = putRaise(m, cmds, e.IssueUID, project, e.Teammate, address, agentAttentionMessage(last), e.PromptFile, false)
	}
	m, cmds = raiseExitedAttention(m, cmds, address, reread)
	m, cmds = retryExitRaises(m, cmds, address)
	m, cmds = readExitedIssues(m, cmds, reread)
	kept := m.AgentAttention[:0:0]
	for _, r := range m.AgentAttention {
		waiting := m.agentWaitingOn(r.UID)
		if waiting || (r.Exited && m.issueStatus(r.UID) != "closed") || m.heldRaise(r) {
			if waiting {
				r.Exited = false
			}
			r.Seen = m.seenWaiting(r)
			kept = append(kept, r)
			continue
		}
		cmds = append(cmds, m.clearOf(r, address))
		m = m.writing(r.UID, r.ProjectID, true, r.messages()...)
	}
	m.AgentAttention = kept
	return m, cmds
}

// putRaise records the request this Pane writes for an Issue, replacing its record, and queues the write; an Issue gets at most one
// write per pass, the last.
func putRaise(m Model, cmds []Cmd, uid string, project int64, teammate, address, message, promptFile string, exited bool) (Model, []Cmd) {
	raised := RaisedAttention{UID: uid, ProjectID: project, DaemonUID: m.Daemon.UID, DaemonName: m.Daemon.Name, Message: message, Exited: exited, Teammate: teammate}
	if i := m.raisedIndex(uid); i >= 0 {
		old := m.AgentAttention[i]
		raised.Seen, raised.From = old.Seen, old.From
		raised.Tried = old.Tried
		if exited && old.Exited && old.Message == message && !old.GaveUp {
			raised.Fails = old.Fails
		}
		m.AgentAttention = slices.Clone(m.AgentAttention)
		m.AgentAttention[i] = raised
	} else {
		m.AgentAttention = append(slices.Clone(m.AgentAttention), raised)
	}
	raise := RaiseAgentAttention{Connection: m.Connection, Workspace: m.Workspace, ProjectID: project, UID: uid, Actor: m.Actor, Teammate: teammate, Address: address, Message: message, PromptFile: promptFile}
	if i := slices.IndexFunc(cmds, func(c Cmd) bool { r, ok := c.(RaiseAgentAttention); return ok && r.UID == uid }); i >= 0 {
		cmds[i] = raise
		m = m.writing(uid, project, false, message)
	} else {
		cmds = append(cmds, raise)
		m = m.writing(uid, project, true, message)
	}
	return m, cmds
}

// agentWrite is one Issue whose request this Pane has raises or clears out for: Out counts the writes kata has not answered, and
// Words are every message they carry. kata may apply them in any order, so until each is answered a read can show the request
// with any of those words, before or after the Pane's record of the raise is gone.
type agentWrite struct {
	UID       string
	ProjectID int64
	Out       int
	Words     []string
}

// writing notes words going out in a write on uid's request; sent counts a new write (a raise that replaces one not yet sent in
// the same pass adds only its words).
func (m Model) writing(uid string, project int64, sent bool, words ...string) Model {
	m.agentWrites = slices.Clone(m.agentWrites)
	i := slices.IndexFunc(m.agentWrites, func(w agentWrite) bool { return w.UID == uid })
	if i < 0 {
		m.agentWrites, i = append(m.agentWrites, agentWrite{UID: uid, ProjectID: project}), len(m.agentWrites)
	}
	w := &m.agentWrites[i]
	if sent {
		w.Out++
	}
	for _, word := range words {
		if !slices.Contains(w.Words, word) {
			w.Words = append(slices.Clone(w.Words), word)
		}
	}
	return m
}

// writeAnswered counts one of uid's writes answered. When the last is, kata holds what the Pane's writes left, so a row the Page
// holds with their words, other than the words of a raise still live, is stale: it leaves the Page, an answer to a read out is
// dropped and the Page reads again (throttled while hidden), as after a successful `c`. With a read out the one more read waits
// for its answer.
func writeAnswered(m Model, uid string, read bool) (Model, []Cmd) {
	i := slices.IndexFunc(m.agentWrites, func(w agentWrite) bool { return w.UID == uid })
	if i < 0 {
		return m, nil
	}
	m.agentWrites = slices.Clone(m.agentWrites)
	if m.agentWrites[i].Out > 1 {
		m.agentWrites[i].Out--
		return m, nil
	}
	words := m.agentWrites[i].Words
	m.agentWrites = slices.Delete(m.agentWrites, i, i+1)
	m = m.withoutStaleRow(uid, words)
	if !read {
		return m, nil
	}
	// A read already out is made stale and costs one read once it answers, however many releases come meanwhile (a relay flapping
	// between windows), instead of one more read per release.
	if m.Attention.reads.Stale() {
		return m, nil
	}
	m.Attention.reads.Supersede()
	return askAttentionCount(m)
}

func agentExitedMessage(ref string) string { return "agent exited without closing " + ref }

func (m Model) issueStatus(uid string) string {
	if issue := m.issueByUID(uid); issue != nil {
		return issue.Status
	}
	return m.AgentClose.known[uid]
}

func agentExited(states []AgentState, block string) bool {
	return slices.ContainsFunc(states, func(s AgentState) bool { return s.Block == block && s.State == AgentExited })
}

// raiseExitedAttention raises the request for an agent this Pane started that exited while its Issue is open: one the relay shows
// exited, or one whose block is gone (AgentGone), which counts as exited though no relay said so. It raises nothing when an agent
// on the Issue waits (its own request stands) or the record already holds that text, so a second window's relay of the same state
// writes nothing. An Issue the Collection does not list is read through the Daemon first, as for ending a finished Background
// agent, and again when the Issues change (reread); the answer runs the pass again.
func raiseExitedAttention(m Model, cmds []Cmd, address string, reread bool) (Model, []Cmd) {
	before := slices.Clone(m.AgentGone)
	var undecided []string
	exited := slices.Clone(m.AgentGone)
	for _, e := range m.AgentMapping {
		if e.PaneBlock == m.PaneBlock && agentExited(m.Agents.States, e.Block) {
			exited = append(exited, e)
		}
	}
	for _, e := range exited {
		// The exit request is written to the agent's own daemon: it stays until the Pane is back on it (AgentGone keeps the entry).
		if m.onOtherDaemon(e) {
			continue
		}
		if m.agentWaitingOn(e.IssueUID) {
			m.AgentGone = m.withoutGone(e)
			continue
		}
		project := m.projectOf(e)
		if project == 0 {
			m.AgentGone = m.withoutGone(e)
			continue
		}
		status := m.issueStatus(e.IssueUID)
		if status == "" && slices.Contains(m.AgentClose.unreadable, e.IssueUID) {
			m.AgentGone = m.withoutGone(e)
			undecided = append(undecided, e.Block)
			continue
		}
		if status == "" || (reread && m.issueByUID(e.IssueUID) == nil) {
			m, cmds = readIssueStatus(m, cmds, project, e.IssueUID)
			continue
		}
		m.AgentGone = m.withoutGone(e)
		message := agentExitedMessage(e.IssueRef)
		if status == "closed" || slices.ContainsFunc(m.AgentAttention, func(r RaisedAttention) bool {
			return r.UID == e.IssueUID && r.Message == message && (!r.GaveUp || slices.Contains(r.Tried, e.Block))
		}) {
			continue
		}
		m, cmds = putRaise(m, cmds, e.IssueUID, project, e.Teammate, address, message, "", true)
		if i := m.raisedIndex(e.IssueUID); i >= 0 {
			m.AgentAttention[i].Tried = append(slices.Clone(m.AgentAttention[i].Tried), e.Block)
		}
	}
	return m, m.confirmExited(before, cmds, undecided)
}

// retryExitRaises writes again the exit request kata failed, from its record: the agent's entry may be gone (AgentGone trimmed, the
// mapping pruned) by the next pass. Up to maxExitRaiseRetries times; one whose Issue closed or whose agent waits is not raised.
func retryExitRaises(m Model, cmds []Cmd, address string) (Model, []Cmd) {
	for _, r := range slices.Clone(m.AgentAttention) {
		if r.Exited && r.Failed && !r.GaveUp && !m.heldRaise(r) && m.issueStatus(r.UID) != "closed" && !m.agentWaitingOn(r.UID) {
			m, cmds = putRaise(m, cmds, r.UID, r.ProjectID, r.Teammate, address, r.Message, "", true)
		}
	}
	return m, cmds
}

func (m Model) withoutGone(e AgentEntry) []AgentEntry {
	if !slices.ContainsFunc(m.AgentGone, func(g AgentEntry) bool { return g.Block == e.Block }) {
		return m.AgentGone
	}
	return slices.DeleteFunc(slices.Clone(m.AgentGone), func(g AgentEntry) bool { return g.Block == e.Block })
}

func readIssueStatus(m Model, cmds []Cmd, project int64, uid string) (Model, []Cmd) {
	if m.issueByUID(uid) == nil && !slices.Contains(m.AgentClose.reading, uid) && !slices.Contains(m.AgentClose.unreadable, uid) {
		m.AgentClose.reading = append(slices.Clone(m.AgentClose.reading), uid)
		cmds = append(cmds, ReadAgentIssue{Connection: m.Connection, Workspace: m.Workspace, ProjectID: project, UID: uid})
	}
	return m, cmds
}

// readExitedIssues reads again the status of an Issue holding an exit request the Collection does not list (while its status is
// not known, and when the Issues change), so closing the Issue clears the request though no agent entry is left to ask about it.
func readExitedIssues(m Model, cmds []Cmd, reread bool) (Model, []Cmd) {
	for _, r := range m.AgentAttention {
		if r.Exited && m.issueByUID(r.UID) == nil && (reread || m.issueStatus(r.UID) == "") {
			m, cmds = readIssueStatus(m, cmds, r.ProjectID, r.UID)
		}
	}
	return m, cmds
}

func (m Model) seenWaiting(r RaisedAttention) []string {
	seen := r.Seen
	for _, e := range m.AgentMapping {
		if e.IssueUID != r.UID || !agentWaiting(m.Agents.States, e.Block) {
			continue
		}
		for _, s := range m.Agents.States {
			if text := agentAttentionMessage(s.LastMessage); s.Block == e.Block && !slices.Contains(seen, text) {
				seen = append(slices.Clone(seen), text)
			}
		}
	}
	return seen
}

// sender is who a request of this Pane reads as written by: the sender kata reported on the record's raise, else on any answered
// raise of this connection, else the actor a Pane writes as (the credential's account on a daemon that verifies senders).
func (m Model) sender(from string) string { return cmp.Or(from, m.agentSender, m.MessageActor()) }

func (m Model) clearOf(r RaisedAttention, address string) ClearAgentAttention {
	return ClearAgentAttention{Connection: m.Connection, Workspace: m.Workspace, ProjectID: r.ProjectID, UID: r.UID, Actor: m.Actor, From: m.sender(r.From), Address: address, Messages: r.messages()}
}

// QuitAgentAttention is what a quitting Pane still owes: the clears of the requests it raised, except where another Pane's
// mapped agent on the Issue still waits. The clear of an Issue with writes still out also takes their words (an older raise out
// may land after the record's), and one with no record (its raise was cleared before kata answered it, and kata may apply the
// raise after that clear) takes only those.
func (m Model) QuitAgentAttention() []Cmd {
	address, err := m.InboxAddress()
	if err != nil || m.ReadOnly {
		return nil
	}
	var cmds []Cmd
	for _, r := range m.AgentAttention {
		if !m.agentWaitingOnOthers(r.UID) && !m.heldRaise(r) {
			c := m.clearOf(r, address)
			if i := slices.IndexFunc(m.agentWrites, func(w agentWrite) bool { return w.UID == r.UID }); i >= 0 {
				for _, word := range m.agentWrites[i].Words {
					if !slices.Contains(c.Messages, word) {
						c.Messages = append(c.Messages, word)
					}
				}
			}
			cmds = append(cmds, c)
		}
	}
	for _, w := range m.agentWrites {
		if !m.raised(w.UID) && !m.agentWaitingOnOthers(w.UID) {
			cmds = append(cmds, ClearAgentAttention{Connection: m.Connection, Workspace: m.Workspace, ProjectID: w.ProjectID, UID: w.UID, Actor: m.Actor, From: m.sender(""), Address: address, Messages: w.Words})
		}
	}
	return cmds
}

// QuitHeldClears is what a quitting Pane keeps for the daemons it cannot reach: the clears of the requests raised on another daemon
// than the one it is on, written to agents.json to run when a Pane is on that daemon again. Nothing is returned when none is held.
func (m Model) QuitHeldClears() HoldAgentClears {
	address, err := m.InboxAddress()
	if err != nil {
		return HoldAgentClears{}
	}
	var held HoldAgentClears
	for _, r := range m.AgentAttention {
		if m.heldRaise(r) && !m.agentWaitingOnOthers(r.UID) {
			c := m.clearOf(r, address)
			held.Clears = append(held.Clears, PendingClear{DaemonUID: r.DaemonUID, DaemonName: r.DaemonName, ProjectID: r.ProjectID, IssueUID: r.UID,
				Actor: c.Actor, From: c.From, Address: c.Address, Messages: c.Messages})
		}
	}
	return held
}

func (m Model) agentWaitingOnOthers(uid string) bool {
	for _, e := range m.AgentMapping {
		if e.IssueUID == uid && e.PaneBlock != m.PaneBlock && agentWaiting(m.Agents.States, e.Block) {
			return true
		}
	}
	return false
}

// agentAttentionWritten notes kata's answer to a raise or a clear, failed or not (writeAnswered). A raise answered with a sender
// sets it on the Pane's record; when the record is gone by then (the clear went out before the answer and may have reached kata
// first) the request it left is cleared again as the sender kata wrote, counted before the answer so its Issue's writes never
// read as all answered in between. The clear is guarded on sender and message, so a redundant one costs a write.
func agentAttentionWritten(m Model, msg AgentAttentionWritten) (Model, []Cmd) {
	var cmds []Cmd
	if msg.NotSent {
		return writeAnswered(m, msg.UID, false)
	}
	// kata holds, or after a failure may hold, the words that went out, which the record's clear then has to take.
	if msg.Written != "" {
		if i := m.raisedIndex(msg.UID); i >= 0 && !slices.Contains(m.AgentAttention[i].Seen, msg.Written) {
			m.AgentAttention = slices.Clone(m.AgentAttention)
			m.AgentAttention[i].Seen = append(slices.Clone(m.AgentAttention[i].Seen), msg.Written)
		}
		m = m.writing(msg.UID, msg.Raise.ProjectID, false, msg.Written)
	}
	if msg.Err == nil && !msg.Clear && msg.From != "" {
		m.agentSender = msg.From
		if i := m.raisedIndex(msg.UID); i >= 0 {
			m.AgentAttention = slices.Clone(m.AgentAttention)
			m.AgentAttention[i].From = msg.From
		} else {
			r := msg.Raise
			words := cmp.Or(msg.Written, r.Message)
			cmds = append(cmds, ClearAgentAttention{Connection: m.Connection, Workspace: m.Workspace, ProjectID: r.ProjectID, UID: msg.UID, Actor: m.Actor, From: msg.From, Address: r.Address, Messages: []string{words}})
			m = m.writing(msg.UID, r.ProjectID, true, words)
		}
	}
	m = m.learnReadOnly(msg.Err)
	repeated := false
	if msg.Err != nil && !msg.Clear {
		if i := m.raisedIndex(msg.UID); i >= 0 && m.AgentAttention[i].Exited && m.AgentAttention[i].Message == msg.Raise.Message {
			m.AgentAttention = slices.Clone(m.AgentAttention)
			m.AgentAttention[i].Failed = true
			m.AgentAttention[i].Fails++
			repeated = m.AgentAttention[i].Fails > 1
			if m.AgentAttention[i].Fails > maxExitRaiseRetries {
				m.AgentAttention[i].GaveUp = true
			}
		}
	}
	m, read := writeAnswered(m, msg.UID, true)
	cmds = append(cmds, read...)
	// A retry that fails again says nothing more than the first failure did, and a write that went out before the Pane learned
	// the connection is read-only says nothing.
	if msg.Err != nil && !repeated && !errors.Is(msg.Err, ErrReadOnly) {
		verb := "raise"
		if msg.Clear {
			verb = "clear"
		}
		return m.fail(Cannot(verb, "the Attention request for an agent", msg.Err)), cmds
	}
	return m, cmds
}
