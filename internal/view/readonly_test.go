package view_test

import (
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

func TestAReadOnlyConnectionIsMarkedAndDisablesTheMenuRowsThatWrite(t *testing.T) {
	m := apply(model.Model{},
		model.Start{Workspace: "/repo"},
		model.ResizeMsg{Cols: 160},
		model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}}, snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{alpha}}}},
	)
	if markedReadOnly(render(t, m)) {
		t.Fatal("a writable connection is marked read-only")
	}
	m.ReadOnly = true
	nodes := render(t, m)
	if !markedReadOnly(nodes) {
		t.Error("no Read-only mark in the top bar")
	}
	for _, row := range menuOf(t, nodes, view.IssueID(alpha.UID)) {
		reads := row.Label == "Open" || strings.HasPrefix(row.Label, "Agents")
		if reads != (row.Disabled == "") || !reads && row.Disabled != model.ReadOnlyRefusal {
			t.Errorf("row %q: disabled %q", row.Label, row.Disabled)
		}
	}
}

func markedReadOnly(nodes shown) bool {
	for id := range nodes {
		if strings.HasSuffix(id, ".readonly") {
			return true
		}
	}
	return false
}

func TestTheBoardsMoveRowsAndTheAttachmentMenuAreDisabledOnAReadOnlyConnection(t *testing.T) {
	m := apply(model.Model{},
		model.Start{Workspace: "/repo"},
		model.ResizeMsg{Cols: 160},
		model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}}, snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{alpha}}}},
		model.KeyMsg{Chord: "b"},
	)
	m.ReadOnly = true
	moves := 0
	for _, row := range menuOf(t, render(t, m), "main.columns.list.board.lane0.cards."+alpha.UID) {
		if strings.HasPrefix(row.Label, "Move to ") {
			moves++
			if row.Disabled != model.ReadOnlyRefusal {
				t.Errorf("row %q: disabled %q", row.Label, row.Disabled)
			}
		}
	}
	if moves == 0 {
		t.Fatal("the card's menu has no Move to row")
	}
}
