package worktree

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	gitcmd "go.kenn.io/kit/git/cmd"
)

// gitTimeout bounds every git call.
const gitTimeout = 30 * time.Second

// lostRaceTries and lostRaceWait are how long a start whose `git worktree add` failed waits, in all, for the worktree that beat it
// to show up in `git worktree list`: git makes the branch a moment before it registers the worktree.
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
	// runner reads the person's own git configuration (global and system), so what they ignore through core.excludesFile stays
	// ignored here and their filters (LFS) run at `worktree add`. It runs with LC_ALL=C, for the code reads git's English words.
	runner gitcmd.Runner
	// plain reads no global or system configuration: the lookup of the primary checkout must give the answer the rest of the Pane
	// gets, whatever a person's config says.
	plain gitcmd.Runner
}

func NewGit() Git {
	user := gitcmd.New()
	user.NullGlobalConfig, user.NoSystemConfig = false, false
	user.Env = append(os.Environ(), "LC_ALL=C")
	return Git{runner: user, plain: gitcmd.New()}
}

// canonical is path cleaned and with its symbolic links resolved when it exists: git reports real paths, so a path recorded or
// compared anywhere is this one.
func canonical(path string) string {
	path = filepath.Clean(filepath.FromSlash(path))
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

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

// primary is PrimaryRoot under gitTimeout, through the runner that reads no person's configuration.
func (g Git) primary(ctx context.Context, gitRoot string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	return PrimaryRoot(ctx, g.plain, gitRoot)
}

// locate is the top of the repository req.Dir is in, req.Dir's folder inside it (git's prefix, with its trailing slash) and the
// branch the checkout has checked out. Its failures are the checkout's (CheckoutError).
func (g Git) locate(ctx context.Context, dir string) (top, prefix, upstream string, err error) {
	top, prefix, upstream, err = g.locateIn(ctx, dir)
	if err != nil {
		err = CheckoutError{err}
	}
	return top, prefix, upstream, err
}

func (g Git) locateIn(ctx context.Context, dir string) (top, prefix, upstream string, err error) {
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
	top = canonical(top)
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

// Find is the worktree that has the Issue's branch checked out, without changing anything; false when the Issue has no branch (no
// work.branch and nothing to derive one from), the folder is not in a git repository with a branch, or this host has no such
// worktree.
func (g Git) Find(ctx context.Context, req Request) (Result, bool) {
	branch := req.branch()
	if branch == "" {
		return Result{}, false
	}
	top, prefix, _, err := g.locate(ctx, req.Dir)
	if err != nil {
		return Result{}, false
	}
	found, err := g.find(ctx, top, branch)
	if err != nil || found.path == "" {
		return Result{}, false
	}
	return Result{Backend: BackendGit, Branch: branch, Upstream: g.upstreamOf(ctx, top, branch), Checkout: top, Path: found.path,
		StartDir: filepath.Join(found.path, filepath.FromSlash(prefix))}, true
}

func (g Git) Ensure(ctx context.Context, req Request) (Result, error) {
	top, prefix, upstream, err := g.locate(ctx, req.Dir)
	if err != nil {
		return Result{}, err
	}
	branch := req.branch()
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
	found, err := g.find(ctx, top, branch)
	if err != nil {
		return Result{}, err
	}
	if found.path != "" {
		if result.Upstream, err = g.track(ctx, top, branch, upstream); err != nil {
			return Result{}, err
		}
		return finish(found.path), nil
	}
	primary, err := g.primary(ctx, top)
	if err != nil {
		return Result{}, CheckoutError{err}
	}
	folders := req.WorktreeDir
	switch {
	case folders == "":
		folders = filepath.Join(filepath.Dir(primary), filepath.Base(primary)+"-worktrees")
	case req.WorktreeDirShared:
		// Projects that share the folder must not share a name for two Issues that have the same short id and title, nor two
		// repositories whose folders have the same name: each gets a folder of its name and a short hash of its path.
		folders = filepath.Join(folders, sharedFolderName(primary))
	}
	path := filepath.Join(folders, strings.ReplaceAll(branch, "/", "-"))
	args := []string{"worktree", "add", "--track", "-b", branch, path, upstream}
	_, existing := g.out(ctx, top, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	switch {
	case existing == nil && found.stale:
		// The branch is checked out in a worktree whose folder is gone: git refuses it until that registration goes; -f takes it over.
		args = []string{"worktree", "add", "-f", path, branch}
	case existing == nil:
		args = []string{"worktree", "add", path, branch}
	case !gitcmd.IsExitCode(existing, 1):
		return Result{}, existing
	}
	result.Made, result.BranchMade = true, existing != nil
	if _, err := g.out(ctx, top, args...); err != nil {
		// git may have made the worktree before it failed (a hook exited non-zero, or the deadline killed it and left it locked as
		// initializing). Starts on one host take turns under the worktree lock, so a worktree that git made at this start's own path
		// is this start's, and nobody on this host can have joined it: it goes by force (unlock, remove -f -f), and git's words are
		// the refusal. A refusal before git made anything (a lost race with a start on another host that shares the folder) leaves the
		// worktree at the path to the start that made it.
		if addMadeWorktree(err) && g.registered(ctx, top, path) {
			if discardErr := g.discard(ctx, top, path, branch, existing != nil); discardErr != nil {
				err = fmt.Errorf("%w (and the worktree %s it made could not be removed: %w)", err, path, discardErr)
			}
			return Result{}, err
		}
		result.Made, result.BranchMade = false, false
		// Another Pane starting an agent on the Issue (on another host that shares the folder) may have made the worktree first.
		if other, ok := g.waitFor(ctx, top, branch); ok {
			var trackErr error
			if result.Upstream, trackErr = g.track(ctx, top, branch, upstream); trackErr != nil {
				return Result{}, trackErr
			}
			return finish(other), nil
		}
		// git makes the branch before the folder, so a branch this call asked for may be left behind. -d refuses one a worktree has checked out.
		if existing != nil {
			_, _ = g.out(ctx, top, "branch", "-d", branch)
		}
		return Result{}, err
	}
	result.BranchRemade = result.BranchMade && req.WorkBranch != ""
	made := finish(canonical(path))
	// `worktree add path branch` sets no upstream, and the checkout branch the Issue's branch was made from is recorded either way.
	var trackErr error
	if made.Upstream, trackErr = g.track(ctx, top, branch, upstream); trackErr != nil {
		return Result{}, errors.Join(trackErr, g.Undo(ctx, made))
	}
	result.Upstream = made.Upstream
	if err := g.copyBindingFiles(ctx, req.Dir, made.Path, made.StartDir); err != nil {
		return Result{}, errors.Join(err, g.Undo(ctx, made))
	}
	return made, nil
}

// sharedFolderName is the folder of a primary checkout inside the worktree folder that Projects share: its name and a short hash of its
// path, so two repositories with one folder name do not share a folder.
func sharedFolderName(primary string) string {
	sum := sha256.Sum256([]byte(canonical(primary)))
	return filepath.Base(primary) + "-" + hex.EncodeToString(sum[:4])
}

// registered says git lists a worktree at path.
func (g Git) registered(ctx context.Context, top, path string) bool {
	list, err := g.out(ctx, top, "worktree", "list", "--porcelain")
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(list, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "worktree "); ok && samePath(rest, path) {
			return true
		}
	}
	return false
}

// addMadeWorktree says the failed `git worktree add` that gave err got as far as making the worktree. A refusal that comes before git
// makes anything (the path or the branch is taken: a lost race) is git's own: it exits with status 128 (or 255, when a child git
// process died) and its last stderr line is a `fatal:` one. Anything else (a hook that exits non-zero, with whatever it printed,
// or a git that a deadline killed and that has no exit status) happened after git made the worktree.
func addMadeWorktree(err error) bool {
	failed, ok := errors.AsType[gitError](err)
	if !ok {
		return true
	}
	code, exited := failed.err.ExitCode()
	if !exited || (code != 128 && code != 255) {
		return true
	}
	lines := strings.Split(strings.TrimSpace(failed.err.Stderr), "\n")
	return !strings.HasPrefix(lines[len(lines)-1], "fatal: ")
}

// discard takes away the worktree at path that a failed `git worktree add` left, by force, and the branch the add made (branchMade).
// Only a start that made the worktree itself calls it, never one that joined a worktree.
func (g Git) discard(ctx context.Context, top, path, branch string, branchMade bool) error {
	ctx = context.WithoutCancel(ctx)
	// A worktree that a killed `add` left is locked as initializing.
	_, _ = g.out(ctx, top, "worktree", "unlock", path)
	if _, err := g.out(ctx, top, "worktree", "remove", "-f", "-f", path); err != nil {
		return err
	}
	if !branchMade {
		return nil
	}
	if _, err := g.out(ctx, top, "branch", "-d", branch); err != nil {
		var failed gitError
		if errors.As(err, &failed) && strings.Contains(failed.err.Stderr, "not fully merged") {
			return nil
		}
		return err
	}
	return nil
}

// worktreeOf is where the branch asked for is checked out: path is the live worktree's root, "" when none; stale says a worktree
// whose folder is gone is registered with the branch. state is "rebasing" for a worktree with a rebase of the branch in progress
// and "detached" for one on a detached HEAD found by its folder's name, "" for one that has the branch checked out.
type worktreeOf struct {
	path  string
	stale bool
	state string
}

// rebaseBranch is the branch the rebase in progress in the worktree at dir is rebasing, "" when none is: git records it in
// the worktree's rebase-merge or rebase-apply folder, while HEAD is detached.
func (g Git) rebaseBranch(ctx context.Context, dir string) string {
	for _, folder := range []string{"rebase-merge", "rebase-apply"} {
		file, err := g.out(ctx, dir, "rev-parse", "--path-format=absolute", "--git-path", folder+"/head-name")
		if err != nil {
			return ""
		}
		if text, err := os.ReadFile(filepath.FromSlash(file)); err == nil {
			return strings.TrimPrefix(strings.TrimSpace(string(text)), "refs/heads/")
		}
	}
	return ""
}

// find is the worktree of the repository at top that has branch checked out, or a rebase of it in progress, or (detached) is in the
// folder a worktree for branch gets. A worktree whose folder a person deleted is not one (git lists it as prunable).
func (g Git) find(ctx context.Context, top, branch string) (worktreeOf, error) {
	list, err := g.out(ctx, top, "worktree", "list", "--porcelain")
	if err != nil {
		return worktreeOf{}, err
	}
	var found worktreeOf
	for _, entry := range strings.Split(list, "\n\n") {
		var root, checkedOut string
		var prunable, detached bool
		for line := range strings.SplitSeq(entry, "\n") {
			line = strings.TrimRight(line, "\r")
			if rest, ok := strings.CutPrefix(line, "worktree "); ok {
				root = canonical(rest)
			}
			if rest, ok := strings.CutPrefix(line, "branch refs/heads/"); ok {
				checkedOut = rest
			}
			if line == "prunable" || strings.HasPrefix(line, "prunable ") {
				prunable = true
			}
			if line == "detached" {
				detached = true
			}
		}
		if root == "" {
			continue
		}
		state := ""
		switch {
		case checkedOut == branch:
		case checkedOut == "" && detached && !prunable && root != top:
			switch rebasing := g.rebaseBranch(ctx, root); {
			case rebasing == branch:
				state = "rebasing"
			case rebasing == "" && filepath.Base(root) == strings.ReplaceAll(branch, "/", "-"):
				state = "detached"
			default:
				continue
			}
		default:
			continue
		}
		if prunable {
			found.stale = true
			continue
		}
		if root == top {
			return worktreeOf{}, fmt.Errorf("branch %s is checked out in the Issue's own checkout, %s", branch, top)
		}
		found.path, found.state = root, state
		return found, nil
	}
	return found, nil
}

// waitFor looks for the worktree of branch, again for a while: the Pane that is making it has not registered it yet.
func (g Git) waitFor(ctx context.Context, top, branch string) (string, bool) {
	for range lostRaceTries {
		if found, err := g.find(ctx, top, branch); err == nil && found.path != "" {
			return found.path, true
		}
		select {
		case <-ctx.Done():
			return "", false
		case <-time.After(lostRaceWait):
		}
	}
	return "", false
}

// bindingCopiesName is the file, in the worktree's own git folder (so git removes it with the worktree), that lists the binding copies
// this module made in it.
const bindingCopiesName = "tern-kata-binding-copies"

// bindingCopy is one binding file this module copied into a worktree: its path from the worktree's root, with slashes, and the
// SHA-256 of what was copied, so a copy someone has edited is told from one that is still ours.
type bindingCopy struct {
	Path string `json:"path"`
	Sum  string `json:"sum"`
}

func sumOf(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}

func (g Git) copiesFile(ctx context.Context, root string) (string, error) {
	file, err := g.out(ctx, root, "rev-parse", "--path-format=absolute", "--git-path", bindingCopiesName)
	if err != nil {
		return "", err
	}
	return filepath.FromSlash(file), nil
}

// readCopies is the binding copies this module made in the worktree at root; none when there is no record.
func (g Git) readCopies(ctx context.Context, root string) []bindingCopy {
	file, err := g.copiesFile(ctx, root)
	if err != nil {
		return nil
	}
	text, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var copies []bindingCopy
	if json.Unmarshal(text, &copies) != nil {
		return nil
	}
	return copies
}

func (g Git) recordCopy(ctx context.Context, root string, c bindingCopy) error {
	file, err := g.copiesFile(ctx, root)
	if err != nil {
		return err
	}
	text, err := json.Marshal(append(g.readCopies(ctx, root), c))
	if err != nil {
		return err
	}
	return os.WriteFile(file, text, 0o600)
}

// copyBindingFiles copies the kata binding files of dir to the same place in the worktree at start (root is its top), each only when
// git does not track it (a tracked one is in the worktree already) and the worktree has none, so a copy a git hook made is left
// alone. Each copy is recorded, for it is the only kind of untracked file a removal deletes itself.
func (g Git) copyBindingFiles(ctx context.Context, dir, root, start string) error {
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
		if err := os.MkdirAll(start, 0o750); err != nil {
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
		rel, err := filepath.Rel(root, dst)
		if err != nil {
			return err
		}
		if err := g.recordCopy(ctx, root, bindingCopy{Path: filepath.ToSlash(rel), Sum: sumOf(text)}); err != nil {
			return err
		}
	}
	return nil
}

// change is one entry of `git status --porcelain -z`: its two status letters and its path from the repository's root.
type change struct{ xy, path string }

func (c change) String() string { return c.xy + " " + c.path }

// parseStatus reads the output of `git status --porcelain -z`: entries end in NUL and paths are never quoted, so a space or a
// non-ASCII letter in a path is plain. A rename or copy is followed by its source path, which is not an entry of its own.
func parseStatus(out string) []change {
	var all []change
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		c := change{xy: f[:2], path: f[3:]}
		if strings.ContainsAny(c.xy, "RC") {
			i++
		}
		all = append(all, c)
	}
	return all
}

// changes is what git status shows in the working tree at dir, untracked files listed one by one.
func (g Git) changes(ctx context.Context, dir string) ([]change, error) {
	out, err := g.out(ctx, dir, "status", "--porcelain", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	return parseStatus(out), nil
}

// tree reads the worktree at root: work is every change that is someone's work, copies the binding copies this module made there that
// nobody has touched. A binding file anywhere else, or a copy that was edited, is work.
func (g Git) tree(ctx context.Context, root string) (work []change, copies []bindingCopy, err error) {
	all, err := g.changes(ctx, root)
	if err != nil {
		return nil, nil, err
	}
	mine := g.readCopies(ctx, root)
	for _, c := range all {
		if i := slices.IndexFunc(mine, func(b bindingCopy) bool { return b.Path == c.path }); i >= 0 && c.xy == "??" {
			if text, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(c.path))); err == nil && sumOf(text) == mine[i].Sum {
				copies = append(copies, mine[i])
				continue
			}
		}
		work = append(work, c)
	}
	return work, copies, nil
}

