package driver_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern-sdk/go/tern"
)

// childOf is a parent link from the child to its parent, the child's status as kata sends it.
func childOf(id int64, child, status, parent string) model.Link {
	return model.Link{ID: id, Type: "parent", FromIssueUID: child, FromQualifiedID: "work#" + child, FromStatus: status, ToIssueUID: parent, ToQualifiedID: "work#" + parent, ToStatus: "open"}
}

// blocksTo is a Blocking link from blocker to the Issue it blocks, whose status is the to end's.
func blocksTo(id int64, blocker, blocked, status string) model.Link {
	l := blocks(id, blocker, "open", blocked)
	l.ToStatus = status
	return l
}

func relatedTo(id int64, from, to string) model.Link {
	return model.Link{ID: id, Type: "related", FromIssueUID: from, FromQualifiedID: "work#" + from, FromStatus: "open", ToIssueUID: to, ToQualifiedID: "work#" + to, ToStatus: "open"}
}

// selectedBoard is the Board of the Issues and links with uid's card selected.
func selectedBoard(t *testing.T, uid string, links []model.Link, issues ...model.Issue) driver.State {
	t.Helper()
	return step(t, linkedBoard(t, links, issues...), model.SelectMsg{UID: uid}).State
}

// relationshipsText is the Relationship facts drawn in uid's facts row, joined by spaces (the owner, the other date, the reopen
// fact and the separators left out), and whether the card draws a facts row.
func relationshipsText(t *testing.T, s driver.State, uid string) (string, bool) {
	t.Helper()
	prefix := rowOf(t, s.Model, view.BoardID, uid) + ".facts"
	var words []string
	drawn := false
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		if n.ID == prefix {
			drawn = true
		}
		if !strings.HasPrefix(n.ID, prefix+".") {
			continue
		}
		switch first, _, _ := strings.Cut(strings.TrimPrefix(n.ID, prefix+"."), "."); {
		case first == "owner", first == "other-date", first == "reopen", strings.HasSuffix(n.ID, ".sep"):
			continue
		}
		spans, _ := n.P["spans"].([]any)
		var word string
		for _, span := range spans {
			text, _ := span.(map[string]any)["t"].(string)
			word += text
		}
		if len(spans) > 0 {
			words = append(words, word)
		}
	}
	return strings.Join(words, " "), drawn
}

func refClick(t *testing.T, s driver.State, from, to string) string {
	t.Helper()
	nodes := wireNodes(t, view.Render(s.Model, now))
	id := slices.IndexFunc(nodes, func(n tern.WireNode) bool {
		return strings.HasPrefix(n.ID, rowOf(t, s.Model, view.BoardID, from)+".facts.") && strings.HasSuffix(n.ID, "."+to)
	})
	if id < 0 {
		t.Fatalf("no clickable id for %s on %s", to, from)
	}
	actions, _ := nodes[id].P["actions"].(map[string]any)
	action, _ := actions["click"].(string)
	if action == "" {
		t.Fatalf("%s is not clickable", nodes[id].ID)
	}
	return action
}

func TestTheSelectedCardShowsEveryPartOfItsRelationships(t *testing.T) {
	links := []model.Link{
		childOf(1, "task", "open", "par"), childOf(2, "kid1", "open", "task"), childOf(3, "kid2", "closed", "task"),
		blocksTo(4, "task", "later", "open"), blocksTo(5, "task", "done", "closed"), blocks(6, "gate", "open", "task"), blocks(7, "shut", "closed", "task"),
		relatedTo(8, "task", "rel"),
	}
	s := selectedBoard(t, "task", links, boardCard("task"), boardCard("par"))
	want := "parent par 1 of 2 children open blocks later related rel"
	if got, _ := relationshipsText(t, s, "task"); got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
}

func TestEmptyPartsAreLeftOutAndNoRelationshipsDrawNoLine(t *testing.T) {
	s := selectedBoard(t, "task", []model.Link{childOf(1, "kid", "open", "task")}, boardCard("task"), boardCard("lone"))
	if got, _ := relationshipsText(t, s, "task"); got != "1 of 1 child open" {
		t.Errorf("line = %q, want %q", got, "1 of 1 child open")
	}
	s = step(t, s, model.SelectMsg{UID: "lone"}).State
	if got, drawn := relationshipsText(t, s, "lone"); drawn || got != "" {
		t.Errorf("a card without Relationships draws line %q", got)
	}
	if _, drawn := relationshipsText(t, s, "task"); drawn {
		t.Error("a card that is not selected draws the line")
	}
}

