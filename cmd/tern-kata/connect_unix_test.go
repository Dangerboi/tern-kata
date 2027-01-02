//go:build !windows

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/resume"
	"github.com/stencil-hq/tern/sdk/go/tern"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

const helloReply = "\x1b_tsp;r;{\"r\":\"hello\",\"v\":1,\"term\":\"tern\",\"apc\":65536,\"credits\":2,\"cols\":160}\x1b\\"

// clearTerminalEnv empties what the SDK reads before it says hello: the terminal the test runs in must not decide the result.
func clearTerminalEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{"TERN_TSP", "TMUX", "TMUX_PANE", "STY", "ZELLIJ", "TERN_TSP_RECORD"} {
		t.Setenv(name, "")
	}
}

// ternOutput stands in for Tern's side of the output: onHello and onModes run inside the write of the hello and of the modes
// the SDK sets once Tern has answered.
type ternOutput struct {
	seen             []byte
	onHello, onModes func()
}

func (o *ternOutput) Write(p []byte) (int, error) {
	o.seen = append(o.seen, p...)
	if f := o.onHello; f != nil && bytes.Contains(o.seen, []byte("\x1b_tsp;")) {
		o.onHello = nil
		f()
	}
	if f := o.onModes; f != nil && bytes.Contains(o.seen, []byte("\x1b[>1u")) {
		o.onModes = nil
		f()
	}
	return len(p), nil
}

// noticedInput tells when the Pane's input has read a Ctrl+C.
type noticedInput struct {
	*ttyInput
	ctrlC chan struct{}
}

func (n noticedInput) Read(p []byte) (int, error) {
	read, err := n.ttyInput.Read(p)
	if bytes.IndexByte(p[:read], ctrlC) >= 0 {
		n.ctrlC <- struct{}{}
	}
	return read, err
}

// pipeOptions are the Pane's options over a pipe read by the Pane's own input: what the test writes to the returned file is
// what the person types and what Tern answers.
func pipeOptions(t *testing.T, out *ternOutput) (tern.Options, *os.File, noticedInput) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close(); w.Close() })
	input := noticedInput{&ttyInput{f: r}, make(chan struct{}, 8)}
	opts := editorOptions()
	opts.In, opts.Out, opts.CancelRead = input, out, input.cancel
	opts.MakeRaw = func() (func() error, error) { return func() error { return nil }, nil }
	return opts, w, input
}

func typeInto(t *testing.T, w *os.File, s string) {
	t.Helper()
	if _, err := w.WriteString(s); err != nil {
		t.Error(err)
	}
}

// startInterrupts is the SIGINT a start's caller owns and connectTern reads.
func startInterrupts(t *testing.T) chan os.Signal {
	t.Helper()
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	t.Cleanup(func() { signal.Stop(interrupts) })
	return interrupts
}

// What was typed while the Pane had nothing on screen must not act on it; what is typed afterwards is the Pane's, Ctrl+C
// included.
func TestKeysTypedWhileWaitingForTheHelloAreDropped(t *testing.T) {
	clearTerminalEnv(t)
	out := &ternOutput{}
	opts, w, _ := pipeOptions(t, out)
	out.onHello = func() { typeInto(t, w, "q\x1b[A pasted text\r"+helloReply) }
	session, err := connectTern(context.Background(), opts, startInterrupts(t))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if in, err := session.Next(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("input queued during the wait reached the Pane: %#v, %v", in, err)
	}
	typeInto(t, w, "\x03")
	within, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	in, err := session.Next(within)
	if key, ok := in.(tern.Key); !ok || !key.Ctrl || key.Name != "c" {
		t.Fatalf("Ctrl+C after the connect = %#v, %v, want the key", in, err)
	}
}