// removeTree removes the worktree at root with a plain `git worktree remove`, never forced: git refuses a tree with changes and one
// with submodules, and its words are the error. The binding copies the module made (copies) are deleted first, for git refuses
// untracked files; they are put back when the removal fails.
func (g Git) removeTree(ctx context.Context, top, root string, copies []bindingCopy) error {
	type taken struct {
		path string
		text []byte
		mode fs.FileMode
	}
	var removed []taken
	restore := func() {
		for _, t := range removed {
			_ = os.WriteFile(t.path, t.text, t.mode)
		}
	}
	for _, c := range copies {
		path := filepath.Join(root, filepath.FromSlash(c.Path))
		info, err := os.Stat(path)
		if err != nil {
			restore()
			return err
		}
		text, err := os.ReadFile(path)
		if err != nil {
			restore()
			return err
		}
		if err := os.Remove(path); err != nil {
			restore()
			return err
		}
		removed = append(removed, taken{path, text, info.Mode().Perm()})
	}
	if _, err := g.out(ctx, top, "worktree", "remove", root); err != nil {
		restore()
		return err
	}
	return nil
}

// Undo takes back what an Ensure that made the worktree made, never by force: between that Ensure and this rollback another Pane
// on this host may have joined the worktree, and what it left there is not this start's to delete. A worktree that holds anything
// but this start's own binding copies stays, with the error saying so, and so does a branch that has commits its upstream lacks.
// (A shared folder that another host's Pane joined cannot be known from here.)
func (g Git) Undo(ctx context.Context, r Result) error {
	// A rollback runs after the start failed, perhaps because ctx ended.
	ctx = context.WithoutCancel(ctx)
	work, copies, err := g.tree(ctx, r.Path)
	if err != nil {
		return err
	}
	if len(work) > 0 {
		return fmt.Errorf("the worktree %s has changes that are not this start's (%s) and stays", r.Path, work[0])
	}
	if err := g.removeTree(ctx, r.Checkout, r.Path, copies); err != nil {
		return err
	}
	if !r.BranchMade {
		return nil
	}
	if _, err := g.out(ctx, r.Checkout, "branch", "-d", r.Branch); err != nil {
		var failed gitError
		if errors.As(err, &failed) && strings.Contains(failed.err.Stderr, "not fully merged") {
			return nil
		}
		return err
	}
	return nil
}

