package worker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/data/ompext"
	"github.com/Dangerboi/tern-kata/internal/envname"
)

// noteHook halts the worker's run machinery when a test's save hook "killed" it, as a crash would: nothing after the
// named journal point runs, in this process.
func (w *Worker) noteHook(err error) {
	if err != nil && errors.Is(err, ErrKilled) {
		w.halted.Store(true)
	}
}

func (w *Worker) spawn(ps *projectState, uid string) {
	w.mu.Lock()
	f := w.flight[uid]
	if f.driven || w.halted.Load() {
		if f.driven {
			f.again = true
			w.flight[uid] = f
		}
		w.mu.Unlock()
		return
	}
	f.driven = true
	w.flight[uid] = f
	w.mu.Unlock()
	w.runs.Go(func() {
		woken := false
		before, _ := w.store.Load(uid)
		err := w.advance(w.ctx, ps, uid)
		j, lerr := w.store.Load(uid)
		w.pace(uid, err != nil, before, j)
		owes := lerr == nil && j.owes() // a transient kata failure stopped it: retryPending will drive it on
		for again := true; again; {
			w.updateFlight(uid, func(f *flight) {
				if again = f.again; again {
					f.again = false
				} else {
					*f = flight{owes: owes}
				}
			})
			if again { // whoever asked saved the journal first
				j, lerr = w.store.Load(uid)
				owes = lerr == nil && j.owes()
				woken = true
			}
		}
		if woken {
			w.kick(ps)
		}
		if err != nil && w.ctx.Err() == nil && !w.halted.Load() {
			w.opt.Log("run %s: %v", uid, err)
			w.kick(ps) // the loop takes up when the run is due again
		}
	})
}

// retryFirst and retryMax bound how long a run whose drive failed waits for the Project loop to drive it again: the wait doubles
// from the first with each failure in a row that leaves the run in its phase.
const (
	retryFirst = time.Second
	retryMax   = time.Minute
)

// retryWait is how long a run waits after its drives failed, and until when.
type retryWait struct {
	wait time.Duration
	due  time.Time
}

// pace notes how a drive of uid ended, before the claim on the run is given up: whatever wakes the Project loop then, a run whose
// drive failed is not driven again before it is due. A failure can last (a full disk), and each drive costs reads, writes and a log line.
// before and after are the journal around the drive, nil when it could not be read. A cancel saved meanwhile was refused a drive of
// its own, so the run is due at once; one saved after the last read waits like the run.
func (w *Worker) pace(uid string, failed bool, before, after *Journal) {
	w.mu.Lock()
	defer w.mu.Unlock()
	read := before != nil && after != nil
	if !failed || read && before.Cancel == nil && after.Cancel != nil {
		delete(w.retries, uid)
		return
	}
	wait := min(max(retryFirst, 2*w.retries[uid].wait), retryMax)
	if read && before.Phase != after.Phase {
		wait = retryFirst
	}
	w.retries[uid] = retryWait{wait: wait, due: w.clock.Now().Add(wait)}
}

func (w *Worker) dropRetry(uid string) {
	w.mu.Lock()
	delete(w.retries, uid)
	w.mu.Unlock()
}

// retryDue is when a run whose drive failed may be driven again, zero for any other.
func (w *Worker) retryDue(uid string) time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.retries[uid].due
}

// retryPending drives on the runs nothing drives: a transient kata failure left them half-reported or half-admitted, or their
// recovery could not be saved. The Project loop calls it at least every minute, and at next, when the first of the runs that wait
// after a failure is due (zero for none). Until the lease has been settled once (leaseSettled) it drives only what starts nothing
// (ADR-0006 "Recovery order").
func (w *Worker) retryPending(ps *projectState, leaseSettled bool) (next time.Time) {
	journals, _, err := w.store.Scan()
	if err != nil { // the readable journals are still driven; the unreadable runs are retried by the next scan
		if msg := err.Error(); w.scanErr.Load() == nil || *w.scanErr.Load() != msg {
			w.scanErr.Store(&msg)
			w.opt.Log("journals: %v", err)
		}
	} else if w.scanErr.Load() != nil {
		w.scanErr.Store(nil)
	}
	for _, j := range journals {
		if j.ProjectUID != ps.project.UID || j.Executor != w.opt.Config.Executor {
			continue
		}
		waits := !leaseSettled && !j.startsNothing()
		switch {
		case waits && w.isStopping():
			w.settleFlight(j.RunUID, false) // the next start finds it as it is
		case !j.owes() && w.inFlight(j.RunUID):
			w.handedOn(j.RunUID) // settled or held by another path since; a resume may have come after the scan
		}
		switch step := j.driveStep(); {
		case step == driveNone:
			w.dropRetry(j.RunUID)
			if w.holdsSlotOf(ps, j.RunUID) {
				_ = w.syncSlot(ps, j.RunUID) // a held run whose process has since gone no longer takes a slot
			}
		case waits:
			// recoverProject drives it once the lease is settled
		case step == driveAdmit && !w.holdsSlotOf(ps, j.RunUID):
			// prepare saved this journal but has not bound its slot yet; RequestRun or the Project schedule spawns it next
		default:
			if due := w.retryDue(j.RunUID); w.clock.Now().Before(due) {
				if next.IsZero() || due.Before(next) {
					next = due
				}
				continue
			}
			w.spawn(ps, j.RunUID)
		}
	}
	w.syncLostSlots(ps, journals)
	return next
}

// advance drives a run from the phase its journal is in to settled. Each step saves before it acts; a step that
// cannot finish returns its error and the run stays where it is for retryPending or the next start. An attempt found under
// way at the first step is one nothing in this worker drives any more, so it is recovered; found later, it is advance's own.
// A cancel that overtook a step changes neither: the run is looked at again as it was.
func (w *Worker) advance(ctx context.Context, ps *projectState, uid string) (err error) {
	defer func() {
		w.noteHook(err)
		w.dropCancelSignal(uid)
		if j, lerr := w.store.Load(uid); lerr == nil {
			if j.Phase == PhaseFinished || j.Phase == PhaseSettled {
				w.dropInputs(uid)
			}
		}
		_ = w.syncSlot(ps, uid)
		w.kick(ps) // a slot or an overlap gate may have opened: queued occurrences are due another look
	}()
	for first := true; ctx.Err() == nil && !w.halted.Load(); {
		j, err := w.store.Load(uid)
		if err != nil {
			return err
		}
		switch j.driveStep() {
		case driveAdmit:
			err = w.admit(ctx, ps, j)
		case driveReopen:
			err = w.reopen(ctx, j)
		case driveLaunch:
			err = w.launch(ctx, j)
		case driveWatch:
			err = w.watchHC(ctx, j)
		case driveReport:
			err = w.report(ctx, ps, j)
		case driveNone:
			return nil
		case driveRecover:
			if !first {
				return fmt.Errorf("run is %s, left there by its own attempt", j.Phase)
			}
			err = w.recoverRun(ctx, j)
		}
		if errors.Is(err, errRunCancelled) {
			continue // the cancel request came first: the next pass concludes it
		}
		if err != nil {
			return err
		}
		first = false
	}
	return ctx.Err()
}

// recoverRun classifies an attempt found under way that nothing drives: an earlier worker's, or one of this worker whose save
// failed. A launch with no start record may have delivered the
// prompt, and a start record with no exit status means the worker stopped while the agent ran; neither is ever
// repeated (ADR-0005, ADR-0006).
func (w *Worker) recoverRun(ctx context.Context, j *Journal) error {
	switch r := w.life(j).recover(j); r.Step {
	case recoverHold:
		return w.hold(j, r.Hold, r.Detail)
	case recoverConcludeCancel:
		return w.concludeCancel(j) // asked to stop and its process is provably gone
	case recoverConclude:
		return w.conclude(ctx, j)
	}
	return fmt.Errorf("run is %s, which recovery cannot classify", j.Phase)
}

func (w *Worker) record(uid, point string, transition func(j *Journal, at time.Time) error) error {
	_, err := w.store.Update(uid, point, func(j *Journal) error { return transition(j, w.clock.Now().UTC()) })
	return err
}

