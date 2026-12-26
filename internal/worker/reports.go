package worker

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

// Reports are the Runs the worker writes to kata for work a job's author expected and did not get (ADR-0020): an
// unsupported report for a job the worker sets aside, and a dropped report for scheduled occurrences its overlap gate
// or catch-up dropped. Each is a frozen observation saved in the Project's reports folder, apart from the run journals,
// before it is sent, and sent as saved until kata answers, so a restart neither repeats nor loses one. A report reserves
// no slot, closes no gate and has no Issue.

const (
	reportUnsupported = "unsupported"
	reportDropped     = "dropped"
	reportSkipped     = "skipped"

	reportPending = "pending"
	reportDone    = "done"
	reportRefused = "refused"

	// maxReportReasonBytes bounds an unsupported report's reason line.
	maxReportReasonBytes = 4096
)

// report is one file of the reports folder. Its name is the report's identity: the file of a report sent long ago still
// stops the same report being made again.
type report struct {
	Version int    `json:"version"`
	Kind    string `json:"kind"`
	JobUID  string `json:"job_uid"`
	JobName string `json:"job_name"`
	// Request is set for the report of a run request: kata has the run once it is delivered, and the report is then removed.
	Request     bool        `json:"request,omitempty"`
	Observation Observation `json:"observation"`
	// Checkpoint is a dropped report's job checkpoint after the drop, saved before the checkpoint itself: a restart in
	// between starts from it rather than dropping the same occurrences again.
	Checkpoint *checkpoint `json:"checkpoint,omitempty"`
	State      string      `json:"state"`
	// Error is why the last try did not deliver it: kata's refusal for a refused report.
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	TriedAt   time.Time `json:"tried_at,omitzero"`
	// Count, First, Last and Revision belong to a skipped report, which one job and condition share for a UTC day: how
	// many occurrences the condition skipped, the first and last of them, and the revision kata holds the Run at (0
	// before it was sent), which the next update expects.
	Count    int       `json:"count,omitempty"`
	First    time.Time `json:"first,omitzero"`
	Last     time.Time `json:"last,omitzero"`
	Revision int64     `json:"revision,omitempty"`

	name string
}

// reportStore is one Project's reports folder (Dirs.Reports). Its lock makes the check for an existing report and the
// save of a new one one step, since a run request refreshes the jobs beside the Project loop. idle says nothing is
// pending as of scannedAt and no report was added since, so a delivery pass need not read the folder.
type reportStore struct {
	dir       string
	mu        sync.Mutex
	idle      bool
	scannedAt time.Time
}

// rescanEvery is how often a delivery pass with nothing to send reads the folder anyway, to prune it.
const rescanEvery = time.Hour

func (s *reportStore) path(name string) string { return filepath.Join(s.dir, name+".json") }

// add saves r as a pending report named name, unless a report of that name exists: then it returns false and writes
// nothing.
func (s *reportStore) add(name string, r report) (bool, error) {
	added, err := s.addAll([]namedReport{{name: name, r: r}})
	return added > 0, err
}

// namedReport is a report and the name it is saved under.
type namedReport struct {
	name string
	r    report
}

// addAll saves every report whose name is not taken yet, all or none: when one fails to save, the ones this call saved
// are removed again and the count is 0. The lock is held throughout, so no read of the folder sees a part of the set.
// It returns how many reports it saved.
func (s *reportStore) addAll(items []namedReport) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.idle, s.scannedAt = false, time.Time{} // a pass reading the folder now may have missed them
	var saved []string
	for _, it := range items {
		if _, err := os.Stat(s.path(it.name)); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			removeSavedReports(saved)
			return 0, err
		}
		it.r.Version, it.r.State = 1, reportPending
		saved = append(saved, s.path(it.name)) // before the save: a failed save may leave a partial file
		if err := saveJSON(s.path(it.name), it.r); err != nil {
			removeSavedReports(saved)
			return 0, err
		}
	}
	return len(saved), nil
}

