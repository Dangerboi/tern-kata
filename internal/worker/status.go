package worker

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// SupervisorTern is the Supervisor of a worker the plugin host half in Tern's session daemon started; the host half
// sets it in the worker's environment as TERN_KATA_SUPERVISOR.
const SupervisorTern = "tern"

type Status struct {
	Executor    string
	Actor       string
	Version     string
	Supervisor  string
	PID         int
	Started     time.Time
	Now         time.Time
	Projects    []ProjectStatus
	Runs        []RunStatus
	Quarantined []string
	// QuarantinedSlots are the quarantined runs that keep a slot, acknowledged ones included.
	QuarantinedSlots []QuarantinedSlot
	// QuarantinedGates are the quarantined runs that close their job's overlap gate.
	QuarantinedGates []string
	// Paused lists the adapter jobs this worker stopped admitting after repeated failed runs, until they are resumed.
	Paused []PausedJob
	// JournalError names the runs whose journals could not be read this time; the others are listed in Runs.
	JournalError string
	// Stopping is "idle" while the worker drains toward an exit, "now" once it was told to end at once; InFlight is the runs a drain waits for.
	Stopping string
	InFlight int
}

type ProjectStatus struct {
	Name      string
	Capacity  int
	InUse     int
	Admitting bool
	Why       string // set when it admits nothing
	// CronPaused is the Project's cron pause in kata in words, empty when it is not paused: the worker then starts nothing
	// in the Project until it is resumed (ADR-0023).
	CronPaused  string `json:",omitempty"`
	AdapterJobs int
	NativeJobs  int
	Following   bool
	// Scheduled counts adapter jobs with a schedule, Queued the occurrences waiting for a slot or an overlap gate, and
	// NextRun is the earliest next occurrence (zero when none).
	Scheduled int
	Queued    int
	NextRun   time.Time
	// Aside lists the jobs the worker sets aside with the reason of each; Warnings the per-run Issue jobs that create
	// many Issues a day. Both are as of the last definition refresh and stop no other job.
	Aside, Warnings []JobNote
	// Waiting lists the jobs whose queued occurrences wait for their Issue (someday or scheduled later), with the reason.
	Waiting []JobNote
	// Blocked lists the jobs whose conditions could not be checked, with the reason: their due occurrence waits and the
	// job does not start. Skipped lists each job's recent skips, one entry per job (ADR-0016).
	Blocked []JobNote
	Skipped []JobSkips
	// Spent lists the spend in each window of the jobs that have a spend limit; only what omp reported counts.
	Spent []JobSpend
	// ReportsPending counts the unsupported and dropped reports not yet in kata; ReportsRefused lists the ones kata
	// refused, which are not sent again (ADR-0020).
	ReportsPending int
	ReportsRefused []JobNote
}

type RunStatus struct {
	UID     string
	Project string
	Job     string
	Issue   string
	// IssueTitle is the Issue's title as the run found it when it started (the per-run Issue's, or the existing one's).
	IssueTitle string
	State      string // running, resuming, held: <reason>, succeeded, failed, cancelled, ...
	Pending    string // what is still unreported
	// Unrecorded is why the latest attempt's output was not recorded, empty when it was.
	Unrecorded string
	// Inspect names each report kata holds something newer than, so it was not sent: the run needs a person to look.
	Inspect []string
	// Attempt is the current attempt of the run's prompt step, 1 for a run never resumed.
	Attempt int
	// Held is true while the run waits for the user; Hold is its reason (a Hold* constant) and Detail what the
	// worker knew when it held. Resumable and Abandonable say which verbs would be accepted now, and ResumeRefusal
	// why a resume would not.
	Held   bool
	Hold   string
	Detail string
	// HoldLine is the hold as one sentence for people, as the Issue comment and inbox request word it.
	HoldLine      string
	Resumable     bool
	ResumeRefusal string
	Abandonable   bool
	// AbandonRefusal is why a held run would not be abandoned now.
	AbandonRefusal string
	StartedAt      time.Time
	EndedAt        time.Time

	// Terminal is the hc address of the terminal a running or held hc run's agent is in, empty for any other run:
	// `hc attach <address>` watches it. TerminalSession is the hc session it lives in.
	Terminal, TerminalSession string
	// TerminalBin is the configured hc program the attach command runs.
	TerminalBin string

	// Wake names the agent a running or held wake run delivered its prompt to, or is waiting to deliver it to; WakeNote is
	// a warning about it: the agent acts only on messages from its own actor, and this run's actor is another.
	Wake, WakeNote string
}

