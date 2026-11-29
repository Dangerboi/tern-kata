package data

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// restartFixture is a connected local daemon and a fake kata on PATH that records its arguments and KATA_HOME and then runs script.
type restartFixture struct {
	g   *Gateway
	log string
}

func newRestartFixture(t *testing.T, remote bool, script string) *restartFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake kata is a shell script")
	}
	kata := startKata(t, "0.21.0")
	target := kata.target()
	target.Remote = remote
	f := &restartFixture{g: newGateway(t, newLocator(target)), log: filepath.Join(t.TempDir(), "kata.log")}
	bin := t.TempDir()
	body := "#!/bin/sh\necho \"$@\" >> '" + f.log + ".args'\necho \"$KATA_HOME\" >> '" + f.log + ".home'\necho \"db=$KATA_DB dsn=$KATA_DSN schema=$KATA_POSTGRES_SCHEMA\" >> '" + f.log + ".storage'\n" + script
	if err := os.WriteFile(filepath.Join(bin, "kata"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return f
}

func (f *restartFixture) logged(t *testing.T, suffix string) string {
	t.Helper()
	raw, err := os.ReadFile(f.log + suffix)
	if err != nil {
		t.Fatalf("kata did not run: %v", err)
	}
	return string(raw)
}

func TestRestartDaemonRunsDaemonRestartWithTheDaemonsHome(t *testing.T) {
	t.Setenv("KATA_DB", "/pane.db")
	t.Setenv("KATA_DSN", "postgres://u:pw@h/db")
	t.Setenv("KATA_POSTGRES_SCHEMA", "pane_schema")
	f := newRestartFixture(t, false, "exit 0\n")
	home := os.Getenv("KATA_HOME")
	if err := f.g.RestartDaemon(t.Context(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if got := f.logged(t, ".args"); got != "daemon restart\n" {
		t.Errorf("kata ran with %q, want only `daemon restart`", got)
	}
	if got := f.logged(t, ".home"); got != home+"\n" {
		t.Errorf("KATA_HOME %q, want %q", got, home)
	}
	if got := f.logged(t, ".storage"); got != "db=/pane.db dsn=postgres://u:pw@h/db schema=pane_schema\n" {
		t.Errorf("kata saw %q, want the Pane's storage variables for the default daemon", got)
	}
}

func TestRestartDaemonOfACatalogProfileRunsWithTheProfilesHome(t *testing.T) {
	f := newRestartFixture(t, false, "exit 0\n")
	profileHome := t.TempDir()
	writeCatalog(t, "active_daemon = \"work\"\n\n[[daemon]]\nname = \"work\"\nlocal = true\nhome = '"+profileHome+"'\ninstance_uid = \"01ARZ3NDEKTSV4RRFFQ69G5FAV\"\n")
	t.Setenv("KATA_DB", "/pane.db")
	t.Setenv("KATA_DSN", "postgres://u:pw@h/db")
	t.Setenv("KATA_POSTGRES_SCHEMA", "pane_schema")
	if err := f.g.RestartDaemon(t.Context(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if got := f.logged(t, ".home"); got != profileHome+"\n" {
		t.Errorf("KATA_HOME %q, want the profile's home %q", got, profileHome)
	}
	if got := f.logged(t, ".args"); strings.Contains(got, "--daemon") {
		t.Errorf("kata ran with %q; `daemon restart` refuses --daemon", got)
	}
	if got := f.logged(t, ".storage"); got != "db= dsn= schema=\n" {
		t.Errorf("kata saw %q, want none of the Pane's storage variables", got)
	}
}

func TestRestartDaemonKataFailingReturnsItsLastStderrLine(t *testing.T) {
	f := newRestartFixture(t, false, "echo 'restarting' >&2\necho 'daemon pid 7 is from an older kata release' >&2\necho >&2\nexit 3\n")
	err := f.g.RestartDaemon(t.Context(), t.TempDir())
	if err == nil || err.Error() != "daemon pid 7 is from an older kata release" {
		t.Errorf("error %v, want kata's last line only", err)
	}
}

func TestRestartDaemonKataNotAnsweringInTimeIsKilledAndReportedAsATimeout(t *testing.T) {
	old := kataRunTimeout
	kataRunTimeout = 200 * time.Millisecond
	t.Cleanup(func() { kataRunTimeout = old })
	f := newRestartFixture(t, false, "exec sleep 30\n")
	start := time.Now()
	err := f.g.RestartDaemon(t.Context(), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "kata did not answer within 200ms") {
		t.Errorf("error %v, want that kata did not answer in time", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("the restart took %v; kata was not killed", time.Since(start))
	}
}

func TestRestartDaemonRefusesARemoteDaemonAndRunsNothing(t *testing.T) {
	f := newRestartFixture(t, true, "exit 0\n")
	err := f.g.RestartDaemon(t.Context(), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "kata daemon restart") {
		t.Errorf("error %v, want the instruction to restart it on its machine", err)
	}
	if _, statErr := os.Stat(f.log + ".args"); statErr == nil {
		t.Error("kata ran for a remote daemon")
	}
}

// restartRoute is a daemon of the given version answering POST /api/v1/embeddings/local/restart with code and body, counting those
// requests, and a fake kata on PATH that records whether it ran.
func restartRoute(t *testing.T, version string, code int, body map[string]any) (*restartFixture, *atomic.Int32) {
	t.Helper()
	f := newRestartFixture(t, false, "exit 0\n")
	hits := new(atomic.Int32)
	server := startKata(t, version)
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v1/embeddings/local/restart" || r.Method != http.MethodPost {
			return false
		}
		hits.Add(1)
		if code == http.StatusAccepted {
			server.replace(version)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
		return true
	}
	server.intercept.Store(&hook)
	f.g = newGateway(t, newLocator(server.target()))
	return f, hits
}

func TestRestartThroughTheRouteDoesNotRunKata(t *testing.T) {
	f, hits := restartRoute(t, "0.24.0", http.StatusAccepted, map[string]any{"provider": "none", "download_bytes": 0, "ollama_available": false, "can_change": true, "restart_in_progress": true})
	done := as[model.KataDaemonRestarted](t, run(t, f.g, model.RestartKataDaemon{Workspace: t.TempDir(), Route: true, Connection: 3}))
	if done.Err != nil || done.Connection != 3 || hits.Load() != 1 {
		t.Fatalf("answer %+v after %d POSTs, want success for connection 3 after one", done, hits.Load())
	}
	if _, err := os.Stat(f.log + ".args"); err == nil {
		t.Error("kata ran although the route restarted the daemon")
	}
}

func TestRestartThroughTheRouteSaysWhatEachRefusalMeans(t *testing.T) {
	for name, tc := range map[string]struct {
		code int
		want string
	}{
		"403": {http.StatusForbidden, "this account is not a daemon administrator, so it may not restart the daemon (kata: nope)"},
		"404": {http.StatusNotFound, "this daemon has no search by meaning setup to restart for (kata: nope)"},
		"409": {http.StatusConflict, "nope"},
	} {
		f, _ := restartRoute(t, "0.24.0", tc.code, map[string]any{"status": tc.code, "error": map[string]any{"code": "x", "message": "nope"}})
		done := as[model.KataDaemonRestarted](t, run(t, f.g, model.RestartKataDaemon{Workspace: t.TempDir(), Route: true}))
		if done.Err == nil || done.Err.Error() != tc.want {
			t.Errorf("%s: error %v, want %q", name, done.Err, tc.want)
		}
	}
}

func TestRestartAskedForTheRouteOfAnOlderDaemonRunsKata(t *testing.T) {
	f, hits := restartRoute(t, "0.23.0", http.StatusAccepted, map[string]any{})
	done := as[model.KataDaemonRestarted](t, run(t, f.g, model.RestartKataDaemon{Workspace: t.TempDir(), Route: true}))
	if done.Err != nil || hits.Load() != 0 {
		t.Fatalf("answer %+v after %d POSTs, want success without the route", done, hits.Load())
	}
	if got := f.logged(t, ".args"); got != "daemon restart\n" {
		t.Errorf("kata ran with %q, want `daemon restart`", got)
	}
}

func TestRestartWithoutTheRouteRunsKataEvenOnANewDaemon(t *testing.T) {
	f, hits := restartRoute(t, "0.24.0", http.StatusAccepted, map[string]any{})
	done := as[model.KataDaemonRestarted](t, run(t, f.g, model.RestartKataDaemon{Workspace: t.TempDir()}))
	if done.Err != nil || hits.Load() != 0 || f.logged(t, ".args") != "daemon restart\n" {
		t.Fatalf("answer %+v after %d POSTs, want `kata daemon restart` and no route", done, hits.Load())
	}
}

// A status read right after the restart's 202 that kata answers with an error envelope reaches the Pane as that error, carrying
// kata's own words, so the Pane shows the reason rather than a bare failure.
func TestAStatusReadAnsweredWithAnErrorEnvelopeAfterTheRestartCarriesKatasMessage(t *testing.T) {
	f := newRestartFixture(t, false, "exit 0\n")
	server := startKata(t, "0.24.0")
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v1/embeddings/local/restart" && r.URL.Path != "/api/v1/embeddings/local" {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			server.replace("0.24.0")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"provider": "none", "download_bytes": 0, "ollama_available": false, "can_change": true, "restart_in_progress": true})
			return true
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": 503, "error": map[string]any{"code": "unavailable", "message": "the daemon is still starting"}})
		return true
	}
	server.intercept.Store(&hook)
	f.g = newGateway(t, newLocator(server.target()))
	workspace := t.TempDir()

	if done := as[model.KataDaemonRestarted](t, run(t, f.g, model.RestartKataDaemon{Workspace: workspace, Route: true})); done.Err != nil {
		t.Fatalf("restart answered %v, want success", done.Err)
	}
	loaded := as[model.EmbeddingsStatusLoaded](t, run(t, f.g, model.LoadEmbeddingsStatus{Workspace: workspace, Request: 5}))
	if loaded.Err == nil || loaded.Err.Error() != "the daemon is still starting" || loaded.Request != 5 {
		t.Fatalf("status read %+v, want kata's error line for request 5", loaded)
	}
}

// The old daemon keeps serving for a while after the restart's 202. The connection made again afterwards must read the version of
// the daemon that replaced it, not cache the old one's.
func TestRestartThroughTheRouteWaitsForTheOldDaemonToBeReplacedBeforeReconnecting(t *testing.T) {
	restartPoll = time.Millisecond
	t.Cleanup(func() { restartPoll = 250 * time.Millisecond })
	server := startKata(t, "0.24.0")
	var reads atomic.Int32
	var accepted atomic.Bool
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.URL.Path == "/api/v1/embeddings/local/restart" && r.Method == http.MethodPost:
			accepted.Store(true)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"provider": "none", "download_bytes": 0, "ollama_available": false, "can_change": true, "restart_in_progress": true})
			return true
		case r.URL.Path == "/api/v1/instance" && accepted.Load() && reads.Add(1) == 3:
			server.replace("0.25.0")
		}
		return false
	}
	server.intercept.Store(&hook)
	g := newGateway(t, newLocator(server.target()))
	workspace := t.TempDir()
	done := as[model.KataDaemonRestarted](t, run(t, g, model.RestartKataDaemon{Workspace: workspace, Route: true}))
	if done.Err != nil {
		t.Fatal(done.Err)
	}
	c, err := g.client(t.Context(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.daemonVersion(); got != "v0.25.0" {
		t.Errorf("the connection holds version %s after the restart, want the replacement's v0.25.0", got)
	}
}

// A daemon that is gone after the 202 ends the wait too: the next connection is made to whatever answers then.
func TestRestartThroughTheRouteReconnectsOnceTheOldDaemonIsGone(t *testing.T) {
	restartPoll = time.Millisecond
	t.Cleanup(func() { restartPoll = 250 * time.Millisecond })
	old := startKata(t, "0.24.0")
	next := startKata(t, "0.25.0")
	locate := newLocator(old.target())
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v1/embeddings/local/restart" || r.Method != http.MethodPost {
			return false
		}
		locate.target.Store(&Target{Client: next.target().Client})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"provider": "none", "download_bytes": 0, "ollama_available": false, "can_change": true, "restart_in_progress": true})
		go old.Server.Close()
		return true
	}
	old.intercept.Store(&hook)
	g := newGateway(t, locate)
	workspace := t.TempDir()
	done := as[model.KataDaemonRestarted](t, run(t, g, model.RestartKataDaemon{Workspace: workspace, Route: true}))
	if done.Err != nil {
		t.Fatal(done.Err)
	}
	c, err := g.client(t.Context(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.daemonVersion(); got != "v0.25.0" {
		t.Errorf("the connection holds version %s, want the new daemon's v0.25.0", got)
	}
}

// A daemon still the old one when the wait runs out fails the restart instead of handing back its connection.
func TestRestartThroughTheRouteFailsWhenTheDaemonIsNeverReplaced(t *testing.T) {
	restartPoll, restartWait = time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { restartPoll, restartWait = 250*time.Millisecond, 30*time.Second })
	server := startKata(t, "0.24.0")
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v1/embeddings/local/restart" || r.Method != http.MethodPost {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"provider": "none", "download_bytes": 0, "ollama_available": false, "can_change": true, "restart_in_progress": true})
		return true
	}
	server.intercept.Store(&hook)
	g := newGateway(t, newLocator(server.target()))
	done := as[model.KataDaemonRestarted](t, run(t, g, model.RestartKataDaemon{Workspace: t.TempDir(), Route: true}))
	if done.Err == nil || !strings.Contains(done.Err.Error(), "did not restart") {
		t.Errorf("error %v, want that the daemon did not restart in time", done.Err)
	}
}
