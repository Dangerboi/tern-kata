package model_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func outside(m model.Model) model.Model {
	m, _ = model.Update(m, model.OutsideMsg{})
	return m
}

func TestOutsideDoesWhatEscDoes(t *testing.T) {
	m := model.Model{Project: model.Project{ID: 7}}
	m, _ = model.Update(m, model.KeyMsg{Chord: "n"})
	if closed := outside(m); closed.TopCard() != model.NoCard {
		t.Fatalf("outside left card %v open over an untouched Create card", closed.TopCard())
	}

	typed, _ := model.Update(m, model.KeyMsg{Text: "title"})
	asked := outside(typed)
	if asked.TopCard() != model.CardCreate || !asked.Create.DiscardConfirm {
		t.Fatalf("outside over typed text: card %v, asking %v; want the card open, asking to discard", asked.TopCard(), asked.Create.DiscardConfirm)
	}
	if asked.Create.Title != typed.Create.Title {
		t.Fatalf("outside changed the typed title %q to %q", typed.Create.Title, asked.Create.Title)
	}
	kept := outside(asked)
	if kept.TopCard() != model.CardCreate || kept.Create.DiscardConfirm || kept.Create.Title != typed.Create.Title {
		t.Fatalf("a second outside: card %v, asking %v, title %q; want the card kept with its text", kept.TopCard(), kept.Create.DiscardConfirm, kept.Create.Title)
	}
}

func TestOutsideOnTheDraftEditorAndTheWorkflowCardAsksBeforeDroppingText(t *testing.T) {
	for _, tt := range []struct {
		name string
		open func() model.Model
		asks func(model.Model) bool
	}{
		{"Draft editor", openedDraft, func(m model.Model) bool { d, _ := m.ActiveDraft(); return d.DiscardConfirm }},
		{"Workflow", openedWorkflow, func(m model.Model) bool { return m.Workflows.Card.DiscardConfirm }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			untouched := tt.open()
			if closed := outside(untouched); closed.TopCard() != model.NoCard {
				t.Fatalf("outside left card %v open over an untouched card", closed.TopCard())
			}
			written := typed(untouched, "x")
			asked := outside(written)
			if asked.TopCard() != untouched.TopCard() || !tt.asks(asked) {
				t.Fatalf("outside over typed text: card %v, asking %v; want the card open, asking to discard", asked.TopCard(), tt.asks(asked))
			}
			if kept := outside(asked); kept.TopCard() != untouched.TopCard() || tt.asks(kept) {
				t.Fatalf("a second outside: card %v, asking %v; want the card kept", kept.TopCard(), tt.asks(kept))
			}
		})
	}
}

func TestOutsideOnAFilterCardClosesItOnlyUntilItHoldsTypedText(t *testing.T) {
	m := filterCardOn(5, model.FilterOwner)
	if closed := outside(m); closed.TopCard() != model.NoCard {
		t.Fatalf("outside left card %v open over an untouched Filter card", closed.TopCard())
	}
	m = typed(m, "z")
	if kept := outside(m); kept.TopCard() != model.CardFilter || kept.FilterForm.Values.Owner != "z" {
		t.Fatalf("outside over typed text: card %v, owner %q; want the card kept with its text", kept.TopCard(), kept.FilterForm.Values.Owner)
	}
}

func TestOutsideStillLeavesACardWithTypedTextOpenAfterTheHelpSheetClosed(t *testing.T) {
	m := typed(filterCardOn(5, model.FilterOwner), "z")
	m, _ = model.Update(m, model.KeyMsg{Chord: "?"})
	m, _ = model.Update(m, model.KeyMsg{Chord: "?"})
	if kept := outside(m); kept.TopCard() != model.CardFilter {
		t.Fatalf("after the help sheet closed, outside over typed text left card %v on top, want the Filter card", kept.TopCard())
	}
}

func TestOutsideWithADropdownKeyedOpenClosesOnlyTheDropdown(t *testing.T) {
	m := filterCardOn(5, model.FilterProject)
	m = cardKeys(m, "down")
	if !m.OpenDropdown(model.CardFilter, model.FilterProject).Open {
		t.Fatal("down opened no dropdown")
	}
	m = outside(m)
	if m.TopCard() != model.CardFilter || m.OpenDropdown(model.CardFilter, model.FilterProject).Open {
		t.Fatalf("outside with a dropdown open: card %v, dropdown open %v; want the dropdown closed, the card open", m.TopCard(), m.OpenDropdown(model.CardFilter, model.FilterProject).Open)
	}
}

