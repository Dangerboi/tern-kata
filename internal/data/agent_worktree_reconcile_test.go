package data

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestTheCleanupIsTheOneWhoHoldsTheLeavingEntrysLockEvenWhenAnotherPanesWriteDroppedIt(t *testing.T) {
	g, _, path := madeWorktree(t)
	file, err := g.agentsFile()
	if err != nil {
		t.Fatal(err)
	}
	leaving, err := ReadAgents(file)
	if err != nil || len(leaving) == 0 {
		t.Fatalf("entries %v, %v", leaving, err)
	}
	// This Pane decided to drop the entries and took their locks; another Pane's reconcile wrote the drop first, so this Pane's own write
	// dropped nothing.
	locks := g.lockLeaving(leaving)
	defer locks.release()
	agentsExited(t, g)
	_, err = UpdateAgents(file, func(list []model.AgentEntry) []model.AgentEntry { return list })
	if err != nil {
		t.Fatal(err)
	}
	g.retireAgents(t.Context(), nil, locks)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("nobody cleaned up the worktree of the entries both Panes saw leave: %v", err)
	}
}

func TestTheReadThatWaitsOutlastsALockTheShortReadGaveUpOn(t *testing.T) {
	g, repo, _ := madeWorktree(t)
	agentsExited(t, g)
	state, err := g.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	oldRead, oldLock := worktreeReadWait, worktreeLockWait
	worktreeReadWait, worktreeLockWait = 30*time.Millisecond, 10*time.Second
	t.Cleanup(func() { worktreeReadWait, worktreeLockWait = oldRead, oldLock })
	lock, err := lockWorktree(state, worktreeBranch, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if short := readWorktree(t, g, repo, worktreeBranch); !short.Busy || short.Waited {
		t.Errorf("the short read: %+v, want busy and not waited", short)
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		lock.release()
	}()
	waiting := as[model.IssueWorktreeRead](t, run(t, g, model.ReadIssueWorktree{Request: 5, IssueUID: "U1", ProjectName: "demo", Workspace: repo, WorkBranch: worktreeBranch, Wait: true}))
	if waiting.Busy || !waiting.Waited || !waiting.Worktree.Found || waiting.Err != nil {
		t.Errorf("the read that waits: %+v, want the worktree once the lock freed", waiting)
	}
}

func TestAPersonsLinkedWorktreeOnTheIssuesBranchIsNeitherShownNorRemoved(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	repo := worktreeRepo(t)
	mine := filepath.Join(filepath.Dir(repo), "my-own-folder")
	gitOutput(t, repo, "worktree", "add", "-q", "-b", worktreeBranch, mine)
	if read := readWorktree(t, g, repo, worktreeBranch); read.Err != nil || read.Worktree.Found {
		t.Fatalf("the card shows the person's worktree: %+v", read)
	}
	for _, path := range []string{"", mine} {
		got := as[model.IssueWorktreeRemoved](t, run(t, g, model.RemoveIssueWorktree{IssueUID: "U1", ProjectName: "demo", Workspace: repo, WorkBranch: worktreeBranch, Path: path}))
		if got.Err == nil {
			t.Errorf("path %q: Shift+W removed the person's worktree: %+v", path, got)
		}
	}
	if _, err := os.Stat(mine); err != nil {
		t.Errorf("the person's worktree is gone: %v", err)
	}
	if branchesLike(t, repo, worktreeBranch) == "" {
		t.Error("the person's branch is gone")
	}
}

func TestAWorktreeSkippedBecauseItsLockWasBusyIsCleanedUpByALaterReconcile(t *testing.T) {
	g, _, path := madeWorktree(t)
	file, err := g.agentsFile()
	if err != nil {
		t.Fatal(err)
	}
	state, err := g.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	leaving, err := ReadAgents(file)
	if err != nil || len(leaving) == 0 {
		t.Fatalf("entries %v, %v", leaving, err)
	}
	// Another start or removal holds the branch's lock while the entries leave.
	busy, err := lockWorktree(state, leaving[0].Branch, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	locks := g.lockLeaving(leaving)
	agentsExited(t, g)
	g.retireAgents(t.Context(), leaving, locks)
	locks.release()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the worktree went while its lock was held elsewhere: %v", err)
	}
	// A reconcile while the lock is still held leaves it queued.
	if _, _, _, err := g.reconcileAgents(t.Context(), file, "", false, func(string) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the worktree went while its lock was held elsewhere: %v", err)
	}
	busy.release()
	if _, _, _, err := g.reconcileAgents(t.Context(), file, "", false, func(string) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a later reconcile did not clean up the worktree: %v", err)
	}
}

func TestTheAgentsFileAndNotAStaleSnapshotDecidesWhetherAWorktreeIsStillUsed(t *testing.T) {
	g, _, path := madeWorktree(t)
	file, err := g.agentsFile()
	if err != nil {
		t.Fatal(err)
	}
	leaving, err := ReadAgents(file)
	if err != nil || len(leaving) == 0 {
		t.Fatalf("entries %v, %v", leaving, err)
	}
	// The write of this Pane's snapshot still held an agent another Pane has since dropped: nothing runs in the worktree now.
	locks := g.lockLeaving(leaving)
	defer locks.release()
	agentsExited(t, g)
	g.retireAgents(t.Context(), nil, locks)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the worktree stayed because of an entry agents.json no longer holds: %v", err)
	}
}
