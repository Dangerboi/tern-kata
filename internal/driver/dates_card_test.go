package driver_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
)

func withDates(uid, scheduled, deadline string) model.Issue {
	issue := boardCard(uid, "ready-for-agent")
	issue.ProjectID = 7
	issue.Metadata = map[string]any{}
	if scheduled != "" {
		issue.ScheduledOnDate, issue.Metadata["scheduled_on"] = &scheduled, scheduled
	}
	if deadline != "" {
		issue.DeadlineOnDate, issue.Metadata["deadline_on"] = &deadline, deadline
	}
	return issue
}

// datesField is the text of the Dates card's field labelled label.
func datesField(t *testing.T, s driver.State, label string) string {
	t.Helper()
	text, _ := nodeText(t, s, fieldLabeled(t, s.Model, label))
	return text
}

// datesPreview is the text the Dates card draws beside its field labelled label: the weekday of a typed date, the day and weekday of a relative one, nothing for blank.
func datesPreview(t *testing.T, s driver.State, label string) string {
	t.Helper()
	return textAfterField(t, s.Model, label)
}

// emptied clears the focused field of the open card.
func emptied(t *testing.T, s driver.State) driver.State {
	t.Helper()
	return step(t, s, key("ctrl+u")).State
}

func TestDOpensTheDatesCardPrefilledInEveryModeAndEscClosesItUnchanged(t *testing.T) {
	issue := withDates("a", "2026-10-12", "2026-11-02T17:30:00")
	list := projectPane(t, 160, issue)
	board := boardPane(t, issue)
	lane := step(t, board, key("enter")).State
	detail := step(t, list, key("enter")).State
	for name, s := range map[string]driver.State{"list": list, "Board": board, "Lane view": lane, "detail": detail} {
		t.Run(name, func(t *testing.T) {
			open := step(t, s, key("d"))
			m := open.State.Model
			if m.CurrentMode() != model.ModeDatesForm || m.TopCard() != model.CardDates || len(open.Cmds) != 0 {
				t.Fatalf("mode %s card %v cmds %v", m.CurrentMode(), m.TopCard(), open.Cmds)
			}
			if got := datesField(t, open.State, "Scheduled"); got != "2026-10-12" {
				t.Errorf("Scheduled = %q", got)
			}
			if got := datesField(t, open.State, "Deadline"); got != "2026-11-02T17:30:00" {
				t.Errorf("Deadline = %q, want the value as kata holds it", got)
			}
			if !strings.HasPrefix(open.State.Focus, layerTitled(t, open.State.Model, "Dates "+m.DatesForm.Ref)) {
				t.Errorf("text focus %q is not on the Dates card", open.State.Focus)
			}
			typedIn := typed(t, open.State, "x")
			closed := step(t, typedIn, key("escape"))
			if closed.State.Model.TopCard() != model.NoCard || len(closed.Cmds) != 0 || !reflect.DeepEqual(closed.State.Model.Issues, s.Model.Issues) {
				t.Fatalf("esc: card %v cmds %v", closed.State.Model.TopCard(), closed.Cmds)
			}
		})
	}
}

func TestDatesCardResolvesEachFormAgainstThePaneCalendarAndPreviewsIt(t *testing.T) {
	for _, tt := range []struct{ input, want string }{
		{"2026-10-24", "Sat"},
		{"today", "2026-10-08 Thu"},
		{"tomorrow", "2026-10-09 Fri"},
		{"+3d", "2026-10-11 Sun"},
		{"+2w", "2026-10-22 Thu"},
		{"+30d", "2026-11-07 Sat"},
		{"2026-10-24T09:00", "Sat 09:00"},
		{"2026-10-24T09:00:30", "Sat 09:00:30"},
		{"2026-10-24T09:00:30Z", ""},
		{"", ""},
	} {
		s := emptied(t, step(t, projectPane(t, 160, withDates("a", "2026-10-12", "")), key("d")).State)
		s = typed(t, s, tt.input)
		if got := datesPreview(t, s, "Scheduled"); got != tt.want {
			t.Errorf("%q previews %q, want %q", tt.input, got, tt.want)
		}
	}
	s := typed(t, emptied(t, step(t, projectPane(t, 160, withDates("a", "", "")), key("d")).State), "someday")
	if got := datesPreview(t, s, "Scheduled"); got != "" {
		t.Errorf("invalid input previews %q", got)
	}
}

