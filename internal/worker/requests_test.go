package worker_test

import (
	"context"
	"encoding/json"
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
func unknownKindJob(h *harness, t *testing.T, unavailable *atomic.Bool, reads *atomic.Int32, hold ...func(http.ResponseWriter, *http.Request)) cronjob.Job {
	wf := h.kata.CreateWorkflow(t, h.proj, "odd", workertest.Step{Key: "a", Prompt: "Do it."})
	t.Cleanup(h.kata.Intercept(func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/cron/workflows/"+wf.UID)
	}, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		if unavailable != nil && unavailable.Load() {
			reads.Add(1)
			if len(hold) > 0 {
				hold[0](w, r)
				return
			}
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
	return h.kata.CreateJob(t, h.proj, workertest.Job{Name: "odd job", Workflow: wf.UID, Checkout: "repo"})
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
// stays and is tried again, at the poll after the wait, once the workflow reads.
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
	h.eventually("the request to be answered with a failed unsupported_step run", func() bool {
		h.clock.Advance(31 * time.Second)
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

// ADR-0023: a requested run waits while the Project's cron is paused, an unsupported one too; the polls that find it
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

// withoutPause strips the Project's pause from the job listings while hidden is set.
func withoutPause(h *harness, hidden *atomic.Bool) *atomic.Int32 {
	listings := new(atomic.Int32)
	h.t.Cleanup(h.kata.Intercept(func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/cron/jobs")
	}, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		listings.Add(1)
		if !hidden.Load() {
			next.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		var doc map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			h.t.Error(err)
		}
		delete(doc, "project_pause")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(rec.Code)
		_ = json.NewEncoder(w).Encode(doc)
	}))
	return listings
}

// A pause the request's own listing finds still makes it wait: the worker's last listing showed none.
func TestARunRequestWaitsWhenItsOwnListingFindsTheProjectPause(t *testing.T) {
	h := newHarness(t)
	job := unknownKindJob(h, t, nil, nil)
	id := h.kata.RequestRun(t, h.proj, job)
	h.kata.PauseProject(t, h.proj, "away")
	var hidden, release atomic.Bool
	hidden.Store(true)
	listings := withoutPause(h, &hidden)
	// The requests are held back until the test says so; the poll that reads them is the moment the pause appears.
	h.t.Cleanup(h.kata.Intercept(func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/cron/requests")
	}, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		if !release.Load() {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"requests":[]}`)
			return
		}
		hidden.Store(false)
		next.ServeHTTP(w, r)
	}))
	r := h.start(worker.Hooks{})
	h.admitting(r)
	if h.status(r).CronPaused != "" {
		t.Fatal("the worker saw the pause before the request was read")
	}
	before := listings.Load()
	release.Store(true)
	h.eventually("the request's own listing", func() bool {
		h.clock.Advance(31 * time.Second)
		return listings.Load() > before
	})
	h.clock.Advance(time.Second)
	// The failed run, were it going to be recorded, is delivered by the next schedule tick; this sleep is the bound for it.
	time.Sleep(600 * time.Millisecond)
	if runs := h.requestRuns(job, id); len(runs) != 0 {
		t.Fatalf("a failed run was recorded for a request that met the pause: %+v", runs)
	}
	h.kata.ResumeProject(t, h.proj, false)
	h.eventually("the request to be answered after the resume", func() bool {
		h.clock.Advance(31 * time.Second)
		return len(h.requestRuns(job, id)) == 1 && h.kata.RequestState(t, h.proj, id) == "answered"
	})
}

// A stop that cuts the workflow read short must not mark the request handled: the next worker answers it.
func TestARunRequestCutShortByAStopIsAnsweredByTheNextWorker(t *testing.T) {
	h := newHarness(t)
	var blocking atomic.Bool
	var reads atomic.Int32
	entered := make(chan struct{}, 1)
	job := unknownKindJob(h, t, &blocking, &reads, func(w http.ResponseWriter, r *http.Request) {
		// A 200 with the start of a body, then nothing: the stop cuts the body read, which fails with a wrapped
		// context.Canceled rather than a network error.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"workflow":{"uid":"`)
		w.(http.Flusher).Flush()
		select {
		case entered <- struct{}{}:
		default:
		}
		<-r.Context().Done() // until the worker's stop aborts the read
	})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the stream to open", func() bool { return h.status(r).Following })
	blocking.Store(true)
	id := h.kata.RequestRun(t, h.proj, job)
	h.eventually("the request to read its workflow", func() bool {
		h.clock.Advance(time.Second)
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})
	r.stop()
	blocking.Store(false)
	if state := h.kata.RequestState(t, h.proj, id); state == "answered" {
		t.Fatal("the request was answered by a stop")
	}
	r2 := h.start(worker.Hooks{})
	h.admitting(r2)
	h.eventually("the next worker to answer the request", func() bool {
		h.clock.Advance(31 * time.Second)
		return len(h.requestRuns(job, id)) == 1 && h.kata.RequestState(t, h.proj, id) == "answered"
	})
}

// A request waiting for a workflow that cannot be read lists the jobs and reads every workflow again, so it is tried at
// the normal 30 second poll, not every 5.
func TestARunRequestWaitingOnAnUnreadWorkflowIsPolledAtTheNormalInterval(t *testing.T) {
	h := newHarness(t)
	var failing atomic.Bool
	var reads atomic.Int32
	failing.Store(true)
	job := unknownKindJob(h, t, &failing, &reads)
	polls := countGets(h, "/cron/requests")
	h.kata.RequestRun(t, h.proj, job)
	var log logLines
	r := h.start(worker.Hooks{}, func(o *worker.Options) { o.Log = log.add })
	h.admitting(r)
	h.eventually("the stream to open", func() bool { return h.status(r).Following })
	h.eventually("the request to wait on its workflow", func() bool { return log.count("waits: its workflow could not be read") == 1 })
	// The request's own events may still wake a poll or two; the poll the clock brings is the one the wait is measured from.
	h.clock.Advance(31 * time.Second)
	h.eventually("the poll the clock brings", func() bool { return log.count("waits: its workflow could not be read") >= 1 && polls.Load() >= 2 })
	time.Sleep(300 * time.Millisecond)
	before := polls.Load()
	h.clock.Advance(6 * time.Second)
	// Nothing signals a poll that does not happen: this sleep is the bound for a 5 second retry, were there one, to have run.
	time.Sleep(300 * time.Millisecond)
	if n := polls.Load(); n != before {
		t.Fatalf("the requests were polled %d more times 6 seconds after a wait on an unread workflow", n-before)
	}
	h.clock.Advance(25 * time.Second)
	h.eventually("the poll after 30 seconds", func() bool { return polls.Load() > before })
}

// A request waiting on an unread workflow is tried every 30 seconds whatever another request needs: the 5 second retry of a
// request that must wait for a slot does not pull it back to a relist.
func TestAnUnreadWorkflowRequestKeepsItsOwnIntervalBesideARequestRetriedEvery5Seconds(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	h.capacity("1")
	running := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "busy", Prompt: "Do it.", Checkout: "repo", Overlap: "allow"})
	other := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "other", Prompt: "Do it.", Checkout: "repo"})
	var failing atomic.Bool
	var reads atomic.Int32
	failing.Store(true)
	odd := unknownKindJob(h, t, &failing, &reads)
	polls := countGets(h, "/cron/requests")
	var log logLines
	r := h.start(worker.Hooks{}, func(o *worker.Options) { o.Log = log.add })
	h.admitting(r)
	h.eventually("the stream to open", func() bool { return h.status(r).Following })
	h.startedRun(r, running) // the one slot is taken
	h.kata.RequestRun(t, h.proj, other)
	h.kata.RequestRun(t, h.proj, odd)
	h.eventually("the unreadable workflow request to wait", func() bool { return log.count("waits: its workflow could not be read") == 1 })
	h.clock.Advance(31 * time.Second)
	h.eventually("a poll the clock brings", func() bool { return polls.Load() >= 3 })
	time.Sleep(300 * time.Millisecond) // a bound: the events of the requests have been seen by now
	baseline := reads.Load()
	polled := polls.Load()
	for range 4 { // 24 seconds, each step a retry of the request that waits for the slot
		before := polls.Load()
		h.clock.Advance(6 * time.Second)
		waitReal(t, "the retry poll", func() bool { return polls.Load() > before })
	}
	if polls.Load() < polled+4 {
		t.Fatal("the request that waits for a slot was not retried every 5 seconds")
	}
	if n := reads.Load(); n != baseline {
		t.Fatalf("the unreadable workflow was read %d more times within 30 seconds", n-baseline)
	}
	h.clock.Advance(7 * time.Second)
	waitReal(t, "its own retry after 30 seconds", func() bool { return reads.Load() > baseline })
}