// Ctrl+C ends the start whenever it is read before the Pane has the input, whatever Connect then returns.
func TestCtrlCAtTheStartEndsItHoweverItArrives(t *testing.T) {
	for name, tt := range map[string]func(t *testing.T, out *ternOutput, w *os.File, input noticedInput){
		"with the hello": func(t *testing.T, out *ternOutput, w *os.File, input noticedInput) {
			out.onHello = func() { typeInto(t, w, helloReply) }
			// The hello is in and Connect can no longer be cancelled: the Ctrl+C is read before it returns.
			out.onModes = func() {
				typeInto(t, w, "\x03")
				<-input.ctrlC
			}
		},
		"before an answer that refuses": func(t *testing.T, out *ternOutput, w *os.File, input noticedInput) {
			out.onHello = func() {
				typeInto(t, w, "\x03")
				<-input.ctrlC
				typeInto(t, w, "\x1b[?62c")
			}
		},
		// The input's own look misses this form, with its alternate key code; it is found in what is dropped.
		"as a key in what is dropped": func(t *testing.T, out *ternOutput, w *os.File, _ noticedInput) {
			out.onHello = func() { typeInto(t, w, "\x1b[99:67;5u"+helloReply) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			clearTerminalEnv(t)
			out := &ternOutput{}
			opts, w, input := pipeOptions(t, out)
			tt(t, out, w, input)
			session, err := connectTern(context.Background(), opts, startInterrupts(t))
			if !errors.Is(err, errCtrlC) {
				if session != nil {
					session.Close()
				}
				t.Fatalf("err = %v, want errCtrlC", err)
			}
		})
	}
}

// When the Pane comes back from an editor, Ctrl+C may have been meant for the editor: it is dropped like any key.
func TestCtrlCAtAReconnectIsDropped(t *testing.T) {
	clearTerminalEnv(t)
	out := &ternOutput{}
	opts, w, input := pipeOptions(t, out)
	out.onHello = func() {
		typeInto(t, w, "\x1b[99;5u\x03")
		<-input.ctrlC
		typeInto(t, w, helloReply)
	}
	session, err := connectTern(context.Background(), opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if in, err := session.Next(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("input queued during the wait reached the Pane: %#v, %v", in, err)
	}
}

func TestWithoutAHelloTypedKeysDoNotStopTheFallback(t *testing.T) {
	clearTerminalEnv(t)
	out := &ternOutput{}
	opts, w, _ := pipeOptions(t, out)
	opts.Timeout = 300 * time.Millisecond
	out.onHello = func() { typeInto(t, w, "q\r") }
	if _, err := connectTern(context.Background(), opts, startInterrupts(t)); !errors.Is(err, tern.ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// panePty puts runPlan and connectPane on a pty: master is the person's and Tern's side. With no kata on PATH a fallback to
// kata tui comes back as an error.
func panePty(t *testing.T) (master, slave *os.File) {
	t.Helper()
	clearTerminalEnv(t)
	t.Setenv("PATH", t.TempDir())
	master, slave = openPty(t)
	stdin, stdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = slave, slave
	t.Cleanup(func() { os.Stdin, os.Stdout = stdin, stdout })
	return master, slave
}

// readUntil reads master until what it has read holds want.
func readUntil(t *testing.T, master *os.File, want string) {
	t.Helper()
	var seen []byte
	chunk := make([]byte, 4096)
	fds := []unix.PollFd{{Fd: int32(master.Fd()), Events: unix.POLLIN}}
	for deadline := time.Now().Add(5 * time.Second); !bytes.Contains(seen, []byte(want)); {
		if time.Now().After(deadline) {
			t.Fatalf("no %q in %q", want, seen)
		}
		if n, _ := unix.Poll(fds, 10); n > 0 {
			n, err := unix.Read(int(master.Fd()), chunk)
			if err != nil {
				t.Fatal(err)
			}
			seen = append(seen, chunk[:n]...)
		}
	}
}

// helloSent is what the output holds once the terminal is raw and the Pane waits.
const helloSent = "\x1b_tsp;"

func startRunPlan(reporter *resume.Reporter) <-chan error {
	done := make(chan error, 1)
	go func() { done <- runPlan(LaunchPlan{}, reporter) }()
	return done
}

func ended(t *testing.T, done <-chan error, within time.Duration) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runPlan = %v, want a clean end", err)
		}
	case <-time.After(within):
		t.Fatalf("runPlan still running after %v", within)
	}
}

