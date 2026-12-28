package worker_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
	g "go.kenn.io/kata/pkg/client/generated"
)

// Kata already holding the run in the final status is not delivery when it says something else: it is someone else's
// observation.
func TestAFinalObservationIsNotDeliveredWhenKataHoldsTheSameStatusWithAnotherSummary(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	var once sync.Once
	r := h.start(worker.Hooks{AfterSave: func(point string, j *worker.Journal) error {
		if point != "finished" {
			return nil
		}
		once.Do(func() {
			_, err := h.kata.Kata.Observe(context.Background(), j.ProjectID, worker.Observation{
				RunUID: j.RunUID, JobUID: j.JobUID, DefinitionEventUID: j.DefinitionEventUID, OccurrenceKey: j.OccurrenceKey, IssueUID: j.Issue.UID,
				Executor: j.Executor, Actor: j.Actor, Status: j.Outcome.Status, Message: "carol wrote another summary", StartedAt: j.StartedAt, ExpectedRevision: j.Revision,
			})
			if err != nil {
				t.Error(err)
			}
		})
		return nil
	}})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.settledAndFree(r, uid)

	run, err := h.kata.Kata.ShowRun(context.Background(), h.proj.ID, uid)
	if err != nil || run.Summary != "carol wrote another summary" {
		t.Fatalf("kata holds %q (%v): the worker overwrote what carol recorded", run.Summary, err)
	}
	if status, _ := h.runStatus(r, uid); len(status.Inspect) != 1 {
		t.Fatalf("status %+v: the differing summary was counted as delivered", status)
	}
}

// stderr.log keeps the first bytes only; the detail shows the end the journal holds.
func TestRunDetailShowsTheEndOfALongStderrNotItsBeginning(t *testing.T) {
	h := newHarness(t, "--stub-stderr-bytes", "100000")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "noisy", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.settledAndFree(r, uid)

	d, err := r.w.RunDetail(uid)
	if err != nil || !strings.Contains(d.StderrTail, "REAL-END-OF-STDERR") {
		t.Fatalf("stderr tail %q (%v), want the end of the stderr", d.StderrTail, err)
	}
}

// A concluded workflow step keeps the end of its stderr in the journal too.
func TestRunDetailShowsTheEndOfAConcludedStepsLongStderr(t *testing.T) {
	h := newHarness(t, "--stub-stderr-bytes", "100000")
	_, job := h.workflowJob("noisy flow", workertest.Step{Key: "agent", Prompt: "Do it."})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.runWorkflow(r, job)
	h.settledAndFree(r, uid)

	d, err := r.w.RunDetail(uid)
	if err != nil || !strings.Contains(d.StderrTail, "REAL-END-OF-STDERR") {
		t.Fatalf("stderr tail %q (%v), want the end of the step's stderr", d.StderrTail, err)
	}
}

// kata's reap marks a stale running run unknown and keeps its summary: the run is still the worker's to settle, so its
// final observation goes out over the reap rather than being left for a person to inspect.
func TestAFinalObservationIsSentOverAReapOfTheRunningRun(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	var once sync.Once
	r := h.start(worker.Hooks{AfterSave: func(point string, j *worker.Journal) error {
		if point != "admitted" {
			return nil
		}
		once.Do(func() {
			current, err := h.kata.Kata.ShowRun(context.Background(), j.ProjectID, j.RunUID)
			if err != nil {
				t.Error(err)
				return
			}
			force, actor := true, "tester"
			resp, err := h.kata.Client.ReapCronRunWithResponse(context.Background(), &g.ReapCronRunRequestOptions{
				PathParams: &g.ReapCronRunPath{ProjectID: j.ProjectID, RunUID: j.RunUID},
				Body:       &g.ReapCronRunBody{Actor: &actor, ExpectedRevision: current.Revision, Force: &force},
			})
			if err != nil || resp.JSON200 == nil {
				t.Errorf("reaping the run: %v (%d %s)", err, resp.StatusCode, resp.Body)
			}
		})
		return nil
	}})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("the worker's final status to replace the reap", func() bool { return h.kataRun(uid).Status == "succeeded" })

	h.eventually("the slot to be free", func() bool { return r.w.Status().Projects[0].InUse == 0 })
	if status, _ := h.runStatus(r, uid); len(status.Inspect) != 0 {
		t.Fatalf("status %+v: the reaped run was left for inspection", status)
	}
}

// refuseLargeRunWrites answers a run write over 20000 bytes with status and message, and counts those refusals.
func refuseLargeRunWrites(h *harness, status int, message string) (refusals *atomic.Int32, remove func()) {
	refusals = new(atomic.Int32)
	remove = h.kata.Intercept(isRunWrite, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if len(body) > 20000 {
			refusals.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "error": map[string]any{"code": "invalid", "message": message}})
			return
		}
		next.ServeHTTP(w, r)
	})
	return refusals, remove
}

