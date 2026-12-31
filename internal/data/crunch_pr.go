package data

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	gitcmd "go.kenn.io/kit/git/cmd"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// A run started with --pr pushes each finished branch to `origin` and opens a pull request for it: in the repository of the
// `upstream` remote when there is one, else in origin's. Without the flag nothing is pushed or fetched, and `gh` is called only to
// read the pull request an earlier run left an Issue on.

const (
	crunchFetchTimeout = 5 * time.Minute
	// crunchPushTimeout is long, as a repository's pre-push hook may run its whole gate.
	crunchPushTimeout = 30 * time.Minute
	// crunchBodyRunes is the longest body GitHub takes.
	crunchBodyRunes = 65536
	// crunchOutputRunes bounds what a failed push or fetch hands back to the lead; the end says why.
	crunchOutputRunes = 2000
	// crunchPRLook is how long an answer that a pull request is not merged is taken again without asking.
	crunchPRLook = time.Minute
)

// crunchTarget is where a run's pull requests go: Repo, the repository of the remote Remote, from a branch pushed to PushRepo.
type crunchTarget struct {
	Remote   string
	Repo     string
	PushRepo string
}

// head is how `gh pr create` names branch: from a fork with the fork's owner in front.
func (t crunchTarget) head(branch string) string {
	if strings.EqualFold(t.Repo, t.PushRepo) {
		return branch
	}
	return t.pushOwner() + ":" + branch
}

func (t crunchTarget) pushOwner() string {
	parts := strings.Split(t.PushRepo, "/")
	return parts[len(parts)-2]
}

