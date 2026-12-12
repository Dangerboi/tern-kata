package model

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

// The writes the Pane asks of a daemon each answer NotSent when the Gateway did not send them because the Pane had switched
// daemons. The answer lets go of what the write held and shows no failure, asks no read and retries nothing.
func TestANotSentCardWriteReleasesItsCardAndShowsNoFailure(t *testing.T) {
	refused := errors.New("the daemon connection changed before the write was sent")
	saving := formCard{Open: true, Saving: true}
	tests := []struct {
		name     string
		model    Model
		answer   Msg
		released func(Model) bool
		quiet    func(Model) bool
	}{
		{
			name:     "draft",
			model:    Model{Drafts: map[string]Draft{"u1": {Saving: true}}},
			answer:   DraftFailed{UID: "u1", Err: refused, NotSent: true},
			released: func(m Model) bool { d, ok := m.Drafts["u1"]; return ok && !d.Saving },
			quiet:    func(m Model) bool { return m.Drafts["u1"].Err == nil },
		},
		{
			name:     "new Issue",
			model:    Model{Create: CreateState{Open: true, Draft: Draft{Saving: true}}},
			answer:   IssueCreated{Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.Create.Saving && m.Create.Open },
			quiet:    func(m Model) bool { return m.Create.Err == nil },
		},
		{
			name:     "close",
			model:    Model{CloseForm: CloseFormState{formCard: saving, UID: "u1"}},
			answer:   CloseResultMsg{UID: "u1", Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.CloseForm.Saving && m.CloseForm.Open },
			quiet:    func(m Model) bool { return m.CloseForm.Err == nil },
		},
		{
			name:     "move to a Project, the preview",
			model:    Model{MoveProject: MoveProjectState{Open: true, Sending: true, UID: "u1", Target: Project{UID: "p2", Name: "two"}}},
			answer:   ProjectMoveAnswer{UID: "u1", ToProjectUID: "p2", DryRun: true, Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.MoveProject.Sending && m.MoveProject.Target.UID == "p2" },
			quiet:    func(m Model) bool { return m.MoveProject.Err == nil },
		},
		{
			name:     "move to a Project",
			model:    Model{MoveProject: MoveProjectState{Open: true, Sending: true, UID: "u1", Target: Project{UID: "p2"}, Previewed: true}},
			answer:   ProjectMoveAnswer{UID: "u1", ToProjectUID: "p2", Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.MoveProject.Sending && m.MoveProject.Previewed },
			quiet:    func(m Model) bool { return m.MoveProject.Err == nil },
		},
		{
			name:     "field",
			model:    Model{FieldForm: FieldFormState{Open: true, Saving: true, UID: "u1"}},
			answer:   FieldWritten{UID: "u1", Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.FieldForm.Saving && m.FieldForm.Open },
			quiet:    func(m Model) bool { return m.FieldForm.Err == nil },
		},
		{
			name:     "file attached",
			model:    Model{FieldForm: FieldFormState{Open: true, Saving: true, UID: "u1"}},
			answer:   FileAttached{UID: "u1", Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.FieldForm.Saving },
			quiet:    func(m Model) bool { return m.FieldForm.Err == nil },
		},
		{
			name:     "unlink from the card",
			model:    Model{FieldForm: FieldFormState{Open: true, Saving: true, UID: "u1"}},
			answer:   AttachmentUnlinked{UID: "u1", Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.FieldForm.Saving },
			quiet:    func(m Model) bool { return m.FieldForm.Err == nil },
		},
		{
			name:     "unlink from the question",
			model:    Model{},
			answer:   AttachmentUnlinked{UID: "u1", FromQuestion: true, Err: refused, NotSent: true},
			released: func(m Model) bool { return true },
		},
		{
			name:     "dates",
			model:    Model{DatesForm: DatesFormState{formCard: saving, UID: "u1"}},
			answer:   DatesResultMsg{UID: "u1", Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.DatesForm.Saving && m.DatesForm.Open },
			quiet:    func(m Model) bool { return m.DatesForm.Err == nil },
		},
		{
			name:     "delete",
			model:    Model{DeleteForm: DeleteFormState{Open: true, Saving: true, UID: "u1"}},
			answer:   IssueDeleted{UID: "u1", Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.DeleteForm.Saving && m.DeleteForm.Open },
			quiet:    func(m Model) bool { return m.DeleteForm.Err == nil },
		},
		{
			name: "restore",
			model: Model{FieldForm: FieldFormState{Open: true, Saving: true, Action: RestoreDeletedAction,
				Found: &DeletedIssue{UID: "u1"}}},
			answer:   IssueRestored{UID: "u1", Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.FieldForm.Saving },
			quiet:    func(m Model) bool { return m.FieldForm.Err == nil },
		},
		{
			name:     "recurrence",
			model:    Model{RecurrenceForm: RecurrenceFormState{formCard: saving, UID: "u1", Stopping: true}},
			answer:   RecurrenceResultMsg{UID: "u1", Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.RecurrenceForm.Saving && !m.RecurrenceForm.Stopping },
			quiet:    func(m Model) bool { return m.RecurrenceForm.Err == nil },
		},
		{
			name:     "Project",
			model:    Model{ProjectForm: ProjectFormState{Open: true, Saving: true, Name: "demo"}},
			answer:   ProjectSaved{Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.ProjectForm.Saving && m.ProjectForm.Name == "demo" },
			quiet:    func(m Model) bool { return m.ProjectForm.Err == nil },
		},
		{
			name:     "revoke token",
			model:    Model{RevokeCard: RevokeState{Open: true, Saving: true, Token: Credential{ID: 7}}},
			answer:   TokenRevoked{ID: 7, Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.RevokeCard.Saving && m.RevokeCard.Open },
			quiet:    func(m Model) bool { return m.RevokeCard.Err == nil },
		},
		{
			name:     "job from the card",
			model:    Model{JobForm: JobFormState{formCard: saving, UID: "j1"}},
			answer:   JobWritten{UID: "j1", Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.JobForm.Saving && m.JobForm.Open },
			quiet:    func(m Model) bool { return m.JobForm.Err == nil },
		},
		{
			name:     "job from the Jobs Page",
			model:    Model{Jobs: JobsState{Writing: "j1"}},
			answer:   JobWritten{UID: "j1", Err: refused, NotSent: true},
			released: func(m Model) bool { return m.Jobs.Writing == "" },
		},
		{
			name:     "job from a backfill",
			model:    Model{Jobs: JobsState{Writing: "j1"}, Backfill: BackfillState{Open: true, Saving: true}},
			answer:   JobWritten{UID: "j1", Err: refused, NotSent: true},
			released: func(m Model) bool { return m.Jobs.Writing == "" && !m.Backfill.Saving && m.Backfill.Open },
			quiet:    func(m Model) bool { return m.Backfill.Err == nil },
		},
		{
			name:     "workflow",
			model:    Model{Workflows: WorkflowsState{Card: WorkflowCard{Open: true, Saving: true}}},
			answer:   WorkflowWritten{Op: WorkflowOpSave, Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.Workflows.Card.Saving && m.Workflows.Card.Open },
			quiet:    func(m Model) bool { return m.Workflows.Card.Err == nil },
		},
		{
			name:     "message from the card",
			model:    Model{AgentMessage: AgentMessageState{Open: true, Sending: true, IssueUID: "u1", Text: "hello"}},
			answer:   AgentMessageSent{UID: "u1", Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.AgentMessage.Sending && m.AgentMessage.Text == "hello" },
			quiet:    func(m Model) bool { return m.AgentMessage.Err == nil },
		},
		{
			name:     "undo",
			model:    Model{Undo: UndoHistory{InFlight: true}},
			answer:   ChangeUndone{EntryID: 4, Result: UndoFailed, Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.Undo.InFlight },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, cmds := Update(tt.model, tt.answer)
			if !tt.released(got) {
				t.Errorf("the pending state was not released: %+v", got)
			}
			if got.Notice != "" || got.NoticeKind == NoticeFail {
				t.Errorf("notice %q (kind %v), want none", got.Notice, got.NoticeKind)
			}
			if tt.quiet != nil && !tt.quiet(got) {
				t.Errorf("a not-sent answer left a failure on its card: %+v", got)
			}
			if len(cmds) != 0 {
				t.Errorf("a not-sent answer asked %v, want nothing", cmds)
			}
		})
	}
}

