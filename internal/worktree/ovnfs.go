package worktree

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	gitcmd "go.kenn.io/kit/git/cmd"
)

// OvnfsRunner runs ovnfs with args and returns its stdout. The caller adds `--json`, sets a deadline and puts ovnfs's own words in
// the error; it fails with exec.ErrNotFound when ovnfs is not on the PATH.
type OvnfsRunner func(ctx context.Context, args []string) ([]byte, error)

// ovnfsNameLimit is the longest checkout name ovnfs is given.
const ovnfsNameLimit = 64

// Ovnfs is the backend that makes ovnfs checkouts. The checkout is a copy-on-write view of the Issue's checkout, so ignored files
// are already there, and it holds the Issue's branch; the agent lands its commits with `ovnfs land`. git inside the checkout runs
// through the embedded Git.
type Ovnfs struct {
	Git
	run OvnfsRunner
}

func NewOvnfs(git Git, run OvnfsRunner) Ovnfs {
	return Ovnfs{Git: git, run: run}
}

// CheckoutName is the name of the ovnfs checkout of an Issue worktree: `<project>-<branch with / as ->`, lowercased, with every
// character outside ovnfs's name rule (lowercase letters, digits, `.`, `_`, `-`) turned into `-`, cut to 64 characters.
func CheckoutName(project, branch string) string {
	name := nameChars(project + "-" + strings.ReplaceAll(branch, "/", "-"))
	return name[:min(len(name), ovnfsNameLimit)]
}

func nameChars(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		}
		return '-'
	}, strings.ToLower(s))
}

// nameFits says name could be the name CheckoutName gives branch under some Project: it ends in the branch's part of the name, or,
// for a name cut to the limit, in a start of it. A checkout that does not fit was not made for the Issue's branch.
func nameFits(name, branch string) bool {
	tail := nameChars("-" + strings.ReplaceAll(branch, "/", "-"))
	if strings.HasSuffix(name, tail) {
		return true
	}
	if len(name) < ovnfsNameLimit {
		return false
	}
	for i := range len(name) {
		if name[i] == '-' && len(name)-i > 1 && strings.HasPrefix(tail, name[i:]) {
			return true
		}
	}
	return false
}

// ovnfsCheckout is one entry of `ovnfs ls --json`.
type ovnfsCheckout struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Source string `json:"source"`
	// Created is when ovnfs made the checkout; the reflog it copied from the folder is older.
	Created time.Time `json:"created"`
	// state is what resolve found of the checkout: "rebasing", "detached", or "" for one that has the branch checked out.
	state string
}

func (o Ovnfs) list(ctx context.Context) ([]ovnfsCheckout, error) {
	out, err := o.run(ctx, []string{"ls"})
	if err != nil {
		return nil, err
	}
	var ls struct {
		Checkouts []ovnfsCheckout `json:"checkouts"`
	}
	if err := json.Unmarshal(out, &ls); err != nil {
		return nil, fmt.Errorf("ovnfs ls: %w", err)
	}
	for i := range ls.Checkouts {
		ls.Checkouts[i].Path = canonical(ls.Checkouts[i].Path)
	}
	return ls.Checkouts, nil
}

func samePath(a, b string) bool { return canonical(a) == canonical(b) }

// within says dir is path or a folder inside it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(canonical(path), canonical(dir))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// holding says the checkout has branch checked out, or a rebase of it in progress (state "rebasing"), or, when detachedOK (the
// checkout has the name a checkout for branch gets), a detached HEAD that the checkout's reflog says left the branch (state
// "detached"): a checkout the Issue's hand-off left half way is still the Issue's, and one that only has a name that a longer
// branch name was cut to is not.
func (o Ovnfs) holding(ctx context.Context, c ovnfsCheckout, branch string, detachedOK bool) (state string, ok bool) {
	head, err := o.out(ctx, c.Path, "symbolic-ref", "--short", "-q", "HEAD")
	if err == nil {
		return "", head == branch
	}
	if !gitcmd.IsExitCode(err, 1) {
		return "", false
	}
	if rebasing := o.rebaseBranch(ctx, c.Path); rebasing != "" {
		return "rebasing", rebasing == branch
	}
	return "detached", detachedOK && o.leftBranch(ctx, c, branch)
}