// waitReal polls cond in real time, without moving the manual clock.
func waitReal(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// kata failing to list the jobs for a request is waited out at the 30 second interval too.
func TestARunRequestWhoseJobListingFailsIsTriedEvery30Seconds(t *testing.T) {
	h := newHarness(t)
	job := unknownKindJob(h, t, nil, nil)
	var failing atomic.Bool
	var listings atomic.Int32
	h.t.Cleanup(h.kata.Intercept(func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/cron/jobs")
	}, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		if failing.Load() {
			listings.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	}))
	polls := countGets(h, "/cron/requests")
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the stream to open", func() bool { return h.status(r).Following })
	failing.Store(true)
	id := h.kata.RequestRun(t, h.proj, job)
	h.eventually("the request's listing to fail", func() bool { return listings.Load() >= 1 })
	time.Sleep(300 * time.Millisecond) // a bound: the events of the request have been seen by now
	baseline := polls.Load()
	for range 4 {
		h.clock.Advance(6 * time.Second)
		time.Sleep(100 * time.Millisecond) // a bound for a 5 second retry, were there one, to poll
	}
	// The Project loop retries a failed listing on its own backoff; the request is what the poll counts.
	if n := polls.Load(); n != baseline {
		t.Fatalf("the requests were polled %d more times within 30 seconds of a failed listing", n-baseline)
	}
	failing.Store(false)
	h.clock.Advance(7 * time.Second)
	h.eventually("the request to be answered once kata lists the jobs", func() bool {
		return len(h.requestRuns(job, id)) == 1 && h.kata.RequestState(t, h.proj, id) == "answered"
	})
}

