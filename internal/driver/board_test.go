package driver_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern/sdk/go/tern"
)

// The Pane calendar of these tests is 2026-10-08.
const boardToday = "2026-10-08"

func boardCard(uid string, labels ...string) model.Issue {
	return model.Issue{UID: uid, ShortID: uid, Title: "Title of " + uid, Status: "open", ProjectName: "work", Labels: labels,
		UpdatedAt: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)}
}

// updatedAt is the card last updated at the given hour of 2026-10-01: a later hour lists first.
func updatedAt(issue model.Issue, hour int) model.Issue {
	issue.UpdatedAt = time.Date(2026, 10, 1, hour, 0, 0, 0, time.UTC)
	return issue
}

// closedAt is the card closed at noon of the given day.
func closedAt(uid string, month time.Month, day int, labels ...string) model.Issue {
	issue := boardCard(uid, labels...)
	at := time.Date(2026, month, day, 12, 0, 0, 0, time.UTC)
	issue.Status, issue.ClosedAt = "closed", &at
	return issue
}

func ownedBy(issue model.Issue, owner string) model.Issue {
	issue.Owner = &owner
	return issue
}

// projectPane is a Pane of the given width on a Project with the Issues loaded.
func projectPane(t *testing.T, cols int, issues ...model.Issue) driver.State {
	t.Helper()
	s := feed(t, driver.State{}, model.Start{Workspace: "/repo"}, resize(cols)).State
	s.Model = loadFirst(s.Model, model.ProjectLoaded{Project: model.Project{ID: 7, UID: "p", Name: "work"}},
		model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: issues, Catalog: []model.CatalogProject{{Project: model.Project{ID: 7, UID: "p", Name: "work"}}}}, LocalDate: boardToday, TimeZone: "UTC"})
	return feed(t, s).State
}

// boardPane is projectPane at 160 columns with the Board on.
func boardPane(t *testing.T, issues ...model.Issue) driver.State {
	t.Helper()
	return enterBoard(t, projectPane(t, 160, issues...))
}

// enterBoard presses B and answers the Board's read with the snapshot the Pane already holds.
func enterBoard(t *testing.T, s driver.State) driver.State {
	t.Helper()
	out := step(t, s, key("b"))
	read, ok := snapshotFor(out.Cmds)
	if !ok {
		t.Fatalf("entering the Board asked for no snapshot: %#v", out.Cmds)
	}
	read.Snapshot = s.Model.Snapshot
	return step(t, out.State, read).State
}

// snapshotFor is the daemon answering the read cmds hold with issues.
func snapshotFor(cmds []model.Cmd, issues ...model.Issue) (model.SnapshotLoaded, bool) {
	for _, cmd := range cmds {
		if read, ok := cmd.(model.ReadSnapshot); ok {
			return model.SnapshotLoaded{Request: read.Request, Query: read.Query, Snapshot: model.Snapshot{Issues: issues}, LocalDate: boardToday, TimeZone: "UTC"}, true
		}
	}
	return model.SnapshotLoaded{}, false
}

// answered runs in, then answers the snapshot read it asks for with issues.
func answered(t *testing.T, s driver.State, in any, issues ...model.Issue) driver.Output {
	t.Helper()
	out := step(t, s, in)
	snapshot, ok := snapshotFor(out.Cmds, issues...)
	if !ok {
		t.Fatalf("%T asked for no snapshot: %#v", in, out.Cmds)
	}
	return step(t, out.State, snapshot)
}

func wireText(node tern.WireNode) string {
	raw, _ := json.Marshal(node)
	return string(raw)
}

// spansJoined is a node as JSON with each text's spans run together, so a phrase split across spans (a mono span in the
// middle) still reads whole.
func spansJoined(node tern.WireNode) string {
	return adjacentSpans.ReplaceAllString(wireText(node), "")
}

// adjacentSpans is the seam between two spans of one text in a node's JSON.
var adjacentSpans = regexp.MustCompile(`"\},\{(?:"s":"[^"]*",)?"t":"`)

