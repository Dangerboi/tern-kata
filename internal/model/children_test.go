package model_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// childLink is "<child> is a child of parent".
func childLink(id int64, child string) model.Link {
	return model.Link{ID: id, Type: "parent", FromIssueUID: child, FromQualifiedID: "work#" + child, ToIssueUID: "parent", ToQualifiedID: "work#parent"}
}

// parentDetail is Issue "parent" with the keys in its detail: open children "new"
// and "old" are loaded (in the list's order, "new" first), "gone" is not, and
// there are two comments.
func parentDetail(links ...model.Link) model.Model {
	if links == nil {
		links = []model.Link{childLink(1, "gone"), childLink(2, "old"), childLink(3, "new")}
	}
	return withDetail(model.Model{
		Workspace: "/repo", Cols: 160, Focus: model.ColumnDetail, SelectedUID: "parent",
		Issues: []model.Issue{
			{UID: "parent", ShortID: "par1", Title: "Parent", Status: "open", ProjectName: "work"},
			{UID: "new", ShortID: "new1", Title: "Newer", Status: "open", ProjectName: "work", UpdatedAt: ago(1)},
			{UID: "old", ShortID: "old1", Title: "Older", Status: "open", ProjectName: "work", UpdatedAt: ago(5)},
		},
	}, &model.IssueDetailData{
		Issue:    &model.Issue{UID: "parent", ProjectName: "work"},
		Links:    links,
		Comments: []model.Comment{{UID: "c1"}, {UID: "c2"}},
	})
}

// enterOpens is the Issue enter opens with the cursor on detail row index.
func enterOpens(m model.Model, index int) string {
	m, _ = model.Update(cursorAt(m, index), model.KeyMsg{Chord: "enter"})
	return m.SelectedUID
}

func TestEnterOnChildRowsOpensTheLinkedChildrenInTheListsOrderUnloadedLast(t *testing.T) {
	for index, want := range []string{"new", "old", "gone"} {
		if got := enterOpens(parentDetail(), index); got != want {
			t.Errorf("enter on child row %d opened %q, want %q", index, got, want)
		}
	}
}

// closedLink is "<child> is a closed child of parent".
func closedLink(id int64, child, parent string) model.Link {
	return model.Link{ID: id, Type: "parent", FromIssueUID: child, FromQualifiedID: "work#" + child, FromStatus: "closed", ToIssueUID: parent, ToQualifiedID: "work#" + parent}
}

// closedChildDetail is parentDetail with "old" closed: "new" and "gone" are open, "old" sits behind the fold row.
func closedChildDetail() model.Model {
	m := parentDetail(childLink(1, "gone"), closedLink(2, "old", "parent"), childLink(3, "new"))
	m.Issues[2].Status = "closed"
	m, _ = model.Update(m, model.DetailLoaded{UID: "parent", Selected: closedChildAuthority()})
	return m
}

func closedChildAuthority() *model.IssueDetailData {
	return &model.IssueDetailData{
		Issue: &model.Issue{UID: "parent", ProjectName: "work"}, Links: []model.Link{childLink(1, "gone"), closedLink(2, "old", "parent"), childLink(3, "new")},
		Comments: []model.Comment{{UID: "c1"}, {UID: "c2"}},
	}
}

func rowKeys(m model.Model) (out []string) {
	for _, row := range m.DetailRows() {
		out = append(out, row.Key)
	}
	return out
}

