package hc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeHC writes an `hc` script that records its arguments and the session variables, then runs body.
func fakeHC(t *testing.T, body string) (bin, log string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake hc is a shell script")
	}
	dir := t.TempDir()
	bin, log = filepath.Join(dir, "hc"), filepath.Join(dir, "calls.log")
	script := "#!/bin/sh\n{ echo \"ARGS $*\"; echo \"SESSION ${HC_SESSION-unset}\"; echo \"SOCKET ${HC_SOCKET-unset}\"; } >> '" + log + "'\n" + body + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

func calls(t *testing.T, log string) string {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHCRunArgsAndEnv(t *testing.T) {
	t.Setenv("HC_SOCKET", "/tmp/other.sock")
	bin, log := fakeHC(t, `echo '{"address":"s:1","name":"tk-ab","state":"live"}'`)
	got, err := New(bin, "work").Run(context.Background(), RunSpec{
		Name: "tk-ab", Cwd: "/w", Labels: map[string]string{"b": "2", "a": "1"}, Argv: []string{"/bin/x", "--flag", "p q"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != (Launched{Address: "s:1", Name: "tk-ab", State: "live"}) {
		t.Fatalf("launched %+v", got)
	}
	out := calls(t, log)
	for _, want := range []string{
		"ARGS run --json --bg --no-parent --no-notify --name tk-ab --cwd /w --label a=1 --label b=2 -- /bin/x --flag p q",
		"SESSION work", "SOCKET unset",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestHCListArgs(t *testing.T) {
	bin, log := fakeHC(t, `echo '{"terminals":[{"address":"s:1"},{"address":"s:2"}]}'`)
	got, err := New(bin, "d").List(context.Background(), true, map[string]string{"k": "v"})
	if err != nil || len(got) != 2 || got[0] != "s:1" || got[1] != "s:2" {
		t.Fatalf("got %v, %v", got, err)
	}
	if out := calls(t, log); !strings.Contains(out, "ARGS ls --json --all --label k=v") {
		t.Fatal(out)
	}
}

func TestHCGetParsesNestedStatus(t *testing.T) {
	bin, log := fakeHC(t, `echo '{"address":"s:1","name":"n","state":"finished","reason":"exited","turn":3,"reported":true,"created_ms":99,"pid":7,"argv":["a","b"],"labels":{"x":"y"},"exit_code":0,"status":{"state":"idle","app":"codex"},"foreground":{"pid":42,"argv":["codex","--x"]}}'`)
	got, err := New(bin, "d").Get(context.Background(), "s:1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "idle" || got.App != "codex" || got.Reason != "exited" || got.Turn != 3 || !got.Reported ||
		got.CreatedMs != 99 || got.PID != 7 || got.Labels["x"] != "y" || got.ExitCode == nil || *got.ExitCode != 0 || got.Signal != nil {
		t.Fatalf("terminal %+v", got)
	}
	if got.ForegroundPID != 42 || len(got.ForegroundArgv) != 2 || got.ForegroundArgv[0] != "codex" {
		t.Fatalf("foreground %+v", got)
	}
	if out := calls(t, log); !strings.Contains(out, "ARGS get --json s:1") {
		t.Fatal(out)
	}
}

func TestHCExitThreeIsNotFound(t *testing.T) {
	bin, _ := fakeHC(t, `echo nope >&2; exit 3`)
	if _, err := New(bin, "d").Get(context.Background(), "s:9"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestHCLiveRemoveRefused(t *testing.T) {
	bin, log := fakeHC(t, `echo '{"error":{"kind":"live"}}' >&2; exit 1`)
	if err := New(bin, "d").Remove(context.Background(), "s:1"); !errors.Is(err, ErrLive) {
		t.Fatalf("got %v", err)
	}
	if out := calls(t, log); !strings.Contains(out, "ARGS rm --json s:1") {
		t.Fatal(out)
	}
}

func TestHCOtherFailureCarriesStderr(t *testing.T) {
	bin, _ := fakeHC(t, `echo 'server down' >&2; exit 1`)
	err := New(bin, "d").Kill(context.Background(), "s:1")
	if err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "server down") {
		t.Fatalf("got %v", err)
	}
}

func TestHCSendArgs(t *testing.T) {
	bin, log := fakeHC(t, `echo '{"turn":5}'`)
	c := New(bin, "d")
	turn, err := c.Send(context.Background(), "s:1", "hello there", "idle")
	if err != nil || turn != 5 {
		t.Fatalf("turn %d err %v", turn, err)
	}
	if _, err = c.Send(context.Background(), "s:1", "again", "done"); err != nil {
		t.Fatal(err)
	}
	out := calls(t, log)
	if !strings.Contains(out, "ARGS send --json --if idle s:1 hello there") || !strings.Contains(out, "ARGS send --json s:1 again") {
		t.Fatal(out)
	}
}

func TestHCSendOtherStatusNotExecuted(t *testing.T) {
	bin, log := fakeHC(t, `echo '{"turn":5}'`)
	for _, status := range []string{"working", "", "blocked"} {
		if _, err := New(bin, "d").Send(context.Background(), "s:1", "x", status); !errors.Is(err, ErrNotSent) {
			t.Fatalf("%q: got %v", status, err)
		}
	}
	if _, err := os.Stat(log); err == nil {
		t.Fatal("hc ran")
	}
}

func TestHCSendRefusalKinds(t *testing.T) {
	for _, kind := range []string{"status_mismatch", "blocked", "not_found", "finished"} {
		bin, _ := fakeHC(t, `echo '{"error":{"kind":"`+kind+`"}}' >&2; exit 1`)
		if _, err := New(bin, "d").Send(context.Background(), "s:1", "x", "idle"); !errors.Is(err, ErrNotSent) {
			t.Fatalf("%s: got %v", kind, err)
		}
	}
	bin, _ := fakeHC(t, `echo '{"error":{"kind":"internal"}}' >&2; exit 1`)
	if _, err := New(bin, "d").Send(context.Background(), "s:1", "x", "idle"); err == nil || errors.Is(err, ErrNotSent) {
		t.Fatalf("got %v", err)
	}
}

func TestHCInfoNeedsCoreID(t *testing.T) {
	bin, _ := fakeHC(t, `echo '{"core":{"id":"c1"},"version":"0.1.23","pid":5,"uptime_ms":10}'`)
	info, err := New(bin, "d").Info(context.Background())
	if err != nil || info != (ServerInfo{CoreID: "c1", Version: "0.1.23", PID: 5, UptimeMs: 10}) {
		t.Fatalf("got %+v, %v", info, err)
	}
	bin, _ = fakeHC(t, `echo '{"core":{}}'`)
	if _, err := New(bin, "d").Info(context.Background()); err == nil {
		t.Fatal("empty core id accepted")
	}
}

func TestHCReadAndInterrupt(t *testing.T) {
	bin, log := fakeHC(t, `echo '{"text":"hi","complete":true}'`)
	c := New(bin, "d")
	text, complete, err := c.Read(context.Background(), "s:1", 200)
	if err != nil || text != "hi" || !complete {
		t.Fatalf("got %q %v %v", text, complete, err)
	}
	if err := c.Interrupt(context.Background(), "s:1"); err != nil {
		t.Fatal(err)
	}
	out := calls(t, log)
	if !strings.Contains(out, "ARGS read --json --lines 200 s:1") || !strings.Contains(out, "ARGS interrupt --json s:1") {
		t.Fatal(out)
	}
}
