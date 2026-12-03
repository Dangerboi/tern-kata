package worker

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/envname"
	"github.com/Dangerboi/tern-kata/internal/hc"
)

// A prompt attempt of a profile of kind "hc" runs its agent as a terminal in an hc (herdr-core) session instead of a
// headless child of the worker. The terminal outlives the worker: a stop or a restart never interrupts it, and the
// restarted worker finds the same terminal again from the journal's HCRecord and goes on watching it. The agent reports
// how it ended through `tern-kata worker report`, which writes the attempt's result.json; the worker settles the attempt
// from that file and from what hc says about the terminal (see stepHC). Every action on a terminal is first checked
// against the identity the journal recorded, so the worker never touches a terminal that is not the one it started.

const (
	// hcPoll is how often the worker looks at the terminal of a running attempt.
	hcPoll = 2 * time.Second
	// hcStartupWait is how long a terminal may show no sign of work (a working status, a turn or a result) before the
	// attempt is stopped as never started.
	hcStartupWait = 2 * time.Minute
	// hcResultStable is how long a valid result of an agent hc does not follow must stay unchanged before it settles.
	hcResultStable = 30 * time.Second
	// hcNoResultWait is how long a followed agent may sit idle after a turn without a result before the run is held.
	hcNoResultWait = 10 * time.Second
	// hcNoActivityWait is how long a followed agent may sit idle at turn 0 before the run is held.
	hcNoActivityWait = 5 * time.Minute
	// hcInterruptGrace is how long a stopped terminal may take to finish after its interrupt before it is killed.
	hcInterruptGrace = 10 * time.Second
	// hcCaptureLines is how much of the terminal's screen a stop keeps in output.log.
	hcCaptureLines = 200
	// hcCallBound is the longest one hc call takes (the client's own bound), and so how long a lookup that answered
	// "nothing" may still be overtaken by a terminal hc is just creating.
	hcCallBound = 10 * time.Second
)

// HCRecord is an hc attempt's state in the journal: the launch intent saved before `hc run`, the terminal adopted from it
// and what the watch has seen of it. A watch that is resumed after a restart decides from this record alone.
type HCRecord struct {
	// Nonce, Name, CoreID and Spec are the launch intent: the nonce is a label of the terminal, so a launch whose reply
	// was lost is found again; CoreID is the hc server that was asked.
	// Session is the hc session the terminal lives in, kept so a held run still names it after the config changes.
	Session string `json:"session,omitempty"`
	// LaunchError is what `hc run` answered when it failed: the terminal may still exist, so the launch is only called
	// failed once a later lookup by the nonce finds nothing.
	LaunchError string    `json:"launch_error,omitempty"`
	Nonce       string    `json:"nonce"`
	Name        string    `json:"name"`
	CoreID      string    `json:"core_id"`
	Spec        HCSpec    `json:"spec"`
	LaunchedAt  time.Time `json:"launched_at"`
	// Deadline is when the attempt's run expires.
	Deadline time.Time `json:"deadline"`

	// Address, CreatedMs and PID identify the adopted terminal; empty until the launch is proven.
	Address   string `json:"address,omitempty"`
	CreatedMs int64  `json:"created_ms,omitempty"`
	PID       uint32 `json:"pid,omitempty"`

	// The watch's state. TaskStarted is set once the terminal showed work; ResultDigest and ResultStableSince follow a
	// valid result of an agent hc does not follow; TurnEndedAt and IdleSince time the idle waits of a followed one.
	TaskStarted       bool       `json:"task_started,omitempty"`
	ResultDigest      string     `json:"result_digest,omitempty"`
	ResultStableSince *time.Time `json:"result_stable_since,omitempty"`
	TurnEndedAt       *time.Time `json:"turn_ended_at,omitempty"`
	IdleSince         *time.Time `json:"idle_since,omitempty"`

	// StopReason is the saved decision to stop the terminal ("timeout", "cancel" or "agent_not_started"), made before any
	// signal; ExpiringAt is when the interrupt was sent.
	StopReason string     `json:"stop_reason,omitempty"`
	ExpiringAt *time.Time `json:"expiring_at,omitempty"`

	// Settlement is how the attempt ends once the terminal is cleaned up, and Cleanup the next cleanup stage:
	// "interrupt", "kill" or "remove".
	Settlement *HCSettlement `json:"settlement,omitempty"`
	Cleanup    string        `json:"cleanup,omitempty"`
}

// HCSpec is the terminal the launch intent asked hc for.
type HCSpec struct {
	Cwd    string            `json:"cwd"`
	Labels map[string]string `json:"labels"`
	Argv   []string          `json:"argv"`
}

