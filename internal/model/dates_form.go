package model

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/kataversion"
)

const (
	ModeDatesForm Mode   = "dates-form"
	DatesSubmit   Action = "dates-submit"
	DatesCancel   Action = "dates-cancel"
	OpenDates     Action = "open-dates"
)

const (
	DatesScheduled Field = "scheduled"
	DatesDeadline  Field = "deadline"
)

var datesTable = fieldTable[DatesFormState]{
	form: func(m *Model) *DatesFormState { return &m.DatesForm },
	fields: []formField[DatesFormState]{
		textField(DatesScheduled, func(f *DatesFormState) *string { return &f.Text.Scheduled }),
		textField(DatesDeadline, func(f *DatesFormState) *string { return &f.Text.Deadline }),
	},
}

var DatesFields = datesTable.specs()

// The metadata keys kata keeps the two dates under.
const (
	ScheduledKey = "scheduled_on"
	DeadlineKey  = "deadline_on"
)

func DatesLabel(field Field) string {
	if field == DatesDeadline {
		return "Deadline"
	}
	return "Scheduled"
}

func datesKey(field Field) string {
	if field == DatesDeadline {
		return DeadlineKey
	}
	return ScheduledKey
}

type DatesPair struct{ Scheduled, Deadline string }

func (p *DatesPair) at(field Field) *string {
	switch field {
	case DatesScheduled:
		return &p.Scheduled
	case DatesDeadline:
		return &p.Deadline
	}
	return nil
}

func (p DatesPair) Of(name Field) string {
	if s := p.at(name); s != nil {
		return *s
	}
	return ""
}

// DatesFormState is the Dates card. Text is what each field holds as typed, Prefill what it was opened with, and Held what kata
// held under the metadata key when it opened ("" for none): the value a save guards on. Prefill differs from Held only for a
// date kata projects without holding it in metadata.
type DatesFormState struct {
	formCard
	UID string
	// Ref names the Issue in the card's head.
	Ref       string
	ProjectID int64
	Text      DatesPair
	Prefill   DatesPair
	Held      DatesPair
}

func (f DatesFormState) Value(name Field) string { return datesTable.value(f, name) }

// DateChange is one date key a save writes: Value is the new day, "" to clear the key, and Was what the key held when the card
// opened, "" for absent.
type DateChange struct {
	Key, Label, Value, Was string
}

// SetDatesCmd describes a save of the Dates card in plain values: every changed key in one patch, all or nothing, written only
// while each key still holds its Was. The Daemon gateway turns it into kata's requests.
type SetDatesCmd struct {
	// Connection is the daemon connection the write was asked on; the Gateway does not send it once another daemon is installed.
	Connection            int
	Workspace, UID, Actor string
	ProjectID             int64
	Changes               []DateChange
}

func (SetDatesCmd) cmd() {}

// DatesResultMsg answers a SetDatesCmd. A refused save writes nothing; a save that failed with its outcome unknown may have
// been written, and Record says so.
type DatesResultMsg struct {
	UID    string
	Err    error
	Record WriteRecord
	// Connection is the connection the write was asked on; an answer from an older one is dropped. NotSent says the Gateway never
	// sent it because the Pane had switched daemons since.
	Connection int
	NotSent    bool
}

func (DatesResultMsg) msg() {}

// DatesConflict is the refusal for a key whose value moved since the card opened. Held is what kata holds under the key now ("" for
// none) and Shown what the card shows for it (Held, or the date kata projects when it holds none). A refused save writes nothing.
type DatesConflict struct {
	Label, Key, Held, Shown string
}

func (e DatesConflict) Error() string {
	return fmt.Sprintf("The Issue changed since the card opened; nothing was written. The %s field now shows the current date.", e.Label)
}

func datePreview(text, today string) string {
	day, err := ParseDateInput(text, today)
	switch {
	case err != nil:
		return ""
	case day == "":
		return "no date"
	}
	// A readable form typed as the card shows it already says its weekday: nothing to repeat beside it.
	if full := DateWithWeekday(day); strings.TrimSpace(text) != full {
		return full
	}
	return ""
}

// zonedDatesFloor is the first kata daemon that stores a date or local time with a named zone for scheduled_on and deadline_on.
const zonedDatesFloor = "v0.24.0"

// dateDay is the day a date field's text stands for, or an error naming the field. A daemon older than kata v0.24 stores no zone,
// so a zoned value is refused here, as it was before kata took one, instead of by that daemon's own words about scheduled_on.
func (m Model) dateDay(label, text string) (string, error) {
	day, err := ParseDateInput(text, m.Calendar.Date)
	if err != nil {
		return "", fmt.Errorf("%s %s", label, err.Error())
	}
	if _, zone := splitDateZone(day); zone != "" {
		if DaemonOlderThan(m.Daemon.Version, zonedDatesFloor) {
			return "", fmt.Errorf("%s must not name a zone: a zoned date needs kata v0.24 or later, and this daemon is %s.", label, kataversion.Semver(m.Daemon.Version))
		}
	}
	return day, nil
}

