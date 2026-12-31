package data

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
)

func codexPrompt(t *testing.T, state string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), AgentPromptsFolder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	prompt := filepath.Join(dir, "prompt-a1.md")
	if err := os.WriteFile(prompt+".codex", []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	return prompt
}

// The line Tern runs again after a restart continues the thread the first run recorded and does not send the task again.
func TestCodexResumesTheThreadItsStartRecordedOrStartsWithoutTheTask(t *testing.T) {
	if !program.Codex.Abilities().Has(program.Resume) {
		t.Skip("Codex is not resumed on this platform")
	}
	prompt := codexPrompt(t, `{}`)
	start := []string{"codex", "-m", "x", "--no-daemon", "@" + prompt}
	run := func(want []string, note string) {
		t.Helper()
		got, _, found := RerunCommand(start, nil)
		found()
		if !slices.Equal(got, want) || runNote(prompt) != note {
			t.Errorf("ran %q, note %q; want %q and %q", got, runNote(prompt), want, note)
		}
	}
	fresh := []string{"codex", "-m", "x", "--no-daemon"}
	run(start, "")
	run(fresh, runSessionLost)
	if err := os.WriteFile(prompt+".codex", []byte(`{"thread":"t1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run([]string{"codex", "resume", "t1", "-m", "x", "--no-daemon"}, "")
	if err := os.WriteFile(prompt+".codex", []byte(`{"thread":"t1","rollout":"/nowhere/rollout-1.jsonl"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run(fresh, runSessionLost)
}

// Codex keeps its commands' environment its own only without the shared background server.
func TestCodexStartsWithoutItsSharedServer(t *testing.T) {
	if !program.Codex.Abilities().Has(program.Messages) {
		t.Skip("Codex starts as configured on this platform")
	}
	launch, err := codexAdapter{}.prepareStart(t.Context(), programStart{})
	if err != nil || !slices.Equal(launch.args, []string{"--no-daemon"}) {
		t.Errorf("args %q, %v", launch.args, err)
	}
}

func TestTheCardOfACodexAgentSaysWhyMessagesWait(t *testing.T) {
	if !program.Codex.Abilities().Has(program.Messages) {
		t.Skip("Codex has no messages on this platform")
	}
	g := &Gateway{}
	rollout := filepath.Join(t.TempDir(), "rollout-1.jsonl")
	if err := os.WriteFile(rollout, []byte(`{"type":"event_msg","payload":{"type":"turn_aborted"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for state, want := range map[string]string{
		`{}`: codexNoThread,
		`{"thread":"t1","refused":"no such thing","outbox":[{"text":"x"}]}`: "1 message(s) wait: Codex refused one (no such thing)",
		`{"thread":"t1","rollout":"` + filepath.ToSlash(rollout) + `"}`:     codexInterrupted,
		`{"thread":"t1"}`:                   "",
		`{"thread":"t1","undeliverable":2}`: "2 message(s) could not be handed to Codex and were set aside",
	} {
		got := g.programFacts(t.Context(), model.AgentSessionAsk{Program: program.Codex, PromptFile: codexPrompt(t, state)})
		if got.Note != want {
			t.Errorf("%s: note %q, want %q", state, got.Note, want)
		}
	}
}

func TestCodexProviderErrorIsTheLastTurnsRefusal(t *testing.T) {
	for _, c := range []struct {
		name, rollout string
		status        int
		message       string
	}{
		{"a usage limit", `{"type":"event_msg","payload":{"type":"task_complete","error":{"message":"You've hit your usage limit","codex_error_info":"usage_limit_exceeded"}}}`, 429, "You've hit your usage limit"},
		{"a refused login", `{"type":"event_msg","payload":{"type":"task_complete","error":{"codex_error_info":{"http_connection_failed":{"http_status_code":401}}}}}`, 401, `{"http_connection_failed":{"http_status_code":401}}`},
		{"a turn since", `{"type":"event_msg","payload":{"type":"task_complete","error":{"message":"limit"}}}` + "\n" + `{"type":"event_msg","payload":{"type":"task_started"}}`, 0, ""},
		{"a good turn", `{"type":"event_msg","payload":{"type":"task_complete"}}`, 0, ""},
	} {
		rollout := filepath.Join(t.TempDir(), "rollout.jsonl")
		if err := os.WriteFile(rollout, []byte(c.rollout+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		prompt := codexPrompt(t, `{"rollout":"`+filepath.ToSlash(rollout)+`"}`)
		status, message, err := (&Gateway{}).adapterFor(program.Codex).providerError(t.Context(), model.AgentEntry{PromptFile: prompt})
		if err != nil || status != c.status || message != c.message {
			t.Errorf("%s: %d %q %v", c.name, status, message, err)
		}
	}
}
