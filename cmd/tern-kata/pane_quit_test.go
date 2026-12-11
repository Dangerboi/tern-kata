package main

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

// isolatePaneRoute keeps a Pane under test off the user's folders and daemon: temp config and home folders, no kata to find (the
// Start commands fail instead of reaching a daemon), and none of the route variables the shell may hold.
func isolatePaneRoute(t *testing.T) {
	t.Helper()
	isolateConfig(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("KATA_HOME", t.TempDir())
	for _, name := range []string{"KATA_SERVER", "KATA_AUTH_TOKEN", "KATA_DSN", "KATA_DB", "KATA_POSTGRES_SCHEMA", "KATA_AUTH_TOKEN_FILE"} {
		t.Setenv(name, "")
	}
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
			isolatePaneRoute(t)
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

func TestAStopSignalDuringTheEditorDoesNotClearThePanesRestore(t *testing.T) {
	isolatePaneRoute(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	term := newTerminal(ctx, &scriptSession{}, &hookSurface{}, nil, ttyRows{})
	defer term.Close()
	// With no kata to ask, the Pane's own reads fail at some point and put it on its error screen, where keys do nothing; Retry takes
	// it off again. Each round therefore retries, opens the Config Page, lists agent.toml and presses e, until the editor runs.
	rows := []model.ConfigFile{{Key: model.ConfigAgent, Title: "agent.toml", Path: "/cfg/agent.toml", Status: model.ConfigLoads, Actions: []model.ConfigAction{model.ConfigEdit}, Text: "a = 1\n", Starter: "a = 1\n"}}
	var edited atomic.Int32
	go func() {
		round := []any{model.Retry{}, tern.Key{Name: "shift+k"}, model.ConfigFilesLoaded{Request: 0, Folder: "/cfg", Files: rows}, tern.Key{Name: "k", Text: "k"}, tern.Key{Name: "e", Text: "e"}}
		for edited.Load() == 0 {
			for _, in := range round {
				select {
				case term.inputs <- in:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	cleared := 0
	err := runPaneClearingOnQuit(ctx, LaunchPlan{}, term, t.TempDir(), "", true,
		func(draft model.OpenDraftEditor) (model.DraftEditorClosed, error) {
			edited.Add(1)
			cancel() // the stop signal arrives while the editor runs
			return model.DraftEditorClosed{UID: draft.UID, Text: draft.Text}, nil
		},
		func() { cleared++ })
	if err != nil {
		t.Errorf("err = %v, want a clean stop", err)
	}
	if edited.Load() != 1 {
		t.Fatalf("the editor ran %d times, want once", edited.Load())
	}
	if cleared != 0 {
		t.Errorf("restore cleared %d times, want none", cleared)
	}
}

func TestFinishCommandsLetsAOneShotCommandFinishWithinTheBound(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	var running sync.WaitGroup
	var wrote, cancelled atomic.Bool
	running.Go(func() {
		select {
		case <-time.After(50 * time.Millisecond):
			wrote.Store(true)
		case <-ctx.Done():
			cancelled.Store(true)
		}
	})
	finishCommands(&running, stop, 10*time.Second)
	if !wrote.Load() || cancelled.Load() {
		t.Errorf("wrote %v, cancelled %v; want the command finished, not cancelled", wrote.Load(), cancelled.Load())
	}
}

func TestFinishCommandsCancelsACommandThatOutlastsTheBoundAndWaitsForIt(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	var running sync.WaitGroup
	var returned atomic.Bool
	running.Go(func() {
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond) // a write that lands just after the cancel
		returned.Store(true)
	})
	const bound = 100 * time.Millisecond
	start := time.Now()
	finishCommands(&running, stop, bound)
	if took := time.Since(start); took < bound {
		t.Errorf("returned after %v, before the %v bound", took, bound)
	}
	if !returned.Load() {
		t.Error("finishCommands returned before the cancelled command did")
	}
}
