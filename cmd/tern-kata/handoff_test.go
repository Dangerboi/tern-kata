package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/stencil-hq/tern/sdk/go/tern"
)

// fakeEditor builds a command that runs script with the temp file path as $1.
func fakeEditor(script string) func(editor, file string) *exec.Cmd {
	return func(_, file string) *exec.Cmd {
		return exec.Command("sh", "-c", script, "fake", file)
	}
}

func TestEditDraft(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake editors use sh")
	}
	tests := []struct {
		name    string
		script  string
		want    string
		wantErr string
	}{
		{"edit replaces text", `printf edited > "$1"`, "edited", ""},
		{"failing editor keeps original", `exit 3`, "original", "editor x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			got, kept := editDraft(model.OpenDraftEditor{Text: "original"}, "x", fakeEditor(tt.script))
			if kept != "" {
				os.Remove(kept)
			}
			if got.Text != tt.want {
				t.Errorf("text = %q, want %q", got.Text, tt.want)
			}
			if (tt.wantErr == "") != (got.Err == nil) || (got.Err != nil && !strings.Contains(got.Err.Error(), tt.wantErr)) {
				t.Errorf("err = %v, want containing %q", got.Err, tt.wantErr)
			}
			if left, _ := filepath.Glob(filepath.Join(tmp, "*")); len(left) != 0 {
				t.Errorf("leftover files: %v", left)
			}
		})
	}
}

// The editor is $VISUAL, else $EDITOR, else vi; with none of them the Pane is never handed over, so it does not blink.
func TestEditInTerminalPicksVisualThenEditorThenVi(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake editors use sh")
	}
	withVi := t.TempDir()
	if err := os.WriteFile(filepath.Join(withVi, "vi"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, visual, editor, path, want string
	}{
		{"VISUAL first", "v", "e", withVi, "v"},
		{"then EDITOR", "", "e", withVi, "e"},
		{"then vi", "", "", withVi, "vi"},
		{"none", "", "", t.TempDir(), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TMPDIR", t.TempDir())
			t.Setenv("VISUAL", tt.visual)
			t.Setenv("EDITOR", tt.editor)
			t.Setenv("PATH", tt.path)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			suspended := false
			resume := func(context.Context) (paneSession, paneSurface, error) {
				suspended = true
				return stubSession{}, stubSurface{}, nil
			}
			var ran string
			build := func(editor, file string) *exec.Cmd {
				ran = editor
				return exec.Command("/bin/sh", "-c", `printf edited > "$1"`, "fake", file)
			}
			got, err := editInTerminal(newTerminal(ctx, stubSession{}, stubSurface{}, resume, ttyRows{}), model.OpenDraftEditor{UID: "w", Text: "original"}, build)
			if err != nil {
				t.Fatal(err)
			}
			if tt.want == "" {
				if suspended || got.Err == nil || !strings.Contains(got.Err.Error(), "$VISUAL or $EDITOR") || got.Text != "original" || got.UID != "w" {
					t.Errorf("suspended %v, result %#v; want the Pane kept and a refusal naming $VISUAL and $EDITOR", suspended, got)
				}
				return
			}
			if ran != tt.want || got.Text != "edited" || !suspended {
				t.Errorf("ran %q (text %q, suspended %v), want %q", ran, got.Text, suspended, tt.want)
			}
		})
	}
}

func TestEditDraftGivesTheEditorAFileWithTheRequestedExtension(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake editors use sh")
	}
	t.Setenv("TMPDIR", t.TempDir())
	for suffix, want := range map[string]string{"": ".md", ".json": ".json"} {
		got, kept := editDraft(model.OpenDraftEditor{Text: "original", Suffix: suffix}, "x", fakeEditor(`printf '%s' "$1" > "$1"`))
		os.Remove(kept)
		if got.Err != nil || !strings.HasSuffix(got.Text, want) {
			t.Errorf("suffix %q: editor was given %q (err %v), want a %s file", suffix, got.Text, got.Err, want)
		}
	}
}

func TestEditDraftSpacedTempPathThroughShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("exercises the Unix sh -c adapter")
	}
	tmp := filepath.Join(t.TempDir(), "with space")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	got, kept := editDraft(model.OpenDraftEditor{Text: "original"}, `sh -c 'test $# -eq 1 && printf one > "$1"' editor`, editorCommand)
	os.Remove(kept)
	if got.Err != nil || got.Text != "one" {
		t.Errorf("got text %q err %v", got.Text, got.Err)
	}
}

func TestChildEnv(t *testing.T) {
	tests := []struct {
		name            string
		environ         []string
		caseInsensitive bool
		want            []string
	}{
		{"none, sensitive", []string{"PATH=/bin"}, false, []string{"PATH=/bin", "KATA_AUTHOR=ann"}},
		{"none, insensitive", []string{"PATH=/bin"}, true, []string{"PATH=/bin", "KATA_AUTHOR=ann"}},
		{"one, sensitive", []string{"PATH=/bin", "KATA_AUTHOR=old"}, false, []string{"PATH=/bin", "KATA_AUTHOR=ann"}},
		{"one, insensitive", []string{"PATH=/bin", "Kata_Author=old"}, true, []string{"PATH=/bin", "KATA_AUTHOR=ann"}},
		{"other spelling kept when sensitive", []string{"kata_author=old", "KATA_AUTHOR=old"}, false, []string{"kata_author=old", "KATA_AUTHOR=ann"}},
		{"several, insensitive", []string{"KATA_AUTHOR=a", "HOME=/h", "kata_author=b", "Kata_Author=c"}, true, []string{"HOME=/h", "KATA_AUTHOR=ann"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := childEnv(tt.environ, "ann", tt.caseInsensitive); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("childEnv = %q, want %q", got, tt.want)
			}
		})
	}
	environ := []string{"KATA_AUTHOR=old"}
	if got := childEnv(environ, "", true); !reflect.DeepEqual(got, environ) {
		t.Errorf("no override: childEnv = %q, want unchanged", got)
	}
}

func TestAgentEnvDropsTheResumeToken(t *testing.T) {
	environ := []string{"PATH=/bin", "OSC7577_TOKEN=abcdefghijklmnopqrstuv", "Osc7577_Token=abcdefghijklmnopqrstuv"}
	if got, want := agentEnv(environ, LaunchPlan{}, false), []string{"PATH=/bin", "Osc7577_Token=abcdefghijklmnopqrstuv"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sensitive: %q, want %q", got, want)
	}
	if got, want := agentEnv(environ, LaunchPlan{}, true), []string{"PATH=/bin"}; !reflect.DeepEqual(got, want) {
		t.Errorf("insensitive: %q, want %q", got, want)
	}
}

