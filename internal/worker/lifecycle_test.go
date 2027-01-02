package worker_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

type answer struct {
	resp worker.Response
	err  error
}

// askAsync sends req from its own goroutine, for tests that hold the worker mid-request.
func (h *harness) askAsync(req worker.Request) <-chan answer {
	out := make(chan answer, 1)
	go func() {
		resp, err := worker.Ask(context.Background(), h.dirs, req)
		out <- answer{resp, err}
	}()
	return out
}

func isRunRead(r *http.Request) bool {
	return r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/cron/runs/")
}

func isIssueRead(r *http.Request) bool {
	_, ref, ok := strings.Cut(r.URL.Path, "/issues/")
	return r.Method == http.MethodGet && ok && !strings.Contains(ref, "/")
}

func isJobList(r *http.Request) bool {
	return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/cron/jobs")
}

// Run now reads the Project's jobs again before it prepares anything, so an edit the event stream has not delivered
// yet is the definition the run is frozen with.
func TestRunNowUsesTheJobsDefinitionAsKataHoldsItNow(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Old prompt.", Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the job to be known", func() bool { return r.w.Status().Projects[0].AdapterJobs == 1 })
	h.kata.ReplaceJob(t, h.proj, job, workertest.Job{Name: "review", Prompt: "New prompt.", Checkout: "repo"})

	resp := h.ask(worker.Request{Op: "run", Job: job.UID})
	if !resp.OK {
		t.Fatalf("run: %q", resp.Error)
	}
	h.settled(resp.Run.RunUID)
	if got := h.launches(); len(got) != 1 || !strings.Contains(got[0]["prompt"].(string), "New prompt.") || strings.Contains(got[0]["prompt"].(string), "Old prompt.") {
		t.Fatalf("the run was prepared from the cached definition: %v", got)
	}
}

func TestRunNowIsRefusedWhenTheProjectsJobsCannotBeRefreshed(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the job to be known", func() bool { return r.w.Status().Projects[0].AdapterJobs == 1 })
	h.kata.Fail(isJobList)
	defer h.kata.Heal()

	resp := h.ask(worker.Request{Op: "run", Job: job.UID})
	if resp.OK || !strings.Contains(resp.Error, "refresh") {
		t.Fatalf("run with an unreadable job list: ok=%v %q", resp.OK, resp.Error)
	}
	runs, err := h.kata.Kata.Runs(context.Background(), h.proj.ID)
	if shown := r.w.Status().Runs; err != nil || len(shown) != 0 || len(runs) != 0 || len(h.launches()) != 0 {
		t.Fatalf("a refused request left %d runs shown, %d in kata (%v) and %d launches", len(shown), len(runs), err, len(h.launches()))
	}
}

