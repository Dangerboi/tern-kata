package model

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// The Workflows Page lists the Pane's Project's kata workflows beside an inspector of the selected one. Like the Board it takes the
// list column and hides the detail column. Its state is WorkflowsState; it is not saved.

const WorkflowDraftUID = "workflow-draft"

type WorkflowsState struct {
	ProjectUID string
	ProjectID  int64
	// List is every workflow the Project has, archived ones included; VisibleWorkflows leaves the archived out unless ShowArchived.
	List         []Workflow
	ShowArchived bool
	Selected     string
	Inspecting   bool
	Loading      bool
	Err          error
	Card         WorkflowCard
	// jobs are the Project's live Cron jobs as last read, to say which use each workflow; jobsReads numbers the read (below zero on
	// the wire, see workflowRead, so no answer to the Jobs Page's reads can be taken for it).
	jobs      []CronJob
	jobsReads Latest
	// runs are the Project's newest Runs as last read, for each workflow's latest and recent runs; runsReads numbers the read the
	// way jobsReads does.
	runs      []Run
	runsReads Latest
	// runsMore is the cursor of the next older page of runs, "" when kata holds no more; runsPages counts the pages read and
	// runsAsked says a page is in flight.
	runsMore  string
	runsPages int
	runsAsked bool
	// readings are the Worker's reading of each stored workflow, by uid, as the last load or save brought it; checkReads numbers
	// the card's asks for the reading of its text.
	readings   map[string]WorkerReading
	checkReads Latest
}

// WorkflowCard is the Workflow card: the form of a new workflow or of one being changed.
type WorkflowCard struct {
	Open bool
	// UID is the workflow being changed, "" for a new one; Name is what the card titles it with.
	UID, Name string
	// Base is the definition_event_uid the form started against; a save is guarded on it.
	Base string
	// Start is the form's snapshot when the card opened, so a card left unchanged closes without asking.
	Start string
	Form  WorkflowForm
	// Conflict is the workflow as it stands now when the save found it changed; the form is kept beside it.
	Conflict       *Workflow
	Saving         bool
	DiscardConfirm bool
	// Err is what stopped the last save: a rule of kata's the form breaks, or the refusal of the write.
	Err error
	// Reading is the Worker's reading of the form as it stands, nil while none has answered or the form is one kata refuses.
	Reading *WorkerReading
	// asked, askedText and askNow track the form the Worker was last asked about, and whether the next ask goes out at once.
	asked     bool
	askedText string
	askNow    bool
}

type WorkflowOp uint8

const (
	WorkflowOpSave WorkflowOp = iota
	WorkflowOpArchive
	WorkflowOpRestore
)

// verb is the op in the word a Notice names it by.
func (op WorkflowOp) verb() string {
	switch op {
	case WorkflowOpArchive:
		return "archive"
	case WorkflowOpRestore:
		return "restore"
	}
	return "save"
}

// workflowOpVerb is the verb of the archive or restore the state keys ask for.
func workflowOpVerb(restore bool) string {
	if restore {
		return WorkflowOpRestore.verb()
	}
	return WorkflowOpArchive.verb()
}

type LoadWorkflows struct {
	Workspace  string
	ProjectID  int64
	ProjectUID string
}

func (LoadWorkflows) cmd() {}

type WorkflowsLoaded struct {
	ProjectUID string
	Workflows  []Workflow
	// Readings are the Worker's reading of each workflow by uid, as the gateway filled them in.
	Readings map[string]WorkerReading
	Err      error
}

func (WorkflowsLoaded) msg() {}

// SaveWorkflow creates a workflow (UID "") or replaces one, guarded on Expected, the definition_event_uid the text started
// against. Definition is the checked definition as JSON.
type SaveWorkflow struct {
	// Connection is the daemon connection the write was asked on; the Gateway does not send it once another daemon is installed.
	Connection                                                    int
	Workspace, Actor, ProjectUID, UID, Expected, Name, Definition string
	ProjectID                                                     int64
}

func (SaveWorkflow) cmd() {}

