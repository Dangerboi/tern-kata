package view

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/stencil-hq/tern/sdk/go/tern/ui"
)

// The roles that tell the style sheet which optional columns of an Issue list row are not drawn, so their boxes take no room, and
// how wide the Date column is. A hidden column's spans stay in the row, zero-width space, so every other cell keeps its child index.
const (
	ListNoPrioRole   = "tern-kata.nopr"
	ListNoStatusRole = "tern-kata.nost"
	ListNoKidsRole   = "tern-kata.nokd"
	ListDateRole     = "tern-kata.dt"
	// ListAgentRole is followed by the label child index of an Agent badge span (5 to 7: after the title, and the Date badge
	// when there is one). cellBoxCSS lets Tern shrink that span to nothing when the row has no room.
	ListAgentRole = "tern-kata.agt"
	// ListTitleFloorRole is followed by the bucket of the least width the title keeps while the Agent badge is still shown (see
	// titleFloorStep); cellBoxCSS gives each bucket its min-width.
	ListTitleFloorRole = "tern-kata.tf"
)

// titleFloorStep is the width, in sans cells, of a title floor bucket, and titleFloorBuckets the most buckets: the floor is
// rounded down to a bucket so a row never keeps more than it has room for, and the style sheet carries a handful of rules.
const (
	titleFloorStep    = 4
	titleFloorBuckets = 6
)

// titleFloorRole is the role token of a title floor bucket, empty for none.
func titleFloorRole(bucket int) string {
	if bucket <= 0 {
		return ""
	}
	return ListTitleFloorRole + strconv.Itoa(bucket)
}

// agentRoles are the role tokens naming the label children that hold the row's Agent badge spans.
func agentRoles(agentAt []int) string {
	roles := make([]string, len(agentAt))
	for i, at := range agentAt {
		roles[i] = ListAgentRole + strconv.Itoa(at)
	}
	return strings.Join(roles, " ")
}

// maxDateWidth caps the Date column: a badge such as "scheduled 2026-12-01" is the longest the Board's words give.
const maxDateWidth = 20

// listColumns are the columns an Issue list shows. Priority, Status, Children and Owner are drawn only while some visible row has
// a value; date is the width of the Date column, 0 while no visible row has a Date badge.
type listColumns struct {
	prioShown, statusShown, kidsShown, ownerShown bool
	id, owner, date                               int
}

// fit widens the columns to a row's id, owner and Date badge widths, up to maxBoxWidth: a wider column would have no box rule,
// so its cells are cut to the cap instead (layoutRow and rightCells cut to the column's width). The Date column stops at
// maxDateWidth.
func (c *listColumns) fit(id, owner, date int) {
	c.id = min(max(c.id, id), maxBoxWidth)
	c.owner = min(max(c.owner, owner), maxBoxWidth)
	c.date = min(max(c.date, date), maxDateWidth)
}

// minTitleCells is the room a row's title keeps before the Owner column narrows (fitOwner) and the Date column gives way: below
// it the Date badge leaves its column and follows the title as a flag instead (see layoutRow), so one dated row cannot squeeze
// every other row's title and cells.
const minTitleCells = 30

// minFlaggedTitle is the least title, in cells, a row keeps beside its Date badge. A row too narrow for that much title and the
// full badge shows the badge in its compact form (compactDate); only when even that leaves less title does it drop the badge.
const minFlaggedTitle = 8

var dayInBadge = regexp.MustCompile(`\d{4}-\d\d-\d\d$`)

// compactDate is a Date badge with its label left off, the ISO date alone: "due 2026-12-01" is "2026-12-01", in the badge's own
// tone. Words without a day ("due today", "overdue 3d") are already short and come back unchanged.
func compactDate(text string) string {
	m := dayInBadge.FindStringIndex(text)
	if m == nil {
		return text
	}
	return text[m[0]:]
}

// sansPerCell and sansSavedPerCell say how much narrower sans text is than the mono cells the boxes are sized in: out of every 20
// cells of mono width, sans text takes 17.
const (
	sansPerCell      = 20
	sansSavedPerCell = 3
)

