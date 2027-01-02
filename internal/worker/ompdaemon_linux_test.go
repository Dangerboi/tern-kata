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

func TestRetentionKeepsAnExpiredRunWhileItsOmpDaemonHoldsItsLock(t *testing.T) {
	store := NewStore(Dirs{Config: t.TempDir(), State: t.TempDir()}, Hooks{})
	day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	const uid = "01M5JESXAK1NBYS6N2ZD9RTM0A"
	if err := store.Create(&Journal{Version: 1, RunUID: uid, ProjectUID: "P", JobUID: "J", StartedAt: day, Phase: PhaseSettled,
		Outcome: &Outcome{Status: cronjob.RunSucceeded, At: day}}, "prepared"); err != nil {
		t.Fatal(err)
	}
	daemon := filepath.Join(store.RunDir(uid), "steps", "1-1", "omp-daemon-1") // a workflow step's
	if err := os.MkdirAll(daemon, 0o700); err != nil {
		t.Fatal(err)
	}
	// The lock as omp's daemon holds it on Linux: a write lock on an open file description.
	lock, err := os.OpenFile(filepath.Join(daemon, "daemon.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	if err := unix.FcntlFlock(lock.Fd(), unix.F_OFD_SETLK, &unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart}); err != nil {
		t.Fatal(err)
	}

	removed, err := store.Retain(day.Add(time.Hour))
	if err != nil || len(removed) != 0 {
		t.Fatalf("removed %v, %v; want the run kept while its daemon lives", removed, err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	removed, err = store.Retain(day.Add(time.Hour))
	if err != nil || len(removed) != 1 {
		t.Fatalf("removed %v, %v; want the run removed once its daemon is gone", removed, err)
	}
}

func TestAFifoInPlaceOfADaemonsLockDoesNotBlockRetention(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.lock")
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	asked := make(chan struct{})
	go func() {
		_, _ = daemonLockHeld(path)
		close(asked)
	}()
	select {
	case <-asked:
	case <-time.After(EventuallyLimit):
		t.Fatal("the look at the lock waits for a writer")
	}
}
