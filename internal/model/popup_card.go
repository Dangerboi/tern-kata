package model

import (
	"cmp"
	"slices"
	"unicode/utf16"
	"unicode/utf8"
)

type Field string

type FieldSpec struct {
	Name Field
	Text bool
}

// FocusFieldMsg is the pointer putting focus on the field called Field of the open popup card, so
// the keys edit that field as they do after tab moves there.
type FocusFieldMsg struct{ Field Field }

func (FocusFieldMsg) msg() {}

// ChooseMsg is the pointer choosing the choice at Index, in the order the card shows them, of the choice field called Field of
// the open popup card. The field takes focus, as after FocusFieldMsg, and holds that choice.
type ChooseMsg struct {
	Field Field
	Index int
}

func (ChooseMsg) msg() {}

type Card int

const (
	NoCard Card = iota
	CardCreate
	CardDraft
	CardWorkflow
	CardField
	CardClose
	CardDates
	CardToken
	CardRevoke
	CardRecurrence
	CardJob
	CardBackfill
	CardProject
	CardLanes
	CardWorker
	CardFilter
	CardPicker
	CardMove
	CardDelete
	CardAgent
	CardFederationAdopt
	CardFederationName
	CardView
	CardAgentMessage
	CardEmbeddings
	CardAttachmentCopy
	CardDaemon
	CardDaemonRemove
)

type cardEntry struct {
	card Card
	// name is the stem of the card's node ids: its layer is "layer." + name and each of its fields' nodes is the layer's id
	// and the field's name; the one input of a card without fields is the layer's id and "input". The view adds nothing
	// else, so a card whose ids cannot follow that says so here.
	name  string
	open  func(Model) bool
	modes []Mode
	mode  func(Model) Mode
	// key handles a key for the card; every global chord but ctrl+c, which quits at once from any card, is the card's to swallow or type.
	key func(Model, KeyMsg) (Model, []Cmd)
	// table declares the fields of a card with fields; fill derives busy, fields, focus, hidden, text, erased, clearErr, step
	// and choose from it, so such a card sets none of them.
	table interface{ fill(*cardEntry) }
	// busy is the card's one busy condition: it is saving, asking to discard, showing a conflict or
	// otherwise answering something, so no focus moves and no text field holds the caret. Every
	// other rule about focus and the caret derives from it.
	busy func(Model) bool
	// fields is the card's field list in tab order; a card without fields declares an empty,
	// non-nil list. focus finds the focused field; it is nil for a card without fields, which has
	// one text input named "" when input says so.
	fields []FieldSpec
	focus  func(*Model) *Field
	input  bool
	hidden func(Model, Field) bool
	// editing declares, for each keymap mode the card takes field-editing keys in, which shared actions it offers and the
	// card's wording for them. The keymap rows come from it and the shared step applies the actions before key sees them.
	editing []fieldEditing
	step    func(m Model, back bool) Model
	// clearErr dismisses the card's error; set only where every key, field moves included, dismisses it (the Filter and View cards).
	clearErr func(Model) Model
	// saving says a write of the card has not answered; nil for a card that does not track one. A saving card takes no key
	// but cancel, the one action it still takes ("" for none); key never sees the others.
	saving func(Model) bool
	cancel Action
	// target names the card's multi-line body for native edits, and edit applies one to it; both
	// are zero for a card without a body. edit is called only while the card is not busy.
	target    EditTarget
	bodyField Field
	edit      func(Model, func(TextEditor) TextEditor) Model
	choose    func(Model, int) Model
	// choices is the control, labels and held choice of the choice field called name, false for any other field and for a
	// choice field the card keeps as a row of words; nil for a card without choice fields.
	choices func(m Model, name Field) (ChoiceSet, bool)
	// flip flips the card's switch when the pointer does, for the card whose switch asks for a write; nil lets the switch hold its
	// index like any choice.
	flip func(m Model, on bool) (Model, []Cmd)
	// text reaches the text and caret of the focused field for the shared delete and clear actions; the text is nil when the
	// focused field takes none. Nil for a card whose keys never delete or clear text.
	text   func(*Model) (*string, *Caret)
	erased func(m Model, action Action, changed bool) Model
	// typed renders what the user has typed or chosen in the card, so two renderings are equal exactly when nothing was edited
	// between them; nil for a card that holds no input (a list or a question). A form card with a table gets it from the table.
	typed func(Model) string
	// settled says the card's input is saved or kept elsewhere, so its Esc drops nothing and a press outside may run it whatever was
	// typed; nil for a card whose input is lost whenever it closes.
	settled func(Model) bool
}

// escAnswers lists the question modes whose Esc closes the card with a decision: leave the worker running, not now to the daemon
// restart, not now to turning embeddings on. A press outside must not answer for the user, so it does nothing there. The other
// question modes (stop or forget an agent, remove a worktree, revoke a token, remove a daemon, stop a recurrence, confirm a move,
// stop supervising a worker) have an Esc that only dismisses the question and keeps the card, and ModeDiscard's keeps the draft.
var escAnswers = []Mode{ModeWorkerRestart, ModeEmbeddingsAsk, ModeEmbeddingsRestart}

