package data

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A .kata.toml that cannot be used is an error that names its file, whether it cannot be parsed or is of a version kata does not read.
func TestResolveBindingErrorsNameTheFile(t *testing.T) {
	for name, content := range map[string]string{"unparsable": "version = 1\n[project\nname =", "another version": "version = 2\n[project]\nname = \"demo\"\n"} {
		dir := t.TempDir()
		path := filepath.Join(dir, ".kata.toml")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := ResolveBinding(dir); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("%s: %v, want an error naming %s", name, err, path)
		}
	}
}
