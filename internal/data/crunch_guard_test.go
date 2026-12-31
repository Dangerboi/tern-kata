package data

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	kataclient "go.kenn.io/kata/pkg/client"

	"github.com/Dangerboi/tern-kata/internal/filelock"
	"github.com/Dangerboi/tern-kata/internal/model"
)

// closeByPerson closes uid without a teammate name, as the person does.
func (f leadFixture) closeByPerson(uid string) {
	f.t.Helper()
	f.must(f.client.CloseCrunchIssue(f.ctx, uid, "tester", []model.CloseEvidence{{Kind: model.EvidenceReviewed, Value: "a.txt"}}))
}

// closeUntested closes uid as a subagent does, with a commit and no test.
func (f leadFixture) closeUntested(uid, sha string) {
	f.t.Helper()
	f.must(f.client.CloseCrunchIssue(kataclient.WithTeammate(f.ctx, "worker-1"), uid, "tester",
		[]model.CloseEvidence{{Kind: model.EvidenceCommit, Value: sha}}))
}

func (f leadFixture) claimUnder(uid, teammate string) {
	f.t.Helper()
	f.must(f.client.patchCrunch(f.ctx, uid, "tester", map[string]any{teammateKey: teammate}))
}

func TestACrunchRunWaitsForItsLeadToReadTheLastEnd(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Last", 1)
	record := h.begin().Run
	h.take(uid, model.CrunchBegin{})
	h.close(uid)
	h.idle()
	h.drive(h.gateway)
	if h.ended() {
		t.Fatal("ended before the lead was told")
	}
	if h.message(h.record()) == "" {
		t.Fatal("the lead was not nudged")
	}
	h.later(31 * time.Minute)
	h.drive(h.gateway)
	if !h.ended() {
		t.Fatal("a lead that never answers keeps the run for ever")
	}
	if got := strings.Join(h.comments(record.IssueUID), "\n"); !strings.Contains(got, "without the lead having read") {
		t.Errorf("summary %q", got)
	}
}

func TestCrunchNextNamesAnEndBeforeItEndsTheRun(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, _, _ := f.started("One", model.CrunchAgentCloses)
	f.closeByPerson(uid)
	if text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext}); !strings.Contains(text, "was closed in Kata") || strings.Contains(text, "end: the run is over") {
		t.Fatalf("first next: %s", text)
	}
	if text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext}); !strings.Contains(text, "end: the run is over") {
		t.Errorf("second next: %s", text)
	}
}

func TestAStoppingCrunchRunFinishesAnInterruptedStart(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref, _ := f.started("One", model.CrunchAgentCloses)
	f.change(func(r *model.CrunchRun) { r.State, r.Issues[0].Worktree = model.CrunchStopping, "" })
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: ref, Again: true})
	if got := f.entry(uid); got.Worktree == "" {
		t.Errorf("entry %+v", got)
	}
}

func TestARefusedCrunchCloseWithAnOpenQuestionSetsTheIssueAsideAgain(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref, entry := f.started("One", model.CrunchAgentCloses)
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadQuestion, Ref: ref, Question: model.CrunchQuestion{Text: "Which?"}})
	f.closeUntested(uid, f.work(entry, "one.txt"))
	text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if got := f.entry(uid); got.Stage != model.CrunchAside || f.state(uid).Status != "open" {
		t.Errorf("entry %+v\n%s", got, text)
	}
}

func TestCrunchTellsARefusedCloseOnceAndTheNextOneAgain(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, _, entry := f.started("One", model.CrunchAgentCloses)
	sha := f.work(entry, "one.txt")
	next := func() string { return f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext}) }
	f.closeUntested(uid, sha)
	if text := next(); !strings.Contains(text, "names no test") {
		t.Fatalf("first refusal: %s", text)
	}
	if text := next(); strings.Contains(text, "names no test") {
		t.Errorf("told twice: %s", text)
	}
	f.closeUntested(uid, sha)
	if text := next(); !strings.Contains(text, "names no test") {
		t.Errorf("second refusal: %s", text)
	}
}

func TestCrunchFailLeavesAClaimOfAnotherSession(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref, _ := f.started("One", model.CrunchAgentCloses)
	f.claimUnder(uid, "their-agent")
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFail, Ref: ref, Reason: "tests", Text: "x"})
	if got := f.state(uid); got.Owner != "tester" {
		t.Errorf("released their claim: %+v", got)
	}
	if got := f.entry(uid); got.Stage != model.CrunchPassed {
		t.Errorf("entry %+v", got)
	}
}

