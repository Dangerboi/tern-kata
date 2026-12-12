package view

import (
	"slices"
	"strings"
	"testing"

	"github.com/stencil-hq/tern-sdk/go/tern/ui"
)

func rowCols() listColumns {
	return listColumns{id: 5, owner: ownerWidth, prioShown: true, statusShown: true, kidsShown: true}
}

func flagged(flags ...string) rowParts {
	parts := rowParts{
		id:     ui.Span{T: " dddd"},
		prio:   ui.Span{T: "P1"},
		status: ui.Span{T: "open"},
		title:  "A rather long Dated title",
	}
	for _, flag := range flags {
		parts.flags = append(parts.flags, ui.Span{T: flag})
	}
	return parts
}

func labelText(row listRow) string {
	var b strings.Builder
	for _, span := range row.label {
		b.WriteString(span.T)
	}
	return b.String()
}

// The flags follow the title, and the row keeps all of them at every width: the Agent badge gives way in the style sheet, at
// Tern's real width, not here from the mono-cell estimate. layoutRow names the label children that hold it.
func TestLayoutRowKeepsTheAgentBadgeAtEveryWidthAndNamesItsSpans(t *testing.T) {
	parts := flagged("agent working", "message unread", "needs review")
	parts.agentFlags = 2
	for _, width := range []int{50, 70, 100, 200} {
		laid := layoutRow(rowCols(), width, parts)
		if text := labelText(laid); !strings.Contains(text, "agent working") || !strings.Contains(text, "message unread") || !strings.HasSuffix(text, cellGap+"needs review") {
			t.Errorf("width %d: row %q, want the title then every flag", width, text)
		}
		if want := []int{5, 6}; !slices.Equal(laid.agentAt, want) {
			t.Errorf("width %d: agent spans at %v, want %v", width, laid.agentAt, want)
		}
	}
	dated := flagged("agent working", "needs review")
	dated.agentFlags = 1
	dated.date = ui.Span{T: "due 2026-12-01"}
	if laid := layoutRow(listColumns{id: 5}, 200, dated); !slices.Equal(laid.agentAt, []int{6}) {
		t.Errorf("with a Date badge before it the agent span is at %v, want [6]", laid.agentAt)
	}
	if got := agentRoles([]int{5, 6}); got != ListAgentRole+"5 "+ListAgentRole+"6" {
		t.Errorf("agentRoles = %q", got)
	}
}

// A flagged row's title is whole at every width: Tern ellipsizes it at its real width beside the flags, where a cut made here from
// the mono-cell estimate left a few letters of it and an empty gap.
func TestLayoutRowLeavesTheTitleWholeBesideFlags(t *testing.T) {
	for _, width := range []int{70, 80, 90, 100, 200} {
		parts := flagged("needs review")
		parts.title = strings.Repeat("long ", 30)
		laid := layoutRow(rowCols(), width, parts)
		if got := laid.label[3].T; got != cellGap+parts.title {
			t.Errorf("width %d: title span %q, want the whole title", width, got)
		}
		if text := labelText(laid); !strings.HasSuffix(text, cellGap+"needs review") || strings.Contains(text, "…") {
			t.Errorf("width %d: row %q, want the whole title and the attention word", width, text)
		}
	}
}

// cellBoxCSS reaches the title as the label's fourth span (nth-child(4)), so it must stay an element: a span with no style is
// drawn as bare text and leaves the child index.
func TestLayoutRowTitleIsTheStyledFourthSpan(t *testing.T) {
	laid := layoutRow(rowCols(), 100, flagged("needs review"))
	if len(laid.label) < 4 || !strings.Contains(laid.label[3].T, "A rather long Dated title") {
		t.Fatalf("label %+v: the fourth span is not the title", laid.label)
	}
	if laid.label[3].S == "" {
		t.Error("the title span has no style, so Tern draws it as bare text and it leaves the index the CSS targets")
	}
}

