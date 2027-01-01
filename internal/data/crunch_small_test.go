package data

import (
	"context"
	"net/http"
	"strings"
	"testing"

	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
)

func TestCrunchTellsASubagentFromAnotherWithTheSameBeginning(t *testing.T) {
	long := strings.Repeat("a", 80)
	for _, c := range []struct {
		teammate, subagent string
		made               bool
	}{
		{"fix-1a2b3c", "fix-auth", false},
		{long[:57] + "-1a2b3c", long, true},
		{long[:56] + "-1a2b3c", long, false},
	} {
		if got := crunchMadeOf(c.teammate, c.subagent); got != c.made {
			t.Errorf("%q of %q: %v", c.teammate, c.subagent, got)
		}
	}
}

func TestCrunchPrintsStartCommandsThatCanBePasted(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref := f.prepared("One", "a.txt")
	start := "`" + crunchLeadCmd + " start " + ref
	both := func(text, args string) {
		t.Helper()
		if want := start + args + " --closes agent` or " + start + args + " --closes run`"; !strings.Contains(text, want) || strings.Contains(text, "<agent") {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	both(f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext}), "")
	// A claim whose start was cut off before it said who closes.
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: ref, Closer: model.CrunchAgentCloses})
	f.change(func(r *model.CrunchRun) { r.Issue(uid).Closer = "" })
	both(f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext}), " --again")

	prompt := CrunchLeadPrompt(model.StartAgent{Lead: &model.CrunchLead{}}, "", nil, program.Omp)
	for _, closes := range []string{"agent", "run"} {
		if want := "`" + crunchLeadCmd + " start <ref> --closes " + closes + "`"; !strings.Contains(prompt, want) {
			t.Errorf("the card lacks %q:\n%s", want, prompt)
		}
	}
}

func TestCrunchNamesTheBranchOfAnIssueReopenedAfterItsClose(t *testing.T) {
	for _, taken := range []bool{false, true} {
		f := newLeadFixture(t, model.CrunchFlags{})
		uid, ref, entry := f.started("One", model.CrunchAgentCloses)
		sha := f.work(entry, "one.txt")
		finish := model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref, Commit: sha, Tests: []string{"go test"}}
		f.ok(finish)
		f.reopen(uid)
		if !taken {
			again := "`" + crunchLeadCmd + " start " + ref + " --again` takes it up"
			f.refused(finish, ref+" is open again: "+again)
			f.change(func(r *model.CrunchRun) { r.PauseFor(model.CrunchPauseAsked, "") })
			f.refused(finish, ref+" is open again, and the run is paused: after the person resumes it, "+again)
		} else {
			f.must(f.client.ReleaseCrunchIssue(f.ctx, uid, f.state(uid).Owner))
			if claimed, _, err := f.client.ClaimCrunchIssue(f.ctx, uid, "someone-else"); err != nil || !claimed {
				t.Fatal(claimed, err)
			}
		}
		run := f.record()
		f.must(f.client.handBackReopened(f.ctx, &run, func(model.CrunchIssue) string { return "" }, f.gateway.now()))
		want := "It was reopened after the run closed it; its work is on the branch " + entry.Branch + "."
		if taken {
			want = "it was reopened, and somebody else has it; the run's work is on the branch " + entry.Branch
		}
		if summary := model.CrunchSummary(run, model.CrunchPlan{}); !strings.Contains(summary, want) {
			t.Errorf("taken %v: no %q in:\n%s", taken, want, summary)
		}
	}
}

