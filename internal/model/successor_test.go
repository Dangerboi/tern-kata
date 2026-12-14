package model_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// A close's successor in another Project opens there, as a Parent in another Project does: the Pane switches to that Project.
func TestAClickOnASuccessorInAnotherProjectOpensItThere(t *testing.T) {
	reason := "superseded"
	closed := model.Issue{UID: "old", ShortID: "ab12", ProjectName: "work", Status: "closed", ClosedReason: &reason}
	m := model.Model{
		Workspace:   "/repo",
		Cols:        160,
		Collection:  model.Collection{View: "project", ProjectUID: "work-uid", Title: "work"},
		SelectedUID: "old",
		Issues:      []model.Issue{closed},
		Snapshot: model.Snapshot{Catalog: []model.CatalogProject{
			{Project: model.Project{ID: 1, UID: "work-uid", Name: "work"}},
			{Project: model.Project{ID: 2, UID: "other-uid", Name: "other"}},
		}},
	}
	m = withDetail(m, &model.IssueDetailData{Issue: &closed, Successor: &model.Successor{
		RelationshipRef: model.RelationshipRef{UID: "new", QualifiedID: "other#cd34", Status: "open"}, Title: "Replacement",
	}})
	m, _ = model.Update(m, model.JumpIssueMsg{UID: "new"})
	if m.Collection.ProjectUID != "other-uid" {
		t.Fatalf("after the click the Pane shows Collection %+v, want Project other", m.Collection)
	}
}