// locateWorktree finds the Issue worktree req names: the top of the Issue's checkout and the worktree.
func (g Git) locateWorktree(ctx context.Context, req Lookup) (top string, found worktreeOf, err error) {
	branch := req.branch()
	if branch == "" {
		return "", worktreeOf{}, ErrNoWorktree
	}
	top, err = g.out(ctx, req.Dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", worktreeOf{}, err
	}
	top = canonical(top)
	found, err = g.find(ctx, top, branch)
	if err != nil {
		return "", worktreeOf{}, err
	}
	if found.path == "" {
		return "", worktreeOf{}, ErrNoWorktree
	}
	return top, found, nil
}

// baseKey is the variable of a branch's configuration that records the checkout branch the Issue's branch was made from. A push with
// -u (or push.autoSetupRemote) replaces what the branch tracks with its own remote branch, which is not the branch the work merges into.
const baseKey = "ternkata-base"

func baseConfig(branch string) string { return "branch." + branch + "." + baseKey }

// baseOf is the checkout branch that branch was made from: the one recorded, else the one it tracks when that is a local branch
// (remote "."); never a remote branch. "" when neither is known.
func (g Git) baseOf(ctx context.Context, dir, branch string) string {
	if base, err := g.out(ctx, dir, "config", "--get", baseConfig(branch)); err == nil && base != "" {
		if _, err := g.out(ctx, dir, "show-ref", "--verify", "--quiet", "refs/heads/"+base); err == nil {
			return base
		}
	}
	if remote, err := g.out(ctx, dir, "config", "--get", "branch."+branch+".remote"); err != nil || remote != "." {
		return ""
	}
	up, err := g.out(ctx, dir, "rev-parse", "--abbrev-ref", "--symbolic-full-name", branch+"@{upstream}")
	if err != nil {
		return ""
	}
	return up
}

