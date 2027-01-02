package data

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/data/ompext"
	"github.com/Dangerboi/tern-kata/internal/gittest"
	"github.com/Dangerboi/tern-kata/internal/guardedfile"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worktree"
	"go.kenn.io/kit/safefileio"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// fixturePath turns a Unix-looking absolute fixture path into one that is absolute on this OS too: C:/work/demo on Windows, unchanged elsewhere.
func fixturePath(p string) string {
	if runtime.GOOS == "windows" {
		return "C:" + p
	}
	return p
}

// profileHome is where the catalogs' profile entry keeps its daemon, as the product cleans it.
var profileHome = filepath.Clean(fixturePath("/profiles/p"))

// tomlFixturePaths gives a TOML fixture's quoted Unix-absolute values (= "/work/demo") the same treatment as fixturePath.
func tomlFixturePaths(text string) string {
	if runtime.GOOS != "windows" {
		return text
	}
	return strings.NewReplacer("= \"/", "= \"C:/", "= \\\"/", "= \\\"C:/").Replace(text)
}

func writeAgentFile(t *testing.T, path, text string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(tomlFixturePaths(text)), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAgentTomlUnsetTopLevelAndPerProject(t *testing.T) {
	dir := t.TempDir()
	unset, err := ReadAgentConfig(filepath.Join(dir, "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if got := unset.For("demo"); got.Actor != "" || !slices.Equal(got.Command, []string{"omp"}) || got.Checkout != "" {
		t.Errorf("unset: %+v", got)
	}
	path := writeAgentFile(t, filepath.Join(dir, "agent.toml"), `
actor = "me-agent"
command = ["omp", "--fast"]
[projects.demo]
actor = "demo-agent"
command = ["omp", "--model", "opus"]
checkout = "/work/demo"
[projects.plain]
checkout = "/work/plain"
`)
	cfg, err := ReadAgentConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.For("other"); got.Actor != "me-agent" || !slices.Equal(got.Command, []string{"omp", "--fast"}) || got.Checkout != "" {
		t.Errorf("top level: %+v", got)
	}
	if got := cfg.For("demo"); got.Actor != "demo-agent" || !slices.Equal(got.Command, []string{"omp", "--model", "opus"}) || got.Checkout != fixturePath("/work/demo") {
		t.Errorf("per project: %+v", got)
	}
	if got := cfg.For("plain"); got.Actor != "me-agent" || !slices.Equal(got.Command, []string{"omp", "--fast"}) || got.Checkout != fixturePath("/work/plain") {
		t.Errorf("a table without values keeps the top level's: %+v", got)
	}
}

func TestTheAgentDirectoryIsTheBindingThenAgentTomlThenWorkerToml(t *testing.T) {
	dir := t.TempDir()
	workerPath := writeAgentFile(t, filepath.Join(dir, "worker.toml"), `
executor = "laptop"
[profiles.default]
[checkouts]
a = "/work/a"
b = "/work/b"
[[projects]]
name = "demo"
checkouts = ["b", "a"]
[[projects]]
name = "open"
`)
	toml := AgentSettings{Checkout: "/agent/demo"}
	for _, c := range []struct {
		name, binding, project string
		settings               AgentSettings
		want                   string
	}{
		{"binding first", "/bound", "demo", toml, "/bound"},
		{"agent.toml before worker.toml", "", "demo", toml, "/agent/demo"},
		{"first worker.toml checkout", "", "demo", AgentSettings{}, fixturePath("/work/b")},
	} {
		got, err := AgentDir(c.binding, c.project, c.settings, workerPath)
		if err != nil || got != c.want {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	for _, c := range []struct{ project, path string }{{"open", workerPath}, {"unlisted", workerPath}, {"demo", filepath.Join(dir, "none.toml")}} {
		if got, err := AgentDir("", c.project, AgentSettings{}, c.path); err == nil || !strings.Contains(err.Error(), "agent.toml") {
			t.Errorf("%s: %q, %v; want a refusal naming agent.toml", c.project, got, err)
		}
	}
}

func TestTheBlockIdOfTernJSONKeepsItsDigits(t *testing.T) {
	got, err := ParseTernBlock([]byte("note\n{\n  \"session\": 1,\n  \"tab\": 21500606283826,\n  \"block\": 18446744073709551615\n}\n"))
	if err != nil || got != "18446744073709551615" {
		t.Fatalf("%q, %v", got, err)
	}
	for _, bad := range []string{"", "not json", `{"session": 1}`} {
		if _, err := ParseTernBlock([]byte(bad)); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestAgentsJSONRoundTripsAndEveryChangeStartsFromTheFileAsItIs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "agents.json")
	if list, err := ReadAgents(path); err != nil || list != nil {
		t.Fatalf("missing file: %v, %v", list, err)
	}
	at := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	first := model.AgentEntry{IssueUID: "U1", IssueRef: "demo#ab12", Block: "11", StartedAt: at, PromptFile: "/s/p1.md", PaneBlock: "7"}
	if _, err := UpdateAgents(path, func(l []model.AgentEntry) []model.AgentEntry { return append(l, first) }); err != nil {
		t.Fatal(err)
	}
	// Another Pane writes between this Pane's reads: the change sees its entry.
	other := model.AgentEntry{IssueUID: "U2", IssueRef: "demo#cd34", Block: "22", StartedAt: at, PaneBlock: "8", Background: true, Open: true}
	if _, err := UpdateAgents(path, func(l []model.AgentEntry) []model.AgentEntry { return append(l, other) }); err != nil {
		t.Fatal(err)
	}
	var saw int
	got, err := UpdateAgents(path, func(l []model.AgentEntry) []model.AgentEntry { saw = len(l); return l })
	if err != nil || saw != 2 || !reflect.DeepEqual(got, []model.AgentEntry{first, other}) {
		t.Fatalf("saw %d, got %+v, %v", saw, got, err)
	}
	read, err := ReadAgents(path)
	if err != nil || !reflect.DeepEqual(read, got) {
		t.Fatalf("read %+v, %v", read, err)
	}
	writeAgentFile(t, path, "{broken")
	if _, err := ReadAgents(path); err == nil {
		t.Error("a broken agents.json was read")
	}
}

func agentGateway(t *testing.T) (*Gateway, worker.Dirs) {
	t.Helper()
	// The git runner reads the environment when the Gateway is made: the developer's own git configuration must not reach it.
	t.Setenv("OVNFS_MOUNT", "") // a Pane without ovnfs finds checkouts in the machine's mount otherwise
	gittest.Isolate(t)
	dirs := worker.Dirs{Config: t.TempDir(), State: t.TempDir()}
	g := NewGateway(nil)
	g.workerDirs = func() (worker.Dirs, error) { return dirs, nil }
	g.now = func() time.Time { return time.Date(2026, 10, 29, 12, 0, 7, 0, time.UTC) }
	// A start makes git worktrees unless a test puts ovnfs on the PATH with a fake runner; the machine's own ovnfs is never run.
	g.ovnfsOnPath = func() bool { return false }
	return g, dirs
}

func TestStartingAnAgentWritesThePromptRunsTernAndRecordsTheBlock(t *testing.T) {
	for _, name := range []string{"KATA_HOME", "KATA_SERVER", "KATA_AUTH_TOKEN_FILE", "KATA_ALLOW_INSECURE"} {
		t.Setenv(name, "") // a Pane on the default daemon: the command line is the one agents always had
	}
	g, dirs := agentGateway(t)
	writeAgentFile(t, filepath.Join(dirs.Config, "agent.toml"), "actor = \"me-agent\"\n[projects.demo]\ncheckout = \"/work/demo\"\n")
	var ran []string
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		ran = args
		return []byte(`{"session": 1, "tab": 2, "block": 31}`), nil
	}
	got := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentSplit, IssueUID: "U1", IssueRef: "demo#ab12", IssueTitle: "Fix it",
		ProjectName: "demo", PaneBlock: "7", Actor: "dana"}))
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	e := got.Entry
	if e.Block != "31" || e.IssueUID != "U1" || e.IssueRef != "demo#ab12" || e.PaneBlock != "7" || e.Teammate != "omp" || e.Background || e.Open ||
		e.Address != "dana/omp-31" || e.NoAddress != "" ||
		!e.StartedAt.Equal(time.Date(2026, 10, 29, 12, 0, 7, 0, time.UTC)) || filepath.Dir(e.PromptFile) != filepath.Join(dirs.State, AgentPromptsFolder) {
		t.Fatalf("entry %+v", e)
	}
	extension := filepath.Join(dirs.State, OmpExtensionFolder, "tern-kata.ts")
	want := []string{"split", "7", "right", "--cwd", fixturePath("/work/demo"), "--json", "--", "tern-kata", "agent", "--as=me-agent", "--address-prefix=dana/omp", "--ref=demo#ab12", "--", "omp", "-e", extension, "@" + e.PromptFile}
	if !slices.Equal(ran, want) {
		t.Fatalf("ran %q, want %q", ran, want)
	}
	if text, err := os.ReadFile(extension); err != nil || !bytes.Equal(text, ompext.Source) {
		t.Fatalf("the extension file holds %d bytes, %v; want the embedded %d", len(text), err, len(ompext.Source))
	}
	text, err := os.ReadFile(e.PromptFile)
	if err != nil || string(text) != AgentPrompt("demo#ab12", "Fix it", "dana", nil, model.TeamRole{}, nil) {
		t.Fatalf("prompt %q, %v", text, err)
	}
	if stored, err := ReadAgents(filepath.Join(dirs.State, AgentsFile)); err != nil || len(stored) != 1 || !reflect.DeepEqual(stored[0], e) {
		t.Fatalf("agents.json %+v, %v", stored, err)
	}
	// W starts a tab, in the Binding's workspace, and without an actor the command still runs through `tern-kata agent` with the ref.
	writeAgentFile(t, filepath.Join(dirs.Config, "agent.toml"), "")
	as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentTab, IssueRef: "demo#cd34", ProjectName: "demo", Workspace: "/bound"}))
	if len(ran) < 11 || !slices.Equal(ran[:10], []string{"new", "tab", "--cwd", "/bound", "--json", "--", "tern-kata", "agent", "--ref=demo#cd34", "--"}) || ran[10] != "omp" {
		t.Fatalf("W ran %q", ran)
	}
	as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentSplit, IssueRef: "demo#ef56", ProjectName: "demo", Workspace: "/bound"}))
	if len(ran) < 2 || ran[1] != "@focused" {
		t.Fatalf("a split from a Pane with no block ran %q", ran)
	}
}

func TestAnAgentThatCannotLoadTheExtensionStartsWithoutAnAgentAddressAndSaysWhy(t *testing.T) {
	for _, name := range []string{"KATA_HOME", "KATA_SERVER", "KATA_AUTH_TOKEN_FILE", "KATA_ALLOW_INSECURE"} {
		t.Setenv(name, "")
	}
	g, dirs := agentGateway(t)
	var ran []string
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		ran = args
		return []byte(`{"session": 1, "tab": 2, "block": 31}`), nil
	}
	for _, c := range []struct {
		command string
		want    model.AgentNoAddress
	}{
		{`["aider", "--continue"]`, model.AgentNoMessages},
	} {
		writeAgentFile(t, filepath.Join(dirs.Config, "agent.toml"), "command = "+c.command+"\n[projects.demo]\ncheckout = \"/work/demo\"\n")
		got := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentSplit, IssueUID: "U1", IssueRef: "demo#ab12", ProjectName: "demo", PaneBlock: "7", Actor: "dana"}))
		if got.Err != nil || got.Entry.Address != "" || got.Entry.NoAddress != c.want {
			t.Errorf("%s: entry %+v, err %v; want no Agent address because %s", c.command, got.Entry, got.Err, c.want)
		}
		if hasFlag(ran, "--address-prefix") || slices.Contains(ran, "-e") {
			t.Errorf("%s: ran %q, want no Agent address and no extension", c.command, ran)
		}
		text, err := os.ReadFile(got.Entry.PromptFile)
		if err != nil || string(text) != AgentPrompt("demo#ab12", "", "", nil, model.TeamRole{}, nil) {
			t.Errorf("%s: prompt %q, %v; want the prompt without messages", c.command, text, err)
		}
	}
}

func TestAnOmpAgentWithTrustedExtensionInItsArgsLoadsTheExtensionThroughThatFlagAndGetsAnAgentAddress(t *testing.T) {
	for _, name := range []string{"KATA_HOME", "KATA_SERVER", "KATA_AUTH_TOKEN_FILE", "KATA_ALLOW_INSECURE"} {
		t.Setenv(name, "")
	}
	g, dirs := agentGateway(t)
	var ran []string
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		ran = args
		return []byte(`{"session": 1, "tab": 2, "block": 31}`), nil
	}
	extension := filepath.Join(dirs.State, OmpExtensionFolder, "tern-kata.ts")
	for _, command := range []string{`["omp", "--trusted-extension", "/abs/guard.ts"]`, `["/opt/omp/omp", "--trusted-extension=/abs/guard.ts"]`} {
		writeAgentFile(t, filepath.Join(dirs.Config, "agent.toml"), "command = "+command+"\n[projects.demo]\ncheckout = \"/work/demo\"\n")
		got := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentSplit, IssueUID: "U1", IssueRef: "demo#ab12", ProjectName: "demo", PaneBlock: "7", Actor: "dana"}))
		if got.Err != nil || got.Entry.Address != "dana/omp-31" || got.Entry.NoAddress != "" {
			t.Fatalf("%s: entry %+v, err %v; want an Agent address", command, got.Entry, got.Err)
		}
		n := len(ran)
		if n < 3 || ran[n-3] != "--trusted-extension" || ran[n-2] != extension || ran[n-1] != "@"+got.Entry.PromptFile || slices.Contains(ran, "-e") {
			t.Errorf("%s: ran %q, want --trusted-extension %s before the prompt and no -e", command, ran, extension)
		}
		if !hasFlag(ran, "--address-prefix") {
			t.Errorf("%s: ran %q, want an address prefix", command, ran)
		}
	}
}

func TestAnAgentWhoseMappingCannotBeWrittenIsStoppedAndLeavesNoFilesUnlessItCouldNotBeClosed(t *testing.T) {
	for _, name := range []string{"KATA_HOME", "KATA_SERVER", "KATA_AUTH_TOKEN_FILE", "KATA_ALLOW_INSECURE"} {
		t.Setenv(name, "")
	}
	for _, closeFails := range []bool{false, true} {
		g, dirs := agentGateway(t)
		writeAgentFile(t, filepath.Join(dirs.Config, "agent.toml"), "[projects.demo]\ncheckout = \"/work/demo\"\n")
		// A folder where agents.json belongs makes every write of it fail.
		if err := os.MkdirAll(filepath.Join(dirs.State, AgentsFile), 0o700); err != nil {
			t.Fatal(err)
		}
		var closed []string
		g.runTern = func(_ context.Context, args []string) ([]byte, error) {
			if args[0] == "close" {
				closed = args
				if closeFails {
					return []byte("no such block"), errors.New("exit status 1")
				}
				return nil, nil
			}
			return []byte(`{"session": 1, "tab": 2, "block": 31}`), nil
		}
		got := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentSplit, IssueUID: "U1", IssueRef: "demo#ab12", ProjectName: "demo", PaneBlock: "7", Actor: "dana"}))
		if !slices.Equal(closed, CloseBlockArgs("31")) {
			t.Errorf("closeFails=%v: tern closed %q, want block 31", closeFails, closed)
		}
		prompts, _ := os.ReadDir(filepath.Join(dirs.State, AgentPromptsFolder))
		// An agent that could not be closed may run on, and it reads its prompt and secret files: they stay.
		if closeFails && len(prompts) == 0 {
			t.Errorf("closeFails=%v: the prompt file of an agent that may run went", closeFails)
		}
		if !closeFails && len(prompts) != 0 {
			t.Errorf("closeFails=%v: prompt files left: %v", closeFails, prompts)
		}
		switch {
		case got.Err == nil:
			t.Errorf("closeFails=%v: no error", closeFails)
		case closeFails && !strings.Contains(got.Err.Error(), "block 31"):
			t.Errorf("closeFails=%v: error %q does not name the block", closeFails, got.Err)
		case !closeFails && !strings.Contains(got.Err.Error(), "stopped"):
			t.Errorf("closeFails=%v: error %q does not say the agent was stopped", closeFails, got.Err)
		}
	}
}

func TestAgentPromptNameCarriesTheStartingPaneOfATab(t *testing.T) {
	for _, c := range []struct{ starter, want string }{
		{"24489903521795", "prompt-24489903521795-*.md"},
		{"", "prompt-*.md"},
		{"7/../x", "prompt-*.md"},
		{"a1", "prompt-*.md"},
	} {
		if got := AgentPromptName(c.starter); got != c.want {
			t.Errorf("AgentPromptName(%q) = %q, want %q", c.starter, got, c.want)
		}
	}
	g, dirs := agentGateway(t)
	writeAgentFile(t, filepath.Join(dirs.Config, "agent.toml"), "")
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(lsWithAgents), nil
		}
		return []byte(`{"session":1,"tab":2,"block":31}`), nil
	}
	for _, c := range []struct {
		placement model.AgentPlacement
		pattern   string
	}{
		{model.AgentTab, `^prompt-7-[0-9]+\.md$`},
		{model.AgentSplit, `^prompt-[0-9]+\.md$`},
		{model.AgentBackground, `^prompt-7-[0-9]+\.md$`},
	} {
		started := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: c.placement, IssueRef: "demo#ab12", ProjectName: "demo", Workspace: "/bound", PaneBlock: "7"}))
		if started.Err != nil {
			t.Fatal(started.Err)
		}
		if name := filepath.Base(started.Entry.PromptFile); !regexp.MustCompile(c.pattern).MatchString(name) {
			t.Errorf("placement %v: prompt file %q does not match %s", c.placement, name, c.pattern)
		}
	}
}

