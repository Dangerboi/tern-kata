package main

import (
	"context"
	"os"
	"sync"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/stencil-hq/tern-sdk/go/tern"
	"golang.org/x/term"
)

// paneRows is where the Pane learns its height: Tern reports only the width, so the rows come from elsewhere.
type paneRows interface {
	// Rows is the Pane's height in rows, 0 when unknown.
	Rows() int
	// Changes signals each time the height may have changed.
	Changes(ctx context.Context) <-chan struct{}
}

// ttyRows reads the height of the process terminal, the Pane's pty inside Tern.
type ttyRows struct{}

func (ttyRows) Rows() int {
	_, rows, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		return 0
	}
	return rows
}

func (ttyRows) Changes(ctx context.Context) <-chan struct{} { return heightChanges(ctx) }

func paneSize(cols, rows int) model.ResizeMsg {
	return model.ResizeMsg{Cols: cols, Rows: rows}
}

func startInputReader(ctx context.Context, session paneSession, rows paneRows, inputs chan<- any, inputErrors chan<- error) func() {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			input, err := session.Next(ctx)
			if err != nil {
				if ctx.Err() == nil {
					inputErrors <- err
				}
				return
			}
			var out any = input
			if resize, ok := input.(*tern.Resize); ok {
				out = paneSize(resize.Cols, rows.Rows())
			}
			select {
			case inputs <- out:
			case <-ctx.Done():
				return
			}
		}
	})
	wg.Go(func() { watchRows(ctx, rows, inputs) })
	return func() { cancel(); wg.Wait() }
}

// watchRows sends the Pane's rows on each change until ctx ends: Tern reports a resize only when the width changes, so a Pane made
// taller or shorter at the same width is seen only in its terminal's size.
func watchRows(ctx context.Context, rows paneRows, inputs chan<- any) {
	changes := rows.Changes(ctx)
	last := rows.Rows()
	for {
		select {
		case <-changes:
		case <-ctx.Done():
			return
		}
		now := rows.Rows()
		if now == 0 || now == last {
			continue
		}
		last = now
		select {
		case inputs <- model.PaneRowsMsg{Rows: now}:
		case <-ctx.Done():
			return
		}
	}
}
