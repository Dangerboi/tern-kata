package model

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/kataversion"
)

// The Job card is the Popup card that makes a Cron job and edits one. What a card offers depends on the job's kind and trigger,
// and both are tables: a kind (jobKinds) says which fields it shows, how it loads from a job and builds the rest of the
// definition, and a trigger (jobTriggers) says its own fields and how they build a cronjob.Trigger. Adding an agent prompt,
// workflow or notify kind, or another trigger, is adding an entry to a table and its fields to JobFields.

const (
	ModeJobForm     Mode = "job-form"
	ModeJobConflict Mode = "job-conflict"
)

const (
	NewJobAction      Action = "new-job"
	NewIssueJobAction Action = "new-issue-job"
	EditJobAction     Action = "edit-job"
	PauseJobAction    Action = "pause-job"
	ArchiveJobAction  Action = "archive-job"

	JobNewline   Action = "job-newline"
	JobSave      Action = "job-save"
	JobCancel    Action = "job-cancel"
	JobOverwrite Action = "job-overwrite"
	JobTakeNewer Action = "job-take-newer"
	JobDiscard   Action = "job-discard"
)

const (
	JobFieldKind         Field = "kind"
	JobFieldName         Field = "name"
	JobFieldTrigger      Field = "trigger"
	JobFieldPreset       Field = "preset"
	JobFieldCron         Field = "cron"
	JobFieldZone         Field = "zone"
	JobFieldInterval     Field = "interval"
	JobFieldAt           Field = "at"
	JobFieldIssue        Field = "issue"
	JobFieldReport       Field = "report"
	JobFieldLead         Field = "lead"
	JobFieldParent       Field = "parent"
	JobFieldPrompt       Field = "prompt"
	JobFieldWorkflow     Field = "workflow"
	JobFieldProfile      Field = "profile"
	JobFieldProfilePick  Field = "profile-pick"
	JobFieldCheckout     Field = "checkout"
	JobFieldCheckoutPick Field = "checkout-pick"
	JobFieldSecrets      Field = "secrets"
	JobFieldAdapter      Field = "adapter"
	JobFieldPolicy       Field = "policy"
	JobFieldTitle        Field = "title"
	JobFieldBody         Field = "body"
	JobFieldScheduled    Field = "scheduled"
	JobFieldDeadline     Field = "deadline"
	JobFieldRecipient    Field = "recipient"
	JobFieldMessage      Field = "message"
	JobFieldOverlap      Field = "overlap"
	JobFieldTimeout      Field = "timeout"
	JobFieldCatchup      Field = "catchup"
	JobFieldGrace        Field = "grace"
	JobFieldEnabled      Field = "enabled"
)

var JobFields = jobTable.specs()

// jobFieldTitles are the labels of the fields: one or two words, which are also the field's name in a message. What a field
// takes is in jobFieldHints.
var jobFieldTitles = map[Field]string{
	JobFieldKind:         "Kind",
	JobFieldName:         "Name",
	JobFieldTrigger:      "Trigger",
	JobFieldPreset:       "Preset",
	JobFieldCron:         "Cron expression",
	JobFieldZone:         "Time zone",
	JobFieldInterval:     "Interval",
	JobFieldAt:           "Once at",
	JobFieldIssue:        "Target Issue",
	JobFieldReport:       "Notify about",
	JobFieldLead:         "Lead",
	JobFieldParent:       "Parent Issue",
	JobFieldPrompt:       "Prompt",
	JobFieldWorkflow:     "Workflow",
	JobFieldProfile:      "Agent profile",
	JobFieldProfilePick:  "Agent profile",
	JobFieldCheckout:     "Checkout",
	JobFieldCheckoutPick: "Checkout",
	JobFieldSecrets:      "Secrets",
	JobFieldAdapter:      "Adapter",
	JobFieldPolicy:       "Run Issue",
	JobFieldTitle:        "Child title",
	JobFieldBody:         "Child body",
	JobFieldScheduled:    "Scheduled offset",
	JobFieldDeadline:     "Deadline offset",
	JobFieldRecipient:    "Inbox recipient",
	JobFieldMessage:      "Inbox message",
	JobFieldOverlap:      "Overlap",
	JobFieldTimeout:      "Timeout",
	JobFieldCatchup:      "Catch up",
	JobFieldGrace:        "Grace",
	JobFieldEnabled:      "Enabled",
}

// jobFieldHints are the one muted line under a field: the format it reads, and what a blank value means. A
// field with no entry has no hint.
var jobFieldHints = map[Field]string{ //nolint:gosec // G101: field hints ("ENV=source"), not credentials
	JobFieldCron:      "5 fields, or @daily",
	JobFieldZone:      "IANA name; blank is UTC",
	JobFieldInterval:  "seconds, or 15m, 2h; a " + KindRecurringIssue + " needs at least 1m",
	JobFieldAt:        "RFC 3339, like 2026-11-01T09:00:00+01:00",
	JobFieldIssue:     "short id",
	JobFieldParent:    "short id",
	JobFieldReport:    "short id; blank is the trigger's Issue",
	JobFieldLead:      "seconds, or 2h, 1d; blank is at the deadline",
	JobFieldProfile:   "blank is the worker's default",
	JobFieldCheckout:  "key in the worker's config; blank is none",
	JobFieldSecrets:   "ENV=source, …; sources are named in the worker's config",
	JobFieldAdapter:   "tern-kata runs the job; another name leaves it to that adapter",
	JobFieldBody:      "one line",
	JobFieldScheduled: "from the run: 1d, -2h; blank is none",
	JobFieldDeadline:  "from the run: 3d; blank is none",
	JobFieldRecipient: "blank is the Issue's owner or author",
	JobFieldTimeout:   "seconds, or 30m, 2h; blank is the worker's default",
	JobFieldGrace:     "seconds",
}

// positiveText is n as form text, empty when n is not above zero.
func positiveText(n int64) string {
	if n <= 0 {
		return ""
	}
	return strconv.FormatInt(n, 10)
}

