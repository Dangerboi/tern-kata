//go:build !windows

package worker

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestSecretValuesSkipAFifoWithoutBlocking(t *testing.T) {
	kataHomeWith(t, "")
	fifo := filepath.Join(t.TempDir(), "tok")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("fifos unavailable: %v", err)
	}
	w := &Worker{opt: Options{Config: Config{Secrets: map[string]SecretSource{"tok": {File: fifo}}}}}
	j := &Journal{SecretRefs: map[string]string{"MY_TOKEN": "tok"}}
	done := make(chan []string, 1)
	go func() { done <- w.secretValues(j) }()
	select {
	case got := <-done:
		if len(got) != 0 {
			t.Errorf("secretValues = %q, want none", got)
		}
	case <-time.After(time.Second):
		t.Fatal("secretValues blocked on a FIFO")
	}
}