func (w *Worker) Status() Status {
	s := Status{Executor: w.opt.Config.Executor, Actor: cmp.Or(w.opt.Config.Actor, w.opt.Actor), Version: w.opt.Version, Supervisor: w.opt.Supervisor, PID: w.pid, Started: w.started, Now: w.clock.Now()}
	w.mu.Lock()
	s.Stopping, s.InFlight = w.stopping, w.inFlightLocked()
	for _, ps := range w.projects {
		p := ProjectStatus{Name: ps.cfg.Name, Capacity: ps.cfg.Capacity, InUse: len(ps.held) + ps.pending, Following: ps.streamOpen}
		if p.Why = w.admitsNothingLocked(ps); p.Why == "" {
			p.Admitting = true
		}
		p.CronPaused = w.projectPausedLocked(ps)
		p.Scheduled, p.Queued, p.NextRun = ps.scheduled, ps.queued, ps.nextRun
		for _, j := range ps.jobs {
			if j.Native() {
				p.NativeJobs++
			} else {
				p.AdapterJobs++
			}
		}
		p.Aside, p.Warnings, p.Waiting = slices.Clone(ps.aside), slices.Clone(ps.warnings), slices.Clone(ps.waiting)
		p.Blocked, p.Skipped, p.Spent = slices.Clone(ps.blockedJobs), slices.Clone(ps.skipped), slices.Clone(ps.spent)
		p.ReportsPending, p.ReportsRefused = ps.reportsPending, slices.Clone(ps.reportsRefused)
		s.Projects = append(s.Projects, p)
	}
	w.mu.Unlock()
	s.Paused = w.PausedJobs()
	journals, quarantined, scanErr := w.store.Scan()
	if scanErr != nil {
		s.JournalError = scanErr.Error()
	}
	s.Quarantined = append(quarantined, w.store.Quarantine()...)
	slices.Sort(s.Quarantined)
	s.Quarantined = slices.Compact(s.Quarantined)
	s.Quarantined = slices.DeleteFunc(s.Quarantined, func(uid string) bool { _, seen := w.store.Acknowledged(uid); return seen })
	s.QuarantinedSlots, s.QuarantinedGates = w.quarantinedSlots(), w.store.lostGates()
	slices.SortFunc(journals, func(a, b *Journal) int { return b.StartedAt.Compare(a.StartedAt) })
	settled := 0
	for _, j := range journals {
		if j.Executor != w.opt.Config.Executor {
			continue
		}
		if j.settled() && !j.held() && len(j.Inspections()) == 0 {
			if settled++; settled > 5 {
				continue
			}
		}
		s.Runs = append(s.Runs, w.runStatus(j))
	}
	return s
}

// runStatus is runStatus plus what depends on this worker: whether a resume or an abandon would be accepted.
func (w *Worker) runStatus(j *Journal) RunStatus {
	r := runStatus(j)
	if r.Terminal != "" {
		r.TerminalBin = w.opt.Config.HC.bin()
	}
	life := w.life(j)
	group := life.HCGroup // hc is asked once per run for this listing, not once per verb
	var proof GroupProof
	var asked bool
	life.HCGroup = func(rec *HCRecord) GroupProof {
		if !asked {
			proof, asked = group(rec), true
		}
		return proof
	}
	if j.held() {
		r.ResumeRefusal = life.mayResume(j)
		r.Resumable = r.ResumeRefusal == ""
	}
	blocked := life.mayAbandon(j) // a running run can be asked to stop
	r.Abandonable = blocked == ""
	if j.held() {
		r.AbandonRefusal = blocked
	}
	return r
}

