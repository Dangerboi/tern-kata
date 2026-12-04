package worker_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
	msg := "The workflow's skip exit ended it and no prompt step did any work, so nothing needed doing."
	if err := h.kata.Kata.Close(context.Background(), h.proj.ID, "robot", issue.UID, "k-"+issue.UID, msg); err != nil {
		t.Fatalf("closing an already closed Issue: %v", err)
	}
}

// heldOnExistingIssue holds a run of a job on an Issue owned by carol and waits for the held request to reach her.
func heldOnExistingIssue(t *testing.T, h *harness) (r *running, uid, issueUID string) {
	t.Helper()
	issue := h.kata.Issue(t, h.proj, "Weekly report")
	h.kata.EditIssue(t, h.proj, issue.UID, "", "carol")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "on issue", Prompt: "Do it.", ExistingUID: issue.UID, Checkout: "repo"})
	uid, _ = h.killedAt("session", job)
	r = h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the hold to be resumable", func() bool { s, ok := h.runStatus(r, uid); return ok && s.Resumable })
	h.eventually("carol to be told of the hold", func() bool {
		_, m, ok := h.kata.InboxRequest(t, h.proj, issue.UID, "carol")
		return ok && strings.Contains(m, "is held")
	})
	return r, uid, issue.UID
}

func TestAHeldRunOnAnExistingIssueThatSucceedsAfterAResumeClearsItsHeldRequest(t *testing.T) {
	h := newHarness(t, "--stub-text", "All done.")
	r, uid, issueUID := heldOnExistingIssue(t, h)

	if resp := h.ask(worker.Request{Op: "resume", Run: uid}); !resp.OK {
		t.Fatalf("resume: %q", resp.Error)
	}
	h.eventually("the run to settle", func() bool { s, ok := h.runStatus(r, uid); return ok && s.State == "succeeded" && s.Pending == "" })
	h.eventually("the held request to be cleared", func() bool {
		_, _, ok := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
		return !ok
	})
}

func TestAHeldRunThatIsAbandonedClearsItsHeldRequestSoTheNextRunsFailureIsDelivered(t *testing.T) {
	h := newHarness(t, "--stub-fail-when", "BREAK")
	r, uid, issueUID := heldOnExistingIssue(t, h)

	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); !resp.OK {
		t.Fatalf("abandon: %q", resp.Error)
	}
	h.eventually("the held request to be cleared", func() bool {
		_, _, ok := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
		return !ok
	})

	failing := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "failing", Prompt: "BREAK it.", ExistingUID: issueUID, Checkout: "repo"})
	if resp := h.ask(worker.Request{Op: "run", Job: failing.UID}); !resp.OK {
		t.Fatalf("run: %q", resp.Error)
	}
	_ = r
	h.eventually("carol to be told of the failure", func() bool {
		_, m, _ := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
		return strings.Contains(m, "failed")
	})
}

func TestAHeldWorkflowRunThatSucceedsAfterAResumeClearsItsHeldRequest(t *testing.T) {
	h := newHarness(t, "--stub-text", "All done.")
	issue := h.kata.Issue(t, h.proj, "Weekly report")
	h.kata.EditIssue(t, h.proj, issue.UID, "", "carol")
	wf := h.kata.CreateWorkflow(t, h.proj, "flow", workertest.Step{Key: "agent", Prompt: "Do it."}, workertest.Step{Key: "after", Command: "true"})
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flow on issue", Workflow: wf.UID, ExistingUID: issue.UID, Checkout: "repo"})
	uid, _ := h.killedAt("session", job)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the hold to be resumable", func() bool { s, ok := h.runStatus(r, uid); return ok && s.Resumable })
	h.eventually("carol to be told of the hold", func() bool {
		_, m, ok := h.kata.InboxRequest(t, h.proj, issue.UID, "carol")
		return ok && strings.Contains(m, "is held")
	})

	if resp := h.ask(worker.Request{Op: "resume", Run: uid}); !resp.OK {
		t.Fatalf("resume: %q", resp.Error)
	}
	h.eventually("the run to settle", func() bool { s, ok := h.runStatus(r, uid); return ok && s.State == "succeeded" && s.Pending == "" })
	h.eventually("the held request to be cleared", func() bool {
		_, _, ok := h.kata.InboxRequest(t, h.proj, issue.UID, "carol")
		return !ok
	})
}

