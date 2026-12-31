package data

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	gen "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// fakeGHPR is a pull request as the fake `gh` has it.
type fakeGHPR struct {
	State, Head, Mergeable, Review string
	Behind                         int
	Checks                         []string // conclusions, one check each, named test0, test1…
	Files, Previous                []string
	Short                          bool // GitHub lists fewer files than it counts
	MergeCommit                    string
	// MergeState is CLEAN and Base main unless set.
	MergeState, Base string
	Queue            bool
	Running          []string
	Reviews          []string // "who STATE", oldest first
}

// fakeGH answers the reads and writes the merge makes. A merge moves origin's main, as GitHub would.
type fakeGH struct {
	mu     sync.Mutex
	prs    map[int]*fakeGHPR
	merges []int
	down   bool
	// refuse is what `pr merge` says instead of merging; before runs first, as a push between the read and the merge does.
	refuse string
	before func(*fakeGHPR)
	merged func()
	// accepts has `pr merge` succeed and merge nothing, as with a merge queue. compared runs after each read of a distance to
	// the base.
	accepts  bool
	compared func(*fakeGHPR)
	base     string // the repository's default branch, main unless set
	// tip is the commit a merged pull request names as its merge commit, unless it has its own; noCommit has it name none.
	tip      string
	noCommit bool
	// contents are the files GitHub has, by "ref:path"; baseChecks is how many check runs the base's latest commit has.
	contents   map[string]string
	baseChecks int
	// viewErr is what `pr view` of that number says instead of answering.
	viewErr map[int]string
	// mergeBase is where a head left the base, main unless set; compareErr is what the next compare says instead of answering.
	mergeBase, compareErr string
}

func (f *fakeGH) run(_ context.Context, _ string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return nil, errors.New("gh: could not resolve host github.com")
	}
	out := func(v any) ([]byte, error) { return json.Marshal(v) }
	last := args[len(args)-1]
	switch args[0] + " " + args[1] {
	case "repo view":
		return out(map[string]any{"squashMergeAllowed": true, "viewerPermission": "WRITE", "nameWithOwner": "o/r",
			"defaultBranchRef": map[string]any{"name": cmp.Or(f.base, "main")}})
	case "api graphql":
		n, _ := strconv.Atoi(strings.TrimPrefix(last, "number="))
		return out(map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequest": map[string]any{
			"isMergeQueueEnabled": f.prs[n].Queue}}}})
	case "pr view":
		// `gh` also takes the pull request by its address.
		n, _ := strconv.Atoi(path.Base(args[2]))
		pr := f.prs[n]
		rollup := []map[string]any{}
		for i, c := range pr.Checks {
			rollup = append(rollup, map[string]any{"name": "test" + strconv.Itoa(i), "status": "COMPLETED", "conclusion": c})
		}
		reviews := []map[string]any{}
		for _, r := range pr.Reviews {
			who, state, _ := strings.Cut(r, " ")
			reviews = append(reviews, map[string]any{"author": map[string]any{"login": who}, "state": state})
		}
		view := map[string]any{"number": n, "state": pr.State, "headRefOid": pr.Head, "baseRefName": cmp.Or(pr.Base, "main"),
			"mergeable": pr.Mergeable, "reviewDecision": pr.Review, "statusCheckRollup": rollup, "reviews": reviews,
			"mergeStateStatus": cmp.Or(pr.MergeState, "CLEAN")}
		if said := f.viewErr[n]; said != "" {
			return nil, errors.New(said)
		}
		if commit := cmp.Or(pr.MergeCommit, f.tip); commit != "" && pr.State == "MERGED" && !f.noCommit {
			view["mergeCommit"] = map[string]string{"oid": commit}
		}
		return out(view)
	case "pr merge":
		n, _ := strconv.Atoi(args[2])
		pr := f.prs[n]
		if f.before != nil {
			f.before(pr)
		}
		if f.refuse != "" {
			return nil, errors.New(f.refuse)
		}
		if !slices.Contains(args, "--match-head-commit="+pr.Head) {
			return nil, errors.New("gh pr merge: GraphQL: Head branch was modified. Review and try the merge again. (mergePullRequest)")
		}
		if f.accepts {
			f.merges = append(f.merges, n)
			return nil, nil
		}
		pr.State = "MERGED"
		f.merges = append(f.merges, n)
		if f.merged != nil {
			f.merged()
		}
		return nil, nil
	}
	if _, rest, ok := strings.Cut(last, "/contents/"); ok {
		file, ref, _ := strings.Cut(rest, "?ref=")
		ref, _ = url.QueryUnescape(ref)
		content, has := f.contents[ref+":"+file]
		if !has {
			return nil, errors.New("gh api: Not Found (HTTP 404)")
		}
		return []byte(content), nil
	}
	if strings.HasSuffix(last, "/check-runs?per_page=1") || strings.HasSuffix(last, "/status?per_page=1") {
		total := 0
		if strings.HasSuffix(last, "/check-runs?per_page=1") {
			total = f.baseChecks
		}
		return out(map[string]int{"total_count": total})
	}
	if _, rest, ok := strings.Cut(args[len(args)-1], "/actions/runs?"); ok {
		query, _ := url.ParseQuery(rest)
		runs := []map[string]any{}
		for _, pr := range f.prs {
			if pr.Head == query.Get("head_sha") {
				for i, name := range pr.Running {
					runs = append(runs, map[string]any{"id": i + 1, "name": name, "event": "push", "status": "queued"})
				}
			}
		}
		return out(map[string]any{"total_count": len(runs), "workflow_runs": runs})
	}
	if _, rest, ok := strings.Cut(last, "/compare/"); ok {
		if f.compareErr != "" {
			said := f.compareErr
			f.compareErr = ""
			return nil, errors.New(said)
		}
		_, rest, _ = strings.Cut(rest, "...")
		head, _, _ := strings.Cut(rest, "?")
		for _, pr := range f.prs {
			if pr.Head == head {
				behind := pr.Behind
				if f.compared != nil {
					f.compared(pr)
				}
				return out(map[string]any{"behind_by": behind, "merge_base_commit": map[string]string{"sha": cmp.Or(f.mergeBase, "main")}})
			}
		}
		return nil, errors.New("no such commit")
	}
	_, rest, _ := strings.Cut(last, "/pulls/")
	number, files, _ := strings.Cut(rest, "/files")
	n, _ := strconv.Atoi(number)
	pr := f.prs[n]
	if files == "" {
		count := len(pr.Files)
		if pr.Short {
			count++
		}
		return out(map[string]int{"changed_files": count})
	}
	page := []map[string]string{}
	for i, name := range pr.Files {
		file := map[string]string{"filename": name}
		if i < len(pr.Previous) {
			file["previous_filename"] = pr.Previous[i]
		}
		page = append(page, file)
	}
	return out(page)
}

