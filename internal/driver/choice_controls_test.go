package driver_test

import (
	"reflect"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern-sdk/go/tern"
)

// Each choice field of a popup card is drawn as a select, tabs or switch control inside a FormField that is the field's node; a
// field that takes several values at once stays a row of words.
func TestChoiceFieldsDrawTheirControl(t *testing.T) {
	want := map[string][]model.Field{
		"Recurrence": {model.RecurrenceFrequency, model.RecurrenceEnds},
		"Job":        {model.JobFieldKind, model.JobFieldTrigger, model.JobFieldCatchup, model.JobFieldEnabled},
		"Worker":     {model.WorkerFieldTrust},
		"Filter":     {model.FilterProject, model.FilterStatus, model.FilterRelationship},
		"View":       {model.ViewBase, model.FilterProject, model.FilterStatus, model.FilterRelationship},
	}
	for _, c := range editingCards() {
		fields := want[c.name]
		if fields == nil {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			s := c.open(t)
			kinds := map[string]string{}
			for _, n := range wireNodes(t, view.Render(s.Model, now)) {
				kinds[n.ID] = n.K
			}
			for _, field := range fields {
				if got := kinds[view.FieldID(c.card, field)]; got != "field" {
					t.Errorf("%s is drawn as %q, want a FormField", field, got)
				}
				if got := kinds[view.ControlID(c.card, field)]; got != "select" && got != "tabs" && got != "switch" {
					t.Errorf("%s control is drawn as %q, want a select, tabs or switch", field, got)
				}
			}
		})
	}
	var recurrence editingCard
	for _, c := range editingCards() {
		if c.card == model.CardRecurrence {
			recurrence = c
		}
	}
	weekdays := recurrence.open(t)
	weekdays.Model.RecurrenceForm.Frequency = model.Weekly
	drawn := false
	for _, n := range wireNodes(t, view.Render(weekdays.Model, now)) {
		drawn = drawn || n.ID == view.FieldID(model.CardRecurrence, model.RecurrenceWeekdays)
		if n.ID == view.ControlID(model.CardRecurrence, model.RecurrenceWeekdays) {
			t.Errorf("Weekdays is drawn as a %s control", n.K)
		}
	}
	if !drawn {
		t.Error("the Weekdays field is not drawn, so its control cannot be checked")
	}
}