func TestOutsideWithNoCardDoesNothing(t *testing.T) {
	if got := outside(model.Model{}); got.TopCard() != model.NoCard {
		t.Fatalf("outside with no card opened card %v", got.TopCard())
	}
}

// A card keeps its own record of how it opened while another card is open over it: an outside press on the card beneath, once the
// one above is gone, still finds what it holds typed.
func TestOutsideOnACardBeneathAnotherKeepsWhatWasTypedBeforeTheOtherOpened(t *testing.T) {
	m, _ := model.Update(pickerStart(160, true), model.ActionMsg{Action: model.OpenPicker})
	m = cardKeys(m, "n", "e", "w")
	m, _ = model.Update(m, model.KeyMsg{Chord: "space", Text: " "})
	m = cardKeys(m, "p")
	m = cardKeys(m, "enter")
	if m.TopCard() != model.CardProject || !m.Picker.Open {
		t.Fatalf("enter on New Project: top card %v, Menu open %v; want the Project card over the open Menu", m.TopCard(), m.Picker.Open)
	}
	m = cardKeys(m, "escape")
	if m.TopCard() != model.CardPicker || m.Picker.Filter == "" {
		t.Fatalf("esc on the Project card: top card %v, filter %q; want the Menu on top holding its filter", m.TopCard(), m.Picker.Filter)
	}
	if kept := outside(m); !kept.Picker.Open || kept.Picker.Filter != m.Picker.Filter {
		t.Fatalf("outside on the Menu: open %v, filter %q; want the Menu open with filter %q", kept.Picker.Open, kept.Picker.Filter, m.Picker.Filter)
	}
}

// A card that is on top with input and no record of how it opened is left alone, never closed.
func TestOutsideOnACardWithInputAndNoRecordDoesNothing(t *testing.T) {
	m := typed(filterCardOn(5, model.FilterOwner), "z")
	m.FilterForm.Values.Owner = ""
	forgotten := model.Model{FilterForm: m.FilterForm}
	if got := outside(forgotten); !got.FilterForm.Open {
		t.Fatal("outside closed a card it holds no opening record of")
	}
}

func TestOutsideClosesAJobCardOnceItsPickersAnswered(t *testing.T) {
	m, _ := clickPress(clickAt(model.ColumnList), "shift+j")
	if m.TopCard() != model.CardJob {
		t.Fatalf("shift+j opened card %v", m.TopCard())
	}
	m, _ = updated(m,
		model.WorkerPickersLoaded{Pickers: model.WorkerPickers{}},
		model.JobWorkflowsLoaded{ProjectID: m.JobForm.ProjectID, Workflows: []model.Workflow{{UID: "w1", Name: "Review"}}})
	if !m.JobForm.WorkflowsRead {
		t.Fatal("the workflows answer was not taken")
	}
	if closed := outside(m); closed.TopCard() != model.NoCard {
		t.Fatalf("outside left card %v open over an untouched Job card whose picker reads answered", closed.TopCard())
	}
	m, _ = updated(m, model.FocusFieldMsg{Field: model.JobFieldName})
	if kept := outside(typed(m, "x")); kept.TopCard() != model.CardJob {
		t.Fatalf("outside over a typed Job name left card %v on top", kept.TopCard())
	}
	switched, _ := updated(m, model.ChooseMsg{Field: model.JobFieldEnabled, Index: 0})
	if kept := outside(switched); kept.TopCard() != model.CardJob {
		t.Fatalf("outside over a switched Enabled left card %v on top", kept.TopCard())
	}
}

