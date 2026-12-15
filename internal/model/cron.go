package model

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

// A Cron job is kata's recurring or scheduled definition, one per Project. The gateway translates kata's wire shape into the
// cronjob package's value; the model adds what only the Pane reads. The Jobs Page, the Job card, the cron markers on Issues
// and the Runs Page read it.

type CronJobParent struct {
	UID, ShortID, Title string
	// Status is the Issue's status; Deleted says it is deleted or gone.
	Status  string
	Deleted bool
	// Progress is nil when the parent carries no readable progress for the job.
	Progress *cronjob.Progress
}

type CronJob struct {
	cronjob.Job
	Parent *CronJobParent
}

const (
	KindRecurringIssue = "Recurring Issue"
	KindAgentPrompt    = "Agent prompt"
	KindWorkflow       = "Workflow"
	KindNotify         = "Notification"
)

// Kind is what the job does, in words: a native job makes a recurring Issue, an execute job runs a prompt or a workflow, any
// other notify job notifies.
func (j CronJob) Kind() string {
	switch {
	case j.Native():
		return KindRecurringIssue
	case j.Notifies():
		return KindNotify
	case j.RunsWorkflow():
		return KindWorkflow
	}
	return KindAgentPrompt
}

// PauseReason is why a job that is not archived is not running; the zero value is none. It is derived on the client: kata
// stores no pause on the job, a native job just stops being delivered while its parent is closed or gone, its Project archived
// or cron-paused, or the job disabled, and an adapter job stops being admitted by a worker that paused it after repeated failed
// runs. Only two reasons are kata's to tell, from its delivery view (v0.27): a disabled hub binding, and a parent it cannot find
// that the Pane read as deleted.
type PauseReason string

const (
	NotPaused            PauseReason = ""
	PauseParentClosed    PauseReason = "parent closed"
	PauseParentDeleted   PauseReason = "parent deleted"
	PauseProjectArchived PauseReason = "Project archived"
	PauseDisabled        PauseReason = "disabled"
	PauseArchived        PauseReason = "archived"
	// PauseProjectCron is the Project's cron pause in kata (see Model.JobPause, which derives it from the Project's pause record).
	PauseProjectCron PauseReason = "Project cron paused"
	// PauseHubDisabled and PauseParentMissing are read from kata's delivery view: the Pane cannot tell them itself.
	PauseHubDisabled   PauseReason = "hub binding disabled"
	PauseParentMissing PauseReason = "parent missing"
	// PauseFailedRuns is the worker's own pause: its runs on this machine failed in a row. kata stores none of it, so it is read
	// from the worker's status, never from the job (see Model.JobPause).
	PauseFailedRuns PauseReason = "failed runs"
)

// deliveryParentMissing is the reason code of kata's delivery view for a parent kata does not have at all.
const deliveryParentMissing = "parent_missing"

// Pause is why j is not running, with the Project archived taken from the Project's own state: kata answers no job of an
// archived Project. The order is kata's own gate order below that: a disabled hub binding, then a disabled job, then the parent's
// missing, deleted or closed state (Model.kataPause puts the Project's cron pause ahead of the parent's state). An archived job
// is archived whatever else holds.
func (j CronJob) Pause(projectArchived bool) PauseReason {
	switch {
	case j.Archived():
		return PauseArchived
	case projectArchived:
		return PauseProjectArchived
	case j.hubDisabled():
		return PauseHubDisabled
	case !j.Definition.Enabled:
		return PauseDisabled
	case j.Parent != nil && j.Parent.Deleted:
		// A parent kata does not have at all reads as deleted here; kata's delivery view tells the two apart.
		if d := j.Delivery; d != nil && d.Reason == deliveryParentMissing {
			return PauseParentMissing
		}
		return PauseParentDeleted
	case j.Parent != nil && j.Parent.Status != "open":
		return PauseParentClosed
	}
	return NotPaused
}

// hubDisabled is kata's delivery view saying the Project's hub binding is disabled: its authority is hub_disabled, which is
// exactly when kata's pause reason is not_owning_hub. It is a snapshot of the last read of the jobs (a write carries it over:
// a write cannot change it). None when the job has no delivery view (a daemon before kata v0.27).
func (j CronJob) hubDisabled() bool {
	return j.Delivery != nil && j.Delivery.Authority == "hub_disabled"
}