func TestDatesCardSavesOnlyChangedKeysInOneCommand(t *testing.T) {
	issue := withDates("a", "2026-10-12", "2026-11-02T17:30:00")
	s := step(t, projectPane(t, 160, issue), key("d")).State
	s = typed(t, emptied(t, s), "+1w")
	out := step(t, s, key("enter"))
	want := model.SetDatesCmd{Workspace: "/repo", UID: "a", ProjectID: 7, Changes: []model.DateChange{
		{Key: "scheduled_on", Label: "Scheduled", Value: "2026-10-15", Was: "2026-10-12"}}}
	if len(out.Cmds) != 1 || !reflect.DeepEqual(out.Cmds[0], want) {
		t.Fatalf("cmds %+v, want one %+v (the Deadline's time of day is left alone)", out.Cmds, want)
	}
	if !out.State.Model.DatesForm.Saving {
		t.Error("the card is not saving")
	}

	done := step(t, out.State, model.DatesResultMsg{UID: "a"})
	if done.State.Model.TopCard() != model.NoCard {
		t.Errorf("card %v still open after the write", done.State.Model.TopCard())
	}
	if _, ok := snapshotFor(done.Cmds); !ok {
		t.Errorf("no fresh snapshot asked for after the write: %v", done.Cmds)
	}
}

func TestDatesCardSetsAndClearsBothAndGuardsOnWhatItOpenedWith(t *testing.T) {
	s := step(t, projectPane(t, 160, withDates("a", "", "2026-10-30")), key("d")).State
	s = typed(t, s, "today")
	s = step(t, s, key("tab")).State
	s = emptied(t, s)
	out := step(t, s, key("enter"))
	want := []model.DateChange{
		{Key: "scheduled_on", Label: "Scheduled", Value: "2026-10-08"},
		{Key: "deadline_on", Label: "Deadline", Value: "", Was: "2026-10-30"},
	}
	if len(out.Cmds) != 1 || !reflect.DeepEqual(out.Cmds[0].(model.SetDatesCmd).Changes, want) {
		t.Fatalf("cmds %+v, want changes %+v", out.Cmds, want)
	}
}

func TestDatesCardRefusesInvalidInputNamingTheField(t *testing.T) {
	s := step(t, projectPane(t, 160, withDates("a", "2026-10-12", "2026-10-30")), key("d")).State
	s = step(t, s, key("tab")).State
	s = typed(t, emptied(t, s), "next week")
	out := step(t, s, key("enter"))
	f := out.State.Model.DatesForm
	if len(out.Cmds) != 0 || !f.Open || f.Err == nil || !strings.HasPrefix(f.Err.Error(), "Deadline must be ") || f.Saving {
		t.Fatalf("cmds %v open %v err %v", out.Cmds, f.Open, f.Err)
	}
	// The refusal is drawn, and the next edit takes it away.
	if text, ok := errorOnCard(t, out.State.Model); !ok || !strings.HasPrefix(text, "Deadline") {
		t.Errorf("drawn error %q %v", text, ok)
	}
	if step(t, out.State, key("x")).State.Model.DatesForm.Err != nil {
		t.Error("an edit left the refusal")
	}
	for _, bad := range []string{"2026-13-01", "2026-02-30", "+d", "+3", "-1d", "26-10-12"} {
		s := step(t, projectPane(t, 160, withDates("a", "", "")), key("d")).State
		out := step(t, typed(t, s, bad), key("enter"))
		if f := out.State.Model.DatesForm; len(out.Cmds) != 0 || f.Err == nil || !strings.HasPrefix(f.Err.Error(), "Scheduled must be ") {
			t.Errorf("%q: cmds %v err %v", bad, out.Cmds, f.Err)
		}
	}
}

func TestDatesCardSavingNothingChangedSendsNothing(t *testing.T) {
	s := step(t, projectPane(t, 160, withDates("a", "2026-10-12", "2026-11-02T17:30:00")), key("d")).State
	out := step(t, s, key("enter"))
	if len(out.Cmds) != 0 || out.State.Model.TopCard() != model.NoCard {
		t.Fatalf("cmds %v card %v", out.Cmds, out.State.Model.TopCard())
	}
}