// ArchiveWorkflow archives the workflow, guarded on Expected. Kata refuses while a live job uses it.
type ArchiveWorkflow struct {
	// Connection is the daemon connection the write was asked on; the Gateway does not send it once another daemon is installed.
	Connection                                        int
	Workspace, Actor, ProjectUID, UID, Name, Expected string
	ProjectID                                         int64
}

func (ArchiveWorkflow) cmd() {}

type RestoreWorkflow struct {
	// Connection is the daemon connection the write was asked on; the Gateway does not send it once another daemon is installed.
	Connection                                        int
	Workspace, Actor, ProjectUID, UID, Name, Expected string
	ProjectID                                         int64
}

func (RestoreWorkflow) cmd() {}

// WorkflowWritten answers a save, an archive or a restore. Workflow is the workflow as written. Current, with no Workflow, says the
// guard refused: nothing was written and Current is the workflow as it stands now.
type WorkflowWritten struct {
	ProjectUID string
	Op         WorkflowOp
	UID        string
	Name       string // the workflow's name as the command knew it, for saying which one a failed write was for
	Workflow   *Workflow
	Current    *Workflow
	// Reading is the Worker's reading of the Workflow a write stored, or of Current when the guard refused.
	Reading *WorkerReading
	Err     error
	// Connection is the connection the write was asked on; an answer from an older one is dropped. NotSent says the Gateway never
	// sent it because the Pane had switched daemons since.
	Connection int
	NotSent    bool
}

func (WorkflowWritten) msg() {}

func (m Model) OnWorkflows() bool { return m.Page == PageWorkflows }

// VisibleWorkflows is the list the Page draws: the live workflows, and the archived ones too once they are asked for, those the
// search leaves.
func (m Model) VisibleWorkflows() []Workflow {
	w := m.Workflows
	list := w.List
	if !w.ShowArchived {
		list = slices.DeleteFunc(slices.Clone(list), func(x Workflow) bool { return x.Archived })
	}
	if !m.searchingPage(PageWorkflows) {
		return list
	}
	return slices.DeleteFunc(slices.Clone(list), func(x Workflow) bool { return !m.matchesSearch(m.workflowSearchWords(x)...) })
}

// WorkflowJobs are the live Cron jobs that run the workflow with uid: those whose action names it. They are what keeps kata from
// archiving it. Empty until the Page's read of the Project's jobs answers.
func (m Model) WorkflowJobs(uid string) []CronJob {
	var jobs []CronJob
	for _, j := range m.Workflows.jobs {
		if !j.Archived() && j.Definition.Action.WorkflowUID == uid {
			jobs = append(jobs, j)
		}
	}
	return jobs
}

const WorkflowRunsShown = 5

// workflowRunPagesMax bounds how many pages of the Project's Runs the Page reads to find each workflow's runs.
const workflowRunPagesMax = 10

// WorkflowRuns are the Runs of the workflow with uid among the Project's Runs the Page read, newest first. Kata lists no Runs
// by workflow, so the Page reads older pages of the Project's Runs until every workflow has its latest Run and the selected one
// the runs its inspector lists, up to workflowRunPagesMax pages; a workflow whose last Run is older than that has none here.
func (m Model) WorkflowRuns(uid string) []Run {
	var runs []Run
	for _, r := range m.Workflows.runs {
		if r.WorkflowUID == uid {
			runs = append(runs, r)
		}
	}
	return runs
}

func (m Model) LatestWorkflowRun(uid string) (Run, bool) {
	runs := m.WorkflowRuns(uid)
	if len(runs) == 0 {
		return Run{}, false
	}
	return runs[0], true
}

func (m Model) SelectedWorkflow() (Workflow, bool) {
	for _, w := range m.VisibleWorkflows() {
		if w.UID == m.Workflows.Selected {
			return w, true
		}
	}
	return Workflow{}, false
}

// collectionProjectID is the numeric id of the Project the current Project Collection shows, 0 when the Pane has not read it.
func (m Model) collectionProjectID() int64 {
	uid := m.Collection.ProjectUID
	if uid == m.Project.UID && m.Project.ID != 0 {
		return m.Project.ID
	}
	if entry, ok := CatalogEntry(m.Snapshot, uid); ok {
		return entry.Project.ID
	}
	return 0
}

