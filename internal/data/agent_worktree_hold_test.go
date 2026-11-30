package data

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

func TestALaunchThatMayHaveMadeAnAgentKeepsItsFilesAndWorktreeAndHoldsTheWorktree(t *testing.T) {
	for name, split := range map[string]func() ([]byte, error){
		"tern did not name the block": ternOut("not a block"),
		"tern did not answer": func() ([]byte, error) {
			return nil, fmt.Errorf("the tern command did not answer within 30s: %w", context.DeadlineExceeded)
		},
	} {
		plainRoute(t)
		g, dirs := agentGateway(t)
		repo := worktreeRepo(t)
		ternScript(g, map[string]func() ([]byte, error){"split": split, "close": ternOut("")})
		got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
		if got.Err == nil {
			t.Fatalf("%s: start %+v", name, got)
		}
		path := filepath.Join(filepath.Dir(repo), "demo-worktrees", "omp-ab12-fix-it")
		if n := worktreesOf(t, repo); n != 2 {
			t.Errorf("%s: %d worktrees, want the one the agent may run in kept", name, n)
		}
		if prompts, _ := os.ReadDir(filepath.Join(dirs.State, AgentPromptsFolder)); len(prompts) == 0 {
			t.Errorf("%s: the prompt and secret files of an agent that may run went", name)
		}
		if !g.held(dirs.State, path) {
			t.Fatalf("%s: the worktree is not held", name)
		}
		remove := func() model.IssueWorktreeRemoved {
			return as[model.IssueWorktreeRemoved](t, run(t, g, model.RemoveIssueWorktree{IssueUID: "U1", WorktreeSite: model.WorktreeSite{ProjectName: "demo", Workspace: repo, WorkBranch: worktreeBranch}}))
		}
		if rm := remove(); rm.Err == nil || !strings.Contains(rm.Err.Error(), "did not finish") {
			t.Errorf("%s: Shift+W on a held worktree: %+v", name, rm)
		}
		// An entry of an agent whose block is gone leaves agents.json; the cleanup that follows must leave the held worktree.
		file, err := g.agentsFile()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := UpdateAgents(file, func(list []model.AgentEntry) []model.AgentEntry {
			return append(list, model.AgentEntry{IssueUID: "U1", IssueRef: "demo#ab12", Block: "99", PaneBlock: "7", Worktree: path, Branch: worktreeBranch})
		}); err != nil {
			t.Fatal(err)
		}
		ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) { return lsOf("7"), nil }})
		if got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{Workspace: repo, PaneBlock: "7"})); got.Err != nil || len(got.Agents) != 0 {
			t.Fatalf("%s: prune %+v", name, got)
		}
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: the cleanup took a held worktree: %v", name, err)
		}
		// The hold ends on its own: the person closed the agent by hand long ago.
		g.now = func() time.Time {
			return time.Date(2026, 10, 29, 12, 0, 7, 0, time.UTC).Add(worktreeHoldTTL + time.Minute)
		}
		if rm := remove(); rm.Err != nil {
			t.Errorf("%s: Shift+W after the hold ended: %+v", name, rm)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s: the worktree is still there: %v", name, err)
		}
		if left, _ := os.ReadDir(filepath.Join(dirs.State, "worktree-holds")); len(left) != 0 {
			t.Errorf("%s: holds left: %v", name, left)
		}
	}
}

func TestTernNotAnsweringIsNotReportedAsAnAgentRunning(t *testing.T) {
	g, repo, path := madeWorktree(t)
	ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) { return nil, errors.New("tern is not there") }})
	got := as[model.IssueWorktreeRemoved](t, run(t, g, model.RemoveIssueWorktree{IssueUID: "U1", WorktreeSite: model.WorktreeSite{ProjectName: "demo", Workspace: repo, WorkBranch: worktreeBranch}}))
	if got.Err == nil || !strings.Contains(got.Err.Error(), "Tern did not answer") || strings.Contains(got.Err.Error(), model.WorktreeRunningReason) {
		t.Errorf("removal with a silent Tern: %+v", got)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the worktree went: %v", err)
	}
}

func TestTheCoordinatorNeverJoinsAnIssueWorktreeAndItsPromptHasNoWorktreeSection(t *testing.T) {
	g, repo, _ := madeWorktree(t)
	cmd := worktreeStart(repo)
	cmd.Worktree, cmd.Coordinating = false, true
	cmd.Role = model.TeamRole{Limit: 2, Children: []model.TeamChildRef{{Ref: "demo#cd34", Title: "Add the queue"}}}
	got := as[model.AgentStarted](t, run(t, g, cmd))
	if got.Err != nil || got.Entry.Worktree != "" || got.Entry.Branch != "" {
		t.Fatalf("the coordinator's start: %+v", got)
	}
	prompt, err := os.ReadFile(got.Entry.PromptFile)
	if err != nil || strings.Contains(string(prompt), "# Your worktree") || strings.Contains(string(prompt), "Issue's worktree") {
		t.Errorf("prompt %q, %v", prompt, err)
	}
}