// answers says the card is in a mode whose Esc answers its question, so an outside press does nothing.
func (e cardEntry) answers(m Model) bool { return slices.Contains(escAnswers, e.mode(m)) }

// asks says the card's own Esc asks before it drops typed text (it has a ModeDiscard), so an outside click may do what Esc does there
// whatever was typed.
func (e cardEntry) asks() bool { return slices.Contains(e.modes, ModeDiscard) }

// fieldEditing is one keymap mode's declaration of the shared field-editing actions: NextField, PreviousField, NextChoice,
// PreviousChoice, OpenChoice, DeleteInput and ClearInput. A card lists the ones it offers; a card with one field lists only DeleteInput and ClearInput.
type fieldEditing struct {
	mode    Mode
	actions []Action
	// delete and clear are the card's wording for its backspace and ctrl+u rows; blank is "delete" and "clear field".
	delete, clear string
	// nextAlso lists chords that take NextField besides tab (enter in the Filter form).
	nextAlso []string
	// before names the card's own action whose row the field rows precede in the keymap, which sets the order of the footer;
	// blank puts them first. The choice, delete and clear rows follow the card's own rows.
	before Action
}

func (d fieldEditing) offers(a Action) bool { return slices.Contains(d.actions, a) }

// tab stays in the footer.
func (d fieldEditing) moveRows() []Binding {
	var rows []Binding
	if d.offers(NextField) {
		rows = append(rows, Binding{Chord: "tab", Key: "tab", Action: NextField, Help: "next field", Mode: d.mode, ShowInFooter: true})
		for _, chord := range d.nextAlso {
			rows = append(rows, Binding{Chord: chord, Key: chord, Action: NextField, Help: "next field", Mode: d.mode})
		}
	}
	if d.offers(PreviousField) {
		rows = append(rows, Binding{Chord: "shift+tab", Key: "shift+tab", Action: PreviousField, Help: "previous field", Mode: d.mode})
	}
	return rows
}

// right stays in the footer.
func (d fieldEditing) editRows() []Binding {
	var rows []Binding
	if d.offers(NextChoice) {
		rows = append(rows, Binding{Chord: "right", Key: "right", Action: NextChoice, Help: "next choice", Mode: d.mode, ShowInFooter: true})
	}
	if d.offers(PreviousChoice) {
		rows = append(rows, Binding{Chord: "left", Key: "left", Action: PreviousChoice, Help: "previous choice", Mode: d.mode})
	}
	if d.offers(OpenChoice) {
		rows = append(rows, Binding{Chord: "down", Key: "down", Action: OpenChoice, Help: "open choices", Mode: d.mode})
	}
	if d.offers(DeleteInput) {
		rows = append(rows, Binding{Chord: "backspace", Key: "backspace", Action: DeleteInput, Help: cmp.Or(d.delete, "delete"), Mode: d.mode})
	}
	if d.offers(ClearInput) {
		rows = append(rows, Binding{Chord: "ctrl+u", Key: "ctrl+u", Action: ClearInput, Help: cmp.Or(d.clear, "clear field"), Mode: d.mode})
	}
	return rows
}

func withFieldEditing(own []Binding) []Binding {
	var declared []fieldEditing
	for _, entry := range cards {
		declared = append(declared, entry.editing...)
	}
	placed := make([]bool, len(declared))
	out := make([]Binding, 0, len(own)+8*len(declared))
	for i, d := range declared {
		if d.before == "" {
			out, placed[i] = append(out, d.moveRows()...), true
		}
	}
	for _, row := range own {
		for i, d := range declared {
			if !placed[i] && d.before == row.Action && d.mode == row.Mode {
				out, placed[i] = append(out, d.moveRows()...), true
			}
		}
		out = append(out, row)
	}
	for i, d := range declared {
		if !placed[i] {
			panic("field-editing rows of mode " + string(d.mode) + " precede no row of " + string(d.before))
		}
		out = append(out, d.editRows()...)
	}
	return out
}

// cards lists every popup card in the one order that decides which is on top. It is filled in by
// init, through buildCards, because the cards' key handlers read it back through the keymap lookup.
var cards []cardEntry

func draftBusy(m Model) bool {
	draft, _ := m.ActiveDraft()
	return m.EditorMode() != ModeEditor || draft.Saving
}

