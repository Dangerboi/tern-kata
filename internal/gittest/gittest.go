// Package gittest keeps a test that runs git away from the developer's own git configuration.
package gittest

import (
	"os"
	"path/filepath"
	"testing"
)

// sentinel names the test that has isolated git already, so a fixture that calls Isolate after the test did gets the same home.
const sentinel = "TERN_KATA_GITTEST_ISOLATED"

// Isolate points HOME, XDG_CONFIG_HOME and USERPROFILE at a fresh folder and keeps git from reading the system configuration
// or any global one but <home>/.gitconfig, which does not exist until the test writes it. It returns the home folder; a second call
// in the same test changes nothing and returns it again. Subtests that call it get a home of their own.
func Isolate(t testing.TB) string {
	t.Helper()
	if os.Getenv(sentinel) == t.Name() {
		return os.Getenv("HOME")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	configOnly(t, home)
	return home
}

// Config is Isolate for a test whose HOME other code reads (the default kata home is <HOME>/.kata): git's configuration is isolated,
// HOME is left as the test set it.
func Config(t testing.TB) {
	t.Helper()
	if os.Getenv(sentinel) == t.Name() {
		return
	}
	configOnly(t, t.TempDir())
}

func configOnly(t testing.TB, home string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv(sentinel, t.Name())
}
