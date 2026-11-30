package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// noOvnfs is the runner of a Pane that has no ovnfs: every command fails as a missing program does.
func noOvnfs(context.Context, []string) ([]byte, error) { return nil, errors.New("ovnfs: not found") }

// paneWithoutOvnfs is an Auto of a Pane that has no ovnfs on its PATH, whose Issue has the ovnfs checkout `made` by a Pane that had.
func paneWithoutOvnfs(t *testing.T) (auto Auto, repo string, f *fakeOvnfs, made Result) {
	t.Helper()
	f = newFakeOvnfs(t)
	repo = repoFixture(t)
	var err error
	if made, err = f.backend().Ensure(t.Context(), ovnfsRequest(repo)); err != nil {
		t.Fatal(err)
	}
	f.ran = nil
	return Auto{Git: NewGit(), Ovnfs: Ovnfs{git: NewGit(), run: noOvnfs}, OnPath: func() bool { return false }, Mount: f.mount}, repo, f, made
}

func TestAPaneWithoutOvnfsShowsTheIssuesOvnfsCheckoutAndStartsNothingInIt(t *testing.T) {
	auto, repo, _, made := paneWithoutOvnfs(t)
	req := ovnfsRequest(repo)

	found, ok := auto.Find(t.Context(), req)
	if !ok || found.Backend != BackendOvnfs || found.Name != made.Name || !samePath(found.Path, made.Path) || found.Made {
		t.Fatalf("find %+v, %v, want the existing ovnfs checkout %s", found, ok, made.Path)
	}
	if !strings.Contains(found.Refusal, "not on the PATH") || !strings.Contains(found.Refusal, made.Path) {
		t.Errorf("the refusal is %q", found.Refusal)
	}
	for _, gitOnly := range []bool{false, true} {
		req.GitOnly = gitOnly
		if got, err := auto.Ensure(t.Context(), req); err == nil || !strings.Contains(err.Error(), "not on the PATH") {
			t.Errorf("ensure (git only %v): %+v, %v", gitOnly, got, err)
		}
	}
	if list := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Errorf("a second worktree was made:\n%s", list)
	}
	if _, err := os.Stat(made.Path); err != nil {
		t.Errorf("the checkout is gone: %v", err)
	}
}

func TestAPaneWithoutOvnfsReadsTheIssuesOvnfsCheckoutWithGitsOwnCountsAndNeverRemovesIt(t *testing.T) {
	auto, repo, f, made := paneWithoutOvnfs(t)
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo", Path: made.Path}

	status, found, err := auto.Status(t.Context(), lookup)
	if err != nil || !found || status.Backend != BackendOvnfs || !samePath(status.Path, made.Path) || status.Uncommitted || !status.Merged {
		t.Fatalf("status %+v, %v, %v", status, found, err)
	}
	commitIn(t, made.Path, "work.txt")
	if status, _, err := auto.Status(t.Context(), lookup); err != nil || status.Merged || status.Ahead != 1 {
		t.Errorf("after a commit: %+v, %v", status, err)
	}
	write(t, filepath.Join(made.Path, "notes.txt"), "mine\n")
	if status, _, err := auto.Status(t.Context(), lookup); err != nil || !status.Uncommitted {
		t.Errorf("after an edit: %+v, %v", status, err)
	}
	if _, err := auto.Remove(t.Context(), lookup); err == nil || !strings.Contains(err.Error(), "not on the PATH") {
		t.Errorf("remove: %v", err)
	}
	if _, err := os.Stat(made.Path); err != nil {
		t.Errorf("the checkout is gone: %v", err)
	}
	if len(f.ran) != 0 {
		t.Errorf("ovnfs ran: %v", f.ran)
	}
}

func TestAPaneWithoutOvnfsDoesNotTakeACheckoutMadeFromAnotherFolder(t *testing.T) {
	f := newFakeOvnfs(t)
	repo, other := repoFixture(t), repoFixture(t)
	name := CheckoutName("demo", issueBranch)
	path := f.copyOf(other, name)
	gitIn(t, path, "checkout", "-q", "-b", issueBranch)
	auto := Auto{Git: NewGit(), Ovnfs: Ovnfs{git: NewGit(), run: noOvnfs}, OnPath: func() bool { return false }, Mount: f.mount}
	if found, ok := auto.Find(t.Context(), ovnfsRequest(repo)); ok {
		t.Errorf("find took a checkout of another folder: %+v", found)
	}
	got, err := auto.Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil || got.Backend != BackendGit || !got.Made {
		t.Errorf("ensure %+v, %v, want a new git worktree", got, err)
	}
}

func TestAPaneWithoutOvnfsMakesAGitWorktreeWhenTheIssueHasNoOvnfsCheckout(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	auto := Auto{Git: NewGit(), Ovnfs: Ovnfs{git: NewGit(), run: noOvnfs}, OnPath: func() bool { return false }, Mount: f.mount}
	got, err := auto.Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	if got.Backend != BackendGit || !got.Made {
		t.Errorf("got %+v, want a new git worktree", got)
	}
}

