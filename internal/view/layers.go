package view

import (
	"slices"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/stencil-hq/tern-sdk/go/tern"
	"github.com/stencil-hq/tern-sdk/go/tern/ui"
)

// layerDraws is what draws each popup card's layer. The model's card table decides which cards exist, their order and their
// names; this is the one place the view says how each is drawn, and a card missing here draws nothing.
var layerDraws = map[model.Card]func(model.Model, time.Time) tern.Element{
	model.CardCreate:          func(m model.Model, _ time.Time) tern.Element { return createLayer(m) },
	model.CardDraft:           func(m model.Model, _ time.Time) tern.Element { return editorLayer(m) },
	model.CardWorkflow:        func(m model.Model, _ time.Time) tern.Element { return workflowLayer(m) },
	model.CardField:           func(m model.Model, _ time.Time) tern.Element { return fieldLayer(m) },
	model.CardClose:           func(m model.Model, _ time.Time) tern.Element { return closeLayer(m) },
	model.CardDates:           func(m model.Model, _ time.Time) tern.Element { return datesLayer(m) },
	model.CardToken:           func(m model.Model, _ time.Time) tern.Element { return tokenLayer(m) },
	model.CardRevoke:          func(m model.Model, _ time.Time) tern.Element { return revokeLayer(m) },
	model.CardDaemon:          func(m model.Model, _ time.Time) tern.Element { return daemonLayer(m) },
	model.CardDaemonRemove:    func(m model.Model, _ time.Time) tern.Element { return daemonRemoveLayer(m) },
	model.CardMove:            func(m model.Model, _ time.Time) tern.Element { return moveLayer(m) },
	model.CardAgent:           func(m model.Model, _ time.Time) tern.Element { return agentLayer(m) },
	model.CardAgentMessage:    func(m model.Model, _ time.Time) tern.Element { return agentMessageLayer(m) },
	model.CardDelete:          func(m model.Model, _ time.Time) tern.Element { return deleteLayer(m) },
	model.CardFederationAdopt: func(m model.Model, _ time.Time) tern.Element { return federationAdoptLayer(m) },
	model.CardFederationName:  func(m model.Model, _ time.Time) tern.Element { return federationNameLayer(m) },
	model.CardRecurrence:      func(m model.Model, _ time.Time) tern.Element { return recurrenceLayer(m) },
	model.CardJob:             func(m model.Model, now time.Time) tern.Element { return jobLayer(m, now) },
	model.CardBackfill:        func(m model.Model, _ time.Time) tern.Element { return backfillLayer(m) },
	model.CardProject:         func(m model.Model, _ time.Time) tern.Element { return projectLayer(m) },
	model.CardLanes:           func(m model.Model, _ time.Time) tern.Element { return lanesLayer(m) },
	model.CardWorker:          func(m model.Model, _ time.Time) tern.Element { return workerLayer(m) },
	model.CardEmbeddings:      func(m model.Model, _ time.Time) tern.Element { return embeddingsLayer(m) },
	model.CardAttachmentCopy:  func(m model.Model, _ time.Time) tern.Element { return attachmentCopyLayer(m) },
	model.CardFilter:          func(m model.Model, _ time.Time) tern.Element { return filterLayer(m) },
	model.CardView:            func(m model.Model, _ time.Time) tern.Element { return viewLayer(m) },
	model.CardPicker:          func(m model.Model, _ time.Time) tern.Element { return pickerLayer(m) },
}

// topLayer draws the popup card on top, if any. A press outside its topmost floating node runs Esc there unless Esc would drop
// typed text (see model.OutsideMsg): on the card it closes the card where Esc does, and on a calendar drawn beside the card it
// closes only the calendar. A Tern that does not send a card's backdrop press (see model.TernSendsOutside) gets no outside action at
// all, so a press outside does nothing there, the calendar's included.
func topLayer(m model.Model, now time.Time) tern.Element {
	draw := layerDraws[m.TopCard()]
	switch {
	case draw == nil:
		return nil
	case !m.SendsOutside:
		return draw(m, now)
	}
	return withOutside(draw(m, now))
}

// OutsideTarget is the id of the node whose outside action the Pane draws now: the calendar's layer while one is open beside the
// card on top, else the card's own layer; "" when no card is on top. An outside action from any other node came late (the layer it
// belonged to is gone) and must not run Esc on whatever shows now.
func OutsideTarget(m model.Model) string {
	card := m.TopCard()
	switch shown, open := m.ShownCalendar(); {
	case card == model.NoCard:
		return ""
	case open && shown.Card == card:
		return "layer." + calendarLayerKey(card)
	}
	return LayerID(card)
}

// withOutside gives the last overlay of layer, the one drawn on top, the outside action. Only that node gets it: a press on the
// card under an open calendar is outside the calendar, and it must not also close the card.
func withOutside(layer tern.Element) tern.Element {
	switch layer := layer.(type) {
	case ui.Overlay:
		return outsideOverlay(layer)
	case tern.Nodes:
		for i := len(layer) - 1; i >= 0; i-- {
			if overlay, ok := layer[i].(ui.Overlay); ok {
				nodes := slices.Clone(layer)
				nodes[i] = outsideOverlay(overlay)
				return nodes
			}
		}
	}
	return layer
}

func outsideOverlay(overlay ui.Overlay) ui.Overlay {
	actions := ui.Actions{}
	if overlay.Actions != nil {
		actions = *overlay.Actions
	}
	actions.Outside = OutsideClick
	overlay.Actions = &actions
	return overlay
}

const inputLeaf = "input"

// LayerID is the id of card's layer: "layer." and the card's name in the model's card table.
func LayerID(card model.Card) string { return "layer." + card.Name() }

// layerKey is the key of card's overlay under the layer, which makes LayerID the overlay's node id.
func layerKey(card model.Card) string { return card.Name() }

// FieldID is the node that holds card's field called name, under the card's layer; a card without fields has one input, named "".
func FieldID(card model.Card, name model.Field) string {
	if name == "" {
		name = inputLeaf
	}
	return itemID(LayerID(card), string(name))
}

// FieldFromID is the card and field whose node has id, found by walking the model's card table; the field is "" for the one
// input of a card without fields. A card with no input at all, as Backfill, has no node to name.
func FieldFromID(id string) (model.Card, model.Field, bool) {
	for _, card := range model.Cards() {
		fields, _ := model.CardFields(card)
		for _, field := range fields {
			if id == FieldID(card, field.Name) {
				return card, field.Name, true
			}
		}
		if model.CardInput(card) && id == FieldID(card, "") {
			return card, "", true
		}
	}
	return model.NoCard, "", false
}

func BodyTarget(id string) model.EditTarget {
	card, field, ok := FieldFromID(id)
	if !ok {
		return model.NoEditTarget
	}
	if target, body := model.CardBody(card); field == body {
		return target
	}
	return model.NoEditTarget
}