// HCSettlement is the outcome an attempt is decided to end with. A stopped attempt for a cancel carries no status: the
// run ends cancelled.
type HCSettlement struct {
	Status   cronjob.RunStatus `json:"status,omitempty"`
	Summary  string            `json:"summary,omitempty"`
	TimedOut bool              `json:"timed_out,omitempty"`
}

const (
	hcLabelExecutor = "tern-kata.executor"
	hcLabelRun      = "tern-kata.run"
	hcLabelAttempt  = "tern-kata.attempt"
	hcLabelNonce    = "tern-kata.nonce"
)

// errOccupantChanged is a terminal at the recorded address that is not the one the worker started.
var errOccupantChanged = errors.New("occupant_changed")

// errCoreChanged is an hc server that is not the one that started the terminal. The terminal may still be alive in the
// session the worker no longer reaches, so this is never proof that it is gone.
var errCoreChanged = errors.New("the hc server answering is not the one that started the terminal")

// hcUnreachable is an hc call that failed for a reason other than the terminal being absent: the worker does not know
// anything new, so it waits and asks again.
type hcUnreachable struct{ error }

func (e hcUnreachable) Unwrap() error { return e.error }

// hcErr marks err as an hc call that could not be answered; the absence of a terminal stays itself.
func hcErr(err error) error {
	if err == nil || errors.Is(err, hc.ErrNotFound) {
		return err
	}
	return hcUnreachable{err}
}

func isUnreachable(err error) bool {
	_, ok := errors.AsType[hcUnreachable](err)
	return ok
}

// hcStep is what one look at an attempt's terminal came to.
type hcStep int

const (
	// hcWait: nothing to do until the next poll.
	hcWait hcStep = iota
	// hcAgain: the worker made progress and looks again at once.
	hcAgain
	// hcDone: the attempt ended or was held, or its launch was aborted; the journal says what comes next.
	hcDone
)

// hcOr is hcDone when an attempt was concluded in the course of a step, else hcWait.
func hcOr(done bool) hcStep {
	if done {
		return hcDone
	}
	return hcWait
}

// hcAttemptOf is the folder, the step key (empty for a prompt job) and the number of the attempt the journal's
// current attempt is.
func (w *Worker) hcAttemptOf(j *Journal) (dir, step string, attempt int) {
	dir, attempt = w.attemptDir(j), j.attempt()
	if i := j.activeStep(); i >= 0 {
		step, attempt = j.Steps[i].Key, j.Steps[i].Tries
	}
	return dir, step, attempt
}

// hcOwnEnv is a name that belongs to the terminal hc makes (or to the hc session the worker itself may run in): the
// file never carries it, so the agent gets its own terminal's values and never the worker's.
func hcOwnEnv(name string) bool {
	switch name {
	case "TERM", "COLORTERM", "PWD":
		return true
	}
	return strings.HasPrefix(name, "HC_") || strings.HasPrefix(name, "TERM_PROGRAM")
}

func hcEnvFile(dir string) string    { return filepath.Join(dir, "hc-env.json") }
func hcResultFile(dir string) string { return filepath.Join(dir, "result.json") }

// hcTerminalName is the terminal's name: tk- and 29 hex digits of a digest over what identifies the attempt and its
// nonce, so a name never repeats and fits hc's 32 characters.
func hcTerminalName(executor, run, step string, attempt int, nonce string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{executor, run, step, strconv.Itoa(attempt), nonce}, "|")))
	return "tk-" + hex.EncodeToString(sum[:])[:29]
}

// hcPrompt is the line the agent is started with: its whole prompt is in the file.
func hcPrompt(promptFile string) string {
	return "Read " + promptFile + " and do what it says."
}

