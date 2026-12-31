package data

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
)

const crunchCommit = "0123456789abcdef0123456789abcdef01234567"

type crunchFixture struct {
	issueFixture
	t      *testing.T
	ctx    context.Context
	client *Client
}

func newCrunchFixture(t *testing.T) crunchFixture {
	t.Helper()
	return crunchOn(t, newIssueFixture(t))
}

func crunchOn(t *testing.T, f issueFixture) crunchFixture {
	t.Helper()
	ctx := context.Background()
	client, err := connect(ctx, f.kata.target())
	if err != nil {
		t.Fatal(err)
	}
	return crunchFixture{issueFixture: f, t: t, ctx: ctx, client: client}
}

// add creates an Issue with labels.
func (f crunchFixture) add(title string, labels ...string) string {
	f.t.Helper()
	// Forced: kata would refuse titles as alike as some of these.
	created, err := f.client.CreateIssue(f.ctx, model.CreateIssueCmd{Actor: "tester", ProjectID: f.project.ID, Title: title, Body: "body", Force: true})
	f.must(err)
	uid := created.UID
	if len(labels) > 0 {
		if _, _, err := f.client.updateLabels(f.ctx, f.project.ID, uid, "tester", labels, nil); err != nil {
			f.t.Fatal(err)
		}
	}
	return uid
}

func (f crunchFixture) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f crunchFixture) link(projectID int64, from string, kind g.CreateLinkRequestBodyType, to string) {
	f.t.Helper()
	actor := "tester"
	_, err := f.client.CreateLinkWithResponse(f.ctx, &g.CreateLinkRequestOptions{
		PathParams: &g.CreateLinkPath{ProjectID: projectID, Ref: from}, Body: &g.CreateLinkBody{Actor: &actor, Type: kind, ToRef: to}})
	f.must(err)
}

// comment writes a comment as `kata comment` does: as actor, with name as the comment's own teammate ("" for none), and as a
// reply of kind to replyTo when given.
func (f crunchFixture) comment(uid, actor, name, body string, kind g.CommentRequestBodyKind, replyTo string) string {
	f.t.Helper()
	request := &g.CreateCommentBody{Actor: &actor, Body: body}
	if name != "" {
		request.Teammate = &name
	}
	if replyTo != "" {
		request.Kind, request.ReplyTo = &kind, &replyTo
	}
	r, err := f.client.CreateCommentWithResponse(f.ctx, &g.CreateCommentRequestOptions{
		PathParams: &g.CreateCommentPath{ProjectID: strconv.FormatInt(f.project.ID, 10), Ref: uid}, Body: request})
	f.must(err)
	return r.JSON200.Comment.UID
}

func (f crunchFixture) candidates(teams []model.Team) map[string]model.CrunchCandidate {
	f.t.Helper()
	list, err := f.client.CrunchCandidates(f.ctx, f.project.ID, teams)
	f.must(err)
	byUID := map[string]model.CrunchCandidate{}
	for _, c := range list {
		byUID[c.UID] = c
	}
	return byUID
}

func (f crunchFixture) state(uid string) CrunchIssueState {
	f.t.Helper()
	state, err := f.client.ReadCrunchIssue(f.ctx, uid)
	f.must(err)
	return state
}

