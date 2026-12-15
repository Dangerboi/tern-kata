package model

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// The Move card moves the selected Issue to another Project, through kata's move action. Its list is the Collection snapshot's
// Projects without the Issue's own and the archived ones; Enter on one asks kata for a dry run, which kata checks and answers
// without changing anything, and Enter again moves. kata assigns the new short id only when it really moves, so the preview
// names the Project and not the id. kata moves an Issue with its descendants unless the card's "Only this Issue" switch is on,
// and the preview names the descendants that move. (The Move of a Board card between columns is a different thing: see Move in the glossary.)

const (
	ModeMoveProject Mode = "move-project"
	ModeMoveConfirm Mode = "move-confirm"

	OpenMoveProject   Action = "open-move-project"
	MoveProjectChoose Action = "move-project-choose"
	MoveProjectSend   Action = "move-project-send"
	MoveProjectBack   Action = "move-project-back"
	MoveProjectClose  Action = "move-project-close"
	MoveProjectSingle Action = "move-project-single"
)

const moveListLimit = 8

// MoveToProjectCmd is one request to kata's move action. A DryRun changes nothing; Revision is the revision the card opened
// with, sent as If-Match, and zero for the fresh preview that follows a conflict. Single moves the Issue alone; without it kata
// moves the Issue with its descendants.
type MoveToProjectCmd struct {
	// Connection is the daemon connection the request was asked on; the Gateway does not send it once another daemon is installed.
	Connection            int
	Workspace, UID, Actor string
	ProjectID             int64
	ToProjectUID          string
	DryRun                bool
	Single                bool
	Revision              int64
}

type MovedIssue struct{ ShortID, ProjectUID string }

func (MoveToProjectCmd) cmd() {}

// ProjectMoveAnswer is the one answer to a MoveToProjectCmd. Revision is the Issue's revision kata reported; NewShortID is set
// only by a move that happened; Conflict says kata refused the revision as stale, with Err nil. Count is how many Issues move or
// moved, the Issue included, and Descendants are the others of them. Subtree says Err is a refusal that comes from the
// descendants, which "Only this Issue" or a new preview may get past, so the card keeps its Project.
type ProjectMoveAnswer struct {
	UID, ToProjectUID string
	DryRun            bool
	Revision          int64
	NewShortID        string
	Count             int
	Descendants       []MovedIssue
	Conflict          bool
	Subtree           bool
	Err               error
	// Connection is the connection the request was asked on; an answer from an older one is dropped. NotSent says the Gateway never
	// sent it because the Pane had switched daemons since.
	Connection int
	NotSent    bool
}

func (ProjectMoveAnswer) msg() {}

type MoveProjectState struct {
	Open        bool
	Sending     bool
	UID         string
	ProjectID   int64
	ShortID     string
	From        string
	Revision    int64
	Filter      string
	Caret       Caret
	Cursor      int
	Target      Project
	Single      bool
	Previewed   bool
	Descendants []MovedIssue
	Conflict    bool
	Err         error
}

// MoveTargets are the Projects the open card lists: the catalog's, without the Issue's own and archived ones, whose name
// contains the filter in any case.
func (m Model) MoveTargets() []Project {
	f := m.MoveProject
	filter := strings.ToLower(f.Filter)
	var targets []Project
	for _, entry := range m.Snapshot.Catalog {
		p := entry.Project
		if p.ID == f.ProjectID || p.Archived || !strings.Contains(strings.ToLower(p.Name), filter) {
			continue
		}
		targets = append(targets, p)
	}
	return targets
}

func (m Model) MoveCardMode() Mode {
	if m.MoveProject.Target.UID != "" {
		return ModeMoveConfirm
	}
	return ModeMoveProject
}

// MoveRef names the Issue the card moves, as the Pane names it.
func (m Model) MoveRef() string { return m.RefName(m.MoveProject.From, m.MoveProject.ShortID) }

// MovePreview is the sentence the card shows for the chosen Project: what a dry run accepted, or the conflict. Empty before
// kata answered.
func (m Model) MovePreview() string {
	f := m.MoveProject
	ref := m.MoveRef()
	switch {
	case f.Conflict:
		return Refused("move", ref, "it changed since this card opened")
	case f.Previewed && len(f.Descendants) == 0:
		return fmt.Sprintf("%s moves to %s and gets a new id there.", ref, f.Target.Name)
	case f.Previewed:
		return fmt.Sprintf("%s and %s (%s) move to %s and get new ids there.", ref, Count(len(f.Descendants), "descendant", "descendants"), m.descendantRefs(), f.Target.Name)
	}
	return ""
}