// Every target of a broadcast that was not sent counts as answered, so the card's outcome shows once the last answers.
func TestABroadcastTargetThatWasNotSentCountsAsAnswered(t *testing.T) {
	m := Model{AgentMessage: AgentMessageState{Open: true, Sending: true, Broadcast: true, Targets: []BroadcastTarget{
		{IssueUID: "u1", Address: "a1"}, {IssueUID: "u2", Address: "a2"},
	}}}
	m, cmds := Update(m, AgentMessageSent{UID: "u1", Address: "a1", NotSent: true})
	if !m.AgentMessage.Targets[0].Answered || !m.AgentMessage.Sending || m.AgentMessage.Outcome || len(cmds) != 0 {
		t.Fatalf("after one target: %+v, cmds %v; want it answered and the other still awaited", m.AgentMessage, cmds)
	}
	m, cmds = Update(m, AgentMessageSent{UID: "u2", Address: "a2", NotSent: true})
	if m.AgentMessage.Sending || !m.AgentMessage.Outcome || len(cmds) != 0 {
		t.Fatalf("after both targets: %+v, cmds %v; want the outcome and no read", m.AgentMessage, cmds)
	}
	if got := m.notSent; !reflect.DeepEqual(got, []string{"the message to its agents"}) {
		t.Errorf("remembered %q, want the broadcast named once", got)
	}
}