// track is the checkout branch that branch was made from, recorded. A branch that tracks nothing (one made by hand, or by another
// tool) is set to track upstream first, so it is merged into the branch the checkout had checked out when the Issue's worktree was
// made, and a checkout that has another branch out since is noticed. A branch that tracks a remote branch keeps that tracking: only
// the record is made.
func (g Git) track(ctx context.Context, top, branch, upstream string) (string, error) {
	base := g.baseOf(ctx, top, branch)
	if base == "" {
		base = upstream
		if _, err := g.out(ctx, top, "config", "--get", "branch."+branch+".remote"); err != nil {
			if err := g.writeConfig(ctx, top, "branch", "--set-upstream-to="+upstream, branch); err != nil {
				return "", err
			}
		}
	}
	if recorded, _ := g.out(ctx, top, "config", "--get", baseConfig(branch)); recorded != base {
		if err := g.writeConfig(ctx, top, "config", baseConfig(branch), base); err != nil {
			return "", err
		}
	}
	return base, nil
}

// writeConfig runs a git command that writes the repository's configuration, again for a moment while another start's write holds the
// config lock: starts that race on a folder that hosts share make the same write.
func (g Git) writeConfig(ctx context.Context, dir string, args ...string) error {
	var err error
	for range 20 {
		if _, err = g.out(ctx, dir, args...); err == nil || !strings.Contains(err.Error(), "could not lock config file") {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(25 * time.Millisecond):
		}
	}
	return err
}

