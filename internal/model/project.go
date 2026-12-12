package model

func updateProject(m Model, msg ProjectLoaded) (Model, []Cmd) {
	m.Project = msg.Project
	m.Bound, m.SidebarLevel = msg.Project.UID != "", MenuViews
	m.Collection = InboxCollection()
	if msg.Project.UID != "" {
		m.Collection = ProjectCollection(msg.Project.UID, msg.Project.Name)
	}
	m, reconcile := m.withDaemon(msg.Daemon)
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
	if start == StartInbox {
		m.Collection = InboxCollection()
	}
	// A Page the person opened while the Project loaded stays. Without a Project the Board says it needs one and opens
	// Projects, as its key does.
	if start != StartBoard || m.Page != PageIssues {
		m, cmds := snapshotChanged(m)
		return m, append(cmds, reconcile...)
	}
	m, cmds := switchPage(m, PageBoard)
	m, more := snapshotChanged(m)
	return m, append(append(cmds, more...), reconcile...)
}
