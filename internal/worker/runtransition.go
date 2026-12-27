package worker

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/hc"
)

// The Run lifecycle's transitions (ADR-0005, ADR-0006): the only code that writes a Journal's Phase or its Outcome.
// Each is applied to the Journal inside the store's update, so a refused transition is a failed update and saves
// nothing. The legal set is what the Worker does: a transition asked from any other Phase returns an error and leaves
// the Journal as it was.
//
//	hold, finish, concludeStep   from admitted, launching, started
//	concludeCancel               from admitted, started
//	cancelBeforeLaunch           from admitted
//	finishWorkflow, timeOutWorkflow   from admitted
//	holdBeforeAdmission, admit   from prepared
//	reopen                       from resuming
//	markLaunching                from admitted
//	markStarted                  from launching
//	markExited                   from started
//	markLaunchingWake            from admitted
//	markWakeDelivered, abortWake from launching
//	markLaunchingHC              from admitted
//	markHCStarted                from launching
//	abortHCLaunch                from launching
//	failToStart                  from admitted, launching or started
//	settle                       from finished
//	acceptResume                 from a settled hold that may resume (mayResume)
//	abandon                      from a settled hold that may be abandoned (mayAbandon)
//	requestCancel                from a Run that mayCancel

func (j *Journal) needs(transition string, from ...Phase) error {
	if slices.Contains(from, j.Phase) {
		return nil
	}
	return fmt.Errorf("run %s cannot %s: it is %s", j.RunUID, transition, j.Phase)
}

// inFlight are the Phases in which a Run's attempt is live: its outcome may be decided from any of them.
var inFlight = []Phase{PhaseAdmitted, PhaseLaunching, PhaseStarted}

// hold records an uncertain outcome: kata will get `unknown` with the summary `reason: <code>` and the detail on the next
// line (ADR-0005).
func (j *Journal) hold(reason, detail string, at time.Time) error {
	if err := j.needs("be held", inFlight...); err != nil {
		return err
	}
	j.Outcome = &Outcome{Status: cronjob.RunUnknown, Hold: reason, Summary: cronjob.ReasonMessage(reason, detail), At: at}
	j.Phase = PhaseFinished
	return nil
}

// holdBeforeAdmission ends a Run before kata saw it: no Outcome status, nothing to report, so it is settled at once.
func (j *Journal) holdBeforeAdmission(reason, detail string, at time.Time) error {
	if err := j.needs("be held before admission", PhasePrepared); err != nil {
		return err
	}
	j.Outcome = &Outcome{Hold: reason, Summary: cronjob.ReasonMessage(reason, detail), At: at}
	j.Phase = PhaseSettled
	return nil
}

func (j *Journal) admit(revision int64, sent string) error {
	if err := j.needs("be admitted", PhasePrepared); err != nil {
		return err
	}
	j.Phase, j.Revision, j.Sent = PhaseAdmitted, revision, sent
	return nil
}

func (j *Journal) reopen(revision int64, sent string) error {
	if err := j.needs("be reopened", PhaseResuming); err != nil {
		return err
	}
	j.Phase, j.Revision, j.Sent = PhaseAdmitted, revision, sent
	return nil
}

// markLaunching is the mark saved before the process is started: a record of an earlier attempt must not stand for
// this one's process. A Run asked to cancel is not launched.
func (j *Journal) markLaunching() error {
	if err := j.needs("start launching", PhaseAdmitted); err != nil {
		return err
	}
	if j.Cancel != nil {
		return errRunCancelled
	}
	j.Phase = PhaseLaunching
	j.Launched = true
	j.Launch, j.HC, j.Wake = nil, nil, nil
	return nil
}

// markLaunchingWake is markLaunching for a wake attempt: the binding of the target and the "sending" state are saved
// before the prompt is delivered, so a worker that stops in between never sends it again (it holds wake_uncertain).
func (j *Journal) markLaunchingWake(rec *WakeRecord) error {
	if err := j.markLaunching(); err != nil {
		return err
	}
	j.Wake = rec
	return nil
}

// markWakeDelivered records that the prompt reached the target; the worker watches for the agent's result from here.
func (j *Journal) markWakeDelivered(at time.Time, turn uint64) error {
	if err := j.needs("be delivered", PhaseLaunching); err != nil {
		return err
	}
	if j.Wake == nil {
		return errors.New("a wake has no binding")
	}
	j.Phase = PhaseStarted
	j.Wake.State, j.Wake.SentAt, j.Wake.Turn = wakeDelivered, at, turn
	return nil
}

