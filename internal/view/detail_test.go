package view_test

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern-sdk/go/tern"
)

func detailNodes(t *testing.T, issue model.Issue) shown {
	t.Helper()
	m := apply(browsing(), detailOf(issue))
	return render(t, m)
}

func tabLabels(nodes shown) []string {
	var labels []string
	for tab := range model.TabCount {
		labels = append(labels, text(nodes[view.DetailActivityID+".tabs.tab"+strconv.Itoa(int(tab))]))
	}
	return labels
}

// detailWithActivity is alpha with 2 comments, 3 events (the created one is not listed, so Events shows 2) and 1 Link.
func detailWithActivity(tab model.ActivityTab) model.Model {
	at := time.Date(2026, 10, 8, 18, 5, 5, 0, time.UTC)
	selected := &model.IssueDetailData{Issue: &alpha,
		Comments: []model.Comment{{UID: "c1", Author: "dana", CreatedAt: at, Body: "first"}, {UID: "c2", Author: "dana", CreatedAt: at, Body: "second"}},
		History:  []model.Event{{UID: "e1", Actor: "dana", Type: "issue.created", Payload: `{}`, CreatedAt: at}, {UID: "e2", Actor: "dana", Type: "issue.reopened", Payload: `{}`, CreatedAt: at}, {UID: "e3", Actor: "dana", Type: "issue.reopened", Payload: `{}`, CreatedAt: at}},
		Links:    []model.Link{{ID: 7, FromIssueUID: "alpha", ToIssueUID: "beta", ToQualifiedID: "work#bbbb", Type: "related"}},
	}
	return apply(withZone(browsing()), model.DetailLoaded{UID: "alpha", Selected: selected}, model.ActivityTabMsg{Tab: tab})
}

func TestActivityTabsShowCountsAndMarkTheActiveOne(t *testing.T) {
	counts := [model.TabCount]int{model.TabComments: 2, model.TabEvents: 2, model.TabLinks: 1, model.TabAttachments: 0}
	for active := range model.TabCount {
		tt := struct {
			tab  model.ActivityTab
			want []string
		}{active, nil}
		for tab := range model.TabCount {
			label := tab.String()
			if counts[tab] > 0 {
				label = fmt.Sprintf("%s %d", tab, counts[tab])
			}
			tt.want = append(tt.want, label)
		}
		nodes := render(t, detailWithActivity(tt.tab))
		if got := tabLabels(nodes); !slices.Equal(got, tt.want) {
			t.Errorf("tab %v: labels %v, want %v", tt.tab, got, tt.want)
		}
		for tab := range model.TabCount {
			n := nodes[view.DetailActivityID+".tabs.tab"+strconv.Itoa(int(tab))]
			style := spansOf(n.P)[0][1]
			if (tab == tt.tab) != strings.Contains(style, "accent") {
				t.Errorf("tab %v active=%v is styled %q", tab, tab == tt.tab, style)
			}
			if role, _ := n.P["role"].(string); (tab == tt.tab) != strings.Contains(role, view.ActiveTabRole) {
				t.Errorf("tab %v active=%v has role %q", tab, tab == tt.tab, role)
			}
			if click := n.P["actions"].(map[string]any)["click"]; click != view.ActivityTabClick(tab) {
				t.Errorf("tab %v click %v", tab, click)
			}
		}
	}
}

func TestOnlyTheActiveTabsRowsRender(t *testing.T) {
	for _, tt := range []struct {
		tab  model.ActivityTab
		rows []string
	}{
		{model.TabComments, []string{"c1", "c2"}},
		{model.TabEvents, []string{"e3", "e2"}}, // the snapshot lists History newest first; the created event is not a row
		{model.TabLinks, []string{"group-related", "7"}},
	} {
		nodes := render(t, detailWithActivity(tt.tab))
		var got []string
		for _, c := range nodes[view.DetailActivityID].C {
			if id := strings.TrimPrefix(c.ID, view.DetailActivityID+"."); id != "tabs" {
				got = append(got, id)
			}
		}
		if !slices.Equal(got, tt.rows) {
			t.Errorf("tab %v renders %v, want %v", tt.tab, got, tt.rows)
		}
	}
}

