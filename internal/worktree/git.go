package worktree

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	gitcmd "go.kenn.io/kit/git/cmd"
	"go.kenn.io/kit/pathresolve"

	"github.com/Dangerboi/tern-kata/internal/atomicfile"
)

// gitTimeout bounds every git call but the ones that touch every file of a worktree (treeTimeout).
const gitTimeout = 30 * time.Second

// treeTimeout bounds the git calls that touch every file of a worktree: `worktree add` (a large repository, a smudge filter (LFS) or
// a slow hook takes far longer than any other call), the removals that delete the tree, and the status read that walks it. One
// stopped half way leaves a half-made or half-deleted worktree that the next start joins.
var treeTimeout = 10 * time.Minute

// AddTimeout is the longest one worktree make may take: callers that wait for a make size their wait from it.
func AddTimeout() time.Duration { return treeTimeout }

// holdMargin is the time a hold allows for the short git calls (each bounded by gitTimeout) of a make with its rollback, or of a
// removal, besides its calls that touch every file of the worktree. It is a fixed, generous allowance, not a count of the calls: a
// measured run made 25 of them, a start's own lookups, the scan for a worktree of another repository and the configuration write's
// retries add more, and a call added later must not be able to push a hold past what a waiter for the lock waits.
const holdMargin = 60 * gitTimeout

// HoldTimeout is the longest a start that makes a git worktree and rolls it back, or a removal, may hold the Issue worktree's lock:
// the add, the status read that tells whether the rollback may go on, and the removal each take up to treeTimeout, and the short calls
// around them up to holdMargin together. Callers that wait for the lock size their wait from it.
func HoldTimeout() time.Duration { return 3*treeTimeout + holdMargin }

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
	// gitDir, when set, is a git directory (a bare repository's, or a common directory) that commands run in it address with
	// --git-dir, for git refuses to find a bare repository from the working directory under safe.bareRepository=explicit.
	gitDir string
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
	if real, err := pathresolve.EvalSymlinks(path); err == nil {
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

// reason is the lines of git's stderr that say what failed (`fatal:` and `error:`), without the progress lines before them; all of it
// when no line does.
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
	return g.run(ctx, gitTimeout, dir, args...)
}

// run is out under its own deadline, which the error names when it is the deadline that stopped git.
func (g Git) run(ctx context.Context, timeout time.Duration, dir string, args ...string) (string, error) {
	return g.runWith(ctx, timeout, dir, nil, args...)
}

