// Package worktree makes and finds the Issue worktree: a working tree that belongs to one Issue on this host, on the Issue's own
// branch. A Backend does the work for one kind of tree; the gateway calls only this package and never runs git for worktrees
// itself. The git backend makes a git linked worktree, the ovnfs backend an ovnfs checkout, and Auto picks one per start.
package worktree

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"strings"
)

// Kind names the kind of tree a backend makes, as a Result and a Status report it.
type Kind string

// BackendGit and BackendOvnfs are the Kind of each backend.
const (
	BackendGit   Kind = "git"
	BackendOvnfs Kind = "ovnfs"
)

// IsOvnfs says k is an ovnfs checkout, the one kind that is not a git linked worktree.
func (k Kind) IsOvnfs() bool { return k == BackendOvnfs }

// Placement is agent.toml's worktree_dir, which only the git backend reads: where a git worktree goes. The ovnfs backend makes its
// checkouts in ovnfs's own mount and ignores it.
type Placement struct {
	// WorktreeDir is an absolute folder that replaces `<primary checkout>-worktrees` beside the primary checkout; "" for the default.
	// WorktreeDirShared says it is the top-level one, which Projects share: git worktrees then go in a folder of the primary
	// checkout's name inside it.
	WorktreeDir       string
	WorktreeDirShared bool
}

// folder is where a git worktree of branch goes for the primary checkout.
func (p Placement) folder(primary, branch string) string {
	return worktreeFolder(primary, branch, p.WorktreeDir, p.WorktreeDirShared)
}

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
	// IssueUID is the Issue's uid, "" when the caller has none. A start writes it in the marker of a git worktree, and it is what
	// finds a worktree of another repository (the Issue moved to a Project there): another Issue may use the same branch name.
	IssueUID string
	Placement
	// GitOnly is agent.toml's `isolation = "worktree"`: a worktree this start makes is a git one even where ovnfs is on the PATH. A
	// worktree the Issue has already, of either kind, is used as it is.
	GitOnly bool
}

// branch is the Issue's branch: its `work.branch`, else the derived name a start would give it (the same inputs a start has);
// "" when there is neither.
func (r Request) branch() string {
	if r.WorkBranch != "" || r.ShortID == "" {
		return r.WorkBranch
	}
	return DerivedBranch(r.Teammate, r.ShortID, r.Title)
}

// startBranch is the branch a start works on: branch, or the derived name even when the Issue has no short id.
func (r Request) startBranch() string {
	return cmp.Or(r.branch(), DerivedBranch(r.Teammate, r.ShortID, r.Title))
}

// started is the Result an Ensure builds, and prefix the folder of the checkout that Dir is in, where the agent starts inside the tree.
type started struct {
	Result
	prefix string
}

// at is the Result once the worktree is at path.
func (s *started) at(path string) Result {
	s.Path, s.StartDir = path, filepath.Join(path, filepath.FromSlash(s.prefix))
	return s.Result
}

// Result is the Issue worktree a start uses.
type Result struct {
	Backend Kind
	// Path is the root of the worktree and StartDir the folder the agent starts in: Path, plus the folder Dir is inside the
	// repository.
	Path, StartDir string
	Branch         string
	// Name is the name of the ovnfs checkout, "" for a git worktree.
	Name string
	// Upstream is the base: the checkout branch Branch was made from and merges into, recorded in the branch's configuration when the
	// worktree is made. What Branch tracks (a push with -u replaces it with its own remote branch) is not it. Checkout is the folder
	// that has the base checked out, the top of the Issue's checkout.
	Upstream, Checkout string
	// Made says this start made the worktree; BranchMade says it made the branch too (Made with a branch that existed before is
	// false for it).
	Made, BranchMade bool
	// BranchRemade says the branch is new on this host although the Issue's work.branch named it: it was deleted here (a removal, by
	// hand) or the work happened on another host.
	BranchRemade bool
	// OvnfsName is the name of the ovnfs checkout that Checkout is itself, "" when it is not one; OvnfsFolder is the folder that checkout
	// was made from, "" when ovnfs could not say. The merge lands in the ovnfs checkout and `ovnfs land` takes it on to the folder.
	OvnfsName, OvnfsFolder string
	// Refusal is why no start may use the worktree, "" when one may: Find sets it for the Issue's ovnfs checkout that a Pane without
	// ovnfs on its PATH found on disk, which it can show but not work in, and for one that an ovnfs older than the first with
	// `land --skip-dirty` cannot land.
	Refusal string
}

