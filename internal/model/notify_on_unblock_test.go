package model_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestIssueNotifyOnUnblockReadsOnlyATrueBooleanOnAnOpenIssue(t *testing.T) {
	for name, tc := range map[string]struct {
		issue model.Issue
		want  bool
	}{
		"true":   {model.Issue{Metadata: map[string]any{model.NotifyOnUnblockKey: true}}, true},
		"text":   {model.Issue{Metadata: map[string]any{model.NotifyOnUnblockKey: "true"}}, false},
		"false":  {model.Issue{Metadata: map[string]any{model.NotifyOnUnblockKey: false}}, false},
		"absent": {model.Issue{}, false},
		"closed": {model.Issue{Status: "closed", Metadata: map[string]any{model.NotifyOnUnblockKey: true}}, false},
	} {
		if got := model.IssueNotifyOnUnblock(tc.issue); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

func TestNotifyOnUnblockRecipientIsTheOwnerElseTheAuthor(t *testing.T) {
	owner := "alice"
	if got := model.NotifyOnUnblockRecipient(model.Issue{Owner: &owner, Author: "bob"}); got != "alice" {
		t.Errorf("owned: %q", got)
	}
	if got := model.NotifyOnUnblockRecipient(model.Issue{Author: "bob"}); got != "bob" {
		t.Errorf("unowned: %q", got)
	}
}

func notifyModel(version string, issue model.Issue) model.Model {
	issue.UID, issue.ProjectID = "issue", 2
	return model.Model{Actor: "reviewer", SelectedUID: "issue", Daemon: model.Daemon{Version: version}, Issues: []model.Issue{issue}}
}

func writeOf(cmds []model.Cmd) (model.WriteField, bool) {
	for _, c := range cmds {
		if w, ok := c.(model.WriteField); ok {
			return w, true
		}
	}
	return model.WriteField{}, false
}

func TestShiftBWritesTheTargetValueFromTheIssuesFlag(t *testing.T) {
	for _, tc := range []struct {
		name     string
		metadata map[string]any
		want     string
	}{
		{"unset", nil, "on"},
		{"off", map[string]any{model.NotifyOnUnblockKey: false}, "on"},
		{"on", map[string]any{model.NotifyOnUnblockKey: true}, "off"},
	} {
		m := notifyModel("v0.27.0", model.Issue{Metadata: tc.metadata})
		_, cmds := model.Update(m, model.KeyMsg{Chord: "shift+b"})
		want := model.WriteField{UID: "issue", ProjectID: 2, Action: model.NotifyOnUnblockAction, Value: tc.want, Actor: "reviewer"}
		if w, ok := writeOf(cmds); !ok || w != want {
			t.Errorf("%s: %#v, want %#v", tc.name, cmds, want)
		}
	}
}

func TestShiftBIsSentWhenTheDaemonVersionIsUnknown(t *testing.T) {
	_, cmds := model.Update(notifyModel("", model.Issue{}), model.KeyMsg{Chord: "shift+b"})
	if _, ok := writeOf(cmds); !ok {
		t.Fatalf("no write: %#v", cmds)
	}
}

func TestShiftBIsRefusedOnAClosedIssueAndOnAnOldDaemon(t *testing.T) {
	m, cmds := model.Update(notifyModel("v0.27.0", model.Issue{Status: "closed"}), model.KeyMsg{Chord: "shift+b"})
	if _, wrote := writeOf(cmds); wrote || m.NoticeKind != model.NoticeFail || m.Notice == "" {
		t.Errorf("closed: notice %q cmds %#v", m.Notice, cmds)
	}
	m, cmds = model.Update(notifyModel("v0.26.0", model.Issue{}), model.KeyMsg{Chord: "shift+b"})
	if _, wrote := writeOf(cmds); wrote || m.NoticeKind != model.NoticeFail || !strings.Contains(m.Notice, "v0.27") || !strings.Contains(m.Notice, "v0.26.0") {
		t.Errorf("old daemon: notice %q cmds %#v", m.Notice, cmds)
	}
}

func TestAnUnblockRequestFromKataReadsAsARequestFromSystem(t *testing.T) {
	slot, err := model.ReadNotificationSlot(model.NotificationKey("alice"), `{"from":"system","message":"No open blockers remain.","blockers":["uid-1","*"]}`)
	if err != nil || slot.From != "system" || slot.Message != "No open blockers remain." || slot.Address != "alice" {
		t.Fatalf("slot %+v, err %v", slot, err)
	}
}

func TestShiftBOnTheBoardReadsTheSnapshotsFlagNotTheHiddenDetails(t *testing.T) {
	on := map[string]any{model.NotifyOnUnblockKey: true}
	m := notifyModel("v0.27.0", model.Issue{})
	m.Cols, m.Bound, m.Project = 160, true, model.Project{ID: 2, UID: "p", Name: "work"}
	// The detail was loaded with the flag off; the Board hides it, so its copy goes stale once the snapshot shows the flag on.
	m = withDetail(m, &model.IssueDetailData{Issue: &model.Issue{UID: "issue", ProjectID: 2}})
	if m.DetailAuthority() == nil {
		t.Fatal("the detail did not load")
	}
	m, _ = model.Update(m, model.KeyMsg{Chord: "b"})
	if m.Page != model.PageBoard {
		t.Fatalf("page %v, want the Board", m.Page)
	}
	m.Issues = []model.Issue{{UID: "issue", ProjectID: 2, Metadata: on}}
	_, cmds := model.Update(m, model.KeyMsg{Chord: "shift+b"})
	if w, ok := writeOf(cmds); !ok || w.Value != "off" {
		t.Fatalf("%#v, want a write of off", cmds)
	}
	if issue, ok := m.LoadedIssue("issue"); !ok || !model.IssueNotifyOnUnblock(issue) {
		t.Errorf("the Board's card menu draws %+v, want the snapshot's Issue with the flag on", issue)
	}
}

func TestAFailedUnblockWriteIsRetriedWithTheSameValue(t *testing.T) {
	m := notifyModel("v0.27.0", model.Issue{})
	m, cmds := model.Update(m, model.KeyMsg{Chord: "shift+b"})
	if w, ok := writeOf(cmds); !ok || w.Value != "on" {
		t.Fatalf("first write %#v", cmds)
	}
	m, _ = model.Update(m, model.FieldWritten{UID: "issue", Err: errors.New("down")})
	// Another view of the Issue arrives with the flag already on, as if the first write had landed.
	m.Issues = []model.Issue{{UID: "issue", ProjectID: 2, Metadata: map[string]any{model.NotifyOnUnblockKey: true}}}
	_, cmds = model.Update(m, model.KeyMsg{Chord: "enter"})
	if w, ok := writeOf(cmds); !ok || w.Value != "on" {
		t.Fatalf("retry %#v, want the same value on", cmds)
	}
}

func TestAnOldDaemonStillTurnsAnExistingNoticeOff(t *testing.T) {
	on := model.Issue{Metadata: map[string]any{model.NotifyOnUnblockKey: true}}
	if got := model.NotifyOnUnblockRefusal(on, "v0.26.0"); got != "" {
		t.Errorf("off on v0.26: %q", got)
	}
	_, cmds := model.Update(notifyModel("v0.26.0", on), model.KeyMsg{Chord: "shift+b"})
	if w, ok := writeOf(cmds); !ok || w.Value != "off" {
		t.Errorf("%#v", cmds)
	}
	if got := model.NotifyOnUnblockRefusal(model.Issue{}, "v0.26.0"); got == "" {
		t.Error("turning on under v0.26 is not refused")
	}
}

func TestClickingTheWhenUnblockedValueKeepsTheDetailFocused(t *testing.T) {
	for _, cols := range []int{160, 90} {
		m := withDetail(model.Model{Cols: cols, Actor: "reviewer", Focus: model.ColumnDetail, SelectedUID: "issue", Daemon: model.Daemon{Version: "v0.27.0"},
			Issues: []model.Issue{{UID: "issue", ProjectID: 2}}}, &model.IssueDetailData{Issue: &model.Issue{UID: "issue", ProjectID: 2}})
		next, cmds := model.Update(m, model.DetailFactPressMsg{UID: "issue", Chord: "shift+b"})
		if w, ok := writeOf(cmds); !ok || w.Value != "on" {
			t.Errorf("%d cols: %#v", cols, cmds)
		}
		if next.Focus != model.ColumnDetail {
			t.Errorf("%d cols: focus %v, want the detail", cols, next.Focus)
		}
	}
}

func TestShiftBIsNotUndoable(t *testing.T) {
	m := notifyModel("v0.27.0", model.Issue{})
	m, _ = model.Update(m, model.KeyMsg{Chord: "shift+b"})
	m, _ = model.Update(m, model.FieldWritten{UID: "issue"})
	m, _ = model.Update(m, model.KeyMsg{Chord: "u"})
	if !strings.Contains(m.Notice, "the unblock notice cannot be undone") {
		t.Errorf("notice %q", m.Notice)
	}
}

func TestDetailBlockedByReadsTheDetailsLinksNotTheSnapshots(t *testing.T) {
	issue := model.Issue{UID: "issue", ProjectID: 2}
	m := notifyModel("v0.27.0", model.Issue{})
	m, _ = model.Update(m, model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{issue}}})
	m, _ = model.Update(m, model.DetailLoaded{UID: "issue", Selected: &model.IssueDetailData{Issue: &issue,
		Links: []model.Link{{Type: "blocks", FromIssueUID: "other-project", ToIssueUID: "issue"}}}})
	if !m.DetailBlockedBy() {
		t.Error("a blocker in another Project is not seen")
	}
}

