package main

import (
	"context"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/data"
)

const (
	pinTimeout = 30 * time.Second
	// unpinTimeout bounds how long a quit waits on tern, for the rest of the pin and the unpin together.
	unpinTimeout = 2 * time.Second
)

// pinAwake keeps block from Tern's automatic sleep, which would stop an idle Pane and lose what it holds in memory. It does
// not wait for tern; a failed pin is ignored, as the Pane works without it. unpin waits for the pin to end before it takes it
// off, so that a late pin cannot follow the unpin, and gives up on both after unpinTimeout. A blank block is not pinned.
func pinAwake(run func(context.Context, time.Duration, []string) ([]byte, error), block string) (unpin func()) {
	if strings.TrimSpace(block) == "" {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	pinned := make(chan struct{})
	go func() {
		defer close(pinned)
		_, _ = run(ctx, pinTimeout, data.KeepAwakeArgs(block, true))
	}()
	return func() {
		defer cancel()
		bound, release := context.WithTimeout(context.Background(), unpinTimeout)
		defer release()
		select {
		case <-pinned:
		case <-bound.Done():
			cancel()
			<-pinned
			return
		}
		// A failed pin is unpinned too: Tern may have taken it before the failure.
		unpinBlock(bound, run, block)
	}
}

// unpinBlock takes the pin off block, in unpinTimeout at most. A blank block has none.
func unpinBlock(ctx context.Context, run func(context.Context, time.Duration, []string) ([]byte, error), block string) {
	if strings.TrimSpace(block) != "" {
		_, _ = run(ctx, unpinTimeout, data.KeepAwakeArgs(block, false))
	}
}

// unpinRestored is unpinBlock for a Pane quit before it was drawn. Tern restores a Pane's block with its pin, and the block may go
// on as a shell. Tern's restore always passes --env (reportResume); a start without it has set no pin yet, and its TERN_PANE may be the
// block of an agent that runs tern-kata.
func unpinRestored(plan LaunchPlan, run func(context.Context, time.Duration, []string) ([]byte, error), block string) {
	if len(plan.Env) > 0 {
		unpinBlock(context.Background(), run, block)
	}
}
