// Package gittest keeps a test that runs git away from the developer's own git configuration.
package gittest

import (
	"os"
	"path/filepath"
	"testing"
)

// sentinel names the test that has isolated git already, so a fixture that calls Isolate after the test did gets the same home.
const sentinel = "TERN_KATA_GITTEST_ISOLATED"

// Isolate points HOME, XDG_CONFIG_HOME and USERPROFILE at a fresh folder and keeps git from reading the system configuration, so that
// the developer's global git configuration (core.hooksPath, core.excludesFile, filters) does not reach a test, and clears the
// variables that carry configuration or a repository to every git command (GIT_CONFIG_PARAMETERS, GIT_CONFIG_COUNT, GIT_DIR). The
// gitconfig of the new home does not exist until the test writes it. It returns the home folder; a second call in the same test
// changes nothing and returns it again. A subtest that calls it gets a home of its own.
//
// The git runners of the worktree package read the environment when they are made (worktree.NewGit), so call it first.
func Isolate(t testing.TB) string {
	t.Helper()
	if os.Getenv(sentinel) == t.Name() {
		return os.Getenv("HOME")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv(sentinel, t.Name())
	// Settings that reach every git command through the environment, left by the developer's shell or by a hook that runs the tests.
	for _, key := range []string{"GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT", "GIT_DIR"} {
		t.Setenv(key, "")
		_ = os.Unsetenv(key)
	}
	return home
}
