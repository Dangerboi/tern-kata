package view_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern-sdk/go/tern"
)

// drawnRows are the Issue rows of the list in the order they are drawn.
func drawnRows(nodes shown) []tern.WireNode {
	var rows []tern.WireNode
	for _, n := range nodes[view.IssueListID].C {
		if !strings.Contains(n.ID, ".group.") {
			rows = append(rows, n)
		}
	}
	return rows
}

// striped is which drawn rows carry the shade role, top to bottom.
func striped(nodes shown) []bool {
	var out []bool
	for _, row := range drawnRows(nodes) {
		role, _ := row.P["role"].(string)
		out = append(out, strings.Contains(role, view.StripeRole))
	}
	return out
}

func alternates(t testing.TB, nodes shown, rows int) {
	t.Helper()
	got := striped(nodes)
	if len(got) != rows {
		t.Fatalf("%d rows drawn, want %d", len(got), rows)
	}
	for i, shaded := range got {
		if shaded != (i%2 == 1) {
			t.Errorf("row %d shaded = %v, want alternating from an unshaded first row: %v", i, shaded, got)
			return
		}
	}
}

func stripedProject() model.Model {
	issues := []model.Issue{
		{UID: "p", ShortID: "pppp", Title: "Parent", Status: "open", ProjectName: "work", Labels: []string{"label-in-row"}},
		{UID: "c1", ShortID: "cc01", Title: "Child one", Status: "open", ProjectName: "work"},
		{UID: "c2", ShortID: "cc02", Title: "Child two", Status: "open", ProjectName: "work"},
		{UID: "x", ShortID: "xxxx", Title: "Open", Status: "open", ProjectName: "work"},
		{UID: "y", ShortID: "yyyy", Title: "Closed", Status: "closed", ProjectName: "work"},
		{UID: "z", ShortID: "zzzz", Title: "Last", Status: "open", ProjectName: "work"},
	}
	links := []model.Link{
		{ID: 1, Type: "parent", FromIssueUID: "c1", FromQualifiedID: "work#cc01", ToIssueUID: "p", ToQualifiedID: "work#pppp"},
		{ID: 2, Type: "parent", FromIssueUID: "c2", FromQualifiedID: "work#cc02", ToIssueUID: "p", ToQualifiedID: "work#pppp"},
	}
	return apply(model.Model{},
		model.Start{Workspace: "/repo"},
		model.ResizeMsg{Cols: 160},
		model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}}, snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: issues, Links: links}}},
	)
}

func TestEveryOtherDrawnRowIsShadedAndStaysSoAfterFoldAndFilter(t *testing.T) {
	m := stripedProject()
	nodes := render(t, m)
	rows := drawnRows(nodes)
	alternates(t, nodes, len(rows))
	if len(rows) < 4 {
		t.Fatalf("fixture: %d rows drawn", len(rows))
	}

	m = apply(m, model.KeyMsg{Chord: "space"}) // unfold the selected parent
	unfolded := render(t, m)
	if got := len(drawnRows(unfolded)); got != len(rows)+2 {
		t.Fatalf("fixture: unfolding left %d rows, want %d", got, len(rows)+2)
	}
	alternates(t, unfolded, len(rows)+2)

	m, cmds := model.Update(m, model.KeyMsg{Chord: "s"}) // status=open: the closed Issue goes
	refresh := cmds[0].(model.ReadSnapshot)
	var open []model.Issue
	for _, issue := range m.Issues {
		if issue.Status == "open" {
			open = append(open, issue)
		}
	}
	m = apply(m, model.SnapshotLoaded{Request: refresh.Request, Query: refresh.Query, Snapshot: model.Snapshot{Issues: open, Links: m.Snapshot.Links}})
	filtered := render(t, m)
	if got := len(drawnRows(filtered)); got != len(rows)+1 {
		t.Fatalf("fixture: the filter left %d rows, want %d", got, len(rows)+1)
	}
	alternates(t, filtered, len(rows)+1)
}

func TestHeaderIsNotShadedAndRowsShowNoLabels(t *testing.T) {
	m := stripedProject()
	nodes := render(t, m)
	if role, _ := nodes["main.columns.list.header"].P["role"].(string); strings.Contains(role, view.StripeRole) {
		t.Errorf("header carries role %v", role)
	}
	for _, row := range drawnRows(nodes) {
		if strings.Contains(text(row), "label-in-row") {
			t.Errorf("row shows a label: %q", text(row))
		}
	}
}

func TestListMarksOnlyTheSelectedIssueRow(t *testing.T) {
	m := stripedProject()
	nodes := render(t, m)
	list := nodes[view.IssueListID]
	want := view.IssueID(m.SelectedUID)
	if got, _ := list.P["selected"].(string); got != want {
		t.Errorf("list selected = %q, want %q", got, want)
	}
}

// declarations returns the property values the sheet sets for exactly this selector, whatever the spacing and order of its rules.
func declarations(css, selector string) map[string]string {
	got := map[string]string{}
	for _, rule := range strings.Split(css, "}") {
		sel, body, ok := strings.Cut(rule, "{")
		if !ok || strings.TrimSpace(sel) != selector {
			continue
		}
		for _, decl := range strings.Split(body, ";") {
			if prop, value, ok := strings.Cut(decl, ":"); ok {
				got[strings.TrimSpace(prop)] = strings.TrimSpace(value)
			}
		}
	}
	return got
}

