package data

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/cronjobclient"
	"github.com/Dangerboi/tern-kata/internal/model"
)

// kata's code for a write guarded on a definition_event_uid that has moved, whose error data carries the current job.
const cronConflict = "cron_conflict"

// SaveJob creates or replaces one Cron job. A create is a PUT to the uid the card minted, so a resend of one that already landed
// is no second job; a replace is guarded by the definition_event_uid the card read, which kata carries in the body. A guard that
// moved writes nothing and comes back as the current job in Changed.
func (c *Client) SaveJob(ctx context.Context, cmd model.SaveJobCmd) (model.JobWritten, error) {
	def, err := c.resolveJobRefs(ctx, cmd)
	if err != nil {
		return model.JobWritten{}, err
	}
	body := g.PutCronJobBody{Actor: &cmd.Actor, Name: cmd.Name, Definition: wireDefinition(def)}
	op := model.JobCreated
	if cmd.ExpectedEventUID != "" {
		body.ExpectedEventUID, op = &cmd.ExpectedEventUID, model.JobReplaced
	}
	response, err := c.ReplaceCronJobWithResponse(ctx, &g.ReplaceCronJobRequestOptions{
		PathParams: &g.ReplaceCronJobPath{ProjectID: cmd.ProjectID, CronUID: cmd.UID}, Body: &body,
	})
	parents := newParentReader(c, cmd.ProjectID)
	if err != nil {
		current, found, readErr := c.conflictingJob(ctx, cmd.ProjectID, cmd.UID, err, parents)
		switch {
		case readErr != nil:
			return model.JobWritten{}, readErr
		case !found:
			return model.JobWritten{}, daemonError(err)
		case op == model.JobCreated && current.Name == cmd.Name && reflect.DeepEqual(withoutEmptyMaps(current.Definition), withoutEmptyMaps(def)):
			return model.JobWritten{ProjectID: cmd.ProjectID, UID: cmd.UID, Op: op, Job: &current}, nil
		}
		return model.JobWritten{ProjectID: cmd.ProjectID, UID: cmd.UID, Changed: &current}, nil
	}
	return c.writtenJob(ctx, cmd.ProjectID, op, response.JSON200, parents)
}

// resolveJobRefs is the definition of cmd with the Issues its refs name resolved to the uids the definition holds.
func (c *Client) resolveJobRefs(ctx context.Context, cmd model.SaveJobCmd) (cronjob.Definition, error) {
	def := cmd.Definition
	if cmd.ParentRef != "" {
		parent, err := c.resolveIssue(ctx, cmd.ProjectID, cmd.ParentRef, "Parent")
		if err != nil {
			return cronjob.Definition{}, err
		}
		policy := cronjob.IssuePolicy{Kind: cronjob.IssuePerRun}
		if def.Issue != nil {
			policy = *def.Issue
		}
		policy.ParentUID = parent
		def.Issue = &policy
	}
	if cmd.IssueRef != "" {
		issue, err := c.resolveIssue(ctx, cmd.ProjectID, cmd.IssueRef, "Target Issue")
		if err != nil {
			return cronjob.Definition{}, err
		}
		def.Trigger.IssueUID = ""
		if model.DateTrigger(def.Trigger.Kind) {
			def.Trigger.IssueUID = issue
		}
		// Kata makes a job that executes report to the Issue its trigger fires on.
		reportTo(&def, issue)
	}
	if cmd.ReportRef != "" && def.Issue != nil && def.Issue.Kind == cronjob.IssueExisting {
		issue, err := c.resolveIssue(ctx, cmd.ProjectID, cmd.ReportRef, "Notified Issue")
		if err != nil {
			return cronjob.Definition{}, err
		}
		reportTo(&def, issue)
	}
	return def, nil
}

// reportTo points an IssueExisting policy of def at the Issue uid, on a copy so the card's definition is untouched. Any other
// policy is left as it is.
func reportTo(def *cronjob.Definition, uid string) {
	if def.Issue == nil || def.Issue.Kind != cronjob.IssueExisting {
		return
	}
	policy := *def.Issue
	policy.UID = uid
	def.Issue = &policy
}

