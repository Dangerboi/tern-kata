package worker

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

// Kata's run and cancel requests (ADR-0023). A person asks kata for a run of a job, or for a running run to end; the
// request waits in the Project's metadata until the worker that holds the lease answers it: a run request by starting
// the run as a request occurrence (its occurrence key is `request:<uid>`, which is how kata sees it answered), a cancel
// request by abandoning the run when it is this worker's. Requests expire in kata, so one nobody answers goes away.
const (
	// requestsEvery is how often the Project's pending requests are read when no event said one was written, and
	// requestsRetry how soon a request left for a later try (a run that must wait for a slot) is read again.
	requestsEvery = 30 * time.Second
	requestsRetry = 5 * time.Second
)

// requestKey is the occurrence key of the run a run request started.
func requestKey(uid string) string { return "request:" + uid }

type handledFile struct {
	Version int                  `json:"version"`
	Handled map[string]time.Time `json:"handled"`
}

// loadHandled reads the requests this worker answered, once; a file that cannot be read starts the set empty, since a
// request answered twice is refused by kata's answered rule and a run request is prepared once per request uid.
func (w *Worker) loadHandled(ps *projectState) {
	if ps.handled != nil {
		return
	}
	ps.handled = map[string]time.Time{}
	raw, err := readFile(w.opt.Dirs.Requests(ps.project.UID))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			w.opt.Log("Project %s: the file of answered requests cannot be read: %v", ps.cfg.Name, err)
		}
		return
	}
	var f handledFile
	if json.Unmarshal(raw, &f) == nil && f.Version == 1 {
		ps.handled = f.Handled
		if ps.handled == nil {
			ps.handled = map[string]time.Time{}
		}
	}
}

func (w *Worker) saveHandled(ps *projectState) {
	if err := saveJSON(w.opt.Dirs.Requests(ps.project.UID), handledFile{Version: 1, Handled: ps.handled}); err != nil {
		w.opt.Log("Project %s: the file of answered requests cannot be saved: %v", ps.cfg.Name, err)
	}
}

// pollRequests answers the Project's pending run and cancel requests while the worker may admit; it returns how soon to
// poll again for the requests left for a later try, 0 for none. Only a daemon offering the controls has any, which a
// replica's does not.
func (w *Worker) pollRequests(ctx context.Context, ps *projectState) (retryIn time.Duration) {
	if !w.hasControl(ps, controlRunRequest) && !w.hasControl(ps, controlCancelReq) {
		return 0
	}
	if why := w.blockedReason(ps); why != "" {
		return 0
	}
	draining := w.admitsNothing(ps) != "" // a stopping worker still ends runs, but starts none
	reqs, err := w.opt.Kata.Requests(ctx, ps.project.ID)
	if err != nil {
		if ctx.Err() == nil {
			w.opt.Log("Project %s: kata's requests cannot be read: %v", ps.cfg.Name, err)
		}
		return 0
	}
	w.dropStaleWaiting(ps, reqs)
	w.loadHandled(ps)
	now := w.clock.Now()
	changed, fast := false, false
	var slowIn time.Duration
	for uid, expires := range ps.handled {
		if now.After(expires) {
			delete(ps.handled, uid)
			changed = true
		}
	}
	for _, req := range reqs {
		if _, done := ps.handled[req.UID]; done || ctx.Err() != nil {
			continue
		}
		var finished bool
		switch req.Kind {
		case "run":
			if !w.hasControl(ps, controlRunRequest) {
				continue
			}
			if draining {
				fast = true
				continue
			}
			var waitsOnKata bool
			finished, waitsOnKata = w.answerRunRequest(ctx, ps, req)
			if !finished && waitsOnKata {
				if due := w.waitDue(ps, req.UID).Sub(now); slowIn == 0 || due < slowIn {
					slowIn = max(due, time.Millisecond)
				}
				continue
			}
		case "cancel":
			if !w.hasControl(ps, controlCancelReq) {
				continue
			}
			if finished = w.answerCancelRequest(ctx, ps, req); finished {
				delete(ps.cancelWaits, req.UID)
			}
		default:
			continue
		}
		if finished {
			ps.handled[req.UID] = req.ExpiresAt
			w.mu.Lock()
			delete(ps.waitingUntil, req.UID)
			w.mu.Unlock()
			changed = true
		} else {
			fast = true
		}
	}
	if changed {
		w.saveHandled(ps)
	}
	switch {
	case fast:
		return requestsRetry
	case slowIn > 0:
		return slowIn // the earliest of the waits for kata to answer, each of which lists the jobs and reads the workflows again
	}
	return 0
}

