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

func TestALandRefusalThatIsNotAConflictStaysAnErrorAndAConflictOfAnyWordsIsReadByTheCommits(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	o := f.backend()
	made, err := o.Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	refusal := errors.New("not_found: no checkout " + made.Name)
	o.run = func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "land" {
			return nil, refusal
		}
		return f.run(ctx, args)
	}
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo", Path: made.Path}
	if _, _, err := o.Status(t.Context(), lookup); !errors.Is(err, refusal) {
		t.Errorf("status: %v, want the refusal", err)
	}

	// ovnfs words its conflicts as it likes: any of them is answered by what the commits say.
	o.run = func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "land" {
			return nil, errors.New("exit status 1: conflict: the folder's branch moved in a way nothing here matches")
		}
		return f.run(ctx, args)
	}
	if status, found, err := o.Status(t.Context(), lookup); err != nil || !found || !status.Merged {
		t.Errorf("a fresh checkout: %+v, %v, %v", status, found, err)
	}
	commitIn(t, made.Path, "work.txt")
	if status, found, err := o.Status(t.Context(), lookup); err != nil || !found || status.Merged || status.Ahead != 1 {
		t.Errorf("a checkout with a commit: %+v, %v, %v", status, found, err)
	}
}

func TestAFreshCheckoutIsLandedWhenTheFolderWasSwitchedToABranchThatLacksItsBase(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	o := f.backend()
	made, err := o.Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	// The person starts a branch that shares nothing with main: main's tip, which the checkout holds, is on no commit of it.
	gitIn(t, repo, "checkout", "-q", "--orphan", "fresh")
	gitIn(t, repo, "rm", "-rfq", ".")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "fresh")
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo", Path: made.Path}
	if status, found, err := o.Status(t.Context(), lookup); err != nil || !found || !status.Merged || status.Ahead != 0 {
		t.Fatalf("a fresh checkout, the folder on another branch: %+v, %v, %v", status, found, err)
	}
	commitIn(t, made.Path, "work.txt")
	if status, found, err := o.Status(t.Context(), lookup); err != nil || !found || status.Merged || status.Ahead != 1 {
		t.Errorf("a checkout with a commit: %+v, %v, %v", status, found, err)
	}
}

func TestAnEarlierCutNameOfOneLongBranchNeverGivesItsDetachedCheckoutToAnother(t *testing.T) {
	tail := strings.Repeat("a", 70)
	one, two := "feature/"+tail+"-one", "feature/"+tail+"-two"
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	old := legacyCheckoutName("demo", one)
	path := f.copyOf(repo, old)
	gitIn(t, path, "checkout", "-q", "-b", one)
	commitIn(t, path, "work.txt")
	gitIn(t, path, "rebase", "-q", "--force-rebase", "main")
	gitIn(t, path, "checkout", "-q", "--detach")
	f.list = []ovnfsCheckout{{Name: old, Path: path, Source: repo}}
	o := f.backend()
	lookupOne, lookupTwo := Lookup{Dir: repo, WorkBranch: one, Project: "demo"}, Lookup{Dir: repo, WorkBranch: two, Project: "demo"}
	if c, found, err := o.resolve(t.Context(), lookupTwo); found || err != nil {
		t.Errorf("the other long branch took the detached checkout: %+v, %v", c, err)
	}
	if c, found, err := o.resolve(t.Context(), lookupOne); !found || err != nil || c.state != "detached" {
		t.Errorf("the branch it was made for: %+v, %v, %v", c, found, err)
	}
	pane := Auto{Git: NewGit(), Ovnfs: Ovnfs{git: NewGit(), run: noOvnfs}, OnPath: func() bool { return false }, Mount: f.mount}
	if found, ok := pane.Find(t.Context(), Request{Dir: repo, Project: "demo", WorkBranch: two}); ok {
		t.Errorf("a Pane without ovnfs gave the checkout to the other long branch: %+v", found)
	}
	if found, ok := pane.Find(t.Context(), Request{Dir: repo, Project: "demo", WorkBranch: one}); !ok || found.Name != old {
		t.Errorf("a Pane without ovnfs: %+v, %v", found, ok)
	}
	// The marker of a branch is evidence as well, for a reflog that says nothing of it.
	if err := o.git.markWorktree(t.Context(), path, two, issueUID); err != nil {
		t.Fatal(err)
	}
	if _, found, err := o.resolve(t.Context(), lookupTwo); !found || err != nil {
		t.Errorf("a detached checkout that carries the branch's marker: %v, %v", found, err)
	}
}