// enterWorkflows is the Workflows Page's own work on entry (see switchPage): the Project's workflows are read again each time, and the ones held stay on
// screen until they answer.
func enterWorkflows(m Model) (Model, []Cmd) {
	w := &m.Workflows
	w.ProjectID = m.collectionProjectID()
	if w.ProjectID == 0 {
		w.Err = errors.New("kata has not told this Pane the Project's id yet; open the Page again in a moment.")
		return m, nil
	}
	w.Err = nil
	w.Loading = true
	w.runsMore, w.runsPages, w.runsAsked = "", 0, true
	return m, []Cmd{
		LoadWorkflows{Workspace: m.Workspace, ProjectID: w.ProjectID, ProjectUID: w.ProjectUID},
		LoadJobs{Workspace: m.Workspace, ProjectID: w.ProjectID, Request: workflowRead(w.jobsReads.Ask())},
		LoadRuns{Workspace: m.Workspace, ProjectID: w.ProjectID, Request: workflowRead(w.runsReads.Ask())}}
}

// settleWorkflowRuns reads the next older page of the Project's Runs while a workflow still lacks its latest Run or the selected
// one the runs the inspector lists, and kata holds older Runs.
func (m Model) settleWorkflowRuns() (Model, []Cmd) {
	w := &m.Workflows
	if m.Page != PageWorkflows || w.runsAsked || w.runsMore == "" || w.runsPages >= workflowRunPagesMax || w.ProjectID == 0 {
		return m, nil
	}
	missing := slices.ContainsFunc(w.List, func(x Workflow) bool { return !x.Archived && len(m.WorkflowRuns(x.UID)) == 0 })
	if sel, ok := m.SelectedWorkflow(); ok && len(m.WorkflowRuns(sel.UID)) < WorkflowRunsShown {
		missing = true
	}
	if !missing {
		return m, nil
	}
	w.runsAsked = true
	return m, []Cmd{LoadRuns{Workspace: m.Workspace, ProjectID: w.ProjectID, Before: w.runsMore, Request: workflowRead(w.runsReads.Newest())}}
}

func clearWorkflows(m Model) Model {
	m.Workflows.Inspecting = false
	m.Workflows.Loading = false
	return m
}

// settleWorkflows ends the Page when the Pane no longer shows its Project or the list lost focus to the Menu.
func (m Model) settleWorkflows() Model {
	if m.Page != PageWorkflows {
		return m
	}
	if !m.Collection.IsProject() || m.Collection.ProjectUID != m.Workflows.ProjectUID || m.Focus != ColumnList {
		return m.leavePage()
	}
	return m
}

// selectWorkflow keeps the selection on a workflow the list shows: the one selected, else the one now at the old row, else the last.
func (m Model) selectWorkflow(row int) Model {
	visible := m.VisibleWorkflows()
	if len(visible) == 0 {
		m.Workflows.Selected = ""
		return m
	}
	if _, ok := m.SelectedWorkflow(); ok {
		return m
	}
	m.Workflows.Selected = visible[max(0, min(row, len(visible)-1))].UID
	return m
}

func (m Model) selectedRow() int {
	return slices.IndexFunc(m.VisibleWorkflows(), func(w Workflow) bool { return w.UID == m.Workflows.Selected })
}

func moveWorkflow(m Model, action Action) Model {
	moveSelected(m.VisibleWorkflows(), func(w Workflow) string { return w.UID }, &m.Workflows.Selected, max(m.Rows-2, 1), action)
	return m
}

// inspectWorkflow is enter on the Page. A wide Pane always shows the selected workflow beside the list, so only a narrow one has
// an inspector to open in place of the list.
func inspectWorkflow(m Model) Model {
	if _, ok := m.SelectedWorkflow(); ok && m.Cols < SideBySideCols {
		m.Workflows.Inspecting = true
	}
	return m
}

