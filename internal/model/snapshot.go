package model

import (
	"reflect"
	"slices"
)

// SnapshotQuery is what picks a snapshot: the Collection and filters, plus the selected Issue's detail riding along. View is the
// Collection's key; the gateway reads it through the Collection's daemon view, adds the local calendar a dated Collection
// needs and keeps the Collection's part of the read (CollectionDef.Keep).
type SnapshotQuery struct {
	View             *string
	ProjectUID       *string
	Status           []string
	Owner            []string
	Label            []string
	Relationship     []string
	Text             *string
	SelectedIssueUID *string
	IncludeHistory   *bool
	// ClosedLimit is how many closed Issues the Board asks the daemon to keep in the snapshot (0 leaves it to the daemon).
	ClosedLimit int64
	// IncludeDescendants asks for every Issue under the Collection's, whatever the view and filters.
	IncludeDescendants bool
}

// The Collection snapshot is how the shown Collection is brought in line with the daemon: the first load, a Collection switch,
// a filter change, an id search and a live refresh all go through snapshotChanged (the writers' one call) and arrive as one
// SnapshotLoaded. It owns the ETag, the stale-result guard, the pending selection after Create and the short-id lookup.

// ReadSnapshot asks the daemon for the snapshot answering Query. ETag is sent only when the snapshot on screen answers the same query.
type ReadSnapshot struct {
	Workspace string
	Query     SnapshotQuery
	ETag      string
	Request   int64
}

func (ReadSnapshot) cmd() {}

// SnapshotLoaded is the one message that carries a snapshot into the model.
// Query is the query it answers; the daemon side adds the local calendar the dated Collections need and reports it in LocalDate and TimeZone.
type SnapshotLoaded struct {
	Request             int64
	Query               SnapshotQuery
	Snapshot            Snapshot
	Selected            *IssueDetailData // the snapshot's selected part, translated by the gateway
	ETag                string
	NotModified         bool
	LocalDate, TimeZone string
	TimeZoneNote        string // set when UTC stands in for an unknown or unloadable zone
}

func (SnapshotLoaded) msg() {}

type Snapshot struct {
	Issues []Issue
	// Below are the Issues the read holds that are not the Collection's: descendants of its Issues.
	Below   []Issue
	Links   []Link
	Catalog []CatalogProject
	Cursor  int64
	// ClosedTotal is how many closed Issues match the read, sent when the read set a closed limit; nil when the daemon did not.
	ClosedTotal *int64
}

// CatalogProject is one Project of the catalog; Stats is nil when the daemon sent none.
type CatalogProject struct {
	Project Project
	Stats   *ProjectStats
}

type ProjectStats struct{ Open, Closed int }

type ChildCounts struct{ Open, Total int }

func CountChildren(links []Link, uid string) ChildCounts { return childCountsByParent(links)[uid] }

// childCountsByParent counts every Issue's direct children among links as kata counts them: every parent Link pointing at
// the Issue, open when the child's status is open. Links must hold every Link of the Issues counted, as a snapshot's links do.
func childCountsByParent(links []Link) map[string]ChildCounts {
	counts := make(map[string]ChildCounts)
	for _, l := range links {
		if l.Type == "parent" {
			c := counts[l.ToIssueUID]
			c.Total++
			if l.FromStatus == "open" {
				c.Open++
			}
			counts[l.ToIssueUID] = c
		}
	}
	return counts
}

type SnapshotFailed struct {
	Request int64
	Err     error
}

func (SnapshotFailed) msg() {}

func CollectionQuery(c Collection, f Filters) SnapshotQuery {
	q := SnapshotQuery{View: new(c.View)}
	if c.ProjectUID != "" {
		q.ProjectUID = new(c.ProjectUID)
	} else if f.ProjectUID != "" {
		q.ProjectUID = new(f.ProjectUID)
	}
	if f.Status != "" {
		q.Status = []string{f.Status}
	}
	if f.Search != "" {
		q.Text = new(f.Search)
	}
	if f.Owner != "" {
		q.Owner = []string{f.Owner}
	}
	q.Label = labelList(f.Label)
	if f.Relationship != "" {
		q.Relationship = []string{f.Relationship}
	}
	return q
}

// SnapshotQuery is the query the shown Collection answers; a search that names an Issue by short id is answered by that Issue, not by text.
func (m Model) SnapshotQuery() SnapshotQuery {
	q := CollectionQuery(m.Collection, m.Filters)
	if m.OnBoard() {
		q.Status = nil // the Board shows every open Issue and pages the closed ones; the status filter belongs to the Issues Page
		if !m.searchNarrowsLocally() {
			q.ClosedLimit = int64(m.doneLimit())
		}
	}
	if m.idMatch() != "" || m.Search.Meaning || m.rankedShown() {
		q.Text = nil // an id search and a search by meaning do not filter by the words
	}
	if m.rankedShown() {
		q.Owner, q.Relationship = nil, nil // kata's ranked search does not apply them
	}
	q.IncludeDescendants = m.nestsDescendants()
	return q
}

