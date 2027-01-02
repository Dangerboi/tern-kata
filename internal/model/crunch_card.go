package model

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// The Crunch card is the Pane's way into a Crunch run over a Project, the one shown unless another is chosen. With no run it holds the run's options, where the
// lead goes and a preview of what would be worked; with one it shows how far the run is and offers to pause, continue or stop it
// and to go to its lead. The record it shows is the one the Pane last read with DriveCrunch or got back from a start or a change.

const (
	ModeCrunch     Mode = "crunch"
	ModeCrunchRun  Mode = "crunch-run"
	ModeCrunchStop Mode = "crunch-stop"
)

const (
	OpenCrunchCard Action = "open-crunch"

	CrunchCardSplit      Action = "crunch-split"
	CrunchCardTab        Action = "crunch-tab"
	CrunchCardBackground Action = "crunch-background"
	CrunchCardPreview    Action = "crunch-preview"
	CrunchCardComplete   Action = "crunch-complete"
	CrunchCardCancel     Action = "crunch-cancel"

	// CrunchCardPause pauses a running run, and continues a paused one whose lead is still there.
	CrunchCardPause              Action = "crunch-pause"
	CrunchCardContinueSplit      Action = "crunch-continue-split"
	CrunchCardContinueTab        Action = "crunch-continue-tab"
	CrunchCardContinueBackground Action = "crunch-continue-background"
	CrunchCardStop               Action = "crunch-stop"
	CrunchCardGo                 Action = "crunch-go"
	CrunchCardStopConfirm        Action = "crunch-stop-confirm"
	CrunchCardStopKeep           Action = "crunch-stop-keep"
)

const (
	CrunchCardLabel    Field = "label"
	CrunchCardProject  Field = "project"
	CrunchCardPriority Field = "priority"
	CrunchCardAll      Field = "all"
	CrunchCardLimit    Field = "limit"
	CrunchCardParallel Field = "parallel"
	CrunchCardVerify   Field = "verify"
	CrunchCardFull     Field = "full-agents"
	CrunchCardPR       Field = "pr"
	CrunchCardMerge    Field = "merge"
)

// CrunchCardTitle names the card, its button and its Menu row.
const CrunchCardTitle = "Crunch"

// Why a button of the card is off.
const (
	CrunchNoProjectReason = "Choose a Project first."
	CrunchNoSplitReason   = "A split needs a Pane inside Tern."
	CrunchSendingReason   = "The last change is still being sent."
	CrunchLeadGoneReason  = "The lead is gone."
	CrunchStoppingReason  = "The run is stopping already."
	CrunchNoRunReason     = "This Project has no Crunch run."
)

var crunchPriorityLabels = []string{"P0", "P1", "P2", "P3", "P4"}

// CrunchValues are the options as the form holds them: Limit and Parallel are the typed text, empty for no cap.
type CrunchValues struct {
	Label           string
	Priority        int
	All             bool
	Limit, Parallel string
	Verify          bool
	FullAgents      bool
	PR, Merge       bool
}

var crunchDefaults = CrunchValues{Priority: CrunchDefaultFloor}

// flags are the values as a run takes them, or the field that does not read and why.
func (v CrunchValues) flags() (CrunchFlags, Field, error) {
	f := CrunchFlags{Label: strings.TrimSpace(v.Label), All: v.All, Verify: v.Verify, FullAgents: v.FullAgents, PR: v.PR || v.Merge, Merge: v.Merge}
	if !v.All && v.Priority != CrunchDefaultFloor {
		f.Priority = &v.Priority
	}
	for _, n := range []struct {
		field Field
		text  string
		into  *int
	}{{CrunchCardLimit, v.Limit, &f.Limit}, {CrunchCardParallel, v.Parallel, &f.Parallel}} {
		text := strings.TrimSpace(n.text)
		if text == "" {
			continue
		}
		count, err := strconv.Atoi(text)
		if err != nil || count < 1 {
			return f, n.field, errors.New("A whole number of 1 or more, or nothing for no cap.")
		}
		*n.into = count
	}
	return f, "", nil
}

type CrunchCardState struct {
	formCard
	ProjectID int64
	Project   string
	Values    CrunchValues
	// BadField is the field Err is about, "" when Err is about the whole card.
	BadField Field
	// Previewing says a PreviewCrunch is out, Preview is its answer; PreviewOf are the values both belong to.
	Previewing bool
	Preview    *CrunchPlan
	PreviewOf  CrunchValues
	// PreviewMerging is the preview's line on whether the person may merge, "" without --merge.
	PreviewMerging string
	// Cursor is the row of CrunchRows the list is scrolled to, counting the rows that are not headings.
	Cursor int
	// AskStop is set while the card asks whether to stop a run that has Issues being worked.
	AskStop bool
	// Labels are the Project's, nil until they are read, and LabelsErr is why they could not be; Suggestion is the label
	// the arrows picked last.
	Labels     []string
	LabelsErr  error
	Suggestion string
}

// crunchLabelsUID names the card's read of its Project's labels, so a late answer for another Project or daemon is no match.
func crunchLabelsUID(connection int, projectID int64) string {
	return fmt.Sprintf("crunch-labels/%d/%d", connection, projectID)
}

