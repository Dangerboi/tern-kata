package worktree

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/gittest"
)

func TestAWorktreeDirThatIsASymlinkIsRecordedAndComparedAsItsRealPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	repo := repoFixture(t)
	target := filepath.Join(filepath.Dir(repo), "real-folders")
	link := filepath.Join(filepath.Dir(repo), "linked-folders")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	req := request(repo)
	req.WorktreeDir = link
	made, err := NewGit().Ensure(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(made.Path) != target {
		t.Fatalf("path %q, want a folder in %q", made.Path, target)
	}
	status, found, err := NewGit().Status(t.Context(), Lookup{Dir: repo, WorkBranch: made.Branch, Placement: Placement{WorktreeDir: link}})
	if err != nil || !found || status.Path != made.Path {
		t.Errorf("status %+v, %v, %v: want path %q", status, found, err, made.Path)
	}
	again, err := NewGit().Ensure(t.Context(), req)
	if err != nil || again.Path != made.Path || again.Made {
		t.Errorf("a second start: %+v, %v, want the first worktree at %q", again, err, made.Path)
	}
	req.WorkBranch = made.Branch
	if found, ok := NewGit().Find(t.Context(), req); !ok || found.Path != made.Path || found.StartDir != made.StartDir {
		t.Errorf("find %+v, %v, want path %q", found, ok, made.Path)
	}
}

func TestAReusedWorktreeNamesTheUpstreamItsBranchTracksNotTheBranchTheCheckoutHasNow(t *testing.T) {
	repo := repoFixture(t)
	first, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "checkout", "-q", "-b", "elsewhere")
	req := request(repo)
	req.WorkBranch = first.Branch
	again, err := NewGit().Ensure(t.Context(), req)
	if err != nil || again.Upstream != "main" {
		t.Errorf("ensure: upstream %q, %v; want main", again.Upstream, err)
	}
	if found, ok := NewGit().Find(t.Context(), req); !ok || found.Upstream != "main" {
		t.Errorf("find: %+v, %v; want upstream main", found, ok)
	}
}

func TestABranchThatTracksNothingIsSetToTrackTheCheckoutsBranchWhenItsWorktreeIsMade(t *testing.T) {
	repo := repoFixture(t)
	const branch = "omp/ab12-make-the-worktree-tracer"
	gitIn(t, repo, "branch", branch)
	got, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	if got.Upstream != "main" {
		t.Errorf("upstream %q", got.Upstream)
	}
	if up := gitIn(t, repo, "rev-parse", "--abbrev-ref", branch+"@{upstream}"); up != "main" {
		t.Errorf("the branch tracks %q", up)
	}
}

func TestAWorktreeWhoseHookFailsAfterGitMadeItIsRolledBackAndGitsWordsAreTheRefusal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	repo := repoFixture(t)
	hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	write(t, hook, "#!/bin/sh\necho hook said no >&2\nexit 1\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := NewGit().Ensure(t.Context(), request(repo))
	if err == nil || !strings.Contains(err.Error(), "hook said no") {
		t.Fatalf("error %v, want the hook's words", err)
	}
	if list := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Errorf("the failed start left a worktree:\n%s", list)
	}
	if left := gitIn(t, repo, "branch", "--list", "omp/*"); left != "" {
		t.Errorf("the failed start left a branch: %q", left)
	}
}

func TestAWorktreeWhoseFolderWasDeletedIsNotFoundAndANewOneIsMadeOnItsBranch(t *testing.T) {
	repo := repoFixture(t)
	first, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(first.Path); err != nil {
		t.Fatal(err)
	}
	req := request(repo)
	req.WorkBranch = first.Branch
	if found, ok := NewGit().Find(t.Context(), req); ok {
		t.Fatalf("a deleted worktree was found: %+v", found)
	}
	again, err := NewGit().Ensure(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !again.Made || again.BranchMade || again.Path != first.Path {
		t.Errorf("got %+v, want a worktree made on the kept branch at %q", again, first.Path)
	}
	if _, err := os.Stat(filepath.Join(again.Path, "README.md")); err != nil {
		t.Errorf("the new worktree has no files: %v", err)
	}
}

func TestFilesIgnoredThroughThePersonsGlobalGitConfigAreNotUncommittedChanges(t *testing.T) {
	home := gittest.Isolate(t)
	write(t, filepath.Join(home, ".gitconfig"), "[core]\n\texcludesFile = "+filepath.Join(home, "ignore")+"\n")
	write(t, filepath.Join(home, "ignore"), "*.scratch\n")
	repo := repoFixture(t)
	made, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(made.Path, "notes.scratch"), "mine\n")
	status, found, err := NewGit().Status(t.Context(), Lookup{Dir: repo, WorkBranch: made.Branch})
	if err != nil || !found || status.Uncommitted {
		t.Errorf("status %+v, %v, %v: an ignored file counts as a change", status, found, err)
	}
}

