package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/data"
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

// resumeArgv is the command line Tern runs to restore the Pane: program and args with the daemon route the Pane runs on written as
// --env options, since Tern runs it without the user's shell, and `--as` from KATA_AUTHOR when args has none. Options the Pane
// carries itself are dropped from args and written again from the environment, so a restored Pane reports the same line. It
// reports false when the route cannot be carried safely (see data.CarriedPaneEnv), and the caller then clears the restore.
func resumeArgv(program string, args []string, lookup func(string) (string, bool), abs func(string) (string, error), home func() (string, error)) ([]string, bool) {
	pairs, ok := data.CarriedPaneEnv(lookup, abs, home)
	if !ok {
		return nil, false
	}
	flags := args
	if end := slices.Index(args, "--"); end >= 0 {
		flags = args[:end]
	}
	rest := make([]string, 0, len(args))
	hasAs := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if i >= len(flags) {
			rest = append(rest, arg)
			continue
		}
		switch {
		case arg == "--env":
			i++
		case strings.HasPrefix(arg, "--env="):
		default:
			if name, _, _ := strings.Cut(arg, "="); name == "--as" {
				hasAs = true
			}
			rest = append(rest, arg)
		}
	}
	argv := []string{program}
	for _, pair := range pairs {
		argv = append(argv, "--env", pair)
	}
	if author, _ := lookup("KATA_AUTHOR"); !hasAs && strings.TrimSpace(author) != "" {
		argv = append(argv, "--as="+author)
	}
	return append(argv, rest...), true
}

// resumeReporter is what reportResume needs of the terminal's reporter: the clear is the forced one, since a Pane Tern restored
// owns the record of the process it replaced.
type resumeReporter interface {
	Report(argv []string, cwd string)
	ClearInherited()
}

// reportResume reports the restore command to Tern, or removes the restore when the route cannot be carried safely: the default
// daemon would be the wrong one.
func reportResume(r resumeReporter, program string, args []string, cwd string, lookup func(string) (string, bool), abs func(string) (string, error), home func() (string, error)) {
	if argv, ok := resumeArgv(program, args, lookup, abs, home); ok {
		r.Report(argv, cwd)
		return
	}
	r.ClearInherited()
}
