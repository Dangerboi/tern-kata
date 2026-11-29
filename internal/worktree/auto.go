package worktree

import (
	"context"
	"errors"
	"strings"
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

// Check is the refusal of the backend a start with req would use: the checkout must host a worktree and, where ovnfs is chosen, ovnfs
// must answer.
func (a Auto) Check(ctx context.Context, req Request) error {
	if a.preferOvnfs(req) {
		return a.Ovnfs.Check(ctx, req)
	}
	return a.Git.Check(ctx, req)
}

// nested adds to r what is known of an Issue checkout that is itself an ovnfs checkout: its git config holds `ovnfs.checkout`, the
// checkout's name, and `ovnfs ls` lists the folder it was made from. Neither is an error: the note that uses them only gets shorter.
func (a Auto) nested(ctx context.Context, r Result) Result {
	name, err := a.Git.out(ctx, r.Checkout, "config", "--local", "--get", "ovnfs.checkout")
	if err != nil || strings.TrimSpace(name) == "" {
		return r
	}
	r.OvnfsName = strings.TrimSpace(name)
	// ovnfs need not be on the PATH now (the checkout was made earlier): the listing then fails and the note names no folder.
	all, err := a.Ovnfs.list(ctx)
	if err != nil {
		return r
	}
	for _, c := range all {
		if c.Name == r.OvnfsName {
			r.OvnfsFolder = c.Source
			break
		}
	}
	return r
}

func (a Auto) Find(ctx context.Context, req Request) (Result, bool) {
	if a.OnPath() {
		if found, ok := a.Ovnfs.Find(ctx, req); ok {
			return a.nested(ctx, found), true
		}
	}
	found, ok := a.Git.Find(ctx, req)
	if !ok {
		return Result{}, false
	}
	return a.nested(ctx, found), true
}

func (a Auto) Ensure(ctx context.Context, req Request) (Result, error) {
	var (
		made Result
		err  error
	)
	switch {
	case !a.preferOvnfs(req):
		if found, ok := a.ovnfsFind(ctx, req); ok {
			made, err = a.adopt(ctx, found)
		} else {
			made, err = a.Git.Ensure(ctx, req)
		}
	default:
		if found, ok := a.Git.Find(ctx, req); ok {
			made, err = a.adopt(ctx, found)
		} else {
			made, err = a.Ovnfs.Ensure(ctx, req)
		}
	}
	if err != nil {
		return Result{}, err
	}
	return a.nested(ctx, made), nil
}

// adopt is the worktree the other backend's Find found, which that backend's Ensure never saw (or which a person made by hand), with
// the checkout branch it was made from recorded and an upstream set as a reuse by its own backend does.
func (a Auto) adopt(ctx context.Context, found Result) (Result, error) {
	dir := found.Checkout
	if found.Backend == BackendOvnfs {
		dir = found.Path
	}
	up, err := a.Git.track(ctx, dir, found.Branch, found.Upstream)
	if err != nil {
		return Result{}, err
	}
	found.Upstream = up
	return found, nil
}

func (a Auto) ovnfsFind(ctx context.Context, req Request) (Result, bool) {
	if !a.OnPath() {
		return Result{}, false
	}
	return a.Ovnfs.Find(ctx, req)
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
		status, err := a.Ovnfs.state(ctx, c, req.branch())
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
		status, err := a.Ovnfs.state(ctx, c, req.branch())
		if err != nil {
			return Removed{}, err
		}
		return a.Ovnfs.remove(ctx, c, status)
	}
	removed, err := a.Git.Remove(ctx, req)
	return removed, orGit(lookupErr, err)
}

// RemoveIfDone takes req.Dir as the worktree's own folder (an agent's recorded one): an ovnfs checkout is found by its path, a git
// worktree through its repository.
func (a Auto) RemoveIfDone(ctx context.Context, req Lookup) (bool, error) {
	if a.OnPath() {
		c, found, lookupErr := a.Ovnfs.resolveFolder(ctx, req)
		if found {
			return a.Ovnfs.finish(ctx, c, req.branch())
		}
		done, err := a.Git.RemoveIfDone(ctx, req)
		if err == nil && !done {
			err = lookupErr
		}
		return done, err
	}
	return a.Git.RemoveIfDone(ctx, req)
}
