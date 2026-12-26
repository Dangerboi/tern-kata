package worker

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Dangerboi/tern-kata/internal/hc"
)

// quarantined follows up a journal a scan moved to quarantine: nothing can be reported for the run any more, so a stop waits for
// it only while this worker drives it. Its slot is the Project loop's to free (syncLostSlots), which is woken for it.
func (w *Worker) quarantined(uid string) {
	w.opt.Log("run %s: its journal could not be read and was moved to quarantine", uid)
	w.mu.Lock()
	for _, ps := range w.projects {
		if ps.held[uid] != 0 {
			w.kick(ps)
		}
	}
	w.mu.Unlock()
	w.settleFlight(uid, false)
}

// syncLostSlots looks again at the slots of runs that are not among journals, the ones just scanned: the slot of a
// quarantined run nothing drives is freed here.
func (w *Worker) syncLostSlots(ps *projectState, journals []*Journal) {
	read := make(map[string]bool, len(journals))
	for _, j := range journals {
		read[j.RunUID] = true
	}
	var lost []string
	w.mu.Lock()
	for uid := range ps.held {
		if !read[uid] {
			lost = append(lost, uid)
		}
	}
	w.mu.Unlock()
	for _, uid := range lost {
		_ = w.syncSlot(ps, uid)
	}
}

// lostProcess is the last known process of a quarantined run, nil when there is none. early means the answer may still change by
// itself: this worker drives the run, or hc may still be creating the terminal its launch asked for.
func (w *Worker) lostProcess(uid string) (j *Journal, early bool) {
	w.mu.Lock()
	driven := w.flight[uid].driven
	w.mu.Unlock()
	j = w.store.lastKnown(uid)
	if driven || j == nil || !j.hcLaunchOpen() {
		return j, driven
	}
	bound := j.HC.LaunchedAt.Add(2 * hc.CallTimeout) // as resolveHCLaunch
	early = w.clock.Now().Before(bound)
	if w.findLostTerminal(j, early) {
		w.mu.Lock()
		delete(w.lostUnchecked, uid) // hc has just answered
		w.mu.Unlock()
		return w.store.lastKnown(uid), false
	}
	return j, early
}

// lostOccupies is whether a quarantined run keeps its slot: until its agent is known to be gone, or, when it was caught at its start
// and nothing is known of the agent, until someone abandons it.
func (w *Worker) lostOccupies(uid string) bool {
	j, early := w.lostProcess(uid)
	if early || j == nil {
		return early
	}
	_, abandoned := w.store.Acknowledged(uid)
	return w.life(j).lostOccupies(j, abandoned)
}

// hcLaunchOpen is whether the run was caught while hc started its terminal, whose address is not known.
func (j *Journal) hcLaunchOpen() bool {
	return j.Phase == PhaseLaunching && j.HC != nil && j.HC.Address == ""
}

// findLostTerminal looks for the terminal of a quarantined run's open hc launch by the launch's nonce, and notes what it learns as
// the run's process: the terminal, or, unless it is early for that, that nothing started. False means it learned nothing.
func (w *Worker) findLostTerminal(j *Journal, early bool) bool {
	info, err := w.hcli.Info(w.ctx)
	if err != nil || info.CoreID != j.HC.CoreID {
		return false
	}
	found, err := w.hcli.List(w.ctx, true, map[string]string{hcLabelNonce: j.HC.Nonce})
	switch {
	case err != nil:
		return false
	case len(found) == 0 && !early:
		w.store.noteProcess(j.RunUID, func(j *Journal) { _ = j.abortHCLaunch() })
		return true
	case len(found) == 1:
		if term, err := w.hcli.Get(w.ctx, found[0]); err == nil && hcMatches(term, j.HC) {
			w.store.noteProcess(j.RunUID, func(j *Journal) { _ = j.markHCStarted(term) })
			return true
		}
	}
	return false
}

// lostUncheckedFor is how long the agent of an abandoned run must have been impossible to check before its job runs again.
const lostUncheckedFor = 5 * time.Minute

