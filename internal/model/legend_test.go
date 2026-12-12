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
		moded, _ := model.Update(m, model.KeyMsg{Chord: "n"})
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
