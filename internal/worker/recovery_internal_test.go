package worker

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// The Project loop's retryPending or a cancel may drive a run before recovery comes to it. The attempt under way is this
// worker's own then, not one the last worker left. TestAWorkerKilledAtAnyJournalPointNeverSendsThePromptAgain covers those.
func TestRecoveryLeavesARunThisWorkerAlreadyDrives(t *testing.T) {
	for _, phase := range []Phase{PhaseLaunching, PhaseStarted} {
		w, j := newSessionTestWorker(t, Hooks{})
		w.ctx = context.Background()
		w.opt.Log = t.Logf
		w.flight = map[string]flight{j.RunUID: {driven: true, owes: true}}
		if _, err := w.store.Update(j.RunUID, string(phase), func(j *Journal) error { j.Phase = phase; return nil }); err != nil {
			t.Fatal(err)
		}
		w.recoverProject(&projectState{held: map[string]uint64{}}, map[string]bool{})
		w.runs.Wait()
		if got, err := w.store.Load(j.RunUID); err != nil || got.Phase != phase {
			t.Errorf("%s: %+v (%v), want the journal left as it was", phase, got, err)
		}
		if f := w.flight[j.RunUID]; !f.driven || !f.owes {
			t.Errorf("%s: flight %+v, want it still in flight", phase, f)
		}
	}
}

func TestAFailedDriveWaitsTwiceAsLongEachTimeUpToAMinute(t *testing.T) {
	w := &Worker{clock: SystemClock{}, retries: map[string]retryWait{}}
	admitted, finished := &Journal{Phase: PhaseAdmitted}, &Journal{Phase: PhaseFinished}
	waits := func(what string, seconds int) {
		t.Helper()
		if got, want := w.retries["run"].wait, time.Duration(seconds)*time.Second; got != want {
			t.Errorf("%s: waits %s, want %s", what, got, want)
		}
	}
	for _, seconds := range []int{1, 2, 4, 8, 16, 32, 60, 60} {
		w.pace("run", true, admitted, admitted)
		waits("where it was", seconds)
	}
	w.pace("run", true, admitted, finished)
	waits("after progress", 1)
	w.pace("run", true, finished, nil)
	waits("the journal cannot be read", 2)
	w.pace("run", true, admitted, &Journal{Phase: PhaseAdmitted, Cancel: &CancelRecord{By: "ann"}})
	waits("a cancel came in meanwhile", 0)
	w.pace("run", true, admitted, admitted)
	w.pace("run", false, admitted, finished)
	waits("a drive that did not fail", 0)
}