func TestTwoStartsOnOneIssueMakeOneOvnfsCheckoutAndTheSecondWaitsForTheSlowNew(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	f := ovnfsHost(t, g)
	repo := worktreeRepo(t)
	var mu sync.Mutex
	inner := f.run
	g.runOvnfs = func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "new" {
			time.Sleep(300 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		return inner(ctx, args)
	}
	var tern sync.Mutex
	block := 30
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		tern.Lock()
		defer tern.Unlock()
		if args[0] == "split" {
			block++
			return fmt.Appendf(nil, `{"session": 1, "tab": 2, "block": %d}`, block), nil
		}
		return nil, nil
	}
	results := make(chan model.AgentStarted, 2)
	for range 2 {
		go func() {
			messages := make(chan model.Msg, 1)
			g.Run(t.Context(), worktreeStart(repo), messages)
			results <- (<-messages).(model.AgentStarted)
		}()
	}
	first, second := <-results, <-results
	if first.Err != nil || second.Err != nil || first.Entry.Worktree == "" || first.Entry.Worktree != second.Entry.Worktree {
		t.Fatalf("starts %+v and %+v", first, second)
	}
	if news := f.ran("new"); len(news) != 1 {
		t.Errorf("ovnfs made %d checkouts for one Issue", len(news))
	}
}

// spyBackend reports when the cleanup is about to remove a worktree.
type spyBackend struct {
	worktree.Backend
	beforeRemoveIfDone func()
}

func (s spyBackend) RemoveIfDone(ctx context.Context, req worktree.Lookup) (bool, error) {
	s.beforeRemoveIfDone()
	return s.Backend.RemoveIfDone(ctx, req)
}

func TestTheCleanupRemovesAFinishedWorktreeBeforeItRemovesTheAgentsRecords(t *testing.T) {
	f := branchFixture(t)
	started := f.shiftStart(t, "", f.project.ID)
	if started.Err != nil {
		t.Fatalf("start: %+v", started)
	}
	if len(f.records(t)) == 0 {
		t.Skip("the start published no Agent record to order against")
	}
	var recordsWhenRemoving int
	f.gateway.worktrees = spyBackend{Backend: f.gateway.worktrees, beforeRemoveIfDone: func() { recordsWhenRemoving = len(f.records(t)) }}
	f.live = []string{"7"}
	f.prune(t)
	if recordsWhenRemoving == 0 {
		t.Error("the records were gone when the worktree was removed: another Pane's read in between sees a worktree with no agents")
	}
	if _, err := os.Stat(started.Entry.Worktree); !os.IsNotExist(err) {
		t.Errorf("the finished worktree is still there: %v", err)
	}
}

func TestATimeoutOfTheListingBeforeAnythingWasLaunchedHoldsNothingAndKeepsNoFiles(t *testing.T) {
	plainRoute(t)
	g, dirs := agentGateway(t)
	repo := worktreeRepo(t)
	ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) {
		return nil, fmt.Errorf("the tern command did not answer within 30s: %w", context.DeadlineExceeded)
	}})
	cmd := worktreeStart(repo)
	cmd.Placement = model.AgentBackground
	got := as[model.AgentStarted](t, run(t, g, cmd))
	if got.Err == nil {
		t.Fatalf("start %+v", got)
	}
	path := filepath.Join(filepath.Dir(repo), "demo-worktrees", "omp-ab12-fix-it")
	if g.held(dirs.State, path) {
		t.Error("the worktree is held although no agent was launched")
	}
	if prompts, _ := os.ReadDir(filepath.Join(dirs.State, AgentPromptsFolder)); len(prompts) != 0 {
		t.Errorf("the prompt and secret files stayed: %v", prompts)
	}
	if n := worktreesOf(t, repo); n != 1 {
		t.Errorf("%d worktrees, want the new one rolled back", n)
	}
}

func TestTheMergeStepRebasesOntoTheRecordedBaseEvenAfterABranchWasPushedWithUpstream(t *testing.T) {
	g, repo, path := madeWorktree(t)
	origin := filepath.Join(filepath.Dir(repo), "origin.git")
	gitOutput(t, filepath.Dir(repo), "init", "-q", "--bare", origin)
	gitOutput(t, repo, "remote", "add", "origin", origin)
	gitOutput(t, repo, "push", "-q", "origin", "main")
	gitOutput(t, path, "push", "-q", "-u", "origin", worktreeBranch)
	if up := gitOutput(t, path, "rev-parse", "--abbrev-ref", "@{u}"); up != "origin/"+worktreeBranch {
		t.Fatalf("the push did not move the upstream: %q", up)
	}
	plain := worktreeStart(repo)
	plain.Worktree = false
	got := as[model.AgentStarted](t, run(t, g, plain))
	if got.Err != nil {
		t.Fatalf("start %+v", got)
	}
	prompt, err := os.ReadFile(got.Entry.PromptFile)
	if err != nil || !strings.Contains(string(prompt), "`git rebase 'main'`") || strings.Contains(string(prompt), "@{u}") {
		t.Errorf("prompt %q, %v", prompt, err)
	}
}
