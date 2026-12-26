package worker

import (
	"context"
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
		w, j := newSessionTestWorker(t, Hooks{GroupProof: func(l *LaunchRecord) (GroupProof, bool) {
			if asked {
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
		if len(ps.kick) != want || len(w.flight) != 0 {
			t.Errorf("asked %v: the loop was woken %d times, want %d; flight %+v", asked, len(ps.kick), want, w.flight)
		}
	}
}