// workflowsBack is esc on the Page: it closes the inspector, and with none open ends the search, else goes to the Menu.
func workflowsBack(m Model) (Model, []Cmd) {
	if m.innerEscOpen() {
		m.Workflows.Inspecting = false
		return m, nil
	}
	return pageSearchEscape(m)
}

// workflowsEscLabel is the footer's word for esc: back while the inspector is open to close, else the Menu it opens.
func workflowsEscLabel(m Model) string {
	if m.innerEscOpen() {
		return "back"
	}
	return "Menu"
}

// backWithoutMenu is backspace on a surface where esc opens the Menu: it goes back across Projects when esc would, and otherwise
// does nothing, as kata tui binds backspace to going back and never to the Menu.
func backWithoutMenu(m Model) (Model, []Cmd) {
	if m.Focus == ColumnList {
		if back, cmds, ok := m.backAcross(); ok {
			return back, cmds
		}
	}
	return m, nil
}

// workflowsBackspace is backspace on the Page: it closes the inspector, and with none open goes back across Projects when esc would.
func workflowsBackspace(m Model) (Model, []Cmd) {
	if m.innerEscOpen() {
		m.Workflows.Inspecting = false
		return m, nil
	}
	return backWithoutMenu(m)
}

func toggleArchivedWorkflows(m Model) Model {
	return m.keepingWorkflowSelection(func(m Model) Model {
		m.Workflows.ShowArchived = !m.Workflows.ShowArchived
		return m
	})
}

// keepingWorkflowSelection applies a change to the workflow lists and then keeps the selection on a workflow the list shows.
func (m Model) keepingWorkflowSelection(change func(Model) Model) Model {
	row := m.selectedRow()
	return change(m).selectWorkflow(row)
}

func newWorkflow(m Model) Model {
	if m.Workflows.ProjectID == 0 {
		return m
	}
	form := blankWorkflowForm()
	m.Workflows.Card = WorkflowCard{Open: true, Start: form.snapshot(), Form: form, askNow: true}
	return m
}

func editWorkflow(m Model) Model {
	w, ok := m.SelectedWorkflow()
	switch {
	case !ok:
	case w.Archived:
		m = m.fail(Refused("edit", fmt.Sprintf("%q", w.Name), "it is archived; restore it first"))
	default:
		form := newWorkflowForm(w)
		m.Workflows.Card = WorkflowCard{Open: true, UID: w.UID, Name: w.Name, Base: w.EventUID, Start: form.snapshot(), Form: form, askNow: true}
	}
	return m
}

// changeWorkflowState is `x` and `r`: archive the selected workflow, or restore it, guarded on the version on screen.
func changeWorkflowState(restore bool) func(Model) (Model, []Cmd) {
	return func(m Model) (Model, []Cmd) {
		w, ok := m.SelectedWorkflow()
		switch {
		case !ok:
			return m, nil
		case m.Stale:
			m = m.fail(Cannot(workflowOpVerb(restore), "the workflow", ErrDisconnected))
			return m, nil
		case restore && !w.Archived:
			m = m.fail(Refused("restore", fmt.Sprintf("%q", w.Name), "it is not archived"))
			return m, nil
		case !restore && w.Archived:
			m = m.fail(Refused("archive", fmt.Sprintf("%q", w.Name), "it is already archived"))
			return m, nil
		}
		s := m.Workflows
		if restore {
			return m, []Cmd{RestoreWorkflow{Connection: m.Connection, Workspace: m.Workspace, Actor: m.Actor, ProjectID: s.ProjectID, ProjectUID: s.ProjectUID, UID: w.UID, Name: w.Name, Expected: w.EventUID}}
		}
		return m, []Cmd{ArchiveWorkflow{Connection: m.Connection, Workspace: m.Workspace, Actor: m.Actor, ProjectID: s.ProjectID, ProjectUID: s.ProjectUID, UID: w.UID, Name: w.Name, Expected: w.EventUID}}
	}
}

func (s WorkflowsState) withWorkflow(w Workflow) WorkflowsState {
	list := slices.Clone(s.List)
	if i := slices.IndexFunc(list, func(x Workflow) bool { return x.UID == w.UID }); i >= 0 {
		list[i] = w
	} else {
		list = append(list, w)
	}
	slices.SortStableFunc(list, func(a, b Workflow) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.UID, b.UID)) })
	s.List = list
	return s
}

