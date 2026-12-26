package model

import (
	"fmt"
	"slices"
	"strings"
)

// A Move takes a card to another of the Board's columns, by `<` and `>` one column at a time or by dragging it onto a column.
// The card does not move on screen until the daemon has applied the plan; the snapshot after the answer is the truth. A move
// to Done opens the Close card instead, and no move goes into Needs attention.

// MoveBoardCardCmd is one Move as plain values: Plan is applied step by step (reopen, metadata, labels, claim, release), each
// guarded by the Issue's revision as the last step left it, starting from Revision.
type MoveBoardCardCmd struct {
	Connection int
	Workspace  string
	ProjectID  int64
	UID        string
	Actor      string
	Revision   int64
	Plan       BoardMovePlan
}

func (MoveBoardCardCmd) cmd() {}

// BoardCardMoved answers MoveBoardCardCmd. Conflict says the Issue changed since the Board showed it, so nothing (more) was
// applied.
type BoardCardMoved struct {
	// Connection is the daemon connection the move was asked on; an answer from an older one is dropped.
	Connection int
	UID        string
	Conflict   bool
	Err        error
	// Landed names the steps that were applied before the move stopped, in words ("claimed"); empty when none was.
	Landed []string
	// NotSent says the Gateway never sent the write: the Pane had switched daemons since it was asked. It counts as answered and is
	// no failure, and costs no read.
	NotSent bool
}

func (BoardCardMoved) msg() {}

// moveCardBy moves the card of uid one column towards dir (-1 left, +1 right): to the next column that way the card may move
// to, skipping Needs attention.
func moveCardBy(m Model, uid string, dir int) (Model, []Cmd) {
	m, at, cmds, ok := movable(m, uid)
	if !ok {
		return m, cmds
	}
	issue := m.Issues[at]
	viewer := m.BoardViewer()
	targets := MoveTargets(issue, m.boardNow(), viewer)
	from := slices.Index(BoardColumnOrder, ColumnFor(issue, m.boardNow(), viewer))
	for i := from + dir; i >= 0 && i < len(BoardColumnOrder); i += dir {
		if BoardColumnOrder[i] != ColumnAttention && slices.Contains(targets, BoardColumnOrder[i]) {
			return moveCardToColumn(m, at, BoardColumnOrder[i])
		}
	}
	m, wait := m.raiseToast(Toast{Text: fmt.Sprintf("%s can't move further that way.", m.RefName(issue.ProjectName, issue.ShortID))})
	return m, []Cmd{wait}
}

// movable says whether the Issue uid may be moved now and where it is in m.Issues. When it may not, cmds and the returned
// Model are the whole answer: nothing for a Move in flight or an unknown Issue, a failure Notice while disconnected.
func movable(m Model, uid string) (_ Model, at int, cmds []Cmd, ok bool) {
	if m.Moving != "" {
		ref := m.Moving
		if i := slices.IndexFunc(m.Issues, func(i Issue) bool { return i.UID == m.Moving }); i >= 0 {
			ref = m.RefName(m.Issues[i].ProjectName, m.Issues[i].ShortID)
		}
		return m.say(ref + " is still moving."), 0, nil, false
	}
	at = slices.IndexFunc(m.Issues, func(i Issue) bool { return i.UID == uid })
	if at < 0 {
		return m, 0, nil, false
	}
	if m.ReadOnly { // before Stale: a daemon run with --insecure-readonly refuses the event stream, so its Pane is always stale
		return m.fail(ReadOnlyRefusal), 0, nil, false
	}
	if m.Stale {
		return m.fail(Cannot("move", "", ErrDisconnected)), 0, nil, false
	}
	return m, at, nil, true
}

// moveCardToColumn moves the Issue m.Issues[at] to the column target: Done opens the Close card, any other column sends the plan.
func moveCardToColumn(m Model, at int, target string) (Model, []Cmd) {
	issue := m.Issues[at]
	plan, ok := PlanBoardMove(issue, target, m.boardNow(), m.BoardViewer())
	switch {
	case !ok:
		return m, nil
	case plan.Close:
		m.SelectedUID = issue.UID
		return openClose(m), nil
	}
	m.Moving = issue.UID
	return m, []Cmd{MoveBoardCardCmd{Connection: m.Connection, Workspace: m.Workspace, ProjectID: issue.ProjectID, UID: issue.UID, Actor: m.Actor, Revision: issue.Revision, Plan: plan}}
}

// updateBoardMoved reads the snapshot again and keeps Moving until it lands, so a further move is never planned from the Issues
// the move has already changed.
func updateBoardMoved(m Model, msg BoardCardMoved) (Model, []Cmd) {
	if msg.NotSent {
		if m.Moving == msg.UID {
			m.Moving, m.moveAnswered = "", false
		}
		return m, nil
	}
	m.Moving, m.moveAnswered = msg.UID, true
	ref := msg.UID
	if i := slices.IndexFunc(m.Issues, func(i Issue) bool { return i.UID == msg.UID }); i >= 0 {
		ref = m.RefName(m.Issues[i].ProjectName, m.Issues[i].ShortID)
	}
	landed := strings.Join(msg.Landed, ", ")
	if msg.Err == nil && !msg.Conflict && m.LaneViewShown() && m.SelectedUID == msg.UID {
		// the card leaves this column with the next read: the selection goes on to the next card, else the one before
		rows := m.boardRows()
		if at := slices.IndexFunc(rows, func(r IssueRow) bool { return r.UID == msg.UID }); at >= 0 {
			if next := at + 1; next < len(rows) {
				m.SelectedUID = rows[next].UID
			} else if at > 0 {
				m.SelectedUID = rows[at-1].UID
			}
		}
	}
	switch {
	case msg.Err != nil && landed != "":
		m = m.fail(Cannot("move", "", msg.Err) + fmt.Sprintf(" %s was only partly moved: %s.", ref, landed))
	case msg.Err != nil:
		m = m.fail(Cannot("move", "", msg.Err))
	case msg.Conflict && landed != "":
		m = m.fail(fmt.Sprintf("%s was only partly moved: %s; it changed meanwhile and the Board is read again.", ref, landed))
		m.etag = ""
	case msg.Conflict:
		m = m.fail(fmt.Sprintf("%s changed since the Board showed it; the Board is read again.", ref))
		m.etag = ""
	}
	return snapshotChanged(m.issueWritten(msg.UID))
}

// MoveCardMsg is a pick of a card menu's Move to row: the card of UID goes to the column Column.
type MoveCardMsg struct{ UID, Column string }

func (MoveCardMsg) msg() {}

func moveCardPicked(m Model, msg MoveCardMsg) (Model, []Cmd) {
	m.Board.menu = ""
	m, at, cmds, ok := movable(m, msg.UID)
	if !ok {
		return m, cmds
	}
	m.SelectedUID = msg.UID
	return moveCardToColumn(m, at, msg.Column)
}
