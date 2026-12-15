package model_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func legendPane(t *testing.T, cols int) model.Model {
	t.Helper()
	m, _ := model.Update(model.Model{}, model.Start{Workspace: "/repo"})
	m, _ = model.Update(m, model.ResizeMsg{Cols: cols})
	return m
}

func TestLegendTapUnfoldsAtEveryWidthAndFoldsOnAKeyOrAModeChange(t *testing.T) {
	for _, cols := range []int{model.MinCols, model.FoldedLegendCols - 1, model.FoldedLegendCols, 160} {
		m := legendPane(t, cols)
		if !m.LegendFolded() {
			t.Fatalf("%d columns: legend starts open", cols)
		}
		m, _ = model.Update(m, model.ToggleLegendMsg{})
		if m.LegendFolded() {
			t.Errorf("%d columns: a tap on the chip leaves the legend folded", cols)
		}
		folded, _ := model.Update(m, model.KeyMsg{Chord: "j"})
		if !folded.LegendFolded() {
			t.Errorf("%d columns: a key leaves the legend open", cols)
		}
		moded, _ := model.Update(m, model.KeyMsg{Chord: "/"})
		if !moded.LegendFolded() {
			t.Errorf("%d columns: a mode change leaves the legend open", cols)
		}
		again, _ := model.Update(m, model.ToggleLegendMsg{})
		if !again.LegendFolded() {
			t.Errorf("%d columns: a second tap does not fold it", cols)
		}
	}
}

func TestOpenLegendSurvivesAResizePastEightyColumns(t *testing.T) {
	m := legendPane(t, model.FoldedLegendCols-1)
	m, _ = model.Update(m, model.ToggleLegendMsg{})
	m, _ = model.Update(m, model.ResizeMsg{Cols: 160})
	if m.LegendFolded() {
		t.Error("widening the Pane folded the open legend")
	}
	m, _ = model.Update(m, model.ResizeMsg{Cols: model.FoldedLegendCols - 1})
	if m.LegendFolded() {
		t.Error("widening the Pane past eighty columns and back folded the open legend")
	}
}

// A message that is not a key can change the mode (a tap that moves the focus): the open legend folds with it.
func TestOpenLegendFoldsOnAModeChangeFromANonKeyMessage(t *testing.T) {
	m := dragBoard(t, dragCard("a"))
	before := m.CurrentMode()
	m, _ = model.Update(m, model.ToggleLegendMsg{})
	moved, _ := model.Update(m, model.FocusColumnMsg{Column: model.ColumnCollections})
	if moved.CurrentMode() == before {
		t.Fatalf("FocusColumnMsg left the mode at %q: the case does not change mode", before)
	}
	if !moved.LegendFolded() {
		t.Error("a mode change from a non-key message left the legend open")
	}
	same, _ := model.Update(m, model.PaneRowsMsg{Rows: 40})
	if same.LegendFolded() {
		t.Error("a message that keeps the mode folded the legend")
	}
}

// Esc closes a Board card's menu and does nothing else; the open legend folds with it, as with every key.
func TestEscThatClosesACardMenuFoldsTheOpenLegend(t *testing.T) {
	m := dragBoard(t, dragCard("a"))
	m, _ = model.Update(m, model.CardMenuMsg{UID: m.SelectedUID, Open: true})
	if _, ok := m.CardMenu(); !ok {
		t.Fatal("the card menu did not open")
	}
	m, _ = model.Update(m, model.ToggleLegendMsg{})
	m, _ = model.Update(m, model.KeyMsg{Chord: "escape"})
	if _, ok := m.CardMenu(); ok {
		t.Error("Esc left the card menu open")
	}
	if !m.LegendFolded() {
		t.Error("the Esc that closed the card menu left the legend open")
	}
}

