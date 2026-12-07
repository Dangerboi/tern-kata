package driver_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern-sdk/go/tern"
)

func node(t *testing.T, nodes []tern.WireNode, id string) tern.WireNode {
	t.Helper()
	at := slices.IndexFunc(nodes, func(n tern.WireNode) bool { return n.ID == id })
	if at < 0 {
		t.Fatalf("the Board draws no node %s", id)
	}
	return nodes[at]
}

// spanStyle is the style of the first span of a text node.
func spanStyle(t *testing.T, n tern.WireNode) string {
	t.Helper()
	spans, _ := n.P["spans"].([]any)
	if len(spans) == 0 {
		t.Fatalf("%s has no spans", n.ID)
	}
	style, _ := spans[0].(map[string]any)["s"].(string)
	return style
}

func TestColumnHeadersTakeTheirOwnTones(t *testing.T) {
	s := boardPane(t)
	nodes := wireNodes(t, view.Render(s.Model, now))
	for i, tone := range []string{"muted", "pending", "warning", "success"} {
		head := node(t, nodes, fmt.Sprintf("%s.lane%d.head.title", view.BoardID, i))
		if got := head.P["tone"]; got != tone {
			t.Errorf("column %d header tone = %v, want %s", i, got, tone)
		}
	}
}

func TestCardPartsEachDrawInTheirTone(t *testing.T) {
	open := ownedBy(boardCard("open", "needs-info", "ready-for-agent", "bug"), "ada")
	done := closedAt("done", time.October, 7)
	s := boardPane(t, open, done)
	s = step(t, s, model.SelectMsg{UID: "open"}).State
	nodes := wireNodes(t, view.Render(s.Model, now))
	card := func(uid, part string) tern.WireNode {
		id := rowOf(t, s.Model, view.BoardID, uid)
		if part != "" {
			id += "." + part
		}
		return node(t, nodes, id)
	}

	for _, c := range []struct {
		uid, part, tone string
	}{
		{"open", "id.short", "pending"},
		{"open", "labels.label-bug", "neutral"},
		{"open", "labels.label-needs-info", "neutral"},
		{"done", "id.short", "success"},
	} {
		if got := card(c.uid, c.part).P["tone"]; got != c.tone {
			t.Errorf("%s %s tone = %v, want %s", c.uid, c.part, got, c.tone)
		}
	}
	if got := spanStyle(t, card("open", "title")); got != "" {
		t.Errorf("an open card's title style = %q, want the normal text colour", got)
	}
	if got := spanStyle(t, card("open", "facts.owner")); got != "" {
		t.Errorf("the owner style = %q, want the normal text colour", got)
	}
	if got := spanStyle(t, card("done", "title")); got != "muted" {
		t.Errorf("a Done card's title style = %q, want muted", got)
	}
	if got := card("done", "").P["tone"]; got != "muted" {
		t.Errorf("a Done card's ring tone = %v, want muted", got)
	}
}