// A person who pressed Ctrl+C quit, so Tern's record of a restored Pane goes as with q; a terminal that closes or a stop
// signal leaves it.
func TestWhatEndsTheStartAndTheRestoreRecord(t *testing.T) {
	for name, tt := range map[string]struct {
		end     func(t *testing.T, master *os.File)
		cleared bool
	}{
		"ctrl+c":          {func(t *testing.T, master *os.File) { typeInto(t, master, "\x03") }, true},
		"terminal closed": {func(_ *testing.T, master *os.File) { master.Close() }, false},
		"stop signal": {func(t *testing.T, _ *os.File) {
			if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
				t.Fatal(err)
			}
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			master, _ := panePty(t)
			records, terminal := openPty(t)
			t.Setenv("OSC7577_TOKEN", "abcdefghijklmnopqrstuv")
			reporter := resume.New(terminal)
			done := startRunPlan(reporter)
			readUntil(t, master, helloSent)
			tt.end(t, master)
			ended(t, done, 3*time.Second)
			// Ends what the reader below waits for.
			typeInto(t, terminal, "END")
			var seen []byte
			chunk := make([]byte, 4096)
			for !bytes.Contains(seen, []byte("END")) {
				n, err := records.Read(chunk)
				if err != nil {
					t.Fatal(err)
				}
				seen = append(seen, chunk[:n]...)
			}
			if got := bytes.Contains(seen, []byte("clear=1")); got != tt.cleared {
				t.Errorf("record cleared: %v, want %v (%q)", got, tt.cleared, seen)
			}
		})
	}
}