// ValidateJob asks kata to check the definition the Job card would save, without writing it. Its errors name the stage that found
// them. The Issues the card names are resolved first, as a save does, so a mistaken ref is the answer's Err.
func (c *Client) ValidateJob(ctx context.Context, cmd model.ValidateJob) (model.JobValidated, error) {
	def, err := c.resolveJobRefs(ctx, model.SaveJobCmd{ProjectID: cmd.ProjectID, Definition: cmd.Definition, ParentRef: cmd.ParentRef, IssueRef: cmd.IssueRef, ReportRef: cmd.ReportRef})
	if err != nil {
		return model.JobValidated{}, err
	}
	raw, err := json.Marshal(wireDefinition(def))
	if err != nil {
		return model.JobValidated{}, err
	}
	body := &g.ValidateCronJobBody{Definition: raw, Name: &cmd.Name, UID: &cmd.UID}
	if cmd.ExpectedEventUID != "" {
		body.ExpectedEventUID = &cmd.ExpectedEventUID
	}
	response, err := c.ValidateCronJobWithResponse(ctx, &g.ValidateCronJobRequestOptions{PathParams: &g.ValidateCronJobPath{ProjectID: cmd.ProjectID}, Body: body})
	if err != nil {
		return model.JobValidated{}, daemonError(err)
	}
	result := response.JSON200
	validated := model.JobValidated{UID: cmd.UID, Valid: result.Valid}
	for _, e := range result.Errors {
		if e.Stage == "revision" && e.Code == cronConflict {
			// The job changed since the card opened, or a create that landed is sent again: the save's own handling answers that.
			validated.Conflict = true
			continue
		}
		validated.Errors = append(validated.Errors, e.Stage+": "+e.Message)
	}
	for _, w := range result.Warnings {
		validated.Warnings = append(validated.Warnings, w.Message)
	}
	if result.Schedule != nil && result.Schedule.Collisions != nil {
		for _, item := range result.Schedule.Collisions.Items {
			validated.Collisions += int(item.Occurrences * item.PeerCount)
		}
		// Skipped groups and a truncated list both leave runs uncounted.
		validated.CollisionsAtLeast = result.Schedule.Collisions.Truncated || result.Schedule.Collisions.Skipped > 0
	}
	return validated, nil
}

// ArchiveJob archives the job guarded on the definition_event_uid the Pane read, which kata sends as a DELETE with a body.
func (c *Client) ArchiveJob(ctx context.Context, cmd model.ArchiveJobCmd) (model.JobWritten, error) {
	response, err := c.ArchiveCronJobWithResponse(ctx, &g.ArchiveCronJobRequestOptions{
		PathParams: &g.ArchiveCronJobPath{ProjectID: cmd.ProjectID, CronUID: cmd.UID},
		Body:       &g.ArchiveCronJobBody{Actor: &cmd.Actor, ExpectedEventUID: cmd.ExpectedEventUID},
	})
	parents := newParentReader(c, cmd.ProjectID)
	if err != nil {
		return c.guardedFailure(ctx, cmd.ProjectID, cmd.UID, err, parents)
	}
	return c.writtenJob(ctx, cmd.ProjectID, model.JobArchived, response.JSON200, parents)
}

func (c *Client) RestoreJob(ctx context.Context, cmd model.RestoreJobCmd) (model.JobWritten, error) {
	response, err := c.RestoreCronJobWithResponse(ctx, &g.RestoreCronJobRequestOptions{
		PathParams: &g.RestoreCronJobPath{ProjectID: cmd.ProjectID, CronUID: cmd.UID},
		Body:       &g.RestoreCronJobBody{Actor: &cmd.Actor, ExpectedEventUID: cmd.ExpectedEventUID},
	})
	parents := newParentReader(c, cmd.ProjectID)
	if err != nil {
		return c.guardedFailure(ctx, cmd.ProjectID, cmd.UID, err, parents)
	}
	return c.writtenJob(ctx, cmd.ProjectID, model.JobRestored, response.JSON200, parents)
}

func (c *Client) guardedFailure(ctx context.Context, projectID int64, uid string, err error, parents *parentReader) (model.JobWritten, error) {
	current, found, readErr := c.conflictingJob(ctx, projectID, uid, err, parents)
	switch {
	case readErr != nil:
		return model.JobWritten{}, readErr
	case !found:
		return model.JobWritten{}, daemonError(err)
	}
	return model.JobWritten{ProjectID: projectID, UID: uid, Changed: &current}, nil
}