// lanes reads the Board as drawn: each column's head text and the uids of its cards, in drawn order.
func lanes(t *testing.T, s driver.State) (heads []string, cards [][]string) {
	t.Helper()
	nodes := wireNodes(t, view.Render(s.Model, now))
	for i := 0; ; i++ {
		id := fmt.Sprintf("%s.lane%d", view.BoardID, i)
		at := slices.IndexFunc(nodes, func(n tern.WireNode) bool { return n.ID == id })
		if at < 0 {
			return heads, cards
		}
		head := slices.IndexFunc(nodes, func(n tern.WireNode) bool { return n.ID == id+".head" })
		if head < 0 {
			t.Fatalf("Lane %d draws no head", i)
		}
		heads = append(heads, wireText(nodes[head]))
		uids := []string{}
		for _, n := range nodes {
			if rest, ok := strings.CutPrefix(n.ID, id+".cards."); ok && !strings.Contains(rest, ".") && rest != "done-more" {
				uids = append(uids, rest)
			}
		}
		cards = append(cards, uids)
	}
}

func cardNode(t *testing.T, s driver.State, uid string) tern.WireNode {
	t.Helper()
	id := rowOf(t, s.Model, view.BoardID, uid)
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("the Board draws no card for %s", uid)
	return tern.WireNode{}
}

// wantLane checks column i is titled title and holds exactly want, in order.
func wantLane(t *testing.T, s driver.State, i int, title string, want ...string) {
	t.Helper()
	heads, cards := lanes(t, s)
	if i >= len(heads) {
		t.Fatalf("the Board draws %d columns, want a column %d", len(heads), i)
	}
	if !strings.Contains(heads[i], title) {
		t.Errorf("column %d head = %s, want %q", i, heads[i], title)
	}
	if want == nil {
		want = []string{}
	}
	if !reflect.DeepEqual(cards[i], want) {
		t.Errorf("%s holds %v, want %v", title, cards[i], want)
	}
}

// stuck is the card an agent stopped on: it needs attention.
func stuck(issue model.Issue, message string) model.Issue {
	issue.Metadata = map[string]any{"work.attention": "stuck", "work.attention_msg": message}
	return issue
}

func TestBoardShowsKatasFourColumns(t *testing.T) {
	s := boardPane(t,
		boardCard("plain"), boardCard("bugonly", "bug"),
		ownedBy(boardCard("doing"), "dana"), stuck(boardCard("blocked"), "CI is red"), boardCard("review", "needs-review"),
		closedAt("fresh", time.October, 7), closedAt("older", time.September, 20))
	heads, _ := lanes(t, s)
	if len(heads) != 4 {
		t.Fatalf("the Board draws %d columns, want 4", len(heads))
	}
	wantLane(t, s, 0, "Open", "bugonly", "plain") // equal update times keep the list's order
	wantLane(t, s, 1, "In progress", "doing")
	wantLane(t, s, 2, "Needs attention", "blocked", "review")
	wantLane(t, s, 3, "Closed", "fresh", "older")
}

func TestAClaimThatHasRunOutLeavesInProgress(t *testing.T) {
	expired := ownedBy(boardCard("lapsed"), "dana")
	past := now.Add(-time.Hour)
	expired.AssignmentExpiresOn = &past
	live := ownedBy(boardCard("held"), "dana")
	future := now.Add(time.Hour)
	live.AssignmentExpiresOn = &future
	s := boardPane(t, expired, live)
	wantLane(t, s, 0, "Open", "lapsed")
	wantLane(t, s, 1, "In progress", "held")
}

func TestColumnHeadersShowTheirCardCount(t *testing.T) {
	s := boardPane(t, boardCard("a"), boardCard("b"), ownedBy(boardCard("c"), "dana"))
	heads, _ := lanes(t, s)
	if !strings.Contains(heads[0], `"t":"2"`) || !strings.Contains(heads[1], `"t":"1"`) || !strings.Contains(heads[2], `"t":"0"`) {
		t.Errorf("heads = %v, want counts 2, 1 and 0", heads)
	}
}

func TestCardsSortByPriorityThenCommentsThenRecency(t *testing.T) {
	p0, p1 := int64(0), int64(1)
	prio := func(i model.Issue, p *int64) model.Issue { i.Priority = p; return i }
	busy := prio(updatedAt(boardCard("busy"), 1), &p1)
	busy.CommentCount = 7
	s := boardPane(t,
		updatedAt(boardCard("none"), 9),
		prio(updatedAt(boardCard("quiet"), 9), &p1),
		busy,
		prio(updatedAt(boardCard("urgent"), 0), &p0))
	wantLane(t, s, 0, "Open", "urgent", "busy", "quiet", "none")
}

