package worker_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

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

// A final observation kata refuses as too large must not leave the run without its end: the worker sends the outcome
// again with a short summary.
func TestAFinalObservationKataRefusesAsTooLargeIsSentAgainWithAShortSummary(t *testing.T) {
	h := buildHarness(t, "--stub-text", "<>&", "--stub-text-bytes", "70000")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	remove := h.kata.Intercept(isRunWrite, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if len(body) > 20000 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_ = json.NewEncoder(w).Encode(map[string]any{"status": 413, "error": map[string]any{"code": "payload_too_large", "message": "request body too large"}})
			return
		}
		next.ServeHTTP(w, r)
	})
	defer remove()
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("the run to end in kata", func() bool { return h.kataRun(uid).Status == "succeeded" })
	if got := h.kataRun(uid).Summary; got == "" || len(got) > 4<<10 {
		t.Fatalf("kata holds a %d-byte summary, want a short one", len(got))
	}
}
