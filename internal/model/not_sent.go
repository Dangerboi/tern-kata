package model

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// A write the Gateway refused because the Pane switched daemons meanwhile is answered NotSent. The switch's own answer follows it, and
// that resets every card, so a not-sent answer only lets go of what the write held (a Saving flag, a mark, a pending count) and
// shows no failure, asks no read and retries nothing. What the person typed stays in its card until the switch drops it, and the
// switch's Notice names it. A write with no card to hold its text is remembered in notSent, which that Notice names too.

// notSentAnswer lets go of what the not-sent write msg held. It reports false for any other answer. It runs after staleConnection, so
// msg was asked on the connection the Pane holds.
func notSentAnswer(m Model, msg Msg) (Model, bool) {
	refusal, refused := refusalOf(m, msg)
	m, ok := releaseNotSent(m, msg)
	if ok && refused && refusal.cardless {
		m = m.refused(refusal.phrase)
	}
	return m, ok
}

// releaseNotSent is notSentAnswer's release of the card or mark the write held.
func releaseNotSent(m Model, msg Msg) (Model, bool) {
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
	case FederationLeft:
		if !msg.NotSent {
			return m, false
		}
		m.Federation.Leaving = false
	case FederationEnrolled:
		if !msg.NotSent {
			return m, false
		}
		m.Federation.Enrolling = false
	case FederationSpokeNamed:
		if !msg.NotSent {
			return m, false
		}
		m.Federation.Name.Saving = false
	case JobRunAsked:
		if !msg.NotSent {
			return m, false
		}
	case RunCancelAsked:
		if !msg.NotSent {
			return m, false
		}
	case RunReaped:
		if !msg.NotSent {
			return m, false
		}
		if at := slices.IndexFunc(m.Runs.reaping, func(r reapMark) bool { return r.token == msg.Token }); at >= 0 {
			m.Runs.reaping = slices.Delete(slices.Clone(m.Runs.reaping), at, at+1)
		}
	case AgentRecordForgotten:
		if !msg.NotSent {
			return m, false
		}
	case AgentHandedOff:
		if !msg.NotSent {
			return m, false
		}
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

// typedWork lists the work typed into cards that a daemon switch drops: the Drafts as a count, then each other card whose content
// the person changed since it opened, in words that follow "dropped". A card whose write is being sent is not dropped: the write was
// handed off, and if the Gateway refuses it the refusal is named where it arrives.
func (m Model) typedWork() []string {
	var work []string
	drafts := 0
	for _, d := range m.Drafts {
		if !d.Saving {
			drafts++
		}
	}
	if drafts > 0 {
		work = append(work, Count(drafts, "unsent draft", ""))
	}
	add := func(typed bool, what string) {
		if typed {
			work = append(work, what)
		}
	}
	c := m.Create
	add(c.Open && !c.Saving && c.Title+c.Editor.Text != "", "a new Issue")
	add(m.CloseForm.Open && !m.CloseForm.Saving && strings.TrimSpace(m.CloseForm.Values.Message) != "", "a close message")
	add(m.JobForm.Open && !m.JobForm.Saving && m.jobFormChanged(), "a job")
	w := m.Workflows.Card
	add(w.Open && !w.Saving && w.Form.snapshot() != w.Start, "a workflow")
	add(m.AgentMessage.Open && !m.AgentMessage.Sending && m.typedSinceOpen(CardAgentMessage, m.AgentMessage.Text), "a message")
	add(m.FieldForm.Open && !m.FieldForm.Saving && m.typedSinceOpen(CardField, m.FieldForm.Value), "a field edit")
	add(m.DatesForm.Open && !m.DatesForm.Saving && m.DatesForm.Text != m.DatesForm.Prefill, "a date edit")
	add(m.RecurrenceForm.Open && !m.RecurrenceForm.Saving && m.recurrenceFormChanged(), "a recurrence")
	add(m.ProjectForm.Open && !m.ProjectForm.Saving && m.typedSinceOpen(CardProject, m.ProjectForm.Name), "a Project name")
	return work
}

// typedSinceOpen says a card holds text other than what it opened with; a card with no record of how it opened counts when it holds any.
func (m Model) typedSinceOpen(card Card, text string) bool {
	if opened, ok := m.openedWith[card]; ok {
		return text != opened
	}
	return strings.TrimSpace(text) != ""
}

// jobFormChanged says the Job card holds more than it opened with: a new job once it has a name or text, a job being changed once
// its terms differ from those of a card freshly opened on the job as it was read.
func (m Model) jobFormChanged() bool {
	f := m.JobForm
	if !f.Change {
		return strings.TrimSpace(f.Name+f.Prompt+f.Title+f.Body+f.Message) != ""
	}
	opened, ok := changeJobForm(f.ProjectID, f.Opened)
	if !ok {
		return true
	}
	return !sameTerms(f.terms())(opened.terms())
}

// recurrenceFormChanged says the Recurrence card's terms differ from those of a card freshly opened on the same Issue.
func (m Model) recurrenceFormChanged() bool {
	f := m.RecurrenceForm
	issue := closeIssue(m)
	if f.Refused || issue == nil || issue.UID != f.UID {
		return false
	}
	opened := newRecurrenceForm(m.Calendar, issue)
	if f.Change {
		opened = changeRecurrenceForm(m.Calendar, issue, f.Opened)
	}
	return !sameTerms(f.terms())(opened.terms())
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

// refusal is what a not-sent answer was for: the connection it was asked on, how to word it ("the handoff of abcd to a person"), and
// whether the action has no card that keeps it (so the switch Notice must name it).
type refusal struct {
	connection int
	phrase     string
	cardless   bool
}

// refusalOf words the not-sent answer msg. It reports false for any answer that is not one.
func refusalOf(m Model, msg Msg) (refusal, bool) {
	ref := func(uid string) string {
		if issue := m.issueByUID(uid); issue != nil && issue.ShortID != "" {
			return issue.ShortID
		}
		return uid
	}
	switch msg := msg.(type) {
	case DraftFailed:
		return refusal{msg.Connection, "the draft saved to " + ref(msg.UID), false}, msg.NotSent
	case IssueCreated:
		return refusal{msg.Connection, "the new Issue", false}, msg.NotSent
	case CloseResultMsg:
		if msg.Reopen {
			return refusal{msg.Connection, "the reopen of " + ref(msg.UID), true}, msg.NotSent
		}
		card := m.CloseForm.Open && m.CloseForm.UID == msg.UID
		return refusal{msg.Connection, "the close of " + ref(msg.UID), !card}, msg.NotSent
	case ProjectMoveAnswer:
		return refusal{msg.Connection, "the move of " + ref(msg.UID) + " to another Project", false}, msg.NotSent
	case FieldWritten:
		return refusal{msg.Connection, "the change to " + ref(msg.UID), false}, msg.NotSent
	case FileAttached:
		return refusal{msg.Connection, "the attachment to " + ref(msg.UID), false}, msg.NotSent
	case AttachmentUnlinked:
		return refusal{msg.Connection, "the unlink of " + msg.Name + " from " + ref(msg.UID), msg.FromQuestion}, msg.NotSent
	case DatesResultMsg:
		return refusal{msg.Connection, "the date change to " + ref(msg.UID), false}, msg.NotSent
	case IssueDeleted:
		return refusal{msg.Connection, "the delete of " + ref(msg.UID), false}, msg.NotSent
	case IssueRestored:
		return refusal{msg.Connection, "the restore of " + ref(msg.UID), false}, msg.NotSent
	case RecurrenceResultMsg:
		return refusal{msg.Connection, "the recurrence change to " + ref(msg.UID), false}, msg.NotSent
	case ProjectSaved:
		return refusal{msg.Connection, "the new Project", false}, msg.NotSent
	case TokenRevoked:
		return refusal{msg.Connection, "the revoke of token " + strconv.FormatInt(msg.ID, 10), false}, msg.NotSent
	case JobWritten:
		return refusal{msg.Connection, m.jobPhrase(msg), m.Jobs.Writing == msg.UID && !m.JobForm.Saving && !m.Backfill.Saving}, msg.NotSent
	case WorkflowWritten:
		name := cmp.Or(msg.Name, msg.UID)
		switch msg.Op {
		case WorkflowOpArchive:
			return refusal{msg.Connection, fmt.Sprintf("archiving workflow %q", name), true}, msg.NotSent
		case WorkflowOpRestore:
			return refusal{msg.Connection, fmt.Sprintf("restoring workflow %q", name), true}, msg.NotSent
		}
		return refusal{msg.Connection, fmt.Sprintf("saving workflow %q", name), false}, msg.NotSent
	case AgentMessageSent:
		return refusal{msg.Connection, "the message to an agent", false}, msg.NotSent
	case ChangeUndone:
		phrase := "the undo"
		if entry, found := m.Undo.entry(msg.EntryID); found {
			phrase += " of " + m.undoTarget(entry, "")
		}
		return refusal{msg.Connection, phrase, true}, msg.NotSent
	case JobRunAsked:
		return refusal{msg.Connection, fmt.Sprintf("the request to run %q", msg.JobName), true}, msg.NotSent
	case RunCancelAsked:
		return refusal{msg.Connection, "the request to cancel a run", true}, msg.NotSent
	case RunReaped:
		return refusal{msg.Connection, "marking a run unknown", true}, msg.NotSent
	case AgentRecordForgotten:
		return refusal{msg.Connection, "forgetting the agent on " + msg.Host, true}, msg.NotSent
	case AgentHandedOff:
		return refusal{msg.Connection, "the handoff of " + ref(msg.UID) + " to a person", true}, msg.NotSent
	}
	return refusal{}, false
}

// jobPhrase words a refused job write. A pause or resume from the Jobs Page is told by the job as the list still shows it.
func (m Model) jobPhrase(msg JobWritten) string {
	name := msg.Name
	var listed *CronJob
	for i := range m.Jobs.Jobs {
		if m.Jobs.Jobs[i].UID == msg.UID {
			listed = &m.Jobs.Jobs[i]
		}
	}
	if name == "" && listed != nil {
		name = listed.Name
	}
	job := "a job"
	if name != "" {
		job = fmt.Sprintf("job %q", name)
	}
	switch {
	case msg.Op == JobArchived:
		return "archiving " + job
	case msg.Op == JobRestored:
		return "restoring " + job
	case msg.Op == JobCreated:
		return "creating " + job
	case listed != nil && m.Jobs.Writing == msg.UID && !m.JobForm.Saving:
		if listed.Definition.Enabled {
			return "pausing " + job
		}
		return "resuming " + job
	}
	return "changing " + job
}

// lateRefused is the Notice of a refusal that arrived after the switch was stepped, when the switch's own Notice could not name
// it. Refusals that arrive one after another share one Notice.
func (m Model) lateRefused(phrase string) Model {
	if !slices.Contains(m.lateNotSent, phrase) {
		m.lateNotSent = append(slices.Clip(m.lateNotSent), phrase)
	}
	verb := " was"
	if len(m.lateNotSent) > 1 {
		verb = " were"
	}
	text := wordList(m.lateNotSent)
	text = strings.ToUpper(text[:1]) + text[1:] + verb + " not sent: the Pane had switched daemons."
	if m.switchNotice != "" && strings.HasPrefix(m.Notice, m.switchNotice) {
		text = m.switchNotice + " " + text
	}
	return m.say(text)
}

// sameTerms takes one form's terms and its error and returns the check that another's are the same: a form that cannot yet be read
// as terms matches one that cannot be read for the same reason.
func sameTerms[T any](a T, errA error) func(T, error) bool {
	return func(b T, errB error) bool {
		return fmt.Sprint(errA) == fmt.Sprint(errB) && reflect.DeepEqual(a, b)
	}
}