// runHC starts the attempt's terminal and watches it until the attempt ends or the worker stops. It writes the
// environment file (the child environment of an omp attempt plus the names `worker report` reads), saves the launch
// intent with a fresh nonce before hc is asked to run anything, and adopts the terminal it started only when its name,
// labels and argv are the ones the intent named.
func (w *Worker) runHC(ctx context.Context, j *Journal, sp attemptSpec, attempt int, promptFile, self string, secrets map[string]string) error {
	cwd := cmp.Or(j.Checkout, w.store.RunDir(j.RunUID))
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return w.failAttempt(j, fmt.Sprintf("cannot start the agent: checkout %s is not a directory", cwd))
	}
	program, err := exec.LookPath(sp.profile.Argv[0])
	if err == nil {
		program, err = filepath.Abs(program)
	}
	if err != nil {
		return w.failAttempt(j, "cannot start the agent: "+err.Error())
	}
	info, err := w.hcli.Info(ctx)
	if err != nil {
		return fmt.Errorf("hc: %w", err) // nothing started: the run waits in admitted until hc answers
	}
	dir, step := sp.dir, ""
	if sp.plan != nil {
		step = sp.plan.Key
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return w.hold(j, HoldExecutionError, err.Error())
	}
	if promptFile, err = filepath.Abs(promptFile); err != nil {
		return w.hold(j, HoldExecutionError, err.Error())
	}
	resultPath, envPath := hcResultFile(dir), hcEnvFile(dir)
	if err := os.Remove(resultPath); err != nil && !errors.Is(err, os.ErrNotExist) { // an earlier attempt's result is not this one's
		return w.hold(j, HoldExecutionError, "an earlier result could not be removed: "+err.Error())
	}
	env := childEnv(ctx, program, j.Actor, secrets, w.opt.Config.secretEnvNames(envname.CaseInsensitive))
	vars := make(map[string]string, len(env)+4)
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if hcOwnEnv(k) {
			continue
		}
		vars[k] = v
	}
	var entropy [8]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return w.hold(j, HoldExecutionError, err.Error())
	}
	nonce := hex.EncodeToString(entropy[:])
	vars["TERN_KATA_RESULT"], vars["TERN_KATA_RUN"], vars["TERN_KATA_STEP"], vars["TERN_KATA_ATTEMPT"] = resultPath, j.RunUID, step, strconv.Itoa(attempt)
	vars["TERN_KATA_NONCE"] = nonce
	if err := saveJSON(envPath, vars); err != nil {
		_ = os.Remove(envPath)
		return w.hold(j, HoldExecutionError, "the agent's environment could not be written: "+err.Error())
	}
	saved := false // the launch intent is saved: from then on hc-exec, or a hold or conclusion, deals with the file
	defer func() {
		if !saved {
			_ = os.Remove(envPath)
		}
	}()
	argv := slices.Concat([]string{self, "worker", "hc-exec", envPath, "--", program}, sp.profile.Argv[1:])
	if sp.profile.Model != "" {
		argv = append(argv, sp.profile.ModelFlag, sp.profile.Model)
	}
	argv = append(argv, hcPrompt(promptFile))
	spec := HCSpec{Cwd: cwd, Argv: argv, Labels: map[string]string{
		hcLabelExecutor: w.opt.Config.Executor, hcLabelRun: j.RunUID, hcLabelAttempt: strconv.Itoa(attempt), hcLabelNonce: nonce,
	}}
	if err := ctx.Err(); err != nil {
		return err // the worker stopped while the attempt was prepared: start nothing, the journal is still unmarked
	}
	now := w.clock.Now().UTC()
	rec := &HCRecord{Session: w.opt.Config.HC.session(), Nonce: nonce, Name: hcTerminalName(w.opt.Config.Executor, j.RunUID, step, attempt, nonce), CoreID: info.CoreID, Spec: spec,
		LaunchedAt: now, Deadline: now.Add(w.timeLeft(j))}
	if _, err := w.store.Update(j.RunUID, "launching", func(j *Journal) error { return j.markLaunchingHC(rec) }); err != nil {
		return err
	}
	saved = true
	launched, err := w.hcli.Run(ctx, hc.RunSpec{Name: rec.Name, Cwd: spec.Cwd, Labels: spec.Labels, Argv: spec.Argv})
	if err != nil {
		// The terminal may still appear: hc could have created it just after the error. The watch looks again after a
		// delay and only then calls the launch failed (resolveHCLaunch).
		rec.LaunchError = err.Error()
		if perr := w.putHC(j.RunUID, "hc-launch-error", *rec); perr != nil {
			return perr
		}
		j, lerr := w.store.Load(j.RunUID)
		if lerr != nil {
			return lerr
		}
		return w.watchHC(ctx, j)
	}
	term, err := w.hcli.Get(ctx, launched.Address)
	if err != nil {
		return fmt.Errorf("hc: %w", err) // the terminal exists: the watch finds it by its nonce
	}
	if !hcMatches(term, rec) {
		return w.hold(j, HoldLaunchAmbiguous, fmt.Sprintf("the terminal %s that hc started is not the one the launch asked for", launched.Address))
	}
	if _, err := w.store.Update(j.RunUID, "started", func(j *Journal) error { return j.markHCStarted(term) }); err != nil {
		return err
	}
	j, err = w.store.Load(j.RunUID)
	if err != nil {
		return err
	}
	return w.watchHC(ctx, j)
}

// hcMatches is whether a terminal is the one a launch intent asked for: its name, its argv and every label.
func hcMatches(t hc.Terminal, r *HCRecord) bool {
	if t.Name != r.Name || !slices.Equal(t.Argv, r.Spec.Argv) {
		return false
	}
	for k, v := range r.Spec.Labels {
		if t.Labels[k] != v {
			return false
		}
	}
	return true
}

