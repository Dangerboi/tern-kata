package worker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

// RunAccepted is what a run request answers once the run's journal is durable (ADR-0002): the caller sees the uid only then.
type RunAccepted struct {
	RunUID  string
	JobUID  string
	JobName string
	Project string
}

// RequestRun runs an adapter job now: a manual occurrence with a fresh random uid. It applies the lease, support,
// overlap and capacity rules; a refusal says why and nothing is written to kata. The Project's jobs are read again
// first and the run is frozen from that fresh definition; when they cannot be read the request is refused (ADR-0011).
// The run itself then proceeds in the background.
func (w *Worker) RequestRun(ctx context.Context, jobUID string) (RunAccepted, error) {
	return w.requestRun(ctx, jobUID, false)
}

// requestRun is RequestRun; enabledOnly refuses a job that is off.
func (w *Worker) requestRun(ctx context.Context, jobUID string, enabledOnly bool) (RunAccepted, error) {
	ps, err := w.findJob(ctx, jobUID)
	if err != nil {
		return RunAccepted{}, err
	}
	if why := w.admitsNothing(ps); why != "" {
		return RunAccepted{}, fmt.Errorf("Project %s admits nothing: %s", ps.cfg.Name, why)
	}
	if err := w.refreshJobs(ctx, ps); err != nil {
		return RunAccepted{}, fmt.Errorf("cannot refresh the jobs of Project %s before running: %w", ps.cfg.Name, err)
	}
	w.mu.Lock()
	job, ok := ps.jobs[jobUID]
	w.mu.Unlock()
	if !ok {
		return RunAccepted{}, fmt.Errorf("job %s is no longer in Project %s", jobUID, ps.cfg.Name)
	}
	if enabledOnly && !job.Definition.Enabled {
		return RunAccepted{}, errors.New("it is disabled; resume it first")
	}
	j, _, err := w.prepare(ctx, ps, job, w.clock.Now(), "", w.clock.Now())
	if err != nil {
		return RunAccepted{}, err
	}
	w.spawn(ps, j.RunUID)
	return RunAccepted{RunUID: j.RunUID, JobUID: job.UID, JobName: job.Name, Project: ps.cfg.Name}, nil
}

// overlapGate is the mutex that makes a job's overlap check and the creation of the journal that closes the gate one step.
func (w *Worker) overlapGate(projectUID, jobUID string) *sync.Mutex {
	return w.gates.get(projectUID + "/" + jobUID)
}

// RunOccurrence prepares the run of one scheduled occurrence of a job in a served Project and starts it. The same
// occurrence always maps to the same run uid; when that run already has a journal, it is returned and created is false.
// The Project schedule uses this entry point.
func (w *Worker) RunOccurrence(ctx context.Context, project, jobUID string, occurrence time.Time) (runUID string, created bool, err error) {
	return w.runOccurrence(ctx, project, jobUID, occurrence, w.clock.Now())
}

// runOccurrence is RunOccurrence for a schedule planned at asOf, the time at which the job's Issue has to be ready.
func (w *Worker) runOccurrence(ctx context.Context, project, jobUID string, occurrence, asOf time.Time) (runUID string, created bool, err error) {
	ps := w.projectNamed(project)
	if ps == nil {
		return "", false, fmt.Errorf("Project %q is not served by this worker", project)
	}
	lookup := func() (cronjob.Job, bool) {
		w.mu.Lock()
		defer w.mu.Unlock()
		job, ok := ps.jobs[jobUID]
		return job, ok
	}
	job, ok := lookup()
	if !ok && w.admitsNothing(ps) == "" {
		_ = w.refreshJobs(ctx, ps)
		job, ok = lookup()
	}
	if !ok {
		return "", false, fmt.Errorf("job %s is not in Project %s", jobUID, project)
	}
	j, created, err := w.prepare(ctx, ps, job, occurrence, OccurrenceKey(occurrence), asOf)
	if err != nil {
		return "", false, err
	}
	if created {
		w.spawn(ps, j.RunUID)
	}
	return j.RunUID, created, nil
}