func TestDoneHoldsTheNewestClosedFirstAndPagesLocallyWithoutAClosedTotal(t *testing.T) {
	var issues []model.Issue
	for i := range 35 {
		at := time.Date(2026, 9, 1, 0, i, 0, 0, time.UTC)
		issue := boardCard(fmt.Sprintf("c%02d", i))
		issue.Status, issue.ClosedAt = "closed", &at
		issues = append(issues, issue)
	}
	s := boardPane(t, issues...)
	_, cards := lanes(t, s)
	done := cards[3]
	if len(done) != 30 || done[0] != "c34" || done[29] != "c05" {
		t.Fatalf("Done shows %d cards, %v...%v; want the newest 30", len(done), done[0], done[len(done)-1])
	}
	if head := doneHead(t, s); !strings.Contains(head, "30 of 35") {
		t.Errorf("Done head %s, want 30 of 35", head)
	}
	out := step(t, s, click(doneMoreID(t, s), view.DoneMoreClick))
	if len(out.Cmds) != 0 {
		t.Errorf("showing more of a local Done sent %#v, want nothing", out.Cmds)
	}
	if _, cards := lanes(t, out.State); len(cards[3]) != 35 {
		t.Errorf("Done shows %d cards after Show more, want 35", len(cards[3]))
	}
}

// serverPagedBoard is the Board of a kata v0.25 daemon: the read on entry asks for the newest 30 closed Issues and the daemon
// answers with that many and the total of the closed ones.
func serverPagedBoard(t *testing.T, closed, total int) driver.State {
	t.Helper()
	s := projectPane(t, 160, boardCard("open"))
	out := step(t, s, key("b"))
	read, ok := snapshotFor(out.Cmds)
	if !ok || read.Query.ClosedLimit != 30 {
		t.Fatalf("entering the Board read %+v (asked %v), want closed_limit 30", read.Query, ok)
	}
	return answerClosed(t, out.State, read, closed, total)
}

// answerClosed answers read with the open card and the newest closed cards of the daemon's total.
func answerClosed(t *testing.T, s driver.State, read model.SnapshotLoaded, closed, total int) driver.State {
	t.Helper()
	issues := []model.Issue{boardCard("open")}
	for i := range closed {
		at := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(closed-i) * time.Minute)
		issue := boardCard(fmt.Sprintf("c%04d", i))
		issue.Status, issue.ClosedAt = "closed", &at
		issues = append(issues, issue)
	}
	read.Snapshot = model.Snapshot{Issues: issues, ClosedTotal: new(int64(total))}
	return step(t, s, read).State
}

func TestDoneIsPagedByAV025DaemonAndShowMoreRaisesTheClosedLimit(t *testing.T) {
	s := serverPagedBoard(t, 30, 90)
	if head := doneHead(t, s); !strings.Contains(head, "30 of 90") {
		t.Fatalf("Done head %s, want 30 of 90", head)
	}
	more := step(t, s, click(doneMoreID(t, s), view.DoneMoreClick))
	read, ok := snapshotFor(more.Cmds)
	if !ok || read.Query.ClosedLimit != 60 {
		t.Fatalf("Show more read %+v (asked %v), want closed_limit 60", read.Query, ok)
	}
	if text := wireText(node(t, wireNodes(t, view.Render(s.Model, now)), doneMoreID(t, s))); !strings.Contains(text, "Show 30 more") {
		t.Errorf("the button reads %s, want Show 30 more", text)
	}
	grown := answerClosed(t, more.State, read, 60, 90)
	if _, cards := lanes(t, grown); len(cards[3]) != 60 {
		t.Errorf("Done shows %d cards after the second page, want 60", len(cards[3]))
	}
	if text := wireText(node(t, wireNodes(t, view.Render(grown.Model, now)), doneMoreID(t, grown))); !strings.Contains(text, "Show 30 more") {
		t.Errorf("the button reads %s, want Show 30 more for the last 30", text)
	}
}