// Tern's answer to a hello it was slow with must be read by tern-kata, not typed at the shell's prompt.
func TestCtrlCWaitsForTheLateAnswer(t *testing.T) {
	master, slave := panePty(t)
	// The pty is left raw, so anything unread is there to be polled once runPlan has restored it.
	if _, err := term.MakeRaw(int(slave.Fd())); err != nil {
		t.Fatal(err)
	}
	done := startRunPlan(resume.New(io.Discard))
	readUntil(t, master, helloSent)
	typeInto(t, master, "\x03")
	// Proves the Pane is still there when the late answer comes.
	select {
	case err := <-done:
		t.Fatalf("runPlan ended before the answer: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	typeInto(t, master, helloReply+"\x1b[?62c")
	ended(t, done, 500*time.Millisecond)
	if n, err := unix.Poll([]unix.PollFd{{Fd: int32(slave.Fd()), Events: unix.POLLIN}}, 100); err != nil || n != 0 {
		t.Errorf("the answer was left for the shell (%d, %v)", n, err)
	}
}

func TestCtrlCDoesNotWaitLongForAnAnswerThatNeverComes(t *testing.T) {
	master, _ := panePty(t)
	done := startRunPlan(resume.New(io.Discard))
	readUntil(t, master, helloSent)
	typeInto(t, master, "\x03")
	ended(t, done, ctrlCGrace+2*time.Second)
}

// The reconnect the running Pane uses, on a pty.
func TestTheReconnectDropsWhatWasTyped(t *testing.T) {
	master, _ := panePty(t)
	type result struct {
		session paneSession
		err     error
	}
	done := make(chan result, 1)
	go func() {
		session, _, err := connectPane(false)(context.Background())
		done <- result{session, err}
	}()
	readUntil(t, master, helloSent)
	typeInto(t, master, "q\x03"+helloReply)
	// The surface is opened on the same pty, which has to be read for that to finish.
	go func() { _, _ = io.Copy(io.Discard, master) }()
	var got result
	select {
	case got = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("no reconnect")
	}
	if got.err != nil {
		t.Fatal(got.err)
	}
	defer got.session.Close()
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if in, err := got.session.Next(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("input queued during the wait reached the Pane: %#v, %v", in, err)
	}
}

// standInTmux puts a tmux on PATH that runs script.
func standInTmux(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMUX", "/tmp/stand-in,1,0")
	t.Setenv("TMUX_PANE", "%1")
}

func TestASlowTmuxDoesNotCostThePane(t *testing.T) {
	for name, tt := range map[string]struct {
		script string
		want   error
	}{
		"slower than the SDK's limit": {"sleep 0.7; echo 1", nil},
		"failing":                     {"exit 1", tern.ErrUnsupported},
		"missing":                     {"", tern.ErrUnsupported},
		// The terminal's Ctrl+C must not reach tmux and end it before tern-kata has heard it.
		"in a process group of its own": {`[ "$(ps -o pgid= $$ | tr -d ' ')" = "$$" ] && echo 1`, nil},
		"output held open by a child":   {"echo 1; sleep 1 &", nil},
	} {
		t.Run(name, func(t *testing.T) {
			clearTerminalEnv(t)
			standInTmux(t, tt.script)
			if tt.script == "" {
				t.Setenv("PATH", t.TempDir())
			}
			out := &ternOutput{}
			opts, w, _ := pipeOptions(t, out)
			out.onHello = func() { typeInto(t, w, helloReply) }
			session, err := connectTern(context.Background(), opts, startInterrupts(t))
			if session != nil {
				defer session.Close()
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

// loggingTmux is a stand-in tmux that notes each command and then runs script.
func loggingTmux(t *testing.T, script string) (commands func() string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "commands")
	standInTmux(t, "echo \"$*\" >> '"+log+"'\n"+script)
	return func() string {
		text, _ := os.ReadFile(log)
		return string(text)
	}
}

func waitForCommand(t *testing.T, commands func() string, want string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(commands(), want); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Errorf("tmux was not asked %q: %q", want, commands())
			return
		}
	}
}

// patientUndo gives a stand-in tmux that has to note the command it undoes with longer to start than the SDK's limit.
func patientUndo(t *testing.T, limit time.Duration) {
	t.Helper()
	was := tmuxUndoWait
	tmuxUndoWait = limit
	t.Cleanup(func() { tmuxUndoWait = was })
}

const titlesRestored = "set-option -pu -t %1 allow-set-title\n"

func TestAStopEndsAHungTmuxAtOnce(t *testing.T) {
	clearTerminalEnv(t)
	commands := loggingTmux(t, "exec sleep 30")
	opts, _, _ := pipeOptions(t, &ternOutput{})
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	stopped := make(chan time.Time, 1)
	go func() {
		waitForCommand(t, commands, "show-options")
		stopped <- time.Now()
		stop()
	}()
	if _, err := connectTern(ctx, opts, startInterrupts(t)); !errors.Is(err, errWaitStopped) {
		t.Fatalf("err = %v, want errWaitStopped", err)
	}
	if took := time.Since(<-stopped); took > 2*time.Second {
		t.Errorf("the hung tmux held the stop up for %v", took)
	}
}

// tmux may have turned the titles off before the command that asked for it was cut short.
func TestCtrlCWhileTmuxTurnsTitlesOffTurnsThemBackOn(t *testing.T) {
	clearTerminalEnv(t)
	patientUndo(t, 10*time.Second)
	commands := loggingTmux(t, `case "$*" in *" off") exec sleep 30;; *) echo 1;; esac`)
	opts, w, _ := pipeOptions(t, &ternOutput{})
	pressed := make(chan time.Time, 1)
	go func() {
		waitForCommand(t, commands, "allow-set-title off")
		pressed <- time.Now()
		typeInto(t, w, "\x03")
	}()
	if _, err := connectTern(context.Background(), opts, startInterrupts(t)); !errors.Is(err, errCtrlC) {
		t.Fatalf("err = %v, want errCtrlC", err)
	}
	if took := time.Since(<-pressed); took > 2*time.Second {
		t.Errorf("the hung tmux held Ctrl+C up for %v", took)
	}
	if got := commands(); !strings.HasSuffix(got, titlesRestored) {
		t.Errorf("tmux was asked %q, want the titles restored last", got)
	}
}

func TestCtrlCWhileWaitingForTheHelloInTmuxTurnsTitlesBackOn(t *testing.T) {
	clearTerminalEnv(t)
	patientUndo(t, 10*time.Second)
	commands := loggingTmux(t, "echo 1")
	out := &ternOutput{}
	opts, w, _ := pipeOptions(t, out)
	out.onHello = func() { typeInto(t, w, "\x03") }
	if _, err := connectTern(context.Background(), opts, startInterrupts(t)); !errors.Is(err, errCtrlC) {
		t.Fatalf("err = %v, want errCtrlC", err)
	}
	if got := commands(); !strings.HasSuffix(got, titlesRestored) {
		t.Errorf("tmux was asked %q, want the titles restored last", got)
	}
}

func TestAHungTmuxDoesNotHoldUpClosingTheSession(t *testing.T) {
	clearTerminalEnv(t)
	patientUndo(t, 2*time.Second)
	commands := loggingTmux(t, `case "$*" in *-pu*) exec sleep 30;; *) echo 1;; esac`)
	out := &ternOutput{}
	opts, w, _ := pipeOptions(t, out)
	out.onHello = func() { typeInto(t, w, helloReply) }
	session, err := connectTern(context.Background(), opts, startInterrupts(t))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	session.Close()
	if took := time.Since(start); took > paneHelloWait-time.Second {
		t.Errorf("Close took %v", took)
	}
	if got := commands(); !strings.HasSuffix(got, titlesRestored) {
		t.Errorf("tmux was asked %q, want the titles restored last", got)
	}
}

// Each command answers within the limit, both together do not.
func TestTheTmuxCommandsShareOneLimit(t *testing.T) {
	clearTerminalEnv(t)
	standInTmux(t, `case "$*" in *" off") exec sleep 30;; show*) sleep 3; echo 1;; esac`)
	opts, _, _ := pipeOptions(t, &ternOutput{})
	start := time.Now()
	if _, err := connectTern(context.Background(), opts, startInterrupts(t)); !errors.Is(err, tern.ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
	if took := time.Since(start); took > paneHelloWait+2*time.Second {
		t.Errorf("tmux held the start up for %v", took)
	}
}

// inChild runs the running test again in its own process, so that a signal that is not heard ends that one; it reports
// whether this is that process.
func inChild(t *testing.T) bool {
	t.Helper()
	if os.Getenv("TERN_KATA_TEST_CHILD") != "" {
		return true
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1")
	cmd.Env = append(os.Environ(), "TERN_KATA_TEST_CHILD=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return false
}

// Before the terminal is raw Ctrl+C is a signal. The stand-in tmux sends it, so it arrives while tmux is asked.
func TestAnInterruptWhileTmuxIsAskedEndsAStartAtOnce(t *testing.T) {
	if !inChild(t) {
		return
	}
	clearTerminalEnv(t)
	standInTmux(t, "kill -INT $PPID; exec sleep 30")
	opts, _, _ := pipeOptions(t, &ternOutput{})
	start := time.Now()
	if _, err := connectTern(context.Background(), opts, startInterrupts(t)); !errors.Is(err, errCtrlC) {
		t.Fatalf("err = %v, want errCtrlC", err)
	}
	// No hello is out, so there is no answer to wait for.
	if took := time.Since(start); took >= ctrlCGrace {
		t.Errorf("took %v", took)
	}
}

// From the editor until the Pane is back, a SIGINT is dropped: it may have been meant for the editor.
func TestAnInterruptOnTheWayBackFromTheEditorIsDropped(t *testing.T) {
	for name, tt := range map[string]struct{ editor, tmux string }{
		// The editor must still die of the signal itself: ignoring it would be inherited.
		"as the editor exits": {editor: `sh -c 'kill -INT $$' && exit 1; printf edited > "$1"; kill -INT $PPID`},
		"while tmux is asked": {editor: `printf edited > "$1"`, tmux: `case "$*" in show*) kill -INT $PPID; sleep 0.2;; esac; echo 1`},
	} {
		t.Run(strings.ReplaceAll(name, " ", "_"), func(t *testing.T) {
			if !inChild(t) {
				return
			}
			clearTerminalEnv(t)
			t.Setenv("TMPDIR", t.TempDir())
			t.Setenv("EDITOR", "x")
			if tt.tmux != "" {
				standInTmux(t, tt.tmux)
			}
			reconnect := func(ctx context.Context) (paneSession, paneSurface, error) {
				if tt.tmux == "" {
					return stubSession{}, stubSurface{}, nil
				}
				out := &ternOutput{}
				opts, w, _ := pipeOptions(t, out)
				out.onHello = func() { typeInto(t, w, helloReply) }
				session, err := connectTern(ctx, opts, nil)
				if err != nil {
					return nil, nil, err
				}
				t.Cleanup(func() { session.Close() })
				return session, stubSurface{}, nil
			}
			term := newTerminal(context.Background(), stubSession{}, stubSurface{}, reconnect, ttyRows{})
			defer term.stopInput()
			got, err := editInTerminal(term, model.OpenDraftEditor{Text: "original"}, func(_, file string) *exec.Cmd {
				return exec.Command("sh", "-c", tt.editor, "fake", file)
			})
			if err != nil || got.Err != nil || got.Text != "edited" {
				t.Fatalf("got %q, %v, %v; want the edit", got.Text, got.Err, err)
			}
		})
	}
}

// A Ctrl+C or a stop before the hello is written sends none: there is then no answer to reach the shell.
func TestAWaitThatEndsBeforeTheHelloSendsNone(t *testing.T) {
	for name, tt := range map[string]struct {
		end  func(interrupts chan<- os.Signal, stop context.CancelFunc)
		want error
	}{
		"ctrl+c": {func(interrupts chan<- os.Signal, _ context.CancelFunc) {
			interrupts <- os.Interrupt
			// Taken only once the first has been acted on.
			interrupts <- os.Interrupt
		}, errCtrlC},
		"a stop signal": {func(_ chan<- os.Signal, stop context.CancelFunc) { stop() }, errWaitStopped},
	} {
		t.Run(name, func(t *testing.T) {
			clearTerminalEnv(t)
			out := &ternOutput{}
			opts, _, _ := pipeOptions(t, out)
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			interrupts := make(chan os.Signal)
			// The terminal is made raw before the hello is written.
			opts.MakeRaw = func() (func() error, error) {
				tt.end(interrupts, stop)
				return func() error { return nil }, nil
			}
			if _, err := connectTern(ctx, opts, interrupts); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if len(out.seen) != 0 {
				t.Errorf("written after the wait ended: %q", out.seen)
			}
		})
	}
}

// Closing a session whose hello was refused still has to give tmux its titles back, though the wait is over.
func TestARefusedHelloStillLetsTmuxBeUndone(t *testing.T) {
	clearTerminalEnv(t)
	patientUndo(t, 10*time.Second)
	commands := loggingTmux(t, "echo 1")
	waiting, stop := context.WithCancel(context.Background())
	stop()
	hello := &helloWriter{w: io.Discard, waiting: waiting}
	var opts tern.Options
	paneTmux(waiting, hello, &opts)
	if _, err := hello.Write([]byte("hello")); !errors.Is(err, errHelloRefused) {
		t.Fatalf("err = %v, want the hello refused", err)
	}
	if _, err := opts.RunTmux("set-option", "-pu", "-t", "%1", "allow-set-title"); err != nil || commands() != titlesRestored {
		t.Errorf("%v, tmux was asked %q", err, commands())
	}
}

// Where Ctrl+C is an interrupt, a start holds it back from the Pane's stop signals, and not a moment longer.
func TestAStartHoldsTheStopGateOnlyWhileItWaits(t *testing.T) {
	clearTerminalEnv(t)
	real := paneGate
	paneGate = &handoffGate{ignored: []os.Signal{os.Interrupt}}
	t.Cleanup(func() { paneGate = real })
	out := &ternOutput{}
	opts, w, _ := pipeOptions(t, out)
	held := false
	out.onHello = func() {
		held = paneGate.drops(os.Interrupt)
		typeInto(t, w, helloReply)
	}
	session, err := connectTern(context.Background(), opts, startInterrupts(t))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if !held || paneGate.drops(os.Interrupt) {
		t.Errorf("held while waiting: %v, still dropping after: %v", held, paneGate.drops(os.Interrupt))
	}
}

// An earlier program can leave the kitty keyboard protocol on, and Tern may never answer.
func TestAKittyCtrlCEndsAStartThatGetsNoHello(t *testing.T) {
	clearTerminalEnv(t)
	out := &ternOutput{}
	opts, w, _ := pipeOptions(t, out)
	opts.Timeout = 3 * time.Second
	// With Num Lock on.
	out.onHello = func() { typeInto(t, w, "\x1b[99;133u") }
	if _, err := connectTern(context.Background(), opts, startInterrupts(t)); !errors.Is(err, errCtrlC) {
		t.Fatalf("err = %v, want errCtrlC", err)
	}
}

func TestKittyCtrlCIsFoundWhateverTheLockKeys(t *testing.T) {
	for typed, want := range map[string]bool{
		"\x1b[99;5u":              true,
		"\x1b[99;69u":             true, // Caps Lock
		"\x1b[99;133u":            true, // Num Lock
		"\x1b[99;5:1u":            true,
		"\x1b[99;197:2u":          true,
		"q\x1b[99;5:3u\x1b[99;5u": true,
		"\x1b[99;5:3u":            false, // released
		"\x1b[99;129u":            false, // Num Lock, no Ctrl
		"\x1b[99;3u":              false,
		"\x1b[99;5":               false,
		"\x1b[99u":                false,
	} {
		if got := kittyCtrlC([]byte(typed)); got != want {
			t.Errorf("kittyCtrlC(%q) = %v, want %v", typed, got, want)
		}
	}
}

// An interrupt that comes as the gate opens is not dropped, so it may end the Pane's context too; the last look still has it.
func TestAnInterruptAsTheGateOpensIsStillRead(t *testing.T) {
	gate := &handoffGate{ignored: []os.Signal{os.Interrupt}}
	release := gate.holdWithoutGrace()
	interrupts := make(chan os.Signal, 1)
	pressed := 0
	heard := readInterrupts(interrupts, func() { pressed++ }, func() {
		release()
		if !gate.drops(os.Interrupt) {
			interrupts <- os.Interrupt
		}
	})
	heard()
	if pressed != 1 {
		t.Errorf("heard %d interrupts, want 1", pressed)
	}
}

// A stop signal at the reconnect, or just after it, ends the Pane before it takes the text, so the file stays.
func TestAStopAtTheReconnectKeepsTheDraft(t *testing.T) {
	for name, succeeds := range map[string]bool{"during the wait": false, "just after it": true} {
		t.Run(name, func(t *testing.T) {
			clearTerminalEnv(t)
			t.Setenv("TMPDIR", t.TempDir())
			t.Setenv("EDITOR", "x")
			stderr, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
			if err != nil {
				t.Fatal(err)
			}
			real := os.Stderr
			os.Stderr = stderr
			t.Cleanup(func() { os.Stderr = real; stderr.Close() })
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			reconnect := func(ctx context.Context) (paneSession, paneSurface, error) {
				if succeeds {
					stop()
					return stubSession{}, stubSurface{}, nil
				}
				out := &ternOutput{}
				opts, _, _ := pipeOptions(t, out)
				out.onHello = stop
				_, err := connectTern(ctx, opts, nil)
				return nil, nil, err
			}
			term := newTerminal(ctx, stubSession{}, stubSurface{}, reconnect, ttyRows{})
			_, err = editInTerminal(term, model.OpenDraftEditor{Text: "original"}, func(_, file string) *exec.Cmd {
				return exec.Command("sh", "-c", `printf edited > "$1"`, "fake", file)
			})
			if succeeds && err != nil || !succeeds && !errors.Is(err, errWaitStopped) {
				t.Fatalf("err = %v", err)
			}
			files, _ := filepath.Glob(filepath.Join(os.TempDir(), "tern-kata-Draft-*.md"))
			printed, _ := os.ReadFile(stderr.Name())
			if len(files) != 1 || !strings.Contains(string(printed), "stopped before the Pane took your edit; your edited Draft is kept in "+files[0]) {
				t.Fatalf("Draft files %v, stderr %q; want the edited Draft kept and named", files, printed)
			}
		})
	}
}

// The window half leaves a Pane's hello this long before it counts the surface's time.
func TestTheRelayWatchCoversTheHelloWait(t *testing.T) {
	source, err := os.ReadFile("../../panewatch.luau")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`HELLO_WAIT_MS = (\d+)`).FindSubmatch(source)
	if found == nil || string(found[1]) != strconv.FormatInt(paneHelloWait.Milliseconds(), 10) {
		t.Errorf("panewatch.luau has %q, want HELLO_WAIT_MS = %d", found, paneHelloWait.Milliseconds())
	}
}