// A job event whose listing fails keeps the job list out of date: it is read again after the debounce, not at the next periodic
// refresh minutes later, and a listing that keeps failing is tried less and less often. The clock stands still between steps,
// so the worker lists only when the test moves it.
func TestAJobEventWhoseListingFailsListsAgainWithABackoff(t *testing.T) {
	h := newHarness(t)
	h.kata.CreateJob(t, h.proj, workertest.Job{Name: "first", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the first job to be known", func() bool { return r.w.Status().Projects[0].AdapterJobs == 1 })
	h.kata.CreateJob(t, h.proj, workertest.Job{Name: "second", Prompt: "Do it.", Checkout: "repo"})
	var failed atomic.Int32
	var firstFailAt atomic.Pointer[time.Time]
	h.kata.Fail(func(req *http.Request) bool {
		if !isJobList(req) {
			return false
		}
		if failed.Add(1) == 1 {
			at := h.clock.Now()
			firstFailAt.Store(&at)
		}
		return true
	})
	// The event reaches the worker whenever the stream delivers it, and the clock stands still until it has: the worker lists
	// once it has taken the event and the debounce has passed, which this moves in small steps until that listing fails.
	h.eventually("the listing the event asks for to fail", func() bool { return firstFailAt.Load() != nil })
	// A minute of failures in 3 s steps: at 2, 4, 8, 16 and 32 s apart that is about 5 listings, not one per step. The steps
	// go on until a second listing has come (it is waited for, not timed), and a slow loop that coalesces steps only lists less.
	step := func() {
		time.Sleep(20 * time.Millisecond)
		h.clock.Advance(3 * time.Second)
	}
	for range 20 {
		step()
	}
	// The clock is bounded too: a failed listing is tried again within about a minute, not at the refresh a quarter of an
	// hour on, which real-time steps would reach in seconds.
	for deadline := time.Now().Add(eventuallyLimit); failed.Load() < 2; step() {
		if time.Now().After(deadline) || h.clock.Now().Sub(*firstFailAt.Load()) > 2*time.Minute {
			t.Fatalf("a minute of failing listings tried %d times, the second not within 2 minutes of the first, want a few that back off", failed.Load())
		}
	}
	if n := failed.Load(); n > 7 {
		t.Fatalf("a minute of failing listings tried %d times, want a few that back off", n)
	}
	h.kata.Heal()
	if n := r.w.Status().Projects[0].AdapterJobs; n != 1 {
		t.Fatalf("%d jobs known while the listing failed, want 1", n)
	}
	// The next listing is at most the backoff away on the clock (under 4 minutes), not the refresh a quarter of an hour on; it
	// is reached in steps the loop can act on, not one jump.
	healedAt := h.clock.Now()
	for deadline := time.Now().Add(eventuallyLimit); r.w.Status().Projects[0].AdapterJobs != 2; step() {
		if time.Now().After(deadline) || h.clock.Now().Sub(healedAt) > 4*time.Minute {
			t.Fatal("the second job was not known within 4 minutes of the clock after the listing healed")
		}
	}
}

// A notify job has no readiness requirement: its Issue being closed is no reason to refuse it.
func TestANotifyJobOnAClosedIssueStillNotifies(t *testing.T) {
	h := newHarness(t)
	issue := h.kata.Issue(t, h.proj, "Weekly")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "nudge", ExistingUID: issue.UID, Notify: &workertest.Notify{Recipient: "bob", Message: "Still due"}})
	h.kata.CloseIssue(t, h.proj, issue.UID)
	r := h.start(worker.Hooks{})
	h.admitting(r)

	resp := h.ask(worker.Request{Op: "run", Job: job.UID})
	if !resp.OK {
		t.Fatalf("run: %q", resp.Error)
	}
	if run := h.settled(resp.Run.RunUID); run.Status != "succeeded" {
		t.Fatalf("run %+v", run)
	}
	if _, message, ok := h.kata.InboxRequest(t, h.proj, issue.UID, "bob"); !ok || message != "Still due" {
		t.Fatalf("inbox request %q (present %v)", message, ok)
	}
}

// With room for two runs, two requests for a job that forbids overlap arriving together admit one: the check and
// the journal that closes the gate are one step.
func TestTwoRequestsForAJobThatForbidsOverlapAdmitOne(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	h.capacity("2")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", Overlap: "forbid"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the job to be known", func() bool { return r.w.Status().Projects[0].AdapterJobs == 1 })

	gate := h.kata.Hold(isRunRead)
	first := h.askAsync(worker.Request{Op: "run", Job: job.UID})
	<-gate.Arrived
	second := h.askAsync(worker.Request{Op: "run", Job: job.UID})
	select {
	case <-gate.Arrived: // without the fix the second request is past the gate check too
	case <-time.After(300 * time.Millisecond):
	}
	gate.Open()
	a, b := <-first, <-second
	if a.err != nil || b.err != nil {
		t.Fatal(a.err, b.err)
	}
	if a.resp.OK == b.resp.OK {
		t.Fatalf("both answered ok=%v: %q %q", a.resp.OK, a.resp.Error, b.resp.Error)
	}
	h.eventually("the one run to start", func() bool { return len(h.launches()) == 1 })
	runs, err := h.kata.Kata.Runs(context.Background(), h.proj.ID)
	if shown := r.w.Status().Runs; err != nil || len(shown) != 1 || len(runs) != 1 || len(h.launches()) != 1 {
		t.Fatalf("%d runs shown, %d in kata (%v) and %d launches, want one run", len(shown), len(runs), err, len(h.launches()))
	}
}

