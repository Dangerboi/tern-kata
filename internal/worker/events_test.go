package worker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.kenn.io/kata/pkg/client"
)

// A 103 Early Hints answer delivers a first byte but is not the daemon accepting the stream: such a stream counts as open on its
// first event, not on the grace.
func TestFollowEventsDoesNotCountAnEarlyHintsAnswerAsAnAcceptedStream(t *testing.T) {
	release, event := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", "</style.css>; rel=preload")
		w.WriteHeader(http.StatusEarlyHints)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-event:
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte("id: 5\nevent: issue.created\ndata: {}\n\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	c, err := client.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opened := make(chan struct{})
	go func() {
		for _, err := range FollowEvents(ctx, c, client.EventsOptions{}, func() { close(opened) }, false) {
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-opened:
		t.Fatal("opened fired after a 103 and before the final answer")
	case <-time.After(openGrace + 300*time.Millisecond):
	}
	close(release)
	select {
	case <-opened:
		t.Fatal("opened fired on the grace after a 103, with no event yet")
	case <-time.After(openGrace + 300*time.Millisecond):
	}
	close(event)
	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("opened never fired on the first event")
	}
}