func TestAgentEnv(t *testing.T) {
	environ := []string{"PATH=/bin", "KATA_REF=old#1", "KATA_INBOX_USER=me", "KATA_AUTHOR=old", "Kata_Ref=x", "KATA_SESSION_ID=s"}
	plan := func(actor, ref, prefix string) LaunchPlan {
		return LaunchPlan{Actor: actor, AgentRef: ref, AgentAddressPrefix: prefix}
	}
	if got, want := agentEnv(environ, plan("ann", "demo#ab12", ""), false), []string{"PATH=/bin", "Kata_Ref=x", "KATA_SESSION_ID=s", "KATA_AUTHOR=ann", "KATA_REF=demo#ab12"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sensitive: %q, want %q", got, want)
	}
	if got, want := agentEnv(environ, plan("ann", "demo#ab12", ""), true), []string{"PATH=/bin", "KATA_SESSION_ID=s", "KATA_AUTHOR=ann", "KATA_REF=demo#ab12"}; !reflect.DeepEqual(got, want) {
		t.Errorf("insensitive: %q, want %q", got, want)
	}
	if got, want := agentEnv(environ, plan("ann", "", ""), false), []string{"PATH=/bin", "Kata_Ref=x", "KATA_SESSION_ID=s", "KATA_AUTHOR=ann"}; !reflect.DeepEqual(got, want) {
		t.Errorf("no ref: %q, want %q", got, want)
	}
	if got, want := agentEnv(environ, plan("", "demo#ab12", ""), false), []string{"PATH=/bin", "KATA_AUTHOR=old", "Kata_Ref=x", "KATA_SESSION_ID=s", "KATA_REF=demo#ab12"}; !reflect.DeepEqual(got, want) {
		t.Errorf("no actor: %q, want %q", got, want)
	}
	// Windows spells the block's variables as it likes: the block id is found and the inherited opt-in replaced whatever the case.
	windows := []string{"Tern_Pane=42", "kata_omp_live_inbox=1", "Kata_Inbox_User=me"}
	if got, want := agentEnv(windows, plan("", "demo#ab12", "ann/omp"), true), []string{"Tern_Pane=42", "KATA_REF=demo#ab12", "KATA_OMP_LIVE_INBOX=0", "KATA_INBOX_USER=ann/omp-42", "KATA_TEAMMATE=omp-42"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Agent address on Windows: %q, want %q", got, want)
	}
	teammates := []string{"PATH=/bin", "KATA_TEAMMATE=me", "Tern_Pane=42"}
	if got, want := agentEnv(teammates, plan("", "", ""), false), []string{"PATH=/bin", "Tern_Pane=42"}; !reflect.DeepEqual(got, want) {
		t.Errorf("inherited teammate without a prefix: %q, want %q", got, want)
	}
	if got, want := agentEnv([]string{"KATA_TEAMMATE=me", "TERN_PANE=42"}, plan("", "", "ann/omp"), false), []string{"TERN_PANE=42", "KATA_OMP_LIVE_INBOX=0", "KATA_INBOX_USER=ann/omp-42", "KATA_TEAMMATE=omp-42"}; !reflect.DeepEqual(got, want) {
		t.Errorf("teammate with a prefix: %q, want %q", got, want)
	}
	if got, want := agentEnv([]string{"KATA_TEAMMATE=me", "TERN_PANE=42"}, plan("", "", "omp"), false), []string{"TERN_PANE=42", "KATA_OMP_LIVE_INBOX=0", "KATA_INBOX_USER=omp-42", "KATA_TEAMMATE=omp-42"}; !reflect.DeepEqual(got, want) {
		t.Errorf("teammate from a prefix without a slash: %q, want %q", got, want)
	}
	long := strings.Repeat("a", 62)
	if got, want := agentEnv([]string{"KATA_TEAMMATE=me", "TERN_PANE=42"}, plan("", "", "ann/"+long), false), []string{"TERN_PANE=42", "KATA_OMP_LIVE_INBOX=0", "KATA_INBOX_USER=ann/" + long + "-42"}; !reflect.DeepEqual(got, want) {
		t.Errorf("teammate too long: %q, want %q", got, want)
	}
	forward := func(prefix string) LaunchPlan {
		p := plan("", "", prefix)
		p.AgentForwardComments = true
		return p
	}
	if got, want := agentEnv([]string{"TERN_KATA_FORWARD_COMMENTS=1", "TERN_PANE=42"}, forward("ann/"+long), false), []string{"TERN_PANE=42", "KATA_OMP_LIVE_INBOX=0", "KATA_INBOX_USER=ann/" + long + "-42"}; !reflect.DeepEqual(got, want) {
		t.Errorf("forward with teammate too long: %q, want %q", got, want)
	}
	if got, want := agentEnv([]string{"TERN_PANE=42"}, forward("ann/omp"), false), []string{"TERN_PANE=42", "KATA_OMP_LIVE_INBOX=0", "KATA_INBOX_USER=ann/omp-42", "KATA_TEAMMATE=omp-42", "TERN_KATA_FORWARD_COMMENTS=1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("forward with teammate: %q, want %q", got, want)
	}
	if got, want := agentEnv([]string{"Kata_Teammate=me", "Tern_Pane=42"}, plan("", "", "ann/omp"), true), []string{"Tern_Pane=42", "KATA_OMP_LIVE_INBOX=0", "KATA_INBOX_USER=ann/omp-42", "KATA_TEAMMATE=omp-42"}; !reflect.DeepEqual(got, want) {
		t.Errorf("teammate on Windows: %q, want %q", got, want)
	}
	// Only the wrapper names a prompt file: an inherited one (a shell inside an agent's block) would point at another agent's.
	reopened := plan("", "", "ann/omp")
	reopened.AgentPromptFile = "/state/agent-prompts/prompt-7-a.md"
	if got, want := agentEnv([]string{"TERN_KATA_PROMPT_FILE=/other.md", "TERN_PANE=42"}, reopened, false), []string{"TERN_PANE=42", "TERN_KATA_PROMPT_FILE=/state/agent-prompts/prompt-7-a.md", "KATA_OMP_LIVE_INBOX=0", "KATA_INBOX_USER=ann/omp-42", "KATA_TEAMMATE=omp-42"}; !reflect.DeepEqual(got, want) {
		t.Errorf("reopened agent's prompt file: %q, want %q", got, want)
	}
	if got, want := agentEnv([]string{"TERN_KATA_PROMPT_FILE=/other.md", "TERN_PANE=43"}, plan("", "", "ann/omp"), false), []string{"TERN_PANE=43", "KATA_OMP_LIVE_INBOX=0", "KATA_INBOX_USER=ann/omp-43", "KATA_TEAMMATE=omp-43"}; !reflect.DeepEqual(got, want) {
		t.Errorf("inherited prompt file: %q, want %q", got, want)
	}
}