// Tern caps the value area of an Item and ellipsizes what outgrows it, which cut the Updated cell to an ellipsis on a narrow list:
// the rows lift the cap, and keep the cells of the label (flags included) whole while the title, its fourth span, takes the room
// that is left and ellipsizes. The sheet is checked for those declarations; whether a browser honours them is not.
func TestRowCSSLiftsTheValueCapAndLetsTheTitleShrinkBesideFlags(t *testing.T) {
	row := ".sf-item[data-role~='" + view.ListRowRole + "']"
	for selector, want := range map[string]map[string]string{
		row + " .sf-item-value":                     {"flex": "none", "max-width": "none"},
		row + " .sf-item-label":                     {"display": "flex", "min-width": "0"},
		row + " .sf-item-label > span":              {"flex": "none"},
		row + " .sf-item-label > span:nth-child(4)": {"flex": "0 1 auto", "min-width": "0", "overflow": "hidden", "text-overflow": "ellipsis"},
	} {
		got := declarations(view.CSS, selector)
		for prop, value := range want {
			if got[prop] != value {
				t.Errorf("%s: %s is %q, want %q", selector, prop, got[prop], value)
			}
		}
	}
}

// The plain cells (open status, owner) are drawn by the em token, which Tern sets in italics: the upright rule is !important so
// no other rule outweighs it, and the default colour leaves the selected row's on-accent text alone. The sheet is checked for those
// declarations; whether a browser honours them is not.
func TestPlainCellsAreUprightInTheDefaultColour(t *testing.T) {
	row := ".sf-item[data-role~='" + view.ListRowRole + "']"
	if got := declarations(view.PlainCellCSS, row+" .sf-t-em")["font-style"]; got != "normal !important" {
		t.Errorf("plain cells' font-style is %q, want normal !important", got)
	}
	// The colour belongs to the status and Owner cells alone: a title or an untoned Date flag is an em span too, and a closed
	// row's muted title (and a muted flag) must keep Tern's colour.
	for _, selector := range []string{
		row + ":not(.sel) .sf-t-em",
		row + ":not(.sel) .sf-item-label > .sf-t-em",
		row + ":not(.sel) .sf-item-label > span:nth-child(4).sf-t-em",
		row + ":not(.sel) .sf-item-value > .sf-t-em",
	} {
		if got := declarations(view.PlainCellCSS, selector)["color"]; got != "" {
			t.Errorf("%s sets colour %q: it would recolour titles and flags", selector, got)
		}
	}
	for _, selector := range []string{
		row + ":not(.sel) .sf-item-label > span:nth-child(3).sf-t-em",
		row + ":not(.sel) .sf-item-value > span:nth-child(3).sf-t-em",
		row + ":not(.sel) .sf-item-value > span:nth-child(1).sf-t-em", // the Date column
	} {
		if got := declarations(view.PlainCellCSS, selector)["color"]; got != "var(--t1)" {
			t.Errorf("%s colour is %q, want var(--t1)", selector, got)
		}
	}
}

// The Agent badge's spans shrink after the title: a shrink factor next to nothing makes the title give up its room first, and the
// badge may reach zero width and clips; the attention word and the other flags keep flex: none.
func TestRowCSSLetsTheAgentBadgeShrinkOnlyAfterTheTitle(t *testing.T) {
	row := ".sf-item[data-role~='" + view.ListAgentRole
	for n := 5; n <= 7; n++ {
		got := declarations(view.CSS, fmt.Sprintf("%s%d'] .sf-item-label > span:nth-child(%d)", row, n, n))
		for prop, want := range map[string]string{"flex": "0 0.001 auto", "min-width": "0", "overflow": "hidden"} {
			if got[prop] != want {
				t.Errorf("agent span %d: %s is %q, want %q", n, prop, got[prop], want)
			}
		}
	}
	for n := 1; n <= view.TitleFloorBuckets; n++ {
		title := declarations(view.CSS, fmt.Sprintf(".sf-item[data-role~='%s%d'] .sf-item-label > span:nth-child(4)", view.ListTitleFloorRole, n))
		if want := fmt.Sprintf("%.1fem", float64(n*view.TitleFloorStep)*0.6); title["min-width"] != want {
			t.Errorf("title floor bucket %d: min-width %q, want %q", n, title["min-width"], want)
		}
	}
	base := declarations(view.CSS, ".sf-item[data-role~='"+view.ListRowRole+"'] .sf-item-label > span")
	title := declarations(view.CSS, ".sf-item[data-role~='"+view.ListRowRole+"'] .sf-item-label > span:nth-child(4)")
	if base["flex"] != "none" || title["flex"] != "0 1 auto" {
		t.Errorf("flags flex %q and title flex %q: the flags must not shrink and the title must", base["flex"], title["flex"])
	}
}

// The row's flags keep the space that leads each of them: the label is a flex row, which would strip it unless the spans are pre.
func TestRowCSSKeepsTheFlagsLeadingGap(t *testing.T) {
	row := ".sf-item[data-role~='" + view.ListRowRole + "']"
	if got := declarations(view.CSS, row+" .sf-item-label > span")["white-space"]; got != "pre" {
		t.Errorf("label spans' white-space is %q, want pre", got)
	}
}
