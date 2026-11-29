package worker

import (
	"context"
	"errors"
	"iter"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"time"

	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"
)

const (
	// openGrace is how long a stream that has answered must stay up before it counts as open when it has sent no event yet. kata's
	// client hands a refused stream (any status but 200) back as an error within the same call that read its answer, so a refusal
	// has ended the iteration long before the grace passes.
	openGrace = 250 * time.Millisecond
	// refusalReadLimit bounds the second request that fetches the message of a refused stream.
	refusalReadLimit = 5 * time.Second
)

// FollowEvents is kata's client.Events with two additions. opened is called once, on its own goroutine and never on the
// transport's, when the daemon has accepted the stream: before its first event, or once it has answered and stayed up for
// openGrace, since a quiet stream sends no event for a while. A refused stream never calls it. And a refused stream ends with
// the daemon's own message and hint: kata's client reports only "API error (status N)" for it, so the same request is made
// once more through the buffered call, which decodes the error envelope.
//
// opened may block (it returns when the receiver does); FollowEvents waits for it before returning, so it is never called
// after the iteration ended.
func FollowEvents(ctx context.Context, c *client.Client, opts client.EventsOptions, opened func()) iter.Seq2[client.Event, error] {
	return func(yield func(client.Event, error) bool) {
		ctx, cancel := context.WithCancel(ctx)
		var (
			once     sync.Once
			finished atomic.Bool
			done     = make(chan struct{})
			answered = make(chan struct{}, 1)
		)
		open := func() {
			if !finished.Load() {
				once.Do(opened)
			}
		}
		// The hook only records: it runs on the transport's goroutine, which must never wait on the caller.
		traced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotFirstResponseByte: func() {
			select {
			case answered <- struct{}{}:
			default:
			}
		}})
		go func() {
			defer close(done)
			select {
			case <-answered:
			case <-ctx.Done():
				return
			}
			timer := time.NewTimer(openGrace)
			defer timer.Stop()
			select {
			case <-timer.C:
				open()
			case <-ctx.Done():
			}
		}()
		defer func() {
			finished.Store(true)
			cancel()
			<-done
		}()
		for e, err := range c.Events(traced, opts) {
			if err != nil {
				yield(client.Event{}, refusalOf(ctx, c, opts, err))
				return
			}
			open()
			if !yield(e, nil) {
				return
			}
		}
	}
}

// refusalOf returns err with the daemon's own message when err is a refused stream, and err otherwise.
func refusalOf(ctx context.Context, c *client.Client, opts client.EventsOptions, err error) error {
	if client.StatusCode(err) == 0 || ctx.Err() != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, refusalReadLimit)
	defer cancel()
	_, probeErr := c.StreamEventsWithResponse(ctx, &g.StreamEventsRequestOptions{Query: &g.StreamEventsQuery{ProjectID: opts.ProjectID}})
	if _, ok := errors.AsType[g.ErrorEnvelope](probeErr); ok {
		return probeErr
	}
	return err
}
