package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// The Undo history holds the last changes this Pane made to Issues, newest last, so `u` can take the newest back. It lives in
// memory for the Pane's connection. Every change the Pane makes to an Issue either has an inverse here and enters the history
// when it completes, or is a boundary that clears it with its reason; a write whose Cmd is in neither list is a boundary, so a
// write added later never lets `u` reach past it unless it is given an inverse.

const UndoLimit = 20

const UndoAction Action = "undo"

type UndoKind string

const (
	UndoClose       UndoKind = "close"
	UndoReopen      UndoKind = "reopen"
	UndoOwner       UndoKind = "owner.assign"
	UndoPriority    UndoKind = "priority.set"
	UndoBody        UndoKind = "body.edit"
	UndoLabelAdd    UndoKind = "label.add"
	UndoLabelRemove UndoKind = "label.remove"
	UndoLinkAdd     UndoKind = "link.add"
	UndoDates       UndoKind = "dates.set"
	UndoDelete      UndoKind = "delete"
)

type IssueState struct {
	Status       string
	ClosedReason *string
	Owner        *string
	Priority     *int64
	Body         string
	Revision     int64
}

type UndoLink struct {
	ID                   int64
	Type, FromUID, ToUID string
}

// PeerRevision is the revision another Issue stands at after a link write or its undo: kata v0.25 raises both ends of a link by one.
// An older entry on that Issue at one less stays undoable, so the history moves it along.
type PeerRevision struct {
	UID   string
	After int64
}

// UndoEntry is one completed change, with what the gateway needs to take it back and to refuse when the world moved on.
// Principal is the account the daemon said the change ran as, kept as the daemon wrote it.
type UndoEntry struct {
	ID                       uint64
	Kind                     UndoKind
	UID, ProjectUID, ShortID string
	ProjectID                int64
	Actor                    string
	InstanceUID, Principal   string
	Before, After            IssueState
	Revision                 int64
	Label                    string
	Link                     *UndoLink
	// Peers are the other Issues the change moved the revision of (the far end of a link); nil for every other change.
	Peers []PeerRevision
	Dates []DateChange
}

type WriteRecord struct {
	Entry    *UndoEntry
	Boundary string
	Unknown  bool
	// ParentReady is the open parent a close left with no open children; nil for every other write.
	ParentReady *ParentReady
}

// ParentReady is a parent Issue whose last open child was just closed. kata leaves it open.
type ParentReady struct {
	UID, QualifiedID, Title string
}

type UndoHistory struct {
	Entries  []UndoEntry
	Boundary string
	InFlight bool
	// out is the entry the undo in flight takes back, kept for when the history no longer holds it at the answer.
	out    UndoEntry
	nextID uint64
}

// entry finds the entry with id: in the history wherever it sits, else the one the undo in flight takes back, which a cleared
// history no longer holds.
func (h UndoHistory) entry(id uint64) (UndoEntry, bool) {
	if id == 0 {
		return UndoEntry{}, false
	}
	if i := slices.IndexFunc(h.Entries, func(e UndoEntry) bool { return e.ID == id }); i >= 0 {
		return h.Entries[i], true
	}
	return h.out, h.out.ID == id
}

func (h UndoHistory) cleared(reason string) UndoHistory {
	h.Entries = nil
	h.Boundary = reason
	return h
}

func (h UndoHistory) pushed(e UndoEntry) UndoHistory {
	h.nextID++
	e.ID = h.nextID
	entries := append(slices.Clone(h.Entries), e)
	if len(entries) > UndoLimit {
		entries = entries[len(entries)-UndoLimit:]
	}
	h.Entries = entries
	return h
}

// MovedAlong moves the entries of the daemon instance on the Issues a change raised the revision of: an entry at one less than the
// revision a peer stands at now moves to it. Any other write in between leaves a larger gap, and that entry is refused as before.
func (h UndoHistory) MovedAlong(instance string, peers []PeerRevision) UndoHistory {
	if len(peers) == 0 {
		return h
	}
	entries := slices.Clone(h.Entries)
	for i := range entries {
		for _, p := range peers {
			if entries[i].InstanceUID == instance && entries[i].UID == p.UID && entries[i].Revision == p.After-1 {
				entries[i].Revision = p.After
			}
		}
	}
	h.Entries = entries
	return h
}

// without drops the entry with id, wherever it sits: another change may have landed on top of it while its undo was out.
func (h UndoHistory) without(id uint64) UndoHistory {
	h.Entries = slices.DeleteFunc(slices.Clone(h.Entries), func(e UndoEntry) bool { return e.ID == id })
	return h
}

