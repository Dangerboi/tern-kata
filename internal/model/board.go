package model

import (
	"slices"
	"time"
)

// The Board Page shows one Project's Issues in kata's four columns: Open, In progress, Needs attention and Done. The Board holds
// the screen's list column and hides the detail column, so the snapshot read carries no selected detail while it is shown. The
// Column view is one column as the list's rows beside the detail column.

const (
	// DefaultDoneLimit is how many closed Issues the Done column starts with and grows by; MaxDoneLimit is the most the daemon
	// keeps for one read.
	DefaultDoneLimit = 30
	MaxDoneLimit     = 1000
)

type BoardMode uint8

const (
	BoardColumns BoardMode = iota
	BoardLane
)

// BoardState is the Board Page's state. It is not saved: a Pane starts on the Issues Page. Mode is only meaningful while the
// Board Page is current; every way off the Board Page resets it to BoardColumns.
type BoardState struct {
	Mode BoardMode
	// Column is the column the Column view shows.
	Column string
	// DoneLimit is how many closed Issues the Done column holds; zero means DefaultDoneLimit.
	DoneLimit int
	// dragGen counts the cards dropped on the Board; see BoardDragGen.
	dragGen int
	// kept is the Issues Page selection the Board's own selection replaced on entry, and replaced is what it was replaced by;
	// leaving the Board puts kept back unless the selection moved on.
	kept, replaced string
	// menu is the Issue whose card menu (the … button of the selected card) is open; see CardMenu.
	menu string
	// menuGen counts the times the Pane closed Tern's card menu itself or refused to show one Tern opened, so a node key Tern may
	// still hold open is not drawn again; see CardMenuGen.
	menuGen int
}

// doneLimit is the number of closed Issues the Done column asks for.
func (m Model) doneLimit() int {
	if m.Board.DoneLimit <= 0 {
		return DefaultDoneLimit
	}
	return m.Board.DoneLimit
}

func (m Model) OnBoard() bool { return m.Page == PageBoard }

func (m Model) BoardShown() bool { return m.Page == PageBoard && m.Board.Mode == BoardColumns }

func (m Model) LaneViewShown() bool { return m.Page == PageBoard && m.Board.Mode == BoardLane }

// CardMenuMsg says the menu of the selected Board card's … button opened (Open) or closed. Tern's menu opens and closes at the
// pointer and the Pane tracks it, so that a key or a popup card can close it; a client that draws no menu gets the Pane's own
// overlay, which this opens and closes.
type CardMenuMsg struct {
	UID  string
	Open bool
	// Gen is the CardMenuGen of the menu node that reported: a report from a node the Pane has since replaced says nothing.
	Gen int
}

func (CardMenuMsg) msg() {}

// CardMenu is the Issue whose card menu is open, ok false when none is shown: the menu belongs to the selected card of the
// Board's columns layout, and a popup card or the help sheet hides it.
func (m Model) CardMenu() (uid string, ok bool) {
	if m.Board.menu == "" || m.Board.menu != m.SelectedUID || !m.BoardShown() || m.TopCard() != NoCard || m.HelpOpen {
		return "", false
	}
	return m.Board.menu, true
}

// CardMenuGen is part of the identity of Tern's card menu node. Tern keeps the open state the pointer chose with the node, and a
// drawing that closes it can be no change to what Tern last got, so the Pane closes the menu by drawing a new, closed node.
func (m Model) CardMenuGen() int { return m.Board.menuGen }

// retireCardMenu raises CardMenuGen when Tern may hold open a card menu the Pane does not show: msg closed it and Tern had not
// closed it itself, or Tern opened one the Pane refused.
func retireCardMenu(prev, next Model, msg Msg) Model {
	if !next.NativeMenu || next.Board.menu != "" {
		return next
	}
	switch msg := msg.(type) {
	case CardMenuMsg: // Tern's own toggle
		if msg.Open && msg.Gen == next.Board.menuGen {
			next.Board.menuGen++
		}
	case ContextMenuPickMsg, MoveCardMsg: // a row picked, which closed it in Tern
	default:
		if prev.Board.menu != "" {
			next.Board.menuGen++
		}
	}
	return next
}

