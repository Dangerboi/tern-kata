package cronjob

import (
	"fmt"
	"strings"
	"time"
)

// AdapterName is the name tern-kata answers to in a job's options.adapter.
const AdapterName = "tern-kata"

// Trigger says when a Cron job fires. Only the fields of Kind are set; Timezone may be set for any Kind.
type Trigger struct {
	Kind TriggerKind
	// Cron is the 5-field expression or descriptor of a cron trigger.
	Cron string
	// IntervalSeconds is an interval trigger's period.
	IntervalSeconds int64
	// At is a once trigger's RFC3339 instant.
	At string
	// IssueUID names the Issue whose scheduled date or deadline fires an Issue-date trigger.
	IssueUID string
	// LeadSeconds is how long before the deadline an issue-deadline trigger fires.
	LeadSeconds int64
	Timezone    string
}

type Action struct {
	Kind ActionKind
	// Message and Recipient belong to a notify action, Prompt or WorkflowUID to an execute action.
	Message, Recipient, Prompt, WorkflowUID string
}

type IssuePolicy struct {
	Kind IssuePolicyKind
	// UID is the existing Issue; ParentUID the parent of a Native job's children.
	UID, ParentUID string
	// Title and Body make a per-run Issue; the offsets, in seconds, set its dates relative to the run.
	Title, Body                                   string
	ScheduledOffsetSeconds, DeadlineOffsetSeconds *int64
}

type Definition struct {
	Enabled bool
	Trigger Trigger
	Action  Action
	// Issue is nil for a notify action with an Issue-date trigger.
	Issue *IssuePolicy
	// Overlap is "allow" or "forbid", Catchup "skip", "latest" or "all".
	Overlap, Catchup string
	GraceSeconds     int64
	TimeoutSeconds   int64
	CheckoutKey      string
	// SecretRefs maps an environment name to the Worker's source name.
	SecretRefs map[string]string
	// Options is the adapter's opaque object, kept whole; Profile is its options.profile.
	Options map[string]any
	Profile string
}

type Job struct {
	UID, Name, Author string
	// UpdatedBy is who wrote the version the Job holds (kata v0.26), empty when kata sends none.
	UpdatedBy string
	Revision  int64
	// DefinitionEventUID guards every write to the job: it names the version this value holds.
	DefinitionEventUID   string
	ProjectID            int64
	CreatedAt, UpdatedAt time.Time
	// DeletedAt is set on an archived job (kata calls it deleted).
	DeletedAt  *time.Time
	Definition Definition
	// Delivery is kata's delivery view of a Native job, nil when the daemon (before kata v0.27) or the read did not send one.
	Delivery *Delivery
}

// Native says kata's own daemon delivers the job: it notifies with a fresh Issue per run, whether or not it is enabled. Every
// other job is an Adapter job, which kata never runs.
func (j Job) Native() bool {
	d := j.Definition
	return d.Action.Kind == ActionNotify && d.Issue != nil && d.Issue.Kind == IssuePerRun
}

// NewNative is a Job created at createdAt with the shape Native recognises: a notification that opens a new Issue per run. The
// caller sets the rest of the Definition.
func NewNative(createdAt time.Time, trigger Trigger) Job {
	return Job{CreatedAt: createdAt, Definition: Definition{
		Trigger: trigger,
		Action:  Action{Kind: ActionNotify},
		Issue:   &IssuePolicy{Kind: IssuePerRun},
	}}
}

func (j Job) Notifies() bool { return j.Definition.Action.Kind == ActionNotify }

func (j Job) RunsWorkflow() bool {
	a := j.Definition.Action
	return a.Kind == ActionExecute && a.WorkflowUID != ""
}

// MaxCost is the job's options.max_cost, the most one run of it may spend in US dollars, 0 when it has none. A value
// that is not an amount above 0 is an error: a cap that cannot be read is never dropped.
func (j Job) MaxCost() (float64, error) {
	v := j.Definition.Options["max_cost"]
	if v == nil {
		return 0, nil
	}
	d, err := readDollars(v)
	if err != nil {
		return 0, fmt.Errorf("options.max_cost must be an amount in dollars above 0, not %v", v)
	}
	return d, nil
}

