package worker

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/providererror"
)

type RunTransition struct {
	RunUID  string
	Project string
	Job     string
	Issue   string
	// State is the run's state as saved: "resuming" after a resume, "cancelled" after an abandon of a held run,
	// "cancelling" after an abandon of a running one, "unknown" after one of a run whose local state was lost and
	// "acknowledged" after one of a quarantined run kata holds nothing running of.
	State string
}

// Resume continues a held run's omp session as a new headless attempt (ADR-0005 "Resume"). It refuses unless the run
// is an uncertainty hold of this worker with its whole process group proven gone, its Project's lease is held, its
// Issue is open and a slot is free. Acceptance saves the new attempt, the generation, the session id and a fresh
// expiry before anything starts; the held attempt's prompt is never sent again. by is the actor recorded for the
// resume. One request owns a run at a time, so two resumes of one hold accept one and the other never touches its slot.
func (w *Worker) Resume(ctx context.Context, uid, by string) (RunTransition, error) {
	if err := w.stopRefusal(OpResume); err != nil {
		return RunTransition{}, err
	}
	op := w.runOps.get(uid)
	op.Lock()
	defer op.Unlock()
	j, ps, err := w.heldRun(uid)
	if err != nil {
		return RunTransition{}, err
	}
	if reason := w.life(j).mayResume(j); reason != "" {
		return RunTransition{}, fmt.Errorf("run %s cannot be resumed: %s", uid, reason)
	}
	if why := w.admitsNothing(ps); why != "" {
		return RunTransition{}, fmt.Errorf("run %s cannot be resumed: Project %s admits nothing: %s", uid, ps.cfg.Name, why)
	}
	if text := w.projectPaused(ps); text != "" {
		return RunTransition{}, fmt.Errorf("run %s cannot be resumed: %s", uid, text)
	}
	issue, err := w.opt.Kata.ShowIssue(ctx, j.ProjectID, j.Issue.UID)
	if err != nil {
		return RunTransition{}, fmt.Errorf("run %s cannot be resumed: its Issue could not be read: %w", uid, err)
	}
	if !issue.Open() {
		return RunTransition{}, fmt.Errorf("run %s cannot be resumed: its Issue %s is closed; reopen it first, or abandon the run", uid, j.Issue.Ref)
	}
	_ = w.syncSlot(ps, uid) // its process is proven gone, so a slot kept from before the hold is stale
	if !w.reserve(ps) {
		if w.isStopping() {
			return RunTransition{}, errStopping
		}
		return RunTransition{}, fmt.Errorf("run %s cannot be resumed: Project %s is at capacity (%d); try again when a run ends", uid, ps.cfg.Name, ps.cfg.Capacity)
	}
	bound := false
	defer func() {
		if !bound {
			w.unreserve(ps)
		}
	}()
	state := w.renewLease(ctx, ps, j.ProjectID) // right before the agent may start (ADR-0003)
	if !state.Held {
		return RunTransition{}, fmt.Errorf("run %s cannot be resumed: Project %s's lease is not held: %s", uid, ps.cfg.Name, state.Why())
	}
	generation := state.Generation
	by = cmp.Or(by, ps.actor)
	// The held attempt's output is set aside before the resume is accepted: a refusal keeps the hold and its reason, and
	// the new attempt never opens the held output for writing.
	if err := keepAttemptOutput(w.store.hooks, w.attemptDir(j), j.attempt()); err != nil {
		return RunTransition{}, fmt.Errorf("run %s cannot be resumed: %w", uid, err)
	}
	updated, err := w.store.Update(uid, "resume-accepted", func(j *Journal) error {
		// Checked again under the journal's lock: a request that is not this worker's own cannot slip in between.
		return w.life(j).acceptResume(j, resumeTerms{By: by, Generation: generation, At: w.clock.Now().UTC(), Tokens: w.heldTokens, Cost: w.heldCost, SessionID: w.sessionID})
	})
	if err != nil {
		w.noteHook(err)
		return RunTransition{}, err
	}
	w.bind(ps, updated)
	bound = true
	w.spawn(ps, uid)
	return transition(updated), nil
}

