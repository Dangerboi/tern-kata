package data

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

// issueCheckout is the Issue's checkout as a start resolves it: the Binding's workspace, else the Project's `checkout` in agent.toml,
// else the first checkout worker.toml lists.
func (g *Gateway) issueCheckout(workspace, project string) (string, error) {
	dirs, err := g.workerDirs()
	if dirs.Config == "" || dirs.State == "" {
		return "", cmp.Or(err, errors.New("tern-kata's folders are not known"))
	}
	cfg, err := ReadAgentConfig(filepath.Join(dirs.Config, AgentConfigFile))
	if err != nil {
		return "", err
	}
	return AgentDir(workspace, project, cfg.For(project), dirs.ConfigPath())
}

// readIssueWorktree reads the Issue worktree on this host through the worktree module. An Issue with none, and one whose checkout is
// not known or not in git, answer as having none; Err says why for the one that failed.
func (g *Gateway) readIssueWorktree(ctx context.Context, cmd model.ReadIssueWorktree) model.IssueWorktreeRead {
	out := model.IssueWorktreeRead{Request: cmd.Request, IssueUID: cmd.IssueUID}
	if cmd.WorkBranch == "" {
		return out
	}
	dir, err := g.issueCheckout(cmd.Workspace, cmd.ProjectName)
	if err != nil {
		out.Err = err
		return out
	}
	status, found, err := g.worktrees.Status(ctx, worktree.Lookup{Dir: dir, WorkBranch: cmd.WorkBranch, Project: cmd.ProjectName})
	if err != nil || !found {
		out.Err = err
		return out
	}
	out.Worktree = model.IssueWorktree{Found: true, Backend: status.Backend, Path: status.Path, Branch: status.Branch, Upstream: status.Upstream,
		Ahead: status.Ahead, Uncommitted: status.Uncommitted, Merged: status.Merged}
	return out
}

// removeIssueWorktree removes the Issue worktree on this host, never forcing; the module's refusals are the answer's Err.
func (g *Gateway) removeIssueWorktree(ctx context.Context, cmd model.RemoveIssueWorktree) model.IssueWorktreeRemoved {
	out := model.IssueWorktreeRemoved{IssueUID: cmd.IssueUID, IssueRef: cmd.IssueRef, Branch: cmd.WorkBranch}
	dir, err := g.issueCheckout(cmd.Workspace, cmd.ProjectName)
	if err != nil {
		out.Err = err
		return out
	}
	removed, err := g.worktrees.Remove(ctx, worktree.Lookup{Dir: dir, WorkBranch: cmd.WorkBranch, Project: cmd.ProjectName})
	out.Err = err
	out.BranchKept = removed.BranchKept
	return out
}

// removeFinishedWorktrees runs RemoveIfDone for each Issue worktree of the entries that left that no remaining entry uses. A removal
// that fails leaves the worktree.
func (g *Gateway) removeFinishedWorktrees(ctx context.Context, gone, kept []model.AgentEntry) {
	tried := map[string]bool{}
	for _, e := range gone {
		if e.Worktree == "" || e.Branch == "" || tried[e.Worktree] {
			continue
		}
		tried[e.Worktree] = true
		if slices.ContainsFunc(kept, func(k model.AgentEntry) bool { return k.Worktree == e.Worktree }) {
			continue
		}
		_, _ = g.worktrees.RemoveIfDone(ctx, worktree.Lookup{Dir: e.Worktree, WorkBranch: e.Branch})
	}
}
