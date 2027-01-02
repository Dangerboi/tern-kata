package worker

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"
)

// A 103 Early Hints answer delivers a first byte but is not the daemon accepting the stream: such a stream counts as open on its
// first event, not on the grace.
// It stays serial: under the load of parallel tests a wrong "opened" could come after the bounds it waits out.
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
	opened, ended := make(chan struct{}), make(chan error, 1)
	go func() {
		for _, err := range FollowEvents(ctx, c, client.EventsOptions{}, func() { close(opened) }, false) {
			if err != nil {
				ended <- err
				return
			}
		}
		ended <- nil
	}()
	select {
	case <-opened:
		t.Fatal("opened fired after a 103 and before the final answer")
	case err := <-ended:
		t.Fatalf("the stream ended before the final answer: %v", err)
	case <-time.After(openGrace + 300*time.Millisecond):
	}
	close(release)
	select {
	case <-opened:
		t.Fatal("opened fired on the grace after a 103, with no event yet")
	case err := <-ended:
		t.Fatalf("the stream ended after the final answer: %v", err)
	case <-time.After(openGrace + 300*time.Millisecond):
	}
	close(event)
	select {
	case <-opened:
	case err := <-ended:
		t.Fatalf("the stream ended before its first event opened it: %v", err)
	case <-time.After(EventuallyLimit):
		t.Fatal("opened never fired on the first event")
	}
	cancel()
	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("the stream ended with %v, want the cancellation", err)
		}
	case <-time.After(EventuallyLimit):
		t.Fatal("the stream did not end after the cancellation")
	}
}

// A 103 answer in front of a refusal does not cut the read of the refusal's message short: the final answer comes after the body
// grace, and the stream still ends with the daemon's own message.
func TestFollowEventsExplainsARefusalThatFollowsAnEarlyHintsAnswer(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Link", "</style.css>; rel=preload")
		w.WriteHeader(http.StatusEarlyHints)
		time.Sleep(refusalBodyGrace + 200*time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"status":403,"error":{"code":"forbidden","message":"no access to events"}}`))
	}))
	defer srv.Close()
	c, err := client.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	var got error
	for _, err := range FollowEvents(t.Context(), c, client.EventsOptions{}, func() { t.Error("a refused stream opened") }, true) {
		got = err
	}
	envelope, ok := errors.AsType[g.ErrorEnvelope](got)
	if !ok || envelope.ErrorData.Message != "no access to events" {
		t.Fatalf("stream ended with %v, want the daemon's own message", got)
	}
}

// A daemon that keeps sending 1xx answers is not followed for ever: the stream's request fails after a handful of them.
func TestFollowEventsFailsAStreamThatAnswersWithTooManyInterimAnswers(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for range maxInterimAnswers + 1 {
			w.Header().Set("Link", "</style.css>; rel=preload")
			w.WriteHeader(http.StatusEarlyHints)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	c, err := client.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	var got error
	for _, err := range FollowEvents(t.Context(), c, client.EventsOptions{}, func() { t.Error("a stream of interim answers opened") }, false) {
		got = err
	}
	if !errors.Is(got, errTooManyInterimAnswers) {
		t.Fatalf("stream ended with %v, want the interim answer limit", got)
	}
}

// The refusal read has the same cap on 1xx answers: a daemon that keeps sending them gives up the probe, and the stream's own
// error stands instead of whatever the probe's final answer says.
func TestRefusalOfKeepsTheStreamsErrorWhenTheProbeAnswersWithTooManyInterimAnswers(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		message := "first"
		if r.Header.Get("Last-Event-ID") == "" { // the probe carries no cursor; the stream below resumes from one
			for range maxInterimAnswers + 1 {
				w.Header().Set("Link", "</style.css>; rel=preload")
				w.WriteHeader(http.StatusEarlyHints)
			}
			message = "second"
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"status":403,"error":{"code":"forbidden","message":"` + message + `"}}`))
	}))
	defer srv.Close()
	c, err := client.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	var streamErr error
	for _, err := range FollowEvents(t.Context(), c, client.EventsOptions{LastEventID: 1}, func() { t.Error("a refused stream opened") }, false) {
		streamErr = err
	}
	if client.StatusCode(streamErr) != http.StatusForbidden {
		t.Fatalf("stream ended with %v, want the refusal", streamErr)
	}
	got := refusalOf(t.Context(), c, client.EventsOptions{}, streamErr)
	if _, explained := errors.AsType[g.ErrorEnvelope](got); explained || !errors.Is(got, streamErr) {
		t.Fatalf("refusalOf = %v, want the stream's own error %v", got, streamErr)
	}
}
