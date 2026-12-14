package model

import "time"

// IssueDetailData is what the Issue detail shows of one Issue: the Issue, its comments, history (newest first) and links.
// The Daemon gateway translates it from kata's wire shapes and keeps the field names and types of the fields tern-kata uses.
type IssueDetailData struct {
	Issue    *Issue
	Comments []Comment
	History  []Event
	Links    []Link
	// Recurrence is the Issue's recurrence, Stopped once kata no longer lists it; nil when the Issue does not recur or the daemon
	// withholds recurrences from this access.
	Recurrence *Recurrence
	// AttachmentsOff says the daemon has no Docbank configured, so no Attachment can be added or opened.
	AttachmentsOff bool
	// Successor is the Issue a duplicate or superseded close names, as kata resolves it for this access (API 0.121.0); nil
	// when the close names none, the access cannot read it, or the daemon is older.
	Successor *Successor
}

// Successor is an Issue a close names as the one that replaces the closed Issue.
type Successor struct {
	RelationshipRef
	Title string
}

type Comment struct {
	UID         string
	Author      string
	Attribution Attribution
	Body        string
	CreatedAt   time.Time
	ReplyKind   *string
	Reply       *CommentLink
	Backlinks   []CommentLink
}

type CommentLink struct {
	UID          *string
	Kind         string
	Author       *string
	IssueUID     *string
	IssueShortID *string
	ProjectUID   *string
	// Handle, Teammate and Status describe the linked comment as kata gives it; CreatedAt orders replies and EditedAt is set once
	// it was edited. TargetEdited says the comment this link answers (or is answered by) changed after the reply.
	Handle, Teammate, Status *string
	CreatedAt                time.Time
	EditedAt                 *time.Time
	TargetEdited             bool
}

// Event is one history event; Payload is kata's JSON text of it, which historyRow turns into a sentence.
type Event struct {
	UID                 string
	Type                string
	Actor               string
	CreatedAt           time.Time
	Payload             string
	ProjectName         string
	RelatedIssueUID     *string
	RelatedIssueShortID *string
	// IssueUID and IssueShortID are the Issue the event happened to: the shown Issue, or one related to it (a child that was
	// linked to it).
	IssueUID, IssueShortID string
}

// Link is one Link touching the Issue, with both ends. FromStatus and ToStatus are the ends' statuses: a parent Link's FromStatus is its child's.
type Link struct {
	ID              int64
	Type            string
	FromIssueUID    string
	FromQualifiedID string
	FromStatus      string
	ToIssueUID      string
	ToQualifiedID   string
	ToStatus        string
	// FromTitle and ToTitle are the ends' titles when the data layer could read them; empty otherwise.
	FromTitle, ToTitle string
}
