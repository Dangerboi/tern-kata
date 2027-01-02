package data

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

// folderOf makes a folder bound to the Project, "" for one that is not bound.
func folderOf(t *testing.T, project string) string {
	t.Helper()
	dir := t.TempDir()
	if project != "" {
		if err := os.WriteFile(filepath.Join(dir, ".kata.toml"), []byte("version = 1\n\n[project]\nname = \""+project+"\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestTheCrunchFolderOfAProjectIsFoundFromAnyFolder(t *testing.T) {
	here, other, running, configured, last, moved, bare := folderOf(t, "work"), folderOf(t, "play"), folderOf(t, "work"), folderOf(t, "work"), folderOf(t, "work"), folderOf(t, "else"), folderOf(t, "")
	gone := filepath.Join(t.TempDir(), "gone")
	for name, tc := range map[string]struct {
		from, running, configured, last string
		want, refused                   string
	}{
		"its own folder before all":          {from: here, running: running, configured: configured, last: last, want: here},
		"where its run works":                {from: other, running: running, configured: configured, last: last, want: running},
		"a run's folder that is gone":        {from: other, running: gone, configured: configured, last: last, want: configured},
		"agent.toml before the last run":     {from: other, configured: configured, last: last, want: configured},
		"the last run's":                     {from: other, last: last, want: last},
		"from a folder with no Project":      {from: bare, last: last, want: last},
		"a last folder that is gone":         {from: other, last: gone, refused: "no checkout is known for Project \"work\""},
		"a last folder of another Project":   {from: other, last: moved, refused: "no checkout is known for Project \"work\""},
		"nothing names one":                  {from: other, refused: "[projects.work] checkout to agent.toml"},
		"agent.toml names an unbound one":    {from: other, configured: bare, last: last, refused: "is not bound to it; run `kata init --project 'work'` there"},
		"agent.toml names another Project's": {from: other, configured: moved, refused: "is not bound to it"},
	} {
		t.Run(name, func(t *testing.T) {
			dirs := worker.Dirs{Config: t.TempDir(), State: t.TempDir()}
			g := &Gateway{workerDirs: func() (worker.Dirs, error) { return dirs, nil }}
			path := CrunchFile(dirs.State)
			if tc.last != "" {
				if err := os.WriteFile(filepath.Join(dirs.State, FoldersFile), []byte(`{"folders":{"work":"`+filepath.ToSlash(tc.last)+`"}}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.running != "" {
				if err := AddCrunchRun(path, model.CrunchRun{IssueUID: "on", ProjectID: 9, Project: "work", Checkout: tc.running}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.configured != "" {
				if err := os.WriteFile(filepath.Join(dirs.Config, AgentConfigFile), []byte("[projects.work]\ncheckout = '"+tc.configured+"'\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := g.CrunchFolder(t.Context(), tc.from, "work")
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) {
					t.Fatalf("folder %q, error %v, want a refusal with %q", got, err, tc.refused)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("folder %q (%v), want %q", got, err, tc.want)
			}
		})
	}
}

func TestAProjectsFolderIsNotedOnceAndReplacedWhenItIsGone(t *testing.T) {
	state, first, second, bare := t.TempDir(), folderOf(t, "work"), folderOf(t, "work"), folderOf(t, "")
	note := func(dir, want string) {
		t.Helper()
		if err := RememberFolder(t.Context(), state, dir); err != nil {
			t.Fatal(err)
		}
		if got := knownFolder(state, "work"); got != want {
			t.Errorf("after %s the folder is %q, want %q", dir, got, want)
		}
	}
	note(bare, "")
	note(first, first)
	note(second, first)
	if err := os.RemoveAll(first); err != nil {
		t.Fatal(err)
	}
	note(second, second)
	note(folderOf(t, "play"), second)
}

func TestALinkedWorktreeIsNotedAsItsMainCheckout(t *testing.T) {
	main := folderOf(t, "work")
	linked := filepath.Join(t.TempDir(), "linked")
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}, {"worktree", "add", "-q", linked}} {
		if out, err := exec.Command("git", append([]string{"-C", main}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	state := t.TempDir()
	if err := RememberFolder(t.Context(), state, linked); err != nil {
		t.Fatal(err)
	}
	if got := knownFolder(state, "work"); !worktree.SamePath(got, main) {
		t.Errorf("the folder is %q, want the main checkout %q", got, main)
	}
}

func TestTwoRunsOfOneNameAreNotGuessedBetween(t *testing.T) {
	dirs := worker.Dirs{Config: t.TempDir(), State: t.TempDir()}
	g := &Gateway{workerDirs: func() (worker.Dirs, error) { return dirs, nil }}
	a, b := folderOf(t, "work"), folderOf(t, "work")
	for uid, dir := range map[string]string{"A": a, "B": b} {
		if err := AddCrunchRun(CrunchFile(dirs.State), model.CrunchRun{IssueUID: uid, ProjectID: 9, Project: "work", Checkout: dir, DaemonUID: uid}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := g.CrunchFolder(t.Context(), t.TempDir(), "work"); err == nil || !strings.Contains(err.Error(), a) || !strings.Contains(err.Error(), b) {
		t.Errorf("folder %q, error %v, want a refusal that names both folders", got, err)
	}
	if got, err := g.CrunchFolder(t.Context(), b, "work"); err != nil || got != b {
		t.Errorf("from its own folder: %q (%v)", got, err)
	}
}

func TestABrokenFoldersFileIsBegunAgain(t *testing.T) {
	state, dir := t.TempDir(), folderOf(t, "work")
	if err := os.WriteFile(filepath.Join(state, FoldersFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RememberFolder(t.Context(), state, dir); err != nil || knownFolder(state, "work") != dir {
		t.Errorf("folder %q (%v), want %q", knownFolder(state, "work"), err, dir)
	}
}

func TestALinkedWorktreeWithoutABoundMainCheckoutIsNotNoted(t *testing.T) {
	main, linked := folderOf(t, ""), filepath.Join(t.TempDir(), "linked")
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x", "--allow-empty"}, {"worktree", "add", "-q", linked}} {
		if out, err := exec.Command("git", append([]string{"-C", main}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(linked, ".kata.toml"), []byte("version = 1\n\n[project]\nname = \"work\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	if err := RememberFolder(t.Context(), state, linked); err != nil || knownFolder(state, "work") != "" {
		t.Errorf("noted %q (%v)", knownFolder(state, "work"), err)
	}
}

func TestAWorktreeOfABareRepositoryIsNoted(t *testing.T) {
	for name, at := range map[string][2]string{"beside it": {"shop.git", "tree"}, "in the folder of its .git": {"shop/.git", "shop/tree"}} {
		t.Run(name, func(t *testing.T) { bareWorktreeIsNoted(t, at[0], at[1]) })
	}
}

func bareWorktreeIsNoted(t *testing.T, repository, checkout string) {
	t.Helper()
	dir := t.TempDir()
	seed, bare, tree := folderOf(t, "work"), filepath.Join(dir, filepath.FromSlash(repository)), filepath.Join(dir, filepath.FromSlash(checkout))
	for _, args := range [][]string{{"-C", seed, "init", "-q"}, {"-C", seed, "add", "."}, {"-C", seed, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"},
		{"clone", "-q", "--bare", seed, bare}, {"-C", bare, "worktree", "add", "-q", tree}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	state := t.TempDir()
	if err := RememberFolder(t.Context(), state, tree); err != nil || knownFolder(state, "work") != tree {
		t.Errorf("noted %q (%v), want %q", knownFolder(state, "work"), err, tree)
	}
}
