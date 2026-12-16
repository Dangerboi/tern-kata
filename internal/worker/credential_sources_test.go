package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// lit is path as a TOML literal string: a Windows path has backslashes a basic string would read as escapes.
func lit(path string) string { return "'" + path + "'" }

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
token_file = ` + lit(file("auth-tok")) + `
token_env = "KATA_CFG_AUTH_ENV"
[agentsview]
token_file = ` + lit(file("av-tok")) + `
token_env = "KATA_CFG_AV_ENV"
[[daemon]]
name = "a"
token_file = ` + lit(file("daemon-a")) + `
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
		t.Run(c.name, func(t *testing.T) {
			why := credentialAlias(c.src)
			if c.refuse == "" && why != "" || c.refuse != "" && !strings.Contains(why, c.refuse) {
				t.Errorf("credentialAlias = %q, want %q", why, c.refuse)
			}
		})
	}
}

func TestCredentialAliasToleratesAMissingOrBrokenConfig(t *testing.T) {
	for name, config := range map[string]string{"missing": "", "unparsable": "[auth\ntoken_file = "} {
		t.Run(name, func(t *testing.T) {
			kataHomeWith(t, config)
			secret := filepath.Join(t.TempDir(), "tok")
			if why := credentialAlias(SecretSource{File: secret}); why != "" {
				t.Errorf("file refused: %q", why)
			}
			if why := credentialAlias(SecretSource{Env: "KATA_CFG_AUTH_ENV"}); why != "" {
				t.Errorf("env refused: %q", why)
			}
		})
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
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[auth]\ntoken_file = "+lit(named)+"\n"), 0o600); err != nil {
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
		t.Run(c.name, func(t *testing.T) {
			home := kataHomeWith(t, "")
			secret := c.setup(t, home)
			if why := credentialAlias(SecretSource{File: secret}); why == "" {
				t.Errorf("%q was accepted", secret)
			}
		})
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

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func withFold(t *testing.T, folds bool) {
	t.Helper()
	old := envFolds
	envFolds = folds
	t.Cleanup(func() { envFolds = old })
}

func TestCredentialAliasComparesEnvNamesByTheSystemsRule(t *testing.T) {
	kataHomeWith(t, "[auth]\ntoken_env = 'Kata_Cfg_Env'\n")
	for _, c := range []struct {
		folds  bool
		env    string
		refuse bool
	}{
		{true, "KATA_CFG_ENV", true},
		{true, "kata_auth_token", true},
		{true, "Kata_Auth_Token_File", true},
		{false, "KATA_CFG_ENV", false},
		{false, "kata_auth_token", false},
		{false, "Kata_Cfg_Env", true},
		{false, "KATA_AUTH_TOKEN", true},
	} {
		withFold(t, c.folds)
		if why := credentialAlias(SecretSource{Env: c.env}); (why != "") != c.refuse {
			t.Errorf("folds=%v %s: credentialAlias = %q", c.folds, c.env, why)
		}
	}
}

func TestCredentialAliasReadsMCPAndInlineDaemonSources(t *testing.T) {
	outside := t.TempDir()
	mcpFile := filepath.Join(outside, "mcp-tok")
	inlineFile := filepath.Join(outside, "inline-tok")
	envFile := filepath.Join(outside, "env-tok")
	for _, f := range []string{mcpFile, inlineFile, envFile} {
		writeFile(t, f, "t")
	}
	kataHomeWith(t, "daemon = [{ name = 'a', token_file = "+lit(inlineFile)+", token_env = 'KATA_CFG_INLINE_ENV' }]\n"+
		"[mcp]\ntoken_file = "+lit(mcpFile)+"\ntoken_env = 'KATA_CFG_MCP_ENV'\n")
	t.Setenv("KATA_MCP_TOKEN_FILE", envFile)
	for _, c := range []struct {
		name   string
		src    SecretSource
		refuse string
	}{
		{"mcp token_file", SecretSource{File: mcpFile}, "[mcp].token_file"},
		{"mcp token_env", SecretSource{Env: "KATA_CFG_MCP_ENV"}, "[mcp].token_env"},
		{"inline daemon token_file", SecretSource{File: inlineFile}, "[[daemon]].token_file"},
		{"inline daemon token_env", SecretSource{Env: "KATA_CFG_INLINE_ENV"}, "[[daemon]].token_env"},
		{"KATA_MCP_TOKEN_FILE", SecretSource{File: envFile}, "KATA_MCP_TOKEN_FILE"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if why := credentialAlias(c.src); !strings.Contains(why, c.refuse) {
				t.Errorf("credentialAlias = %q, want %q", why, c.refuse)
			}
		})
	}
}

func TestCredentialAliasGuardsALocalDaemonProfileHome(t *testing.T) {
	outside := t.TempDir()
	named := filepath.Join(outside, "profile-named")
	nested := filepath.Join(t.TempDir(), "nested-home")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(nested, "auth-token"), "t")
	writeFile(t, named, "t")
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("USERPROFILE", user)
	profile := filepath.Join(user, "profile-home")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(profile, "auth-token"), "t")
	writeFile(t, filepath.Join(profile, "config.toml"), "[auth]\ntoken_file = "+lit(named)+"\ntoken_env = 'KATA_PROFILE_ENV'\n"+
		"[[daemon]]\nlocal = true\nhome = "+lit(nested)+"\n")
	// The profile home is written with ~/, as kata expands it.
	kataHomeWith(t, "[[daemon]]\nname = 'p'\nlocal = true\nhome = '~/profile-home'\n")
	hard := filepath.Join(outside, "hard-profile-auth")
	hardOK := os.Link(filepath.Join(profile, "auth-token"), hard) == nil
	for _, c := range []struct {
		name   string
		src    SecretSource
		refuse bool
		skip   bool
	}{
		{"file inside the profile home", SecretSource{File: filepath.Join(profile, "other")}, true, false},
		{"hard link to the profile's auth-token", SecretSource{File: hard}, true, !hardOK},
		{"file the profile's config names", SecretSource{File: named}, true, false},
		{"variable the profile's config names", SecretSource{Env: "KATA_PROFILE_ENV"}, true, false},
		{"a home only the profile's config names", SecretSource{File: filepath.Join(nested, "auth-token")}, false, false},
		{"unrelated", SecretSource{File: filepath.Join(outside, "unrelated")}, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.skip {
				t.Skip("hard links unavailable")
			}
			if why := credentialAlias(c.src); (why != "") != c.refuse {
				t.Errorf("credentialAlias = %q, want refused=%v", why, c.refuse)
			}
		})
	}
}

