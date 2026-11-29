package data

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

func TestTheCleanupAfterAnAgentIsPrunedRemovesItsFinishedWorktree(t *testing.T) {
	f := branchFixture(t)
	started := f.shiftStart(t, "", f.project.ID)
	if started.Err != nil {
		t.Fatalf("start: %+v", started)
	}
	path := started.Entry.Worktree
	// Tern lists only the Pane's block: the agent's block is gone.
	f.live = []string{"7"}
	if kept := f.prune(t); len(kept) != 0 {
		t.Fatalf("prune kept %+v", kept)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the finished worktree is still there: %v", err)
	}
}

func TestTheCleanupAfterABackgroundAgentIsClosedRemovesItsFinishedWorktree(t *testing.T) {
	f := branchFixture(t)
	got := as[model.AgentStarted](t, run(t, f.gateway, model.StartAgent{Placement: model.AgentBackground, IssueUID: f.uid, IssueRef: "demo#ab12", IssueTitle: "Agent at work",
		ProjectID: f.project.ID, ProjectName: "demo", Workspace: f.work, PaneBlock: "7", Actor: "dana", Worktree: true}))
	if got.Err != nil {
		t.Fatalf("start: %+v", got)
	}
	f.live = append(f.live, got.Entry.Block)
	if closed := as[model.AgentClosed](t, run(t, f.gateway, model.CloseAgent{Block: got.Entry.Block})); closed.Err != nil || closed.Kept {
		t.Fatalf("close %+v", closed)
	}
	if _, err := os.Stat(got.Entry.Worktree); !os.IsNotExist(err) {
		t.Errorf("the finished worktree is still there: %v", err)
	}
}

func TestTheCleanupAndAStartNeverInterleaveOnTheSameIssueWorktree(t *testing.T) {
	g, repo, path := madeWorktree(t)
	file, err := g.agentsFile()
	if err != nil {
		t.Fatal(err)
	}
	gone, err := ReadAgents(file)
	if err != nil || len(gone) != 1 {
		t.Fatalf("entries %+v, %v", gone, err)
	}
	agentsExited(t, g)
	state, err := g.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	old := worktreeLockWait
	worktreeLockWait = 50 * time.Millisecond
	t.Cleanup(func() { worktreeLockWait = old })
	// A start that has found the worktree holds its lock until its entry is written.
	release, err := lockWorktree(state, worktreeBranch)
	if err != nil {
		t.Fatal(err)
	}
	g.removeFinishedWorktrees(context.Background(), gone, nil)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the cleanup removed a worktree a start holds the lock of: %v", err)
	}
	if started := as[model.AgentStarted](t, run(t, g, worktreeStart(repo))); started.Err == nil || !strings.Contains(started.Err.Error(), "using the Issue's worktree") {
		t.Errorf("a second start while the lock is held: %+v", started)
	}
	release()
	g.removeFinishedWorktrees(context.Background(), gone, nil)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the cleanup left the finished worktree once the lock was free: %v", err)
	}
}

func TestTheCleanupReadsAgentsJsonAgainSoAStartThatWroteItsEntryKeepsTheWorktree(t *testing.T) {
	g, repo, path := madeWorktree(t)
	file, _ := g.agentsFile()
	entries, _ := ReadAgents(file)
	// The caller's view of the remaining entries is stale: another start has written its own since.
	if started := as[model.AgentStarted](t, run(t, g, worktreeStart(repo))); started.Err != nil {
		t.Fatalf("second start: %+v", started)
	}
	ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) { return lsOf("7", "31", "32"), nil }})
	g.removeFinishedWorktrees(context.Background(), entries[:1], nil)
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the cleanup took a worktree an entry still uses: %v", err)
	}
}

func TestTheRemovalRefusesAWorktreeAnAgentOfThisHostRunsIn(t *testing.T) {
	g, repo, path := madeWorktree(t)
	remove := func() model.IssueWorktreeRemoved {
		return as[model.IssueWorktreeRemoved](t, run(t, g, model.RemoveIssueWorktree{IssueUID: "U1", ProjectName: "demo", Workspace: repo, WorkBranch: worktreeBranch}))
	}
	ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) { return lsOf("7", "31"), nil }})
	if got := remove(); got.Err == nil || !strings.Contains(got.Err.Error(), model.WorktreeRunningReason) {
		t.Fatalf("a worktree a live agent runs in: %+v", got)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the worktree went: %v", err)
	}
	// Tern no longer lists the agent's block: its entry is a leftover.
	ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) { return lsOf("7"), nil }})
	if got := remove(); got.Err != nil {
		t.Errorf("a leftover entry kept the worktree: %+v", got)
	}
}

func TestAnAgentThatStartedButWhoseBlockIsNotKnownKeepsItsWorktree(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	repo := worktreeRepo(t)
	ternScript(g, map[string]func() ([]byte, error){"split": ternOut("not a block"), "close": ternOut("")})
	got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
	if got.Err == nil {
		t.Fatalf("start: %+v", got)
	}
	if n := worktreesOf(t, repo); n != 2 {
		t.Errorf("%d worktrees, want the one the running agent is in kept", n)
	}
}

