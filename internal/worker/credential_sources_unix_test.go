//go:build !windows

package worker

import (
	"net"
	"os"
	"path/filepath"
	"strings"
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

func TestReadSecretReturnsFromAFifoWithoutBlocking(t *testing.T) {
	kataHomeWith(t, "")
	fifo := filepath.Join(t.TempDir(), "tok")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("fifos unavailable: %v", err)
	}
	cfg := Config{Secrets: map[string]SecretSource{"tok": {File: fifo}}}
	for name, read := range map[string]func(string) (string, error){"readSecret": cfg.readSecret, "readSecretRaw": cfg.readSecretRaw} {
		done := make(chan error, 1)
		go func() { _, err := read("tok"); done <- err }()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s read a FIFO", name)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s blocked on a FIFO", name)
		}
	}
}

func TestSecretSwappedForALinkIsRefusedButStillMasked(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	writeFile(t, real, "super-secret-value\n")
	if err := os.Chmod(real, 0o600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(dir, "tok")
	if err := os.Symlink(real, secret); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	kataHomeWith(t, "")
	cfg := Config{Secrets: map[string]SecretSource{"tok": {File: secret}}}
	if _, err := cfg.readSecret("tok"); err == nil || !strings.Contains(err.Error(), "links are refused") {
		t.Errorf("readSecret followed a link: %v", err)
	}
	w := &Worker{opt: Options{Config: cfg}}
	got := w.secretValues(&Journal{SecretRefs: map[string]string{"X": "tok"}})
	if len(got) != 1 || got[0] != "super-secret-value" {
		t.Errorf("secretValues = %q, want the linked value masked", got)
	}
}

func TestReadSecretRefusesAnOpenModeJudgedOnTheOpenedFile(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "tok")
	writeFile(t, secret, "v")
	if err := os.Chmod(secret, 0o644); err != nil {
		t.Fatal(err)
	}
	kataHomeWith(t, "")
	cfg := Config{Secrets: map[string]SecretSource{"tok": {File: secret}}}
	if _, err := cfg.readSecret("tok"); err == nil || !strings.Contains(err.Error(), "mode 0600") {
		t.Errorf("readSecret = %v, want a mode refusal", err)
	}
	if v, err := cfg.readSecretRaw("tok"); err != nil || v != "v" {
		t.Errorf("readSecretRaw = %q, %v", v, err)
	}
}

func TestSecretOverTheCapIsRefusedOnBothPaths(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "tok")
	writeFile(t, secret, strings.Repeat("a", maxSecretFileBytes+1))
	if err := os.Chmod(secret, 0o600); err != nil {
		t.Fatal(err)
	}
	kataHomeWith(t, "")
	cfg := Config{Secrets: map[string]SecretSource{"tok": {File: secret}}}
	for name, read := range map[string]func(string) (string, error){"readSecret": cfg.readSecret, "readSecretRaw": cfg.readSecretRaw} {
		if _, err := read("tok"); err == nil || !strings.Contains(err.Error(), "larger than") {
			t.Errorf("%s = %v, want a size refusal", name, err)
		}
	}
}

func TestOpenedSecretIdenticalToAuthTokenIsRefused(t *testing.T) {
	home := kataHomeWith(t, "")
	token := filepath.Join(home, "auth-token")
	writeFile(t, token, "kata-token")
	linked := filepath.Join(t.TempDir(), "tok")
	if err := os.Link(token, linked); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	src := SecretSource{File: linked}
	f, info, err := openSecretFile(linked, false)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if why := openedAlias(src, info, []string{filepath.Join(home, "auth-token")}); why == "" {
		t.Error("an opened file identical to auth-token was accepted")
	}
	other := filepath.Join(t.TempDir(), "other")
	writeFile(t, other, "x")
	oi, _ := os.Stat(other)
	if why := openedAlias(src, oi, []string{token}); why != "" {
		t.Errorf("an unrelated file was refused: %s", why)
	}
}

func TestSecretSocketIsNotARegularFile(t *testing.T) {
	kataHomeWith(t, "")
	sock := filepath.Join(t.TempDir(), "s")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", sock)
	if err != nil {
		t.Skipf("unix sockets unavailable: %v", err)
	}
	defer l.Close()
	cfg := Config{Secrets: map[string]SecretSource{"tok": {File: sock}}}
	for name, read := range map[string]func(string) (string, error){"readSecret": cfg.readSecret, "readSecretRaw": cfg.readSecretRaw} {
		if _, err := read("tok"); err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("%s = %v, want not-a-regular-file", name, err)
		}
	}
}