// upsert saves the report make builds as a pending report named name when none exists; otherwise it applies update to
// the saved one and makes it pending again, so the changed evidence is sent.
func (s *reportStore) upsert(name string, make func() report, update func(*report)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.idle, s.scannedAt = false, time.Time{}
	var r report
	raw, err := readFile(s.path(name))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		r = make()
	case err != nil:
		return err
	default:
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		if r.State == reportRefused { // kata refused it: it stays refused and is never sent again (ADR-0020)
			return nil
		}
		update(&r)
	}
	r.Version, r.State, r.Error = 1, reportPending, ""
	return saveJSON(s.path(name), r)
}

// removeSavedReports deletes the report files of a batch that failed part way, best effort.
func removeSavedReports(paths []string) {
	for _, p := range paths {
		os.Remove(p)
	}
}

// due says a delivery pass must read the folder, and marks it read at now when it must.
func (s *reportStore) due(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idle && now.Sub(s.scannedAt) < rescanEvery {
		return false
	}
	s.scannedAt = now
	return true
}

// rescan makes the next delivery pass read the folder. A pass reading it now may have judged a report before what
// asked for this, so that pass does not mark the folder idle either.
func (s *reportStore) rescan() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.idle, s.scannedAt = false, time.Time{}
}

// settled marks the folder idle when the pass that read it left nothing pending.
func (s *reportStore) settled(pending int, readAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pending == 0 && s.scannedAt.Equal(readAt) {
		s.idle = true
	}
}

func (s *reportStore) save(r report) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return saveJSON(s.path(r.name), r)
}

func (s *reportStore) remove(r report) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.Remove(s.path(r.name))
}

// all reads every report; bad names the files that cannot be read, which stay for a person to look at.
func (s *reportStore) all() (reports []report, bad []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, _ := os.ReadDir(s.dir)
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || e.IsDir() {
			continue
		}
		raw, err := readFile(filepath.Join(s.dir, e.Name()))
		var r report
		if err == nil {
			err = json.Unmarshal(raw, &r)
		}
		if err != nil || r.Version != 1 {
			bad = append(bad, e.Name())
			continue
		}
		r.name = name
		reports = append(reports, r)
	}
	return reports, bad
}

// dropCheckpoints is the checkpoint the newest dropped report of each job carries.
func (s *reportStore) dropCheckpoints() map[string]checkpoint {
	reports, _ := s.all()
	out := map[string]checkpoint{}
	for _, r := range reports {
		if r.Kind != reportDropped || r.Checkpoint == nil {
			continue
		}
		if have, ok := out[r.JobUID]; !ok || r.Checkpoint.Through.After(have.Through) {
			out[r.JobUID] = *r.Checkpoint
		}
	}
	return out
}

func reportName(kind string, parts ...string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + strings.Join(parts, "\x00")))
	return kind + "-" + hex.EncodeToString(sum[:16])
}

// unsupportedJob is a job the worker sets aside, as its unsupported report names it: the job's version, its workflow's
// when the job runs one kata holds, and why.
type unsupportedJob struct {
	job                  cronjob.Job
	workflowUID, wfEvent string
	why                  string
	// code is the reason the report leads with: unsupported, or unsupported_step for an unknown step kind.
	code string
}

// unsupportedObservation is the failed run that reports u to kata, for the occurrence it names.
func (w *Worker) unsupportedObservation(ps *projectState, u unsupportedJob, why, runKey, occurrenceKey string, now time.Time) Observation {
	return Observation{
		RunUID: RunUID(u.job.UID, runKey, now), JobUID: u.job.UID, DefinitionEventUID: u.job.DefinitionEventUID,
		WorkflowUID: u.workflowUID, WorkflowDefinitionEventUID: u.wfEvent, OccurrenceKey: occurrenceKey,
		Executor: w.opt.Config.Executor, Actor: ps.actor, Status: cronjob.RunFailed,
		Message: truncate(cronjob.ReasonMessage(u.code, why), maxReportReasonBytes), StartedAt: now, EndedAt: &now,
	}
}

func oneLine(s string) string {
	return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s)
}