func TestOutsideIgnoresCursorMovesAndFailedSavesButNotTypedOrChosenInput(t *testing.T) {
	opened, _ := updated(attachedIssue(), model.KeyMsg{Chord: "x"})
	moved, _ := updated(opened, model.FocusFieldMsg{Field: model.CloseAttachments}, model.KeyMsg{Chord: "right"})
	if moved.CloseForm.AttachmentAt == opened.CloseForm.AttachmentAt {
		t.Fatal("right did not move the Attachment cursor")
	}
	if closed := outside(moved); closed.TopCard() != model.NoCard {
		t.Fatalf("outside left card %v open after only the Attachment cursor moved", closed.TopCard())
	}
	picked, _ := updated(opened, model.ChooseMsg{Field: model.CloseAttachments, Index: 0})
	if kept := outside(picked); kept.TopCard() != model.CardClose {
		t.Fatalf("outside closed the Close card after an Attachment was cited: top card %v", kept.TopCard())
	}

	written, _ := updated(opened, model.CloseFieldMsg{Field: model.CloseMessage, Value: closeMessage}, model.KeyMsg{Chord: "ctrl+o"})
	failed, _ := updated(written, model.CloseResultMsg{UID: "issue", Err: errors.New("boom")})
	if failed.TopCard() != model.CardClose || failed.CloseForm.Values.Message != closeMessage {
		t.Fatalf("a failed save left card %v with message %q", failed.TopCard(), failed.CloseForm.Values.Message)
	}
	if kept := outside(failed); kept.TopCard() != model.CardClose || kept.CloseForm.Values.Message != closeMessage {
		t.Fatalf("outside after a failed save with text: card %v, message %q; want the card kept with its text", kept.TopCard(), kept.CloseForm.Values.Message)
	}
}

// The Agent card's team dialog holds the Placement, the limit and the worktree switch; Esc on it drops them, so a press outside
// closes an untouched dialog and leaves a changed one.
func TestOutsideOnTheAgentCardKeepsTeamChoicesItsEscWouldDrop(t *testing.T) {
	dialog, _ := press(teamModel(), "w", "c")
	if !dialog.AgentCard.Team.Open {
		t.Fatal("c opened no team dialog")
	}
	if got := outside(dialog); got.AgentCard.Team.Open || got.TopCard() != model.CardAgent {
		t.Fatalf("untouched dialog: open %v, card %v; want the dialog closed and the card open", got.AgentCard.Team.Open, got.TopCard())
	}
	for _, key := range []string{"up", "t", "w"} {
		changed, _ := press(dialog, key)
		if got := outside(changed); got.AgentCard.Team != changed.AgentCard.Team {
			t.Fatalf("after %q: dialog %+v became %+v; want it left as it was", key, changed.AgentCard.Team, got.AgentCard.Team)
		}
	}
}

func workerCardModel() model.Model {
	m, _ := loadFirst(model.Model{Cols: 160, Workspace: "/repo", Host: "laptop", Actor: "dana"}, model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}}, model.SnapshotLoaded{})
	m, _ = clickPress(m, "2", "shift+w")
	m, _ = model.Update(m, model.WorkerSetupLoaded{Setup: model.WorkerSetup{Project: "work", Checkout: "/repo", Path: "/cfg/worker.toml"}})
	return m
}

// A refused $EDITOR save keeps its text in the card ("Your text is kept."), outside the fields; Esc drops it, so outside leaves the
// card. Once worker.toml is written Esc drops nothing and outside closes the card, typed values or not.
func TestOutsideOnTheWorkerCardKeepsARefusedEditorTextAndClosesOnceSaved(t *testing.T) {
	opened := workerCardModel()
	if closed := outside(opened); closed.TopCard() != model.NoCard {
		t.Fatalf("outside left card %v over an untouched Worker card", closed.TopCard())
	}

	refused := opened
	refused.WorkerCard.Saving = true
	refused, _ = updated(refused, model.WorkerEdited{Text: "executor = \"x\"", Err: errors.New("boom")})
	if refused.WorkerCard.EditText == "" {
		t.Fatal("a refused edit kept no text")
	}
	if kept := outside(refused); kept.TopCard() != model.CardWorker || kept.WorkerCard.EditText != refused.WorkerCard.EditText {
		t.Fatalf("outside after a refused editor save: card %v, kept text %q; want the card open with its text", kept.TopCard(), kept.WorkerCard.EditText)
	}

	written := typed(opened, "x")
	if kept := outside(written); kept.TopCard() != model.CardWorker {
		t.Fatalf("outside over a typed executor left card %v on top", kept.TopCard())
	}
	written.WorkerCard.Saving = true
	written, _ = updated(written, model.WorkerSetupSaved{})
	if written.WorkerCard.Saved == "" {
		t.Fatal("the save answer did not mark the card written")
	}
	if closed := outside(written); closed.TopCard() != model.NoCard {
		t.Fatalf("outside after worker.toml was written left card %v open, where Esc closes it", closed.TopCard())
	}
}

