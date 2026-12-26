package model

import (
	"strconv"
	"time"
)

// Search by meaning needs embeddings on the kata daemon. This file is what the Pane knows of that setup: the status kata reports
// for the daemon the Pane is connected to, and the Config Page's row that words it, which opens the card and offers turning it on
// and restarting the daemon. Other places that act on the setup
// read the same EmbeddingsStatus.

// EmbeddingsProvider is who produces the vectors search by meaning ranks with, as kata names it.
type EmbeddingsProvider string

const (
	// EmbeddingsOff is no provider: kata searches by words.
	EmbeddingsOff     EmbeddingsProvider = "none"
	EmbeddingsOllama  EmbeddingsProvider = "ollama"
	EmbeddingsBuiltIn EmbeddingsProvider = "built_in"
	// EmbeddingsOther is a provider set in kata's config.toml that is neither Ollama nor kata's built-in model.
	EmbeddingsOther EmbeddingsProvider = "other"
)

// EmbeddingsJobState is where kata's setup job is.
type EmbeddingsJobState string

const (
	EmbeddingsDownloading EmbeddingsJobState = "downloading"
	// EmbeddingsRestart is config.toml written: kata uses the setup after its daemon restarts.
	EmbeddingsRestart EmbeddingsJobState = "restart"
	EmbeddingsFailed  EmbeddingsJobState = "failed"
)

// EmbeddingsJob is the setup job living in the daemon's memory. Downloaded and Total are bytes; Error is kata's reason when the
// job failed (kata words it generally for an account without daemon administration). TurningOff marks a restart that applies a
// saved Turn off; kata older than v0.28 never says it.
type EmbeddingsJob struct {
	State             EmbeddingsJobState
	Downloaded, Total int64
	Error             string
	TurningOff        bool
}

// EmbeddingsIndexing is kata embedding the Issues in the background. Done and Total are Issues; both are zero when kata withholds
// them from an account without daemon administration. ETA is zero when kata gives none.
type EmbeddingsIndexing struct {
	Done, Total int64
	ETA         time.Duration
	Failed      bool
}

// EmbeddingsStatus is kata's answer for one daemon. Job and Indexing are nil when there is none. CanChange says this account may
// turn search by meaning on. Remote says the daemon runs on another machine. Host is that machine as the Pane reaches it ("" when
// unknown or the daemon is local).
type EmbeddingsStatus struct {
	Provider        EmbeddingsProvider
	DownloadBytes   int64
	OllamaAvailable bool
	CanChange       bool
	// CanRestart says this account may restart the daemon through kata (the restart route); kata older than v0.24 never says it.
	CanRestart bool
	// CanTurnOff says search by meaning is in use and no job is pending, so kata would take a Turn off from an administrator; it
	// reports it to other accounts too. kata older than v0.28 never says it.
	CanTurnOff bool
	// RestartInProgress says kata is restarting the daemon for the setup.
	RestartInProgress bool
	Job               *EmbeddingsJob
	Indexing          *EmbeddingsIndexing
	Remote            bool
	Host              string
}

// Busy says kata is still working: a download runs, a restart it was asked for is under way, or the indexing is going on, so the
// status is worth reading again soon. A failed indexing is not busy: it will not end by itself being read.
func (s EmbeddingsStatus) Busy() bool {
	if s.RestartInProgress {
		return true
	}
	if s.Job != nil && s.Job.State == EmbeddingsDownloading {
		return true
	}
	return s.Provider != EmbeddingsOff && s.Indexing != nil && !s.Indexing.Failed
}

// failed says the setup job failed or the indexing of a provider in use failed.
func (s EmbeddingsStatus) failed() bool {
	return s.Job != nil && s.Job.State == EmbeddingsFailed || s.Provider != EmbeddingsOff && s.Indexing != nil && s.Indexing.Failed
}

// RestartOwed says config.toml was written, by the setup job or a Turn off, and waits for a kata daemon restart.
func (s EmbeddingsStatus) RestartOwed() bool { return s.Job != nil && s.Job.State == EmbeddingsRestart }

