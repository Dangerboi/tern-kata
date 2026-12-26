package model

import "slices"

// The Issue actions menu of the Luau window hook (a ⌥-click on a kata link) sends the Pane an act and a `<project>/<id>` reference.
// Comment, close and claim act on the Issue the detail shows, so each opens the Issue as select-issue does and does its thing
// once it has arrived.
const (
	CommentIssueAction Action = "comment-issue"
	ClaimIssueAction   Action = "claim-issue"
	// CloseIssueAction is the act of the menu's Close as done…; the keymap's OpenClose (the `x` key on the selected row) has the
	// same name and a handler of its own.
	CloseIssueAction = OpenClose
)

// pendingAct is what an Issue menu act does once the Issue named by ref is shown.
type pendingAct struct {
	ref    string
	action Action
}

var actPhrase = map[Action]string{
	CommentIssueAction: "comment on an Issue",
	CloseIssueAction:   "close an Issue",
	ClaimIssueAction:   "claim an Issue",
}

// issueActOn is the comment-issue, close-issue and claim-issue acts. Under an open card, help sheet or search it raises the toast
// showHeldRuns raises (a click on a window mount shows nothing else for a refusal); on the error screen, which already says what is
// wrong, it does nothing.
func issueActOn(m Model, action Action, ref string) (Model, []Cmd) {
	if !slices.Contains(pageModes, m.CurrentMode()) {
		if m.OnErrorScreen() && !m.covered() {
			return m, nil
		}
		m, wait := m.raiseToast(Toast{Text: "Close what is open to " + actPhrase[action] + "."})
		return m, []Cmd{wait}
	}
	if m.ReadOnly {
		m, wait := m.raiseToast(Toast{Text: ReadOnlyRefusal})
		return m, []Cmd{wait}
	}
	m, cmds := openIssue(m, ref)
	if m.openRef == ref { // the Issue is being read; a Project the Pane lacks or a malformed reference has already failed
		m.then = &pendingAct{ref: ref, action: action}
	}
	return m, cmds
}

// runPendingAct does what the act that opened msg's Issue asked, once openByReference showed it.
func (m Model) runPendingAct(msg IssueOpened, cmds []Cmd) (Model, []Cmd) {
	pending := m.then
	if pending == nil || pending.ref != msg.Ref || m.openRef != "" || msg.Selected == nil || msg.Selected.Issue == nil {
		return m, cmds
	}
	m.then = nil
	if m.ReadOnly { // the answer arrived while the Issue was being read
		m, wait := m.raiseToast(Toast{Text: ReadOnlyRefusal})
		return m, append(cmds, wait)
	}
	var more []Cmd
	switch pending.action {
	case CommentIssueAction:
		if draft, open := m.Drafts[m.SelectedUID]; open && !draft.Comment {
			var wait Cmd
			m, wait = m.raiseToast(Toast{Text: "Finish or discard the edit of " + m.RefName(msg.Selected.Issue.ProjectName, msg.Selected.Issue.ShortID) + " to comment on it."})
			more = []Cmd{wait}
		} else {
			m = startDraft(m, true)
		}
	case CloseIssueAction:
		m = openClose(m)
	case ClaimIssueAction:
		m, more = openField(m, ClaimAction)
	}
	return m, append(cmds, more...)
}
