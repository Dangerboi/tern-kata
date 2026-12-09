package model

import (
	"cmp"
	"encoding/base64"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// The pure Board rules: which of kata's four columns an Issue sits in, why an Issue needs attention, and what a move
// between columns changes. They are kata's own rules (its web Board), so the Pane and the web UI place a card alike.

const (
	ColumnOpen       = "open"
	ColumnInProgress = "in-progress"
	ColumnAttention  = "attention"
	ColumnDone       = "done"
)

// BoardColumnOrder is the columns left to right.
var BoardColumnOrder = []string{ColumnOpen, ColumnInProgress, ColumnAttention, ColumnDone}

// ColumnTitle is the heading of a column.
func ColumnTitle(id string) string {
	switch id {
	case ColumnOpen:
		return "Open"
	case ColumnInProgress:
		return "In progress"
	case ColumnAttention:
		return "Needs attention"
	case ColumnDone:
		return "Closed"
	}
	return id
}

const (
	AttentionStuck       = "stuck"
	AttentionNeedsHuman  = "needs-human"
	AttentionRequestKind = "request"
	AttentionNeedsReview = "needs-review"
	// NeedsReviewLabel is the label that asks for a review.
	NeedsReviewLabel = "needs-review"
)

var attentionOrder = []string{AttentionStuck, AttentionNeedsHuman, AttentionRequestKind, AttentionNeedsReview}

var attentionGroupTitles = map[string]string{
	AttentionStuck:       "Stuck",
	AttentionNeedsHuman:  "Needs a human",
	AttentionRequestKind: "Requests",
	AttentionNeedsReview: "Needs review",
}

// AttentionViewer is who is looking: Actor sent the requests that are not theirs to answer, Inbox is the one inbox they read.
// A nil viewer counts every well-formed request; an empty Inbox counts every inbox.
type AttentionViewer struct {
	Actor, Inbox string
	// NoInbox says the viewer has no usable inbox address: no request is for them. Unlike an empty Inbox, which counts every inbox
	// as kata's web UI does for a viewer without an account, it counts none.
	NoInbox bool
}

// AttentionReason is one reason an open Issue needs attention. Kind is stuck, needs-human, request or needs-review; Key is the
// metadata key of a request's notification slot; Message is the agent's message of a stuck or needs-human signal.
type AttentionReason struct{ Kind, Key, Text, Message string }

var base64urlText = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func metadataText(issue Issue, key string) string {
	value, _ := issue.Metadata[key].(string)
	return strings.TrimSpace(value)
}

// AttentionReasons are the reasons an Issue needs attention, in kata's order: stuck or needs-human, then one request per
// notification slot held for the viewer (by key), then the needs-review label. A closed Issue has none.
func AttentionReasons(issue Issue, viewer *AttentionViewer) []AttentionReason {
	if issue.Status != "open" {
		return nil
	}
	var reasons []AttentionReason
	message := metadataText(issue, WorkAttentionMsgKey)
	switch issue.Metadata[WorkAttentionKey] {
	case AttentionStuck:
		reasons = append(reasons, signalReason(AttentionStuck, "Stuck", message))
	case AttentionNeedsHuman:
		reasons = append(reasons, signalReason(AttentionNeedsHuman, "Needs a human", message))
	}
	keys := make([]string, 0, len(issue.Metadata))
	for key := range issue.Metadata {
		if strings.HasPrefix(key, NotificationKeyPrefix) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		if reason, ok := requestReason(key, issue.Metadata[key], viewer); ok {
			reasons = append(reasons, reason)
		}
	}
	if slices.Contains(issue.Labels, NeedsReviewLabel) {
		reasons = append(reasons, AttentionReason{Kind: AttentionNeedsReview, Text: "Needs review"})
	}
	return reasons
}

func signalReason(kind, title, message string) AttentionReason {
	if message == "" {
		return AttentionReason{Kind: kind, Text: title}
	}
	return AttentionReason{Kind: kind, Text: title + ": " + message, Message: message}
}

func requestReason(key string, value any, viewer *AttentionViewer) (AttentionReason, bool) {
	encoded := strings.TrimPrefix(key, NotificationKeyPrefix)
	if !base64urlText.MatchString(encoded) {
		return AttentionReason{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	recipient := strings.TrimSpace(string(raw))
	if err != nil || !utf8.Valid(raw) || recipient == "" {
		return AttentionReason{}, false
	}
	slot, ok := value.(map[string]any)
	if !ok {
		return AttentionReason{}, false
	}
	if viewer != nil && (viewer.NoInbox || viewer.Inbox != "" && recipient != viewer.Inbox) {
		return AttentionReason{}, false
	}
	text := func(name string) string { s, _ := slot[name].(string); return strings.TrimSpace(s) }
	switch text("kind") {
	case "reply", "confirm", "refute", "supersede":
		return AttentionReason{}, false
	}
	message, from, teammate := text("message"), text("from"), text("teammate")
	if message == "" {
		return AttentionReason{}, false
	}
	if viewer != nil && from == viewer.Actor && teammate == "" {
		return AttentionReason{}, false
	}
	line := "Request to " + recipient
	if from != "" {
		line += " from " + from
		if teammate != "" {
			line += "/" + teammate
		}
	}
	return AttentionReason{Kind: AttentionRequestKind, Key: key, Text: line + ": " + message, Message: message}, true
}

// IsClaimed says the Issue has an owner whose claim has not run out at now.
func IsClaimed(issue Issue, now time.Time) bool {
	if issue.Owner == nil || *issue.Owner == "" {
		return false
	}
	return issue.AssignmentExpiresOn == nil || issue.AssignmentExpiresOn.After(now)
}

// ColumnFor is the column an Issue sits in: Done when closed, else Needs attention when it has a reason, else In progress when
// claimed, else Open. A blocked or parked Issue keeps the column its state gives it.
func ColumnFor(issue Issue, now time.Time, viewer *AttentionViewer) string {
	switch {
	case IsClosed(issue):
		return ColumnDone
	case len(AttentionReasons(issue, viewer)) > 0:
		return ColumnAttention
	case IsClaimed(issue, now):
		return ColumnInProgress
	}
	return ColumnOpen
}

// BoardMovePlan is what moving a card changes, applied in the order Reopen, Metadata, RemoveLabels, Claim, Release. A nil
// Metadata value deletes the key. Moving to Done is not a plan: it opens the Close card, so Close is only the plan's mark.
type BoardMovePlan struct {
	Close, Reopen, Claim, Release bool
	Metadata                      map[string]any
	RemoveLabels                  []string
}

// ClearSignals is the plan step that clears an Issue's attention signals for a move to target: the stuck or needs-human signal
// (set to "ok" when the target is In progress, else removed, with its message), every request held for the viewer, and the
// needs-review label. Replies and requests for others stay.
func ClearSignals(issue Issue, target string, viewer *AttentionViewer) BoardMovePlan {
	var plan BoardMovePlan
	set := func(key string, value any) {
		if plan.Metadata == nil {
			plan.Metadata = map[string]any{}
		}
		plan.Metadata[key] = value
	}
	switch issue.Metadata[WorkAttentionKey] {
	case AttentionStuck, AttentionNeedsHuman:
		if target == ColumnInProgress {
			set(WorkAttentionKey, "ok")
		} else {
			set(WorkAttentionKey, nil)
		}
		set(WorkAttentionMsgKey, nil)
	}
	for _, reason := range AttentionReasons(issue, viewer) {
		if reason.Kind == AttentionRequestKind {
			set(reason.Key, nil)
		}
	}
	for _, label := range issue.Labels {
		if label == NeedsReviewLabel {
			plan.RemoveLabels = append(plan.RemoveLabels, label)
		}
	}
	return plan
}

// PlanBoardMove is what moving the Issue's card to the column target changes; ok is false for a move that is not offered: to
// the column it is in, or to Needs attention.
func PlanBoardMove(issue Issue, target string, now time.Time, viewer *AttentionViewer) (BoardMovePlan, bool) {
	from := ColumnFor(issue, now, viewer)
	if from == target || target == ColumnAttention {
		return BoardMovePlan{}, false
	}
	if target == ColumnDone {
		return BoardMovePlan{Close: true}, true
	}
	var plan BoardMovePlan
	switch from {
	case ColumnDone:
		plan.Reopen = true
		reopened := issue
		reopened.Status = "open"
		if len(AttentionReasons(reopened, viewer)) > 0 {
			plan = withClear(plan, ClearSignals(reopened, target, viewer))
		}
	case ColumnAttention:
		plan = withClear(plan, ClearSignals(issue, target, viewer))
	}
	switch {
	case target == ColumnInProgress && !IsClaimed(issue, now):
		plan.Claim = true
	case target == ColumnOpen && issue.Owner != nil && *issue.Owner != "":
		plan.Release = true
	}
	return plan, true
}

func withClear(plan, clear BoardMovePlan) BoardMovePlan {
	plan.Metadata, plan.RemoveLabels = clear.Metadata, clear.RemoveLabels
	return plan
}

// MoveTargets are the columns the Issue's card may move to, in column order.
func MoveTargets(issue Issue, now time.Time, viewer *AttentionViewer) []string {
	var targets []string
	for _, column := range BoardColumnOrder {
		if _, ok := PlanBoardMove(issue, column, now, viewer); ok {
			targets = append(targets, column)
		}
	}
	return targets
}

// AttentionGroup is the Issues whose first reason is Kind.
type AttentionGroup struct {
	Kind, Title string
	Issues      []Issue
}

// AttentionGroups sorts the Issues that have a reason into groups by their first reason, groups in kata's order, each by
// priority, title and uid.
func AttentionGroups(issues []Issue, viewer *AttentionViewer) []AttentionGroup {
	byKind := map[string][]Issue{}
	for _, issue := range issues {
		if reasons := AttentionReasons(issue, viewer); len(reasons) > 0 {
			byKind[reasons[0].Kind] = append(byKind[reasons[0].Kind], issue)
		}
	}
	var groups []AttentionGroup
	for _, kind := range attentionOrder {
		list := byKind[kind]
		if len(list) == 0 {
			continue
		}
		slices.SortStableFunc(list, func(a, b Issue) int {
			return cmp.Or(comparePriority(a, b), cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)), cmp.Compare(a.Title, b.Title), cmp.Compare(a.UID, b.UID))
		})
		groups = append(groups, AttentionGroup{Kind: kind, Title: attentionGroupTitles[kind], Issues: list})
	}
	return groups
}

// comparePriority orders by priority ascending, an Issue with none last.
func comparePriority(a, b Issue) int {
	switch {
	case a.Priority == nil && b.Priority == nil:
		return 0
	case a.Priority == nil:
		return 1
	case b.Priority == nil:
		return -1
	}
	return cmp.Compare(*a.Priority, *b.Priority)
}

// sortOpenCards orders a column's cards: priority ascending (none last), most comments first, most recently updated first.
func sortOpenCards(cards []BoardCard) {
	slices.SortStableFunc(cards, func(a, b BoardCard) int {
		return cmp.Or(comparePriority(a.Issue, b.Issue), cmp.Compare(b.Issue.CommentCount, a.Issue.CommentCount), b.Issue.UpdatedAt.Compare(a.Issue.UpdatedAt))
	})
}

// sortDoneCards orders Done's cards by when they closed (else last updated), newest first.
func sortDoneCards(cards []BoardCard) {
	closed := func(i Issue) time.Time {
		if i.ClosedAt != nil {
			return *i.ClosedAt
		}
		return i.UpdatedAt
	}
	slices.SortStableFunc(cards, func(a, b BoardCard) int { return closed(b.Issue).Compare(closed(a.Issue)) })
}

// AttentionGroupTitle is the heading of the group of attention kind.
func AttentionGroupTitle(kind string) string { return attentionGroupTitles[kind] }

// FirstLine is the first line of text, trimmed.
func FirstLine(text string) string { return firstLine(text) }
