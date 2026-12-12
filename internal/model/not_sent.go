package model

import (
	"fmt"
	"slices"
	"strings"
)

// A write the Gateway refused because the Pane switched daemons meanwhile is answered NotSent. The switch's own answer follows it, and
// that resets every card, so a not-sent answer only lets go of what the write held (a Saving flag, a mark, a pending count) and
// shows no failure, asks no read and retries nothing. What the person typed stays in its card until the switch drops it, and the
// switch's Notice names it. A write with no card to hold its text is remembered in notSent, which that Notice names too.

// notSentAnswer lets go of what the not-sent write msg held. It reports false for any other answer. It runs after staleConnection, so
// msg was asked on the connection the Pane holds.
func notSentAnswer(m Model, msg Msg) (Model, bool) {
	switch msg := msg.(type) {
	case DraftFailed:
		if !msg.NotSent {
			return m, false
		}
		if draft, ok := m.Drafts[msg.UID]; ok {
			draft.Saving = false
			m = putDraft(m, msg.UID, draft)
		}
	case IssueCreated:
		if !msg.NotSent {
			return m, false
		}
		m.Create.Saving = false
	case CloseResultMsg:
		if !msg.NotSent {
			return m, false
		}
		if m.CloseForm.UID == msg.UID {
			m.CloseForm.Saving = false
		}
	case ProjectMoveAnswer:
		if !msg.NotSent {
			return m, false
		}
		// The card keeps its target and its preview, whichever request was refused: nothing was learned about the move.
		f := &m.MoveProject
		if f.Open && f.Sending && f.UID == msg.UID && f.Target.UID == msg.ToProjectUID {
			f.Sending = false
		}
	case FieldWritten:
		if !msg.NotSent {
			return m, false
		}
		m = fieldNotSent(m, msg.UID)
	case FileAttached:
		if !msg.NotSent {
			return m, false
		}
		m = fieldNotSent(m, msg.UID)
	case AttachmentUnlinked:
		if !msg.NotSent {
			return m, false
		}
		if !msg.FromQuestion {
			m = fieldNotSent(m, msg.UID)
		}
	case DatesResultMsg:
		if !msg.NotSent {
			return m, false
		}
		if m.DatesForm.UID == msg.UID {
			m.DatesForm.Saving = false
		}
	case IssueDeleted:
		if !msg.NotSent {
			return m, false
		}
		if m.DeleteForm.UID == msg.UID {
			m.DeleteForm.Saving = false
		}
	case IssueRestored:
		if !msg.NotSent {
			return m, false
		}
		if f := &m.FieldForm; f.Open && f.Action == RestoreDeletedAction && f.Found != nil && f.Found.UID == msg.UID {
			f.Saving = false
		}
	case RecurrenceResultMsg:
		if !msg.NotSent {
			return m, false
		}
		if m.RecurrenceForm.UID == msg.UID {
			m.RecurrenceForm.Saving, m.RecurrenceForm.Stopping = false, false
		}
	case ProjectSaved:
		if !msg.NotSent {
			return m, false
		}
		m.ProjectForm.Saving = false
	case TokenRevoked:
		if !msg.NotSent {
			return m, false
		}
		if m.RevokeCard.Open && m.RevokeCard.Token.ID == msg.ID {
			m.RevokeCard.Saving = false
		}
	case JobWritten:
		if !msg.NotSent {
			return m, false
		}
		switch {
		case m.JobForm.Open && m.JobForm.Saving && m.JobForm.UID == msg.UID:
			m.JobForm.Saving = false
		case m.Backfill.Open && m.Backfill.Saving && m.Jobs.Writing == msg.UID:
			m.Backfill.Saving = false
			m.Jobs.Writing = ""
		case m.Jobs.Writing == msg.UID:
			m.Jobs.Writing = ""
		}
	case WorkflowWritten:
		if !msg.NotSent {
			return m, false
		}
		if card := &m.Workflows.Card; msg.Op == WorkflowOpSave && card.Open && card.Saving {
			card.Saving = false
		}
	case AgentMessageSent:
		if !msg.NotSent {
			return m, false
		}
		m = messageNotSent(m, msg)
	case ChangeUndone:
		if !msg.NotSent {
			return m, false
		}
		m.Undo.InFlight = false
		if m.CloseForm.Open && msg.EntryID != 0 && m.CloseForm.UndoEntry == msg.EntryID {
			m.CloseForm.Saving = false
		}
	case JobRunAsked:
		if !msg.NotSent {
			return m, false
		}
		m = m.refused(fmt.Sprintf("the request to run %q", msg.JobName))
	case RunCancelAsked:
		if !msg.NotSent {
			return m, false
		}
		m = m.refused("the request to cancel a run")
	case RunReaped:
		if !msg.NotSent {
			return m, false
		}
		if at := slices.IndexFunc(m.Runs.reaping, func(r reapMark) bool { return r.token == msg.Token }); at >= 0 {
			m.Runs.reaping = slices.Delete(slices.Clone(m.Runs.reaping), at, at+1)
			m = m.refused("marking a run unknown")
		}
	case AgentRecordForgotten:
		if !msg.NotSent {
			return m, false
		}
		m = m.refused("forgetting the agent on " + msg.Host)
	case AgentHandedOff:
		if !msg.NotSent {
			return m, false
		}
		ref := msg.UID
		if issue := m.issueByUID(msg.UID); issue != nil {
			ref = issue.ShortID
		}
		m = m.refused("the handoff of " + ref + " to a person")
	default:
		return m, false
	}
	return m, true
}

