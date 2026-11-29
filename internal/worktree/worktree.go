// Package worktree makes and finds the Issue worktree: a working tree that belongs to one Issue on this host, on the Issue's own
// branch. A Backend does the work for one kind of tree; the gateway calls only this package and never runs git for worktrees
// itself. The git backend makes a git linked worktree, the ovnfs backend an ovnfs checkout, and Auto picks one per start.
package worktree

import (
	"context"
	"errors"
	"strings"
)

// BackendGit and BackendOvnfs name the Result of each backend.
const (
	BackendGit   = "git"
	BackendOvnfs = "ovnfs"
)

// Request is what Ensure needs to find or make the Issue worktree for a start.
type Request struct {
	// Dir is where the agent would start without a worktree: the Issue's checkout, or a folder inside it (the Binding's).
	Dir string
	// ShortID and Title are the Issue's, which name its branch; Project is its Project's name, which names an ovnfs checkout.
	ShortID, Title, Project string
	// Teammate is the first part of the branch name: agent.toml's name, else the program's name.
	Teammate string
	// WorkBranch is the Issue's `work.branch` as the Pane last read it, "" when the Issue has none. It decides which worktree is
	// the Issue's.
	WorkBranch string
	// WorktreeDir is agent.toml's worktree_dir, an absolute folder that replaces `<primary checkout>-worktrees` beside the primary
	// checkout; "" for the default.
	WorktreeDir string
	// GitOnly is agent.toml's `isolation = "worktree"`: a worktree this start makes is a git one even where ovnfs is on the PATH. A
	// worktree the Issue has already, of either kind, is used as it is.
	GitOnly bool
}

// Result is the Issue worktree a start uses.
type Result struct {
	Backend string
	// Path is the root of the worktree and StartDir the folder the agent starts in: Path, plus the folder Dir is inside the
	// repository.
	Path, StartDir string
	Branch         string
	// Name is the name of the ovnfs checkout, "" for a git worktree.
	Name string
	// Upstream is the branch the Issue's checkout had checked out; Branch tracks it. Checkout is the folder that has it checked
	// out, the top of the Issue's checkout.
	Upstream, Checkout string
	// Made says this start made the worktree; BranchMade says it made the branch too (Made with a branch that existed before is
	// false for it).
	Made, BranchMade bool
	// BranchElsewhere says the branch is new on this host although the Issue's work.branch named it: the work happened on another host.
	BranchElsewhere bool
	// OvnfsName is the name of the ovnfs checkout that Checkout is itself, "" when it is not one; OvnfsFolder is the folder that checkout
	// was made from, "" when ovnfs could not say. The merge lands in the ovnfs checkout and `ovnfs land` takes it on to the folder.
	OvnfsName, OvnfsFolder string
}

// Backend makes and finds Issue worktrees of one kind.
type Backend interface {
	// Ensure finds the Issue worktree for req, or makes it. Two callers making the same worktree at once end with one, and both
	// get it.
	Ensure(ctx context.Context, req Request) (Result, error)
	// Check says whether Ensure could host a worktree for req.Dir, with the reason when it cannot (a detached HEAD, a folder outside git, no
	// git). It changes nothing.
	Check(ctx context.Context, req Request) error
	// Find is the Issue worktree on this host that has req.WorkBranch checked out. It changes nothing, and answers false for anything it
	// cannot read, so a start that wanted no worktree is never refused for one.
	Find(ctx context.Context, req Request) (Result, bool)
	// Undo removes what an Ensure that made the worktree (Made) made: the worktree, and the branch when this start made it. It
	// forces, for a worktree this start made holds nothing of anyone's.
	Undo(ctx context.Context, r Result) error
	// Status reads the Issue worktree req names, found as Ensure finds it; found is false when the Issue has none here.
	Status(ctx context.Context, req Lookup) (status Status, found bool, err error)
	// Remove removes the Issue worktree req names, never forcing: a worktree with uncommitted changes stays and the error is the
	// backend's own words. The branch goes with it only when it is merged into its upstream (see Removed.BranchKept). It returns
	// ErrNoWorktree when the Issue has none here.
	Remove(ctx context.Context, req Lookup) (Removed, error)
	// RemoveIfDone is Remove for the worktree whose last agent went: it acts only on a tree with no uncommitted changes whose branch is
	// merged into its upstream, and leaves anything else (done is false, no error). req.Dir is any folder of the repository, such as
	// the worktree itself. A removal that fails is the error, and leaves the worktree.
	RemoveIfDone(ctx context.Context, req Lookup) (done bool, err error)
}

// ErrNoWorktree says the Issue has no worktree on this host.
var ErrNoWorktree = errors.New("the Issue has no worktree on this host")

// Lookup names the Issue worktree to read or remove: Dir is the Issue's checkout (or a folder in it) and WorkBranch the Issue's
// `work.branch`, which finds it. An empty WorkBranch finds none.
type Lookup struct {
	Dir, WorkBranch string
	// Project is the Issue's Project's name, which finds an ovnfs checkout by its name; "" when the caller has only the worktree's folder
	// in Dir, which finds one by its path.
	Project string
}

// Status is what the Agent card says of an Issue worktree. Ahead counts the commits the branch has that its upstream lacks;
// Merged says the branch is an ancestor of its upstream, so nothing is lost when it goes. Both stay zero when the branch has no
// upstream to compare with.
type Status struct {
	Backend, Path, Branch, Upstream string
	Ahead                           int
	Uncommitted, Merged             bool
}

// Removed is the outcome of a Remove that took the worktree's folder away. BranchKept says the branch stayed because it is not
// merged into its upstream, so its commits are not lost.
type Removed struct {
	Branch     string
	BranchKept bool
}

// branchSlugLimit is about how long the title's part of a branch name is.
const branchSlugLimit = 30

// DerivedBranch is `<teammate>/<short id>-<slug>`; the slug is left out, with its hyphen, when the title has no letter or digit.
func DerivedBranch(teammate, shortID, title string) string {
	name := teammate + "/" + shortID
	if slug := slugOf(title, branchSlugLimit); slug != "" {
		name += "-" + slug
	}
	return name
}

// slugOf is the lowercase ASCII letters and digits of title, its words joined by single hyphens, cut at a word boundary within
// limit; a first word longer than limit is cut itself.
func slugOf(title string, limit int) string {
	words := strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') })
	var slug string
	for _, w := range words {
		switch {
		case slug == "":
			slug = w[:min(len(w), limit)]
		case len(slug)+1+len(w) <= limit:
			slug += "-" + w
		default:
			return slug
		}
	}
	return slug
}
