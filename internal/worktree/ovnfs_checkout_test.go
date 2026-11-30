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

func TestAnExistingBranchThatTheFoldersWorktreeHoldsIsStillCheckedOutInTheNewCheckout(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	gitIn(t, repo, "branch", issueBranch)
	// The folder's worktree holds the branch; ovnfs brings no worktree records, so the checkout can have it out.
	gitIn(t, repo, "worktree", "add", "-q", filepath.Join(filepath.Dir(repo), "elsewhere"), issueBranch)
	got, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	if on := gitIn(t, got.Path, "symbolic-ref", "--short", "HEAD"); on != issueBranch || got.BranchMade {
		t.Errorf("the checkout is on %q, result %+v", on, got)
	}
	gitIn(t, got.Path, "switch", "-q", "--detach")
	if out, err := gitRaw(got.Path, "switch", "-q", issueBranch); err != nil {
		t.Errorf("switching back to the branch: %v\n%s", err, out)
	}
}

func TestABindingThatIsUntrackedAndNotIgnoredIsCopiedIntoTheCheckoutAndIsNotWork(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".kata.toml"), "project = \"demo\"\n")
	write(t, filepath.Join(repo, ".kata.local.toml"), "actor = \"dana\"\n")
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{".kata.toml": "project = \"demo\"\n", ".kata.local.toml": "actor = \"dana\"\n"} {
		if got, err := os.ReadFile(filepath.Join(made.StartDir, name)); err != nil || string(got) != want {
			t.Errorf("%s in the checkout: %q, %v", name, got, err)
		}
	}
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}
	if status, _, err := f.backend().Status(t.Context(), lookup); err != nil || status.Uncommitted {
		t.Errorf("the binding copies count as work: %+v, %v", status, err)
	}
}

func TestABindingCopyAHookMadeWithTheSameBytesIsNotWorkAndAnEditedOneIs(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".kata.toml"), "project = \"demo\"\n")
	f.prepare = func(path string) { write(t, filepath.Join(path, ".kata.toml"), "project = \"demo\"\n") }
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}
	if status, _, err := f.backend().Status(t.Context(), lookup); err != nil || status.Uncommitted {
		t.Fatalf("a hook's copy counts as work: %+v, %v", status, err)
	}
	write(t, filepath.Join(made.Path, ".kata.toml"), "project = \"other\"\n")
	if status, _, err := f.backend().Status(t.Context(), lookup); err != nil || !status.Uncommitted {
		t.Errorf("an edited binding is not work: %+v, %v", status, err)
	}
	if err := f.backend().Undo(t.Context(), made); err == nil {
		t.Error("Undo removed a checkout with an edited binding")
	}
}

func TestAFileTheFolderIgnoresOnlyByAnUncommittedRuleIsNotWork(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".git", "info", "exclude"), "*.cache\n")
	f.prepare = func(path string) { write(t, filepath.Join(path, "build.cache"), "x\n") }
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}
	if status, _, err := f.backend().Status(t.Context(), lookup); err != nil || status.Uncommitted {
		t.Errorf("an ignored file counts as work: %+v, %v", status, err)
	}
	write(t, filepath.Join(made.Path, "notes.txt"), "mine\n")
	if status, _, err := f.backend().Status(t.Context(), lookup); err != nil || !status.Uncommitted {
		t.Errorf("an untracked file that nothing ignores is not work: %+v, %v", status, err)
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

func TestEveryUntrackedFileInAnOvnfsCheckoutIsWork(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}
	if status, _, err := f.backend().Status(t.Context(), lookup); err != nil || status.Uncommitted {
		t.Fatalf("a fresh checkout: %+v, %v", status, err)
	}
	// Files that `ovnfs diff` does not list (keys, credentials, environment files) are the agent's work all the same.
	for _, name := range []string{"server.pem", ".env.local", "credentials.json"} {
		write(t, filepath.Join(made.Path, name), "secret\n")
		if status, _, err := f.backend().Status(t.Context(), lookup); err != nil || !status.Uncommitted {
			t.Errorf("%s: status %+v, %v: an untracked file does not count as work", name, status, err)
		}
		if _, err := f.backend().Remove(t.Context(), lookup); err == nil || !strings.Contains(err.Error(), "uncommitted") {
			t.Errorf("%s: remove: %v", name, err)
		}
		if err := f.backend().Undo(t.Context(), made); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: a rollback over an untracked file: %v", name, err)
		}
		if err := os.Remove(filepath.Join(made.Path, name)); err != nil {
			t.Fatal(err)
		}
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
		path := f.copyOf(repo, name)
		gitIn(t, path, "checkout", "-q", "-b", "someone/else")
		f.list = []ovnfsCheckout{{Name: name, Path: path, Source: repo}}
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
		path := filepath.Join(filepath.Dir(repo), "demo-worktrees", "omp-ab12-make-the-worktree-tracer")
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
	auto := Auto{Git: o.git, Ovnfs: o, OnPath: func() bool { return true }}
	git := req
	git.GitOnly = true
	for _, r := range []Request{req, git} {
		if _, err := auto.Ensure(t.Context(), r); err == nil {
			t.Errorf("auto ensure (git only %v) went on", r.GitOnly)
		}
	}
}

