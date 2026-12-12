package data

import (
	"context"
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

// setRestartTiming sets the restart wait's poll and budget for the test and restores the values it found.
func setRestartTiming(t *testing.T, poll, wait time.Duration) {
	t.Helper()
	savedPoll, savedStatus, savedWait := restartPoll, restartStatusPoll, restartWait
	restartPoll, restartStatusPoll, restartWait = poll, poll, wait
	t.Cleanup(func() { restartPoll, restartStatusPoll, restartWait = savedPoll, savedStatus, savedWait })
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
	f.g.connection = 3 // the Pane asked on connection 3, the one the Gateway holds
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
	setRestartTiming(t, time.Millisecond, restartWait)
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
		case r.URL.Path == "/api/v1/health" && accepted.Load() && reads.Add(1) == 3:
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
	setRestartTiming(t, time.Millisecond, restartWait)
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
	setRestartTiming(t, time.Millisecond, 50*time.Millisecond)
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

// kata keeps its instance uid across a restart and the replacement answers at the same address. The wait still ends, by the start
// time health reports, which is all that tells the two daemons apart.
func TestRestartThroughTheRouteEndsWhenOnlyTheStartTimeChanges(t *testing.T) {
	setRestartTiming(t, time.Millisecond, 5*time.Second)
	server := startKata(t, "0.24.0")
	g := newGateway(t, newLocator(server.target()))
	workspace := t.TempDir()
	c, err := g.client(t.Context(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	uid := func() string {
		instance, err := c.InstanceWithResponse(t.Context())
		if err != nil || instance.JSON200 == nil {
			t.Fatalf("instance read: %v", err)
		}
		return instance.JSON200.InstanceUID
	}
	before := uid()
	var healthReads atomic.Int32
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.URL.Path == "/api/v1/health" && healthReads.Add(1) == 4:
			server.replace("0.25.0")
		case r.URL.Path == "/api/v1/embeddings/local/restart" && r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"provider": "none", "download_bytes": 0, "ollama_available": false, "can_change": true, "restart_in_progress": true})
			return true
		}
		return false
	}
	server.intercept.Store(&hook)
	if done := as[model.KataDaemonRestarted](t, run(t, g, model.RestartKataDaemon{Workspace: workspace, Route: true})); done.Err != nil {
		t.Fatalf("restart answered %v, want success", done.Err)
	}
	if after := uid(); after != before {
		t.Fatalf("the fake changed the instance uid from %s to %s; kata's never changes", before, after)
	}
	c, err = g.client(t.Context(), workspace)
	if err != nil || c.daemonVersion() != "v0.25.0" {
		t.Errorf("connection %v after the restart, want one on v0.25.0 (error %v)", c, err)
	}
}

// With the old daemon's start time unreadable, only a daemon that went away ends the wait: one that stays and answers differently
// is not taken for a replacement.
func TestRestartThroughTheRouteWithAnUnreadableOldIdentityWaitsForTheDaemonToGo(t *testing.T) {
	setRestartTiming(t, time.Millisecond, 200*time.Millisecond)
	server := startKata(t, "0.24.0")
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/health" && r.Method == http.MethodGet && server.restarts.Load() == 0:
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"status": 500, "error": map[string]any{"code": "x", "message": "busy"}})
			return true
		case r.URL.Path == "/api/v1/embeddings/local/restart" && r.Method == http.MethodPost:
			server.replace("0.25.0")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"provider": "none", "download_bytes": 0, "ollama_available": false, "can_change": true, "restart_in_progress": true})
			return true
		}
		return false
	}
	server.intercept.Store(&hook)
	g := newGateway(t, newLocator(server.target()))
	done := as[model.KataDaemonRestarted](t, run(t, g, model.RestartKataDaemon{Workspace: t.TempDir(), Route: true}))
	if done.Err == nil || !strings.Contains(done.Err.Error(), "did not restart") {
		t.Errorf("error %v, want that the daemon did not restart in time: with no old identity a changed answer is not a replacement", done.Err)
	}

	// The same daemon going away does end the wait.
	old := startKata(t, "0.24.0")
	next := startKata(t, "0.25.0")
	locate := newLocator(old.target())
	gone := func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.URL.Path == "/api/v1/health" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"status": 500, "error": map[string]any{"code": "x", "message": "busy"}})
			return true
		case r.URL.Path == "/api/v1/embeddings/local/restart" && r.Method == http.MethodPost:
			locate.target.Store(&Target{Client: next.target().Client})
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"provider": "none", "download_bytes": 0, "ollama_available": false, "can_change": true, "restart_in_progress": true})
			go old.Server.Close()
			return true
		}
		return false
	}
	old.intercept.Store(&gone)
	setRestartTiming(t, time.Millisecond, 5*time.Second)
	g = newGateway(t, locate)
	if done := as[model.KataDaemonRestarted](t, run(t, g, model.RestartKataDaemon{Workspace: t.TempDir(), Route: true})); done.Err != nil {
		t.Errorf("restart answered %v after the old daemon went away, want success", done.Err)
	}
}