// A closed child sits behind the fold row after the open children. Enter on that row, or a click on it, lists the closed
// children below it and leaves the cursor there; enter again folds them. A live refresh keeps them listed.
func TestClosedChildrenFoldBehindARowThatEnterUnfolds(t *testing.T) {
	m := closedChildDetail()
	folded, unfolded := []string{"3", "1", model.ClosedChildrenKey, "c1", "c2"}, []string{"3", "1", model.ClosedChildrenKey, "2", "c1", "c2"}
	if got := rowKeys(m); !reflect.DeepEqual(got, folded) {
		t.Fatalf("folded rows = %v, want %v", got, folded)
	}
	m = cursorAt(m, 2)
	m, cmds := model.Update(m, model.KeyMsg{Chord: "enter"})
	if got := rowKeys(m); !reflect.DeepEqual(got, unfolded) || len(cmds) != 0 {
		t.Fatalf("unfolded rows = %v, commands %v; want %v", got, cmds, unfolded)
	}
	if cursorKey(m) != model.ClosedChildrenKey || m.SelectedUID != "parent" {
		t.Fatalf("enter on the fold row moved the cursor to %q, selected %q", cursorKey(m), m.SelectedUID)
	}
	if got := enterOpens(m, 3); got != "old" {
		t.Fatalf("enter on the unfolded closed child opened %q", got)
	}
	m, cmds = model.Update(m, model.StreamEvent{ID: 1, Type: "issue.updated"})
	refresh := cmds[0].(model.ReadSnapshot)
	m, _ = model.Update(m, model.SnapshotLoaded{Request: refresh.Request, Query: refresh.Query, Snapshot: model.Snapshot{Cursor: 1, Issues: m.Issues}, Selected: closedChildAuthority()})
	if got := rowKeys(m); !reflect.DeepEqual(got, unfolded) || cursorKey(m) != model.ClosedChildrenKey {
		t.Fatalf("after a refresh rows = %v, cursor %q; want %v on the fold row", got, cursorKey(m), unfolded)
	}
	m, _ = model.Update(m, model.ToggleClosedChildrenMsg{UID: "parent"})
	if got := rowKeys(m); !reflect.DeepEqual(got, folded) || cursorKey(m) != model.ClosedChildrenKey {
		t.Fatalf("after the click rows = %v, cursor %q; want %v on the fold row", got, cursorKey(m), folded)
	}
}

// A click on the fold row focuses the detail, as a click on any detail row does; a click drawn for another Issue's row does
// nothing once the detail shows this one.
func TestAClickOnTheFoldRowFocusesTheDetailAndTogglesOnlyItsIssue(t *testing.T) {
	m := closedChildDetail()
	m.Focus = model.ColumnList
	stale, _ := model.Update(m, model.ToggleClosedChildrenMsg{UID: "other"})
	if got := rowKeys(stale); slices.Contains(got, "2") || stale.Focus != model.ColumnList {
		t.Fatalf("a click for another Issue: rows %v, focus %v", got, stale.Focus)
	}
	m, _ = model.Update(m, model.ToggleClosedChildrenMsg{UID: "parent"})
	if got := rowKeys(m); !slices.Contains(got, "2") || m.Focus != model.ColumnDetail || cursorKey(m) != model.ClosedChildrenKey {
		t.Fatalf("after the click rows = %v, focus %v, cursor %q", got, m.Focus, cursorKey(m))
	}
}

// Each Issue keeps its own fold: unfolding a closed child's own closed children and coming back with esc lands on that child.
// An Issue whose children are all closed shows the fold row alone.
func TestEscBackLandsOnTheClosedChildAfterUnfoldingAnotherIssue(t *testing.T) {
	m := cursorAt(closedChildDetail(), 2)
	m, _ = model.Update(m, model.KeyMsg{Chord: "enter"}) // unfold the parent's closed children
	m = cursorAt(m, 3)                                   // "old"
	m, _ = model.Update(m, model.KeyMsg{Chord: "enter"})
	old := model.Issue{UID: "old", ShortID: "old1", Title: "Older", Status: "closed", ProjectName: "work"}
	m, _ = model.Update(m, model.DetailLoaded{UID: "old", Selected: &model.IssueDetailData{Issue: &old, Links: []model.Link{closedLink(2, "old", "parent"), closedLink(5, "older", "old")}}})
	if got := rowKeys(m); !reflect.DeepEqual(got, []string{model.ClosedChildrenKey}) {
		t.Fatalf("rows of an Issue with only closed children = %v, want the fold row alone", got)
	}
	m = cursorAt(m, 0)
	m, _ = model.Update(m, model.KeyMsg{Chord: "enter"}) // unfold old's own closed child
	m, _ = model.Update(m, model.KeyMsg{Chord: "escape"})
	m, _ = model.Update(m, model.DetailLoaded{UID: "parent", Selected: closedChildAuthority()})
	if m.SelectedUID != "parent" || cursorKey(m) != "2" {
		t.Fatalf("esc came back to %q with the cursor on %q, want parent on its closed child 2", m.SelectedUID, cursorKey(m))
	}
}