// leftBranch says the HEAD reflog of the checkout c records, since the checkout was made, a move off branch or the start of a rebase
// (which detaches HEAD without a "moving from" line when it is quit). The reflog the copy brought from the folder is older than the
// checkout and says nothing of it.
func (o Ovnfs) leftBranch(ctx context.Context, c ovnfsCheckout, branch string) bool {
	log, err := o.out(ctx, c.Path, "reflog", "show", "--date=unix", "--format=%gd\t%gs", "HEAD")
	if err != nil {
		return false
	}
	made := c.Created.Unix()
	for line := range strings.SplitSeq(log, "\n") {
		at, subject, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		_, stamp, ok := strings.Cut(strings.TrimSuffix(at, "}"), "@{")
		if !ok {
			continue
		}
		when, err := strconv.ParseInt(stamp, 10, 64)
		if err != nil || when < made {
			continue
		}
		if strings.Contains(subject, "moving from "+branch+" to ") || strings.HasPrefix(subject, "rebase") {
			return true
		}
	}
	return false
}

// resolve is the ovnfs checkout of the Issue worktree req names: the one named for the Project and branch whose source is req.Dir's
// repository. It must have the branch checked out, so a name another branch got by being cut short is not taken for it; and it is
// never the checkout that is req.Dir's own (or holds it), for that is the person's, not the Issue's, whatever branch it has out.
// A folder outside git and an Issue without a branch have none; only ovnfs failing to list is an error.
func (o Ovnfs) resolve(ctx context.Context, req Lookup) (ovnfsCheckout, bool, error) {
	branch := req.branch()
	if branch == "" {
		return ovnfsCheckout{}, false, nil
	}
	all, err := o.list(ctx)
	if err != nil {
		return ovnfsCheckout{}, false, err
	}
	top, err := o.out(ctx, req.Dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ovnfsCheckout{}, false, nil //nolint:nilerr // a folder outside git has no checkout to find: the lookup answers none
	}
	name := CheckoutName(req.Project, branch)
	for _, c := range all {
		if c.Name == name && samePath(c.Source, top) && !within(c.Path, req.Dir) {
			if state, ok := o.holding(ctx, c, branch, true); ok {
				c.state = state
				return c, true, nil
			}
		}
	}
	return ovnfsCheckout{}, false, nil
}

// resolveFolder is the ovnfs checkout that req.Dir is in or is, when it has the branch checked out: the Issue worktree a caller that
// has only its folder (RemoveIfDone, for an agent's recorded worktree) names. A caller that has the Issue's checkout uses resolve.
func (o Ovnfs) resolveFolder(ctx context.Context, req Lookup) (ovnfsCheckout, bool, error) {
	branch := req.branch()
	if branch == "" {
		return ovnfsCheckout{}, false, nil
	}
	all, err := o.list(ctx)
	if err != nil {
		return ovnfsCheckout{}, false, err
	}
	for _, c := range all {
		if within(c.Path, req.Dir) && nameFits(c.Name, branch) {
			if state, ok := o.holding(ctx, c, branch, false); ok {
				c.state = state
				return c, true, nil
			}
		}
	}
	return ovnfsCheckout{}, false, nil
}

// Check is the refusal Ensure would give for req.Dir: git's, then ovnfs failing to answer.
func (o Ovnfs) Check(ctx context.Context, req Request) error {
	if err := o.Git.Check(ctx, req); err != nil {
		return err
	}
	if _, err := o.list(ctx); err != nil {
		return CheckoutError{fmt.Errorf("ovnfs does not answer: %w", err)}
	}
	return nil
}

// ownCheckout is the refusal of a start whose Issue's checkout has the Issue's branch checked out itself (upstream is the branch it has
// out): a worktree beside it would merge the branch into itself, whatever the checkout holds. It is the Issue's trouble alone.
func ownCheckout(top, upstream, branch string) error {
	if upstream == branch {
		return fmt.Errorf("branch %s is checked out in the Issue's own checkout, %s", branch, top)
	}
	return nil
}