func JobPrompt(name Field) string { return jobFieldTitles[name] }

// JobHint is the line under the field called name, "" when it has none.
func JobHint(name Field) string { return jobFieldHints[name] }

func jobFieldName(name Field) string { return jobFieldTitles[name] }

// jobFieldError is a refusal that names the field: the card puts focus there.
type jobFieldError struct {
	field Field
	text  string
}

func (e jobFieldError) Error() string { return e.text }

func fieldError(field Field, format string, args ...any) error {
	return jobFieldError{field, jobFieldName(field) + ": " + fmt.Sprintf(format, args...)}
}

// Catchup policies, as kata names them.
const (
	CatchupSkip   = "skip"
	CatchupLatest = "latest"
	CatchupAll    = "all"
)

// jobCatchups are the choices of the Catch up field in the order the card shows them.
var jobCatchups = []struct{ id, label string }{
	{CatchupLatest, "Latest missed run"}, {CatchupAll, "Every missed run"}, {CatchupSkip, "Skip runs older than the grace"},
}

// jobOverlaps are the choices of the Overlap field in the order the card shows them.
var jobOverlaps = []struct{ id, label string }{
	{"forbid", "Wait for the running one"}, {"allow", "Run alongside it"},
}

// OverlapLabel is the words of an overlap policy, as the Job card offers it. An id it does not know is returned as it is, so a
// policy from a newer kata still reads.
func OverlapLabel(id string) string {
	for _, o := range jobOverlaps {
		if o.id == id {
			return o.label
		}
	}
	return id
}

// CatchupLabel is the words of a catch-up policy, as the Job card offers it. An id it does not know is returned as it is.
func CatchupLabel(id string) string {
	for _, c := range jobCatchups {
		if c.id == id {
			return c.label
		}
	}
	return id
}

type jobKind struct {
	id       string
	label    string
	triggers []cronjob.TriggerKind
	owns     func(CronJob) bool
	// shown says the field beyond the common ones (kind, name, trigger, enabled) and the trigger's own applies to the form.
	shown        func(f JobFormState, name Field) bool
	load         func(f *JobFormState, job CronJob)
	checkTrigger func(t cronjob.Trigger) error
	// build is the kind's part of the definition (action, Issue policy, overlap, catchup, grace) and, for a new job, the reference
	// of its parent. Name, trigger and enabled are the card's.
	build func(f JobFormState) (def cronjob.Definition, parentRef string, err error)
}

type jobTrigger struct {
	id     cronjob.TriggerKind
	label  string
	fields []Field
	load   func(f *JobFormState, t cronjob.Trigger)
	build  func(f JobFormState) (cronjob.Trigger, error)
}

var jobKinds = []jobKind{nativeJobKind, promptJobKind, workflowJobKind, notifyJobKind}

var jobTriggers = []jobTrigger{cronJobTrigger, intervalJobTrigger, onceJobTrigger, manualJobTrigger, issueScheduledJobTrigger, issueDeadlineJobTrigger}

// nativeMinInterval is the shortest interval kata's daemon delivers a native job at.
const nativeMinInterval = 60

// nativeChildTitleMax is how long a native job's child title may be: kata appends " — " and a 30-character stamp to it and
// bounds the whole at 1024 characters.
const nativeChildTitleMax = 991

var nativeJobKind = jobKind{
	id: "native", label: KindRecurringIssue,
	triggers: []cronjob.TriggerKind{cronjob.TriggerCron, cronjob.TriggerInterval},
	owns:     CronJob.Native,
	shown: func(f JobFormState, name Field) bool {
		switch name {
		case JobFieldParent:
			return !f.Change
		case JobFieldGrace:
			return f.Catchup == CatchupSkip
		}
		return slices.Contains([]Field{JobFieldTitle, JobFieldBody, JobFieldRecipient, JobFieldMessage, JobFieldCatchup}, name)
	},
	load: func(f *JobFormState, job CronJob) {
		d := job.Definition
		if job.Parent != nil && job.Parent.ShortID != "" {
			f.Parent = job.Parent.ShortID
		} else {
			f.Parent = d.Issue.ParentUID
		}
		f.Title, f.Body = d.Issue.Title, foldBody(d.Issue.Body)
		if d.Action.Recipient != recipientDefault {
			f.Recipient = d.Action.Recipient
		}
		f.Message, f.Catchup = d.Action.Message, d.Catchup
		f.Grace = positiveText(d.GraceSeconds)
	},
	checkTrigger: func(t cronjob.Trigger) error {
		if t.Kind == cronjob.TriggerInterval && t.IntervalSeconds < nativeMinInterval {
			return fieldError(JobFieldInterval, "must be at least %d seconds.", nativeMinInterval)
		}
		return nil
	},
	build: func(f JobFormState) (cronjob.Definition, string, error) {
		def := cronjob.Definition{Overlap: "allow", Catchup: f.Catchup, Action: cronjob.Action{Kind: cronjob.ActionNotify, Recipient: recipientDefault}}
		policy := cronjob.IssuePolicy{Kind: cronjob.IssuePerRun}
		parentRef := ""
		if f.Change {
			policy.ParentUID = f.Opened.Definition.Issue.ParentUID
		} else if parentRef = strings.TrimPrefix(strings.TrimSpace(f.Parent), "#"); parentRef == "" {
			return def, "", fieldError(JobFieldParent, "name the Issue the children hang from, by its short id.")
		}
		if policy.Title = strings.TrimSpace(f.Title); policy.Title == "" {
			return def, "", fieldError(JobFieldTitle, "must not be blank.")
		} else if utf8.RuneCountInString(policy.Title) > nativeChildTitleMax {
			return def, "", fieldError(JobFieldTitle, "at most %d characters.", nativeChildTitleMax)
		}
		policy.Body = savedBody(f, f.Opened.Definition.Issue)
		if err := notification(f, &def, false); err != nil {
			return def, "", err
		}
		if f.Catchup == CatchupSkip {
			grace, err := strconv.ParseInt(strings.TrimSpace(f.Grace), 10, 64)
			if err != nil || grace <= 0 {
				return def, "", fieldError(JobFieldGrace, "skip needs a whole number of seconds, 1 or more.")
			}
			def.GraceSeconds = grace
		}
		def.Issue = &policy
		return def, parentRef, nil
	},
}

