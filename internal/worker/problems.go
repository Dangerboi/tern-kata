package worker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/envname"
)

// What the worker says about the definitions it was given (ADR-0011): a job it sets aside is listed with its reason, and a
// per-run Issue job that creates many Issues a day is listed with a warning. Neither stops any other job, and the warning
// stops nothing.

// JobNote is a line of `worker status` and `worker doctor` about one job: Text is why it is set aside, or the warning.
type JobNote struct {
	UID  string
	Name string
	Text string
	// Upgrade is set when the job is set aside only for a secret its Project does not list or a command step its
	// Project does not allow, which `worker upgrade` can add.
	Upgrade bool
	// NoReport is set for a job set aside for a Policy cause, whose unsupported report kata would refuse too, and for an
	// unreadable discard cutoff: no unsupported report is sent for it.
	NoReport bool
	// Unread is set when the job is set aside only because kata or the network did not give its workflow, which may pass.
	Unread bool
	// Policy is set when the cause is the daemon's execution policy, the worker's missing observe grant, or kata's
	// `cron_execution_not_enabled` refusal: kata would refuse new reports of the job, so neither its unsupported report nor
	// its condition skips are sent.
	Policy bool
	// Fix is what to do about it when that is not the usual edit of the job or worker.toml.
	Fix string
}

// cutoffProblem is why a job whose discard cutoff kata holds in a form the worker cannot read is set aside.
const cutoffProblem = "its discard cutoff in kata is unreadable; discard missed runs again to repair it"

// refusedJob is a job kata refused to run with `cron_execution_not_enabled`: the worker sets it aside until the job's
// definition or the daemon's execution policy is no longer what was refused.
type refusedJob struct {
	definitionEventUID string
	policy             string
	text               string
}

// observeProblem is why no job runs while kata's capabilities say the worker lacks the cron observe grant. kata says so too
// for a token that cannot write and for a spoke Project that does not push.
const observeProblem = "kata says the worker may not report cron runs in this Project (kata's observe grant): the daemon owner limits who may, or the worker's token cannot write, or the Project is a spoke that does not push"

// observeFix is what `worker doctor` says to do about it.
const observeFix = "Ask the daemon's owner for the observe grant (`kata cron access show <project>`), give the worker a token that can write, or enable push for a spoke Project."

func policyKey(p *ExecutionPolicy) string {
	if p == nil || p.Mode == "" {
		return ""
	}
	return p.Mode + "/" + p.MemberActor
}

// isExecutionNotEnabled reports kata's 403 for a job the daemon does not execute for this member.
func isExecutionNotEnabled(err error) bool {
	e, ok := errors.AsType[*APIError](err)
	return ok && e.Status == http.StatusForbidden && e.Code == "cron_execution_not_enabled"
}

// isStaleDefinition tells kata's "definition missing or outdated on this daemon" variants of the 403 from the policy's own
// refusal, by kata's message text.
func isStaleDefinition(err error) bool {
	e, ok := errors.AsType[*APIError](err)
	return ok && (strings.Contains(e.Message, "definition was not found on this daemon") || strings.Contains(e.Message, "definition revision is outdated on this daemon"))
}

// isObserveDenied reports kata's refusal of a run observation because the daemon owner limited the cron observe grant
// (kata API 0.128.0) to teams the worker's identity is not in.
func isObserveDenied(err error) bool {
	e, ok := errors.AsType[*APIError](err)
	return ok && e.Code == "cron_permission_denied"
}

// sendsNoReport is whether kata would refuse new reports of the job: a Policy note of the last job listing, or the
// execution policy or missing observe grant the last route check read, which the listing may not show yet.
func (w *Worker) sendsNoReport(ps *projectState, jobUID string) bool {
	w.mu.Lock()
	job, listed := ps.jobs[jobUID]
	policy := slices.ContainsFunc(ps.aside, func(n JobNote) bool { return n.UID == jobUID && n.Policy })
	exec := ps.route.execution
	w.mu.Unlock()
	return policy || listed && executionProblem(exec, job, nil) != ""
}

