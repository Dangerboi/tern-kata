package worker_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

func TestAHeldRunThatIsResumedReplacesItsOwnHeldRequestWithItsOutcome(t *testing.T) {
	h := newHarness(t, "--stub-text", "All done.")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "interrupted", Prompt: "Do it.", Checkout: "repo"})
	uid, _ := h.killedAt("session", job)
	run, err := h.kata.Kata.ShowRun(context.Background(), h.proj.ID, uid)
	if err != nil {
		t.Fatal(err)
	}
	h.kata.EditIssue(t, h.proj, run.IssueUID, "", "carol")
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the hold to be resumable", func() bool { s, ok := h.runStatus(r, uid); return ok && s.Resumable })
	h.eventually("carol to be told of the hold", func() bool {
		_, m, ok := h.kata.InboxRequest(t, h.proj, run.IssueUID, "carol")
		return ok && strings.Contains(m, "is held")
	})

	if resp := h.ask(worker.Request{Op: "resume", Run: uid}); !resp.OK {
		t.Fatalf("resume: %q", resp.Error)
	}
	h.eventually("the held request to be replaced by the review request", func() bool {
		_, m, _ := h.kata.InboxRequest(t, h.proj, run.IssueUID, "carol")
		return strings.Contains(m, "needs review")
	})
}

func TestAnInboxRequestIsReplacedOnlyWhileTheSlotHoldsTheValueThatWasRead(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	issue := h.kata.Issue(t, h.proj, "Slot")
	if err := h.kata.Kata.Notify(ctx, h.proj.ID, "robot", issue.UID, "carol", "", "old"); err != nil {
		t.Fatal(err)
	}
	read, err := h.kata.Kata.ShowIssue(ctx, h.proj.ID, issue.UID)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.kata.Kata.Notify(ctx, h.proj.ID, "dave", issue.UID, "carol", "", "newer, from a person"); err != nil {
		t.Fatal(err)
	}
	if err := h.kata.Kata.ReplaceInboxRequest(ctx, h.proj.ID, "robot", issue.UID, "carol", "exec", "mine", read); !errors.Is(err, worker.ErrSlotHeld) {
		t.Fatalf("replacing over a request written since the read: %v, want ErrSlotHeld", err)
	}
	if _, m, _ := h.kata.InboxRequest(t, h.proj, issue.UID, "carol"); m != "newer, from a person" {
		t.Fatalf("slot holds %q after the refused replace", m)
	}
	read, _ = h.kata.Kata.ShowIssue(ctx, h.proj.ID, issue.UID)
	if err := h.kata.Kata.ReplaceInboxRequest(ctx, h.proj.ID, "robot", issue.UID, "carol", "exec", "mine", read); err != nil {
		t.Fatal(err)
	}
	if from, m, _ := h.kata.InboxRequest(t, h.proj, issue.UID, "carol"); from != "robot" || m != "mine" {
		t.Fatalf("slot holds %q from %q after the replace", m, from)
	}
}

func TestClosingAnIssueSomebodyClosedMeanwhileCountsAsClosed(t *testing.T) {
	h := newHarness(t)
	issue := h.kata.Issue(t, h.proj, "Closed meanwhile")
	h.kata.CloseIssue(t, h.proj, issue.UID)
	msg := "The workflow's gate closed and no prompt step did any work, so nothing needed doing."
	if err := h.kata.Kata.Close(context.Background(), h.proj.ID, "robot", issue.UID, "k-"+issue.UID, msg); err != nil {
		t.Fatalf("closing an already closed Issue: %v", err)
	}
}