// findJob locates the job in a served Project, refreshing the definitions once before giving up. When it belongs to
// a Project this worker doesn't serve it says so, because unserved Projects never run.
func (w *Worker) findJob(ctx context.Context, jobUID string) (*projectState, error) {
	lookup := func() (*projectState, bool) {
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, ps := range w.projects {
			if _, ok := ps.jobs[jobUID]; ok {
				return ps, true
			}
		}
		return nil, false
	}
	if ps, ok := lookup(); ok {
		return ps, nil
	}
	for _, ps := range w.projects {
		if w.admitsNothing(ps) == "" {
			_ = w.refreshJobs(ctx, ps)
		}
	}
	if ps, ok := lookup(); ok {
		return ps, nil
	}
	var notes []string
	if projects, err := w.opt.Kata.Projects(ctx); err == nil {
		for _, p := range projects {
			if w.projectNamed(p.Name) != nil {
				continue
			}
			if list, err := w.opt.Kata.Jobs(ctx, p.ID); err == nil {
				for _, j := range list.Jobs {
					if j.UID == jobUID {
						return nil, fmt.Errorf("job %s (%s) belongs to Project %s, which this worker does not serve; list it in worker.toml to serve it", jobUID, j.Name, p.Name)
					}
				}
			}
		}
	}
	for _, ps := range w.projects {
		if why := w.admitsNothing(ps); why != "" {
			notes = append(notes, fmt.Sprintf("Project %s: %s", ps.cfg.Name, why))
		}
	}
	msg := fmt.Sprintf("no job %s in a Project this worker serves", jobUID)
	if len(notes) > 0 {
		msg += " (" + strings.Join(notes, "; ") + ")"
	}
	return nil, errors.New(msg)
}

// admitsNothing is why a Project can't start runs right now, empty when it can.
func (w *Worker) admitsNothing(ps *projectState) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.admitsNothingLocked(ps)
}

func (w *Worker) admitsNothingLocked(ps *projectState) string {
	if w.stopping != "" {
		return errStopping.Error()
	}
	return blockedReasonLocked(ps)
}

// blockedReason is admitsNothing without the stop: why the Project cannot act for a reason of its own, empty when it can.
func (w *Worker) blockedReason(ps *projectState) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return blockedReasonLocked(ps)
}

func blockedReasonLocked(ps *projectState) string {
	switch {
	case ps.blocked != "":
		return ps.blocked
	case !ps.resolved:
		return "not resolved yet"
	case !ps.lease.Held:
		return ps.lease.Why()
	case !ps.recovered:
		// ADR-0006 "Recovery order": a run whose journal could not be read may hold a slot, so admit nothing yet.
		if ps.recoverErr != "" {
			return "its runs are not all recovered yet: " + ps.recoverErr
		}
		return "its runs are not all recovered yet"
	case ps.route.err != "":
		return "the kata route is not confirmed: " + ps.route.err
	}
	return ""
}

// overlapRefusal is why a job that forbids overlap cannot start a run now, nil when the gate is open or the job allows
// overlap.
func (w *Worker) overlapRefusal(ps *projectState, job cronjob.Job) error {
	if job.Definition.Overlap != "forbid" {
		return nil
	}
	earlier, err := w.gateClosed(job.UID, ps.project.UID)
	if err != nil {
		return &transientError{fmt.Errorf("job %q forbids overlap and its runs cannot be read: %w", job.Name, err)}
	}
	if earlier != "" && w.store.IsQuarantined(earlier) {
		if _, abandoned := w.store.Acknowledged(earlier); abandoned {
			return &busyError{fmt.Sprintf("job %q forbids overlap and the agent of its abandoned run %s may still run; `tern-kata worker status` says what it waits for", job.Name, earlier), false}
		}
		return &busyError{fmt.Sprintf("job %q forbids overlap and the journal of its run %s is damaged: abandon that run first (`tern-kata worker abandon %s`)", job.Name, earlier, earlier), false}
	}
	if earlier != "" {
		return &busyError{fmt.Sprintf("job %q forbids overlap and run %s is not settled", job.Name, earlier), false}
	}
	return nil
}

