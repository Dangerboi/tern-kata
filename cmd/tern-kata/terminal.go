package main

import (
	"context"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/progress"
	"github.com/stencil-hq/tern-sdk/go/tern"
)

type paneSession interface {
	Next(ctx context.Context) (tern.Input, error)
	Caps() tern.Caps
	Close() error
}

type paneSurface interface {
	Render(tern.View) error
	Send(...tern.Op) error
	Close() error
}

type reconnect func(ctx context.Context) (paneSession, paneSurface, error)

type terminal struct {
	ctx         context.Context
	session     paneSession
	surface     paneSurface
	reconnect   reconnect
	rows        paneRows
	stopInput   func()
	inputs      chan any
	inputErrors chan error
	// cards reports the needs-you card; nil on a terminal that is no Tern pane (tern-kata serve's), which shows none.
	cards *progress.CardReporter
}

// The OSC 7501 record the Pane's needs-you card lives under, the kind of card and the label Tern puts before its line in the
// Notification Center and in a system notification.
const (
	needsCardID    = "kata-attention"
	needsCardKind  = "question"
	needsCardTitle = "kata Attention"
)

// ShowNeeds puts the Issues that wait on the user on Tern's needs-you card (see model.NeedsYou); the card stays as it is until the
// Attention Page has been read.
func (t *terminal) ShowNeeds(m model.Model) {
	if t.cards == nil {
		return
	}
	if needs, ok := m.NeedsYou(); ok {
		t.cards.Show(progress.Card{Items: needs.Issues, Msg: needs.Line})
	}
}

func newTerminal(ctx context.Context, session paneSession, surface paneSurface, reconnect reconnect, rows paneRows) *terminal {
	t := &terminal{ctx: ctx, session: session, surface: surface, reconnect: reconnect, rows: rows, inputs: make(chan any), inputErrors: make(chan error, 1)}
	t.stopInput = startInputReader(ctx, session, rows, t.inputs, t.inputErrors)
	return t
}

func (t *terminal) Render(v tern.View) error { return t.surface.Render(v) }

func (t *terminal) Caps() tern.Caps { return t.session.Caps() }

// Rows is the Pane's height as its rows source last read it, 0 when unknown.
func (t *terminal) Rows() int { return t.rows.Rows() }

func (t *terminal) Inputs() <-chan any        { return t.inputs }
func (t *terminal) InputErrors() <-chan error { return t.inputErrors }

func (t *terminal) Close() {
	t.stopInput()
	t.surface.Close()
	t.session.Close()
}

// Suspend hands the terminal to run and resumes the Pane afterwards through the injected reconnect.
// When resuming fails the terminal is unusable and the error is returned.
func (t *terminal) Suspend(run func()) error {
	t.stopInput()
	t.surface.Close()
	// The Session must be closed first: Suspend leaves its stdin pump and raw mode active.
	t.session.Close()
	run()
	session, surface, err := t.reconnect(t.ctx)
	if err != nil {
		return err
	}
	t.session, t.surface = session, surface
	t.stopInput = startInputReader(t.ctx, session, t.rows, t.inputs, t.inputErrors)
	return nil
}

func connectPane(closable bool) reconnect {
	return func(ctx context.Context) (paneSession, paneSurface, error) {
		session, err := tern.Connect(ctx, editorOptions())
		if err != nil {
			return nil, nil, err
		}
		surface, err := openSurface(session, closable)
		if err != nil {
			session.Close()
			return nil, nil, err
		}
		return session, surface, nil
	}
}
