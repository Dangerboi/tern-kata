package worker

import (
	"context"
	"errors"
	"iter"
	"net/http/httptrace"
	"net/textproto"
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
	// refusalReadLimit bounds the whole request that fetches the message of a refused stream, connecting included.
	refusalReadLimit = 5 * time.Second
	// refusalBodyGrace is how long that request reads after the daemon has answered: a refusal's body is small and arrives with
	// its headers, so a body still coming after this is a stream that has been accepted after all.
	refusalBodyGrace = 500 * time.Millisecond
)

// FollowEvents is kata's client.Events with two additions. opened is called once when the daemon has accepted the stream: before
// its first event, on the iterating goroutine when an event arrives first, or on a goroutine of its own, never the transport's,
// once it has answered and stayed up for openGrace, since a quiet stream sends no event for a while; a stream that began with a
// 1xx answer (103 Early Hints) is opened by its first event only. A refused stream never calls it: the grace is ended before
// anything else is done with the refusal.
//
// When explain is set, a refused stream ends with the daemon's own message and hint: kata's client reports only "API error
// (status N)" for it, and its client cannot hand the response of a live stream to a caller, so the same request is made once
// more through the buffered call, which decodes the error envelope. That second request is bounded by refusalReadLimit, and a
// stream it finds accepted is closed after refusalBodyGrace, or at refusalReadLimit when a 1xx answer came first. Callers that
// show no message pass false and pay nothing.
//
// kata's constructors that discover a daemon or take a target build their own HTTP client and ignore WithHTTPClient, and the
// client keeps it private, so the final response cannot be observed from a wrapped transport without rebuilding kata's auth.
//
// opened may block (it returns when the receiver does); FollowEvents waits for it before returning, so it is never called
// after the iteration ended.
func FollowEvents(ctx context.Context, c *client.Client, opts client.EventsOptions, opened func(), explain bool) iter.Seq2[client.Event, error] {
	return func(yield func(client.Event, error) bool) {
		parent := ctx
		ctx, cancel := context.WithCancel(parent)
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
		// The hooks only record: they run on the transport's goroutine, which must never wait on the caller. A 1xx answer such as
		// 103 Early Hints also fires the first-byte hook, and the trace has no hook for the final answer that follows, so after a
		// 1xx the daemon has not shown it accepted the stream: the grace never opens it, and its first event does.
		var interim atomic.Bool
		traced := httptrace.WithClientTrace(ctx, answerTrace(
			func() {
				select {
				case answered <- struct{}{}:
				default:
				}
			},
			func() { interim.Store(true) },
		))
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
				if !interim.Load() {
					open()
				}
			case <-ctx.Done():
			}
		}()
		stop := func() {
			finished.Store(true)
			cancel()
			<-done
		}
		defer stop()
		for e, err := range c.Events(traced, opts) {
			if err != nil {
				stop()
				if explain {
					err = refusalOf(parent, c, opts, err)
				}
				yield(client.Event{}, err)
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
	// The first byte of the first answer, 1xx or final, starts the body grace; a 1xx answer then stops it and leaves the read to
	// refusalReadLimit: the final answer has not come yet.
	var grace atomic.Pointer[time.Timer]
	ctx = httptrace.WithClientTrace(ctx, answerTrace(
		func() { grace.Store(time.AfterFunc(refusalBodyGrace, cancel)) },
		func() {
			if t := grace.Load(); t != nil {
				t.Stop()
			}
		},
	))
	_, probeErr := c.StreamEventsWithResponse(ctx, &g.StreamEventsRequestOptions{Query: &g.StreamEventsQuery{ProjectID: opts.ProjectID}})
	if _, ok := errors.AsType[g.ErrorEnvelope](probeErr); ok {
		return probeErr
	}
	return err
}

// maxInterimAnswers is how many 1xx answers a stream's request takes before it fails. Setting a Got1xxResponse hook lifts
// net/http's own limit on them (once a hook has seen an answer, the headers read so far no longer count against
// MaxResponseHeaderBytes), so the hook must bound them.
const maxInterimAnswers = 10

var errTooManyInterimAnswers = errors.New("the daemon sent too many interim (1xx) answers")

// answerTrace is the client trace both stream requests use. net/http calls firstByte once, when the first byte of the first
// answer has arrived, before it reads any answer: whether that answer is a 1xx such as 103 Early Hints or the final one is not
// known yet. It then calls interim for each 1xx answer, which is when the answer is known not to be the final one, and the
// trace has no hook for the final answer that follows; after maxInterimAnswers of them the request fails. The hooks run on the
// transport's goroutine, so they only record.
func answerTrace(firstByte, interim func()) *httptrace.ClientTrace {
	var seen atomic.Int32
	return &httptrace.ClientTrace{
		GotFirstResponseByte: firstByte,
		Got1xxResponse: func(int, textproto.MIMEHeader) error {
			if seen.Add(1) > maxInterimAnswers {
				return errTooManyInterimAnswers
			}
			interim()
			return nil
		},
	}
}
