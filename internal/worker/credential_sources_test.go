package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func kataHomeWith(t *testing.T, config string) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "kata")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if config != "" {
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("KATA_HOME", home)
	t.Setenv("KATA_AUTH_TOKEN_FILE", "")
	return home
}

func TestCredentialAliasRefusesConfigNamedSources(t *testing.T) {
	outside := t.TempDir()
	file := func(name string) string { return filepath.Join(outside, name) }
	config := `
unknown = [1, 2]
[auth]
token_file = "` + file("auth-tok") + `"
token_env = "KATA_CFG_AUTH_ENV"
[agentsview]
token_file = "` + file("av-tok") + `"
token_env = "KATA_CFG_AV_ENV"
[[daemon]]
name = "a"
token_file = "` + file("daemon-a") + `"
[[daemon]]
name = "b"
token = "inline"
token_env = "KATA_CFG_DAEMON_ENV"
[close]
token_file = 3
`
	kataHomeWith(t, config)
	for _, name := range []string{"auth-tok", "av-tok", "daemon-a", "unrelated"} {
		if err := os.WriteFile(file(name), []byte("t"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name   string
		src    SecretSource
		refuse string
	}{
		{"auth token_file", SecretSource{File: file("auth-tok")}, "[auth].token_file"},
		{"agentsview token_file", SecretSource{File: file("av-tok")}, "[agentsview].token_file"},
		{"daemon token_file", SecretSource{File: file("daemon-a")}, "[[daemon]].token_file"},
		{"auth token_env", SecretSource{Env: "KATA_CFG_AUTH_ENV"}, "[auth].token_env"},
		{"agentsview token_env", SecretSource{Env: "KATA_CFG_AV_ENV"}, "[agentsview].token_env"},
		{"daemon token_env", SecretSource{Env: "KATA_CFG_DAEMON_ENV"}, "[[daemon]].token_env"},
		{"unrelated file", SecretSource{File: file("unrelated")}, ""},
		{"unrelated env", SecretSource{Env: "SOMETHING_ELSE"}, ""},
	}
	for _, c := range cases {
		why := credentialAlias(c.src)
		if c.refuse == "" && why != "" || c.refuse != "" && !strings.Contains(why, c.refuse) {
			t.Errorf("%s: credentialAlias = %q, want %q", c.name, why, c.refuse)
		}
	}
}

func TestCredentialAliasToleratesAMissingOrBrokenConfig(t *testing.T) {
	for name, config := range map[string]string{"missing": "", "unparsable": "[auth\ntoken_file = "} {
		kataHomeWith(t, config)
		secret := filepath.Join(t.TempDir(), "tok")
		if why := credentialAlias(SecretSource{File: secret}); why != "" {
			t.Errorf("%s config: file refused: %q", name, why)
		}
		if why := credentialAlias(SecretSource{Env: "KATA_CFG_AUTH_ENV"}); why != "" {
			t.Errorf("%s config: env refused: %q", name, why)
		}
	}
}

func TestCredentialAliasRefusesHardLinksAndStowTargets(t *testing.T) {
	outside := t.TempDir()
	cases := []struct {
		name  string
		setup func(t *testing.T, home string) string // returns the secret path worker.toml names
	}{
		{"hard link to the home's auth-token", func(t *testing.T, home string) string {
			if err := os.WriteFile(filepath.Join(home, "auth-token"), []byte("t"), 0o600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(outside, "hard-auth")
			if err := os.Link(filepath.Join(home, "auth-token"), link); err != nil {
				t.Skipf("hard links unavailable: %v", err)
			}
			return link
		}},
		{"hard link to a file the config names inside the home", func(t *testing.T, home string) string {
			named := filepath.Join(home, "named-token")
			if err := os.WriteFile(named, []byte("t"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[auth]\ntoken_file = \""+named+"\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(outside, "hard-named")
			if err := os.Link(named, link); err != nil {
				t.Skipf("hard links unavailable: %v", err)
			}
			return link
		}},
		{"target of an auth-token that links out (stow)", func(t *testing.T, home string) string {
			target := filepath.Join(outside, "stow-target")
			if err := os.WriteFile(target, []byte("t"), 0o600); err != nil {
				t.Fatal(err)
			}
			symlinkOrSkip(t, target, filepath.Join(home, "auth-token"))
			return target
		}},
	}
	for _, c := range cases {
		home := kataHomeWith(t, "")
		secret := c.setup(t, home)
		if why := credentialAlias(SecretSource{File: secret}); why == "" {
			t.Errorf("%s: %q was accepted", c.name, secret)
		}
	}
	home := kataHomeWith(t, "")
	if err := os.WriteFile(filepath.Join(home, "auth-token"), []byte("t"), 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(outside, "other-token")
	if err := os.WriteFile(other, []byte("o"), 0o600); err != nil {
		t.Fatal(err)
	}
	if why := credentialAlias(SecretSource{File: other}); why != "" {
		t.Errorf("an unrelated file was refused: %q", why)
	}
}

func TestCredentialAliasFoldsCaseOnCaseInsensitiveSystems(t *testing.T) {
	kataHomeWith(t, "")
	dir := t.TempDir()
	t.Setenv("KATA_AUTH_TOKEN_FILE", filepath.Join(dir, "Token"))
	secret := SecretSource{File: filepath.Join(dir, "token")}
	for _, c := range []struct {
		folds  bool
		refuse bool
	}{{true, true}, {false, false}} {
		old := foldsCase
		foldsCase = c.folds
		why := credentialAlias(secret)
		foldsCase = old
		if (why != "") != c.refuse {
			t.Errorf("foldsCase=%v: credentialAlias = %q", c.folds, why)
		}
	}
}
