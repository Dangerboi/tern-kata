package worktree

import (
	"context"
	"errors"
)

// Auto is the Backend the gateway holds: it makes an ovnfs checkout when ovnfs is on the PATH and the start does not force git, and a
// git worktree otherwise. It chooses once per start. An Issue worktree that exists already is used as it is, whichever backend made
// it, so the Issue keeps one worktree; and once ovnfs is chosen its failure is the start's, never a reason to use git.
type Auto struct {
	Git   Git
	Ovnfs Ovnfs
	// OnPath says ovnfs is on the PATH now.
	OnPath func() bool
}

func (a Auto) preferOvnfs(req Request) bool { return !req.GitOnly && a.OnPath() }

func (a Auto) Check(ctx context.Context, req Request) error { return a.Git.Check(ctx, req) }

func (a Auto) Find(ctx context.Context, req Request) (Result, bool) {
	if a.OnPath() {
		if found, ok := a.Ovnfs.Find(ctx, req); ok {
			return found, true
		}
	}
	return a.Git.Find(ctx, req)
}

func (a Auto) Ensure(ctx context.Context, req Request) (Result, error) {
	if !a.preferOvnfs(req) {
		if a.OnPath() {
			if found, ok := a.Ovnfs.Find(ctx, req); ok {
				return found, nil
			}
		}
		return a.Git.Ensure(ctx, req)
	}
	if found, ok := a.Git.Find(ctx, req); ok {
		return found, nil
	}
	return a.Ovnfs.Ensure(ctx, req)
}

func (a Auto) Undo(ctx context.Context, r Result) error {
	if r.Backend == BackendOvnfs {
		return a.Ovnfs.Undo(ctx, r)
	}
	return a.Git.Undo(ctx, r)
}

// ovnfsCheckout is the Issue's ovnfs checkout when ovnfs is on the PATH and has one; a failure to list is returned with found false,
// for the git lookup that follows to answer first.
func (a Auto) ovnfsCheckout(ctx context.Context, req Lookup) (c ovnfsCheckout, found bool, err error) {
	if !a.OnPath() {
		return ovnfsCheckout{}, false, nil
	}
	return a.Ovnfs.resolve(ctx, req)
}

// orGit is the git backend's answer unless it has no worktree either, when the ovnfs failure that kept the lookup from finding one is
// the answer.
func orGit(lookupErr, err error) error {
	if lookupErr != nil && errors.Is(err, ErrNoWorktree) {
		return lookupErr
	}
	return err
}

func (a Auto) Status(ctx context.Context, req Lookup) (Status, bool, error) {
	c, found, lookupErr := a.ovnfsCheckout(ctx, req)
	if found {
		status, err := a.Ovnfs.state(ctx, c, req.WorkBranch)
		return status, err == nil, err
	}
	status, found, err := a.Git.Status(ctx, req)
	if err == nil && !found {
		err = lookupErr
	}
	return status, found, err
}

func (a Auto) Remove(ctx context.Context, req Lookup) (Removed, error) {
	c, found, lookupErr := a.ovnfsCheckout(ctx, req)
	if found {
		status, err := a.Ovnfs.state(ctx, c, req.WorkBranch)
		if err != nil {
			return Removed{}, err
		}
		return a.Ovnfs.remove(ctx, c, status)
	}
	removed, err := a.Git.Remove(ctx, req)
	return removed, orGit(lookupErr, err)
}

func (a Auto) RemoveIfDone(ctx context.Context, req Lookup) (bool, error) {
	c, found, lookupErr := a.ovnfsCheckout(ctx, req)
	if found {
		return a.Ovnfs.finish(ctx, c, req.WorkBranch)
	}
	done, err := a.Git.RemoveIfDone(ctx, req)
	if err == nil && !done {
		err = lookupErr
	}
	return done, err
}
