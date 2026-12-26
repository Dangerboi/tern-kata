package driver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern/sdk/go/tern"
)

// slowLink is a surface whose frames are acked only when the test says so. It returns the frames' ops and the ack.
func slowLink(t *testing.T) (*tern.Surface, <-chan []json.RawMessage, func(seq int)) {
	t.Helper()
	for _, name := range []string{"TERN_TSP", "TMUX", "TMUX_PANE", "STY", "ZELLIJ", "TERN_TSP_RECORD"} {
		t.Setenv(name, "")
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	hello := make(chan struct{})
	frames := make(chan []json.RawMessage, 64)
	go func() {
		var buf []byte
		chunk := make([]byte, 4096)
		greeted := false
		for {
			n, err := outR.Read(chunk)
			buf = append(buf, chunk[:n]...)
			for {
				start := bytes.Index(buf, []byte("\x1b_tsp;"))
				if start < 0 {
					break
				}
				end := bytes.Index(buf[start:], []byte("\x1b\\"))
				if end < 0 {
					break
				}
				message, _ := tern.SplitMessage(buf[start+6 : start+end])
				switch {
				case message.Verb == tern.VerbQuery && !greeted:
					greeted = true
					close(hello)
				case message.Verb == tern.VerbFrame:
					var frame struct{ Ops []json.RawMessage }
					if json.Unmarshal(message.Body, &frame) == nil {
						frames <- frame.Ops
					}
				}
				buf = buf[start+end+2:]
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		<-hello
		_, _ = io.WriteString(inW, "\x1b_tsp;r;{\"r\":\"hello\",\"v\":1,\"term\":\"tern\",\"kinds\":[\"menu\"],\"apc\":65536,\"credits\":2,\"cols\":160}\x1b\\\x1b[?62c")
	}()
	session, err := tern.Connect(context.Background(), tern.Options{App: "test", In: inR, Out: outW, Timeout: 10 * time.Second,
		MakeRaw: func() (func() error, error) { return func() error { return nil }, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = session.Close()
		_ = inW.Close()
		_ = outR.Close()
	})
	surface, err := session.Open(tern.SurfaceOptions{ID: "s"})
	if err != nil {
		t.Fatal(err)
	}
	return surface, frames, func(seq int) {
		_, _ = io.WriteString(inW, "\x1b_tsp;e;{\"ev\":\"ack\",\"sf\":\"s\",\"s\":"+string(rune('0'+seq))+"}\x1b\\")
	}
}

// The menu's open drawing is still held for a credit when a key closes it: what goes out after the ack has to close the menu
// the pointer opened in Tern.
func TestAKeyWhileTheOpenDrawingIsHeldStillClosesTheCardMenu(t *testing.T) {
	surface, frames, ack := slowLink(t)
	draw := func(out driver.Output) driver.State {
		t.Helper()
		if err := surface.Render(*out.View); err != nil {
			t.Fatal(err)
		}
		if err := surface.Send(out.Ops...); err != nil {
			t.Fatal(err)
		}
		return out.State
	}
	next := func() []json.RawMessage {
		t.Helper()
		select {
		case ops := <-frames:
			return ops
		case <-time.After(10 * time.Second):
			t.Fatal("no frame")
			return nil
		}
	}
	s := dragPane(t)
	v := view.Render(s.Model, now)
	draw(driver.Output{State: s, View: &v})
	next()
	card := rowOf(t, s.Model, view.BoardID, "a")
	// A second unacked frame takes the last credit. It keeps the card selected, so Tern holds its menu node.
	s = step(t, s, model.ToggleLegendMsg{}).State
	if err := surface.Render(view.Render(s.Model, now)); err != nil {
		t.Fatal(err)
	}
	next()
	s = draw(step(t, s, &tern.Toggle{ID: card + ".id.more", Open: true}))
	draw(step(t, s, key("escape")))
	select {
	case ops := <-frames:
		t.Fatalf("a frame went out without a credit: %s", ops)
	case <-time.After(80 * time.Millisecond):
	}
	ack(2)
	var added, deleted bool
	for _, raw := range next() {
		var op []any
		if err := json.Unmarshal(raw, &op); err != nil {
			t.Fatal(err)
		}
		id, _ := op[1].(string)
		switch {
		case op[0] == "del" && id == card+".id.more":
			deleted = true
		case op[0] == "add" && id == card+".id.more-1":
			added = true
			node, _ := op[4].(map[string]any)
			if props, _ := node["p"].(map[string]any); props["open"] != nil {
				t.Errorf("the new menu node is drawn open: %s", raw)
			}
		case op[0] == "set" && strings.HasPrefix(id, card+".id.more"):
			t.Errorf("an extra op on the menu: %s", raw)
		}
	}
	if !added || !deleted {
		t.Errorf("after the ack: new node added %v, the node Tern holds open deleted %v; want both", added, deleted)
	}
}
