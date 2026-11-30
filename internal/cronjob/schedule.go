package cronjob

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/netresearch/go-cron"
)

// MaxIntervalSeconds is the longest interval kata accepts, which a Duration holds without wrapping.
const MaxIntervalSeconds = int64(1<<63-1) / 1e9

const HighRatePerDay = 24

// maxPerWeek stops counting a week's occurrences: a count beyond it only needs to read as large.
const maxPerWeek = 100_000

// parser is kata's own: five fields, descriptors and crontab's either-day rule, never seconds, so an expression parses here as it does there.
var parser = cron.MustNewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor | cron.DowOrDom)

func Step(seconds int64) (time.Duration, bool) {
	if seconds <= 0 || seconds > MaxIntervalSeconds {
		return 0, false
	}
	return time.Duration(seconds) * time.Second, true
}

// Zone splits a cron trigger into its zone and bare expression as kata's adapter jobs read it: an embedded TZ= or CRON_TZ=
// directive wins, else the trigger's timezone, else UTC. A native job instead requires the two to agree (see NativeZoneConflict).
func Zone(expression, timezone string) (zone, bare string) {
	directive, bare := directiveOf(expression)
	return cmp.Or(directive, timezone, "UTC"), bare
}

// Directive is the zone an expression's leading CRON_TZ= or TZ= directive names, "" when it has none.
func Directive(expression string) string {
	zone, _ := directiveOf(expression)
	return zone
}

// NativeZoneConflict is the refusal of a native job's cron trigger by kata's rule (recurringNext): a leading TZ= or CRON_TZ=
// directive, taken raw (quotes and all, and empty when nothing follows the "="), must equal the timezone, an empty one being
// UTC. An adapter job's directive wins instead. A directive with no expression after it is no conflict here: the expression is
// refused as one that does not parse. It is nil otherwise.
func NativeZoneConflict(expression, timezone string) error {
	expression = strings.TrimSpace(expression)
	if !strings.HasPrefix(expression, "TZ=") && !strings.HasPrefix(expression, "CRON_TZ=") {
		return nil
	}
	directive, _, hasExpression := strings.Cut(expression, " ")
	if !hasExpression {
		return nil
	}
	_, zone, _ := strings.Cut(directive, "=")
	if want := cmp.Or(timezone, "UTC"); zone != want {
		return &ZoneConflictError{Directive: zone, Timezone: want}
	}
	return nil
}

func directiveOf(expression string) (zone, bare string) {
	expression = strings.TrimSpace(expression)
	for _, prefix := range []string{"CRON_TZ=", "TZ="} {
		if rest, ok := strings.CutPrefix(expression, prefix); ok {
			zone, bare, _ = strings.Cut(rest, " ")
			if n := len(zone); n >= 2 && (zone[0] == '"' || zone[0] == '\'') && zone[n-1] == zone[0] {
				zone = zone[1 : n-1]
			}
			return zone, strings.TrimSpace(bare)
		}
	}
	return "", expression
}

// ZoneError is a cron trigger whose zone does not load as an IANA name. The machine's Local loads, as it does for kata.
type ZoneError struct{ Zone string }

func (e *ZoneError) Error() string { return fmt.Sprintf("unknown time zone %q", e.Zone) }

// ExpressionError is a cron expression the parser refuses. Hinted says Detail already carries kata's own advice for the
// syntax, so a caller adds none of its own.
type ExpressionError struct {
	Detail string
	Hinted bool
}

func (e *ExpressionError) Error() string { return "invalid cron expression: " + e.Detail }

type ZoneConflictError struct{ Directive, Timezone string }

func (e *ZoneConflictError) Error() string {
	return fmt.Sprintf("its cron expression names zone %s but the trigger's timezone is %s", e.Directive, e.Timezone)
}

type Schedule struct {
	cron   cron.Schedule
	loc    *time.Location
	step   time.Duration
	anchor time.Time
}

func (s Schedule) Zone() (zone *time.Location, ok bool) { return s.loc, s.loc != nil }

func Interval(seconds int64, anchor time.Time) (Schedule, error) {
	step, ok := Step(seconds)
	if !ok {
		return Schedule{}, errors.New("interval must be positive")
	}
	return Schedule{step: step, anchor: anchor.UTC()}, nil
}

// Cron reads a cron expression in its zone as kata reads an adapter job's: a directive wins over the timezone (adapterCronSchedule),
// which only applies when the expression has none. A native job's trigger must also pass NativeZoneConflict. An @every
// expression is an interval anchored at createdAt, the job's creation, when that is known; with the zero time it stays the
// parser's own schedule, which a native job's delivery uses.
func Cron(expression, timezone string, createdAt time.Time) (Schedule, error) {
	zone, bare := Zone(expression, timezone)
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return Schedule{}, &ZoneError{Zone: zone}
	}
	schedule, err := parser.Parse("CRON_TZ=" + zone + " " + bare)
	if err != nil {
		return Schedule{}, explainCron(bare, err)
	}
	if err := requireOccurrence(schedule); err != nil {
		return Schedule{}, err
	}
	if every, ok := schedule.(cron.ConstantDelaySchedule); ok && every.Delay > 0 && !createdAt.IsZero() {
		return Schedule{step: every.Delay, anchor: createdAt.UTC()}, nil
	}
	return Schedule{cron: schedule, loc: loc}, nil
}

