// Package cronjobclient is the one translation from kata's generated client types into the values of package cronjob. Only the
// Daemon gateway and the Worker import it; the cronjob package itself, and so the model, never see a client type.
package cronjobclient

import (
	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

func Str(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func Int(n *int64) int64 {
	if n == nil {
		return 0
	}
	return *n
}

func Job(j g.CronJob) cronjob.Job {
	d := j.Definition
	def := cronjob.Definition{
		Enabled: d.Enabled,
		Trigger: cronjob.Trigger{
			Kind: cronjob.TriggerKind(d.Trigger.Kind), Cron: Str(d.Trigger.Cron), IntervalSeconds: Int(d.Trigger.IntervalSeconds),
			At: Str(d.Trigger.At), IssueUID: Str(d.Trigger.IssueUID), LeadSeconds: Int(d.Trigger.LeadSeconds), Timezone: Str(d.Trigger.Timezone),
		},
		Action: cronjob.Action{
			Kind: cronjob.ActionKind(d.Action.Kind), Message: Str(d.Action.Message), Recipient: Str(d.Action.Recipient),
			Prompt: Str(d.Action.Prompt), WorkflowUID: Str(d.Action.WorkflowUID),
		},
		Overlap: d.Overlap, Catchup: d.Catchup, GraceSeconds: Int(d.GraceSeconds), TimeoutSeconds: Int(d.TimeoutSeconds),
		CheckoutKey: Str(d.CheckoutKey), SecretRefs: d.SecretRefs, Options: d.Options,
	}
	def.Profile, _ = d.Options["profile"].(string)
	if i := d.Issue; i != nil {
		def.Issue = &cronjob.IssuePolicy{
			Kind: cronjob.IssuePolicyKind(i.Kind), UID: Str(i.UID), ParentUID: Str(i.ParentUID), Title: Str(i.Title), Body: Str(i.Body),
			ScheduledOffsetSeconds: i.ScheduledOffsetSeconds, DeadlineOffsetSeconds: i.DeadlineOffsetSeconds,
		}
	}
	return cronjob.Job{
		UID: j.UID, Name: j.Name, Author: j.Author, UpdatedBy: Str(j.UpdatedBy), Revision: j.Revision, DefinitionEventUID: j.DefinitionEventUID,
		ProjectID: j.ProjectID, CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt, DeletedAt: j.DeletedAt, Definition: def,
		Delivery: delivery(j.Delivery),
	}
}

// Run is kata's Run as the cronjob package holds it. A status kata adds later reads as cronjob.RunUnknown.
func Run(w g.CronRun) cronjob.Run {
	run := cronjob.Run{
		UID: w.UID, JobUID: Str(w.JobUID), DefinitionEventUID: Str(w.DefinitionEventUID),
		WorkflowUID: Str(w.WorkflowUID), WorkflowDefinitionEventUID: Str(w.WorkflowDefinitionEventUID),
		OccurrenceKey: Str(w.OccurrenceKey), IssueUID: Str(w.IssueUID),
		Actor: w.Actor, Teammate: Str(w.Teammate), ExecutorLabel: Str(w.ExecutorLabel),
		Status: cronjob.ReadRunStatus(w.Status), Summary: Str(w.Summary.Message),
		InputTokens: w.Summary.InputTokens, OutputTokens: w.Summary.OutputTokens,
		Revision: w.Revision, CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt, StartedAt: w.StartedAt, EndedAt: w.EndedAt,
	}
	if s := w.Staleness; s != nil && s.Stale {
		run.Stale, run.StaleAt = true, s.StaleAt
	}
	for _, s := range w.Summary.Sessions {
		run.Sessions = append(run.Sessions, cronjob.RunSession{Agent: s.Agent, SessionID: s.SessionID, Step: Str(s.Step)})
	}
	run.SessionsIncomplete = w.Summary.SessionsIncomplete != nil && *w.Summary.SessionsIncomplete
	run.SummaryReason, run.Trigger, run.LogRef = Str(w.Summary.Reason), Str(w.Summary.Trigger), Str(w.Summary.LogRef)
	for _, s := range w.Summary.Steps {
		run.Steps = append(run.Steps, cronjob.RunStep{
			Key: s.Key, Status: s.Status, Reason: Str(s.Reason), Message: Str(s.Message),
			StartedAt: Str(s.StartedAt), EndedAt: Str(s.EndedAt), Attempts: s.Attempts, ExitCode: s.ExitCode,
		})
	}
	if u := w.Summary.Usage; u != nil {
		run.Usage = &cronjob.RunUsage{
			Model: u.Model, Currency: Str(u.Currency),
			CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens, CostMicros: u.CostMicros,
		}
	}
	return run
}

// WorkflowDefinition is kata's Workflow definition as the cronjob package holds it, ready for cronjob.ValidateWorkflow.
// Options stay nil when kata sends none, so an absent value and an empty object read the same.
func WorkflowDefinition(d g.CronWorkflowDefinitionResponse) cronjob.WorkflowDefinition {
	out := cronjob.WorkflowDefinition{Version: d.Version, About: Str(d.About), Input: Str(d.Input), Options: options(d.Options), Steps: make([]cronjob.WorkflowStep, len(d.Steps))}
	for i, s := range d.Steps {
		out.Steps[i] = cronjob.WorkflowStep{
			Key: s.Key, Kind: cronjob.StepKind(s.Kind), Command: Str(s.Command), Argv: s.Argv, Prompt: Str(s.Prompt),
			After: s.After, Retries: s.Retries, Options: options(s.Options),
		}
	}
	return out
}

func options(m map[string]any) any {
	if m == nil {
		return nil
	}
	return m
}

func delivery(w *g.CronJobDelivery) *cronjob.Delivery {
	if w == nil {
		return nil
	}
	d := &cronjob.Delivery{State: cronjob.DeliveryState(w.State), Reason: Str(w.Reason), Error: Str(w.ErrorData), Authority: w.Authority}
	if w.Through != nil {
		d.Through = *w.Through
	}
	if w.NextDueAt != nil {
		d.NextDue = *w.NextDueAt
	}
	if p := w.Pending; p != nil {
		d.Pending, d.PendingMore = p.Count, p.More
	}
	if c := w.LastChild; c != nil {
		d.LastChild = &cronjob.DeliveryChild{UID: c.UID, ScheduledAt: c.ScheduledAt}
	}
	return d
}

// Dispatch is kata's dispatch explanation of a job as the cronjob package holds it.
func Dispatch(w g.CronDispatchExplanation) cronjob.Dispatch {
	d := cronjob.Dispatch{Reason: w.Gate.Reason, Detail: Str(w.Gate.Detail)}
	if w.ObservingSince != nil {
		d.ObservingSince = *w.ObservingSince
	}
	if l := w.Last; l != nil {
		d.Last = &cronjob.DispatchDecision{At: l.At, Reason: l.Reason, Delivered: l.Delivered, More: l.More}
	}
	if l := w.LastNonIdle; l != nil {
		d.LastNonIdle = &cronjob.DispatchDecision{At: l.At, Reason: l.Reason, Delivered: l.Delivered, More: l.More}
	}
	return d
}