func cardMenu(m Model, msg CardMenuMsg) Model {
	if msg.Gen != m.Board.menuGen {
		return m
	}
	m.Board.menu = ""
	if msg.Open && msg.UID == m.SelectedUID && m.BoardShown() {
		m.Board.menu = msg.UID
	}
	return m
}

// closeCardMenu closes an open card menu before msg runs: a key closes it, and Esc does nothing else (Tern's menu leaves
// keys to the Pane); a pick from it runs after it closes. taken says msg was Esc, which needs nothing more.
func closeCardMenu(m Model, msg Msg) (Model, bool) {
	if m.Board.menu == "" {
		return m, false
	}
	switch msg := msg.(type) {
	case KeyMsg:
		m.Board.menu = ""
		return m, msg.Chord == "escape"
	case ContextMenuPickMsg, MoveCardMsg:
		m.Board.menu = ""
	}
	return m, false
}

// ShowLaneMsg is a tap on a column's chip in the Column view: that column shows, its first card selected.
type ShowLaneMsg struct{ Lane string }

func (ShowLaneMsg) msg() {}

// showLane shows the column lane in the Column view. A column with no card is not shown, as the keys skip it.
func showLane(m Model, lane string) Model {
	if !m.LaneViewShown() || lane == m.Board.Column {
		return m
	}
	for _, column := range m.BoardColumns() {
		if column.ID == lane && len(column.Cards) > 0 {
			m.Board.Column = lane
			m.SelectedUID = column.Cards[0].Issue.UID
		}
	}
	return m
}

type BoardCard struct {
	Issue Issue
	// Labels are all of the Issue's labels.
	Labels []string
	// Relationships are the Issue's Relationships from the Collection snapshot's links, every linked Issue counted whether the Board draws it or not.
	Relationships Relationships
}

type BoardColumn struct {
	ID    string
	Title string
	Cards []BoardCard
	// Total is how many Issues the column holds: the closed total of the daemon for Done, else the number of cards.
	Total int
	// ServerPaged says the daemon pages Done (it sent a closed total), so showing more reads the snapshot again.
	ServerPaged bool
}

// BoardColumns are the Board's columns, left to right: Open, In progress, Needs attention, Done. Open, In progress and Needs
// attention sort by priority, comments and recency; Done by when the Issue closed, newest first. On the Board Page the slice is
// shared with the kept columns; see collectionRows.
func (m Model) BoardColumns() []BoardColumn {
	if m.OnBoard() && m.collection.answers(m) {
		return m.collection.columns
	}
	return m.boardColumns()
}

// BoardViewer is the viewer whose inbox and own requests decide which requests ask for attention: the Pane's actor, reading
// its Inbox address. An address kata refuses matches no request.
func (m Model) BoardViewer() *AttentionViewer {
	inbox, err := m.InboxAddress()
	return &AttentionViewer{Actor: m.Actor, Inbox: inbox, NoInbox: err != nil}
}

// boardMoves are the columns each card of columns may move to.
func (m Model) boardMoves(columns []BoardColumn) map[string][]string {
	moves := map[string][]string{}
	viewer, now := m.BoardViewer(), m.boardNow()
	for _, column := range columns {
		for _, card := range column.Cards {
			moves[card.Issue.UID] = MoveTargets(card.Issue, now, viewer)
		}
	}
	return moves
}

// CardMoveTargets are the columns the card of issue may move to; on the Board they come from the rows kept with the columns.
func (m Model) CardMoveTargets(issue Issue) []string {
	if m.OnBoard() && m.collection.answers(m) {
		return m.collection.moves[issue.UID]
	}
	return MoveTargets(issue, m.boardNow(), m.BoardViewer())
}

// serverPagedDone says Done follows the daemon's paging: the snapshot carries a closed total and nothing narrows the cards here
// that the daemon did not apply (a search by id or meaning is dropped from the query, so its total would count every closed Issue).
func (m Model) serverPagedDone() bool {
	return m.OnBoard() && !m.searchNarrowsLocally()
}

