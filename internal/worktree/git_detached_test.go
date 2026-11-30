package worktree

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitWith runs git in dir as gitIn does, with extra environment, and returns the error instead of failing: a rebase that stops on a
// conflict is the point of some tests.
func gitWith(t *testing.T, dir string, env []string, args ...string) error {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Dana", "-c", "user.email=dana@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	_, err := cmd.CombinedOutput()
	return err
}

func removalRefusedFor(t *testing.T, lookup Lookup, commits string) {
	t.Helper()
	if status, ok, err := NewGit().Status(t.Context(), lookup); err != nil || !ok || status.Merged {
		t.Errorf("Status = %+v, %v, %v, want a tree that is not merged", status, ok, err)
	}
	if _, err := NewGit().Remove(t.Context(), lookup); err == nil || !strings.Contains(err.Error(), commits+" commits") {
		t.Errorf("Remove: %v, want a refusal for %s commits", err, commits)
	}
}

func removable(t *testing.T, made Result, lookup Lookup) {
	t.Helper()
	if status, ok, err := NewGit().Status(t.Context(), lookup); err != nil || !ok || !status.Merged {
		t.Fatalf("Status = %+v, %v, %v, want a merged tree", status, ok, err)
	}
	if _, err := NewGit().Remove(t.Context(), lookup); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(made.Path); !os.IsNotExist(err) {
		t.Errorf("the worktree is still there: %v", err)
	}
}

func TestAFixupSquashedOnTheBranchThenMergedIsRemovableAfterTheDetach(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	commitIn(t, made.Path, "one.txt")
	commitIn(t, made.Path, "two.txt")
	gitIn(t, made.Path, "commit", "-q", "--allow-empty", "--fixup", "HEAD~1")
	if err := gitWith(t, made.Path, []string{"GIT_SEQUENCE_EDITOR=true", "GIT_EDITOR=true"}, "rebase", "-i", "--autosquash", "main"); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	removable(t, made, lookup)
}

func TestACommitMadeDetachedStaysCountedThroughAForcedRebaseOfMain(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	commitIn(t, repo, "base.txt")
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "mine.txt")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	gitIn(t, made.Path, "rebase", "--force-rebase", "HEAD~1")
	removalRefusedFor(t, lookup, "1")
}

// conflictingDetachedWork leaves a detached worktree with a commit of its own that conflicts with a commit of main.
func conflictingDetachedWork(t *testing.T) (repo string, made Result, lookup Lookup) {
	t.Helper()
	repo, made, lookup = detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	write(t, filepath.Join(made.Path, "f.txt"), "mine\n")
	gitIn(t, made.Path, "add", "f.txt")
	gitIn(t, made.Path, "commit", "-q", "-m", "mine")
	write(t, filepath.Join(repo, "f.txt"), "theirs\n")
	gitIn(t, repo, "add", "f.txt")
	gitIn(t, repo, "commit", "-q", "-m", "theirs")
	return repo, made, lookup
}

func TestADetachedCommitSurvivesARebaseThatConflictedAndWasQuit(t *testing.T) {
	_, made, lookup := conflictingDetachedWork(t)
	if err := gitWith(t, made.Path, nil, "rebase", "main"); err == nil {
		t.Fatal("the rebase did not conflict")
	}
	gitIn(t, made.Path, "rebase", "--quit")
	gitIn(t, made.Path, "checkout", "-q", "-f", "--detach", "main")
	removalRefusedFor(t, lookup, "1")
}

func TestADetachedCommitSurvivesAPullRebaseThatConflictedAndWasQuit(t *testing.T) {
	repo, made, lookup := conflictingDetachedWork(t)
	if err := gitWith(t, made.Path, nil, "pull", "--rebase", repo, "main"); err == nil {
		t.Fatal("the pull did not conflict")
	}
	gitIn(t, made.Path, "rebase", "--quit")
	gitIn(t, made.Path, "checkout", "-q", "-f", "--detach", "main")
	removalRefusedFor(t, lookup, "1")
}

