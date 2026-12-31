package data

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// prGH answers the calls of a run that opens pull requests. open is the pull request `pr list` finds.
type prGH struct {
	base       string
	permission string
	name       string
	loggedOut  bool
	open       []map[string]any
	view       map[string]any
	calls      [][]string
}

func (f *prGH) run(_ context.Context, _ string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	if f.loggedOut {
		return nil, errors.New("gh repo view: To get started with GitHub CLI, please run: gh auth login")
	}
	switch args[0] + " " + args[1] {
	case "repo view":
		return json.Marshal(map[string]any{"defaultBranchRef": map[string]any{"name": f.base}, "viewerPermission": cmp.Or(f.permission, "WRITE"), "squashMergeAllowed": true, "nameWithOwner": cmp.Or(f.name, args[2])})
	case "pr list":
		return json.Marshal(append([]map[string]any{}, f.open...))
	case "pr create":
		return []byte("https://github.com/o/r/pull/5\n"), nil
	case "pr view":
		if f.view == nil {
			return json.Marshal(map[string]any{"state": "OPEN", "baseRefName": f.base})
		}
		return json.Marshal(f.view)
	}
	return nil, errors.New("unexpected gh " + strings.Join(args, " "))
}

func (f *prGH) call(verb string) []string {
	i := slices.IndexFunc(f.calls, func(args []string) bool { return args[0]+" "+args[1] == verb })
	if i < 0 {
		return nil
	}
	return f.calls[i]
}

// githubRemote gives the repository dir the remote name, whose configured URL is on GitHub and which git reaches in a bare
// repository on disk.
func githubRemote(t *testing.T, dir, name, repo string) string {
	t.Helper()
	bare := t.TempDir()
	git(t, bare, "init", "-q", "--bare")
	address := "https://github.com/" + repo + ".git"
	git(t, dir, "config", "url."+bare+".insteadOf", address)
	git(t, dir, "remote", "add", name, address)
	return bare
}

// prFixture is a lead fixture of a run with --pr whose origin is o/r.
type prFixture struct {
	leadFixture
	gh     *prGH
	origin string
	base   string
}

func newPRFixture(t *testing.T, flags model.CrunchFlags) prFixture {
	t.Helper()
	flags.PR = true
	f := prFixture{leadFixture: newLeadFixture(t, flags)}
	f.base = gitOutput(t, f.repo, "symbolic-ref", "--short", "HEAD")
	f.gh = &prGH{base: f.base}
	f.gateway.gh = f.gh.run
	f.origin = githubRemote(t, f.repo, "origin", "o/r")
	git(t, f.repo, "push", "-q", "origin", f.base)
	f.change(func(r *model.CrunchRun) {
		r.MergeRepo, r.BaseRemote, r.BaseBranch = "o/r", "origin", f.base
		r.MayMerge = flags.Merge
	})
	f.must(f.gateway.fetchCrunchBase(f.ctx, f.repo, "origin", f.base))
	return f
}

// finished is an Issue whose commit passed `finish`.
func (f prFixture) finished(title string) (uid, ref, sha string, t model.CrunchIssue) {
	f.t.Helper()
	uid, ref, t = f.started(title, model.CrunchAgentCloses)
	sha = f.work(t, title+".txt")
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref, Commit: sha})
	return uid, ref, sha, f.entry(uid)
}

func prCall(ref string) model.CrunchLeadCall {
	return model.CrunchLeadCall{Verb: model.CrunchLeadPR, Ref: ref, Title: "-title", Body: "what changed"}
}

// remoteHead is where branch stands in the bare repository, "" when it has no such branch.
func remoteHead(t *testing.T, bare, branch string) string {
	t.Helper()
	return gitOutput(t, bare, "for-each-ref", "--format=%(objectname)", "refs/heads/"+branch)
}

func (f prFixture) meta(uid string) (map[string]any, string) {
	f.t.Helper()
	shown, err := f.client.crunchShow(f.ctx, uid)
	f.must(err)
	return shown.Issue.Metadata, derefString(shown.Issue.Owner)
}

