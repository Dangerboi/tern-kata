package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// resumeProgram is the path Tern runs again to restore the Pane: the one it was started by, kept as a link when it was started
// through one (a version manager's or Homebrew's), since os.Executable gives the link's target, which an update removes.
func resumeProgram() string {
	if name := os.Args[0]; name != "" {
		if !strings.ContainsRune(name, filepath.Separator) && !strings.ContainsRune(name, '/') {
			if found, err := exec.LookPath(name); err == nil {
				name = found
			}
		}
		if abs, err := filepath.Abs(name); err == nil {
			if _, err := os.Stat(abs); err == nil {
				return abs
			}
		}
	}
	if exe, err := os.Executable(); err == nil {
		return exe
	}
	return "tern-kata"
}
