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
func TestCodexResumesTheThreadItsStartRecorded(t *testing.T) {
	fresh := codexPrompt(t, `{}`)
	start := []string{"codex", "-m", "x", "--no-daemon", "@" + fresh}
	if got, _ := RerunCommand(start, nil); !slices.Equal(got, start) {
		t.Errorf("without a thread %q", got)
	}
	recorded := codexPrompt(t, `{"thread":"t1"}`)
	start[4] = "@" + recorded
	if got, _ := RerunCommand(start, nil); !slices.Equal(got, []string{"codex", "resume", "t1", "-m", "x", "--no-daemon"}) {
		t.Errorf("with a thread %q", got)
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
