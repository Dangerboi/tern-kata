package worker

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func load(t *testing.T, body string) (Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "worker.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return LoadConfig(path)
}

func TestWorkerConfigIsStrict(t *testing.T) {
	kataHome := t.TempDir()
	t.Setenv("KATA_HOME", kataHome)
	const base = "executor = \"laptop\"\n[profiles.default]\n"
	cases := []struct {
		name, body, want string
	}{
		{"an unknown key", base + "colour = \"red\"\n", "unknown key"},
		{"no executor", "[profiles.default]\n", "executor is required"},
		{"an executor with whitespace", "executor = \"my laptop\"\n[profiles.default]\n", "no whitespace"},
		{"no default profile", "executor = \"laptop\"\n", "profiles.default is required"},
		{"a relative checkout", base + "[checkouts]\nrepo = \"code/repo\"\n", "not an absolute directory"},
		{"an allowlist naming a missing checkout", base + "[[projects]]\nname = \"demo\"\ncheckouts = [\"nope\"]\n", "not in [checkouts]"},
		{"a Project listing an undefined secret", base + "[[projects]]\nname = \"demo\"\nsecrets = [\"nope\"]\n", "not in [secrets]"},
		{"a literal secret", base + "[secrets]\nkey = { value = \"hunter2\" }\n", "unknown key"},
		{"a secret with two sources", base + "[secrets]\nkey = { env = \"A\", file = \"/b\" }\n", "exactly one"},
		{"max_timeout under default_timeout", base + "[limits]\ndefault_timeout = \"2h\"\nmax_timeout = \"1h\"\n", "max_timeout"},
		{"a Project listed twice", base + "[[projects]]\nname = \"demo\"\n[[projects]]\nname = \"demo\"\n", "listed twice"},
		{"a secret aliasing kata's token", base + "[secrets]\nkey = { env = \"KATA_AUTH_TOKEN\" }\n", "kata's credential"},
		{"a secret aliasing kata's token file variable", base + "[secrets]\nkey = { env = \"KATA_AUTH_TOKEN_FILE\" }\n", "kata's credential"},
		{"a secret file inside kata's home", base + "[secrets]\nkey = { file = '" + filepath.Join(kataHome, "config.toml") + "' }\n", "kata's home"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := load(t, c.body); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want one saying %q", err, c.want)
			}
		})
	}
}

func TestASecretFileOfAnotherUserIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("files carry no owner id here")
	}
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Secrets: map[string]SecretSource{"token": {File: path}}}
	if got, err := cfg.readSecret("token"); err != nil || got != "value" {
		t.Fatalf("own file: %q, %v", got, err)
	}
	own := effectiveUID
	t.Cleanup(func() { effectiveUID = own })
	effectiveUID = func() int { return own() + 1 }
	if _, err := cfg.readSecret("token"); err == nil || !strings.Contains(err.Error(), "owned by") {
		t.Fatalf("a file owned by someone else: %v", err)
	}
}

// A secret file under the home folder is written with ~ and the platform's separator: ~\secrets on Windows, ~/secrets elsewhere.
func TestASecretFileUnderHomeTakesThePlatformsSeparator(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	got, err := expandHome("~" + string(filepath.Separator) + filepath.Join("secrets", "gh"))
	if want := filepath.Join(home, "secrets", "gh"); err != nil || got != want {
		t.Fatalf("expanded to %q, %v; want %q", got, err, want)
	}
}

func TestAMissingWorkerConfigSaysWhereItBelongs(t *testing.T) {
	_, err := LoadConfig(filepath.Join(t.TempDir(), "worker.toml"))
	if err == nil || !strings.Contains(err.Error(), "no worker config at") {
		t.Fatalf("error %v", err)
	}
}

func TestAProjectWithoutCapacityGetsThreeSlotsAndAnExplicitOneIsKept(t *testing.T) {
	const base = "executor = \"laptop\"\n[profiles.default]\n"
	for _, c := range []struct {
		name, project string
		want          int
	}{
		{"no capacity line", "[[projects]]\nname = \"demo\"\n", 3},
		{"capacity one", "[[projects]]\nname = \"demo\"\ncapacity = 1\n", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg, err := load(t, base+c.project)
			if err != nil {
				t.Fatal(err)
			}
			p, ok := cfg.project("demo")
			if !ok || p.Capacity != c.want {
				t.Fatalf("project %+v, ok %v; want capacity %d", p, ok, c.want)
			}
		})
	}
}