type stubSession struct{}

func (stubSession) Next(ctx context.Context) (tern.Input, error) { <-ctx.Done(); return nil, ctx.Err() }
func (stubSession) Caps() tern.Caps                              { return tern.Caps{} }
func (stubSession) Close() error                                 { return nil }

type stubSurface struct{}

func (stubSurface) Render(tern.View) error { return nil }
func (stubSurface) Send(...tern.Op) error  { return nil }
func (stubSurface) Close() error           { return nil }

func TestLaunchEnvReplacesAnInheritedValueAndHonoursTheEnvironmentSwitch(t *testing.T) {
	for _, c := range []struct {
		name, kata string
		program    string // "omp" when empty
		extra      []string
		marker     string   // the inherited TERN_KATA_CLOSE_TRANSCRIPT; "inherited" when empty
		want       []string // appended to the environment without TERN_KATA_CLOSE_TRANSCRIPT
	}{
		{name: "no file, kata that reads auto", kata: "v0.24.0", want: []string{"KATA_CLOSE_TRANSCRIPT_ENABLED=auto", "TERN_KATA_CLOSE_TRANSCRIPT=auto"}},
		{name: "no file, older kata", kata: "v0.23.0", want: []string{"TERN_KATA_CLOSE_TRANSCRIPT=on"}},
		{name: "another agent gets neither", program: "claude", kata: "v0.24.0"},
		{name: "switch in the environment", kata: "v0.24.0", extra: []string{"KATA_CLOSE_TRANSCRIPT_ENABLED=true"}},
		{name: "a marked switch from an omp parent is dropped for another agent", program: "claude", kata: "v0.24.0", extra: []string{"KATA_CLOSE_TRANSCRIPT_ENABLED=auto"}, marker: "auto"},
		{name: "omp below an omp agent decides afresh", kata: "v0.24.0", extra: []string{"KATA_CLOSE_TRANSCRIPT_ENABLED=auto"}, marker: "auto", want: []string{"KATA_CLOSE_TRANSCRIPT_ENABLED=auto", "TERN_KATA_CLOSE_TRANSCRIPT=auto"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			environ := append([]string{"PATH=/bin", "KATA_HOME=" + home, "TERN_KATA_CLOSE_TRANSCRIPT=" + cmp.Or(c.marker, "inherited")}, c.extra...)
			got := launchEnvWith(LaunchPlan{Operands: []string{cmp.Or(c.program, "omp")}}, environ, func() string { return c.kata })
			kept := c.extra
			if c.marker != "" { // the marked switch is tern-kata's, so it is not kept
				kept = nil
			}
			want := append(append([]string{"PATH=/bin", "KATA_HOME=" + home}, kept...), c.want...)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("launchEnvWith = %q, want %q", got, want)
			}
		})
	}
}

