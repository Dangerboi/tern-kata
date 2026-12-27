package view_test

import (
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

func prIssue(uid, status string, metadata map[string]any) model.Issue {
	return model.Issue{UID: uid, ShortID: uid, Title: "T " + uid, Status: status, ProjectName: "work", Metadata: metadata}
}

func TestDetailShowsThePRAndLinksOnlyAWebURL(t *testing.T) {
	facts := view.DetailContentID + ".properties.facts.right.pr"
	shownFor := func(status string, metadata map[string]any) shown {
		issue := prIssue("alpha", status, metadata)
		return render(t, apply(browsing(), snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{issue}}}}, detailOf(issue)))
	}
	span := func(nodes shown, id string) map[string]any {
		spans, _ := nodes[id].P["spans"].([]any)
		if len(spans) != 1 {
			t.Fatalf("%s spans = %v", id, spans)
		}
		return spans[0].(map[string]any)
	}

	nodes := shownFor("closed", map[string]any{model.WorkPRURLKey: "https://example.com/pr/1", model.WorkPRStateKey: "open"})
	if got := nodes[facts+".v.state"]; text(got) != "open" || got.P["tone"] != "warning" {
		t.Errorf("state badge = %q %v, want a warning open", text(got), got.P["tone"])
	}
	if got := span(nodes, facts+".v.url"); got["href"] != "https://example.com/pr/1" || got["t"] != "example.com/pr/1" || got["s"] != "accent link" {
		t.Errorf("URL span = %v", got)
	}

	nodes = shownFor("open", map[string]any{model.WorkPRStateKey: "open"})
	if got := nodes[facts+".v"]; text(got) != "open" || got.P["tone"] == "warning" {
		t.Errorf("state of an open Issue = %q %v, want no warning", text(got), got.P["tone"])
	}

	nodes = shownFor("open", map[string]any{model.WorkPRURLKey: "javascript:alert(1)"})
	if got := span(nodes, facts+".v"); got["href"] != nil || got["t"] != "javascript:alert(1)" || got["s"] != "muted" {
		t.Errorf("unsafe URL span = %v, want muted text without a link", got)
	}

	if _, ok := shownFor("closed", nil)[facts]; ok {
		t.Error("a PR fact without either key")
	}
}

func TestRowsAndCardsFlagOnlyAClosedIssueWithAnOpenPR(t *testing.T) {
	open := map[string]any{model.WorkPRStateKey: "open"}
	issues := []model.Issue{
		prIssue("late", "closed", open),
		prIssue("landed", "closed", map[string]any{model.WorkPRStateKey: "merged"}),
		prIssue("live", "open", open),
	}
	loaded := []model.Msg{model.Start{Workspace: "/repo"}, model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}},
		snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: issues}}}}
	for _, cols := range []int{160, 47} {
		nodes := render(t, apply(model.Model{}, append(loaded, model.ResizeMsg{Cols: cols, Rows: 42})...))
		for _, issue := range issues {
			id := view.IssueID(issue.UID)
			words := ""
			if cols == 47 {
				words = text(nodes[id+".title"])
			} else {
				words = text(nodes[id])
			}
			if got := strings.Contains(words, model.OpenPRWords); got != (issue.UID == "late") {
				t.Errorf("%d cols: row of %s = %q", cols, issue.UID, words)
			}
		}
	}

	nodes := render(t, apply(model.Model{}, append(loaded, model.ResizeMsg{Cols: 160}, model.KeyMsg{Chord: "b"})...))
	flagged := map[string]string{}
	for _, issue := range issues {
		for id, node := range nodes {
			if strings.HasSuffix(id, ".cards."+issue.UID+".pr") {
				flagged[issue.UID] = text(node)
			}
		}
	}
	if len(flagged) != 1 || flagged["late"] != model.OpenPRWords {
		t.Errorf("card flags = %v, want only late", flagged)
	}
}
