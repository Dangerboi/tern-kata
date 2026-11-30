package model

// OutsideMsg is a press outside the popup card on top (or outside the calendar drawn beside it). It does what Esc does there, but
// never drops text silently: a card that asks before discarding asks, an open calendar or select menu closes alone, and a card
// with nothing typed or changed since it opened closes. A card with typed or changed input and no question of its own is left as
// it is, since its Esc would drop the input.
type OutsideMsg struct{}

func (OutsideMsg) msg() {}

// outsideIsEsc reports whether an outside press may run Esc on the card on top.
func (m Model) outsideIsEsc() bool {
	entry, ok := m.topEntry()
	if !ok || entry.asks || entry.typed == nil || m.Dropdown.Open || m.DateCalendar.Open {
		return true
	}
	return m.typedCard != entry.card || entry.typed(m) == m.typedAt
}

// noteTyped keeps what the card that just opened holds as typed, the state an outside press compares the card's input with.
// The help sheet covers a card without closing it, so the note stays while it is open.
func (m Model) noteTyped() Model {
	entry, ok := m.openEntry()
	switch {
	case !ok:
		m.typedCard, m.typedAt = NoCard, ""
	case entry.card != m.typedCard:
		m.typedCard, m.typedAt = entry.card, ""
		if entry.typed != nil {
			m.typedAt = entry.typed(m)
		}
	}
	return m
}