// dropStaleWaiting forgets the requests logged as waiting that kata no longer lists as pending (expired, or answered
// elsewhere).
func (w *Worker) dropStaleWaiting(ps *projectState, reqs []CronRequest) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for uid := range ps.waitingUntil {
		if !slices.ContainsFunc(reqs, func(r CronRequest) bool { return r.UID == uid }) {
			delete(ps.waitingUntil, uid)
		}
	}
	for uid := range ps.cancelWaits {
		if !slices.ContainsFunc(reqs, func(r CronRequest) bool { return r.UID == uid }) {
			delete(ps.cancelWaits, uid)
		}
	}
}

// answerRunRequest starts the run a request asked for. It returns false only when the request should be tried again:
// the run must wait (capacity, an overlap gate, a pause), a stop cut it short, or something that may pass failed;
// waitsOnKata says the wait is for kata to answer (the jobs listing or the job's workflow), which is tried again slowly. Every other refusal
// is logged once and the request counts as answered, so it is not retried until it expires.
func (w *Worker) answerRunRequest(ctx context.Context, ps *projectState, req CronRequest) (finished, waitsOnKata bool) {
	if w.projectPaused(ps) != "" {
		return false, false // every requested run waits out the Project's pause (ADR-0023), without reading the jobs again
	}
	job, ok := w.requestedJob(ps, req)
	if !ok {
		if w.waitDue(ps, req.UID).After(w.clock.Now()) {
			// Waiting for kata to answer: the jobs are not listed again before its time, whatever other requests need, but a
			// listing the Project loop made since may have settled it.
			if u, found := w.unsupportedStepJob(ps, req); found {
				return w.reportUnsupportedRequest(ps, u, req), false
			}
			return false, true
		}
		if hook := w.opt.Hooks.RequestListing; hook != nil {
			hook(req.UID)
		}
		if err := w.refreshJobs(ctx, ps); err != nil {
			if ctx.Err() != nil {
				return false, false
			}
			w.waitForKata(ps, req, "its jobs could not be listed: "+cause(err))
			return false, true
		}
		if w.projectPaused(ps) != "" { // the listing this request made is what found the pause
			return false, false
		}
		if job, ok = w.requestedJob(ps, req); !ok {
			if ctx.Err() != nil { // a backstop: a stop that cut a read short is a read that may pass, but any other error it left says nothing
				return false, false
			}
			if u, found := w.unsupportedStepJob(ps, req); found {
				return w.reportUnsupportedRequest(ps, u, req), false
			}
			if w.workflowUnread(ps, req) {
				w.waitForKata(ps, req, "its workflow could not be read")
				return false, true // the job is set aside only for now: its workflow is read again on a later poll
			}
			return w.refuseRequest(ps, req, "the job is not enabled, is set aside or changed after it was asked for"), false
		}
	}
	j, created, err := w.prepare(ctx, ps, job, req.RequestedAt, requestKey(req.UID), w.clock.Now())
	var busy *busyError
	var transient *transientError
	switch {
	case errors.As(err, &busy) || errors.As(err, &transient):
		return false, false
	case err != nil:
		return w.refuseRequest(ps, req, err.Error()), false
	}
	if created {
		w.spawn(ps, j.RunUID)
	}
	return true, false
}

// requestedJob is the job a run request named, when this worker may run it as that version.
func (w *Worker) requestedJob(ps *projectState, req CronRequest) (cronjob.Job, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	job, ok := ps.jobs[req.JobUID]
	if !ok || job.Native() || !job.Definition.Enabled || job.DefinitionEventUID != req.DefinitionEventUID {
		return cronjob.Job{}, false
	}
	for _, n := range ps.aside {
		if n.UID == job.UID {
			return cronjob.Job{}, false
		}
	}
	return job, true
}

// unsupportedStepJob is the job a run request named when this worker holds the Project's lease and sets that version
// aside for a step kind it does not know: kata's contract answers such a request with a failed unsupported_step run.
func (w *Worker) unsupportedStepJob(ps *projectState, req CronRequest) (unsupportedJob, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	u, ok := ps.unsupported[req.JobUID]
	return u, ok && ps.lease.Held && u.code == cronjob.ReasonUnsupportedStep && u.job.DefinitionEventUID == req.DefinitionEventUID
}

