package worker_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

func TestAKataRunRequestStartsARunKeyedByTheRequestAndKataReadsItAnswered(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", Trigger: interval(86400)})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the stream to open", func() bool { return h.status(r).Following })

	id := h.kata.RequestRun(t, h.proj, job)
	var runs []cronjob.Run
	h.eventually("the requested run in kata", func() bool {
		runs = h.jobRuns(job)
		return len(runs) == 1
	})
	if want := "request:" + id; runs[0].OccurrenceKey != want {
		t.Fatalf("occurrence key %q, want %q", runs[0].OccurrenceKey, want)
	}
	if run := h.settled(runs[0].UID); run.Status != cronjob.RunSucceeded {
		t.Fatalf("run %q %q", run.Status, run.Summary)
	}
	h.eventually("the request to read answered", func() bool { return h.kata.RequestState(t, h.proj, id) == "answered" })
	h.quiet(job, 1) // answered once, never again
}

func TestAKataCancelRequestEndsTheRunningRunCancelled(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", Overlap: "forbid"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the stream to open", func() bool { return h.status(r).Following })
	uid := h.startedRun(r, job)

	h.kata.RequestCancel(t, h.proj, uid)
	run := h.settled(uid)
	if run.Status != cronjob.RunCancelled {
		t.Fatalf("run %q %q, want cancelled", run.Status, run.Summary)
	}
}

func TestAKataRunRequestForAJobTurnedOffSinceIsNotAnswered(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", Trigger: interval(86400)})
	// The request waits in kata while no worker runs; the job is turned off before one starts.
	id := h.kata.RequestRun(t, h.proj, job)
	h.kata.PauseJob(t, h.proj, job)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.quiet(job, 0)
	if state := h.kata.RequestState(t, h.proj, id); state == "answered" {
		t.Fatalf("a request for a job turned off was answered")
	}
}

func TestAKataCancelRequestIsAnsweredWhileTheWorkerDrainsButARunRequestIsNot(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", Overlap: "allow", Trigger: interval(86400)})
	other := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "other", Prompt: "Do it.", Checkout: "repo", Trigger: interval(86400)})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the stream to open", func() bool { return h.status(r).Following })
	uid := h.startedRun(r, job)
	if resp := h.ask(worker.Request{Op: "stop", Mode: worker.StopIdle}); !resp.OK {
		t.Fatalf("stop answered %+v", resp)
	}
	runID := h.kata.RequestRun(t, h.proj, other)
	h.kata.RequestCancel(t, h.proj, uid)
	if run := h.settled(uid); run.Status != cronjob.RunCancelled {
		t.Fatalf("run %q, want cancelled while draining", run.Status)
	}
	if state := h.kata.RequestState(t, h.proj, runID); state == "answered" {
		t.Fatalf("a run request was answered by a draining worker")
	}
}

// unknownKindJob is a job whose workflow reads back with a step kind this worker does not know (a newer kata's). This kata
// refuses to store one, so the workflow's read is rewritten.
func unknownKindJob(h *harness, t *testing.T, unavailable *atomic.Bool, reads *atomic.Int32) cronjob.Job {
	wf := h.kata.CreateWorkflow(t, h.proj, "odd", workertest.Step{Key: "a", Prompt: "Do it."})
	t.Cleanup(h.kata.Intercept(func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/cron/workflows/"+wf.UID)
	}, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		if unavailable != nil && unavailable.Load() {
			reads.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		body := strings.ReplaceAll(rec.Body.String(), `"kind":"prompt"`, `"kind":"teleport"`)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(rec.Code)
		_, _ = io.WriteString(w, body)
	}))
	return h.kata.CreateJob(t, h.proj, workertest.Job{Name: "odd job", Workflow: wf.UID, Checkout: "repo", Trigger: interval(86400)})
}

