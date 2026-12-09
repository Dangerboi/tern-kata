package model_test

import (
	"encoding/base64"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// The vectors are kata v0.25.0's own board and attention tests (web/src/lib/kata/board.test.ts and attention.test.ts), so the
// Pane and the web UI place and move a card alike.

var columnsNow = time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)

// The keys are built here rather than written out: base64url text reads as a credential to secret scanners.
var (
	coordinatorKey = notifyKey("coordinator")
	reviewerKey    = notifyKey("reviewer")
	leadKey        = notifyKey("lead/reviewer-1")
)

func notifyKey(recipient string) string {
	return "notify." + base64.RawURLEncoding.EncodeToString([]byte(recipient))
}

func columnIssue(opts ...func(*model.Issue)) model.Issue {
	issue := model.Issue{UID: "i", Status: "open", Author: "agent-a", Revision: 3, ProjectName: "example-project", UpdatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	for _, opt := range opts {
		opt(&issue)
	}
	return issue
}

func owner(name string) func(*model.Issue) { return func(i *model.Issue) { i.Owner = &name } }

func expires(at time.Time) func(*model.Issue) {
	return func(i *model.Issue) { i.AssignmentExpiresOn = &at }
}

func labelled(labels ...string) func(*model.Issue) { return func(i *model.Issue) { i.Labels = labels } }

func closedIssue(i *model.Issue) { i.Status = "closed" }

func meta(pairs ...any) func(*model.Issue) {
	return func(i *model.Issue) {
		if i.Metadata == nil {
			i.Metadata = map[string]any{}
		}
		for n := 0; n < len(pairs); n += 2 {
			i.Metadata[pairs[n].(string)] = pairs[n+1]
		}
	}
}

func slot(from, message string, more ...any) map[string]any {
	value := map[string]any{"from": from, "message": message}
	for n := 0; n < len(more); n += 2 {
		value[more[n].(string)] = more[n+1]
	}
	return value
}

func TestColumnFor(t *testing.T) {
	asked := meta(coordinatorKey, slot("agent-a", "Decide"))
	tests := []struct {
		name   string
		issue  model.Issue
		viewer *model.AttentionViewer
		want   string
	}{
		{"a plain issue", columnIssue(), nil, "open"},
		{"closed", columnIssue(closedIssue), nil, "done"},
		{"owned", columnIssue(owner("agent-a")), nil, "in-progress"},
		{"owned, claim not yet run out", columnIssue(owner("agent-a"), expires(columnsNow.Add(time.Hour))), nil, "in-progress"},
		{"owned, claim run out", columnIssue(owner("agent-a"), expires(columnsNow.Add(-time.Hour))), nil, "open"},
		{"owned and stuck", columnIssue(owner("agent-a"), meta("work.attention", "stuck")), nil, "attention"},
		{"labelled for review", columnIssue(labelled("needs-review")), nil, "attention"},
		{"attention ok", columnIssue(meta("work.attention", "ok")), nil, "open"},
		{"a request, no viewer", columnIssue(asked), nil, "attention"},
		{"the same request for another inbox", columnIssue(asked), &model.AttentionViewer{Actor: "reviewer", Inbox: "reviewer"}, "open"},
		{"the same request for its inbox", columnIssue(asked), &model.AttentionViewer{Actor: "coordinator", Inbox: "coordinator"}, "attention"},
		{"closed and stuck", columnIssue(closedIssue, meta("work.attention", "stuck")), nil, "done"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := model.ColumnFor(tt.issue, columnsNow, tt.viewer); got != tt.want {
				t.Errorf("column %q, want %q", got, tt.want)
			}
		})
	}
}

