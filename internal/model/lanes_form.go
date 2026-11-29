package model

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const (
	ModeLanesForm    Mode   = "lanes-form"
	LanesSubmit      Action = "lanes-submit"
	LanesCancel      Action = "lanes-cancel"
	LanesStopSharing Action = "lanes-stop-sharing"
)

const (
	LanesNames Field = "names"
	LanesDays  Field = "days"
	LanesCards Field = "cards"
	// LanesShare is where a save writes: this machine's Lane list file or the Project's shared list.
	LanesShare Field = "share"
)

// Save to is a choice: 0 is this machine, 1 the Project.
var lanesTable = fieldTable[LanesFormState]{
	form: func(m *Model) *LanesFormState { return &m.LanesForm },
	fields: []formField[LanesFormState]{
		textField(LanesNames, func(f *LanesFormState) *string { return &f.Text }),
		textField(LanesDays, func(f *LanesFormState) *string { return &f.Days }),
		textField(LanesCards, func(f *LanesFormState) *string { return &f.Cards }),
		yesNoField(LanesShare, func(f *LanesFormState) *bool { return &f.Share }),
	},
}

var LanesFields = lanesTable.specs()

// LanesFormState writes to the Lane list file when saving to this machine and to the Project's tern.lanes metadata when sharing.
type LanesFormState struct {
	formCard
	Text, Days, Cards string
	Share             bool
	// ErrField is the field Err is about: the error draws under it. It is empty for a failure of the save itself, which draws
	// at the bottom of the card.
	ErrField Field
	// ProjectID and Revision are the Project as read with the list when the card opened; a shared write is guarded on
	// Revision, which a conflict moves to the revision read with the Project's list as it stands.
	ProjectID, Revision int64
	// Sent and SentShare are the write the card is waiting on, so only its own result closes or fails the card.
	Sent      SaveLanes
	SentShare ShareLanes
	// Opened is the shared list the card was filled from, or the one its last conflict showed, and Resent says a conflict already sent the write again. A conflict
	// answer whose list equals Opened came from a Project revision raised by a write to other metadata, so the share is sent
	// once more on the new revision.
	Opened openedShare
	Resent bool
}

func (f LanesFormState) Value(name Field) string { return lanesTable.value(f, name) }

// openLanesForm is `B`. It waits for the saved Lane list to load: a card prefilled with the default would overwrite it on save.
// An unreadable Lane list file keeps it closed unless the Project shares its list, which the card then edits.
func openLanesForm(m Model) Model {
	m.lanesWanted = false
	if !m.Board.loaded {
		return m.say("The Lane list is still loading.")
	}
	if m.Board.fileErr != nil && !m.Board.Shared {
		return m.fail(Cannot("open", "Lanes", m.Board.fileErr))
	}
	m.LanesForm = LanesFormState{Open: true, Field: LanesNames, Text: strings.Join(m.LaneList(), ", "), Share: m.Board.Shared,
		ProjectID: m.Board.projectID, Revision: m.Board.revision, Opened: m.Board.openedShare()}
	if m.Board.DoneDays > 0 {
		m.LanesForm.Days = strconv.Itoa(m.Board.DoneDays)
	}
	if m.Board.DoneCards > 0 {
		m.LanesForm.Cards = strconv.Itoa(m.Board.DoneCards)
	}
	return m
}

// SharesLanes says the Project holds a shared Lane list that stopping sharing would clear: one in use, or a value that is not a
// Lane list (the Project was read, yet its value left unused).
func (m Model) SharesLanes() bool {
	return m.Board.Shared || m.Board.projectID != 0 && m.Board.sharedErr != nil
}

// LanesMeta is the line under the Lanes card's head that says which Lane list the Board uses now.
func (m Model) LanesMeta() string {
	switch {
	case m.Board.Shared:
		return "Using the Project's shared list"
	case len(m.Board.Lanes) > 0 || m.Board.DoneDays > 0 || m.Board.DoneCards > 0:
		return "Using this machine's list"
	}
	return "Using the built-in list"
}

