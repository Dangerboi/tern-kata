package model

import "slices"

// Page is one of the Pane's top-level views, chosen from the Page bar. Model.Page is the current one.
//
// Adding a Page is one entry in pageDefs (its label, key, what its second column is, entry, clear and reset, its mode, the messages
// it owns, its list's movement keys and inspector's scroll keys, and its list node), a Page constant, an Action constant, settleSearch when "/" searches its rows, and a
// state struct on Model for what the Page keeps while another is shown (selection, scroll, filters). The Page bar, the keys,
// the click targets, the help sheet line, the mode, the message routing, the Project reset and the scroll target all read the table.
type Page uint8

const (
	// PageIssues is the Issue list with the Issue detail, the Pane's main surface. Its state is the list's: the Collection,
	// the Issues, the selection and the filters, which the Board Page shares because it draws the same Issues.
	PageIssues Page = iota
	PageJobs
	PageRuns
	PageWorkflows
	PageBoard
	PageAttention
	PageCredentials
	PageFederation
	PageDaemons
	PageConfig
	PageCrunch
)

type SecondColumn uint8

const (
	// SecondIssueDetail is a second column that is the Issue detail (the Board and Workflows Pages, and the Issues Page itself):
	// focus on it survives leaving the Page.
	SecondIssueDetail SecondColumn = iota
	// SecondInspector is a second column that is the Page's own inspector (the Jobs and Runs Pages): leaving always returns focus
	// from it to the Issue list. The column's focus value is still ColumnDetail.
	SecondInspector
)

func (m Model) SecondColumn() SecondColumn { return pageDefs[m.Page].second }

type ListNode uint8

const (
	ListNodeIssues ListNode = iota
	ListNodeJobs
	ListNodeRuns
	ListNodeWorkflows
	ListNodeAttention
	ListNodeCredentials
	ListNodeFederation
	ListNodeDaemons
	ListNodeConfig
	ListNodeCrunch
)

func (m Model) ListNode() ListNode { return pageDefs[m.Page].list }

type pageDef struct {
	page Page
	// id names the Page bar's node; label is what it reads; chord is the key as the Page bar and help sheet word it, which a click
	// on the label sends too (press, when set, is the Tern chord that stands for it: "shift+c" for C).
	id, label, chord, press string
	// lettered marks a Lettered Page: it has a letter for its chord and no number, is listed in the Menu, and is drawn in the Page
	// bar only while shown. It does not act on the Pane's Project and has no reset rule. Its back key returns to the Page shown before.
	lettered bool
	also     []KeyLabel
	action   Action
	second   SecondColumn
	// needs is the Page as the notice words it when the Pane has no Project; "" for the Issues Page, which needs none.
	needs string
	// shown says whether the Page exists now, for one that does not always: while it does not, the Page bar, the Menu and its key do
	// not offer it. nil for a Page that always exists.
	shown func(Model) bool
	// enter is the Page's own work once switchPage has made it current (see there); nil for the Issues Page.
	enter func(Model) (Model, []Cmd)
	// clear undoes the Page's own state when it is left: its loading markers, inspector and mode. nil when there is nothing to undo.
	clear func(Model) Model
	// mode is the keymap mode the Page is in while it is the current Page, from its own state (focus, view); "" leaves the mode to the
	// Menu or list by focus. nil for a Page with no mode of its own. CurrentMode asks it after the popup card, help, search and error.
	mode func(Model) Mode
	// update takes the messages the Page owns, whichever Page is current (an answer can land after the Page is left); handled says it
	// did. nil for a Page that owns none. Update asks every Page in table order, ahead of the shared messages.
	update func(Model, Msg) (Model, []Cmd, bool)
	// filledFor is the Project, by uid, the Page's state was filled for; reset empties that state for the Pane's Project when it
	// differs, and records it. Both nil for a Page with no state of its own per Project.
	filledFor func(Model) string
	reset     func(Model, string) Model
	// keymap is the Page's contribution to the main actions, in the order its footer reads: its generated movement and scroll keys
	// and its own rows. Rows several Pages share are values the declarations reference. keymapRows assembles them in table order.
	keymap []keySegment
	moves  pageMoves
	scroll pageScroll
	list   ListNode
	// settleSearch is what a search changing the Page's rows does to its selection, given the row the selection stood on (see
	// settlePageSelection); non-nil marks a Page whose rows "/" searches, and id is what its search input calls them.
	settleSearch func(m Model, row int) Model
}

