package model

// ToggleLegendMsg is a tap on the keys chip of the key legend: it unfolds the legend, or folds it again.
type ToggleLegendMsg struct{}

func (ToggleLegendMsg) msg() {}

// LegendFolded reports whether the key legend shows only the counter, esc and the keys chip, at every width, until a tap on the
// chip opens the full grid. While a popup card (a select is inside one) or the Menu is open the legend is never folded: its clickable hints
// are that layer's, and it folds again once the layer closes.
func (m Model) LegendFolded() bool {
	return !m.LegendOpen && m.TopCard() == NoCard
}

func toggleLegend(m Model) Model {
	m.LegendOpen = !m.LegendOpen
	m.legendMode = m.CurrentMode()
	return m
}

// foldLegend closes an open legend once a key (a tap on a hint or a card's button arrives as its key) has run, or the Pane has
// changed mode.
func foldLegend(msg Msg, next Model) Model {
	if !next.LegendOpen {
		return next
	}
	switch msg.(type) {
	case KeyMsg, ContextMenuPickMsg, ToastPressMsg: // every way a chord runs: a key, a menu pick, a toast's button
		next.LegendOpen = false
	default:
		if next.CurrentMode() != next.legendMode {
			next.LegendOpen = false
		}
	}
	return next
}
