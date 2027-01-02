package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/resume"
	"golang.org/x/sys/unix"
)

// raiseSignal sends sig to this thread, where it is handled before the call returns: a process that does not catch it is
// gone, and one that does has it in the runtime's queue, not yet with its listeners.
func raiseSignal(t *testing.T, sig unix.Signal) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := unix.Tgkill(os.Getpid(), unix.Gettid(), sig); err != nil {
		t.Error(err)
	}
}

func raiseInterrupt(t *testing.T) {
	t.Helper()
	raiseSignal(t, unix.SIGINT)
}

// flow stops the terminal's output, so that a write to it blocks, or starts it again.
func flow(t *testing.T, terminal *os.File, action int) {
	t.Helper()
	if err := unix.IoctlSetInt(int(terminal.Fd()), unix.TCXONC, action); err != nil {
		t.Fatal(err)
	}
}

// Ctrl+C held or repeated at a start: what the first press ended still has its record to clear and its exit to make, with
// the terminal no longer raw, where the next press is SIGINT.
func TestRepeatedCtrlCAtTheStartStillEndsItCleanly(t *testing.T) {
	if !inChild(t) {
		return
	}
	master, slave := panePty(t)
	records, terminal := openPty(t)
	t.Setenv("OSC7577_TOKEN", "abcdefghijklmnopqrstuv")
	reporter := resume.New(terminal)
	// Holds the record's write until the output starts again.
	flow(t, terminal, unix.TCOOFF)
	done := startRunPlan(reporter)
	readUntil(t, master, helloSent)
	typeInto(t, master, "\x03\x03\x03")
	// The terminal is cooked again once the start has closed its session.
	for deadline := time.Now().Add(ctrlCGrace + 5*time.Second); ; time.Sleep(time.Millisecond) {
		mode, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
		if err != nil {
			t.Fatal(err)
		}
		if mode.Lflag&unix.ICANON != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the start did not end")
		}
	}
	for range 3 {
		raiseInterrupt(t)
	}
	select {
	case err := <-done:
		t.Fatalf("runPlan ended with its record unwritten: %v", err)
	default:
	}
	flow(t, terminal, unix.TCOON)
	readUntil(t, records, "clear=1")
	ended(t, done, time.Second)
	// Until the process has exited.
	raiseInterrupt(t)
}

// An interrupt raised just before the Pane is drawn has not reached the channel yet, and still ends the start.
func TestAnInterruptOnItsWayIsNotLostAsTheStartIsDrawn(t *testing.T) {
	// Keeps SIGINT caught once stopHearing has given its channel back.
	own := make(chan os.Signal, 1)
	signal.Notify(own, os.Interrupt)
	defer signal.Stop(own)
	for round := range 50 {
		interrupts := startInterrupts(t)
		raiseInterrupt(t)
		if !stopHearing(interrupts) {
			t.Fatalf("round %d: the interrupt was lost", round)
		}
	}
}

// waitForCall returns once a goroutine is inside all of calls.
func waitForCall(t *testing.T, calls ...string) {
	t.Helper()
	stacks := make([]byte, 1<<20)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		for goroutine := range strings.SplitSeq(string(stacks[:runtime.Stack(stacks, true)]), "\n\n") {
			inside := 0
			for _, call := range calls {
				if strings.Contains(goroutine, call) {
					inside++
				}
			}
			if inside == len(calls) {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("nothing inside %v", calls)
		}
	}
}

// waitForReturn returns once no goroutine is inside call.
func waitForReturn(t *testing.T, call string) {
	t.Helper()
	stacks := make([]byte, 1<<20)
	for deadline := time.Now().Add(5 * time.Second); strings.Contains(string(stacks[:runtime.Stack(stacks, true)]), call); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("still inside %s", call)
		}
	}
}

