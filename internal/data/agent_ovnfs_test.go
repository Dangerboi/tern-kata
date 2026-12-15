package data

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
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// fakeOvnfs stands in for ovnfs, with the refusals of the real ovnfs v0.11: `new` clones the folder into the mount, `ls` lists what was
// made, `land --dry-run` is read off the commits (it refuses a detached folder and a folder whose branch the checkout is not based
// on, as conflicts) and `rm` refuses, as a conflict, a checkout that holds a commit no branch of its folder reaches unless it is
// given --force. It records every command, which must carry --json.
type fakeOvnfs struct {
	t      *testing.T
	mount  string
	calls  [][]string
	list   []map[string]string
	newErr error
}

// ovnfsHost puts a fake ovnfs on g's PATH.
func ovnfsHost(t *testing.T, g *Gateway) *fakeOvnfs {
	t.Helper()
	f := &fakeOvnfs{t: t, mount: t.TempDir()}
	g.runOvnfs = f.run
	g.ovnfsOnPath = func() bool { return true }
	return f
}

// gitTry runs git in dir for a command that is meant to fail, returning its output and error.
func gitTry(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "user.name=Dana", "-c", "user.email=dana@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// checkout is the listed checkout of that name.
func (f *fakeOvnfs) checkout(name string) (map[string]string, bool) {
	for _, c := range f.list {
		if c["name"] == name {
			return c, true
		}
	}
	return nil, false
}

// refuseRm is real ovnfs's refusal to remove a checkout that holds commits no branch of its folder reaches.
func (f *fakeOvnfs) refuseRm(c map[string]string) error {
	tips, err := gitTry(c["source"], "for-each-ref", "--format=%(objectname)")
	if err != nil {
		return errors.New(tips)
	}
	count, err := gitTry(c["path"], append([]string{"rev-list", "--count", "--branches", "HEAD", "--not"}, strings.Fields(tips)...)...)
	if err != nil {
		return errors.New(count)
	}
	if count != "0" {
		return errors.New("conflict: checkout " + c["name"] + " holds " + count + " commit that no branch of " + c["source"] + " reaches; `ovnfs rm " + c["name"] + " --force` discards it")
	}
	return nil
}

// land is real ovnfs's `land --dry-run --skip-dirty` of the checkout c, read off v0.11.
func (f *fakeOvnfs) land(c map[string]string) ([]byte, error) {
	ref, err := gitTry(c["source"], "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return nil, errors.New("conflict: HEAD is detached in " + c["source"] + ", so there is no branch to land on")
	}
	old, err := gitTry(c["source"], "rev-parse", ref)
	if err != nil {
		return nil, errors.New(old)
	}
	tip, err := gitTry(c["path"], "rev-parse", "HEAD")
	if err != nil {
		return nil, errors.New(tip)
	}
	if _, err := gitTry(c["path"], "merge-base", "--is-ancestor", old, tip); err != nil {
		return nil, errors.New("conflict: " + strings.TrimPrefix(ref, "refs/heads/") + " in " + c["source"] + " holds commits the checkout's are not based on; use `ovnfs land " + c["name"] + " --rebase` for a clean checkout")
	}
	applied := []map[string]string{}
	if tip != old {
		applied = append(applied, map[string]string{"path": "x", "status": "A"})
	}
	return json.Marshal(map[string]any{"source": c["source"], "applied": applied, "merged": []string{}, "conflicts": []string{}, "branch": strings.TrimPrefix(ref, "refs/heads/"), "commit": tip, "old": old})
}

func (f *fakeOvnfs) run(_ context.Context, args []string) ([]byte, error) {
	f.calls = append(f.calls, args)
	if len(args) < 2 || args[len(args)-1] != "--json" {
		f.t.Errorf("ovnfs ran %q without --json", args)
		return nil, errors.New("no --json")
	}
	args = args[:len(args)-1]
	switch args[0] {
	case "ls":
		out, _ := json.Marshal(map[string]any{"checkouts": append([]map[string]string{}, f.list...), "snapshots": []string{}})
		return out, nil
	case "new":
		if f.newErr != nil {
			return nil, f.newErr
		}
		var name, rev string
		for i, a := range args {
			if v, ok := strings.CutPrefix(a, "--name="); ok {
				name = v
			}
			if a == "--rev" {
				rev = args[i+1]
			}
		}
		source, path := args[len(args)-1], filepath.Join(f.mount, name)
		gitOutput(f.t, f.mount, "clone", "-q", "--shared", "--branch", rev, source, path)
		gitOutput(f.t, path, "config", "ovnfs.checkout", name)
		entry := map[string]string{"name": name, "path": path, "source": source}
		f.list = append(f.list, entry)
		out, _ := json.Marshal(map[string]any{"checkout": entry})
		return out, nil
	case "version":
		return []byte(`{"version":"v0.11.0"}`), nil
	case "land":
		c, ok := f.checkout(args[1])
		if !ok {
			return nil, errors.New("not_found: no checkout " + args[1])
		}
		return f.land(c)
	case "rm":
		name := args[len(args)-1]
		c, ok := f.checkout(name)
		if !ok {
			return nil, errors.New("not_found: no checkout " + name)
		}
		if !slices.Contains(args, "--force") {
			if err := f.refuseRm(c); err != nil {
				return nil, err
			}
		}
		f.list = slices.DeleteFunc(f.list, func(c map[string]string) bool { return c["name"] == name })
		return []byte("{}"), os.RemoveAll(filepath.Join(f.mount, name))
	}
	f.t.Errorf("ovnfs ran %q", args)
	return nil, errors.New("unknown")
}

// ran lists the commands that started with verb.
func (f *fakeOvnfs) ran(verb string) [][]string {
	var found [][]string
	for _, c := range f.calls {
		if c[0] == verb {
			found = append(found, c)
		}
	}
	return found
}

const ovnfsName = "demo-omp-ab12-fix-it"

// ovnfsStart is a Shift start on a repository, with ovnfs on the PATH; the checkout is where ovnfs put it.
func ovnfsStart(t *testing.T) (g *Gateway, f *fakeOvnfs, repo string, started model.AgentStarted) {
	t.Helper()
	plainRoute(t)
	g, _ = agentGateway(t)
	f = ovnfsHost(t, g)
	repo = worktreeRepo(t)
	ternScript(g, splitReplies())
	started = as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
	if started.Err != nil {
		t.Fatalf("start: %+v", started)
	}
	return g, f, repo, started
}

func TestAStartMakesAnOvnfsCheckoutWhenOvnfsIsOnThePathAndStartsTheAgentInIt(t *testing.T) {
	_, f, repo, started := ovnfsStart(t)
	path := filepath.Join(f.mount, ovnfsName)
	e := started.Entry
	if started.Note != "" || e.Worktree != path || e.Branch != worktreeBranch || e.Backend != "ovnfs" {
		t.Fatalf("started %+v", started)
	}
	if news := f.ran("new"); len(news) != 1 || !slices.Equal(news[0], []string{"new", "--rev", "main", "--name=" + ovnfsName, repo, "--json"}) {
		t.Errorf("ovnfs new ran %q", news)
	}
	if n := worktreesOf(t, repo); n != 1 {
		t.Errorf("%d git worktrees: ovnfs was chosen", n)
	}
	if head, up := gitOutput(t, path, "branch", "--show-current"), gitOutput(t, path, "rev-parse", "--abbrev-ref", "@{u}"); head != worktreeBranch || up != "main" {
		t.Errorf("the checkout is on %q tracking %q", head, up)
	}
	if _, err := os.Stat(filepath.Join(path, ".kata.toml")); !os.IsNotExist(err) {
		t.Errorf("a binding file was copied: %v", err)
	}
	prompt, err := os.ReadFile(e.PromptFile)
	if err != nil || !strings.Contains(string(prompt), "ovnfs land "+ovnfsName) || !strings.Contains(string(prompt), "- Worktree: `"+path+"`") {
		t.Errorf("prompt %q, %v", prompt, err)
	}
}

func TestAnOvnfsStartBeginsAtTheBindingsSubfolderOfTheCheckout(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	f := ovnfsHost(t, g)
	repo := worktreeRepo(t)
	calls := ternScript(g, splitReplies())
	cmd := worktreeStart(filepath.Join(repo, "sub"))
	got := as[model.AgentStarted](t, run(t, g, cmd))
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	if news := f.ran("new"); len(news) != 1 || news[0][len(news[0])-2] != repo {
		t.Errorf("ovnfs new ran %q, want it on the repository's top", news)
	}
	if want := filepath.Join(f.mount, ovnfsName, "sub"); len(*calls) != 1 || (*calls)[0][4] != want {
		t.Errorf("tern ran %q, want --cwd %s", *calls, want)
	}
}

func TestTheBackendIsChosenPerStartFromThePathAndAgentToml(t *testing.T) {
	cases := map[string]struct {
		toml    string
		onPath  bool
		backend string
	}{
		"ovnfs on the PATH":                         {"", true, "ovnfs"},
		"ovnfs missing":                             {"", false, "git"},
		"isolation auto":                            {"isolation = \"auto\"\n", true, "ovnfs"},
		"isolation worktree forces git":             {"isolation = \"worktree\"\n", true, "git"},
		"a Project forces git":                      {"[projects.demo]\nisolation = \"worktree\"\n", true, "git"},
		"the Project wins over the top level":       {"isolation = \"worktree\"\n[projects.demo]\nisolation = \"auto\"\n", true, "ovnfs"},
		"the Project wins over the top level, git":  {"isolation = \"auto\"\n[projects.demo]\nisolation = \"worktree\"\n", true, "git"},
		"another Project's isolation does not mind": {"[projects.other]\nisolation = \"worktree\"\n", true, "ovnfs"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			plainRoute(t)
			g, dirs := agentGateway(t)
			f := ovnfsHost(t, g)
			g.ovnfsOnPath = func() bool { return c.onPath }
			writeAgentFile(t, filepath.Join(dirs.Config, AgentConfigFile), c.toml)
			repo := worktreeRepo(t)
			ternScript(g, splitReplies())
			got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
			if got.Err != nil || string(got.Entry.Backend) != c.backend {
				t.Fatalf("start: %+v, want backend %s", got, c.backend)
			}
			// A forced git start still looks for a worktree the Issue has already, of either kind; it makes no checkout.
			for _, call := range f.calls {
				if c.backend == "git" && call[0] != "ls" {
					t.Errorf("ovnfs ran for a git start: %q", f.calls)
				}
			}
		})
	}
}

