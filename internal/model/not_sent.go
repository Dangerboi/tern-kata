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
	if refused && refusal.cardless {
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
		if !msg.NotSent || msg.Quick != nil { // a quick create holds no card: its failure keeps the draft (quick_create.go)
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
	case AgentAddressCleared:
		if !msg.NotSent {
			return m, false
		}
		// The clear was not sent: the mark goes, so the sweep asks again once the Pane is on the agent's daemon.
		clears := m.clonedGoneAgentClears()
		delete(clears, msg.Block)
		m.goneAgentClears = clears
	case AgentStarted:
		if !msg.NotSent {
			return m, false
		}
	case TeamStarted:
		if !msg.NotSent {
			return m, false
		}
	case TeamsDriven:
		if !msg.NotSent {
			return m, false
		}
		m.teamDrive = teamDriveState{}
	case CrunchStarted:
		if !msg.NotSent {
			return m, false
		}
		m.crunchOut = nil
	case CrunchStateSet:
		if !msg.NotSent {
			return m, false
		}
		m.crunchOut, m.Crunch.Saving = nil, false
	case CrunchSettled:
		if !msg.NotSent {
			return m, false
		}
		m.CrunchPage.Sending = false
	case CrunchDriven:
		if !msg.NotSent {
			return m, false
		}
		m.crunchDrive = teamDriveState{}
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
	add(m.TokenForm.Open && !m.TokenForm.Saving && !m.TokenForm.Done && strings.TrimSpace(m.TokenForm.Values.Name) != "", "a token")
	add(m.ProjectForm.Open && !m.ProjectForm.Saving && m.typedSinceOpen(CardProject, m.ProjectForm.Name), "a Project name")
	add(m.Crunch.Open && m.Crunch.Values != crunchDefaults, "a Crunch run's options")
	// A send that is out was handed off: its failure is named when it arrives.
	own := m.CrunchPage.Own
	add(own.Open && !m.CrunchPage.Sending && strings.TrimSpace(own.Text) != "", "the answer to question "+own.ID)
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
	issue := m.fieldIssue()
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
		notice += "; " + wordList(capped(refused)) + verb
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

// outcome is how a write ended, as far as its answer says.
type outcome int

const (
	// landed is an answer that says nothing went wrong.
	landed outcome = iota
	// refusedUnsent is a write the Gateway did not send because the Pane had switched daemons.
	refusedUnsent
	// failedOutcome is a write that failed.
	failedOutcome
	// unknownOutcome is a write that failed or ended in a way that may have changed something.
	unknownOutcome
	// guardedOutcome is a write that wrote nothing because what it guarded had changed.
	guardedOutcome
)

func outcomeFor(notSent bool, err error, unknown, guarded bool) outcome {
	switch {
	case notSent:
		return refusedUnsent
	case unknown:
		return unknownOutcome
	case err != nil:
		return failedOutcome
	case guarded:
		return guardedOutcome
	}
	return landed
}

// outcomeOf reads what the answer to a write says without building any words: the connection it was asked on, how it ended and its
// failure. ok is false for an answer that is not a write's.
func outcomeOf(msg Msg) (connection int, how outcome, err error, ok bool) {
	switch msg := msg.(type) {
	case DraftFailed:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, msg.Record.Unknown, false), msg.Err, true
	case IssueCreated:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case CloseResultMsg:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, msg.Record.Unknown, false), msg.Err, true
	case ProjectMoveAnswer:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, msg.Conflict), msg.Err, true
	case FieldWritten:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, msg.Record.Unknown, false), msg.Err, true
	case FileAttached:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case AttachmentUnlinked:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case CrunchSettled:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case CrunchStarted:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, msg.Existing != nil), msg.Err, true
	case CrunchStateSet:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case CrunchDriven:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case DatesResultMsg:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, msg.Record.Unknown, false), msg.Err, true
	case IssueDeleted:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, msg.Record.Unknown, false), msg.Err, true
	case IssueRestored:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case RecurrenceResultMsg:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, msg.Changed != nil), msg.Err, true
	case ProjectSaved:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case TokenRevoked:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case JobWritten:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, msg.Changed != nil), msg.Err, true
	case WorkflowWritten:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, msg.Workflow == nil && msg.Current != nil), msg.Err, true
	case AgentMessageSent:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case ChangeUndone:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, msg.Result == UndoUnknown, msg.Result == UndoConflict), msg.Err, true
	case JobRunAsked:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case RunCancelAsked:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case RunReaped:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case AgentRecordForgotten:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case AgentHandedOff:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case AgentStarted:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case TeamStarted:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case TeamsDriven:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case BoardCardMoved:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, len(msg.Landed) > 0, msg.Conflict), msg.Err, true
	case AttentionCleared:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, msg.Changed), msg.Err, true
	case KataDaemonRestarted:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case EmbeddingsTurnedOn:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case TokenCreated:
		return msg.Connection, outcomeFor(msg.NotSent, msg.Err, false, false), msg.Err, true
	case DraftConflict:
		return msg.Connection, guardedOutcome, nil, true
	}
	return 0, landed, nil, false
}