// pageMoves declares a list's movement keys: down, up, first, last, page up and page down, bound in mode and moving the selection
// with move. The footer shows down as ↑↓ and the help words name the noun (previous Issue, first run).
type pageMoves struct {
	mode Mode
	noun string
	move func(Model, Action) Model
	// sheet is the help sheet line of each key, in the order down, up, first, last, page up, page down; a zero line lists none.
	sheet [6]sheetLine
}

// pageScroll declares an inspector's scroll keys, bound in mode: scroll down and up by a line, page down and up. sheet is the line
// scroll down is listed on.
type pageScroll struct {
	mode  Mode
	sheet sheetLine
}

func issueMoves(mode Mode) pageMoves {
	return pageMoves{mode: mode, noun: "Issue", move: moveSelection, sheet: [6]sheetLine{
		{sheetGraph, 2, "Move down"}, {sheetGraph, 1, "Move up"}, {sheetGraph, 5, "Go to the first Issue"}, {sheetGraph, 6, "Go to the last Issue"}, {sheetGraph, 3, "Move a page up"}, {sheetGraph, 4, "Move a page down"},
	}}
}

// pageDefs lists the Pages in Page bar order, indexed by Page. It is filled in init, as the Pages' rows reach back to the table.
var pageDefs []pageDef

type keySegment func(pageDef) []actionEntry

func rowsOf(rows []actionEntry) keySegment { return func(pageDef) []actionEntry { return rows } }

func keymapRows() []actionEntry {
	var rows []actionEntry
	for _, def := range pageDefs {
		for _, segment := range def.keymap {
			rows = append(rows, segment(def)...)
		}
	}
	return rows
}