func TestLayoutHeaderLabelsOnlyTheColumnsShown(t *testing.T) {
	full := layoutHeader(rowCols())
	text := labelText(full)
	for _, word := range []string{"ID", "Priority", "Status", "Title"} {
		if !strings.Contains(text, word) {
			t.Errorf("header %q lacks %q", text, word)
		}
	}
	bare := labelText(layoutHeader(listColumns{id: 5}))
	if strings.Contains(bare, "Priority") || strings.Contains(bare, "Status") {
		t.Errorf("header %q labels hidden columns", bare)
	}
	if got := strings.Fields(strings.ReplaceAll(labelText(listRow{label: layoutHeader(rowCols()).value}), "\u200b", "")); strings.Join(got, " ") != "Children Updated" {
		t.Errorf("right header %q, want Children Updated", got)
	}
}

func TestListColumnsRoleNamesHiddenColumnsAndTheDateWidth(t *testing.T) {
	role := listColumns{id: 4, date: 9}.role()
	for _, want := range []string{ListNoPrioRole, ListNoStatusRole, ListNoKidsRole, ListDateRole + "9"} {
		if !strings.Contains(role, want) {
			t.Errorf("role %q lacks %q", role, want)
		}
	}
	if role := rowCols().role(); strings.Contains(role, "tern-kata.no") {
		t.Errorf("role %q hides a column that is shown", role)
	}
}

func TestLayoutTwoLineHoldsTheDateChildrenAndOwnerAtTheEnd(t *testing.T) {
	parts := flagged("needs review")
	parts.date = ui.Span{T: "due today"}
	parts.kids, parts.owner = "1/2", "ada"
	laid := layoutTwoLine(parts)
	var meta string
	for _, span := range laid.meta {
		meta += span.T
	}
	if meta != "due today · 1/2 · ada" {
		t.Errorf("meta %q", meta)
	}
	var head string
	for _, span := range laid.head {
		head += span.T
	}
	if strings.Contains(head, "open") {
		t.Errorf("first line %q names the status of an open Issue", head)
	}
	parts.status = ui.Span{T: "closed"}
	if head := layoutTwoLine(parts).head; !strings.Contains(head[len(head)-1].T, "closed") {
		t.Errorf("first line %v lacks the closed status", head)
	}
}

// A claim with its expiry narrows the Owner column on a narrow list so every title keeps minTitleCells, down to the widest
// owner name (at most ownerMaxWidth, at least ownerWidth), which keeps its room however narrow the list. A wide list keeps
// the whole claim.
func TestFitOwnerGivesWayToTheTitle(t *testing.T) {
	cols := rowCols()
	cols.ownerShown, cols.owner = true, 32
	wide := cols
	wide.fitOwner(200, 4)
	if wide.owner != 32 {
		t.Errorf("a wide list cut its Owner column to %d", wide.owner)
	}
	room := cols.fixedCells() + displayWidth(cellGap) + minTitleCells
	narrow := cols
	narrow.fitOwner(room+12, 4)
	if narrow.owner != 12 {
		t.Errorf("a list with room for 12 owner cells has an Owner column of %d", narrow.owner)
	}
	for names, want := range map[int]int{4: ownerWidth, 9: 9, 40: ownerMaxWidth} {
		tight := cols
		if tight.fitOwner(room, names); tight.owner != want {
			t.Errorf("no room past the title, widest name %d: Owner column %d, want %d", names, tight.owner, want)
		}
	}
}