// fieldNotSent lets go of the Field card's write to the Issue uid.
func fieldNotSent(m Model, uid string) Model {
	if m.FieldForm.UID == uid {
		m.FieldForm.Saving = false
	}
	return m
}

// messageNotSent counts a refused message as answered: a card's message keeps its text until the switch, and a broadcast target counts as
// answered so the card does not wait for it. A broadcast the person did not type (the wrap-up sweep) has no text for the switch Notice
// to name, so the refusal is named there.
func messageNotSent(m Model, msg AgentMessageSent) Model {
	f := &m.AgentMessage
	if !f.Open || !f.Sending {
		return m
	}
	if !f.Broadcast {
		if f.IssueUID == msg.UID {
			f.Sending = false
		}
		return m
	}
	targets := slices.Clone(f.Targets)
	i := slices.IndexFunc(targets, func(t BroadcastTarget) bool {
		return t.Skipped == "" && !t.Answered && t.IssueUID == msg.UID && t.Address == msg.Address
	})
	if i < 0 {
		return m
	}
	targets[i].Answered, targets[i].Skipped = true, "Not sent: the Pane switched daemons."
	f.Targets = targets
	if !slices.ContainsFunc(targets, func(t BroadcastTarget) bool { return t.Skipped == "" && !t.Answered }) {
		f.Sending, f.Outcome = false, true
	}
	if strings.TrimSpace(f.Text) == "" {
		m = m.refused("the message to its agents")
	}
	return m
}

// refused remembers an action the Gateway did not send and that has no card to show it, for the switch Notice. Each is named once.
func (m Model) refused(what string) Model {
	if !slices.Contains(m.notSent, what) {
		m.notSent = append(slices.Clip(m.notSent), what)
	}
	return m
}

// typedWork lists the work typed into cards that a daemon switch drops: the Drafts as a count, then each other card that holds
// something typed, in words that follow "dropped". A card that opens with the stored value in it (a job, a recurrence) counts while
// it is open, since the Pane cannot tell what was changed.
func (m Model) typedWork() []string {
	var work []string
	if n := len(m.Drafts); n > 0 {
		work = append(work, Count(n, "unsent draft", ""))
	}
	add := func(typed bool, what string) {
		if typed {
			work = append(work, what)
		}
	}
	c := m.Create
	add(c.Open && c.Title+c.Editor.Text != "", "a new Issue")
	add(m.CloseForm.Open && strings.TrimSpace(m.CloseForm.Values.Message) != "", "a close message")
	j := m.JobForm
	add(j.Open && (j.Change || strings.TrimSpace(j.Name+j.Prompt+j.Title+j.Body+j.Message) != ""), "a job")
	w := m.Workflows.Card
	add(w.Open && w.Form.snapshot() != w.Start, "a workflow")
	add(m.AgentMessage.Open && strings.TrimSpace(m.AgentMessage.Text) != "", "a message")
	add(m.FieldForm.Open && strings.TrimSpace(m.FieldForm.Value) != "", "a field edit")
	add(m.DatesForm.Open && m.DatesForm.Text != m.DatesForm.Prefill, "a date edit")
	add(m.RecurrenceForm.Open && !m.RecurrenceForm.Refused, "a recurrence")
	add(m.ProjectForm.Open && strings.TrimSpace(m.ProjectForm.Name) != "", "a Project name")
	return work
}

// maxNamedRefusals is how many refused actions the switch Notice names before it counts the rest.
const maxNamedRefusals = 3

// switchNotice is the Notice of a switch to the daemon called name: what the switch dropped of typed work, and the actions the
// Gateway did not send.
func switchNotice(name string, work, refused []string) string {
	notice := "Connected to " + oneLine(name)
	if len(work) > 0 {
		notice += " and dropped " + wordList(work)
	}
	if len(refused) > 0 {
		verb := " was not sent"
		if len(refused) > 1 {
			verb = " were not sent"
		}
		named := refused
		if len(named) > maxNamedRefusals {
			named = append(slices.Clone(named[:maxNamedRefusals]), fmt.Sprintf("%d more", len(refused)-maxNamedRefusals))
		}
		notice += "; " + wordList(named) + verb
	}
	return notice + "."
}

// wordList joins items as "a", "a and b" or "a, b and c".
func wordList(items []string) string {
	if len(items) == 1 {
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}
