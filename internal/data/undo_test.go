package data

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

type undoFixture struct {
	t         *testing.T
	kata      *kataServer
	gateway   *Gateway
	workspace string
	project   model.Project
	next      uint64
}

func newUndoFixture(t *testing.T) *undoFixture {
	return newUndoFixtureAt(t, "0.21.0")
}

func newUndoFixtureAt(t *testing.T, version string) *undoFixture {
	kata := startKata(t, version)
	gateway := newGateway(t, newLocator(kata.target()))
	workspace, demo := project(t, gateway, "demo")
	return &undoFixture{t: t, kata: kata, gateway: gateway, workspace: workspace, project: demo}
}

func (f *undoFixture) issue(title string) string {
	return createIssue(f.t, f.gateway, f.workspace, f.project, title)
}

func (f *undoFixture) detail(uid string) model.IssueDetailData {
	f.t.Helper()
	return *as[model.DetailLoaded](f.t, run(f.t, f.gateway, model.LoadDetail{Workspace: f.workspace, UID: uid})).Selected
}

func (f *undoFixture) field(uid string, action model.Action, value string) model.WriteRecord {
	f.t.Helper()
	written := as[model.FieldWritten](f.t, run(f.t, f.gateway, model.WriteField{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Action: action, Value: value}))
	if written.Err != nil {
		f.t.Fatalf("%s %q: %v", action, value, written.Err)
	}
	return written.Record
}

// entry is the change a write recorded, numbered as the Pane's history numbers it.
func (f *undoFixture) entry(rec model.WriteRecord) model.UndoEntry {
	f.t.Helper()
	if rec.Entry == nil {
		f.t.Fatalf("the write recorded %+v, want an undo entry", rec)
	}
	f.next++
	e := *rec.Entry
	e.ID = f.next
	return e
}

func (f *undoFixture) undo(e model.UndoEntry) model.ChangeUndone {
	f.t.Helper()
	return as[model.ChangeUndone](f.t, run(f.t, f.gateway, model.UndoChange{Workspace: f.workspace, Entry: e}))
}

// restores undoes the change and expects it to have been written.
func (f *undoFixture) restores(e model.UndoEntry) model.ChangeUndone {
	f.t.Helper()
	got := f.undo(e)
	if got.Result != model.UndoChanged || got.Err != nil {
		f.t.Fatalf("undo of %s: %+v, want it written", e.Kind, got)
	}
	return got
}

// refuses undoes the change and expects the refusal reason with nothing written: the revision stays where it was.
func (f *undoFixture) refuses(uid string, e model.UndoEntry, reason string) {
	f.t.Helper()
	before := f.detail(uid).Issue.Revision
	got := f.undo(e)
	if got.Result != model.UndoConflict || got.Conflict != reason {
		f.t.Fatalf("undo of %s: %+v, want the refusal %q", e.Kind, got, reason)
	}
	if after := f.detail(uid).Issue.Revision; after != before {
		f.t.Fatalf("the refused undo wrote: revision %d, was %d", after, before)
	}
}

// rival writes to the Issue as another account would, around the gateway.
func (f *undoFixture) rival(uid string, write func(c *Client)) {
	f.t.Helper()
	c, err := connect(context.Background(), f.kata.target())
	if err != nil {
		f.t.Fatal(err)
	}
	write(c)
}

func (f *undoFixture) rivalField(uid string, action model.Action, value string) {
	f.t.Helper()
	f.rival(uid, func(c *Client) {
		if _, err := c.writeField(context.Background(), model.WriteField{UID: uid, ProjectID: f.project.ID, Actor: "rival", Action: action, Value: value}); err != nil {
			f.t.Fatal(err)
		}
	})
}

func ptr[T any](v T) *T { return &v }

func TestUndoRestoresEachChange(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("Undo me")

	// Priority, from none and from a value.
	e := f.entry(f.field(uid, model.PriorityAction, "2"))
	f.restores(e)
	if p := f.detail(uid).Issue.Priority; p != nil {
		t.Fatalf("priority %d after undoing the first set", *p)
	}
	f.field(uid, model.PriorityAction, "1")
	e = f.entry(f.field(uid, model.PriorityAction, "3"))
	f.restores(e)
	if p := f.detail(uid).Issue.Priority; p == nil || *p != 1 {
		t.Fatalf("priority %v, want the earlier 1", p)
	}

	// Owner, from none and from another owner.
	e = f.entry(f.field(uid, model.AssignOwnerAction, "alice"))
	f.restores(e)
	if o := f.detail(uid).Issue.Owner; o != nil {
		t.Fatalf("owner %q, want it unassigned again", *o)
	}
	f.field(uid, model.AssignOwnerAction, "alice")
	e = f.entry(f.field(uid, model.AssignOwnerAction, "bob"))
	f.restores(e)
	if o := f.detail(uid).Issue.Owner; o == nil || *o != "alice" {
		t.Fatalf("owner %v, want alice", o)
	}
	e = f.entry(f.field(uid, model.ClearOwnerAction, ""))
	f.restores(e)
	if o := f.detail(uid).Issue.Owner; o == nil || *o != "alice" {
		t.Fatalf("owner %v after undoing an unassign, want alice", o)
	}

	// Labels.
	e = f.entry(f.field(uid, model.AddLabelAction, "bug"))
	f.restores(e)
	if labels := f.detail(uid).Issue.Labels; slices.Contains(labels, "bug") {
		t.Fatalf("labels %v", labels)
	}
	f.field(uid, model.AddLabelAction, "bug")
	e = f.entry(f.field(uid, model.RemoveLabelAction, "bug"))
	f.restores(e)
	if labels := f.detail(uid).Issue.Labels; !slices.Contains(labels, "bug") {
		t.Fatalf("labels %v, want bug back", labels)
	}

	// Body.
	saved := as[model.DraftSaved](t, run(t, f.gateway, model.SaveDraft{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, BaseText: "body", Text: "rewritten", Actor: "tester"}))
	e = f.entry(saved.Record)
	f.restores(e)
	if body := f.detail(uid).Issue.Body; body != "body" {
		t.Fatalf("body %q", body)
	}

	// Close and reopen.
	closed := as[model.CloseResultMsg](t, run(t, f.gateway, model.CloseIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Quick: true, Reason: model.ReasonDone, Key: "k-1"}))
	e = f.entry(closed.Record)
	f.restores(e)
	if status := f.detail(uid).Issue.Status; status != "open" {
		t.Fatalf("status %q after undoing a close", status)
	}
	as[model.CloseResultMsg](t, run(t, f.gateway, model.CloseIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Quick: true, Reason: model.ReasonDone, Key: "k-2"}))
	reopened := as[model.CloseResultMsg](t, run(t, f.gateway, model.ReopenIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester"}))
	e = f.entry(reopened.Record)
	f.restores(e)
	if issue := f.detail(uid).Issue; issue.Status != "closed" || issue.ClosedReason == nil || *issue.ClosedReason != "done" {
		t.Fatalf("issue %+v, want it closed as done again", issue)
	}
}

func TestUndoRemovesTheLinkAddedByType(t *testing.T) {
	f := newUndoFixture(t)
	first, second := f.issue("First"), f.issue("Second")
	ref := f.detail(second).Issue.ShortID
	for _, action := range []model.Action{model.AddBlockerAction, model.AddRelatedAction} {
		e := f.entry(f.field(first, action, ref))
		if e.Link == nil || e.Link.FromUID != first || e.Link.ToUID != second || e.Link.ID == 0 {
			t.Fatalf("%s recorded %+v", action, e.Link)
		}
		if links := f.detail(first).Links; len(links) != 1 {
			t.Fatalf("links %+v", links)
		}
		f.restores(e)
		if links := f.detail(first).Links; len(links) != 0 {
			t.Fatalf("%s: links %+v after the undo", action, links)
		}
		if again := f.undo(e); again.Result != model.UndoAlready {
			t.Fatalf("undoing it twice: %+v, want already restored", again)
		}
	}
}

func TestUndoPutsALaneMoveBack(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("On the Board")
	f.field(uid, model.AddLabelAction, "lane:todo")
	moved := as[model.MoveResultMsg](t, run(t, f.gateway, model.MoveIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Add: "lane:doing", Remove: []string{"lane:todo"}}))
	e := f.entry(moved.Record)
	if e.Kind != model.UndoLaneMove || !slices.Equal(e.Added, []string{"lane:doing"}) || !slices.Equal(e.Removed, []string{"lane:todo"}) {
		t.Fatalf("entry %+v", e)
	}
	f.restores(e)
	if labels := f.detail(uid).Issue.Labels; !slices.Contains(labels, "lane:todo") || slices.Contains(labels, "lane:doing") {
		t.Fatalf("labels %v, want the card back in todo", labels)
	}
}

