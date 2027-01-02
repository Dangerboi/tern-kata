package model

import "slices"

// KeyLabel is one chord of an action entry and the label the footer and the help sheet show for it.
type KeyLabel struct{ Chord, Label string }

// actionEntry is everything the model knows about one main-surface action in the modes it is bound
// in: the list, the Issue detail, the Menu sidebar, the search modes and the keys that work
// everywhere. Keymap lookup, the help sheet and the footer read it, and the key dispatch calls handle.
// Adding a key to the main surface is adding one entry.
type actionEntry struct {
	action Action
	// modes is where the keys are bound; none means every mode, as for a global binding.
	modes []Mode
	// keys are the chords; the footer shows the first one only, the others are aliases.
	keys []KeyLabel
	// help is the footer's text for the entry, kata tui's word for it where kata has one.
	help string
	// footer is the modes whose footer shows the entry's first key and help; global for an entry with no modes.
	// footerKey, when set, is what the footer names instead of the first key's label: one hint for a pair, as ↑↓.
	footer    []Mode
	footerKey string
	// sheet are the help sheet lines the entry's keys appear on; none means the sheet does not list it.
	sheet  []sheetLine
	handle func(Model) (Model, []Cmd)
	// when, if set, says whether the entry is on offer for a model: an entry that is not on offer is left out of the footer and the
	// help sheet, and key dispatch does not call its handler (no Cmd, no Notice), so a handler needs no guard of its own.
	when func(Model) bool
	// label, if set, is the entry's words for a model, in place of help: the footer and the help sheet opened over a Page say them.
	label func(Model) string
	// footerLabel, if set, is the footer's words for a model, in place of help and label; the help sheet keeps its own line text.
	footerLabel func(Model) string
}

func keys(chordAndLabel ...string) []KeyLabel {
	list := make([]KeyLabel, 0, len(chordAndLabel)/2)
	for pair := range slices.Chunk(chordAndLabel, 2) {
		list = append(list, KeyLabel{pair[0], pair[1]}) // an odd list is a typo in the table: it panics at init, which every test runs
	}
	return list
}

// handler builders: a main-surface handler is a function of the model alone, the entry knows its action.
func pure(f func(Model) Model) func(Model) (Model, []Cmd) {
	return func(m Model) (Model, []Cmd) { return f(m), nil }
}

func boardMoving(action Action) func(Model) (Model, []Cmd) {
	return pure(func(m Model) Model { return moveOnBoard(m, action) })
}

func laneMoving(action Action, step int) func(Model) (Model, []Cmd) {
	return func(m Model) (Model, []Cmd) {
		if m.LaneViewShown() {
			return switchLane(m, step), nil
		}
		return boardMoving(action)(m)
	}
}

func cardMoving(dir int) func(Model) (Model, []Cmd) {
	return func(m Model) (Model, []Cmd) {
		if !m.OnBoard() || m.SelectedUID == "" {
			return m, nil
		}
		moved, cmds := moveCardBy(m, m.SelectedUID, dir)
		return moved, cmds
	}
}

func searchMoving(action Action) func(Model) (Model, []Cmd) {
	return pure(func(m Model) Model { return searchMove(m, action) })
}

func scrolling(column Column, by ScrollBy) func(Model) (Model, []Cmd) {
	return func(m Model) (Model, []Cmd) { return m, []Cmd{Scroll{Column: column, By: by}} }
}

func hierarchy(action Action) func(Model) (Model, []Cmd) {
	return pure(func(m Model) Model { return updateHierarchy(m, action) })
}

func fieldFor(action Action) func(Model) (Model, []Cmd) {
	return func(m Model) (Model, []Cmd) { return openField(m, action) }
}

func sidebarMoving(action Action) func(Model) (Model, []Cmd) {
	return pure(func(m Model) Model { return moveSidebar(m, action) })
}

func cursorMoving(action Action) func(Model) (Model, []Cmd) {
	return pure(func(m Model) Model { return m.moveCursor(action) })
}

func moveSidebar(m Model, action Action) Model {
	entries := m.SidebarEntries()
	if len(entries) == 0 {
		return m
	}
	moveCursor(&m.CollectionCursor, len(entries), action)
	return m
}

func sidebarOpen(m Model) (Model, []Cmd) {
	entries := m.SidebarEntries()
	if len(entries) == 0 {
		m.Focus = ColumnList
		return m, nil
	}
	return openEntry(m, entries[min(m.CollectionCursor, len(entries)-1)], false)
}

func menuBack(m Model) Model {
	if len(m.SidebarEntries()) > 0 {
		m, _ = menuUp(m, false)
	}
	return m
}

// laneEscLabel is the footer's word for esc in the Column view: back to the Board beside the column, or the Menu in a narrow Pane
// where the column is the Board itself.
func laneEscLabel(m Model) string {
	if m.Cols < SideBySideCols {
		return "Menu"
	}
	return "back"
}

var (
	issueModes     = []Mode{ModeList, ModeBoard, ModeLane, ModeDetail}
	listAndBoard   = []Mode{ModeList, ModeBoard, ModeLane}
	boardAndDetail = []Mode{ModeBoard, ModeLane, ModeDetail}
	listModes      = []Mode{ModeList, ModeLane}
	laneModes      = []Mode{ModeBoard, ModeLane}
	menuModes      = []Mode{ModeList, ModeBoard, ModeJobs, ModeRuns, ModeAttention, ModeCrunchPage}
	projectModes   = []Mode{ModeCollections, ModeList, ModeBoard, ModeLane, ModeDetail, ModeJobs, ModeJobInspector, ModeRuns, ModeRunInspector, ModeWorkflows, ModeAttention, ModeCredentials, ModeFederation, ModeDaemons, ModeConfig, ModeCrunchPage}
	jobsModes      = []Mode{ModeJobs, ModeJobInspector}
	runsModes      = []Mode{ModeRuns, ModeRunInspector}
	searching      = []Mode{ModeSearch, ModeSearchResults}
)

