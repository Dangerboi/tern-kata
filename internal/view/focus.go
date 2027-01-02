package view

import (
	"strconv"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// listNodes is the table of Page list nodes: the node a Page's list scrolls and the node of its selected row. A Page whose list
// is not here (Issues, Board, Workflows) uses the Issue list's node.
var listNodes = map[model.ListNode]struct {
	id  string
	row func(model.Model) string
}{
	model.ListNodeJobs:      {JobListID, func(m model.Model) string { return selectedItem(JobListID, m.Jobs.Selected) }},
	model.ListNodeWorkflows: {WorkflowListID, func(m model.Model) string { return "" }},
	model.ListNodeCredentials: {CredentialListID, func(m model.Model) string {
		if c := m.SelectedCredential(); c != nil {
			return itemID(CredentialListID, strconv.FormatInt(c.ID, 10))
		}
		return ""
	}},
	model.ListNodeFederation: {FederationListID, func(m model.Model) string {
		if m.FederationChoosing() {
			if _, n := m.Position(); n > 0 {
				return FederationChoiceID(m.FederationChoiceCursor())
			}
			return ""
		}
		if s := m.SelectedSpoke(); s != nil {
			return itemID(FederationListID, s.ProjectName)
		}
		return ""
	}},
	model.ListNodeConfig: {ConfigListID, func(m model.Model) string {
		if f := m.SelectedConfigFile(); f != nil {
			return ConfigFileID(f.Key)
		}
		return ""
	}},
	model.ListNodeDaemons:   {DaemonListID, func(model.Model) string { return "" }}, // the Table keeps its own Selected row
	model.ListNodeRuns:      {RunListID, func(m model.Model) string { return selectedItem(RunListID, m.Runs.Selected) }},
	model.ListNodeAttention: {AttentionListID, func(m model.Model) string { return selectedItem(AttentionListID, m.Attention.Selected) }},
	model.ListNodeCrunch: {CrunchPageListID, func(m model.Model) string {
		q, _ := m.SelectedCrunchQuestion()
		return selectedItem(CrunchPageListID, q.ID)
	}},
}

func TextFocusID(m model.Model) string {
	if card, field, ok := m.TextCaret(); ok {
		return FieldID(card, field)
	}
	if m.TopCard() == model.NoCard && m.SearchInputFocused() {
		return SearchID
	}
	return ""
}

// ScrollTarget is the node a scroll of column c goes to: the current Page's list node, the detail content or the Menu. It is ""
// when the column is not drawn, or the detail column draws no scroller (a placeholder or an error line); a column drawn again
// later starts at its top, so a dropped scroll loses nothing.
func ScrollTarget(m model.Model, c model.Column) string {
	if !m.Shows(c) {
		return ""
	}
	switch c {
	case model.ColumnCollections:
		return CollectionsID
	case model.ColumnDetail:
		if !m.DetailDrawn() {
			return ""
		}
		return DetailContentID
	}
	if node, ok := listNodes[m.ListNode()]; ok {
		return node.id
	}
	if m.BoardShown() {
		// Each column scrolls inside its own column; the Board has no one list node.
		return ""
	}
	return IssueListID
}

// ActivityRevealID is the node to reveal after an Activity tab switch, "" unless the Issue detail with its tabs is drawn: the
// Jobs and Runs Pages draw an inspector in the detail column instead.
func ActivityRevealID(m model.Model) string {
	if m.OnJobs() || m.OnRuns() || !m.DetailDrawn() {
		return ""
	}
	return ActivityTabsID
}

// SelectionRevealID is the node to reveal after msg moved the selection from previous, "" when none is. A reveal is sent only when
// the list is focused, drawn, settled and the selection changed; not on a click on a row, which Tern has already put under the
// pointer, and not for the answer to a read of the jobs, the Runs the credentials, the daemon catalog or the federation status, whose new cards are unknown to Tern until the next render.
func SelectionRevealID(m model.Model, msg model.Msg, previous string) string {
	if rowClick(msg) || listRead(msg) || m.Loading || m.Focus != model.ColumnList || !m.Shows(model.ColumnList) {
		return ""
	}
	if m.CurrentSelection() == "" || m.CurrentSelection() == previous {
		return ""
	}
	return SelectedRowID(m)
}

func listRead(msg model.Msg) bool {
	switch msg.(type) {
	case model.JobsLoaded, model.RunsLoaded, model.AttentionLoaded, model.CredentialsLoaded, model.DaemonsLoaded, model.ConfigFilesLoaded, model.FederationLoaded, model.FederationHubsLoaded, model.FederationHubProjectsLoaded,
		model.FederationBrowsed, model.CrunchLoaded:
		return true
	}
	return false
}

func rowClick(msg model.Msg) bool {
	switch msg := msg.(type) {
	case model.SelectMsg, model.JobSelectMsg, model.RunSelectMsg, model.AttentionSelectMsg, model.CrunchQuestionSelectMsg:
		return true
	case model.ActionMsg:
		return msg.Action == model.ToggleExpansion
	}
	return false
}

// ExpectedUnknownID reports whether id is a node that can disappear between a queued focus, reveal, scroll or set op and the
// next render, so that Tern's "unknown id" answer for it is expected. A select's control (CloseSelectMenu) goes with its card.
func ExpectedUnknownID(id string) bool {
	if _, _, ok := FieldFromID(id); ok || id == SearchID {
		return true
	}
	if _, ok := controlField(id); ok {
		return true
	}
	if IsIssueID(id) || IsBoardCardID(id) {
		return true
	}
	// Changing a field or closing the card takes its preview away.
	switch line, _ := strings.CutPrefix(id, LayerID(model.CardCrunch)+"."); line {
	case "merging", "nothing", "list", "below":
		return true
	}
	// The tab names go when the detail turns to loading another Issue before Tern runs the tab switch's reveal.
	return id == ActivityTabsID
}