// UndoChange asks the Daemon gateway to take back Entry. Close is the evidence-bearing close the Close card collected when kata
// requires evidence to close.
type UndoChange struct {
	// Connection is the daemon connection the undo was asked on; the Gateway does not send it once another daemon is installed.
	Connection int
	Workspace  string
	Entry      UndoEntry
	Close      *CloseIssueCmd
}

func (UndoChange) cmd() {}

type UndoResult int

const (
	UndoChanged UndoResult = iota
	UndoAlready
	UndoNeedsEvidence
	UndoConflict
	UndoFailed
	UndoUnknown
)

type ChangeUndone struct {
	EntryID                  uint64
	Result                   UndoResult
	Conflict, Ref            string
	FromRevision, ToRevision int64
	// Peers are the other Issues the undo moved the revision of (the far end of a removed link).
	Peers []PeerRevision
	Err   error
	// Connection is the connection the undo was asked on; an answer from an older one is dropped. NotSent says the Gateway never
	// sent it because the Pane had switched daemons since.
	Connection int
	NotSent    bool
}

func (ChangeUndone) msg() {}

// Boundaries: the reasons the history is cleared. A Cmd that is neither a read nor in these lists clears with
// undoUnknownBoundary.
const (
	undoUnknownBoundary = "an Issue change cannot be undone"
	undoUnknownOutcome  = "previous action's outcome is unknown"
)

// undoBoundary reports whether emitting cmd clears the Undo history, and why. Reads and local writes leave it alone; the writes
// with an inverse enter it when they complete; every other Cmd clears it, so a write added later does so by default.
func undoBoundary(cmd Cmd) (string, bool) {
	switch cmd := cmd.(type) {
	case UICmd, LoadDetail, SaveFilters, LoadSeen, SaveSeen, SaveAgentStates, LoadViews, SaveView, DeleteView, LoadWorkerPickers,
		LoadJobWorkflows, LoadJobs, LoadDispatch, LoadRuns, LoadRunStats, ValidateJob, ShowRun, LoadRecurTarget, LoadFieldLabels, LoadProject, ReadSnapshot, Subscribe,
		WakeAt, OpenIssue, LookupSearchID, SearchByMeaning, LoadWorkflows, ReadWorkflowText, LoadWorker, LoadWorkerSetup, SaveWorkerSetup,
		SaveWorkerEdit, StopWorker, SetWorkerSupervision, LoadLocalRun, RunJobNow, RequestJobRun, RequestRunCancel, ReapRun, ResumeJob, ResumeLocalRun, AbandonLocalRun,
		OpenRunSession, StartAgent, StartTeam, DriveTeams, PruneAgents, ReconcileAgents, ReadDaemonUID, HoldAgentClears, ConfirmExits, RefreshAgents, ReadAgentSessions, WaitAgentSessions, WaitToast, WaitAttention, FocusAgent, OpenAgent, SendAgentBack, SetAgentOpen, CloseAgent, StopAgent, HandOffAgent, InterruptAgent, ReadAgentIssue, ReadSweepComments, RaiseAgentAttention, ClearAgentAttention, ClearAgentAddress, PublishAgentRecord, CreateProject, BindProject, LookupDeleted, LoadDaemons, SwitchDaemon, SaveDaemonCmd, RemoveDaemonCmd, LoadConfigFiles, LoadDocbankProbe, LoadEmbeddingsStatus, TurnOnEmbeddings, LoadAttention, LoadAuthCapabilities, OpenAttachment,
		LoadCredentials, LoadFederation, LoadFederationHubs, LoadFederationHubProjects, BrowseFederationHubs,
		SaveAgentConfig, SwitchDocbank, RestartKataDaemon, CheckVersions, ShowWhatsNew,
		LoadTeamKids, ResolveComment, ReadFolderSnapshot,
		ForgetAgentRecord,
		LoadRemoteAgents, LoadAgentTarget, ReadIssueWorktree, RemoveIssueWorktree,
		SetTeamPaused, StartCrunch, SetCrunchState, PreviewCrunch, DriveCrunch, CrunchLeadCall, AnswerCrunch, LoadCrunch,
		CloseIssueCmd, ReopenIssueCmd, SetDatesCmd, DeleteIssueCmd, UndoChange:
		return "", false
	case MoveBoardCardCmd:
		return "moving a Board card cannot be undone", true
	case ClearAttention:
		return "marking an Issue handled cannot be undone", true
	case RestoreIssueCmd:
		return "restoring an Issue cannot be undone", true
	case MoveToProjectCmd:
		if cmd.DryRun {
			return "", false
		}
		return "moving an Issue cannot be undone", true
	case WriteField:
		switch cmd.Action {
		case TimedAssignAction:
			return "timed assignment cannot be undone", true
		case ClaimAction:
			return "claiming an Issue cannot be undone", true
		case NotifyOnUnblockAction:
			return "the unblock notice cannot be undone", true
		}
		return "", false
	case SaveDraft:
		if cmd.Comment {
			return "comment addition cannot be undone", true
		}
		return "", false
	case CreateIssueCmd:
		return "issue creation cannot be undone", true
	case AttachFile:
		return "attaching a file cannot be undone", true
	case MigrateAttachments:
		return "moving old attachments cannot be undone", true
	case UnlinkAttachment:
		return "unlinking an attachment cannot be undone", true
	case CreateRecurrenceCmd:
		return "making a recurrence cannot be undone", true
	case ChangeRecurrenceCmd:
		return "changing a recurrence cannot be undone", true
	case StopRecurrenceCmd:
		return "stopping a recurrence cannot be undone", true
	case SaveJobCmd, ArchiveJobCmd, RestoreJobCmd:
		return "a Cron job change cannot be undone", true
	case SaveWorkflow, ArchiveWorkflow, RestoreWorkflow:
		return "a Workflow change cannot be undone", true
	}
	return undoUnknownBoundary, true
}