func TestAnIssueWithoutAWorkBranchIsFoundByTheNameAStartWouldGiveIt(t *testing.T) {
	repo := repoFixture(t)
	made, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	found, ok := NewGit().Find(t.Context(), request(repo))
	if !ok || found.Path != made.Path || found.Branch != made.Branch {
		t.Errorf("find %+v, %v, want %+v", found, ok, made)
	}
	status, ok, err := NewGit().Status(t.Context(), Lookup{Dir: repo, Derived: made.Branch})
	if err != nil || !ok || status.Path != made.Path || status.Branch != made.Branch {
		t.Errorf("status %+v, %v, %v", status, ok, err)
	}
	if _, ok := NewGit().Find(t.Context(), Request{Dir: repo}); ok {
		t.Error("a request with nothing to name a branch found a worktree")
	}
}

func TestATopLevelWorktreeDirGivesEachRepositoryItsOwnFolder(t *testing.T) {
	repo := repoFixture(t)
	shared := filepath.Join(filepath.Dir(repo), "shared")
	req := request(repo)
	req.WorktreeDir, req.WorktreeDirShared = shared, true
	got, err := NewGit().Ensure(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(shared, sharedFolderName(repo)); filepath.Dir(got.Path) != want || filepath.Base(want) == "demo" {
		t.Errorf("path %q, want a folder in %q (the repository's name and a hash of its path)", got.Path, want)
	}
	own := request(repoFixture(t))
	own.IssueUID = "01HZISSUETWO"
	own.WorktreeDir = shared
	again, err := NewGit().Ensure(t.Context(), own)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(again.Path) != shared {
		t.Errorf("a per-Project folder: path %q, want a folder in %q", again.Path, shared)
	}
}

func TestAWorktreeWithARebaseInProgressIsStillTheIssuesAndIsNotMadeAgain(t *testing.T) {
	repo := repoFixture(t)
	first, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(first.Path, "README.md"), "branch\n")
	gitIn(t, first.Path, "commit", "-q", "-am", "branch change")
	write(t, filepath.Join(repo, "README.md"), "main\n")
	gitIn(t, repo, "commit", "-q", "-am", "main change")
	cmd := exec.Command("git", "-c", "user.name=Dana", "-c", "user.email=dana@example.invalid", "rebase", "main")
	cmd.Dir = first.Path
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("the rebase did not stop:\n%s", out)
	}
	req := request(repo)
	found, ok := NewGit().Find(t.Context(), req)
	if !ok || found.Path != first.Path {
		t.Fatalf("find %+v, %v, want the worktree at %q", found, ok, first.Path)
	}
	again, err := NewGit().Ensure(t.Context(), req)
	if err != nil || again.Made || again.Path != first.Path {
		t.Errorf("ensure %+v, %v", again, err)
	}
	status, ok, err := NewGit().Status(t.Context(), Lookup{Dir: repo, Derived: first.Branch})
	if err != nil || !ok || status.State != "rebasing" || status.Merged {
		t.Errorf("status %+v, %v, %v", status, ok, err)
	}
	if _, err := NewGit().Remove(t.Context(), Lookup{Dir: repo, Derived: first.Branch}); err == nil {
		t.Error("a worktree mid-rebase was removed")
	}
}

func TestAWorktreeOnADetachedHeadInTheFolderOfTheIssuesBranchIsFoundByItsFolder(t *testing.T) {
	repo := repoFixture(t)
	first, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, first.Path, "checkout", "-q", "--detach")
	found, ok := NewGit().Find(t.Context(), request(repo))
	if !ok || found.Path != first.Path {
		t.Fatalf("find %+v, %v", found, ok)
	}
	status, ok, err := NewGit().Status(t.Context(), Lookup{Dir: repo, Derived: first.Branch})
	if err != nil || !ok || status.State != "detached" {
		t.Errorf("status %+v, %v, %v", status, ok, err)
	}
}

func isCheckoutError(err error) bool {
	_, ok := errors.AsType[CheckoutError](err)
	return ok
}

func TestARefusalThatBelongsToTheCheckoutIsToldFromOneThatBelongsToTheIssue(t *testing.T) {
	if _, err := NewGit().Ensure(t.Context(), request(t.TempDir())); !isCheckoutError(err) {
		t.Errorf("a folder outside git: %v", err)
	}
	repo := repoFixture(t)
	req := request(repo)
	req.WorkBranch = "bad..name"
	if _, err := NewGit().Ensure(t.Context(), req); err == nil || isCheckoutError(err) {
		t.Errorf("a branch name git rejects: %v", err)
	}
}