func TestRelationshipIDsAreQualifiedOutsideTheProjectAndCutToThree(t *testing.T) {
	far := model.Link{ID: 9, Type: "related", FromIssueUID: "task", FromQualifiedID: "work#task", FromStatus: "open", ToIssueUID: "far", ToQualifiedID: "other#ab12", ToStatus: "open"}
	links := []model.Link{relatedTo(1, "task", "a"), relatedTo(2, "task", "b"), relatedTo(3, "c", "task"), relatedTo(4, "task", "d"), relatedTo(5, "task", "e"), far}
	s := selectedBoard(t, "task", links, boardCard("task"))
	if got, _ := relationshipsText(t, s, "task"); got != "related a b c +3" {
		t.Errorf("line = %q, want %q", got, "related a b c +3")
	}
	s = selectedBoard(t, "task", []model.Link{far}, boardCard("task"))
	if got, _ := relationshipsText(t, s, "task"); got != "related other#ab12" {
		t.Errorf("line = %q, want %q", got, "related other#ab12")
	}
}

func TestClickingAnIDSelectsItsCardAndRevealsIt(t *testing.T) {
	issues := []model.Issue{boardCard("task"), ownedBy(boardCard("par"), "dana")}
	s := selectedBoard(t, "task", []model.Link{childOf(1, "task", "open", "par")}, issues...)
	out := step(t, s, click("", refClick(t, s, "task", "par")))
	if got := out.State.Model.SelectedUID; got != "par" {
		t.Fatalf("selected %q after the click, want par", got)
	}
	wantOps(t, out, tern.OpReveal(rowOf(t, out.State.Model, view.BoardID, "par"), "nearest"))
}

// opensInTheDetail checks out is the Column view of task's column with uid's detail focused and loading, and no Notice.
func opensInTheDetail(t *testing.T, out driver.Output, uid string) {
	t.Helper()
	m := out.State.Model
	if m.Board.Mode != model.BoardLane || m.Board.Column != model.ColumnOpen || m.SelectedUID != uid || m.Focus != model.ColumnDetail || m.Notice != "" {
		t.Errorf("open %s: mode %v column %q selected %q focus %v notice %q; want the Column view of Open with %s's detail focused",
			uid, m.Board.Mode, m.Board.Column, m.SelectedUID, m.Focus, m.Notice, uid)
	}
	if !slices.Contains(out.Cmds, model.Cmd(model.LoadDetail{Workspace: "/repo", UID: uid})) {
		t.Errorf("open %s: cmds %#v load no detail of it", uid, out.Cmds)
	}
}

func TestClickingAnIDTheBoardDoesNotDrawOpensItsDetailAndEscGoesBackToTheBoard(t *testing.T) {
	far := model.Link{ID: 1, Type: "related", FromIssueUID: "task", FromQualifiedID: "work#task", FromStatus: "open", ToIssueUID: "far", ToQualifiedID: "other#ab12", ToStatus: "open"}
	s := selectedBoard(t, "task", []model.Link{far, childOf(2, "task", "open", "par")}, boardCard("task"))
	for _, uid := range []string{"far", "par"} {
		out := step(t, s, click("", refClick(t, s, "task", uid)))
		opensInTheDetail(t, out, uid)

		back := step(t, out.State, key("escape")).State.Model
		if back.SelectedUID != "task" || back.Focus != model.ColumnDetail {
			t.Errorf("esc after opening %s: selected %q focus %v; want task's detail", uid, back.SelectedUID, back.Focus)
		}
		lane := step(t, step(t, out.State, key("escape")).State, key("escape")).State
		if m := lane.Model; m.Board.Mode != model.BoardLane || m.Focus != model.ColumnList || m.SelectedUID != "task" {
			t.Errorf("second esc after opening %s: mode %v focus %v selected %q; want task in the Lane view", uid, m.Board.Mode, m.Focus, m.SelectedUID)
		}
		if m := step(t, lane, key("escape")).State.Model; m.Board.Mode != model.BoardColumns || m.SelectedUID != "task" {
			t.Errorf("third esc after opening %s: mode %v selected %q; want task's card on the Board", uid, m.Board.Mode, m.SelectedUID)
		}
	}
}

