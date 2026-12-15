package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func agentOn(ref, block string) model.IssueAgent {
	_, short, _ := strings.Cut(ref, "#")
	return model.IssueAgent{AgentEntry: model.AgentEntry{IssueUID: "uid-" + ref + short, IssueRef: ref, Block: block, Teammate: "omp"}, State: model.AgentWorking}
}

func brokenWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".kata.toml"), []byte("version = 1\n[project\nname ="), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func blocks(agents []model.IssueAgent) string {
	var out []string
	for _, a := range agents {
		out = append(out, a.Block)
	}
	return strings.Join(out, ",")
}

// With the daemon down a short id alone is matched by the names the entries carry: the Binding only chooses among matches that
// span several Projects.
func TestABareShortIdUsesTheBindingOnlyToChooseAmongProjects(t *testing.T) {
	down := downSender().send
	demo, other, old := agentOn("demo#aa11", "1"), agentOn("other#aa11", "2"), agentOn("old#aa11", "3")
	// one Project among the matches: accepted, whatever the Binding says (a renamed Project, an identity that gave another name)
	for _, ws := range []string{boundWorkspace(t, "renamed"), boundWorkspace(t, "demo"), "/unbound", brokenWorkspace(t)} {
		got, err := onIssueRef(ws, []model.IssueAgent{other}, "aa11", down)
		if err != nil || blocks(got) != "2" {
			t.Errorf("one Project, workspace %s: %q, %v, want its agent", ws, blocks(got), err)
		}
	}
	// several Projects: the Binding picks one
	got, err := onIssueRef(boundWorkspace(t, "demo"), []model.IssueAgent{demo, other}, "aa11", down)
	if err != nil || blocks(got) != "1" {
		t.Errorf("several Projects, bound to one: %q, %v, want the bound Project's agent", blocks(got), err)
	}
	// several Projects and a Binding that picks none of them: refused, naming them
	for name, ws := range map[string]string{"a renamed Project": boundWorkspace(t, "renamed"), "no Binding": "/unbound"} {
		got, err := onIssueRef(ws, []model.IssueAgent{demo, other, old}, "aa11", down)
		if err == nil || got != nil || !strings.Contains(err.Error(), "<project>#aa11") || !strings.Contains(err.Error(), "demo, old, other") {
			t.Errorf("%s: %q, %v, want the ask for <project>#aa11 naming the Projects", name, blocks(got), err)
		}
	}
	// a .kata.toml that cannot be read is said to be unreadable, with its file
	_, err = onIssueRef(brokenWorkspace(t), []model.IssueAgent{demo, other}, "aa11", down)
	if err == nil || !strings.Contains(err.Error(), ".kata.toml") || strings.Contains(err.Error(), "bound to none") {
		t.Errorf("unreadable Binding: %v, want an error naming .kata.toml", err)
	}
	// the uid of an Issue, and a ref that names its Project, never read the Binding
	if got, err := onIssueRef(brokenWorkspace(t), []model.IssueAgent{demo, other}, "other#aa11", down); err != nil || blocks(got) != "2" {
		t.Errorf("a qualified ref: %q, %v", blocks(got), err)
	}
	if got, err := onIssueRef(brokenWorkspace(t), []model.IssueAgent{demo, other}, other.IssueUID, down); err != nil || blocks(got) != "2" {
		t.Errorf("a uid: %q, %v", blocks(got), err)
	}
}

// message and teamOnRef read the same rule as onIssueRef.
func TestMessageAndTeamReadTheBindingLikeStopAndAgents(t *testing.T) {
	down := downSender().send
	demo, other := agentOn("demo#aa11", "1"), agentOn("other#aa11", "2")
	if got, err := onIssueRef(boundWorkspace(t, "renamed"), []model.IssueAgent{other}, "aa11", down); err != nil || blocks(got) != "2" {
		t.Errorf("message, one Project: %q, %v", blocks(got), err)
	}
	if _, err := onIssueRef(boundWorkspace(t, "renamed"), []model.IssueAgent{demo, other}, "aa11", down); err == nil || !strings.Contains(err.Error(), "<project>#aa11") {
		t.Errorf("message, renamed Project: %v, want the ask", err)
	}
	if _, err := onIssueRef(brokenWorkspace(t), []model.IssueAgent{demo, other}, "aa11", down); err == nil || !strings.Contains(err.Error(), ".kata.toml") {
		t.Errorf("message, unreadable Binding: %v", err)
	}
	team := func(ref, uid string) model.Team {
		return model.Team{ParentRef: ref, ParentUID: "uid-" + ref, DaemonUID: uid}
	}
	// the team found on another daemon is chosen as the local ones are: the Binding picks among the Projects
	away := []model.Team{team("other#aa11", "d-away"), team("demo#aa11", "d-away")}
	got, found, err := teamOnRef(away, "aa11", "d-here", boundWorkspace(t, "demo"), down)
	if err != nil || !found || got.ParentRef != "demo#aa11" {
		t.Errorf("elsewhere, bound to demo: %q, %v, %v, want demo#aa11", got.ParentRef, found, err)
	}
	if _, _, err := teamOnRef(away, "aa11", "d-here", boundWorkspace(t, "renamed"), down); err == nil || !strings.Contains(err.Error(), "<project>#aa11") {
		t.Errorf("elsewhere, renamed Project: %v, want the ask", err)
	}
	if _, _, err := teamOnRef(away, "aa11", "d-here", brokenWorkspace(t), down); err == nil || !strings.Contains(err.Error(), ".kata.toml") {
		t.Errorf("elsewhere, unreadable Binding: %v", err)
	}
	// a team of this daemon and one of another Project on another daemon: the Binding picks this daemon's
	mixed := []model.Team{team("other#aa11", "d-away"), team("demo#aa11", "d-here")}
	if got, found, err := teamOnRef(mixed, "aa11", "d-here", boundWorkspace(t, "demo"), down); err != nil || !found || got.ParentRef != "demo#aa11" {
		t.Errorf("mixed: %q, %v, %v", got.ParentRef, found, err)
	}
}
