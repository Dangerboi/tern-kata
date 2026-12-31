package data

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/gittest"
	"github.com/Dangerboi/tern-kata/internal/model"
)

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	// A fixture runs git before the test has made a gateway: the developer's own git configuration must not reach it.
	gittest.Isolate(t)
	cmd := exec.Command("git", append([]string{"-c", "user.name=Dana", "-c", "user.email=dana@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// gitRepoAt makes dir a repository on main with one commit, holding README.md and sub/file.txt. Files already in dir (a Project's
// .kata.toml) stay untracked.
func gitRepoAt(t *testing.T, dir string) {
	t.Helper()
	gitOutput(t, dir, "init", "-q", "-b", "main")
	for _, name := range []string{"README.md", filepath.Join("sub", "file.txt")} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte("demo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitOutput(t, dir, "add", name)
	}
	gitOutput(t, dir, "commit", "-q", "-m", "first")
}

// worktreeRepo is a git repository named demo in a folder of its own, so its worktrees land beside it.
func worktreeRepo(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "demo")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRepoAt(t, repo)
	return repo
}

func plainRoute(t *testing.T) {
	t.Helper()
	for _, name := range []string{"KATA_HOME", "KATA_SERVER", "KATA_AUTH_TOKEN_FILE", "KATA_ALLOW_INSECURE"} {
		t.Setenv(name, "")
	}
}

// worktreeStart is a Shift+S start on demo#ab12 in workspace.
func worktreeStart(workspace string) model.StartAgent {
	return model.StartAgent{Placement: model.AgentSplit, IssueUID: "U1", IssueRef: "demo#ab12", IssueTitle: "Fix it", ProjectName: "demo",
		Workspace: workspace, PaneBlock: "7", Actor: "dana", Worktree: true}
}

const worktreeBranch = "omp/ab12-fix-it"

// splitReplies answers the split with block 31 and a close with nothing.
func splitReplies() map[string]func() ([]byte, error) {
	return map[string]func() ([]byte, error){"split": ternOut(`{"session": 1, "tab": 2, "block": 31}`), "close": ternOut("")}
}

func worktreesOf(t *testing.T, repo string) int {
	t.Helper()
	return strings.Count(gitOutput(t, repo, "worktree", "list", "--porcelain"), "worktree ")
}

func branchesLike(t *testing.T, repo, pattern string) string {
	t.Helper()
	return gitOutput(t, repo, "branch", "--list", pattern)
}

func TestAShiftStartMakesTheIssueWorktreeAndStartsTheAgentInIt(t *testing.T) {
	plainRoute(t)
	g, dirs := agentGateway(t)
	repo := worktreeRepo(t)
	if err := os.WriteFile(filepath.Join(repo, ".kata.toml"), []byte("project = \"demo\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	calls := ternScript(g, splitReplies())
	got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
	if got.Err != nil || got.Note != "" {
		t.Fatalf("start: %+v", got)
	}
	path := filepath.Join(filepath.Dir(repo), "demo-worktrees", "omp-ab12-fix-it")
	e := got.Entry
	if e.Worktree != path || e.Branch != worktreeBranch || e.Backend != "git" {
		t.Fatalf("entry %+v", e)
	}
	if len(*calls) != 1 || !slices.Equal((*calls)[0][:6], []string{"split", "7", "right", "--cwd", path, "--json"}) {
		t.Errorf("tern ran %q", *calls)
	}
	if text, err := os.ReadFile(filepath.Join(path, ".kata.toml")); err != nil || string(text) != "project = \"demo\"\n" {
		t.Errorf("the binding in the worktree: %q, %v", text, err)
	}
	if upstream := gitOutput(t, path, "rev-parse", "--abbrev-ref", "@{u}"); upstream != "main" {
		t.Errorf("upstream %q", upstream)
	}
	prompt, err := os.ReadFile(e.PromptFile)
	section := "- Worktree: `" + path + "`\n- Branch: `" + worktreeBranch + "`, tracking `main`\n- The checkout that has `main` checked out: `" + repo + "`"
	if err != nil || !strings.Contains(string(prompt), "# Your worktree") || !strings.Contains(string(prompt), section) {
		t.Errorf("prompt %q, %v", prompt, err)
	}
	if stored, err := ReadAgents(filepath.Join(dirs.State, AgentsFile)); err != nil || len(stored) != 1 || !reflect.DeepEqual(stored[0], e) {
		t.Errorf("agents.json %+v, %v", stored, err)
	}
}

func TestAPlainStartDoesNotMakeAWorktree(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	repo := worktreeRepo(t)
	calls := ternScript(g, splitReplies())
	cmd := worktreeStart(repo)
	cmd.Worktree = false
	got := as[model.AgentStarted](t, run(t, g, cmd))
	if got.Err != nil || got.Entry.Worktree != "" || got.Entry.Branch != "" || got.Entry.Backend != "" {
		t.Fatalf("start: %+v", got)
	}
	if !slices.Equal((*calls)[0][3:5], []string{"--cwd", repo}) {
		t.Errorf("tern ran %q", (*calls)[0])
	}
	if n := worktreesOf(t, repo); n != 1 {
		t.Errorf("%d worktrees", n)
	}
	if prompt, _ := os.ReadFile(got.Entry.PromptFile); strings.Contains(string(prompt), "worktree") {
		t.Errorf("the prompt speaks of a worktree:\n%s", prompt)
	}
}

func TestALaterShiftStartOnTheSameIssueUsesTheSameWorktree(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	repo := worktreeRepo(t)
	ternScript(g, splitReplies())
	first := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
	again := worktreeStart(repo)
	again.WorkBranch = worktreeBranch
	second := as[model.AgentStarted](t, run(t, g, again))
	if first.Err != nil || second.Err != nil {
		t.Fatal(first.Err, second.Err)
	}
	if second.Entry.Worktree != first.Entry.Worktree || second.Entry.Branch != worktreeBranch {
		t.Errorf("second %+v, first %+v", second.Entry, first.Entry)
	}
	if n := worktreesOf(t, repo); n != 2 {
		t.Errorf("%d worktrees, want the checkout and one", n)
	}
}

func TestAShiftStartInASubfolderOfTheRepositoryStartsInThatSubfolderOfTheWorktree(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	repo := worktreeRepo(t)
	calls := ternScript(g, splitReplies())
	got := as[model.AgentStarted](t, run(t, g, worktreeStart(filepath.Join(repo, "sub"))))
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	path := filepath.Join(filepath.Dir(repo), "demo-worktrees", "omp-ab12-fix-it")
	if (*calls)[0][4] != filepath.Join(path, "sub") || got.Entry.Worktree != path {
		t.Errorf("tern ran %q, entry %+v", (*calls)[0], got.Entry)
	}
}

func TestAShiftStartThatGitCannotHostIsRefusedAndMakesNothing(t *testing.T) {
	plainRoute(t)
	detached := worktreeRepo(t)
	gitOutput(t, detached, "checkout", "-q", "--detach")
	for name, c := range map[string]struct{ workspace, reason string }{
		"detached HEAD":      {detached, "the checkout has no branch checked out"},
		"outside git":        {t.TempDir(), "not a git repository"},
		"a folder that went": {filepath.Join(t.TempDir(), "gone"), "a worktree needs the folder"},
	} {
		g, dirs := agentGateway(t)
		g.runTern = func(context.Context, []string) ([]byte, error) { t.Error("tern was asked"); return nil, nil }
		got := as[model.AgentStarted](t, run(t, g, worktreeStart(c.workspace)))
		if got.Err == nil || !strings.Contains(got.Err.Error(), c.reason) {
			t.Errorf("%s: error %v, want %q", name, got.Err, c.reason)
		}
		if left, _ := os.ReadDir(filepath.Join(dirs.State, AgentPromptsFolder)); len(left) != 0 {
			t.Errorf("%s: prompt files left: %v", name, left)
		}
		if stored, _ := ReadAgents(filepath.Join(dirs.State, AgentsFile)); len(stored) != 0 {
			t.Errorf("%s: entries left: %v", name, stored)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(detached), "demo-worktrees")); !os.IsNotExist(err) {
		t.Errorf("a folder for worktrees was made: %v", err)
	}
}

func TestAShiftStartTheKataRouteRefusesMakesNoWorktreeAndNoBranch(t *testing.T) {
	home := catalogHome(t, "[[daemon]]\nname = \"work\"\nurl = \"https://kata.example\"\ntoken_env = \"WORK_TOKEN\"\n")
	routeEnv(t, map[string]string{"KATA_HOME": home})
	g, dirs := agentGateway(t)
	g.current = "work"
	g.runTern = func(context.Context, []string) ([]byte, error) { t.Error("tern was asked"); return nil, nil }
	writeAgentFile(t, filepath.Join(dirs.Config, "agent.toml"), "")
	repo := worktreeRepo(t)
	got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
	if got.Err == nil || !strings.Contains(got.Err.Error(), "WORK_TOKEN") {
		t.Fatalf("err = %v", got.Err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(repo), "demo-worktrees")); !os.IsNotExist(err) {
		t.Errorf("a folder for worktrees was made: %v", err)
	}
	if left := branchesLike(t, repo, "omp/*"); left != "" {
		t.Errorf("a branch was made: %q", left)
	}
}

// worktreeFailures are the steps after the worktree that can fail a start.
var worktreeFailures = map[string]func(t *testing.T, g *Gateway, dirs string){
	"tern": func(t *testing.T, g *Gateway, _ string) {
		g.runTern = func(context.Context, []string) ([]byte, error) {
			return []byte("tern: no such block\n"), errors.New("exit status 1")
		}
	},
	"agents.json": func(t *testing.T, g *Gateway, state string) {
		ternScript(g, splitReplies())
		if err := os.MkdirAll(filepath.Join(state, AgentsFile), 0o700); err != nil {
			t.Fatal(err)
		}
	},
	"the prompt": func(t *testing.T, g *Gateway, state string) {
		g.runTern = func(context.Context, []string) ([]byte, error) { t.Error("tern was asked"); return nil, nil }
		// A file where the prompts folder belongs makes the prompt file's write fail.
		if err := os.WriteFile(filepath.Join(state, AgentPromptsFolder), []byte("in the way"), 0o600); err != nil {
			t.Fatal(err)
		}
	},
}

func TestAStartThatFailsAfterMakingTheWorktreeRemovesItAndItsBranch(t *testing.T) {
	plainRoute(t)
	for name, fail := range worktreeFailures {
		t.Run(name, func(t *testing.T) {
			g, dirs := agentGateway(t)
			repo := worktreeRepo(t)
			fail(t, g, dirs.State)
			got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
			if got.Err == nil {
				t.Fatal("the start succeeded")
			}
			if n := worktreesOf(t, repo); n != 1 {
				t.Errorf("%d worktrees left", n)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(repo), "demo-worktrees", "omp-ab12-fix-it")); !os.IsNotExist(err) {
				t.Errorf("the worktree folder is still there: %v", err)
			}
			if left := branchesLike(t, repo, "omp/*"); left != "" {
				t.Errorf("the branch is still there: %q", left)
			}
			if worktreeLockExists(dirs.State, worktreeBranch) {
				t.Error("the failed start left the lock file of a worktree it removed")
			}
		})
	}
}

func TestAFailedStartKeepsABranchItDidNotMakeAndAWorktreeThatWasThere(t *testing.T) {
	plainRoute(t)
	t.Run("a branch that was there", func(t *testing.T) {
		g, dirs := agentGateway(t)
		repo := worktreeRepo(t)
		gitOutput(t, repo, "branch", worktreeBranch)
		worktreeFailures["tern"](t, g, dirs.State)
		if got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo))); got.Err == nil {
			t.Fatal("the start succeeded")
		}
		if n := worktreesOf(t, repo); n != 1 {
			t.Errorf("%d worktrees left", n)
		}
		if left := branchesLike(t, repo, "omp/*"); left == "" {
			t.Error("the branch that was there went with the failed start")
		}
	})
	t.Run("a worktree that was there", func(t *testing.T) {
		g, dirs := agentGateway(t)
		repo := worktreeRepo(t)
		ternScript(g, splitReplies())
		if got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo))); got.Err != nil {
			t.Fatal(got.Err)
		}
		worktreeFailures["tern"](t, g, dirs.State)
		again := worktreeStart(repo)
		again.WorkBranch = worktreeBranch
		if got := as[model.AgentStarted](t, run(t, g, again)); got.Err == nil {
			t.Fatal("the second start succeeded")
		}
		if n := worktreesOf(t, repo); n != 2 {
			t.Errorf("%d worktrees, want the checkout and the one that was there", n)
		}
		if left := branchesLike(t, repo, "omp/*"); left == "" {
			t.Error("the branch went with a failed start that reused its worktree")
		}
	})
}