// abortWake returns a wake whose send provably typed nothing to admitted, so the run binds a target again.
func (j *Journal) abortWake() error {
	if err := j.needs("abort a wake", PhaseLaunching); err != nil {
		return err
	}
	if j.Wake == nil || j.Wake.State != wakeSending {
		return errors.New("a wake that was not being sent cannot be aborted")
	}
	j.Phase, j.Wake = PhaseAdmitted, nil
	return nil
}

func (j *Journal) markStarted(launch *LaunchRecord) error {
	if err := j.needs("be started", PhaseLaunching); err != nil {
		return err
	}
	j.Phase = PhaseStarted
	j.Launch = launch
	return nil
}

// markLaunchingHC is markLaunching for an hc attempt, with the launch intent saved in the same write: the nonce and name
// that find the terminal again if the worker stops before it learns the terminal's address.
func (j *Journal) markLaunchingHC(rec *HCRecord) error {
	if err := j.markLaunching(); err != nil {
		return err
	}
	j.HC = rec
	return nil
}

// markHCStarted records the terminal an hc launch is proven to have started: its address and the identity the worker
// checks before trusting or touching it.
func (j *Journal) markHCStarted(t hc.Terminal) error {
	if err := j.needs("be started", PhaseLaunching); err != nil {
		return err
	}
	if j.HC == nil {
		return errors.New("an hc launch has no launch intent")
	}
	j.Phase = PhaseStarted
	j.HC.Address, j.HC.CreatedMs, j.HC.PID = t.Address, t.CreatedMs, t.PID
	j.HC.TaskStarted = t.Status == hc.StatusWorking || t.Turn > 0
	return nil
}

// abortHCLaunch returns an hc launch that provably started no terminal to admitted, so the run launches again.
func (j *Journal) abortHCLaunch() error {
	if err := j.needs("abort a launch", PhaseLaunching); err != nil {
		return err
	}
	j.Phase, j.HC = PhaseAdmitted, nil
	return nil
}

func (j *Journal) markExited(exit *ExitRecord, result *AgentResult) error {
	if err := j.needs("record an exit", PhaseStarted); err != nil {
		return err
	}
	j.Exit = exit
	if result != nil {
		j.Result = result
	}
	return nil
}

func (j *Journal) finish(o *Outcome, at time.Time) error {
	if err := j.needs("finish", inFlight...); err != nil {
		return err
	}
	o.At = at
	j.Outcome, j.Phase = o, PhaseFinished
	return nil
}

func (j *Journal) settle() error {
	if err := j.needs("settle", PhaseFinished); err != nil {
		return err
	}
	j.Phase = PhaseSettled
	return nil
}

func (j *Journal) requestCancel(by string, at time.Time) error {
	if j.held() {
		return errHeldNow
	}
	if reason := j.mayCancel(); reason != "" {
		return fmt.Errorf("run %s cannot be abandoned: %s", j.RunUID, reason)
	}
	j.Cancel = &CancelRecord{By: by, At: at}
	return nil
}

// failToStart ends an attempt that certainly never ran with o: the run, or its active workflow step. A Run asked to stop
// meanwhile ends cancelled, as when the request is seen before the attempt begins.
func (j *Journal) failToStart(o *Outcome, at time.Time) error {
	if err := j.needs("fail to start", inFlight...); err != nil {
		return err
	}
	switch {
	case j.Cancel != nil:
		j.Phase = PhaseAdmitted
		return j.concludeCancel(at)
	case j.Workflow != nil:
		return j.concludeStep(o, at)
	}
	return j.finish(o, at)
}

func (j *Journal) concludeCancel(at time.Time) error {
	if err := j.needs("conclude a cancel", PhaseAdmitted, PhaseStarted); err != nil {
		return err
	}
	if j.Cancel == nil {
		return errors.New("no cancel request is saved")
	}
	o := &Outcome{Status: cronjob.RunCancelled, Summary: fmt.Sprintf("abandoned by %s (was running)", j.Cancel.By), At: at}
	if j.Result != nil {
		o.InputTokens, o.OutputTokens, o.CostUSD = j.Result.InputTokens, j.Result.OutputTokens, j.Result.CostUSD
	}
	j.withCarried(o)
	if j.Workflow != nil {
		for i := range j.Steps {
			switch r := &j.Steps[i]; {
			case r.State == StepRunning:
				r.State, r.Summary, r.EndedAt = StepFailed, "cancelled by "+j.Cancel.By, at
				r.Launch, r.Exit = j.Launch, j.Exit
				r.addUsage(o)
			case !terminalStep(r.State):
				r.State, r.Summary = StepSkipped, "skipped: the run was cancelled"
			}
		}
		o.sumSteps(j.Steps)
	}
	j.CarriedInput, j.CarriedOutput, j.CarriedCost = nil, nil, nil
	j.Outcome, j.Phase = o, PhaseFinished
	return nil
}