func runStatus(j *Journal) RunStatus {
	r := RunStatus{UID: j.RunUID, Project: j.ProjectName, Job: j.JobName, Attempt: j.attempt(), StartedAt: j.StartedAt}
	if j.Issue != nil {
		r.Issue, r.IssueTitle = j.Issue.Ref, j.Issue.Title
	}
	r.State = j.stateName()
	if j.held() {
		r.Held, r.Hold, r.Detail, r.HoldLine = true, j.Outcome.Hold, j.Outcome.holdDetail(), j.Outcome.holdLine()
	}
	if j.Outcome != nil {
		r.EndedAt = j.Outcome.At
	}
	var pending []string
	for _, it := range j.Intents {
		if !it.Done {
			pending = append(pending, string(it.Kind))
		}
	}
	if j.IntentsPartial { // the Issue read that decides the comment and label failed: both are still owed
		pending = append(pending, string(IntentComment), string(IntentLabel))
	}
	r.Pending = strings.Join(pending, ", ")
	r.Inspect = j.Inspections()
	r.Unrecorded = j.outputLoss()
	if h := j.HC; h != nil && h.Address != "" && (j.held() || j.Outcome == nil) {
		r.Terminal, r.TerminalSession = h.Address, h.Session
	}
	if j.PersistentAgent != "" && (j.held() || j.Outcome == nil) {
		r.Wake = fmt.Sprintf("waiting to wake agent %q", j.PersistentAgent)
		if rec := j.Wake; rec != nil {
			r.Wake = "woke " + rec.words()
			if rec.State == wakeSending && !j.held() {
				r.Wake = "sending the prompt to " + rec.words()
			}
			if rec.AgentActor != "" && rec.AgentActor != j.Actor && !slices.Contains(rec.AgentFrom, j.Actor) {
				r.WakeNote = fmt.Sprintf("the agent acts only on messages from its own actor %s, or from the actors in its message_from when kata's identity mode is on; this run's actor is %s, so it may ignore the wake", rec.AgentActor, j.Actor)
			}
		}
	}
	return r
}

