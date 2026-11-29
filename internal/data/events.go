package data

import (
	"context"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"go.kenn.io/kata/pkg/client"
)

// ReadEvents follows kata's event stream from cmd.AfterID until it ends or send refuses. A frame kata's client skipped for its
// size reaches the Pane as model.OversizedEvent at its position, so the Pane reads what it shows again and the stream goes on.
func (c *Client) ReadEvents(ctx context.Context, cmd model.Subscribe, send func(model.Msg) bool) error {
	// The connection counts as open once the daemon accepts the stream, before its first event: a quiet stream sends none for a while.
	opened := func() { send(model.StreamOpened{Generation: cmd.Generation}) }
	for e, err := range worker.FollowEvents(ctx, c.Client, client.EventsOptions{LastEventID: cmd.AfterID}, opened, true) {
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
