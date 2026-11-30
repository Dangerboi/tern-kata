package worktree

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

// noOvnfs is the runner of a Pane that has no ovnfs: every command fails as a missing program does.
func noOvnfs(context.Context, []string) ([]byte, error) { return nil, errors.New("ovnfs: not found") }

func TestAPaneWithoutOvnfsUsesTheIssuesOvnfsCheckoutAndMakesNoSecondWorktree(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	req := request(repo)
	req.Project = "demo"
	req.WorkBranch = "omp/ab12-make-the-worktree-tracer"
	name := CheckoutName(req.Project, req.WorkBranch)
	path := f.copyOf(repo, name)
	gitIn(t, path, "checkout", "-q", "-b", req.WorkBranch)
	gitIn(t, path, "config", "ovnfs.checkout", name)
	auto := Auto{Git: NewGit(), Ovnfs: Ovnfs{git: NewGit(), run: noOvnfs}, OnPath: func() bool { return false }, Mount: f.mount}
	got, err := auto.Ensure(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Backend != BackendOvnfs || got.Name != name || !samePath(got.Path, path) || got.Made {
		t.Errorf("got %+v, want the existing ovnfs checkout %s", got, path)
	}
	if list := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Errorf("a second worktree was made:\n%s", list)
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