func TestCrunchPRPushesThroughTheHooksAndParksTheIssue(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{})
	hooks := t.TempDir()
	ran := filepath.Join(hooks, "ran")
	f.must(os.WriteFile(filepath.Join(hooks, "pre-push"), []byte("#!/bin/sh\ntouch '"+ran+"'\ntest ! -e '"+ran+".refuse' || { echo gate says no; exit 1; }\n"), 0o700))
	git(t, f.repo, "config", "core.hooksPath", hooks)

	uid, ref, sha, entry := f.finished("one")
	// An agent that was told to close its Issue is not: the run closes it, after the merge.
	if entry.Stage != model.CrunchWorking || entry.Closer != model.CrunchRunCloses || entry.Commit != sha {
		t.Fatalf("after finish %+v", entry)
	}
	if got := remoteHead(t, f.origin, entry.Branch); got != "" {
		t.Fatalf("finish pushed %s", got)
	}

	f.must(os.WriteFile(ran+".refuse", nil, 0o600))
	f.refused(prCall(ref), "gate says no")
	if got := f.entry(uid); got.Stage != model.CrunchWorking || remoteHead(t, f.origin, entry.Branch) != "" || f.gh.call("pr create") != nil {
		t.Fatalf("after a refused push %+v", got)
	}
	f.must(os.Remove(ran + ".refuse"))

	text := f.ok(prCall(ref))
	if _, err := os.Stat(ran); err != nil || remoteHead(t, f.origin, entry.Branch) != sha {
		t.Fatalf("hook %v, origin at %q, want %s", err, remoteHead(t, f.origin, entry.Branch), sha)
	}
	create := f.gh.call("pr create")
	marker := "<!-- tern-kata crunch " + f.record().IssueUID + " " + uid + " -->"
	for _, want := range []string{"--repo=o/r", "--head=" + entry.Branch, "--base=" + f.base, "--title=-title", "--body=what changed\n\n" + marker} {
		if !slices.Contains(create, want) {
			t.Errorf("pr create %v lacks %s", create, want)
		}
	}
	got := f.entry(uid)
	if got.Stage != model.CrunchParked || got.PR == nil || got.PR.URL != "https://github.com/o/r/pull/5" || got.PR.Head != sha || !strings.Contains(text, got.PR.URL) {
		t.Fatalf("parked %+v %+v\n%s", got, got.PR, text)
	}
	meta, owner := f.meta(uid)
	if owner != "" || meta[model.WorkPRURLKey] != got.PR.URL || meta[model.WorkPRStateKey] != "open" || crunchMark(meta).Commit != sha {
		t.Fatalf("owner %q, metadata %v", owner, meta)
	}
}

func TestCrunchPRTakesTheOpenPullRequestAndRepeatsAfterAMend(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{Merge: true})
	uid, ref, sha, entry := f.finished("one")
	// A create that did not answer left a pull request with the run's marker.
	marker := "<!-- tern-kata crunch " + f.record().IssueUID + " " + uid + " -->"
	f.gh.open = []map[string]any{
		{"url": "https://github.com/o/r/pull/8", "number": 8, "baseRefName": f.base, "body": marker, "headRepositoryOwner": map[string]any{"login": "stranger"}},
		{"url": "https://github.com/o/r/pull/7", "number": 7, "baseRefName": "release", "body": marker, "headRepositoryOwner": map[string]any{"login": "o"}},
		{"url": "https://github.com/o/r/pull/9", "number": 9, "baseRefName": f.base, "body": "what changed\n\n" + marker, "headRepositoryOwner": map[string]any{"login": "o"}},
	}
	f.ok(prCall(ref))
	got := f.entry(uid)
	if got.Stage != model.CrunchMerging || got.PR.Number != 9 || f.gh.call("pr create") != nil {
		t.Fatalf("%s %+v, calls %v", got.Stage, got.PR, f.gh.calls)
	}
	if _, owner := f.meta(uid); owner != "tester" {
		t.Fatalf("a pull request the run merges keeps its claim, owner %q", owner)
	}

	mended := f.work(entry, "mend.txt")
	f.ok(prCall(ref))
	if got := f.entry(uid); got.PR.Head != mended || got.Commit != mended || remoteHead(t, f.origin, entry.Branch) != mended || mended == sha {
		t.Fatalf("after a mend %+v %+v", got, got.PR)
	}
}

func TestCrunchPRParksAnOpenPullRequestTheRunDidNotOpen(t *testing.T) {
	for _, row := range []struct{ name, base, body, note string }{
		{"no marker", "", "mine", "did not open it"},
		{"another base", "release", "<marker>", "goes into release"},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newPRFixture(t, model.CrunchFlags{Merge: true})
			uid, ref, _, _ := f.finished("one")
			base, body := cmp.Or(row.base, f.base), strings.ReplaceAll(row.body, "<marker>", "<!-- tern-kata crunch "+f.record().IssueUID+" "+uid+" -->")
			f.gh.open = []map[string]any{{"url": "https://github.com/o/r/pull/9", "number": 9, "baseRefName": base, "body": body,
				"headRepositoryOwner": map[string]any{"login": "o"}}}
			f.ok(prCall(ref))
			got := f.entry(uid)
			if got.Stage != model.CrunchParked || got.PR.Number != 9 || !strings.Contains(got.PR.Note, row.note) || f.gh.call("pr create") != nil {
				t.Fatalf("%s %+v", got.Stage, got.PR)
			}
			if _, owner := f.meta(uid); owner != "" {
				t.Fatalf("owner %q", owner)
			}
		})
	}
}

func TestCrunchPROpensNoSecondPullRequestForOneThatEndedDuringThePush(t *testing.T) {
	for state, want := range map[string]string{"MERGED": "was merged before this push", "CLOSED": "was closed"} {
		t.Run(state, func(t *testing.T) {
			f := newPRFixture(t, model.CrunchFlags{Merge: true})
			_, ref, _, entry := f.finished("one")
			f.ok(prCall(ref))
			f.work(entry, "mend.txt")
			f.gh.view = map[string]any{"state": state, "baseRefName": f.base}
			f.gh.calls = nil
			f.refused(prCall(ref), want)
			if f.gh.call("pr create") != nil {
				t.Fatalf("calls %v", f.gh.calls)
			}
		})
	}
}

