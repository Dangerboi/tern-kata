package worker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A secret file reached through a directory junction (the reparse tag a volume mount point shares) into kata's home is refused,
// written or not: filepath.EvalSymlinks fails below a junction, so a spelling comparison let it through.
func TestCredentialAliasFollowsAJunctionToKatasHome(t *testing.T) {
	kataHome := filepath.Join(t.TempDir(), "kata")
	if err := os.MkdirAll(kataHome, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KATA_HOME", kataHome)
	t.Setenv("KATA_AUTH_TOKEN_FILE", "")
	link := filepath.Join(t.TempDir(), "home")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, kataHome).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	written := filepath.Join(kataHome, "config.toml")
	if err := os.WriteFile(written, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(link, "token"), filepath.Join(link, "config.toml"), filepath.Join(link, "sub", "token")} {
		if why := credentialAlias(SecretSource{File: path}); !strings.Contains(why, "inside kata's home") {
			t.Errorf("credentialAlias(%q) = %q, want a refusal", path, why)
		}
	}
	if why := credentialAlias(SecretSource{File: filepath.Join(t.TempDir(), "token")}); why != "" {
		t.Errorf("a file outside kata's home was refused: %q", why)
	}
	if !sameCheckout(link, kataHome) {
		t.Errorf("a folder spelled through a junction is not the same checkout as itself")
	}
}
