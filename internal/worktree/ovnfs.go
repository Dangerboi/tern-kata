package worktree

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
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

func NewOvnfs(git Git, run OvnfsRunner) Ovnfs { return Ovnfs{Git: git, run: run} }

// CheckoutName is the name of the ovnfs checkout of an Issue worktree: `<project>-<branch with / as ->`, lowercased, with every
// character outside ovnfs's name rule (lowercase letters, digits, `.`, `_`, `-`) turned into `-`, cut to 64 characters.
func CheckoutName(project, branch string) string {
	name := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		}
		return '-'
	}, strings.ToLower(project+"-"+strings.ReplaceAll(branch, "/", "-")))
	return name[:min(len(name), ovnfsNameLimit)]
}

// ovnfsCheckout is one entry of `ovnfs ls --json`.
type ovnfsCheckout struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Source string `json:"source"`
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
	return ls.Checkouts, nil
}

func samePath(a, b string) bool {
	return filepath.Clean(filepath.FromSlash(a)) == filepath.Clean(filepath.FromSlash(b))
}

// within says dir is path or a folder inside it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(filepath.Clean(filepath.FromSlash(path)), filepath.Clean(filepath.FromSlash(dir)))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// resolve is the ovnfs checkout of the Issue worktree req names: the checkout req.Dir is in, else the one named for the Project and
// branch whose source is req.Dir's repository. Either must have the branch checked out, so the Issue's own checkout, when it is an
// ovnfs checkout itself, and a name another branch got by being cut short are not taken for it. A folder outside git and an
// Issue without a branch have none; only ovnfs failing to list is an error.
func (o Ovnfs) resolve(ctx context.Context, req Lookup) (ovnfsCheckout, bool, error) {
	if req.WorkBranch == "" {
		return ovnfsCheckout{}, false, nil
	}
	all, err := o.list(ctx)
	if err != nil {
		return ovnfsCheckout{}, false, err
	}
	onBranch := func(c ovnfsCheckout) bool {
		head, err := o.out(ctx, c.Path, "symbolic-ref", "--short", "-q", "HEAD")
		return err == nil && head == req.WorkBranch
	}
	for _, c := range all {
		if within(c.Path, req.Dir) && onBranch(c) {
			return c, true, nil
		}
	}
	top, err := o.out(ctx, req.Dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ovnfsCheckout{}, false, nil //nolint:nilerr // a folder outside git has no checkout to find: the lookup answers none
	}
	name := CheckoutName(req.Project, req.WorkBranch)
	for _, c := range all {
		if c.Name == name && samePath(c.Source, top) && onBranch(c) {
			return c, true, nil
		}
	}
	return ovnfsCheckout{}, false, nil
}

func (o Ovnfs) Find(ctx context.Context, req Request) (Result, bool) {
	if req.WorkBranch == "" {
		return Result{}, false
	}
	top, prefix, upstream, err := o.locate(ctx, req.Dir)
	if err != nil {
		return Result{}, false
	}
	c, found, err := o.resolve(ctx, Lookup{Dir: top, WorkBranch: req.WorkBranch, Project: req.Project})
	if err != nil || !found {
		return Result{}, false
	}
	return Result{Backend: BackendOvnfs, Name: c.Name, Branch: req.WorkBranch, Upstream: upstream, Checkout: top, Path: c.Path,
		StartDir: filepath.Join(c.Path, filepath.FromSlash(prefix))}, true
}