func TestAMessageOnlyAmendWhileDetachedIsMergedWhateverDiffSettingsThePersonHas(t *testing.T) {
	for name, config := range map[string]string{
		"noprefix": "[diff]\n\tnoprefix = true\n",
		"context":  "[diff]\n\tcontext = 5\n",
		"colour":   "[color]\n\tui = always\n",
		"mnemonic": "[diff]\n\tmnemonicPrefix = true\n",
	} {
		t.Run(name, func(t *testing.T) {
			repo := repoFixture(t)
			var lines strings.Builder
			for i := range 30 {
				lines.WriteString("line " + string(rune('a'+i%26)) + "\n")
			}
			write(t, filepath.Join(repo, "long.txt"), lines.String())
			gitIn(t, repo, "add", "long.txt")
			gitIn(t, repo, "commit", "-q", "-m", "long")
			made, lookup := ensured(t, repo)
			write(t, filepath.Join(os.Getenv("HOME"), ".gitconfig"), config)
			gitIn(t, made.Path, "checkout", "-q", "--detach")
			write(t, filepath.Join(made.Path, "long.txt"), strings.Replace(lines.String(), "line k\n", "changed\n", 1))
			gitIn(t, made.Path, "commit", "-q", "-a", "-m", "edit")
			gitIn(t, made.Path, "commit", "-q", "--amend", "-m", "edit, reworded")
			gitIn(t, repo, "merge", "-q", "--ff-only", gitIn(t, made.Path, "rev-parse", "HEAD"))
			removable(t, made, lookup)
		})
	}
}

func TestAMessageOnlyAmendOnTheBranchBeforeTheDetachIsRemovableAfterTheMerge(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	commitIn(t, made.Path, "work.txt")
	gitIn(t, made.Path, "commit", "-q", "--amend", "-m", "work, reworded")
	gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	removable(t, made, lookup)
}

func TestACommitDetachedThenLeftBehindByCheckoutOfMainIsRefused(t *testing.T) {
	_, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "mine.txt")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	removalRefusedFor(t, lookup, "1")
}

func TestAQuitRebaseBegunOnTheBranchThenACommitThenTheDetachIsRefused(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	write(t, filepath.Join(made.Path, "f.txt"), "mine\n")
	gitIn(t, made.Path, "add", "f.txt")
	gitIn(t, made.Path, "commit", "-q", "-m", "mine")
	write(t, filepath.Join(repo, "f.txt"), "theirs\n")
	gitIn(t, repo, "add", "f.txt")
	gitIn(t, repo, "commit", "-q", "-m", "theirs")
	if err := gitWith(t, made.Path, nil, "rebase", "main"); err == nil {
		t.Fatal("the rebase did not conflict")
	}
	gitIn(t, made.Path, "rebase", "--quit")
	gitIn(t, made.Path, "checkout", "-q", "-f", "--detach", "HEAD")
	commitIn(t, made.Path, "after.txt")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	// The rebased-away commit is on the branch, which keeps it; the commit made after the quit is on no branch.
	removalRefusedFor(t, lookup, "1")
}

func TestADetachOfTheBranchThenACommitThenADetachOfMainIsRefused(t *testing.T) {
	_, made, lookup := detachedFixture(t)
	commitIn(t, made.Path, "one.txt")
	gitIn(t, made.Path, "switch", "-q", "--detach", made.Branch)
	commitIn(t, made.Path, "two.txt")
	gitIn(t, made.Path, "switch", "-q", "--detach", "main")
	removalRefusedFor(t, lookup, "1")
}

func TestAWorktreeMadeDetachedThenACommitThenABranchIsNotMerged(t *testing.T) {
	_, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "mine.txt")
	gitIn(t, made.Path, "switch", "-q", "-C", made.Branch, "main")
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	if status, ok, err := NewGit().Status(t.Context(), lookup); err != nil || !ok || status.Merged || status.Ahead != 1 {
		t.Errorf("Status = %+v, %v, %v, want a detached tree with 1 commit that is not merged", status, ok, err)
	}
}

func TestSquashedDetachedCommitsThenFastForwardMergedAreRemovable(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "one.txt")
	commitIn(t, made.Path, "two.txt")
	gitIn(t, made.Path, "reset", "-q", "--soft", "main")
	gitIn(t, made.Path, "commit", "-q", "-m", "squashed")
	gitIn(t, repo, "merge", "-q", "--ff-only", gitIn(t, made.Path, "rev-parse", "HEAD"))
	// Each commit before the squash has its change in the squash.
	removable(t, made, lookup)
}

func TestAContentAmendWhileDetachedThatNeverReachedBaseIsRefused(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "work.txt")
	write(t, filepath.Join(made.Path, "work.txt"), "amended\n")
	gitIn(t, made.Path, "commit", "-q", "-a", "--amend", "-m", "work")
	gitIn(t, repo, "merge", "-q", "--ff-only", gitIn(t, made.Path, "rev-parse", "HEAD"))
	removalRefusedFor(t, lookup, "1")
}

