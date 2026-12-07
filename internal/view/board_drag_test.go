package view_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

func TestDecodeDrag(t *testing.T) {
	const lane2 = "main.columns.list.board.lane2"
	const other = "main.columns.list.board.lane0.cards.u9"
	drag := func(lane string) string { return view.DragAct(view.CardDragAct, lane) }
	drop := func(lane string) string { return view.DragAct(view.LaneDropAct, lane) }
	tests := []struct {
		name          string
		id, act, item string
		value         any
		want          model.Msg
	}{
		{"reorder", lane2 + ".cards", drag("in-progress"), lane2 + ".cards.u1", float64(3), model.CardDropped{UID: "u1", Column: 2, Lane: "in-progress", Reorder: true, Index: 3}},
		{"reorder index as int", lane2 + ".cards", drag("in-progress"), lane2 + ".cards.u1", 0, nil},
		{"reorder index as text", lane2 + ".cards", drag("in-progress"), lane2 + ".cards.u1", "3", nil},
		{"two digit lane", "main.columns.list.board.lane12.cards", drag("x"), "main.columns.list.board.lane12.cards.u1", float64(0), model.CardDropped{UID: "u1", Column: 12, Lane: "x", Reorder: true}},
		{"drop on a column", lane2, drop("in-progress"), other, "after", model.CardDropped{UID: "u9", Column: 2, Lane: "in-progress"}},
		{"drop on an id with a colon", lane2, drop("area:ui"), other, "after", model.CardDropped{UID: "u9", Column: 2, Lane: "area:ui"}},
		{"reorder in an id with a colon", lane2 + ".cards", drag("a:b:c"), lane2 + ".cards.u1", float64(1), model.CardDropped{UID: "u1", Column: 2, Lane: "a:b:c", Reorder: true, Index: 1}},
		{"drop on Done", lane2, drop(model.ColumnDone), other, "after", model.CardDropped{UID: "u9", Column: 2, Lane: "done"}},
		{"reorder in Done", lane2 + ".cards", drag(model.ColumnDone), lane2 + ".cards.u1", float64(0), model.CardDropped{UID: "u1", Column: 2, Lane: "done", Reorder: true}},
		{"act without a column id", lane2, view.LaneDropAct, other, "after", nil},
		{"reorder item from another list", lane2 + ".cards", drag("l"), "main.columns.list.board.lane1.cards.u1", float64(0), nil},
		{"reorder item is the list itself", lane2 + ".cards", drag("l"), lane2 + ".cards", float64(0), nil},
		{"reorder on the column", lane2, drag("l"), lane2 + ".cards.u1", float64(0), nil},
		{"drop on the card list", lane2 + ".cards", drop("l"), lane2 + ".cards.u1", "after", nil},
		{"drop item without a card", lane2, drop("l"), "main.columns.list.board.lane0.cards", "after", nil},
		{"drop item that is not a card", lane2, drop("l"), "main.columns.list.board.lane0.cards.", "after", nil},
		{"drop item outside the Board", lane2, drop("l"), "elsewhere.cards.u1", "after", nil},
		{"column not a number", "main.columns.list.board.laneX", drop("l"), other, "after", nil},
		{"id outside the Board", "other.lane2", drop("l"), other, "after", nil},
		{"other act", lane2, "press", other, "after", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := view.DecodeDrag(tt.id, tt.act, tt.item, tt.value); got != tt.want {
				t.Errorf("DecodeDrag = %#v, want %#v", got, tt.want)
			}
		})
	}
}