func TestCrunchPRUnderVerifyPushesOnlyAConfirmedCommit(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{Verify: true, Merge: true})
	uid, ref, entry := f.started("one", "")
	confirm := func(sha string) string {
		claim := f.comment(uid, "tester", "worker-1", "Done in "+sha+": the change is made and its tests pass.", "", "")
		f.comment(uid, "tester", "lead-1", "Checked the work and ran its tests myself; both are fine.", g.Confirm, claim)
		return claim
	}
	sha := f.work(entry, "one.txt")
	first := confirm(sha)
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref, Commit: sha})
	mended := f.work(entry, "mend.txt")
	f.refused(prCall(ref), "is not confirmed")
	if got := remoteHead(t, f.origin, entry.Branch); got != "" {
		t.Fatalf("pushed %s", got)
	}
	confirm(mended)
	f.ok(prCall(ref))
	if got := f.entry(uid); got.PR == nil || got.PR.Head != mended || got.PR.Claim == "" || got.PR.Claim == first {
		t.Fatalf("%+v", got.PR)
	}
}

func TestCrunchPRLeavesAllItOpensToAPersonWhoMayNotMerge(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{Merge: true})
	f.gh.permission = "READ"
	run := model.CrunchRun{Flags: model.CrunchFlags{PR: true, Merge: true}}
	f.must(f.gateway.prepareCrunchPR(f.ctx, f.repo, &run))
	if run.MayMerge || run.MergeNote == "" {
		t.Fatalf("%+v", run)
	}
	f.change(func(r *model.CrunchRun) { r.MayMerge, r.MergeNote = run.MayMerge, run.MergeNote })
	uid, ref, _, _ := f.finished("one")
	f.ok(prCall(ref))
	if got := f.entry(uid); got.Stage != model.CrunchParked || !strings.Contains(got.PR.Note, "may not merge") {
		t.Fatalf("%s %+v", got.Stage, got.PR)
	}
}

func TestCrunchPRGoesIntoTheDefaultBranchWhateverIsCheckedOut(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{Merge: true})
	git(t, f.repo, "push", "-q", "origin", f.base+":refs/heads/trunk")
	f.gh.base = "trunk"
	uid, ref, _, _ := f.finished("one")
	f.ok(prCall(ref))
	if create := f.gh.call("pr create"); !slices.Contains(create, "--base=trunk") {
		t.Fatalf("%v", create)
	}
	// The run follows the default branch from here on.
	if got := f.record().BaseBranch; got != "trunk" || f.entry(uid).Stage != model.CrunchMerging {
		t.Fatalf("base %s, %s", got, f.entry(uid).Stage)
	}
}

func TestCrunchPRRefusesWorkThatIsNotTheFinishedCommit(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{})
	uid, ref, entry := f.started("one", "")
	sha := f.work(entry, "one.txt")
	f.refused(prCall(ref), "no finished commit")
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref, Commit: sha})

	f.must(os.WriteFile(filepath.Join(entry.Worktree, "left.txt"), []byte("x"), 0o600))
	f.refused(prCall(ref), "uncommitted changes (left.txt)")
	f.must(os.Remove(filepath.Join(entry.Worktree, "left.txt")))

	git(t, entry.Worktree, "reset", "-q", "--hard", "HEAD~1")
	f.work(entry, "other.txt")
	f.refused(prCall(ref), "not the finished commit")

	if got := f.entry(uid); got.Stage != model.CrunchWorking || remoteHead(t, f.origin, entry.Branch) != "" || f.gh.call("pr create") != nil {
		t.Fatalf("a refused pr changed something: %+v", got)
	}
}

func TestCrunchPRFromAForkOpensUpstream(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{})
	upstream := githubRemote(t, f.repo, "upstream", "up/r")
	git(t, f.repo, "push", "-q", "upstream", f.base)
	f.must(f.gateway.fetchCrunchBase(f.ctx, f.repo, "upstream", f.base))
	f.change(func(r *model.CrunchRun) { r.MergeRepo, r.BaseRemote = "up/r", "upstream" })
	_, ref, sha, entry := f.finished("one")
	f.ok(prCall(ref))
	create := f.gh.call("pr create")
	if !slices.Contains(create, "--repo=up/r") || !slices.Contains(create, "--head=o:"+entry.Branch) {
		t.Fatalf("pr create %v", create)
	}
	if remoteHead(t, f.origin, entry.Branch) != sha || remoteHead(t, upstream, entry.Branch) != "" {
		t.Fatal("the branch goes to the fork only")
	}
}