// On a daemon that writes one label at a time a move whose remove found nothing to remove is Partial too, and an undo refuses
// it even when the card's labels have since come to read as if the move were undone.
func TestAPartialLaneMoveOnAnOlderDaemonIsRecordedAndNeverReadsAsAlreadyUndone(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("On the Board")
	f.field(uid, model.AddLabelAction, "lane:todo")
	var writes atomic.Int32
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if strings.Contains(r.URL.Path, "/labels") && r.Method != http.MethodGet && writes.Add(1) == 2 {
			f.rivalField(uid, model.RemoveLabelAction, "lane:todo")
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	moved := as[model.MoveResultMsg](t, run(t, f.gateway, model.MoveIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Add: "lane:doing", Remove: []string{"lane:todo"}}))
	f.kata.intercept.Store(nil)
	e := f.entry(moved.Record)
	if !e.Partial || !slices.Equal(e.Added, []string{"lane:doing"}) || len(e.Removed) != 0 {
		t.Fatalf("entry %+v, want a Partial move that only added lane:doing", e)
	}
	f.rivalField(uid, model.RemoveLabelAction, "lane:doing")
	f.refuses(uid, e, "issue changed since the Lane move")
}

// On a daemon that writes one label at a time, a move whose add landed and whose remove then failed is the move's own failure,
// not a label someone else had already changed: it is not Partial, and an undo takes the added label back.
func TestAnOlderDaemonMoveWhoseRemoveFailedIsNotPartialAndUndoRemovesTheAddedLabel(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("On the Board")
	f.field(uid, model.AddLabelAction, "lane:todo")
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodDelete || !strings.Contains(r.URL.Path, "/labels/") {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"status":422,"error":{"code":"x","message":"no"}}`))
		return true
	}
	f.kata.intercept.Store(&hook)
	moved := as[model.MoveResultMsg](t, run(t, f.gateway, model.MoveIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Add: "lane:doing", Remove: []string{"lane:todo"}}))
	f.kata.intercept.Store(nil)
	if moved.Err == nil {
		t.Fatal("move succeeded, want the remove to fail")
	}
	e := f.entry(moved.Record)
	if e.Partial || !slices.Equal(e.Added, []string{"lane:doing"}) || len(e.Removed) != 0 {
		t.Fatalf("entry %+v, want a non-Partial move that only added lane:doing", e)
	}
	f.restores(e)
	if labels := f.detail(uid).Issue.Labels; !slices.Equal(labels, []string{"lane:todo"}) {
		t.Fatalf("labels %v, want the added label taken back", labels)
	}
}

// labelWrites counts the one-request label changes the daemon receives and the per-label writes it receives, from now on.
func (f *undoFixture) labelWrites() (patches, singles *atomic.Int32) {
	patches, singles = new(atomic.Int32), new(atomic.Int32)
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/labels"):
			patches.Add(1)
		case strings.Contains(r.URL.Path, "/labels") && r.Method != http.MethodGet:
			singles.Add(1)
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	return
}

func TestALaneMoveOnANewDaemonIsOneRequestAndUndoIsOne(t *testing.T) {
	f := newUndoFixtureAt(t, "0.24.0")
	uid := f.issue("On the Board")
	f.field(uid, model.AddLabelAction, "lane:todo")
	f.field(uid, model.AddLabelAction, "keep")
	patches, singles := f.labelWrites()
	moved := as[model.MoveResultMsg](t, run(t, f.gateway, model.MoveIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Add: "lane:doing", Remove: []string{"lane:todo"}}))
	if moved.Err != nil || patches.Load() != 1 || singles.Load() != 0 {
		t.Fatalf("move err %v with %d label patches and %d single writes, want one patch", moved.Err, patches.Load(), singles.Load())
	}
	e := f.entry(moved.Record)
	if e.Kind != model.UndoLaneMove || !slices.Equal(e.Added, []string{"lane:doing"}) || !slices.Equal(e.Removed, []string{"lane:todo"}) || !slices.Equal(e.Labels, []string{"keep", "lane:doing"}) {
		t.Fatalf("entry %+v", e)
	}
	f.restores(e)
	if patches.Load() != 2 || singles.Load() != 0 {
		t.Errorf("%d label patches and %d single writes after undo, want two patches", patches.Load(), singles.Load())
	}
	if labels := f.detail(uid).Issue.Labels; !slices.Equal(labels, []string{"keep", "lane:todo"}) {
		t.Fatalf("labels %v, want the card back in todo", labels)
	}
}

func TestUndoOfALaneMoveThatFoundPartOfItAlreadyMadeIsAConflict(t *testing.T) {
	f := newUndoFixtureAt(t, "0.24.0")
	uid := f.issue("On the Board")
	f.field(uid, model.AddLabelAction, "lane:todo")
	// Another actor puts the card in the target Lane after the move read the Issue and before it wrote.
	var once atomic.Bool
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/labels") && once.CompareAndSwap(false, true) {
			f.rivalField(uid, model.AddLabelAction, "lane:doing")
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	moved := as[model.MoveResultMsg](t, run(t, f.gateway, model.MoveIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Add: "lane:doing", Remove: []string{"lane:todo"}}))
	f.kata.intercept.Store(nil)
	e := f.entry(moved.Record)
	if len(e.Added) != 0 || !slices.Equal(e.Removed, []string{"lane:todo"}) {
		t.Fatalf("entry added %v removed %v, want only the label this move removed", e.Added, e.Removed)
	}
	// Putting lane:todo back would leave two Lanes: the undo refuses instead of a partial inverse.
	f.refuses(uid, e, "issue changed since the Lane move")
	if labels := f.detail(uid).Issue.Labels; !slices.Equal(labels, []string{"lane:doing"}) {
		t.Fatalf("labels %v, want the rival's lane:doing left alone", labels)
	}
}

func TestUndoOfALaneMoveWhoseOldLaneAnotherActorRemovedIsAConflict(t *testing.T) {
	f := newUndoFixtureAt(t, "0.24.0")
	uid := f.issue("On the Board")
	f.field(uid, model.AddLabelAction, "lane:todo")
	// Another actor takes the card out of the Lane being left after the move read the Issue and before it wrote.
	var once atomic.Bool
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/labels") && once.CompareAndSwap(false, true) {
			f.rivalField(uid, model.RemoveLabelAction, "lane:todo")
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	moved := as[model.MoveResultMsg](t, run(t, f.gateway, model.MoveIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Add: "lane:doing", Remove: []string{"lane:todo"}}))
	f.kata.intercept.Store(nil)
	e := f.entry(moved.Record)
	if !slices.Equal(e.Added, []string{"lane:doing"}) || len(e.Removed) != 0 {
		t.Fatalf("entry added %v removed %v, want only the label this move added", e.Added, e.Removed)
	}
	f.refuses(uid, e, "issue changed since the Lane move")
	if labels := f.detail(uid).Issue.Labels; !slices.Equal(labels, []string{"lane:doing"}) {
		t.Fatalf("labels %v, want the card left in doing", labels)
	}
}

func TestALaneMoveTheDaemonRefusesLeavesTheLabelsAsTheyWere(t *testing.T) {
	f := newUndoFixtureAt(t, "0.24.0")
	uid := f.issue("On the Board")
	f.field(uid, model.AddLabelAction, "lane:todo")
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPatch || !strings.HasSuffix(r.URL.Path, "/labels") {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"status":422,"error":{"code":"validation","message":"bad label"}}`))
		return true
	}
	f.kata.intercept.Store(&hook)
	moved := as[model.MoveResultMsg](t, run(t, f.gateway, model.MoveIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Add: "lane:doing", Remove: []string{"lane:todo"}}))
	f.kata.intercept.Store(nil)
	if moved.Err == nil || moved.Record.Entry != nil {
		t.Fatalf("move %+v, want a refusal with no undo entry", moved)
	}
	if labels := f.detail(uid).Issue.Labels; !slices.Equal(labels, []string{"lane:todo"}) {
		t.Fatalf("labels %v, want exactly the labels before", labels)
	}
}

