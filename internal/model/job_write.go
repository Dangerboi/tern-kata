package model

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/oklog/ulid/v2"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

// The writes of a Cron job: the Job card's save, and the keys on the Jobs Page that pause, resume, archive and restore. Each is
// a Guarded write on the job's definition_event_uid, which every write to the job changes.

type JobOp string

const (
	JobCreated  JobOp = "created"
	JobReplaced JobOp = "replaced"
	JobArchived JobOp = "archived"
	JobRestored JobOp = "restored"
)

// SaveJobCmd creates or replaces one Cron job. An empty ExpectedEventUID is a create at UID, which the card minted so a resend
// of a create that landed is no second job; otherwise it is a replace that writes nothing unless the job still has that
// definition_event_uid.
type SaveJobCmd struct {
	// Connection is the daemon connection the write was asked on; the Gateway does not send it once another daemon is installed.
	Connection       int
	Workspace        string
	ProjectID        int64
	Actor            string
	UID              string
	ExpectedEventUID string
	Name             string
	Definition       cronjob.Definition
	// ParentRef names the Issue a new native job hangs from, by short id or uid; the Daemon gateway resolves it to the full uid
	// that Definition.Issue.ParentUID takes. Empty on a replace, which keeps the parent.
	ParentRef string
	// IssueRef names the Issue an Issue-date trigger or an existing-Issue policy points at; the Daemon gateway resolves it to the
	// uid that Definition.Trigger.IssueUID and Definition.Issue.UID take (kata makes them one Issue for a job that executes).
	// ReportRef names the Issue a notify job's existing-Issue policy has when its Issue-date trigger fires on another Issue's date.
	IssueRef, ReportRef string
}

func (SaveJobCmd) cmd() {}

// jobValidateFloor is the first kata daemon that checks a job definition without writing it.
const jobValidateFloor = "v0.25.0"

// ValidateJob asks kata to check the definition the Job card is about to save. The refs name the Issues the definition points at,
// which the gateway resolves as a save does.
type ValidateJob struct {
	Workspace        string
	ProjectID        int64
	Name, UID        string
	ExpectedEventUID string
	Definition       cronjob.Definition
	ParentRef        string
	IssueRef         string
	ReportRef        string
}

func (ValidateJob) cmd() {}

// JobValidated answers ValidateJob. Errors are kata's refusals as "<stage>: <message>"; Warnings are its notes on a definition it
// accepts, and Collisions how many other job runs fall at the same time in the next 7 days. Err is a failed ask.
type JobValidated struct {
	UID        string
	Valid      bool
	Errors     []string
	Warnings   []string
	Collisions int
	// CollisionsAtLeast says kata cut its collision list short, so Collisions is a lower bound.
	CollisionsAtLeast bool
	// Conflict says kata's only complaint is a revision conflict (the job changed under the card, or a create already landed); the
	// save goes on and answers it.
	Conflict bool
	Err      error
}

func (JobValidated) msg() {}

type ArchiveJobCmd struct {
	// Connection is the daemon connection the write was asked on; the Gateway does not send it once another daemon is installed.
	Connection       int
	Workspace        string
	ProjectID        int64
	Actor            string
	UID              string
	ExpectedEventUID string
}

func (ArchiveJobCmd) cmd() {}

type RestoreJobCmd struct {
	// Connection is the daemon connection the write was asked on; the Gateway does not send it once another daemon is installed.
	Connection       int
	Workspace        string
	ProjectID        int64
	Actor            string
	UID              string
	ExpectedEventUID string
}

func (RestoreJobCmd) cmd() {}

// JobWritten answers a job write. Job is the job as it stands after the write. Changed is the current job when the guard had
// moved: nothing was written and Err is nil. Op is what the write did.
type JobWritten struct {
	// Name is the job's name as the write knew it, for saying which job a refused write was for.
	Name      string
	ProjectID int64
	UID       string
	Op        JobOp
	Job       *CronJob
	Changed   *CronJob
	Err       error
	// Connection is the connection the write was asked on; an answer from an older one is dropped. NotSent says the Gateway never
	// sent it because the Pane had switched daemons since.
	Connection int
	NotSent    bool
}

func (JobWritten) msg() {}

// jobUID is a new job's uid, minted when its card opens so every send of the card's create is the same create. It is a ULID in
// kata's strict reading: 26 characters of Crockford base32 whose first stays within 7, here from a hash of the run's nonce and
// a counter.
func (m Model) jobUID() (Model, string) {
	m.keys++
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s-job-%d", m.nonce, m.keys)))
	var id ulid.ULID
	copy(id[:], sum[:16])
	return m, id.String()
}

