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
	server := startKata(t, version)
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
	server.intercept.Store(&hook)
	g := NewGateway(newLocator(server.target()).locate)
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

func TestDocbankProbeIsNotAskedOfADaemonOlderThanTheProbe(t *testing.T) {
	line, asked := probeLine(t, "v0.23.0", 200, `{"reachable":true,"key_accepted":true}`)
	if asked || line != "" {
		t.Errorf("an older daemon was asked (%v) and gave %q, want no ask and no line", asked, line)
	}
}

func TestDocbankProbeAddsNothingWhenTheDaemonCannotBeReached(t *testing.T) {
	locate := newLocator(Target{})
	down := errors.New("no daemon")
	locate.err.Store(&down)
	g := NewGateway(locate.locate)
	if got := as[model.DocbankProbeLoaded](t, run(t, g, model.LoadDocbankProbe{Request: 1})); got.Line != "" {
		t.Errorf("line %q, want none", got.Line)
	}
}
