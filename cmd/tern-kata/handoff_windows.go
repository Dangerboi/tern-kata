//go:build windows

package main

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/stencil-hq/tern-sdk/go/tern"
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
// default does. Raw mode set by the caller is what lets the SDK write through paneOut. What the SDK's default does besides,
// closing the session on a signal, the Pane does itself: a terminate or an interrupt (paneStopSignals) ends its loop, which
// closes the session.
func paneInput(opts *tern.Options) {
	in := int(os.Stdin.Fd())
	if !term.IsTerminal(in) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return
	}
	opts.MakeRaw = func() (func() error, error) {
		state, err := term.GetState(in)
		if err != nil {
			return nil, err
		}
		restore := func() error { return term.Restore(in, state) }
		_, err = term.MakeRaw(in)
		return restore, err
	}
}
