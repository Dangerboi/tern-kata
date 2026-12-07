package view

import (
	"strconv"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// Board drag and drop (Tern 0.9.32). Each column's card list on the columns layout is a drag container with CardDragAct, and
// each column a drop target with LaneDropAct. Tern names the dragged card by its full node id (CardID) in the event's
// item, and the container or target by its own id. Tern splits an act at its first "=" and uses the event's value for the
// drop side or index, so each act carries the id of the column its frame drew after a ":" (the act name holds none): a drop
// from a frame drawn before the columns changed then names the column the user saw, and the model refuses it if the column
// is another one now.
const (
	CardDragAct = "card-drag"
	LaneDropAct = "lane-drop"
	// LaneRole marks a column of the columns layout, for BoardDropCSS.
	LaneRole = "tern-kata.lane"
	// DragGenRole prefixes the drag generation in the role of each column's card list; see model.Model.BoardDragGen.
	DragGenRole = "tern-kata.drag-"
)

// DragAct is act (CardDragAct or LaneDropAct) for the column with the id lane, kept whole after the first ":".
func DragAct(act, lane string) string { return act + ":" + lane }

// DecodeDrag turns a drag or drop on the Board into a CardDropped: a CardDragAct on a column's card list (value the new 0-based
// index, a number) is a Reorder, which the Board ignores, and a LaneDropAct on a column (value "before" or "after") a drop on that
// column. Anything else, or an id or item that names no column and card, is nil.
func DecodeDrag(id, fullAct, item string, value any) model.Msg {
	act, lane, ok := strings.Cut(fullAct, ":")
	if !ok {
		return nil
	}
	column, rest, ok := laneOf(id)
	if !ok {
		return nil
	}
	switch act {
	case CardDragAct:
		index, ok := dragIndex(value)
		if !ok || rest != ".cards" {
			return nil
		}
		if uid := strings.TrimPrefix(item, id+"."); uid != "" && uid != item {
			return model.CardDropped{UID: uid, Column: column, Lane: lane, Reorder: true, Index: index}
		}
	case LaneDropAct:
		if rest != "" {
			return nil
		}
		if _, tail, ok := laneOf(item); ok {
			if uid, ok := strings.CutPrefix(tail, ".cards."); ok && uid != "" {
				return model.CardDropped{UID: uid, Column: column, Lane: lane}
			}
		}
	}
	return nil
}

// laneOf splits a node id inside the Board's columns into the column index and what follows the column's own id.
func laneOf(id string) (column int, rest string, ok bool) {
	tail, ok := strings.CutPrefix(id, BoardID+".lane")
	if !ok {
		return 0, "", false
	}
	digits := 0
	for digits < len(tail) && tail[digits] >= '0' && tail[digits] <= '9' {
		digits++
	}
	column, err := strconv.Atoi(tail[:digits])
	if err != nil {
		return 0, "", false
	}
	return column, tail[digits:], true
}

// dragIndex reads the new index Tern sends with a Reorder: a JSON number, which decodes as a float64.
func dragIndex(value any) (int, bool) {
	f, ok := value.(float64)
	return int(f), ok
}