// OtherAdapter is the adapter a job's options.adapter names when it is not tern-kata, "" when the key is absent, blank or
// names tern-kata. Such a job belongs to that adapter: tern-kata neither schedules nor runs it.
func (j Job) OtherAdapter() string {
	if name := j.Adapter(); name != AdapterName {
		return name
	}
	return ""
}

func (j Job) Adapter() string {
	v, ok := j.Definition.Options["adapter"]
	if !ok || v == nil {
		return ""
	}
	if s, isString := v.(string); isString {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func (j Job) Archived() bool { return j.DeletedAt != nil }

func (j Job) ParentUID() string {
	if j.Native() {
		return j.Definition.Issue.ParentUID
	}
	return ""
}

// ZoneConflict is NativeZoneConflict for a native job's cron trigger; an adapter job, whose directive wins, has none.
func (j Job) ZoneConflict() error {
	t := j.Definition.Trigger
	if !j.Native() || t.Kind != TriggerCron {
		return nil
	}
	return NativeZoneConflict(t.Cron, t.Timezone)
}

// IntervalAnchor is the instant an interval trigger counts from: a Native job's, kata's delivery anchor on its parent, which
// the caller reads and passes (the zero time when it has none); an Adapter job's, its creation. False when that is not known.
func (j Job) IntervalAnchor(deliveryAnchor time.Time) (time.Time, bool) {
	if j.Native() {
		return deliveryAnchor, !deliveryAnchor.IsZero()
	}
	return j.CreatedAt, !j.CreatedAt.IsZero()
}

// Schedule is the occurrences of a cron or interval trigger, with the anchor rule written here once:
//   - an Adapter job's interval and @every count from its creation;
//   - a Native job's interval counts from deliveryAnchor, the delivery anchor on its parent (the zero time when unknown, which
//     leaves the schedule unknown);
//   - a Native job's @every stays unanchored on purpose, as kata's own trigger documentation has it: it is the parser's own
//     schedule.
//
// A cron expression is read in its zone by Cron's rule, and a native job's also by NativeZoneConflict. False for any other
// kind of trigger, an expression Cron refuses (a zone that does not load, a syntax error, one that never fires), a native
// job's zones in conflict, and an interval with no anchor known.
func (j Job) Schedule(deliveryAnchor time.Time) (Schedule, bool) {
	t := j.Definition.Trigger
	switch t.Kind {
	case TriggerCron:
		if j.ZoneConflict() != nil {
			return Schedule{}, false
		}
		var created time.Time
		if !j.Native() {
			created = j.CreatedAt
		}
		schedule, err := Cron(t.Cron, t.Timezone, created)
		return schedule, err == nil
	case TriggerInterval:
		anchor, ok := j.IntervalAnchor(deliveryAnchor)
		if !ok {
			return Schedule{}, false
		}
		schedule, err := Interval(t.IntervalSeconds, anchor)
		return schedule, err == nil
	}
	return Schedule{}, false
}

// IssuesPerDay is about how many Issues a day an enabled execute job with a fresh Issue per run creates, counted from its
// schedule. It is zero for a job that makes none: a disabled one, a Native or notify job, one that reports to an existing
// Issue, and a trigger without a rate.
func (j Job) IssuesPerDay(now time.Time) int {
	d := j.Definition
	if !d.Enabled || d.Action.Kind != ActionExecute || d.Issue == nil || d.Issue.Kind != IssuePerRun {
		return 0
	}
	if k := d.Trigger.Kind; k != TriggerCron && k != TriggerInterval {
		return 0
	}
	schedule, ok := j.Schedule(time.Time{})
	if !ok {
		return 0
	}
	return schedule.PerDay(now)
}