func TestAnAgentThatCannotStartLeavesNoPromptAndNoEntry(t *testing.T) {
	g, dirs := agentGateway(t)
	cmd := model.StartAgent{Placement: model.AgentSplit, IssueRef: "demo#ab12", ProjectName: "demo", Workspace: "/bound"}
	g.runTern = func(context.Context, []string) ([]byte, error) {
		return []byte("tern: no such block\n"), errors.New("exit status 1")
	}
	failed := as[model.AgentStarted](t, run(t, g, cmd))
	if failed.Err == nil || failed.Err.Error() != "exit status 1: tern: no such block" {
		t.Errorf("failure %v", failed.Err)
	}
	if left, _ := os.ReadDir(filepath.Join(dirs.State, AgentPromptsFolder)); len(left) != 0 {
		t.Errorf("prompt files left: %v", left)
	}
	if stored, _ := ReadAgents(filepath.Join(dirs.State, AgentsFile)); len(stored) != 0 {
		t.Errorf("entries left: %v", stored)
	}
	// A project with no directory, and an agent.toml that does not parse, start nothing and ask tern nothing.
	g.runTern = func(context.Context, []string) ([]byte, error) { t.Error("tern was asked"); return nil, nil }
	cmd.Workspace = ""
	if got := as[model.AgentStarted](t, run(t, g, cmd)); got.Err == nil || !strings.Contains(got.Err.Error(), "agent.toml") {
		t.Errorf("no directory: %v", got.Err)
	}
	writeAgentFile(t, filepath.Join(dirs.Config, "agent.toml"), "bogus = 1\n")
	cmd.Workspace = "/bound"
	if got := as[model.AgentStarted](t, run(t, g, cmd)); got.Err == nil || !strings.Contains(got.Err.Error(), "unknown key bogus") {
		t.Errorf("bad agent.toml: %v", got.Err)
	}
}

func TestPruningDropsTheEntriesTernNoLongerListsWithTheirPrompts(t *testing.T) {
	g, dirs := agentGateway(t)
	prompts := filepath.Join(dirs.State, AgentPromptsFolder)
	if err := os.MkdirAll(prompts, 0o700); err != nil {
		t.Fatal(err)
	}
	live := writeAgentFile(t, filepath.Join(prompts, "live.md"), "x")
	dead := writeAgentFile(t, filepath.Join(prompts, "dead.md"), "x")
	file := filepath.Join(dirs.State, AgentsFile)
	if _, err := UpdateAgents(file, func(l []model.AgentEntry) []model.AgentEntry {
		return append(l, model.AgentEntry{Block: "18494129176578", PromptFile: live}, model.AgentEntry{Block: "99", PromptFile: dead})
	}); err != nil {
		t.Fatal(err)
	}
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		if !slices.Equal(args, []string{"ls", "--json"}) {
			t.Errorf("ran %q", args)
		}
		return []byte(`{"sessions":[{"id":1,"tabs":[{"id":5,"blocks":[{"id":18494129176578},{"id":24489903521795}]}]}]}`), nil
	}
	got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{}))
	if got.Err != nil || len(got.Agents) != 1 || got.Agents[0].Block != "18494129176578" {
		t.Fatalf("pruned %+v", got)
	}
	if _, err := os.Stat(dead); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the pruned entry's prompt file stayed: %v", err)
	}
	if _, err := os.Stat(live); err != nil {
		t.Errorf("a live entry's prompt file went: %v", err)
	}
	g.runTern = func(context.Context, []string) ([]byte, error) { return nil, errors.New("exit status 1") }
	failed := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{}))
	if failed.Err == nil {
		t.Error("a failed tern ls pruned without error")
	}
	stored, _ := ReadAgents(file)
	if len(stored) != 1 {
		t.Errorf("entries after a failed ls: %v", stored)
	}
	if len(failed.Agents) != 1 || failed.Agents[0].Block != "18494129176578" {
		t.Errorf("entries answered after a failed ls: %v", failed.Agents)
	}
}

func TestPruningRetiresOnlyForkCopiesThatExistedBeforeTernWasAsked(t *testing.T) {
	for name, withEntry := range map[string]bool{"with entries": true, "without entries": false} {
		t.Run(name, func(t *testing.T) {
			g, dirs := agentGateway(t)
			prompts := filepath.Join(dirs.State, AgentPromptsFolder)
			if err := os.MkdirAll(prompts, 0o700); err != nil {
				t.Fatal(err)
			}
			if withEntry {
				if _, err := UpdateAgents(filepath.Join(dirs.State, AgentsFile), func(l []model.AgentEntry) []model.AgentEntry {
					return append(l, model.AgentEntry{Block: "18494129176578"})
				}); err != nil {
					t.Fatal(err)
				}
			}
			closed := forkCopy(prompts, "99", "prompt-1.md.token")
			started := forkCopy(prompts, "77", "prompt-1.md.token")
			writeAgentFile(t, closed, "x")
			g.runTern = func(_ context.Context, args []string) ([]byte, error) {
				if out, ok := ternProbe(args); ok {
					return out, nil
				}
				// A fork starts, and copies its secrets, while tern ls is answering.
				writeAgentFile(t, started, "x")
				return []byte(`{"sessions":[{"id":1,"tabs":[{"id":5,"blocks":[{"id":18494129176578}]}]}]}`), nil
			}
			if got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{})); got.Err != nil {
				t.Fatalf("pruned %+v", got)
			}
			if _, err := os.Stat(closed); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the copy of a block Tern does not list stayed: %v", err)
			}
			if _, err := os.Stat(started); err != nil {
				t.Errorf("a copy made after the listing began went: %v", err)
			}
		})
	}
}

func TestPruningKeepsAnEntryAddedAfterTheEntriesItChecked(t *testing.T) {
	g, dirs := agentGateway(t)
	file := filepath.Join(dirs.State, AgentsFile)
	prompt := writeAgentFile(t, filepath.Join(dirs.State, "new.md"), "x")
	if _, err := UpdateAgents(file, func(l []model.AgentEntry) []model.AgentEntry {
		return append(l, model.AgentEntry{Block: "99"})
	}); err != nil {
		t.Fatal(err)
	}
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		// Another Pane starts an agent while tern ls is answering.
		if _, err := UpdateAgents(file, func(l []model.AgentEntry) []model.AgentEntry {
			return append(l, model.AgentEntry{Block: "123", PromptFile: prompt})
		}); err != nil {
			t.Fatal(err)
		}
		return []byte(`{"sessions":[{"id":1,"tabs":[{"id":5,"blocks":[{"id":7}]}]}]}`), nil
	}
	got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{}))
	if got.Err != nil || len(got.Agents) != 1 || got.Agents[0].Block != "123" {
		t.Fatalf("pruned %+v", got)
	}
	if _, err := os.Stat(prompt); err != nil {
		t.Errorf("the new entry's prompt file went: %v", err)
	}
}

func TestTheAgentPromptIsStable(t *testing.T) {
	if without := AgentPrompt("demo#ab12", "Fix it", "", nil, model.TeamRole{}, nil); strings.Contains(without, "message") {
		t.Errorf("an agent no message reaches is told about messages:\n%s", without)
	}
	check := func(path, got string) {
		t.Helper()
		if *update {
			if err := os.MkdirAll("testdata", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(want) != got {
			t.Fatalf("prompt differs from %s (run with -update to rewrite):\n%s", path, got)
		}
	}
	const title = "  Fix the\n# crash\tnow "
	check("testdata/agent_prompt.golden", AgentPrompt("demo#ab12", title, "dana", nil, model.TeamRole{}, nil))
	check("testdata/agent_prompt_message_from.golden", AgentPrompt("demo#ab12", title, "dana", []string{"dana-laptop", "dana-phone"}, model.TeamRole{}, nil))
	check("testdata/agent_prompt_coordinator.golden", AgentPrompt("demo#ab12", title, "dana", nil, model.TeamRole{Coordinating: true, Limit: 2,
		Children: []model.TeamChildRef{{Ref: "demo#cd34", Title: "Add the\nqueue"}, {Ref: "demo#ef56", Title: "Write the docs"}, {Ref: "demo#gh78", Title: "Wire the card"}}}, nil))
	check("testdata/agent_prompt_child.golden", AgentPrompt("demo#cd34", "Add the queue", "dana", nil, model.TeamRole{Parent: "demo#ab12", Coordinator: "dana/omp-12"}, nil))
	check("testdata/agent_prompt_coordinator_worktree.golden", AgentPrompt("demo#ab12", title, "dana", nil, model.TeamRole{Coordinating: true, Limit: 2, Worktree: true,
		Children: []model.TeamChildRef{{Ref: "demo#cd34", Title: "Add the\nqueue"}, {Ref: "demo#ef56", Title: "Write the docs"}}}, nil))
	child := &worktree.Result{Backend: worktree.BackendGit, Path: "/work/demo-worktrees/omp-cd34-add-the-queue", Branch: "omp/cd34-add-the-queue", Upstream: "main", Checkout: "/work/demo"}
	check("testdata/agent_prompt_child_worktree.golden", AgentPrompt("demo#cd34", "Add the queue", "dana", nil, model.TeamRole{Parent: "demo#ab12", Coordinator: "dana/omp-12", Worktree: true}, child))
	in := &worktree.Result{Backend: worktree.BackendGit, Path: "/work/demo-worktrees/omp-ab12-fix-the-crash-now", Branch: "omp/ab12-fix-the-crash-now",
		Upstream: "main", Checkout: "/work/demo"}
	check("testdata/agent_prompt_worktree.golden", AgentPrompt("demo#ab12", title, "dana", nil, model.TeamRole{}, in))
	// A worktree with no branch to merge into is told to commit and hand off: no rebase, no merge, no empty branch name in a command.
	baseless := *in
	baseless.Upstream = ""
	noBase := AgentPrompt("demo#ab12", title, "dana", nil, model.TeamRole{}, &baseless)
	check("testdata/agent_prompt_worktree_no_upstream.golden", noBase)
	for _, text := range []string{"''", "``", "tracking", "git rebase", "--ff-only", "branch --show-current"} {
		if strings.Contains(noBase, text) {
			t.Errorf("a worktree with no upstream names %q:\n%s", text, noBase)
		}
	}
	baselessOvnfs := *in
	baselessOvnfs.Backend, baselessOvnfs.Name, baselessOvnfs.Upstream = worktree.BackendOvnfs, "demo-omp-ab12-fix-the-crash-now", ""
	if noBase := AgentPrompt("demo#ab12", title, "dana", nil, model.TeamRole{}, &baselessOvnfs); strings.Contains(noBase, "ovnfs land") || strings.Contains(noBase, "FETCH_HEAD") {
		t.Errorf("an ovnfs checkout with no upstream is told to land:\n%s", noBase)
	}
	checkout := &worktree.Result{Backend: worktree.BackendOvnfs, Name: "demo-omp-ab12-fix-the-crash-now", Path: "/home/dana/checkouts/demo-omp-ab12-fix-the-crash-now",
		Branch: "omp/ab12-fix-the-crash-now", Upstream: "main", Checkout: "/work/demo"}
	check("testdata/agent_prompt_ovnfs_checkout.golden", AgentPrompt("demo#ab12", title, "dana", nil, model.TeamRole{}, checkout))
	nested := *in
	nested.OvnfsName, nested.OvnfsFolder = "demo-main", "/home/dana/Code/demo"
	check("testdata/agent_prompt_worktree_ovnfs.golden", AgentPrompt("demo#ab12", title, "dana", nil, model.TeamRole{}, &nested))
	nested.OvnfsFolder = ""
	check("testdata/agent_prompt_worktree_ovnfs_no_folder.golden", AgentPrompt("demo#ab12", title, "dana", nil, model.TeamRole{}, &nested))
	// A path with a space, a quote and a `$`, and a Windows UNC path with backslashes, reach bash as single words.
	spaced := &worktree.Result{Backend: worktree.BackendGit, Path: "/work/my demo-worktrees/omp-ab12-fix", Branch: "omp/ab12-fix", Upstream: "main", Checkout: "/work/my demo/it's $HOME `x`"}
	check("testdata/agent_prompt_worktree_quoted.golden", AgentPrompt("demo#ab12", title, "dana", nil, model.TeamRole{}, spaced))
	unc := &worktree.Result{Backend: worktree.BackendOvnfs, Name: "demo-omp-ab12-fix", Path: `\\server\share\Work Trees\omp ab12`, Branch: "omp/ab12-fix", Upstream: "main",
		Checkout: `\\server\share\Users\Dana Smith\demo`}
	check("testdata/agent_prompt_ovnfs_quoted.golden", AgentPrompt("demo#ab12", title, "dana", nil, model.TeamRole{}, unc))
	if coordinator := AgentPrompt("demo#ab12", title, "dana", nil, model.TeamRole{Coordinating: true, Limit: 2}, in); strings.Contains(coordinator, "# Your worktree") || strings.Contains(coordinator, "Issue's worktree") {
		t.Errorf("a coordinator is told it works in a worktree:\n%s", coordinator)
	}
	if plain := AgentPrompt("demo#ab12", title, "dana", nil, model.TeamRole{}, nil); strings.Contains(plain, "worktree") {
		t.Errorf("an agent in the shared checkout is told about a worktree:\n%s", plain)
	}
	if without := AgentPrompt("demo#cd34", "Add the queue", "", nil, model.TeamRole{Parent: "demo#ab12", Coordinator: "dana/omp-12"}, nil); strings.Contains(without, "team") {
		t.Errorf("an agent no message reaches is told about a team:\n%s", without)
	}
	coordinating := model.TeamRole{Coordinating: true, Limit: 2, Children: []model.TeamChildRef{{Ref: "demo#cd34", Title: "Add the\nqueue"}}}
	for _, role := range []model.TeamRole{{}, coordinating, {Parent: "demo#ab12", Coordinator: "dana/omp-12"}} {
		fresh := AgentPrompt("demo#ab12", title, "dana", nil, role, nil)
		for _, text := range []string{"Comment only with findings a later reader needs", "work.attention_msg", "work.pr_url", "needs-review", "kata claim demo#ab12 --ttl 24h` again"} {
			if !strings.Contains(fresh, text) {
				t.Errorf("a prompt lacks %q:\n%s", text, fresh)
			}
		}
		if strings.Contains(fresh, "Comment what you did and how you checked it") {
			t.Errorf("a prompt keeps the earlier comment rule:\n%s", fresh)
		}
		if got := strings.Contains(fresh, "went quiet"); got != role.Coordinating {
			t.Errorf("coordinating %v: the expired-claim note is present: %v", role.Coordinating, got)
		}
	}
}

func lsOf(blocks ...string) []byte {
	var list []string
	for _, b := range blocks {
		list = append(list, `{"id":`+b+`}`)
	}
	return []byte(`{"sessions":[{"id":1,"tabs":[{"id":5,"blocks":[` + strings.Join(list, ",") + `]}]}]}`)
}

// lsCounter makes runTern answer `tern ls --json` with the blocks in *live and counts the asks.
func lsCounter(t *testing.T, g *Gateway, live *[]string) *int {
	t.Helper()
	asked := 0
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		if !slices.Equal(args, []string{"ls", "--json"}) {
			t.Errorf("ran %q", args)
		}
		asked++
		return lsOf(*live...), nil
	}
	return &asked
}

func putAgents(t *testing.T, file string, entries ...model.AgentEntry) {
	t.Helper()
	if _, err := UpdateAgents(file, func(l []model.AgentEntry) []model.AgentEntry { return append(l, entries...) }); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshingReadsTheFileAsItIsAndAsksTernNothingWithoutSuspects(t *testing.T) {
	g, dirs := agentGateway(t)
	file := filepath.Join(dirs.State, AgentsFile)
	putAgents(t, file, model.AgentEntry{Block: "1"}, model.AgentEntry{Block: "2"})
	g.runTern = func(context.Context, []string) ([]byte, error) { t.Error("refreshing ran tern"); return nil, nil }
	if got := as[model.AgentsRefreshed](t, run(t, g, model.RefreshAgents{})); got.Err != nil || len(got.Agents) != 2 {
		t.Fatalf("a plain re-read: %+v", got)
	}
}

func TestRefreshingDropsASuspectOnlyWhenTernNoLongerListsItsBlock(t *testing.T) {
	g, dirs := agentGateway(t)
	prompts := filepath.Join(dirs.State, AgentPromptsFolder)
	if err := os.MkdirAll(prompts, 0o700); err != nil {
		t.Fatal(err)
	}
	listed := writeAgentFile(t, filepath.Join(prompts, "listed.md"), "x")
	dead := writeAgentFile(t, filepath.Join(prompts, "dead.md"), "x")
	other := writeAgentFile(t, filepath.Join(prompts, "other.md"), "x")
	file := filepath.Join(dirs.State, AgentsFile)
	putAgents(t, file,
		model.AgentEntry{Block: "1", PaneBlock: "7", PromptFile: listed},
		model.AgentEntry{Block: "144115188075855871", PaneBlock: "7", PromptFile: dead},
		model.AgentEntry{Block: "3", PaneBlock: "7", PromptFile: other})
	live := []string{"1", "7"}
	asked := lsCounter(t, g, &live)
	got := as[model.AgentsRefreshed](t, run(t, g, model.RefreshAgents{Suspects: []string{"1", "144115188075855871"}, PaneBlock: "7"}))
	if got.Err != nil || len(got.Agents) != 2 || got.Agents[0].Block != "1" || got.Agents[1].Block != "3" {
		t.Fatalf("refreshed %+v", got)
	}
	if *asked != 1 {
		t.Errorf("tern ls ran %d times", *asked)
	}
	if _, err := os.Stat(dead); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the gone entry's prompt stayed: %v", err)
	}
	for _, p := range []string{listed, other} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("a kept entry's prompt went: %v", err)
		}
	}
}

func TestRefreshingKeepsEverythingWhenTernCannotBeAsked(t *testing.T) {
	g, dirs := agentGateway(t)
	file := filepath.Join(dirs.State, AgentsFile)
	putAgents(t, file, model.AgentEntry{Block: "1", PaneBlock: "7"})
	g.runTern = func(context.Context, []string) ([]byte, error) { return nil, errors.New("exit status 1") }
	got := as[model.AgentsRefreshed](t, run(t, g, model.RefreshAgents{Suspects: []string{"1"}, PaneBlock: "9"}))
	if got.Err != nil || len(got.Agents) != 1 || got.Agents[0].PaneBlock != "7" {
		t.Fatalf("refreshed %+v", got)
	}
}

