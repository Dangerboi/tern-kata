package model

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	ModePicker Mode   = "picker"
	OpenPicker Action = "open-picker"
	// MenuOnNotice is the value of an OpenPicker click that opens the Menu with the cursor on the first version notice, as the
	// top bar's update chip does.
	MenuOnNotice = "notice"
	// ShowMenu is the key that opens the Menu from the list; a click on the top bar's Menu button is OpenPicker.
	ShowMenu       Action = "show-menu"
	OpenProjects   Action = "open-projects"
	OpenInbox      Action = "open-inbox"
	ClosePicker    Action = "close-picker"
	PickCollection Action = "pick-collection"
)

type MenuLevel int

const (
	MenuTop MenuLevel = iota
	MenuViews
	MenuProjects
)

type PickerState struct {
	Open   bool
	Filter string
	Caret  Caret
	Cursor int
	Level  MenuLevel
}

type PickerSelected struct{ Key string }

func (PickerSelected) msg() {}

// Key names a Collection in rendered rows, matching Tern's node ids.
func (c Collection) Key() string {
	if c.IsProject() {
		return "project." + c.ProjectUID
	}
	return c.View
}

const (
	ProjectsKey   = "projects"
	ProjectsTitle = "Projects"
	ViewsKey      = "views"
	ViewsTitle    = "Views"
	BackKey       = "back"
	BackTitle     = "Back"
)

type EntryKind int

const (
	EntryCollection EntryKind = iota
	EntryNewProject
	EntryProjects
	EntryViews
	EntryBack
	EntryLettered // a Lettered Page, named by PickerEntry.Page
	EntryRestore
	EntryNewView
	EntrySavedView // a saved view: Title is its name and Index its place in SavedViews
	EntryNotice    // a version notice: Title is its headline and Index its VersionNoticeKind
	EntryRetry     // the daemon error screen's Menu: read from the daemon again
	EntryQuit      // the daemon error screen's Menu: quit the Pane
	EntryCrunch    // the Crunch card for the Project shown
)

// The Sections of the Menu's top level: each one after the first is drawn under a labelled divider. The unlabelled section holds
// the bound Project, Views and Projects.
const (
	SectionPages   = "Pages"
	SectionActions = "Actions"
	SectionUpdates = "Updates"
)

type PickerEntry struct {
	Collection
	Kind  EntryKind
	Index int
	Page  Page
	// Section names the divider the row sits under at the top level; "" for the unlabelled rows.
	Section string
	// Hint is the keycap that opens a Lettered Page, "" for every other row.
	Hint string
}

func (e PickerEntry) Key() string {
	switch e.Kind {
	case EntryLettered:
		return "page." + pageDefs[e.Page].id
	case EntryRestore:
		return RestoreKey
	case EntryCrunch:
		return "crunch"
	case EntryNewView:
		return NewViewKey
	case EntrySavedView:
		return viewKeyPrefix + strconv.Itoa(e.Index)
	case EntryNotice:
		return noticeKeyPrefix + strconv.Itoa(e.Index)
	case EntryRetry:
		return "retry"
	case EntryQuit:
		return "quit"
	case EntryNewProject:
		return NewProjectKey
	case EntryProjects:
		return ProjectsKey
	case EntryViews:
		return ViewsKey
	case EntryBack:
		return BackKey
	}
	return e.Collection.Key()
}

func (e PickerEntry) IsCollection() bool { return e.Kind == EntryCollection }

