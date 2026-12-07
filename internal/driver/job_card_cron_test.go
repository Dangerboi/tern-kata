package driver_test

import (
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/stencil-hq/tern-sdk/go/tern"
)

func validatedJob(cmds []model.Cmd) (model.ValidateJob, bool) {
	for _, cmd := range cmds {
		if v, ok := cmd.(model.ValidateJob); ok {
			return v, true
		}
	}
	return model.ValidateJob{}, false
}

// The Preset field has no state of its own: picking one writes the Cron expression, and the field shows the preset the expression
// names, or Custom.
func TestAPresetWritesTheCronExpressionAndCustomLeavesItAlone(t *testing.T) {
	s := newJobCard(t)
	if !drawn(t, s, model.JobFieldPreset) {
		t.Fatal("a cron trigger draws no Preset field")
	}
	s = choose(t, s, model.JobFieldPreset, 3) // Weekdays 09:00
	if got := s.Model.JobForm.Cron; got != "0 9 * * 1-5" {
		t.Fatalf("expression %q after picking Weekdays, want 0 9 * * 1-5", got)
	}
	chosen := ""
	for _, c := range s.Model.JobForm.JobChoices(model.JobFieldPreset) {
		if c.Chosen {
			chosen = c.Label
		}
	}
	if chosen != "Weekdays 09:00" {
		t.Errorf("the Preset field shows %q, want Weekdays 09:00", chosen)
	}
	s = set(t, s, model.JobFieldCron, "*/15 * * * *")
	chosen = ""
	for _, c := range s.Model.JobForm.JobChoices(model.JobFieldPreset) {
		if c.Chosen {
			chosen = c.Label
		}
	}
	if chosen != "Custom" {
		t.Errorf("an expression no preset names shows %q, want Custom", chosen)
	}
	s = choose(t, s, model.JobFieldPreset, 0)
	if got := s.Model.JobForm.Cron; got != "*/15 * * * *" {
		t.Errorf("picking Custom changed the expression to %q", got)
	}
}

func v025Card(t *testing.T) driver.State {
	t.Helper()
	s := newJobCard(t)
	s.Model.Daemon = model.Daemon{Kind: model.DaemonLocal, Version: "v0.25.0"}
	return s
}

func TestOnAV025DaemonKataChecksTheDefinitionBeforeItIsSaved(t *testing.T) {
	out := step(t, v025Card(t), key("ctrl+o"))
	check, ok := validatedJob(out.Cmds)
	if !ok || check.Name != "Report" || check.ProjectID != 7 || check.ParentRef != "parent-a" {
		t.Fatalf("saving sent %#v, want kata's check of the definition first", out.Cmds)
	}
	if _, saved := savedJob(out.Cmds); saved || !out.State.Model.JobForm.Saving {
		t.Fatalf("the save went out before kata answered (saving %v)", out.State.Model.JobForm.Saving)
	}
	accepted := step(t, out.State, model.JobValidated{UID: check.UID, Valid: true, Warnings: []string{"the zone is local"}, Collisions: 2})
	save, ok := savedJob(accepted.Cmds)
	if !ok || save.UID != check.UID || save.Name != "Report" {
		t.Fatalf("after kata accepted, sent %#v, want the save", accepted.Cmds)
	}
	created := guarded(save.UID, "Report", "EV9")
	done := step(t, accepted.State, model.JobWritten{ProjectID: 7, UID: save.UID, Op: model.JobCreated, Job: &created}).State
	for _, want := range []string{"Created job", "kata notes: the zone is local.", "collides with 2 other job runs in the next 7 days"} {
		if !strings.Contains(done.Model.Notice, want) {
			t.Errorf("notice %q lacks %q", done.Model.Notice, want)
		}
	}
}

func TestADefinitionKataRefusesStaysInTheCardAndIsNotSaved(t *testing.T) {
	out := step(t, v025Card(t), key("ctrl+o"))
	check, _ := validatedJob(out.Cmds)
	refused := step(t, out.State, model.JobValidated{UID: check.UID, Errors: []string{"trigger: cron expression has 6 fields", "document: second"}})
	if _, saved := savedJob(refused.Cmds); saved {
		t.Fatalf("a refused definition was saved: %#v", refused.Cmds)
	}
	form := refused.State.Model.JobForm
	if !form.Open || form.Saving || form.Err == nil || form.Err.Error() != "trigger: cron expression has 6 fields" {
		t.Fatalf("form after kata's refusal %+v, want the card open with kata's first error", form)
	}
}