// usesHub says the daemon has no provider of its own and searches by meaning through its federation hub: kata offers to turn
// off what is in use, and only the hub's search is there.
func (s EmbeddingsStatus) usesHub() bool { return s.Provider == EmbeddingsOff && s.CanTurnOff }

// RestartOffered says the Pane may restart the daemon when a restart is owed: through kata's restart route when kata says this
// account may use it (a daemon on any machine), otherwise by `kata daemon restart` for a daemon on this machine.
func (s EmbeddingsStatus) RestartOffered() bool {
	return s.RestartOwed() && !s.RestartInProgress && (s.CanRestart || !s.Remote)
}

// redactedJobError is what kata puts in a job's error for an account that is not a daemon administrator, whatever failed.
const redactedJobError = "Search by meaning could not be turned on. Ask a daemon administrator for details."

// restartReason is why the last restart failed, as the job says it, or "" when it gives none. The wording kata redacts it to for
// accounts that are not administrators names the turn-on, not the restart, so it is replaced by one that fits.
func (s EmbeddingsStatus) restartReason() string {
	if s.Job == nil {
		return ""
	}
	reason := oneLine(s.Job.Error)
	if reason == redactedJobError {
		return "ask a daemon administrator for details"
	}
	return reason
}

// megabytes is a size as kata words it: decimal megabytes, rounded.
func megabytes(bytes int64) string { return strconv.FormatInt((bytes+500_000)/1_000_000, 10) }

// Words is the Config row's text for the status: the state, then what it means, separated by " · ".
func (s EmbeddingsStatus) Words() string {
	if s.Job != nil {
		switch s.Job.State {
		case EmbeddingsDownloading:
			if s.Job.Total > 0 {
				return "turning on · downloading " + megabytes(s.Job.Downloaded) + " / " + megabytes(s.Job.Total) + " MB"
			}
			return "turning on · downloading " + megabytes(s.Job.Downloaded) + " MB"
		case EmbeddingsRestart:
			state := "set up"
			if s.Job.TurningOff {
				state = "turning off"
			}
			if s.RestartInProgress {
				return state + " · the kata daemon is restarting"
			}
			words := state + " · needs a kata daemon restart"
			if reason := s.restartReason(); reason != "" {
				words += " · the last restart failed: " + reason
			}
			if s.Remote && !s.CanRestart {
				words += " · " + s.remoteRestartWords()
			}
			return words
		case EmbeddingsFailed:
			if reason := oneLine(s.Job.Error); reason != "" {
				return "not turned on · " + reason
			}
			return "not turned on"
		}
	}
	if s.Provider != EmbeddingsOff && s.Indexing != nil {
		return "on · " + s.Indexing.words()
	}
	switch s.Provider {
	case EmbeddingsBuiltIn:
		return "on · built-in model"
	case EmbeddingsOllama:
		return "on · your Ollama"
	case EmbeddingsOther:
		return "on · another provider (kata's config.toml)"
	}
	if s.usesHub() {
		return "on · your hub's search"
	}
	if !s.CanChange {
		return "off · turning it on needs a daemon administrator"
	}
	switch {
	case s.OllamaAvailable:
		return "off · searches by words · your Ollama will be used"
	case s.DownloadBytes > 0:
		return "off · searches by words · about " + megabytes(s.DownloadBytes) + " MB to download"
	}
	return "off · searches by words"
}

func (i EmbeddingsIndexing) words() string {
	if i.Failed {
		return "indexing failed"
	}
	text := "indexing"
	if i.Total > 0 {
		text += " " + strconv.FormatInt(i.Done, 10) + " / " + strconv.FormatInt(i.Total, 10) + " Issues"
	}
	if i.ETA > 0 {
		text += " · about " + strconv.Itoa(max(1, int((i.ETA+time.Minute-1)/time.Minute))) + " min"
	}
	return text
}

// embeddingsPollEvery is how long after an answer that is still busy the Config Page reads the status again.
const embeddingsPollEvery = 2 * time.Second

