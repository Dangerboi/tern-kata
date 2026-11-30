package worktree

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	gitcmd "go.kenn.io/kit/git/cmd"
)

// OvnfsRunner runs ovnfs with args and returns its stdout. The caller adds `--json`, sets a deadline and puts ovnfs's own words in
// the error; it fails with exec.ErrNotFound when ovnfs is not on the PATH.
type OvnfsRunner func(ctx context.Context, args []string) ([]byte, error)

// ovnfsNameLimit is the longest checkout name ovnfs is given.
const ovnfsNameLimit = 64

// Ovnfs is the backend that makes ovnfs checkouts. The checkout is a copy-on-write view of the Issue's checkout, so ignored files
// are already there, and it holds the Issue's branch; the agent lands its commits with `ovnfs land`. git inside the checkout runs
// through git, which Ovnfs uses for what it reads of a tree and does not extend.
type Ovnfs struct {
	git Git
	run OvnfsRunner
	// checked remembers that the ovnfs on the PATH is recent enough (supported); nil asks again every time.
	checked *versionCheck
}

func NewOvnfs(git Git, run OvnfsRunner) Ovnfs {
	return Ovnfs{git: git, run: run, checked: &versionCheck{}}
}

// minimumOvnfs is the first ovnfs release whose `land` takes --skip-dirty, which the Pane's dry run and the agent's hand-off use.
const minimumOvnfs = "v0.11.0"

// versionCheck is the answer of the one `ovnfs version` a Pane asks: only a recent enough ovnfs is remembered, so an ovnfs that is
// updated, or that did not answer once, is asked again.
type versionCheck struct {
	mu sync.Mutex
	ok bool
}

// oldOvnfsError is the refusal of an ovnfs older than minimumOvnfs. It carries no advice: what to do about it depends on whether the
// Issue already has an ovnfs checkout, which supported does not know (see adviseOvnfs).
type oldOvnfsError struct{ version string }

func (e oldOvnfsError) Error() string {
	return fmt.Sprintf("ovnfs %s is older than %s, the first release whose land has --skip-dirty", e.version, minimumOvnfs)
}

// adviseOvnfs is the error a start or check returns for a refusal of supported. An oldOvnfsError gets what to do about it: a start that
// finds the Issue's ovnfs checkout (existing) is advised only to update ovnfs, since git worktrees do not help (the start still finds
// the checkout), and its error is plain, not a CheckoutError: that would pause a whole Team, and the next Issue's start may not find a
// checkout of its own. Without a checkout the refusal is the checkout's, a CheckoutError advising isolation = "worktree" as well. Any
// other error is the checkout's too.
func adviseOvnfs(err error, existing bool) error {
	if _, old := errors.AsType[oldOvnfsError](err); !old {
		return CheckoutError{err}
	}
	if existing {
		return updateOvnfsAdvice(err)
	}
	return CheckoutError{fmt.Errorf("%w: update ovnfs, or set isolation = \"worktree\" to make git worktrees", err)}
}

// updateOvnfsAdvice is err as a plain error for an Issue's existing ovnfs checkout: an oldOvnfsError is advised to update ovnfs, and
// any other error is returned as it is.
func updateOvnfsAdvice(err error) error {
	if _, old := errors.AsType[oldOvnfsError](err); old {
		return fmt.Errorf("%w: update ovnfs", err)
	}
	return err
}

// supported is the refusal of an ovnfs older than minimumOvnfs (an oldOvnfsError), which cannot land the agent's commits as the
// hand-off asks. A version that cannot be read (a development build) is taken as recent enough. It is the checkout's refusal, not one
// Issue's: every start on this Pane would meet it. Its errors are plain: the caller makes them a CheckoutError where that is right.
func (o Ovnfs) supported(ctx context.Context) error {
	if o.checked != nil {
		o.checked.mu.Lock()
		defer o.checked.mu.Unlock()
		if o.checked.ok {
			return nil
		}
	}
	out, err := o.run(ctx, []string{"version"})
	if err != nil {
		return fmt.Errorf("ovnfs does not answer: %w", err)
	}
	var reported struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(out, &reported); err != nil {
		return fmt.Errorf("ovnfs version: %w", err)
	}
	have, known := releaseOf(reported.Version)
	want, _ := releaseOf(minimumOvnfs)
	if known && slices.Compare(have[:], want[:]) < 0 {
		return oldOvnfsError{reported.Version}
	}
	if o.checked != nil {
		o.checked.ok = true
	}
	return nil
}

// releaseOf is the major, minor and patch numbers of a version such as v0.11.0 (a pre-release or build suffix is dropped); known is
// false for anything else.
func releaseOf(version string) (release [3]int, known bool) {
	core := strings.TrimPrefix(version, "v")
	core, _, _ = strings.Cut(core, "-")
	core, _, _ = strings.Cut(core, "+")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return release, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return release, false
		}
		release[i] = n
	}
	return release, true
}

// CheckoutName is the name of the ovnfs checkout of an Issue worktree: `<project>-<branch with / as ->`, lowercased, with every
// character outside ovnfs's name rule (lowercase letters, digits, `.`, `_`, `-`) turned into `-`. A name over 64 characters is cut to
// 64 with its tail replaced by `-` and a short hash of the whole branch, so two long branches never get the same name.
func CheckoutName(project, branch string) string {
	name := nameChars(project + "-" + strings.ReplaceAll(branch, "/", "-"))
	if len(name) <= ovnfsNameLimit {
		return name
	}
	hash := branchHash(branch)
	return name[:ovnfsNameLimit-len(hash)-1] + "-" + hash
}