func TestADaemonBeforeV025SavesWithoutAskingKataToCheck(t *testing.T) {
	s := newJobCard(t)
	s.Model.Daemon = model.Daemon{Kind: model.DaemonLocal, Version: "v0.24.0"}
	out := step(t, s, key("ctrl+o"))
	if _, ok := validatedJob(out.Cmds); ok {
		t.Fatal("a v0.24 daemon was asked to validate")
	}
	if _, ok := savedJob(out.Cmds); !ok {
		t.Fatalf("saving sent %#v", out.Cmds)
	}
}

func TestAJobChangedUnderTheCardOnAV025DaemonGoesOnToTheSaveAndShowsTheConflict(t *testing.T) {
	s := step(t, jobsPane(t, 160, guarded("J1", "Weekly", "EV1")), key("e")).State
	s.Model.Daemon = model.Daemon{Kind: model.DaemonLocal, Version: "v0.25.0"}
	s = set(t, s, model.JobFieldName, "My draft")
	out := step(t, s, key("ctrl+o"))
	check, ok := validatedJob(out.Cmds)
	if !ok {
		t.Fatalf("saving sent %#v, want kata's check", out.Cmds)
	}
	// Kata's only complaint is the revision conflict: the save goes on, and its own answer shows the newer job.
	next := step(t, out.State, model.JobValidated{UID: check.UID, Conflict: true})
	if _, saved := savedJob(next.Cmds); !saved || next.State.Model.JobForm.Err != nil {
		t.Fatalf("after a revision conflict sent %#v (error %v), want the save", next.Cmds, next.State.Model.JobForm.Err)
	}
	newer := guarded("J1", "Their name", "EV2")
	m := step(t, next.State, model.JobWritten{ProjectID: 7, UID: "J1", Changed: &newer}).State.Model
	if m.CurrentMode() != model.ModeJobConflict || m.JobForm.Conflict == nil {
		t.Fatalf("mode %s conflict %v, want the conflict card", m.CurrentMode(), m.JobForm.Conflict)
	}
	// Another complaint beside the conflict still blocks the save.
	blocked := step(t, out.State, model.JobValidated{UID: check.UID, Conflict: true, Errors: []string{"document: bad"}})
	if _, saved := savedJob(blocked.Cmds); saved || blocked.State.Model.JobForm.Err == nil {
		t.Fatalf("a refusal beside a conflict still saved: %#v", blocked.Cmds)
	}
}

func presetLabel(f model.JobFormState) string {
	for _, c := range f.JobChoices(model.JobFieldPreset) {
		if c.Chosen {
			return c.Label
		}
	}
	return ""
}

func TestSteppingThePresetWithTheKeyboardWrapsThroughTheNamedPresets(t *testing.T) {
	s := newJobCard(t)
	s = choose(t, s, model.JobFieldPreset, 5) // Fridays
	s = step(t, s, &tern.Focus{ID: fieldLabeled(t, s.Model, model.JobPrompt(model.JobFieldPreset))}).State
	s = step(t, s, key("right")).State
	if got := presetLabel(s.Model.JobForm); got != "Hourly" {
		t.Fatalf("right from Fridays shows %q, want Hourly (Custom skipped)", got)
	}
	s = step(t, s, key("left")).State
	if got := presetLabel(s.Model.JobForm); got != "Fridays 17:00" {
		t.Fatalf("left from Hourly shows %q, want Fridays 17:00", got)
	}
}

func TestThePresetIsHiddenForTriggersThatAreNotCron(t *testing.T) {
	s := choose(t, newJobCard(t), model.JobFieldKind, 1) // an adapter kind, which also offers once and manual
	n := len(s.Model.JobForm.JobChoices(model.JobFieldTrigger))
	for i := range n {
		s = choose(t, s, model.JobFieldTrigger, i)
		cron := s.Model.JobForm.InTrigger(model.JobFieldCron)
		if got := drawn(t, s, model.JobFieldPreset); got != cron {
			t.Errorf("trigger choice %d: Preset drawn %v, cron fields drawn %v", i, got, cron)
		}
	}
}