func TestCrunchWithoutItsFlagsPushesNothingAndNeverRunsGH(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	f.gateway.gh = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		t.Errorf("gh %v was run", args)
		return nil, errors.New("no")
	}
	origin := githubRemote(t, f.repo, "origin", "o/r")
	_, ref, entry := f.started("one", model.CrunchRunCloses)
	sha := f.work(entry, "one.txt")
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref, Commit: sha})
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if got := remoteHead(t, origin, entry.Branch); got != "" {
		t.Fatalf("pushed %s", got)
	}
}

// otherMerges puts a commit on origin's base from elsewhere and fetches it into the checkout.
func (f prFixture) otherMerges() string {
	f.t.Helper()
	other := f.t.TempDir()
	git(f.t, other, "clone", "-q", f.origin, ".")
	git(f.t, other, "commit", "-q", "--allow-empty", "-m", "merged elsewhere")
	git(f.t, other, "push", "-q", "origin", "HEAD:"+f.base)
	f.must(f.gateway.fetchCrunchBase(f.ctx, f.repo, "origin", f.base))
	return gitOutput(f.t, other, "rev-parse", "HEAD")
}

func TestCrunchStartsANewBranchFromTheFetchedBase(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{})
	// A copy of the repository as an ovnfs checkout made before the fetch is: it lacks what arrives next.
	stale := t.TempDir()
	git(t, stale, "clone", "-q", f.repo, ".")
	git(t, stale, "checkout", "-q", "-b", "new")
	merged := f.otherMerges()
	// Commits the person has not pushed are not part of an Issue's work.
	git(t, f.repo, "commit", "-q", "--allow-empty", "-m", "unpushed")
	before := gitOutput(t, f.repo, "rev-parse", "HEAD")

	uid, _, entry := f.started("one", "")
	if got := gitOutput(t, entry.Worktree, "rev-parse", "HEAD"); got != merged || f.entry(uid).StartCommit != merged {
		t.Fatalf("the branch starts at %s, start commit %s, want %s", got, f.entry(uid).StartCommit, merged)
	}
	if got := gitOutput(t, f.repo, "rev-parse", "HEAD"); got != before {
		t.Fatalf("the person's checkout moved to %s", got)
	}

	made, err := startCrunchBranch(f.ctx, stale, f.repo, "new", f.base, f.record())
	f.must(err)
	if got := gitOutput(t, stale, "rev-parse", "HEAD"); got != merged || made == merged {
		t.Fatalf("a copy without the base is at %s, was made at %s", got, made)
	}
}

func TestCrunchMovesNoBranchThatIsNotAsItWasMade(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{})
	dir := t.TempDir()
	git(t, dir, "clone", "-q", f.repo, ".")
	git(t, dir, "checkout", "-q", "-b", "new")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "own work")
	own := gitOutput(t, dir, "rev-parse", "HEAD")
	f.otherMerges()
	if _, err := startCrunchBranch(f.ctx, dir, f.repo, "new", f.base, f.record()); err == nil {
		t.Fatal("a branch with its own commit was moved")
	}
	git(t, dir, "reset", "-q", "--hard", "HEAD~1")
	f.must(os.WriteFile(filepath.Join(dir, "left.txt"), []byte("x"), 0o600))
	if _, err := startCrunchBranch(f.ctx, dir, f.repo, "new", f.base, f.record()); err == nil {
		t.Fatal("a worktree with a change was moved")
	}
	if got := gitOutput(t, dir, "rev-parse", "HEAD"); got == own || got != gitOutput(t, f.repo, "rev-parse", "HEAD") {
		t.Fatalf("moved to %s", got)
	}
}

func TestCrunchLeavesAnExistingIssueBranchWhereItIs(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{})
	uid, ref := f.prepared("one", "one.txt")
	git(t, f.repo, "checkout", "-q", "-b", "kept")
	git(t, f.repo, "commit", "-q", "--allow-empty", "-m", "earlier work")
	kept := gitOutput(t, f.repo, "rev-parse", "HEAD")
	git(t, f.repo, "checkout", "-q", f.base)
	f.must(f.client.patchCrunch(f.ctx, uid, "tester", map[string]any{model.WorkBranchKey: "kept"}))
	f.otherMerges()

	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: ref})
	entry := f.entry(uid)
	if got := gitOutput(t, entry.Worktree, "rev-parse", "HEAD"); got != kept || entry.StartCommit != kept {
		t.Fatalf("an existing branch moved to %s, want %s", got, kept)
	}
}

