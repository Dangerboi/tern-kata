package worktree

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/gittest"
)

func commitIn(t *testing.T, dir, name string) {
	t.Helper()
	write(t, filepath.Join(dir, name), name+"\n")
	gitIn(t, dir, "add", name)
	gitIn(t, dir, "commit", "-q", "-m", name)
}

func TestACommitOnADetachedHeadIsUnmergedAndNothingRemovesTheWorktree(t *testing.T) {
	repo := repoFixture(t)
	first, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, first.Path, "checkout", "-q", "--detach")
	commitIn(t, first.Path, "detached.txt")
	lookup := Lookup{Dir: repo, Derived: first.Branch}
	status, ok, err := NewGit().Status(t.Context(), lookup)
	if err != nil || !ok || status.State != "detached" || status.Ahead != 1 || status.Merged {
		t.Fatalf("status %+v, %v, %v: want a detached tree one commit ahead, not merged", status, ok, err)
	}
	if done, err := NewGit().RemoveIfDone(t.Context(), Lookup{Dir: first.Path, Derived: first.Branch}); done || err != nil {
		t.Errorf("RemoveIfDone: %v, %v", done, err)
	}
	if _, err := NewGit().Remove(t.Context(), lookup); err == nil || !strings.Contains(err.Error(), "detached HEAD") {
		t.Errorf("Remove: %v, want a refusal that names the detached HEAD", err)
	}
	if _, err := os.Stat(filepath.Join(first.Path, "detached.txt")); err != nil {
		t.Errorf("the worktree lost its commit's file: %v", err)
	}
}

func TestADetachedWorktreeWithNothingToLoseGoesOnlyWhenAPersonRemovesIt(t *testing.T) {
	repo := repoFixture(t)
	first, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, first.Path, "checkout", "-q", "--detach")
	lookup := Lookup{Dir: repo, Derived: first.Branch}
	status, _, err := NewGit().Status(t.Context(), lookup)
	if err != nil || status.State != "detached" || status.Ahead != 0 || !status.Merged {
		t.Fatalf("status %+v, %v", status, err)
	}
	if done, err := NewGit().RemoveIfDone(t.Context(), Lookup{Dir: first.Path, Derived: first.Branch}); done || err != nil {
		t.Errorf("the cleanup removed a detached worktree: %v, %v", done, err)
	}
	if _, err := NewGit().Remove(t.Context(), lookup); err != nil {
		t.Errorf("Remove: %v", err)
	}
}

// pushedFixture is a repository with a bare origin that has main, and the Issue's worktree whose branch has a commit pushed with -u.
func pushedFixture(t *testing.T) (repo string, made Result) {
	t.Helper()
	repo = repoFixture(t)
	origin := filepath.Join(filepath.Dir(repo), "origin.git")
	gitIn(t, filepath.Dir(repo), "init", "-q", "--bare", origin)
	gitIn(t, repo, "remote", "add", "origin", origin)
	gitIn(t, repo, "push", "-q", "origin", "main")
	made, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	commitIn(t, made.Path, "pushed.txt")
	gitIn(t, made.Path, "push", "-q", "-u", "origin", made.Branch)
	return repo, made
}

