package data

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	g "go.kenn.io/kata/pkg/client/generated"
)

func TestAPageOfRunsReadsItsIssuesConcurrentlyUpToTheBound(t *testing.T) {
	var inflight, peak, reads atomic.Int32
	c := streamClient(t, func(w http.ResponseWriter, _ *http.Request) {
		n := inflight.Add(1)
		defer inflight.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		reads.Add(1)
		time.Sleep(20 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"issue":{"short_id":"abcd","title":"T"}}`))
	})
	var wires []g.CronRun
	for i := range 20 {
		uid := fmt.Sprintf("issue-%d", i%10)
		wires = append(wires, g.CronRun{IssueUID: &uid})
	}
	names, err := c.readPageIssues(context.Background(), 1, wires)
	if err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 10 || len(names.issues) != 10 {
		t.Errorf("%d reads, %d names, want one read per Issue the page names (10)", reads.Load(), len(names.issues))
	}
	if p := peak.Load(); p < 2 || p > pageIssueReads {
		t.Errorf("peak %d reads at once, want between 2 and %d", p, pageIssueReads)
	}
}