// liveQuery is SnapshotQuery plus the selected Issue's detail, which rides along so the shown Issue refreshes in place.
func liveQuery(m Model) SnapshotQuery {
	q := m.SnapshotQuery()
	if m.SelectedUID != "" && !m.DetailHidden() {
		q.SelectedIssueUID = new(m.SelectedUID)
		q.IncludeHistory = new(true)
	}
	return q
}

func sameCollectionQuery(a, b SnapshotQuery) bool {
	a.SelectedIssueUID, b.SelectedIssueUID = nil, nil
	a.IncludeHistory, b.IncludeHistory = nil, nil
	return reflect.DeepEqual(a, b)
}

// snapshotChanged is what writers say: something changed, bring the Collection in line. It reads the snapshot unless a read is
// already in flight; that read's result, if it no longer answers the current query, asks again.
func snapshotChanged(m Model) (Model, []Cmd) {
	if _, ok := searchShortID(m.Filters.Search); !ok {
		m.IDSearch = IDSearch{} // an answer is kept only while the query stays an id, so retyping the id asks again
	}
	if m.Refreshing {
		return m, nil
	}
	m.Refreshing = true
	m.readOwed = false
	request := m.snapshotReads.Ask()
	if lookup, ok := m.idLookup(); ok {
		lookup.Request = request
		return m, []Cmd{lookup}
	}
	query := liveQuery(m)
	etag := ""
	if !m.Resetting && sameCollectionQuery(query, m.etagQuery) {
		etag = m.etag
	}
	return m, []Cmd{ReadSnapshot{Workspace: m.Workspace, Query: query, ETag: etag, Request: request}}
}

func (m Model) RefreshRequest() int64 { return m.snapshotReads.Newest() }

// collectionSwitched is a Collection switch: deliberate, so it neither waits for the read of the Collection left behind (that
// answer is dropped by its Request) nor keeps an id answer for it.
func collectionSwitched(m Model) (Model, []Cmd) {
	m.Refreshing = false
	m.IDSearch = IDSearch{}
	m.Board.DoneLimit = 0
	m = m.withoutRanked()
	m.Search.Meaning, m.Search.Refused, m.Search.InitialRanked = false, false, RankedSearch{}
	return snapshotChanged(m)
}

// snapshotLoaded applies a result only if it answers the latest read (Request, the in-flight supersede guard) and the current query.
func snapshotLoaded(m Model, msg SnapshotLoaded) (Model, []Cmd) {
	if !m.snapshotReads.IsCurrent(msg.Request) {
		return m, nil
	}
	m.Refreshing = false
	owed := m.readOwed
	rereadForDay := m.dayInFlight
	m.dayInFlight = false
	if !sameCollectionQuery(liveQuery(m), msg.Query) {
		return snapshotChanged(m)
	}
	if uid := m.idMatch(); uid != "" && !msg.NotModified && !slices.ContainsFunc(msg.Snapshot.Issues, func(issue Issue) bool { return issue.UID == uid }) {
		// The Collection does not list the Issue the id names, so the id does not count.
		m.IDSearch.UID = ""
		return snapshotChanged(m)
	}
	if m.moveAnswered && !owed {
		m.Moving, m.moveAnswered = "", false
	}
	m.Loading = false
	m.Err = nil
	var cmds []Cmd
	if !msg.NotModified {
		if msg.LocalDate != "" {
			calendar := NewPaneCalendar(msg.LocalDate, msg.TimeZone, msg.TimeZoneNote)
			rescheduled := calendar.Date != m.Calendar.Date || calendar.Zone() != m.Calendar.Zone()
			rereadForDay = rereadForDay && !rescheduled
			m.Calendar = calendar
			if at, ok := m.Calendar.EndOfDate(); ok && rescheduled {
				m.wakeGeneration++
				cmds = append(cmds, WakeAt{Day: m.Calendar.Date, At: at, Generation: m.wakeGeneration})
			}
		}
		selected := m.SelectedUID
		anchor, anchored := m.cursorRowID()
		m = m.applyCollection(msg.Snapshot).snapshotArrived(msg.Selected, selected, anchor, anchored)
		m.etag, m.etagQuery = msg.ETag, msg.Query
		m.Cursor = msg.Snapshot.Cursor
	}
	m = m.followArrived()
	if m.StreamGeneration == 0 || m.resubscribe {
		m.resubscribe = false
		// The first snapshot is on screen: follow the daemon from its cursor, and open the Issue the Pane was asked to show.
		var stream []Cmd
		m, stream = startStream(m, 0)
		cmds = append(cmds, stream...)
		if ref := m.OpenIssueRef(); ref != "" {
			var open []Cmd
			m, open = openIssue(m, ref)
			cmds = append(cmds, open...)
		}
		var parked []Cmd
		m, parked = m.runParkedCreates()
		cmds = append(cmds, parked...)
	}
	if rereadForDay {
		// The read was in flight at the wake and still dated the day that ended: read again.
		var next []Cmd
		m.etag = ""
		m, next = snapshotChanged(m)
		cmds = append(cmds, next...)
	}
	if m.Resetting {
		m.Resetting = false
		m.PendingCursor = 0
		var next []Cmd
		m, next = startStream(m, 0)
		return m, append(cmds, next...)
	}
	if m.StreamConnected {
		m.Stale = false
		m.StreamErr = nil
		m.ReconnectAttempt = 0
	}
	if _, lookup := m.idLookup(); lookup || owed || m.PendingCursor > m.Cursor {
		if owed {
			m.etag = "" // a 304 would answer for the snapshot the write may have outdated
		}
		// A short id the lookup has not answered, or events newer than this snapshot.
		var next []Cmd
		m, next = snapshotChanged(m)
		cmds = append(cmds, next...)
	}
	return m, cmds
}