func TestABranchPushedWithUpstreamStillMergesIntoTheCheckoutBranchNotItsOwnRemoteBranch(t *testing.T) {
	repo, made := pushedFixture(t)
	if up := gitIn(t, repo, "rev-parse", "--abbrev-ref", made.Branch+"@{upstream}"); up != "origin/"+made.Branch {
		t.Fatalf("the push did not move the upstream: %q", up)
	}
	lookup := Lookup{Dir: repo, WorkBranch: made.Branch}
	status, ok, err := NewGit().Status(t.Context(), lookup)
	if err != nil || !ok || status.Upstream != "main" || status.Ahead != 1 || status.Merged {
		t.Fatalf("status %+v, %v, %v: want upstream main, one commit ahead", status, ok, err)
	}
	req := request(repo)
	req.WorkBranch = made.Branch
	if found, ok := NewGit().Find(t.Context(), req); !ok || found.Upstream != "main" {
		t.Errorf("find %+v, %v", found, ok)
	}
	if again, err := NewGit().Ensure(t.Context(), req); err != nil || again.Upstream != "main" || again.Made {
		t.Errorf("ensure %+v, %v", again, err)
	}
	if done, err := NewGit().RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: made.Branch}); done || err != nil {
		t.Errorf("the cleanup removed a worktree whose commit never reached main: %v, %v", done, err)
	}
	if _, err := os.Stat(made.Path); err != nil {
		t.Errorf("the worktree is gone: %v", err)
	}
	// The person's own remote tracking is left as it is.
	if up := gitIn(t, repo, "rev-parse", "--abbrev-ref", made.Branch+"@{upstream}"); up != "origin/"+made.Branch {
		t.Errorf("the branch tracks %q", up)
	}
	gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
	if status, _, err := NewGit().Status(t.Context(), lookup); err != nil || !status.Merged || status.Ahead != 0 {
		t.Errorf("after the merge: %+v, %v", status, err)
	}
}

func TestABindingInAFolderWithASpaceAndANonASCIILetterIsOursToRemoveAndNotAChange(t *testing.T) {
	repo := repoFixture(t)
	sub := filepath.Join(repo, "my sub", "é")
	write(t, filepath.Join(sub, "file.txt"), "x\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "sub")
	write(t, filepath.Join(sub, ".kata.toml"), "project = \"demo\"\n")
	made, err := NewGit().Ensure(t.Context(), request(sub))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(made.StartDir, ".kata.toml")); err != nil {
		t.Fatalf("no binding copy: %v", err)
	}
	lookup := Lookup{Dir: sub, WorkBranch: made.Branch}
	status, ok, err := NewGit().Status(t.Context(), lookup)
	if err != nil || !ok || status.Uncommitted {
		t.Fatalf("status %+v, %v, %v: the binding copy counts as a change", status, ok, err)
	}
	if done, err := NewGit().RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: made.Branch}); !done || err != nil {
		t.Fatalf("RemoveIfDone: %v, %v", done, err)
	}
	if _, err := os.Stat(made.Path); !os.IsNotExist(err) {
		t.Errorf("the worktree is still there: %v", err)
	}
}

func TestARollbackOfAStartInAFolderWithASpaceTakesItsBindingCopies(t *testing.T) {
	repo := repoFixture(t)
	sub := filepath.Join(repo, "my sub")
	write(t, filepath.Join(sub, ".kata.toml"), "project = \"demo\"\n")
	made, err := NewGit().Ensure(t.Context(), request(sub))
	if err != nil {
		t.Fatal(err)
	}
	if err := NewGit().Undo(t.Context(), made); err != nil {
		t.Fatalf("Undo: %v", err)
	}
	if _, err := os.Stat(made.Path); !os.IsNotExist(err) {
		t.Errorf("the worktree is still there: %v", err)
	}
}

func TestABindingFileThatIsNotACopyThisModuleMadeIsAChangeAndStopsTheRemoval(t *testing.T) {
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".kata.toml"), "project = \"demo\"\n")
	made, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	lookup := Lookup{Dir: repo, WorkBranch: made.Branch}
	for name, edit := range map[string]func(){
		"a new binding file in a subfolder": func() { write(t, filepath.Join(made.Path, "sub", ".kata.toml"), "agent work\n") },
		"an edited copy":                    func() { write(t, filepath.Join(made.Path, ".kata.toml"), "edited\n") },
	} {
		edit()
		status, _, err := NewGit().Status(t.Context(), lookup)
		if err != nil || !status.Uncommitted {
			t.Errorf("%s: status %+v, %v", name, status, err)
		}
		if _, err := NewGit().Remove(t.Context(), lookup); err == nil {
			t.Errorf("%s: the worktree was removed", name)
		}
		if err := NewGit().Undo(t.Context(), made); err == nil {
			t.Errorf("%s: the rollback removed the worktree", name)
		}
		if _, err := os.Stat(made.Path); err != nil {
			t.Fatalf("%s: the worktree is gone: %v", name, err)
		}
		_ = os.Remove(filepath.Join(made.Path, "sub", ".kata.toml"))
		write(t, filepath.Join(made.Path, ".kata.toml"), "project = \"demo\"\n")
	}
}

