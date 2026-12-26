package worker

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/hc"
)

func TestWhatAQuarantinedRunsLastStateSaysAboutItsSlotAndGate(t *testing.T) {
	launch := &LaunchRecord{PGID: 1}
	for _, c := range []struct {
		name                  string
		edit                  func(*Journal)
		group                 GroupState
		kept, keptIfAbandoned bool
		until                 string
	}{
		{"admitted, no process yet", func(*Journal) {}, GroupPresent, false, false, "next look"},
		{"caught while the agent was being started", func(j *Journal) { j.Phase = PhaseLaunching }, GroupGone, true, false, "someone abandons it"},
		{"started, process there", func(j *Journal) { j.Phase, j.Launch = PhaseStarted, launch }, GroupPresent, true, true, "its process group 1 is gone"},
		{"started, process cannot be checked", func(j *Journal) { j.Phase, j.Launch = PhaseStarted, launch }, GroupUnchecked, true, true, "cannot be checked now: the agent's process group 1 cannot be checked"},
		{"started, process gone", func(j *Journal) { j.Phase, j.Launch = PhaseStarted, launch }, GroupGone, false, false, "next look"},
		{"a woken agent", func(j *Journal) { j.Phase, j.Wake = PhaseLaunching, &WakeRecord{} }, GroupPresent, false, false, "next look"},
		{"over", func(j *Journal) { j.Phase, j.Launch, j.Outcome = PhaseSettled, launch, &Outcome{} }, GroupPresent, false, false, "next look"},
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
		st := w.Status() // any scan may find it
		if len(st.QuarantinedSlots) != 1 || !strings.Contains(st.QuarantinedSlots[0].Until, c.until) {
			t.Errorf("%s: status says %+v, want until %q", c.name, st.QuarantinedSlots, c.until)
		}
		if len(w.flight) != 0 || len(ps.kick) != 1 {
			t.Errorf("%s: in flight %v, woken %d times; want nothing waited for and the Project woken", c.name, w.flight, len(ps.kick))
		}
		w.retryPending(ps, true)
		if got := len(ps.held) == 1; got != c.kept {
			t.Errorf("%s: slot kept %v, want %v", c.name, got, c.kept)
		}
		if got := w.store.ClosingRun("", "") != ""; got != (c.name != "over") {
			t.Errorf("%s: gate closed %v before the abandon", c.name, got)
		}
		if _, err := w.acknowledge(j.RunUID, "", "ann"); err != nil {
			t.Fatal(err)
		}
		w.retryPending(ps, true)
		if got := len(ps.held) == 1; got != c.keptIfAbandoned {
			t.Errorf("%s, abandoned: slot kept %v, want %v", c.name, got, c.keptIfAbandoned)
		}
		if got, want := w.store.ClosingRun("", "") != "", c.keptIfAbandoned; got != want {
			t.Errorf("%s, abandoned: gate closed %v, want %v", c.name, got, want)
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

// A drive reads that its run owes a report, and a scan quarantines the journal before the drive has ended.
func TestAQuarantineWhileADriveEndsLeavesNothingToWaitFor(t *testing.T) {
	w, j := newSessionTestWorker(t, Hooks{})
	w.opt.Log, w.store.onQuarantine, w.retries = t.Logf, w.quarantined, map[string]retryWait{}
	w.flight = map[string]flight{j.RunUID: {driven: true, owes: true}}
	if err := os.WriteFile(w.store.path(j.RunUID), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, quarantined, err := w.store.Scan(); err != nil || len(quarantined) != 1 {
		t.Fatalf("quarantined %v (%v)", quarantined, err)
	}
	if wake := w.endFlight(j.RunUID, true); !wake || len(w.flight) != 0 {
		t.Fatalf("in flight %v, the Project woken: %v; want nothing in flight and a wake for the slot", w.flight, wake)
	}
}

// Only a quarantined run is judged by its last known process: a run whose folder cannot be found for a moment keeps its slot.
func TestARunWhoseFolderIsMissingKeepsItsSlot(t *testing.T) {
	w, j := newSessionTestWorker(t, Hooks{})
	w.opt.Log, w.flight = t.Logf, map[string]flight{}
	ps := &projectState{held: map[string]uint64{j.RunUID: 1}, kick: make(chan struct{}, 1)}
	if err := os.Rename(w.store.dirs.Runs(), w.store.dirs.Runs()+".away"); err != nil {
		t.Fatal(err)
	}
	w.retryPending(ps, true)
	if len(ps.held) != 1 {
		t.Fatal("the slot was freed")
	}
}

func TestAQuarantinedRunsSlotIsFreedAlsoWhenItsFolderIsTakenAway(t *testing.T) {
	w, j := newSessionTestWorker(t, Hooks{})
	w.opt.Log, w.flight, w.store.onQuarantine = t.Logf, map[string]flight{}, w.quarantined
	ps := &projectState{held: map[string]uint64{j.RunUID: 1}, kick: make(chan struct{}, 1)}
	if err := os.WriteFile(w.store.path(j.RunUID), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.store.Scan(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(w.store.Quarantined(j.RunUID)); err != nil {
		t.Fatal(err)
	}
	w.retryPending(ps, true)
	if len(ps.held) != 0 {
		t.Fatal("the slot stays taken")
	}
}

// emptyHC is an hc server that holds no terminal, and breaks the run's journal as it says so.
type emptyHC struct {
	hc.Client
	journal string
}

func (e emptyHC) Info(context.Context) (hc.ServerInfo, error) {
	return hc.ServerInfo{CoreID: "core"}, nil
}

func (e emptyHC) List(context.Context, bool, map[string]string) ([]string, error) {
	return nil, os.WriteFile(e.journal, []byte("{"), 0o600)
}

// hc is proven to have started nothing, and the journal breaks before that can be saved.
func TestAnHCLaunchProvenToHaveStartedNothingIsRememberedWithoutItsJournal(t *testing.T) {
	for name, left := range map[string]time.Duration{"deadline ahead": time.Hour, "deadline passed": -time.Second} {
		w, j := newSessionTestWorker(t, Hooks{})
		w.opt.Log, w.hcli = t.Logf, emptyHC{journal: w.store.path(j.RunUID)}
		now := time.Now()
		j, err := w.store.Update(j.RunUID, "launching", func(j *Journal) error {
			return j.markLaunchingHC(&HCRecord{CoreID: "core", LaunchedAt: now.Add(-time.Hour), Deadline: now.Add(left)})
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.resolveHCLaunch(t.Context(), j); err == nil {
			t.Errorf("%s: the broken journal went unnoticed", name)
		}
		if last := w.store.lastKnown(j.RunUID); last == nil || w.life(last).lostOccupies(last, false) {
			t.Errorf("%s: last known %+v, want no process", name, last)
		}
	}
}

// A full disk can be what broke the journal: what the next start needs is written once it can be.
func TestWhatAQuarantinedRunLeavesTheNextStartIsWrittenOnceItCanBe(t *testing.T) {
	w, j := newSessionTestWorker(t, Hooks{})
	if err := os.WriteFile(w.store.path(j.RunUID), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	blocker := w.store.RunDir(j.RunUID) + "/" + lostRunFile
	if err := os.MkdirAll(blocker+"/full", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, moved, err := w.store.Scan(); err != nil || len(moved) != 1 {
		t.Fatalf("quarantined %v (%v)", moved, err)
	}
	if err := os.RemoveAll(w.store.Quarantined(j.RunUID) + "/" + lostRunFile); err != nil {
		t.Fatal(err)
	}
	_ = w.store.lostGates("")
	next := NewStore(w.store.dirs, Hooks{})
	next.SeedLostGates()
	if next.ClosingRun("", "") != j.RunUID || next.lastKnown(j.RunUID) == nil {
		t.Fatal("the next start does not know the run")
	}

	// A drive under way learns more of the process after the journal is gone.
	w.store.noteProcess(j.RunUID, func(j *Journal) { j.Phase, j.Launch = PhaseStarted, &LaunchRecord{PGID: 7} })
	next = NewStore(w.store.dirs, Hooks{})
	next.SeedLostGates()
	if last := next.lastKnown(j.RunUID); last == nil || last.Launch == nil || last.Launch.PGID != 7 {
		t.Fatalf("the next start knows %+v, want the process noted last", last)
	}
}

// The worker ends, or the move fails, after lostRunFile was written into the run's folder and before the folder moved.
func TestAGateSurvivesAWorkerThatEndsBeforeItsQuarantinedRunHasMoved(t *testing.T) {
	w, j := newSessionTestWorker(t, Hooks{})
	if err := os.WriteFile(w.store.path(j.RunUID), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	inTheWay := w.store.Quarantined(j.RunUID)
	if err := os.MkdirAll(inTheWay+"/full", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, moved, err := w.store.Scan(); err == nil || len(moved) != 0 {
		t.Fatalf("quarantined %v (%v), want a failed move", moved, err)
	}
	if err := os.RemoveAll(inTheWay); err != nil {
		t.Fatal(err)
	}
	next := NewStore(w.store.dirs, Hooks{})
	next.SeedLostGates()
	if _, moved, err := next.Scan(); err != nil || len(moved) != 1 {
		t.Fatalf("quarantined %v (%v)", moved, err)
	}
	if next.ClosingRun("", "") != j.RunUID || next.lastKnown(j.RunUID) == nil {
		t.Fatal("the gate is open")
	}
}

func TestAFailedWriteForAnUnmovedRunDoesNotStandInTheWayOfItsMove(t *testing.T) {
	w, j := newSessionTestWorker(t, Hooks{})
	w.store.unsaved = map[string]struct{}{j.RunUID: {}}
	w.store.lostGates("")
	if _, err := os.Stat(w.store.Quarantined(j.RunUID)); err == nil {
		t.Fatal("the quarantine folder was made before the move")
	}
}

func TestCancelRequestsLeftForTheNextPollSayWhyOnceEach(t *testing.T) {
	w, j := newSessionTestWorker(t, Hooks{})
	if err := os.WriteFile(w.store.path(j.RunUID), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	lines := 0
	w.opt.Log = func(string, ...any) { lines++ }
	ps := &projectState{}
	for range 3 {
		for _, uid := range []string{"request-a", "request-b"} {
			if w.answerCancelRequest(t.Context(), ps, CronRequest{UID: uid, RunUID: j.RunUID}) {
				t.Fatalf("%s was taken as answered while its run waits for quarantine", uid)
			}
		}
	}
	if lines != 2 {
		t.Fatalf("%d lines logged, want one per request", lines)
	}
}
