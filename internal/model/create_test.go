package model_test

import (
	"errors"
	"github.com/Dangerboi/tern-kata/internal/model"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCreateProjectRule(t *testing.T) {
	for _, tc := range []struct {
		name, key, view string
		selected        bool
		want            int64
		parent          string
	}{
		{"Project", "n", "project", true, 7, ""},
		{"Collection selected", "n", "all-open", true, 9, ""},
		{"Collection bound", "n", "all-open", false, 7, ""},
		{"child", "shift+n", "project", true, 9, "existing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := model.Model{Project: model.Project{ID: 7, UID: "bound"}, Collection: model.Collection{View: tc.view, ProjectUID: "bound"}, Issues: []model.Issue{{UID: "existing", ProjectID: 9}}}
			m.Snapshot.Catalog = []model.CatalogProject{{Project: model.Project{ID: 7, UID: "bound"}}}
			if tc.selected {
				m.SelectedUID = "existing"
			}
			m, _ = model.Update(m, model.KeyMsg{Chord: tc.key})
			if !m.Create.Open || m.Create.ProjectID != tc.want || m.Create.ParentUID != tc.parent {
				t.Fatalf("create: %#v", m.Create)
			}
		})
	}
}

func TestCreateInAProjectTheCatalogNoLongerListsIsRefused(t *testing.T) {
	m := model.Model{Project: model.Project{ID: 7, UID: "bound"}, Collection: model.Collection{View: "project", ProjectUID: "gone"}}
	m, cmds := model.Update(m, model.KeyMsg{Chord: "n"})
	if m.Create.Err == nil || m.Create.Err.Error() != "Select a Project before creating an Issue." {
		t.Fatalf("create error %v; want the Select a Project refusal", m.Create.Err)
	}
	for _, cmd := range cmds {
		switch cmd.(type) {
		case model.LoadFieldLabels, model.CreateIssueCmd:
			t.Fatalf("command %#v sent", cmd)
		}
	}
}

func TestCreateDraft(t *testing.T) {
	m := model.Model{Workspace: "workspace", Actor: "actor", Project: model.Project{ID: 7}, SelectedUID: "parent", Issues: []model.Issue{{UID: "parent", ProjectID: 7}}}
	m, _ = model.Update(m, model.KeyMsg{Chord: "shift+n"})
	m, cmds := model.Update(m, model.KeyMsg{Chord: "ctrl+o"})
	if m.Create.Err == nil {
		t.Fatal("empty title accepted")
	}
	for _, cmd := range cmds {
		if _, ok := cmd.(model.CreateIssueCmd); ok {
			t.Fatal("invalid create requested")
		}
	}
	for _, msg := range []model.Msg{
		model.KeyMsg{Text: " New Issue "}, model.KeyMsg{Chord: "tab"}, model.KeyMsg{Text: "Draft body"},
		model.KeyMsg{Chord: "tab"}, model.FieldLabelsLoaded{UID: model.CreateDraftUID, Labels: []string{"bug", "other"}},
		model.KeyMsg{Text: "bu"}, model.KeyMsg{Chord: "ctrl+space"}, model.KeyMsg{Text: ", custom"},
		model.KeyMsg{Chord: "tab"}, model.KeyMsg{Text: "owner"}, model.KeyMsg{Chord: "tab"}, model.ChooseMsg{Field: model.CreatePriority, Index: 3},
	} {
		m, _ = model.Update(m, msg)
	}
	m, cmds = model.Update(m, model.KeyMsg{Chord: "ctrl+o"})
	found := false
	for _, cmd := range cmds {
		if c, ok := cmd.(model.CreateIssueCmd); ok {
			found = true
			if c.ProjectID != 7 || c.ParentUID != "parent" || c.Title != "New Issue" || c.Body != "Draft body" || c.Owner != "owner" || c.Actor != "actor" || c.Workspace != "workspace" || c.Priority == nil || *c.Priority != 2 || len(c.Labels) != 2 || c.Labels[0] != "bug" || c.Labels[1] != "custom" {
				t.Fatalf("command %#v", c)
			}
		}
	}
	if !found {
		t.Fatal("create missing")
	}
	rejected := errors.New("permission denied\nask owner")
	m, _ = model.Update(m, model.IssueCreated{Err: rejected})
	if !m.Create.Open || m.Create.Saving || !errors.Is(m.Create.Err, rejected) || m.Create.Editor.Text != "Draft body" {
		t.Fatal("rejected Draft lost")
	}
	m, _ = model.Update(m, model.KeyMsg{Chord: "ctrl+o"})
	m, _ = model.Update(m, model.IssueCreated{UID: "created"})
	if m.Create.Open || m.SelectedUID != "created" || !m.ExpandedUIDs["parent"] {
		t.Fatal("new Issue not selected")
	}
	m, _ = model.Update(m, model.SnapshotLoaded{Request: m.RefreshRequest(), Query: m.SnapshotQuery(), Snapshot: model.Snapshot{Issues: []model.Issue{{UID: "parent", ProjectID: 7}}}, ETag: "before"})
	if m.SelectedUID != "created" {
		t.Fatal("early refresh lost created selection")
	}
	m, _ = model.Update(m, model.SnapshotLoaded{Request: m.RefreshRequest(), Query: m.SnapshotQuery(), Snapshot: model.Snapshot{Issues: []model.Issue{{UID: "parent", ProjectID: 7}, {UID: "created", ProjectID: 7}}}, ETag: "after"})
	if m.SelectedUID != "created" {
		t.Fatal("arrival lost created selection")
	}
	m, _ = model.Update(m, model.SnapshotLoaded{Request: m.RefreshRequest(), Query: m.SnapshotQuery(), Snapshot: model.Snapshot{Issues: []model.Issue{{UID: "parent", ProjectID: 7}, {UID: "created", ProjectID: 7}}}, ETag: "later"})
	if m.SelectedUID != "created" {
		t.Fatal("later refresh lost created selection")
	}
}

