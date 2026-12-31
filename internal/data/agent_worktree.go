package data

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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

// worktreeLockWait is how long a start or a removal waits for another that holds the same Issue worktree's lock on this host, which is
// as long as the holder can take: a start holds the lock from before it finds or makes the worktree until its agents.json entry is
// written, and a removal from before it looks at the worktree until it is gone. The slowest holder is bound by the git side
// (worktree.HoldTimeout: a make and its rollback, or a removal), one `ovnfs` call (ovnfsTimeout), and the `tern` calls that launch the
// agent (a background start asks tern up to four times). A start that waits that long is not refused for a start that is merely slow.
// A caller that is cancelled stops waiting at once.
var worktreeLockWait = worktree.HoldTimeout() + ovnfsTimeout + 4*ternTimeout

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

// lockWorktree takes the lock of the Issue worktree on branch, waiting up to wait (0 tries once) or until ctx ends, and makes the lock
// file when there is none. The file is the one at its path now: a removal that deleted the file while this waited left it a lock nobody
// else contends for, so the lock is taken again on the file that is there.
func lockWorktree(ctx context.Context, state, branch string, wait time.Duration) (*worktreeLock, error) {
	return lockWorktreeFile(ctx, state, branch, wait, true)
}

// lockExistingWorktree is lockWorktree for a caller that only needs the Issue's worktree to be in a settled state: it makes no lock file.
// It answers no lock (and no error) when there is no file, or when the removal it waited on deleted it, since an Issue with no lock file
// has nothing under way.
func lockExistingWorktree(ctx context.Context, state, branch string, wait time.Duration) (*worktreeLock, error) {
	return lockWorktreeFile(ctx, state, branch, wait, false)
}

