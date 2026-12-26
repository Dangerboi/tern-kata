package driver_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern/sdk/go/tern"
)

// dragPane is a Board with a in Open, b in In progress and c in Needs attention, with a selected.
func dragPane(t *testing.T) driver.State {
	t.Helper()
	s := boardPane(t, boardCard("a"), ownedBy(boardCard("b"), "dana"), stuck(boardCard("c"), "CI is red"))
	s.Model.NativeMenu = true
	return step(t, s, model.SelectMsg{UID: "a"}).State
}

func laneID(i int) string { return fmt.Sprintf("%s.lane%d", view.BoardID, i) }

func roleWords(n tern.WireNode) []string {
	role, _ := n.P["role"].(string)
	return strings.Fields(role)
}

func TestEveryColumnTakesDropsAndEveryCardListDrags(t *testing.T) {
	s := dragPane(t)
	nodes := wireNodes(t, view.Render(s.Model, now))
	for i, column := range s.Model.BoardColumns() {
		lane := node(t, nodes, laneID(i))
		if got, want := lane.P["drop"], "lane-drop:"+column.ID; got != want {
			t.Errorf("column %d drop = %v, want %s", i, got, want)
		}
		if !containsWord(roleWords(lane), view.LaneRole) {
			t.Errorf("column %d role = %v, want it to hold %s", i, lane.P["role"], view.LaneRole)
		}
		list := node(t, nodes, laneID(i)+".cards")
		if got, want := list.P["drag"], "card-drag:"+column.ID; got != want {
			t.Errorf("column %d card list drag = %v, want %s", i, got, want)
		}
		if !containsWord(roleWords(list), view.FillRole) {
			t.Errorf("column %d card list role = %v, want it to keep %s", i, list.P["role"], view.FillRole)
		}
		if _, ok := list.P["drop"]; ok {
			t.Errorf("column %d card list takes drops: the column is the only target", i)
		}
	}
}

func containsWord(words []string, want string) bool {
	for _, w := range words {
		if w == want {
			return true
		}
	}
	return false
}

func TestADropTheModelIgnoresStillChangesTheCardListNodeAndOnlyItsRole(t *testing.T) {
	s := dragPane(t)
	before := node(t, wireNodes(t, view.Render(s.Model, now)), laneID(0)+".cards")
	// a is the only card of its column, so a Reorder is a drop the Board has nothing to do for.
	after := step(t, s, model.CardDropped{UID: "a", Column: 0, Reorder: true, Index: 0}).State
	changed := node(t, wireNodes(t, view.Render(after.Model, now)), laneID(0)+".cards")
	if reflect.DeepEqual(before.P["role"], changed.P["role"]) {
		t.Errorf("card list role stayed %v after a drop, so Tern would not put the card back at once", before.P["role"])
	}
	if !containsWord(roleWords(changed), view.FillRole) {
		t.Errorf("card list role = %v lost %s", changed.P["role"], view.FillRole)
	}
	was, got := withoutRole(before.P), withoutRole(changed.P)
	if !reflect.DeepEqual(was, got) {
		t.Errorf("card list props changed beyond the role: %v became %v", was, got)
	}
}

func withoutRole(p map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range p {
		if k != "role" {
			out[k] = v
		}
	}
	return out
}

func TestOnlyTheSelectedCardHasAMoreButtonThatOpensItsMenu(t *testing.T) {
	s := dragPane(t)
	nodes := wireNodes(t, view.Render(s.Model, now))
	var more []string
	for _, n := range nodes {
		if strings.HasSuffix(n.ID, ".id.more") {
			more = append(more, n.ID)
		}
	}
	selected := rowOf(t, s.Model, view.BoardID, "a")
	if want := []string{selected + ".id.more"}; !reflect.DeepEqual(more, want) {
		t.Fatalf("more buttons = %v, want only the selected card's %v", more, want)
	}
	menu := node(t, nodes, selected+".id.more")
	// Without text or an icon Tern draws the trigger as a … button.
	if menu.K != "menu" || menu.P["trigger"] != "quiet" || menu.P["text"] != nil || menu.P["icon"] != nil || menu.P["open"] != nil {
		t.Errorf("more menu = %v %v, want a closed menu with a quiet … trigger", menu.K, menu.P)
	}
}

