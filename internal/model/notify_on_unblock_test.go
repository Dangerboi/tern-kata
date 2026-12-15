package model_test

import (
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