// Every Issue's fold row has the same key: an Issue opened from the list starts at its first row, whether its detail or a
// live refresh brings it, wherever the cursor stood on the Issue before (its fold row first, or a fold row the keys or a
// click moved to while the new Issue loaded).
func TestAnotherIssueStartsAtItsFirstRowNotOnTheFoldRowOfTheOneBefore(t *testing.T) {
	a := model.Issue{UID: "a", ShortID: "aaa1", Title: "A", Status: "open", ProjectName: "work"}
	b := model.Issue{UID: "b", ShortID: "bbb1", Title: "B", Status: "open", ProjectName: "work"}
	openLink := func(id int64, child, parent string) model.Link {
		return model.Link{ID: id, Type: "parent", FromIssueUID: child, FromQualifiedID: "work#" + child, FromStatus: "open", ToIssueUID: parent, ToQualifiedID: "work#" + parent}
	}
	bDetail := &model.IssueDetailData{Issue: &b, Links: []model.Link{openLink(2, "b-open", "b"), closedLink(3, "b-done", "b")}}
	arrivals := map[string]func(model.Model) model.Model{
		"detail": func(m model.Model) model.Model {
			m, _ = model.Update(m, model.DetailLoaded{UID: "b", Selected: bDetail})
			return m
		},
		"refresh": func(m model.Model) model.Model {
			m, cmds := model.Update(m, model.StreamEvent{ID: 1, Type: "issue.updated"})
			for _, cmd := range cmds {
				if read, ok := cmd.(model.ReadSnapshot); ok {
					m, _ = model.Update(m, model.SnapshotLoaded{Request: read.Request, Query: read.Query, Snapshot: model.Snapshot{Cursor: 1, Issues: m.Issues}, Selected: bDetail})
					return m
				}
			}
			t.Fatalf("no snapshot read after the stream event: %v", cmds)
			return m
		},
	}
	// Each case leaves A shown, B selected and loading, and the cursor on A's fold row.
	cases := map[string]struct {
		links  []model.Link
		before func(model.Model) model.Model
	}{
		// A has closed children only: its fold row is its first row, where the cursor stays when j selects B.
		"A's fold row first": {[]model.Link{closedLink(1, "a-done", "a")}, func(m model.Model) model.Model { return m }},
		"a click on A's fold row": {[]model.Link{openLink(4, "a-open", "a"), closedLink(1, "a-done", "a")}, func(m model.Model) model.Model {
			m, _ = model.Update(m, model.ToggleClosedChildrenMsg{UID: "a"})
			return m
		}},
		"j and enter on A's fold row": {[]model.Link{openLink(4, "a-open", "a"), closedLink(1, "a-done", "a")}, func(m model.Model) model.Model {
			m, _ = model.Update(m, model.FocusColumnMsg{Column: model.ColumnDetail})
			m, _ = model.Update(m, model.KeyMsg{Chord: "j"})
			m, _ = model.Update(m, model.KeyMsg{Chord: "enter"})
			return m
		}},
	}
	for arrival, arrive := range arrivals {
		for name, tt := range cases {
			m := withDetail(model.Model{Workspace: "/repo", Cols: 160, Focus: model.ColumnList, SelectedUID: "a", Issues: []model.Issue{a, b}},
				&model.IssueDetailData{Issue: &a, Links: tt.links})
			m, _ = model.Update(m, model.KeyMsg{Chord: "j"})
			if m.SelectedUID != "b" {
				t.Fatalf("j selected %q", m.SelectedUID)
			}
			if m = tt.before(m); cursorKey(m) != model.ClosedChildrenKey || m.DetailIssueUID() != "a" {
				t.Fatalf("%s: cursor on %q of %q, want A's fold row", name, cursorKey(m), m.DetailIssueUID())
			}
			if m = arrive(m); cursorKey(m) != "2" {
				t.Errorf("%s, then B's %s: B opened with the cursor on %q, want its first child", name, arrival, cursorKey(m))
			}
		}
	}
}