func TestOutsideOnTheTokenCardClosesOnceTheTokenIsCreated(t *testing.T) {
	m := model.Model{Cols: 160, Page: model.PageCredentials, Credentials: model.CredentialsState{Available: true}}
	m, _ = clickPress(m, "n")
	m, _ = updated(m, model.FocusFieldMsg{Field: model.TokenName})
	m = typed(m, "ci")
	if kept := outside(m); kept.TopCard() != model.CardToken {
		t.Fatalf("outside over a typed token name left card %v on top", kept.TopCard())
	}
	m.TokenForm.Saving = true
	m, _ = updated(m, model.TokenCreated{ID: 7, File: "/tmp/token"})
	if !m.TokenForm.Done {
		t.Fatal("the answer did not mark the token made")
	}
	if closed := outside(m); closed.TopCard() != model.NoCard {
		t.Fatalf("outside after Token 7 was created left card %v open, where Esc closes it", closed.TopCard())
	}
}

// The Job card keeps its own record under its Backfill card: outside cancels the Backfill card, and the Job card, holding what was
// typed, stays.
func TestOutsideOnABackfillCardOverATypedJobCardCancelsOnlyTheBackfill(t *testing.T) {
	m, _ := clickPress(clickAt(model.ColumnList), "shift+j")
	m, _ = updated(m,
		model.WorkerPickersLoaded{Pickers: model.WorkerPickers{}},
		model.JobWorkflowsLoaded{ProjectID: m.JobForm.ProjectID, Workflows: []model.Workflow{{UID: "w1", Name: "Review"}}},
		model.FocusFieldMsg{Field: model.JobFieldName})
	m = typed(m, "x")
	m.Backfill = model.BackfillState{Open: true, For: model.BackfillSave, Jobs: []model.BackfillJob{{Job: model.CronJob{UID: "J", Name: "Weekly"}, Missed: 3}}}
	if m.TopCard() != model.CardBackfill {
		t.Fatalf("top card %v, want the Backfill card over the Job card", m.TopCard())
	}
	over := outside(m)
	if over.Backfill.Open || over.TopCard() != model.CardJob {
		t.Fatalf("outside on Backfill: open %v, top card %v; want it cancelled with the Job card on top", over.Backfill.Open, over.TopCard())
	}
	if kept := outside(over); kept.TopCard() != model.CardJob || kept.JobForm.Name != "x" {
		t.Fatalf("outside on the typed Job card: top card %v; want it kept with its name", kept.TopCard())
	}
}

// The $EDITOR save path writes worker.toml too: once it answers, the card is settled and outside closes it.
func TestOutsideOnTheWorkerCardClosesOnceAnEditorSaveWasWritten(t *testing.T) {
	m := workerCardModel()
	m, _ = model.Update(m, model.WorkerSetupLoaded{Setup: model.WorkerSetup{Project: "work", Checkout: "/repo", Path: "/cfg/worker.toml", Exists: true, Lists: true, Text: "executor = \"a\"\n"}})
	if m.WorkerCardKind() != model.WorkerServed {
		t.Fatalf("card kind %v, want served", m.WorkerCardKind())
	}
	m.WorkerCard.Saving = true
	m, _ = updated(m, model.WorkerEdited{Text: "executor = \"b\"\n"})
	if m.WorkerCard.Saved == "" {
		t.Fatal("the editor save answer did not mark the card written")
	}
	if closed := outside(m); closed.TopCard() != model.NoCard {
		t.Fatalf("outside after the editor save was written left card %v open", closed.TopCard())
	}
}

