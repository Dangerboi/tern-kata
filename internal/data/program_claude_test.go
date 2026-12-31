package data

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/data/codexagent"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
)

func TestARestartOfClaudeCodeResumesTheSessionThePersonIsInWithoutTheTask(t *testing.T) {
	folder := t.TempDir()
	prompt := filepath.Join(folder, "prompt-1.md")
	state, transcript := prompt+ClaudeStateSuffix, filepath.Join(folder, "later.jsonl")
	environ := []string{ClaudeStateEnv + "=" + state, "CLAUDE_CONFIG_DIR=" + folder}
	start := []string{"claude", "--session-id", "chosen", "@" + prompt}
	run := func(want []string, note string) {
		t.Helper()
		got, rerunnable, found := RerunCommand(start, environ)
		found()
		if !rerunnable || !slices.Equal(got, want) || runNote(prompt) != note {
			t.Fatalf("ran %q (rerunnable %v), note %q; want %q and %q", got, rerunnable, runNote(prompt), want, note)
		}
	}
	run(start, "")
	// Nothing says Claude Code got the task, as when it waited at its folder dialog: it goes again.
	run(start, "")
	if err := os.WriteFile(prompt+AgentSentSuffix, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	run([]string{"claude"}, runSessionLost)
	// After /clear the plugin records another session, which has no transcript before its first message.
	if err := os.WriteFile(state+claudeSessionSuffix, []byte(`{"session":"later","transcript":"`+filepath.ToSlash(transcript)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run([]string{"claude"}, runSessionLost)
	if err := os.WriteFile(transcript, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	run([]string{"claude", "--resume", "later"}, "")
}

// The chosen session's transcript says the task arrived, where no hook could.
func TestATranscriptOfTheStartsSessionKeepsTheTaskFromGoingAgain(t *testing.T) {
	if program.Of([]string{"claude"}).Missing(program.Resume) != "" {
		t.Skip("Claude Code is not resumed here")
	}
	home := t.TempDir()
	prompt := filepath.Join(home, "prompt-1.md")
	environ := []string{ClaudeStateEnv + "=" + prompt + ClaudeStateSuffix, "CLAUDE_CONFIG_DIR=" + home}
	start := []string{"claude", "--session-id", "chosen", "@" + prompt}
	_, _, found := RerunCommand(start, environ)
	found()
	project := filepath.Join(home, "projects", "-work")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := RerunCommand(start, environ); !slices.Equal(got, start) {
		t.Errorf("without a transcript it ran %q", got)
	}
	if err := os.WriteFile(filepath.Join(project, "chosen.jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := RerunCommand(start, environ); !slices.Equal(got, []string{"claude"}) {
		t.Errorf("ran %q", got)
	}
}

// A line whose program was not found has not run: the next run is its first.
func TestALineWhoseProgramWasNotFoundSendsItsTaskAtTheNextRun(t *testing.T) {
	if program.Of([]string{"codex"}).Missing(program.Resume) != "" {
		t.Skip("Codex is not resumed here")
	}
	start := []string{"codex", "@" + filepath.Join(t.TempDir(), "prompt-1.md")}
	RerunCommand(start, nil)
	if got, _, _ := RerunCommand(start, nil); !slices.Equal(got, start) {
		t.Errorf("ran %q", got)
	}
}

func TestARestartOfACommandThatPicksItsSessionContinuesNoNewestOne(t *testing.T) {
	for name, c := range map[string]struct{ start, later []string }{
		"claude -c":       {[]string{"claude", "-c", "--fork-session", "-v"}, []string{"claude", "-v"}},
		"claude fork":     {[]string{"claude", "--resume", "abc", "--fork-session"}, []string{"claude", "--resume", "abc", "--fork-session"}},
		"claude fork=":    {[]string{"claude", "--resume=abc", "--fork-session"}, []string{"claude", "--resume=abc", "--fork-session"}},
		"claude -r fork":  {[]string{"claude", "-rabc", "--fork-session"}, []string{"claude", "-rabc", "--fork-session"}},
		"claude pr fork":  {[]string{"claude", "--from-pr", "123", "--fork-session"}, []string{"claude", "--from-pr", "123", "--fork-session"}},
		"claude -c named": {[]string{"claude", "-c", "--resume", "abc", "--fork-session"}, []string{"claude", "--resume", "abc", "--fork-session"}},
		"claude given id": {[]string{"claude", "--session-id=abc"}, []string{"claude"}},
		"pi -c":           {[]string{"pi", "-c", "-e", "ext.ts"}, []string{"pi", "-e", "ext.ts"}},
		"codex resume":    {[]string{"codex", "resume", "--last"}, []string{"codex", "resume"}},
	} {
		if program.Of(c.start).Missing(program.Resume) != "" {
			continue // Codex on Windows
		}
		prompt := filepath.Join(t.TempDir(), "prompt-1.md")
		start := append(slices.Clone(c.start), "@"+prompt)
		got, _, found := RerunCommand(start, nil)
		found()
		if !slices.Equal(got, start) {
			t.Errorf("%s: first ran %q", name, got)
		}
		if got, _, _ := RerunCommand(start, nil); !slices.Equal(got, c.later) || runNote(prompt) != runOwnSession {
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

// The note of the first run can fail to be written, as on a full disk: what shows the task arrived still counts.
func TestProofThatTheTaskWasSentOutweighsAMissingRunNote(t *testing.T) {
	if program.Of([]string{"claude"}).Missing(program.Resume) != "" {
		t.Skip("Claude Code is not resumed here")
	}
	for name, prove := range map[string]func(home, prompt string) string{
		"a turn that started": func(_, prompt string) string { return prompt + AgentSentSuffix },
		"a transcript":        func(home, _ string) string { return filepath.Join(home, "projects", "-work", "chosen.jsonl") },
	} {
		home := t.TempDir()
		prompt := filepath.Join(home, "prompt-1.md")
		environ := []string{ClaudeStateEnv + "=" + prompt + ClaudeStateSuffix, "CLAUDE_CONFIG_DIR=" + home}
		proof := prove(home, prompt)
		if err := os.MkdirAll(filepath.Dir(proof), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(proof, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		got, _, _ := RerunCommand([]string{"claude", "--session-id", "chosen", "@" + prompt}, environ)
		if !slices.Equal(got, []string{"claude"}) {
			t.Errorf("with %s and no run note it ran %q", name, got)
		}
	}
}

// pi's session file and the thread recorded for Codex show the same.
func TestASessionOfPiOrCodexShowsTheTaskWasSent(t *testing.T) {
	for name, proof := range map[string]func(prompt string) map[string]string{
		"pi": func(prompt string) map[string]string {
			session := filepath.Join(filepath.Dir(prompt), "session.jsonl")
			return map[string]string{session: "", prompt + AgentSessionSuffix: session}
		},
		"codex": func(prompt string) map[string]string {
			return map[string]string{prompt + codexagent.StateSuffix: `{"thread":"t1"}`}
		},
	} {
		if program.Of([]string{name}).Missing(program.Resume) != "" {
			continue
		}
		prompt := filepath.Join(t.TempDir(), "prompt-1.md")
		for path, content := range proof(prompt) {
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		start := []string{name, "@" + prompt}
		if got, _, _ := RerunCommand(start, nil); slices.Equal(got, start) {
			t.Errorf("%s was sent its task again: %q", name, got)
		}
	}
}