func (r PauseReason) StateText() string {
	switch r {
	case NotPaused:
		return "active"
	case PauseDisabled, PauseArchived:
		return string(r)
	}
	return "paused: " + string(r)
}

// Missed is how many occurrences of a native job fall after its progress and up to now: what delivery owes it once it runs
// again. It is zero for an adapter job, a job with no readable progress, a trigger with no occurrences and a job in the
// daemon's own zone, whose occurrences the Pane cannot place (see MissedUnknown).
func (j CronJob) Missed(now time.Time) int {
	if !j.hasProgress() || jobInDaemonZone(j.Job) {
		return 0
	}
	schedule, ok := j.schedule()
	if !ok {
		return 0
	}
	return schedule.Between(j.Parent.Progress.Through, now, maxMissedCount)
}

func (j CronJob) hasProgress() bool {
	return j.Native() && j.Parent != nil && j.Parent.Progress != nil
}

// MissedUnknown reports a native job with readable progress that fires in the daemon's own zone, which is not the Pane
// machine's, when some occurrence could have fallen after its progress and up to now: the Pane cannot count the runs, only
// that there may be some. It is false once no occurrence can fall in the widest window a zone allows (see MissedAtMost).
func (j CronJob) MissedUnknown(now time.Time) bool {
	return j.hasProgress() && jobInDaemonZone(j.Job) && j.missedAtMost(now, 1) > 0
}

// MissedAtMost is the most occurrences of a job in the daemon's own zone that can fall after its progress and up to now. The
// progress is the instant of a daemon sweep (or the job's creation), not of an occurrence, and may trail the occurrence it
// delivered by an outage or a paged sweep, so no UTC offset can be inferred from it: the window is the widest one any zone
// allows, (Through-12h, now+14h]. It is zero for any other job, and no more than the cap.
func (j CronJob) MissedAtMost(now time.Time) int { return j.missedAtMost(now, maxMissedCount) }

// missedAtMost is MissedAtMost counting no further than limit.
func (j CronJob) missedAtMost(now time.Time, limit int) int {
	if !j.hasProgress() || !jobInDaemonZone(j.Job) {
		return 0
	}
	through := j.Parent.Progress.Through
	if !now.After(through) {
		return 0
	}
	t := j.Definition.Trigger
	_, expression := cronjob.Zone(t.Cron, t.Timezone)
	schedule, err := cronjob.Cron(expression, "UTC", time.Time{})
	if err != nil {
		return 0
	}
	return schedule.Between(through.Add(-westernmostOffset), now.Add(easternmostOffset), limit)
}

// The farthest offsets from UTC a zone has.
const (
	westernmostOffset = 12 * time.Hour
	easternmostOffset = 14 * time.Hour
)

// maxMissedCount stops counting missed cron occurrences: a count beyond it only needs to read as large.
const maxMissedCount = 10000

// NextRun is when the job fires next after now. It reports false where that can't be worked out: a job that is not running,
// an expression that does not parse, a manual or Issue-date trigger, a once trigger in the past, and an interval with no
// anchor to count from.
func (j CronJob) NextRun(now time.Time, projectArchived bool) (time.Time, bool) {
	if j.Pause(projectArchived) != NotPaused {
		return time.Time{}, false
	}
	if t := j.Definition.Trigger; t.Kind == cronjob.TriggerOnce {
		at, err := time.Parse(time.RFC3339, t.At)
		return at, err == nil && at.After(now)
	} else if jobInDaemonZone(j.Job) {
		return time.Time{}, false
	}
	schedule, ok := j.schedule()
	if !ok {
		return time.Time{}, false
	}
	next := schedule.Next(now)
	return next, !next.IsZero()
}

// schedule is the occurrences of the job's trigger, by the rule of the cronjob package; the delivery anchor is the one this
// Pane read from the parent.
func (j CronJob) schedule() (cronjob.Schedule, bool) { return j.Job.Schedule(j.deliveryAnchor()) }

func (j CronJob) deliveryAnchor() time.Time {
	if j.Parent == nil || j.Parent.Progress == nil {
		return time.Time{}
	}
	return j.Parent.Progress.Anchor
}

