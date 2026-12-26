package view

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/stencil-hq/tern/sdk/go/tern"
	"github.com/stencil-hq/tern/sdk/go/tern/ui"
)

const BoardID = "main.columns.list.board"

const LaneHeaderID = "main.columns.list.lane"

func laneKey(column int) string { return "lane" + strconv.Itoa(column) }

func CardID(m model.Model, uid string) string {
	if col, _ := model.CardAt(m.BoardColumns(), uid); col >= 0 {
		return itemID(itemID(itemID(BoardID, laneKey(col)), "cards"), uid)
	}
	return ""
}

func SelectedRowID(m model.Model) string {
	if node, ok := listNodes[m.ListNode()]; ok {
		return node.row(m)
	}
	if m.BoardShown() {
		return CardID(m, m.SelectedUID)
	}
	return IssueID(m.SelectedUID)
}

// board is the Board: one column for each of kata's four, Open, In progress, Needs attention and Done, each a header over its
// cards. It takes the list column's place. A column is a column, not a Card: a Card's body sizes to its content, so only a
// column's list fills it down to the bottom and scrolls inside it, which keeps the Pane itself from scrolling the top bar away.
// The columns' row is a layout transition: a card, whose motion key is its Issue's uid, glides to
// its new place when its Issue moves to another column. Each column's list takes drags and each column drops: a
// card released on another column moves its Issue there. The list's role carries a generation that every drop bumps, so the list
// node changes and Tern puts back a card the Pane refused at once instead of after a pause. Done ends in a button that shows
// more of the closed cards, or the note that the daemon will show no more.
func board(m model.Model, now time.Time) tern.Element {
	columns := m.BoardColumns()
	var selected model.Relationships
	if m.SelectedUID != "" {
		selected = m.Relationships.Of(m.SelectedUID)
	}
	today := model.NewCalendarDay(m.Calendar.Date)
	badges := m.AgentBadges()
	lanes := make([]tern.Element, len(columns))
	menu := boardMenuKeys(m)
	for i, column := range columns {
		tone := columnTone(column.ID)
		cards := make([]tern.Element, len(column.Cards), len(column.Cards)+1)
		for j, card := range column.Cards {
			cards[j] = boardCard(m, card, tone, column.ID == model.ColumnDone, selected, menu, today, badges, now)
		}
		if more := doneMore(column); more != nil {
			cards = append(cards, more)
		}
		count := strconv.Itoa(len(column.Cards))
		if column.Total > len(column.Cards) {
			count += " of " + strconv.Itoa(column.Total)
		}
		head := ui.Row{Common: ui.Common{Key: "head"}, Gap: ui.GapSM, Children: ui.Nodes(
			ui.Badge{Common: ui.Common{Key: "title", Tone: tone}, Text: column.Title},
			ui.Text{Common: ui.Common{Key: "count"}, Spans: []ui.Span{{T: count, S: "muted"}}, Wrap: ui.WrapNone},
		)}
		cardList := scrollerCommon("cards")
		cardList.Drag = DragAct(CardDragAct, column.ID)
		cardList.Role = FillRole + " " + DragGenRole + strconv.Itoa(m.BoardDragGen())
		lanes[i] = ui.Col{
			Common: ui.Common{Key: laneKey(i), Role: LaneRole, Drop: DragAct(LaneDropAct, column.ID), Grow: 1, Basis: ui.BasisFrac(0), Min: &ui.Bounds{W: ui.Ch(0), H: ui.Lines(0)}, Max: &ui.Bounds{H: ui.Frac(1)}},
			Gap:    ui.GapSM,
			Children: append(ui.Nodes(
				head,
				ui.Rule{Common: ui.Common{Key: "rule", Tone: tone}},
			), ui.List{CommonWithoutMax: cardList, Max: fillMax, Children: cards}),
		}
	}
	children := []tern.Element{}
	if m.Search.Open {
		children = append(children, searchInput(m))
	}
	row := ui.Row{Common: ui.Common{Key: "board", Grow: 1, Basis: ui.BasisFrac(0), Min: &ui.Bounds{H: ui.Lines(0)}, Transition: ui.TransitionLayout}, Gap: ui.GapMD, Align: ui.AlignStretch, Children: lanes}
	// With no card in any column and nothing loading the Board says why, as the Issues list does. The columns stay mounted, hidden, so
	// the cards keep their motion when Issues come back.
	if !m.Loading && boardEmpty(columns) {
		row.Hidden = true
		children = append(children, row, boardEmptyState(m))
	} else {
		children = append(children, row)
	}
	return panel(m, model.ColumnList, ui.Common{Key: "list", Grow: 1}, "", children)
}

