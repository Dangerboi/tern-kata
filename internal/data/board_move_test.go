package data

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

var nowForBoard = time.Now()

func boardFixture(t *testing.T) (f issueFixture, workspace string) {
	t.Helper()
	f = fixtureOn(t, startKata(t, "0.25.0"))
	return f, f.repo
}

func (f issueFixture) patchMeta(t *testing.T, patch map[string]any) {
	t.Helper()
	if _, err := f.kata.target().Client.PatchIssueMetadataWithResponse(context.Background(), &g.PatchIssueMetadataRequestOptions{
		PathParams: &g.PatchIssueMetadataPath{ProjectID: f.project.ID, Ref: f.uid},
		Body:       &g.PatchIssueMetadataBody{Actor: new("tester"), Patch: patch},
	}); err != nil {
		t.Fatal(err)
	}
}

func (f issueFixture) addLabel(t *testing.T, label string) {
	t.Helper()
	if _, err := f.kata.target().Client.AddLabelWithResponse(context.Background(), &g.AddLabelRequestOptions{
		PathParams: &g.AddLabelPath{ProjectID: strconv.FormatInt(f.project.ID, 10), Ref: f.uid}, Body: &g.AddLabelBody{Actor: new("tester"), Label: label},
	}); err != nil {
		t.Fatal(err)
	}
}

// boardIssue is the Issue as the Board reads it: through a snapshot of its Project.
func (f issueFixture) boardIssue(t *testing.T) model.Issue {
	t.Helper()
	view := "project"
	loaded := as[model.SnapshotLoaded](t, run(t, f.gateway, model.ReadSnapshot{Workspace: f.repo, Request: 1, Query: model.SnapshotQuery{View: &view, ProjectUID: &f.project.UID}}))
	for _, issue := range loaded.Snapshot.Issues {
		if issue.UID == f.uid {
			return issue
		}
	}
	t.Fatalf("the snapshot lists no %s", f.uid)
	return model.Issue{}
}

func (f issueFixture) move(t *testing.T, issue model.Issue, target string) model.BoardCardMoved {
	t.Helper()
	plan, ok := model.PlanBoardMove(issue, target, nowForBoard, &model.AttentionViewer{Actor: "tester", Inbox: "tester"})
	if !ok {
		t.Fatalf("no plan for %s", target)
	}
	return as[model.BoardCardMoved](t, run(t, f.gateway, model.MoveBoardCardCmd{Workspace: f.repo, ProjectID: f.project.ID, UID: f.uid, Actor: "tester", Revision: issue.Revision, Plan: plan}))
}

func TestAStuckCardMovedToInProgressClearsItsSignalsDropsReviewAndIsClaimed(t *testing.T) {
	f, _ := boardFixture(t)
	f.patchMeta(t, map[string]any{"work.attention": "stuck", "work.attention_msg": "CI is red", "keep": "me"})
	f.addLabel(t, "needs-review")
	f.addLabel(t, "bug")
	issue := f.boardIssue(t)
	if column := model.ColumnFor(issue, nowForBoard, nil); column != model.ColumnAttention {
		t.Fatalf("fixture sits in %q, want attention", column)
	}
	if moved := f.move(t, issue, model.ColumnInProgress); moved.Err != nil || moved.Conflict {
		t.Fatalf("move: %+v", moved)
	}
	after := f.issue(t, f.uid)
	if after.Owner == nil || *after.Owner != "tester" {
		t.Errorf("owner %v, want the claim by tester", after.Owner)
	}
	if after.Metadata["work.attention"] != "ok" || after.Metadata["work.attention_msg"] != nil || after.Metadata["keep"] != "me" {
		t.Errorf("metadata %v, want attention ok, no message and the other keys kept", after.Metadata)
	}
	if !slices.Equal(after.Labels, []string{"bug"}) {
		t.Errorf("labels %v, want only bug", after.Labels)
	}
}

func TestADoneCardMovedToOpenIsReopened(t *testing.T) {
	f, _ := boardFixture(t)
	closed := as[model.CloseResultMsg](t, run(t, f.gateway, model.CloseIssueCmd{Workspace: f.repo, UID: f.uid, ProjectID: f.project.ID, Actor: "tester", Quick: true, Key: "k-board-reopen"}))
	if closed.Err != nil {
		t.Fatal(closed.Err)
	}
	if moved := f.move(t, f.boardIssue(t), model.ColumnOpen); moved.Err != nil || moved.Conflict {
		t.Fatalf("move: %+v", moved)
	}
	if status := f.issue(t, f.uid).Status; status != "open" {
		t.Errorf("status %q, want open", status)
	}
}