func (s Status) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Worker %q running as %s (process %d, up %s", s.Executor, s.Actor, s.PID, s.Now.Sub(s.Started).Round(time.Second))
	if s.Version != "" {
		fmt.Fprintf(&b, ", tern-kata %s", s.Version)
	}
	b.WriteString(")\n")
	b.WriteString(s.supervision())
	switch s.Stopping {
	case StopIdle:
		fmt.Fprintf(&b, "Stopping: it admits nothing new and exits once its runs in flight have finished, waiting for %d %s. `tern-kata worker stop --now` ends it at once.\n", s.InFlight, plural(s.InFlight, "run", "runs"))
	case StopNow:
		b.WriteString("Stopping now: it is ending its runs in flight, which are held interrupted and resumable.\n")
	}
	if len(s.Projects) == 0 {
		b.WriteString("It serves no Projects: list them under [[projects]] in worker.toml.\n")
	}
	for _, p := range s.Projects {
		if p.Admitting {
			follow := "events not followed yet"
			if p.Following {
				follow = "following events"
			}
			fmt.Fprintf(&b, "Project %s: admitting, %d of %d slots in use, %d adapter %s", p.Name, p.InUse, p.Capacity, p.AdapterJobs, plural(p.AdapterJobs, "job", "jobs"))
			if p.NativeJobs > 0 {
				fmt.Fprintf(&b, " (%d native, left to kata)", p.NativeJobs)
			}
			fmt.Fprintf(&b, ", %s\n", follow)
			if p.Scheduled > 0 {
				fmt.Fprintf(&b, "  %d scheduled %s", p.Scheduled, plural(p.Scheduled, "job", "jobs"))
				if !p.NextRun.IsZero() {
					fmt.Fprintf(&b, ", next run %s", p.NextRun.Local().Format("2006-01-02 15:04"))
				}
				if p.Queued > 0 {
					fmt.Fprintf(&b, ", %d queued", p.Queued)
				}
				b.WriteString("\n")
			}
		} else {
			fmt.Fprintf(&b, "Project %s: admits nothing: %s\n", p.Name, p.Why)
		}
		if p.CronPaused != "" {
			fmt.Fprintf(&b, "Project %s: %s\n", p.Name, p.CronPaused)
		}
		for _, n := range p.Aside {
			fmt.Fprintf(&b, "  Job %q is set aside: %s\n", n.Name, n.Text)
		}
		for _, n := range p.Waiting {
			fmt.Fprintf(&b, "  Job %q is waiting: %s\n", n.Name, n.Text)
		}
		for _, n := range p.Blocked {
			fmt.Fprintf(&b, "  Job %q is blocked: %s\n", n.Name, n.Text)
		}
		for _, k := range p.Skipped {
			fmt.Fprintf(&b, "  Job %q skipped %d %s, latest %s (%s): %s\n", k.Name, k.Count, plural(k.Count, "occurrence", "occurrences"), k.LatestOccurrence.Local().Format("2006-01-02 15:04"), k.LatestCondition, k.LatestReason)
		}
		for _, k := range p.Spent {
			for _, w := range k.Windows {
				fmt.Fprintf(&b, "  Job %q spent %s of %s this %s (since %s)", k.Name, formatDollars(w.Spent), formatDollars(w.Limit), w.Per, w.Since.Format("2006-01-02 15:04 MST"))
				if note := partialNote(w.Unreported); note != "" {
					fmt.Fprintf(&b, ", %s", note)
				}
				b.WriteString("\n")
			}
		}
		for _, n := range p.Warnings {
			fmt.Fprintf(&b, "  Job %q %s\n", n.Name, n.Text)
		}
		if p.ReportsPending > 0 {
			fmt.Fprintf(&b, "  %d %s of jobs set aside or occurrences dropped not yet in kata\n", p.ReportsPending, plural(p.ReportsPending, "report", "reports"))
		}
		for _, n := range p.ReportsRefused {
			if n.Name == "" { // a report file that cannot be read names no job
				fmt.Fprintf(&b, "  %s\n", n.Text)
				continue
			}
			fmt.Fprintf(&b, "  Job %q: %s\n", n.Name, n.Text)
		}
	}
	for _, p := range s.Paused {
		fmt.Fprintf(&b, "Job %q of Project %s is %s\n", p.Name, p.Project, p.Reason())
	}
	if len(s.Runs) == 0 {
		b.WriteString("No runs on this machine yet.\n")
	}
	for _, r := range s.Runs {
		fmt.Fprintf(&b, "Run %s  %s  %q  %s", r.UID, r.Project, r.Job, r.State)
		if r.Issue != "" {
			fmt.Fprintf(&b, "  %s", r.Issue)
		}
		if r.Pending != "" {
			fmt.Fprintf(&b, "  (not yet reported: %s)", r.Pending)
		}
		if r.Unrecorded != "" {
			fmt.Fprintf(&b, "  (%s)", outputNote(r.Unrecorded))
		}
		for _, why := range r.Inspect {
			b.WriteString("\n    needs inspection: " + why)
		}
		b.WriteString("\n")
		if r.Terminal != "" {
			fmt.Fprintf(&b, "    terminal: %s  (%s)\n", r.Terminal, hcAttachCommand(r.TerminalBin, r.TerminalSession, r.Terminal))
		}
		if r.Wake != "" {
			fmt.Fprintf(&b, "    %s\n", r.Wake)
		}
		if r.WakeNote != "" {
			fmt.Fprintf(&b, "    warning: %s\n", r.WakeNote)
		}
		if r.Held {
			fmt.Fprintf(&b, "    %s\n", r.Detail)
			var blocked string
			if !r.Abandonable {
				blocked = cmp.Or(r.AbandonRefusal, r.ResumeRefusal) // a worker not yet restarted sends no AbandonRefusal
			}
			b.WriteString("    " + holdAdvice(r.UID, r.ResumeRefusal, blocked) + "\n")
		}
	}
	if s.JournalError != "" {
		fmt.Fprintf(&b, "Some runs are not listed: their journals could not be read (%s). Fix the permissions of the named run folder, or move it out of the runs folder if the run is gone; the worker recovers on its next pass. `tern-kata worker doctor` names each one.\n", s.JournalError)
	}
	for _, q := range s.Quarantined {
		fmt.Fprintf(&b, "Quarantined run %s: its journal could not be read; run `tern-kata worker doctor`.\n", q)
		if slices.Contains(s.QuarantinedGates, q) {
			fmt.Fprintf(&b, "  Its job, if it forbids overlap, does not run again until you abandon this run: tern-kata worker abandon %s\n", q)
		}
	}
	for _, q := range s.QuarantinedSlots {
		keeps := "its slot"
		if slices.Contains(s.QuarantinedGates, q.UID) && !slices.Contains(s.Quarantined, q.UID) { // abandoned
			keeps = "its slot and its job's overlap gate"
		}
		fmt.Fprintf(&b, "Quarantined run %s keeps %s until %s.\n", q.UID, keeps, q.Until)
	}
	return b.String()
}

func (s Status) supervision() string {
	switch s.Supervisor {
	case "":
		return "Not supervised: it was started by hand, so nothing starts it again when it exits.\n"
	case SupervisorTern:
		return "Supervised by Tern's session daemon (the tern-kata plugin's host half): it starts the worker again when it exits, waiting longer after each quick crash. To turn that off, create " + SupervisionOffWords + ".\n"
	}
	return fmt.Sprintf("Supervised by %s.\n", s.Supervisor)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
