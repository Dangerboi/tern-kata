package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Codex does not expand `@file`, so it is given the prompt itself, after "--" so that no prompt is read as a flag.
func TestCodexIsGivenThePromptItself(t *testing.T) {
	prompt := filepath.Join(t.TempDir(), "prompt-a.md")
	if err := os.WriteFile(prompt, []byte("--help me\nnow"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := codexOperands([]string{"codex", "--no-daemon", "@" + prompt}, prompt)
	if err != nil || !slices.Equal(got, []string{"codex", "--no-daemon", "--", "--help me\nnow" + codexTurnNote}) {
		t.Errorf("%q %v", got, err)
	}
	resumed := []string{"codex", "resume", "t1"}
	if got, err := codexOperands(resumed, prompt); err != nil || !slices.Equal(got, resumed) {
		t.Errorf("a resumed line %q %v", got, err)
	}
}