func TestNotifyOnUnblockRecipientShowsTheActorNameAndFallsBackFromAnEmptyOwner(t *testing.T) {
	federated := "alice [member:" + strings.Repeat("a", 36) + "; enrollment:" + strings.Repeat("b", 36) + "]"
	if got := model.NotifyOnUnblockRecipient(model.Issue{Owner: &federated, Author: "bob"}); got != "alice" {
		t.Errorf("federated owner: %q", got)
	}
	empty := ""
	if got := model.NotifyOnUnblockRecipient(model.Issue{Owner: &empty, Author: "bob"}); got != "bob" {
		t.Errorf("empty owner: %q", got)
	}
}

func TestXOnTheBoardSeesAnIssueClosedElsewhere(t *testing.T) {
	m := notifyModel("v0.27.0", model.Issue{})
	m.Cols, m.Bound, m.Project = 160, true, model.Project{ID: 2, UID: "p", Name: "work"}
	m = withDetail(m, &model.IssueDetailData{Issue: &model.Issue{UID: "issue", ProjectID: 2, Status: "open"}})
	m, _ = model.Update(m, model.KeyMsg{Chord: "b"})
	m.Issues = []model.Issue{{UID: "issue", ProjectID: 2, Status: "closed"}}
	m, _ = model.Update(m, model.KeyMsg{Chord: "x"})
	if m.CloseForm.Open {
		t.Error("X opened the Close card for an Issue the snapshot shows closed")
	}
}

