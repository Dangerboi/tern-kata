package model_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestClosingTheLastOpenChildRaisesAToastThatOpensTheParent(t *testing.T) {
	m := model.Model{CloseForm: model.CloseFormState{Open: true, Saving: true, UID: "child"}}
	ready := &model.ParentReady{UID: "p", QualifiedID: "work#ab12", Title: "Ship it"}
	m, cmds := model.Update(m, model.CloseResultMsg{UID: "child", Record: model.WriteRecord{ParentReady: ready}})
	if m.Toast == nil || m.Toast.Text != "work#ab12 Ship it has no open children left." || m.Toast.Label != "Open" || m.Toast.Ref != "work/ab12" {
		t.Fatalf("toast = %+v", m.Toast)
	}
	if _, ok := agentCmd[model.WaitToast](cmds); !ok {
		t.Fatalf("cmds %#v hold no WaitToast", cmds)
	}
}

func TestClosingAChildWhoseParentStaysBusyRaisesNoToast(t *testing.T) {
	m := model.Model{CloseForm: model.CloseFormState{Open: true, Saving: true, UID: "child"}}
	m, _ = model.Update(m, model.CloseResultMsg{UID: "child"})
	if m.Toast != nil {
		t.Fatalf("toast = %+v", m.Toast)
	}
}

// The parent of the last open child may live in another Project: the toast names it with its Project, and its button opens it
// there, not in the Project the Pane shows.
func TestTheToastOfAParentInAnotherProjectNamesItAndOpensItThere(t *testing.T) {
	m := model.Model{
		Workspace:  "/repo",
		Collection: model.Collection{View: "project", ProjectUID: "work-uid", Title: "work"},
		Snapshot: model.Snapshot{Catalog: []model.CatalogProject{
			{Project: model.Project{ID: 1, UID: "work-uid", Name: "work"}},
			{Project: model.Project{ID: 2, UID: "other-uid", Name: "other"}},
		}},
		CloseForm: model.CloseFormState{Open: true, Saving: true, UID: "child"},
	}
	ready := &model.ParentReady{UID: "p", QualifiedID: "other#cd34", Title: "Ship it"}
	m, _ = model.Update(m, model.CloseResultMsg{UID: "child", Record: model.WriteRecord{ParentReady: ready}})
	if m.Toast == nil || m.Toast.Text != "other#cd34 Ship it has no open children left." || m.Toast.Ref != "other/cd34" {
		t.Fatalf("toast = %+v, want the parent named with its Project", m.Toast)
	}
	_, cmds := model.Update(m, model.ToastPressMsg{Seq: m.Toast.Seq})
	if open, ok := agentCmd[model.OpenIssue](cmds); !ok || open.ProjectID != 2 || open.Ref != "other/cd34" {
		t.Fatalf("pressing the toast sent %#v, want the parent opened in Project 2", cmds)
	}
}
