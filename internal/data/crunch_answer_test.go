package data

import (
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func (f leadFixture) page(kind model.CrunchAnswerKind, id, text string) model.CrunchSettled {
	return f.gateway.answerCrunch(f.ctx, model.AnswerCrunch{Workspace: f.repo, RunUID: f.run, Actor: "tester", Kind: kind, QuestionID: id, Text: text})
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

func TestPutOffCountsAsAShownQuestionAndTakeAllLeavesItOpen(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	f.askedOn("One", "First?", "A")
	f.askedOn("Two", "Second?", "B")
	if got := f.page(model.CrunchAnswerPutOff, "Q1", ""); got.Err != nil {
		t.Fatal(got.Err)
	}
	if q := f.question("Q1"); !q.PutOff || q.Asked != 1 || q.State != model.CrunchWaiting {
		t.Fatalf("put off: %+v", q)
	}
	if got := f.page(model.CrunchAnswerPutOff, "Q1", ""); got.Err == nil {
		t.Error("put off twice")
	}
	if got := f.page(model.CrunchAnswerRecommend, "", ""); got.Err != nil || len(got.IDs) != 1 || got.IDs[0] != "Q2" {
		t.Fatalf("take all: %+v", got)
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