// writableJob is the selected job when a key may write to it: the Jobs Page shows it, the daemon is connected, no other write
// of the Jobs Page is in flight, and the Project is not archived. Otherwise it says why in the Notice, or says nothing when
// there is nothing to say.
func writableJob(m Model) (Model, CronJob, bool) {
	job := m.SelectedJob()
	switch {
	case !m.OnJobs() || job == nil:
	case m.Stale:
		m = m.fail(Cannot("change", "the job", ErrDisconnected))
	case m.Jobs.Writing != "":
	case m.Jobs.ProjectArchived:
		m = m.fail(Refused("change", "the job", "this Project is archived"))
	default:
		return m, *job, true
	}
	return m, CronJob{}, false
}

func refuse(m Model, why string) (Model, []Cmd) {
	return m.fail(why), nil
}

// toggleJob is `p`: pause a job that runs, resume one that does not.
func toggleJob(m Model) (Model, []Cmd) {
	m, job, ok := writableJob(m)
	if !ok {
		return m, nil
	}
	switch {
	case job.Archived():
		verb := "pause"
		if !job.Definition.Enabled {
			verb = "resume"
		}
		return refuse(m, Refused(verb, "the job", "it is archived; restore it first"))
	case job.Definition.Enabled:
		return writeJobEnabled(m, job, false)
	}
	return resumeJob(m, job)
}

// writeJobEnabled writes the job enabled or disabled, guarded. A resume goes through resumeJob, which asks about a Backfill first.
func writeJobEnabled(m Model, job CronJob, enabled bool) (Model, []Cmd) {
	def := job.Definition
	def.Enabled = enabled
	m.Jobs.Writing = job.UID
	return m, []Cmd{SaveJobCmd{Connection: m.Connection, Workspace: m.Workspace, ProjectID: m.Jobs.ProjectID, Actor: m.Actor, UID: job.UID,
		ExpectedEventUID: job.DefinitionEventUID, Name: job.Name, Definition: def}}
}

// archiveJob is `x` on the Jobs Page: it archives a live job and restores an archived one, which the list shows only when asked.
func archiveJob(m Model) (Model, []Cmd) {
	m, job, ok := writableJob(m)
	if !ok {
		return m, nil
	}
	if job.Archived() {
		return restoreJob(m, job)
	}
	m.Jobs.Writing = job.UID
	return m, []Cmd{ArchiveJobCmd{Connection: m.Connection, Workspace: m.Workspace, ProjectID: m.Jobs.ProjectID, Actor: m.Actor, UID: job.UID, ExpectedEventUID: job.DefinitionEventUID}}
}

// putJob puts job into the Jobs Page's list in kata's order, name then uid, in place of the one it replaces.
func (m Model) putJob(projectID int64, job CronJob) Model {
	if projectID != m.Jobs.ProjectID {
		return m
	}
	held := slices.IndexFunc(m.Jobs.Jobs, func(j CronJob) bool { return j.UID == job.UID })
	if held >= 0 && m.Jobs.Jobs[held].DefinitionEventUID == job.DefinitionEventUID {
		// The page already holds this definition: a write kata refused answers with it, or the stream's reload landed first.
		// The delivery view is kept when the answer has none, and the explanation of why the job does or does not dispatch, which
		// describes this definition, stays shown; neither is cut or asked again.
		if job.Delivery == nil {
			job.Delivery = m.Jobs.Jobs[held].Delivery
		}
	} else {
		if held >= 0 && job.Delivery == nil {
			// Kata's write answers carry no delivery view. What a write cannot change stays: the authority, the last child and a
			// parent kata does not have. Everything else may have changed (the state, next due, pending count and error), and
			// where delivery has got moves with the sweeps, not the write: the answer's parent has the progress as it is now.
			if old := m.Jobs.Jobs[held].Delivery; old != nil {
				job.Delivery = &cronjob.Delivery{Authority: old.Authority, LastChild: old.LastChild}
				if old.Reason == deliveryParentMissing {
					job.Delivery.Reason = old.Reason
				}
			}
		}
		// The definition moved, so the explanation of why it does or does not dispatch describes the old one: an answer on its way
		// is dropped and the held one is cleared. The write asks nothing: dispatchFor stays set, so the next read of the jobs
		// asks once, stamped with the uid that read holds, and the stamp hides any answer for another definition. Another job's explanation, and the ask for it, are not touched.
		if m.Jobs.dispatchFor == job.UID {
			m.Jobs.dispatchReads = m.Jobs.dispatchReads.Discarded()
		}
		// The stamp already hides the old answer; clearing it frees the stale answer at once.
		if m.Jobs.Dispatch != nil && m.Jobs.Dispatch.JobUID == job.UID {
			m.Jobs.Dispatch = nil
		}
	}
	jobs := slices.DeleteFunc(slices.Clone(m.Jobs.Jobs), func(j CronJob) bool { return j.UID == job.UID })
	jobs = append(jobs, job)
	slices.SortFunc(jobs, func(a, b CronJob) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.UID, b.UID)
	})
	m.Jobs.Jobs = jobs
	return m.withRates().settleJobSelection()
}

