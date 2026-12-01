package model

func updateProject(m Model, msg ProjectLoaded) (Model, []Cmd) {
	m.Project = msg.Project
	m.Bound, m.SidebarLevel = msg.Project.UID != "", MenuViews
	m.Collection = InboxCollection()
	if msg.Project.UID != "" {
		m.Collection = ProjectCollection(msg.Project.UID, msg.Project.Name)
	}
	m.Daemon = msg.Daemon
	m.DefaultFilters = msg.Default
	if m.Filters == (Filters{}) {
		m.Filters = msg.Default
	}
	if msg.DefaultErr != nil {
		m = m.fail(Cannot("apply", "the default filter", msg.DefaultErr))
	}
	m.Loading = true
	m.Err = nil
	start := m.startPage
	m.startPage = ""
	switch start {
	case StartInbox:
		m.Collection = InboxCollection()
	case StartBoard:
		if m.Bound {
			m, cmds := switchPage(m, PageBoard)
			m, more := snapshotChanged(m)
			return m, append(cmds, more...)
		}
	}
	return snapshotChanged(m)
}