// A narrow list drops the Date column, so one dated row cannot squeeze every other row's title and cells; the badge then follows
// its own row's title and is the first flag to go when that row is too wide.
func TestFitDateDropsTheColumnWhereTheTitleWouldBeSqueezed(t *testing.T) {
	cols := rowCols()
	cols.date = 20
	wide := cols
	wide.fitDate(200)
	if wide.date != 20 {
		t.Errorf("a wide list lost its Date column: %d", wide.date)
	}
	narrow := cols
	narrow.fitDate(71)
	if narrow.date != 0 {
		t.Errorf("a 71-cell list keeps a Date column of %d", narrow.date)
	}
	parts := flagged()
	parts.date = ui.Span{T: "due 2026-12-01"}
	if got := labelText(layoutRow(narrow, 200, parts)); !strings.HasSuffix(got, cellGap+"due 2026-12-01") {
		t.Errorf("row %q, want the badge after the title", got)
	}
	parts.title = strings.Repeat("long ", 30)
	if got := labelText(layoutRow(narrow, 100, parts)); !strings.HasSuffix(got, cellGap+"due 2026-12-01") || !strings.Contains(got, parts.title) {
		t.Errorf("row %q, want the whole title and the badge kept", got)
	}
	parts.title = flagged().title
	// Between the full badge and the least title there is room only for the compact badge; below that the badge goes.
	if got := labelText(layoutRow(narrow, 68, parts)); !strings.HasSuffix(got, cellGap+"2026-12-01") {
		t.Errorf("row %q, want the compact badge, 2026-12-01", got)
	}
	if laid := layoutRow(narrow, 68, parts); laid.tip != "due 2026-12-01" {
		t.Errorf("a compacted badge: tooltip %q, want the full badge", laid.tip)
	}
	for _, width := range []int{200, 40} {
		if laid := layoutRow(narrow, width, parts); laid.tip != "" {
			t.Errorf("width %d: tooltip %q on a row whose badge is whole or gone", width, laid.tip)
		}
	}
	if got := labelText(layoutRow(narrow, 40, parts)); strings.Contains(got, "due ") {
		t.Errorf("row %q, want the badge dropped where less than %d cells of title fit beside it", got, minFlaggedTitle)
	}
}

func TestCompactDateIsTheISODateAloneAndLeavesWordsAlone(t *testing.T) {
	for in, want := range map[string]string{"due 2026-12-01": "2026-12-01", "scheduled 2026-11-25": "2026-11-25", "due today": "due today", "overdue 3d": "overdue 3d"} {
		if got := compactDate(in); got != want {
			t.Errorf("compactDate(%q) = %q, want %q", in, got, want)
		}
	}
}

// From 36 cells (list beside the detail, id width 5) the compact ISO date fits beside a short title; a title shorter than minFlaggedTitle keeps a badge that fits beside it: the badge goes only when less than the whole title, or
// minFlaggedTitle cells of a longer one, are left.
func TestLayoutRowKeepsABadgeBesideAShortTitle(t *testing.T) {
	parts := flagged()
	parts.title = "Fix"
	parts.date = ui.Span{T: "due 2026-12-01"}
	for width := 36; width <= 38; width++ {
		got := labelText(layoutRow(listColumns{id: 5}, width, parts))
		if !strings.Contains(got, "2026-12-01") {
			t.Errorf("width %d: row %q, want the badge kept beside the short title", width, got)
		}
	}
}

// The header's cells are the data cells' siblings in the same boxes (the style sheet names a box by child index), so a header span
// that goes missing or a cell of another width shifts every label after it off its column.
func TestLayoutHeaderCellsMatchTheDataCells(t *testing.T) {
	cols := rowCols()
	cols.ownerShown, cols.owner = true, 12
	parts := flagged()
	parts.kids, parts.owner, parts.updated, parts.cellStyle = "2/3", "ada", "4m ago", "mono muted"
	row, header := layoutRow(cols, 200, parts), layoutHeader(cols)
	if len(header.label) != len(row.label) || len(header.value) != len(row.value) {
		t.Fatalf("header has %d+%d cells, a row %d+%d", len(header.label), len(header.value), len(row.label), len(row.value))
	}
	last := len(row.value) - 1
	if got, want := displayWidth(header.value[last].T), displayWidth(row.value[last].T); got != want {
		t.Errorf("Updated header is %d cells, its data cell %d", got, want)
	}
	if !strings.HasSuffix(header.value[last].T, "Updated") {
		t.Errorf("Updated header %q does not end flush with the right-aligned data", header.value[last].T)
	}
	if got := strings.TrimSpace(header.value[last-1].T); got != "Owner" {
		t.Errorf("owner header cell %q", got)
	}
}