// When the runs folder cannot be scanned an unsettled run may be hidden in it, so the overlap gate of a job that
// forbids overlap reads closed and the refusal says the runs cannot be read.
func TestTheOverlapGateReadsClosedWhenTheRunsCannotBeScanned(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", Overlap: "forbid"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the job to be known", func() bool { return r.w.Status().Projects[0].AdapterJobs == 1 })

	if err := os.RemoveAll(h.dirs.Runs()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.dirs.Runs(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	resp := h.ask(worker.Request{Op: "run", Job: job.UID})
	if resp.OK || !strings.Contains(resp.Error, "cannot be read") {
		t.Fatalf("response %+v, want a refusal because the runs cannot be read", resp)
	}
	if n := len(h.launches()); n != 0 {
		t.Fatalf("%d launches, want none", n)
	}
}

// Two resumes of one hold arriving together accept one; the one that lost never gives back the slot the winner took.
func TestTwoResumesOfOneHoldLeaveTheWinnersSlotAlone(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	h.capacity("2")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	uid, _ := h.killedAt("session", job)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.settled(uid)
	h.eventually("the hold to be resumable", func() bool { s, ok := h.runStatus(r, uid); return ok && s.Resumable })

	gate := h.kata.Hold(isIssueRead)
	first := h.askAsync(worker.Request{Op: "resume", Run: uid})
	<-gate.Arrived
	second := h.askAsync(worker.Request{Op: "resume", Run: uid})
	select {
	case <-gate.Arrived: // without the fix the second request is past its refusal check too
	case <-time.After(300 * time.Millisecond):
	}
	// Whichever request got the run first is held at the gate; the other waits its turn or is refused.
	var got []answer
	a, b := first, second
	for range 2 {
		gate.Release()
		select {
		case r := <-a:
			got, a = append(got, r), nil
		case r := <-b:
			got, b = append(got, r), nil
		}
	}
	accepted := 0
	for _, r := range got {
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.resp.OK {
			accepted++
		} else if !strings.Contains(r.resp.Error, "not held") {
			t.Fatalf("the refused resume says %q, want the not-held reason", r.resp.Error)
		}
	}
	if accepted != 1 {
		t.Fatalf("%d of two resumes of one hold were accepted, want exactly one", accepted)
	}
	gate.Open()
	if got := r.w.Status().Projects[0].InUse; got != 1 {
		t.Fatalf("the resumed run holds %d slots, want 1", got)
	}
}

// Looking for a held run's process can take seconds. A resume accepted meanwhile binds a slot, which the late answer must not
// free, and starts the agent without waiting for the next pass.
func TestAResumeWhileTheHeldRunsProcessIsLookedForKeepsItsSlot(t *testing.T) {
	for _, who := range []string{"the retry pass", "the drive that held it"} {
		t.Run(who, func(t *testing.T) {
			h := newHarness(t, "--stub-hang")
			h.capacity("2")
			job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
			uid, _ := h.killedAt("session", job)

			var present, armed atomic.Bool
			present.Store(true)
			asked, answer := make(chan struct{}), make(chan struct{})
			look := func() {
				present.Store(false)
				armed.Store(true)
			}
			r := h.start(worker.Hooks{
				AfterSave: func(point string, _ *worker.Journal) error {
					if point == "settled" && who == "the drive that held it" {
						look()
					}
					return nil
				},
				GroupProof: func(*worker.LaunchRecord) (worker.GroupProof, bool) {
					if armed.CompareAndSwap(true, false) {
						close(asked)
						<-answer
					}
					if present.Load() {
						return worker.GroupProof{State: worker.GroupPresent}, true
					}
					return worker.GroupProof{State: worker.GroupGone}, true
				},
			})
			if who == "the retry pass" {
				h.admitting(r)
				h.journalSettled(uid)
				h.eventually("the drive to end", func() bool { return r.w.Status().InFlight == 0 && h.status(r).InUse == 1 })
				look()
			}
			h.eventually("the held run's process to be looked for", func() bool {
				select {
				case <-asked:
					return true
				default:
					return false
				}
			})
			if resp := h.ask(worker.Request{Op: "resume", Run: uid}); !resp.OK {
				t.Fatalf("resume: %q", resp.Error)
			}
			close(answer)
			h.within("the agent to start", func() bool { return len(h.launches()) == 2 })
			time.Sleep(200 * time.Millisecond) // the late answer has been taken
			if n := h.status(r).InUse; n != 1 {
				t.Fatalf("the resumed run holds %d slots, want 1", n)
			}
		})
	}
}

func TestACancelThatMeetsAFailureToStartEndsTheRunCancelled(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo",
		Inputs: map[string]any{"target": map[string]any{"type": "string", "required": true}}, InputValues: map[string]any{"target": "x"}})
	var r *running
	var once sync.Once
	var failed error
	h.kata.Intercept(func(q *http.Request) bool { return strings.HasSuffix(q.URL.Path, "/inputs") }, func(w http.ResponseWriter, q *http.Request, next http.Handler) {
		once.Do(func() { // the run was read without the cancel, and its checkout goes away
			_, abandoned := r.w.Abandon(context.Background(), r.w.Status().Runs[0].UID, "ann")
			failed = errors.Join(abandoned, os.Rename(h.repo, h.repo+"-gone"))
		})
		next.ServeHTTP(w, q)
	})
	r = h.start(worker.Hooks{})
	h.admitting(r)
	run := h.settled(h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID)
	if failed != nil {
		t.Fatal(failed)
	}
	if run.Status != "cancelled" || !strings.HasPrefix(run.Summary, "abandoned by ann") {
		t.Fatalf("the run is %q: %q; want it cancelled by ann", run.Status, run.Summary)
	}
}