func TestAWorktreeDirOfAgentTomlReplacesTheFolderBesideTheCheckoutAndTheProjectsWins(t *testing.T) {
	plainRoute(t)
	top, project := t.TempDir(), t.TempDir()
	for name, c := range map[string]struct {
		toml, folder string
		hashed       bool
	}{
		// The top-level folder is shared by Projects: each repository gets a folder of its own in it, named for the repository and a hash
		// of its path, so two repositories with one folder name do not share it.
		"top level": {toml: "worktree_dir = '" + top + "'\n", folder: top, hashed: true},
		"a Project": {toml: "worktree_dir = '" + top + "'\n[projects.demo]\nworktree_dir = '" + project + "'\n", folder: project},
	} {
		g, dirs := agentGateway(t)
		writeAgentFile(t, filepath.Join(dirs.Config, AgentConfigFile), c.toml)
		repo := worktreeRepo(t)
		ternScript(g, splitReplies())
		got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
		if got.Err != nil {
			t.Fatalf("%s: %v", name, got.Err)
		}
		folder := filepath.Dir(got.Entry.Worktree)
		if c.hashed {
			if !regexp.MustCompile(`^demo-[0-9a-f]{8}$`).MatchString(filepath.Base(folder)) {
				t.Errorf("%s: folder %q, want demo and a short hash", name, folder)
			}
			folder = filepath.Dir(folder)
		}
		if folder != c.folder || filepath.Base(got.Entry.Worktree) != "omp-ab12-fix-it" {
			t.Errorf("%s: worktree %q, want it in %q", name, got.Entry.Worktree, c.folder)
		}
	}
}