// legacyCheckoutName is the name an earlier release gave a long branch: the name cut to 64 characters, nothing more.
func legacyCheckoutName(project, branch string) string {
	name := nameChars(project + "-" + strings.ReplaceAll(branch, "/", "-"))
	return name[:min(len(name), ovnfsNameLimit)]
}

func branchHash(branch string) string {
	sum := sha256.Sum256([]byte(branch))
	return hex.EncodeToString(sum[:4])
}

func nameChars(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		}
		return '-'
	}, strings.ToLower(s))
}

// nameFits says name could be the name CheckoutName gives branch under some Project: it ends in the branch's part of the name, or,
// for a name cut to the limit, in the hash of the branch or (an earlier release's cut) in a start of it. A checkout that does not fit
// was not made for the Issue's branch.
func nameFits(name, branch string) bool {
	tail := nameChars("-" + strings.ReplaceAll(branch, "/", "-"))
	if strings.HasSuffix(name, tail) || len(name) == ovnfsNameLimit && strings.HasSuffix(name, "-"+branchHash(branch)) {
		return true
	}
	if len(name) < ovnfsNameLimit {
		return false
	}
	for i := range len(name) {
		if name[i] == '-' && len(name)-i > 1 && strings.HasPrefix(tail, name[i:]) {
			return true
		}
	}
	return false
}

// ovnfsCheckout is one entry of `ovnfs ls --json`.
type ovnfsCheckout struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Source string `json:"source"`
	// state is what resolve found of the checkout: "rebasing", "detached", or "" for one that has the branch checked out.
	state string
}

func (o Ovnfs) list(ctx context.Context) ([]ovnfsCheckout, error) {
	out, err := o.run(ctx, []string{"ls"})
	if err != nil {
		return nil, err
	}
	var ls struct {
		Checkouts []ovnfsCheckout `json:"checkouts"`
	}
	if err := json.Unmarshal(out, &ls); err != nil {
		return nil, fmt.Errorf("ovnfs ls: %w", err)
	}
	for i := range ls.Checkouts {
		ls.Checkouts[i].Path = canonical(ls.Checkouts[i].Path)
	}
	return ls.Checkouts, nil
}

func samePath(a, b string) bool { return canonical(a) == canonical(b) }

// within says dir is path or a folder inside it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(canonical(path), canonical(dir))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// holding says the checkout has branch checked out, or a rebase of it in progress (state "rebasing"), or, when detachedOK (the
// checkout has a name that a checkout for branch gets), a detached HEAD that leftBranch says was the branch's (state "detached"): a
// checkout the Issue's hand-off left half way is still the Issue's, and one that only has a name that a longer branch name was cut
// to is not.
func (o Ovnfs) holding(ctx context.Context, c ovnfsCheckout, branch string, detachedOK bool) (state string, ok bool) {
	head, err := o.git.out(ctx, c.Path, "symbolic-ref", "--short", "-q", "HEAD")
	if err == nil {
		return "", head == branch
	}
	if !gitcmd.IsExitCode(err, 1) {
		return "", false
	}
	if rebasing := o.git.rebaseBranch(ctx, c.Path); rebasing != "" {
		return "rebasing", rebasing == branch
	}
	return "detached", detachedOK && o.leftBranch(ctx, c, branch)
}

// leftBranch says the detached checkout c was branch's: it carries the marker of branch, or its HEAD reflog records a move off branch
// (or the return of a finished rebase to it). The checkout's reflog is its own, empty when ovnfs made it, so every entry is the work
// done in it. Evidence that does not name the branch (a rebase of another one) says nothing: two long branches can share a name.
func (o Ovnfs) leftBranch(ctx context.Context, c ovnfsCheckout, branch string) bool {
	if o.git.marked(ctx, c.Path, branch) {
		return true
	}
	log, err := o.git.revCall(ctx, c.Path, nil, []string{"reflog", "show", "--format=%gs"}, "HEAD")
	if err != nil {
		return false
	}
	for subject := range strings.SplitSeq(log, "\n") {
		if strings.Contains(subject, "moving from "+branch+" to ") || subject == "rebase (finish): returning to refs/heads/"+branch {
			return true
		}
	}
	return false
}

