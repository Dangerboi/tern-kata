// Package driver is the Pane driver: one pure step from a Tern input or a
// daemon result to the next state, the view to draw, the Tern ops to send and
// the daemon commands to run. It decodes, calls the model, renders and routes;
// the view decides which focus, reveal and scroll targets are safe to name,
// because Tern answers an op on a node it does not draw with an error event
// that ends the program.
package driver

import (
	"fmt"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern/sdk/go/tern"
)

type State struct {
	Model model.Model
	Focus string
	// selectClosed says the last Tern input closed an open select menu. Tern sends a press outside a menu as the close and then the
	// press's outside action, back to back and with no user input between them (no focus event either), so an outside that comes
	// before any other user input belongs to that press and closes only the menu. Every input the user makes ends the mark (see
	// userActed: a key, a pointer action, a select, a focus, a toggle, a comment, a change, and a body Edit or Undo), and so do a
	// change of the card on top and a new surface, so it never outlives its press. Events that are not the user acting (the
	// agent-states relay, a theme, visibility or checkout change, a feature or unknown event) and daemon or model
	// messages, a resize included (the Pane turns it into a model message), leave it. The Pane measures no time: a late step
	// cannot make it the user's own press. A select closed by a click on its own button or on blank space in the card sends no outside, so the user's next
	// press outside after it is dropped once, and the one after acts.
	selectClosed bool
}

// Fresh is the state after the surface was replaced: Tern holds no caret, so
// the next step sends the text focus again.
func (s State) Fresh() State {
	s.Focus, s.selectClosed = "", false
	return s
}

// Output is what one step asks of the process, in this order: render View,
// send Ops, launch Cmds, then run Editor. A non-nil Err is fatal; Quit ends the
// loop without drawing.
type Output struct {
	State State
	// View is nil when the input changed nothing to draw.
	View *tern.View
	Ops  []tern.Op
	Cmds []model.Cmd
	// Editor is the $EDITOR round trip, kept apart so every daemon command of the step runs before it.
	Editor *model.OpenDraftEditor
	Quit   bool
	Err    error
}

// Step applies in, a tern.Input or a model.Msg (a daemon result), to s. now is
// the time the view measures relative dates from.
func Step(s State, in any, now time.Time) Output {
	var msg model.Msg
	switch in := in.(type) {
	case model.Msg:
		msg = in
	case *tern.ErrorEvent:
		// The SDK queues raw focus/reveal ops even when a later Render replaces their nodes.
		if id, ok := strings.CutPrefix(in.Msg, "unknown id "); ok && view.ExpectedUnknownID(id) {
			return Output{State: s}
		}
		return Output{State: s, Err: fmt.Errorf("Tern surface: %s", in.Msg)}
	case tern.Input:
		closedMenu := s.selectClosed
		if userActed(in) {
			s.selectClosed = false
		}
		msg = decode(in)
		if act, ok := in.(*tern.Action); ok && act.Act == view.OutsideClick {
			if act.ID != view.OutsideTarget(s.Model) || closedMenu {
				return Output{State: s}
			}
		}
		if toggle, ok := msg.(model.DropdownToggleMsg); ok && !toggle.Open && s.Model.Dropdown.Open && s.Model.Dropdown.Field == toggle.Field {
			s.selectClosed = true
		}
	}
	if msg == nil {
		return Output{State: s}
	}

	previousSelection := s.Model.CurrentSelection()
	s.Model.Now = now
	m, cmds := model.Update(s.Model, msg)
	if m.TopCard() != s.Model.TopCard() {
		s.selectClosed = false
	}
	s.Model = m
	if m.Quitting {
		return Output{State: s, Quit: true}
	}
	out := Output{State: s}
	v := view.Render(m, now)
	out.View = &v
	out.route(m, cmds)
	if target := view.TextFocusID(m); target != s.Focus {
		out.Ops = append(out.Ops, tern.OpFocus(target))
		out.State.Focus = target
	}
	if reveal := view.SelectionRevealID(m, msg, previousSelection); reveal != "" {
		out.Ops = append(out.Ops, tern.OpReveal(reveal, "nearest"))
	}
	return out
}

// userInput reports whether in is the user acting, not the window half relaying what it saw: the agent-states relay comes on every
// agent state event, whatever the user does. A body Edit or Undo is the user typing.
func userInput(in tern.Input) bool {
	switch in := in.(type) {
	case *tern.Select, *tern.Focus, *tern.Toggle, *tern.Comment, *tern.Change, *tern.Edit, *tern.Undo:
		return true
	case *tern.Action:
		return in.Act != string(model.AgentStatesAction)
	}
	return false
}

// userActed reports whether in is a key or other user input: what ends the select-close mark.
func userActed(in tern.Input) bool {
	_, isKey := in.(tern.Key)
	return isKey || userInput(in)
}

// route turns the step's Cmds into ops and the Output's Cmds and Editor. Its ops go ahead of the step's focus op: a menu the
// pointer opened stayed open when its close came behind a focus op (tab moving to the next field).
func (out *Output) route(m model.Model, cmds []model.Cmd) {
	for _, cmd := range cmds {
		switch cmd := cmd.(type) {
		case model.Scroll:
			if target := view.ScrollTarget(m, cmd.Column); target != "" {
				out.Ops = append(out.Ops, tern.OpScroll(target, string(cmd.By)))
			}
		case model.RevealActivityTab:
			if id := view.ActivityRevealID(m); id != "" {
				out.Ops = append(out.Ops, tern.OpReveal(id, "start"))
			}
		case model.CloseSelectMenu:
			// The Pane drew the menu closed (no open prop) while the pointer had it open, so drawing it closed again changes
			// nothing Tern would apply; setting the prop and deleting it again is a close Tern applies.
			if id := view.CloseSelectTarget(m, cmd.Card, cmd.Field); id != "" {
				out.Ops = append(out.Ops, tern.OpSet(id, map[string]any{"open": true}), tern.OpSet(id, map[string]any{"open": nil}))
			}
		case model.CloseCardMenu:
			if id := view.CardMenuTarget(m, cmd.UID); id != "" {
				out.Ops = append(out.Ops, tern.OpSet(id, map[string]any{"open": true}), tern.OpSet(id, map[string]any{"open": nil}))
			}
		case model.OpenDraftEditor:
			out.Editor = &cmd
		default:
			out.Cmds = append(out.Cmds, cmd)
		}
	}
}
