package main

import (
	"github.com/Dangerboi/tern-kata/internal/data"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestResumeProgramKeepsTheLinkItWasStartedThrough(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need privileges on Windows")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "versions", "1", "tern-kata")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(bin, "tern-kata")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	saved := os.Args
	t.Cleanup(func() { os.Args = saved })

	os.Args = []string{"tern-kata"}
	if got := resumeProgram(); got != link {
		t.Errorf("bare name: %q, want the link %q", got, link)
	}
	os.Args = []string{link}
	if got := resumeProgram(); got != link {
		t.Errorf("path: %q, want the link %q", got, link)
	}
	t.Chdir(bin)
	os.Args = []string{"./tern-kata"}
	if got := resumeProgram(); got != link {
		t.Errorf("relative path: %q, want %q", got, link)
	}
	os.Args = []string{"no-such-tern-kata"}
	if got := resumeProgram(); got == "" || got == "no-such-tern-kata" {
		t.Errorf("unknown name: %q, want the executable", got)
	}
}

// setPaneRouteEnv puts every route variable under t's cleanup, so a test that runs applyPaneEnv leaves the environment as it was.
func setPaneRouteEnv(t *testing.T) {
	t.Helper()
	for _, name := range data.PaneRouteNames {
		t.Setenv(name, os.Getenv(name))
	}
}

func TestResumeArgv(t *testing.T) {
	abs := func(p string) (string, error) {
		if strings.HasPrefix(p, "/") {
			return p, nil
		}
		return "/cwd/" + p, nil
	}
	const prog = "/bin/tern-kata"
	home := func() (string, error) { return "/default/.kata", nil }
	for _, tc := range []struct {
		name string
		args []string
		env  map[string]string
		want []string // nil: cannot carry
	}{
		{"no route pins the default home", []string{"--issue", "p/1"}, nil, []string{prog, "--env", "KATA_HOME=/default/.kata", "--issue", "p/1"}},
		{"home absolute", nil, map[string]string{"KATA_HOME": "/h"}, []string{prog, "--env", "KATA_HOME=/h"}},
		{"home relative", nil, map[string]string{"KATA_HOME": "h"}, []string{prog, "--env", "KATA_HOME=/cwd/h"}},
		{"https server with its options", []string{"p#1"},
			map[string]string{"KATA_HOME": "/h", "KATA_SERVER": "https://k.example", "KATA_AUTH_TOKEN_FILE": "tok", "KATA_ALLOW_INSECURE": "true", "KATA_TRUST_PRIVATE_NETWORK": "1", "KATA_DB": "/ignored", "KATA_POSTGRES_SCHEMA": "ignored"},
			[]string{prog, "--env", "KATA_HOME=/h", "--env", "KATA_SERVER=https://k.example", "--env", "KATA_AUTH_TOKEN_FILE=/cwd/tok", "--env", "KATA_ALLOW_INSECURE=1", "--env", "KATA_TRUST_PRIVATE_NETWORK=1", "p#1"}},
		{"unix socket server", nil, map[string]string{"KATA_SERVER": "unix:///run/k.sock", "KATA_ALLOW_INSECURE": "no"}, []string{prog, "--env", "KATA_HOME=/default/.kata", "--env", "KATA_SERVER=unix:///run/k.sock"}},
		{"server with a password", nil, map[string]string{"KATA_SERVER": "https://u:p@k.example"}, nil},
		{"token is never carried", nil, map[string]string{"KATA_SERVER": "https://k.example", "KATA_AUTH_TOKEN": "secret"}, []string{prog, "--env", "KATA_HOME=/default/.kata", "--env", "KATA_SERVER=https://k.example"}},
		{"dsn", nil, map[string]string{"KATA_DSN": "postgres://u:p@h/db"}, nil},
		{"storage without a server", nil, map[string]string{"KATA_DB": "d.db", "KATA_POSTGRES_SCHEMA": "s"}, []string{prog, "--env", "KATA_HOME=/default/.kata", "--env", "KATA_DB=/cwd/d.db", "--env", "KATA_POSTGRES_SCHEMA=s"}},
		{"value with spaces and equals", nil, map[string]string{"KATA_HOME": "/a b=c"}, []string{prog, "--env", "KATA_HOME=/a b=c"}},
		{"author becomes --as", []string{"p#1"}, map[string]string{"KATA_AUTHOR": "dana"}, []string{prog, "--env", "KATA_HOME=/default/.kata", "--as=dana", "p#1"}},
		{"--as given", []string{"--as", "bob"}, map[string]string{"KATA_AUTHOR": "dana"}, []string{prog, "--env", "KATA_HOME=/default/.kata", "--as", "bob"}},
		{"--as= given", []string{"--as=bob"}, map[string]string{"KATA_AUTHOR": "dana"}, []string{prog, "--env", "KATA_HOME=/default/.kata", "--as=bob"}},
		{"an --as after the double dash is not the Pane's", []string{"--", "--as"}, map[string]string{"KATA_AUTHOR": "dana"}, []string{prog, "--env", "KATA_HOME=/default/.kata", "--as=dana", "--", "--as"}},
		{"author starting with dashes is one word", nil, map[string]string{"KATA_AUTHOR": "--x"}, []string{prog, "--env", "KATA_HOME=/default/.kata", "--as=--x"}},
		{"auth file and trust private network on a local route", nil, map[string]string{"KATA_HOME": "/h", "KATA_AUTH_TOKEN_FILE": "tok", "KATA_TRUST_PRIVATE_NETWORK": "true", "KATA_ALLOW_INSECURE": "1"}, []string{prog, "--env", "KATA_HOME=/h", "--env", "KATA_AUTH_TOKEN_FILE=/cwd/tok", "--env", "KATA_TRUST_PRIVATE_NETWORK=1"}},
		{"blank author", nil, map[string]string{"KATA_AUTHOR": " "}, []string{prog, "--env", "KATA_HOME=/default/.kata"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := resumeArgv(prog, tc.args, lookupFrom(tc.env), abs, home)
			if tc.want == nil {
				if ok {
					t.Fatalf("carried %q, want no restore", got)
				}
				return
			}
			if !ok || !slices.Equal(got, tc.want) {
				t.Fatalf("got %q (%v), want %q", got, ok, tc.want)
			}
		})
	}
}

func TestResumeArgvOfARestoreIsTheSameArgv(t *testing.T) {
	abs := func(p string) (string, error) { return p, nil }
	home := func() (string, error) { return "/default/.kata", nil }
	env := map[string]string{"KATA_HOME": "/h", "KATA_AUTHOR": "dana"}
	first, ok := resumeArgv("/bin/tern-kata", []string{"--issue", "p/1"}, lookupFrom(env), abs, home)
	want := []string{"/bin/tern-kata", "--env", "KATA_HOME=/h", "--as=dana", "--issue", "p/1"}
	if !ok || !slices.Equal(first, want) {
		t.Fatalf("first report %q (%v), want %q", first, ok, want)
	}
	setPaneRouteEnv(t)
	// Tern restores it in its own environment, which holds a route of its own the Pane was never started on.
	t.Setenv("KATA_SERVER", "https://tern.example")
	t.Setenv("KATA_DB", "/tern.db")
	t.Setenv("KATA_DSN", "postgres://tern")
	t.Setenv("KATA_HOME", "/tern")
	t.Setenv("KATA_AUTHOR", "dana")
	plan, err := PlanLaunch(first[1:], lookupFrom(nil), "v")
	if err != nil {
		t.Fatal(err)
	}
	if err := applyPaneEnv(plan.Env); err != nil {
		t.Fatal(err)
	}
	second, ok := resumeArgv("/bin/tern-kata", first[1:], os.LookupEnv, abs, home)
	if !ok || !slices.Equal(first, second) {
		t.Fatalf("restore of a restore: %q (%v), want %q", second, ok, first)
	}
}

func TestApplyPaneEnvKeepsTheTokenOnlyForTheSameServer(t *testing.T) {
	for _, tc := range []struct {
		name      string
		envServer string
		pairs     []string
		wantToken string
	}{
		{"same server", "https://k.example", []string{"KATA_SERVER=https://k.example"}, "secret"},
		{"another server", "https://tern.example", []string{"KATA_SERVER=https://k.example"}, ""},
		{"the pairs name no server but the environment has one", "https://tern.example", []string{"KATA_HOME=/h"}, ""},
		{"the environment has no server", "", []string{"KATA_SERVER=https://k.example"}, ""},
		{"neither names a server", "", []string{"KATA_HOME=/h"}, "secret"},
		{"the second pair decides", "https://x", []string{"KATA_SERVER=https://x", "KATA_SERVER=https://y"}, ""},
		{"the first pair is overridden back", "https://x", []string{"KATA_SERVER=https://y", "KATA_SERVER=https://x"}, "secret"},
		{"spaces around either side", " https://x ", []string{"KATA_SERVER=https://x"}, "secret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setPaneRouteEnv(t)
			t.Setenv("KATA_SERVER", tc.envServer)
			t.Setenv("KATA_AUTH_TOKEN", "secret")
			if err := applyPaneEnv(tc.pairs); err != nil {
				t.Fatal(err)
			}
			if got := os.Getenv("KATA_AUTH_TOKEN"); got != tc.wantToken {
				t.Errorf("KATA_AUTH_TOKEN = %q, want %q", got, tc.wantToken)
			}
		})
	}
}

