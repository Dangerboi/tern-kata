package workertest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestMain(m *testing.M) { os.Exit(Main(m)) }

// An intercept that records what kata answers must find plain JSON in the recording, even when the caller accepts gzip and
// the answer is large enough for kata to compress.
func TestAnInterceptRecordsAPlainAnswerForAClientThatAcceptsGzip(t *testing.T) {
	d := StartKata(t)
	p := d.Project(t, "gz")
	for i := range 30 {
		d.CreateJob(t, p, Job{Name: fmt.Sprintf("job-%02d", i), Prompt: "Do it.", Checkout: "repo"})
	}
	path := "/api/v1/projects/" + strconv.FormatInt(p.ID, 10) + "/cron/jobs"
	var recorded []byte
	d.Intercept(func(r *http.Request) bool { return r.Method == http.MethodGet && r.URL.Path == path }, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		recorded = rec.Body.Bytes()
		w.WriteHeader(rec.Code)
	})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, d.Server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !json.Valid(recorded) {
		t.Fatalf("the recorded answer is not JSON: %q", strings.ToValidUTF8(string(recorded[:min(8, len(recorded))]), "?"))
	}
	if len(recorded) < 1024 {
		t.Fatalf("the answer is %d bytes, too small for kata to compress", len(recorded))
	}
}
