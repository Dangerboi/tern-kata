package worktree

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestADetachedBumpOfASubmoduleIsRefusedWhateverIgnoreSettingThePersonHas(t *testing.T) {
	settings := map[string]func(t *testing.T, repo string){
		"diff.ignoreSubmodules": func(t *testing.T, repo string) {
			gitIn(t, repo, "config", "diff.ignoreSubmodules", "all")
		},
		"submodule.mod.ignore": func(t *testing.T, repo string) {
			gitIn(t, repo, "config", "submodule.mod.ignore", "all")
		},
		".gitmodules ignore": func(t *testing.T, repo string) {
			gitIn(t, repo, "config", "-f", ".gitmodules", "submodule.mod.ignore", "all")
			gitIn(t, repo, "add", ".gitmodules")
			gitIn(t, repo, "commit", "-q", "-m", "ignore the submodule")
		},
	}
	for name, set := range settings {
		t.Run(name, func(t *testing.T) {
			repo := repoFixture(t)
			mod := t.TempDir()
			gitIn(t, mod, "init", "-q", "-b", "main")
			write(t, filepath.Join(mod, "m.txt"), "one\n")
			gitIn(t, mod, "add", ".")
			gitIn(t, mod, "commit", "-q", "-m", "one")
			gitIn(t, repo, "-c", "protocol.file.allow=always", "submodule", "add", "-q", mod, "mod")
			gitIn(t, repo, "commit", "-q", "-m", "add the submodule")
			write(t, filepath.Join(mod, "m.txt"), "two\n")
			gitIn(t, mod, "commit", "-q", "-a", "-m", "two")
			bump := gitIn(t, mod, "rev-parse", "HEAD")
			set(t, repo)
			made, lookup := ensured(t, repo)
			gitIn(t, made.Path, "checkout", "-q", "--detach")
			gitIn(t, made.Path, "update-index", "--cacheinfo", "160000,"+bump+",mod")
			gitIn(t, made.Path, "commit", "-q", "-m", "bump the submodule")
			gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
			removalRefusedFor(t, lookup, "1")
		})
	}
}

func TestADetachedSeriesThatUndidItsOwnWorkIsNotCoveredByATipThatReachedMain(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "secret.txt")
	gitIn(t, made.Path, "revert", "--no-edit", "HEAD")
	commitIn(t, made.Path, "feat.txt")
	commitIn(t, repo, "feat.txt")
	removalRefusedFor(t, lookup, "1")
}

func TestADetachedRootCommitStaysCounted(t *testing.T) {
	_, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--orphan", "scratch")
	gitIn(t, made.Path, "rm", "-q", "-rf", ".")
	commitIn(t, made.Path, "root.txt")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	gitIn(t, made.Path, "branch", "-q", "-D", "scratch")
	removalRefusedFor(t, lookup, "1")
}

func TestADetachedMergeCommitStaysCounted(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "a.txt")
	commitIn(t, repo, "m.txt")
	gitIn(t, made.Path, "merge", "-q", "--no-ff", "-m", "merge", "main")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	removalRefusedFor(t, lookup, "2")
}

// bulkDetached leaves a detached worktree with one commit of 300 files, more than one comparison call holds, and main with the same
// files except that the last of them reads differently when different is set.
func bulkDetached(t *testing.T, different bool) (made Result, lookup Lookup) {
	t.Helper()
	repo, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	for i := range 300 {
		write(t, filepath.Join(made.Path, "bulk", fmt.Sprintf("f%03d.txt", i)), "same\n")
		text := "same\n"
		if different && i == 299 {
			text = "other\n"
		}
		write(t, filepath.Join(repo, "bulk", fmt.Sprintf("f%03d.txt", i)), text)
	}
	gitIn(t, made.Path, "add", ".")
	gitIn(t, made.Path, "commit", "-q", "-m", "bulk")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "bulk too")
	return made, lookup
}

func TestADetachedCommitOfMoreFilesThanOneComparisonHoldsIsRemovableWhenMainHasThemAll(t *testing.T) {
	made, lookup := bulkDetached(t, false)
	removable(t, made, lookup)
}

func TestADetachedCommitOfMoreFilesThanOneComparisonHoldsIsRefusedWhenMainDiffersInTheLast(t *testing.T) {
	_, lookup := bulkDetached(t, true)
	removalRefusedFor(t, lookup, "1")
}

// laterChangeFixture makes a commit A of x=1 on a detached HEAD that nothing but the worktree keeps, then puts the worktree back on the
// Issue's branch with a cherry-pick of A (a different commit). It returns A's hash; the caller moves main on and detaches at A again.
func laterChangeFixture(t *testing.T) (repo string, made Result, lookup Lookup, detached string) {
	t.Helper()
	repo, made, lookup = detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	write(t, filepath.Join(made.Path, "x.txt"), "x=1\n")
	gitIn(t, made.Path, "add", "x.txt")
	gitIn(t, made.Path, "commit", "-q", "-m", "A")
	detached = gitIn(t, made.Path, "rev-parse", "HEAD")
	gitIn(t, made.Path, "checkout", "-q", made.Branch)
	gitIn(t, made.Path, "cherry-pick", "-x", detached)
	return repo, made, lookup, detached
}

func TestALaterChangeOnMainLeavesADetachedCommitRemovableWhenTheBranchHoldsItsContent(t *testing.T) {
	repo, made, lookup, detached := laterChangeFixture(t)
	gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
	write(t, filepath.Join(repo, "x.txt"), "x=2\n")
	gitIn(t, repo, "commit", "-q", "-a", "-m", "later")
	gitIn(t, made.Path, "checkout", "-q", "--detach", detached)
	removable(t, made, lookup)
}

