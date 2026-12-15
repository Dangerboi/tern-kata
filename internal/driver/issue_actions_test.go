package driver_test

import (
	"errors"
	"github.com/Dangerboi/tern-kata/internal/driver"
	"slices"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

// The Issue actions menu's Pane acts take a `<project>/<id>` reference, open that Issue and then do their one thing to it.

func nearOpened() model.IssueOpened {
	near := boardCard("near")
	near.ProjectID = 7
	return model.IssueOpened{Ref: "work/near", Selected: &model.IssueDetailData{Issue: &near}}
}

func hasOpenIssue(cmds []model.Cmd, ref string) bool {
	return slices.ContainsFunc(cmds, func(c model.Cmd) bool {
		open, ok := c.(model.OpenIssue)
		return ok && open.Ref == ref
	})
}

func issueAct(act model.Action, ref string) model.Msg {
	return view.DecodeAction("", string(act), ref)
}

func TestCommentIssueOpensTheIssueThenItsCommentEditor(t *testing.T) {
	out := step(t, issuesPane(t), issueAct(model.CommentIssueAction, "work/near"))
	if !hasOpenIssue(out.Cmds, "work/near") {
		t.Fatalf("comment-issue asks to open nothing: %#v", out.Cmds)
	}
	if _, ok := out.State.Model.ActiveDraft(); ok {
		t.Fatal("the comment editor opened before the Issue arrived")
	}
	out = step(t, out.State, nearOpened())
	m := out.State.Model
	draft, ok := m.ActiveDraft()
	if !ok || !draft.Comment || m.SelectedUID != "near" || m.CurrentMode() != model.ModeEditor {
		t.Errorf("after the Issue arrived: draft %v (comment %v), selected %q, mode %v; want a comment Draft on near in the editor", ok, draft.Comment, m.SelectedUID, m.CurrentMode())
	}
}

func TestCloseIssueOpensTheIssueThenTheCloseCard(t *testing.T) {
	out := step(t, issuesPane(t), issueAct(model.CloseIssueAction, "work/near"))
	if !hasOpenIssue(out.Cmds, "work/near") {
		t.Fatalf("close-issue asks to open nothing: %#v", out.Cmds)
	}
	if out.State.Model.TopCard() == model.CardClose {
		t.Fatal("the Close card opened before the Issue arrived")
	}
	out = step(t, out.State, nearOpened())
	m := out.State.Model
	if m.TopCard() != model.CardClose || m.CloseForm.UID != "near" {
		t.Errorf("card %v on %q; want the Close card on near", m.TopCard(), m.CloseForm.UID)
	}
}

func TestClaimIssueOpensTheIssueThenClaimsItWithoutATTL(t *testing.T) {
	out := step(t, issuesPane(t), issueAct(model.ClaimIssueAction, "work/near"))
	if !hasOpenIssue(out.Cmds, "work/near") {
		t.Fatalf("claim-issue asks to open nothing: %#v", out.Cmds)
	}
	out = step(t, out.State, nearOpened())
	i := slices.IndexFunc(out.Cmds, func(c model.Cmd) bool { w, ok := c.(model.WriteField); return ok && w.Action == model.ClaimAction })
	if i < 0 {
		t.Fatalf("the Issue arrived and no claim was sent: %#v", out.Cmds)
	}
	if w := out.Cmds[i].(model.WriteField); w.UID != "near" || w.ProjectID != 7 || w.Value != "" {
		t.Errorf("claim = %+v; want near of project 7 with no value (no TTL)", w)
	}
}

func TestTheActsDoNothingMoreThanOnceThePendingOneRan(t *testing.T) {
	out := step(t, issuesPane(t), issueAct(model.CloseIssueAction, "work/near"))
	out = step(t, out.State, nearOpened())
	closed := step(t, out.State, key("escape")).State
	if closed.Model.TopCard() == model.CardClose {
		t.Fatal("fixture: escape did not close the Close card")
	}
	again := step(t, closed, nearOpened())
	if again.State.Model.TopCard() == model.CardClose {
		t.Error("a second arrival of the Issue opened the Close card again")
	}
}

func TestAPlainSelectIssueDropsAPendingAct(t *testing.T) {
	out := step(t, issuesPane(t), issueAct(model.CloseIssueAction, "work/near"))
	out = step(t, out.State, model.ActionMsg{Action: model.SelectIssueAction, Value: "work/near"})
	out = step(t, out.State, nearOpened())
	if out.State.Model.TopCard() == model.CardClose {
		t.Error("select-issue after close-issue still opened the Close card")
	}
}

func TestAFailedOpenDropsTheAct(t *testing.T) {
	out := step(t, issuesPane(t), issueAct(model.CloseIssueAction, "work/near"))
	out = step(t, out.State, model.IssueOpenFailed{Ref: "work/near", Err: errors.New("gone")})
	out = step(t, out.State, nearOpened())
	if out.State.Model.TopCard() == model.CardClose {
		t.Error("the Close card opened for an Issue whose open had failed")
	}
}

func TestAnUnknownProjectIsTheOpenFailureAndNothingIsPending(t *testing.T) {
	out := step(t, issuesPane(t), issueAct(model.ClaimIssueAction, "nope/near"))
	if err := out.State.Model.Err; err == nil || err.Error() != `kata Project "nope" not found` {
		t.Errorf("error = %v; want the Project-not-found error select-issue gives", err)
	}
	if hasOpenIssue(out.Cmds, "nope/near") {
		t.Error("an open was asked for a Project the Pane lacks")
	}
}

func TestTheActsRefuseUnderAnOpenCardWithAToast(t *testing.T) {
	for _, act := range []model.Action{model.CommentIssueAction, model.CloseIssueAction, model.ClaimIssueAction} {
		s := step(t, issuesPane(t), key("n")).State
		if s.Model.TopCard() != model.CardCreate {
			t.Fatalf("fixture: card %v, want the Create card", s.Model.TopCard())
		}
		out := step(t, s, issueAct(act, "work/near"))
		m := out.State.Model
		if m.TopCard() != model.CardCreate || hasOpenIssue(out.Cmds, "work/near") {
			t.Errorf("%s under the Create card: card %v, cmds %#v; want nothing changed or asked", act, m.TopCard(), out.Cmds)
		}
		if m.Toast == nil || m.Toast.Text != "Close what is open to "+actPhrase[act]+"." {
			t.Errorf("%s under the Create card raised toast %+v", act, m.Toast)
		}
	}
}

var actPhrase = map[model.Action]string{
	model.CommentIssueAction: "comment on an Issue",
	model.CloseIssueAction:   "close an Issue",
	model.ClaimIssueAction:   "claim an Issue",
}

func TestTheActsDoNothingOnTheErrorScreen(t *testing.T) {
	failed := model.Failed{Err: errors.New("kata server not responding")}
	s := feed(t, issuesPane(t), failed).State
	for act := range actPhrase {
		out := step(t, s, issueAct(act, "work/near"))
		if out.State.Model.Toast != nil || len(out.Cmds) != 0 {
			t.Errorf("%s on the error screen: toast %+v, cmds %#v; want nothing", act, out.State.Model.Toast, out.Cmds)
		}
	}
}

func TestCommentIssueRefusesWhileABodyDraftOfThatIssueIsKept(t *testing.T) {
	s := issuesPane(t)
	s.Model.Drafts = map[string]model.Draft{"near": {Editor: model.NewTextEditor("my edit")}}
	out := step(t, s, issueAct(model.CommentIssueAction, "work/near"))
	out = step(t, out.State, nearOpened())
	m := out.State.Model
	if _, active := m.ActiveDraft(); active || m.Drafts["near"].Comment || m.Drafts["near"].Editor.Text != "my edit" {
		t.Errorf("comment-issue touched the kept body Draft: %+v", m.Drafts["near"])
	}
	if m.Toast == nil || m.Toast.Text != "Finish or discard the edit of #near to comment on it." {
		t.Errorf("toast = %+v; want the refusal naming the kept body Draft", m.Toast)
	}
}

// A Pane just launched for the act has no Project catalog yet: the open waits for the first snapshot, and the act waits with it.
func TestAnActSentBeforeTheFirstSnapshotRunsOnceTheIssueArrives(t *testing.T) {
	s := feed(t, driver.State{}, model.Start{Workspace: "/repo"}, resize(160)).State
	m, cmds := model.Update(step(t, s, issueAct(model.ClaimIssueAction, "work/near")).State.Model, model.ProjectLoaded{Project: model.Project{ID: 7, UID: "p", Name: "work"}})
	for _, c := range cmds {
		if read, ok := c.(model.ReadSnapshot); ok {
			m, cmds = model.Update(m, model.SnapshotLoaded{Request: read.Request, Query: read.Query, LocalDate: boardToday, TimeZone: "UTC",
				Snapshot: model.Snapshot{Catalog: twoProjects(), Issues: []model.Issue{boardCard("near")}}})
			break
		}
	}
	if !hasOpenIssue(cmds, "work/near") {
		t.Fatalf("the first snapshot did not open the Issue: %#v", cmds)
	}
	_, cmds = model.Update(m, nearOpened())
	if !slices.ContainsFunc(cmds, func(c model.Cmd) bool { w, ok := c.(model.WriteField); return ok && w.Action == model.ClaimAction }) {
		t.Errorf("the Issue arrived and no claim was sent: %#v", cmds)
	}
}