func (m Model) UnusedLabels() []string {
	lanes := m.LaneList()
	var unused []string
	for _, issue := range m.Issues {
		for _, label := range issue.Labels {
			if !slices.Contains(lanes, label) && !slices.Contains(unused, label) {
				unused = append(unused, label)
			}
		}
	}
	slices.Sort(unused)
	return unused
}

// parseLanes reads the Lanes card's text. An empty field gives no Lanes, which restores the default list; a name that cannot be a Lane is refused with
// an error naming it.
func parseLanes(text string) ([]string, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	var lanes []string
	for i, entry := range strings.Split(text, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return nil, fmt.Errorf("Entry %d is empty.", i+1)
		}
		label, err := CheckLabel(entry)
		if err != nil {
			return nil, fmt.Errorf("%q %w.", shortEntry(entry), err)
		}
		if IsPriorityLabel(label) {
			return nil, fmt.Errorf("%q is a priority label kata will not add; use priority instead.", shortEntry(entry))
		}
		if slices.Contains(lanes, label) {
			return nil, fmt.Errorf("%q appears twice.", label)
		}
		lanes = append(lanes, label)
	}
	return lanes, nil
}

const (
	maxDoneDays  = 3650
	maxDoneCards = 500
)

// parseDone reads a Done limit field called name: blank is 0, the default; anything but a whole number from 1 to max is refused naming the field.
func parseDone(text, name string, max int) (int, error) {
	if text = strings.TrimSpace(text); text == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive whole number.", name)
	}
	if n > max {
		return 0, fmt.Errorf("%s must be at most %d.", name, max)
	}
	return n, nil
}

func shortEntry(text string) string {
	const n = 20
	if r := []rune(text); len(r) > n {
		return string(r[:n]) + "…"
	}
	return text
}

func updateLanesFormKey(m Model, msg KeyMsg) (Model, []Cmd) {
	form := &m.LanesForm
	binding, bound := LookupBindingForMode(msg.Chord, ModeLanesForm)
	switch {
	case bound && binding.Action == LanesSubmit:
		lanes, err := parseLanes(form.Text)
		var days, cards int
		bad := LanesNames
		if err == nil {
			bad = LanesDays
			days, err = parseDone(form.Days, "Days back", maxDoneDays)
		}
		if err == nil {
			bad = LanesCards
			cards, err = parseDone(form.Cards, "Most cards", maxDoneCards)
		}
		if err != nil {
			form.Err, form.ErrField = err, bad
			return m, nil
		}
		if slices.Equal(lanes, DefaultLanes()) {
			lanes = nil // the default stays unset, so a later change of the default reaches the Project
		}
		if form.Share {
			return m.shareLaneList(lanes, days, cards, false)
		}
		if m.Board.fileErr != nil {
			form.Err, form.ErrField = errors.New(Cannot("save", "Lanes", m.Board.fileErr)), ""
			return m, nil
		}
		form.Saving, form.Err, form.ErrField = true, nil, ""
		save := SaveLanes{ProjectUID: m.Collection.ProjectUID, ProjectName: m.Collection.Title, Lanes: slices.Clone(lanes), DoneDays: days, DoneCards: cards}
		form.Sent = save
		return m, []Cmd{save}
	case bound && binding.Action == LanesStopSharing:
		if !m.SharesLanes() && form.ProjectID != 0 {
			form.Err, form.ErrField = errors.New("The Project shares no Lane list."), ""
			return m, nil
		}
		return m.shareLaneList(nil, 0, 0, true)
	case bound && binding.Action == LanesCancel:
		lanesTable.clear(&m)
	default:
		if !lanesTable.typeKey(&m, binding, bound, msg) && bound && binding.Action == InputSpace {
			lanesTable.stepFocused(&m, false)
		}
	}
	return m, nil
}