// searchNarrowsLocally says a search is on that the query leaves out, so the cards it keeps are cut here.
func (m Model) searchNarrowsLocally() bool {
	return m.Filters.Search != "" && (m.idMatch() != "" || m.Search.Meaning || m.rankedShown())
}

// boardNow is the instant the Board's rules read, to the minute, so the columns drawn and the moves planned agree on which claims
// have run out.
func (m Model) boardNow() time.Time { return m.Now.Truncate(time.Minute) }

func (m Model) boardColumns() []BoardColumn {
	columns := make([]BoardColumn, len(BoardColumnOrder))
	for i, id := range BoardColumnOrder {
		columns[i] = BoardColumn{ID: id, Title: ColumnTitle(id)}
	}
	viewer := m.BoardViewer()
	for _, issue := range m.Issues {
		if issue.Below { // left over from the list until the Board's own read lands
			continue
		}
		card := BoardCard{Issue: issue, Labels: issue.Labels, Relationships: m.Relationships.Of(issue.UID)}
		i := slices.Index(BoardColumnOrder, ColumnFor(issue, m.boardNow(), viewer))
		columns[i].Cards = append(columns[i].Cards, card)
	}
	for i := range columns {
		columns[i].Total = len(columns[i].Cards)
		if columns[i].ID != ColumnDone {
			sortOpenCards(columns[i].Cards)
		}
	}
	done := &columns[len(columns)-1]
	sortDoneCards(done.Cards)
	if total := m.Snapshot.ClosedTotal; total != nil && m.serverPagedDone() {
		done.Total, done.ServerPaged = max(int(*total), len(done.Cards)), true
	} else {
		done.Cards = done.Cards[:min(len(done.Cards), m.doneLimit())]
	}
	return columns
}

// BoardNow is boardNow for the view.
func (m Model) BoardNow() time.Time { return m.boardNow() }

func (m Model) boardRows() []IssueRow { return m.boardRowsOf(m.BoardColumns()) }

func (m Model) boardRowsOf(columns []BoardColumn) []IssueRow {
	var rows []IssueRow
	for _, column := range columns {
		if m.Board.Mode == BoardLane && column.ID != m.Board.Column {
			continue
		}
		for _, card := range column.Cards {
			rows = append(rows, IssueRow{Issue: card.Issue})
		}
	}
	return rows
}

func toggleBoard(m Model) (Model, []Cmd) {
	if m.OnBoard() {
		return showPage(PageIssues)(m)
	}
	return showPage(PageBoard)(m)
}

// enterBoard is the Board Page's own work on entry (see switchPage). A Pane too narrow for the Board opens the
// Column view of the selected Issue's column.
func enterBoard(m Model) (Model, []Cmd) {
	m.Board.Mode = BoardColumns
	before := m.SelectedUID
	m = m.WithVisibleSelection()
	m.Board.kept, m.Board.replaced = "", ""
	if before != "" && m.SelectedUID != before {
		m.Board.kept, m.Board.replaced = before, m.SelectedUID
	}
	if m.Cols < SideBySideCols {
		m = m.laneView()
	}
	return m, nil
}

func CardAt(columns []BoardColumn, uid string) (col, row int) {
	for c, column := range columns {
		if i := slices.IndexFunc(column.Cards, func(card BoardCard) bool { return card.Issue.UID == uid }); i >= 0 {
			return c, i
		}
	}
	return -1, -1
}

func neighbour(columns []BoardColumn, from, step int) int {
	for c := from + step; c >= 0 && c < len(columns); c += step {
		if len(columns[c].Cards) > 0 {
			return c
		}
	}
	return -1
}

func (m Model) laneView() Model {
	columns := m.BoardColumns()
	m.Board.Column = ColumnOpen
	if col, _ := CardAt(columns, m.SelectedUID); col >= 0 {
		m.Board.Column = columns[col].ID
	} else if col := neighbour(columns, -1, 1); col >= 0 {
		m.Board.Column = columns[col].ID
	}
	m.Board.Mode = BoardLane
	m.hidden = false
	m.Focus = ColumnList
	return m.WithVisibleSelection()
}