func TestCreateDiscardAndValidation(t *testing.T) {
	for _, tc := range []struct {
		name          string
		messages      []model.Msg
		open, confirm bool
	}{
		{"empty", []model.Msg{model.KeyMsg{Chord: "escape"}}, false, false},
		{"nonempty", []model.Msg{model.KeyMsg{Text: "title"}, model.KeyMsg{Chord: "escape"}}, true, true},
		{"keep", []model.Msg{model.KeyMsg{Text: "title"}, model.KeyMsg{Chord: "escape"}, model.KeyMsg{Chord: "n"}}, true, false},
		{"discard", []model.Msg{model.KeyMsg{Text: "title"}, model.KeyMsg{Chord: "escape"}, model.KeyMsg{Chord: "y"}}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := model.Model{Project: model.Project{ID: 7}}
			m, _ = model.Update(m, model.KeyMsg{Chord: "n"})
			for _, msg := range tc.messages {
				m, _ = model.Update(m, msg)
			}
			if m.Create.Open != tc.open || m.Create.DiscardConfirm != tc.confirm {
				t.Fatalf("Draft %#v", m.Create)
			}
		})
	}
}

func TestNavigationReleasesExcludedCreatedIssue(t *testing.T) {
	for _, tt := range []struct {
		name string
		msg  model.Msg
	}{
		{"keyboard Issue", model.KeyMsg{Chord: "j"}},
		{"pointer Issue", model.SelectMsg{UID: "second"}},
		{"pointer Collection", model.CollectionSelected{Collection: model.Collection{View: "all-open", Title: "All Open"}}},
		{"reference jump", model.JumpIssueMsg{UID: "second"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			closed := new(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC))
			m := model.Model{Project: model.Project{ID: 7}, Collection: model.Collection{View: "logbook", Title: "Logbook"}, SelectedUID: "first"}
			m = model.WithSnapshotRead(withDetail(m, nil))
			m, _ = model.Update(m, model.SnapshotLoaded{Request: m.RefreshRequest(), Query: m.SnapshotQuery(), Snapshot: model.Snapshot{Issues: []model.Issue{{UID: "first", Status: "closed", ClosedAt: closed}, {UID: "second", Status: "closed", ClosedAt: closed}}}})
			m, _ = model.Update(m, model.KeyMsg{Chord: "n"})
			m, _ = model.Update(m, model.KeyMsg{Text: "Created outside Logbook"})
			m, _ = model.Update(m, model.KeyMsg{Chord: "ctrl+o"})
			m, _ = model.Update(m, model.IssueCreated{UID: "created"})
			m, _ = model.Update(m, tt.msg)
			selected := m.SelectedUID
			m, _ = model.Update(m, model.SnapshotLoaded{Request: m.RefreshRequest(), Query: m.SnapshotQuery(), Snapshot: model.Snapshot{Issues: []model.Issue{{UID: "first", Status: "closed", ClosedAt: closed}, {UID: "second", Status: "closed", ClosedAt: closed}}}})
			if m.SelectedUID == "created" || (selected == "second" && m.SelectedUID != "second") {
				t.Fatalf("live refresh overrode explicit selection: %q -> %q", selected, m.SelectedUID)
			}
		})
	}
}