func TestTheLiveBlocksOfTernAreCachedForTenSeconds(t *testing.T) {
	g, dirs := agentGateway(t)
	now := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	g.now = func() time.Time { return now }
	putAgents(t, filepath.Join(dirs.State, AgentsFile), model.AgentEntry{Block: "1", PaneBlock: "7"})
	live := []string{"1", "7"}
	asked := lsCounter(t, g, &live)
	refresh := model.RefreshAgents{PaneBlock: "7"}
	run(t, g, refresh)
	now = now.Add(9 * time.Second)
	run(t, g, refresh)
	if *asked != 1 {
		t.Fatalf("tern ls ran %d times within 10 s, want 1", *asked)
	}
	now = now.Add(2 * time.Second)
	run(t, g, refresh)
	if *asked != 2 {
		t.Fatalf("tern ls ran %d times after 10 s, want 2", *asked)
	}
}

func TestACachedBlockSetThatLacksALaterBlockIsNotTrustedToDropOrAdopt(t *testing.T) {
	g, dirs := agentGateway(t)
	file := filepath.Join(dirs.State, AgentsFile)
	putAgents(t, file, model.AgentEntry{Block: "1", PaneBlock: "7"})
	live := []string{"7"}
	asked := lsCounter(t, g, &live)
	run(t, g, model.RefreshAgents{PaneBlock: "7", Suspects: []string{"2"}})
	// Block 1 started after that answer; its starting Pane 7 is there, and a newer Pane 9 asks.
	live = []string{"1", "7", "9"}
	got := as[model.AgentsRefreshed](t, run(t, g, model.RefreshAgents{Suspects: []string{"1"}, PaneBlock: "9"}))
	if len(got.Agents) != 1 || got.Agents[0].PaneBlock != "7" || *asked != 2 {
		t.Fatalf("refreshed %+v after %d asks", got.Agents, *asked)
	}
	if again := as[model.AgentsRefreshed](t, run(t, g, model.RefreshAgents{PaneBlock: "9"})); *asked != 2 || len(again.Agents) != 1 {
		t.Fatalf("the fresh answer was not cached: %d asks", *asked)
	}
}

func TestASuspectBlockStillInACachedAnswerIsConfirmedWithAFreshOne(t *testing.T) {
	g, dirs := agentGateway(t)
	now := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	g.now = func() time.Time { return now }
	file := filepath.Join(dirs.State, AgentsFile)
	putAgents(t, file, model.AgentEntry{Block: "1", PaneBlock: "7"}, model.AgentEntry{Block: "2", PaneBlock: "7"})
	live := []string{"1", "2", "7"}
	asked := lsCounter(t, g, &live)
	// Agent 1 closes: the answer is cached with agent 2 alive.
	live = []string{"2", "7"}
	if got := as[model.AgentsRefreshed](t, run(t, g, model.RefreshAgents{Suspects: []string{"1"}, PaneBlock: "7"})); len(got.Agents) != 1 || got.Agents[0].Block != "2" {
		t.Fatalf("refreshed %+v", got.Agents)
	}
	// Agent 2 closes within 10 s; the cached answer still lists it.
	live = []string{"7"}
	now = now.Add(3 * time.Second)
	got := as[model.AgentsRefreshed](t, run(t, g, model.RefreshAgents{Suspects: []string{"2"}, PaneBlock: "7"}))
	if got.Err != nil || len(got.Agents) != 0 || *asked != 2 {
		t.Fatalf("refreshed %+v after %d asks", got.Agents, *asked)
	}
	if stored, _ := ReadAgents(file); len(stored) != 0 {
		t.Errorf("entries after the drop: %v", stored)
	}
}

func TestAPaneAdoptsTheAgentsOfAPaneThatIsGoneAtStartAndOnRefresh(t *testing.T) {
	g, dirs := agentGateway(t)
	file := filepath.Join(dirs.State, AgentsFile)
	putAgents(t, file,
		model.AgentEntry{Block: "1", PaneBlock: "6"},
		model.AgentEntry{Block: "2", PaneBlock: "7"},
		model.AgentEntry{Block: "3", PaneBlock: ""})
	live := []string{"1", "2", "3", "7", "9"}
	lsCounter(t, g, &live)
	got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{PaneBlock: "9"}))
	if got.Err != nil || len(got.Agents) != 3 || got.Agents[0].PaneBlock != "9" || got.Agents[1].PaneBlock != "7" || got.Agents[2].PaneBlock != "9" {
		t.Fatalf("pruned %+v", got)
	}
	if stored, _ := ReadAgents(file); !reflect.DeepEqual(stored, got.Agents) {
		t.Errorf("stored %+v", stored)
	}
	// On refresh: Pane 7 goes away, and Pane 9 takes its agent.
	live = []string{"1", "2", "3", "9"}
	g.liveCache.live = nil
	refreshed := as[model.AgentsRefreshed](t, run(t, g, model.RefreshAgents{PaneBlock: "9"}))
	if refreshed.Err != nil || refreshed.Agents[1].PaneBlock != "9" {
		t.Fatalf("refreshed %+v", refreshed)
	}
}

func TestAPaneNeverAdoptsWhileTheStartingPaneIsAliveOrItHasNoBlock(t *testing.T) {
	g, dirs := agentGateway(t)
	file := filepath.Join(dirs.State, AgentsFile)
	putAgents(t, file, model.AgentEntry{Block: "2", PaneBlock: "7"}, model.AgentEntry{Block: "3", PaneBlock: "6"})
	live := []string{"2", "3", "7", "9"}
	lsCounter(t, g, &live)
	got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{PaneBlock: "9"}))
	if got.Agents[0].PaneBlock != "7" || got.Agents[1].PaneBlock != "9" {
		t.Fatalf("pruned %+v", got.Agents)
	}
	putAgents(t, file, model.AgentEntry{Block: "4", PaneBlock: "5"})
	live = append(live, "4")
	if blind := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{})); blind.Agents[2].PaneBlock != "5" {
		t.Fatalf("a Pane with no block adopted: %+v", blind.Agents)
	}
}

func TestAdoptingLeavesAnEntryAnotherPaneTookInTheMeantime(t *testing.T) {
	g, dirs := agentGateway(t)
	file := filepath.Join(dirs.State, AgentsFile)
	putAgents(t, file, model.AgentEntry{Block: "2", PaneBlock: "6"})
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		// Pane 8 adopts the entry while this Pane's tern ls is answering; Pane 8 is not in this answer.
		if _, err := UpdateAgents(file, func(l []model.AgentEntry) []model.AgentEntry { l[0].PaneBlock = "8"; return l }); err != nil {
			t.Fatal(err)
		}
		return lsOf("2", "9"), nil
	}
	got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{PaneBlock: "9"}))
	if got.Err != nil || len(got.Agents) != 1 || got.Agents[0].PaneBlock != "8" {
		t.Fatalf("pruned %+v", got)
	}
}

func TestFocusingAnAgentRunsTernFocusAndReportsItsOutput(t *testing.T) {
	g, _ := agentGateway(t)
	var ran []string
	g.runTern = func(_ context.Context, args []string) ([]byte, error) { ran = args; return nil, nil }
	if got := as[model.AgentFocused](t, run(t, g, model.FocusAgent{Block: "144115188075855871"})); got.Err != nil || !slices.Equal(ran, []string{"focus", "144115188075855871"}) {
		t.Fatalf("ran %q: %+v", ran, got)
	}
	g.runTern = func(context.Context, []string) ([]byte, error) {
		return []byte("tern: no such block\n"), errors.New("exit status 1")
	}
	if got := as[model.AgentFocused](t, run(t, g, model.FocusAgent{Block: "1"})); got.Err == nil || got.Err.Error() != "exit status 1: tern: no such block" {
		t.Errorf("error %v", got.Err)
	}
}

const lsWithAgents = `{"sessions":[{"id":1,"name":"main","shown":true,"tabs":[{"id":2,"blocks":[{"id":7}]}]},
{"id":3,"name":"kata agents","shown":false,"tabs":[{"id":4,"name":"x#1","blocks":[{"id":18494129176578},{"id":55}]}]}]}`

const lsWithoutAgents = `{"sessions":[{"id":1,"name":"main","shown":true,"tabs":[{"id":2,"blocks":[{"id":7}]}]}]}`

// ternScript answers each tern call from replies keyed by the first words of the command, and records the calls. A Tern it
// scripts nothing else for is a current one: `--version` and an unscripted `inspect --json` (one window) are answered without
// being recorded.
func ternScript(g *Gateway, replies map[string]func() ([]byte, error)) *[][]string {
	var calls [][]string
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		for n := min(len(args), 3); n > 0; n-- {
			if reply, ok := replies[strings.Join(args[:n], " ")]; ok {
				calls = append(calls, args)
				return reply()
			}
		}
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		calls = append(calls, args)
		return nil, fmt.Errorf("unscripted %q", args)
	}
	return &calls
}

func ternOut(out string) func() ([]byte, error) {
	return func() ([]byte, error) { return []byte(out), nil }
}

func TestStartingABackgroundAgentUsesTheHiddenSessionAsItIs(t *testing.T) {
	cmd := model.StartAgent{Placement: model.AgentBackground, IssueUID: "U1", IssueRef: "demo#ab12", ProjectName: "demo", Workspace: "/bound", PaneBlock: "7"}
	prefix := func(calls [][]string, i int) string { return strings.Join(calls[i][:min(len(calls[i]), 3)], " ") }
	for name, c := range map[string]struct {
		ls      string
		lsAfter string // what `tern ls --json` lists from its second call on; ls when empty
		replies map[string]func() ([]byte, error)
		want    []string
	}{
		"session exists": {lsWithAgents, "", map[string]func() ([]byte, error){"new tab kata agents": ternOut(`{"session":3,"tab":9,"block":31}`)}, []string{"ls --json", "new tab kata agents --cwd /bound --json --", "rename session kata agents kata agents", "rename 31 demo#ab12"}},
		"no session":     {lsWithoutAgents, "", map[string]func() ([]byte, error){"new session kata agents": ternOut(`{"session":3,"tab":9,"block":31}`)}, []string{"ls --json", "new session kata agents --cwd /bound --json --", "rename session kata agents kata agents", "rename 31 demo#ab12"}},
		"a race for the session": {lsWithoutAgents, lsWithAgents, map[string]func() ([]byte, error){
			"new session kata agents": func() ([]byte, error) {
				return []byte("tern new: a session is already called `kata agents`\n"), errors.New("exit status 1")
			},
			"new tab kata agents": ternOut(`{"session":3,"tab":9,"block":31}`)}, []string{"ls --json", "new session kata agents --cwd /bound --json --", "ls --json", "new tab kata agents --cwd /bound --json --", "rename session kata agents kata agents", "rename 31 demo#ab12"}},
	} {
		g, dirs := agentGateway(t)
		lsCalls := 0
		c.replies["ls"] = func() ([]byte, error) {
			lsCalls++
			if lsCalls > 1 && c.lsAfter != "" {
				return []byte(c.lsAfter), nil
			}
			return []byte(c.ls), nil
		}
		c.replies["rename"] = ternOut("")
		calls := ternScript(g, c.replies)
		got := as[model.AgentStarted](t, run(t, g, cmd))
		if got.Err != nil || got.Note != "" || !got.Entry.Background || got.Entry.Open || got.Entry.Block != "31" || got.Entry.PaneBlock != "7" {
			t.Fatalf("%s: %+v", name, got)
		}
		var seen []string
		for i := range *calls {
			p := prefix(*calls, i)
			if (*calls)[i][0] == "rename" || p == "ls --json" {
				p = strings.Join((*calls)[i], " ")
			}
			if (*calls)[i][0] == "new" {
				p = strings.Join((*calls)[i][:min(len((*calls)[i]), 7)], " ")
			}
			seen = append(seen, p)
		}
		if !slices.Equal(seen, c.want) {
			t.Errorf("%s: ran %q, want %q", name, seen, c.want)
		}
		if stored, _ := ReadAgents(filepath.Join(dirs.State, AgentsFile)); len(stored) != 1 || !stored[0].Background {
			t.Errorf("%s: agents.json %+v", name, stored)
		}
	}
}

func TestABackgroundAgentThatCannotStartLeavesNothing(t *testing.T) {
	g, dirs := agentGateway(t)
	ternScript(g, map[string]func() ([]byte, error){
		"ls":          ternOut(lsWithAgents),
		"new tab":     func() ([]byte, error) { return []byte("tern new: boom\n"), errors.New("exit status 1") },
		"new session": ternOut(""),
	})
	got := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentBackground, IssueRef: "demo#ab12", ProjectName: "demo", Workspace: "/bound"}))
	if got.Err == nil || got.Err.Error() != "exit status 1: tern new: boom" {
		t.Fatalf("error %v", got.Err)
	}
	if left, _ := os.ReadDir(filepath.Join(dirs.State, AgentPromptsFolder)); len(left) != 0 {
		t.Errorf("prompt files left: %v", left)
	}
	ternScript(g, map[string]func() ([]byte, error){
		"ls":      ternOut(lsWithAgents),
		"new tab": ternOut(`{"block":31}`),
		"rename":  func() ([]byte, error) { return []byte("no block\n"), errors.New("exit status 1") },
	})
	named := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentBackground, IssueRef: "demo#ab12", ProjectName: "demo", Workspace: "/bound"}))
	if named.Err != nil || named.Note != "cannot name its tab: exit status 1: no block" {
		t.Errorf("rename failure: %+v", named)
	}
}

func TestAHiddenSessionThatCannotBeNamedLeavesTheTabUnnamed(t *testing.T) {
	g, dirs := agentGateway(t)
	calls := ternScript(g, map[string]func() ([]byte, error){
		"ls":                         ternOut(lsWithAgents),
		"new tab":                    ternOut(`{"block":31}`),
		"move":                       ternOut(`{"block":31}`),
		"rename":                     ternOut(""),
		"rename session kata agents": func() ([]byte, error) { return []byte("no session\n"), errors.New("exit status 1") },
	})
	tabNamed := func() bool {
		return slices.ContainsFunc(*calls, func(c []string) bool { return c[0] == "rename" && c[1] != "session" })
	}
	started := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentBackground, IssueRef: "demo#ab12", ProjectName: "demo", Workspace: "/bound"}))
	if started.Err != nil || started.Note != "cannot name its tab: exit status 1: no session" || tabNamed() {
		t.Errorf("start: %+v, ran %q", started, *calls)
	}
	seedAgent(t, dirs, model.AgentEntry{Block: "32", Open: true})
	back := as[model.AgentPlaced](t, run(t, g, model.SendAgentBack{Block: "32", IssueRef: "demo#cd34"}))
	if back.Err == nil || back.Err.Error() != "cannot name its tab: exit status 1: no session" || !back.Moved || tabNamed() {
		t.Errorf("send back: %+v, ran %q", back, *calls)
	}
}

func TestEveryStartedAgentIsKeptAwake(t *testing.T) {
	for name, placement := range map[string]model.AgentPlacement{"split": model.AgentSplit, "tab": model.AgentTab, "background": model.AgentBackground} {
		g, _ := agentGateway(t)
		calls := ternScript(g, map[string]func() ([]byte, error){
			"split":      ternOut(`{"block":31}`),
			"new tab":    ternOut(`{"block":31}`),
			"ls":         ternOut(lsWithAgents),
			"rename":     ternOut(""),
			"keep-awake": ternOut(""),
		})
		got := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: placement, IssueRef: "demo#ab12", ProjectName: "demo", Workspace: "/bound"}))
		var pins [][]string
		for _, c := range *calls {
			if c[0] == "keep-awake" {
				pins = append(pins, c)
			}
		}
		if got.Err != nil || got.Note != "" || !reflect.DeepEqual(pins, [][]string{{"keep-awake", "31", "on"}}) {
			t.Errorf("%s: %+v, pinned with %q", name, got, pins)
		}
	}
}

func TestAnAgentThatCannotBeKeptAwakeStillStarts(t *testing.T) {
	g, dirs := agentGateway(t)
	ternScript(g, map[string]func() ([]byte, error){
		"split":      ternOut(`{"block":31}`),
		"keep-awake": func() ([]byte, error) { return []byte("unknown command\nusage: tern\n"), errors.New("exit status 2") },
	})
	got := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentSplit, IssueRef: "demo#ab12", ProjectName: "demo", Workspace: "/bound"}))
	if got.Err != nil || got.Note != "cannot keep it awake, so Tern may put it to sleep while idle: exit status 2: unknown command" {
		t.Errorf("start: %+v", got)
	}
	if stored, _ := ReadAgents(filepath.Join(dirs.State, AgentsFile)); len(stored) != 1 || stored[0].Block != "31" {
		t.Errorf("agents.json %+v", stored)
	}
}

func seedAgent(t *testing.T, dirs worker.Dirs, e model.AgentEntry) string {
	t.Helper()
	file := filepath.Join(dirs.State, AgentsFile)
	if _, err := UpdateAgents(file, func(l []model.AgentEntry) []model.AgentEntry { return append(l, e) }); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestAFailedNewSessionFallsBackToATabWhenTheSessionExistsNow(t *testing.T) {
	g, _ := agentGateway(t)
	lsCalls := 0
	calls := ternScript(g, map[string]func() ([]byte, error){
		"ls": func() ([]byte, error) {
			lsCalls++
			if lsCalls == 1 {
				return []byte(lsWithoutAgents), nil
			}
			return []byte(lsWithAgents), nil
		},
		"new session kata agents": func() ([]byte, error) { return []byte("tern: cannot create it\n"), errors.New("exit status 1") },
		"new tab kata agents":     ternOut(`{"block":31}`),
		"rename":                  ternOut(""),
	})
	got := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentBackground, IssueRef: "demo#ab12", ProjectName: "demo", Workspace: "/bound"}))
	if got.Err != nil || got.Entry.Block != "31" || lsCalls != 2 {
		t.Fatalf("%+v after %d ls calls, calls %q", got, lsCalls, *calls)
	}
}

