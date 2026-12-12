package view_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

// legendOf is the legend's hints, each hint's text with its click, and the ids of the legend's other nodes.
func legendOf(t *testing.T, m model.Model) (hints map[string]string, order []string, nodes shown) {
	t.Helper()
	nodes = render(t, m)
	hints = map[string]string{}
	for _, cell := range nodes["dock.hints.grid"].C {
		click, _ := nodes[cell.ID].P["actions"].(map[string]any)["click"].(string)
		hints[text(nodes[cell.ID])] = click
		order = append(order, text(nodes[cell.ID]))
	}
	return hints, order, nodes
}

func legendModes(t *testing.T) map[string]model.Model {
	return map[string]model.Model{
		"list":   apply(browsing(), model.FocusColumnMsg{Column: model.ColumnList}),
		"detail": apply(browsing(), model.FocusColumnMsg{Column: model.ColumnDetail}),
		"card":   apply(browsing(), model.KeyMsg{Chord: "n"}),
	}
}

// legendWidths covers a phone, the edge of the narrow layout, a desktop Pane and the side-by-side layout.
var legendWidths = []int{model.MinCols, model.FoldedLegendCols - 1, model.FoldedLegendCols, model.SideBySideCols}

func TestFoldedLegendIsOneLineOfCounterEscAndKeysChipAtEveryWidth(t *testing.T) {
	for _, cols := range legendWidths {
		for name, m := range legendModes(t) {
			m = apply(m, model.ResizeMsg{Cols: cols})
			hints, _, nodes := legendOf(t, m)
			// A popup card is a layer: its legend is unfolded without a tap, and folds again when the card closes.
			if layer := name == "card"; layer != (len(hints) > 1) {
				t.Errorf("%s at %d: legend holds %q, want %s", name, cols, hints, map[bool]string{true: "the card's hints", false: "only Esc"}[layer])
			}
			if _, ok := nodes["dock.hints.position"]; !ok {
				t.Errorf("%s at %d: no counter", name, cols)
			}
			chip := nodes["dock.hints.keys"]
			if chip.K != "button" || text(chip) != "keys" || chip.P["actions"].(map[string]any)["click"] != view.LegendClick() {
				t.Errorf("%s at %d: keys chip = %v", name, cols, chip)
			}
			if esc, ok := nodes["dock.hints.grid.escape"]; ok && esc.P["actions"].(map[string]any)["click"] != view.KeyClick("escape") {
				t.Errorf("%s at %d: esc hint = %v", name, cols, esc)
			}
		}
	}
	list := apply(legendModes(t)["list"], model.ResizeMsg{Cols: model.FoldedLegendCols})
	if hints, _, _ := legendOf(t, list); hints["Esc Menu"] != view.KeyClick("escape") {
		t.Errorf("list legend = %q, want the esc Menu hint", hints)
	}
}

// cardHints is the hovercard's hints as "<keycap> <description>", read from its spans.
func cardHints(t *testing.T, nodes shown) []string {
	t.Helper()
	var card struct {
		C []struct {
			P struct {
				Spans []struct{ T string }
			}
		}
	}
	raw := hovercardOf(t, nodes, "dock.hints.keys")
	if raw == "" {
		t.Fatal("the keys chip has no hovercard")
	}
	if err := json.Unmarshal([]byte(raw), &card); err != nil {
		t.Fatal(err)
	}
	var hints []string
	for _, c := range card.C {
		var b strings.Builder
		for _, s := range c.P.Spans {
			b.WriteString(s.T)
		}
		hints = append(hints, b.String())
	}
	return hints
}

func TestKeysChipHovercardListsTheModesHintsInLegendOrder(t *testing.T) {
	for _, cols := range legendWidths {
		for name, m := range legendModes(t) {
			m = apply(m, model.ResizeMsg{Cols: cols})
			_, want, _ := legendOf(t, apply(m, model.ToggleLegendMsg{}))
			if len(want) < 2 {
				t.Fatalf("%s at %d: open legend has %q", name, cols, want)
			}
			if got := cardHints(t, render(t, m)); !slices.Equal(got, want) {
				t.Errorf("%s at %d: hovercard\n%q\nwant\n%q", name, cols, got, want)
			}
		}
	}
}

func TestUnfoldedLegendHoldsTheFullGridOfItsModeAndAChipAtEveryWidth(t *testing.T) {
	for _, cols := range legendWidths {
		for name, m := range legendModes(t) {
			open := apply(m, model.ResizeMsg{Cols: cols}, model.ToggleLegendMsg{})
			got, gotOrder, nodes := legendOf(t, open)
			if len(got) < 2 {
				t.Errorf("%s at %d: unfolded hints %q", name, cols, gotOrder)
			}
			if _, ok := nodes["dock.hints.position"]; !ok {
				t.Errorf("%s at %d: unfolded legend has no counter", name, cols)
			}
			if _, ok := nodes["dock.hints.keys"]; !ok {
				t.Errorf("%s at %d: unfolded legend has no chip to fold it", name, cols)
			}
		}
	}
}
