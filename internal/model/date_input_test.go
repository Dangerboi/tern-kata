package model_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestParseDateInput(t *testing.T) {
	const today = "2026-10-08"
	for _, tt := range []struct{ in, today, want string }{
		{"", today, ""},
		{"  ", today, ""},
		{"2026-10-24", "", "2026-10-24"},
		{"Today", today, "2026-10-08"},
		{"tomorrow", today, "2026-10-09"},
		{"+0d", today, "2026-10-08"},
		{"+3d", today, "2026-10-11"},
		{"+2W", today, "2026-10-22"},
		{"+30d", "2026-12-20", "2027-01-19"},
		{" 2024-02-29 ", today, "2024-02-29"},
		{"2026-10-24T09:00", "", "2026-10-24T09:00"},
		{" 2026-10-24T09:00:30 ", today, "2026-10-24T09:00:30"},
		{"2026-10-24T09:00:30Z", "", "2026-10-24T09:00:30Z"},
		{"2026-12-10T09:00[America/New_York]", "", "2026-12-10T09:00[America/New_York]"},
		{" 2026-12-10[Asia/Tokyo] ", today, "2026-12-10[Asia/Tokyo]"},
		{"2026-12-10 Thu 09:00 America/New_York", "", "2026-12-10T09:00[America/New_York]"},
		{"2026-12-10 09:00:30 Asia/Tokyo", "", "2026-12-10T09:00:30[Asia/Tokyo]"},
		{"2026-12-10 Thu Asia/Tokyo", "", "2026-12-10[Asia/Tokyo]"},
		{"2026-12-10 Asia/Tokyo", "", "2026-12-10[Asia/Tokyo]"},
		{"2026-10-24 Sat 09:00", "", "2026-10-24T09:00"},
		{"2026-10-24 sat 09:00:30", "", "2026-10-24T09:00:30"},
		{"2026-10-24 SATURDAY 09:00", "", "2026-10-24T09:00"},
		{"2026-10-24 09:00", "", "2026-10-24T09:00"},
		{"2026-10-24 Sat", "", "2026-10-24"},
		{"2026-12-10 thu 09:00 America/New_York", "", "2026-12-10T09:00[America/New_York]"},
	} {
		if got, err := model.ParseDateInput(tt.in, tt.today); err != nil || got != tt.want {
			t.Errorf("%q = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}
	for _, in := range []string{"2026-02-30", "2026-1-5", "26-10-12", "+d", "+3", "-1d", "+1m", "next week", "2026-10-24T25:00", "2026-10-24T09:00Z", "2026-10-24T09:00:30z", "2026-10-24t09:00", "2026-10-24T09:00:30+02:00", "2026-02-30T09:00", "2026-10-24T", "2026-12-10T09:00[Local]", "2026-12-10[Local]", "2026-12-10T09:00Z[America/New_York]", "2026-12-10[Mars/Base]", "2026-12-10T25:00[Asia/Tokyo]", "soon[Asia/Tokyo]", "[Asia/Tokyo]", "2026-12-10 Thu 25:00 Asia/Tokyo", "2026-12-10 Thu 09:00 Local", "2026-12-10 Thu 09:00 Mars/Base"} {
		if got, err := model.ParseDateInput(in, today); err == nil {
			t.Errorf("%q read as %q, want an error", in, got)
		}
	}
	if _, err := model.ParseDateInput("today", ""); err == nil {
		t.Error("today with no Pane date was read")
	}
}

func TestDateWithWeekdayShowsTheTimeOfATimedValue(t *testing.T) {
	for in, want := range map[string]string{
		"2026-10-24":                         "2026-10-24 Sat",
		"2026-10-24T09:00":                   "2026-10-24 Sat 09:00",
		"2026-10-24T09:00:30":                "2026-10-24 Sat 09:00:30",
		"2026-10-24T09:00:30Z":               "2026-10-24T09:00:30Z",
		"2026-12-10T09:00[America/New_York]": "2026-12-10 Thu 09:00 America/New_York",
		"2026-12-10[Asia/Tokyo]":             "2026-12-10 Thu Asia/Tokyo",
		"2026-12-10T09:00Z[Asia/Tokyo]":      "",
		"2026-12-10[Local]":                  "",
		"soon":                               "",
		"":                                   "",
	} {
		if got := model.DateWithWeekday(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

func TestParseDateInputRefusalNamesTheFormsToType(t *testing.T) {
	_, err := model.ParseDateInput("someday", "2026-10-08")
	if err == nil || err.Error() != "must be a date like 2026-11-20, today, tomorrow or +3d." {
		t.Errorf("error = %v", err)
	}
}

// ParseDateInput's refusals are predicates: the card puts the field's name before them.
func TestZonedDateRefusalsAreWordedAsPredicates(t *testing.T) {
	for in, want := range map[string]string{
		"2026-12-10T09:00[Local]":             "must not use zone Local, which is not portable; name a zone such as America/New_York.",
		"2026-12-10T09:00Z[America/New_York]": "must not give a UTC instant (Z) a zone; drop the Z or the zone.",
		"2026-12-10[Mars/Base]":               "must name a zone that loads, such as America/New_York; Mars/Base is not one.",
		"2026-12-10 Thu 09:00 Local":          "must not use zone Local, which is not portable; name a zone such as America/New_York.",
		"soon[Asia/Tokyo]":                    "must be a date like 2026-11-20 or a local time like 2026-11-20T09:00 before the [zone].",
		"2026-10-24 Mon 09:00":                "must have a weekday that fits the date: 2026-10-24 is a Sat, not Mon.",
		"2026-10-24 tuesday":                  "must have a weekday that fits the date: 2026-10-24 is a Sat, not tuesday.",
		"2026-10-24 Sat 09:00 Mars/Base":      "must name a zone that loads, such as America/New_York; Mars/Base is not one.",
		"2026-10-24 Sat tomorrow":             "must name a zone that loads, such as America/New_York; tomorrow is not one.",
	} {
		if _, err := model.ParseDateInput(in, ""); err == nil || err.Error() != want {
			t.Errorf("%q: error %v, want %q", in, err, want)
		}
	}
}