// watchHC supervises the journal's hc attempt until it ends, is held or is aborted back to admitted, polling every hcPoll
// on the worker's clock. A worker that stops (ctx) returns ctx's error and leaves the terminal running and the journal
// as it is; an hc that does not answer is waited out. A cancel request ends the attempt through the same guarded stop as
// a timeout.
func (w *Worker) watchHC(ctx context.Context, j *Journal) error {
	uid := j.RunUID
	cancel := w.cancelSignalOf(uid).ch
	var unreachable string
	for {
		j, err := w.store.Load(uid)
		if err != nil {
			return err
		}
		if j.HC == nil || j.Phase != PhaseLaunching && j.Phase != PhaseStarted {
			return nil
		}
		step, err := w.stepHC(ctx, j)
		switch {
		case err != nil && ctx.Err() != nil:
			return ctx.Err()
		case err != nil && isUnreachable(err):
			if msg := err.Error(); msg != unreachable {
				unreachable = msg
				w.opt.Log("run %s: hc does not answer: %v; waiting", uid, err)
			}
		case err != nil:
			return err
		default:
			unreachable = ""
		}
		switch step {
		case hcDone:
			return nil
		case hcAgain:
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err() // the terminal outlives the worker: the next start watches it again
		case <-cancel:
			cancel = nil // seen: the journal's cancel request is read on the next pass
		case <-w.clock.After(hcPoll):
		}
	}
}

// putHC replaces the attempt's HCRecord, but only while the attempt is still in flight.
func (w *Worker) putHC(uid, point string, r HCRecord) error {
	_, err := w.store.Update(uid, point, func(j *Journal) error {
		if j.HC == nil || j.Phase != PhaseLaunching && j.Phase != PhaseStarted {
			return errUnchanged
		}
		j.HC = &r
		return nil
	})
	return err
}

// holdHC holds the attempt's run and ends the watch.
func (w *Worker) holdHC(j *Journal, reason, detail string) (hcStep, error) {
	return hcDone, w.hold(j, reason, detail)
}

// resolveHCLaunch finishes an hc launch whose terminal address was not saved: by the nonce, exactly one terminal on the
// same server is adopted (when it is the terminal the intent named), none on the same server means nothing started and
// the attempt is launched again, none on another server means the launch cannot be proven, and anything else is
// ambiguous.
func (w *Worker) resolveHCLaunch(ctx context.Context, j *Journal) (hcStep, error) {
	r := j.HC
	info, err := w.hcli.Info(ctx)
	if err != nil {
		return hcWait, hcErr(err)
	}
	found, err := w.hcli.List(ctx, true, map[string]string{hcLabelNonce: r.Nonce})
	if err != nil {
		return hcWait, hcErr(err)
	}
	switch {
	case len(found) == 0 && info.CoreID == r.CoreID:
		now := w.clock.Now()
		if now.Sub(r.LaunchedAt) < 2*hcCallBound {
			return hcWait, nil // hc may still be creating the terminal: look again after the client's own bound
		}
		if !now.Before(r.Deadline) {
			return w.holdHC(j, HoldTimeout, "the run's timeout passed while the launch could not be confirmed, so the agent is not started again")
		}
		if _, err := w.store.Update(j.RunUID, "hc-launch-aborted", func(j *Journal) error { return j.abortHCLaunch() }); err != nil {
			return hcDone, err
		}
		if r.LaunchError != "" {
			dir, _, _ := w.hcAttemptOf(j)
			_ = os.Remove(hcEnvFile(dir))
			return hcDone, w.failAttempt(j, "cannot start the agent: "+r.LaunchError)
		}
		return hcDone, nil
	case len(found) == 0:
		return w.holdHC(j, HoldLaunchUnproven, "the worker stopped while starting the agent and the hc server is no longer the one that was asked, so the agent may have started")
	case len(found) != 1 || info.CoreID != r.CoreID:
		return w.holdHC(j, HoldLaunchAmbiguous, fmt.Sprintf("%d terminals carry the launch's nonce; the worker cannot tell which one is the agent", len(found)))
	}
	term, err := w.hcli.Get(ctx, found[0])
	if err != nil {
		return hcWait, hcErr(err)
	}
	if !hcMatches(term, r) {
		return w.holdHC(j, HoldLaunchAmbiguous, fmt.Sprintf("the terminal %s carries the launch's nonce but is not the terminal the launch asked for", found[0]))
	}
	_, err = w.store.Update(j.RunUID, "started", func(j *Journal) error { return j.markHCStarted(term) })
	return hcAgain, err
}

