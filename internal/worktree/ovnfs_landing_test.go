package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAFoldersCommitsAfterTheCheckoutWasMadeDoNotBreakItsStatusOrRemoval(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	o := f.backend()
	made, err := o.Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo", Path: made.Path}

	// The person commits in the folder: ovnfs refuses the dry run of a checkout that is not based on the folder's branch.
	commitIn(t, repo, "mine.txt")
	if status, found, err := o.Status(t.Context(), lookup); err != nil || !found || !status.Merged || status.Ahead != 0 {
		t.Fatalf("a fresh checkout after the folder moved: %+v, %v, %v", status, found, err)
	}

	commitIn(t, made.Path, "work.txt")
	status, found, err := o.Status(t.Context(), lookup)
	if err != nil || !found || status.Merged || status.Ahead != 1 {
		t.Fatalf("unlanded work after the folder moved: %+v, %v, %v", status, found, err)
	}
	if _, err := o.Remove(t.Context(), lookup); err == nil || !strings.Contains(err.Error(), "not landed") {
		t.Errorf("remove of unlanded work: %v", err)
	}
	if done, err := o.RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: issueBranch, Project: "demo"}); err != nil || done {
		t.Errorf("RemoveIfDone of unlanded work: %v, %v", done, err)
	}

	// The commits are landed (ids kept) and the person commits again.
	gitIn(t, repo, "fetch", "-q", made.Path, issueBranch)
	gitIn(t, repo, "merge", "-q", "--no-edit", "FETCH_HEAD")
	commitIn(t, repo, "later.txt")
	if status, _, err := o.Status(t.Context(), lookup); err != nil || !status.Merged {
		t.Fatalf("landed work after the folder moved: %+v, %v", status, err)
	}
	if _, err := o.Remove(t.Context(), lookup); err != nil {
		t.Errorf("remove of landed work: %v", err)
	}
	if _, err := os.Stat(made.Path); !os.IsNotExist(err) {
		t.Errorf("the checkout is still there: %v", err)
	}
}

func TestALandRefusalThatIsAConflictStaysAnError(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	o := f.backend()
	made, err := o.Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	conflict := errors.New("conflict: a.txt differs in the folder's uncommitted edits")
	o.run = func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "land" {
			return nil, conflict
		}
		return f.run(ctx, args)
	}
	if _, _, err := o.Status(t.Context(), Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo", Path: made.Path}); !errors.Is(err, conflict) {
		t.Errorf("status: %v, want the conflict", err)
	}
}

func TestPathsBeyondASymlinkAreAskedOneByOneAndCountAsWork(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".git", "info", "exclude"), "*.cache\n")
	if err := os.Symlink(t.TempDir(), filepath.Join(repo, "link")); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	got, err := f.backend().ignored(t.Context(), repo, []string{"a.cache", "link/inside.cache", "b.txt"})
	if err != nil {
		t.Fatalf("ignored: %v", err)
	}
	if !got["a.cache"] || got["link/inside.cache"] || got["b.txt"] || len(got) != 1 {
		t.Errorf("ignored %v, want only a.cache", got)
	}
}

func TestTwoLongBranchesGetDifferentCheckoutNamesAndAnEarlierCutNameStillFindsItsCheckout(t *testing.T) {
	tail := strings.Repeat("a", 70)
	one, two := "feature/"+tail+"-one", "feature/"+tail+"-two"
	nameOne, nameTwo := CheckoutName("demo", one), CheckoutName("demo", two)
	if nameOne == nameTwo || len(nameOne) > ovnfsNameLimit || len(nameTwo) > ovnfsNameLimit {
		t.Fatalf("names %q and %q", nameOne, nameTwo)
	}
	if !nameFits(nameOne, one) || nameFits(nameOne, two) {
		t.Errorf("%q fits %v, %q fits %v", nameOne, nameFits(nameOne, one), two, nameFits(nameOne, two))
	}

	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	old := legacyCheckoutName("demo", one)
	path := f.copyOf(repo, old)
	gitIn(t, path, "checkout", "-q", "-b", one)
	f.list = []ovnfsCheckout{{Name: old, Path: path, Source: repo}}
	o := f.backend()
	lookup := Lookup{Dir: repo, WorkBranch: one, Project: "demo"}
	// A checkout 0.18.0 made has the cut name and no marker: it was trusted by its name, and still is.
	if c, found, err := o.resolve(t.Context(), lookup); !found || err != nil || c.Name != old {
		t.Errorf("an unmarked checkout under the old cut name: %+v, %v, %v", c, found, err)
	}
	if _, found, err := o.resolve(t.Context(), Lookup{Dir: repo, WorkBranch: two, Project: "demo"}); found || err != nil {
		t.Errorf("the other long branch took it: %v, %v", found, err)
	}
	req := Request{Dir: repo, Project: "demo", WorkBranch: one}
	pane := Auto{Git: NewGit(), Ovnfs: Ovnfs{git: NewGit(), run: noOvnfs}, OnPath: func() bool { return false }, Mount: f.mount}
	if found, ok := pane.Find(t.Context(), req); !ok || found.Name != old {
		t.Errorf("a Pane without ovnfs: %+v, %v", found, ok)
	}
	req.IssueUID, req.ShortID = issueUID, "ab12"
	got, err := o.Ensure(t.Context(), req)
	if err != nil || got.Made || got.Name != old || !samePath(got.Path, path) || ranNew(f) {
		t.Fatalf("ensure %+v, %v: want the old checkout reused, no new one", got, err)
	}
	if !o.git.marked(t.Context(), path, one) {
		t.Error("the reused checkout was not marked")
	}
}

