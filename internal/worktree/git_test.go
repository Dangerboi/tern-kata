package worktree

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/gittest"
)

// gitIn runs git in dir as a person with an identity, and returns what it printed.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Dana", "-c", "user.email=dana@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// waitFor polls ready every interval until it holds or timeout passes, and says whether it held.
func waitFor(timeout, interval time.Duration, ready func() bool) bool {
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(interval) {
		if ready() {
			return true
		}
	}
	return false
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// repoFixture is a repository named "demo" on branch main with one commit, in a folder of its own so the worktrees land beside it.
func repoFixture(t *testing.T) string {
	t.Helper()
	gittest.Isolate(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "demo")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "init", "-q", "-b", "main")
	write(t, filepath.Join(repo, "README.md"), "demo\n")
	write(t, filepath.Join(repo, "sub", "file.txt"), "sub\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "first")
	return repo
}

// issueUID is the uid of the Issue that request makes a worktree for.
const issueUID = "01HZISSUEONE"

func request(dir string) Request {
	return Request{Dir: dir, ShortID: "ab12", Title: "Make the Worktree tracer!", Teammate: "omp", IssueUID: issueUID}
}

func TestTheBranchNameIsTheTeammateTheShortIdAndASlugOfTheTitle(t *testing.T) {
	for _, c := range []struct{ teammate, short, title, want string }{
		{"omp", "ab12", "Worktree agents", "omp/ab12-worktree-agents"},
		{"omp", "ab12", "  Fix: the  CRASH (now)!  ", "omp/ab12-fix-the-crash-now"},
		{"omp", "ab12", "Ünïcode only: 日本", "omp/ab12-n-code-only"},
		{"omp", "ab12", "日本語", "omp/ab12"},
		{"omp", "ab12", "a title that is far too long to keep whole", "omp/ab12-a-title-that-is-far-too-long"},
		{"omp", "ab12", "supercalifragilisticexpialidocious-and-more", "omp/ab12-supercalifragilisticexpialidoc"},
	} {
		if got := DerivedBranch(c.teammate, c.short, c.title); got != c.want {
			t.Errorf("%q: %q, want %q", c.title, got, c.want)
		}
		if slug := slugOf(c.title, branchSlugLimit); len(slug) > branchSlugLimit {
			t.Errorf("%q: slug %q is longer than %d", c.title, slug, branchSlugLimit)
		}
	}
}

func TestTheFirstStartMakesABranchThatTracksTheCheckoutsBranchBesideTheCheckout(t *testing.T) {
	repo := repoFixture(t)
	head := gitIn(t, repo, "rev-parse", "HEAD")
	got, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	const branch = "omp/ab12-make-the-worktree-tracer"
	path := filepath.Join(filepath.Dir(repo), "demo-worktrees", "omp-ab12-make-the-worktree-tracer")
	want := Result{Backend: BackendGit, Path: path, StartDir: path, Branch: branch, Upstream: "main", Checkout: repo, Made: true, BranchMade: true}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if at := gitIn(t, path, "rev-parse", "HEAD"); at != head {
		t.Errorf("the worktree is at %s, the checkout's HEAD is %s", at, head)
	}
	if upstream := gitIn(t, path, "rev-parse", "--abbrev-ref", "@{u}"); upstream != "main" {
		t.Errorf("upstream %q, want main", upstream)
	}
	if status := gitIn(t, path, "status", "-sb"); !strings.HasPrefix(status, "## "+branch+"...main") {
		t.Errorf("git status -sb reads %q", status)
	}
	if now := gitIn(t, repo, "symbolic-ref", "--short", "HEAD"); now != "main" {
		t.Errorf("the checkout is on %q now", now)
	}
}

func TestAnAbsoluteWorktreeDirReplacesTheFolderBesideTheCheckout(t *testing.T) {
	repo := repoFixture(t)
	elsewhere := t.TempDir()
	req := request(repo)
	req.WorktreeDir = elsewhere
	got, err := NewGit().Ensure(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(elsewhere, "omp-ab12-make-the-worktree-tracer"); got.Path != want {
		t.Errorf("path %q, want %q", got.Path, want)
	}
}

func TestALaterStartReusesTheWorktreeThatHasTheBranchCheckedOut(t *testing.T) {
	repo := repoFixture(t)
	first, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	for _, workBranch := range []string{first.Branch, ""} {
		req := request(repo)
		req.WorkBranch = workBranch
		again, err := NewGit().Ensure(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if again.Path != first.Path || again.Branch != first.Branch || again.Made || again.BranchMade {
			t.Errorf("work.branch %q: got %+v, want the first worktree %+v, not made", workBranch, again, first)
		}
	}
	// The branch of work.branch decides, whatever the title says now.
	req := request(repo)
	req.Title, req.WorkBranch = "A different title", first.Branch
	if again, err := NewGit().Ensure(t.Context(), req); err != nil || again.Path != first.Path {
		t.Errorf("a renamed Issue: %+v, %v", again, err)
	}
	if list := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 2 {
		t.Errorf("worktrees:\n%s", list)
	}
}

func TestABranchOfTheDerivedNameWithoutAWorktreeGetsANewWorktreeOnIt(t *testing.T) {
	repo := repoFixture(t)
	const branch = "omp/ab12-make-the-worktree-tracer"
	gitIn(t, repo, "branch", branch)
	got, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Made || got.BranchMade || got.Branch != branch {
		t.Fatalf("got %+v", got)
	}
	if on := gitIn(t, got.Path, "symbolic-ref", "--short", "HEAD"); on != branch {
		t.Errorf("the worktree is on %q", on)
	}
	// Taking the worktree back leaves a branch this start did not make.
	if err := NewGit().Undo(t.Context(), got); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(got.Path); !os.IsNotExist(err) {
		t.Errorf("the worktree is still there: %v", err)
	}
	if kept := gitIn(t, repo, "branch", "--list", branch); kept == "" {
		t.Error("the branch that was there before the start went with the worktree")
	}
}

func TestAWorktreeThatThisStartMadeIsRemovedWithItsBranch(t *testing.T) {
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".kata.toml"), "project = \"demo\"\n")
	got, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	if err := NewGit().Undo(t.Context(), got); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(got.Path); !os.IsNotExist(err) {
		t.Errorf("the worktree is still there: %v", err)
	}
	if left := gitIn(t, repo, "branch", "--list", got.Branch); left != "" {
		t.Errorf("the branch is still there: %q", left)
	}
}

func TestARollbackLeavesAWorktreeAnotherAgentWorkedInAndABranchItCommittedTo(t *testing.T) {
	repo := repoFixture(t)
	got, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(got.Path, "scratch.txt"), "another agent's file")
	if err := NewGit().Undo(t.Context(), got); err == nil || !strings.Contains(err.Error(), "scratch.txt") {
		t.Fatalf("undo over another agent's file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(got.Path, "scratch.txt")); err != nil {
		t.Errorf("the file is gone: %v", err)
	}
	if err := os.Remove(filepath.Join(got.Path, "scratch.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(got.Path, "work.txt"), "committed")
	gitIn(t, got.Path, "add", ".")
	gitIn(t, got.Path, "commit", "-q", "-m", "work")
	if err := NewGit().Undo(t.Context(), got); err != nil {
		t.Fatal(err)
	}
	if kept := gitIn(t, repo, "branch", "--list", got.Branch); kept == "" {
		t.Error("a branch with a commit of another agent's went with the worktree")
	}
}

func TestTheKataBindingFilesAreCopiedWhenGitDoesNotTrackThemAndTheyAreNotThereYet(t *testing.T) {
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".kata.toml"), "project = \"demo\"\n")
	write(t, filepath.Join(repo, ".kata.local.toml"), "server = \"local\"\n")
	got, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{".kata.toml": "project = \"demo\"\n", ".kata.local.toml": "server = \"local\"\n"} {
		if text, err := os.ReadFile(filepath.Join(got.Path, name)); err != nil || string(text) != want {
			t.Errorf("%s in the worktree: %q, %v", name, text, err)
		}
	}
}

func TestATrackedBindingFileIsLeftToGit(t *testing.T) {
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".kata.toml"), "project = \"demo\"\n")
	gitIn(t, repo, "add", ".kata.toml")
	gitIn(t, repo, "commit", "-q", "-m", "binding")
	// An uncommitted edit stays behind: the worktree has the committed file.
	write(t, filepath.Join(repo, ".kata.toml"), "project = \"edited\"\n")
	got, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(filepath.Join(got.Path, ".kata.toml")); string(text) != "project = \"demo\"\n" {
		t.Errorf(".kata.toml in the worktree: %q", text)
	}
	if _, err := os.Stat(filepath.Join(got.Path, ".kata.local.toml")); !os.IsNotExist(err) {
		t.Errorf("a binding file the checkout lacks was made: %v", err)
	}
}

