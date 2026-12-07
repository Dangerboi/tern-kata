package worker

import (
	"time"
)

// Kata's cron controls (ADR-0023): a Project's cron can be paused in kata, and a person can discard the occurrences that
// came due while it was paused (or any time) with a discard cutoff.

// projectPauseText says why a Project's cron admits nothing, empty when it is not paused. An unreadable pause still
// pauses: nothing starts until someone pauses or resumes the Project again.
func projectPauseText(name string, p *ProjectPause) string {
	switch {
	case p == nil:
		return ""
	case p.Invalid:
		return "Project " + name + "'s cron pause in kata is unreadable, so nothing starts until it is paused or resumed again"
	}
	text := "Project " + name + "'s cron is paused in kata"
	if p.By != "" {
		text += " by " + p.By
	}
	if !p.At.IsZero() {
		text += " since " + p.At.UTC().Format(time.RFC3339)
	}
	if p.Reason != "" {
		text += ": " + p.Reason
	}
	return text
}

// projectPausedLocked is the Project's pause text as of the last job listing; the caller holds Worker.mu.
func (w *Worker) projectPausedLocked(ps *projectState) string {
	return projectPauseText(ps.cfg.Name, ps.projectPause)
}

func (w *Worker) projectPaused(ps *projectState) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.projectPausedLocked(ps)
}

// logPauseChange says once when the Project's pause turns on and when it clears. It runs on the Project loop.
func (w *Worker) logPauseChange(ps *projectState) {
	text := w.projectPaused(ps)
	switch {
	case text == ps.pauseSaid:
	case text != "":
		w.opt.Log("Project %s: cron paused in kata; admitting nothing", ps.cfg.Name)
	default:
		w.opt.Log("Project %s: cron resumed in kata", ps.cfg.Name)
	}
	ps.pauseSaid = text
}

// discardThrough removes the candidates at or before through (a discard cutoff in kata) and counts them.
func discardThrough(cands []time.Time, through time.Time) (rest []time.Time, discarded int) {
	if through.IsZero() {
		return cands, 0
	}
	for _, c := range cands {
		if c.After(through) {
			rest = append(rest, c)
		} else {
			discarded++
		}
	}
	return rest, discarded
}

// passoverOf is the job's discard cutoff in kata, as of the last job listing.
func (w *Worker) passoverOf(ps *projectState, jobUID string) (Passover, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, ok := ps.passovers[jobUID]
	return p, ok
}
