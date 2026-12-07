package driver_test

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern-sdk/go/tern"
)

// laneHeader is what the Column view's header says of the column it shows: the shown column's chip and what follows the chips,
// "" when no header is drawn. The other columns' chips are left out, so a test reads which column shows.
func laneHeader(t *testing.T, s driver.State) string {
	t.Helper()
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		if n.ID != view.LaneHeaderID {
			continue
		}
		var parts []string
		for _, c := range n.C {
			if containsWord(roleWords(c), view.LaneShownRole) || !strings.HasPrefix(strings.TrimPrefix(c.ID, n.ID+"."), "lane") {
				parts = append(parts, wireText(c))
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}

// laneRows are the uids of the Issue rows the Column view draws, in drawn order.
func laneRows(t *testing.T, s driver.State) []string {
	t.Helper()
	byID := map[string]string{}
	for _, issue := range s.Model.Issues {
		if found := issueRows(t, s.Model, view.IssueListID, issue); len(found) == 1 {
			byID[found[0]] = issue.UID
		}
	}
	rows := []string{}
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		if uid, ok := byID[n.ID]; ok {
			rows = append(rows, uid)
		}
	}
	return rows
}

func drawsDetail(t *testing.T, s driver.State) bool {
	t.Helper()
	return drawnIDs(t, view.Render(s.Model, now))[view.DetailID]
}

// laneBoard has two cards in Open, one in In progress and one in Needs attention.
func laneBoard(t *testing.T, cols int) driver.State {
	t.Helper()
	s := projectPane(t, cols,
		updatedAt(boardCard("t1"), 9), updatedAt(boardCard("t2"), 8),
		ownedBy(boardCard("i1"), "dana"), stuck(boardCard("h1"), "CI is red"))
	if cols >= model.SideBySideCols {
		s = feed(t, s, key("b")).State
	}
	return s
}

func TestEnterOnACardOpensItsColumnViewBesideTheDetail(t *testing.T) {
	s := feed(t, laneBoard(t, 160), key("right")).State // i1, in In progress
	out := step(t, s, key("enter"))
	if !strings.Contains(laneHeader(t, out.State), "In progress") {
		t.Errorf("Lane header = %s", laneHeader(t, out.State))
	}
	if got := laneRows(t, out.State); !reflect.DeepEqual(got, []string{"i1"}) {
		t.Errorf("rows = %v, want just i1", got)
	}
	if heads, _ := lanes(t, out.State); len(heads) != 0 {
		t.Error("the Board is still drawn")
	}
	if !drawsDetail(t, out.State) || out.State.Model.SelectedUID != "i1" {
		t.Errorf("detail drawn %v, selected %q", drawsDetail(t, out.State), out.State.Model.SelectedUID)
	}
	if out.State.Model.Focus != model.ColumnList {
		t.Errorf("focus = %v, want the list", out.State.Model.Focus)
	}
	var loads []model.Cmd
	for _, c := range out.Cmds {
		if _, ok := c.(model.LoadDetail); ok {
			loads = append(loads, c)
		}
	}
	if !reflect.DeepEqual(loads, []model.Cmd{model.LoadDetail{Workspace: "/repo", UID: "i1"}}) {
		t.Errorf("commands = %#v, want the detail of i1 to load", out.Cmds)
	}
}

func TestDoubleClickingACardOpensItsColumnView(t *testing.T) {
	s := laneBoard(t, 160)
	out := step(t, s, click(rowOf(t, s.Model, view.BoardID, "h1"), view.OpenRowClick("h1")))
	if !strings.Contains(laneHeader(t, out.State), "Needs attention") || out.State.Model.SelectedUID != "h1" {
		t.Errorf("header %s, selected %q", laneHeader(t, out.State), out.State.Model.SelectedUID)
	}
}

func TestArrowsSwitchColumnsAndEscReturnsToTheBoardWithTheCardKept(t *testing.T) {
	s := feed(t, laneBoard(t, 160), key("enter")).State // t1 in Open
	for _, tc := range []struct{ key, header, selected string }{
		{"right", "In progress", "i1"},
		{"right", "Needs attention", "h1"},
		{"right", "Needs attention", "h1"}, // Done is empty
		{"left", "In progress", "i1"},
		{"left", "Open", "t1"},
		{"left", "Open", "t1"}, // nothing is left of Open
	} {
		s = step(t, s, key(tc.key)).State
		if !strings.Contains(laneHeader(t, s), tc.header) || s.Model.SelectedUID != tc.selected {
			t.Fatalf("%s: header %s, selected %q; want %s, %s", tc.key, laneHeader(t, s), s.Model.SelectedUID, tc.header, tc.selected)
		}
	}
	s = feed(t, s, key("j")).State
	out := step(t, s, key("escape"))
	if heads, _ := lanes(t, out.State); len(heads) != 4 || laneHeader(t, out.State) != "" {
		t.Fatalf("the Board did not come back: %d columns", len(heads))
	}
	if out.State.Model.SelectedUID != "t2" || drawsDetail(t, out.State) {
		t.Errorf("selected %q, detail drawn %v", out.State.Model.SelectedUID, drawsDetail(t, out.State))
	}
	if out.State.Model.TopCard() != model.NoCard {
		t.Error("Esc from the Column view of a wide Pane opened a card")
	}
}

func TestLaneViewWorksLikeTheList(t *testing.T) {
	s := feed(t, laneBoard(t, 160), key("enter")).State
	if got := step(t, s, key("j")).State.Model.SelectedUID; got != "t2" {
		t.Errorf("j selects %q", got)
	}
	out := step(t, s, key("j"))
	wantOps(t, out, tern.OpReveal(rowOf(t, out.State.Model, view.IssueListID, "t2"), "nearest"))
	tabbed := step(t, s, key("tab")).State
	if tabbed.Model.Focus != model.ColumnDetail {
		t.Fatalf("tab focus = %v", tabbed.Model.Focus)
	}
	back := step(t, tabbed, key("escape")).State
	if back.Model.Focus != model.ColumnList || laneHeader(t, back) == "" {
		t.Errorf("Esc from the detail: focus %v, header %q; want the Lane view's list", back.Model.Focus, laneHeader(t, back))
	}
	if got := step(t, s, key("x")).State.Model.TopCard(); got != model.CardClose {
		t.Errorf("x opens %v", got)
	}
	if got := step(t, s, key("b")).State; laneHeader(t, got) != "" || !drawnIDs(t, view.Render(got.Model, now))[view.IssueListID] {
		t.Error("b did not bring the list back")
	}
	if got := step(t, s, key("shift+l")).State; drawsDetail(t, got) {
		t.Error("L left the detail drawn")
	}
}

func TestAMoveInTheColumnViewSelectsTheNextCardOnceTheCardHasLeft(t *testing.T) {
	s := feed(t, laneBoard(t, 160), key("enter")).State // t1, t2 in Open
	out := step(t, s, key(">"))
	wantMove(t, out, "t1", model.BoardMovePlan{Claim: true})
	moved := ownedBy(updatedAt(boardCard("t1"), 9), "dana")
	rest := []model.Issue{moved, updatedAt(boardCard("t2"), 8), ownedBy(boardCard("i1"), "dana"), stuck(boardCard("h1"), "CI is red")}
	done := answered(t, out.State, model.BoardCardMoved{UID: "t1"}, rest...)
	if got := laneRows(t, done.State); !reflect.DeepEqual(got, []string{"t2"}) || done.State.Model.SelectedUID != "t2" {
		t.Errorf("rows %v, selected %q; want t2 only, selected", got, done.State.Model.SelectedUID)
	}
	// The last card of a column hands the selection to the card before it.
	last := step(t, step(t, s, key("j")).State, key(">"))
	moved = ownedBy(updatedAt(boardCard("t2"), 8), "dana")
	rest = []model.Issue{updatedAt(boardCard("t1"), 9), moved, ownedBy(boardCard("i1"), "dana"), stuck(boardCard("h1"), "CI is red")}
	done = answered(t, last.State, model.BoardCardMoved{UID: "t2"}, rest...)
	if done.State.Model.SelectedUID != "t1" {
		t.Errorf("selected %q after moving the last card, want t1", done.State.Model.SelectedUID)
	}
}

func TestMovingTheOnlyCardOfAColumnLeavesItEmpty(t *testing.T) {
	s := projectPane(t, 160, boardCard("solo"))
	s = feed(t, s, key("b"), key("enter")).State
	out := step(t, s, key(">"))
	wantMove(t, out, "solo", model.BoardMovePlan{Claim: true})
	done := answered(t, out.State, model.BoardCardMoved{UID: "solo"}, ownedBy(boardCard("solo"), "dana"))
	if len(laneRows(t, done.State)) != 0 || done.State.Model.SelectedUID != "" || !strings.Contains(laneHeader(t, done.State), "Open") {
		t.Errorf("rows %v, selected %q, header %s", laneRows(t, done.State), done.State.Model.SelectedUID, laneHeader(t, done.State))
	}
}

func TestMovingADoneCardInTheColumnViewPointsPastTheEnd(t *testing.T) {
	s := feed(t, boardPane(t, closedAt("d", 10, 5)), key("enter")).State
	out := step(t, s, key(">"))
	if len(withoutToastWait(out.Cmds)) != 0 || !containsAll(toastText(t, out), "can't move further that way.") {
		t.Errorf("cmds %#v, toast %q", out.Cmds, toastText(t, out))
	}
}

func TestNarrowPaneOpensBoardModeInTheSelectedIssuesColumn(t *testing.T) {
	s := laneBoard(t, 120)
	s = feed(t, s, key("j"), key("j"), key("j")).State // i1 by list order: t1, t2, h1, i1
	if s.Model.SelectedUID != "i1" {
		t.Fatalf("fixture: selected %q", s.Model.SelectedUID)
	}
	out := step(t, s, key("b"))
	if out.State.Model.Notice != "" {
		t.Errorf("Notice = %q, want none", out.State.Model.Notice)
	}
	if !strings.Contains(laneHeader(t, out.State), "In progress") || !reflect.DeepEqual(laneRows(t, out.State), []string{"i1"}) {
		t.Errorf("header %s, rows %v", laneHeader(t, out.State), laneRows(t, out.State))
	}
	if drawsDetail(t, out.State) {
		t.Error("the detail is drawn beside the Lane in a narrow Pane")
	}
}

func TestNarrowColumnViewOpensOnTheFirstShownColumnWhenTheSelectionIsOnNoColumn(t *testing.T) {
	s := projectPane(t, 120, closedAt("old", 8, 1), stuck(boardCard("h1"), "CI is red"))
	s.Model.SelectedUID = "ghost" // an Issue the Board draws on no column
	out := step(t, s, key("b"))
	if !strings.Contains(laneHeader(t, out.State), "Needs attention") || out.State.Model.SelectedUID != "h1" {
		t.Errorf("header %s, selected %q", laneHeader(t, out.State), out.State.Model.SelectedUID)
	}
}

func TestNarrowColumnViewEnterShowsTheDetailEscComesBackAndEscAgainOpensTheMenu(t *testing.T) {
	s := feed(t, laneBoard(t, 120), key("b")).State
	shown := step(t, s, key("enter")).State
	if !drawsDetail(t, shown) || laneHeader(t, shown) != "" {
		t.Fatalf("Enter did not show the detail alone: detail %v, header %q", drawsDetail(t, shown), laneHeader(t, shown))
	}
	if !shown.Model.OnBoard() {
		t.Fatal("focusing the detail ended the Board Page")
	}
	back := step(t, shown, key("escape")).State
	if laneHeader(t, back) == "" || drawsDetail(t, back) {
		t.Fatalf("Esc did not return to the Column view: header %q, detail %v", laneHeader(t, back), drawsDetail(t, back))
	}
	menu := step(t, back, key("escape")).State
	if menu.Model.TopCard() != model.CardPicker {
		t.Errorf("Esc from the Column view opened %v, want the Menu", menu.Model.TopCard())
	}
}

func TestResizingBelowSideBySideWidthSwitchesTheBoardToTheColumnView(t *testing.T) {
	s := feed(t, laneBoard(t, 160), key("right")).State // i1
	out := step(t, s, resize(120))
	if !out.State.Model.OnBoard() || !strings.Contains(laneHeader(t, out.State), "In progress") || out.State.Model.SelectedUID != "i1" {
		t.Errorf("header %s, selected %q", laneHeader(t, out.State), out.State.Model.SelectedUID)
	}
	wide := step(t, out.State, resize(160))
	if !strings.Contains(laneHeader(t, wide.State), "In progress") || !drawsDetail(t, wide.State) {
		t.Error("widening the Pane lost the Column view or its detail")
	}
}

func TestBoardReadsNoDetailButTheColumnViewDoes(t *testing.T) {
	selectedOf := func(s driver.State) *string {
		event := model.StreamEvent{Generation: s.Model.StreamGeneration, ID: 1, Type: "issue.updated"}
		read, ok := snapshotFor(step(t, s, event).Cmds)
		if !ok {
			t.Fatal("a stream event asked for no snapshot")
		}
		return read.Query.SelectedIssueUID
	}
	board := laneBoard(t, 160)
	if got := selectedOf(board); got != nil {
		t.Errorf("the Board's snapshot read selects %q", *got)
	}
	if got := selectedOf(feed(t, board, key("enter")).State); got == nil || *got != "t1" {
		t.Errorf("the Column view's snapshot read selects %v, want t1", got)
	}
}

func TestLeavingTheColumnViewForTheBoardHidesTheDetailAgain(t *testing.T) {
	s := feed(t, laneBoard(t, 160), key("enter")).State
	out := step(t, s, key("escape"))
	for _, cmd := range out.Cmds {
		if _, ok := cmd.(model.LoadDetail); ok {
			t.Errorf("commands = %#v", out.Cmds)
		}
	}
	if !slices.Contains(out.State.Model.VisibleColumns(), model.ColumnList) || slices.Contains(out.State.Model.VisibleColumns(), model.ColumnDetail) {
		t.Errorf("columns = %v", out.State.Model.VisibleColumns())
	}
}

func emptiedColumnView(t *testing.T) driver.State {
	t.Helper()
	s := projectPane(t, 160, boardCard("solo"))
	s = feed(t, s, key("b"), key("enter")).State
	out := step(t, s, key(">"))
	return answered(t, out.State, model.BoardCardMoved{UID: "solo"}, ownedBy(boardCard("solo"), "dana")).State
}

func TestEmptyColumnViewSaysTheColumnIsEmptyNotTheCollection(t *testing.T) {
	wantEmpty(t, "empty column", emptiedColumnView(t), view.IssueListID+"-empty", "", "No cards", "This column is empty.")
}

func TestEmptyColumnViewIgnoresTheStatusFilterWhenJudgingFilters(t *testing.T) {
	s := emptiedColumnView(t)
	s.Model.Filters = model.Filters{Status: "open"}
	wantEmpty(t, "empty column under status", s, view.IssueListID+"-empty", "", "No cards", "This column is empty.")
	s.Model.Filters = model.Filters{Status: "open", Label: "x"}
	wantEmpty(t, "empty column under label", s, view.IssueListID+"-empty", "", "No Issues match")
}

func TestBoardVisitKeepsTheIssuesPageSelection(t *testing.T) {
	issues := []model.Issue{boardCard("t1")}
	for i := range 31 {
		issues = append(issues, closedAt(fmt.Sprintf("c%02d", i), time.September, i+1))
	}
	s := projectPane(t, 160, issues...)
	s.Model.SelectedUID = "c00" // the oldest closed Issue: past Done's first thirty
	s = feed(t, s, key("b")).State
	if got := s.Model.SelectedUID; got != "t1" {
		t.Fatalf("on the Board selected %q, want its first card t1", got)
	}
	s = feed(t, s, key("b")).State
	if got := s.Model.SelectedUID; got != "c00" {
		t.Errorf("back on the Issues Page selected %q, want c00", got)
	}
}

// laneChips are the Lane view header's chips: each chip's text and the message its tap sends (nil for no tap).
func laneChips(t *testing.T, s driver.State) (texts []string, taps []model.Msg) {
	t.Helper()
	nodes := wireNodes(t, view.Render(s.Model, now))
	for _, c := range node(t, nodes, view.LaneHeaderID).C {
		if !strings.HasPrefix(strings.TrimPrefix(c.ID, view.LaneHeaderID+"."), "lane") {
			continue
		}
		texts = append(texts, wireText(c))
		var tap model.Msg
		if actions, _ := c.P["actions"].(map[string]any); actions["click"] != nil {
			act, value, _ := strings.Cut(actions["click"].(string), "=")
			tap = view.DecodeAction(c.ID, act, value)
		}
		taps = append(taps, tap)
	}
	return texts, taps
}

// On a phone (a Pane too narrow for the Board) the Lane view is the Board: its header lists every Lane, and a tap on another
// Lane's chip shows that Lane with its first card selected, as the keys do. A Lane with no card has no tap, as the keys skip it.
func TestTheColumnViewHeaderHasAChipPerColumnAndATapShowsThatColumn(t *testing.T) {
	s := feed(t, laneBoard(t, 100), key("b")).State
	if !s.Model.LaneViewShown() {
		t.Fatal("a narrow Pane's Board is not the Column view")
	}
	texts, taps := laneChips(t, s)
	columns := s.Model.BoardColumns()
	if len(texts) != len(columns) {
		t.Fatalf("chips %q, want one per column of %d", texts, len(columns))
	}
	var progress model.Msg
	for i, column := range columns {
		if want := column.Title + " " + strconv.Itoa(len(column.Cards)); !strings.Contains(texts[i], want) {
			t.Errorf("chip %d = %q, want %q", i, texts[i], want)
		}
		switch {
		case column.ID == s.Model.Board.Column || len(column.Cards) == 0:
			if taps[i] != nil {
				t.Errorf("chip %q taps %#v, want no tap (shown or empty column)", texts[i], taps[i])
			}
		case taps[i] != (model.ShowLaneMsg{Lane: column.ID}):
			t.Errorf("chip %q taps %#v, want ShowLaneMsg{%s}", texts[i], taps[i], column.ID)
		}
		if column.ID == model.ColumnInProgress {
			progress = taps[i]
		}
	}
	out := step(t, s, progress).State
	if out.Model.Board.Column != model.ColumnInProgress || out.Model.SelectedUID != "i1" || !strings.Contains(laneHeader(t, out), "In progress") {
		t.Errorf("after the In progress tap: column %q, selected %q, header %q; want in-progress, i1", out.Model.Board.Column, out.Model.SelectedUID, laneHeader(t, out))
	}
	for _, id := range model.BoardColumnOrder {
		act, value, _ := strings.Cut(view.ShowLaneClick(id), "=")
		if got := view.DecodeAction("", act, strings.TrimSpace(value)); got != (model.ShowLaneMsg{Lane: id}) {
			t.Errorf("chip click of %q decodes to %#v", id, got)
		}
	}
}