func TestOpeningABackgroundAgentMovesItBesideThePaneAndMarksItOpen(t *testing.T) {
	g, dirs := agentGateway(t)
	file := seedAgent(t, dirs, model.AgentEntry{Block: "31", Background: true})
	calls := ternScript(g, map[string]func() ([]byte, error){"move": ternOut(`{"block":31}`)})
	got := as[model.AgentPlaced](t, run(t, g, model.OpenAgent{Block: "31", PaneBlock: "7"}))
	if got.Err != nil || !got.Moved || !got.Open || got.Back || !reflect.DeepEqual(*calls, [][]string{{"move", "31", "right-of", "7", "--json"}}) {
		t.Fatalf("%+v, ran %q", got, *calls)
	}
	if stored, _ := ReadAgents(file); !stored[0].Open {
		t.Errorf("agents.json %+v", stored)
	}
	seedAgent(t, dirs, model.AgentEntry{Block: "32", Background: true})
	ternScript(g, map[string]func() ([]byte, error){"move": func() ([]byte, error) { return []byte("no block\n"), errors.New("exit status 1") }})
	refused := as[model.AgentPlaced](t, run(t, g, model.OpenAgent{Block: "32", PaneBlock: "7"}))
	if refused.Err == nil || refused.Err.Error() != "exit status 1: no block" || refused.Moved {
		t.Fatalf("refusal %+v", refused)
	}
	if stored, _ := ReadAgents(file); stored[1].Open {
		t.Errorf("agents.json after a refusal %+v", stored)
	}
	seedAgent(t, dirs, model.AgentEntry{Block: "33", Background: true})
	focused := ternScript(g, map[string]func() ([]byte, error){"move": ternOut(`{"block":33}`)})
	as[model.AgentPlaced](t, run(t, g, model.OpenAgent{Block: "33"}))
	if !reflect.DeepEqual(*focused, [][]string{{"move", "33", "right-of", "@focused", "--json"}}) {
		t.Errorf("open with no Pane block ran %q", *focused)
	}
}

func TestGoingBackMovesTheAgentIntoTheHiddenSessionAndNamesItsTab(t *testing.T) {
	back := model.SendAgentBack{Block: "31", IssueRef: "demo#ab12"}
	for name, c := range map[string]struct {
		ls      string
		replies map[string]func() ([]byte, error)
		want    [][]string
	}{
		"a block is left": {lsWithAgents, map[string]func() ([]byte, error){"move": ternOut(`{"block":31}`)}, [][]string{
			{"ls", "--json"}, {"move", "31", "right-of", "18494129176578", "--json"}, {"move", "31", "new-tab", "--json"}, {"rename", "session", "kata agents", "kata agents"}, {"rename", "31", "demo#ab12"}}},
		"the session has no block": {`{"sessions":[{"id":3,"name":"kata agents","tabs":[]}]}`, map[string]func() ([]byte, error){
			"new tab": ternOut(`{"session":3,"tab":9,"block":40}`), "move": ternOut(`{"block":31}`), "close": ternOut(`{"block":40}`)}, [][]string{
			{"ls", "--json"}, {"new", "tab", "kata agents", "--json"}, {"move", "31", "right-of", "40", "--json"}, {"close", "40", "--json"}, {"rename", "session", "kata agents", "kata agents"}, {"rename", "31", "demo#ab12"}}},
		"the session is gone": {lsWithoutAgents, map[string]func() ([]byte, error){
			"new session": ternOut(`{"session":3,"tab":9,"block":40}`), "move": ternOut(`{"block":31}`), "close": ternOut(`{"block":40}`)}, [][]string{
			{"ls", "--json"}, {"new", "session", "kata agents", "--json"}, {"move", "31", "right-of", "40", "--json"}, {"close", "40", "--json"}, {"rename", "session", "kata agents", "kata agents"}, {"rename", "31", "demo#ab12"}}},
	} {
		g, dirs := agentGateway(t)
		file := seedAgent(t, dirs, model.AgentEntry{Block: "31", Open: true, Placement: model.AgentSplit})
		c.replies["ls"], c.replies["rename"] = ternOut(c.ls), ternOut("")
		calls := ternScript(g, c.replies)
		got := as[model.AgentPlaced](t, run(t, g, back))
		if got.Err != nil || !got.Moved || got.Open || !got.Back || !reflect.DeepEqual(*calls, c.want) {
			t.Errorf("%s: %+v, ran %q, want %q", name, got, *calls, c.want)
		}
		if stored, _ := ReadAgents(file); stored[0].Open || !stored[0].Background {
			t.Errorf("%s: agents.json %+v", name, stored)
		}
	}
}

func TestAFailedStepGoingBackShowsTernsWordsAndKeepsTheAgentOpen(t *testing.T) {
	g, dirs := agentGateway(t)
	file := seedAgent(t, dirs, model.AgentEntry{Block: "31", Background: true, Open: true})
	calls := ternScript(g, map[string]func() ([]byte, error){
		"ls":   ternOut(lsWithAgents),
		"move": func() ([]byte, error) { return []byte("tern move: no block\n"), errors.New("exit status 1") },
	})
	got := as[model.AgentPlaced](t, run(t, g, model.SendAgentBack{Block: "31", IssueRef: "demo#ab12"}))
	if got.Err == nil || got.Err.Error() != "exit status 1: tern move: no block" || got.Moved || moveCalls(*calls) != 1 {
		t.Fatalf("%+v, ran %q", got, *calls)
	}
	if stored, _ := ReadAgents(file); !stored[0].Open {
		t.Errorf("agents.json %+v", stored)
	}
	ternScript(g, map[string]func() ([]byte, error){"ls": ternOut(lsWithAgents), "move": ternOut(`{"block":31}`),
		"rename": func() ([]byte, error) { return []byte("no block\n"), errors.New("exit status 1") }})
	named := as[model.AgentPlaced](t, run(t, g, model.SendAgentBack{Block: "31", IssueRef: "demo#ab12"}))
	if named.Err == nil || !named.Moved || named.Open {
		t.Fatalf("rename failure %+v", named)
	}
	if stored, _ := ReadAgents(file); stored[0].Open {
		t.Errorf("agents.json %+v", stored)
	}
}

func TestAFailedLaterStepGoingBackRecordsWhereTheBlockIs(t *testing.T) {
	fail := func() ([]byte, error) { return []byte("tern: refused\n"), errors.New("exit status 1") }
	for name, c := range map[string]struct {
		ls      string
		replies map[string]func() ([]byte, error)
	}{
		"the move into its own tab fails": {lsWithAgents, map[string]func() ([]byte, error){
			"move 31 right-of": ternOut(`{"block":31}`), "move 31 new-tab": fail}},
		"the shell close fails": {lsWithoutAgents, map[string]func() ([]byte, error){
			"new session": ternOut(`{"session":3,"tab":9,"block":40}`), "move 31 right-of": ternOut(`{"block":31}`), "close": fail}},
	} {
		g, dirs := agentGateway(t)
		file := seedAgent(t, dirs, model.AgentEntry{Block: "31", Open: true, Placement: model.AgentSplit})
		c.replies["ls"] = ternOut(c.ls)
		ternScript(g, c.replies)
		got := as[model.AgentPlaced](t, run(t, g, model.SendAgentBack{Block: "31", IssueRef: "demo#ab12"}))
		if got.Err == nil || got.Err.Error() != "exit status 1: tern: refused" || !got.Moved || got.Open || !got.Back {
			t.Errorf("%s: %+v", name, got)
		}
		if stored, _ := ReadAgents(file); stored[0].Open || !stored[0].Background {
			t.Errorf("%s: agents.json %+v", name, stored)
		}
	}
}

func TestPruningKeepsABlockOfTheHiddenSession(t *testing.T) {
	g, dirs := agentGateway(t)
	file := seedAgent(t, dirs, model.AgentEntry{Block: "18494129176578", Background: true})
	ternScript(g, map[string]func() ([]byte, error){"ls": ternOut(lsWithAgents)})
	if got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{})); got.Err != nil || len(got.Agents) != 1 {
		t.Fatalf("pruned %+v", got)
	}
	if stored, _ := ReadAgents(file); len(stored) != 1 {
		t.Errorf("agents.json %+v", stored)
	}
}

func TestClosingAFinishedAgentClosesItsBlockAndDropsItsEntryAndPrompt(t *testing.T) {
	g, dirs := agentGateway(t)
	prompt := writeAgentFile(t, filepath.Join(t.TempDir(), "p.md"), "go")
	file := seedAgent(t, dirs, model.AgentEntry{Block: "31", Background: true, PromptFile: prompt})
	seedAgent(t, dirs, model.AgentEntry{Block: "32", Background: true})
	calls := ternScript(g, map[string]func() ([]byte, error){"close": ternOut(`{"block":31}`)})
	got := as[model.AgentClosed](t, run(t, g, model.CloseAgent{Block: "31", PromptFile: prompt}))
	if got.Err != nil || len(got.Agents) != 1 || got.Agents[0].Block != "32" || !reflect.DeepEqual(*calls, [][]string{{"close", "31", "--json"}}) {
		t.Fatalf("%+v, ran %q", got, *calls)
	}
	if stored, _ := ReadAgents(file); len(stored) != 1 || stored[0].Block != "32" {
		t.Errorf("agents.json %+v", stored)
	}
	if _, err := os.Stat(prompt); !os.IsNotExist(err) {
		t.Errorf("prompt file stays: %v", err)
	}
}

func TestAFailedCloseKeepsTheEntryAndThePrompt(t *testing.T) {
	g, dirs := agentGateway(t)
	prompt := writeAgentFile(t, filepath.Join(t.TempDir(), "p.md"), "go")
	file := seedAgent(t, dirs, model.AgentEntry{Block: "31", Background: true, PromptFile: prompt})
	ternScript(g, map[string]func() ([]byte, error){"close": func() ([]byte, error) { return []byte("no block\n"), errors.New("exit status 1") }})
	got := as[model.AgentClosed](t, run(t, g, model.CloseAgent{Block: "31", PromptFile: prompt}))
	if got.Err == nil || got.Err.Error() != "exit status 1: no block" {
		t.Fatalf("%+v", got)
	}
	if stored, _ := ReadAgents(file); len(stored) != 1 {
		t.Errorf("agents.json %+v", stored)
	}
	if _, err := os.Stat(prompt); err != nil {
		t.Errorf("prompt file: %v", err)
	}
}

func TestRecordingWhereTheRelaySawAnAgentChangesOnlyItsOpenFlag(t *testing.T) {
	g, dirs := agentGateway(t)
	seedAgent(t, dirs, model.AgentEntry{Block: "31", IssueRef: "demo#ab12", Background: true})
	file := seedAgent(t, dirs, model.AgentEntry{Block: "32", Background: true, Open: true})
	got := as[model.AgentOpenSet](t, run(t, g, model.SetAgentOpen{Block: "31", Open: true}))
	if got.Err != nil || got.Block != "31" || !got.Open {
		t.Fatalf("%+v", got)
	}
	got = as[model.AgentOpenSet](t, run(t, g, model.SetAgentOpen{Block: "32", Open: false}))
	if got.Err != nil || got.Open {
		t.Fatalf("%+v", got)
	}
	stored, _ := ReadAgents(file)
	if !stored[0].Open || !stored[0].Background || stored[0].IssueRef != "demo#ab12" || stored[1].Open || !stored[1].Background {
		t.Errorf("agents.json %+v", stored)
	}
}

func TestClosingSkipsAnAgentWhoseEntryReadsOpenNow(t *testing.T) {
	g, dirs := agentGateway(t)
	prompt := writeAgentFile(t, filepath.Join(t.TempDir(), "p.md"), "go")
	file := seedAgent(t, dirs, model.AgentEntry{Block: "31", Background: true, Open: true, PromptFile: prompt})
	calls := ternScript(g, map[string]func() ([]byte, error){"close": ternOut(`{"block":31}`)})
	got := as[model.AgentClosed](t, run(t, g, model.CloseAgent{Block: "31"}))
	if got.Err != nil || !got.Kept || len(got.Agents) != 1 || !got.Agents[0].Open || len(*calls) != 0 {
		t.Fatalf("%+v, ran %q", got, *calls)
	}
	if stored, _ := ReadAgents(file); len(stored) != 1 {
		t.Errorf("agents.json %+v", stored)
	}
	if _, err := os.Stat(prompt); err != nil {
		t.Errorf("prompt file: %v", err)
	}
}

func TestClosingKeepsASplitAgentAndClosesOneAnotherPaneSentToTheBackground(t *testing.T) {
	g, dirs := agentGateway(t)
	file := seedAgent(t, dirs, model.AgentEntry{Block: "31"})
	calls := ternScript(g, map[string]func() ([]byte, error){"close": ternOut(`{"block":31}`)})
	got := as[model.AgentClosed](t, run(t, g, model.CloseAgent{Block: "31"}))
	if got.Err != nil || !got.Kept || len(got.Agents) != 1 || len(*calls) != 0 {
		t.Fatalf("split agent: %+v, ran %q", got, *calls)
	}
	if _, err := UpdateAgents(file, func(l []model.AgentEntry) []model.AgentEntry { l[0].Background = true; return l }); err != nil {
		t.Fatal(err)
	}
	got = as[model.AgentClosed](t, run(t, g, model.CloseAgent{Block: "31"}))
	if got.Err != nil || got.Kept || len(got.Agents) != 0 || len(*calls) != 1 {
		t.Fatalf("background agent: %+v, ran %q", got, *calls)
	}
}

func TestClosingAnAgentWhenAgentsJSONCannotBeReadRunsNothing(t *testing.T) {
	g, dirs := agentGateway(t)
	file := seedAgent(t, dirs, model.AgentEntry{Block: "31", Background: true})
	if err := os.WriteFile(file, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := ternScript(g, map[string]func() ([]byte, error){"close": ternOut(`{"block":31}`)})
	got := as[model.AgentClosed](t, run(t, g, model.CloseAgent{Block: "31"}))
	if got.Err == nil || got.Kept || len(*calls) != 0 {
		t.Fatalf("%+v, ran %q", got, *calls)
	}
}

func TestRecordingAnAgentInTheHiddenSessionCanMarkItBackground(t *testing.T) {
	g, dirs := agentGateway(t)
	file := seedAgent(t, dirs, model.AgentEntry{Block: "31", Open: true})
	got := as[model.AgentOpenSet](t, run(t, g, model.SetAgentOpen{Block: "31", Background: true}))
	if got.Err != nil || !got.Background {
		t.Fatalf("%+v", got)
	}
	if stored, _ := ReadAgents(file); !stored[0].Background || stored[0].Open {
		t.Errorf("agents.json %+v", stored)
	}
}

func TestAChangeRunsAgainWhenAnotherPaneChangedTheFileUnderIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.json")
	writeAgents(t, path, model.AgentEntry{Block: "1"})
	var calls int
	other := model.AgentEntry{Block: "2", Open: true}
	got, err := UpdateAgents(path, func(l []model.AgentEntry) []model.AgentEntry {
		calls++
		if calls == 1 {
			// The Pane starting an agent reads; another Pane flags an open agent and appends its own before the write.
			writeAgents(t, path, other)
		}
		return append(l, model.AgentEntry{Block: "3"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Errorf("change ran %d times, want 2", calls)
	}
	var blocks []string
	for _, e := range got {
		blocks = append(blocks, e.Block)
	}
	if !slices.Equal(blocks, []string{"1", "2", "3"}) {
		t.Errorf("blocks %v: a change was lost", blocks)
	}
	if stored, _ := ReadAgents(path); !reflect.DeepEqual(stored, got) {
		t.Errorf("stored %+v, want %+v", stored, got)
	}
}

func TestAChangeThatKeepsFindingTheFileChangedReportsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.json")
	writeAgents(t, path, model.AgentEntry{Block: "1"})
	var calls int
	_, err := UpdateAgents(path, func(l []model.AgentEntry) []model.AgentEntry {
		calls++
		writeAgents(t, path, model.AgentEntry{Block: "other"})
		return nil
	})
	if !errors.Is(err, guardedfile.ErrChanged) {
		t.Fatalf("err = %v, want ErrChanged", err)
	}
	if calls < 2 {
		t.Errorf("change ran %d times", calls)
	}
	stored, _ := ReadAgents(path)
	if len(stored) != calls+1 {
		t.Errorf("stored %+v: the other writer's entries should stand", stored)
	}
}

func writeAgents(t *testing.T, path string, entries ...model.AgentEntry) {
	t.Helper()
	list, err := ReadAgents(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(agentsDoc{Agents: append(list, entries...)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// watchClock makes g's clock tick 11 s on every read, past what a listing is trusted for, so no caller finds the cache fresh,
// and sends on the returned channel at each read. liveBlocks reads the clock while it holds its lock, so a caller that has sent
// is about to join or start the running ask before anything else can finish it. The channel holds every read a test makes.
func watchClock(g *Gateway) <-chan struct{} {
	reads := make(chan struct{}, 64)
	var n atomic.Int64
	base := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	g.liveCache.live = map[string]bool{"stale": true}
	g.now = func() time.Time {
		reads <- struct{}{}
		return base.Add(time.Duration(n.Add(1)) * 11 * time.Second)
	}
	return reads
}

// waitReads waits for n more clock reads. Failing takes its time, so it only counts when a caller never got that far.
func waitReads(t *testing.T, reads <-chan struct{}, n int) {
	t.Helper()
	for range n {
		select {
		case <-reads:
		case <-time.After(10 * time.Second):
			t.Fatal("a caller never reached the listing")
		}
	}
}

func TestLiveBlocksCallerReturnsAtItsOwnDeadlineWhileAnotherAskRuns(t *testing.T) {
	g, _ := agentGateway(t)
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	g.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return lsOf("1"), nil
	}
	slow := make(chan error, 1)
	go func() { _, _, err := g.liveBlocks(context.Background(), false); slow <- err }()
	<-started
	past, cancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer cancel()
	short := make(chan error, 1)
	go func() { _, _, err := g.liveBlocks(past, false); short <- err }()
	select {
	case err := <-short:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the short caller got %v, want its deadline error", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the short caller never returned at its own deadline")
	}
	close(release)
	if err := <-slow; err != nil {
		t.Errorf("the slow caller: %v", err)
	}
}

func TestLiveBlocksConcurrentCallersShareOneAsk(t *testing.T) {
	g, _ := agentGateway(t)
	reads := watchClock(g)
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	var asked atomic.Int32
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		asked.Add(1)
		<-release
		return lsOf("1"), nil
	}
	const callers = 5
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if live, _, err := g.liveBlocks(context.Background(), false); err != nil || !live["1"] {
				t.Errorf("got %v, %v", live, err)
			}
		}()
	}
	// Each caller reads the clock once to look at the cache; the one that starts the ask reads it once more. All of them
	// get there while the ask is still held, or one of them is waiting on a lock the running ask holds.
	waitReads(t, reads, callers+1)
	once.Do(func() { close(release) })
	wg.Wait()
	if n := asked.Load(); n != 1 {
		t.Errorf("tern ls ran %d times, want 1", n)
	}
}

func TestACallerJoiningARunningAskIsToldItsAnswerMayBeOlderThanItsCall(t *testing.T) {
	g, _ := agentGateway(t)
	reads := watchClock(g)
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		started <- struct{}{}
		<-release
		return lsOf("1"), nil
	}
	type answer struct {
		cached bool
		err    error
	}
	first, joiner := make(chan answer, 1), make(chan answer, 1)
	go func() { _, cached, err := g.liveBlocks(context.Background(), false); first <- answer{cached, err} }()
	<-started
	waitReads(t, reads, 2)
	go func() { _, cached, err := g.liveBlocks(context.Background(), false); joiner <- answer{cached, err} }()
	waitReads(t, reads, 1)
	close(release)
	if got := <-first; got.err != nil || got.cached {
		t.Errorf("the caller that started the ask: %+v, want its own fresh answer", got)
	}
	if got := <-joiner; got.err != nil || !got.cached {
		t.Errorf("the caller that joined the ask: %+v, want an answer that may be older than its call", got)
	}
}