// resolve is the ovnfs checkout of the Issue worktree req names: the one whose source is req.Dir's repository and that has the
// branch checked out, named for the Project and branch (CheckoutName) or, once the Project was renamed, for the branch under another
// Project name (nameFits). It must have the branch checked out, so a name another branch got by being cut short is not taken for it;
// and it is never the checkout that is req.Dir's own (or holds it), for that is the person's, not the Issue's, whatever branch it has
// out. A folder outside git and an Issue without a branch have none; only ovnfs failing to list is an error.
func (o Ovnfs) resolve(ctx context.Context, req Lookup) (ovnfsCheckout, bool, error) {
	branch := req.branch()
	if branch == "" {
		return ovnfsCheckout{}, false, nil
	}
	all, err := o.list(ctx)
	if err != nil {
		return ovnfsCheckout{}, false, err
	}
	top, err := o.git.out(ctx, req.Dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ovnfsCheckout{}, false, nil //nolint:nilerr // a folder outside git has no checkout to find: the lookup answers none
	}
	name, old := CheckoutName(req.Project, branch), legacyCheckoutName(req.Project, branch)
	// The name the checkout would get now, or the one an earlier release cut a long branch's name to (made before checkouts were
	// marked, so it is trusted by its name as that release did, with the branch checked out: a detached one needs the marker or a
	// move off the branch, for the cut name is shared by long branches), is the Issue's. Another Project name is the same Issue's
	// checkout after a rename, when the checkout carries the marker of the branch: a checkout of a person's that only has a name that
	// fits is not.
	for _, exact := range []bool{true, false} {
		for _, c := range all {
			if (c.Name == name || c.Name == old) != exact || !samePath(c.Source, top) || within(c.Path, req.Dir) || !exact && !nameFits(c.Name, branch) {
				continue
			}
			if state, ok := o.holding(ctx, c, branch, exact); ok && (exact || o.git.marked(ctx, c.Path, branch)) {
				c.state = state
				return c, true, nil
			}
		}
	}
	return ovnfsCheckout{}, false, nil
}

// lookup is resolve for a caller that reads or removes the Issue worktree: it answers none where Find does, for an Issue whose checkout
// has the Issue's branch out itself (ownCheckout). A checkout that has no branch out (a rebase or a bisect of the person's) holds
// nothing of the Issue's, so its checkout is looked for as usual; git failing to read it is an error.
func (o Ovnfs) lookup(ctx context.Context, req Lookup) (ovnfsCheckout, bool, error) {
	branch := req.branch()
	if branch == "" {
		return ovnfsCheckout{}, false, nil
	}
	top, err := o.git.out(ctx, req.Dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ovnfsCheckout{}, false, nil //nolint:nilerr // a folder outside git has no checkout to find: the lookup answers none
	}
	head, err := o.git.out(ctx, canonical(top), "symbolic-ref", "--short", "-q", "HEAD")
	switch {
	case gitcmd.IsExitCode(err, 1):
	case err != nil:
		return ovnfsCheckout{}, false, err
	case ownCheckout(top, head, branch) != nil:
		return ovnfsCheckout{}, false, nil //nolint:nilerr // the Issue's own checkout holds the branch: the lookup answers none, as Find does
	}
	return o.resolve(ctx, req)
}

// resolveFolder is the ovnfs checkout that req.Dir is in or is, when it has the branch checked out: the Issue worktree a caller that
// has only its folder (RemoveIfDone, for an agent's recorded worktree) names. A caller that has the Issue's checkout uses resolve.
// When req.Checkout is the Issue's checkout, the worktree is made from it, and is neither it nor a folder that holds it.
func (o Ovnfs) resolveFolder(ctx context.Context, req Lookup) (ovnfsCheckout, bool, error) {
	branch := req.branch()
	if branch == "" {
		return ovnfsCheckout{}, false, nil
	}
	all, err := o.list(ctx)
	if err != nil {
		return ovnfsCheckout{}, false, err
	}
	for _, c := range all {
		if !within(c.Path, req.Dir) || !nameFits(c.Name, branch) {
			continue
		}
		if req.Checkout != "" && (!samePath(c.Source, req.Checkout) || within(c.Path, req.Checkout)) {
			continue
		}
		if state, ok := o.holding(ctx, c, branch, false); ok {
			c.state = state
			return c, true, nil
		}
	}
	return ovnfsCheckout{}, false, nil
}

// Check is the refusal Ensure would give for req.Dir: git's, then ovnfs failing to answer.
func (o Ovnfs) Check(ctx context.Context, req Request) error {
	if err := o.git.Check(ctx, req); err != nil {
		return err
	}
	if _, err := o.list(ctx); err != nil {
		return CheckoutError{fmt.Errorf("ovnfs does not answer: %w", err)}
	}
	if err := o.supported(ctx); err != nil {
		return adviseOvnfs(err, false)
	}
	return nil
}

// nested adds to r what is known of an Issue checkout that is itself an ovnfs checkout: its git config holds `ovnfs.checkout`, the
// checkout's name, and `ovnfs ls` lists the folder it was made from. Neither is an error: the note that uses them only gets shorter.
func (o Ovnfs) nested(ctx context.Context, r Result) Result {
	name, err := o.git.out(ctx, r.Checkout, "config", "--local", "--get", "ovnfs.checkout")
	if err != nil || strings.TrimSpace(name) == "" {
		return r
	}
	r.OvnfsName = strings.TrimSpace(name)
	// ovnfs need not be on the PATH now (the checkout was made earlier): the listing then fails and the note names no folder.
	all, err := o.list(ctx)
	if err != nil {
		return r
	}
	for _, c := range all {
		if c.Name == r.OvnfsName {
			r.OvnfsFolder = c.Source
			break
		}
	}
	return r
}