func (o Ovnfs) Ensure(ctx context.Context, req Request) (Result, error) {
	top, prefix, upstream, err := o.locate(ctx, req.Dir)
	if err != nil {
		return Result{}, err
	}
	branch := req.WorkBranch
	if branch == "" {
		branch = DerivedBranch(req.Teammate, req.ShortID, req.Title)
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
		return Result{}, err
	} else if found {
		return finish(c.Path), nil
	}
	out, err := o.run(ctx, []string{"new", "--rev", upstream, "--name=" + name, top})
	if err != nil {
		// Another Pane starting an agent on the Issue may have made the checkout first.
		if c, ok := o.waitFor(ctx, lookup); ok {
			return finish(c.Path), nil
		}
		return Result{}, err
	}
	var made struct {
		Checkout ovnfsCheckout `json:"checkout"`
	}
	if err := json.Unmarshal(out, &made); err != nil || made.Checkout.Path == "" {
		return Result{}, fmt.Errorf("ovnfs new did not name the checkout it made: %q", out)
	}
	result.Made, result.BranchMade = true, true
	result.BranchElsewhere = req.WorkBranch != ""
	if _, err := o.out(ctx, made.Checkout.Path, "checkout", "-b", branch, "--track", upstream); err != nil {
		return Result{}, errors.Join(err, o.Undo(ctx, finish(made.Checkout.Path)))
	}
	return finish(made.Checkout.Path), nil
}

// waitFor looks for the Issue's checkout again for a while: the Pane that is making it has not given it its branch yet.
func (o Ovnfs) waitFor(ctx context.Context, req Lookup) (ovnfsCheckout, bool) {
	for range lostRaceTries {
		if c, found, err := o.resolve(ctx, req); err == nil && found {
			return c, true
		}
		select {
		case <-ctx.Done():
			return ovnfsCheckout{}, false
		case <-time.After(lostRaceWait):
		}
	}
	return ovnfsCheckout{}, false
}

func (o Ovnfs) Undo(ctx context.Context, r Result) error {
	// A rollback runs after the start failed, perhaps because ctx ended.
	ctx = context.WithoutCancel(ctx)
	_, err := o.run(ctx, []string{"rm", "--force", r.Name})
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

// state reads the checkout's Status. Uncommitted is `git status --porcelain` in it; Merged says a land dry run has nothing to land,
// which is asked only of a clean checkout (land refuses a dirty one), so a dirty one is never Merged.
func (o Ovnfs) state(ctx context.Context, c ovnfsCheckout, branch string) (Status, error) {
	status := Status{Backend: BackendOvnfs, Path: c.Path, Branch: branch}
	if up, err := o.out(ctx, c.Path, "rev-parse", "--abbrev-ref", "--symbolic-full-name", branch+"@{upstream}"); err == nil {
		status.Upstream = up
	}
	porcelain, err := o.out(ctx, c.Path, "status", "--porcelain")
	if err != nil {
		return Status{}, err
	}
	status.Uncommitted = porcelain != ""
	var base string
	if !status.Uncommitted {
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
	for _, from := range []string{base, status.Upstream} {
		if from == "" {
			continue
		}
		if count, err := o.out(ctx, c.Path, "rev-list", "--count", from+".."+branch); err == nil {
			if status.Ahead, err = strconv.Atoi(count); err == nil {
				break
			}
		}
	}
	if status.Ahead == 0 && !status.Uncommitted {
		status.Ahead = 1
	}
	return status, nil
}

func (o Ovnfs) Status(ctx context.Context, req Lookup) (Status, bool, error) {
	c, found, err := o.resolve(ctx, req)
	if err != nil || !found {
		return Status{}, false, err
	}
	status, err := o.state(ctx, c, req.WorkBranch)
	return status, err == nil, err
}

// refusal is why status is not safe to remove, "" when it is: ovnfs rm drops uncommitted edits without asking, and commits that
// were not landed are kept nowhere else.
func refusal(name string, status Status) error {
	switch {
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
	status, err := o.state(ctx, c, req.WorkBranch)
	if err != nil {
		return Removed{}, err
	}
	return o.remove(ctx, c, status)
}

func (o Ovnfs) RemoveIfDone(ctx context.Context, req Lookup) (bool, error) {
	c, found, err := o.resolve(ctx, req)
	if err != nil || !found {
		return false, err
	}
	return o.finish(ctx, c, req.WorkBranch)
}

// finish removes the checkout once it is clean and landed, and leaves it, without an error, when it is not.
func (o Ovnfs) finish(ctx context.Context, c ovnfsCheckout, branch string) (bool, error) {
	status, err := o.state(ctx, c, branch)
	if err != nil || refusal(c.Name, status) != nil {
		return false, err
	}
	if _, err := o.remove(ctx, c, status); err != nil {
		return false, err
	}
	return true, nil
}