func TestEmptyActivityTabsSaySo(t *testing.T) {
	for tab := range model.TabCount {
		want := map[model.ActivityTab]string{
			model.TabComments:    "No comments" + "Press C to add one.",
			model.TabEvents:      "No events" + "Events appear as the Issue changes.",
			model.TabLinks:       "No links" + "Press B or L to add one.",
			model.TabAttachments: "No attachments" + "Press @ to attach a file.",
		}[tab]
		nodes := render(t, apply(browsing(), model.ActivityTabMsg{Tab: tab}))
		if got := text(nodes[view.DetailActivityID+".empty.title"]) + text(nodes[view.DetailActivityID+".empty.hint"]); got != want {
			t.Errorf("tab %v says %q, want %q", tab, got, want)
		}
	}
}

func TestDetailBadgesAndChipsAreToned(t *testing.T) {
	p1, p3 := int64(1), int64(3)
	for _, tt := range []struct {
		name             string
		issue            model.Issue
		status, priority string
	}{
		{"open P1", model.Issue{UID: "a", ShortID: "aaaa", Title: "A", Status: "open", Priority: &p1, Labels: []string{"bug", "ui"}}, "", "user"},
		{"closed P3", model.Issue{UID: "a", ShortID: "aaaa", Title: "A", Status: "closed", Priority: &p3, Labels: []string{"bug", "ui"}}, "muted", "info"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := apply(browsing(), model.DetailLoaded{UID: "alpha", Selected: &model.IssueDetailData{Issue: &tt.issue}})
			nodes := render(t, m)
			props := view.DetailContentID + ".properties"
			if n := nodes[view.DetailContentID+".properties.facts.left.status.v"]; fmt.Sprint(n.P["tone"]) != fmt.Sprint(orNil(tt.status)) || text(n) != tt.issue.Status {
				t.Errorf("status badge: %v", n)
			}
			if n := nodes[props+".facts.left.priority.v"]; n.P["tone"] != tt.priority || !strings.HasPrefix(text(n), "P") {
				t.Errorf("priority badge: %v", n)
			}
			labels := props + ".facts.left.labels.v"
			for _, l := range tt.issue.Labels {
				if n, ok := nodes[labels+".label-"+l]; !ok || text(n) != l {
					t.Errorf("label chip %s: %v", l, n)
				}
			}
		})
	}
}

// orNil is the value a node's tone prop holds for tone: an empty tone is left out of the wire node.
func orNil(tone string) any {
	if tone == "" {
		return nil
	}
	return tone
}

func TestDetailHeaderIsTheTitleAndStatusWithoutButtonsOrBodyHeading(t *testing.T) {
	nodes := detailNodes(t, alpha)
	if got := text(nodes[view.DetailContentID+".heading.title"]); got != "#aaaa Alpha" {
		t.Errorf("title %q, want %q", got, "#aaaa Alpha")
	}
	if status := nodes[view.DetailContentID+".properties.facts.left.status.v"]; text(status) != "open" || status.P["tone"] != nil {
		t.Errorf("status in the panel: %v", status)
	}
	heading := nodes[view.DetailContentID+".heading"]
	if len(heading.C) != 1 || text(heading.C[0]) != "#aaaa Alpha" {
		t.Errorf("heading is not the title alone (the status is the panel's): %v", heading.C)
	}
	if _, ok := nodes[view.DetailContentID+".body"]; !ok {
		t.Error("the body itself is gone")
	}
}

// An Issue opened from another Project, as a related id on a Board card does, says whose it is: its id is the one the
// Board's Relationships line shows, bare inside the Project on screen and qualified everywhere else.
func TestDetailHeadingNamesTheProjectOfAnIssueOutsideTheProjectOnScreen(t *testing.T) {
	heading := func(m model.Model) string { return text(render(t, m)[view.DetailContentID+".heading.title"]) }
	far := alpha
	far.ProjectName = "kata"
	if got := heading(apply(browsing(), detailOf(alpha))); got != "#aaaa Alpha" {
		t.Errorf("an Issue of the Project on screen: %q", got)
	}
	if got := heading(apply(browsing(), detailOf(far))); got != "kata#aaaa Alpha" {
		t.Errorf("an Issue of another Project: %q", got)
	}
	m := browsing()
	m = apply(m, model.CollectionSelected{Collection: m.Collections[4]}, snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{alpha, beta}}}}, detailOf(alpha))
	if got := heading(m); got != "work#aaaa Alpha" {
		t.Errorf("in %s, which spans Projects: %q", m.Collection.Title, got)
	}
}