func (m Model) noteWrites(cmds []Cmd) Model {
	for _, cmd := range cmds {
		if reason, clears := undoBoundary(cmd); clears {
			m.Undo = m.Undo.cleared(reason)
		}
	}
	return m
}

func (m Model) recordWrite(msg Msg) Model {
	var record WriteRecord
	switch msg := msg.(type) {
	case FieldWritten:
		record = msg.Record
	case CloseResultMsg:
		record = msg.Record
	case DatesResultMsg:
		record = msg.Record
	case DraftSaved:
		record = msg.Record
	case DraftFailed:
		record = msg.Record
	case IssueDeleted:
		record = msg.Record
	default:
		return m
	}
	switch {
	case record.Unknown:
		m.Undo = m.Undo.cleared(undoUnknownOutcome)
	case record.Boundary != "":
		m.Undo = m.Undo.cleared(record.Boundary)
	case record.Entry != nil:
		m.Undo = m.Undo.pushed(*record.Entry).MovedAlong(record.Entry.InstanceUID, record.Entry.Peers)
	}
	return m
}

var (
	errUndoInFlight = errors.New("another undo is in progress")
	errUndoUnknown  = errors.New("the outcome is unknown, so the Issue was read again")
)

// undoWords names a change in a notice: "close", "label addition". An unknown kind is named by its code.
func undoWords(k UndoKind) string {
	switch k {
	case UndoClose:
		return "close"
	case UndoReopen:
		return "reopen"
	case UndoOwner:
		return "owner change"
	case UndoPriority:
		return "priority change"
	case UndoBody:
		return "body edit"
	case UndoLabelAdd:
		return "label addition"
	case UndoLabelRemove:
		return "label removal"
	case UndoLinkAdd:
		return "link addition"
	case UndoDates:
		return "dates change"
	case UndoDelete:
		return "delete"
	}
	return string(k)
}

func startUndo(m Model) (Model, []Cmd) {
	h := m.Undo
	switch {
	case h.InFlight:
		m = m.fail(Cannot("undo", "", errUndoInFlight))
	case len(h.Entries) == 0 && h.Boundary != "":
		m = m.say("Nothing to undo: " + h.Boundary + ".")
	case len(h.Entries) == 0:
		m = m.say("Nothing to undo.")
	case m.Stale:
		m = m.fail(Cannot("undo", "", ErrDisconnected))
	default:
		return m.sendUndo(h.Entries[len(h.Entries)-1], nil)
	}
	return m, nil
}

// newestUndoIsDelete says the newest Undo entry is a delete: the one case in which the Attention Page offers `u`.
func newestUndoIsDelete(m Model) bool {
	n := len(m.Undo.Entries)
	return n > 0 && m.Undo.Entries[n-1].Kind == UndoDelete
}

// newestUndoDeletes says the newest Undo entry is the delete of Issue uid.
func newestUndoDeletes(m Model, uid string) bool {
	n := len(m.Undo.Entries)
	return newestUndoIsDelete(m) && m.Undo.Entries[n-1].UID == uid
}

