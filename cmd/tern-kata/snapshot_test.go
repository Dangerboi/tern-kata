package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

// snapshot runs `tern-kata snapshot --json folders...` as main does, against the fixture's daemon.
func (f subcommandFixture) snapshot(t *testing.T, folders ...string) (string, error) {
	t.Helper()
	return readSnapshot(t, f.locate, folders...)
}

func readSnapshot(t *testing.T, locate data.Locator, args ...string) (string, error) {
	t.Helper()
	plan, err := PlanLaunch(append([]string{"snapshot", "--json"}, args...), func(string) (string, bool) { return "", false }, "test")
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	err = runSubcommand(context.Background(), plan, data.NewGateway(locate).WithHost(testHost), &out)
	return out.String(), err
}

func decodeSnapshot(t *testing.T, out string) model.FolderSnapshot {
	t.Helper()
	var snap model.FolderSnapshot
	if err := json.Unmarshal([]byte(out), &snap); err != nil {
		t.Fatalf("not a snapshot: %v\n%s", err, out)
	}
	return snap
}

// bound makes a folder bound to the Project name by a .kata.toml, as `kata init` would write it.
func bound(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	toml := fmt.Sprintf("version = 1\n\n[project]\nname = %q\n", name)
	if err := os.WriteFile(filepath.Join(dir, ".kata.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSnapshotListsABoundFoldersReadyIssuesByPriorityAndAnUnboundFolderAsUnbound(t *testing.T) {
	f := newSubcommandFixture(t)
	f.issue(t, model.CreateIssueCmd{Title: "Low", Priority: new(int64(3))})
	f.issue(t, model.CreateIssueCmd{Title: "Urgent", Priority: new(int64(0))})
	f.issue(t, model.CreateIssueCmd{Title: "Plain"})
	unbound := t.TempDir()

	out, err := f.snapshot(t, f.repo, unbound)
	if err != nil {
		t.Fatal(err)
	}
	snap := decodeSnapshot(t, out)

	if len(snap.Folders) != 2 {
		t.Fatalf("folders: %+v", snap.Folders)
	}
	if got := snap.Folders[0]; got.Folder != f.repo || got.Project != "demo" || got.Unbound {
		t.Fatalf("bound folder: %+v", got)
	}
	if got := snap.Folders[1]; got.Folder != unbound || got.Project != "" || !got.Unbound {
		t.Fatalf("unbound folder: %+v", got)
	}
	if len(snap.Projects) != 1 || snap.Projects[0].Project != "demo" || !snap.Projects[0].OnDaemon {
		t.Fatalf("projects: %+v", snap.Projects)
	}
	ready := snap.Projects[0].Ready
	var titles []string
	for _, issue := range ready {
		titles = append(titles, issue.Title)
	}
	// The fixture's own Issue ("Screenshot") has no priority, so it sorts with Plain, after the prioritized ones.
	if want := "Urgent,Low"; !strings.HasPrefix(strings.Join(titles, ","), want) {
		t.Fatalf("ready order %v, want %s first", titles, want)
	}
	if snap.Projects[0].ReadyTotal != 4 || len(ready) != 4 {
		t.Fatalf("total %d, listed %d, want 4", snap.Projects[0].ReadyTotal, len(ready))
	}
	if ready[0].ShortID == "" || ready[0].Priority == nil || *ready[0].Priority != 0 {
		t.Fatalf("first row: %+v", ready[0])
	}
	if ready[3].Priority != nil {
		t.Fatalf("an Issue with no priority carries none: %+v", ready[3])
	}
}

func TestSnapshotKeysAreGoFieldNames(t *testing.T) {
	f := newSubcommandFixture(t)
	out, err := f.snapshot(t, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"Folders"`, `"Folder"`, `"Project"`, `"Unbound"`, `"Projects"`, `"OnDaemon"`, `"ReadyTotal"`, `"Ready"`, `"ShortID"`, `"Title"`, `"Priority"`} {
		if !strings.Contains(out, key) {
			t.Errorf("no %s in %s", key, out)
		}
	}
}

func TestSnapshotCutsTheListAtTwentyAndCountsEveryReadyIssue(t *testing.T) {
	f := newSubcommandFixture(t)
	for i := range 24 {
		f.issue(t, model.CreateIssueCmd{Title: fmt.Sprintf("Issue %02d", i)})
	}
	out, err := f.snapshot(t, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	project := decodeSnapshot(t, out).Projects[0]
	if len(project.Ready) != model.SnapshotReadyCap || project.ReadyTotal != 25 {
		t.Fatalf("listed %d of %d, want %d of 25", len(project.Ready), project.ReadyTotal, model.SnapshotReadyCap)
	}
}

func TestSnapshotLeavesAClosedIssueOut(t *testing.T) {
	f := newSubcommandFixture(t)
	gateway := data.NewGateway(f.locate).WithHost(testHost)
	defer gateway.Close()
	closed := send(t, gateway, model.CloseIssueCmd{Workspace: f.repo, UID: f.uid, ProjectID: f.projectID, Actor: "tester", Quick: true, Reason: model.ReasonDone, Key: "close-1"}).(model.CloseResultMsg)
	if closed.Err != nil {
		t.Fatal(closed.Err)
	}
	out, err := f.snapshot(t, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	project := decodeSnapshot(t, out).Projects[0]
	if project.ReadyTotal != 0 || len(project.Ready) != 0 {
		t.Fatalf("a closed Issue is not ready: %+v", project)
	}
}

func TestSnapshotListsAProjectOnceForFoldersBoundToIt(t *testing.T) {
	f := newSubcommandFixture(t)
	second := bound(t, "demo")
	out, err := f.snapshot(t, f.repo, second)
	if err != nil {
		t.Fatal(err)
	}
	snap := decodeSnapshot(t, out)
	if len(snap.Folders) != 2 || len(snap.Projects) != 1 {
		t.Fatalf("folders %d, projects %d, want 2 and 1", len(snap.Folders), len(snap.Projects))
	}
}

func TestSnapshotSaysAProjectTheDaemonLacksIsNotOnIt(t *testing.T) {
	f := newSubcommandFixture(t)
	ghost := bound(t, "ghost")
	out, err := f.snapshot(t, ghost)
	if err != nil {
		t.Fatal(err)
	}
	snap := decodeSnapshot(t, out)
	if len(snap.Projects) != 1 || snap.Projects[0].Project != "ghost" || snap.Projects[0].OnDaemon || len(snap.Projects[0].Ready) != 0 {
		t.Fatalf("projects: %+v", snap.Projects)
	}
	if snap.Folders[0].Project != "ghost" || snap.Folders[0].Unbound {
		t.Fatalf("the folder is still bound to it: %+v", snap.Folders[0])
	}
}

func TestSnapshotReportsAnUnreadableBindingOnItsFolderAndStillReadsTheRest(t *testing.T) {
	f := newSubcommandFixture(t)
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, ".kata.toml"), []byte("version = 9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := f.snapshot(t, broken, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	snap := decodeSnapshot(t, out)
	if snap.Folders[0].Err == "" || snap.Folders[0].Unbound || snap.Folders[0].Project != "" {
		t.Fatalf("broken folder: %+v", snap.Folders[0])
	}
	if snap.Folders[1].Project != "demo" || len(snap.Projects) != 1 {
		t.Fatalf("good folder: %+v / %+v", snap.Folders[1], snap.Projects)
	}
}

func TestSnapshotWithNoFolderReadsTheWorkingDirectory(t *testing.T) {
	f := newSubcommandFixture(t)
	out, err := f.snapshot(t)
	if err != nil {
		t.Fatal(err)
	}
	snap := decodeSnapshot(t, out)
	if len(snap.Folders) != 1 || snap.Folders[0].Project != "demo" {
		t.Fatalf("folders: %+v", snap.Folders)
	}
}

func TestSnapshotFailsWithTheDaemonsErrorWhenItCannotBeReached(t *testing.T) {
	f := newSubcommandFixture(t)
	down := func(context.Context, string) (data.Target, error) {
		return data.Target{}, errors.New("kata daemon is down")
	}
	out, err := readSnapshot(t, down, f.repo)
	var failed subcommandError
	if !errors.As(err, &failed) || !strings.Contains(err.Error(), "kata daemon is down") {
		t.Fatalf("err %v", err)
	}
	if out != "" {
		t.Fatalf("a failed read prints nothing, got %q", out)
	}
}

func TestSnapshotOfOnlyUnboundFoldersNeverAsksTheDaemon(t *testing.T) {
	down := func(context.Context, string) (data.Target, error) {
		return data.Target{}, errors.New("kata daemon is down")
	}
	out, err := readSnapshot(t, down, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	snap := decodeSnapshot(t, out)
	if len(snap.Folders) != 1 || !snap.Folders[0].Unbound || len(snap.Projects) != 0 {
		t.Fatalf("snapshot: %+v", snap)
	}
}

func TestSnapshotRequiresJSON(t *testing.T) {
	if _, err := PlanLaunch([]string{"snapshot", "/tmp"}, func(string) (string, bool) { return "", false }, "test"); err == nil || !strings.Contains(err.Error(), "usage: tern-kata snapshot --json") {
		t.Fatalf("err %v", err)
	}
	if _, err := PlanLaunch([]string{"views", "--json"}, func(string) (string, bool) { return "", false }, "test"); err == nil {
		t.Fatal("--json still belongs to views show only")
	}
}

// seedAgents writes agents.json in the state folder the test's environment names, as the Pane that started the agents would.
func seedAgents(t *testing.T, entries ...model.AgentEntry) {
	t.Helper()
	dirs, err := worker.DefaultDirs()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := data.UpdateAgents(filepath.Join(dirs.State, data.AgentsFile), func([]model.AgentEntry) []model.AgentEntry { return entries }); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotListsTheRunningAgentsWithTheirPromptFilesAndIssueRefs(t *testing.T) {
	f := newSubcommandFixture(t)
	seedAgents(t,
		model.AgentEntry{IssueRef: "demo#aa11", Block: "1", PromptFile: "/state/agent-prompts/prompt-1-abc.md"},
		model.AgentEntry{IssueRef: "demo#bb22", Block: "2", PromptFile: ""},
		model.AgentEntry{IssueRef: "demo#cc33", Block: "3", PromptFile: "/state/agent-prompts/prompt-3-def.md"},
	)
	out, err := f.snapshot(t, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	agents := decodeSnapshot(t, out).Agents
	want := []model.SnapshotAgent{
		{PromptFile: "/state/agent-prompts/prompt-1-abc.md", IssueRef: "demo#aa11", Block: "1"},
		{PromptFile: "/state/agent-prompts/prompt-3-def.md", IssueRef: "demo#cc33", Block: "3"},
	}
	if len(agents) != len(want) || agents[0] != want[0] || agents[1] != want[1] {
		t.Fatalf("agents %+v, want %+v (an agent with no prompt file is left out)", agents, want)
	}
}

func TestSnapshotListsAgentsEvenWhenNoFolderNeedsTheDaemon(t *testing.T) {
	f := newSubcommandFixture(t)
	seedAgents(t, model.AgentEntry{IssueRef: "demo#aa11", Block: "1", PromptFile: "/s/agent-prompts/prompt-9.md"})
	out, err := f.snapshot(t, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if agents := decodeSnapshot(t, out).Agents; len(agents) != 1 || agents[0].IssueRef != "demo#aa11" {
		t.Fatalf("agents %+v", agents)
	}
}

func TestSnapshotWithNoAgentsFileHasNoAgents(t *testing.T) {
	f := newSubcommandFixture(t)
	out, err := f.snapshot(t, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if agents := decodeSnapshot(t, out).Agents; len(agents) != 0 {
		t.Fatalf("agents %+v", agents)
	}
}
