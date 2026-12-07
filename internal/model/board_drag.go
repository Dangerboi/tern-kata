package model

// CardDropped is a Board card the user dragged and let go of on the columns layout (Tern 0.9.32 drag and drop). Column is the
// index into BoardColumns of the column it was let go on, and Lane that column's id as the frame the user dragged in drew it. Reorder
// says it was let go inside its own column's card list, which changes nothing: the columns hold no custom order.
type CardDropped struct {
	UID     string
	Column  int
	Lane    string
	Reorder bool
	Index   int
}

func (CardDropped) msg() {}

// BoardDragGen counts the cards dropped on the Board. The view writes it into each column's card list, so every drop changes the
// list and Tern puts a card the Pane did not move back in place at once (an unchanged frame would leave it for seconds).
func (m Model) BoardDragGen() int { return m.Board.dragGen }

// cardDropped is the model's answer to a card let go on the Board. Every drop counts in dragGen first, so the next frame
// differs and Tern restores a card the Pane did not move. A drop on the card's own column changes nothing; a drop on another
// column is the Move the keys make, a drop on Done is the Close card, and a drop on Needs attention is refused.
func cardDropped(m Model, msg CardDropped) (Model, []Cmd) {
	m.Board.dragGen++
	if !m.OnBoard() || m.Board.Mode != BoardColumns {
		return m, nil
	}
	columns := m.BoardColumns()
	if msg.Column < 0 || msg.Column >= len(columns) {
		return m, nil
	}
	from, _ := CardAt(columns, msg.UID)
	if from < 0 || msg.Reorder || from == msg.Column {
		return m, nil
	}
	if msg.Lane != columns[msg.Column].ID {
		return m, nil // the drop was sent from a frame drawn before the columns changed
	}
	m.SelectedUID = msg.UID
	if columns[msg.Column].ID == ColumnAttention {
		m, wait := m.raiseToast(Toast{Text: "Cards can't be moved into Needs attention."})
		return m, []Cmd{wait}
	}
	m, at, cmds, ok := movable(m, msg.UID)
	if !ok {
		return m, cmds
	}
	return moveCardToColumn(m, at, columns[msg.Column].ID)
}