func laneBack(m Model) (Model, []Cmd) {
	if back, cmds, ok := m.backAcross(); ok {
		return back, cmds
	}
	if m.Cols < SideBySideCols {
		return drillOut(m)
	}
	m.Board.Mode = BoardColumns
	m.hidden = true
	m.Focus = ColumnList
	return m.WithVisibleSelection(), nil
}

func switchLane(m Model, step int) Model {
	columns := m.BoardColumns()
	at := slices.IndexFunc(columns, func(c BoardColumn) bool { return c.ID == m.Board.Column })
	col, row := CardAt(columns, m.SelectedUID)
	if col != at {
		row = 0
	}
	if c := neighbour(columns, at, step); at >= 0 && c >= 0 {
		m.Board.Column = columns[c].ID
		m.SelectedUID = columns[c].Cards[min(row, len(columns[c].Cards)-1)].Issue.UID
	}
	return m
}

func openLane(m Model) Model {
	if m.SelectedUID == "" {
		return m
	}
	return m.laneView()
}

func clearBoard(m Model) Model {
	m.Board.Mode = BoardColumns
	if m.Board.kept != "" && m.SelectedUID == m.Board.replaced {
		m.SelectedUID = m.Board.kept
	}
	m.Board.kept, m.Board.replaced = "", ""
	return m
}

func (m Model) settleBoard() Model {
	switch {
	case !m.OnBoard():
	case !m.Collection.IsProject():
		return m.leavePage()
	case m.Board.Mode == BoardColumns && m.Cols < SideBySideCols:
		return m.laneView()
	case m.Board.Mode == BoardColumns && m.Focus != ColumnList:
		return m.leavePage()
	}
	return m
}

func (m Model) revealInList(uid string) Model {
	m.ExpandedUIDs = m.expandedCopy()
	parents, _ := m.issueHierarchy()
	for parent := parents[uid]; parent != ""; parent = parents[parent] {
		m.ExpandedUIDs[parent] = true
	}
	return m
}

func moveOnBoard(m Model, action Action) Model {
	columns := m.BoardColumns()
	col, row := CardAt(columns, m.SelectedUID)
	if col < 0 {
		return m.WithVisibleSelection()
	}
	switch action {
	case MoveDown:
		row = min(row+1, len(columns[col].Cards)-1)
	case MoveUp:
		row = max(row-1, 0)
	case PreviousLane, NextLane:
		step := 1
		if action == PreviousLane {
			step = -1
		}
		if c := neighbour(columns, col, step); c >= 0 {
			col = c
			row = min(row, len(columns[c].Cards)-1)
		}
	}
	m.SelectedUID = columns[col].Cards[row].Issue.UID
	return m
}

// keepColumn shows the first column that has a card when the Column view's column has none.
func (m Model) keepColumn() Model {
	if !m.LaneViewShown() || slices.ContainsFunc(m.BoardColumns(), func(c BoardColumn) bool { return c.ID == m.Board.Column && len(c.Cards) > 0 }) {
		return m
	}
	return m.laneView()
}

// ShowMoreDoneMsg is the tap on Done's "Show more" button.
type ShowMoreDoneMsg struct{}

func (ShowMoreDoneMsg) msg() {}

// showMoreDone shows DefaultDoneLimit more closed cards. A daemon that pages Done reads the snapshot again with the larger limit,
// up to MaxDoneLimit; a read that is not paged (a search the daemon never sees) holds every closed Issue, and the Board only shows
// more of them.
func showMoreDone(m Model) (Model, []Cmd) {
	if !m.OnBoard() {
		return m, nil
	}
	columns := m.BoardColumns()
	done := columns[len(columns)-1]
	if len(done.Cards) >= done.Total {
		return m, nil
	}
	if !done.ServerPaged {
		m.Board.DoneLimit = m.doneLimit() + DefaultDoneLimit
		return m, nil
	}
	if len(done.Cards) >= MaxDoneLimit {
		return m, nil
	}
	m.Board.DoneLimit = min(m.doneLimit()+DefaultDoneLimit, MaxDoneLimit)
	return snapshotChanged(m)
}