// hcReadResult is hc.ReadResult plus the nonce check: a result written by another terminal (an earlier launch of this
// attempt) is not this attempt's.
func hcReadResult(path, runUID, step string, attempt int, nonce string) (hc.Result, []byte, error) {
	res, raw, err := hc.ReadResult(path, runUID, step, attempt)
	if err == nil && res.Nonce != nonce {
		err = errors.New("the result carries another launch's nonce")
	}
	return res, raw, err
}

// hcGuarded is the terminal at the attempt's address after the identity recheck: the server, the creation time, the pid
// and the nonce label must be the recorded ones. hc.ErrNotFound means the terminal is gone and errOccupantChanged that
// something else stands at the address; either way the worker touches nothing there.
func (w *Worker) hcGuarded(ctx context.Context, r *HCRecord) (hc.Terminal, error) {
	info, err := w.hcli.Info(ctx)
	if err != nil {
		return hc.Terminal{}, hcErr(err)
	}
	if info.CoreID != r.CoreID {
		return hc.Terminal{}, errCoreChanged
	}
	t, err := w.hcli.Get(ctx, r.Address)
	if err != nil {
		return t, hcErr(err)
	}
	if t.CreatedMs != r.CreatedMs || t.PID != r.PID || t.Labels[hcLabelNonce] != r.Nonce {
		return t, errOccupantChanged
	}
	return t, nil
}

// proveHCGroup is the group proof of an hc attempt (ADR-0006 "Settlement proof"): the terminal, identity-checked, is
// finished or not there (gone), live (present), or hc cannot say (cannot be checked).
func (w *Worker) proveHCGroup(runUID string, r *HCRecord) GroupProof {
	ctx, cancel := context.WithTimeout(context.Background(), 3*hcCallBound)
	defer cancel()
	t, err := w.hcGuarded(ctx, r)
	var proof GroupProof
	switch {
	case errors.Is(err, hc.ErrNotFound), errors.Is(err, errOccupantChanged):
	case err != nil:
		proof = GroupProof{State: GroupUnchecked, Reason: err.Error()}
	case t.State != "finished":
		proof.State = GroupPresent
	}
	if w.unchecked.changed(runUID, proof) {
		w.opt.Log("run %s: terminal %s cannot be checked: %s; the run keeps its slot and overlap gate until the check succeeds", runUID, r.Address, proof.Reason)
	}
	return proof
}