// descendantRefs names the previewed descendants as the Pane names Issues, qualified by Project name when one lives in another
// Project than the Issue's, and counts the ones past moveListLimit.
func (m Model) descendantRefs() string {
	f := m.MoveProject
	var source string
	names := map[string]string{}
	for _, entry := range m.Snapshot.Catalog {
		names[entry.Project.UID] = entry.Project.Name
		if entry.Project.ID == f.ProjectID {
			source = entry.Project.UID
		}
	}
	var refs []string
	for _, d := range f.Descendants[:min(len(f.Descendants), moveListLimit)] {
		project := f.From
		if name := names[d.ProjectUID]; d.ProjectUID != "" && d.ProjectUID != source && name != "" {
			project = name
		}
		refs = append(refs, m.RefName(project, d.ShortID))
	}
	if more := len(f.Descendants) - len(refs); more > 0 {
		refs = append(refs, fmt.Sprintf("and %d more", more))
	}
	return strings.Join(refs, ", ")
}

func openMoveProject(m Model) Model {
	if m.Stale || m.MoveProject.Sending {
		return m
	}
	issue := m.fieldIssue()
	if issue == nil {
		return m
	}
	m.MoveProject = MoveProjectState{Open: true, UID: issue.UID, ProjectID: issue.ProjectID, ShortID: issue.ShortID, From: issue.ProjectName, Revision: issue.Revision}
	return m
}

func sendMoveProject(m Model, dryRun bool) (Model, []Cmd) {
	f := &m.MoveProject
	if m.Stale {
		f.Err = cardFailure("move", m.MoveRef(), ErrDisconnected)
		return m, nil
	}
	cmd := MoveToProjectCmd{Connection: m.Connection, Workspace: m.Workspace, UID: f.UID, ProjectID: f.ProjectID, Actor: m.Actor, ToProjectUID: f.Target.UID, DryRun: dryRun, Single: f.Single, Revision: f.Revision}
	if f.Conflict {
		cmd.Revision = 0 // the fresh preview reads the revision as it stands now
	}
	f.Sending, f.Err = true, nil
	return m, []Cmd{cmd}
}

func chooseMoveTarget(m Model) (Model, []Cmd) {
	targets := m.MoveTargets()
	if len(targets) == 0 {
		return m, nil
	}
	f := &m.MoveProject
	f.Target, f.Previewed, f.Conflict = targets[min(f.Cursor, len(targets)-1)], false, false
	return sendMoveProject(m, true)
}

// confirmMove is Enter after a Project is chosen: move when previewed, preview again after a conflict or a refusal that
// comes from the subtree.
func confirmMove(m Model) (Model, []Cmd) {
	if m.MoveProject.Previewed {
		return sendMoveProject(m, false)
	}
	return sendMoveProject(m, true)
}

// MoveFieldSingle is the Move card's one switch, "Only this Issue".
const MoveFieldSingle Field = "single"

func moveChoiceSet(m Model, name Field) (ChoiceSet, bool) {
	if name != MoveFieldSingle {
		return ChoiceSet{}, false
	}
	return yesNoSwitch(m.MoveProject.Single), true
}

// onlyThisIssue sets "Only this Issue" on the card that has a Project chosen and asks kata for a new preview, since the
// Issues that move change with it. It does nothing while a request is out.
func onlyThisIssue(m Model, on bool) (Model, []Cmd) {
	f := &m.MoveProject
	if !f.Open || f.Sending || f.Target.UID == "" || f.Single == on {
		return m, nil
	}
	f.Single, f.Previewed, f.Descendants = on, false, nil
	return sendMoveProject(m, true)
}

func updateMoveProject(m Model, msg ProjectMoveAnswer) (Model, []Cmd) {
	f := &m.MoveProject
	if !f.Open || !f.Sending || f.UID != msg.UID || f.Target.UID != msg.ToProjectUID {
		return m, nil
	}
	f.Sending = false
	switch {
	case msg.Conflict:
		f.Previewed, f.Conflict, f.Err = false, true, nil
		return m, nil
	case msg.Err != nil && msg.Subtree:
		f.Previewed, f.Descendants, f.Conflict, f.Err = false, nil, false, cardFailure("move", m.MoveRef(), msg.Err)
		return m, nil
	case msg.Err != nil && msg.DryRun:
		f.Target, f.Previewed, f.Conflict, f.Err = Project{}, false, false, cardFailure("move", m.MoveRef(), msg.Err)
		return m, nil
	case msg.Err != nil:
		f.Err = cardFailure("move", m.MoveRef(), msg.Err)
		return m, nil
	case msg.DryRun:
		if f.Conflict {
			f.Revision = msg.Revision
		}
		f.Previewed, f.Descendants, f.Conflict, f.Err = true, msg.Descendants, false, nil
		return m, nil
	}
	return movedToProject(m, msg)
}