func TestDoneStopsAtTheNewestThousandWithANote(t *testing.T) {
	s := serverPagedBoard(t, 30, 1500)
	s.Model.Board.DoneLimit = 1000
	full := answerClosed(t, s, model.SnapshotLoaded{Request: s.Model.RefreshRequest(), Query: s.Model.SnapshotQuery()}, 1000, 1500)
	ids := drawnIDs(t, view.Render(full.Model, now))
	if ids[view.BoardID+".lane3.cards.done-more"] || !ids[view.BoardID+".lane3.cards.done-limit"] {
		t.Errorf("at 1000 of 1500 Done draws the button %v and the note %v, want only the note", ids[view.BoardID+".lane3.cards.done-more"], ids[view.BoardID+".lane3.cards.done-limit"])
	}
	if out := step(t, full, model.ShowMoreDoneMsg{}); len(out.Cmds) != 0 {
		t.Errorf("Show more at the limit sent %#v", out.Cmds)
	}
}

func doneHead(t *testing.T, s driver.State) string {
	t.Helper()
	heads, _ := lanes(t, s)
	return heads[len(heads)-1]
}

// doneMoreID is the Show more button under Done's cards.
func doneMoreID(t *testing.T, s driver.State) string {
	t.Helper()
	id := view.BoardID + ".lane3.cards.done-more"
	if !drawnIDs(t, view.Render(s.Model, now))[id] {
		t.Fatalf("Done draws no Show more button")
	}
	return id
}

func TestOnlyTheSelectedCardShowsItsFullTitleOwnerAndLabels(t *testing.T) {
	selected := ownedBy(boardCard("sel", "ready-for-agent", "bug"), "dana")
	other := ownedBy(boardCard("oth", "ready-for-agent", "bug"), "erin")
	s := boardPane(t, updatedAt(selected, 9), updatedAt(other, 1))
	if s.Model.SelectedUID != "sel" {
		t.Fatalf("fixture: selected %q", s.Model.SelectedUID)
	}
	sel, oth := wireText(cardNode(t, s, "sel")), wireText(cardNode(t, s, "oth"))
	for _, want := range []string{"Title of sel", "dana", "bug", "ready-for-agent"} {
		if !strings.Contains(sel, want) {
			t.Errorf("selected card lacks %q: %s", want, sel)
		}
	}
	if strings.Contains(sel, `"lines":2`) {
		t.Errorf("selected card clamps its title: %s", sel)
	}
	if !strings.Contains(oth, `"lines":2`) || !strings.Contains(oth, "bug") || !strings.Contains(oth, "ready-for-agent") {
		t.Errorf("other card = %s, want a two line title and every label", oth)
	}
	if strings.Contains(oth, "erin") {
		t.Errorf("other card shows its owner: %s", oth)
	}
}

func TestArrowsAndJKMoveTheSelectionSkippingEmptyColumns(t *testing.T) {
	s := boardPane(t,
		updatedAt(boardCard("a1"), 9), updatedAt(boardCard("a2"), 8),
		updatedAt(ownedBy(boardCard("b1"), "dana"), 9), updatedAt(ownedBy(boardCard("b2"), "dana"), 0),
		closedAt("d1", time.October, 7))
	selected := func(s driver.State) string { return s.Model.SelectedUID }
	for _, tc := range []struct {
		keys []string
		want string
	}{
		{[]string{"j"}, "a2"},
		{[]string{"down", "down"}, "a2"},
		{[]string{"j", "k"}, "a1"},
		{[]string{"right"}, "b1"},
		{[]string{"right", "right"}, "d1"},
		{[]string{"right", "right", "right"}, "d1"},
		{[]string{"right", "left"}, "a1"},
		{[]string{"left"}, "a1"},
	} {
		got := selected(feed(t, s, keyList(tc.keys)...).State)
		if got != tc.want {
			t.Errorf("%v selects %s, want %s", tc.keys, got, tc.want)
		}
	}
	// Row 1 of the first column crosses to the last row of a shorter one.
	if got := selected(feed(t, s, key("j"), key("right")).State); got != "b2" {
		t.Errorf("j, right selects %s, want b2", got)
	}
}

func keyList(chords []string) []any {
	list := make([]any, len(chords))
	for i, c := range chords {
		list[i] = key(c)
	}
	return list
}

func TestClickingACardSelectsIt(t *testing.T) {
	s := boardPane(t, updatedAt(boardCard("a"), 9), ownedBy(boardCard("b"), "dana"))
	out := step(t, s, click(rowOf(t, s.Model, view.BoardID, "b"), view.CardClick("b")))
	if out.State.Model.SelectedUID != "b" {
		t.Fatalf("selected %q", out.State.Model.SelectedUID)
	}
	wantOps(t, out)
}