// heldTokens is what the held attempt's agent reported: from its saved result, else from the output it left behind
// (a worker that stopped before saving the exit status still has its agent's last usage on disk).
func (w *Worker) heldTokens(j *Journal) (in, out *int64) {
	if r := j.Result; r != nil && (r.InputTokens != nil || r.OutputTokens != nil) {
		return r.InputTokens, r.OutputTokens
	}
	r := readOutput(w.heldFile(j, "output.jsonl"))
	return r.InputTokens, r.OutputTokens
}

// heldCost is the cost of the held attempt: from its saved result, else from the output and session files it left
// behind. A workflow with no step running has no attempt: its steps' costs are all recorded.
func (w *Worker) heldCost(j *Journal) *float64 {
	if r := j.Result; r != nil && r.CostUSD != nil {
		return r.CostUSD
	}
	if j.Workflow != nil && j.activeStep() < 0 {
		return nil
	}
	return w.attemptCost(j, w.attemptDir(j), readOutput(w.heldFile(j, "output.jsonl")).CostUSD)
}

// Abandon ends a run the user no longer wants (ADR-0005 "Abandon"). A held run is recorded as cancelled, "abandoned
// by <actor>" with the held reason, with an Issue comment, and its slot and overlap gate freed; a hold from before
// kata saw the run is closed locally without writing to kata. A running run is asked to stop: its process group gets
// SIGTERM, then SIGKILL after 10 s, and the run is recorded cancelled once the group is gone (ADR-0008). A run this
// machine lost (no journal, or one in quarantine) is recorded `unknown` "local state lost" in kata. It refuses a run
// that is settled, still being reported, or whose recorded process group is still present, and every Project that
// admits nothing apart from stopping, as run and resume do; an idle stop still accepts it.
func (w *Worker) Abandon(ctx context.Context, uid, by string) (RunTransition, error) {
	return w.abandon(ctx, uid, by, false)
}

// cancelForKata is Abandon for a cancel request a federation spoke's kata does not take. Like a request read from kata it leaves a run
// this worker never had alone, and like kata it refuses a held run, which may have become held since the person looked.
func (w *Worker) cancelForKata(ctx context.Context, uid, by string) (RunTransition, error) {
	return w.abandon(ctx, uid, by, true)
}

// errHeldNow refuses to cancel a run that has become held.
var errHeldNow = errors.New("it is held now, not running")

func (w *Worker) abandon(ctx context.Context, uid, by string, forKata bool) (RunTransition, error) {
	verb := "abandoned"
	if forKata {
		verb = "cancelled"
	}
	if err := w.stopRefusal(OpAbandon); err != nil {
		return RunTransition{}, err
	}
	op := w.runOps.get(uid)
	op.Lock()
	defer op.Unlock()
	j, ps, err := w.heldRun(uid)
	if lost, ok := errors.AsType[*noRunError](err); ok && (lost.quarantined || !forKata) {
		return w.abandonLost(ctx, lost, by)
	}
	if err != nil {
		return RunTransition{}, err
	}
	switch {
	case forKata && j.held():
		return RunTransition{}, errHeldNow
	case forKata && j.Outcome != nil:
		return RunTransition{}, fmt.Errorf("it has already ended (%s)", j.stateName())
	}
	if why := w.blockedReason(ps); why != "" {
		return RunTransition{}, fmt.Errorf("run %s cannot be %s: Project %s admits nothing: %s", uid, verb, ps.cfg.Name, why)
	}
	by = cmp.Or(by, ps.actor)
	if reason := w.life(j).mayAbandon(j); reason != "" {
		err := fmt.Errorf("run %s cannot be %s: %s", uid, verb, reason)
		if w.life(j).abandonWaits(j) {
			err = &retryLaterError{err}
		}
		return RunTransition{}, err
	}
	if !j.held() {
		updated, err := w.cancelRunning(ps, uid, by)
		if err != nil {
			return RunTransition{}, err
		}
		return transition(updated), nil
	}
	updated, err := w.store.Update(uid, "abandoned", func(j *Journal) error {
		return w.life(j).abandon(j, by, w.clock.Now().UTC())
	})
	if err != nil {
		w.noteHook(err)
		return RunTransition{}, err
	}
	if updated.reportDue() {
		w.spawn(ps, uid)
	}
	return transition(updated), nil
}

