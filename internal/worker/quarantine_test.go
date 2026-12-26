package worker_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

// damage breaks the run's journal until a scan has moved it to quarantine: a save in flight may replace the damaged file.
func (h *harness) damage(r *running, uid string) {
	h.t.Helper()
	h.within("the damaged journal to be quarantined", func() bool {
		_ = os.WriteFile(filepath.Join(h.dirs.Runs(), uid, "run.json"), []byte("{damaged"), 0o600)
		return len(r.w.Status().Quarantined) == 1
	})
}

// slots is how many slots the Project shows in use after its loop has had several passes.
func (h *harness) slots(r *running) int {
	h.t.Helper()
	for range 5 {
		h.clock.Advance(time.Minute)
		time.Sleep(30 * time.Millisecond)
	}
	return h.status(r).InUse
}

func TestAQuarantinedRunKeepsItsSlotWhileItsAgentRunsAndAStopWaitsForIt(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "release")
	h := newHarness(t, "--stub-wait-for", gate)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "slow", Prompt: "Do it.", Checkout: "repo", Timeout: 8 * 3600})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.startedRun(r, job)
	h.within("the agent to be at work", func() bool {
		j, err := worker.NewStore(h.dirs, worker.Hooks{}).Load(uid)
		return err == nil && j.Launch != nil && j.Launch.SessionID != ""
	})
	h.damage(r, uid)
	if n := h.slots(r); n != 1 {
		t.Fatalf("%d slots in use while the agent runs, want 1", n)
	}
	if s := r.w.Status(); s.InFlight != 1 || !strings.Contains(s.String(), "Quarantined run "+uid+" keeps its slot until its process group ") {
		t.Fatalf("in flight %d; status:\n%s", s.InFlight, s)
	}
	release(t, gate)
	h.eventually("the slot to be free once the agent has ended", func() bool { return h.status(r).InUse == 0 })
	if resp := h.ask(worker.Request{Op: "stop"}); !resp.OK {
		t.Fatalf("stop: %q", resp.Error)
	}
	h.exits(r)
}

func TestAQuarantinedHeldRunKeepsItsSlotUntilItsProcessIsGone(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	uid, _ := h.killedAt("session", job)
	var state atomic.Int64
	state.Store(int64(worker.GroupPresent))
	r := h.start(worker.Hooks{GroupProof: func(*worker.LaunchRecord) (worker.GroupProof, bool) {
		return worker.GroupProof{State: worker.GroupState(state.Load()), Reason: "no answer"}, true
	}})
	h.admitting(r)
	h.settledInKata(r, uid)
	h.damage(r, uid)
	if n := h.slots(r); n != 1 {
		t.Fatalf("%d slots in use while the process is there, want 1", n)
	}
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); !resp.OK {
		t.Fatalf("abandon: %q", resp.Error)
	}
	state.Store(int64(worker.GroupUnchecked))
	if n := h.slots(r); n != 1 {
		t.Fatalf("%d slots in use after the abandon while the process cannot be checked, want 1", n)
	}
	state.Store(int64(worker.GroupGone))
	h.eventually("the slot to be free", func() bool { return h.status(r).InUse == 0 })
}

// The journal breaks between the launching mark and the start record. The worker cannot save the start, stops the agent it has just
// started, and so knows that it is gone.
func TestARunQuarantinedWhileItsAgentIsStartedGivesItsSlotBackOnceTheAgentIsStopped(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{AfterSave: func(point string, j *worker.Journal) error {
		if point == "launching" {
			return os.WriteFile(filepath.Join(h.dirs.Runs(), j.RunUID, "run.json"), []byte("{damaged"), 0o600)
		}
		return nil
	}})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("the slot to be free", func() bool { s := r.w.Status(); return len(s.Quarantined) == 1 && s.Projects[0].InUse == 0 })
	if _, err := os.Stat(filepath.Join(h.dirs.State, "quarantine", "runs", uid)); err != nil {
		t.Fatal(err)
	}
}