// stepHC is one look at an attempt: the settle of a terminal. Order matters: a saved settlement is cleaned up first, a
// saved or due stop goes on, then the result, the terminal's own state and the agent's status decide.
func (w *Worker) stepHC(ctx context.Context, j *Journal) (hcStep, error) {
	r := *j.HC
	if r.Address == "" {
		return w.resolveHCLaunch(ctx, j)
	}
	if r.Settlement != nil {
		return w.hcCleanup(ctx, j)
	}
	now := w.clock.Now()
	info, err := w.hcli.Info(ctx)
	if err != nil {
		return hcWait, hcErr(err)
	}
	if info.CoreID != r.CoreID {
		return w.holdHC(j, HoldAgentLost, fmt.Sprintf("the hc server is not the one that started the agent's terminal %s", r.Address))
	}
	term, err := w.hcli.Get(ctx, r.Address)
	if errors.Is(err, hc.ErrNotFound) {
		if j.Cancel != nil {
			return hcDone, w.concludeHCCancel(j)
		}
		return w.holdHC(j, HoldAgentLost, fmt.Sprintf("the agent's terminal %s no longer exists", r.Address))
	}
	if err != nil {
		return hcWait, hcErr(err)
	}
	reason := r.StopReason
	switch {
	case reason != "":
	case j.Cancel != nil:
		reason = "cancel"
	case term.State == "live" && !now.Before(r.Deadline):
		reason = "timeout"
	}
	if reason != "" {
		return w.hcStop(ctx, j, reason, now)
	}
	dir, step, attempt := w.hcAttemptOf(j)
	result, raw, resultErr := hcReadResult(hcResultFile(dir), j.RunUID, step, attempt, r.Nonce)
	if term.CreatedMs != r.CreatedMs || term.PID != r.PID || term.Labels[hcLabelNonce] != r.Nonce {
		return w.holdHC(j, HoldOccupantChanged, fmt.Sprintf("the terminal %s is no longer the one the worker started; the worker leaves it alone", r.Address))
	}
	if !r.TaskStarted && (term.Status == "working" || term.Turn > 0 || resultErr == nil) {
		r.TaskStarted = true
		return hcAgain, w.putHC(j.RunUID, "hc-watch", r)
	}
	if term.State == "live" && !r.TaskStarted && !now.Before(r.LaunchedAt.Add(hcStartupWait)) {
		return w.hcStop(ctx, j, "agent_not_started", now)
	}
	if term.State == "finished" {
		if term.Reason != "exited" || resultErr != nil {
			return w.holdHC(j, HoldAgentLost, fmt.Sprintf("the agent's terminal %s ended (%s) without a valid result", r.Address, cmp.Or(term.Reason, "no reason given")))
		}
		return w.hcAccept(j, result, "remove")
	}
	if term.Status == "error" {
		return w.holdHC(j, HoldAgentError, fmt.Sprintf("hc reports the agent in terminal %s is in an error state", r.Address))
	}
	if !term.Reported {
		if resultErr != nil {
			if r.ResultDigest == "" && r.ResultStableSince == nil {
				return hcWait, nil
			}
			r.ResultDigest, r.ResultStableSince = "", nil
			return hcWait, w.putHC(j.RunUID, "hc-watch", r)
		}
		sum := sha256.Sum256(raw)
		if digest := hex.EncodeToString(sum[:]); r.ResultDigest != digest || r.ResultStableSince == nil {
			r.ResultDigest, r.ResultStableSince = digest, new(now)
			return hcWait, w.putHC(j.RunUID, "hc-watch", r)
		}
		if now.Sub(*r.ResultStableSince) >= hcResultStable {
			return w.hcAccept(j, result, "interrupt")
		}
		return hcWait, nil
	}
	if term.Turn == 0 && term.Status == "idle" {
		if r.IdleSince == nil {
			r.IdleSince = new(now)
			return hcWait, w.putHC(j.RunUID, "hc-watch", r)
		}
		if now.Sub(*r.IdleSince) >= hcNoActivityWait {
			return w.holdHC(j, HoldNoActivity, fmt.Sprintf("the agent in terminal %s has sat idle for %s without starting", r.Address, hcNoActivityWait))
		}
		return hcWait, nil
	}
	if r.IdleSince != nil {
		r.IdleSince = nil
		if err := w.putHC(j.RunUID, "hc-watch", r); err != nil {
			return hcWait, err
		}
	}
	if term.Turn >= 1 && (term.Status == "idle" || term.Status == "done") {
		if resultErr == nil {
			return w.hcAccept(j, result, "kill")
		}
		if r.TurnEndedAt == nil {
			r.TurnEndedAt = new(now)
			return hcWait, w.putHC(j.RunUID, "hc-watch", r)
		}
		if now.Sub(*r.TurnEndedAt) >= hcNoResultWait {
			return w.holdHC(j, HoldNoResult, fmt.Sprintf("the agent in terminal %s finished its turn without writing a result", r.Address))
		}
	} else if r.TurnEndedAt != nil {
		r.TurnEndedAt = nil
		return hcWait, w.putHC(j.RunUID, "hc-watch", r)
	}
	return hcWait, nil
}

// hcAccept acts on a valid result. A needs-human result holds the run and keeps the terminal; any other saves the
// settlement and the first cleanup stage, then cleans up (hcCleanup).
func (w *Worker) hcAccept(j *Journal, res hc.Result, stage string) (hcStep, error) {
	if res.Status == "needs-human" {
		return w.holdHC(j, HoldNeedsHuman, cmp.Or(strings.TrimSpace(res.Summary), "the agent asked for a person"))
	}
	r := *j.HC
	s := &HCSettlement{Status: cronjob.RunSucceeded, Summary: strings.TrimSpace(res.Summary)}
	if res.Status != "succeeded" {
		s.Status = cronjob.RunFailed
		s.Summary = cmp.Or(s.Summary, "the agent reported that it failed")
	} else if s.Summary == "" {
		s.Summary = "(the agent gave no summary)"
	}
	r.Settlement, r.Cleanup = s, stage
	if err := w.putHC(j.RunUID, "hc-settling", r); err != nil {
		return hcWait, err
	}
	return hcAgain, nil
}

