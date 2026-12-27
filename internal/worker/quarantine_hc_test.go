//go:build !windows

package worker_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/hc"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

// The drive of an hc run ends with its journal, but the agent works on in its terminal.
func TestHCAQuarantinedRunKeepsItsSlotUntilItsTerminalHasEnded(t *testing.T) {
	h := newHCHarness(t)
	r, uid, addr := h.launched(8 * 3600)
	h.eventually("the terminal to be adopted", func() bool { return h.runState(uid).Terminal == addr })
	h.reported(addr)
	h.damage(r, uid)
	h.eventually("the drive to end", func() bool { return r.w.Status().InFlight == 0 })
	if n := h.slots(r); n != 1 {
		t.Fatalf("%d slots in use while the terminal is live, want 1", n)
	}
	if s := r.w.Status().String(); !strings.Contains(s, "Quarantined run "+uid+" keeps its slot until its agent's terminal "+addr+" has ended (to end it: env -u HC_SOCKET HC_SESSION=") {
		t.Fatalf("status:\n%s", s)
	}
	h.hc.set(func(f *fakeHC) { f.down = true })
	h.hc.edit(addr, func(t *hc.Terminal) { t.State, t.Reason = "finished", "exited" })
	if n := h.slots(r); n != 1 {
		t.Fatalf("%d slots in use while hc does not answer, want 1", n)
	}
	if s := r.w.Status().String(); !strings.Contains(s, "keeps its slot until its agent is known to be gone, which cannot be checked now: the agent's terminal "+addr+" cannot be checked: ") {
		t.Fatalf("status:\n%s", s)
	}
	h.hc.set(func(f *fakeHC) { f.down = false })
	h.eventually("the slot to be free once the terminal has ended", func() bool { return h.status(r).InUse == 0 })
}

func TestHCAnIdleStopDoesNotWaitForAQuarantinedRunsTerminal(t *testing.T) {
	h := newHCHarness(t)
	r, uid, addr := h.launched(8 * 3600)
	h.eventually("the terminal to be adopted", func() bool { return h.runState(uid).Terminal == addr })
	h.reported(addr)
	h.damage(r, uid)
	if resp := h.ask(worker.Request{Op: "stop"}); !resp.OK {
		t.Fatalf("stop: %q", resp.Error)
	}
	h.exits(r)
	if term, err := h.hc.Get(t.Context(), addr); err != nil || term.State != hc.StateLive || h.hc.interruptCount() != 0 {
		t.Fatalf("the terminal was touched: %+v (%v)", term, err)
	}
}

// damagedAtLaunch runs a forbid job of the hc profile whose journal breaks right after the launch intent is saved.
func (h *hcHarness) damagedAtLaunch() (r *running, uid, job string) {
	h.t.Helper()
	h.capacity("2")
	j := h.kata.CreateJob(h.t, h.proj, workertest.Job{Name: "agent", Prompt: "Do the thing.", Profile: "agent", Checkout: "repo", Overlap: "forbid"})
	r = h.startHC(worker.Hooks{AfterSave: func(point string, j *worker.Journal) error {
		if point == "launching" {
			return os.WriteFile(filepath.Join(h.dirs.Runs(), j.RunUID, "run.json"), []byte("{damaged"), 0o600)
		}
		return nil
	}})
	h.admitting(r)
	uid = h.ask(worker.Request{Op: "run", Job: j.UID}).Run.RunUID
	h.within("the journal to be quarantined and the drive to end", func() bool { // the clock stands still: hc may still be at it
		s := r.w.Status()
		return len(s.Quarantined) == 1 && s.InFlight == 0
	})
	return r, uid, j.UID
}

func (h *hcHarness) abandon(uid string) {
	h.t.Helper()
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); !resp.OK {
		h.t.Fatalf("abandon: %q", resp.Error)
	}
}

// heldBack fails the test when a run of the job is not refused for the abandoned run uid.
func (h *hcHarness) heldBack(when, job, uid string) {
	h.t.Helper()
	if resp := h.ask(worker.Request{Op: "run", Job: job}); resp.OK || !strings.Contains(resp.Error, "abandoned run "+uid+" may still run") {
		h.t.Fatalf("%s, a run of the job: ok %v, %q; want it held back for the run", when, resp.OK, resp.Error)
	}
}