func init() {
	pageDefs = []pageDef{
		{page: PageIssues, id: "issues", label: "Issues", chord: "1", action: ShowIssuesPage, moves: issueMoves(ModeList),
			keymap: []keySegment{pageMoveActions}},
		{page: PageJobs, id: "jobs", label: "Jobs", chord: "2", action: ShowJobsPage, needs: "Jobs Page", second: SecondInspector, enter: reloadJobs, clear: clearJobs,
			filledFor: jobsFilledFor, reset: resetJobs, mode: inspectorMode(ModeJobs, ModeJobInspector), update: updateJobs, list: ListNodeJobs, settleSearch: func(m Model, _ int) Model { return m.settleJobSelection() },
			moves:  pageMoves{mode: ModeJobs, noun: "job", move: moveJob, sheet: [6]sheetLine{{sheetJobs, 1, "Go to the next job"}, {sheetJobs, 2, "Go to the previous job"}, {sheetJobs, 3, "Go to the first job"}, {sheetJobs, 4, "Go to the last job"}}},
			scroll: pageScroll{mode: ModeJobInspector, sheet: sheetLine{sheetJobs, 9, "Scroll the inspector"}},
			keymap: []keySegment{pageMoveActions, rowsOf(jobsRows), pageScrollActions, rowsOf(jobsRowsAfterScroll)}},
		{page: PageRuns, id: "runs", label: "Runs", chord: "3", action: ShowRunsPage, needs: "Runs Page", second: SecondInspector, enter: enterRuns, clear: clearRuns,
			filledFor: runsFilledFor, reset: resetRuns, mode: inspectorMode(ModeRuns, ModeRunInspector), update: updateRuns, list: ListNodeRuns, settleSearch: func(m Model, _ int) Model { return m.settleRunSelection() },
			moves:  pageMoves{mode: ModeRuns, noun: "run", move: moveRun, sheet: [6]sheetLine{{sheetRuns, 1, "Go to the next run"}, {sheetRuns, 2, "Go to the previous run"}, {sheetRuns, 3, "Go to the first run"}, {sheetRuns, 4, "Go to the last run"}}},
			scroll: pageScroll{mode: ModeRunInspector, sheet: sheetLine{sheetRuns, 10, "Scroll the detail"}},
			keymap: []keySegment{rowsOf(runsRowsBeforeMovement), pageMoveActions, rowsOf(runsRows), pageScrollActions, rowsOf(mainRows)}},
		{page: PageWorkflows, id: "workflows", label: "Workflows", chord: "4", action: ShowWorkflowsPage, needs: "Workflows Page", second: SecondIssueDetail, enter: enterWorkflows, clear: clearWorkflows,
			filledFor: workflowsFilledFor, reset: resetWorkflows, mode: workflowsMode, update: updateWorkflows, list: ListNodeWorkflows, settleSearch: Model.selectWorkflow,
			moves:  pageMoves{mode: ModeWorkflows, noun: "workflow", move: moveWorkflow, sheet: [6]sheetLine{{sheetWorkflows, 1, "Go to the next workflow"}, {sheetWorkflows, 2, "Go to the previous workflow"}}},
			keymap: []keySegment{pageMoveActions, rowsOf(workflowActions())}},
		{page: PageBoard, id: "board", label: "Board", chord: "5", action: ShowBoardPage, needs: "Board", second: SecondIssueDetail, enter: enterBoard, clear: clearBoard,
			mode: boardMode, moves: issueMoves(ModeLane),
			keymap: []keySegment{pageMoveActions, rowsOf(listRows)}},
		{page: PageAttention, id: "attention", label: "Attention", chord: "6", action: ShowAttentionPage, also: keys("shift+t", "⇧T"), second: SecondInspector, enter: askAttention,
			mode: func(Model) Mode { return ModeAttention }, update: updateAttention, list: ListNodeAttention,
			moves:  pageMoves{mode: ModeAttention, noun: "request", move: moveAttention, sheet: [6]sheetLine{{sheetAttention, 1, "Go to the next request"}, {sheetAttention, 2, "Go to the previous request"}}},
			keymap: []keySegment{pageMoveActions, rowsOf(attentionRows)}},
		{page: PageCredentials, id: "credentials", label: "Credentials", chord: "Shift+C", press: "shift+c", lettered: true, action: ShowCredentialsPage, second: SecondInspector, enter: enterCredentials, clear: clearCredentials,
			mode: credentialsMode, update: updateCredentials, list: ListNodeCredentials,
			moves:  pageMoves{mode: ModeCredentials, noun: "credential", move: moveCredential, sheet: [6]sheetLine{{sheetLettered, 2, "Move the cursor"}}},
			keymap: []keySegment{pageMoveActions, rowsOf(credentialsRows)}},
		{page: PageFederation, id: "federation", label: "Federation", chord: "Shift+F", press: "shift+f", lettered: true, action: ShowFederationPage, second: SecondInspector, enter: enterFederation, clear: clearFederation,
			mode: federationMode, update: updateFederation, list: ListNodeFederation,
			moves:  pageMoves{mode: ModeFederation, noun: "spoke", move: moveFederation, sheet: [6]sheetLine{{sheetLettered, 2, "Move the cursor"}}},
			keymap: []keySegment{pageMoveActions, rowsOf(federationRows), rowsOf(federationLeaveRows), federationChoiceMoves, rowsOf(federationEnrollRows)}},
		{page: PageDaemons, id: "daemons", label: "Daemons", chord: "Shift+D", press: "shift+d", lettered: true, action: ShowDaemonsPage, second: SecondInspector, enter: enterDaemons, clear: clearDaemons,
			mode: daemonsMode, update: updateDaemons, list: ListNodeDaemons,
			moves:  pageMoves{mode: ModeDaemons, noun: "daemon", move: moveDaemon, sheet: [6]sheetLine{{sheetLettered, 2, "Move the cursor"}}},
			keymap: []keySegment{pageMoveActions, rowsOf(daemonsRows)}},
		{page: PageConfig, id: "config", label: "Config", chord: "Shift+K", press: "shift+k", lettered: true, action: ShowConfigPage, second: SecondInspector, enter: enterConfig, clear: clearConfig,
			mode: configMode, update: updateConfig, list: ListNodeConfig,
			moves:  pageMoves{mode: ModeConfig, noun: "file", move: moveConfig, sheet: [6]sheetLine{{sheetLettered, 2, "Move the cursor"}}},
			keymap: []keySegment{pageMoveActions, rowsOf(configRows)}},
		{page: PageCrunch, id: "crunch", label: CrunchPageTitle, chord: "7", action: ShowCrunchPage, second: SecondInspector, needs: "Crunch Page", shown: Model.CrunchPageShown,
			enter: enterCrunchPage, clear: clearCrunchPage, mode: crunchPageMode, update: updateCrunchPage, list: ListNodeCrunch,
			moves:  pageMoves{mode: ModeCrunchPage, noun: "question", move: moveCrunchQuestion, sheet: [6]sheetLine{{sheetCrunch, 1, "Go to the next question"}, {sheetCrunch, 2, "Go to the previous question"}}},
			keymap: []keySegment{pageMoveActions, rowsOf(crunchPageRows)}},
	}
	buildKeymap()
}

func pageMode(m Model) Mode {
	if mode := pageDefs[m.Page].mode; mode != nil {
		return mode(m)
	}
	return ""
}