// CrunchLabels are the Project's labels that start with what the Label field holds, and the picked one: the arrows' while it is among
// them, else the first.
func (m Model) CrunchLabels() (labels []string, picked int) {
	labels = labelsStarting(m.Crunch.Labels, strings.TrimSpace(m.Crunch.Values.Label))
	return labels, max(0, slices.Index(labels, m.Crunch.Suggestion))
}

// crunchSent is the one start, pause, continue or stop that has not answered: what the Notice of its failure names.
type crunchSent struct {
	verb, thing string
	// card is the form a start was sent from, and under what lay beneath it: it opens again when there is nothing to work on.
	card       CrunchCardState
	under      Mode
	page       Page
	collection Collection
}

var crunchTable = fieldTable[CrunchCardState]{
	form: func(m *Model) *CrunchCardState { return &m.Crunch },
	// A run's card has no fields, and every priority leaves none to choose.
	hidden: func(m Model, name Field) bool {
		if _, on := m.CrunchRunShown(); on {
			return true
		}
		return name == CrunchCardPriority && m.Crunch.Values.All
	},
	fields: []formField[CrunchCardState]{
		{
			name: CrunchCardProject,
			step: func(m *Model, _ *CrunchCardState, back bool) {
				set := m.crunchProjectChoices()
				m.takeCrunchProject(cycleIndex(set.Chosen, len(set.Labels), back))
			},
			choose: func(m *Model, _ *CrunchCardState, i int) bool { return m.takeCrunchProject(i) },
			state:  func(f *CrunchCardState) any { return f.ProjectID },
		},
		textField(CrunchCardLabel, func(f *CrunchCardState) *string { return &f.Values.Label }),
		choiceField(CrunchCardPriority,
			func(f *CrunchCardState, back bool) {
				f.Values.Priority = cycleIndex(f.Values.Priority, len(crunchPriorityLabels), back)
			},
			func(f *CrunchCardState, i int) bool {
				ok := i >= 0 && i < len(crunchPriorityLabels)
				if ok {
					f.Values.Priority = i
				}
				return ok
			}).holding(func(f *CrunchCardState) any { return f.Values.Priority }),
		yesNoField(CrunchCardAll, func(f *CrunchCardState) *bool { return &f.Values.All }),
		textField(CrunchCardLimit, func(f *CrunchCardState) *string { return &f.Values.Limit }),
		textField(CrunchCardParallel, func(f *CrunchCardState) *string { return &f.Values.Parallel }),
		yesNoField(CrunchCardVerify, func(f *CrunchCardState) *bool { return &f.Values.Verify }),
		yesNoField(CrunchCardPR, func(f *CrunchCardState) *bool { return &f.Values.PR }),
		yesNoField(CrunchCardMerge, func(f *CrunchCardState) *bool { return &f.Values.Merge }),
		yesNoField(CrunchCardFull, func(f *CrunchCardState) *bool { return &f.Values.FullAgents }),
	},
}

var CrunchCardFields = crunchTable.specs()

func crunchChoiceSet(m Model, name Field) (ChoiceSet, bool) {
	switch name {
	case CrunchCardProject:
		return m.crunchProjectChoices(), true
	case CrunchCardPriority:
		return newChoices(ControlTabs, crunchPriorityLabels, m.Crunch.Values.Priority), true
	case CrunchCardAll:
		return yesNoSwitch(m.Crunch.Values.All), true
	case CrunchCardVerify:
		return yesNoSwitch(m.Crunch.Values.Verify), true
	case CrunchCardPR:
		return yesNoSwitch(m.Crunch.Values.PR), true
	case CrunchCardMerge:
		return yesNoSwitch(m.Crunch.Values.Merge), true
	case CrunchCardFull:
		return yesNoSwitch(m.Crunch.Values.FullAgents), true
	}
	return ChoiceSet{}, false
}

// crunchProject is the Project the list shows, the one a run would work through.
func (m Model) crunchProject() (Project, bool) {
	if !m.Collection.IsProject() || m.IssueScoped {
		return Project{}, false
	}
	if m.Bound && m.Project.UID == m.Collection.ProjectUID {
		return m.Project, true
	}
	entry, ok := CatalogEntry(m.Snapshot, m.Collection.ProjectUID)
	return entry.Project, ok
}