func TestAWorktreeWithASubmoduleIsNeverRemovedByForce(t *testing.T) {
	repo := repoFixture(t)
	module := filepath.Join(filepath.Dir(repo), "module")
	if err := os.Mkdir(module, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, module, "init", "-q", "-b", "main")
	commitIn(t, module, "m.txt")
	gitIn(t, repo, "-c", "protocol.file.allow=always", "submodule", "add", "-q", module, "mod")
	gitIn(t, repo, "commit", "-q", "-m", "add a submodule")
	made, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, made.Path, "-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init")
	commitIn(t, filepath.Join(made.Path, "mod"), "unpushed.txt")
	lookup := Lookup{Dir: repo, WorkBranch: made.Branch}
	if _, err := NewGit().Remove(t.Context(), lookup); err == nil {
		t.Fatal("a worktree with an initialized submodule was removed")
	}
	if _, err := os.Stat(filepath.Join(made.Path, "mod", "unpushed.txt")); err != nil {
		t.Errorf("the submodule's commit is gone: %v", err)
	}
}

func TestAHookThatSaysFatalAndFailsDoesNotLeaveTheWorktreeToTheNextStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	for name, body := range map[string]string{
		"a hook that prints fatal:":            "#!/bin/sh\necho 'fatal: the hook refuses' >&2\nexit 1\n",
		"a hook that writes a file then fails": "#!/bin/sh\necho scratch > hook-made.txt\necho 'hook said no' >&2\nexit 1\n",
	} {
		repo := repoFixture(t)
		write(t, filepath.Join(repo, ".kata.toml"), "project = \"demo\"\n")
		hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
		write(t, hook, body)
		if err := os.Chmod(hook, 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := NewGit().Ensure(t.Context(), request(repo))
		if err == nil || !(strings.Contains(err.Error(), "the hook refuses") || strings.Contains(err.Error(), "hook said no")) {
			t.Fatalf("%s: error %v, want the hook's words", name, err)
		}
		if list := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
			t.Errorf("%s: the failed start left a worktree:\n%s", name, list)
		}
		if left := gitIn(t, repo, "branch", "--list", "omp/*"); left != "" {
			t.Errorf("%s: the failed start left a branch: %q", name, left)
		}
		if err := os.Remove(hook); err != nil {
			t.Fatal(err)
		}
		again, err := NewGit().Ensure(t.Context(), request(repo))
		if err != nil || !again.Made {
			t.Fatalf("%s: the next start: %+v, %v", name, again, err)
		}
		if _, err := os.Stat(filepath.Join(again.StartDir, ".kata.toml")); err != nil {
			t.Errorf("%s: the next start's worktree has no binding copy: %v", name, err)
		}
	}
}

func TestAKilledAddThatLeftALockedWorktreeIsRolledBack(t *testing.T) {
	repo := repoFixture(t)
	const branch = "omp/ab12-make-the-worktree-tracer"
	path := filepath.Join(filepath.Dir(repo), "demo-worktrees", "omp-ab12-make-the-worktree-tracer")
	gitIn(t, repo, "worktree", "add", "-q", "--lock", "--reason", "initializing", "-b", branch, path)
	if live, err := NewGit().live(t.Context(), repo, path); !live || err != nil {
		t.Fatal("the fixture's worktree is not listed")
	}
	if err := NewGit().discard(t.Context(), repo, path, branch, "main", true); err != nil {
		t.Fatalf("discard: %v", err)
	}
	if list := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Errorf("worktrees:\n%s", list)
	}
	if left := gitIn(t, repo, "branch", "--list", "omp/*"); left != "" {
		t.Errorf("branch left: %q", left)
	}
}