// locateIssue is Git's locate for a start on branch, which the Find and Ensure of this backend share: it refuses an Issue's checkout
// that has branch checked out (ownCheckout), so no start takes a worktree beside it, a checkout of the branch that ovnfs already has
// included.
func (o Ovnfs) locateIssue(ctx context.Context, dir, branch string) (top, prefix, upstream string, err error) {
	if top, prefix, upstream, err = o.locate(ctx, dir); err != nil {
		return "", "", "", err
	}
	return top, prefix, upstream, ownCheckout(top, upstream, branch)
}

func (o Ovnfs) Find(ctx context.Context, req Request) (Result, bool) {
	branch := req.branch()
	if branch == "" {
		return Result{}, false
	}
	top, prefix, upstream, err := o.locateIssue(ctx, req.Dir, branch)
	if err != nil {
		return Result{}, false
	}
	c, found, err := o.resolve(ctx, Lookup{Dir: top, WorkBranch: branch, Project: req.Project})
	if err != nil || !found {
		return Result{}, false
	}
	if tracked := o.baseOf(ctx, c.Path, branch); tracked != "" {
		upstream = tracked
	}
	return Result{Backend: BackendOvnfs, Name: c.Name, Branch: branch, Upstream: upstream, Checkout: top, Path: c.Path,
		StartDir: filepath.Join(c.Path, filepath.FromSlash(prefix))}, true
}