func buildCards() []cardEntry {
	list := []cardEntry{
		{
			card: CardCreate, name: "create", open: func(m Model) bool { return m.Create.Open },
			modes: []Mode{ModeCreate, ModeDiscard, ModeCalendar},
			mode: func(m Model) Mode {
				if m.DateCalendar.Open && m.DateCalendar.Card == CardCreate {
					return ModeCalendar
				}
				if m.Create.DiscardConfirm {
					return ModeDiscard
				}
				return ModeCreate
			},
			key:     createCard.key,
			table:   &createTable,
			editing: []fieldEditing{{mode: ModeCreate, actions: []Action{NextField, PreviousField, NextChoice, PreviousChoice, OpenChoice, DeleteInput, ClearInput}}},
			choices: createChoiceSet,
			target:  EditCreateBody, bodyField: CreateBody,
			edit: func(m Model, apply func(TextEditor) TextEditor) Model {
				if !createTable.busyOf(m.Create) {
					m.Create.Editor = apply(m.Create.Editor)
				}
				return m
			},
		},
		{
			card: CardDraft, name: "editor", open: func(m Model) bool { _, ok := m.ActiveDraft(); return ok },
			modes:  []Mode{ModeEditor, ModeDiscard, ModeConflict},
			mode:   Model.EditorMode,
			key:    draftCard.key,
			busy:   draftBusy,
			fields: []FieldSpec{}, input: true,
			choices: draftChoiceSet, choose: chooseReplyKind,
			target: EditDraftBody,
			edit: func(m Model, apply func(TextEditor) TextEditor) Model {
				if !draftBusy(m) {
					draft, _ := m.ActiveDraft()
					draft.Editor = apply(draft.Editor)
					m = putDraft(m, m.EditorUID, draft)
				}
				return m
			},
		},
		{
			card: CardWorkflow, name: "workflow", open: func(m Model) bool { return m.Workflows.Card.Open },
			modes:   []Mode{ModeWorkflowForm, ModeDiscard, ModeConflict},
			mode:    workflowMode,
			key:     workflowCardKey,
			table:   &workflowTable,
			editing: []fieldEditing{{mode: ModeWorkflowForm, actions: []Action{NextField, PreviousField, NextChoice, PreviousChoice, OpenChoice, DeleteInput, ClearInput}}},
			choices: workflowChoiceSet,
			target:  EditWorkflowBody, bodyField: WorkflowFieldBody,
			edit: func(m Model, apply func(TextEditor) TextEditor) Model {
				if !workflowBusy(m) {
					if step := m.Workflows.Card.Form.current(); step != nil {
						step.Body = apply(step.Body)
					}
				}
				return m
			},
		},
		{
			card: CardField, name: "fields", open: func(m Model) bool { return m.FieldForm.Open },
			typed:  func(m Model) string { return m.FieldForm.Value },
			modes:  []Mode{ModeFieldForm},
			key:    updateFieldKey,
			busy:   func(m Model) bool { return m.FieldForm.Saving },
			fields: []FieldSpec{}, input: true,
			choices: fieldChoiceSet, choose: func(m Model, i int) Model { return chooseFieldPriority(m, i) },
			editing: []fieldEditing{{mode: ModeFieldForm, actions: []Action{DeleteInput, ClearInput}, delete: "erase", clear: "clear input"}},
			text:    func(m *Model) (*string, *Caret) { return &m.FieldForm.Value, &m.FieldForm.Caret },
			erased: func(m Model, _ Action, changed bool) Model {
				m.FieldForm.Err = nil
				if changed {
					m.FieldForm.Found = nil
				}
				return m
			},
		},
		{
			card: CardClose, name: "close",
			modes:   []Mode{ModeCloseForm},
			key:     closeKey,
			table:   &closeTable,
			editing: []fieldEditing{{mode: ModeCloseForm, actions: []Action{NextField, PreviousField, NextChoice, PreviousChoice, OpenChoice, DeleteInput, ClearInput}, delete: "erase"}},
			choices: closeChoiceSet,
		},
		{
			card: CardDates, name: "dates",
			modes: []Mode{ModeDatesForm, ModeCalendar}, mode: func(m Model) Mode {
				if m.DateCalendar.Open && m.DateCalendar.Card == CardDates {
					return ModeCalendar
				}
				return ModeDatesForm
			},
			key:     datesTable.plainKey(ModeDatesForm, DatesSubmit, DatesCancel, submitDates),
			table:   &datesTable,
			editing: []fieldEditing{{mode: ModeDatesForm, actions: []Action{NextField, PreviousField, DeleteInput, ClearInput}}},
		},
		{
			card: CardToken, name: "token", open: func(m Model) bool { return m.TokenForm.Open },
			modes:   []Mode{ModeTokenForm},
			key:     updateTokenFormKey,
			table:   &tokenTable,
			editing: []fieldEditing{{mode: ModeTokenForm, actions: []Action{NextField, PreviousField, NextChoice, PreviousChoice, DeleteInput, ClearInput}}},
			choices: tokenChoiceSet,
		},
		{
			card: CardRevoke, name: "revoke", open: func(m Model) bool { return m.RevokeCard.Open },
			modes: []Mode{ModeRevokeToken},
			key:   updateRevokeKey,
			busy:  func(m Model) bool { return m.RevokeCard.Saving }, fields: []FieldSpec{},
		},
		{
			card: CardDaemon, name: "daemon", open: func(m Model) bool { return m.DaemonForm.Open },
			modes:   []Mode{ModeDaemonForm},
			key:     updateDaemonFormKey,
			table:   &daemonTable,
			editing: []fieldEditing{{mode: ModeDaemonForm, actions: []Action{NextField, PreviousField, NextChoice, PreviousChoice, DeleteInput, ClearInput}}},
			choices: daemonChoiceSet,
		},
		{
			card: CardDaemonRemove, name: "daemon-remove", open: func(m Model) bool { return m.DaemonRemove.Open },
			modes: []Mode{ModeDaemonRemove},
			key:   updateDaemonRemoveKey,
			busy:  func(m Model) bool { return m.DaemonRemove.Saving }, fields: []FieldSpec{},
		},
		{
			card: CardMove, name: "move", open: func(m Model) bool { return m.MoveProject.Open },
			typed: func(m Model) string { return m.MoveProject.Filter + "\x00" + m.MoveProject.Target.UID },
			modes: []Mode{ModeMoveProject, ModeMoveConfirm}, mode: Model.MoveCardMode,
			key:    moveProjectKey,
			busy:   func(m Model) bool { return m.MoveProject.Sending || m.MoveProject.Target.UID != "" },
			fields: []FieldSpec{}, input: true, choices: moveChoiceSet, flip: onlyThisIssue,
			editing: []fieldEditing{{mode: ModeMoveProject, actions: []Action{DeleteInput, ClearInput}, clear: "clear filter"}},
			text:    func(m *Model) (*string, *Caret) { return &m.MoveProject.Filter, &m.MoveProject.Caret },
			erased:  func(m Model, _ Action, _ bool) Model { m.MoveProject.Cursor, m.MoveProject.Err = 0, nil; return m },
		},
		{
			card: CardAgent, name: "agent", open: func(m Model) bool { return m.AgentCard.Open },
			typed: teamChoices,
			modes: []Mode{ModeAgentCard, ModeAgentCardStop, ModeAgentCardForget, ModeAgentCardWorktreeRemove, ModeAgentCardTeam}, mode: Model.AgentCardMode,
			key:  updateAgentCardKey,
			busy: func(Model) bool { return false }, fields: []FieldSpec{},
		},
		{
			card: CardAgentMessage, name: "agent-message", open: func(m Model) bool { return m.AgentMessage.Open },
			typed: func(m Model) string { return m.AgentMessage.Text },
			modes: []Mode{ModeAgentMessage, ModeAgentMessageReplace, ModeAgentQuickReply, ModeAgentBroadcastOutcome}, mode: Model.AgentMessageMode,
			key: agentMessageKey,
			busy: func(m Model) bool {
				return m.AgentMessage.Sending || m.AgentMessage.Held != "" || m.AgentMessage.Picking || m.AgentMessage.Outcome
			},
			fields: []FieldSpec{}, input: true,
			editing: []fieldEditing{{mode: ModeAgentMessage, actions: []Action{DeleteInput, ClearInput}, clear: "clear message"}},
			text:    func(m *Model) (*string, *Caret) { return &m.AgentMessage.Text, &m.AgentMessage.Caret },
			erased: func(m Model, _ Action, changed bool) Model {
				if changed {
					m.AgentMessage.Err = nil
				}
				return m
			},
		},
		{
			card: CardDelete, name: "delete",
			modes:   []Mode{ModeDeleteForm},
			key:     deleteTable.plainKey(ModeDeleteForm, DeleteSubmit, DeleteCancel, submitDelete),
			table:   &deleteTable,
			editing: []fieldEditing{{mode: ModeDeleteForm, actions: []Action{NextField, PreviousField, DeleteInput, ClearInput}}},
		},
		{
			card: CardFederationAdopt, name: "federation-adopt", open: func(m Model) bool { return m.Federation.Adopting },
			typed:  func(m Model) string { return m.Federation.AdoptInput },
			modes:  []Mode{ModeFederationAdopt},
			key:    federationAdoptKey,
			busy:   func(Model) bool { return false },
			fields: []FieldSpec{}, input: true,
			editing: []fieldEditing{{mode: ModeFederationAdopt, actions: []Action{DeleteInput, ClearInput}, clear: "clear name"}},
			text:    func(m *Model) (*string, *Caret) { return &m.Federation.AdoptInput, &m.Federation.AdoptCaret },
			erased:  func(m Model, _ Action, _ bool) Model { m.Federation.AdoptErr = nil; return m },
		},
		{
			card: CardFederationName, name: "federation-name", open: func(m Model) bool { return m.Federation.Name.Open },
			typed:  func(m Model) string { return m.Federation.Name.Input },
			modes:  []Mode{ModeFederationName},
			key:    federationNameKey,
			busy:   func(m Model) bool { return m.Federation.Name.Saving },
			fields: []FieldSpec{}, input: true,
			editing: []fieldEditing{{mode: ModeFederationName, actions: []Action{DeleteInput, ClearInput}, clear: "clear name"}},
			text:    func(m *Model) (*string, *Caret) { return &m.Federation.Name.Input, &m.Federation.Name.Caret },
			erased:  func(m Model, _ Action, _ bool) Model { m.Federation.Name.Err = nil; return m },
		},
		{
			card: CardRecurrence, name: "recurrence",
			modes: []Mode{ModeRecurrenceForm, ModeRecurrenceStop, ModeCalendar},
			mode: func(m Model) Mode {
				if m.DateCalendar.Open && m.DateCalendar.Card == CardRecurrence {
					return ModeCalendar
				}
				if m.RecurrenceForm.StopConfirm {
					return ModeRecurrenceStop
				}
				return ModeRecurrenceForm
			},
			key:     recurrenceKey,
			table:   &recurrenceTable,
			editing: []fieldEditing{{mode: ModeRecurrenceForm, actions: []Action{NextField, PreviousField, NextChoice, PreviousChoice, OpenChoice, DeleteInput, ClearInput}, delete: "erase"}},
			choices: recurrenceChoiceSet,
		},
		{
			card: CardBackfill, name: "backfill", open: func(m Model) bool { return m.Backfill.Open },
			modes: []Mode{ModeBackfill},
			key:   backfillKey,
			busy:  func(Model) bool { return false }, fields: []FieldSpec{},
		},
		{
			card: CardJob, name: "job", open: func(m Model) bool { return m.JobForm.Open },
			modes: []Mode{ModeJobForm, ModeJobConflict},
			mode: func(m Model) Mode {
				if m.JobForm.Conflict != nil {
					return ModeJobConflict
				}
				return ModeJobForm
			},
			key:     jobFormKey,
			table:   &jobTable,
			editing: []fieldEditing{{mode: ModeJobForm, actions: []Action{NextField, PreviousField, NextChoice, PreviousChoice, OpenChoice, DeleteInput, ClearInput}, delete: "erase"}},
			choices: jobChoiceSet,
		},
		{
			card: CardProject, name: "project", open: func(m Model) bool { return m.ProjectForm.Open },
			typed:  func(m Model) string { return m.ProjectForm.Name },
			modes:  []Mode{ModeProjectForm},
			key:    updateProjectFormKey,
			busy:   func(m Model) bool { return m.ProjectForm.Saving },
			fields: []FieldSpec{}, input: true,
			editing: []fieldEditing{{mode: ModeProjectForm, actions: []Action{DeleteInput, ClearInput}, clear: "clear name"}},
			text:    func(m *Model) (*string, *Caret) { return &m.ProjectForm.Name, &m.ProjectForm.Caret },
			erased: func(m Model, _ Action, changed bool) Model {
				if changed {
					m.ProjectForm.Err = nil
				}
				return m
			},
		},
		{
			card: CardLanes, name: "lanes",
			modes: []Mode{ModeLanesForm},
			key:   updateLanesFormKey, cancel: LanesCancel,
			table:   &lanesTable,
			editing: []fieldEditing{{mode: ModeLanesForm, actions: []Action{NextField, PreviousField, NextChoice, PreviousChoice, DeleteInput, ClearInput}}},
			choices: lanesChoiceSet,
		},
		{
			card: CardWorker, name: "worker", open: func(m Model) bool { return m.WorkerCard.Open },
			modes: []Mode{ModeWorkerCard, ModeWorkerRead, ModeWorkerRestart, ModeWorkerOff},
			mode: func(m Model) Mode {
				if m.WorkerCard.Restart {
					return ModeWorkerRestart
				}
				if m.WorkerCard.AskOff {
					return ModeWorkerOff
				}
				return m.WorkerCardMode()
			},
			key:     workerCardKey,
			table:   &workerTable,
			editing: []fieldEditing{{mode: ModeWorkerCard, actions: []Action{NextField, PreviousField, NextChoice, PreviousChoice, DeleteInput, ClearInput}, delete: "erase", before: WorkerEdit}},
			choices: workerChoiceSet,
		},
		{
			card: CardEmbeddings, name: "embeddings", open: func(m Model) bool { return m.EmbeddingsCard.Open },
			modes: []Mode{ModeEmbeddingsAsk, ModeEmbeddings, ModeEmbeddingsOff, ModeEmbeddingsRestart}, mode: Model.EmbeddingsCardMode,
			key:  embeddingsCardKey,
			busy: func(Model) bool { return false }, fields: []FieldSpec{},
		},
		{
			card: CardAttachmentCopy, name: "attachment-copy", open: func(m Model) bool { return m.AttachmentCopy.Open },
			modes: []Mode{ModeAttachmentCopy}, key: attachmentCopyKey,
			busy: func(Model) bool { return false }, fields: []FieldSpec{},
		},
		{
			card: CardFilter, name: "filters",
			modes: []Mode{ModeFilterForm},
			key:   filterFormKey, cancel: CancelFilters,
			table:   &filterTable,
			editing: []fieldEditing{{mode: ModeFilterForm, actions: []Action{NextField, PreviousField, NextChoice, PreviousChoice, OpenChoice, DeleteInput, ClearInput}, nextAlso: []string{"enter"}, before: ResetFilterForm}},
			choices: filterChoiceSet,
		},
		{
			card: CardView, name: "view",
			modes: []Mode{ModeViewForm},
			key:   viewFormKey, cancel: CancelViewForm,
			table:   &viewTable,
			editing: []fieldEditing{{mode: ModeViewForm, actions: []Action{NextField, PreviousField, NextChoice, PreviousChoice, OpenChoice, DeleteInput, ClearInput}, nextAlso: []string{"enter"}, before: SaveViewForm}},
			choices: viewChoiceSet,
		},
		{
			card: CardPicker, name: "collections", open: func(m Model) bool { return m.Picker.Open },
			typed: func(m Model) string { return m.Picker.Filter },
			modes: []Mode{ModePicker, ModeDeleteView}, mode: func(m Model) Mode {
				if m.Views.Deleting != "" {
					return ModeDeleteView
				}
				return ModePicker
			},
			key:    updatePicker,
			busy:   func(Model) bool { return false },
			fields: []FieldSpec{}, input: true,
			editing: []fieldEditing{{mode: ModePicker, actions: []Action{DeleteInput, ClearInput}, clear: "clear filter"}},
			text:    func(m *Model) (*string, *Caret) { return &m.Picker.Filter, &m.Picker.Caret },
			erased: func(m Model, action Action, changed bool) Model {
				// Backspace with nothing to delete leaves a Views or Projects level, like esc.
				if action == DeleteInput && !changed && m.Picker.Filter == "" {
					if up, ok := menuUp(m, true); ok {
						return up
					}
				}
				m.Picker.Cursor = 0
				return m
			},
		},
	}
	for i := range list {
		if list[i].table != nil {
			list[i].table.fill(&list[i])
		}
		if list[i].mode == nil {
			only := list[i].modes[0]
			list[i].mode = func(Model) Mode { return only }
		}
		if list[i].choices != nil {
			list[i].modes = append(list[i].modes, ModeDropdown)
		}
	}
	return list
}

