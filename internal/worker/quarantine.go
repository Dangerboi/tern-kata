package worker

import (
	"fmt"
	"slices"
	"strings"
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

// syncLostSlots looks again at the slots of runs that are not among journals, the ones just scanned: a quarantined run's slot is
// freed here and nowhere else.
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

// lostOccupies is occupiesSlot for a run whose journal is in quarantine, answered from its last known process. A run caught while
// its agent was being started has none to look for, so it counts until someone abandons it. A woken agent is not the worker's.
func (w *Worker) lostOccupies(uid string) bool {
	j := w.store.lastKnown(uid)
	if j == nil || j.Wake != nil || !w.life(j).mayBeAlive(j) {
		return false
	}
	if _, seen := w.store.Acknowledged(uid); seen {
		return j.hasProcess()
	}
	return true
}

// QuarantinedSlot is a quarantined run that keeps its Project's slot; Until says what frees it.
type QuarantinedSlot struct{ UID, Until string }

func (w *Worker) quarantinedSlots() (slots []QuarantinedSlot) {
	var uids []string
	w.mu.Lock()
	for _, ps := range w.projects {
		for uid := range ps.held {
			uids = append(uids, uid)
		}
	}
	w.mu.Unlock()
	for _, uid := range uids {
		if !w.store.IsQuarantined(uid) {
			continue
		}
		until := "someone abandons it: it was caught while its agent was being started, so the worker cannot tell whether the agent runs"
		switch j := w.store.lastKnown(uid); {
		case j == nil || j.Wake != nil:
			until = "the worker's next look at it"
		case j.HC != nil && j.HC.Address != "":
			until = fmt.Sprintf("its agent's terminal %s is known to have ended (`hc kill %s` ends it)", j.HC.Address, j.HC.Address)
		case j.Launch != nil:
			until = fmt.Sprintf("its process group %d is known to be gone", j.Launch.PGID)
		}
		slots = append(slots, QuarantinedSlot{UID: uid, Until: until})
	}
	slices.SortFunc(slots, func(a, b QuarantinedSlot) int { return strings.Compare(a.UID, b.UID) })
	return slots
}
