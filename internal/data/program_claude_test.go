package data

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
)

func TestARestartOfClaudeCodeResumesTheSessionThePersonIsInWithoutTheTask(t *testing.T) {
	folder := t.TempDir()
	prompt := filepath.Join(folder, "prompt-1.md")
	state, transcript := prompt+ClaudeStateSuffix, filepath.Join(folder, "later.jsonl")
	environ := []string{ClaudeStateEnv + "=" + state}
	start := []string{"claude", "--session-id", "chosen", "@" + prompt}
	run := func(want []string, note string) {
		t.Helper()
		got, rerunnable := RerunCommand(start, environ)
		if !rerunnable || !slices.Equal(got, want) || runNote(prompt) != note {
			t.Fatalf("ran %q (rerunnable %v), note %q; want %q and %q", got, rerunnable, runNote(prompt), want, note)
		}
	}
	run(start, "")
	run([]string{"claude"}, runSessionLost)
	// After /clear the plugin records another session, which has no transcript before its first message.
	if err := os.WriteFile(state, []byte(`{"session":"later","transcript":"`+filepath.ToSlash(transcript)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run([]string{"claude"}, runSessionLost)
	if err := os.WriteFile(transcript, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	run([]string{"claude", "--resume", "later"}, "")
}

func TestARestartOfACommandThatPicksItsSessionContinuesNoNewestOne(t *testing.T) {
	for name, c := range map[string]struct{ start, later []string }{
		"claude -c":       {[]string{"claude", "-c", "--fork-session", "-v"}, []string{"claude", "-v"}},
		"claude given id": {[]string{"claude", "--session-id=abc"}, []string{"claude"}},
		"pi -c":           {[]string{"pi", "-c", "-e", "ext.ts"}, []string{"pi", "-e", "ext.ts"}},
		"codex resume":    {[]string{"codex", "resume", "--last"}, []string{"codex", "resume"}},
	} {
		if program.Of(c.start).Missing(program.Resume) != "" {
			continue // Codex on Windows
		}
		prompt := filepath.Join(t.TempDir(), "prompt-1.md")
		start := append(slices.Clone(c.start), "@"+prompt)
		if got, _ := RerunCommand(start, nil); !slices.Equal(got, start) {
			t.Errorf("%s: first ran %q", name, got)
		}
		if got, _ := RerunCommand(start, nil); !slices.Equal(got, c.later) || runNote(prompt) != runOwnSession {
			t.Errorf("%s: later ran %q with note %q, want %q", name, got, runNote(prompt), c.later)
		}
	}
}

func TestAClaudeCodeAgentStartsWithItsPluginSessionAndState(t *testing.T) {
	folder := t.TempDir()
	prompt := filepath.Join(folder, "prompt-1.md")
	launch, err := claudeAdapter{}.prepareStart(t.Context(), programStart{folder: folder, listens: true, prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := []string{"--plugin-dir", filepath.Join(folder, claudeFolder, "plugin"), "--session-id", launch.sessionID}
	wantEnv := []string{claudeLiveInboxEnv, ClaudeStateEnv + "=" + prompt + ClaudeStateSuffix}
	if !slices.Equal(launch.args, wantArgs) || !slices.Equal(launch.env, wantEnv) {
		t.Errorf("args %q env %q, want %q and %q", launch.args, launch.env, wantArgs, wantEnv)
	}
	own, err := claudeAdapter{}.prepareStart(t.Context(), programStart{folder: folder, args: []string{"--continue"}, prompt: prompt})
	if err != nil || own.sessionID != "" || len(own.env) != 0 || slices.Contains(own.args, "--session-id") {
		t.Errorf("a command that continues: %+v, %v", own, err)
	}
}

func TestTheCardOfAClaudeCodeAgentSaysWhatItWaitsOn(t *testing.T) {
	g := &Gateway{}
	prompt := filepath.Join(t.TempDir(), "prompt-1.md")
	ask := model.AgentSessionAsk{Block: "31", Program: program.Claude, SessionID: "s1", PromptFile: prompt}
	if got := g.programFacts(t.Context(), ask); got.Note != claudeNotStarted {
		t.Fatalf("before the plugin wrote: %+v, want the note about a first-start dialog", got)
	}
	if err := os.WriteFile(prompt+ClaudeStateSuffix, []byte(`{"question":"Tea or coffee?\n(Tea)","error":{"status":429,"message":"You've hit your limit"},"held":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prompt+AgentRunSuffix, []byte(runSessionLost), 0o600); err != nil {
		t.Fatal(err)
	}
	got := g.programFacts(t.Context(), ask)
	if got.Question != "Tea or coffee? (Tea)" || got.ProviderError != "You've hit your limit" || got.Note != runSessionLost+". 2 message(s) held until you type into its pane" {
		t.Fatalf("facts %+v", got)
	}
	ask.SessionID = ""
	if got := g.programFacts(t.Context(), ask); got.Note != runSessionLost+". "+claudeOwnSession {
		t.Errorf("a command that picks its session: %+v", got)
	}
	removePrompt(prompt)
	for _, suffix := range []string{ClaudeStateSuffix, AgentRunSuffix} {
		if _, err := os.Stat(prompt + suffix); err == nil {
			t.Errorf("%s was left behind", suffix)
		}
	}
}
