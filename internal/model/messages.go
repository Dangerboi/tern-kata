package model

type Msg interface{ msg() }
type Cmd interface{ cmd() }

// Start opens the Pane; Nonce is random per run and prefixes the idempotency keys the model mints. Page, when set, is where the
// Pane opens once its Project has loaded: StartBoard or StartInbox.
type Start struct{ Workspace, IssueRef, Nonce, Page string }

// The Pages and Collections a Pane can open on (Start.Page).
const (
	StartBoard = "board"
	StartInbox = "inbox"
)

func (Start) msg() {}

type ProjectLoaded struct {
	Connection int
	Project    Project
	Daemon     Daemon
	// Default is the Project's saved default filter, read with the Project so the first snapshot read carries it. DefaultErr
	// is why the file could not be read: the Pane starts unfiltered and says so.
	Default    Filters
	DefaultErr error
}

func (ProjectLoaded) msg() {}

type Failed struct{ Err error }

func (Failed) msg() {}

type KeyMsg struct{ Chord, Text string }

func (KeyMsg) msg() {}

type SelectMsg struct{ UID string }

func (SelectMsg) msg() {}

// ButtonPressMsg is a click on a card's button: Chord is pressed after the card's open calendar and dropdown are closed, so the
// button does what it says where the same key would first drive the overlay.
type ButtonPressMsg struct{ Chord string }

func (ButtonPressMsg) msg() {}

// ContextMenuPickMsg is a pick from the context menu of an Issue's row or card: select the Issue, then run what Chord is bound to in
// Mode, the mode the menu was built for, whatever mode the Pane is in now. Row is set for the menu of a row of the shown Issue's
// detail (an Attachment): the detail's cursor moves to that row instead and the detail takes the focus, as a click on the row does.
type ContextMenuPickMsg struct {
	UID   string
	Mode  Mode
	Row   string
	Chord string
}

func (ContextMenuPickMsg) msg() {}

// DetailFactPressMsg is a click on a fact's value in the shown Issue's detail: run what Chord is bound to in the detail on Issue UID,
// in place, leaving the focus where it is. It acts on nothing unless UID is the selected Issue and the one the detail shows.
type DetailFactPressMsg struct {
	UID   string
	Chord string
}

func (DetailFactPressMsg) msg() {}

// ResizeMsg is the Pane's new size: its width in columns and its height in rows. Rows is zero when the terminal does not say.
type ResizeMsg struct{ Cols, Rows int }

func (ResizeMsg) msg() {}

// PaneRowsMsg is the Pane's new height in rows when only its height changed: Tern reports a resize only when the width changes, so
// the Pane's terminal size is watched for the height.
type PaneRowsMsg struct{ Rows int }

func (PaneRowsMsg) msg() {}

// LoadProject reads the Project the workspace is bound to. Switched says the Pane just switched to another daemon: a Project the
// workspace is bound to but that daemon does not know is then not a failure, and the Pane starts on its Inbox.
type LoadProject struct {
	Workspace  string
	Connection int
	Switched   bool
}

func (LoadProject) cmd() {}