func TestKeyMovesRevealTheSelectedCard(t *testing.T) {
	s := boardPane(t, updatedAt(boardCard("a"), 9), boardCard("b"))
	out := step(t, s, key("j"))
	wantOps(t, out, tern.OpReveal(rowOf(t, out.State.Model, view.BoardID, "b"), "nearest"))
}

func TestBoardSwitchesOnAndBackKeepingTheSelection(t *testing.T) {
	s := projectPane(t, 160, updatedAt(boardCard("a"), 9), boardCard("b"))
	s = feed(t, s, key("j")).State
	if s.Model.SelectedUID != "b" {
		t.Fatalf("fixture: selected %q", s.Model.SelectedUID)
	}
	on := step(t, s, key("b"))
	if heads, _ := lanes(t, on.State); len(heads) == 0 || on.State.Model.SelectedUID != "b" {
		t.Fatalf("the Board is not shown with b selected: %d columns, selected %q", len(heads), on.State.Model.SelectedUID)
	}
	off := step(t, on.State, key("b"))
	if heads, _ := lanes(t, off.State); len(heads) != 0 || off.State.Model.SelectedUID != "b" {
		t.Fatalf("the list did not come back with b selected: %d columns, selected %q", len(heads), off.State.Model.SelectedUID)
	}
	if !rowOfDrawn(t, off.State.Model, view.IssueListID, "b") {
		t.Error("the list does not draw the selected Issue")
	}
}

func TestBoardSelectionOnAnIssueFoldedInTheListSurvivesTheRoundTrip(t *testing.T) {
	kid := boardCard("kid")
	s := loadedWith(t, 160, model.Project{ID: 7, UID: "p", Name: "work"}, model.Snapshot{
		Issues: []model.Issue{boardCard("dad"), kid}, Links: []model.Link{{Type: "parent", FromIssueUID: "kid", ToIssueUID: "dad"}}})
	s = feed(t, s, key("b"), key("j")).State
	if s.Model.SelectedUID != "kid" {
		t.Fatalf("fixture: selected %q", s.Model.SelectedUID)
	}
	if got := feed(t, s, key("b")).State.Model.SelectedUID; got != "kid" {
		t.Errorf("selected %q after leaving the Board, want kid", got)
	}
}

func TestBoardModeNeedsAProject(t *testing.T) {
	inbox := loadedWith(t, 160, model.Project{}, model.Snapshot{Issues: []model.Issue{alpha}})
	out := step(t, inbox, key("b"))
	if !strings.Contains(out.State.Model.Notice, "Project") {
		t.Errorf("notice outside a Project = %q", out.State.Model.Notice)
	}
	if heads, _ := lanes(t, out.State); len(heads) != 0 {
		t.Error("the Board opened outside a Project")
	}
}

func TestSwitchingToAnotherCollectionEndsBoardMode(t *testing.T) {
	s := boardPane(t, boardCard("a"))
	out := step(t, s, model.CollectionSelected{Collection: model.FixedCollections()[0]})
	if heads, _ := lanes(t, out.State); len(heads) != 0 {
		t.Error("the Board stays on in a Collection that is not a Project")
	}
	if out.View == nil || !drawnIDs(t, *out.View)["main.columns.list.issues"] {
		t.Error("the list is not drawn")
	}
}

func TestBoardReadsNoDetailAndSelectionLoadsNone(t *testing.T) {
	s := boardPane(t, updatedAt(boardCard("a"), 9), boardCard("b"))
	out := step(t, s, key("j"))
	for _, cmd := range out.Cmds {
		if _, ok := cmd.(model.LoadDetail); ok {
			t.Errorf("moving a card loaded a detail: %#v", out.Cmds)
		}
	}
	read, ok := snapshotFor(step(t, s, model.StreamEvent{Generation: s.Model.StreamGeneration, ID: 1, Type: "issue.updated"}).Cmds)
	if !ok || read.Query.SelectedIssueUID != nil {
		t.Errorf("the Board's snapshot read asks for a detail: %+v", read.Query)
	}
}

func TestLeavingTheBoardLoadsTheSelectedDetailAgain(t *testing.T) {
	s := boardPane(t, updatedAt(boardCard("a"), 9), boardCard("b"))
	s = feed(t, s, key("j")).State
	out := step(t, s, key("b"))
	// The list reads again too: the Board's read paged the closed Issues.
	want := model.LoadDetail{Workspace: "/repo", UID: "b"}
	if read, ok := snapshotFor(out.Cmds); !ok || read.Query.ClosedLimit != 0 || len(out.Cmds) != 2 || out.Cmds[1] != model.Cmd(want) {
		t.Errorf("commands = %#v", out.Cmds)
	}
}

