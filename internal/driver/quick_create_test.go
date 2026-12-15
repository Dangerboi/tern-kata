package driver_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

// The create-issue act is the quick-create modal's send: a JSON request naming the Project, the fields, the claim and the
// idempotency key the modal made when it opened.

const quickRequest = `{"project":"infra","title":"  Water the plants ","priority":2,"labels":["home"," garden ",""],"body":"every day","claim":true,"key":"k-1"}`

func createIssueAct(value string) model.Msg {
	return view.DecodeAction("", string(model.CreateIssueAction), value)
}

func createCmds(out driver.Output) []model.CreateIssueCmd {
	var found []model.CreateIssueCmd
	for _, c := range out.Cmds {
		if cmd, ok := c.(model.CreateIssueCmd); ok {
			found = append(found, cmd)
		}
	}
	return found
}

func oneQuickCreate(t *testing.T, out driver.Output) model.CreateIssueCmd {
	t.Helper()
	found := createCmds(out)
	if len(found) != 1 {
		t.Fatalf("cmds %#v, want one create", out.Cmds)
	}
	return found[0]
}

func TestCreateIssueSendsTheFieldsTheClaimAndTheKeyToTheNamedProject(t *testing.T) {
	s := issuesPane(t)
	out := step(t, s, createIssueAct(quickRequest))
	cmd := oneQuickCreate(t, out)
	if cmd.ProjectID != 8 || cmd.Title != "Water the plants" || cmd.Body != "every day" || !slices.Equal(cmd.Labels, []string{"home", "garden"}) ||
		cmd.Priority == nil || *cmd.Priority != 2 || !cmd.Claim || !cmd.Quick || cmd.Key != "k-1" {
		t.Errorf("create = %+v; want infra's id 8, the trimmed fields, priority 2, claim, quick and key k-1", cmd)
	}
	m := out.State.Model
	if m.SelectedUID != s.Model.SelectedUID || m.Create.Open || m.Toast != nil {
		t.Errorf("selected %q (was %q), create card open %v, toast %v; want the Pane to stay as it was", m.SelectedUID, s.Model.SelectedUID, m.Create.Open, m.Toast)
	}
}

func TestCreateIssueWithoutAPriorityOrKeySendsNoPriorityAndMintsAKey(t *testing.T) {
	out := step(t, issuesPane(t), createIssueAct(`{"project":"work","title":"x","priority":null,"labels":[],"body":"","claim":false}`))
	cmd := oneQuickCreate(t, out)
	if cmd.Priority != nil || cmd.Claim || cmd.Key == "" || cmd.ProjectID != 7 {
		t.Errorf("create = %+v; want no priority, no claim, a minted key, work's id 7", cmd)
	}
}

func TestCreateIssueDoesNotDependOnAnOpenCard(t *testing.T) {
	s := step(t, issuesPane(t), key("n")).State
	if !s.Model.Create.Open {
		t.Fatal("fixture: n did not open the Create card")
	}
	s = typed(t, s, "half typed")
	out := step(t, s, createIssueAct(quickRequest))
	oneQuickCreate(t, out)
	if m := out.State.Model; !m.Create.Open || m.Create.Title != "half typed" || m.Create.Saving {
		t.Errorf("create card = open %v title %q saving %v; want the open card untouched", m.Create.Open, m.Create.Title, m.Create.Saving)
	}
}

func TestAResentCreateIssueKeepsItsKey(t *testing.T) {
	s := issuesPane(t)
	first := oneQuickCreate(t, step(t, s, createIssueAct(quickRequest)))
	again := oneQuickCreate(t, step(t, s, createIssueAct(quickRequest)))
	if first.Key != "k-1" || again.Key != first.Key {
		t.Errorf("keys %q and %q; want the request's k-1 both times", first.Key, again.Key)
	}
}

func TestCreateIssueRefusesWhatItCannotSendWithAToast(t *testing.T) {
	for name, tt := range map[string]struct{ value, want string }{
		"blank title":     {`{"project":"work","title":"  ","labels":[],"key":"k"}`, "enter a title"},
		"unknown project": {`{"project":"nope","title":"x","labels":[],"key":"k"}`, `kata Project "nope" not found`},
		"bad priority":    {`{"project":"work","title":"x","priority":9,"labels":[],"key":"k"}`, "priority"},
		"not json":        {`work: x`, "create-issue"},
	} {
		out := step(t, issuesPane(t), createIssueAct(tt.value))
		if len(createCmds(out)) != 0 {
			t.Errorf("%s: a create was sent: %#v", name, out.Cmds)
		}
		if toast := out.State.Model.Toast; toast == nil || !strings.Contains(toast.Text, tt.want) {
			t.Errorf("%s: toast %+v; want one naming %q", name, toast, tt.want)
		}
	}
}