func TestDatesCardReportsAChangedKeyAndKeepsTheCardOpen(t *testing.T) {
	s := step(t, projectPane(t, 160, withDates("a", "2026-10-12", "2026-10-30")), key("d")).State
	s = typed(t, emptied(t, s), "+1d")
	s = step(t, s, key("tab")).State
	s = typed(t, emptied(t, s), "+2d")
	out := step(t, s, key("enter"))
	// The Deadline moved meanwhile: the save wrote nothing, not even the Scheduled change.
	failed := step(t, out.State, model.DatesResultMsg{UID: "a", Err: model.DatesConflict{Label: "Deadline", Key: "deadline_on", Held: "2026-11-09", Shown: "2026-11-09"}})
	f := failed.State.Model.DatesForm
	if !f.Open || f.Saving || f.Err == nil || !strings.Contains(f.Err.Error(), "The Issue changed since the card opened; nothing was written. The Deadline field now shows") {
		t.Fatalf("open %v saving %v err %v", f.Open, f.Saving, f.Err)
	}
	if _, ok := snapshotFor(failed.Cmds); ok {
		t.Errorf("a refusal that wrote nothing read the Issue back: %v", failed.Cmds)
	}
	if got := datesField(t, failed.State, "Deadline"); got != "2026-11-09" {
		t.Errorf("Deadline shows %q, want the current value", got)
	}
	if got := datesField(t, failed.State, "Scheduled"); got != "+1d" {
		t.Errorf("Scheduled shows %q, want the text typed there kept", got)
	}
	// Saving again writes only the Scheduled change: the Deadline field was refilled with what kata holds, so it has none.
	again := step(t, failed.State, key("enter"))
	if len(again.Cmds) != 1 {
		t.Fatalf("second save: %+v", again.Cmds)
	}
	want := []model.DateChange{{Key: "scheduled_on", Label: "Scheduled", Value: "2026-10-09", Was: "2026-10-12"}}
	if got := again.Cmds[0].(model.SetDatesCmd).Changes; !reflect.DeepEqual(got, want) {
		t.Fatalf("second save changes %+v, want %+v", got, want)
	}

	// A failure with nothing written keeps the card open with the reason and asks for nothing.
	plain := step(t, out.State, model.DatesResultMsg{UID: "a", Err: errors.New("kata said no")})
	if f := plain.State.Model.DatesForm; !f.Open || f.Err == nil || f.Err.Error() != "kata said no" || len(plain.Cmds) != 0 {
		t.Fatalf("open %v err %v cmds %v", f.Open, f.Err, plain.Cmds)
	}
}

func TestDatesCardIsRefusedWhileTheDaemonIsDisconnected(t *testing.T) {
	s := projectPane(t, 160, withDates("a", "2026-10-12", ""))
	s.Model.Stale = true
	if got := step(t, s, key("d")).State.Model.TopCard(); got != model.NoCard {
		t.Fatalf("d opened %v while disconnected", got)
	}
	// A card already open refuses the save when the daemon drops.
	s = step(t, projectPane(t, 160, withDates("a", "2026-10-12", "")), key("d")).State
	s = typed(t, s, "1")
	s.Model.Stale = true
	out := step(t, s, key("enter"))
	if f := out.State.Model.DatesForm; len(out.Cmds) != 0 || !f.Open || f.Err == nil || !strings.Contains(f.Err.Error(), "disconnected") {
		t.Fatalf("cmds %v open %v err %v", out.Cmds, f.Open, f.Err)
	}
}

func TestDatesCardSavesATimedValueAsTyped(t *testing.T) {
	s := typed(t, emptied(t, step(t, projectPane(t, 160, withDates("a", "2026-10-12", "")), key("d")).State), "2026-10-24T09:00")
	out := step(t, s, key("enter"))
	if len(out.Cmds) != 1 {
		t.Fatalf("cmds %+v", out.Cmds)
	}
	changes := out.Cmds[0].(model.SetDatesCmd).Changes
	if len(changes) != 1 || changes[0].Value != "2026-10-24T09:00" || changes[0].Was != "2026-10-12" {
		t.Fatalf("changes %+v", changes)
	}
}

func TestDatesCardShowsAZonedDateReadablyAndSavingItUnchangedWritesNothing(t *testing.T) {
	s := step(t, projectPane(t, 160, withDates("a", "2026-12-10T09:00[America/New_York]", "2026-12-12[Asia/Tokyo]")), key("d")).State
	if got := datesField(t, s, "Scheduled"); got != "2026-12-10 Thu 09:00 America/New_York" {
		t.Errorf("Scheduled = %q, want the readable zoned form", got)
	}
	if got := datesField(t, s, "Deadline"); got != "2026-12-12 Sat Asia/Tokyo" {
		t.Errorf("Deadline = %q, want the readable zoned form", got)
	}
	if got := datesPreview(t, s, "Scheduled"); got != "" {
		t.Errorf("the readable form is drawn twice: preview %q", got)
	}
	out := step(t, s, key("enter"))
	if len(out.Cmds) != 0 || out.State.Model.TopCard() != model.NoCard {
		t.Fatalf("saving unchanged sent %v, card %v", out.Cmds, out.State.Model.TopCard())
	}
}