func TestXOpensTheCloseCardForTheSelectedCard(t *testing.T) {
	s := boardPane(t, updatedAt(boardCard("a"), 9), boardCard("b"))
	out := feed(t, s, key("j"), key("x"))
	if out.State.Model.TopCard() != model.CardClose || out.State.Model.CloseForm.UID != "b" {
		t.Errorf("card %v for %q", out.State.Model.TopCard(), out.State.Model.CloseForm.UID)
	}
}

func TestRReopensADoneCardAndItsColumnShowsItNext(t *testing.T) {
	closed := ownedBy(closedAt("done1", time.October, 7), "dana")
	s := boardPane(t, closed)
	wantLane(t, s, 3, "Closed", "done1")
	out := step(t, s, key("r"))
	want := []model.Cmd{model.ReopenIssueCmd{Workspace: "/repo", UID: "done1", ProjectID: 0, Actor: ""}}
	if !reflect.DeepEqual(out.Cmds, want) {
		t.Fatalf("commands = %#v, want %#v", out.Cmds, want)
	}
	reopened := closed
	reopened.Status, reopened.ClosedAt = "open", nil
	after := answered(t, out.State, model.CloseResultMsg{UID: "done1"}, reopened)
	wantLane(t, after.State, 1, "In progress", "done1")
	wantLane(t, after.State, 3, "Closed")
	if after.State.Model.SelectedUID != "done1" {
		t.Errorf("selected %q", after.State.Model.SelectedUID)
	}
}

func TestIssueKeysActOnTheSelectedCardAndEscOpensTheMenu(t *testing.T) {
	s := boardPane(t, updatedAt(boardCard("a"), 9), boardCard("b"))
	s = feed(t, s, key("j")).State
	for chord, want := range map[string]model.Card{"+": model.CardField, "a": model.CardField, "!": model.CardField, "n": model.CardCreate, "x": model.CardClose, "escape": model.CardPicker} {
		got := step(t, s, key(chord)).State.Model.TopCard()
		if got != want {
			t.Errorf("%s opens card %v, want %v", chord, got, want)
		}
	}
	if got := step(t, s, key("+")).State.Model.FieldForm.UID; got != "b" {
		t.Errorf("+ acts on %q, want b", got)
	}
}

func TestFiltersNarrowTheBoard(t *testing.T) {
	mine, other := ownedBy(boardCard("mine"), "me"), closedAt("shut", time.October, 7)
	s := boardPane(t, mine, boardCard("theirs"), other)
	wantLane(t, s, 3, "Closed", "shut")
	out := answered(t, feed(t, s, key("f"), key("tab"), key("m"), key("e")).State, key("ctrl+o"), mine)
	wantLane(t, out.State, 1, "In progress", "mine")
	wantLane(t, out.State, 3, "Closed")
}

func TestALiveRefreshMovesCards(t *testing.T) {
	s := boardPane(t, boardCard("a"), ownedBy(boardCard("b"), "dana"))
	moved := stuck(boardCard("a"), "blocked")
	out := answered(t, s, model.StreamEvent{Generation: s.Model.StreamGeneration, ID: 1, Type: "issue.updated"}, moved, ownedBy(boardCard("b"), "dana"), boardCard("c"))
	wantLane(t, out.State, 0, "Open", "c")
	wantLane(t, out.State, 1, "In progress", "b")
	wantLane(t, out.State, 2, "Needs attention", "a")
}

func TestFooterAndHelpSheetListTheBoardKeys(t *testing.T) {
	s := boardPane(t, boardCard("a"))
	footer := ""
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		if n.ID == "dock.hints" || strings.HasPrefix(n.ID, "dock.hints.") {
			footer += wireText(n)
		}
	}
	for _, want := range []string{"←→", "column", "list"} {
		if !strings.Contains(footer, want) {
			t.Errorf("footer lacks %q: %s", want, footer)
		}
	}
	helpText := ""
	for _, n := range wireNodes(t, view.Render(feed(t, s, key("?")).State.Model, now)) {
		helpText += wireText(n)
	}
	for _, want := range []string{"Board", "Switch between Issues and Board", "Go to the next column", "Go to the previous column"} {
		if !strings.Contains(helpText, want) {
			t.Errorf("help sheet lacks %q", want)
		}
	}
}