// isCheckout says dir is an ovnfs checkout's own folder: its git configuration records `ovnfs.checkout` and its git folder is its own,
// not a linked worktree's, which reads the checkout's configuration through the shared one.
func (o Ovnfs) isCheckout(ctx context.Context, dir string) bool {
	name, err := o.git.out(ctx, dir, "config", "--local", "--get", "ovnfs.checkout")
	if err != nil || strings.TrimSpace(name) == "" {
		return false
	}
	dirs, err := o.git.out(ctx, dir, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	if err != nil {
		return false
	}
	gitDir, common, _ := strings.Cut(dirs, "\n")
	return samePath(gitDir, common)
}

// findOnDisk is Find without running ovnfs, for a Pane that has none on its PATH: the checkout of the name CheckoutName gives, in
// mount, that records that name in its git config, was made from the Issue's checkout (madeFrom) and has the Issue's branch checked
// out (or its hand-off half way). Such a checkout is the Issue's one worktree, and this Pane can show it but not work in it. A
// checkout an earlier release named for a long branch (legacyCheckoutName) counts as the exact name does, marker or not, while the
// branch is checked out. Like lookup, it
// finds the checkout while the Issue's checkout has no branch out, and only refuses an Issue's checkout that has the branch itself.
func (o Ovnfs) findOnDisk(ctx context.Context, req Request, mount string) (Result, ovnfsCheckout, bool) {
	branch := req.branch()
	if branch == "" || mount == "" {
		return Result{}, ovnfsCheckout{}, false
	}
	where, err := o.git.out(ctx, req.Dir, "rev-parse", "--show-toplevel", "--show-prefix")
	if err != nil {
		return Result{}, ovnfsCheckout{}, false
	}
	top, prefix, _ := strings.Cut(where, "\n")
	top = canonical(top)
	current := o.git.currentBranch(ctx, top)
	if ownCheckout(top, current, branch) != nil {
		return Result{}, ovnfsCheckout{}, false
	}
	names := []string{CheckoutName(req.Project, branch)}
	if old := legacyCheckoutName(req.Project, branch); old != names[0] {
		names = append(names, old)
	}
	for _, name := range names {
		c := ovnfsCheckout{Name: name, Path: canonical(filepath.Join(mount, name)), Source: top}
		if within(c.Path, req.Dir) || !o.madeFrom(ctx, c.Path, top) {
			continue
		}
		if recorded, err := o.git.out(ctx, c.Path, "config", "--local", "--get", "ovnfs.checkout"); err != nil || strings.TrimSpace(recorded) != name {
			continue
		}
		state, ok := o.holding(ctx, c, branch, true)
		if !ok {
			continue
		}
		c.state = state
		upstream := current
		if tracked := o.git.baseOf(ctx, c.Path, branch); tracked != "" {
			upstream = tracked
		}
		return Result{Backend: BackendOvnfs, Name: name, Branch: branch, Upstream: upstream, Checkout: top, Path: c.Path,
			StartDir: filepath.Join(c.Path, filepath.FromSlash(prefix))}, c, true
	}
	return Result{}, ovnfsCheckout{}, false
}

// madeFrom says the checkout at path was made from the folder at top: ovnfs sets the folder's object store as the checkout's
// alternate, which is what a Pane that cannot ask `ovnfs ls` for the checkout's source has to go by.
func (o Ovnfs) madeFrom(ctx context.Context, path, top string) bool {
	file, err := o.git.adminFile(ctx, path, "objects/info/alternates")
	if err != nil {
		return false
	}
	text, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	common, err := o.git.out(ctx, top, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return false
	}
	objects := filepath.Join(filepath.FromSlash(common), "objects")
	for line := range strings.SplitSeq(string(text), "\n") {
		if line = strings.TrimSpace(line); line != "" && samePath(filepath.FromSlash(line), objects) {
			return true
		}
	}
	return false
}

// ownCheckout is the refusal of a start whose Issue's checkout has the Issue's branch checked out itself (upstream is the branch it has
// out): a worktree beside it would merge the branch into itself, whatever the checkout holds. It is the Issue's trouble alone.
func ownCheckout(top, upstream, branch string) error {
	if upstream == branch {
		return fmt.Errorf("branch %s is checked out in the Issue's own checkout, %s", branch, top)
	}
	return nil
}

// locateIssue is Git's locate for a start on branch, which the Find and Ensure of this backend share: it refuses an Issue's checkout
// that has branch checked out (ownCheckout), so no start takes a worktree beside it, a checkout of the branch that ovnfs already has
// included.
func (o Ovnfs) locateIssue(ctx context.Context, dir, branch string) (top, prefix, upstream string, err error) {
	if top, prefix, upstream, err = o.git.locate(ctx, dir); err != nil {
		return "", "", "", err
	}
	return top, prefix, upstream, ownCheckout(top, upstream, branch)
}

func (o Ovnfs) Find(ctx context.Context, req Request) (Result, bool) {
	branch := req.branch()
	if branch == "" {
		return Result{}, false
	}
	top, prefix, upstream, err := o.locateIssue(ctx, req.Dir, branch)
	if err != nil {
		return Result{}, false
	}
	c, found, err := o.resolve(ctx, Lookup{Dir: top, WorkBranch: branch, Project: req.Project})
	if err != nil || !found {
		return Result{}, false
	}
	if tracked := o.git.baseOf(ctx, c.Path, branch); tracked != "" {
		upstream = tracked
	}
	return Result{Backend: BackendOvnfs, Name: c.Name, Branch: branch, Upstream: upstream, Checkout: top, Path: c.Path,
		StartDir: filepath.Join(c.Path, filepath.FromSlash(prefix))}, true
}

func (o Ovnfs) Ensure(ctx context.Context, req Request) (Result, error) {
	top, prefix, upstream, err := o.locateIssue(ctx, req.Dir, req.startBranch())
	if err != nil {
		return Result{}, err
	}
	// Before anything is made or changed: an old ovnfs is refused with the advice that fits whether the Issue has a checkout.
	lookup := Lookup{Dir: top, WorkBranch: req.startBranch(), Project: req.Project}
	c, found, err := o.resolve(ctx, lookup)
	if err != nil {
		return Result{}, CheckoutError{fmt.Errorf("ovnfs does not answer: %w", err)}
	}
	if err := o.supported(ctx); err != nil {
		return Result{}, adviseOvnfs(err, found)
	}
	result, err := o.git.openStart(ctx, BackendOvnfs, req, top, prefix, upstream)
	if err != nil {
		return Result{}, err
	}
	branch := result.Branch
	name := CheckoutName(req.Project, branch)
	result.Name = name
	if found {
		if err := o.git.markWorktree(ctx, c.Path, branch, req.IssueUID); err != nil {
			return Result{}, err
		}
		if result.Upstream, err = o.git.track(ctx, c.Path, branch, upstream); err != nil {
			return Result{}, err
		}
		result.Name = c.Name
		return result.at(c.Path), nil
	}
	path, err := o.makeCheckout(ctx, name, top, upstream, branch, req.IssueUID)
	if err != nil {
		return Result{}, err
	}
	result.Made = true
	// The checkout is marked as the Issue's before anything else is done in it (see resolve). A branch that exists already (kept by a
	// removal, made by hand or by a git worktree start) is the Issue's: it is checked out with its commits, which the checkout has,
	// for ovnfs copies every branch of the folder into it.
	setup := o.git.markWorktree(ctx, path, branch, req.IssueUID)
	if setup == nil {
		if _, showErr := o.git.out(ctx, path, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); showErr == nil {
			_, setup = o.git.out(ctx, path, "checkout", branch)
		} else {
			result.BranchMade = true
			result.BranchRemade = req.WorkBranch != ""
			_, setup = o.git.out(ctx, path, "checkout", "-b", branch, "--track", upstream)
		}
	}
	if setup == nil {
		result.Upstream, setup = o.git.track(ctx, path, branch, upstream)
	}
	ready := result.at(path)
	if setup == nil {
		// `new --rev` keeps only the ignored files, so a binding that is untracked and not ignored is copied as git does it.
		setup = o.git.copyBindingFiles(ctx, req.Dir, path, ready.StartDir)
	}
	if setup != nil {
		return Result{}, errors.Join(setup, o.Undo(ctx, ready))
	}
	return ready, nil
}

// work is what the checkout at root holds that is someone's work: every entry of `git status`, untracked files one by one, but not
// a binding copy (a copy of the folder's binding made by this module or a hook of the checkout's) and not a file the folder ignores:
// `new --rev` brings the ignored files, so one that only an uncommitted ignore rule of the folder covers reads untracked at the rev.
func (o Ovnfs) work(ctx context.Context, source, root string) ([]change, error) {
	all, _, err := o.git.tree(ctx, root)
	if err != nil {
		return nil, err
	}
	var untracked []string
	for _, c := range all {
		if c.xy == "??" {
			untracked = append(untracked, c.path)
		}
	}
	ignored, err := o.ignored(ctx, source, untracked)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(c change) bool { return c.xy == "??" && ignored[c.path] }), nil
}