func withReading(readings map[string]WorkerReading, uid string, reading WorkerReading) map[string]WorkerReading {
	out := make(map[string]WorkerReading, len(readings)+1)
	maps.Copy(out, readings)
	out[uid] = reading
	return out
}

// readingOf keeps the reading that came with a stored version of the workflow, and drops the old one when none came.
func readingOf(readings map[string]WorkerReading, uid string, reading *WorkerReading) map[string]WorkerReading {
	if reading == nil {
		out := maps.Clone(readings)
		delete(out, uid)
		return out
	}
	return withReading(readings, uid, *reading)
}

func updateWorkflows(m Model, msg Msg) (Model, []Cmd, bool) {
	switch msg := msg.(type) {
	case WorkflowsLoaded:
		if msg.ProjectUID != m.Workflows.ProjectUID {
			return m, nil, true
		}
		m.Workflows.Loading, m.Workflows.Err = false, msg.Err
		if msg.Err == nil {
			m = m.keepingWorkflowSelection(func(m Model) Model {
				m.Workflows.List = msg.Workflows
				m.Workflows.readings = msg.Readings
				return m
			})
		}
		return m, nil, true
	case WorkflowWritten:
		return workflowWritten(m, msg), nil, true
	case WorkflowTextRead:
		return workflowTextRead(m, msg), nil, true
	case JobsLoaded:
		if msg.Request >= 0 || !m.Workflows.jobsReads.IsCurrent(workflowRead(msg.Request)) {
			return m, nil, false
		}
		if msg.Err == nil && !msg.ProjectArchived {
			m = m.keepingWorkflowSelection(func(m Model) Model {
				m.Workflows.jobs = msg.Jobs
				return m
			})
		}
		return m, nil, true
	case RunsLoaded:
		if msg.Request >= 0 || !m.Workflows.runsReads.IsCurrent(workflowRead(msg.Request)) {
			return m, nil, false
		}
		m.Workflows.runsAsked = false
		if msg.Err == nil && !msg.ProjectArchived {
			m = m.keepingWorkflowSelection(func(m Model) Model {
				if msg.Before == "" {
					m.Workflows.runs, m.Workflows.runsPages = msg.Runs, 1
				} else {
					m.Workflows.runs = append(slices.Clone(m.Workflows.runs), msg.Runs...)
					m.Workflows.runsPages++
				}
				m.Workflows.runsMore = msg.NextBefore
				return m
			})
		} else {
			m.Workflows.runsMore = ""
		}
		return m, nil, true
	case WorkflowSelectMsg:
		if slices.ContainsFunc(m.VisibleWorkflows(), func(w Workflow) bool { return w.UID == msg.UID }) {
			m.Workflows.Selected = msg.UID
		}
		return m, nil, true
	case WorkflowOpenMsg:
		if m.CurrentMode() == ModeWorkflows && slices.ContainsFunc(m.VisibleWorkflows(), func(w Workflow) bool { return w.UID == msg.UID }) {
			m.Workflows.Selected = msg.UID
			m = inspectWorkflow(m)
		}
		return m, nil, true
	case DraftEditorClosed:
		if msg.UID != WorkflowDraftUID {
			return m, nil, false
		}
		if c := &m.Workflows.Card; c.Open {
			c.askNow = true
			if msg.Err != nil {
				c.Err = errors.New(Cannot("read", "the editor's text", msg.Err))
			} else if w, err := decodeWorkflowText(normalizeLineBreaks(msg.Text)); err != nil {
				c.Err = errors.New(Cannot("read", "the editor's text", err))
			} else {
				c.Err = nil
				at, field := c.Form.At, c.Form.Field
				c.Form = newWorkflowForm(w)
				c.Form.At, c.Form.Field = at, field
				c.Form.current()
			}
		}
		return m, nil, true
	}
	return m, nil, false
}