// Tern's scroll op reaches a List's scroller only through a node inside it, so the detail is one List
// whose single child holds everything: nothing of the detail sits outside the scroll container.
func TestDetailIsOneScrollContainerWithOneChild(t *testing.T) {
	nodes := detailNodes(t, alpha)
	if root := nodes[view.DetailScrollID]; root.K != "list" || len(root.C) != 1 || root.C[0].ID != view.DetailContentID {
		t.Fatalf("the detail scroller is %q with children %v, want one list child %s", root.K, root.C, view.DetailContentID)
	}
	for _, id := range nodes.under(view.DetailID) {
		if id != view.DetailID && id != view.DetailScrollID && !strings.HasPrefix(id, view.DetailScrollID+".") {
			t.Errorf("%s is outside the scroll container", id)
		}
	}
	for _, id := range []string{view.DetailContentID + ".heading.title", view.DetailContentID + ".properties", view.DetailContentID + ".body", view.DetailActivityID} {
		if _, ok := nodes[id]; !ok {
			t.Errorf("%s is not in the scroll container", id)
		}
	}
}

// The id is muted mono whatever the Issue's column or status: a column colour or a state colour on the id would be a second use of that colour on one surface.
func TestDetailTitleShowsTheIDMutedThenTheTitleStrong(t *testing.T) {
	readyForHuman := alpha
	readyForHuman.Labels = []string{"ready-for-human"}
	closed := alpha
	closed.Status = "closed"
	for _, tt := range []struct {
		name  string
		issue model.Issue
	}{
		{"with a label", readyForHuman},
		{"closed", closed},
		{"no label", alpha},
	} {
		t.Run(tt.name, func(t *testing.T) {
			title := detailNodes(t, tt.issue)[view.DetailID+".viewport.content.heading.title"]
			want := [][2]string{{"#" + tt.issue.ShortID, "muted mono"}, {" " + tt.issue.Title, "strong"}}
			if got := styled(title); !slices.Equal(got, want) {
				t.Errorf("title spans = %v, want %v", got, want)
			}
		})
	}
}

func TestDetailOwnerIsPlainTextAndLabelsAreNeutral(t *testing.T) {
	owner := "dana"
	issue := alpha
	issue.Owner = &owner
	issue.Labels = []string{"bug", "waiting"}
	props := view.DetailContentID + ".properties"
	nodes := detailNodes(t, issue)
	if n := nodes[props+".facts.left.owner.v"]; n.K != "text" || n.P["tone"] != nil || text(n) != "dana" {
		t.Errorf("owner %v", n)
	}
	if n := nodes[props+".facts.left.labels.v.label-bug"]; n.P["tone"] != "neutral" {
		t.Errorf("label %v", n)
	}
	if n := nodes[props+".facts.left.labels.v.label-waiting"]; n.P["tone"] != "neutral" {
		t.Errorf("label %v", n)
	}
	n := detailNodes(t, alpha)[props+".facts.left.owner.v"]
	if got := styled(n); text(n) != "unassigned" || len(got) != 1 || got[0][1] != "muted" {
		t.Errorf("unassigned owner %v", n)
	}
}

func TestDetailDatesAreMutedWhateverTheirDay(t *testing.T) {
	today := "2026-10-20"
	for _, tt := range []struct {
		name                  string
		status, calendar      string
		scheduled, deadline   string
		wantSched, wantDeadln string
	}{
		{"overdue and passed", "open", today, "2026-10-10", "2026-10-10", "muted", "muted"},
		{"today", "open", today, today, today, "muted", "muted"},
		{"tomorrow", "open", today, "2026-10-21", "2026-10-21", "muted", "muted"},
		{"later", "open", today, "2026-10-22", "2026-10-22", "muted", "muted"},
		{"closed", "closed", today, "2026-10-10", "2026-10-10", "muted", "muted"},
		{"calendar unknown", "open", "", "2026-10-10", "2026-10-10", "muted", "muted"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			issue := alpha
			issue.Status = tt.status
			issue.ScheduledOnDate, issue.DeadlineOnDate = &tt.scheduled, &tt.deadline
			m := apply(browsing(), detailOf(issue))
			m.Calendar = model.NewPaneCalendar(tt.calendar, "UTC", "")
			nodes := render(t, m)
			props := view.DetailContentID + ".properties"
			if n := nodes[props+".facts.left.scheduled.v"]; n.P["tone"] != tt.wantSched || text(n) != tt.scheduled {
				t.Errorf("scheduled %v, want %s %s", n, tt.wantSched, tt.scheduled)
			}
			if n := nodes[props+".facts.left.deadline.v"]; n.P["tone"] != tt.wantDeadln || text(n) != tt.deadline {
				t.Errorf("deadline %v, want %s %s", n, tt.wantDeadln, tt.deadline)
			}
		})
	}
}