// A client that connects and says nothing must not keep the worker from stopping.
func TestAnIdleControlConnectionDoesNotDelayShutdown(t *testing.T) {
	h := newHarness(t)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	conn, err := new(net.Dialer).DialContext(t.Context(), "unix", h.dirs.Socket())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	time.Sleep(50 * time.Millisecond) // the worker has accepted it
	r.cancel()
	select {
	case <-r.ended:
	case <-time.After(eventuallyLimit): // under the two minutes a silent connection is held for
		t.Fatal("the worker was still running after it was asked to stop, held by an idle connection")
	}
}

// within polls cond in real time without moving the manual clock, for tests that must not let virtual time pass.
func (h *harness) within(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(eventuallyLimit)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.t.Fatalf("timed out waiting for %s", what)
}

func (h *harness) kataRun(uid string) cronjob.Run {
	run, _ := h.kata.Kata.ShowRun(context.Background(), h.proj.ID, uid)
	return run
}

// A run that is running can be abandoned: its process is stopped and kata records it cancelled, with who and why.
func TestAbandoningARunningRunStopsItAndRecordsItCancelled(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", Overlap: "forbid"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("the run to be running and abandonable", func() bool { s, ok := h.runStatus(r, uid); return ok && s.State == "running" && s.Abandonable })

	resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"})
	if !resp.OK || resp.Transition == nil || resp.Transition.State != "cancelling" {
		t.Fatalf("abandon of a running run: %+v", resp)
	}
	if again := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "bob"}); again.OK {
		t.Fatalf("a second abandon of a run already being cancelled was accepted: %+v", again)
	}
	run := h.settled(uid)
	if run.Status != "cancelled" || !strings.HasPrefix(run.Summary, "abandoned by ann (was running)") || run.EndedAt == nil {
		t.Fatalf("run %+v", run)
	}
	h.eventually("the abandon comment", func() bool { return count(h.issueOf(run).Comments, "The run was abandoned: abandoned by ann") == 1 })
	h.eventually("the slot and the overlap gate to be free", func() bool { return r.w.Status().Projects[0].InUse == 0 })
	if next := h.ask(worker.Request{Op: "run", Job: job.UID}); !next.OK {
		t.Fatalf("after the cancel a new run is refused: %q", next.Error)
	}
}

