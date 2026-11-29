package worktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	gitcmd "go.kenn.io/kit/git/cmd"
)

// gitTimeout bounds every git call.
const gitTimeout = 30 * time.Second

// lostRaceWaits is how long a start whose `git worktree add` failed waits, in all, for the worktree that beat it to show up in
// `git worktree list`: git makes the branch a moment before it registers the worktree.
const (
	lostRaceTries = 10
	lostRaceWait  = 100 * time.Millisecond
)

// bindingFiles are the kata binding files a new worktree needs for the agent's kata commands to find the Project: kata looks for
// `.kata.toml` only up to the nearest `.git`, which in a linked worktree is the worktree's own.
var bindingFiles = []string{".kata.toml", ".kata.local.toml"}

// ErrNoBranch refuses a start in a checkout with a detached HEAD: there is no branch for the Issue's branch to track and merge into.
var ErrNoBranch = errors.New("the checkout has no branch checked out")

// Git is the backend that makes git linked worktrees.
type Git struct {
	runner gitcmd.Runner
}

func NewGit() Git { return Git{runner: gitcmd.New()} }

// gitError is a failed git call as a person reads it: git's own words, or why git did not run.
type gitError struct{ err *gitcmd.GitError }

func (e gitError) Error() string {
	switch {
	case errors.Is(e.err, exec.ErrNotFound):
		return "git is not on PATH"
	case e.err.Stderr != "":
		return reason(e.err.Stderr)
	}
	return e.err.Error()
}

// reason is the lines of git's stderr that say what failed (`fatal:` and `error:`), without the progress lines before them; all of it when no line does.
func reason(stderr string) string {
	var said []string
	for line := range strings.SplitSeq(stderr, "\n") {
		if strings.HasPrefix(line, "fatal: ") || strings.HasPrefix(line, "error: ") {
			said = append(said, strings.TrimSpace(line))
		}
	}
	if len(said) == 0 {
		return stderr
	}
	return strings.Join(said, "; ")
}

func (e gitError) Unwrap() error { return e.err }

// out runs git in dir under gitTimeout and returns its stdout without the final newline.
func (g Git) out(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	out, err := g.runner.Output(ctx, dir, args...)
	if err != nil {
		if failed, ok := errors.AsType[*gitcmd.GitError](err); ok {
			return "", gitError{failed}
		}
		return "", err
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

// PrimaryRoot is the top level of the main worktree of the repository whose working tree is gitRoot: the parent of git's common
// directory, so every linked worktree shares one answer. A submodule's common directory sits inside its parent's .git, so its
// own top level is the root.
func PrimaryRoot(ctx context.Context, runner gitcmd.Runner, gitRoot string) (string, error) {
	raw, err := runner.Output(ctx, gitRoot, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", fmt.Errorf("git rev-parse --git-common-dir: %w", err)
	}
	super, err := runner.Output(ctx, gitRoot, "rev-parse", "--show-superproject-working-tree")
	if err != nil {
		return "", fmt.Errorf("git rev-parse --show-superproject-working-tree: %w", err)
	}
	if strings.TrimSpace(string(super)) != "" {
		return gitRoot, nil
	}
	return filepath.Dir(filepath.Clean(filepath.FromSlash(strings.TrimSpace(string(raw))))), nil
}

// locate is the top of the repository req.Dir is in, req.Dir's folder inside it (git's prefix, with its trailing slash) and the
// branch the checkout has checked out.
func (g Git) locate(ctx context.Context, dir string) (top, prefix, upstream string, err error) {
	if _, err := os.Stat(dir); err != nil {
		return "", "", "", fmt.Errorf("a worktree needs the folder: %w", err)
	}
	where, err := g.out(ctx, dir, "rev-parse", "--show-toplevel", "--show-prefix")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", "", "", err
		}
		return "", "", "", fmt.Errorf("a worktree needs the folder to be in a git repository: %w", err)
	}
	top, prefix, _ = strings.Cut(where, "\n")
	top = filepath.Clean(filepath.FromSlash(top))
	upstream, err = g.out(ctx, top, "symbolic-ref", "--short", "-q", "HEAD")
	if gitcmd.IsExitCode(err, 1) {
		return "", "", "", ErrNoBranch
	}
	if err != nil {
		return "", "", "", err
	}
	return top, prefix, upstream, nil
}

// Check is the refusal Ensure would give for req.Dir before it makes anything: no repository, no branch checked out, git missing.
func (g Git) Check(ctx context.Context, req Request) error {
	_, _, _, err := g.locate(ctx, req.Dir)
	return err
}