// Backend makes and finds Issue worktrees of one kind.
type Backend interface {
	// Ensure finds the Issue worktree for req, or makes it. Two callers making the same worktree at once end with one, and both
	// get it.
	Ensure(ctx context.Context, req Request) (Result, error)
	// Check says whether Ensure could host a worktree for req.Dir, with the reason when it cannot (a detached HEAD, a folder outside git, no
	// git). It changes nothing.
	Check(ctx context.Context, req Request) error
	// Find is the Issue worktree on this host, for the Issue's branch (req.WorkBranch, else the derived name): git finds it by its folder or by
	// the marker a start left in its own git folder, ovnfs by the checkout's name. It changes nothing, and answers false for anything it
	// cannot read, so a start that wanted no worktree is never refused for one.
	Find(ctx context.Context, req Request) (Result, bool)
	// Undo removes what an Ensure that made the worktree (Made) made: the worktree, and the branch when this start made it. A tree with
	// changes is never forced: a worktree that holds anything but this start's own copies of the binding files stays, and the branch a
	// start made goes with `git branch -D` only when it has no commit its base lacks.
	Undo(ctx context.Context, r Result) error
	// Status reads the Issue worktree req names, found as Ensure finds it; found is false when the Issue has none here.
	Status(ctx context.Context, req Lookup) (status Status, found bool, err error)
	// Remove removes the Issue worktree req names, never forcing a tree: a worktree with changes that are not the Pane's own binding copies
	// stays, and the error says so. The branch goes with it only when its base has all its commits (see Removed.BranchKept). It
	// returns ErrNoWorktree when the Issue has none here. It never removes the primary checkout, nor a folder that holds req.Dir.
	Remove(ctx context.Context, req Lookup) (Removed, error)
	// RemoveIfDone is Remove for the worktree whose last agent went: it acts only on a tree with no uncommitted changes whose branch is
	// merged into its base, and leaves anything else (done is false, no error). req.Dir is the worktree's recorded folder. A removal
	// that fails is the error, and leaves the worktree.
	RemoveIfDone(ctx context.Context, req Lookup) (done bool, err error)
}

// ErrNoWorktree says the Issue has no worktree on this host.
var ErrNoWorktree = errors.New("the Issue has no worktree on this host")

// ErrNeedsOvnfs says the worktree is an ovnfs checkout and this Pane has no ovnfs on its PATH: what becomes of it is for a Pane that has.
// It is no failure of the removal, and the answer to RemoveIfDone neither says the worktree is done nor not done.
var ErrNeedsOvnfs = errors.New("the worktree is an ovnfs checkout, and ovnfs is not on the PATH")

// CheckoutError is a refusal that belongs to the Issue's checkout, not to one Issue: the folder is not in a git repository or has no
// branch checked out, git is missing, ovnfs does not answer. The next Issue's start in the same checkout would fail the same way.
type CheckoutError struct{ Err error }

func (e CheckoutError) Error() string { return e.Err.Error() }
func (e CheckoutError) Unwrap() error { return e.Err }

// Lookup names the Issue worktree to read or remove: Dir is the Issue's checkout (or a folder in it) and WorkBranch the Issue's
// `work.branch`, which finds it. With no WorkBranch, Derived, the name a start would give the Issue's branch, finds it ("" finds none).
type Lookup struct {
	Dir, WorkBranch, Derived string
	// IssueUID is the Issue's uid, "" when the caller has none: with none, no worktree of another repository is taken for the Issue's.
	IssueUID string
	// Project is the Issue's Project's name, which finds an ovnfs checkout by its name; "" when the caller has only the worktree's folder
	// in Dir, which finds one by its path.
	Project string
	// Path is the worktree's folder as a read of the card returned it (a git worktree) or as an agent recorded it, "" when the caller has
	// none. The Issue worktree is then that folder only, and no other that happens to have the branch checked out.
	Path string
	// Checkout is the Issue's checkout the worktree was made from (the agent entry records it), "" when the caller has none. A worktree
	// found by its folder (Dir) is then never that checkout or one that holds it, and is a copy of it.
	Checkout string
	// Placement is the Request's: with no Path, the Issue worktree is the one in the folder a start makes for the branch, or the one a
	// start marked in its own git folder.
	Placement
}

func (l Lookup) branch() string {
	if l.WorkBranch != "" {
		return l.WorkBranch
	}
	return l.Derived
}

// Status is what the Agent card says of an Issue worktree. Ahead counts the commits the branch has that its base (Upstream) lacks;
// Merged says the branch is an ancestor of its base, so nothing is lost when it goes. Both stay zero when the branch has no
// base to compare with. State is "rebasing" while a rebase of the branch is in progress in the worktree and "detached" for a
// worktree on a detached HEAD found by its folder; "" otherwise.
type Status struct {
	Backend                       Kind
	Path, Branch, Upstream, State string
	Ahead                         int
	Uncommitted, Merged           bool
}

// Removed is the outcome of a Remove that took the worktree's folder away. BranchKept says the branch stayed: the recorded base lacks
// some of its commits (so they are not lost), or no base is recorded to tell.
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

// SamePath says a and b are one folder: the same path once symbolic links are resolved, which is how the module records every path.
func SamePath(a, b string) bool { return samePath(a, b) }