func snapshotFailed(m Model, msg SnapshotFailed) (Model, []Cmd) {
	if !m.snapshotReads.IsCurrent(msg.Request) {
		return m, nil
	}
	m.Refreshing = false
	if m.moveAnswered {
		m.Moving, m.moveAnswered = "", false
	}
	if m.Loading {
		m.Loading = false
		m.Err = msg.Err
		return quickParkedFailed(m, msg.Err)
	}
	return streamLost(m, msg.Err)
}

func (m Model) selectAfterCreate(uid string) Model {
	m.pending = uid
	m.SelectedUID = uid
	return m
}

// cancelPending drops the pending selection and the follow waiting for its Project when anything but a snapshot moved the cursor, the Collection, the filters or the opened Issue.
func (m Model) cancelPending(before Model, msg Msg) Model {
	if _, snapshot := msg.(SnapshotLoaded); snapshot {
		return m
	}
	pending := before.pending != "" && m.pending == before.pending
	follow := before.follow != nil && m.follow == before.follow
	if !pending && !follow {
		return m
	}
	if m.SelectedUID != before.SelectedUID || m.Collection != before.Collection || m.Filters != before.Filters ||
		m.CollectionCursor != before.CollectionCursor || m.openRef != before.openRef {
		if pending {
			m.pending = ""
		}
		if follow {
			m.follow = nil
		}
	}
	return m
}

func (m Model) applyCollection(snapshot Snapshot) Model {
	m.Snapshot = snapshot
	m.Relationships = NewRelationshipIndex(snapshot.Links)
	m.Collections = FixedCollections()
	for _, p := range snapshot.Catalog {
		m.Collections = append(m.Collections, ProjectCollection(p.Project.UID, p.Project.Name))
	}
	issues := snapshot.Issues
	if uid := m.idMatch(); uid != "" {
		issues = slices.DeleteFunc(slices.Clone(issues), func(issue Issue) bool { return issue.UID != uid })
	}
	if m.rankedShown() {
		m.Groups = []IssueGroup{m.rankedGroup(issues)}
	} else {
		m.Groups = GroupCollection(m.Collection, m.Filters, issues, m.Calendar)
	}
	total := 0
	for _, group := range m.Groups {
		total += len(group.Issues)
	}
	m.Issues = slices.Grow([]Issue(nil), total)
	for _, group := range m.Groups {
		m.Issues = append(m.Issues, group.Issues...)
	}
	if m.nestsDescendants() {
		m.Issues = append(m.Issues, m.issuesBelow(snapshot)...)
	}
	m = m.syncSidebarCursor()
	m = m.afterMoveSelection()
	if m.pending != "" {
		m.SelectedUID = m.pending
		for _, issue := range m.Issues {
			if issue.UID == m.pending && !(m.Flat && issue.Below) { // the flat list draws no row for it
				m = m.revealInList(issue.UID)
				m.pending = ""
				break
			}
		}
		if m.pending != "" || (m.follow != nil && m.OnBoard()) {
			return m // a ticket followed onto the Board is placed by landFollow, whether or not the Board draws it
		}
	}
	if m.Focus == ColumnDetail && m.OpenedIssueUID() != "" && m.SelectedUID == m.OpenedIssueUID() {
		return m
	}
	return m.WithVisibleSelection()
}
