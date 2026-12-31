package view_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern/sdk/go/tern"
)

// testNow is the time relative "updated" cells are measured from.
var testNow = time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)

// shown is every node of a rendered view by the id Tern derives from keys.
// Each WireNode keeps its props (P) and ordered children (C).
type shown map[string]tern.WireNode

// render runs view.Render on m. It goes through the SDK's reconciler, so ids
// are the ones Tern sees and a duplicate sibling key fails the test.
func render(t testing.TB, m model.Model) shown {
	t.Helper()
	ops, err := tern.NewReconciler("test").Diff(view.Render(m, testNow))
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	nodes := shown{}
	for _, op := range ops {
		if op[0] == "add" {
			nodes.add(op[4].(tern.WireNode))
		}
	}
	return nodes
}

func (s shown) add(n tern.WireNode) {
	s[n.ID] = n
	for _, child := range n.C {
		s.add(child)
	}
}

// under lists, sorted, the ids of id and everything below it.
func (s shown) under(id string) []string {
	var ids []string
	for other := range s {
		if other == id || strings.HasPrefix(other, id+".") {
			ids = append(ids, other)
		}
	}
	slices.Sort(ids)
	return ids
}

// sameIDs reports each id below root that one rendering has and the other lacks.
func sameIDs(t testing.TB, root string, want, got shown) {
	t.Helper()
	for _, id := range want.under(root) {
		if _, ok := got[id]; !ok {
			t.Errorf("%s is gone", id)
		}
	}
	for _, id := range got.under(root) {
		if _, ok := want[id]; !ok {
			t.Errorf("%s is new", id)
		}
	}
}

// text is what a node shows: its text, or its label or spans joined.
func text(n tern.WireNode) string {
	var b strings.Builder
	for _, prop := range []string{"text", "label", "spans", "value"} {
		switch v := n.P[prop].(type) {
		case string:
			b.WriteString(v)
		case []any:
			for _, span := range v {
				b.WriteString(span.(map[string]any)["t"].(string))
			}
		}
	}
	return b.String()
}

// apply feeds msgs through model.Update, the way the app does.
func apply(m model.Model, msgs ...model.Msg) model.Model {
	for _, msg := range msgs {
		m, _ = step(m, msg)
	}
	return m
}

var (
	alpha = model.Issue{UID: "alpha", ShortID: "aaaa", Title: "Alpha", Status: "open", ProjectName: "work"}
	beta  = model.Issue{UID: "beta", ShortID: "bbbb", Title: "Beta", Status: "open", ProjectName: "work"}
)

func detailOf(issue model.Issue) model.Msg {
	return model.DetailLoaded{UID: issue.UID, Selected: &model.IssueDetailData{Issue: &issue}}
}

// browsing is a wide Pane on a Project of alpha and beta, alpha's detail loaded.
func browsing() model.Model {
	return apply(model.Model{},
		model.Start{Workspace: "/repo"},
		model.ResizeMsg{Cols: 160},
		model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}}, snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{alpha, beta}}}},
		detailOf(alpha),
	)
}

func TestFirstLoadShowsFullPaneMessage(t *testing.T) {
	nodes := render(t, apply(model.Model{}, model.Start{Workspace: "/repo"}, model.ResizeMsg{Cols: 160}))
	if _, ok := nodes["main.loading"]; !ok || len(nodes.under("main.columns")) != 0 {
		t.Fatalf("first load: %v", nodes.under("main"))
	}
}

func TestSwitchingCollectionKeepsListOnScreen(t *testing.T) {
	m := browsing()
	idle := render(t, m)
	allOpen := m.Collections[4]

	m = apply(m, model.CollectionSelected{Collection: allOpen})
	loading := render(t, m)
	if _, ok := loading["main.loading"]; ok {
		t.Fatal("full-Pane loading message replaced the columns")
	}
	sameIDs(t, "main.columns", idle, loading)
	if heading := text(loading["main.topbar.left.heading"]); !strings.HasPrefix(heading, allOpen.Title) || heading == allOpen.Title {
		t.Errorf("top bar title shows no loading marker: %q", heading)
	}

	m = apply(m, snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{alpha}}}})
	loaded := render(t, m)
	if _, ok := loaded[view.IssueID(alpha.UID)]; !ok {
		t.Errorf("alpha's row changed id across loading: %v", loaded.under(view.IssueListID))
	}
	if heading := text(loaded["main.topbar.left.heading"]); heading != allOpen.Title {
		t.Errorf("top bar title keeps the loading marker: %q", heading)
	}
}

