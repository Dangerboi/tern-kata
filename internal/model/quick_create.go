package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// CreateIssueAction is the quick-create modal's send (the window half's [ui.create]): its value is a QuickIssue as JSON. The Pane
// creates the Issue on the daemon without moving anything the user sees, and answers with a toast; a failure keeps the draft in
// the Create card. The act reads no card state, so it works under any open card.
const CreateIssueAction Action = "create-issue"

// QuickIssue is the value of a create-issue act. Key is the idempotency key the modal made when it opened and made again when
// its fields changed, as mintKey does for the Pane's own cards; Priority is 0 to 4, null for none.
type QuickIssue struct {
	Project  string   `json:"project"`
	Title    string   `json:"title"`
	Priority *int64   `json:"priority"`
	Labels   []string `json:"labels"`
	Body     string   `json:"body"`
	Claim    bool     `json:"claim"`
	Key      string   `json:"key"`
}

// quickCreate is the create-issue act: it checks the request, names its Project through the catalog and sends it. Every refusal is
// a toast, since the modal that asked has gone. Before the catalog loads (a Pane the act just started) the request waits for it.
func quickCreate(m Model, value string) (Model, []Cmd) {
	var req QuickIssue
	if err := json.Unmarshal([]byte(value), &req); err != nil {
		return quickRefused(m, "create-issue: unreadable request ("+err.Error()+").")
	}
	if m.Loading && m.Snapshot.Catalog == nil {
		m.parked = append(slices.Clone(m.parked), req)
		return m, nil
	}
	return m.sendQuickCreate(req)
}

// runParkedCreates sends the create-issue acts that waited for the catalog.
func (m Model) runParkedCreates() (Model, []Cmd) {
	parked := m.parked
	m.parked = nil
	var cmds []Cmd
	for _, req := range parked {
		var more []Cmd
		m, more = m.sendQuickCreate(req)
		cmds = append(cmds, more...)
	}
	return m, cmds
}

func quickRefused(m Model, text string) (Model, []Cmd) {
	m, wait := m.raiseToast(Toast{Text: text})
	return m, []Cmd{wait}
}

func (m Model) sendQuickCreate(req QuickIssue) (Model, []Cmd) {
	if m.ReadOnly {
		return quickRefused(m, ReadOnlyRefusal)
	}
	if m.Stale {
		return quickRefused(m, sentenceError(errDraftReadOnly).Error())
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return quickRefused(m, Refused("create", "Issue", "enter a title"))
	}
	if req.Priority != nil && (*req.Priority < 0 || *req.Priority > 4) {
		return quickRefused(m, "create-issue: the priority is 0 to 4, not "+strconv.FormatInt(*req.Priority, 10)+".")
	}
	projectID := int64(0)
	for _, entry := range m.Snapshot.Catalog {
		if entry.Project.Name == req.Project {
			projectID = entry.Project.ID
			break
		}
	}
	if projectID == 0 {
		return quickRefused(m, fmt.Sprintf("kata Project %q not found.", req.Project))
	}
	cmd := CreateIssueCmd{Connection: m.Connection, Workspace: m.Workspace, Actor: m.Actor, ProjectID: projectID, Title: title, Body: req.Body, Labels: splitLabels(strings.Join(req.Labels, ",")), Priority: req.Priority, Claim: req.Claim, Quick: true, Key: req.Key}
	if cmd.Key == "" {
		var keyed Keyed
		m, keyed = m.mintKey(Keyed{}, cmd)
		cmd.Key = keyed.Key
	}
	return m, []Cmd{cmd}
}

