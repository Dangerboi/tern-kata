package model

// ToggleLegendMsg is a tap on the keys chip of the key legend: it unfolds the legend, or folds it again.
type ToggleLegendMsg struct{}

func (ToggleLegendMsg) msg() {}

// LegendFolded reports whether the key legend shows only the counter, esc and the keys chip, at every width, until a tap on the
// chip opens the full grid. While a popup card (a select is inside one) or the Menu is open the legend is never folded: its clickable hints
// are that layer's, and it folds again once the layer closes.
func (m Model) LegendFolded() bool {
	return !m.LegendOpen && m.TopCard() == NoCard
}

func toggleLegend(m Model) Model {
	m.LegendOpen = !m.LegendOpen
	m.legendMode = m.CurrentMode()
	return m
}

// userAction marks the messages a click or tap on a control sends to run something, as a key would: they fold an open legend like
// a key does. A message that only selects a row or moves the focus, a data load, a resize and a tick, and a pointer's move inside
// a popup card are not actions (they fold the legend only by changing the mode).
type userAction interface {
	Msg
	userAction()
}

func (ActionMsg) userAction()                 {}
func (JumpIssueMsg) userAction()              {}
func (ToggleClosedChildrenMsg) userAction()   {}
func (AgentJumpMsg) userAction()              {}
func (ShowCardMsg) userAction()               {}
func (OpenJobMsg) userAction()                {}
func (JobOpenMsg) userAction()                {}
func (RunOpenMsg) userAction()                {}
func (AttentionOpenMsg) userAction()          {}
func (WorkflowOpenMsg) userAction()           {}
func (ActivityTabMsg) userAction()            {}
func (DetailItemMsg) userAction()             {}
func (ShowLaneMsg) userAction()               {}
func (Retry) userAction()                     {}
func (MoveCardMsg) userAction()               {}
func (ConfigActMsg) userAction()              {}
func (ShowMoreDoneMsg) userAction()           {}
func (ContextMenuPickMsg) userAction()        {}
func (DetailFactPressMsg) userAction()        {}
func (ToastPressMsg) userAction()             {}
func (SelectionComment) userAction()          {}
func (CardDropped) userAction()               {}
func (CollectionPointerSelected) userAction() {}
func (CardMenuMsg) userAction()               {}

// foldLegend closes an open legend once a key or another user action (a tap on a hint or a card's button arrives as its key) has
// run, or the Pane has changed mode.
func foldLegend(msg Msg, next Model) Model {
	if !next.LegendOpen {
		return next
	}
	switch msg := msg.(type) {
	case KeyMsg, userAction:
		next.LegendOpen = false
	case BodyEditing:
		// Only starting an in-place edit is the user's act; the doc's late end-of-edit report must not fold a legend just opened.
		if msg.On {
			next.LegendOpen = false
		}
	default:
		if next.CurrentMode() != next.legendMode {
			next.LegendOpen = false
		}
	}
	return next
}

// FoldsLegend reports whether msg is a user action that folds an open legend (see userAction).
func FoldsLegend(msg Msg) bool {
	_, ok := msg.(userAction)
	return ok
}
