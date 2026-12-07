package view

import (
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/stencil-hq/tern-sdk/go/tern/ui"
)

// columnTone is the colour of a Board column: Open is muted, In progress pending, Needs attention a warning and Done success.
func columnTone(column string) ui.Tone {
	switch column {
	case model.ColumnInProgress:
		return ui.TonePending
	case model.ColumnAttention:
		return ui.ToneWarning
	case model.ColumnDone:
		return ui.ToneSuccess
	}
	return ui.ToneMuted
}

// issueStateTone is the tone of an Issue's status word: open is plain text and closed is muted. Neither takes accent (where you
// are) or success (an outcome), so the status never competes with the selection or a run's result.
func issueStateTone(closed bool) ui.Tone {
	if closed {
		return ui.ToneMuted
	}
	return ui.ToneNeutral
}

// priorityText is a priority's text and tone: P0 error, P1 user, P2 warning, P3 info, P4 muted.
func priorityText(p *int64) (string, ui.Tone) {
	if p == nil {
		return "", ui.ToneMuted
	}
	text := model.PriorityText(p)
	switch *p {
	case 0:
		return text, ui.ToneError
	case 1:
		return text, ui.ToneUser
	case 2:
		return text, ui.ToneWarning
	case 3:
		return text, ui.ToneInfo
	}
	return text, ui.ToneMuted
}

// ownerSpan is an Issue's owner as plain text, never a badge; no owner reads as a muted "unassigned".
func ownerSpan(name string) ui.Span {
	if name == "" {
		return ui.Span{T: "unassigned", S: "muted"}
	}
	return ui.Span{T: name}
}

// labelChip is a label as a neutral chip: a label names a thing, and the colour belongs to the Board's columns.
func labelChip(text string) ui.Badge {
	return ui.Badge{Common: ui.Common{Key: "label-" + text, Tone: ui.ToneNeutral}, Text: text}
}

// runStateTone is the tone of a run's or job's state word: success went well, error failed, warning needs attention, pending
// is in progress, muted is cancelled or not known.
func runStateTone(state string) ui.Tone {
	switch state {
	case "succeeded":
		return ui.ToneSuccess
	case "failed":
		return ui.ToneError
	case "held", "paused", "expired":
		return ui.ToneWarning
	case "running", "pending":
		return ui.TonePending
	}
	return ui.ToneMuted
}

// toneStyle is the text span style closest to tone. Pending is Tern's own span token for words that wait on something; neutral is the plain text colour.
// Tern has no span token for user, so a user-toned span draws in the plain text colour, and its info token is the theme's syntax
// type colour, not the cyan of an info badge.
func toneStyle(tone ui.Tone) string {
	switch tone {
	case ui.ToneNeutral:
		return ""
	}
	return string(tone)
}

// toneText is a line of text drawn in tone. Tern draws a text node's Common.Tone only as chrome, which text has none of, so
// the text is one span in toneStyle(tone); Common.Tone still marks the line's role for tests.
func toneText(key string, tone ui.Tone, text string) ui.Text {
	return ui.Text{Common: ui.Common{Key: key, Tone: tone}, Spans: []ui.Span{{T: text, S: toneStyle(tone)}}}
}
