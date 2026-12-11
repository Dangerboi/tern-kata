package main

import (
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

func TestResumeArgv(t *testing.T) {
	abs := func(p string) (string, error) {
		if strings.HasPrefix(p, "/") {
			return p, nil
		}
		return "/cwd/" + p, nil
	}
	const prog = "/bin/tern-kata"
	for _, tc := range []struct {
		name string
		args []string
		env  map[string]string
		want []string // nil: cannot carry
	}{
		{"no route", []string{"--issue", "p/1"}, nil, []string{prog, "--issue", "p/1"}},
		{"home absolute", nil, map[string]string{"KATA_HOME": "/h"}, []string{prog, "--env", "KATA_HOME=/h"}},
		{"home relative", nil, map[string]string{"KATA_HOME": "h"}, []string{prog, "--env", "KATA_HOME=/cwd/h"}},
		{"https server with its options", []string{"p#1"},
			map[string]string{"KATA_HOME": "/h", "KATA_SERVER": "https://k.example", "KATA_AUTH_TOKEN_FILE": "tok", "KATA_ALLOW_INSECURE": "true", "KATA_TRUST_PRIVATE_NETWORK": "1", "KATA_DB": "/ignored", "KATA_POSTGRES_SCHEMA": "ignored"},
			[]string{prog, "--env", "KATA_HOME=/h", "--env", "KATA_SERVER=https://k.example", "--env", "KATA_AUTH_TOKEN_FILE=/cwd/tok", "--env", "KATA_ALLOW_INSECURE=1", "--env", "KATA_TRUST_PRIVATE_NETWORK=1", "p#1"}},
		{"unix socket server", nil, map[string]string{"KATA_SERVER": "unix:///run/k.sock", "KATA_ALLOW_INSECURE": "no"}, []string{prog, "--env", "KATA_SERVER=unix:///run/k.sock"}},
		{"server with a password", nil, map[string]string{"KATA_SERVER": "https://u:p@k.example"}, nil},
		{"token is never carried", nil, map[string]string{"KATA_SERVER": "https://k.example", "KATA_AUTH_TOKEN": "secret"}, []string{prog, "--env", "KATA_SERVER=https://k.example"}},
		{"dsn", nil, map[string]string{"KATA_DSN": "postgres://u:p@h/db"}, nil},
		{"storage without a server", nil, map[string]string{"KATA_DB": "d.db", "KATA_POSTGRES_SCHEMA": "s"}, []string{prog, "--env", "KATA_DB=/cwd/d.db", "--env", "KATA_POSTGRES_SCHEMA=s"}},
		{"value with spaces and equals", nil, map[string]string{"KATA_HOME": "/a b=c"}, []string{prog, "--env", "KATA_HOME=/a b=c"}},
		{"author becomes --as", []string{"p#1"}, map[string]string{"KATA_AUTHOR": "dana"}, []string{prog, "--as=dana", "p#1"}},
		{"--as given", []string{"--as", "bob"}, map[string]string{"KATA_AUTHOR": "dana"}, []string{prog, "--as", "bob"}},
		{"--as= given", []string{"--as=bob"}, map[string]string{"KATA_AUTHOR": "dana"}, []string{prog, "--as=bob"}},
		{"an --as after the double dash is not the Pane's", []string{"--", "--as"}, map[string]string{"KATA_AUTHOR": "dana"}, []string{prog, "--as=dana", "--", "--as"}},
		{"author starting with dashes is one word", nil, map[string]string{"KATA_AUTHOR": "--x"}, []string{prog, "--as=--x"}},
		{"auth file and trust private network on a local route", nil, map[string]string{"KATA_HOME": "/h", "KATA_AUTH_TOKEN_FILE": "tok", "KATA_TRUST_PRIVATE_NETWORK": "true", "KATA_ALLOW_INSECURE": "1"}, []string{prog, "--env", "KATA_HOME=/h", "--env", "KATA_AUTH_TOKEN_FILE=/cwd/tok", "--env", "KATA_TRUST_PRIVATE_NETWORK=1"}},
		{"blank author", nil, map[string]string{"KATA_AUTHOR": " "}, []string{prog}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := resumeArgv(prog, tc.args, lookupFrom(tc.env), abs)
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
	env := map[string]string{"KATA_HOME": "/h", "KATA_AUTHOR": "dana"}
	first, ok := resumeArgv("/bin/tern-kata", []string{"--issue", "p/1"}, lookupFrom(env), abs)
	want := []string{"/bin/tern-kata", "--env", "KATA_HOME=/h", "--as=dana", "--issue", "p/1"}
	if !ok || !slices.Equal(first, want) {
		t.Fatalf("first report %q (%v), want %q", first, ok, want)
	}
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
	second, ok := resumeArgv("/bin/tern-kata", first[1:], os.LookupEnv, abs)
	if !ok || !slices.Equal(first, second) {
		t.Fatalf("restore of a restore: %q (%v), want %q", second, ok, first)
	}
}

func TestStartAppliesEnvBeforeTheRouteIsRead(t *testing.T) {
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

func TestReportResumeClearsWhatItCannotCarry(t *testing.T) {
	abs := func(p string) (string, error) { return p, nil }
	for _, tc := range []struct {
		name       string
		env        map[string]string
		wantReport []string
		wantClear  bool
	}{
		{"carried", map[string]string{"KATA_HOME": "/h"}, []string{"/bin/tk", "--env", "KATA_HOME=/h"}, false},
		{"not carried", map[string]string{"KATA_DSN": "x"}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reported []string
			cleared := false
			reportResume(func(argv []string, cwd string) {
				if cwd != "/w" {
					t.Errorf("cwd %q", cwd)
				}
				reported = argv
			}, func() { cleared = true }, "/bin/tk", nil, "/w", lookupFrom(tc.env), abs)
			if !slices.Equal(reported, tc.wantReport) || cleared != tc.wantClear {
				t.Errorf("reported %q, cleared %v; want %q, %v", reported, cleared, tc.wantReport, tc.wantClear)
			}
		})
	}
}
