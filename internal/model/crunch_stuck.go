package model

import (
	"strconv"
	"strings"
	"time"
)

// An agent is stuck when two looks in a row found no new sign of work. The drive looks; `tern-kata crunch-lead activity`, which the
// omp extension sends while the agent does anything, is one of the signs beside commits, files and comments.

const (
	// CrunchLookEvery is how often the drive looks at the work on an Issue.
	CrunchLookEvery = 5 * time.Minute
	// CrunchLookGap is a pause between two looks that says the machine slept or nobody drove: the next look only takes a new mark.
	CrunchLookGap = 15 * time.Minute
	// CrunchActivityEvery is how often the record is written for one agent's activity.
	CrunchActivityEvery = time.Minute
	// crunchStill is how many looks in a row without progress make an agent stuck.
	crunchStill = 2
	// crunchRunningFresh is how long a report of a running tool call holds; the extension repeats it every minute.
	crunchRunningFresh = 3 * time.Minute
)

// LookDue reports whether the work on the Issue is to be looked at again.
func (t *CrunchIssue) LookDue(now time.Time) bool {
	return t.Progress == nil || t.Progress.LookedAt == nil || now.Sub(*t.Progress.LookedAt) >= CrunchLookEvery
}

// Look takes one look at the work: work stands for what the repository and the Issue show now.
func (t *CrunchIssue) Look(work string, now time.Time) {
	p := t.progress()
	mark := work
	if p.ActiveAt != nil {
		mark += " " + strconv.FormatInt(p.ActiveAt.Unix(), 10)
	}
	running := p.Running != nil && p.ActiveAt != nil && now.Sub(*p.ActiveAt) < crunchRunningFresh
	if p.LookedAt == nil || now.Sub(*p.LookedAt) > CrunchLookGap || mark != p.Mark || running {
		p.Still = 0
	} else {
		p.Still++
		if p.Still == crunchStill {
			p.StuckAt = &now
		}
	}
	p.Mark, p.LookedAt = mark, &now
}

// Active records that the Issue's agent did something; running, that a tool call of it has gone on for a while. It reports false,
// and changes nothing, when the last report was written less than CrunchActivityEvery ago.
func (t *CrunchIssue) Active(running bool, now time.Time) bool {
	if p := t.Progress; p != nil && p.ActiveAt != nil && now.Sub(*p.ActiveAt) < CrunchActivityEvery {
		return false
	}
	p := t.progress()
	p.ActiveAt, p.Still = &now, 0
	switch {
	case !running:
		p.Running = nil
	case p.Running == nil:
		p.Running = &now
	}
	return true
}

func (t *CrunchIssue) progress() *CrunchProgress {
	if t.Progress == nil {
		t.Progress = &CrunchProgress{}
	}
	return t.Progress
}

// ForgetLooks makes the next look take a new mark: after a pause, and for work that goes on with another agent.
func (t *CrunchIssue) ForgetLooks() {
	if p := t.Progress; p != nil {
		p.Mark, p.Still, p.LookedAt, p.Running, p.Report = "", 0, nil, nil, ""
	}
}

// CrunchWork is what goes on with the work on an Issue. The looks, `next`, the nudge and a stop all ask Work.
type CrunchWork int

const (
	// CrunchAtRest: no agent is to be at work on it, as it is not started, over, set aside, finished and waiting for `pr`, or
	// waiting for its merge.
	CrunchAtRest CrunchWork = iota
	CrunchWorked
	// CrunchReported: an agent's comment says that the lead has something to read, which it was not told of yet.
	CrunchReported
	// CrunchMended: the lead was told to put its pull request right.
	CrunchMended
	// CrunchStuck: two looks in a row found no progress.
	CrunchStuck
)

func (r *CrunchRun) Work(t *CrunchIssue) CrunchWork {
	switch {
	case t.Stage == CrunchClaiming:
		return CrunchWorked
	case t.Stage == CrunchWorking && !t.AwaitsPR(), r.Mending(t):
	default:
		return CrunchAtRest
	}
	p := t.Progress
	switch {
	case p != nil && p.Report != "" && p.Report != p.Told:
		return CrunchReported
	case p != nil && p.Still >= crunchStill:
		return CrunchStuck
	case t.Stage == CrunchMerging:
		return CrunchMended
	}
	return CrunchWorked
}

// AwaitsPR reports whether `finish` took the work and only the lead's `pr` is to come, through however long a gate that takes.
func (t *CrunchIssue) AwaitsPR() bool { return t.Stage == CrunchWorking && t.PRPending }