// On a question card the click gives Esc's answer: the same card, and the same question state, as Esc leaves.
func TestOutsideOnAQuestionCardDoesWhatEscDoes(t *testing.T) {
	worker := func(f func(*model.Model)) func() model.Model {
		return func() model.Model {
			m := workerCardModel()
			f(&m)
			return m
		}
	}
	// restart is the question a save asks while a worker runs, reached through the save itself.
	restart := func() model.Model {
		m := workerCardModel()
		m.Worker = model.WorkerState{Read: true, Running: true}
		m.WorkerCard.Saving = true
		m, _ = model.Update(m, model.WorkerSetupSaved{})
		return m
	}
	// agent opens the Agent card with w, as a person does, then asks the question a key opens.
	agent := func(m model.Model, key string) func() model.Model {
		return func() model.Model {
			opened, _ := updated(m, model.KeyMsg{Chord: "w"})
			asked, _ := updated(opened, model.KeyMsg{Chord: key})
			return asked
		}
	}
	local := func() model.Model {
		m := cardModel(model.AgentEntry{IssueUID: "a", Block: "5", Worktree: gitWorktree.Path})
		m.Issues[0].Metadata = map[string]any{model.WorkBranchKey: "omp/ab12-a"}
		return m
	}
	remote := func() model.Model {
		m := cardModel()
		m.HostID = "me"
		m.Issues[0].Metadata = map[string]any{model.AgentRecordKey("other", "7"): model.AgentRecord{HostID: "other", Host: "laptop", Block: "7", Name: "ana"}}
		return m
	}
	worktreeAsk := func() model.Model {
		asked, _ := updated(worktreeCard(gitWorktree), model.KeyMsg{Chord: "shift+w"})
		return asked
	}
	agentState := func(m model.Model) any { return m.AgentCard }
	cases := map[string]struct {
		open  func() model.Model
		state func(model.Model) any
		card  model.Card
		mode  model.Mode // the question's mode, set by every case
	}{
		"worker restart":        {open: restart, state: func(m model.Model) any { return m.WorkerCard }, card: model.CardWorker, mode: model.ModeWorkerRestart},
		"worker stop":           {open: worker(func(m *model.Model) { m.WorkerCard.AskOff = true }), state: func(m model.Model) any { return m.WorkerCard.AskOff }, card: model.CardWorker, mode: model.ModeWorkerOff},
		"agent stop":            {open: agent(local(), "x"), state: agentState, card: model.CardAgent, mode: model.ModeAgentCardStop},
		"agent forget":          {open: agent(remote(), "f"), state: agentState, card: model.CardAgent, mode: model.ModeAgentCardForget},
		"agent worktree remove": {open: worktreeAsk, state: agentState, card: model.CardAgent, mode: model.ModeAgentCardWorktreeRemove},
		"recurrence stop": {open: func() model.Model {
			m, _ := model.Update(openRecurrenceCard(recurring("FREQ=DAILY;INTERVAL=1")), model.KeyMsg{Chord: "ctrl+x"})
			return m
		}, state: func(m model.Model) any { return m.RecurrenceForm.StopConfirm }, card: model.CardRecurrence, mode: model.ModeRecurrenceStop},
		"search by meaning ask": {open: func() model.Model {
			return model.Model{Cols: 160, EmbeddingsCard: model.EmbeddingsCardState{Open: true, Asking: true}}
		}, state: func(m model.Model) any { return m.EmbeddingsCard }, card: model.CardEmbeddings, mode: model.ModeEmbeddingsAsk},
		"search by meaning restart": {open: func() model.Model {
			return model.Model{Cols: 160, EmbeddingsCard: model.EmbeddingsCardState{Open: true, AskingRestart: true}}
		}, state: func(m model.Model) any { return m.EmbeddingsCard }, card: model.CardEmbeddings, mode: model.ModeEmbeddingsRestart},
		"revoke": {open: func() model.Model {
			return model.Model{Cols: 160, Page: model.PageCredentials, RevokeCard: model.RevokeState{Open: true, Token: model.Credential{ID: 3}}}
		}, state: func(m model.Model) any { return m.RevokeCard.Open }, card: model.CardRevoke, mode: model.ModeRevokeToken},
		"daemon remove": {open: func() model.Model {
			return model.Model{Cols: 160, DaemonRemove: model.DaemonRemoveState{Open: true}}
		}, state: func(m model.Model) any { return m.DaemonRemove.Open }, card: model.CardDaemonRemove, mode: model.ModeDaemonRemove},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			m := c.open()
			if m.TopCard() != c.card {
				t.Fatalf("top card %v, want %v", m.TopCard(), c.card)
			}
			if m.CurrentMode() != c.mode {
				t.Fatalf("mode %s, want the question's %s", m.CurrentMode(), c.mode)
			}
			esc, _ := updated(m, model.KeyMsg{Chord: "escape"})
			out := outside(m)
			if out.TopCard() != esc.TopCard() || !reflect.DeepEqual(c.state(out), c.state(esc)) {
				t.Fatalf("outside: card %v, state %+v; want what Esc does (card %v, state %+v)", out.TopCard(), c.state(out), esc.TopCard(), c.state(esc))
			}
			if out.TopCard() == m.TopCard() && reflect.DeepEqual(c.state(out), c.state(m)) {
				t.Fatalf("outside left the question as it was (card %v)", out.TopCard())
			}
		})
	}
}

