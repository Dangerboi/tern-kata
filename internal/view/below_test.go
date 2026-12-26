package view_test

import (
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

func TestAChildFromAnotherProjectIsNamedByProject(t *testing.T) {
	snapshot := model.Snapshot{
		Issues: []model.Issue{{UID: "epic", ShortID: "epcc", Title: "Epic", Status: "open", ProjectID: 1, ProjectName: "work"}},
		Below: []model.Issue{
			{UID: "away", ShortID: "awww", Title: "Away", Status: "open", ProjectID: 2, ProjectName: "lib"},
			{UID: "home", ShortID: "hmmm", Title: "Home", Status: "open", ProjectID: 1, ProjectName: "work"},
		},
		Links: []model.Link{
			{Type: "parent", FromIssueUID: "away", ToIssueUID: "epic"},
			{Type: "parent", FromIssueUID: "home", ToIssueUID: "epic"},
		},
	}
	m := apply(model.Model{},
		model.Start{Workspace: "/repo"},
		model.ResizeMsg{Cols: 160},
		model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}, Daemon: model.Daemon{Version: "0.28.0"}},
		snap{model.SnapshotLoaded{Snapshot: snapshot}},
		model.KeyMsg{Chord: "space"},
	)
	nodes := render(t, m)
	if away := text(nodes[view.IssueID("away")]); !strings.Contains(away, "lib#awww") {
		t.Errorf("the other Project's child reads %q", away)
	}
	if home := text(nodes[view.IssueID("home")]); !strings.Contains(home, "hmmm") || strings.Contains(home, "#") {
		t.Errorf("the same Project's child reads %q", home)
	}
}
