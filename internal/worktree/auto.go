package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Auto is the Backend the gateway holds: it makes an ovnfs checkout when ovnfs is on the PATH and the start does not force git, and a
// git worktree otherwise. It chooses once per start. An Issue worktree that exists already is used as it is, whichever backend made
// it, so the Issue keeps one worktree; and once ovnfs is chosen its failure is the start's, never a reason to use git. A Pane without
// ovnfs on its PATH that finds the Issue's ovnfs checkout on disk shows it but starts nothing in it, and makes no second worktree.
type Auto struct {
	Git   Git
	Ovnfs Ovnfs
	// OnPath says ovnfs is on the PATH now.
	OnPath func() bool
	// Mount is the folder ovnfs makes its checkouts in, for the lookup that runs without ovnfs; empty is ovnfs's own order (see
	// ovnfsMount).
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

func (a Auto) Find(ctx context.Context, req Request) (Result, bool) {
	if a.OnPath() {
		if found, ok := a.Ovnfs.Find(ctx, req); ok {
			// A start in an ovnfs checkout needs the ovnfs that can land it, as making one does.
			if err := a.Ovnfs.supported(ctx); err != nil {
				found.Refusal = adviseOvnfs(err, true).Error()
			}
			return a.Ovnfs.nested(ctx, found), true
		}
	} else if found, _, ok := a.onDisk(ctx, req); ok {
		return a.Ovnfs.nested(ctx, found), true
	}
	found, ok := a.Git.Find(ctx, req)
	if !ok {
		return Result{}, false
	}
	return a.Ovnfs.nested(ctx, found), true
}

func (a Auto) Ensure(ctx context.Context, req Request) (Result, error) {
	var (
		made Result
		err  error
	)
	switch {
	case a.preferOvnfs(req):
		if found, ok := a.Git.Find(ctx, req); ok {
			made, err = a.adopt(ctx, req, found)
		} else {
			made, err = a.Ovnfs.Ensure(ctx, req)
		}
	case !a.OnPath():
		// The Issue's ovnfs checkout is its one worktree, and a start here cannot run ovnfs in it, so the start is refused.
		if found, _, ok := a.onDisk(ctx, req); ok {
			return Result{}, errors.New(found.Refusal)
		}
		made, err = a.Git.Ensure(ctx, req)
	default:
		if found, ok := a.Ovnfs.Find(ctx, req); ok {
			if err := a.Ovnfs.supported(ctx); err != nil {
				// This start needs no ovnfs, only the Issue's existing checkout does: the refusal is this Issue's, and a CheckoutError
				// would pause a whole Team whose next Issue starts in git.
				if _, old := errors.AsType[oldOvnfsError](err); old {
					err = fmt.Errorf("%w: update ovnfs", err)
				}
				return Result{}, fmt.Errorf("the Issue's ovnfs checkout cannot be used: %w", err)
			}
			made, err = a.adopt(ctx, req, found)
		} else {
			made, err = a.Git.Ensure(ctx, req)
		}
	}
	if err != nil {
		return Result{}, err
	}
	return a.Ovnfs.nested(ctx, made), nil
}

// adopt is the worktree the other backend's Find found, which that backend's Ensure never saw (or which a person made by hand), with
// the checkout branch it was made from recorded, an upstream set as a reuse by its own backend does, and the Issue's marker. Find
// reports the base the worktree's own repository has for it, else the branch that repository has checked out; a worktree with neither
// has no upstream, and none is made up from this repository's branch (as Git.joinStray does).
func (a Auto) adopt(ctx context.Context, req Request, found Result) (Result, error) {
	dir := found.Checkout
	if found.Backend.IsOvnfs() {
		dir = found.Path
	}
	up := found.Upstream
	if up != "" {
		var err error
		if up, err = a.Git.track(ctx, dir, found.Branch, up); err != nil {
			return Result{}, err
		}
	}
	if err := a.Git.markWorktree(ctx, found.Path, found.Branch, req.IssueUID); err != nil {
		return Result{}, err
	}
	found.Upstream = up
	return found, nil
}

// ovnfsMount is the folder ovnfs makes its checkouts in, in the order ovnfs reads it: Auto.Mount, then OVNFS_MOUNT, then `mount` in
// ~/.o2/ovnfs.yml, then ~/checkouts. Where ovnfs picks a free drive letter (Windows) none is known and the answer is "". A `--mount`
// that one ovnfs command was given is not seen here.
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
	if text, err := os.ReadFile(filepath.Join(home, ".o2", "ovnfs.yml")); err == nil {
		if mount := configuredMount(string(text)); mount != "" {
			if rest, ok := strings.CutPrefix(mount, "~/"); ok {
				return filepath.Join(home, rest)
			}
			return mount
		}
	}
	if runtime.GOOS == "windows" {
		return ""
	}
	return filepath.Join(home, "checkouts")
}

