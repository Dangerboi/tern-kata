package worker_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

// The Pane asks the worker's socket in place of a kata request a federation spoke does not take. kata's rules hold then, and
// `tern-kata run` and `worker abandon` keep theirs.
func TestARunAskedInPlaceOfKataIsRefusedForAJobThatIsOff(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", Disabled: true})
	h.admitting(h.start(worker.Hooks{}))
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID, ForKata: true}); resp.OK || !strings.Contains(resp.Error, "it is disabled") {
		t.Fatalf("answer %+v, want the job refused as disabled", resp)
	}
	if n := len(h.launches()); n != 0 {
		t.Fatalf("%d agents started for a disabled job", n)
	}
	resp := h.ask(worker.Request{Op: "run", Job: job.UID})
	if !resp.OK {
		t.Fatalf("`tern-kata run` of a disabled job: %q, want it started as before", resp.Error)
	}
	h.settled(resp.Run.RunUID)
}

func TestACancelAskedInPlaceOfKataLeavesAHeldRunAlone(t *testing.T) {
	h := newHarness(t, "--stub-hang-first")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	uid, _ := h.killedAt("session", job)
	gone := worker.Hooks{GroupProof: func(*worker.LaunchRecord) (worker.GroupProof, bool) { return worker.GroupProof{}, true }}
	r := h.start(gone)
	h.admitting(r)
	h.settled(uid)
	h.eventually("the held run to be abandonable", func() bool { s, ok := h.runStatus(r, uid); return ok && s.Held && s.Abandonable })
	cancel := func(uid string) worker.Response {
		return h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann", ForKata: true})
	}
	if resp := cancel(uid); resp.OK || !strings.Contains(resp.Error, "it is held now") {
		t.Errorf("a held run: %+v, want it refused", resp)
	}
	if s, ok := h.runStatus(r, uid); !ok || !s.Held {
		t.Errorf("the held run is %+v after the cancel, want it still held", s)
	}
}

// kata shows the run running under this worker's name, but its journal is gone: `worker abandon` records it lost, a cancel does not,
// since another machine with the same executor name may run it.
func TestACancelAskedInPlaceOfKataRecordsNothingForARunWithNoJournalHere(t *testing.T) {
	h := newHarness(t, "--stub-hang-first")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	uid, _ := h.killedAt("session", job)
	if err := os.RemoveAll(filepath.Join(h.dirs.Runs(), uid)); err != nil {
		t.Fatal(err)
	}
	h.admitting(h.start(worker.Hooks{}))
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann", ForKata: true}); resp.OK || !strings.Contains(resp.Error, "this worker has no run") {
		t.Fatalf("answer %+v, want it refused", resp)
	}
	runs, err := h.kata.Kata.Runs(context.Background(), h.proj.ID)
	if err != nil || len(runs) != 1 || string(runs[0].Status) != "running" {
		t.Fatalf("runs %+v (%v), want the one run still running in kata", runs, err)
	}
}

func TestACancelAskedInPlaceOfKataStopsTheAgentAndNamesWhoAsked(t *testing.T) {
	h := newHarness(t, "--stub-hang-first")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.startedRun(r, job)
	resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann", ForKata: true})
	if !resp.OK || resp.Transition.State != "cancelling" {
		t.Fatalf("answer %+v, want the run cancelling", resp)
	}
	if run := h.settled(uid); string(run.Status) != "cancelled" || !strings.Contains(run.Summary, "ann") {
		t.Fatalf("run %q %q, want it cancelled by ann", run.Status, run.Summary)
	}
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann", ForKata: true}); resp.OK || resp.Error != "it has already ended (cancelled)" {
		t.Fatalf("a second cancel: %+v, want it refused as over", resp)
	}
}

func TestACancelAskedInPlaceOfKataEndsARunWhoseJournalIsDamaged(t *testing.T) {
	h := newHarness(t, "--stub-hang-first")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	uid, _ := h.killedAt("session", job)
	if err := os.WriteFile(filepath.Join(h.dirs.Runs(), uid, "run.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.admitting(h.start(worker.Hooks{}))
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann", ForKata: true}); !resp.OK {
		t.Fatalf("answer %+v, want the damaged run abandoned, as a cancel read from kata does", resp)
	}
	if run := h.kataRun(uid); string(run.Status) != "unknown" {
		t.Fatalf("run %q, want it recorded lost", run.Status)
	}
}