func TestColumnTitlesAndOrder(t *testing.T) {
	var got [][2]string
	for _, id := range model.BoardColumnOrder {
		got = append(got, [2]string{id, model.ColumnTitle(id)})
	}
	want := [][2]string{{"open", "Open"}, {"in-progress", "In progress"}, {"attention", "Needs attention"}, {"done", "Closed"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("columns %v, want %v", got, want)
	}
}

func TestPlanBoardMove(t *testing.T) {
	waiting := columnIssue(owner("agent-a"), labelled("needs-review", "bug"), meta(
		"work.attention", "needs-human", "work.attention_msg", "Pick one",
		coordinatorKey, slot("agent-a", "Decide"),
		reviewerKey, slot("agent-a", "Done", "kind", "reply"),
		"other", "kept"))
	asked := columnIssue(labelled("needs-review"), meta(coordinatorKey, slot("agent-a", "Decide"), reviewerKey, slot("agent-a", "Please check")))
	staleSignals := columnIssue(closedIssue, labelled("needs-review"), meta("work.attention", "stuck", "work.attention_msg", "Old blocker", coordinatorKey, slot("agent-a", "Decide")))
	reviewer := &model.AttentionViewer{Actor: "reviewer", Inbox: "reviewer"}
	clearAll := func(attention any, extra ...string) map[string]any {
		m := map[string]any{"work.attention": attention, "work.attention_msg": nil, coordinatorKey: nil}
		for _, key := range extra {
			m[key] = nil
		}
		return m
	}
	tests := []struct {
		name   string
		issue  model.Issue
		target string
		viewer *model.AttentionViewer
		want   model.BoardMovePlan
		ok     bool
	}{
		{"claim a plain issue", columnIssue(), "in-progress", nil, model.BoardMovePlan{Claim: true}, true},
		{"release an owned issue", columnIssue(owner("agent-a")), "open", nil, model.BoardMovePlan{Release: true}, true},
		{"claim a blocked issue", columnIssue(), "in-progress", nil, model.BoardMovePlan{Claim: true}, true},
		{"nothing moves into attention", columnIssue(owner("agent-a")), "attention", nil, model.BoardMovePlan{}, false},
		{"waiting to in progress", waiting, "in-progress", nil,
			model.BoardMovePlan{Metadata: clearAll("ok"), RemoveLabels: []string{"needs-review"}}, true},
		{"waiting to open", waiting, "open", nil,
			model.BoardMovePlan{Metadata: clearAll(nil), RemoveLabels: []string{"needs-review"}, Release: true}, true},
		{"asked to in progress", asked, "in-progress", reviewer,
			model.BoardMovePlan{Metadata: map[string]any{reviewerKey: nil}, RemoveLabels: []string{"needs-review"}, Claim: true}, true},
		{"owned to done", columnIssue(owner("agent-a")), "done", nil, model.BoardMovePlan{Close: true}, true},
		{"closed and owned to open", columnIssue(closedIssue, owner("agent-a")), "open", nil, model.BoardMovePlan{Reopen: true, Release: true}, true},
		{"closed and owned to in progress", columnIssue(closedIssue, owner("agent-a")), "in-progress", nil, model.BoardMovePlan{Reopen: true}, true},
		{"closed, no owner, to in progress", columnIssue(closedIssue), "in-progress", nil, model.BoardMovePlan{Reopen: true, Claim: true}, true},
		{"closed with stale signals to in progress", staleSignals, "in-progress", nil,
			model.BoardMovePlan{Reopen: true, Metadata: clearAll("ok"), RemoveLabels: []string{"needs-review"}, Claim: true}, true},
		{"closed, plain, to open", columnIssue(closedIssue), "open", nil, model.BoardMovePlan{Reopen: true}, true},
		{"plain to open", columnIssue(), "open", nil, model.BoardMovePlan{}, false},
		{"closed to done", columnIssue(closedIssue), "done", nil, model.BoardMovePlan{}, false},
		{"attention to done closes only", columnIssue(labelled("needs-review")), "done", nil, model.BoardMovePlan{Close: true}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := model.PlanBoardMove(tt.issue, tt.target, columnsNow, tt.viewer)
			if ok != tt.ok || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("plan %#v (offered %v), want %#v (offered %v)", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestMoveTargets(t *testing.T) {
	if got := model.MoveTargets(columnIssue(), columnsNow, nil); !slices.Equal(got, []string{"in-progress", "done"}) {
		t.Errorf("targets of a plain issue %v", got)
	}
	if got := model.MoveTargets(columnIssue(labelled("needs-review")), columnsNow, nil); !slices.Equal(got, []string{"open", "in-progress", "done"}) {
		t.Errorf("targets of an issue to review %v", got)
	}
}

func TestAttentionReasons(t *testing.T) {
	type reason struct{ Kind, Text, Key string }
	of := func(issue model.Issue, viewer *model.AttentionViewer) []reason {
		var out []reason
		for _, r := range model.AttentionReasons(issue, viewer) {
			out = append(out, reason{r.Kind, r.Text, r.Key})
		}
		return out
	}
	coordinator := &model.AttentionViewer{Actor: "coordinator", Inbox: "coordinator"}
	tests := []struct {
		name   string
		issue  model.Issue
		viewer *model.AttentionViewer
		want   []reason
	}{
		{"a signal with a message", columnIssue(meta("work.attention", "stuck", "work.attention_msg", "CI token expired")), nil, []reason{{"stuck", "Stuck: CI token expired", ""}}},
		{"a signal with no message", columnIssue(meta("work.attention", "needs-human")), nil, []reason{{"needs-human", "Needs a human", ""}}},
		{"ok is no reason", columnIssue(meta("work.attention", "ok")), nil, nil},
		{"busy is no reason", columnIssue(meta("work.attention", "busy")), nil, nil},
		{"a closed issue has none", columnIssue(closedIssue, meta("work.attention", "stuck"), labelled("needs-review")), nil, nil},
		{"decoding", columnIssue(meta(coordinatorKey, slot("agent-a", "Please decide on the schema"), leadKey, slot("agent-b", "Check the repro", "teammate", "tester"))), nil, []reason{
			{"request", "Request to coordinator from agent-a: Please decide on the schema", coordinatorKey},
			{"request", "Request to lead/reviewer-1 from agent-b/tester: Check the repro", leadKey}}},
		{"reply reports are skipped", columnIssue(meta(coordinatorKey, slot("agent-a", "ok", "kind", "confirm"), leadKey, slot("system", "Deadline reached: 2026-11-04", "kind", "deadline_on"))), nil, []reason{
			{"request", "Request to lead/reviewer-1 from system: Deadline reached: 2026-11-04", leadKey}}},
		{"the viewer's inbox", columnIssue(meta(coordinatorKey, slot("agent-a", "one"), leadKey, slot("coordinator", "two"))), coordinator, []reason{
			{"request", "Request to coordinator from agent-a: one", coordinatorKey}}},
		{"a teammate sharing the viewer's account counts", columnIssue(meta(coordinatorKey, slot("coordinator", "plan it", "teammate", "planner"))), coordinator, []reason{
			{"request", "Request to coordinator from coordinator/planner: plan it", coordinatorKey}}},
		{"malformed slots", columnIssue(meta(coordinatorKey, "text", leadKey, slot("agent-b", "   "), "notify.!!!", slot("a", "m"))), nil, nil},
		{"the label", columnIssue(labelled("bug", "needs-review")), nil, []reason{{"needs-review", "Needs review", ""}}},
		{"several reasons", columnIssue(labelled("needs-review"), meta("work.attention", "needs-human", coordinatorKey, slot("agent-a", "Decide"))), nil, []reason{
			{"needs-human", "Needs a human", ""}, {"request", "Request to coordinator from agent-a: Decide", coordinatorKey}, {"needs-review", "Needs review", ""}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := of(tt.issue, tt.viewer); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("reasons %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAttentionReasonsOfAViewerWithoutAnInboxCountEveryInboxButItsOwnRequests(t *testing.T) {
	issue := columnIssue(meta(coordinatorKey, slot("agent-a", "one"), leadKey, slot("coordinator", "two")))
	keys := func(viewer *model.AttentionViewer) []string {
		var out []string
		for _, r := range model.AttentionReasons(issue, viewer) {
			out = append(out, r.Key)
		}
		return out
	}
	if got := keys(&model.AttentionViewer{Actor: "coordinator"}); !slices.Equal(got, []string{coordinatorKey}) {
		t.Errorf("an actor with no inbox: %v, want the request it did not send", got)
	}
	if got := keys(&model.AttentionViewer{Actor: "kata-web"}); !slices.Equal(got, []string{coordinatorKey, leadKey}) {
		t.Errorf("another actor with no inbox: %v, want both", got)
	}
}

func TestAttentionGroups(t *testing.T) {
	title := func(title string, opts ...func(*model.Issue)) model.Issue {
		issue := columnIssue(opts...)
		issue.Title, issue.UID = title, title
		return issue
	}
	review := title("review", labelled("needs-review"))
	quiet := title("quiet")
	request := title("request", meta(coordinatorKey, slot("agent-a", "Decide")))
	both := title("both", labelled("needs-review"), meta("work.attention", "stuck"))
	human := title("human", meta("work.attention", "needs-human"))
	groups := model.AttentionGroups([]model.Issue{review, quiet, request, both, human}, nil)
	type group struct {
		Title  string
		Issues []string
	}
	var got []group
	for _, g := range groups {
		var uids []string
		for _, i := range g.Issues {
			uids = append(uids, i.UID)
		}
		got = append(got, group{g.Title, uids})
	}
	want := []group{{"Stuck", []string{"both"}}, {"Needs a human", []string{"human"}}, {"Requests", []string{"request"}}, {"Needs review", []string{"review"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("groups %v, want %v", got, want)
	}

	p0, p3 := int64(0), int64(3)
	low := title("low", meta("work.attention", "stuck"), func(i *model.Issue) { i.Priority = &p3 })
	high := title("high", meta("work.attention", "stuck"), func(i *model.Issue) { i.Priority = &p0 })
	sorted := model.AttentionGroups([]model.Issue{low, high}, nil)
	if len(sorted) != 1 || sorted[0].Issues[0].UID != "high" || sorted[0].Issues[1].UID != "low" {
		t.Errorf("a group sorts by priority: %+v", sorted)
	}
	if none := model.AttentionGroups([]model.Issue{quiet}, nil); len(none) != 0 {
		t.Errorf("a quiet issue makes groups %v", none)
	}
}

func TestBoardColumnsSortAndPage(t *testing.T) {
	m, _ := model.Update(model.Model{}, model.Start{Workspace: "/repo"})
	m, _ = model.Update(m, model.ResizeMsg{Cols: 160})
	project := model.Project{ID: 7, UID: "p", Name: "work"}
	p0, p1 := int64(0), int64(1)
	at := func(day int) *time.Time { t := time.Date(2026, 10, day, 12, 0, 0, 0, time.UTC); return &t }
	updated := func(hour int) time.Time { return time.Date(2026, 6, 1, hour, 0, 0, 0, time.UTC) }
	quietNew := columnIssue(func(i *model.Issue) { i.UID, i.Priority, i.UpdatedAt = "quiet-new", &p1, updated(5) })
	busy := columnIssue(func(i *model.Issue) { i.UID, i.Priority, i.CommentCount, i.UpdatedAt = "busy", &p1, 7, updated(1) })
	urgent := columnIssue(func(i *model.Issue) { i.UID, i.Priority, i.UpdatedAt = "urgent", &p0, updated(1) })
	none := columnIssue(func(i *model.Issue) { i.UID, i.UpdatedAt = "none", updated(9) })
	older := columnIssue(closedIssue, func(i *model.Issue) { i.UID, i.ClosedAt = "older", at(1) })
	newer := columnIssue(closedIssue, func(i *model.Issue) { i.UID, i.ClosedAt = "newer", at(2) })
	snapshot := model.Snapshot{Issues: []model.Issue{quietNew, none, older, busy, newer, urgent}, Catalog: []model.CatalogProject{{Project: project}}}
	m, _ = loadFirst(m, model.ProjectLoaded{Project: project}, model.SnapshotLoaded{Snapshot: snapshot, LocalDate: "2026-10-08", TimeZone: "UTC"})
	uids := func(c model.BoardColumn) []string {
		var out []string
		for _, card := range c.Cards {
			out = append(out, card.Issue.UID)
		}
		return out
	}
	columns := m.BoardColumns()
	if got := uids(columns[0]); !slices.Equal(got, []string{"urgent", "busy", "quiet-new", "none"}) {
		t.Errorf("Open sorts %v, want priority, then comments, then recency", got)
	}
	if got := uids(columns[3]); !slices.Equal(got, []string{"newer", "older"}) {
		t.Errorf("Done sorts %v, want newest closed first", got)
	}
}

func TestAViewerWithNoInboxMatchesNoRequest(t *testing.T) {
	forSomeone := columnIssue(meta(leadKey, slot("agent-b", "for lead")))
	viewer := &model.AttentionViewer{Actor: "dana", NoInbox: true}
	if got := model.AttentionReasons(forSomeone, viewer); len(got) != 0 {
		t.Errorf("reasons %v for a viewer with no inbox, want none", got)
	}
	if column := model.ColumnFor(forSomeone, columnsNow, viewer); column != "open" {
		t.Errorf("column %q, want open", column)
	}
	plan, _ := model.PlanBoardMove(columnIssue(meta(leadKey, slot("agent-b", "x")), owner("agent-a")), "open", columnsNow, viewer)
	if len(plan.Metadata) != 0 {
		t.Errorf("a move deletes %v, want no request key", plan.Metadata)
	}
}

// boardOf is the Board of a Project holding snapshot, on a v0.25 daemon when total is set.
func boardOf(t *testing.T, snapshot model.Snapshot) model.Model {
	t.Helper()
	m, _ := model.Update(model.Model{}, model.Start{Workspace: "/repo"})
	m, _ = model.Update(m, model.ResizeMsg{Cols: 160})
	project := model.Project{ID: 7, UID: "p", Name: "work"}
	snapshot.Catalog = []model.CatalogProject{{Project: project}}
	m, _ = loadFirst(m, model.ProjectLoaded{Project: project}, model.SnapshotLoaded{Snapshot: snapshot, LocalDate: "2026-10-08", TimeZone: "UTC"})
	m, _ = model.Update(m, model.KeyMsg{Chord: "b"})
	return m
}

func cardUIDs(c model.BoardColumn) []string {
	var out []string
	for _, card := range c.Cards {
		out = append(out, card.Issue.UID)
	}
	return out
}

func TestABlockedIssueKeepsTheColumnItsStateGives(t *testing.T) {
	blocked := columnIssue(func(i *model.Issue) { i.UID = "blocked" })
	ownedBlocked := columnIssue(owner("agent-a"), func(i *model.Issue) { i.UID = "owned-blocked" })
	blocker := columnIssue(func(i *model.Issue) { i.UID = "blocker" })
	m := boardOf(t, model.Snapshot{Issues: []model.Issue{blocked, ownedBlocked, blocker}, Links: []model.Link{
		{Type: "blocks", FromIssueUID: "blocker", ToIssueUID: "blocked"}, {Type: "blocks", FromIssueUID: "blocker", ToIssueUID: "owned-blocked"}}})
	columns := m.BoardColumns()
	if got := cardUIDs(columns[0]); !slices.Contains(got, "blocked") || slices.Contains(got, "owned-blocked") {
		t.Errorf("Open holds %v, want the blocked Issue and not the owned one", got)
	}
	if got := cardUIDs(columns[1]); !slices.Equal(got, []string{"owned-blocked"}) {
		t.Errorf("In progress holds %v, want the owned blocked Issue", got)
	}
}

func TestServerPagedDoneKeepsEveryClosedCardAboveTheLocalLimit(t *testing.T) {
	var issues []model.Issue
	for i := range 35 {
		at := time.Date(2026, 9, 1, 0, i, 0, 0, time.UTC)
		issues = append(issues, columnIssue(closedIssue, func(is *model.Issue) { is.UID, is.ClosedAt = "c"+string(rune('A'+i)), &at }))
	}
	m := boardOf(t, model.Snapshot{Issues: issues, ClosedTotal: new(int64(90))})
	done := m.BoardColumns()[3]
	if len(done.Cards) != 35 || done.Total != 90 || !done.ServerPaged {
		t.Errorf("Done shows %d of %d (server paged %v), want 35 of 90 kept above the local limit of 30", len(done.Cards), done.Total, done.ServerPaged)
	}
	local := boardOf(t, model.Snapshot{Issues: issues})
	if d := local.BoardColumns()[3]; len(d.Cards) != 30 || d.Total != 35 || d.ServerPaged {
		t.Errorf("without a total Done shows %d of %d, want 30 of 35", len(d.Cards), d.Total)
	}
}

func TestFractionalSecondsOrderByTheirValue(t *testing.T) {
	early, late := time.Date(2026, 10, 1, 12, 0, 0, 100_000_000, time.UTC), time.Date(2026, 10, 1, 12, 0, 0, 110_000_000, time.UTC)
	mk := func(uid string, at time.Time) model.Issue {
		return columnIssue(func(i *model.Issue) { i.UID, i.UpdatedAt = uid, at })
	}
	closed := func(uid string, at time.Time) model.Issue {
		return columnIssue(closedIssue, func(i *model.Issue) { i.UID, i.ClosedAt, i.UpdatedAt = uid, &at, at })
	}
	m := boardOf(t, model.Snapshot{Issues: []model.Issue{mk("older", early), mk("newer", late), closed("earlier", early), closed("later", late)}})
	columns := m.BoardColumns()
	if got := cardUIDs(columns[0]); !slices.Equal(got, []string{"newer", "older"}) {
		t.Errorf("Open %v, want newer first", got)
	}
	if got := cardUIDs(columns[3]); !slices.Equal(got, []string{"later", "earlier"}) {
		t.Errorf("Done %v, want later first", got)
	}
}