// requestRuns is the runs of job bound to the run request id.
func (h *harness) requestRuns(job cronjob.Job, id string) []cronjob.Run {
	all, err := h.kata.Kata.Runs(context.Background(), h.proj.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []cronjob.Run
	for _, run := range all {
		if run.JobUID == job.UID && run.OccurrenceKey == "request:"+id {
			out = append(out, run)
		}
	}
	return out
}

func TestAKataRunRequestForAJobWithAnUnknownStepKindRecordsAFailedUnsupportedStepRunBoundToTheRequest(t *testing.T) {
	h := newHarness(t)
	job := unknownKindJob(h, t, nil, nil)
	id := h.kata.RequestRun(t, h.proj, job)
	r := h.start(worker.Hooks{})
	h.admitting(r)

	var requested []cronjob.Run
	h.eventually("a failed unsupported_step run bound to the request", func() bool {
		requested = h.requestRuns(job, id)
		return len(requested) == 1
	})
	run := requested[0]
	if code, _ := run.Reason(); run.Status != cronjob.RunFailed || code != cronjob.ReasonUnsupportedStep {
		t.Fatalf("run %q %q, want failed with reason unsupported_step", run.Status, run.Summary)
	}
	h.eventually("the request to read answered", func() bool { return h.kata.RequestState(t, h.proj, id) == "answered" })
}

// A workflow that cannot be read for a moment sets its job aside as "could not be read", which is no answer: the request
// stays and is tried again on a later poll.
func TestARunRequestForAJobWhoseWorkflowCouldNotBeReadIsTriedAgain(t *testing.T) {
	h := newHarness(t)
	var failing atomic.Bool
	var reads atomic.Int32
	failing.Store(true)
	job := unknownKindJob(h, t, &failing, &reads)
	id := h.kata.RequestRun(t, h.proj, job)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the request to meet the unreadable workflow", func() bool { return reads.Load() >= 2 })
	if state := h.kata.RequestState(t, h.proj, id); state == "answered" {
		t.Fatal("the request was answered while the workflow could not be read")
	}
	failing.Store(false)
	other := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "other", Prompt: "Do it.", Checkout: "repo", Trigger: interval(86400)})
	h.kata.RequestRun(t, h.proj, other) // a request written wakes the poll of all the pending ones
	h.eventually("the request to be answered with a failed unsupported_step run", func() bool {
		runs := h.requestRuns(job, id)
		return len(runs) == 1 && h.kata.RequestState(t, h.proj, id) == "answered"
	})
}

// countGets counts the GETs whose path ends with suffix.
func countGets(h *harness, suffix string) *atomic.Int32 {
	n := new(atomic.Int32)
	h.t.Cleanup(h.kata.Intercept(func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, suffix)
	}, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		n.Add(1)
		next.ServeHTTP(w, r)
	}))
	return n
}

// ADR-0023: a requested run is refused while the Project's cron is paused, an unsupported one too; the polls that find it
// waiting do not read the jobs and workflows again.
func TestARunRequestForAJobWithAnUnknownStepKindWaitsOutAProjectPause(t *testing.T) {
	h := newHarness(t)
	job := unknownKindJob(h, t, nil, nil)
	listings, polls := countGets(h, "/cron/jobs"), countGets(h, "/cron/requests")
	id := h.kata.RequestRun(t, h.proj, job)
	h.kata.PauseProject(t, h.proj, "away")
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the pause to be seen", func() bool { return h.status(r).CronPaused != "" })
	h.eventually("the request to be polled", func() bool { return polls.Load() >= 1 })
	poll := func() { // the poll that runs at least every 30 seconds
		before := polls.Load()
		h.clock.Advance(31 * time.Second)
		h.eventually("another poll of the requests", func() bool { return polls.Load() > before })
	}
	poll() // the Project loop's own refresh after the pause event is due by now
	poll()
	listed := listings.Load()
	poll()
	poll()
	if n := listings.Load(); n != listed {
		t.Fatalf("the jobs were listed %d more times while the request waited out the pause", n-listed)
	}
	if runs := h.requestRuns(job, id); len(runs) != 0 {
		t.Fatalf("a failed run was recorded while the Project was paused: %+v", runs)
	}
	h.kata.ResumeProject(t, h.proj, false)
	h.eventually("the request to be answered after the resume", func() bool {
		h.clock.Advance(31 * time.Second)
		return len(h.requestRuns(job, id)) == 1 && h.kata.RequestState(t, h.proj, id) == "answered"
	})
}

// kata holds a delivered request's run, so the worker keeps no file of it; the report of the job itself stays while the
// job is set aside.
func TestTheReportOfAnAnsweredRunRequestIsRemovedOnceKataHasIt(t *testing.T) {
	h := newHarness(t)
	job := unknownKindJob(h, t, nil, nil)
	id := h.kata.RequestRun(t, h.proj, job)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the request answered", func() bool {
		return len(h.requestRuns(job, id)) == 1 && h.kata.RequestState(t, h.proj, id) == "answered"
	})
	h.eventually("the request's report file gone", func() bool {
		files, _ := filepath.Glob(filepath.Join(h.dirs.Reports(h.proj.UID), "*.json"))
		for _, f := range files {
			if raw, _ := os.ReadFile(f); strings.Contains(string(raw), "request:"+id) {
				return false
			}
		}
		return len(files) == 1
	})
}