// footerModeRole is the footer's role naming its mode, which is not text the user reads.
var footerModeRole = regexp.MustCompile(`"role":"` + view.FooterModeRolePrefix + `[^"]*",?`)

func footerText(t *testing.T, s driver.State) string {
	t.Helper()
	footer := ""
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		if n.ID == "dock.hints" || strings.HasPrefix(n.ID, "dock.hints.") {
			footer += footerModeRole.ReplaceAllString(wireText(n), "")
		}
	}
	return footer
}

func TestBoardAndColumnViewFootersListTheLabelAndOwnerKeys(t *testing.T) {
	board := boardPane(t, boardCard("a", "needs-triage"))
	lane := feed(t, board, key("enter")).State
	for name, s := range map[string]driver.State{"Board": board, "Column view": lane} {
		footer := footerText(t, s)
		for _, want := range []string{"label", "unlabel", "owner", "unassign"} {
			if !strings.Contains(footer, want) {
				t.Errorf("%s footer lacks %q: %s", name, want, footer)
			}
		}
	}
}

func TestBoardColumnsShrinkAndTheirCardsWrap(t *testing.T) {
	s := boardPane(t, ownedBy(boardCard("d", "needs-triage"), "someone-with-a-long-name"), boardCard("a"))
	s = feed(t, s, key("right")).State // the selected card draws its owner
	nodes := wireNodes(t, view.Render(s.Model, now))
	for col := range 4 {
		id := view.BoardID + ".lane" + fmt.Sprint(col)
		for _, n := range nodes {
			if n.ID == id {
				if min, _ := json.Marshal(n.P["min"]); !strings.Contains(string(min), `"w":"0ch"`) {
					t.Errorf("column %d min = %s, want a 0ch width so it can shrink", col, min)
				}
			}
		}
	}
	for _, n := range nodes {
		if strings.Contains(n.ID, ".owner") || strings.Contains(n.ID, ".reopen") {
			if _, nowrap := n.P["wrap"]; nowrap {
				t.Errorf("%s does not wrap: %v", n.ID, n.P)
			}
		}
	}
}

func TestBoardCardIdAndPriorityBadgesAreMonoAndTheCountAndDateAreNot(t *testing.T) {
	card := boardCard("a")
	p := int64(1)
	card.Priority = &p
	s := boardPane(t, card)
	nodes := wireNodes(t, view.Render(s.Model, now))
	row := rowOf(t, s.Model, view.BoardID, "a")
	for _, part := range []string{".id.short", ".id.prio"} {
		n := node(t, nodes, row+part)
		if role, _ := n.P["role"].(string); !strings.Contains(role, view.MonoRole) {
			t.Errorf("%s role = %q, want %q", part, role, view.MonoRole)
		}
	}
	if heads, _ := lanes(t, s); len(heads) == 0 || strings.Contains(heads[0], `mono`) {
		t.Errorf("a column's card count is mono, want the UI font: %v", heads)
	}
}

func TestAClosedCardNamesItsCloseReasonInKatasWords(t *testing.T) {
	won, plain := "wontfix", "later"
	a, b, c := closedAt("wont", time.October, 7), closedAt("odd", time.October, 6), closedAt("none", time.October, 5)
	a.ClosedReason, b.ClosedReason = &won, &plain
	s := boardPane(t, boardCard("open1"), a, b, c)
	card := func(uid string) string { return spansJoined(cardNode(t, s, uid)) + wireTextOfChildren(t, s, uid) }
	if got := card("wont"); !strings.Contains(got, "Won't do") {
		t.Errorf("closed as wontfix: card %s, want Won't do", got)
	}
	for _, uid := range []string{"odd", "none", "open1"} {
		if got := card(uid); strings.Contains(got, "closed-as") {
			t.Errorf("card %s shows a close reason: %s", uid, got)
		}
	}
}

// wireTextOfChildren is the JSON of every node under the card of uid on the Board.
func wireTextOfChildren(t *testing.T, s driver.State, uid string) string {
	t.Helper()
	prefix := rowOf(t, s.Model, view.BoardID, uid) + "."
	var out string
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		if strings.HasPrefix(n.ID, prefix) {
			out += wireText(n)
		}
	}
	return out
}
