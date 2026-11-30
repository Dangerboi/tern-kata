package model

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/worktree"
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
	WorktreeBusyReason    = "The worktree is busy: another start or removal is using it. Try again."
	IssueNotLoadedReason  = "That Issue is not loaded."
)

// IssueWorktree is the Issue worktree on this host as the backend reports it. Found is false for an Issue that has none.
type IssueWorktree struct {
	Found                           bool
	Backend                         worktree.Kind
	Path, Branch, Upstream          string
	// Ahead is how many commits the branch has that its upstream lacks.
	Ahead       int
	Uncommitted bool
	// Merged says the branch is merged into its upstream.
	Merged bool
	// State is "rebasing" while a rebase is in progress in the worktree and "detached" for one on a detached HEAD; "" otherwise.
	State string
	// Busy says the last read of the worktree could not be made because a start or removal was using it: the fields above are the last
	// ones read, and the worktree cannot be removed until a read succeeds.
	Busy bool
}

// WorktreeSite is what a command about an Issue worktree names it by. Workspace and ProjectName resolve the Issue's checkout as a
// start does; WorkBranch is the Issue's `work.branch`, which finds the worktree.
type WorktreeSite struct {
	ProjectName, Workspace string
	WorkBranch             string
}

// ReadIssueWorktree asks for the Issue worktree on this host. An Issue with no WorkBranch is found by the name a start would give its
// branch, from IssueRef and IssueTitle. Request numbers the ask in the order the Pane made it.
type ReadIssueWorktree struct {
	Request              int64
	IssueUID             string
	IssueRef, IssueTitle string
	WorktreeSite
	// Wait makes the read wait for the Issue's lock for as long as a start can hold it, instead of a few seconds: it follows a read that
	// found the lock busy, and its answer is the final one.
	Wait bool
}

func (ReadIssueWorktree) cmd() {}

// IssueWorktreeRead answers ReadIssueWorktree. A read that failed carries Err and reads as no worktree; Busy says the Issue's lock was
// held (a start or removal is under way), so nothing could be read and the worktree is neither found nor gone.
type IssueWorktreeRead struct {
	Request  int64
	IssueUID string
	Worktree IssueWorktree
	Err      error
	Busy     bool
	// Waited says the read waited for the lock as ReadIssueWorktree.Wait asks, so a busy answer is final.
	Waited bool
}

func (IssueWorktreeRead) msg() {}

// RemoveIssueWorktree removes the Issue worktree WorkBranch names, never forcing a tree with changes; the branch goes with `git branch -D` once merged into the recorded base.
type RemoveIssueWorktree struct {
	IssueUID, IssueRef string
	WorktreeSite
	// Path is the worktree's folder as the card's last read returned it: for a git worktree, the only worktree that is removed (an ovnfs
	// checkout is found by the Project's name).
	Path string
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
	// opening is the Issue a `w` on a closed Issue waits to open the card for, openingRequest the read it asked and openingMode the mode
	// the Pane was in. The answer to that read is acted on whichever read has been asked since: the card opens or the toast refuses, so
	// `w` ends in one; unless the Pane has left that mode or selected another Issue meanwhile, when the answer is dropped.
	opening        string
	openingRequest int64
	openingMode    Mode
}

// IssueWorktreeText is the Agent card's worktree line: the branch, the backend, the commits ahead, the state of a rebase in progress
// or a detached HEAD and the uncommitted changes, each part only when it applies.
func IssueWorktreeText(w IssueWorktree) string {
	parts := []string{"worktree " + w.Branch, string(w.Backend)}
	if w.Ahead > 0 {
		parts = append(parts, strconv.Itoa(w.Ahead)+" ahead")
	}
	if w.State != "" {
		parts = append(parts, w.State)
	}
	if w.Uncommitted {
		parts = append(parts, "uncommitted changes")
	}
	if w.Busy {
		parts = append(parts, "busy")
	}
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), " · ")
}