// mergeHost is a running --merge run whose checkout has an origin to fetch from.
type mergeHost struct {
	*driveHost
	gh   *fakeGH
	next int
}

func newMergeHost(t *testing.T) *mergeHost {
	t.Helper()
	h := &mergeHost{driveHost: newDriveHost(t), gh: &fakeGH{prs: map[int]*fakeGHPR{}}}
	checkout := h.begin().Run.Checkout
	gitRepoAt(t, checkout)
	origin := t.TempDir()
	gitOutput(t, origin, "init", "-q", "--bare", "-b", "main")
	gitOutput(t, checkout, "remote", "add", "origin", origin)
	gitOutput(t, checkout, "push", "-q", "origin", "main")
	h.gh.tip = gitOutput(t, checkout, "rev-parse", "HEAD")
	h.gateway.gh = h.gh.run
	h.edit(func(r *model.CrunchRun) error {
		r.Flags.PR, r.Flags.Merge, r.MayMerge = true, true, true
		r.MergeRepo, r.BaseRemote, r.BaseBranch = "o/r", "origin", "main"
		return nil
	})
	return h
}

// open records uid as waiting on a new pull request that may be merged, and returns that pull request.
func (h *mergeHost) open(uid string) *fakeGHPR {
	h.t.Helper()
	h.next++
	h.take(uid, model.CrunchBegin{Branch: "work", Worktree: h.record().Checkout})
	h.gh.prs[h.next] = &fakeGHPR{State: "OPEN", Head: strings.Repeat(strconv.Itoa(h.next), 40), Mergeable: "MERGEABLE",
		Checks: []string{"SUCCESS"}, Files: []string{"main.go"}}
	h.push(uid, h.next, h.gh.prs[h.next].Head)
	return h.gh.prs[h.next]
}

// push is what `crunch-lead pr` records after a push of head.
func (h *mergeHost) push(uid string, number int, head string) {
	h.t.Helper()
	pushed := h.clock().Add(-time.Hour)
	// An earlier look found the checks of the head passed.
	var green []string
	for i := range h.gh.prs[number].Checks {
		green = append(green, "test"+strconv.Itoa(i))
	}
	h.edit(func(r *model.CrunchRun) error {
		return r.Await(uid, head, model.CrunchPR{URL: "https://github.com/o/r/pull/" + strconv.Itoa(number), Number: number, Repo: "o/r",
			Head: head, Base: "main", Remote: "origin", PushedAt: &pushed, Opened: true, Green: green, GreenSince: &pushed})
	})
}

// look is a drive's merge step, a minute after the last one.
func (h *mergeHost) look() model.CrunchRun {
	h.t.Helper()
	h.later(time.Minute + time.Second)
	run, err := h.gateway.mergeCrunch(context.Background(), *h.record())
	if err != nil {
		h.t.Fatal(err)
	}
	return run
}

func (h *mergeHost) stage(uid string) model.CrunchStage { return h.record().Issue(uid).Stage }