func TestARelativeWorktreeDirIsRefusedNamingItsKeyByEveryStartAndTheEditor(t *testing.T) {
	plainRoute(t)
	for key, text := range map[string]string{
		"worktree_dir":               "worktree_dir = \"worktrees\"\n",
		"projects.demo.worktree_dir": "worktree_dir = \"/abs\"\n[projects.demo]\nworktree_dir = \"worktrees\"\n",
	} {
		if err := CheckAgentConfig(text); err == nil || !strings.Contains(err.Error(), key+": ") {
			t.Errorf("the editor's check of %q: %v, want an error naming %s", text, err, key)
		}
		g, dirs := agentGateway(t)
		writeAgentFile(t, filepath.Join(dirs.Config, AgentConfigFile), text)
		g.runTern = func(context.Context, []string) ([]byte, error) { t.Error("tern was asked"); return nil, nil }
		for _, worktree := range []bool{false, true} {
			cmd := worktreeStart(worktreeRepo(t))
			cmd.Worktree = worktree
			if got := as[model.AgentStarted](t, run(t, g, cmd)); got.Err == nil || !strings.Contains(got.Err.Error(), key+": ") {
				t.Errorf("worktree=%v: a start with %q: %v, want an error naming %s", worktree, text, got.Err, key)
			}
		}
	}
	if err := CheckAgentConfig("worktree_dir = \"/abs/worktrees\"\n[projects.demo]\nworktree_dir = \"/other\"\n"); err != nil {
		t.Errorf("absolute folders: %v", err)
	}
}

