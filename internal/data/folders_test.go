package data

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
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
	broken := folderOf(t, "")
	if err := os.WriteFile(filepath.Join(broken, ".kata.toml"), []byte("version = 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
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
		"agent.toml names an unbound one":    {from: other, configured: bare, last: last, refused: bare + ", is bound to no Project; run `kata init --project 'work'` there, or set its checkout in agent.toml"},
		"agent.toml names another Project's": {from: other, configured: moved, refused: moved + ", is bound to Project \"else\"; set its checkout in agent.toml"},
		"agent.toml names one that is gone":  {from: other, configured: gone, refused: "the folder named for it cannot be opened (stat " + gone},
		"agent.toml names a broken one":      {from: other, configured: broken, refused: "the Binding of the folder named for it, " + broken + ", cannot be read (unsupported .kata.toml version 2"},
	} {
		t.Run(name, func(t *testing.T) {
			dirs := worker.Dirs{Config: t.TempDir(), State: t.TempDir()}
			// With no daemon to ask, a name nothing is known for is taken to be a Project's.
			g := &Gateway{deadline: time.Second, workerDirs: func() (worker.Dirs, error) { return dirs, nil },
				locate: func(context.Context, string) (Target, error) { return Target{}, errors.New("no daemon") }}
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
		if err := RememberFolder(state, dir); err != nil {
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

func TestANameNoProjectHasIsRefusedAsSuch(t *testing.T) {
	h := newDriveHost(t)
	from, elsewhere, other := folderOf(t, ""), folderOf(t, "elsewhere"), folderOf(t, "shop")
	writeAgentFile(t, filepath.Join(h.dirs.Config, AgentConfigFile), "[projects.elsewhere]\ncheckout = '"+elsewhere+"'\n[projects.shpo]\ncheckout = '"+other+"'\n")
	if err := AddCrunchRun(h.runsFile(), model.CrunchRun{IssueUID: "on", ProjectID: 9, Project: "moved", Checkout: filepath.Join(from, "gone")}); err != nil {
		t.Fatal(err)
	}
	const lacking, unknown = "kata has no active Project", "no checkout is known"
	refused := func(name, want string, says ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if dir, err := h.gateway.CrunchFolder(ctx, from, name); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: folder %q, error %v, want %q", name, dir, err, want)
		} else if i := slices.IndexFunc(says, func(s string) bool { return !strings.Contains(err.Error(), s) }); i >= 0 {
			t.Errorf("%s: %v, want it to say %q", name, err, says[i])
		}
		if ctx.Err() != nil {
			t.Errorf("%s: only the caller's own deadline ended the read", name)
		}
	}
	refused("nope", lacking, "`kata projects list`", "name its folder as checkout in agent.toml")
	refused("shpo", lacking, other+", is bound to Project \"shop\"; set its checkout in agent.toml") // named in agent.toml, with the folder of another Project
	refused(h.project.Name, unknown)
	refused("moved", unknown) // its run's folder is gone
	if dir, err := h.gateway.CrunchFolder(t.Context(), from, "elsewhere"); err != nil || dir != elsewhere {
		t.Errorf("a Project of another daemon with a folder: %q (%v)", dir, err)
	}

	h.gateway.callBudget = 100 * time.Millisecond
	for name, answer := range map[string]func(http.ResponseWriter, *http.Request){
		"stalls": func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
		"fails":  func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
	} {
		hook := func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != "/api/v1/projects" {
				return false
			}
			answer(w, r)
			return true
		}
		h.kata.intercept.Store(&hook)
		t.Log("the Project list", name)
		refused("nope", unknown)
	}
	h.kata.intercept.Store(nil)
}

func TestABrokenFoldersFileIsBegunAgain(t *testing.T) {
	state, dir := t.TempDir(), folderOf(t, "work")
	if err := os.WriteFile(filepath.Join(state, FoldersFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RememberFolder(state, dir); err != nil || knownFolder(state, "work") != dir {
		t.Errorf("folder %q (%v), want %q", knownFolder(state, "work"), err, dir)
	}
}

func TestOnlyARepositoryWithItsGitDirectoryInItIsNoted(t *testing.T) {
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	main, linked, separate := folderOf(t, "work"), filepath.Join(t.TempDir(), "linked"), filepath.Join(t.TempDir(), "tree")
	git("-C", main, "init", "-q")
	git("-C", main, "add", ".")
	git("-C", main, "commit", "-qm", "x")
	git("-C", main, "worktree", "add", "-q", linked)
	git("clone", "-q", "--separate-git-dir", filepath.Join(t.TempDir(), "store.git"), main, separate)
	for name, tc := range map[string]struct{ dir, want string }{"main checkout": {main, main}, "linked worktree": {linked, ""}, "git directory elsewhere": {separate, ""}, "no git": {folderOf(t, "work"), "itself"}} {
		if tc.want == "itself" {
			tc.want = tc.dir
		}
		state := t.TempDir()
		if err := RememberFolder(state, tc.dir); err != nil || knownFolder(state, "work") != tc.want {
			t.Errorf("%s: noted %q (%v), want %q", name, knownFolder(state, "work"), err, tc.want)
		}
	}
}
