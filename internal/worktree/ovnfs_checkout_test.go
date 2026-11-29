package worktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const issueBranch = "omp/ab12-make-the-worktree-tracer"

func ovnfsRequest(repo string) Request {
	req := request(repo)
	req.Project = "demo"
	return req
}

// gitRaw runs git in dir and returns its output and error, for a command that is meant to fail.
func gitRaw(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "user.name=Dana", "-c", "user.email=dana@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func ranNew(f *fakeOvnfs) bool { return slices.Contains(f.ran, "new") }

func TestAnExistingBranchThatAStaleWorktreeRecordInTheCopyHoldsIsStillCheckedOut(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	gitIn(t, repo, "branch", issueBranch)
	// A real copy brings the folder's .git/worktrees: the branch is "already used by worktree".
	f.prepare = func(path string) {
		gitIn(t, path, "worktree", "add", "-q", filepath.Join(f.mount, "elsewhere"), issueBranch)
	}
	got, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	if on := gitIn(t, got.Path, "symbolic-ref", "--short", "HEAD"); on != issueBranch || got.BranchMade {
		t.Errorf("the checkout is on %q, result %+v", on, got)
	}
}

func TestABranchCheckedOutInTheIssuesOwnCheckoutIsRefusedForThatIssueAlone(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	gitIn(t, repo, "checkout", "-q", "-b", issueBranch)
	req := ovnfsRequest(repo)
	req.WorkBranch = issueBranch
	_, err := f.backend().Ensure(t.Context(), req)
	if err == nil || !strings.Contains(err.Error(), "own checkout") {
		t.Fatalf("error %v", err)
	}
	if _, ofCheckout := errors.AsType[CheckoutError](err); ofCheckout {
		t.Errorf("the refusal pauses the whole Team: %v", err)
	}
	if ranNew(f) {
		t.Error("ovnfs made a checkout")
	}
}

func TestADetachedCheckoutWithTheNameIsTheIssuesOnlyWhenItsReflogLeftTheBranch(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	name := CheckoutName("demo", issueBranch)
	path := f.copyOf(repo, name)
	f.list = []ovnfsCheckout{{Name: name, Path: path, Source: repo}}
	gitIn(t, path, "checkout", "-q", "--detach")
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}
	if c, found, err := f.backend().resolve(t.Context(), lookup); found || err != nil {
		t.Fatalf("a detached checkout that never held the branch was taken: %+v, %v", c, err)
	}
	gitIn(t, path, "checkout", "-q", "-b", issueBranch)
	gitIn(t, path, "checkout", "-q", "--detach")
	c, found, err := f.backend().resolve(t.Context(), lookup)
	if err != nil || !found || c.state != "detached" {
		t.Errorf("the Issue's own detached checkout: %+v, %v, %v", c, found, err)
	}
}

func TestACheckoutThatIsNotNamedForTheBranchIsNeverRemovedThroughItsFolder(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	own := f.copyOf(repo, "mine")
	gitIn(t, own, "checkout", "-q", "-b", issueBranch)
	f.list = []ovnfsCheckout{{Name: "mine", Path: own, Source: repo}}
	if done, err := f.backend().RemoveIfDone(t.Context(), Lookup{Dir: own, WorkBranch: issueBranch}); done || err != nil {
		t.Errorf("RemoveIfDone: %v, %v", done, err)
	}
	if slices.Contains(f.ran, "rm") {
		t.Error("ovnfs rm ran on the person's own checkout")
	}
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil || !made.Made {
		t.Fatalf("ensure: %+v, %v", made, err)
	}
	if done, err := f.backend().RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: issueBranch}); !done || err != nil {
		t.Errorf("the Issue's own checkout: %v, %v", done, err)
	}
}

func TestARollbackOfACheckoutIgnoresUntrackedFilesThatCameWithTheCopy(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".kata.toml"), "project = \"demo\"\n")
	write(t, filepath.Join(repo, "notes", "local.txt"), "mine\n")
	f.prepare = func(path string) {
		for _, name := range []string{".kata.toml", filepath.Join("notes", "local.txt")} {
			text, err := os.ReadFile(filepath.Join(repo, name))
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(path, name), string(text))
		}
	}
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	status, _, err := f.backend().Status(t.Context(), Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"})
	if err != nil || status.Uncommitted {
		t.Errorf("status %+v, %v: what came with the copy counts as a change", status, err)
	}
	write(t, filepath.Join(made.Path, "scratch.txt"), "the agent's\n")
	if err := f.backend().Undo(t.Context(), made); err == nil || !strings.Contains(err.Error(), "scratch.txt") {
		t.Fatalf("a rollback over an agent's file: %v", err)
	}
	if err := os.Remove(filepath.Join(made.Path, "scratch.txt")); err != nil {
		t.Fatal(err)
	}
	if err := f.backend().Undo(t.Context(), made); err != nil {
		t.Errorf("Undo: %v", err)
	}
	if _, err := os.Stat(made.Path); !os.IsNotExist(err) {
		t.Errorf("the checkout is still there: %v", err)
	}
}

