package worker_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

// ownDaemon checks that dir is a private folder inside the run's folder.
func ownDaemon(t *testing.T, h *harness, uid, dir string) {
	t.Helper()
	if rel, err := filepath.Rel(filepath.Join(h.dirs.Runs(), uid), dir); err != nil || !filepath.IsLocal(rel) {
		t.Fatalf("OMP_DAEMON_DIR = %q, want a folder inside the folder of run %s", dir, uid)
	}
	info, err := os.Stat(dir)
	if runtime.GOOS == "windows" { // the job proved the daemon gone with the attempt, so its folder went too
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the daemon folder of a finished attempt is still there: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("the daemon folder has mode %o, want 700", info.Mode().Perm())
	}
}

// Every agent step gets its own daemon, whatever daemon the user's own variables name.
func TestEachAgentAttemptGetsAnOmpDaemonOfItsOwn(t *testing.T) {
	h := buildHarness(t) // not newHarness: t.Setenv rules out a parallel test
	shared := t.TempDir()
	t.Setenv("OMP_DAEMON_DIR", shared)
	t.Setenv("OMP_DAEMON_TCP", "127.0.0.1:4567")
	t.Setenv("OMP_DAEMON_IDLE_GRACE_MS", "-1") // omp's "never exit"
	t.Setenv("OMP_DAEMON_RESUME_LEASE_GRACE_MS", "3600000")
	wf := h.kata.CreateWorkflow(t, h.proj, "two agents",
		workertest.Step{Key: "first", Prompt: "Do the first."},
		workertest.Step{Key: "second", Prompt: "Do the second.", After: []string{"first"}})
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "agents", Workflow: wf.UID, Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.runWorkflow(r, job)
	h.settled(uid)

	launches := h.launches()
	if len(launches) != 2 {
		t.Fatalf("%d launches, want 2", len(launches))
	}
	var dirs []string
	for _, l := range launches {
		dir, _ := l["daemon_dir"].(string)
		ownDaemon(t, h, uid, dir)
		if tcp := l["daemon_tcp"]; tcp != "" {
			t.Errorf("OMP_DAEMON_TCP = %q, want it emptied", tcp)
		}
		if grace := l["daemon_grace"]; grace != "" {
			t.Errorf("the daemon's grace variables are %q, want them emptied", grace)
		}
		dirs = append(dirs, dir)
	}
	if dirs[0] == dirs[1] || dirs[0] == shared {
		t.Errorf("the attempts' daemon folders are %q", dirs)
	}
}
