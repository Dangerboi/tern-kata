package model

// Recurrence is the kata recurrence an Issue belongs to, as the Issue detail shows it. The gateway translates it from the
// Collection snapshot. A Recurrence with Stopped set has only that: kata no longer lists a deleted recurrence, so its other
// fields are unknown.
type Recurrence struct {
	UID string
	RecurrenceTerms
	Next     string // YYYY-MM-DD of the next Occurrence; empty once the series is exhausted
	Revision int64
	Stopped  bool
}

// RecurrenceTerms are the three values that make a recurrence's schedule: kata's rule text (Schedule reads it), the start
// date as YYYY-MM-DD and the IANA time zone. They are written together and a Guarded write compares them together.
type RecurrenceTerms struct{ Rule, Start, TimeZone string }

func (r Recurrence) Schedule() Schedule { return ParseSchedule(r.Rule) }

// Text is what the Issue detail's Recurring property reads: the schedule in words and the next Occurrence's date, the rule
// itself when it is raw, or "stopped".
func (r Recurrence) Text() string {
	s := r.Schedule()
	switch {
	case r.Stopped:
		return "stopped"
	case s.IsRaw() || r.Next == "":
		return s.Words()
	}
	return s.Words() + " · next " + r.Next
}

// CreateRecurrenceCmd makes the Issue the first Occurrence of a new recurrence; the Daemon gateway builds the template from the
// Issue as it stands.
type CreateRecurrenceCmd struct {
	// Connection is the daemon connection the write was asked on; the Gateway does not send it once another daemon is installed.
	Connection            int
	Workspace, UID, Actor string
	ProjectID             int64
	RecurrenceTerms
}

func (CreateRecurrenceCmd) cmd() {}

// ChangeRecurrenceCmd is a Guarded write of the schedule: the Daemon gateway sends the terms at the recurrence's current
// revision, and writes nothing when the recurrence's terms differ from the Opened ones the card read. The template is never sent.
type ChangeRecurrenceCmd struct {
	// Connection is the daemon connection the write was asked on; the Gateway does not send it once another daemon is installed.
	Connection            int
	Workspace, UID, Actor string
	ProjectID             int64
	RecurrenceUID         string
	RecurrenceTerms
	Opened RecurrenceTerms
}

func (ChangeRecurrenceCmd) cmd() {}

// StopRecurrenceCmd is a Guarded write: the Daemon gateway deletes the recurrence at its current revision and writes nothing
// when its terms differ from the Opened ones the card read; the Occurrences stay.
type StopRecurrenceCmd struct {
	// Connection is the daemon connection the write was asked on; the Gateway does not send it once another daemon is installed.
	Connection            int
	Workspace, UID, Actor string
	ProjectID             int64
	RecurrenceUID         string
	Opened                RecurrenceTerms
}

func (StopRecurrenceCmd) cmd() {}

// RecurrenceResultMsg is the result of a recurrence write for the Issue UID; Err is nil when it landed. Changed is the
// current recurrence when a change found the schedule moved meanwhile: nothing was written and Err is nil.
type RecurrenceResultMsg struct {
	UID     string
	Err     error
	Changed *Recurrence
	// Connection is the connection the write was asked on; an answer from an older one is dropped. NotSent says the Gateway never
	// sent it because the Pane had switched daemons since.
	Connection int
	NotSent    bool
}

func (RecurrenceResultMsg) msg() {}
