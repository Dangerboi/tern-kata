package worker_test

import (
	"context"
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

// startedRun requests job and waits until its agent runs.
func (h *harness) startedRun(r *running, job cronjob.Job) string {
	h.t.Helper()
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("the agent to start", func() bool {
		return h.isRunning(r, uid)
	})
	return uid
}

func (h *harness) exits(r *running) {
	h.t.Helper()
	h.eventually("the worker to exit", func() bool {
		select {
		case <-r.ended:
			return true
		default:
			return false
		}
	})
	if err := <-r.done; err != nil {
		h.t.Fatalf("the worker exited with %v", err)
	}
}

// release lets the agent holding on --stub-wait-for file end its turn.
func release(t *testing.T, file string) {
	t.Helper()
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAnIdleStopLetsTheRunFinishRefusesNewWorkAndThenExits(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "release")
	h := newHarness(t, "--stub-wait-for", gate)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "slow", Prompt: "Do it."})
	r := h.start(worker.Hooks{}, func(o *worker.Options) { o.Supervisor = worker.SupervisorTern })
	h.admitting(r)
	uid := h.startedRun(r, job)

	resp := h.ask(worker.Request{Op: "stop"})
	if !resp.OK || resp.Stop == nil || resp.Stop.Mode != "idle" || resp.Stop.InFlight != 1 || !resp.Stop.Restarts {
		t.Fatalf("stop: %+v", resp)
	}
	if got := r.w.Status().String(); !strings.Contains(got, "Stopping") || !strings.Contains(got, "waiting for 1 run") {
		t.Fatalf("status does not say it is stopping:\n%s", got)
	}
	if refused := h.ask(worker.Request{Op: "run", Job: job.UID}); refused.OK || refused.Error != "the worker is stopping" {
		t.Fatalf("a run request during the drain: %+v", refused)
	}
	if refused := h.ask(worker.Request{Op: "resume", Run: uid}); refused.OK || refused.Error != "the worker is stopping" {
		t.Fatalf("a resume during the drain: %+v", refused)
	}
	release(t, gate)
	if run := h.settled(uid); run.Status != "succeeded" {
		t.Fatalf("the run in flight ended %q: %q", run.Status, run.Summary)
	}
	h.exits(r)
}

// A run whose agent finished but whose report kata refused for now is still owed: the drain waits for the report
// retry to settle it.
func TestAnIdleStopWaitsForARunWhoseReportKataRefusedUntilItIsSettled(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "release")
	h := newHarness(t, "--stub-wait-for", gate)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "slow", Prompt: "Do it."})
	r := h.start(worker.Hooks{}, func(o *worker.Options) { o.Supervisor = worker.SupervisorTern })
	h.admitting(r)
	uid := h.startedRun(r, job)

	var refused atomic.Int32
	restore := h.kata.Intercept(func(q *http.Request) bool {
		return q.Method != http.MethodGet && strings.Contains(q.URL.Path, "/cron/runs/")
	}, func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		refused.Add(1)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	})
	if resp := h.ask(worker.Request{Op: "stop"}); !resp.OK || resp.Stop.InFlight != 1 || !strings.Contains(r.w.Status().String(), "waiting for 1 run") {
		t.Fatalf("stop: %+v", resp)
	}
	release(t, gate)
	h.eventually("the report to be refused and retried", func() bool { return refused.Load() >= 2 })
	select {
	case <-r.ended:
		t.Fatal("the drain ended while kata did not hold the run settled")
	default:
	}
	if rs, ok := h.runStatus(r, uid); !ok || rs.Pending == "" {
		t.Fatalf("the run shows %+v (shown %v), want a report still pending", rs, ok)
	}
	if run, err := h.kata.Kata.ShowRun(context.Background(), h.proj.ID, uid); err != nil || run.Status != "running" {
		t.Fatalf("kata holds the run %q (%v), want running while its report is refused", run.Status, err)
	}
	restore()
	if run := h.settled(uid); run.Status != "succeeded" {
		t.Fatalf("the run ended %q: %q", run.Status, run.Summary)
	}
	h.exits(r)
	if run, err := h.kata.Kata.ShowRun(context.Background(), h.proj.ID, uid); err != nil || run.Status != "succeeded" {
		t.Fatalf("the worker exited with kata holding the run %q (%v)", run.Status, err)
	}
}