// cardMenuRows reads the … menu of card a: its rows' labels in order, "-" for a separator, and each row's id ("" for a
// separator).
func cardMenuRows(t *testing.T, s driver.State) (labels, ids []string) {
	t.Helper()
	menu := node(t, wireNodes(t, view.Render(s.Model, now)), rowOf(t, s.Model, view.BoardID, "a")+".id.more")
	return menuRows(t, menu.P["items"])
}

func menuRows(t *testing.T, items any) (labels, ids []string) {
	t.Helper()
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	for _, item := range rows {
		var row struct{ ID, Label string }
		if json.Unmarshal(item, &row) != nil {
			labels, ids = append(labels, "-"), append(ids, "")
			continue
		}
		labels, ids = append(labels, row.Label), append(ids, row.ID)
	}
	return labels, ids
}

// openCardMenu presses card a's … button, as Tern reports it, and returns the Pane and the menu's node id.
func openCardMenu(t *testing.T, s driver.State) (driver.State, string) {
	t.Helper()
	id := rowOf(t, s.Model, view.BoardID, "a") + ".id.more"
	return step(t, s, &tern.Toggle{ID: id, Open: true}).State, id
}

func cardMenuDrawnOpen(t *testing.T, s driver.State, id string) bool {
	t.Helper()
	open, _ := node(t, wireNodes(t, view.Render(s.Model, now)), id).P["open"].(bool)
	return open
}

func TestTheCardMenuHoldsTheRightClickRows(t *testing.T) {
	s, id := openCardMenu(t, dragPane(t))
	if !cardMenuDrawnOpen(t, s, id) {
		t.Fatal("the card menu the pointer opened is not drawn open")
	}
	right, _ := node(t, wireNodes(t, view.Render(s.Model, now)), rowOf(t, s.Model, view.BoardID, "a")).P["actions"].(map[string]any)
	wantLabels, wantIDs := menuRows(t, right["menu"])
	labels, ids := cardMenuRows(t, s)
	if !reflect.DeepEqual(labels, wantLabels) || !reflect.DeepEqual(ids, wantIDs) {
		t.Errorf("card menu rows = %q %q, want the right-click menu's %q %q", labels, ids, wantLabels, wantIDs)
	}
}

// A menu row sends its whole id as the act: the Close row opens the Close card on the card and closes the menu.
func TestACardMenuRowRunsItsKeyAndClosesTheMenu(t *testing.T) {
	s, id := openCardMenu(t, dragPane(t))
	labels, ids := cardMenuRows(t, s)
	i := slices.Index(labels, "Close…")
	if i < 0 {
		t.Fatalf("card menu rows = %q, want a Close… row", labels)
	}
	out := step(t, s, &tern.Action{ID: id, Act: ids[i]})
	if form := out.State.Model.CloseForm; !form.Open || form.UID != "a" {
		t.Errorf("Close card = %+v, want open on a", form)
	}
	// An open menu would draw over the card.
	if cardMenuDrawnOpen(t, out.State, id) {
		t.Error("the card menu stays open after a pick that opens a card")
	}
}