func (e cardEntry) keyMode(m Model) Mode {
	if m.Dropdown.Open && m.Dropdown.Card == e.card && e.choices != nil {
		return ModeDropdown
	}
	return e.mode(m)
}

func Cards() []Card {
	list := make([]Card, len(cards))
	for i, entry := range cards {
		list[i] = entry.card
	}
	return list
}

// CardFields is the field list a popup card declares, in tab order. Declared is false for a card
// that does not declare one; a card without fields declares an empty list.
func CardFields(card Card) (fields []FieldSpec, declared bool) {
	for _, entry := range cards {
		if entry.card == card {
			return entry.fields, entry.fields != nil
		}
	}
	return nil, false
}

// Name is the stem of the card's node ids, "" for NoCard.
func (c Card) Name() string {
	for _, entry := range cards {
		if entry.card == c {
			return entry.name
		}
	}
	return ""
}

func CardInput(card Card) bool {
	for _, entry := range cards {
		if entry.card == card {
			return entry.input
		}
	}
	return false
}

// CardBody is the multi-line body a native edit of the card reaches, and the field of the card that holds it ("" for the card's
// one input). The target is NoEditTarget for a card without a body.
func CardBody(card Card) (EditTarget, Field) {
	for _, entry := range cards {
		if entry.card == card {
			return entry.target, entry.bodyField
		}
	}
	return NoEditTarget, ""
}