func TestASettledRunsLeftoverHeldRequestDoesNotBlockANewRunsFailure(t *testing.T) {
	h := newHarness(t, "--stub-fail-when", "BREAK")
	r, uid, issueUID := heldOnExistingIssue(t, h)
	workerActor, _, _ := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); !resp.OK {
		t.Fatalf("abandon: %q", resp.Error)
	}
	h.eventually("the run to settle", func() bool { s, ok := h.runStatus(r, uid); return ok && !s.Held && s.Pending == "" })
	h.eventually("the held request to be cleared", func() bool {
		_, _, ok := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
		return !ok
	})
	// what a worker that never cleared a hold left behind
	if err := h.kata.Kata.Notify(context.Background(), h.proj.ID, workerActor, issueUID, "carol", "", "Run "+uid+" is held. Resume it."); err != nil {
		t.Fatal(err)
	}

	failing := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "failing", Prompt: "BREAK it.", ExistingUID: issueUID, Checkout: "repo"})
	if resp := h.ask(worker.Request{Op: "run", Job: failing.UID}); !resp.OK {
		t.Fatalf("run: %q", resp.Error)
	}
	h.eventually("carol to be told of the failure", func() bool {
		_, m, _ := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
		return strings.Contains(m, "failed")
	})
}

func TestAStillHeldRunsRequestIsNotReplacedByAnotherRunsFailure(t *testing.T) {
	h := newHarness(t, "--stub-fail-when", "BREAK")
	r, uid, issueUID := heldOnExistingIssue(t, h)

	failing := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "failing", Prompt: "BREAK it.", ExistingUID: issueUID, Checkout: "repo"})
	resp := h.ask(worker.Request{Op: "run", Job: failing.UID})
	if !resp.OK || resp.Run == nil {
		t.Fatalf("run: %q", resp.Error)
	}
	h.eventually("the failing run to settle", func() bool {
		s, ok := h.runStatus(r, resp.Run.RunUID)
		return ok && s.State == "failed" && s.Pending == ""
	})
	if _, m, _ := h.kata.InboxRequest(t, h.proj, issueUID, "carol"); !strings.HasPrefix(m, "Run "+uid+" ") || !strings.Contains(m, "is held") {
		t.Fatalf("carol's request is %q, want the still-held run's", m)
	}
}

func TestAnAbandonedRunsLeftoverRequestWhoseJournalRetentionRemovedDoesNotBlockANewFailure(t *testing.T) {
	h := newHarness(t, "--stub-fail-when", "BREAK")
	r, uid, issueUID := heldOnExistingIssue(t, h)
	workerActor, _, _ := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); !resp.OK {
		t.Fatalf("abandon: %q", resp.Error)
	}
	h.eventually("the run to settle", func() bool { s, ok := h.runStatus(r, uid); return ok && !s.Held && s.Pending == "" })
	h.eventually("the held request to be cleared", func() bool {
		_, _, ok := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
		return !ok
	})
	if err := h.kata.Kata.Notify(context.Background(), h.proj.ID, workerActor, issueUID, "carol", "", "Run "+uid+" is held. Resume it."); err != nil {
		t.Fatal(err)
	}
	// settled and free: the worker writes nothing more into the run folder, so the removal cannot race it
	h.journalSettled(uid)
	h.eventually("the run's slot to be free", func() bool { return r.w.Status().Projects[0].InUse == 0 })
	if err := os.RemoveAll(filepath.Join(h.dirs.Runs(), uid)); err != nil {
		t.Fatal(err)
	}

	failing := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "failing", Prompt: "BREAK it.", ExistingUID: issueUID, Checkout: "repo"})
	if resp := h.ask(worker.Request{Op: "run", Job: failing.UID}); !resp.OK {
		t.Fatalf("run: %q", resp.Error)
	}
	h.eventually("carol to be told of the failure", func() bool {
		_, m, _ := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
		return strings.Contains(m, "failed")
	})
}