func TestCrunchCandidatesDescribeEveryOpenIssue(t *testing.T) {
	f := newCrunchFixture(t)
	blocker := f.add("Blocker")
	blocked := f.add("Blocked one")
	f.link(f.project.ID, blocker, g.CreateLinkRequestBodyTypeBlocks, blocked)
	otherWorkspace, other := project(t, f.gateway, "other")
	foreign := createIssue(t, f.gateway, otherWorkspace, other, "Foreign blocker")
	f.link(other.ID, foreign, g.CreateLinkRequestBodyTypeBlocks, blocker)
	plan := f.add("Mirrored todo", "omp-session")
	run := f.add("An old run", "crunch-run")
	parent := f.add("Parent of a team")
	child := f.add("Child of the team")
	f.link(f.project.ID, child, g.CreateLinkRequestBodyTypeParent, parent)
	open := f.add("Parked on a PR")
	f.must(f.client.patchCrunch(f.ctx, open, "tester", map[string]any{model.WorkPRURLKey: "https://example.test/pr/1"}))
	merged := f.add("Merged PR")
	f.must(f.client.patchCrunch(f.ctx, merged, "tester", map[string]any{
		model.WorkPRURLKey: "https://example.test/pr/2", model.WorkPRStateKey: "merged"}))
	owned := f.add("Somebody's")
	if _, _, err := f.client.ClaimCrunchIssue(f.ctx, owned, "other-person"); err != nil {
		t.Fatal(err)
	}

	got := f.candidates([]model.Team{{ParentUID: parent}})
	if len(got) != 10 {
		t.Fatalf("%d candidates, want every open Issue of the Project", len(got))
	}
	if c := got[blocked]; c.Ready || !slices.Equal(c.BlockedBy, []string{blocker}) || !strings.HasPrefix(c.Ref, "demo#") {
		t.Errorf("blocked Issue %+v", c)
	}
	if c := got[blocker]; c.Ready || !slices.Equal(c.BlockedBy, []string{foreign}) {
		t.Errorf("Issue blocked from another Project %+v", c)
	}
	if !got[plan].Plan || got[plan].RunIssue || !got[run].RunIssue {
		t.Errorf("plan %+v, run %+v", got[plan], got[run])
	}
	if c := got[child]; !c.InTeam || c.ParentUID != parent || got[parent].InTeam {
		t.Errorf("team child %+v", c)
	}
	if got[open].PRURL == "" || got[merged].PRURL != "" {
		t.Errorf("open PR %q, merged PR %q", got[open].PRURL, got[merged].PRURL)
	}
	if got[owned].Owner != "other-person" {
		t.Errorf("owner %q", got[owned].Owner)
	}

	list, err := f.client.CrunchCandidates(f.ctx, f.project.ID, nil)
	f.must(err)
	if first := slices.IndexFunc(list, func(c model.CrunchCandidate) bool { return !c.Ready }); first < 0 ||
		slices.ContainsFunc(list[first:], func(c model.CrunchCandidate) bool { return c.Ready }) {
		t.Errorf("ready Issues do not come before the others: %+v", list)
	}
}

func TestCrunchCandidatesReadFinishedWorkAndRepliesToIt(t *testing.T) {
	f := newCrunchFixture(t)
	mark := CrunchMark{Commit: crunchCommit, Branch: "b", Checkout: f.repo, At: time.Now().Add(-time.Minute)}
	quiet, asked := f.add("Finished and quiet"), f.add("Finished and answered")
	f.must(f.client.MarkCrunchFinished(f.ctx, quiet, "tester", mark))
	f.must(f.client.MarkCrunchFinished(f.ctx, asked, "tester", mark))
	f.comment(quiet, "tester", "worker-1", "an agent's report", "", "")
	if _, err := f.client.CommentCrunch(f.ctx, "run", quiet, "tester", "the run's own note"); err != nil {
		t.Fatal(err)
	}
	f.comment(asked, "tester", "", "please change the colour", "", "")

	got := f.candidates(nil)
	if c := got[quiet]; !c.Finished || c.ChangesAsked || c.Merged {
		t.Errorf("quiet %+v", c)
	}
	if c := got[asked]; !c.Finished || !c.ChangesAsked {
		t.Errorf("answered %+v", c)
	}

	f.must(f.client.ClearCrunchFinished(f.ctx, quiet, "tester"))
	if f.candidates(nil)[quiet].Finished || f.state(quiet).Mark != nil {
		t.Error("the mark is still there")
	}
}

