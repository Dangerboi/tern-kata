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
	for _, seconds := range []int{1, 2, 4, 8, 16, 32, 60, 60} {
		want := time.Duration(seconds) * time.Second
		w.pace("run", true)
		if got := w.retries["run"].wait; got != want {
			t.Fatalf("waits %s, want %s", got, want)
		}
	}
	w.pace("run", false)
	if due := w.retryDue("run"); !due.IsZero() {
		t.Fatalf("due %s after a drive that did not fail", due)
	}
}