func TestAnOvnfsNewThatLeftACheckoutBehindDoesNotBlockTheNextStart(t *testing.T) {
	name := CheckoutName("demo", issueBranch)
	for label, kill := range map[string]error{"a failed new": errors.New("ovnfs: new failed"), "a killed client": context.DeadlineExceeded} {
		t.Run(label, func(t *testing.T) {
			f := newFakeOvnfs(t)
			repo := repoFixture(t)
			// The daemon finished the checkout after the client was gone: it is clean, on the base, with no branch of the Issue.
			path := f.copyOf(repo, name)
			f.list = []ovnfsCheckout{{Name: name, Path: path, Source: repo}}
			f.newErr = kill
			got, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
			if err != nil {
				t.Fatalf("ensure: %v", err)
			}
			if got.Path != path || !got.Made || !got.BranchMade {
				t.Errorf("got %+v", got)
			}
			if on := gitIn(t, path, "symbolic-ref", "--short", "HEAD"); on != issueBranch {
				t.Errorf("the checkout is on %q", on)
			}
			if up := gitIn(t, path, "rev-parse", "--abbrev-ref", issueBranch+"@{upstream}"); up != "main" {
				t.Errorf("the branch tracks %q", up)
			}
		})
	}
	t.Run("a leftover with edits in it is not taken", func(t *testing.T) {
		f := newFakeOvnfs(t)
		repo := repoFixture(t)
		path := f.copyOf(repo, name)
		write(t, filepath.Join(path, "notes.txt"), "mine\n")
		f.list = []ovnfsCheckout{{Name: name, Path: path, Source: repo}}
		f.newErr = errors.New("ovnfs: new failed")
		if _, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo)); err == nil || !strings.Contains(err.Error(), "is taken") {
			t.Errorf("error %v", err)
		}
	})
}

func TestARenamedProjectKeepsTheIssuesOvnfsCheckout(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	o := f.backend()
	made, err := o.Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil || !made.Made {
		t.Fatalf("ensure: %+v, %v", made, err)
	}
	renamed := ovnfsRequest(repo)
	renamed.Project = "renamed"
	renamed.WorkBranch = issueBranch
	news := len(f.list)
	got, err := o.Ensure(t.Context(), renamed)
	if err != nil || got.Made || got.Path != made.Path || got.Name != made.Name || len(f.list) != news {
		t.Fatalf("ensure after the rename: %+v, %v (%d checkouts)", got, err, len(f.list))
	}
	if found, ok := o.Find(t.Context(), renamed); !ok || found.Path != made.Path {
		t.Errorf("find: %+v, %v", found, ok)
	}
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "renamed"}
	if status, ok, err := o.Status(t.Context(), lookup); !ok || err != nil || status.Path != made.Path {
		t.Errorf("status: %+v, %v, %v", status, ok, err)
	}
	if _, err := o.Remove(t.Context(), lookup); err != nil {
		t.Errorf("remove: %v", err)
	}
}

