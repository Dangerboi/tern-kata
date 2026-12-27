package worker

import (
	"cmp"
	"context"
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

// A job that keeps failing is paused after pause_after_failures failed runs in a row. The count is this worker's own state
// (ADR-0006: the worker's state is its journals and the files beside them), so other machines' workers keep their own
// counts. The pause is a kata job pause (ADR-0023): the job is turned off in kata, where every Page and every worker sees
// it, and the failure file marks that the worker made it.

type streakFile struct {
	Version int `json:"version"`
	// Failed counts the runs recorded failed since the last succeeded run or resume.
	Failed int `json:"failed"`
	// Paused is set once Failed reached the limit; it holds until a resume, whatever the limit is later set to.
	Paused bool      `json:"paused,omitempty"`
	Since  time.Time `json:"since,omitzero"`
	// Name is the job's name when it paused, for `worker status` while kata cannot be asked.
	Name string `json:"name,omitempty"`
	// Seen lists the latest run uids counted, so a report replayed after a crash is not counted twice.
	Seen []string `json:"seen,omitempty"`
	// InKata says the pause is a kata job pause the worker made (or will make: PausePending is set until kata took it).
	// PausedEventUID is the definition version kata wrote for the pause: a later version that is enabled means someone
	// turned the job back on, which starts its count again.
	InKata         bool   `json:"in_kata,omitempty"`
	PausePending   bool   `json:"pause_pending,omitempty"`
	PausedEventUID string `json:"paused_event_uid,omitempty"`
}

const maxSeenRuns = 32

const streakDir = "failures"

type PausedJob struct {
	Project string
	JobUID  string
	Name    string
	Failed  int
	Since   time.Time
	// InKata says the worker paused the job in kata, so it is turned back on there.
	InKata bool
}

// Reason is the pause as `worker status` words it.
func (p PausedJob) Reason() string {
	if p.InKata {
		return fmt.Sprintf("paused in kata after %d failed %s in a row; turn it back on with p on the Jobs Page, `tern-kata worker resume %s` or `kata cron job resume %s`", p.Failed, plural(p.Failed, "run", "runs"), p.JobUID, p.JobUID)
	}
	return fmt.Sprintf("paused after %d failed %s in a row; resume it with `tern-kata worker resume %s`", p.Failed, plural(p.Failed, "run", "runs"), p.JobUID)
}

func (w *Worker) streakPath(projectUID, jobUID string) string {
	return filepath.Join(w.opt.Dirs.ProjectDir(projectUID), streakDir, jobUID+".json")
}

func (w *Worker) streakLock(projectUID, jobUID string) *sync.Mutex {
	return w.streaks.get(projectUID + "/" + jobUID)
}

func (w *Worker) loadStreak(projectUID, jobUID string) (streakFile, error) {
	raw, err := readFile(w.streakPath(projectUID, jobUID))
	if errors.Is(err, fs.ErrNotExist) {
		return streakFile{}, nil
	}
	if err != nil {
		return streakFile{}, err
	}
	var s streakFile
	if err := json.Unmarshal(raw, &s); err != nil || s.Version != 1 {
		return streakFile{}, fmt.Errorf("the failure count of job %s is unreadable", jobUID)
	}
	return s, nil
}

func (w *Worker) saveStreak(projectUID, jobUID string, s streakFile) error {
	s.Version = 1
	return saveJSON(w.streakPath(projectUID, jobUID), s)
}

// noteOutcome counts a run whose outcome is recorded: a run recorded failed (a timeout included) adds one, a succeeded run
// resets the count unless the job is paused (only a resume lifts a pause), and every other run (a hold, a cancel) leaves it as it is. The count pauses the job once it reaches
// pause_after_failures. It is idempotent per run, so the report that replays after a crash counts nothing twice.
func (w *Worker) noteOutcome(j *Journal) {
	if j.Outcome == nil || j.held() {
		return
	}
	status := j.Outcome.Status
	if status != cronjob.RunFailed && status != cronjob.RunSucceeded {
		return
	}
	lock := w.streakLock(j.ProjectUID, j.JobUID)
	lock.Lock()
	defer lock.Unlock()
	s, err := w.loadStreak(j.ProjectUID, j.JobUID)
	if err != nil {
		w.opt.Log("%v; counting starts again", err)
		s = streakFile{}
	}
	if slices.Contains(s.Seen, j.RunUID) {
		return
	}
	s.Seen = append(s.Seen, j.RunUID)
	if len(s.Seen) > maxSeenRuns {
		s.Seen = s.Seen[len(s.Seen)-maxSeenRuns:]
	}
	if status == cronjob.RunSucceeded {
		if !s.Paused { // a run in flight when the job paused, or held and resumed, finishes without lifting the pause
			s.Failed = 0
		}
	} else {
		s.Failed++
		if limit := w.opt.Config.PauseAfterFailures(); limit > 0 && s.Failed >= limit && !s.Paused {
			s.Paused, s.Since, s.Name = true, w.clock.Now().UTC(), j.JobName
			if ps := w.projectNamed(j.ProjectName); ps != nil {
				s.InKata, s.PausePending = true, true
				defer poke(ps.wake) // the job list is read again and the pause written to kata
			}
			w.opt.Log("job %q of Project %s is paused after %d failed runs in a row; resume it with `tern-kata worker resume %s`", j.JobName, j.ProjectName, s.Failed, j.JobUID)
		}
	}
	if err := w.saveStreak(j.ProjectUID, j.JobUID, s); err != nil {
		w.opt.Log("saving the failure count of job %s: %v", j.JobUID, err)
	}
}

// pauseRefusal is why a paused job admits no run, nil when it is not paused. A pause with pausing since turned off stays
// until resumed: only a resume lifts it.
func (w *Worker) pauseRefusal(ps *projectState, job cronjob.Job) error {
	s, err := w.loadStreak(ps.project.UID, job.UID)
	if err != nil {
		w.opt.Log("%v; counting starts again", err)
		return nil
	}
	if !s.Paused {
		return nil
	}
	p := PausedJob{JobUID: job.UID, Failed: s.Failed, InKata: s.InKata}
	return &busyError{fmt.Sprintf("job %q is paused: %s", job.Name, p.Reason()), false}
}

// ResumeJob lifts a job's pause and starts its count again from none. It refuses a job that is not paused.
func (w *Worker) ResumeJob(ctx context.Context, jobUID, by string) (PausedJob, error) {
	if err := w.stopRefusal(OpResumeJob); err != nil {
		return PausedJob{}, err
	}
	for _, p := range w.PausedJobs() {
		if p.JobUID != jobUID {
			continue
		}
		ps := w.projectNamed(p.Project)
		lock := w.streakLock(ps.project.UID, jobUID)
		lock.Lock()
		defer lock.Unlock()
		s, err := w.loadStreak(ps.project.UID, jobUID)
		if err != nil {
			return PausedJob{}, err
		}
		if s.InKata { // reads kata first: a pause whose answer was lost may be there
			if err := w.resumeInKata(ctx, ps, jobUID, by); err != nil {
				return PausedJob{}, err
			}
		}
		s = streakFile{Seen: s.Seen}
		if err := w.saveStreak(ps.project.UID, jobUID, s); err != nil {
			return PausedJob{}, err
		}
		w.opt.Log("job %q of Project %s was resumed", p.Name, p.Project)
		w.kick(ps) // its waiting occurrences are due another look
		return p, nil
	}
	return PausedJob{}, fmt.Errorf("job %s is not paused by this worker", jobUID)
}

func (w *Worker) PausedJobs() []PausedJob {
	var out []PausedJob
	for _, ps := range w.projects {
		w.mu.Lock()
		resolved, uid, name, loaded := ps.resolved, ps.project.UID, ps.cfg.Name, ps.jobs != nil
		names := map[string]string{}
		for id, job := range ps.jobs {
			names[id] = job.Name
		}
		w.mu.Unlock()
		if !resolved {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(w.opt.Dirs.ProjectDir(uid), streakDir))
		if err != nil {
			continue
		}
		for _, e := range entries {
			jobUID, ok := strings.CutSuffix(e.Name(), ".json")
			if !ok {
				continue
			}
			s, err := w.loadStreak(uid, jobUID)
			if err != nil || !s.Paused {
				continue
			}
			if _, live := names[jobUID]; !live && loaded {
				continue // the job is gone or archived: nothing to resume
			}
			out = append(out, PausedJob{Project: name, JobUID: jobUID, Name: cmp.Or(names[jobUID], s.Name), Failed: s.Failed, Since: s.Since, InKata: s.InKata})
		}
	}
	slices.SortFunc(out, func(a, b PausedJob) int {
		if c := strings.Compare(a.Project, b.Project); c != 0 {
			return c
		}
		return strings.Compare(a.Name+a.JobUID, b.Name+b.JobUID)
	})
	return out
}

// resumeInKata turns the job back on in kata when it is off there. It reads the job from kata, since the cached listing
// may be stale or empty; a job kata already has on needs no write, and one kata no longer lists has nothing to resume.
// The failure file is cleared only after this returns nil, that is once kata has the job on.
func (w *Worker) resumeInKata(ctx context.Context, ps *projectState, jobUID, by string) error {
	list, err := w.opt.Kata.Jobs(ctx, ps.project.ID)
	if err != nil {
		return fmt.Errorf("job %s could not be read from kata: %w", jobUID, err)
	}
	i := slices.IndexFunc(list.Jobs, func(j cronjob.Job) bool { return j.UID == jobUID })
	if i < 0 || list.Jobs[i].Definition.Enabled {
		return nil
	}
	job := list.Jobs[i]
	if err := w.opt.Kata.ResumeJob(ctx, ps.project.ID, jobUID, job.DefinitionEventUID, cmp.Or(by, ps.actor)); err != nil {
		return fmt.Errorf("job %q could not be turned back on in kata: %w", job.Name, err)
	}
	return nil
}

// syncPauses keeps kata's job pauses and the failure files in step, after a job listing, for the Project whose lease
// this worker holds: a pause the worker still has to write is written (guarded on the job's current definition
// version; a conflict is tried again after the next listing), and a pause the worker wrote that someone turned off
// again, or back on, is dropped so the job's failure count starts again. A pause that only the failure file holds (made
// while the daemon had no job pause) is one still to write.
func (w *Worker) syncPauses(ctx context.Context, ps *projectState) {
	if !w.leaseHeld(ps) {
		return
	}
	entries, err := os.ReadDir(filepath.Join(w.opt.Dirs.ProjectDir(ps.project.UID), streakDir))
	if err != nil {
		return
	}
	for _, e := range entries {
		jobUID, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || ctx.Err() != nil {
			continue
		}
		w.mu.Lock()
		job, live := ps.jobs[jobUID]
		w.mu.Unlock()
		if live {
			w.syncPause(ctx, ps, job)
		}
	}
}

func (w *Worker) syncPause(ctx context.Context, ps *projectState, job cronjob.Job) {
	lock := w.streakLock(ps.project.UID, job.UID)
	lock.Lock()
	defer lock.Unlock()
	s, err := w.loadStreak(ps.project.UID, job.UID)
	if err != nil || !s.Paused {
		return
	}
	if !s.InKata {
		s.InKata, s.PausePending = true, true
		// saved before the write, so a resume after a lost answer still turns the job back on in kata
		if err := w.saveStreak(ps.project.UID, job.UID, s); err != nil {
			w.opt.Log("saving the failure count of job %s: %v", job.UID, err)
			return
		}
	}
	switch {
	case s.PausePending && !job.Definition.Enabled: // someone turned it off already: the pause is in kata
		s.PausePending, s.PausedEventUID = false, job.DefinitionEventUID
	case s.PausePending:
		uid, err := w.opt.Kata.PauseJob(ctx, ps.project.ID, job.UID, job.DefinitionEventUID, ps.actor)
		switch {
		case errors.Is(err, ErrConflict) || errors.Is(err, ErrRevisionConflict):
			poke(ps.wake) // the job changed since it was listed: the next listing decides again
			return
		case err != nil:
			if ctx.Err() == nil {
				w.opt.Log("job %q of Project %s could not be paused in kata: %v", job.Name, ps.cfg.Name, err)
			}
			return
		}
		s.PausePending, s.PausedEventUID = false, uid
		w.opt.Log("job %q of Project %s is paused in kata", job.Name, ps.cfg.Name)
	case job.Definition.Enabled && job.DefinitionEventUID != s.PausedEventUID:
		w.opt.Log("job %q was turned back on in kata; its failure count starts again", job.Name)
		s = streakFile{Seen: s.Seen}
		defer w.kick(ps)
	default:
		return
	}
	if err := w.saveStreak(ps.project.UID, job.UID, s); err != nil {
		w.opt.Log("saving the failure count of job %s: %v", job.UID, err)
	}
}
