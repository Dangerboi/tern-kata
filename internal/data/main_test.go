package data

import (
	"context"
	"errors"
	"os"
	"testing"
)

// No test runs the real `kata daemon locate`: one that wants an answer stubs locateDaemon itself.
func TestMain(m *testing.M) {
	locateDaemon = func(context.Context, []string, string) (string, string, error) {
		return "", "", errors.New("locate is not stubbed in this test")
	}
	tailStates = func(context.Context, []string, []string) ([]byte, error) {
		return nil, errors.New("tern events is not stubbed in this test")
	}
	os.Exit(m.Run())
}