func TestCrunchCountsASquashedPullRequestOfAnEarlierRunAsMerged(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{})
	// The work of the earlier run: a commit that will never be in the base.
	git(t, f.repo, "checkout", "-q", "-b", "earlier")
	git(t, f.repo, "commit", "-q", "--allow-empty", "-m", "work")
	sha := gitOutput(t, f.repo, "rev-parse", "HEAD")
	git(t, f.repo, "checkout", "-q", f.base)
	uid := f.add("earlier work")
	f.must(f.client.patchCrunch(f.ctx, uid, "tester", map[string]any{
		crunchFinishedKey:  CrunchMark{Commit: sha, Branch: "earlier", At: f.gateway.now()},
		model.WorkPRURLKey: "https://github.com/o/r/pull/3", model.WorkPRStateKey: "open",
	}))
	merged := func() bool {
		t.Helper()
		issues, err := f.gateway.crunchIssues(f.ctx, f.record())
		f.must(err)
		i := slices.IndexFunc(issues, func(c model.CrunchCandidate) bool { return c.UID == uid })
		return issues[i].Merged
	}
	f.gh.view = map[string]any{"state": "MERGED", "headRefOid": sha, "baseRefName": f.base,
		"mergeCommit": map[string]string{"oid": strings.Repeat("c", 40)}}

	// A plain run looks the pull request up too, and writes nothing to GitHub.
	f.change(func(r *model.CrunchRun) { r.Flags.PR, r.MergeRepo, r.BaseRemote, r.BaseBranch = false, "", "", "" })
	candidate := func() model.CrunchCandidate {
		t.Helper()
		issues, err := f.gateway.crunchIssues(f.ctx, f.record())
		f.must(err)
		return issues[slices.IndexFunc(issues, func(c model.CrunchCandidate) bool { return c.UID == uid })]
	}
	f.gh.loggedOut = true
	if c := candidate(); c.Merged || !strings.Contains(c.Unreadable, "`gh` cannot tell") {
		t.Fatalf("without gh: %+v", c)
	}
	f.gh.loggedOut = false
	f.gateway.prSeen.seen = nil
	if c := candidate(); !c.Merged || !c.Unpulled || c.Unreadable != "" {
		t.Fatalf("merged on GitHub: %+v", c)
	}
	for _, args := range f.gh.calls {
		if verb := args[0] + " " + args[1]; verb != "repo view" && verb != "pr view" {
			t.Fatalf("a plain run only reads: %v", args)
		}
	}
	f.gateway.prSeen.seen, f.gh.calls = nil, nil
	f.change(func(r *model.CrunchRun) {
		r.Flags.PR, r.MergeRepo, r.BaseRemote, r.BaseBranch = true, "other/repo", "origin", f.base
	})
	if merged() || f.gh.call("pr view") != nil {
		t.Fatalf("a pull request of another repository was asked about: %v", f.gh.calls)
	}
	f.change(func(r *model.CrunchRun) { r.MergeRepo = "o/r" })
	if !merged() {
		t.Fatalf("a merged pull request does not count: %v", f.gh.calls)
	}
	asked := len(f.gh.calls)
	if !merged() || len(f.gh.calls) != asked {
		t.Fatalf("a merge is asked about once: %v", f.gh.calls)
	}
}

// The person squashes the pull request an earlier run left, and has not pulled: `next` closes its Issue, and what depends on it
// waits for the pull, with nothing more asked of GitHub.
func TestADependentOfASquashedCrunchIssueWaitsForThePull(t *testing.T) {
	for name, flags := range map[string]model.CrunchFlags{"plain": {}, "--pr": {PR: true}} {
		t.Run(name, func(t *testing.T) {
			f := newPRFixture(t, model.CrunchFlags{})
			git(t, f.repo, "checkout", "-q", "-b", "earlier")
			git(t, f.repo, "commit", "-q", "--allow-empty", "-m", "work")
			sha := gitOutput(t, f.repo, "rev-parse", "HEAD")
			git(t, f.repo, "checkout", "-q", "-b", "squash", f.base)
			git(t, f.repo, "commit", "-q", "--allow-empty", "-m", "squashed")
			squash := gitOutput(t, f.repo, "rev-parse", "HEAD")
			git(t, f.repo, "checkout", "-q", f.base)

			uid, dependent := f.add("earlier work"), f.add("dependent")
			_, err := f.client.CreateLinkWithResponse(f.ctx, &g.CreateLinkRequestOptions{
				PathParams: &g.CreateLinkPath{ProjectID: f.record().ProjectID, Ref: uid},
				Body:       &g.CreateLinkBody{Actor: new("tester"), Type: g.CreateLinkRequestBodyTypeBlocks, ToRef: dependent}})
			f.must(err)
			f.must(f.client.patchCrunch(f.ctx, uid, "tester", map[string]any{
				crunchFinishedKey:  CrunchMark{Commit: sha, Branch: "earlier", At: f.gateway.now()},
				model.WorkPRURLKey: "https://github.com/o/r/pull/3", model.WorkPRStateKey: "open",
			}))
			f.change(func(r *model.CrunchRun) {
				if r.Flags = flags; !flags.PR {
					r.MergeRepo, r.BaseRemote, r.BaseBranch = "", "", ""
				}
			})
			run := f.record()
			f.gh.view = map[string]any{"state": "MERGED", "headRefOid": sha, "baseRefName": f.base}
			candidates, err := f.gateway.crunchIssues(f.ctx, run)
			f.must(err)
			c := &crunchCall{g: f.gateway, ctx: f.ctx, file: f.file, run: run}
			_, err = c.closeMerged(candidates[slices.IndexFunc(candidates, func(c model.CrunchCandidate) bool { return c.UID == uid }):][:1])
			f.must(err)
			status := func() string {
				shown, err := f.client.crunchShow(f.ctx, uid)
				f.must(err)
				return shown.Issue.Status
			}
			if status() != "open" {
				t.Fatal("closed before its merge commit was named")
			}
			f.gh.view["mergeCommit"], f.gateway.prSeen.seen = map[string]string{"oid": squash}, nil
			f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
			if status() != "closed" {
				t.Fatalf("the merged Issue is %s", status())
			}

			f.gh.loggedOut, f.gateway.prSeen.seen = true, nil
			waits := func() bool {
				t.Helper()
				issues, err := f.gateway.crunchIssues(f.ctx, run)
				f.must(err)
				return len(issues[slices.IndexFunc(issues, func(c model.CrunchCandidate) bool { return c.UID == dependent })].Unmerged) > 0
			}
			if !waits() {
				t.Fatal("started without the work it depends on")
			}
			git(t, f.repo, "push", "-q", "origin", "squash:"+f.base)
			git(t, f.repo, "fetch", "-q", "origin")
			git(t, f.repo, "merge", "-q", "--ff-only", squash)
			if waits() {
				t.Fatal("pulled, and still waiting")
			}
		})
	}
}