// The wait holds back only the relisting: a listing the Project loop made since the failed read settles a waiting request at
// the next poll a new request wakes, not 30 seconds after it began to wait.
func TestAWaitingRequestIsAnsweredFromALaterListingTheLoopMade(t *testing.T) {
	h := newHarness(t)
	var failing atomic.Bool
	var reads atomic.Int32
	failing.Store(true)
	job := unknownKindJob(h, t, &failing, &reads)
	listings := countGets(h, "/cron/jobs")
	var log logLines
	id := h.kata.RequestRun(t, h.proj, job)
	r := h.start(worker.Hooks{}, func(o *worker.Options) { o.Log = log.add })
	h.admitting(r)
	h.eventually("the stream to open", func() bool { return h.status(r).Following })
	h.eventually("the request to wait", func() bool { return log.count("waits: its workflow could not be read") == 1 })
	waitedAt := h.clock.Now()
	failing.Store(false)
	before := listings.Load()
	h.kata.CreateJob(t, h.proj, workertest.Job{Name: "later", Prompt: "Do it.", Checkout: "repo"}) // a job event: the loop lists again
	waitReal(t, "the Project loop's own listing", func() bool {
		h.clock.Advance(3 * time.Second) // the debounce of a listing an event caused
		return listings.Load() > before
	})
	time.Sleep(300 * time.Millisecond) // a bound for the listing to be applied; nothing signals it
	other := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "other", Prompt: "Do it.", Checkout: "repo"})
	h.kata.RequestRun(t, h.proj, other) // a request written wakes the poll of all the pending ones
	waitReal(t, "the waiting request to be answered", func() bool {
		h.clock.Advance(100 * time.Millisecond) // the tick that delivers its report
		return len(h.requestRuns(job, id)) == 1 && h.kata.RequestState(t, h.proj, id) == "answered"
	})
	if waited := h.clock.Now().Sub(waitedAt); waited >= 30*time.Second {
		t.Fatalf("the request was answered %s after it began to wait", waited)
	}
}