func TestTheMountOvnfsMakesItsCheckoutsInIsReadInOvnfsOwnOrder(t *testing.T) {
	home := newFakeOvnfs(t).mount
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OVNFS_MOUNT", "")
	auto := Auto{}
	if got, want := auto.ovnfsMount(), filepath.Join(home, "checkouts"); got != want {
		t.Errorf("default mount %q, want %q", got, want)
	}
	write(t, filepath.Join(home, ".o2", "ovnfs.yml"), "state: /var/ovnfs\nmount: /mnt/co\n")
	if got := auto.ovnfsMount(); got != "/mnt/co" {
		t.Errorf("mount of ~/.o2/ovnfs.yml %q", got)
	}
	write(t, filepath.Join(home, ".o2", "ovnfs.yml"), "mount: ~/work/co\n")
	if got, want := auto.ovnfsMount(), filepath.Join(home, "work", "co"); got != want {
		t.Errorf("mount with a ~ %q, want %q", got, want)
	}
	t.Setenv("OVNFS_MOUNT", "/env/co")
	if got := auto.ovnfsMount(); got != "/env/co" {
		t.Errorf("OVNFS_MOUNT %q", got)
	}
	auto.Mount = "/set/co"
	if got := auto.ovnfsMount(); got != "/set/co" {
		t.Errorf("Auto.Mount %q", got)
	}
}

func TestAPaneWithoutOvnfsFindsACheckoutInTheMountOfOvnfsConfigFile(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	home := os.Getenv("HOME")
	t.Setenv("OVNFS_MOUNT", "")
	made, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(home, ".o2", "ovnfs.yml"), "mount: "+f.mount+"\n")
	auto := Auto{Git: NewGit(), Ovnfs: Ovnfs{git: NewGit(), run: noOvnfs}, OnPath: func() bool { return false }}
	if found, ok := auto.Find(t.Context(), ovnfsRequest(repo)); !ok || !samePath(found.Path, made.Path) {
		t.Errorf("find %+v, %v", found, ok)
	}
}

func TestAGitWorktreeAdoptedByTheOvnfsFirstStartCarriesTheBranchMarker(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	made, err := NewGit().Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	marker := gitIn(t, made.Path, "rev-parse", "--path-format=absolute", "--git-path", branchMarkerName)
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	auto := Auto{Git: NewGit(), Ovnfs: f.backend(), OnPath: func() bool { return true }}
	got, err := auto.Ensure(t.Context(), request(repo))
	if err != nil {
		t.Fatal(err)
	}
	if got.Backend != BackendGit || !samePath(got.Path, made.Path) {
		t.Fatalf("got %+v, want the worktree %s", got, made.Path)
	}
	if text, err := os.ReadFile(marker); err != nil || strings.Fields(string(text))[0] != made.Branch || strings.Fields(string(text))[1] != issueUID {
		t.Errorf("marker = %q, %v, want the branch %q and the Issue %q", text, err, made.Branch, issueUID)
	}
}

func TestAnOvnfsCheckoutAdoptedWhereGitIsForcedCarriesTheBranchMarker(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	name := CheckoutName("demo", issueBranch)
	path := f.copyOf(repo, name)
	gitIn(t, path, "checkout", "-q", "-b", issueBranch)
	f.list = []ovnfsCheckout{{Name: name, Path: path, Source: repo}}
	auto := Auto{Git: NewGit(), Ovnfs: f.backend(), OnPath: func() bool { return true }}
	req := ovnfsRequest(repo)
	req.GitOnly = true
	if _, err := auto.Ensure(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if !auto.Ovnfs.git.marked(t.Context(), path, issueBranch) {
		t.Error("the adopted checkout carries no marker")
	}
}

func TestAutoRemovesTheGitWorktreeTheCardShowedWhenTheOvnfsCheckoutIsNotTheOne(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	o := f.backend()
	checkout, err := o.Ensure(t.Context(), ovnfsRequest(repo))
	if err != nil {
		t.Fatal(err)
	}
	// The Issue also has a git worktree, which is the one the card showed.
	other := filepath.Join(filepath.Dir(repo), "demo-worktrees", "omp-ab12-make-the-worktree-tracer")
	gitIn(t, repo, "worktree", "add", "-q", "-b", issueBranch, other)
	auto := Auto{Git: o.git, Ovnfs: o, OnPath: func() bool { return true }}
	lookup := Lookup{Dir: repo, WorkBranch: issueBranch, Project: "demo", Path: other}
	if _, err := auto.Remove(t.Context(), lookup); err != nil {
		t.Errorf("remove: %v", err)
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Errorf("the git worktree is still there: %v", err)
	}
	if _, err := os.Stat(checkout.Path); err != nil {
		t.Errorf("the ovnfs checkout is gone: %v", err)
	}
}

func TestAGitOnlyStartInAnIssueWithAnOvnfsCheckoutThatOvnfsCannotAnswerForIsNotTheCheckoutsRefusal(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	if _, err := f.backend().Ensure(t.Context(), ovnfsRequest(repo)); err != nil {
		t.Fatal(err)
	}
	silent := NewOvnfs(NewGit(), func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "version" {
			return nil, errors.New("exit status 1: boom")
		}
		return f.run(ctx, args)
	})
	auto := Auto{Git: NewGit(), Ovnfs: silent, OnPath: func() bool { return true }}
	req := ovnfsRequest(repo)
	req.GitOnly = true
	_, err := auto.Ensure(t.Context(), req)
	if _, ofCheckout := errors.AsType[CheckoutError](err); err == nil || ofCheckout || !strings.Contains(err.Error(), "ovnfs does not answer") {
		t.Errorf("ensure: %v, want this Issue's plain refusal saying ovnfs does not answer", err)
	}
}
