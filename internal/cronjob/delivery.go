package cronjob

import "time"

// DeliveryState is kata's own verdict on a Native job's delivery (kata v0.27): whether delivery has caught up. A state a newer
// kata adds reads as itself.
type DeliveryState string

const (
	DeliveryActive DeliveryState = "active"
	// DeliveryBehind says the next undelivered occurrence is at least two minutes overdue: not caught up, which is not the same as
	// a hub that is down.
	DeliveryBehind DeliveryState = "behind"
	DeliveryPaused DeliveryState = "paused"
	// DeliveryError says the job's progress, schedule or recipient is invalid; Delivery.Error holds kata's words.
	DeliveryError DeliveryState = "error"
)

// Delivery is how far a Native job's delivery has reached, as kata reads it (the delivery view of a daemon from kata v0.27).
// Only the members the Pane shows are held. Zero times are absent members.
type Delivery struct {
	State DeliveryState
	// Reason is the paused reason code, empty unless State is DeliveryPaused (an error may come with one too).
	Reason string
	// Error is kata's own text of an evaluation failure, empty when there is none.
	Error string
	// Authority is where delivery happens: "local", "hub", "hub_disabled" or "spoke".
	Authority string
	// Through is the durable checkpoint: the last pass that delivered. Idle sweeps do not move it.
	Through time.Time
	// NextDue is the first occurrence after Through, or after a later discard cutoff. A past time is work not yet delivered.
	NextDue time.Time
	// Pending is the next bounded batch of due occurrences (at most 50), PendingMore says another step follows it.
	Pending     int64
	PendingMore bool
	// LastChild is the latest live child kata links to the job's parent with this job's provenance, nil when there is none.
	LastChild *DeliveryChild
}

type DeliveryChild struct {
	UID         string
	ScheduledAt time.Time
}

// OnSpoke says the delivery was read on a spoke, which cannot see the hub's pause state.
func (d Delivery) OnSpoke() bool { return d.Authority == "spoke" }

// DeliveryReasonWords is the words of a paused reason code of the delivery view. A code a newer kata sends comes back as it is.
func DeliveryReasonWords(code string) string {
	switch code {
	case "not_owning_hub":
		return "hub binding disabled"
	case "project_paused":
		return "Project cron paused"
	case "job_deleted":
		return "archived"
	case "disabled":
		return "disabled"
	case "parent_missing":
		return "parent missing"
	case "parent_deleted":
		return "parent deleted"
	case "parent_not_open":
		return "parent closed"
	}
	return code
}

// Dispatch is why a Native job's dispatch gate is open or shut right now (kata v0.27's dispatch explanation), plus what this
// daemon has seen its sweeps do since it started.
type Dispatch struct {
	// Reason is the gate's reason code; Detail is kata's own sentence for it, set only for the invalid-state codes and "error".
	Reason, Detail string
	// ObservingSince is when the daemon began recording sweeps, zero when it records none. Last and LastNonIdle are nil until it
	// has seen one.
	ObservingSince    time.Time
	Last, LastNonIdle *DispatchDecision
}

// DispatchDecision is one recorded sweep of the job.
type DispatchDecision struct {
	At     time.Time
	Reason string
	// Delivered is how many children the sweep made; More says another step follows.
	Delivered int64
	More      bool
}

// DispatchWords is kata's own meaning of a dispatch reason code (kata's cron reference), so the Pane words the gate as kata does.
// A code a newer kata sends comes back as it is.
func DispatchWords(code string) string {
	switch code {
	case "due":
		return "The read-only plan has a due child."
	case "delivered":
		return "A recorded batch committed child issues."
	case "idle":
		return "The gate was open and no occurrence was due."
	case "skipped":
		return "Progress advanced without delivering children."
	case "scanning":
		return "A bounded latest calendar scan is unfinished."
	case "external_adapter":
		return "An external adapter owns scheduling."
	case "disabled", "deleted", "job_missing":
		return "The definition was disabled, deleted, or absent."
	case "replica", "binding_disabled":
		return "Delivery belongs to the hub, or its binding was disabled."
	case "project_unavailable":
		return "The project was absent, archived, or reserved for the system."
	case "project_paused":
		return "The project's cron delivery is paused."
	case "definition_changed":
		return "The definition changed after enumeration; the next sweep retries."
	case "parent_missing", "parent_deleted", "parent_closed":
		return "The bound parent could not accept delivery."
	case "progress_invalid", "passover_invalid", "schedule_invalid", "recipient_invalid":
		return "Delivery failed closed on invalid stored state, cutoff, or recipient."
	case "error":
		return "A recorded dispatch batch failed; inspect daemon logs for detail."
	}
	return code
}

// DispatchFault says the reason is a fault in the job's stored state or in dispatch itself, not a gate that is shut or open on
// purpose.
func DispatchFault(code string) bool {
	switch code {
	case "progress_invalid", "passover_invalid", "schedule_invalid", "recipient_invalid", "error":
		return true
	}
	return false
}
