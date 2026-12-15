package model

import (
	"fmt"
	"regexp"
	"slices"
)

// IssueUIDPattern is the shape of a kata Issue UID; any other ref is a short id, optionally behind "<project>#".
var IssueUIDPattern = regexp.MustCompile(`(?i)^[0-9A-HJKMNP-TV-Z]{26}$`)

// IsIssueUID says ref has the shape of an Issue's uid.
func IsIssueUID(ref string) bool { return IssueUIDPattern.MatchString(ref) }

// LoadAgentTarget reads the Issue Ref names, as `kata show` takes it (a short id in the workspace's Binding, <project>#<short id>
// or a ULID), with what a command on an agent needs of it: the Issue as the Agent card holds it, and this host's id, which the
// branches of agents on other hosts are told from. Every command-line verb that acts on an Issue's agents starts here.
type LoadAgentTarget struct{ Workspace, Ref string }

func (LoadAgentTarget) cmd() {}

// AgentTarget answers LoadAgentTarget. Issue carries the fields the card's refusals and the start read: UID, QualifiedID, Title,
// Status, Labels, Metadata, ProjectID, ProjectName.
type AgentTarget struct {
	Ref    string
	Issue  Issue
	HostID string
	Err    error
	// NotFound marks Err as the daemon's answer that Ref names no Issue (kata's 404 or 400, an unknown Project, a bare ref in an
	// unbound folder), as against a read that failed: the daemon is up, and a verb refuses instead of matching by names.
	NotFound bool
	// Unreachable marks Err as the connection's failure: no daemon answered (none running, connection refused, the connect gave up),
	// as against a daemon that answered with a refusal. A verb then names the Issue by the folder's Binding alone.
	Unreachable bool
	// DaemonUID is the instance uid of the daemon that answered the read, taken on the connection the read was made on: "" when
	// none answered (Unreachable) or the daemon did not say. A verb that reads a short id learns from it which daemon it reached.
	DaemonUID string
}

func (AgentTarget) msg() {}

// StartRefusal is why an agent cannot start on issue, "" when it can: the Agent card's start buttons and `tern-kata start` both ask
// it. A nil issue is one the caller has not loaded.
func StartRefusal(issue *Issue, action Action) string {
	if issue == nil {
		return IssueNotLoadedReason
	}
	return IssueRefusal(*issue, action)
}

// TeamStartRefusal is why a team cannot start on issue, "" when the data allows it: the closed-Issue rule, a team already on it (a
// stopping one counts until its record goes) and no open child. openChildren counts the Issue's open children the caller can see.
// Only the gateway can tell the rest: the agent command and name, and whether an open child is in the Issue's own Project.
func TeamStartRefusal(issue Issue, teams []Team, openChildren int) string {
	if reason := IssueRefusal(issue, AgentCardTeam); reason != "" {
		return reason
	}
	if _, on := teamIn(teams, issue.UID); on {
		return TeamExistsReason
	}
	if openChildren == 0 {
		return TeamNoChildReason
	}
	return ""
}

// TeamPauseRefusal is why the team on uid cannot be paused or resumed, "" when it can.
func TeamPauseRefusal(teams []Team, uid string) string {
	t, on := teamIn(teams, uid)
	switch {
	case !on:
		return TeamNoneReason
	case t.State == TeamStopping:
		return TeamStoppingReason
	case t.State == TeamEnding:
		return TeamEndingReason
	}
	return ""
}

func teamIn(teams []Team, uid string) (Team, bool) {
	for _, t := range teams {
		if t.ParentUID == uid {
			return t, true
		}
	}
	return Team{}, false
}

// WorktreeRemoveRefusal is why the Issue worktree w cannot be removed now, "" when it can. w is the Issue's worktree as last read
// (the zero value when none was read); agents are the Issue's agents on this host, the ones that still run in w refuse.
func WorktreeRemoveRefusal(issueLoaded bool, w IssueWorktree, agents []IssueAgent) string {
	switch {
	case !issueLoaded:
		return IssueNotLoadedReason
	case w.Busy:
		return WorktreeBusyReason
	case !w.Found:
		return NoWorktreeReason
	}
	if slices.ContainsFunc(agents, func(a IssueAgent) bool { return a.Worktree == w.Path && a.State != AgentExited }) {
		return WorktreeRunningReason
	}
	return ""
}

// AgentStartAsk is who asks an agent start and where it goes: what the Pane knows of itself and a command line knows of its
// caller. HostID is this host's id (AgentTarget.HostID, Model.HostID).
type AgentStartAsk struct {
	Connection int
	Placement  AgentPlacement
	Worktree   bool
	// Workspace is the Pane's workspace when the Issue is in its Project, "" otherwise; "" makes the gateway take agent.toml's or
	// worker.toml's checkout.
	Workspace string
	// PaneBlock is the block the agent starts beside, "" for one no block starts.
	PaneBlock string
	Actor     string
	HostID    string
}

// NewStartAgent is the StartAgent for an agent on issue as the Agent card and `tern-kata start` send it: the Issue's work.branch and
// the branches of other hosts' agents on it as the Issue's metadata holds them.
func NewStartAgent(issue Issue, ask AgentStartAsk) StartAgent {
	cmd := StartAgent{Connection: ask.Connection, Placement: ask.Placement, IssueUID: issue.UID, IssueRef: issue.QualifiedID, IssueTitle: issue.Title,
		ProjectID: issue.ProjectID, ProjectName: issue.ProjectName, Workspace: ask.Workspace, PaneBlock: ask.PaneBlock, Actor: ask.Actor, Worktree: ask.Worktree}
	cmd.WorkBranch, _ = issue.Metadata[WorkBranchKey].(string)
	cmd.RemoteBranches = RemoteBranchesOn(issue.Metadata, ask.HostID)
	return cmd
}

// Sentence is what an agent start says when it succeeded, as the Agent card's Notice and `tern-kata start` print it: ref is how the
// Issue is named (the card drops its own Project's name), and the gateway's note follows as a sentence.
func (msg AgentStarted) Sentence(ref string) string {
	_, where := msg.Placement.words()
	text := fmt.Sprintf("Started an agent on %s in %s", ref, where)
	if msg.Entry.Branch != "" {
		text += ", in worktree " + msg.Entry.Branch
	}
	text += "."
	if msg.Note != "" {
		return text + " " + noteSentence(msg.Note)
	}
	return text
}
