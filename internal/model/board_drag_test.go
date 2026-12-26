package model_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func dragCard(uid string, labels ...string) model.Issue {
	return model.Issue{UID: uid, ShortID: uid, Title: "Title of " + uid, Status: "open", ProjectID: 7, ProjectName: "work", Labels: labels,
		UpdatedAt: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)}
}

func dragOwned(uid, owner string) model.Issue {
	issue := dragCard(uid)
	issue.Owner = &owner
	return issue
}

func dragClosed(uid string, labels ...string) model.Issue {
	issue := dragCard(uid, labels...)
	at := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	issue.Status, issue.ClosedAt = "closed", &at
	return issue
}

// dragBoard is a Pane on the Board's columns layout showing issues: column 0 is Open, 1 In progress, 2 Needs attention and 3 Done.
func dragBoard(t *testing.T, issues ...model.Issue) model.Model {
	t.Helper()
	m, _ := model.Update(model.Model{}, model.Start{Workspace: "/repo"})
	m, _ = model.Update(m, model.ResizeMsg{Cols: 160})
	project := model.Project{ID: 7, UID: "p", Name: "work"}
	m, _ = loadFirst(m, model.ProjectLoaded{Project: project},
		model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: issues, Catalog: []model.CatalogProject{{Project: project}}}, LocalDate: "2026-10-08", TimeZone: "UTC"})
	m, _ = model.Update(m, model.KeyMsg{Chord: "b"})
	if !m.BoardShown() {
		t.Fatal("the Board's columns layout is not shown")
	}
	return m
}

func columnOf(m model.Model, uid string) int {
	col, _ := model.CardAt(m.BoardColumns(), uid)
	return col
}

func moveCmds(cmds []model.Cmd) (moves []model.MoveBoardCardCmd) {
	for _, cmd := range cmds {
		if move, ok := cmd.(model.MoveBoardCardCmd); ok {
			moves = append(moves, move)
		}
	}
	return moves
}

func noWrites(t *testing.T, cmds []model.Cmd) {
	t.Helper()
	for _, cmd := range cmds {
		if _, ok := cmd.(model.WaitToast); !ok {
			t.Errorf("a drop emitted %#v, want nothing", cmd)
		}
	}
}

// dropOn is drop with the column id the frame drew for its column, as the view fills it in.
func dropOn(m model.Model, drop model.CardDropped) model.CardDropped {
	if columns := m.BoardColumns(); drop.Column >= 0 && drop.Column < len(columns) {
		drop.Lane = columns[drop.Column].ID
	}
	return drop
}

func TestDropFromAStaleFrameChangesNothing(t *testing.T) {
	m := dragBoard(t, dragCard("a"), dragOwned("b", "dana"))
	start := m.BoardDragGen()
	for name, drop := range map[string]model.CardDropped{
		"another column's id": {UID: "a", Column: 1, Lane: "attention"},
		"no id":               {UID: "a", Column: 1},
		"reorder":             {UID: "b", Column: 1, Lane: "in-progress", Reorder: true, Index: 0},
	} {
		next, cmds := model.Update(m, drop)
		if len(cmds) != 0 || next.Moving != "" || columnOf(next, "a") != 0 || columnOf(next, "b") != 1 {
			t.Errorf("%s: cmds %#v, moving %q, a in column %d, b in column %d; want no write", name, cmds, next.Moving, columnOf(next, "a"), columnOf(next, "b"))
		}
		if next.BoardDragGen() != start+1 {
			t.Errorf("%s: generation %d, want %d", name, next.BoardDragGen(), start+1)
		}
	}
}

func TestDropOnAnotherColumnSendsTheMovePlanAndSelectsTheCard(t *testing.T) {
	m := dragBoard(t, dragCard("a", "bug"))
	m, cmds := model.Update(m, dropOn(m, model.CardDropped{UID: "a", Column: 1}))
	moves := moveCmds(cmds)
	if len(cmds) != 1 || len(moves) != 1 {
		t.Fatalf("cmds = %#v, want one Move", cmds)
	}
	want := model.MoveBoardCardCmd{Workspace: "/repo", UID: "a", ProjectID: 7, Actor: moves[0].Actor, Plan: model.BoardMovePlan{Claim: true}}
	if !reflect.DeepEqual(moves[0], want) {
		t.Errorf("Move = %#v, want %#v", moves[0], want)
	}
	if m.Moving != "a" || m.SelectedUID != "a" {
		t.Errorf("moving %q, selected %q, want a for both", m.Moving, m.SelectedUID)
	}
	if got := columnOf(m, "a"); got != 0 {
		t.Errorf("card shows in column %d before the daemon answers, want 0 (Open)", got)
	}
}

func TestDropOnOpenReleasesAnOwnedCard(t *testing.T) {
	m := dragBoard(t, dragOwned("a", "dana"))
	_, cmds := model.Update(m, dropOn(m, model.CardDropped{UID: "a", Column: 0}))
	moves := moveCmds(cmds)
	if len(moves) != 1 || !reflect.DeepEqual(moves[0].Plan, model.BoardMovePlan{Release: true}) {
		t.Fatalf("Moves = %#v, want one releasing the card", moves)
	}
}

func TestDropOnNeedsAttentionIsRefusedWithAToast(t *testing.T) {
	m := dragBoard(t, dragCard("a"))
	m, cmds := model.Update(m, dropOn(m, model.CardDropped{UID: "a", Column: 2}))
	if len(moveCmds(cmds)) != 0 {
		t.Errorf("a card was moved into Needs attention: %#v", cmds)
	}
	if m.Toast == nil || m.Toast.Text != "Cards can't be moved into Needs attention." {
		t.Errorf("toast = %+v", m.Toast)
	}
}

