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
		w.recoverProject(&projectState{held: map[string]string{}}, map[string]bool{})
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
