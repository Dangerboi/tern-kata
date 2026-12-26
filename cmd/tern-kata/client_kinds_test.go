package main

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/stencil-hq/tern/sdk/go/tern"
)

func TestTheClientsKindsPickTheBodyAndTheCardMenu(t *testing.T) {
	for _, c := range []struct {
		kinds     []string
		doc, menu bool
	}{
		{kinds: []string{"text", "doc", "menu"}, doc: true, menu: true},
		{kinds: []string{"text", "doc"}, doc: true},
		{kinds: []string{"text", "menu"}, menu: true},
		{kinds: []string{"text"}},
	} {
		m := withClientKinds(model.Model{}, tern.Caps{Kinds: c.kinds})
		if m.InPlaceBody != c.doc || m.NativeMenu != c.menu {
			t.Errorf("kinds %q: InPlaceBody %v, NativeMenu %v; want %v, %v", c.kinds, m.InPlaceBody, m.NativeMenu, c.doc, c.menu)
		}
	}
}