func TestACreateIssueBeforeTheCatalogLoadedWaitsForIt(t *testing.T) {
	s := feed(t, driver.State{}, model.Start{Workspace: "/repo"}, resize(160)).State
	out := step(t, s, createIssueAct(quickRequest))
	if len(createCmds(out)) != 0 || out.State.Model.Toast != nil {
		t.Fatalf("before the load: cmds %#v toast %v; want it held", out.Cmds, out.State.Model.Toast)
	}
	loaded := step(t, out.State, model.ProjectLoaded{Project: model.Project{ID: 7, UID: "p", Name: "work"}})
	var read model.ReadSnapshot
	for _, c := range loaded.Cmds {
		if r, ok := c.(model.ReadSnapshot); ok {
			read = r
		}
	}
	out = step(t, loaded.State, model.SnapshotLoaded{Request: read.Request, Query: read.Query, Snapshot: model.Snapshot{Catalog: twoProjects()}})
	if cmd := oneQuickCreate(t, out); cmd.ProjectID != 8 || cmd.Key != "k-1" {
		t.Errorf("after the load create = %+v; want the held request for infra", cmd)
	}
}

// A create waiting for the catalog is answered when the first read fails: a toast naming the title and the error, saying the text was
// not kept; a later read does not send it.
func TestACreateIssueWaitingForACatalogThatFailsToLoadIsToastedAsLost(t *testing.T) {
	s := feed(t, driver.State{}, model.Start{Workspace: "/repo"}, resize(160)).State
	out := step(t, s, createIssueAct(quickRequest))
	loaded := step(t, out.State, model.ProjectLoaded{Project: model.Project{ID: 7, UID: "p", Name: "work"}})
	var read model.ReadSnapshot
	for _, c := range loaded.Cmds {
		if r, ok := c.(model.ReadSnapshot); ok {
			read = r
		}
	}
	failed := step(t, loaded.State, model.SnapshotFailed{Request: read.Request, Err: errors.New("daemon is down")})
	toast := failed.State.Model.Toast
	if toast == nil || !strings.Contains(toast.Text, "Water the plants") || !strings.Contains(strings.ToLower(toast.Text), "daemon is down") || !strings.Contains(toast.Text, "not kept") {
		t.Fatalf("toast %+v; want the title, the error and that the text was not kept", toast)
	}
	if len(createCmds(failed)) != 0 {
		t.Errorf("a create that was refused was sent: %#v", failed.Cmds)
	}
}

// The same when the Project itself fails to load: the Pane ends loading with no catalog, the waiting create is toasted as lost and a
// later read does not send it.
func TestACreateIssueWaitingForAProjectThatFailsToLoadIsToastedAsLostAndNeverSentLater(t *testing.T) {
	s := feed(t, driver.State{}, model.Start{Workspace: "/repo"}, resize(160)).State
	out := step(t, s, createIssueAct(quickRequest))
	failed := step(t, out.State, model.Failed{Err: errors.New("daemon is down")})
	toast := failed.State.Model.Toast
	if toast == nil || !strings.Contains(toast.Text, "Water the plants") || !strings.Contains(strings.ToLower(toast.Text), "daemon is down") || !strings.Contains(toast.Text, "not kept") {
		t.Fatalf("toast %+v; want the title, the error and that the text was not kept", toast)
	}
	loaded := step(t, failed.State, model.ProjectLoaded{Project: model.Project{ID: 7, UID: "p", Name: "work"}})
	var read model.ReadSnapshot
	for _, c := range loaded.Cmds {
		if r, ok := c.(model.ReadSnapshot); ok {
			read = r
		}
	}
	later := step(t, loaded.State, model.SnapshotLoaded{Request: read.Request, Query: read.Query, Snapshot: model.Snapshot{Catalog: twoProjects()}})
	if len(createCmds(later)) != 0 {
		t.Errorf("a create that was reported lost was sent on a later load: %#v", later.Cmds)
	}
}

func quickAnswer(cmd model.CreateIssueCmd, answer model.IssueCreated) model.IssueCreated {
	answer.Quick = &cmd
	return answer
}