// closeRefusedIssue comments on and closes the per-run Issue a refused run created, so it is not left open with nothing
// to say; an existing Issue is not the run's to touch. byKata says kata refused the run, rather than the worker holding it
// on what kata's capabilities say.
func (w *Worker) closeRefusedIssue(ctx context.Context, j *Journal, why string, byKata bool) error {
	if j.Issue == nil || j.Issue.Existing {
		return nil
	}
	text := "The run did not start: " + why
	if byKata {
		text = "The run did not start: kata refused it. " + why
	}
	// A refusal by kata is final: it is logged and the hold goes on. Only a transport failure is tried again.
	for _, step := range []struct {
		what string
		do   func() error
	}{
		{"comment", func() error {
			return w.opt.Kata.Comment(ctx, j.ProjectID, j.Actor, j.Issue.UID, j.commentKey("refused"), text)
		}},
		{"close", func() error {
			return w.opt.Kata.Close(ctx, j.ProjectID, j.Actor, j.Issue.UID, j.commentKey("refused-close"), text)
		}},
	} {
		if err := step.do(); err != nil {
			if !refused(err) {
				return err
			}
			w.opt.Log("run %s: kata refused the %s on its Issue %s that records the refusal: %v", j.RunUID, step.what, j.Issue.Ref, err)
		}
	}
	return nil
}

// executionRefusal is kata's message for that 403 with the mode it names.
func executionRefusal(err error) string {
	msg := err.Error()
	if e, ok := errors.AsType[*APIError](err); ok {
		if mode, _ := e.Data["mode"].(string); mode != "" {
			msg += " (mode " + mode + ")"
		}
	}
	return msg
}

// refuseJob records kata's refusal of a job and sets the job aside at once, so its next occurrence is not admitted.
func (w *Worker) refuseJob(ps *projectState, jobUID, definitionEventUID, text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if ps.refusedJobs == nil {
		ps.refusedJobs = map[string]refusedJob{}
	}
	ps.refusedJobs[jobUID] = refusedJob{definitionEventUID: definitionEventUID, policy: policyKey(ps.route.execution), text: text}
	name := jobUID
	if j, ok := ps.jobs[jobUID]; ok {
		name = j.Name
	}
	if !slices.ContainsFunc(ps.aside, func(n JobNote) bool { return n.UID == jobUID }) {
		ps.aside = append(ps.aside, JobNote{UID: jobUID, Name: name, Text: text, NoReport: true, Policy: true})
	}
}

// withRefusedLocked adds to aside the jobs kata refused with `cron_execution_not_enabled` that are still what was
// refused (and forgets the others: a job gone, its definition changed or the daemon's policy changed), and the jobs
// whose discard cutoff in kata is unreadable. The caller holds Worker.mu.
func (w *Worker) withRefusedLocked(ps *projectState, jobs []cronjob.Job, aside []JobNote) []JobNote {
	for uid, r := range ps.refusedJobs {
		i := slices.IndexFunc(jobs, func(j cronjob.Job) bool { return j.UID == uid })
		if i < 0 || jobs[i].DefinitionEventUID != r.definitionEventUID || policyKey(ps.route.execution) != r.policy {
			delete(ps.refusedJobs, uid)
			continue
		}
		if !slices.ContainsFunc(aside, func(n JobNote) bool { return n.UID == uid }) {
			aside = append(aside, JobNote{UID: uid, Name: jobs[i].Name, Text: r.text, NoReport: true, Policy: true})
		}
	}
	return withCutoffNotes(jobs, ps.passovers, aside)
}

// withCutoffNotes adds to aside the jobs whose discard cutoff kata holds unreadably, sorted by name.
func withCutoffNotes(jobs []cronjob.Job, passovers map[string]Passover, aside []JobNote) []JobNote {
	for _, j := range jobs {
		if passovers[j.UID].Invalid && !j.Archived() && !j.Native() && !slices.ContainsFunc(aside, func(n JobNote) bool { return n.UID == j.UID }) {
			aside = append(aside, JobNote{UID: j.UID, Name: j.Name, Text: cutoffProblem, NoReport: true, Fix: "Discard missed runs again in kata to repair it."})
		}
	}
	slices.SortFunc(aside, func(a, b JobNote) int { return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.UID, b.UID)) })
	return aside
}

// executionBlock is why the daemon's execution policy keeps the job from running here: the policy itself, or kata's
// refusal of this very definition under this very policy.
func (w *Worker) executionBlock(ps *projectState, job cronjob.Job) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if why := executionProblem(ps.route.execution, job, nil); why != "" {
		return why
	}
	if ps.passovers[job.UID].Invalid {
		return cutoffProblem
	}
	if r, ok := ps.refusedJobs[job.UID]; ok && r.definitionEventUID == job.DefinitionEventUID && r.policy == policyKey(ps.route.execution) {
		return r.text
	}
	return ""
}