// The closed child is not to be read by itself: one that kata cannot show would fail every look.
func TestCrunchFindsSquashedWorkWithoutReadingEachClosedIssue(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{})
	git(t, f.repo, "checkout", "-q", "-b", "earlier")
	git(t, f.repo, "commit", "-q", "--allow-empty", "-m", "work")
	sha := gitOutput(t, f.repo, "rev-parse", "HEAD")
	git(t, f.repo, "checkout", "-q", f.base)
	git(t, f.repo, "commit", "-q", "--allow-empty", "-m", "squashed")
	squash := gitOutput(t, f.repo, "rev-parse", "HEAD")
	git(t, f.repo, "push", "-q", "origin", f.base)

	parent := f.add("parent")
	var children []string
	for _, title := range []string{"with a pull request", "without one"} {
		child := f.add(title)
		children = append(children, child)
		_, err := f.client.CreateLinkWithResponse(f.ctx, &g.CreateLinkRequestOptions{
			PathParams: &g.CreateLinkPath{ProjectID: f.record().ProjectID, Ref: child},
			Body:       &g.CreateLinkBody{Actor: new("tester"), Type: g.CreateLinkRequestBodyTypeParent, ToRef: parent}})
		f.must(err)
		metadata := map[string]any{crunchFinishedKey: CrunchMark{Commit: sha, Branch: "earlier", At: f.gateway.now()}}
		if len(children) == 1 {
			metadata[model.WorkPRURLKey] = "https://github.com/o/r/pull/3"
		}
		f.must(f.client.patchCrunch(f.ctx, child, "tester", metadata))
		f.must(f.client.CloseCrunchIssue(f.ctx, child, "tester", []model.CloseEvidence{{Kind: model.EvidenceCommit, Value: sha}}))
	}
	f.gh.view = map[string]any{"state": "MERGED", "headRefOid": sha, "baseRefName": f.base, "mergeCommit": map[string]string{"oid": squash}}
	unreadable := func(w http.ResponseWriter, r *http.Request) bool {
		for _, child := range children {
			if strings.HasSuffix(r.URL.Path, child) {
				w.WriteHeader(http.StatusInternalServerError)
				return true
			}
		}
		return false
	}
	f.kata.intercept.Store(&unreadable)
	issues, err := f.gateway.crunchIssues(f.ctx, f.record())
	f.must(err)
	for _, c := range issues {
		if c.UID == parent && len(c.UnmergedChildren) != 1 {
			t.Errorf("only the child without a pull request is waited for: %v", c.UnmergedChildren)
		}
	}
}

func TestAnotherProjectsSquashedBlockerCountsByItsPullRequest(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{})
	git(t, f.repo, "checkout", "-q", "-b", "earlier")
	git(t, f.repo, "commit", "-q", "--allow-empty", "-m", "work")
	sha := gitOutput(t, f.repo, "rev-parse", "HEAD")
	git(t, f.repo, "checkout", "-q", f.base)
	git(t, f.repo, "commit", "-q", "--allow-empty", "-m", "squashed")
	squash := gitOutput(t, f.repo, "rev-parse", "HEAD")
	git(t, f.repo, "push", "-q", "origin", f.base)
	f.gh.view = map[string]any{"state": "MERGED", "headRefOid": sha, "baseRefName": f.base, "mergeCommit": map[string]string{"oid": squash}}

	here := t.TempDir()
	closed := crunchBlocker{Ref: "other#x", Commit: sha, Checkout: f.repo, PRURL: "https://github.com/o/r/pull/3"}
	run := model.CrunchRun{Project: "demo", Checkout: here}
	if has, _ := f.gateway.crunchHasCode(context.Background(), run, closed); !has {
		t.Fatalf("still waits for a merged pull request: %v", f.gh.calls)
	}
	for _, args := range f.gh.calls {
		if verb := args[0] + " " + args[1]; verb != "repo view" && verb != "pr view" {
			t.Errorf("it only reads: %v", args)
		}
	}
	f.gateway.prSeen.seen, f.gh.calls = nil, nil
	closed.PRURL = "https://github.com/other/repo/pull/3"
	if has, _ := f.gateway.crunchHasCode(context.Background(), run, closed); has || f.gh.call("pr view") != nil {
		t.Fatalf("a pull request of another repository was asked about: %v", f.gh.calls)
	}
}

func TestACrunchRunSaysAMergeWithoutACommitAndEnds(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{})
	git(t, f.repo, "checkout", "-q", "-b", "earlier")
	git(t, f.repo, "commit", "-q", "--allow-empty", "-m", "work")
	sha := gitOutput(t, f.repo, "rev-parse", "HEAD")
	git(t, f.repo, "checkout", "-q", f.base)
	uid := f.add("earlier work")
	f.must(f.client.patchCrunch(f.ctx, uid, "tester", map[string]any{
		crunchFinishedKey:  CrunchMark{Commit: sha, Branch: "earlier", At: f.gateway.now()},
		model.WorkPRURLKey: "https://github.com/o/r/pull/3", model.WorkPRStateKey: "open",
	}))
	f.gh.view = map[string]any{"state": "MERGED", "headRefOid": sha, "baseRefName": f.base}
	text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if !strings.Contains(text, f.ref(uid)+": has a merged pull request, but GitHub names no merge commit") {
		t.Errorf("not said:\n%s", text)
	}
	if runs, err := ReadCrunchRuns(f.file); err != nil || len(runs) != 0 {
		t.Errorf("the run did not end (%v):\n%s", err, text)
	}
	if f.state(uid).Status != "open" {
		t.Error("closed without the commit to wait for")
	}
}