// The title floor is per row: a short title keeps no more than its own width (no gap opens before its flags), and on a narrow row
// the floor, the fixed cells and the attention word together fit the row.
func TestLayoutRowTitleFloorFitsTheTitleAndTheRow(t *testing.T) {
	short := flagged("agent working", "needs review")
	short.agentFlags, short.title = 1, "Fix login"
	if laid := layoutRow(rowCols(), 200, short); laid.titleFloor*titleFloorStep > sansCells(displayWidth(short.title)) {
		t.Errorf("a short title's floor is %d cells, wider than the title (%d)", laid.titleFloor*titleFloorStep, sansCells(displayWidth(short.title)))
	}
	long := flagged("agent working", "needs review")
	long.agentFlags, long.title = 1, strings.Repeat("long ", 30)
	if laid := layoutRow(rowCols(), 200, long); laid.titleFloor == 0 {
		t.Error("a long title on a wide row has no floor")
	}
	for _, width := range []int{50, 64, 80, 100} {
		cols := rowCols()
		laid := layoutRow(cols, width, long)
		fixed := displayWidth(labelText(listRow{label: laid.label[:3]})) + displayWidth(labelText(listRow{label: laid.value}))
		used := rowPadding + itemDetailWidth + fixed + displayWidth(cellGap) + laid.titleFloor*titleFloorStep + sansCells(displayWidth(cellGap+"needs review"))
		if laid.titleFloor > 0 && used > width {
			t.Errorf("width %d: floor %d + fixed cells + attention word need %d cells", width, laid.titleFloor*titleFloorStep, used)
		}
	}
}

// A dated row whose Date badge was dropped for lack of room gets the floor of the same row with no date: the Agent badge, not the
// attention word, is what the floor leaves out of its flags.
func TestLayoutRowTitleFloorIgnoresADroppedDate(t *testing.T) {
	plain := flagged("agent working", "needs review")
	plain.agentFlags, plain.title = 1, "A rather long title that is long enough"
	dated := plain
	dated.date = ui.Span{T: "due 2026-12-01"}
	checked := 0
	for width := 30; width <= 90; width++ {
		laid := layoutRow(listColumns{id: 5}, width, dated)
		if strings.Contains(labelText(laid), "2026") || !strings.Contains(labelText(laid), "agent working") {
			continue
		}
		checked++
		if want := layoutRow(listColumns{id: 5}, width, plain).titleFloor; laid.titleFloor != want {
			t.Errorf("width %d: floor %d with the date dropped, %d without a date", width, laid.titleFloor, want)
		}
	}
	if checked == 0 {
		t.Fatal("no width dropped the date: the case is not exercised")
	}
}

// The floor takes a one-bucket margin off the title's own estimate: a long title on a wide row reaches the top bucket, a title of a
// few cells keeps none, and no floor is ever wider than the title.
func TestLayoutRowTitleFloorMarginComesOffTheTitleAlone(t *testing.T) {
	floorOf := func(title string, width int) int {
		parts := flagged("agent working", "needs review")
		parts.agentFlags, parts.title = 1, title
		return layoutRow(rowCols(), width, parts).titleFloor
	}
	if got := floorOf(strings.Repeat("long ", 30), 200); got != titleFloorBuckets {
		t.Errorf("a long title on a wide row has floor %d, want the top bucket %d", got, titleFloorBuckets)
	}
	for _, title := range []string{"Fix", "Fix it", "Fix bug"} {
		if got := floorOf(title, 200); got*titleFloorStep > sansCells(displayWidth(title)) {
			t.Errorf("%q: floor %d cells is wider than the title", title, got*titleFloorStep)
		}
	}
	if got := floorOf("Fix", 200); got != 0 {
		t.Errorf("a 3-letter title has floor %d, want 0", got)
	}
}
