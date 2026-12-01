package view_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern-sdk/go/tern"
)

// columnsFixture is a parent with one open and one closed child, plus a leaf
// with no owner, listed on a Project at 160 columns.
func columnsFixture(t testing.TB) model.Model {
	t.Helper()
	noon := testNow
	parent := model.Issue{UID: "parent", ShortID: "pppp", Title: "Parent", Status: "open", ProjectName: "work", Owner: ptr("dana"), UpdatedAt: noon.Add(-2 * time.Hour)}
	open := model.Issue{UID: "open", ShortID: "oooo", Title: "Open child", Status: "open", ProjectName: "work", UpdatedAt: noon}
	done := model.Issue{UID: "done", ShortID: "dddd", Title: "Done child", Status: "closed", ProjectName: "work", UpdatedAt: noon}
	leaf := model.Issue{UID: "leaf", ShortID: "llll", Title: "Leaf", Status: "open", ProjectName: "work", UpdatedAt: noon.Add(-3 * 24 * time.Hour)}
	links := []model.Link{
		{Type: "parent", FromIssueUID: "open", FromStatus: "open", ToIssueUID: "parent"},
		{Type: "parent", FromIssueUID: "done", FromStatus: "closed", ToIssueUID: "parent"},
	}
	return apply(model.Model{},
		model.Start{Workspace: "/repo"},
		model.ResizeMsg{Cols: 160},
		model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}}, snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{parent, open, done, leaf}, Links: links}}},
	)
}

func labels(n [][2]string) []string {
	var out []string
	for _, span := range n {
		if label := strings.TrimSpace(strings.ReplaceAll(span[0], "\u200b", "")); label != "" {
			out = append(out, label)
		}
	}
	return out
}

func TestHeaderRowLabelsTheColumns(t *testing.T) {
	m := columnsFixture(t)
	side := render(t, m)["main.columns.list.header"]
	if got, want := labels(styled(side)), []string{"ID", "Status", "Title", "Children", "Updated"}; !slices.Equal(got, want) {
		t.Errorf("side by side header %q, want %q", got, want)
	}
	m, _ = model.Update(m, model.KeyMsg{Chord: "shift+l"})
	full := render(t, m)["main.columns.list.header"]
	if got, want := labels(styled(full)), []string{"ID", "Status", "Title", "Children", "Owner", "Updated"}; !slices.Equal(got, want) {
		t.Errorf("full width header %q, want %q", got, want)
	}
}

func TestRowShowsKidsOwnerAndUpdated(t *testing.T) {
	m := columnsFixture(t)
	m, _ = model.Update(m, model.KeyMsg{Chord: "shift+l"})
	nodes := render(t, m)
	parent, leaf := text(nodes[view.IssueID("parent")]), text(nodes[view.IssueID("leaf")])
	for _, want := range []string{"pppp", "Parent", "1/2", "dana", "2h ago"} {
		if !strings.Contains(parent, want) {
			t.Errorf("parent row %q lacks %q", parent, want)
		}
	}
	if strings.Contains(leaf, "/") || !strings.Contains(leaf, "3d ago") {
		t.Errorf("leaf row %q: want no kids and 3d ago", leaf)
	}
	if got := style(t, nodes[view.IssueID("parent")], "dana"); got != "em" {
		t.Errorf("owner style = %q, want the plain em token, a real style so the cell is an element", got)
	}
}

func TestOwnerDroppedWhenSharingThePaneWithDetail(t *testing.T) {
	m := columnsFixture(t)
	if row := text(render(t, m)[view.IssueID("parent")]); strings.Contains(row, "dana") || !strings.Contains(row, "1/2") || !strings.Contains(row, "2h ago") {
		t.Errorf("side by side parent row %q: want kids and updated, no owner", row)
	}
}

// Only the Issue rows scroll: the list node is height-capped (Tern scrolls a
// capped list, and an uncapped one grows until the whole Pane scrolls), and
// the top bar and header are its siblings, not inside it.
func TestTopBarAndHeaderStayOutsideTheScrollingList(t *testing.T) {
	nodes := render(t, columnsFixture(t))
	list := nodes["main.columns.list.issues"]
	if list.P["max"] == nil {
		t.Errorf("Issue list has no max height, so it never scrolls on its own: %v", list.P)
	}
	inside := map[string]bool{}
	var walk func(n tern.WireNode)
	walk = func(n tern.WireNode) {
		inside[n.ID] = true
		for _, c := range n.C {
			walk(c)
		}
	}
	walk(list)
	for _, id := range []string{"main.topbar", "main.topbar.left.heading", "main.columns.list.header"} {
		if _, ok := nodes[id]; !ok || inside[id] {
			t.Errorf("%s present=%v inside the scrolling list=%v, want outside", id, ok, inside[id])
		}
	}
	if !inside[view.IssueID("leaf")] {
		t.Error("Issue rows are not inside the scrolling list")
	}
}