// A filter ignores the level and lists every matching title flat (any case). The sidebar keeps a Back row on its sublevels, as it has
// no button for it; the popup has the button and esc, so it lists none, and puts the current Project first on the Projects level.
func (m Model) menuEntries(level MenuLevel, filter string, popup bool) []PickerEntry {
	if m.Err != nil && !m.OnDaemons() {
		return m.errorMenuEntries(filter)
	}
	if len(m.Collections) == 0 {
		return nil
	}
	filter = strings.ToLower(filter)
	match := func(title string) bool { return strings.Contains(strings.ToLower(title), filter) }
	entries := make([]PickerEntry, 0, len(m.Collections)+8)
	if level != MenuTop && filter == "" {
		if !popup {
			entries = append(entries, PickerEntry{Collection: Collection{Title: BackTitle}, Kind: EntryBack})
		}
		for _, c := range m.Collections {
			if c.IsProject() == (level == MenuProjects) {
				entries = append(entries, PickerEntry{Collection: c})
			}
		}
		if popup && level == MenuProjects {
			slices.SortStableFunc(entries, func(a, b PickerEntry) int {
				return cmp.Compare(boolRank(b.Collection == m.Collection), boolRank(a.Collection == m.Collection))
			})
		}
		if level == MenuViews {
			entries = append(entries, m.savedViewEntries(func(string) bool { return true })...)
			entries = append(entries, PickerEntry{Collection: Collection{Title: NewViewTitle}, Kind: EntryNewView})
		}
		return entries
	}
	pinned := func(c Collection) bool { return m.Bound && c.IsProject() && c.ProjectUID == m.Project.UID }
	// At the top only the bound Project is a row of its own; a filter finds every Collection.
	for _, wantPinned := range []bool{true, false} {
		for _, c := range m.Collections {
			if pinned(c) == wantPinned && (wantPinned || filter != "") && match(c.Title) {
				entries = append(entries, PickerEntry{Collection: c})
			}
		}
	}
	if filter != "" {
		entries = append(entries, m.savedViewEntries(match)...)
	}
	if match(ViewsTitle) {
		entries = append(entries, PickerEntry{Collection: Collection{Title: ViewsTitle}, Kind: EntryViews})
	}
	if match(ProjectsTitle) {
		entries = append(entries, PickerEntry{Collection: Collection{Title: ProjectsTitle}, Kind: EntryProjects})
	}
	for _, def := range pageDefs {
		if (def.lettered || def.shown != nil && def.shown(m)) && match(def.label) {
			entries = append(entries, PickerEntry{Collection: Collection{Title: def.label}, Kind: EntryLettered, Page: def.page, Section: SectionPages, Hint: def.chord})
		}
	}
	if _, ok := m.crunchProject(); ok && popup && match(CrunchCardTitle) {
		entries = append(entries, PickerEntry{Collection: Collection{Title: CrunchCardTitle}, Kind: EntryCrunch, Section: SectionActions})
	}
	if match(RestoreTitle) && !m.IssueScoped {
		entries = append(entries, PickerEntry{Collection: Collection{Title: RestoreTitle}, Kind: EntryRestore, Section: SectionActions})
	}
	if match(NewProjectTitle) {
		entries = append(entries, PickerEntry{Collection: Collection{Title: NewProjectTitle}, Kind: EntryNewProject, Section: SectionActions})
	}
	if filter != "" && match(NewViewTitle) {
		entries = append(entries, PickerEntry{Collection: Collection{Title: NewViewTitle}, Kind: EntryNewView})
	}
	for _, notice := range m.VersionNotices() {
		if match(notice.Headline) {
			entries = append(entries, PickerEntry{Collection: Collection{Title: notice.Headline}, Kind: EntryNotice, Index: int(notice.Kind), Section: SectionUpdates})
		}
	}
	return entries
}

// errorMenuEntries is the Menu while a daemon error stands: no Collection is known, so it offers what works without one, the
// Daemons Page, a retry and quit.
func (m Model) errorMenuEntries(filter string) []PickerEntry {
	filter = strings.ToLower(filter)
	var entries []PickerEntry
	add := func(e PickerEntry) {
		if strings.Contains(strings.ToLower(e.Title), filter) {
			entries = append(entries, e)
		}
	}
	add(PickerEntry{Collection: Collection{Title: pageDefs[PageDaemons].label}, Kind: EntryLettered, Page: PageDaemons, Hint: pageDefs[PageDaemons].chord})
	add(PickerEntry{Collection: Collection{Title: "Retry"}, Kind: EntryRetry})
	add(PickerEntry{Collection: Collection{Title: "Quit"}, Kind: EntryQuit})
	return entries
}