// hcCleanup frees the terminal of a settled attempt: interrupt, then kill, then remove, each stage saved before it is
// done and each guarded by the identity recheck. A terminal that is gone ends the cleanup; one that finished goes
// straight to removal.
func (w *Worker) hcCleanup(ctx context.Context, j *Journal) (hcStep, error) {
	r := *j.HC
	term, err := w.hcGuarded(ctx, &r)
	switch {
	case errors.Is(err, hc.ErrNotFound):
		return hcDone, w.hcFinish(j)
	case errors.Is(err, errOccupantChanged):
		return w.holdHC(j, HoldOccupantChanged, fmt.Sprintf("the terminal %s is no longer the one the worker started; the worker leaves it alone", r.Address))
	case errors.Is(err, errCoreChanged):
		return w.holdHC(j, HoldOccupantChanged, fmt.Sprintf("the hc server answering is not the one that started the terminal %s, so the worker cannot tell whether it still runs", r.Address))
	case err != nil:
		return hcWait, err
	}
	if term.State == "finished" && r.Cleanup != "remove" {
		r.Cleanup = "remove"
		return hcAgain, w.putHC(j.RunUID, "hc-settling", r)
	}
	switch r.Cleanup {
	case "interrupt":
		r.Cleanup = "kill"
		if err := w.putHC(j.RunUID, "hc-settling", r); err != nil {
			return hcWait, err
		}
		return hcWait, hcErr(w.hcli.Interrupt(ctx, r.Address))
	case "kill":
		if err := w.hcli.Kill(ctx, r.Address); err != nil {
			return hcWait, hcErr(err)
		}
		return hcWait, nil // the terminal finishes (or is killed again) by the next poll; "remove" follows once it has ended
	case "remove":
		if term.State == "live" {
			r.Cleanup = "kill"
			return hcWait, w.putHC(j.RunUID, "hc-settling", r)
		}
		if err := w.hcli.Remove(ctx, r.Address); err != nil {
			if errors.Is(err, hc.ErrLive) {
				r.Cleanup = "kill"
				return hcWait, w.putHC(j.RunUID, "hc-settling", r)
			}
			return hcWait, hcErr(err)
		}
		return hcDone, w.hcFinish(j)
	}
	return hcWait, nil
}

// hcStop ends a terminal that must not go on: the run's timeout, a cancel, or an agent that never started. The decision
// is saved before any signal; the screen's last lines go to output.log; the terminal is interrupted and, after
// hcInterruptGrace, killed. Only a same-identity terminal confirmed finished (exited, killed or signalled) with no
// result file settles the attempt; anything less holds it, so the worker never frees capacity it cannot prove empty.
func (w *Worker) hcStop(ctx context.Context, j *Journal, reason string, now time.Time) (hcStep, error) {
	r := *j.HC
	dir, step, attempt := w.hcAttemptOf(j)
	// check is the guarded terminal; done says the attempt was concluded instead (held, or cancelled with the terminal gone).
	check := func() (t hc.Terminal, done bool, err error) {
		t, err = w.hcGuarded(ctx, &r)
		switch {
		case errors.Is(err, errCoreChanged):
			return t, true, w.hold(j, HoldOccupantChanged, fmt.Sprintf("the hc server answering is not the one that started the terminal %s, so the worker cannot tell whether it still runs", r.Address))
		case errors.Is(err, hc.ErrNotFound) || errors.Is(err, errOccupantChanged):
			if reason == "cancel" {
				return t, true, w.concludeHCCancel(j) // the terminal is not there: the cancel is proven
			}
			if errors.Is(err, hc.ErrNotFound) {
				return t, true, w.hold(j, HoldAgentLost, fmt.Sprintf("the agent's terminal %s no longer exists", r.Address))
			}
			return t, true, w.hold(j, HoldOccupantChanged, fmt.Sprintf("the terminal %s is no longer the one the worker started; the worker leaves it alone", r.Address))
		}
		return t, false, err
	}
	term, done, err := check()
	if done || err != nil {
		return hcOr(done), err
	}
	// A startup stop is called off by any sign of work seen before the decision is saved.
	observeStartup := func() (bool, error) {
		if r.StopReason != "" || reason != "agent_not_started" {
			return false, nil
		}
		active := term.Status == "working" || term.Turn > 0
		if !active {
			_, _, e := hcReadResult(hcResultFile(dir), j.RunUID, step, attempt, r.Nonce)
			active = e == nil
		}
		if !active {
			return false, nil
		}
		r.TaskStarted = true
		return true, w.putHC(j.RunUID, "hc-watch", r)
	}
	if active, err := observeStartup(); active || err != nil {
		return hcWait, err
	}
	if r.StopReason == "" {
		text, complete, err := w.hcli.Read(ctx, r.Address, hcCaptureLines)
		if err != nil {
			return hcWait, hcErr(err)
		}
		text = maskSecrets(text, w.secretValues(j)) + "\n"
		if !complete {
			text += "[terminal output incomplete]\n"
		}
		if err := replaceFile(filepath.Join(dir, "output.log"), []byte(text)); err != nil {
			return hcWait, err
		}
		if term, done, err = check(); done || err != nil {
			return hcOr(done), err
		}
		if active, err := observeStartup(); active || err != nil {
			return hcWait, err
		}
		r.StopReason, r.ExpiringAt = reason, new(now)
		if err := w.putHC(j.RunUID, "hc-stop", r); err != nil {
			return hcWait, err
		}
		if term.State == "live" {
			if _, done, err = check(); done || err != nil {
				return hcOr(done), err
			}
			return hcWait, hcErr(w.hcli.Interrupt(ctx, r.Address))
		}
	}
	if term.State == "live" {
		if now.Before(r.ExpiringAt.Add(hcInterruptGrace)) {
			return hcWait, nil
		}
		if term, done, err = check(); done || err != nil {
			return hcOr(done), err
		}
		if term.State == "live" {
			_ = w.hcli.Kill(ctx, r.Address) // a lost kill reply is settled by the finished row the recheck reads
			if term, done, err = check(); done || err != nil {
				return hcOr(done), err
			}
		}
	}
	if term.State != "finished" {
		return w.holdHC(j, HoldTimeout, fmt.Sprintf("the agent's terminal %s could not be proven stopped after %s", r.Address, hcStopWords(reason)))
	}
	if term.Reason != "exited" && term.Reason != "killed" && term.Reason != "signal" {
		return w.holdHC(j, HoldAgentLost, fmt.Sprintf("the agent's terminal %s ended (%s) while it was being stopped", r.Address, cmp.Or(term.Reason, "no reason given")))
	}
	if reason != "cancel" {
		if _, err := os.Lstat(hcResultFile(dir)); err == nil {
			return w.holdHC(j, HoldTimeout, fmt.Sprintf("the agent wrote a result while it was being stopped after %s; the worker leaves its terminal %s for a person", hcStopWords(reason), r.Address))
		} else if !errors.Is(err, os.ErrNotExist) {
			return hcWait, err
		}
	}
	s := &HCSettlement{Status: cronjob.RunFailed}
	switch reason {
	case "timeout":
		s.Summary, s.TimedOut = fmt.Sprintf("timed out after %s", time.Duration(j.TimeoutSeconds)*time.Second), true
	case "agent_not_started":
		s.Summary = cronjob.ReasonMessage("agent_not_started", fmt.Sprintf("the agent showed no sign of work within %s of its terminal starting", hcStartupWait))
	}
	r.Settlement, r.Cleanup = s, "remove"
	if err := w.putHC(j.RunUID, "hc-settling", r); err != nil {
		return hcWait, err
	}
	return hcAgain, nil
}

