package model

import "errors"

// A connection is read-only with a read-only API token, or to a daemon run with --insecure-readonly: kata refuses every write on
// it, so the Pane refuses first. Actions in writingActions are refused where they are asked for: by Binding.run, and by the Agent
// card and the Search by meaning card for their own keys. What writes without an Action (a drag, Quick-create, a Menu row, the
// automatic writers) asks m.ReadOnly itself. The submit of any other Popup card is not refused here: only a refused Action opens
// the card, and one opened before the daemon's answer arrived shows kata's refusal.

// ErrReadOnly is why nothing that writes to kata can be done on a read-only connection.
var ErrReadOnly = errors.New("this connection is read-only")

// ErrWriteRefused marks a write's error that is kata's refusal of the write as read-only. The error keeps kata's own words.
var ErrWriteRefused = errors.New("kata refused the write as read-only")

// ReadOnlyRefusal is the Notice of a write refused on a read-only connection.
const ReadOnlyRefusal = "Cannot change kata: this connection is read-only."

// writingActions are the Actions that write to kata (or restart its daemon).
var writingActions = map[Action]bool{
	NewIssue: true, NewChild: true, CreateIssueAction: true, EditBody: true, AddComment: true, ReplyAction: true, UndoAction: true,
	CommentIssueAction: true, ClaimIssueAction: true, OpenClose: true, ReopenAction: true, OpenDelete: true, RestoreDeletedAction: true,
	CrunchChoose: true, CrunchOwnWords: true, CrunchOwnSend: true, CrunchPutOffQuestion: true, CrunchTakeAll: true,
	OpenMoveProject: true, OpenDates: true, OpenRecurrenceAction: true, NotifyOnUnblockAction: true, MoveCardLeft: true, MoveCardRight: true,
	WrapUpSweepAction: true,

	PriorityAction: true, AssignOwnerAction: true, ClearOwnerAction: true, ClaimAction: true, TimedAssignAction: true,
	AddLabelAction: true, RemoveLabelAction: true, SetParentAction: true, AddBlockerAction: true, AddRelatedAction: true,
	AttachFileAction: true, DetachFileAction: true, UnlinkAttachmentAction: true, ConfirmUnlinkAttachmentAction: true,

	AskAgentAboutComment: true, BroadcastAgents: true, MessageAgent: true, QuickReplyAgent: true, ClearAttentionRequest: true,
	AgentCardSplit: true, AgentCardTab: true, AgentCardNewBackground: true,
	AgentCardWorktreeSplit: true, AgentCardWorktreeTab: true, AgentCardWorktreeBackground: true,
	AgentCardMessage: true, AgentCardQuickReply: true, AgentCardForget: true, AgentCardTeam: true, AgentCardTeamStart: true,
	CrunchCardSplit: true, CrunchCardTab: true, CrunchCardBackground: true, CrunchCardPause: true, CrunchCardStop: true,
	CrunchCardStopConfirm: true, CrunchCardContinueSplit: true, CrunchCardContinueTab: true, CrunchCardContinueBackground: true,

	NewJobAction: true, EditJobAction: true, PauseJobAction: true, ArchiveJobAction: true, NewIssueJobAction: true, ReapRunAction: true,
	NewWorkflow: true, EditWorkflow: true, ArchiveWorkflowAction: true, RestoreWorkflowAction: true,

	NewToken: true, RevokeToken: true, StartFederationLeave: true, StartFederationEnroll: true, NameFederationSpoke: true,
	TurnOnSearchMeaning: true, TurnOnEmbeddingsAsk: true, TurnOnEmbeddingsConfirm: true, ConfigRestartDaemon: true,
	RestartDaemonConfirm: true, ConfirmNoticeRestartAction: true,
}

// Writes says a writes to kata, so a read-only connection refuses it.
func Writes(a Action) bool { return writingActions[a] }

// learnReadOnly takes an answer's error: kata refused a write because the connection is read-only, though the last read of the
// account did not say so, so the top bar and the refusals follow at once.
func (m Model) learnReadOnly(err error) Model {
	if errors.Is(err, ErrReadOnly) {
		m.ReadOnly = true
	}
	return m
}

// askAfterRefusedWrite asks what the account may do when msg answers a write kata refused as read-only and the Pane does not know
// the connection is: the daemon may have come back taking none. An ask already out answers for it.
func askAfterRefusedWrite(m *Model, msg Msg) []Cmd {
	if m.ReadOnly || m.accountReads.out || !errors.Is(writeError(msg), ErrWriteRefused) {
		return nil
	}
	return []Cmd{askAccount(m)}
}

// writeError is the failure the answer to a write carries, nil for a message that answers none. A federation answer carries no
// connection, so outcomeOf does not read it.
func writeError(msg Msg) error {
	switch msg := msg.(type) {
	case FederationLeft:
		return msg.Err
	case FederationEnrolled:
		return msg.Err
	case FederationSpokeNamed:
		return msg.Err
	case CrunchStarted:
		return msg.Err
	case CrunchStateSet:
		return msg.Err
	case CrunchSettled:
		return msg.Err
	}
	_, _, err, _ := outcomeOf(msg)
	return err
}

// Refuses says a is a write and the connection is read-only.
func (m Model) Refuses(a Action) bool { return m.ReadOnly && Writes(a) }