// Tern leaves keys to the Pane, so it is the Pane that closes the menu on one.
func TestAKeyOrTheMenusOwnToggleClosesTheCardMenu(t *testing.T) {
	open, id := openCardMenu(t, dragPane(t))
	for _, c := range []struct {
		name string
		in   any
		// moves says the message still does its own work after closing the menu.
		moves bool
	}{
		{name: "toggle", in: &tern.Toggle{ID: id}},
		{name: "esc", in: key("escape")},
		{name: "a move key", in: key("right"), moves: true},
	} {
		m := step(t, open, c.in).State.Model
		if _, ok := m.CardMenu(); ok {
			t.Errorf("%s: the card menu stays open", c.name)
		}
		still := m.BoardShown() && m.SelectedUID == "a" && m.TopCard() == model.NoCard && m.Focus == open.Model.Focus
		if still == c.moves {
			t.Errorf("%s: Board shown %v, selected %q, top card %v, focus %v; want the key's own work %v", c.name, m.BoardShown(), m.SelectedUID, m.TopCard(), m.Focus, c.moves)
		}
	}
	// The menu belongs to the selected card: one asked for another card does not open.
	if _, ok := step(t, dragPane(t), model.CardMenuMsg{UID: "b", Open: true}).State.Model.CardMenu(); ok {
		t.Error("a card menu opened for a card that is not selected")
	}
}

func TestTheSelectedCardsMenuIsTheLastChildOfTheWrappingBadgeRowWithItsRole(t *testing.T) {
	s := dragPane(t)
	nodes := wireNodes(t, view.Render(s.Model, now))
	selected := rowOf(t, s.Model, view.BoardID, "a")
	row := node(t, nodes, selected+".id")
	if got := row.P["wrap"]; got != true {
		t.Errorf("first row wrap = %v, want true", got)
	}
	var ids []string
	for _, c := range row.C {
		ids = append(ids, c.ID)
	}
	if want := []string{selected + ".id.short", selected + ".id.more"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("first row children = %v, want %v", ids, want)
	}
	if !containsWord(roleWords(node(t, nodes, selected+".id.more")), view.CardMoreRole) {
		t.Errorf("more role = %v, want it to hold %s", node(t, nodes, selected+".id.more").P["role"], view.CardMoreRole)
	}
	// A card that is not selected has no menu.
	if hasNode(nodes, rowOf(t, s.Model, view.BoardID, "b")+".id.more") {
		t.Errorf("an unselected card has a more menu")
	}
}

// A Tern menu row sends its whole id as the act, with no value; the Close row of the right-click menu still opens the Close card.
func TestAMenuRowSentAsAWholeActOpensTheCloseCard(t *testing.T) {
	s := dragPane(t)
	out := step(t, s, &tern.Action{ID: rowOf(t, s.Model, view.BoardID, "a"), Act: view.ContextMenuPickClick("a", model.ModeBoard, "", "x")})
	if form := out.State.Model.CloseForm; !form.Open || form.UID != "a" {
		t.Errorf("Close card = %+v, want open on a", form)
	}
}

func TestTheCardMenuRefusesTurningOnTheUnblockNoticeUnderAnOldDaemon(t *testing.T) {
	s := dragPane(t)
	s.Model.Daemon.Version = "v0.26.0"
	menu := node(t, wireNodes(t, view.Render(s.Model, now)), rowOf(t, s.Model, view.BoardID, "a")+".id.more")
	items, _ := menu.P["items"].([]any)
	for _, item := range items {
		row, _ := item.(map[string]any)
		if row["label"] != "Tell when unblocked" {
			continue
		}
		if reason, _ := row["disabled"].(string); reason == "" {
			t.Errorf("row %v is enabled under v0.26.0", row)
		}
		return
	}
	t.Fatalf("no Tell when unblocked row in the card menu %v", menu.P["items"])
}