func TestDatesCardSavesATypedZonedDateAsKataStoresIt(t *testing.T) {
	for _, in := range []string{"2026-12-10T09:00[America/New_York]", "2026-12-10 Thu 09:00 America/New_York"} {
		s := typed(t, emptied(t, step(t, projectPane(t, 160, withDates("a", "2026-10-12", "")), key("d")).State), in)
		out := step(t, s, key("enter"))
		if len(out.Cmds) != 1 {
			t.Fatalf("%q: cmds %+v", in, out.Cmds)
		}
		want := []model.DateChange{{Key: "scheduled_on", Label: "Scheduled", Value: "2026-12-10T09:00[America/New_York]", Was: "2026-10-12"}}
		if got := out.Cmds[0].(model.SetDatesCmd).Changes; !reflect.DeepEqual(got, want) {
			t.Errorf("%q: changes %+v, want %+v", in, got, want)
		}
	}
}

func TestDatesCardRefusesAZoneKataRefusesNamingTheField(t *testing.T) {
	for _, tt := range []struct{ field, in, want string }{
		{"Scheduled", "2026-12-10T09:00[Local]", "Scheduled must not use zone Local, which is not portable; name a zone such as America/New_York."},
		{"Deadline", "2026-12-10T09:00Z[America/New_York]", "Deadline must not give a UTC instant (Z) a zone; drop the Z or the zone."},
	} {
		s := step(t, projectPane(t, 160, withDates("a", "2026-10-12", "2026-10-30")), key("d")).State
		if tt.field == "Deadline" {
			s = step(t, s, key("tab")).State
		}
		out := step(t, typed(t, emptied(t, s), tt.in), key("enter"))
		if f := out.State.Model.DatesForm; len(out.Cmds) != 0 || f.Err == nil || f.Err.Error() != tt.want {
			t.Errorf("%q: cmds %v err %v, want %q", tt.in, out.Cmds, f.Err, tt.want)
		}
	}
}

func TestDatesCardKeepsTheWeekdayPreviewOfAPrefilledUTCInstant(t *testing.T) {
	s := step(t, projectPane(t, 160, withDates("a", "2026-10-24T09:00:30Z", "")), key("d")).State
	if got := datesField(t, s, "Scheduled"); got != "2026-10-24T09:00:30Z" {
		t.Fatalf("Scheduled = %q, want the instant as kata holds it", got)
	}
	if got := datesPreview(t, s, "Scheduled"); got != "Sat" {
		t.Errorf("a prefilled UTC instant previews %q, want its weekday", got)
	}
}

func TestDatesCardReadsTheReadableLocalTimeItShowsAndNamesAWeekdayThatDoesNotFit(t *testing.T) {
	s := typed(t, emptied(t, step(t, projectPane(t, 160, withDates("a", "2026-10-12", "")), key("d")).State), "2026-10-24 Sat 09:00")
	if got := datesPreview(t, s, "Scheduled"); got != "" {
		t.Errorf("the readable form is drawn twice: preview %q", got)
	}
	out := step(t, s, key("enter"))
	want := []model.DateChange{{Key: "scheduled_on", Label: "Scheduled", Value: "2026-10-24T09:00", Was: "2026-10-12"}}
	if len(out.Cmds) != 1 || !reflect.DeepEqual(out.Cmds[0].(model.SetDatesCmd).Changes, want) {
		t.Fatalf("cmds %+v, want changes %+v", out.Cmds, want)
	}

	wrong := typed(t, emptied(t, step(t, projectPane(t, 160, withDates("a", "2026-10-12", "")), key("d")).State), "2026-10-24 mon 09:00")
	refused := step(t, wrong, key("enter"))
	const reason = "Scheduled must have a weekday that fits the date: 2026-10-24 is a Sat, not mon."
	if f := refused.State.Model.DatesForm; len(refused.Cmds) != 0 || f.Err == nil || f.Err.Error() != reason {
		t.Errorf("cmds %v err %v, want %q", refused.Cmds, f.Err, reason)
	}
}

func TestDatesCardOnADaemonOlderThanV024RefusesAZonedDateNamingTheField(t *testing.T) {
	s := step(t, projectPane(t, 160, withDates("a", "2026-10-12", "2026-10-30")), key("d")).State
	s.Model.Daemon = model.Daemon{Name: "home", Kind: model.DaemonLocal, Version: "v0.23.0"}
	s = step(t, s, key("tab")).State
	out := step(t, typed(t, emptied(t, s), "2026-12-10T09:00[America/New_York]"), key("enter"))
	const reason = "Deadline must not name a zone: a zoned date needs kata v0.24 or later, and this daemon is v0.23.0."
	if f := out.State.Model.DatesForm; len(out.Cmds) != 0 || f.Err == nil || f.Err.Error() != reason {
		t.Fatalf("cmds %v err %v, want %q", out.Cmds, f.Err, reason)
	}
	// A date with no zone still saves.
	plain := step(t, typed(t, emptied(t, s), "2026-12-10T09:00"), key("enter"))
	if len(plain.Cmds) != 1 {
		t.Errorf("a local time sent %v, want one save", plain.Cmds)
	}
}