func (w *Worker) finish(uid string, o *Outcome) error {
	return w.record(uid, "finished", func(j *Journal, at time.Time) error { return j.finish(o, at) })
}

// endAttempt records the end of an attempt. Its summary goes to kata and the journal, so the run's secrets are masked
// in it here, where every outcome of a step or a run passes (ADR-0009).
func (w *Worker) endAttempt(j *Journal, o *Outcome) error {
	o.Summary = maskSecrets(o.Summary, w.secretValues(j))
	if j.Workflow == nil {
		return w.finish(j.RunUID, o)
	}
	return w.record(j.RunUID, "step-concluded", func(j *Journal, at time.Time) error { return j.concludeStep(o, at) })
}

// hold records an uncertain outcome: kata will get `unknown` with the reason first (ADR-0005). It was decided from j, so a
// cancel saved since j was read refuses it with errRunCancelled: the run is looked at again with the cancel known.
func (w *Worker) hold(j *Journal, reason, detail string) error {
	return w.saveHold(j, reason, detail, j.Cancel != nil)
}

// saveHold is hold for a caller that says whether the hold stands with a cancel saved.
func (w *Worker) saveHold(j *Journal, reason, detail string, despiteCancel bool) error {
	detail = maskSecrets(detail, w.secretValues(j))
	defer w.dropHCEnv(j) // a held attempt's hc-exec will not consume it, and it holds the run's secrets
	return w.record(j.RunUID, "held", func(j *Journal, at time.Time) error {
		if j.Cancel != nil && !despiteCancel {
			return errRunCancelled
		}
		if err := j.hold(reason, detail, at); err != nil {
			return err
		}
		// What the run has cost so far, so a spend limit counts a held run: resumed attempts, concluded steps and the
		// held attempt. A resume moves the held attempt into CarriedCost, so the sum stays the same.
		j.Outcome.CostUSD = addPtr(sumStepCost(j.Steps), addPtr(j.CarriedCost, w.heldCost(j)))
		return nil
	})
}

// preAdmissionHold ends a run before kata saw it: no observation, no Issue write, slot and gate released (ADR-0005).
func (w *Worker) preAdmissionHold(j *Journal, reason, detail string) error {
	return w.record(j.RunUID, "held-before-admission", func(j *Journal, at time.Time) error {
		return j.holdBeforeAdmission(reason, detail, at)
	})
}

func (w *Worker) qualified(j *Journal, shortID string) string { return j.ProjectName + "#" + shortID }

// admit is ADR-0002's order: confirm the lease generation, resolve the per-run Issue, then send the revision-0
// running observation. Only a created or replayed reply authorizes execution.
func (w *Worker) admit(ctx context.Context, ps *projectState, j *Journal) error {
	if err := w.checkRoute(ctx, ps, false); err != nil {
		return fmt.Errorf("cannot confirm the kata route: %w", err)
	}
	state := w.renewLease(ctx, ps, j.ProjectID)
	if state.Unknown {
		return errors.New(state.Why())
	}
	if !state.Held || state.Generation != j.Generation {
		return w.preAdmissionHold(j, HoldAdmissionRejected, fmt.Sprintf("the Project's lease is no longer held at generation %d (%s)", j.Generation, state.Why()))
	}
	// The route check above may have read a policy or grant the job listing has not yet set the job aside for: kata would
	// refuse the run, so no per-run Issue is made for it.
	if hold, why := w.admissionBlock(ps, j); why != "" {
		if err := w.closeRefusedIssue(ctx, j, why, false); err != nil {
			return err
		}
		poke(ps.wake)
		return w.preAdmissionHold(j, hold, why)
	}
	if j.Issue == nil {
		issue, err := w.resolveIssue(ctx, j)
		if err != nil {
			if refused(err) {
				return w.preAdmissionHold(j, HoldCreateRejected, err.Error())
			}
			return err
		}
		if _, err := w.store.Update(j.RunUID, "issue-resolved", func(j *Journal) error { j.Issue = issue; return nil }); err != nil {
			return err
		}
		j.Issue = issue
	}
	obs := w.observation(j, cronjob.RunRunning, "admitted "+j.JournalID, 0)
	run, err := w.opt.Kata.Observe(ctx, j.ProjectID, obs)
	switch {
	case errors.Is(err, ErrConflict):
		return w.preAdmissionHold(j, HoldAdmissionRejected, "kata holds a different observation of this run: "+err.Error())
	case isExecutionNotEnabled(err):
		msg := executionRefusal(err)
		if err := w.closeRefusedIssue(ctx, j, msg, true); err != nil {
			return err // tried again: the comment and the close are keyed
		}
		if isStaleDefinition(err) { // kata lacks this definition (yet): not a policy, so the job is not set aside
			return w.preAdmissionHold(j, HoldAdmissionRejected, msg)
		}
		w.refuseJob(ps, j.JobUID, j.DefinitionEventUID, msg)
		return w.preAdmissionHold(j, HoldExecutionNotEnabled, msg)
	case isObserveDenied(err):
		msg := err.Error() // apiError's words for the refusal, with kata's hint naming the grant
		if err := w.closeRefusedIssue(ctx, j, msg, true); err != nil {
			return err // tried again: the comment and the close are keyed
		}
		// kata's capabilities say so too: read them again and list the jobs again, which then sets every job aside
		_ = w.checkRoute(ctx, ps, true)
		poke(ps.wake)
		return w.preAdmissionHold(j, HoldObserveDenied, msg)
	case err != nil:
		return err
	}
	_, err = w.store.Update(j.RunUID, "admitted", func(j *Journal) error { return j.admit(run.Revision, obs.Message) })
	return err
}

// admissionBlock is the hold and the reason when the daemon's execution policy or the worker's missing observe grant, as the
// last route check read them, keeps the run's job from running; empty when nothing does or the job is no longer listed.
func (w *Worker) admissionBlock(ps *projectState, j *Journal) (hold, why string) {
	w.mu.Lock()
	job, listed := ps.jobs[j.JobUID]
	policy := ps.route.execution
	w.mu.Unlock()
	if !listed {
		return "", ""
	}
	switch why := executionProblem(policy, job, nil); why {
	case "":
		return "", ""
	case observeProblem:
		return HoldObserveDenied, why
	default:
		return HoldExecutionNotEnabled, why
	}
}

func (w *Worker) observation(j *Journal, status cronjob.RunStatus, message string, revision int64) Observation {
	o := Observation{
		RunUID: j.RunUID, JobUID: j.JobUID, DefinitionEventUID: j.DefinitionEventUID, OccurrenceKey: j.OccurrenceKey,
		Executor: j.Executor, Actor: j.Actor, Status: status, Message: truncateSummary(message), StartedAt: j.StartedAt, ExpectedRevision: revision,
	}
	if j.Issue != nil {
		o.IssueUID = j.Issue.UID
	}
	if j.Workflow != nil {
		o.WorkflowUID, o.WorkflowDefinitionEventUID = j.Workflow.UID, j.Workflow.EventUID
	}
	o.Sessions, o.SessionsIncomplete = sessionsOf(j)
	if ps := w.projectNamed(j.ProjectName); ps != nil && w.hasFeature(ps, featureRunSummaryV2) {
		o.V2 = summaryV2(j, status, message)
	}
	return o
}

// sessionsOf is the agent sessions a run used, as its journal records them, for kata's record of what ran: the omp
// session of a prompt job and of each prompt step of a workflow (a step in flight shows the run's own launch record),
// and the session a resume continued. incomplete says an attempt ran under an agent whose session the worker cannot name
// (an hc terminal, or a program that is not omp), so the list is not all of what ran.
func sessionsOf(j *Journal) (sessions []cronjob.RunSession, incomplete bool) {
	if j.Notify != nil {
		return nil, false
	}
	isOmp := func(p Profile) bool { return !p.isHC() && ompext.IsOmp(p.command()) }
	omp := isOmp(j.Profile)
	add := func(id, step string) {
		if id != "" {
			sessions = append(sessions, cronjob.RunSession{Agent: ompext.Program, SessionID: id, Step: step})
		}
	}
	if j.Workflow == nil {
		if j.Launch != nil || j.Exit != nil || j.Resume != nil || j.Outcome != nil {
			if !omp {
				return nil, true
			}
			if j.Resume != nil {
				add(j.Resume.SessionID, "")
			}
			add(j.Launch.session(), "")
		}
		return sessions, false
	}
	active := j.activeStep()
	for i, r := range j.Steps {
		if stepKind(j, i) != cronjob.StepPrompt {
			continue
		}
		launch := r.Launch
		if i == active {
			launch = j.Launch
		}
		if launch == nil && r.Exit == nil && i != active {
			continue // a prompt step that never ran
		}
		p := j.Workflow.Steps[i].Profile
		if j.Workflow.Steps[i].ProfileName == "" {
			p = j.Profile
		}
		if !isOmp(p) {
			incomplete = true
			continue
		}
		add(launch.session(), r.Key)
	}
	if j.Resume != nil && omp {
		add(j.Resume.SessionID, "") // after the steps, so a session a step already names keeps its step
	}
	return sessions, incomplete
}

