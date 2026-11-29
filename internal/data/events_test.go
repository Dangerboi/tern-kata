package data

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"go.kenn.io/kata/pkg/client"
)

// streamClient is a Client whose daemon answers every request with handler.
func streamClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	raw, err := client.NewWithHTTPClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return &Client{Client: raw}
}

func readStream(t *testing.T, body string) (events []model.StreamEvent, err error) {
	t.Helper()
	c := streamClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(body))
	})
	err = c.ReadEvents(context.Background(), model.Subscribe{Generation: 3}, func(m model.Msg) bool {
		if e, ok := m.(model.StreamEvent); ok {
			events = append(events, e)
		}
		return true
	})
	return events, err
}

func TestReadEventsParsesAStreamOfEvents(t *testing.T) {
	events, err := readStream(t, ": hello\n\n"+
		"id: 7\nevent: issue.created\ndata: {\"event_id\":7}\n\n"+
		"id: 8\nevent: issue.closed\ndata: {\"event_id\":8,\ndata: \"x\":1}\r\n\r\n"+
		"id: 9\nevent: sync.reset_required\ndata: {\"event_id\":9,\"reset_after_id\":9}\n\n"+
		"id: 10\nevent: issue.created\ndata: {}\n\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []model.StreamEvent{
		{Generation: 3, ID: 7, Type: "issue.created"},
		{Generation: 3, ID: 8, Type: "issue.closed"},
		{Generation: 3, ID: 9, Type: "sync.reset_required"},
	}
	if !slices.Equal(events, want) {
		t.Fatalf("events %+v, want %+v", events, want)
	}
}

func TestReadEventsFollowsPastAFrameOverAMegabyte(t *testing.T) {
	events, err := readStream(t, "id: 1\nevent: issue.created\ndata: {\"pad\":\""+strings.Repeat("x", 2<<20)+"\"}\n\n"+
		"id: 2\nevent: issue.closed\ndata: {}\n\n")
	if !errors.Is(err, client.ErrEventStreamEnded) {
		t.Fatalf("err %v, want the stream to end after its frames", err)
	}
	want := []model.StreamEvent{{Generation: 3, ID: 1, Type: "issue.created"}, {Generation: 3, ID: 2, Type: "issue.closed"}}
	if !slices.Equal(events, want) {
		t.Fatalf("events %+v, want %+v", events, want)
	}
}

func TestReadEventsReportsAnOversizedFrameAndKeepsTheConnection(t *testing.T) {
	var connections atomic.Int32
	c := streamClient(t, func(w http.ResponseWriter, _ *http.Request) {
		connections.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("id: 1\nevent: issue.created\ndata: {\"pad\":\"" + strings.Repeat("x", 9<<20) + "\"}\n\nid: 2\nevent: issue.closed\ndata: {}\n\n"))
	})
	var events []model.StreamEvent
	err := c.ReadEvents(context.Background(), model.Subscribe{Generation: 3}, func(m model.Msg) bool {
		if e, ok := m.(model.StreamEvent); ok {
			events = append(events, e)
		}
		return true
	})
	if !errors.Is(err, client.ErrEventStreamEnded) {
		t.Fatalf("err %v, want the stream to end after its frames", err)
	}
	want := []model.StreamEvent{{Generation: 3, ID: 1, Type: model.OversizedEvent}, {Generation: 3, ID: 2, Type: "issue.closed"}}
	if !slices.Equal(events, want) || connections.Load() != 1 {
		t.Fatalf("events %+v over %d connections, want %+v over one", events, connections.Load(), want)
	}
}

func TestReadEventsResumesWithLastEventID(t *testing.T) {
	header := make(chan string, 1)
	c := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
		header <- r.Header.Get("Last-Event-ID") + "|" + r.URL.Query().Get("after_id")
		w.Header().Set("Content-Type", "text/event-stream")
	})
	_ = c.ReadEvents(context.Background(), model.Subscribe{AfterID: 41}, func(model.Msg) bool { return true })
	if got := <-header; got != "41|" {
		t.Fatalf("cursor sent as %q, want Last-Event-ID 41 and no after_id", got)
	}
}

func TestReadEventsOpensBeforeTheFirstEvent(t *testing.T) {
	opened := make(chan struct{})
	c := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(": keepalive\n\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = c.ReadEvents(ctx, model.Subscribe{Generation: 3}, func(m model.Msg) bool {
			if o, ok := m.(model.StreamOpened); ok && o.Generation == 3 {
				close(opened)
			}
			return true
		})
	}()
	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("a stream with only keepalives never reported open")
	}
}

func TestReadEventsOnARefusedStreamReportsKatasMessageAndNeverOpens(t *testing.T) {
	var opened atomic.Bool
	c := streamClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"status":401,"error":{"code":"unauthorized","message":"token required","hint":"run kata auth login"}}`))
	})
	err := c.ReadEvents(context.Background(), model.Subscribe{Generation: 3}, func(m model.Msg) bool {
		if _, ok := m.(model.StreamOpened); ok {
			opened.Store(true)
		}
		return true
	})
	if err == nil || err.Error() != "token required\nrun kata auth login" {
		t.Fatalf("refused stream error = %v, want kata's message and hint", err)
	}
	time.Sleep(400 * time.Millisecond)
	if opened.Load() {
		t.Fatal("a refused stream reported open")
	}
}

func TestReadEventsDoesNotWaitOnAReaderThatIsNotReceiving(t *testing.T) {
	c := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("id: 1\nevent: issue.updated\ndata: {}\n\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan model.Msg)
	go func() {
		_ = c.ReadEvents(ctx, model.Subscribe{Generation: 3}, func(m model.Msg) bool {
			select {
			case got <- m:
				return true
			case <-ctx.Done():
				return false
			}
		})
	}()
	time.Sleep(100 * time.Millisecond)
	if first := <-got; first != (model.StreamOpened{Generation: 3}) {
		t.Fatalf("first message = %#v, want the stream opening before its first event", first)
	}
	if _, ok := (<-got).(model.StreamEvent); !ok {
		t.Fatal("the event did not follow the opening")
	}
	cancel()
}

func TestReadEventsOnARefusedStreamNeverOpensWhileTheMessageIsFetchedSlowly(t *testing.T) {
	var requests atomic.Int32
	c := streamClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) > 1 {
			time.Sleep(600 * time.Millisecond)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"status":401,"error":{"code":"unauthorized","message":"token required","hint":"run kata auth login"}}`))
	})
	var opened atomic.Bool
	err := c.ReadEvents(context.Background(), model.Subscribe{Generation: 3}, func(m model.Msg) bool {
		if _, ok := m.(model.StreamOpened); ok {
			opened.Store(true)
		}
		return true
	})
	if err == nil || err.Error() != "token required\nrun kata auth login" {
		t.Fatalf("refused stream error = %v, want kata's message and hint", err)
	}
	if opened.Load() {
		t.Fatal("a refused stream reported open while its message was fetched")
	}
}

func TestReadEventsOnARefusalThatTurnsIntoAStreamEndsPromptlyWithTheStatus(t *testing.T) {
	var requests atomic.Int32
	c := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	var opened atomic.Bool
	start := time.Now()
	err := c.ReadEvents(context.Background(), model.Subscribe{Generation: 3}, func(m model.Msg) bool {
		if _, ok := m.(model.StreamOpened); ok {
			opened.Store(true)
		}
		return true
	})
	if err == nil {
		t.Fatal("a refused stream ended without an error")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("the refusal took %v to report, want the accepted second request closed after a short grace", took)
	}
	if opened.Load() {
		t.Fatal("a refused stream reported open")
	}
}