func TestCrunchMergesOnePullRequestAtATimeAndMendsWhatTheMergePutBehind(t *testing.T) {
	h := newMergeHost(t)
	first, second := h.issue("First", 1), h.issue("Second", 1)
	h.open(first)
	two := h.open(second)
	h.gh.merged = func() { two.Behind = 1 }

	h.look()
	if !slices.Equal(h.gh.merges, []int{1}) || h.stage(first) != model.CrunchClosed || h.stage(second) != model.CrunchMerging {
		t.Fatalf("merges %v, %s %s", h.gh.merges, h.stage(first), h.stage(second))
	}
	state := h.state(first)
	if state.Status != "closed" || state.ClosedReason != "done" ||
		!slices.ContainsFunc(state.Evidence, func(e model.CloseEvidence) bool { return e.Kind == model.EvidencePR }) {
		t.Fatalf("closed as %+v", state)
	}
	// The base moved between the two merges.
	h.look()
	if len(h.gh.merges) != 1 || !h.record().Issue(second).PR.Behind {
		t.Fatalf("merges %v, %+v", h.gh.merges, h.record().Issue(second).PR)
	}
	two.Head, two.Behind = strings.Repeat("a", 40), 0
	h.push(second, 2, two.Head)
	h.look()
	if !slices.Equal(h.gh.merges, []int{1, 2}) || h.stage(second) != model.CrunchClosed {
		t.Fatalf("merges %v, %s", h.gh.merges, h.stage(second))
	}
}

func TestCrunchGivesAFailingCheckOneFixRoundThenHandsOver(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Red", 1)
	pr := h.open(uid)
	pr.Review = "REVIEW_REQUIRED"
	h.look() // green, but waiting for an approval

	// The check that was green turns red.
	pr.Review, pr.Checks = "", []string{"FAILURE"}
	h.look()
	h.look()
	entry := h.record().Issue(uid)
	if len(h.gh.merges) != 0 || entry.PR.FixRounds != 1 || !slices.Equal(entry.PR.Failing, []string{"test0"}) {
		t.Fatalf("merges %v, %+v", h.gh.merges, entry.PR)
	}

	pr.Head = strings.Repeat("b", 40)
	h.push(uid, 1, pr.Head)
	h.look()
	if h.stage(uid) != model.CrunchParked {
		t.Fatalf("stage %s", h.stage(uid))
	}
	state := h.state(uid)
	if state.Status != "open" || state.Owner != "" || !slices.Contains(state.Labels, needsReviewLabel) {
		t.Fatalf("handed over as %+v", state)
	}
}

func TestCrunchDoesNotMergeAHeadPushedAfterTheRead(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Raced", 1)
	h.open(uid)
	h.gh.before = func(pr *fakeGHPR) { pr.Head = strings.Repeat("c", 40) }

	h.look()
	if len(h.gh.merges) != 0 || h.stage(uid) != model.CrunchMerging {
		t.Fatalf("merges %v, %s", h.gh.merges, h.stage(uid))
	}
	h.gh.before = nil
	h.look()
	if len(h.gh.merges) != 0 || !h.record().Issue(uid).PR.Moved {
		t.Fatalf("merges %v, %+v", h.gh.merges, h.record().Issue(uid).PR)
	}
}

func TestCrunchParksWhatItMustNotOrCannotMerge(t *testing.T) {
	for _, row := range []struct {
		name string
		edit func(*mergeHost, *fakeGHPR)
		note string
	}{
		{"refused merge", func(h *mergeHost, _ *fakeGHPR) { h.gh.refuse = "base branch policy prohibits the merge" }, "policy prohibits"},
		{"sensitive file", func(_ *mergeHost, pr *fakeGHPR) { pr.Files = []string{".github/workflows/ci.yml"} }, "workflows/ci.yml"},
		{"renamed away from a sensitive place", func(_ *mergeHost, pr *fakeGHPR) {
			pr.Files, pr.Previous = []string{"docs/old.md"}, []string{".husky/pre-push"}
		}, ".husky/pre-push"},
		{"incomplete file list", func(_ *mergeHost, pr *fakeGHPR) { pr.Short = true }, "could not be read in full"},
	} {
		t.Run(row.name, func(t *testing.T) {
			h := newMergeHost(t)
			uid := h.issue("Kept", 1)
			row.edit(h, h.open(uid))
			for range crunchRefusals {
				h.look()
			}
			entry := h.record().Issue(uid)
			if len(h.gh.merges) != 0 || entry.Stage != model.CrunchParked || !strings.Contains(entry.PR.Note, row.note) {
				t.Fatalf("merges %v, %s %q", h.gh.merges, entry.Stage, entry.PR.Note)
			}
			if state := h.state(uid); state.Status != "open" || state.Owner != "" {
				t.Fatalf("parked as %+v", state)
			}
		})
	}
}

