package data

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Dangerboi/tern-kata/internal/atomicfile"
	"github.com/Dangerboi/tern-kata/internal/filelock"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

// worktreeLockWait is how long a start or a removal waits for another that holds the same Issue worktree's lock on this host, which is as
// long as the holder can take: a start holds the lock from before it finds or makes the worktree until its agents.json entry is written,
// so across the worktree's make (the module's add timeout, which bounds the slowest backend), the rollback's removal (ovnfsTimeout), and
// the `tern` calls that launch the agent (a background start asks tern up to four times), with a minute for the git calls around them. A
// start that waits that long is not refused for a start that is merely slow.
var worktreeLockWait = worktree.AddTimeout() + ovnfsTimeout + 4*ternTimeout + time.Minute

// worktreeReadWait is how long the card's read of the Issue worktree waits for the lock: it only needs a state that is not half way
// through a removal, and a card that waits out an `ovnfs new` is worse than one that says the worktree is busy.
var worktreeReadWait = 5 * time.Second

// worktreeHoldTTL is how long a worktree stays held after a start that may have launched an agent in it did not finish (see
// holdWorktree).
const worktreeHoldTTL = 24 * time.Hour

// worktreeLock is the lock of one Issue worktree on this host: a file in the state folder, so that a start that uses the worktree and
// the removal of it never interleave. The removal re-reads agents.json under the lock, and a start that found the worktree has its
// entry written before the lock is let go.
type worktreeLock struct {
	file *os.File
	path string
	once sync.Once
	// created says this call made the lock file, so no one else has used the Issue's worktree through it.
	created bool
}

// worktreeLockPath is the lock file of the Issue worktree on branch.
func worktreeLockPath(state, branch string) string {
	sum := sha256.Sum256([]byte(branch))
	return filepath.Join(state, "worktree-locks", hex.EncodeToString(sum[:8])+".lock")
}

// worktreeLockExists says a start or removal has locked the Issue worktree on branch before, and no removal has deleted the file since.
func worktreeLockExists(state, branch string) bool {
	_, err := os.Stat(worktreeLockPath(state, branch))
	return err == nil
}

// lockWorktree takes the lock of the Issue worktree on branch, waiting up to wait (0 tries once), and makes the lock file when there is
// none. The file is the one at its path now: a removal that deleted the file while this waited left it a lock nobody else contends for,
// so the lock is taken again on the file that is there.
func lockWorktree(state, branch string, wait time.Duration) (*worktreeLock, error) {
	return lockWorktreeFile(state, branch, wait, true)
}

// lockExistingWorktree is lockWorktree for a caller that only needs the Issue's worktree to be in a settled state: it makes no lock file.
// It answers no lock (and no error) when there is no file, or when the removal it waited on deleted it, since an Issue with no lock file
// has nothing under way.
func lockExistingWorktree(state, branch string, wait time.Duration) (*worktreeLock, error) {
	return lockWorktreeFile(state, branch, wait, false)
}

func lockWorktreeFile(state, branch string, wait time.Duration, create bool) (*worktreeLock, error) {
	path := worktreeLockPath(state, branch)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		created := false
		f, err := os.OpenFile(path, os.O_RDWR, 0o600)
		if errors.Is(err, fs.ErrNotExist) {
			if !create {
				return nil, nil
			}
			f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
			created = err == nil
			if errors.Is(err, fs.ErrExist) {
				continue
			}
		}
		if err != nil {
			return nil, err
		}
		if err := filelock.Wait(f, max(time.Until(deadline), 0)); err != nil {
			_ = f.Close()
			if created {
				_ = os.Remove(path)
			}
			return nil, err
		}
		held, heldErr := f.Stat()
		current, currentErr := os.Stat(path)
		if heldErr == nil && currentErr == nil && os.SameFile(held, current) {
			return &worktreeLock{file: f, path: path, created: created}, nil
		}
		filelock.Unlock(f)
		_ = f.Close()
	}
}

// release lets the lock go; it may be called more than once, and on no lock.
func (l *worktreeLock) release() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		filelock.Unlock(l.file)
		_ = l.file.Close()
	})
}

// forget deletes the lock's file, which a removal does once the worktree is gone: a branch's lock files would pile up in the state folder
// otherwise. A start or removal waiting on the file takes the lock again on the file that is there (lockWorktree). Where the system
// refuses to delete an open file (Windows) the file stays, which costs nothing.
func (l *worktreeLock) forget() {
	if l != nil {
		_ = os.Remove(l.path)
	}
}

// worktreeHold is the marker of a worktree where a start may have launched an agent that no agents.json entry names.
type worktreeHold struct {
	Worktree string    `json:"worktree"`
	At       time.Time `json:"at"`
}