// crunchProjects are the Projects a new run can be started in: those of the catalog that have no run, and the one the card holds.
func (m Model) crunchProjects() []Project {
	var projects []Project
	add := func(p Project) {
		known := slices.ContainsFunc(projects, func(have Project) bool { return have.ID == p.ID })
		if p.ID != 0 && !known && !p.Archived && (p.ID == m.Crunch.ProjectID || !m.crunchRuns(p.ID)) {
			projects = append(projects, p)
		}
	}
	for _, entry := range m.Snapshot.Catalog {
		add(entry.Project)
	}
	if m.Bound {
		add(m.Project)
	}
	// The one the card holds stays a choice when it left the catalog, or the field would name another.
	if held := m.Crunch.ProjectID; held != 0 && !slices.ContainsFunc(projects, func(p Project) bool { return p.ID == held }) {
		projects = append(projects, Project{ID: held, Name: m.Crunch.Project})
	}
	slices.SortFunc(projects, func(a, b Project) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return projects
}

func (m Model) crunchRuns(projectID int64) bool {
	_, on := m.crunchRunOf(projectID)
	return on
}

// crunchProjectChoices are the Project field's choices. A card that holds no Project yet has one more, which says to choose.
func (m Model) crunchProjectChoices() ChoiceSet {
	var labels []string
	chosen := 0
	if m.Crunch.ProjectID == 0 {
		labels = append(labels, "Choose a Project")
	}
	for _, p := range m.crunchProjects() {
		if p.ID == m.Crunch.ProjectID {
			chosen = len(labels)
		}
		labels = append(labels, p.Name)
	}
	return newChoices(ControlSelect, labels, chosen)
}

// takeCrunchProject puts the choice at index i into the card, and drops what belonged to the Project before it.
func (m *Model) takeCrunchProject(i int) bool {
	projects := m.crunchProjects()
	if m.Crunch.ProjectID == 0 {
		i--
	}
	if i < 0 || i >= len(projects) {
		return i == -1 && m.Crunch.ProjectID == 0
	}
	if p := projects[i]; p.ID != m.Crunch.ProjectID {
		*m = m.dropCrunchPreview()
		m.Crunch.ProjectID, m.Crunch.Project = p.ID, p.Name
		m.Crunch.Labels, m.Crunch.LabelsErr, m.Crunch.Suggestion = nil, nil, ""
		m.Crunch.BadField, m.Crunch.Err = "", nil
	}
	return true
}

// followCrunchProject reads the labels of the Project the card was just moved to.
func (m Model) followCrunchProject(before Model, cmds []Cmd) []Cmd {
	if m.Crunch.Open && before.Crunch.Open && m.Crunch.ProjectID != before.Crunch.ProjectID {
		cmds = append(cmds, m.loadCrunchLabels())
	}
	return cmds
}

// CrunchOffered says a run can be started: some Project is known. A Pane on one Issue starts none.
func (m Model) CrunchOffered() bool {
	return !m.IssueScoped && (m.Bound || len(m.Snapshot.Catalog) > 0)
}

// crunchOnPage says the card's key is on offer: Issues are listed, or the Crunch Page is open.
func crunchOnPage(m Model) bool {
	return m.CrunchOffered() && (m.Page == PageIssues || m.Page == PageCrunch)
}

// openCrunchCard opens the card on the Project shown: its run's card when it has one, else the options.
func openCrunchCard(m Model) (Model, []Cmd) {
	project, ok := m.crunchProject()
	if !ok && m.Bound && !m.crunchRuns(m.Project.ID) {
		project = m.Project
	}
	return openCrunchOn(m, project)
}

// newCrunchCard opens the options, also while the Project shown has a run: another one is then to be chosen.
func newCrunchCard(m Model) (Model, []Cmd) {
	if !m.CrunchOffered() {
		return m.fail(Refused("start", "a Crunch run", "no Project can be chosen here")), nil
	}
	project, _ := m.crunchProject()
	if m.crunchRuns(project.ID) {
		project = Project{}
	}
	return openCrunchOn(m, project)
}

func openCrunchOn(m Model, project Project) (Model, []Cmd) {
	field := CrunchCardLabel
	if project.ID == 0 {
		field = CrunchCardProject
	}
	m.Crunch = CrunchCardState{formCard: formCard{Open: true, Field: field}, ProjectID: project.ID, Project: project.Name, Values: crunchDefaults}
	m, cmds := driveCrunch(m, true)
	if project.ID != 0 {
		cmds = append(cmds, m.loadCrunchLabels())
	}
	// The lead is looked up among the agents, which another Pane may have changed since the last relay.
	if m.Agents.inFlight {
		m.Agents.again = true
		return m, cmds
	}
	m.Agents.inFlight = true
	m, ask := m.askRefresh(nil)
	return m, append([]Cmd{ask}, cmds...)
}

func (m Model) loadCrunchLabels() Cmd {
	return LoadFieldLabels{Workspace: m.Workspace, UID: crunchLabelsUID(m.Connection, m.Crunch.ProjectID), ProjectID: m.Crunch.ProjectID}
}

// crunchLabelsLoaded takes the labels for the card's Label field. A failed read keeps no run from starting.
func crunchLabelsLoaded(m Model, msg FieldLabelsLoaded) Model {
	if m.Crunch.Open && msg.UID == crunchLabelsUID(m.Connection, m.Crunch.ProjectID) {
		if msg.Err != nil && len(m.Crunch.Labels) > 0 {
			return m // the ones read before still help
		}
		m.Crunch.Labels, m.Crunch.LabelsErr = append([]string{}, msg.Labels...), msg.Err
	}
	return m
}

// CrunchRunShown is the run of the card's Project, on the daemon the Pane is connected to.
func (m Model) CrunchRunShown() (CrunchRun, bool) { return m.crunchRunOf(m.Crunch.ProjectID) }

// crunchRunOf is the run of a Project on the daemon the Pane is connected to.
func (m Model) crunchRunOf(projectID int64) (CrunchRun, bool) {
	i := slices.IndexFunc(m.CrunchRuns, func(r CrunchRun) bool {
		return projectID != 0 && r.ProjectID == projectID && !OtherDaemon(r.DaemonUID, m.Daemon.UID)
	})
	if i < 0 {
		return CrunchRun{}, false
	}
	return m.CrunchRuns[i], true
}

func (m Model) CrunchCardMode() Mode {
	if _, on := m.CrunchRunShown(); !on {
		return ModeCrunch
	}
	if m.Crunch.AskStop {
		return ModeCrunchStop
	}
	return ModeCrunchRun
}

// CrunchLeadGone reports whether the run needs a new lead: its pause says so, or no live agent is in its block. Until the Pane
// knows the agents it takes the lead to be there.
func (m Model) CrunchLeadGone(run CrunchRun) bool {
	if run.Pause == CrunchPauseLeadGone || run.LeadBlock == "" {
		return true
	}
	if !m.agentsKnown() {
		return false
	}
	return !slices.ContainsFunc(m.AgentMapping, func(e AgentEntry) bool { return e.Block == run.LeadBlock && e.IssueUID == run.IssueUID }) ||
		slices.ContainsFunc(m.Agents.States, func(s AgentState) bool { return s.Block == run.LeadBlock && s.State == AgentExited })
}

func crunchWorked(run CrunchRun) int {
	n := 0
	for _, t := range run.Issues {
		if t.Stage == CrunchWorking || t.Stage == CrunchClaiming {
			n++
		}
	}
	return n
}

// CrunchUnavailable is why action cannot run on the card now, "" when it can. The card's buttons are drawn disabled with it.
func (m Model) CrunchUnavailable(action Action) string {
	if action == CrunchCardPreview && m.Crunch.ProjectID == 0 {
		return CrunchNoProjectReason
	}
	if action == CrunchCardCancel || action == CrunchCardPreview || action == CrunchCardStopKeep {
		return ""
	}
	if m.ReadOnly {
		return ReadOnlyRefusal
	}
	run, on := m.CrunchRunShown()
	switch action {
	case CrunchCardSplit, CrunchCardContinueSplit:
		if m.PaneBlock == "" {
			return CrunchNoSplitReason
		}
	}
	if action != CrunchCardGo && m.crunchOut != nil {
		return CrunchSendingReason
	}
	switch action {
	case CrunchCardSplit, CrunchCardTab, CrunchCardBackground:
		if m.Crunch.ProjectID == 0 {
			return CrunchNoProjectReason
		}
		return ""
	}
	switch {
	case !on:
		return CrunchNoRunReason
	case action == CrunchCardGo:
		if m.CrunchLeadGone(run) {
			return CrunchLeadGoneReason
		}
	case run.State == CrunchStopping:
		return CrunchStoppingReason
	case action == CrunchCardPause && run.State == CrunchPaused && m.CrunchLeadGone(run):
		return "The lead is gone: continue in a split, a tab or the background."
	case (action == CrunchCardContinueSplit || action == CrunchCardContinueTab || action == CrunchCardContinueBackground) && !m.CrunchLeadGone(run):
		return "The lead is still there: continue the run without choosing a place."
	}
	return ""
}

func crunchCardKey(m Model, msg KeyMsg) (Model, []Cmd) {
	mode := m.CrunchCardMode()
	binding, bound := LookupBindingForMode(msg.Chord, mode)
	if bound {
		switch binding.Action {
		case CrunchCardCancel:
			m.Crunch = CrunchCardState{}
			return m, nil
		case CrunchCardComplete:
			if labels, picked := m.CrunchLabels(); m.Crunch.Field == CrunchCardLabel && len(labels) > 0 {
				m.Crunch.Values.Label, m.Crunch.Caret = labels[picked], Caret{}
				m.Crunch.BadField, m.Crunch.Err = "", nil
			}
			return m, nil
		case MoveDown, MoveUp, MoveFirst, MoveLast:
			// With no preview to scroll, the arrows pick among the labels.
			if labels, picked := m.CrunchLabels(); mode == ModeCrunch && m.Crunch.Field == CrunchCardLabel && len(labels) > 0 && m.crunchSelectable() == 0 {
				moveCursor(&picked, len(labels), binding.Action)
				m.Crunch.Suggestion = labels[picked]
				return m, nil
			}
			moveCursor(&m.Crunch.Cursor, m.crunchSelectable(), binding.Action)
			return m, nil
		case CrunchCardSplit:
			return startCrunch(m, binding.Action, AgentSplit)
		case CrunchCardTab:
			return startCrunch(m, binding.Action, AgentTab)
		case CrunchCardBackground:
			return startCrunch(m, binding.Action, AgentBackground)
		case CrunchCardPreview:
			return previewCrunch(m)
		case CrunchCardContinueSplit:
			return continueCrunch(m, binding.Action, AgentSplit)
		case CrunchCardContinueTab:
			return continueCrunch(m, binding.Action, AgentTab)
		case CrunchCardContinueBackground:
			return continueCrunch(m, binding.Action, AgentBackground)
		case CrunchCardPause, CrunchCardStop, CrunchCardGo, CrunchCardStopConfirm:
			return changeCrunch(m, binding.Action)
		case CrunchCardStopKeep:
			m.Crunch.AskStop = false
			return m, nil
		}
	}
	if mode != ModeCrunch {
		return m, nil
	}
	form := &m.Crunch
	if bound && binding.Action == InputSpace && crunchTable.textAt(form, form.Field) == nil {
		crunchTable.stepFocused(&m, false)
		return m, nil
	}
	crunchTable.typeKey(&m, binding, bound, msg)
	return m, nil
}

// refuseCrunch puts the reason action cannot run in the Notice; the card stays open.
func (m Model) refuseCrunch(action Action, reason string) Model {
	if reason == ReadOnlyRefusal {
		return m.fail(reason)
	}
	verb := "start"
	switch action {
	case CrunchCardPause:
		verb = "pause or continue"
	case CrunchCardContinueSplit, CrunchCardContinueTab, CrunchCardContinueBackground:
		verb = "continue"
	case CrunchCardStop, CrunchCardStopConfirm:
		verb = "stop"
	case CrunchCardGo:
		return m.fail(Refused("go to", "the lead", Clause(reason)))
	}
	return m.fail(Refused(verb, "the Crunch run", Clause(reason)))
}

// crunchFlags reads the form; a field that does not read gets the focus and its error beside it.
func crunchFlags(m Model) (Model, CrunchFlags, bool) {
	flags, bad, err := m.Crunch.Values.flags()
	m.Crunch.BadField, m.Crunch.Err = bad, err
	if err != nil {
		m.Crunch.Field, m.Crunch.Caret = bad, Caret{}
		return m, flags, false
	}
	return m, flags, true
}

// crunchWorkspace is the folder the daemon is found from and the lead starts in: the Pane's, for its own Project.
func (m Model) crunchWorkspace(projectID int64) string {
	if m.Bound && projectID == m.Project.ID {
		return m.Workspace
	}
	return ""
}

func startCrunch(m Model, action Action, placement AgentPlacement) (Model, []Cmd) {
	if reason := m.CrunchUnavailable(action); reason != "" {
		return m.refuseCrunch(action, reason), nil
	}
	m, flags, ok := crunchFlags(m)
	if !ok {
		return m, nil
	}
	// A preview still out finds the card closed, and one on show says what the start may contradict.
	m = m.dropCrunchPreview()
	card := m.Crunch
	cmd := StartCrunch{Connection: m.Connection, Workspace: m.crunchWorkspace(card.ProjectID), PaneBlock: m.PaneBlock, Actor: m.MessageActor(),
		ProjectID: card.ProjectID, ProjectName: card.Project, Flags: flags, Placement: placement, Inbox: strings.TrimSpace(m.InboxUser)}
	m.Crunch = CrunchCardState{}
	m.crunchOut = &crunchSent{verb: "start", thing: "a Crunch run on " + card.Project, card: card, under: m.CurrentMode(), page: m.Page, collection: m.Collection}
	return m.say(Progress("Starting", "Crunch on "+card.Project)), []Cmd{cmd}
}

// continueCrunch resumes the paused run with the flags it was started with. placement counts only when the lead is gone.
func continueCrunch(m Model, action Action, placement AgentPlacement) (Model, []Cmd) {
	run, on := m.CrunchRunShown()
	if reason := m.CrunchUnavailable(action); reason != "" || !on || run.State != CrunchPaused {
		if reason == "" {
			reason = "The run is not paused."
		}
		return m.refuseCrunch(action, reason), nil
	}
	cmd := StartCrunch{Connection: m.Connection, Workspace: m.crunchWorkspace(run.ProjectID), PaneBlock: m.PaneBlock, Actor: m.MessageActor(),
		ProjectID: run.ProjectID, ProjectName: run.Project, Flags: run.Flags, Placement: placement, Resume: true, Inbox: strings.TrimSpace(m.InboxUser)}
	m.crunchOut = &crunchSent{verb: "continue", thing: "the Crunch run on " + run.Project}
	m.Crunch = CrunchCardState{}
	return m.say(Progress("Continuing", "Crunch on "+run.Project)), []Cmd{cmd}
}

// changeCrunch is pause or continue, stop and go to the lead on the run's card.
func changeCrunch(m Model, action Action) (Model, []Cmd) {
	run, on := m.CrunchRunShown()
	m.Crunch.AskStop = false
	if reason := m.CrunchUnavailable(action); reason != "" || !on {
		return m.refuseCrunch(action, reason), nil
	}
	switch action {
	case CrunchCardGo:
		m.Crunch = CrunchCardState{}
		return jumpToAgent(m, run.LeadBlock)
	case CrunchCardPause:
		if run.State == CrunchPaused {
			placement := AgentTab
			if m.PaneBlock != "" {
				placement = AgentSplit
			}
			return continueCrunch(m, action, placement)
		}
	case CrunchCardStop:
		if crunchWorked(run) > 0 {
			m.Crunch.AskStop = true
			return m, nil
		}
	}
	stop := action != CrunchCardPause
	verb, progress := "pause", "Pausing"
	if stop {
		verb, progress = "stop", "Stopping"
	}
	m.crunchOut = &crunchSent{verb: verb, thing: "the Crunch run " + m.RefOf(run.IssueRef)}
	m.Crunch.Saving = true
	return m.say(Progress(progress, "the Crunch run")), []Cmd{SetCrunchState{Connection: m.Connection, Workspace: m.crunchWorkspace(run.ProjectID), IssueUID: run.IssueUID, IssueRef: run.IssueRef, Stop: stop}}
}

func previewCrunch(m Model) (Model, []Cmd) {
	if _, on := m.CrunchRunShown(); on || m.Crunch.Previewing {
		return m, nil
	}
	if reason := m.CrunchUnavailable(CrunchCardPreview); reason != "" {
		return m.fail(Refused("preview", "the Crunch run", Clause(reason))), nil
	}
	m, flags, ok := crunchFlags(m)
	if !ok {
		return m, nil
	}
	m.Crunch.Previewing, m.Crunch.Preview, m.Crunch.PreviewOf, m.Crunch.Cursor = true, nil, m.Crunch.Values, 0
	return m, []Cmd{PreviewCrunch{Connection: m.Connection, Workspace: m.crunchWorkspace(m.Crunch.ProjectID), ProjectID: m.Crunch.ProjectID, Flags: flags}}
}

// dropCrunchPreview takes away a preview that is shown or still out.
func (m Model) dropCrunchPreview() Model {
	m.Crunch.Previewing, m.Crunch.Preview, m.Crunch.PreviewMerging, m.Crunch.Cursor = false, nil, "", 0
	return m
}

// settleCrunchPreview drops a preview, shown or asked for, once a field no longer holds what it was asked with.
func (m Model) settleCrunchPreview() Model {
	if (m.Crunch.Previewing || m.Crunch.Preview != nil) && m.Crunch.Values != m.Crunch.PreviewOf {
		m = m.dropCrunchPreview()
	}
	return m
}

func crunchPreviewed(m Model, msg CrunchPreviewed) (Model, []Cmd) {
	card := m.Crunch
	if !card.Open || !card.Previewing || card.ProjectID != msg.ProjectID {
		return m, nil
	}
	if asked, _, _ := card.PreviewOf.flags(); !reflect.DeepEqual(asked, msg.Flags) {
		return m, nil
	}
	m.Crunch.Previewing = false
	if msg.Err != nil {
		m.Crunch.BadField, m.Crunch.Err = "", cardFailure("preview", "the Crunch run", msg.Err)
		return m, nil
	}
	m.Crunch.Preview, m.Crunch.PreviewMerging = &msg.Plan, msg.Merging
	return m, []Cmd{RevealCrunchPreview{}}
}

func crunchStarted(m Model, msg CrunchStarted) (Model, []Cmd) {
	sent := m.crunchOut
	if sent == nil {
		return m, nil
	}
	m.crunchOut = nil
	m = m.learnReadOnly(msg.Err)
	if msg.Runs != nil {
		m = m.setCrunchRuns(msg.Runs)
	}
	switch {
	case msg.Existing != nil:
		return m.fail(Refused(sent.verb, sent.thing, fmt.Sprintf("one is going already, %s", m.RefOf(msg.Existing.IssueRef)))), nil
	case msg.Err != nil:
		text := Cannot(sent.verb, sent.thing, msg.Err)
		var cmds []Cmd
		none, noWork := errors.AsType[*CrunchNoWorkError](msg.Err)
		if noWork || errors.Is(msg.Err, ErrNoProjectFolder) {
			// Only over the Page and Collection it was sent from: the person may have gone on to something else.
			if m.Collection == sent.collection && m.Page == sent.page && slices.Contains([]Mode{ModeList, ModeDetail, ModeCollections, sent.under}, m.CurrentMode()) {
				m.Crunch = sent.card
				m.Crunch.BadField, m.Crunch.Err = "", errors.New(text)
				if noWork && none.Unlabelled {
					m.Crunch.BadField, m.Crunch.Field, m.Crunch.Caret = CrunchCardLabel, CrunchCardLabel, Caret{}
				}
				// An answer that came while the card was closed was dropped, and the labels may have changed.
				cmds = []Cmd{m.loadCrunchLabels()}
			}
		}
		if msg.Note != "" {
			text += " " + msg.Note
		}
		return m.fail(text), cmds
	}
	if msg.Lead.Block != "" {
		m = m.mapStarted(msg.Lead)
	}
	text := "Started Crunch on " + msg.Run.Project + "."
	if msg.Resumed {
		text = "Continued the Crunch run on " + msg.Run.Project + "."
	}
	if msg.Note != "" {
		text += " " + msg.Note
	}
	m = m.say(text)
	m, cmds := driveCrunch(m, true)
	return restartAgentSessions(m, cmds)
}

func crunchStateSet(m Model, msg CrunchStateSet) (Model, []Cmd) {
	sent := m.crunchOut
	if sent == nil {
		return m, nil
	}
	m.crunchOut = nil
	m = m.learnReadOnly(msg.Err)
	if run, on := m.CrunchRunShown(); on && run.IssueRef == msg.IssueRef {
		m.Crunch.Saving = false
	}
	if msg.Err != nil {
		return m.fail(Cannot(sent.verb, sent.thing, msg.Err)), nil
	}
	m = m.setCrunchRuns(msg.Runs)
	// A stopped run that ended at once leaves no record: the card goes back to the options.
	if _, on := m.CrunchRunShown(); !on {
		m.Crunch.Saving = false
	}
	ref := m.RefOf(msg.IssueRef)
	switch {
	case !msg.Stop:
		return m.say("Paused the Crunch run " + ref + "." + msg.MergeUnderWay()), nil
	case msg.Ended:
		return m.say("Stopped the Crunch run " + ref + ": it has ended."), nil
	}
	return m.say("Stopping the Crunch run " + ref + ": the Issues being worked finish first." + msg.MergeUnderWay()), nil
}

// driveCrunch asks for a DriveCrunch at the moments driveTeams does, one at a time. A relay (probe false) drives only a Pane that
// knows of a run; a probe also looks for runs another process started.
func driveCrunch(m Model, probe bool) (Model, []Cmd) {
	if !m.agentsKnown() || !probe && len(m.CrunchRuns) == 0 {
		return m, nil
	}
	// A drive writes, so a read-only Pane only reads the records, which needs no actor.
	if m.ReadOnly {
		return loadCrunch(m)
	}
	if m.Actor == "" {
		return m, nil
	}
	if m.crunchDrive.inFlight {
		m.crunchDrive.again = true
		return m, nil
	}
	m.crunchDrive.inFlight = true
	cmd := DriveCrunch{Connection: m.Connection, Workspace: m.Workspace, Actor: m.MessageActor()}
	for _, s := range m.Agents.States {
		if s.State == AgentExited {
			cmd.Exited = append(cmd.Exited, s.Block)
		}
	}
	return m, []Cmd{cmd}
}

func crunchDriven(m Model, msg CrunchDriven) (Model, []Cmd) {
	if !m.crunchDrive.inFlight {
		return m, nil
	}
	m.crunchDrive.inFlight = false
	var lines []string
	if msg.Err == nil {
		lines = msg.Lines
		// The host half drives too, so a run can have paused or ended with no line here.
		if len(lines) == 0 {
			lines = m.crunchChanges(msg.Runs)
		}
		m = m.setCrunchRuns(msg.Runs)
	}
	switch {
	case len(msg.Failures) > 0:
		m = m.fail(msg.Failures[0])
	case msg.Err != nil:
		m = m.fail(Cannot("drive", "the Crunch runs", msg.Err))
	case len(lines) > 0:
		m = m.say(crunchPlain(strings.Join(lines, " ")))
	}
	var load []Cmd
	if m.Page == PageCrunch {
		m, load = loadCrunch(m)
	}
	if !m.crunchDrive.again {
		return m, load
	}
	m.crunchDrive.again = false
	m, drive := driveCrunch(m, true)
	return m, append(load, drive...)
}

// crunchChanges is a line for each run the Pane knew that paused while the card did not show it, or is gone.
func (m Model) crunchChanges(now []CrunchRun) []string {
	shown, onCard := m.CrunchRunShown()
	var lines []string
	for _, old := range m.CrunchRuns {
		i := slices.IndexFunc(now, func(r CrunchRun) bool { return r.IssueUID == old.IssueUID })
		switch {
		case i < 0:
			lines = append(lines, "The Crunch run on "+old.Project+" ended.")
		// A pause for another reason takes the place of the one for a silent lead, so the reason tells of it.
		case old.Pause != now[i].Pause && now[i].State == CrunchPaused && now[i].Pause != CrunchPauseAsked && !(m.Crunch.Open && onCard && shown.IssueUID == old.IssueUID):
			lines = append(lines, "The Crunch run on "+old.Project+" paused: "+crunchPauseWords(now[i].Pause)+".")
		}
	}
	return lines
}

// crunchPlain makes text that came from an Issue or an agent one line with no control characters.
func crunchPlain(s string) string {
	return oneLine(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}

func crunchPauseWords(p CrunchPause) string {
	switch p {
	case CrunchPauseAsked:
		return "you paused it"
	case CrunchPauseLeadSilent:
		return "the lead does not answer"
	case CrunchPauseLeadUnreached:
		return "its lead cannot be reached"
	case CrunchPauseLeadGone:
		return "its lead is gone"
	case CrunchPauseQuota:
		return "the model provider's quota is used up"
	case CrunchPauseLogin:
		return "the model provider refused the login"
	case CrunchPauseModel:
		return "the model is not available"
	case CrunchPauseKata:
		return "kata could not be reached"
	case CrunchPauseGitHub:
		return "GitHub could not be reached"
	case CrunchPauseCheckout:
		return "no worktree can be made from the checkout"
	case CrunchPauseSameFailure:
		return "Issues kept failing for one reason"
	}
	return crunchPlain(string(p))
}

// CrunchStateText is the run's state in words, with the reason when it is paused.
func CrunchStateText(run CrunchRun) string {
	switch run.State {
	case CrunchPaused:
		text := "Paused: " + crunchPauseWords(run.Pause) + "."
		if note := crunchPlain(run.PauseNote); note != "" {
			text += " " + note
		}
		return text
	case CrunchStopping:
		return "Stopping: the Issues being worked finish first."
	}
	return "Running."
}

// CrunchNeeds are the lines that say what a run waits for from its lead or the person, none when it waits for neither.
func CrunchNeeds(run CrunchRun) []string {
	var out []string
	if open := run.Unaccepted(); len(open) > 0 {
		refs := make([]string, len(open))
		for i, t := range open {
			refs[i] = t.Ref
		}
		out = append(out, "Waits for the lead to accept the close of "+crunchPlain(strings.Join(refs, ", "))+
			": it reads each report and runs `tern-kata crunch-lead finish <ref>` in its session, or sends it back.")
	}
	if run.State == CrunchStopping && run.Unheard != "" {
		end := "closing the lead's terminal ends the run"
		if run.Flags.FullAgents {
			end = "with the lead's terminal closed, the run ends once their agents are done"
		}
		out = append(out, "The lead does not answer. "+crunchPlain(run.Unheard)+" The Issues being worked stay the run's; "+end+".")
	}
	return out
}

// CrunchFlagLines are the run's flags in words.
func CrunchFlagLines(flags CrunchFlags) []string {
	_, words, _ := strings.Cut(CrunchFlagsText(flags), "\n\n")
	return strings.Split(words, "\n")
}

// CrunchRow is one row of the card's list: a section's heading, or an Issue (or question) with what is said about it.
type CrunchRow struct {
	Heading            bool
	Ref, Title, Detail string
}

type crunchSection struct {
	title string
	rows  []CrunchRow
}

func crunchSectionRows(sections ...crunchSection) []CrunchRow {
	var out []CrunchRow
	for _, s := range sections {
		if len(s.rows) == 0 {
			continue
		}
		out = append(out, CrunchRow{Heading: true, Title: fmt.Sprintf("%s (%d)", s.title, len(s.rows))})
		out = append(out, s.rows...)
	}
	return out
}

// CrunchRows are the card's list: how far the run is, or what a previewed run would do. Both are in run order.
func (m Model) CrunchRows() []CrunchRow {
	if run, on := m.CrunchRunShown(); on {
		return m.crunchRunRows(run)
	}
	if m.Crunch.Preview == nil {
		return nil
	}
	return m.crunchPreviewRows(*m.Crunch.Preview)
}

func (m Model) crunchSelectable() int {
	n := 0
	for _, r := range m.CrunchRows() {
		if !r.Heading {
			n++
		}
	}
	return n
}

func (m Model) crunchRunRows(run CrunchRun) []CrunchRow {
	questions := crunchSection{title: "Open questions"}
	for _, q := range run.Questions {
		if q.State == CrunchWaiting {
			questions.rows = append(questions.rows, CrunchRow{Ref: m.RefOf(q.IssueRef), Title: crunchPlain(q.Text)})
		}
	}
	return crunchSectionRows(append([]crunchSection{questions}, m.crunchStateSections(run, CrunchOutlook{})...)...)
}

func (m Model) crunchPreviewRows(plan CrunchPlan) []CrunchRow {
	issues := slices.Concat(plan.Start, plan.Prepare)
	refs := make(map[string]string, len(issues))
	for _, c := range issues {
		refs[c.UID] = c.Ref
	}
	work, closing, waiting, left := crunchSection{title: "Would be worked"}, crunchSection{title: "Merged since, would be closed"},
		crunchSection{title: "Waiting"}, crunchSection{title: "Left out"}
	for _, c := range issues {
		var after []string
		for _, uid := range c.BlockedBy {
			if ref, ok := refs[uid]; ok {
				after = append(after, m.RefOf(ref))
			}
		}
		row := CrunchRow{Ref: m.RefOf(c.Ref), Title: crunchPlain(c.Title)}
		if len(after) > 0 {
			row.Detail = "after " + strings.Join(after, ", ")
		}
		if settle := CrunchToSettle(c.Labels); settle != "" {
			if row.Detail != "" {
				row.Detail += "; "
			}
			row.Detail += settle
		}
		work.rows = append(work.rows, row)
	}
	// What an earlier run left to close is not for a run refused over its label.
	if !plan.Unlabelled {
		for _, c := range plan.Close {
			closing.rows = append(closing.rows, CrunchRow{Ref: m.RefOf(c.Ref), Title: crunchPlain(c.Title)})
		}
	}
	// The plan's waiting and left-out rows carry no title; the list the Pane holds has most of them.
	leftRow := func(l CrunchLeft) CrunchRow {
		row := CrunchRow{Ref: m.RefOf(l.Ref), Detail: crunchPlain(l.Why)}
		if issue := m.issueByUID(l.UID); issue != nil {
			row.Title = crunchPlain(issue.Title)
		}
		return row
	}
	for _, l := range plan.Waiting {
		waiting.rows = append(waiting.rows, leftRow(l))
	}
	for _, l := range plan.LeftOut {
		left.rows = append(left.rows, leftRow(l))
	}
	return crunchSectionRows(work, closing, waiting, left)
}

// CrunchNothing says that a previewed run would find nothing to work on, and why; "" when it would.
func (m Model) CrunchNothing() string {
	p := m.Crunch.Preview
	if p == nil || !p.Refused() {
		return ""
	}
	flags, _, _ := m.Crunch.PreviewOf.flags()
	return "Nothing to work on: " + p.Nothing(flags) + "."
}

// CrunchBelowFloor says how many Issues the floor of a previewed run leaves out, "" for none.
func (m Model) CrunchBelowFloor() string {
	p := m.Crunch.Preview
	if p == nil || p.BelowFloor == 0 {
		return ""
	}
	return fmt.Sprintf("%s below P%d left out.", Count(p.BelowFloor, "Issue", ""), m.Crunch.PreviewOf.Priority)
}