// The Emacs key sets every mode shares. They carry no label: the footer and the help sheet show only entries with a label, and
// the Shell help lists these aliases once in a footnote. The headless Tern the smoke harness drives delivers its Ctrl+<key>
// as meta+<key>, so each set carries a meta+ twin too. alt+v arrives as alt+v in both.
var (
	pageUpKeys   = keys("page_up", "pgup", "alt+v", "")
	pageDownKeys = keys("page_down", "pgdn", "ctrl+v", "", "meta+v", "")
	emacsDown    = keys("ctrl+n", "", "meta+n", "")
	emacsUp      = keys("ctrl+p", "", "meta+p", "")
	// firstRowKeys and lastRowKeys are kata's Emacs-style first and last row; the unlabelled chords are the forms a terminal may send them as.
	firstRowKeys = keys("ctrl+alt+<", "", "ctrl+alt+shift+<", "", "ctrl+alt+shift+,", "", "ctrl+meta+<", "", "ctrl+shift+meta+,", "")
	lastRowKeys  = keys("ctrl+alt+>", "", "ctrl+alt+shift+>", "", "ctrl+alt+shift+.", "", "ctrl+meta+>", "", "ctrl+shift+meta+.", "")
)

// global is the one mode an entry without modes binds in; footer: global puts the entry in every footer it is bound in.
var global = []Mode{""}

// mainActions lists the main-surface actions. A mode's footer shows its entries in this order, after kata tui's footers:
// moving and opening first, then what acts on the Issues, then layout, back, help and quit. The Pages' movement and scroll
// rows are generated from the Page table, which lists each Page's rows in footer order (see keymapRows).
var mainActions []actionEntry

var listRows = []actionEntry{
	{action: DrillIn, modes: listModes, keys: keys("enter", "enter"), help: "open", footer: listModes, footerKey: "enter", sheet: []sheetLine{{sheetGraph, 7, "Open the detail"}}, handle: drillIn},
	{action: FocusDetail, modes: listModes, keys: keys("tab", "tab"), help: "detail", footer: listModes, handle: pure(func(m Model) Model {
		if m.CanFocusDetail() {
			m.Focus = ColumnDetail
		}
		return m
	})},
	{action: ToggleExpansion, modes: []Mode{ModeList}, keys: keys("space", "space"), help: "expand", footer: []Mode{ModeList}, sheet: []sheetLine{{sheetGraph, 8, "Expand or collapse"}}, handle: hierarchy(ToggleExpansion)},
	{action: ToggleAllExpansion, modes: []Mode{ModeList}, keys: keys("shift+e", "⇧E"), help: "expand all", footer: []Mode{ModeList}, sheet: []sheetLine{{sheetGraph, 11, "Expand or collapse all"}}, handle: hierarchy(ToggleAllExpansion)},
	{action: ExpandIssue, modes: []Mode{ModeList}, keys: keys("right", "right"), help: "expand", sheet: []sheetLine{{sheetGraph, 9, "Expand the Issue"}}, handle: hierarchy(ExpandIssue)},
	{action: CollapseIssue, modes: []Mode{ModeList}, keys: keys("left", "left"), help: "collapse", sheet: []sheetLine{{sheetGraph, 10, "Collapse the Issue"}}, handle: hierarchy(CollapseIssue)},
	{action: ToggleBoard, modes: []Mode{ModeList, ModeCollections}, keys: keys("b", "b"), help: "Board", footer: []Mode{ModeList}, sheet: []sheetLine{{sheetBoard, 1, "Switch between Issues and Board"}}, handle: toggleBoard},
	{action: ToggleBoard, modes: laneModes, keys: keys("b", "b"), help: "list", footer: laneModes, sheet: []sheetLine{{sheetBoard, 1, "Switch between Issues and Board"}}, handle: toggleBoard},
	{action: MoveDown, modes: []Mode{ModeBoard}, keys: slices.Concat(keys("j", "j/↓", "down", "↓"), emacsDown), help: "move", footer: []Mode{ModeBoard}, footerKey: "↑↓", sheet: []sheetLine{{sheetBoard, 2, "Go to the next card"}}, handle: boardMoving(MoveDown)},
	{action: MoveUp, modes: []Mode{ModeBoard}, keys: slices.Concat(keys("k", "k/↑", "up", "↑"), emacsUp), help: "previous card", sheet: []sheetLine{{sheetBoard, 3, "Go to the previous card"}}, handle: boardMoving(MoveUp)},
	{action: NextLane, modes: laneModes, keys: keys("right", "→"), help: "column", footer: laneModes, footerKey: "←→", sheet: []sheetLine{{sheetBoard, 5, "Go to the next column"}}, handle: laneMoving(NextLane, 1)},
	{action: PreviousLane, modes: laneModes, keys: keys("left", "←"), help: "previous column", sheet: []sheetLine{{sheetBoard, 4, "Go to the previous column"}}, handle: laneMoving(PreviousLane, -1)},
	{action: MoveCardLeft, modes: laneModes, keys: keys("<", "<"), help: "previous column", sheet: []sheetLine{{sheetBoard, 6, "Move to the previous column"}}, handle: cardMoving(-1)},
	{action: MoveCardRight, modes: laneModes, keys: keys(">", ">"), help: "move card", footer: laneModes, footerKey: "<>", sheet: []sheetLine{{sheetBoard, 7, "Move to the next column"}}, handle: cardMoving(1)},
	{action: SelectParent, modes: laneModes, keys: keys("^", "^", "shift+^", "^"), help: "parent", sheet: []sheetLine{{sheetBoard, 11, "Select the parent's card"}}, handle: selectParent},
	{action: OpenLane, modes: []Mode{ModeBoard}, keys: keys("enter", "enter"), help: "open", footer: []Mode{ModeBoard}, sheet: []sheetLine{{sheetBoard, 8, "Open the column"}}, handle: pure(openLane)},
}