func worktreeHoldFile(state, path string) string {
	sum := sha256.Sum256([]byte(filepath.ToSlash(filepath.Clean(path))))
	return filepath.Join(state, "worktree-holds", hex.EncodeToString(sum[:8])+".json")
}

// holdWorktree marks the worktree at path as held: a start whose launch may have made an agent (it timed out, or tern did not name the
// block) has no agents.json entry to say so, and the worktree must not go from under an agent that may run. The cleanup after an agent's
// exit and `Shift+W` refuse a held worktree until the hold ends: worktreeHoldTTL after it was made, or when the worktree is removed. The
// Pane cannot tell that the agent was closed, so the person closes it by hand and waits.
func (g *Gateway) holdWorktree(state, path string) error {
	text, err := json.Marshal(worktreeHold{Worktree: path, At: g.now().UTC()})
	if err != nil {
		return err
	}
	return atomicfile.Write(worktreeHoldFile(state, path), text, atomicfile.Options{Mode: 0o600, DirMode: 0o700})
}

// held says a start left the worktree at path held that has not ended yet. A hold that cannot be read counts as held.
func (g *Gateway) held(state, path string) bool {
	file := worktreeHoldFile(state, path)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		// The worktree is gone (removed by hand): no agent of the start runs in a folder that is not there.
		_ = os.Remove(file)
		return false
	}
	text, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if err != nil {
		return true
	}
	var hold worktreeHold
	if json.Unmarshal(text, &hold) == nil && g.now().Sub(hold.At) >= worktreeHoldTTL {
		_ = os.Remove(file)
		return false
	}
	return true
}

func forgetHold(state, path string) { _ = os.Remove(worktreeHoldFile(state, path)) }

// worktreeKey is what the lock of an Issue's worktree is named by: its branch, which is `work.branch`, else the name a start would give
// it; "" for an Issue that has neither.
func worktreeKey(workBranch, teammate, ref, title string) string {
	if workBranch != "" || ref == "" {
		return workBranch
	}
	return worktree.DerivedBranch(teammate, shortIDOf(ref), title)
}

// issueSite is the Issue's checkout as a start resolves it, with the Project's agent.toml settings and the folders they were read from.
type issueSite struct {
	dir      string
	settings AgentSettings
	dirs     worker.Dirs
}

// issueCheckout is the Issue's checkout: the Binding's workspace, else the Project's `checkout` in agent.toml, else the first checkout
// worker.toml lists.
func (g *Gateway) issueCheckout(workspace, project string) (issueSite, error) {
	dirs, err := g.workerDirs()
	if dirs.Config == "" || dirs.State == "" {
		return issueSite{}, cmp.Or(err, errors.New("tern-kata's folders are not known"))
	}
	cfg, err := ReadAgentConfig(filepath.Join(dirs.Config, AgentConfigFile))
	if err != nil {
		return issueSite{}, err
	}
	settings := cfg.For(project)
	dir, err := AgentDir(workspace, project, settings, dirs.ConfigPath())
	return issueSite{dir: dir, settings: settings, dirs: dirs}, err
}

// lookup names the Issue worktree of an Issue: its work.branch, else the name a start would give its branch from ref and title
// (neither when ref is ""); the folders it can be in are the one a start makes and the one a marker in the worktree's own git folder names for the branch.
func (s issueSite) lookup(project, workBranch, issueUID, ref, title string) worktree.Lookup {
	lookup := worktree.Lookup{Dir: s.dir, WorkBranch: workBranch, IssueUID: issueUID, Project: project, Placement: s.settings.placement()}
	if ref != "" {
		lookup.Derived = worktree.DerivedBranch(s.settings.Name, shortIDOf(ref), title)
	}
	return lookup
}