// An Issue whose pull request the person squashed, pulled and closed by hand: only the pull request says that its work is there.
func TestNothingWaitsForASquashedCrunchIssueThatWasPulled(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{})
	git(t, f.repo, "checkout", "-q", "-b", "earlier")
	git(t, f.repo, "commit", "-q", "--allow-empty", "-m", "work")
	sha := gitOutput(t, f.repo, "rev-parse", "HEAD")
	git(t, f.repo, "checkout", "-q", f.base)
	git(t, f.repo, "commit", "-q", "--allow-empty", "-m", "squashed")
	squash := gitOutput(t, f.repo, "rev-parse", "HEAD")
	git(t, f.repo, "push", "-q", "origin", f.base)

	parent, child, dependent := f.add("parent"), f.add("child"), f.add("dependent")
	for to, kind := range map[string]g.CreateLinkRequestBodyType{parent: g.CreateLinkRequestBodyTypeParent, dependent: g.CreateLinkRequestBodyTypeBlocks} {
		_, err := f.client.CreateLinkWithResponse(f.ctx, &g.CreateLinkRequestOptions{
			PathParams: &g.CreateLinkPath{ProjectID: f.record().ProjectID, Ref: child},
			Body:       &g.CreateLinkBody{Actor: new("tester"), Type: kind, ToRef: to}})
		f.must(err)
	}
	f.must(f.client.patchCrunch(f.ctx, child, "tester", map[string]any{
		crunchFinishedKey:  CrunchMark{Commit: sha, Branch: "earlier", At: f.gateway.now()},
		model.WorkPRURLKey: "https://github.com/o/r/pull/3",
	}))
	f.must(f.client.CloseCrunchIssue(f.ctx, child, "tester", []model.CloseEvidence{{Kind: model.EvidenceCommit, Value: sha}}))
	f.gh.view = map[string]any{"state": "MERGED", "headRefOid": sha, "baseRefName": f.base, "mergeCommit": map[string]string{"oid": squash}}
	issues, err := f.gateway.crunchIssues(f.ctx, f.record())
	f.must(err)
	for _, c := range issues {
		if len(c.UnmergedChildren)+len(c.Unmerged) != 0 {
			t.Errorf("%s waits for %v %v", c.Title, c.UnmergedChildren, c.Unmerged)
		}
	}
}

func TestPreparingACrunchPRRunRefusesWhatCannotOpenOne(t *testing.T) {
	f := newCrunchFixture(t)
	base := gitOutput(t, f.repo, "symbolic-ref", "--short", "HEAD")
	gh := &prGH{base: base}
	f.gateway.gh = gh.run
	refused := func(want string) {
		t.Helper()
		run := model.CrunchRun{Flags: model.CrunchFlags{PR: true, Merge: true}}
		if err := f.gateway.prepareCrunchPR(f.ctx, f.repo, &run); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("error %v, want %q", err, want)
		}
	}
	refused("named origin")
	git(t, f.repo, "remote", "add", "origin", t.TempDir())
	refused("not on GitHub")
	git(t, f.repo, "remote", "remove", "origin")
	githubRemote(t, f.repo, "origin", "o/r")
	git(t, f.repo, "push", "-q", "origin", base)
	gh.loggedOut = true
	refused("logged-in `gh`")
	gh.loggedOut, gh.base = false, ""
	refused("no default branch")

	gh.base = base
	run := model.CrunchRun{Flags: model.CrunchFlags{PR: true, Merge: true}}
	f.must(f.gateway.prepareCrunchPR(f.ctx, f.repo, &run))
	if !run.MayMerge || run.MergeRepo != "o/r" || run.BaseRemote != "origin" || run.BaseBranch != base {
		t.Fatalf("%+v", run)
	}
}

