package worktree

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/gittest"
)

func TestTheCheckoutNameIsTheProjectAndBranchInOvnfsNameRuleCutTo64(t *testing.T) {
	long := strings.Repeat("x", 80)
	for name, c := range map[string]struct{ project, branch, want string }{
		"slashes become hyphens":     {"demo", "omp/ab12-fix-it", "demo-omp-ab12-fix-it"},
		"lowercased":                 {"Demo", "Omp/AB12-Fix", "demo-omp-ab12-fix"},
		"outside the rule becomes -": {"my proj", "dana/ab12-é#1", "my-proj-dana-ab12---1"},
		"dots and underscores stay":  {"a.b_c", "x/y", "a.b_c-x-y"},
		"cut to 64 characters":       {"demo", long, "demo-" + long[:59]},
		"a multi-byte rune is one -": {"demo", "ü", "demo--"},
	} {
		if got := CheckoutName(c.project, c.branch); got != c.want || len(got) > 64 {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// fakeOvnfs stands in for ovnfs, with the layout and the refusals the real ovnfs v0.11 has (read off the real tool): `new` makes a
// checkout in mount whose `.git` is a file that points at a git folder of its own under state, outside the checkout, with the
// folder's objects reached as an alternate, no worktree records and an empty HEAD reflog, all the folder's branches as local
// branches, and `ovnfs.checkout` in its configuration; `ls` lists what exists; `rm` deletes one; and `land` refuses a checkout with
// any change in its files unless it is given --skip-dirty. A checkout is hidden from `ls` until it has been asked for hideFor times.
type fakeOvnfs struct {
	t       *testing.T
	mount   string
	state   string
	list    []ovnfsCheckout
	newErr  error
	hideFor int
	asked   int
	ran     []string
	// lands are the arguments of every land.
	lands [][]string
	// prepare runs on a new checkout before `new` returns, to put in it what a real copy would carry.
	prepare func(path string)
	// landPending makes a land dry run report commits to land.
	landPending bool
}

func newFakeOvnfs(t *testing.T) *fakeOvnfs {
	t.Helper()
	gittest.Isolate(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &fakeOvnfs{t: t, mount: root, state: state}
}

// copyOf makes a checkout of source as ovnfs does: the branches of source are local branches of the copy, and HEAD is rev (the
// branch source has out when empty).
func (f *fakeOvnfs) copyOf(source, name string, rev ...string) string {
	f.t.Helper()
	path := filepath.Join(f.mount, name)
	gitdir := filepath.Join(f.state, "git", name)
	if err := os.MkdirAll(filepath.Dir(gitdir), 0o755); err != nil {
		f.t.Fatal(err)
	}
	gitIn(f.t, f.mount, "clone", "-q", "--shared", "--separate-git-dir", gitdir, source, path)
	for _, b := range strings.Fields(gitIn(f.t, source, "branch", "--format=%(refname:short)")) {
		if _, err := exec.Command("git", "-C", path, "rev-parse", "--verify", "-q", "refs/heads/"+b).Output(); err != nil {
			gitIn(f.t, path, "branch", "--no-track", b, "origin/"+b)
		}
	}
	if len(rev) > 0 && rev[0] != "" {
		gitIn(f.t, path, "checkout", "-q", rev[0])
	}
	gitIn(f.t, path, "remote", "remove", "origin")
	gitIn(f.t, path, "config", "ovnfs.checkout", name)
	if err := os.RemoveAll(filepath.Join(gitdir, "logs")); err != nil {
		f.t.Fatal(err)
	}
	return path
}

func (f *fakeOvnfs) run(_ context.Context, args []string) ([]byte, error) {
	f.ran = append(f.ran, args[0])
	switch args[0] {
	case "ls":
		f.asked++
		shown := []ovnfsCheckout{}
		if f.asked > f.hideFor {
			shown = f.list
		}
		return json.Marshal(map[string]any{"checkouts": shown})
	case "new":
		if f.newErr != nil {
			return nil, f.newErr
		}
		var name, rev string
		for i, a := range args {
			if v, ok := strings.CutPrefix(a, "--name="); ok {
				name = v
			}
			if a == "--rev" && i+1 < len(args) {
				rev = args[i+1]
			}
		}
		source := args[len(args)-1]
		c := ovnfsCheckout{Name: name, Path: f.copyOf(source, name, rev), Source: source}
		if f.prepare != nil {
			f.prepare(c.Path)
		}
		f.list = append(f.list, c)
		return json.Marshal(map[string]any{"checkout": c})
	case "rm":
		name := args[len(args)-1]
		return []byte("{}"), errors.Join(os.RemoveAll(filepath.Join(f.mount, name)), os.RemoveAll(filepath.Join(f.state, "git", name)))
	case "land":
		// Only the dry run: it reports a change to land when landPending says so.
		f.lands = append(f.lands, args)
		for _, c := range f.list {
			if _, err := gitRaw(c.Source, "symbolic-ref", "-q", "HEAD"); c.Name == args[1] && err != nil {
				return nil, errors.New("conflict: HEAD is detached in " + c.Source + ", so there is no branch to land on")
			}
		}
		if !slices.Contains(args, "--skip-dirty") {
			if out, _ := gitRaw(filepath.Join(f.mount, args[1]), "status", "--porcelain", "--untracked-files=all"); strings.TrimSpace(out) != "" {
				return nil, errors.New("conflict: checkout " + args[1] + " has uncommitted source changes in " + strings.Fields(out)[1] + "; commit them there, then land again")
			}
		}
		if f.landPending {
			return []byte(`{"commit":"b","old":"a"}`), nil
		}
		return []byte(`{"commit":"a","old":"a"}`), nil
	}
	f.t.Errorf("ovnfs ran %q", args)
	return nil, errors.New("unexpected")
}

func (f *fakeOvnfs) backend() Ovnfs {
	return Ovnfs{git: NewGit(), run: f.run}
}

func TestTheIssuesOwnOvnfsCheckoutIsNeverTakenForItsWorktree(t *testing.T) {
	f := newFakeOvnfs(t)
	source := repoFixture(t)
	own := f.copyOf(source, "mine")
	const branch = "omp/ab12-make-the-worktree-tracer"
	gitIn(t, own, "checkout", "-q", "-b", branch)
	f.list = []ovnfsCheckout{{Name: "mine", Path: own, Source: source}}
	req := request(own)
	req.WorkBranch = branch
	o := f.backend()
	if found, ok := o.Find(t.Context(), req); ok {
		t.Errorf("find took the Issue's own checkout: %+v", found)
	}
	if _, ok, err := o.Status(t.Context(), Lookup{Dir: own, WorkBranch: branch}); ok || err != nil {
		t.Errorf("status of the Issue's own checkout: found %v, %v", ok, err)
	}
	auto := Auto{Git: o.git, Ovnfs: o, OnPath: func() bool { return true }}
	if found, ok := auto.Find(t.Context(), req); ok {
		t.Errorf("auto took the Issue's own checkout: %+v", found)
	}
}

func TestAnExistingBranchIsCheckedOutInTheNewOvnfsCheckoutWithItsCommits(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	const branch = "omp/ab12-make-the-worktree-tracer"
	gitIn(t, repo, "checkout", "-q", "-b", branch)
	write(t, filepath.Join(repo, "kept.txt"), "kept\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "kept work")
	gitIn(t, repo, "checkout", "-q", "main")
	req := request(repo)
	req.Project = "demo"
	got, err := f.backend().Ensure(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Made || got.BranchMade || got.Branch != branch || got.Upstream != "main" {
		t.Fatalf("got %+v", got)
	}
	if on := gitIn(t, got.Path, "symbolic-ref", "--short", "HEAD"); on != branch {
		t.Errorf("the checkout is on %q", on)
	}
	if _, err := os.Stat(filepath.Join(got.Path, "kept.txt")); err != nil {
		t.Errorf("the branch's commit is not in the checkout: %v", err)
	}
	if up := gitIn(t, got.Path, "rev-parse", "--abbrev-ref", branch+"@{upstream}"); up != "main" {
		t.Errorf("the branch tracks %q", up)
	}
}

func TestAStartWhoseOvnfsNewFailsAndThatFindsNoCheckoutRefusesWithOvnfsWords(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	f.newErr = errors.New("ovnfs: out of space")
	o := f.backend()
	if _, err := o.Ensure(t.Context(), request(repo)); err == nil || !strings.Contains(err.Error(), "out of space") {
		t.Errorf("error %v", err)
	}
}

func TestATeamStartChecksTheBackendItWouldUse(t *testing.T) {
	f := newFakeOvnfs(t)
	repo := repoFixture(t)
	down := errors.New("ovnfs daemon is down")
	failing := Ovnfs{git: NewGit(), run: func(context.Context, []string) ([]byte, error) { return nil, down }}
	auto := Auto{Git: NewGit(), Ovnfs: failing, OnPath: func() bool { return true }}
	if err := auto.Check(t.Context(), request(repo)); !errors.Is(err, down) {
		t.Errorf("ovnfs chosen and failing: %v", err)
	}
	git := request(repo)
	git.GitOnly = true
	if err := auto.Check(t.Context(), git); err != nil {
		t.Errorf("git forced: %v", err)
	}
	auto.OnPath = func() bool { return false }
	if err := auto.Check(t.Context(), request(repo)); err != nil {
		t.Errorf("ovnfs not on the path: %v", err)
	}
	auto = Auto{Git: NewGit(), Ovnfs: f.backend(), OnPath: func() bool { return true }}
	if err := auto.Check(t.Context(), request(repo)); err != nil {
		t.Errorf("ovnfs answering: %v", err)
	}
	if err := auto.Check(t.Context(), request(t.TempDir())); err == nil {
		t.Error("a folder outside git passed")
	}
}