func TestABindingFileAGitHookMadeIsLeftAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".kata.toml"), "project = \"demo\"\n")
	hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	write(t, hook, "#!/bin/sh\nprintf 'project = \"from the hook\"\\n' > .kata.toml\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(filepath.Join(got.Path, ".kata.toml")); string(text) != "project = \"from the hook\"\n" {
		t.Errorf("the hook's copy was replaced: %q", text)
	}
}

func TestABindingInASubfolderStartsTheAgentInTheSameSubfolderOfTheWorktree(t *testing.T) {
	repo := repoFixture(t)
	sub := filepath.Join(repo, "sub")
	write(t, filepath.Join(sub, ".kata.toml"), "project = \"demo\"\n")
	got, err := NewGit().Ensure(t.Context(), request(sub))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(got.Path, "sub"); got.StartDir != want {
		t.Errorf("start dir %q, want %q", got.StartDir, want)
	}
	if got.Checkout != repo {
		t.Errorf("checkout %q, want %q", got.Checkout, repo)
	}
	if text, err := os.ReadFile(filepath.Join(got.StartDir, ".kata.toml")); err != nil || string(text) != "project = \"demo\"\n" {
		t.Errorf("the binding in the subfolder: %q, %v", text, err)
	}
	if _, err := os.Stat(filepath.Join(got.Path, ".kata.toml")); !os.IsNotExist(err) {
		t.Errorf("the binding was copied to the top of the worktree: %v", err)
	}
}