// crunchRepoOf is the repository a remote's URL names on GitHub, as `gh` takes it: owner/repo, with the host in front for a host
// other than github.com, which `gh` then accepts or refuses. A path on this machine names none.
func crunchRepoOf(remote string) (string, bool) {
	var host, path string
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "ssh" && u.Scheme != "git" {
			return "", false
		}
		host, path = u.Hostname(), u.Path
	} else {
		// The scp form, [user@]host:path. A colon after a slash is part of a path, and a single letter is a drive.
		at, rest, found := strings.Cut(remote, ":")
		if !found || strings.ContainsAny(at, `/\`) || len(at) < 2 {
			return "", false
		}
		host, path = at[strings.LastIndex(at, "@")+1:], rest
	}
	parts := strings.Split(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/")
	if host == "" || len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.HasPrefix(host, "-") || strings.HasPrefix(parts[0], "-") {
		return "", false
	}
	switch strings.ToLower(host) {
	case "github.com", "www.github.com", "ssh.github.com":
		return parts[0] + "/" + parts[1], true
	}
	return host + "/" + parts[0] + "/" + parts[1], true
}

// crunchPRTarget reads the remotes of the checkout dir. The URLs are read as configured, before any `insteadOf` rewrites them,
// which says where git connects and not which repository on GitHub it is.
func crunchPRTarget(ctx context.Context, dir string) (crunchTarget, error) {
	remoteRepo := func(keys ...string) (string, bool, error) {
		for _, key := range keys {
			out, err := crunchGit(ctx, dir, "config", "--get", key)
			if gitcmd.IsExitCode(err, 1) {
				continue
			}
			if err != nil {
				return "", false, err
			}
			repo, ok := crunchRepoOf(strings.TrimSpace(out))
			if !ok {
				return "", true, fmt.Errorf("--pr needs GitHub remotes, and %s of %s is not on GitHub", key, dir)
			}
			return repo, true, nil
		}
		return "", false, nil
	}
	push, found, err := remoteRepo("remote.origin.pushurl", "remote.origin.url")
	if err != nil {
		return crunchTarget{}, err
	}
	if !found {
		return crunchTarget{}, fmt.Errorf("--pr needs a GitHub remote named origin, and %s has none", dir)
	}
	target := crunchTarget{Remote: "origin", Repo: push, PushRepo: push}
	upstream, found, err := remoteRepo("remote.upstream.url")
	if err != nil {
		return crunchTarget{}, err
	}
	if found {
		target.Remote, target.Repo = "upstream", upstream
		return target, nil
	}
	// Without upstream the pull request goes where origin is fetched from, whatever it is pushed to.
	if fetch, found, err := remoteRepo("remote.origin.url"); err != nil {
		return crunchTarget{}, err
	} else if found {
		target.Repo = fetch
	}
	return target, nil
}

// crunchPulls is where a run's pull requests would go and whether it may merge them there. mergeNote says why it may not.
type crunchPulls struct {
	target    crunchTarget
	repo      ghRepository
	mayMerge  bool
	mergeNote string
}

// readCrunchPulls reads what decides that from the checkout dir and GitHub, and writes nothing.
func (g *Gateway) readCrunchPulls(ctx context.Context, dir string, merge bool) (crunchPulls, error) {
	var p crunchPulls
	var err error
	if p.target, err = crunchPRTarget(ctx, dir); err != nil {
		return p, err
	}
	if p.repo, err = g.ghRepoInfo(ctx, dir, p.target.Repo); err != nil {
		return p, fmt.Errorf("--pr needs a logged-in `gh` that reaches %s: %w", p.target.Repo, err)
	}
	if p.repo.DefaultBranch == "" {
		return p, fmt.Errorf("--pr: %s has no default branch yet", p.target.Repo)
	}
	if merge {
		switch {
		case !p.repo.mayMerge():
			p.mergeNote = fmt.Sprintf("You may not merge in %s, so the run opens pull requests and leaves them to be merged.", p.repo.Name)
		case len(p.repo.Methods) == 0:
			p.mergeNote = fmt.Sprintf("%s allows no way of merging, so the run opens pull requests and leaves them to be merged.", p.repo.Name)
		default:
			p.mayMerge = true
		}
	}
	return p, nil
}

// prepareCrunchPR is what a run with --pr settles before it claims anything: where its pull requests go, that `gh` can reach that
// repository, whether it may merge there, and the base, fetched.
func (g *Gateway) prepareCrunchPR(ctx context.Context, dir string, run *model.CrunchRun) error {
	p, err := g.readCrunchPulls(ctx, dir, run.Flags.Merge)
	if err != nil {
		return err
	}
	if err := g.fetchCrunchBase(ctx, dir, p.target.Remote, p.repo.DefaultBranch); err != nil {
		return err
	}
	run.MergeRepo, run.BaseRemote, run.BaseBranch = p.repo.Name, p.target.Remote, p.repo.DefaultBranch
	run.MayMerge, run.MergeNote = p.mayMerge, p.mergeNote
	return nil
}

// fetchCrunchBase brings the tracking ref of the remote's branch up to date. The checkout's own branches and files stay.
func (g *Gateway) fetchCrunchBase(ctx context.Context, dir, remote, branch string) error {
	ctx, cancel := netContext(ctx)
	defer cancel()
	return crunchGitWrite(ctx, dir, crunchFetchTimeout, "fetch", "--no-tags", "--", remote,
		"+refs/heads/"+branch+":refs/remotes/"+remote+"/"+branch)
}

// crunchGitWrite runs a git command that changes something, or takes long, with the person's config and so with their hooks. The
// error carries the end of what git and its hooks printed.
func crunchGitWrite(ctx context.Context, dir string, timeout time.Duration, args ...string) error {
	runner := gitcmd.New()
	runner.NullGlobalConfig, runner.NoSystemConfig = false, false
	runner.Env = append(os.Environ(), "LC_ALL=C")
	// A process a hook leaves behind would otherwise hold the call open.
	runner.WaitDelay, runner.AcceptSuccessfulWaitDelay = 5*time.Second, true
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	stdout, stderr, err := runner.Run(ctx, dir, nil, args...)
	if err == nil {
		return nil
	}
	said := []rune(strings.TrimSpace(string(stdout) + "\n" + string(stderr)))
	if len(said) > crunchOutputRunes {
		said = append([]rune("…"), said[len(said)-crunchOutputRunes:]...)
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	} else {
		err = errors.New("it failed")
	}
	return fmt.Errorf("git %s in %s: %w:\n%s", args[0], dir, err, string(said))
}

// startCrunchBranch sets an Issue branch this start has just made, in the worktree dir, to the base as last fetched, so that the
// work starts from what the pull request will go into: never from commits of the person's checkout that are not there. It was made
// at the branch upstream of the checkout and must still stand there, unchanged, or nothing is done. from is the lead's checkout,
// which was fetched into and whose objects a worktree made before that fetch may lack. made is where the branch stood before.
func startCrunchBranch(ctx context.Context, dir, from, branch, upstream string, run model.CrunchRun) (made string, err error) {
	ref := "refs/remotes/" + run.BaseRemote + "/" + run.BaseBranch
	base, err := crunchResolve(ctx, from, ref)
	if err != nil {
		return "", err
	}
	if base == "" {
		return "", fmt.Errorf("%s has no %s to start the branch from", from, ref)
	}
	if made, err = crunchResolve(ctx, dir, "refs/heads/"+upstream); err != nil {
		return "", err
	}
	untouched, err := crunchUntouched(ctx, dir, branch, made)
	if err != nil {
		return "", err
	}
	if !untouched {
		return "", fmt.Errorf("the new worktree %s is not as it was made from %s, so its branch is not moved", dir, upstream)
	}
	if have, err := crunchResolve(ctx, dir, base); err != nil {
		return "", err
	} else if have == "" {
		if err := crunchGitWrite(ctx, dir, crunchFetchTimeout, "fetch", "--no-tags", "--", from, ref); err != nil {
			return "", err
		}
	}
	return made, crunchGitWrite(ctx, dir, crunchFetchTimeout, "reset", "--quiet", "--hard", base)
}

// finishForPR takes the finished commit of a run with --pr: confirmed under --verify, then saved. Nothing is pushed; the lead
// does the repository's own review and gate steps first and then runs `pr`.
func (c *crunchCall) finishForPR(t model.CrunchIssue, sha string, verify bool) (string, error) {
	if verify {
		var why string
		if err := c.kata(func(ctx context.Context, k *Client) error {
			shown, err := k.crunchShow(ctx, t.UID)
			if err != nil {
				return err
			}
			_, why = crunchConfirmed(c.run, t, shown, sha)
			return nil
		}); err != nil {
			return "", err
		}
		if why != "" {
			return "", fmt.Errorf("%s is not finished: %s", t.Ref, why)
		}
	}
	if err := c.update(func(r *model.CrunchRun) error { return r.Finish(t.UID, sha) }); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s is finished at commit %s. Now do the repository's own review and gate steps in %s, commit what they ask for there, and then run `%s pr %s --title \"<title>\" --body-file <file>`.\n",
		t.Ref, sha, codeSpan(t.Worktree), crunchLeadCmd, t.Ref), nil
}