var jobsRows = []actionEntry{
	{action: FocusJobInspector, modes: []Mode{ModeJobs}, keys: keys("enter", "enter", "tab", "tab"), help: "inspect", footer: []Mode{ModeJobs}, footerKey: "enter", sheet: []sheetLine{{sheetJobs, 5, "Inspect the job"}}, handle: pure(focusInspector)},
	{action: ToggleArchivedJobs, modes: []Mode{ModeJobs}, keys: keys("a", "a"), help: "archived", footer: []Mode{ModeJobs}, sheet: []sheetLine{{sheetJobs, 6, "Show or hide archived jobs"}}, handle: pure(toggleArchivedJobs)},
	{action: ReloadJobs, modes: []Mode{ModeJobs, ModeJobInspector}, keys: keys("ctrl+r", "ctrl+r", "meta+r", ""), help: "reload", sheet: []sheetLine{{sheetJobs, 7, "Read the jobs again"}}, handle: reloadJobs},
	{action: OpenJobParent, modes: []Mode{ModeJobInspector}, keys: keys("enter", "enter"), help: "open parent", footer: []Mode{ModeJobInspector}, sheet: []sheetLine{{sheetJobs, 8, "Open the job's parent Issue"}}, handle: pure(openJobParent)},
}

var jobsRowsAfterScroll = []actionEntry{
	{action: JobInspectorBack, modes: []Mode{ModeJobInspector}, keys: keys("escape", "esc", "tab", "tab", "left", "←", "backspace", "⌫"), help: "back", footer: []Mode{ModeJobInspector}, sheet: []sheetLine{{sheetJobs, 10, "Go back to the job list"}}, handle: pure(inspectorBack)},
	{action: NewJobAction, modes: jobsModes, keys: keys("n", "n"), help: "new job", footer: []Mode{ModeJobs}, sheet: []sheetLine{{sheetJobs, 12, "New job"}}, handle: openNewJob},
	{action: EditJobAction, modes: jobsModes, keys: keys("e", "e"), help: "edit job", footer: []Mode{ModeJobs}, sheet: []sheetLine{{sheetJobs, 13, "Edit the job"}}, handle: openEditJob},
	{action: PauseJobAction, modes: jobsModes, keys: keys("p", "p"), help: "pause or resume", footer: []Mode{ModeJobs}, sheet: []sheetLine{{sheetJobs, 14, "Pause or resume the job"}}, handle: toggleJob},
	{action: ArchiveJobAction, modes: jobsModes, keys: keys("x", "x"), help: "archive", footer: []Mode{ModeJobs}, sheet: []sheetLine{{sheetJobs, 15, "Archive or restore the job"}}, handle: archiveJob},
	{action: NewIssueJobAction, modes: issueModes, keys: keys("shift+j", "⇧J"), help: "job", sheet: []sheetLine{{sheetJobs, 16, "New job on the Issue"}}, handle: openIssueJob},
	{action: RunsOfJob, modes: []Mode{ModeJobs, ModeJobInspector}, keys: keys("r", "r"), help: "runs", footer: []Mode{ModeJobs}, sheet: []sheetLine{{sheetJobs, 11, "Show the job's runs"}}, handle: runsOfJob},
	{action: OpenWorkerCard, modes: jobsModes, keys: keys("shift+w", "⇧W"), help: "worker", footer: []Mode{ModeJobs}, sheet: []sheetLine{{sheetJobs, 18, "Set up this machine's worker"}}, handle: openWorkerCard},
	{action: RunJobNowAction, modes: jobsModes, keys: keys("shift+r", "⇧R"), help: "run now", footer: []Mode{ModeJobs}, sheet: []sheetLine{{sheetJobs, 17, "Run the job now"}}, handle: runJobNow},
	{action: ResumeJobAction, modes: jobsModes, keys: keys("u", "u"), help: "resume failed", sheet: []sheetLine{{sheetJobs, 20, "Resume the paused job"}}, handle: resumePausedJob},
}

var runsRowsBeforeMovement = []actionEntry{
	{action: OpenRunSessionAction, modes: runsModes, keys: keys("o", "o"), help: "session", footer: runsModes, sheet: []sheetLine{{sheetRuns, 13, "Open the run's session"}}, handle: openRunSession},
	{action: ResumeRunAction, modes: runsModes, keys: keys("u", "u"), help: "resume", footer: runsModes, sheet: []sheetLine{{sheetRuns, 14, "Resume the held run"}}, handle: moveHeldRun(true)},
	{action: AbandonRunAction, modes: runsModes, keys: keys("shift+a", "⇧A"), help: "abandon", footer: runsModes, sheet: []sheetLine{{sheetRuns, 15, "Abandon or cancel the run"}}, handle: moveHeldRun(false)},
	{action: ReapRunAction, modes: runsModes, keys: keys("shift+x", "⇧X"), help: "reap", footer: runsModes, sheet: []sheetLine{{sheetRuns, 20, "Mark a stale run unknown"}}, handle: reapRun},
}

var runsRows = []actionEntry{
	{action: FocusJobInspector, modes: []Mode{ModeRuns}, keys: keys("enter", "enter", "tab", "tab"), help: "detail", footer: []Mode{ModeRuns}, footerKey: "enter", sheet: []sheetLine{{sheetRuns, 5, "Show the run's detail"}}, handle: inspectRun},
	{action: OpenRunIssue, modes: []Mode{ModeRuns, ModeRunInspector}, keys: keys("i", "i"), help: "issue", footer: []Mode{ModeRuns, ModeRunInspector}, sheet: []sheetLine{{sheetRuns, 6, "Open the run's Issue"}}, handle: pure(openRunIssue)},
	{action: FilterRunsByJob, modes: []Mode{ModeRuns, ModeRunInspector}, keys: keys("f", "f"), help: "job filter", footer: []Mode{ModeRuns}, sheet: []sheetLine{{sheetRuns, 7, "Filter runs to one job"}}, handle: pure(toggleRunJobFilter)},
	{action: CycleRunStatus, modes: []Mode{ModeRuns}, keys: keys("t", "t"), help: "status", footer: []Mode{ModeRuns}, sheet: []sheetLine{{sheetRuns, 19, "Cycle the runs' status filter"}}, handle: pure(cycleRunStatus)},
	{action: OlderRuns, modes: []Mode{ModeRuns}, keys: keys("m", "m"), help: "older", footer: []Mode{ModeRuns}, sheet: []sheetLine{{sheetRuns, 8, "Read older runs"}}, handle: olderRuns},
	{action: ToggleRunsTimeline, modes: []Mode{ModeRuns}, keys: keys("n", "n"), help: "since you looked", footer: []Mode{ModeRuns}, sheet: []sheetLine{{sheetRuns, 17, "Show runs since you looked"}}, handle: toggleRunsTimeline},
	{action: MarkRunsSeen, modes: []Mode{ModeRuns}, keys: keys("s", "s"), help: "mark seen", footer: []Mode{ModeRuns}, sheet: []sheetLine{{sheetRuns, 18, "Mark the runs as seen"}}, handle: markRunsSeen, when: canMarkRunsSeen},
	{action: ReloadRuns, modes: []Mode{ModeRuns, ModeRunInspector}, keys: keys("ctrl+r", "ctrl+r", "meta+r", ""), help: "reload", sheet: []sheetLine{{sheetRuns, 9, "Read the runs again"}}, handle: reloadRuns},
}