// recipientDefault is the inbox recipient that reads the parent's owner at delivery, else its author.
const recipientDefault = "current-owner-or-author"

// exactRecipient is kata's rule for an inbox address: at most 128 bytes, an actor or actor/teammate with no empty part, space
// or control character.
func exactRecipient(s string) bool {
	if s == "" || len(s) > 128 || strings.Count(s, "/") > 1 || !utf8.ValidString(s) {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" {
			return false
		}
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

var cronJobTrigger = jobTrigger{
	id: cronjob.TriggerCron, label: "Cron expression", fields: []Field{JobFieldPreset, JobFieldCron, JobFieldZone},
	load: func(f *JobFormState, t cronjob.Trigger) { f.Zone, f.Cron = cronjob.Zone(t.Cron, t.Timezone) },
	build: func(f JobFormState) (cronjob.Trigger, error) {
		expression := strings.TrimSpace(f.Cron)
		zone, err := triggerZone(strings.TrimSpace(f.Zone))
		if err != nil {
			return cronjob.Trigger{}, err
		}
		switch {
		case expression == "":
			return cronjob.Trigger{}, fieldError(JobFieldCron, "enter 5 fields like 0 9 * * 1-5, or a descriptor like @daily.")
		case strings.HasPrefix(expression, "TZ=") || strings.HasPrefix(expression, "CRON_TZ="):
			return cronjob.Trigger{}, prefixedCronError(expression, zone, f.kind().id == nativeJobKind.id)
		case strings.HasPrefix(expression, "@every"):
			return cronjob.Trigger{}, fieldError(JobFieldCron, "use the Interval trigger instead of @every.")
		}
		t := cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: expression, Timezone: zone}
		if _, err := cronjob.Cron(t.Cron, t.Timezone, time.Time{}); err != nil {
			return cronjob.Trigger{}, cronExpressionError(expression, err)
		}
		return t, nil
	},
}

// triggerZone is the Time zone field's zone, UTC when blank, or the refusal of one that is not an IANA name. kata checks the
// trigger's zone before it reads the expression.
func triggerZone(field string) (string, error) {
	if field == "" {
		return "UTC", nil
	}
	if _, err := time.LoadLocation(field); err != nil || field == localZone {
		return "", fieldError(JobFieldZone, "unknown time zone %q; use an IANA name like Europe/Berlin or UTC.", field)
	}
	return field, nil
}

// prefixedCronError is the refusal of an expression that opens with a TZ= or CRON_TZ= prefix, in kata's order after the Time zone
// field's own validity: the prefix's zone, which the card never accepts as Local, and whether the expression ever fires, in
// kata's words, which do not depend on the zone. kata runs an adapter job in the prefix's zone, so a prefix that disagrees with
// the Time zone field is no conflict there; a native job's must agree with it, and kata's refusal is worded as 0.18.0 did. The
// card still keeps the zone in its own field. zone is the Time zone field's, already checked.
func prefixedCronError(expression, zone string, native bool) error {
	if cronjob.Directive(expression) == localZone {
		return fieldError(JobFieldCron, "%q: unknown time zone %q.", expression, localZone)
	}
	if _, err := cronjob.Cron(expression, "", time.Time{}); err != nil {
		return cronExpressionError(expression, err)
	}
	if native {
		if err := cronjob.NativeZoneConflict(expression, zone); err != nil {
			return fieldError(JobFieldCron, "%q: %s.", expression, err)
		}
	}
	return fieldError(JobFieldCron, "put the zone in the Time zone field, not in a TZ= prefix.")
}

// cronExpressionError words a refusal of a cron expression: a zone that does not load, kata's own reason when it never fires or
// already carries a hint for the syntax, else why it does not parse with the card's own advice.
func cronExpressionError(expression string, err error) error {
	zone, isZone := errors.AsType[*cronjob.ZoneError](err)
	parse, isParse := errors.AsType[*cronjob.ExpressionError](err)
	switch {
	case isZone:
		return fieldError(JobFieldCron, "%q: %s.", expression, zone)
	case !isParse:
		return fieldError(JobFieldCron, "%q: %s.", expression, err)
	case parse.Hinted:
		return fieldError(JobFieldCron, "%q: %s.", expression, parse.Detail)
	}
	return fieldError(JobFieldCron, "%q is not a valid expression (%s); use 5 fields like 0 9 * * 1-5, or a descriptor like @daily.", expression, parse.Detail)
}

var intervalJobTrigger = jobTrigger{
	id: cronjob.TriggerInterval, label: "Interval", fields: []Field{JobFieldInterval},
	load: func(f *JobFormState, t cronjob.Trigger) { f.Interval = strconv.FormatInt(t.IntervalSeconds, 10) },
	build: func(f JobFormState) (cronjob.Trigger, error) {
		text := strings.TrimSpace(f.Interval)
		seconds, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			d, durationErr := time.ParseDuration(text)
			if durationErr != nil || d%time.Second != 0 {
				return cronjob.Trigger{}, fieldError(JobFieldInterval, "enter a whole number of seconds, or a duration like 15m or 2h.")
			}
			seconds = int64(d / time.Second)
		}
		switch {
		case seconds <= 0:
			return cronjob.Trigger{}, fieldError(JobFieldInterval, "must be positive.")
		case seconds > maxJobSeconds:
			return cronjob.Trigger{}, fieldError(JobFieldInterval, "is longer than kata accepts.")
		}
		return cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: seconds}, nil
	},
}