// The fixture's daemon reports 0.21.0, so the Pane writes one label at a time, but it is kata v0.25, whose label writes move the
// revision: the failed undo's first write leaves the Issue at a revision the retry cannot tell from someone else's, and it refuses.
// The retry a pre-v0.24 daemon accepts is TestARetriedLaneMoveUndoIsAcceptedFromThePartialState.
func TestUndoOfALaneMoveRefusesARetryAfterTheSecondLabelWriteFailed(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("On the Board")
	f.field(uid, model.AddLabelAction, "lane:todo")
	moved := as[model.MoveResultMsg](t, run(t, f.gateway, model.MoveIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Add: "lane:doing", Remove: []string{"lane:todo"}}))
	e := f.entry(moved.Record)

	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodDelete || !strings.Contains(r.URL.Path, "/labels/") {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"status":422,"error":{"code":"x","message":"no"}}`))
		return true
	}
	f.kata.intercept.Store(&hook)
	if got := f.undo(e); got.Result != model.UndoFailed || got.Err == nil {
		t.Fatalf("undo %+v, want the second label write to fail", got)
	}
	f.kata.intercept.Store(nil)
	if labels := f.detail(uid).Issue.Labels; !slices.Contains(labels, "lane:doing") || !slices.Contains(labels, "lane:todo") {
		t.Fatalf("labels %v, want only the first label write applied", labels)
	}
	f.refuses(uid, e, "issue changed since the Lane move")
}

// On a pre-v0.24 daemon a label write leaves the revision alone, so after an undo whose second label write failed the Issue is still
// at the move's revision with the old Lane label back and the new one still on: the retry is accepted and removes only the new one.
func TestARetriedLaneMoveUndoIsAcceptedFromThePartialState(t *testing.T) {
	for _, labels := range [][]string{{"lane:doing"}, nil} {
		e := model.UndoEntry{Kind: model.UndoLaneMove, Revision: 5, Labels: labels, Added: []string{"lane:doing"}, Removed: []string{"lane:todo"}}
		shown := &g.ShowIssueResponseBody{Issue: g.ShowIssueOut{Revision: 5, Labels: []string{"lane:doing", "lane:todo"}}}
		if restored(e, shown) {
			t.Fatalf("labels %v: restored, want the undo still to do", labels)
		}
		if reason := moved(e, shown); reason != "" {
			t.Fatalf("labels %v: refused with %q, want the retry accepted", labels, reason)
		}
		if add := labelsWhere(e.Removed, shown.Issue.Labels, false); len(add) != 0 {
			t.Fatalf("labels %v: adds %v again, want nothing added", labels, add)
		}
		if remove := labelsWhere(e.Added, shown.Issue.Labels, true); !slices.Equal(remove, []string{"lane:doing"}) {
			t.Fatalf("labels %v: removes %v, want only lane:doing", labels, remove)
		}
		shown.Issue.Revision = 6
		if moved(e, shown) == "" {
			t.Fatalf("labels %v: accepted at a later revision, want it refused", labels)
		}
	}
}

func TestUndoOfALaneMoveRefusesWhenAnotherActorMovedTheCardOn(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("On the Board")
	f.field(uid, model.AddLabelAction, "lane:todo")
	moved := as[model.MoveResultMsg](t, run(t, f.gateway, model.MoveIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Add: "lane:doing", Remove: []string{"lane:todo"}}))
	e := f.entry(moved.Record)
	f.rivalField(uid, model.RemoveLabelAction, "lane:doing")
	f.rivalField(uid, model.AddLabelAction, "lane:review")
	f.refuses(uid, e, "issue changed since the Lane move")
	if labels := f.detail(uid).Issue.Labels; slices.Contains(labels, "lane:todo") || !slices.Contains(labels, "lane:review") {
		t.Fatalf("labels %v, want the rival's Lane kept", labels)
	}
}

func TestUndoOfALaneMoveKeepsALabelAnotherActorAddedDuringTheMove(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("On the Board")
	f.field(uid, model.AddLabelAction, "lane:todo")
	var once atomic.Bool
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost || !strings.Contains(r.URL.Path, "/labels") || !once.CompareAndSwap(false, true) {
			return false
		}
		// Land the rival's label after the move's pre-read and before its first write.
		f.kata.intercept.Store(nil)
		f.rivalField(uid, model.AddLabelAction, "extra")
		return false
	}
	f.kata.intercept.Store(&hook)
	moved := as[model.MoveResultMsg](t, run(t, f.gateway, model.MoveIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Add: "lane:doing", Remove: []string{"lane:todo"}}))
	f.kata.intercept.Store(nil)
	if !once.Load() {
		t.Fatal("the rival label was never added")
	}
	e := f.entry(moved.Record)
	if !slices.Contains(e.Labels, "extra") {
		t.Fatalf("entry labels %v, want the rival's label kept", e.Labels)
	}
	f.restores(e)
	if labels := f.detail(uid).Issue.Labels; !slices.Contains(labels, "lane:todo") || slices.Contains(labels, "lane:doing") {
		t.Fatalf("labels %v, want the card back in todo", labels)
	}
}

func TestUndoOfALaneMoveRefusesWhenAnotherActorMovedTheCardOnBeforeTheAfterMoveRead(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("On the Board")
	f.field(uid, model.AddLabelAction, "lane:todo")
	var once atomic.Bool
	// Land the rival's Lane change after the last label write and before the move's own read of the Issue.
	var writes atomic.Int32
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/labels"):
			writes.Add(1)
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/labels"):
			writes.Add(1)
		case r.Method == http.MethodGet && writes.Load() >= 2 && once.CompareAndSwap(false, true):
			f.kata.intercept.Store(nil)
			f.rivalField(uid, model.RemoveLabelAction, "lane:doing")
			f.rivalField(uid, model.AddLabelAction, "lane:review")
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	moved := as[model.MoveResultMsg](t, run(t, f.gateway, model.MoveIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Add: "lane:doing", Remove: []string{"lane:todo"}}))
	f.kata.intercept.Store(nil)
	if !once.Load() {
		t.Fatal("the rival change never ran")
	}
	e := f.entry(moved.Record)
	f.refuses(uid, e, "issue changed since the Lane move")
	if labels := f.detail(uid).Issue.Labels; slices.Contains(labels, "lane:todo") || !slices.Contains(labels, "lane:review") {
		t.Fatalf("labels %v, want the rival's Lane kept", labels)
	}
}

func TestUndoOfALaneMoveWorksWhenTheAfterMoveReadFailsAfterARivalChangedAnotherLabel(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("On the Board")
	f.field(uid, model.AddLabelAction, "lane:todo")
	f.field(uid, model.AddLabelAction, "stale")
	var once, failed atomic.Bool
	var writes atomic.Int32
	var hook func(w http.ResponseWriter, r *http.Request) bool
	hook = func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/labels") && once.CompareAndSwap(false, true):
			// An unrelated label goes after the move's pre-read and before its first write.
			f.kata.intercept.Store(nil)
			f.rivalField(uid, model.RemoveLabelAction, "stale")
			f.kata.intercept.Store(&hook)
			writes.Add(1)
		case (r.Method == http.MethodPost || r.Method == http.MethodDelete) && strings.Contains(r.URL.Path, "/labels"):
			writes.Add(1)
		case r.Method == http.MethodGet && writes.Load() >= 2 && failed.CompareAndSwap(false, true):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"status":500,"error":{"code":"x","message":"no"}}`))
			return true
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	moved := as[model.MoveResultMsg](t, run(t, f.gateway, model.MoveIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Add: "lane:doing", Remove: []string{"lane:todo"}}))
	f.kata.intercept.Store(nil)
	if !once.Load() || !failed.Load() {
		t.Fatal("the rival change or the failed read never ran")
	}
	e := f.entry(moved.Record)
	if e.Labels != nil {
		t.Fatalf("entry labels %v, want none after a failed read", e.Labels)
	}
	f.restores(e)
	if labels := f.detail(uid).Issue.Labels; !slices.Contains(labels, "lane:todo") || slices.Contains(labels, "lane:doing") {
		t.Fatalf("labels %v, want the card back in todo", labels)
	}
}