func updatePages(m Model, msg Msg) (Model, []Cmd, bool) {
	for _, def := range pageDefs {
		if def.update != nil {
			if next, cmds, handled := def.update(m, msg); handled {
				return next, cmds, true
			}
		}
	}
	return m, nil, false
}

func boardMode(m Model) Mode {
	switch {
	case m.BoardShown():
		return ModeBoard
	case m.LaneViewShown() && m.Focus != ColumnDetail:
		return ModeLane
	}
	return ""
}

func inspectorMode(list, inspector Mode) func(Model) Mode {
	return func(m Model) Mode {
		if m.Focus == ColumnDetail {
			return inspector
		}
		return list
	}
}

func workflowsMode(m Model) Mode {
	if m.Focus == ColumnList {
		return ModeWorkflows
	}
	return ""
}

func pageMoveActions(def pageDef) []actionEntry {
	p := def.moves
	if p.mode == "" {
		return nil
	}
	modes := []Mode{p.mode}
	rows := [6]struct {
		action Action
		keys   []KeyLabel
		help   string
	}{
		{MoveDown, slices.Concat(keys("j", "j/↓", "down", "↓"), emacsDown), "move"},
		{MoveUp, slices.Concat(keys("k", "k/↑", "up", "↑"), emacsUp), "previous " + p.noun},
		{MoveFirst, slices.Concat(keys("g", "g", "home", "home"), firstRowKeys), "first " + p.noun},
		{MoveLast, slices.Concat(keys("shift+g", "⇧G", "end", "end"), lastRowKeys), "last " + p.noun},
		{PageUp, pageUpKeys, "page up"},
		{PageDown, pageDownKeys, "page down"},
	}
	entries := make([]actionEntry, len(rows))
	for i, row := range rows {
		entry := actionEntry{action: row.action, modes: modes, keys: row.keys, help: row.help,
			handle: pure(func(m Model) Model { return p.move(m, row.action) })}
		if p.sheet[i].text != "" {
			entry.sheet = []sheetLine{p.sheet[i]}
		}
		if row.action == MoveDown {
			entry.footer, entry.footerKey = modes, "↑↓"
		}
		entries[i] = entry
	}
	return entries
}

func pageScrollActions(def pageDef) []actionEntry {
	p := def.scroll
	if p.mode == "" {
		return nil
	}
	modes := []Mode{p.mode}
	return []actionEntry{
		{action: ScrollDown, modes: modes, keys: slices.Concat(keys("down", "↓", "j", "j/↓"), emacsDown), help: "scroll", footer: modes, footerKey: "↑↓",
			sheet: []sheetLine{p.sheet}, handle: scrolling(ColumnDetail, ScrollLineDown)},
		{action: ScrollUp, modes: modes, keys: slices.Concat(keys("up", "↑", "k", "k/↑"), emacsUp), help: "scroll up", handle: scrolling(ColumnDetail, ScrollLineUp)},
		{action: PageDown, modes: modes, keys: pageDownKeys, help: "page", handle: scrolling(ColumnDetail, ScrollPageDown)},
		{action: PageUp, modes: modes, keys: pageUpKeys, help: "page up", handle: scrolling(ColumnDetail, ScrollPageUp)},
	}
}

// pageModes are the modes where the Page keys work: wherever the main surface has the keyboard and no text is being typed, the
// Federation Page's leave, enrollment, browse and result screens included (the typed adoption confirmation is a card, not a mode
// of the surface). showPage holds the key back while one of their writes is out.
var pageModes = []Mode{ModeList, ModeBoard, ModeLane, ModeDetail, ModeCollections, ModeJobs, ModeJobInspector, ModeRuns, ModeRunInspector, ModeWorkflows, ModeAttention, ModeCredentials,
	ModeFederation, ModeFederationLeave, ModeFederationResult, ModeFederationPick, ModeFederationBrowse, ModeFederationPreview, ModeFederationRecovery, ModeDaemons, ModeConfig, ModeCrunchPage}

type PageBarEntry struct {
	ID, Label, Chord, Press string
	Current                 bool
	Count                   int
}

func (def pageDef) pressed() string {
	if def.press != "" {
		return def.press
	}
	return def.chord
}

func (m Model) PageBar() []PageBarEntry {
	entries := make([]PageBarEntry, 0, len(pageDefs))
	for _, def := range pageDefs {
		if def.page != m.Page && (def.lettered || def.shown != nil && !def.shown(m)) {
			continue
		}
		entry := PageBarEntry{ID: def.id, Label: def.label, Chord: def.chord, Press: def.pressed(), Current: def.page == m.Page}
		switch def.page {
		case PageAttention:
			entry.Count = len(m.Attention.Requests)
		case PageCrunch:
			entry.Count = len(m.CrunchQuestions())
		}
		entries = append(entries, entry)
	}
	return entries
}

