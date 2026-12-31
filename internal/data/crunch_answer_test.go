package data

import (
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func (f leadFixture) page(kind model.CrunchAnswerKind, id, text string, shown ...string) model.CrunchSettled {
	return f.gateway.answerCrunch(f.ctx, model.AnswerCrunch{Workspace: f.repo, RunUID: f.run, Actor: "tester", Kind: kind, QuestionID: id, Text: text, IDs: shown})
}

// asked records a question on a new Issue and returns the Issue's uid.
func (f leadFixture) askedOn(title, text, recommendation string) string {
	f.t.Helper()
	uid := f.add(title)
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadQuestion, Ref: f.ref(uid), Question: model.CrunchQuestion{Text: text, Recommendation: recommendation}})
	return uid
}

// request is what the address tester holds on the Issue, "" for nothing.
func (f leadFixture) request(uid string) string {
	f.t.Helper()
	raw, _, err := f.client.readSlot(f.ctx, f.project.ID, uid, model.NotificationKey("tester"))
	f.must(err)
	return raw
}

func (f leadFixture) question(id string) model.CrunchQuestion {
	f.t.Helper()
	runs, err := ReadCrunchRuns(f.file)
	f.must(err)
	return *runs[0].Question(id)
}

func TestTheFirstAnswerCountsAndClearsTheRequest(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid := f.askedOn("Unclear", "Which way?", "Left")
	if got := f.request(uid); !strings.Contains(got, "Crunch has a question") {
		t.Fatalf("request after the question: %q", got)
	}
	// The lead's form is open meanwhile.
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if got := f.page(model.CrunchAnswerText, "Q1", "Right"); got.Err != nil || len(got.IDs) != 1 {
		t.Fatalf("answer: %+v", got)
	}
	if got := f.request(uid); got != "" {
		t.Errorf("request after the answer: %q", got)
	}
	if got := f.page(model.CrunchAnswerText, "Q1", "Left"); got.Err == nil || !strings.Contains(got.Err.Error(), "Right") || len(got.Runs) != 1 {
		t.Errorf("second answer from the Page: %+v", got)
	}
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadAsked})
	f.refused(model.CrunchLeadCall{Verb: model.CrunchLeadAnswer, QuestionID: "Q1", Text: "Left"}, "answered already: Right")
	shown, err := f.client.crunchShow(f.ctx, uid)
	f.must(err)
	answers := 0
	for _, c := range shown.Comments {
		if strings.Contains(c.Body, "tern-kata-answer") {
			answers++
		}
	}
	if answers != 1 {
		t.Errorf("%d answer comments", answers)
	}
}

func TestAPutOffQuestionIsNotAskedAndTakeAllLeavesItOpen(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	f.askedOn("One", "First?", "A")
	f.askedOn("Two", "Second?", "B")
	if got := f.page(model.CrunchAnswerPutOff, "Q1", ""); got.Err != nil {
		t.Fatal(got.Err)
	}
	if q := f.question("Q1"); !q.PutOff || q.Asked != 0 || q.State != model.CrunchWaiting {
		t.Fatalf("put off: %+v", q)
	}
	if got := f.page(model.CrunchAnswerPutOff, "Q1", ""); got.Err == nil {
		t.Error("put off twice")
	}
	// A question added after the Page was drawn was not shown, and one put off meanwhile is not taken.
	f.askedOn("Three", "Third?", "C")
	got := f.page(model.CrunchAnswerRecommend, "", "", "Q1", "Q2")
	if got.Err != nil || len(got.IDs) != 1 || got.IDs[0] != "Q2" || !strings.Contains(got.Note, "Q1 was put off") {
		t.Fatalf("take all: %+v", got)
	}
	if q := f.question("Q3"); q.State != model.CrunchWaiting {
		t.Errorf("a question that was not shown was answered: %+v", q)
	}
	if got := f.page(model.CrunchAnswerRecommend, "", "", "Q2"); got.Err == nil || !strings.Contains(got.Err.Error(), "answered already") {
		t.Errorf("taking one answered meanwhile: %+v", got)
	}
	if q := f.question("Q1"); q.State != model.CrunchWaiting {
		t.Errorf("the put off question was answered: %+v", q)
	}
}

func TestACrunchAnswerIsRefusedForAnotherActorAndAnEndedRun(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	f.askedOn("One", "First?", "A")
	got := f.gateway.answerCrunch(f.ctx, model.AnswerCrunch{Workspace: f.repo, RunUID: f.run, Actor: "sam", Kind: model.CrunchAnswerText, QuestionID: "Q1", Text: "A"})
	if got.Err == nil || !strings.Contains(got.Err.Error(), "tester") || f.question("Q1").State != model.CrunchWaiting {
		t.Errorf("another actor: %+v", got)
	}
	if _, removed, err := RemoveCrunchRun(f.file, f.run); err != nil || !removed {
		t.Fatal(removed, err)
	}
	if got := f.page(model.CrunchAnswerText, "Q1", "A"); got.Err == nil || !strings.Contains(got.Err.Error(), "has ended") || got.Runs == nil {
		t.Errorf("ended run: %+v", got)
	}
}