func TestAnIsolationOtherThanAutoOrWorktreeIsRefusedNamingItsKeyByStartsAndTheEditor(t *testing.T) {
	plainRoute(t)
	for key, text := range map[string]string{
		"isolation":               "isolation = \"ovnfs\"\n",
		"projects.demo.isolation": "isolation = \"auto\"\n[projects.demo]\nisolation = \"git\"\n",
	} {
		g, dirs := agentGateway(t)
		writeAgentFile(t, filepath.Join(dirs.Config, AgentConfigFile), text)
		g.runTern = func(context.Context, []string) ([]byte, error) { t.Error("tern was asked"); return nil, nil }
		got := as[model.AgentStarted](t, run(t, g, worktreeStart(worktreeRepo(t))))
		if got.Err == nil || !strings.Contains(got.Err.Error(), key+": ") {
			t.Errorf("%s: start error %v", key, got.Err)
		}
		if err := CheckAgentConfig(text); err == nil || !strings.Contains(err.Error(), key+": ") {
			t.Errorf("%s: editor error %v", key, err)
		}
	}
	if err := CheckAgentConfig("isolation = \"worktree\"\n[projects.demo]\nisolation = \"auto\"\n"); err != nil {
		t.Errorf("valid isolation refused: %v", err)
	}
}