func TestSameLabelSetComparesMultisets(t *testing.T) {
	if sameLabelSet([]string{"x", "x", "y"}, []string{"x", "y", "y"}) {
		t.Fatal("[x x y] equals [x y y]")
	}
	if !sameLabelSet([]string{"y", "x"}, []string{"x", "y"}) {
		t.Fatal("order must not matter")
	}
}

func TestUndoOfALaneMoveFromNoLaneRefusesWhenAnotherActorMovedTheCardOn(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("On the Board")
	moved := as[model.MoveResultMsg](t, run(t, f.gateway, model.MoveIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Add: "lane:doing"}))
	e := f.entry(moved.Record)
	f.rivalField(uid, model.RemoveLabelAction, "lane:doing")
	f.rivalField(uid, model.AddLabelAction, "lane:done")
	f.refuses(uid, e, "issue changed since the Lane move")
	if labels := f.detail(uid).Issue.Labels; !slices.Equal(labels, []string{"lane:done"}) {
		t.Fatalf("labels %v, want the rival's Lane kept", labels)
	}
}

func TestUndoOfATwoDateSaveIsOneWriteRecord(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("Calendar entry")
	set := func(changes ...model.DateChange) model.DatesResultMsg {
		return as[model.DatesResultMsg](t, run(t, f.gateway, model.SetDatesCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Changes: changes}))
	}
	scheduled := model.DateChange{Key: model.ScheduledKey, Label: "Scheduled", Value: "2026-10-12"}
	deadline := model.DateChange{Key: model.DeadlineKey, Label: "Deadline", Value: "2026-10-30"}
	e := f.entry(set(scheduled, deadline).Record)
	if len(e.Dates) != 2 {
		t.Fatalf("entry %+v, want both dates in one record", e)
	}

	patches := 0
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/metadata") {
			patches++
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	f.restores(e)
	f.kata.intercept.Store(nil)
	if patches != 1 {
		t.Fatalf("%d metadata writes, want the undo in one", patches)
	}
	if meta := f.detail(uid).Issue.Metadata; meta[model.ScheduledKey] != nil || meta[model.DeadlineKey] != nil {
		t.Fatalf("dates %v, want both cleared", meta)
	}
}