var dateTones = map[model.DateTone]ui.Tone{
	model.DateMuted:   ui.ToneMuted,
	model.DateWarning: ui.ToneWarning,
	model.DateError:   ui.ToneError,
}

// boardEmpty says no column holds a card.
func boardEmpty(columns []model.BoardColumn) bool {
	for _, column := range columns {
		if len(column.Cards) > 0 {
			return false
		}
	}
	return true
}

// boardEmptyState is the Issues list's empty state for the same cause: filters that leave none, else a Collection with none. The
// Board ignores the status filter, so it is left out of the judgement.
func boardEmptyState(m model.Model) ui.Empty {
	filters := m.Filters
	filters.Status = ""
	var e ui.Empty
	switch {
	case filters != (model.Filters{}):
		e = emptyState("No Issues match", "These filters leave none.", emptyButton(m, "clear-filters", model.ClearFilters, "Clear filters", false)...)
	case m.Collection.IsProject():
		e = emptyState("No Issues", "This Collection has none.", emptyButton(m, "new", model.NewIssue, "New Issue", true)...)
	default:
		e = emptyState("No Issues", "This Collection has none. Select another Collection or create one with kata create.")
	}
	e.Key = "board-empty"
	return e
}

func boardCard(m model.Model, card model.BoardCard, tone ui.Tone, done bool, selectedRels model.Relationships, menu contextMenuKeys, today model.CalendarDay, badges model.AgentBadgeIndex, now time.Time) tern.Element {
	issue := card.Issue
	selected := issue.UID == m.SelectedUID
	titleStyle := ""
	if done {
		titleStyle = "muted"
	}
	title := ui.Text{Common: ui.Common{Key: "title"}, Spans: []ui.Span{{T: issueTitle(issue), S: titleStyle}}, Lines: 2}
	if selected {
		title.Lines = 0
	}
	ids := ui.Nodes(ui.Badge{Common: ui.Common{Key: "short", Tone: tone, Role: MonoRole}, Text: issue.ShortID})
	if text, prioTone := priorityText(issue.Priority); text != "" {
		ids = append(ids, ui.Badge{Common: ui.Common{Key: "prio", Tone: prioTone, Role: MonoRole}, Text: text})
	}
	var badge model.DateBadge
	if !done {
		var ok bool
		if badge, ok = today.ChooseDateBadge(issue); ok {
			ids = append(ids, ui.Badge{Common: ui.Common{Key: "date", Tone: dateTones[badge.Tone]}, Text: badge.Text})
		}
	}
	cardTone := ui.ToneNeutral
	if done {
		cardTone = ui.ToneMuted
	}
	body := ui.Nodes(title)
	if done && issue.ClosedReason != nil {
		if code := *issue.ClosedReason; model.CloseReasonWords(code) != code {
			words := model.CloseReasonWords(code)
			body = append(body, ui.Text{Common: ui.Common{Key: "closed-as"}, Spans: []ui.Span{{T: words, S: "muted"}}})
		}
	}
	if tags := selectedRels.HighlightsOf(issue.UID); len(tags) > 0 && !selected {
		// The ring warns only for a blocking pair; every other relation is told in words alone.
		tagStyle := "muted"
		if tags[0] == model.HighlightBlocksThis || tags[0] == model.HighlightBlockedByThis {
			tagStyle = "warning"
			if !done {
				cardTone = ui.ToneWarning
			}
		}
		words := make([]string, len(tags))
		for i, tag := range tags {
			words[i] = string(tag)
		}
		body = append(body, ui.Text{Common: ui.Common{Key: "tag-" + string(tags[0])}, Spans: []ui.Span{{T: strings.Join(words, ", "), S: tagStyle}}})
	}
	if len(card.Labels) > 0 {
		chips := make([]tern.Element, len(card.Labels))
		for i, label := range card.Labels {
			chips[i] = labelChip(label)
		}
		body = append(body, ui.Row{Common: ui.Common{Key: "labels"}, Gap: ui.GapSM, Wrap: true, Children: chips})
	}
	if !done {
		if spans := blockedSpans(card); spans != nil {
			body = append(body, ui.Text{Common: ui.Common{Key: "blocked", Hovercard: blockedCard(m, card, now)}, Spans: spans})
		}
	}
	if badge, ok := badges.For(issue.UID); ok {
		state := agentBadgeElement(badge, "agent")
		state.Text = badge.Word
		body = append(body, state)
		if unread, ok := agentUnreadElement(badge, "agent-unread"); ok {
			body = append(body, unread)
		}
	}
	if w, ok := model.IssueWorkAttention(issue); ok {
		body = append(body, ui.Badge{Common: ui.Common{Key: "attention", Tone: attentionTone(w)}, Text: w.Word()})
	}
	if model.ClosedWithOpenPR(issue) {
		body = append(body, ui.Badge{Common: ui.Common{Key: "pr", Tone: ui.ToneWarning}, Text: model.OpenPRWords})
	}
	if selected {
		if row := cardFacts(m, card, badge.Other, now); row != nil {
			body = append(body, row)
		}
	}
	actions := rowActions(issue, false, menu, CardClick(issue.UID))
	if selected {
		// A list that takes drags takes the touch long-press too, so the selected card shows its menu as a button in the
		// card's top right corner, with the rows of its right-click menu. It is the last child of the badge row so the badges
		// keep their ids, and CardMoreRole takes it out of the row's flow and leaves room for it.
		open, _ := m.CardMenu()
		common := ui.Common{Key: cardMenuNodeKey(m), Role: CardMoreRole, Title: "Actions"}
		if m.NativeMenu {
			ids = append(ids, ui.Menu{Common: common, Items: menuEntries(menu.issueLines(issue)), Trigger: ui.ButtonQuiet, Size: ui.SizeSM, Align: ui.AlignEnd, Open: open == issue.UID})
		} else {
			// While the overlay is open the button closes it: its press is outside the overlay, which closes it too, so it must
			// not open it again on the release.
			click := CardMenuClick(issue.UID)
			if open == issue.UID {
				click = CardMenuCloseClick
			}
			common.Actions = &ui.Actions{Click: click}
			ids = append(ids, ui.Button{Common: common, Icon: ui.IconMore, Variant: ui.ButtonQuiet, Size: ui.SizeSM})
		}
	}
	first := ui.Row{Common: ui.Common{Key: "id"}, Gap: ui.GapSM, Wrap: true, Children: ids}
	body = slices.Insert(body, 0, tern.Element(first))
	return ui.Card{
		Common:   ui.Common{Key: issue.UID, MotionKey: issue.UID, Tone: cardTone, Actions: actions},
		Selected: selected,
		Children: body,
	}
}