func TestAnIssueOpenedFromTheBoardStaysThroughARefresh(t *testing.T) {
	s := selectedBoard(t, "task", []model.Link{relatedTo(1, "task", "far")}, boardCard("task"))
	opened := step(t, s, click("", refClick(t, s, "task", "far"))).State
	if m := refreshed(t, opened, []model.Link{relatedTo(1, "task", "far")}, []model.Issue{boardCard("task")}).Model; m.SelectedUID != "far" || m.Focus != model.ColumnDetail {
		t.Errorf("after a refresh: selected %q focus %v; want far's detail", m.SelectedUID, m.Focus)
	}
}

func TestClickingAnIDInTheColumnViewSwitchesToItsColumn(t *testing.T) {
	issues := []model.Issue{boardCard("task"), ownedBy(boardCard("par"), "dana")}
	s := selectedBoard(t, "task", []model.Link{childOf(1, "task", "open", "par")}, issues...)
	lane := step(t, s, key("enter")).State
	lane = step(t, lane, model.StreamEvent{}).State
	if lane.Model.Board.Mode != model.BoardLane {
		t.Fatal("enter did not open the Column view")
	}
	got := step(t, lane, model.ShowCardMsg{UID: "par"}).State.Model
	if got.SelectedUID != "par" || got.Board.Column != model.ColumnInProgress {
		t.Errorf("selected %q in column %q, want par in in-progress", got.SelectedUID, got.Board.Column)
	}
}

func TestCaretSelectsTheParentOrSaysThereIsNone(t *testing.T) {
	issues := []model.Issue{boardCard("task"), ownedBy(boardCard("par"), "dana"), boardCard("orphan")}
	s := selectedBoard(t, "task", []model.Link{childOf(1, "task", "open", "par"), childOf(2, "gone", "open", "task"), childOf(3, "task2", "open", "missing")}, issues...)
	out := step(t, s, key("^"))
	if got := out.State.Model.SelectedUID; got != "par" {
		t.Errorf("^ selected %q, want par", got)
	}
	wantOps(t, out, tern.OpReveal(rowOf(t, out.State.Model, view.BoardID, "par"), "nearest"))

	s = step(t, s, model.SelectMsg{UID: "orphan"}).State
	out = step(t, s, key("^"))
	if m := out.State.Model; m.SelectedUID != "orphan" || m.Notice != "#orphan has no parent." {
		t.Errorf("selected %q, notice %q; want orphan and %q", m.SelectedUID, m.Notice, "#orphan has no parent.")
	}

	s = selectedBoard(t, "task", []model.Link{childOf(1, "task", "open", "missing")}, boardCard("task"))
	opensInTheDetail(t, step(t, s, key("^")), "missing")
}

func TestShiftedCaretSelectsTheParentToo(t *testing.T) {
	s := selectedBoard(t, "task", []model.Link{childOf(1, "task", "open", "par")}, boardCard("task"), ownedBy(boardCard("par"), "dana"))
	if got := step(t, s, tern.Key{Name: "^", Shift: true}).State.Model.SelectedUID; got != "par" {
		t.Errorf("shift+^ selected %q, want par", got)
	}
}

func TestTheHelpSheetsBoardGroupListsCaret(t *testing.T) {
	for _, group := range model.HelpSheet() {
		if group.Title != "Board" {
			continue
		}
		for _, line := range group.Lines {
			if slices.Contains(line.Keys, "^") {
				return
			}
		}
	}
	t.Error("the Board group lists no ^")
}

func TestCaretDoesNothingOutsideTheBoard(t *testing.T) {
	s := feed(t, browsing(t, 160), key("^")).State
	if s.Model.Notice != "" {
		t.Errorf("^ in the list left notice %q", s.Model.Notice)
	}
}