func TestAMoveOfAStaleRevisionIsAConflictAndChangesNothing(t *testing.T) {
	f, _ := boardFixture(t)
	f.patchMeta(t, map[string]any{"work.attention": "stuck"})
	stale := f.boardIssue(t)
	f.patchMeta(t, map[string]any{"another": "write"}) // moves the revision on
	moved := f.move(t, stale, model.ColumnOpen)
	if moved.Err != nil || !moved.Conflict {
		t.Fatalf("move: %+v, want a conflict", moved)
	}
	if after := f.issue(t, f.uid); after.Metadata["work.attention"] != "stuck" {
		t.Errorf("metadata %v, want the stuck signal untouched", after.Metadata)
	}
}

func TestTheStepsRunInKatasOrderEachGuardedExceptTheClaim(t *testing.T) {
	f, _ := boardFixture(t)
	f.patchMeta(t, map[string]any{"work.attention": "stuck"})
	f.addLabel(t, "needs-review")
	issue := f.boardIssue(t)
	var mu sync.Mutex
	var seen []string
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodGet {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, r.Method+" "+r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]+" "+r.Header.Get("If-Match"))
		return false
	}
	f.kata.intercept.Store(&hook)
	if moved := f.move(t, issue, model.ColumnInProgress); moved.Err != nil || moved.Conflict {
		t.Fatalf("move: %+v", moved)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 3 {
		t.Fatalf("requests %q, want a metadata patch, a label removal and a claim", seen)
	}
	rev := `"rev-`
	if !strings.HasPrefix(seen[0], "POST metadata "+rev) || !strings.HasPrefix(seen[1], "DELETE needs-review "+rev) || seen[2] != "POST claim " {
		t.Errorf("requests %q: want guarded patch, guarded removal, unguarded claim", seen)
	}
}

func TestTheBoardsSnapshotPagesDoneByTheDaemonAndCountsComments(t *testing.T) {
	f, _ := boardFixture(t)
	closedUIDs := []string{}
	for _, title := range []string{"Prune the garden hedges", "Renew the passport", "Order the concrete"} {
		uid := createIssue(t, f.gateway, f.repo, f.project, title)
		closed := as[model.CloseResultMsg](t, run(t, f.gateway, model.CloseIssueCmd{Workspace: f.repo, UID: uid, ProjectID: f.project.ID, Actor: "tester", Quick: true, Key: "k-board-page-" + uid}))
		if closed.Err != nil {
			t.Fatal(closed.Err)
		}
		closedUIDs = append(closedUIDs, uid)
	}
	as[model.DraftSaved](t, run(t, f.gateway, model.SaveDraft{Workspace: f.repo, UID: f.uid, ProjectID: f.project.ID, BaseText: "body", Text: "a comment", Comment: true, Actor: "tester"}))
	view := "project"
	read := func(limit int64) model.SnapshotLoaded {
		return as[model.SnapshotLoaded](t, run(t, f.gateway, model.ReadSnapshot{Workspace: f.repo, Request: 1, Query: model.SnapshotQuery{View: &view, ProjectUID: &f.project.UID, ClosedLimit: limit}}))
	}
	paged := read(2)
	closedShown := 0
	for _, issue := range paged.Snapshot.Issues {
		if issue.Status == "closed" {
			closedShown++
		}
	}
	if closedShown != 2 || paged.Snapshot.ClosedTotal == nil || *paged.Snapshot.ClosedTotal != int64(len(closedUIDs)) {
		t.Fatalf("closed shown %d, total %v; want 2 of %d", closedShown, paged.Snapshot.ClosedTotal, len(closedUIDs))
	}
	if all := read(0); all.Snapshot.ClosedTotal != nil {
		t.Errorf("a read with no closed limit reports a closed total %d", *all.Snapshot.ClosedTotal)
	}
	for _, issue := range paged.Snapshot.Issues {
		if issue.UID == f.uid && issue.CommentCount != 1 {
			t.Errorf("comment count %d, want 1", issue.CommentCount)
		}
	}
}