const cardMoreKey = "more"

// CardMenuKey is the card menu's overlay under the layer: its id is "layer." + CardMenuKey.
const CardMenuKey = "card-menu"

// cardMenuNodeKey is cardMoreKey, told apart by CardMenuGen once the Pane has closed a menu itself or refused an open.
func cardMenuNodeKey(m model.Model) string {
	if gen := m.CardMenuGen(); gen > 0 {
		return cardMoreKey + "-" + strconv.Itoa(gen)
	}
	return cardMoreKey
}

// cardMenuUID is the Issue of the card whose … menu is the node id, and the CardMenuGen the node was drawn with.
func cardMenuUID(id string) (uid string, gen int, ok bool) {
	rest, board := strings.CutPrefix(id, BoardID+".")
	_, rest, card := strings.Cut(rest, ".cards.")
	uid, key, row := strings.Cut(rest, ".id.")
	suffix, more := strings.CutPrefix(key, cardMoreKey)
	if number, numbered := strings.CutPrefix(suffix, "-"); numbered {
		var err error
		gen, err = strconv.Atoi(number)
		more = more && err == nil
	} else {
		more = more && suffix == ""
	}
	return uid, gen, board && card && row && more
}

// doneMoreCount is how many more closed cards a press of Done's button shows.
const doneMoreCount = model.DefaultDoneLimit

