//go:build !windows

package worker_test

import (
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/hc"
	"github.com/Dangerboi/tern-kata/internal/worker"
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
