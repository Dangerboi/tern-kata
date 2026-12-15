package data

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

// attentionFixture is an in-process daemon with two Projects, each bound to its own workspace.
type attentionFixture struct {
	kata    *kataServer
	gateway *Gateway
	work    string
	other   string
	workP   model.Project
	otherP  model.Project
}

func newAttentionFixture(t *testing.T) attentionFixture {
	t.Helper()
	kata := startKata(t, "0.25.0")
	gateway := newGateway(t, newLocator(kata.target()))
	work, workP := project(t, gateway, "work")
	other, otherP := project(t, gateway, "other")
	return attentionFixture{kata, gateway, work, other, workP, otherP}
}

// put writes value under the notification slot of address on an Issue.
func (f attentionFixture) put(t *testing.T, project model.Project, uid, address string, value any) {
	t.Helper()
	_, err := f.kata.target().Client.PatchIssueMetadataWithResponse(context.Background(), &g.PatchIssueMetadataRequestOptions{
		PathParams: &g.PatchIssueMetadataPath{ProjectID: project.ID, Ref: uid},
		Body:       &g.PatchIssueMetadataBody{Actor: new("tester"), Patch: map[string]any{model.NotificationKey(address): value}},
	})
	if err != nil {
		t.Fatalf("writing the slot of %s: %v", address, err)
	}
}

func (f attentionFixture) read(t *testing.T, address string) model.AttentionLoaded {
	t.Helper()
	return as[model.AttentionLoaded](t, run(t, f.gateway, model.LoadAttention{Workspace: f.work, Address: address, Actor: address, Request: 5}))
}

func TestLoadAttentionReturnsOnlyOpenIssuesHoldingTheAddressesSlotAcrossProjects(t *testing.T) {
	f := newAttentionFixture(t)
	ours := createIssue(t, f.gateway, f.work, f.workP, "Ours")
	theirs := createIssue(t, f.gateway, f.other, f.otherP, "Theirs")
	closed := createIssue(t, f.gateway, f.work, f.workP, "Closed")
	someoneElses := createIssue(t, f.gateway, f.work, f.workP, "For someone else")
	createIssue(t, f.gateway, f.other, f.otherP, "No slot")
	f.put(t, f.workP, ours, "dana", map[string]any{"from": "bob", "message": "look at this\nsecond line"})
	f.put(t, f.otherP, theirs, "dana", map[string]any{"from": "pip", "teammate": "scout", "message": "reply please", "re": "01JABCDEFGHJKMNPQRSTVWXYZ0", "broadcast": true})
	f.put(t, f.workP, closed, "dana", map[string]any{"from": "bob", "message": "stale"})
	f.put(t, f.workP, someoneElses, "erin", map[string]any{"from": "bob", "message": "not for dana"})
	if done := as[model.CloseResultMsg](t, run(t, f.gateway, model.CloseIssueCmd{Workspace: f.work, UID: closed, ProjectID: f.workP.ID, Actor: "tester", Quick: true, Key: "k-attention-closed"})); done.Err != nil {
		t.Fatal(done.Err)
	}

	got := f.read(t, "dana")
	if got.Err != nil || got.Request != 5 || len(got.Requests) != 2 {
		t.Fatalf("answer %+v, want two requests of two Projects and the request number echoed", got)
	}
	byUID := map[string]model.AttentionRequest{}
	for _, r := range got.Requests {
		byUID[r.IssueUID] = r
	}
	a, b := byUID[ours], byUID[theirs]
	if a.ProjectName != "work" || a.ProjectID != f.workP.ID || a.Title != "Ours" || a.ShortID == "" || a.Updated.IsZero() ||
		a.Slot.From != "bob" || a.Slot.Message != "look at this\nsecond line" || a.Slot.Address != "dana" || !strings.Contains(a.Slot.Raw, `"look at this`) {
		t.Errorf("work request %+v", a)
	}
	if a.Group != model.AttentionRequestKind || len(a.Reasons) != 1 || a.Reasons[0].Text != "Request to dana from bob: look at this\nsecond line" || a.Revision == 0 {
		t.Errorf("work request group %q reasons %+v revision %d", a.Group, a.Reasons, a.Revision)
	}
	if b.ProjectName != "other" || b.ProjectID != f.otherP.ID || b.Sender() != "pip/scout" || !b.Slot.Broadcast || b.CommentHandle() != "c:vwxyz0" {
		t.Errorf("other request %+v", b)
	}
	if none := f.read(t, "nobody"); none.Err != nil || len(none.Requests) != 0 {
		t.Errorf("an address with no slot: %+v", none)
	}
}