func TestCreatePasteNormalisesLineBreaks(t *testing.T) {
	m := model.Model{Workspace: "workspace", Actor: "actor", Project: model.Project{ID: 7}, SelectedUID: "parent", Issues: []model.Issue{{UID: "parent", ProjectID: 7}}}
	m, _ = model.Update(m, model.KeyMsg{Chord: "shift+n"})
	m, _ = model.Update(m, model.KeyMsg{Text: "a\r\nb\rc"})
	m, _ = model.Update(m, model.KeyMsg{Chord: "tab"})
	m, _ = model.Update(m, model.KeyMsg{Text: "x\r\ny\rz"})
	if m.Create.Title != "a b c" || m.Create.Editor.Text != "x\ny\nz" {
		t.Fatalf("title %q body %q", m.Create.Title, m.Create.Editor.Text)
	}
}

func TestCreateRefusedWhileReconnectingSaysTheDraftIsKept(t *testing.T) {
	m := model.Model{Workspace: "workspace", Project: model.Project{ID: 7}, SelectedUID: "parent", Issues: []model.Issue{{UID: "parent", ProjectID: 7}}}
	m, _ = model.Update(m, model.KeyMsg{Chord: "shift+n"})
	m.Stale = true
	m, cmds := model.Update(m, model.KeyMsg{Chord: "ctrl+o"})
	if m.Create.Err == nil || !strings.Contains(m.Create.Err.Error(), "disconnected from kata") || !strings.Contains(m.Create.Err.Error(), "Draft is kept") || len(cmds) != 0 {
		t.Fatalf("create error %v, cmds %v; want the disconnected refusal that says the Draft is kept", m.Create.Err, cmds)
	}
}

var errDuplicateTitle = model.DuplicateIssue{Message: "1 existing issue matches this title", Issues: []model.MatchedIssue{{ShortID: "a1b2", Status: "open", Title: "Fix login"}}}

// refusedCard is a Create card kata has just refused as a duplicate, with the key of the refused request.
func refusedCard(t *testing.T) (model.Model, string) {
	t.Helper()
	m, _ := model.Update(model.Model{}, model.Start{Nonce: "run1"})
	m.Loading, m.Project = false, model.Project{ID: 7}
	m, _ = clickPress(m, "n")
	m = typed(m, "Fix login")
	m, cmds := model.Update(m, model.KeyMsg{Chord: "ctrl+o"})
	first := keyOf(t, cmds)
	if cmds[0].(model.CreateIssueCmd).Force {
		t.Fatal("the first request is forced")
	}
	m, _ = model.Update(m, model.IssueCreated{Err: errDuplicateTitle})
	return m, first
}

func TestCreateAnywaySendsTheRefusedRequestForced(t *testing.T) {
	m, first := refusedCard(t)
	// Moving between fields changes no text, so the offer stays.
	m, _ = clickPress(m, "tab")
	_, cmds := model.Update(m, model.KeyMsg{Chord: "ctrl+f"})
	if got := keyOf(t, cmds); got != first || !cmds[0].(model.CreateIssueCmd).Force {
		t.Fatalf("create anyway sent %#v, want key %q forced", cmds[0], first)
	}
}

func TestEditingTheTitleOrBodyWithdrawsCreateAnyway(t *testing.T) {
	for name, edit := range map[string]func(model.Model) model.Model{
		"title": func(m model.Model) model.Model { return typed(m, "!") },
		"body":  func(m model.Model) model.Model { return typedInto(m, model.CreateBody, "x") },
	} {
		m, _ := refusedCard(t)
		m = edit(m)
		if _, ok := m.CreateDuplicate(); ok {
			t.Errorf("%s edit: the offer stands", name)
		}
		if _, cmds := model.Update(m, model.KeyMsg{Chord: "ctrl+f"}); len(cmds) != 0 {
			t.Errorf("%s edit: ctrl+f sent %v", name, cmds)
		}
	}
}

