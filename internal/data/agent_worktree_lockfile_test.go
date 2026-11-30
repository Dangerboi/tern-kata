package data

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/filelock"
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

// lockFileOpenedSignal makes lockFileOpened tell the test (once) that a lock file was opened and its lock not yet tried.
func lockFileOpenedSignal(t *testing.T) <-chan struct{} {
	t.Helper()
	opened := make(chan struct{}, 1)
	lockFileOpened = func() {
		select {
		case opened <- struct{}{}:
		default:
		}
	}
	t.Cleanup(func() { lockFileOpened = nil })
	return opened
}

func TestAWaitingReadMakesNoLockFileWhenTheRemovalItWaitedOnDeletedIt(t *testing.T) {
	state := t.TempDir()
	first, err := lockWorktree(t.Context(), state, worktreeBranch, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	opened := lockFileOpenedSignal(t)
	type result struct {
		lock *worktreeLock
		err  error
	}
	done := make(chan result)
	go func() {
		l, err := lockExistingWorktree(t.Context(), state, worktreeBranch, 10*time.Second)
		done <- result{l, err}
	}()
	// The reader holds the open file: the removal deletes it only now, and gives the reader the lock after that.
	<-opened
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

func TestAFailedWaitDoesNotDeleteAFileAnotherHolderLocksNow(t *testing.T) {
	state := t.TempDir()
	var other *os.File
	// Between this call's making the file and its try of the lock, another process opens the file and locks it.
	lockFileOpened = func() {
		f, err := os.OpenFile(worktreeLockPath(state, worktreeBranch), os.O_RDWR, 0o600)
		if err != nil {
			t.Error(err)
			return
		}
		if err := filelock.TryLock(f); err != nil {
			t.Error(err)
		}
		other = f
	}
	t.Cleanup(func() { lockFileOpened = nil })
	if l, err := lockWorktree(t.Context(), state, worktreeBranch, 0); err == nil {
		l.release()
		t.Fatal("the lock was taken from its holder")
	}
	defer other.Close()
	if !worktreeLockExists(state, worktreeBranch) {
		t.Error("the call that gave up deleted the file whose lock the other holds")
	}
}

func TestACancelledCallerStopsWaitingForTheLock(t *testing.T) {
	state := t.TempDir()
	first, err := lockWorktree(t.Context(), state, worktreeBranch, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer first.release()
	opened := lockFileOpenedSignal(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := lockWorktree(ctx, state, worktreeBranch, time.Hour)
		done <- err
	}()
	<-opened
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("the wait ended with %v, want the cancellation", err)
	}
}

func TestALeavingEntryOfAnIssueWithNoLockFileMakesNoLockFileAndIsNotRecorded(t *testing.T) {
	g, repo, path := madeWorktree(t)
	state, err := g.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	// A removal already ran for the Issue and deleted its lock file.
	if err := os.Remove(worktreeLockPath(state, worktreeBranch)); err != nil {
		t.Fatal(err)
	}
	ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) { return lsOf("7"), nil }})
	if got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{Workspace: repo, PaneBlock: "7"})); got.Err != nil || len(got.Agents) != 0 {
		t.Fatalf("prune %+v", got)
	}
	if worktreeLockExists(state, worktreeBranch) {
		t.Error("the cleanup made a lock file for an Issue that has none")
	}
	if left, _ := os.ReadDir(filepath.Join(state, "worktree-leaving")); len(left) != 0 {
		t.Errorf("an entry with nothing to decide about is recorded: %v", left)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the worktree went with no lock held: %v", err)
	}
}

// vanishingFind finds the worktree once and then no longer: it was removed between a start's two looks.
type vanishingFind struct {
	worktree.Backend
	finds *int
}

func (v vanishingFind) Find(ctx context.Context, req worktree.Request) (worktree.Result, bool) {
	if *v.finds++; *v.finds > 1 {
		return worktree.Result{}, false
	}
	return v.Backend.Find(ctx, req)
}

