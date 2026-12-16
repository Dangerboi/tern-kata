package data

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A folder reached through a directory junction (the reparse tag a volume mount point shares) is bound like any other: Go's own
// filepath.EvalSymlinks refuses every path below a junction with "The system cannot find the path specified".
func TestResolveBindingBelowAJunction(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "volume")
	repo := filepath.Join(target, "git", "workbay")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".kata.toml"), []byte("version = 1\n\n[project]\nname = \"work\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "Development")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	project, root, err := ResolveBinding(filepath.Join(link, "git", "workbay"))
	if err != nil {
		t.Fatalf("ResolveBinding below a junction: %v", err)
	}
	if project != "work" || root != filepath.Join(link, "git", "workbay") {
		t.Fatalf("ResolveBinding = %q, %q; want work, %s", project, root, filepath.Join(link, "git", "workbay"))
	}
}