// resolveIssue creates the per-run Issue with the idempotency key tern-kata:<run uid>, force_new and the run marker, or reads the job's existing one.
func (w *Worker) resolveIssue(ctx context.Context, j *Journal) (*JournalIssue, error) {
	p := j.IssuePolicy
	if p.Kind == cronjob.IssueExisting {
		issue, err := w.opt.Kata.ShowIssue(ctx, j.ProjectID, p.UID)
		if err != nil {
			return nil, err
		}
		if !issue.Open() && j.Notify == nil { // a notify run has no readiness requirement
			return nil, &APIError{Status: 409, Message: fmt.Sprintf("Issue %s is closed; reopen it first", issue.ShortID)}
		}
		if j.Notify == nil {
			p, err := w.parked(ctx, issue)
			if err != nil {
				return nil, err
			}
			if p != nil {
				return nil, &APIError{Status: 409, Message: fmt.Sprintf("Issue %s is parked (%s)", issue.ShortID, p.reason)}
			}
		}
		return &JournalIssue{UID: issue.UID, Ref: w.qualified(j, issue.ShortID), Title: issue.Title, Body: issue.Body, Existing: true}, nil
	}
	title := p.Title + " — " + j.Occurrence.UTC().Format(time.RFC3339Nano)
	metadata := map[string]any{"tern_kata.run": j.RunUID}
	for key, offset := range map[string]*int64{"scheduled_on": p.ScheduledOffsetSeconds, "deadline_on": p.DeadlineOffsetSeconds} {
		if offset != nil {
			metadata[key] = j.Occurrence.Add(time.Duration(*offset) * time.Second).UTC().Format(time.RFC3339)
		}
	}
	issue, err := w.opt.Kata.CreateIssue(ctx, j.ProjectID, j.Actor, "tern-kata:"+j.RunUID, title, p.Body, metadata)
	if err != nil {
		return nil, err
	}
	return &JournalIssue{UID: issue.UID, Ref: w.qualified(j, issue.ShortID), Title: title, Body: p.Body}, nil
}

// secrets reads each secret_refs source for one step. A value stays in this map and the child's environment; it
// is never written to kata or the journal (ADR-0009).
func (w *Worker) secrets(j *Journal) (map[string]string, error) {
	out := map[string]string{}
	pc, served := w.opt.Config.project(j.ProjectName)
	for env, name := range j.SecretRefs {
		if reservedEnvName(env, envname.CaseInsensitive) {
			return nil, fmt.Errorf("secret %q would set %s, a reserved name", name, env)
		}
		if !served || !pc.allowsSecret(name) {
			return nil, fmt.Errorf("secret %q is not available to Project %s in worker.toml", name, j.ProjectName)
		}
		value, err := w.opt.Config.readSecret(name)
		if err != nil {
			return nil, err
		}
		out[env] = value
	}
	return out, nil
}

// promptKeptKata are the kata variables a prompt step keeps: the routing and credential names kata's CLI needs to reach
// the worker's daemon, and KATA_CLOSE_TRANSCRIPT_ENABLED, the user's own choice for close transcripts
// (ompext.CloseTranscriptOpen leaves it to them; an omp step whose choice is open gets `auto`, ompext.WithCloseTranscript).
// Every other KATA_* name (kata-plugin's steering variables among them) is dropped.
var promptKeptKata = map[string]bool{
	"KATA_HOME": true, "KATA_SERVER": true, "KATA_DAEMON": true, "KATA_AUTH_TOKEN": true, "KATA_AUTH_TOKEN_FILE": true,
	"KATA_TRUST_PRIVATE_NETWORK": true, "KATA_ALLOW_INSECURE": true, ompext.KataSwitch: true,
}

// childEnv is the worker's environment for a prompt step (ADR-0009): without TERN_KATA_ internals, every KATA_*
// except the routing and credential names and the variables the [secrets] env sources read, plus the actor and the
// step's secrets. For an omp program it adds the close-transcript variables (ompext.WithCloseTranscript):
// KATA_CLOSE_TRANSCRIPT_ENABLED=auto with TERN_KATA_CLOSE_TRANSCRIPT=auto, or TERN_KATA_CLOSE_TRANSCRIPT=on, unless the
// user's choice decides. The decision reads the worker's own environment, whose TERN_KATA_CLOSE_TRANSCRIPT marker the
// scrubbed copy no longer holds.
func childEnv(ctx context.Context, program, actor string, secrets map[string]string, hidden map[string]bool) []string {
	return childEnvWithKataVersion(program, actor, secrets, hidden, func() string { return ompext.PathKataVersion(ctx) })
}

// childEnvWithKataVersion is childEnv with the version lookup passed in: kataVersion names the kata CLI the step runs, which
// decides how close transcripts are left on (ompext.WithCloseTranscript, for an omp program only).
func childEnvWithKataVersion(program, actor string, secrets map[string]string, hidden map[string]bool, kataVersion func() string) []string {
	environ := os.Environ()
	return ompext.WithCloseTranscript(program, promptEnv(environ, actor, secrets, hidden, envname.CaseInsensitive), environ, envname.CaseInsensitive, kataVersion)
}

// reservedEnvName reports whether name is one the worker keeps for itself: TERN_KATA_* and KATA_*. Names compare
// case-insensitively when caseInsensitive (Windows).
func reservedEnvName(name string, caseInsensitive bool) bool {
	name = envname.Key(name, caseInsensitive)
	return strings.HasPrefix(name, "TERN_KATA_") || strings.HasPrefix(name, "KATA_")
}

func promptEnv(environ []string, actor string, secrets map[string]string, hidden map[string]bool, caseInsensitive bool) []string {
	env := append(scrubbedEnv(environ, hidden, promptKeptKata, caseInsensitive), "KATA_AUTHOR="+actor)
	for k, v := range secrets {
		env = append(env, k+"="+v)
	}
	return env
}

// scrubbedEnv is environ without the hidden names (already keyed for caseInsensitive) and the reserved ones except
// those in keep. Every child the worker starts gets its environment from here.
func scrubbedEnv(environ []string, hidden, keep map[string]bool, caseInsensitive bool) []string {
	var env []string
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		name = envname.Key(name, caseInsensitive)
		if hidden[name] || reservedEnvName(name, caseInsensitive) && !keep[name] {
			continue
		}
		env = append(env, kv)
	}
	return env
}

// ownDaemonEnv gives the omp of one agent the worker starts a daemon of its own, in a new folder (0700) inside dir. omp's per-user
// daemon keeps the environment of the omp that started it for its whole life and hands it to what it starts for other
// sessions, so a run must neither start nor join the user's: its environment holds the job's secrets and the worker's
// actor. The user's own OMP_DAEMON_DIR and OMP_DAEMON_TCP name a shared daemon too, so these replace them. omp's nested
// omp processes inherit them; an omp without the variable ignores it, as any other program does. The folder is never
// removed here: the daemon leaves on its own once nothing holds it, and goes on writing there until then.
func ownDaemonEnv(dir string) ([]string, error) {
	dir, err := filepath.Abs(dir) // omp resolves a relative one against its own working directory
	if err != nil {
		return nil, err
	}
	if dir, err = os.MkdirTemp(dir, ompDaemonPrefix); err != nil {
		return nil, err
	}
	// omp puts a socket whose path would not fit under /tmp/omp-<uid>, so the folder's length needs no care.
	// omp fills an empty variable from its .env files, hence the space: its address and grace parsers trim, so blank counts
	// as unset there. The user's own grace, "never exit" (-1) included, would keep a daemon per attempt.
	return []string{"OMP_DAEMON_DIR=" + dir, "OMP_DAEMON_TCP= ", "OMP_DAEMON_IDLE_GRACE_MS= ", "OMP_DAEMON_RESUME_LEASE_GRACE_MS= "}, nil
}