// executionProblem is why the daemon's execution policy keeps an adapter job from running here, empty when it does not.
// Like kata, it exempts a notify job (its definition here is the current one) and, under `owned`, also checks the author
// of the workflow the job runs, when wf is known.
func executionProblem(p *ExecutionPolicy, job cronjob.Job, wf *Workflow) string {
	if p == nil {
		return ""
	}
	if p.ObserveDenied { // a notify run is reported too
		return observeProblem
	}
	if job.Definition.Action.Kind == cronjob.ActionNotify {
		return ""
	}
	switch {
	case p.Mode == "none":
		return "this kata daemon runs no replicated cron jobs here (replica_execute is none); ask its owner to set [cron].replica_execute or a [[cron.project]] execute entry, or run the job on the hub"
	case p.Mode == "owned" && job.Author != p.MemberActor:
		return fmt.Sprintf("this kata daemon runs only jobs created by %s here (replica_execute is owned)", p.MemberActor)
	case p.Mode == "owned" && wf != nil && wf.Author != p.MemberActor:
		return fmt.Sprintf("this kata daemon runs only workflows created by %s here (replica_execute is owned)", p.MemberActor)
	}
	return ""
}

// definitionNotes reads the Project's adapter jobs against the worker's config: the jobs it sets aside with their
// reason and the warnings. A workflow a job runs is read from kata, so a failure to read it is itself the reason.
// unsupported is the jobs set aside that the worker would run but for their definition or its config: those its
// unsupported report names (ADR-0020). A job that is not the worker's to run, or whose workflow could not be read for
// a reason other than kata not holding it, is not among them.
func definitionNotes(ctx context.Context, k *Kata, cfg Config, pc ProjectConfig, projectID int64, jobs []cronjob.Job, now time.Time, exec *ExecutionPolicy) (aside, warnings []JobNote, unsupported []unsupportedJob) {
	workflows := map[string]*Workflow{}
	workflowErrs := map[string]error{}
	for _, job := range jobs {
		d := job.Definition
		if job.Archived() || job.Native() || d.Action.Kind != cronjob.ActionExecute || d.Action.WorkflowUID == "" {
			continue
		}
		if _, done := workflows[d.Action.WorkflowUID]; done || workflowErrs[d.Action.WorkflowUID] != nil {
			continue
		}
		wf, err := k.Workflow(ctx, projectID, d.Action.WorkflowUID)
		if err != nil {
			workflowErrs[d.Action.WorkflowUID] = err
			continue
		}
		workflows[d.Action.WorkflowUID] = &wf
	}
	for _, job := range jobs {
		if job.Archived() || job.Native() {
			continue
		}
		note := JobNote{UID: job.UID, Name: job.Name}
		wf, wfErr := workflows[job.Definition.Action.WorkflowUID], workflowErrs[job.Definition.Action.WorkflowUID]
		if why, upgrade, passing := jobProblem(cfg, pc, job, wf, wfErr, exec); why != "" {
			note.Text, note.Upgrade, note.Unread = why, upgrade, passing
			note.Policy = executionProblem(exec, job, wf) == why
			note.NoReport = note.Policy
			if why == observeProblem {
				note.Fix = observeFix
			}
			aside = append(aside, note)
			if schedulable(job) && !note.NoReport && (wfErr == nil || errors.Is(wfErr, ErrNotFound)) {
				u := unsupportedJob{job: job, why: why, code: unsupportedCode(wf)}
				if wf != nil && !wf.Deleted {
					u.workflowUID, u.wfEvent = wf.UID, wf.DefinitionEventUID
				}
				unsupported = append(unsupported, u)
			}
			continue
		}
		if text := cronjob.HighRateWarning(job.IssuesPerDay(now)); text != "" {
			note.Text = text
			warnings = append(warnings, note)
		}
	}
	byName := func(a, b JobNote) int { return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.UID, b.UID)) }
	slices.SortFunc(aside, byName)
	slices.SortFunc(warnings, byName)
	return aside, warnings, unsupported
}