func TestAStatusLineWithAPathGitQuotesIsReadWhole(t *testing.T) {
	got := parseStatus("?? a b/é.txt\x00R  new name\x00old name\x00 M plain\x00")
	want := []change{{"??", "a b/é.txt"}, {"R ", "new name"}, {" M", "plain"}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d: %v, want %v", i, got[i], want[i])
		}
	}
}

func TestTwoRepositoriesWithOneFolderNameGetTheirOwnFolderInASharedWorktreeDir(t *testing.T) {
	first, second := repoFixture(t), repoFixture(t)
	if filepath.Base(first) != filepath.Base(second) {
		t.Fatal("the fixtures differ in name")
	}
	shared := filepath.Join(t.TempDir(), "shared")
	var folders []string
	for i, repo := range []string{first, second} {
		// Two Issues that happen to have one branch name, each in its own repository.
		req := request(repo)
		req.IssueUID = fmt.Sprintf("%s-%d", issueUID, i)
		req.WorktreeDir, req.WorktreeDirShared = shared, true
		got, err := NewGit().Ensure(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		folders = append(folders, filepath.Dir(got.Path))
	}
	if folders[0] == folders[1] {
		t.Errorf("both repositories use %s", folders[0])
	}
}

func TestAnUntrackedFileIsWorkWhateverTheShowUntrackedFilesSettingSays(t *testing.T) {
	home := gittest.Isolate(t)
	write(t, filepath.Join(home, ".gitconfig"), "[status]\n\tshowUntrackedFiles = no\n")
	repo := repoFixture(t)
	made, lookup := ensured(t, repo)
	write(t, filepath.Join(made.Path, "wip.txt"), "wip\n")
	if _, err := NewGit().Remove(t.Context(), lookup); err == nil || !strings.Contains(err.Error(), "wip.txt") {
		t.Errorf("Remove = %v, want a refusal naming the untracked file", err)
	}
	if done, err := NewGit().RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: made.Branch}); done || err != nil {
		t.Errorf("RemoveIfDone = %v, %v", done, err)
	}
	if err := NewGit().Undo(t.Context(), made); err == nil {
		t.Error("the rollback removed a worktree with an untracked file")
	}
	if _, err := os.Stat(filepath.Join(made.Path, "wip.txt")); err != nil {
		t.Errorf("the untracked file is gone: %v", err)
	}
}

func TestABranchPushedWithUpstreamIsKeptWhileTheBaseLacksItsCommitsAndDeletedOnceItHasThem(t *testing.T) {
	repo, made := pushedFixture(t)
	lookup := Lookup{Dir: repo, WorkBranch: made.Branch}
	removed, err := NewGit().Remove(t.Context(), lookup)
	if err != nil || !removed.BranchKept {
		t.Fatalf("Remove = %+v, %v; want the branch kept: main lacks its commit although origin has it", removed, err)
	}
	if _, err := os.Stat(made.Path); !os.IsNotExist(err) {
		t.Errorf("the worktree is still there: %v", err)
	}
	if kept := gitIn(t, repo, "branch", "--list", made.Branch); kept == "" {
		t.Fatal("the branch was deleted although main lacks its commit")
	}

	again, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "merge", "-q", "--ff-only", again.Branch)
	if removed, err := NewGit().Remove(t.Context(), lookup); err != nil || removed.BranchKept {
		t.Fatalf("Remove after the merge = %+v, %v", removed, err)
	}
	if left := gitIn(t, repo, "branch", "--list", made.Branch); left != "" {
		t.Errorf("the merged branch is still there: %q", left)
	}
}