// runWith is run with stdin for git to read: a list of revisions that may be long goes there, never in the arguments, whose length a
// platform limits.
func (g Git) runWith(ctx context.Context, timeout time.Duration, dir string, stdin io.Reader, args ...string) (string, error) {
	cmd := args
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if g.gitDir != "" && samePath(dir, g.gitDir) {
		args = append([]string{"--git-dir=" + g.gitDir}, args...)
	}
	out, _, err := g.runner.Run(tctx, dir, stdin, args...)
	if err != nil {
		shown := error(err)
		if failed, ok := errors.AsType[*gitcmd.GitError](err); ok {
			shown = gitError{failed}
		}
		if ctx.Err() == nil && errors.Is(tctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("git %s did not finish within %s: %w", strings.Join(cmd[:min(len(cmd), 2)], " "), timeout, shown)
		}
		return "", shown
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
	if g.gitDir != "" && samePath(gitRoot, g.gitDir) {
		return filepath.Dir(g.gitDir), nil
	}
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

// Find is the Issue worktree on this host: the worktree in the folder a start makes for the Issue's branch, or one whose own git folder
// carries the branch's marker, that has the branch checked out. It changes nothing; false when the Issue has no branch (no work.branch
// and nothing to derive one from), the folder is not in a git repository with a branch, or this host has no such worktree.
func (g Git) Find(ctx context.Context, req Request) (Result, bool) {
	branch := req.branch()
	if branch == "" {
		return Result{}, false
	}
	top, prefix, current, err := g.locate(ctx, req.Dir)
	if err != nil {
		return Result{}, false
	}
	primary, folder, err := g.issueFolder(ctx, top, branch, req.Placement)
	if err != nil {
		return Result{}, false
	}
	found, err := g.find(ctx, top, branch, folder, "")
	if err != nil {
		return Result{}, false
	}
	checkout, startDir := top, filepath.Join(found.path, filepath.FromSlash(prefix))
	if found.path == "" {
		// The Issue may have moved to a Project on another repository: its worktree is still in that repository's list.
		other, ok := g.strayWorktree(ctx, primary, branch, req.WorktreeDir, req.IssueUID)
		if !ok {
			return Result{}, false
		}
		g, found, checkout = other.git, other.found, other.primary
		// Only the other repository's own branch is an upstream there: this repository's names a branch it may not have.
		current = g.currentBranch(ctx, other.top)
		startDir = g.strayStartDir(ctx, found.path, prefix, req.Project)
	}
	// A worktree with no recorded base (a person's own, or a base branch that is gone) is merged into the branch a start would have made it
	// from. That is empty when the checkout has no branch out (a detached primary, or a stray worktree's repository): Upstream is "" then.
	// Status and Remove keep reading no base as not merged.
	return Result{Backend: BackendGit, Branch: branch, Upstream: cmp.Or(g.baseOf(ctx, checkout, branch), current), Checkout: checkout,
		Path: found.path, StartDir: startDir}, true
}

func (g Git) Ensure(ctx context.Context, req Request) (Result, error) {
	top, prefix, upstream, err := g.locate(ctx, req.Dir)
	if err != nil {
		return Result{}, err
	}
	result, err := g.openStart(ctx, BackendGit, req, top, prefix, upstream)
	if err != nil {
		return Result{}, err
	}
	branch := result.Branch
	primary, path, err := g.issueFolder(ctx, top, branch, req.Placement)
	if err != nil {
		return Result{}, CheckoutError{err}
	}
	found, err := g.find(ctx, top, branch, path, "")
	if err != nil {
		return Result{}, err
	}
	if found.path == "" {
		// An Issue moved to a Project on another repository keeps the worktree it had: a Shift start uses it, never a second one.
		if other, ok := g.strayWorktree(ctx, primary, branch, req.WorktreeDir, req.IssueUID); ok {
			return g.joinStray(ctx, result, other, req.IssueUID, req.Project)
		}
	}
	if found.path != "" {
		if result.Upstream, err = g.track(ctx, top, branch, upstream); err != nil {
			return Result{}, err
		}
		if err := g.markWorktree(ctx, found.path, branch, req.IssueUID); err != nil {
			return Result{}, err
		}
		return result.at(found.path), nil
	}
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
	// A rollback runs after the start failed, perhaps because ctx ended, and what it decides on is read the same way.
	rollback := context.WithoutCancel(ctx)
	// A worktree git lists at path whose folder is there was not this start's. One whose folder is gone (prunable) is not there: `add -f`
	// takes it over. A list that cannot be read counts as there, for nothing is forced when unsure.
	before, listErr := g.live(rollback, top, path)
	before = before || listErr != nil
	if _, err := g.run(ctx, treeTimeout, top, args...); err != nil {
		// Starts on this host take turns under the worktree lock, so nobody races this one: a worktree at this start's own path that was
		// not there before the add is the add's (a hook exited non-zero, or the deadline killed it and left it locked as initializing).
		// It goes by force and git's words are the refusal; so does a branch the add made and left, once the base has all its commits.
		// Whatever else is at the path was there before this start.
		if now, _ := g.live(rollback, top, path); !before && now {
			if discardErr := g.discard(rollback, top, path, branch, upstream, existing != nil); discardErr != nil {
				err = fmt.Errorf("%w (and the worktree %s it made could not be removed: %w)", err, path, discardErr)
			}
		} else if existing != nil {
			if _, dropErr := g.dropBranch(rollback, top, branch, upstream); dropErr != nil {
				err = fmt.Errorf("%w (and the branch %s it made could not be removed: %w)", err, branch, dropErr)
			}
		}
		return Result{}, err
	}
	result.BranchRemade = result.BranchMade && req.WorkBranch != ""
	made := result.at(canonical(path))
	// The binding copies are recorded first: a rollback below treats a file it has no record of as someone's work and keeps the worktree.
	if err := g.copyBindingFiles(ctx, req.Dir, made.Path, made.StartDir); err != nil {
		return Result{}, errors.Join(err, g.Undo(ctx, made))
	}
	// `worktree add path branch` sets no upstream, and the checkout branch the Issue's branch was made from is recorded either way. A
	// failed record leaves made.Upstream at upstream, the branch the add made the new branch from, which the rollback compares with.
	base, trackErr := g.track(ctx, top, branch, upstream)
	if trackErr == nil {
		made.Upstream = base
		trackErr = g.markWorktree(ctx, made.Path, branch, req.IssueUID)
	}
	if trackErr != nil {
		return Result{}, errors.Join(trackErr, g.Undo(ctx, made))
	}
	result.Upstream = made.Upstream
	return made, nil
}

// openStart is the opening both backends' Ensure share, once locate has found the checkout at top: it refuses a branch name git would
// not take, and begins the Result of a start of kind on the branch the Issue works on.
func (g Git) openStart(ctx context.Context, kind Kind, req Request, top, prefix, upstream string) (*started, error) {
	branch := req.startBranch()
	if _, err := g.out(ctx, top, "check-ref-format", "--branch", branch); err != nil {
		return nil, err
	}
	return &started{Result{Backend: kind, Branch: branch, Upstream: upstream, Checkout: top}, prefix}, nil
}

// issueFolder is the primary checkout of the repository at top and the folder a start makes the Issue worktree of branch in.
func (g Git) issueFolder(ctx context.Context, top, branch string, place Placement) (primary, folder string, err error) {
	if primary, err = g.primary(ctx, top); err != nil {
		return "", "", err
	}
	return primary, place.folder(primary, branch), nil
}

// sharedFolderName is the folder of a primary checkout inside the worktree folder that Projects share: its name and a short hash of its
// path, so two repositories with one folder name do not share a folder.
func sharedFolderName(primary string) string {
	sum := sha256.Sum256([]byte(canonical(primary)))
	return filepath.Base(primary) + "-" + hex.EncodeToString(sum[:4])
}

// live says git lists a worktree at path whose folder is there; a prunable one (its folder is gone) is not.
func (g Git) live(ctx context.Context, top, path string) (bool, error) {
	list, err := g.listWorktrees(ctx, top)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(list, func(w listed) bool { return !w.prunable && samePath(w.root, path) }), nil
}

// discard takes away the worktree at path that a failed `git worktree add` left, by force, and the branch the add made (branchMade) when
// base has all its commits. Only a start that made the worktree itself calls it: it sits at this start's own path and, under the
// worktree lock, nobody on this host can have joined it, which is why it is the one removal that forces. A rollback runs after the
// start failed, perhaps because ctx ended.
func (g Git) discard(ctx context.Context, top, path, branch, base string, branchMade bool) error {
	ctx = context.WithoutCancel(ctx)
	// A worktree that a killed `add` left is locked as initializing.
	_, _ = g.out(ctx, top, "worktree", "unlock", path)
	if _, err := g.run(ctx, treeTimeout, top, "worktree", "remove", "-f", "-f", path); err != nil {
		return err
	}
	if !branchMade {
		return nil
	}
	_, err := g.dropBranch(ctx, top, branch, base)
	return err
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

// listed is one entry of `git worktree list --porcelain`: the worktree's folder, the branch it has checked out ("" when detached), and
// whether git says it is detached or prunable (its folder is gone).
type listed struct {
	root, branch       string
	detached, prunable bool
}

func (g Git) listWorktrees(ctx context.Context, top string) ([]listed, error) {
	out, err := g.out(ctx, top, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var all []listed
	for entry := range strings.SplitSeq(out, "\n\n") {
		var w listed
		for line := range strings.SplitSeq(entry, "\n") {
			line = strings.TrimRight(line, "\r")
			if rest, ok := strings.CutPrefix(line, "worktree "); ok {
				w.root = rest
			}
			if rest, ok := strings.CutPrefix(line, "branch refs/heads/"); ok {
				w.branch = rest
			}
			if line == "prunable" || strings.HasPrefix(line, "prunable ") {
				w.prunable = true
			}
			if line == "detached" {
				w.detached = true
			}
		}
		if w.root != "" {
			all = append(all, w)
		}
	}
	return all, nil
}

// worktreeFolder is the folder a start makes the worktree of branch in, for the primary checkout: in agent.toml's worktree_dir (shared
// says it is the top-level one, with a folder of the primary's name inside it), else beside the primary checkout.
func worktreeFolder(primary, branch, dir string, shared bool) string {
	folders := dir
	switch {
	case dir == "":
		folders = filepath.Join(filepath.Dir(primary), filepath.Base(primary)+"-worktrees")
	case shared:
		// Projects that share the folder must not share a name for two Issues that have the same short id and title, nor two
		// repositories whose folders have the same name: each gets a folder of its name and a short hash of its path.
		folders = filepath.Join(dir, sharedFolderName(primary))
	}
	return filepath.Join(folders, strings.ReplaceAll(branch, "/", "-"))
}

// find is the Issue worktree of the repository at top: the worktree that has branch checked out, or a rebase of it in progress, or
// (detached) is in derived. Only a worktree in derived (where a start makes it under the current settings) or one whose own git folder
// carries the marker of branch (an earlier start made it, perhaps under other settings) is the Issue's; any other is a person's own,
// whatever it has checked out. only, when set, names the one folder the worktree must be in. A worktree whose folder a person deleted
// is not one (git lists it as prunable).
func (g Git) find(ctx context.Context, top, branch, derived, only string) (worktreeOf, error) {
	list, err := g.listWorktrees(ctx, top)
	if err != nil {
		return worktreeOf{}, err
	}
	var found worktreeOf
	for _, w := range list {
		root := canonical(w.root)
		belongsToIssue := func() bool {
			return (only == "" || samePath(only, root)) && (samePath(derived, root) || g.marked(ctx, root, branch))
		}
		state := ""
		switch {
		case w.branch == branch:
		case w.branch == "" && w.detached && !w.prunable && root != top && belongsToIssue():
			switch g.rebaseBranch(ctx, root) {
			case branch:
				state = "rebasing"
			case "":
				state = "detached"
			default:
				continue
			}
		default:
			continue
		}
		if w.prunable {
			found.stale = true
			continue
		}
		if root == top {
			return worktreeOf{}, fmt.Errorf("branch %s is checked out in the Issue's own checkout, %s", branch, top)
		}
		if !belongsToIssue() {
			continue
		}
		found.path, found.state = root, state
		return found, nil
	}
	return found, nil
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

// adminFile is the path of the file name in the worktree's own git folder at root, which git deletes with the worktree.
func (g Git) adminFile(ctx context.Context, root, name string) (string, error) {
	file, err := g.out(ctx, root, "rev-parse", "--path-format=absolute", "--git-path", name)
	if err != nil {
		return "", err
	}
	return filepath.FromSlash(file), nil
}

func (g Git) copiesFile(ctx context.Context, root string) (string, error) {
	return g.adminFile(ctx, root, bindingCopiesName)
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

// recordFile records the file at path, in the worktree at root, with the bytes text it holds, as a binding copy.
func (g Git) recordFile(ctx context.Context, root, path string, text []byte) error {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	return g.recordCopy(ctx, root, bindingCopy{Path: filepath.ToSlash(rel), Sum: sumOf(text)})
}

// copyBindingFiles copies the kata binding files of dir to the same place in the worktree at start (root is its top), each only when
// git does not track it (a tracked one is in the worktree already) and the worktree has none. A file already there is left alone; when
// its bytes are the binding file's (a git hook copied it) it is a binding copy like the Pane's own, whoever made it, and any other
// content is work. Each copy is recorded, for it is the only kind of untracked file a removal deletes itself.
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
		text, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if info, err := os.Lstat(dst); err == nil {
			if have, readErr := os.ReadFile(dst); info.Mode().IsRegular() && readErr == nil && bytes.Equal(have, text) {
				if err := g.recordFile(ctx, root, dst, text); err != nil {
					return err
				}
			}
			continue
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
		if err := g.recordFile(ctx, root, dst, text); err != nil {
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
	out, err := g.run(ctx, treeTimeout, dir, "status", "--porcelain", "-z", "--untracked-files=all")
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
	recorded := g.readCopies(ctx, root)
	for _, c := range all {
		if i := slices.IndexFunc(recorded, func(b bindingCopy) bool { return b.Path == c.path }); i >= 0 && c.xy == "??" {
			if text, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(c.path))); err == nil && sumOf(text) == recorded[i].Sum {
				copies = append(copies, recorded[i])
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
	if _, err := g.run(ctx, treeTimeout, top, "worktree", "remove", root); err != nil {
		restore()
		return err
	}
	return nil
}

// Undo takes back what an Ensure that made the worktree made: a tree with changes is never forced, so the worktree goes only when it
// holds nothing but this start's own binding copies (a git hook may have left files), and the branch a start made goes with
// `git branch -D`, only when the recorded base has all its commits. It acts on the worktree this start made and no other (removable).
func (g Git) Undo(ctx context.Context, r Result) error {
	// A rollback runs after the start failed, perhaps because ctx ended.
	ctx = context.WithoutCancel(ctx)
	if err := g.removable(ctx, r.Checkout, Lookup{Dir: r.Checkout, Path: r.Path}, r.Path); err != nil {
		return err
	}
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
	_, err = g.dropBranch(ctx, r.Checkout, r.Branch, r.Upstream)
	return err
}

// removable is the check before every removal: path is neither the primary checkout nor a folder that holds the checkout the Lookup
// names (req.Dir, the Issue's checkout or the Binding's folder in it), and when the caller recorded the worktree's folder (req.Path)
// it is that one. A person who switched their own linked worktree to the Issue's branch has the branch checked out in a worktree that
// is not the Issue's.
func (g Git) removable(ctx context.Context, top string, req Lookup, path string) error {
	primary, err := g.primary(ctx, top)
	if err != nil {
		return err
	}
	switch {
	case samePath(path, primary):
		return fmt.Errorf("%s is the primary checkout, not the Issue's worktree", path)
	case within(path, req.Dir):
		return fmt.Errorf("%s holds the checkout %s, not the Issue's worktree", path, req.Dir)
	case req.Path != "" && !samePath(path, req.Path):
		return fmt.Errorf("%s is not the worktree recorded for the Issue (%s)", path, req.Path)
	}
	return nil
}

// dropBranch deletes branch when base has all its commits, with -D: the Pane has itself established that it is merged, which git's own
// check (against the branch's remote, after a push with -u) cannot say. A branch with commits base lacks, and one with no base to
// compare with, is kept (kept). A branch that is not there is nothing to drop.
func (g Git) dropBranch(ctx context.Context, top, branch, base string) (kept bool, err error) {
	if _, err := g.out(ctx, top, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); gitcmd.IsExitCode(err, 1) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if base == "" {
		return true, nil
	}
	ahead, err := g.aheadOf(ctx, top, base, branch)
	if err != nil || ahead > 0 {
		return ahead > 0, err
	}
	_, err = g.out(ctx, top, "branch", "-D", branch)
	return false, err
}

// repoTop is the folder git runs repository-wide commands in for dir: the top of its work tree, or dir itself where it is inside a git
// directory (a bare repository, which has no work tree).
func (g Git) repoTop(ctx context.Context, dir string) (string, error) {
	if g.gitDir != "" && samePath(dir, g.gitDir) {
		return canonical(dir), nil
	}
	top, err := g.out(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		if inside, insideErr := g.out(ctx, dir, "rev-parse", "--is-inside-git-dir"); insideErr == nil && inside == "true" {
			return canonical(dir), nil
		}
		return "", err
	}
	return canonical(top), nil
}

// located is the Issue worktree a Lookup names, with the Git that addresses its repository (another from the Issue's checkout's when
// the Issue moved to a Project on another repository), the top of that repository (its git directory when git addresses it with
// --git-dir) and, for a worktree of another repository, that repository's primary checkout.
type located struct {
	git     Git
	req     Lookup
	top     string
	found   worktreeOf
	primary string
}

// locateWorktree finds the Issue worktree req names: the top of the Issue's checkout and the worktree. It is the one in req.Path, else
// the one in the folder a start makes for the branch or that carries the branch's marker (find); never another worktree that has
// the branch checked out. A worktree the checkout's repository does not list is looked for in the repositories beside it
// (strayWorktree).
func (g Git) locateWorktree(ctx context.Context, req Lookup) (located, error) {
	branch := req.branch()
	if branch == "" {
		return located{}, ErrNoWorktree
	}
	top, err := g.repoTop(ctx, req.Dir)
	if err != nil {
		return located{}, err
	}
	primary, folder, err := g.issueFolder(ctx, top, branch, req.Placement)
	if err != nil {
		return located{}, err
	}
	found, err := g.find(ctx, top, branch, folder, req.Path)
	if err != nil {
		return located{}, err
	}
	if found.path != "" {
		return located{git: g, req: req, top: top, found: found}, nil
	}
	if other, ok := g.strayWorktree(ctx, primary, branch, req.WorktreeDir, req.IssueUID); ok && (req.Path == "" || samePath(req.Path, other.found.path)) {
		other.req = req
		other.req.Dir = other.top
		return other, nil
	}
	return located{}, ErrNoWorktree
}

// strayWorktree finds the worktree a Shift start of another Project, on another repository, made for the Issue's branch: the Issue
// moved here and its worktree stays in the repository that made it, whose list this one's does not hold. Only a linked worktree whose
// own git folder carries the marker of branch and of the Issue (issueUID) is taken: a worktree of a person's own never is, nor is one
// of another Issue that has the same branch name in another repository, nor one an older start marked with the branch alone (which
// says nothing of the Issue; only the Issue's own repository takes those). It looks where a start puts a worktree
// without a Project's own worktree_dir: in a `<repository>-worktrees` folder beside primary, and, when worktreeDir is set, in the
// folders of the repositories that share it (and directly in it). A worktree that a Project's own other folder holds stays unfound.
func (g Git) strayWorktree(ctx context.Context, primary, branch, worktreeDir, issueUID string) (located, bool) {
	if issueUID == "" {
		return located{}, false
	}
	name := strings.ReplaceAll(branch, "/", "-")
	var candidates []string
	collect := func(parent string, keep func(string) bool) {
		entries, err := os.ReadDir(parent)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() && keep(e.Name()) {
				candidates = append(candidates, filepath.Join(parent, e.Name(), name))
			}
		}
	}
	collect(filepath.Dir(primary), func(n string) bool { return strings.HasSuffix(n, "-worktrees") })
	if worktreeDir != "" {
		collect(worktreeDir, func(string) bool { return true })
		candidates = append(candidates, filepath.Join(worktreeDir, name))
	}
	for _, path := range candidates {
		if info, err := os.Lstat(filepath.Join(path, ".git")); err != nil || info.IsDir() || !g.markedFor(ctx, path, branch, issueUID) {
			continue
		}
		common, err := g.out(ctx, path, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			continue
		}
		other := g
		other.gitDir = canonical(filepath.FromSlash(common))
		top, err := other.repoTop(ctx, other.gitDir)
		if err != nil {
			continue
		}
		otherPrimary, err := other.primary(ctx, top)
		if err != nil || samePath(otherPrimary, primary) {
			continue
		}
		if found, err := other.find(ctx, top, branch, path, ""); err == nil && found.path != "" {
			return located{git: other, top: top, found: found, primary: otherPrimary}, true
		}
	}
	return located{}, false
}

// baseKey is the variable of a branch's configuration that records the checkout branch the Issue's branch was made from. A push with
// -u (or push.autoSetupRemote) replaces what the branch tracks with its own remote branch, which is not the branch the work merges into.
const baseKey = "ternkata-base"

func baseConfig(branch string) string { return "branch." + branch + "." + baseKey }

// branchMarkerName is the file, in the worktree's own git folder, that names the Issue branch the worktree is the Issue's for, and the
// Issue's uid on a second line (a marker an older start wrote has the branch alone). A Shift start that makes or reuses the worktree
// writes it; a plain start that finds the worktree writes nothing. Git deletes that folder with `git worktree remove` and
// `git worktree prune`, so the marker cannot outlive the worktree: a worktree a person later makes in the same folder has a folder of
// its own, and `git branch -c` copies no file.
const branchMarkerName = "ternkata-branch"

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

// markWorktree marks path, the Issue's git worktree of branch, in the worktree's own git folder (branchMarkerName) with the Issue's uid
// (issueUID, "" when the caller has none), unless it carries that marker already; a marker an older start wrote, with the branch alone,
// gains the uid. The file is written whole under a temporary name and renamed, so a reader sees the old marker or the new one, never a
// part of it.
func (g Git) markWorktree(ctx context.Context, path, branch, issueUID string) error {
	if marked, uid := g.readMarker(ctx, path); marked == branch && (issueUID == "" || uid == issueUID) {
		return nil
	}
	file, err := g.adminFile(ctx, path, branchMarkerName)
	if err != nil {
		return err
	}
	text := branch + "\n"
	if issueUID != "" {
		text += issueUID + "\n"
	}
	return atomicfile.Write(file, []byte(text), atomicfile.Options{Mode: 0o600})
}

// readMarker is the branch and the Issue's uid the worktree at root is marked with; the branch is "" when it has no marker, the uid
// when the marker has the branch alone.
func (g Git) readMarker(ctx context.Context, root string) (branch, issueUID string) {
	file, err := g.adminFile(ctx, root, branchMarkerName)
	if err != nil {
		return "", ""
	}
	text, err := os.ReadFile(file)
	if err != nil {
		return "", ""
	}
	fields := strings.Fields(string(text))
	if len(fields) == 0 {
		return "", ""
	}
	branch = fields[0]
	if len(fields) > 1 {
		issueUID = fields[1]
	}
	return branch, issueUID
}

// marked says the worktree at root carries the marker of branch: a start made or reused it as the Issue's. Any Issue's: a branch name
// is one Issue's within one repository, so this is for the repository's own worktrees (find).
func (g Git) marked(ctx context.Context, root, branch string) bool {
	marked, _ := g.readMarker(ctx, root)
	return marked == branch
}

// markedFor says the worktree at root carries the marker of branch and of the Issue issueUID: the one test for a worktree of another
// repository (strayWorktree), where a branch name alone says nothing of whose it is.
func (g Git) markedFor(ctx context.Context, root, branch, issueUID string) bool {
	marked, uid := g.readMarker(ctx, root)
	return issueUID != "" && marked == branch && uid == issueUID
}

// currentBranch is the branch the checkout at top has checked out, "" when it has none (a detached HEAD) or git cannot say.
func (g Git) currentBranch(ctx context.Context, top string) string {
	branch, err := g.out(ctx, top, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		return ""
	}
	return branch
}

// strayStartDir is the folder an agent starts in for the worktree at path of another repository, where kata must find the Binding: the
// folder of the binding copy the start that made it recorded (the Binding's folder there); else this repository's own Binding folder
// (prefix, with its trailing slash) when the worktree has it and its binding names the Issue's Project (any, when the Issue names no
// Project); else the folder of a tracked `.kata.toml` that names the Issue's Project; else the worktree's root.
func (g Git) strayStartDir(ctx context.Context, path, prefix, project string) string {
	isDir := func(dir string) bool {
		info, err := os.Stat(dir)
		return err == nil && info.IsDir()
	}
	for _, c := range g.readCopies(ctx, path) {
		if dir := filepath.Dir(filepath.Join(path, filepath.FromSlash(c.Path))); isDir(dir) {
			return dir
		}
	}
	if dir := filepath.Join(path, filepath.FromSlash(prefix)); prefix != "" && isDir(dir) &&
		(project == "" || bindingProject(filepath.Join(dir, ".kata.toml")) == project) {
		return dir
	}
	if project != "" {
		files, err := g.out(ctx, path, "ls-files", "-z", "--", ":(glob)**/.kata.toml")
		for file := range strings.SplitSeq(files, "\x00") {
			if file != "" && err == nil && bindingProject(filepath.Join(path, filepath.FromSlash(file))) == project {
				return filepath.Dir(filepath.Join(path, filepath.FromSlash(file)))
			}
		}
	}
	return path
}

// bindingProject is the Project the `.kata.toml` at file names, "" when it names none, has a version other than 1, or cannot be read.
// It is the rule of readBinding in internal/data (name, else the last part of identity; version 1 only), which this package cannot
// import.
func bindingProject(file string) string {
	var cfg struct {
		Version int
		Project struct{ Name, Identity string }
	}
	if _, err := toml.DecodeFile(file, &cfg); err != nil || cfg.Version != 1 {
		return ""
	}
	if name := strings.TrimSpace(cfg.Project.Name); name != "" {
		return name
	}
	identity := strings.TrimSpace(cfg.Project.Identity)
	return identity[strings.LastIndexAny(identity, "/:")+1:]
}

// joinStray is Ensure for an Issue whose worktree is another repository's (strayWorktree): the start uses it as it is, recording the
// base it has none of (the branch that repository's own checkout has out) and the marker with the Issue's uid. When that checkout has
// no branch out and no base is recorded, the Issue has no upstream there: this repository's branch is never taken for it.
func (g Git) joinStray(ctx context.Context, result *started, other located, issueUID, project string) (Result, error) {
	og, branch := other.git, result.Branch
	result.Upstream = ""
	own := og.currentBranch(ctx, other.top)
	if og.baseOf(ctx, other.top, branch) != "" || own != "" {
		base, err := og.track(ctx, other.top, branch, own)
		if err != nil {
			return Result{}, err
		}
		result.Upstream = base
	}
	if err := og.markWorktree(ctx, other.found.path, branch, issueUID); err != nil {
		return Result{}, err
	}
	result.Checkout = other.primary
	result.Path, result.StartDir = other.found.path, og.strayStartDir(ctx, other.found.path, result.prefix, project)
	return result.Result, nil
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

// aheadOf is how many commits refs have, together, that upstream lacks, counted in the worktree at dir. A commit on two refs counts once.
func (g Git) aheadOf(ctx context.Context, dir, upstream string, refs ...string) (int, error) {
	return g.countRevs(ctx, dir, nil, append(refs, "^"+upstream)...)
}

// revCall runs the git command args, which takes revisions, with revs after them and `--` after those, so a file in the worktree that
// is named like a branch is never what git takes a name for. Every call that takes revisions goes through it.
func (g Git) revCall(ctx context.Context, dir string, stdin io.Reader, args []string, revs ...string) (string, error) {
	return g.runWith(ctx, gitTimeout, dir, stdin, append(append(slices.Clone(args), revs...), "--")...)
}

// countRevs is how many commits `git rev-list` reaches from revs and from the revisions on stdin (one per line, when stdin is set).
func (g Git) countRevs(ctx context.Context, dir string, stdin io.Reader, revs ...string) (int, error) {
	args := []string{"rev-list", "--count"}
	if stdin != nil {
		args = append(args, "--stdin")
	}
	count, err := g.revCall(ctx, dir, stdin, args, revs...)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(count)
	if err != nil {
		return 0, fmt.Errorf("git rev-list --count: %w", err)
	}
	return n, nil
}

// branchExists says refs/heads/branch exists in the repository of the worktree at dir.
func (g Git) branchExists(ctx context.Context, dir, branch string) (bool, error) {
	_, err := g.out(ctx, dir, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	if gitcmd.IsExitCode(err, 1) {
		return false, nil
	}
	return err == nil, err
}

func (g Git) Status(ctx context.Context, req Lookup) (Status, bool, error) {
	at, err := g.locateWorktree(ctx, req)
	if errors.Is(err, ErrNoWorktree) {
		return Status{}, false, nil
	}
	if err != nil {
		return Status{}, false, err
	}
	g, top, found := at.git, at.top, at.found
	branch, path := req.branch(), found.path
	status := Status{Backend: BackendGit, Path: path, Branch: branch, State: found.state, Upstream: g.baseOf(ctx, top, branch)}
	work, _, err := g.tree(ctx, path)
	if err != nil {
		return Status{}, false, err
	}
	status.Uncommitted = len(work) > 0
	if status.Upstream == "" {
		return status, true, nil
	}
	// Commits made on a detached HEAD are on no branch, and the branch keeps the commits it had before HEAD left it: both count, and the
	// first the way a removal counts them (detachedAhead). A branch that is gone (deleted since HEAD left it) keeps none.
	var refs []string
	if exists, err := g.branchExists(ctx, path, branch); err != nil {
		return Status{}, false, err
	} else if exists {
		refs = append(refs, branch)
	}
	if found.state == "detached" {
		if status.Ahead, err = g.detachedAhead(ctx, path, status.Upstream, branch); err != nil {
			return Status{}, false, err
		}
	} else if len(refs) == 0 {
		refs = append(refs, "HEAD")
	}
	if len(refs) > 0 {
		n, err := g.aheadOf(ctx, path, status.Upstream, refs...)
		if err != nil {
			return Status{}, false, err
		}
		status.Ahead += n
	}
	// A rebase in progress is work not finished, whatever the branch's old tip says.
	status.Merged = status.Ahead == 0 && found.state != "rebasing"
	return status, true, nil
}

// detachedAhead is how many commits the worktree at path holds that only the worktree keeps and whose change neither base nor branch
// has. The judged commits are every commit `rev-list` reaches from HEAD and from the worktree's own HEAD reflog (a linked worktree's
// reflog covers only its own life) that base, branch and every other branch, tag and remote-tracking ref do not keep: an unreferenced
// ancestor of a reflog entry is lost work too, whether or not the reflog expired or was never written. A judged commit whose change a
// target (base or branch) already has is dropped (see judgedBelow and changeIsIn); the rest are lost work, counted. No reflog subject
// is read: whatever moved HEAD (a detach, a rebase quit half way, an amend), every commit that was ever there is judged by what it
// changed. A commit that changed content and never reached base counts even when an amend replaced it: refusing is the safe error.
//
// "A change is in a target" is an exact test on paths, which reads no merge driver, attribute, rename detection, submodule ignore
// setting or external diff of the person's: the paths the change touched all have, in the target, exactly the content the change gave
// them (a submodule's commit included), or are absent from both. Work a series undid counts unless the series' whole change (from before its first commit to its tip) touches those paths and that final content is in a target.
// A later change to the same paths on one target no longer leaves that content there, so the commit stays counted, unless the other
// target (the Issue's branch) still holds the content. A tip with a merge at or below it covers no series; its judged commits stay
// counted unless their own change, or another, merge-free tip below which they sit, is in a target.
//
// The git calls are bounded: four fixed ones (reflog, HEAD, branch, rev-list), then per tip of the judged commits and per target at
// most two (changed paths, comparison), and per judged commit that no covered tip covers one more (its changed paths)
// plus a comparison per target; and, per ancestor of a covered tip, one changed-paths call. The changed paths of a pair of commits are
// asked once: two targets with one fork, or an ancestor and the judgement of it, find the cache answering; a tip of a single commit whose fork is its parent has its judgement made by then and
// asks nothing more. A comparison takes one more call per 256 paths. Status calls this under the worktree lock, so the work is not
// repeated per question.
func (g Git) detachedAhead(ctx context.Context, path, base, branch string) (int, error) {
	log, err := g.revCall(ctx, path, nil, []string{"reflog", "show", "--format=%H"}, "HEAD")
	if err != nil {
		return 0, err
	}
	head, err := g.out(ctx, path, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return 0, err
	}
	seen := map[string]bool{}
	var candidates []string
	for _, h := range append([]string{head}, strings.Fields(log)...) {
		if !seen[h] {
			seen[h] = true
			candidates = append(candidates, h)
		}
	}
	targets := []string{base}
	if exists, err := g.branchExists(ctx, path, branch); err != nil {
		return 0, err
	} else if exists {
		targets = append(targets, branch)
	}
	revs := make([]string, 0, len(targets)+4)
	for _, k := range targets {
		revs = append(revs, "^"+k)
	}
	// What any other ref keeps is not lost either: a commit another branch holds is safe whatever the reflog says.
	revs = append(revs, "--not", "--branches", "--tags", "--remotes")
	listed, err := g.revCall(ctx, path, strings.NewReader(strings.Join(candidates, "\n")+"\n"), []string{"rev-list", "--parents", "--stdin"}, revs...)
	if err != nil {
		return 0, err
	}
	parents := map[string][]string{}
	var judged []string
	for line := range strings.SplitSeq(listed, "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			parents[f[0]] = f[1:]
			judged = append(judged, f[0])
		}
	}
	// A tip is a judged commit no other judged commit has as a parent. A tip whose whole change since before its oldest judged commit is
	// in a target (base or branch) covers the judged history below it that only touched paths of that change, though a later commit rewrote an
	// earlier one's lines (a rebased series, a squash, a fixup folded in). An ancestor that touched a path the tip's whole change
	// does not (work added and then reverted) is judged by itself, so the reverted work counts. A tip whose whole change is nothing
	// proves nothing: its commits stay counted unless their own change, or another tip that covers them, is in a target.
	hasChild := map[string]bool{}
	for _, c := range judged {
		for _, p := range parents[c] {
			hasChild[p] = true
		}
	}
	asked := map[[2]string][]string{}
	changedBetween := func(from, to string) ([]string, error) {
		key := [2]string{from, to}
		if paths, ok := asked[key]; ok {
			return paths, nil
		}
		paths, err := g.changedPaths(ctx, path, from, to)
		if err != nil {
			return nil, err
		}
		asked[key] = paths
		return paths, nil
	}
	covered := map[string]bool{}
	refused := map[string]bool{}
	for _, tip := range judged {
		if hasChild[tip] || covered[tip] {
			continue
		}
		// A tip covers nothing when it or any judged commit below it is a merge: a merge's second parent brings in commits no one judged
		// as part of the series, so the change since the fork says nothing about what the series undid. Those commits stay counted unless
		// their own change, or another merge-free tip that covers them, is in a target; each merge stays counted.
		below := judgedBelow(tip, parents)
		if slices.ContainsFunc(below, func(c string) bool { return len(parents[c]) > 1 }) {
			continue
		}
		// Without a merge the judged history is one line, and its oldest commit is the root. The series' whole change is measured from
		// before that root, as the detached HEAD made it: the commits a target or branch already keeps are not part of it, so they
		// cannot widen the paths and cover work that was undone. A root commit has no before, so it covers nothing.
		root := below[len(below)-1]
		if len(parents[root]) == 0 {
			continue
		}
		fork := parents[root][0]
		// A tip of a single commit is judged here exactly as it would be by itself.
		decided := fork == parents[tip][0]
		for _, t := range targets {
			changed, err := changedBetween(fork, tip)
			if err != nil {
				return 0, err
			}
			if len(changed) == 0 {
				decided = false
				continue
			}
			in, err := g.pathsEqual(ctx, path, tip, t, changed)
			if err != nil {
				return 0, err
			}
			if !in {
				continue
			}
			whole := make(map[string]bool, len(changed))
			for _, p := range changed {
				whole[p] = true
			}
			for _, c := range below {
				ok := c == tip
				if !ok {
					touched, err := changedBetween(parents[c][0], c)
					if err != nil {
						return 0, err
					}
					ok = !slices.ContainsFunc(touched, func(p string) bool { return !whole[p] })
				}
				if ok {
					covered[c] = true
				}
			}
			break
		}
		refused[tip] = decided && !covered[tip]
	}
	lost := 0
	for _, c := range judged {
		if covered[c] {
			continue
		}
		if refused[c] {
			lost++
			continue
		}
		in, err := g.changeIsIn(ctx, path, targets, c, parents[c], changedBetween)
		if err != nil {
			return 0, err
		}
		if !in {
			lost++
		}
	}
	return lost, nil
}

// judgedBelow is tip and every judged commit below it.
func judgedBelow(tip string, parents map[string][]string) []string {
	var history []string
	seen := map[string]bool{}
	for stack := []string{tip}; len(stack) > 0; {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if _, judged := parents[c]; !judged || seen[c] {
			continue
		}
		seen[c] = true
		history = append(history, c)
		stack = append(stack, parents[c]...)
	}
	return history
}

// changeIsIn says some target already has the change commit c made from its only parent. A root commit and a merge are never proven
// so: they stay counted.
func (g Git) changeIsIn(ctx context.Context, dir string, targets []string, c string, parents []string, changedBetween func(from, to string) ([]string, error)) (bool, error) {
	if len(parents) != 1 {
		return false, nil
	}
	changed, err := changedBetween(parents[0], c)
	if err != nil || len(changed) == 0 {
		// A commit that changes nothing (a message-only amend) has nothing to lose.
		return err == nil, err
	}
	for _, t := range targets {
		if in, err := g.pathsEqual(ctx, dir, c, t, changed); err != nil || in {
			return in, err
		}
	}
	return false, nil
}

// changedPaths lists the paths whose content differs between the commits from and to, a rename being a delete and an add and a
// submodule's commit being content whatever ignore setting the person has.
func (g Git) changedPaths(ctx context.Context, dir, from, to string) ([]string, error) {
	out, err := g.out(ctx, dir, "diff", "--no-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules=none", "--name-only", "-z", from, to, "--")
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(strings.Split(out, "\x00"), func(p string) bool { return p == "" }), nil
}

// pathsEqual says every one of paths has in the commit target exactly the content it has in commit c, or is absent from both.
func (g Git) pathsEqual(ctx context.Context, dir, c, target string, paths []string) (bool, error) {
	const perCall = 256
	for chunk := range slices.Chunk(paths, perCall) {
		args := []string{"diff", "--quiet", "--no-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules=none", c, target, "--"}
		for _, p := range chunk {
			args = append(args, ":(literal)"+p)
		}
		if _, err := g.out(ctx, dir, args...); gitcmd.IsExitCode(err, 1) {
			return false, nil
		} else if err != nil {
			return false, err
		}
	}
	return true, nil
}

// Remove removes the Issue worktree req names with a plain `git worktree remove`, never forced, once the Pane's own reading of the tree
// shows nothing but the binding copies this module made: that reading lists every untracked file whatever the person's
// status.showUntrackedFiles says, which git's own check follows. The branch goes with it when the recorded base has all its commits
// (git's comparison with the branch's own remote does not matter) and stays otherwise (Removed.BranchKept).
func (g Git) Remove(ctx context.Context, req Lookup) (Removed, error) {
	at, err := g.locateWorktree(ctx, req)
	if err != nil {
		return Removed{}, err
	}
	g, req, top, found := at.git, at.req, at.top, at.found
	if err := g.removable(ctx, top, req, found.path); err != nil {
		return Removed{}, err
	}
	if found.state == "rebasing" {
		return Removed{}, errors.New("a rebase is in progress in the worktree")
	}
	path, branch := found.path, req.branch()
	base := g.baseOf(ctx, top, branch)
	if found.state == "detached" {
		// The commits of a detached HEAD are kept by no branch and go with the worktree's reflog.
		if base == "" {
			return Removed{}, errors.New("the worktree is on a detached HEAD and there is no branch to tell whether its commits are merged")
		}
		lost, err := g.detachedAhead(ctx, path, base, branch)
		if err != nil {
			return Removed{}, err
		}
		if lost > 0 {
			return Removed{}, fmt.Errorf("the worktree is on a detached HEAD with %d commits whose change %s lacks, and no branch, tag or remote keeps them (at most the worktree's HEAD reflog does)", lost, base)
		}
	}
	work, copies, err := g.tree(ctx, path)
	if err != nil {
		return Removed{}, err
	}
	if len(work) > 0 {
		return Removed{}, fmt.Errorf("the worktree has changes that are not this Pane's binding copies (%s) and stays", work[0])
	}
	if err := g.removeTree(ctx, top, path, copies); err != nil {
		return Removed{}, err
	}
	kept, err := g.dropBranch(ctx, top, branch, base)
	removed := Removed{Branch: branch, BranchKept: kept}
	if err != nil {
		return removed, fmt.Errorf("the worktree is gone but its branch is not: %w", err)
	}
	return removed, nil
}

// RemoveIfDone removes the worktree through Remove, the same commands (a tree with changes is never forced, the branch goes with
// `git branch -D` once merged into the recorded base), once it is clean and its branch is merged.
// A worktree on a detached HEAD is never removed this way: nothing keeps its commits. req.Dir is the worktree's recorded folder, and
// no other worktree is removed. The repository is addressed by its git common directory (git --git-dir), which is a bare repository's
// folder in a bare layout (a `.bare` folder that a `.git` file points to): the primary has no work tree to run git in, and git
// refuses to discover a bare repository from the working directory under safe.bareRepository=explicit.
func (g Git) RemoveIfDone(ctx context.Context, req Lookup) (bool, error) {
	if req.branch() == "" {
		return false, nil
	}
	root, err := g.out(ctx, req.Dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return false, err
	}
	root = canonical(root)
	common, err := g.out(ctx, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return false, err
	}
	g.gitDir = canonical(filepath.FromSlash(common))
	req.Dir, req.Path = g.gitDir, root
	status, found, err := g.Status(ctx, req)
	if err != nil || !found || status.Uncommitted || !status.Merged || status.State == "detached" {
		return false, err
	}
	if _, err := g.Remove(ctx, req); err != nil {
		return false, err
	}
	return true, nil
}