func TestADetachedCheckoutIsReadThroughItsReflogWhenAFileIsNamedHEAD(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	name := CheckoutName("demo", issueBranch)
	path := f.copyOf(repo, name)
	f.list = []ovnfsCheckout{{Name: name, Path: path, Source: repo}}
	gitIn(t, path, "checkout", "-q", "-b", issueBranch)
	commitIn(t, path, "HEAD")
	gitIn(t, path, "checkout", "-q", "--detach")
	if c, found, err := f.backend().resolve(t.Context(), Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}); !found || err != nil || c.state != "detached" {
		t.Errorf("resolve: %+v, %v, %v", c, found, err)
	}
	// A checkout ovnfs just made has an empty reflog, and a file named HEAD does not make it look used.
	fresh := f.copyOf(repo, "demo-fresh")
	if !f.backend().unfinished(t.Context(), ovnfsCheckout{Name: "demo-fresh", Path: fresh, Source: repo}, repo, issueBranch, issueUID) {
		t.Error("a fresh checkout was not taken for an unfinished one")
	}
	write(t, filepath.Join(fresh, "HEAD"), "x\n")
	gitIn(t, fresh, "add", "HEAD")
	gitIn(t, fresh, "commit", "-q", "-m", "a file named HEAD")
	if f.backend().unfinished(t.Context(), ovnfsCheckout{Name: "demo-fresh", Path: fresh, Source: repo}, repo, issueBranch, issueUID) {
		t.Error("a checkout with a commit was taken for an unfinished one")
	}
}

func TestAPaneWithoutOvnfsLeavesAGitWorktreeOfAnOvnfsCheckoutToGit(t *testing.T) {
	auto, repo, _, made := paneWithoutOvnfs(t)
	nested := filepath.Join(filepath.Dir(made.Path), "nested-worktree")
	gitIn(t, made.Path, "worktree", "add", "-q", "-b", "side", nested)
	if got := gitIn(t, nested, "config", "--local", "--get", "ovnfs.checkout"); got == "" {
		t.Fatal("the linked worktree does not read the checkout's configuration")
	}
	if _, err := auto.RemoveIfDone(t.Context(), Lookup{Dir: nested, WorkBranch: "side", Project: "demo", Checkout: made.Path}); errors.Is(err, ErrNeedsOvnfs) {
		t.Errorf("a git worktree was answered as an ovnfs checkout: %v", err)
	}
	if _, err := auto.RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: issueBranch, Project: "demo", Checkout: repo}); !errors.Is(err, ErrNeedsOvnfs) {
		t.Errorf("the checkout itself: %v", err)
	}
}

func TestAnEnsureThatOvnfsCannotAnswerIsTheCheckoutsRefusalAndAsksForTheListOnce(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	lists := 0
	o := NewOvnfs(NewGit(), func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "ls" {
			lists++
			return nil, errors.New("exit status 1: boom")
		}
		return f.run(ctx, args)
	})
	_, err := o.Ensure(t.Context(), ovnfsRequest(repo))
	if _, ofCheckout := errors.AsType[CheckoutError](err); !ofCheckout || err == nil || !strings.Contains(err.Error(), "ovnfs does not answer") {
		t.Errorf("ensure: %v, want the checkout's refusal saying ovnfs does not answer", err)
	}
	f.version = minimumOvnfs
	ok := NewOvnfs(NewGit(), func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "ls" {
			lists++
		}
		return f.run(ctx, args)
	})
	lists = 0
	if _, err := ok.Ensure(t.Context(), ovnfsRequest(repo)); err != nil {
		t.Fatal(err)
	}
	if lists != 1 {
		t.Errorf("ensure listed the checkouts %d times, want 1", lists)
	}
}

func TestAnOvnfsOlderThanTheFirstWithSkipDirtyRefusesAStartInAnExistingCheckoutToo(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	if _, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo)); err != nil {
		t.Fatal(err)
	}
	f.version = "v0.10.1"
	auto := Auto{Git: NewGit(), Ovnfs: NewOvnfs(NewGit(), f.run), OnPath: func() bool { return true }}
	found, ok := auto.Find(t.Context(), ovnfsRequest(repo))
	if !ok || !strings.Contains(found.Refusal, "v0.10.1") || !strings.Contains(found.Refusal, minimumOvnfs) {
		t.Errorf("a plain start: %+v, %v", found, ok)
	}
	req := ovnfsRequest(repo)
	req.GitOnly = true
	if _, err := auto.Ensure(t.Context(), req); err == nil || !strings.Contains(err.Error(), "v0.10.1") {
		t.Errorf("a start that forces git: %v", err)
	}
	f.version = "v0.11.0"
	auto.Ovnfs = NewOvnfs(NewGit(), f.run)
	if found, ok := auto.Find(t.Context(), ovnfsRequest(repo)); !ok || found.Refusal != "" {
		t.Errorf("a recent ovnfs: %+v, %v", found, ok)
	}
}

