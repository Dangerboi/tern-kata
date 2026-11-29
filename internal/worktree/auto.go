package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	// Mount is the folder ovnfs makes its checkouts in, for the lookup that runs without ovnfs; empty is ovnfs's own default.
	Mount string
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
			made, err = a.adopt(ctx, req, found)
		} else {
			made, err = a.Git.Ensure(ctx, req)
		}
	default:
		if found, ok := a.Git.Find(ctx, req); ok {
			made, err = a.adopt(ctx, req, found)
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
// the checkout branch it was made from recorded and an upstream set as a reuse by its own backend does. Find reports no base for a
// worktree that has none recorded; adopting is a start, so it gets the branch req.Dir's checkout has checked out, as Git.Ensure records.
func (a Auto) adopt(ctx context.Context, req Request, found Result) (Result, error) {
	dir := found.Checkout
	if found.Backend == BackendOvnfs {
		dir = found.Path
	}
	if found.Upstream == "" {
		_, _, current, err := a.Git.locate(ctx, req.Dir)
		if err != nil {
			return Result{}, err
		}
		found.Upstream = current
	}
	up, err := a.Git.track(ctx, dir, found.Branch, found.Upstream)
	if err != nil {
		return Result{}, err
	}
	if found.Backend == BackendGit {
		if err := a.Git.markWorktree(ctx, found.Path, found.Branch); err != nil {
			return Result{}, err
		}
	}
	found.Upstream = up
	return found, nil
}

// ovnfsMount is the folder ovnfs makes its checkouts in: Auto.Mount, or what ovnfs itself defaults to (OVNFS_MOUNT, else
// ~/checkouts). A mount set only in ovnfs's own config file is not seen here.
func (a Auto) ovnfsMount() string {
	if a.Mount != "" {
		return a.Mount
	}
	if env := os.Getenv("OVNFS_MOUNT"); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "checkouts")
}

// ovnfsOnDisk is the Issue's ovnfs checkout found without running ovnfs, for a Pane that has none on its PATH: the checkout of the
// name CheckoutName gives, in the mount, that records that name in its git config and has the Issue's branch checked out (or its
// hand-off half way). Such a checkout is the Issue's one worktree; a second one beside it is never made.
func (a Auto) ovnfsOnDisk(ctx context.Context, req Request) (Result, bool) {
	branch := req.branch()
	mount := a.ovnfsMount()
	if branch == "" || mount == "" {
		return Result{}, false
	}
	top, prefix, upstream, err := a.Ovnfs.locateIssue(ctx, req.Dir, branch)
	if err != nil {
		return Result{}, false
	}
	name := CheckoutName(req.Project, branch)
	c := ovnfsCheckout{Name: name, Path: canonical(filepath.Join(mount, name)), Source: top}
	if within(c.Path, req.Dir) {
		return Result{}, false
	}
	if recorded, err := a.Git.out(ctx, c.Path, "config", "--local", "--get", "ovnfs.checkout"); err != nil || strings.TrimSpace(recorded) != name {
		return Result{}, false
	}
	if _, ok := a.Ovnfs.holding(ctx, c, branch, true); !ok {
		return Result{}, false
	}
	if tracked := a.Ovnfs.baseOf(ctx, c.Path, branch); tracked != "" {
		upstream = tracked
	}
	return Result{Backend: BackendOvnfs, Name: name, Branch: branch, Upstream: upstream, Checkout: top, Path: c.Path,
		StartDir: filepath.Join(c.Path, filepath.FromSlash(prefix))}, true
}

func (a Auto) ovnfsFind(ctx context.Context, req Request) (Result, bool) {
	if !a.OnPath() {
		return a.ovnfsOnDisk(ctx, req)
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
	return a.Ovnfs.lookup(ctx, req)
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
	if found && ownedBy(c, req) == nil {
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
		return a.Ovnfs.removeFound(ctx, req, c)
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