func TestAHeldRequestIsClearedFromTheOwnerItWentToWhenTheIssueChangedOwnerDuringTheHold(t *testing.T) {
	h := newHarness(t, "--stub-text", "All done.")
	r, uid, issueUID := heldOnExistingIssue(t, h)
	h.kata.EditIssue(t, h.proj, issueUID, "", "dave")

	if resp := h.ask(worker.Request{Op: "resume", Run: uid}); !resp.OK {
		t.Fatalf("resume: %q", resp.Error)
	}
	h.eventually("the run to settle", func() bool { s, ok := h.runStatus(r, uid); return ok && s.State == "succeeded" && s.Pending == "" })
	h.eventually("carol's held request to be cleared", func() bool {
		_, _, ok := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
		return !ok
	})
}

func isIssueMetadataWrite(r *http.Request) bool {
	return r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/issues/") && strings.HasSuffix(r.URL.Path, "/metadata")
}

func TestAResumedRunsReviewRequestGoesToTheNewOwnerAndTheOldOwnersHeldRequestIsCleared(t *testing.T) {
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
	h.kata.EditIssue(t, h.proj, run.IssueUID, "", "dave")

	if resp := h.ask(worker.Request{Op: "resume", Run: uid}); !resp.OK {
		t.Fatalf("resume: %q", resp.Error)
	}
	h.eventually("the run to settle", func() bool { s, ok := h.runStatus(r, uid); return ok && s.State == "succeeded" && s.Pending == "" })
	h.eventually("dave to be asked for the review and carol's held request to be gone", func() bool {
		_, d, _ := h.kata.InboxRequest(t, h.proj, run.IssueUID, "dave")
		_, _, carol := h.kata.InboxRequest(t, h.proj, run.IssueUID, "carol")
		return strings.Contains(d, "needs review") && !carol
	})
}

func heldOnExistingIssueWith(t *testing.T, h *harness, stubOwner string) (r *running, uid, issueUID string) {
	t.Helper()
	issue := h.kata.Issue(t, h.proj, "Quota")
	h.kata.EditIssue(t, h.proj, issue.UID, "", stubOwner)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "quota", Prompt: "Do it.", ExistingUID: issue.UID, Checkout: "repo"})
	r = h.start(worker.Hooks{})
	h.admitting(r)
	uid = h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("the hold to be resumable", func() bool { s, ok := h.runStatus(r, uid); return ok && s.Resumable && s.Pending == "" })
	h.eventually(stubOwner+" to be told of the hold", func() bool {
		_, m, ok := h.kata.InboxRequest(t, h.proj, issue.UID, stubOwner)
		return ok && strings.Contains(m, "is held")
	})
	return r, uid, issue.UID
}

func TestARunHeldTwiceLeavesNeitherHoldRequestAfterItIsAbandoned(t *testing.T) {
	h := newHarness(t, "--stub-error-status", "429")
	r, uid, issueUID := heldOnExistingIssueWith(t, h, "carol")
	h.kata.EditIssue(t, h.proj, issueUID, "", "dave")
	if resp := h.ask(worker.Request{Op: "resume", Run: uid}); !resp.OK {
		t.Fatalf("resume: %q", resp.Error)
	}
	h.eventually("the second hold to be reported to dave", func() bool {
		s, ok := h.runStatus(r, uid)
		_, m, got := h.kata.InboxRequest(t, h.proj, issueUID, "dave")
		_, _, carol := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
		return ok && s.Attempt == 2 && s.Held && s.Resumable && s.Pending == "" && got && strings.Contains(m, "is held") && !carol
	})
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); !resp.OK {
		t.Fatalf("abandon: %q", resp.Error)
	}
	h.eventually("the run to settle", func() bool { s, ok := h.runStatus(r, uid); return ok && !s.Held && s.Pending == "" })
	h.eventually("both held requests to be gone", func() bool {
		_, _, carol := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
		_, _, dave := h.kata.InboxRequest(t, h.proj, issueUID, "dave")
		return !carol && !dave
	})
}