func (w *Worker) launch(ctx context.Context, j *Journal) error {
	if j.Cancel != nil {
		return w.concludeCancel(j)
	}
	if j.Notify == nil && j.Workflow == nil && j.Inputs { // a workflow resolves them per step, once the step is marked running
		values, stop, err := w.inputsFor(ctx, j, j.firstLaunch())
		if stop || err != nil {
			return err
		}
		ctx = withInputs(ctx, values)
	}
	switch {
	case j.Notify != nil:
		return w.notify(ctx, j)
	case j.Workflow != nil:
		return w.workflowStep(ctx, j)
	}
	return w.runPrompt(ctx, j, attemptSpec{dir: w.store.RunDir(j.RunUID), task: j.Prompt, profile: j.Profile})
}

// failAttempt records an attempt that certainly never ran, so the failure is not uncertain: a prompt job's run fails,
// a workflow step fails (and is retried when it has retries left). A run asked to stop meanwhile ends cancelled instead.
func (w *Worker) failAttempt(j *Journal, reason string) error {
	o := j.withCarried(&Outcome{Status: cronjob.RunFailed, Summary: maskSecrets(reason, w.secretValues(j))})
	point := "finished"
	if j.Workflow != nil {
		point = "step-concluded"
	}
	w.store.noteProcess(j.RunUID, func(j *Journal) { j.Phase, j.Launch, j.HC = PhaseAdmitted, nil, nil })
	return w.record(j.RunUID, point, func(j *Journal, at time.Time) error { return j.failToStart(o, at) })
}

// promptInput is what the attempt's prompt is built from, and the session a resumed attempt asks omp to continue.
func (w *Worker) promptInput(ctx context.Context, j *Journal, sp attemptSpec) (in PromptInput, resumeID string) {
	attempt := j.attempt()
	in = PromptInput{
		Actor: j.Actor, IssueRef: j.Issue.Ref, IssueTitle: j.Issue.Title, IssueBody: j.Issue.Body, ExistingIssue: j.Issue.Existing,
		JobName: j.JobName, RunUID: j.RunUID, Occurrence: OccurrenceKey(j.Occurrence), Task: sp.task, Attempt: attempt, NewCommits: j.NewCommits,
		Inputs: inputsOf(ctx),
	}
	if sp.plan != nil {
		in.Step = &StepInput{Workflow: j.Workflow.Name, About: j.Workflow.About, Key: sp.plan.Key, Number: sp.index + 1, Count: len(j.Workflow.Steps), Failure: sp.failure}
		in.Attempt = sp.tries
	}
	if attempt > 1 && j.Resume != nil {
		resumeID = j.Resume.SessionID
		in.Resumed = &ResumeNote{Hold: j.Resume.Hold, Detail: j.Resume.Detail}
	}
	return in, resumeID
}

func (w *Worker) runPrompt(ctx context.Context, j *Journal, sp attemptSpec) error {
	if j.PersistentAgent != "" {
		return w.runWake(ctx, j, sp)
	}
	secrets, err := w.secrets(j)
	if err != nil {
		return w.hold(j, HoldSecretUnavailable, err.Error())
	}
	in, resumeID := w.promptInput(ctx, j, sp)
	if sp.profile.isHC() {
		in.Inputs = nil // an hc terminal gets its prompt as an argument, which hc and the process list show: inputs go by environment only
	}
	var self string // the tern-kata binary an hc agent reports its result through
	if sp.profile.isHC() {
		if self, err = os.Executable(); err != nil {
			return w.failAttempt(j, "cannot start the agent: the tern-kata binary cannot be found: "+err.Error())
		}
		in.ReportBin = self
	}
	prompt, err := BuildPrompt(in)
	if err != nil {
		return w.hold(j, HoldInvalidPrompt, err.Error())
	}
	promptFile := filepath.Join(sp.dir, "prompt.md")
	if err := replaceFile(promptFile, []byte(prompt)); err != nil {
		return w.hold(j, HoldInvalidPrompt, "the prompt could not be written: "+err.Error())
	}
	if sp.profile.isHC() {
		return w.runHC(ctx, j, sp, in.Attempt, prompt, self, secrets)
	}
	cwd := cmp.Or(j.Checkout, w.store.RunDir(j.RunUID))
	program, err := exec.LookPath(sp.profile.command())
	if err != nil {
		return w.failAttempt(j, "cannot start the agent: "+err.Error())
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return w.failAttempt(j, fmt.Sprintf("cannot start the agent: checkout %s is not a directory", cwd))
	}
	if err := os.MkdirAll(sessionFolder(sp.dir), 0o700); err != nil {
		return w.hold(j, HoldExecutionError, err.Error())
	}
	// tern-kata's omp extension names the run's session to the agent's `kata close`. It is written per attempt so the
	// run uses its own binary's extension, which another tern-kata build sharing a folder could rewrite before omp loads it.
	var extension string
	if ompext.IsOmp(program) {
		if extension, err = ompext.Install(sp.dir); err != nil {
			return w.hold(j, HoldExecutionError, "the omp extension could not be written: "+err.Error())
		}
	}
	var maxCost float64
	if j.MaxCostUSD > 0 {
		if spent := j.spent(); j.capSpent(spent) {
			return w.failAttempt(j, "stopped at its cost cap: "+j.capSpentText(*spent))
		} else if spent != nil {
			maxCost = j.MaxCostUSD - *spent
		} else {
			maxCost = j.MaxCostUSD
		}
		if resumeID != "" { // omp's gate starts a resumed session at that file's spend, which is already counted above
			maxCost += seededCost(sessionFolder(sp.dir), resumeID)
		}
	}
	daemonEnv, err := ownDaemonEnv(sp.dir)
	if err != nil {
		return w.hold(j, HoldExecutionError, "the folder for omp's daemon could not be made: "+err.Error())
	}
	cmd := exec.Command(program, agentArgs(sp.profile, sp.dir, promptFile, resumeID, extension, maxCost)...)
	cmd.Dir = cwd
	cmd.Env = append(childEnv(ctx, program, j.Actor, secrets, w.opt.Config.secretEnvNames(envname.CaseInsensitive)), inputEnv(inputsOf(ctx))...)
	cmd.Env = append(cmd.Env, daemonEnv...) // last, so it wins over an inherited value
	if err := ctx.Err(); err != nil {
		return err // the worker stopped while the kata version was looked up: start nothing, the journal is still unmarked
	}
	cmd.Stdin = nil // /dev/null: omp reads an open stdin to EOF as prompt text
	cmd.WaitDelay = 5 * time.Second
	isolate(cmd)
	session := &promptSession{dir: sessionFolder(sp.dir), resumeID: resumeID}
	parser := &agentParser{onSession: func(id string) { w.recordSession(session, j.RunUID, id) }}
	stdout := &lineSink{parser: parser, file: openCapped(w.store.hooks, filepath.Join(sp.dir, "output.jsonl"), 8<<20)}
	stderr := newTailSink(w.store.hooks, filepath.Join(sp.dir, "stderr.log"))
	defer stdout.close()
	defer stderr.close()
	cmd.Stdout, cmd.Stderr = stdout, stderr

	exit, err := w.supervise(ctx, j, cmd, session)
	if se, ok := errors.AsType[startError](err); ok {
		return w.failAttempt(j, "cannot start the agent: "+se.Error())
	}
	if err != nil {
		return err
	}
	stdout.flush()
	result := parser.Result()
	values := w.secretValues(j)
	result.FinalText, result.ErrorText = maskSecrets(result.FinalText, values), maskSecrets(result.ErrorText, values)
	result.CostCapNotice = maskSecrets(result.CostCapNotice, values)
	result.CostUSD = w.attemptCost(j, sp.dir, result.CostUSD)
	tail := maskSecrets(stderr.tailText(), values)
	exit.Unrecorded = lossOf(stdout.file, stderr.file)
	if _, err := w.store.Update(j.RunUID, "exited", func(j *Journal) error {
		result.StderrTail = tail
		return j.markExited(exit, &result)
	}); err != nil {
		return err
	}
	w.logUnrecorded(j, exit)
	j, err = w.store.Load(j.RunUID)
	if err != nil {
		return err
	}
	return w.conclude(ctx, j)
}