func TestALeftoverThatCarriesThisStartsOwnMarkerIsTakenAndAnotherIssuesIsNot(t *testing.T) {
	name := CheckoutName("demo", issueBranch)
	for _, c := range []struct {
		name, uid string
		taken     bool
	}{
		{"this Issue's own marker", issueUID, true},
		{"another Issue's marker on the same branch name", "01HZOTHERISSUE", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeOvnfs(t)
			repo := repoFixture(t)
			path := f.copyOf(repo, name)
			if err := f.backend().git.markWorktree(t.Context(), path, issueBranch, c.uid); err != nil {
				t.Fatal(err)
			}
			f.list = []ovnfsCheckout{{Name: name, Path: path, Source: repo}}
			f.newErr = errors.New("ovnfs: new failed")
			got, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
			switch {
			case c.taken && (err != nil || got.Path != path || !got.Made):
				t.Errorf("ensure %+v, %v, want the leftover taken", got, err)
			case !c.taken && (err == nil || !strings.Contains(err.Error(), "is taken")):
				t.Errorf("ensure %+v, %v, want the name refused", got, err)
			}
		})
	}
}

func TestAnOvnfsOlderThanTheFirstWithSkipDirtyRefusesStartsAndIsAskedOncePerPane(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	f.version = "v0.10.1"
	o := NewOvnfs(NewGit(), f.run)
	for name, err := range map[string]error{
		"ensure": func() error { _, err := o.Ensure(t.Context(), ovnfsRequest(repo)); return err }(),
		"check":  o.Check(t.Context(), ovnfsRequest(repo)),
	} {
		if _, ofCheckout := errors.AsType[CheckoutError](err); !ofCheckout || !strings.Contains(err.Error(), "v0.10.1") || !strings.Contains(err.Error(), minimumOvnfs) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if ranNew(f) {
		t.Error("ovnfs new ran on an old ovnfs")
	}

	f.version = "v0.11.0"
	f.ran = nil
	for range 3 {
		if _, err := o.Ensure(t.Context(), ovnfsRequest(repo)); err != nil {
			t.Fatal(err)
		}
		if err := o.Check(t.Context(), ovnfsRequest(repo)); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(strings.Join(f.ran, " "), "version"); n != 1 {
		t.Errorf("version was asked %d times, want once: %v", n, f.ran)
	}

	f.version = "v0.12.0-rc.1"
	if err := NewOvnfs(NewGit(), f.run).Check(t.Context(), ovnfsRequest(repo)); err != nil {
		t.Errorf("a newer pre-release: %v", err)
	}
	f.version = "(devel)"
	if err := NewOvnfs(NewGit(), f.run).Check(t.Context(), ovnfsRequest(repo)); err != nil {
		t.Errorf("a development build: %v", err)
	}
}

func TestAPaneWithoutOvnfsStillFindsTheCheckoutWhileTheFolderIsDetached(t *testing.T) {
	auto, repo, _, made := paneWithoutOvnfs(t)
	gitIn(t, repo, "checkout", "-q", "--detach")
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo", Path: made.Path}
	if status, found, err := auto.Status(t.Context(), lookup); err != nil || !found || !samePath(status.Path, made.Path) {
		t.Errorf("status %+v, %v, %v", status, found, err)
	}
	if found, ok := auto.Find(t.Context(), ovnfsRequest(repo)); !ok || !samePath(found.Path, made.Path) {
		t.Errorf("find %+v, %v", found, ok)
	}
}

func TestAPaneWithoutOvnfsLeavesTheCleanupOfAnOvnfsCheckoutToAPaneThatHasIt(t *testing.T) {
	auto, repo, f, made := paneWithoutOvnfs(t)
	done, err := auto.RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: issueBranch, Project: "demo", Checkout: repo})
	if done || !errors.Is(err, ErrNeedsOvnfs) {
		t.Errorf("RemoveIfDone: %v, %v", done, err)
	}
	if _, err := os.Stat(made.Path); err != nil || len(f.ran) != 0 {
		t.Errorf("the checkout %v, ovnfs ran %v", err, f.ran)
	}
}

