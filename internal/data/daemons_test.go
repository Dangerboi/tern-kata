package data

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.kenn.io/kata/pkg/client"

	"github.com/Dangerboi/tern-kata/internal/model"
)

const profileInstanceUID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

// writeCatalog writes kata's client config into the throwaway KATA_HOME the test service set.
func writeCatalog(t *testing.T, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(os.Getenv("KATA_HOME"), "config.toml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func remoteEntry(name string, server *kataServer) string {
	return "[[daemon]]\nname = \"" + name + "\"\nurl = \"" + server.URL + "\"\nallow_insecure = true\n\n"
}

func switched(t *testing.T, gateway *Gateway, workspace, name string) model.DaemonSwitched {
	t.Helper()
	return as[model.DaemonSwitched](t, run(t, gateway, model.SwitchDaemon{Workspace: workspace, Request: 1, Name: name}))
}

func TestGatewaySwitchesBetweenTwoInProcessDaemons(t *testing.T) {
	alpha := startKata(t, "0.21.0")
	beta := startKata(t, "0.21.0")
	writeCatalog(t, "active_daemon = \"alpha\"\n\n"+remoteEntry("alpha", alpha)+remoteEntry("beta", beta))
	gateway := newGateway(t, newLocator(alpha.target()))
	betaGateway := newGateway(t, newLocator(beta.target()))

	workspace, alphaProject := project(t, gateway, "shared")
	createIssue(t, gateway, workspace, alphaProject, "Served by alpha")
	_, betaProject := project(t, betaGateway, "shared")
	createIssue(t, betaGateway, workspace, betaProject, "Served by beta")

	query := func(p model.Project) model.SnapshotQuery {
		return model.CollectionQuery(model.Collection{View: "project", ProjectUID: p.UID, Title: p.Name}, model.Filters{})
	}
	titles := func(p model.Project) []string {
		loaded := as[model.SnapshotLoaded](t, run(t, gateway, model.ReadSnapshot{Workspace: workspace, Query: query(p), Request: 1}))
		var out []string
		for _, issue := range loaded.Snapshot.Issues {
			out = append(out, issue.Title)
		}
		return out
	}
	if got := titles(alphaProject); !slices.Equal(got, []string{"Served by alpha"}) {
		t.Fatalf("before the switch the gateway served %v", got)
	}
	opened, done := stream(t, gateway, model.Subscribe{Workspace: workspace, Generation: 1})
	as[model.DaemonVersionRead](t, receive(t, opened))
	as[model.StreamOpened](t, receive(t, opened))

	answer := switched(t, gateway, workspace, "beta")
	if answer.Err != nil || answer.Name != "beta" || answer.Request != 1 || answer.Daemon.Name != "beta" || answer.Daemon.Kind != model.DaemonRemote || answer.Daemon.Version != "v0.21.0" {
		t.Fatalf("switch answered %+v", answer)
	}
	<-done // the old daemon's event stream ended

	loaded := as[model.ProjectLoaded](t, run(t, gateway, model.LoadProject{Workspace: workspace, Switched: true, Connection: 4}))
	if loaded.Connection != 4 {
		t.Fatalf("the answer echoed connection %d, want 4", loaded.Connection)
	}
	if loaded.Project.UID != betaProject.UID || loaded.Daemon.Name != "beta" {
		t.Fatalf("the workspace resolves to %+v on %+v, want beta's Project", loaded.Project, loaded.Daemon)
	}
	if got := titles(betaProject); !slices.Equal(got, []string{"Served by beta"}) {
		t.Fatalf("after the switch the gateway served %v", got)
	}
	events, _ := stream(t, gateway, model.Subscribe{Workspace: workspace, Generation: 2})
	as[model.DaemonVersionRead](t, receive(t, events))
	as[model.StreamOpened](t, receive(t, events))
	createIssue(t, betaGateway, workspace, betaProject, "Live on beta")
	for {
		if event := as[model.StreamEvent](t, receive(t, events)); event.Type == "issue.created" {
			break
		}
	}

	daemons := as[model.DaemonsLoaded](t, run(t, gateway, model.LoadDaemons{Request: 2}))
	var current []string
	for _, e := range daemons.Entries {
		if e.Current {
			current = append(current, e.Name)
		}
	}
	if !slices.Equal(current, []string{"beta"}) {
		t.Fatalf("daemons marked current after the switch: %v, want beta only", current)
	}
}

func TestGatewaySwitchToAProjectTheNewDaemonLacksStartsOnTheInbox(t *testing.T) {
	alpha := startKata(t, "0.21.0")
	beta := startKata(t, "0.21.0")
	writeCatalog(t, remoteEntry("alpha", alpha)+remoteEntry("beta", beta))
	gateway := newGateway(t, newLocator(alpha.target()))
	workspace, _ := project(t, gateway, "only-on-alpha")

	if answer := switched(t, gateway, workspace, "beta"); answer.Err != nil {
		t.Fatal(answer.Err)
	}
	loaded := as[model.ProjectLoaded](t, run(t, gateway, model.LoadProject{Workspace: workspace, Switched: true}))
	if loaded.Project.UID != "" || loaded.Daemon.Name != "beta" {
		t.Fatalf("loaded %+v, want no Project on beta", loaded)
	}
	if failed := run(t, gateway, model.LoadProject{Workspace: workspace}); failed == nil {
		t.Fatal("no answer")
	} else if _, isFailure := failed.(model.Failed); !isFailure {
		t.Fatalf("an ordinary load of a Project the daemon lacks answered %T, want a failure", failed)
	}
}

func TestGatewayFailedSwitchKeepsTheCurrentConnection(t *testing.T) {
	alpha := startKata(t, "0.21.0")
	beta := startKata(t, "0.21.0")
	t.Setenv("MISSING_TOKEN", "")
	writeCatalog(t, remoteEntry("alpha", alpha)+
		"[[daemon]]\nname = \"gated\"\nurl = \""+beta.URL+"\"\ntoken_env = \"MISSING_TOKEN\"\nallow_insecure = true\n\n"+
		"[[daemon]]\nname = \"down\"\nurl = \"http://127.0.0.1:1\"\nallow_insecure = true\n")
	gateway := newGateway(t, newLocator(alpha.target()))
	workspace, bound := project(t, gateway, "demo")

	for name, want := range map[string]string{
		"gated":   `token_env "MISSING_TOKEN" is unset or empty`,
		"missing": "not in kata's daemon catalog",
	} {
		answer := switched(t, gateway, workspace, name)
		if answer.Err == nil || !strings.Contains(answer.Err.Error(), want) || answer.Name != name || strings.HasPrefix(answer.Err.Error(), "daemon ") {
			t.Errorf("switch to %q answered %+v, want the error %q without a daemon prefix", name, answer, want)
		}
	}
	if answer := switched(t, gateway, workspace, "down"); answer.Err == nil {
		t.Error("switching to a daemon that does not answer succeeded")
	}
	if gateway.connection != 0 {
		t.Fatalf("failed switches left the gateway on connection %d", gateway.connection)
	}
	loaded := as[model.ProjectLoaded](t, run(t, gateway, model.LoadProject{Workspace: workspace}))
	if loaded.Project.UID != bound.UID {
		t.Fatalf("after failed switches the gateway resolves %+v, want the original daemon's Project", loaded.Project)
	}
}

// stubKata is a `kata` script that records its arguments and environment in files and fails with failure when that is not "". It
// stands in for the kata program that starts a stopped local daemon; kata's client runs it and then looks for the daemon again,
// which the stub does not start.
type stubKata struct {
	dir, log, env string
}

func installStubKata(t *testing.T, failure string) stubKata {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stub kata is a shell script")
	}
	s := stubKata{dir: t.TempDir()}
	s.log, s.env = filepath.Join(s.dir, "log"), filepath.Join(s.dir, "env")
	script := "#!/bin/sh\necho \"$@\" >> '" + s.log + "'\nenv | sort > '" + s.env + "'\n"
	if failure != "" {
		script += "echo '" + failure + "' >&2\nexit 1\n"
	}
	path := filepath.Join(s.dir, "kata")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	previous := kataExecutable
	kataExecutable = func() string { return path }
	t.Cleanup(func() { kataExecutable = previous })
	return s
}