func (m Model) topEntry() (cardEntry, bool) {
	if m.HelpOpen {
		return cardEntry{}, false
	}
	return m.openEntry()
}

// openEntry is the first open card in the order of cards, the help sheet or not.
func (m Model) openEntry() (cardEntry, bool) {
	for _, entry := range cards {
		if entry.open(m) {
			return entry, true
		}
	}
	return cardEntry{}, false
}

// TopCard is the one popup card that takes the keys, is drawn on top and holds the text caret: the
// first open card in the order of cards. The help sheet covers every card, so none is on top while
// it is open. The mode, key dispatch, the view and the Pane driver all read this one order.
func (m Model) TopCard() Card {
	entry, _ := m.topEntry()
	return entry.card
}

// TextCaret is the popup card on top and the field of it that holds the text caret; ok is false when
// no card is on top or the card holds no caret, as while it saves.
func (m Model) TextCaret() (card Card, field Field, ok bool) {
	entry, open := m.topEntry()
	if !open {
		return NoCard, "", false
	}
	field, ok = entry.caretAt(m)
	return entry.card, field, ok
}

// The field is named even when ok is false.
func (e cardEntry) caretAt(m Model) (field Field, ok bool) {
	if e.focus == nil {
		return "", e.input && !e.busy(m)
	}
	field = *e.focus(&m)
	return field, !e.busy(m) && (e.hidden == nil || !e.hidden(m, field)) && takesText(e.fields, field)
}