// configuredMount is the `mount` key of the text of ovnfs.yml: the first top-level line `mount: <folder>`, its quotes and a trailing
// comment dropped. The file has no other shape that matters here, so it is not parsed as YAML.
func configuredMount(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		value, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "mount:")
		if !ok {
			continue
		}
		value, _, _ = strings.Cut(value, " #")
		return strings.Trim(strings.TrimSpace(value), `"'`)
	}
	return ""
}

// onDisk is the Issue's ovnfs checkout found without running ovnfs, for a Pane that has none on its PATH. The Result says why no
// start may use it (Result.Refusal).
func (a Auto) onDisk(ctx context.Context, req Request) (Result, ovnfsCheckout, bool) {
	found, c, ok := a.Ovnfs.findOnDisk(ctx, req, a.ovnfsMount())
	if ok {
		found.Refusal = fmt.Sprintf("the Issue's worktree is the ovnfs checkout %s, and ovnfs is not on the PATH: a start there needs ovnfs, and no second worktree is made beside it", found.Path)
	}
	return found, c, ok
}

// onDiskFor is onDisk for the worktree a Lookup names.
func (a Auto) onDiskFor(ctx context.Context, req Lookup) (Result, ovnfsCheckout, bool) {
	return a.onDisk(ctx, Request{Dir: req.Dir, Project: req.Project, WorkBranch: req.branch()})
}

func (a Auto) Undo(ctx context.Context, r Result) error {
	if r.Backend.IsOvnfs() {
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

// Status reads the ovnfs checkout the card shows (req.Path) and, without ovnfs on the PATH, the one on disk, with git's own counts.
func (a Auto) Status(ctx context.Context, req Lookup) (Status, bool, error) {
	c, found, lookupErr := a.ovnfsCheckout(ctx, req)
	if found {
		if status, owned, err := a.Ovnfs.statusOf(ctx, req, c); owned {
			return status, err == nil, err
		}
	}
	if !a.OnPath() {
		if _, c, ok := a.onDiskFor(ctx, req); ok && owns(c, req) {
			status, err := a.Ovnfs.stateByGit(ctx, c, req.branch())
			return status, err == nil, err
		}
	}
	status, found, err := a.Git.Status(ctx, req)
	if err == nil && !found {
		err = lookupErr
	}
	return status, found, err
}

// Remove removes the ovnfs checkout the card shows, or git's worktree when the ovnfs checkout is not the one req.Path names, as Status
// reads it. A Pane without ovnfs does not remove an ovnfs checkout.
func (a Auto) Remove(ctx context.Context, req Lookup) (Removed, error) {
	c, found, lookupErr := a.ovnfsCheckout(ctx, req)
	if found && owns(c, req) {
		return a.Ovnfs.removeFound(ctx, req, c)
	}
	if !a.OnPath() {
		if found, c, ok := a.onDiskFor(ctx, req); ok && owns(c, req) {
			return Removed{}, fmt.Errorf("the Issue's worktree is the ovnfs checkout %s, and ovnfs is not on the PATH: removing it needs ovnfs", found.Path)
		}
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
			return a.Ovnfs.removeIfDone(ctx, c, req.branch())
		}
		done, err := a.Git.RemoveIfDone(ctx, req)
		if err == nil && !done {
			err = lookupErr
		}
		return done, err
	}
	// An ovnfs checkout is not this Pane's to decide: another Pane, with ovnfs, does, and a git removal here would only fail or
	// answer "not done" in its place. A git worktree made from one is git's: it reads the checkout's configuration too.
	if a.Ovnfs.isCheckout(ctx, req.Dir) {
		return false, ErrNeedsOvnfs
	}
	return a.Git.RemoveIfDone(ctx, req)
}