func TestCrunchCandidatesLeaveOutAnIssueClosedSinceTheList(t *testing.T) {
	f := newCrunchFixture(t)
	uid := f.add("Closing under us")
	f.must(f.client.MarkCrunchFinished(f.ctx, uid, "tester", CrunchMark{Commit: crunchCommit, At: time.Now()}))
	var fired atomic.Bool
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/issues/"+uid && fired.CompareAndSwap(false, true) {
			f.must(f.client.CloseCrunchIssue(f.ctx, uid, "tester", []model.CloseEvidence{{Kind: model.EvidenceCommit, Value: crunchCommit}}))
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	t.Cleanup(func() { f.kata.intercept.Store(nil) })

	if got := f.candidates(nil); len(got) != 1 {
		t.Errorf("candidates %+v, want only the Issue still open", got)
	}
}

func TestCrunchCandidatesFailRatherThanComeUpShort(t *testing.T) {
	for name, answer := range map[string]func(w http.ResponseWriter, r *http.Request) bool{
		"ready read fails": func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.HasSuffix(r.URL.Path, "/ready") {
				return false
			}
			w.WriteHeader(http.StatusInternalServerError)
			return true
		},
		"list cut off": func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/issues") {
				return false
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"issues":[],"truncated":true,"complete":false}`))
			return true
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCrunchFixture(t)
			f.kata.intercept.Store(&answer)
			t.Cleanup(func() { f.kata.intercept.Store(nil) })
			if list, err := f.client.CrunchCandidates(f.ctx, f.project.ID, nil); err == nil {
				t.Errorf("read %+v without an error", list)
			}
		})
	}
}

func TestCrunchCandidatesLeaveOutAnIssueWhoseCommentsKataCutOff(t *testing.T) {
	f := newCrunchFixture(t)
	other, long := f.uid, f.add("Long thread")
	f.must(f.client.MarkCrunchFinished(f.ctx, long, "tester", CrunchMark{Commit: crunchCommit, At: time.Now()}))
	// kata 0.28 cuts only a thread read, so the answer of another release is made here.
	cut := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/issues/"+long {
			return false
		}
		recorder := httptest.NewRecorder()
		f.kata.handler.ServeHTTP(recorder, r)
		var body map[string]any
		f.must(json.Unmarshal(recorder.Body.Bytes(), &body))
		body["comments_truncated"] = true
		w.Header().Set("Content-Type", "application/json")
		f.must(json.NewEncoder(w).Encode(body))
		return true
	}
	f.kata.intercept.Store(&cut)
	t.Cleanup(func() { f.kata.intercept.Store(nil) })

	list, err := f.client.CrunchCandidates(f.ctx, f.project.ID, nil)
	f.must(err)
	plan := model.PlanCrunch(model.CrunchRun{Flags: model.CrunchFlags{All: true}}, list)
	if len(plan.LeftOut) != 1 || plan.LeftOut[0].UID != long || !strings.Contains(plan.LeftOut[0].Why, "comments") {
		t.Errorf("left out %+v", plan.LeftOut)
	}
	if len(plan.Prepare) != 1 || plan.Prepare[0].UID != other {
		t.Errorf("prepare %+v, want the other Issue", plan.Prepare)
	}
	if _, err := f.client.ReadCrunchIssue(f.ctx, long); err != nil {
		t.Errorf("reading it failed: %v", err)
	}
}

func TestCrunchRunIssueIsMadeOncePerStart(t *testing.T) {
	f := newCrunchFixture(t)
	flags := model.CrunchFlags{Label: "ui", Limit: 2}
	state := t.TempDir()
	// The daemon stores the Issue, but its answer is lost.
	lost := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/issues") {
			return false
		}
		f.kata.handler.ServeHTTP(httptest.NewRecorder(), r)
		w.WriteHeader(http.StatusGatewayTimeout)
		return true
	}
	f.kata.intercept.Store(&lost)
	if _, _, err := f.client.createCrunchRunIssue(f.ctx, state, f.project.ID, "tester", flags); err == nil {
		t.Fatal("a lost answer read as a success")
	}
	f.kata.intercept.Store(nil)

	uid, ref, err := f.client.createCrunchRunIssue(f.ctx, state, f.project.ID, "tester", flags)
	f.must(err)
	if open := len(f.candidates(nil)); open != 2 || !strings.HasPrefix(ref, "demo#") {
		t.Fatalf("the repeated start gave %s and left %d open Issues, want the first one's Issue", ref, open)
	}
	issue := f.issue(t, uid)
	if !slices.Contains(issue.Labels, "crunch-run") || issue.Metadata["tern-kata.crunch.run"] == nil || !strings.Contains(issue.Body, `"ui"`) {
		t.Errorf("run Issue %+v", issue)
	}

	// Another start is another Issue, also while an older one is open.
	next, _, err := f.client.createCrunchRunIssue(f.ctx, state, f.project.ID, "tester", flags)
	f.must(err)
	if next == uid {
		t.Error("a new start got an earlier run's Issue")
	}
}

func TestClaimCrunchIssueTakesOnlyAnUnownedIssue(t *testing.T) {
	f := newCrunchFixture(t)
	claimed, owner, err := f.client.ClaimCrunchIssue(f.ctx, f.uid, "first")
	f.must(err)
	if !claimed || owner != "first" || f.issue(t, f.uid).AssignmentExpiresOn != nil {
		t.Fatalf("claimed %v by %q", claimed, owner)
	}
	for _, actor := range []string{"first", "second"} {
		claimed, owner, err = f.client.ClaimCrunchIssue(f.ctx, f.uid, actor)
		f.must(err)
		if claimed || owner != "first" {
			t.Errorf("claim by %s: claimed %v, owner %q", actor, claimed, owner)
		}
	}

	f.must(f.client.ReleaseCrunchIssue(f.ctx, f.uid, "second"))
	if got := f.state(f.uid).Owner; got != "first" {
		t.Errorf("owner %q after another actor's release", got)
	}
	f.must(f.client.ReleaseCrunchIssue(f.ctx, f.uid, "first"))
	if got := f.state(f.uid).Owner; got != "" {
		t.Errorf("owner %q after the release", got)
	}

	f.must(f.client.CloseCrunchIssue(f.ctx, f.uid, "first", []model.CloseEvidence{{Kind: model.EvidenceCommit, Value: crunchCommit}}))
	if claimed, _, err := f.client.ClaimCrunchIssue(f.ctx, f.uid, "first"); claimed || err == nil {
		t.Errorf("claimed a closed Issue: %v, %v", claimed, err)
	}
}

func TestClaimCrunchIssueInIdentityModeNamesTheDaemonsActor(t *testing.T) {
	f := crunchOn(t, fixtureOn(t, startKataAsHost(t, "0.25.0")))
	claimed, owner, err := f.client.ClaimCrunchIssue(f.ctx, f.uid, "somebody-else")
	f.must(err)
	if !claimed || owner != "host-user" {
		t.Fatalf("claimed %v by %q, want the account's name", claimed, owner)
	}
	claimed, owner, err = f.client.ClaimCrunchIssue(f.ctx, f.uid, "host-user")
	f.must(err)
	if claimed || owner != "host-user" {
		t.Errorf("second claim %v by %q", claimed, owner)
	}
}

func TestCrunchCloseAndReopen(t *testing.T) {
	f := newCrunchFixture(t)
	evidence := []model.CloseEvidence{{Kind: model.EvidenceCommit, Value: crunchCommit}, {Kind: model.EvidenceTest, Value: "go test ./..."}}
	f.must(f.client.CloseCrunchIssue(f.ctx, f.uid, "tester", evidence))
	f.must(f.client.CloseCrunchIssue(f.ctx, f.uid, "tester", evidence))
	state := f.state(f.uid)
	if state.Status != "closed" || state.ClosedReason != "done" || !slices.Equal(state.Evidence, evidence) {
		t.Fatalf("state %+v", state)
	}
	f.reopen(f.uid)
	if got := f.state(f.uid).Status; got != "open" {
		t.Fatalf("status %q after the reopen", got)
	}
	f.must(f.client.CloseCrunchIssue(f.ctx, f.uid, "tester", evidence))
	if got := f.state(f.uid).Status; got != "closed" {
		t.Errorf("status %q after the second close", got)
	}
}

func (f crunchFixture) reopen(uid string) {
	f.t.Helper()
	shown, err := f.client.crunchShow(f.ctx, uid)
	f.must(err)
	f.must(f.client.ReopenCrunchIssue(f.ctx, shown, "tester"))
}

func TestCrunchVerifyNeedsAConfirmedClaim(t *testing.T) {
	f := newCrunchFixture(t)
	required := true
	f.must(f.client.SetCrunchVerify(f.ctx, f.uid, "tester", &required))
	if got := f.state(f.uid).VerifyRequired; got == nil || !*got {
		t.Fatalf("verify.required %v", got)
	}
	commit := model.CloseEvidence{Kind: model.EvidenceCommit, Value: crunchCommit}
	if err := f.client.CloseCrunchIssue(f.ctx, f.uid, "tester", []model.CloseEvidence{commit}); err == nil {
		t.Fatal("closed without a confirmation")
	}

	claim := f.comment(f.uid, "tester", "worker-1", "Done: the screenshot is taken and the tests of it pass.", "", "")
	if got := f.state(f.uid).Claim; got != nil {
		t.Errorf("an unanswered comment read as a claim: %+v", got)
	}
	f.comment(f.uid, "tester", "lead-1", "Checked the commit and ran the tests myself; both are fine.", g.Confirm, claim)
	got := f.state(f.uid).Claim
	if got == nil || got.Teammate != "worker-1" || got.Confirmation == nil ||
		*got.Confirmation != (CrunchConfirmation{Actor: "tester", Teammate: "lead-1"}) {
		t.Fatalf("claim %+v", got)
	}
	f.must(f.client.CloseCrunchIssue(f.ctx, f.uid, "tester", []model.CloseEvidence{{Kind: EvidenceConfirmedClaim, Value: got.Comment}, commit}))

	f.reopen(f.uid)
	f.comment(f.uid, "tester", "lead-1", "On a second look the tests do not cover the change at all.", g.Refute, claim)
	if got := f.state(f.uid).Claim; got == nil || got.Confirmation != nil {
		t.Errorf("a refuted claim still reads as confirmed: %+v", got)
	}

	f.must(f.client.SetCrunchVerify(f.ctx, f.uid, "tester", nil))
	if got := f.state(f.uid).VerifyRequired; got != nil {
		t.Errorf("verify.required %v after it was removed", *got)
	}
}

func TestHandOverCrunchIssueSignalsThePersonAndReleases(t *testing.T) {
	f := newCrunchFixture(t)
	if _, _, err := f.client.ClaimCrunchIssue(f.ctx, f.uid, "tester"); err != nil {
		t.Fatal(err)
	}
	f.must(f.client.HandOverCrunchIssue(f.ctx, f.uid, "tester", "commits are on branch b"))
	state := f.state(f.uid)
	if state.Owner != "" || !slices.Contains(state.Labels, "needs-review") || state.Attention != "needs-human" ||
		state.AttentionMsg != "commits are on branch b" || state.Status != "open" {
		t.Errorf("state %+v", state)
	}
}

func TestRelateAndCommentCrunch(t *testing.T) {
	f := newCrunchFixture(t)
	run := f.add("The run")
	f.must(f.client.RelateCrunchIssue(f.ctx, run, f.uid, "tester"))
	uid, err := f.client.CommentCrunch(f.ctx, "run", f.uid, "tester", "a design")
	f.must(err)
	shown, err := f.client.crunchShow(f.ctx, f.uid)
	f.must(err)
	if len(shown.Links) != 1 || shown.Links[0].Type != "related" {
		t.Errorf("links %+v", shown.Links)
	}
	if len(shown.Comments) != 1 || shown.Comments[0].UID != uid || commentTeammate(shown.Comments[0]) != "crunch" {
		t.Errorf("comments %+v", shown.Comments)
	}
}