func newJournalID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// prepare checks a job can run, reserves a slot, applies ADR-0002's veto and saves the run's journal. occurrenceKey is
// empty for a manual run. An existing Issue has to be ready at asOf. It returns the existing journal, with created false, when the
// occurrence was prepared before.
func (w *Worker) prepare(ctx context.Context, ps *projectState, job cronjob.Job, occurrence time.Time, occurrenceKey string, asOf time.Time) (*Journal, bool, error) {
	if why := w.admitsNothing(ps); why != "" {
		return nil, false, &transientError{fmt.Errorf("Project %s admits nothing: %s", ps.cfg.Name, why)}
	}
	if text := w.projectPaused(ps); text != "" {
		return nil, false, &busyError{text, false}
	}
	if job.Native() {
		return nil, false, fmt.Errorf("job %q is a native job: kata's daemon delivers it, the worker never runs it", job.Name)
	}
	if why := otherAdapterProblem(job); why != "" {
		return nil, false, fmt.Errorf("job %q: %s", job.Name, why)
	}
	if why := w.executionBlock(ps, job); why != "" {
		return nil, false, fmt.Errorf("job %q: %s", job.Name, why)
	}
	d := job.Definition
	var notify *NotifySpec
	var issuePolicy cronjob.IssuePolicy
	var profileName, checkout string
	var profile Profile
	var timeout time.Duration
	var persistentAgent string
	if d.Action.Kind == cronjob.ActionNotify {
		var err error
		if notify, issuePolicy, err = notifyPlan(job); err != nil {
			return nil, false, err
		}
	} else {
		if why := job.ActionProblem(); why != "" {
			return nil, false, fmt.Errorf("job %q %s", job.Name, why)
		}
		var why string
		if persistentAgent, why = wakeProblem(job); why != "" {
			return nil, false, fmt.Errorf("job %q: %s", job.Name, why)
		}
		issuePolicy = *d.Issue
		profileName = profileOf(d)
		var ok bool
		profile, ok = w.opt.Config.Profiles[profileName]
		if !ok || !ps.cfg.allowsProfile(profileName) {
			return nil, false, fmt.Errorf("job %q names profile %q, which is not available to Project %s in worker.toml", job.Name, profileName, ps.cfg.Name)
		}
		if d.CheckoutKey != "" {
			dir, ok := w.checkoutFor(ps, d.CheckoutKey)
			if !ok {
				return nil, false, fmt.Errorf("job %q names checkout %q, which is not available to Project %s in worker.toml", job.Name, d.CheckoutKey, ps.cfg.Name)
			}
			checkout = dir
		}
		timeout = w.opt.Config.timeoutFor(d)
		if timeout > w.opt.Config.maxTimeout() {
			return nil, false, fmt.Errorf("job %q asks for a timeout of %s, over max_timeout %s (default_timeout is %s)", job.Name, timeout, w.opt.Config.maxTimeout(), w.opt.Config.defaultTimeout())
		}
	}
	manual := occurrenceKey == ""
	// A run kata's request asked for has its own occurrence key (so a restart finds its journal), but a person asked for
	// it as for a manual run: its commit range and its parked Issue are treated that way.
	byHand := manual || strings.HasPrefix(occurrenceKey, "request:")
	if !manual {
		if j, err := w.store.Load(RunUID(job.UID, occurrenceKey, occurrence)); err == nil {
			return j, false, nil
		}
	}
	if issuePolicy.Kind == cronjob.IssueExisting {
		// Readiness is checked before a slot is reserved: an occurrence that waits for its Issue takes none (ADR-0002).
		issue, err := w.opt.Kata.ShowIssue(ctx, ps.project.ID, issuePolicy.UID)
		if err != nil {
			return nil, false, &transientError{fmt.Errorf("job %q: its Issue could not be read: %w", job.Name, err)}
		}
		if d.Action.Kind != cronjob.ActionNotify { // a notify job has no readiness requirement
			if !issue.Open() {
				return nil, false, fmt.Errorf("job %q reports to Issue %s, which is closed; reopen it first", job.Name, issue.ShortID)
			}
			p, err := w.parked(ctx, issue, asOf)
			if err != nil {
				return nil, false, &transientError{fmt.Errorf("job %q: its Issue's planning dates could not be read: %w", job.Name, err)}
			}
			if p != nil {
				if byHand {
					return nil, false, &parkedError{reason: p.reason, until: p.until, msg: fmt.Sprintf("job %q reports to Issue %s, which is parked (%s); run it again when the Issue is ready", job.Name, issue.ShortID, p.reason)}
				}
				return nil, false, &parkedError{reason: p.reason, until: p.until, msg: fmt.Sprintf("job %q waits: Issue %s is parked (%s)", job.Name, issue.ShortID, p.reason)}
			}
		}
	}
	// The gate is checked here without waiting on anything slow, so a refused occurrence costs no kata call, and checked
	// again under the job's lock just before the journal that closes it is saved.
	if err := w.overlapRefusal(ps, job); err != nil {
		return nil, false, err
	}
	if err := w.pauseRefusal(ps, job); err != nil {
		return nil, false, err
	}
	var startCommit, newCommitList string
	if c, _ := readConditions(job); c.NewCommits && checkout != "" {
		var err error
		if startCommit, newCommitList, err = w.commitContext(ctx, ps, job, checkout, c.Folders, byHand); err != nil {
			return nil, false, err
		}
	}
	if !w.reserve(ps) {
		if w.isStopping() {
			return nil, false, &transientError{errStopping}
		}
		return nil, false, &busyError{fmt.Sprintf("Project %s is at capacity (%d); try again when a run ends", ps.cfg.Name, ps.cfg.Capacity), true}
	}
	bound := false
	defer func() {
		if !bound {
			w.unreserve(ps)
		}
	}()
	var workflow *WorkflowPlan
	if d.Action.Kind != cronjob.ActionNotify && d.Action.WorkflowUID != "" {
		var err error
		if workflow, err = w.planWorkflow(ctx, ps, job, profileName); err != nil {
			return nil, false, err
		}
	}
	var maxCost float64
	if d.Action.Kind != cronjob.ActionNotify {
		var why string
		if maxCost, why = runCap(w.opt.Config, job, persistentAgent, promptProfiles(workflow, profileName)); why != "" {
			return nil, false, fmt.Errorf("job %q: %s", job.Name, why)
		}
	}
	inputs := d.Action.Kind != cronjob.ActionNotify && (declaresInputs(d.Options) || workflow != nil && workflow.inputs)
	uid := ""
	if manual {
		uid = newManualUID(occurrence)
		occurrenceKey = "manual:" + uid
	} else {
		uid = RunUID(job.UID, occurrenceKey, occurrence)
	}
	if w.store.IsQuarantined(uid) {
		return nil, false, fmt.Errorf("run %s is quarantined; its damaged journal vetoes it (run `tern-kata worker doctor`)", uid)
	}
	// Existing evidence in kata vetoes preparation; only not_found permits it.
	if run, err := w.opt.Kata.ShowRun(ctx, ps.project.ID, uid); err == nil {
		return nil, false, fmt.Errorf("kata already holds run %s (%s); it is not prepared again", uid, run.Status)
	} else if !errors.Is(err, ErrNotFound) {
		return nil, false, &transientError{fmt.Errorf("cannot tell whether kata holds run %s yet: %w", uid, err)}
	}
	if d.Overlap == "forbid" {
		// The check and the journal that closes the gate are one step; only this section holds the lock.
		gate := w.overlapGate(ps.project.UID, job.UID)
		gate.Lock()
		defer gate.Unlock()
		if err := w.overlapRefusal(ps, job); err != nil {
			return nil, false, err
		}
	}
	w.mu.Lock()
	generation := ps.lease.Generation
	w.mu.Unlock()
	j := &Journal{
		Version: 1, RunUID: uid, JournalID: newJournalID(), Executor: w.opt.Config.Executor, Actor: ps.actor, Generation: generation,
		ProjectUID: ps.project.UID, ProjectID: ps.project.ID, ProjectName: ps.project.Name,
		JobUID: job.UID, JobName: job.Name, DefinitionEventUID: job.DefinitionEventUID, Prompt: d.Action.Prompt, Inputs: inputs, IssuePolicy: issuePolicy, Notify: notify, Workflow: workflow,
		SecretRefs: d.SecretRefs, PersistentAgent: persistentAgent, ProfileName: profileName, Profile: profile, Checkout: checkout, TimeoutSeconds: int64(timeout / time.Second), MaxCostUSD: maxCost,
		OccurrenceKey: occurrenceKey, Occurrence: occurrence.UTC(), Manual: byHand, StartCommit: startCommit, NewCommits: newCommitList,
		Steps:     stepsFor(workflow),
		ExpiresAt: workflowExpiry(workflow, w.clock.Now().UTC(), timeout),
		Phase:     PhasePrepared, StartedAt: w.clock.Now().UTC(),
	}
	if err := w.store.Create(j, "prepared"); err != nil {
		w.noteHook(err)
		return nil, false, err
	}
	w.bind(ps, j)
	bound = true
	if _, err := os.Stat(w.store.RunDir(uid)); err != nil {
		return nil, false, err
	}
	return j, true, nil
}

// notifyPlan is what a notify job asks of the worker: the request to send and the existing Issue it goes to. The
// Issue is the job's own `existing` policy, else the one its Issue-date trigger watches.
func notifyPlan(job cronjob.Job) (*NotifySpec, cronjob.IssuePolicy, error) {
	if why := job.ActionProblem(); why != "" {
		return nil, cronjob.IssuePolicy{}, fmt.Errorf("job %q %s", job.Name, why)
	}
	d := job.Definition
	uid := d.Trigger.IssueUID
	if d.Issue != nil {
		uid = d.Issue.UID
	}
	return &NotifySpec{Recipient: d.Action.Recipient, Message: d.Action.Message}, cronjob.IssuePolicy{Kind: cronjob.IssueExisting, UID: uid}, nil
}
