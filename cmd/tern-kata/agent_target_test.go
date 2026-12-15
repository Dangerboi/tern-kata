package main

import (
	"os"
	"path/filepath"
	"testing"
)

func brokenWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".kata.toml"), []byte("version = 1\n[project\nname ="), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}
