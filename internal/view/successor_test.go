package view_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

func closedAs(reason string, successor *model.Successor) model.Model {
	issue := alpha
	issue.Status, issue.ClosedReason = "closed", &reason
	return apply(model.Model{},
		model.Start{Workspace: "/repo"},
		model.ResizeMsg{Cols: 160},
		model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}}, snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{issue}}}},
		model.DetailLoaded{UID: issue.UID, Selected: &model.IssueDetailData{Issue: &issue, Successor: successor}},
	)
}

func TestAClosedIssueNamesTheIssueItsCloseReplacesItWith(t *testing.T) {
	target := &model.Successor{RelationshipRef: model.RelationshipRef{UID: "bbb", QualifiedID: "work#bbbb", Status: "open"}, Title: "Target"}
	other := &model.Successor{RelationshipRef: model.RelationshipRef{UID: "ccc", QualifiedID: "elsewhere#cccc", Status: "closed"}, Title: "Far away"}
	for _, tt := range []struct {
		reason    string
		successor *model.Successor
		key, want string
	}{
		{"duplicate", target, "duplicate-of", "#bbbb Target"},
		{"superseded", other, "superseded-by", "elsewhere#cccc Far away"},
	} {
		t.Run(tt.reason, func(t *testing.T) {
			nodes := render(t, closedAs(tt.reason, tt.successor))
			fact := nodes[view.DetailContentID+".properties.facts.right."+tt.key+".v"]
			if got := text(fact); got != tt.want {
				t.Errorf("%s fact = %q, want %q", tt.key, got, tt.want)
			}
			if click := fact.P["actions"].(map[string]any)["click"]; click != view.JumpClick(tt.successor.UID) {
				t.Errorf("%s fact clicks %v, want the jump to %s", tt.key, click, tt.successor.UID)
			}
		})
	}
	nodes := render(t, closedAs("duplicate", nil))
	if ids := nodes.under(view.DetailContentID + ".properties.facts.right.duplicate-of"); len(ids) != 0 {
		t.Errorf("a close kata named no successor for still shows one: %v", ids)
	}
}