func TestAFailedOvnfsNewIsTheCheckoutsOrOneIssuesBySomethingTheNameSays(t *testing.T) {
	newFailed := errors.New("ovnfs: new failed")
	name := CheckoutName("demo", issueBranch)

	t.Run("a name another folder's checkout holds is this Issue's own refusal", func(t *testing.T) {
		f := newFakeOvnfs(t)
		repo, other := repoFixture(t), repoFixture(t)
		f.list = []ovnfsCheckout{{Name: name, Path: f.copyOf(other, name), Source: other}}
		f.newErr = newFailed
		_, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
		if err == nil || !strings.Contains(err.Error(), "is taken") || !errors.Is(err, newFailed) {
			t.Fatalf("error %v", err)
		}
		if _, ofCheckout := errors.AsType[CheckoutError](err); ofCheckout {
			t.Errorf("a name clash pauses the whole Team: %v", err)
		}
	})
	t.Run("a checkout of this folder that holds another branch is this Issue's refusal", func(t *testing.T) {
		f := newFakeOvnfs(t)
		repo := repoFixture(t)
		f.list = []ovnfsCheckout{{Name: name, Path: f.copyOf(repo, name), Source: repo}}
		f.newErr = newFailed
		_, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
		if _, ofCheckout := errors.AsType[CheckoutError](err); err == nil || ofCheckout {
			t.Errorf("error %v", err)
		}
	})
	t.Run("a failure with no name taken is the checkout's", func(t *testing.T) {
		f := newFakeOvnfs(t)
		f.newErr = newFailed
		_, err := f.backend().Ensure(t.Context(), ovnfsRequest(repoFixture(t)))
		if _, ofCheckout := errors.AsType[CheckoutError](err); !ofCheckout {
			t.Errorf("error %v", err)
		}
	})
	t.Run("ovnfs that cannot list afterwards is the checkout's", func(t *testing.T) {
		f := newFakeOvnfs(t)
		lists := 0
		o := f.backend()
		o.run = func(ctx context.Context, args []string) ([]byte, error) {
			switch args[0] {
			case "ls":
				if lists++; lists > 1 {
					return nil, errors.New("ovnfs daemon is down")
				}
				return f.run(ctx, args)
			case "new":
				return nil, newFailed
			}
			return f.run(ctx, args)
		}
		_, err := o.Ensure(t.Context(), ovnfsRequest(repoFixture(t)))
		if _, ofCheckout := errors.AsType[CheckoutError](err); !ofCheckout {
			t.Errorf("error %v", err)
		}
	})
}

func TestADetachedOvnfsCheckoutWithACommitIsNotMergedAndNeverRemovedByTheCleanup(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, made.Path, "checkout", "-q", "--detach")
	commitIn(t, made.Path, "detached.txt")
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}
	status, found, err := f.backend().Status(t.Context(), lookup)
	if err != nil || !found || status.State != "detached" || status.Ahead != 1 || status.Merged {
		t.Fatalf("status %+v, %v, %v", status, found, err)
	}
	if done, err := f.backend().RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: issueBranch}); done || err != nil {
		t.Errorf("RemoveIfDone: %v, %v", done, err)
	}
	if _, err := f.backend().Remove(t.Context(), lookup); err == nil {
		t.Error("a detached checkout with a commit was removed")
	}
	if slices.Contains(f.ran, "rm") {
		t.Error("ovnfs rm ran")
	}
}

func TestAnOvnfsCheckoutWithARebaseInProgressIsStillTheIssuesAndIsNotRemoved(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(made.Path, "README.md"), "branch\n")
	gitIn(t, made.Path, "commit", "-q", "-am", "branch change")
	gitIn(t, made.Path, "checkout", "-q", "main")
	write(t, filepath.Join(made.Path, "README.md"), "main\n")
	gitIn(t, made.Path, "commit", "-q", "-am", "main change")
	gitIn(t, made.Path, "checkout", "-q", issueBranch)
	if out, err := gitRaw(made.Path, "rebase", "main"); err == nil {
		t.Fatalf("the rebase did not stop:\n%s", out)
	}
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}
	status, found, err := f.backend().Status(t.Context(), lookup)
	if err != nil || !found || status.State != "rebasing" || status.Merged {
		t.Fatalf("status %+v, %v, %v", status, found, err)
	}
	if found, ok := f.backend().Find(t.Context(), ovnfsRequest(repo)); !ok || found.Path != made.Path {
		t.Errorf("find %+v, %v", found, ok)
	}
	if _, err := f.backend().Remove(t.Context(), lookup); err == nil || !strings.Contains(err.Error(), "rebase") {
		t.Errorf("Remove: %v", err)
	}
	if done, err := f.backend().RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: issueBranch}); done || err != nil {
		t.Errorf("RemoveIfDone: %v, %v", done, err)
	}
	if slices.Contains(f.ran, "rm") {
		t.Error("ovnfs rm ran")
	}
}