// dateSuffix is the muted text beside a date field: the weekday when the text already is a date ("Mon", with the time of a
// timed value), the day and weekday when the text resolves from today or +3d ("2026-11-21 Sat"), and nothing for blank text,
// for text that is not a date (saving refuses it) and for a UTC instant, which has no weekday that holds in every zone.
func dateSuffix(text, today string) string {
	day, err := ParseDateInput(text, today)
	if err != nil || day == "" || strings.HasSuffix(day, "Z") {
		return ""
	}
	full := DateWithWeekday(day)
	switch strings.TrimSpace(text) {
	case day:
		return full[len(dayLayout)+1:]
	case full:
		return ""
	}
	return full
}

// dateField is what a date field holds for a stored value: a zoned value in its readable form ("2026-12-10 Thu 09:00
// America/New_York"), every other value as stored.
func dateField(stored string) string {
	if _, zone := splitDateZone(stored); zone != "" {
		if readable := DateWithWeekday(stored); readable != "" {
			return readable
		}
	}
	return stored
}

// DatesPreview is the muted text beside a field, as dateSuffix reads the field's text. A prefilled value kata holds in a form
// this card does not read shows its weekday.
func (m Model) DatesPreview(name Field) string {
	f := m.DatesForm
	text := f.Text.Of(name)
	if suffix := dateSuffix(text, m.Calendar.Date); suffix != "" || text != f.Prefill.Of(name) || text == "" {
		return suffix
	}
	if _, _, readable, err := readableDate(text); readable && err == nil {
		return ""
	}
	if full := DateWithWeekday(text[:min(len(text), len(dayLayout))]); full != "" {
		return full[len(dayLayout)+1:]
	}
	return ""
}

func openDates(m Model) Model {
	if m.Stale || m.DatesForm.Saving {
		return m
	}
	issue := m.fieldIssue()
	if issue == nil {
		return m
	}
	f := DatesFormState{Open: true, Field: DatesScheduled, UID: issue.UID, Ref: m.RefName(issue.ProjectName, issue.ShortID), ProjectID: issue.ProjectID}
	for _, field := range []Field{DatesScheduled, DatesDeadline} {
		key := datesKey(field)
		held, _ := issue.Metadata[key].(string)
		projected := ""
		if field == DatesScheduled && issue.ScheduledOnDate != nil {
			projected = *issue.ScheduledOnDate
		} else if field == DatesDeadline && issue.DeadlineOnDate != nil {
			projected = *issue.DeadlineOnDate
		}
		*f.Held.at(field) = held
		prefill := held
		if prefill == "" {
			prefill = projected
		}
		prefill = dateField(prefill)
		*f.Prefill.at(field), *f.Text.at(field) = prefill, prefill
	}
	m.DatesForm = f
	return m
}

// datesChanges reads the card into the keys a save writes; an unchanged field writes nothing, so a date kata holds with a time
// stays as it is. An input that is not a date is refused with an error naming its field.
func (m Model) datesChanges(f DatesFormState) ([]DateChange, error) {
	today := m.Calendar.Date
	var changes []DateChange
	for _, spec := range DatesFields {
		name := spec.Name
		text, prefill := f.Text.Of(name), f.Prefill.Of(name)
		if text == prefill {
			continue
		}
		day, err := m.dateDay(DatesLabel(name), text)
		if err != nil {
			return nil, err
		}
		// The prefill may be a zoned value in its readable form: compare what each would store.
		if stored, err := ParseDateInput(prefill, today); (err == nil && day == stored) || (day == "" && prefill == "") {
			continue
		}
		changes = append(changes, DateChange{Key: datesKey(name), Label: DatesLabel(name), Value: day, Was: f.Held.Of(name)})
	}
	return changes, nil
}

func submitDates(m Model) (Model, []Cmd) {
	f := &m.DatesForm
	if f.refuseSubmit(m, "save", "the dates") {
		return m, nil
	}
	changes, err := m.datesChanges(*f)
	if err != nil {
		f.Err = err
		return m, nil
	}
	if len(changes) == 0 {
		m.DatesForm = DatesFormState{}
		return m, nil
	}
	f.Saving, f.Err = true, nil
	return m, []Cmd{SetDatesCmd{Connection: m.Connection, Workspace: m.Workspace, UID: f.UID, ProjectID: f.ProjectID, Actor: m.Actor, Changes: changes}}
}

// updateDates applies the answer to a save. A failure keeps the card open with kata's reason, and a refusal for a changed date
// refills that field with the current value. A refused save writes nothing, and a save whose outcome is unknown is left to the
// live updates, so neither reads the Issue again here.
func updateDates(m Model, msg DatesResultMsg) (Model, []Cmd) {
	f := &m.DatesForm
	if !f.Open || f.UID != msg.UID {
		return m, nil
	}
	f.Saving = false
	if msg.Err != nil {
		f.Err = msg.Err
		var conflict DatesConflict
		if errors.As(msg.Err, &conflict) {
			for _, spec := range DatesFields {
				if datesKey(spec.Name) == conflict.Key {
					*f.Held.at(spec.Name), *f.Prefill.at(spec.Name), *f.Text.at(spec.Name) = conflict.Held, dateField(conflict.Shown), dateField(conflict.Shown)
				}
			}
		}
		return m, nil
	}
	m.DatesForm = DatesFormState{}
	return snapshotChanged(m.issueWritten(msg.UID))
}