func TestOvnfsRefusesAStartWithItsReasonAndNothingFallsBackToGit(t *testing.T) {
	plainRoute(t)
	detached := worktreeRepo(t)
	gitOutput(t, detached, "checkout", "-q", "--detach")
	outside := t.TempDir()
	for name, c := range map[string]struct {
		dir    string
		newErr error
		reason string
	}{
		"a detached HEAD":   {detached, nil, "no branch checked out"},
		"outside git":       {outside, nil, "git repository"},
		"ovnfs failing":     {worktreeRepo(t), errors.New("ovnfs: invalid: no such mount"), "ovnfs: invalid: no such mount"},
		"ovnfs gone midway": {worktreeRepo(t), exec.ErrNotFound, "executable file not found"},
	} {
		g, dirs := agentGateway(t)
		f := ovnfsHost(t, g)
		f.newErr = c.newErr
		g.runTern = func(context.Context, []string) ([]byte, error) { t.Error("tern was asked"); return nil, nil }
		got := as[model.AgentStarted](t, run(t, g, worktreeStart(c.dir)))
		if got.Err == nil || !strings.Contains(got.Err.Error(), c.reason) {
			t.Errorf("%s: error %v, want %q", name, got.Err, c.reason)
		}
		if c.newErr == nil && len(f.ran("new")) != 0 {
			t.Errorf("%s: ovnfs new ran", name)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(c.dir), "demo-worktrees")); !os.IsNotExist(err) {
			t.Errorf("%s: a git worktree folder was made: %v", name, err)
		}
		if stored, _ := ReadAgents(filepath.Join(dirs.State, AgentsFile)); len(stored) != 0 {
			t.Errorf("%s: entries left: %v", name, stored)
		}
	}
}