func TestADetachedHeadRefusesTheStartAndMakesNothing(t *testing.T) {
	repo := repoFixture(t)
	gitIn(t, repo, "checkout", "-q", "--detach")
	_, err := NewGit().Ensure(t.Context(), request(repo))
	if err == nil || err.Error() != "the checkout has no branch checked out" {
		t.Fatalf("error %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(filepath.Dir(repo), "demo-worktrees")); !os.IsNotExist(statErr) {
		t.Errorf("a folder for worktrees was made: %v", statErr)
	}
}

func TestAFolderOutsideGitRefusesTheStartWithGitsReason(t *testing.T) {
	_, err := NewGit().Ensure(t.Context(), request(t.TempDir()))
	if err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Fatalf("error %v", err)
	}
}

func TestGitMissingFromPathRefusesTheStartWithTheReason(t *testing.T) {
	repo := repoFixture(t)
	t.Setenv("PATH", t.TempDir())
	_, err := NewGit().Ensure(t.Context(), request(repo))
	if err == nil || err.Error() != "git is not on PATH" {
		t.Fatalf("error %v", err)
	}
}

func TestANameGitsRefFormatCheckRejectsRefusesTheStartWithGitsReason(t *testing.T) {
	repo := repoFixture(t)
	req := request(repo)
	req.Teammate = "two words"
	_, err := NewGit().Ensure(t.Context(), req)
	if err == nil || !strings.Contains(err.Error(), "not a valid branch name") {
		t.Fatalf("error %v", err)
	}
	if list := gitIn(t, repo, "worktree", "list"); strings.Count(list, "\n") != 0 {
		t.Errorf("a worktree was made:\n%s", list)
	}
}

func TestAWorktreeWhoseGitAddFailsReportsGitsStderr(t *testing.T) {
	repo := repoFixture(t)
	// A file where the folder of worktrees belongs makes git worktree add fail.
	write(t, filepath.Join(filepath.Dir(repo), "demo-worktrees"), "in the way")
	_, err := NewGit().Ensure(t.Context(), request(repo))
	if err == nil || !strings.HasPrefix(err.Error(), "fatal:") {
		t.Fatalf("error %v, want git's own words", err)
	}
	if left := gitIn(t, repo, "branch", "--list", "omp/*"); left != "" {
		t.Errorf("a failed start left a branch: %q", left)
	}
}