// LoadEmbeddingsStatus asks the daemon the Pane is connected to for its search by meaning status, After a pause when After is set
// (the poll). Request numbers the asks: an answer to an older one is dropped.
type LoadEmbeddingsStatus struct {
	Workspace string
	Request   int64
	After     time.Duration
}

func (LoadEmbeddingsStatus) cmd() {}

// EmbeddingsStatusLoaded answers LoadEmbeddingsStatus. Err is kata's error line; an older daemon answers 404.
type EmbeddingsStatusLoaded struct {
	Request int64
	Status  EmbeddingsStatus
	Err     error
}

func (EmbeddingsStatusLoaded) msg() {}

// EmbeddingsSetup is the last status read from the connected daemon, wherever the Pane asked for it: the Config Page's row and the
// Search by meaning card show it, and so may a place outside the Config Page. Read says an answer has come, which is when the row
// shows. It is dropped with the connection, as it describes that daemon.
type EmbeddingsSetup struct {
	Read   bool
	Status EmbeddingsStatus
	Err    error
	// Turning says a turn-on is out and has not answered: nothing sends another.
	Turning bool
	// Restarting says a daemon restart this Pane asked for is out, or answered and its status read has not answered yet: nothing
	// sends another. The first answer to that read ends it, whatever the answer says, unless the card's own restart request is
	// still out (restartOut): while it is, no read that answers ends the restart, whenever it was asked.
	Restarting bool
	// restartOut says the card's restart request has no answer yet, so its answer still arms restartAsked.
	restartOut bool
	// returning says a daemon restart was just answered: a read that fails while the daemon comes back is asked again.
	returning bool
	// restartAsked says kata answered 202 to the restart this Pane asked for and the status reads that follow have not ended, so a
	// restart that fails afterwards is this Pane's to report. A restart another client asked for is only shown on the row.
	restartAsked bool
	// reads numbers the asks, so an answer to an older one is dropped.
	reads Latest
}

// forDaemon is the setup of a new connection: nothing read, and the answers still out dropped.
func (s EmbeddingsSetup) forDaemon() EmbeddingsSetup {
	return EmbeddingsSetup{reads: s.reads.Discarded()}
}

// TurnOnOffered says kata would take a turn-on from this account now: it may change the setup, nothing is configured, and no job
// is downloading or waiting for a restart. A failed job is offered again.
func (s EmbeddingsStatus) TurnOnOffered() bool {
	return s.CanChange && s.Provider == EmbeddingsOff && (s.Job == nil || s.Job.State == EmbeddingsFailed)
}

// embeddingsRow is the Config Page's Search by meaning row. It reads the daemon the Pane is connected to, which the card names,
// and holds no path. enter opens the card; s turns it on where kata allows it.
func embeddingsRow(s EmbeddingsSetup) ConfigFile {
	row := ConfigFile{Key: ConfigEmbeddings, Title: "Search by meaning", Actions: []ConfigAction{ConfigOpen}}
	if s.Restarting {
		row.Summary = "restarting · the kata daemon is coming back"
		return row
	}
	switch {
	case s.Err != nil:
		row.Status, row.Err = ConfigBroken, s.Err.Error()
		row.Summary = "unavailable · kata cannot report it here: " + oneLine(s.Err.Error())
	default:
		row.Summary = s.Status.Words()
		switch {
		case s.Status.failed():
			row.Status = ConfigBroken
		case (s.Status.Provider != EmbeddingsOff || s.Status.usesHub()) && s.Status.Job == nil:
			row.Status = ConfigLoads
		}
		if s.Status.TurnOnOffered() {
			row.Actions = append(row.Actions, ConfigTurnOn)
		}
		if s.Status.RestartOffered() {
			row.Actions = append(row.Actions, ConfigRestart)
		}
	}
	return row
}

// askEmbeddings reads the status again, After a pause. The ask supersedes any read out.
func askEmbeddings(m *Model, after time.Duration) Cmd {
	return LoadEmbeddingsStatus{Workspace: m.Workspace, Request: m.Embeddings.reads.Ask(), After: after}
}