// lockWorktreeFile never deletes a lock file whose lock it does not hold: a file this call made may have been opened by another by the
// time its wait ends, and the one that holds the lock deletes it (forget) when the worktree goes.
func lockWorktreeFile(ctx context.Context, state, branch string, wait time.Duration, create bool) (*worktreeLock, error) {
	path := worktreeLockPath(state, branch)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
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
		if lockFileOpened != nil {
			lockFileOpened()
		}
		if err := waitFileLock(ctx, f, deadline); err != nil {
			_ = f.Close()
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

// waitFileLock is filelock.Wait that also ends when ctx does. It tries the lock once before it looks at either, so a free lock is taken
// whatever the deadline.
func waitFileLock(ctx context.Context, f *os.File, deadline time.Time) error {
	for {
		err := filelock.TryLock(f)
		if !errors.Is(err, filelock.ErrLocked) {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		left := time.Until(deadline)
		if left <= 0 {
			return filelock.ErrTimeout
		}
		timer := time.NewTimer(min(left, lockPollEvery))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

const lockPollEvery = 5 * time.Millisecond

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
	// Marker is worktreeMarker of the worktree when it was held, which says whether the folder at the path is still the one an agent may
	// run in; nil for a hold that did not read one (the folder had no git entry, or an earlier version wrote the hold).
	Marker *int64 `json:"marker,omitempty"`
	// ParentDevice is the device of the folder around the worktree when it was held (dirDevice); nil when it could not be read. A path
	// that is missing while that folder is on another device (an ovnfs mount that is down leaves its mountpoint empty) says nothing.
	ParentDevice *uint64 `json:"parent_device,omitempty"`
}

func worktreeHoldFile(state, path string) string {
	sum := sha256.Sum256([]byte(filepath.ToSlash(filepath.Clean(path))))
	return filepath.Join(state, "worktree-holds", hex.EncodeToString(sum[:8])+".json")
}

// worktreeMarker is the modification time of the worktree's own git entry: the `.git` file of a linked worktree, written once when git
// makes it, or the `config` of a checkout that has a `.git` folder. A worktree removed and made again at the same path has another one.
func worktreeMarker(path string) (int64, bool) {
	dotgit := filepath.Join(path, ".git")
	info, err := os.Lstat(dotgit)
	if err == nil && info.IsDir() {
		info, err = os.Lstat(filepath.Join(dotgit, "config"))
	}
	if err != nil {
		return 0, false
	}
	return info.ModTime().UnixNano(), true
}

// holdWorktree marks the worktree at path as held: a start whose launch may have made an agent (it timed out, or tern did not name the
// block) has no agents.json entry to say so, and the worktree must not go from under an agent that may run. The cleanup after an agent's
// exit and `Shift+W` refuse a held worktree until the hold ends: worktreeHoldTTL after it was made, when the worktree is removed, or
// when the folder at the path is no longer the one that was held (removed and made again outside a start of this Pane). The Pane cannot
// tell that the agent was closed, so the person closes it by hand and waits.
func (g *Gateway) holdWorktree(state, path string) error {
	hold := worktreeHold{Worktree: path, At: g.now().UTC()}
	if marker, ok := worktreeMarker(path); ok {
		hold.Marker = &marker
	}
	if dev, ok := g.parentDevice(path); ok {
		hold.ParentDevice = &dev
	}
	text, err := json.Marshal(hold)
	if err != nil {
		return err
	}
	return atomicfile.Write(worktreeHoldFile(state, path), text, atomicfile.Options{Mode: 0o600, DirMode: 0o700})
}

// parentDevice is the device of the folder around path.
func (g *Gateway) parentDevice(path string) (uint64, bool) {
	if g.dirDevice == nil {
		return dirDevice(filepath.Dir(path))
	}
	return g.dirDevice(filepath.Dir(path))
}

// held says a start left the worktree at path held that has not ended yet. A hold that cannot be read counts as held. A hold ends when
// the worktree is not at path while the folder around it is still the one that held it (removed by hand: an agent cannot run in a
// folder that is not there; a path that is missing because its folder is an ovnfs mount that is down says nothing, and that folder
// is then on another device than when the hold was made), and when the folder at path has another marker. A hold that recorded no
// device ends at its time limit, or when the worktree is made again.
func (g *Gateway) held(state, path string) bool {
	file := worktreeHoldFile(state, path)
	text, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if err != nil {
		return true
	}
	var hold worktreeHold
	parsed := json.Unmarshal(text, &hold) == nil
	if parsed && g.now().Sub(hold.At) >= worktreeHoldTTL {
		_ = os.Remove(file)
		return false
	}
	_, err = os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if dev, ok := g.parentDevice(path); ok && parsed && hold.ParentDevice != nil && dev == *hold.ParentDevice {
			_ = os.Remove(file)
			return false
		}
	case err == nil && parsed && hold.Marker != nil:
		if now, ok := worktreeMarker(path); ok && now != *hold.Marker {
			_ = os.Remove(file)
			return false
		}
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

// issueWorktree names an Issue whose worktree is made: the workspace whose checkout it is made from, the actor that records its
// branch, the Issue, its `work.branch` ("" when it has none), and the teammate and placement that name and place a new one.
type issueWorktree struct {
	workspace, actor     string
	issueUID, ref, title string
	projectID            int64
	projectName          string
	workBranch, teammate string
	placement            worktree.Placement
}

// key is the branch the worktree is locked by.
func (w issueWorktree) key() string {
	return worktreeKey(w.workBranch, w.teammate, w.ref, w.title)
}

func (w issueWorktree) request(site issueSite) worktree.Request {
	return worktree.Request{Dir: site.dir, ShortID: shortIDOf(w.ref), Title: w.title, Project: w.projectName, Teammate: w.teammate,
		WorkBranch: w.workBranch, IssueUID: w.issueUID, Placement: w.placement, GitOnly: site.settings.GitOnly}
}

// readyWorktree is an Issue's worktree with its lock held, so the cleanup cannot take it away before the caller has recorded who
// uses it. release gives the lock up. undo removes a worktree this call made, for a caller that fails, and returns cause, with the
// removal's own failure when it has one; call it before release.
type readyWorktree struct {
	worktree.Result
	release func()
	undo    func(cause error) error
}

// ensureIssueWorktree makes the Issue's worktree, or finds the one there is, without an agent, and records its branch on the Issue.
// On an error nothing is left locked, and a worktree it made is removed again.
func (g *Gateway) ensureIssueWorktree(ctx context.Context, w issueWorktree) (readyWorktree, error) {
	site, err := g.issueCheckout(w.workspace, w.projectName)
	if err != nil {
		return readyWorktree{}, err
	}
	wt, lock, err := g.makeWorktree(ctx, site.dirs.State, w.key(), w.request(site))
	if err != nil {
		return readyWorktree{}, err
	}
	made := readyWorktree{Result: wt, release: lock.release, undo: func(cause error) error { return g.undoWorktree(ctx, &wt, lock, cause) }}
	if wt.Branch != w.workBranch {
		if err := g.recordBranch(ctx, w, wt.Branch); err != nil {
			err = made.undo(fmt.Errorf("record the branch %s on %s: %w", wt.Branch, w.ref, err))
			made.release()
			return readyWorktree{}, err
		}
	}
	return made, nil
}

func lockIssueWorktree(ctx context.Context, state, key string) (*worktreeLock, error) {
	lock, err := lockWorktree(ctx, state, key, worktreeLockWait)
	if err != nil {
		return nil, fmt.Errorf("another start or removal is using the Issue's worktree: %w", err)
	}
	return lock, nil
}

// makeWorktree runs Ensure under the Issue's lock and returns the lock still held.
func (g *Gateway) makeWorktree(ctx context.Context, state, key string, req worktree.Request) (worktree.Result, *worktreeLock, error) {
	lock, err := lockIssueWorktree(ctx, state, key)
	if err != nil {
		return worktree.Result{}, nil, err
	}
	made, err := g.worktrees.Ensure(ctx, req)
	if err != nil {
		// A refused start leaves no lock file of its own: a file nothing deletes would make later plain starts wait on it.
		if lock.created {
			lock.forget()
		}
		lock.release()
		if _, ofCheckout := errors.AsType[worktree.CheckoutError](err); ofCheckout {
			return worktree.Result{}, nil, checkoutRefusal{err}
		}
		return worktree.Result{}, nil, err
	}
	if made.Made {
		// A hold names the worktree that was at the path before: a new one is not the one an agent may still run in.
		forgetHold(state, made.Path)
	}
	return made, lock, nil
}

// undoWorktree removes the worktree when this start made it, and returns cause; one that was there before stays.
func (g *Gateway) undoWorktree(ctx context.Context, wt *worktree.Result, lock *worktreeLock, cause error) error {
	if wt == nil || !wt.Made {
		return cause
	}
	if err := g.worktrees.Undo(ctx, *wt); err != nil {
		return fmt.Errorf("%w (and the new worktree %s could not be removed: %w)", cause, wt.Path, err)
	}
	if lock != nil && lock.created {
		// This start made the lock file and the worktree it guarded is gone again: the file would make later plain starts wait.
		lock.forget()
	}
	return cause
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
			lock, err := lockExistingWorktree(ctx, state, key, wait)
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
	out.Worktree = model.IssueWorktree{Found: true, Backend: status.Backend, Path: status.Path, Branch: status.Branch, Upstream: status.Upstream,
		Ahead: status.Ahead, Uncommitted: status.Uncommitted, Merged: status.Merged, State: status.State}
	return out
}

// Why the worktree at a path may not go now, beyond the running agent the card tells (model.WorktreeRunningReason).
const (
	worktreeTernSilentReason = "Tern did not answer, so it cannot be told whether an agent runs in that worktree. Try again."
	worktreeHeldReason       = "A start that may have launched an agent in that worktree did not finish. Close that agent by hand; this refusal ends after 24 hours."
	worktreeCrunchReason     = "The Crunch run on %s holds an Issue in that worktree. It can be removed once the run is through with that Issue."
	worktreeCrunchUnread     = "crunch.json cannot be read, so it cannot be told whether a Crunch run holds that worktree."
)

// worktreeInUse is why the worktree at path may not be removed now, "" when nothing known runs in it: an entry of this host's
// agents.json that Tern still lists runs in it, a start that may have launched an agent there left it held, a Crunch run holds an
// Issue there (its subagent has no entry and no block of its own), or Tern cannot say which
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
	if ref, held := crunchHolds(state, path); held {
		if ref == "" {
			return worktreeCrunchUnread, nil
		}
		return fmt.Sprintf(worktreeCrunchReason, ref), nil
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
	lock, err := lockWorktree(ctx, state, cmd.WorkBranch, worktreeLockWait)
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
// wait for a start or removal that is under way (minutes, across an `ovnfs new`), so an entry whose lock is busy is not cleaned up now.
//
// Every leaving entry is recorded in the state folder (worktree-leaving) until its cleanup has decided, so an entry whose lock was busy,
// whose removal failed, or whose cleanup could not ask Tern is tried again at a reconcile of any Pane on this host once its next try is
// due (a failed removal waits longer after each failure), also after a restart (retryBusyLeaving). Until then it is a leftover on the
// Agent card, which Shift+W removes.
//
// Whoever holds a leaving entry's lock decides about its worktree: two Panes that reconcile at once may be the one that holds the lock
// and the one whose write drops the entry, and the one that holds the lock is the only one that may remove the worktree.
type leavingLocks struct {
	// locks are the held locks by branch; a nil lock is a branch with no lock file, whose Issue has no worktree under way.
	locks map[string]*worktreeLock
	// entries are the leaving entries whose branch's lock is held.
	entries []model.AgentEntry
}

// lockLeaving takes the locks of the worktrees entries leave, none of them waited for and none made: a start always makes the lock file
// of an Issue it gave a worktree, so a missing file means a removal already ran and deleted it.
func (g *Gateway) lockLeaving(ctx context.Context, entries []model.AgentEntry) leavingLocks {
	l := leavingLocks{locks: map[string]*worktreeLock{}}
	state, err := g.stateDir()
	if err != nil {
		return l
	}
	busy := map[string]bool{}
	for _, e := range entries {
		if e.Worktree == "" || e.Branch == "" {
			continue
		}
		lock, seen := l.locks[e.Branch]
		if !seen && !busy[e.Branch] {
			if lock, err = lockExistingWorktree(ctx, state, e.Branch, 0); err != nil {
				busy[e.Branch] = true
			} else {
				l.locks[e.Branch] = lock
			}
		}
		switch {
		case busy[e.Branch]:
			recordLeaving(state, e)
		case lock == nil:
			clearLeaving(state, e)
		default:
			recordLeaving(state, e)
			l.entries = append(l.entries, e)
		}
	}
	return l
}

func (l leavingLocks) release() {
	for _, lock := range l.locks {
		lock.release()
	}
}

// removeFinishedWorktrees runs RemoveIfDone for each Issue worktree of the leaving entries whose lock the caller holds (locks) that no
// agent uses, whichever write dropped the entries. agents.json is read again under the lock (worktreeInUse), and only that read
// decides: a snapshot taken at the write may still hold an agent another Pane has since dropped, and a start that found the worktree and
// has not yet written its entry is not undercut. An entry whose cleanup decided is no longer recorded; one whose removal failed, or
// whose check could not ask Tern, stays for the next reconcile.
func (g *Gateway) removeFinishedWorktrees(ctx context.Context, locks leavingLocks) {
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

// retryBusyLeaving cleans up the worktrees whose entries left agents.json and were not decided about: the same decision as at the write,
// taken again with a lock that is free by now. One whose lock is still busy stays recorded.
func (g *Gateway) retryBusyLeaving(ctx context.Context) {
	state, err := g.stateDir()
	if err != nil {
		return
	}
	pending := pendingLeaving(state, g.now())
	if len(pending) == 0 {
		return
	}
	locks := g.lockLeaving(ctx, pending)
	defer locks.release()
	g.removeFinishedWorktrees(ctx, locks)
}

func (g *Gateway) removeFinishedWorktree(ctx context.Context, state string, e model.AgentEntry, lock *worktreeLock) {
	reason, err := g.worktreeInUse(ctx, state, e.Worktree)
	// Both are about what cannot be asked just now, so the record stays for a later cleanup.
	if err != nil || reason == worktreeTernSilentReason || reason == worktreeCrunchUnread {
		return
	}
	if reason != "" {
		// A running agent or a hold keeps the worktree: it goes once the hold ends, or by `Shift+W`.
		clearLeaving(state, e)
		return
	}
	done, err := g.worktrees.RemoveIfDone(ctx, worktree.Lookup{Dir: e.Worktree, WorkBranch: e.Branch, IssueUID: e.IssueUID, Checkout: e.WorktreeCheckout})
	if errors.Is(err, worktree.ErrNeedsOvnfs) {
		// An ovnfs checkout on a Pane without ovnfs: a Pane that has ovnfs decides, so the record is neither failed nor cleared.
		return
	}
	if err != nil {
		failLeaving(state, e, g.now())
		return
	}
	clearLeaving(state, e)
	if done {
		forgetHold(state, e.Worktree)
		lock.forget()
	}
}

// A removal that fails is tried again after a wait that doubles from leavingRetryFirst to leavingRetryMax, and its record is dropped only
// once leavingGiveUpFailures removals have failed at the capped wait and leavingGiveUpAfter has passed since the first failure: a removal
// git refuses every time must not run at every reconcile for ever, a short ovnfs outage must not use the record up, and neither a Pane
// that was closed for days nor a burst of refreshes may drop it alone. Only a due try that follows a capped wait counts: the early
// failures come within minutes of each other, so counting them would let one failure after a closed Pane finish a record. A try that is
// not a failure (busy, Tern silent, not this Pane's to decide) counts neither way.
const (
	leavingRetryFirst     = time.Minute
	leavingRetryMax       = time.Hour
	leavingGiveUpFailures = 5
	leavingGiveUpAfter    = 24 * time.Hour
)

// leavingRecord is a leaving entry whose worktree is not decided about yet.
type leavingRecord struct {
	Entry model.AgentEntry `json:"entry"`
	// FirstFailure is when a removal first failed; zero while none has.
	FirstFailure time.Time `json:"first_failure,omitzero"`
	// Failures is how many removals have failed.
	Failures int `json:"failures,omitempty"`
	// CappedFailures is how many of them were due tries made after the wait had reached leavingRetryMax.
	CappedFailures int `json:"capped_failures,omitempty"`
	// NextTry is the earliest time the record is tried again; zero when it may be tried now.
	NextTry time.Time `json:"next_try,omitzero"`
}

func leavingFolder(state string) string { return filepath.Join(state, "worktree-leaving") }

func leavingRecordFile(state string, e model.AgentEntry) string {
	sum := sha256.Sum256([]byte(e.Branch + "\x00" + filepath.ToSlash(filepath.Clean(e.Worktree))))
	return filepath.Join(leavingFolder(state), hex.EncodeToString(sum[:8])+".json")
}

func readLeavingRecord(file string) (leavingRecord, bool) {
	text, err := os.ReadFile(file)
	if err != nil {
		return leavingRecord{}, false
	}
	var rec leavingRecord
	if json.Unmarshal(text, &rec) != nil || rec.Entry.Worktree == "" || rec.Entry.Branch == "" {
		return leavingRecord{}, false
	}
	return rec, true
}

func writeLeavingRecord(file string, rec leavingRecord) {
	if text, err := json.Marshal(rec); err == nil {
		// A record that cannot be written costs the retry after a restart, nothing else.
		_ = atomicfile.Write(file, text, atomicfile.Options{Mode: 0o600, DirMode: 0o700})
	}
}

// recordLeaving remembers e until its cleanup has decided; a record that is there stays as it is, with its failures.
func recordLeaving(state string, e model.AgentEntry) {
	if file := leavingRecordFile(state, e); !worker.FileExists(file) {
		writeLeavingRecord(file, leavingRecord{Entry: e})
	}
}

func clearLeaving(state string, e model.AgentEntry) { _ = os.Remove(leavingRecordFile(state, e)) }

// leavingBackoff is the wait after the failures-th failed removal.
func leavingBackoff(failures int) time.Duration {
	wait := leavingRetryFirst
	for i := 1; i < failures && wait < leavingRetryMax; i++ {
		wait *= 2
	}
	return min(wait, leavingRetryMax)
}

// failLeaving notes a failed removal of e's worktree at now, sets when it is tried next, and drops the record once leavingGiveUpFailures
// failures at the capped wait have come over leavingGiveUpAfter.
func failLeaving(state string, e model.AgentEntry, now time.Time) {
	file := leavingRecordFile(state, e)
	rec, ok := readLeavingRecord(file)
	if !ok {
		rec = leavingRecord{Entry: e}
	}
	if rec.FirstFailure.IsZero() {
		rec.FirstFailure = now.UTC()
	}
	if rec.Failures > 0 && leavingBackoff(rec.Failures) == leavingRetryMax && !now.Before(rec.NextTry) {
		rec.CappedFailures++
	}
	rec.Failures++
	if rec.CappedFailures >= leavingGiveUpFailures && now.Sub(rec.FirstFailure) >= leavingGiveUpAfter {
		_ = os.Remove(file)
		return
	}
	rec.NextTry = now.Add(leavingBackoff(rec.Failures)).UTC()
	writeLeavingRecord(file, rec)
}

// pendingLeaving is the entries recorded as leaving whose cleanup has not decided and whose next try is due at now; a `.json` file that
// cannot be read is deleted. Any other file is left alone: it is another Pane's record while it is written (atomicfile's `.tmp-` file).
func pendingLeaving(state string, now time.Time) []model.AgentEntry {
	files, err := os.ReadDir(leavingFolder(state))
	if err != nil {
		return nil
	}
	var pending []model.AgentEntry
	for _, f := range files {
		if f.IsDir() || filepath.Ext(f.Name()) != ".json" {
			continue
		}
		file := filepath.Join(leavingFolder(state), f.Name())
		if rec, ok := readLeavingRecord(file); ok {
			if !now.Before(rec.NextTry) {
				pending = append(pending, rec.Entry)
			}
		} else {
			_ = os.Remove(file)
		}
	}
	return pending
}

// lockFileOpened, when set, runs once a lock file is open and before its lock is tried: a test's way to act at that point.
var lockFileOpened func()