func TestUndoPutsBothDatesBack(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("Calendar entry")
	set := func(changes ...model.DateChange) model.DatesResultMsg {
		return as[model.DatesResultMsg](t, run(t, f.gateway, model.SetDatesCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Changes: changes}))
	}
	scheduled := model.DateChange{Key: model.ScheduledKey, Label: "Scheduled", Value: "2026-10-12"}
	deadline := model.DateChange{Key: model.DeadlineKey, Label: "Deadline", Value: "2026-10-30"}
	if got := set(scheduled, deadline); got.Err != nil {
		t.Fatal(got.Err)
	}
	scheduled.Was, scheduled.Value, deadline.Was, deadline.Value = "2026-10-12", "2026-10-20", "2026-10-30", ""
	changed := set(scheduled, deadline)
	e := f.entry(changed.Record)
	f.restores(e)
	meta := f.detail(uid).Issue.Metadata
	if meta[model.ScheduledKey] != "2026-10-12" || meta[model.DeadlineKey] != "2026-10-30" {
		t.Fatalf("dates %v, want the earlier two back", meta)
	}
	other := f.issue("Zebra crossing")
	first := as[model.DatesResultMsg](t, run(t, f.gateway, model.SetDatesCmd{Workspace: f.workspace, UID: other, ProjectID: f.project.ID, Actor: "tester", Changes: []model.DateChange{{Key: model.ScheduledKey, Label: "Scheduled", Value: "2026-11-01"}}}))
	f.restores(f.entry(first.Record))
	if _, still := f.detail(other).Issue.Metadata[model.ScheduledKey]; still {
		t.Fatalf("metadata %v, want the date cleared", f.detail(other).Issue.Metadata)
	}
}

func TestUndoRefusesWithoutWritingWhenTheIssueMovedOn(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("Contested")

	e := f.entry(f.field(uid, model.PriorityAction, "2"))
	f.rivalField(uid, model.PriorityAction, "4")
	f.refuses(uid, e, "issue priority changed since the action")

	e = f.entry(f.field(uid, model.AssignOwnerAction, "alice"))
	f.rivalField(uid, model.AssignOwnerAction, "carol")
	f.refuses(uid, e, "issue owner changed since the action")

	saved := as[model.DraftSaved](t, run(t, f.gateway, model.SaveDraft{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, BaseText: "body", Text: "mine", Actor: "tester"}))
	e = f.entry(saved.Record)
	f.rival(uid, func(c *Client) {
		if _, err := c.EditIssueWithResponse(context.Background(), &g.EditIssueRequestOptions{PathParams: &g.EditIssuePath{ProjectID: fmt.Sprint(f.project.ID), Ref: uid}, Body: &g.EditIssueBody{Body: ptr("theirs"), Actor: ptr("rival")}}); err != nil {
			t.Fatal(err)
		}
	})
	f.refuses(uid, e, "issue body changed since the action")

	closed := as[model.CloseResultMsg](t, run(t, f.gateway, model.CloseIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Quick: true, Reason: model.ReasonDone, Key: "k-1"}))
	e = f.entry(closed.Record)
	f.rival(uid, func(c *Client) {
		if _, err := c.reopenRaw(context.Background(), model.ReopenIssueCmd{UID: uid, ProjectID: f.project.ID, Actor: "rival"}); err != nil {
			t.Fatal(err)
		}
	})
	// Reopened elsewhere: the Issue is already as the undo would leave it.
	if got := f.undo(e); got.Result != model.UndoAlready {
		t.Fatalf("undo %+v, want already restored", got)
	}

	other := f.issue("Linked")
	link := f.entry(f.field(uid, model.AddRelatedAction, f.detail(other).Issue.ShortID))
	f.rivalField(uid, model.AssignOwnerAction, "erin")
	f.refuses(uid, link, "created link changed since the action")

	identity := f.entry(f.field(uid, model.PriorityAction, "1"))
	identity.ProjectUID = "01JOTHERPROJECT0000000000"
	f.refuses(uid, identity, "issue identity changed")
}

func (f *undoFixture) rivalBody(uid, body string) {
	f.t.Helper()
	f.rival(uid, func(c *Client) {
		if _, err := c.EditIssueWithResponse(context.Background(), &g.EditIssueRequestOptions{PathParams: &g.EditIssuePath{ProjectID: fmt.Sprint(f.project.ID), Ref: uid}, Body: &g.EditIssueBody{Body: &body, Actor: ptr("rival")}}); err != nil {
			f.t.Fatal(err)
		}
	})
}

func (f *undoFixture) bodyEdit(uid, base, text string) model.UndoEntry {
	f.t.Helper()
	saved := as[model.DraftSaved](f.t, run(f.t, f.gateway, model.SaveDraft{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, BaseText: base, Text: text, Actor: "tester"}))
	return f.entry(saved.Record)
}

func TestUndoOfABodyEditIsGuardedByTheBodyText(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("Written twice")
	base := f.detail(uid).Issue.Body

	// Another field changed meanwhile: the body is as the edit left it, so the undo goes through.
	e := f.bodyEdit(uid, base, "mine")
	f.rivalField(uid, model.AssignOwnerAction, "carol")
	f.restores(e)
	if got := f.detail(uid).Issue.Body; got != base {
		t.Fatalf("body %q, want %q back", got, base)
	}

	// The body changed meanwhile: nothing is written, and the reason says so.
	e = f.bodyEdit(uid, base, "mine again")
	f.rivalBody(uid, "theirs")
	f.refuses(uid, e, "issue body changed since the action")
	if got := f.detail(uid).Issue.Body; got != "theirs" {
		t.Fatalf("body %q, want the rival's kept", got)
	}
}

func TestUndoOfABodyEditGoesThroughWhenOnlyTheTitleChangesBetweenReadAndWrite(t *testing.T) {
	f := newUndoFixtureAt(t, "0.24.0")
	uid := f.issue("Written once")
	base := f.detail(uid).Issue.Body
	e := f.bodyEdit(uid, base, "mine")

	f.kata.rivalPatchOnce(t, func() {
		f.rival(uid, func(c *Client) {
			if _, err := c.EditIssueWithResponse(context.Background(), &g.EditIssueRequestOptions{PathParams: &g.EditIssuePath{ProjectID: fmt.Sprint(f.project.ID), Ref: uid}, Body: &g.EditIssueBody{Title: ptr("Their title"), Actor: ptr("rival")}}); err != nil {
				t.Error(err)
			}
		})
	})
	f.restores(e)
	if issue := f.detail(uid).Issue; issue.Body != base || issue.Title != "Their title" {
		t.Fatalf("body %q title %q, want the body back and the rival's title kept", issue.Body, issue.Title)
	}
}