func (c *Client) writtenJob(ctx context.Context, projectID int64, op model.JobOp, body *g.CronJobResponseBody, parents *parentReader) (model.JobWritten, error) {
	// The write has landed: a parent read that fails now must not fail the answer, or a retry meets the moved definition guard.
	// The job comes back without its parent facts and the next refresh fills them.
	job, err := parents.translate(ctx, body.Job)
	if err != nil {
		job = model.CronJob{Job: cronjobclient.Job(body.Job)}
	}
	return model.JobWritten{ProjectID: projectID, UID: job.UID, Op: op, Job: &job}, nil
}

// conflictingJob is the current job of a write kata refused as a conflict: the one in the error's data, else read afresh. found
// is false when err is not that conflict.
func (c *Client) conflictingJob(ctx context.Context, projectID int64, uid string, err error, parents *parentReader) (job model.CronJob, found bool, _ error) {
	envelope, ok := errors.AsType[g.ErrorEnvelope](err)
	if !ok || client.StatusCode(err) != http.StatusConflict || envelope.ErrorData.Code != cronConflict {
		return model.CronJob{}, false, nil
	}
	var wire g.CronJob
	if raw, marshalErr := json.Marshal(envelope.ErrorData.Data["current"]); marshalErr == nil && json.Unmarshal(raw, &wire) == nil && wire.UID != "" {
		job, readErr := parents.translate(ctx, wire)
		return job, readErr == nil, readErr
	}
	response, showErr := c.ShowCronJobWithResponse(ctx, &g.ShowCronJobRequestOptions{PathParams: &g.ShowCronJobPath{ProjectID: projectID, CronUID: uid}})
	if showErr != nil {
		return model.CronJob{}, false, daemonError(showErr)
	}
	job, readErr := parents.translate(ctx, response.JSON200.Job)
	return job, readErr == nil, readErr
}

// resolveIssue is the full uid of the Issue a reference names: a short id with or without its #, or a uid. The Issue must be
// live. label names the card's field in the message when there is no such Issue.
func (c *Client) resolveIssue(ctx context.Context, projectID int64, ref, label string) (string, error) {
	ref = strings.TrimPrefix(strings.TrimSpace(ref), "#")
	response, err := c.ShowIssueWithResponse(ctx, &g.ShowIssueRequestOptions{PathParams: &g.ShowIssuePath{ProjectID: projectID, Ref: ref}})
	switch {
	case client.StatusCode(err) == http.StatusNotFound:
		return "", fmt.Errorf("%s: no Issue %q in this Project.", label, ref)
	case err != nil:
		return "", daemonError(err)
	}
	return response.JSON200.Issue.UID, nil
}

// wireDefinition is the model's definition as kata takes it: version 1 of a job, a field only when it holds something, except
// the ones whose zero is a value (an Issue-deadline trigger's lead).
func wireDefinition(d cronjob.Definition) g.CronJobDefinition {
	t, a := d.Trigger, d.Action
	wire := g.CronJobDefinition{
		Version: 1, Kind: "job", Enabled: d.Enabled, Overlap: d.Overlap, Catchup: d.Catchup,
		Trigger:      g.Trigger{Kind: string(t.Kind), Cron: textOrNil(t.Cron), At: textOrNil(t.At), IssueUID: textOrNil(t.IssueUID), Timezone: textOrNil(t.Timezone)},
		Action:       g.Action{Kind: string(a.Kind), Message: textOrNil(a.Message), Recipient: textOrNil(a.Recipient), Prompt: textOrNil(a.Prompt), WorkflowUID: textOrNil(a.WorkflowUID)},
		GraceSeconds: positiveOrNil(d.GraceSeconds), TimeoutSeconds: positiveOrNil(d.TimeoutSeconds), CheckoutKey: textOrNil(d.CheckoutKey),
		Options: d.Options,
	}
	if t.Kind == cronjob.TriggerInterval {
		wire.Trigger.IntervalSeconds = &t.IntervalSeconds
	}
	if t.Kind == cronjob.TriggerIssueDeadline {
		wire.Trigger.LeadSeconds = &t.LeadSeconds
	}
	if len(d.SecretRefs) > 0 {
		wire.SecretRefs = d.SecretRefs
	}
	if p := d.Issue; p != nil {
		wire.Issue = &g.IssuePolicy{
			Kind: string(p.Kind), UID: textOrNil(p.UID), ParentUID: textOrNil(p.ParentUID), Title: textOrNil(p.Title), Body: textOrNil(p.Body),
			ScheduledOffsetSeconds: p.ScheduledOffsetSeconds, DeadlineOffsetSeconds: p.DeadlineOffsetSeconds,
		}
	}
	return wire
}