func TestAbandoningARunningWorkflowSkipsItsRemainingSteps(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	_, job := h.workflowJob("pipeline",
		workertest.Step{Key: "agent", Prompt: "Wait."},
		workertest.Step{Key: "ship", Command: "echo shipped >> order.txt", After: []string{"agent"}},
	)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.runWorkflow(r, job)
	h.eventually("the run to be abandonable", func() bool { s, ok := h.runStatus(r, uid); return ok && s.State == "running" && s.Abandonable })
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); !resp.OK {
		t.Fatalf("abandon: %q", resp.Error)
	}
	run := h.settled(uid)
	if run.Status != "cancelled" {
		t.Fatalf("run %q: %q", run.Status, run.Summary)
	}
	if got := h.lines("order.txt"); len(got) != 0 {
		t.Fatalf("the step after the cancelled one ran: %v", got)
	}
}

// A workflow's expiry runs from when its run is prepared: a run that waited longer than its timeout is out of time
// before its first step starts.
func TestAWorkflowRunsExpiryStartsAtPreparationNotAtItsFirstStep(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	wf := h.kata.CreateWorkflow(t, h.proj, "slow", workertest.Step{Key: "agent", Prompt: "Wait."})
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "slow job", Workflow: wf.UID, Checkout: "repo", Timeout: 3600})
	uid, _ := h.killedAt("prepared", job)

	h.clock.Advance(2 * time.Hour)
	h.start(worker.Hooks{})
	h.within("the run to time out without any further time passing", func() bool { return h.kataRun(uid).Status == "failed" })
	if run := h.kataRun(uid); !strings.Contains(run.Summary, "timed out") {
		t.Fatalf("run %+v", run)
	}
}

// An accepted resume gets one fresh expiry from its acceptance: a resume that waited longer than the timeout before
// the agent started is out of time at once.
func TestAResumesExpiryStartsWhenItIsAccepted(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	wf := h.kata.CreateWorkflow(t, h.proj, "slow", workertest.Step{Key: "agent", Prompt: "Wait."})
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "slow job", Workflow: wf.UID, Checkout: "repo", Timeout: 3600})
	uid, _ := h.killedAt("session", job)

	c := newCrash("resume-accepted")
	second := h.start(c.hooks())
	h.admitting(second)
	h.settled(uid)
	h.eventually("the hold to be resumable", func() bool { s, ok := h.runStatus(second, uid); return ok && s.Resumable })
	_ = h.ask(worker.Request{Op: "resume", Run: uid})
	c.wait(t)
	second.stop()

	h.clock.Advance(2 * time.Hour)
	h.start(worker.Hooks{})
	h.within("the resumed run to time out without any further time passing", func() bool { return h.kataRun(uid).Status == "failed" })
}

// An attempt a resume continued and the one that finished the run both count: kata's tokens are their sum.
func TestTokenUsageSumsTheAttemptsOfAResumedRun(t *testing.T) {
	h := newHarness(t, "--stub-linger-first")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	c := newCrash("session")
	r := h.start(c.hooks())
	h.admitting(r)
	_ = h.ask(worker.Request{Op: "run", Job: job.UID})
	uid := c.wait(t)
	h.eventually("the agent to finish its turn", func() bool {
		raw, _ := os.ReadFile(filepath.Join(h.dirs.Runs(), uid, "output.jsonl"))
		return strings.Contains(string(raw), `"agent_end"`)
	})
	r.stop()

	restarted := h.start(worker.Hooks{})
	h.admitting(restarted)
	h.eventually("the hold to be resumable", func() bool { s, ok := h.runStatus(restarted, uid); return ok && s.Resumable })
	if resp := h.ask(worker.Request{Op: "resume", Run: uid}); !resp.OK {
		t.Fatalf("resume: %q", resp.Error)
	}
	h.eventually("the resumed run to succeed", func() bool { return h.kataRun(uid).Status == "succeeded" })
	run := h.kataRun(uid)
	if run.InputTokens == nil || *run.InputTokens != 20 || run.OutputTokens == nil || *run.OutputTokens != 4 {
		t.Fatalf("tokens %v in, %v out; the stub's two attempts used 10 and 2 each", deref(run.InputTokens), deref(run.OutputTokens))
	}
}

func deref(n *int64) any {
	if n == nil {
		return nil
	}
	return *n
}