func (m Model) cardMode() Mode {
	if entry, ok := m.topEntry(); ok {
		return entry.keyMode(m)
	}
	return ""
}

// quitChord is the one global chord every popup card lets through, in every state, busy ones included: ctrl+c quits at once.
const quitChord = "ctrl+c"

func cardLetsThrough(mode Mode, chord string) (isCard, through bool) {
	for _, entry := range cards {
		if slices.Contains(entry.modes, mode) {
			return true, chord == quitChord
		}
	}
	return false, false
}

func updateTopCardKey(m Model, msg KeyMsg) (Model, []Cmd, bool) {
	entry, ok := m.topEntry()
	if !ok || msg.Chord == quitChord {
		return m, nil, false
	}
	if calendarOpen(m, entry) {
		var run bool
		if m, run = updateCalendarKey(m, entry, msg); !run {
			return m, nil, true
		}
	}
	if binding, bound := LookupBindingForMode(msg.Chord, entry.keyMode(m)); bound && binding.Action == ShowCalendar {
		return showCalendar(m, entry), nil, true
	}
	m, taken := entry.dropdownKey(m, msg)
	if taken {
		return m, nil, true
	}
	if m, ok := entry.editFields(m, msg); ok {
		return m, nil, true
	}
	if entry.saving != nil && entry.saving(m) {
		if binding, bound := LookupBindingForMode(msg.Chord, entry.mode(m)); !bound || binding.Action != entry.cancel {
			return m, nil, true
		}
	}
	m, cmds := entry.key(m, msg)
	return m, cmds, true
}