// reportUnsupported saves the unsupported report of a job set aside, once per job version, workflow version and
// reason: a changed cause reports again, a cause already reported does not.
func (w *Worker) reportUnsupported(ps *projectState, u unsupportedJob) {
	why := oneLine(u.why)
	name := reportName(reportUnsupported, u.job.UID, u.job.DefinitionEventUID, u.wfEvent, why)
	now := w.clock.Now().UTC()
	obs := w.unsupportedObservation(ps, u, why, "unsupported:"+name, "unsupported:"+u.job.DefinitionEventUID, now)
	added, err := w.reportsOf(ps).add(name, report{Kind: reportUnsupported, JobUID: u.job.UID, JobName: u.job.Name, Observation: obs, CreatedAt: now})
	switch {
	case err != nil:
		w.opt.Log("Project %s: the unsupported report of job %q cannot be saved: %v", ps.cfg.Name, u.job.Name, err)
	case added:
		w.opt.Log("Project %s: job %q is set aside; reporting it to kata as unsupported: %s", ps.cfg.Name, u.job.Name, why)
	}
}

// reportUnsupportedRequest saves the failed unsupported_step run a run request for a job set aside is answered with,
// keyed by the request like the run it asked for, so kata reads the request answered. It reports whether the report is
// saved (or was).
func (w *Worker) reportUnsupportedRequest(ps *projectState, u unsupportedJob, req CronRequest) bool {
	why := oneLine(u.why)
	name := reportName(reportUnsupported, "request", req.UID)
	now := w.clock.Now().UTC()
	obs := w.unsupportedObservation(ps, u, why, "unsupported:"+name, requestKey(req.UID), req.RequestedAt)
	obs.StartedAt, obs.EndedAt = now, &now
	added, err := w.reportsOf(ps).add(name, report{Kind: reportUnsupported, JobUID: u.job.UID, JobName: u.job.Name, Request: true, Observation: obs, CreatedAt: now})
	if err != nil {
		w.opt.Log("Project %s: the unsupported report of run request %s cannot be saved: %v", ps.cfg.Name, req.UID, err)
		return false
	}
	if added {
		w.opt.Log("Project %s: run request %s for job %q is answered with a failed unsupported_step run: %s", ps.cfg.Name, req.UID, u.job.Name, why)
	}
	return true
}

// dropGroup is the occurrences of one job one plan dropped for one reason: how many, the first and last, and whether
// older ones went uncounted because the scan stops at the catch-up window.
type dropGroup struct {
	reason       string
	count        int
	first, last  time.Time
	clipped      time.Time
	firstClipped time.Time
}

func (g dropGroup) message() string {
	var detail string
	if g.count == 0 {
		return cronjob.ReasonMessage(g.reason, fmt.Sprintf("occurrences from %s to before %s are not counted", OccurrenceKey(g.firstClipped), OccurrenceKey(g.clipped)))
	}
	if g.count == 1 {
		detail = "1 occurrence at " + OccurrenceKey(g.first)
	} else {
		detail = fmt.Sprintf("%d occurrences from %s to %s", g.count, OccurrenceKey(g.first), OccurrenceKey(g.last))
	}
	if !g.clipped.IsZero() {
		detail += "; occurrences from " + OccurrenceKey(g.firstClipped) + " to before " + OccurrenceKey(g.clipped) + " are not counted"
	}
	return cronjob.ReasonMessage(g.reason, detail)
}

// reportDrops saves one dropped report per group, carrying the job's checkpoint after the drop, all or none: a restart
// adopts that checkpoint, so a part saved would lose the rest. A report already saved for the same job, reason and first
// occurrence (a plan repeated after a crash) is not saved again.
func (w *Worker) reportDrops(ps *projectState, job cronjob.Job, groups []dropGroup, after checkpoint) error {
	now := w.clock.Now().UTC()
	after.Version = 1
	items := make([]namedReport, 0, len(groups))
	for _, g := range groups {
		obs := Observation{
			RunUID: RunUID(job.UID, "dropped:"+g.reason+":"+OccurrenceKey(g.first), g.first), JobUID: job.UID,
			DefinitionEventUID: job.DefinitionEventUID, OccurrenceKey: OccurrenceKey(g.first), Executor: w.opt.Config.Executor,
			Actor: ps.actor, Status: cronjob.RunSkipped, Message: g.message(), EndedAt: &now, // a skipped Run never started
		}
		cp := after
		items = append(items, namedReport{
			name: reportName(reportDropped, job.UID, g.reason, OccurrenceKey(g.first)),
			r:    report{Kind: reportDropped, JobUID: job.UID, JobName: job.Name, Observation: obs, Checkpoint: &cp, CreatedAt: now},
		})
	}
	_, err := w.reportsOf(ps).addAll(items)
	return err
}