func TestAnAgentEntryWithoutAWorktreeWritesNoWorktreeKeys(t *testing.T) {
	plain, err := json.Marshal(model.AgentEntry{Block: "31"})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"worktree", "branch", "backend"} {
		if strings.Contains(string(plain), `"`+key+`"`) {
			t.Errorf("an entry with no worktree writes %s: %s", key, plain)
		}
	}
}

// branchFixture is a recordFixture whose workspace is a git repository, so a Shift start makes a worktree beside it.
func branchFixture(t *testing.T) *recordFixture {
	t.Helper()
	f := newRecordFixture(t, "")
	gitRepoAt(t, f.work)
	return f
}

func (f *recordFixture) shiftStart(t *testing.T, workBranch string, projectID int64) model.AgentStarted {
	t.Helper()
	return as[model.AgentStarted](t, run(t, f.gateway, model.StartAgent{Placement: model.AgentSplit, IssueUID: f.uid, IssueRef: "demo#ab12", IssueTitle: "Agent at work",
		ProjectID: projectID, ProjectName: "demo", Workspace: f.work, PaneBlock: "7", Actor: "dana", Worktree: true, WorkBranch: workBranch}))
}

func TestAShiftStartWritesTheBranchOnTheIssueThroughTheMetadataPatch(t *testing.T) {
	f := branchFixture(t)
	got := f.shiftStart(t, "", f.project.ID)
	if got.Err != nil || got.Note != "" {
		t.Fatalf("start: %+v", got)
	}
	const branch = "omp/ab12-agent-at-work"
	if got.Entry.Branch != branch {
		t.Errorf("entry %+v", got.Entry)
	}
	issue := issueFixture{kata: f.kata}.issue(t, f.uid)
	if recorded, _ := issue.Metadata[model.WorkBranchKey].(string); recorded != branch {
		t.Errorf("work.branch is %v on the Issue", issue.Metadata[model.WorkBranchKey])
	}
	// The next start finds the worktree by the branch the Issue names.
	again := f.shiftStart(t, branch, f.project.ID)
	if again.Err != nil || again.Note != "" || again.Entry.Worktree != got.Entry.Worktree {
		t.Errorf("second start %+v, first %+v", again, got.Entry)
	}
}

func TestAWorkBranchThatIsRefusedIsANoteNotARefusal(t *testing.T) {
	f := branchFixture(t)
	// No Project of this id: the metadata patch fails.
	got := f.shiftStart(t, "", f.project.ID+1000)
	if got.Err != nil {
		t.Fatalf("the start was refused: %v", got.Err)
	}
	if !strings.Contains(got.Note, "cannot record its branch: ") || got.Entry.Branch == "" {
		t.Errorf("note %q, entry %+v, want the note: a 4xx is a refusal that retrying does not mend", got.Note, got.Entry)
	}
	if doc, err := readJSONDoc[agentsDoc](filepath.Join(f.state, AgentsFile)); err != nil || len(doc.Branches) != 0 {
		t.Errorf("pending branches %+v (%v), want none held for a permanent refusal", doc.Branches, err)
	}
	if issue := (issueFixture{kata: f.kata}).issue(t, f.uid); issue.Metadata[model.WorkBranchKey] != nil {
		t.Errorf("work.branch is %v", issue.Metadata[model.WorkBranchKey])
	}
}

// madeWorktree starts a Shift+S agent in a fresh repository and returns the repository and the worktree's path.
func madeWorktree(t *testing.T) (g *Gateway, repo, path string) {
	t.Helper()
	plainRoute(t)
	g, _ = agentGateway(t)
	repo = worktreeRepo(t)
	ternScript(g, splitReplies())
	started := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
	if started.Err != nil {
		t.Fatalf("start: %+v", started)
	}
	return g, repo, started.Entry.Worktree
}

// agentsExited empties agents.json: the agents of this host have exited, so nothing runs in their worktrees.
func agentsExited(t *testing.T, g *Gateway) {
	t.Helper()
	file, err := g.agentsFile()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateAgents(file, func([]model.AgentEntry) []model.AgentEntry { return nil }); err != nil {
		t.Fatal(err)
	}
}

func readWorktree(t *testing.T, g *Gateway, repo, branch string) model.IssueWorktreeRead {
	t.Helper()
	return as[model.IssueWorktreeRead](t, run(t, g, model.ReadIssueWorktree{Request: 4, IssueUID: "U1", WorktreeSite: model.WorktreeSite{ProjectName: "demo", Workspace: repo, WorkBranch: branch}}))
}