func TestCreateAnywayKeepsTheChildsParentLabelsAndPriority(t *testing.T) {
	m := model.Model{Project: model.Project{ID: 7}, SelectedUID: "parent", Issues: []model.Issue{{UID: "parent", ProjectID: 7}}}
	m, _ = model.Update(m, model.KeyMsg{Chord: "shift+n"})
	m = typedInto(typedInto(typed(m, "Fix login"), model.CreateLabels, "bug, ui"), model.CreatePriority, "")
	m, _ = clickPress(m, "right", "right")
	m, _ = clickPress(m, "ctrl+o")
	m, _ = model.Update(m, model.IssueCreated{Err: errDuplicateTitle})
	_, cmds := model.Update(m, model.KeyMsg{Chord: "ctrl+f"})
	if len(cmds) != 1 {
		t.Fatalf("cmds %v", cmds)
	}
	got := cmds[0].(model.CreateIssueCmd)
	if !got.Force || got.ParentUID != "parent" || !slices.Equal(got.Labels, []string{"bug", "ui"}) || got.Priority == nil || *got.Priority != 1 {
		t.Fatalf("create anyway sent %#v", got)
	}
}

func TestADaemonSwitchWithdrawsCreateAnyway(t *testing.T) {
	m, _ := refusedCard(t)
	m.Connection++
	if _, ok := m.CreateDuplicate(); ok {
		t.Error("the offer stands")
	}
	if _, cmds := model.Update(m, model.KeyMsg{Chord: "ctrl+f"}); len(cmds) != 0 {
		t.Errorf("ctrl+f sent %v", cmds)
	}
}

func TestARefusedQuickCreateWithNowhereToWaitNamesTheMatches(t *testing.T) {
	m, _ := model.Update(model.Model{}, model.Start{Nonce: "run1"})
	m.Loading, m.Project = false, model.Project{ID: 7}
	m.Snapshot.Catalog = []model.CatalogProject{{Project: model.Project{ID: 7, Name: "demo"}}}
	m, _ = clickPress(m, "n")
	refusal := model.DuplicateIssue{Message: "5 existing issues match this title"}
	for _, id := range []string{"a1", "b2", "c3", "d4", "e5"} {
		refusal.Issues = append(refusal.Issues, model.MatchedIssue{ShortID: id, Status: "open", Title: "Fix login"})
	}
	refusal.Issues[1].Status = "closed"
	sent := model.CreateIssueCmd{ProjectID: 7, Title: "Fix login", Quick: true, Key: "modal-1"}
	m, _ = model.Update(m, model.IssueCreated{Quick: &sent, Err: refusal})
	want := `Could not create "Fix login": 5 existing issues match this title. Matches: demo#a1 (open) "Fix login"; demo#b2 (closed) "Fix login"; demo#c3 (open) "Fix login"; and 2 more. Its text was not kept.`
	if m.Toast == nil || m.Toast.Text != want {
		t.Fatalf("toast %+v, want %q", m.Toast, want)
	}
}

func TestOtherCreateErrorsOfferNothing(t *testing.T) {
	m, _ := clickPress(model.Model{Project: model.Project{ID: 7}}, "n")
	m, _ = clickPress(typed(m, "Fix login"), "ctrl+o")
	m, _ = model.Update(m, model.IssueCreated{Err: errTest})
	if _, ok := m.CreateDuplicate(); ok || m.Create.Err == nil || m.Create.Err.Error() != "Network down." {
		t.Fatalf("create error %v", m.Create.Err)
	}
}

func TestARefusedQuickCreateOffersCreateAnywayOnTheCard(t *testing.T) {
	m, _ := model.Update(model.Model{}, model.Start{Nonce: "run1"})
	m.Loading, m.Project = false, model.Project{ID: 7}
	sent := model.CreateIssueCmd{ProjectID: 7, Title: "Fix login", Labels: []string{}, Quick: true, Key: "modal-1"}
	m, _ = model.Update(m, model.IssueCreated{Quick: &sent, Err: errDuplicateTitle})
	_, cmds := model.Update(m, model.KeyMsg{Chord: "ctrl+f"})
	if len(cmds) != 1 {
		t.Fatalf("cmds %v", cmds)
	}
	if got := cmds[0].(model.CreateIssueCmd); got.Key != "modal-1" || !got.Force || got.Quick {
		t.Fatalf("create anyway sent %#v", got)
	}
}
