package model

// SnapshotReadyCap is how many of a Project's ready Issues a folder snapshot lists; ReadyTotal counts them all.
const SnapshotReadyCap = 20

// ReadFolderSnapshot reads, for each of Folders, the Project its Binding names and, for each such Project, its ready Issues, as
// `tern-kata snapshot --json` prints them. Workspace is the folder the daemon is found from. The answer is FolderSnapshotRead.
type ReadFolderSnapshot struct {
	Workspace string
	Folders   []string
}

func (ReadFolderSnapshot) cmd() {}

// FolderSnapshot is what `tern-kata snapshot --json` prints, its JSON keys the Go field names. The Kata sidebar and the
// commands that name the focused folder's Project read it through the Host state push.
type FolderSnapshot struct {
	// HostID is this host's id (ADR-0018), "" when it cannot be read. The host half puts it in the state it pushes, so a window that
	// shows panes of several hosts keeps each host's state apart.
	HostID string
	// Folders are the folders asked about, in the order they were given.
	Folders []FolderBinding
	// Projects are the Projects the bound folders name, each once, in the order a folder first named them.
	Projects []ProjectReady
	// Agents are the kata agents of this host that have not exited, from agents.json, which have a prompt file: the Kata sidebar
	// joins them to the agents its window lists by that file, to name each one's Issue.
	Agents []SnapshotAgent
}

// SnapshotAgent is one agent of FolderSnapshot.Agents: the file it was started with, the ref of its Issue (<project>#<short id>) and its
// Tern block on this host, by which the window knows an agent that Tern lists with no command line.
type SnapshotAgent struct {
	PromptFile, IssueRef, Block string
}

// FolderBinding is one folder's Binding: the Project's name, Unbound for a folder with no Binding, or Err for a Binding that
// could not be read (a .kata.toml that does not parse). A folder has exactly one of the three.
type FolderBinding struct {
	Folder, Project string
	Unbound         bool
	Err             string
}

// ProjectReady is a Project's ready Issues, in kata's priority order (priority first, the unprioritized last), at most
// SnapshotReadyCap of them; ReadyTotal counts every ready Issue. OnDaemon is false for a Project the daemon does not list: the
// Binding names it, but the daemon has none of that name.
type ProjectReady struct {
	Project    string
	OnDaemon   bool
	ReadyTotal int
	Ready      []ReadyIssue
}

// ReadyIssue is a row of a ready list. Priority is nil for an Issue with none.
type ReadyIssue struct {
	ShortID, Title string
	Priority       *int64
}

type FolderSnapshotRead struct {
	Snapshot FolderSnapshot
	Err      error
}

func (FolderSnapshotRead) msg() {}