func TestACrunchRequestOfSomeoneElseIsNeitherReplacedNorCleared(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid := f.add("Held")
	if _, err := f.client.SendAgentMessage(f.ctx, model.SendAgentMessage{ProjectID: f.project.ID, UID: uid, Actor: "sam", Address: "tester", Message: "look at this"}); err != nil {
		t.Fatal(err)
	}
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadQuestion, Ref: f.ref(uid), Question: model.CrunchQuestion{Text: "Which?", Recommendation: "A"}})
	if got := f.page(model.CrunchAnswerText, "Q1", "A"); got.Err != nil {
		t.Fatal(got.Err)
	}
	if got := f.request(uid); !strings.Contains(got, "look at this") {
		t.Errorf("request %q", got)
	}
}

func TestAnAnswerReachesTheFullAgentAndSaysWhoWasNotTold(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, ref, issue := f.working("One")
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadQuestion, Ref: ref, Question: model.CrunchQuestion{Text: "Which?", Recommendation: "A"}})
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadQuestion, Ref: ref, Question: model.CrunchQuestion{Text: "And?", Recommendation: "B"}})
	entries := f.entries()
	i := slices.IndexFunc(entries, func(e model.AgentEntry) bool { return e.Block == issue.Block })
	key := model.NotificationKey(entries[i].Address)
	// The lead is told even when it cannot be, and the agent is told whatever happened to the lead.
	f.change(func(r *model.CrunchRun) { r.LeadAddress = "" })
	if got := f.page(model.CrunchAnswerText, "Q1", "A"); got.Err != nil || got.Note != "" {
		t.Fatalf("first answer: %+v", got)
	}
	held, _, err := f.client.readSlot(f.ctx, f.project.ID, uid, key)
	f.must(err)
	if !strings.Contains(held, "Question Q1 is answered") {
		t.Fatalf("the agent holds %q", held)
	}
	if got := f.page(model.CrunchAnswerText, "Q2", "B"); got.Err != nil || !strings.Contains(got.Note, "unread message") || strings.Contains(got.Note, "lead") {
		t.Errorf("second answer: %+v", got)
	}
}

func TestACrunchQuestionAskedAfterTheRequestWasHandledRaisesAgain(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid := f.askedOn("One", "First?", "A")
	raised := f.saved().Raised[0]
	f.must(f.client.ClearAgentAttention(f.ctx, model.ClearAgentAttention{ProjectID: f.project.ID, UID: uid, Actor: "tester", Address: raised.Address,
		From: raised.From, Messages: []string{crunchAttentionMessage}}))
	f.must(f.gateway.crunchAttention(f.ctx, f.file, f.run, false))
	if got := f.request(uid); got != "" {
		t.Fatalf("raised again for the same question: %q", got)
	}
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadQuestion, Ref: f.ref(uid), Question: model.CrunchQuestion{Text: "Second?", Recommendation: "B"}})
	if got := f.request(uid); !strings.Contains(got, "Crunch has a question") {
		t.Errorf("request after the second question: %q", got)
	}
}

func TestACrunchRequestSavedAfterTheRunEndedIsCleared(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid := f.askedOn("One", "First?", "A")
	run := f.saved()
	if _, removed, err := RemoveCrunchRun(f.file, f.run); err != nil || !removed {
		t.Fatal(removed, err)
	}
	f.must(saveCrunchRaise(f.ctx, f.client, f.file, run, run.Raised[0]))
	if got := f.request(uid); got != "" {
		t.Errorf("request %q", got)
	}
}

// saved is the fixture's run as the file holds it.
func (f leadFixture) saved() model.CrunchRun {
	f.t.Helper()
	runs, err := ReadCrunchRuns(f.file)
	f.must(err)
	return runs[0]
}

func TestARefusedCrunchRequestIsSaidAndStopsNeitherTheOthersNorTheDrive(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	f.askedOn("One", "First?", "A")
	uid := f.askedOn("Two", "Second?", "B")
	// The first question's Issue is one kata no longer knows, and the second's request is still to be written.
	raised := f.saved().Raised
	i := slices.IndexFunc(raised, func(r model.CrunchRaise) bool { return r.IssueUID == uid })
	f.must(f.client.ClearAgentAttention(f.ctx, model.ClearAgentAttention{ProjectID: f.project.ID, UID: uid, Actor: "tester", Address: raised[i].Address,
		From: raised[i].From, Messages: []string{crunchAttentionMessage}}))
	f.change(func(r *model.CrunchRun) {
		r.Raised = nil
		r.Question("Q1").IssueUID = "01KZZZZZZZZZZZZZZZZZZZZZZZ"
	})
	got := f.gateway.driveCrunch(f.ctx, model.DriveCrunch{Workspace: f.repo, Actor: "tester"})
	if len(got.Failures) != 1 || !strings.Contains(got.Failures[0], "Attention request") {
		t.Errorf("drive %+v", got.Failures)
	}
	if held := f.request(uid); !strings.Contains(held, "Crunch has a question") {
		t.Errorf("the other request: %q", held)
	}
}