func TestStatusAndRemoveSkipACheckoutBesideTheIssuesOwnCheckoutThatHasTheBranchOut(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	name := CheckoutName("demo", issueBranch)
	gitIn(t, repo, "checkout", "-q", "-b", issueBranch)
	path := f.copyOf(repo, name)
	f.list = []ovnfsCheckout{{Name: name, Path: path, Source: repo}}
	o := f.backend()
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}
	auto := Auto{Git: o.git, Ovnfs: o, OnPath: func() bool { return true }}
	if _, found, err := o.Status(t.Context(), lookup); found || err != nil {
		t.Errorf("ovnfs status: %v, %v", found, err)
	}
	if _, err := o.Remove(t.Context(), lookup); !errors.Is(err, ErrNoWorktree) {
		t.Errorf("ovnfs remove: %v", err)
	}
	if _, found, _ := auto.Status(t.Context(), lookup); found {
		t.Error("auto status found the checkout")
	}
	if _, err := auto.Remove(t.Context(), lookup); err == nil || slices.Contains(f.ran, "rm") {
		t.Errorf("auto remove: %v", err)
	}
}

func TestRemovalByFolderSkipsTheIssuesOwnCheckoutWhenTheEntryNamesIt(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	name := CheckoutName("demo", issueBranch)
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	o := f.backend()
	other := repoFixture(t)
	if done, err := o.RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: issueBranch, Checkout: other}); done || err != nil || slices.Contains(f.ran, "rm") {
		t.Fatalf("a checkout of another folder: %v, %v", done, err)
	}
	// The person's own checkout is an ovnfs checkout of the folder with the name that fits and the branch out: it is not the Issue's.
	own := Lookup{Dir: made.Path, WorkBranch: issueBranch, Checkout: made.Path}
	if done, err := o.RemoveIfDone(t.Context(), own); done || err != nil || slices.Contains(f.ran, "rm") {
		t.Fatalf("the Issue's own checkout: %v, %v", done, err)
	}
	if done, err := o.RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: issueBranch, Checkout: repo}); !done || err != nil {
		t.Errorf("the entry's checkout: %v, %v (%s)", done, err, name)
	}
}

func TestAutoRemoveLeavesAnOvnfsCheckoutOtherThanTheOneTheCardShowed(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	o := f.backend()
	auto := Auto{Git: o.git, Ovnfs: o, OnPath: func() bool { return true }}
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo", Path: filepath.Join(f.mount, "elsewhere")}
	// Auto reads the card's worktree as Status does: an ovnfs checkout that is not it is left, and git answers for the folder.
	if _, err := auto.Remove(t.Context(), lookup); !errors.Is(err, ErrNoWorktree) {
		t.Errorf("auto remove: %v", err)
	}
	if _, err := o.Remove(t.Context(), lookup); err == nil || !strings.Contains(err.Error(), "not the worktree recorded") {
		t.Errorf("ovnfs remove: %v", err)
	}
	if slices.Contains(f.ran, "rm") {
		t.Error("ovnfs rm ran")
	}
	lookup.Path = made.Path
	if _, err := auto.Remove(t.Context(), lookup); err != nil {
		t.Errorf("the checkout the card showed: %v", err)
	}
}

func TestEditsWrittenAfterTheCleanlinessCheckKeepTheCheckout(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	o := f.backend()
	// The land dry run is the last thing the state read asks of ovnfs: an edit written as it answers lands between the check and the rm.
	o.run = func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "land" {
			write(t, filepath.Join(made.Path, "late.txt"), "late\n")
		}
		return f.run(ctx, args)
	}
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}
	if _, err := o.Remove(t.Context(), lookup); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Errorf("remove: %v", err)
	}
	if done, err := o.RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: issueBranch}); done || err != nil {
		t.Errorf("RemoveIfDone: %v, %v", done, err)
	}
	if slices.Contains(f.ran, "rm") {
		t.Error("ovnfs rm ran over the late edit")
	}
}