func TestAPlainStartWhoseWorktreeVanishedUnderItsLockLeavesNoLockFile(t *testing.T) {
	g, repo, _ := madeWorktree(t)
	state, err := g.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	// A worktree with no lock file (made by hand): the plain start makes the file for its second look.
	if err := os.Remove(worktreeLockPath(state, worktreeBranch)); err != nil {
		t.Fatal(err)
	}
	var finds int
	g.worktrees = vanishingFind{Backend: g.worktrees, finds: &finds}
	ternScript(g, splitReplies())
	plain := worktreeStart(repo)
	plain.Worktree = false
	if got := as[model.AgentStarted](t, run(t, g, plain)); got.Err != nil {
		t.Fatalf("start %+v", got)
	}
	if finds != 2 {
		t.Fatalf("the start looked %d times, want 2", finds)
	}
	if worktreeLockExists(state, worktreeBranch) {
		t.Error("the start left a lock file for an Issue with no worktree")
	}
}

func TestALockFileOfAnIssueWithNoWorktreeIsNotMadeByAnExistingLock(t *testing.T) {
	state := t.TempDir()
	if l, err := lockExistingWorktree(t.Context(), state, worktreeBranch, 0); l != nil || err != nil {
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

func TestAHoldEndsWhenTheWorktreeAtItsPathIsAnotherOne(t *testing.T) {
	g, dirs := agentGateway(t)
	path := t.TempDir()
	dotgit := filepath.Join(path, ".git")
	if err := os.WriteFile(dotgit, []byte("gitdir: /repo/.git/worktrees/one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.holdWorktree(dirs.State, path); err != nil {
		t.Fatal(err)
	}
	if !g.held(dirs.State, path) {
		t.Fatal("the worktree is not held")
	}
	// Removed and made again outside a start of this Pane: git wrote a new `.git` file.
	if err := os.Chtimes(dotgit, time.Now(), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if g.held(dirs.State, path) {
		t.Error("the hold of the worktree that was removed outlived it")
	}
}

func TestAHoldStaysWhenItsWorktreeIsMissingBecauseTheFolderAroundItIsToo(t *testing.T) {
	g, dirs := agentGateway(t)
	path := filepath.Join(t.TempDir(), "mount", "wt")
	// The folder around the worktree is not there (an ovnfs mount that is down): nothing says the worktree is gone.
	if err := g.holdWorktree(dirs.State, path); err != nil {
		t.Fatal(err)
	}
	if !g.held(dirs.State, path) {
		t.Error("a mount that is down ended the hold")
	}
	if _, err := os.Stat(worktreeHoldFile(dirs.State, path)); err != nil {
		t.Errorf("the hold file went: %v", err)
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

func TestAHoldEndsWhenItsParentFolderIsTheSameMountAndItsWorktreeIsGone(t *testing.T) {
	g, dirs := agentGateway(t)
	path := filepath.Join(t.TempDir(), "wt")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	device := uint64(41)
	g.dirDevice = func(string) (uint64, bool) { return device, true }
	if err := g.holdWorktree(dirs.State, path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// ovnfs stopped: its mountpoint is an empty folder on the device it is under, and the checkout is not in it.
	device = 7
	if !g.held(dirs.State, path) {
		t.Fatal("the hold ended while the folder around the worktree was on another device")
	}
	device = 41
	if g.held(dirs.State, path) {
		t.Error("the hold outlived a worktree removed by hand from a folder that is still the same mount")
	}
}

func TestAHoldThatRecordedNoDeviceStaysWhileItsPathIsMissing(t *testing.T) {
	g, dirs := agentGateway(t)
	path := filepath.Join(t.TempDir(), "wt")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	g.dirDevice = func(string) (uint64, bool) { return 0, false }
	if err := g.holdWorktree(dirs.State, path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	g.dirDevice = func(string) (uint64, bool) { return 41, true }
	if !g.held(dirs.State, path) {
		t.Error("a hold with no recorded device ended on a missing path")
	}
}

func TestTheLeavingRecordsAnotherPaneIsWritingAreNotDeleted(t *testing.T) {
	state := t.TempDir()
	e := model.AgentEntry{Worktree: "/w/one", Branch: "b"}
	recordLeaving(state, e)
	inFlight := filepath.Join(leavingFolder(state), ".tmp-123")
	if err := os.WriteFile(inFlight, []byte(`{"entry":`), 0o600); err != nil {
		t.Fatal(err)
	}
	garbage := filepath.Join(leavingFolder(state), "bad.json")
	if err := os.WriteFile(garbage, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := pendingLeaving(state, time.Now()); len(got) != 1 || got[0].Branch != "b" {
		t.Errorf("pending: %+v", got)
	}
	if _, err := os.Stat(inFlight); err != nil {
		t.Errorf("another Pane's file in flight went: %v", err)
	}
	if _, err := os.Stat(garbage); !os.IsNotExist(err) {
		t.Errorf("a record that cannot be read stayed: %v", err)
	}
}

func TestAFailedRemovalIsTriedAgainAfterAGrowingWaitAndDroppedOnlyAfterEnoughFailuresOverEnoughTime(t *testing.T) {
	state := t.TempDir()
	e := model.AgentEntry{Worktree: "/w/one", Branch: "b"}
	start := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	recordLeaving(state, e)
	if got := pendingLeaving(state, start); len(got) != 1 {
		t.Fatalf("a record with no failure is not due: %+v", got)
	}
	failLeaving(state, e, start)
	if got := pendingLeaving(state, start.Add(leavingRetryFirst-time.Second)); len(got) != 0 {
		t.Fatalf("tried again before its wait: %+v", got)
	}
	if got := pendingLeaving(state, start.Add(leavingRetryFirst)); len(got) != 1 {
		t.Fatalf("not tried again when due: %+v", got)
	}
	failLeaving(state, e, start.Add(leavingRetryFirst))
	if got := pendingLeaving(state, start.Add(leavingRetryFirst+2*leavingRetryFirst-time.Second)); len(got) != 0 {
		t.Errorf("the second wait did not double: %+v", got)
	}
	if leavingBackoff(100) != leavingRetryMax {
		t.Errorf("the wait is not capped: %v", leavingBackoff(100))
	}
	// Two days closed, then one more failure: too few failures to drop the record.
	failLeaving(state, e, start.Add(48*time.Hour))
	if got := pendingLeaving(state, start.Add(72*time.Hour)); len(got) != 1 {
		t.Fatalf("one failure after a long gap dropped the record: %+v", got)
	}
	// The first five failures come within 15 minutes; two days closed and one more still leave the record: only failures at the capped
	// wait count toward giving it up.
	quick := model.AgentEntry{Worktree: "/w/three", Branch: "d"}
	recordLeaving(state, quick)
	at := start
	for range 5 {
		failLeaving(state, quick, at)
		rec, _ := readLeavingRecord(leavingRecordFile(state, quick))
		at = rec.NextTry
	}
	failLeaving(state, quick, start.Add(48*time.Hour))
	if _, ok := readLeavingRecord(leavingRecordFile(state, quick)); !ok {
		t.Fatal("five quick failures and one after two days dropped the record")
	}
	// Failures, however many, within the first day keep it.
	other := model.AgentEntry{Worktree: "/w/two", Branch: "c"}
	recordLeaving(state, other)
	for i := range 20 {
		failLeaving(state, other, start.Add(time.Duration(i)*time.Minute))
	}
	rec, ok := readLeavingRecord(leavingRecordFile(state, other))
	if !ok || rec.Failures != 20 {
		t.Fatalf("a burst of failures dropped the record: %+v, %v", rec, ok)
	}
	// Enough failures at the capped wait, over enough time, drop it: tries are made as they fall due.
	steady := model.AgentEntry{Worktree: "/w/four", Branch: "e"}
	recordLeaving(state, steady)
	at = start
	for i := 0; ; i++ {
		failLeaving(state, steady, at)
		rec, ok := readLeavingRecord(leavingRecordFile(state, steady))
		if !ok {
			if at.Sub(start) < leavingGiveUpAfter {
				t.Fatalf("dropped after %v, before %v", at.Sub(start), leavingGiveUpAfter)
			}
			break
		}
		if i > 100 {
			t.Fatal("the record never went")
		}
		at = rec.NextTry
	}
}

func TestAStartThatUsesAWorktreeClearsTheLeavingRecordOfAnEarlierAgentThere(t *testing.T) {
	g, repo, path := madeWorktree(t)
	state, err := g.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	left := model.AgentEntry{Worktree: path, Branch: worktreeBranch, Block: "9"}
	recordLeaving(state, left)
	failLeaving(state, left, time.Now())
	if _, ok := readLeavingRecord(leavingRecordFile(state, left)); !ok {
		t.Fatal("no record to clear")
	}
	if started := as[model.AgentStarted](t, run(t, g, worktreeStart(repo))); started.Err != nil || started.Entry.Worktree != path {
		t.Fatalf("start: %+v", started)
	}
	if _, ok := readLeavingRecord(leavingRecordFile(state, left)); ok {
		t.Error("the next agent in the worktree inherits the earlier agent's failed removals")
	}
}