// upstreamOf is the branch the Issue's branch is compared with: the checkout branch it was made from (baseOf), else the one the
// Issue's checkout has checked out; "" when neither is known.
func (g Git) upstreamOf(ctx context.Context, top, branch string) string {
	if up := g.baseOf(ctx, top, branch); up != "" {
		return up
	}
	if up, err := g.out(ctx, top, "symbolic-ref", "--short", "-q", "HEAD"); err == nil {
		return up
	}
	return ""
}

// aheadOf is how many commits ref has that upstream lacks, counted in the worktree at dir.
func (g Git) aheadOf(ctx context.Context, dir, upstream, ref string) (int, error) {
	count, err := g.out(ctx, dir, "rev-list", "--count", upstream+".."+ref)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(count)
	if err != nil {
		return 0, fmt.Errorf("git rev-list --count: %w", err)
	}
	return n, nil
}

func (g Git) Status(ctx context.Context, req Lookup) (Status, bool, error) {
	top, found, err := g.locateWorktree(ctx, req)
	if errors.Is(err, ErrNoWorktree) {
		return Status{}, false, nil
	}
	if err != nil {
		return Status{}, false, err
	}
	branch, path := req.branch(), found.path
	status := Status{Backend: BackendGit, Path: path, Branch: branch, State: found.state, Upstream: g.upstreamOf(ctx, top, branch)}
	work, _, err := g.tree(ctx, path)
	if err != nil {
		return Status{}, false, err
	}
	status.Uncommitted = len(work) > 0
	if status.Upstream == "" {
		return status, true, nil
	}
	// Commits made on a detached HEAD are on no branch: they are counted from HEAD, not from the branch's old tip.
	ref := branch
	if found.state == "detached" {
		ref = "HEAD"
	}
	if status.Ahead, err = g.aheadOf(ctx, path, status.Upstream, ref); err != nil {
		return Status{}, false, err
	}
	// A rebase in progress is work not finished, whatever the branch's old tip says.
	status.Merged = status.Ahead == 0 && found.state != "rebasing"
	return status, true, nil
}

