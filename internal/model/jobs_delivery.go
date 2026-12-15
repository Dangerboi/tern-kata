package model

import (
	"strconv"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

// The inspector's lines from kata v0.27's delivery view and dispatch explanation of the selected Native job. A daemon before
// v0.27 sends neither, and the lines are left out.

// dispatchWhy is the "Why" line: the gate's reason, then kata's own detail sentence when it sends one, else kata's meaning of the
// reason. Empty value when no explanation is held for the job.
func (m Model) dispatchWhy(job CronJob) JobFact {
	held := m.Jobs.Dispatch
	if held == nil || held.JobUID != job.UID || held.DefinitionEventUID != job.DefinitionEventUID || job.Archived() || m.Jobs.ProjectArchived {
		return JobFact{}
	}
	words := held.Detail
	if words == "" {
		words = cronjob.DispatchWords(held.Reason)
	}
	value := held.Reason
	if words != value {
		value += " · " + words
	}
	return JobFact{Label: "Why", Value: value, Warn: cronjob.DispatchFault(held.Reason)}
}

// lastSweep is the "Last sweep" line, from the sweep kata's daemon last saw do something. Empty when the daemon records none.
func (m Model) lastSweep(job CronJob, now time.Time) string {
	held := m.Jobs.Dispatch
	if held == nil || held.JobUID != job.UID || held.DefinitionEventUID != job.DefinitionEventUID || job.Archived() || m.Jobs.ProjectArchived || held.ObservingSince.IsZero() || held.LastNonIdle == nil {
		return ""
	}
	l := held.LastNonIdle
	words := l.Reason
	if l.Reason == "delivered" {
		words += " " + strconv.FormatInt(l.Delivered, 10)
	}
	words += " · " + m.Calendar.Read(l.At, now)
	if l.More {
		words += " · more to come"
	}
	return words
}

// deliveryFacts are the lines of the job's delivery: its state, when the next occurrence is due, how many are waiting, the child
// delivered last and the sweep that last did something.
func (m Model) deliveryFacts(job CronJob, now time.Time) []JobFact {
	var facts []JobFact
	d := m.deliveryOf(job)
	if d != nil && d.State != "" { // no state: the view a write carried over, which holds only what a write cannot change
		state := string(d.State)
		warn := d.Error != ""
		switch d.State {
		case cronjob.DeliveryPaused:
			state += " · " + cronjob.DeliveryReasonWords(d.Reason)
		case cronjob.DeliveryBehind:
			state += " · not caught up"
			warn = true
		case cronjob.DeliveryError:
			warn = true
		}
		if d.Error != "" {
			state += " · " + d.Error
		}
		if d.OnSpoke() {
			state += " · seen from a spoke; the hub may differ"
		}
		facts = append(facts, JobFact{Label: "Delivery", Value: state, Warn: warn})
		if !d.NextDue.IsZero() {
			facts = append(facts, JobFact{Label: "Next due", Value: m.Calendar.Read(d.NextDue, now), Warn: d.State == cronjob.DeliveryBehind})
		}
		if d.Pending > 0 || d.PendingMore {
			pending := strconv.FormatInt(d.Pending, 10)
			if d.PendingMore {
				pending += " (more)"
			}
			facts = append(facts, JobFact{Label: "Pending", Value: pending})
		}
	}
	if d != nil && d.LastChild != nil {
		facts = append(facts, JobFact{Label: "Last child", Value: m.lastChildWords(job, *d.LastChild, now)})
	}
	if sweep := m.lastSweep(job, now); sweep != "" {
		facts = append(facts, JobFact{Label: "Last sweep", Value: sweep})
	}
	return facts
}

// lastChildWords is the child as "#ab12 Tick · 18:00" when the Page has read it among the job's children, else its uid.
func (m Model) lastChildWords(job CronJob, c cronjob.DeliveryChild, now time.Time) string {
	ref := c.UID
	for _, child := range m.Jobs.Activity[job.UID].Children {
		if child.UID == c.UID {
			ref = "#" + child.ShortID + " " + child.Title
			break
		}
	}
	return ref + " · " + m.Calendar.Read(c.ScheduledAt, now)
}

// deliveryOf is the job's delivery view, nil when it has none or its Project is archived: kata answers no job of an archived
// Project, so what the Page holds is a stale snapshot.
func (m Model) deliveryOf(job CronJob) *cronjob.Delivery {
	if m.Jobs.ProjectArchived || job.Archived() {
		return nil
	}
	return job.Delivery
}