// A resume accepted while the drive that held the run is ending asks for a drive that finds the run still driven. The ending
// drive has read the journal for the last time, so the Project loop must be woken once more after it.
func TestADriveAskedForWhileOneEndsWakesTheProjectLoopAfterIt(t *testing.T) {
	for _, asked := range []bool{false, true} {
		ps := &projectState{held: map[string]uint64{}, kick: make(chan struct{}, 2)}
		var w *Worker
		var resumed atomic.Bool
		w, j := newSessionTestWorker(t, Hooks{GroupProof: func(l *LaunchRecord) (GroupProof, bool) {
			if asked && resumed.CompareAndSwap(false, true) { // as Resume does: the journal first, then the drive
				if _, err := w.store.Update("run", "resume-accepted", func(j *Journal) error { j.Phase, j.Outcome = PhaseResuming, nil; return nil }); err != nil {
					t.Error(err)
				}
				w.spawn(ps, "run")
			}
			return GroupProof{State: GroupPresent}, true
		}})
		w.ctx, w.opt.Log, w.opt.Hooks = context.Background(), t.Logf, w.store.hooks
		w.flight, w.retries = map[string]flight{}, map[string]retryWait{}
		if _, err := w.store.Update(j.RunUID, "held", func(j *Journal) error {
			j.Phase, j.Launch, j.Outcome = PhaseSettled, &LaunchRecord{PGID: 1}, &Outcome{Hold: HoldInterrupted}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		w.spawn(ps, j.RunUID)
		w.runs.Wait()
		want := 1
		if asked {
			want = 2
		}
		if f := w.flight[j.RunUID]; len(ps.kick) != want || f != (flight{owes: asked}) {
			t.Errorf("asked %v: the loop was woken %d times, want %d; flight %+v, want it owing only when resumed", asked, len(ps.kick), want, f)
		}
	}
}

// A journal recovery has just scanned cannot be read when its slot is worked out. The Project must not admit before that slot is
// known, and the next pass takes the run up.
func TestRecoveryIsIncompleteUntilEveryHeldRunsSlotIsKnown(t *testing.T) {
	w, j := newSessionTestWorker(t, Hooks{})
	w.ctx, w.opt.Log, w.flight = context.Background(), t.Logf, map[string]flight{}
	path, aside := w.store.path("run"), w.store.path("run")+".aside"
	hide := true
	w.opt.Hooks.GroupProof = func(*LaunchRecord) (GroupProof, bool) {
		if hide { // the first run's process is looked for after the scan and before the second run's journal is read again
			hide = false
			if err := errors.Join(os.Rename(path, aside), os.Mkdir(path, 0o700)); err != nil {
				t.Error(err)
			}
		}
		return GroupProof{State: GroupPresent}, true
	}
	first := *j
	first.RunUID = "a-run"
	if err := w.store.Create(&first, "admitted"); err != nil {
		t.Fatal(err)
	}
	for _, uid := range []string{"a-run", "run"} {
		if _, err := w.store.Update(uid, "held", func(j *Journal) error {
			j.Phase, j.Launch, j.Outcome = PhaseSettled, &LaunchRecord{PGID: 1}, &Outcome{Hold: HoldInterrupted}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	ps, done := &projectState{held: map[string]uint64{}}, map[string]bool{}
	if w.recoverProject(ps, done) || ps.recovered || len(ps.held) != 1 {
		t.Fatalf("recovered %v with slots %v, want it incomplete with the first run's slot", ps.recovered, ps.held)
	}
	if err := errors.Join(os.Remove(path), os.Rename(aside, path)); err != nil {
		t.Fatal(err)
	}
	if !w.recoverProject(ps, done) || !ps.recovered || len(ps.held) != 2 {
		t.Fatalf("recovered %v with slots %v, want both runs' slots", ps.recovered, ps.held)
	}
}

func TestAQuarantinedRunTakesNoSlotAndIsNotWaitedFor(t *testing.T) {
	w, j := newSessionTestWorker(t, Hooks{})
	w.opt.Log = t.Logf
	ps := &projectState{held: map[string]uint64{j.RunUID: 1}, kick: make(chan struct{}, 1)}
	w.projects, w.flight = []*projectState{ps}, map[string]flight{j.RunUID: {owes: true}}
	if err := os.WriteFile(w.store.path(j.RunUID), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, quarantined, err := w.scan(); err != nil || len(quarantined) != 1 {
		t.Fatalf("quarantined %v (%v)", quarantined, err)
	}
	if len(ps.held) != 0 || len(w.flight) != 0 {
		t.Errorf("slots %v, in flight %v; want none", ps.held, w.flight)
	}
}

// The agent of a run this worker drives lives on when the run's journal is quarantined, so its slot is freed only when the drive ends.
func TestAQuarantinedRunKeepsItsSlotWhileItIsDriven(t *testing.T) {
	w, j := newSessionTestWorker(t, Hooks{})
	w.opt.Log = t.Logf
	ps := &projectState{held: map[string]uint64{j.RunUID: 1}, kick: make(chan struct{}, 1)}
	w.projects, w.flight = []*projectState{ps}, map[string]flight{j.RunUID: {driven: true, owes: true}}
	if err := os.WriteFile(w.store.path(j.RunUID), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, quarantined, err := w.scan(); err != nil || len(quarantined) != 1 {
		t.Fatalf("quarantined %v (%v)", quarantined, err)
	}
	if len(ps.held) != 1 || w.inFlightLocked() != 1 {
		t.Fatalf("slots %v, in flight %v; want both kept while the agent runs", ps.held, w.flight)
	}
	if err := w.syncSlot(ps, j.RunUID); !errors.Is(err, ErrNoJournal) || len(ps.held) != 0 { // what the drive's end does
		t.Fatalf("slots %v (%v), want none once the drive has ended", ps.held, err)
	}
}