// While a popup card, a select inside it or the Menu is open the legend shows its clickable hints, at any width, and folds again
// once the layer closes.
func TestLegendShowsWhileALayerIsOpenAndFoldsWhenItCloses(t *testing.T) {
	for _, cols := range []int{model.MinCols, 160} {
		for name, layer := range map[string]struct {
			open  func(model.Model) model.Model
			close string
		}{
			"card": {func(m model.Model) model.Model { return cardKeys(m, "f") }, "escape"},
			"menu": {func(m model.Model) model.Model { return cardKeys(m, "escape") }, "escape"},
			"select": {func(m model.Model) model.Model {
				m = cardKeys(m, "f")
				m, _ = model.Update(m, model.FocusFieldMsg{Field: model.FilterProject})
				m, _ = model.Update(m, model.DropdownToggleMsg{Field: model.FilterProject, Open: true})
				if !m.Dropdown.Open {
					t.Fatal("the select did not open")
				}
				return m
			}, "escape"},
		} {
			m, _ := model.Update(dragBoard(t, dragCard("a")), model.ResizeMsg{Cols: cols})
			if !m.LegendFolded() {
				t.Fatalf("%s at %d columns: legend starts open", name, cols)
			}
			m = layer.open(m)
			if m.TopCard() == model.NoCard {
				t.Fatalf("%s at %d columns: no layer open", name, cols)
			}
			if m.LegendFolded() {
				t.Errorf("%s at %d columns: the layer's legend is folded", name, cols)
			}
			for m.TopCard() != model.NoCard {
				m, _ = model.Update(m, model.KeyMsg{Chord: layer.close})
			}
			if !m.LegendFolded() {
				t.Errorf("%s at %d columns: the legend stays open after the layer closed", name, cols)
			}
		}
	}
}

// A context menu pick and a toast's button run a chord with no key: the open legend folds for them too.
func TestOpenLegendFoldsOnAMenuPickAndAToastButton(t *testing.T) {
	m := dragBoard(t, dragCard("a"))
	m, _ = model.Update(m, model.ToggleLegendMsg{})
	picked, _ := model.Update(m, model.ContextMenuPickMsg{UID: m.SelectedUID, Chord: "j", Mode: m.CurrentMode()})
	if !picked.LegendFolded() {
		t.Error("a context menu pick left the legend open")
	}
	m.Toast = &model.Toast{Seq: 1, UID: m.SelectedUID, Chord: "j", Mode: m.CurrentMode()}
	pressed, _ := model.Update(m, model.ToastPressMsg{Seq: 1})
	if !pressed.LegendFolded() {
		t.Error("a toast button left the legend open")
	}
}

// Every click that runs something folds the open legend, not only keys: a Board card's Move to, a Config button, the expand
// chevron and Show more. A data load does not.
func TestOpenLegendFoldsOnEveryUserActionAndNotOnAPassiveMessage(t *testing.T) {
	base := dragBoard(t, dragCard("a"))
	base, _ = model.Update(base, model.ToggleLegendMsg{})
	for name, msg := range map[string]model.Msg{
		"move card":    model.MoveCardMsg{UID: base.SelectedUID, Column: "in-progress"},
		"config act":   model.ConfigActMsg{},
		"chevron":      model.ActionMsg{Action: model.ToggleExpansion, Value: "a"},
		"show more":    model.ShowMoreDoneMsg{},
		"open row":     model.ActionMsg{Action: model.OpenRow, Value: "a"},
		"jump":         model.JumpIssueMsg{UID: "a"},
		"activity tab": model.ActivityTabMsg{Tab: 0},
		"detail fact":  model.DetailFactPressMsg{UID: base.SelectedUID, Chord: "shift+b"},
	} {
		if m, _ := model.Update(base, msg); !m.LegendFolded() {
			t.Errorf("%s left the legend open", name)
		}
	}
	for name, msg := range map[string]model.Msg{
		"resize":  model.ResizeMsg{Cols: 150},
		"day end": model.DayEnded{},
		"data":    model.SnapshotLoaded{},
		"relay":   model.AgentStatesMsg{},
	} {
		if m, _ := model.Update(base, msg); m.LegendFolded() {
			t.Errorf("%s folded the legend", name)
		}
	}
}

// Starting an in-place edit of the Issue body, or commenting on a selection, folds the legend; the doc's end-of-edit report and its
// text updates do not, so a legend the user just opened with the chip stays open.
func TestOpenLegendFoldsWhenABodyDocEditStartsOnly(t *testing.T) {
	base := dragBoard(t, dragCard("a"))
	base, _ = model.Update(base, model.ToggleLegendMsg{})
	for name, tc := range map[string]struct {
		msg  model.Msg
		fold bool
	}{
		"edit starts":       {model.BodyEditing{UID: "a", On: true}, true},
		"selection comment": {model.SelectionComment{UID: "a", Quote: "q", Note: "n"}, true},
		"edit ends":         {model.BodyEditing{UID: "a", On: false}, false},
		"body edited":       {model.BodyEdited{UID: "a", Text: "x"}, false},
	} {
		if m, _ := model.Update(base, tc.msg); m.LegendFolded() != tc.fold {
			t.Errorf("%s: legend folded = %v, want %v", name, m.LegendFolded(), tc.fold)
		}
	}
}
