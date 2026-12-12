package model

import (
	"errors"
	"reflect"
	"strings"
	"testing"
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
		{"a recurrence", func() Model { return Model{RecurrenceForm: RecurrenceFormState{formCard: formCard{Open: true}}} }, "Connected to other and dropped a recurrence."},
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

// The state a switch must not leave behind, because only an answer from the old daemon would release it, is reset with the switch.
func TestASwitchResetsWhatOnlyAnOldDaemonsAnswerWouldRelease(t *testing.T) {
	m := Model{Jobs: JobsState{Writing: "j1"}, goneAgentClears: map[string]goneAgentClear{"b1": clearAsked}}
	got, _ := Update(m, DaemonSwitched{Request: m.Daemons.switches.Ask(), Name: "other"})
	if got.Jobs.Writing != "" || got.goneAgentClears != nil {
		t.Errorf("Jobs.Writing %q and goneAgentClears %v survived the switch", got.Jobs.Writing, got.goneAgentClears)
	}
}

// A switch waits for a federation run: its answer, with what the run found, would be dropped by the switch.
func TestASwitchIsRefusedWhileAFederationRunIsOut(t *testing.T) {
	runs := map[string]func(*FederationState){
		"leave":  func(f *FederationState) { f.Leaving = true },
		"enroll": func(f *FederationState) { f.Enrolling = true },
		"rename": func(f *FederationState) { f.Name.Saving = true },
	}
	for name, out := range runs {
		t.Run(name, func(t *testing.T) {
			m := Model{Daemons: DaemonsState{Entries: []DaemonEntry{{Name: "other"}}}}
			out(&m.Federation)
			got, cmds := switchSelectedDaemon(m)
			if len(cmds) != 0 || got.Daemons.Switching != "" {
				t.Fatalf("asked %v with Switching %q, want the switch refused", cmds, got.Daemons.Switching)
			}
			if !strings.Contains(got.Notice, "Wait for the federation run to finish") || got.NoticeKind != NoticeFail {
				t.Errorf("notice %q (kind %v), want the refusal", got.Notice, got.NoticeKind)
			}
		})
	}
	m := Model{Daemons: DaemonsState{Entries: []DaemonEntry{{Name: "other"}}}}
	if _, cmds := switchSelectedDaemon(m); len(cmds) != 1 {
		t.Errorf("with no run out the switch asked %v, want one SwitchDaemon", cmds)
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