func TestApplyPaneEnvLeavesTheDefaultHomeUnset(t *testing.T) {
	setPaneRouteEnv(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("KATA_HOME", "")
	def, err := data.KataHome()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KATA_HOME", "/tern")
	if err := applyPaneEnv([]string{"KATA_HOME=" + def}); err != nil {
		t.Fatal(err)
	}
	if v, set := os.LookupEnv("KATA_HOME"); set {
		t.Errorf("KATA_HOME = %q after the default home was named, want it unset", v)
	}
	if err := applyPaneEnv([]string{"KATA_HOME=/elsewhere"}); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("KATA_HOME"); got != "/elsewhere" {
		t.Errorf("KATA_HOME = %q, want /elsewhere", got)
	}
	if err := applyPaneEnv([]string{"KATA_HOME=/x", "KATA_HOME=" + def}); err != nil {
		t.Fatal(err)
	}
	if v, set := os.LookupEnv("KATA_HOME"); set {
		t.Errorf("KATA_HOME = %q after a later pair named the default home, want it unset", v)
	}
}

func TestAnEnvRouteLeavesOnlyTheGivenVariables(t *testing.T) {
	setPaneRouteEnv(t)
	t.Setenv("KATA_AUTH_TOKEN", "")
	for name, value := range map[string]string{"KATA_AUTH_TOKEN_FILE": "/tern/tok", "KATA_ALLOW_INSECURE": "1", "KATA_TRUST_PRIVATE_NETWORK": "1", "KATA_POSTGRES_SCHEMA": "tern", "KATA_DB": "/tern.db", "KATA_DSN": "x"} {
		t.Setenv(name, value)
	}
	if err := applyPaneEnv([]string{"KATA_HOME=/h", "KATA_TRUST_PRIVATE_NETWORK=1"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range data.PaneRouteNames {
		want := map[string]string{"KATA_HOME": "/h", "KATA_TRUST_PRIVATE_NETWORK": "1"}[name]
		if got := os.Getenv(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestStartAppliesEnvBeforeTheRouteIsRead(t *testing.T) {
	setPaneRouteEnv(t)
	t.Setenv("KATA_HOME", "/before")
	var seen string
	err := startWith(LaunchPlan{Env: []string{"KATA_HOME=/after"}}, func() error {
		seen = os.Getenv("KATA_HOME")
		return nil
	})
	if err != nil || seen != "/after" {
		t.Fatalf("the route reader saw KATA_HOME=%q (%v), want /after", seen, err)
	}
}

func TestApplyPaneEnvSetsTheRouteTheGatewayReads(t *testing.T) {
	setPaneRouteEnv(t)
	t.Setenv("KATA_HOME", "/old")
	t.Setenv("KATA_SERVER", "")
	if err := applyPaneEnv([]string{"KATA_HOME=/new home=x", "KATA_SERVER=unix:///s"}); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("KATA_HOME"); got != "/new home=x" {
		t.Errorf("KATA_HOME = %q", got)
	}
	if got := os.Getenv("KATA_SERVER"); got != "unix:///s" {
		t.Errorf("KATA_SERVER = %q", got)
	}
}

type fakeReporter struct {
	reported []string
	cwd      string
	forced   int
}

func (f *fakeReporter) Report(argv []string, cwd string) { f.reported, f.cwd = argv, cwd }
func (f *fakeReporter) ClearInherited()                  { f.forced++ }

func TestReportResumeClearsWhatItCannotCarry(t *testing.T) {
	abs := func(p string) (string, error) { return p, nil }
	home := func() (string, error) { return "/default/.kata", nil }
	for _, tc := range []struct {
		name       string
		env        map[string]string
		wantReport []string
		wantClear  int
	}{
		{"carried", map[string]string{"KATA_HOME": "/h"}, []string{"/bin/tk", "--env", "KATA_HOME=/h"}, 0},
		{"not carried", map[string]string{"KATA_DSN": "x"}, nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f fakeReporter
			reportResume(&f, "/bin/tk", nil, "/w", lookupFrom(tc.env), abs, home)
			if tc.wantReport != nil && f.cwd != "/w" {
				t.Errorf("reported cwd %q, want /w", f.cwd)
			}
			if !slices.Equal(f.reported, tc.wantReport) || f.forced != tc.wantClear {
				t.Errorf("reported %q, forced clears %d; want %q, %d", f.reported, f.forced, tc.wantReport, tc.wantClear)
			}
		})
	}
}