func TestCommentsAreCardsWithTheAuthorAndTheTimeApart(t *testing.T) {
	processZoneIsUTC(t)
	card := render(t, detailWithActivity(model.TabComments))[view.DetailActivityID+".c1"]
	if card.K != "card" || card.P["variant"] != "bare" {
		t.Fatalf("c1 is %s %v, want a bare card", card.K, card.P["variant"])
	}
	want := [][2]string{{"dana", "strong"}, {" · ", "muted"}, {"2026-10-09 03:05", "muted mono"}} // the model zone, not the process zone
	var got [][2]string
	for _, span := range card.P["head"].([]any) {
		f := span.(map[string]any)
		style, _ := f["s"].(string)
		got = append(got, [2]string{f["t"].(string), style})
	}
	if !slices.Equal(got, want) {
		t.Errorf("c1 head = %v, want %v", got, want)
	}
}

func TestEventsAreOneCompactLine(t *testing.T) {
	processZoneIsUTC(t)
	card := render(t, detailWithActivity(model.TabEvents))[view.DetailActivityID+".e2"]
	if card.P["head"] != nil || len(card.C) != 1 {
		t.Fatalf("event card head %v with %d children, want no head and one line", card.P["head"], len(card.C))
	}
	nodes := render(t, detailWithActivity(model.TabEvents))
	if got, want := text(nodes[view.DetailActivityID+".e2.row.time"]), "2026-10-09 03:05"; got != want {
		t.Errorf("event time = %q, want %q", got, want)
	}
	if got, want := text(nodes[view.DetailActivityID+".e2.row.heading"]), "dana reopened"; got != want {
		t.Errorf("event line = %q, want %q", got, want)
	}
}

func TestClosedIssueBadgeCarriesTheCloseReason(t *testing.T) {
	reason := "done"
	issue := model.Issue{UID: "alpha", ShortID: "aaaa", Title: "A", Status: "closed", ProjectName: "work", ClosedReason: &reason}
	nodes := render(t, apply(browsing(), detailOf(issue)))
	if status := nodes[view.DetailContentID+".properties.facts.left.status.v"]; text(status) != "closed · done" || status.P["tone"] != "muted" {
		t.Errorf("closed status: %v", status)
	}
}