// refusal is what a not-sent answer was for: how to word it ("the handoff of abcd to a person"), and whether the action has no card
// that keeps it (so the switch Notice must name it).
type refusal struct {
	phrase   string
	cardless bool
}

// doing words the start or change that is out: "pausing the Crunch run work#r".
func (s crunchSent) doing() string {
	return map[string]string{"start": "starting ", "continue": "continuing ", "pause": "pausing ", "stop": "stopping "}[s.verb] + s.thing
}

// crunchPhrase words the start or change answered on connection: the one out, or for a late answer the one the switch forgot.
func (m Model) crunchPhrase(connection int, unknown string) string {
	switch {
	case connection == m.Connection && m.crunchOut != nil:
		return m.crunchOut.doing()
	case connection != m.Connection && m.old != nil && m.old.crunch != "":
		return m.old.crunch
	}
	return unknown
}

// refusalOf words the not-sent answer msg. It reports false for any answer that is not one.
func refusalOf(m Model, msg Msg) (refusal, bool) {
	if _, how, _, ok := outcomeOf(msg); !ok || how != refusedUnsent {
		return refusal{}, false
	}
	phrase, cardless := phraseOf(m, msg)
	return refusal{phrase, cardless}, true
}

// tokenNameTyped is the name the token card holds, or the one it held before the last switch.
func (m Model) tokenNameTyped() string {
	if name := strings.TrimSpace(m.TokenForm.Values.Name); name != "" {
		return name
	}
	if m.old != nil {
		return m.old.tokenName
	}
	return ""
}