func TestSwitchingIssueReplacesDetailInPlace(t *testing.T) {
	m := browsing()
	idle := render(t, m)

	m = apply(m, model.SelectMsg{UID: beta.UID})
	loading := render(t, m)
	sameIDs(t, view.DetailID, idle, loading)
	title := text(loading[view.DetailContentID+".heading.title"])
	if !strings.Contains(title, alpha.Title) || title == text(idle[view.DetailContentID+".heading.title"]) {
		t.Errorf("detail heading keeps the previous Issue with a loading marker: %q", title)
	}

	m = apply(m, detailOf(beta))
	loaded := render(t, m)
	sameIDs(t, view.DetailID, idle, loaded)
	if title := text(loaded[view.DetailContentID+".heading.title"]); !strings.Contains(title, beta.Title) || strings.Contains(title, alpha.Title) {
		t.Errorf("detail did not switch to the new Issue: %q", title)
	}
}

func TestStaleNoticeStaysWhileACollectionLoads(t *testing.T) {
	m := browsing()
	m = apply(m, model.StreamDropped{Generation: m.StreamGeneration, Err: errors.New("kata server not responding")})
	idle := render(t, m)
	loading := render(t, apply(m, model.CollectionSelected{Collection: m.Collections[4]}))
	if _, ok := idle["main.stale"]; !ok {
		t.Fatalf("fixture: no stale notice: %v", idle.under("main"))
	}
	// The Crunch button belongs to a Project's list, so it leaves with the Project.
	delete(idle, "main.filters.crunch")
	sameIDs(t, "main", idle, loading)
}

func TestTopBarIsOneRowWithTheFactsRightAligned(t *testing.T) {
	m := apply(browsing(), model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}, Daemon: model.Daemon{Kind: model.DaemonLocal, Version: "v0.18.0"}}, snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{alpha, beta}}}})
	nodes := render(t, m)
	var got []string
	for _, id := range []string{"main.topbar.left.heading", "main.topbar.right.facts.fact0", "main.topbar.right.facts.fact1", "main.topbar.right.menu"} {
		got = append(got, text(nodes[id]))
	}
	want := []string{"work", "local", " · kata v0.18.0", "Menu"}
	if !slices.Equal(got, want) {
		t.Fatalf("top bar %q, want %q", got, want)
	}
	if _, ok := nodes["main.topbar.counts"]; ok {
		t.Error("the counts are in the top bar")
	}
	if got := text(nodes["main.filters.counts"]); got != "2 open · 0 closed" {
		t.Errorf("counts %q, want them in the context line", got)
	}
	if _, ok := nodes["main.filters.status"]; ok {
		t.Error("filter chip shown with no filter on")
	}
}

func TestContextLineShowsFilterChipsWhenFiltered(t *testing.T) {
	m := browsing()
	if _, ok := render(t, m)["main.filters.icon"]; ok {
		t.Fatal("filter icon shown with no filter on")
	}
	m = apply(m, model.KeyMsg{Chord: "s"})
	nodes := render(t, m)
	if got := text(nodes["main.filters.status"]); got != "Status open" {
		t.Errorf("status chip %q, want Status open", got)
	}
	if got := text(nodes["main.topbar.left.heading"]); strings.Contains(got, "tatus") {
		t.Errorf("title carries the filters: %q", got)
	}
	m.Filters.Relationship = "blocked_by"
	if got := text(render(t, m)["main.filters.relationship"]); got != "Relationship Blocked by" {
		t.Errorf("relationship chip %q, want the Filter card's words", got)
	}
	if _, ok := nodes["main.topbar.filters"]; ok {
		t.Error("filter line is inside the one-row top bar")
	}
}

func TestTopBarShowsTheTimeZoneNote(t *testing.T) {
	m := apply(browsing(), model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}}, snap{model.SnapshotLoaded{LocalDate: "2026-10-12", TimeZone: "UTC", TimeZoneNote: "time zone unknown, using UTC"}})
	nodes := render(t, m)
	if got := text(nodes["main.topbar.right.facts.zone-note"]); got != "time zone unknown, using UTC" {
		t.Fatalf("zone note %q", got)
	}
	if _, ok := render(t, browsing())["main.topbar.right.facts.zone-note"]; ok {
		t.Error("zone note shown with none set")
	}
}

// The filter note draws its label muted and its value plain from separate fields: "Saved view" then the view's name, and
// "Default filter" as one label where that is the whole note.
func TestFilterNoteDrawsLabelMutedAndValuePlain(t *testing.T) {
	m := browsing()
	m.ActiveView = model.ActiveView{Name: "openbugs", Base: m.Collection, Filters: m.Filters}
	got := spansOf(render(t, m)["main.filters.note"].P)
	if want := [][2]string{{"Saved view", "muted"}, {" openbugs", ""}}; !slices.Equal(got, want) {
		t.Errorf("saved view note spans = %q, want %q", got, want)
	}
	m = browsing()
	m.Filters = model.Filters{Owner: "me"}
	m.DefaultFilters = m.Filters
	got = spansOf(render(t, m)["main.filters.note"].P)
	if want := [][2]string{{"Default filter", "muted"}}; !slices.Equal(got, want) {
		t.Errorf("default note spans = %q, want %q", got, want)
	}
}