func TestAnAskThatBeganBeforeAnotherAndEndsAfterItDoesNotReplaceItsListing(t *testing.T) {
	g, _ := agentGateway(t)
	watchClock(g)
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	var asks atomic.Int32
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		if asks.Add(1) == 1 {
			started <- struct{}{}
			<-release
			return lsOf("1"), nil
		}
		return lsOf("2"), nil
	}
	older := make(chan struct{})
	go func() { _, _, _ = g.liveBlocks(context.Background(), false); close(older) }()
	<-started
	if live, _, err := g.liveBlocks(context.Background(), true); err != nil || !live["2"] {
		t.Fatalf("the fresh ask: %v, %v", live, err)
	}
	close(release)
	<-older
	g.liveCache.mu.Lock()
	defer g.liveCache.mu.Unlock()
	if !g.liveCache.live["2"] || g.liveCache.live["1"] {
		t.Errorf("the cached listing is %v, want the one from the ask that began later", g.liveCache.live)
	}
}

func TestRefreshingDoesNotAdoptAnAgentFromAListingThatBeganBeforeItsPaneOpened(t *testing.T) {
	g, dirs := agentGateway(t)
	file := filepath.Join(dirs.State, AgentsFile)
	putAgents(t, file, model.AgentEntry{Block: "1", PaneBlock: "7"})
	reads := watchClock(g)
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	var asks atomic.Int32
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		if asks.Add(1) == 1 {
			started <- struct{}{}
			<-release
			return lsOf("1", "7", "9"), nil // listed before Pane 8 opened
		}
		return lsOf("1", "2", "7", "8", "9"), nil
	}
	first := make(chan struct{})
	go func() { run(t, g, model.RefreshAgents{PaneBlock: "9"}); close(first) }()
	<-started
	waitReads(t, reads, 2)
	// Pane 8 opens and starts an agent while that listing is still being taken.
	putAgents(t, file, model.AgentEntry{Block: "2", PaneBlock: "8"})
	second := make(chan struct{})
	go func() { run(t, g, model.RefreshAgents{PaneBlock: "9"}); close(second) }()
	waitReads(t, reads, 1)
	close(release)
	<-first
	<-second
	stored, err := ReadAgents(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range stored {
		if e.Block == "2" && e.PaneBlock != "8" {
			t.Fatalf("Pane 8's agent was adopted by Pane 9: %+v", stored)
		}
	}
}

func TestAgentConfigForwardCommentsIsOffUnlessSet(t *testing.T) {
	cfg, err := ReadAgentConfig(writeAgentFile(t, filepath.Join(t.TempDir(), "agent.toml"), "forward_comments = true\n[projects.quiet]\nforward_comments = false\n[projects.loud]\nname = \"x\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	for project, want := range map[string]bool{"other": true, "quiet": false, "loud": true} {
		if got := cfg.For(project).ForwardComments; got != want {
			t.Errorf("forward_comments for %s = %v, want %v", project, got, want)
		}
	}
	off, err := ReadAgentConfig(writeAgentFile(t, filepath.Join(t.TempDir(), "agent.toml"), "[projects.on]\nforward_comments = true\n"))
	if err != nil {
		t.Fatal(err)
	}
	if off.For("other").ForwardComments || !off.For("on").ForwardComments {
		t.Errorf("default %v, project table %v; want off, on", off.For("other").ForwardComments, off.For("on").ForwardComments)
	}
	if _, err := ReadAgentConfig(writeAgentFile(t, filepath.Join(t.TempDir(), "agent.toml"), "forward_comments = \"yes\"\n")); err == nil {
		t.Error("a non-boolean forward_comments was accepted")
	}
}

func TestAgentCommandLinePassesForwardCommentsOnlyWithAnAddress(t *testing.T) {
	on := AgentCommandLine("me", "demo#ab12", AgentMessaging{AddressPrefix: "dana/omp", ForwardComments: true}, AgentRoute{}, []string{"omp"}, "/p.md")
	if want := []string{"tern-kata", "agent", "--as=me", "--address-prefix=dana/omp", "--forward-comments", "--ref=demo#ab12", "--", "omp", "@/p.md"}; !slices.Equal(on, want) {
		t.Errorf("on: %q, want %q", on, want)
	}
	if line := AgentCommandLine("me", "demo#ab12", AgentMessaging{AddressPrefix: "dana/omp"}, AgentRoute{}, []string{"omp"}, "/p.md"); slices.Contains(line, "--forward-comments") {
		t.Errorf("off: %q holds --forward-comments", line)
	}
	if line := AgentCommandLine("me", "demo#ab12", AgentMessaging{ForwardComments: true}, AgentRoute{}, []string{"codex"}, "/p.md"); slices.Contains(line, "--forward-comments") {
		t.Errorf("no address: %q holds --forward-comments", line)
	}
}

func TestAgentConfigMessageFromIsPerProjectAndValidated(t *testing.T) {
	cfg, err := ReadAgentConfig(writeAgentFile(t, filepath.Join(t.TempDir(), "agent.toml"),
		"message_from = [\"dana\", \"dana-laptop\"]\n[projects.alone]\nmessage_from = []\n[projects.other]\nmessage_from = [\"eve\"]\n[projects.plain]\nname = \"x\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	for project, want := range map[string][]string{"unlisted": {"dana", "dana-laptop"}, "plain": {"dana", "dana-laptop"}, "alone": {}, "other": {"eve"}} {
		if got := cfg.For(project).MessageFrom; !slices.Equal(got, want) {
			t.Errorf("message_from for %s = %q, want %q", project, got, want)
		}
	}
	if none, err := ReadAgentConfig(filepath.Join(t.TempDir(), "missing.toml")); err != nil || len(none.For("demo").MessageFrom) != 0 {
		t.Errorf("no file: %v, %v; want no actors", none.For("demo").MessageFrom, err)
	}
	for _, text := range []string{"message_from = \"dana\"\n", "message_from = [\"\"]\n", "message_from = [\"a,b\"]\n", "[projects.p]\nmessage_from = [\"a b\"]\n"} {
		if _, err := ReadAgentConfig(writeAgentFile(t, filepath.Join(t.TempDir(), "agent.toml"), text)); err == nil || !strings.Contains(err.Error(), "message_from") {
			t.Errorf("%q: err %v; want a refusal naming the key", text, err)
		}
	}
}

func TestAgentCommandLinePassesEveryMessageFromActorOnlyWithAnAddress(t *testing.T) {
	line := AgentCommandLine("me", "demo#ab12", AgentMessaging{AddressPrefix: "dana/omp", MessageFrom: []string{"dana-laptop", "eve"}}, AgentRoute{}, []string{"omp"}, "/p.md")
	if want := []string{"tern-kata", "agent", "--as=me", "--address-prefix=dana/omp", "--message-from=dana-laptop", "--message-from=eve", "--ref=demo#ab12", "--", "omp", "@/p.md"}; !slices.Equal(line, want) {
		t.Errorf("with an address: %q, want %q", line, want)
	}
	if line := AgentCommandLine("me", "demo#ab12", AgentMessaging{MessageFrom: []string{"eve"}}, AgentRoute{}, []string{"codex"}, "/p.md"); hasFlag(line, "--message-from") {
		t.Errorf("no address: %q holds --message-from", line)
	}
}

func TestStartingAnAgentRecordsAndPassesItsMessageFrom(t *testing.T) {
	for _, name := range []string{"KATA_HOME", "KATA_SERVER", "KATA_AUTH_TOKEN_FILE", "KATA_ALLOW_INSECURE"} {
		t.Setenv(name, "")
	}
	g, dirs := agentGateway(t)
	writeAgentFile(t, filepath.Join(dirs.Config, "agent.toml"), "message_from = [\"dana-laptop\"]\n[projects.demo]\ncheckout = \"/work/demo\"\n")
	var ran []string
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		ran = args
		return []byte(`{"session": 1, "tab": 2, "block": 31}`), nil
	}
	got := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentSplit, IssueUID: "U1", IssueRef: "demo#ab12", IssueTitle: "Fix it",
		ProjectName: "demo", PaneBlock: "7", Actor: "dana"}))
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	if got.Entry.MessageFrom != "dana-laptop" {
		t.Errorf("entry message_from %q", got.Entry.MessageFrom)
	}
	if !slices.Contains(ran, "--message-from=dana-laptop") {
		t.Errorf("ran %q, want --message-from=dana-laptop", ran)
	}
	text, err := os.ReadFile(got.Entry.PromptFile)
	if err != nil || string(text) != AgentPrompt("demo#ab12", "Fix it", "dana", []string{"dana-laptop"}, model.TeamRole{}, nil) {
		t.Errorf("prompt %q, %v", text, err)
	}
}

func TestAgentTomlNameIsTheTeammateAndDefaultsToTheProgram(t *testing.T) {
	unset, err := ReadAgentConfig(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if got := unset.For("demo").Name; got != "omp" {
		t.Errorf("unset name %q, want the default program's", got)
	}
	path := writeAgentFile(t, filepath.Join(t.TempDir(), "agent.toml"), `
name = "builder"
[projects.demo]
name = "demo-builder"
[projects.codex]
command = ["/usr/bin/codex.exe", "--fast"]
[projects.odd]
command = ["/opt/my agent"]
`)
	cfg, err := ReadAgentConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	for project, want := range map[string]string{"other": "builder", "demo": "demo-builder", "codex": "builder"} {
		if got := cfg.For(project).Name; got != want {
			t.Errorf("name for %s %q, want %q", project, got, want)
		}
	}
	bare, err := ReadAgentConfig(writeAgentFile(t, filepath.Join(t.TempDir(), "agent.toml"), "[projects.codex]\ncommand = [\"/usr/bin/codex.exe\"]\n[projects.odd]\ncommand = [\"/opt/my agent\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := bare.For("codex").Name; got != "codex" {
		t.Errorf("name from the command %q, want codex", got)
	}
	if got := bare.For("odd").Name; got != "" {
		t.Errorf("name from an unusable program %q, want none", got)
	}
	for _, text := range []string{"name = \"two words\"\n", "[projects.demo]\nname = \"\"\n"} {
		if _, err := ReadAgentConfig(writeAgentFile(t, filepath.Join(t.TempDir(), "agent.toml"), text)); err == nil || !strings.Contains(err.Error(), "teammate name") {
			t.Errorf("%q: error %v, want one saying the name is no teammate name", text, err)
		}
	}
}

// routeEnv sets the Pane's environment for a route test: the kata variables not named in env are empty.
func routeEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, name := range []string{"KATA_HOME", "KATA_SERVER", "KATA_AUTH_TOKEN", "KATA_AUTH_TOKEN_FILE", "KATA_ALLOW_INSECURE", "KATA_TRUST_PRIVATE_NETWORK", "KATA_DB", "KATA_DSN", "KATA_POSTGRES_SCHEMA", "WORK_TOKEN", "LOCAL_TOKEN"} {
		t.Setenv(name, env[name])
	}
	t.Setenv("HOME", t.TempDir()) // the default kata home is <HOME>/.kata
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	stubLocate(t, "", "", errors.New("no locate answer"))
}

// stubLocate replaces the `kata daemon locate` call that routes a local catalog entry by its socket.
func stubLocate(t *testing.T, network, address string, err error) {
	t.Helper()
	old := locateDaemon
	t.Cleanup(func() { locateDaemon = old })
	locateDaemon = func(context.Context, []string, string) (string, string, error) { return network, address, err }
}

func startRoutedAgent(t *testing.T, g *Gateway, dirs worker.Dirs, ternErr error) (ran []string, got model.AgentStarted) {
	t.Helper()
	writeAgentFile(t, filepath.Join(dirs.Config, "agent.toml"), "")
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if out, ok := ternProbe(args); ok {
			return out, nil
		}
		ran = args
		return []byte(`{"session": 1, "tab": 2, "block": 31}`), ternErr
	}
	return ran, as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentTab, IssueRef: "demo#cd34", ProjectName: "demo", Workspace: "/bound"}))
}

func TestAgentStartedFromAPaneOnAnotherDaemonCarriesThePanesRoute(t *testing.T) {
	entryToken := tokenFile(t, "file-token\n")
	home := catalogHome(t, "[[daemon]]\nname = \"work\"\nurl = \"https://kata.example\"\ntoken_env = \"WORK_TOKEN\"\n[[daemon]]\nname = \"mine\"\nlocal = true\n[[daemon]]\nname = \"owned\"\nlocal = true\ntoken_env = \"LOCAL_TOKEN\"\n[[daemon]]\nname = \"filed\"\nurl = \"https://filed.example\"\ntoken_file = "+strconv.Quote(entryToken)+"\n")
	for name, tc := range map[string]struct {
		env       map[string]string
		current   string
		want      []string // the route flags, with TOKEN standing for the token file the Pane writes
		wantToken string
	}{
		"KATA_HOME":                                  {env: map[string]string{"KATA_HOME": "/tmp/h"}, want: []string{"--home", filepath.Clean(fixturePath("/tmp/h"))}},
		"KATA_SERVER":                                {env: map[string]string{"KATA_SERVER": "https://kata.example", "KATA_ALLOW_INSECURE": "true"}, want: []string{"--home", "DEFAULT", "--server", "https://kata.example", "--allow-insecure"}},
		"KATA_SERVER token":                          {env: map[string]string{"KATA_SERVER": "https://kata.example", "KATA_AUTH_TOKEN": "pane-token"}, want: []string{"--home", "DEFAULT", "--server", "https://kata.example", "--token-file", "TOKEN"}, wantToken: "pane-token"},
		"KATA_SERVER file":                           {env: map[string]string{"KATA_SERVER": "https://kata.example", "KATA_AUTH_TOKEN_FILE": "/run/t"}, want: []string{"--home", "DEFAULT", "--server", "https://kata.example", "--auth-file", "/run/t"}},
		"private network":                            {env: map[string]string{"KATA_SERVER": "http://100.64.0.5:7777", "KATA_AUTH_TOKEN": "pane-token", "KATA_TRUST_PRIVATE_NETWORK": "1"}, want: []string{"--home", "DEFAULT", "--server", "http://100.64.0.5:7777", "--token-file", "TOKEN", "--trust-private-network"}, wantToken: "pane-token"},
		"trust alone is no route":                    {env: map[string]string{"KATA_TRUST_PRIVATE_NETWORK": "1", "KATA_AUTH_TOKEN": "pane-token"}},
		"insecure is only 1/true":                    {env: map[string]string{"KATA_SERVER": "https://kata.example", "KATA_ALLOW_INSECURE": "yes"}, want: []string{"--home", "DEFAULT", "--server", "https://kata.example"}},
		"a switch, token_env":                        {env: map[string]string{"KATA_HOME": home, "WORK_TOKEN": "work-token", "KATA_SERVER": "https://ignored.example"}, current: "work", want: []string{"--home", home, "--daemon", "work", "--token-file", "TOKEN"}, wantToken: "work-token"},
		"a local entry's own token beats the Pane's": {env: map[string]string{"KATA_HOME": home, "KATA_AUTH_TOKEN": "pane-token", "LOCAL_TOKEN": "entry-token"}, current: "owned", want: []string{"--home", home, "--daemon", "owned", "--token-file", "TOKEN", "--env-file", "ENV"}, wantToken: "entry-token"},
		"a switch, token_file":                       {env: map[string]string{"KATA_HOME": home}, current: "filed", want: []string{"--home", home, "--daemon", "filed", "--token-file", "TOKEN"}, wantToken: "file-token"},
		"a switch to a local":                        {env: map[string]string{"KATA_HOME": home}, current: "mine", want: []string{"--home", home, "--daemon", "mine"}},
		"a local, the Pane's token":                  {env: map[string]string{"KATA_HOME": home, "KATA_AUTH_TOKEN": "pane-token"}, current: "mine", want: []string{"--home", home, "--daemon", "mine", "--token-file", "TOKEN"}, wantToken: "pane-token"},
		"a local, the Pane's file":                   {env: map[string]string{"KATA_HOME": home, "KATA_AUTH_TOKEN_FILE": "/run/t"}, current: "mine", want: []string{"--home", home, "--daemon", "mine", "--auth-file", "/run/t"}},
	} {
		t.Run(name, func(t *testing.T) {
			routeEnv(t, tc.env)
			g, dirs := agentGateway(t)
			g.current = tc.current
			ran, got := startRoutedAgent(t, g, dirs, nil)
			if got.Err != nil {
				t.Fatal(got.Err)
			}
			tokenFile := got.Entry.PromptFile + ".token"
			want := slices.Clone(tc.want)
			for i := range want {
				switch want[i] {
				case "TOKEN":
					want[i] = tokenFile
				case "ENV":
					want[i] = got.Entry.PromptFile + ".env"
				case "DEFAULT":
					want[i] = filepath.Join(os.Getenv("HOME"), ".kata")
				}
			}
			want = append(append([]string{"new", "tab", "--cwd", "/bound", "--json", "--", "tern-kata", "agent"}, want...), "--ref=demo#cd34", "--", "omp")
			if len(ran) < len(want) || !slices.Equal(ran[:len(want)], want) {
				t.Fatalf("ran %q, want a prefix %q", ran, want)
			}
			for _, secret := range []string{"pane-token", "work-token"} {
				if strings.Contains(strings.Join(ran, " "), secret) {
					t.Errorf("the command line carries %s: %q", secret, ran)
				}
			}
			if tc.wantToken == "" {
				if _, err := os.Stat(tokenFile); err == nil {
					t.Error("a token file was written for a route without a token")
				}
				return
			}
			info, err := os.Stat(tokenFile)
			if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) { // Windows has no mode bits; readTokenFile below checks the ACL
				t.Fatalf("token file: %v, %v", info, err)
			}
			if tok, err := readTokenFile(tokenFile); err != nil || tok != tc.wantToken {
				t.Errorf("token file holds %q, %v; kata's checks must pass and it must hold %q", tok, err, tc.wantToken)
			}
			removePrompt(got.Entry.PromptFile)
			if _, err := os.Stat(tokenFile); err == nil {
				t.Error("the token file outlived its prompt file")
			}
		})
	}
}