// ignored is the subset of paths that the folder at source ignores, asked of git once for all of them. A path beyond a symlink makes
// git refuse the whole question (exit 128), so the paths are then asked one by one, and a path git cannot answer for is not ignored:
// it counts as work.
func (o Ovnfs) ignored(ctx context.Context, source string, paths []string) (map[string]bool, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	out, err := o.git.runWith(ctx, gitTimeout, source, strings.NewReader(strings.Join(paths, "\x00")+"\x00"), "check-ignore", "-z", "--stdin")
	ignored := map[string]bool{}
	switch {
	case err == nil:
		for path := range strings.SplitSeq(out, "\x00") {
			if path != "" {
				ignored[path] = true
			}
		}
	case gitcmd.IsExitCode(err, 1):
	case gitcmd.IsExitCode(err, 128):
		for _, path := range paths {
			if _, err := o.git.out(ctx, source, "check-ignore", "-q", "--", path); err == nil {
				ignored[path] = true
			}
		}
	default:
		return nil, err
	}
	return ignored, nil
}

// makeCheckout opens the checkout name on top at upstream and returns its path. A `new` that failed or was killed (a deadline, a
// cancel) may still have been finished by the daemon: a checkout of top by that name that nothing has touched since ovnfs made it
// is what such a `new` leaves, so it is the checkout this start makes, and not a name clash that every later start of the Issue
// would meet. The start is for branch and the Issue issueUID (see unfinished).
func (o Ovnfs) makeCheckout(ctx context.Context, name, top, upstream, branch, issueUID string) (string, error) {
	out, err := o.run(ctx, []string{"new", "--rev", upstream, "--name=" + name, top})
	if err == nil {
		var made struct {
			Checkout ovnfsCheckout `json:"checkout"`
		}
		if err := json.Unmarshal(out, &made); err != nil || made.Checkout.Path == "" {
			return "", fmt.Errorf("ovnfs new did not name the checkout it made: %q", out)
		}
		return canonical(made.Checkout.Path), nil
	}
	all, listErr := o.list(ctx)
	if listErr != nil {
		// ovnfs does not answer: that is the checkout's, the next Issue's start would meet the same.
		return "", CheckoutError{errors.Join(err, listErr)}
	}
	i := slices.IndexFunc(all, func(c ovnfsCheckout) bool { return c.Name == name })
	if i < 0 {
		return "", CheckoutError{err}
	}
	if o.unfinished(ctx, all[i], top, branch, issueUID) {
		return all[i].Path, nil
	}
	// The name is taken, by a checkout of this folder or another's: starts on this host take turns under the worktree lock, so
	// it is not a start that is making this Issue's checkout, and it is this Issue's trouble alone.
	return "", fmt.Errorf("the ovnfs checkout name %s is taken by a checkout that is not this Issue's worktree: %w", name, err)
}