// The Move card is in its question only with a chosen target, which is input Esc would drop, so the click does nothing.
func TestOutsideOnTheMoveConfirmWithAChosenTargetDoesNothing(t *testing.T) {
	m := cardModel()
	m.Cols = 160
	m.Snapshot.Catalog = []model.CatalogProject{{Project: model.Project{ID: 8, UID: "p2", Name: "other"}}}
	m, _ = updated(m, model.KeyMsg{Chord: "shift+m"})
	if m.CurrentMode() != model.ModeMoveProject {
		t.Fatalf("mode %s, want the move card's project list", m.CurrentMode())
	}
	m, _ = updated(m, model.MoveTargetSelected{Key: "p2"}, model.ProjectMoveAnswer{UID: m.MoveProject.UID, ToProjectUID: "p2", DryRun: true})
	if m.MoveProject.Sending || !m.MoveProject.Previewed {
		t.Fatalf("move state %+v, want the preview answered", m.MoveProject)
	}
	if m.CurrentMode() != model.ModeMoveConfirm {
		t.Fatalf("mode %s, want the move question", m.CurrentMode())
	}
	if kept := outside(m); kept.TopCard() != model.CardMove || !reflect.DeepEqual(kept.MoveProject, m.MoveProject) {
		t.Fatalf("outside over the move question: card %v, state %+v; want it untouched", kept.TopCard(), kept.MoveProject)
	}
}

// A question on a card that holds an edited field keeps the card: the click does nothing, as on any card holding input.
func TestOutsideOnTheWorkerStopQuestionAfterAFieldEditDoesNothing(t *testing.T) {
	m := typed(workerCardModel(), "x")
	m.WorkerCard.AskOff = true
	kept := outside(m)
	if kept.TopCard() != model.CardWorker || !kept.WorkerCard.AskOff {
		t.Fatalf("outside over the stop question after an edit: card %v, asking %v; want it untouched", kept.TopCard(), kept.WorkerCard.AskOff)
	}
}

// A Serve-kind save builds on the file as it was before; once it writes worker.toml the held refused text is gone, so the card
// is settled and outside closes it.
func TestOutsideOnAServeWorkerCardClosesOnceASaveClearedTheRefusedEditorText(t *testing.T) {
	m := workerCardModel()
	m, _ = model.Update(m, model.WorkerSetupLoaded{Setup: model.WorkerSetup{Project: "work", Checkout: "/repo", Path: "/cfg/worker.toml", Exists: true, Text: "executor = \"a\"\n"}})
	if m.WorkerCardKind() != model.WorkerServe {
		t.Fatalf("card kind %v, want serve", m.WorkerCardKind())
	}
	m.WorkerCard.Saving = true
	m, _ = updated(m, model.WorkerEdited{Text: "executor = \"x\"", Err: errors.New("boom")})
	m.WorkerCard.Saving = true
	m, _ = updated(m, model.WorkerSetupSaved{})
	if m.WorkerCard.Saved == "" || m.WorkerCard.EditText != "" {
		t.Fatalf("saved %q, kept text %q; want a saved card holding no text", m.WorkerCard.Saved, m.WorkerCard.EditText)
	}
	if closed := outside(m); closed.TopCard() != model.NoCard {
		t.Fatalf("outside after the save left card %v open", closed.TopCard())
	}
}