func TestAPRRunWithoutAGitHubRemoteIsRefusedBeforeAnythingIsMade(t *testing.T) {
	h := newDriveHost(t)
	cmd := h.startCmd()
	cmd.Flags.PR = true
	got := as[model.CrunchStarted](t, run(t, h.gateway, cmd))
	if got.Err == nil || !strings.Contains(got.Err.Error(), "origin") || h.openRunIssues() != 0 {
		t.Fatalf("%v, %d run Issues", got.Err, h.openRunIssues())
	}
	if runs, err := ReadCrunchRuns(h.runsFile()); err != nil || len(runs) != 0 {
		t.Fatal(runs, err)
	}
}

func TestGHPRFilesNamesBothSidesOfARenameAndRefusesAPartialList(t *testing.T) {
	changed, pages := 2, `[{"filename":"new","previous_filename":"old"}][{"filename":"b"}]`
	g := &Gateway{gh: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if slices.Contains(args, "--paginate") {
			return []byte(pages), nil
		}
		return []byte(`{"changed_files":` + strconv.Itoa(changed) + `}`), nil
	}}
	files, err := g.ghPRFiles(t.Context(), ".", "o/r", 1)
	if err != nil || !slices.Equal(files, []string{"new", "old", "b"}) {
		t.Fatal(files, err)
	}
	for _, count := range []int{3, ghMaxFiles + 1} {
		changed = count
		if _, err := g.ghPRFiles(t.Context(), ".", "o/r", 1); !errors.Is(err, errCrunchFilesIncomplete) {
			t.Errorf("%d files: %v", count, err)
		}
	}
}

func TestGHChecksKeepsTheNewestRunOfACheck(t *testing.T) {
	var rollup []ghRollup
	if err := json.Unmarshal([]byte(`[
		{"name":"test","workflowName":"ci","status":"COMPLETED","conclusion":"FAILURE","startedAt":"2026-01-01T00:00:00Z"},
		{"name":"test","workflowName":"ci","status":"COMPLETED","conclusion":"SUCCESS","startedAt":"2026-01-01T01:00:00Z"},
		{"__typename":"CheckRun","name":"lint","workflowName":"ci","status":"QUEUED","conclusion":"","startedAt":"2026-01-01T01:00:00Z","completedAt":"0001-01-01T00:00:00Z"},
		{"name":"docs","status":"COMPLETED","conclusion":"SKIPPED"},
		{"__typename":"StatusContext","context":"external","state":"ERROR","startedAt":"2026-01-01T01:00:00Z","targetUrl":""}]`), &rollup); err != nil {
		t.Fatal(err)
	}
	for i, run := range []int{1, 2} {
		rollup[i].DetailsURL = "https://github.com/o/r/actions/runs/" + strconv.Itoa(run) + "/job/9"
	}
	want := []ghCheck{{"ci / test", ghCheckPassed}, {"ci / lint", ghCheckPending}, {"docs", ghCheckPassed}, {"external", ghCheckFailed}}
	if got := ghChecks(rollup, map[int64]string{1: "push", 2: "push"}); !slices.Equal(got, want) {
		t.Fatalf("%v", got)
	}
	// The same names from two events are two checks: the newer pass does not replace the failure.
	for _, events := range []map[int64]string{{1: "push", 2: "pull_request"}, nil} {
		if got := ghChecks(rollup[:2], events); !slices.ContainsFunc(got, func(c ghCheck) bool { return c.State == ghCheckFailed }) {
			t.Errorf("%v: %v", events, got)
		}
	}
}

func TestCrunchRepoOfReadsGitHubRemotesOnly(t *testing.T) {
	for url, want := range map[string]string{
		"https://github.com/o/r.git": "o/r", "git@github.com:o/r": "o/r", "ssh://git@ssh.github.com:443/o/r.git": "o/r",
		"https://ghe.example.com/o/r": "ghe.example.com/o/r", "/srv/git/r.git": "", "file:///srv/o/r": "", "../r": "",
		`C:\src\r`: "", "https://github.com/o": "", "git@github.com:-x/r": "",
	} {
		if got, ok := crunchRepoOf(url); got != want || ok != (want != "") {
			t.Errorf("%s: %q %v", url, got, ok)
		}
	}
	for url, want := range map[string]bool{
		"https://github.com/o/r/pull/4": true, "https://github.com/x/r/pull/4": false, "https://evil.test/o/r/pull/4": false,
		"http://github.com/o/r/pull/4": false, "https://github.com/o/r/pull/4?x": false, "--web": false,
	} {
		if got := crunchPROf(url, "o/r"); got != want {
			t.Errorf("%s: %v", url, got)
		}
	}
}

func (f prFixture) record() model.CrunchRun {
	f.t.Helper()
	runs, err := ReadCrunchRuns(f.file)
	f.must(err)
	return runs[0]
}