func TestFailedAgentStartsLeaveNoTokenFile(t *testing.T) {
	routeEnv(t, map[string]string{"KATA_SERVER": "https://kata.example", "KATA_AUTH_TOKEN": "pane-token"})
	g, dirs := agentGateway(t)
	_, got := startRoutedAgent(t, g, dirs, errors.New("tern failed"))
	if got.Err == nil {
		t.Fatal("the start succeeded")
	}
	if left, _ := filepath.Glob(filepath.Join(dirs.State, AgentPromptsFolder, "*")); len(left) != 0 {
		t.Errorf("a failed start left %q", left)
	}
}

func TestAgentStartRefusedWhenTheSwitchedEntrysTokenCannotBeResolved(t *testing.T) {
	home := catalogHome(t, "[[daemon]]\nname = \"work\"\nurl = \"https://kata.example\"\ntoken_env = \"WORK_TOKEN\"\n")
	routeEnv(t, map[string]string{"KATA_HOME": home})
	g, dirs := agentGateway(t)
	g.current = "work"
	g.runTern = func(context.Context, []string) ([]byte, error) { t.Error("tern was asked"); return nil, nil }
	writeAgentFile(t, filepath.Join(dirs.Config, "agent.toml"), "")
	got := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentTab, IssueRef: "demo#cd34", ProjectName: "demo", Workspace: "/bound"}))
	if got.Err == nil || !strings.Contains(got.Err.Error(), "WORK_TOKEN") {
		t.Errorf("err = %v", got.Err)
	}
}

func catalogHome(t *testing.T, config string) string {
	t.Helper()
	home := t.TempDir()
	writeAgentFile(t, filepath.Join(home, "config.toml"), config)
	return home
}

func tokenFile(t *testing.T, text string) string {
	t.Helper()
	dir := t.TempDir()
	// kata v0.27 also refuses a token file whose folder others may write, as t.TempDir's is under a 002 umask
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "token")
	f, err := safefileio.CreatePrivateFile(path) // private as kata checks it on every OS: 0600 on Unix, a current-user-only ACL on Windows
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// checkout is a git work tree with the given .kata.local.toml (none when empty) that becomes the working directory.
func checkout(t *testing.T, pin string) {
	t.Helper()
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if pin != "" {
		writeAgentFile(t, filepath.Join(dir, ".kata.local.toml"), pin)
	}
	t.Chdir(dir)
}

func TestAgentRouteEnvironment(t *testing.T) {
	t.Setenv("WORK_TOKEN", "from-env")
	t.Setenv("MISSING_TOKEN", "")
	catalog := func(active, auth string) string {
		return catalogHome(t, "active_daemon = \""+active+"\"\n"+auth+
			"[[daemon]]\nname = \"mine\"\nlocal = true\n"+
			"[[daemon]]\nname = \"other\"\nlocal = true\n"+
			"[[daemon]]\nname = \"work\"\nurl = \"https://kata.example\"\ntoken_env = \"WORK_TOKEN\"\nallow_insecure = true\n"+
			"[[daemon]]\nname = \"inline\"\nurl = \"https://i.example\"\ntoken = \"inline-token\"\n"+
			"[[daemon]]\nname = \"bare\"\nurl = \"https://b.example\"\n"+
			"[[daemon]]\nname = \"unset\"\nurl = \"https://u.example\"\ntoken_env = \"MISSING_TOKEN\"\n"+
			"[[daemon]]\nname = \"profile\"\nlocal = true\nhome = \"/profiles/p\"\ninstance_uid = \"01HZZZZZZZZZZZZZZZZZZZZZZZ\"\n")
	}
	local, remote, authed := catalog("mine", ""), catalog("work", ""), catalog("mine", "[auth]\ntoken_file = \"/etc/kata-token\"\n")
	const pane = "PANE" // replaced by a new token file per case, so no case reads another's
	// Whatever the block inherited is dropped first, so none of it reaches the Pane's daemon.
	allCreds := []string{"KATA_SERVER", "KATA_AUTH_TOKEN", "KATA_AUTH_TOKEN_FILE", "KATA_ALLOW_INSECURE", "KATA_TRUST_PRIVATE_NETWORK", "KATA_DSN", "KATA_DB", "KATA_POSTGRES_SCHEMA"}
	for name, tc := range map[string]struct {
		route   AgentRoute
		pin     string
		set     []string
		wantErr string
	}{
		"zero":                                         {route: AgentRoute{}},
		"home":                                         {route: AgentRoute{Home: "/h"}, set: []string{"KATA_HOME=/h"}},
		"home with the Pane's token":                   {route: AgentRoute{Home: "/h", TokenFile: pane}, set: []string{"KATA_HOME=/h", "KATA_AUTH_TOKEN=pane-token"}},
		"server":                                       {route: AgentRoute{Server: "https://s"}, set: []string{"KATA_SERVER=https://s"}},
		"server with a file":                           {route: AgentRoute{Server: "https://s", TokenFile: pane, AllowInsecure: true}, set: []string{"KATA_SERVER=https://s", "KATA_AUTH_TOKEN=pane-token", "KATA_ALLOW_INSECURE=1"}},
		"server, private network":                      {route: AgentRoute{Server: "http://100.64.0.5:7777", TokenFile: tokenFile(t, "t2\n"), TrustPrivate: true}, set: []string{"KATA_SERVER=http://100.64.0.5:7777", "KATA_AUTH_TOKEN=t2", "KATA_TRUST_PRIVATE_NETWORK=1"}},
		"the Pane's own token file is passed on":       {route: AgentRoute{Server: "https://s", AuthFile: "/run/t"}, set: []string{"KATA_SERVER=https://s", "KATA_AUTH_TOKEN_FILE=/run/t"}},
		"local entry, the Pane's token":                {route: AgentRoute{Home: local, Daemon: "mine", TokenFile: tokenFile(t, "t3\n")}, set: []string{"KATA_HOME=" + local, "KATA_AUTH_TOKEN=t3"}},
		"local entry, the Pane's file":                 {route: AgentRoute{Home: local, Daemon: "mine", AuthFile: "/run/t"}, set: []string{"KATA_HOME=" + local, "KATA_AUTH_TOKEN_FILE=/run/t"}},
		"a file kata would refuse":                     {route: AgentRoute{Server: "https://s", TokenFile: "relative"}, wantErr: "absolute"},
		"remote entry":                                 {route: AgentRoute{Home: local, Daemon: "work", TokenFile: pane}, set: []string{"KATA_HOME=" + local, "KATA_SERVER=https://kata.example", "KATA_AUTH_TOKEN=pane-token", "KATA_ALLOW_INSECURE=1"}},
		"remote entry, no file":                        {route: AgentRoute{Home: local, Daemon: "work"}, set: []string{"KATA_HOME=" + local, "KATA_SERVER=https://kata.example", "KATA_AUTH_TOKEN=from-env", "KATA_ALLOW_INSECURE=1"}},
		"inline token":                                 {route: AgentRoute{Home: local, Daemon: "inline"}, set: []string{"KATA_HOME=" + local, "KATA_SERVER=https://i.example", "KATA_AUTH_TOKEN=inline-token"}},
		"entry with no token":                          {route: AgentRoute{Home: local, Daemon: "bare"}, set: []string{"KATA_HOME=" + local, "KATA_SERVER=https://b.example"}},
		"no token but [auth]":                          {route: AgentRoute{Home: authed, Daemon: "bare"}, wantErr: "[auth] token_file that kata would send"},
		"[auth] but a token":                           {route: AgentRoute{Home: authed, Daemon: "inline"}, set: []string{"KATA_HOME=" + authed, "KATA_SERVER=https://i.example", "KATA_AUTH_TOKEN=inline-token"}},
		"token_env unset":                              {route: AgentRoute{Home: local, Daemon: "unset"}, wantErr: `token_env "MISSING_TOKEN" is unset`},
		"local profile":                                {route: AgentRoute{Home: local, Daemon: "profile"}, set: []string{"KATA_HOME=" + profileHome}},
		"profile, the Pane's token":                    {route: AgentRoute{Home: local, Daemon: "profile", TokenFile: tokenFile(t, "t4\n")}, set: []string{"KATA_HOME=" + profileHome, "KATA_AUTH_TOKEN=t4"}},
		"the current local":                            {route: AgentRoute{Home: local, Daemon: "other"}, set: []string{"KATA_HOME=" + local}},
		"unreachable local":                            {route: AgentRoute{Home: remote, Daemon: "mine"}, wantErr: "no variable that names a local daemon"},
		"local, pin to a url":                          {route: AgentRoute{Home: local, Daemon: "mine"}, pin: "version = 1\n[server]\nurl = \"https://pinned.example\"\n", wantErr: "pins https://pinned.example"},
		"local, pin to another":                        {route: AgentRoute{Home: local, Daemon: "mine"}, pin: "version = 1\n[server]\ndaemon = \"other\"\n", wantErr: "pins daemon other"},
		"local without a home, pin to itself":          {route: AgentRoute{Home: local, Daemon: "mine"}, pin: "version = 1\n[server]\ndaemon = \"mine\"\n", wantErr: "pins daemon mine"},
		"profile, pin to itself keeps the Pane's home": {route: AgentRoute{Home: local, Daemon: "profile"}, pin: "version = 1\n[server]\ndaemon = \"profile\"\n", set: []string{"KATA_HOME=" + local}},
		"profile, pin to another":                      {route: AgentRoute{Home: local, Daemon: "profile"}, pin: "version = 1\n[server]\ndaemon = \"other\"\n", wantErr: "pins daemon other"},
		"remote beats a pin":                           {route: AgentRoute{Home: local, Daemon: "bare"}, pin: "version = 1\n[server]\nurl = \"https://pinned.example\"\n", set: []string{"KATA_HOME=" + local, "KATA_SERVER=https://b.example"}},
		"an entry not listed":                          {route: AgentRoute{Home: local, Daemon: "nope"}, wantErr: `daemon "nope" is not in the catalog`},
	} {
		t.Run(name, func(t *testing.T) {
			checkout(t, tc.pin)
			if tc.route.TokenFile == pane {
				tc.route.TokenFile = tokenFile(t, "pane-token\n")
			}
			set, unset, err := tc.route.Env("")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
				}
				return
			}
			wantUnset := allCreds
			if tc.route.IsZero() {
				wantUnset = nil
			}
			if err != nil || !slices.Equal(set, tc.set) || !slices.Equal(unset, wantUnset) {
				t.Errorf("set %q, unset %q, err %v; want %q, %q", set, unset, err, tc.set, wantUnset)
			}
		})
	}
}

func TestAgentRouteEnvLeavesTheTokenFileForAReopenAndRetiringTheAgentRemovesIt(t *testing.T) {
	prompt := filepath.Join(t.TempDir(), "prompt-1-2.md")
	written := prompt + agentTokenSuffix
	if err := os.WriteFile(written, []byte("pane-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	own := tokenFile(t, "own-token\n")
	route := AgentRoute{Server: "https://s", TokenFile: written, AuthFile: own}
	// The wrapper's first start, then the same line again as Tern runs it when it reopens or forks the chat.
	for _, start := range []string{"first start", "reopen"} {
		set, _, err := route.Env("")
		if err != nil || !slices.Contains(set, "KATA_AUTH_TOKEN=pane-token") {
			t.Fatalf("%s: set %q, err %v", start, set, err)
		}
	}
	if _, err := os.Stat(own); err != nil {
		t.Errorf("the Pane's own KATA_AUTH_TOKEN_FILE was touched: %v", err)
	}
	removePrompt(prompt)
	if _, err := os.Stat(written); err == nil {
		t.Error("the token file outlived the retired agent")
	}
	if _, err := os.Stat(own); err != nil {
		t.Errorf("retiring the agent removed the Pane's own token file: %v", err)
	}
}

// agentSecret writes a secret file as startAgent does, beside a prompt file in an agent-prompts folder.
func agentSecret(t *testing.T, file, secret string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateFile(file, secret); err != nil {
		t.Fatal(err)
	}
}

func TestAForkOfAnAgentOnATokenRouteStillStartsAfterTheOriginalIsRetired(t *testing.T) {
	prompts := filepath.Join(t.TempDir(), AgentPromptsFolder)
	prompt := filepath.Join(prompts, "prompt-7-1.md")
	agentSecret(t, prompt+agentTokenSuffix, "pane-token")
	agentSecret(t, prompt+agentEnvSuffix, "WORK_TOKEN=w")
	// The fork's line, as the reopen hook gives it: the original's files, run in block 12, forked from block 7.
	line := AgentRoute{Server: "https://s", TokenFile: prompt + agentTokenSuffix, EnvFile: prompt + agentEnvSuffix}
	start := func(block, from string) ([]string, error) {
		route, err := line.Forked(block, from)
		if err != nil {
			return nil, err
		}
		set, _, err := route.Env("")
		return set, err
	}
	if set, err := start("12", "7"); err != nil || !slices.Contains(set, "KATA_AUTH_TOKEN=pane-token") || !slices.Contains(set, "WORK_TOKEN=w") {
		t.Fatalf("the fork's first start: set %q, err %v", set, err)
	}
	removePrompt(prompt) // the original agent's entry is retired
	if set, err := start("12", "7"); err != nil || !slices.Contains(set, "KATA_AUTH_TOKEN=pane-token") || !slices.Contains(set, "WORK_TOKEN=w") {
		t.Fatalf("the fork reopened after the original is gone: set %q, err %v", set, err)
	}
	if set, err := start("13", "12"); err != nil || !slices.Contains(set, "KATA_AUTH_TOKEN=pane-token") {
		t.Fatalf("a fork of the fork: set %q, err %v", set, err)
	}
	if _, err := start("14", "7"); err == nil || !strings.Contains(err.Error(), "cannot read credential file") {
		t.Errorf("a fork of a retired agent with no copy to read: err %v", err)
	}
}

func TestAForkReadsAFileThePaneDidNotWriteWhereItIs(t *testing.T) {
	typed := tokenFile(t, "own-token\n")
	for _, block := range []string{"12", ""} {
		route, err := AgentRoute{Server: "https://s", TokenFile: typed}.Forked(block, "7")
		if err != nil || route.TokenFile != typed {
			t.Errorf("block %q: token file %q, err %v; want %q", block, route.TokenFile, err, typed)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(typed), forkFilePrefix+"*")); len(left) != 0 {
		t.Errorf("a typed token file was copied: %q", left)
	}
}

func TestThePruneAtStartRemovesTheCopiesOfForksTernNoLongerListsWithOneAsk(t *testing.T) {
	g, dirs := agentGateway(t)
	prompts := filepath.Join(dirs.State, AgentPromptsFolder)
	// prompt-9-4.md is a start another Pane may be part way through: its files stay although no entry names them yet.
	kept := []string{"prompt-7-1.md.token", forkFilePrefix + "12-prompt-7-1.md.token", forkFilePrefix + "12-prompt-7-1.md.env", "prompt-9-4.md", "prompt-9-4.md.token"}
	gone := []string{forkFilePrefix + "31-prompt-7-1.md.token", forkFilePrefix + "31-prompt-7-1.md.dsn"}
	for _, name := range slices.Concat(kept, gone) {
		agentSecret(t, filepath.Join(prompts, name), "secret")
	}
	// An entry makes the reconcile ask Tern for the live blocks; the fork sweep must use that answer.
	putAgents(t, filepath.Join(dirs.State, AgentsFile), model.AgentEntry{IssueUID: "U1", IssueRef: "demo#ab12", Block: "5", PromptFile: filepath.Join(prompts, "prompt-7-1.md")})
	live := []string{"5", "12"}
	asked := lsCounter(t, g, &live)
	if got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{})); got.Err != nil || len(got.Agents) != 1 {
		t.Fatalf("pruned %+v", got)
	}
	for _, name := range kept {
		if _, err := os.Stat(filepath.Join(prompts, name)); err != nil {
			t.Errorf("%s was removed: %v", name, err)
		}
	}
	for _, name := range gone {
		if _, err := os.Stat(filepath.Join(prompts, name)); err == nil {
			t.Errorf("%s outlived its fork's block", name)
		}
	}
	if *asked != 1 {
		t.Errorf("tern ls asked %d times, want 1", *asked)
	}
}

