package data

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Dangerboi/tern-kata/internal/filelock"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

// worktreeLockWait is how long a start, a removal or the cleanup after an agent's exit waits for another that is using the same Issue
// worktree on this host: a start holds the lock from before it finds the worktree until its agents.json entry is written, which
// includes launching the agent.
var worktreeLockWait = 30 * time.Second

// lockWorktree takes the lock of the Issue worktree on branch, a file in the state folder, so that on this host a start that uses the
// worktree and the removal of it never interleave: the removal re-reads agents.json under the lock, and a start that found the
// worktree has its entry written before the lock is let go. The returned func releases it and may be called more than once.
func lockWorktree(state, branch string) (release func(), err error) {
	folder := filepath.Join(state, "worktree-locks")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(branch))
	f, err := os.OpenFile(filepath.Join(folder, hex.EncodeToString(sum[:8])+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := filelock.Wait(f, worktreeLockWait); err != nil {
		_ = f.Close()
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			filelock.Unlock(f)
			_ = f.Close()
		})
	}, nil
}

// issueCheckout is the Issue's checkout as a start resolves it: the Binding's workspace, else the Project's `checkout` in agent.toml,
// else the first checkout worker.toml lists. settings are the Project's agent.toml settings.
func (g *Gateway) issueCheckout(workspace, project string) (string, AgentSettings, error) {
	dirs, err := g.workerDirs()
	if dirs.Config == "" || dirs.State == "" {
		return "", AgentSettings{}, cmp.Or(err, errors.New("tern-kata's folders are not known"))
	}
	cfg, err := ReadAgentConfig(filepath.Join(dirs.Config, AgentConfigFile))
	if err != nil {
		return "", AgentSettings{}, err
	}
	settings := cfg.For(project)
	dir, err := AgentDir(workspace, project, settings, dirs.ConfigPath())
	return dir, settings, err
}

// readIssueWorktree reads the Issue worktree on this host through the worktree module. An Issue with none, and one whose checkout is
// not known or not in git, answer as having none; Err says why for the one that failed. An Issue with no work.branch is looked for
// by the name a start would give its branch.
func (g *Gateway) readIssueWorktree(ctx context.Context, cmd model.ReadIssueWorktree) model.IssueWorktreeRead {
	out := model.IssueWorktreeRead{Request: cmd.Request, IssueUID: cmd.IssueUID}
	dir, settings, err := g.issueCheckout(cmd.Workspace, cmd.ProjectName)
	if err != nil {
		out.Err = err
		return out
	}
	lookup := worktree.Lookup{Dir: dir, WorkBranch: cmd.WorkBranch, Project: cmd.ProjectName}
	if cmd.IssueRef != "" {
		lookup.Derived = worktree.DerivedBranch(settings.Name, shortIDOf(cmd.IssueRef), cmd.IssueTitle)
	}
	status, found, err := g.worktrees.Status(ctx, lookup)
	if err != nil || !found {
		out.Err = err
		return out
	}
	out.Worktree = model.IssueWorktree{Found: true, Backend: status.Backend, Path: status.Path, Branch: status.Branch, Upstream: status.Upstream,
		Ahead: status.Ahead, Uncommitted: status.Uncommitted, Merged: status.Merged, State: status.State}
	return out
}

// usedByAgent says an entry of this host's agents.json that Tern still lists runs in the worktree at path. A Tern that cannot be
// asked counts every entry as running: a removal is never forced, but it is not worth the risk either.
func (g *Gateway) usedByAgent(ctx context.Context, path string) (bool, error) {
	file, err := g.agentsFile()
	if err != nil {
		return false, err
	}
	entries, err := ReadAgents(file)
	if err != nil {
		return false, err
	}
	var using []model.AgentEntry
	for _, e := range entries {
		if e.Worktree != "" && worktree.SamePath(e.Worktree, path) {
			using = append(using, e)
		}
	}
	if len(using) == 0 {
		return false, nil
	}
	live, _, err := g.liveBlocks(ctx, true)
	if err != nil {
		return true, nil //nolint:nilerr // Tern cannot say which blocks are alive, so every entry counts as running
	}
	return slices.ContainsFunc(using, func(e model.AgentEntry) bool { return live[e.Block] }), nil
}

// removeIssueWorktree removes the Issue worktree on this host, never forcing; the module's refusals are the answer's Err. It refuses
// a worktree an agent of this host runs in, and holds the worktree's lock so that no start finds it while it goes.
func (g *Gateway) removeIssueWorktree(ctx context.Context, cmd model.RemoveIssueWorktree) model.IssueWorktreeRemoved {
	out := model.IssueWorktreeRemoved{IssueUID: cmd.IssueUID, IssueRef: cmd.IssueRef, Branch: cmd.WorkBranch}
	dir, _, err := g.issueCheckout(cmd.Workspace, cmd.ProjectName)
	if err != nil {
		out.Err = err
		return out
	}
	state, err := g.stateDir()
	if err != nil {
		out.Err = err
		return out
	}
	release, err := lockWorktree(state, cmd.WorkBranch)
	if err != nil {
		out.Err = err
		return out
	}
	defer release()
	lookup := worktree.Lookup{Dir: dir, WorkBranch: cmd.WorkBranch, Project: cmd.ProjectName}
	status, found, err := g.worktrees.Status(ctx, lookup)
	if err != nil {
		out.Err = err
		return out
	}
	if found {
		if used, err := g.usedByAgent(ctx, status.Path); err != nil || used {
			out.Err = cmp.Or(err, errors.New(model.WorktreeRunningReason))
			return out
		}
	}
	removed, err := g.worktrees.Remove(ctx, lookup)
	out.Err = err
	out.BranchKept = removed.BranchKept
	return out
}

// removeFinishedWorktrees runs RemoveIfDone for each Issue worktree of the entries that left that no remaining entry uses. A removal
// that fails leaves the worktree. Each runs under the worktree's lock with agents.json read again, so a start that found the worktree
// and has not yet written its entry is not undercut.
func (g *Gateway) removeFinishedWorktrees(ctx context.Context, gone, kept []model.AgentEntry) {
	state, err := g.stateDir()
	if err != nil {
		return
	}
	tried := map[string]bool{}
	for _, e := range gone {
		if e.Worktree == "" || e.Branch == "" || tried[e.Worktree] {
			continue
		}
		tried[e.Worktree] = true
		if slices.ContainsFunc(kept, func(k model.AgentEntry) bool { return worktree.SamePath(k.Worktree, e.Worktree) }) {
			continue
		}
		g.removeFinishedWorktree(ctx, state, e)
	}
}

func (g *Gateway) removeFinishedWorktree(ctx context.Context, state string, e model.AgentEntry) {
	release, err := lockWorktree(state, e.Branch)
	if err != nil {
		return
	}
	defer release()
	if used, err := g.usedByAgent(ctx, e.Worktree); err != nil || used {
		return
	}
	_, _ = g.worktrees.RemoveIfDone(ctx, worktree.Lookup{Dir: e.Worktree, WorkBranch: e.Branch})
}