func TestPauseAfterFailuresIsThreeUnlessSetAndZeroTurnsItOff(t *testing.T) {
	const base = "executor = \"laptop\"\n[profiles.default]\n"
	for _, tt := range []struct {
		name, body string
		want       int
	}{
		{"unset", base, DefaultPauseAfterFailures},
		{"five", "executor = \"laptop\"\n[limits]\npause_after_failures = 5\n[profiles.default]\n", 5},
		{"zero", "executor = \"laptop\"\n[limits]\npause_after_failures = 0\n[profiles.default]\n", 0},
	} {
		cfg, err := load(t, tt.body)
		if err != nil || cfg.PauseAfterFailures() != tt.want {
			t.Errorf("%s: pause_after_failures is %d, %v; want %d", tt.name, cfg.PauseAfterFailures(), err, tt.want)
		}
	}
	if _, err := load(t, "executor = \"laptop\"\n[limits]\npause_after_failures = -1\n[profiles.default]\n"); err == nil || !strings.Contains(err.Error(), "pause_after_failures") {
		t.Errorf("a negative pause_after_failures loaded: %v", err)
	}
}

func TestALoneMaxTimeoutUnderTheDefaultLowersTheDefaultToIt(t *testing.T) {
	cfg, err := load(t, "executor = \"laptop\"\n[profiles.default]\n[limits]\nmax_timeout = \"1h\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.defaultTimeout() != time.Hour || cfg.maxTimeout() != time.Hour {
		t.Fatalf("default %s, max %s; want both 1h", cfg.defaultTimeout(), cfg.maxTimeout())
	}
	_, err = load(t, "executor = \"laptop\"\n[profiles.default]\n[limits]\nmax_timeout = \"1h\"\ndefault_timeout = \"3h\"\n")
	if err == nil || !strings.Contains(err.Error(), "max_timeout must be at least default_timeout") {
		t.Fatalf("an explicit default over the max: %v", err)
	}
}

func TestAnExplicitZeroLimitOrCapacityIsRefused(t *testing.T) {
	const base = "executor = \"laptop\"\n[profiles.default]\n"
	for name, c := range map[string]struct{ body, want string }{
		"max_active_runs": {base + "[limits]\nmax_active_runs = 0\n", "max_active_runs must be positive"},
		"max_run_prompts": {base + "[limits]\nmax_run_prompts = 0\n", "max_run_prompts must be 1 to 100"},
		"capacity":        {base + "[[projects]]\nname = \"a\"\ncapacity = 2\n[[projects]]\nname = \"b\"\ncapacity = 0\n", "capacity must be positive"},
	} {
		if _, err := load(t, c.body); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one saying %q", name, err, c.want)
		}
	}
	if _, err := load(t, base+"[limits]\nmax_active_runs = 2\nmax_run_prompts = 5\n[[projects]]\nname = \"a\"\n[[projects]]\nname = \"b\"\ncapacity = 1\n"); err != nil {
		t.Fatalf("unset and positive values: %v", err)
	}
}

func TestASecretFileInHomeIsAcceptedWithThePlatformsSeparator(t *testing.T) {
	file := "~" + string(filepath.Separator) + filepath.Join("secrets", "gh")
	if _, err := load(t, "executor = \"laptop\"\n[profiles.default]\n[secrets]\ntoken = { file = '"+file+"' }\n"); err != nil {
		t.Fatalf("file %q: %v", file, err)
	}
}