func TestThePruneAtStartWithNoEntriesAsksTernOnlyWhenAForkCopyExists(t *testing.T) {
	g, _ := agentGateway(t)
	state := filepath.Join(t.TempDir(), "st[a]te*")
	g.workerDirs = func() (worker.Dirs, error) { return worker.Dirs{Config: t.TempDir(), State: state}, nil }
	live := []string{"12"}
	asked := lsCounter(t, g, &live)
	if got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{})); got.Err != nil || *asked != 0 {
		t.Fatalf("no folder: %+v, asked %d", got, *asked)
	}
	copied := filepath.Join(state, AgentPromptsFolder, forkFilePrefix+"31-prompt-7-1.md.token")
	agentSecret(t, copied, "secret")
	if got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{})); got.Err != nil {
		t.Fatal(got.Err)
	}
	if _, err := os.Stat(copied); err == nil {
		t.Error("the copy of a gone fork stays in a state folder whose name holds glob characters")
	}
	if *asked != 1 {
		t.Errorf("tern ls asked %d times, want 1", *asked)
	}
}

func TestTheRoutesSecretFilesAreOneTable(t *testing.T) {
	prompts := filepath.Join(t.TempDir(), AgentPromptsFolder)
	prompt := filepath.Join(prompts, "prompt-7-1.md")
	agentSecret(t, prompt, "task")
	secrets := map[string]string{"token-file": "pane-token", "dsn-file": "postgres://u:pw@h/db", "env-file": "WORK_TOKEN=w"}
	route := AgentRoute{Server: "https://s"}
	for _, s := range SecretFiles {
		*s.Value(&route) = secrets[s.Flag]
	}
	written, err := route.withSecretFiles(prompt)
	if err != nil {
		t.Fatal(err)
	}
	args := written.Args()
	for _, s := range SecretFiles {
		file := prompt + s.Suffix
		if got := *s.File(&written); got != file {
			t.Errorf("%s names %q, want %q", s.Flag, got, file)
		}
		if got := *s.Value(&written); got != "" {
			t.Errorf("%s left its secret in the route: %q", s.Flag, got)
		}
		if i := slices.Index(args, "--"+s.Flag); i < 0 || args[i+1] != file {
			t.Errorf("Args %q do not carry --%s %s", args, s.Flag, file)
		}
		if got, err := os.ReadFile(file); err != nil || strings.TrimSpace(string(got)) != secrets[s.Flag] {
			t.Errorf("%s holds %q, %v", file, got, err)
		}
		if info, err := os.Stat(file); runtime.GOOS != "windows" && (err != nil || info.Mode().Perm() != 0o600) {
			t.Errorf("%s: %v, %v", file, info, err)
		}
	}
	if left, _ := os.ReadDir(prompts); len(left) != len(SecretFiles)+1 {
		t.Errorf("the folder holds %d files after the writes, want the prompt and one per secret file: %v", len(left), left)
	}
	if strings.Contains(strings.Join(args, " "), "pane-token") {
		t.Errorf("Args carry a secret: %q", args)
	}
	agentSecret(t, prompt+AgentSessionSuffix, "/s/a.jsonl")
	removePrompt(prompt)
	if left, _ := os.ReadDir(prompts); len(left) != 0 {
		t.Errorf("retiring the agent left %v", left)
	}
}

func TestAPrivateFileThatCannotBeWrittenLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	if err := writePrivateFile(filepath.Join(dir, "missing", "x.token"), "secret"); err == nil {
		t.Fatal("a write into a missing folder succeeded")
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("a failed write left %v", left)
	}
}

func TestReopenLuauNamesTheSecretFileFlagsOfTheTable(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "reopen.luau"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`SECRET_FILE_FLAGS: \{ \[string\]: boolean \} = \{([^}]*)\}`).FindSubmatch(src)
	if m == nil {
		t.Fatal("reopen.luau has no SECRET_FILE_FLAGS table")
	}
	var luau, table []string
	for _, name := range regexp.MustCompile(`\["([^"]+)"\]`).FindAllSubmatch(m[1], -1) {
		luau = append(luau, string(name[1]))
	}
	for _, s := range SecretFiles {
		table = append(table, s.Flag)
	}
	slices.Sort(luau)
	slices.Sort(table)
	if !slices.Equal(luau, table) {
		t.Errorf("reopen.luau names the secret file flags %q, SecretFiles has %q", luau, table)
	}
}

func TestAgentStartIsRefusedBeforeAnythingIsWrittenWhenTheRouteCannotWork(t *testing.T) {
	home := catalogHome(t, "active_daemon = \"work\"\n[[daemon]]\nname = \"mine\"\nlocal = true\n[[daemon]]\nname = \"work\"\nurl = \"https://kata.example\"\n")
	routeEnv(t, map[string]string{"KATA_HOME": home})
	g, dirs := agentGateway(t)
	g.current = "mine"
	g.runTern = func(context.Context, []string) ([]byte, error) { t.Error("tern was asked"); return nil, nil }
	writeAgentFile(t, filepath.Join(dirs.Config, "agent.toml"), "")
	got := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentBackground, IssueRef: "demo#cd34", ProjectName: "demo", Workspace: t.TempDir()}))
	if got.Err == nil || !strings.Contains(got.Err.Error(), "active_daemon") {
		t.Errorf("err = %v", got.Err)
	}
	if left, _ := filepath.Glob(filepath.Join(dirs.State, AgentPromptsFolder, "*")); len(left) != 0 {
		t.Errorf("a refused start left %q", left)
	}
}

func TestRouteFromAPaneWithoutKataHomeNamesTheDefaultHomeOnlyWhenRouted(t *testing.T) {
	routeEnv(t, nil)
	g := NewGateway(nil)
	if route, err := g.CurrentAgentRoute(); err != nil || !route.IsZero() {
		t.Errorf("a default Pane's route is %+v, %v; want zero", route, err)
	}
	t.Setenv("KATA_SERVER", "https://kata.example")
	route, err := g.CurrentAgentRoute()
	if want := filepath.Join(os.Getenv("HOME"), ".kata"); err != nil || route.Home != want {
		t.Errorf("a routed Pane's Home = %q, %v; want %q", route.Home, err, want)
	}
}

func TestTokenFileSurvivesAFailedRead(t *testing.T) {
	file := tokenFile(t, "")
	if _, _, err := (AgentRoute{Server: "https://s", TokenFile: file}).Env(""); err == nil {
		t.Fatal("an empty token file was accepted")
	}
	if _, err := os.Stat(file); err != nil {
		t.Errorf("a file that could not be read was removed: %v", err)
	}
}

func TestRoutedAgentCarriesThePanesStorageButNeverADSNOnTheCommandLine(t *testing.T) {
	routeEnv(t, map[string]string{"KATA_HOME": "rel-home", "KATA_DB": "rel.db", "KATA_POSTGRES_SCHEMA": "kata_s", "KATA_DSN": "postgres://u:pw-secret@h/db"})
	cwd := t.TempDir()
	t.Chdir(cwd)
	g, dirs := agentGateway(t)
	ran, got := startRoutedAgent(t, g, dirs, nil)
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	dsnFile := got.Entry.PromptFile + ".dsn"
	want := []string{"tern-kata", "agent", "--home", filepath.Join(cwd, "rel-home"), "--db", filepath.Join(cwd, "rel.db"), "--schema", "kata_s", "--dsn-file", dsnFile, "--ref=demo#cd34", "--", "omp"}
	if i := slices.Index(ran, "tern-kata"); i < 0 || !slices.Equal(ran[i:i+len(want)], want) {
		t.Fatalf("ran %q, want ... %q", ran, want)
	}
	if strings.Contains(strings.Join(ran, " "), "pw-secret") {
		t.Errorf("the command line carries the DSN password: %q", ran)
	}
	if dsn, err := readTokenFile(dsnFile); err != nil || dsn != "postgres://u:pw-secret@h/db" {
		t.Errorf("DSN file holds %q, %v", dsn, err)
	}
	removePrompt(got.Entry.PromptFile)
	if _, err := os.Stat(dsnFile); err == nil {
		t.Error("the DSN file outlived its prompt file")
	}
}

func TestRoutedAgentDoesNotCarryStorageToARemoteRoute(t *testing.T) {
	routeEnv(t, map[string]string{"KATA_SERVER": "https://kata.example", "KATA_DB": "/x.db", "KATA_DSN": "postgres://u:pw@h/db"})
	g, dirs := agentGateway(t)
	ran, got := startRoutedAgent(t, g, dirs, nil)
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	if joined := strings.Join(ran, " "); strings.Contains(joined, "--db") || strings.Contains(joined, "--dsn-file") {
		t.Errorf("a server route carries storage: %q", ran)
	}
}

func TestRoutedAgentCarriesTheCredentialVariablesTheHomeNamesNotAGlobalToken(t *testing.T) {
	config := "active_daemon = \"work\"\n[auth]\ntoken_env = \"PANE_AUTH\"\n" +
		"[[daemon]]\nname = \"work\"\nurl = \"https://kata.example\"\ntoken_env = \"WORK_TOKEN\"\n" +
		"[[daemon]]\nname = \"p\"\nlocal = true\nhome = \"/profiles/p\"\ninstance_uid = \"01HZZZZZZZZZZZZZZZZZZZZZZZ\"\ntoken_env = \"PROFILE_TOKEN\"\n" +
		"[[daemon]]\nname = \"unused\"\nurl = \"https://u.example\"\ntoken_env = \"UNSET_TOKEN\"\n"
	home := catalogHome(t, config)
	routeEnv(t, map[string]string{"KATA_HOME": home})
	t.Setenv("PANE_AUTH", "auth-value")
	t.Setenv("PROFILE_TOKEN", "profile-value")
	t.Setenv("WORK_TOKEN", "work-value")
	t.Setenv("UNSET_TOKEN", "")
	g, dirs := agentGateway(t)
	ran, got := startRoutedAgent(t, g, dirs, nil)
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	if strings.Contains(strings.Join(ran, " "), "--token-file") {
		t.Errorf("a global token is carried for a connection kata scopes by entry: %q", ran)
	}
	text, err := readTokenFile(got.Entry.PromptFile + ".env")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"WORK_TOKEN=work-value", "PROFILE_TOKEN=profile-value", "PANE_AUTH=auth-value"} {
		if !strings.Contains(text, line+"\n") && !strings.HasSuffix(text, line) {
			t.Errorf("env file %q lacks %s", text, line)
		}
	}
	if strings.Contains(text, "UNSET_TOKEN") {
		t.Errorf("an unset variable was written: %q", text)
	}
	removePrompt(got.Entry.PromptFile)
	if _, err := os.Stat(got.Entry.PromptFile + ".env"); err == nil {
		t.Error("the env file outlived its prompt file")
	}
	// The route's own environment carries no KATA_AUTH_TOKEN, so a checkout pinned to another url receives none.
	checkout(t, "version = 1\n[server]\nurl = \"http://127.0.0.1:18777\"\n")
	envFile := tokenFile(t, "WORK_TOKEN=work-value\nKATA_SERVER=evil\nPATH=/x\n")
	set, _, err := (AgentRoute{Home: home, EnvFile: envFile}).Env("")
	if err != nil || slices.Contains(set, "KATA_AUTH_TOKEN=work-value") || !slices.Contains(set, "WORK_TOKEN=work-value") || slices.Contains(set, "KATA_SERVER=evil") {
		t.Errorf("set %q, err %v", set, err)
	}
}

func TestAgentRouteEnvFileFollowsTheRoute(t *testing.T) {
	home := catalogHome(t, "[auth]\ntoken_env = \"PANE_AUTH\"\n[[daemon]]\nname = \"mine\"\nlocal = true\n[[daemon]]\nname = \"work\"\nurl = \"https://w.example\"\ntoken_env = \"WORK_TOKEN\"\n")
	for name, tc := range map[string]struct {
		env     map[string]string
		current string
		want    string
	}{
		"a server route sends only [auth]":                {env: map[string]string{"KATA_SERVER": "https://s", "KATA_HOME": home}, want: "PANE_AUTH=a\n"},
		"a plain local entry (own [auth] token_env)":      {env: map[string]string{"KATA_HOME": home}, current: "mine", want: "WORK_TOKEN=w\nPANE_AUTH=a\n"},
		"a switched remote entry uses its explicit token": {env: map[string]string{"KATA_HOME": home}, current: "work", want: ""},
	} {
		t.Run(name, func(t *testing.T) {
			routeEnv(t, tc.env)
			t.Setenv("PANE_AUTH", "a")
			t.Setenv("WORK_TOKEN", "w")
			g, _ := agentGateway(t)
			g.current = tc.current
			route, err := g.CurrentAgentRoute()
			if err != nil || route.Creds != tc.want {
				t.Errorf("Creds %q, %v; want %q", route.Creds, err, tc.want)
			}
		})
	}
}

func TestAgentRouteStorageEnvironment(t *testing.T) {
	local := catalogHome(t, "[[daemon]]\nname = \"mine\"\nlocal = true\n[[daemon]]\nname = \"profile\"\nlocal = true\nhome = \"/profiles/p\"\ninstance_uid = \"01HZZZZZZZZZZZZZZZZZZZZZZZ\"\n")
	for name, tc := range map[string]struct {
		route AgentRoute
		set   []string
	}{
		"home only":    {AgentRoute{Home: local, DB: "/p.db", Schema: "s", DSNFile: "replaced"}, []string{"KATA_HOME=" + local, "KATA_DB=/p.db", "KATA_POSTGRES_SCHEMA=s", "KATA_DSN=postgres://u:pw@h/db"}},
		"plain local":  {AgentRoute{Home: local, Daemon: "mine", DB: "/p.db"}, []string{"KATA_HOME=" + local, "KATA_DB=/p.db"}},
		"profile home": {AgentRoute{Home: local, Daemon: "profile", DB: "/p.db", Schema: "s"}, []string{"KATA_HOME=" + profileHome}},
		"server route": {AgentRoute{Home: local, Server: "https://s", DB: "/p.db", Schema: "s"}, []string{"KATA_HOME=" + local, "KATA_SERVER=https://s"}},
	} {
		t.Run(name, func(t *testing.T) {
			checkout(t, "")
			if tc.route.DSNFile != "" {
				tc.route.DSNFile = tokenFile(t, "postgres://u:pw@h/db\n")
			}
			set, unset, err := tc.route.Env("")
			if err != nil || !slices.Equal(set, tc.set) || !slices.Contains(unset, "KATA_DSN") || !slices.Contains(unset, "KATA_DB") || !slices.Contains(unset, "KATA_POSTGRES_SCHEMA") {
				t.Errorf("set %q, unset %q, err %v; want %q and the storage variables unset", set, unset, err, tc.set)
			}
			if tc.route.DSNFile != "" {
				if _, err := os.Stat(tc.route.DSNFile); err != nil {
					t.Errorf("the DSN file a reopened chat reads again was removed: %v", err)
				}
			}
		})
	}
}

func TestCredentialNamesAcceptKataTokenVariablesButNotTheOnesTheRouteOwns(t *testing.T) {
	for name, want := range map[string]bool{
		"KATA_WORK_TOKEN": true, "KATA_SPOKE_TOKEN": true, "WORK_TOKEN": true,
		"KATA_SERVER": false, "kata_home": false, "KATA_AUTH_TOKEN": false, "KATA_REF": false, "KATA_DSN": false, "": false, "A-B": false, "1X": false,
	} {
		if got := credentialName(name); got != want {
			t.Errorf("credentialName(%q) = %v, want %v", name, got, want)
		}
	}
	home := catalogHome(t, "[[daemon]]\nname = \"w\"\nurl = \"https://w.example\"\ntoken_env = \"KATA_WORK_TOKEN\"\n[[daemon]]\nname = \"mine\"\nlocal = true\n")
	t.Setenv("KATA_WORK_TOKEN", "kw")
	if got := paneCredentialEnv(home, true); got != "KATA_WORK_TOKEN=kw\n" {
		t.Errorf("env = %q", got)
	}
	set, _, err := (AgentRoute{Home: home, EnvFile: tokenFile(t, "KATA_WORK_TOKEN=kw\n")}).Env("")
	if err != nil || !slices.Contains(set, "KATA_WORK_TOKEN=kw") {
		t.Errorf("set %q, err %v", set, err)
	}
}

func TestSwitchedProfileWithItsOwnHomeGetsNoneOfThePanesCredentialVariables(t *testing.T) {
	home := catalogHome(t, "[[daemon]]\nname = \"p\"\nlocal = true\nhome = \"/profiles/p\"\ninstance_uid = \"01HZZZZZZZZZZZZZZZZZZZZZZZ\"\n")
	checkout(t, "")
	envFile := tokenFile(t, "HUB_ADMIN_TOKEN=admin\n")
	set, _, err := (AgentRoute{Home: home, Daemon: "p", EnvFile: envFile}).Env("")
	if err != nil || !slices.Equal(set, []string{"KATA_HOME=" + profileHome}) {
		t.Errorf("set %q, err %v", set, err)
	}
	// A pin naming the profile keeps the Pane's home, and with it the Pane's variables.
	checkout(t, "version = 1\n[server]\ndaemon = \"p\"\n")
	set, _, err = (AgentRoute{Home: home, Daemon: "p", EnvFile: tokenFile(t, "HUB_ADMIN_TOKEN=admin\n")}).Env("")
	if err != nil || !slices.Contains(set, "HUB_ADMIN_TOKEN=admin") {
		t.Errorf("pinned: set %q, err %v", set, err)
	}
}

func TestStoppingClosesASplitATabAndAnOpenBackgroundAgentWhicheverPaneStartedIt(t *testing.T) {
	for name, entry := range map[string]model.AgentEntry{
		"split":                 {Block: "31", PaneBlock: "9"},
		"tab":                   {Block: "31", PaneBlock: "9", Placement: model.AgentTab},
		"open background":       {Block: "31", PaneBlock: "9", Background: true, Open: true},
		"hidden, other starter": {Block: "31", PaneBlock: "77", Background: true},
	} {
		g, dirs := agentGateway(t)
		prompt := writeAgentFile(t, filepath.Join(t.TempDir(), "p.md"), "go")
		entry.PromptFile = prompt
		file := seedAgent(t, dirs, entry)
		seedAgent(t, dirs, model.AgentEntry{Block: "32"})
		calls := ternScript(g, map[string]func() ([]byte, error){"close": ternOut(`{"block":31}`)})
		got := as[model.AgentStopped](t, run(t, g, model.StopAgent{Block: "31"}))
		if got.Err != nil || len(got.Agents) != 1 || got.Agents[0].Block != "32" || !reflect.DeepEqual(*calls, [][]string{{"close", "31", "--json"}}) {
			t.Errorf("%s: %+v, ran %q", name, got, *calls)
		}
		if stored, _ := ReadAgents(file); len(stored) != 1 || stored[0].Block != "32" {
			t.Errorf("%s: agents.json %+v", name, stored)
		}
		if _, err := os.Stat(prompt); !os.IsNotExist(err) {
			t.Errorf("%s: prompt file stays: %v", name, err)
		}
	}
}