// A run request that passed the stopping check but has not reached its run goroutine holds an idle stop.
func TestAnIdleStopAskedWhileARunIsBeingAdmittedWaitsForThatRun(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "quick", Prompt: "Do it."})
	atPrepared, proceed := make(chan struct{}), make(chan struct{})
	var once sync.Once
	r := h.start(worker.Hooks{AfterSave: func(point string, _ *worker.Journal) error {
		if point == "prepared" {
			once.Do(func() { close(atPrepared); <-proceed })
		}
		return nil
	}})
	h.admitting(r)
	requested := h.askAsync(worker.Request{Op: "run", Job: job.UID})
	<-atPrepared

	resp := h.ask(worker.Request{Op: "stop"})
	if !resp.OK || resp.Stop.InFlight != 1 || !strings.Contains(r.w.Status().String(), "waiting for 1 run") {
		t.Fatalf("stop: %+v", resp)
	}
	select {
	case <-r.ended:
		t.Fatal("the idle stop ended the worker while a run was being admitted")
	case <-time.After(200 * time.Millisecond):
	}
	close(proceed)
	accepted := <-requested
	if !accepted.resp.OK {
		t.Fatalf("the run request: %+v", accepted.resp)
	}
	if run := h.settled(accepted.resp.Run.RunUID); run.Status != "succeeded" {
		t.Fatalf("the run ended %q: %q", run.Status, run.Summary)
	}
	h.exits(r)
}

// A run the last worker left owing its report holds an idle stop asked before the Project has even resolved.
func TestAnIdleStopAskedAtOnceWaitsForTheReportTheLastWorkerOwed(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	uid, _ := h.killedAt("finished", job)

	slow := make(chan struct{})
	h.kata.Intercept(func(q *http.Request) bool {
		return q.Method == http.MethodGet && strings.HasSuffix(q.URL.Path, "/projects")
	}, func(w http.ResponseWriter, q *http.Request, next http.Handler) {
		select {
		case <-slow:
			next.ServeHTTP(w, q)
		case <-q.Context().Done():
		}
	})
	r := h.start(worker.Hooks{})
	resp := h.ask(worker.Request{Op: "stop"})
	if !resp.OK || resp.Stop.InFlight != 1 || !strings.Contains(r.w.Status().String(), "waiting for 1 run") {
		t.Fatalf("stop: %+v", resp)
	}
	select {
	case <-r.ended:
		t.Fatal("the idle stop ended the worker with a report still owed")
	case <-time.After(200 * time.Millisecond):
	}
	close(slow)
	if run := h.settled(uid); run.Status != "succeeded" {
		t.Fatalf("the owed run ended %q: %q", run.Status, run.Summary)
	}
	h.exits(r)
}

// Nothing can go on in a Project kata does not answer for, so a stop leaves its runs to the next start. No time passes: the
// Project would be looked up again only later.
func TestAnIdleStopDoesNotWaitForARunInAProjectKataCannotResolve(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	uid, _ := h.killedAt("admitted", job)
	heal := h.kata.Intercept(func(q *http.Request) bool {
		return q.Method == http.MethodGet && strings.HasSuffix(q.URL.Path, "/projects")
	}, func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		http.Error(w, `{"error":{"message":"busy"}}`, http.StatusServiceUnavailable)
	})
	r := h.start(worker.Hooks{})
	h.eventually("the Project to be unresolved", func() bool { return strings.Contains(h.status(r).Why, "kata could not be asked") })
	time.Sleep(100 * time.Millisecond) // the loop waits before it asks again
	if resp := h.ask(worker.Request{Op: "stop"}); !resp.OK {
		t.Fatalf("stop: %q", resp.Error)
	}
	select {
	case <-r.ended:
	case <-time.After(eventuallyLimit):
		t.Fatal("the idle stop waits for a run whose Project kata cannot resolve")
	}
	heal()
	h.start(worker.Hooks{})
	if run := h.settled(uid); run.Status != "succeeded" || len(h.launches()) != 1 {
		t.Fatalf("after the next start: %q: %q, %d launches", run.Status, run.Summary, len(h.launches()))
	}
}