// workflowUnread is whether a run request names the listed, enabled version of a job the worker sets aside only because
// its workflow could not be read and the read may pass (kata or the network did not answer): the request is not answered
// yet. A request for another version is refused at once.
func (w *Worker) workflowUnread(ps *projectState, req CronRequest) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	job, ok := ps.jobs[req.JobUID]
	if !ok || job.Native() || !job.Definition.Enabled || job.DefinitionEventUID != req.DefinitionEventUID {
		return false
	}
	return slices.ContainsFunc(ps.aside, func(n JobNote) bool { return n.UID == req.JobUID && n.Unread })
}

// waitDue is when a request waiting for kata to answer is tried next; zero for one that is not waiting.
func (w *Worker) waitDue(ps *projectState, uid string) time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return ps.waitingUntil[uid].until
}

// waitState is when a request waiting for kata is tried next and why it waits; its presence says a line was logged.
type waitState struct {
	until time.Time
	why   string
}

// cause is err without the "listing jobs:" prefix refreshJobs gives it.
func cause(err error) string {
	if inner := errors.Unwrap(err); inner != nil {
		return inner.Error()
	}
	return err.Error()
}

// waitForKata sets a request to be tried again at the normal poll interval, and says why it waits, again when the reason changes.
func (w *Worker) waitForKata(ps *projectState, req CronRequest, why string) {
	w.mu.Lock()
	was, waiting := ps.waitingUntil[req.UID]
	if ps.waitingUntil == nil {
		ps.waitingUntil = map[string]waitState{}
	}
	ps.waitingUntil[req.UID] = waitState{until: w.clock.Now().Add(requestsEvery), why: why}
	w.mu.Unlock()
	if !waiting || was.why != why {
		w.opt.Log("Project %s: run request %s for job %s waits: %s, and is tried again every %s", ps.cfg.Name, req.UID, req.JobUID, why, requestsEvery)
	}
	if hook := w.opt.Hooks.RequestWaiting; hook != nil {
		hook(req.UID)
	}
}

func (w *Worker) refuseRequest(ps *projectState, req CronRequest, why string) bool {
	w.opt.Log("Project %s: run request %s for job %s not answered: %s", ps.cfg.Name, req.UID, req.JobUID, why)
	return true
}

// logCancelWait says once why a cancel request is left for the next poll.
func (w *Worker) logCancelWait(ps *projectState, req CronRequest, err error) {
	if why := err.Error(); ps.cancelWaits[req.UID] != why {
		if ps.cancelWaits == nil {
			ps.cancelWaits = map[string]string{}
		}
		ps.cancelWaits[req.UID] = why
		w.opt.Log("Project %s: cancel request %s for run %s waits: %s", ps.cfg.Name, req.UID, req.RunUID, why)
	}
}

// answerCancelRequest abandons the run a request named when this worker holds its journal, in quarantine too; a run of another worker is
// that worker's to answer.
func (w *Worker) answerCancelRequest(ctx context.Context, ps *projectState, req CronRequest) bool {
	j, err := w.store.Load(req.RunUID)
	quarantined := errors.Is(err, ErrNoJournal) && w.store.IsQuarantined(req.RunUID)
	if errors.Is(err, ErrNoJournal) && !quarantined {
		return true // another worker's run, or one this worker never had
	}
	if errors.Is(err, errDamagedJournal) {
		w.logCancelWait(ps, req, err)
		return false // the next scan moves it to quarantine, and then the request abandons it
	}
	if err != nil && !quarantined {
		w.logCancelWait(ps, req, err)
		return false // unreadable for now: left for the next poll
	}
	if !quarantined && (j.ProjectUID != ps.project.UID || j.Executor != w.opt.Config.Executor) {
		return true
	}
	if _, err := w.Abandon(ctx, req.RunUID, req.RequestedBy); err != nil {
		var busy *busyError
		var transient *transientError
		if errors.As(err, &busy) || errors.As(err, &transient) || ctx.Err() != nil || errors.As(err, new(*retryLaterError)) {
			w.logCancelWait(ps, req, err)
			return false
		}
		w.opt.Log("Project %s: cancel request %s for run %s not answered: %v", ps.cfg.Name, req.UID, req.RunUID, err)
	}
	return true
}