// phraseOf words what the write whose answer is msg was for, and whether it has no card. It builds words, so it runs only for an
// answer that needs them.
func phraseOf(m Model, msg Msg) (string, bool) {
	ref := m.refOf
	switch msg := msg.(type) {
	case DraftFailed:
		return "the draft saved to " + ref(msg.UID), false
	case IssueCreated:
		return "the new Issue", false
	case CloseResultMsg:
		if msg.Reopen {
			return "the reopen of " + ref(msg.UID), true
		}
		card := m.CloseForm.Open && m.CloseForm.UID == msg.UID
		return "the close of " + ref(msg.UID), !card
	case ProjectMoveAnswer:
		return "the move of " + ref(msg.UID) + " to another Project", false
	case FieldWritten:
		return "the change to " + ref(msg.UID), false
	case FileAttached:
		return "the attachment to " + ref(msg.UID), false
	case AttachmentUnlinked:
		return "the unlink of " + msg.Name + " from " + ref(msg.UID), msg.FromQuestion
	case DatesResultMsg:
		return "the date change to " + ref(msg.UID), false
	case IssueDeleted:
		return "the delete of " + ref(msg.UID), false
	case IssueRestored:
		return "the restore of " + ref(msg.UID), false
	case RecurrenceResultMsg:
		return "the recurrence change to " + ref(msg.UID), false
	case ProjectSaved:
		return "the new Project", false
	case TokenRevoked:
		return "the revoke of token " + strconv.FormatInt(msg.ID, 10), false
	case JobWritten:
		return m.jobPhrase(msg), m.Jobs.Writing == msg.UID && !m.JobForm.Saving && !m.Backfill.Saving
	case WorkflowWritten:
		name := cmp.Or(msg.Name, msg.UID)
		switch msg.Op {
		case WorkflowOpArchive:
			return fmt.Sprintf("archiving workflow %q", name), true
		case WorkflowOpRestore:
			return fmt.Sprintf("restoring workflow %q", name), true
		}
		return fmt.Sprintf("saving workflow %q", name), false
	case AgentMessageSent:
		return "the message to an agent", false
	case ChangeUndone:
		phrase := "the undo"
		if entry, found := m.Undo.entry(msg.EntryID); found {
			phrase += " of " + m.undoTarget(entry, "")
		} else if m.old != nil && m.old.undos[msg.EntryID] != "" {
			phrase += " of " + m.old.undos[msg.EntryID]
		}
		return phrase, true
	case JobRunAsked:
		return fmt.Sprintf("the request to run %q", msg.JobName), true
	case RunCancelAsked:
		return "the request to cancel a run", true
	case RunReaped:
		return "marking a run unknown", true
	case CrunchStarted:
		return m.crunchPhrase(msg.Connection, "starting a Crunch run"), true
	case CrunchStateSet:
		return m.crunchPhrase(msg.Connection, "changing a Crunch run"), true
	case CrunchDriven:
		return "driving the Crunch runs", true
	case CrunchSettled:
		// A card that is open holds what was written, which the switch names.
		if msg.QuestionID == "" {
			return "taking the Crunch recommendations", true
		}
		return "the answer to question " + msg.QuestionID, !m.CrunchPage.Own.Open
	case AgentRecordForgotten:
		return "forgetting the agent on " + msg.Host, true
	case AgentHandedOff:
		return "the handoff of " + ref(msg.UID) + " to a person", true
	case AgentStarted:
		return "starting an agent on " + m.RefOf(msg.IssueRef), true
	case TeamStarted:
		return "starting a team on " + m.RefOf(msg.IssueRef), true
	case TeamsDriven:
		if msg.Refused != "" {
			return msg.Refused, true
		}
		return "starting the next agent of a team", true
	case TokenCreated:
		if name := m.tokenNameTyped(); name != "" {
			return "creating token " + name, false
		}
		return "creating a token", false
	case DraftConflict:
		return "the draft saved to " + ref(msg.UID), false
	case BoardCardMoved:
		return "moving card " + ref(msg.UID), true
	case AttentionCleared:
		return "marking " + ref(msg.UID) + " handled", true
	case KataDaemonRestarted:
		return "the daemon restart", true
	case EmbeddingsTurnedOn:
		return "turning on search by meaning", true
	}
	return "", false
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
	if name == "" && m.old != nil {
		name = m.old.jobs[msg.UID]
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

// lateAnswer is a write's answer that arrived after the switch was stepped, from the connection the Pane just left: a refusal, a
// failure, an unknown outcome or a write its guard stopped. The switch could not name it, and nothing of the answer is applied.
type lateAnswer struct {
	phrase string
	how    outcome
	reason string
}

// lateOutcome reads msg as a late answer: one asked on exactly the previous connection that did not land. A success says nothing. An
// answer that is two or more switches late is not named: the Pane has kept no names for it.
func lateOutcome(m Model, msg Msg) (lateAnswer, bool) {
	connection, how, err, ok := outcomeOf(msg)
	if !ok || connection != m.Connection-1 || how == landed {
		return lateAnswer{}, false
	}
	phrase, _ := phraseOf(m, msg)
	late := lateAnswer{phrase: phrase, how: how}
	if how == failedOutcome {
		late.reason = Reason(err)
	}
	return late, true
}

// sentence is what a late answer says once it is not a refusal: the write's phrase and how it ended on the old daemon.
func (a lateAnswer) sentence() string {
	switch a.how {
	case unknownOutcome:
		return upperFirst(a.phrase) + " was sent to the old daemon: the outcome is unknown."
	case guardedOutcome:
		return upperFirst(a.phrase) + " was not done on the old daemon: it had changed."
	}
	return upperFirst(a.phrase) + " (" + a.reason + ") failed on the old daemon."
}

// late shows a late answer in a Notice in the failure tone, since something asked was not done. It follows the switch's own Notice
// while that is still the Notice, and a failure Notice of the new connection it finds is kept before it, never replaced. A failed
// switch's Notice is neither: the late text stands alone. Answers that arrive one after another share the Notice while it shows;
// once it was replaced or dismissed, the next starts a list of its own.
func (m Model) late(a lateAnswer) Model {
	if m.lateShown == "" || m.Notice != m.lateShown {
		m.lateNotSent, m.lateFailed, m.lateBase = nil, nil, ""
		switch {
		case m.Notice == m.switchNotice && m.switchNotice != "":
			m.lateBase = m.switchNotice
		case m.Notice != "" && m.NoticeKind == NoticeFail && m.Notice != m.failedSwitch:
			m.lateBase = m.Notice
		}
	}
	if a.how == refusedUnsent {
		if !slices.Contains(m.lateNotSent, a.phrase) {
			m.lateNotSent = append(slices.Clip(m.lateNotSent), a.phrase)
		}
	} else if item := a.sentence(); !slices.Contains(m.lateFailed, item) {
		m.lateFailed = append(slices.Clip(m.lateFailed), item)
	}
	var sentences []string
	if n := len(m.lateNotSent); n > 0 {
		verb := " was"
		if n > 1 {
			verb = " were"
		}
		sentences = append(sentences, upperFirst(wordList(capped(m.lateNotSent)))+verb+" not sent: the Pane had switched daemons.")
	}
	others := m.lateFailed
	if len(others) > maxNamedRefusals {
		others = append(slices.Clone(others[:maxNamedRefusals]), fmt.Sprintf("%d more did not finish on the old daemon.", len(others)-maxNamedRefusals))
	}
	sentences = append(sentences, others...)
	text := strings.Join(sentences, " ")
	if m.lateBase != "" {
		text = m.lateBase + " " + text
	}
	m = m.fail(text)
	m.lateShown = m.Notice
	return m
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// sameTerms takes one form's terms and its error and returns the check that another's are the same: a form that cannot yet be read
// as terms matches one that cannot be read for the same reason.
func sameTerms[T any](a T, errA error) func(T, error) bool {
	return func(b T, errB error) bool {
		return fmt.Sprint(errA) == fmt.Sprint(errB) && reflect.DeepEqual(a, b)
	}
}

// oldNames is what the Pane called things before the last switch cleared them, so a refusal or failure that arrives afterwards can still
// say which Issue, job or undo it was for. The next switch replaces it.
type oldNames struct {
	refs  map[string]string
	jobs  map[string]string
	undos map[uint64]string
	// tokenName is the name the token card held.
	tokenName string
	// crunch is the start or resume of a Crunch run that had not answered.
	crunch string
}

// issueRef is how a Notice names the Issue: its project#id, else its short id.
func (m Model) issueRef(issue *Issue) string {
	switch {
	case issue.QualifiedID != "":
		return m.RefOf(issue.QualifiedID)
	case issue.ShortID != "":
		return issue.ShortID
	}
	return issue.UID
}

// refOf names the Issue with uid, as it was before the last switch when the Pane no longer holds it, else by its uid.
func (m Model) refOf(uid string) string {
	if issue := m.issueByUID(uid); issue != nil {
		return m.issueRef(issue)
	}
	for _, r := range m.Attention.Requests {
		if r.IssueUID == uid && r.ShortID != "" {
			return m.RefName(r.ProjectName, r.ShortID)
		}
	}
	for _, entries := range [][]AgentEntry{m.AgentMapping, m.AgentGone} {
		for _, e := range entries {
			if e.IssueUID == uid && e.IssueRef != "" {
				return m.RefOf(e.IssueRef)
			}
		}
	}
	if m.old != nil {
		if ref, ok := m.old.refs[uid]; ok {
			return ref
		}
	}
	return uid
}

// namesBefore snapshots the names a late answer may need, before a switch clears the Pane.
func (m Model) namesBefore() *oldNames {
	old := &oldNames{refs: make(map[string]string, len(m.Issues)+1), jobs: map[string]string{}, undos: map[uint64]string{}}
	note := func(uid string) {
		if ref := m.refOf(uid); ref != uid {
			old.refs[uid] = ref
		}
	}
	for i := range m.Issues {
		note(m.Issues[i].UID)
	}
	if issue := m.shownIssue(); issue != nil {
		note(issue.UID)
	}
	for _, r := range m.Attention.Requests {
		note(r.IssueUID)
	}
	for _, entries := range [][]AgentEntry{m.AgentMapping, m.AgentGone} {
		for _, e := range entries {
			note(e.IssueUID)
		}
	}
	old.tokenName = strings.TrimSpace(m.TokenForm.Values.Name)
	if sent := m.crunchOut; sent != nil {
		old.crunch = sent.doing()
	}
	for _, job := range m.Jobs.Jobs {
		old.jobs[job.UID] = job.Name
	}
	for _, e := range m.Undo.Entries {
		old.undos[e.ID] = m.undoTarget(e, "")
	}
	return old
}

// capped is items, or the first maxNamedRefusals of them and the count of the rest ("one, two, three and 2 more").
func capped(items []string) []string {
	if len(items) <= maxNamedRefusals {
		return items
	}
	return append(slices.Clone(items[:maxNamedRefusals]), fmt.Sprintf("%d more", len(items)-maxNamedRefusals))
}