func TestCredentialAliasIgnoresARemoteDaemonsHome(t *testing.T) {
	other := t.TempDir()
	kataHomeWith(t, "[[daemon]]\nname = 'r'\nhome = "+lit(other)+"\n")
	if why := credentialAlias(SecretSource{File: filepath.Join(other, "x")}); why != "" {
		t.Errorf("a non-local entry's home was guarded: %q", why)
	}
}

func TestCredentialAliasExpandsATildeInAConfigValue(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("USERPROFILE", user)
	writeFile(t, filepath.Join(user, "tilde-tok"), "t")
	kataHomeWith(t, "[auth]\ntoken_file = '~/tilde-tok'\n")
	if why := credentialAlias(SecretSource{File: filepath.Join(user, "tilde-tok")}); !strings.Contains(why, "[auth].token_file") {
		t.Errorf("credentialAlias = %q, want the ~/ value refused", why)
	}
}

func TestCredentialAliasFoldsCaseOfFilesNotWrittenYet(t *testing.T) {
	dir := t.TempDir()
	home := kataHomeWith(t, "[auth]\ntoken_file = "+lit(filepath.Join(dir, "Named-Token"))+"\n")
	old := foldsCase
	t.Cleanup(func() { foldsCase = old })
	for _, c := range []struct {
		name   string
		path   string
		folds  bool
		refuse bool
	}{
		{"config-named file", filepath.Join(dir, "named-token"), true, true},
		{"config-named file, exact system", filepath.Join(dir, "named-token"), false, false},
		{"auth-token", filepath.Join(home, "AUTH-TOKEN"), true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			foldsCase = c.folds
			if why := credentialAlias(SecretSource{File: c.path}); (why != "") != c.refuse {
				t.Errorf("credentialAlias = %q, want refused=%v", why, c.refuse)
			}
		})
	}
}