// resumeOrAbandon is the sentence that tells a user how to act on a held run, in its Issue comment, its inbox request
// and `worker status`.
func resumeOrAbandon(uid string) string {
	return "Resume it with `tern-kata worker resume " + uid + "` or abandon it with `tern-kata worker abandon " + uid + "`."
}

// savedAdvice is holdAdvice for text that is written once, about held run j as it will be once its report is sent: for
// the Issue comment and for the inbox request. A refusal that passes when the agent's process ends must not leave the
// text without the commands that then work. The request is short, so it leaves out the long refusal of a group that
// cannot be checked. The process is looked up once, so the texts agree.
func (l lifecycle) savedAdvice(j *Journal) (comment, request string) {
	_, proof := l.groupAnswer(j)
	l = l.answering(proof)
	refusal, blocked := l.mayResume(j), l.mayAbandon(j)
	advice := holdAdvice(j.RunUID, refusal, blocked)
	if refusal == "" || blocked == "" || !l.abandonWaits(j) {
		return advice, advice
	}
	l = l.answering(GroupProof{}) // gone: what would be accepted then
	then := fmt.Sprintf("Once the process has ended, abandon it with `tern-kata worker abandon %s`.", j.RunUID)
	if l.mayResume(j) == "" {
		then = fmt.Sprintf("Once the process has ended, resume it with `tern-kata worker resume %s` or abandon it with `tern-kata worker abandon %s`.", j.RunUID, j.RunUID)
	}
	comment = advice + " " + then
	if proof.State == GroupUnchecked {
		return comment, fmt.Sprintf("It cannot be resumed or abandoned yet: %s cannot be checked. %s", j.processName(), then)
	}
	return comment, comment
}

// answering is l with proof as the answer for every process.
func (l lifecycle) answering(proof GroupProof) lifecycle {
	l.Group = func(*LaunchRecord) GroupProof { return proof }
	l.HCGroup = func(*HCRecord) GroupProof { return proof }
	return l
}

// holdAdvice is what to do about a held run: resumeRefusal is why it cannot be resumed and abandonRefusal why it cannot
// be abandoned, each empty when it can.
func holdAdvice(uid, resumeRefusal, abandonRefusal string) string {
	resumeRefusal = strings.TrimSuffix(resumeRefusal, "; abandon it") // the advice says so itself
	switch {
	case resumeRefusal == "":
		return resumeOrAbandon(uid)
	case abandonRefusal == "":
		return fmt.Sprintf("It cannot be resumed: %s. Abandon it with `tern-kata worker abandon %s`.", resumeRefusal, uid)
	}
	return fmt.Sprintf("It cannot be resumed or abandoned yet: %s.", abandonRefusal)
}

func transition(j *Journal) RunTransition {
	t := RunTransition{RunUID: j.RunUID, Project: j.ProjectName, Job: j.JobName, State: j.stateName()}
	if j.Issue != nil {
		t.Issue = j.Issue.Ref
	}
	return t
}

// noRunError means this worker holds no readable journal of the run: it has none, or it was set aside in quarantine.
type noRunError struct {
	uid         string
	quarantined bool
}