func (s stubKata) lines(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(s.log)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

func TestGatewaySwitchToAStoppedLocalEntryWithoutAKataProgramReportsItStopped(t *testing.T) {
	alpha := startKata(t, "0.21.0")
	writeCatalog(t, remoteEntry("alpha", alpha)+"[[daemon]]\nname = \"mine\"\nlocal = true\n")
	previous := kataExecutable
	kataExecutable = func() string { return "" }
	t.Cleanup(func() { kataExecutable = previous })
	gateway := newGateway(t, newLocator(alpha.target()))
	workspace, bound := project(t, gateway, "demo")

	answer := switched(t, gateway, workspace, "mine")
	if answer.Err == nil || !strings.Contains(answer.Err.Error(), client.ErrDaemonUnavailable.Error()) {
		t.Fatalf("switch answered %+v, want kata's no-reachable-daemon error", answer)
	}
	loaded := as[model.ProjectLoaded](t, run(t, gateway, model.LoadProject{Workspace: workspace}))
	if loaded.Project.UID != bound.UID {
		t.Fatalf("the gateway moved off the current daemon: %+v", loaded.Project)
	}
}

func TestGatewayStartsAStoppedProfileThroughKatasRecover(t *testing.T) {
	alpha := startKata(t, "0.21.0")
	writeCatalog(t, remoteEntry("alpha", alpha)+"[[daemon]]\nname = \"mine\"\nlocal = true\nhome = \""+t.TempDir()+"\"\ninstance_uid = \""+profileInstanceUID+"\"\n")
	stub := installStubKata(t, "")
	gateway := newGateway(t, newLocator(alpha.target()))

	// The stub starts nothing, so the switch still fails; what counts is that kata's client asked the program to recover the profile.
	if answer := switched(t, gateway, t.TempDir(), "mine"); answer.Err == nil {
		t.Fatalf("switch answered %+v although nothing started", answer)
	}
	if lines := stub.lines(t); len(lines) == 0 || lines[0] != "--daemon mine daemon recover" {
		t.Fatalf("kata ran %q, want `--daemon mine daemon recover` first", lines)
	}
}

func TestGatewayStartsTheCurrentHomeEntryThroughKatasStart(t *testing.T) {
	alpha := startKata(t, "0.21.0")
	writeCatalog(t, remoteEntry("alpha", alpha)+"[[daemon]]\nname = \"mine\"\nlocal = true\n")
	stub := installStubKata(t, "")
	gateway := newGateway(t, newLocator(alpha.target()))

	if answer := switched(t, gateway, t.TempDir(), "mine"); answer.Err == nil {
		t.Fatalf("switch answered %+v although nothing started", answer)
	}
	if lines := stub.lines(t); len(lines) == 0 || lines[0] != "daemon start" {
		t.Fatalf("kata ran %q, want `daemon start` first", lines)
	}
}

func TestGatewayFailedStartKeepsTheCurrentConnectionAndShowsKatasReason(t *testing.T) {
	alpha := startKata(t, "0.21.0")
	writeCatalog(t, remoteEntry("alpha", alpha)+"[[daemon]]\nname = \"mine\"\nlocal = true\n")
	installStubKata(t, "port in use")
	gateway := newGateway(t, newLocator(alpha.target()))
	workspace, bound := project(t, gateway, "demo")

	answer := switched(t, gateway, workspace, "mine")
	if answer.Err == nil || !strings.Contains(answer.Err.Error(), "daemon start") || !strings.Contains(answer.Err.Error(), "port in use") {
		t.Fatalf("switch answered %+v, want kata's reason", answer)
	}
	loaded := as[model.ProjectLoaded](t, run(t, gateway, model.LoadProject{Workspace: workspace}))
	if loaded.Project.UID != bound.UID {
		t.Fatalf("the gateway moved off the current daemon: %+v", loaded.Project)
	}
}

func TestGatewayDaemonsListsTheCatalogInKataTuisColumns(t *testing.T) {
	alpha := startKata(t, "0.21.0")
	t.Setenv("BETA_TOKEN", "x")
	home := os.Getenv("KATA_HOME")
	writeCatalog(t, "active_daemon = \"beta\"\n\n"+
		"[[daemon]]\nname = \"mine\"\nlocal = true\n\n"+
		"[[daemon]]\nname = \"alpha\"\nurl = \""+alpha.URL+"\"\nallow_insecure = true\n\n"+
		"[[daemon]]\nname = \"beta\"\nurl = \"https://kata.example.com:7474/base\"\ntoken_env = \"BETA_TOKEN\"\n\n"+
		"[[daemon]]\nname = \"inline\"\nurl = \"https://inline.example.com\"\ntoken = \"secret\"\n")
	gateway := newGateway(t, newLocator(alpha.target()))

	got := as[model.DaemonsLoaded](t, run(t, gateway, model.LoadDaemons{Request: 4}))
	want := []model.DaemonEntry{
		{Name: "mine", Endpoint: "local", Local: true},
		{Name: "alpha", Endpoint: strings.TrimPrefix(alpha.URL, "http://"), AllowInsecure: true, URL: alpha.URL},
		{Name: "beta", Endpoint: "kata.example.com:7474", Token: true, Current: true, URL: "https://kata.example.com:7474/base", TokenEnv: "BETA_TOKEN", TokenSig: CatalogEntry{TokenEnv: "BETA_TOKEN"}.TokenSig()},
		{Name: "inline", Endpoint: "inline.example.com", Token: true, URL: "https://inline.example.com", InlineToken: true, TokenSig: CatalogEntry{InlineToken: "secret"}.TokenSig()},
	}
	if got.Err != nil || got.Request != 4 || !slices.Equal(got.Entries, want) || got.ConfigPath != filepath.Join(home, "config.toml") {
		t.Fatalf("daemons %+v, want %+v from %s", got, want, filepath.Join(home, "config.toml"))
	}

	t.Setenv("KATA_SERVER", alpha.URL)
	for _, e := range as[model.DaemonsLoaded](t, run(t, gateway, model.LoadDaemons{Request: 5})).Entries {
		if e.Current {
			t.Errorf("%s is current although KATA_SERVER names another daemon", e.Name)
		}
	}
}

func TestGatewayNamesTheDaemonAWorkspacePinSelectsNotTheActiveOne(t *testing.T) {
	beta := startKata(t, "0.21.0")
	t.Setenv("ALPHA_TOKEN", "alpha-secret")
	writeCatalog(t, "active_daemon = \"alpha\"\n\n"+
		"[[daemon]]\nname = \"alpha\"\nurl = \"https://alpha.example.com\"\ntoken_env = \"ALPHA_TOKEN\"\n\n"+
		"[[daemon]]\nname = \"beta\"\nurl = \""+beta.URL+"\"\nallow_insecure = true\n")
	gateway := newGateway(t, newLocator(beta.target()))
	workspace, _ := project(t, gateway, "demo")
	gateway.mu.Lock()
	clear(gateway.clients)
	gateway.mu.Unlock()
	for name, pin := range map[string]string{
		"daemon": "daemon = \"beta\"",
		"url":    "url = \"" + beta.URL + "/\"",
		"other":  "url = \"https://elsewhere.example.com\"",
	} {
		pinned := "version = 1\n[server]\n" + pin + "\n"
		if err := os.WriteFile(filepath.Join(workspace, ".kata.local.toml"), []byte(pinned), 0o600); err != nil {
			t.Fatal(err)
		}
		gateway.mu.Lock()
		clear(gateway.clients)
		gateway.mu.Unlock()
		loaded := as[model.ProjectLoaded](t, run(t, gateway, model.LoadProject{Workspace: workspace}))
		want := "beta"
		if name != "daemon" {
			want = "" // a url pin is reached with the global token, and an unmatched one has no entry: no entry's token may follow
		}
		if loaded.Daemon.Name != want {
			t.Fatalf("%s pin: loaded %+v, want the connection named %q, never the active alpha", name, loaded, want)
		}
		c, err := gateway.client(context.Background(), workspace)
		if err != nil || c.entry.Name != want || c.entry.TokenEnv != "" {
			t.Fatalf("%s pin: entry %+v err %v, want %q's entry", name, c.entry, err, want)
		}
	}
}

func TestGatewayDaemonsWithoutACatalogIsEmptyAndNamesTheFile(t *testing.T) {
	alpha := startKata(t, "0.21.0")
	gateway := newGateway(t, newLocator(alpha.target()))
	got := as[model.DaemonsLoaded](t, run(t, gateway, model.LoadDaemons{Request: 1}))
	if got.Err != nil || len(got.Entries) != 0 || got.ConfigPath != filepath.Join(os.Getenv("KATA_HOME"), "config.toml") {
		t.Fatalf("daemons %+v", got)
	}

	writeCatalog(t, "[[daemon]]\nname = \"broken\"\n")
	if bad := as[model.DaemonsLoaded](t, run(t, gateway, model.LoadDaemons{Request: 2})); bad.Err == nil || !strings.Contains(bad.Err.Error(), "exactly one of local or url") {
		t.Fatalf("a catalog kata would refuse answered %+v", bad)
	}
}

func TestWorkspacePinFollowsKatasRules(t *testing.T) {
	t.Setenv("KATA_SERVER", "")
	write := func(dir, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, ".kata.local.toml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const pin = "version = 1\n[server]\ndaemon = \"beta\"\n"
	git := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	t.Run("a pin above the workspace boundary is ignored", func(t *testing.T) {
		parent := t.TempDir()
		write(parent, pin)
		workspace := filepath.Join(parent, "ws")
		if err := os.MkdirAll(workspace, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(workspace, ".kata.toml"), []byte("version = 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := workspacePin(context.Background(), workspace); err != nil || got.Daemon != "" || got.URL != "" {
			t.Fatalf("pin %+v err %v, want none from above the boundary", got, err)
		}
	})
	t.Run("a pin at the boundary is read", func(t *testing.T) {
		workspace := t.TempDir()
		if err := os.WriteFile(filepath.Join(workspace, ".kata.toml"), []byte("version = 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		write(workspace, pin)
		if got, err := workspacePin(context.Background(), workspace); err != nil || got.Daemon != "beta" {
			t.Fatalf("pin %+v err %v, want beta", got, err)
		}
	})
	t.Run("a git-tracked pin is ignored", func(t *testing.T) {
		repo := t.TempDir()
		git(repo, "init", "-q")
		write(repo, pin)
		if got, err := workspacePin(context.Background(), repo); err != nil || got.Daemon != "beta" {
			t.Fatalf("untracked pin %+v err %v, want beta", got, err)
		}
		git(repo, "add", "-f", ".kata.local.toml")
		git(repo, "commit", "-q", "-m", "x")
		if got, err := workspacePin(context.Background(), repo); err != nil || got.Daemon != "" || got.URL != "" {
			t.Fatalf("tracked pin %+v err %v, want none", got, err)
		}
	})
	t.Run("a malformed pin is an error that names no daemon", func(t *testing.T) {
		workspace := t.TempDir()
		if err := os.WriteFile(filepath.Join(workspace, ".kata.toml"), []byte("version = 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		write(workspace, "version = 1\n[server\n")
		if _, err := workspacePin(context.Background(), workspace); err == nil {
			t.Fatal("malformed pin read without error")
		}
		catalog := Catalog{Active: "alpha", Daemons: []CatalogEntry{{Name: "alpha", URL: "https://alpha.example.com"}}}
		if name, _ := resolveEntry(context.Background(), time.Second, workspace, catalog, ""); name != "" {
			t.Fatalf("named %q, want the active alpha never chosen for a pin kata would refuse", name)
		}
	})
	t.Run("a url pin is unnamed and carries no entry's token", func(t *testing.T) {
		// kata reaches a [server].url pin with the global token, so even an entry at the same origin must not be attached.
		workspace := t.TempDir()
		if err := os.WriteFile(filepath.Join(workspace, ".kata.toml"), []byte("version = 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		write(workspace, "version = 1\n[server]\nurl = \"HTTPS://Beta.Example.com:443/\"\n")
		catalog := Catalog{Active: "alpha", Daemons: []CatalogEntry{
			{Name: "alpha", URL: "https://alpha.example.com"},
			{Name: "beta", URL: "https://beta.example.com", TokenEnv: "BETA_TOKEN", InlineToken: ""},
		}}
		if name, entry := resolveEntry(context.Background(), time.Second, workspace, catalog, ""); name != "" || entry.Name != "" || entry.TokenEnv != "" {
			t.Fatalf("named %q with entry %+v, want an unnamed connection", name, entry)
		}
	})
	t.Run("a local profile as active_daemon is not selected", func(t *testing.T) {
		// kata honours active_daemon only for a remote; a local profile falls through to the default local daemon.
		workspace := t.TempDir()
		catalog := Catalog{Active: "mine", Daemons: []CatalogEntry{{Name: "mine", Local: true}}}
		if name, entry := resolveEntry(context.Background(), time.Second, workspace, catalog, ""); name != "" || entry.Name != "" {
			t.Fatalf("named %q with entry %+v, want unnamed", name, entry)
		}
		catalog = Catalog{Active: "prof", Daemons: []CatalogEntry{{Name: "prof", Local: true, Home: "/h", InstanceUID: profileInstanceUID}}}
		if name, _ := resolveEntry(context.Background(), time.Second, workspace, catalog, ""); name != "prof" {
			t.Fatalf("named %q, want the local profile kata connects to", name)
		}
		catalog = Catalog{Active: "far", Daemons: []CatalogEntry{{Name: "far", URL: "https://far.example.com"}}}
		if name, _ := resolveEntry(context.Background(), time.Second, workspace, catalog, ""); name != "far" {
			t.Fatalf("named %q, want the remote active daemon far", name)
		}
	})
	t.Run("an ended context makes the pin read return at once", func(t *testing.T) {
		repo := t.TempDir()
		git(repo, "init", "-q")
		write(repo, pin)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		start := time.Now()
		_, err := workspacePin(ctx, repo)
		if err == nil || time.Since(start) > 2*time.Second {
			t.Fatalf("err %v after %v, want an unverifiable-pin error without waiting on git", err, time.Since(start))
		}
	})
}

func TestGatewayDaemonsPageMarksTheDaemonTheWorkspaceConnectionNames(t *testing.T) {
	beta := startKata(t, "0.21.0")
	writeCatalog(t, "active_daemon = \"alpha\"\n\n"+
		"[[daemon]]\nname = \"alpha\"\nurl = \"https://alpha.example.com\"\n\n"+
		"[[daemon]]\nname = \"beta\"\nurl = \""+beta.URL+"\"\nallow_insecure = true\n")
	gateway := newGateway(t, newLocator(beta.target()))
	workspace, _ := project(t, gateway, "demo")
	for name, c := range map[string]struct{ pin, want string }{
		"daemon pin": {"daemon = \"beta\"", "beta"},
		"url pin":    {"url = \"" + beta.URL + "/\"", ""}, // an unnamed connection marks no entry
		"no pin":     {"", "alpha"},
	} {
		text := "version = 1\n"
		if c.pin != "" {
			text += "[server]\n" + c.pin + "\n"
		}
		if err := os.WriteFile(filepath.Join(workspace, ".kata.local.toml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		gateway.mu.Lock()
		clear(gateway.clients)
		gateway.mu.Unlock()
		as[model.ProjectLoaded](t, run(t, gateway, model.LoadProject{Workspace: workspace}))
		var current []string
		for _, e := range as[model.DaemonsLoaded](t, run(t, gateway, model.LoadDaemons{Request: 1, Workspace: workspace})).Entries {
			if e.Current {
				current = append(current, e.Name)
			}
		}
		if want := []string(nil); c.want != "" {
			want = []string{c.want}
			if !slices.Equal(current, want) {
				t.Fatalf("%s: current %v, want %v", name, current, want)
			}
		} else if len(current) != 0 {
			t.Fatalf("%s: current %v, want none", name, current)
		}
	}
}

func TestResolvedEntryReadsTheGitCheckedPinOnItsOwnDeadline(t *testing.T) {
	t.Setenv("KATA_SERVER", "")
	repo := t.TempDir()
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("git unavailable: %v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(repo, ".kata.local.toml"), []byte("version = 1\n[server]\ndaemon = \"beta\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog := Catalog{Active: "alpha", Daemons: []CatalogEntry{
		{Name: "alpha", URL: "https://alpha.example.com"}, {Name: "beta", URL: "https://beta.example.com"},
	}}
	// The caller's context is live, but a connect that spent most of its own would leave nothing for git: the pin read gets its own deadline.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if name, _ := resolveEntry(ctx, 10*time.Second, repo, catalog, ""); name != "beta" {
		t.Fatalf("named %q, want the pinned beta", name)
	}
	ended, stop := context.WithCancel(context.Background())
	stop()
	if name, _ := resolveEntry(ended, 10*time.Second, repo, catalog, ""); name != "" {
		t.Fatalf("named %q after the caller ended, want the pin read to give up unnamed", name)
	}
}

func TestCurrentDaemonBeforeAnyConnectionFollowsThePinAndThePlainLocalRule(t *testing.T) {
	t.Setenv("KATA_SERVER", "")
	beta := startKata(t, "0.21.0")
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, ".kata.toml"), []byte("version = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gateway := &Gateway{deadline: 10 * time.Second, clients: map[string]*Client{}}
	catalog := Catalog{Active: "alpha", Daemons: []CatalogEntry{{Name: "alpha", URL: "https://alpha.example.com"}, {Name: "beta", URL: beta.URL}}}
	if got := gateway.currentDaemon(context.Background(), catalog, workspace); got != "alpha" {
		t.Fatalf("no pin: current %q, want the active alpha", got)
	}
	pin := filepath.Join(workspace, ".kata.local.toml")
	if err := os.WriteFile(pin, []byte("version = 1\n[server]\ndaemon = \"beta\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := gateway.currentDaemon(context.Background(), catalog, workspace); got != "beta" {
		t.Fatalf("pinned: current %q, want the pinned beta, not the active alpha", got)
	}
	if err := os.Remove(pin); err != nil {
		t.Fatal(err)
	}
	catalog = Catalog{Active: "mine", Daemons: []CatalogEntry{{Name: "mine", Local: true}}}
	if got := gateway.currentDaemon(context.Background(), catalog, workspace); got != "" {
		t.Fatalf("plain local active: current %q, want none, as the Pane connects to the default local daemon", got)
	}
}

func TestClientConnectsWithoutHoldingTheGatewayLockAndSharesOneClientPerWorkspace(t *testing.T) {
	kata := startKata(t, "0.21.0")
	var gateway *Gateway
	var locked, arrived atomic.Int32
	gateway = NewGateway(func(ctx context.Context, _ string) (Target, error) {
		if !gateway.mu.TryLock() {
			locked.Add(1)
		} else {
			gateway.mu.Unlock()
		}
		arrived.Add(1)
		// Long enough for the second caller to arrive and wait: it must not start a second locate.
		time.Sleep(100 * time.Millisecond)
		return kata.target(), nil
	})
	t.Cleanup(gateway.Close)
	clients := make([]*Client, 2)
	var wg sync.WaitGroup
	for i := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := gateway.client(context.Background(), "w")
			if err != nil {
				t.Error(err)
			}
			clients[i] = c
		}()
	}
	wg.Wait()
	if locked.Load() != 0 || arrived.Load() != 1 {
		t.Fatalf("gateway lock held in %d of %d locates, want it free and one locate for both calls", locked.Load(), arrived.Load())
	}
	if clients[0] == nil || clients[0] != clients[1] {
		t.Fatalf("clients %p and %p, want one shared client for the workspace", clients[0], clients[1])
	}
}

// An agent-request write asked on a connection the Gateway has since left is not sent; one asked on the current connection is.
func TestGatewayDoesNotSendAnAgentWriteAskedOnAnOlderConnection(t *testing.T) {
	unreachable := Locator(func(context.Context, string) (Target, error) { return Target{}, errors.New("no daemon") })
	gateway := newGateway(t, newLocator(Target{}))
	gateway.install("beta", unreachable, "", nil, 2)
	for _, cmd := range []model.Cmd{
		model.RaiseAgentAttention{Connection: 1, UID: "u1"},
		model.ClearAgentAttention{Connection: 1, UID: "u1"},
	} {
		written := as[model.AgentAttentionWritten](t, run(t, gateway, cmd))
		if !written.NotSent || !errors.Is(written.Err, errStaleConnection) || written.Connection != 1 {
			t.Errorf("%T asked on connection 1 answered %+v, want the stale answer", cmd, written)
		}
	}
	written := as[model.AgentAttentionWritten](t, run(t, gateway, model.ClearAgentAttention{Connection: 2, UID: "u1"}))
	if errors.Is(written.Err, errStaleConnection) {
		t.Error("a write on the current connection was refused as stale")
	}
}

// A switch that lands while a write waits on its dial does not send the write to the new daemon.
func TestGatewayDoesNotSendAnAgentWriteDialedAcrossASwitch(t *testing.T) {
	alpha := startKata(t, "0.21.0")
	beta := newLocator(alpha.target())
	gateway := newGateway(t, newLocator(Target{}))
	dialing, release := make(chan struct{}), make(chan struct{})
	gateway.locate = func(context.Context, string) (Target, error) {
		close(dialing)
		<-release
		return alpha.target(), nil
	}
	answered := make(chan model.Msg, 1)
	go gateway.Run(context.Background(), model.RaiseAgentAttention{Connection: 0, UID: "u1"}, answered)
	<-dialing
	gateway.install("beta", beta.locate, "", nil, 1)
	close(release)
	written := as[model.AgentAttentionWritten](t, <-answered)
	if !written.NotSent {
		t.Fatalf("the raise answered %+v, want it not sent (Stale)", written)
	}
	if n := beta.calls.Load(); n != 0 {
		t.Fatalf("the new daemon was located %d times for the old connection's raise", n)
	}
}

// A switch that lands while any write that carries a connection waits on its dial does not send the write to the new daemon, and the
// write answers as not sent, with the connection it was asked on.
func TestGatewayDoesNotSendAnyWriteDialedAcrossASwitch(t *testing.T) {
	writes := []model.Cmd{
		model.ClearAttention{UID: "u1"},
		model.MoveBoardCardCmd{UID: "u1"},
		model.CreateTokenCmd{Name: "t", File: filepath.Join(t.TempDir(), "secret")},
		model.TurnOnEmbeddings{},
		model.RestartKataDaemon{},
		model.RestartKataDaemon{Route: true},
		model.RaiseAgentAttention{UID: "u1"},
		model.ClearAgentAttention{UID: "u1"},
		model.SaveDraft{UID: "u1", Comment: true},
		model.SaveDraft{UID: "u1"},
		model.CreateIssueCmd{Title: "t"},
		model.CloseIssueCmd{UID: "u1"},
		model.ReopenIssueCmd{UID: "u1"},
		model.MoveToProjectCmd{UID: "u1", ToProjectUID: "p2"},
		model.MoveToProjectCmd{UID: "u1", ToProjectUID: "p2", DryRun: true},
		model.WriteField{UID: "u1", Action: model.AddLabelAction, Value: "x"},
		model.SetDatesCmd{UID: "u1"},
		model.DeleteIssueCmd{UID: "u1"},
		model.RestoreIssueCmd{UID: "u1"},
		model.UnlinkAttachment{UID: "u1", ID: "a1"},
		model.AttachFile{UID: "u1", Path: "f"},
		model.CreateRecurrenceCmd{UID: "u1"},
		model.ChangeRecurrenceCmd{UID: "u1"},
		model.StopRecurrenceCmd{UID: "u1"},
		model.CreateProject{Name: "p"},
		model.BindProject{Name: "p"},
		model.RevokeTokenCmd{ID: 7},
		model.SaveJobCmd{UID: "j1"},
		model.ArchiveJobCmd{UID: "j1"},
		model.RestoreJobCmd{UID: "j1"},
		model.RequestJobRun{JobUID: "j1"},
		model.RequestRunCancel{RunUID: "r1"},
		model.ReapRun{RunUID: "r1", Token: 3},
		model.SaveWorkflow{UID: "w1", Definition: "{}"},
		model.ArchiveWorkflow{UID: "w1"},
		model.RestoreWorkflow{UID: "w1"},
		model.SendAgentMessage{UID: "u1", Address: "a", Message: "m"},
		model.ForgetAgentRecord{UID: "u1"},
		model.HandOffAgent{UID: "u1"},
		model.UndoChange{Entry: model.UndoEntry{ID: 4}},
		model.LeaveFederation{Draft: model.FederationLeaveDraft{ProjectID: 5}},
		model.EnrollFederation{},
		model.SetFederationSpokeName{HubURL: "https://hub", Name: "alpha"},
	}
	for _, cmd := range writes {
		t.Run(fmt.Sprintf("%T", cmd), func(t *testing.T) {
			alpha, beta := startKata(t, "0.21.0"), startKata(t, "0.21.0")
			var received atomic.Int32
			hook := func(http.ResponseWriter, *http.Request) bool { received.Add(1); return false }
			beta.intercept.Store(&hook)
			betaLocator := newLocator(beta.target())
			gateway := newGateway(t, newLocator(Target{}))
			dialing, release := make(chan struct{}), make(chan struct{})
			gateway.install("alpha", func(context.Context, string) (Target, error) {
				close(dialing)
				<-release
				return alpha.target(), nil
			}, "", nil, 0)
			answered := make(chan model.Msg, 1)
			go gateway.Run(context.Background(), cmd, answered)
			<-dialing
			gateway.install("beta", betaLocator.locate, "", nil, 1)
			close(release)
			msg := <-answered
			answer := reflect.ValueOf(msg)
			if answer.Kind() != reflect.Struct || !answer.FieldByName("NotSent").IsValid() || !answer.FieldByName("NotSent").Bool() {
				t.Fatalf("answered %T %+v, want it not sent", msg, msg)
			}
			if answer.FieldByName("Connection").Int() != 0 {
				t.Errorf("the answer carries connection %d, want the 0 the write was asked on", answer.FieldByName("Connection").Int())
			}
			if n, calls := received.Load(), betaLocator.calls.Load(); n != 0 || calls != 0 {
				t.Fatalf("the new daemon received %d requests and was located %d times for the old connection's write", n, calls)
			}
		})
	}
}

// A write that is sent answers with the connection it was asked on, whether it landed or failed, so the Pane does not drop it as an
// older daemon's answer. The answers a client builds itself (a draft's, a move's) carry it too.
func TestGatewayWriteAnswersCarryTheConnectionTheyWereAskedOn(t *testing.T) {
	kata := startKata(t, "0.21.0")
	gateway := newGateway(t, newLocator(kata.target()))
	gateway.install("alpha", newLocator(kata.target()).locate, "", nil, 3)
	workspace := t.TempDir()
	saved := as[model.ProjectSaved](t, run(t, gateway, model.BindProject{Connection: 3, Workspace: workspace, Actor: "tester", Name: "demo"}))
	if saved.Err != nil || saved.Connection != 3 || saved.NotSent {
		t.Fatalf("bound %+v, want a sent answer on connection 3", saved)
	}
	created := as[model.IssueCreated](t, run(t, gateway, model.CreateIssueCmd{Connection: 3, Workspace: workspace, Actor: "tester", ProjectID: saved.Project.ID, Title: "t", Body: "b"}))
	if created.Err != nil || created.Connection != 3 || created.NotSent {
		t.Fatalf("created %+v, want a sent answer on connection 3", created)
	}
	drafted := as[model.DraftSaved](t, run(t, gateway, model.SaveDraft{Connection: 3, Workspace: workspace, UID: created.UID, ProjectID: saved.Project.ID, Actor: "tester", BaseText: "b", Text: "b2"}))
	if drafted.Connection != 3 {
		t.Fatalf("draft answer %+v, want connection 3", drafted)
	}
	written := as[model.FieldWritten](t, run(t, gateway, model.WriteField{Connection: 3, Workspace: workspace, UID: created.UID, ProjectID: saved.Project.ID, Actor: "tester", Action: model.AddLabelAction, Value: "x"}))
	if written.Err != nil || written.Connection != 3 || written.NotSent {
		t.Fatalf("field answer %+v, want a sent answer on connection 3", written)
	}
	failed := as[model.FieldWritten](t, run(t, gateway, model.WriteField{Connection: 3, Workspace: workspace, UID: "no-such", ProjectID: saved.Project.ID, Actor: "tester", Action: model.AddLabelAction, Value: "x"}))
	if failed.Err == nil || failed.Connection != 3 || failed.NotSent {
		t.Fatalf("failed field answer %+v, want a failure that was sent, on connection 3", failed)
	}
}
