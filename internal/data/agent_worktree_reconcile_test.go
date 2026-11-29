package data

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// pruneFrom is a Pane's PruneAgents run on gateway, answered on done: Tern lists no blocks, so every entry's agent has exited.
func pruneFrom(ctx context.Context, gateway *Gateway, done chan<- model.Msg) {
	gateway.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		return []byte(`{"sessions":[]}`), nil
	}
	messages := make(chan model.Msg, 1)
	gateway.Run(ctx, model.PruneAgents{}, messages)
	done <- <-messages
}

// Two Panes that reconcile at once may be the one that decides about a leaving entry's worktree and the one whose write drops the entry;
// whichever interleaving happens, the worktree and its branch go.
func TestTwoPanesThatPruneTheSameExitedAgentAtOnceLeaveNoWorktreeBehind(t *testing.T) {
	g, repo, path := madeWorktree(t)
	other := NewGateway(nil)
	other.workerDirs = g.workerDirs
	other.now = g.now
	other.ovnfsOnPath = g.ovnfsOnPath
	done := make(chan model.Msg, 2)
	for _, gateway := range []*Gateway{g, other} {
		go pruneFrom(t.Context(), gateway, done)
	}
	for range 2 {
		if got := (<-done).(model.AgentsPruned); got.Err != nil || len(got.Agents) != 0 {
			t.Errorf("pruned %+v", got)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) || branchesLike(t, repo, worktreeBranch) != "" {
		t.Errorf("nobody cleaned up the worktree (%v) or its branch (%q) of the agent both Panes saw exit", err, branchesLike(t, repo, worktreeBranch))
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