// withoutEmptyMaps is d with an empty SecretRefs or Options as nil, how kata hands them back: it omits an empty object, so a
// definition sent with one reads back with none.
func withoutEmptyMaps(d cronjob.Definition) cronjob.Definition {
	if len(d.SecretRefs) == 0 {
		d.SecretRefs = nil
	}
	if len(d.Options) == 0 {
		d.Options = nil
	}
	return d
}

func textOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func positiveOrNil(n int64) *int64 {
	if n <= 0 {
		return nil
	}
	return &n
}

// RequestJobRun asks kata for a run of the job, which the worker holding the Project's lease starts. kata names a request it
// cannot take (a job that is off, a Project whose cron is paused, too many waiting) in its refusal. A federation spoke takes none:
// errHubOwned.
func (c *Client) RequestJobRun(ctx context.Context, cmd model.RequestJobRun) (model.JobRunAsked, error) {
	id, err := client.NewCronUID()
	if err != nil {
		return model.JobRunAsked{}, err
	}
	_, err = c.RequestCronJobRunWithResponse(ctx, &g.RequestCronJobRunRequestOptions{
		PathParams: &g.RequestCronJobRunPath{ProjectID: cmd.ProjectID, CronUID: cmd.JobUID},
		Body:       &g.RequestCronJobRunBody{Actor: &cmd.Actor, UID: id},
	})
	if err != nil {
		return model.JobRunAsked{}, cronRequestError(err)
	}
	return model.JobRunAsked{JobName: cmd.JobName}, nil
}

// ReapRun asks kata to mark a stale running run unknown. kata refuses a run that is not stale or changed since the Pane read it.
// The refusals that tell a person to force the reap are worded without that hint: the Pane never forces.
func (c *Client) ReapRun(ctx context.Context, cmd model.ReapRun) (model.RunReaped, error) {
	response, err := c.ReapCronRunWithResponse(ctx, &g.ReapCronRunRequestOptions{
		PathParams: &g.ReapCronRunPath{ProjectID: cmd.ProjectID, RunUID: cmd.RunUID},
		Body:       &g.ReapCronRunBody{Actor: &cmd.Actor, ExpectedRevision: cmd.ExpectedRevision},
	})
	if err != nil {
		return model.RunReaped{}, reapError(err, cmd.RunUID)
	}
	run := c.translateRuns(ctx, []g.CronRun{response.JSON200.Run})[0]
	return model.RunReaped{Token: cmd.Token, Run: &run}, nil
}

// RequestRunCancel asks kata to cancel a running run, which the worker that holds it ends. A federation spoke takes none: errHubOwned.
func (c *Client) RequestRunCancel(ctx context.Context, cmd model.RequestRunCancel) (model.RunCancelAsked, error) {
	id, err := client.NewCronUID()
	if err != nil {
		return model.RunCancelAsked{}, err
	}
	_, err = c.RequestCronRunCancelWithResponse(ctx, &g.RequestCronRunCancelRequestOptions{
		PathParams: &g.RequestCronRunCancelPath{ProjectID: cmd.ProjectID, RunUID: cmd.RunUID},
		Body:       &g.RequestCronRunCancelBody{Actor: &cmd.Actor, UID: id},
	})
	if err != nil {
		return model.RunCancelAsked{}, cronRequestError(err)
	}
	return model.RunCancelAsked{}, nil
}

// errHubOwned is a federation spoke's refusal of a run or cancel request: it leaves them to the Project's hub.
var errHubOwned = errors.New("this kata daemon leaves run and cancel requests to the Project's hub")

func cronRequestError(err error) error {
	if daemonCode(err) == "federated_read_only" {
		return errHubOwned
	}
	return daemonError(err)
}

// reapError words kata's refusals of a reap. The two that tell a person to force the reap say what the Pane can: it never forces.
// A daemon older than v0.26 has no reap route and answers 404 or 405 without a code of its own.
func reapError(err error, runUID string) error {
	switch daemonCode(err) {
	case "cron_run_not_stale":
		return errors.New("kata does not mark the run stale yet")
	case "cron_run_unevaluated":
		return fmt.Errorf("kata cannot read the job's definition, so it cannot tell whether the run is stale; `kata cron run reap %s --apply --force` reaps it.", runUID)
	case "":
		if status := client.StatusCode(err); status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
			return errors.New("this needs kata v0.26 or newer")
		}
	}
	return daemonError(err)
}