var mainRows = []actionEntry{
	{action: RunInspectorBack, modes: []Mode{ModeRunInspector}, keys: keys("escape", "esc", "tab", "tab", "left", "←", "backspace", "⌫"), help: "back", footer: []Mode{ModeRunInspector}, sheet: []sheetLine{{sheetRuns, 11, "Go back to the run list"}}, handle: pure(runInspectorBack)},
	{action: ScrollDown, modes: []Mode{ModeDetail}, keys: keys("down", "↓"), help: "scroll", footer: []Mode{ModeDetail}, footerKey: "↑↓", sheet: []sheetLine{{sheetChildren, 5, "Scroll the detail"}}, handle: scrolling(ColumnDetail, ScrollLineDown)},
	{action: ScrollUp, modes: []Mode{ModeDetail}, keys: keys("up", "↑"), help: "scroll up", sheet: []sheetLine{{sheetChildren, 4, "Scroll the detail"}}, handle: scrolling(ColumnDetail, ScrollLineUp)},
	{action: MoveDown, modes: []Mode{ModeDetail}, keys: slices.Concat(keys("j", "j/k"), emacsDown), help: "row", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetChildren, 2, "Move to a child"}}, handle: cursorMoving(MoveDown)},
	{action: MoveUp, modes: []Mode{ModeDetail}, keys: slices.Concat(keys("k", "k"), emacsUp), help: "previous row", sheet: []sheetLine{{sheetChildren, 3, "Move to a child"}}, handle: cursorMoving(MoveUp)},
	{action: NextActivityTab, modes: []Mode{ModeDetail}, keys: keys("tab", "tab", "ctrl+j", "", "meta+j", ""), help: "tab", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 1, "Go to the next tab"}}, handle: pure(func(m Model) Model { return m.cycleTab(true) })},
	{action: PreviousActivityTab, modes: []Mode{ModeDetail}, keys: keys("shift+tab", "shift+tab", "ctrl+k", "", "meta+k", ""), help: "previous tab", sheet: []sheetLine{{sheetDetail, 2, "Go to the previous tab"}}, handle: pure(func(m Model) Model { return m.cycleTab(false) })},
	{action: DrillIn, modes: []Mode{ModeDetail}, keys: keys("enter", "enter"), help: "open", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 3, "Open the linked Issue, job or attachment"}, {sheetChildren, 6, "Open the child, or show or hide the closed children"}}, handle: drillIn},
	{action: PageUp, modes: []Mode{ModeDetail}, keys: pageUpKeys, help: "scroll page up", handle: scrolling(ColumnDetail, ScrollPageUp)},
	{action: PageDown, modes: []Mode{ModeDetail}, keys: pageDownKeys, help: "page", footer: []Mode{ModeDetail}, footerKey: "pgup/pgdn", handle: scrolling(ColumnDetail, ScrollPageDown)},
	{action: MoveFirst, modes: []Mode{ModeDetail}, keys: slices.Concat(keys("g", "g", "home", "home"), firstRowKeys), help: "first row", handle: cursorMoving(MoveFirst)},
	{action: MoveLast, modes: []Mode{ModeDetail}, keys: slices.Concat(keys("shift+g", "⇧G", "end", "end"), lastRowKeys), help: "last row", handle: cursorMoving(MoveLast)},
	{action: MoveDown, modes: []Mode{ModeCollections}, keys: slices.Concat(keys("j", "j/↓", "down", "↓"), emacsDown), help: "move", footer: []Mode{ModeCollections}, footerKey: "↑↓", handle: sidebarMoving(MoveDown)},
	{action: MoveUp, modes: []Mode{ModeCollections}, keys: slices.Concat(keys("k", "k/↑", "up", "↑"), emacsUp), help: "previous", handle: sidebarMoving(MoveUp)},
	{action: MoveFirst, modes: []Mode{ModeCollections}, keys: slices.Concat(keys("g", "g", "home", "home"), firstRowKeys), help: "first", handle: sidebarMoving(MoveFirst)},
	{action: MoveLast, modes: []Mode{ModeCollections}, keys: slices.Concat(keys("shift+g", "⇧G", "end", "end"), lastRowKeys), help: "last", handle: sidebarMoving(MoveLast)},
	{action: PageUp, modes: []Mode{ModeCollections}, keys: pageUpKeys, help: "page up", handle: scrolling(ColumnCollections, ScrollPageUp)},
	{action: PageDown, modes: []Mode{ModeCollections}, keys: pageDownKeys, help: "page down", handle: scrolling(ColumnCollections, ScrollPageDown)},
	{action: DrillIn, modes: []Mode{ModeCollections}, keys: keys("enter", "enter"), help: "open", footer: []Mode{ModeCollections}, handle: sidebarOpen},
	{action: MenuBack, modes: []Mode{ModeCollections}, keys: keys("escape", "esc", "backspace", "⌫"), help: "back", footer: []Mode{ModeCollections}, handle: pure(menuBack)},
	{action: EditViewAction, modes: []Mode{ModeCollections}, keys: keys("f2", "f2"), help: "edit view", footer: []Mode{ModeCollections}, sheet: []sheetLine{{sheetMenu, 1, "Edit the saved view"}}, when: Model.CursorOnSavedView, handle: pure(func(m Model) Model { return editSavedView(m, false) })},
	{action: AskDeleteView, modes: []Mode{ModeCollections}, keys: keys("ctrl+d", "ctrl+d", "meta+d", ""), help: "delete view", footer: []Mode{ModeCollections}, sheet: []sheetLine{{sheetMenu, 2, "Delete the saved view"}}, when: Model.CursorOnSavedView, handle: pure(func(m Model) Model { return askDeleteView(m, false) })},
	{action: SearchEnter, modes: []Mode{ModeSearch}, keys: keys("enter", "enter"), help: "results", footer: []Mode{ModeSearch}, handle: searchEnter},
	{action: SearchBack, modes: []Mode{ModeSearch}, keys: keys("escape", "esc"), help: "cancel search", footer: []Mode{ModeSearch}, handle: searchBack},
	{action: ToggleSearchMeaning, modes: searching, keys: keys("ctrl+t", "ctrl+t", "meta+t", ""), help: "by meaning", label: searchMeaningLabel, footerLabel: searchMeaningFooter, footer: searching, sheet: []sheetLine{{sheetFilters, 5, "Search by meaning or by words"}}, handle: toggleSearchMeaning},
	{action: TurnOnSearchMeaning, modes: searching, keys: keys("ctrl+o", "ctrl+o", "meta+o", ""), help: "turn on by meaning", footer: searching, sheet: []sheetLine{{sheetFilters, 6, "Turn on search by meaning"}}, handle: openEmbeddingsCard, when: Model.SearchTurnOnOffered},
	{action: MoveUp, modes: []Mode{ModeSearch}, keys: slices.Concat(keys("up", "up"), emacsUp), help: "previous result", handle: searchMoving(MoveUp)},
	{action: MoveDown, modes: []Mode{ModeSearch}, keys: slices.Concat(keys("down", "down"), emacsDown), help: "next result", handle: searchMoving(MoveDown)},
	{action: DeleteInput, modes: []Mode{ModeSearch}, keys: keys("backspace", "backspace"), help: "delete", handle: searchErasing(DeleteInput)},
	{action: ClearInput, modes: []Mode{ModeSearch}, keys: keys("ctrl+u", "ctrl+u"), help: "clear search", handle: searchErasing(ClearInput)},
	{action: PageUp, modes: searching, keys: pageUpKeys, help: "page up", handle: searchMoving(PageUp)},
	{action: PageDown, modes: searching, keys: pageDownKeys, help: "page down", handle: searchMoving(PageDown)},
	{action: MoveUp, modes: []Mode{ModeSearchResults}, keys: slices.Concat(keys("up", "up"), emacsUp), help: "previous result", footer: []Mode{ModeSearchResults}, handle: searchMoving(MoveUp)},
	{action: MoveDown, modes: []Mode{ModeSearchResults}, keys: slices.Concat(keys("down", "down"), emacsDown), help: "next result", footer: []Mode{ModeSearchResults}, handle: searchMoving(MoveDown)},
	{action: SearchEnter, modes: []Mode{ModeSearchResults}, keys: keys("enter", "enter"), help: "commit search", footer: []Mode{ModeSearchResults}, handle: searchEnter},
	{action: SearchBack, modes: []Mode{ModeSearchResults}, keys: keys("escape", "esc"), help: "edit query", footer: []Mode{ModeSearchResults}, handle: searchBack},
	{action: SearchQuery, modes: []Mode{ModeSearchResults}, keys: keys("/", "/"), help: "edit query", handle: pure(func(m Model) Model { m.Search.Results = false; return m })},
	{action: SearchPage, modes: []Mode{ModeJobs}, keys: keys("/", "/"), help: "search", sheet: []sheetLine{{sheetJobs, 19, "Search jobs"}}, handle: pure(openPageSearch)},
	{action: SearchPage, modes: []Mode{ModeRuns}, keys: keys("/", "/"), help: "search", sheet: []sheetLine{{sheetRuns, 16, "Search runs"}}, handle: pure(openPageSearch)},
	{action: SearchPage, modes: []Mode{ModeWorkflows}, keys: keys("/", "/"), help: "search", sheet: []sheetLine{{sheetWorkflows, 10, "Search workflows"}}, handle: pure(openPageSearch)},
	{action: PageSearchKeep, modes: []Mode{ModePageSearch}, keys: keys("enter", "enter"), help: "keep search", footer: []Mode{ModePageSearch}, handle: pure(pageSearchKeep)},
	{action: PageSearchClear, modes: []Mode{ModePageSearch}, keys: keys("escape", "esc"), help: "end search", footer: []Mode{ModePageSearch}, handle: pure(clearPageSearch)},
	{action: MoveUp, modes: []Mode{ModePageSearch}, keys: slices.Concat(keys("up", "up"), emacsUp), help: "previous row", handle: pageSearchMoving(MoveUp)},
	{action: MoveDown, modes: []Mode{ModePageSearch}, keys: slices.Concat(keys("down", "down"), emacsDown), help: "next row", handle: pageSearchMoving(MoveDown)},
	{action: PageUp, modes: []Mode{ModePageSearch}, keys: pageUpKeys, help: "page up", handle: pageSearchMoving(PageUp)},
	{action: PageDown, modes: []Mode{ModePageSearch}, keys: pageDownKeys, help: "page down", handle: pageSearchMoving(PageDown)},
	{action: DeleteInput, modes: []Mode{ModePageSearch}, keys: keys("backspace", "backspace"), help: "delete", handle: pageSearchErasing(DeleteInput)},
	{action: ClearInput, modes: []Mode{ModePageSearch}, keys: keys("ctrl+u", "ctrl+u"), help: "clear search", handle: pageSearchErasing(ClearInput)},
	{action: NewIssue, modes: issueModes, keys: keys("n", "n"), help: "new", footer: listAndBoard, sheet: []sheetLine{{sheetGraph, 12, "New Issue"}}, handle: func(m Model) (Model, []Cmd) { return openCreate(m, false) }},
	{action: SearchIssues, modes: listAndBoard, keys: keys("/", "/"), help: "search", footer: listAndBoard, sheet: []sheetLine{{sheetFilters, 1, "Search Issues"}}, handle: pure(openSearch)},
	{action: OpenFilterForm, modes: listAndBoard, keys: keys("f", "f"), help: "filter", footer: listAndBoard, sheet: []sheetLine{{sheetFilters, 3, "Filter Issues"}}, handle: pure(openFilterForm)},
	{action: CycleStatus, modes: []Mode{ModeList}, keys: keys("s", "s"), help: "status filter", footer: []Mode{ModeList}, sheet: []sheetLine{{sheetFilters, 2, "Cycle the status filter"}}, handle: cycleStatus},
	{action: ToggleIssueView, modes: []Mode{ModeList}, keys: keys("v", "v"), help: "view", footerLabel: issueViewLabel, footer: []Mode{ModeList}, sheet: []sheetLine{{sheetGraph, 13, "Switch between flat and nested"}}, handle: hierarchy(ToggleIssueView)},
	{action: ToggleGraphOrder, modes: []Mode{ModeList}, keys: keys("o", "o"), help: "graph order", footer: []Mode{ModeList}, sheet: []sheetLine{{sheetGraph, 16, "Switch the graph order"}}, handle: hierarchy(ToggleGraphOrder)},
	{action: ClearFilters, modes: listAndBoard, keys: keys("c", "c"), help: "clear", footer: listAndBoard, sheet: []sheetLine{{sheetFilters, 4, "Clear the filters"}}, handle: clearFilters},
	{action: EditBody, modes: issueModes, keys: keys("e", "e"), help: "edit", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 5, "Edit the body"}}, handle: pure(func(m Model) Model { return startDraft(m, false) })},
	{action: AddComment, modes: []Mode{ModeDetail}, keys: keys("c", "c"), help: "comment", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 6, "New comment"}}, handle: pure(func(m Model) Model { return startDraft(m, true) })},
	{action: ReplyAction, modes: []Mode{ModeDetail}, keys: keys("shift+r", "⇧R"), help: "reply to comment", sheet: []sheetLine{{sheetDetail, 15, "Reply to the comment"}}, handle: pure(startReply)},
	{action: AskAgentAboutComment, modes: []Mode{ModeDetail}, keys: keys("m", "m"), help: "ask agent", sheet: []sheetLine{{sheetDetail, 23, "Ask the agent to answer"}}, handle: askAgentAboutComment},
	{action: NextCommentLink, modes: []Mode{ModeDetail}, keys: keys("]", "]"), footerKey: "[/]", help: "comment links", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 21, "Go to the next comment link"}}, handle: pure(stepCommentLink(true))},
	{action: PrevCommentLink, modes: []Mode{ModeDetail}, keys: keys("[", "["), help: "previous comment link", sheet: []sheetLine{{sheetDetail, 22, "Go to the previous comment link"}}, handle: pure(stepCommentLink(false))},
	{action: AddLabelAction, modes: issueModes, keys: keys("+", "+"), help: "label", footer: boardAndDetail, sheet: []sheetLine{{sheetDetail, 8, "Add a label"}}, handle: fieldFor(AddLabelAction)},
	{action: RemoveLabelAction, modes: issueModes, keys: keys("-", "-"), help: "unlabel", footer: boardAndDetail, sheet: []sheetLine{{sheetDetail, 9, "Remove a label"}}, handle: fieldFor(RemoveLabelAction)},
	{action: AttachFileAction, modes: issueModes, keys: keys("@", "@", "shift+@", "@"), help: "attach", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 10, "Attach a file"}}, handle: fieldFor(AttachFileAction)},
	{action: UndoAction, modes: issueModes, keys: keys("u", "u"), help: "undo", footer: issueModes, sheet: []sheetLine{{sheetDetail, 25, "Undo the last change"}}, handle: startUndo},
	{action: OpenAttachmentSystemAction, modes: []Mode{ModeDetail}, keys: keys("o", "o"), help: "system app", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 41, "Open the attachment in the system app"}}, handle: attachmentHandler(OpenAttachmentSystemAction), when: Model.attachmentOnCursor},
	{action: OpenAttachmentBesideAction, modes: []Mode{ModeDetail}, keys: keys("v", "v"), help: "beside", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 40, "Open the attachment beside the Pane"}}, handle: attachmentHandler(OpenAttachmentBesideAction), when: Model.attachmentOnCursor},
	{action: SaveAttachmentAction, modes: []Mode{ModeDetail}, keys: keys("s", "s"), help: "save", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 42, "Save the attachment to Downloads"}}, handle: attachmentHandler(SaveAttachmentAction), when: Model.attachmentOnCursor},
	{action: CopyAttachmentAction, modes: []Mode{ModeDetail}, keys: keys("y", "y"), help: "copy", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 43, "Copy the attachment's path or command"}}, handle: attachmentHandler(CopyAttachmentAction), when: Model.attachmentOnCursor},
	{action: UnlinkAttachmentAction, modes: []Mode{ModeDetail}, keys: keys("z", "z"), help: "unlink…", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 44, "Unlink the attachment"}}, handle: attachmentHandler(UnlinkAttachmentAction), when: Model.attachmentOnCursor},
	{action: DetachFileAction, modes: issueModes, keys: keys("shift+u", "⇧U"), help: "unlink by name", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 11, "Unlink an attachment by name"}}, handle: fieldFor(DetachFileAction)},
	{action: AssignOwnerAction, modes: issueModes, keys: keys("a", "a"), help: "owner", footer: boardAndDetail, sheet: []sheetLine{{sheetDetail, 12, "Assign the owner"}}, handle: fieldFor(AssignOwnerAction)},
	{action: ClearOwnerAction, modes: issueModes, keys: keys("shift+a", "⇧A"), help: "unassign", footer: boardAndDetail, sheet: []sheetLine{{sheetDetail, 13, "Clear the owner"}}, handle: fieldFor(ClearOwnerAction)},
	{action: NotifyOnUnblockAction, modes: issueModes, keys: keys("shift+b", "⇧B"), help: "unblock notice", sheet: []sheetLine{{sheetDetail, 45, "Turn the unblock notice on or off"}}, handle: notifyOnUnblock},
	{action: OpenClose, modes: issueModes, keys: keys("x", "x"), help: "close", footer: issueModes, sheet: []sheetLine{{sheetGraph, 14, "Close the Issue"}}, handle: pure(openClose)},
	{action: ReopenAction, modes: issueModes, keys: keys("r", "r"), help: "reopen", footer: issueModes, sheet: []sheetLine{{sheetGraph, 15, "Reopen the Issue"}}, handle: reopenIssue},
	{action: OpenAgentCardAction, modes: issueModes, keys: keys("w", "w"), help: "agents", sheet: []sheetLine{{sheetGraph, 17, "Start or go to an agent"}}, handle: openAgent},
	{action: OpenCrunchCard, modes: []Mode{ModeList, ModeDetail, ModeCrunchPage}, keys: keys("shift+z", "⇧Z"), help: "crunch", sheet: []sheetLine{{sheetGraph, 18, "Start or watch a Crunch run"}}, handle: openCrunchCard, when: Model.CrunchOffered},
	{action: BroadcastAgents, modes: issueModes, keys: keys("shift+s", "⇧S"), help: "message agents", sheet: []sheetLine{{sheetDetail, 32, "Message the Issue's agents"}}, handle: openAgentBroadcast},
	{action: SetParentAction, modes: issueModes, keys: keys("p", "p"), help: "parent", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 7, "Set the parent"}}, handle: fieldFor(SetParentAction)},
	{action: TimedAssignAction, modes: []Mode{ModeDetail}, keys: keys("t", "t"), help: "timed assignment", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 20, "Assign to yourself for a time"}}, handle: fieldFor(TimedAssignAction)},
	{action: AddBlockerAction, modes: []Mode{ModeDetail}, keys: keys("b", "b"), help: "blocks", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 18, "Add a blocking link"}}, handle: fieldFor(AddBlockerAction)},
	{action: AddRelatedAction, modes: []Mode{ModeDetail}, keys: keys("l", "l"), help: "related", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 19, "Add a related link"}}, handle: fieldFor(AddRelatedAction)},
	{action: PriorityAction, modes: issueModes, keys: keys("!", "!"), help: "priority", footer: issueModes, sheet: []sheetLine{{sheetDetail, 14, "Set the priority"}}, handle: fieldFor(PriorityAction)},
	{action: OpenDates, modes: issueModes, keys: keys("d", "d"), help: "dates", footer: issueModes, sheet: []sheetLine{{sheetDetail, 17, "Set the dates"}}, handle: pure(openDates)},
	{action: OpenMoveProject, modes: issueModes, keys: keys("shift+m", "⇧M"), help: "to Project", footer: issueModes, sheet: []sheetLine{{sheetDetail, 30, "Move to Project"}}, handle: pure(openMoveProject)},
	{action: OpenDelete, modes: issueModes, keys: keys("shift+x", "⇧X"), help: "delete", sheet: []sheetLine{{sheetDetail, 31, "Delete the Issue"}}, handle: pure(openDelete), when: notIssueScoped},
	{action: OpenRecurrenceAction, modes: issueModes, keys: keys("shift+o", "⇧O"), help: "make or change recurrence", sheet: []sheetLine{{sheetDetail, 16, "Set the recurrence"}}, handle: pure(openRecurrence)},
	{action: NewChild, modes: issueModes, keys: keys("shift+n", "⇧N"), help: "child", footer: issueModes, sheet: []sheetLine{{sheetChildren, 1, "New child"}}, handle: func(m Model) (Model, []Cmd) { return openCreate(m, true) }},
	{action: ToggleDetail, modes: []Mode{ModeList, ModeLane, ModeDetail}, keys: keys("shift+l", "⇧L"), help: "layout", footer: []Mode{ModeList, ModeLane, ModeDetail}, sheet: []sheetLine{{sheetGlobal, 6, "Switch the layout"}}, handle: pure(Model.toggleDetail)},
	{action: ShowMenu, modes: menuModes, keys: keys("escape", "esc"), help: "Menu", footer: menuModes, sheet: []sheetLine{{sheetGlobal, 5, "Open the Menu or end the search"}}, handle: pageSearchEscape},
	{action: DrillOut, modes: menuModes, keys: keys("backspace", "⌫"), help: "back", handle: backWithoutMenu},
	{action: DrillOut, modes: []Mode{ModeLane}, keys: keys("escape", "esc", "backspace", "⌫"), help: "back", footerLabel: laneEscLabel, footer: []Mode{ModeLane}, sheet: []sheetLine{{sheetBoard, 10, "Go back to the Board or the Menu"}}, handle: laneBack},
	{action: DrillOut, modes: []Mode{ModeDetail}, keys: keys("escape", "esc", "left", "←", "backspace", "⌫"), help: "back", footer: []Mode{ModeDetail}, sheet: []sheetLine{{sheetDetail, 4, "Go back"}}, handle: drillOut},
	{action: OpenProjects, modes: projectModes, keys: keys("shift+p", "⇧P"), help: "Projects", sheet: []sheetLine{{sheetMenu, 3, "Show Projects"}}, handle: openProjects},
	{action: OpenInbox, modes: projectModes, keys: keys("shift+i", "⇧I"), help: "Inbox", sheet: []sheetLine{{sheetMenu, 4, "Show the Inbox"}}, handle: openInbox},
	{action: RetryAction, modes: []Mode{ModeError}, keys: keys("ctrl+r", "ctrl+r"), help: "retry daemon", footer: []Mode{ModeError}, handle: func(m Model) (Model, []Cmd) { return updateLive(m, Retry{}) }},
	{action: ShowMenu, modes: []Mode{ModeError}, keys: keys("escape", "esc"), help: "Menu", footer: []Mode{ModeError}, handle: pure(openPicker)},
	{action: ShowDaemonsPage, modes: []Mode{ModeError}, keys: keys("shift+d", "⇧D"), help: "Daemons", handle: showPage(PageDaemons)},
	{action: CloseHelp, modes: []Mode{ModeHelp}, keys: keys("escape", "esc", "backspace", "⌫"), help: "close help", footer: []Mode{ModeHelp}, handle: pure(func(m Model) Model { m.HelpOpen = false; return m })},
	{action: ToggleHelp, keys: keys("?", "?", "shift+?", "?"), help: "help", footer: global, sheet: []sheetLine{{sheetGlobal, 1, "Show help"}}, handle: pure(func(m Model) Model { m.HelpOpen = !m.HelpOpen; return m })},
	{action: QuitAction, keys: keys("q", "q"), help: "quit", footer: global, sheet: []sheetLine{{sheetGlobal, 2, "Quit, asking first"}}, handle: pure(askQuit)},
	{action: QuitNowAction, keys: keys("ctrl+c", "ctrl+c", "meta+c", ""), help: "quit at once", sheet: []sheetLine{{sheetGlobal, 3, "Quit now"}}, handle: pure(quitNow)},
	{action: ConfirmDeleteViewAction, modes: []Mode{ModeDeleteView}, keys: keys("y", "y"), help: "delete view", footer: []Mode{ModeDeleteView}, handle: confirmDeleteView},
	{action: KeepViewAction, modes: []Mode{ModeDeleteView}, keys: keys("n", "n", "escape", "esc"), help: "keep view", footer: []Mode{ModeDeleteView}, handle: pure(dismissDeleteQuestion)},
	{action: QuitNowAction, modes: []Mode{ModeDeleteView}, keys: keys("ctrl+c", "ctrl+c", "meta+c", ""), help: "quit at once", handle: pure(quitNow)},
	{action: ConfirmUnlinkAttachmentAction, modes: []Mode{ModeUnlinkAttachment}, keys: keys("y", "y"), help: "unlink", footer: []Mode{ModeUnlinkAttachment}, handle: confirmUnlinkAttachment},
	{action: KeepAttachmentAction, modes: []Mode{ModeUnlinkAttachment}, keys: keys("n", "n", "escape", "esc"), help: "keep", footer: []Mode{ModeUnlinkAttachment}, handle: pure(func(m Model) Model { m.AskUnlink = nil; return m })},
	{action: QuitNowAction, modes: []Mode{ModeUnlinkAttachment}, keys: keys("ctrl+c", "ctrl+c", "meta+c", ""), help: "quit at once", handle: pure(quitNow)},
	{action: ConfirmNoticeRestartAction, modes: []Mode{ModeNoticeRestart}, keys: keys("y", "y"), help: "restart", footer: []Mode{ModeNoticeRestart}, handle: confirmNoticeRestart},
	{action: DeclineNoticeRestartAction, modes: []Mode{ModeNoticeRestart}, keys: keys("n", "n", "escape", "esc"), help: "not now", footer: []Mode{ModeNoticeRestart}, handle: pure(func(m Model) Model { m.Versions.askRestart = false; return m })},
	{action: QuitNowAction, modes: []Mode{ModeNoticeRestart}, keys: keys("ctrl+c", "ctrl+c", "meta+c", ""), help: "quit at once", handle: pure(quitNow)},
	{action: ConfirmQuitAction, modes: []Mode{ModeQuit}, keys: keys("y", "y"), help: "quit", footer: []Mode{ModeQuit}, handle: pure(quitNow)},
	{action: QuitNowAction, modes: []Mode{ModeQuit}, keys: keys("ctrl+c", "ctrl+c", "meta+c", ""), help: "quit at once", handle: pure(quitNow)},
	{action: StayAction, modes: []Mode{ModeQuit}, keys: keys("n", "n", "escape", "esc"), help: "stay", footer: []Mode{ModeQuit}, handle: pure(func(m Model) Model { m.AskQuit = false; return m })},
}