func TestPropertiesAreOneNameGridInOrder(t *testing.T) {
	processZoneIsUTC(t)
	p1, owner, reason, day := int64(1), "dana", "done", "2026-11-01"
	at := time.Date(2026, 10, 8, 18, 5, 5, 0, time.UTC)
	issue := model.Issue{UID: "alpha", ShortID: "aaaa", Title: "A", Status: "closed", ProjectName: "work", Author: "ann", Revision: 4,
		CreatedAt: at, UpdatedAt: at, Priority: &p1, Owner: &owner, ClosedReason: &reason, ScheduledOnDate: &day, Metadata: map[string]any{"deadline_on": day}, Labels: []string{"bug"}}
	links := []model.Link{{ID: 1, Type: "parent", FromIssueUID: "alpha", FromQualifiedID: "work#aaaa", ToIssueUID: "up", ToQualifiedID: "work#up"},
		{ID: 2, Type: "parent", FromIssueUID: "k1", FromStatus: "open", ToIssueUID: "alpha"},
		{ID: 3, Type: "parent", FromIssueUID: "k2", FromStatus: "closed", ToIssueUID: "alpha"}}
	nodes := render(t, apply(withZone(browsing()), model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}}, snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{issue}, Links: links}}},
		model.DetailLoaded{UID: "alpha", Selected: &model.IssueDetailData{Issue: &issue, Links: links}}))
	props := nodes[view.DetailContentID+".properties"]
	keys := factKeys(nodes)
	want := []string{"Status", "Priority", "Owner", "Labels", "Scheduled", "Deadline", "Parent", "Children", "Created", "Updated"}
	if !slices.Equal(keys, want) {
		t.Errorf("keys %v, want %v", keys, want)
	}
	when := at.In(tokyo).Format("2006-01-02 15:04")
	if got, want := text(nodes[props.ID+".facts.right.created.v"]), "ann · "+when; got != want {
		t.Errorf("Created %q, want %q", got, want)
	}
	if got := text(nodes[props.ID+".facts.right.updated.v"]); got != when {
		t.Errorf("Updated %q, want %q", got, when)
	}
	if got := text(nodes[props.ID+".facts.right.children.v"]); got != "1 of 2 open" {
		t.Errorf("Children %q", got)
	}
	if got := text(nodes[props.ID+".facts.left.deadline.v"]); got != day {
		t.Errorf("metadata-only Deadline %q, want %q", got, day)
	}
	if n := nodes[props.ID+".facts.left.priority.v"]; n.P["tone"] != "user" || text(n) != "P1" {
		t.Errorf("priority %v", n)
	}
	bare := render(t, apply(browsing(), detailOf(model.Issue{UID: "alpha", ShortID: "aaaa", Title: "A", Status: "open", ProjectName: "work", Revision: 2})))
	if want := []string{"Status", "Priority", "Owner", "Labels", "Created", "Updated"}; !slices.Equal(factKeys(bare), want) {
		t.Errorf("bare keys %v, want %v", factKeys(bare), want)
	}
}

// factKeys are the keys of the facts panel in reading order: the left column, then the right one.
func factKeys(nodes shown) []string {
	var keys []string
	for _, col := range []string{"left", "right"} {
		for _, row := range nodes[view.DetailContentID+".properties.facts."+col].C {
			if key, ok := nodes[row.ID+".k"]; ok {
				keys = append(keys, text(key))
			}
		}
	}
	return keys
}

func TestLeadingParentSectionIsHiddenOnlyWhenItNamesTheParent(t *testing.T) {
	links := []model.Link{{ID: 1, Type: "parent", FromIssueUID: "kid", FromQualifiedID: "work#kidd", ToIssueUID: "up", ToQualifiedID: "work#upup"}}
	bodyText := func(issue model.Issue, links []model.Link) string {
		nodes := render(t, apply(browsing(), model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}}, snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{issue}, Links: links}}},
			model.DetailLoaded{UID: "kid", Selected: &model.IssueDetailData{Issue: &issue, Links: links}}))
		return text(nodes[view.DetailContentID+".body"])
	}
	kid := func(body string) model.Issue {
		return model.Issue{UID: "kid", ShortID: "kidd", Title: "K", Status: "open", ProjectName: "work", Revision: 1, Body: body}
	}
	if got := bodyText(kid("## Parent\n\nupup\n\n## What\n\nbuild it"), links); got != "## What\n\nbuild it" {
		t.Errorf("section naming the parent: body %q", got)
	}
	other := "## Parent\n\nsomething else\n\n## What\n\nbuild it"
	if got := bodyText(kid(other), links); got != other {
		t.Errorf("section naming another Issue: body %q", got)
	}
	named := "## Parent\n\nupup\n\n## What\n\nbuild it"
	if got := bodyText(kid(named), nil); got != named {
		t.Errorf("no parent: body %q", got)
	}
}