// A final observation kata refuses as too large must not leave the run without its end: the worker sends the outcome
// again with a short summary.
func TestAFinalObservationKataRefusesAsTooLargeIsSentAgainWithAShortSummary(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		status  int
		message string
	}{
		"413":                 {http.StatusRequestEntityTooLarge, "request body too large"},
		"400 naming the size": {http.StatusBadRequest, "run observation exceeds byte limit"},
		"400 summary size":    {http.StatusBadRequest, "document exceeds size limit"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "--stub-text", "<>&", "--stub-text-bytes", "70000")
			job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
			_, remove := refuseLargeRunWrites(h, tc.status, tc.message)
			defer remove()
			r := h.start(worker.Hooks{})
			h.admitting(r)
			uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
			h.eventually("the run to end in kata", func() bool { return h.kataRun(uid).Status == "succeeded" })
			if got := h.kataRun(uid).Summary; got == "" || len(got) > 4<<10 {
				t.Fatalf("kata holds a %d-byte summary, want a short one", len(got))
			}
		})
	}
}

// A 400 that does not name a size is not a reason to cut the summary: the worker keeps the whole observation.
func TestAFinalObservationKataRefusesWithAnotherBadRequestIsNotSentShortened(t *testing.T) {
	h := buildHarness(t, "--stub-text", "<>&", "--stub-text-bytes", "70000")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	refusals, remove := refuseLargeRunWrites(h, http.StatusBadRequest, "summary is not valid")
	defer remove()
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("the final observation to be refused", func() bool { return refusals.Load() >= 1 })
	// No event follows a refusal that is not retried as shortened, so this sleep is only a bound: long enough for the worker to
	// have sent a shortened summary had it meant to.
	// The test stays serial: under the load of parallel tests the bound could pass before a wrong summary arrives.
	time.Sleep(300 * time.Millisecond)
	if run := h.kataRun(uid); run.Status == "succeeded" {
		t.Fatalf("a refusal that names no size sent a shortened %d-byte summary", len(run.Summary))
	}
}

// A failed run's shortened summary still opens with its first line.
func TestAShortenedFailedSummaryKeepsItsFirstLine(t *testing.T) {
	h := newHarness(t, "--stub-exit", "1", "--stub-text", "<>&", "--stub-text-bytes", "70000")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	_, remove := refuseLargeRunWrites(h, http.StatusRequestEntityTooLarge, "request body too large")
	defer remove()
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("the run to end in kata", func() bool { return h.kataRun(uid).Status == "failed" })
	got := h.kataRun(uid).Summary
	if !strings.HasPrefix(got, "the agent exited with status 1\n") || len(got) > 4<<10 {
		t.Fatalf("kata holds a %d-byte summary %.60q, want a short one led by the failure's first line", len(got), got)
	}
}

// The run's journal, Pane and Issue comment keep the agent's text to the old bound; only the message sent to kata is cut
// by its encoded size.
func TestAnEscapeHeavyOutcomeIsCutOnlyInTheMessageSentToKata(t *testing.T) {
	h := newHarness(t, "--stub-text", "<>&", "--stub-text-bytes", "70000")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	var largest atomic.Int64
	defer h.kata.Intercept(isRunWrite, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if n := int64(len(body)); n > largest.Load() {
			largest.Store(n)
		}
		next.ServeHTTP(w, r)
	})()
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("the run to end in kata", func() bool { return h.kataRun(uid).Status == "succeeded" })
	if n := largest.Load(); n > 90<<10 {
		t.Fatalf("a run write of %d bytes, over what kata takes", n)
	}
	if got := len(h.kataRun(uid).Summary); got < 8<<10 || got > 11<<10 {
		t.Fatalf("kata holds a %d-byte message, want about 10 KiB (60 KiB as encoded)", got)
	}
	h.eventually("the Issue comment", func() bool { return len(h.issueOf(h.kataRun(uid)).Comments) == 1 })
	if got := len(h.issueOf(h.kataRun(uid)).Comments[0]); got < 50<<10 {
		t.Fatalf("the Issue comment is %d bytes, want the text to the old 60 KiB bound", got)
	}
}

// kata stores a final observation whose answer is lost: the read-back counts it as delivered when kata holds the message
// the worker sent, which for a refused-then-shortened observation is the short one.
func TestALostAnswerToACappedOrShortenedFinalObservationCountsAsDelivered(t *testing.T) {
	t.Parallel()
	for name, refuseLarge := range map[string]bool{"capped": false, "shortened": true} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "--stub-text", "<>&", "--stub-text-bytes", "70000")
			job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
			var lost atomic.Bool
			defer h.kata.Intercept(isRunWrite, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
				body, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(body))
				if !bytes.Contains(body, []byte(`"succeeded"`)) {
					next.ServeHTTP(w, r)
					return
				}
				if refuseLarge && len(body) > 20000 {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusRequestEntityTooLarge)
					_ = json.NewEncoder(w).Encode(map[string]any{"status": 413, "error": map[string]any{"code": "payload_too_large", "message": "request body too large"}})
					return
				}
				if lost.CompareAndSwap(false, true) {
					next.ServeHTTP(httptest.NewRecorder(), r)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusConflict)
					_ = json.NewEncoder(w).Encode(map[string]any{"status": 409, "error": map[string]any{"code": "conflict", "message": "revision moved"}})
					return
				}
				next.ServeHTTP(w, r)
			})()
			r := h.start(worker.Hooks{})
			h.admitting(r)
			uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
			h.eventually("the run to end in kata", func() bool { return h.kataRun(uid).Status == "succeeded" && lost.Load() })
			h.eventually("the slot to be free", func() bool { return r.w.Status().Projects[0].InUse == 0 })
			if status, _ := h.runStatus(r, uid); len(status.Inspect) != 0 {
				t.Fatalf("status %+v: the delivered run was left for inspection", status)
			}
		})
	}
}