func TestAnIssueWorktreeMadeFromALinkedWorktreeSitsBesideThePrimaryCheckout(t *testing.T) {
	repo := repoFixture(t)
	linked := filepath.Join(filepath.Dir(repo), "demo-other")
	gitIn(t, repo, "worktree", "add", "-q", "-b", "other", linked)
	got, err := NewGit().Ensure(t.Context(), request(linked))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(filepath.Dir(repo), "demo-worktrees"); filepath.Dir(got.Path) != want {
		t.Errorf("path %q, want a folder in %q", got.Path, want)
	}
	if got.Upstream != "other" || got.Checkout != linked {
		t.Errorf("upstream %q in %q", got.Upstream, got.Checkout)
	}
}

// ensured makes the Issue worktree of the fixture repository and returns it with the lookup that finds it.
func ensured(t *testing.T, repo string) (Result, Lookup) {
	t.Helper()
	made, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	return made, Lookup{Dir: repo, WorkBranch: made.Branch, IssueUID: issueUID}
}

func TestStatusIsNoneForAnIssueWithoutAWorktree(t *testing.T) {
	repo := repoFixture(t)
	for _, lookup := range []Lookup{{Dir: repo}, {Dir: repo, WorkBranch: "omp/ab12-nothing"}} {
		if _, found, err := NewGit().Status(t.Context(), lookup); found || err != nil {
			t.Errorf("Status(%+v) = found %v, err %v; want none", lookup, found, err)
		}
	}
}

func TestStatusReadsTheBranchPathAheadCountAndWhetherTheTreeIsDirty(t *testing.T) {
	repo := repoFixture(t)
	made, lookup := ensured(t, repo)
	got, found, err := NewGit().Status(t.Context(), lookup)
	if err != nil || !found {
		t.Fatalf("Status = found %v, err %v", found, err)
	}
	want := Status{Backend: BackendGit, Path: made.Path, Branch: made.Branch, Upstream: "main", Merged: true}
	if got != want {
		t.Errorf("a fresh worktree: %+v, want %+v", got, want)
	}

	write(t, filepath.Join(made.Path, "new.txt"), "new\n")
	if got, _, _ := NewGit().Status(t.Context(), lookup); !got.Uncommitted || !got.Merged {
		t.Errorf("an untracked file: %+v, want uncommitted and still merged", got)
	}
	gitIn(t, made.Path, "add", ".")
	gitIn(t, made.Path, "commit", "-q", "-m", "one")
	write(t, filepath.Join(made.Path, "two.txt"), "two\n")
	gitIn(t, made.Path, "add", ".")
	gitIn(t, made.Path, "commit", "-q", "-m", "two")
	got, _, _ = NewGit().Status(t.Context(), lookup)
	if got.Uncommitted || got.Ahead != 2 || got.Merged {
		t.Errorf("two commits, clean: %+v, want 2 ahead, clean, unmerged", got)
	}

	gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
	if got, _, _ := NewGit().Status(t.Context(), lookup); got.Ahead != 0 || !got.Merged {
		t.Errorf("after the checkout took the commits: %+v, want 0 ahead and merged", got)
	}
}

func TestRemoveTakesAMergedWorktreeAndItsBranch(t *testing.T) {
	repo := repoFixture(t)
	made, lookup := ensured(t, repo)
	removed, err := NewGit().Remove(t.Context(), lookup)
	if err != nil || removed.BranchKept || removed.Branch != made.Branch {
		t.Fatalf("Remove = %+v, %v; want the branch gone with the folder", removed, err)
	}
	if _, err := os.Stat(made.Path); !os.IsNotExist(err) {
		t.Errorf("the worktree folder is still there: %v", err)
	}
	if out := gitIn(t, repo, "branch", "--list", made.Branch); out != "" {
		t.Errorf("the branch %s is still there: %q", made.Branch, out)
	}
	if _, found, _ := NewGit().Status(t.Context(), lookup); found {
		t.Error("Status still finds the removed worktree")
	}
}