// movedToProject closes the card after the move: a toast names the Issue's new project#id with an Open button that opens it, the
// selection goes to the neighbouring row once the Collection no longer shows the Issue, and the Issue's detail is left.
func movedToProject(m Model, msg ProjectMoveAnswer) (Model, []Cmd) {
	f := m.MoveProject
	m.MoveProject = MoveProjectState{}
	ref := f.Target.Name + "/" + msg.NewShortID
	moved := m.RefName(f.From, f.ShortID)
	if msg.Count > 1 {
		moved += " and " + Count(msg.Count-1, "descendant", "descendants")
	}
	m, wait := m.raiseToast(Toast{Text: "Moved " + moved + " to " + f.Target.Name + "#" + msg.NewShortID + ".", Label: "Open", Ref: ref})
	m = issueGone(m, f.UID)
	m, cmds := snapshotChanged(m.issueWritten(f.UID))
	return m, append(cmds, wait)
}

// issueGone is an Issue the Collection stops listing, moved away or deleted: the selection goes to the neighbouring row once a
// snapshot no longer lists it, and its detail is left.
func issueGone(m Model, uid string) Model {
	m.afterMove = &movedIssue{UID: uid, Next: m.neighbourRow(uid)}
	if m.OpenedIssueUID() == uid || m.uid == uid {
		m.Focus = ColumnList
		m.openedUID = ""
	}
	return m
}

type movedIssue struct{ UID, Next string }

// neighbourRow is the uid of the row after uid in the visible rows, else the one before it; empty when uid is the only row.
func (m Model) neighbourRow(uid string) string {
	rows := m.VisibleRows()
	for i, row := range rows {
		if row.UID != uid {
			continue
		}
		for _, near := range []int{i + 1, i - 1} {
			if near >= 0 && near < len(rows) && rows[near].UID != uid {
				return rows[near].UID
			}
		}
	}
	return ""
}

func (m Model) afterMoveSelection() Model {
	moved := m.afterMove
	if moved == nil || m.SelectedUID != moved.UID {
		return m
	}
	for _, issue := range m.Issues {
		if issue.UID == moved.UID {
			return m
		}
	}
	m.afterMove = nil
	if moved.Next != "" {
		for _, issue := range m.Issues {
			if issue.UID == moved.Next {
				m.SelectedUID = moved.Next
				return m.revealInList(moved.Next)
			}
		}
	}
	return m
}

func moveProjectKey(m Model, msg KeyMsg) (Model, []Cmd) {
	f := &m.MoveProject
	if f.Sending {
		return m, nil
	}
	binding, bound := LookupBindingForMode(msg.Chord, m.MoveCardMode())
	if bound && m.MoveCardMode() == ModeMoveProject && f.Filter != "" && utf8.RuneCountInString(binding.Chord) == 1 {
		bound = false // once the filter has text, single characters (j, k) belong to it
	}
	if !bound {
		if m.MoveCardMode() == ModeMoveProject {
			if text, edited := editText(f.Filter, &f.Caret, "", false, msg); edited {
				f.Filter, f.Cursor, f.Err = text, 0, nil
			}
		}
		return m, nil
	}
	last := len(m.MoveTargets()) - 1
	switch binding.Action {
	case MoveProjectClose:
		f.Open = false
	case MoveProjectBack:
		f.Target, f.Previewed, f.Conflict, f.Err = Project{}, false, false, nil
	case MoveProjectSingle:
		return onlyThisIssue(m, !f.Single)
	case MoveProjectChoose:
		return chooseMoveTarget(m)
	case MoveProjectSend:
		return confirmMove(m)
	case MoveDown, MoveUp, MoveFirst, MoveLast:
		moveCursor(&f.Cursor, last+1, binding.Action)
	}
	return m, nil
}

type MoveTargetSelected struct{ Key string }

func (MoveTargetSelected) msg() {}

func moveTargetSelected(m Model, key string) (Model, []Cmd) {
	f := &m.MoveProject
	if !f.Open || f.Sending || m.MoveCardMode() != ModeMoveProject {
		return m, nil
	}
	for i, p := range m.MoveTargets() {
		if p.UID == key {
			f.Cursor = i
			return chooseMoveTarget(m)
		}
	}
	return m, nil
}