func TestParentSectionMatchingAndEmptyBody(t *testing.T) {
	links := []model.Link{{ID: 1, Type: "parent", FromIssueUID: "kid", FromQualifiedID: "work#kidd", ToIssueUID: "up", ToQualifiedID: "work#upup"}}
	bodyText := func(body string) string {
		issue := model.Issue{UID: "kid", ShortID: "kidd", Title: "K", Status: "open", ProjectName: "work", Revision: 1, Body: body}
		nodes := render(t, apply(browsing(), model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}}, snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{issue}, Links: links}}},
			model.DetailLoaded{UID: "kid", Selected: &model.IssueDetailData{Issue: &issue, Links: links}}))
		if _, ok := nodes[view.DetailContentID+".body.title"]; ok {
			return text(nodes[view.DetailContentID+".body.title"]) + text(nodes[view.DetailContentID+".body.hint"])
		}
		return text(nodes[view.DetailContentID+".body"])
	}
	for body, want := range map[string]string{
		"## Parent\n\nupup":                    "No bodyPress E to write one.",
		"## Parent\n\n#upup\n\n## What\n\nx":   "## What\n\nx",
		"## Parent\n\nwork#upup\n\n## What":    "## What",
		"## Parent\n\nupupxyz\n\n## What\n\nx": "## Parent\n\nupupxyz\n\n## What\n\nx",
		"## Parental notes\n\nupup":            "## Parental notes\n\nupup",
	} {
		if got := bodyText(body); got != want {
			t.Errorf("body %q: got %q, want %q", body, got, want)
		}
	}
}

// The app reveals this node after an Activity tab switch; Tern ends the program if it is not drawn.
func TestActivityRevealTargetIsDrawnOnEveryTab(t *testing.T) {
	models := map[string]model.Model{"empty Events": apply(browsing(), model.ActivityTabMsg{Tab: model.TabEvents})}
	for tab := range model.TabCount {
		models[fmt.Sprint("tab ", tab)] = detailWithActivity(tab)
	}
	for name, m := range models {
		id := view.ActivityRevealID(m)
		if _, drawn := render(t, m)[id]; id == "" || !drawn {
			t.Errorf("%s: reveal %q is not drawn", name, id)
		}
	}
}

// The tab switch's reveal at "start" ends a short tab at the detail's end only while Activity is the detail's last part.
func TestActivityIsTheLastPartOfTheDetail(t *testing.T) {
	parts := render(t, parenting(model.TabComments))[view.DetailContentID].C // with the children table, the one part drawn only sometimes
	if last := parts[len(parts)-1].ID; last != view.DetailActivityID {
		t.Errorf("last part of the detail is %q, want %q", last, view.DetailActivityID)
	}
}

var tokyo = time.FixedZone("JST", 9*3600)

// processZoneIsUTC sets the process zone to UTC for the test, so a model zone that leaks shows.
func processZoneIsUTC(t *testing.T) {
	t.Helper()
	saved := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = saved })
}

// withZone gives the model Tokyo's zone through a snapshot, the way the app sets it.
func withZone(m model.Model) model.Model {
	return apply(m, snap{model.SnapshotLoaded{LocalDate: "2026-10-12", TimeZone: "Asia/Tokyo", Snapshot: m.Snapshot}})
}

func ref(name, mediaType string, size float64) map[string]any {
	return map[string]any{"name": name, "media_type": mediaType, "size": size, "docbank_version": "6f1c2e8a-2222-4222-8222-000000000001"}
}

func attachmentsTab(t *testing.T, metadata map[string]any) shown {
	t.Helper()
	issue := alpha
	issue.Metadata = metadata
	return render(t, apply(browsing(), model.DetailLoaded{UID: "alpha", Selected: &model.IssueDetailData{Issue: &issue}}, model.ActivityTabMsg{Tab: model.TabAttachments}))
}

func TestAttachmentsTabIsFourthWithItsCount(t *testing.T) {
	nodes := attachmentsTab(t, map[string]any{"attachment.A1": ref("a.png", "image/png", 5), "note": "x", "tern-kata.attachment.old": map[string]any{"host": "box", "path": "/a"}})
	if got := text(nodes[view.DetailActivityID+".tabs.tab3"]); got != "Attachments 1" {
		t.Errorf("fourth tab = %q", got)
	}
	if got := text(nodes[view.DetailActivityID+".tabs.tab2"]); got != "Links" {
		t.Errorf("third tab = %q", got)
	}
}

func TestEmptyAttachmentsTabOfADaemonWithoutDocbankSaysSo(t *testing.T) {
	m := apply(browsing(), model.DetailLoaded{UID: "alpha", Selected: &model.IssueDetailData{Issue: &alpha, AttachmentsOff: true}}, model.ActivityTabMsg{Tab: model.TabAttachments})
	if got := text(render(t, m)[view.DetailActivityID+".empty.hint"]); got != model.DocbankOffMessage {
		t.Errorf("empty text = %q", got)
	}
}