// jobProblem is why the worker will not run an adapter job as defined, empty when it will: a definition problem of the
// module, a profile, checkout or secret worker.toml does not map, a timeout or prompt over its bound, or a workflow it
// does not run (ADR-0008). wf is the job's workflow when it runs one, wfErr why it was not read; passing says the problem is
// only that read, which may pass on a later try.
func jobProblem(cfg Config, pc ProjectConfig, job cronjob.Job, wf *Workflow, wfErr error, exec *ExecutionPolicy) (why string, upgrade, passing bool) {
	d := job.Definition
	if why := otherAdapterProblem(job); why != "" {
		return why, false, false
	}
	if why := executionProblem(exec, job, wf); why != "" {
		return why, false, false
	}
	if why := job.Problem(); why != "" {
		return why, false, false
	}
	if d.Action.Kind == cronjob.ActionNotify {
		return "", false, false
	}
	if len(d.Action.Prompt) > MaxPromptBytes {
		return fmt.Sprintf("its prompt is over %d KiB", MaxPromptBytes>>10), false, false
	}
	profile := profileOf(d)
	if _, ok := cfg.Profiles[profile]; !ok || !pc.allowsProfile(profile) {
		return fmt.Sprintf("it names profile %q, which is not available to Project %s in worker.toml", profile, pc.Name), false, false
	}
	if key := d.CheckoutKey; key != "" {
		if _, ok := cfg.Checkouts[key]; !ok || !pc.allowsCheckout(key) {
			return fmt.Sprintf("it names checkout %q, which is not available to Project %s in worker.toml", key, pc.Name), false, false
		}
	}
	wake, why := wakeProblem(job)
	if why != "" {
		return why, false, false
	}
	// A wake sends a line naming the prompt file; any other hc attempt carries the prompt as one argument (MaxHCPromptBytes).
	if wake == "" && cfg.Profiles[profile].isHC() && len(d.Action.Prompt) > MaxHCPromptBytes {
		return fmt.Sprintf("its prompt is over %d KiB, the most an hc agent takes on its command line", MaxHCPromptBytes>>10), false, false
	}
	for _, env := range slices.Sorted(maps.Keys(d.SecretRefs)) {
		name := d.SecretRefs[env]
		switch _, ok := cfg.Secrets[name]; {
		case reservedEnvName(env, envname.CaseInsensitive):
			return fmt.Sprintf("secret %q would set %s, a reserved name", name, env), false, false
		case !ok:
			return fmt.Sprintf("it names secret %q, which is not defined in worker.toml", name), false, false
		case !pc.allowsSecret(name):
			return fmt.Sprintf("it names secret %q, which is not available to Project %s in worker.toml", name, pc.Name), true, false
		}
	}
	timeout := cfg.timeoutFor(d)
	if timeout > cfg.maxTimeout() {
		return fmt.Sprintf("it asks for a timeout of %s, over max_timeout %s", timeout, cfg.maxTimeout()), false, false
	}
	if d.Action.WorkflowUID == "" {
		_, why := runCap(cfg, job, wake, []string{profile})
		return why, false, false
	}
	switch {
	case errors.Is(wfErr, ErrNotFound):
		return fmt.Sprintf("it runs workflow %s, which kata does not hold", d.Action.WorkflowUID), false, false
	case wfErr != nil:
		return "its workflow could not be read: " + wfErr.Error(), false, readMayPass(wfErr)
	case wf == nil:
		return "", false, false
	case wf.Deleted:
		return fmt.Sprintf("it runs workflow %q, which is archived", wf.Name), false, false
	}
	if why, upgrade := workflowFit(cfg, pc, *wf, profile); why != "" {
		return fmt.Sprintf("it runs workflow %q, which the worker does not run: %s", wf.Name, why), upgrade, false
	}
	var steps []string
	for _, s := range wf.Steps {
		if s.Kind == cronjob.StepPrompt {
			steps = append(steps, stepProfile(s, profile))
		}
	}
	_, why = runCap(cfg, job, "", steps)
	return why, false, false
}

func otherAdapterProblem(job cronjob.Job) string {
	if name := job.OtherAdapter(); name != "" {
		return fmt.Sprintf("its options.adapter names %q, not %s", name, cronjob.AdapterName)
	}
	return ""
}

// profileOf is the Profile a job runs under: the one it names, else "default".
func profileOf(d cronjob.Definition) string { return cmp.Or(d.Profile, "default") }

// timeoutFor is the job's own timeout when it sets one, else the default.
func (c Config) timeoutFor(d cronjob.Definition) time.Duration {
	if d.TimeoutSeconds > 0 {
		return time.Duration(d.TimeoutSeconds) * time.Second
	}
	return c.defaultTimeout()
}

// unsupportedCode is the reason a set-aside job's report leads with: kata's unsupported_step for a workflow whose step kind
// this worker does not know, else unsupported.
func unsupportedCode(wf *Workflow) string {
	if wf != nil {
		if p := cronjob.ValidateWorkflow(wf.WorkflowDefinition); p != nil && p.Rule == cronjob.RuleKind {
			return cronjob.ReasonUnsupportedStep
		}
	}
	return cronjob.ReasonUnsupported
}