// startError is a process that could not be started: nothing ran, so the failure is certain.
type startError struct{ error }

func (w *Worker) timeLeft(j *Journal) time.Duration {
	if j.Workflow != nil && !j.ExpiresAt.IsZero() {
		return j.ExpiresAt.Sub(w.clock.Now())
	}
	return time.Duration(j.TimeoutSeconds) * time.Second
}

// promptSession is what only an agent step has: the folder omp keeps its session in, the session a resumed attempt asks
// for and the one the agent names. omp may name it before the start record is saved: a save of the id then finds no launch record and does
// nothing, and supervise saves the held id right after the start record. A failed start save leaves nothing to write to.
type promptSession struct {
	dir, resumeID string
	mu            sync.Mutex
	id            string
}

func (s *promptSession) name(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.id = id
}

// named is the id the agent printed, "" when it has not.
func (s *promptSession) named() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.id
}

// recordSession holds the session id the agent named and saves it into the start record when there is one. Before the
// start record is saved there is no launch record, and the save is skipped (see promptSession).
func (w *Worker) recordSession(s *promptSession, runUID, id string) {
	s.name(id)
	_, err := w.store.Update(runUID, "session", func(j *Journal) error {
		if j.Launch == nil {
			return errUnchanged
		}
		j.Launch.SessionID = id
		return nil
	})
	if w.noteHook(err); err != nil && !errors.Is(err, ErrKilled) {
		w.opt.Log("run %s: the session %s could not be saved: %v", runUID, id, err)
	}
}

// supervise starts cmd and waits for it: the `launching` mark, the start record, the wait with the run's expiry (SIGTERM,
// then SIGKILL after 10 s, ADR-0006) and the exit record's contents. A worker stop kills the group and leaves the journal
// `started`, which the next start finds interrupted. The caller saves the returned exit record. For an agent step (session
// not nil) the start record carries its session folder and the session a resumed attempt asks for; a session the agent
// named before that record was saved follows it as its own save.
func (w *Worker) supervise(ctx context.Context, j *Journal, cmd *exec.Cmd, session *promptSession) (*ExitRecord, error) {
	runtime.LockOSThread() // the parent-death signal follows the thread that started the child
	defer runtime.UnlockOSThread()
	// The expiry counts from before the agent is launched, not from when its start record is saved: starting a process
	// and saving that record can take long, and the run shows as running from the `launching` mark on.
	deadline := w.clock.Now().Add(w.timeLeft(j))
	if _, err := w.store.Update(j.RunUID, "launching", func(j *Journal) error {
		return j.markLaunching()
	}); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, startError{err}
	}
	launch, err := adopt(cmd)
	if err != nil {
		_ = cmd.Wait()
		return nil, startError{err}
	}
	launch.At = w.clock.Now().UTC()
	if session != nil {
		launch.SessionDir, launch.SessionID = session.dir, session.resumeID
	}
	w.store.noteProcess(j.RunUID, func(j *Journal) { _ = j.markStarted(launch) })
	if _, err := w.store.Update(j.RunUID, "started", func(j *Journal) error {
		return j.markStarted(launch)
	}); err != nil {
		stopped, stop := context.WithCancel(ctx)
		stop() // a context that has ended kills the group at once
		_, _ = w.terminateGroup(stopped, launch)
		_ = cmd.Wait()
		return nil, err
	}
	if session != nil {
		if id := session.named(); id != "" {
			w.recordSession(session, j.RunUID, id)
		}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timedOut := false
	var waitErr error
	cancel := w.cancelSignalOf(j.RunUID)
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		_, _ = w.terminateGroup(ctx, launch) // kills at once: ctx has ended
		//nolint:errcheck // waits for the exit; the run's error is ctx's
		<-done
		return nil, ctx.Err() // the journal stays started: the next start finds it interrupted
	case <-cancel.ch:
		if waitErr, err = w.stopAndWait(ctx, launch, done); err != nil {
			return nil, err
		}
	case <-w.clock.After(deadline.Sub(w.clock.Now())):
		timedOut = true
		if waitErr, err = w.stopAndWait(ctx, launch, done); err != nil {
			return nil, err
		}
	}
	exit := &ExitRecord{At: w.clock.Now().UTC(), TimedOut: timedOut}
	exit.Code, exit.Signal = exitStatus(cmd, waitErr)
	return exit, nil
}

// exitStatus is the code and signal the process ended with. Wait returns ErrWaitDelay when the process exited but a
// descendant kept its output pipes open: that is the process's own exit, not a failure to wait.
func exitStatus(cmd *exec.Cmd, waitErr error) (code int, signal string) {
	if ee, ok := errors.AsType[*exec.ExitError](waitErr); ok {
		return ee.ExitCode(), exitSignal(ee.ProcessState)
	}
	if errors.Is(waitErr, exec.ErrWaitDelay) && cmd.ProcessState != nil {
		return cmd.ProcessState.ExitCode(), exitSignal(cmd.ProcessState)
	}
	if waitErr != nil {
		return -1, ""
	}
	return 0, ""
}

// stopAndWait stops the run's group by the termination policy and returns what the process answered. An error means
// the worker stopped first (the journal stays `started`).
func (w *Worker) stopAndWait(ctx context.Context, launch *LaunchRecord, done <-chan error) (waitErr error, err error) {
	_, err = w.terminateGroup(ctx, launch)
	waitErr = <-done
	if err != nil {
		return nil, err
	}
	return waitErr, nil
}

func (w *Worker) conclude(ctx context.Context, j *Journal) error {
	command := j.activeIsCommand()
	var proof GroupProof
	if j.Launch != nil {
		proof = w.life(j).Group(j.Launch)
	}
	if command && j.Launch != nil && j.Cancel == nil && !j.Exit.TimedOut && !proof.Gone() {
		// A command that ended by itself leaves a process that is not the worker's to guess about: it may still be doing
		// what the command began. One the worker stopped (timeout, abandon) is stopped completely below.
		return w.hold(j, HoldGroupUnproven, exitedHold("command", j.Launch.PGID, proof))
	}
	if j.Launch != nil && !proof.Gone() {
		proof, err := w.terminateGroup(ctx, j.Launch)
		if err != nil {
			return err
		}
		w.noteGroup(j.RunUID, j.Launch, proof)
		if !proof.Gone() {
			return w.hold(j, HoldGroupUnproven, exitedHold("agent", j.Launch.PGID, proof))
		}
	}
	if j.Cancel != nil {
		return w.concludeCancel(j)
	}
	if hold, detail := providerHold(j); hold != "" {
		return w.hold(j, hold, detail)
	}
	var outcome *Outcome
	if command {
		var tail string // a log that lost output has no tail to put in a summary (ADR-0008)
		if j.Exit.Unrecorded == "" {
			tail = maskedCommandTail(w.attemptDir(j), w.secretValues(j))
		}
		outcome = classifyCommand(j, tail)
	} else {
		outcome = j.withCarried(classify(j))
	}
	return w.endAttempt(j, outcome)
}

// commentKey is the idempotency key of the run's comment of the given kind. A resumed attempt gets its own, so its
// comment is not swallowed as a replay of the first attempt's.
func (j *Journal) commentKey(kind string) string {
	key := "tern-kata:" + j.RunUID + ":comment:" + kind
	if a := j.attempt(); a > 1 {
		key += fmt.Sprintf(":a%d", a)
	}
	return key
}

