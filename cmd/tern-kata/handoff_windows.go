//go:build windows

package main

import (
	"context"
	"os"
	"os/exec"
	"syscall"

	"github.com/stencil-hq/tern/sdk/go/tern"
	"golang.org/x/sys/windows"
	"golang.org/x/term"
)

func execKata(kata string, args, environ []string, actor string) error {
	return runChild(kata, append([]string{"tui"}, args...), childEnv(environ, actor, true))
}

// editorFileEnv carries the temp file's path to cmd, which expands %VAR% once and does not expand the value again, so a % in the
// path stays literal.
const editorFileEnv = "TERN_KATA_EDIT_FILE"

func editorCommand(editor, file string) *exec.Cmd {
	cmd := exec.Command("cmd")
	// cmd /c strips the outer quotes, so $EDITOR keeps its own arguments and the path stays quoted.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd /c "` + editor + ` "%` + editorFileEnv + `%""`}
	cmd.Env = append(os.Environ(), editorFileEnv+"="+file)
	return cmd
}

// paneInterrupt: a raw console still turns Ctrl+Break into an interrupt, which the SDK's own raw mode closed the session on; the
// Pane's raw mode leaves that to the Pane, which ends its loop and so closes the session.
var paneInterrupt = []os.Signal{os.Interrupt}

// paneInput leaves the SDK's own input, as its poll is not a Unix one, and puts the console in raw mode the way the SDK's own
// default does, so the interrupt is the Pane's to handle: the SDK's default would close the session on it, even one an editor
// the Pane handed the console to received. A terminate or an interrupt (paneStopSignals) ends the Pane's loop, which closes the
// session.
//
// The raw console keeps processed input until the session is there (paneWaiting), so that Ctrl+C during the wait is that
// interrupt.
func paneInput(opts *tern.Options) {
	in := int(os.Stdin.Fd())
	if !term.IsTerminal(in) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return
	}
	opts.MakeRaw = func() (func() error, error) { return rawWhileWaiting(windows.Handle(in)) }
}

// rawWhileWaiting puts console in raw mode with processed input left on; restore puts back the mode it had.
func rawWhileWaiting(console windows.Handle) (restore func() error, err error) {
	state, err := term.GetState(int(console))
	if err != nil {
		return nil, err
	}
	restore = func() error { return term.Restore(int(console), state) }
	if _, err = term.MakeRaw(int(console)); err == nil {
		err = setProcessedInput(console, true)
	}
	return restore, err
}

// setProcessedInput turns processed input, with which the console makes Ctrl+C an interrupt instead of a key, on or off.
func setProcessedInput(console windows.Handle, on bool) error {
	var mode uint32
	if err := windows.GetConsoleMode(console, &mode); err != nil {
		return err
	}
	if on {
		mode |= windows.ENABLE_PROCESSED_INPUT
	} else {
		mode &^= windows.ENABLE_PROCESSED_INPUT
	}
	return windows.SetConsoleMode(console, mode)
}

// paneWaiting adds nothing to ctx on Windows: Ctrl+C is an interrupt until connected turns processed input off, and ctx
// already ends on it (paneStopSignals), except where paneGate drops one that may have been the editor's.
func paneWaiting(ctx context.Context, _ *tern.Options) (waiting context.Context, cancel context.CancelFunc, connected func() error) {
	waiting, cancel = context.WithCancel(ctx)
	return waiting, cancel, func() error { return setProcessedInput(windows.Handle(os.Stdin.Fd()), false) }
}