func TestUndoOfALabelEditIsGuardedByTheLabel(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("Tagged")

	// Another field changed meanwhile: the label is as the edit left it, so the undo goes through.
	e := f.entry(f.field(uid, model.AddLabelAction, "bug"))
	f.rivalField(uid, model.AssignOwnerAction, "dave")
	f.restores(e)
	if labels := f.detail(uid).Issue.Labels; slices.Contains(labels, "bug") {
		t.Fatalf("labels %v, want bug gone", labels)
	}

	// The label was changed meanwhile, with a write that moved the revision: the Issue already holds what the undo would leave.
	e = f.entry(f.field(uid, model.AddLabelAction, "bug"))
	f.rivalField(uid, model.AssignOwnerAction, "erin")
	f.rivalField(uid, model.RemoveLabelAction, "bug")
	if got := f.undo(e); got.Result != model.UndoAlready {
		t.Fatalf("undo of the label add: %+v, want already restored", got)
	}

	f.field(uid, model.AddLabelAction, "bug")
	e = f.entry(f.field(uid, model.RemoveLabelAction, "bug"))
	f.rivalField(uid, model.AssignOwnerAction, "frank")
	f.rivalField(uid, model.AddLabelAction, "bug")
	if got := f.undo(e); got.Result != model.UndoAlready {
		t.Fatalf("undo of the label remove: %+v, want already restored", got)
	}
}

func TestUndoRefusesWhenADateChangedSinceTheAction(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("Calendar entry")
	set := func(change model.DateChange) model.DatesResultMsg {
		return as[model.DatesResultMsg](t, run(t, f.gateway, model.SetDatesCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Changes: []model.DateChange{change}}))
	}
	e := f.entry(set(model.DateChange{Key: model.ScheduledKey, Label: "Scheduled", Value: "2026-10-12"}).Record)
	f.rival(uid, func(c *Client) {
		if _, err := c.patchMetadataKey(context.Background(), f.project.ID, uid, "rival", model.ScheduledKey, "2026-10-19", ptr(`"2026-10-12"`)); err != nil {
			t.Fatal(err)
		}
	})
	f.refuses(uid, e, "issue dates changed since the action")
	if got := f.detail(uid).Issue.Metadata[model.ScheduledKey]; got != "2026-10-19" {
		t.Fatalf("scheduled %v, want the rival's date kept", got)
	}
}

func TestUndoRefusesAnotherDaemonOrAccount(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("Elsewhere")
	e := f.entry(f.field(uid, model.PriorityAction, "2"))
	rewrite := func(change func(map[string]any)) {
		hook := func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != "/api/v1/instance" {
				return false
			}
			rec := httptest.NewRecorder()
			f.kata.handler.ServeHTTP(rec, r)
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			change(body)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(body)
			return true
		}
		f.kata.intercept.Store(&hook)
	}
	rewrite(func(b map[string]any) { b["instance_uid"] = "01JOTHERINSTANCE0000000000" })
	f.refuses(uid, e, "daemon instance changed")
	rewrite(func(b map[string]any) { b["auth"] = map[string]any{"kind": "token", "actor": "somebody-else"} })
	f.refuses(uid, e, "daemon principal changed")
	f.kata.intercept.Store(nil)
	f.restores(e)
}