// ownerFixture lists four Issues at 160 columns, each with its own owner and claim expiry, in a
// Pane whose zone is Asia/Tokyo (UTC+9): testNow is 21:00 on 2026-10-08 there.
func ownerFixture(t testing.TB) model.Model {
	t.Helper()
	at := func(day, hour int) *time.Time { v := time.Date(2026, 10, day, hour, 30, 0, 0, time.UTC); return &v }
	issues := []model.Issue{
		{UID: "today", ShortID: "tttt", Title: "Today", Status: "open", ProjectName: "work", Owner: ptr("dana"), AssignmentExpiresOn: at(8, 13), UpdatedAt: testNow},
		{UID: "later", ShortID: "llll", Title: "Later", Status: "open", ProjectName: "work", Owner: ptr("dana"), AssignmentExpiresOn: at(9, 3), UpdatedAt: testNow},
		{UID: "plain", ShortID: "pppp", Title: "Plain", Status: "open", ProjectName: "work", Owner: ptr("dana"), UpdatedAt: testNow},
		{UID: "loop", ShortID: "oooo", Title: "Loop", Status: "open", ProjectName: "work", RecurrenceID: ptr(int64(7)), UpdatedAt: testNow},
	}
	m := apply(model.Model{},
		model.Start{Workspace: "/repo"},
		model.ResizeMsg{Cols: 160},
		model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}},
		snap{model.SnapshotLoaded{LocalDate: "2026-10-08", TimeZone: "Asia/Tokyo", Snapshot: model.Snapshot{Issues: issues}}},
	)
	m, _ = model.Update(m, model.KeyMsg{Chord: "shift+l"})
	return m
}

func TestRowOwnerReadsUntilTheClaimExpires(t *testing.T) {
	nodes := render(t, ownerFixture(t))
	for uid, want := range map[string]string{"today": "dana until 22:30", "later": "dana until 2026-10-09 12:30"} {
		if row := text(nodes[view.IssueID(uid)]); !strings.Contains(row, want) {
			t.Errorf("%s row %q lacks %q", uid, row, want)
		}
	}
	if row := text(nodes[view.IssueID("plain")]); strings.Contains(row, "until") || !strings.Contains(row, "dana") {
		t.Errorf("row without an expiry %q: want the bare owner", row)
	}
}

func TestRecurringIssueRowIsMarked(t *testing.T) {
	nodes := render(t, ownerFixture(t))
	if row := text(nodes[view.IssueID("loop")]); !strings.Contains(row, "↻") {
		t.Errorf("recurring row %q lacks the marker", row)
	}
	if row := text(nodes[view.IssueID("plain")]); strings.Contains(row, "↻") {
		t.Errorf("plain row %q has the marker", row)
	}
}

func TestDetailShowsTheOwnerExpiryAndRecurring(t *testing.T) {
	m := ownerFixture(t)
	props := func(uid string) shown {
		sel, _ := model.Update(m, model.KeyMsg{Chord: "shift+l"}) // back to list and detail side by side
		for i := 0; sel.SelectedUID != uid && i < len(m.Issues); i++ {
			sel, _ = model.Update(sel, model.KeyMsg{Chord: "j"})
		}
		issue := m.Issues[slices.IndexFunc(m.Issues, func(i model.Issue) bool { return i.UID == uid })]
		return render(t, apply(sel, detailOf(issue)))
	}
	for uid, want := range map[string]string{"today": "dana until 22:30", "plain": "dana"} {
		if got := text(props(uid)[view.DetailContentID+".properties.facts.left.owner.v"]); got != want {
			t.Errorf("%s detail owner %q, want %q", uid, got, want)
		}
	}
	// The detail data carries no recurrence for it (kata withholds them from a scoped access): the property says no more than yes.
	if got := text(props("loop")[view.DetailContentID+".properties.facts.right.recurring.v"]); got != "Yes" {
		t.Errorf("recurring property %q, want Yes", got)
	}
}

func TestRecurringPropertyReadsTheScheduleItsNextDateOrTheRawRule(t *testing.T) {
	recurring := alpha
	recurring.RecurrenceID = ptr(int64(7))
	for want, recurrence := range map[string]model.Recurrence{
		"Weekly on Mon, Thu · next 2026-10-26": {UID: "r", Rule: "FREQ=WEEKLY;INTERVAL=1;BYDAY=MO,TH", Next: "2026-10-26"},
		"Daily, 2 times":                       {UID: "r", Rule: "FREQ=DAILY;INTERVAL=1;COUNT=2"},
		"FREQ=MONTHLY;BYDAY=MO,TU;BYSETPOS=-1": {UID: "r", Rule: "FREQ=MONTHLY;BYDAY=MO,TU;BYSETPOS=-1", Next: "2026-10-26"},
		"stopped":                              {Stopped: true},
	} {
		m := apply(browsing(), model.DetailLoaded{UID: "alpha", Selected: &model.IssueDetailData{Issue: &recurring, Recurrence: &recurrence}})
		if got := text(render(t, m)[view.DetailContentID+".properties.facts.right.recurring.v"]); got != want {
			t.Errorf("recurring property %q, want %q", got, want)
		}
	}
}