// A step that failed and was retried used tokens in both attempts.
func TestTokenUsageSumsTheRetriesOfAWorkflowStep(t *testing.T) {
	h := newHarness(t, "--stub-fail-once-when", "FLAKY")
	_, job := h.workflowJob("recovering", workertest.Step{Key: "agent", Prompt: "FLAKY task.", Retries: 1})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	run := h.settled(h.runWorkflow(r, job))
	if run.Status != "succeeded" || run.InputTokens == nil || *run.InputTokens != 20 || run.OutputTokens == nil || *run.OutputTokens != 4 {
		t.Fatalf("run %q tokens %v in, %v out; the failed attempt and its retry used 10 and 2 each", run.Status, deref(run.InputTokens), deref(run.OutputTokens))
	}
}

// Old settled, fully reported runs are removed daily; held runs and recent ones stay.
func TestSettledRunsOlderThanTwoWeeksAreRemovedAndHeldOnesStay(t *testing.T) {
	h := newHarness(t)
	h.config = strings.Replace(h.config, "name = \"demo\"\n", "name = \"demo\"\nsecrets = [\"token\"]\n", 1) + "[secrets]\ntoken = { env = \"TK_NEVER_SET\" }\n"
	_ = os.WriteFile(h.dirs.ConfigPath(), []byte(h.config), 0o600)
	h.capacity("3")
	ok := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "fine", Prompt: "Do it.", Checkout: "repo"})
	needs := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "needs secret", Prompt: "Do it.", Secrets: map[string]string{"STUB_SECRET": "token"}})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	reported := func(uid string) bool {
		s, found := h.runStatus(r, uid)
		return found && s.Pending == "" && (s.State == "succeeded" || s.Held)
	}
	old := h.ask(worker.Request{Op: "run", Job: ok.UID}).Run.RunUID
	held := h.ask(worker.Request{Op: "run", Job: needs.UID}).Run.RunUID
	h.eventually("both runs to be reported", func() bool { return reported(old) && reported(held) })
	h.journalSettled(old) // the sweep removes only what is settled; the clock must not jump before then

	h.clock.Advance(10 * 24 * time.Hour)
	recent := h.ask(worker.Request{Op: "run", Job: ok.UID}).Run.RunUID
	h.eventually("the recent run to be reported", func() bool { return reported(recent) })
	h.clock.Advance(5 * 24 * time.Hour) // the first run is now 15 days old, the recent one 5

	exists := func(uid string) bool { _, err := os.Stat(filepath.Join(h.dirs.Runs(), uid)); return err == nil }
	h.within("the 15-day-old run to be removed", func() bool { return !exists(old) })
	if !exists(recent) || !exists(held) {
		t.Fatalf("the recent run (%v) or the held run (%v) was removed", exists(recent), exists(held))
	}
}

// journalSettled waits until the run's journal is settled: reported and closed, which is when the removal sweep may
// take it. A status with nothing pending is not enough, as it reads the same before the report is planned.
func (h *harness) journalSettled(uid string) {
	h.t.Helper()
	h.eventually("the journal of "+uid+" to be settled", func() bool {
		j, err := worker.NewStore(h.dirs, worker.Hooks{}).Load(uid)
		return err == nil && j.Phase == worker.PhaseSettled
	})
}

// jumpingClock moves the clock by jump just before it hands out its second daily timer, the way an Advance lands
// between a sweep reading the clock and the sweep arming its next wake.
type jumpingClock struct {
	*workertest.ManualClock
	jump  time.Duration
	daily atomic.Int64
}

func (c *jumpingClock) After(d time.Duration) <-chan time.Time {
	if d == 24*time.Hour && c.daily.Add(1) == 2 {
		c.ManualClock.Advance(c.jump)
	}
	return c.ManualClock.After(d)
}

// A clock jump that lands while the sweep is between its look and its next wake must not skip the day: the run that
// the jump made old enough is still removed.
func TestAClockJumpDuringTheRemovalSweepDoesNotSkipTheDay(t *testing.T) {
	h := newHarness(t)
	jc := &jumpingClock{ManualClock: h.clock, jump: 5 * 24 * time.Hour}
	ok := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "fine", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{}, func(o *worker.Options) { o.Clock = jc })
	h.admitting(r)
	old := h.ask(worker.Request{Op: "run", Job: ok.UID}).Run.RunUID
	h.journalSettled(old)
	h.within("the first sweep to arm its timer", func() bool { return jc.daily.Load() >= 1 })

	h.clock.Advance(10 * 24 * time.Hour) // wakes the sweep; it looks at day 10, then the jump takes the clock to day 15
	h.within("the 15-day-old run to be removed", func() bool {
		_, err := os.Stat(filepath.Join(h.dirs.Runs(), old))
		return err != nil
	})
}