func TestACloseThatFailsAfterTheEntryCouldNotBeWrittenKeepsTheWorktree(t *testing.T) {
	plainRoute(t)
	g, dirs := agentGateway(t)
	repo := worktreeRepo(t)
	if err := os.MkdirAll(filepath.Join(dirs.State, AgentsFile), 0o700); err != nil {
		t.Fatal(err)
	}
	ternScript(g, map[string]func() ([]byte, error){"split": ternOut(`{"session": 1, "tab": 2, "block": 31}`),
		"close": func() ([]byte, error) { return []byte("no such block"), errors.New("exit status 1") }})
	got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
	if got.Err == nil || !strings.Contains(got.Err.Error(), "block 31") {
		t.Fatalf("start: %+v", got)
	}
	if n := worktreesOf(t, repo); n != 2 {
		t.Errorf("%d worktrees, want the one a possibly running agent is in kept", n)
	}
	// When the block is known gone the worktree goes with the start.
	ternScript(g, map[string]func() ([]byte, error){"split": ternOut(`{"session": 1, "tab": 2, "block": 31}`), "close": ternOut("")})
	if got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo))); got.Err == nil {
		t.Fatalf("second start: %+v", got)
	}
}

func TestOnlyARefusalOfTheCheckoutPausesATeamAndAChildsOwnIsItsFailureAlone(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	repo := worktreeRepo(t)
	ternScript(g, splitReplies())
	bad := worktreeStart(repo)
	bad.WorkBranch = "bad..name"
	if got := as[model.AgentStarted](t, run(t, g, bad)); got.Err == nil || errors.As(got.Err, new(worktreeRefusal)) {
		t.Errorf("a branch name git rejects: %+v, want a failure of the child alone", got)
	}
	gitOutput(t, repo, "checkout", "--detach")
	if got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo))); !errors.As(got.Err, new(worktreeRefusal)) {
		t.Errorf("a detached checkout: %+v, want a refusal of the checkout", got)
	}
}

func TestANoteForANewBranchSaysAnotherHostOnlyOnEvidence(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	repo := worktreeRepo(t)
	ternScript(g, splitReplies())
	cmd := worktreeStart(repo)
	cmd.WorkBranch = "omp/ab12-fix-it-gone"
	got := as[model.AgentStarted](t, run(t, g, cmd))
	if got.Err != nil || strings.Contains(got.Note, "another host") || !strings.Contains(got.Note, "was not found on this host") {
		t.Errorf("start: %+v, want a neutral note", got)
	}
}

func TestAPlainStartInAWorktreeOfAnOvnfsCheckoutCarriesTheOvnfsNoteToo(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	repo := worktreeRepo(t)
	gitOutput(t, repo, "config", "ovnfs.checkout", "demo-main")
	g.runOvnfs = func(context.Context, []string) ([]byte, error) { return nil, errors.New("not listed") }
	ternScript(g, splitReplies())
	if first := as[model.AgentStarted](t, run(t, g, worktreeStart(repo))); first.Err != nil {
		t.Fatal(first.Err)
	}
	plain := worktreeStart(repo)
	plain.Worktree = false
	got := as[model.AgentStarted](t, run(t, g, plain))
	if got.Err != nil || !strings.Contains(got.Note, "the merge lands in ovnfs checkout demo-main") {
		t.Fatalf("plain start: %+v", got)
	}
	prompt, err := os.ReadFile(got.Entry.PromptFile)
	if err != nil || !strings.Contains(string(prompt), "ovnfs checkout demo-main") {
		t.Errorf("prompt %q, %v", prompt, err)
	}
}

func TestTheOvnfsLookupsAreShortAndTheCommandsThatChangeThingsAreLong(t *testing.T) {
	for args, want := range map[string]time.Duration{
		"ls":                  ovnfsLookupTimeout,
		"land demo --dry-run": ovnfsLookupTimeout,
		"new --rev main":      ovnfsTimeout,
		"land demo":           ovnfsTimeout,
		"rm demo":             ovnfsTimeout,
	} {
		if got := ovnfsDeadline(strings.Fields(args)); got != want {
			t.Errorf("%s: %v, want %v", args, got, want)
		}
	}
}

func TestAChildThatJoinsAnExistingWorktreeOfASharedCheckoutTeamIsToldItWorksInOne(t *testing.T) {
	wt := &worktree.Result{Backend: worktree.BackendGit, Path: "/work/demo-worktrees/omp-cd34-add-the-queue", Branch: "omp/cd34-add-the-queue", Upstream: "main", Checkout: "/work/demo"}
	prompt := AgentPrompt("demo#cd34", "Add the queue", "dana", nil, model.TeamRole{Parent: "demo#ab12", Coordinator: "dana/omp-12"}, wt)
	if !strings.Contains(prompt, "# Your worktree") || strings.Contains(prompt, "You share the checkout") {
		t.Errorf("a child in a worktree of a shared-checkout team:\n%s", prompt)
	}
	coordinator := AgentPrompt("demo#ab12", "Epic", "dana", nil, model.TeamRole{Coordinating: true, Limit: 2}, wt)
	if strings.Contains(coordinator, "The children share one checkout, with you") || !strings.Contains(coordinator, "you work in your own Issue's worktree") {
		t.Errorf("a coordinator in a worktree:\n%s", coordinator)
	}
}

func TestEveryPathAndBranchThePromptPutsInACommandIsQuoted(t *testing.T) {
	for _, backend := range []string{worktree.BackendGit, worktree.BackendOvnfs} {
		wt := &worktree.Result{Backend: backend, Name: "demo-omp-ab12", Path: `C:\Work Trees\omp ab12`, Branch: "omp/ab12-fix", Upstream: "main", Checkout: `C:\Users\Dana Smith\demo`}
		prompt := AgentPrompt("demo#ab12", "Fix", "dana", nil, model.TeamRole{}, wt)
		if !strings.Contains(prompt, `git -C "C:\Users\Dana Smith\demo"`) || strings.Contains(prompt, `git -C C:\Users`) {
			t.Errorf("%s: unquoted checkout in a command:\n%s", backend, prompt)
		}
	}
}