func TestReusingAWorktreeTheOtherBackendFoundSetsItsUpstreamAndRecordsItsBase(t *testing.T) {
	t.Run("a git worktree made by hand, with ovnfs chosen", func(t *testing.T) {
		f := newFakeOvnfs(t)
		repo := repoFixture(t)
		path := filepath.Join(filepath.Dir(repo), "by-hand")
		gitIn(t, repo, "worktree", "add", "-q", "-b", issueBranch, path)
		auto := Auto{Git: NewGit(), Ovnfs: f.backend(), OnPath: func() bool { return true }}
		got, err := auto.Ensure(t.Context(), ovnfsRequest(repo))
		if err != nil || got.Made || got.Upstream != "main" {
			t.Fatalf("ensure %+v, %v", got, err)
		}
		if up := gitIn(t, repo, "rev-parse", "--abbrev-ref", issueBranch+"@{upstream}"); up != "main" {
			t.Errorf("the branch tracks %q", up)
		}
	})
	t.Run("an ovnfs checkout, with git forced", func(t *testing.T) {
		f := newFakeOvnfs(t)
		repo := repoFixture(t)
		name := CheckoutName("demo", issueBranch)
		path := f.copyOf(repo, name)
		gitIn(t, path, "checkout", "-q", "-b", issueBranch)
		f.list = []ovnfsCheckout{{Name: name, Path: path, Source: repo}}
		auto := Auto{Git: NewGit(), Ovnfs: f.backend(), OnPath: func() bool { return true }}
		req := ovnfsRequest(repo)
		req.GitOnly = true
		got, err := auto.Ensure(t.Context(), req)
		if err != nil || got.Made || got.Path != path || got.Upstream != "main" {
			t.Fatalf("ensure %+v, %v", got, err)
		}
		if up := gitIn(t, path, "rev-parse", "--abbrev-ref", issueBranch+"@{upstream}"); up != "main" {
			t.Errorf("the branch tracks %q", up)
		}
	})
}

func TestACheckoutIsComparedWithWhatItWasMadeFromNotWithTheFolderAsItIsNow(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	write(t, filepath.Join(repo, "notes", "local.txt"), "mine\n")
	f.prepare = func(path string) { write(t, filepath.Join(path, "notes", "local.txt"), "mine\n") }
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}
	// The person edits their file after the checkout was made: the checkout's copy is as it came, so it is still not a change.
	write(t, filepath.Join(repo, "notes", "local.txt"), "mine, edited since\n")
	if status, _, err := f.backend().Status(t.Context(), lookup); err != nil || status.Uncommitted {
		t.Errorf("status %+v, %v: a file as it came with the copy counts as a change", status, err)
	}
	// An agent's edit of that file is a change, even where the folder now has the same bytes.
	write(t, filepath.Join(made.Path, "notes", "local.txt"), "mine, edited since\n")
	if status, _, err := f.backend().Status(t.Context(), lookup); err != nil || !status.Uncommitted {
		t.Errorf("status %+v, %v: an edit in the checkout does not count", status, err)
	}
}

func TestACheckoutOfABranchThatTheIssuesOwnCheckoutHasOutIsNeitherFoundNorMade(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	name := CheckoutName("demo", issueBranch)
	gitIn(t, repo, "checkout", "-q", "-b", issueBranch)
	path := f.copyOf(repo, name)
	f.list = []ovnfsCheckout{{Name: name, Path: path, Source: repo}}
	req := ovnfsRequest(repo)
	req.WorkBranch = issueBranch
	o := f.backend()
	if found, ok := o.Find(t.Context(), req); ok {
		t.Errorf("find took a checkout beside the Issue's own: %+v", found)
	}
	if _, err := o.Ensure(t.Context(), req); err == nil || !strings.Contains(err.Error(), "own checkout") {
		t.Errorf("ensure: %v", err)
	}
	auto := Auto{Git: o.Git, Ovnfs: o, OnPath: func() bool { return true }}
	git := req
	git.GitOnly = true
	for _, r := range []Request{req, git} {
		if _, err := auto.Ensure(t.Context(), r); err == nil {
			t.Errorf("auto ensure (git only %v) went on", r.GitOnly)
		}
	}
}
