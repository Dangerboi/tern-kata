package data

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// Asked for descendants, a real daemon's read holds the children the view leaves out, in any Project, beside the Collection's
// own Issues, and each parent Link once, so the child counts are not doubled.
func TestSnapshotReadHoldsDescendantsOnce(t *testing.T) {
	kata := startKata(t, "0.28.0")
	gateway := newGateway(t, newLocator(kata.target()))
	workspace, app := project(t, gateway, "app")
	_, lib := project(t, gateway, "lib")
	create := func(p model.Project, title, parent string) string {
		created := as[model.IssueCreated](t, run(t, gateway, model.CreateIssueCmd{Workspace: workspace, Actor: "tester", ProjectID: p.ID, Title: title, ParentUID: parent}))
		if created.Err != nil {
			t.Fatal(created.Err)
		}
		return created.UID
	}
	epic := create(app, "epic", "")
	away := create(lib, "open child in another Project", epic)
	done := create(app, "closed child", epic)
	deep := create(lib, "grandchild in the other Project", away)
	if closed := as[model.CloseResultMsg](t, run(t, gateway, model.CloseIssueCmd{Workspace: workspace, UID: done, ProjectID: app.ID, Actor: "tester", Quick: true, Key: "k-done"})); closed.Err != nil {
		t.Fatal(closed.Err)
	}

	collection := model.ProjectCollection(app.UID, app.Name)
	for _, tt := range []struct {
		name           string
		asks           bool
		words          string
		members, below []string
	}{
		{"not asked", false, "", []string{epic, done}, nil},
		{"asked", true, "", []string{epic, done}, []string{away, deep}},
		{"asked with words", true, "epic", []string{epic}, []string{away, done, deep}},
	} {
		query := model.CollectionQuery(collection, model.Filters{Search: tt.words})
		query.IncludeDescendants = tt.asks
		loaded := as[model.SnapshotLoaded](t, run(t, gateway, model.ReadSnapshot{Workspace: workspace, Query: query, Request: 1}))
		uids := func(issues []model.Issue) map[string]bool {
			got := map[string]bool{}
			for _, issue := range issues {
				got[issue.UID] = true
			}
			return got
		}
		for list, want := range map[string][]string{"members": tt.members, "below": tt.below} {
			issues := loaded.Snapshot.Issues
			if list == "below" {
				issues = loaded.Snapshot.Below
			}
			got := uids(issues)
			for _, uid := range want {
				if !got[uid] {
					t.Errorf("%s: %s lack %s", tt.name, list, uid)
				}
			}
			if len(got) != len(want) {
				t.Errorf("%s: %d %s, want %d", tt.name, len(got), list, len(want))
			}
		}
		if got := model.CountChildren(loaded.Snapshot.Links, epic); got != (model.ChildCounts{Open: 1, Total: 2}) {
			t.Errorf("%s: the epic counts %+v", tt.name, got)
		}
		// The grandchild's Link has no end in the Collection, so it comes only with the descendants.
		var want model.ChildCounts
		if tt.asks {
			want = model.ChildCounts{Open: 1, Total: 1}
		}
		if got := model.CountChildren(loaded.Snapshot.Links, away); got != want {
			t.Errorf("%s: the other Project's child counts %+v", tt.name, got)
		}
	}
}

// A Collection kept in the Pane moves the Issues it does not list aside instead of dropping them, so they can nest.
func TestKeptCollectionsHoldTheirIssuesChildren(t *testing.T) {
	kata := startKata(t, "0.28.0")
	gateway := newGateway(t, newLocator(kata.target()))
	workspace, app := project(t, gateway, "app")
	create := func(title, deadline, parent string) string {
		created := as[model.IssueCreated](t, run(t, gateway, model.CreateIssueCmd{Workspace: workspace, Actor: "tester", ProjectID: app.ID, Title: title, DeadlineOn: deadline, ParentUID: parent}))
		if created.Err != nil {
			t.Fatal(created.Err)
		}
		return created.UID
	}
	epic := create("epic", "2030-01-01", "")
	kid := create("child without a deadline", "", epic)

	collection, ok := model.FixedCollectionNamed("deadlines")
	if !ok {
		t.Fatal("no deadlines Collection")
	}
	query := model.CollectionQuery(collection, model.Filters{})
	query.IncludeDescendants = true
	s := as[model.SnapshotLoaded](t, run(t, gateway, model.ReadSnapshot{Workspace: workspace, Query: query, Request: 1})).Snapshot
	if len(s.Issues) != 1 || s.Issues[0].UID != epic || len(s.Below) != 1 || s.Below[0].UID != kid {
		t.Fatalf("members %+v below %+v", s.Issues, s.Below)
	}
	if got := model.CountChildren(s.Links, epic); got != (model.ChildCounts{Open: 1, Total: 1}) {
		t.Errorf("the epic counts %+v", got)
	}
}