// An action with no card to show it is remembered for the switch's Notice, and said nowhere else.
func TestANotSentActionWithoutACardIsRememberedForTheSwitchNotice(t *testing.T) {
	m := Model{Runs: RunsState{reaping: []reapMark{{uid: "r1", token: 3}}}, Issues: []Issue{{UID: "u1", ShortID: "abcd"}}}
	answers := []struct {
		msg  Msg
		want string
	}{
		{AgentHandedOff{UID: "u1", NotSent: true}, "the handoff of abcd to a person"},
		{AgentRecordForgotten{Host: "box", NotSent: true}, "forgetting the agent on box"},
		{JobRunAsked{JobName: "nightly", NotSent: true}, `the request to run "nightly"`},
		{RunCancelAsked{NotSent: true}, "the request to cancel a run"},
		{RunReaped{Token: 3, NotSent: true}, "marking a run unknown"},
	}
	var want []string
	for _, a := range answers {
		var cmds []Cmd
		m, cmds = Update(m, a.msg)
		want = append(want, a.want)
		if m.Notice != "" || len(cmds) != 0 {
			t.Fatalf("%T: notice %q, cmds %v, want none", a.msg, m.Notice, cmds)
		}
	}
	if !reflect.DeepEqual(m.notSent, want) {
		t.Errorf("remembered %q, want %q", m.notSent, want)
	}
	if len(m.Runs.reaping) != 0 {
		t.Errorf("the reap mark is still out: %+v", m.Runs.reaping)
	}
}

// An answer asked on a daemon the Pane has left changes nothing: no card closes, no Undo entry lands in the new history, and it
// asks no read. It is dropped whether it landed or failed.
func TestAWriteAnswerFromAnOlderConnectionChangesNothing(t *testing.T) {
	entry := &UndoEntry{ID: 9, UID: "u1"}
	record := WriteRecord{Entry: entry}
	answers := []Msg{
		DraftSaved{UID: "u1", Record: record},
		DraftFailed{UID: "u1", Err: errors.New("no")},
		DraftConflict{UID: "u1"},
		IssueCreated{UID: "u9"},
		CloseResultMsg{UID: "u1", Record: record},
		ProjectMoveAnswer{UID: "u1", ToProjectUID: "p2", NewShortID: "x"},
		FieldWritten{UID: "u1", Record: record},
		FileAttached{UID: "u1", Name: "f"},
		AttachmentUnlinked{UID: "u1", FromQuestion: true, Name: "f"},
		DatesResultMsg{UID: "u1", Record: record},
		IssueDeleted{UID: "u1", Record: record},
		IssueRestored{UID: "u1", Changed: true},
		RecurrenceResultMsg{UID: "u1"},
		ProjectSaved{Project: Project{UID: "p9"}},
		TokenRevoked{ID: 7},
		JobWritten{UID: "j1", Job: &CronJob{}},
		JobRunAsked{JobName: "nightly"},
		RunCancelAsked{},
		RunReaped{Token: 3},
		WorkflowWritten{Op: WorkflowOpSave, Workflow: &Workflow{UID: "w1"}},
		AgentMessageSent{UID: "u1"},
		AgentRecordForgotten{Host: "box"},
		AgentHandedOff{UID: "u1"},
		ChangeUndone{EntryID: 4},
		JobRunAsked{JobName: "nightly", NotSent: true},
		AgentHandedOff{UID: "u1", NotSent: true},
	}
	for _, msg := range answers {
		t.Run(reflect.TypeOf(msg).Name(), func(t *testing.T) {
			m := Model{Connection: 2, Drafts: map[string]Draft{"u1": {Saving: true}}}
			got, cmds := Update(m, msg)
			if !reflect.DeepEqual(got, m) || len(cmds) != 0 {
				t.Errorf("an answer from connection 0 changed the Pane on connection 2: %+v, cmds %v", got, cmds)
			}
		})
	}
}