// daemonZoneWords is what the Pane says of a cron job that runs in the daemon's own zone, whose clock times it cannot tell.
const daemonZoneWords = "in the daemon's time zone"

// jobInDaemonZone is inDaemonZone for a job: a native job whose cron directive names another zone than its timezone is one kata
// refuses, so it is no schedule in any zone.
func jobInDaemonZone(j cronjob.Job) bool {
	t := j.Definition.Trigger
	if j.ZoneConflict() != nil {
		return false
	}
	return inDaemonZone(t)
}

// jobTriggerWords is triggerWords for a job: empty for a native job whose zones conflict, which kata refuses.
func jobTriggerWords(j cronjob.Job) string {
	if j.ZoneConflict() != nil {
		return ""
	}
	return triggerWords(j.Definition.Trigger)
}

// inDaemonZone reports a cron trigger kept in zone Local, by its timezone or its CRON_TZ=/TZ= prefix: kata fires it in the
// daemon's own zone (the worker host's, for an adapter job), which is not the Pane machine's, so the Pane lists no clock times
// for it. An @every expression counts from the job's creation whatever the zone, so it is not one, and an expression kata
// refuses (one that does not parse or never fires) is no schedule in any zone.
func inDaemonZone(t cronjob.Trigger) bool {
	if t.Kind != cronjob.TriggerCron {
		return false
	}
	zone, expression := cronjob.Zone(t.Cron, t.Timezone)
	if zone != localZone || strings.HasPrefix(expression, "@every") {
		return false
	}
	_, err := cronjob.Cron(t.Cron, t.Timezone, time.Time{})
	return err == nil
}

// triggerWords reads the trigger as a phrase: "every day at 09:00 Europe/Berlin", "every 15 minutes", "once at 2026-11-01 09:00 UTC",
// "on demand", "at the Issue's scheduled date", "2 days before the Issue's deadline". It is empty where the trigger can't be read:
// an expression that does not parse, a once trigger without a valid instant.
func triggerWords(t cronjob.Trigger) string {
	switch t.Kind {
	case cronjob.TriggerManual:
		return "on demand"
	case cronjob.TriggerCron:
		if _, err := cronjob.Cron(t.Cron, t.Timezone, time.Time{}); err != nil {
			return ""
		}
		zone, expression := cronjob.Zone(t.Cron, t.Timezone)
		words := cronWords(expression)
		if clockTime.MatchString(words) || strings.HasPrefix(words, "cron ") {
			if zone == localZone {
				zone = daemonZoneWords
			}
			words += " " + zone // a phrase that names a clock time or is a raw expression needs the zone it is read in
		}
		return words
	case cronjob.TriggerInterval:
		if t.IntervalSeconds <= 0 {
			return ""
		}
		return "every " + durationWords(t.IntervalSeconds, true)
	case cronjob.TriggerOnce:
		at, err := time.Parse(time.RFC3339, t.At)
		if err != nil {
			return ""
		}
		zone := at.Location().String()
		if t.Timezone != "" {
			if loc, err := time.LoadLocation(t.Timezone); err == nil {
				at, zone = at.In(loc), t.Timezone
			}
		} else if _, offset := at.Zone(); offset == 0 {
			zone = "UTC"
		} else {
			zone = at.Format("-07:00")
		}
		return "once at " + at.Format("2006-01-02 15:04") + " " + zone
	case cronjob.TriggerIssueScheduled:
		return "at the Issue's scheduled date"
	case cronjob.TriggerIssueDeadline:
		if t.LeadSeconds <= 0 {
			return "at the Issue's deadline"
		}
		return durationWords(t.LeadSeconds, false) + " before the Issue's deadline"
	}
	return ""
}

// clockTime matches the "09:00" of a phrase that names a time of day.
var clockTime = regexp.MustCompile(`\d\d:\d\d`)

// durationWords reads seconds in the largest unit that divides them: "90 minutes", "2 days". A single unit reads as "day" when
// bare is set (after "every") and "1 day" otherwise.
func durationWords(seconds int64, bare bool) string {
	for _, unit := range []struct {
		name string
		secs int64
	}{{"day", 86400}, {"hour", 3600}, {"minute", 60}, {"second", 1}} {
		if seconds%unit.secs != 0 {
			continue
		}
		n := seconds / unit.secs
		switch {
		case n == 1 && bare:
			return unit.name
		case n == 1:
			return "1 " + unit.name
		}
		return strconv.FormatInt(n, 10) + " " + unit.name + "s"
	}
	return strconv.FormatInt(seconds, 10) + " seconds"
}

