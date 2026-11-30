package model

import (
	"time"
)

type LiveState struct {
	Cursor           int64
	StreamGeneration int64
	StreamConnected  bool
	Stale            bool
	StreamErr        error
	ReconnectAttempt int
	Refreshing       bool
	PendingCursor    int64
	Resetting        bool
	dayInFlight      bool // the end-of-day wake fired while a read was in flight; a result still dated that day reads again
	readOwed         bool // an Issue was written while a read was in flight; that read may predate the write, so its result is followed by another
	wakeGeneration   int64
	// snapshotReads numbers the snapshot and id-lookup reads; only the answer to the newest is applied.
	snapshotReads Latest
	// resubscribe says the next snapshot starts a new event stream: the Pane switched to another daemon, whose events the old stream does not carry.
	resubscribe bool
}

// WakeAt asks for one wake at At, the end of the local day Day. Generation numbers the asks; a wake replaces an older one
// and is ignored once a newer one has been asked for.
type WakeAt struct {
	Day        string
	At         time.Time
	Generation int64
}

func (WakeAt) cmd() {}

type DayEnded struct{ Day string }

func (DayEnded) msg() {}

type Subscribe struct {
	Workspace  string
	AfterID    int64
	Generation int64
	Delay      time.Duration
}

func (Subscribe) cmd() {}

// OversizedEvent is the Type of a StreamEvent for a frame too large for kata's client to read: it carries only its position.
const OversizedEvent = "stream.oversized"

type StreamOpened struct{ Generation int64 }

func (StreamOpened) msg() {}

type StreamEvent struct {
	Generation int64
	ID         int64
	Type       string
}

func (StreamEvent) msg() {}

type StreamDropped struct {
	Generation int64
	Err        error
}

func (StreamDropped) msg() {}

// DaemonVersionRead is the version the daemon answered with when a subscription began, sent when it differs from the one the
// connection held: a daemon replaced at the same address. Generation is the subscription's.
type DaemonVersionRead struct {
	Generation int64
	Version    string
}

func (DaemonVersionRead) msg() {}

type Retry struct{}

func (Retry) msg() {}

func startStream(m Model, delay time.Duration) (Model, []Cmd) {
	m.StreamGeneration++
	m.StreamConnected = false
	return m, []Cmd{Subscribe{Workspace: m.Workspace, AfterID: m.Cursor, Generation: m.StreamGeneration, Delay: delay}}
}

func streamLost(m Model, err error) (Model, []Cmd) {
	m.Stale = true
	m.StreamErr = err
	m.ReconnectAttempt++
	return startStream(m, time.Second<<min(m.ReconnectAttempt-1, 5))
}

func updateLive(m Model, msg Msg) (Model, []Cmd) {
	switch msg := msg.(type) {
	case StreamOpened:
		if msg.Generation != m.StreamGeneration {
			return m, nil
		}
		m.StreamConnected = true
		m.AgentClose = m.AgentClose.forgetUnreadable()
		m, cmds := askAttention(m)
		if m.Stale {
			var more []Cmd
			m, more = snapshotChanged(m)
			cmds = append(cmds, more...)
		}
		return m, append(cmds, reaskAccount(&m)...)
	case StreamEvent:
		if msg.Generation != m.StreamGeneration {
			return m, nil
		}
		m, asked := driveTeams(m, true)
		if msg.Type == "issue.commented" || msg.Type == OversizedEvent {
			var read []Cmd
			m, read = readSweepComments(m)
			asked = append(asked, read...)
		}
		if attentionChangesTheCount(msg.Type) {
			var counted []Cmd
			m, counted = askAttention(m)
			asked = append(asked, counted...)
		}
		if msg.Type == "sync.reset_required" {
			m.Stale = true
			m.Resetting = true
			m.StreamConnected = false
			m.Refreshing = false
			m, more := snapshotChanged(m)
			return m, append(asked, more...)
		}
		if msg.Type == "project.metadata_updated" || msg.Type == OversizedEvent { // it may be the Project's shared Lane list, even when the snapshot covers the event
			var lanes []Cmd
			m, lanes = m.lanesRefresh()
			asked = append(asked, lanes...)
		}
		if msg.ID <= m.Cursor {
			return m, asked
		}
		m.PendingCursor = max(m.PendingCursor, msg.ID)
		m, more := snapshotChanged(m)
		return m, append(asked, more...)
	case SearchByMeaningDone:
		return searchMeaningDone(m, msg)
	case SearchIDLooked:
		if !m.snapshotReads.IsCurrent(msg.Request) {
			return m, nil
		}
		m.Refreshing = false
		m.IDSearch = IDSearch{ShortID: msg.ShortID, UID: msg.UID}
		return snapshotChanged(m)
	case DaemonVersionRead:
		if msg.Generation == m.StreamGeneration && m.Daemon.Kind != "" {
			m.Daemon.Version = msg.Version
		}
		return m, nil
	case StreamDropped:
		if msg.Generation != m.StreamGeneration {
			return m, nil
		}
		return streamLost(m, msg.Err)
	case DayEnded:
		if msg.Day != m.Calendar.Date {
			return m, nil
		}
		m.dayInFlight = m.Refreshing
		m.etag = "" // a 304 would keep the old day
		return snapshotChanged(m)
	case SnapshotLoaded:
		return snapshotLoaded(m, msg)
	case SnapshotFailed:
		return snapshotFailed(m, msg)
	case Retry:
		if m.Err != nil && !m.Loading {
			m.Err = nil
			m.Loading = true
			return m, []Cmd{LoadProject{Workspace: m.Workspace}}
		}
	}
	return m, nil
}
