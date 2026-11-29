package model

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DateInputHint names the forms to type into a date field, in a phrase that follows "must be" in an error and "Date like" in a hint.
// Timed and UTC forms are accepted without being named; docs/guide/dates.md lists them.
const DateInputHint = "a date like 2026-11-20, today, tomorrow or +3d"

var relativeDate = regexp.MustCompile(`^\+(\d{1,4})([dw])$`)

// ParseDateInput reads a typed date against today, the Pane calendar's date, with the forms kata stores for scheduled_on and
// deadline_on: YYYY-MM-DD, a local YYYY-MM-DDTHH:MM or YYYY-MM-DDTHH:MM:SS, a UTC YYYY-MM-DDTHH:MM:SSZ, and, resolved here to
// YYYY-MM-DD, today, tomorrow, +Nd (N days on) or +Nw (N weeks on). A timed value is returned as typed, since that is what kata
// stores. Blank input gives "" and no error, which callers read as no date. Anything else is an error that does not name a
// field; the caller adds the name. A relative form with no today known (the Pane calendar has no date yet) is
// refused, since it has nothing to count from.
func ParseDateInput(input, today string) (string, error) {
	typed := strings.TrimSpace(input)
	text := strings.ToLower(typed)
	if text == "" {
		return "", nil
	}
	if day, err := time.Parse(dayLayout, text); err == nil {
		return day.Format(dayLayout), nil
	}
	if timedDate(typed) {
		return typed, nil
	}
	if wall, zone := splitDateZone(typed); zone != "" {
		if err := zonedDate(wall, zone); err != nil {
			return "", err
		}
		return typed, nil
	}
	var days int
	switch match := relativeDate.FindStringSubmatch(text); {
	case text == "today":
	case text == "tomorrow":
		days = 1
	case match != nil:
		days, _ = strconv.Atoi(match[1])
		if match[2] == "w" {
			days *= 7
		}
	default:
		return "", errors.New("must be " + DateInputHint + ".")
	}
	base, err := time.Parse(dayLayout, today)
	if err != nil {
		return "", errors.New("cannot count from today yet; the Pane does not know the date. Give " + dayLayout + ".")
	}
	return base.AddDate(0, 0, days).Format(dayLayout), nil
}

// splitDateZone separates a trailing named zone, as in 2026-12-10T09:00[America/New_York], the way kata does.
func splitDateZone(value string) (wall, zone string) {
	if strings.HasSuffix(value, "]") {
		if i := strings.LastIndexByte(value, '['); i >= 0 && i < len(value)-2 {
			return value[:i], value[i+1 : len(value)-1]
		}
	}
	return value, ""
}

// zonedDate checks a date or local time with its zone against kata's rules: a named zone that loads, not Local, and no Z.
func zonedDate(wall, zone string) error {
	switch {
	case zone == "Local":
		return errors.New("zone Local is not portable; name a zone such as America/New_York.")
	case strings.HasSuffix(wall, "Z"):
		return errors.New("a UTC instant with Z cannot have a zone; drop the Z or the zone.")
	}
	if _, err := time.LoadLocation(zone); err != nil {
		return errors.New("zone " + zone + " is not a zone name that loads; use a name like America/New_York.")
	}
	if _, err := time.Parse(dayLayout, wall); err != nil && !timedDate(wall) {
		return errors.New("must be a date like 2026-11-20 or a local time like 2026-11-20T09:00 before the [zone].")
	}
	return nil
}

func timedDate(text string) bool {
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05"} {
		if _, err := time.Parse(layout, text); err == nil {
			return true
		}
	}
	if strings.HasSuffix(text, "Z") {
		_, err := time.Parse(time.RFC3339, text)
		return err == nil
	}
	return false
}

// DateWithWeekday is a parsed date with its weekday, "2026-10-24 Sat". A local time keeps its clock time ("2026-10-24 Sat
// 09:00"); a UTC instant is shown as typed, since its calendar day depends on the zone it is read in. A text that is not a
// date gives "".
func DateWithWeekday(value string) string {
	if wall, zone := splitDateZone(value); zone != "" {
		if zonedDate(wall, zone) != nil {
			return ""
		}
		return DateWithWeekday(wall) + " " + zone
	}
	if strings.HasSuffix(value, "Z") {
		if timedDate(value) {
			return value
		}
		return ""
	}
	if len(value) < len(dayLayout) {
		return ""
	}
	t, err := time.Parse(dayLayout, value[:len(dayLayout)])
	if err != nil {
		return ""
	}
	out := value[:len(dayLayout)] + " " + t.Format("Mon")
	if clock := value[len(dayLayout):]; strings.HasPrefix(clock, "T") {
		out += " " + clock[1:]
	}
	return out
}