func TestDropSelectsTheDraggedCard(t *testing.T) {
	m := dragBoard(t, dragCard("a"), dragCard("b"))
	m, _ = model.Update(m, dropOn(m, model.CardDropped{UID: "b", Column: 1}))
	if m.SelectedUID != "b" {
		t.Errorf("selected %q, want b", m.SelectedUID)
	}
}

func TestDropOnDoneOpensTheCloseCard(t *testing.T) {
	m := dragBoard(t, dragOwned("a", "dana"), dragCard("b"))
	m, cmds := model.Update(m, dropOn(m, model.CardDropped{UID: "b", Column: 3}))
	if !m.CloseForm.Open || m.CloseForm.UID != "b" {
		t.Fatalf("Close card = %+v, want open for b", m.CloseForm)
	}
	noWrites(t, cmds)
	if got := columnOf(m, "b"); got != 0 {
		t.Errorf("card shows in column %d, want it still in Open", got)
	}
}

func TestDropOnDoneWhileDisconnectedOpensNoCloseCard(t *testing.T) {
	m := dragBoard(t, dragCard("a"))
	m.Stale = true
	m, cmds := model.Update(m, dropOn(m, model.CardDropped{UID: "a", Column: 3}))
	if m.CloseForm.Open {
		t.Errorf("Close card opened while disconnected, as the x key would not")
	}
	noWrites(t, cmds)
}

func TestAClosedCardDroppedOnOpenIsReopened(t *testing.T) {
	m := dragBoard(t, dragClosed("d"))
	m, cmds := model.Update(m, dropOn(m, model.CardDropped{UID: "d", Column: 0}))
	moves := moveCmds(cmds)
	if len(moves) != 1 || !reflect.DeepEqual(moves[0].Plan, model.BoardMovePlan{Reopen: true}) {
		t.Fatalf("Moves = %#v, want one reopening the card", moves)
	}
	if got := columnOf(m, "d"); got != 3 {
		t.Errorf("closed card shows in column %d until the daemon answers, want Done", got)
	}
}

func TestReorderAndOwnColumnDropsChangeNothing(t *testing.T) {
	for name, drop := range map[string]model.CardDropped{
		"reorder":    {UID: "a", Column: 0, Reorder: true, Index: 0},
		"own column": {UID: "a", Column: 0},
	} {
		t.Run(name, func(t *testing.T) {
			m := dragBoard(t, dragCard("a"), dragCard("b"))
			before := m
			m, cmds := model.Update(m, dropOn(m, drop))
			if len(cmds) != 0 || m.Moving != "" || m.Toast != nil || m.Notice != "" || m.CloseForm.Open {
				t.Errorf("cmds %#v, moving %q, toast %v, notice %q", cmds, m.Moving, m.Toast, m.Notice)
			}
			if !reflect.DeepEqual(m.Issues, before.Issues) || !reflect.DeepEqual(m.BoardColumns(), before.BoardColumns()) {
				t.Errorf("the drop changed the Board")
			}
		})
	}
}

func TestDropWhileDisconnectedIsRefusedAndWritesNothing(t *testing.T) {
	m := dragBoard(t, dragCard("a"))
	m.Stale = true
	m, cmds := model.Update(m, dropOn(m, model.CardDropped{UID: "a", Column: 1}))
	if len(cmds) != 0 || m.Notice == "" || columnOf(m, "a") != 0 {
		t.Errorf("cmds %#v, notice %q, column %d; want a refusal Notice and the card in place", cmds, m.Notice, columnOf(m, "a"))
	}
}

func TestEveryDropCountsInTheDragGeneration(t *testing.T) {
	m := dragBoard(t, dragCard("a"))
	start := m.BoardDragGen()
	for i, drop := range []model.CardDropped{
		{UID: "a", Column: 0, Reorder: true},
		{UID: "a", Column: 0},
		{UID: "nope", Column: 1},
		{UID: "a", Column: 1},
	} {
		m, _ = model.Update(m, dropOn(m, drop))
		if got := m.BoardDragGen(); got != start+i+1 {
			t.Errorf("after drop %d the generation is %d, want %d", i, got, start+i+1)
		}
		m.Moving = ""
	}
}

func TestDropOffTheBoardOnlyCountsInTheDragGeneration(t *testing.T) {
	m, _ := model.Update(model.Model{}, model.CardDropped{UID: "a", Column: 1})
	if m.BoardDragGen() != 1 {
		t.Errorf("generation = %d, want 1", m.BoardDragGen())
	}
}

// A counter that started over would give a later menu node the key of one Tern may still hold open.
func TestSwitchingDaemonKeepsTheCardMenusGeneration(t *testing.T) {
	m := dragBoard(t, dragCard("a"))
	m.NativeMenu = true
	m, _ = model.Update(m, model.CardMenuMsg{UID: m.SelectedUID, Open: true})
	m, _ = model.Update(m, model.KeyMsg{Chord: "escape"})
	m, ask := switchDaemon(t, m)
	m, _ = model.Update(m, model.DaemonSwitched{Request: ask.Request, Name: "other"})
	if got := m.CardMenuGen(); got != 1 {
		t.Errorf("generation %d after the switch, want the 1 it had", got)
	}
}