// failing answers every request whose method and path suffix match with status, before kata sees it.
func (f issueFixture) failing(method, suffix string, status int) {
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == method && strings.HasSuffix(r.URL.Path, suffix) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"status":` + strconv.Itoa(status) + `,"error":{"code":"revision_conflict","message":"stale"}}`))
			return true
		}
		return false
	}
	f.kata.intercept.Store(&hook)
}

func TestA412OnALaterStepLeavesTheEarlierOnesAppliedAndNamesThem(t *testing.T) {
	f, _ := boardFixture(t)
	f.patchMeta(t, map[string]any{"work.attention": "stuck"})
	f.addLabel(t, "needs-review")
	issue := f.boardIssue(t)
	f.failing(http.MethodDelete, "/needs-review", http.StatusPreconditionFailed)
	moved := f.move(t, issue, model.ColumnInProgress)
	if !moved.Conflict || !slices.Equal(moved.Landed, []string{"its signals cleared"}) {
		t.Fatalf("move %+v, want a conflict after the signals were cleared", moved)
	}
	if after := f.issue(t, f.uid); after.Metadata["work.attention"] != "ok" || after.Owner != nil {
		t.Errorf("metadata %v owner %v, want the first step applied and no claim", after.Metadata, after.Owner)
	}
}

func TestAFailureOnALaterStepCarriesWhatLanded(t *testing.T) {
	f, _ := boardFixture(t)
	f.patchMeta(t, map[string]any{"work.attention": "stuck"})
	issue := f.boardIssue(t)
	f.failing(http.MethodPost, "/actions/claim", http.StatusInternalServerError)
	moved := f.move(t, issue, model.ColumnInProgress)
	if moved.Err == nil || !slices.Equal(moved.Landed, []string{"its signals cleared"}) {
		t.Fatalf("move %+v, want the claim's error with the first step landed", moved)
	}
}

func TestAMiddleStepAnsweringAnotherRevisionIsAConflict(t *testing.T) {
	f, _ := boardFixture(t)
	f.patchMeta(t, map[string]any{"work.attention": "stuck"})
	f.addLabel(t, "needs-review")
	issue := f.boardIssue(t)
	hook := func(w http.ResponseWriter, r *http.Request) bool { // another client writes between the steps
		if r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/needs-review") {
			f.kata.intercept.Store(nil)
			f.patchMeta(t, map[string]any{"a": "1"})
			f.patchMeta(t, map[string]any{"b": "2"})
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	moved := f.move(t, issue, model.ColumnInProgress)
	if !moved.Conflict {
		t.Fatalf("move %+v, want a conflict (the label removal was sent the stale revision)", moved)
	}
}

func TestADoneCardMovedToOpenWhileOwnedIsReopenedThenReleasedWithGuards(t *testing.T) {
	f, _ := boardFixture(t)
	if _, err := f.kata.target().Client.AssignIssueWithResponse(context.Background(), &g.AssignIssueRequestOptions{
		PathParams: &g.AssignIssuePath{ProjectID: f.project.ID, Ref: f.uid}, Body: &g.AssignIssueBody{Actor: new("tester"), Owner: "dana"},
	}); err != nil {
		t.Fatal(err)
	}
	closed := as[model.CloseResultMsg](t, run(t, f.gateway, model.CloseIssueCmd{Workspace: f.repo, UID: f.uid, ProjectID: f.project.ID, Actor: "tester", Quick: true, Key: "k-board-release"}))
	if closed.Err != nil {
		t.Fatal(closed.Err)
	}
	var mu sync.Mutex
	var seen []string
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet {
			mu.Lock()
			seen = append(seen, r.Method+" "+r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]+" "+r.Header.Get("If-Match"))
			mu.Unlock()
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	if moved := f.move(t, f.boardIssue(t), model.ColumnOpen); moved.Err != nil || moved.Conflict {
		t.Fatalf("move %+v", moved)
	}
	after := f.issue(t, f.uid)
	mu.Lock()
	defer mu.Unlock()
	if after.Status != "open" || after.Owner != nil || len(seen) != 2 || !strings.HasPrefix(seen[0], "POST reopen \"rev-") || !strings.HasPrefix(seen[1], "POST unassign \"rev-") {
		t.Errorf("status %q owner %v requests %q, want a guarded reopen then a guarded unassign", after.Status, after.Owner, seen)
	}
}

func TestAMarkHandledThatFailsAfterAStepLandedAnswersWithoutAnError(t *testing.T) {
	f, _ := boardFixture(t)
	f.patchMeta(t, map[string]any{"work.attention": "stuck"})
	f.addLabel(t, "needs-review")
	issue := f.boardIssue(t)
	plan := model.ClearSignals(issue, model.ColumnOpen, nil)
	f.failing(http.MethodDelete, "/needs-review", http.StatusInternalServerError)
	got := as[model.AttentionCleared](t, run(t, f.gateway, model.ClearAttention{Workspace: f.repo, ProjectID: f.project.ID, UID: f.uid, Revision: issue.Revision, Plan: plan, Actor: "tester"}))
	if got.Err == nil || !got.Changed {
		t.Errorf("answer %+v, want the failure inside the answer, not an error that lets the gateway replay the plan", got)
	}
}
