package data

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worktree"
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
	lock, err := lockWorktree(t.Context(), state, worktreeBranch, time.Second)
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
	waiting := as[model.IssueWorktreeRead](t, run(t, g, model.ReadIssueWorktree{Request: 5, IssueUID: "U1", Wait: true, WorktreeSite: model.WorktreeSite{ProjectName: "demo", Workspace: repo, WorkBranch: worktreeBranch}}))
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
		got := as[model.IssueWorktreeRemoved](t, run(t, g, model.RemoveIssueWorktree{IssueUID: "U1", Path: path, WorktreeSite: model.WorktreeSite{ProjectName: "demo", Workspace: repo, WorkBranch: worktreeBranch}}))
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

func TestAWorktreeSkippedBecauseItsLockWasBusyIsCleanedUpByALaterReconcileAlsoAfterARestart(t *testing.T) {
	g, repo, path := madeWorktree(t)
	state, err := g.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	// Another start or removal holds the branch's lock while the agent's entry leaves.
	busy, err := lockWorktree(t.Context(), state, worktreeBranch, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) { return lsOf("7"), nil }})
	prune := func() {
		t.Helper()
		if got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{Workspace: repo, PaneBlock: "7"})); got.Err != nil || len(got.Agents) != 0 {
			t.Fatalf("prune %+v", got)
		}
	}
	prune()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the worktree went while its lock was held elsewhere: %v", err)
	}
	// A reconcile while the lock is still held leaves it queued.
	prune()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the worktree went while its lock was held elsewhere: %v", err)
	}
	busy.release()
	// The Pane that saw the lock busy is gone: another Pane's reconcile cleans the worktree up.
	restarted := NewGateway(nil)
	restarted.workerDirs = g.workerDirs
	restarted.now = g.now
	restarted.ovnfsOnPath = g.ovnfsOnPath
	done := make(chan model.Msg, 1)
	pruneFrom(t.Context(), restarted, done)
	if got := (<-done).(model.AgentsPruned); got.Err != nil {
		t.Fatalf("prune %+v", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a later reconcile did not clean up the worktree: %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(state, "worktree-leaving")); len(left) != 0 {
		t.Errorf("the record of a cleaned-up worktree is still there: %v", left)
	}
}

func TestAWorktreeWhoseRemovalFailedOrWhoseCheckCouldNotAskTernIsTriedAgainByALaterReconcile(t *testing.T) {
	g, repo, path := madeWorktree(t)
	// A removal that errors once: the entry has left agents.json, and the next reconcile removes the worktree.
	var failures int
	g.worktrees = failingRemoval{Backend: g.worktrees, failures: &failures, until: 1}
	ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) { return lsOf("7"), nil }})
	prune := func() {
		t.Helper()
		if got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{Workspace: repo, PaneBlock: "7"})); got.Err != nil || len(got.Agents) != 0 {
			t.Fatalf("prune %+v", got)
		}
	}
	prune()
	if _, err := os.Stat(path); err != nil || failures != 1 {
		t.Fatalf("after the failing removal: %v, %d failures", err, failures)
	}
	// A failed removal waits out its backoff; a later reconcile past it retries.
	base := g.now()
	g.now = func() time.Time { return base.Add(leavingRetryFirst) }
	prune()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the next reconcile did not retry the removal that failed: %v", err)
	}
}

func TestAWorktreeIsKeptForTheNextReconcileWhenTernDoesNotAnswerWhetherAnAgentStillRunsThere(t *testing.T) {
	g, repo, path := madeWorktree(t)
	state, err := g.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	file, err := g.agentsFile()
	if err != nil {
		t.Fatal(err)
	}
	// A second agent joins the worktree (block 32); the first (31) exits.
	ternScript(g, map[string]func() ([]byte, error){"split": ternOut(`{"session": 1, "tab": 2, "block": 32}`)})
	if started := as[model.AgentStarted](t, run(t, g, worktreeStart(repo))); started.Err != nil || started.Entry.Block != "32" {
		t.Fatalf("second start: %+v", started)
	}
	// Tern answers the reconcile's own read, then, once entry 31 is gone from agents.json, not the cleanup's check of who uses the worktree.
	silent := true
	live := []string{"7", "32"}
	ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) {
		if entries, _ := ReadAgents(file); silent && !slices.ContainsFunc(entries, func(e model.AgentEntry) bool { return e.Block == "31" }) {
			return nil, errors.New("tern did not answer")
		}
		return lsOf(live...), nil
	}})
	prune := func() {
		t.Helper()
		if got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{Workspace: repo, PaneBlock: "7"})); got.Err != nil {
			t.Fatalf("prune %+v", got)
		}
	}
	prune()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the worktree went although it could not be told whether an agent runs in it: %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(state, "worktree-leaving")); len(left) != 1 {
		t.Fatalf("the entry that could not be decided about is not recorded: %v", left)
	}
	// Tern answers again and the second agent is gone too: the next reconcile finishes the cleanup of the first.
	silent, live = false, []string{"7"}
	prune()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the next reconcile did not clean up the worktree: %v", err)
	}
}

// failingRemoval fails the cleanup's removal of a worktree until it has failed until times.
type failingRemoval struct {
	worktree.Backend
	failures *int
	until    int
}

func (f failingRemoval) RemoveIfDone(ctx context.Context, req worktree.Lookup) (bool, error) {
	if *f.failures < f.until {
		*f.failures++
		return false, errors.New("git could not remove the worktree")
	}
	return f.Backend.RemoveIfDone(ctx, req)
}

// needsOvnfs answers every cleanup as a Pane without ovnfs does for an ovnfs checkout.
type needsOvnfs struct{ worktree.Backend }

func (needsOvnfs) RemoveIfDone(context.Context, worktree.Lookup) (bool, error) {
	return false, worktree.ErrNeedsOvnfs
}

func TestAnOvnfsCheckoutThatThisPaneCannotDecideAboutKeepsItsLeavingRecordWithoutFailures(t *testing.T) {
	g, repo, path := madeWorktree(t)
	state, err := g.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	g.worktrees = needsOvnfs{Backend: g.worktrees}
	ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) { return lsOf("7"), nil }})
	for range 3 {
		if got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{Workspace: repo, PaneBlock: "7"})); got.Err != nil {
			t.Fatalf("prune %+v", got)
		}
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the worktree went: %v", err)
	}
	left, _ := os.ReadDir(filepath.Join(state, "worktree-leaving"))
	if len(left) != 1 {
		t.Fatalf("the record is gone or doubled: %v", left)
	}
	if rec, ok := readLeavingRecord(filepath.Join(state, "worktree-leaving", left[0].Name())); !ok || !rec.FirstFailure.IsZero() {
		t.Errorf("the record %+v, %v: a Pane that cannot decide counted a failure", rec, ok)
	}
}

func TestTheAgentsFileAndNotAStaleSnapshotDecidesWhetherAWorktreeIsStillUsed(t *testing.T) {
	g, repo, path := madeWorktree(t)
	// Another Pane drops the agent's entry between this Pane's read of the file and its write: its snapshot still holds the agent.
	ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) {
		agentsExited(t, g)
		return lsOf("7"), nil
	}})
	if got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{Workspace: repo, PaneBlock: "7"})); got.Err != nil {
		t.Fatalf("prune %+v", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the worktree stayed because of an entry agents.json no longer holds: %v", err)
	}
}