// A live refresh read for X that returns after the user moved to Y, and drops Y from the list, shows X again: X starts at its
// first row, not on its fold row because the cursor stood on Y's.
func TestARefreshThatBringsBackTheIssueBeforeStartsItAtItsFirstRow(t *testing.T) {
	x := model.Issue{UID: "x", ShortID: "xxx1", Title: "X", Status: "open", ProjectName: "work"}
	y := model.Issue{UID: "y", ShortID: "yyy1", Title: "Y", Status: "open", ProjectName: "work"}
	xOpen := model.Link{ID: 4, Type: "parent", FromIssueUID: "x-open", FromQualifiedID: "work#x-open", FromStatus: "open", ToIssueUID: "x", ToQualifiedID: "work#x"}
	xDetail := &model.IssueDetailData{Issue: &x, Links: []model.Link{xOpen, closedLink(1, "x-done", "x")}}
	m := withDetail(model.Model{Workspace: "/repo", Cols: 160, Focus: model.ColumnList, SelectedUID: "x", Issues: []model.Issue{x, y}}, xDetail)
	m, cmds := model.Update(m, model.StreamEvent{ID: 1, Type: "issue.updated"})
	read, ok := cmds[0].(model.ReadSnapshot)
	if !ok {
		t.Fatalf("no snapshot read after the stream event: %v", cmds)
	}
	m, _ = model.Update(m, model.KeyMsg{Chord: "j"})
	m, _ = model.Update(m, model.DetailLoaded{UID: "y", Selected: &model.IssueDetailData{Issue: &y, Links: []model.Link{closedLink(2, "y-done", "y")}}})
	if m.SelectedUID != "y" || cursorKey(m) != model.ClosedChildrenKey {
		t.Fatalf("selected %q with the cursor on %q, want Y on its fold row", m.SelectedUID, cursorKey(m))
	}
	m, _ = model.Update(m, model.SnapshotLoaded{Request: read.Request, Query: read.Query, Snapshot: model.Snapshot{Cursor: 1, Issues: []model.Issue{x}}, Selected: xDetail})
	if m.SelectedUID != "x" || m.DetailIssueUID() != "x" || cursorKey(m) != "4" {
		t.Fatalf("after the refresh: selected %q, shown %q, cursor on %q; want X at its first row", m.SelectedUID, m.DetailIssueUID(), cursorKey(m))
	}
}