// The restart's wait is as long as the run of `kata daemon restart`, which also covers kata's start lock, startup check and
// migrations.
func TestRestartThroughTheRouteAllowsAsLongAsRunningKata(t *testing.T) {
	if restartWait != kataRunTimeout {
		t.Errorf("wait %s, want the run's %s", restartWait, kataRunTimeout)
	}
}

// A stream that drops and subscribes again, after the daemon was replaced by one without the restart route, finds the older
// release, and the restart that asked for the route runs `kata daemon restart` instead.
func TestARestartAfterTheStreamResubscribedToAnOlderDaemonRunsKata(t *testing.T) {
	f := newRestartFixture(t, false, "exit 0\n")
	server := startKata(t, "0.24.0")
	var posts atomic.Int32
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/api/v1/embeddings/local/restart" && r.Method == http.MethodPost {
			posts.Add(1)
		}
		return false
	}
	server.intercept.Store(&hook)
	f.g = newGateway(t, newLocator(server.target()))
	workspace, _ := project(t, f.g, "demo")

	first, _ := stream(t, f.g, model.Subscribe{Workspace: workspace, Generation: 1})
	as[model.DaemonVersionRead](t, receive(t, first))
	as[model.StreamOpened](t, receive(t, first))
	if !f.g.daemonAtLeast(t.Context(), workspace, restartRouteFloor) {
		t.Fatal("the daemon is not new enough before it is replaced")
	}
	server.replace("0.23.0")
	second, _ := stream(t, f.g, model.Subscribe{Workspace: workspace, Generation: 2})
	if read := as[model.DaemonVersionRead](t, receive(t, second)); read.Generation != 2 || read.Version != "v0.23.0" {
		t.Fatalf("version read %+v, want v0.23.0 for generation 2", read)
	}
	if done := as[model.KataDaemonRestarted](t, run(t, f.g, model.RestartKataDaemon{Workspace: workspace, Route: true})); done.Err != nil {
		t.Fatal(done.Err)
	}
	if got := f.logged(t, ".args"); got != "daemon restart\n" || posts.Load() != 0 {
		t.Errorf("kata ran with %q after %d route POSTs, want `daemon restart` and no route", got, posts.Load())
	}
}

// A version read that fails for any reason but a release the Pane cannot use leaves the cached connection alone, and reaches the
// caller in the words the Pane shows; a release below what tern-kata supports drops it.
func TestRefreshVersionDropsTheConnectionOnlyForAReleaseItCannotUse(t *testing.T) {
	server := startKata(t, "0.24.0")
	var fail atomic.Int32
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v1/ping" || fail.Load() == 0 {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": 503, "error": map[string]any{"code": "unavailable", "message": "still starting"}})
		return true
	}
	server.intercept.Store(&hook)
	g := newGateway(t, newLocator(server.target()))
	workspace := t.TempDir()
	c, err := g.client(t.Context(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	cached := func() bool {
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.clients[workspace] == c
	}

	fail.Store(1)
	if _, err := g.refreshVersion(t.Context(), workspace, c); err == nil || err.Error() != "still starting" || !cached() {
		t.Errorf("a 503 gave %v (cached %t), want kata's message and the connection kept", err, cached())
	}
	fail.Store(0)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := g.refreshVersion(cancelled, workspace, c); err == nil || !cached() {
		t.Errorf("a cancelled read gave %v (cached %t), want an error and the connection kept", err, cached())
	}
	server.replace("0.1.0")
	if _, err := g.refreshVersion(t.Context(), workspace, c); err == nil || !strings.Contains(err.Error(), "too old") || cached() {
		t.Errorf("a release below the floor gave %v (cached %t), want that it is too old and the connection dropped", err, cached())
	}
}

// The once-a-minute check reads the daemon's version through the connection, so the connection and the model both hold what it
// found.
func TestTheMinuteVersionCheckUpdatesTheConnectionToo(t *testing.T) {
	server := startKata(t, "0.24.0")
	g := newGateway(t, newLocator(server.target()))
	workspace := t.TempDir()
	c, err := g.client(t.Context(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	server.replace("0.23.0")
	if got := g.daemonVersion(t.Context(), workspace); got != "v0.23.0" || c.daemonVersion() != "v0.23.0" {
		t.Errorf("check read %q and the connection holds %q, want v0.23.0 in both", got, c.daemonVersion())
	}
}

// kata's restart helper can fail after the route answered 202 (its startup check rejects the new configuration): kata leaves the
// reason on the setup job, and the daemon stays the old one. The wait ends with that reason instead of running out its budget.
func TestRestartThroughTheRouteEndsWithKatasReasonWhenItsHelperFails(t *testing.T) {
	setRestartTiming(t, time.Millisecond, time.Minute)
	server := startKata(t, "0.24.0")
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		status := map[string]any{"provider": "none", "download_bytes": 0, "ollama_available": false, "can_change": false, "can_restart": true,
			"job": map[string]any{"state": "restart", "downloaded": 0, "total": 0, "error": "startup check failed: bad embeddings config"}}
		switch {
		case r.URL.Path == "/api/v1/embeddings/local/restart" && r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{})
			return true
		case r.URL.Path == "/api/v1/embeddings/local" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(status)
			return true
		}
		return false
	}
	server.intercept.Store(&hook)
	g := newGateway(t, newLocator(server.target()))
	start := time.Now()
	done := as[model.KataDaemonRestarted](t, run(t, g, model.RestartKataDaemon{Workspace: t.TempDir(), Route: true}))
	if done.Err == nil || done.Err.Error() != "startup check failed: bad embeddings config" {
		t.Errorf("error %v, want kata's reason", done.Err)
	}
	if time.Since(start) > 30*time.Second {
		t.Error("the wait ran out its budget")
	}
}

// The status is read far less often than the health: kata inspects the local embedding set-up on every status read.
func TestRestartThroughTheRouteReadsTheStatusLessOftenThanTheHealth(t *testing.T) {
	setRestartTiming(t, time.Millisecond, time.Minute)
	restartStatusPoll = time.Hour
	server := startKata(t, "0.24.0")
	g := newGateway(t, newLocator(server.target()))
	workspace := t.TempDir()
	if _, err := g.client(t.Context(), workspace); err != nil {
		t.Fatal(err)
	}
	var healthReads, statusReads atomic.Int32
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.URL.Path == "/api/v1/health" && healthReads.Add(1) == 40:
			server.replace("0.25.0")
		case r.URL.Path == "/api/v1/embeddings/local" && r.Method == http.MethodGet:
			statusReads.Add(1)
		case r.URL.Path == "/api/v1/embeddings/local/restart" && r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{})
			return true
		}
		return false
	}
	server.intercept.Store(&hook)
	if done := as[model.KataDaemonRestarted](t, run(t, g, model.RestartKataDaemon{Workspace: workspace, Route: true})); done.Err != nil {
		t.Fatalf("restart answered %v, want success", done.Err)
	}
	if got := statusReads.Load(); got != 1 {
		t.Errorf("%d status reads over %d health reads, want one", got, healthReads.Load())
	}
}

