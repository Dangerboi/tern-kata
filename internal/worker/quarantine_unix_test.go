//go:build !windows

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

// Windows moves a run's folder only once its files are closed, so there a run is quarantined after its agent has ended.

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
	if resp := h.ask(worker.Request{Op: "stop"}); !resp.OK {
		t.Fatalf("stop: %q", resp.Error)
	}
	select {
	case <-r.ended:
		t.Fatal("the idle stop ended the worker while the agent ran")
	case <-time.After(200 * time.Millisecond):
	}
	release(t, gate)
	h.exits(r)
}

func TestWhatAQuarantinedRunsAgentLeavesBehindIsStoppedAndTheSlotFreed(t *testing.T) {
	h, pidFile := leaverHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{AfterSave: func(point string, j *worker.Journal) error {
		if point == "started" {
			return os.WriteFile(filepath.Join(h.dirs.Runs(), j.RunUID, "run.json"), []byte("{damaged"), 0o600)
		}
		return nil
	}})
	h.admitting(r)
	_ = h.ask(worker.Request{Op: "run", Job: job.UID})
	pid := leftover(t, h, pidFile)
	h.eventually("the slot to be free", func() bool { s := r.w.Status(); return len(s.Quarantined) == 1 && s.Projects[0].InUse == 0 })
	if !processGone(pid) {
		t.Fatal("the agent's descendant outlived the slot")
	}
}

func TestAbandoningAQuarantinedRunStopsItsAgentBeforeItsJobRunsAgain(t *testing.T) {
	for name, abandon := range map[string]func(h *harness, uid string){
		"by command": func(h *harness, uid string) {
			if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); !resp.OK {
				h.t.Fatalf("abandon: %q", resp.Error)
			}
		},
		"though kata refuses the comment": func(h *harness, uid string) {
			h.kata.Fail(func(r *http.Request) bool {
				return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/comments")
			})
			if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); resp.OK || !strings.Contains(resp.Error, "comment failed") {
				h.t.Fatalf("abandon: ok %v, %q; want the failed comment named", resp.OK, resp.Error)
			}
		},
		"by a cancel request in kata, though kata fails at first": func(h *harness, uid string) {
			var failed atomic.Int64
			h.kata.Fail(func(r *http.Request) bool {
				if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/"+uid) {
					return false
				}
				failed.Add(1)
				return true
			})
			h.kata.RequestCancel(h.t, h.proj, uid)
			h.eventually("the worker to ask kata for the run", func() bool { return failed.Load() > 0 })
			h.kata.Heal()
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "--stub-wait-for", filepath.Join(t.TempDir(), "never"))
			h.capacity("2")
			job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "slow", Prompt: "Do it.", Checkout: "repo", Overlap: "forbid", Timeout: 8 * 3600})
			r := h.start(worker.Hooks{})
			h.admitting(r)
			h.eventually("the stream to open", func() bool { return h.status(r).Following })
			uid := h.startedRun(r, job)
			var pid int
			h.within("the agent to be at work", func() bool {
				j, err := worker.NewStore(h.dirs, worker.Hooks{}).Load(uid)
				if err != nil || j.Launch == nil || j.Launch.SessionID == "" {
					return false
				}
				pid = j.Launch.PGID
				return true
			})
			h.damage(r, uid)
			abandon(h, uid)
			h.eventually("the job to run again", func() bool { return h.ask(worker.Request{Op: "run", Job: job.UID}).OK })
			if !processGone(pid) {
				t.Fatal("the job runs again while the abandoned run's agent is there")
			}
		})
	}
}
