package model

import (
	"fmt"
	"strconv"
	"strings"
)

// The Issue worktree on this host shows on the Agent card as a line of its own, whether or not an agent runs in it, and `Shift+W` on
// the card removes it after a question. The Pane reads its status when the card opens and after each start, stop and removal.

// The Agent card's removal of the Issue worktree: AgentCardWorktreeRemove opens the question, ModeAgentCardWorktreeRemove is the
// card asking it, AgentCardWorktreeRemoveConfirm removes the worktree and AgentCardWorktreeRemoveKeep goes back to the list.
const (
	AgentCardWorktreeRemove        Action = "agent-card-worktree-remove"
	ModeAgentCardWorktreeRemove    Mode   = "agent-card-worktree-remove"
	AgentCardWorktreeRemoveConfirm Action = "agent-card-worktree-remove-confirm"
	AgentCardWorktreeRemoveKeep    Action = "agent-card-worktree-remove-keep"
)

// Why the Agent card's removal of the Issue worktree is off.
const (
	NoWorktreeReason      = "This Issue has no worktree on this host."
	WorktreeRunningReason = "An agent is running in that worktree."
)

// IssueWorktree is the Issue worktree on this host as the backend reports it. Found is false for an Issue that has none.
type IssueWorktree struct {
	Found                           bool
	Backend, Path, Branch, Upstream string
	// Ahead is how many commits the branch has that its upstream lacks.
	Ahead       int
	Uncommitted bool
	// Merged says the branch is merged into its upstream.
	Merged bool
}

// ReadIssueWorktree asks for the Issue worktree on this host. Workspace and ProjectName resolve the Issue's checkout as a start does;
// WorkBranch is the Issue's `work.branch`, which finds the worktree. Request numbers the ask in the order the Pane made it.
type ReadIssueWorktree struct {
	Request                int64
	IssueUID               string
	ProjectName, Workspace string
	WorkBranch             string
}

func (ReadIssueWorktree) cmd() {}

// IssueWorktreeRead answers ReadIssueWorktree; a read that failed carries Err and reads as no worktree.
type IssueWorktreeRead struct {
	Request  int64
	IssueUID string
	Worktree IssueWorktree
	Err      error
}

func (IssueWorktreeRead) msg() {}

// RemoveIssueWorktree removes the Issue worktree WorkBranch names, never forcing.
type RemoveIssueWorktree struct {
	IssueUID, IssueRef     string
	ProjectName, Workspace string
	WorkBranch             string
}

func (RemoveIssueWorktree) cmd() {}

// IssueWorktreeRemoved answers RemoveIssueWorktree. BranchKept says the folder went and the branch stayed, being not merged.
type IssueWorktreeRemoved struct {
	IssueUID, IssueRef string
	Branch             string
	BranchKept         bool
	Err                error
}

func (IssueWorktreeRemoved) msg() {}

// issueWorktreeState is what the Pane knows of the Issue worktree of IssueUID. It outlives the card so that an answer to a read
// asked before the card closed is told from the current one.
type issueWorktreeState struct {
	reads    Latest
	IssueUID string
	Worktree IssueWorktree
	// opening is the Issue a `w` on a closed Issue waits to open the card for: the card opens when the answer finds a worktree.
	opening string
}

// IssueWorktreeText is the Agent card's worktree line: the branch, the backend, the commits ahead and the uncommitted changes, each
// part only when it applies.
func IssueWorktreeText(w IssueWorktree) string {
	parts := []string{"worktree " + w.Branch, w.Backend}
	if w.Ahead > 0 {
		parts = append(parts, strconv.Itoa(w.Ahead)+" ahead")
	}
	if w.Uncommitted {
		parts = append(parts, "uncommitted changes")
	}
	return strings.Join(slicesNonEmpty(parts), " · ")
}