// openLostGate opens the overlap gate a quarantined run closes, once someone has abandoned the run and its agent no longer runs.
// Unlike the slot, the job does not wait without end for an agent that cannot be checked.
func (w *Worker) openLostGate(uid string) (opened bool) {
	if _, abandoned := w.store.Acknowledged(uid); !abandoned {
		return false
	}
	j, early := w.lostProcess(uid)
	unchecked := false
	if !early && j != nil && j.Wake == nil {
		_, proof := w.life(j).groupAnswer(j)
		if j.hasProcess() && proof.State == GroupPresent {
			early = true
		}
		unchecked = j.hcLaunchOpen() || j.hasProcess() && proof.State == GroupUnchecked
	}
	w.mu.Lock()
	since, waiting := w.lostUnchecked[uid]
	switch {
	case early || !unchecked:
		delete(w.lostUnchecked, uid)
	case !waiting:
		since = w.clock.Now()
		if w.lostUnchecked == nil {
			w.lostUnchecked = map[string]time.Time{}
		}
		w.lostUnchecked[uid] = since
	}
	if unchecked && w.clock.Now().Sub(since) >= lostUncheckedFor {
		unchecked = false
		delete(w.lostUnchecked, uid)
	}
	w.mu.Unlock()
	if early || unchecked {
		return false
	}
	w.store.openLostGate(uid)
	return true
}

// openLostGates opens what gates of the Project it can and wakes the Project for the occurrences that waited.
func (w *Worker) openLostGates(ps *projectState) {
	if ps.project.UID == "" {
		return // not looked up in kata yet: it admits nothing
	}
	for _, uid := range w.store.lostGates(ps.project.UID) {
		if w.openLostGate(uid) {
			w.kick(ps)
		}
	}
}

// QuarantinedSlot is a quarantined run that keeps its Project's slot, or holds back its job after it was abandoned; Until says what
// ends that.
type QuarantinedSlot struct{ UID, Keeps, Until string }

func (w *Worker) quarantinedSlots(gates []string) (slots []QuarantinedSlot) {
	held := map[string]bool{}
	w.mu.Lock()
	for _, ps := range w.projects {
		for uid := range ps.held {
			held[uid] = true
		}
	}
	w.mu.Unlock()
	uids := slices.Compact(slices.Sorted(slices.Values(slices.AppendSeq(slices.Clone(gates), maps.Keys(held)))))
	for _, uid := range uids {
		_, abandoned := w.store.Acknowledged(uid)
		gate := abandoned && slices.Contains(gates, uid)
		if !w.store.IsQuarantined(uid) || !held[uid] && !gate {
			continue
		}
		const holdsBack = "holds back its job, if that forbids overlap,"
		keeps := "keeps its slot"
		switch {
		case !held[uid]:
			keeps = holdsBack
		case gate:
			keeps += " and " + holdsBack
		}
		until := "the worker's next look at it"
		if j := w.store.lastKnown(uid); j != nil && j.Wake == nil {
			switch alive, proof := w.life(j).groupAnswer(j); {
			case !alive:
			case j.hcLaunchOpen():
				until = "hc says whether its launch started the agent's terminal, or, when hc cannot tell, someone abandons it"
				if abandoned {
					until = "hc says whether its launch started the agent's terminal, or has not been able to for about 5 minutes"
				}
			case !j.hasProcess() && !abandoned:
				until = "someone abandons it: it was caught while its agent was being started, so the worker cannot tell whether the agent runs"
			case !j.hasProcess():
			case proof.State == GroupUnchecked:
				until = "its " + j.runner() + " is known to be gone, which cannot be checked now: " + j.processName() + " cannot be checked: " + proof.Reason
				if gate {
					until += "; its job waits about 5 minutes for that at most"
					if held[uid] {
						until += ", its slot stays taken"
					}
				}
			case j.HC != nil:
				until = fmt.Sprintf("its agent's terminal %s has ended (to end it: %s)", j.HC.Address, hcKillCommand(w.opt.Config.HC.bin(), w.opt.Config.HC.session(), j.HC.Address))
			default:
				until = fmt.Sprintf("its process group %d is gone", j.Launch.PGID)
			}
		}
		slots = append(slots, QuarantinedSlot{UID: uid, Keeps: keeps, Until: until})
	}
	return slots
}