// Find is the worktree that has req.WorkBranch checked out, without changing anything; false when the Issue has no work.branch, the
// folder is not in a git repository with a branch, or this host has no such worktree.
func (g Git) Find(ctx context.Context, req Request) (Result, bool) {
	if req.WorkBranch == "" {
		return Result{}, false
	}
	top, prefix, upstream, err := g.locate(ctx, req.Dir)
	if err != nil {
		return Result{}, false
	}
	path, found, err := g.find(ctx, top, req.WorkBranch)
	if err != nil || !found {
		return Result{}, false
	}
	return Result{Backend: BackendGit, Branch: req.WorkBranch, Upstream: upstream, Checkout: top, Path: path, StartDir: filepath.Join(path, filepath.FromSlash(prefix))}, true
}

func (g Git) Ensure(ctx context.Context, req Request) (Result, error) {
	top, prefix, upstream, err := g.locate(ctx, req.Dir)
	if err != nil {
		return Result{}, err
	}
	branch := req.WorkBranch
	if branch == "" {
		branch = DerivedBranch(req.Teammate, req.ShortID, req.Title)
	}
	if _, err := g.out(ctx, top, "check-ref-format", "--branch", branch); err != nil {
		return Result{}, err
	}
	result := Result{Backend: BackendGit, Branch: branch, Upstream: upstream, Checkout: top}
	finish := func(path string) Result {
		result.Path, result.StartDir = path, filepath.Join(path, filepath.FromSlash(prefix))
		return result
	}
	if path, found, err := g.find(ctx, top, branch); err != nil {
		return Result{}, err
	} else if found {
		return finish(path), nil
	}
	rootCtx, cancel := context.WithTimeout(ctx, gitTimeout)
	primary, err := PrimaryRoot(rootCtx, g.runner, top)
	cancel()
	if err != nil {
		return Result{}, err
	}
	folders := req.WorktreeDir
	if folders == "" {
		folders = filepath.Join(filepath.Dir(primary), filepath.Base(primary)+"-worktrees")
	}
	path := filepath.Join(folders, strings.ReplaceAll(branch, "/", "-"))
	args := []string{"worktree", "add", "--track", "-b", branch, path, upstream}
	_, existing := g.out(ctx, top, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	switch {
	case existing == nil:
		args = []string{"worktree", "add", path, branch}
	case !gitcmd.IsExitCode(existing, 1):
		return Result{}, existing
	}
	if _, err := g.out(ctx, top, args...); err != nil {
		// Another Pane starting an agent on the Issue may have made the worktree first.
		if found, ok := g.waitFor(ctx, top, branch); ok {
			return finish(found), nil
		}
		// git makes the branch before the folder, so a branch this call asked for may be left behind. -d refuses one a worktree has checked out.
		if existing != nil {
			_, _ = g.out(ctx, top, "branch", "-d", branch)
		}
		return Result{}, err
	}
	result.Made, result.BranchMade = true, existing != nil
	result.BranchElsewhere = result.BranchMade && req.WorkBranch != ""
	made := finish(path)
	if err := g.copyBindingFiles(ctx, req.Dir, made.StartDir); err != nil {
		return Result{}, errors.Join(err, g.Undo(ctx, made))
	}
	return made, nil
}

// find is the worktree of the repository at top that has branch checked out.
func (g Git) find(ctx context.Context, top, branch string) (path string, found bool, err error) {
	list, err := g.out(ctx, top, "worktree", "list", "--porcelain")
	if err != nil {
		return "", false, err
	}
	for _, entry := range strings.Split(list, "\n\n") {
		var root, checkedOut string
		for line := range strings.SplitSeq(entry, "\n") {
			if rest, ok := strings.CutPrefix(line, "worktree "); ok {
				root = filepath.Clean(filepath.FromSlash(strings.TrimRight(rest, "\r")))
			}
			if rest, ok := strings.CutPrefix(line, "branch refs/heads/"); ok {
				checkedOut = strings.TrimRight(rest, "\r")
			}
		}
		if checkedOut != branch || root == "" {
			continue
		}
		if root == top {
			return "", false, fmt.Errorf("branch %s is checked out in the Issue's own checkout, %s", branch, top)
		}
		return root, true, nil
	}
	return "", false, nil
}

// waitFor looks for the worktree of branch, again for a while: the Pane that is making it has not registered it yet.
func (g Git) waitFor(ctx context.Context, top, branch string) (string, bool) {
	for range lostRaceTries {
		if path, found, err := g.find(ctx, top, branch); err == nil && found {
			return path, true
		}
		select {
		case <-ctx.Done():
			return "", false
		case <-time.After(lostRaceWait):
		}
	}
	return "", false
}

// copyBindingFiles copies the kata binding files of dir to the same place in the worktree at start, each only when git does not
// track it (a tracked one is in the worktree already) and the worktree has none, so a copy a git hook made is left alone.
func (g Git) copyBindingFiles(ctx context.Context, dir, start string) error {
	for _, name := range bindingFiles {
		src := filepath.Join(dir, name)
		info, err := os.Stat(src)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := g.out(ctx, dir, "ls-files", "--error-unmatch", "--", name); err == nil {
			continue
		} else if !gitcmd.IsExitCode(err, 1) {
			return err
		}
		dst := filepath.Join(start, name)
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		text, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(start, 0o755); err != nil {
			return err
		}
		// O_EXCL: a copy that appears since the check is the other writer's and stays.
		file, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, err = file.Write(text)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return fmt.Errorf("copy %s into the worktree: %w", name, err)
		}
	}
	return nil
}

