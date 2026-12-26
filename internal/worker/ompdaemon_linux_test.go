package worker

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

// holdDaemonLock takes dir's daemon.lock the way omp's daemon does on Linux, until the returned release.
func holdDaemonLock(t *testing.T, dir string) (release func()) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, "daemon.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if err := unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, &unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart}); err != nil {
		t.Fatal(err)
	}
	return func() { _ = f.Close() }
}

func TestRetentionRemovesADaemonFolderOnlyOnceItsDaemonIsGone(t *testing.T) {
	store := NewStore(Dirs{Config: t.TempDir(), State: t.TempDir()}, Hooks{})
	day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	const settled, running = "01M5JESXAK1NBYS6N2ZD9RTM0A", "01M5JESXAK1NBYS6N2ZD9RTM0B"
	for uid, phase := range map[string]Phase{settled: PhaseSettled, running: PhaseStarted} {
		j := &Journal{Version: 1, RunUID: uid, ProjectUID: "P", JobUID: "J", StartedAt: day, Phase: phase}
		if phase == PhaseSettled {
			j.Outcome = &Outcome{Status: cronjob.RunSucceeded, At: day}
		}
		if err := store.Create(j, "prepared"); err != nil {
			t.Fatal(err)
		}
	}
	mkdir := func(path ...string) string {
		dir := filepath.Join(path...)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	exists := func(path string) bool { _, err := os.Lstat(path); return err == nil }
	sweep := func(cutoff time.Time) []string {
		removed, err := store.Retain(cutoff)
		if err != nil {
			t.Fatal(err)
		}
		return removed
	}

	live := mkdir(store.RunDir(settled), "omp-daemon-1")
	release := holdDaemonLock(t, live)
	dead := mkdir(store.RunDir(settled), "steps", "1-1", "omp-daemon-2")
	holdDaemonLock(t, dead)() // its daemon exited and left the lock file
	unfinished := mkdir(store.RunDir(running), "omp-daemon-3")
	// A link is not a folder the worker made, and neither is one reached through a link.
	outside := t.TempDir()
	victim := mkdir(outside, "omp-daemon-4")
	if err := os.Symlink(victim, filepath.Join(store.RunDir(settled), "omp-daemon-5")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(store.RunDir(settled), "steps", "2-1")); err != nil {
		t.Fatal(err)
	}

	if removed := sweep(day.Add(time.Hour)); len(removed) != 0 {
		t.Fatalf("removed %v: an expired run whose daemon lives must stay", removed)
	}
	if !exists(live) || exists(dead) || !exists(unfinished) || !exists(victim) {
		t.Fatalf("live %t, dead %t, unfinished %t, linked %t; want true, false, true, true", exists(live), exists(dead), exists(unfinished), exists(victim))
	}

	release()
	sweep(day.Add(-time.Hour)) // not expired yet: only the daemon's folder goes
	if exists(live) || !exists(store.RunDir(settled)) {
		t.Fatalf("daemon folder %t, run folder %t after its daemon left; want false, true", exists(live), exists(store.RunDir(settled)))
	}
	if removed := sweep(day.Add(time.Hour)); len(removed) != 1 || !exists(victim) {
		t.Fatalf("removed %v, linked folder kept %t", removed, exists(victim))
	}
}