// detachedAtUnreferencedChild leaves the worktree on a detached HEAD at c, whose parent a is on no ref and which no reflog entry names,
// and returns c.
func detachedAtUnreferencedChild(t *testing.T, made Result) string {
	t.Helper()
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "a.txt")
	commitIn(t, made.Path, "c.txt")
	c := gitIn(t, made.Path, "rev-parse", "HEAD")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	gitIn(t, made.Path, "reflog", "expire", "--expire=now", "--expire-unreachable=now", "HEAD")
	gitIn(t, made.Path, "merge", "-q", "--ff-only", c)
	return c
}

func TestAnUnreferencedParentOfAFastForwardedDetachedCommitIsRefused(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	c := detachedAtUnreferencedChild(t, made)
	gitIn(t, repo, "cherry-pick", c)
	removalRefusedFor(t, lookup, "1")
}

func TestADetachedCommitWhoseReflogExpiredIsRefused(t *testing.T) {
	_, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "a.txt")
	gitIn(t, made.Path, "commit", "-q", "--allow-empty", "-m", "empty")
	gitIn(t, made.Path, "reflog", "expire", "--expire=now", "--expire-unreachable=now", "HEAD")
	removalRefusedFor(t, lookup, "1")
}

func TestADetachedCommitIsRefusedWhenGitWritesNoReflog(t *testing.T) {
	repo := repoFixture(t)
	gitIn(t, repo, "config", "core.logAllRefUpdates", "false")
	made, lookup := ensured(t, repo)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "a.txt")
	gitIn(t, made.Path, "commit", "-q", "--allow-empty", "-m", "empty")
	removalRefusedFor(t, lookup, "1")
}

func TestACommitAMergeDriverCouldHaveDroppedStaysCounted(t *testing.T) {
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".gitattributes"), "notes.txt merge=keep\n")
	write(t, filepath.Join(repo, "notes.txt"), "base\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "notes")
	gitIn(t, repo, "config", "merge.keep.driver", "true")
	made, lookup := ensured(t, repo)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	write(t, filepath.Join(made.Path, "notes.txt"), "mine\n")
	gitIn(t, made.Path, "commit", "-q", "-a", "-m", "mine")
	write(t, filepath.Join(repo, "notes.txt"), "theirs\n")
	gitIn(t, repo, "commit", "-q", "-a", "-m", "theirs")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	removalRefusedFor(t, lookup, "1")
}

func TestADetachedCommitAnotherBranchKeepsIsRemovableAndNotCalledReflogOnly(t *testing.T) {
	_, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "switch", "-q", "-c", "side")
	commitIn(t, made.Path, "side.txt")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "side")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	removable(t, made, lookup)
}

func TestARebasedSeriesWhoseLaterCommitRewroteAnEarlierOneIsRemovableAfterTheMerge(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	write(t, filepath.Join(made.Path, "x.txt"), "x=1\n")
	gitIn(t, made.Path, "add", "x.txt")
	gitIn(t, made.Path, "commit", "-q", "-m", "A")
	write(t, filepath.Join(made.Path, "x.txt"), "x=2\n")
	gitIn(t, made.Path, "commit", "-q", "-a", "-m", "B")
	commitIn(t, repo, "unrelated.txt")
	gitIn(t, made.Path, "rebase", "-q", "main")
	gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	removable(t, made, lookup)
}

func TestSquashedOverlappingDetachedCommitsThenFastForwardMergedAreRemovable(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	write(t, filepath.Join(made.Path, "x.txt"), "x=1\n")
	gitIn(t, made.Path, "add", "x.txt")
	gitIn(t, made.Path, "commit", "-q", "-m", "A")
	write(t, filepath.Join(made.Path, "x.txt"), "x=2\n")
	gitIn(t, made.Path, "commit", "-q", "-a", "-m", "B")
	gitIn(t, made.Path, "reset", "-q", "--soft", "main")
	gitIn(t, made.Path, "commit", "-q", "-m", "squashed")
	gitIn(t, repo, "merge", "-q", "--ff-only", gitIn(t, made.Path, "rev-parse", "HEAD"))
	removable(t, made, lookup)
}

func TestAContentFixupAutosquashedThenMergedIsRemovableAfterTheDetach(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	commitIn(t, made.Path, "one.txt")
	commitIn(t, made.Path, "two.txt")
	write(t, filepath.Join(made.Path, "one.txt"), "one, fixed\n")
	gitIn(t, made.Path, "commit", "-q", "-a", "--fixup", "HEAD~1")
	if err := gitWith(t, made.Path, []string{"GIT_SEQUENCE_EDITOR=true", "GIT_EDITOR=true"}, "rebase", "-i", "--autosquash", "main"); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	removable(t, made, lookup)
}

