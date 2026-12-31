package data

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

func TestARerunOfClaudeCodeContinuesItsSessionOnceThereIsOne(t *testing.T) {
	config := t.TempDir()
	environ := []string{"CLAUDE_CONFIG_DIR=" + config}
	start := []string{"claude", "--session-id", "11111111-2222-4333-8444-555555555555", "@/state/agent-prompts/prompt-1.md"}
	if got, rerunnable := RerunCommand(start, environ); !rerunnable || !slices.Equal(got, start) {
		t.Fatalf("with no transcript ran %q (rerunnable %v), want the start's command", got, rerunnable)
	}
	project := filepath.Join(config, "projects", "-work-demo")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "11111111-2222-4333-8444-555555555555.jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	want := []string{"claude", "--resume", "11111111-2222-4333-8444-555555555555"}
	if got, _ := RerunCommand(start, environ); !slices.Equal(got, want) {
		t.Fatalf("ran %q, want %q: the session continued and its task not sent again", got, want)
	}
}

func TestTheCardOfAClaudeCodeAgentSaysWhatItWaitsOn(t *testing.T) {
	state := t.TempDir()
	g := &Gateway{workerDirs: func() (worker.Dirs, error) { return worker.Dirs{Config: state, State: state}, nil }}
	ask := model.AgentSessionAsk{Block: "31", Program: program.Claude, SessionID: "s1"}
	if got := g.programFacts(t.Context(), ask); got.Note != claudeNotStarted {
		t.Fatalf("before the plugin wrote: %+v, want the note about a first-start dialog", got)
	}
	file := claudeStateFile(state, "s1")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(`{"question":"Tea or coffee?\n(Tea)","error":{"status":429,"message":"You've hit your limit"},"held":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := g.programFacts(t.Context(), ask)
	if got.Question != "Tea or coffee? (Tea)" || got.ProviderError != "You've hit your limit" || got.Note != "2 message(s) held until you type into its pane" {
		t.Fatalf("facts %+v", got)
	}
}