func TestAFailedStopKeepsTheEntryAndThePrompt(t *testing.T) {
	g, dirs := agentGateway(t)
	prompt := writeAgentFile(t, filepath.Join(t.TempDir(), "p.md"), "go")
	file := seedAgent(t, dirs, model.AgentEntry{Block: "31", PromptFile: prompt})
	ternScript(g, map[string]func() ([]byte, error){"close": func() ([]byte, error) { return []byte("no block\n"), errors.New("exit status 1") }})
	got := as[model.AgentStopped](t, run(t, g, model.StopAgent{Block: "31"}))
	if got.Err == nil || got.Err.Error() != "exit status 1: no block" {
		t.Fatalf("%+v", got)
	}
	if stored, _ := ReadAgents(file); len(stored) != 1 {
		t.Errorf("agents.json %+v", stored)
	}
	if _, err := os.Stat(prompt); err != nil {
		t.Errorf("prompt file: %v", err)
	}
}

func TestStoppingAnAgentAnotherPaneAlreadyStoppedRunsNothingAndReturnsTheFreshList(t *testing.T) {
	g, dirs := agentGateway(t)
	seedAgent(t, dirs, model.AgentEntry{Block: "32"})
	calls := ternScript(g, map[string]func() ([]byte, error){"close": ternOut(`{"block":31}`)})
	got := as[model.AgentStopped](t, run(t, g, model.StopAgent{Block: "31"}))
	if got.Err != nil || got.Block != "31" || len(got.Agents) != 1 || got.Agents[0].Block != "32" || len(*calls) != 0 {
		t.Fatalf("%+v, ran %q", got, *calls)
	}
}

func TestStoppingWhenAgentsJSONCannotBeReadRunsNothing(t *testing.T) {
	g, dirs := agentGateway(t)
	file := seedAgent(t, dirs, model.AgentEntry{Block: "31"})
	if err := os.WriteFile(file, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := ternScript(g, map[string]func() ([]byte, error){"close": ternOut(`{"block":31}`)})
	if got := as[model.AgentStopped](t, run(t, g, model.StopAgent{Block: "31"})); got.Err == nil || len(*calls) != 0 {
		t.Fatalf("%+v, ran %q", got, *calls)
	}
}

// Escape, not ctrl+c, ends a working omp turn: omp keeps a turn running on ctrl+c.
func TestInterruptingTypesEscapeIntoTheAgentsBlock(t *testing.T) {
	g, _ := agentGateway(t)
	var ran []string
	g.runTern = func(_ context.Context, args []string) ([]byte, error) { ran = args; return nil, nil }
	if got := as[model.AgentInterrupted](t, run(t, g, model.InterruptAgent{Block: "144115188075855871"})); got.Err != nil ||
		!slices.Equal(ran, []string{"send", "144115188075855871", "keys", "escape", "--json"}) {
		t.Fatalf("ran %q: %+v", ran, got)
	}
	g.runTern = func(context.Context, []string) ([]byte, error) {
		return []byte("tern: no such block\n"), errors.New("exit status 1")
	}
	if got := as[model.AgentInterrupted](t, run(t, g, model.InterruptAgent{Block: "1"})); got.Err == nil || got.Err.Error() != "exit status 1: tern: no such block" {
		t.Fatalf("a failed send: %+v", got)
	}
}

func TestRunningAgentsAreTheMappedOnesTheSavedRelayHasNotShownExited(t *testing.T) {
	g, dirs := agentGateway(t)
	if got, err := g.ReadRunningAgents(); err != nil || got != nil {
		t.Fatalf("nothing mapped: %v, %v", got, err)
	}
	putAgents(t, filepath.Join(dirs.State, AgentsFile),
		model.AgentEntry{Block: "1", IssueRef: "demo#aa11", Address: "dana/omp-1"}, model.AgentEntry{Block: "2", IssueRef: "demo#bb22", Address: "dana/omp-2"},
		model.AgentEntry{Block: "3", IssueRef: "demo#cc33", Address: "dana/omp-3"})
	if got, err := g.ReadRunningAgents(); err != nil || len(got) != 3 || got[0].State != "" {
		t.Fatalf("no relay saved yet: %v, %v", got, err)
	}
	states := []model.AgentState{{Block: "1", State: model.AgentWaitingInput}, {Block: "2", State: model.AgentExited}, {Block: "9", State: model.AgentIdle}}
	if saved := as[model.AgentStatesSaved](t, run(t, g, model.SaveAgentStates{States: states})); saved.Err != nil {
		t.Fatal(saved.Err)
	}
	got, err := g.ReadRunningAgents()
	if err != nil || len(got) != 2 || got[0].Block != "1" || got[0].State != model.AgentWaitingInput || got[1].Block != "3" || got[1].State != "" {
		t.Fatalf("running %+v, %v, want block 1 waiting and block 3 with no state", got, err)
	}
	if all, err := g.ReadAllAgents(); err != nil || len(all) != 3 || all[1].Block != "2" || all[1].State != model.AgentExited {
		t.Fatalf("all %+v, %v, want the exited block 2 kept, with its state", all, err)
	}
	// A later relay replaces the blocks it lists and keeps the other mapped blocks another Pane's relay saved.
	if saved := as[model.AgentStatesSaved](t, run(t, g, model.SaveAgentStates{States: []model.AgentState{{Block: "1", State: model.AgentExited}}})); saved.Err != nil {
		t.Fatal(saved.Err)
	}
	if got, err := g.ReadRunningAgents(); err != nil || len(got) != 1 || got[0].Block != "3" {
		t.Fatalf("running %+v, %v, want block 3 only", got, err)
	}
	if saved := as[model.AgentStatesSaved](t, run(t, g, model.SaveAgentStates{States: []model.AgentState{{Block: "3", State: model.AgentIdle}}})); saved.Err != nil {
		t.Fatal(saved.Err)
	}
	if got, err := g.ReadRunningAgents(); err != nil || len(got) != 1 || got[0].Block != "3" || got[0].State != model.AgentIdle {
		t.Fatalf("a relay listing only block 3 erased another Pane's saved states: %+v, %v", got, err)
	}
	raw, _ := os.ReadFile(filepath.Join(dirs.State, AgentStatesFile))
	if !strings.Contains(string(raw), `"block": "2"`) {
		t.Fatalf("block 2's saved state was erased: %s", raw)
	}
}

// hasFlag reports whether args hold flag, as a word of its own or as flag=value.
func hasFlag(args []string, flag string) bool {
	return slices.ContainsFunc(args, func(a string) bool { return a == flag || strings.HasPrefix(a, flag+"=") })
}

// A Project named like a flag (kata allows "--odd") puts "--" at the start of the ref; the wrapper takes a separate value that starts
// with "--" for a missing one, so every value flag is written as --flag=value.
func TestAgentCommandLineWritesValueFlagsAsOneWord(t *testing.T) {
	m := AgentMessaging{AddressPrefix: "--odd/omp", MessageFrom: []string{"--eve"}, Coordinator: "--odd/omp-7"}
	got := AgentCommandLine("--me", "--odd#12", m, AgentRoute{}, []string{"omp"}, "/p.md")
	want := []string{"tern-kata", "agent", "--as=--me", "--address-prefix=--odd/omp", "--message-from=--eve", "--coordinator=--odd/omp-7", "--ref=--odd#12", "--", "omp", "@/p.md"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A worktree agent merges its own branch and never pushes, so its prompt has no open-PR lines.
func TestAWorktreeAgentsPromptHasNoOpenPRLines(t *testing.T) {
	plainRoute(t)
	g, _ := agentGateway(t)
	g.locate = newLocator(startKata(t, "0.25.0").target()).locate
	t.Cleanup(g.Close)
	repo := worktreeRepo(t)
	ternScript(g, splitReplies())
	got := as[model.AgentStarted](t, run(t, g, worktreeStart(repo)))
	if got.Err != nil || got.Entry.Worktree == "" {
		t.Fatalf("start: %+v", got)
	}
	text, err := os.ReadFile(got.Entry.PromptFile)
	wt := &worktree.Result{Backend: worktree.BackendGit, Path: got.Entry.Worktree, Branch: got.Entry.Branch, Upstream: "main", Checkout: repo}
	if err != nil || string(text) != AgentPrompt("demo#ab12", "Fix it", "dana", nil, model.TeamRole{}, wt) {
		t.Fatalf("prompt %q, %v", text, err)
	}
	prompt := string(text)
	if !strings.Contains(prompt, "# Your worktree") || !strings.Contains(prompt, "Never push.") || strings.Contains(prompt, "work.pr_url") || strings.Contains(prompt, "needs-review") {
		t.Errorf("a worktree agent's prompt:\n%s", prompt)
	}
}

// locateCalls stubs locate with an answer and counts its calls and the environment of the last.
func locateCalls(t *testing.T, network, address string) (calls *int, lastEnv *[]string) {
	t.Helper()
	calls, lastEnv = new(int), new([]string)
	stubLocate(t, "", "", nil)
	locateDaemon = func(_ context.Context, env []string, _ string) (string, string, error) {
		*calls++
		*lastEnv = env
		return network, address, nil
	}
	return calls, lastEnv
}

const pinnedElsewhere = "version = 1\n[server]\ndaemon = \"other\"\n"

func TestPreflightRoutesAPinRefusedLocalEntryWithNoHomeBySocketAndRecordsIt(t *testing.T) {
	local := catalogHome(t, "[[daemon]]\nname = \"mine\"\nlocal = true\n")
	t.Setenv("KATA_DB", "/ambient.db")
	checkout(t, pinnedElsewhere)
	calls, env := locateCalls(t, "unix", "unix:///tmp/x.sock")
	route := AgentRoute{Home: local, Daemon: "mine", DB: "/pane.db", AuthFile: "/run/t"}
	got, err := route.Preflight(context.Background(), "")
	if err != nil || got.Socket != "unix:///tmp/x.sock" || *calls != 1 {
		t.Fatalf("route %+v, err %v, calls %d", got, err, *calls)
	}
	if !slices.Contains(*env, "KATA_HOME="+local) || !slices.Contains(*env, "KATA_DB=/pane.db") || slices.Contains(*env, "KATA_DB=/ambient.db") {
		t.Errorf("locate env %q: want the Pane's home and the route's storage, not the block's", *env)
	}
	// The wrapper uses the recorded address and never asks kata.
	set, _, err := got.Env("")
	want := []string{"KATA_HOME=" + local, "KATA_SERVER=unix:///tmp/x.sock", "KATA_AUTH_TOKEN_FILE=/run/t"}
	if err != nil || !slices.Equal(set, want) || *calls != 1 {
		t.Errorf("set %q, err %v, calls %d; want %q and no second locate", set, err, *calls, want)
	}
	if args := got.Args(); !slices.Contains(args, "--socket") {
		t.Errorf("args %q do not carry the socket", args)
	}
}

func TestPreflightKeepsTheHomeRouteWhenNothingRefusesIt(t *testing.T) {
	local := catalogHome(t, "[[daemon]]\nname = \"mine\"\nlocal = true\n")
	checkout(t, "")
	calls, _ := locateCalls(t, "unix", "unix:///tmp/x.sock")
	route := AgentRoute{Home: local, Daemon: "mine", DB: "/pane.db"}
	got, err := route.Preflight(context.Background(), "")
	if err != nil || got.Socket != "" || *calls != 0 {
		t.Fatalf("route %+v, err %v, locate calls %d", got, err, *calls)
	}
	set, _, err := got.Env("")
	if want := []string{"KATA_HOME=" + local, "KATA_DB=/pane.db"}; err != nil || !slices.Equal(set, want) {
		t.Errorf("set %q, err %v; want %q", set, err, want)
	}
}

func TestPreflightKeepsThePinRefusalForAnEntryWithItsOwnHomeOrWhenLocateFindsNoSocket(t *testing.T) {
	own := t.TempDir()
	local := catalogHome(t, "[[daemon]]\nname = \"mine\"\nlocal = true\n[[daemon]]\nname = \"prof\"\nlocal = true\nhome = \""+filepath.ToSlash(own)+"\"\ninstance_uid = \"01HZZZZZZZZZZZZZZZZZZZZZZZ\"\n")
	checkout(t, pinnedElsewhere)
	calls, _ := locateCalls(t, "unix", "unix:///tmp/x.sock")
	if _, err := (AgentRoute{Home: local, Daemon: "prof"}).Preflight(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "the pin would win") || *calls != 0 {
		t.Errorf("own home: err %v, locate calls %d; want today's refusal and no locate", err, *calls)
	}
	calls, _ = locateCalls(t, "tcp", "127.0.0.1:1")
	_, err := (AgentRoute{Home: local, Daemon: "mine"}).Preflight(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "the pin would win") || !strings.Contains(err.Error(), "found no Unix socket") || !strings.Contains(err.Error(), "reported tcp 127.0.0.1:1, not a Unix socket") || *calls != 1 {
		t.Errorf("tcp answer: err %v, calls %d", err, *calls)
	}
	// The wrapper, given no recorded socket, refuses as before and never runs kata.
	if _, _, err := (AgentRoute{Home: local, Daemon: "mine"}).Env(""); err == nil || *calls != 1 {
		t.Errorf("wrapper: err %v, calls %d", err, *calls)
	}
}

func TestLocateFailureNamesTheFirstLineOfKatasStderr(t *testing.T) {
	err := locateFailure(&exec.ExitError{Stderr: []byte("daemon \"mine\" is stopped\nrecover it with kata daemon recover\n")})
	if err == nil || !strings.Contains(err.Error(), `daemon "mine" is stopped`) || strings.Contains(err.Error(), "recover it") {
		t.Errorf("err = %v", err)
	}
	long := locateFailure(&exec.ExitError{Stderr: []byte(strings.Repeat("x", 500))})
	if len(long.Error()) > 300 {
		t.Errorf("an unbounded stderr line: %d bytes", len(long.Error()))
	}
}

func TestACrunchLeadStartsInTheCheckoutWithItsConfigAndRun(t *testing.T) {
	plainRoute(t)
	g, dirs := agentGateway(t)
	repo := worktreeRepo(t)
	calls := ternScript(g, splitReplies())
	cmd := worktreeStart(repo)
	cmd.Lead = &model.CrunchLead{RunUID: "R1"}
	got := as[model.AgentStarted](t, run(t, g, cmd))
	if got.Err != nil || got.Entry.Worktree != "" || worktreesOf(t, repo) != 1 {
		t.Fatalf("start: %+v", got)
	}
	config := filepath.Join(dirs.State, OmpExtensionFolder, "crunch-lead.yml")
	if text, err := os.ReadFile(config); err != nil || string(text) != "ask:\n  timeout: 600\nfeatures:\n  yieldToAsk: \"off\"\n" {
		t.Errorf("config %q, %v", text, err)
	}
	line := (*calls)[0]
	at := slices.Index(line, "--config")
	if at < 0 || line[at+1] != config || !slices.Contains(line, "--crunch=R1") || slices.Index(line, "--crunch=R1") > slices.Index(line, "omp") || at < slices.Index(line, "omp") {
		t.Errorf("tern ran %q", line)
	}
	if !slices.Contains(line, repo) {
		t.Errorf("not started in the checkout: %q", line)
	}
}

func TestACrunchLeadMustBeAProgramTernKataKnows(t *testing.T) {
	plainRoute(t)
	g, dirs := agentGateway(t)
	repo := worktreeRepo(t)
	if err := os.WriteFile(filepath.Join(dirs.Config, AgentConfigFile), []byte("command = [\"aider\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := ternScript(g, splitReplies())
	cmd := worktreeStart(repo)
	cmd.Lead = &model.CrunchLead{RunUID: "R1"}
	got := as[model.AgentStarted](t, run(t, g, cmd))
	if got.Err == nil || !strings.Contains(got.Err.Error(), "Crunch needs omp") || len(*calls) != 0 || worktreesOf(t, repo) != 1 {
		t.Errorf("start: %+v, tern ran %q", got, *calls)
	}
}

// A lead that lacks something is not refused for it, except pi without agents to work the Issues.
func TestCrunchRefusalFollowsTheProgramsAbilities(t *testing.T) {
	for _, c := range []struct {
		command string
		flags   model.CrunchFlags
		want    string
	}{
		{"omp", model.CrunchFlags{}, ""},
		{"claude", model.CrunchFlags{Verify: true}, ""},
		{"pi", model.CrunchFlags{FullAgents: true}, ""},
		{"pi", model.CrunchFlags{}, "--full-agents"},
		{"pi", model.CrunchFlags{FullAgents: true, Verify: true}, "--verify"},
		{"aider", model.CrunchFlags{FullAgents: true}, "Crunch needs omp"},
	} {
		got := crunchRefusal(AgentSettings{Command: []string{c.command}, Name: "a"}, "demo", "me", c.flags)
		if c.want == "" && got != "" || c.want != "" && !strings.Contains(got, c.want) {
			t.Errorf("%s %+v: %q, want %q", c.command, c.flags, got, c.want)
		}
	}
}

func TestAgentCommandLineNamesTheCrunchRunWithoutAnAddress(t *testing.T) {
	line := AgentCommandLine("me", "demo#ab12", AgentMessaging{CrunchRun: "R1"}, AgentRoute{}, []string{"omp"}, "/p.md")
	if !slices.Contains(line, "--crunch=R1") {
		t.Errorf("line %q", line)
	}
	if plain := AgentCommandLine("me", "demo#ab12", AgentMessaging{}, AgentRoute{}, []string{"omp"}, "/p.md"); slices.ContainsFunc(plain, func(w string) bool { return strings.HasPrefix(w, "--crunch") }) {
		t.Errorf("a plain agent's line %q", plain)
	}
}