func TestUndoOfAReopenAsksForEvidenceWhenKataRequiresIt(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("Evidence")
	as[model.CloseResultMsg](t, run(t, f.gateway, model.CloseIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Quick: true, Reason: model.ReasonDone, Key: "k-1"}))
	e := f.entry(as[model.CloseResultMsg](t, run(t, f.gateway, model.ReopenIssueCmd{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester"})).Record)
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v1/instance" {
			return false
		}
		rec := httptest.NewRecorder()
		f.kata.handler.ServeHTTP(rec, r)
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		// The principal must stay what the change ran as, so only the evidence flag is added to it.
		auth, _ := body["auth"].(map[string]any)
		auth["close_requires_evidence"] = true
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
		return true
	}
	f.kata.intercept.Store(&hook)
	// The entry was taken before the flag, so its principal differs: take it again under the flag.
	e.Principal = ""
	account, err := connectAccount(f)
	if err != nil {
		t.Fatal(err)
	}
	e.Principal = account.principal
	if got := f.undo(e); got.Result != model.UndoNeedsEvidence || got.Err != nil {
		t.Fatalf("undo %+v, want it to ask for evidence", got)
	}
	if status := f.detail(uid).Issue.Status; status != "open" {
		t.Fatalf("status %q, want it untouched", status)
	}
	evidence := model.CloseIssueCmd{Key: "k-undo", Message: "Finished once more after the reopen, so it is done again.", Evidence: []model.CloseEvidence{{Kind: model.EvidenceCommit, Value: "0123456789abcdef"}}}
	got := as[model.ChangeUndone](t, run(t, f.gateway, model.UndoChange{Workspace: f.workspace, Entry: e, Close: &evidence}))
	if got.Result != model.UndoChanged || got.Err != nil {
		t.Fatalf("undo with evidence %+v", got)
	}
	if issue := f.detail(uid).Issue; issue.Status != "closed" || issue.ClosedReason == nil || *issue.ClosedReason != "done" {
		t.Fatalf("issue %+v", issue)
	}
}

func connectAccount(f *undoFixture) (daemonAccount, error) {
	c, err := connect(context.Background(), f.kata.target())
	if err != nil {
		return daemonAccount{}, err
	}
	return c.account(context.Background())
}

func TestAWriteRecordsAnUnknownOutcomeOnlyWhenItMayHaveLanded(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("Flaky")
	for status, unknown := range map[int]bool{http.StatusInternalServerError: true, http.StatusConflict: false, http.StatusUnprocessableEntity: false} {
		hook := func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/priority") {
				return false
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"status":0,"error":{"code":"x","message":"no"}}`))
			return true
		}
		f.kata.intercept.Store(&hook)
		written := as[model.FieldWritten](t, run(t, f.gateway, model.WriteField{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, Actor: "tester", Action: model.PriorityAction, Value: "1"}))
		if written.Err == nil || written.Record.Unknown != unknown || written.Record.Entry != nil {
			t.Errorf("status %d: %+v, want unknown=%v", status, written, unknown)
		}
	}
}

func TestBoundariesTheDaemonDecidesAreRecordedWithTheirReason(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("Recurring or leased")
	// An owner edit that involves an expiry cannot be taken back.
	f.field(uid, model.TimedAssignAction, "3600")
	rec := f.field(uid, model.AssignOwnerAction, "bob")
	if rec.Entry != nil || rec.Boundary != "owner edit involving an expiry cannot be undone" {
		t.Fatalf("record %+v", rec)
	}
	if rec := f.field(uid, model.AssignOwnerAction, "bob"); rec.Entry != nil || rec.Boundary != "" || rec.Unknown {
		t.Fatalf("a write that changed nothing recorded %+v", rec)
	}
}

// A reopen carries no idempotency key, so it is never replayed: an Issue found changed after one was changed by someone else, and
// the Pane must not call the outcome unknown. A keyed close is replayed, so the same finding there is a write that landed unseen.
func TestLandedUnansweredCoversOnlyKeyedClose(t *testing.T) {
	before := &g.ShowIssueResponseBody{Issue: g.ShowIssueOut{UID: "u", Status: "closed"}}
	res := issueWrite{Issue: &g.Issue{UID: "u", Status: "open"}}
	if landedUnanswered(model.UndoReopen, before, nil, res) {
		t.Error("a reopen that found the Issue changed was called unanswered, but it is never replayed")
	}
	before.Issue.Status, res.Issue.Status = "open", "closed"
	if !landedUnanswered(model.UndoClose, before, nil, res) {
		t.Error("a close that found the Issue changed was not called unanswered")
	}
}

func TestUndoOfABodyEditAnswersAConflictWhenTheBodyChangesBetweenReadAndWrite(t *testing.T) {
	f := newUndoFixtureAt(t, "0.24.0")
	uid := f.issue("Raced")
	base := f.detail(uid).Issue.Body
	e := f.bodyEdit(uid, base, "mine")

	f.kata.rivalPatchOnce(t, func() { f.rivalBody(uid, "theirs") })
	got := f.undo(e)
	if got.Result != model.UndoConflict || got.Conflict != "issue body changed since the action" {
		t.Fatalf("undo %+v, want the body conflict", got)
	}
	if body := f.detail(uid).Issue.Body; body != "theirs" {
		t.Fatalf("body %q, want the rival's kept", body)
	}
}

// failRereadAfterATitleEdit makes the next write to uid's content meet a title edit and the read that follows it fail.
func (f *undoFixture) failRereadAfterATitleEdit(t *testing.T, uid string) {
	t.Helper()
	f.kata.rivalPatchOnce(t, func() {
		f.rivalTitle(uid, "Their title")
		fail := func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method != http.MethodGet || !strings.Contains(r.URL.Path, "/issues/") {
				return false
			}
			http.Error(w, "down", http.StatusInternalServerError)
			return true
		}
		f.kata.intercept.Store(&fail)
	})
}

func (f *undoFixture) rivalTitle(uid, title string) {
	f.t.Helper()
	f.rival(uid, func(c *Client) {
		if _, err := c.EditIssueWithResponse(context.Background(), &g.EditIssueRequestOptions{PathParams: &g.EditIssuePath{ProjectID: fmt.Sprint(f.project.ID), Ref: uid}, Body: &g.EditIssueBody{Title: &title, Actor: ptr("rival")}}); err != nil {
			f.t.Fatal(err)
		}
	})
}

// titleEditsOnTheNextWrites makes each of the next n writes meet another title edit first, so each is refused for a moved content
// revision.
func (f *undoFixture) titleEditsOnTheNextWrites(t *testing.T, uid string, n int) {
	t.Helper()
	var inRival atomic.Bool
	var seen atomic.Int32
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPatch && !inRival.Load() && int(seen.Add(1)) <= n {
			inRival.Store(true)
			f.rivalTitle(uid, fmt.Sprintf("Their title %d", seen.Load()))
			inRival.Store(false)
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	t.Cleanup(func() { f.kata.intercept.Store(nil) })
}

func TestUndoOfABodyEditThatCannotReReadAfterARefusalFailsWithNothingWritten(t *testing.T) {
	f := newUndoFixtureAt(t, "0.24.0")
	uid := f.issue("Written once")
	e := f.bodyEdit(uid, f.detail(uid).Issue.Body, "mine")

	f.failRereadAfterATitleEdit(t, uid)
	got := f.undo(e)
	if got.Result != model.UndoFailed || got.Err == nil {
		t.Fatalf("undo %+v, want a plain failure: the refused write stored nothing, so its outcome is not unknown", got)
	}
	f.kata.intercept.Store(nil)
	if body := f.detail(uid).Issue.Body; body != "mine" {
		t.Fatalf("body %q, want the edit still in place", body)
	}
}

func TestUndoOfABodyEditSurvivesMoreThanOneTitleEditBetweenReadAndWrite(t *testing.T) {
	f := newUndoFixtureAt(t, "0.24.0")
	uid := f.issue("Written once")
	base := f.detail(uid).Issue.Body
	e := f.bodyEdit(uid, base, "mine")

	f.titleEditsOnTheNextWrites(t, uid, 2)
	f.restores(e)
	if issue := f.detail(uid).Issue; issue.Body != base || issue.Title != "Their title 2" {
		t.Fatalf("body %q title %q, want the body back and the rival's last title kept", issue.Body, issue.Title)
	}
}

func TestSavingADraftSurvivesMoreThanOneTitleEditBetweenReadAndWrite(t *testing.T) {
	f := newUndoFixtureAt(t, "0.24.0")
	uid := f.issue("Raced")
	base := f.detail(uid).Issue.Body

	f.titleEditsOnTheNextWrites(t, uid, 2)
	f.bodyEdit(uid, base, "mine")
	if issue := f.detail(uid).Issue; issue.Body != "mine" || issue.Title != "Their title 2" {
		t.Fatalf("body %q title %q, want the save written and the rival's last title kept", issue.Body, issue.Title)
	}
}

// bodyRecordedAcrossARivalWrite saves a Draft over a body that is another text when the undo history reads it and the Draft's
// own when the write is made, and returns the body the entry holds as it was before.
func bodyRecordedAcrossARivalWrite(t *testing.T, version string) string {
	t.Helper()
	f := newUndoFixtureAt(t, version)
	uid := f.issue("Raced")
	f.rivalBody(uid, "original")
	// The body is B when the undo history reads it and A again when the write is made: the entry must hold A, the text the Draft
	// started against, not B, which the user never saw.
	var inRival, patched atomic.Bool
	var reads atomic.Int32
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if inRival.Load() {
			return false
		}
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/issues/") && reads.Add(1) == 2:
			inRival.Store(true)
			f.rivalBody(uid, "in between")
			inRival.Store(false)
		case r.Method == http.MethodPatch && patched.CompareAndSwap(false, true):
			inRival.Store(true)
			f.rivalBody(uid, "original")
			inRival.Store(false)
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	t.Cleanup(func() { f.kata.intercept.Store(nil) })
	return f.bodyEdit(uid, "original", "mine").Before.Body
}

func TestSavingADraftRecordsTheBodyItWasMadeAgainst(t *testing.T) {
	if got := bodyRecordedAcrossARivalWrite(t, "0.24.0"); got != "original" {
		t.Fatalf("entry before body %q, want the text the draft started against", got)
	}
}

// Before v0.24 the save is check-then-write: a rival's text landing between the two is not one the undo may put back, so the
// entry keeps the text the write read.
func TestSavingADraftOnAnOlderDaemonRecordsTheBodyItRead(t *testing.T) {
	if got := bodyRecordedAcrossARivalWrite(t, "0.23.0"); got != "in between" {
		t.Fatalf("entry before body %q, want the text the write read", got)
	}
}

func TestSavingADraftWhileOnlyTheTitleKeepsChangingSaysSoAndNotABodyConflict(t *testing.T) {
	f := newUndoFixtureAt(t, "0.24.0")
	uid := f.issue("Raced")
	base := f.detail(uid).Issue.Body

	f.titleEditsOnTheNextWrites(t, uid, contentRetries+1)
	failed := as[model.DraftFailed](t, run(t, f.gateway, model.SaveDraft{Workspace: f.workspace, UID: uid, ProjectID: f.project.ID, BaseText: base, Text: "mine", Actor: "tester"}))
	if failed.Err == nil || !strings.Contains(failed.Err.Error(), "kept changing") {
		t.Fatalf("save %+v, want the Issue kept changing, not a body conflict", failed)
	}
	f.kata.intercept.Store(nil)
	if body := f.detail(uid).Issue.Body; body != base {
		t.Fatalf("body %q, want nothing written", body)
	}
}

func TestUndoOfABodyEditWhileOnlyTheTitleKeepsChangingSaysSoAndNotABodyConflict(t *testing.T) {
	f := newUndoFixtureAt(t, "0.24.0")
	uid := f.issue("Raced")
	e := f.bodyEdit(uid, f.detail(uid).Issue.Body, "mine")

	f.titleEditsOnTheNextWrites(t, uid, contentRetries+1)
	got := f.undo(e)
	if got.Result != model.UndoFailed || got.Err == nil || !strings.Contains(got.Err.Error(), "kept changing") {
		t.Fatalf("undo %+v, want a failure saying the Issue kept changing", got)
	}
	f.kata.intercept.Store(nil)
	if body := f.detail(uid).Issue.Body; body != "mine" {
		t.Fatalf("body %q, want the edit still in place", body)
	}
}

// follow applies what the model's history does with an entry's Peers to older entries.
func follow(instance string, peers []model.PeerRevision, older ...*model.UndoEntry) {
	h := model.UndoHistory{}
	for _, e := range older {
		h.Entries = append(h.Entries, *e)
	}
	h = h.MovedAlong(instance, peers)
	for i, e := range older {
		*e = h.Entries[i]
	}
}

func (f *undoFixture) peer(peers []model.PeerRevision, uid string) model.PeerRevision {
	f.t.Helper()
	for _, p := range peers {
		if p.UID == uid {
			return p
		}
	}
	f.t.Fatalf("peers %+v, want one for %s", peers, uid)
	return model.PeerRevision{}
}

func TestALinkTheUndoMadeLeavesTheFarEndsOlderChangeUndoable(t *testing.T) {
	for _, action := range []model.Action{model.SetParentAction, model.AddBlockerAction, model.AddRelatedAction} {
		t.Run(string(action), func(t *testing.T) {
			f := newUndoFixtureAt(t, "0.25.0")
			near, far := f.issue("Near"), f.issue("Far")
			priority := f.entry(f.field(far, model.PriorityAction, "1"))
			link := f.entry(f.field(near, action, f.detail(far).Issue.ShortID))
			if p := f.peer(link.Peers, far); p.After != priority.Revision+1 {
				t.Fatalf("peer %+v, priority entry at %d", p, priority.Revision)
			}
			follow(link.InstanceUID, link.Peers, &priority)
			undone := f.restores(link)
			f.peer(undone.Peers, far)
			follow(link.InstanceUID, undone.Peers, &priority)
			f.restores(priority)
			if got := f.detail(far).Issue.Priority; got != nil {
				t.Fatalf("priority %v, want it cleared", *got)
			}
		})
	}
}

func TestALinkToAnotherProjectsIssueMovesItsOlderChangeAlong(t *testing.T) {
	f := newUndoFixtureAt(t, "0.25.0")
	_, other := project(t, f.gateway, "infra")
	far := createIssue(t, f.gateway, f.workspace, other, "Far")
	near := f.issue("Near")
	f.rival(far, func(c *Client) {
		if _, err := c.writeField(context.Background(), model.WriteField{UID: far, ProjectID: other.ID, Actor: "tester", Action: model.PriorityAction, Value: "1"}); err != nil {
			t.Fatal(err)
		}
	})
	var rev int64
	f.rival(far, func(c *Client) {
		r, err := c.ShowIssueByUIDWithResponse(context.Background(), &g.ShowIssueByUIDRequestOptions{PathParams: &g.ShowIssueByUIDPath{UID: far}})
		if err != nil {
			t.Fatal(err)
		}
		rev = r.JSON200.Issue.Revision
	})
	link := f.entry(f.field(near, model.AddRelatedAction, far))
	if p := f.peer(link.Peers, far); p.After != rev+1 {
		t.Fatalf("peer %+v, far end was at %d", p, rev)
	}
}

func TestAnotherActorsWriteBetweenTheLinkAndItsRecordLeavesTheOlderEntryRefused(t *testing.T) {
	f := newUndoFixtureAt(t, "0.25.0")
	near, far := f.issue("Near"), f.issue("Far")
	priority := f.entry(f.field(far, model.PriorityAction, "1"))
	link := f.entry(f.field(near, model.AddBlockerAction, f.detail(far).Issue.ShortID))
	f.rivalField(far, model.PriorityAction, "3")
	// The record was read before the rival wrote; a later read would stand at +2.
	p := f.peer(link.Peers, far)
	p.After++
	follow(link.InstanceUID, []model.PeerRevision{p}, &priority)
	f.refuses(far, priority, "issue priority changed since the action")
}

func TestALinkOnAnOlderDaemonRecordsNoPeers(t *testing.T) {
	f := newUndoFixtureAt(t, "0.24.0")
	near, far := f.issue("Near"), f.issue("Far")
	link := f.entry(f.field(near, model.AddBlockerAction, f.detail(far).Issue.ShortID))
	if link.Peers != nil {
		t.Fatalf("peers %+v, want none", link.Peers)
	}
	if got := f.restores(link); got.Peers != nil {
		t.Fatalf("undo peers %+v, want none", got.Peers)
	}
}
