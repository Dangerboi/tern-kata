package model_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// A Pane started on the Board or the Inbox opens there once its Project loads, and only then: a later load (a reconnect)
// leaves the Pane where the person has moved it. Without a Project the Board cannot open and the Pane stays on the Issues.
func TestStartPageOpensOnceTheProjectLoads(t *testing.T) {
	project := model.Project{ID: 7, UID: "p", Name: "work"}
	start := func(page string, loaded model.Project) model.Model {
		t.Helper()
		m, _ := model.Update(model.Model{}, model.Start{Workspace: "/repo", Page: page})
		m, _ = model.Update(m, model.ResizeMsg{Cols: 160})
		m, _ = model.Update(m, model.ProjectLoaded{Project: loaded})
		return m
	}

	m := start(model.StartBoard, project)
	if !m.OnBoard() {
		t.Fatalf("started on the Board: Page = %v", m.Page)
	}
	m, _ = model.Update(m, model.KeyMsg{Chord: "1"})
	m, _ = model.Update(m, model.ProjectLoaded{Project: project})
	if m.OnBoard() {
		t.Fatal("a second Project load went back to the Board")
	}

	if m := start(model.StartInbox, project); m.Collection != model.InboxCollection() || !m.Bound {
		t.Fatalf("started on the Inbox: Collection = %+v, Bound = %v", m.Collection, m.Bound)
	}
	if m := start(model.StartBoard, model.Project{}); m.OnBoard() {
		t.Fatal("the Board opened with no Project")
	}
	if m := start("", project); m.OnBoard() || m.Collection != model.ProjectCollection("p", "work") {
		t.Fatalf("no start page: Page = %v, Collection = %+v", m.Page, m.Collection)
	}
}
