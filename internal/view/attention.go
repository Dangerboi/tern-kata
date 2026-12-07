package view

import (
	"strconv"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/stencil-hq/tern-sdk/go/tern"
	"github.com/stencil-hq/tern-sdk/go/tern/ui"
)

const AttentionListID = "main.columns.list.attention"

func attention(m model.Model, now time.Time) tern.Element {
	address, refusal := m.InboxAddress()
	if refusal != nil {
		children := ui.Nodes(pageHead("heading", "Attention"), toneText("refused", ui.ToneError, model.Cannot("read", "your inbox", refusal)))
		return listPanel(m, 1, children)
	}
	// The count waits for the first answer: a zero before it would read as an empty inbox.
	count, loading := "", ""
	if m.Attention.Loaded {
		count = strconv.Itoa(len(m.Attention.Requests))
	}
	if m.Attention.Loading {
		loading = "loading…"
	}
	children := ui.Nodes(pageHead("heading", "Attention", count, m.AttentionHeader(), loading))
	if m.Attention.Err != nil {
		children = append(children, toneText("error", ui.ToneError, model.Cannot("read", "the Issues", m.Attention.Err)))
	}
	var cards []tern.Element
	group := ""
	for _, request := range m.Attention.Requests {
		if request.Group != group {
			group = request.Group
			cards = append(cards, attentionHeading(group))
		}
		cards = append(cards, attentionCard(m, request, request.IssueUID == m.Attention.Selected, now))
	}
	empty := "Loading Issues…"
	if m.Attention.Err != nil {
		empty = "The Issues could not be read."
	}
	list := ui.List{CommonWithoutMax: scrollerCommon("attention"), Max: fillMax, Empty: ui.T(empty), Children: cards}
	children = append(children, listAndEmpty(list, !m.Attention.Loaded, emptyState("Nothing needs attention", "Stuck and needs-human Issues, requests addressed to "+address+" and Issues labelled needs-review appear here."))...)
	return listPanel(m, 1, children)
}

// attentionHeading is the heading over a group of the Page's cards.
func attentionHeading(kind string) tern.Element {
	return ui.Text{Common: ui.Common{Key: "group-" + kind}, Spans: []ui.Span{{T: model.AttentionGroupTitle(kind), S: "strong"}}, Wrap: ui.WrapNone}
}

// attentionCard is one Issue that needs attention: its title and ref on the left, who asked and how long ago on the right when it
// holds a request, then each reason, whole on the selected card and its first line on the others. The age carries the absolute
// time in a hovercard.
func attentionCard(m model.Model, request model.AttentionRequest, selected bool, now time.Time) tern.Element {
	left := ui.Nodes(
		ui.Text{Common: ui.Common{Key: "title"}, Spans: []ui.Span{{T: request.Title, S: "strong"}}},
		ui.Text{Common: ui.Common{Key: "issue"}, Spans: []ui.Span{refSpan(request.QualifiedID(), true)}, Wrap: ui.WrapNone},
	)
	if request.Slot.Broadcast {
		left = append(left, ui.Badge{Common: ui.Common{Key: "tag", Tone: ui.ToneMuted}, Text: "broadcast"})
	}
	if request.Slot.Re != "" {
		left = append(left, ui.Text{Common: ui.Common{Key: "comment", Tone: ui.ToneMuted}, Text: "on a comment", Wrap: ui.WrapNone})
	}
	noShrink := 0.0
	age := model.RelativeTime(request.Updated, now)
	if sender := request.Sender(); sender != "" {
		age = sender + " · " + age
	}
	who := ui.Text{Common: ui.Common{Key: "who", Tone: ui.ToneMuted, Shrink: &noShrink}, Text: age, Wrap: ui.WrapNone}
	if !request.Updated.IsZero() {
		who.Hovercard = ui.Hovercard{Element: ui.Text{Common: ui.Common{Key: "stamp"}, Spans: []ui.Span{timeSpan(m.Calendar.Stamp(request.Updated))}}}
	}
	head := ui.Row{Common: ui.Common{Key: "head"}, Gap: ui.GapMD, Wrap: true, Justify: ui.JustifyBetween, Children: ui.Nodes(
		ui.Row{Common: ui.Common{Key: "subject"}, Gap: ui.GapMD, Wrap: true, Children: left}, who)}
	body := ui.Nodes(head)
	for i, reason := range request.Reasons {
		key := "reason" + strconv.Itoa(i)
		if selected {
			body = append(body, ui.Text{Common: ui.Common{Key: key}, Text: strings.TrimSpace(reason.Text)})
		} else {
			body = append(body, ui.Text{Common: ui.Common{Key: key}, Spans: []ui.Span{{T: model.FirstLine(reason.Text), S: "muted"}}, Wrap: ui.WrapNone})
		}
	}
	return ui.Card{Common: ui.Common{Key: request.IssueUID, Actions: &ui.Actions{Click: AttentionClick(request.IssueUID), DblClick: AttentionOpenClick(request.IssueUID)}}, Selected: selected, Children: body}
}