// JobFormState is the Job card. The text fields hold what was typed and the card reads them into a definition only when it
// saves or previews, so every message comes from one place.
type JobFormState struct {
	formCard
	ProjectID int64
	// UID is the job's: for a new one the card minted it, so every send of the create is the same create.
	UID string
	// Change says the card edits Opened, the job as it was read, instead of making a new one. Its definition_event_uid is the
	// guard of the save.
	Change bool
	Opened CronJob
	// Conflict is the newer job a save found: nothing was written, the draft stays, and the card asks what to do.
	Conflict *CronJob
	// Kind and Trigger are the ids of the kind and the trigger of the job.
	Kind                                                       string
	Trigger                                                    cronjob.TriggerKind
	Name, Cron, Zone, Interval, Parent, Title, Body, Recipient string
	Message, Grace                                             string
	// At is a once trigger's instant, Issue the Issue an Issue-date trigger fires on or an existing-Issue policy names (kata makes
	// them one Issue for a job that executes), Report the Issue a notify job with an Issue-date trigger notifies about instead
	// of the trigger's own, Lead the deadline lead.
	At, Issue, Report, Lead string
	// Prompt, Workflow (a uid), Profile, Checkout and Secrets are an execute job's; Secrets is "ENV=source" pairs.
	Prompt, Workflow, Profile, Checkout, Secrets string
	// Adapter is the job's options.adapter: the adapter that runs it, blank when the job names none.
	Adapter string
	// Policy is the Issue policy's kind, Scheduled and DeadlineOffset the per-run Issue's date offsets, Timeout the run's limit.
	Policy                             string
	Scheduled, DeadlineOffset, Timeout string
	Overlap, Catchup                   string
	Enabled                            bool
	// Worker is what this machine's worker config offers; Workflows the Project's workflows, WorkflowsRead says they have been
	// read, and WorkflowsErr is why a read failed.
	// validating is the save kata is checking before it is sent; notes are kata's notes on the definition it accepted, which the
	// saved notice carries.
	validating    *SaveJobCmd
	notes         string
	Worker        WorkerPickers
	Workflows     []Workflow
	WorkflowsRead bool
	WorkflowsErr  error
}

func (f JobFormState) kind() jobKind {
	for _, k := range jobKinds {
		if k.id == f.Kind {
			return k
		}
	}
	return jobKinds[0]
}

func (f JobFormState) trigger() jobTrigger {
	for _, t := range jobTriggers {
		if t.id == f.Trigger {
			return t
		}
	}
	return jobTriggers[0]
}

func (f JobFormState) InTrigger(name Field) bool { return slices.Contains(f.trigger().fields, name) }

func (f JobFormState) Shows(name Field) bool {
	switch name {
	case JobFieldKind, JobFieldName, JobFieldTrigger, JobFieldEnabled:
		return true
	}
	return f.kind().shown(f, name) || slices.Contains(f.trigger().fields, name)
}

// jobTable declares the Job card's fields, in tab order: the fields of every kind and trigger. Which of them apply to the
// card as it stands is Shows; tab skips the others.
var jobTable = fieldTable[JobFormState]{
	form:   func(m *Model) *JobFormState { return &m.JobForm },
	busy:   func(f JobFormState) bool { return f.Saving || f.Conflict != nil },
	hidden: func(m Model, name Field) bool { return !m.JobForm.Shows(name) },
	fields: []formField[JobFormState]{
		jobChoiceField(JobFieldKind),
		textField(JobFieldName, func(f *JobFormState) *string { return &f.Name }),
		jobChoiceField(JobFieldTrigger),
		jobChoiceField(JobFieldPreset),
		textField(JobFieldCron, func(f *JobFormState) *string { return &f.Cron }),
		textField(JobFieldZone, func(f *JobFormState) *string { return &f.Zone }),
		textField(JobFieldInterval, func(f *JobFormState) *string { return &f.Interval }),
		textField(JobFieldAt, func(f *JobFormState) *string { return &f.At }),
		textField(JobFieldIssue, func(f *JobFormState) *string { return &f.Issue }),
		textField(JobFieldReport, func(f *JobFormState) *string { return &f.Report }),
		textField(JobFieldLead, func(f *JobFormState) *string { return &f.Lead }),
		textField(JobFieldParent, func(f *JobFormState) *string { return &f.Parent }),
		textField(JobFieldPrompt, func(f *JobFormState) *string { return &f.Prompt }),
		jobChoiceField(JobFieldWorkflow),
		textField(JobFieldProfile, func(f *JobFormState) *string { return &f.Profile }),
		jobChoiceField(JobFieldProfilePick),
		textField(JobFieldCheckout, func(f *JobFormState) *string { return &f.Checkout }),
		jobChoiceField(JobFieldCheckoutPick),
		textField(JobFieldSecrets, func(f *JobFormState) *string { return &f.Secrets }),
		textField(JobFieldAdapter, func(f *JobFormState) *string { return &f.Adapter }),
		jobChoiceField(JobFieldPolicy),
		textField(JobFieldTitle, func(f *JobFormState) *string { return &f.Title }),
		textField(JobFieldBody, func(f *JobFormState) *string { return &f.Body }),
		textField(JobFieldScheduled, func(f *JobFormState) *string { return &f.Scheduled }),
		textField(JobFieldDeadline, func(f *JobFormState) *string { return &f.DeadlineOffset }),
		textField(JobFieldRecipient, func(f *JobFormState) *string { return &f.Recipient }),
		textField(JobFieldMessage, func(f *JobFormState) *string { return &f.Message }),
		jobChoiceField(JobFieldOverlap),
		textField(JobFieldTimeout, func(f *JobFormState) *string { return &f.Timeout }),
		jobChoiceField(JobFieldCatchup),
		textField(JobFieldGrace, func(f *JobFormState) *string { return &f.Grace }),
		yesNoField(JobFieldEnabled, func(f *JobFormState) *bool { return &f.Enabled }),
	},
}

func (f JobFormState) Text(name Field) string { return jobTable.value(f, name) }