func TestAttachmentRowsWithCollidingIdsGetUniqueNodeIDs(t *testing.T) {
	issue := alpha
	issue.Metadata = map[string]any{"attachment.tabs": ref("a", "text/plain", 1), "attachment.empty": ref("a", "text/plain", 1), "attachment.a": ref("a", "text/plain", 1), "attachment.a-row": ref("a", "text/plain", 1)}
	m := apply(browsing(), model.DetailLoaded{UID: "alpha", Selected: &model.IssueDetailData{Issue: &issue}}, model.ActivityTabMsg{Tab: model.TabAttachments})
	ops, err := tern.NewReconciler("test").Diff(view.Render(m, testNow))
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	var walk func(n tern.WireNode)
	walk = func(n tern.WireNode) {
		count[n.ID]++
		for _, c := range n.C {
			walk(c)
		}
	}
	for _, op := range ops {
		if op[0] == "add" {
			walk(op[4].(tern.WireNode))
		}
	}
	rows := 0
	for id, n := range count {
		if n != 1 {
			t.Errorf("node id %q appears %d times", id, n)
		}
		if strings.HasPrefix(id, view.DetailActivityID+".attachment-") {
			rows++
		}
	}
	if rows != 4 {
		t.Fatalf("attachment rows %d", rows)
	}
}

func TestAttachmentRowsShowNameMediaTypeAndSizeByName(t *testing.T) {
	nodes := attachmentsTab(t, map[string]any{
		"attachment.Z": ref("z.png", "image/png", 2048),
		"attachment.M": ref("my pic.jpg", "image/jpeg", 12),
		"attachment.A": ref("a.log", "text/plain", 5<<20),
	})
	var order []string
	for _, c := range nodes[view.DetailActivityID].C {
		if id := strings.TrimPrefix(c.ID, view.DetailActivityID+"."); id != "tabs" {
			order = append(order, id)
		}
	}
	if want := []string{model.AttachmentRowKey("A"), model.AttachmentRowKey("M"), model.AttachmentRowKey("Z")}; !slices.Equal(order, want) {
		t.Fatalf("rows %v, want %v", order, want)
	}
	for id, want := range map[string]string{"A": "a.log · text · 5.0 MB", "M": "my pic.jpg · image · 12 B", "Z": "z.png · image · 2.0 KB"} {
		if got := text(nodes[view.DetailActivityID+"."+model.AttachmentRowKey(id)]); got != want {
			t.Errorf("row %s = %q, want %q", id, got, want)
		}
	}
}

func TestDetailShowsCreationLinesForTheIssueAndItsComments(t *testing.T) {
	at := time.Date(2026, 10, 8, 18, 5, 5, 0, time.UTC)
	issue := alpha
	issue.Attribution = model.Attribution{Verification: "verified", Accountable: "alice", Source: "agent", Teammate: "bot"}
	selected := &model.IssueDetailData{Issue: &issue, Comments: []model.Comment{
		{UID: "c1", Author: "dana", CreatedAt: at, Body: "first", Attribution: model.Attribution{Verification: "pending", Source: "dana"}},
		{UID: "c2", Author: "dana", CreatedAt: at, Body: "second"},
		{UID: "c3", Author: "dana", CreatedAt: at, Body: "third", Attribution: model.Attribution{Verification: "legacy", Source: "dana", Teammate: "bot"}},
		{UID: "c4", Author: "dana", CreatedAt: at, Body: "fourth", Attribution: model.Attribution{Verification: "legacy", Source: "dana"}},
	}}
	nodes := render(t, apply(withZone(browsing()), model.DetailLoaded{UID: "alpha", Selected: selected}))
	if got := text(nodes[view.DetailContentID+".properties.creation"]); got != "creation: verified · accountable: alice · source: agent / bot" {
		t.Errorf("issue creation line %q", got)
	}
	if got := text(nodes[view.DetailActivityID+".c1.creation"]); got != "creation: pending · source: dana" {
		t.Errorf("comment creation line %q", got)
	}
	if n, ok := nodes[view.DetailActivityID+".c2.creation"]; ok {
		t.Errorf("a comment without a verification state shows %q", text(n))
	}
	if got := text(nodes[view.DetailActivityID+".c3.creation"]); got != "source: dana / bot" {
		t.Errorf("legacy comment with a teammate %q", got)
	}
	if n, ok := nodes[view.DetailActivityID+".c4.creation"]; ok {
		t.Errorf("a legacy comment by its author shows %q", text(n))
	}
	issue.Attribution = model.Attribution{Verification: "legacy", Source: issue.Author}
	nodes = render(t, apply(withZone(browsing()), model.DetailLoaded{UID: "alpha", Selected: selected}))
	if n, ok := nodes[view.DetailContentID+".properties.creation"]; ok {
		t.Errorf("a legacy Issue by its author shows %q", text(n))
	}
}

