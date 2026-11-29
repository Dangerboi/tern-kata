package worktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAPersonsOwnLinkedWorktreeOnTheIssuesBranchIsNeitherFoundNorRemoved(t *testing.T) {
	repo := repoFixture(t)
	mine := filepath.Join(filepath.Dir(repo), "my-own-folder")
	gitIn(t, repo, "worktree", "add", "-q", "-b", issueBranch, mine)
	write(t, filepath.Join(mine, "ignored-by-nobody.txt"), "the person's\n")
	git := NewGit()
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch}
	if status, found, err := git.Status(t.Context(), lookup); found || err != nil {
		t.Errorf("status %+v, found %v, %v: the person's worktree is shown as the Issue's", status, found, err)
	}
	if found, ok := git.Find(t.Context(), request(repo)); ok {
		t.Errorf("find took the person's worktree: %+v", found)
	}
	if _, err := git.Remove(t.Context(), lookup); !errors.Is(err, ErrNoWorktree) {
		t.Errorf("Remove = %v, want ErrNoWorktree", err)
	}
	// Whatever path a caller names, only the Issue's folders count.
	lookup.Path = mine
	if _, err := git.Remove(t.Context(), lookup); !errors.Is(err, ErrNoWorktree) {
		t.Errorf("Remove of the person's folder = %v, want ErrNoWorktree", err)
	}
	if _, err := git.Ensure(t.Context(), request(repo)); err == nil {
		t.Error("a start adopted or doubled the person's worktree")
	}
	if _, err := os.Stat(filepath.Join(mine, "ignored-by-nobody.txt")); err != nil {
		t.Errorf("the person's worktree lost a file: %v", err)
	}
	if on := gitIn(t, mine, "symbolic-ref", "--short", "HEAD"); on != issueBranch {
		t.Errorf("the person's worktree is on %q", on)
	}
}

func TestTheIssueWorktreeIsFoundInTheFolderAStartMakesOrInOneAnAgentRecorded(t *testing.T) {
	repo := repoFixture(t)
	first := t.TempDir()
	req := request(repo)
	req.WorktreeDir = first
	made, err := NewGit().Ensure(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	// agent.toml's worktree_dir changed since: the derived folder is elsewhere now.
	lookup := Lookup{Dir: repo, WorkBranch: made.Branch, WorktreeDir: t.TempDir()}
	if _, found, err := NewGit().Status(t.Context(), lookup); found || err != nil {
		t.Errorf("found %v, %v in a folder that is neither derived nor recorded", found, err)
	}
	lookup.Recorded = []string{made.Path}
	if status, found, err := NewGit().Status(t.Context(), lookup); !found || err != nil || status.Path != made.Path {
		t.Errorf("status %+v, %v, %v: want the recorded folder %s", status, found, err, made.Path)
	}
	lookup.Path = made.Path
	if removed, err := NewGit().Remove(t.Context(), lookup); err != nil || removed.BranchKept {
		t.Errorf("Remove = %+v, %v", removed, err)
	}
}

func TestACleanupOfAWorktreeInABareRepositoryLayoutRemovesItAndItsBranch(t *testing.T) {
	source := repoFixture(t)
	root := filepath.Join(filepath.Dir(source), "bare-layout")
	gitIn(t, filepath.Dir(source), "clone", "-q", "--bare", source, filepath.Join(root, ".bare"))
	write(t, filepath.Join(root, ".git"), "gitdir: ./.bare\n")
	gitIn(t, root, "worktree", "add", "-q", "main", "main")
	made, err := NewGit().Ensure(t.Context(), request(filepath.Join(root, "main")))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(filepath.Dir(root), "bare-layout-worktrees"); filepath.Dir(made.Path) != want {
		t.Errorf("path %q, want a folder in %q", made.Path, want)
	}
	done, err := NewGit().RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: made.Branch})
	if err != nil || !done {
		t.Fatalf("RemoveIfDone = %v, %v", done, err)
	}
	if _, err := os.Stat(made.Path); !os.IsNotExist(err) {
		t.Errorf("the worktree is still there: %v", err)
	}
	if left := gitIn(t, root, "branch", "--list", made.Branch); left != "" {
		t.Errorf("the branch is still there: %q", left)
	}
}