// While the next Issue loads, the shown Issue keeps its rows: when a refresh brings the selection back to it, the cursor stays
// on the row it stood on (here its fold row, clicked while Y loaded), not on whatever row now sits at that index.
func TestARefreshBackToTheShownIssueKeepsTheCursorOnItsRow(t *testing.T) {
	x := model.Issue{UID: "x", ShortID: "xxx1", Title: "X", Status: "open", ProjectName: "work"}
	y := model.Issue{UID: "y", ShortID: "yyy1", Title: "Y", Status: "open", ProjectName: "work"}
	openLink := func(id int64, child string) model.Link {
		return model.Link{ID: id, Type: "parent", FromIssueUID: child, FromQualifiedID: "work#" + child, FromStatus: "open", ToIssueUID: "x", ToQualifiedID: "work#x"}
	}
	m := withDetail(model.Model{Workspace: "/repo", Cols: 160, Focus: model.ColumnList, SelectedUID: "x", Issues: []model.Issue{x, y}},
		&model.IssueDetailData{Issue: &x, Links: []model.Link{openLink(4, "x-open"), closedLink(1, "x-done", "x")}})
	m, cmds := model.Update(m, model.StreamEvent{ID: 1, Type: "issue.updated"})
	read := cmds[0].(model.ReadSnapshot)
	m, _ = model.Update(m, model.KeyMsg{Chord: "j"})
	m, _ = model.Update(m, model.ToggleClosedChildrenMsg{UID: "x"})
	if m.SelectedUID != "y" || cursorKey(m) != model.ClosedChildrenKey {
		t.Fatalf("selected %q with the cursor on %q, want Y selected and X's fold row under the cursor", m.SelectedUID, cursorKey(m))
	}
	// X gained an open child, which now sits at the fold row's old index.
	grown := &model.IssueDetailData{Issue: &x, Links: []model.Link{openLink(4, "x-open"), openLink(5, "x-new"), closedLink(1, "x-done", "x")}}
	m, _ = model.Update(m, model.SnapshotLoaded{Request: read.Request, Query: read.Query, Snapshot: model.Snapshot{Cursor: 1, Issues: []model.Issue{x}}, Selected: grown})
	if m.SelectedUID != "x" || cursorKey(m) != model.ClosedChildrenKey {
		t.Fatalf("after the refresh: selected %q, cursor on %q; want X's fold row", m.SelectedUID, cursorKey(m))
	}
}

// A jump made while the detail still shows the Issue before does not record that Issue's row for the selected one: coming back
// with esc, the selected Issue does not land on its own fold row because the cursor stood on the shown Issue's.
func TestAJumpWhileTheNextIssueLoadsRecordsNoRowOfTheIssueShown(t *testing.T) {
	a := model.Issue{UID: "a", ShortID: "aaa1", Title: "A", Status: "open", ProjectName: "work"}
	b := model.Issue{UID: "b", ShortID: "bbb1", Title: "B", Status: "open", ProjectName: "work"}
	kid := model.Issue{UID: "a-open", ShortID: "kid1", Title: "Kid", Status: "open", ProjectName: "work"}
	openLink := func(id int64, child, parent string) model.Link {
		return model.Link{ID: id, Type: "parent", FromIssueUID: child, FromQualifiedID: "work#" + child, FromStatus: "open", ToIssueUID: parent, ToQualifiedID: "work#" + parent}
	}
	m := withDetail(model.Model{Workspace: "/repo", Cols: 160, Focus: model.ColumnList, SelectedUID: "a", Issues: []model.Issue{a, b, kid}},
		&model.IssueDetailData{Issue: &a, Links: []model.Link{openLink(4, "a-open", "a"), closedLink(1, "a-done", "a")}})
	m, _ = model.Update(m, model.KeyMsg{Chord: "j"})
	m, _ = model.Update(m, model.ToggleClosedChildrenMsg{UID: "a"}) // the cursor on A's fold row while B loads
	m, _ = model.Update(m, model.JumpIssueMsg{UID: "a-open"})       // a click on A's open child
	if m.SelectedUID != "a-open" {
		t.Fatalf("the click selected %q", m.SelectedUID)
	}
	m, _ = model.Update(m, model.KeyMsg{Chord: "escape"})
	m, _ = model.Update(m, model.DetailLoaded{UID: "b", Selected: &model.IssueDetailData{Issue: &b, Links: []model.Link{openLink(2, "b-open", "b"), closedLink(3, "b-done", "b")}}})
	if m.SelectedUID != "b" || cursorKey(m) == model.ClosedChildrenKey {
		t.Fatalf("esc came back to %q with the cursor on %q, want B off its fold row", m.SelectedUID, cursorKey(m))
	}
}