// A pick in a select or a tab strip and a flip of a switch are the Change, Select and Toggle events Tern sends; they set the
// field as the keys do.
func TestControlEventsSetTheChoice(t *testing.T) {
	cards := map[string]editingCard{}
	for _, c := range editingCards() {
		cards[c.name] = c
	}
	node := func(c editingCard, field model.Field) string { return view.ControlID(c.card, field) }
	t.Run("select pick", func(t *testing.T) {
		c := cards["Filter"]
		s := c.open(t)
		out := step(t, s, &tern.Change{ID: node(c, model.FilterRelationship), Value: "2"})
		if got := out.State.Model.FilterForm.Values.Relationship; got != "child" {
			t.Fatalf("relationship = %q, want child", got)
		}
		if out.State.Model.FilterForm.Field != model.FilterRelationship {
			t.Fatalf("focus %q, want the picked field", out.State.Model.FilterForm.Field)
		}
	})
	t.Run("tab pick", func(t *testing.T) {
		c := cards["Filter"]
		s := c.open(t)
		before := s.Model.FilterForm.Values.Status
		out := step(t, s, &tern.Select{ID: node(c, model.FilterStatus), Item: "1"})
		if got := out.State.Model.FilterForm.Values.Status; got == before || got == "" {
			t.Fatalf("status = %q after the second tab, want it changed from %q", got, before)
		}
		out = step(t, out.State, &tern.Select{ID: node(c, model.FilterStatus), Item: "0"})
		if got := out.State.Model.FilterForm.Values.Status; got != before {
			t.Fatalf("status = %q after the first tab, want %q", got, before)
		}
	})
	t.Run("switch flip", func(t *testing.T) {
		c := cards["Worker"]
		s := c.open(t)
		on := step(t, s, &tern.Change{ID: node(c, model.WorkerFieldTrust), Value: true}).State
		if !on.Model.WorkerCard.Trusted {
			t.Fatal("flipping the switch on did not trust")
		}
		off := step(t, on, &tern.Change{ID: node(c, model.WorkerFieldTrust), Value: false}).State
		if off.Model.WorkerCard.Trusted {
			t.Fatal("flipping the switch off kept the trust")
		}
		jc := cards["Job"]
		js := jc.open(t)
		flipped := step(t, js, &tern.Change{ID: node(jc, model.JobFieldEnabled), Value: false}).State
		if flipped.Model.JobForm.Enabled {
			t.Fatal("flipping Enabled off left the job enabled")
		}
	})
	t.Run("pointer opens and closes the dropdown", func(t *testing.T) {
		c := cards["Recurrence"]
		s := c.open(t)
		opened := step(t, s, &tern.Toggle{ID: node(c, model.RecurrenceEnds), Open: true}).State
		if !opened.Model.OpenDropdown(model.CardRecurrence, model.RecurrenceEnds).Open || opened.Model.RecurrenceForm.Field != model.RecurrenceEnds {
			t.Fatal("the pointer's open did not open the dropdown on its field")
		}
		closed := step(t, opened, &tern.Toggle{ID: node(c, model.RecurrenceEnds), Open: false}).State
		if closed.Model.OpenDropdown(model.CardRecurrence, model.RecurrenceEnds).Open {
			t.Fatal("the pointer's close left the dropdown open")
		}
		if !reflect.DeepEqual(step(t, s, &tern.Toggle{ID: "main.columns", Open: true}).State.Model, s.Model) {
			t.Fatal("a toggle on another node changed the model")
		}
	})
	t.Run("a key that closes the pointer's dropdown closes it in Tern ahead of the focus", func(t *testing.T) {
		c := cards["Recurrence"]
		opened := step(t, c.open(t), &tern.Toggle{ID: node(c, model.RecurrenceEnds), Open: true}).State
		out := step(t, opened, key("tab"))
		id := node(c, model.RecurrenceEnds)
		want := []tern.Op{tern.OpSet(id, map[string]any{"open": true}), tern.OpSet(id, map[string]any{"open": nil})}
		if len(out.Ops) < 3 || !reflect.DeepEqual(out.Ops[:2], want) || out.Ops[2][0] != "focus" {
			t.Fatalf("ops %v: want the open prop set and deleted on %s, then the focus", out.Ops, id)
		}
		if len(out.Cmds) != 0 {
			t.Fatalf("cmds %+v went to the gateway; the close is ops only", out.Cmds)
		}
	})
	t.Run("a key that closes the card with the pointer's dropdown names no select", func(t *testing.T) {
		c := cards["Filter"]
		opened := step(t, c.open(t), &tern.Toggle{ID: node(c, model.FilterRelationship), Open: true}).State
		out := step(t, opened, key("ctrl+o"))
		if out.State.Model.FilterForm.Open {
			t.Fatal("ctrl+o left the Filter card open")
		}
		for _, op := range out.Ops {
			if op[0] == "set" {
				t.Fatalf("ops %v: a set on the select of a card that is gone", out.Ops)
			}
		}
	})
	t.Run("the answer to the pointer's open leaves the select as drawn until a key moves the highlight", func(t *testing.T) {
		c := cards["Recurrence"]
		id := node(c, model.RecurrenceEnds)
		props := func(v *tern.View) map[string]any {
			for _, n := range wireNodes(t, *v) {
				if n.ID == id {
					return n.P
				}
			}
			t.Fatalf("no node %s", id)
			return nil
		}
		s := c.open(t)
		before := view.Render(s.Model, now)
		opened := step(t, s, &tern.Toggle{ID: id, Open: true})
		if got, want := props(opened.View), props(&before); !reflect.DeepEqual(got, want) {
			t.Fatalf("the select after the pointer's open is %v, want it as drawn before %v: a change there lost the next click", got, want)
		}
		if moved := step(t, opened.State, key("down")); props(moved.View)["active"] == nil {
			t.Fatalf("after down the select is %v, want the highlight drawn", props(moved.View))
		}
	})
}