func TestAnOvnfsCheckoutThatHoldsOnlyBindingCopiesOrIgnoredFilesIsRemovedByEveryRemoval(t *testing.T) {
	setups := map[string]func(f *fakeOvnfs, repo string){
		"a binding copy": func(f *fakeOvnfs, repo string) {
			write(t, filepath.Join(repo, ".kata.toml"), "project = \"demo\"\n")
		},
		"a file only an uncommitted ignore rule covers": func(f *fakeOvnfs, repo string) {
			write(t, filepath.Join(repo, ".git", "info", "exclude"), "*.cache\n")
			f.prepare = func(path string) { write(t, filepath.Join(path, "build.cache"), "x\n") }
		},
	}
	removals := map[string]func(o Ovnfs, made Result, lookup Lookup) error{
		"Remove": func(o Ovnfs, _ Result, lookup Lookup) error {
			_, err := o.Remove(t.Context(), lookup)
			return err
		},
		"RemoveIfDone": func(o Ovnfs, made Result, _ Lookup) error {
			done, err := o.RemoveIfDone(t.Context(), Lookup{Dir: made.Path, WorkBranch: issueBranch})
			if err == nil && !done {
				err = errors.New("RemoveIfDone left the checkout")
			}
			return err
		},
		"Undo": func(o Ovnfs, made Result, _ Lookup) error { return o.Undo(t.Context(), made) },
	}
	for setupLabel, setup := range setups {
		for removalLabel, remove := range removals {
			t.Run(setupLabel+", "+removalLabel, func(t *testing.T) {
				f := newFakeOvnfs(t)
				repo := repoFixture(t)
				setup(f, repo)
				made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
				if err != nil {
					t.Fatal(err)
				}
				lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}
				status, _, err := f.backend().Status(t.Context(), lookup)
				if err != nil || status.Uncommitted || !status.Merged {
					t.Fatalf("status %+v, %v", status, err)
				}
				if err := remove(f.backend(), made, lookup); err != nil {
					t.Errorf("the removal refused what the status read as clean and landed: %v", err)
				}
				if _, err := os.Stat(made.Path); !os.IsNotExist(err) {
					t.Errorf("the checkout is still there: %v", err)
				}
			})
		}
	}
}

func TestALandDryRunIsAskedWithSkipDirtyForTheCopiesOvnfsWouldRefuse(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".kata.toml"), "project = \"demo\"\n")
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	// What real ovnfs does with a copied binding: land refuses it as uncommitted source changes, unless told to skip them.
	if _, err := f.run(t.Context(), []string{"land", made.Name, "--dry-run"}); err == nil || !strings.Contains(err.Error(), ".kata.toml") {
		t.Fatalf("the fake land accepted a checkout with an untracked file: %v", err)
	}
	status, _, err := f.backend().Status(t.Context(), Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"})
	if err != nil || !status.Merged || status.Uncommitted {
		t.Errorf("status %+v, %v", status, err)
	}
	if last := f.lands[len(f.lands)-1]; !slices.Contains(last, "--skip-dirty") {
		t.Errorf("land asked as %v", last)
	}
}

func TestAFoldersDetachedHeadKeepsItsOvnfsCheckoutForTheCardAndTheRemoval(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	if _, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo)); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "checkout", "-q", "--detach")
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}
	if status, found, err := f.backend().Status(t.Context(), lookup); err != nil || !found || !status.Merged {
		t.Fatalf("status %+v, %v, %v", status, found, err)
	}
	if _, err := f.backend().Remove(t.Context(), lookup); err != nil {
		t.Errorf("Remove: %v", err)
	}
}

func TestAnOvnfsNewLeftoverIsTakenOnlyWhenNothingHasTouchedItSince(t *testing.T) {
	name := CheckoutName("demo", issueBranch)
	failed := errors.New("ovnfs: new failed")
	t.Run("one that someone has committed in is a person's checkout", func(t *testing.T) {
		f := newFakeOvnfs(t)
		repo := repoFixture(t)
		path := f.copyOf(repo, name)
		commitIn(t, path, "theirs.txt")
		f.list = []ovnfsCheckout{{Name: name, Path: path, Source: repo}}
		f.newErr = failed
		if _, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo)); err == nil || !strings.Contains(err.Error(), "is taken") {
			t.Errorf("error %v", err)
		}
		if _, err := os.Stat(path); err != nil {
			t.Errorf("the checkout is gone: %v", err)
		}
	})
	t.Run("one that another Issue's start has marked is not taken", func(t *testing.T) {
		f := newFakeOvnfs(t)
		repo := repoFixture(t)
		path := f.copyOf(repo, name)
		if err := f.backend().git.markWorktree(t.Context(), path, "omp/cd34-another-issue", ""); err != nil {
			t.Fatal(err)
		}
		f.list = []ovnfsCheckout{{Name: name, Path: path, Source: repo}}
		f.newErr = failed
		if _, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo)); err == nil || !strings.Contains(err.Error(), "is taken") {
			t.Errorf("error %v", err)
		}
	})
	t.Run("one left on the branch the folder has since left is still the start's", func(t *testing.T) {
		f := newFakeOvnfs(t)
		repo := repoFixture(t)
		gitIn(t, repo, "branch", "dev")
		path := f.copyOf(repo, name)
		gitIn(t, repo, "checkout", "-q", "dev")
		f.list = []ovnfsCheckout{{Name: name, Path: path, Source: repo}}
		f.newErr = failed
		got, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
		if err != nil || got.Path != path || !got.Made || got.Upstream != "dev" {
			t.Fatalf("ensure %+v, %v", got, err)
		}
	})
}