func TestALaterChangeOnMainKeepsADetachedCommitWhenTheBranchChangedTheContentToo(t *testing.T) {
	repo, made, lookup, detached := laterChangeFixture(t)
	gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
	write(t, filepath.Join(repo, "x.txt"), "x=2\n")
	gitIn(t, repo, "commit", "-q", "-a", "-m", "later")
	write(t, filepath.Join(made.Path, "x.txt"), "x=3\n")
	gitIn(t, made.Path, "commit", "-q", "-a", "-m", "branch changes it too")
	gitIn(t, made.Path, "checkout", "-q", "--detach", detached)
	removalRefusedFor(t, lookup, "1")
}

// Work a detached series wrote into a file and reverted stays counted when the branch already keeps the commit that made the file: that
// commit is not part of the series' change, so it cannot widen the paths the squash of the branch covers.
func TestAnUndoneSecretOnADetachedSeriesIsRefusedWhenTheBranchKeepsAnEarlierCommit(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	commitIn(t, made.Path, "kept.txt")
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	write(t, filepath.Join(made.Path, "kept.txt"), "hunter2\n")
	gitIn(t, made.Path, "commit", "-q", "-a", "-m", "A")
	gitIn(t, made.Path, "revert", "--no-edit", "HEAD")
	gitIn(t, repo, "merge", "-q", "--squash", made.Branch)
	gitIn(t, repo, "commit", "-q", "-m", "squash")
	removalRefusedFor(t, lookup, "1")
}

// undoneThenMerged leaves a detached HEAD that wrote s.txt, reverted it, and then merged other, a line whose s.txt holds public content;
// the merge brings kept commits in, but the undone work is still held by nothing else.
func undoneThenMerged(t *testing.T, other func(repo string, made Result) string) (repo string, made Result, lookup Lookup) {
	t.Helper()
	repo, made, lookup = detachedFixture(t)
	write(t, filepath.Join(made.Path, "s.txt"), "base\n")
	gitIn(t, made.Path, "add", "s.txt")
	gitIn(t, made.Path, "commit", "-q", "-m", "s")
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	write(t, filepath.Join(made.Path, "s.txt"), "hunter2\n")
	gitIn(t, made.Path, "commit", "-q", "-a", "-m", "A")
	gitIn(t, made.Path, "revert", "--no-edit", "HEAD")
	tip := gitIn(t, made.Path, "rev-parse", "HEAD")
	ref := other(repo, made)
	gitIn(t, made.Path, "checkout", "-q", "--detach", tip)
	gitIn(t, made.Path, "merge", "-q", "--no-ff", "-m", "merge", ref)
	return repo, made, lookup
}

func TestADetachedMergeOfTheBranchDoesNotCoverWorkTheSeriesUndid(t *testing.T) {
	_, _, lookup := undoneThenMerged(t, func(_ string, made Result) string {
		gitIn(t, made.Path, "checkout", "-q", made.Branch)
		write(t, filepath.Join(made.Path, "s.txt"), "public\n")
		gitIn(t, made.Path, "commit", "-q", "-a", "-m", "public")
		return made.Branch
	})
	removalRefusedFor(t, lookup, "3")
}

func TestADetachedMergeOfMainDoesNotCoverWorkTheSeriesUndid(t *testing.T) {
	_, _, lookup := undoneThenMerged(t, func(repo string, made Result) string {
		gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
		write(t, filepath.Join(repo, "s.txt"), "public\n")
		gitIn(t, repo, "commit", "-q", "-a", "-m", "public")
		return "main"
	})
	removalRefusedFor(t, lookup, "2")
}

// A tip with a merge anywhere in its judged history covers nothing, though main holds every file the lines wrote: the first
// line's rewritten file is covered by no series, so its first version counts besides the merge.
func TestADetachedMergeOfTwoLinesWhoseContentMainHoldsIsRefused(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	fork := gitIn(t, made.Path, "rev-parse", "HEAD")
	write(t, filepath.Join(made.Path, "a.txt"), "v1\n")
	gitIn(t, made.Path, "add", "a.txt")
	gitIn(t, made.Path, "commit", "-q", "-m", "a1")
	write(t, filepath.Join(made.Path, "a.txt"), "v2\n")
	gitIn(t, made.Path, "commit", "-q", "-a", "-m", "a2")
	line := gitIn(t, made.Path, "rev-parse", "HEAD")
	gitIn(t, made.Path, "checkout", "-q", "--detach", fork)
	commitIn(t, made.Path, "b.txt")
	gitIn(t, made.Path, "merge", "-q", "--no-ff", "-m", "merge", line)
	commitIn(t, made.Path, "c.txt")
	write(t, filepath.Join(repo, "a.txt"), "v2\n")
	gitIn(t, repo, "add", "a.txt")
	gitIn(t, repo, "commit", "-q", "-m", "a")
	commitIn(t, repo, "b.txt")
	commitIn(t, repo, "c.txt")
	removalRefusedFor(t, lookup, "2")
}

// A commit on top of a detached merge does not let the merged-in commits cover work the series undid.
func TestACommitOnTopOfADetachedMergeDoesNotCoverWorkTheSeriesUndid(t *testing.T) {
	repo, made, lookup := undoneThenMerged(t, func(repo string, made Result) string {
		gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
		write(t, filepath.Join(repo, "s.txt"), "public\n")
		gitIn(t, repo, "commit", "-q", "-a", "-m", "public")
		return "main"
	})
	commitIn(t, made.Path, "c.txt")
	commitIn(t, repo, "c.txt")
	removalRefusedFor(t, lookup, "2")
}