// readIssueWorktree reads the Issue worktree on this host through the worktree module: the one in the folder a start makes for the
// Issue's branch or in a worktree whose own git folder marks it for the branch. An Issue with none, and one whose checkout is not known or not in git, answer as having
// none; Err says why for the one that failed. An Issue with no work.branch is looked for by the name a start would give its branch. It
// reads under the worktree's lock, so a removal on its way (another Pane's) is finished, or not begun, when it looks. It waits for the
// lock worktreeReadWait, or worktreeLockWait when cmd.Wait, and answers Busy when the lock stays held.
func (g *Gateway) readIssueWorktree(ctx context.Context, cmd model.ReadIssueWorktree) model.IssueWorktreeRead {
	out := model.IssueWorktreeRead{Request: cmd.Request, IssueUID: cmd.IssueUID, Waited: cmd.Wait}
	site, err := g.issueCheckout(cmd.Workspace, cmd.ProjectName)
	if err != nil {
		out.Err = err
		return out
	}
	lookup := site.lookup(cmd.ProjectName, cmd.WorkBranch, cmd.IssueUID, cmd.IssueRef, cmd.IssueTitle)
	if key := cmp.Or(lookup.WorkBranch, lookup.Derived); key != "" {
		state, err := g.stateDir()
		if err != nil {
			out.Err = err
			return out
		}
		// An Issue that never had a worktree here has no lock file: nothing is under way, and a read makes none.
		if worktreeLockExists(state, key) {
			wait := worktreeReadWait
			if cmd.Wait {
				wait = worktreeLockWait
			}
			lock, err := lockExistingWorktree(state, key, wait)
			if errors.Is(err, filelock.ErrTimeout) {
				out.Busy = true
				return out
			}
			if err != nil {
				out.Err = err
				return out
			}
			defer lock.release()
		}
	}
	status, found, err := g.worktrees.Status(ctx, lookup)
	if err != nil || !found {
		out.Err = err
		return out
	}
	out.Worktree = model.IssueWorktree{Found: true, Backend: string(status.Backend), Path: status.Path, Branch: status.Branch, Upstream: status.Upstream,
		Ahead: status.Ahead, Uncommitted: status.Uncommitted, Merged: status.Merged, State: status.State}
	return out
}

// Why the worktree at a path may not go now, beyond the running agent the card tells (model.WorktreeRunningReason).
const (
	worktreeTernSilentReason = "Tern did not answer, so it cannot be told whether an agent runs in that worktree. Try again."
	worktreeHeldReason       = "A start that may have launched an agent in that worktree did not finish. Close that agent by hand; this refusal ends after 24 hours."
)

// worktreeInUse is why the worktree at path may not be removed now, "" when nothing known runs in it: an entry of this host's
// agents.json that Tern still lists runs in it, a start that may have launched an agent there left it held, or Tern cannot say which
// blocks are alive (a removal never forces a tree with changes, but it is not worth the risk either).
func (g *Gateway) worktreeInUse(ctx context.Context, state, path string) (string, error) {
	file, err := g.agentsFile()
	if err != nil {
		return "", err
	}
	entries, err := ReadAgents(file)
	if err != nil {
		return "", err
	}
	if g.held(state, path) {
		return worktreeHeldReason, nil
	}
	var using []model.AgentEntry
	for _, e := range entries {
		if e.Worktree != "" && worktree.SamePath(e.Worktree, path) {
			using = append(using, e)
		}
	}
	if len(using) == 0 {
		return "", nil
	}
	live, _, err := g.liveBlocks(ctx, true)
	if err != nil {
		return worktreeTernSilentReason, nil //nolint:nilerr // a Tern that cannot be asked is a refusal reason, not a failure of the check
	}
	if slices.ContainsFunc(using, func(e model.AgentEntry) bool { return live[e.Block] }) {
		return model.WorktreeRunningReason, nil
	}
	return "", nil
}

// removeIssueWorktree removes the Issue worktree on this host, never forcing a tree with changes (the branch goes with `git branch -D` once merged into the recorded base); the module's refusals are the answer's Err. It refuses
// a worktree an agent of this host runs in, and holds the worktree's lock so that no start finds it while it goes.
func (g *Gateway) removeIssueWorktree(ctx context.Context, cmd model.RemoveIssueWorktree) model.IssueWorktreeRemoved {
	out := model.IssueWorktreeRemoved{IssueUID: cmd.IssueUID, IssueRef: cmd.IssueRef, Branch: cmd.WorkBranch}
	site, err := g.issueCheckout(cmd.Workspace, cmd.ProjectName)
	if err != nil {
		out.Err = err
		return out
	}
	state, err := g.stateDir()
	if err != nil {
		out.Err = err
		return out
	}
	lock, err := lockWorktree(state, cmd.WorkBranch, worktreeLockWait)
	if err != nil {
		out.Err = err
		return out
	}
	defer lock.release()
	// Only the worktree the card showed (cmd.Path) is removed, never another that has the branch checked out.
	lookup := site.lookup(cmd.ProjectName, cmd.WorkBranch, cmd.IssueUID, "", "")
	lookup.Path = cmd.Path
	status, found, err := g.worktrees.Status(ctx, lookup)
	if err != nil {
		out.Err = err
		return out
	}
	if found {
		reason, err := g.worktreeInUse(ctx, state, status.Path)
		if err != nil || reason != "" {
			out.Err = cmp.Or(err, errors.New(reason))
			return out
		}
	}
	removed, err := g.worktrees.Remove(ctx, lookup)
	out.Err = err
	out.BranchKept = removed.BranchKept
	if err == nil {
		forgetHold(state, status.Path)
		lock.forget()
	}
	return out
}

