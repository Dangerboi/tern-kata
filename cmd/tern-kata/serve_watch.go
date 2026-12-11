package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.kenn.io/kit/consolewindow"
	"os/exec"

	"github.com/Dangerboi/tern-kata/internal/data/ompext"
)

// A serve runs the binary it was started from for as long as it lives, and a client that finds no serve starts the one at
// that path again. So when the file there is replaced (an update, a reinstall, another build), serve stops and the client's
// next start runs the new one.

// serveWatchEvery is how often serve looks at its binary.
var serveWatchEvery = 10 * time.Second

// serveBinary resolves the path serve watches, once at start: the path serve was run as, since os.Executable names a deleted
// file once an update replaced the running one.
var serveBinary = func() (string, error) {
	if path := resumeProgram(); filepath.IsAbs(path) {
		return path, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// serveProbe reports whether the program at path runs and names itself: `path --version` prints "tern-kata <version>" and
// exits 0.
var serveProbe = func(ctx context.Context, path string) bool {
	ctx, cancel := context.WithTimeout(ctx, ompext.VersionRunTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.WaitDelay = ompext.KataRunWaitDelay
	consolewindow.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	name, version, ok := strings.Cut(strings.TrimSpace(string(out)), " ")
	return ok && name == "tern-kata" && version != "" && !strings.ContainsAny(version, " \n")
}

// watchBinary takes the identity of the file at path now and returns a channel that closes once the file there is another
// one (a different file, size or modification time) and probe says the new one runs. A missing file, or one probe refuses,
// is tried again at the next tick; ctx ends the watch.
func watchBinary(ctx context.Context, path string, every time.Duration, probe func(context.Context, string) bool) <-chan struct{} {
	replaced := make(chan struct{})
	start, err := os.Stat(path)
	if err != nil {
		return replaced
	}
	go func() {
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			now, err := os.Stat(path)
			if err != nil || sameBinary(start, now) {
				continue
			}
			if probe(ctx, path) {
				close(replaced)
				return
			}
		}
	}()
	return replaced
}

func sameBinary(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
