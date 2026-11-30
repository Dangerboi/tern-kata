package model

import "maps"

// OutsideMsg is a press outside the popup card on top (or outside the calendar drawn beside it). It does what Esc does there, but
// never drops input silently and never answers a question for the user: a card that asks before discarding asks, an open calendar
// or select menu closes alone, a card with nothing typed or changed since it opened closes, and so does a card whose input is
// settled (saved). A card in a question mode whose Esc closes it with a decision (see escAnswers) is left as it is; a question
// whose Esc only dismisses it keeps the card, so the press dismisses it. A card with typed or changed input and no question of
// its own is left as it is, since its Esc would drop the input.
type OutsideMsg struct{}

func (OutsideMsg) msg() {}

// outsideIsEsc reports whether an outside press may run Esc on the card on top. It may not when the card asks a question that its
// Esc answers (escAnswers), and not when the card holds input that Esc would drop (not settled, no discard question, and not as
// opened). A card with input and no record of how it opened is left alone: the press cannot tell that nothing was typed.
func (m Model) outsideIsEsc() bool {
	entry, ok := m.topEntry()
	if ok && entry.answers(m) {
		return false
	}
	if !ok || entry.asks() || entry.typed == nil || m.Dropdown.Open || m.DateCalendar.Open || (entry.settled != nil && entry.settled(m)) {
		return true
	}
	opened, recorded := m.openedWith[entry.card]
	return recorded && entry.typed(m) == opened
}

// noteTyped records, for each card with input, what it holds on the update where it opens, and forgets it on the update where it
// closes. A card keeps its record while another card opens over it and closes again, so what was typed before stays typed.
func (m Model) noteTyped() Model {
	cloned := false
	for _, entry := range cards {
		if entry.typed == nil {
			continue
		}
		_, recorded := m.openedWith[entry.card]
		open := entry.open(m)
		if open == recorded {
			continue
		}
		if !cloned {
			m.openedWith, cloned = maps.Clone(m.openedWith), true
			if m.openedWith == nil {
				m.openedWith = map[Card]string{}
			}
		}
		if open {
			m.openedWith[entry.card] = entry.typed(m)
		} else {
			delete(m.openedWith, entry.card)
		}
	}
	if cloned && len(m.openedWith) == 0 {
		m.openedWith = nil
	}
	return m
}