// pr pushes the finished branch and opens its pull request, or records the open one there is. Where the run merges it, the Issue then
// waits for the merge; else it is parked on the pull request and released. Running it again after more commits pushes them.
func (c *crunchCall) pr() (_ string, err error) {
	t, err := c.entry()
	if err != nil {
		return "", err
	}
	title, body := oneLine(strings.TrimSpace(c.cmd.Title)), strings.TrimSpace(c.cmd.Body)
	switch {
	case !c.run.Flags.PR:
		return "", errors.New("this run opens no pull requests: it was started without --pr")
	case t.Stage.Ended():
		return "", fmt.Errorf("%s is %s already, so nothing is pushed for it", t.Ref, t.Stage)
	case t.Stage != model.CrunchWorking && t.Stage != model.CrunchMerging || t.Worktree == "":
		return "", fmt.Errorf("%s is %s and has no finished work", t.Ref, t.Stage)
	case t.Commit == "":
		return "", fmt.Errorf("%s has no finished commit yet: run `%s finish %s --commit <sha>` first", t.Ref, crunchLeadCmd, t.Ref)
	case title == "":
		return "", errors.New("the pull request needs a title")
	case body == "":
		return "", errors.New("the pull request needs a body")
	}
	// The marker tells a later `pr`, after a create that did not answer, that the pull request is this run's.
	marker := fmt.Sprintf("<!-- tern-kata crunch %s %s -->", c.run.IssueUID, t.UID)
	if body += "\n\n" + marker; utf8.RuneCountInString(body) > crunchBodyRunes {
		return "", fmt.Errorf("the body is longer than the %d characters GitHub takes", crunchBodyRunes-utf8.RuneCountInString(marker)-2)
	}
	if err := c.g.crunchPRFree(t); err != nil {
		return "", err
	}
	var state CrunchIssueState
	if err := c.kata(func(ctx context.Context, k *Client) (err error) {
		state, err = k.ReadCrunchIssue(ctx, t.UID)
		return err
	}); err != nil {
		return "", err
	}
	if crunchClosedDone(state) {
		var passed string
		if state, passed, err = c.overruleClose(t, state); err != nil || passed != "" {
			return passed, err
		}
	}
	switch {
	case state.Status != "open":
		return "", fmt.Errorf("%s is closed in Kata, so nothing is pushed for it", t.Ref)
	case crunchForeign(c.run, t, state, c.g.now()):
		return "", fmt.Errorf("%s is claimed by another session now (owner %s), so nothing is pushed for it", t.Ref, oneLine(state.Owner))
	}
	head, err := crunchPushable(c.ctx, t)
	if err != nil {
		return "", err
	}
	target, err := crunchPRTarget(c.ctx, c.run.Checkout)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(target.Repo, c.run.MergeRepo) {
		return "", fmt.Errorf("the remotes of %s now lead to %s, and this run opens its pull requests in %s", c.run.Checkout, target.Repo, c.run.MergeRepo)
	}
	// Read afresh, as the default branch may have been renamed since the start.
	repo, err := c.g.ghRepoInfo(c.ctx, c.run.Checkout, c.run.MergeRepo)
	if err != nil {
		return "", err
	}
	if repo.DefaultBranch == "" || t.Branch == repo.DefaultBranch {
		return "", fmt.Errorf("the branch %s of %s is the default branch of %s, which the run never pushes to", t.Branch, t.Ref, repo.Name)
	}
	// Commits made after the confirmation are not confirmed, and the run would merge them.
	claim := ""
	if c.run.Flags.Verify || state.VerifyRequired != nil && *state.VerifyRequired {
		var why string
		if err := c.kata(func(ctx context.Context, k *Client) error {
			shown, err := k.crunchShow(ctx, t.UID)
			if err != nil {
				return err
			}
			claim, why = crunchConfirmed(c.run, t, shown, head)
			return nil
		}); err != nil {
			return "", err
		}
		if claim == "" {
			return "", fmt.Errorf("%s is not pushed, as commit %s is not confirmed: %s", t.Ref, head, why)
		}
	}
	// The commit that was checked, not the branch: its agent may have committed to it meanwhile.
	if err := crunchGitWrite(c.ctx, t.Worktree, crunchPushTimeout, "push", "--no-follow-tags", "origin",
		head+":refs/heads/"+t.Branch); err != nil {
		return "", fmt.Errorf("%s was not pushed, and is as it was: %w", t.Ref, err)
	}
	pushed := c.g.now().UTC().Truncate(time.Second)

	pr := model.CrunchPR{Repo: repo.Name, Head: head, Base: repo.DefaultBranch, Remote: target.Remote, PushedAt: &pushed, Claim: claim}
	// A push takes as long as the repository's hooks do, and the pull request may have been merged or closed meanwhile.
	run, found, err := findCrunchRun(c.file, c.run.IssueUID)
	if err != nil {
		return "", err
	}
	if !found {
		if t.PR != nil {
			return "", fmt.Errorf("the run ended while %s was being pushed: the commits up to %s are on the branch of its pull request %s", t.Ref, head, t.PR.URL)
		}
		return "", fmt.Errorf("the run ended while %s was being pushed, so no pull request is opened for %s", t.Ref, head)
	}
	c.run = run
	if t, err = c.entry(); err != nil {
		return "", err
	}
	switch {
	case t.Stage == model.CrunchParked && t.PR != nil:
		return "", fmt.Errorf("%s was parked for the person during the push: the commits up to %s are on the branch of its pull request %s", t.Ref, head, t.PR.URL)
	case t.Stage.Ended():
		return "", fmt.Errorf("%s is %s now, so the commits pushed at %s are in no pull request of the run", t.Ref, t.Stage, head)
	}
	if old := t.PR; old != nil {
		// Claimed until the record has the new head, so that no drive merges, parks or closes it under the writes to Kata.
		_, release, err := c.g.claimCrunchPR(c.file, c.run.IssueUID, t, false)
		if err != nil {
			return "", err
		}
		if release == nil {
			return "", c.g.crunchPRBusy(t)
		}
		defer func() { err = errors.Join(err, release()) }()
		now, err := c.g.ghPR(c.ctx, c.run.Checkout, old.Repo, old.Number)
		if err != nil {
			return "", err
		}
		switch now.State {
		case "MERGED":
			return "", fmt.Errorf("the pull request of %s was merged before this push arrived, so the commits up to %s are not all in it: run `%s next`", t.Ref, head, crunchLeadCmd)
		case "CLOSED":
			return "", fmt.Errorf("the pull request of %s was closed, so no other one is opened: run `%s next`", t.Ref, crunchLeadCmd)
		}
		pr.URL, pr.Number, pr.Opened, pr.Base = old.URL, old.Number, old.Opened, cmp.Or(now.Base, repo.DefaultBranch)
	} else {
		open, ours, found, err := c.g.ghOpenPR(c.ctx, c.run.Checkout, repo.Name, target.pushOwner(), t.Branch, repo.DefaultBranch, marker)
		switch {
		case err != nil:
			return "", err
		case found:
			pr.URL, pr.Number, pr.Opened, pr.Base = open.URL, open.Number, ours, open.Base
		default:
			pr.Opened = true
			if pr.URL, pr.Number, err = c.g.ghCreatePR(c.ctx, c.run.Checkout, repo.Name,
				ghNewPR{Head: target.head(t.Branch), Base: repo.DefaultBranch, Title: title, Body: body}); err != nil {
				return "", fmt.Errorf("%s is pushed, but its pull request was not opened; run `pr` again: %w", t.Ref, err)
			}
		}
	}

	merging := c.run.Flags.Merge && c.run.MayMerge
	why := c.run.MergeNote
	switch {
	case pr.Base != repo.DefaultBranch:
		merging, why = false, fmt.Sprintf("It goes into %s and not into %s, so the run does not merge it.", oneLine(pr.Base), repo.DefaultBranch)
	case !pr.Opened:
		merging, why = false, "This run did not open it, so it does not merge it."
	}
	note := "Open as " + pr.URL + ", waiting for you to merge it."
	if why != "" {
		note += " " + why
	}
	var left string
	if !merging {
		left = c.g.crunchAgentNamed(c.ctx, c.run, t)
		note += left
	}
	if repo.DefaultBranch != c.run.BaseBranch {
		if err := c.g.setCrunchBase(c.ctx, c.file, &c.run, repo.DefaultBranch); err != nil {
			return "", err
		}
	}
	if err := c.kata(func(ctx context.Context, k *Client) error {
		if err := k.patchCrunch(ctx, t.UID, c.run.Actor, map[string]any{
			model.WorkPRURLKey: pr.URL, model.WorkPRStateKey: "open",
			crunchFinishedKey: CrunchMark{Commit: head, Branch: t.Branch, Checkout: t.Checkout, At: c.g.now()},
		}); err != nil {
			return err
		}
		if err := restoreCrunchVerify(ctx, k, c.run.Actor, t); err != nil {
			return err
		}
		if merging {
			return nil
		}
		if left != "" {
			if _, err := k.CommentCrunch(ctx, c.run.IssueUID, t.UID, c.run.Actor, "The Crunch run let go of this Issue."+left); err != nil {
				return err
			}
		}
		return k.ReleaseCrunchIssue(ctx, t.UID, c.run.Claimant())
	}); err != nil {
		return "", err
	}
	// One write, so that no drive sees a pull request it is not to merge as waiting for one.
	if err := c.update(func(r *model.CrunchRun) error {
		if err := r.Await(t.UID, head, pr); err != nil || merging {
			return err
		}
		if err := r.Park(t.UID, note, c.g.now()); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return "", err
	}
	text := fmt.Sprintf("%s is pushed at %s, and its pull request is %s.\n", t.Ref, head, pr.URL)
	if merging {
		text += fmt.Sprintf("The run merges it once its checks and reviews allow. Run `%s next`.\n", crunchLeadCmd)
	} else {
		text += fmt.Sprintf("%s is parked on it and released: the person merges it. Run `%s next`.\n", t.Ref, crunchLeadCmd)
		if why != "" {
			text += why + "\n"
		}
		if left != "" {
			text += strings.TrimSpace(left) + "\n"
		}
	}
	return text + c.checkoutNote(), nil
}

// crunchPRFree refuses while a drive is merging or parking the Issue's pull request.
func (g *Gateway) crunchPRFree(t model.CrunchIssue) error {
	if t.PR != nil && crunchClaimed(t.PR, g.now()) {
		return g.crunchPRBusy(t)
	}
	return nil
}

func (g *Gateway) crunchPRBusy(t model.CrunchIssue) error {
	after := "in a minute"
	if t.PR != nil && t.PR.MergingAt != nil {
		after += ". Work that was cut off is let go of within " + crunchClaimLeft(t.PR, g.now())
	}
	return fmt.Errorf("the run is merging or parking the pull request of %s: run `pr` again %s", t.Ref, after)
}

// crunchPushable is the commit `pr` may push: the head of the Issue's branch in its worktree, with nothing uncommitted, at the
// finished commit or built on it.
func crunchPushable(ctx context.Context, t model.CrunchIssue) (string, error) {
	// The same files are left out as everywhere: a binding the worktree was given is not the work's.
	changed, err := crunchGit(ctx, t.Worktree, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=normal", "--",
		".", ":(exclude).kata.toml", ":(exclude).kata.local.toml")
	if err != nil {
		return "", err
	}
	if changed != "" {
		var files []string
		for entry := range strings.SplitSeq(strings.TrimSuffix(changed, "\x00"), "\x00") {
			if len(entry) > 3 {
				files = append(files, oneLine(entry[3:]))
			}
		}
		return "", fmt.Errorf("the worktree of %s has uncommitted changes (%s): commit or remove them first", t.Ref, strings.Join(files[:min(len(files), 10)], ", "))
	}
	branch, err := crunchGit(ctx, t.Worktree, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil && !gitcmd.IsExitCode(err, 1) {
		return "", err
	}
	if strings.TrimSpace(branch) != t.Branch {
		return "", fmt.Errorf("the worktree of %s is not on its branch %s", t.Ref, t.Branch)
	}
	head, err := crunchResolve(ctx, t.Worktree, "HEAD")
	if err != nil {
		return "", err
	}
	built, err := crunchReaches(ctx, t.Worktree, t.Commit, head)
	if err != nil {
		return "", err
	}
	if !built {
		return "", fmt.Errorf("the head of %s is %s, which is not the finished commit %s or built on it: run `finish` with the commit to push", t.Branch, head, t.Commit)
	}
	return head, nil
}

// crunchPRSeen keeps what GitHub said about pull requests, so that a plan does not ask about each of them every time.
type crunchPRSeen struct {
	mu   sync.Mutex
	seen map[string]crunchPRAnswer
}

type crunchPRAnswer struct {
	merged bool
	// commit is what the merge put into the base.
	commit string
	err    error
	at     time.Time
}

// crunchPRMerged says whether the pull request at prURL was merged into the base with commit in it, which a squash or a rebase
// does without the commit ever being in the base. Whatever cannot be told is not merged.
func (g *Gateway) crunchPRMerged(ctx context.Context, run model.CrunchRun, prURL, commit string) bool {
	return g.lookUpCrunchPR(ctx, run, prURL, commit).merged
}

// lookUpCrunchPR asks GitHub what crunchPRMerged answers from, err saying that `gh` could not tell. The address comes from Issue
// metadata, which anyone may write, so only a pull request of the repository this checkout's go to is asked about. A run without
// --pr only reads, when it finds an Issue that an earlier run left on a pull request; a run with it fetches the base when it
// first sees a merge, so that work started next has it.
func (g *Gateway) lookUpCrunchPR(ctx context.Context, run model.CrunchRun, prURL, commit string) crunchPRAnswer {
	var no crunchPRAnswer
	if prURL == "" || commit == "" || strings.Trim(commit, "0123456789abcdef") != "" {
		return no
	}
	repo := run.MergeRepo
	if repo == "" {
		target, err := crunchPRTarget(ctx, run.Checkout)
		if err != nil {
			return no
		}
		repo = target.Repo
	}
	key := run.Checkout + "\x00" + repo + "\x00" + prURL + "\x00" + commit + "\x00" + run.BaseBranch
	g.prSeen.mu.Lock()
	answer, known := g.prSeen.seen[key]
	g.prSeen.mu.Unlock()
	// A merge is remembered for good only with its commit, which GitHub may name later.
	if known && (answer.merged && answer.commit != "" || g.now().Sub(answer.at) < crunchPRLook) {
		return answer
	}
	seen := func(answer crunchPRAnswer) crunchPRAnswer {
		g.prSeen.mu.Lock()
		defer g.prSeen.mu.Unlock()
		if g.prSeen.seen == nil {
			g.prSeen.seen = map[string]crunchPRAnswer{}
		}
		answer.at = g.now()
		g.prSeen.seen[key] = answer
		return answer
	}
	failed := func(err error) crunchPRAnswer { return seen(crunchPRAnswer{err: err}) }
	// Another repository's pull request is not asked about, whatever the Issue says.
	named, base := repo, run.BaseBranch
	if !crunchPROf(prURL, repo) || base == "" {
		// A renamed repository has its pull requests under the new name, which a remote with the old one does not say. A run
		// without --pr has not asked where the default branch is.
		info, err := g.ghRepoInfo(ctx, run.Checkout, repo)
		if err != nil {
			return failed(err)
		}
		if info.Full != "" {
			named = info.Full
		}
		base = cmp.Or(base, info.DefaultBranch)
		if !crunchPROf(prURL, repo) && !crunchPROf(prURL, named) {
			return seen(no)
		}
	}
	pr, err := g.ghPRAt(ctx, run.Checkout, prURL)
	if err != nil {
		return failed(err)
	}
	merged := pr.State == "MERGED" && (base == "" || pr.Base == base)
	if merged && pr.Head != commit && pr.MergeCommit != commit {
		// The branch may have gone on since: the merge has the commit when the head it merged does.
		behind, err := g.ghBehindBy(ctx, run.Checkout, repo, commit, pr.Head)
		if err != nil {
			return failed(err)
		}
		merged = behind == 0
	}
	if merged && run.BaseRemote != "" {
		if err := g.fetchCrunchBase(ctx, run.Checkout, run.BaseRemote, run.BaseBranch); err != nil {
			return no
		}
	}
	return seen(crunchPRAnswer{merged: merged, commit: pr.MergeCommit})
}

// crunchPROf reports whether prURL is the address of a pull request of repo, named as crunchRepoOf names it.
func crunchPROf(prURL, repo string) bool {
	u, err := url.Parse(prURL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if strings.Count(repo, "/") == 1 {
		repo = "github.com/" + repo
	}
	at := strings.LastIndex(u.Path, "/pull/")
	if at < 0 || !strings.EqualFold(u.Host+u.Path[:at], repo) {
		return false
	}
	number := u.Path[at+len("/pull/"):]
	n, err := strconv.Atoi(number)
	return err == nil && n > 0 && strconv.Itoa(n) == number
}