// Tern keeps the pointer's open state with the menu's node, so each close the Pane makes itself draws a new, closed node, and
// what the old one still reports says nothing.
func TestClosingTheCardMenuFromThePaneDrawsANewClosedNode(t *testing.T) {
	s, id := openCardMenu(t, dragPane(t))
	card := rowOf(t, s.Model, view.BoardID, "a")
	for i, chord := range []string{"escape", "escape"} { // twice in a row: the second close needs another new node
		out := step(t, s, key(chord))
		for _, op := range out.Ops {
			if op[0] == "set" {
				t.Errorf("%s: sends %v", chord, op)
			}
		}
		next := card + ".id.more-" + strconv.Itoa(i+1)
		nodes := wireNodes(t, view.Render(out.State.Model, now))
		if hasNode(nodes, id) || node(t, nodes, next).P["open"] != nil {
			t.Errorf("%s: want only the closed node %s", chord, next)
		}
		for _, open := range []bool{true, false} {
			late := step(t, out.State, &tern.Toggle{ID: id, Open: open}).State
			if _, shown := late.Model.CardMenu(); shown {
				t.Errorf("%s: the replaced node's toggle %v opened the menu", chord, open)
			}
		}
		s = step(t, out.State, &tern.Toggle{ID: next, Open: true}).State
		if kept := step(t, s, &tern.Toggle{ID: id}).State; !cardMenuDrawnOpen(t, kept, next) {
			t.Errorf("%s: the replaced node's toggle closed the new menu", chord)
		}
		id = next
	}
	// Tern closed it itself, so the node stays.
	if closed := step(t, s, &tern.Toggle{ID: id}).State; !hasNode(wireNodes(t, view.Render(closed.Model, now)), id) {
		t.Error("the menu's own close replaced its node")
	}
}

// herdrKinds are the node kinds the Herdr mod draws (KINDS in kata-herdr's main.js); it draws any other as its name in text.
var herdrKinds = strings.Fields("col row card section text md code badge button icon spacer rule kbd input editor field list item table overlay empty select switch tabs toast progress calendar")

func TestAClientWithoutMenusGetsOnlyKindsItDrawsAndTheOverlayMenu(t *testing.T) {
	drawsOnly := func(name string, s driver.State) {
		t.Helper()
		for _, n := range wireNodes(t, view.Render(s.Model, now)) {
			if !slices.Contains(herdrKinds, n.K) {
				t.Errorf("%s: node %s has kind %q, which the client does not draw", name, n.ID, n.K)
			}
		}
	}
	s := dragPane(t)
	s.Model.NativeMenu = false
	button := rowOf(t, s.Model, view.BoardID, "a") + ".id.more"
	actions, _ := node(t, wireNodes(t, view.Render(s.Model, now)), button).P["actions"].(map[string]any)
	act, value, _ := strings.Cut(fmt.Sprint(actions["click"]), "=")
	s = step(t, s, &tern.Action{ID: button, Act: act, Value: value}).State
	drawsOnly("Board with its card menu", s)
	rows := node(t, wireNodes(t, view.Render(s.Model, now)), "layer."+view.CardMenuKey).C
	right, _ := node(t, wireNodes(t, view.Render(s.Model, now)), rowOf(t, s.Model, view.BoardID, "a")).P["actions"].(map[string]any)
	if labels, _ := menuRows(t, right["menu"]); len(rows) != len(labels) {
		t.Errorf("the overlay has %d rows, the right-click menu %d", len(rows), len(labels))
	}
	if got := step(t, s, key("escape")); len(got.Ops) != 0 && got.Ops[0][0] == "set" {
		t.Errorf("closing the overlay sends %v", got.Ops)
	}
	drawsOnly("Issue detail", browsing(t, 160))
}

// Tern opens the menu before the Pane hears of it: an open the Pane cannot show still needs a new, closed node.
func TestARefusedOpenReplacesTheCardMenu(t *testing.T) {
	for _, c := range []struct {
		name string
		keys []string
	}{
		{name: "under a card the Pane opened", keys: []string{"x"}},
		{name: "after the selection left the card", keys: []string{"right"}},
	} {
		s := dragPane(t)
		id := rowOf(t, s.Model, view.BoardID, "a") + ".id.more"
		for _, chord := range c.keys {
			s = step(t, s, key(chord)).State
		}
		s = step(t, s, &tern.Toggle{ID: id, Open: true}).State
		if s.Model.SelectedUID != "a" {
			s = step(t, s, key("left")).State
		}
		nodes := wireNodes(t, view.Render(s.Model, now))
		if hasNode(nodes, id) {
			t.Errorf("%s: the menu Tern holds open keeps its node", c.name)
		}
		if _, open := node(t, nodes, id+"-1").P["open"]; open {
			t.Errorf("%s: the new node is open", c.name)
		}
	}
}
