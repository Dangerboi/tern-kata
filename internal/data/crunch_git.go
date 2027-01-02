package data

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	gitcmd "go.kenn.io/kit/git/cmd"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

// The git reads behind a Crunch run's checks. None of them writes: the lead's checkout is the person's own.

// crunchGitTimeout bounds each git call.
const crunchGitTimeout = 30 * time.Second

// crunchGit runs git in dir and returns what it printed, untrimmed. It reads the person's own configuration, so what they ignore
// stays ignored, and --no-optional-locks keeps `status` from rewriting the index. A revision or path that came from a model goes
// after --end-of-options or --, so that it is never read as a flag.
func crunchGit(ctx context.Context, dir string, args ...string) (string, error) {
	runner := gitcmd.New()
	runner.NullGlobalConfig, runner.NoSystemConfig = false, false
	runner.Env = append(os.Environ(), "LC_ALL=C")
	ctx, cancel := context.WithTimeout(ctx, crunchGitTimeout)
	defer cancel()
	out, _, err := runner.Run(ctx, dir, nil, append([]string{"--no-optional-locks"}, args...)...)
	if err != nil {
		return "", fmt.Errorf("git %s in %s: %w", args[0], dir, err)
	}
	return string(out), nil
}

// crunchResolve is the full id of the commit rev names in dir, "" when it names none.
func crunchResolve(ctx context.Context, dir, rev string) (string, error) {
	out, err := crunchGit(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if gitcmd.IsExitCode(err, 1) {
		return "", nil
	}
	return strings.TrimSpace(out), err
}

// crunchFetch is the command, as a code span, that brings the finished commit of t into the checkout it was made from; "" when a
// branch there holds it already: a git worktree shares its repository, an ovnfs checkout has its own. It names the commit, since the
// worktree's branch may have moved on, and a branch of that name without the commit is the person's, so another one is made beside
// it. A worktree that is gone, or a checkout git cannot read, gives "" too.
func crunchFetch(ctx context.Context, t model.CrunchIssue, sha string) string {
	if t.Worktree == "" || t.Checkout == "" || t.Branch == "" || len(sha) < 7 {
		return ""
	}
	if _, err := os.Stat(t.Worktree); err != nil {
		return ""
	}
	have, err := crunchResolve(ctx, t.Checkout, sha)
	if err != nil {
		return ""
	}
	if have != "" {
		held, err := crunchGit(ctx, t.Checkout, "for-each-ref", "--count=1", "--contains="+sha, "refs/heads", "refs/remotes")
		if err != nil || held != "" {
			return ""
		}
	}
	name := t.Branch
	taken, err := crunchResolve(ctx, t.Checkout, "refs/heads/"+name)
	if err != nil {
		return ""
	}
	if taken != "" {
		name += "-" + sha[:7]
	}
	return codeSpan(fmt.Sprintf("git -C %s fetch %s %s", quoteArg(t.Checkout), quoteArg(t.Worktree), quoteArg(sha+":refs/heads/"+name)))
}

// crunchOnlyIn is crunchFetch as a sentence for a message on the Issue, with the space before it.
func crunchOnlyIn(ctx context.Context, t model.CrunchIssue, sha string) string {
	fetch := crunchFetch(ctx, t, sha)
	if fetch == "" {
		return ""
	}
	return fmt.Sprintf(" The branch is only in %s so far: %s brings it to your repository.", t.Worktree, fetch)
}

// crunchReaches reports whether tip's history holds commit.
func crunchReaches(ctx context.Context, dir, commit, tip string) (bool, error) {
	_, err := crunchGit(ctx, dir, "merge-base", "--is-ancestor", "--end-of-options", commit, tip)
	if gitcmd.IsExitCode(err, 1) {
		return false, nil
	}
	return err == nil, err
}

// crunchCheckCommit resolves given, a commit someone named for the work on branch, which was at start when the work began. why
// says what is wrong with it, "" when the branch holds it and it lies past that start.
func crunchCheckCommit(ctx context.Context, dir, branch, start, given string) (sha, why string, err error) {
	if given == "" {
		return "", "no commit was named", nil
	}
	sha, err = crunchResolve(ctx, dir, given)
	if err != nil {
		return "", "", err
	}
	if sha == "" {
		return "", fmt.Sprintf("there is no commit %s in %s", oneLine(given), dir), nil
	}
	on, err := crunchReaches(ctx, dir, sha, "refs/heads/"+branch)
	if err != nil {
		return "", "", err
	}
	if !on {
		return "", fmt.Sprintf("commit %s is not on the branch %s", sha, branch), nil
	}
	old, err := crunchReaches(ctx, dir, sha, start)
	if err != nil {
		return "", "", err
	}
	if old {
		return "", fmt.Sprintf("commit %s was there before the work on %s started", sha, branch), nil
	}
	return sha, "", nil
}

// crunchUntouched reports whether nothing was done in the worktree at dir since its branch stood at start: no commit, and no
// change in the tree but the binding files a new worktree is given.
func crunchUntouched(ctx context.Context, dir, branch, start string) (bool, error) {
	tip, err := crunchResolve(ctx, dir, "refs/heads/"+branch)
	if err != nil || tip == "" {
		return false, err
	}
	old, err := crunchReaches(ctx, dir, tip, start)
	if err != nil || !old {
		return false, err
	}
	// Commits made after a switch to another branch, or on a detached HEAD, are work too.
	head, err := crunchResolve(ctx, dir, "HEAD")
	if err != nil || head == "" {
		return false, err
	}
	if old, err = crunchReaches(ctx, dir, head, start); err != nil || !old {
		return false, err
	}
	out, err := crunchGit(ctx, dir, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=normal", "--",
		".", ":(exclude).kata.toml", ":(exclude).kata.local.toml")
	return err == nil && out == "", err
}

// crunchHeadKey holds the checked-out commit among the changes; git reports no file under .git.
const crunchHeadKey = ".git/HEAD"

// crunchChanges maps each file that git reports as changed in the checkout dir belongs to onto the hash of what it holds now,
// and crunchHeadKey onto the checked-out commit.
func crunchChanges(ctx context.Context, dir string) (map[string]string, error) {
	top, err := crunchGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	top = strings.TrimSuffix(top, "\n")
	out, err := crunchGit(ctx, top, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	head, err := crunchResolve(ctx, top, "HEAD")
	if err != nil {
		return nil, err
	}
	files := map[string]string{crunchHeadKey: head}
	for entry := range strings.SplitSeq(out, "\x00") {
		// Two letters of status, a space, the path.
		if len(entry) < 4 {
			continue
		}
		path := entry[3:]
		if files[path], err = crunchFileHash(filepath.Join(top, filepath.FromSlash(path))); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// crunchFileHash is the hash of a file's content, or a link's target; "" for one that is gone and for a folder.
func crunchFileHash(path string) (string, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", nil
	case err != nil:
		return "", err
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(path)
		return "link:" + target, err
	case !info.Mode().IsRegular():
		return "", nil
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// crunchChangedSince lists the files of the checkout dir that differ from before, what crunchChanges read there at the start,
// or that a commit made there since changed. Files under one of skip, the run's own worktrees, are not the checkout's, and
// the commits of own, each a `start..branch` range of one Issue, are the run's work, merged by the person.
func crunchChangedSince(ctx context.Context, dir string, before map[string]string, skip, own []string) ([]string, error) {
	now, err := crunchChanges(ctx, dir)
	if err != nil {
		return nil, err
	}
	top, err := crunchGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	top = strings.TrimSuffix(top, "\n")
	var changed []string
	for path, hash := range now {
		if old, had := before[path]; path != crunchHeadKey && (!had || old != hash) {
			changed = append(changed, path)
		}
	}
	if old, head := before[crunchHeadKey], now[crunchHeadKey]; old != "" && head != old {
		merged := map[string]bool{}
		for _, span := range own {
			// A branch deleted since has nothing to leave out.
			shas, err := crunchGit(ctx, top, "rev-list", span, "--")
			if err != nil {
				continue
			}
			for sha := range strings.FieldsSeq(shas) {
				merged[sha] = true
			}
		}
		// Each commit is a line "\x01<sha>" and then its files.
		// What a remote has already is somebody's work that was pulled, as a lead pushes nothing.
		out, err := crunchGit(ctx, top, "log", "--no-merges", "--no-renames", "--name-only", "--pretty=format:%x01%H", old+".."+head, "--not", "--remotes", "--")
		if err != nil {
			return nil, err
		}
		for commit := range strings.SplitSeq(out, "\x01") {
			sha, files, _ := strings.Cut(commit, "\n")
			if sha == "" || merged[sha] {
				continue
			}
			for path := range strings.SplitSeq(files, "\n") {
				if path != "" && !slices.Contains(changed, path) {
					changed = append(changed, path)
				}
			}
		}
	}
	// A file that had changes at the start and has none now was committed or put back.
	for path, old := range before {
		if _, listed := now[path]; listed || path == crunchHeadKey {
			continue
		}
		hash, err := crunchFileHash(filepath.Join(top, filepath.FromSlash(path)))
		if err != nil {
			return nil, err
		}
		if hash != old {
			changed = append(changed, path)
		}
	}
	changed = slices.DeleteFunc(changed, func(path string) bool {
		full := filepath.Join(top, filepath.FromSlash(path))
		return slices.ContainsFunc(skip, func(tree string) bool {
			return worktree.SamePath(full, tree) || strings.HasPrefix(full, filepath.Clean(tree)+string(filepath.Separator))
		})
	})
	slices.Sort(changed)
	return changed, nil
}