func TestNoChildrenWithoutChildLinks(t *testing.T) {
	m := parentDetail(model.Link{ID: 1, Type: "related", FromIssueUID: "parent", ToIssueUID: "new", ToQualifiedID: "work#new1"})
	if got := enterOpens(m, 0); got != "parent" {
		t.Fatalf("enter with no child rows opened %q", got)
	}
}

func TestJKWalkTheChildRowsBeforeTheActivityRows(t *testing.T) {
	m := parentDetail()
	// The 3 children ("new", "old", "gone"), then the 2 comments.
	for _, step := range []struct{ chord, row string }{
		{"j", "2"}, {"j", "1"}, {"j", "c1"}, {"j", "c2"}, {"j", "c2"}, {"k", "c1"}, {"k", "1"}, {"k", "2"}, {"k", "3"}, {"k", "3"}, {"shift+g", "c2"}, {"g", "3"},
		// Events is empty: the cursor rests below the children and j leaves it there.
		{"tab", ""}, {"j", ""},
	} {
		m, _ = model.Update(m, model.KeyMsg{Chord: step.chord})
		if got := cursorKey(m); got != step.row {
			t.Fatalf("after %s: cursor on %q, want %q", step.chord, got, step.row)
		}
	}
}

func TestEnterOnAChildRowJumpsToItAndEscComesBack(t *testing.T) {
	m, _ := clickPress(parentDetail(), "j") // "old", the second child
	m, cmds := model.Update(m, model.KeyMsg{Chord: "enter"})
	if m.SelectedUID != "old" || m.Focus != model.ColumnDetail || !reflect.DeepEqual(cmds, []model.Cmd{model.LoadDetail{Workspace: "/repo", UID: "old"}}) {
		t.Fatalf("enter on a child: selected=%s focus=%v commands=%#v", m.SelectedUID, m.Focus, cmds)
	}
	m, cmds = model.Update(m, model.KeyMsg{Chord: "escape"})
	if m.SelectedUID != "parent" || m.Focus != model.ColumnDetail || !reflect.DeepEqual(cmds, []model.Cmd{model.LoadDetail{Workspace: "/repo", UID: "parent"}}) {
		t.Fatalf("esc: selected=%s focus=%v commands=%#v", m.SelectedUID, m.Focus, cmds)
	}
}

func TestEnterOnAnActivityRowBelowTheChildrenDoesNotJump(t *testing.T) {
	m, cmds := clickPress(parentDetail(), "j", "j", "j", "enter")
	if m.SelectedUID != "parent" || cursorKey(m) != "c1" || len(cmds) != 0 {
		t.Fatalf("selected=%s cursor on %q commands=%#v", m.SelectedUID, cursorKey(m), cmds)
	}
}

func TestTabSwitchLandsOnTheFirstActivityRow(t *testing.T) {
	for _, msg := range []model.Msg{model.ActivityTabMsg{Tab: model.TabComments}} {
		m, _ := model.Update(parentDetail(), msg)
		rows := m.DetailRows()
		if i := m.DetailIndex(); i >= len(rows) || rows[i].Kind == model.RowChild || (i > 0 && rows[i-1].Kind != model.RowChild) {
			t.Fatalf("%T: cursor %d is not on the first Activity row", msg, i)
		}
	}
}

func TestClickOnAnActivityRowCursorsPastTheChildren(t *testing.T) {
	m, _ := model.Update(parentDetail(), model.DetailItemMsg{Tab: model.TabComments, Key: "c2"})
	if cursorKey(m) != "c2" {
		t.Fatalf("cursor on %q, want c2", cursorKey(m))
	}
}

