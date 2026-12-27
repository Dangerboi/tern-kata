package view

import (
	"slices"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/stencil-hq/tern/sdk/go/tern/ui"
)

type contextMenuRow struct {
	action model.Action
	label  string
	// group numbers the rows that belong together: a separator is drawn where it changes.
	group int
	keys  []string
	chord string
}

// contextMenuKeys are the rows of one menu with their key caps and chords, read from the bindings of mode once: a list, a Board or
// a detail draws many menus of the one set.
type contextMenuKeys struct {
	mode model.Mode
	rows []contextMenuRow
	// moves, set for a Board card's menu, gives the columns the Issue's card may move to; the menu then has a Move to row for each of
	// Open and In progress. Moving to Done is the Close row.
	moves func(model.Issue) []string
	// daemon is the connected daemon's version, which the unblock notice row is refused on when it is older than kata v0.27.
	daemon string
	// readOnly says the connection is read-only: the rows that write are disabled with that reason.
	readOnly bool
}

func newMenuKeys(mode model.Mode, rows []contextMenuRow) contextMenuKeys {
	menu := contextMenuKeys{mode: mode}
	for _, row := range rows {
		if row.keys, row.chord = cardKeys(mode, row.action); row.chord != "" {
			menu.rows = append(menu.rows, row)
		}
	}
	return menu
}

// newContextMenuKeys lists the rows of an Issue's menu in their groups. A row ends in an ellipsis only where it opens a card; a
// row whose action has no binding in mode is left out. Delete is not here: a destructive row in a quick menu invites a
// misclick, so it stays a key.
func newContextMenuKeys(mode model.Mode, open model.Action) contextMenuKeys {
	return newMenuKeys(mode, []contextMenuRow{
		{action: open, label: "Open", group: 0},
		{action: model.OpenClose, label: "Close…", group: 1},
		{action: model.ReopenAction, label: "Reopen", group: 1},
		{action: model.PriorityAction, label: "Priority…", group: 2},
		{action: model.OpenDates, label: "Dates…", group: 2},
		{action: model.AssignOwnerAction, label: "Owner…", group: 2},
		{action: model.AddLabelAction, label: "Labels…", group: 2},
		{action: model.NotifyOnUnblockAction, label: "Tell when unblocked", group: 2},
		{action: model.OpenMoveProject, label: "Move to Project…", group: 3},
		{action: model.OpenAgentCardAction, label: "Agents…", group: 3},
		{action: model.NewChild, label: "New child…", group: 4},
	})
}

// menuLine is one row of an Issue's menu, or a separator between its groups: act is what a pick sends, reason why the row is
// disabled ("" when it is on offer).
type menuLine struct {
	sep                bool
	act, label, reason string
	keys               []string
}

// lines lists the rows of the menu of the Issue uid, a row of its detail when row is set. refusal says why a row's action is
// disabled, "" when it is on offer; skip leaves a row out. A read-only connection disables every row that writes.
func (k contextMenuKeys) lines(uid, row string, refusal func(model.Action) string, skip func(model.Action) bool) []menuLine {
	lines := make([]menuLine, 0, len(k.rows)+4)
	group := -1
	for _, r := range k.rows {
		if skip != nil && skip(r.action) {
			continue
		}
		if group >= 0 && r.group != group {
			lines = append(lines, menuLine{sep: true})
		}
		group = r.group
		var reason string
		if k.readOnly && model.Writes(r.action) {
			reason = model.ReadOnlyRefusal
		} else {
			reason = refusal(r.action)
		}
		lines = append(lines, menuLine{act: ContextMenuPickClick(uid, k.mode, row, r.chord), label: r.label, keys: r.keys, reason: reason})
	}
	return lines
}

// entries are lines as the rows of Tern's own menus.
func (k contextMenuKeys) entries(uid, row string, refusal func(model.Action) string, skip func(model.Action) bool) []ui.MenuEntry {
	return menuEntries(k.lines(uid, row, refusal, skip))
}

func menuEntries(lines []menuLine) []ui.MenuEntry {
	menu := make([]ui.MenuEntry, len(lines))
	for i, line := range lines {
		if line.sep {
			menu[i] = ui.MenuSep
			continue
		}
		item := ui.MenuItem{ID: line.act, Label: line.label, Keys: line.keys}
		if line.reason != "" {
			item.Disabled = ui.Because(line.reason)
		}
		menu[i] = item
	}
	return menu
}

// issueLines are the rows of an Issue's own menu: Reopen only for a closed Issue.
func (k contextMenuKeys) issueLines(issue model.Issue) []menuLine {
	closed := model.IsClosed(issue)
	if model.IssueNotifyOnUnblock(issue) {
		for i := range k.rows {
			if k.rows[i].action == model.NotifyOnUnblockAction {
				k.rows = slices.Clone(k.rows)
				k.rows[i].label = "Stop unblock notice"
				break
			}
		}
	}
	lines := k.lines(issue.UID, "", func(action model.Action) string {
		if action == model.NotifyOnUnblockAction {
			return model.NotifyOnUnblockRefusal(issue, k.daemon)
		}
		if action == model.OpenAgentCardAction {
			// The row acts as `w`, which asks for the Issue's worktree before it refuses a closed Issue.
			return ""
		}
		return model.IssueRefusal(issue, action)
	},
		func(action model.Action) bool { return action == model.ReopenAction && !closed })
	if k.moves == nil {
		return lines
	}
	var moves []menuLine
	reason := ""
	if k.readOnly {
		reason = model.ReadOnlyRefusal
	}
	for _, column := range k.moves(issue) {
		if column == model.ColumnOpen || column == model.ColumnInProgress {
			moves = append(moves, menuLine{act: CardMoveClick(issue.UID, column), label: "Move to " + model.ColumnTitle(column), reason: reason})
		}
	}
	// The Move to rows end the group that holds Close and Reopen: before its separator.
	at, seen := len(lines), 0
	for i, line := range lines {
		if line.sep {
			if seen++; seen == 2 {
				at = i
				break
			}
		}
	}
	return slices.Insert(lines, at, moves...)
}

func (k contextMenuKeys) of(issue model.Issue) []ui.MenuEntry {
	return menuEntries(k.issueLines(issue))
}

func rowMode(m model.Model) model.Mode {
	if m.LaneViewShown() {
		return model.ModeLane
	}
	return model.ModeList
}
