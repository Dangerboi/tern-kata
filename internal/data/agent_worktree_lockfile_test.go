package data

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

func TestAShiftStartRefusedAtTheWorktreeLeavesNoLockFile(t *testing.T) {
	plainRoute(t)
	g, dirs := agentGateway(t)
	repo := worktreeRepo(t)
	gitOutput(t, repo, "checkout", "-q", "--detach")
	got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
	if got.Err == nil {
		t.Fatalf("start %+v", got)
	}
	if worktreeLockExists(dirs.State, worktreeBranch) {
		t.Error("the refused start left a lock file that later plain starts would wait on")
	}
}

func TestAWaitingReadMakesNoLockFileWhenTheRemovalItWaitedOnDeletedIt(t *testing.T) {
	state := t.TempDir()
	first, err := lockWorktree(state, worktreeBranch, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		lock *worktreeLock
		err  error
	}
	done := make(chan result)
	go func() {
		l, err := lockExistingWorktree(state, worktreeBranch, 10*time.Second)
		done <- result{l, err}
	}()
	// The reader is waiting once it holds the open file: give it the lock only after the file is gone.
	first.forget()
	first.release()
	got := <-done
	if got.err != nil || got.lock != nil {
		t.Fatalf("lock %v, %v; want none", got.lock, got.err)
	}
	if worktreeLockExists(state, worktreeBranch) {
		t.Error("the waiting read made a lock file for an Issue with no worktree")
	}
}

func TestALockFileOfAnIssueWithNoWorktreeIsNotMadeByAnExistingLock(t *testing.T) {
	state := t.TempDir()
	if l, err := lockExistingWorktree(state, worktreeBranch, 0); l != nil || err != nil {
		t.Fatalf("lock %v, %v", l, err)
	}
	if worktreeLockExists(state, worktreeBranch) {
		t.Error("a lock file was made")
	}
}

func TestAHoldEndsWhenItsWorktreeWasRemovedByHand(t *testing.T) {
	g, dirs := agentGateway(t)
	path := filepath.Join(t.TempDir(), "wt")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := g.holdWorktree(dirs.State, path); err != nil {
		t.Fatal(err)
	}
	if !g.held(dirs.State, path) {
		t.Fatal("the worktree is not held")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if g.held(dirs.State, path) {
		t.Error("the hold outlived the worktree removed by hand")
	}
	if _, err := os.Stat(worktreeHoldFile(dirs.State, path)); !os.IsNotExist(err) {
		t.Errorf("the hold file stayed: %v", err)
	}
}

func TestAStartThatMakesAWorktreeAtAHeldPathStartsUnheld(t *testing.T) {
	plainRoute(t)
	g, dirs := agentGateway(t)
	repo := worktreeRepo(t)
	path := filepath.Join(filepath.Dir(repo), "demo-worktrees", "omp-ab12-fix-it")
	if err := g.holdWorktree(dirs.State, path); err != nil {
		t.Fatal(err)
	}
	ternScript(g, map[string]func() ([]byte, error){"split": ternOut(`{"session": 1, "tab": 2, "block": 31}`)})
	got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
	if got.Err != nil {
		t.Fatalf("start %+v", got)
	}
	if g.held(dirs.State, path) {
		t.Error("the new worktree inherited the hold of the one removed by hand")
	}
}

func TestTheLockWaitCoversTheSlowestHolder(t *testing.T) {
	if worktreeLockWait < worktree.AddTimeout()+ovnfsTimeout+4*ternTimeout {
		t.Fatalf("a start waits %v for the lock, less than an add, its rollback and the launch's tern calls can take", worktreeLockWait)
	}
}