func TestCrunchNoticesAPullRequestMergedOrClosedByHand(t *testing.T) {
	h := newMergeHost(t)
	merged, parked, closed := h.issue("Merged", 1), h.issue("Parked", 1), h.issue("Closed", 1)
	one, two, three := h.open(merged), h.open(parked), h.open(closed)
	two.Files = []string{"CODEOWNERS"}
	one.Checks, three.Checks = []string{""}, []string{""}
	h.look()
	if h.stage(parked) != model.CrunchParked {
		t.Fatalf("stage %s", h.stage(parked))
	}

	one.State, two.State, three.State = "MERGED", "MERGED", "CLOSED"
	h.look()
	for _, uid := range []string{merged, parked} {
		if h.stage(uid) != model.CrunchClosed || h.state(uid).Status != "closed" {
			t.Errorf("%s: %s %+v", uid, h.stage(uid), h.state(uid))
		}
	}
	entry := h.record().Issue(closed)
	if entry.Stage != model.CrunchHanded || entry.Reason != "its pull request was closed" || h.state(closed).Status != "open" {
		t.Errorf("closed by hand: %s %q", entry.Stage, entry.Reason)
	}
	if len(h.gh.merges) != 0 {
		t.Errorf("merges %v", h.gh.merges)
	}
}