func (m Model) savedViewEntries(match func(string) bool) []PickerEntry {
	var entries []PickerEntry
	for i, v := range m.SavedViews() {
		if match(v.Name) {
			entries = append(entries, PickerEntry{Collection: Collection{Title: v.Name}, Kind: EntrySavedView, Index: i})
		}
	}
	return entries
}

func (m Model) PickerEntries() []PickerEntry {
	return m.menuEntries(m.Picker.Level, m.Picker.Filter, true)
}

func (m Model) SidebarEntries() []PickerEntry { return m.menuEntries(m.SidebarLevel, "", false) }

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// CursorOnSavedView reports whether the Menu's cursor, in the popup or the sidebar, is on a saved view: the only row F2 and
// ctrl+d act on.
func (m Model) CursorOnSavedView() bool {
	_, ok := m.selectedSavedView(m.Picker.Open)
	return ok
}

func (m Model) CurrentView() string {
	if m.Collection.IsProject() {
		return ""
	}
	return m.Collection.Title
}

func entryIndex(entries []PickerEntry, key string) int {
	return max(0, slices.IndexFunc(entries, func(e PickerEntry) bool { return e.Key() == key }))
}

func (m Model) syncSidebarCursor() Model {
	for i, entry := range m.SidebarEntries() {
		if entry.IsCollection() && entry.Collection == m.Collection {
			m.CollectionCursor = i
		}
	}
	return m
}

func openPicker(m Model) Model {
	if slices.Contains(pageModes, m.CurrentMode()) || m.CurrentMode() == ModeError {
		m.Picker = PickerState{Open: true}
		if m.CurrentView() != "" {
			m.Picker.Cursor = entryIndex(m.PickerEntries(), ViewsKey)
		}
	}
	return m
}

func openProjects(m Model) (Model, []Cmd) { return openMenuLevel(m, MenuProjects) }

func openMenuLevel(m Model, level MenuLevel) (Model, []Cmd) {
	if m.SidebarShown() {
		m.Picker, m.Focus = PickerState{}, ColumnCollections
		return setMenuLevel(m, false, level), reloadViews()
	}
	if m = openPicker(m); m.Picker.Open {
		return setMenuLevel(m, true, level), reloadViews()
	}
	return m, nil
}

// setMenuLevel moves the popup (when popup) or the sidebar to a level. The cursor lands on the
// row that led there when returning to the top (Views or Projects), and in the Views or Projects
// list on the current Collection of that kind or else Back.
func setMenuLevel(m Model, popup bool, level MenuLevel) Model {
	from := m.SidebarLevel
	if popup {
		from = m.Picker.Level
	}
	key := BackKey
	switch {
	case level == MenuTop && from == MenuViews:
		key = ViewsKey
	case level == MenuTop:
		key = ProjectsKey
	case m.Collection.IsProject() == (level == MenuProjects):
		key = m.Collection.Key()
	}
	if popup {
		m.Picker.Level, m.Picker.Filter = level, ""
		m.Picker.Cursor = entryIndex(m.PickerEntries(), key)
	} else {
		m.SidebarLevel = level
		m.CollectionCursor = entryIndex(m.SidebarEntries(), key)
	}
	return m
}

// menuUp is every way of leaving a Views or Projects level (esc, Backspace, Back, a click on Back):
// the popup (when popup) or the sidebar returns to the top level with the cursor on the row that led
// there. It reports false, changing nothing, at the top level.
func menuUp(m Model, popup bool) (Model, bool) {
	level := m.SidebarLevel
	if popup {
		level = m.Picker.Level
	}
	if level == MenuTop {
		return m, false
	}
	return setMenuLevel(m, popup, MenuTop), true
}

