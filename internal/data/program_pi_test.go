package data

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestAPiAgentStartsWithAChosenSessionAndTheExtension(t *testing.T) {
	folder := t.TempDir()
	launch, err := piAdapter{}.prepareStart(t.Context(), programStart{folder: folder, listens: true})
	if err != nil {
		t.Fatal(err)
	}
	extension := filepath.Join(folder, PiExtensionFolder, "piext", "tern-kata-pi.ts")
	if want := []string{"--session-id", launch.sessionID, "-e", extension}; !uuidV4.MatchString(launch.sessionID) || !slices.Equal(launch.args, want) {
		t.Errorf("args %q, session %q, want %q", launch.args, launch.sessionID, want)
	}
	if want := []string{"KATA_PI_LIVE_INBOX=0"}; !slices.Equal(launch.env, want) {
		t.Errorf("env %q, want %q", launch.env, want)
	}
	// The extension imports the omp one and its rules.
	for _, name := range []string{"piext/tern-kata-pi.ts", "ompext/tern-kata.ts", "ompext/follow.ts"} {
		if _, err := os.Stat(filepath.Join(folder, PiExtensionFolder, name)); err != nil {
			t.Error(err)
		}
	}
}

// Without an Agent address nothing is delivered, so the plugin's live inbox stays as the user has it.
func TestAPiAgentKeepsASessionTheCommandPicks(t *testing.T) {
	launch, err := piAdapter{}.prepareStart(t.Context(), programStart{folder: t.TempDir(), args: []string{"--continue"}})
	if err != nil {
		t.Fatal(err)
	}
	if launch.sessionID != "" || slices.Contains(launch.args, "--session-id") || len(launch.env) != 0 {
		t.Errorf("launch = %+v, want the extension alone", launch)
	}
}

func TestARestartOfPiContinuesTheSessionThePersonIsInOrStartsWithoutTheTask(t *testing.T) {
	folder := t.TempDir()
	prompt, session := filepath.Join(folder, "prompt-1.md"), filepath.Join(folder, "later.jsonl")
	command := []string{"pi", "--session-id", "abc", "-e", "ext.ts", "@" + prompt}
	run := func(want ...string) {
		t.Helper()
		got, _, found := RerunCommand(command, nil)
		found()
		if !slices.Equal(got, want) {
			t.Errorf("ran %q, want %q", got, want)
		}
	}
	run(command...)
	// No turn started and no session file: pi never had the task.
	run(command...)
	if err := os.WriteFile(prompt+AgentSentSuffix, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	run("pi", "-e", "ext.ts")
	// /new names a session pi writes only at its first answer: neither the task nor the one left goes on.
	if err := os.WriteFile(prompt+AgentSessionSuffix, []byte(session+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("pi", "-e", "ext.ts")
	if err := os.WriteFile(session, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("pi", "--session", session, "-e", "ext.ts")
	if command[1] != "--session-id" {
		t.Errorf("the start's line was changed: %q", command)
	}
}

func TestAPiProviderErrorIsTheOneTheLastAnswerEndedOn(t *testing.T) {
	const (
		failed   = `{"type":"message","message":{"role":"assistant","stopReason":"error","errorMessage":"429 usage limit"}}`
		answered = `{"type":"message","message":{"role":"assistant","stopReason":"stop"}}`
		asked    = `{"type":"message","message":{"role":"user"}}`
		other    = `{"type":"custom","customType":"note"}`
	)
	folder := t.TempDir()
	prompt, session := filepath.Join(folder, "prompt-1.md"), filepath.Join(folder, "session.jsonl")
	if err := os.WriteFile(prompt+AgentSessionSuffix, []byte(session+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ file, want string }{
		"stopped on it":         {asked + "\n" + failed + "\n" + other + "\n", "429 usage limit"},
		"answered since":        {failed + "\n" + answered + "\n", ""},
		"asked again since":     {failed + "\n" + asked + "\n", ""},
		"no answer in the file": {other + "\n", ""},
	} {
		if err := os.WriteFile(session, []byte(c.file), 0o600); err != nil {
			t.Fatal(err)
		}
		_, message, err := piAdapter{}.providerError(t.Context(), model.AgentEntry{PromptFile: prompt})
		if err != nil || message != c.want {
			t.Errorf("%s: %q, %v, want %q", name, message, err, c.want)
		}
	}
}