func TestCrunchStartAgainOnAWaitingIssueOnlyPrintsItsBrief(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{Merge: true})
	uid, ref, sha, entry := f.finished("one")
	f.ok(prCall(ref))
	f.otherMerges()
	started := f.record().Started
	start := model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: ref}
	f.refused(start, "waits for its pull request")

	start.Again = true
	brief := f.ok(start)
	got := f.entry(uid)
	if !strings.Contains(brief, entry.Branch) || got.Stage != model.CrunchMerging || got.PR == nil || f.record().Started != started {
		t.Fatalf("%+v, %d started\n%s", got, f.record().Started, brief)
	}
	if head := gitOutput(t, got.Worktree, "rev-parse", "HEAD"); head != sha {
		t.Fatalf("the branch moved to %s", head)
	}
}

func TestCrunchMarksAMergedIssueWithTheCommitGitHubPutInTheBase(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Squashed", 1)
	pr := h.open(uid)
	// GitHub put the squashed commit into the base.
	origin := gitOutput(t, h.record().Checkout, "remote", "get-url", "origin")
	tree := gitOutput(t, origin, "rev-parse", "main^{tree}")
	pr.MergeCommit = gitOutput(t, origin, "commit-tree", tree, "-p", "main", "-m", "squashed")
	h.gh.merged = func() { gitOutput(t, origin, "update-ref", "refs/heads/main", pr.MergeCommit) }
	h.look()
	mark := h.state(uid).Mark
	if h.stage(uid) != model.CrunchClosed || mark == nil || mark.Commit != pr.MergeCommit || !mark.Closed {
		t.Fatalf("%s, mark %+v", h.stage(uid), mark)
	}
}

func TestCrunchParkingPutsVerifyRequiredBack(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{Verify: true})
	uid, ref, entry := f.started("one", "")
	if required := f.state(uid).VerifyRequired; required == nil || !*required {
		t.Fatalf("verify.required %v", required)
	}
	sha := f.work(entry, "one.txt")
	claim := f.comment(uid, "tester", "worker-1", "Done in "+sha+": the change is made and its tests pass.", "", "")
	f.comment(uid, "tester", "lead-1", "Checked the work and ran its tests myself; both are fine.", g.Confirm, claim)
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref, Commit: sha})
	f.ok(prCall(ref))
	if got, required := f.entry(uid).Stage, f.state(uid).VerifyRequired; got != model.CrunchParked || required != nil {
		t.Fatalf("%s, verify.required %v", got, required)
	}
}

func TestCrunchClosesAnIssueThatHadVerifyRequiredAfterTheMerge(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{Verify: true, Merge: true})
	uid, ref, entry := f.started("one", "")
	sha := f.work(entry, "one.txt")
	claim := f.comment(uid, "tester", "worker-1", "Done in "+sha+": the change is made and its tests pass.", "", "")
	f.comment(uid, "tester", "lead-1", "Checked the work and ran its tests myself; both are fine.", g.Confirm, claim)
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref, Commit: sha})
	f.ok(prCall(ref))
	required := true
	f.must(f.client.SetCrunchVerify(f.ctx, uid, "tester", &required))
	waiting := f.entry(uid)
	done, err := f.client.closeMergedCrunchPR(f.ctx, f.record(), waiting, "", f.gateway.now())
	if err != nil || !done || f.state(uid).Status != "closed" {
		t.Fatalf("%v %v", done, err)
	}
}

func TestCrunchCountsAMergedPullRequestOfARenamedRepository(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{})
	f.gh.name = "o/renamed"
	f.gh.view = map[string]any{"state": "MERGED", "headRefOid": "abc1", "baseRefName": f.base}
	if !f.gateway.crunchPRMerged(f.ctx, f.record(), "https://github.com/o/renamed/pull/3", "abc1") {
		t.Fatalf("not merged: %v", f.gh.calls)
	}
}

func TestPreviewingAMergeRunSaysWhetherThePersonMayMerge(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{PR: true, Merge: true})
	preview := func(flags model.CrunchFlags) model.CrunchPreviewed {
		return as[model.CrunchPreviewed](t, run(t, f.gateway, model.PreviewCrunch{Workspace: f.repo, ProjectID: f.project.ID, Flags: flags}))
	}
	merge := model.CrunchFlags{PR: true, Merge: true}
	for permission, want := range map[string]string{"WRITE": "You may merge in o/r.", "READ": "You may not merge in o/r, so the run opens pull requests and leaves them to be merged."} {
		f.gh.permission = permission
		if got := preview(merge); got.Err != nil || got.Merging != want {
			t.Errorf("%s: %q, %v", permission, got.Merging, got.Err)
		}
	}
	if got := preview(model.CrunchFlags{PR: true}); got.Err != nil || got.Merging != "" {
		t.Errorf("without --merge: %q, %v", got.Merging, got.Err)
	}
	// What would refuse the start refuses the preview.
	f.gh.loggedOut = true
	if got := preview(merge); got.Err == nil || !strings.Contains(got.Err.Error(), "gh auth login") {
		t.Errorf("logged out: %+v", got)
	}
}