func (g Git) Undo(ctx context.Context, r Result) error {
	// A rollback runs after the start failed, perhaps because ctx ended.
	ctx = context.WithoutCancel(ctx)
	_, err := g.out(ctx, r.Checkout, "worktree", "remove", "--force", r.Path)
	if err != nil || !r.BranchMade {
		return err
	}
	_, err = g.out(ctx, r.Checkout, "branch", "-D", r.Branch)
	return err
}

// locateWorktree finds the Issue worktree req names: the top of the Issue's checkout and the worktree's root.
func (g Git) locateWorktree(ctx context.Context, req Lookup) (top, path string, err error) {
	if req.WorkBranch == "" {
		return "", "", ErrNoWorktree
	}
	top, err = g.out(ctx, req.Dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", err
	}
	top = filepath.Clean(filepath.FromSlash(top))
	path, found, err := g.find(ctx, top, req.WorkBranch)
	if err != nil {
		return "", "", err
	}
	if !found {
		return "", "", ErrNoWorktree
	}
	return top, path, nil
}

// upstreamOf is the branch the Issue's branch is compared with: the one it tracks, else the one the Issue's checkout has checked
// out; "" when neither is known.
func (g Git) upstreamOf(ctx context.Context, top, branch string) string {
	if up, err := g.out(ctx, top, "rev-parse", "--abbrev-ref", "--symbolic-full-name", branch+"@{upstream}"); err == nil && up != "" {
		return up
	}
	if up, err := g.out(ctx, top, "symbolic-ref", "--short", "-q", "HEAD"); err == nil {
		return up
	}
	return ""
}

func (g Git) Status(ctx context.Context, req Lookup) (Status, bool, error) {
	top, path, err := g.locateWorktree(ctx, req)
	if errors.Is(err, ErrNoWorktree) {
		return Status{}, false, nil
	}
	if err != nil {
		return Status{}, false, err
	}
	status := Status{Backend: BackendGit, Path: path, Branch: req.WorkBranch, Upstream: g.upstreamOf(ctx, top, req.WorkBranch)}
	porcelain, err := g.out(ctx, path, "status", "--porcelain")
	if err != nil {
		return Status{}, false, err
	}
	status.Uncommitted = porcelain != ""
	if status.Upstream == "" {
		return status, true, nil
	}
	count, err := g.out(ctx, top, "rev-list", "--count", status.Upstream+".."+req.WorkBranch)
	if err != nil {
		return Status{}, false, err
	}
	if status.Ahead, err = strconv.Atoi(count); err != nil {
		return Status{}, false, fmt.Errorf("git rev-list --count: %w", err)
	}
	status.Merged = status.Ahead == 0
	return status, true, nil
}

func (g Git) Remove(ctx context.Context, req Lookup) (Removed, error) {
	top, path, err := g.locateWorktree(ctx, req)
	if err != nil {
		return Removed{}, err
	}
	if _, err := g.out(ctx, top, "worktree", "remove", path); err != nil {
		return Removed{}, err
	}
	removed := Removed{Branch: req.WorkBranch}
	if _, err := g.out(ctx, top, "branch", "-d", req.WorkBranch); err != nil {
		var failed gitError
		if errors.As(err, &failed) && strings.Contains(failed.err.Stderr, "not fully merged") {
			removed.BranchKept = true
			return removed, nil
		}
		return removed, fmt.Errorf("the worktree is gone but its branch is not: %w", err)
	}
	return removed, nil
}

// RemoveIfDone removes the worktree through Remove, the same never-forced git commands, once it is clean and its branch is merged.
func (g Git) RemoveIfDone(ctx context.Context, req Lookup) (bool, error) {
	if req.WorkBranch == "" {
		return false, nil
	}
	root, err := g.out(ctx, req.Dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return false, err
	}
	primary, err := PrimaryRoot(ctx, g.runner, filepath.Clean(filepath.FromSlash(root)))
	if err != nil {
		return false, err
	}
	req.Dir = primary
	status, found, err := g.Status(ctx, req)
	if err != nil || !found || status.Uncommitted || !status.Merged {
		return false, err
	}
	if _, err := g.Remove(ctx, req); err != nil {
		return false, err
	}
	return true, nil
}