// doneMore is the end of Done's list: the button that shows more closed cards while some are not shown, or, once the daemon has
// shown the most it will, the note saying so. Other columns have none.
func doneMore(column model.BoardColumn) tern.Element {
	if column.ID != model.ColumnDone || len(column.Cards) >= column.Total {
		return nil
	}
	if column.ServerPaged && len(column.Cards) >= model.MaxDoneLimit {
		return ui.Text{Common: ui.Common{Key: "done-limit"}, Spans: []ui.Span{{T: "Showing the newest 1,000", S: "muted"}}, Wrap: ui.WrapNone}
	}
	more := min(doneMoreCount, column.Total-len(column.Cards))
	return ui.Button{Common: ui.Common{Key: "done-more", Actions: &ui.Actions{Click: DoneMoreClick}}, Text: "Show " + strconv.Itoa(more) + " more", Variant: ui.ButtonQuiet, Size: ui.SizeSM}
}

// cardMenuLayer is the open menu of the selected card's … button on a client that draws no menu: the rows of the card's
// right-click menu, in a panel that floats beside the button over the columns. The panel is not modal, so a press anywhere
// outside it closes it; a key closes it too, and Esc does nothing else.
func cardMenuLayer(m model.Model) tern.Element {
	uid, ok := m.CardMenu()
	if !ok || m.NativeMenu {
		return nil
	}
	issue, ok := m.LoadedIssue(uid)
	card := CardID(m, uid)
	if !ok || card == "" {
		return nil
	}
	lines := boardMenuKeys(m).issueLines(issue)
	rows := make([]tern.Element, len(lines))
	for i, line := range lines {
		key := "row" + strconv.Itoa(i)
		if line.sep {
			rows[i] = ui.Rule{Common: ui.Common{Key: key}}
			continue
		}
		row := ui.Item{Common: ui.Common{Key: key}, Label: ui.T(line.label), Hint: line.keys}
		if line.reason != "" {
			row.Disabled, row.Title = true, line.reason
		} else {
			row.Actions = &ui.Actions{Click: line.act}
		}
		rows[i] = row
	}
	// In a Nodes, as every popup card's layer, so the overlay's key names it: layer.card-menu.
	return ui.Nodes(ui.Overlay{
		Common:   ui.Common{Key: CardMenuKey, Actions: &ui.Actions{Outside: CardMenuCloseClick}},
		Anchor:   ui.AtNode(itemID(itemID(card, "id"), cardMoreKey), "below"),
		Size:     ui.SizeSM,
		Children: rows,
	})
}

// boardMenuKeys are the rows of a Board card's menu: its right-click and hold menu, and the … button's.
func boardMenuKeys(m model.Model) contextMenuKeys {
	menu := newContextMenuKeys(model.ModeBoard, model.OpenLane)
	menu.moves = m.CardMoveTargets
	menu.daemon, menu.readOnly = m.Daemon.Version, m.ReadOnly
	return menu
}

const maxRelationshipIDs = 3

func blockedSpans(card model.BoardCard) []ui.Span {
	blockers := card.Relationships.OpenBlockers()
	if len(blockers) == 0 {
		return nil
	}
	shown, more := shownRefs(blockers)
	spans := []ui.Span{{T: "blocked by ", S: "warning"}}
	for i, r := range shown {
		if i > 0 {
			spans = append(spans, ui.Span{T: ", ", S: "warning"})
		}
		spans = append(spans, ui.Span{T: r.ID(card.Issue.ProjectName), S: mono("warning")})
	}
	if more > 0 {
		spans = append(spans, ui.Span{T: " ", S: "warning"}, ui.Span{T: "+" + strconv.Itoa(more), S: mono("warning")})
	}
	return spans
}