func leaveSidebarLevel(m Model) Model {
	if m.SidebarLevel != MenuViews {
		m = setMenuLevel(m, false, MenuViews)
	}
	return m
}

func openEntry(m Model, entry PickerEntry, popup bool) (Model, []Cmd) {
	switch entry.Kind {
	case EntryNotice:
		m.Picker, m.Focus = PickerState{}, ColumnList
		return openNotice(leaveSidebarLevel(m), VersionNoticeKind(entry.Index))
	case EntryLettered:
		m.Picker, m.Focus = PickerState{}, ColumnList
		m = leaveSidebarLevel(m)
		return showPage(entry.Page)(m)
	case EntryRetry:
		m.Picker = PickerState{}
		return updateLive(m, Retry{})
	case EntryQuit:
		m.Picker = PickerState{}
		return askQuit(m), nil
	case EntryRestore:
		m.Picker, m.Focus = PickerState{}, ColumnList
		m = leaveSidebarLevel(m)
		return openRestore(m), nil
	case EntryNewProject:
		return openProjectForm(m), nil
	case EntryCrunch:
		m.Picker, m.Focus = PickerState{}, ColumnList
		return openCrunchCard(leaveSidebarLevel(m))
	case EntryNewView:
		return openViewForm(m, "", SavedView{Name: "", Base: m.Collection, Filters: m.Filters}), nil
	case EntrySavedView:
		v, ok := m.savedViewNamed(entry.Title)
		if !ok {
			return m, nil
		}
		return openSavedView(m, v)
	case EntryViews:
		return setMenuLevel(m, popup, MenuViews), nil
	case EntryProjects:
		return setMenuLevel(m, popup, MenuProjects), nil
	case EntryBack:
		m, _ = menuUp(m, popup)
		return m, nil
	}
	m.Picker, m.Focus = PickerState{}, ColumnList
	m = leaveSidebarLevel(m)
	return updateCollection(m, CollectionSelected{Collection: entry.Collection})
}

func pickCollection(m Model) (Model, []Cmd) {
	entries := m.PickerEntries()
	if len(entries) == 0 {
		return m, nil
	}
	return openEntry(m, entries[min(m.Picker.Cursor, len(entries)-1)], true)
}

func pickCollectionKey(m Model, key string) (Model, []Cmd) {
	if m.Picker.Open {
		for i, entry := range m.PickerEntries() {
			if entry.Key() == key {
				m.Picker.Cursor = i
				return pickCollection(m)
			}
		}
	}
	return m, nil
}

func updatePicker(m Model, msg KeyMsg) (Model, []Cmd) {
	if m.Views.Deleting != "" {
		if binding, ok := LookupBindingForMode(msg.Chord, ModeDeleteView); ok && binding.entry != nil {
			return binding.run(m)
		}
		return m, nil
	}
	binding, ok := LookupBindingForMode(msg.Chord, ModePicker)
	// Once the filter has text, single characters (j, k) belong to it.
	if ok && m.Picker.Filter != "" && utf8.RuneCountInString(binding.Chord) == 1 {
		ok = false
	}
	if !ok {
		if text, edited := editText(m.Picker.Filter, &m.Picker.Caret, "", false, msg); edited {
			m.Picker.Filter, m.Picker.Cursor = text, 0
		}
		return m, nil
	}
	last := len(m.PickerEntries()) - 1
	switch binding.Action {
	case ClosePicker:
		if up, ok := menuUp(m, true); ok && m.Picker.Filter == "" {
			return up, nil
		}
		m.Picker = PickerState{}
	case PickCollection:
		return pickCollection(m)
	case EditViewAction:
		return editSavedView(m, true), nil
	case AskDeleteView:
		return askDeleteView(m, true), nil
	case MoveDown, MoveUp, MoveFirst, MoveLast:
		moveCursor(&m.Picker.Cursor, last+1, binding.Action)
	}
	return m, nil
}