func TestTheStatusReadFindsTheIssueWorktreeThroughTheIssuesBranch(t *testing.T) {
	g, repo, path := madeWorktree(t)
	got := readWorktree(t, g, repo, worktreeBranch)
	want := model.IssueWorktree{Found: true, Backend: "git", Path: path, Branch: worktreeBranch, Upstream: "main", Merged: true}
	if got.Err != nil || got.Request != 4 || got.IssueUID != "U1" || got.Worktree != want {
		t.Fatalf("read %+v, want %+v", got, want)
	}
	if err := os.WriteFile(filepath.Join(path, "wip.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOutput(t, path, "add", ".")
	gitOutput(t, path, "commit", "-q", "-m", "one")
	if err := os.WriteFile(filepath.Join(path, "more.txt"), []byte("more\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := readWorktree(t, g, repo, worktreeBranch).Worktree; w.Ahead != 1 || !w.Uncommitted || w.Merged {
		t.Errorf("one commit ahead and a dirty file: %+v", w)
	}
}

func TestTheStatusReadAnswersNoWorktreeForAnIssueWithoutOne(t *testing.T) {
	g, repo, _ := madeWorktree(t)
	for name, branch := range map[string]string{"no work.branch": "", "a branch with no worktree here": "omp/zz99-other"} {
		if got := readWorktree(t, g, repo, branch); got.Worktree.Found || got.Err != nil {
			t.Errorf("%s: %+v, want none", name, got)
		}
	}
}

func TestTheRemovalRemovesTheWorktreeAndItsMergedBranch(t *testing.T) {
	g, repo, path := madeWorktree(t)
	agentsExited(t, g)
	got := as[model.IssueWorktreeRemoved](t, run(t, g, model.RemoveIssueWorktree{IssueUID: "U1", IssueRef: "demo#ab12", WorktreeSite: model.WorktreeSite{ProjectName: "demo", Workspace: repo, WorkBranch: worktreeBranch}}))
	if got.Err != nil || got.BranchKept || got.Branch != worktreeBranch || got.IssueRef != "demo#ab12" {
		t.Fatalf("removal %+v", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) || branchesLike(t, repo, worktreeBranch) != "" {
		t.Errorf("the folder or the branch is still there: %v %q", err, branchesLike(t, repo, worktreeBranch))
	}
}

func TestTheRemovalKeepsAnUnmergedBranchAndRefusesADirtyTree(t *testing.T) {
	g, repo, path := madeWorktree(t)
	agentsExited(t, g)
	remove := func() model.IssueWorktreeRemoved {
		return as[model.IssueWorktreeRemoved](t, run(t, g, model.RemoveIssueWorktree{IssueUID: "U1", WorktreeSite: model.WorktreeSite{ProjectName: "demo", Workspace: repo, WorkBranch: worktreeBranch}}))
	}
	if err := os.WriteFile(filepath.Join(path, "wip.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := remove(); got.Err == nil || !strings.Contains(got.Err.Error(), "wip.txt") {
		t.Fatalf("a dirty tree: %+v, want a refusal naming the file", got)
	}
	if _, err := os.Stat(filepath.Join(path, "wip.txt")); err != nil {
		t.Errorf("the dirty file was lost: %v", err)
	}
	gitOutput(t, path, "add", ".")
	gitOutput(t, path, "commit", "-q", "-m", "work")
	if got := remove(); got.Err != nil || !got.BranchKept {
		t.Fatalf("an unmerged branch: %+v, want it kept", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) || branchesLike(t, repo, worktreeBranch) == "" {
		t.Errorf("the folder is still there (%v) or the unmerged branch is gone", err)
	}
}

func TestAPlainStartOnAnIssueWithAWorktreeOnThisHostStartsInIt(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	repo := worktreeRepo(t)
	calls := ternScript(g, splitReplies())
	first := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
	plain := worktreeStart(repo)
	plain.Worktree, plain.WorkBranch = false, worktreeBranch
	got := as[model.AgentStarted](t, run(t, g, plain))
	if first.Err != nil || got.Err != nil || got.Note != "" {
		t.Fatalf("starts: %+v, %+v", first, got)
	}
	if got.Entry.Worktree != first.Entry.Worktree || got.Entry.Branch != worktreeBranch || got.Entry.Backend != "git" {
		t.Errorf("entry %+v, first %+v", got.Entry, first.Entry)
	}
	if last := (*calls)[len(*calls)-1]; !slices.Contains(last, first.Entry.Worktree) {
		t.Errorf("tern ran %v, not in %s", last, first.Entry.Worktree)
	}
	if prompt, _ := os.ReadFile(got.Entry.PromptFile); !strings.Contains(string(prompt), "# Your worktree") {
		t.Errorf("the prompt has no worktree section:\n%s", prompt)
	}
	if n := worktreesOf(t, repo); n != 2 {
		t.Errorf("%d worktrees, want the checkout and one", n)
	}
}

func TestAPlainStartWithoutAWorktreeOnThisHostRunsInTheSharedCheckoutAndChangesNothing(t *testing.T) {
	plainRoute(t)
	repo := worktreeRepo(t)
	before := gitOutput(t, repo, "for-each-ref")
	for name, workBranch := range map[string]string{"a branch the host lacks": "omp/zz99-elsewhere", "no work.branch": ""} {
		t.Run(name, func(t *testing.T) {
			g, _ := agentGateway(t)
			calls := ternScript(g, splitReplies())
			plain := worktreeStart(repo)
			plain.Worktree, plain.WorkBranch = false, workBranch
			got := as[model.AgentStarted](t, run(t, g, plain))
			if got.Err != nil || got.Note != "" || got.Entry.Worktree != "" || got.Entry.Branch != "" || got.Entry.Backend != "" {
				t.Fatalf("start: %+v", got)
			}
			if !slices.Contains((*calls)[0], repo) {
				t.Errorf("tern ran %v, not in %s", (*calls)[0], repo)
			}
			if prompt, _ := os.ReadFile(got.Entry.PromptFile); strings.Contains(string(prompt), "worktree") {
				t.Errorf("the prompt speaks of a worktree:\n%s", prompt)
			}
		})
	}
	if n := worktreesOf(t, repo); n != 1 || gitOutput(t, repo, "for-each-ref") != before {
		t.Errorf("%d worktrees; refs changed", n)
	}
}

func TestAPlainStartOnAnIssueWithNoWorkBranchStartsInTheWorktreeFoundByTheNameAStartWouldGiveIt(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	repo := worktreeRepo(t)
	ternScript(g, splitReplies())
	first := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
	if first.Err != nil {
		t.Fatal(first.Err)
	}
	plain := worktreeStart(repo)
	plain.Worktree = false
	if got := as[model.AgentStarted](t, run(t, g, plain)); got.Err != nil || got.Entry.Worktree != first.Entry.Worktree {
		t.Errorf("start: %+v, want the worktree %q", got, first.Entry.Worktree)
	}
}

func TestAShiftStartForABranchOnlyAnotherHostHasMakesItFreshHereAndSaysSo(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	repo := worktreeRepo(t)
	ternScript(g, splitReplies())
	const elsewhere = "alice/ab12-fix-it-there"
	cmd := worktreeStart(repo)
	cmd.WorkBranch, cmd.RemoteBranches = elsewhere, []string{elsewhere}
	got := as[model.AgentStarted](t, run(t, g, cmd))
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	// The name is unchanged, so the Issue's work.branch is not written: that write would fail here, for there is no daemon.
	if got.Note != "new branch here; "+elsewhere+" also exists on another host" {
		t.Errorf("note %q", got.Note)
	}
	if got.Entry.Branch != elsewhere {
		t.Errorf("entry %+v", got.Entry)
	}
	if got := gitOutput(t, repo, "rev-parse", elsewhere); got != gitOutput(t, repo, "rev-parse", "HEAD") {
		t.Errorf("the branch is at %s", got)
	}
	if got := gitOutput(t, repo, "rev-parse", "--abbrev-ref", elsewhere+"@{u}"); got != "main" {
		t.Errorf("the branch tracks %q", got)
	}
}

// nestedStart is a Shift start in a repository whose git config says it is the ovnfs checkout demo-main.
func nestedStart(t *testing.T, g *Gateway, ovnfs func(context.Context, []string) ([]byte, error)) model.AgentStarted {
	t.Helper()
	plainRoute(t)
	repo := worktreeRepo(t)
	gitOutput(t, repo, "config", "ovnfs.checkout", "demo-main")
	g.runOvnfs = ovnfs
	ternScript(g, splitReplies())
	return as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
}

func TestTheNoticeSaysTheMergeLandsInTheOvnfsCheckoutTheIssueCheckoutIs(t *testing.T) {
	g, _ := agentGateway(t)
	got := nestedStart(t, g, func(_ context.Context, args []string) ([]byte, error) {
		if !slices.Equal(args, []string{"ls", "--json"}) {
			t.Errorf("ovnfs ran %q", args)
		}
		return []byte(`{"checkouts":[{"name":"other","source":"/x"},{"name":"demo-main","source":"/home/dana/Code/demo"}]}`), nil
	})
	if got.Err != nil || got.Note != "the merge lands in ovnfs checkout demo-main; `ovnfs land demo-main` brings it to `/home/dana/Code/demo`" {
		t.Fatalf("start: %+v", got)
	}
	prompt, err := os.ReadFile(got.Entry.PromptFile)
	if err != nil || !strings.Contains(string(prompt), "the merge lands in ovnfs checkout demo-main; `ovnfs land demo-main` brings it to `/home/dana/Code/demo`") {
		t.Errorf("prompt %q, %v", prompt, err)
	}
}

func TestTheOvnfsNoteLeavesOutTheFolderWhenOvnfsIsNotOnThePath(t *testing.T) {
	g, _ := agentGateway(t)
	got := nestedStart(t, g, func(context.Context, []string) ([]byte, error) { return nil, exec.ErrNotFound })
	if got.Err != nil || got.Note != "the merge lands in ovnfs checkout demo-main" {
		t.Fatalf("start: %+v", got)
	}
	prompt, err := os.ReadFile(got.Entry.PromptFile)
	if err != nil || strings.Contains(string(prompt), "brings it to") || !strings.Contains(string(prompt), "ovnfs checkout demo-main") {
		t.Errorf("prompt %q, %v", prompt, err)
	}
}

func TestAnIssueCheckoutThatIsNotAnOvnfsCheckoutGetsNoOvnfsNote(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	g.runOvnfs = func(context.Context, []string) ([]byte, error) {
		t.Error("ovnfs ran for a checkout that is not an ovnfs checkout")
		return nil, exec.ErrNotFound
	}
	ternScript(g, splitReplies())
	got := as[model.AgentStarted](t, run(t, g, worktreeStart(worktreeRepo(t))))
	prompt, err := os.ReadFile(got.Entry.PromptFile)
	if got.Err != nil || got.Note != "" || err != nil || strings.Contains(string(prompt), "ovnfs") {
		t.Errorf("start: %+v, prompt %q, %v", got, prompt, err)
	}
}

// stopTheAgent stops the agent in block, the retire step every path shares.
func stopTheAgent(t *testing.T, g *Gateway, block string) model.AgentStopped {
	t.Helper()
	ternScript(g, map[string]func() ([]byte, error){"close": ternOut("")})
	got := as[model.AgentStopped](t, run(t, g, model.StopAgent{Block: block}))
	if got.Err != nil {
		t.Fatalf("stop: %+v", got)
	}
	return got
}

func TestStoppingTheLastAgentRemovesACleanMergedWorktreeAndItsBranch(t *testing.T) {
	g, repo, path := madeWorktree(t)
	stopTheAgent(t, g, "31")
	if _, err := os.Stat(path); !os.IsNotExist(err) || branchesLike(t, repo, worktreeBranch) != "" {
		t.Errorf("the folder (%v) or the branch (%q) is still there", err, branchesLike(t, repo, worktreeBranch))
	}
}

func TestStoppingTheLastAgentLeavesADirtyOrAnUnmergedWorktree(t *testing.T) {
	g, repo, path := madeWorktree(t)
	if err := os.WriteFile(filepath.Join(path, "wip.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stopTheAgent(t, g, "31")
	if _, err := os.Stat(filepath.Join(path, "wip.txt")); err != nil || branchesLike(t, repo, worktreeBranch) == "" {
		t.Fatalf("a dirty worktree went: %v", err)
	}
	// Committed, the branch is ahead of its upstream: unmerged.
	gitOutput(t, path, "add", ".")
	gitOutput(t, path, "commit", "-q", "-m", "work")
	ternScript(g, splitReplies())
	if started := as[model.AgentStarted](t, run(t, g, worktreeStart(repo))); started.Err != nil {
		t.Fatalf("start: %+v", started)
	}
	stopTheAgent(t, g, "31")
	if _, err := os.Stat(path); err != nil || branchesLike(t, repo, worktreeBranch) == "" {
		t.Errorf("an unmerged worktree went: %v", err)
	}
}

func TestAWorktreeSharedByTwoAgentsStaysUntilTheSecondGoes(t *testing.T) {
	g, repo, path := madeWorktree(t)
	ternScript(g, map[string]func() ([]byte, error){"split": ternOut(`{"session": 1, "tab": 2, "block": 32}`)})
	if started := as[model.AgentStarted](t, run(t, g, worktreeStart(repo))); started.Err != nil || started.Entry.Worktree != path {
		t.Fatalf("second start: %+v", started)
	}
	stopTheAgent(t, g, "31")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the worktree went while an agent still ran in it: %v", err)
	}
	stopTheAgent(t, g, "32")
	if _, err := os.Stat(path); !os.IsNotExist(err) || branchesLike(t, repo, worktreeBranch) != "" {
		t.Errorf("the worktree stays after its last agent: %v", err)
	}
}

func TestARemovalGitRefusesLeavesTheWorktreeAndTheStopStillCompletes(t *testing.T) {
	g, repo, path := madeWorktree(t)
	gitOutput(t, repo, "worktree", "lock", path)
	got := stopTheAgent(t, g, "31")
	if len(got.Agents) != 0 {
		t.Errorf("agents left %+v", got.Agents)
	}
	if _, err := os.Stat(path); err != nil || branchesLike(t, repo, worktreeBranch) == "" {
		t.Errorf("a locked worktree went: %v", err)
	}
	if read := readWorktree(t, g, repo, worktreeBranch); !read.Worktree.Found {
		t.Errorf("the card cannot show the leftover: %+v", read)
	}
}

func TestAnIssueMovedToAProjectOnAnotherRepositoryStillShowsItsWorktree(t *testing.T) {
	g, repo, path := madeWorktree(t)
	other := filepath.Join(filepath.Dir(repo), "other")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRepoAt(t, other)
	agentsExited(t, g)
	got := readWorktree(t, g, other, worktreeBranch)
	if got.Err != nil || !got.Worktree.Found || got.Worktree.Path != path || got.Worktree.Branch != worktreeBranch {
		t.Fatalf("read %+v, want the worktree %s that the first repository made", got, path)
	}
	removed := as[model.IssueWorktreeRemoved](t, run(t, g, model.RemoveIssueWorktree{IssueUID: "U1", Path: path, WorktreeSite: model.WorktreeSite{ProjectName: "demo", Workspace: other, WorkBranch: worktreeBranch}}))
	if removed.Err != nil {
		t.Fatalf("remove %+v", removed)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the worktree is still there: %v", err)
	}
}

// crunchWorktree is the worktree of demo#ab12 made without an agent; its Issue names the branch already, so no daemon is asked.
func crunchWorktree(t *testing.T, g *Gateway, repo string) readyWorktree {
	t.Helper()
	made, err := g.ensureIssueWorktree(t.Context(), issueWorktree{workspace: repo, actor: "dana", issueUID: "U1", ref: "demo#ab12", title: "Fix it",
		projectName: "demo", workBranch: worktreeBranch, teammate: "omp"})
	if err != nil {
		t.Fatal(err)
	}
	return made
}

func TestAWorktreeMadeWithoutAnAgentStaysLockedUntilReleasedAndCanBeUndone(t *testing.T) {
	plainRoute(t)
	g, dirs := agentGateway(t)
	repo := worktreeRepo(t)
	made := crunchWorktree(t, g, repo)
	if !made.Made || made.Branch != worktreeBranch || worktreesOf(t, repo) != 2 {
		t.Fatalf("made %+v", made.Result)
	}
	if stored, err := ReadAgents(filepath.Join(dirs.State, AgentsFile)); err != nil || len(stored) != 0 {
		t.Errorf("agents.json %+v, %v", stored, err)
	}
	if lock, err := lockWorktree(t.Context(), dirs.State, worktreeBranch, 10*time.Millisecond); err == nil {
		lock.release()
		t.Error("the worktree was not locked")
	}
	cause := errors.New("the claim failed")
	if err := made.undo(cause); !errors.Is(err, cause) {
		t.Errorf("undo: %v", err)
	}
	made.release()
	if worktreesOf(t, repo) != 1 || worktreeLockExists(dirs.State, worktreeBranch) {
		t.Error("undo left the worktree or its lock file")
	}
}

func TestAWorktreeWhoseBranchCannotBeRecordedIsRemovedAgain(t *testing.T) {
	f := branchFixture(t)
	// The daemon has no such Project, so it refuses the write of work.branch.
	_, err := f.gateway.ensureIssueWorktree(t.Context(), issueWorktree{workspace: f.work, actor: "dana", issueUID: f.uid, ref: "demo#ab12",
		title: "Agent at work", projectID: f.project.ID + 999, projectName: "demo", teammate: "omp"})
	if err == nil || !strings.Contains(err.Error(), "record the branch") {
		t.Fatalf("error %v", err)
	}
	if worktreesOf(t, f.work) != 1 {
		t.Error("the worktree is left")
	}
}

func TestAWorktreeMadeWithoutAnAgentRecordsItsBranchOnTheIssue(t *testing.T) {
	f := branchFixture(t)
	made, err := f.gateway.ensureIssueWorktree(t.Context(), issueWorktree{workspace: f.work, actor: "dana", issueUID: f.uid, ref: "demo#ab12",
		title: "Agent at work", projectID: f.project.ID, projectName: "demo", teammate: "omp"})
	if err != nil {
		t.Fatal(err)
	}
	defer made.release()
	issue := issueFixture{kata: f.kata}.issue(t, f.uid)
	if recorded, _ := issue.Metadata[model.WorkBranchKey].(string); recorded != made.Branch {
		t.Errorf("work.branch is %v, the worktree's branch %s", issue.Metadata[model.WorkBranchKey], made.Branch)
	}
}

func TestAWorktreeOfAnIssueARunHoldsIsInUse(t *testing.T) {
	plainRoute(t)
	g, dirs := agentGateway(t)
	repo := worktreeRepo(t)
	made := crunchWorktree(t, g, repo)
	made.release()
	file := CrunchFile(dirs.State)
	if err := AddCrunchRun(file, model.CrunchRun{IssueUID: "R1", IssueRef: "demo#run1", State: model.CrunchRunning,
		Issues: []model.CrunchIssue{{UID: "U1", Ref: "demo#ab12", Stage: model.CrunchWorking, Worktree: made.Path}}}); err != nil {
		t.Fatal(err)
	}
	removed := as[model.IssueWorktreeRemoved](t, run(t, g, model.RemoveIssueWorktree{IssueUID: "U1",
		WorktreeSite: model.WorktreeSite{ProjectName: "demo", Workspace: repo, WorkBranch: worktreeBranch}}))
	if removed.Err == nil || !strings.Contains(removed.Err.Error(), "Crunch run on demo#run1") {
		t.Errorf("Shift+W: %+v", removed)
	}
	if _, err := os.Stat(made.Path); err != nil {
		t.Fatalf("the worktree is gone: %v", err)
	}
	if _, err := UpdateCrunchRun(file, "R1", func(r *model.CrunchRun) error {
		r.Issues[0].Stage = model.CrunchHanded
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if reason, err := g.worktreeInUse(t.Context(), dirs.State, made.Path); err != nil || reason != "" {
		t.Errorf("after the hand-over: %q, %v", reason, err)
	}
}
