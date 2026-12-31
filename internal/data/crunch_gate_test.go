package data

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// whilePreparing runs change once, at the last read the run makes under its claim to merge.
func (h *mergeHost) whilePreparing(uid string, change func()) {
	h.gh.compared = func(*fakeGHPR) {
		if pr := h.record().Issue(uid).PR; pr.MergingAt != nil {
			h.gh.compared = nil
			change()
		}
	}
}

func (h *mergeHost) lead(cmd model.CrunchLeadCall) model.CrunchLeadAnswered {
	h.t.Helper()
	cmd.RunUID, cmd.Workspace = h.record().IssueUID, h.workspace
	return h.gateway.crunchLead(context.Background(), cmd)
}

func (h *mergeHost) pause() model.CrunchStateSet {
	h.t.Helper()
	got := h.gateway.setCrunchState(context.Background(), model.SetCrunchState{IssueUID: h.record().IssueUID})
	if got.Err != nil {
		h.t.Fatal(got.Err)
	}
	return got
}

func TestAHoldGivenWhileAMergeIsPreparedCallsItOff(t *testing.T) {
	for _, row := range []struct {
		name string
		hold func(*mergeHost, string)
	}{
		{"pause", func(h *mergeHost, _ string) { h.pause() }},
		{"hand-over", func(h *mergeHost, uid string) {
			if got := h.lead(model.CrunchLeadCall{Verb: model.CrunchLeadHandOver, Ref: h.record().Issue(uid).Ref, Text: "look at it"}); got.Err != nil {
				h.t.Fatal(got.Err)
			}
		}},
		{"fail", func(h *mergeHost, uid string) {
			if got := h.lead(model.CrunchLeadCall{Verb: model.CrunchLeadFail, Ref: h.record().Issue(uid).Ref, Reason: "broken"}); got.Err != nil {
				h.t.Fatal(got.Err)
			}
		}},
		{"question", func(h *mergeHost, uid string) {
			h.edit(func(r *model.CrunchRun) error {
				_, err := r.AddQuestion(model.CrunchQuestion{IssueUID: uid, Text: "which?"})
				return err
			})
		}},
		{"held for a question on another Issue", func(h *mergeHost, uid string) {
			h.edit(func(r *model.CrunchRun) error {
				id, err := r.AddQuestion(model.CrunchQuestion{IssueUID: "elsewhere", Text: "which?"})
				if err != nil {
					return err
				}
				return r.Hold(uid, []string{id})
			})
		}},
		{"a claim a machine slept through", func(h *mergeHost, _ string) { h.later(crunchCallWithin + time.Second) }},
	} {
		t.Run(row.name, func(t *testing.T) {
			h := newMergeHost(t)
			uid := h.issue("Held back", 1)
			h.open(uid)
			h.whilePreparing(uid, func() { row.hold(h, uid) })
			h.look()
			if h.gh.compared != nil {
				t.Fatal("the merge was never prepared")
			}
			if len(h.gh.merges) != 0 {
				t.Fatalf("merges %v", h.gh.merges)
			}
		})
	}
}

func TestOnceTheMergeCallIsOutPauseSaysSoAndHandOverIsRefused(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Too late", 1)
	h.open(uid)
	ref := h.record().Issue(uid).Ref
	var paused model.CrunchStateSet
	var handed model.CrunchLeadAnswered
	h.gh.before = func(*fakeGHPR) {
		handed = h.lead(model.CrunchLeadCall{Verb: model.CrunchLeadHandOver, Ref: ref, Text: "look at it"})
		paused = h.pause()
	}
	h.look()
	if !slices.Equal(paused.Merging, []string{ref}) {
		t.Fatalf("the pause said %+v", paused.Merging)
	}
	if handed.Err == nil || !strings.Contains(handed.Err.Error(), "merging") {
		t.Fatalf("hand-over: %v %q", handed.Err, handed.Text)
	}
	if h.stage(uid) != model.CrunchClosed || h.state(uid).Status != "closed" {
		t.Fatalf("%s %+v", h.stage(uid), h.state(uid))
	}
}

