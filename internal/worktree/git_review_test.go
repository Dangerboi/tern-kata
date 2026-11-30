package worktree

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// detachedFixture is a repository with the Issue worktree a start made in it.
func detachedFixture(t *testing.T) (repo string, made Result, lookup Lookup) {
	t.Helper()
	repo = repoFixture(t)
	made, lookup = ensured(t, repo)
	return repo, made, lookup
}

func TestADetachedWorktreeWhoseBranchWasAmendedAndMergedBeforeTheDetachIsRemoved(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	commitIn(t, made.Path, "work.txt")
	write(t, filepath.Join(made.Path, "work.txt"), "amended\n")
	gitIn(t, made.Path, "commit", "-q", "-a", "--amend", "-m", "work")
	gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	status, ok, err := NewGit().Status(t.Context(), lookup)
	if err != nil || !ok || !status.Merged || status.State != "detached" {
		t.Fatalf("status %+v, %v, %v: want a merged detached tree", status, ok, err)
	}
	if _, err := NewGit().Remove(t.Context(), lookup); err != nil {
		t.Fatalf("Remove: %v; the amended commit the branch no longer has is not a commit made while detached", err)
	}
	if _, err := os.Stat(made.Path); !os.IsNotExist(err) {
		t.Errorf("the worktree is still there: %v", err)
	}
}

func TestACommitMadeWhileDetachedStillRefusesAfterAnAmendOnTheBranchAndAfterAnotherSwitch(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	commitIn(t, made.Path, "work.txt")
	gitIn(t, made.Path, "commit", "-q", "--amend", "-m", "work again")
	gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "detached.txt")
	// Back on the branch and detached again: the commit of the first detached time is on no branch still.
	gitIn(t, made.Path, "checkout", "-q", made.Branch)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	if _, err := NewGit().Remove(t.Context(), lookup); err == nil || !strings.Contains(err.Error(), "1 commits") {
		t.Errorf("Remove: %v, want a refusal for the one commit made while detached", err)
	}
	if _, err := os.Stat(made.Path); err != nil {
		t.Errorf("the worktree is gone: %v", err)
	}
}

func TestDetachedCommitsAreThoseOfTheTimeHeadHadNoBranch(t *testing.T) {
	const branch = "omp/x"
	// Newest first: four was made detached; HEAD left the branch for two; one and two were made on the branch; HEAD came back to the
	// branch from a detached HEAD, where nine was made; the checkout of a commit made none.
	log := strings.Join([]string{
		"d4\tcommit: four",
		"d3\tcheckout: moving from omp/x to d2",
		"c2\tcommit (amend): two",
		"c1\tcommit: one",
		"d0\tcheckout: moving from d0 to omp/x",
		"b9\tcommit: nine",
		"b0\tcheckout: moving from main to d0",
	}, "\n")
	if got := detachedCommits(log, branch); got != "d4\nb9\n" {
		t.Errorf("detachedCommits = %q, want the two commits made while detached", got)
	}
}

func TestACommitHistoryThatNeedsMoreThanAnArgvHoldsIsCountedThroughStdin(t *testing.T) {
	repo := repoFixture(t)
	head := gitIn(t, repo, "rev-parse", "HEAD")
	g := NewGit()
	got, err := g.countRevs(t.Context(), repo, strings.NewReader(strings.Repeat(head+"\n", 5000)), "HEAD")
	if err != nil || got != 1 {
		t.Errorf("countRevs = %d, %v, want 1", got, err)
	}
}

func TestACountSurvivesAFileNamedLikeTheBaseOrTheBranch(t *testing.T) {
	repo := repoFixture(t)
	write(t, filepath.Join(repo, "main"), "a binary named like the base\n")
	gitIn(t, repo, "add", "main")
	gitIn(t, repo, "commit", "-q", "-m", "a file named main")
	made, lookup := ensured(t, repo)
	if status, ok, err := NewGit().Status(t.Context(), lookup); err != nil || !ok || !status.Merged {
		t.Fatalf("Status = %+v, %v, %v, want a merged worktree", status, ok, err)
	}
	removed, err := NewGit().Remove(t.Context(), lookup)
	if err != nil || removed.BranchKept {
		t.Fatalf("Remove = %+v, %v, want the worktree and its branch gone", removed, err)
	}
	if left := gitIn(t, repo, "branch", "--list", made.Branch); left != "" {
		t.Errorf("the branch is still there: %q", left)
	}
}