// EditTarget names the multi-line body a native edit or undo is for. The Pane driver maps a Tern
// editor node to it, so the model never names a node id.
type EditTarget int

const (
	NoEditTarget EditTarget = iota
	EditCreateBody
	EditDraftBody
	EditWorkflowBody
)

// It reports whether the card took the message, which it does even when the Draft is read-only.
func editBody(m Model, target EditTarget, apply func(TextEditor) TextEditor) (Model, bool) {
	if entry, ok := m.topEntry(); ok && target != NoEditTarget && entry.target == target {
		return entry.edit(m, apply), true
	}
	return m, false
}

func leaveDraft(d Draft, empty bool) (Draft, bool) {
	if empty {
		return d, true
	}
	d.DiscardConfirm = true
	return d, false
}

func answerDiscard(d Draft, binding Binding, bound bool) (Draft, bool) {
	switch {
	case bound && binding.Action == DiscardDraft:
		return d, true
	case bound && binding.Action == KeepDraft:
		d.DiscardConfirm = false
	}
	return d, false
}

type draftCardKeys struct {
	draft func(Model) Draft
	set   func(Model, Draft) Model
	close func(Model) Model
	save  func(Model) (Model, []Cmd)
	empty func(Model) bool
	own   func(Model, Binding, KeyMsg) (Model, []Cmd, bool)
	edit  func(Model, Binding, bool, KeyMsg) Model
}

// key is one key for a card holding a Draft. While saving it does nothing, before any binding is
// looked up; an edit clears the card's error.
func (c draftCardKeys) key(m Model, msg KeyMsg) (Model, []Cmd) {
	d := c.draft(m)
	if d.Saving {
		return m, nil
	}
	binding, ok := LookupBindingForMode(msg.Chord, m.CurrentMode())
	switch {
	case d.Conflict != nil:
		if ok && binding.Action == OverwriteDraft {
			d.BaseRevision, d.BaseText = d.Conflict.Revision, d.Conflict.Body
			d.Conflict = nil
			return c.save(c.set(m, d))
		}
		if ok && binding.Action == DiscardDraft {
			return c.close(m), nil
		}
		return m, nil
	case d.DiscardConfirm:
		d, gone := answerDiscard(d, binding, ok)
		if gone {
			return c.close(m), nil
		}
		return c.set(m, d), nil
	}
	if ok {
		switch binding.Action {
		case SaveDraftAction:
			return c.save(m)
		case CancelDraft:
			d, gone := leaveDraft(d, c.empty(m))
			if gone {
				return c.close(m), nil
			}
			return c.set(m, d), nil
		}
		if m, cmds, handled := c.own(m, binding, msg); handled {
			return m, cmds
		}
	}
	m = c.edit(m, binding, ok, msg)
	d = c.draft(m)
	d.Err = nil
	return c.set(m, d), nil
}

func editorKey(e TextEditor, binding Binding, bound bool, msg KeyMsg) TextEditor {
	if bound {
		return e.Key(binding.Action, editorSelectionChord(msg.Chord))
	}
	if msg.Text != "" {
		return e.Insert(msg.Text)
	}
	return e
}

func focusField(m Model, name Field) Model {
	if entry, ok := m.topEntry(); ok && entry.focus != nil && !entry.busy(m) && takesFocus(entry.fields, name) && (entry.hidden == nil || !entry.hidden(m, name)) {
		*entry.focus(&m) = name
	}
	return m
}

// chooseField focuses the choice field called name of the open card and gives it its choice at index; a text field, a
// field the card hides or a busy card changes nothing.
func chooseField(m Model, name Field, index int) Model {
	if entry, ok := m.topEntry(); ok && entry.focus == nil && entry.choose != nil && entry.choices != nil && !entry.busy(m) {
		// A card of one body has no focus to move: its choice is picked where it stands.
		if _, isChoice := entry.choices(m, name); isChoice {
			m = entry.pick(m, index)
		}
		return m
	}
	m = focusField(m, name)
	if entry, ok := m.topEntry(); ok && entry.choose != nil && !entry.busy(m) && *entry.focus(&m) == name && !takesText(entry.fields, name) {
		m = entry.pick(m, index)
	}
	return m
}

func takesFocus(list []FieldSpec, name Field) bool {
	return slices.ContainsFunc(list, func(f FieldSpec) bool { return f.Name == name })
}

func takesText(list []FieldSpec, name Field) bool {
	return slices.ContainsFunc(list, func(f FieldSpec) bool { return f.Name == name && f.Text })
}