// cancelBeforeLaunch ends an admitted Run that never started anything: kata records it cancelled with a reason-led
// summary. Its unfinished steps are skipped, as for a cancel request.
func (j *Journal) cancelBeforeLaunch(code, detail string, at time.Time) error {
	if err := j.needs("be cancelled before launch", PhaseAdmitted); err != nil {
		return err
	}
	o := &Outcome{Status: cronjob.RunCancelled, Summary: cronjob.ReasonMessage(code, detail), At: at}
	if j.Workflow != nil {
		for i := range j.Steps {
			if r := &j.Steps[i]; !terminalStep(r.State) {
				r.State, r.Summary = StepSkipped, "skipped: the run was cancelled before it started"
			}
		}
		o.sumSteps(j.Steps)
	}
	j.Outcome, j.Phase = o, PhaseFinished
	return nil
}

// concludeStep records how the current step's attempt ended and what comes next: the next step, a retry after a
// certain failure, or the end of the run. The attempt's start record and receipt move into the step's record.
func (j *Journal) concludeStep(outcome *Outcome, at time.Time) error {
	if err := j.needs("conclude a step", inFlight...); err != nil {
		return err
	}
	i := j.activeStep()
	if i < 0 {
		return errors.New("no step is running")
	}
	r, plan := &j.Steps[i], j.Workflow.Steps[i]
	r.Launch, r.Exit, r.Summary, r.EndedAt = j.Launch, j.Exit, outcome.Summary, at
	if j.Result != nil {
		r.StderrTail = j.Result.StderrTail
	}
	// A retried step keeps what its earlier attempts used; outcome already carries what a resume continued.
	r.addUsage(outcome)
	timedOut := j.Exit != nil && j.Exit.TimedOut
	switch {
	case j.skipExited():
		r.State, r.LastFailure, r.SkipExited = StepSkipped, "", true
	case outcome.Status == cronjob.RunSucceeded:
		r.State, r.LastFailure = StepSucceeded, ""
	case timedOut:
		// The expiry is the run's, shared by all steps and retries: nothing else would get time to run.
		r.State = StepFailed
		j.skipUnfinished(i + 1)
	case r.Tries <= plan.Retries && !(plan.Kind == cronjob.StepPrompt && j.MaxCostUSD > 0 && (j.capped() || j.capSpent(sumStepCost(j.Steps)))):
		r.State, r.LastFailure = StepPending, outcome.Summary
	default:
		r.State = StepFailed
	}
	j.Launch, j.HC, j.Exit, j.Result, j.Resume = nil, nil, nil, nil, nil
	j.CarriedInput, j.CarriedOutput, j.CarriedCost = nil, nil, nil
	j.Phase = PhaseAdmitted
	return nil
}

func (j *Journal) skipUnfinished(from int) {
	for i := from; i < len(j.Steps); i++ {
		if !terminalStep(j.Steps[i].State) {
			j.Steps[i].State, j.Steps[i].Summary = StepSkipped, "skipped: the run timed out"
		}
	}
}

func (r *StepRecord) addUsage(o *Outcome) {
	r.InputTokens, r.OutputTokens = addPtr(r.InputTokens, o.InputTokens), addPtr(r.OutputTokens, o.OutputTokens)
	r.CostUSD = addPtr(r.CostUSD, o.CostUSD)
}

func (o *Outcome) sumSteps(steps []StepRecord) {
	o.InputTokens, o.OutputTokens = sumStepTokens(steps)
	o.CostUSD = sumStepCost(steps)
}

// finishWorkflow ends a Run with no step left to run: failed when a step failed, else succeeded, its summary led by
// ReasonGateClosed when a command step exited with its skip exit and no prompt step did any work, so the Run shows as skipped.
func (j *Journal) finishWorkflow(at time.Time) error {
	if err := j.needs("finish a workflow", PhaseAdmitted); err != nil {
		return err
	}
	status, skipExited, prompted := cronjob.RunSucceeded, false, false
	timedOut := false
	for i, r := range j.Steps {
		switch {
		case r.State == StepFailed:
			status = cronjob.RunFailed
			timedOut = timedOut || r.Exit != nil && r.Exit.TimedOut
		case r.SkipExited:
			skipExited = true
		case r.State == StepSucceeded && stepKind(j, i) == cronjob.StepPrompt:
			prompted = true // an independent prompt step did work: the run has something to review
		}
	}
	var summary string
	if status == cronjob.RunSucceeded && skipExited && !prompted {
		summary = cronjob.ReasonMessage(cronjob.ReasonGateClosed, workflowSummary(j, cronjob.RunSkipped))
	} else {
		summary = workflowSummary(j, status)
	}
	if timedOut {
		summary = cronjob.ReasonMessage(cronjob.ReasonTimeout, summary)
	}
	o := &Outcome{Status: status, Summary: truncate(summary, maxSummaryBytes), At: at}
	o.sumSteps(j.Steps)
	j.Outcome, j.Phase = o, PhaseFinished
	return nil
}