// reportSkip records a condition's skip of one occurrence in the job's skipped report of the skip's UTC day, one per job
// and condition (ADR-0016): the first skip creates it, each later one updates it in place with the count and the last
// instant. An occurrence at or before the report's last one was counted already (a crash replayed it), so it changes
// nothing.
func (w *Worker) reportSkip(ps *projectState, jobUID string, st *jobSchedule, skip Skip) error {
	if w.sendsNoReport(ps, jobUID) {
		return nil
	}
	at := skip.Occurrence.UTC()
	date := at.Format("2006-01-02")
	name := reportName(reportSkipped, jobUID, skip.Condition, date)
	now := w.clock.Now().UTC()
	build := func(r *report) {
		r.Observation.Message = skippedMessage(skip.Condition, r.Count, r.First, r.Last, skip.Reason)
		end := r.Last
		r.Observation.EndedAt = &end
	}
	return w.reportsOf(ps).upsert(name, func() report {
		r := report{Kind: reportSkipped, JobUID: jobUID, JobName: st.name, CreatedAt: now, Count: 1, First: at, Last: at,
			Observation: Observation{
				RunUID: RunUID(jobUID, "skipped:"+skip.Condition+":"+date, at), JobUID: jobUID, DefinitionEventUID: st.defEvent,
				OccurrenceKey: OccurrenceKey(at), Executor: w.opt.Config.Executor, Actor: ps.actor, Status: cronjob.RunSkipped,
			}}
		build(&r)
		return r
	}, func(r *report) {
		if !at.After(r.Last) {
			return
		}
		r.Count, r.Last = r.Count+1, at
		build(r)
	})
}

// skippedMessage words a skipped report: the condition, how many occurrences it skipped from when to when, and the
// reason of the latest.
func skippedMessage(condition string, count int, first, last time.Time, latest string) string {
	detail := condition + ": 1 occurrence at " + OccurrenceKey(first)
	if count > 1 {
		detail = fmt.Sprintf("%s: %d occurrences from %s to %s", condition, count, OccurrenceKey(first), OccurrenceKey(last))
	}
	return cronjob.ReasonMessage(cronjob.ReasonConditionSkipped, detail+"; latest: "+latest)
}

func (w *Worker) reportsOf(ps *projectState) *reportStore {
	w.mu.Lock()
	defer w.mu.Unlock()
	if dir := w.opt.Dirs.Reports(ps.project.UID); ps.reports == nil || ps.reports.dir != dir {
		ps.reports = &reportStore{dir: dir}
	}
	return ps.reports
}