// remoteRestartWords is the instruction for a daemon on another machine, which the Pane cannot restart.
func (s EmbeddingsStatus) remoteRestartWords() string {
	if s.Host == "" {
		return "run `kata daemon restart` on that machine"
	}
	return "run `kata daemon restart` on " + s.Host
}

// withEmbeddingsRow words the Config row again from the status last read, when the rows are listed.
func (m Model) withEmbeddingsRow() Model {
	if len(m.ConfigPage.Files) > 0 {
		m.ConfigPage.setFiles(m.Embeddings, m.ConfigPage.Files)
	}
	return m
}

// embeddingsWatched says something is showing the status: the Config Page or the Search by meaning card, wherever it was opened.
// Only then is a busy status read again.
func (m Model) embeddingsWatched() bool { return m.OnConfig() || m.EmbeddingsCard.Open }

// withEmbeddingsRow puts row after the Docbank row (at the end when there is none), replacing the one already listed.
func withEmbeddingsRow(files []ConfigFile, row ConfigFile) []ConfigFile {
	out := make([]ConfigFile, 0, len(files)+1)
	for _, f := range files {
		if f.Key != ConfigEmbeddings {
			out = append(out, f)
		}
	}
	at := len(out)
	for i, f := range out {
		if f.Key == ConfigDocbank {
			at = i + 1
		}
	}
	return append(out[:at], append([]ConfigFile{row}, out[at:]...)...)
}

// embeddingsLoaded takes the status answer: an older one is dropped. A busy answer asks again after the poll pause while the Page
// or the card is shown.
func embeddingsLoaded(m Model, msg EmbeddingsStatusLoaded) (Model, []Cmd) {
	if !m.Embeddings.reads.IsCurrent(msg.Request) {
		return m, nil
	}
	return embeddingsRead(m, msg.Status, msg.Err)
}

// embeddingsRead keeps a status as the one last read and acts on it: the Config row and the card follow it, and a busy one is
// read again while something shows it. A failed read keeps the last good status and is read again while something shows it, when
// that status was busy or a daemon restart was just answered (the daemon is coming back); otherwise it is final, as an old daemon's
// 404 is.
func embeddingsRead(m Model, status EmbeddingsStatus, err error) (Model, []Cmd) {
	known := m.Embeddings.Read && m.Embeddings.Err == nil
	owed := known && m.Embeddings.Status.RestartOwed()
	afterRestart := m.Embeddings.returning
	retry := err != nil && (m.Embeddings.Status.Busy() || afterRestart)
	m.Embeddings.Read, m.Embeddings.Err = true, err
	if err == nil {
		m.Embeddings.Status, m.Embeddings.returning = status, false
	}
	// The first answer to the status read after a restart's 202 ends the Pane's own restart, which counted as out until now: an
	// error shows as the read's error, and a daemon that never comes back is not shown as restarting for good.
	if afterRestart && !m.Embeddings.restartOut {
		m.Embeddings.Restarting = false
	}
	m = m.withEmbeddingsRow().embeddingsCardRead()
	if !owed {
		m = m.askRestartOnArrival()
	}
	// A restart this Pane asked for has finished once kata no longer says it is restarting, or when the reads that follow its 202
	// end (a failure not read again, or nothing showing the status any more): another client's later failure is not this Pane's
	// to report. kata answered 202 and its helper failed afterwards when the job is back at the restart it owes, with the reason
	// on it.
	if err == nil && m.Embeddings.restartAsked && !status.RestartInProgress {
		m.Embeddings.restartAsked = false
		if status.RestartOwed() && status.Job.Error != "" {
			m = m.embeddingsRestartFailed(status.restartReason())
		}
	}
	if (err == nil && status.Busy() || retry) && m.embeddingsWatched() {
		cmd := askEmbeddings(&m, embeddingsPollEvery)
		return m, []Cmd{cmd}
	}
	m.Embeddings.restartAsked = false
	return m, nil
}