func TestPickerChoicesFollowTheProjectsAllowlistsAndSkipKeysTheCardCannotSave(t *testing.T) {
	cfg, err := load(t, `executor = "laptop"
[profiles.default]
[profiles.fast]
[checkouts]
repo = '`+filepath.Join(t.TempDir(), "r")+`'
site = '`+filepath.Join(t.TempDir(), "s")+`'
"my app" = '`+filepath.Join(t.TempDir(), "m")+`'
[[projects]]
name = "narrow"
profiles = ["fast"]
checkouts = ["site"]
[[projects]]
name = "open"
`)
	if err != nil {
		t.Fatal(err)
	}
	for project, want := range map[string][2][]string{
		"narrow": {{"fast"}, {"site"}},
		"open":   {{"default", "fast"}, {"repo", "site"}},
		"":       {{"default", "fast"}, {"repo", "site"}},
	} {
		profiles, checkouts := cfg.PickerChoices(project)
		if !slices.Equal(profiles, want[0]) || !slices.Equal(checkouts, want[1]) {
			t.Errorf("Project %q: %v and %v, want %v and %v", project, profiles, checkouts, want[0], want[1])
		}
	}
}

func TestDoctorReportsACheckoutKeyTheCardCannotSave(t *testing.T) {
	dirs := Dirs{Config: t.TempDir(), State: t.TempDir()}
	dir := t.TempDir()
	body := "executor = \"laptop\"\n[profiles.default]\ncommand = \"go\"\n[checkouts]\n\"my app\" = '" + dir + "'\n"
	if err := os.WriteFile(dirs.ConfigPath(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	out := Doctor(context.Background(), DoctorOptions{Dirs: dirs}).String()
	if !strings.Contains(out, "checkout my app") || !strings.Contains(out, "not a portable name") {
		t.Fatalf("doctor said:\n%s", out)
	}
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

// A secret under a folder the worker may not read is no alias: the config loads, and only that secret fails when it is read.
func TestASecretUnderAnUnreadableFolderIsNotRefusedAsAnAlias(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder this user may not enter")
	}
	t.Setenv("KATA_HOME", t.TempDir())
	t.Setenv("KATA_AUTH_TOKEN_FILE", "")
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.MkdirAll(filepath.Join(locked, "d"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if why := credentialAlias(SecretSource{File: filepath.Join(locked, "d", "token")}); why != "" {
		t.Fatalf("a secret under an unreadable folder was refused: %q", why)
	}
}

// A secret path whose target cannot be known, a link loop or `..` after a folder that does not exist, is refused with its own
// reason; the reason pins the errors pathresolve reports for them.
func TestASecretPathWhoseTargetCannotBeKnownIsRefused(t *testing.T) {
	t.Setenv("KATA_HOME", t.TempDir())
	t.Setenv("KATA_AUTH_TOKEN_FILE", "")
	dir := t.TempDir()
	loop := filepath.Join(dir, "loop")
	symlinkOrSkip(t, loop, loop)
	sep := string(filepath.Separator)
	for name, path := range map[string]string{
		"a link loop":                         loop + sep + "token",
		"`..` after a folder that is missing": dir + sep + "missing" + sep + ".." + sep + "token",
	} {
		if runtime.GOOS == "windows" && name != "a link loop" {
			continue // Win32 removes `..` before it opens a path, so the folder's absence does not matter there
		}
		if why := credentialAlias(SecretSource{File: path}); !strings.Contains(why, "cannot be resolved") {
			t.Errorf("%s: credentialAlias(%q) = %q, want it refused as not resolvable", name, path, why)
		}
	}
}

// KATA_AUTH_TOKEN_FILE written with ~, as kata reads it, still names the file.
func TestASecretAliasingTheTokenFileNamedWithTildeIsRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("KATA_HOME", t.TempDir())
	t.Setenv("KATA_AUTH_TOKEN_FILE", "~"+string(filepath.Separator)+"tok")
	if why := credentialAlias(SecretSource{File: filepath.Join(home, "tok")}); !strings.Contains(why, "KATA_AUTH_TOKEN_FILE") {
		t.Fatalf("the token file named with ~ was accepted: %q", why)
	}
	// kata keeps `..` after ~ and follows the link before it: ~/l/../tok with l -> elsewhere/sub is elsewhere/tok.
	elsewhere := t.TempDir()
	if err := os.MkdirAll(filepath.Join(elsewhere, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, filepath.Join(elsewhere, "sub"), filepath.Join(home, "l"))
	if runtime.GOOS == "windows" {
		return // Win32 removes `..` first, as kata's own open does there
	}
	sep := string(filepath.Separator)
	t.Setenv("KATA_AUTH_TOKEN_FILE", "~"+sep+"l"+sep+".."+sep+"tok")
	if why := credentialAlias(SecretSource{File: filepath.Join(elsewhere, "tok")}); !strings.Contains(why, "KATA_AUTH_TOKEN_FILE") {
		t.Fatalf("the token file kata opens through ~/l/.. was accepted: %q", why)
	}
}

// A folder that becomes a link into kata's home after worker.toml loaded is caught when the secret is read.
func TestASecretFolderThatBecomesALinkIntoKatasHomeIsRefusedAtRead(t *testing.T) {
	kataHome := t.TempDir()
	t.Setenv("KATA_HOME", kataHome)
	t.Setenv("KATA_AUTH_TOKEN_FILE", "")
	if err := os.WriteFile(filepath.Join(kataHome, "token"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "s")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Secrets: map[string]SecretSource{"key": {File: filepath.Join(dir, "token")}}}
	if why := credentialAlias(cfg.Secrets["key"]); why != "" {
		t.Fatalf("refused before the link existed: %q", why)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, kataHome, dir)
	if _, err := cfg.readSecret("key"); err == nil || !strings.Contains(err.Error(), "inside kata's home") {
		t.Fatalf("read through a folder now linked into kata's home: %v", err)
	}
}

func TestCredentialAliasFollowsLinksByIdentity(t *testing.T) {
	kataHome := filepath.Join(t.TempDir(), "kata")
	if err := os.MkdirAll(filepath.Join(kataHome, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KATA_HOME", kataHome)
	t.Setenv("KATA_AUTH_TOKEN_FILE", "")
	outside := t.TempDir()
	linkHome := filepath.Join(outside, "home")
	linkSub := filepath.Join(outside, "l")
	symlinkOrSkip(t, kataHome, linkHome)
	symlinkOrSkip(t, filepath.Join(kataHome, "sub"), linkSub)

	refused := map[string]string{
		"a file not written yet behind a link to kata's home": filepath.Join(linkHome, "token"),
	}
	if runtime.GOOS != "windows" { // Win32 removes `..` before it follows the link, so there the path is outside
		refused["a file behind a link, reached through .."] = linkSub + string(filepath.Separator) + ".." + string(filepath.Separator) + "token"
	}
	for name, path := range refused {
		if why := credentialAlias(SecretSource{File: path}); !strings.Contains(why, "inside kata's home") {
			t.Errorf("%s: credentialAlias(%q) = %q, want a refusal", name, path, why)
		}
	}
	if why := credentialAlias(SecretSource{File: filepath.Join(outside, "missing", "token")}); why != "" {
		t.Errorf("an ordinary missing file was refused: %q", why)
	}

	token := filepath.Join(outside, "token")
	t.Setenv("KATA_AUTH_TOKEN_FILE", token)
	if why := credentialAlias(SecretSource{File: token}); !strings.Contains(why, "KATA_AUTH_TOKEN_FILE") {
		t.Errorf("the token file not written yet, named as spelled, was accepted: %q", why)
	}
	if err := os.WriteFile(token, []byte("t"), 0o600); err != nil {
		t.Fatal(err)
	}
	tokenLink := filepath.Join(outside, "token-link")
	symlinkOrSkip(t, token, tokenLink)
	t.Setenv("KATA_AUTH_TOKEN_FILE", tokenLink)
	if why := credentialAlias(SecretSource{File: token}); !strings.Contains(why, "KATA_AUTH_TOKEN_FILE") {
		t.Errorf("the token file named through a link was accepted: %q", why)
	}
	other := filepath.Join(outside, "other")
	if err := os.WriteFile(other, []byte("o"), 0o600); err != nil {
		t.Fatal(err)
	}
	if why := credentialAlias(SecretSource{File: other}); why != "" {
		t.Errorf("another file was refused: %q", why)
	}
}

func TestSameCheckoutMatchesALinkSpelling(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	symlinkOrSkip(t, dir, link)
	if !sameCheckout(dir, link) {
		t.Errorf("sameCheckout(%q, %q) = false", dir, link)
	}
	if sameCheckout(dir, t.TempDir()) {
		t.Error("two folders matched")
	}
}