// A switch's Notice says what it dropped of the work typed in cards, not only the Drafts, and each action that was not sent.
func TestTheSwitchNoticeNamesTheTypedWorkItDropsAndTheActionsNotSent(t *testing.T) {
	tests := []struct {
		name  string
		model func() Model
		want  string
	}{
		{"nothing", func() Model { return Model{} }, "Connected to other."},
		{"one Draft", func() Model { return Model{Drafts: map[string]Draft{"u1": {}}} }, "Connected to other and dropped 1 unsent draft."},
		{"a new Issue", func() Model { return Model{Create: CreateState{Open: true, Title: "t"}} }, "Connected to other and dropped a new Issue."},
		{"a new Issue with nothing typed", func() Model { return Model{Create: CreateState{Open: true}} }, "Connected to other."},
		{"a close message", func() Model {
			return Model{CloseForm: CloseFormState{formCard: formCard{Open: true}, Values: CloseValues{Message: "because"}}}
		}, "Connected to other and dropped a close message."},
		{"a job", func() Model { return Model{JobForm: JobFormState{formCard: formCard{Open: true}, Name: "nightly"}} }, "Connected to other and dropped a job."},
		{"a workflow", func() Model {
			card := WorkflowCard{Open: true, Form: blankWorkflowForm()}
			card.Start = card.Form.snapshot()
			card.Form.Name = "flow"
			return Model{Workflows: WorkflowsState{Card: card}}
		}, "Connected to other and dropped a workflow."},
		{"a workflow left as it opened", func() Model {
			card := WorkflowCard{Open: true, Form: blankWorkflowForm()}
			card.Start = card.Form.snapshot()
			return Model{Workflows: WorkflowsState{Card: card}}
		}, "Connected to other."},
		{"a message", func() Model { return Model{AgentMessage: AgentMessageState{Open: true, Text: "hi"}} }, "Connected to other and dropped a message."},
		{"a field edit", func() Model { return Model{FieldForm: FieldFormState{Open: true, Value: "x"}} }, "Connected to other and dropped a field edit."},
		{"a date edit", func() Model {
			return Model{DatesForm: DatesFormState{formCard: formCard{Open: true}, Text: DatesPair{Deadline: "2026-12-30"}}}
		}, "Connected to other and dropped a date edit."},
		{"a recurrence left as it opened", func() Model { return recurrenceModel(false) }, "Connected to other."},
		{"a recurrence edited", func() Model { return recurrenceModel(true) }, "Connected to other and dropped a recurrence."},
		{"a job being changed, untouched", func() Model { return jobModel(false) }, "Connected to other."},
		{"a job being changed, edited", func() Model { return jobModel(true) }, "Connected to other and dropped a job."},
		{"a prefilled field card, untouched", func() Model {
			return Model{FieldForm: FieldFormState{Open: true, Value: "2"}, openedWith: map[Card]string{CardField: "2"}}
		}, "Connected to other."},
		{"a prefilled field card, edited", func() Model {
			return Model{FieldForm: FieldFormState{Open: true, Value: "3"}, openedWith: map[Card]string{CardField: "2"}}
		}, "Connected to other and dropped a field edit."},
		{"a card whose write is being sent", func() Model {
			return Model{Create: CreateState{Open: true, Draft: Draft{Saving: true}, Title: "t"}, FieldForm: FieldFormState{Open: true, Saving: true, Value: "x"},
				Drafts: map[string]Draft{"u1": {Saving: true}}}
		}, "Connected to other."},
		{"a Project name", func() Model { return Model{ProjectForm: ProjectFormState{Open: true, Name: "demo"}} }, "Connected to other and dropped a Project name."},
		{"several kinds", func() Model {
			return Model{
				Drafts:      map[string]Draft{"u1": {}, "u2": {}},
				Create:      CreateState{Open: true, Title: "t"},
				CloseForm:   CloseFormState{formCard: formCard{Open: true}, Values: CloseValues{Message: "because"}},
				ProjectForm: ProjectFormState{Open: true, Name: "demo"},
			}
		}, "Connected to other and dropped 2 unsent drafts, a new Issue, a close message and a Project name."},
		{"an action not sent", func() Model { return Model{}.refused("the handoff of abcd to a person") },
			"Connected to other; the handoff of abcd to a person was not sent."},
		{"work and an action not sent", func() Model {
			return Model{Drafts: map[string]Draft{"u1": {}, "u2": {}}, Create: CreateState{Open: true, Title: "t"}}.refused("the handoff of abcd to a person")
		}, "Connected to other and dropped 2 unsent drafts and a new Issue; the handoff of abcd to a person was not sent."},
		{"three actions not sent", func() Model {
			return Model{}.refused("one").refused("two").refused("three")
		}, "Connected to other; one, two and three were not sent."},
		{"more than three actions not sent", func() Model {
			return Model{}.refused("one").refused("two").refused("three").refused("four").refused("five")
		}, "Connected to other; one, two, three and 2 more were not sent."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := tt.model()
			request := m.Daemons.switches.Ask()
			got, _ := Update(m, DaemonSwitched{Request: request, Name: "other"})
			if got.Notice != tt.want {
				t.Errorf("notice %q, want %q", got.Notice, tt.want)
			}
			if got.notSent != nil {
				t.Errorf("the remembered actions %q outlive the switch", got.notSent)
			}
		})
	}
}

// A rename does not start while a switch is out, as a leave and an enrollment do not.
func TestASpokeRenameIsRefusedWhileASwitchIsOut(t *testing.T) {
	m := Model{Daemons: DaemonsState{Switching: "other"}}
	m.Federation.Name = FederationName{Open: true, Rename: true, HubURL: "https://hub", Input: "alpha"}
	got, cmds := federationNameKey(m, KeyMsg{Chord: "enter"})
	if len(cmds) != 0 || got.Federation.Name.Saving || !errors.Is(got.Federation.Name.Err, errDaemonSwitching) {
		t.Fatalf("cmds %v, Saving %v, Err %v; want the rename refused with errDaemonSwitching", cmds, got.Federation.Name.Saving, got.Federation.Name.Err)
	}
}