func blockedCard(m model.Model, card model.BoardCard, now time.Time) ui.Hovercard {
	shown, _ := shownRefs(card.Relationships.OpenBlockers())
	facts := make([]refFacts, len(shown))
	for i, r := range shown {
		facts[i] = relFacts(r)
	}
	return refCards(m, facts, now)
}

func shownRefs(refs []model.RelationshipRef) ([]model.RelationshipRef, int) {
	shown := min(len(refs), maxRelationshipIDs)
	return refs[:shown], len(refs) - shown
}

// cardFacts is the selected card's one muted row of facts, separated by a muted middle dot, each only when present: the owner,
// the date the badge leaves out, the parent, how many children are open, what it blocks, and what it relates to.
// What blocks it is not here: the Blocked marker already says so.
func cardFacts(m model.Model, card model.BoardCard, otherDate string, now time.Time) tern.Element {
	r, issue := card.Relationships, card.Issue
	var facts []tern.Element
	if owner := m.OwnerText(issue.Owner, issue.AssignmentExpiresOn, now).String(); owner != "" {
		facts = append(facts, ui.Text{Common: ui.Common{Key: "owner"}, Spans: []ui.Span{ownerSpan(owner)}})
	}
	if otherDate != "" {
		facts = append(facts, ui.Text{Common: ui.Common{Key: "other-date"}, Spans: []ui.Span{{T: otherDate, S: "muted"}}})
	}
	add := func(key, label string, refs ...model.RelationshipRef) {
		shown, more := shownRefs(refs)
		items := ui.Nodes(ui.Text{Common: ui.Common{Key: "label"}, Spans: []ui.Span{{T: label, S: "muted"}}})
		for _, ref := range shown {
			items = append(items, ui.Text{Common: ui.Common{Key: ref.UID, Hovercard: refCard(m, relFacts(ref), now), Actions: &ui.Actions{Click: RefClick(ref.UID)}}, Spans: []ui.Span{refSpan(ref.ID(issue.ProjectName), true)}})
		}
		if more > 0 {
			items = append(items, ui.Text{Common: ui.Common{Key: "more"}, Spans: []ui.Span{monoSpan("+"+strconv.Itoa(more), "muted")}})
		}
		facts = append(facts, ui.Row{Common: ui.Common{Key: key}, Gap: ui.GapSM, Wrap: true, Children: items})
	}
	if r.Parent != nil {
		add("parent", "parent", *r.Parent)
	}
	if len(r.Children) > 0 {
		words := fmt.Sprintf("%d of %d %s open", len(r.OpenChildren()), len(r.Children), model.Noun(len(r.Children), "child", "children"))
		facts = append(facts, ui.Text{Common: ui.Common{Key: "children"}, Spans: []ui.Span{{T: words, S: "muted"}}})
	}
	if blocks := r.OpenBlocked(); len(blocks) > 0 {
		add("blocks", "blocks", blocks...)
	}
	if len(r.Related) > 0 {
		add("related", "related", r.Related...)
	}
	if len(facts) == 0 {
		return nil
	}
	// A separator travels with the fact after it, so a wrapped row never ends in a dangling dot ("carol ·").
	parts := make([]tern.Element, len(facts))
	for i, fact := range facts {
		if i > 0 {
			sep := ui.Text{Common: ui.Common{Key: "sep"}, Spans: []ui.Span{{T: "·", S: "muted"}}}
			fact = ui.Row{Common: ui.Common{Key: childKey(fact)}, Gap: ui.GapSM, Align: ui.AlignCenter, Children: ui.Nodes(sep, fact)}
		}
		parts[i] = fact
	}
	return ui.Row{Common: ui.Common{Key: "facts"}, Gap: ui.GapSM, Wrap: true, Children: parts}
}