// A switch that lands after kata accepted the restart, while the Pane reconnects, ends the restart at once and answers it as not sent.
func TestRestartThroughTheRouteAnswersNotSentWhenASwitchLandsBeforeTheReconnect(t *testing.T) {
	newRestartFixture(t, false, "exit 0\n")
	setRestartTiming(t, time.Millisecond, 30*time.Second)
	server, other := startKata(t, "0.24.0"), startKata(t, "0.21.0")
	var gateway *Gateway
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v1/embeddings/local/restart" || r.Method != http.MethodPost {
			return false
		}
		server.replace("0.24.0")
		gateway.install("other", newLocator(other.target()).locate, "", nil, 4)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"provider": "none", "download_bytes": 0, "ollama_available": false, "can_change": true, "restart_in_progress": true})
		return true
	}
	server.intercept.Store(&hook)
	gateway = newGateway(t, newLocator(server.target()))
	gateway.connection = 3
	start := time.Now()
	done := as[model.KataDaemonRestarted](t, run(t, gateway, model.RestartKataDaemon{Workspace: t.TempDir(), Route: true, Connection: 3}))
	if !done.NotSent || time.Since(start) > 10*time.Second {
		t.Fatalf("answer %+v after %s, want not sent at once", done, time.Since(start))
	}
}

// A switch that lands while the Pane waits for the old daemon to be replaced ends the wait at once as not sent, and the left daemon
// is read no more.
func TestRestartThroughTheRouteAnswersNotSentWhenASwitchLandsDuringTheWait(t *testing.T) {
	newRestartFixture(t, false, "exit 0\n")
	setRestartTiming(t, time.Millisecond, time.Hour)
	server, other := startKata(t, "0.24.0"), startKata(t, "0.21.0")
	var gateway *Gateway
	var accepted atomic.Bool
	var healthReads, readsAtSwitch atomic.Int32
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.URL.Path == "/api/v1/embeddings/local/restart" && r.Method == http.MethodPost:
			accepted.Store(true)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"provider": "none", "download_bytes": 0, "ollama_available": false, "can_change": true, "restart_in_progress": true})
			return true
		case r.URL.Path == "/api/v1/health" && accepted.Load():
			if n := healthReads.Add(1); n == 3 {
				gateway.install("other", newLocator(other.target()).locate, "", nil, 4)
				readsAtSwitch.Store(n)
			}
		}
		return false
	}
	server.intercept.Store(&hook)
	gateway = newGateway(t, newLocator(server.target()))
	gateway.connection = 3
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	messages := make(chan model.Msg, 1)
	gateway.Run(ctx, model.RestartKataDaemon{Workspace: t.TempDir(), Route: true, Connection: 3}, messages)
	done := as[model.KataDaemonRestarted](t, <-messages)
	if !done.NotSent {
		t.Fatalf("answer %+v after %d health reads, want not sent at once", done, healthReads.Load())
	}
	if got, at := healthReads.Load(), readsAtSwitch.Load(); got != at {
		t.Errorf("the left daemon was read %d times, %d by the switch: it was polled after the switch", got, at)
	}
}