func TestAStartThatFailsAfterMakingTheOvnfsCheckoutRemovesIt(t *testing.T) {
	plainRoute(t)
	g, dirs := agentGateway(t)
	f := ovnfsHost(t, g)
	worktreeFailures["tern"](t, g, dirs.State)
	got := as[model.AgentStarted](t, run(t, g, worktreeStart(worktreeRepo(t))))
	if got.Err == nil {
		t.Fatal("the start succeeded")
	}
	if rms := f.ran("rm"); len(rms) != 1 || rms[0][len(rms[0])-2] != ovnfsName || len(f.list) != 0 {
		t.Errorf("ovnfs rm ran %q, checkouts left %v", rms, f.list)
	}
}

func TestALaterStartFindsTheOvnfsCheckoutByItsNameAndSourceAndMakesNoSecond(t *testing.T) {
	g, f, repo, first := ovnfsStart(t)
	ternScript(g, splitReplies())
	plain := worktreeStart(repo)
	plain.Worktree, plain.WorkBranch = false, worktreeBranch
	got := as[model.AgentStarted](t, run(t, g, plain))
	if got.Err != nil || got.Note != "" || got.Entry.Worktree != first.Entry.Worktree || got.Entry.Backend != "ovnfs" {
		t.Fatalf("second start %+v, first %+v", got, first.Entry)
	}
	if n := len(f.ran("new")); n != 1 {
		t.Errorf("ovnfs new ran %d times", n)
	}
	// The same name from another folder is not this Issue's worktree.
	f.list[0]["source"] = "/elsewhere"
	other := worktreeStart(repo)
	other.Worktree, other.WorkBranch = false, worktreeBranch
	if got := as[model.AgentStarted](t, run(t, g, other)); got.Err != nil || got.Entry.Worktree != "" {
		t.Errorf("a checkout of another folder was used: %+v", got)
	}
}

func TestAPaneWithoutOvnfsShowsTheOvnfsCheckoutAndRefusesEveryStartOnTheIssue(t *testing.T) {
	g, f, repo, _ := ovnfsStart(t)
	t.Setenv("OVNFS_MOUNT", f.mount)
	g.ovnfsOnPath = func() bool { return false }
	if status := readWorktree(t, g, repo, worktreeBranch).Worktree; status.Backend != "ovnfs" || !status.Found {
		t.Errorf("the card reads %+v", status)
	}
	plain := worktreeStart(repo)
	plain.Worktree, plain.WorkBranch = false, worktreeBranch
	shift := worktreeStart(repo)
	shift.WorkBranch = worktreeBranch
	for label, cmd := range map[string]model.StartAgent{"plain": plain, "shift": shift} {
		ternScript(g, splitReplies())
		got := as[model.AgentStarted](t, run(t, g, cmd))
		if got.Err == nil || !strings.Contains(got.Err.Error(), "not on the PATH") || got.Entry.Worktree != "" {
			t.Errorf("%s start %+v", label, got)
		}
	}
	if n := worktreesOf(t, repo); n != 1 || len(f.ran("new")) != 1 {
		t.Errorf("a second worktree was made: %d git worktrees, %d ovnfs new", n, len(f.ran("new")))
	}
}