func (g Git) Remove(ctx context.Context, req Lookup) (Removed, error) {
	top, found, err := g.locateWorktree(ctx, req)
	if err != nil {
		return Removed{}, err
	}
	if found.state == "rebasing" {
		return Removed{}, errors.New("a rebase is in progress in the worktree")
	}
	path := found.path
	if found.state == "detached" {
		// The commits of a detached HEAD are kept by no branch and go with the worktree's reflog.
		up := g.upstreamOf(ctx, top, req.branch())
		if up == "" {
			return Removed{}, errors.New("the worktree is on a detached HEAD and there is no branch to tell whether its commits are merged")
		}
		ahead, err := g.aheadOf(ctx, path, up, "HEAD")
		if err != nil {
			return Removed{}, err
		}
		if ahead > 0 {
			return Removed{}, fmt.Errorf("the worktree is on a detached HEAD with %d commits that %s lacks", ahead, up)
		}
	}
	work, copies, err := g.tree(ctx, path)
	if err != nil {
		return Removed{}, err
	}
	if len(work) > 0 {
		// Git's own refusal says what is in the way.
		copies = nil
	}
	if err := g.removeTree(ctx, top, path, copies); err != nil {
		return Removed{}, err
	}
	removed := Removed{Branch: req.branch()}
	if _, err := g.out(ctx, top, "branch", "-d", removed.Branch); err != nil {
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
// A worktree on a detached HEAD is never removed this way: nothing keeps its commits.
func (g Git) RemoveIfDone(ctx context.Context, req Lookup) (bool, error) {
	if req.branch() == "" {
		return false, nil
	}
	root, err := g.out(ctx, req.Dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return false, err
	}
	primary, err := g.primary(ctx, canonical(root))
	if err != nil {
		return false, err
	}
	req.Dir = primary
	status, found, err := g.Status(ctx, req)
	if err != nil || !found || status.Uncommitted || !status.Merged || status.State == "detached" {
		return false, err
	}
	if _, err := g.Remove(ctx, req); err != nil {
		return false, err
	}
	return true, nil
}