// The facts panel and the comment blocks are laid out by Tern's rows and columns and the style sheet only paints them: a rule that
// changes display, flex or grid for them depends on which of Tern's own rules wins in the build that runs it, and in a real Pane it
// lost, so the panel's text grew and its rows ran together on one line.
func TestDetailStyleSheetOnlyPaintsAndNeverLaysOut(t *testing.T) {
	for _, forbidden := range []string{"display", "grid", "flex", "contents", "float", "position"} {
		if strings.Contains(view.DocCSS, forbidden) {
			t.Errorf("DocCSS has %q", forbidden)
		}
	}
	nodes := render(t, browsing())
	if nodes[view.DetailContentID+".properties.facts"].K != "row" {
		t.Errorf("the facts are %q, want a row of two columns", nodes[view.DetailContentID+".properties.facts"].K)
	}
	narrow := render(t, detailAt(60))
	if got := narrow[view.DetailContentID+".properties.facts"].K; got != "col" {
		t.Errorf("facts in a narrow Pane are %q, want one column", got)
	}
}

// A column that is the only one on screen (a phone, or the detail alone) is a plain column and not a card. Its scroller must still
// be stretched to the room the column has, by the same style sheet rule a card column gets: without the column's role the scroller
// is as tall as the window, its end lies under the Pane's header and footer, and the last rows of the body and Activity cannot be
// scrolled into view.
func TestAloneDetailColumnFillsItsRoomLikeACardColumn(t *testing.T) {
	nodes := render(t, detailAt(60))
	if _, ok := nodes[view.DetailID]; !ok {
		t.Fatal("no detail")
	}
	if nodes[view.DetailID].K != "col" {
		t.Fatalf("the alone detail is a %q, want a plain column", nodes[view.DetailID].K)
	}
	if role, _ := nodes[view.DetailID].P["role"].(string); !strings.Contains(role, view.ColumnRole) {
		t.Errorf("the alone detail has role %q, want %q", role, view.ColumnRole)
	}
	if !strings.Contains(view.ColumnFillCSS, ".sf-col[data-role~='"+view.ColumnRole+"'] .sf-list[data-role~='"+view.FillRole+"'] > .sf-list-scroll") {
		t.Error("ColumnFillCSS has no rule that makes a plain column's scroller fill it")
	}
}

// The two columns of the facts panel wrap, so a detail narrowed below two columns puts the right one under the left.
func TestFactsPanelWrapsItsColumns(t *testing.T) {
	facts := detailNodes(t, alpha)[view.DetailContentID+".properties.facts"]
	if facts.P["wrap"] != true {
		t.Errorf("facts panel props %v, want wrap", facts.P)
	}
}

// The body does not sit against the facts panel, and the scrolled content has bottom padding above the footer.
func TestDetailSpacesTheBodyFromTheFactsAndEndsWithRoom(t *testing.T) {
	issue := alpha
	issue.Body = "Some body text."
	kids := detailNodes(t, issue)[view.DetailContentID].C
	var ids []string
	for _, c := range kids {
		ids = append(ids, c.ID)
	}
	at := func(id string) int {
		for i, got := range ids {
			if got == view.DetailContentID+"."+id {
				return i
			}
		}
		t.Fatalf("no %q in %v", id, ids)
		return -1
	}
	if p, g, b := at("properties"), at("gap-body"), at("body"); g != p+1 || b != g+1 {
		t.Errorf("order %v, want a spacer between properties and body", ids)
	}
	if !strings.Contains(view.DocCSS, "tern-kata.detailcontent'] { padding-top: 8px; padding-right: 12px; padding-bottom: 16px; }") {
		t.Error("DocCSS leaves no bottom room under the detail content")
	}
}