// sansCells is the room, in mono cells, that sans text of the given mono width takes.
func sansCells(width int) int {
	return (width*(sansPerCell-sansSavedPerCell) + sansPerCell - 1) / sansPerCell
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// fixedCells is the room, in cells, a row's cells take besides its title, the Owner and Date columns left out.
func (c listColumns) fixedCells() int {
	fixed := rowPadding + itemDetailWidth + c.id + displayWidth(cellGap) + updatedWidth + 1
	if c.prioShown {
		fixed += displayWidth(cellGap) + prioWidth
	}
	if c.statusShown {
		fixed += displayWidth(cellGap) + statusWidth
	}
	if c.kidsShown {
		fixed += kidsWidth
	}
	return fixed
}

// fitOwner narrows the Owner column where the list is too narrow to keep minTitleCells for the title beside it, down to names,
// the widest owner name without a claim's expiry (at most ownerMaxWidth): a claim with its expiry cannot squeeze every row's
// title, while every name keeps the room it always had. width is the list's width in cells.
func (c *listColumns) fitOwner(width, names int) {
	if c.ownerShown {
		c.owner = max(ownerWidth, min(names, ownerMaxWidth), min(c.owner, width-c.fixedCells()-displayWidth(cellGap)-minTitleCells))
	}
}

// fitDate drops the Date column when the list is too narrow to keep minTitleCells for the title beside it. width is the list's
// width in cells.
func (c *listColumns) fitDate(width int) {
	if c.date == 0 {
		return
	}
	fixed := c.fixedCells()
	if c.ownerShown {
		fixed += displayWidth(cellGap) + c.owner
	}
	if width-fixed-(displayWidth(cellGap)+c.date) < minTitleCells {
		c.date = 0
	}
}

// role is the row's boxes in role tokens, which the style sheet turns into the columns' widths (see cellBoxCSS): the row
// kind, the id width, the Date width when the column shows, the owner width when it shows, and a token for each optional
// column that does not. Their widths are the Issues' own, so they cannot be static.
func (c listColumns) role() string {
	role := ListRowRole + " " + ListIDRole + strconv.Itoa(c.id)
	if c.date > 0 {
		role += " " + ListDateRole + strconv.Itoa(c.date)
	}
	if c.ownerShown {
		role += " " + ListOwnerRole + strconv.Itoa(c.owner)
	}
	for _, hidden := range []struct {
		shown bool
		role  string
	}{{c.prioShown, ListNoPrioRole}, {c.statusShown, ListNoStatusRole}, {c.kidsShown, ListNoKidsRole}} {
		if !hidden.shown {
			role += " " + hidden.role
		}
	}
	return role
}

type rowParts struct {
	id, prio, status ui.Span
	// flags follow the title: the agentFlags Agent badge spans (the badge, then "message unread" when one waits), then the Work
	// attention word or, on a closed Issue, "PR open".
	flags      []ui.Span
	agentFlags int
	title      string
	date       ui.Span // the Date badge; empty when the Issue has none
	kids       string
	owner      string
	updated    string
	cellStyle  string // the style of the kids and updated cells
	// ownerStyle is the owner's style: plain text.
	ownerStyle string
}

// plainStyle is the span style of text in the default colour that still makes an element. Tern draws an unstyled span as a bare
// text node, which is no child element, so the style sheet's nth-child boxes (cellBoxCSS) would count the cells after it one
// place off; the "default" token draws no element either, and "dim" dims the text. "em" draws a span in the sans face with no
// colour of its own, so it takes the colour of its container: PlainCellCSS gives the right-hand cells the default text colour.
const plainStyle = "em"

// cellStyleOrDefault is style, or plainStyle when it is empty.
func cellStyleOrDefault(style string) string {
	if style == "" {
		return plainStyle
	}
	return style
}

// hiddenCell is what a hidden column's span holds: Tern drops an empty span, which would shift the child index of every cell
// after it, so the span holds a zero-width space instead, which is a real glyph, takes no room and is styled (see cellStyleOrDefault).
const hiddenCell = "\u200b"

// listRow is a row's label and value spans. tip is the row's tooltip: the full Date badge when the label shows it compacted,
// so "due" can still be told from "scheduled".
type listRow struct {
	label, value []ui.Span
	tip          string
	// agentAt are the label's child indexes (1-based) of the Agent badge spans: the row's role names them (agentRoles) so the
	// style sheet lets Tern hide them at the row's real width.
	agentAt []int
	// titleFloor is the bucket (titleFloorStep cells each) of the width the title keeps before the Agent badge gives way; 0 for
	// none, and always 0 on a row with no Agent badge.
	titleFloor int
}

// headerStyle is the style of a header cell over a mono cell: muted, and in the mono face. A box is sized in em, and a span's em
// is its face's, so a sans label would start its column at another x than the mono cells under it.
const headerStyle = "muted mono"

func layoutHeader(cols listColumns) listRow {
	label := []ui.Span{{T: "ID", S: headerStyle}, {T: hiddenCell, S: headerStyle}, {T: hiddenCell, S: "muted"}, {T: cellGap + "Title", S: "muted"}}
	if cols.prioShown {
		label[1].T = cellGap + "Priority"
	}
	if cols.statusShown {
		label[2].T = cellGap + "Status"
	}
	// The header's cells are not padded: its sans spaces are wider than the mono cells the style sheet's boxes are sized in, so
	// padding would push a header cell past its box and shift every cell after it. Each box gives the cell its width.
	// The status, date and owner cells are sans in the rows, so their header cells are sans too.
	value := []ui.Span{{T: hiddenCell, S: "muted"}, {T: hiddenCell, S: headerStyle}}
	if cols.kidsShown {
		value[1].T = "Children"
	}
	if cols.date > 0 {
		value[0].T = cellGap
	}
	if cols.ownerShown {
		value = append(value, ui.Span{T: cellGap + "Owner", S: "muted"})
	}
	value = append(value, ui.Span{T: cellGap + alignRight("Updated", updatedWidth), S: headerStyle})
	return listRow{label: label, value: value}
}

// cellText is the text of an optional column's cell: its gap and text padded to width, or nothing while the column is hidden.
func cellText(shown bool, text string, width int) string {
	if !shown {
		return hiddenCell
	}
	return cellGap + cell(text, width)
}

// layoutRow measures a row once, by display width, against the list's width. The title is never cut here: it is an element Tern
// ellipsizes at its real width beside the flags (see cellBoxCSS). On a row too narrow for its flags the title shrinks to a floor of
// its own (see titleFloorStep), then the Agent badge gives way (both in the style sheet); the Date badge shows compact before it goes, here, and
// the Work attention word is never dropped. The list's width less the row's padding
// and the one cell of the Detail between label and value is all the cells the row has.
func layoutRow(cols listColumns, width int, p rowParts) listRow {
	label := []ui.Span{
		{T: cell(p.id.T, cols.id), S: p.id.S},
		{T: cellText(cols.prioShown, p.prio.T, prioWidth), S: p.prio.S},
		{T: cellText(cols.statusShown, p.status.T, statusWidth), S: p.status.S},
	}
	value := rightCells(cols, p.date.T, p.kids, p.date.S, p.owner, p.updated, p.cellStyle, p.ownerStyle)

	room := width - rowPadding - itemDetailWidth - cols.id
	if cols.prioShown {
		room -= displayWidth(cellGap) + prioWidth
	}
	if cols.statusShown {
		room -= displayWidth(cellGap) + statusWidth
	}
	for i, span := range value {
		if cols.ownerShown && i == len(value)-2 {
			room -= displayWidth(cellGap) + cols.owner // the owner box, however much of it the text fills
			continue
		}
		room -= displayWidth(span.T)
	}
	flags := p.flags
	// With no Date column the Date badge follows the title as a flag, so it takes its room from its own row's title and from no
	// other row's cells. It is the first flag to go when the row is too wide, then the Agent badge.
	dateFlag := cols.date == 0 && p.date.T != ""
	if dateFlag {
		flags = append([]ui.Span{{T: p.date.T, S: cellStyleOrDefault(p.date.S)}}, flags...)
	}
	// room is in mono cells, the unit the boxes are sized in, but the title and flags are sans, whose letters run about 15% narrower
	// than a mono cell (sansCells); measuring them in mono cells dropped a Date badge that Tern had room to draw.
	// The Agent badge is left out: it gives way in the style sheet, at Tern's real width, and is no reason to compact the Date badge.
	flagsWidth := func() int {
		total := 0
		agentStart := btoi(dateFlag) // read on every call: the Date badge may have been dropped since
		for i, flag := range flags {
			if i >= agentStart && i < agentStart+p.agentFlags {
				continue
			}
			total += sansCells(displayWidth(cellGap + flag.T))
		}
		return total
	}
	title, tip := p.title, ""
	room -= displayWidth(cellGap)
	// The title is never cut here: it is an element Tern ellipsizes at its real width beside the flags, and the Agent badge goes
	// when even an empty title leaves it no room, both by the style sheet (see cellBoxCSS), where an estimate from the mono cells
	// would cut far short. Only the Date badge is chosen here, as its compact form is other text: it shows compact before it goes,
	// and goes only when not even that leaves minFlaggedTitle cells. The attention word is never dropped.
	titleCells := sansCells(displayWidth(title))
	keep := sansCells(min(displayWidth(title), minFlaggedTitle))
	if dateFlag && keep > room-flagsWidth() && titleCells+flagsWidth() > room {
		full := flags[0].T
		flags[0].T = compactDate(full)
		if keep > room-flagsWidth() {
			flags, dateFlag = flags[1:], false
		} else if flags[0].T != full {
			tip = full
		}
	}
	label = append(label, ui.Span{T: cellGap + title, S: plainStyle})
	var agentAt []int
	for i, flag := range flags {
		if i >= btoi(dateFlag) && i < btoi(dateFlag)+p.agentFlags {
			agentAt = append(agentAt, len(label)+1)
		}
		label = append(label, ui.Span{T: cellGap + flag.T, S: flag.S})
	}
	// The title keeps the least of its own width, minTitleCells and what the row has room for beside the flags the style sheet never
	// hides (the attention word, the Date badge), so the floor can neither open a gap before a short title's flags nor push the
	// attention word out of a narrow row. Only the title's width is an overestimate (sansCells counts narrow letters wide, and a floor
	// that is too high opens a gap, while one that is too low only lets the Agent badge give way a little later), so the margin of
	// one bucket comes off that term alone. A very short title ("Fix bug") thus gets none: it is short enough that an ellipsis
	// matters little.
	floor := 0
	if len(agentAt) > 0 {
		floor = min(titleCells/titleFloorStep-1, min(sansCells(minTitleCells), room-flagsWidth())/titleFloorStep)
		floor = max(min(floor, titleFloorBuckets), 0)
	}
	return listRow{label: label, value: value, tip: tip, agentAt: agentAt, titleFloor: floor}
}

// rightCells are the cells at a row's right end: the Date badge (empty while the column is hidden), Children, the owner when it
// shows, and Updated, right-aligned under its header. Hidden columns keep a zero-width space span so the others keep their child index.
func rightCells(cols listColumns, date, kids, dateStyle, owner, updated, style, ownerStyle string) []ui.Span {
	dateText := hiddenCell
	if cols.date > 0 {
		dateText = cellGap + cell(date, cols.date)
	}
	kidsText := hiddenCell
	if cols.kidsShown {
		kidsText = cell(kids, kidsWidth)
	}
	dateStyle, ownerStyle = cellStyleOrDefault(dateStyle), cellStyleOrDefault(ownerStyle)
	spans := []ui.Span{{T: dateText, S: dateStyle}, {T: kidsText, S: style}}
	if cols.ownerShown {
		if strings.TrimSpace(owner) == "" {
			owner, ownerStyle = "—", "muted" // no value, as in every other table
		}
		spans = append(spans, ui.Span{T: cellGap + cut(owner, cols.owner), S: ownerStyle})
	}
	return append(spans, ui.Span{T: cellGap + alignRight(updated, updatedWidth), S: style})
}

// alignRight is text cut to width and padded on the left.
func alignRight(text string, width int) string {
	text = cut(text, width)
	return strings.Repeat(" ", max(width-displayWidth(text), 0)) + text
}

type twoLineParts struct {
	head, meta, title []ui.Span
}

// layoutTwoLine splits a row for a Pane under model.TwoLineRowCols: line one holds the id, a two-cell priority slot and the
// status word when the Issue is not open, with `date · children · owner` at its end (the updated cell is dropped); line two the
// title and its flags.
func layoutTwoLine(p rowParts) twoLineParts {
	head := []ui.Span{{T: p.id.T, S: p.id.S}, {T: " " + cell(p.prio.T, 2), S: p.prio.S}}
	if p.status.T != "open" {
		head = append(head, ui.Span{T: " " + p.status.T, S: p.status.S})
	}
	var meta []ui.Span
	add := func(text, style string) {
		if text == "" {
			return
		}
		if len(meta) > 0 {
			meta = append(meta, ui.Span{T: " · ", S: "muted"})
		}
		meta = append(meta, ui.Span{T: text, S: style})
	}
	add(p.date.T, p.date.S)
	add(p.kids, p.cellStyle)
	add(p.owner, p.ownerStyle)
	title := []ui.Span{{T: p.title}}
	for _, flag := range p.flags {
		title = append(title, ui.Span{T: " " + flag.T, S: flag.S})
	}
	return twoLineParts{head: head, meta: meta, title: title}
}
