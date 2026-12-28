package main

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dangerboi/tern-kata/internal/data"
)

// fakePin records the tern commands pinAwake runs; on and off, when set, answer them.
type fakePin struct {
	on, off func(context.Context) error

	mu    sync.Mutex
	calls [][]string
}

func (f *fakePin) run(ctx context.Context, _ time.Duration, args []string) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, args)
	f.mu.Unlock()
	answer := f.off
	if slices.Equal(args, data.KeepAwakeArgs("b1", true)) {
		answer = f.on
	}
	if answer == nil {
		return nil, nil
	}
	return nil, answer(ctx)
}

func (f *fakePin) ran(t *testing.T, on ...bool) {
	t.Helper()
	want := make([][]string, len(on))
	for i, state := range on {
		want[i] = data.KeepAwakeArgs("b1", state)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.EqualFunc(f.calls, want, slices.Equal) {
		t.Errorf("tern ran %q, want %q", f.calls, want)
	}
}

// unanswered is a tern command that ends only when it is cancelled.
func unanswered(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestPinAwakePinsAndUnpins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakePin{}
		unpin := pinAwake(f.run, "b1")
		synctest.Wait()
		f.ran(t, true)
		unpin()
		f.ran(t, true, false)
	})
}

func TestUnpinWaitsForAPinStillRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		answer := make(chan struct{})
		f := &fakePin{on: func(context.Context) error { <-answer; return nil }}
		unpin := pinAwake(f.run, "b1") // returns though tern has not answered
		done := make(chan struct{})
		go func() {
			defer close(done)
			unpin()
		}()
		synctest.Wait()
		f.ran(t, true)
		close(answer)
		<-done
		f.ran(t, true, false)
	})
}

func TestUnpinCancelsAnUnansweredPinAndSendsNoUnpin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cancelled error
		f := &fakePin{on: func(ctx context.Context) error {
			cancelled = unanswered(ctx)
			return cancelled
		}}
		unpin := pinAwake(f.run, "b1")
		start := time.Now()
		unpin()
		if took := time.Since(start); took > unpinTimeout {
			t.Errorf("unpin took %s, want at most %s", took, unpinTimeout)
		}
		if !errors.Is(cancelled, context.Canceled) {
			t.Errorf("the pin ended with %v, want it cancelled", cancelled)
		}
		f.ran(t, true)
	})
}

func TestUnpinBoundsThePinAndUnpinTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakePin{
			on:  func(context.Context) error { time.Sleep(unpinTimeout / 2); return nil },
			off: unanswered,
		}
		unpin := pinAwake(f.run, "b1")
		start := time.Now()
		unpin()
		if took := time.Since(start); took > unpinTimeout {
			t.Errorf("unpin took %s, want at most %s", took, unpinTimeout)
		}
		f.ran(t, true, false)
	})
}

func TestUnpinFollowsAFailedPin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakePin{on: func(context.Context) error { return errors.New("tern failed") }}
		pinAwake(f.run, "b1")()
		f.ran(t, true, false)
	})
}

func TestPinAwakeLeavesABlankBlockAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, block := range []string{"", "  "} {
			f := &fakePin{}
			pinAwake(f.run, block)()
			synctest.Wait()
			f.ran(t)
		}
	})
}

func TestOnlyARestoredPaneQuitBeforeItIsDrawnIsUnpinned(t *testing.T) {
	for name, c := range map[string]struct {
		env  []string
		want [][]string
	}{
		"restored by Tern": {[]string{"KATA_HOME=/home/dana/.kata"}, [][]string{{"keep-awake", "7", "off"}}},
		"any other start":  {nil, nil},
	} {
		var ran [][]string
		unpinRestored(LaunchPlan{Env: c.env}, func(_ context.Context, _ time.Duration, args []string) ([]byte, error) {
			ran = append(ran, args)
			return nil, nil
		}, "7")
		if !reflect.DeepEqual(ran, c.want) {
			t.Errorf("%s: tern ran %q, want %q", name, ran, c.want)
		}
	}
}