func TestTwoDrivesAtOnceMergeOnce(t *testing.T) {
	h := newMergeHost(t)
	h.open(h.issue("First", 1))
	h.open(h.issue("Second", 1))
	other := h.another()
	other.gh = h.gh.run
	run := *h.record()
	h.later(time.Minute + time.Second)
	var wg sync.WaitGroup
	for _, g := range []*Gateway{h.gateway, other} {
		wg.Go(func() {
			if _, err := g.mergeCrunch(context.Background(), run); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	seen := map[int]bool{}
	for _, n := range h.gh.merges {
		if seen[n] {
			t.Fatalf("merged twice: %v", h.gh.merges)
		}
		seen[n] = true
	}
}

func TestCrunchPausesOnlyAfterGitHubFailedForTenMinutes(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Offline", 1)
	h.open(uid)
	h.gh.down = true
	for range 10 {
		if run := h.look(); run.State != model.CrunchRunning {
			t.Fatalf("paused early: %+v", run.GitHubDown)
		}
	}
	h.look()
	run := *h.record()
	if run.State != model.CrunchPaused || run.Pause != model.CrunchPauseGitHub || run.Issue(uid).Stage != model.CrunchMerging {
		t.Fatalf("%s %s %s", run.State, run.Pause, run.Issue(uid).Stage)
	}

	// Nothing is merged while paused; a resume starts the count afresh.
	h.gh.down = false
	h.look()
	if len(h.gh.merges) != 0 {
		t.Fatalf("merged while paused: %v", h.gh.merges)
	}
	h.edit(func(r *model.CrunchRun) error { return r.Resume() })
	h.look()
	if len(h.gh.merges) != 1 {
		t.Fatalf("merges %v", h.gh.merges)
	}
}

func TestStoppingACrunchRunParksItsOpenPullRequests(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Open", 1)
	h.open(uid)
	runUID := h.record().IssueUID
	h.edit(func(r *model.CrunchRun) error { return r.Stop() })
	summary, ended, err := h.gateway.endCrunch(context.Background(), runUID, crunchEnd{})
	if err != nil || !ended {
		t.Fatalf("ended %v, %v", ended, err)
	}
	if len(h.gh.merges) != 0 || !strings.Contains(summary, "Pull requests for you to merge") ||
		!strings.Contains(summary, "https://github.com/o/r/pull/1") {
		t.Fatalf("merges %v, summary %q", h.gh.merges, summary)
	}
	if state := h.state(uid); state.Status != "open" || state.Owner != "" {
		t.Fatalf("parked as %+v", state)
	}
}

func TestCrunchFetchesTheNewBaseBeforeDependentsMayStart(t *testing.T) {
	h := newMergeHost(t)
	blocker, dependent := h.issue("Blocker", 1), h.issue("Dependent", 1)
	actor := "tester"
	h.kataCall(func(ctx context.Context, c *Client) error {
		_, err := c.CreateLinkWithResponse(ctx, &gen.CreateLinkRequestOptions{
			PathParams: &gen.CreateLinkPath{ProjectID: h.project.ID, Ref: blocker},
			Body:       &gen.CreateLinkBody{Actor: &actor, Type: gen.CreateLinkRequestBodyTypeBlocks, ToRef: dependent}})
		return err
	})
	h.open(blocker)
	run := *h.record()
	origin := gitOutput(t, run.Checkout, "remote", "get-url", "origin")
	var moved string
	h.gh.merged = func() {
		tree := gitOutput(t, origin, "rev-parse", "main^{tree}")
		moved = gitOutput(t, origin, "commit-tree", tree, "-p", "main", "-m", "squashed")
		gitOutput(t, origin, "update-ref", "refs/heads/main", moved)
	}

	run = h.look()
	if got := gitOutput(t, run.Checkout, "rev-parse", "origin/main"); got != moved {
		t.Fatalf("origin/main is %s, want %s", got, moved)
	}
	issues, err := h.gateway.crunchIssues(context.Background(), run)
	if err != nil {
		t.Fatal(err)
	}
	plan := model.PlanCrunch(run, issues)
	if !slices.ContainsFunc(plan.Prepare, func(c model.CrunchCandidate) bool { return c.UID == dependent }) {
		t.Fatalf("plan %+v", plan)
	}
}

func TestCrunchMergesOnlyWhenTwoLooksFoundTheSameChecksPassed(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Slow", 1)
	pr := h.open(uid)
	h.edit(func(r *model.CrunchRun) error {
		r.Issue(uid).PR.Green, r.Issue(uid).PR.GreenSince = nil, nil
		return nil
	})
	h.look()
	// A second check turned up after the first had passed.
	pr.Checks = []string{"SUCCESS", "SUCCESS"}
	h.look()
	pr.Running = []string{"build"}
	h.look()
	pr.Running = nil
	h.look()
	if len(h.gh.merges) != 0 {
		t.Fatalf("merged %v after one look at this set", h.gh.merges)
	}
	h.look()
	if h.stage(uid) != model.CrunchClosed {
		t.Fatalf("merges %v, %+v", h.gh.merges, h.record().Issue(uid).PR)
	}
}

func TestCrunchCountsEachReviewersLastVerdict(t *testing.T) {
	for _, row := range []struct {
		reviews []string
		merges  int
	}{
		{[]string{"ann CHANGES_REQUESTED", "ann COMMENTED"}, 0},
		{[]string{"ann CHANGES_REQUESTED", "bob APPROVED"}, 0},
		{[]string{"ann CHANGES_REQUESTED", "ann APPROVED"}, 1},
		{[]string{"ann CHANGES_REQUESTED", "ann DISMISSED"}, 1},
	} {
		h := newMergeHost(t)
		h.open(h.issue("Reviewed", 1)).Reviews = row.reviews
		h.look()
		if len(h.gh.merges) != row.merges {
			t.Errorf("%v: merges %v", row.reviews, h.gh.merges)
		}
	}
}

func TestCrunchDoesNotCountAQueuedPullRequestAsMerged(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Queued", 1)
	h.open(uid)
	h.gh.accepts = true
	h.look()
	if h.stage(uid) != model.CrunchMerging || h.state(uid).Status != "open" {
		t.Fatalf("%s %+v", h.stage(uid), h.state(uid))
	}
}

func TestCrunchParksForAMergeQueueWithoutTrying(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Queue", 1)
	h.open(uid).Queue = true
	h.look()
	if len(h.gh.merges) != 0 || h.stage(uid) != model.CrunchParked || !strings.Contains(h.record().Issue(uid).PR.Note, "merge queue") {
		t.Fatalf("merges %v, %s", h.gh.merges, h.stage(uid))
	}
}

// What changes on GitHub between the look that found a pull request ready and the merge is seen by the read after the claim.
func TestCrunchReadsAgainAfterClaimingTheMerge(t *testing.T) {
	for name, change := range map[string]func(*fakeGHPR){
		"another merge":   func(pr *fakeGHPR) { pr.Behind = 1 },
		"changes wanted":  func(pr *fakeGHPR) { pr.Reviews = []string{"ann CHANGES_REQUESTED"} },
		"made into draft": func(pr *fakeGHPR) { pr.MergeState = "DRAFT" },
	} {
		t.Run(name, func(t *testing.T) {
			h := newMergeHost(t)
			h.open(h.issue("Stale", 1))
			h.gh.compared = func(pr *fakeGHPR) { h.gh.compared = nil; change(pr) }
			h.look()
			if len(h.gh.merges) != 0 {
				t.Fatalf("merges %v", h.gh.merges)
			}
		})
	}
}

func TestCrunchHandsOverAPullRequestMergedElsewhere(t *testing.T) {
	for name, merged := range map[string]func(*fakeGHPR){
		"into another branch":    func(pr *fakeGHPR) { pr.Base = "develop" },
		"without the run's work": func(pr *fakeGHPR) { pr.Head, pr.Behind = strings.Repeat("e", 40), 1 },
	} {
		t.Run(name, func(t *testing.T) {
			h := newMergeHost(t)
			uid := h.issue("Elsewhere", 1)
			pr := h.open(uid)
			pr.State = "MERGED"
			merged(pr)
			h.look()
			if h.stage(uid) != model.CrunchHanded || h.state(uid).Status != "open" {
				t.Fatalf("%s %+v", h.stage(uid), h.state(uid))
			}
		})
	}
}

func TestCrunchWritesNothingToKataForAHeadReplacedSinceTheRead(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Replaced", 1)
	h.open(uid)
	read := *h.record().Issue(uid)
	h.push(uid, 1, strings.Repeat("f", 40))
	path, err := h.gateway.crunchRunsPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := h.gateway.parkCrunchPR(context.Background(), path, *h.record(), read, "old news", "old news"); err != nil {
		t.Fatal(err)
	}
	if state := h.state(uid); state.Owner == "" || slices.Contains(state.Labels, needsReviewLabel) {
		t.Fatalf("%+v", state)
	}
}

func TestCrunchDoesNotMergeAnIssueThePersonClosedMeanwhile(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Unwanted", 1)
	h.open(uid)
	h.gh.compared = func(*fakeGHPR) {
		h.gh.compared = nil
		h.kataCall(func(ctx context.Context, c *Client) error {
			return c.CloseCrunchIssue(ctx, uid, "tester", []model.CloseEvidence{{Kind: model.EvidenceExternal, Value: "not wanted"}})
		})
	}
	h.look()
	if len(h.gh.merges) != 0 {
		t.Fatalf("merges %v", h.gh.merges)
	}
}

func TestCrunchForgetsAFailureThatPassedWhenRunAgain(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Flaky", 1)
	pr := h.open(uid)
	pr.Checks, pr.Review = []string{"FAILURE"}, "REVIEW_REQUIRED"
	h.look()
	pr.Checks = []string{"SUCCESS"}
	h.look()
	if got := h.record().Issue(uid).PR; len(got.Failing) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestCrunchFollowsARenamedDefaultBranch(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Renamed", 1)
	pr := h.open(uid)
	origin := gitOutput(t, h.record().Checkout, "remote", "get-url", "origin")
	gitOutput(t, origin, "branch", "-m", "main", "trunk")
	pr.Base, h.gh.base = "trunk", "trunk"
	h.look()
	if h.stage(uid) != model.CrunchClosed || h.record().BaseBranch != "trunk" {
		t.Fatalf("%s %s %+v", h.stage(uid), h.record().BaseBranch, h.record().Issue(uid).PR)
	}
}

func TestCrunchMergeClaimAndLooksSurviveAClockSetBack(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Clock", 1)
	h.open(uid)
	future := h.clock().Add(24 * time.Hour)
	h.edit(func(r *model.CrunchRun) error {
		p := r.Issue(uid).PR
		p.LookedAt, p.MergingAt, p.PushedAt, p.GreenSince = &future, &future, &future, &future
		return nil
	})
	for range 5 {
		h.look()
	}
	if h.stage(uid) != model.CrunchClosed {
		t.Fatalf("%s %+v", h.stage(uid), h.record().Issue(uid).PR)
	}
}

func TestCrunchTriesARefusedMergeAgainBeforeItParks(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Refused", 1)
	h.open(uid)
	h.gh.refuse = "Repository rule violations found"
	h.look()
	h.look()
	if h.stage(uid) != model.CrunchMerging {
		t.Fatalf("given up after %d looks: %s", crunchRefusals-1, h.stage(uid))
	}
	h.gh.refuse = "GraphQL: API rate limit exceeded"
	h.look()
	h.gh.refuse = ""
	h.look()
	if h.stage(uid) != model.CrunchClosed {
		t.Fatalf("%s %+v", h.stage(uid), h.record().Issue(uid).PR)
	}
}

func TestCrunchMergesOneAtATimeWhileClaimed(t *testing.T) {
	h := newMergeHost(t)
	first, second := h.issue("First", 1), h.issue("Second", 1)
	h.open(first)
	h.open(second)
	// A merge that is still fetching the base, minutes after it was claimed.
	now, claimed := h.clock().Add(time.Minute), h.clock().Add(-5*time.Minute)
	h.edit(func(r *model.CrunchRun) error {
		r.Issue(first).PR.LookedAt, r.Issue(first).PR.MergingAt = &now, &claimed
		return nil
	})
	h.look()
	if len(h.gh.merges) != 0 {
		t.Fatalf("merged %v beside a claimed merge", h.gh.merges)
	}
}

func TestCrunchWaitsForABaseWithoutTheMergeCommit(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Lagging", 1)
	pr := h.open(uid)
	origin := gitOutput(t, h.record().Checkout, "remote", "get-url", "origin")
	tree := gitOutput(t, origin, "rev-parse", "main^{tree}")
	pr.MergeCommit = gitOutput(t, origin, "commit-tree", tree, "-p", "main", "-m", "squashed")
	h.look()
	if h.stage(uid) != model.CrunchMerging || h.state(uid).Status != "open" {
		t.Fatalf("closed before the base had the merge: %s", h.stage(uid))
	}
	gitOutput(t, origin, "update-ref", "refs/heads/main", pr.MergeCommit)
	h.look()
	if h.stage(uid) != model.CrunchClosed {
		t.Fatalf("%s", h.stage(uid))
	}
}

func TestCrunchWatchingAloneDoesNotPauseWhenGitHubIsDown(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Watched", 1)
	h.open(uid).Files = []string{"CODEOWNERS"}
	h.look()
	h.gh.down = true
	for range 15 {
		h.look()
	}
	if run := *h.record(); run.State != model.CrunchRunning || h.stage(uid) != model.CrunchParked {
		t.Fatalf("%s %s", run.State, h.stage(uid))
	}
}

func TestCrunchJudgesAPackageJSONByWhatThePullRequestChanged(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Dependency", 1)
	pr := h.open(uid)
	pr.Files, pr.Behind = []string{"package.json"}, 1
	h.gh.mergeBase = "fork"
	h.gh.contents = map[string]string{
		"fork:package.json":       `{"version":"1","dependencies":{}}`,
		pr.Head + ":package.json": `{"version":"1","dependencies":{"a":"1"}}`,
		"main:package.json":       `{"version":"2","dependencies":{}}`,
	}
	h.look()
	if entry := h.record().Issue(uid); entry.Stage != model.CrunchMerging || !entry.PR.Behind {
		t.Fatalf("%s %+v", entry.Stage, entry.PR)
	}
}

func TestCrunchHandsOverAMergedPullRequestWhoseMergeCommitNeverShows(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Lost", 1)
	h.open(uid).State = "MERGED"
	h.gh.noCommit = true
	for range 10 {
		h.look()
	}
	if h.stage(uid) != model.CrunchMerging {
		t.Fatalf("gave up early: %s", h.stage(uid))
	}
	h.look()
	if h.stage(uid) != model.CrunchHanded || h.state(uid).Status != "open" {
		t.Fatalf("%s %s", h.stage(uid), h.state(uid).Status)
	}
	if said := h.state(uid).AttentionMsg; !strings.Contains(said, "no merge commit of it was found in main") {
		t.Fatalf("said %q", said)
	}
}

func TestCrunchDoesNotSayAMergedPullRequestWasNotMergedWhenTheRunEnds(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Unfound", 1)
	h.open(uid).State = "MERGED"
	h.gh.noCommit = true
	path := h.runsFile()
	if err := h.gateway.parkCrunchPRs(context.Background(), path, *h.record()); err != nil {
		t.Fatal(err)
	}
	if note := h.record().Issue(uid).PR.Note; !strings.HasPrefix(note, "its pull request is merged") {
		t.Fatalf("note %q", note)
	}
}

func TestCrunchParksAPullRequestGraphQLWillNotShow(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Hidden", 1)
	h.open(uid)
	h.gh.viewErr = map[int]string{1: "gh pr view: GraphQL: Could not resolve to a PullRequest with the number of 1. (repository.pullRequest)"}
	for range 11 {
		h.look()
	}
	if run := *h.record(); run.State != model.CrunchRunning || h.stage(uid) != model.CrunchParked {
		t.Fatalf("%s %s", run.State, h.stage(uid))
	}
}

func TestGHNamesTheKindOfAGraphQLRefusal(t *testing.T) {
	answer := func(kind string) error {
		return ghFailed([]string{"api", "graphql"}, []byte(`{"errors":[{"type":"`+kind+`","message":"no"}]}`), "gh: no")
	}
	if !crunchDenied(answer("FORBIDDEN")) || crunchDenied(answer("RATE_LIMITED")) {
		t.Fatal("the type of the error was not read")
	}
}

func TestCrunchStartsItsTimeLimitsOverAfterASleepOrAPause(t *testing.T) {
	for name, interrupt := range map[string]func(*mergeHost){
		"sleep": func(h *mergeHost) { h.skew += time.Hour },
		"pause": func(h *mergeHost) {
			h.edit(func(r *model.CrunchRun) error { r.PauseFor(model.CrunchPauseAsked, ""); return r.Resume() })
			h.skew += 9 * time.Minute
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMergeHost(t)
			uid := h.issue("Blocked", 1)
			h.open(uid).MergeState = "BLOCKED"
			h.look()
			h.look()
			if h.record().Issue(uid).PR.BlockedSince == nil {
				t.Fatal("not seen as blocked")
			}
			h.skew += 4 * time.Minute
			h.look()
			interrupt(h)
			h.skew += 2 * time.Minute
			h.look()
			if h.stage(uid) != model.CrunchMerging {
				t.Fatalf("parked on time nobody watched: %s", h.stage(uid))
			}
		})
	}
}

func TestCrunchAsksGitHubForLessThanTheClaimOnItsEndLasts(t *testing.T) {
	h := newMergeHost(t)
	for _, title := range []string{"One", "Two"} {
		h.open(h.issue(title, 1))
	}
	var until []time.Time
	h.gateway.gh = func(ctx context.Context, dir string, args ...string) ([]byte, error) {
		if args[0] == "pr" && args[1] == "view" {
			deadline, _ := ctx.Deadline()
			until = append(until, deadline)
		}
		return h.gh.run(ctx, dir, args...)
	}
	start := time.Now()
	if _, err := h.gateway.writeCrunchEnd(context.Background(), h.runsFile(), *h.record()); err != nil {
		t.Fatal(err)
	}
	if len(until) != 2 || !until[0].Equal(until[1]) || until[0].After(start.Add(model.TeamPendingMaxAge/2+time.Second)) {
		t.Fatalf("deadlines %v, start %v", until, start)
	}
}

func TestCrunchTriesNoOtherMergeAfterARefusedReadFollowingTheCall(t *testing.T) {
	h := newMergeHost(t)
	first, second := h.issue("First", 1), h.issue("Second", 1)
	h.open(first)
	h.open(second)
	calls := 0
	h.gh.refuse = "gh pr merge: GraphQL: not allowed (mergePullRequest)"
	h.gh.before = func(*fakeGHPR) { calls, h.gh.compareErr = calls+1, "gh api: Not Found (HTTP 404)" }
	h.look()
	if calls != 1 {
		t.Fatalf("%d merge calls", calls)
	}
}

// slowGH has every call take each of skew from now on, as a slow GitHub does.
func (h *mergeHost) slowGH(each time.Duration) {
	h.gateway.gh = func(ctx context.Context, dir string, args ...string) ([]byte, error) {
		h.skew += each
		return h.gh.run(ctx, dir, args...)
	}
}

func TestCrunchSaysAndThenParksWhenReadingTakesTooLongToMerge(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Slow", 1)
	h.open(uid)
	looked := h.clock().UTC()
	h.edit(func(r *model.CrunchRun) error {
		r.Issue(uid).PR.LookedAt = &looked
		return nil
	})
	// No call is longer than `gh` may take, and together they outlast the claim's use.
	h.slowGH(50 * time.Second)
	h.look()
	if entry := h.record().Issue(uid); !strings.Contains(entry.PR.Waits, "too long to merge") {
		t.Fatalf("waits %q", entry.PR.Waits)
	}
	// Each look takes longer than two looks may be apart, and still follows the one before.
	h.look()
	h.look()
	if h.stage(uid) != model.CrunchParked || len(h.gh.merges) != 0 {
		t.Fatalf("%s, merges %v", h.stage(uid), h.gh.merges)
	}
}

func TestCrunchDoesNotCountASlowReadOfASleepingMachineOrAfterAGap(t *testing.T) {
	for name, tc := range map[string]struct {
		each, gap time.Duration
	}{
		"slept during the reads": {each: time.Hour},
		"first look after a gap": {each: 50 * time.Second, gap: time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMergeHost(t)
			uid := h.issue("Slow", 1)
			h.open(uid)
			looked := h.clock().UTC().Add(-tc.gap)
			h.edit(func(r *model.CrunchRun) error {
				r.Issue(uid).PR.LookedAt = &looked
				return nil
			})
			// Under the claim one call is enough to make the reads slow.
			h.slowGH(tc.each)
			h.look()
			if refused := h.record().Issue(uid).PR.Refused; refused != 0 || len(h.gh.merges) != 0 {
				t.Fatalf("counted %d, merges %v", refused, h.gh.merges)
			}
		})
	}
}

func TestCrunchSaysHowLongACutOffMergeHolds(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Cut off", 1)
	h.open(uid)
	now := h.clock().UTC().Truncate(time.Second).Add(-5 * time.Minute)
	h.edit(func(r *model.CrunchRun) error {
		pr := r.Issue(uid).PR
		pr.MergingAt, pr.CalledAt, pr.ClaimID = &now, &now, "dead"
		return nil
	})
	got := h.gateway.crunchLead(context.Background(), model.CrunchLeadCall{Verb: model.CrunchLeadHandOver, Ref: h.record().Issue(uid).Ref,
		Text: "Look at it.", RunUID: h.record().IssueUID, Workspace: h.workspace})
	if got.Err == nil || !strings.Contains(got.Err.Error(), "cut off is let go of within 10 minutes") {
		t.Fatalf("%q %v", got.Text, got.Err)
	}
}

func TestCrunchHoldSaysThatAMergeMayBeUnderWay(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Held", 1)
	h.open(uid)
	now := h.clock().UTC()
	var question string
	h.edit(func(r *model.CrunchRun) (err error) {
		pr := r.Issue(uid).PR
		pr.MergingAt, pr.CalledAt, pr.ClaimID = &now, &now, "out"
		question, err = r.AddQuestion(model.CrunchQuestion{Text: "Which?", Recommendation: "A", IssueUID: uid})
		return err
	})
	got := h.gateway.crunchLead(context.Background(), model.CrunchLeadCall{Verb: model.CrunchLeadHold, Ref: h.record().Issue(uid).Ref,
		Questions: []string{question}, RunUID: h.record().IssueUID, Workspace: h.workspace})
	if got.Err != nil || !strings.Contains(got.Text, "may already be under way") {
		t.Fatalf("%q %v", got.Text, got.Err)
	}
}

func TestCrunchHooksFolderReachedThroughASymlinkIsInTheCheckout(t *testing.T) {
	h := newMergeHost(t)
	checkout := h.record().Checkout
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(checkout, link); err != nil {
		t.Skip(err)
	}
	gitOutput(t, checkout, "config", "core.hooksPath", filepath.Join(link, "tools", "git"))
	got, err := crunchHooksDir(context.Background(), checkout)
	if err != nil || got != "tools/git" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestCrunchReadsAMergeAgainUntilItHasItsCommit(t *testing.T) {
	h := newMergeHost(t)
	uid := h.issue("Late commit", 1)
	pr := h.open(uid)
	pr.State, h.gh.noCommit = "MERGED", true
	run := *h.record()
	url := run.Issue(uid).PR.URL
	h.gateway.lookUpCrunchPR(context.Background(), run, url, pr.Head)
	h.gh.noCommit = false
	h.skew += 2 * crunchPRLook
	if got := h.gateway.lookUpCrunchPR(context.Background(), run, url, pr.Head); got.commit == "" {
		t.Fatalf("%+v", got)
	}
}