// gitCounting puts a `git` ahead of the real one on PATH that, on the second `worktree list` it runs, either waits a second after
// marking the start (mode "slow") or fails (mode "fail"); the rest is the real git. Call it after the fixture is made, before NewGit.
func gitCounting(t *testing.T, mode string) (marker string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the wrapper is a shell script")
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	marker = filepath.Join(dir, "marker")
	script := `#!/bin/sh
case "$*" in
*"worktree list"*)
	n=$(cat "$COUNT_FILE" 2>/dev/null || echo 0)
	n=$((n+1))
	echo $n > "$COUNT_FILE"
	if [ "$n" = 2 ]; then
		case "$MODE" in
		slow) touch "$MARKER"; sleep 1 ;;
		fail) echo "fatal: cannot list" >&2; exit 128 ;;
		esac
	fi ;;
esac
exec "$REAL_GIT" "$@"
`
	write(t, filepath.Join(dir, "git"), script)
	if err := os.Chmod(filepath.Join(dir, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REAL_GIT", realGit)
	t.Setenv("COUNT_FILE", filepath.Join(dir, "count"))
	t.Setenv("MARKER", marker)
	t.Setenv("MODE", mode)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return marker
}

// failingHookOverAHandDeletedWorktree makes the Issue worktree, deletes its folder by hand (git lists it as prunable) and installs a
// post-checkout hook that fails, so that the next start's `add -f` over the prunable entry fails after it made the worktree.
func failingHookOverAHandDeletedWorktree(t *testing.T) (repo string, made Result) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	repo = repoFixture(t)
	made, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(made.Path); err != nil {
		t.Fatal(err)
	}
	if list := gitIn(t, repo, "worktree", "list", "--porcelain"); !strings.Contains(list, "prunable") {
		t.Fatalf("the fixture's worktree is not prunable:\n%s", list)
	}
	hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	write(t, hook, "#!/bin/sh\necho 'fatal: the hook refuses' >&2\nexit 1\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	return repo, made
}

func TestAFailedAddOverAHandDeletedWorktreeIsRolledBack(t *testing.T) {
	repo, _ := failingHookOverAHandDeletedWorktree(t)
	_, err := NewGit().Ensure(t.Context(), request(repo))
	if err == nil || !strings.Contains(err.Error(), "the hook refuses") {
		t.Fatalf("error %v, want the hook's words", err)
	}
	list := gitIn(t, repo, "worktree", "list", "--porcelain")
	if strings.Count(list, "worktree ") != 1 || strings.Contains(list, issueBranch) {
		t.Errorf("the failed start left a worktree:\n%s", list)
	}
}

func TestAPersonsWorktreeAtTheIssuesFolderSurvivesACancelDuringTheListOfWhatWasThereBefore(t *testing.T) {
	repo := repoFixture(t)
	path := filepath.Join(filepath.Dir(repo), "demo-worktrees", "omp-ab12-make-the-worktree-tracer")
	gitIn(t, repo, "worktree", "add", "-q", "-b", "other", path)
	write(t, filepath.Join(path, "wip.txt"), "the person's\n")
	marker := gitCounting(t, "slow")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for range 500 {
			if _, err := os.Stat(marker); err == nil {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	if _, err := NewGit().Ensure(ctx, request(repo)); err == nil {
		t.Fatal("the start finished")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the list was never read a second time: %v", err)
	}
	if _, err := os.Stat(filepath.Join(path, "wip.txt")); err != nil {
		t.Errorf("the rollback of a cancelled start removed the person's worktree: %v", err)
	}
}

func TestAWorktreeThatWasPerhapsThereBeforeIsNeverForcedAway(t *testing.T) {
	repo, _ := failingHookOverAHandDeletedWorktree(t)
	gitCounting(t, "fail")
	if _, err := NewGit().Ensure(t.Context(), request(repo)); err == nil {
		t.Fatal("the start finished")
	}
	if list := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 2 {
		t.Errorf("a list that could not be read led to a forced removal:\n%s", list)
	}
}

// globalHookCopyingTheBinding makes a person's own core.hooksPath hook, in the isolated global configuration, that copies the
// primary checkout's .kata.toml into every worktree it checks out.
func globalHookCopyingTheBinding(t *testing.T, home, text string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	hooks := filepath.Join(home, "hooks")
	hook := filepath.Join(hooks, "post-checkout")
	write(t, hook, "#!/bin/sh\nprintf '%s' '"+text+"' > .kata.toml\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(home, ".gitconfig"), "[core]\n\thooksPath = "+hooks+"\n")
}

func TestABindingCopyAPersonsOwnHookMadeIsOursAndGoesWithTheWorktree(t *testing.T) {
	repo := repoFixture(t)
	const binding = "project = \"demo\"\n"
	write(t, filepath.Join(repo, ".kata.toml"), binding)
	home := os.Getenv("HOME")
	globalHookCopyingTheBinding(t, home, strings.TrimSuffix(binding, "\n")+"\n")
	made, lookup := ensured(t, repo)
	if text, err := os.ReadFile(filepath.Join(made.StartDir, ".kata.toml")); err != nil || string(text) != binding {
		t.Fatalf("the hook's copy: %q, %v", text, err)
	}
	status, found, err := NewGit().Status(t.Context(), lookup)
	if err != nil || !found || status.Uncommitted {
		t.Fatalf("status %+v, %v, %v: the hook's copy of the binding counts as work", status, found, err)
	}
	// The same bytes edited later are work.
	write(t, filepath.Join(made.StartDir, ".kata.toml"), "project = \"other\"\n")
	if status, _, _ := NewGit().Status(t.Context(), lookup); !status.Uncommitted {
		t.Error("an edited binding copy does not count as work")
	}
	write(t, filepath.Join(made.StartDir, ".kata.toml"), binding)
	if _, err := NewGit().Remove(t.Context(), lookup); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(made.Path); !os.IsNotExist(err) {
		t.Errorf("the worktree is still there: %v", err)
	}
}

func TestARollbackTakesAwayTheBindingCopyAPersonsOwnHookMade(t *testing.T) {
	repo := repoFixture(t)
	const binding = "project = \"demo\"\n"
	write(t, filepath.Join(repo, ".kata.toml"), binding)
	globalHookCopyingTheBinding(t, os.Getenv("HOME"), strings.TrimSuffix(binding, "\n")+"\n")
	made, _ := ensured(t, repo)
	if err := NewGit().Undo(t.Context(), made); err != nil {
		t.Fatalf("Undo: %v", err)
	}
	if _, err := os.Stat(made.Path); !os.IsNotExist(err) {
		t.Errorf("the worktree is still there: %v", err)
	}
}

func TestAFileOfOtherContentWhereTheBindingBelongsIsWork(t *testing.T) {
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".kata.toml"), "project = \"demo\"\n")
	globalHookCopyingTheBinding(t, os.Getenv("HOME"), "project = \"another\"")
	made, lookup := ensured(t, repo)
	if status, _, err := NewGit().Status(t.Context(), lookup); err != nil || !status.Uncommitted {
		t.Errorf("status %+v, %v: another content at the binding's place is not work", status, err)
	}
	if err := NewGit().Undo(t.Context(), made); err == nil {
		t.Error("Undo took away a file that is not the binding")
	}
}
