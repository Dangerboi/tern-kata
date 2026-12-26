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
		until := "the worker's next look at it"
		if j := w.store.lastKnown(uid); j != nil && j.Wake == nil {
			_, abandoned := w.store.Acknowledged(uid)
			switch alive, proof := w.life(j).groupAnswer(j); {
			case !alive:
			case !j.hasProcess() && !abandoned:
				until = "someone abandons it: it was caught while its agent was being started, so the worker cannot tell whether the agent runs"
			case !j.hasProcess():
			case proof.State == GroupUnchecked:
				until = "its agent is known to be gone, which cannot be checked now: " + j.processLine("the agent", proof)
			case j.HC != nil:
				until = fmt.Sprintf("its agent's terminal %s has ended (to end it: %s)", j.HC.Address, hcKillCommand(w.opt.Config.HC.bin(), w.opt.Config.HC.session(), j.HC.Address))
			default:
				until = fmt.Sprintf("its process group %d is gone", j.Launch.PGID)
			}
		}
		slots = append(slots, QuarantinedSlot{UID: uid, Until: until})
	}
	slices.SortFunc(slots, func(a, b QuarantinedSlot) int { return strings.Compare(a.UID, b.UID) })
	return slots
}
