package model

import (
	"slices"
	"testing"
	"time"
)

func belowIssue(uid string, project, age int, status string) Issue {
	name := map[int]string{1: "app", 2: "lib"}[project]
	return Issue{UID: uid, ShortID: uid, ProjectID: int64(project), ProjectName: name, Status: status,
		UpdatedAt: time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC).Add(-time.Duration(age) * time.Hour)}
}

func parentLink(child, parent string) Link {
	return Link{Type: "parent", FromIssueUID: child, ToIssueUID: parent, FromStatus: "open"}
}

func nestingModel(t *testing.T, view string, filters Filters, snapshot Snapshot) Model {
	t.Helper()
	collection, ok := FixedCollectionNamed(view)
	if !ok {
		collection = ProjectCollection("p", "app")
	}
	m := Model{Daemon: Daemon{Version: "0.28.0"}, Collection: collection, Filters: filters, Calendar: NewPaneCalendar("2026-10-09", "UTC", "")}
	return m.applyCollection(snapshot)
}

// drawn is the rows with everything open, each as its indent, its id and, from another Project than its parent, that Project.
func drawn(m Model) []string {
	m = updateHierarchy(m, ToggleAllExpansion)
	var rows []string
	for _, row := range m.VisibleRows() {
		id := row.UID
		if row.Project != "" {
			id = row.Project + "#" + id
		}
		for range row.Depth {
			id = "-" + id
		}
		rows = append(rows, id)
	}
	return rows
}

// openTree is an epic with an open child in another Project, a closed leaf and a closed child that has an open one.
func openTree() Snapshot {
	return Snapshot{
		Issues: []Issue{belowIssue("epic", 1, 1, "open"), belowIssue("deep", 1, 5, "open")},
		Below:  []Issue{belowIssue("mid", 1, 2, "closed"), belowIssue("leaf", 1, 3, "closed"), belowIssue("other", 2, 0, "open")},
		Links:  []Link{parentLink("mid", "epic"), parentLink("deep", "mid"), parentLink("leaf", "epic"), parentLink("other", "epic")},
	}
}

