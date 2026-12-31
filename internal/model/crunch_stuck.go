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
		p.Mark, p.Still, p.LookedAt, p.Running, p.Reported = "", 0, nil, nil, false
	}
}

// Stuck reports whether the last looks found no progress. An agent that has reported is not stuck: it is done, or waits for the
// lead or the person.
func (t *CrunchIssue) Stuck() bool { return t.Quiet() && !t.Progress.Reported }

// Quiet reports whether the agent has reported, or the last looks found no progress: a run whose lead is gone waits no longer.
func (t *CrunchIssue) Quiet() bool {
	return t.Progress != nil && (t.Progress.Reported || t.Progress.Still >= crunchStill)
}

// Recovered reports whether the one recovery of the Issue's agent was used.
func (t *CrunchIssue) Recovered() bool { return t.Progress != nil && t.Progress.Recovered }

// Recover uses up the one recovery of a stuck agent and starts the looks again.
func (r *CrunchRun) Recover(uid string) error {
	t, err := r.entry(uid, "recovered", CrunchWorking)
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

// AgentIssue is the Issue being worked whose agent is named agent, nil for none. The lead names an agent after its Issue
// (`Crunch-<id>`); omp, and a second try, put a number after a name that is taken, and a subagent's own subagent is
// `<name>.<its name>`.
func (r *CrunchRun) AgentIssue(agent string) *CrunchIssue {
	if t := r.NamedIssue(agent); t != nil && t.Stage == CrunchWorking {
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
		if t.Stage != CrunchWorking || !r.Flags.FullAgents && t.LeadBlock != "" && t.LeadBlock != r.LeadBlock || !t.Stuck() {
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