func TestAFinishedWorktreeWhoseBranchWasPushedWithUpstreamAndMergedIsRemovedWithItsBranch(t *testing.T) {
	repo, made := pushedFixture(t)
	gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
	if done, err := NewGit().RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: made.Branch}); !done || err != nil {
		t.Fatalf("RemoveIfDone = %v, %v", done, err)
	}
	if left := gitIn(t, repo, "branch", "--list", made.Branch); left != "" {
		t.Errorf("the branch is still there: %q", left)
	}
}

// switchedFixture is a repository whose primary checkout has main, a linked worktree "demo-other" that is the Issue's checkout (the
// Project folder), and the Issue's worktree made from it, with the Issue's branch checked out nowhere.
func switchedFixture(t *testing.T) (repo, linked string, made Result) {
	t.Helper()
	repo = repoFixture(t)
	linked = filepath.Join(filepath.Dir(repo), "demo-other")
	gitIn(t, repo, "worktree", "add", "-q", "-b", "other", linked)
	made, err := NewGit().Ensure(t.Context(), request(linked))
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	return repo, linked, made
}

func TestACleanupNeverRemovesThePersonsOwnLinkedWorktreeThatHasTheIssuesBranchNow(t *testing.T) {
	repo, linked, made := switchedFixture(t)
	gitIn(t, linked, "checkout", "-q", made.Branch)
	if done, err := NewGit().RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: made.Branch}); done || err != nil {
		t.Errorf("RemoveIfDone = %v, %v; want the detached worktree left", done, err)
	}
	if _, err := NewGit().Remove(t.Context(), Lookup{Dir: linked, WorkBranch: made.Branch, Path: linked}); err == nil {
		t.Error("Shift+W removed the Project folder's own worktree")
	}
	for _, path := range []string{linked, made.Path, repo} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s is gone: %v", path, err)
		}
	}
	if on := gitIn(t, linked, "symbolic-ref", "--short", "HEAD"); on != made.Branch {
		t.Errorf("the person's worktree is on %q", on)
	}
}

func TestARemovalNeverTakesThePrimaryCheckoutThatHasTheIssuesBranchNow(t *testing.T) {
	repo, linked, made := switchedFixture(t)
	gitIn(t, repo, "checkout", "-q", made.Branch)
	if _, err := NewGit().Remove(t.Context(), Lookup{Dir: linked, WorkBranch: made.Branch, Path: repo}); err == nil {
		t.Error("Remove took the primary checkout")
	}
	if _, err := os.Stat(repo); err != nil {
		t.Errorf("the primary checkout is gone: %v", err)
	}
}

func TestAHookThatPrintsFatalAndExitsWith128StillLeavesNothingBehind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	repo := repoFixture(t)
	hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	write(t, hook, "#!/bin/sh\necho 'fatal: the hook refuses' >&2\nexit 128\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := NewGit().Ensure(t.Context(), request(repo)); err == nil || !strings.Contains(err.Error(), "the hook refuses") {
		t.Fatalf("error %v, want the hook's words", err)
	}
	if list := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Errorf("the failed start left a worktree:\n%s", list)
	}
	if left := gitIn(t, repo, "branch", "--list", "omp/*"); left != "" {
		t.Errorf("the failed start left a branch: %q", left)
	}
}

func TestARefusedAddLeavesWhatWasAtThePathAlone(t *testing.T) {
	repo := repoFixture(t)
	path := filepath.Join(filepath.Dir(repo), "demo-worktrees", "omp-ab12-make-the-worktree-tracer")
	write(t, filepath.Join(path, "theirs.txt"), "not a worktree\n")
	if _, err := NewGit().Ensure(t.Context(), request(repo)); err == nil {
		t.Fatal("the start went on over a folder that is in the way")
	}
	if _, err := os.Stat(filepath.Join(path, "theirs.txt")); err != nil {
		t.Errorf("the folder's file is gone: %v", err)
	}
	if left := gitIn(t, repo, "branch", "--list", "omp/*"); left != "" {
		t.Errorf("the failed start left a branch: %q", left)
	}
}