// standInKata puts a kata on PATH that says it opened and ends with status 7: a fallback replaces this process with it.
func standInKata(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kata"), []byte("#!/bin/sh\necho kata tui opened\nexit 7\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// blockedRecord is a restored Pane's reporter whose record cannot be written until written is called.
func blockedRecord(t *testing.T) (reporter *resume.Reporter, written func()) {
	t.Helper()
	records, terminal := openPty(t)
	t.Setenv("OSC7577_TOKEN", "abcdefghijklmnopqrstuv")
	reporter = resume.New(terminal)
	flow(t, terminal, unix.TCOOFF)
	return reporter, func() {
		t.Helper()
		flow(t, terminal, unix.TCOON)
		readUntil(t, records, "clear=1")
	}
}

// endsDespiteAnother presses Ctrl+C again while a start that ended is writing its record, and wants it to end cleanly.
func endsDespiteAnother(t *testing.T, done <-chan error, written func()) {
	t.Helper()
	waitForCall(t, "resume.(*Reporter).ClearInherited")
	raiseInterrupt(t)
	written()
	ended(t, done, time.Second)
}

// Ctrl+C after the wait for Tern is over and before the Pane is drawn ends the start, and another does not kill what is
// left of it.
func TestCtrlCBeforeThePaneIsDrawnEndsTheStart(t *testing.T) {
	if !inChild(t) {
		return
	}
	master, _ := panePty(t)
	// Holds the start where it reads kata's config, after the wait for Tern.
	home := t.TempDir()
	config := filepath.Join(home, "config.toml")
	if err := unix.Mkfifo(config, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KATA_HOME", home)
	reporter, written := blockedRecord(t)
	done := startRunPlan(reporter)
	readUntil(t, master, helloSent)
	typeInto(t, master, helloReply)
	go func() { _, _ = io.Copy(io.Discard, master) }()
	// Without O_NONBLOCK the open would wait for good on a start that ended before it read the config.
	var held *os.File
	var err error
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		held, err = os.OpenFile(config, os.O_WRONLY|unix.O_NONBLOCK, 0)
		if err == nil {
			break
		}
		if !errors.Is(err, unix.ENXIO) || time.Now().After(deadline) {
			t.Fatalf("the start did not read kata's config: %v", err)
		}
	}
	raiseInterrupt(t)
	held.Close()
	endsDespiteAnother(t, done, written)
}

// startAsTooOld starts runPlan with a Tern too old for the Pane and holds it at the line that says why kata tui opens:
// release lets it go on from there.
func startAsTooOld(t *testing.T, reporter *resume.Reporter) (done <-chan error, release func()) {
	t.Helper()
	master, _ := panePty(t)
	standInKata(t)
	lines, stderr := openPty(t)
	real := os.Stderr
	os.Stderr = stderr
	t.Cleanup(func() { os.Stderr = real })
	flow(t, stderr, unix.TCOOFF)
	done = startRunPlan(reporter)
	readUntil(t, master, helloSent)
	typeInto(t, master, strings.Replace(helloReply, `"term":"tern"`, `"term":"tern","ver":"1.0.0"`, 1))
	go func() { _, _ = io.Copy(io.Discard, master) }()
	waitForCall(t, "tern-kata.runPlan(", "fmt.Fprintf(")
	return done, func() {
		t.Helper()
		flow(t, stderr, unix.TCOON)
		readUntil(t, lines, "so kata tui opens instead")
	}
}

// The same where this Tern is too old for the Pane: the Ctrl+C keeps kata tui from opening.
func TestCtrlCAsATooOldTernFallsBackEndsTheStart(t *testing.T) {
	if !inChild(t) {
		return
	}
	reporter, written := blockedRecord(t)
	done, release := startAsTooOld(t, reporter)
	raiseInterrupt(t)
	release()
	endsDespiteAnother(t, done, written)
}

// A terminate or a hangup that ends the Pane's context before kata tui opens ends the start.
func TestAStopSignalBeforeKataTUIOpensEndsTheStart(t *testing.T) {
	if !inChild(t) {
		return
	}
	done, release := startAsTooOld(t, resume.New(io.Discard))
	const heard = "tern-kata.withGatedSignals.func"
	waitForCall(t, heard)
	raiseSignal(t, unix.SIGTERM)
	// It returns once it has ended the context.
	waitForReturn(t, heard)
	release()
	ended(t, done, time.Second)
}

// Once SIGINT is handed to kata tui it does what it does to any program: a Ctrl+C then is not caught and forgotten, with
// kata tui opening as if it had not been pressed.
func TestAnInterruptAsKataTUIOpensIsNotSwallowed(t *testing.T) {
	if os.Getenv("TERN_KATA_TEST_CHILD") == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1")
		cmd.Env = append(os.Environ(), "TERN_KATA_TEST_CHILD=1")
		out, err := cmd.CombinedOutput()
		exit, ok := errors.AsType[*exec.ExitError](err)
		if !ok || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGINT {
			t.Fatalf("ended with %v, want the interrupt\n%s", err, out)
		}
		return
	}
	master, slave := panePty(t)
	standInKata(t)
	standInTmux(t, "exit 1")
	t.Setenv("TERM_PROGRAM", "tern")
	// Holds the fallback at the title it writes before kata tui.
	flow(t, slave, unix.TCOOFF)
	done := startRunPlan(resume.New(io.Discard))
	waitForCall(t, "tern-kata.fallBack(")
	raiseInterrupt(t)
	flow(t, slave, unix.TCOON)
	readUntil(t, master, "\x07")
	t.Fatalf("still running: %v", <-done)
}

func TestAStopSignalAsKataTUIOpensIsNotSwallowed(t *testing.T) {
	if os.Getenv("TERN_KATA_TEST_CHILD") == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1")
		cmd.Env = append(os.Environ(), "TERN_KATA_TEST_CHILD=1")
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGTERM {
			t.Fatalf("ended with %v, want SIGTERM\n%s", err, out)
		}
		return
	}
	master, slave := panePty(t)
	standInKata(t)
	standInTmux(t, "exit 1")
	t.Setenv("TERM_PROGRAM", "tern")
	// Holds the fallback at the title it writes before kata tui.
	flow(t, slave, unix.TCOOFF)
	done := startRunPlan(resume.New(io.Discard))
	waitForCall(t, "tern-kata.fallBack(")
	raiseSignal(t, unix.SIGTERM)
	flow(t, slave, unix.TCOON)
	readUntil(t, master, "\x07")
	t.Fatalf("still running: %v", <-done)
}