func TestCrunchLooksAgainWhenGitHubNamesNoMergeCommit(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Unnamed", 1)
	h.open(uid)
	h.gh.noCommit = true
	h.look()
	if h.stage(uid) != model.CrunchMerging || h.state(uid).Status != "open" {
		t.Fatalf("closed without a merge commit: %s", h.stage(uid))
	}
	h.gh.noCommit = false
	h.look()
	if h.stage(uid) != model.CrunchClosed {
		t.Fatalf("stage %s", h.stage(uid))
	}
}

func TestCrunchJudgesAPackageFileByTheKeysThatChange(t *testing.T) {
	const before = `{"name":"x","scripts":{"test":"go"},"dependencies":{"a":"1"}}`
	for _, row := range []struct {
		name, after string
		merged      bool
	}{
		{"a dependency", `{"name":"x","scripts":{"test":"go"},"dependencies":{"a":"2"}}`, true},
		{"a script", `{"name":"x","scripts":{"test":"go","postinstall":"sh x"},"dependencies":{"a":"1"}}`, false},
		{"publish settings", `{"name":"x","scripts":{"test":"go"},"publishConfig":{"access":"public"},"dependencies":{"a":"1"}}`, false},
		{"unreadable", `{"name":`, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			h := newMergeHost(t)
			uid := h.issue("Package", 1)
			pr := h.open(uid)
			pr.Files = []string{"web/package.json"}
			h.gh.contents = map[string]string{"main:web/package.json": before, pr.Head + ":web/package.json": row.after}
			h.look()
			if got := len(h.gh.merges) == 1; got != row.merged {
				t.Fatalf("merged %v, %+v", got, h.record().Issue(uid).PR)
			}
			if !row.merged && (h.stage(uid) != model.CrunchParked || !strings.Contains(h.record().Issue(uid).PR.Note, "web/package.json")) {
				t.Fatalf("%s %+v", h.stage(uid), h.record().Issue(uid).PR)
			}
		})
	}
}

func TestCrunchDoesNotTakeAHeadWithoutChecksWhereTheBaseHasThem(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Unchecked", 1)
	pr := h.open(uid)
	pr.Checks, h.gh.baseChecks = nil, 2
	h.edit(func(r *model.CrunchRun) error {
		now := h.clock()
		r.Issue(uid).PR.Green, r.Issue(uid).PR.GreenSince, r.Issue(uid).PR.PushedAt = []string{}, &now, &now
		return nil
	})
	h.later(2 * time.Minute)
	h.look()
	h.look()
	if len(h.gh.merges) != 0 || h.stage(uid) != model.CrunchMerging {
		t.Fatalf("merges %v, %s", h.gh.merges, h.stage(uid))
	}
	h.later(8 * time.Minute)
	h.look()
	if len(h.gh.merges) != 0 || h.stage(uid) != model.CrunchParked {
		t.Fatalf("merges %v, %s", h.gh.merges, h.stage(uid))
	}
}

func TestCrunchParksABlockedMergeOnlyAfterTenMinutes(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Blocked", 1)
	pr := h.open(uid)
	pr.MergeState = "BLOCKED"
	h.look()
	h.look()
	if h.stage(uid) != model.CrunchMerging {
		t.Fatalf("parked at once: %s", h.stage(uid))
	}
	h.later(9 * time.Minute)
	h.look()
	if h.stage(uid) != model.CrunchParked {
		t.Fatalf("stage %s", h.stage(uid))
	}
}

func TestCrunchParksWhatGitHubRefusesToShowAndGoesOnWithTheRest(t *testing.T) {
	h := newMergeHost(t)
	first, second := h.issue("Denied", 1), h.issue("Fine", 1)
	h.open(first)
	two := h.open(second)
	h.gh.viewErr = map[int]string{1: "gh pr view: HTTP 403: Resource not accessible"}
	two.Review = "REVIEW_REQUIRED"
	h.look()
	two.Review = ""
	h.look()
	if !slices.Equal(h.gh.merges, []int{2}) || h.stage(first) != model.CrunchMerging || h.record().GitHubDown != nil {
		t.Fatalf("merges %v, %s, %+v", h.gh.merges, h.stage(first), h.record().GitHubDown)
	}
	h.later(crunchGitHubPatience)
	h.look()
	if h.stage(first) != model.CrunchParked || h.record().State != model.CrunchRunning {
		t.Fatalf("%s %s", h.stage(first), h.record().State)
	}
}