func TestAnOvnfsStartOnABranchThisHostLacksSaysItExistsElsewhere(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	f := ovnfsHost(t, g)
	repo := worktreeRepo(t)
	ternScript(g, splitReplies())
	const elsewhere = "alice/ab12-fix-it-there"
	cmd := worktreeStart(repo)
	cmd.WorkBranch, cmd.RemoteBranches = elsewhere, []string{elsewhere}
	got := as[model.AgentStarted](t, run(t, g, cmd))
	if got.Err != nil || got.Note != "new branch here; "+elsewhere+" also exists on another host" || got.Entry.Branch != elsewhere {
		t.Fatalf("start %+v", got)
	}
	if want := "demo-alice-ab12-fix-it-there"; len(f.list) != 1 || f.list[0]["name"] != want {
		t.Errorf("checkouts %v, want %s", f.list, want)
	}
}

// removal asks for the removal of the Issue worktree once the agent that started in it has exited: no entry of this host is left.
func removal(t *testing.T, g *Gateway, repo string) model.IssueWorktreeRemoved {
	t.Helper()
	file, err := g.agentsFile()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateAgents(file, func([]model.AgentEntry) []model.AgentEntry { return nil }); err != nil {
		t.Fatal(err)
	}
	return as[model.IssueWorktreeRemoved](t, run(t, g, model.RemoveIssueWorktree{IssueUID: "U1", IssueRef: "demo#ab12", WorktreeSite: model.WorktreeSite{ProjectName: "demo", Workspace: repo, WorkBranch: worktreeBranch}}))
}

