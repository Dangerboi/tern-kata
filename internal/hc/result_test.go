package hc

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestResultRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	want := Result{RunUID: "r1", Step: "s", Attempt: 2, Status: "needs-human", Summary: "héllo\nworld"}
	if err := WriteResult(path, want); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", info.Mode())
		}
	}
	got, raw, err := ReadResult(path, "r1", "s", 2)
	if err != nil || got != want || len(raw) == 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestResultPromptJobHasNoStep(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	if err := WriteResult(path, Result{RunUID: "r1", Attempt: 1, Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadResult(path, "r1", "", 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadResult(path, "r1", "other", 1); err == nil {
		t.Fatal("step mismatch accepted")
	}
}

func TestResultStaleIdentityRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	if err := WriteResult(path, Result{RunUID: "r1", Attempt: 1, Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	for name, read := range map[string]func() error{
		"run":     func() error { _, _, err := ReadResult(path, "r2", "", 1); return err },
		"attempt": func() error { _, _, err := ReadResult(path, "r1", "", 2); return err },
	} {
		if err := read(); err == nil || !strings.Contains(err.Error(), "stale") {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestResultBadInputsRefusedOnWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	for name, r := range map[string]Result{
		"status":  {RunUID: "r", Attempt: 1, Status: "done"},
		"no run":  {Attempt: 1, Status: "failed"},
		"attempt": {RunUID: "r", Status: "failed"},
		"utf8":    {RunUID: "r", Attempt: 1, Status: "failed", Summary: "\xff"},
		"size":    {RunUID: "r", Attempt: 1, Status: "failed", Summary: strings.Repeat("a", MaxResultBytes)},
	} {
		if err := WriteResult(path, r); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := os.Lstat(path); err == nil {
		t.Fatal("a refused result left a file")
	}
}

func TestResultBadStatusRefusedOnRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	if err := os.WriteFile(path, []byte(`{"run_uid":"r","attempt":1,"status":"great","summary":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadResult(path, "r", "", 1); err == nil {
		t.Fatal("bad status accepted")
	}
}

func TestResultSymlinkRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "real.json")
	if err := WriteResult(target, Result{RunUID: "r", Attempt: 1, Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "result.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadResult(link, "r", "", 1); err == nil {
		t.Fatal("symlink followed")
	}
}

func TestResultOversizeRefusedOnRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	big := `{"run_uid":"r","attempt":1,"status":"failed","summary":"` + strings.Repeat("a", MaxResultBytes) + `"}`
	if err := os.WriteFile(path, []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadResult(path, "r", "", 1); err == nil {
		t.Fatal("oversize accepted")
	}
}
