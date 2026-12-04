package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/worker"
)

type fakeRun struct {
	calls []string
	fail  map[string]bool
	out   map[string]string
}

func (f *fakeRun) run(_ context.Context, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, c)
	if f.fail[c] {
		return "", os.ErrInvalid
	}
	return f.out[c], nil
}

func testServiceEnv(t *testing.T, goos string, f *fakeRun) (serviceEnv, worker.Dirs) {
	t.Helper()
	home := t.TempDir()
	dirs := worker.Dirs{Config: filepath.Join(home, "cfg"), State: filepath.Join(home, "state")}
	return serviceEnv{GOOS: goos, Home: home, Exe: "/opt/tern kata/tern-kata", Path: "/usr/bin:/home/u/go/bin", UID: 501, User: "u", StateDir: dirs.State, Run: f.run}, dirs
}

func TestRenderUnit(t *testing.T) {
	u := renderUnit("/opt/tern kata/tern-kata", "/usr/bin:/a%b")
	for _, want := range []string{
		"After=network-online.target", `ExecStart="/opt/tern kata/tern-kata" worker`, `Environment="PATH=/usr/bin:/a%%b"`,
		"Restart=on-failure", "RestartSec=5", "WantedBy=default.target",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("unit lacks %q:\n%s", want, u)
		}
	}
}

func TestRenderUnitEscapesDollar(t *testing.T) {
	u := renderUnit("/opt/my $HOME/tern-kata", "/usr/bin:/a$b")
	for _, want := range []string{`ExecStart="/opt/my $$HOME/tern-kata" worker`, `Environment="PATH=/usr/bin:/a$$b"`} {
		if !strings.Contains(u, want) {
			t.Errorf("unit lacks %q:\n%s", want, u)
		}
	}
}

func TestRenderPlist(t *testing.T) {
	p := renderPlist("/opt/t&k/tern-kata", "/usr/bin:/b", "/s/worker.log")
	for _, want := range []string{
		"<string>io.github.dangerboi.tern-kata-worker</string>", "<string>/opt/t&amp;k/tern-kata</string>\n\t\t<string>worker</string>",
		"<key>RunAtLoad</key>\n\t<true/>", "<key>SuccessfulExit</key>\n\t\t<false/>", "<key>PATH</key>\n\t\t<string>/usr/bin:/b</string>",
		"<key>StandardErrorPath</key>\n\t<string>/s/worker.log</string>",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("plist lacks %q:\n%s", want, p)
		}
	}
}

func TestServiceInstallLinux(t *testing.T) {
	f := &fakeRun{}
	se, dirs := testServiceEnv(t, "linux", f)
	xdg := t.TempDir()
	se.XDGConfig = xdg
	var out bytes.Buffer
	if err := serviceCommand(context.Background(), "install", se, dirs, &out); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(xdg, "systemd", "user", "tern-kata-worker.service"))
	if err != nil || !strings.Contains(string(raw), "ExecStart=") {
		t.Fatalf("unit not written under XDG_CONFIG_HOME: %v", err)
	}
	want := []string{"systemctl --user daemon-reload", "systemctl --user enable tern-kata-worker.service", "systemctl --user restart tern-kata-worker.service"}
	if strings.Join(f.calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls = %q", f.calls)
	}
	if !strings.Contains(out.String(), "loginctl enable-linger u") {
		t.Errorf("no linger hint: %s", out.String())
	}
}

func TestServiceInstallWarnsWhenTernSupervises(t *testing.T) {
	f := &fakeRun{}
	se, dirs := testServiceEnv(t, "linux", f)
	if err := os.MkdirAll(dirs.Config, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dirs.ConfigPath(), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := serviceCommand(context.Background(), "install", se, dirs, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "note: Tern also supervises") || len(f.calls) != 3 {
		t.Errorf("out=%q calls=%q", out.String(), f.calls)
	}
}

func TestServiceInstallDarwinBootsOutLoadedJob(t *testing.T) {
	f := &fakeRun{}
	se, dirs := testServiceEnv(t, "darwin", f)
	if err := serviceCommand(context.Background(), "install", se, dirs, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	plist := filepath.Join(se.Home, "Library", "LaunchAgents", serviceLabel+".plist")
	if _, err := os.Stat(plist); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"launchctl print gui/501/" + serviceLabel, "launchctl bootout gui/501/" + serviceLabel, "launchctl bootstrap gui/501 " + plist,
	}
	if strings.Join(f.calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls = %q", f.calls)
	}
	f2 := &fakeRun{fail: map[string]bool{"launchctl print gui/501/" + serviceLabel: true}}
	se.Run = f2.run
	if err := serviceCommand(context.Background(), "install", se, dirs, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if len(f2.calls) != 2 || !strings.HasPrefix(f2.calls[1], "launchctl bootstrap") {
		t.Errorf("not loaded: calls = %q", f2.calls)
	}
}

func TestServiceUninstallAndStatus(t *testing.T) {
	f := &fakeRun{out: map[string]string{"systemctl --user is-active tern-kata-worker.service": "active"}}
	se, dirs := testServiceEnv(t, "linux", f)
	var out bytes.Buffer
	if err := serviceCommand(context.Background(), "status", se, dirs, &out); err != nil || !strings.Contains(out.String(), "not installed") || len(f.calls) != 0 {
		t.Fatalf("err=%v out=%q calls=%q", err, out.String(), f.calls)
	}
	if err := serviceCommand(context.Background(), "install", se, dirs, &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	f.calls = nil
	if err := serviceCommand(context.Background(), "status", se, dirs, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "program: /opt/tern kata/tern-kata\n") || !strings.Contains(out.String(), "supervisor: active") {
		t.Errorf("status = %q", out.String())
	}
	f.calls = nil
	if err := serviceCommand(context.Background(), "uninstall", se, dirs, &out); err != nil {
		t.Fatal(err)
	}
	want := []string{"systemctl --user disable --now tern-kata-worker.service", "systemctl --user daemon-reload"}
	if strings.Join(f.calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls = %q", f.calls)
	}
	if _, err := os.Stat(se.unitPath()); !os.IsNotExist(err) {
		t.Error("unit file remains")
	}
	if err := serviceCommand(context.Background(), "uninstall", se, dirs, &out); err != nil {
		t.Errorf("second uninstall: %v", err)
	}
}

func TestServiceRefusedOnWindows(t *testing.T) {
	f := &fakeRun{}
	se, dirs := testServiceEnv(t, "windows", f)
	err := serviceCommand(context.Background(), "install", se, dirs, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "Tern starts and restarts the worker") || len(f.calls) != 0 {
		t.Errorf("err=%v calls=%q", err, f.calls)
	}
}
