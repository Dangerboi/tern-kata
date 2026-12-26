package model

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
)

// "Restore a deleted Issue" is a Menu entry that opens the single-field form for one reference: a short id, project#id or a
// ULID. Enter reads that Issue with deleted Issues included and shows its title and that it is deleted; Enter again restores it.

const RestoreDeletedAction Action = "restore-deleted"

const (
	// RestoreTitle is the Menu entry that opens the form, whose own head is "Restore Issue".
	RestoreTitle = "Restore a deleted Issue"
	RestoreKey   = "restore"
)

type DeletedIssue struct {
	UID         string
	ProjectID   int64
	ShortID     string
	Title       string
	QualifiedID string
	Deleted     bool

	// DeletedBy, DeletedAt and DeleteReason are who deleted the Issue, when and why, from the deleted Issue's history (the
	// delete's comment stands in for a missing reason); empty when the daemon does not say.
	DeletedBy    string
	DeletedAt    time.Time
	DeleteReason string
}

// LookupDeleted reads an Issue with deleted Issues included. Typed is the reference as the user typed it and Ref the part kata
// takes with ProjectID; ByUID says Ref is a ULID, which needs no Project.
type LookupDeleted struct {
	Workspace, Typed, Ref string
	ProjectID             int64
	ByUID                 bool
	// Actor is the Pane's actor, which kata asks for to read a deleted Issue's history.
	Actor string
}

func (LookupDeleted) cmd() {}

type DeletedLooked struct {
	Ref   string
	Issue DeletedIssue
	Err   error
}

func (DeletedLooked) msg() {}

type RestoreIssueCmd struct {
	// Connection is the daemon connection the write was asked on; the Gateway does not send it once another daemon is installed.
	Connection            int
	Workspace, UID, Actor string
	ProjectID             int64
}

func (RestoreIssueCmd) cmd() {}

// IssueRestored answers RestoreIssueCmd. Changed is false when kata held the Issue as not deleted.
type IssueRestored struct {
	UID     string
	Changed bool
	Err     error
	// Connection is the connection the write was asked on; an answer from an older one is dropped. NotSent says the Gateway never
	// sent it because the Pane had switched daemons since.
	Connection int
	NotSent    bool
}

func (IssueRestored) msg() {}

func (m Model) projectName(id int64) string {
	for _, entry := range m.Snapshot.Catalog {
		if entry.Project.ID == id {
			return entry.Project.Name
		}
	}
	return ""
}

func openRestore(m Model) Model {
	if m.ReadOnly {
		return m.fail(ReadOnlyRefusal)
	}
	if m.Stale || m.FieldForm.Saving {
		return m
	}
	m.FieldForm = FieldFormState{Open: true, Action: RestoreDeletedAction}
	return m
}

// lookupDeleted turns the typed reference into the read: project#id and a bare short id name their Project (a bare one the
// bound Project), a ULID needs none.
func (m Model) lookupDeleted(ref string) (LookupDeleted, error) {
	cmd := LookupDeleted{Workspace: m.Workspace, Typed: ref, Ref: ref, Actor: m.Actor}
	name, short, qualified := strings.Cut(ref, "#")
	if qualified {
		if short == "" {
			return cmd, errors.New("Enter an Issue id after #.")
		}
		cmd.Ref = short
		if name == "" {
			return m.inBoundProject(cmd)
		}
		for _, entry := range m.Snapshot.Catalog {
			if entry.Project.Name == name {
				cmd.ProjectID = entry.Project.ID
				return cmd, nil
			}
		}
		return cmd, fmt.Errorf("Project %q not found.", name)
	}
	if _, err := ulid.ParseStrict(ref); err == nil {
		cmd.ByUID = true
		return cmd, nil
	}
	return m.inBoundProject(cmd)
}

func (m Model) inBoundProject(cmd LookupDeleted) (LookupDeleted, error) {
	if !m.Bound || m.Project.ID == 0 {
		return cmd, errors.New("This Pane has no Project; name it as project#id.")
	}
	cmd.ProjectID = m.Project.ID
	return cmd, nil
}

func sendRestore(m Model) (Model, []Cmd) {
	f := &m.FieldForm
	if found := f.Found; found != nil {
		f.Saving, f.Err = true, nil
		return m, []Cmd{RestoreIssueCmd{Connection: m.Connection, Workspace: m.Workspace, UID: found.UID, ProjectID: found.ProjectID, Actor: m.Actor}}
	}
	cmd, err := m.lookupDeleted(f.Value)
	if err != nil {
		f.Err = err
		return m, nil
	}
	f.Saving, f.Err = true, nil
	return m, []Cmd{cmd}
}

// deletedLooked applies the read: the Issue is shown with its title and whether it is deleted. An answer for a reference no
// longer in the form is dropped.
func deletedLooked(m Model, msg DeletedLooked) Model {
	f := &m.FieldForm
	if !f.Open || f.Action != RestoreDeletedAction || !f.Saving || f.Found != nil || f.Value != msg.Ref {
		return m
	}
	f.Saving = false
	if msg.Err != nil {
		f.Err = restoreError(msg.Err)
		return m
	}
	found := msg.Issue
	found.QualifiedID = m.RefName(m.projectName(found.ProjectID), found.ShortID)
	f.Found = &found
	return m
}

// DeletedRef names a deleted Issue the way the Pane names every Issue.
func (m Model) DeletedRef(d DeletedIssue) string {
	return m.RefName(m.projectName(d.ProjectID), d.ShortID)
}

func issueRestored(m Model, msg IssueRestored) (Model, []Cmd) {
	f := &m.FieldForm
	if !f.Open || f.Action != RestoreDeletedAction || f.Found == nil || f.Found.UID != msg.UID {
		return m, nil
	}
	f.Saving = false
	switch {
	case msg.Err != nil:
		f.Err = restoreError(msg.Err)
	case !msg.Changed:
		f.Err = errors.New(Refused("restore", "", "this Issue is not deleted"))
	default:
		ref := m.DeletedRef(*f.Found)
		m.FieldForm = FieldFormState{}
		m = m.say("Restored " + ref + ".")
		return snapshotChanged(m.issueWritten(msg.UID))
	}
	return m, nil
}

// restoreError is kata's refusal of a read or restore as the card's error line; an Issue kata does not know reads as one.
func restoreError(err error) error {
	if strings.Contains(strings.ToLower(Reason(err)), "not found") {
		err = errors.New("this Issue is not found")
	}
	return errors.New(Cannot("restore", "", err))
}