func hcStopWords(reason string) string {
	switch reason {
	case "timeout":
		return "the run's timeout"
	case "cancel":
		return "the cancel request"
	}
	return "it never started"
}

// dropHCEnv removes the attempt's environment file, which holds the run's secrets until hc-exec consumes it. A file
// that is already gone is the normal case.
func (w *Worker) dropHCEnv(j *Journal) {
	dir, _, _ := w.hcAttemptOf(j)
	_ = os.Remove(hcEnvFile(dir))
}

// concludeHCCancel ends a cancelled run whose attempt is proven stopped, removing the environment file the agent may
// not have consumed.
func (w *Worker) concludeHCCancel(j *Journal) error {
	return w.concludeCancel(j)
}

// hcFinish ends the attempt of a settled, cleaned-up terminal: a run asked to cancel ends cancelled, any other attempt
// ends as its settlement says, through the same path as an omp attempt's outcome (a step concludes, a prompt job
// finishes).
func (w *Worker) hcFinish(j *Journal) error {
	if j.Cancel != nil {
		return w.concludeHCCancel(j)
	}
	s := j.HC.Settlement
	dir, _, _ := w.hcAttemptOf(j)
	_ = os.Remove(hcEnvFile(dir)) // consumed by hc-exec unless the agent never started
	o := j.withCarried(&Outcome{Status: s.Status, Summary: truncate(s.Summary, maxSummaryBytes)})
	o.Summary = maskSecrets(o.Summary, w.secretValues(j))
	code := 0
	if s.Status != cronjob.RunSucceeded {
		code = 1
	}
	point := "finished"
	if j.Workflow != nil {
		point = "step-concluded"
	}
	return w.record(j.RunUID, point, func(j *Journal, at time.Time) error {
		j.Exit = &ExitRecord{Code: code, TimedOut: s.TimedOut, At: at}
		if j.Workflow == nil {
			return j.finish(o, at)
		}
		return j.concludeStep(o, at)
	})
}

// shellQuote is s as one word for a POSIX shell: as it is when it holds only plain path characters, else in single quotes.
func shellQuote(s string) string {
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_./:@%+=-", r)
	}
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !plain(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// hcAttachCommand is the command that attaches to an hc terminal, naming the session when it is not hc's default.
func hcAttachCommand(session, address string) string {
	if session != "" && session != "default" {
		return "HC_SESSION=" + shellQuote(session) + " hc attach " + shellQuote(address)
	}
	return "hc attach " + shellQuote(address)
}