// The wording of the two answers that say a uid names no run this worker can resume; cmd/tern-kata matches them by text, since
// the answer crosses the socket as a string.
const (
	notARunUIDSuffix = " is not a run uid"
	noRunPrefix      = "this worker has no run "
)

// AnsweredNoSuchRun reports whether err is the worker's own answer that a uid names no run it can resume.
func AnsweredNoSuchRun(err error) bool {
	msg := err.Error()
	return strings.HasSuffix(msg, notARunUIDSuffix) || strings.HasPrefix(msg, noRunPrefix)
}

func (e *noRunError) Error() string {
	if e.quarantined {
		return fmt.Sprintf("run %s has a damaged journal, set aside in quarantine; run `tern-kata worker doctor`", e.uid)
	}
	return noRunPrefix + e.uid
}

func (w *Worker) ownRun(uid string) (*Journal, error) {
	j, err := w.store.Load(uid)
	switch {
	case errors.Is(err, ErrNoJournal):
		return nil, &noRunError{uid: uid, quarantined: w.store.IsQuarantined(uid)}
	case err != nil:
		return nil, err
	case j.Executor != w.opt.Config.Executor:
		return nil, fmt.Errorf("run %s belongs to worker %q, not %q", uid, j.Executor, w.opt.Config.Executor)
	}
	return j, nil
}

func (w *Worker) heldRun(uid string) (*Journal, *projectState, error) {
	j, err := w.ownRun(uid)
	if err != nil {
		return nil, nil, err
	}
	for _, ps := range w.projects {
		w.mu.Lock()
		match := ps.cfg.Name == j.ProjectName && (!ps.resolved || ps.project.UID == j.ProjectUID)
		w.mu.Unlock()
		if match {
			return j, ps, nil
		}
	}
	return nil, nil, fmt.Errorf("run %s belongs to Project %s, which this worker does not serve right now", uid, j.ProjectName)
}

// reopen confirms the resumed Run's running observation in kata, keeping the original start time and clearing the end,
// then lets the attempt launch. A crash before the journal is saved replays it: an identical stored observation counts as sent.
func (w *Worker) reopen(ctx context.Context, j *Journal) error {
	r := j.Resume
	if r == nil {
		return errors.New("a resuming run has no resume record")
	}
	msg := fmt.Sprintf("resumed after %s (attempt %d)", r.Hold, r.Attempt)
	stored, err := w.opt.Kata.ShowRun(ctx, j.ProjectID, j.RunUID)
	if err != nil {
		return err
	}
	if !(stored.Status == cronjob.RunRunning && stored.Summary == msg) {
		stored, err = w.opt.Kata.Observe(ctx, j.ProjectID, w.observation(j, cronjob.RunRunning, msg, stored.Revision))
		if errors.Is(err, ErrConflict) {
			current, serr := w.opt.Kata.ShowRun(ctx, j.ProjectID, j.RunUID)
			if serr != nil || current.Status != cronjob.RunRunning || current.Summary != msg {
				return err
			}
			stored, err = current, nil
		}
		if err != nil {
			return err
		}
	}
	_, err = w.store.Update(j.RunUID, "resumed", func(j *Journal) error {
		return j.reopen(stored.Revision, msg)
	})
	return err
}

// providerHold classifies an attempt that ended with a provider failure a retry cannot fix (ADR-0005 "Quota and
// login holds"): 401 and 403 hold agent_login, 429 holds agent_quota. Any other status is an ordinary failure.
func providerHold(j *Journal) (reason, detail string) {
	r := j.Result
	if r == nil || j.Exit == nil || j.Exit.TimedOut || r.StopReason != "error" || j.capped() {
		return "", ""
	}
	// Only the status holds a run: without the text, an error that reports none has no class.
	switch class := providererror.Classify(r.ErrorStatus, ""); class {
	case providererror.Login, providererror.Quota:
		reason = string(class)
	default:
		return "", ""
	}
	return reason, fmt.Sprintf("the provider answered %d: %s", r.ErrorStatus, cmp.Or(strings.TrimSpace(r.ErrorText), "no message"))
}