// classify is the rule of ADR-0009: exit 0 and a terminal agent_end whose last assistant message stopped normally is
// succeeded; anything else is failed with the cause first. The summary is the final assistant message, cut to kata's bound.
func classify(j *Journal) *Outcome {
	r, e := j.Result, j.Exit
	final := strings.TrimSpace(r.FinalText)
	var reason string
	switch {
	case e.TimedOut:
		reason = fmt.Sprintf("timed out after %s", time.Duration(j.TimeoutSeconds)*time.Second)
	case e.Signal != "":
		reason = "the agent was ended by " + e.Signal
	case j.capped():
		reason = "stopped at its cost cap: " + r.CostCapNotice
	case e.Code != 0:
		reason = fmt.Sprintf("the agent exited with status %d", e.Code)
	case !r.Terminal:
		reason = "the agent exited without finishing a turn (no agent_end)"
	case r.StopReason != "stop":
		reason = "the agent stopped with " + cmp.Or(r.StopReason, "no stop reason")
	}
	switch {
	case reason == "" || j.capped(): // the gate's notice already says why
	case r.ErrorText != "":
		reason += ": " + r.ErrorText
	case r.StderrTail != "":
		reason += ": " + r.StderrTail
	}
	o := &Outcome{InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, CostUSD: r.CostUSD}
	if reason == "" {
		o.Status, o.Summary = cronjob.RunSucceeded, cmp.Or(final, "(the agent gave no final message)")
	} else {
		o.Status, o.Summary = cronjob.RunFailed, reason
		if final != "" {
			o.Summary += "\n\n" + final
		}
	}
	if e.TimedOut && j.Workflow == nil { // a workflow's run summary is led by its own finish, not by a step's
		o.Summary = cronjob.ReasonMessage(cronjob.ReasonTimeout, o.Summary)
	}
	o.Summary = truncate(o.Summary, maxSummaryBytes)
	return o
}

// report sends what the run owes kata: the final observation first (it never waits for an Issue write), then the
// comment and label the closure check calls for (ADR-0009), and for a held run the inbox request to the Issue's owner or
// author (ADR-0005). Every write is an intent saved before it is sent, and nothing is sent while the Project's route is
// unconfirmed (ADR-0004).
func (w *Worker) report(ctx context.Context, ps *projectState, j *Journal) error {
	w.noteOutcome(j)
	w.noteCommit(j)
	if err := w.checkRoute(ctx, ps, false); err != nil {
		return fmt.Errorf("cannot confirm the kata route: %w", err)
	}
	var planErr error // why the comment and label could not be planned yet
	if len(j.Intents) == 0 || j.IntentsPartial {
		var intents []Intent
		intents, planErr = w.planIntents(ctx, j)
		var err error
		if j, err = w.store.Update(j.RunUID, "intents-planned", func(j *Journal) error {
			j.Intents, j.IntentsPartial = intents, planErr != nil
			return nil
		}); err != nil {
			return err
		}
	}
	for i := range j.Intents {
		if j.Intents[i].Done || j.Intents[i].Inspect != "" {
			continue
		}
		var err error
		if j, err = w.deliver(ctx, j, i); err != nil {
			return err
		}
	}
	if j.IntentsPartial {
		return fmt.Errorf("cannot tell whether the run's Issue is still open: %w", planErr)
	}
	for _, it := range j.Intents {
		if !it.Done && it.Inspect == "" {
			return fmt.Errorf("%s not delivered yet: %s", it.Kind, it.Error)
		}
	}
	for _, why := range j.Inspections() {
		w.opt.Log("run %s: needs inspection: %s", j.RunUID, why)
	}
	_, err := w.store.Update(j.RunUID, "settled", func(j *Journal) error { return j.settle() })
	return err
}

// planIntents is what the run owes kata: the final observation, planned first and never waiting for an Issue read, then
// the comment and label the closure check calls for, which do. A failed Issue read returns the intents so far and the
// error; the caller saves them as partial and plans the rest again.
func (w *Worker) planIntents(ctx context.Context, j *Journal) ([]Intent, error) {
	intents := []Intent{{Kind: IntentFinal}}
	if j.IntentsPartial {
		intents = slices.Clone(j.Intents)
	}
	if j.Notify != nil { // a notify run's only record is the Run itself; the Issue gets no comment, label or request
		return intents[:1], nil
	}
	issueOpen := true
	if j.Outcome.Status == cronjob.RunSucceeded && !j.Issue.Existing {
		issue, err := w.opt.Kata.ShowIssue(ctx, j.ProjectID, j.Issue.UID)
		if err != nil {
			return intents, err
		}
		issueOpen = issue.Open()
	}
	switch j.Outcome.Status {
	case cronjob.RunSucceeded:
		skipped := cronjob.ShownStatus(j.Outcome.Status, j.Outcome.Summary) == cronjob.RunSkipped
		if quietSuccess(j) || skipped && j.Issue.Existing {
			break // every step was a command that exited 0, or a skip exit, on an existing Issue: the Run says it all
		}
		if j.Issue.Existing || issueOpen {
			if skipped { // the run's own Issue was made for this run and nothing was done: it closes with the why as its reason
				_, detail := cronjob.ReadReason(j.Outcome.Summary)
				intents = append(intents, Intent{Kind: IntentClose, Key: j.commentKey("closed"), Text: detail})
				break
			}
			intents = append(intents, Intent{Kind: IntentComment, Key: j.commentKey("succeeded"), Text: j.Outcome.Summary})
			if !j.Issue.Existing {
				intents = append(intents,
					Intent{Kind: IntentLabel, Text: "needs-review"},
					Intent{Kind: IntentNotify, Text: reviewNotice(j)})
			}
		}
	case cronjob.RunFailed:
		paused := w.pausedBy(j)
		intents = append(intents,
			Intent{Kind: IntentComment, Key: j.commentKey("failed"), Text: "The run failed: " + reasonText(cronjob.RunFailed, j.Outcome.Summary) + pausedSentence(paused)},
			Intent{Kind: IntentNotify, Text: failedNotice(j, paused)})
	case cronjob.RunUnknown:
		// The same answer `worker status` will give once this report is sent and the run settled.
		reported := *j
		reported.Phase = PhaseSettled
		advice, request := w.life(&reported).savedAdvice(&reported)
		intents = append(intents,
			Intent{Kind: IntentComment, Key: j.commentKey("held"), Text: "The run is held: " + j.Outcome.holdLine() + "\n\n" + advice},
			Intent{Kind: IntentNotify, Text: heldNotice(j, request)})
	case cronjob.RunCancelled:
		text := "The run was abandoned: " + j.Outcome.Summary
		if code, _ := cronjob.ReadReason(j.Outcome.Summary); code != "" && j.Outcome.Hold == "" {
			text = "Not started: " + reasonText(cronjob.RunCancelled, j.Outcome.Summary)
		}
		intents = append(intents, Intent{Kind: IntentComment, Key: j.commentKey("cancelled"), Text: text})
	}
	return j.withHoldClears(intents), nil
}

// withHoldClears puts a clear of each of the run's earlier hold requests before the outcome's first request, so no
// retried clear can come after the new request is written. A clear removes only that exact text, and one whose words
// the delivered new request to the same recipient repeats is not sent (see send).
func (j *Journal) withHoldClears(intents []Intent) []Intent {
	var clears []Intent
	for _, h := range j.HeldRequests {
		clears = append(clears, Intent{Kind: IntentClearNotify, Recipient: h.Recipient, Text: h.Text})
	}
	if len(clears) == 0 {
		return intents
	}
	at := slices.IndexFunc(intents, func(it Intent) bool { return it.Kind == IntentNotify })
	if at < 0 {
		at = len(intents)
	}
	return slices.Concat(intents[:at:at], clears, intents[at:])
}

func (w *Worker) deliver(ctx context.Context, j *Journal, i int) (*Journal, error) {
	var err error
	if it := j.Intents[i]; (it.Kind == IntentNotify || it.Kind == IntentClearNotify) && it.Recipient == "" {
		if j, err = w.resolveRecipient(ctx, j, i); err == nil && j.Intents[i].Done {
			return j, nil // the Issue names nobody to tell
		}
	}
	var revision int64
	if err == nil {
		revision, err = w.send(ctx, j, j.Intents[i])
	}
	return w.store.Update(j.RunUID, "intent-"+string(j.Intents[i].Kind), func(j *Journal) error {
		it := &j.Intents[i]
		it.Done, it.Error, it.Inspect = err == nil, "", ""
		if inspect, ok := errors.AsType[*inspectError](err); ok {
			it.Inspect = inspect.reason
		} else if err != nil {
			it.Error = err.Error()
		}
		if err == nil && revision > 0 {
			j.Revision = revision
		}
		return nil
	})
}