func TestACreatedQuickIssueIsToastedWithItsRefAndAnOpenButton(t *testing.T) {
	s := issuesPane(t)
	cmd := oneQuickCreate(t, step(t, s, createIssueAct(quickRequest)))
	out := step(t, s, quickAnswer(cmd, model.IssueCreated{UID: "new", ShortID: "ab12"}))
	m := out.State.Model
	if m.Toast == nil || !strings.Contains(m.Toast.Text, "infra#ab12") || m.Toast.Ref != "infra/ab12" || m.Toast.Label != "Open" {
		t.Errorf("toast %+v; want one naming infra#ab12 that opens infra/ab12", m.Toast)
	}
	if m.SelectedUID != s.Model.SelectedUID || m.Create.Open {
		t.Errorf("selected %q create open %v; want the selection kept and no card", m.SelectedUID, m.Create.Open)
	}
}

func TestAFailedClaimStillToastsTheCreatedIssue(t *testing.T) {
	s := issuesPane(t)
	cmd := oneQuickCreate(t, step(t, s, createIssueAct(quickRequest)))
	out := step(t, s, quickAnswer(cmd, model.IssueCreated{UID: "new", ShortID: "ab12", ClaimErr: errors.New("owned by someone")}))
	if toast := out.State.Model.Toast; toast == nil || toast.Ref != "infra/ab12" || !strings.Contains(strings.ToLower(toast.Text), "owned by someone") {
		t.Errorf("toast %+v; want the created ref and kata's claim error", toast)
	}
}

func TestAnAnswerOfAQuickCreateLeavesAnOpenCreateCardsSavingAlone(t *testing.T) {
	s := step(t, issuesPane(t), key("n")).State
	s.Model.Create.Saving = true
	cmd := model.CreateIssueCmd{ProjectID: 8, Title: "q", Quick: true}
	out := step(t, s, quickAnswer(cmd, model.IssueCreated{UID: "new", ShortID: "ab12"}))
	if !out.State.Model.Create.Open || !out.State.Model.Create.Saving {
		t.Error("a quick create's answer closed the open Create card or ended its save")
	}
}

func TestAFailedQuickCreateKeepsTheDraftInTheCreateCardAndRetriesWithTheSameKey(t *testing.T) {
	s := issuesPane(t)
	cmd := oneQuickCreate(t, step(t, s, createIssueAct(quickRequest)))
	failed := step(t, s, quickAnswer(cmd, model.IssueCreated{Err: errors.New("kata refused: too long")}))
	m := failed.State.Model
	if !m.Create.Open || m.Create.Title != "Water the plants" || m.Create.Labels != "home, garden" || m.Create.Priority != "2" || m.Create.Editor.Text != "every day" || m.Create.ProjectID != 8 {
		t.Fatalf("create card = %+v; want the draft restored for infra", m.Create)
	}
	if m.Create.Err == nil || !strings.Contains(strings.ToLower(m.Create.Err.Error()), "kata refused: too long") {
		t.Errorf("card error %v; want kata's", m.Create.Err)
	}
	if m.Toast == nil || !strings.Contains(strings.ToLower(m.Toast.Text), "kata refused: too long") {
		t.Errorf("toast %+v; want kata's error", m.Toast)
	}
	retry := createCmd(t, step(t, failed.State, key("ctrl+o")))
	if retry.Key != "k-1" || retry.Quick || retry.ProjectID != 8 || retry.Title != "Water the plants" {
		t.Errorf("retry = %+v; want the same key k-1 for the same text", retry)
	}
	edited := typed(t, failed.State, "!")
	if changed := createCmd(t, step(t, edited, key("ctrl+o"))); changed.Key == "k-1" {
		t.Error("an edited retry reused the key")
	}
}

func TestAFailedQuickCreateUnderAnOpenCardOnlyToastsItsError(t *testing.T) {
	s := step(t, issuesPane(t), key("n")).State
	s = typed(t, s, "mine")
	cmd := model.CreateIssueCmd{ProjectID: 8, Title: "Water", Quick: true}
	out := step(t, s, quickAnswer(cmd, model.IssueCreated{Err: errors.New("boom")}))
	m := out.State.Model
	if m.Create.Title != "mine" || m.Toast == nil || !strings.Contains(strings.ToLower(m.Toast.Text), "boom") || !strings.Contains(m.Toast.Text, "Water") || !strings.Contains(m.Toast.Text, "not kept") {
		t.Errorf("create title %q toast %+v; want the open card kept and a toast naming the title and error", m.Create.Title, m.Toast)
	}
}