func TestAStrayWorktreeAdoptedByAnOvnfsStartGetsNoUpstreamOfThisRepository(t *testing.T) {
	f := newFakeOvnfs(t)
	repo, made, _ := detachedFixture(t)
	for _, key := range []string{baseKey, "remote", "merge"} {
		gitIn(t, repo, "config", "--unset", "branch."+made.Branch+"."+key)
	}
	gitIn(t, repo, "checkout", "-q", "--detach", "main")
	other := otherRepoFixture(t, repo)
	gitIn(t, other, "branch", "-m", "trunk")
	auto := Auto{Git: NewGit(), Ovnfs: f.backend(), OnPath: func() bool { return true }}
	got, err := auto.Ensure(t.Context(), Request{Dir: other, WorkBranch: made.Branch, IssueUID: issueUID})
	if err != nil || got.Upstream != "" || got.Path != made.Path {
		t.Fatalf("Ensure = %+v, %v, want the worktree with no upstream", got, err)
	}
	if list := gitIn(t, repo, "config", "--local", "--list"); strings.Contains(list, "trunk") {
		t.Errorf("the other repository's branch was set to track trunk:\n%s", list)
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
	gitIn(t, repo, "config", "core.hooksPath", ".hooks")
	gitIn(t, repo, "remote", "add", "origin", "https://example.invalid/demo.git")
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
		for key, want := range map[string]string{"core.hookspath": ".hooks", "core.checkstat": "minimal", "core.trustctime": "false", "core.fsmonitor": "false", "remote.origin.url": "https://example.invalid/demo.git"} {
			if got := gitIn(t, made.Path, "config", "--local", key); got != want {
				t.Errorf("%s %q, want %q", key, got, want)
			}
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

func TestADryRunThatAppliesCommitsAlreadyOnAFolderBranchLeavesNothingToLand(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	o := f.backend()
	made, err := o.Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	// The folder is switched to an older ancestor and ovnfs, exiting 0, reports the checkout's commits as applied; main still has them.
	o.run = func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "land" {
			return []byte(`{"applied":[{}],"commit":"b","old":"a"}`), nil
		}
		return f.run(ctx, args)
	}
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo", Path: made.Path}
	if status, found, err := o.Status(t.Context(), lookup); err != nil || !found || !status.Merged {
		t.Fatalf("commits on main: %+v, %v, %v", status, found, err)
	}
	commitIn(t, made.Path, "work.txt")
	if status, found, err := o.Status(t.Context(), lookup); err != nil || !found || status.Merged {
		t.Errorf("a checkout with a commit: %+v, %v, %v", status, found, err)
	}
}

func TestCommitsAheadCountsWithAFileNamedLikeTheRange(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	o := f.backend()
	made, err := o.Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, made.Path, "checkout", "-q", "-b", "side")
	commitIn(t, made.Path, "main..side")
	c := ovnfsCheckout{Name: made.OvnfsName, Path: made.Path, Source: repo}
	if n, counted := o.commitsAhead(t.Context(), c, "side", "main"); !counted || n != 1 {
		t.Errorf("commitsAhead = %d, %v", n, counted)
	}
}

func TestAnOvnfsTooOldForTheIssuesExistingCheckoutIsOnlyToldToUpdateAndPausesNoTeam(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	if _, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo)); err != nil {
		t.Fatal(err)
	}
	f.version = "v0.10.1"
	auto := Auto{Git: NewGit(), Ovnfs: NewOvnfs(NewGit(), f.run), OnPath: func() bool { return true }}
	found, ok := auto.Find(t.Context(), ovnfsRequest(repo))
	if !ok || strings.Contains(found.Refusal, "isolation") {
		t.Errorf("find: %+v, %v", found, ok)
	}
	req := ovnfsRequest(repo)
	req.GitOnly = true
	_, err := auto.Ensure(t.Context(), req)
	if err == nil || strings.Contains(err.Error(), "isolation") {
		t.Errorf("ensure: %v", err)
	}
	if _, ofCheckout := errors.AsType[CheckoutError](err); ofCheckout {
		t.Errorf("ensure refused the whole checkout: %v", err)
	}
}

func TestAnOldOvnfsIsAdvisedToUpdateOnlyWhereTheIssueHasACheckout(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	f.version = "v0.10.1"
	o := NewOvnfs(NewGit(), f.run)
	_, err := o.Ensure(t.Context(), ovnfsRequest(repo))
	if _, ofCheckout := errors.AsType[CheckoutError](err); !ofCheckout || !strings.Contains(err.Error(), "isolation") {
		t.Errorf("no checkout: %v, want the checkout's refusal that also names isolation", err)
	}

	f.version = "v0.11.0"
	if _, err := o.Ensure(t.Context(), ovnfsRequest(repo)); err != nil {
		t.Fatal(err)
	}
	f.version = "v0.10.1"
	_, err = NewOvnfs(NewGit(), f.run).Ensure(t.Context(), ovnfsRequest(repo))
	if err == nil || !strings.Contains(err.Error(), "update ovnfs") || strings.Contains(err.Error(), "isolation") {
		t.Errorf("existing checkout: %v, want advice to update ovnfs only", err)
	}
	if _, ofCheckout := errors.AsType[CheckoutError](err); ofCheckout {
		t.Errorf("existing checkout: %v refused the whole checkout", err)
	}
}
