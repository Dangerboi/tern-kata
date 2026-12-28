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
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/resume"
	"github.com/stencil-hq/tern/sdk/go/tern"
	"golang.org/x/sys/unix"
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

// What was typed while the Pane had nothing on screen must not act on it; what is typed afterwards is the Pane's, Ctrl+C
// included.
func TestKeysTypedWhileWaitingForTheHelloAreDropped(t *testing.T) {
	clearTerminalEnv(t)
	out := &ternOutput{}
	opts, w, _ := pipeOptions(t, out)
	out.onHello = func() { typeInto(t, w, "q\x1b[A pasted text\r"+helloReply) }
	session, err := connectTern(context.Background(), opts)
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

func TestCtrlCThatArrivesWithTheHelloEndsTheWait(t *testing.T) {
	clearTerminalEnv(t)
	out := &ternOutput{}
	opts, w, input := pipeOptions(t, out)
	out.onHello = func() { typeInto(t, w, helloReply) }
	// The hello is in and Connect can no longer be cancelled: the Ctrl+C is read before it returns.
	out.onModes = func() {
		typeInto(t, w, "\x03")
		<-input.ctrlC
	}
	session, err := connectTern(context.Background(), opts)
	if !errors.Is(err, errWaitStopped) {
		if session != nil {
			session.Close()
		}
		t.Fatalf("err = %v, want errWaitStopped", err)
	}
}

// runPlan on a pty that never answers the hello, as a person sees it. With no kata on PATH a fallback to kata tui comes back
// as an error.
func TestCtrlCOrAClosedTerminalEndsTheStartWithoutKataTUI(t *testing.T) {
	for name, end := range map[string]func(t *testing.T, master *os.File){
		"ctrl+c":          func(t *testing.T, master *os.File) { typeInto(t, master, "\x03") },
		"terminal closed": func(_ *testing.T, master *os.File) { master.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			clearTerminalEnv(t)
			t.Setenv("PATH", t.TempDir())
			master, slave := openPty(t)
			stdin, stdout := os.Stdin, os.Stdout
			os.Stdin, os.Stdout = slave, slave
			t.Cleanup(func() { os.Stdin, os.Stdout = stdin, stdout })
			done := make(chan error, 1)
			go func() { done <- runPlan(LaunchPlan{}, resume.New(io.Discard)) }()
			// The hello is out once the terminal is raw and the Pane waits.
			var seen []byte
			chunk := make([]byte, 4096)
			fds := []unix.PollFd{{Fd: int32(master.Fd()), Events: unix.POLLIN}}
			for deadline := time.Now().Add(5 * time.Second); !bytes.Contains(seen, []byte("\x1b_tsp;")); {
				if time.Now().After(deadline) {
					t.Fatalf("no hello: %q", seen)
				}
				if n, _ := unix.Poll(fds, 10); n > 0 {
					n, err := unix.Read(int(master.Fd()), chunk)
					if err != nil {
						t.Fatal(err)
					}
					seen = append(seen, chunk[:n]...)
				}
			}
			end(t, master)
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("runPlan = %v, want a clean end", err)
				}
			case <-time.After(2 * paneHelloWait):
				t.Fatal("runPlan still running")
			}
		})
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
	} {
		t.Run(name, func(t *testing.T) {
			clearTerminalEnv(t)
			standInTmux(t, tt.script)
			out := &ternOutput{}
			opts, w, _ := pipeOptions(t, out)
			out.onHello = func() { typeInto(t, w, helloReply) }
			session, err := connectTern(context.Background(), opts)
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
	if _, err := connectTern(ctx, opts); !errors.Is(err, errWaitStopped) {
		t.Fatalf("err = %v, want errWaitStopped", err)
	}
	if took := time.Since(<-stopped); took > 2*time.Second {
		t.Errorf("the hung tmux held the stop up for %v", took)
	}
}

// tmux may have turned the titles off before the command that asked for it was cut short.
func TestCtrlCWhileTmuxTurnsTitlesOffTurnsThemBackOn(t *testing.T) {
	clearTerminalEnv(t)
	commands := loggingTmux(t, `case "$*" in *" off") exec sleep 30;; *) echo 1;; esac`)
	opts, w, _ := pipeOptions(t, &ternOutput{})
	pressed := make(chan time.Time, 1)
	go func() {
		waitForCommand(t, commands, "allow-set-title off")
		pressed <- time.Now()
		typeInto(t, w, "\x03")
	}()
	if _, err := connectTern(context.Background(), opts); !errors.Is(err, errWaitStopped) {
		t.Fatalf("err = %v, want errWaitStopped", err)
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
	commands := loggingTmux(t, "echo 1")
	out := &ternOutput{}
	opts, w, _ := pipeOptions(t, out)
	out.onHello = func() { typeInto(t, w, "\x03") }
	if _, err := connectTern(context.Background(), opts); !errors.Is(err, errWaitStopped) {
		t.Fatalf("err = %v, want errWaitStopped", err)
	}
	if got := commands(); !strings.HasSuffix(got, titlesRestored) {
		t.Errorf("tmux was asked %q, want the titles restored last", got)
	}
}

func TestAHungTmuxDoesNotHoldUpClosingTheSession(t *testing.T) {
	clearTerminalEnv(t)
	commands := loggingTmux(t, `case "$*" in *-pu*) exec sleep 30;; *) echo 1;; esac`)
	out := &ternOutput{}
	opts, w, _ := pipeOptions(t, out)
	out.onHello = func() { typeInto(t, w, helloReply) }
	session, err := connectTern(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	session.Close()
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("Close took %v", took)
	}
	if got := commands(); !strings.HasSuffix(got, titlesRestored) {
		t.Errorf("tmux was asked %q, want the titles restored last", got)
	}
}

// Before the terminal is raw Ctrl+C is a signal, and a slow tmux keeps the start there for a while.
func TestAnInterruptWhileTmuxIsAskedEndsTheWait(t *testing.T) {
	clearTerminalEnv(t)
	asked := filepath.Join(t.TempDir(), "asked")
	standInTmux(t, "touch '"+asked+"'; sleep 0.3; echo 1")
	// Keeps the test binary alive if nothing else listens.
	own := make(chan os.Signal, 1)
	signal.Notify(own, os.Interrupt)
	defer signal.Stop(own)
	out := &ternOutput{}
	opts, w, _ := pipeOptions(t, out)
	out.onHello = func() { typeInto(t, w, helloReply) }
	done := make(chan error, 1)
	go func() {
		session, err := connectTern(context.Background(), opts)
		if session != nil {
			session.Close()
		}
		done <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, err := os.Stat(asked); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("tmux was not asked")
		}
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, errWaitStopped) {
		t.Fatalf("err = %v, want errWaitStopped", err)
	}
}

func TestCtrlCWhileReconnectingAfterTheEditorKeepsTheDraft(t *testing.T) {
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
	reconnect := func(ctx context.Context) (paneSession, paneSurface, error) {
		out := &ternOutput{}
		opts, w, _ := pipeOptions(t, out)
		opts.Timeout = time.Second
		out.onHello = func() { typeInto(t, w, "\x03") }
		_, err := connectTern(ctx, opts)
		return nil, nil, err
	}
	term := newTerminal(context.Background(), stubSession{}, stubSurface{}, reconnect, ttyRows{})
	_, err = editInTerminal(term, model.OpenDraftEditor{Text: "original"}, func(_, file string) *exec.Cmd {
		return exec.Command("sh", "-c", `printf edited > "$1"`, "fake", file)
	})
	if !errors.Is(err, errWaitStopped) {
		t.Fatalf("err = %v, want errWaitStopped", err)
	}
	files, _ := filepath.Glob(filepath.Join(os.TempDir(), "tern-kata-Draft-*.md"))
	printed, _ := os.ReadFile(stderr.Name())
	if len(files) != 1 || !strings.Contains(string(printed), "stopped before the Pane was back; your edited Draft is kept in "+files[0]) {
		t.Fatalf("Draft files %v, stderr %q; want the edited Draft kept and named", files, printed)
	}
}