func TestChildRowsFollowLiveRefreshes(t *testing.T) {
	m := parentDetail()
	m, cmds := model.Update(m, model.StreamEvent{ID: 1, Type: "issue.updated"})
	refresh := cmds[0].(model.ReadSnapshot)
	// "gone" is removed, "fresh" is added and "new" changed its title.
	parent := model.Issue{UID: "parent", ProjectName: "work"}
	snapshot := model.Snapshot{Cursor: 1,
		Issues: []model.Issue{
			parent,
			{UID: "fresh", ShortID: "fre1", Title: "Fresh", Status: "open", ProjectName: "work", UpdatedAt: ago(0)},
			{UID: "new", ShortID: "new1", Title: "Renamed", Status: "open", ProjectName: "work", UpdatedAt: ago(1)},
		},
	}
	selected := &model.IssueDetailData{Issue: &parent, Links: []model.Link{childLink(2, "fresh"), childLink(3, "new")}, Comments: []model.Comment{{UID: "c1"}, {UID: "c2"}}}
	m = cursorAt(m, 4) // on the last of the 2 comments, past all 3 children
	m, _ = model.Update(m, model.SnapshotLoaded{Request: refresh.Request, Query: refresh.Query, Snapshot: snapshot, Selected: selected})
	for index, want := range []string{"fresh", "new"} {
		if got := enterOpens(m, index); got != want {
			t.Errorf("enter on child row %d opened %q, want %q", index, got, want)
		}
	}
	if cursorKey(m) != "c2" {
		t.Errorf("cursor left its comment: on %q", cursorKey(m))
	}
}

func TestCursorStaysOnItsChildWhenARefreshReordersTheChildren(t *testing.T) {
	m := parentDetail()
	m, cmds := model.Update(m, model.StreamEvent{ID: 1, Type: "issue.updated"})
	refresh := cmds[0].(model.ReadSnapshot)
	parent := model.Issue{UID: "parent", ProjectName: "work"}
	// "old", under the cursor, was edited and moves above "new".
	snapshot := model.Snapshot{Cursor: 1,
		Issues: []model.Issue{
			parent,
			{UID: "old", ShortID: "old1", Title: "Older", Status: "open", ProjectName: "work", UpdatedAt: ago(0)},
			{UID: "new", ShortID: "new1", Title: "Newer", Status: "open", ProjectName: "work", UpdatedAt: ago(1)},
		},
	}
	selected := &model.IssueDetailData{Issue: &parent, Links: []model.Link{childLink(1, "gone"), childLink(2, "old"), childLink(3, "new")}}
	m = cursorAt(m, 1) // "old"
	m, _ = model.Update(m, model.SnapshotLoaded{Request: refresh.Request, Query: refresh.Query, Snapshot: snapshot, Selected: selected})
	if got := enterOpens(m, m.DetailIndex()); got != "old" {
		t.Fatalf("enter after the refresh opened %q, want old", got)
	}
}

func TestCursorStaysOnItsCommentWhenARefreshAddsOneAbove(t *testing.T) {
	m := cursorAt(parentDetail(), 4) // "c2"
	m, cmds := model.Update(m, model.StreamEvent{ID: 1, Type: "issue.updated"})
	refresh := cmds[0].(model.ReadSnapshot)
	parent := model.Issue{UID: "parent", ProjectName: "work"}
	selected := &model.IssueDetailData{Issue: &parent, Links: []model.Link{childLink(3, "new")}, Comments: []model.Comment{{UID: "c0"}, {UID: "c1"}, {UID: "c2"}}}
	snapshot := model.Snapshot{Cursor: 1, Issues: []model.Issue{parent, {UID: "new", ShortID: "new1", Title: "Newer", Status: "open", ProjectName: "work"}}}
	m, _ = model.Update(m, model.SnapshotLoaded{Request: refresh.Request, Query: refresh.Query, Snapshot: snapshot, Selected: selected})
	if cursorKey(m) != "c2" {
		t.Fatalf("cursor on %q after the refresh, want c2", cursorKey(m))
	}
}