// ErrNeverFires is a cron expression with no occurrence: a date the calendar lacks, or one of the dormant descriptors @manual,
// @triggered and @none. kata v0.24 refuses such a job.
var ErrNeverFires = errors.New("cron expression never fires")

// calendarReference is a fixed leap year's start, so the search for an occurrence sees every calendar date whatever the clock says.
var calendarReference = time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)

// requireOccurrence is kata's check that a schedule fires at all. A calendar schedule is searched in UTC, so a historical gap in
// its zone never hides a date that exists.
func requireOccurrence(schedule cron.Schedule) error {
	spec, calendar := schedule.(*cron.SpecSchedule)
	if calendar {
		utc := *spec
		utc.Location = time.UTC
		schedule = &utc
	}
	if !schedule.Next(calendarReference).IsZero() {
		return nil
	}
	if calendar {
		return fmt.Errorf("%w: its day of month does not occur in its months", ErrNeverFires)
	}
	return ErrNeverFires
}

var hashExtension = regexp.MustCompile(`(?i)(^|,)H($|[(/,])`)

// explainCron words a parser refusal after kata: its detail, with a hint for the syntax kata never enables. The hints are kata's
// own text, joined to the parser's detail with a semicolon and with the five-fields hint's "Kata" in lower case. The parser says
// which option would enable L, W, # and H; kata enables none, so the hint replaces that text.
func explainCron(spec string, err error) error {
	fields := strings.Fields(spec)
	fiveFields := len(fields) == 5 && !strings.HasPrefix(spec, "@")
	detail := safeDetail(err.Error())
	hinted := true
	switch {
	case (len(fields) == 6 || len(fields) == 7) && !strings.HasPrefix(spec, "@"):
		detail += "; kata uses five fields: minute, hour, day of month, month, and day of week"
	case spec == "@reboot":
		detail += "; @reboot is not supported; use a schedule or interval trigger"
	case spec == "@every" || strings.HasPrefix(spec, "@every "):
		detail += "; adapter jobs can use @every 1s or longer; native recurring jobs use an interval trigger"
	case fiveFields && (strings.ContainsAny(strings.ToUpper(fields[2]), "LW") || strings.ContainsAny(strings.ToUpper(fields[4]), "L#")):
		detail = "L, W, and # syntax is not supported"
	case fiveFields && slices.ContainsFunc(fields, hashExtension.MatchString):
		detail = "hashed schedules (H) are not supported; choose a fixed value"
	default:
		hinted = false
	}
	return &ExpressionError{Detail: detail, Hinted: hinted}
}

// safeDetail escapes control and format characters of a parser message, so a typed expression cannot redraw the line.
func safeDetail(s string) string {
	var out strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			quoted := strconv.QuoteRune(r)
			out.WriteString(quoted[1 : len(quoted)-1])
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

func (s Schedule) Next(t time.Time) time.Time {
	if s.step > 0 {
		if t.Before(s.anchor) {
			return s.anchor.Add(s.step)
		}
		steps := int64(t.Sub(s.anchor)/s.step) + 1
		return s.anchor.Add(time.Duration(steps) * s.step)
	}
	if next := s.cron.Next(t); !next.IsZero() {
		return next.UTC()
	}
	return time.Time{}
}

// Between is how many occurrences fall after from and up to to. An expression's are counted one by one up to limit, which a
// count beyond only needs to read as large.
func (s Schedule) Between(from, to time.Time, limit int) int {
	if !to.After(from) {
		return 0
	}
	if s.step > 0 {
		return s.stepsThrough(to) - s.stepsThrough(from)
	}
	count := 0
	for next := s.Next(from); !next.IsZero() && !next.After(to) && count < limit; next = s.Next(next) {
		count++
	}
	return count
}

// stepsThrough is how many of an interval's occurrences, one step after its anchor and every step after that, fall at or
// before t: none before the anchor, where Go's division toward zero would count backwards.
func (s Schedule) stepsThrough(t time.Time) int {
	if t.Before(s.anchor) {
		return 0
	}
	return int(t.Sub(s.anchor) / s.step)
}

// PerDay is about how many Issues a day the trigger makes one of per occurrence, counted over a week from now so a weekday
// schedule averages out.
func (s Schedule) PerDay(now time.Time) int {
	if s.step > 0 {
		return int((24*time.Hour + s.step/2) / s.step)
	}
	return (s.Between(now, now.Add(7*24*time.Hour), maxPerWeek) + 3) / 7
}

func HighRateWarning(perDay int) string {
	if perDay <= HighRatePerDay {
		return ""
	}
	return fmt.Sprintf("creates about %d Issues a day; consider an existing Issue", perDay)
}