// unfinished says c is what `ovnfs new --rev` leaves of top: a checkout of top, not the Issue's own, that nothing has touched since
// ovnfs made it. A checkout ovnfs just made has an empty HEAD reflog (its git folder is its own, and no earlier move is carried
// over), so any branch made or switched in it, any commit, shows there; it holds no work, and carries no marker but this start's own
// (branch and issueUID): an earlier start of this Issue that died, or whose rollback failed, between marking the checkout and making
// the branch left exactly that. A checkout of the same name that someone has used, or one that another Issue's start has already
// marked, is never taken; one nobody has touched is, whichever branch ovnfs left it on.
func (o Ovnfs) unfinished(ctx context.Context, c ovnfsCheckout, top, branch, issueUID string) bool {
	if !samePath(c.Source, top) || within(c.Path, top) {
		return false
	}
	if log, err := o.git.revCall(ctx, c.Path, nil, []string{"reflog", "show", "--format=%H"}, "HEAD"); err != nil || log != "" {
		return false
	}
	if o.claimedByOther(ctx, c.Path, branch, issueUID) {
		return false
	}
	work, err := o.work(ctx, c.Source, c.Path)
	return err == nil && len(work) == 0
}

// claimedByOther says the checkout at path carries a branch marker (markWorktree) that is not this branch's of this Issue's: a start
// made or reused it as another Issue's.
func (o Ovnfs) claimedByOther(ctx context.Context, path, branch, issueUID string) bool {
	if o.git.markedFor(ctx, path, branch, issueUID) {
		return false
	}
	file, err := o.git.adminFile(ctx, path, branchMarkerName)
	if err != nil {
		return false
	}
	_, err = os.Stat(file)
	return err == nil
}

// Undo removes the checkout this start made, never by force: `ovnfs rm` refuses commits that were not landed, and a checkout with
// uncommitted changes stays, with the error saying so. Every entry of `git status` is a change, an untracked file too, except a
// binding copy and a file the folder ignores (see work).
func (o Ovnfs) Undo(ctx context.Context, r Result) error {
	// A rollback runs after the start failed, perhaps because ctx ended.
	ctx = context.WithoutCancel(ctx)
	work, err := o.work(ctx, r.Checkout, r.Path)
	if err != nil {
		return err
	}
	if len(work) > 0 {
		return fmt.Errorf("ovnfs checkout %s has changes that are not this start's (%s) and stays", r.Name, work[0])
	}
	_, err = o.run(ctx, []string{"rm", r.Name})
	return err
}

// landing is what `ovnfs land --dry-run` reports of a checkout that holds no work.
type landing struct {
	// Pending says the land would change the folder: the checkout has commits it lacks.
	Pending bool
	// Old is the folder branch's commit before the land, "" when ovnfs would not say.
	Old string
}

// landing asks with --skip-dirty: ovnfs refuses a checkout with an untracked file of the folder's tree (the copy of the binding
// that lets the agent reach kata) as uncommitted source changes, and the asking is only made of a checkout whose files hold no
// work (see work), so what it skips is the copies and files the folder ignores. ovnfs also refuses, with the conflict kind it gives
// every land that cannot be applied as it is, a folder whose branch holds commits the checkout is not based on (a fresh checkout
// once the person commits in the folder, or work that was landed): moved answers for any conflict, and for every dry run that finds
// something to land, by the commits. Any other failure is the answer's error.
func (o Ovnfs) landing(ctx context.Context, c ovnfsCheckout, branch string) (landing, error) {
	out, err := o.run(ctx, []string{"land", c.Name, "--dry-run", "--skip-dirty"})
	if err != nil {
		if conflictExit(err) {
			return o.moved(ctx, c, branch)
		}
		return landing{}, err
	}
	var dry struct {
		Applied   []json.RawMessage `json:"applied"`
		Merged    []json.RawMessage `json:"merged"`
		Conflicts []json.RawMessage `json:"conflicts"`
		Commit    string            `json:"commit"`
		Old       string            `json:"old"`
	}
	if err := json.Unmarshal(out, &dry); err != nil {
		return landing{}, fmt.Errorf("ovnfs land --dry-run: %w", err)
	}
	if dry.Commit == dry.Old && len(dry.Applied)+len(dry.Merged)+len(dry.Conflicts) == 0 {
		return landing{Old: dry.Old}, nil
	}
	// A dry run that would apply commits is trusted only when the checkout's tip is on no branch of the folder: with the folder
	// switched to an older ancestor, ovnfs reports the landed commits as applied.
	left, err := o.moved(ctx, c, branch)
	if err != nil {
		return landing{}, err
	}
	left.Old = dry.Old
	return left, nil
}