func TestARemovalOnAPaneWithoutOvnfsRefusesInItsOwnWords(t *testing.T) {
	auto, repo, _, made := paneWithoutOvnfs(t)
	_, err := auto.Remove(t.Context(), Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo", Path: made.Path})
	if err == nil || !strings.Contains(err.Error(), "removing it needs ovnfs") || strings.Contains(err.Error(), "a start") {
		t.Errorf("remove: %v", err)
	}
}

func TestTheMountIsTheFirstTopLevelMountLineOfOvnfsConfigFile(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"mount: /mnt/co\n", "/mnt/co"},
		{"state: /s\nmount: \"/mnt/co\"  # here\n", "/mnt/co"},
		{"mount: '~/co'\r\n", "~/co"},
		{"nested:\n  mount: /no\n", ""},
		{"mount:\n", ""},
		{"", ""},
	} {
		if got := configuredMount(c.text); got != c.want {
			t.Errorf("%q: %q, want %q", c.text, got, c.want)
		}
	}
}

func TestTheFakeOvnfsDoesWhatTheRealOvnfsDoes(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	gitIn(t, repo, "config", "user.name", "Folder Person")
	gitIn(t, repo, "config", "branch.main.ternkata-base", "main")
	write(t, filepath.Join(repo, ".git", "info", "exclude"), "*.cache\n")
	write(t, filepath.Join(repo, "folder.cache"), "kept\n")
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	t.Run("new copies the folder's local configuration and ignored files", func(t *testing.T) {
		if got := gitIn(t, made.Path, "config", "--local", "user.name"); got != "Folder Person" {
			t.Errorf("user.name %q", got)
		}
		if got := gitIn(t, made.Path, "config", "--local", "branch.main.ternkata-base"); got != "main" {
			t.Errorf("branch.main.ternkata-base %q", got)
		}
		if text, err := os.ReadFile(filepath.Join(made.Path, "folder.cache")); err != nil || string(text) != "kept\n" {
			t.Errorf("the folder's ignored file: %q, %v", text, err)
		}
	})
	t.Run("a land dry run is read off the commits", func(t *testing.T) {
		if out, err := f.run(t.Context(), []string{"land", made.Name, "--dry-run"}); err != nil || strings.Contains(string(out), `"path"`) {
			t.Errorf("a fresh checkout: %s, %v", out, err)
		}
		commitIn(t, made.Path, "work.txt")
		if out, err := f.run(t.Context(), []string{"land", made.Name, "--dry-run"}); err != nil || !strings.Contains(string(out), `"path"`) {
			t.Errorf("a checkout with a commit: %s, %v", out, err)
		}
		commitIn(t, repo, "moved.txt")
		if _, err := f.run(t.Context(), []string{"land", made.Name, "--dry-run"}); err == nil || !strings.Contains(err.Error(), "not based on") {
			t.Errorf("a folder that moved: %v", err)
		}
	})
	t.Run("rm refuses commits no branch of the folder reaches", func(t *testing.T) {
		if _, err := f.run(t.Context(), []string{"rm", made.Name}); err == nil || !strings.Contains(err.Error(), "no branch of") {
			t.Fatalf("rm: %v", err)
		}
		if _, err := os.Stat(made.Path); err != nil {
			t.Errorf("the checkout is gone: %v", err)
		}
		gitIn(t, repo, "fetch", "-q", made.Path, issueBranch)
		gitIn(t, repo, "merge", "-q", "--no-edit", "FETCH_HEAD")
		if _, err := f.run(t.Context(), []string{"rm", made.Name}); err != nil {
			t.Errorf("rm of landed work: %v", err)
		}
		if slices.ContainsFunc(f.list, func(c ovnfsCheckout) bool { return c.Name == made.Name }) {
			t.Error("rm left the checkout listed")
		}
	})
	t.Run("a land counts a file only the checkout's own info/exclude hides as dirty", func(t *testing.T) {
		g := newFakeOvnfs(t)
		repo := repoFixture(t)
		path := g.copyOf(repo, "demo-x")
		g.list = []ovnfsCheckout{{Name: "demo-x", Path: path, Source: repo}}
		write(t, filepath.Join(path, "hidden.txt"), "x\n")
		write(t, gitIn(t, path, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude"), "hidden.txt\n")
		if gitIn(t, path, "status", "--porcelain") != "" {
			t.Fatal("git status shows the hidden file")
		}
		if _, err := g.run(t.Context(), []string{"land", "demo-x", "--dry-run"}); err == nil || !strings.Contains(err.Error(), "hidden.txt") {
			t.Errorf("land: %v", err)
		}
		if _, err := g.run(t.Context(), []string{"land", "demo-x", "--dry-run", "--skip-dirty"}); err != nil {
			t.Errorf("land --skip-dirty: %v", err)
		}
	})
}