type JobChoice struct {
	Label  string
	Chosen bool
}

// kinds are the kinds the card offers: all of them for a new job, and for one that exists those of its own class, since kata
// keeps a native job native and an adapter job an adapter's.
func (f JobFormState) kinds() []jobKind {
	if !f.Change {
		return jobKinds
	}
	native := f.Opened.Native()
	return slices.DeleteFunc(slices.Clone(jobKinds), func(k jobKind) bool { return (k.id == nativeJobKind.id) != native })
}

type jobOption struct{ value, label string }

func (f *JobFormState) optionValue(name Field) *string {
	switch name {
	case JobFieldWorkflow:
		return &f.Workflow
	case JobFieldProfilePick:
		return &f.Profile
	case JobFieldCheckoutPick:
		return &f.Checkout
	case JobFieldPolicy:
		return &f.Policy
	case JobFieldOverlap:
		return &f.Overlap
	case JobFieldCatchup:
		return &f.Catchup
	}
	return nil
}

// options are the choices of the option-valued field called name. A value the card holds that its list does not offer (a profile
// the worker's config lost, a workflow that is archived) is listed last, marked, so the card shows what it holds.
func (f JobFormState) options(name Field) []jobOption {
	var opts []jobOption
	switch name {
	case JobFieldWorkflow:
		for _, w := range f.Workflows {
			if !w.Archived {
				opts = append(opts, jobOption{w.UID, w.Name})
			}
		}
	case JobFieldProfilePick:
		opts = []jobOption{{"", "Worker default"}}
		for _, p := range f.Worker.Profiles {
			opts = append(opts, jobOption{p, p})
		}
	case JobFieldCheckoutPick:
		opts = []jobOption{{"", "None"}}
		for _, c := range f.Worker.Checkouts {
			opts = append(opts, jobOption{c, c})
		}
	case JobFieldPreset:
		for _, p := range jobPresets {
			opts = append(opts, jobOption{p.expression, p.label})
		}
	case JobFieldPolicy:
		opts = []jobOption{{string(cronjob.IssuePerRun), "A new Issue per run"}, {string(cronjob.IssueExisting), "An existing Issue"}}
	case JobFieldOverlap:
		for _, o := range jobOverlaps {
			opts = append(opts, jobOption{o.id, o.label})
		}
	case JobFieldCatchup:
		for _, c := range jobCatchups {
			opts = append(opts, jobOption{c.id, c.label})
		}
	}
	if held := f.optionValue(name); held != nil && *held != "" && !slices.ContainsFunc(opts, func(o jobOption) bool { return o.value == *held }) {
		switch {
		case name != JobFieldWorkflow:
			opts = append(opts, jobOption{*held, *held + " (not available)"})
		case f.WorkflowsRead:
			opts = append(opts, jobOption{*held, *held + " (no such workflow)"})
		}
	}
	return opts
}

// jobPresets are the cron expressions the Preset field offers. The first, Custom, has no expression: it stands for whatever the
// Cron expression field holds that no other preset names.
var jobPresets = []struct{ label, expression string }{
	{"Custom", ""},
	{"Hourly", "0 * * * *"},
	{"Daily 09:00", "0 9 * * *"},
	{"Weekdays 09:00", "0 9 * * 1-5"},
	{"Mondays 09:00", "0 9 * * 1"},
	{"Fridays 17:00", "0 17 * * 5"},
}

// presetValue is the expression of the preset the Cron expression field holds, empty (Custom) when it holds none. The Preset
// field has no state of its own: picking a preset writes the expression.
func (f JobFormState) presetValue() string {
	expression := strings.TrimSpace(f.Cron)
	for _, p := range jobPresets[1:] {
		if p.expression == expression {
			return expression
		}
	}
	return ""
}

func (f JobFormState) JobChoices(name Field) []JobChoice {
	var choices []JobChoice
	switch name {
	case JobFieldKind:
		for _, k := range f.kinds() {
			choices = append(choices, JobChoice{k.label, k.id == f.Kind})
		}
	case JobFieldTrigger:
		for _, id := range f.kind().triggers {
			choices = append(choices, JobChoice{jobTriggerOf(id).label, id == f.Trigger})
		}
	case JobFieldPreset:
		held := f.presetValue()
		for _, o := range f.options(name) {
			choices = append(choices, JobChoice{o.label, o.value == held})
		}
	default:
		held := f.optionValue(name)
		for _, o := range f.options(name) {
			choices = append(choices, JobChoice{o.label, held != nil && o.value == *held})
		}
	}
	return choices
}

func (f JobFormState) policyKind() cronjob.IssuePolicyKind { return cronjob.IssuePolicyKind(f.Policy) }

func jobTriggerOf(id cronjob.TriggerKind) jobTrigger {
	for _, t := range jobTriggers {
		if t.id == id {
			return t
		}
	}
	return jobTriggers[0]
}

// jobPick gives the choice field called name its choice at index i; an index out of range changes nothing. It says whether
// the index named a choice.
func jobPick(f *JobFormState, name Field, i int) bool {
	if i < 0 || i >= len(f.JobChoices(name)) {
		return false
	}
	switch name {
	case JobFieldKind:
		f.Kind = f.kinds()[i].id
		if !slices.Contains(f.kind().triggers, f.Trigger) {
			f.Trigger = f.kind().triggers[0]
		}
	case JobFieldTrigger:
		f.Trigger = f.kind().triggers[i]
	case JobFieldPreset:
		if expression := f.options(name)[i].value; expression != "" {
			f.Cron = expression
		}
	default:
		if held := f.optionValue(name); held != nil {
			*held = f.options(name)[i].value
		}
	}
	return true
}