func TestARetriedClearOfAHoldRequestLeavesTheNewRequestWithTheSameWords(t *testing.T) {
	h := newHarness(t, "--stub-error-status", "429")
	r, uid, issueUID := heldOnExistingIssueWith(t, h, "carol")
	_, before, _ := h.kata.InboxRequest(t, h.proj, issueUID, "carol")

	// the first inbox write is the hold's clear: it fails once, and the notice after it finds its own words in the slot
	var failed atomic.Bool
	restore := h.kata.Intercept(isIssueMetadataWrite, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		if failed.CompareAndSwap(false, true) {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	})
	defer restore()
	if resp := h.ask(worker.Request{Op: "resume", Run: uid}); !resp.OK {
		t.Fatalf("resume: %q", resp.Error)
	}
	h.eventually("the clear to be retried and the report complete", func() bool {
		s, ok := h.runStatus(r, uid)
		return ok && s.Attempt == 2 && s.Held && s.Resumable && s.Pending == ""
	})
	if _, m, ok := h.kata.InboxRequest(t, h.proj, issueUID, "carol"); !ok || m != before {
		t.Fatalf("carol's request is %q (present %v), want %q", m, ok, before)
	}
}

func TestATransientFailureReadingAStaleRequestsRunKeepsTheNoticePendingUntilItIsDelivered(t *testing.T) {
	h := newHarness(t, "--stub-fail-when", "BREAK")
	r, uid, issueUID := heldOnExistingIssue(t, h)
	workerActor, _, _ := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); !resp.OK {
		t.Fatalf("abandon: %q", resp.Error)
	}
	h.eventually("the run to settle", func() bool { s, ok := h.runStatus(r, uid); return ok && !s.Held && s.Pending == "" })
	h.eventually("the held request to be cleared", func() bool {
		_, _, ok := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
		return !ok
	})
	if err := h.kata.Kata.Notify(context.Background(), h.proj.ID, workerActor, issueUID, "carol", "", "Run "+uid+" is held. Resume it."); err != nil {
		t.Fatal(err)
	}
	h.journalSettled(uid)
	h.eventually("the run's slot to be free", func() bool { return r.w.Status().Projects[0].InUse == 0 })
	if err := os.RemoveAll(filepath.Join(h.dirs.Runs(), uid)); err != nil {
		t.Fatal(err)
	}

	h.kata.Fail(func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/"+uid)
	})
	failing := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "failing", Prompt: "BREAK it.", ExistingUID: issueUID, Checkout: "repo"})
	resp := h.ask(worker.Request{Op: "run", Job: failing.UID})
	if !resp.OK || resp.Run == nil {
		t.Fatalf("run: %q", resp.Error)
	}
	h.eventually("kata to be asked about the stale request's run and fail", func() bool { return h.kata.Requests(uid) > 0 })
	h.eventually("the failing run to settle with its notice pending", func() bool {
		s, ok := h.runStatus(r, resp.Run.RunUID)
		return ok && s.State == "failed" && s.Pending != ""
	})
	time.Sleep(200 * time.Millisecond)
	if s, _ := h.runStatus(r, resp.Run.RunUID); s.Pending == "" {
		t.Fatal("the notice was counted as delivered while kata could not say whether the stale run is over")
	}
	if _, m, _ := h.kata.InboxRequest(t, h.proj, issueUID, "carol"); strings.Contains(m, "failed") {
		t.Fatalf("carol's request is %q before kata answered", m)
	}
	h.kata.Heal()
	h.eventually("carol to be told of the failure", func() bool {
		_, m, _ := h.kata.InboxRequest(t, h.proj, issueUID, "carol")
		return strings.Contains(m, "failed")
	})
}