func commitIn(t *testing.T, path, file string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(path, file), []byte(file+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOutput(t, path, "add", file)
	gitOutput(t, path, "commit", "-q", "-m", file)
}

func TestTheStatusOfAnOvnfsCheckoutNamesItsBackendAndPathAndCountsWhatIsNotLanded(t *testing.T) {
	g, _, repo, started := ovnfsStart(t)
	path := started.Entry.Worktree
	if got := readWorktree(t, g, repo, worktreeBranch); got.Err != nil || got.Worktree != (model.IssueWorktree{Found: true, Backend: "ovnfs", Path: path, Branch: worktreeBranch, Upstream: "main", Merged: true}) {
		t.Fatalf("a fresh checkout: %+v", got)
	}
	commitIn(t, path, "one.txt")
	commitIn(t, path, "two.txt")
	if w := readWorktree(t, g, repo, worktreeBranch).Worktree; w.Backend != "ovnfs" || w.Ahead != 2 || w.Uncommitted || w.Merged {
		t.Errorf("two commits not landed: %+v", w)
	}
	if err := os.WriteFile(filepath.Join(path, "wip.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := readWorktree(t, g, repo, worktreeBranch).Worktree; !w.Uncommitted || w.Merged || w.Ahead != 2 {
		t.Errorf("a dirty checkout: %+v", w)
	}
}

func TestTheRemovalOfAnOvnfsCheckoutRefusesUncommittedChangesAndCommitsNotLanded(t *testing.T) {
	g, f, repo, started := ovnfsStart(t)
	path := started.Entry.Worktree
	if err := os.WriteFile(filepath.Join(path, "wip.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := removal(t, g, repo); got.Err == nil || !strings.Contains(got.Err.Error(), "uncommitted changes") {
		t.Fatalf("a dirty checkout: %+v", got)
	}
	gitOutput(t, path, "add", ".")
	gitOutput(t, path, "commit", "-q", "-m", "work")
	if got := removal(t, g, repo); got.Err == nil || !strings.Contains(got.Err.Error(), "1 commit not landed") {
		t.Fatalf("an unlanded commit: %+v", got)
	}
	commitIn(t, path, "two.txt")
	if got := removal(t, g, repo); got.Err == nil || !strings.Contains(got.Err.Error(), "2 commits not landed") {
		t.Fatalf("two unlanded commits: %+v", got)
	}
	if rms := f.ran("rm"); len(rms) != 0 {
		t.Errorf("ovnfs rm ran: %q", rms)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the checkout is gone: %v", err)
	}
}

func TestTheRemovalOfALandedCleanOvnfsCheckoutRunsOvnfsRmWithoutForce(t *testing.T) {
	g, f, repo, started := ovnfsStart(t)
	got := removal(t, g, repo)
	if got.Err != nil || got.BranchKept || got.Branch != worktreeBranch {
		t.Fatalf("removal %+v", got)
	}
	if rms := f.ran("rm"); len(rms) != 1 || !slices.Equal(rms[0], []string{"rm", ovnfsName, "--json"}) {
		t.Errorf("ovnfs rm ran %q", rms)
	}
	if _, err := os.Stat(started.Entry.Worktree); !os.IsNotExist(err) {
		t.Errorf("the checkout is still there: %v", err)
	}
	if again := removal(t, g, repo); again.Err == nil || !strings.Contains(again.Err.Error(), "no worktree") {
		t.Errorf("removing again: %+v", again)
	}
}

func TestStoppingTheLastAgentRemovesALandedCleanOvnfsCheckoutAndLeavesTheOthers(t *testing.T) {
	g, f, _, started := ovnfsStart(t)
	path := started.Entry.Worktree
	if err := os.WriteFile(filepath.Join(path, "wip.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stopTheAgent(t, g, "31")
	if _, err := os.Stat(path); err != nil || len(f.ran("rm")) != 0 {
		t.Fatalf("a dirty checkout went: %v", err)
	}
	gitOutput(t, path, "add", ".")
	gitOutput(t, path, "commit", "-q", "-m", "work")
	ternScript(g, splitReplies())
	again := worktreeStart(repoOf(t, f))
	again.WorkBranch = worktreeBranch
	if got := as[model.AgentStarted](t, run(t, g, again)); got.Err != nil {
		t.Fatalf("start: %+v", got)
	}
	stopTheAgent(t, g, "31")
	if _, err := os.Stat(path); err != nil || len(f.ran("rm")) != 0 {
		t.Fatalf("a checkout with a commit not landed went: %v", err)
	}
	// The agent lands its commits: the folder's branch now holds them, with their ids.
	repo := repoOf(t, f)
	gitOutput(t, repo, "fetch", "-q", path, worktreeBranch)
	gitOutput(t, repo, "merge", "-q", "--no-edit", "FETCH_HEAD")
	ternScript(g, splitReplies())
	if got := as[model.AgentStarted](t, run(t, g, again)); got.Err != nil {
		t.Fatalf("start: %+v", got)
	}
	stopTheAgent(t, g, "31")
	if _, err := os.Stat(path); !os.IsNotExist(err) || len(f.ran("rm")) != 1 {
		t.Errorf("the landed checkout is still there: %v, rm ran %q", err, f.ran("rm"))
	}
}

// repoOf is the folder the fake's one checkout was made from.
func repoOf(t *testing.T, f *fakeOvnfs) string {
	t.Helper()
	if len(f.list) != 1 {
		t.Fatalf("checkouts %v", f.list)
	}
	return f.list[0]["source"]
}

func TestOvnfsFailingToListRefusesAStartThatIsMakingAWorktreeAndReadsAsNoneOtherwise(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	f := ovnfsHost(t, g)
	g.runOvnfs = func(context.Context, []string) ([]byte, error) { return nil, errors.New("daemon down") }
	repo := worktreeRepo(t)
	if got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo))); got.Err == nil || !strings.Contains(got.Err.Error(), "daemon down") {
		t.Errorf("a Shift start: %+v", got)
	}
	ternScript(g, splitReplies())
	plain := worktreeStart(repo)
	plain.Worktree, plain.WorkBranch = false, worktreeBranch
	if got := as[model.AgentStarted](t, run(t, g, plain)); got.Err != nil || got.Entry.Worktree != "" {
		t.Errorf("a plain start: %+v", got)
	}
	_ = f
}

func TestAnExistingGitWorktreeIsUsedEvenWhereOvnfsIsNowOnThePath(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	repo := worktreeRepo(t)
	ternScript(g, splitReplies())
	first := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
	if first.Err != nil || first.Entry.Backend != "git" {
		t.Fatalf("first start %+v", first)
	}
	f := ovnfsHost(t, g)
	again := worktreeStart(repo)
	again.WorkBranch = worktreeBranch
	got := as[model.AgentStarted](t, run(t, g, again))
	if got.Err != nil || got.Entry.Worktree != first.Entry.Worktree || got.Entry.Backend != "git" || len(f.ran("new")) != 0 {
		t.Errorf("second start %+v", got)
	}
	if status := readWorktree(t, g, repo, worktreeBranch).Worktree; status.Backend != "git" || !status.Found {
		t.Errorf("status %+v", status)
	}
}

// realOvnfs points the process at an ovnfs state folder and mount of its own, under short folder names (the daemon's socket path has a
// length limit), and stops the daemon it starts when the test ends. The user's ovnfs daemon and checkouts are never touched.
func realOvnfs(t *testing.T) (mount string) {
	t.Helper()
	if _, err := exec.LookPath("ovnfs"); err != nil {
		t.Skip("ovnfs is not on the PATH")
	}
	root, err := os.MkdirTemp("", "ov") //nolint:usetesting // t.TempDir's long path would pass the length limit of the daemon's socket path
	if err != nil {
		t.Fatal(err)
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	mount = filepath.Join(root, "m")
	if err := os.Mkdir(mount, 0o750); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OVNFS_STATE", filepath.Join(root, "s"))
	t.Setenv("OVNFS_MOUNT", mount)
	// stop runs before RemoveAll (cleanups run last-in first-out) and is registered before the probe, which starts the daemon.
	refused := false
	t.Cleanup(func() {
		if out, err := exec.Command("ovnfs", "stop").CombinedOutput(); err != nil && !refused {
			t.Errorf("ovnfs stop: %v\n%s", err, out)
		}
	})
	// A process tree with no_new_privs set (an agent sandbox, some CI runners) cannot run the setuid fusermount3 that mounts for an
	// unprivileged user: the daemon exits at once with "Operation not permitted". That is the host refusing, not the code failing.
	if out, err := exec.Command("ovnfs", "ls", "--json").CombinedOutput(); err != nil {
		if strings.Contains(string(out), "mount failed: Operation not permitted") && noNewPrivs() {
			refused = true
			t.Skipf("this host refuses the FUSE mount for an unprivileged process (no_new_privs is set): %s", out)
		}
		t.Fatalf("ovnfs ls: %v\n%s", err, out)
	}
	return mount
}

func TestRealOvnfsLandKeepsTheFoldersEditsRmDropsUncommittedOnesAndALandDryRunReportsNothingOnceLanded(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	mount := realOvnfs(t)
	g.ovnfsOnPath = ovnfsOnPath
	repo := worktreeRepo(t)
	ternScript(g, splitReplies())
	started := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
	if started.Err != nil {
		t.Fatalf("start: %+v", started)
	}
	path := started.Entry.Worktree
	if started.Entry.Backend != "ovnfs" || filepath.Dir(path) != mount || started.Entry.Branch != worktreeBranch {
		t.Fatalf("entry %+v, want an ovnfs checkout in %s", started.Entry, mount)
	}
	if head, up := gitOutput(t, path, "branch", "--show-current"), gitOutput(t, path, "rev-parse", "--abbrev-ref", "@{u}"); head != worktreeBranch || up != "main" {
		t.Fatalf("the checkout is on %q tracking %q", head, up)
	}
	ovnfs := func(args ...string) string {
		t.Helper()
		out, err := g.ovnfsOutput(context.Background(), args)
		if err != nil {
			t.Fatalf("ovnfs %v: %v", args, err)
		}
		return string(out)
	}

	// rm drops uncommitted edits without asking, so the Pane refuses before it gets to rm.
	ovnfs("new", "--name=spare", repo)
	if err := os.WriteFile(filepath.Join(mount, "spare", "wip.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ovnfs("rm", "spare")
	if _, err := os.Stat(filepath.Join(mount, "spare", "wip.txt")); !os.IsNotExist(err) {
		t.Errorf("rm without --force kept uncommitted edits: %v", err)
	}
	if err := os.WriteFile(filepath.Join(path, "wip.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := removal(t, g, repo); got.Err == nil || !strings.Contains(got.Err.Error(), "uncommitted changes") {
		t.Fatalf("a dirty checkout: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(path, "wip.txt")); err != nil {
		t.Fatalf("the Pane's removal lost the edit: %v", err)
	}
	if err := os.Remove(filepath.Join(path, "wip.txt")); err != nil {
		t.Fatal(err)
	}

	// A commit not landed is counted and keeps the checkout.
	commitIn(t, path, "landed.txt")
	if status := readWorktree(t, g, repo, worktreeBranch).Worktree; status.Backend != "ovnfs" || status.Ahead != 1 || status.Merged || status.Uncommitted {
		t.Fatalf("one commit not landed: %+v", status)
	}
	if got := removal(t, g, repo); got.Err == nil || !strings.Contains(got.Err.Error(), "1 commit not landed") {
		t.Fatalf("an unlanded commit: %+v", got)
	}

	// land keeps the folder's own uncommitted edits.
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "mine.txt"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ovnfs("land", filepath.Base(path))
	if _, err := os.Stat(filepath.Join(repo, "landed.txt")); err != nil {
		t.Errorf("the commit's file is not in the folder: %v", err)
	}
	if got := gitOutput(t, repo, "log", "--format=%s", "-1"); got != "landed.txt" {
		t.Errorf("the folder's branch ends with %q", got)
	}
	if text, err := os.ReadFile(filepath.Join(repo, "README.md")); err != nil || string(text) != "edited\n" {
		t.Errorf("the folder's edit to a tracked file: %q, %v", text, err)
	}
	if text, err := os.ReadFile(filepath.Join(repo, "mine.txt")); err != nil || string(text) != "mine\n" {
		t.Errorf("the folder's untracked file: %q, %v", text, err)
	}

	// Landed, a dry run has nothing left, the Pane reads it as done, and the removal goes through.
	var dry struct {
		Applied []any  `json:"applied"`
		Commit  string `json:"commit"`
		Old     string `json:"old"`
	}
	if err := json.Unmarshal([]byte(ovnfs("land", filepath.Base(path), "--dry-run")), &dry); err != nil || len(dry.Applied) != 0 || dry.Commit != dry.Old {
		t.Errorf("a dry run after the land: %+v, %v", dry, err)
	}
	if status := readWorktree(t, g, repo, worktreeBranch).Worktree; !status.Merged || status.Ahead != 0 {
		t.Errorf("landed: %+v", status)
	}
	if got := removal(t, g, repo); got.Err != nil {
		t.Fatalf("removal %+v", got)
	}
	// ovnfs's daemon takes the checkout's folder away a moment after rm answers.
	waitFor(5*time.Second, 50*time.Millisecond, func() bool { _, err := os.Stat(path); return os.IsNotExist(err) })
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the checkout is still there: %v", err)
	}
	if text, err := os.ReadFile(filepath.Join(repo, "README.md")); err != nil || string(text) != "edited\n" {
		t.Errorf("the folder's edit after the removal: %q, %v", text, err)
	}
}

// noNewPrivs reports whether this process has no_new_privs set.
func noNewPrivs() bool {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(status), "\n") {
		if v, ok := strings.CutPrefix(line, "NoNewPrivs:"); ok {
			return strings.TrimSpace(v) == "1"
		}
	}
	return false
}