func TestAPullRequestThatCanBeReadDoesNotEndTheOutageOfAnother(t *testing.T) {
	h := newMergeHost(t)
	first, parked := h.issue("Unreadable", 1), h.issue("Parked", 1)
	h.open(first)
	h.open(parked)
	h.edit(func(r *model.CrunchRun) error { return r.Park(parked, "yours", h.clock()) })
	h.gh.viewErr = map[int]string{1: "gh pr view: HTTP 502"}
	for range 14 {
		h.look()
		// A second drive right after finds only the parked one due.
		if _, err := h.gateway.mergeCrunch(context.Background(), *h.record()); err != nil {
			t.Fatal(err)
		}
	}
	if got := h.record(); got.State != model.CrunchPaused || got.Pause != model.CrunchPauseGitHub {
		t.Fatalf("%s %s %+v", got.State, got.Pause, got.GitHubDown)
	}
}

func TestCrunchStillSeesAPullRequestThePersonMergedAfterItHandedItOverOrIsStopping(t *testing.T) {
	for name, let := range map[string]func(*mergeHost, string){
		"handed over": func(h *mergeHost, uid string) {
			if got := h.lead(model.CrunchLeadCall{Verb: model.CrunchLeadHandOver, Ref: h.record().Issue(uid).Ref, Text: "look at it"}); got.Err != nil {
				h.t.Fatal(got.Err)
			}
		},
		"stopping": func(h *mergeHost, _ string) {
			h.edit(func(r *model.CrunchRun) error { return r.Stop() })
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMergeHost(t)
			uid := h.issue("Mine", 1)
			pr := h.open(uid)
			let(h, uid)
			pr.State = "MERGED"
			h.look()
			if h.stage(uid) != model.CrunchClosed || h.state(uid).Status != "closed" || len(h.gh.merges) != 0 {
				t.Fatalf("%s %+v", h.stage(uid), h.state(uid))
			}
		})
	}
}

func TestTheLeadHearsThatAPullRequestItMendsIsNoLongerItsOwn(t *testing.T) {
	for name, state := range map[string]string{"merged": "MERGED", "closed": "CLOSED"} {
		t.Run(name, func(t *testing.T) {
			h := newMergeHost(t)
			uid := h.issue("Mended", 1)
			pr := h.open(uid)
			pr.Behind = 1
			h.look()
			ref := h.record().Issue(uid).Ref
			pr.State = state
			h.look()
			if got := h.record().Issue(uid); got.Owed != model.CrunchOwesReading {
				t.Fatalf("%+v", got)
			}
			if text := h.driveHost.next(); !strings.Contains(text, ref) {
				t.Fatalf("next says nothing of it:\n%s", text)
			}
		})
	}
}

func TestCrunchDoesNotMergeAnIssueAnotherSessionClaimedMeanwhile(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Taken", 1)
	h.open(uid)
	h.gh.compared = func(*fakeGHPR) {
		h.gh.compared = nil
		h.kataCall(func(ctx context.Context, c *Client) error {
			if err := c.ReleaseCrunchIssue(ctx, uid, h.record().Claimant()); err != nil {
				return err
			}
			claimed, owner, err := c.ClaimCrunchIssue(ctx, uid, "eve")
			if err == nil && !claimed {
				h.t.Errorf("not claimed, owner %q", owner)
			}
			return err
		})
	}
	h.look()
	if h.gh.compared != nil || len(h.gh.merges) != 0 {
		t.Fatalf("merges %v", h.gh.merges)
	}
}

func TestCrunchDoesNotMergeACommitThatIsNotConfirmed(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Unconfirmed", 1)
	h.open(uid)
	h.edit(func(r *model.CrunchRun) error { r.Flags.Verify = true; return nil })
	h.look()
	if len(h.gh.merges) != 0 || h.stage(uid) != model.CrunchParked || !strings.Contains(h.record().Issue(uid).PR.Note, "confirm") {
		t.Fatalf("merges %v, %+v", h.gh.merges, h.record().Issue(uid).PR)
	}
}