// deliverReports sends the Project's pending reports, the one tried longest ago first, so one that keeps failing
// cannot hold up the rest. A report kata takes, or already holds as sent, is done; one kata refuses is refused, kept
// and listed by `worker status`, and never sent again. Any other failure leaves it pending and ends the pass: kata is
// most likely out of reach. A done dropped report is removed once its checkpoint is long saved, after the run journals'
// retention; a done unsupported report is removed once its job is no longer set aside, so a cause that comes back is
// reported again, and the one of a run request as soon as kata has it (the run is keyed by the request, so a request answered
// again after a restart sends the same run).
func (w *Worker) deliverReports(ctx context.Context, ps *projectState) {
	store := w.reportsOf(ps)
	now := w.clock.Now()
	if !store.due(now) {
		return
	}
	reports, bad := store.all()
	slices.SortFunc(reports, func(a, b report) int {
		return cmp.Or(a.TriedAt.Compare(b.TriedAt), a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.name, b.name))
	})
	// while kata's capabilities say the worker may not report runs, nothing is sent: kata would refuse each report
	stopped := w.observeDenied(ps)
	for i := range reports {
		r := &reports[i]
		switch {
		case w.reportOver(ps, *r, now):
			if store.remove(*r) == nil {
				r.State = ""
			}
			continue
		case r.State != reportPending || stopped || ctx.Err() != nil:
			continue
		}
		err := w.sendReport(ctx, ps, r)
		r.TriedAt = w.clock.Now().UTC()
		var inspect *inspectError
		switch {
		case err == nil:
			r.State, r.Error = reportDone, ""
		case errors.Is(err, errReportResync):
			r.Error = "" // kata holds a newer revision of the Run, read back: the next pass sends the report on top of it
		case isObserveDenied(err):
			// the grant can come back: the report waits for it, and nothing else is sent while kata refuses this one
			r.Error, stopped = err.Error(), true
		case errors.As(err, &inspect) || refused(err):
			r.State, r.Error = reportRefused, err.Error()
			w.opt.Log("Project %s: kata refused the %s report of job %q; it is not sent again: %v", ps.cfg.Name, r.Kind, r.JobName, err)
		default:
			r.Error, stopped = err.Error(), true
		}
		over := r.Kind == reportUnsupported && w.reportOver(ps, *r, now)
		if over && store.remove(*r) == nil { // now, since the folder may go unread for an hour after this pass
			continue
		}
		if serr := store.save(*r); serr != nil {
			w.opt.Log("Project %s: saving the %s report of job %q: %v", ps.cfg.Name, r.Kind, r.JobName, serr)
		} else if over {
			store.rescan() // the next pass tries the remove again
		}
	}
	pending, refusals := 0, []JobNote(nil)
	for _, r := range reports {
		switch r.State {
		case reportPending:
			pending++
		case reportRefused:
			refusals = append(refusals, JobNote{UID: r.JobUID, Name: r.JobName, Text: fmt.Sprintf("its %s report %s was refused by kata: %s", r.Kind, store.path(r.name), r.Error)})
		}
	}
	for _, name := range bad {
		refusals = append(refusals, JobNote{Text: fmt.Sprintf("Report %s is unreadable; it stays in %s", name, store.dir)})
	}
	w.mu.Lock()
	ps.reportsPending, ps.reportsRefused = pending, refusals
	w.mu.Unlock()
	store.settled(pending, now)
}

// reportOver says a delivered report's file has served its purpose.
func (w *Worker) reportOver(ps *projectState, r report, now time.Time) bool {
	switch {
	case r.State != reportDone:
		return false
	case r.Kind == reportUnsupported:
		return r.Request || w.causeGone(ps, r.JobUID)
	default:
		return r.CreatedAt.Before(now.Add(-retentionAge))
	}
}

// causeGone says a job's unsupported cause is over on this worker: its jobs were read and the job is not set aside.
// Its done report is then removed, so the cause returning reports again. Another machine's report of the same cause
// is not seen here (ADR-0020).
func (w *Worker) causeGone(ps *projectState, jobUID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return ps.jobsReads > 0 && !slices.ContainsFunc(ps.aside, func(n JobNote) bool { return n.UID == jobUID })
}

// errReportResync says a skipped report's revision was behind kata's, and is now the one kata holds: send it again.
var errReportResync = errors.New("the report's revision was read again")

// sendReport sends a report's frozen observation. A conflict is read back: kata holding the same status and summary
// means it was sent before; anything else is someone else's evidence, never written over, except for a skipped report,
// which is updated in place: it expects the revision of its last send, and on a conflict takes the one kata holds and
// is sent again on the next pass.
func (w *Worker) sendReport(ctx context.Context, ps *projectState, r *report) error {
	obs := r.Observation
	obs.ExpectedRevision = r.Revision
	if code := structuredReason(obs.Message); code != "" && w.hasFeature(ps, featureRunSummaryV2) {
		obs.V2 = &SummaryV2{Reason: code}
	}
	run, err := w.opt.Kata.Observe(ctx, ps.project.ID, obs)
	if err == nil {
		if r.Kind == reportSkipped {
			r.Revision = run.Revision
		}
		return nil
	}
	if !errors.Is(err, ErrConflict) {
		return err
	}
	current, serr := w.opt.Kata.ShowRun(ctx, ps.project.ID, r.Observation.RunUID)
	if serr != nil {
		return err
	}
	switch {
	case current.Status == r.Observation.Status && current.Summary == r.Observation.Message:
		r.Revision = current.Revision
		return nil
	case r.Kind == reportSkipped && current.Status == cronjob.RunSkipped:
		r.Revision = current.Revision
		return errReportResync
	}
	return &inspectError{fmt.Sprintf("kata holds run %s as %s with another summary", r.Observation.RunUID, current.Status)}
}