// conflictExit says err is ovnfs's refusal of the conflict kind: its message starts with the kind, `conflict: `, after whatever the
// runner put before ovnfs's own words (the exit status).
func conflictExit(err error) bool {
	text := err.Error()
	return strings.HasPrefix(text, "conflict: ") || strings.Contains(text, ": conflict: ")
}

// moved is the landing of a checkout whose land ovnfs refused as a conflict, or whose dry run would apply commits, in particular when the
// folder's branch moved on past what the checkout is based on: nothing is left to land when the tip of the checkout's branch is
// reachable from a branch of the folder (any of them: the person may have switched the folder to another branch, and a landed commit
// keeps its id), else the checkout has commits to land, after the rebase the agent's hand-off does. A tip the folder does not have at
// all is such a commit.
func (o Ovnfs) moved(ctx context.Context, c ovnfsCheckout, branch string) (landing, error) {
	tip, err := o.git.out(ctx, c.Path, "rev-parse", "--verify", "-q", "refs/heads/"+branch)
	if err != nil {
		return landing{}, err
	}
	holders, err := o.git.out(ctx, c.Source, "for-each-ref", "--contains", tip, "--count=1", "--format=%(refname)", "refs/heads")
	switch {
	case err == nil:
		if strings.TrimSpace(holders) != "" {
			return landing{}, nil
		}
	case gitcmd.IsExitCode(err, 129):
		// git does not know the commit: the folder has not got it.
	default:
		return landing{}, err
	}
	return landing{Pending: true}, nil
}

// reading is the Status of the checkout's files, which both of its readings (state, stateByGit) start from. Uncommitted says the
// checkout has changes that are someone's work: every entry of `git status`, untracked files one by one, less a binding copy and a
// file the folder ignores (see work).
func (o Ovnfs) reading(ctx context.Context, c ovnfsCheckout, branch string) (Status, error) {
	status := Status{Backend: BackendOvnfs, Path: c.Path, Branch: branch, Upstream: o.git.baseOf(ctx, c.Path, branch)}
	work, err := o.work(ctx, c.Source, c.Path)
	if err != nil {
		return Status{}, err
	}
	status.Uncommitted = len(work) > 0
	status.State = c.state
	return status, nil
}

// commitsAhead counts the commits ref has that the first of from, which the checkout has, lacks; counted is false when none could be
// counted.
func (o Ovnfs) commitsAhead(ctx context.Context, c ovnfsCheckout, ref string, from ...string) (ahead int, counted bool) {
	for _, base := range from {
		if base == "" {
			continue
		}
		if n, err := o.git.countRevs(ctx, c.Path, nil, base+".."+ref); err == nil {
			return n, true
		}
	}
	return 0, false
}

// state reads the checkout's Status, asking ovnfs what a land would do. Merged says a land dry run has nothing to land, which is
// asked only of a clean checkout, so a dirty one is never Merged. When the folder has no branch out, which ovnfs cannot land on, and
// for a detached checkout, git's count answers instead (stateByGit).
func (o Ovnfs) state(ctx context.Context, c ovnfsCheckout, branch string) (Status, error) {
	status, err := o.reading(ctx, c, branch)
	if err != nil || c.state == "rebasing" {
		return status, err
	}
	if c.state == "detached" || o.detached(ctx, c.Source) {
		return o.byGit(ctx, c, status), nil
	}
	var base string
	if !status.Uncommitted {
		dry, err := o.landing(ctx, c, branch)
		if err != nil {
			return Status{}, err
		}
		if !dry.Pending {
			status.Merged = true
			return status, nil
		}
		base = dry.Old
	}
	// The count starts at what the folder's branch was, which the checkout has unless the folder moved on; the checkout's own copy of
	// the upstream is the older answer. Something to land is at least one commit.
	status.Ahead, _ = o.commitsAhead(ctx, c, branch, base, status.Upstream)
	if status.Ahead == 0 && !status.Uncommitted {
		status.Ahead = 1
	}
	return status, nil
}

// stateByGit reads the checkout's Status with git's count alone, for a Pane without ovnfs on its PATH: Merged says nothing is
// uncommitted and the branch has no commit the base lacks.
func (o Ovnfs) stateByGit(ctx context.Context, c ovnfsCheckout, branch string) (Status, error) {
	status, err := o.reading(ctx, c, branch)
	if err != nil || c.state == "rebasing" {
		return status, err
	}
	return o.byGit(ctx, c, status), nil
}

