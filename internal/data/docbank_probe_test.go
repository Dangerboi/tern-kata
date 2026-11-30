package data

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// probeLine runs the Docbank probe against a daemon of version that answers GET /api/v1/docbank/probe with status and body (a
// status of 0 closes the connection instead).
func probeLine(t *testing.T, version string, status int, body string) (line string, asked bool) {
	t.Helper()
	return probeLineOn(t, "", "", version, status, body)
}

// probeLineOn is probeLine in a Pane whose KATA_HOME holds config (empty: no config.toml) and whose KATA_SERVER is server.
func probeLineOn(t *testing.T, config, server, version string, status int, body string) (line string, asked bool) {
	t.Helper()
	t.Chdir(t.TempDir())          // no .kata.local.toml of a developer's checkout reaches the pin lookup
	kata := startKata(t, version) // sets KATA_HOME and KATA_SERVER itself, so the Pane's are set after it
	t.Setenv("KATA_HOME", catalogHome(t, config))
	t.Setenv("KATA_SERVER", server)
	return askProbe(t, kata, false, status, body)
}

// askProbe runs the Docbank probe through a locator that answers with kata, read as a remote daemon when remote, and reports
// whether kata's probe route was asked.
func askProbe(t *testing.T, kata *kataServer, remote bool, status int, body string) (line string, asked bool) {
	t.Helper()
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v1/docbank/probe" {
			return false
		}
		asked = true
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
		return true
	}
	kata.intercept.Store(&hook)
	target := kata.target()
	target.Remote = remote
	g := NewGateway(newLocator(target).locate)
	got := as[model.DocbankProbeLoaded](t, run(t, g, model.LoadDocbankProbe{Request: 7}))
	if got.Request != 7 {
		t.Errorf("request %d, want 7", got.Request)
	}
	return got.Line, asked
}

func TestDocbankProbeSaysWhetherDocbankAnswersAndAcceptsTheKey(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		want   string
	}{
		"not Docbank":      {200, `{"reachable":true,"key_accepted":false}`, "Something answers at the Docbank url, but not as Docbank"},
		"working":          {200, `{"reachable":true,"key_accepted":true}`, "Docbank answers and accepts the key"},
		"refused key":      {200, `{"reachable":true,"key_accepted":false,"http_status":401}`, "Docbank refuses the key (HTTP 401)"},
		"forbidden key":    {200, `{"reachable":true,"key_accepted":false,"http_status":403}`, "Docbank refuses the key (HTTP 403)"},
		"unreachable":      {200, `{"reachable":false,"key_accepted":false}`, "Docbank is not reachable"},
		"other status":     {200, `{"reachable":true,"key_accepted":false,"http_status":500}`, "Docbank answered HTTP 500"},
		"404 adds nothing": {404, `{"error":{"code":"not_found","message":"resource not found"},"status":404}`, ""},
		"key unavailable":  {503, `{"error":{"code":"docbank_key_unavailable","message":"Docbank API key unavailable"},"status":503}`, "key does not resolve: kata cannot read its Docbank API key"},
		"another 503":      {503, `{"error":{"code":"other","message":"down"},"status":503}`, ""},
	} {
		line, asked := probeLine(t, "v0.24.0", tc.status, tc.body)
		if !asked || line != tc.want {
			t.Errorf("%s: asked %v, line %q, want %q", name, asked, line, tc.want)
		}
	}
}

func TestDocbankProbeIsNotAskedWhenKataWouldReachAnotherDaemonThanTheHomesDefaultOne(t *testing.T) {
	const working = `{"reachable":true,"key_accepted":true}`
	for name, tc := range map[string]struct{ config, server string }{
		"KATA_SERVER set":         {"", "http://127.0.0.1:1"},
		"active_daemon a remote":  {"active_daemon = \"work\"\n[[daemon]]\nname = \"work\"\nurl = \"https://kata.example\"\n", ""},
		"active_daemon a profile": {"active_daemon = \"side\"\n[[daemon]]\nname = \"side\"\nlocal = true\nhome = \"/elsewhere/.kata\"\ninstance_uid = \"01HZZZZZZZZZZZZZZZZZZZZZZZ\"\n", ""},
		"unreadable config.toml":  {"active_daemon = \n", ""},
	} {
		line, asked := probeLineOn(t, tc.config, tc.server, "v0.24.0", 200, working)
		if asked || line != "" {
			t.Errorf("%s: asked %v, line %q, want no ask and no line", name, asked, line)
		}
	}
}