func (m Model) sendUndo(entry UndoEntry, closeCmd *CloseIssueCmd) (Model, []Cmd) {
	m.Undo.InFlight = true
	m.Undo.out = entry
	return m, []Cmd{UndoChange{Connection: m.Connection, Workspace: m.Workspace, Entry: entry, Close: closeCmd}}
}

func (m Model) undoTarget(e UndoEntry, ref string) string {
	if ref == "" {
		ref = e.ShortID
	}
	if ref == "" {
		return e.UID
	}
	if strings.Contains(ref, "#") {
		return ref
	}
	if issue := m.issueByUID(e.UID); issue != nil {
		return m.RefName(issue.ProjectName, ref)
	}
	return "#" + ref
}

func openUndoClose(m Model, e UndoEntry) Model {
	m.CloseForm = CloseFormState{Open: true, Field: CloseFields[1].Name, UID: e.UID, ProjectID: e.ProjectID, UndoEntry: e.ID}
	m.CloseForm.Values.Reason = string(ReasonDone)
	if issue := m.issueByUID(e.UID); issue != nil {
		m.CloseForm.Attachments = Attachments(issue.Metadata)
	}
	return m
}

// undoDone applies the answer to an undo, as kata tui does.
func undoDone(m Model, msg ChangeUndone) (Model, []Cmd) {
	m.Undo.InFlight = false
	card := msg.EntryID != 0 && m.CloseForm.Open && m.CloseForm.UndoEntry == msg.EntryID
	h := m.Undo
	// Other changes may have landed while the undo was out, so the entry is not necessarily the newest; a boundary write may
	// even have cleared it, and the answer is still shown and the Issue read again.
	entry, found := h.entry(msg.EntryID)
	if !found {
		if card {
			m.CloseForm.Saving = false
		}
		return m, nil
	}
	target := m.undoTarget(entry, msg.Ref)
	if card {
		m.CloseForm.Saving = false
		if msg.Result == UndoFailed {
			m.CloseForm.Err = fmt.Errorf("undo failed: %w", msg.Err)
			return m, nil
		}
		if msg.Result != UndoNeedsEvidence {
			m.CloseForm = CloseFormState{}
		}
	}
	if msg.Result == UndoConflict && (msg.Conflict == "daemon principal changed" || msg.Conflict == "daemon instance changed") {
		m.Undo = h.cleared(msg.Conflict)
		m = m.fail(Refused("undo", target, msg.Conflict))
		return m, nil
	}
	switch msg.Result {
	case UndoNeedsEvidence:
		return openUndoClose(m, entry), nil
	case UndoConflict:
		m.Undo = h.without(entry.ID)
		m = m.fail(Refused("undo", target, msg.Conflict))
		return m, nil
	case UndoUnknown:
		m.Undo = h.cleared("undo outcome is unknown")
		m = m.fail(Cannot("undo", target, errUndoUnknown))
		return refreshAfterUndo(m, entry)
	case UndoFailed:
		m = m.fail(Cannot("undo", target, msg.Err))
		return m, nil
	case UndoAlready:
		m.Undo = h.without(entry.ID)
		m = m.say(target + " is already restored.")
		return refreshAfterUndo(m, entry)
	}
	m.Undo = h.without(entry.ID).MovedAlong(entry.InstanceUID, msg.Peers)
	if msg.FromRevision == entry.Revision {
		entries := slices.Clone(m.Undo.Entries)
		for i := range entries {
			older := &entries[i]
			if older.InstanceUID == entry.InstanceUID && older.ProjectID == entry.ProjectID && older.UID == entry.UID && older.Revision == entry.Before.Revision {
				older.Revision = msg.ToRevision
			}
		}
		m.Undo.Entries = entries
	}
	m = m.say("Undid the " + undoWords(entry.Kind) + " on " + target + ".")
	return refreshAfterUndo(m, entry)
}

func refreshAfterUndo(m Model, e UndoEntry) (Model, []Cmd) {
	m = m.issueWritten(e.UID)
	if e.Link != nil {
		m = m.issueWritten(e.Link.FromUID).issueWritten(e.Link.ToUID)
	}
	m, cmds := snapshotChanged(m)
	if m.Page == PageAttention {
		// A restored Issue can bring its requests back; the stream says so only while it is connected.
		var asked []Cmd
		m, asked = askAttention(m)
		cmds = append(cmds, asked...)
	}
	return m, cmds
}