func TestADetachedCommitIsRefusedWithTheNoRefKeepsThemText(t *testing.T) {
	_, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "a.txt")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	if _, err := NewGit().Remove(t.Context(), lookup); err == nil || !strings.Contains(err.Error(), "no branch, tag or remote keeps them") {
		t.Errorf("Remove: %v, want a refusal saying no branch, tag or remote keeps the commits", err)
	}
}

func TestADetachedCommitIsRefusedWhateverMergeDefaultThePersonSets(t *testing.T) {
	repo := repoFixture(t)
	write(t, filepath.Join(repo, "notes.txt"), "base\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "notes")
	gitIn(t, repo, "config", "merge.default", "keep")
	gitIn(t, repo, "config", "merge.keep.driver", "true")
	made, lookup := ensured(t, repo)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	write(t, filepath.Join(made.Path, "notes.txt"), "mine\n")
	gitIn(t, made.Path, "commit", "-q", "-a", "-m", "mine")
	write(t, filepath.Join(repo, "notes.txt"), "theirs\n")
	gitIn(t, repo, "commit", "-q", "-a", "-m", "theirs")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	removalRefusedFor(t, lookup, "1")
}

func TestADetachedEditOfAPathMainRenamedIntoAMergeAttributedOneIsRefused(t *testing.T) {
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".gitattributes"), "moved.txt merge=keep\n")
	write(t, filepath.Join(repo, "notes.txt"), "line one\nline two\nline three\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "notes")
	gitIn(t, repo, "config", "merge.keep.driver", "true")
	made, lookup := ensured(t, repo)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	write(t, filepath.Join(made.Path, "notes.txt"), "line one\nline two edited\nline three\n")
	gitIn(t, made.Path, "commit", "-q", "-a", "-m", "edit")
	gitIn(t, repo, "mv", "notes.txt", "moved.txt")
	gitIn(t, repo, "commit", "-q", "-m", "rename")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	removalRefusedFor(t, lookup, "1")
}

func TestARebasedSeriesOfABinaryAttributedPathThenFastForwardedIsRemovable(t *testing.T) {
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".gitattributes"), "*.png binary\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "attributes")
	made, lookup := ensured(t, repo)
	write(t, filepath.Join(made.Path, "a.png"), "one\n")
	gitIn(t, made.Path, "add", "a.png")
	gitIn(t, made.Path, "commit", "-q", "-m", "A")
	write(t, filepath.Join(made.Path, "a.png"), "two\n")
	gitIn(t, made.Path, "commit", "-q", "-a", "-m", "B")
	commitIn(t, repo, "unrelated.txt")
	gitIn(t, made.Path, "rebase", "-q", "main")
	gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	removable(t, made, lookup)
}

func TestWorkAddedThenRevertedOnADetachedHeadIsRefused(t *testing.T) {
	_, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "a.txt")
	gitIn(t, made.Path, "revert", "--no-edit", "HEAD")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	removalRefusedFor(t, lookup, "1")
}

func TestWorkAddedThenRemovedOnADetachedHeadIsRefused(t *testing.T) {
	_, made, lookup := detachedFixture(t)
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "a.txt")
	gitIn(t, made.Path, "rm", "-q", "a.txt")
	gitIn(t, made.Path, "commit", "-q", "-m", "remove")
	gitIn(t, made.Path, "checkout", "-q", "--detach", "main")
	removalRefusedFor(t, lookup, "1")
}

func TestARebasedSeriesWhoseFileMainEditedAgainIsRefused(t *testing.T) {
	repo, made, lookup := detachedFixture(t)
	write(t, filepath.Join(made.Path, "x.txt"), "x=1\n")
	gitIn(t, made.Path, "add", "x.txt")
	gitIn(t, made.Path, "commit", "-q", "-m", "A")
	write(t, filepath.Join(made.Path, "x.txt"), "x=2\n")
	gitIn(t, made.Path, "commit", "-q", "-a", "-m", "B")
	commitIn(t, repo, "unrelated.txt")
	gitIn(t, made.Path, "rebase", "-q", "main")
	gitIn(t, repo, "merge", "-q", "--ff-only", made.Branch)
	write(t, filepath.Join(repo, "x.txt"), "x=3\n")
	gitIn(t, repo, "commit", "-q", "-a", "-m", "later")
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	gitIn(t, repo, "branch", "-q", "-f", made.Branch, "main")
	removalRefusedFor(t, lookup, "2")
}
