package model

import "testing"

func TestKeepColumnShowsTheFirstColumnWithACardWhenTheShownOneIsEmpty(t *testing.T) {
	m := Model{Page: PageBoard, Cols: 160, Issues: []Issue{{UID: "a", Status: "open", Owner: new("dana")}}}
	m.Board.Mode, m.Board.Column = BoardLane, ColumnOpen
	m = m.keepColumn()
	if m.Board.Column != ColumnInProgress {
		t.Errorf("column %q, want in-progress, the first with a card", m.Board.Column)
	}
	m.Board.Column = ColumnInProgress
	if got := m.keepColumn().Board.Column; got != ColumnInProgress {
		t.Errorf("a column with cards changed to %q", got)
	}
}
