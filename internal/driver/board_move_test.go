package driver_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern-sdk/go/tern"
)

func moveCmds(cmds []model.Cmd) (moves []model.MoveBoardCardCmd) {
	for _, cmd := range cmds {
		if move, ok := cmd.(model.MoveBoardCardCmd); ok {
			moves = append(moves, move)
		}
	}
	return moves
}

// wantMove checks out sent exactly one move of the card uid with plan.
func wantMove(t *testing.T, out driver.Output, uid string, plan model.BoardMovePlan) {
	t.Helper()
	moves := moveCmds(out.Cmds)
	if len(moves) != 1 || moves[0].UID != uid || !reflect.DeepEqual(moves[0].Plan, plan) {
		t.Fatalf("move cmds = %#v, want one of %s with plan %#v", moves, uid, plan)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

func TestMoveRightClaimsAnOpenCardAndMoveLeftReleasesIt(t *testing.T) {
	s := boardPane(t, boardCard("a"))
	out := step(t, s, key(">"))
	wantMove(t, out, "a", model.BoardMovePlan{Claim: true})
	if m := moveCmds(out.Cmds)[0]; m.Revision != 0 || m.Actor != "" {
		t.Errorf("move = %#v", m)
	}
	if out.State.Model.Moving != "a" {
		t.Errorf("Moving = %q, want a while the move is out", out.State.Model.Moving)
	}
	wantLane(t, out.State, 0, "Open", "a") // the daemon's snapshot decides where the card goes
	left := step(t, boardPane(t, ownedBy(boardCard("a"), "dana")), key("<"))
	wantMove(t, left, "a", model.BoardMovePlan{Release: true})
}

func TestMoveRightFromInProgressOpensTheCloseCardSkippingAttention(t *testing.T) {
	out := step(t, boardPane(t, ownedBy(boardCard("a"), "dana")), key(">"))
	if len(moveCmds(out.Cmds)) != 0 || out.State.Model.TopCard() != model.CardClose || out.State.Model.CloseForm.UID != "a" {
		t.Errorf("cmds %#v, card %v for %q; want the Close card for a", out.Cmds, out.State.Model.TopCard(), out.State.Model.CloseForm.UID)
	}
}

func TestMovingACardOfNeedsAttentionClearsItsSignalsAndClaimsIt(t *testing.T) {
	s := boardPane(t, stuck(boardCard("a"), "CI is red"))
	out := step(t, s, key("<"))
	wantMove(t, out, "a", model.BoardMovePlan{Claim: true, Metadata: map[string]any{"work.attention": "ok", "work.attention_msg": nil}})
	// Right goes past Needs attention to Done, which is the Close card; Open is reached from the card menu.
	menu := step(t, s, model.MoveCardMsg{UID: "a", Column: model.ColumnOpen})
	wantMove(t, menu, "a", model.BoardMovePlan{Metadata: map[string]any{"work.attention": nil, "work.attention_msg": nil}})
}

func TestMoveRightOfADoneCardIsRefusedAndLeftReopensAndClaimsIt(t *testing.T) {
	done := step(t, boardPane(t, closedAt("d", time.October, 5)), key(">"))
	if len(withoutToastWait(done.Cmds)) != 0 || !containsAll(toastText(t, done), "can't move further that way.") {
		t.Errorf("cmds %#v, toast %q", done.Cmds, toastText(t, done))
	}
	back := step(t, boardPane(t, closedAt("d", time.October, 5)), key("<"))
	wantMove(t, back, "d", model.BoardMovePlan{Reopen: true, Claim: true}) // the next column left of Done it may move to, past Needs attention
	first := step(t, boardPane(t, boardCard("a")), key("<"))
	if len(withoutToastWait(first.Cmds)) != 0 || !containsAll(toastText(t, first), "can't move further that way.") {
		t.Errorf("< on Open: cmds %#v, toast %q", first.Cmds, toastText(t, first))
	}
}

func TestMoveResultAsksForAFreshSnapshotAndFreesTheNextMove(t *testing.T) {
	out := step(t, boardPane(t, boardCard("a")), key(">"))
	done := answered(t, out.State, model.BoardCardMoved{UID: "a"}, ownedBy(boardCard("a"), "dana"))
	wantLane(t, done.State, 1, "In progress", "a")
	if done.State.Model.Moving != "" {
		t.Errorf("Moving = %q after the answer", done.State.Model.Moving)
	}
	wantMove(t, step(t, done.State, key("<")), "a", model.BoardMovePlan{Release: true})
}

func TestAMoveThatFindsTheCardChangedSaysSoAndReadsAgain(t *testing.T) {
	out := step(t, boardPane(t, boardCard("a")), key(">"))
	moved := answered(t, out.State, model.BoardCardMoved{UID: "a", Conflict: true}, boardCard("a"))
	if want := "#a changed since the Board showed it; the Board is read again."; moved.State.Model.Notice != want {
		t.Errorf("Notice = %q, want %q", moved.State.Model.Notice, want)
	}
}

func TestFailedMoveLeavesKatasReason(t *testing.T) {
	out := step(t, boardPane(t, boardCard("a")), key(">"))
	failed := answered(t, out.State, model.BoardCardMoved{UID: "a", Err: errors.New("held by dana")}, boardCard("a"))
	if failed.State.Model.Notice != "Cannot move: held by dana." {
		t.Errorf("Notice = %q", failed.State.Model.Notice)
	}
	wantLane(t, failed.State, 0, "Open", "a")
}

func TestMoveIsRefusedWhileDisconnected(t *testing.T) {
	s := boardPane(t, boardCard("a"))
	s.Model.Stale = true
	out := step(t, s, key(">"))
	if len(out.Cmds) != 0 || out.State.Model.Notice == "" {
		t.Errorf("cmds = %#v, notice = %q; want a refusal Notice and no cmd", out.Cmds, out.State.Model.Notice)
	}
}

func TestACardMenuOffersMoveToRowsForTheOtherColumns(t *testing.T) {
	s := boardPane(t, ownedBy(boardCard("a"), "dana"))
	nodes := wireNodes(t, view.Render(feed(t, s, model.CardMenuMsg{UID: "a", Open: true}).State.Model, now))
	var text string
	for _, n := range nodes {
		text += wireText(n)
	}
	if !strings.Contains(text, "Move to Open") || strings.Contains(text, "Move to In progress") {
		t.Errorf("an In progress card's menu does not offer exactly Move to Open: %s", text)
	}
	act := view.CardMoveClick("a", model.ColumnOpen)
	open := feed(t, s, model.CardMenuMsg{UID: "a", Open: true}).State
	picked := step(t, open, &tern.Action{ID: "layer." + view.CardMenuKey + ".row3", Act: strings.SplitN(act, "=", 2)[0], Value: strings.SplitN(act, "=", 2)[1]})
	wantMove(t, picked, "a", model.BoardMovePlan{Release: true})
	if _, still := picked.State.Model.CardMenu(); still {
		t.Error("the card menu stays open after a Move to row")
	}
	if drawnIDs(t, view.Render(picked.State.Model, now))["layer."+view.CardMenuKey] {
		t.Error("the card menu overlay is still drawn after the pick")
	}
}

func TestADropOnAnotherColumnMovesTheCardAndOnNeedsAttentionIsRefused(t *testing.T) {
	s := boardPane(t, boardCard("a"))
	drop := func(s driver.State, column int, lane string) driver.Output {
		return step(t, s, model.CardDropped{UID: "a", Column: column, Lane: lane})
	}
	wantMove(t, drop(s, 1, model.ColumnInProgress), "a", model.BoardMovePlan{Claim: true})
	done := drop(s, 3, model.ColumnDone)
	if done.State.Model.TopCard() != model.CardClose {
		t.Errorf("a drop on Done opened card %v, want the Close card", done.State.Model.TopCard())
	}
	refused := drop(s, 2, model.ColumnAttention)
	if len(moveCmds(refused.Cmds)) != 0 || !containsAll(toastText(t, refused), "Cards can't be moved into Needs attention.") {
		t.Errorf("cmds %#v, toast %q", refused.Cmds, toastText(t, refused))
	}
	same := drop(s, 0, model.ColumnOpen)
	if len(withoutToastWait(same.Cmds)) != 0 {
		t.Errorf("a drop on the card's own column sent %#v", same.Cmds)
	}
	stale := drop(s, 1, model.ColumnAttention) // drawn before the columns changed
	if len(withoutToastWait(stale.Cmds)) != 0 {
		t.Errorf("a drop from another frame sent %#v", stale.Cmds)
	}
}

func TestARefusedInboxKeepsOthersRequestsOffTheBoardsAttentionColumnAndOutOfItsMoves(t *testing.T) {
	slotKey := model.NotificationKey("someone-else")
	issue := boardCard("a")
	issue.Metadata = map[string]any{slotKey: map[string]any{"from": "bob", "message": "for someone else"}}
	s := boardPane(t, issue)
	s.Model.InboxUser = "da\tna" // kata refuses it
	wantLane(t, s, 0, "Open", "a")
	wantLane(t, s, 2, "Needs attention")
	out := step(t, s, key("<"))
	for _, m := range moveCmds(out.Cmds) {
		if _, deletes := m.Plan.Metadata[slotKey]; deletes {
			t.Errorf("a move deletes the request addressed to someone else: %#v", m.Plan)
		}
	}
	if out := step(t, s, key(">")); len(moveCmds(out.Cmds)) != 1 || len(moveCmds(out.Cmds)[0].Plan.Metadata) != 0 {
		t.Errorf("> sent %#v, want a claim with no metadata change", out.Cmds)
	}
}

func TestAMoveInTheColumnViewSelectsTheNextCardOnlyOnceItSucceeds(t *testing.T) {
	three := func() driver.State {
		s := projectPane(t, 160, updatedAt(boardCard("a"), 9), updatedAt(boardCard("b"), 8), updatedAt(boardCard("c"), 7))
		return feed(t, s, key("b"), model.SelectMsg{UID: "b"}, key("enter")).State
	}
	sent := step(t, three(), key(">"))
	wantMove(t, sent, "b", model.BoardMovePlan{Claim: true})
	if got := sent.State.Model.SelectedUID; got != "b" {
		t.Errorf("selected %q while the move is out, want b", got)
	}
	if got := step(t, sent.State, model.BoardCardMoved{UID: "b"}).State.Model.SelectedUID; got != "c" {
		t.Errorf("selected %q after the move succeeded, want c", got)
	}
	for name, answer := range map[string]model.BoardCardMoved{"refused": {UID: "b", Err: errors.New("held by dana")}, "conflict": {UID: "b", Conflict: true}} {
		if got := step(t, sent.State, answer).State.Model.SelectedUID; got != "b" {
			t.Errorf("%s move left %q selected, want b", name, got)
		}
	}
	last := feed(t, projectPane(t, 160, updatedAt(boardCard("a"), 9), updatedAt(boardCard("b"), 8)), key("b"), model.SelectMsg{UID: "b"}, key("enter"), key(">"))
	if got := step(t, last.State, model.BoardCardMoved{UID: "b"}).State.Model.SelectedUID; got != "a" {
		t.Errorf("selected %q after moving the last card, want a", got)
	}
}

func TestASecondMoveWaitsForTheSnapshotAfterTheFirstAnswer(t *testing.T) {
	out := step(t, boardPane(t, boardCard("a"), boardCard("b")), key(">"))
	answeredMove := step(t, out.State, model.BoardCardMoved{UID: "a"})
	if again := step(t, answeredMove.State, key(">")); len(moveCmds(again.Cmds)) != 0 {
		t.Fatalf("a move before the snapshot sent %#v, want none", again.Cmds)
	}
	read, ok := snapshotFor(answeredMove.Cmds, ownedBy(boardCard("a"), "dana"), boardCard("b"))
	if !ok {
		t.Fatal("the answer asked for no snapshot")
	}
	landed := step(t, answeredMove.State, read)
	if landed.State.Model.Moving != "" {
		t.Errorf("Moving %q after the snapshot", landed.State.Model.Moving)
	}
	if next := step(t, landed.State, key("<")); len(moveCmds(next.Cmds)) != 1 {
		t.Errorf("a move after the snapshot sent %#v", next.Cmds)
	}
}

func TestAPartlyAppliedMoveSaysHowFarItGot(t *testing.T) {
	out := step(t, boardPane(t, stuck(boardCard("a"), "x")), key("<"))
	conflict := step(t, out.State, model.BoardCardMoved{UID: "a", Conflict: true, Landed: []string{"its signals cleared"}})
	if n := conflict.State.Model.Notice; !strings.Contains(n, "#a was only partly moved: its signals cleared") {
		t.Errorf("conflict notice %q", n)
	}
	failed := step(t, out.State, model.BoardCardMoved{UID: "a", Err: errors.New("held by dana"), Landed: []string{"its signals cleared"}})
	if n := failed.State.Model.Notice; !strings.Contains(n, "Cannot move: held by dana.") || !strings.Contains(n, "only partly moved: its signals cleared") {
		t.Errorf("failure notice %q", n)
	}
}

func TestDoneOfTheColumnViewShowsTheTotalAndPagesLikeTheBoard(t *testing.T) {
	s := serverPagedBoard(t, 30, 90)
	s = feed(t, s, model.SelectMsg{UID: "c0000"}, key("enter")).State
	if !s.Model.LaneViewShown() || s.Model.Board.Column != model.ColumnDone {
		t.Fatalf("not in Done's Column view: %v %q", s.Model.Board.Mode, s.Model.Board.Column)
	}
	if h := laneHeader(t, s); !strings.Contains(h, "Closed 30 of 90") {
		t.Errorf("header %q, want Closed 30 of 90", h)
	}
	more := view.IssueListID + ".done-more"
	if !drawnIDs(t, view.Render(s.Model, now))[more] {
		t.Fatal("the Column view's Done draws no Show more button")
	}
	out := step(t, s, click(more, view.DoneMoreClick))
	if read, ok := snapshotFor(out.Cmds); !ok || read.Query.ClosedLimit != 60 {
		t.Errorf("Show more read %+v, want closed_limit 60", read.Query)
	}
}

func TestASearchTheQueryDropsCutsDoneLocallyNotByTheDaemonsTotal(t *testing.T) {
	s := serverPagedBoard(t, 30, 192)
	s.Model.Filters.Search, s.Model.Search.Meaning = "term", true
	if q := s.Model.SnapshotQuery(); q.ClosedLimit != 0 {
		t.Errorf("the query asks for closed_limit %d while a search the daemon never sees narrows the cards", q.ClosedLimit)
	}
	done := s.Model.BoardColumns()[3]
	if done.ServerPaged || done.Total != len(done.Cards) {
		t.Errorf("Done total %d of %d cards, server paged %v; want the local count", done.Total, len(done.Cards), done.ServerPaged)
	}
}

func TestEveryCardsMenuOffersItsMoveRowsSelectedOrNot(t *testing.T) {
	s := boardPane(t, updatedAt(boardCard("a"), 9), updatedAt(ownedBy(boardCard("b"), "dana"), 8))
	for uid, want := range map[string]string{"a": "Move to In progress", "b": "Move to Open"} {
		if got := wireText(cardNode(t, s, uid)); !strings.Contains(got, want) {
			t.Errorf("card %s menu lacks %q: the Move rows must not depend on the selection", uid, want)
		}
	}
}

func TestABoardMoveAnsweredOnAnotherConnectionOnlyNamesItsFailure(t *testing.T) {
	out := step(t, boardPane(t, boardCard("a")), key(">"))
	late := out.State
	late.Model.Connection++ // the Pane switched daemons meanwhile
	landed := step(t, late, model.BoardCardMoved{Connection: out.State.Model.Connection, UID: "a"})
	if landed.State.Model.Notice != "" || len(landed.Cmds) != 0 {
		t.Errorf("a stale success left notice %q and cmds %#v", landed.State.Model.Notice, landed.Cmds)
	}
	// A failure from the daemon the Pane left is only named: it applies nothing and asks nothing.
	stale := step(t, late, model.BoardCardMoved{Connection: out.State.Model.Connection, UID: "a", Err: errors.New("old daemon")})
	if n := stale.State.Model.Notice; !strings.Contains(n, "Moving card a (old daemon) failed on the old daemon") || len(stale.Cmds) != 0 {
		t.Errorf("a stale failure left notice %q and cmds %#v, want the card named and nothing asked", n, stale.Cmds)
	}
	if kind := stale.State.Model.NoticeKind; kind != model.NoticeFail {
		t.Errorf("the stale failure's notice kind %v, want the failure tone", kind)
	}
}

func TestASecondMoveWhileOneIsOutSaysSo(t *testing.T) {
	out := step(t, boardPane(t, boardCard("a"), boardCard("b")), key(">"))
	again := step(t, out.State, key(">"))
	if len(again.Cmds) != 0 {
		t.Errorf("second move emitted %#v", again.Cmds)
	}
	if n := again.State.Model.Notice; n != "#a is still moving." {
		t.Errorf("notice %q", n)
	}
}