func TestAStatusOnADetachedWorktreeWhoseBranchRefIsGoneCountsHeadAlone(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	gitIn(t, repo, "update-ref", "-d", "refs/heads/"+made.Branch)
	status, ok, err := NewGit().Status(t.Context(), lookup)
	if err != nil || !ok || status.State != "detached" || status.Ahead != 0 {
		t.Errorf("Status = %+v, %v, %v, want a detached tree with nothing ahead", status, ok, err)
	}
}

func TestAFindOfAWorktreeWithNoRecordedBaseNamesTheBranchTheCheckoutHasOut(t *testing.T) {
	repo, made, _ := detachedFixture(t)
	for _, key := range []string{baseKey, "remote", "merge"} {
		gitIn(t, repo, "config", "--unset", "branch."+made.Branch+"."+key)
	}
	found, ok := NewGit().Find(t.Context(), request(repo))
	if !ok || found.Upstream != "main" {
		t.Fatalf("Find = %+v, %v, want the upstream main", found, ok)
	}
	// Reading changes nothing: the card still says there is no base.
	if status, _, _ := NewGit().Status(t.Context(), Lookup{Dir: repo, Derived: made.Branch}); status.Upstream != "" || status.Merged {
		t.Errorf("Status = %+v, want no base and not merged", status)
	}
}

// otherRepoFixture is a second repository "other" beside repo, on main.
func otherRepoFixture(t *testing.T, repo string) string {
	t.Helper()
	other := filepath.Join(filepath.Dir(repo), "other")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, other, "init", "-q", "-b", "main")
	gitIn(t, other, "commit", "-q", "--allow-empty", "-m", "first")
	return other
}

func TestAnotherIssueWithTheSameBranchNameInAnotherRepositoryNeverTakesTheWorktree(t *testing.T) {
	repo, made, _ := detachedFixture(t)
	other := otherRepoFixture(t, repo)
	const stranger = "01HZSTRANGER"
	if found, ok := NewGit().Find(t.Context(), Request{Dir: other, WorkBranch: made.Branch, IssueUID: stranger}); ok {
		t.Errorf("Find = %+v, want none for another Issue", found)
	}
	if _, err := NewGit().Ensure(t.Context(), Request{Dir: other, WorkBranch: made.Branch, IssueUID: stranger}); err != nil {
		t.Fatal(err)
	}
	if got, _ := filepath.EvalSymlinks(made.Path); gitIn(t, repo, "worktree", "list", "--porcelain") == "" || got == "" {
		t.Fatal("repo lost its worktree list")
	}
	lookup := Lookup{Dir: other, WorkBranch: made.Branch, IssueUID: stranger}
	removed, err := NewGit().Remove(t.Context(), lookup)
	if err != nil {
		t.Fatalf("Remove = %+v, %v", removed, err)
	}
	if _, err := os.Stat(made.Path); err != nil {
		t.Errorf("the first Issue's worktree is gone: %v", err)
	}
	if gitIn(t, repo, "branch", "--list", made.Branch) == "" {
		t.Error("the first Issue's branch is gone")
	}
}