func jobStep(f *JobFormState, name Field, back bool) {
	choices := f.JobChoices(name)
	if len(choices) == 0 {
		return
	}
	at := slices.IndexFunc(choices, func(c JobChoice) bool { return c.Chosen })
	next := cycleIndex(at, len(choices), back)
	if name == JobFieldPreset && at >= 1 && next == 0 {
		// Stepping off a named preset skips Custom, which picks nothing and would hold the field there.
		next = cycleIndex(next, len(choices), back)
	}
	jobPick(f, name, next)
}

func jobChoiceField(name Field) formField[JobFormState] {
	field := choiceField(name,
		func(f *JobFormState, back bool) { jobStep(f, name, back) },
		func(f *JobFormState, i int) bool { return jobPick(f, name, i) })
	field.empty = func(f *JobFormState) bool { return len(f.JobChoices(name)) == 0 }
	return field.holding(func(f *JobFormState) any {
		switch name {
		case JobFieldKind:
			return f.Kind
		case JobFieldTrigger:
			return f.Trigger
		case JobFieldPreset:
			return f.presetValue()
		}
		if held := f.optionValue(name); held != nil {
			return *held
		}
		return nil
	})
}

// blankJobForm is an open card on the first field with every field at its default: a cron trigger of every day at nine in UTC,
// an hourly interval, catching up with the latest missed run.
func blankJobForm(projectID int64, uid string, kind string, trigger cronjob.TriggerKind) JobFormState {
	return JobFormState{formCard: formCard{Open: true, Field: JobFieldName}, ProjectID: projectID, UID: uid, Kind: kind, Trigger: trigger,
		Cron: "0 9 * * *", Zone: "UTC", Interval: "3600", Catchup: CatchupLatest, Policy: string(cronjob.IssuePerRun), Overlap: "forbid"}
}

// newJobForm is the card for a job that does not exist yet: a native job running every day at nine in the Pane's zone,
// catching up with the latest missed run. parent is the reference of its parent Issue, blank when the user names it. Its
// pickers are asked for: this machine's worker config and the Project's workflows.
func newJobForm(m Model, projectID int64, parent string) (Model, []Cmd) {
	m, uid := m.jobUID()
	zone := m.Calendar.Zone()
	if zone == "Local" || zone == "" {
		zone = "UTC"
	}
	k := jobKinds[0]
	f := blankJobForm(projectID, uid, k.id, k.triggers[0])
	f.Zone, f.Parent, f.Enabled, f.Adapter = zone, parent, true, cronjob.AdapterName
	m.JobForm = f
	return m, jobChoiceCmds(m, projectID)
}

// changeJobForm is the card for job, prefilled from it; false when no kind of the card can edit it.
func changeJobForm(projectID int64, job CronJob) (JobFormState, bool) {
	for _, k := range jobKinds {
		if !k.owns(job) {
			continue
		}
		f := blankJobForm(projectID, job.UID, k.id, job.Definition.Trigger.Kind)
		f.Change, f.Opened, f.Name, f.Enabled = true, job, job.Name, job.Definition.Enabled
		if !slices.Contains(k.triggers, f.Trigger) {
			return JobFormState{}, false
		}
		jobTriggerOf(f.Trigger).load(&f, job.Definition.Trigger)
		k.load(&f, job)
		return f, true
	}
	return JobFormState{}, false
}

func openNewJob(m Model) (Model, []Cmd) {
	switch {
	case !m.OnJobs() || m.Jobs.ProjectID == 0:
		return m, nil
	case m.Stale:
		return refuse(m, Cannot("create", "a job", ErrDisconnected))
	case m.Jobs.ProjectArchived:
		return refuse(m, Refused("create", "a job", "this Project is archived"))
	}
	return newJobForm(m, m.Jobs.ProjectID, "")
}

func openIssueJob(m Model) (Model, []Cmd) {
	issue := m.fieldIssue()
	switch {
	case m.Stale:
		return refuse(m, Cannot("create", "a job", ErrDisconnected))
	case issue == nil:
		return m, nil
	}
	return newJobForm(m, issue.ProjectID, cmp.Or(issue.ShortID, issue.UID))
}

func openEditJob(m Model) (Model, []Cmd) {
	m, job, ok := writableJob(m)
	if !ok {
		return m, nil
	}
	if job.Archived() {
		return refuse(m, Refused("edit", "the job", "it is archived; restore it first"))
	}
	f, editable := changeJobForm(m.Jobs.ProjectID, job)
	if !editable {
		return refuse(m, Cannot("edit", "the job", fmt.Errorf("the card does not edit a %s job that runs %s", job.Kind(), jobTriggerWords(job.Job))))
	}
	m.JobForm = f
	return m, jobChoiceCmds(m, m.Jobs.ProjectID)
}

// buildTrigger reads the card's trigger and checks it against the kind's limits.
func (f JobFormState) buildTrigger() (cronjob.Trigger, error) {
	t, err := f.trigger().build(f)
	if err != nil {
		return cronjob.Trigger{}, err
	}
	if opened := f.Opened.Definition.Trigger; f.Change && t.Timezone == "" && opened.Kind == t.Kind {
		t.Timezone = opened.Timezone // a zone the card has no field for stays as it was
	}
	return t, f.kind().checkTrigger(t)
}

// JobTerms is what the card sends once it reads clean. IssueRef is the reference of the Issue the trigger or the policy names and
// ReportRef that of a notify job's own Issue when its trigger fires on another's date, which the gateway turns into uids;
// ParentRef is the same for a native job's parent.
type JobTerms struct {
	Name       string
	Definition cronjob.Definition
	ParentRef  string
	IssueRef   string
	ReportRef  string
}

func (f JobFormState) issueRef() string {
	return strings.TrimPrefix(strings.TrimSpace(f.Issue), "#")
}

func (f JobFormState) reportRef() string {
	return strings.TrimPrefix(strings.TrimSpace(f.Report), "#")
}