func TestEditInTerminalKeepsTextWhenResumeFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake editors use sh")
	}
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("EDITOR", "x")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fail := func(context.Context) (paneSession, paneSurface, error) { return nil, nil, errors.New("tern gone") }
	term := newTerminal(ctx, stubSession{}, stubSurface{}, fail, ttyRows{})
	_, err := editInTerminal(term, model.OpenDraftEditor{Text: "original"}, fakeEditor(`printf edited > "$1"`))
	if err == nil || !strings.Contains(err.Error(), "tern gone") {
		t.Fatalf("err = %v", err)
	}
	files, _ := filepath.Glob(filepath.Join(os.TempDir(), "tern-kata-Draft-*.md"))
	if len(files) != 1 || !strings.Contains(err.Error(), files[0]) {
		t.Fatalf("files = %v, error = %v", files, err)
	}
	if text, _ := os.ReadFile(files[0]); string(text) != "edited" {
		t.Errorf("kept text = %q", text)
	}
}

func TestEditInTerminalRemovesFileWhenResumeWorks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake editors use sh")
	}
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("EDITOR", "x")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ok := func(context.Context) (paneSession, paneSurface, error) { return stubSession{}, stubSurface{}, nil }
	term := newTerminal(ctx, stubSession{}, stubSurface{}, ok, ttyRows{})
	got, err := editInTerminal(term, model.OpenDraftEditor{Text: "original"}, fakeEditor(`printf edited > "$1"`))
	if err != nil || got.Text != "edited" {
		t.Fatalf("got %q, %v", got.Text, err)
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "*")); len(left) != 0 {
		t.Errorf("leftover files: %v", left)
	}
}

func TestPaneClosableFollowsConfirmQuit(t *testing.T) {
	for name, tc := range map[string]struct {
		catalog data.Catalog
		err     error
		want    bool
	}{
		"confirm_quit false": {data.Catalog{ConfirmQuit: false}, nil, true},
		"confirm_quit true":  {data.Catalog{ConfirmQuit: true}, nil, false},
		"unreadable config":  {data.Catalog{}, errors.New("bad"), false},
	} {
		if got := editorSurfaceOptions(quitsAtOnce(tc.catalog, tc.err)).Closable; got != tc.want {
			t.Errorf("%s: Closable = %v, want %v", name, got, tc.want)
		}
	}
}

func TestEditDraftDropsTheNewlineAnEditorAppends(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake editors use sh")
	}
	for _, tt := range []struct{ name, original, script, want string }{
		{"no-op save appends one", "abc", `printf '\n' >> "$1"`, "abc"},
		{"empty original", "", `printf '\n' >> "$1"`, ""},
		{"original already ended in a newline", "abc\n", `printf '\n' >> "$1"`, "abc\n\n"},
		{"a real edit stays as typed", "abc", `printf 'd\n' >> "$1"`, "abcd\n"},
		{"two added newlines keep the second", "abc", `printf '\n\n' >> "$1"`, "abc\n\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TMPDIR", t.TempDir())
			got, kept := editDraft(model.OpenDraftEditor{Text: tt.original}, "x", fakeEditor(tt.script))
			os.Remove(kept)
			if got.Err != nil || got.Text != tt.want {
				t.Errorf("text %q (err %v), want %q", got.Text, got.Err, tt.want)
			}
		})
	}
}