var weekdayNames = []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

var cronMacros = map[string]string{
	"@yearly":   "every year on 1 Jan at 00:00",
	"@annually": "every year on 1 Jan at 00:00",
	"@monthly":  "on day 1 of every month at 00:00",
	"@weekly":   "every Sun at 00:00",
	"@daily":    "every day at 00:00",
	"@midnight": "every day at 00:00",
	"@hourly":   "every hour",
}

// cronWords reads a cron expression that already parsed. The common shapes get a phrase; any other reads as the expression.
func cronWords(expression string) string {
	if every, ok := strings.CutPrefix(expression, "@every "); ok {
		if d, err := time.ParseDuration(every); err == nil && d >= time.Second {
			return "every " + durationWords(int64(d/time.Second), true)
		}
	} else if words, ok := cronMacros[expression]; ok {
		return words
	}
	if strings.HasPrefix(expression, "@") {
		return "cron " + expression
	}
	f := strings.Fields(expression)
	if len(f) != 5 {
		return "cron " + expression
	}
	minute, hour, dom, month, dow := f[0], f[1], f[2], f[3], f[4]
	if month != "*" {
		return "cron " + expression
	}
	clock, timed := "", false
	if m, err := strconv.Atoi(minute); err == nil {
		if h, err := strconv.Atoi(hour); err == nil {
			clock, timed = fmt.Sprintf("%02d:%02d", h, m), true
		}
	}
	switch {
	case dom == "*" && dow == "*" && hour == "*" && minute == "*":
		return "every minute"
	case dom == "*" && dow == "*" && hour == "*":
		if n, ok := strings.CutPrefix(minute, "*/"); ok {
			if step, err := strconv.Atoi(n); err == nil && step > 0 && step < 60 && 60%step == 0 {
				return "every " + n + " minutes" // any other step restarts each hour, so it is not an even period
			}
			return "cron " + expression
		}
		if m, err := strconv.Atoi(minute); err == nil {
			return fmt.Sprintf("every hour at minute %d", m)
		}
	case dom == "*" && dow == "*" && timed:
		return "every day at " + clock
	case dom == "*" && timed:
		if days, ok := weekdayList(dow); ok {
			return "every " + days + " at " + clock
		}
	case dow == "*" && timed:
		if d, err := strconv.Atoi(dom); err == nil {
			return fmt.Sprintf("on day %d of every month at %s", d, clock)
		}
	}
	return "cron " + expression
}

// weekdayList reads a cron day-of-week field of numbers, names, ranges and lists as "Mon, Wed" or, for Monday to Friday,
// "weekday". Day 7 is Sunday, so a range keeps its numeric bounds (0-7 is every day, 7-7 only Sunday, 7-1 wraps and is refused)
// and only the days inside it fold onto 0 to 6.
func weekdayList(field string) (string, bool) {
	var set [7]bool
	day := func(s string) (int, bool) {
		if n, err := strconv.Atoi(s); err == nil && n >= 0 && n <= 7 {
			return n, true
		}
		for i, name := range weekdayNames {
			if strings.EqualFold(s, name) {
				return i, true
			}
		}
		return 0, false
	}
	for part := range strings.SplitSeq(field, ",") {
		from, to, isRange := strings.Cut(part, "-")
		a, ok := day(from)
		if !ok {
			return "", false
		}
		b := a
		if isRange {
			if b, ok = day(to); !ok || b < a {
				return "", false
			}
		}
		for d := a; d <= b; d++ {
			set[d%7] = true
		}
	}
	if set == [7]bool{false, true, true, true, true, true, false} {
		return "weekday", true
	}
	var names []string
	for _, i := range []int{1, 2, 3, 4, 5, 6, 0} { // Monday first, so a weekend reads "Sat, Sun"
		if set[i] {
			names = append(names, weekdayNames[i])
		}
	}
	return strings.Join(names, ", "), len(names) > 0
}
