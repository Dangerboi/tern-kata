package worker_test

import (
	"testing"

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