func TestEditInTerminalHoldsPaneGateUntilThePaneHasReconnected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake editors use sh")
	}
	ok := func(context.Context) (paneSession, paneSurface, error) { return stubSession{}, stubSurface{}, nil }
	fail := func(context.Context) (paneSession, paneSurface, error) { return nil, nil, errors.New("tern gone") }
	for name, tc := range map[string]struct {
		script string
		resume func(context.Context) (paneSession, paneSurface, error)
	}{
		"success":      {`printf edited > "$1"`, ok},
		"editor fails": {`exit 3`, ok},
		"resume fails": {`printf edited > "$1"`, fail},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TMPDIR", t.TempDir())
			t.Setenv("EDITOR", "x")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var atResume int32 = -1
			resume := func(c context.Context) (paneSession, paneSurface, error) {
				atResume = paneGate.held.Load()
				return tc.resume(c)
			}
			term := newTerminal(ctx, stubSession{}, stubSurface{}, resume, ttyRows{})
			if paneGate.held.Load() != 0 {
				t.Fatal("gate held before the edit")
			}
			var duringEditor int32 = -1
			build := func(_, file string) *exec.Cmd {
				duringEditor = paneGate.held.Load()
				return fakeEditor(tc.script)("x", file)
			}
			_, _ = editInTerminal(term, model.OpenDraftEditor{Text: "original"}, build) // the resume-failure case returns its error by design
			if duringEditor != 1 {
				t.Errorf("gate held %d times while the editor ran, want 1", duringEditor)
			}
			if atResume != 1 {
				t.Errorf("gate held %d times while the Pane reconnected, want 1", atResume)
			}
			if got := paneGate.held.Load(); got != 0 {
				t.Errorf("gate still held %d after editInTerminal returned", got)
			}
		})
	}
}

// A Tern that is busy when the Pane starts answers the hello late. The stand-in terminal answers after the SDK's default wait
// has passed, which used to make the Pane take Tern for a terminal without TSP and open kata tui.
func TestThePaneConnectsToATernThatAnswersTheHelloLate(t *testing.T) {
	// The SDK reads these before it says hello: the terminal the test runs in must not decide the result.
	for _, name := range []string{"TERN_TSP", "TMUX", "TMUX_PANE", "STY", "ZELLIJ", "TERN_TSP_RECORD"} {
		t.Setenv(name, "")
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() {
		var seen []byte
		chunk := make([]byte, 4096)
		for !bytes.Contains(seen, []byte("\x1b_tsp;")) {
			n, err := outR.Read(chunk)
			if err != nil {
				return
			}
			seen = append(seen, chunk[:n]...)
		}
		go func() { _, _ = io.Copy(io.Discard, outR) }()
		time.Sleep(tern.DefaultTimeout + 200*time.Millisecond)
		_, _ = io.WriteString(inW, "\x1b_tsp;r;{\"r\":\"hello\",\"v\":1,\"term\":\"tern\",\"apc\":65536,\"credits\":2,\"cols\":160}\x1b\\\x1b[?62c")
	}()
	opts := editorOptions()
	// On a terminal editorOptions wires the real one in; the stand-in replaces all of it.
	opts.In, opts.Out, opts.CancelRead = inR, outW, inR.Close
	opts.MakeRaw = func() (func() error, error) { return func() error { return nil }, nil }
	session, err := tern.Connect(context.Background(), opts)
	t.Cleanup(func() {
		if session != nil {
			_ = session.Close()
		}
		_ = inW.Close()
		_ = outR.Close()
	})
	if err != nil {
		t.Fatalf("a hello answered after %s: %v, want a session", tern.DefaultTimeout+200*time.Millisecond, err)
	}
}

func TestAgentEnvNamesTheCrunchRunForTheLeadAlone(t *testing.T) {
	inherited := []string{"PATH=/bin", "TERN_KATA_CRUNCH=other", "TERN_KATA_BIN=/old"}
	if got, want := agentEnv(inherited, LaunchPlan{}, false), []string{"PATH=/bin"}; !reflect.DeepEqual(got, want) {
		t.Errorf("another agent: %q", got)
	}
	plan, err := planAgent([]string{"agent", "--crunch=R1", "--", "omp"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := agentEnv(inherited, plan, false), []string{"PATH=/bin", "TERN_KATA_CRUNCH=R1", "TERN_KATA_BIN=" + resumeProgram()}; !reflect.DeepEqual(got, want) {
		t.Errorf("the lead: %q, want %q", got, want)
	}
}