// inspectError is a write that cannot be delivered without a person looking: kata holds something a retry would
// overwrite (ADR-0006).
type inspectError struct{ reason string }

func (e *inspectError) Error() string { return e.reason }

// quietSuccess is ADR-0009's quiet success: a run of command steps only, each of which exited 0, on an existing Issue
// says nothing there; its final observation carries the receipt.
func quietSuccess(j *Journal) bool {
	if !j.Issue.Existing || j.Workflow == nil || len(j.Workflow.Steps) == 0 || len(j.Steps) != len(j.Workflow.Steps) {
		return false
	}
	for i, s := range j.Workflow.Steps {
		step := j.Steps[i]
		if !s.Kind.RunsProgram() || step.State != StepSucceeded || step.Exit == nil || step.Exit.Code != 0 {
			return false
		}
	}
	return true
}

// heldNotice is the inbox request for a held run, saved in its intent so a retry sends the same words. The advice ends in
// the commands, so what does not fit is cut from the hold's detail.
func heldNotice(j *Journal, advice string) string {
	head := fmt.Sprintf("Run %s of %q on %s is held: ", j.RunUID, j.JobName, j.Issue.Ref)
	line, room := j.Outcome.holdLine(), maxNotifyBytes-len(head)-len(" ")-len(advice)
	if len(line) > room {
		const cut = "…"
		line = truncate(line, max(room-len(cut), 0)) + cut
	}
	return truncate(head+line+" "+advice, maxNotifyBytes)
}

// reviewNotice is the Attention request for a succeeded run that left its Issue open, saved in its intent so a retry sends
// the same words.
func reviewNotice(j *Journal) string {
	return truncate(fmt.Sprintf("Run %s of %q succeeded but left %s open: it needs review.", j.RunUID, j.JobName, j.Issue.Ref), maxNotifyBytes)
}

// failedNotice is the Attention request for a failed run, saved in its intent so a retry sends the same words: the run,
// its job and Issue, and the first line of why.
func failedNotice(j *Journal, paused *PausedJob) string {
	code, detail := cronjob.ReadReason(strings.TrimSpace(j.Outcome.Summary))
	why, _, _ := strings.Cut(strings.TrimSpace(detail), "\n")
	if code != "" {
		why = code + ": " + why
	}
	msg := fmt.Sprintf("Run %s of %q on %s failed: %s", j.RunUID, j.JobName, j.Issue.Ref, truncate(why, maxNotifyBytes/2))
	if paused != nil {
		msg += pausedSentence(paused)
	}
	return truncate(msg, maxNotifyBytes)
}

// pausedSentence is the sentence that tells a reader the failure paused the job and how to resume it, empty when it did not.
func pausedSentence(paused *PausedJob) string {
	if paused == nil {
		return ""
	}
	if paused.InKata {
		return fmt.Sprintf(" The job is now paused in kata after %d failed %s in a row; turn it back on with p on the Jobs Page, `tern-kata worker resume %s` or `kata cron job resume %s`.", paused.Failed, plural(paused.Failed, "run", "runs"), paused.JobUID, paused.JobUID)
	}
	return fmt.Sprintf(" The job is now paused after %d failed %s in a row; resume it with `tern-kata worker resume %s`.", paused.Failed, plural(paused.Failed, "run", "runs"), paused.JobUID)
}

// pausedBy is the pause this failed run brought on, nil when the job is not paused or this run did not count toward it.
func (w *Worker) pausedBy(j *Journal) *PausedJob {
	s, err := w.loadStreak(j.ProjectUID, j.JobUID)
	if err != nil || !s.Paused || !slices.Contains(s.Seen, j.RunUID) {
		return nil
	}
	return &PausedJob{JobUID: j.JobUID, Failed: s.Failed, InKata: s.InKata}
}

// resolveRecipient reads the Issue and saves who its owner or author is in the notify intent, once: from then on a
// retry sends to that address whatever the Issue says.
func (w *Worker) resolveRecipient(ctx context.Context, j *Journal, i int) (*Journal, error) {
	issue, err := w.opt.Kata.ShowIssue(ctx, j.ProjectID, j.Issue.UID)
	if err != nil {
		return j, err
	}
	recipient := cmp.Or(issue.Owner, issue.Author)
	updated, err := w.store.Update(j.RunUID, "intent-notify-resolved", func(j *Journal) error {
		j.Intents[i].Recipient, j.Intents[i].Done = recipient, recipient == ""
		return nil
	})
	if err != nil {
		return j, err // the caller keeps the journal it had
	}
	return updated, nil
}

// send delivers one intent and returns the Run revision kata stored when it was a final observation. A final
// observation that finds kata holding a different revision is never sent over it: the journal's revision is the one
// the worker last wrote, and anything newer is somebody else's observation (ADR-0006). It counts as delivered only
// when the stored run already says what the worker means to. The one revision it is sent over is kata's reap of the
// worker's own running observation.
func (w *Worker) send(ctx context.Context, j *Journal, it Intent) (int64, error) {
	switch it.Kind {
	case IntentComment:
		return 0, w.opt.Kata.Comment(ctx, j.ProjectID, j.Actor, j.Issue.UID, it.Key, it.Text)
	case IntentLabel:
		return 0, w.opt.Kata.AddLabel(ctx, j.ProjectID, j.Actor, j.Issue.UID, it.Text)
	case IntentClose:
		return 0, w.opt.Kata.Close(ctx, j.ProjectID, j.Actor, j.Issue.UID, it.Key, it.Text)
	case IntentNotify:
		return 0, w.sendRunNotice(ctx, j, it.Recipient, it.Text)
	case IntentClearNotify:
		if slices.ContainsFunc(j.Intents, func(n Intent) bool {
			return n.Kind == IntentNotify && n.Done && n.Text == it.Text && n.Recipient == it.Recipient
		}) {
			return 0, nil // the slot now holds this run's new request, which repeats the hold's words
		}
		return 0, w.opt.Kata.ClearInboxRequest(ctx, j.ProjectID, j.Actor, j.Issue.UID, it.Recipient, j.Actor, it.Text)
	}
	obs := w.observation(j, j.Outcome.Status, j.Outcome.Summary, j.Revision)
	end := j.Outcome.At
	obs.EndedAt, obs.InputTokens, obs.OutputTokens = &end, j.Outcome.InputTokens, j.Outcome.OutputTokens
	stored, err := w.opt.Kata.Observe(ctx, j.ProjectID, obs)
	if tooLarge(err) {
		// kata would refuse the same body again, and a run without its end record is reaped later as lost: send the outcome
		// with its reason and the start of its words only.
		obs = shortened(obs)
		w.opt.Log("run %s: kata refused the final observation as too large (%v); sending it with a summary of %d bytes", j.RunUID, err, len(obs.Message))
		stored, err = w.opt.Kata.Observe(ctx, j.ProjectID, obs)
	}
	if !errors.Is(err, ErrConflict) {
		return stored.Revision, err
	}
	current, serr := w.opt.Kata.ShowRun(ctx, j.ProjectID, j.RunUID)
	if serr != nil {
		return 0, err
	}
	if current.Status == j.Outcome.Status && current.Summary == obs.Message {
		return current.Revision, nil
	}
	// kata's reap (v0.26) marks a stale running run unknown and keeps its summary; the run is still this worker's to settle,
	// so the final observation goes out at kata's revision. Anything else stays someone else's observation (ADR-0006).
	if current.Status == cronjob.RunUnknown && j.Sent != "" && current.Summary == j.Sent && current.Revision > j.Revision {
		obs.ExpectedRevision = current.Revision
		stored, err := w.opt.Kata.Observe(ctx, j.ProjectID, obs)
		if !errors.Is(err, ErrConflict) {
			return stored.Revision, err
		}
		return 0, &inspectError{fmt.Sprintf("kata changed run %s again while the worker reported it after a reap", j.RunUID)}
	}
	return 0, &inspectError{fmt.Sprintf("kata holds this run as %s at revision %d, not at the revision %d this worker last wrote; the final %s observation was not sent over it", current.Status, current.Revision, j.Revision, j.Outcome.Status)}
}