// jobValidated applies kata's check of the card's definition: a refusal stays in the card and writes nothing; a definition kata
// accepts goes on to be saved, and the notes kata made on it join the notice of the save.
func jobValidated(m Model, msg JobValidated) (Model, []Cmd) {
	f := &m.JobForm
	if !f.Open || !f.Saving || f.UID != msg.UID || f.validating == nil {
		return m, nil
	}
	f.Saving = false
	save := *f.validating
	f.validating = nil
	switch {
	case msg.Err != nil:
		f.Err = msg.Err
	case (!msg.Valid && !msg.Conflict) || len(msg.Errors) > 0:
		first := "kata refused the definition."
		if len(msg.Errors) > 0 {
			first = msg.Errors[0]
		}
		f.Err = errors.New(first)
	default:
		f.notes = ""
		if len(msg.Warnings) > 0 {
			f.notes += " kata notes: " + strings.Join(msg.Warnings, "; ") + "."
		}
		if msg.Collisions > 0 {
			more := ""
			if msg.CollisionsAtLeast {
				more = "at least "
			}
			f.notes += fmt.Sprintf(" It collides with %s%s in the next 7 days.", more, Count(msg.Collisions, "other job run", "other job runs"))
		}
		return sendJobCard(m, save)
	}
	return m, nil
}

// jobWritten applies the answer to a job write: to the Job card when it is the write the card is waiting on, else to the
// Jobs Page's list and its Notice.
func jobWritten(m Model, msg JobWritten) Model {
	fromCard := m.JobForm.Open && m.JobForm.Saving && m.JobForm.UID == msg.UID
	if fromCard {
		m.JobForm.Saving = false
	} else if m.Jobs.Writing == msg.UID {
		m.Jobs.Writing = ""
	}
	switch {
	case msg.Err != nil && fromCard:
		m.JobForm.Err = msg.Err
	case msg.Err != nil:
		m = m.fail(Cannot("change", "the job", msg.Err))
	case msg.Changed != nil:
		m = m.putJob(msg.ProjectID, *msg.Changed)
		if fromCard {
			newer := *msg.Changed
			m.JobForm.Conflict = &newer
			return m
		}
		m = m.fail(fmt.Sprintf("Cannot save %q: it changed since you opened it.", msg.Changed.Name))
	case msg.Job != nil:
		m = m.putJob(msg.ProjectID, *msg.Job)
		if fromCard {
			m.JobForm.Open = false
		}
		if msg.ProjectID == m.Jobs.ProjectID && (msg.Op == JobCreated) && m.OnJobs() {
			m.Jobs.Selected = msg.Job.UID
			m = m.settleJobSelection()
		}
		m = m.say(jobWrittenNotice(m, msg, fromCard))
	}
	return m
}

// heldJob is the job as putJob put it: with the delivery a write carries over, which a notice needs to word a hub binding
// that is disabled or a parent kata does not have. The job as the answer has it when the Page holds no other.
func (m Model) heldJob(projectID int64, job CronJob) CronJob {
	if projectID != m.Jobs.ProjectID {
		return job
	}
	if i := slices.IndexFunc(m.Jobs.Jobs, func(j CronJob) bool { return j.UID == job.UID }); i >= 0 {
		return m.Jobs.Jobs[i]
	}
	return job
}

// jobState is the state the job reads in a notice and in the Job card.
func jobState(m Model, job CronJob) string {
	state, _ := m.stateWords(job)
	return state
}

// jobWrittenNotice words what a landed write did.
func jobWrittenNotice(m Model, msg JobWritten, fromCard bool) string {
	notice := jobWrittenWords(m, msg, fromCard)
	if fromCard {
		notice += m.JobForm.notes
	}
	return notice
}

func jobWrittenWords(m Model, msg JobWritten, fromCard bool) string {
	job := m.heldJob(msg.ProjectID, *msg.Job)
	switch {
	case msg.Op == JobCreated:
		return fmt.Sprintf("Created job %q.", job.Name)
	case msg.Op == JobArchived:
		return fmt.Sprintf("Archived job %q.", job.Name)
	case msg.Op == JobRestored:
		return fmt.Sprintf("Restored job %q.", job.Name)
	case fromCard:
		return fmt.Sprintf("Saved job %q: %s.", job.Name, jobState(m, job))
	case !job.Definition.Enabled:
		return fmt.Sprintf("Paused job %q.", job.Name)
	}
	return fmt.Sprintf("Resumed job %q: %s.", job.Name, jobState(m, job))
}