func TestAnIdleStopWithNothingRunningExitsAtOnce(t *testing.T) {
	h := newHarness(t)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	resp := h.ask(worker.Request{Op: "stop"})
	if !resp.OK || resp.Stop.InFlight != 0 || resp.Stop.Restarts {
		t.Fatalf("stop: %+v", resp)
	}
	h.exits(r)
}

// The promise is read at each stop: a marker made or removed between two stops changes the second answer.
func TestAStopPromisesARestartFromTheSupervisionRuleAtThatMoment(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "release")
	h := newHarness(t, "--stub-wait-for", gate)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "slow", Prompt: "Do it."})
	r := h.start(worker.Hooks{}, func(o *worker.Options) { o.Supervisor = worker.SupervisorTern })
	h.admitting(r)
	uid := h.startedRun(r, job)
	restarts := func() bool {
		t.Helper()
		resp := h.ask(worker.Request{Op: "stop"})
		if !resp.OK || resp.Stop == nil {
			t.Fatalf("stop: %+v", resp)
		}
		return resp.Stop.Restarts
	}
	if !restarts() {
		t.Fatal("no restart promised with worker.toml present and supervision on")
	}
	if err := h.dirs.SetSupervision(false); err != nil {
		t.Fatal(err)
	}
	if restarts() {
		t.Fatal("a restart promised after the marker was created")
	}
	if err := h.dirs.SetSupervision(true); err != nil {
		t.Fatal(err)
	}
	if !restarts() {
		t.Fatal("no restart promised after the marker was removed")
	}
	release(t, gate)
	h.settled(uid)
	h.exits(r)
}

// A worker started by hand has no supervisor, so it promises no restart whatever the files say.
func TestAStopOfAWorkerStartedByHandPromisesNoRestart(t *testing.T) {
	h := newHarness(t)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	if resp := h.ask(worker.Request{Op: "stop"}); !resp.OK || resp.Stop.Restarts {
		t.Fatalf("stop: %+v", resp)
	}
	h.exits(r)
}

// The plugin starts a worker only while worker.toml exists, so a stop after the file was removed promises no restart.
func TestStopSaysItWillNotRestartOnceWorkerTomlIsRemoved(t *testing.T) {
	h := newHarness(t)
	r := h.start(worker.Hooks{}, func(o *worker.Options) { o.Supervisor = worker.SupervisorTern })
	h.admitting(r)
	if err := os.Remove(h.dirs.ConfigPath()); err != nil {
		t.Fatal(err)
	}
	if resp := h.ask(worker.Request{Op: "stop"}); !resp.OK || resp.Stop.Restarts {
		t.Fatalf("stop: %+v", resp)
	}
	h.exits(r)
}

func TestAStopNowHoldsTheRunningRunInterruptedAtTheNextStart(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "stuck", Prompt: "Do it."})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.startedRun(r, job)

	resp := h.ask(worker.Request{Op: "stop", Mode: "now"})
	if !resp.OK || resp.Stop.Mode != "now" || resp.Stop.InFlight != 1 {
		t.Fatalf("stop now: %+v", resp)
	}
	h.exits(r)

	restarted := h.start(worker.Hooks{})
	h.admitting(restarted)
	held := h.settled(uid)
	if held.Status != "unknown" || !strings.HasPrefix(held.Summary, "reason: interrupted\n") {
		t.Fatalf("run is %q: %q; want unknown, interrupted first", held.Status, held.Summary)
	}
}

