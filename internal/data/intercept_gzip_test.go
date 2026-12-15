package data

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A hook that decodes what kata answers must get plain JSON, even from a client that accepts gzip and an answer large enough
// for kata to compress.
func TestAHookRecordsAPlainAnswerForAClientThatAcceptsGzip(t *testing.T) {
	kata := startKata(t, "0.21.0")
	gateway := newGateway(t, newLocator(kata.target()))
	_, read := seedSnapshot(t, gateway, 30)
	var recorded []byte
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v1/ui/snapshot" {
			return false
		}
		rec := httptest.NewRecorder()
		kata.handler.ServeHTTP(rec, r)
		recorded = rec.Body.Bytes()
		w.WriteHeader(rec.Code)
		return true
	}
	kata.intercept.Store(&hook)
	run(t, gateway, read) // Go's transport adds Accept-Encoding: gzip to the Gateway's own request
	if !json.Valid(recorded) {
		t.Fatalf("the recorded answer is not JSON: %q", strings.ToValidUTF8(string(recorded[:min(8, len(recorded))]), "?"))
	}
	if len(recorded) < 1024 {
		t.Fatalf("the answer is %d bytes, too small for kata to compress", len(recorded))
	}
}
