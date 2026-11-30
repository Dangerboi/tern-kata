package cronjob_test

import (
	"cmp"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestStepAcceptsOnlyPositiveIntervalsKataHolds(t *testing.T) {
	cases := []struct {
		name    string
		seconds int64
		want    time.Duration
		ok      bool
	}{
		{"zero", 0, 0, false},
		{"negative", -1, 0, false},
		{"one second", 1, time.Second, true},
		{"the largest accepted", cronjob.MaxIntervalSeconds, time.Duration(cronjob.MaxIntervalSeconds) * time.Second, true},
		{"one past it", cronjob.MaxIntervalSeconds + 1, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := cronjob.Step(tc.seconds)
			if got != tc.want || ok != tc.ok {
				t.Errorf("Step(%d) = %v, %v; want %v, %v", tc.seconds, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestIntervalRefusesAStepKataDoesNotAccept(t *testing.T) {
	for _, seconds := range []int64{0, -5, cronjob.MaxIntervalSeconds + 1} {
		if _, err := cronjob.Interval(seconds, time.Time{}); err == nil {
			t.Errorf("Interval(%d) accepted", seconds)
		}
	}
	if _, err := cronjob.Interval(cronjob.MaxIntervalSeconds, time.Time{}); err != nil {
		t.Errorf("the largest interval refused: %v", err)
	}
}

func TestZoneIsTheDirectiveThenTheTimezoneThenUTC(t *testing.T) {
	cases := []struct {
		name, expression, timezone string
		zone, bare                 string
	}{
		{"a directive naming another zone wins over the timezone", "CRON_TZ=Asia/Tokyo 0 7 * * *", "Europe/Berlin", "Asia/Tokyo", "0 7 * * *"},
		{"a TZ directive naming another zone wins too", "TZ=America/New_York 0 7 * * *", "Europe/Berlin", "America/New_York", "0 7 * * *"},
		{"a directive that agrees with the timezone", "CRON_TZ=Europe/Berlin 0 7 * * *", "Europe/Berlin", "Europe/Berlin", "0 7 * * *"},
		{"embedded directive with no timezone", "CRON_TZ=Asia/Tokyo @daily", "", "Asia/Tokyo", "@daily"},
		{"surrounding space is dropped", "  CRON_TZ=Asia/Tokyo   0 7 * * *  ", "", "Asia/Tokyo", "0 7 * * *"},
		{"the timezone when there is no directive", "0 9 * * *", "Europe/Berlin", "Europe/Berlin", "0 9 * * *"},
		{"UTC by default", "0 9 * * *", "", "UTC", "0 9 * * *"},
		{"UTC by default for a descriptor", " @hourly ", "", "UTC", "@hourly"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			zone, bare := cronjob.Zone(tc.expression, tc.timezone)
			if zone != tc.zone || bare != tc.bare {
				t.Errorf("Zone(%q, %q) = %q, %q; want %q, %q", tc.expression, tc.timezone, zone, bare, tc.zone, tc.bare)
			}
		})
	}
}

func TestAQuotedDirectiveZoneIsTheZoneAndNoConflict(t *testing.T) {
	for _, expression := range []string{`CRON_TZ="UTC" 0 9 * * *`, `TZ='UTC' 0 9 * * *`} {
		if zone, bare := cronjob.Zone(expression, "UTC"); zone != "UTC" || bare != "0 9 * * *" {
			t.Errorf("Zone(%q) = %q, %q", expression, zone, bare)
		}
		if zone, _ := cronjob.Zone(expression, ""); zone != "UTC" {
			t.Errorf("Zone(%q, \"\") = %q, want UTC", expression, zone)
		}
		if _, err := cronjob.Cron(expression, "UTC", time.Time{}); err != nil {
			t.Errorf("Cron(%q, UTC) = %v, want no conflict", expression, err)
		}
	}
}

func TestCronReadsTheZoneTheDirectiveOrTheTimezoneNames(t *testing.T) {
	cases := []struct {
		name, expression, timezone string
		after, want                string
	}{
		{"a directive that agrees with the timezone", "CRON_TZ=Asia/Tokyo 0 7 * * *", "Asia/Tokyo", "2026-10-08T00:00:00Z", "2026-10-08T22:00:00Z"},
		{"a directive with no timezone", "CRON_TZ=Asia/Tokyo 0 7 * * *", "", "2026-10-08T00:00:00Z", "2026-10-08T22:00:00Z"},
		{"the timezone is used without a directive", "0 7 * * *", "Asia/Tokyo", "2026-10-08T00:00:00Z", "2026-10-08T22:00:00Z"},
		{"UTC is the default", "0 7 * * *", "", "2026-10-08T00:00:00Z", "2026-10-08T07:00:00Z"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := cronjob.Cron(tc.expression, tc.timezone, time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			if got := s.Next(at(t, tc.after)); !got.Equal(at(t, tc.want)) {
				t.Errorf("next after %s = %s, want %s", tc.after, got, tc.want)
			}
		})
	}
}

// kata's adapterCronSchedule applies the trigger's timezone only when the expression has no directive of its own.
func TestCronRunsADirectiveNamingAnotherZoneThanTheTimezoneInTheDirectivesZone(t *testing.T) {
	for _, expression := range []string{"CRON_TZ=Asia/Tokyo 0 7 * * *", "TZ=Asia/Tokyo 0 7 * * *"} {
		s, err := cronjob.Cron(expression, "Europe/Berlin", time.Time{})
		if err != nil {
			t.Fatalf("Cron(%q) = %v, want the directive's zone to win", expression, err)
		}
		if got, want := s.Next(at(t, "2026-10-08T00:00:00Z")), at(t, "2026-10-08T22:00:00Z"); !got.Equal(want) {
			t.Errorf("Cron(%q) next = %s, want %s", expression, got, want)
		}
	}
}

func TestANativeJobsDirectiveNamingAnotherZoneThanItsTimezoneIsRefused(t *testing.T) {
	for _, expression := range []string{"CRON_TZ=Asia/Tokyo 0 7 * * *", "TZ=Asia/Tokyo 0 7 * * *"} {
		err := cronjob.NativeZoneConflict(expression, "Europe/Berlin")
		if err == nil {
			t.Fatalf("NativeZoneConflict(%q) accepted", expression)
		}
		if want := "its cron expression names zone Asia/Tokyo but the trigger's timezone is Europe/Berlin"; err.Error() != want {
			t.Errorf("error = %q, want %q", err, want)
		}
	}
}

func TestCronRefusesWhatKataDoesNot(t *testing.T) {
	for _, expression := range []string{"every tuesday", "0 0 9 * * *", "", "0 9 * *"} {
		if _, err := cronjob.Cron(expression, "", time.Time{}); err == nil {
			t.Errorf("%q parsed", expression)
		}
	}
	if _, err := cronjob.Cron("0 9 * * *", "Mars/Olympus", time.Time{}); err == nil {
		t.Error("an unknown zone parsed")
	}
}

func TestCronNextAndBetweenFollowTheZoneAcrossADaylightSavingChange(t *testing.T) {
	// Berlin moves to summer time on 2026-03-29 at 02:00, so 09:00 there is 08:00 UTC before and 07:00 UTC after.
	s, err := cronjob.Cron("0 9 * * *", "Europe/Berlin", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	nexts := []struct{ after, want string }{
		{"2026-03-28T00:00:00Z", "2026-03-28T08:00:00Z"},
		{"2026-03-28T08:00:00Z", "2026-03-29T07:00:00Z"},
		{"2026-03-29T07:00:00Z", "2026-03-30T07:00:00Z"},
	}
	for _, tc := range nexts {
		if got := s.Next(at(t, tc.after)); !got.Equal(at(t, tc.want)) || got.Location() != time.UTC {
			t.Errorf("next after %s = %s, want %s in UTC", tc.after, got, tc.want)
		}
	}
	betweens := []struct {
		name     string
		from, to string
		want     int
	}{
		{"three days over the change", "2026-03-27T12:00:00Z", "2026-03-30T12:00:00Z", 3},
		{"from an occurrence is exclusive", "2026-03-28T08:00:00Z", "2026-03-29T07:00:00Z", 1},
		{"to an occurrence is inclusive", "2026-03-28T08:00:00Z", "2026-03-29T06:59:59Z", 0},
		{"the day the clocks change holds one", "2026-03-28T20:00:00Z", "2026-03-29T20:00:00Z", 1},
		{"an empty range", "2026-03-29T00:00:00Z", "2026-03-29T00:00:00Z", 0},
		{"a reversed range", "2026-03-30T00:00:00Z", "2026-03-29T00:00:00Z", 0},
	}
	for _, tc := range betweens {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.Between(at(t, tc.from), at(t, tc.to), 1000); got != tc.want {
				t.Errorf("Between(%s, %s) = %d, want %d", tc.from, tc.to, got, tc.want)
			}
		})
	}
}

func TestBetweenStopsCountingAtTheLimit(t *testing.T) {
	s, err := cronjob.Cron("* * * * *", "UTC", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	from, to := at(t, "2026-10-08T00:00:00Z"), at(t, "2026-10-15T00:00:00Z")
	cases := []struct{ limit, want int }{{10, 10}, {1, 1}, {0, 0}, {60, 60}, {1_000_000, 7 * 24 * 60}}
	for _, tc := range cases {
		if got := s.Between(from, to, tc.limit); got != tc.want {
			t.Errorf("limit %d counted %d, want %d", tc.limit, got, tc.want)
		}
	}
}

func TestAnIntervalCountsFromItsAnchor(t *testing.T) {
	anchor := at(t, "2026-10-08T08:00:00Z")
	s, err := cronjob.Interval(3600, anchor)
	if err != nil {
		t.Fatal(err)
	}
	nexts := []struct{ name, after, want string }{
		{"before the anchor the first is one step after it", "2026-10-08T03:17:00Z", "2026-10-08T09:00:00Z"},
		{"a step before the anchor", "2026-10-08T07:00:00Z", "2026-10-08T09:00:00Z"},
		{"at the anchor", "2026-10-08T08:00:00Z", "2026-10-08T09:00:00Z"},
		{"between two occurrences", "2026-10-08T09:30:00Z", "2026-10-08T10:00:00Z"},
		{"at an occurrence the next is strictly after", "2026-10-08T10:00:00Z", "2026-10-08T11:00:00Z"},
		{"long after the anchor", "2026-11-08T10:30:00Z", "2026-11-08T11:00:00Z"},
	}
	for _, tc := range nexts {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.Next(at(t, tc.after)); !got.Equal(at(t, tc.want)) {
				t.Errorf("next after %s = %s, want %s", tc.after, got, tc.want)
			}
		})
	}
	betweens := []struct {
		name     string
		from, to string
		want     int
	}{
		{"from the anchor", "2026-10-08T08:00:00Z", "2026-10-08T11:00:00Z", 3},
		{"after the anchor", "2026-10-08T12:00:00Z", "2026-10-08T15:00:00Z", 3},
		{"off the grid", "2026-10-08T12:10:00Z", "2026-10-08T14:50:00Z", 2},
		{"within one step", "2026-10-08T12:10:00Z", "2026-10-08T12:50:00Z", 0},
		{"an empty range", "2026-10-08T12:00:00Z", "2026-10-08T12:00:00Z", 0},
		{"a reversed range", "2026-10-08T15:00:00Z", "2026-10-08T12:00:00Z", 0},
		{"from before the anchor counts only the steps after it", "2026-10-08T06:00:00Z", "2026-10-08T10:00:00Z", 2},
		{"a range ending at the anchor holds none", "2026-10-08T05:00:00Z", "2026-10-08T08:00:00Z", 0},
		{"a range wholly before the anchor holds none", "2026-10-08T03:00:00Z", "2026-10-08T06:30:00Z", 0},
		{"from the zero time", "0001-01-01T00:00:00Z", "2026-10-08T11:00:00Z", 3},
	}
	for _, tc := range betweens {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.Between(at(t, tc.from), at(t, tc.to), 1000); got != tc.want {
				t.Errorf("Between(%s, %s) = %d, want %d", tc.from, tc.to, got, tc.want)
			}
		})
	}
}

func TestAnEveryExpressionIsAnchoredAtCreationOrFollowsTheParserWithout(t *testing.T) {
	created := at(t, "2026-10-08T08:00:00Z")
	anchored, err := cronjob.Cron("@every 2h", "", created)
	if err != nil {
		t.Fatal(err)
	}
	unanchored, err := cronjob.Cron("@every 2h", "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	after := at(t, "2026-10-08T09:00:00Z")
	if got, want := anchored.Next(after), at(t, "2026-10-08T10:00:00Z"); !got.Equal(want) {
		t.Errorf("anchored next = %s, want %s", got, want)
	}
	if got, want := unanchored.Next(after), at(t, "2026-10-08T11:00:00Z"); !got.Equal(want) {
		t.Errorf("unanchored next = %s, want %s", got, want)
	}
	to := at(t, "2026-10-08T15:00:00Z")
	if got := anchored.Between(after, to, 1000); got != 3 {
		t.Errorf("anchored count = %d, want 3 (10:00, 12:00, 14:00)", got)
	}
	if got := unanchored.Between(after, to, 1000); got != 3 {
		t.Errorf("unanchored count = %d, want 3 (11:00, 13:00, 15:00)", got)
	}
	if got := unanchored.Between(after, to, 2); got != 2 {
		t.Errorf("unanchored count over a limit of 2 = %d", got)
	}
}

func TestPerDayCountsAScheduleOverAWeekAndRoundsAnInterval(t *testing.T) {
	monday := at(t, "2026-10-05T00:00:00Z")
	crons := []struct {
		name, expression string
		want             int
	}{
		{"every minute", "* * * * *", 1440},
		{"every 30 minutes", "*/30 * * * *", 48},
		{"hourly", "0 * * * *", 24},
		{"daily", "0 9 * * *", 1},
		{"weekdays only", "0 9 * * 1-5", 1},
		{"weekly is not a daily one", "0 9 * * 1", 0},
		{"twice a week", "0 9 * * 1,4", 0},
		{"a leap day, never in this week", "0 0 29 2 *", 0},
	}
	for _, tc := range crons {
		t.Run(tc.name, func(t *testing.T) {
			s, err := cronjob.Cron(tc.expression, "UTC", time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			if got := s.PerDay(monday); got != tc.want {
				t.Errorf("PerDay(%q) = %d, want %d", tc.expression, got, tc.want)
			}
		})
	}
	intervals := []struct {
		name    string
		seconds int64
		want    int
	}{
		{"every second", 1, 86400},
		{"every minute", 60, 1440},
		{"every 90 seconds rounds down from 960.5", 90, 960},
		{"hourly", 3600, 24},
		{"every 7 hours rounds down from 3.93", 7 * 3600, 3},
		{"every 10 hours rounds down from 2.9", 10 * 3600, 2},
		{"every 16 hours", 16 * 3600, 2},
		{"every 17 hours", 17 * 3600, 1},
		{"daily", 86400, 1},
		{"a step of a bit over a day rounds to one", 86400 + 43200, 1},
		{"three days rounds to none", 3 * 86400, 0},
	}
	for _, tc := range intervals {
		t.Run("interval "+tc.name, func(t *testing.T) {
			s, err := cronjob.Interval(tc.seconds, monday)
			if err != nil {
				t.Fatal(err)
			}
			if got := s.PerDay(monday); got != tc.want {
				t.Errorf("PerDay(%ds) = %d, want %d", tc.seconds, got, tc.want)
			}
		})
	}
}

func TestHighRateWarningStartsPastTwentyFourIssuesADay(t *testing.T) {
	cases := []struct {
		perDay int
		want   string
	}{
		{0, ""},
		{24, ""},
		{25, "creates about 25 Issues a day; consider an existing Issue"},
		{1440, "creates about 1440 Issues a day; consider an existing Issue"},
	}
	for _, tc := range cases {
		if got := cronjob.HighRateWarning(tc.perDay); got != tc.want {
			t.Errorf("HighRateWarning(%d) = %q, want %q", tc.perDay, got, tc.want)
		}
	}
}

// Expressions read as kata's own parser reads them, from 2026-10-24 12:00 UTC unless the row names a start.
func TestCronReadsExpressionsAsKataDoes(t *testing.T) {
	const noon = "2026-10-24T12:00:00Z"
	for _, tc := range []struct {
		expression string
		from       string
		refused    bool
		want       []string
	}{
		{expression: "0 9 * * 7", want: []string{"2026-10-25T09:00:00Z", "2026-11-01T09:00:00Z"}},
		{expression: "0 9 * * 5-7", want: []string{"2026-10-25T09:00:00Z", "2026-10-30T09:00:00Z", "2026-10-31T09:00:00Z", "2026-11-01T09:00:00Z"}},
		{expression: "0 9 * * 5/2", want: []string{"2026-10-25T09:00:00Z", "2026-10-30T09:00:00Z", "2026-11-01T09:00:00Z"}},
		{expression: "0 22-2 * * *", want: []string{"2026-10-24T22:00:00Z", "2026-10-24T23:00:00Z", "2026-10-25T00:00:00Z", "2026-10-25T01:00:00Z", "2026-10-25T02:00:00Z", "2026-10-25T22:00:00Z"}},
		{expression: "0 */24 * * *", refused: true},
		{expression: "*/60 * * * *", refused: true},
		{expression: "@every 0s", refused: true},
		{expression: "CRON_TZ=Europe/Berlin", refused: true},
		{expression: "CRON_TZ=America/New_York 30 2 * * *", from: "2026-03-07T12:00:00Z", want: []string{"2026-03-08T07:30:00Z", "2026-03-09T06:30:00Z"}},
		{expression: "0 9 15 * 1", want: []string{"2026-10-26T09:00:00Z", "2026-11-02T09:00:00Z"}},
		{expression: "@daily", want: []string{"2026-10-25T00:00:00Z", "2026-10-26T00:00:00Z"}},
		{expression: "@every 90m", want: []string{"2026-10-24T13:30:00Z", "2026-10-24T15:00:00Z"}},
		{expression: "0 9 * * MON-FRI", want: []string{"2026-10-26T09:00:00Z", "2026-10-27T09:00:00Z"}},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			s, err := cronjob.Cron(tc.expression, "", time.Time{})
			if tc.refused {
				if err == nil {
					t.Fatal("parsed")
				}
				if !strings.HasPrefix(err.Error(), "invalid cron expression") {
					t.Errorf("error %q lacks the module's prefix", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			cursor := at(t, cmp.Or(tc.from, noon))
			for _, want := range tc.want {
				cursor = s.Next(cursor)
				if !cursor.Equal(at(t, want)) || cursor.Location() != time.UTC {
					t.Fatalf("next = %s, want %s in UTC", cursor, want)
				}
			}
		})
	}
}

func TestCronKeepsTheZoneItReadsAndAnIntervalHasNone(t *testing.T) {
	s, err := cronjob.Cron(`CRON_TZ="America/New_York" 0 9 * * *`, "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if loc, ok := s.Zone(); !ok || loc.String() != "America/New_York" {
		t.Errorf("zone = %v, %v; want America/New_York", loc, ok)
	}
	every, err := cronjob.Cron("@every 1h", "UTC", at(t, "2026-10-08T00:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := every.Zone(); ok {
		t.Error("an anchored @every reports a zone")
	}
}

// kata v0.24 refuses an expression with no occurrence, and words the syntax it never enables.
func TestCronRefusesWhatKataRefuses(t *testing.T) {
	for _, tc := range []struct{ expression, timezone, want string }{
		{"0 0 30 2 *", "", "cron expression never fires: its day of month does not occur in its months"},
		{"0 0 31 4,6,9,11 *", "UTC", "cron expression never fires: its day of month does not occur in its months"},
		{"@manual", "", "cron expression never fires"},
		{"@triggered", "", "cron expression never fires"},
		{"CRON_TZ=UTC @none", "", "cron expression never fires"},
		{"TZ=Europe/Berlin @none", "", "cron expression never fires"},
		{"@reboot", "", "@reboot is not supported; use a schedule or interval trigger"},
		{"0 9 L JAN *", "", "invalid cron expression: L, W, and # syntax is not supported"},
		{"0 9 * * 5#2", "", "invalid cron expression: L, W, and # syntax is not supported"},
		{"H 9 * * *", "", "invalid cron expression: hashed schedules (H) are not supported; choose a fixed value"},
		{"0 0 9 * * *", "", "kata uses five fields: minute, hour, day of month, month, and day of week"},
		{"@every 0s", "", "adapter jobs can use @every 1s or longer; native recurring jobs use an interval trigger"},
		{"\u202e0 9 * *", "", `\u202e`},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			_, err := cronjob.Cron(tc.expression, tc.timezone, time.Time{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Cron(%q) error = %v, want one containing %q", tc.expression, err, tc.want)
			}
			if strings.Contains(err.Error(), "\u202e") && tc.want != `\u202e` {
				t.Errorf("error %q carries a raw direction control", err)
			}
		})
	}
	if _, err := cronjob.Cron("@none", "", time.Time{}); !errors.Is(err, cronjob.ErrNeverFires) {
		t.Errorf("@none error %v is not ErrNeverFires", err)
	}
	for _, expression := range []string{"0 0 29 2 *", "0 0 30 2 1", "0 0 31 */2 *", "@yearly", "CRON_TZ=Asia/Damascus 0 0 1 4 *"} {
		if _, err := cronjob.Cron(expression, "", time.Time{}); err != nil {
			t.Errorf("Cron(%q) refused: %v", expression, err)
		}
	}
}

// A zone that does not load as an IANA name is a ZoneError whichever of the Time zone or a prefix names it.
func TestCronRefusesAZoneThatDoesNotLoad(t *testing.T) {
	for _, tc := range []struct{ expression, timezone, zone string }{
		{"CRON_TZ=Nowhere/Land 0 7 * * *", "", "Nowhere/Land"},
		{"TZ=Nowhere/Land 0 7 * * *", "", "Nowhere/Land"},
		{"CRON_TZ=Europe/Berlin! 0 7 * * *", "", "Europe/Berlin!"},
		{`TZ="Bad Zone" 0 7 * * *`, "", `"Bad`},
		{"CRON_TZ=" + strings.Repeat("a", 65) + " 0 7 * * *", "", strings.Repeat("a", 65)},
		{"0 7 * * *", "Nowhere/Land", "Nowhere/Land"},
		{"@none", "Nowhere/Land", "Nowhere/Land"},
	} {
		_, err := cronjob.Cron(tc.expression, tc.timezone, time.Time{})
		zone, ok := errors.AsType[*cronjob.ZoneError](err)
		if !ok || zone.Zone != tc.zone {
			t.Errorf("Cron(%q, %q) error = %v, want a ZoneError naming %q", tc.expression, tc.timezone, err, tc.zone)
		}
	}
}

// Hinted says the message already carries kata's advice for the syntax; a plain parse failure has none.
func TestCronSaysWhetherKataHintedAtTheRefusal(t *testing.T) {
	for _, tc := range []struct {
		expression string
		hinted     bool
	}{
		{"@reboot", true},
		{"0 0 15W * *", true},
		{"0 9 * * 5L", true},
		{"H 9 * * *", true},
		{"0 0 0 * * *", true},
		{"@every", true},
		{"garbage", false},
		{"61 * * * *", false},
		{"0 9 * *", false},
	} {
		_, err := cronjob.Cron(tc.expression, "UTC", time.Time{})
		parse, ok := errors.AsType[*cronjob.ExpressionError](err)
		if !ok || parse.Hinted != tc.hinted {
			t.Errorf("Cron(%q) error = %v, want an ExpressionError with Hinted %v", tc.expression, err, tc.hinted)
		}
	}
}

func TestANativeJobWhoseZonesConflictHasNoScheduleWhereAnAdapterJobDoes(t *testing.T) {
	trigger := cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: "CRON_TZ=Europe/Berlin 0 9 * * *", Timezone: "UTC"}
	native := cronjob.NewNative(time.Time{}, trigger)
	if _, ok := native.Schedule(time.Time{}); ok {
		t.Error("a native job whose directive and timezone disagree has a schedule")
	}
	if err := native.TriggerError(); err == nil || !strings.Contains(err.Error(), "names zone Europe/Berlin but the trigger's timezone is UTC") {
		t.Errorf("TriggerError = %v, want the zone conflict", err)
	}
	adapter := cronjob.Job{Definition: cronjob.Definition{Trigger: trigger}}
	s, ok := adapter.Schedule(time.Time{})
	if !ok {
		t.Fatalf("an adapter job whose directive names another zone has no schedule: %v", adapter.TriggerError())
	}
	if got, want := s.Next(at(t, "2026-10-08T00:00:00Z")), at(t, "2026-10-08T07:00:00Z"); !got.Equal(want) {
		t.Errorf("next = %s, want %s: the directive's zone wins", got, want)
	}
}

// kata compares the raw directive with the timezone, an empty one being UTC.
func TestNativeZoneConflictComparesTheRawDirectiveWithTheTimezoneOrUTC(t *testing.T) {
	for _, tt := range []struct {
		expression, timezone string
		conflict             bool
	}{
		{"CRON_TZ=Europe/Berlin 0 7 * * *", "", true},
		{`CRON_TZ="UTC" 0 7 * * *`, "UTC", true},
		{"CRON_TZ= 0 7 * * *", "UTC", true},
		{"CRON_TZ=UTC 0 7 * * *", "", false},
		{"TZ=Europe/Berlin 0 7 * * *", "Europe/Berlin", false},
		{"0 7 * * *", "Europe/Berlin", false},
		{"CRON_TZ=UTC", "Europe/Berlin", false},
	} {
		if got := cronjob.NativeZoneConflict(tt.expression, tt.timezone) != nil; got != tt.conflict {
			t.Errorf("NativeZoneConflict(%q, %q) refused = %v, want %v", tt.expression, tt.timezone, got, tt.conflict)
		}
	}
}