// A held run whose hold kata has not yet been told is retried by the Project loop, but an idle stop does not wait.
func TestAnIdleStopDoesNotWaitForAHeldRunWhoseHoldIsStillBeingReported(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "stuck", Prompt: "Do it."})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.startedRun(r, job)
	if resp := h.ask(worker.Request{Op: "stop", Mode: "now"}); !resp.OK {
		t.Fatalf("stop now: %+v", resp)
	}
	h.exits(r)

	h.kata.Intercept(func(q *http.Request) bool {
		return q.Method != http.MethodGet && strings.Contains(q.URL.Path, "/cron/runs/")
	}, func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	})
	restarted := h.start(worker.Hooks{})
	h.eventually("the run to be held with its hold unreported", func() bool {
		rs, ok := h.runStatus(restarted, uid)
		return ok && rs.Held && rs.Pending != ""
	})
	// A retry pass may be driving the report at this instant; that goroutine ends, and nothing else holds the drain.
	if resp := h.ask(worker.Request{Op: "stop"}); !resp.OK || resp.Stop.InFlight > 1 {
		t.Fatalf("stop: %+v", resp)
	}
	h.exits(restarted)
}

func TestAStopNowDuringAnIdleDrainEndsItAtOnce(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "stuck", Prompt: "Do it."})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.startedRun(r, job)

	if resp := h.ask(worker.Request{Op: "stop"}); !resp.OK || resp.Stop.Mode != "idle" {
		t.Fatalf("stop: %+v", resp)
	}
	select {
	case <-r.ended:
		t.Fatal("the idle drain ended with a run in flight")
	default:
	}
	if resp := h.ask(worker.Request{Op: "stop", Mode: "now"}); !resp.OK || resp.Stop.Mode != "now" {
		t.Fatalf("stop now: %+v", resp)
	}
	h.exits(r)
}

func TestAStopWithAnUnknownModeIsRefused(t *testing.T) {
	h := newHarness(t)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	if resp := h.ask(worker.Request{Op: "stop", Mode: "soon"}); resp.OK || !strings.Contains(resp.Error, `"soon"`) {
		t.Fatalf("stop soon: %+v", resp)
	}
}

// An idle drain refuses a resume but accepts an abandon of a held run, which ends a run instead of starting one; both
// refuse in the same words when refused for stopping.
func TestAnIdleStopAcceptsAnAbandonOfAHeldRunAndRefusesItsResume(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	held := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "stuck", Prompt: "Do it."})
	busy := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "busy", Prompt: "Do it."})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.startedRun(r, held)
	if resp := h.ask(worker.Request{Op: "stop", Mode: "now"}); !resp.OK {
		t.Fatalf("stop now: %+v", resp)
	}
	h.exits(r)

	restarted := h.start(worker.Hooks{})
	h.admitting(restarted)
	h.eventually("the interrupted run to be held and abandonable", func() bool {
		s, ok := h.runStatus(restarted, uid)
		return ok && s.Held && s.Pending == "" && s.Abandonable
	})
	h.startedRun(restarted, busy) // keeps the drain waiting
	if resp := h.ask(worker.Request{Op: "stop"}); !resp.OK || resp.Stop.Mode != "idle" {
		t.Fatalf("stop: %+v", resp)
	}
	if refused := h.ask(worker.Request{Op: "resume", Run: uid}); refused.OK || refused.Error != "the worker is stopping" {
		t.Fatalf("a resume during the drain: %+v", refused)
	}
	resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"})
	if !resp.OK || resp.Transition == nil || resp.Transition.State != "cancelled" {
		t.Fatalf("an abandon during the drain: %+v", resp)
	}
	h.eventually("the abandoned run to settle cancelled", func() bool {
		s, ok := h.runStatus(restarted, uid)
		return ok && !s.Held && s.State == "cancelled" && s.Pending == ""
	})
}

// An idle stop still lets the operator settle a run whose state this worker lost (ADR-0012).
func TestAnIdleStopAcceptsAnAbandonOfARunWhoseJournalIsLost(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	busy := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "busy", Prompt: "Do it."})
	uid, _ := h.killedAt("session", job)
	if err := os.RemoveAll(filepath.Join(h.dirs.Runs(), uid)); err != nil {
		t.Fatal(err)
	}
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.startedRun(r, busy)
	if resp := h.ask(worker.Request{Op: "stop"}); !resp.OK || resp.Stop.Mode != "idle" {
		t.Fatalf("stop: %+v", resp)
	}
	resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"})
	if !resp.OK {
		t.Fatalf("abandon of a lost run during an idle stop: %+v", resp)
	}
}