func TestAMarkerWithoutTheIssueIsTakenOnlyInTheIssuesOwnRepository(t *testing.T) {
	repo := repoFixture(t)
	req := request(repo)
	req.WorktreeDir = t.TempDir()
	made, err := NewGit().Ensure(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	marker := gitIn(t, made.Path, "rev-parse", "--path-format=absolute", "--git-path", branchMarkerName)
	if err := os.WriteFile(marker, []byte(made.Branch+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The repository's own folder for the branch is elsewhere now: only the marker finds it.
	own := request(repo)
	own.WorktreeDir = t.TempDir()
	if found, ok := NewGit().Find(t.Context(), own); !ok || found.Path != made.Path {
		t.Errorf("Find in the own repository = %+v, %v, want %s", found, ok, made.Path)
	}
	other := otherRepoFixture(t, repo)
	moved := Request{Dir: other, WorkBranch: made.Branch, IssueUID: issueUID, Placement: Placement{WorktreeDir: req.WorktreeDir}}
	if found, ok := NewGit().Find(t.Context(), moved); ok {
		t.Errorf("Find from another repository = %+v, want none for a marker that names no Issue", found)
	}
	// A Shift start in the own repository writes the Issue into the marker, and the other repository then finds it.
	if _, err := NewGit().Ensure(t.Context(), own); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(marker); strings.Fields(string(text))[1] != issueUID {
		t.Errorf("marker = %q, want the Issue %s", text, issueUID)
	}
	if found, ok := NewGit().Find(t.Context(), moved); !ok || found.Path != made.Path {
		t.Errorf("Find from another repository = %+v, %v, want %s", found, ok, made.Path)
	}
	entries, _ := filepath.Glob(marker + ".*")
	if len(entries) != 0 {
		t.Errorf("temporary files left beside the marker: %v", entries)
	}
}

func TestAWorktreeOfTheIssuesOwnRepositoryIsNeverItsStray(t *testing.T) {
	repo, made, _ := detachedFixture(t)
	if got, ok := NewGit().strayWorktree(t.Context(), repo, made.Branch, "", issueUID); ok {
		t.Errorf("strayWorktree = %+v, want none: the worktree is the repository's own", got)
	}
}

func TestAShiftStartOnAnIssueMovedToAnotherRepositoryUsesItsWorktreeAndMakesNoSecondOne(t *testing.T) {
	repo := repoFixture(t)
	write(t, filepath.Join(repo, "sub", ".kata.toml"), "project = 'one'\n")
	req := request(repo)
	req.Dir = filepath.Join(repo, "sub")
	made, err := NewGit().Ensure(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	other := otherRepoFixture(t, repo)
	deep := filepath.Join(other, "deep")
	if err := os.Mkdir(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	moved := Request{Dir: deep, WorkBranch: made.Branch, IssueUID: issueUID}
	found, ok := NewGit().Find(t.Context(), moved)
	if !ok || found.StartDir != made.StartDir {
		t.Errorf("Find = %+v, %v, want the start folder %s that exists in the worktree", found, ok, made.StartDir)
	}
	got, err := NewGit().Ensure(t.Context(), moved)
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != made.Path || got.Made || got.Checkout != repo || got.Upstream != "main" || got.StartDir != made.StartDir {
		t.Errorf("Ensure = %+v, want the worktree %s of %s, not made, start folder %s", got, made.Path, repo, made.StartDir)
	}
	if list := gitIn(t, other, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Errorf("the other repository made a worktree:\n%s", list)
	}
	if left := gitIn(t, other, "branch", "--list", made.Branch); left != "" {
		t.Errorf("the other repository made the branch: %q", left)
	}
}

func TestAStrayWorktreeWithoutABindingCopyStartsTheAgentAtItsRoot(t *testing.T) {
	repo, made, _ := detachedFixture(t)
	other := otherRepoFixture(t, repo)
	deep := filepath.Join(other, "deep")
	if err := os.Mkdir(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	found, ok := NewGit().Find(t.Context(), Request{Dir: deep, WorkBranch: made.Branch, IssueUID: issueUID})
	if !ok || found.StartDir != made.Path {
		t.Errorf("Find = %+v, %v, want the start folder %s", found, ok, made.Path)
	}
	if _, err := NewGit().Remove(t.Context(), Lookup{Dir: deep, WorkBranch: made.Branch, IssueUID: issueUID, Path: filepath.Join(made.Path, "nope")}); !errors.Is(err, ErrNoWorktree) {
		t.Errorf("Remove of another folder = %v, want ErrNoWorktree", err)
	}
}