// A secret a run held is masked even when the source has since become one a job may not read.
func TestSecretValuesMaskASecretRefusedAfterTheRunStarted(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "tok")
	writeFile(t, secret, "super-secret-value\n")
	home := kataHomeWith(t, "")
	w := &Worker{opt: Options{Config: Config{Secrets: map[string]SecretSource{"tok": {File: secret}}}}}
	j := &Journal{SecretRefs: map[string]string{"MY_TOKEN": "tok"}}
	if got := w.secretValues(j); len(got) != 1 || got[0] != "super-secret-value" {
		t.Fatalf("before: secretValues = %q", got)
	}
	writeFile(t, filepath.Join(home, "config.toml"), "[auth]\ntoken_file = "+lit(secret)+"\n")
	if _, err := w.opt.Config.readSecret("tok"); err == nil {
		t.Fatal("the secret should now be refused as an alias")
	}
	got := w.secretValues(j)
	if len(got) != 1 || maskSecrets("x super-secret-value y", got) != "x *** y" {
		t.Errorf("after: secretValues = %q, the value would print in clear", got)
	}
}

func TestSecretValuesSkipAFileOverTheCap(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "tok")
	writeFile(t, secret, strings.Repeat("a", maxSecretFileBytes+1))
	kataHomeWith(t, "")
	w := &Worker{opt: Options{Config: Config{Secrets: map[string]SecretSource{"tok": {File: secret}}}}}
	if got := w.secretValues(&Journal{SecretRefs: map[string]string{"X": "tok"}}); len(got) != 0 {
		t.Errorf("secretValues read a file over the cap")
	}
}

func TestReadSecretRefusesAnEnvSecretKataNowNames(t *testing.T) {
	t.Setenv("KATA_LATE_ENV", "super-secret-value")
	home := kataHomeWith(t, "")
	cfg := Config{Secrets: map[string]SecretSource{"tok": {Env: "KATA_LATE_ENV"}}}
	if v, err := cfg.readSecret("tok"); err != nil || v == "" {
		t.Fatalf("before: %q, %v", v, err)
	}
	writeFile(t, filepath.Join(home, "config.toml"), "[auth]\ntoken_env = 'KATA_LATE_ENV'\n")
	if _, err := cfg.readSecret("tok"); err == nil {
		t.Error("an env secret kata's config now names was read")
	}
}

func TestCredentialAliasRefusesTheMCPTokenFileVariable(t *testing.T) {
	kataHomeWith(t, "")
	if why := credentialAlias(SecretSource{Env: "KATA_MCP_TOKEN_FILE"}); why == "" {
		t.Error("env KATA_MCP_TOKEN_FILE was accepted")
	}
}

func TestCredentialAliasNamesTheProfileConfigThatNamesASource(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("USERPROFILE", user)
	profile := filepath.Join(user, "p")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(profile, "config.toml"), "[auth]\ntoken_env = 'KATA_PROFILE_ENV'\n")
	kataHomeWith(t, "[[daemon]]\nlocal = true\nhome = "+lit(profile)+"\n")
	why := credentialAlias(SecretSource{Env: "KATA_PROFILE_ENV"})
	if !strings.Contains(why, "config.toml of daemon profile "+profile) {
		t.Errorf("credentialAlias = %q, want the profile's config named", why)
	}
}

func TestSecretSwappedForALinkIsRefusedButStillMasked(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	writeFile(t, real, "super-secret-value\n")
	if err := os.Chmod(real, 0o600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(dir, "tok")
	symlinkOrSkip(t, real, secret)
	kataHomeWith(t, "")
	cfg := Config{Secrets: map[string]SecretSource{"tok": {File: secret}}}
	if _, err := cfg.readSecret("tok"); err == nil || !strings.Contains(err.Error(), "links are refused") {
		t.Errorf("readSecret followed a link: %v", err)
	}
	w := &Worker{opt: Options{Config: cfg}}
	got := w.secretValues(&Journal{SecretRefs: map[string]string{"X": "tok"}})
	if len(got) != 1 || got[0] != "super-secret-value" {
		t.Errorf("secretValues = %q, want the linked value masked", got)
	}
}

func TestOpenedSecretIdenticalToAuthTokenIsRefused(t *testing.T) {
	home := kataHomeWith(t, "")
	token := filepath.Join(home, "auth-token")
	writeFile(t, token, "kata-token")
	linked := filepath.Join(t.TempDir(), "tok")
	if err := os.Link(token, linked); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	src := SecretSource{File: linked}
	f, info, err := openSecretFile(linked, false)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if why := openedAlias(src, info, []string{filepath.Join(home, "auth-token")}); why == "" {
		t.Error("an opened file identical to auth-token was accepted")
	}
	other := filepath.Join(t.TempDir(), "other")
	writeFile(t, other, "x")
	oi, _ := os.Stat(other)
	if why := openedAlias(src, oi, []string{token}); why != "" {
		t.Errorf("an unrelated file was refused: %s", why)
	}
}