func TestACheckoutThatOnlyHasANameThatFitsTheBranchIsTheIssuesAfterARenameOnlyWithItsMarker(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	name := "theirs-" + strings.ReplaceAll(issueBranch, "/", "-")
	path := f.copyOf(repo, name)
	gitIn(t, path, "checkout", "-q", "-b", issueBranch)
	f.list = []ovnfsCheckout{{Name: name, Path: path, Source: repo}}
	o := f.backend()
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}
	if c, found, err := o.resolve(t.Context(), lookup); found || err != nil {
		t.Fatalf("a person's checkout was taken after a rename: %+v, %v", c, err)
	}
	if done, err := o.RemoveIfDone(t.Context(), Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo"}); done || err != nil {
		t.Errorf("RemoveIfDone: %v, %v", done, err)
	}
	if err := o.git.markWorktree(t.Context(), path, issueBranch, ""); err != nil {
		t.Fatal(err)
	}
	if _, found, err := o.resolve(t.Context(), lookup); !found || err != nil {
		t.Errorf("a marked checkout after a rename: %v, %v", found, err)
	}
}

func TestAnOvnfsCheckoutIsMarkedWhenItIsMadeAndWhenItIsReused(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	o := f.backend()
	made, err := o.Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	if !o.git.marked(t.Context(), made.Path, issueBranch) {
		t.Fatal("a new checkout carries no marker")
	}
	marker := gitIn(t, made.Path, "rev-parse", "--path-format=absolute", "--git-path", branchMarkerName)
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if _, err := o.Ensure(t.Context(), ovnfsRequest(repo)); err != nil {
		t.Fatal(err)
	}
	if !o.git.marked(t.Context(), made.Path, issueBranch) {
		t.Error("a reused checkout carries no marker")
	}
}

func TestTheFilesAFolderIgnoresAreReadFromGitIgnoreByPath(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	write(t, filepath.Join(repo, ".git", "info", "exclude"), "*.cache\n")
	o := f.backend()
	got, err := o.ignored(t.Context(), repo, []string{"a.cache", "b.txt", "dir/c.cache", "dir/d.txt", "name with space.cache"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"a.cache": true, "dir/c.cache": true, "name with space.cache": true}
	if len(got) != len(want) {
		t.Fatalf("ignored %v, want %v", got, want)
	}
	for path := range want {
		if !got[path] {
			t.Errorf("%s is not ignored: %v", path, got)
		}
	}
	if none, err := o.ignored(t.Context(), repo, []string{"b.txt"}); err != nil || len(none) != 0 {
		t.Errorf("nothing ignored: %v, %v", none, err)
	}
}

func TestAnOvnfsCheckoutHasTheLayoutOfARealOne(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	path := f.copyOf(repo, "demo-x")
	if info, err := os.Lstat(filepath.Join(path, ".git")); err != nil || info.IsDir() {
		t.Errorf(".git is not a gitdir file: %v", err)
	}
	gitdir := gitIn(t, path, "rev-parse", "--path-format=absolute", "--git-dir")
	if within(path, gitdir) {
		t.Errorf("the git folder %s is inside the checkout", gitdir)
	}
	if _, err := os.Stat(filepath.Join(gitdir, "worktrees")); !os.IsNotExist(err) {
		t.Errorf("the checkout has worktree records: %v", err)
	}
	if log := gitIn(t, path, "reflog", "show", "HEAD"); log != "" {
		t.Errorf("the reflog of a new checkout is %q", log)
	}
}
