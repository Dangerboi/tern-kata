package model

import "github.com/Dangerboi/tern-kata/internal/kataversion"

// NotifyOnUnblockKey is the Issue metadata kata (v0.27 and newer) reads to send an inbox request to the Issue's owner, or its
// author when unowned, once no open Issue blocks it.
const NotifyOnUnblockKey = "notify_on_unblock"

// NotifyOnUnblockFloor is the first kata daemon whose sweeper acts on NotifyOnUnblockKey; an older one stores it as plain metadata.
const NotifyOnUnblockFloor = "v0.27.0"

// IssueNotifyOnUnblock reads the flag as kata does: only a JSON true counts, and a closed Issue is never swept.
func IssueNotifyOnUnblock(issue Issue) bool {
	on, _ := issue.Metadata[NotifyOnUnblockKey].(bool)
	return on && !IsClosed(issue)
}

// NotifyOnUnblockRecipient is who kata sends the request to: the owner, else the author.
func NotifyOnUnblockRecipient(issue Issue) string {
	if issue.Owner != nil && *issue.Owner != "" {
		return ActorName(*issue.Owner)
	}
	return ActorName(issue.Author)
}

// NotifyOnUnblockRefusal is why the flag cannot be changed on issue under a daemon of this version, or "" when it can: a closed
// Issue is never swept, and a daemon known to be older than kata v0.27 would store a new flag and do nothing with it. Turning an
// existing flag off works on any daemon, as the null patch does.
func NotifyOnUnblockRefusal(issue Issue, daemonVersion string) string {
	if IsClosed(issue) {
		return ClosedIssueRefusal
	}
	if !IssueNotifyOnUnblock(issue) && DaemonOlderThan(daemonVersion, NotifyOnUnblockFloor) {
		return "Unblock notices need kata v0.27 or newer, and this daemon is " + kataversion.Semver(daemonVersion) + "."
	}
	return ""
}

// notifyOnUnblock is `Shift+B`: it turns the notice on or off at once, like Clear owner.
func notifyOnUnblock(m Model) (Model, []Cmd) {
	if m.Stale || m.FieldForm.Saving {
		return m, nil
	}
	issue := m.fieldIssue()
	if issue == nil {
		return m, nil
	}
	if reason := NotifyOnUnblockRefusal(*issue, m.Daemon.Version); reason != "" {
		return m.fail(Refused("set", "the unblock notice on "+m.RefOf(issue.QualifiedID), Clause(reason))), nil
	}
	return openField(m, NotifyOnUnblockAction)
}

// pressDetailFact runs the chord of a click on a fact of the shown detail, in place: the selection, the focus and the detail's cursor
// stay as they are. While another Issue loads the detail still shows the earlier one, and a click there acts on nothing.
func pressDetailFact(m Model, msg DetailFactPressMsg) (Model, []Cmd) {
	if m.covered() || msg.UID == "" || m.SelectedUID != msg.UID || m.DetailIssueUID() != msg.UID {
		return m, nil
	}
	m = m.clearNotice()
	next, cmds, _ := runChord(m, msg.Chord, ModeDetail)
	return next, cmds
}

// sendNotifyOnUnblock writes the value the flag does not have now, named as "on" or "off", read from the Issue the label shows. The
// first write fixes it in the card's Value, so a retry after a failure sends the same value and changes nothing twice.
func sendNotifyOnUnblock(m Model) (Model, []Cmd) {
	f := &m.FieldForm
	if f.Value != "on" && f.Value != "off" {
		f.Value = "on"
		if issue := m.issueByUID(f.UID); issue != nil && IssueNotifyOnUnblock(*issue) {
			f.Value = "off"
		}
	}
	return writeFieldValue(m, f.Value)
}

// DetailBlockedBy reports whether a blocks Link points at the shown Issue.
func (m Model) DetailBlockedBy() bool {
	detail := m.DetailAuthority()
	if detail == nil || detail.Issue == nil {
		return false
	}
	for _, l := range detail.Links {
		if l.Type == "blocks" && l.ToIssueUID == detail.Issue.UID {
			return true
		}
	}
	return false
}