func recurrenceModel(edited bool) Model {
	issue := Issue{UID: "u1", ProjectID: 1}
	m := Model{Issues: []Issue{issue}, SelectedUID: "u1"}
	m.Calendar.Date = "2026-12-14"
	m.RecurrenceForm = newRecurrenceForm(m.Calendar, &issue)
	if edited {
		m.RecurrenceForm.Every = "3"
	}
	return m
}

func jobModel(edited bool) Model {
	job := CronJob{Job: cronjob.Job{UID: "j1", Name: "nightly", Definition: cronjob.Definition{
		Enabled: true, Overlap: "forbid", Catchup: "skip", GraceSeconds: 60, Profile: "fast",
		Trigger: cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: "0 9 * * 1-5", Timezone: "Europe/Berlin"},
		Action:  cronjob.Action{Kind: cronjob.ActionExecute, Prompt: "triage the inbox"},
		Issue:   &cronjob.IssuePolicy{Kind: cronjob.IssuePerRun, Title: "Triage"},
	}}}
	form, ok := changeJobForm(1, job)
	if !ok {
		panic("no card edits the job")
	}
	if edited {
		form.Name = "weekly"
	}
	return Model{JobForm: form}
}

// A switch resets what only an old daemon's answer would release, but not the record of the exited agents already cleared, which
// would be asked again with the old daemon's ids against the new one.
func TestASwitchResetsJobsWritingAndKeepsTheClearedAgentsCleared(t *testing.T) {
	gone := AgentEntry{Block: "b1", IssueUID: "u1", ProjectID: 4}
	m := Model{Jobs: JobsState{Writing: "j1"}, AgentGone: []AgentEntry{gone}, goneAgentClears: map[string]goneAgentClear{"b1": clearDone}}
	if _, cmds := sweepGoneAgents(Model{AgentGone: m.AgentGone}); len(cmds) != 1 {
		t.Fatalf("a sweep that has cleared nothing asked %v, want the one clear", cmds)
	}
	got, _ := Update(m, DaemonSwitched{Request: m.Daemons.switches.Ask(), Name: "other"})
	if got.Jobs.Writing != "" {
		t.Errorf("Jobs.Writing %q survived the switch", got.Jobs.Writing)
	}
	if _, cmds := sweepGoneAgents(got); len(cmds) != 0 {
		t.Errorf("after the switch the sweep asked %v for an agent already cleared", cmds)
	}
}