func TestCrunchFailReleasesTheClaimOfItsSubagent(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref, entry := f.started("One", model.CrunchAgentCloses)
	f.claimUnder(uid, strings.ToLower(entry.Agent)+"-0a1b2c")
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFail, Ref: ref, Reason: "tests", Text: "x"})
	if got := f.state(uid); got.Owner != "" {
		t.Errorf("state %+v", got)
	}
}

func TestEndingACrunchRunLeavesAReopenedIssueToTheSessionThatTookIt(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Reopened", 1)
	h.begin()
	h.take(uid, model.CrunchBegin{})
	h.close(uid)
	h.edit(func(r *model.CrunchRun) error {
		err := r.Close(uid, "", h.clock())
		r.Issue(uid).LeadTold = true
		return err
	})
	h.kataCall(func(ctx context.Context, c *Client) error {
		shown, err := c.crunchShow(ctx, uid)
		if err != nil {
			return err
		}
		if err := c.ReopenCrunchIssue(ctx, shown, "dana"); err != nil {
			return err
		}
		if _, _, err := c.ClaimCrunchIssue(ctx, uid, "dana"); err != nil {
			return err
		}
		return c.patchCrunch(ctx, uid, "dana", map[string]any{teammateKey: "their-agent"})
	})
	h.idle()
	h.drive(h.gateway)
	if got := h.state(uid); !h.ended() || got.Owner != "dana" || slices.Contains(got.Labels, needsReviewLabel) {
		t.Errorf("ended %v, state %+v", h.ended(), got)
	}
}

func TestCrunchSummaryListsWhatWasClosedWithoutBeingStarted(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	prepared, preparedRef := f.prepared("Prepared", "a.txt")
	offered := f.add("Offered")
	offeredRef := f.ref(offered)
	next := func() string { return f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext}) }
	next()
	f.closeByPerson(prepared)
	f.closeByPerson(offered)
	text := next()
	if !strings.Contains(text, "end: the run is over") {
		text = next()
	}
	_, closed, found := strings.Cut(text, "\nClosed:\n")
	if !found || !strings.Contains(closed, preparedRef) || !strings.Contains(closed, offeredRef) {
		t.Errorf("summary: %s", text)
	}
}

func TestAStaleCrunchVerdictDoesNotReopenALaterClose(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, _, entry := f.started("One", model.CrunchAgentCloses)
	f.closeUntested(uid, f.work(entry, "one.txt"))
	runs, err := ReadCrunchRuns(f.file)
	f.must(err)
	v, err := f.gateway.judgeCrunchClose(f.ctx, runs[0], entry, f.state(uid), nil)
	f.must(err)
	f.reopen(uid)
	f.closeByPerson(uid)
	_, err = f.gateway.applyCrunchClose(f.ctx, runs[0], entry, v)
	f.must(err)
	if got := f.state(uid); got.Status != "closed" {
		t.Errorf("the later close was reopened: %+v", got)
	}
}

func TestARefutedCrunchDesignKeepsWhatItWasHeldFor(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{Verify: true})
	uid, other := f.add("One"), f.add("Two")
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadQuestion, Ref: f.ref(other), Question: model.CrunchQuestion{Text: "Which?"}})
	prepared := model.CrunchLeadCall{Verb: model.CrunchLeadPrepared, Ref: f.ref(uid), Files: []string{"a.txt"}, Design: leadDesignFor("a.txt"), Questions: []string{"Q1"}}
	f.ok(prepared)
	f.comment(uid, "tester", "Check-1", "The acceptance it names cannot be tested as it is written here.", "refute", f.entry(uid).DesignCheck)
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	prepared.Questions, prepared.Design = nil, prepared.Design+"\nCorrected.\n"
	f.ok(prepared)
	if got := f.entry(uid); !slices.Contains(got.HeldFor, "Q1") {
		t.Errorf("entry %+v", got)
	}
}

func TestACrunchCloseOfADeletedBranchNeedsACommitNewerThanTheStart(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	old := gitOutput(t, f.repo, "rev-parse", "HEAD")
	git(t, f.repo, "commit", "-q", "--allow-empty", "-m", "since")
	start := gitOutput(t, f.repo, "rev-parse", "HEAD")
	sha, _, err := f.gateway.crunchCloseCommit(f.ctx, model.CrunchRun{Checkout: f.repo}, f.repo, "omp/gone", "", start,
		[]model.CloseEvidence{{Kind: model.EvidenceCommit, Value: old}})
	f.must(err)
	if sha != "" {
		t.Errorf("the old commit %s passed", sha)
	}
}

