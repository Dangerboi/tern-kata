package data

import (
	"context"
	"net/http/httptrace"

	"github.com/Dangerboi/tern-kata/internal/model"
	"go.kenn.io/kata/pkg/client"
)

// ReadEvents follows kata's event stream from cmd.AfterID until it ends or send refuses. A frame kata's client skipped for its
// size reaches the Pane as model.OversizedEvent at its position, so the Pane reads what it shows again and the stream goes on.
func (c *Client) ReadEvents(ctx context.Context, cmd model.Subscribe, send func(model.Msg) bool) error {
	// The connection counts as open once the daemon answers, before its first event: a quiet stream sends none for a while.
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotFirstResponseByte: func() {
		send(model.StreamOpened{Generation: cmd.Generation})
	}})
	for e, err := range c.Events(ctx, client.EventsOptions{LastEventID: cmd.AfterID}) {
		if err != nil {
			return daemonError(err)
		}
		event := model.StreamEvent{Generation: cmd.Generation, ID: e.ID, Type: e.Type}
		if e.Oversized {
			event.Type = model.OversizedEvent
		}
		if !send(event) {
			return ctx.Err()
		}
		if e.Reset != nil {
			return nil
		}
	}
	return nil
}
