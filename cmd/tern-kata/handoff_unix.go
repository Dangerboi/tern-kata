//go:build !windows

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync/atomic"
	"syscall"

	"github.com/stencil-hq/tern/sdk/go/tern"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// paneInterrupt is empty on Unix: Ctrl+c in the raw terminal is a key, and the Pane has always set raw mode itself here.
var paneInterrupt []os.Signal

func execKata(kata string, args, environ []string, actor string) error {
	return syscall.Exec(kata, append([]string{"kata", "tui"}, args...), childEnv(environ, actor, false))
}

func editorCommand(editor, file string) *exec.Cmd {
	return exec.Command("sh", "-c", editor+" \"$1\"", "tern-kata-editor", file)
}

// ttyInput reads the terminal in short polls that retry when a signal interrupts them and ends once cancelled. The SDK reads
// an *os.File this way only when its one poll of the file at start succeeded; a signal that interrupts that poll (the Go runtime
// sends them to busy threads, so a loaded machine sees it) leaves a plain blocking read that nothing but a key can end, and
// Session.Close waits for that read, so the Pane never exits after q.
type ttyInput struct {
	f      *os.File
	closed atomic.Bool
	// wait is set while the Pane waits for Tern.
	wait atomic.Pointer[waitWatch]
}

// ttyPollMillis bounds how long Read takes to notice a cancel.
const ttyPollMillis = 10

// waitWatch is what Read reports while the Pane waits for Tern: Ctrl+C, a key in the raw terminal, and the end of the input.
type waitWatch struct{ ctrlC, ended func() }

func (t *ttyInput) Read(p []byte) (int, error) {
	n, err := t.read(p)
	if watch := t.wait.Load(); watch != nil {
		// The kitty form comes where an earlier program left that keyboard protocol on.
		if bytes.IndexByte(p[:n], ctrlC) >= 0 || kittyCtrlC(p[:n]) {
			watch.ctrlC()
		}
		if err != nil && !errors.Is(err, os.ErrClosed) {
			watch.ended()
		}
	}
	return n, err
}

// ctrlC is the byte Ctrl+C types in a raw terminal.
const ctrlC = 0x03

// kittyC starts the key c with modifiers or an event in the kitty keyboard protocol: ESC[99;<modifiers>[:<event>]u.
var kittyC = []byte("\x1b[99;")

// kittyCtrlC reports whether p holds Ctrl+C in that protocol. Modifiers is 1 plus their bits, of which 4 is Ctrl and the lock
// keys are others; event 3 is the key's release.
func kittyCtrlC(p []byte) bool {
	for {
		_, rest, found := bytes.Cut(p, kittyC)
		if !found {
			return false
		}
		params, _, ended := bytes.Cut(rest, []byte("u"))
		modifiers, event, _ := bytes.Cut(params, []byte(":"))
		if n, err := strconv.Atoi(string(modifiers)); ended && err == nil && (n-1)&4 != 0 && string(event) != "3" {
			return true
		}
		p = rest
	}
}

func (t *ttyInput) watchWait(watch *waitWatch) { t.wait.Store(watch) }

func (t *ttyInput) read(p []byte) (int, error) {
	fd := int(t.f.Fd())
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}} //nolint:gosec // G115: a file descriptor fits in int32
	for {
		if t.closed.Load() {
			return 0, os.ErrClosed
		}
		n, err := unix.Poll(fds, ttyPollMillis)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if n == 0 || fds[0].Revents&(unix.POLLIN|unix.POLLHUP|unix.POLLERR) == 0 {
			continue
		}
		n, err = unix.Read(fd, p)
		if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, io.EOF
		}
		return n, nil
	}
}

func (t *ttyInput) cancel() error {
	t.closed.Store(true)
	return nil
}

// paneWaiting has the Pane's input report Ctrl+C and its end while the Pane waits for Tern. connected is called once the
// session is there, and leaves both to the Pane again.
func paneWaiting(opts *tern.Options, pressed, ended func()) (connected func() error) {
	input, ok := opts.In.(interface{ watchWait(*waitWatch) })
	if !ok {
		return func() error { return nil }
	}
	input.watchWait(&waitWatch{ctrlC: pressed, ended: ended})
	return func() error {
		input.watchWait(nil)
		return nil
	}
}

// ownProcessGroup keeps the terminal's Ctrl+C from cmd, so it is tern-kata that decides what it ends.
func ownProcessGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// paneInput gives the SDK the interruptible input when stdin and stdout are terminals; otherwise the options stay as they are
// and Connect reports the terminal unsupported, as it does for any pipe.
func paneInput(opts *tern.Options) {
	in := int(os.Stdin.Fd())
	if !term.IsTerminal(in) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return
	}
	input := &ttyInput{f: os.Stdin}
	opts.In = input
	opts.CancelRead = input.cancel
	opts.MakeRaw = func() (func() error, error) {
		state, err := term.MakeRaw(in)
		if err != nil {
			return nil, err
		}
		return func() error { return term.Restore(in, state) }, nil
	}
}