// quickCreated is the answer to a create-issue: a toast naming the new Issue with a button that opens it, or the error, with the
// draft kept in the Create card when none is open and the Pane shows a Page.
func quickCreated(m Model, msg IssueCreated) (Model, []Cmd) {
	cmd := *msg.Quick
	if msg.Err != nil {
		return quickFailed(m, cmd, msg.Err)
	}
	name := m.projectName(cmd.ProjectID)
	text := "Created " + name + "#" + msg.ShortID
	if msg.ClaimErr != nil {
		text += ", but claiming it failed: " + strings.TrimSuffix(sentenceError(msg.ClaimErr).Error(), ".")
	}
	m, wait := m.raiseToast(Toast{Text: text + ".", Label: "Open", Ref: name + "/" + msg.ShortID})
	m, cmds := snapshotChanged(m.issueWritten(msg.UID))
	return m, append(cmds, wait)
}

// quickLost is the toast of a create whose text has nowhere to wait (another card is open, or the Pane shows no Page, or the
// catalog never loaded): it names the title and the failure and says the text was not kept.
func quickLost(m Model, title string, failure error) (Model, []Cmd) {
	m, wait := m.raiseToast(Toast{Text: "Could not create " + strconv.Quote(title) + ": " + failure.Error() + " Its text was not kept."})
	return m, []Cmd{wait}
}

// quickParkedFailed answers the creates that waited for a catalog that did not load: none can be sent, and nothing keeps their text.
func quickParkedFailed(m Model, err error) (Model, []Cmd) {
	parked := m.parked
	m.parked = nil
	var cmds []Cmd
	for _, req := range parked {
		var more []Cmd
		m, more = quickLost(m, strings.TrimSpace(req.Title), sentenceError(err))
		cmds = append(cmds, more...)
	}
	return m, cmds
}

func quickFailed(m Model, cmd CreateIssueCmd, err error) (Model, []Cmd) {
	failure := sentenceError(err)
	if m.Create.Open || !slices.Contains(pageModes, m.CurrentMode()) {
		// With no card to list them, the toast itself names what kata matched.
		if refusal, ok := errors.AsType[DuplicateIssue](err); ok {
			failure = m.namingMatches(failure, cmd.ProjectID, refusal.Issues)
		}
		return quickLost(m, cmd.Title, failure)
	}
	card := CreateState{Open: true, Field: CreateFields[0].Name, Title: cmd.Title, Labels: strings.Join(cmd.Labels, ", "), Draft: Draft{DraftBase: DraftBase{ProjectID: cmd.ProjectID}, Editor: NewTextEditor(cmd.Body)}}
	if cmd.Priority != nil {
		card.Priority = strconv.FormatInt(*cmd.Priority, 10)
	}
	if refusal, ok := errors.AsType[DuplicateIssue](err); ok {
		m.refuseCreate(&card, refusal)
	} else {
		card.Err = failure
	}
	// The card sends the same request again, so kata sees the same key for the same text.
	if again, rejected := createRequest(m, card); rejected == nil {
		card.Keyed = Keyed{Key: cmd.Key, sent: again}
	}
	m.Create = card
	text := "Could not create " + strconv.Quote(cmd.Title) + ": " + failure.Error() + " It is in the Create card."
	if cmd.Claim {
		text += " Claim it was not kept."
	}
	m, wait := m.raiseToast(Toast{Text: text})
	return m, []Cmd{wait, LoadFieldLabels{Workspace: m.Workspace, UID: CreateDraftUID, ProjectID: cmd.ProjectID}}
}

// toastMatches is how many matched Issues a duplicate refusal's toast names before it counts the rest.
const toastMatches = 3

// namingMatches is failure followed by the Issues of projectID that kata matched.
func (m Model) namingMatches(failure error, projectID int64, issues []MatchedIssue) error {
	if len(issues) == 0 {
		return failure
	}
	project := m.projectName(projectID)
	names := make([]string, 0, toastMatches+1)
	for _, issue := range issues[:min(len(issues), toastMatches)] {
		names = append(names, m.RefName(project, issue.ShortID)+" ("+issue.Status+") "+strconv.Quote(issue.Title))
	}
	if more := len(issues) - toastMatches; more > 0 {
		names = append(names, "and "+strconv.Itoa(more)+" more")
	}
	return errors.New(failure.Error() + " Matches: " + strings.Join(names, "; ") + ".")
}