// timeOutWorkflow ends a Run whose expiry passed before its next step started: every step that never ran is skipped
// and the Run fails as timed out, with no process started. A Run asked to stop meanwhile ends cancelled instead.
func (j *Journal) timeOutWorkflow(at time.Time) error {
	if err := j.needs("time out a workflow", PhaseAdmitted); err != nil {
		return err
	}
	if j.Cancel != nil { // asked to stop before the step it would have started
		return j.concludeCancel(at)
	}
	j.skipUnfinished(0)
	reason := fmt.Sprintf("timed out after %s", time.Duration(j.TimeoutSeconds)*time.Second)
	o := &Outcome{Status: cronjob.RunFailed, At: at}
	o.Summary = truncate(cronjob.ReasonMessage(cronjob.ReasonTimeout, reason+"\n\n"+workflowSummary(j, cronjob.RunFailed)), maxSummaryBytes)
	o.sumSteps(j.Steps)
	j.Outcome, j.Phase = o, PhaseFinished
	return nil
}

// resumeTerms is what accepting a resume needs from outside the Journal: who asked, the lease generation it is
// accepted under, the fresh expiry of a workflow, and the probes for the held attempt's tokens and omp session.
type resumeTerms struct {
	By         string
	Generation int64
	At         time.Time
	Tokens     func(*Journal) (in, out *int64)
	Cost       func(*Journal) *float64
	SessionID  func(*Journal) string
}

// acceptResume moves a held Run whose hold is reported and whose process is gone back to work: the held attempt's
// tokens are carried, the attempt counted, and the Run waits for kata to confirm its running observation.
func (l lifecycle) acceptResume(j *Journal, t resumeTerms) error {
	if reason := l.mayResume(j); reason != "" {
		return fmt.Errorf("run %s cannot be resumed: %s", j.RunUID, reason)
	}
	in, out := t.Tokens(j)
	j.CarriedInput, j.CarriedOutput = addPtr(j.CarriedInput, in), addPtr(j.CarriedOutput, out)
	j.CarriedCost = addPtr(j.CarriedCost, t.Cost(j))
	j.Attempt = j.attempt() + 1
	j.Resume = &ResumeRecord{Attempt: j.Attempt, SessionID: t.SessionID(j), By: t.By, At: t.At, Hold: j.Outcome.Hold, Detail: j.Outcome.holdDetail()}
	j.Generation = t.Generation
	if j.Workflow != nil { // one fresh expiry from the frozen timeout, from the moment the resume is accepted
		j.ExpiresAt = t.At.Add(time.Duration(j.TimeoutSeconds) * time.Second)
	}
	if i := j.activeStep(); i >= 0 {
		j.Steps[i].StderrTail = "" // the resumed attempt writes its own
	}
	j.rememberHeldRequests()
	j.Outcome, j.Exit, j.Result, j.Intents = nil, nil, nil, nil
	j.Wake = nil   // the resumed attempt binds again
	j.Cancel = nil // a cancel set before the hold is answered by the person's resume
	j.Phase = PhaseResuming
	return nil
}

// abandon ends a held Run the user no longer wants as `cancelled`. A hold from before admission was never seen by
// kata, so nothing is reported and it is settled at once.
func (l lifecycle) abandon(j *Journal, by string, at time.Time) error {
	if reason := l.mayAbandon(j); reason != "" {
		return fmt.Errorf("run %s cannot be abandoned: %s", j.RunUID, reason)
	}
	if !j.held() {
		return fmt.Errorf("run %s cannot be abandoned: it is %s, not held", j.RunUID, j.stateName())
	}
	beforeAdmission := j.holdClass() == holdBeforeAdmission
	held := j.Outcome
	j.Outcome = &Outcome{Status: cronjob.RunCancelled, Summary: fmt.Sprintf("abandoned by %s (was held: %s)", by, held.holdLine()), At: at, CostUSD: held.CostUSD}
	j.rememberHeldRequests()
	j.Intents = nil
	j.Phase = PhaseFinished
	if beforeAdmission {
		j.Phase = PhaseSettled
	}
	return nil
}