// leavingLocks are the worktree locks of the agents that are about to leave agents.json, by branch, taken before the write that drops them
// and held until the cleanup after it has decided. Another Pane's read of the worktree takes the same lock, so it sees the final state:
// the worktree gone, or still there with no agent. A lock is taken without waiting: the refresh or stop that drops the entries must not
// wait for a start or removal that is under way (minutes, across an `ovnfs new`), so an entry whose lock is busy is not cleaned up now;
// it is kept in busy and the next reconcile of this Pane tries again (retryBusyLeaving). Until then it is a leftover on the Agent card,
// which Shift+W removes.
//
// Whoever holds a leaving entry's lock decides about its worktree: two Panes that reconcile at once may be the one that holds the lock
// and the one whose write drops the entry, and the one that holds the lock is the only one that may remove the worktree.
type leavingLocks struct {
	locks map[string]*worktreeLock
	// entries are the leaving entries whose branch's lock is held.
	entries []model.AgentEntry
	// busy are the leaving entries whose branch's lock another holder had.
	busy []model.AgentEntry
}

func (g *Gateway) lockLeaving(entries []model.AgentEntry) leavingLocks {
	l := leavingLocks{locks: map[string]*worktreeLock{}}
	state, err := g.stateDir()
	if err != nil {
		return l
	}
	for _, e := range entries {
		if e.Worktree == "" || e.Branch == "" {
			continue
		}
		if l.locks[e.Branch] == nil {
			lock, err := lockWorktree(state, e.Branch, 0)
			if err != nil {
				l.busy = append(l.busy, e)
				continue
			}
			l.locks[e.Branch] = lock
		}
		l.entries = append(l.entries, e)
	}
	return l
}

func (l leavingLocks) release() {
	for _, lock := range l.locks {
		lock.release()
	}
}

// removeFinishedWorktrees runs RemoveIfDone for each Issue worktree of the leaving entries whose lock the caller holds (locks) that no
// agent uses, whichever write dropped the entries. A removal that fails leaves the worktree. agents.json is read again under the lock
// (worktreeInUse), and only that read decides: a snapshot taken at the write may still hold an agent another Pane has since dropped, and
// a start that found the worktree and has not yet written its entry is not undercut. The entries whose lock was busy are queued for
// the next reconcile.
func (g *Gateway) removeFinishedWorktrees(ctx context.Context, locks leavingLocks) {
	g.queueBusyLeaving(locks.busy)
	state, err := g.stateDir()
	if err != nil {
		return
	}
	tried := map[string]bool{}
	for _, e := range locks.entries {
		if tried[e.Worktree] {
			continue
		}
		tried[e.Worktree] = true
		g.removeFinishedWorktree(ctx, state, e, locks.locks[e.Branch])
	}
}

// queueBusyLeaving remembers leaving entries whose worktree could not be looked at because its lock was busy.
func (g *Gateway) queueBusyLeaving(busy []model.AgentEntry) {
	if len(busy) == 0 {
		return
	}
	g.busyMu.Lock()
	defer g.busyMu.Unlock()
	for _, e := range busy {
		if !slices.ContainsFunc(g.busyLeaving, func(q model.AgentEntry) bool {
			return worktree.SamePath(q.Worktree, e.Worktree) && q.Branch == e.Branch
		}) {
			g.busyLeaving = append(g.busyLeaving, e)
		}
	}
}

// retryBusyLeaving cleans up the worktrees whose entries left agents.json while their lock was busy: the same decision as at the
// write, taken again with a lock that is free by now. One that is still busy stays queued.
func (g *Gateway) retryBusyLeaving(ctx context.Context) {
	g.busyMu.Lock()
	pending := g.busyLeaving
	g.busyLeaving = nil
	g.busyMu.Unlock()
	if len(pending) == 0 {
		return
	}
	locks := g.lockLeaving(pending)
	defer locks.release()
	g.removeFinishedWorktrees(ctx, locks)
}

func (g *Gateway) removeFinishedWorktree(ctx context.Context, state string, e model.AgentEntry, lock *worktreeLock) {
	if reason, err := g.worktreeInUse(ctx, state, e.Worktree); err != nil || reason != "" {
		return
	}
	if done, err := g.worktrees.RemoveIfDone(ctx, worktree.Lookup{Dir: e.Worktree, WorkBranch: e.Branch, IssueUID: e.IssueUID, Checkout: e.WorktreeCheckout}); err == nil && done {
		forgetHold(state, e.Worktree)
		lock.forget()
	}
}