func TestDocbankProbeIsAskedWhenActiveDaemonIsAPlainLocalEntry(t *testing.T) {
	config := "active_daemon = \"mine\"\n[[daemon]]\nname = \"mine\"\nlocal = true\n"
	line, asked := probeLineOn(t, config, "", "v0.24.0", 200, `{"reachable":true,"key_accepted":true}`)
	if !asked || line != "Docbank answers and accepts the key" {
		t.Errorf("asked %v, line %q, want the default local daemon asked", asked, line)
	}
}

func TestDocbankProbeIsNotAskedOfADaemonOlderThanTheProbe(t *testing.T) {
	line, asked := probeLine(t, "v0.23.0", 200, `{"reachable":true,"key_accepted":true}`)
	if asked || line != "" {
		t.Errorf("an older daemon was asked (%v) and gave %q, want no ask and no line", asked, line)
	}
}

func TestDocbankProbeAddsNothingWhenTheDaemonCannotBeReached(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("KATA_HOME", t.TempDir())
	t.Setenv("KATA_SERVER", "")
	locate := newLocator(Target{})
	down := errors.New("no daemon")
	locate.err.Store(&down)
	g := NewGateway(locate.locate)
	if got := as[model.DocbankProbeLoaded](t, run(t, g, model.LoadDocbankProbe{Request: 1})); got.Line != "" {
		t.Errorf("line %q, want none", got.Line)
	}
}

// writePin writes a .kata.local.toml with content into a fresh working directory marked as a project, and enters it.
func writePin(t *testing.T, content string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".kata.toml"), []byte("version = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".kata.local.toml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
}

func TestDocbankProbeFollowsWhereAPinPointsKata(t *testing.T) {
	const working = `{"reachable":true,"key_accepted":true}`
	for name, tc := range map[string]struct {
		pin  string
		want bool
	}{
		"project only pin":              {"version = 1\n[project]\nname = \"demo\"\n", true},
		"url pin":                       {"version = 1\n[server]\nurl = \"http://127.0.0.1:1\"\n", false},
		"daemon pin":                    {"version = 1\n[server]\ndaemon = \"work\"\n", false},
		"daemon pin naming a profile":   {"version = 1\n[server]\ndaemon = \"side\"\n", false},
		"daemon pin naming the default": {"version = 1\n[server]\ndaemon = \"mine\"\n", false},
		"unparsable pin":                {"version = \n", false},
	} {
		t.Run(name, func(t *testing.T) {
			line, asked := probeLineInPin(t, tc.pin, working)
			if asked != tc.want || (line != "") != tc.want {
				t.Errorf("asked %v, line %q, want asked %v", asked, line, tc.want)
			}
		})
	}
}

func TestDocbankProbeAddsNothingWhenDiscoveryLandedOnARemoteDaemon(t *testing.T) {
	t.Chdir(t.TempDir())
	kata := startKata(t, "v0.24.0")
	t.Setenv("KATA_HOME", catalogHome(t, ""))
	t.Setenv("KATA_SERVER", "")
	if line, asked := askProbe(t, kata, true, 200, `{"reachable":true,"key_accepted":true}`); asked || line != "" {
		t.Errorf("a remote daemon was asked (%v) and gave %q, want no ask and no line", asked, line)
	}
}

// probeLineInPin is probeLineOn with a .kata.local.toml of pin in the working directory, over a catalog that holds the plain local
// entry "mine" as active_daemon and the local profile "side".
func probeLineInPin(t *testing.T, pin, body string) (string, bool) {
	t.Helper()
	config := "active_daemon = \"mine\"\n[[daemon]]\nname = \"mine\"\nlocal = true\n" +
		"[[daemon]]\nname = \"side\"\nlocal = true\nhome = \"/elsewhere/.kata\"\ninstance_uid = \"01HZZZZZZZZZZZZZZZZZZZZZZZ\"\n"
	kata := startKata(t, "v0.24.0")
	t.Setenv("KATA_HOME", catalogHome(t, config))
	t.Setenv("KATA_SERVER", "")
	writePin(t, pin)
	return askProbe(t, kata, false, 200, body)
}
