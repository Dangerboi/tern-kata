package driver_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/view"
)

// typed presses the keys of text one by one.
func typed(t *testing.T, s driver.State, text string) driver.State {
	t.Helper()
	for _, r := range text {
		chord := string(r)
		if r == ' ' {
			chord = "space"
		}
		s = step(t, s, key(chord)).State
	}
	return s
}

// nodeText is the text of the rendered node with id, ok false when the view has none.
func nodeText(t *testing.T, s driver.State, id string) (string, bool) {
	t.Helper()
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		if n.ID == id {
			return nodeTextOf(n), true
		}
	}
	return "", false
}