// shortSummaryBytes is the summary of a final observation sent again after kata refused its size.
const shortSummaryBytes = 2 << 10

// tooLarge is kata refusing an observation for its size: always a 413, and a 400 only when its message names the size
// (kata's "document exceeds size limit" for a summary and "run observation exceeds byte limit" for the request).
func tooLarge(err error) bool {
	e, ok := errors.AsType[*APIError](err)
	if !ok {
		return false
	}
	return e.Status == http.StatusRequestEntityTooLarge ||
		e.Status == http.StatusBadRequest && (strings.Contains(e.Message, "exceeds size limit") || strings.Contains(e.Message, "exceeds byte limit"))
}

// shortened is obs with a plain short summary: no structured members, no sessions, the message cut where its first lines
// (the reason) survive.
func shortened(obs Observation) Observation {
	obs.V2, obs.Sessions, obs.SessionsIncomplete = nil, nil, false
	obs.Message = truncateEncoded(obs.Message, shortSummaryBytes)
	return obs
}

// sendRunNotice is a run's own notice to the Issue's owner or author: written only into an empty slot, so a request a
// person left there is never overwritten. A held slot counts as delivered; the comment on the Issue records the outcome.
func (w *Worker) sendRunNotice(ctx context.Context, j *Journal, recipient, message string) error {
	issue, err := w.opt.Kata.ShowIssue(ctx, j.ProjectID, j.Issue.UID)
	if err != nil {
		return err
	}
	var werr error
	if from, text, ok := issue.InboxRequest(recipient); ok {
		stale := false
		if from == j.Actor && !strings.HasPrefix(text, "Run "+j.RunUID+" ") {
			if stale, err = w.staleRunRequest(ctx, j.ProjectID, text); err != nil {
				return err
			}
		}
		if from != j.Actor || !(stale || strings.HasPrefix(text, "Run "+j.RunUID+" ")) {
			w.opt.Log("run %s: %s already has a request on %s; the notice was not sent over it", j.RunUID, recipient, j.Issue.Ref)
			return nil
		}
		if text == message {
			return nil
		}
		// this run's own earlier request (its hold): the run has moved on, so the new one replaces it
		werr = w.opt.Kata.ReplaceInboxRequest(ctx, j.ProjectID, j.Actor, j.Issue.UID, recipient, w.opt.Config.Executor, message, issue)
	} else {
		werr = w.opt.Kata.NotifyIfAbsent(ctx, j.ProjectID, j.Actor, j.Issue.UID, recipient, w.opt.Config.Executor, message)
	}
	if werr != nil && !errors.Is(werr, ErrSlotHeld) {
		return werr
	}
	return nil
}

// staleRunRequest reports whether text is a "Run <uid> " request of another run this worker has settled and not held:
// the run is over, so nothing will clear its request (an older worker never did), and it must not block new ones.
func (w *Worker) staleRunRequest(ctx context.Context, projectID int64, text string) (bool, error) {
	rest, ok := strings.CutPrefix(text, "Run ")
	if !ok {
		return false, nil
	}
	uid, _, ok := strings.Cut(rest, " ")
	if !ok {
		return false, nil
	}
	if !validUID(uid) {
		return false, nil // not a run uid
	}
	other, err := w.store.Load(uid)
	if errors.Is(err, ErrNoJournal) {
		// retention removes only finished runs' journals, so a run with none is over; kata's record decides for a run
		// that was another machine's or was quarantined
		run, serr := w.opt.Kata.ShowRun(ctx, projectID, uid)
		if errors.Is(serr, ErrNotFound) {
			return false, nil
		}
		if serr != nil {
			return false, serr // the notice stays pending and is retried
		}
		switch run.Status {
		case cronjob.RunSucceeded, cronjob.RunFailed, cronjob.RunCancelled, cronjob.RunSkipped:
			return true, nil
		}
		return run.ExecutorLabel == w.opt.Config.Executor, nil
	}
	return err == nil && other.settled() && !other.held(), nil
}

// sendNotice puts an inbox request on the run's Issue. The write is a read-back class (ADR-0006): the Issue is read
// first and a request already there with these words from this actor counts as sent.
func (w *Worker) sendNotice(ctx context.Context, j *Journal, recipient, message string) error {
	issue, err := w.opt.Kata.ShowIssue(ctx, j.ProjectID, j.Issue.UID)
	if err != nil {
		return err
	}
	if from, text, ok := issue.InboxRequest(recipient); ok && from == j.Actor && text == message {
		return nil
	}
	return w.opt.Kata.Notify(ctx, j.ProjectID, j.Actor, j.Issue.UID, recipient, w.opt.Config.Executor, message)
}

// ansiSeq matches the escape sequences a colored stderr carries: CSI, OSC and any other ESC, intermediates, final
// escape. An OSC body stops at newline, so an unterminated one cannot swallow the text after it.
var ansiSeq = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b\n]*(?:\x07|\x1b\\)?|\x1b[ -/]*[0-~]`)

// plainText strips escape sequences and control bytes: they would cost up to six bytes each as JSON escapes in the
// journal, which is bounded.
func plainText(s string) string {
	s = ansiSeq.ReplaceAllString(strings.ToValidUTF8(s, ""), "")
	s = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// notify is a notify run's whole work: send the inbox request to the recipient on the run's Issue and record the
// outcome. The request is worked out from the Issue once and saved in the journal, so a retry or a restart sends the
// same words to the same address; before sending, the Issue is read, and a request already there counts as sent
// (ADR-0006 "read-back"). The run's identity (ADR-0002) already keeps a restart from preparing the occurrence twice.
func (w *Worker) notify(ctx context.Context, j *Journal) error {
	finish := func(status cronjob.RunStatus, summary string) error {
		return w.finish(j.RunUID, &Outcome{Status: status, Summary: truncate(summary, maxSummaryBytes)})
	}
	notice := j.Notify.Resolved
	if notice == nil {
		issue, err := w.opt.Kata.ShowIssue(ctx, j.ProjectID, j.Issue.UID)
		if err != nil {
			if refused(err) {
				return finish(cronjob.RunFailed, "cannot read the Issue to notify about: "+err.Error())
			}
			return err
		}
		recipient := j.Notify.Recipient
		if recipient == currentOwnerOrAuthor {
			recipient = cmp.Or(issue.Owner, issue.Author)
		}
		message := j.Notify.Message
		if strings.TrimSpace(message) == "" {
			message = fmt.Sprintf("%s: %s", w.qualified(j, issue.ShortID), issue.Title)
		}
		saved, err := w.store.Update(j.RunUID, "notify-resolved", func(j *Journal) error {
			j.Notify.Resolved = &ResolvedNotice{Recipient: recipient, Message: truncate(message, maxNotifyBytes)}
			return nil
		})
		if err != nil {
			return err
		}
		j, notice = saved, saved.Notify.Resolved
	}
	if notice.Recipient == "" {
		return finish(cronjob.RunFailed, "the Issue has no owner or author to notify")
	}
	if err := w.sendNotice(ctx, j, notice.Recipient, notice.Message); err != nil {
		if refused(err) {
			return finish(cronjob.RunFailed, "kata refused the notification: "+err.Error())
		}
		return err
	}
	return finish(cronjob.RunSucceeded, "Notified "+notice.Recipient+": "+notice.Message)
}

const (
	currentOwnerOrAuthor = "current-owner-or-author"
	maxNotifyBytes       = 1024
)

// reasonText is a summary of a run in the given status as an Issue comment reads it: a `reason: <code>` first line becomes the code's words, followed by
// the detail ("Timed out: timed out after 1m0s"); a summary with no such line is returned as it is.
func reasonText(status cronjob.RunStatus, summary string) string {
	code, detail := cronjob.ReadReason(summary)
	if code == "" {
		return summary
	}
	text := cronjob.RunReasonWords(status, code)
	if d := strings.TrimSpace(detail); d != "" {
		text += ": " + d
	}
	return text
}