// terms reads the card into the terms it would send, or says what is wrong with it, naming the field. Nothing leaves the card
// until it reads clean.
func (f JobFormState) terms() (JobTerms, error) {
	name := strings.TrimSpace(f.Name)
	switch {
	case name == "":
		return JobTerms{}, fieldError(JobFieldName, "must not be blank.")
	case len(name) > 256:
		return JobTerms{}, fieldError(JobFieldName, "at most 256 bytes.")
	}
	trigger, err := f.buildTrigger()
	if err != nil {
		return JobTerms{}, err
	}
	if DateTrigger(trigger.Kind) && f.issueRef() == "" {
		return JobTerms{}, fieldError(JobFieldIssue, "name the Issue whose %s fires this job, by its short id.", dateName(trigger.Kind))
	}
	def, parentRef, err := f.kind().build(f)
	if err != nil {
		return JobTerms{}, err
	}
	def.Enabled, def.Trigger = f.Enabled, trigger
	terms := JobTerms{Name: name, Definition: def, ParentRef: parentRef}
	if DateTrigger(trigger.Kind) || (def.Issue != nil && def.Issue.Kind == cronjob.IssueExisting) {
		terms.IssueRef = f.issueRef()
	}
	if def.Issue != nil && DateTrigger(trigger.Kind) {
		terms.ReportRef = f.reportRef()
	}
	return terms, nil
}

// JobPreview is the schedule under the trigger: in words and the next runs, or why neither can be told yet. Note says why a
// trigger that has words lists no runs.
type JobPreview struct {
	Words string
	Runs  []string
	Note  string
	Err   error
}

const previewRuns = 3

// Preview reads the trigger as it stands. A job's interval counts from its anchor: the creation instant, which for a job that
// does not exist yet is as good as now. An existing job whose anchor is not known lists no runs, as the Cron job module has it.
func (f JobFormState) Preview(cal PaneCalendar, now time.Time) JobPreview {
	t, err := f.buildTrigger()
	if err != nil {
		return JobPreview{Err: err}
	}
	preview := JobPreview{Words: triggerWords(t)}
	switch t.Kind {
	case cronjob.TriggerCron, cronjob.TriggerInterval:
		job, anchor := f.previewJob(t, now)
		schedule, ok := job.Schedule(anchor)
		if ok {
			preview.Runs = listRuns(schedule, now, cal)
		} else {
			preview.Note = "Next runs are unknown until its start point is known."
		}
	case cronjob.TriggerOnce:
		preview.Runs = onceRuns(t, now, cal)
	}
	return preview
}

// previewJob is the job the card describes, for its schedule: an existing job as it was read, with the trigger as typed, and a
// new one created now, of the native kind when the card says so, with its delivery anchor now. It returns the delivery anchor
// Job.Schedule is given.
func (f JobFormState) previewJob(t cronjob.Trigger, now time.Time) (cronjob.Job, time.Time) {
	if f.Change {
		job := f.Opened.Job
		job.Definition.Trigger = t
		return job, f.Opened.deliveryAnchor()
	}
	if f.kind().id == nativeJobKind.id {
		return cronjob.NewNative(now, t), now
	}
	return cronjob.Job{CreatedAt: now, Definition: cronjob.Definition{Trigger: t}}, now
}

// runClock is at in the Pane calendar's zone, or in loc when the schedule has its own: the time only when it is today there,
// the date and time otherwise, with no weekday and no zone letters (the words of a schedule name its zone once).
func runClock(cal PaneCalendar, loc *time.Location, at, now time.Time) string {
	if loc != nil {
		cal.loc = loc
	}
	return cal.Read(at, now)
}

// listRuns steps a schedule from now for the next previewRuns instants, each shown in the schedule's own zone, or in the Pane
// calendar's when it has none.
func listRuns(schedule cronjob.Schedule, now time.Time, cal PaneCalendar) []string {
	var loc *time.Location
	if zone, ok := schedule.Zone(); ok {
		loc = zone
	}
	var runs []string
	for next := schedule.Next(now); len(runs) < previewRuns && !next.IsZero(); next = schedule.Next(next) {
		runs = append(runs, runClock(cal, loc, next, now))
	}
	return runs
}

// onceRuns is the single run of a once trigger still ahead, in the Pane calendar's zone.
func onceRuns(t cronjob.Trigger, now time.Time, cal PaneCalendar) []string {
	if at, err := time.Parse(time.RFC3339, t.At); err == nil && at.After(now) {
		return []string{runClock(cal, nil, at, now)}
	}
	return nil
}

// NextRuns is the inspector's answer to when the job runs next: the next runs, or the reason there are none. A job that is not
// running, a manual trigger and a trigger whose runs can't be told each say so.
func (m Model) NextRuns(job CronJob, now time.Time) (runs []string, reason string) {
	switch pause := m.JobPause(job); pause {
	case NotPaused:
	case PauseParentClosed:
		return nil, "none while the parent is closed"
	case PauseDisabled:
		return nil, "none while paused"
	case PauseFailedRuns:
		return nil, "none until the worker's pause is resumed"
	default:
		return nil, "none while " + string(pause)
	}
	t := job.Definition.Trigger
	switch t.Kind {
	case cronjob.TriggerManual:
		return nil, "" // the Schedule row says "on demand"
	case cronjob.TriggerIssueScheduled, cronjob.TriggerIssueDeadline:
		return nil, "unavailable: follows the Issue's date"
	}
	if jobInDaemonZone(job.Job) {
		return nil, "runs " + daemonZoneWords
	}
	if t.Kind == cronjob.TriggerOnce {
		runs = onceRuns(t, now, m.Calendar)
	} else {
		// The job's own schedule: an adapter job's @every and interval count from its creation, as the list row's do.
		schedule, ok := job.schedule()
		if !ok {
			return nil, "unavailable"
		}
		runs = listRuns(schedule, now, m.Calendar)
	}
	if len(runs) == 0 {
		return nil, "none"
	}
	return runs, ""
}

