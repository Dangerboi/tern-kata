package main

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/stencil-hq/tern-sdk/go/tern"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// scriptSession hands the Pane its inputs in order, then ends with end, or blocks until ctx ends when end is nil.
type scriptSession struct {
	stubSession
	inputs []tern.Input
	end    error
}

func (s *scriptSession) Next(ctx context.Context) (tern.Input, error) {
	if len(s.inputs) > 0 {
		in := s.inputs[0]
		s.inputs = s.inputs[1:]
		return in, nil
	}
	if s.end != nil {
		return nil, s.end
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

// hookSurface runs onRender on the first Render and returns renderErr from it.
type hookSurface struct {
	stubSurface
	onRender  func()
	renderErr error
}

func (h *hookSurface) Render(tern.View) error {
	if h.onRender != nil {
		h.onRender()
	}
	return h.renderErr
}

func TestOnlyADeliberateQuitClearsThePanesRestore(t *testing.T) {
	cases := []struct {
		name        string
		session     *scriptSession
		surface     *hookSurface
		wantCleared bool
		wantErr     bool
	}{
		{name: "the user quits", session: &scriptSession{inputs: []tern.Input{tern.Key{Name: "c", Ctrl: true}}}, surface: &hookSurface{}, wantCleared: true},
		{name: "a stop signal", session: &scriptSession{}, surface: &hookSurface{}},
		{name: "the input ends", session: &scriptSession{end: io.EOF}, surface: &hookSurface{}},
		{name: "the input fails", session: &scriptSession{end: errors.New("input broke")}, surface: &hookSurface{}, wantErr: true},
		{name: "the surface reports an error", session: &scriptSession{inputs: []tern.Input{&tern.ErrorEvent{Msg: "boom"}}}, surface: &hookSurface{}, wantErr: true},
		{name: "the surface fails", session: &scriptSession{}, surface: &hookSurface{renderErr: errors.New("render broke")}, wantErr: true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PATH", t.TempDir()) // no kata to find: the Start commands fail instead of reaching a daemon
			t.Setenv("KATA_HOME", t.TempDir())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.name == "a stop signal" {
				tt.surface.onRender = cancel
			}
			term := newTerminal(ctx, tt.session, tt.surface, nil, ttyRows{})
			defer term.Close()
			cleared := 0
			err := runPaneClearingOnQuit(ctx, LaunchPlan{}, term, t.TempDir(), "", true,
				func(model.OpenDraftEditor) (model.DraftEditorClosed, error) { return model.DraftEditorClosed{}, nil },
				func() { cleared++ })
			if (err != nil) != tt.wantErr {
				t.Errorf("err = %v, want error: %v", err, tt.wantErr)
			}
			if got := cleared > 0; got != tt.wantCleared || cleared > 1 {
				t.Errorf("restore cleared %d times, want cleared: %v", cleared, tt.wantCleared)
			}
		})
	}
}