// finishedItsTurn reports whether the agent's saved output shows a terminal agent_end: the turn ended, so a hold
// with no exit status is a missing receipt rather than an interruption.
func (w *Worker) finishedItsTurn(j *Journal) bool {
	return readOutput(filepath.Join(w.attemptDir(j), "output.jsonl")).Terminal
}

func readOutput(path string) AgentResult {
	f, err := os.Open(path)
	if err != nil {
		return AgentResult{}
	}
	defer f.Close()
	p := &agentParser{}
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		p.Line(line)
		if err != nil {
			break
		}
	}
	return p.Result()
}

// sessionID is the omp session a resume would continue: the one the run recorded or, when the worker stopped before
// saving it, the only session file in the run's session folder. Empty when no session file exists.
func (w *Worker) sessionID(j *Journal) string {
	return sessionIn(sessionFolder(w.attemptDir(j)), j.Launch.session())
}

// sessionIn is the session in an omp session folder: launched when its file is there, else (launched unknown) the only
// session file. Empty when none.
func sessionIn(dir, launched string) string {
	entries, _ := os.ReadDir(dir)
	var files []string // session files are named <timestamp>_<id>.jsonl
	for _, e := range entries {
		if name := e.Name(); strings.Contains(name, "_") && strings.HasSuffix(name, ".jsonl") && !e.IsDir() {
			files = append(files, name)
		}
	}
	if launched != "" {
		for _, name := range files {
			if strings.HasSuffix(name, "_"+launched+".jsonl") {
				return launched
			}
		}
		return ""
	}
	if len(files) != 1 {
		return ""
	}
	name := strings.TrimSuffix(files[0], ".jsonl")
	return name[strings.LastIndexByte(name, '_')+1:]
}

// asideName is the name a finished attempt's file keeps beside the next attempt's: output.jsonl becomes
// output.attempt2.jsonl.
func asideName(name string, attempt int) string {
	ext := filepath.Ext(name)
	return fmt.Sprintf("%s.attempt%d%s", strings.TrimSuffix(name, ext), attempt, ext)
}

// heldFile is the path of the held attempt's file name in its folder: the live file, or, when a resume set it aside
// and the run is still held, the aside copy.
func (w *Worker) heldFile(j *Journal, name string) string {
	dir := w.attemptDir(j)
	live := filepath.Join(dir, name)
	if _, err := os.Stat(live); err == nil || !j.held() {
		return live
	}
	aside := filepath.Join(dir, asideName(name, j.attempt()))
	if _, err := os.Stat(aside); err == nil {
		return aside
	}
	return live
}

// keepAttemptOutput moves the finished attempt's output and stderr aside so the next attempt writes fresh files and
// the held attempt's remain readable. An existing aside copy is never replaced. A file that cannot be moved is an
// error: the next attempt would open it truncating, and the held attempt's evidence would be lost. The files already
// moved go back, so a refused move leaves the folder as it was.
func keepAttemptOutput(hooks Hooks, runDir string, attempt int) error {
	type move struct{ from, aside string }
	var done []move
	for _, name := range []string{"output.jsonl", "stderr.log", "output.log"} {
		from := filepath.Join(runDir, name)
		aside := filepath.Join(runDir, asideName(name, attempt))
		if _, err := os.Stat(aside); err == nil {
			continue
		}
		var err error
		if hooks.FailAsideRename != nil {
			err = hooks.FailAsideRename(from)
		}
		if err == nil {
			err = os.Rename(from, aside)
		}
		if err == nil {
			done = append(done, move{from, aside})
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			for _, m := range slices.Backward(done) {
				_ = os.Rename(m.aside, m.from)
			}
			return fmt.Errorf("the held attempt's %s could not be set aside, so it was left untouched: %w", name, err)
		}
	}
	return nil
}
