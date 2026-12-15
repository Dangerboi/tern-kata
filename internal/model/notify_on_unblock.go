package model

import "github.com/Dangerboi/tern-kata/internal/kataversion"

// NotifyOnUnblockKey is the Issue metadata kata (v0.27 and newer) reads to send an inbox request to the Issue's owner, or its
// author when unowned, once no open Issue blocks it.
const NotifyOnUnblockKey = "notify_on_unblock"

// notifyOnUnblockFloor is the first kata daemon whose sweeper acts on NotifyOnUnblockKey; an older one stores it as plain metadata.
const notifyOnUnblockFloor = "v0.27.0"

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
// Issue is never swept, and a daemon known to be older than kata v0.27 would store the flag and do nothing with it.
func NotifyOnUnblockRefusal(issue Issue, daemonVersion string) string {
	if IsClosed(issue) {
		return ClosedIssueRefusal
	}
	if DaemonOlderThan(daemonVersion, notifyOnUnblockFloor) {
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

// sendNotifyOnUnblock writes the value the flag does not have now, named as "on" or "off", so a stale view never flips it the wrong
// way and a repeated write changes nothing.
func sendNotifyOnUnblock(m Model) (Model, []Cmd) {
	target := "on"
	if issue := m.issueByUID(m.FieldForm.UID); issue != nil && IssueNotifyOnUnblock(*issue) {
		target = "off"
	}
	return writeFieldValue(m, target)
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
