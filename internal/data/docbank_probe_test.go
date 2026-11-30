package data

import (
	"errors"
	"net/http"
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
	t.Setenv("KATA_HOME", catalogHome(t, config))
	t.Setenv("KATA_SERVER", server)
	kata := startKata(t, version)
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
	g := NewGateway(newLocator(kata.target()).locate)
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