// Mending reports whether the lead was told to put this head of the pull request right, and no open question stops the work.
func (r *CrunchRun) Mending(t *CrunchIssue) bool {
	return t.Stage == CrunchMerging && t.Progress != nil && t.PR != nil && t.Progress.Mend != "" && t.Progress.Mend == t.PR.Head &&
		crunchMend(*t) != "" && r.OpenQuestion(*t) == nil
}

// Quiet reports whether nothing more is to be expected of the agent: a run whose lead is gone waits no longer.
func (r *CrunchRun) Quiet(t *CrunchIssue) bool {
	return r.Work(t) == CrunchAtRest || t.Progress != nil && t.Progress.Still >= crunchStill
}

// ReportTold records that the lead was told of the report, so that the looks count again: a report is no proof of a living agent.
func (t *CrunchIssue) ReportTold() {
	if p := t.Progress; p != nil && p.Report != "" && p.Told != p.Report {
		p.Told, p.Still = p.Report, 0
	}
}

// MendTold records that the lead led from leadBlock was told to put the pull request right, from when its agent is looked at.
func (t *CrunchIssue) MendTold(leadBlock string, now time.Time) {
	if t.Stage != CrunchMerging || t.PR == nil {
		return
	}
	p := t.progress()
	if p.Mend != t.PR.Head || p.MendLead != leadBlock {
		t.ForgetLooks()
		if p.Mend != t.PR.Head {
			p.MendAt = &now
		}
		p.Mend, p.MendLead = t.PR.Head, leadBlock
	}
}

// LeftBehind reports whether the agent at work on t was a subagent of an earlier lead, which stopped with it.
func (r *CrunchRun) LeftBehind(t *CrunchIssue) bool {
	if r.Flags.FullAgents {
		return false
	}
	lead := t.LeadBlock
	if t.Stage == CrunchMerging && t.Progress != nil {
		lead = t.Progress.MendLead
	}
	return lead != "" && lead != r.LeadBlock
}

// Recovered reports whether the one recovery of the Issue's agent was used.
func (t *CrunchIssue) Recovered() bool { return t.Progress != nil && t.Progress.Recovered }

// Recover uses up the one recovery of a stuck agent and starts the looks again.
func (r *CrunchRun) Recover(uid string) error {
	t, err := r.entry(uid, "recovered", CrunchWorking, CrunchMerging)
	if err != nil {
		return err
	}
	if t.Recovered() {
		return refused("%s had its one recovery already.", t.Ref)
	}
	t.ForgetLooks()
	t.progress().Recovered = true
	return nil
}

// AgentIssue is the Issue being worked or mended whose agent is named agent, nil for none. The lead names an agent after its Issue
// (`Crunch-<id>`); omp, and a second try, put a number after a name that is taken, and a subagent's own subagent is
// `<name>.<its name>`.
func (r *CrunchRun) AgentIssue(agent string) *CrunchIssue {
	if t := r.NamedIssue(agent); t != nil && (t.Stage == CrunchWorking || r.Mending(t)) {
		return t
	}
	return nil
}

// NamedIssue is AgentIssue at any stage.
func (r *CrunchRun) NamedIssue(agent string) *CrunchIssue {
	agent, _, _ = strings.Cut(agent, ".")
	for i := range r.Issues {
		t := &r.Issues[i]
		_, short, _ := strings.Cut(t.Ref, "#")
		name := "Crunch-" + short
		if len(agent) < len(name) || !strings.EqualFold(agent[:len(name)], name) {
			continue
		}
		if rest := agent[len(name):]; rest == "" || rest[0] == '-' && strings.Trim(rest, "-0123456789") == "" {
			return t
		}
	}
	return nil
}

// stuckIssues lists the Issues whose agent shows no progress. A paused run has none, and neither has a subagent's work that a
// lead that is gone started, which no agent does now.
func (r *CrunchRun) stuckIssues() []CrunchLeft {
	if r.State == CrunchPaused {
		return nil
	}
	var stuck []CrunchLeft
	for i := range r.Issues {
		t := &r.Issues[i]
		if r.Work(t) != CrunchStuck || r.LeftBehind(t) {
			continue
		}
		why := "no commit, file change, comment or activity in the last two checks"
		if t.Recovered() {
			why = "still no progress after its one recovery"
		}
		stuck = append(stuck, CrunchLeft{UID: t.UID, Ref: t.Ref, Why: why})
	}
	return stuck
}