func TestAnAddThatTheDeadlineStopsIsRolledBackAndTheRefusalSaysSo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	repo := repoFixture(t)
	hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	write(t, hook, "#!/bin/sh\nexec sleep 30\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	old := treeTimeout
	treeTimeout = time.Second
	t.Cleanup(func() { treeTimeout = old })
	_, err := NewGit().Ensure(t.Context(), request(repo))
	if err == nil || !strings.Contains(err.Error(), "did not finish within 1s") {
		t.Fatalf("error %v, want the deadline named", err)
	}
	if list := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Errorf("the stopped start left a worktree:\n%s", list)
	}
	if left := gitIn(t, repo, "branch", "--list", "omp/*"); left != "" {
		t.Errorf("the stopped start left a branch: %q", left)
	}
}

func TestACancelledStartStillRollsBackTheWorktreeItsAddMade(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	repo := repoFixture(t)
	hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	write(t, hook, "#!/bin/sh\nexec sleep 30\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := NewGit().Ensure(ctx, request(repo)); err == nil {
		t.Fatal("the start finished")
	}
	if list := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Errorf("the cancelled start left a worktree:\n%s", list)
	}
}

func TestABranchWithoutARecordedBaseIsNotMergedWhateverTheCheckoutHasOut(t *testing.T) {
	repo := repoFixture(t)
	made, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{baseKey, "remote", "merge"} {
		gitIn(t, repo, "config", "--unset", "branch."+made.Branch+"."+key)
	}
	lookup := Lookup{Dir: repo, Derived: made.Branch}
	status, ok, err := NewGit().Status(t.Context(), lookup)
	if err != nil || !ok || status.Upstream != "" || status.Merged {
		t.Fatalf("status %+v, %v, %v: want no base and not merged", status, ok, err)
	}
	removed, err := NewGit().Remove(t.Context(), lookup)
	if err != nil || !removed.BranchKept {
		t.Fatalf("Remove: %+v, %v; want the branch kept", removed, err)
	}
	if gitIn(t, repo, "branch", "--list", made.Branch) == "" {
		t.Error("the branch was deleted although nothing showed it merged")
	}
}

func TestAHandMadeWorktreeNoStartHasAdoptedIsNotMerged(t *testing.T) {
	repo := repoFixture(t)
	path := filepath.Join(filepath.Dir(repo), "demo-worktrees", "omp-ab12-make-the-worktree-tracer")
	gitIn(t, repo, "worktree", "add", "-q", "-b", issueBranch, path)
	status, ok, err := NewGit().Status(t.Context(), Lookup{Dir: repo, Derived: issueBranch})
	if err != nil || !ok || status.Upstream != "" || status.Merged {
		t.Fatalf("status %+v, %v, %v: want no base and not merged", status, ok, err)
	}
}

func TestADetachedWorktreeWhoseBranchHasUnmergedCommitsIsNotMerged(t *testing.T) {
	repo := repoFixture(t)
	made, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	commitIn(t, made.Path, "on-branch.txt")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	status, ok, err := NewGit().Status(t.Context(), Lookup{Dir: repo, Derived: made.Branch})
	if err != nil || !ok || status.State != "detached" || status.Ahead != 1 || status.Merged {
		t.Errorf("status %+v, %v, %v: want a detached tree whose branch is one commit ahead, not merged", status, ok, err)
	}
}

func TestRemoveRefusesADetachedWorktreeWhoseHeadReflogHoldsCommitsNothingElseKeeps(t *testing.T) {
	repo := repoFixture(t)
	made, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "detached.txt")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	lookup := Lookup{Dir: repo, Derived: made.Branch}
	if _, err := NewGit().Remove(t.Context(), lookup); err == nil || !strings.Contains(err.Error(), "reflog") {
		t.Errorf("Remove: %v, want a refusal that names the reflog", err)
	}
	if _, err := os.Stat(made.Path); err != nil {
		t.Errorf("the worktree is gone: %v", err)
	}
}