func slicesNonEmpty(parts []string) []string {
	out := parts[:0:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// AgentCardWorktree is the Issue worktree the Agent card shows: the one last read for the card's Issue, when it exists.
func (m Model) AgentCardWorktree() (IssueWorktree, bool) {
	w := m.IssueWorktrees.Worktree
	if !m.AgentCard.Open || m.IssueWorktrees.IssueUID != m.AgentCard.IssueUID || !w.Found {
		return IssueWorktree{}, false
	}
	return w, true
}

// worktreeRefusal is why the Issue worktree cannot be removed now, or "" when it can.
func (m Model) worktreeRefusal() string {
	w, ok := m.AgentCardWorktree()
	if !ok {
		return NoWorktreeReason
	}
	for _, a := range m.AgentCardRows() {
		if a.Worktree == w.Path && a.State != AgentExited {
			return WorktreeRunningReason
		}
	}
	return ""
}

// issueWorkspace is the Binding's workspace for a command on issue: the Pane's own when the Issue is in its Project, else none.
func (m Model) issueWorkspace(issue Issue) string {
	if m.Bound && issue.ProjectID == m.Project.ID {
		return m.Workspace
	}
	return ""
}

// askIssueWorktree reads the Issue worktree of issue now, superseding any read out. branch is the Issue's work.branch when the Pane has
// news of a newer one than the Issue's metadata holds (a start just made it); "" takes the metadata's.
func askIssueWorktree(m Model, issue Issue, branch string) (Model, Cmd) {
	if branch == "" {
		branch, _ = issue.Metadata[WorkBranchKey].(string)
	}
	return m, ReadIssueWorktree{Request: m.IssueWorktrees.reads.Ask(), IssueUID: issue.UID, ProjectName: issue.ProjectName, Workspace: m.issueWorkspace(issue), WorkBranch: branch}
}

// askIssueWorktreeAfter reads the Issue worktree of the Issue with uid after a start, stop or removal, unless the card is open on
// another Issue, whose own read it would supersede.
func askIssueWorktreeAfter(m Model, uid, branch string) (Model, []Cmd) {
	issue := m.issueByUID(uid)
	if issue == nil || m.AgentCard.Open && m.AgentCard.IssueUID != uid {
		return m, nil
	}
	m, ask := askIssueWorktree(m, *issue, branch)
	return m, []Cmd{ask}
}

// issueWorktreeRead keeps the newest answer. The answer a `w` on a closed Issue waits for opens the card when it found a worktree, and
// refuses as a closed Issue always did when it found none.
func issueWorktreeRead(m Model, msg IssueWorktreeRead) (Model, []Cmd) {
	if !m.IssueWorktrees.reads.IsCurrent(msg.Request) {
		return m, nil
	}
	w := msg.Worktree
	if msg.Err != nil {
		w = IssueWorktree{}
	}
	m.IssueWorktrees.IssueUID, m.IssueWorktrees.Worktree = msg.IssueUID, w
	if m.IssueWorktrees.opening != msg.IssueUID {
		return m, nil
	}
	m.IssueWorktrees.opening = ""
	issue := m.issueByUID(msg.IssueUID)
	if issue == nil {
		return m, nil
	}
	if !w.Found {
		return refuseClosedAgentCard(m, *issue)
	}
	return showAgentCard(m, *issue, true)
}

// askStartedWorktree reads the Issue worktree after a start; the branch the start made is the one to look for, since the Issue's
// metadata may not hold it yet.
func askStartedWorktree(m Model, msg AgentStarted) (Model, []Cmd) {
	if msg.Err != nil {
		return m, nil
	}
	return askIssueWorktreeAfter(m, msg.Entry.IssueUID, msg.Entry.Branch)
}

// removeIssueWorktree opens `Shift+W`'s question when the Issue worktree can go.
func removeIssueWorktree(m Model) (Model, []Cmd) {
	if reason := m.AgentCardUnavailable(AgentCardWorktreeRemove); reason != "" {
		m.AgentCard = AgentCardState{}
		return m.fail(m.agentCardNotice(AgentCardWorktreeRemove, reason)), nil
	}
	m.AgentCard.RemovingWorktree = true
	return m, nil
}

// confirmWorktreeRemoval sends the removal the question asked about, and closes the card as Stop does.
func confirmWorktreeRemoval(m Model) (Model, []Cmd) {
	w, ok := m.AgentCardWorktree()
	issue := m.issueByUID(m.AgentCard.IssueUID)
	if !ok || issue == nil {
		return m, nil
	}
	m.AgentCard = AgentCardState{}
	m = m.say(Progress("Removing", "worktree "+w.Branch))
	return m, []Cmd{RemoveIssueWorktree{IssueUID: issue.UID, IssueRef: issue.QualifiedID, ProjectName: issue.ProjectName, Workspace: m.issueWorkspace(*issue), WorkBranch: w.Branch}}
}

func issueWorktreeRemoved(m Model, msg IssueWorktreeRemoved) (Model, []Cmd) {
	if msg.Err != nil {
		m = m.fail(Cannot("remove", "worktree "+msg.Branch, msg.Err))
	} else if msg.BranchKept {
		m = m.say(fmt.Sprintf("Removed worktree %s; branch %s kept: not merged.", msg.Branch, msg.Branch))
	} else {
		m = m.say(fmt.Sprintf("Removed worktree %s and its branch.", msg.Branch))
	}
	return askIssueWorktreeAfter(m, msg.IssueUID, msg.Branch)
}