func TestLoadAttentionListsWhatKatasRulesCountAndDropsMalformedSlots(t *testing.T) {
	f := newAttentionFixture(t)
	good := createIssue(t, f.gateway, f.work, f.workP, "Good")
	noSender := createIssue(t, f.gateway, f.other, f.otherP, "No sender")
	notObject := createIssue(t, f.gateway, f.other, f.otherP, "Not an object")
	blank := createIssue(t, f.gateway, f.other, f.otherP, "Blank")
	reply := createIssue(t, f.gateway, f.other, f.otherP, "Reply")
	f.put(t, f.workP, good, "dana", map[string]any{"from": "bob", "message": "fine", "kind": 3})
	f.put(t, f.otherP, noSender, "dana", map[string]any{"message": "who sent this"})
	f.put(t, f.otherP, notObject, "dana", "just text")
	f.put(t, f.otherP, blank, "dana", map[string]any{"from": "bob", "message": "  "})
	f.put(t, f.otherP, reply, "dana", map[string]any{"from": "bob", "message": "answered", "kind": "confirm"})

	got := f.read(t, "dana")
	var listed []string
	for _, r := range got.Requests {
		listed = append(listed, r.IssueUID)
	}
	slices.Sort(listed)
	want := []string{good, noSender}
	slices.Sort(want)
	if got.Err != nil || !slices.Equal(listed, want) {
		t.Fatalf("answer %+v lists %v, want the readable request and the one with no sender", got, listed)
	}
	for _, r := range got.Requests {
		if r.IssueUID == noSender && (r.Slot.From != "" || r.Sender() != "") {
			t.Errorf("a slot with no sender reads as %+v", r.Slot)
		}
	}
}