// AgentCardWorktree is the Issue worktree the Agent card shows: the one last read for the card's Issue, when it exists.
func (m Model) AgentCardWorktree() (IssueWorktree, bool) {
	w := m.IssueWorktrees.Worktree
	if !m.AgentCard.Open || m.IssueWorktrees.IssueUID != m.AgentCard.IssueUID || !w.Found {
		return IssueWorktree{}, false
	}
	return w, true
}

// worktreeReason is why the Issue worktree cannot be removed now, or "" when it can.
func (m Model) worktreeReason() string {
	if m.issueByUID(m.AgentCard.IssueUID) == nil {
		return IssueNotLoadedReason
	}
	if m.IssueWorktrees.IssueUID == m.AgentCard.IssueUID && m.AgentCard.Open && m.IssueWorktrees.Worktree.Busy {
		return WorktreeBusyReason
	}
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
func askIssueWorktree(m Model, issue Issue, branch string) (Model, ReadIssueWorktree) {
	if branch == "" {
		branch, _ = issue.Metadata[WorkBranchKey].(string)
	}
	return m, ReadIssueWorktree{Request: m.IssueWorktrees.reads.Ask(), IssueUID: issue.UID, IssueRef: issue.QualifiedID, IssueTitle: issue.Title,
		WorktreeSite: WorktreeSite{ProjectName: issue.ProjectName, Workspace: m.issueWorkspace(issue), WorkBranch: branch}}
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

// cardAgentLeft says an agent of the open Agent card's Issue is in the mapping now and not in next: the gateway removes the worktree
// of the last agent that leaves it once it is clean and merged, so the card's worktree line is read again.
func (m Model) cardAgentLeft(next []AgentEntry) bool {
	if !m.AgentCard.Open {
		return false
	}
	return slices.ContainsFunc(m.AgentMapping, func(e AgentEntry) bool {
		return e.IssueUID == m.AgentCard.IssueUID && !slices.ContainsFunc(next, func(n AgentEntry) bool { return n.Block == e.Block })
	})
}

// askWorktreeAfterLeft appends the read of the open card's Issue worktree to cmds when left (see cardAgentLeft).
func askWorktreeAfterLeft(m Model, left bool, cmds []Cmd) (Model, []Cmd) {
	if !left {
		return m, cmds
	}
	m, ask := askIssueWorktreeAfter(m, m.AgentCard.IssueUID, "")
	return m, append(cmds, ask...)
}

// askFreshWorktree reads the Issue worktree of the Issue with uid again, waiting for the lock that made the last read busy (see
// ReadIssueWorktree.Wait), and keeps what the Pane knew of the worktree's branch.
func askFreshWorktree(m Model, uid string) (Model, []Cmd) {
	issue := m.issueByUID(uid)
	if issue == nil {
		return m, nil
	}
	branch := ""
	if m.IssueWorktrees.IssueUID == uid {
		branch = m.IssueWorktrees.Worktree.Branch
	}
	m, ask := askIssueWorktree(m, *issue, branch)
	ask.Wait = true
	return m, []Cmd{ask}
}

// issueWorktreeRead keeps the newest answer. A read that found the Issue's lock busy (Busy) keeps what the Pane last knew of that
// Issue's worktree and marks it busy: a lock held means a start or removal is under way, which is no news that the worktree is gone. It
// is followed, when the answer is the newest, by one read that waits for the lock to free (askFreshWorktree), whose answer is the final
// state of the card; an answer that is not the newest asks no waiting read, since a newer read is on its way, except the one the
// refusal below asks for. The
// answer a `w` on a closed Issue waits for opens the card when the Issue has a worktree and refuses when it has none (as a closed Issue
// always did) or when its worktree is busy. It is dropped when the Pane has moved on since `w`: another mode (a search, a card, a
// question, the help sheet) or another Issue selected. When the Issue has been reopened it opens the card as `w` on an open Issue does.
func issueWorktreeRead(m Model, msg IssueWorktreeRead) (Model, []Cmd) {
	current := m.IssueWorktrees.reads.IsCurrent(msg.Request)
	opening := m.IssueWorktrees.opening == msg.IssueUID && m.IssueWorktrees.openingRequest == msg.Request
	if !current && !opening {
		return m, nil
	}
	w := msg.Worktree
	switch {
	case msg.Busy:
		if m.IssueWorktrees.IssueUID == msg.IssueUID {
			w = m.IssueWorktrees.Worktree
		}
		w.Busy = true
	case msg.Err != nil:
		w = IssueWorktree{}
	}
	if current {
		m.IssueWorktrees.IssueUID, m.IssueWorktrees.Worktree = msg.IssueUID, w
	}
	var reread []Cmd
	if current && msg.Busy && !msg.Waited {
		m, reread = askFreshWorktree(m, msg.IssueUID)
	}
	if !opening {
		return m, reread
	}
	mode := m.IssueWorktrees.openingMode
	m.IssueWorktrees.opening, m.IssueWorktrees.openingRequest, m.IssueWorktrees.openingMode = "", 0, ""
	issue := m.issueByUID(msg.IssueUID)
	if selected := closeIssue(m); issue == nil || m.CurrentMode() != mode || selected == nil || selected.UID != msg.IssueUID {
		return m, reread
	}
	if IssueRefusal(*issue, OpenAgentCardAction) != "" && !w.Found {
		if w.Busy {
			if msg.Busy && !msg.Waited && !current {
				m, reread = askFreshWorktree(m, msg.IssueUID)
			}
			return m.fail(Refused("start", "an agent on "+m.RefOf(issue.QualifiedID), Clause(WorktreeBusyReason))), reread
		}
		return refuseClosedAgentCard(m, *issue)
	}
	m, cmds := showAgentCard(m, *issue, current && w.Found)
	return m, append(cmds, reread...)
}

// askStartedWorktree reads the Issue worktree after a start; the branch the start made is the one to look for, since the Issue's
// metadata may not hold it yet.
func askStartedWorktree(m Model, msg AgentStarted) (Model, []Cmd) {
	if msg.Err != nil {
		return m, nil
	}
	return askIssueWorktreeAfter(m, msg.Entry.IssueUID, msg.Entry.Branch)
}

// removeIssueWorktree opens `Shift+W`'s question when the Issue worktree can go. A refusal because the last read was busy asks for a
// fresh one, so the card does not stay busy.
func removeIssueWorktree(m Model) (Model, []Cmd) {
	if reason := m.AgentCardUnavailable(AgentCardWorktreeRemove); reason != "" {
		return refuseWorktreeRemoval(m, reason)
	}
	m.AgentCard.RemovingWorktree = true
	return m, nil
}

// refuseWorktreeRemoval closes the card and says why the removal is refused. A refusal because the last read was busy asks for a
// fresh one, so the card does not stay busy.
func refuseWorktreeRemoval(m Model, reason string) (Model, []Cmd) {
	uid, busy := m.AgentCard.IssueUID, reason == WorktreeBusyReason
	m.AgentCard = AgentCardState{}
	m = m.fail(m.agentCardNotice(AgentCardWorktreeRemove, reason))
	if busy {
		return askFreshWorktree(m, uid)
	}
	return m, nil
}

// confirmWorktreeRemoval sends the removal the question asked about, and closes the card as Stop does. An agent may have started in the
// worktree while the question was open, and the worktree may have gone, so the refusal is asked again and says what it finds.
func confirmWorktreeRemoval(m Model) (Model, []Cmd) {
	if reason := m.worktreeReason(); reason != "" {
		return refuseWorktreeRemoval(m, reason)
	}
	w, _ := m.AgentCardWorktree()
	issue := m.issueByUID(m.AgentCard.IssueUID)
	m.AgentCard = AgentCardState{}
	m = m.say(Progress("Removing", "worktree "+w.Branch))
	return m, []Cmd{RemoveIssueWorktree{IssueUID: issue.UID, IssueRef: issue.QualifiedID,
		WorktreeSite: WorktreeSite{ProjectName: issue.ProjectName, Workspace: m.issueWorkspace(*issue), WorkBranch: w.Branch}, Path: w.Path}}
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
