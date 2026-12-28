package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stencil-hq/tern/sdk/go/tern"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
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
			// Deferred first, so it runs last of the defers: the commands the Pane started end with ctx, and the folders they write to
			// (the Host id, the notes and lock files) must outlive them, or TempDir's removal races a write ("directory not empty").
			defer paneCommands.Wait()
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

// A stop that ends the edit or the reconnect after it ends the Pane cleanly; any other failure to resume is still the Pane's.
func TestAStopDuringTheEditorEndsThePaneAndDoesNotClearItsRestore(t *testing.T) {
	gone := errors.New("tern gone")
	for name, tt := range map[string]struct {
		signal bool
		err    error
		want   error
	}{
		"a stop signal":                   {signal: true},
		"a stop signal and a failed edit": {signal: true, err: gone},
		"a closed terminal at reconnect":  {err: fmt.Errorf("%w; your edited Draft is kept", errWaitStopped)},
		"the reconnect fails":             {err: gone, want: gone},
	} {
		t.Run(name, func(t *testing.T) {
			stopDuringTheEditor(t, tt.signal, tt.err, tt.want)
		})
	}
}

// typeConfigEdit presses keys until the editor has run. With no kata to ask, the Pane's own reads fail at some point and put it
// on its error screen, where keys do nothing; Retry takes it off again. Each round therefore retries, opens the Config Page,
// lists agent.toml and presses e.
func typeConfigEdit(ctx context.Context, term *terminal, edited *atomic.Bool) {
	rows := []model.ConfigFile{{Key: model.ConfigAgent, Title: "agent.toml", Path: "/cfg/agent.toml", Status: model.ConfigLoads, Actions: []model.ConfigAction{model.ConfigEdit}, Text: "a = 1\n", Starter: "a = 1\n"}}
	go func() {
		round := []any{model.Retry{}, tern.Key{Name: "shift+k"}, model.ConfigFilesLoaded{Request: 0, Folder: "/cfg", Files: rows}, tern.Key{Name: "k", Text: "k"}, tern.Key{Name: "e", Text: "e"}}
		for !edited.Load() {
			for _, in := range round {
				select {
				case term.inputs <- in:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
}

func stopDuringTheEditor(t *testing.T, signal bool, editErr, want error) {
	t.Helper()
	isolatePaneRoute(t)
	defer paneCommands.Wait() // see the quit test: the commands end with ctx and must be done before the folders go
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	term := newTerminal(ctx, &scriptSession{}, &hookSurface{}, nil, ttyRows{})
	defer term.Close()
	var edited atomic.Int32
	var ran atomic.Bool
	typeConfigEdit(ctx, term, &ran)
	cleared := 0
	err := runPaneClearingOnQuit(ctx, LaunchPlan{}, term, t.TempDir(), "", true,
		func(draft model.OpenDraftEditor) (model.DraftEditorClosed, error) {
			edited.Add(1)
			ran.Store(true)
			if signal {
				cancel() // the stop signal arrives while the editor runs
			}
			return model.DraftEditorClosed{UID: draft.UID, Text: draft.Text}, editErr
		},
		func() { cleared++ })
	if !errors.Is(err, want) {
		t.Errorf("err = %v, want %v", err, want)
	}
	if edited.Load() != 1 {
		t.Fatalf("the editor ran %d times, want once", edited.Load())
	}
	if cleared != 0 {
		t.Errorf("restore cleared %d times, want none", cleared)
	}
}

// resizingSession is a session whose width the test changes while the editor has the terminal.
type resizingSession struct {
	scriptSession
	cols atomic.Int32
}

func (s *resizingSession) Caps() tern.Caps { return tern.Caps{Cols: int(s.cols.Load())} }

type viewSurface struct {
	stubSurface
	onView func(tern.View)
}

func (s *viewSurface) Render(v tern.View) error { s.onView(v); return nil }

// The new session's caps are all that is left of a resize during the editor: the drain drops the queued event.
func TestThePaneTakesTheWidthItCameBackTo(t *testing.T) {
	isolatePaneRoute(t)
	defer paneCommands.Wait()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	session := &resizingSession{}
	session.cols.Store(200)
	var edited atomic.Bool
	var after tern.View
	surface := &viewSurface{onView: func(v tern.View) {
		if edited.Load() && ctx.Err() == nil {
			after = v
			cancel()
		}
	}}
	term := newTerminal(ctx, session, surface, nil, ttyRows{})
	defer term.Close()
	typeConfigEdit(ctx, term, &edited)
	err := runPaneClearingOnQuit(ctx, LaunchPlan{}, term, t.TempDir(), "", true,
		func(draft model.OpenDraftEditor) (model.DraftEditorClosed, error) {
			session.cols.Store(1)
			edited.Store(true)
			return model.DraftEditorClosed{UID: draft.UID, Text: draft.Text}, nil
		},
		func() {})
	if err != nil {
		t.Fatal(err)
	}
	// Too narrow for any column, so this view says so.
	if want := view.Render(model.Model{Cols: 1}, time.Time{}); !reflect.DeepEqual(after, want) {
		t.Errorf("view after the editor = %#v, want the one for 1 column", after)
	}
}
