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

	reportPending = "pending"
	reportDone    = "done"
	reportRefused = "refused"

	// maxReportReasonBytes bounds an unsupported report's reason line.
	maxReportReasonBytes = 4096
)

// report is one file of the reports folder. Its name is the report's identity: the file of a report sent long ago still
// stops the same report being made again.
type report struct {
	Version     int         `json:"version"`
	Kind        string      `json:"kind"`
	JobUID      string      `json:"job_uid"`
	JobName     string      `json:"job_name"`
	Observation Observation `json:"observation"`
	// Checkpoint is a dropped report's job checkpoint after the drop, saved before the checkpoint itself: a restart in
	// between starts from it rather than dropping the same occurrences again.
	Checkpoint *checkpoint `json:"checkpoint,omitempty"`
	State      string      `json:"state"`
	// Error is why the last try did not deliver it: kata's refusal for a refused report.
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	TriedAt   time.Time `json:"tried_at,omitzero"`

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
			return 0, removeFiles(saved, err)
		}
		it.r.Version, it.r.State = 1, reportPending
		saved = append(saved, s.path(it.name)) // before the save: a failed save may leave a partial file
		if err := saveJSON(s.path(it.name), it.r); err != nil {
			return 0, removeFiles(saved, err)
		}
	}
	return len(saved), nil
}

// removeFiles deletes paths, best effort, and returns err so a failing caller can roll back and return in one line.
func removeFiles(paths []string, err error) error {
	for _, p := range paths {
		os.Remove(p)
	}
	return err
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

// rescan makes the next delivery pass read the folder.
func (s *reportStore) rescan() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.idle = false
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
}

// reportUnsupported saves the unsupported report of a job set aside, once per job version, workflow version and
// reason: a changed cause reports again, a cause already reported does not.
func (w *Worker) reportUnsupported(ps *projectState, u unsupportedJob) {
	why := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(u.why)
	name := reportName(reportUnsupported, u.job.UID, u.job.DefinitionEventUID, u.wfEvent, why)
	now := w.clock.Now().UTC()
	obs := Observation{
		RunUID: RunUID(u.job.UID, "unsupported:"+name, now), JobUID: u.job.UID, DefinitionEventUID: u.job.DefinitionEventUID,
		WorkflowUID: u.workflowUID, WorkflowDefinitionEventUID: u.wfEvent, OccurrenceKey: "unsupported:" + u.job.DefinitionEventUID,
		Executor: w.opt.Config.Executor, Actor: ps.actor, Status: cronjob.RunFailed,
		Message: truncate(cronjob.ReasonMessage(cronjob.ReasonUnsupported, why), maxReportReasonBytes), StartedAt: now, EndedAt: &now,
	}
	added, err := w.reportsOf(ps).add(name, report{Kind: reportUnsupported, JobUID: u.job.UID, JobName: u.job.Name, Observation: obs, CreatedAt: now})
	switch {
	case err != nil:
		w.opt.Log("Project %s: the unsupported report of job %q cannot be saved: %v", ps.cfg.Name, u.job.Name, err)
	case added:
		w.opt.Log("Project %s: job %q is set aside; reporting it to kata as unsupported: %s", ps.cfg.Name, u.job.Name, why)
	}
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
			Actor: ps.actor, Status: cronjob.RunCancelled, Message: g.message(), StartedAt: now, EndedAt: &now,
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
// reported again.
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
	stopped := false
	for i := range reports {
		r := &reports[i]
		switch {
		case r.State == reportDone && (r.Kind == reportDropped && r.CreatedAt.Before(now.Add(-retentionAge)) ||
			r.Kind == reportUnsupported && w.causeGone(ps, r.JobUID)):
			if store.remove(*r) == nil {
				r.State = ""
			}
			continue
		case r.State != reportPending || stopped || ctx.Err() != nil:
			continue
		}
		err := w.sendReport(ctx, ps, *r)
		r.TriedAt = w.clock.Now().UTC()
		var inspect *inspectError
		switch {
		case err == nil:
			r.State, r.Error = reportDone, ""
		case errors.As(err, &inspect) || refused(err):
			r.State, r.Error = reportRefused, err.Error()
			w.opt.Log("Project %s: kata refused the %s report of job %q; it is not sent again: %v", ps.cfg.Name, r.Kind, r.JobName, err)
		default:
			r.Error, stopped = err.Error(), true
		}
		if serr := store.save(*r); serr != nil {
			w.opt.Log("Project %s: saving the %s report of job %q: %v", ps.cfg.Name, r.Kind, r.JobName, serr)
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

// causeGone says a job's unsupported cause is over on this worker: its jobs were read and the job is not set aside.
// Its done report is then removed, so the cause returning reports again. Another machine's report of the same cause
// is not seen here (ADR-0020).
func (w *Worker) causeGone(ps *projectState, jobUID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return ps.jobsReads > 0 && !slices.ContainsFunc(ps.aside, func(n JobNote) bool { return n.UID == jobUID })
}

// sendReport sends a report's frozen observation. A conflict is read back: kata holding the same status and summary
// means it was sent before; anything else is someone else's evidence, never written over.
func (w *Worker) sendReport(ctx context.Context, ps *projectState, r report) error {
	_, err := w.opt.Kata.Observe(ctx, ps.project.ID, r.Observation)
	if !errors.Is(err, ErrConflict) {
		return err
	}
	current, serr := w.opt.Kata.ShowRun(ctx, ps.project.ID, r.Observation.RunUID)
	if serr != nil {
		return err
	}
	if current.Status == r.Observation.Status && current.Summary == r.Observation.Message {
		return nil
	}
	return &inspectError{fmt.Sprintf("kata holds run %s as %s with another summary", r.Observation.RunUID, current.Status)}
}