func TestRemoveRefusesADirtyTreeInItsOwnWordsAndLeavesEverything(t *testing.T) {
	repo := repoFixture(t)
	made, lookup := ensured(t, repo)
	write(t, filepath.Join(made.Path, "wip.txt"), "wip\n")
	_, err := NewGit().Remove(t.Context(), lookup)
	if err == nil || !strings.Contains(err.Error(), "?? wip.txt") {
		t.Fatalf("Remove = %v, want the Pane's own refusal naming the file", err)
	}
	if _, statErr := os.Stat(filepath.Join(made.Path, "wip.txt")); statErr != nil {
		t.Errorf("the dirty file was lost: %v", statErr)
	}
	if out := gitIn(t, repo, "branch", "--list", made.Branch); out == "" {
		t.Error("the branch went with a refused removal")
	}
}

func TestRemoveKeepsAnUnmergedBranchAfterItsFolderGoes(t *testing.T) {
	repo := repoFixture(t)
	made, lookup := ensured(t, repo)
	write(t, filepath.Join(made.Path, "work.txt"), "work\n")
	gitIn(t, made.Path, "add", ".")
	gitIn(t, made.Path, "commit", "-q", "-m", "work")
	removed, err := NewGit().Remove(t.Context(), lookup)
	if err != nil || !removed.BranchKept || removed.Branch != made.Branch {
		t.Fatalf("Remove = %+v, %v; want the branch kept", removed, err)
	}
	if _, err := os.Stat(made.Path); !os.IsNotExist(err) {
		t.Errorf("the worktree folder is still there: %v", err)
	}
	if out := gitIn(t, repo, "branch", "--list", made.Branch); out == "" {
		t.Error("the unmerged branch was deleted")
	}
}

func TestRemoveOfAnIssueWithoutAWorktreeSaysSo(t *testing.T) {
	repo := repoFixture(t)
	if _, err := NewGit().Remove(t.Context(), Lookup{Dir: repo, WorkBranch: "omp/ab12-x"}); !errors.Is(err, ErrNoWorktree) {
		t.Errorf("Remove = %v, want ErrNoWorktree", err)
	}
}

// failTrackHook installs a post-checkout hook (that also copies the checkout's binding file into the worktree, with copyBinding) that gives the branch the add made two values for the variable that records its base, so
// the record Ensure writes afterwards fails.
func failTrackHook(t *testing.T, repo string, copyBinding bool) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	script := "#!/bin/sh\nb=$(git symbolic-ref --short HEAD)\ngit config --add branch.$b." + baseKey + " none-one\ngit config --add branch.$b." + baseKey + " none-two\n"
	if copyBinding {
		script += "cp \"$(git rev-parse --git-common-dir)/../.kata.toml\" .kata.toml\n"
	}
	write(t, hook, script)
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestAStartWhoseBaseRecordFailsUndoesItsWorktreeAndItsBranch(t *testing.T) {
	repo := repoFixture(t)
	failTrackHook(t, repo, false)
	if _, err := NewGit().Ensure(t.Context(), request(repo)); err == nil {
		t.Fatal("the start succeeded although its base could not be recorded")
	}
	if branches := gitIn(t, repo, "branch", "--list", "omp/*"); branches != "" {
		t.Errorf("the branch the start made stayed: %q", branches)
	}
	if list := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Errorf("the worktree the start made stayed:\n%s", list)
	}
}

func TestAStartWhoseBaseRecordFailsUndoesItsWorktreeThatAHookPutABindingCopyIn(t *testing.T) {
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".kata.toml"), "project = \"demo\"\n")
	failTrackHook(t, repo, true)
	if _, err := NewGit().Ensure(t.Context(), request(repo)); err == nil {
		t.Fatal("the start succeeded although its base could not be recorded")
	}
	if branches := gitIn(t, repo, "branch", "--list", "omp/*"); branches != "" {
		t.Errorf("the branch the start made stayed: %q", branches)
	}
	if list := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Errorf("the worktree the start made stayed:\n%s", list)
	}
}