func workflowWritten(m Model, msg WorkflowWritten) Model {
	row := m.selectedRow()
	card := &m.Workflows.Card
	saving := msg.Op == WorkflowOpSave && card.Open && card.Saving
	if saving {
		card.Saving = false
	}
	if msg.ProjectUID != m.Workflows.ProjectUID {
		if saving && msg.Err == nil {
			*card = WorkflowCard{}
		}
		if msg.Err != nil {
			name := cmp.Or(msg.Name, msg.UID)
			m = m.fail(Cannot("save", fmt.Sprintf("workflow %q", name), msg.Err))
		}
		return m
	}
	switch {
	case msg.Err != nil && saving:
		card.Err = errors.New(Cannot("save", "the workflow", msg.Err))
	case msg.Err != nil:
		m = m.fail(Cannot(msg.Op.verb(), fmt.Sprintf("%q", cmp.Or(msg.Name, msg.UID)), msg.Err))
	case msg.Workflow == nil && msg.Current != nil:
		if saving {
			card.Conflict, card.Err = msg.Current, nil
			m.Workflows.readings = readingOf(m.Workflows.readings, msg.Current.UID, msg.Reading)
			return m
		}
		m.Workflows = m.Workflows.withWorkflow(*msg.Current)
		m.Workflows.readings = readingOf(m.Workflows.readings, msg.Current.UID, msg.Reading)
		m = m.fail(Refused(msg.Op.verb(), fmt.Sprintf("%q", msg.Current.Name), "it changed since you opened it"))
		return m.selectWorkflow(row)
	case msg.Workflow != nil:
		m.Workflows = m.Workflows.withWorkflow(*msg.Workflow)
		if msg.Reading != nil {
			m.Workflows.readings = withReading(m.Workflows.readings, msg.Workflow.UID, *msg.Reading)
		}
		if saving {
			m.Workflows.Card = WorkflowCard{}
			m.Workflows.Selected = msg.Workflow.UID
		}
		return m.selectWorkflow(row)
	}
	return m
}

// workflowCardKey is the Workflow card's key handler: the form's own keys for save, cancel, the editor and the steps, the typing
// of the focused field, and Keep mine and Discard mine once a save found the workflow changed.
func workflowCardKey(m Model, msg KeyMsg) (Model, []Cmd) {
	c := m.Workflows.Card
	if c.Saving {
		return m, nil
	}
	binding, ok := LookupBindingForMode(msg.Chord, m.CurrentMode())
	switch {
	case c.Conflict != nil:
		switch {
		case ok && binding.Action == OverwriteDraft && c.Conflict.Archived:
			// kata would save onto the tombstone and restore it.
			m = m.fail(Refused("overwrite", fmt.Sprintf("%q", c.Conflict.Name), "it was archived since you opened it"))
			return m, nil
		case ok && binding.Action == OverwriteDraft:
			c.Base, c.Conflict = c.Conflict.EventUID, nil
			m.Workflows.Card = c
			return saveWorkflowCard(m)
		case ok && binding.Action == DiscardDraft:
			m.Workflows = m.Workflows.withWorkflow(*c.Conflict)
			m.Workflows.Card = WorkflowCard{}
			return m.selectWorkflow(0), nil
		}
		return m, nil
	case c.DiscardConfirm:
		switch {
		case ok && binding.Action == DiscardDraft:
			m.Workflows.Card = WorkflowCard{}
		case ok && binding.Action == KeepDraft:
			m.Workflows.Card.DiscardConfirm = false
		}
		return m, nil
	}
	if ok {
		switch binding.Action {
		case SaveDraftAction:
			return saveWorkflowCard(m)
		case CancelDraft:
			if c.Form.snapshot() == c.Start {
				m.Workflows.Card = WorkflowCard{}
			} else {
				m.Workflows.Card.DiscardConfirm = true
			}
			return m, nil
		case ExternalEditorAction:
			return m, []Cmd{OpenDraftEditor{UID: WorkflowDraftUID, Text: c.Form.JSON(), Suffix: ".json"}}
		}
		if next, taken := workflowStepKey(m, binding.Action); taken {
			return next, nil
		}
	}
	f := &m.Workflows.Card.Form
	switch {
	case f.Field == WorkflowFieldBody:
		if step := f.current(); step != nil {
			b, bound := LookupBindingForMode(msg.Chord, ModeEditor)
			step.Body = editorKey(step.Body, b, bound, msg)
			m.Workflows.Card.Err = nil
		}
	case !workflowTable.typeKey(&m, binding, ok, msg) && typedText(msg) == " ":
		// A choice has no text to type a space into: it moves on, as it does in the other cards.
		workflowTable.stepFocused(&m, false)
	}
	return m, nil
}

