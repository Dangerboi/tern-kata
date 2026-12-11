package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Nothing replaced: the real check keeps serving over several ticks, both when the watched path is the running binary and when
// it is another file than the running image, as with a wrapper that keeps argv[0].
func TestWatchBinaryKeepsServingWithRealImageCheck(t *testing.T) {
	if runningImageGone() {
		t.Fatal("the test binary reports its image gone")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "wrapper")
	writeBinary(t, other, "a wrapper that is not the running image")
	for name, path := range map[string]string{"running image": exe, "another file": other} {
		start, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		ctx := t.Context()
		ch := watchBinary(ctx, path, start, runningImageGone, watchTick, probeAlways)
		if fires(ch, 20*watchTick) {
			t.Errorf("%s: fired with nothing replaced", name)
		}
	}
}

const imageGoneEnv = "TERN_KATA_TEST_IMAGE_GONE"

// A process whose binary was unlinked reports its image gone: the child runs from a copy of the test binary, removes that copy,
// and checks runningImageGone.
func TestRunningImageGoneAfterUnlink(t *testing.T) {
	if os.Getenv(imageGoneEnv) != "" {
		if err := os.Remove(os.Args[0]); err != nil {
			t.Fatal(err)
		}
		if !runningImageGone() {
			t.Fatal("image unlinked but not reported gone")
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "child.test")
	src, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.OpenFile(copyPath+".new", os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	dst.Close()
	if err := os.Rename(copyPath+".new", copyPath); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(copyPath, "-test.run=^TestRunningImageGoneAfterUnlink$")
	cmd.Env = append(os.Environ(), imageGoneEnv+"=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, strings.TrimSpace(string(out)))
	}
}