// Keymap is every binding: the Popup cards' keys, then the main-surface actions' keys, expanded from
// mainActions. Empty Mode is global; otherwise the binding is active only in that mode.
var Keymap []Binding

// buildKeymap expands the main actions into the Keymap. The Page table calls it from its init, once the table exists.
func buildKeymap() {
	mainActions = slices.Concat(keymapRows(), pageActions())
	cards = buildCards()
	Keymap = withFieldEditing(withHeadlessTwins(cardBindings))
	for i := range mainActions {
		entry := &mainActions[i]
		for _, mode := range orGlobal(entry.modes) {
			for j, key := range entry.keys {
				help := entry.help
				if key.Label == "" {
					help += headlessNote
				}
				label := key.Label
				if j == 0 && entry.footerKey != "" {
					label = entry.footerKey
				}
				Keymap = append(Keymap, Binding{Chord: key.Chord, Key: label, Action: entry.action, Help: help, Mode: mode, ShowInFooter: slices.Contains(entry.footer, mode) && j == 0, entry: entry})
			}
		}
	}
}

func orGlobal(list []Mode) []Mode {
	if len(list) == 0 {
		return global
	}
	return list
}

func quitNow(m Model) Model {
	if m.ConfigPage.Switching {
		return refuseQuitDuringSwitch(m)
	}
	m.Quitting, m.AskQuit = true, false
	return m
}

func askQuit(m Model) Model {
	if m.ConfigPage.Switching {
		return refuseQuitDuringSwitch(m)
	}
	if m.QuitAtOnce {
		return quitNow(m)
	}
	m.AskQuit, m.HelpOpen = true, false
	return m
}

func openInbox(m Model) (Model, []Cmd) {
	return openEntry(m, PickerEntry{Collection: InboxCollection()}, false)
}

// issueViewLabel is the footer's word for the V key: the view it switches to, not the one shown.
func issueViewLabel(m Model) string {
	if m.Flat {
		return "nested"
	}
	return "flat"
}