// byGit completes status with git's count of the commits the checkout's upstream lacks. A land takes the checkout's branch, which a
// detached HEAD has none of: its commits are counted from HEAD.
func (o Ovnfs) byGit(ctx context.Context, c ovnfsCheckout, status Status) Status {
	ref := status.Branch
	if c.state == "detached" {
		ref = "HEAD"
	}
	ahead, counted := o.commitsAhead(ctx, c, ref, status.Upstream)
	status.Ahead = ahead
	status.Merged = counted && ahead == 0 && !status.Uncommitted
	if ahead == 0 && !status.Uncommitted && !status.Merged {
		status.Ahead = 1
	}
	return status
}

// detached says the folder at dir has no branch out.
func (o Ovnfs) detached(ctx context.Context, dir string) bool {
	_, err := o.git.out(ctx, dir, "symbolic-ref", "-q", "HEAD")
	return gitcmd.IsExitCode(err, 1)
}

func (o Ovnfs) Status(ctx context.Context, req Lookup) (Status, bool, error) {
	c, found, err := o.lookup(ctx, req)
	if err != nil || !found {
		return Status{}, false, err
	}
	status, owned, err := o.statusOf(ctx, req, c)
	return status, owned && err == nil, err
}

// statusOf is the Status of c, the checkout lookup found for req; owned is false for a checkout that is not the worktree req.Path
// names (see owns), which has no status here.
func (o Ovnfs) statusOf(ctx context.Context, req Lookup, c ovnfsCheckout) (status Status, owned bool, err error) {
	if !owns(c, req) {
		return Status{}, false, nil
	}
	status, err = o.state(ctx, c, req.branch())
	return status, true, err
}

// keptError is the refusal to remove a checkout that holds work: the checkout stays, which is no failure of the removal.
type keptError struct{ msg string }

func (e keptError) Error() string { return e.msg }

// refusal is why status is not safe to remove, nil when it is: ovnfs rm drops uncommitted edits without asking, and commits that
// were not landed are kept nowhere else.
func refusal(name string, status Status) error {
	switch {
	case status.State == "rebasing":
		return keptError{fmt.Sprintf("ovnfs checkout %s has a rebase in progress", name)}
	case status.Uncommitted:
		return keptError{fmt.Sprintf("ovnfs checkout %s has uncommitted changes", name)}
	case status.Merged:
		return nil
	case status.Ahead == 1:
		return keptError{fmt.Sprintf("ovnfs checkout %s has 1 commit not landed", name)}
	}
	return keptError{fmt.Sprintf("ovnfs checkout %s has %d commits not landed", name, status.Ahead)}
}

// removeDone is `ovnfs rm` of c once its state says it is clean and landed, for both removals. ovnfs rm checks neither the
// checkout's files nor asks for a guard against them, so the files are read again right before it runs, by the same reading as
// state (work), and edits written since keep the checkout. Commits made in between are refused by ovnfs rm itself. A checkout that
// holds anything is a keptError.
func (o Ovnfs) removeDone(ctx context.Context, c ovnfsCheckout, branch string) (Removed, error) {
	status, err := o.state(ctx, c, branch)
	if err != nil {
		return Removed{}, err
	}
	if err := refusal(c.Name, status); err != nil {
		return Removed{}, err
	}
	work, err := o.work(ctx, c.Source, c.Path)
	if err != nil {
		return Removed{}, err
	}
	if len(work) > 0 {
		return Removed{}, refusal(c.Name, Status{Uncommitted: true})
	}
	if _, err := o.run(ctx, []string{"rm", c.Name}); err != nil {
		return Removed{}, err
	}
	return Removed{Branch: status.Branch}, nil
}

// owns says c is the worktree req.Path names, or req names none: the Pane removes only the one its card showed.
func owns(c ovnfsCheckout, req Lookup) bool {
	return req.Path == "" || samePath(c.Path, req.Path)
}

func notOwned(c ovnfsCheckout, req Lookup) error {
	return fmt.Errorf("%s is not the worktree recorded for the Issue (%s)", c.Path, req.Path)
}

func (o Ovnfs) Remove(ctx context.Context, req Lookup) (Removed, error) {
	c, found, err := o.lookup(ctx, req)
	if err != nil {
		return Removed{}, err
	}
	if !found {
		return Removed{}, ErrNoWorktree
	}
	return o.removeFound(ctx, req, c)
}

// removeFound removes c, the checkout lookup found for req.
func (o Ovnfs) removeFound(ctx context.Context, req Lookup, c ovnfsCheckout) (Removed, error) {
	if !owns(c, req) {
		return Removed{}, notOwned(c, req)
	}
	return o.removeDone(ctx, c, req.branch())
}

// RemoveIfDone finds the checkout through its own folder: req.Dir is the worktree's recorded path.
func (o Ovnfs) RemoveIfDone(ctx context.Context, req Lookup) (bool, error) {
	c, found, err := o.resolveFolder(ctx, req)
	if err != nil || !found {
		return false, err
	}
	return o.removeIfDone(ctx, c, req.branch())
}

// removeIfDone removes the checkout once it is clean and landed, and leaves it, without an error, when it is not.
func (o Ovnfs) removeIfDone(ctx context.Context, c ovnfsCheckout, branch string) (bool, error) {
	if c.state == "detached" {
		return false, nil
	}
	_, err := o.removeDone(ctx, c, branch)
	if _, kept := errors.AsType[keptError](err); kept {
		return false, nil
	}
	return err == nil, err
}