// hc created the terminal but its answer was lost, so the terminal's address is known from the launch's nonce only.
func TestHCAnAbandonedQuarantinedRunHoldsItsJobBackUntilTheTerminalFoundByItsNonceHasEnded(t *testing.T) {
	h := newHCHarness(t)
	h.hc.set(func(f *fakeHC) { f.runLost, f.runDown = true, true })
	r, uid, job := h.damagedAtLaunch()
	addr := h.hc.addresses()[0]
	if n := h.slots(r); n != 1 {
		t.Fatalf("%d slots in use while hc has not said whether the terminal is there, want 1", n)
	}
	h.hc.set(func(f *fakeHC) { f.down = false })
	h.abandon(uid)
	if n := h.slots(r); n != 1 {
		t.Fatalf("%d slots in use while the terminal is live, want 1", n)
	}
	status := func(keeps string) {
		t.Helper()
		if s := r.w.Status().String(); !strings.Contains(s, "Quarantined run "+uid+" "+keeps+" until its agent's terminal "+addr+" has ended (to end it: env ") {
			t.Fatalf("status:\n%s", s)
		}
	}
	status("keeps its slot and holds back its job, if that forbids overlap,")
	h.heldBack("beside the live terminal", job, uid)

	r.stop()
	r = h.startHC(worker.Hooks{})
	h.admitting(r)
	h.slots(r)
	h.heldBack("after a restart", job, uid)
	status("holds back its job, if that forbids overlap,")
	h.hc.edit(addr, func(t *hc.Terminal) { t.State, t.Reason = "finished", "exited" })
	h.eventually("the job to run again", func() bool { return h.ask(worker.Request{Op: "run", Job: job}).OK })
}

func TestHCAnAbandonAfterARestartDoesNotLetTheJobRunBesideTheLiveTerminal(t *testing.T) {
	h := newHCHarness(t)
	h.capacity("2")
	j := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "agent", Prompt: "Do the thing.", Profile: "agent", Checkout: "repo", Overlap: "forbid", Timeout: 8 * 3600})
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: j.UID}).Run.RunUID
	addr := h.terminal()
	h.reported(addr)
	h.damage(r, uid)
	r.stop()
	r = h.startHC(worker.Hooks{})
	h.admitting(r)
	h.abandon(uid)
	h.heldBack("after the restart and the abandon", j.UID, uid)
	h.hc.edit(addr, func(t *hc.Terminal) { t.State, t.Reason = "finished", "exited" })
	h.eventually("the job to run again", func() bool { return h.ask(worker.Request{Op: "run", Job: j.UID}).OK })
}

func TestHCAQuarantinedRunWhoseLaunchStartedNothingFreesItsSlotWithoutAnAbandon(t *testing.T) {
	h := newHCHarness(t)
	h.hc.set(func(f *fakeHC) { f.runFails = true })
	r, uid, job := h.damagedAtLaunch()
	if n := h.status(r).InUse; n != 1 {
		t.Fatalf("%d slots in use while hc may still be creating the terminal, want 1", n)
	}
	h.eventually("the slot to be free", func() bool { return h.slots(r) == 0 })
	if resp := h.ask(worker.Request{Op: "run", Job: job}); resp.OK || !strings.Contains(resp.Error, "tern-kata worker abandon "+uid) {
		t.Fatalf("a run of the job before the abandon: ok %v, %q", resp.OK, resp.Error)
	}
}

func TestHCAnAbandonLetsTheJobRunAgainThoughHCNeverAnswersAgain(t *testing.T) {
	h := newHCHarness(t)
	h.hc.set(func(f *fakeHC) { f.runLost, f.runDown = true, true })
	r, uid, job := h.damagedAtLaunch()
	h.abandon(uid)
	h.heldBack("while hc may still be creating the terminal", job, uid)
	h.eventually("the job to be let go", func() bool {
		h.slots(r)
		return !strings.Contains(h.ask(worker.Request{Op: "run", Job: job}).Error, "forbids overlap")
	})
}

func TestHCAFailedLookAtALiveTerminalDoesNotLetTheJobRunBesideIt(t *testing.T) {
	h := newHCHarness(t)
	h.hc.set(func(f *fakeHC) { f.runLost = true })
	r, uid, job := h.damagedAtLaunch()
	h.abandon(uid)
	h.slots(r)
	h.hc.set(func(f *fakeHC) { f.down = true })
	for range 3 {
		h.pump(time.Minute)
	}
	h.heldBack("while hc does not answer for a moment", job, uid)
	h.hc.set(func(f *fakeHC) { f.down = false })
	h.slots(r)
	h.heldBack("once hc answers again", job, uid)
	h.hc.set(func(f *fakeHC) { f.down = true })
	h.eventually("the job to be let go", func() bool {
		h.slots(r)
		return !strings.Contains(h.ask(worker.Request{Op: "run", Job: job}).Error, "forbids overlap")
	})
}