func TestLoadAttentionGroupsStuckNeedsAHumanRequestsAndReviewInKatasOrder(t *testing.T) {
	f := newAttentionFixture(t)
	review := createIssue(t, f.gateway, f.work, f.workP, "Review me")
	request := createIssue(t, f.gateway, f.work, f.workP, "Request")
	human := createIssue(t, f.gateway, f.work, f.workP, "Human")
	stuck := createIssue(t, f.gateway, f.other, f.otherP, "Stuck")
	closed := createIssue(t, f.gateway, f.work, f.workP, "Closed and stuck")
	as[model.FieldWritten](t, run(t, f.gateway, model.WriteField{Workspace: f.work, UID: review, ProjectID: f.workP.ID, Action: model.AddLabelAction, Value: "needs-review", Actor: "tester"}))
	f.put(t, f.workP, request, "dana", map[string]any{"from": "bob", "message": "decide"})
	for _, w := range []struct {
		p   model.Project
		uid string
		val string
	}{{f.workP, human, "needs-human"}, {f.otherP, stuck, "stuck"}, {f.workP, closed, "stuck"}} {
		if _, err := f.kata.target().Client.PatchIssueMetadataWithResponse(context.Background(), &g.PatchIssueMetadataRequestOptions{
			PathParams: &g.PatchIssueMetadataPath{ProjectID: w.p.ID, Ref: w.uid},
			Body:       &g.PatchIssueMetadataBody{Actor: new("tester"), Patch: map[string]any{"work.attention": w.val, "work.attention_msg": "because"}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if done := as[model.CloseResultMsg](t, run(t, f.gateway, model.CloseIssueCmd{Workspace: f.work, UID: closed, ProjectID: f.workP.ID, Actor: "tester", Quick: true, Key: "k-attention-group-closed"})); done.Err != nil {
		t.Fatal(done.Err)
	}
	got := f.read(t, "dana")
	var groups []string
	for _, r := range got.Requests {
		groups = append(groups, r.Group+":"+r.IssueUID)
	}
	want := []string{"stuck:" + stuck, "needs-human:" + human, "request:" + request, "needs-review:" + review}
	if got.Err != nil || !slices.Equal(groups, want) {
		t.Fatalf("groups %v, want %v", groups, want)
	}
}

func TestLoadAttentionOrdersAGroupByPriorityThenTitle(t *testing.T) {
	f := newAttentionFixture(t)
	second := createIssue(t, f.gateway, f.work, f.workP, "Second")
	first := createIssue(t, f.gateway, f.other, f.otherP, "First")
	f.put(t, f.workP, second, "dana", map[string]any{"from": "bob", "message": "two"})
	f.put(t, f.otherP, first, "dana", map[string]any{"from": "bob", "message": "one"})
	if got := f.read(t, "dana"); len(got.Requests) != 2 || got.Requests[0].IssueUID != first {
		t.Fatalf("order %+v, want the Issue titled First before Second", got.Requests)
	}
}

func TestLoadAttentionFailureCarriesTheRequestNumberAndTheDaemonsMessage(t *testing.T) {
	failing := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"status":500,"error":{"code":"internal","message":"the daemon hiccuped"}}`))
	}), "0.21.0")
	gateway := newGateway(t, newLocator(failing.target()))
	got := as[model.AttentionLoaded](t, run(t, gateway, model.LoadAttention{Workspace: t.TempDir(), Address: "dana", Request: 9}))
	if got.Request != 9 || got.Err == nil || got.Err.Error() != "the daemon hiccuped" || len(got.Requests) != 0 {
		t.Fatalf("answer %+v, want request 9 failing with the daemon's message", got)
	}
}

func TestLoadAttentionWithNoDaemonAnswersWithTheRequestNumberAndTheError(t *testing.T) {
	boom := errors.New("boom")
	l := newLocator(Target{})
	l.err.Store(&boom)
	if got := run(t, newGateway(t, l), model.LoadAttention{Request: 4}); !reflect.DeepEqual(got, model.AttentionLoaded{Request: 4, Err: boom}) {
		t.Fatalf("got %#v", got)
	}
}

// clear marks the Issue handled the way the Page does: the clearing plan for target Open, at the revision read.
func (f attentionFixture) clear(t *testing.T, project model.Project, request model.AttentionRequest) model.AttentionCleared {
	t.Helper()
	plan := model.ClearSignals(request.Issue(), model.ColumnOpen, &model.AttentionViewer{Actor: "dana", Inbox: "dana"})
	return as[model.AttentionCleared](t, run(t, f.gateway, model.ClearAttention{
		Workspace: f.work, ProjectID: project.ID, UID: request.IssueUID, Revision: request.Revision, Plan: plan, Actor: "dana",
	}))
}

func (f attentionFixture) requestOf(t *testing.T, uid string) model.AttentionRequest {
	t.Helper()
	for _, r := range f.read(t, "dana").Requests {
		if r.IssueUID == uid {
			return r
		}
	}
	t.Fatalf("no request for %s", uid)
	return model.AttentionRequest{}
}

func TestClearAttentionAtTheReadRevisionRemovesTheSignalsAndKeepsOtherIssues(t *testing.T) {
	f := newAttentionFixture(t)
	ours := createIssue(t, f.gateway, f.work, f.workP, "Ours")
	kept := createIssue(t, f.gateway, f.work, f.workP, "Kept")
	f.put(t, f.workP, ours, "dana", map[string]any{"from": "bob", "message": "look at this"})
	f.put(t, f.workP, kept, "dana", map[string]any{"from": "bob", "message": "and at this"})
	if got := f.clear(t, f.workP, f.requestOf(t, ours)); got.Err != nil || got.Changed || got.UID != ours {
		t.Fatalf("clear: %+v", got)
	}
	if left := f.read(t, "dana").Requests; len(left) != 1 || left[0].IssueUID != kept {
		t.Fatalf("requests after the clear: %+v, want only the other Issue's", left)
	}
}

func TestClearAttentionAfterTheIssueChangedReportsItAndLeavesItAlone(t *testing.T) {
	f := newAttentionFixture(t)
	ours := createIssue(t, f.gateway, f.work, f.workP, "Ours")
	f.put(t, f.workP, ours, "dana", map[string]any{"from": "bob", "message": "first ask"})
	seen := f.requestOf(t, ours)
	f.put(t, f.workP, ours, "dana", map[string]any{"from": "bob", "message": "a newer ask"})

	if got := f.clear(t, f.workP, seen); got.Err != nil || !got.Changed {
		t.Fatalf("clear: %+v, want the conflict reported", got)
	}
	left := f.read(t, "dana").Requests
	if len(left) != 1 || left[0].Slot.Message != "a newer ask" {
		t.Fatalf("requests after the refused clear: %+v, want the new request kept", left)
	}
}

func TestClearAttentionOfAnUnknownIssueAnswersWithTheDaemonsError(t *testing.T) {
	f := newAttentionFixture(t)
	missing := model.AttentionRequest{IssueUID: "01JZZZZZZZZZZZZZZZZZZZZZZZ", Revision: 1, Labels: []string{"needs-review"}}
	got := f.clear(t, f.workP, missing)
	if got.Err == nil || got.Changed {
		t.Fatalf("clear: %+v, want an error", got)
	}
}

func TestATypedReplyToTheCommentARequestNamesRemovesItFromTheNextRead(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Discuss")
	other := createIssue(t, f.gateway, f.work, f.workP, "Elsewhere")
	detail := func() *model.IssueDetailData {
		return as[model.DetailLoaded](t, run(t, f.gateway, model.LoadDetail{Workspace: f.work, UID: uid})).Selected
	}
	draft := func(actor, text, replyTo string, kind model.ReplyKind) {
		t.Helper()
		as[model.DraftSaved](t, run(t, f.gateway, model.SaveDraft{Workspace: f.work, UID: uid, ProjectID: f.workP.ID, BaseText: detail().Issue.Body, Text: text, Comment: true, Actor: actor, ReplyTo: replyTo, ReplyKind: kind}))
	}
	draft("asker", "which one should I pick?", "", model.ReplyPlain)
	question := detail().Comments[0]
	f.put(t, f.workP, uid, "answerer", map[string]any{"from": "asker", "message": "please answer the question", "re": question.UID})
	f.put(t, f.workP, other, "answerer", map[string]any{"from": "asker", "message": "a request on another Issue"})

	before := f.read(t, "answerer")
	if len(before.Requests) != 2 {
		t.Fatalf("requests before the reply: %+v", before.Requests)
	}
	var named model.AttentionRequest
	for _, r := range before.Requests {
		if r.IssueUID == uid {
			named = r
		}
	}
	if named.Slot.Re != question.UID {
		t.Fatalf("the read request names %q, want the comment %q", named.Slot.Re, question.UID)
	}

	draft("answerer", "pick the second one: it reproduces on every run I tried and matches the spec.", question.UID, model.ReplyConfirm)
	after := f.read(t, "answerer").Requests
	if len(after) != 1 || after[0].IssueUID != other {
		t.Fatalf("requests after the reply: %+v, want only the request on the other Issue", after)
	}
}

func TestAgentAttentionReplacesAnEarlierRequestAndClears(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Waiting")
	f.put(t, f.workP, uid, "dana", map[string]any{"from": "bob", "message": "an earlier request"})
	raise := func(message string) {
		t.Helper()
		got := as[model.AgentAttentionWritten](t, run(t, f.gateway, model.RaiseAgentAttention{
			Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana-agent", Address: "dana", Message: message,
		}))
		if got.Err != nil || got.UID != uid || got.Clear {
			t.Fatalf("raise: %+v", got)
		}
	}
	raise("which table?")
	got := f.read(t, "dana").Requests
	if len(got) != 1 || got[0].Slot.From != "dana-agent" || got[0].Slot.Message != "which table?" {
		t.Fatalf("requests after the raise: %+v, want the agent's message replacing the earlier one", got)
	}
	raise("which table?") // the same value again changes nothing and is no error
	cleared := as[model.AgentAttentionWritten](t, run(t, f.gateway, model.ClearAgentAttention{
		Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana-agent", From: "dana-agent", Address: "dana", Messages: []string{"which table?"},
	}))
	if cleared.Err != nil || !cleared.Clear || cleared.UID != uid {
		t.Fatalf("clear: %+v", cleared)
	}
	if left := f.read(t, "dana").Requests; len(left) != 0 {
		t.Fatalf("requests after the clear: %+v", left)
	}
}

func TestAgentAttentionClearLeavesARequestSomeoneElseWroteSince(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Waiting")
	as[model.AgentAttentionWritten](t, run(t, f.gateway, model.RaiseAgentAttention{
		Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana-agent", Address: "dana", Message: "which table?",
	}))
	f.put(t, f.workP, uid, "dana", map[string]any{"from": "bob", "message": "a newer ask"})
	clear := func() model.AgentAttentionWritten {
		return as[model.AgentAttentionWritten](t, run(t, f.gateway, model.ClearAgentAttention{
			Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana-agent", From: "dana-agent", Address: "dana", Messages: []string{"which table?"},
		}))
	}
	if got := clear(); got.Err != nil || !got.Clear {
		t.Fatalf("clear: %+v, want a refused guard to count as done", got)
	}
	if left := f.read(t, "dana").Requests; len(left) != 1 || left[0].Slot.From != "bob" || left[0].Slot.Message != "a newer ask" {
		t.Fatalf("requests after the clear: %+v, want the newer request kept", left)
	}
	f.put(t, f.workP, uid, "dana", nil)
	if got := clear(); got.Err != nil {
		t.Fatalf("clear of a slot that is gone: %+v", got)
	}
}

func TestAgentAttentionClearTakesAnyMessageAnAgentRaisedAndKeepsAnyOtherRequest(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Waiting")
	clear := func() model.AgentAttentionWritten {
		return as[model.AgentAttentionWritten](t, run(t, f.gateway, model.ClearAgentAttention{
			Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana-agent", From: "dana-agent", Address: "dana", Messages: []string{"msgA", "msgB"},
		}))
	}
	// Another Pane's agent on the Issue overwrote this Pane's request with msgB: still a request an agent raised.
	f.put(t, f.workP, uid, "dana", map[string]any{"from": "dana-agent", "message": "msgB"})
	if got := clear(); got.Err != nil || !got.Clear {
		t.Fatalf("clear: %+v", got)
	}
	if left := f.read(t, "dana").Requests; len(left) != 0 {
		t.Fatalf("requests after the clear: %+v, want the leftover request cleared", left)
	}
	// Someone else's request, and this actor's with a message no agent raised, both survive.
	f.put(t, f.workP, uid, "dana", map[string]any{"from": "bob", "message": "msgA"})
	clear()
	if left := f.read(t, "dana").Requests; len(left) != 1 || left[0].Slot.From != "bob" {
		t.Fatalf("requests after the clear: %+v, want another person's request kept", left)
	}
	f.put(t, f.workP, uid, "dana", map[string]any{"from": "dana-agent", "message": "typed by hand"})
	clear()
	if left := f.read(t, "dana").Requests; len(left) != 1 || left[0].Slot.Message != "typed by hand" {
		t.Fatalf("requests after the clear: %+v, want a message no agent raised kept", left)
	}
}

func TestAgentAttentionRaisedWithATeammateNamesItAndIsClearedWithoutOne(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Waiting")
	raise := func(teammate, message string) {
		t.Helper()
		got := as[model.AgentAttentionWritten](t, run(t, f.gateway, model.RaiseAgentAttention{
			Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana-agent", Teammate: teammate, Address: "dana", Message: message,
		}))
		if got.Err != nil {
			t.Fatalf("raise: %+v", got)
		}
	}
	raise("builder", "which table?")
	got := f.read(t, "dana").Requests
	if len(got) != 1 || got[0].Slot.From != "dana-agent" || got[0].Slot.Teammate != "builder" || got[0].Sender() != "dana-agent/builder" {
		t.Fatalf("requests after the first raise: %+v, want sender dana-agent/builder", got)
	}
	raise("reviewer", "which column?")
	got = f.read(t, "dana").Requests
	if len(got) != 1 || got[0].Sender() != "dana-agent/reviewer" {
		t.Fatalf("requests after the second raise: %+v, want sender dana-agent/reviewer", got)
	}
	raise("", "which column?")
	if got = f.read(t, "dana").Requests; len(got) != 1 || got[0].Slot.Teammate != "" || got[0].Sender() != "dana-agent" {
		t.Fatalf("requests after a raise with no name: %+v, want no teammate", got)
	}
	raise("reviewer", "which column?")
	cleared := as[model.AgentAttentionWritten](t, run(t, f.gateway, model.ClearAgentAttention{
		Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana-agent", From: "dana-agent", Address: "dana", Messages: []string{"which column?"},
	}))
	if cleared.Err != nil || !cleared.Clear {
		t.Fatalf("clear: %+v", cleared)
	}
	if left := f.read(t, "dana").Requests; len(left) != 0 {
		t.Fatalf("requests after the clear: %+v, want the request with a teammate cleared", left)
	}
}

func TestAMessageToAnAgentIsWrittenOnlyOverWhatThePersonAgreedToReplace(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Agent at work")
	const agent = "dana/omp-31"
	send := func(message, replacing string) model.AgentMessageSent {
		t.Helper()
		return as[model.AgentMessageSent](t, run(t, f.gateway, model.SendAgentMessage{
			Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana", Address: agent, Message: message, Replacing: replacing,
		}))
	}
	slot := func() model.AttentionRequest {
		t.Helper()
		got := f.read(t, agent).Requests
		if len(got) != 1 {
			t.Fatalf("requests for the agent: %+v, want one", got)
		}
		return got[0]
	}
	if got := send("use the second table", ""); got.Err != nil || got.UID != uid || got.Held != "" {
		t.Fatalf("first message: %+v", got)
	}
	first := slot()
	if first.Slot.From != "dana" || first.Slot.Message != "use the second table" || first.Slot.Teammate != "" {
		t.Fatalf("slot after the first message: %+v", first.Slot)
	}
	// The agent has not cleared it: a second message writes nothing and says what is held.
	held := send("no, the third", "")
	if held.Err != nil || held.Held != first.Slot.Raw || held.Unread != "use the second table" || held.UnreadFrom != "dana" {
		t.Fatalf("second message over an unread one: %+v", held)
	}
	if got := slot(); got.Slot.Message != "use the second table" {
		t.Fatalf("the unread message was replaced without asking: %+v", got.Slot)
	}
	// Someone rewrites the slot after the person agreed to replace the first message: the new value is held instead.
	f.put(t, f.workP, uid, agent, map[string]any{"from": "bo\x1bb", "message": "\x1b[2Jfrom\rbob\nsecond line"})
	again := send("no, the third", held.Held)
	if again.Err != nil || again.Held == "" || again.Held == held.Held || again.Unread != " [2Jfrom bob" || again.UnreadFrom != "bo b" {
		t.Fatalf("replacing a value that changed meanwhile: %+v, want the first line with control characters made spaces", again)
	}
	if got := send("no, the third", again.Held); got.Err != nil || got.Held != "" {
		t.Fatalf("replacing the value held: %+v", got)
	}
	if got := slot(); got.Slot.From != "dana" || got.Slot.Message != "no, the third" {
		t.Fatalf("slot after the agreed replacement: %+v", got.Slot)
	}
	// The agent cleared the slot after the person agreed to replace it: the message is written all the same.
	replaced := slot().Slot.Raw
	f.put(t, f.workP, uid, agent, nil)
	if got := send("one more thing", replaced); got.Err != nil || got.Held != "" {
		t.Fatalf("replacing a slot the agent cleared meanwhile: %+v", got)
	}
	if got := slot(); got.Slot.Message != "one more thing" {
		t.Fatalf("slot after the agent cleared it: %+v", got.Slot)
	}
}

func TestAMessageAskingAnAgentToAnswerACommentCarriesTheCommentUIDInTheSlot(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Agent at work")
	// kata v0.25's notify route refuses a comment the Issue does not have, so the message names a real one.
	as[model.DraftSaved](t, run(t, f.gateway, model.SaveDraft{Workspace: f.work, UID: uid, ProjectID: f.workP.ID, BaseText: "body", Text: "the claim to check", Comment: true, Actor: "dana", ReplyKind: model.ReplyPlain}))
	comment := as[model.DetailLoaded](t, run(t, f.gateway, model.LoadDetail{Workspace: f.work, UID: uid})).Selected.Comments[0].UID
	const agent = "dana/omp-31"
	sent := as[model.AgentMessageSent](t, run(t, f.gateway, model.SendAgentMessage{
		Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana", Address: agent, Message: "is this still true?", Re: comment,
	}))
	if sent.Err != nil || sent.Held != "" {
		t.Fatalf("message about a comment: %+v", sent)
	}
	got := f.read(t, agent).Requests
	if len(got) != 1 || got[0].Slot.Message != "is this still true?" || got[0].Slot.Re != comment || got[0].CommentHandle() != model.CommentHandle(comment) {
		t.Fatalf("requests for the agent: %+v, want one naming the comment by its UID", got)
	}
}

func TestAnExitedAgentsAddressIsClearedWhoeverWroteToIt(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Agent gone")
	const agent = "dana/omp-31"
	clear := func() model.AgentAddressCleared {
		return as[model.AgentAddressCleared](t, run(t, f.gateway, model.ClearAgentAddress{Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana", Address: agent}))
	}
	for _, from := range []string{"dana", "bob"} {
		f.put(t, f.workP, uid, agent, map[string]any{"from": from, "message": "unread"})
		if got := clear(); got.Err != nil || got.UID != uid {
			t.Fatalf("clear of %s's message: %+v", from, got)
		}
		if left := f.read(t, agent).Requests; len(left) != 0 {
			t.Fatalf("after the clear of %s's message: %+v", from, left)
		}
	}
	if got := clear(); got.Err != nil {
		t.Fatalf("clear of an empty Agent address: %+v", got)
	}
}

// recordedWrite is a write the daemon received: its method, path and body.
type recordedWrite struct{ method, path, body string }

// recordWrites notes every write the daemon receives from now on, without answering any.
func (f attentionFixture) recordWrites() *[]recordedWrite {
	var mu sync.Mutex
	writes := new([]recordedWrite)
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodGet {
			return false
		}
		raw, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		mu.Lock()
		defer mu.Unlock()
		*writes = append(*writes, recordedWrite{r.Method, r.URL.Path, string(raw)})
		return false
	}
	f.kata.intercept.Store(&hook)
	return writes
}

func TestHandOffAgentWritesTheAttentionMetadataAndSwapsTheReadyLabel(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Stopped")
	if w := as[model.FieldWritten](t, run(t, f.gateway, model.WriteField{Workspace: f.work, UID: uid, ProjectID: f.workP.ID, Actor: "tester", Action: model.AddLabelAction, Value: "ready-for-agent"})); w.Err != nil {
		t.Fatal(w.Err)
	}
	writes := f.recordWrites()
	got := as[model.AgentHandedOff](t, run(t, f.gateway, model.HandOffAgent{
		Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana", Message: model.AgentStopHandOffMessage, SwapLabels: true,
	}))
	var metadata []string
	for _, w := range *writes {
		if strings.HasSuffix(w.path, "/metadata") {
			metadata = append(metadata, w.body)
		}
	}
	if len(metadata) != 1 || !strings.Contains(metadata[0], `"work.attention":"needs-human"`) || !strings.Contains(metadata[0], `"work.attention_msg"`) {
		t.Errorf("metadata requests %q, want one carrying work.attention and work.attention_msg", metadata)
	}
	if got.Err != nil || got.UID != uid {
		t.Fatalf("hand-off: %+v", got)
	}
	shown := issueFixture{kata: f.kata}.issue(t, uid)
	for key, want := range map[string]string{"work.attention": "needs-human", "work.attention_msg": model.AgentStopHandOffMessage} {
		if got := shown.Metadata[key]; got != want {
			t.Errorf("%s = %v, want %s", key, got, want)
		}
	}
	if labels := shown.Labels; !reflect.DeepEqual(labels, []string{"ready-for-human"}) {
		t.Errorf("labels %v, want ready-for-human only", labels)
	}

	plain := createIssue(t, f.gateway, f.work, f.workP, "No ready label")
	if got := as[model.AgentHandedOff](t, run(t, f.gateway, model.HandOffAgent{Workspace: f.work, ProjectID: f.workP.ID, UID: plain, Actor: "dana", Message: "m"})); got.Err != nil {
		t.Fatal(got.Err)
	}
	if labels := (issueFixture{kata: f.kata}).issue(t, plain).Labels; len(labels) != 0 {
		t.Errorf("labels %v, want none touched", labels)
	}
}

func TestHandOffAgentOnANewDaemonSwapsTheReadyLabelInOneRequest(t *testing.T) {
	kata := startKata(t, "0.24.0")
	gateway := newGateway(t, newLocator(kata.target()))
	work, workP := project(t, gateway, "work")
	f := attentionFixture{kata: kata, gateway: gateway, work: work, workP: workP}
	uid := createIssue(t, gateway, work, workP, "Stopped")
	if w := as[model.FieldWritten](t, run(t, gateway, model.WriteField{Workspace: work, UID: uid, ProjectID: workP.ID, Actor: "tester", Action: model.AddLabelAction, Value: "ready-for-agent"})); w.Err != nil {
		t.Fatal(w.Err)
	}
	writes := f.recordWrites()
	got := as[model.AgentHandedOff](t, run(t, gateway, model.HandOffAgent{Workspace: work, ProjectID: workP.ID, UID: uid, Actor: "dana", Message: "m", SwapLabels: true}))
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	var label []string
	for _, w := range *writes {
		if strings.Contains(w.path, "/labels") {
			label = append(label, w.method+" "+w.body)
		}
	}
	if len(label) != 1 || !strings.HasPrefix(label[0], "PATCH ") {
		t.Errorf("label requests %q, want one PATCH", label)
	}
	if labels := (issueFixture{kata: kata}).issue(t, uid).Labels; !reflect.DeepEqual(labels, []string{"ready-for-human"}) {
		t.Errorf("labels %v, want ready-for-human only", labels)
	}
}

func TestAnAgentsMessageToAnAgentCarriesItsTeammateAndNeverReplacesAnUnreadOne(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Peer at work")
	const agent = "dana/omp-31"
	send := func(teammate, message string) model.AgentMessageSent {
		t.Helper()
		return as[model.AgentMessageSent](t, run(t, f.gateway, model.SendAgentMessage{
			Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana", Teammate: teammate, Address: agent, Message: message,
		}))
	}
	if got := send("builder-12", "I changed the API"); got.Err != nil || got.Held != "" {
		t.Fatalf("first message: %+v", got)
	}
	got := f.read(t, agent).Requests
	if len(got) != 1 || got[0].Slot.From != "dana" || got[0].Slot.Teammate != "builder-12" || got[0].Slot.Message != "I changed the API" {
		t.Fatalf("slot %+v, want {from dana, teammate builder-12, message}", got)
	}
	held := send("reviewer-9", "and the schema")
	if held.Err != nil || held.Held == "" || held.Unread != "I changed the API" {
		t.Fatalf("second message over an unread one: %+v", held)
	}
	if got := f.read(t, agent).Requests; len(got) != 1 || got[0].Slot.Teammate != "builder-12" {
		t.Fatalf("the unread message was replaced: %+v", got)
	}
}

func TestRaiseAgentAttentionGoesThroughKatasNotifyRouteAndTheSlotReadsBack(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Waiting")
	writes := f.recordWrites()
	got := as[model.AgentAttentionWritten](t, run(t, f.gateway, model.RaiseAgentAttention{
		Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana-agent", Teammate: "omp-31", Address: "dana/omp-31", Message: "which table?",
	}))
	if got.Err != nil || got.From != "dana-agent" {
		t.Fatalf("raise: %+v", got)
	}
	if len(*writes) != 1 || (*writes)[0].method != http.MethodPost || !strings.HasSuffix((*writes)[0].path, "/notifications") {
		t.Fatalf("writes %v, want one POST to the notify route", *writes)
	}
	if body := (*writes)[0].body; !strings.Contains(body, `"to":"dana/omp-31"`) || !strings.Contains(body, `"teammate":"omp-31"`) || !strings.Contains(body, `"actor":"dana-agent"`) {
		t.Errorf("notify body %s, want actor, teammate and to", body)
	}
	slots := f.read(t, "dana/omp-31").Requests
	if len(slots) != 1 || slots[0].Slot.From != "dana-agent" || slots[0].Slot.Teammate != "omp-31" || slots[0].Slot.Message != "which table?" {
		t.Fatalf("slot %+v, want {from dana-agent, teammate omp-31, message}", slots)
	}
}

// A daemon that writes the credential's account as the slot's `from` leaves a request the Pane's actor never wrote: the Pane
// clears it by the `from` kata answered with, and leaves it alone when it matches only the actor it sent.
func TestAgentAttentionRaisedUnderAnotherAccountIsClearedByTheSenderKataWrote(t *testing.T) {
	kata := startKataAsHost(t, "0.21.0")
	gateway := newGateway(t, newLocator(kata.target()))
	work, workP := project(t, gateway, "work")
	f := attentionFixture{kata: kata, gateway: gateway, work: work, workP: workP}
	uid := createIssue(t, f.gateway, f.work, f.workP, "Waiting")
	raised := as[model.AgentAttentionWritten](t, run(t, f.gateway, model.RaiseAgentAttention{
		Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana-agent", Address: "dana", Message: "which table?",
	}))
	if raised.Err != nil || raised.From != "host-user" {
		t.Fatalf("raise: %+v, want the slot's from, host-user, in the answer", raised)
	}
	if got := f.read(t, "dana").Requests; len(got) != 1 || got[0].Slot.From != "host-user" {
		t.Fatalf("requests after the raise: %+v, want one written as host-user", got)
	}
	clear := func(from string) {
		t.Helper()
		got := as[model.AgentAttentionWritten](t, run(t, f.gateway, model.ClearAgentAttention{
			Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana-agent", From: from, Address: "dana", Messages: []string{"which table?"},
		}))
		if got.Err != nil || !got.Clear {
			t.Fatalf("clear as %s: %+v", from, got)
		}
	}
	clear("dana-agent")
	if left := f.read(t, "dana").Requests; len(left) != 1 {
		t.Fatalf("requests after a clear as the actor sent: %+v, want the request kept", left)
	}
	clear(raised.From)
	if left := f.read(t, "dana").Requests; len(left) != 0 {
		t.Fatalf("requests after the clear as the sender kata wrote: %+v", left)
	}
}

func TestRaiseAgentAttentionOnAClosedIssueIsNothingToRaise(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Closed")
	if done := as[model.CloseResultMsg](t, run(t, f.gateway, model.CloseIssueCmd{Workspace: f.work, UID: uid, ProjectID: f.workP.ID, Actor: "tester", Quick: true, Key: "k-raise-closed"})); done.Err != nil {
		t.Fatal(done.Err)
	}
	got := as[model.AgentAttentionWritten](t, run(t, f.gateway, model.RaiseAgentAttention{
		Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana-agent", Address: "dana", Message: "which table?",
	}))
	if got.Err != nil || got.From != "" {
		t.Fatalf("raise on a closed Issue: %+v, want no error and no sender", got)
	}
	if left := f.read(t, "dana").Requests; len(left) != 0 {
		t.Fatalf("requests: %+v", left)
	}
}

func TestAMessageToAnAgentOnANewDaemonIsStillSentOnAClosedIssue(t *testing.T) {
	kata := startKata(t, "0.25.0")
	gateway := newGateway(t, newLocator(kata.target()))
	work, workP := project(t, gateway, "work")
	uid := createIssue(t, gateway, work, workP, "Done already")
	reason := g.CloseActionRequestBodyReason("done")
	protocol := g.CloseActionRequestBodyRetryProtocol("close-v1")
	source := g.CloseActionRequestBodySource("tui")
	actor, key := "tester", "close-"+uid
	if _, err := kata.target().Client.CloseIssueWithResponse(context.Background(), &g.CloseIssueRequestOptions{
		PathParams: &g.CloseIssuePath{ProjectID: workP.ID, Ref: uid}, Header: &g.CloseIssueHeaders{IdempotencyKey: &key},
		Body: &g.CloseIssueBody{Actor: &actor, Reason: &reason, RetryProtocol: &protocol, Source: &source},
	}); err != nil {
		t.Fatal(err)
	}
	const agent = "dana/omp-31"
	got := as[model.AgentMessageSent](t, run(t, gateway, model.SendAgentMessage{Workspace: work, ProjectID: workP.ID, UID: uid, Actor: "dana", Address: agent, Message: "one more thing"}))
	if got.Err != nil || got.Held != "" {
		t.Fatalf("message on a closed Issue: %+v", got)
	}
	client, err := gateway.client(context.Background(), work)
	if err != nil {
		t.Fatal(err)
	}
	raw, held, err := client.readSlot(context.Background(), workP.ID, uid, model.NotificationKey(agent))
	if err != nil || !held || !strings.Contains(raw, "one more thing") {
		t.Fatalf("slot %q held=%v err=%v, want the message", raw, held, err)
	}
}

func TestAMessageTheNotifyRouteRefusesAsInvalidIsSentByTheGuardedWrite(t *testing.T) {
	kata := startKata(t, "0.25.0")
	gateway := newGateway(t, newLocator(kata.target()))
	work, workP := project(t, gateway, "work")
	uid := createIssue(t, gateway, work, workP, "Picky")
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/notifications") {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"status":400,"error":{"code":"validation","message":"teammate is not a valid name"}}`))
		return true
	}
	kata.intercept.Store(&hook)
	const agent = "dana/omp-31"
	got := as[model.AgentMessageSent](t, run(t, gateway, model.SendAgentMessage{Workspace: work, ProjectID: workP.ID, UID: uid, Actor: "dana", Address: agent, Message: "hello", Teammate: "dana@laptop"}))
	if got.Err != nil || got.Held != "" {
		t.Fatalf("send: %+v", got)
	}
	client, err := gateway.client(context.Background(), work)
	if err != nil {
		t.Fatal(err)
	}
	if raw, held, err := client.readSlot(context.Background(), workP.ID, uid, model.NotificationKey(agent)); err != nil || !held || !strings.Contains(raw, "hello") {
		t.Fatalf("slot %q held=%v err=%v, want the message", raw, held, err)
	}
}