func TestGHChecksCountsTheWorstOfTheJobsOfOneRunThatShareAName(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	job := func(run, id int, conclusion string, started time.Time) ghRollup {
		return ghRollup{Name: "test", WorkflowName: "ci", Status: "COMPLETED", Conclusion: conclusion, StartedAt: started,
			DetailsURL: "https://github.com/o/r/actions/runs/" + strconv.Itoa(run) + "/job/" + strconv.Itoa(id)}
	}
	events := map[int64]string{1: "push", 2: "push"}
	one := ghChecks([]ghRollup{job(1, 1, "FAILURE", at), job(1, 2, "SUCCESS", at.Add(time.Minute))}, events)
	if len(one) != 1 || one[0].State != ghCheckFailed {
		t.Errorf("two jobs of one run: %+v", one)
	}
	again := ghChecks([]ghRollup{job(1, 1, "FAILURE", at), job(2, 3, "SUCCESS", at.Add(time.Minute))}, events)
	if len(again) != 1 || again[0].State != ghCheckPassed {
		t.Errorf("a later run: %+v", again)
	}
}

func TestCrunchPRPushesTheCommitItCheckedWhenTheBranchGoesOn(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{})
	_, ref, sha, entry := f.finished("one")
	committed := false
	f.gateway.gh = func(ctx context.Context, dir string, args ...string) ([]byte, error) {
		if args[0]+" "+args[1] == "repo view" && !committed {
			committed = true
			git(t, entry.Worktree, "commit", "-q", "--allow-empty", "-m", "meanwhile")
		}
		return f.gh.run(ctx, dir, args...)
	}
	f.ok(prCall(ref))
	if got := remoteHead(t, f.origin, entry.Branch); !committed || got != sha {
		t.Fatalf("pushed %s, checked %s", got, sha)
	}
}

func TestCrunchPRHoldsThePullRequestWhileItRecordsAMendAndHandOverKeepsItsMark(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{Merge: true})
	uid, ref, _, _ := f.finished("one")
	f.ok(prCall(ref))
	held := false
	f.gateway.gh = func(ctx context.Context, dir string, args ...string) ([]byte, error) {
		if args[0]+" "+args[1] == "pr view" {
			pr := f.entry(uid).PR
			held = crunchClaimed(pr, f.gateway.now())
		}
		return f.gh.run(ctx, dir, args...)
	}
	f.ok(prCall(ref))
	if !held || f.entry(uid).PR.MergingAt != nil {
		t.Fatalf("held %v, %+v", held, f.entry(uid).PR)
	}
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadHandOver, Ref: ref, Text: "look at it"})
	if meta, _ := f.meta(uid); meta[crunchFinishedKey] == nil {
		t.Fatalf("the mark of the pushed work is gone: %v", meta)
	}
}

func TestCrunchTriesNoOtherMergeAfterOneGitHubStillShowsOpen(t *testing.T) {
	h := newMergeHost(t)
	first, second := h.issue("First", 1), h.issue("Second", 1)
	h.open(first)
	h.open(second)
	h.gh.accepts = true
	h.look()
	if !slices.Equal(h.gh.merges, []int{1}) {
		t.Fatalf("merges %v", h.gh.merges)
	}
}

func TestStoppingCrunchTakesAPullRequestMergedJustBeforeAsMerged(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Merged", 1)
	h.open(uid).State = "MERGED"
	got := h.gateway.setCrunchState(context.Background(), model.SetCrunchState{IssueUID: h.record().IssueUID, Stop: true})
	if got.Err != nil || !got.Ended || h.state(uid).Status != "closed" {
		t.Fatalf("%v ended %v, %+v\n%s", got.Err, got.Ended, h.state(uid), got.Summary)
	}
}

func TestCrunchPRSaysWhereTheCommitsAreWhenItsPullRequestWasParkedDuringThePush(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{Merge: true})
	uid, ref, _, _ := f.finished("one")
	f.ok(prCall(ref))
	f.gateway.gh = func(ctx context.Context, dir string, args ...string) ([]byte, error) {
		if args[0]+" "+args[1] == "repo view" {
			f.change(func(r *model.CrunchRun) { _ = r.Park(uid, "yours", f.gateway.now()) })
		}
		return f.gh.run(ctx, dir, args...)
	}
	f.refused(prCall(ref), "are on the branch of its pull request")
}