// A run kata shows as running for this executor but whose folder is gone is never rerun; abandon records it unknown
// "local state lost" and comments on its Issue, and the doctor points at that.
func TestAbandoningARunWhoseLocalStateIsLostRecordsItUnknown(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	uid, _ := h.killedAt("session", job)
	if err := os.RemoveAll(filepath.Join(h.dirs.Runs(), uid)); err != nil {
		t.Fatal(err)
	}
	r := h.start(worker.Hooks{})
	h.admitting(r)

	report := worker.Doctor(context.Background(), worker.DoctorOptions{Dirs: h.dirs, Kata: h.kata.Kata, Clock: h.clock})
	if !strings.Contains(report.String(), "tern-kata worker abandon "+uid) {
		t.Fatalf("the doctor does not name the way out:\n%s", report)
	}
	resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"})
	if !resp.OK || resp.Transition == nil || resp.Transition.State != "unknown" {
		t.Fatalf("abandon of a lost run: %+v", resp)
	}
	run := h.kataRun(uid)
	if run.Status != "unknown" || run.Summary != "local state lost" {
		t.Fatalf("kata holds %q %q", run.Status, run.Summary)
	}
	if c := h.issueOf(run).Comments; len(c) != 1 || !strings.Contains(c[0], "local state lost") {
		t.Fatalf("comments %q", c)
	}
	if again := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); !again.OK || len(h.issueOf(run).Comments) != 1 {
		t.Fatalf("abandoning again must change nothing: %+v", again)
	}
	if after := worker.Doctor(context.Background(), worker.DoctorOptions{Dirs: h.dirs, Kata: h.kata.Kata, Clock: h.clock}); strings.Contains(after.String(), uid) {
		t.Fatalf("the doctor still lists the settled run:\n%s", after)
	}
	if n := len(h.launches()); n != 1 {
		t.Fatalf("the agent was started %d times, want only the original launch", n)
	}
}

// A damaged journal sits in quarantine, vetoing its uid. Abandon acknowledges it (and settles what kata shows); the
// folder stays, and the doctor stops calling it a problem.
func TestAbandoningAQuarantinedRunAcknowledgesItAndKeepsItsFolder(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	uid, _ := h.killedAt("started", job)
	if err := os.WriteFile(filepath.Join(h.dirs.Runs(), uid, "run.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the damaged journal to be quarantined", func() bool { return len(r.w.Status().Quarantined) == 1 })
	if s := r.w.Status(); s.Projects[0].InUse != 0 || len(s.QuarantinedSlots) != 0 { // nothing is known of its process
		t.Fatalf("a journal damaged before the start takes a slot: %+v", s)
	}

	opts := worker.DoctorOptions{Dirs: h.dirs, Kata: h.kata.Kata, Clock: h.clock}
	if before := worker.Doctor(context.Background(), opts); before.Problems() == 0 || !strings.Contains(before.String(), "tern-kata worker abandon "+uid) {
		t.Fatalf("the doctor must flag the quarantine and name abandon:\n%s", before)
	}
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); !resp.OK {
		t.Fatalf("abandon of a quarantined run: %q", resp.Error)
	}
	if run := h.kataRun(uid); run.Status != "unknown" || run.Summary != "local state lost" {
		t.Fatalf("kata holds %q %q", run.Status, run.Summary)
	}
	if _, err := os.Stat(filepath.Join(h.dirs.State, "quarantine", "runs", uid)); err != nil {
		t.Fatalf("the quarantined folder must stay: %v", err)
	}
	after := worker.Doctor(context.Background(), opts)
	if after.Problems() != 0 || !strings.Contains(after.String(), "acknowledged by ann") {
		t.Fatalf("after the acknowledgement:\n%s", after)
	}
	if got := r.w.Status().Quarantined; len(got) != 0 {
		t.Fatalf("status still nags about %v", got)
	}
}
