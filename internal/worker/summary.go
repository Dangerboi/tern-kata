package worker

import (
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

// Kata's own bounds on a structured summary (internal/cron/summary.go at v0.26).
const (
	maxSummarySteps        = 64
	maxSummaryStepMessage  = 4096
	maxSummaryUsageModel   = 128
	catchupAfter           = 120 * time.Second // kata derives "catchup" from a run that started this much after its occurrence
	summaryCurrency        = "USD"
	summaryStepCancelledBy = "cancelled by "
)

// summaryV2 is the structured evidence of a run's observation (kata's cron_run_summary_v2): why it ended as it did, what
// triggered it, what each step of its workflow did and what the model cost. message is the observation's own message,
// whose `reason:` first line stays for readers that predate the structured members.
func summaryV2(j *Journal, status cronjob.RunStatus, message string) *SummaryV2 {
	v := &SummaryV2{}
	v.Reason = structuredReason(message)
	switch {
	case j.Manual || strings.HasPrefix(j.OccurrenceKey, requestKey("")):
		v.Trigger = "request"
	case j.Occurrence.IsZero():
	case j.StartedAt.Sub(j.Occurrence) > catchupAfter:
		v.Trigger = "catchup"
	default:
		v.Trigger = "scheduled"
	}
	if j.Workflow != nil {
		v.Steps = summarySteps(j)
	}
	if status != cronjob.RunRunning {
		v.Usage = summaryUsage(j)
	}
	return v
}

// structuredReason is the code of a `reason: <code>` first line; the older "<code>: detail" shape is not one, since an
// agent's own final text can start that way.
func structuredReason(message string) string {
	if !strings.HasPrefix(message, "reason: ") {
		return ""
	}
	code, _ := cronjob.ReadReason(message)
	return code
}

func summarySteps(j *Journal) []SummaryStep {
	var steps []SummaryStep
	for _, st := range stepsOf(j) {
		if st.State == StepPending || len(steps) == maxSummarySteps {
			continue
		}
		s := SummaryStep{Key: st.Key, Status: summaryStepStatus(st), Attempts: st.Attempt, Message: summaryStepMessage(st.Summary), StartedAt: st.StartedAt, EndedAt: st.EndedAt}
		if st.ExitCode != nil && st.Signal == "" && !st.TimedOut {
			code := *st.ExitCode
			s.ExitCode = &code
		}
		if st.TimedOut {
			s.Reason = cronjob.ReasonTimeout
		}
		if !s.EndedAt.IsZero() && s.EndedAt.Before(s.StartedAt) {
			s.EndedAt = time.Time{}
		}
		steps = append(steps, s)
	}
	return steps
}

// summaryStepStatus is kata's step status for a journal step state: a failed step that ended by a person's cancel is
// cancelled, and a held one (whose state reads "held: <reason>") is unknown.
func summaryStepStatus(st StepDetail) string {
	switch st.State {
	case StepRunning, StepSucceeded, StepSkipped, "cancelled":
		return st.State
	case StepFailed:
		if strings.HasPrefix(st.Summary, summaryStepCancelledBy) {
			return "cancelled"
		}
		return StepFailed
	}
	return "unknown"
}

// summaryStepMessage is a step's summary as kata takes one: no NUL bytes, valid UTF-8, at most 4096 bytes.
func summaryStepMessage(s string) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
	if len(s) <= maxSummaryStepMessage {
		return s
	}
	s = s[:maxSummaryStepMessage]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// summaryUsage is what the run's model cost: the model of a prompt job's profile, or the one model every prompt step that ran
// used; none when a workflow's steps used several or none, since the cost is the whole run's.
func summaryUsage(j *Journal) *SummaryUsage {
	if j.PersistentAgent != "" || j.Workflow == nil && !j.Launched {
		return nil // a woken agent's model is unknown, and a run that never launched an agent used none
	}
	model := j.Profile.Model
	if j.Workflow != nil {
		model = ""
		for i, s := range j.Workflow.Steps {
			if s.Kind != cronjob.StepPrompt || i >= len(j.Steps) || j.Steps[i].Tries == 0 || s.Profile.Model == "" {
				continue
			}
			if model != "" && model != s.Profile.Model {
				return nil
			}
			model = s.Profile.Model
		}
	}
	if model == "" || len(model) > maxSummaryUsageModel || !utf8.ValidString(model) || strings.ContainsFunc(model, unicode.IsControl) {
		return nil
	}
	u := &SummaryUsage{Model: model}
	if j.Outcome != nil && j.Outcome.CostUSD != nil {
		micros := int64(math.Round(*j.Outcome.CostUSD * 1e6))
		u.CostMicros = &micros
	}
	return u
}