func TestAPickOnADetailFactWhileAnotherIssueLoadsActsOnNothing(t *testing.T) {
	m := withDetail(model.Model{Cols: 160, Actor: "reviewer", Focus: model.ColumnDetail, SelectedUID: "issue", Daemon: model.Daemon{Version: "v0.27.0"},
		Issues: []model.Issue{{UID: "issue", ProjectID: 2}, {UID: "next", ProjectID: 2}}}, &model.IssueDetailData{Issue: &model.Issue{UID: "issue", ProjectID: 2}})
	m.SelectedUID = "next"
	next, cmds := model.Update(m, model.DetailFactPressMsg{UID: "issue", Chord: "shift+b"})
	if _, ok := writeOf(cmds); ok || next.Focus != model.ColumnDetail || next.SelectedUID != "next" {
		t.Errorf("cmds %#v focus %v selected %q", cmds, next.Focus, next.SelectedUID)
	}
}

func TestAToastRaisedInTheDetailStillActsOnItsIssueAfterAnotherIsSelected(t *testing.T) {
	m := model.Model{SelectedUID: "b", Toast: &model.Toast{Seq: 1, UID: "a", Chord: "r", Mode: model.ModeDetail},
		Issues: []model.Issue{{UID: "a", ProjectID: 2, Status: "closed"}, {UID: "b", ProjectID: 2}}}
	_, cmds := model.Update(m, model.ToastPressMsg{Seq: 1})
	for _, cmd := range cmds {
		if reopen, ok := cmd.(model.ReopenIssueCmd); ok && reopen.UID == "a" {
			return
		}
	}
	t.Errorf("pressing the toast sent %#v, want a reopen of a", cmds)
}
