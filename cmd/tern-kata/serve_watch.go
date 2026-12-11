package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/Dangerboi/tern-kata/internal/data"
)

// A serve runs the binary it was started from for as long as it lives, and a client that finds no serve starts the one at
// that path again. So when the file there is replaced (an update, a reinstall, another build), serve stops and the client's
// next start runs the new one.

// serveWatchEvery is how often serve looks at its binary.
var serveWatchEvery = 10 * time.Second

// serveBinary resolves the path serve watches, once at start: the path serve was run as (resumeProgram), since os.Executable
// names a deleted file once an update replaced the running one.
var serveBinary = func() (string, error) {
	path := resumeProgram()
	if !filepath.IsAbs(path) {
		return "", errors.New("the path serve runs from is unknown")
	}
	return path, nil
}

// serveImageGone reports whether the running image has been unlinked; see runningImageGone.
var serveImageGone = runningImageGone

// serveProbe reports whether the program at path runs and names itself: `path --version` prints "tern-kata <version>" and
// exits 0.
var serveProbe = func(ctx context.Context, path string) bool {
	_, err := data.TernKataVersion(ctx, path)
	return err == nil
}

// watchBinary returns a channel that closes once the file at path is not start (a different file, size or modification time),
// or gone says the running image was unlinked, and probe says the file at path runs. A missing file, or one probe refuses, is
// tried again at the next tick; ctx ends the watch.
func watchBinary(ctx context.Context, path string, start os.FileInfo, gone func() bool, every time.Duration, probe func(context.Context, string) bool) <-chan struct{} {
	replaced := make(chan struct{})
	// Windows reads a file's identity lazily, at the first comparison; read it now, while the file is the one that started.
	os.SameFile(start, start)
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
			if !gone() && (err != nil || sameBinary(start, now)) {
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