func TestIssuesBelowNestAcrossProjectsAndFollowTheListStatus(t *testing.T) {
	logbook := Snapshot{
		Issues: []Issue{func() Issue { i := belowIssue("done", 1, 1, "closed"); i.ClosedAt = &i.UpdatedAt; return i }()},
		Below:  []Issue{belowIssue("live", 1, 2, "open"), belowIssue("gone", 1, 3, "closed"), belowIssue("idle", 1, 4, "open")},
		Links:  []Link{parentLink("live", "done"), parentLink("gone", "live"), parentLink("idle", "done")},
	}
	for _, tt := range []struct {
		name     string
		view     string
		filters  Filters
		snapshot Snapshot
		want     []string
	}{
		{"open list keeps a closed Issue only above a shown one", "all-open", Filters{}, openTree(), []string{"epic", "-lib#other", "-mid", "--deep"}},
		{"status open on a Project", "project", Filters{Status: "open"}, openTree(), []string{"epic", "-lib#other", "-mid", "--deep"}},
		{"every status", "project", Filters{}, openTree(), []string{"epic", "-lib#other", "-mid", "--deep", "-leaf"}},
		{"logbook", "logbook", Filters{}, logbook, []string{"done", "-live", "--gone"}},
		{"status closed", "project", Filters{Status: "closed"}, logbook, []string{"done", "-live", "--gone"}},
		{"a child scheduled for later nests under Today's Issue", "today", Filters{}, Snapshot{
			Issues: []Issue{
				func() Issue { i := belowIssue("now", 1, 1, "open"); i.ScheduledOnDate = new("2026-10-09"); return i }(),
				func() Issue { i := belowIssue("later", 1, 2, "open"); i.ScheduledOnDate = new("2026-10-20"); return i }(),
			},
			Links: []Link{parentLink("later", "now")},
		}, []string{"now", "-later"}},
		{"a parent cycle leaves the member on top", "all-open", Filters{}, Snapshot{
			Issues: []Issue{belowIssue("epic", 1, 1, "open")}, Below: []Issue{belowIssue("kid", 1, 2, "open")},
			Links: []Link{parentLink("kid", "epic"), parentLink("epic", "kid")},
		}, []string{"epic", "-kid"}},
		{"a member under a non-member moves below its member grandparent", "all-open", Filters{}, Snapshot{
			Issues: []Issue{belowIssue("top", 1, 1, "open"), belowIssue("grand", 1, 2, "open")},
			Below:  []Issue{belowIssue("mid", 1, 3, "open")},
			Links:  []Link{parentLink("mid", "top"), parentLink("grand", "mid")},
		}, []string{"top", "-mid", "--grand"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := drawn(nestingModel(t, tt.view, tt.filters, tt.snapshot)); !slices.Equal(got, tt.want) {
				t.Errorf("rows %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIssuesBelowAreInNoFlatListBoardOrCount(t *testing.T) {
	m := nestingModel(t, "all-open", Filters{}, openTree())
	if open, closed, _ := m.issueCounts(); open != 2 || closed != 0 {
		t.Errorf("counts %d open %d closed, want the 2 the list has", open, closed)
	}
	flat := m
	flat.Flat = true
	if got := drawn(flat); !slices.Equal(got, []string{"epic", "deep"}) {
		t.Errorf("flat rows %v", got)
	}
	board := m
	board.Page = PageBoard
	var cards []string
	for _, row := range board.VisibleRows() {
		cards = append(cards, row.UID)
	}
	slices.Sort(cards)
	if !slices.Equal(cards, []string{"deep", "epic"}) {
		t.Errorf("Board cards %v", cards)
	}
}

func TestAPendingSelectionBelowOpensItsAncestorsAndWaitsInTheFlatList(t *testing.T) {
	m := nestingModel(t, "all-open", Filters{}, openTree())
	m.pending = "other"
	nested := m.applyCollection(openTree())
	if nested.pending != "" || nested.SelectedUID != "other" || !nested.ExpandedUIDs["epic"] {
		t.Errorf("nested: pending %q selected %q expanded %v", nested.pending, nested.SelectedUID, nested.ExpandedUIDs)
	}
	m.Flat = true
	if flat := m.applyCollection(openTree()); flat.pending != "other" {
		t.Errorf("flat: pending %q, want it to wait", flat.pending)
	}
}

func TestAnIDSearchBringsTheMatchsSubtree(t *testing.T) {
	m := nestingModel(t, "all-open", Filters{Search: "abcd"}, Snapshot{})
	m.IDSearch = IDSearch{ShortID: "abcd", UID: "epic"}
	if got := drawn(m.applyCollection(openTree())); !slices.Equal(got, []string{"epic", "-lib#other", "-mid", "--deep"}) {
		t.Errorf("rows %v", got)
	}
}

func TestPrioritySortsMembersAndIssuesBelowTogether(t *testing.T) {
	low, high := belowIssue("member", 1, 1, "open"), belowIssue("other", 1, 2, "open")
	low.Priority, high.Priority = new(int64(2)), new(int64(0))
	m := nestingModel(t, "all-open", Filters{}, Snapshot{
		Issues: []Issue{belowIssue("epic", 1, 0, "open"), low}, Below: []Issue{high},
		Links: []Link{parentLink("member", "epic"), parentLink("other", "epic")},
	})
	m.GraphOrder = GraphPriority
	if got := drawn(m); !slices.Equal(got, []string{"epic", "-other", "-member"}) {
		t.Errorf("rows %v", got)
	}
}

// A daemon before kata 0.28.0, or one whose version is unknown, is not asked for descendants and nests only what the view lists.
func TestOlderDaemonsNestOnlyWhatTheViewLists(t *testing.T) {
	for _, version := range []string{"", "0.27.0", "0.28.0"} {
		m := nestingModel(t, "all-open", Filters{}, Snapshot{})
		m.Daemon.Version = version
		asks := version == "0.28.0"
		if got := m.SnapshotQuery().IncludeDescendants; got != asks {
			t.Errorf("kata %q: include_descendants %v", version, got)
		}
		want := []string{"epic", "deep"}
		if asks {
			want = []string{"epic", "-lib#other", "-mid", "--deep"}
		}
		if got := drawn(m.applyCollection(openTree())); !slices.Equal(got, want) {
			t.Errorf("kata %q: rows %v, want %v", version, got, want)
		}
	}
}

func TestOnlyTheIssuesPageWithoutMeaningSearchAsksForDescendants(t *testing.T) {
	m := nestingModel(t, "all-open", Filters{}, Snapshot{})
	board, meaning := m, m
	board.Page = PageBoard
	meaning.Search.Meaning = true
	if board.SnapshotQuery().IncludeDescendants || meaning.SnapshotQuery().IncludeDescendants || CollectionQuery(m.Collection, m.Filters).IncludeDescendants {
		t.Error("the Board, a search by meaning and `views show` must not ask for descendants")
	}
}

func TestMembersAndIssuesBelowShareOneOrderUnderTheirParent(t *testing.T) {
	// The list holds member before the Issue below, which is the newer of the two.
	snapshot := Snapshot{
		Issues: []Issue{belowIssue("epic", 1, 0, "open"), belowIssue("member", 1, 2, "open")}, Below: []Issue{belowIssue("newer", 1, 1, "open")},
		Links: []Link{parentLink("member", "epic"), parentLink("newer", "epic")},
	}
	m := nestingModel(t, "all-open", Filters{}, snapshot)
	if got := drawn(m); !slices.Equal(got, []string{"epic", "-newer", "-member"}) {
		t.Errorf("temporal rows %v", got)
	}
	// The older of the two blocks the newer: topological order puts it first.
	snapshot.Links = append(snapshot.Links, Link{Type: "blocks", FromIssueUID: "member", ToIssueUID: "newer"})
	m = nestingModel(t, "all-open", Filters{}, snapshot)
	m.GraphOrder = GraphTopological
	if got := drawn(m); !slices.Equal(got, []string{"epic", "-member", "-newer"}) {
		t.Errorf("topological rows %v", got)
	}
}

func TestAProjectIsNamedOnlyWhereItDiffersFromTheParents(t *testing.T) {
	m := nestingModel(t, "all-open", Filters{}, Snapshot{
		Issues: []Issue{belowIssue("epic", 1, 0, "open")},
		Below:  []Issue{belowIssue("kid", 2, 1, "open"), belowIssue("grand", 2, 2, "open"), belowIssue("back", 1, 3, "open")},
		Links:  []Link{parentLink("kid", "epic"), parentLink("grand", "kid"), parentLink("back", "grand")},
	})
	if got := drawn(m); !slices.Equal(got, []string{"epic", "-lib#kid", "--grand", "---app#back"}) {
		t.Errorf("rows %v", got)
	}
}

func TestAHiddenClosedChildIsCountedAndLeavesNothingToUnfold(t *testing.T) {
	link := parentLink("shut", "epic")
	link.FromStatus = "closed"
	m := nestingModel(t, "all-open", Filters{}, Snapshot{
		Issues: []Issue{belowIssue("epic", 1, 0, "open")}, Below: []Issue{belowIssue("shut", 1, 1, "closed")}, Links: []Link{link},
	})
	rows := m.VisibleRows()
	if len(rows) != 1 || rows[0].HasChildren || rows[0].OpenKids != 0 || rows[0].TotalKids != 1 {
		t.Errorf("rows %+v", rows)
	}
}

// kata's words filter picks the Collection's Issues only: what hangs under a match nests whatever its title says.
func TestAWordsSearchNestsChildrenThatDoNotMatch(t *testing.T) {
	m := nestingModel(t, "all-open", Filters{Search: "epic"}, Snapshot{})
	if q := m.SnapshotQuery(); q.Text == nil || *q.Text != "epic" || !q.IncludeDescendants {
		t.Fatalf("query %+v", q)
	}
	kid := belowIssue("kid", 1, 1, "open")
	kid.Title = "Unrelated"
	got := drawn(m.applyCollection(Snapshot{Issues: []Issue{belowIssue("epic", 1, 0, "open")}, Below: []Issue{kid}, Links: []Link{parentLink("kid", "epic")}}))
	if !slices.Equal(got, []string{"epic", "-kid"}) {
		t.Errorf("rows %v", got)
	}
}

func TestAnActionOnARowBelowUsesItsOwnProject(t *testing.T) {
	m := updateHierarchy(nestingModel(t, "all-open", Filters{}, openTree()), ToggleAllExpansion)
	m, _ = Update(m, SelectMsg{UID: "other"})
	m, _ = Update(m, KeyMsg{Chord: "x"})
	_, cmds := Update(m, KeyMsg{Chord: "ctrl+d"})
	i := slices.IndexFunc(cmds, func(c Cmd) bool { _, ok := c.(CloseIssueCmd); return ok })
	if i < 0 {
		t.Fatalf("no close in %#v", cmds)
	}
	if close := cmds[i].(CloseIssueCmd); close.UID != "other" || close.ProjectID != 2 {
		t.Errorf("closes %q of Project %d", close.UID, close.ProjectID)
	}
}

func TestAVersionLearnedAfterTheFirstReadAsksForDescendants(t *testing.T) {
	read := func(cmds []Cmd) ReadSnapshot {
		t.Helper()
		for _, c := range cmds {
			if r, ok := c.(ReadSnapshot); ok {
				return r
			}
		}
		t.Fatalf("no read in %#v", cmds)
		return ReadSnapshot{}
	}
	start := nestingModel(t, "all-open", Filters{}, Snapshot{})
	start.Daemon.Version = ""
	start, cmds := snapshotChanged(start)
	first := read(cmds)
	answer := SnapshotLoaded{Request: first.Request, Query: first.Query, ETag: "old"}

	// Learned while no read is out: the next one asks, without the ETag of the other query.
	m, _ := Update(start, answer)
	m.Daemon.Version = "0.28.0"
	_, cmds = snapshotChanged(m)
	if next := read(cmds); !next.Query.IncludeDescendants || next.ETag != "" {
		t.Errorf("next read %+v", next)
	}
	// Learned while the first read is in flight: its answer no longer fits, so the Pane reads again.
	start.Daemon.Version = "0.28.0"
	_, cmds = Update(start, answer)
	if again := read(cmds); !again.Query.IncludeDescendants {
		t.Errorf("reread %+v", again)
	}
}

func TestTheWrapUpSweepLeavesAgentsOnRowsTheViewDoesNotList(t *testing.T) {
	record := func(issue Issue, block string) Issue {
		issue.Metadata = map[string]any{AgentRecordKey("other", block): AgentRecord{HostID: "other", Host: "laptop", Block: block, Name: "ana"}}
		return issue
	}
	m := nestingModel(t, "all-open", Filters{}, Snapshot{
		Issues: []Issue{record(belowIssue("epic", 1, 0, "open"), "1")},
		Below:  []Issue{record(belowIssue("kid", 2, 1, "open"), "2")},
		Links:  []Link{parentLink("kid", "epic")},
	})
	m.HostID, m.agentsPruned, m.Agents.Received = "here", true, true
	m, _ = sweepAgents(m)
	var swept []string
	for _, target := range m.AgentMessage.Targets {
		swept = append(swept, target.IssueUID)
	}
	if !slices.Equal(swept, []string{"epic"}) {
		t.Errorf("swept agents on %v", swept)
	}
}