// A refused action with no card is named by its own phrase, and each is named in the switch Notice.
func TestEveryRefusedActionWithoutACardIsNamed(t *testing.T) {
	refused := errors.New("the daemon connection changed before the write was sent")
	issue := Issue{UID: "u1", ShortID: "abcd"}
	job := CronJob{Job: cronjob.Job{UID: "j1", Name: "nightly", Definition: cronjob.Definition{Enabled: true}}}
	tests := []struct {
		name  string
		model Model
		msg   Msg
		want  string
	}{
		{"undo", Model{Issues: []Issue{issue}, Undo: UndoHistory{InFlight: true, Entries: []UndoEntry{{ID: 4, UID: "u1", ShortID: "abcd"}}}},
			ChangeUndone{EntryID: 4, Err: refused, NotSent: true}, "the undo of #abcd"},
		{"reopen", Model{Issues: []Issue{issue}, CloseForm: CloseFormState{UID: "u1", formCard: formCard{Saving: true}}},
			CloseResultMsg{UID: "u1", Reopen: true, Err: refused, NotSent: true}, "the reopen of abcd"},
		{"unlink from the question", Model{Issues: []Issue{issue}},
			AttachmentUnlinked{UID: "u1", Name: "notes.md", FromQuestion: true, Err: refused, NotSent: true}, "the unlink of notes.md from abcd"},
		{"pause", Model{Jobs: JobsState{Writing: "j1", Jobs: []CronJob{job}}},
			JobWritten{UID: "j1", Op: JobReplaced, Name: "nightly", Err: refused, NotSent: true}, `pausing job "nightly"`},
		{"archive", Model{Jobs: JobsState{Writing: "j1", Jobs: []CronJob{job}}},
			JobWritten{UID: "j1", Op: JobArchived, Err: refused, NotSent: true}, `archiving job "nightly"`},
		{"workflow archive", Model{}, WorkflowWritten{Op: WorkflowOpArchive, Name: "flow", Err: refused, NotSent: true}, `archiving workflow "flow"`},
		{"workflow restore", Model{}, WorkflowWritten{Op: WorkflowOpRestore, Name: "flow", Err: refused, NotSent: true}, `restoring workflow "flow"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, cmds := Update(tt.model, tt.msg)
			if !reflect.DeepEqual(got.notSent, []string{tt.want}) || got.Notice != "" || len(cmds) != 0 {
				t.Fatalf("remembered %q, notice %q, cmds %v; want %q remembered", got.notSent, got.Notice, cmds, tt.want)
			}
			if tt.name == "pause" || tt.name == "archive" {
				if got.Jobs.Writing != "" {
					t.Errorf("Jobs.Writing %q still waits", got.Jobs.Writing)
				}
			}
		})
	}
	// A card's own refused write is not named: its content is in the card.
	card := Model{CloseForm: CloseFormState{UID: "u1", formCard: formCard{Open: true, Saving: true}}}
	if got, _ := Update(card, CloseResultMsg{UID: "u1", Err: refused, NotSent: true}); got.notSent != nil {
		t.Errorf("a close from its card was named: %q", got.notSent)
	}
	workflow := Model{Workflows: WorkflowsState{Card: WorkflowCard{Open: true, Saving: true}}}
	if got, _ := Update(workflow, WorkflowWritten{Op: WorkflowOpSave, Err: refused, NotSent: true}); got.notSent != nil {
		t.Errorf("a workflow save from its card was named: %q", got.notSent)
	}
}

// A refusal that arrives after the switch was stepped names its action in its own Notice, several share one, and nothing else of the
// answer applies.
func TestARefusalThatArrivesAfterTheSwitchNamesItsActionAndChangesNothingElse(t *testing.T) {
	refused := errors.New("the daemon connection changed before the write was sent")
	m := Model{Issues: []Issue{{UID: "u1", ShortID: "abcd"}}}
	m, _ = Update(m, DaemonSwitched{Request: m.Daemons.switches.Ask(), Name: "other"})
	if m.Connection != 1 {
		t.Fatalf("connection %d, want the switch stepped", m.Connection)
	}
	before := m
	m, cmds := Update(m, AgentHandedOff{UID: "u1", Connection: 0, Err: refused, NotSent: true})
	want := "Connected to other. The handoff of abcd to a person was not sent: the Pane had switched daemons."
	if m.Notice != want || len(cmds) != 0 {
		t.Fatalf("notice %q, cmds %v; want %q", m.Notice, cmds, want)
	}
	m, _ = Update(m, FieldWritten{UID: "u1", Connection: 0, Err: refused, NotSent: true})
	m, _ = Update(m, AgentHandedOff{UID: "u1", Connection: 0, Err: refused, NotSent: true})
	want = "Connected to other. The handoff of abcd to a person and the change to abcd were not sent: the Pane had switched daemons."
	if m.Notice != want {
		t.Errorf("notice %q, want one Notice for both: %q", m.Notice, want)
	}
	m.Notice, m.NoticeKind, m.lateNotSent, m.lateShown, m.lateBase = before.Notice, before.NoticeKind, before.lateNotSent, before.lateShown, before.lateBase
	if !reflect.DeepEqual(m, before) {
		t.Errorf("a late refusal changed more than the Notice:\n got %+v\nwant %+v", m, before)
	}
	// An answer from an older connection than the one before is dropped without a word.
	m, _ = Update(m, AgentHandedOff{UID: "u1", Connection: 0, NotSent: true})
	m2, _ := Update(Model{Connection: 3}, AgentHandedOff{UID: "u1", Connection: 1, NotSent: true})
	if m2.Notice != "" {
		t.Errorf("an answer two switches old said %q", m2.Notice)
	}
}

// The writes PR 53 routed are named too, whether the refusal comes before the switch is stepped or after.
func TestTheRoutedWritesOfEarlierAreNamedWhenRefused(t *testing.T) {
	refused := errors.New("the daemon connection changed before the write was sent")
	m := Model{Issues: []Issue{{UID: "u1", ShortID: "abcd"}}}
	tests := []struct {
		msg  Msg
		want string
	}{
		{BoardCardMoved{UID: "u1", Err: refused, NotSent: true}, "moving card abcd"},
		{AttentionCleared{UID: "u1", Err: refused, NotSent: true}, "marking abcd handled"},
		{KataDaemonRestarted{Err: refused, NotSent: true}, "the daemon restart"},
		{EmbeddingsTurnedOn{Err: refused, NotSent: true}, "turning on search by meaning"},
	}
	var want []string
	got := m
	for _, tt := range tests {
		got, _ = Update(got, tt.msg)
		want = append(want, tt.want)
	}
	if !reflect.DeepEqual(got.notSent, want) {
		t.Errorf("remembered %q, want %q", got.notSent, want)
	}
}

// A write that reached the old daemon and failed there after the switch is told in a Notice of its own; a success says nothing.
func TestAFailureThatArrivesAfterTheSwitchIsNamedAndASuccessIsNot(t *testing.T) {
	m := Model{Issues: []Issue{{UID: "u1", ShortID: "abcd"}}}
	m, _ = Update(m, DaemonSwitched{Request: m.Daemons.switches.Ask(), Name: "other"})
	ok, _ := Update(m, IssueCreated{UID: "u9", Connection: 0})
	if !reflect.DeepEqual(ok, m) {
		t.Errorf("a success from the old daemon changed the Pane: %+v", ok)
	}
	failed, cmds := Update(m, IssueCreated{Connection: 0, Err: errors.New("title is too long\nsecond line")})
	want := "Connected to other. The new Issue (title is too long) failed on the old daemon."
	if failed.Notice != want || failed.NoticeKind != NoticeFail || len(cmds) != 0 {
		t.Errorf("notice %q (kind %v), cmds %v; want %q in the failure tone", failed.Notice, failed.NoticeKind, cmds, want)
	}
}

// A late refusal never replaces a failure the person has not seen, and once its Notice is gone the next one lists only what is new.
func TestALateNoticeKeepsAFailureAndNeverRelistsWhatItShowed(t *testing.T) {
	refused := errors.New("the daemon connection changed before the write was sent")
	m := Model{Issues: []Issue{{UID: "u1", ShortID: "abcd"}}}
	m, _ = Update(m, DaemonSwitched{Request: m.Daemons.switches.Ask(), Name: "other"})
	m = m.fail("Cannot save the filter: disk full.")
	m, _ = Update(m, AgentHandedOff{UID: "u1", Err: refused, NotSent: true})
	if want := "Cannot save the filter: disk full. The handoff of abcd to a person was not sent: the Pane had switched daemons."; m.Notice != want {
		t.Fatalf("notice %q, want %q", m.Notice, want)
	}
	m = m.clearNotice()
	m, _ = Update(m, RunCancelAsked{Err: refused, NotSent: true})
	if want := "The request to cancel a run was not sent: the Pane had switched daemons."; m.Notice != want {
		t.Errorf("after the first Notice was dismissed: %q, want only the new refusal: %q", m.Notice, want)
	}
}

// Past three, a late Notice counts the rest.
func TestALateNoticeNamesAtMostThreeRefusals(t *testing.T) {
	refused := errors.New("refused")
	m := Model{}
	m, _ = Update(m, DaemonSwitched{Request: m.Daemons.switches.Ask(), Name: "other"})
	for _, host := range []string{"a", "b", "c", "d", "e"} {
		m, _ = Update(m, AgentRecordForgotten{Host: host, Err: refused, NotSent: true})
	}
	want := "Connected to other. Forgetting the agent on a, forgetting the agent on b, forgetting the agent on c and 2 more were not sent: the Pane had switched daemons."
	if m.Notice != want {
		t.Errorf("notice %q, want %q", m.Notice, want)
	}
}

// The names a switch clears are kept for the Notice of an answer that arrives after it.
func TestALateRefusalNamesTheIssueAndJobTheSwitchCleared(t *testing.T) {
	refused := errors.New("refused")
	job := CronJob{Job: cronjob.Job{UID: "j1", Name: "nightly"}}
	m := Model{Issues: []Issue{{UID: "u1", ShortID: "abcd", QualifiedID: "work#abcd"}}, Jobs: JobsState{Jobs: []CronJob{job}},
		Undo: UndoHistory{Entries: []UndoEntry{{ID: 4, UID: "u1", ShortID: "abcd"}}}}
	m, _ = Update(m, DaemonSwitched{Request: m.Daemons.switches.Ask(), Name: "other"})
	for _, tt := range []struct {
		msg  Msg
		want string
	}{
		{AgentHandedOff{UID: "u1", NotSent: true, Err: refused}, "The handoff of work#abcd to a person was not sent"},
		{JobWritten{UID: "j1", Op: JobArchived, NotSent: true, Err: refused}, `Archiving job "nightly" was not sent`},
		{ChangeUndone{EntryID: 4, NotSent: true, Err: refused}, "The undo of #abcd was not sent"},
	} {
		got, _ := Update(m, tt.msg)
		if !strings.Contains(got.Notice, tt.want) || strings.Contains(got.Notice, "u1") {
			t.Errorf("notice %q, want it to say %q and not the uid", got.Notice, tt.want)
		}
	}
}

// A late answer that may have landed says its outcome is unknown, and a write its guard stopped says it was not done, not that it failed.
func TestALateAnswerWithAnUnknownOrGuardedOutcomeSaysSo(t *testing.T) {
	boom := errors.New("boom")
	m := Model{Issues: []Issue{{UID: "u1", ShortID: "abcd"}}}
	m, _ = Update(m, DaemonSwitched{Request: m.Daemons.switches.Ask(), Name: "other"})
	for _, tt := range []struct {
		name string
		msg  Msg
		want string
	}{
		{"close, outcome unknown", CloseResultMsg{UID: "u1", Err: boom, Record: WriteRecord{Unknown: true}}, "The close of abcd was sent to the old daemon: the outcome is unknown."},
		{"undo, outcome unknown", ChangeUndone{Result: UndoUnknown, Err: boom}, "The undo was sent to the old daemon: the outcome is unknown."},
		{"board move that landed steps", BoardCardMoved{UID: "u1", Err: boom, Landed: []string{"claimed"}}, "Moving card abcd was sent to the old daemon: the outcome is unknown."},
		{"undo conflict", ChangeUndone{Result: UndoConflict, Conflict: "changed"}, "The undo was not done on the old daemon: it had changed."},
		{"job changed", JobWritten{UID: "j1", Name: "nightly", Op: JobReplaced, Changed: &CronJob{}}, `Changing job "nightly" was not done on the old daemon: it had changed.`},
		{"board move conflict", BoardCardMoved{UID: "u1", Conflict: true}, "Moving card abcd was not done on the old daemon: it had changed."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, cmds := Update(m, tt.msg)
			if !strings.HasSuffix(got.Notice, tt.want) || got.NoticeKind != NoticeFail || len(cmds) != 0 || strings.Contains(got.Notice, "failed") {
				t.Errorf("notice %q (kind %v), cmds %v; want it to end %q", got.Notice, got.NoticeKind, cmds, tt.want)
			}
		})
	}
}

// A late answer never follows the Notice of a switch that failed: the failure of a connection to C says nothing of A's write.
func TestALateAnswerDoesNotFollowAFailedSwitchNotice(t *testing.T) {
	refused := errors.New("refused")
	m := Model{Issues: []Issue{{UID: "u1", ShortID: "abcd"}}}
	m, _ = Update(m, DaemonSwitched{Request: m.Daemons.switches.Ask(), Name: "B"})
	m, _ = Update(m, DaemonSwitched{Request: m.Daemons.switches.Ask(), Name: "C", Err: errors.New("down")})
	if !strings.HasPrefix(m.Notice, "Cannot connect to C") {
		t.Fatalf("notice %q, want the failed switch's", m.Notice)
	}
	m, _ = Update(m, AgentHandedOff{UID: "u1", Connection: 0, Err: refused, NotSent: true})
	if want := "The handoff of abcd to a person was not sent: the Pane had switched daemons."; m.Notice != want {
		t.Errorf("notice %q, want it alone: %q", m.Notice, want)
	}
}

// The token card is typed work, and creating a token is named when it is refused.
func TestATokenCardIsTypedWorkAndItsRefusalIsNamed(t *testing.T) {
	m := Model{TokenForm: TokenFormState{formCard: formCard{Open: true}, Values: TokenValues{Name: "laptop"}}}
	got, _ := Update(m, DaemonSwitched{Request: m.Daemons.switches.Ask(), Name: "other"})
	if want := "Connected to other and dropped a token."; got.Notice != want {
		t.Errorf("notice %q, want %q", got.Notice, want)
	}
	untouched := Model{TokenForm: TokenFormState{formCard: formCard{Open: true}}}
	if got, _ := Update(untouched, DaemonSwitched{Request: untouched.Daemons.switches.Ask(), Name: "other"}); got.Notice != "Connected to other." {
		t.Errorf("an empty token card was named: %q", got.Notice)
	}
	// The refusal arrives after the switch: the card is gone, but its name was kept.
	m.TokenForm.Saving = true
	m, _ = Update(m, DaemonSwitched{Request: m.Daemons.switches.Ask(), Name: "other"})
	late, _ := Update(m, TokenCreated{Connection: 0, NotSent: true, Err: errors.New("refused")})
	if !strings.Contains(late.Notice, "Creating token laptop was not sent") {
		t.Errorf("notice %q, want the token named", late.Notice)
	}
}

// An Issue known only from the Attention Page or an agent's record is named by its ref, not its uid.
func TestARefusalNamesIssuesKnownOnlyFromAttentionAndAgents(t *testing.T) {
	refused := errors.New("refused")
	m := Model{
		Attention:    AttentionState{Requests: []AttentionRequest{{IssueUID: "u7", ProjectName: "other", ShortID: "wxyz"}}},
		AgentMapping: []AgentEntry{{IssueUID: "u8", IssueRef: "other#qrst"}},
	}
	before, _ := Update(m, AttentionCleared{UID: "u7", Err: refused, NotSent: true})
	if want := []string{"marking other#wxyz handled"}; !reflect.DeepEqual(before.notSent, want) {
		t.Errorf("before the switch %q, want %q", before.notSent, want)
	}
	m, _ = Update(m, DaemonSwitched{Request: m.Daemons.switches.Ask(), Name: "other"})
	for uid, want := range map[string]string{"u7": "other#wxyz", "u8": "other#qrst"} {
		got, _ := Update(m, AgentHandedOff{UID: uid, NotSent: true, Err: refused})
		if !strings.Contains(got.Notice, "handoff of "+want+" to a person") {
			t.Errorf("late notice %q, want %s named", got.Notice, want)
		}
	}
}