func (o Ovnfs) Ensure(ctx context.Context, req Request) (Result, error) {
	branch := req.branch()
	if branch == "" {
		branch = DerivedBranch(req.Teammate, req.ShortID, req.Title)
	}
	top, prefix, upstream, err := o.locateIssue(ctx, req.Dir, branch)
	if err != nil {
		return Result{}, err
	}
	if _, err := o.out(ctx, top, "check-ref-format", "--branch", branch); err != nil {
		return Result{}, err
	}
	name := CheckoutName(req.Project, branch)
	result := Result{Backend: BackendOvnfs, Name: name, Branch: branch, Upstream: upstream, Checkout: top}
	finish := func(path string) Result {
		result.Path, result.StartDir = path, filepath.Join(path, filepath.FromSlash(prefix))
		return result
	}
	lookup := Lookup{Dir: top, WorkBranch: branch, Project: req.Project}
	if c, found, err := o.resolve(ctx, lookup); err != nil {
		return Result{}, CheckoutError{err}
	} else if found {
		if result.Upstream, err = o.track(ctx, c.Path, branch, upstream); err != nil {
			return Result{}, err
		}
		return finish(c.Path), nil
	}
	out, err := o.run(ctx, []string{"new", "--rev", upstream, "--name=" + name, top})
	if err != nil {
		all, listErr := o.list(ctx)
		if listErr != nil {
			// ovnfs does not answer: that is the checkout's, the next Issue's start would meet the same.
			return Result{}, CheckoutError{errors.Join(err, listErr)}
		}
		i := slices.IndexFunc(all, func(c ovnfsCheckout) bool { return c.Name == name })
		if i < 0 {
			return Result{}, CheckoutError{err}
		}
		// The name is taken, by a checkout of this folder or another's: starts on this host take turns under the worktree lock, so
		// it is not a start that is making this Issue's checkout, and it is this Issue's trouble alone.
		return Result{}, fmt.Errorf("the ovnfs checkout name %s is taken by a checkout that is not this Issue's worktree: %w", name, err)
	}
	var made struct {
		Checkout ovnfsCheckout `json:"checkout"`
	}
	if err := json.Unmarshal(out, &made); err != nil || made.Checkout.Path == "" {
		return Result{}, fmt.Errorf("ovnfs new did not name the checkout it made: %q", out)
	}
	path := canonical(made.Checkout.Path)
	result.Made = true
	// A branch that exists already (kept by a removal, made by hand or by a git worktree start) is the Issue's: it is checked out with
	// its commits, and the checkout's copy of the repository has it. The copy brings the folder's worktree records, which belong to
	// the folder's worktrees and not to the checkout, so they go first: no branch is held by one, and the checkout cannot reach the
	// folder's Issue worktrees.
	if err := o.dropFolderWorktrees(ctx, path); err != nil {
		return Result{}, errors.Join(err, o.Undo(ctx, finish(path)))
	}
	_, showErr := o.out(ctx, path, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	var setup error
	if showErr == nil {
		_, setup = o.out(ctx, path, "checkout", branch)
	} else {
		result.BranchMade = true
		result.BranchRemade = req.WorkBranch != ""
		_, setup = o.out(ctx, path, "checkout", "-b", branch, "--track", upstream)
	}
	if setup == nil {
		result.Upstream, setup = o.track(ctx, path, branch, upstream)
	}
	ready := finish(path)
	if setup == nil {
		// `new --rev` keeps only the ignored files, so a binding that is untracked and not ignored is copied as git does it.
		setup = o.copyBindingFiles(ctx, req.Dir, path, ready.StartDir)
	}
	if setup != nil {
		return Result{}, errors.Join(setup, o.Undo(ctx, ready))
	}
	return ready, nil
}

// dropFolderWorktrees deletes the worktree records of the repository inside the checkout at path, which the copy took from the
// folder. A repository that lives outside the checkout (the folder is itself a linked worktree) is shared with the folder, so it is
// never touched.
func (o Ovnfs) dropFolderWorktrees(ctx context.Context, path string) error {
	common, err := o.out(ctx, path, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	common = canonical(filepath.FromSlash(common))
	if !within(path, common) {
		return nil
	}
	return os.RemoveAll(filepath.Join(common, "worktrees"))
}

// work is what the checkout at root holds that is someone's work: every entry of `git status`, untracked files one by one, but not
// a binding copy (a copy of the folder's binding made by this module or a hook of the checkout's) and not a file the folder ignores:
// `new --rev` brings the ignored files, so one that only an uncommitted ignore rule of the folder covers reads untracked at the rev.
func (o Ovnfs) work(ctx context.Context, source, root string) ([]change, error) {
	all, _, err := o.tree(ctx, root)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(c change) bool {
		if c.xy != "??" {
			return false
		}
		_, err := o.out(ctx, source, "check-ignore", "-q", "--", c.path)
		return err == nil
	}), nil
}

// Undo removes the checkout this start made, never by force: `ovnfs rm` refuses commits that were not landed, and a checkout with
// uncommitted changes stays, with the error saying so. Every entry of `git status` is a change, an untracked file too, except a binding copy and a file
// the folder ignores (see work).
func (o Ovnfs) Undo(ctx context.Context, r Result) error {
	// A rollback runs after the start failed, perhaps because ctx ended.
	ctx = context.WithoutCancel(ctx)
	work, err := o.work(ctx, r.Checkout, r.Path)
	if err != nil {
		return err
	}
	if len(work) > 0 {
		return fmt.Errorf("ovnfs checkout %s has changes that are not this start's (%s) and stays", r.Name, work[0])
	}
	_, err = o.run(ctx, []string{"rm", r.Name})
	return err
}

// landing is what `ovnfs land --dry-run` reports of a clean checkout.
type landing struct {
	// Pending says the land would change the folder: the checkout has commits it lacks.
	Pending bool
	// Old is the folder branch's commit before the land.
	Old string
}

func (o Ovnfs) landing(ctx context.Context, name string) (landing, error) {
	out, err := o.run(ctx, []string{"land", name, "--dry-run"})
	if err != nil {
		return landing{}, err
	}
	var dry struct {
		Applied   []json.RawMessage `json:"applied"`
		Merged    []json.RawMessage `json:"merged"`
		Conflicts []json.RawMessage `json:"conflicts"`
		Commit    string            `json:"commit"`
		Old       string            `json:"old"`
	}
	if err := json.Unmarshal(out, &dry); err != nil {
		return landing{}, fmt.Errorf("ovnfs land --dry-run: %w", err)
	}
	return landing{Pending: dry.Commit != dry.Old || len(dry.Applied)+len(dry.Merged)+len(dry.Conflicts) > 0, Old: dry.Old}, nil
}

// state reads the checkout's Status. Uncommitted says the checkout has changes that are someone's work: every entry of `git status`,
// untracked files one by one, less a binding copy and a file the folder ignores (see work). Merged says a land dry run has nothing to land, which is asked only of a clean checkout (land
// refuses a dirty one), so a dirty one is never Merged; a detached HEAD is Merged when nothing is uncommitted and its HEAD has no
// commit the base lacks, for a land takes the checkout's branch and the detached HEAD has none.
func (o Ovnfs) state(ctx context.Context, c ovnfsCheckout, branch string) (Status, error) {
	status := Status{Backend: BackendOvnfs, Path: c.Path, Branch: branch, Upstream: o.baseOf(ctx, c.Path, branch)}
	work, err := o.work(ctx, c.Source, c.Path)
	if err != nil {
		return Status{}, err
	}
	status.Uncommitted = len(work) > 0
	status.State = c.state
	if c.state == "rebasing" {
		return status, nil
	}
	var base string
	ref := branch
	switch {
	case c.state == "detached":
		// A land takes the checkout's branch, which a detached HEAD has none of: its commits are counted from HEAD.
		ref = "HEAD"
	case !status.Uncommitted:
		land, err := o.landing(ctx, c.Name)
		if err != nil {
			return Status{}, err
		}
		if !land.Pending {
			status.Merged = true
			return status, nil
		}
		base = land.Old
	}
	// The count starts at what the folder's branch was, which the checkout has unless the folder moved on; the checkout's own copy of
	// the upstream is the older answer. Something to land is at least one commit.
	counted := false
	for _, from := range []string{base, status.Upstream} {
		if from == "" {
			continue
		}
		if count, err := o.out(ctx, c.Path, "rev-list", "--count", from+".."+ref); err == nil {
			if status.Ahead, err = strconv.Atoi(count); err == nil {
				counted = true
				break
			}
		}
	}
	if c.state == "detached" {
		status.Merged = counted && status.Ahead == 0 && !status.Uncommitted
	}
	if status.Ahead == 0 && !status.Uncommitted && !status.Merged {
		status.Ahead = 1
	}
	return status, nil
}

func (o Ovnfs) Status(ctx context.Context, req Lookup) (Status, bool, error) {
	c, found, err := o.resolve(ctx, req)
	if err != nil || !found {
		return Status{}, false, err
	}
	status, err := o.state(ctx, c, req.branch())
	return status, err == nil, err
}

// refusal is why status is not safe to remove, "" when it is: ovnfs rm drops uncommitted edits without asking, and commits that
// were not landed are kept nowhere else.
func refusal(name string, status Status) error {
	switch {
	case status.State == "rebasing":
		return fmt.Errorf("ovnfs checkout %s has a rebase in progress", name)
	case status.Uncommitted:
		return fmt.Errorf("ovnfs checkout %s has uncommitted changes", name)
	case status.Merged:
		return nil
	case status.Ahead == 1:
		return fmt.Errorf("ovnfs checkout %s has 1 commit not landed", name)
	}
	return fmt.Errorf("ovnfs checkout %s has %d commits not landed", name, status.Ahead)
}

func (o Ovnfs) remove(ctx context.Context, c ovnfsCheckout, status Status) (Removed, error) {
	if err := refusal(c.Name, status); err != nil {
		return Removed{}, err
	}
	if _, err := o.run(ctx, []string{"rm", c.Name}); err != nil {
		return Removed{}, err
	}
	return Removed{Branch: status.Branch}, nil
}

func (o Ovnfs) Remove(ctx context.Context, req Lookup) (Removed, error) {
	c, found, err := o.resolve(ctx, req)
	if err != nil {
		return Removed{}, err
	}
	if !found {
		return Removed{}, ErrNoWorktree
	}
	status, err := o.state(ctx, c, req.branch())
	if err != nil {
		return Removed{}, err
	}
	return o.remove(ctx, c, status)
}

// RemoveIfDone finds the checkout through its own folder: req.Dir is the worktree's recorded path.
func (o Ovnfs) RemoveIfDone(ctx context.Context, req Lookup) (bool, error) {
	c, found, err := o.resolveFolder(ctx, req)
	if err != nil || !found {
		return false, err
	}
	return o.finish(ctx, c, req.branch())
}

// finish removes the checkout once it is clean and landed, and leaves it, without an error, when it is not.
func (o Ovnfs) finish(ctx context.Context, c ovnfsCheckout, branch string) (bool, error) {
	status, err := o.state(ctx, c, branch)
	if err != nil || c.state == "detached" || refusal(c.Name, status) != nil {
		return false, err
	}
	if _, err := o.remove(ctx, c, status); err != nil {
		return false, err
	}
	return true, nil
}