// saveWorkflowCard checks the form against kata's rules and, when it passes, sends it. A form that fails stays in the card with
// the problem named.
func saveWorkflowCard(m Model) (Model, []Cmd) {
	c := &m.Workflows.Card
	if m.Stale {
		c.Err = errors.New(Cannot("save", "the workflow", errDraftReadOnly))
		return m, nil
	}
	doc, err := c.Form.document()
	if err != nil {
		c.Err = errors.New(Cannot("save", "the workflow", err))
		return m, nil
	}
	c.Saving, c.Err = true, nil
	s := m.Workflows
	return m, []Cmd{SaveWorkflow{Connection: m.Connection, Workspace: m.Workspace, Actor: m.Actor, ProjectID: s.ProjectID, ProjectUID: s.ProjectUID, UID: c.UID, Expected: c.Base, Name: doc.Name, Definition: doc.Definition}}
}

var workflowModes = []Mode{ModeWorkflows}

func workflowActions() []actionEntry {
	return []actionEntry{
		{action: OpenWorkflow, modes: workflowModes, keys: keys("enter", "enter"), help: "steps", footer: workflowModes, sheet: []sheetLine{{sheetWorkflows, 3, "Show the steps"}}, handle: pure(inspectWorkflow), when: func(m Model) bool { return m.Cols < SideBySideCols }},
		{action: NewWorkflow, modes: workflowModes, keys: keys("n", "n"), help: "new", footer: workflowModes, sheet: []sheetLine{{sheetWorkflows, 4, "New workflow"}}, handle: pure(newWorkflow)},
		{action: EditWorkflow, modes: workflowModes, keys: keys("e", "e"), help: "edit", footer: workflowModes, sheet: []sheetLine{{sheetWorkflows, 5, "Edit the workflow"}}, handle: pure(editWorkflow)},
		{action: ArchiveWorkflowAction, modes: workflowModes, keys: keys("x", "x"), help: "archive", footer: workflowModes, sheet: []sheetLine{{sheetWorkflows, 6, "Archive the workflow"}}, handle: changeWorkflowState(false)},
		{action: RestoreWorkflowAction, modes: workflowModes, keys: keys("r", "r"), help: "restore", footer: workflowModes, sheet: []sheetLine{{sheetWorkflows, 7, "Restore the workflow"}}, handle: changeWorkflowState(true)},
		{action: ToggleArchivedWorkflows, modes: workflowModes, keys: keys("a", "a"), help: "archived", footer: workflowModes, sheet: []sheetLine{{sheetWorkflows, 8, "Show or hide archived workflows"}}, handle: pure(toggleArchivedWorkflows)},
		{action: DrillOut, modes: workflowModes, keys: keys("escape", "esc"), help: "back", footerLabel: workflowsEscLabel, footer: workflowModes, sheet: []sheetLine{{sheetWorkflows, 9, "Close the steps, end the search, or go to the Menu"}}, handle: workflowsBack},
		{action: DrillOut, modes: workflowModes, keys: keys("backspace", "⌫"), help: "back", handle: workflowsBackspace},
	}
}

type WorkflowSelectMsg struct{ UID string }

func (WorkflowSelectMsg) msg() {}

type WorkflowOpenMsg struct{ UID string }

func (WorkflowOpenMsg) msg() {}

// workflowRead is the number a read of the Workflows Page carries on the wire: below zero, so that the Jobs and Runs Pages, whose
// numbers count up from zero, never take its answer for theirs. It is its own inverse.
func workflowRead(n int64) int64 { return -1 - n }