// attributedTeammates is the teammate kata recorded on each event of type typ for the Issue, "" for one that has none.
func (f attentionFixture) attributedTeammates(t *testing.T, uid, typ string) []string {
	t.Helper()
	resp, err := f.kata.target().Client.PollEventsWithResponse(context.Background(), &g.PollEventsRequestOptions{Query: &g.PollEventsQuery{Limit: new(int64(500))}})
	if err != nil || resp.JSON200 == nil {
		t.Fatalf("reading events: %v", err)
	}
	var got []string
	for _, e := range resp.JSON200.Events {
		if e.Type == typ && e.IssueUID != nil && *e.IssueUID == uid {
			name := ""
			if e.AttributedTeammate != nil {
				name = *e.AttributedTeammate
			}
			got = append(got, name)
		}
	}
	return got
}

func TestAnAgentsMessageIsRecordedInKatasHistoryAsTheAgentsAndAPersonsIsNot(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Agent talk")
	send := func(address, teammate string) {
		t.Helper()
		sent := as[model.AgentMessageSent](t, run(t, f.gateway, model.SendAgentMessage{
			Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana", Teammate: teammate, Address: address, Message: "hello",
		}))
		if sent.Err != nil || sent.Held != "" {
			t.Fatalf("message to %s: %+v", address, sent)
		}
	}
	send("dana/omp-31", "agent-b1")
	send("dana/omp-32", "")
	send("dana/omp-33", "host:agent")
	if got, want := f.attributedTeammates(t, uid, "issue.metadata_updated"), []string{"agent-b1", "", ""}; !slices.Equal(got, want) {
		t.Fatalf("teammates recorded on the three messages: %q, want %q", got, want)
	}
}

func TestAReplacingMessageIsRecordedInKatasHistoryAsTheAgents(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Agent talk")
	const address = "dana/omp-41"
	send := func(message, replacing string) model.AgentMessageSent {
		t.Helper()
		return as[model.AgentMessageSent](t, run(t, f.gateway, model.SendAgentMessage{
			Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana", Teammate: "agent-b1", Address: address, Message: message, Replacing: replacing,
		}))
	}
	if got := send("first", ""); got.Err != nil || got.Held != "" {
		t.Fatalf("first message: %+v", got)
	}
	held := f.read(t, address).Requests
	if len(held) != 1 {
		t.Fatalf("requests for the agent: %+v, want one", held)
	}
	// Replacing takes the guarded write, not kata's notify route.
	if got := send("second", held[0].Slot.Raw); got.Err != nil || got.Held != "" {
		t.Fatalf("replacing message: %+v", got)
	}
	if got, want := f.attributedTeammates(t, uid, "issue.metadata_updated"), []string{"agent-b1", "agent-b1"}; !slices.Equal(got, want) {
		t.Fatalf("teammates recorded on the two messages: %q, want %q", got, want)
	}
}