func TestLongOwnerIsCutWithoutAnExpiryAndKeepsItsUntilWithOne(t *testing.T) {
	long := "smoke-owner-long"
	soon := time.Date(2026, 10, 8, 13, 30, 0, 0, time.UTC)
	m := ownerFixture(t)
	m.Issues = []model.Issue{
		{UID: "bare", ShortID: "bbbb", Title: "Bare", Status: "open", ProjectName: "work", Owner: &long, UpdatedAt: testNow},
		{UID: "timed", ShortID: "tttt", Title: "Timed", Status: "open", ProjectName: "work", Owner: &long, AssignmentExpiresOn: &soon, UpdatedAt: testNow},
	}
	nodes := render(t, m)
	if row := text(nodes[view.IssueID("bare")]); !strings.Contains(row, "smoke-owner-l…") || strings.Contains(row, long) {
		t.Errorf("bare long owner row %q: want the name cut to smoke-owner-l…", row)
	}
	if row := text(nodes[view.IssueID("timed")]); !strings.Contains(row, "smoke-owner-l… until 22:30") {
		t.Errorf("timed long owner row %q: want smoke-owner-l… until 22:30", row)
	}
}

// On a narrow list a claim with its expiry no longer sets the Owner column to its whole width: the column narrows, never below
// the widest owner name, so the titles keep their room, and a claim too wide for it shows its owner's name without the expiry.
// A wide list keeps the whole claim.
func TestTimedClaimNarrowsTheOwnerColumnOnANarrowList(t *testing.T) {
	ownerColumn := func(nodes map[string]tern.WireNode) int {
		t.Helper()
		role, _ := nodes[view.IssueID("later")].P["role"].(string)
		for _, token := range strings.Fields(role) {
			if n, ok := strings.CutPrefix(token, view.ListOwnerRole); ok {
				width, _ := strconv.Atoi(n)
				return width
			}
		}
		t.Fatalf("row role %q names no Owner column", role)
		return 0
	}
	claim := "dana until 2026-10-09 12:30"
	m := ownerFixture(t)
	if got := ownerColumn(render(t, m)); got != len(claim) {
		t.Errorf("Owner column at 160 columns = %d, want the whole claim, %d", got, len(claim))
	}
	m, _ = model.Update(m, model.ResizeMsg{Cols: 72})
	nodes := render(t, m)
	if got := ownerColumn(nodes); got >= len(claim) || got < len("dana") {
		t.Errorf("Owner column at 72 columns = %d, want it narrowed below %d and still wide enough for the name", got, len(claim))
	}
	if row := text(nodes[view.IssueID("later")]); !strings.Contains(row, "dana") || strings.Contains(row, "dana u") {
		t.Errorf("narrowed claim row %q: want the owner's name without a cut expiry", row)
	}
	// Where the later claim gives way but today's short claim fits, the column takes the room of what it shows, no more.
	m, _ = model.Update(m, model.ResizeMsg{Cols: 84})
	if got, want := ownerColumn(render(t, m)), len("dana until 22:30"); got != want {
		t.Errorf("Owner column at 84 columns = %d, want %d, the widest owner it shows", got, want)
	}
	// A nine-letter owner beside a claim keeps its whole name at widths where the claim is narrowed.
	long := "dangerboi"
	issues := slices.Clone(m.Issues)
	for i := range issues {
		if issues[i].UID == "plain" {
			issues[i].Owner = &long
		}
	}
	m.Issues = issues
	for _, cols := range []int{60, 64, 68} {
		m, _ = model.Update(m, model.ResizeMsg{Cols: cols})
		if row := text(render(t, m)[view.IssueID("plain")]); !strings.Contains(row, long) {
			t.Errorf("at %d columns the plain row %q cuts %q", cols, row, long)
		}
	}
}

// A two-line row's first line holds the owner after its id and status, sized by no Owner column: under 60 columns the owner
// keeps its claim's expiry.
func TestTwoLineRowsKeepTheClaimsExpiry(t *testing.T) {
	m, _ := model.Update(ownerFixture(t), model.ResizeMsg{Cols: 50})
	nodes := render(t, m)
	for uid, want := range map[string]string{"today": "dana until 22:30", "later": "dana until 2026-10-09 12:30"} {
		if meta := text(nodes[view.IssueID(uid)+".line.meta"]); !strings.Contains(meta, want) {
			t.Errorf("two-line %s row meta %q lacks %q", uid, meta, want)
		}
	}
}