// submitJob is the card's save: the terms that read clean go out as one write, and anything else stays in the card.
func submitJob(m Model) (Model, []Cmd) {
	f := &m.JobForm
	if !f.Open || f.Saving || f.Conflict != nil {
		return m, nil
	}
	if m.Stale {
		f.Err = ErrDisconnected
		return m, nil
	}
	terms, err := f.terms()
	if err != nil {
		f.Err = err
		if bad, ok := errors.AsType[jobFieldError](err); ok && f.Shows(bad.field) {
			f.Field = bad.field
		}
		return m, nil
	}
	cmd := SaveJobCmd{Connection: m.Connection, Workspace: m.Workspace, ProjectID: f.ProjectID, Actor: m.Actor, UID: f.UID, Name: terms.Name, Definition: terms.Definition, ParentRef: terms.ParentRef, IssueRef: terms.IssueRef, ReportRef: terms.ReportRef}
	if f.Change {
		cmd.ExpectedEventUID = f.Opened.DefinitionEventUID
	}
	if kataversion.Base(m.Daemon.Version) != "" && !DaemonOlderThan(m.Daemon.Version, jobValidateFloor) {
		// Kata checks the definition first; its answer sends the save (see jobValidated).
		f.Saving, f.Err, f.notes = true, nil, ""
		save := cmd
		f.validating = &save
		return m, []Cmd{ValidateJob{Workspace: m.Workspace, ProjectID: f.ProjectID, Name: cmd.Name, UID: cmd.UID, ExpectedEventUID: cmd.ExpectedEventUID,
			Definition: cmd.Definition, ParentRef: cmd.ParentRef, IssueRef: cmd.IssueRef, ReportRef: cmd.ReportRef}}
	}
	return sendJobCard(m, cmd)
}

// sendJobCard sends the card's save: a resume of a paused job asks about a Backfill first, like p does.
func sendJobCard(m Model, cmd SaveJobCmd) (Model, []Cmd) {
	f := &m.JobForm
	if f.Change {
		cmd.ExpectedEventUID = f.Opened.DefinitionEventUID
		if !f.Opened.Definition.Enabled && cmd.Definition.Enabled && parentOpen(f.Opened) {
			// Turning a paused job on is a resume: it asks about a Backfill first, like p does.
			resumed := f.Opened
			resumed.Definition = cmd.Definition
			if asked, ok := m.askBackfill(BackfillSave, Issue{}, resumed); ok {
				asked.Backfill.Save = &cmd
				return asked, nil
			}
		}
	}
	f.Saving, f.Err = true, nil
	return m, []Cmd{cmd}
}

// jobFormKey is one key for the Job card on top. Left, right and space move through a choice field's choices, and in a text
// field space is typed.
func jobFormKey(m Model, msg KeyMsg) (Model, []Cmd) {
	f := &m.JobForm
	if f.Saving {
		return m, nil
	}
	if f.Conflict != nil {
		return answerJobConflict(m, msg)
	}
	binding, bound := LookupBindingForMode(msg.Chord, ModeJobForm)
	field := jobTable.textAt(f, f.Field)
	switch {
	case bound && binding.Action == JobCancel:
		f.Open = false
	case bound && binding.Action == JobSave:
		return submitJob(m)
	case field == nil && bound && binding.Action == InputSpace:
		jobTable.stepFocused(&m, false)
	case field != nil && f.Field == JobFieldPrompt && bound && binding.Action == JobNewline:
		f.insertPrompt(field, "\n")
	case field != nil && f.Field == JobFieldPrompt && !bound && strings.ContainsAny(msg.Text, "\r\n"):
		f.insertPrompt(field, normalizeLineBreaks(msg.Text)) // pasted lines stay lines
	case field != nil:
		var edited bool
		if bound && binding.Action == InputSpace {
			bound = false // a space in a text field is typed
		}
		if *field, edited = editText(*field, &f.Caret, f.Field, bound, msg); edited {
			f.Err = nil
		}
	}
	return m, nil
}

func (f *JobFormState) insertPrompt(field *string, text string) {
	runes := []rune(*field)
	at := len(runes) - f.Caret.back(f.Field, len(runes))
	*field = string(slices.Insert(runes, at, []rune(text)...))
	f.Caret, f.Err = Caret{f.Field, len(runes) - at}, nil
}

// answerJobConflict is one key while the card shows the newer job: overwrite saves the draft over it, take newer replaces the
// draft with it, discard closes the card, and any other key is swallowed.
func answerJobConflict(m Model, msg KeyMsg) (Model, []Cmd) {
	f := &m.JobForm
	binding, bound := LookupBindingForMode(msg.Chord, ModeJobConflict)
	if !bound {
		return m, nil
	}
	switch binding.Action {
	case JobOverwrite:
		f.Opened, f.Change, f.Conflict = *f.Conflict, true, nil
		return submitJob(m)
	case JobTakeNewer:
		if taken, ok := changeJobForm(f.ProjectID, *f.Conflict); ok {
			taken.Worker, taken.Workflows, taken.WorkflowsRead, taken.WorkflowsErr = f.Worker, f.Workflows, f.WorkflowsRead, f.WorkflowsErr
			*f = taken
		} else {
			f.Conflict, f.Err = nil, errors.New("the newer job cannot be edited in this card")
		}
	case JobDiscard:
		f.Open = false
	}
	return m, nil
}

func (m Model) JobConflictFacts() []JobFact {
	job := m.JobForm.Conflict
	if job == nil {
		return nil
	}
	var facts []JobFact
	add := func(label, value string) {
		if value != "" {
			facts = append(facts, JobFact{Label: label, Value: value})
		}
	}
	d := job.Definition
	add("Name", job.Name)
	add("State", jobState(m, *job))
	add("Schedule", triggerWords(d.Trigger))
	if d.Issue != nil {
		add("Child title", d.Issue.Title)
	}
	catchup := CatchupLabel(d.Catchup)
	if d.GraceSeconds > 0 {
		catchup += " · grace " + durationWords(d.GraceSeconds, false)
	}
	add("Catch up", catchup)
	add("Updated", m.Calendar.Stamp(job.UpdatedAt))
	return facts
}