func TestAStoppingCrunchRunIsNotSaidToBePausedForItsCheckout(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	f.change(func(r *model.CrunchRun) { r.State = model.CrunchStopping })
	c, err := f.gateway.newCrunchCall(f.ctx, model.CrunchLeadCall{Verb: model.CrunchLeadState, RunUID: f.run, Workspace: f.repo})
	f.must(err)
	if got := c.pauseForCheckout(errors.New("no checkout")); strings.Contains(got.Error(), "The run is paused") {
		t.Errorf("error: %v", got)
	}
}

func TestAFailedCrunchEndLeavesTheRunRunning(t *testing.T) {
	h := newDriveHost(t)
	record := h.begin().Run
	// Kata takes no write without an actor, so the summary cannot be written.
	h.edit(func(r *model.CrunchRun) error { r.Actor = ""; return nil })
	if _, ended, err := h.gateway.endCrunch(context.Background(), record.IssueUID, false); err == nil || ended {
		t.Fatalf("ended %v, %v", ended, err)
	}
	if got := h.record(); got.State != model.CrunchRunning || got.EndingAt != nil {
		t.Errorf("record %+v", got)
	}
}

func TestCrunchQuestionsAndAnswersAreSavedOneAtATime(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	_, ref := f.prepared("One", "a.txt")
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadQuestion, Ref: ref, Question: model.CrunchQuestion{Text: "First?"}})
	for _, cmd := range []model.CrunchLeadCall{
		{Verb: model.CrunchLeadQuestion, Ref: ref, Question: model.CrunchQuestion{Text: "Second?"}},
		{Verb: model.CrunchLeadAnswer, QuestionID: "Q1", Text: "Yes"},
	} {
		lock, err := os.OpenFile(filepath.Clean(f.file+".question.lock"), os.O_RDWR|os.O_CREATE, 0o600)
		f.must(err)
		f.must(filelock.Wait(lock, time.Second))
		done := make(chan model.CrunchLeadAnswered, 1)
		go func() { done <- f.call(cmd) }()
		select {
		case <-done:
			t.Errorf("%s did not wait for the one under way", cmd.Verb)
		case <-time.After(700 * time.Millisecond):
			filelock.Unlock(lock)
			if got := <-done; got.Err != nil {
				t.Error(got.Err)
			}
		}
		lock.Close()
	}
}

func TestCrunchCommentsOfTwoRunsAreTwoComments(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid := f.add("One")
	first, err := f.client.CommentCrunch(f.ctx, "run-1", uid, "tester", "Yes")
	f.must(err)
	second, err := f.client.CommentCrunch(f.ctx, "run-2", uid, "tester", "Yes")
	f.must(err)
	if first == second {
		t.Error("the second run's comment was not written")
	}
}

func TestCrunchChangesLeaveOutWhatWasPulled(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	before, err := crunchChanges(f.ctx, f.repo)
	f.must(err)
	f.must(os.WriteFile(filepath.Join(f.repo, "theirs.txt"), []byte("x"), 0o600))
	git(t, f.repo, "add", "theirs.txt")
	git(t, f.repo, "commit", "-q", "-m", "theirs")
	git(t, f.repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	got, err := crunchChangedSince(f.ctx, f.repo, before, nil, nil)
	f.must(err)
	if len(got) != 0 {
		t.Errorf("changed %v", got)
	}
}

func TestACrunchStartRenewsItsSignWhileItRuns(t *testing.T) {
	every := crunchStartSignEvery
	crunchStartSignEvery = 10 * time.Millisecond
	t.Cleanup(func() { crunchStartSignEvery = every })
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, _ := f.prepared("One", "a.txt")
	old := time.Unix(1, 0)
	f.change(func(r *model.CrunchRun) { r.Issues[0].StartSign = &old })
	c, err := f.gateway.newCrunchCall(f.ctx, model.CrunchLeadCall{Verb: model.CrunchLeadState, RunUID: f.run, Workspace: f.repo})
	f.must(err)
	stop := c.renewStart(uid)
	deadline := time.Now().Add(5 * time.Second)
	for f.entry(uid).StartSign.Equal(old) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if f.entry(uid).StartSign.Equal(old) {
		t.Error("the sign was not renewed")
	}
	stop()
	if got := f.entry(uid).StartSign; got != nil {
		t.Errorf("sign left: %v", got)
	}
}
