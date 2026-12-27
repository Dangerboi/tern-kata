package worker_test

import (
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

// kata no longer has the run, and another served Project was never found in kata: neither keeps the run from being abandoned.
func TestAQuarantinedRunIsAbandonedThoughAnotherProjectIsNotFound(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	h.config = strings.Replace(h.config, "[checkouts]", "[[projects]]\nname = \"missing\"\n[checkouts]", 1)
	h.capacity("2")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", Overlap: "forbid"})
	var broken atomic.Bool
	r := h.start(worker.Hooks{AfterSave: func(point string, j *worker.Journal) error {
		if point == "launching" && broken.CompareAndSwap(false, true) {
			return os.WriteFile(filepath.Join(h.dirs.Runs(), j.RunUID, "run.json"), []byte("{damaged"), 0o600)
		}
		return nil
	}})
	h.eventually("Project demo to admit", func() bool { return h.status(r).Admitting })
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("the run to be quarantined and its agent stopped", func() bool {
		s := r.w.Status()
		return len(s.Quarantined) == 1 && s.InFlight == 0
	})
	h.kata.Intercept(func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/"+uid)
	}, func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"status":404,"error":{"code":"not_found","message":"no such run"}}`))
	})
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); !resp.OK {
		t.Fatalf("abandon: %q", resp.Error)
	}
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); !resp.OK {
		t.Fatalf("a run of the job after the abandon: %q", resp.Error)
	}
}
