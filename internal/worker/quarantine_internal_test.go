package worker

import (
	"os"
	"testing"
	"time"
)

func TestWhatAQuarantinedRunsLastStateSaysAboutItsSlot(t *testing.T) {
	launch := &LaunchRecord{PGID: 1}
	for _, c := range []struct {
		name                  string
		edit                  func(*Journal)
		group                 GroupState
		kept, keptIfAbandoned bool
	}{
		{"admitted, no process yet", func(*Journal) {}, GroupPresent, false, false},
		{"caught while the agent was being started", func(j *Journal) { j.Phase = PhaseLaunching }, GroupGone, true, false},
		{"started, process there", func(j *Journal) { j.Phase, j.Launch = PhaseStarted, launch }, GroupPresent, true, true},
		{"started, process cannot be checked", func(j *Journal) { j.Phase, j.Launch = PhaseStarted, launch }, GroupUnchecked, true, true},
		{"started, process gone", func(j *Journal) { j.Phase, j.Launch = PhaseStarted, launch }, GroupGone, false, false},
		{"a woken agent", func(j *Journal) { j.Phase, j.Wake = PhaseLaunching, &WakeRecord{} }, GroupPresent, false, false},
		{"over", func(j *Journal) { j.Phase, j.Launch, j.Outcome = PhaseSettled, launch, &Outcome{} }, GroupPresent, false, false},
	} {
		w, j := newSessionTestWorker(t, Hooks{})
		w.opt.Log, w.flight = t.Logf, map[string]flight{j.RunUID: {owes: true}}
		w.opt.Hooks.GroupProof = func(*LaunchRecord) (GroupProof, bool) { return GroupProof{State: c.group}, true }
		w.store.onQuarantine = w.quarantined
		if _, err := w.store.Update(j.RunUID, "edited", func(j *Journal) error { c.edit(j); return nil }); err != nil {
			t.Fatal(err)
		}
		ps := &projectState{held: map[string]uint64{j.RunUID: 1}, kick: make(chan struct{}, 1)}
		w.projects = []*projectState{ps}
		if err := os.WriteFile(w.store.path(j.RunUID), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		w.Status() // any scan may find it
		if len(w.flight) != 0 || len(ps.kick) != 1 {
			t.Errorf("%s: in flight %v, woken %d times; want nothing waited for and the Project woken", c.name, w.flight, len(ps.kick))
		}
		w.retryPending(ps, true)
		if got := len(ps.held) == 1; got != c.kept {
			t.Errorf("%s: slot kept %v, want %v", c.name, got, c.kept)
		}
		if _, err := w.acknowledge(j.RunUID, "", "ann"); err != nil {
			t.Fatal(err)
		}
		w.retryPending(ps, true)
		if got := len(ps.held) == 1; got != c.keptIfAbandoned {
			t.Errorf("%s, abandoned: slot kept %v, want %v", c.name, got, c.keptIfAbandoned)
		}
	}
}

// The quarantine falls between the drive's last look at the slot and its end: the pass after the drive frees it.
func TestAQuarantineWhileADriveEndsDoesNotLeakTheSlot(t *testing.T) {
	w, j := newSessionTestWorker(t, Hooks{})
	w.opt.Log, w.store.onQuarantine = t.Logf, w.quarantined
	w.flight, w.retries = map[string]flight{j.RunUID: {driven: true, owes: true}}, map[string]retryWait{}
	ps := &projectState{held: map[string]uint64{j.RunUID: 1}, kick: make(chan struct{}, 1)}
	w.projects, w.started = []*projectState{ps}, time.Now()
	if _, err := w.store.Update(j.RunUID, "edited", func(j *Journal) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.store.path(j.RunUID), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.retryPending(ps, true)
	if len(ps.held) != 1 || w.inFlightLocked() != 1 {
		t.Fatalf("slots %v, in flight %v; want both kept while the run is driven", ps.held, w.flight)
	}
	w.updateFlight(j.RunUID, func(f *flight) { *f = flight{} })
	w.retryPending(ps, true)
	if len(ps.held) != 0 {
		t.Fatalf("slots %v, want none once the drive has ended", ps.held)
	}
}