// editFields is the one step that applies the shared field-editing actions before the card's own key handler: a bound
// NextField, PreviousField, NextChoice, PreviousChoice, DeleteInput or ClearInput the card offers in its current mode. A busy
// card takes none of them, and a choice action on a text field is left to the card, whose text takes it (left and right move
// the caret). Delete and clear on a field that takes no text, or that the card hides, are left to the card. It reports whether
// it took the key.
func (e cardEntry) editFields(m Model, msg KeyMsg) (Model, bool) {
	if e.busy(m) {
		return m, false
	}
	mode := e.keyMode(m)
	binding, bound := LookupBindingForMode(msg.Chord, mode)
	if !bound || binding.Mode != mode || !slices.ContainsFunc(e.editing, func(d fieldEditing) bool { return d.mode == mode && d.offers(binding.Action) }) {
		return m, false
	}
	switch binding.Action {
	case NextField, PreviousField:
		if e.focus == nil {
			return m, false
		}
		step := 1
		if binding.Action == PreviousField {
			step = -1
		}
		field := e.focus(&m)
		n := len(e.fields)
		at := max(slices.IndexFunc(e.fields, func(f FieldSpec) bool { return f.Name == *field }), 0)
		for i := 1; i <= n; i++ {
			next := e.fields[((at+step*i)%n+n)%n].Name
			if e.hidden == nil || !e.hidden(m, next) {
				*field = next
				break
			}
		}
	case OpenChoice:
		if e.focus == nil {
			return m, false
		}
		var opened bool
		if m, opened = e.openDropdown(m, *e.focus(&m)); !opened {
			return m, false
		}
	case NextChoice, PreviousChoice:
		if e.focus == nil || e.step == nil || takesText(e.fields, *e.focus(&m)) {
			return m, false
		}
		m = e.step(m, binding.Action == PreviousChoice)
	case DeleteInput, ClearInput:
		if e.text == nil {
			return m, false
		}
		var field Field
		if e.focus != nil {
			if field = *e.focus(&m); e.hidden != nil && e.hidden(m, field) {
				return m, false
			}
		}
		value, caret := e.text(&m)
		if value == nil {
			return m, false
		}
		var changed bool
		*value, changed = eraseText(*value, caret, field, binding.Action)
		if e.erased != nil {
			m = e.erased(m, binding.Action, changed)
		}
	default:
		return m, false
	}
	if e.clearErr != nil {
		m = e.clearErr(m)
	}
	return m, true
}

// Caret is where the caret sits in a single-line text field: Back runes before the end of the text, so the zero
// value is the end. Field names the field of the card it belongs to ("" for a one-field card); any other field of the
// card has its caret at the end.
type Caret struct {
	Field Field
	Back  int
}

func (c Caret) back(field Field, n int) int {
	if c.Field != field {
		return 0
	}
	return max(0, min(c.Back, n))
}

// Offset is the caret of field in UTF-16 units into text, as Tern takes it.
func (c Caret) Offset(field Field, text string) int {
	runes := []rune(text)
	return len(utf16.Encode(runes[:len(runes)-c.back(field, len(runes))]))
}

// isCaretChord says the chord moves or deletes at a text field's caret. The headless Tern delivers Ctrl+a and Ctrl+e
// as meta+a and meta+e.
func isCaretChord(chord string) bool {
	switch chord {
	case "left", "right", "home", "end", "ctrl+a", "ctrl+e", "meta+a", "meta+e", "delete":
		return true
	}
	return false
}

// delete at the start and clear of an empty field do not change the text.
func eraseText(value string, c *Caret, field Field, action Action) (string, bool) {
	runes := []rune(value)
	n := len(runes)
	at := n - c.back(field, n)
	*c = Caret{field, n - at}
	if action == ClearInput {
		*c = Caret{}
		return "", value != ""
	}
	if at == 0 {
		return value, false
	}
	from := prevBound(graphemeBounds(value, false), at)
	return string(slices.Delete(runes, from, at)), true
}

// editText applies one key to a single-line text field called field, whose caret is c. The caret chords move
// it or delete after it whatever else they are bound to, since a card calls this only for keys its text field takes; a
// key bound to anything else is not text; a key with no binding inserts its character, a space, or pasted text with its
// line breaks flattened at the caret. It reports whether the text changed. Backspace and ctrl+u are the shared
// DeleteInput and ClearInput actions, which eraseText applies.
func editText(value string, c *Caret, field Field, bound bool, msg KeyMsg) (string, bool) {
	runes := []rune(value)
	n := len(runes)
	at := n - c.back(field, n)
	*c = Caret{field, n - at}
	switch {
	case msg.Chord == "delete":
		if at == n {
			return value, false
		}
		to := nextBound(graphemeBounds(value, false), at)
		*c = Caret{field, n - at - (to - at)}
		return string(slices.Delete(runes, at, to)), true
	case msg.Chord == "left":
		*c = Caret{field, n - prevBound(graphemeBounds(value, false), at)}
	case msg.Chord == "right":
		*c = Caret{field, n - nextBound(graphemeBounds(value, false), at)}
	case msg.Chord == "home" || msg.Chord == "ctrl+a" || msg.Chord == "meta+a":
		*c = Caret{field, n}
	case msg.Chord == "end" || msg.Chord == "ctrl+e" || msg.Chord == "meta+e":
		*c = Caret{}
	case bound:
	default:
		text := typedText(msg)
		return string(slices.Insert(runes, at, []rune(text)...)), text != ""
	}
	return value, false
}

func typedText(msg KeyMsg) string {
	text := msg.Text
	switch {
	case msg.Chord == "space":
		text = " "
	case text == "" && utf8.RuneCountInString(msg.Chord) == 1:
		text = msg.Chord
	}
	return singleLineText(text)
}