// showPage is a Page's key: it leaves the current Page (back to Issues) and enters the target, and does nothing when the
// target is already current, or while a federation leave or enrollment is out: leaving the Page then would drop its answer.
func showPage(target Page) func(Model) (Model, []Cmd) {
	return func(m Model) (Model, []Cmd) {
		if shown := pageDefs[target].shown; m.Page == target || m.Federation.Leaving || m.Federation.Enrolling || shown != nil && !shown(m) {
			return m, nil
		}
		before := liveQuery(m)
		m, cmds := switchPage(m, target)
		if !sameCollectionQuery(before, liveQuery(m)) { // the Board reads without the status filter, the Issues Page with it
			var more []Cmd
			m, more = snapshotChanged(m)
			cmds = append(cmds, more...)
		}
		return m, cmds
	}
}

// showPageAct is a show-held-runs or show-jobs Pane action the Luau window hook sends: it shows the Page (Attention, where held runs
// are listed; Jobs). The window shows nothing else for a refused click, so that raises a toast; on the error screen, which already says
// what is wrong, the click does nothing.
func showPageAct(target Page) func(Model) (Model, []Cmd) {
	return func(m Model) (Model, []Cmd) {
		if m.Page == target {
			return m, nil
		}
		if !slices.Contains(pageModes, m.CurrentMode()) {
			if m.OnErrorScreen() && !m.covered() {
				return m, nil
			}
			m, wait := m.raiseToast(Toast{Text: "Close what is open to show the " + pageDefs[target].label + " Page."})
			return m, []Cmd{wait}
		}
		return showPage(target)(m)
	}
}

// switchPage is the one way onto a Page, the Issues Page included. It leaves the current Page, and for a Page that acts on the
// Pane's Project it then resolves the Project (see enterProjectPage), makes the Page current with the detail column's hidden
// flag remembered, the column hidden and focus on the list, and runs the Page's own enter. With no Project it stops on the Issues
// Page with the Menu's Projects open. A Lettered Page acts on no Project: it remembers the Page it was opened from, which stays
// the one to return to when another Lettered Page replaces it.
func switchPage(m Model, target Page) (Model, []Cmd) {
	from := m.Page
	if pageDefs[from].lettered {
		from = m.letteredFrom
	}
	m = m.leavePage()
	def := pageDefs[target]
	if def.enter == nil {
		return m, nil
	}
	var cmds []Cmd
	if def.needs != "" {
		var ok bool
		if m, cmds, ok = enterProjectPage(m, def.needs); !ok {
			return m, nil
		}
	}
	if def.lettered {
		m.letteredFrom = from
	}
	m.Page = target
	m.pageDetailHidden = m.DetailHidden()
	m.hidden = true
	m.Focus = ColumnList
	m, own := def.enter(m)
	return m, append(cmds, own...)
}

// leavePage is the one leave rule: it lands on the Issues Page from whichever Page is current (and does nothing on the Issues
// Page). The Page's own state is cleared. The detail column's hidden flag goes back to what it was before the Page, and the
// keys follow what the Page declares its second column to be: an inspector returns focus to the list, while the Issue detail
// keeps focus when it has it and then stays shown. The list scrolls to the selection and the selected Issue's detail loads again,
// as it was not kept fresh while the Page hid it.
func (m Model) leavePage() Model {
	m.PageSearch = PageSearchState{}
	if m.Page == PageIssues {
		return m
	}
	def := pageDefs[m.Page]
	if def.clear != nil {
		m = def.clear(m)
	}
	m.Page = PageIssues
	switch {
	case def.second == SecondInspector:
		if m.Focus == ColumnDetail {
			m.Focus = ColumnList
		}
		m.hidden = m.pageDetailHidden
	case m.Focus != ColumnDetail:
		m.hidden = m.pageDetailHidden
	}
	m.stale = true
	return m.revealInList(m.SelectedUID).WithVisibleSelection()
}

func pageActions() []actionEntry {
	entries := make([]actionEntry, len(pageDefs))
	for i, def := range pageDefs {
		entries[i] = actionEntry{action: def.action, modes: pageModes, keys: slices.Concat(keys(def.pressed(), def.chord), def.also), help: def.label + " page",
			sheet: []sheetLine{{sheetGlobal, 7, "Switch Page"}}, when: def.shown, handle: showPage(def.page)}
	}
	return entries
}
