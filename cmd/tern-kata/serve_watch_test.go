package main

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

const watchTick = 10 * time.Millisecond

func notGone() bool { return false }

func probeAlways(context.Context, string) bool { return true }

func writeBinary(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func fires(ch <-chan struct{}, within time.Duration) bool {
	select {
	case <-ch:
		return true
	case <-time.After(within):
		return false
	}
}

func startWatch(t *testing.T, path string, probe func(context.Context, string) bool) <-chan struct{} {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	start, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return watchBinary(ctx, path, start, notGone, watchTick, probe)
}

func TestWatchBinaryFiresWhenReplaced(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "tern-kata")
	writeBinary(t, bin, "one")
	ch := startWatch(t, bin, probeAlways)
	next := filepath.Join(dir, "next")
	writeBinary(t, next, "one") // same content, size and mtime, new file: a reinstall of the same version
	info, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(next, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, bin); err != nil {
		t.Fatal(err)
	}
	if !fires(ch, 2*time.Second) {
		t.Fatal("rename-over did not fire")
	}
}

func TestWatchBinaryFiresOnInPlaceOverwrite(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "tern-kata")
	writeBinary(t, bin, "one")
	ch := startWatch(t, bin, probeAlways)
	writeBinary(t, bin, "longer content")
	if !fires(ch, 2*time.Second) {
		t.Fatal("overwrite did not fire")
	}
}

func TestWatchBinaryFiresOnMtimeChange(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "tern-kata")
	writeBinary(t, bin, "one")
	ch := startWatch(t, bin, probeAlways)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(bin, later, later); err != nil {
		t.Fatal(err)
	}
	if !fires(ch, 2*time.Second) {
		t.Fatal("mtime change did not fire")
	}
}

func TestWatchBinaryKeepsServingWhenUnchanged(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "tern-kata")
	writeBinary(t, bin, "one")
	var probes atomic.Int32
	ch := startWatch(t, bin, func(context.Context, string) bool { probes.Add(1); return true })
	if fires(ch, 20*watchTick) {
		t.Fatal("fired with no change")
	}
	if probes.Load() != 0 {
		t.Fatal("probed an unchanged file")
	}
}

func TestWatchBinaryFollowsRetargetedLink(t *testing.T) {
	dir := t.TempDir()
	one, two, link := filepath.Join(dir, "one"), filepath.Join(dir, "two"), filepath.Join(dir, "link")
	writeBinary(t, one, "one")
	writeBinary(t, two, "two")
	if err := os.Symlink(one, link); err != nil {
		t.Skip("no symlinks:", err)
	}
	ch := startWatch(t, link, probeAlways)
	tmp := filepath.Join(dir, "tmp")
	if err := os.Symlink(two, tmp); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, link); err != nil {
		t.Fatal(err)
	}
	if !fires(ch, 2*time.Second) {
		t.Fatal("retargeted link did not fire")
	}
}

func TestWatchBinaryKeepsServingWhenDeleted(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "tern-kata")
	writeBinary(t, bin, "one")
	ch := startWatch(t, bin, probeAlways)
	if err := os.Remove(bin); err != nil {
		t.Fatal(err)
	}
	if fires(ch, 20*watchTick) {
		t.Fatal("fired for a deleted binary")
	}
}

func TestWatchBinaryWaitsForRunnableReplacement(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "tern-kata")
	writeBinary(t, bin, "one")
	var probes atomic.Int32
	ch := startWatch(t, bin, func(context.Context, string) bool { return probes.Add(1) >= 3 })
	writeBinary(t, bin, "two, longer")
	if !fires(ch, 2*time.Second) {
		t.Fatal("never fired")
	}
	if n := probes.Load(); n != 3 {
		t.Fatalf("fired after %d probes, want 3", n)
	}
}

func TestWatchBinaryStopsWithContext(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "tern-kata")
	writeBinary(t, bin, "one")
	ctx, cancel := context.WithCancel(context.Background())
	start, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	ch := watchBinary(ctx, bin, start, notGone, watchTick, probeAlways)
	cancel()
	time.Sleep(5 * watchTick)
	writeBinary(t, bin, "two, longer")
	if fires(ch, 10*watchTick) {
		t.Fatal("fired after its context ended")
	}
}

func TestWatchBinaryFiresWhenImageGoneWithUnchangedFile(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "tern-kata")
	writeBinary(t, bin, "one")
	for name, runs := range map[string]bool{"runnable copy": true, "not runnable": false} {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		start, err := os.Stat(bin)
		if err != nil {
			t.Fatal(err)
		}
		ch := watchBinary(ctx, bin, start, func() bool { return true }, watchTick, func(context.Context, string) bool { return runs })
		if got := fires(ch, 20*watchTick); got != runs {
			t.Errorf("%s: fired = %v, want %v", name, got, runs)
		}
	}
}
