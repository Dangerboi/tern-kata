package data

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Dangerboi/tern-kata/internal/atomicfile"
	"github.com/Dangerboi/tern-kata/internal/filelock"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

// worktreeLockWait is how long a start or a removal waits for another that holds the same Issue worktree's lock on this host, which is as
// long as the holder can take: a start holds the lock from before it finds or makes the worktree until its agents.json entry is written,
// so across an `ovnfs new` (ovnfsTimeout), the git calls around it and the tern calls that launch the agent (a background start asks
// tern up to four times). A start that waits that long is not refused for a start that is merely slow.
var worktreeLockWait = ovnfsTimeout + 4*ternTimeout + time.Minute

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
}

// lockWorktree takes the lock of the Issue worktree on branch, waiting up to wait. The file is the one at its path now: a removal that
// deleted the file while this waited left it a lock nobody else contends for, so the lock is taken again on the file that is there.
func lockWorktree(state, branch string, wait time.Duration) (*worktreeLock, error) {
	folder := filepath.Join(state, "worktree-locks")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(branch))
	path := filepath.Join(folder, hex.EncodeToString(sum[:8])+".lock")
	deadline := time.Now().Add(wait)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		if err := filelock.Wait(f, max(time.Until(deadline), 0)); err != nil {
			_ = f.Close()
			return nil, err
		}
		held, heldErr := f.Stat()
		current, currentErr := os.Stat(path)
		if heldErr == nil && currentErr == nil && os.SameFile(held, current) {
			return &worktreeLock{file: f, path: path}, nil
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
// exit and `Shift+W` refuse a held worktree, until the person has closed that agent and the hold ends, after worktreeHoldTTL or with
// the worktree.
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
	text, err := os.ReadFile(file)
	if err != nil {
		return false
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

// issueCheckout is the Issue's checkout as a start resolves it: the Binding's workspace, else the Project's `checkout` in agent.toml,
// else the first checkout worker.toml lists. settings are the Project's agent.toml settings.
func (g *Gateway) issueCheckout(workspace, project string) (string, AgentSettings, error) {
	dirs, err := g.workerDirs()
	if dirs.Config == "" || dirs.State == "" {
		return "", AgentSettings{}, cmp.Or(err, errors.New("tern-kata's folders are not known"))
	}
	cfg, err := ReadAgentConfig(filepath.Join(dirs.Config, AgentConfigFile))
	if err != nil {
		return "", AgentSettings{}, err
	}
	settings := cfg.For(project)
	dir, err := AgentDir(workspace, project, settings, dirs.ConfigPath())
	return dir, settings, err
}

// readIssueWorktree reads the Issue worktree on this host through the worktree module. An Issue with none, and one whose checkout is
// not known or not in git, answer as having none; Err says why for the one that failed. An Issue with no work.branch is looked for
// by the name a start would give its branch. It reads under the worktree's lock, so a removal on its way (another Pane's) is
// finished, or not begun, when it looks.
func (g *Gateway) readIssueWorktree(ctx context.Context, cmd model.ReadIssueWorktree) model.IssueWorktreeRead {
	out := model.IssueWorktreeRead{Request: cmd.Request, IssueUID: cmd.IssueUID}
	dir, settings, err := g.issueCheckout(cmd.Workspace, cmd.ProjectName)
	if err != nil {
		out.Err = err
		return out
	}
	lookup := worktree.Lookup{Dir: dir, WorkBranch: cmd.WorkBranch, Project: cmd.ProjectName}
	if cmd.IssueRef != "" {
		lookup.Derived = worktree.DerivedBranch(settings.Name, shortIDOf(cmd.IssueRef), cmd.IssueTitle)
	}
	if key := lookup.WorkBranch; key != "" || lookup.Derived != "" {
		state, err := g.stateDir()
		if err != nil {
			out.Err = err
			return out
		}
		lock, err := lockWorktree(state, cmp.Or(key, lookup.Derived), worktreeReadWait)
		if err != nil {
			out.Err = fmt.Errorf("another start or removal is using the Issue's worktree: %w", err)
			return out
		}
		defer lock.release()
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
)

// worktreeInUse is why the worktree at path may not be removed now, "" when nothing known runs in it: an entry of this host's
// agents.json that Tern still lists runs in it, a start that may have launched an agent there left it held, or Tern cannot say which
// blocks are alive (a removal is never forced, but it is not worth the risk either).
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

// removeIssueWorktree removes the Issue worktree on this host, never forcing; the module's refusals are the answer's Err. It refuses
// a worktree an agent of this host runs in, and holds the worktree's lock so that no start finds it while it goes.
func (g *Gateway) removeIssueWorktree(ctx context.Context, cmd model.RemoveIssueWorktree) model.IssueWorktreeRemoved {
	out := model.IssueWorktreeRemoved{IssueUID: cmd.IssueUID, IssueRef: cmd.IssueRef, Branch: cmd.WorkBranch}
	dir, _, err := g.issueCheckout(cmd.Workspace, cmd.ProjectName)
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
	lookup := worktree.Lookup{Dir: dir, WorkBranch: cmd.WorkBranch, Project: cmd.ProjectName}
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

// removeFinishedWorktrees runs RemoveIfDone for each Issue worktree of the entries that left that no remaining entry uses. A removal
// that fails leaves the worktree. Each runs under the worktree's lock with agents.json read again, so a start that found the worktree
// and has not yet written its entry is not undercut.
func (g *Gateway) removeFinishedWorktrees(ctx context.Context, gone, kept []model.AgentEntry) {
	state, err := g.stateDir()
	if err != nil {
		return
	}
	tried := map[string]bool{}
	for _, e := range gone {
		if e.Worktree == "" || e.Branch == "" || tried[e.Worktree] {
			continue
		}
		tried[e.Worktree] = true
		if slices.ContainsFunc(kept, func(k model.AgentEntry) bool { return worktree.SamePath(k.Worktree, e.Worktree) }) {
			continue
		}
		g.removeFinishedWorktree(ctx, state, e)
	}
}

func (g *Gateway) removeFinishedWorktree(ctx context.Context, state string, e model.AgentEntry) {
	lock, err := lockWorktree(state, e.Branch, worktreeLockWait)
	if err != nil {
		return
	}
	defer lock.release()
	if reason, err := g.worktreeInUse(ctx, state, e.Worktree); err != nil || reason != "" {
		return
	}
	if done, err := g.worktrees.RemoveIfDone(ctx, worktree.Lookup{Dir: e.Worktree, WorkBranch: e.Branch}); err == nil && done {
		forgetHold(state, e.Worktree)
		lock.forget()
	}
}
