package data

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	kataclient "go.kenn.io/kata/pkg/client"
	gen "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// leadSays runs a command of the lead on a drive host.
func (h *driveHost) leadSays(verb model.CrunchLeadVerb, ref string) model.CrunchLeadAnswered {
	h.t.Helper()
	return h.gateway.crunchLead(context.Background(), model.CrunchLeadCall{Verb: verb, Ref: ref, RunUID: h.record().IssueUID, Workspace: h.workspace})
}

// agentDrops closes uid as a subagent that found nothing to do.
func (h *driveHost) agentDrops(uid, teammate string) {
	h.t.Helper()
	h.kataCall(func(ctx context.Context, c *Client) error {
		shown, err := c.crunchShow(ctx, uid)
		if err != nil {
			return err
		}
		body := closeBody(model.CloseIssueCmd{Actor: "dana", Reason: model.ReasonWontfix, Message: "The subagent that the lead briefed found nothing to change here."})
		_, err = c.CloseIssueWithResponse(ctx, &gen.CloseIssueRequestOptions{
			PathParams: &gen.CloseIssuePath{ProjectID: shown.Issue.ProjectID, Ref: uid}, Body: &body},
			func(_ context.Context, r *http.Request) error {
				r.Header.Set("X-Kata-Teammate", teammate)
				return nil
			})
		return err
	})
}

// failWrites makes every write to the Issue uid fail until the returned func is called.
func (h *driveHost) failWrites(uid string) func() {
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodGet || !strings.Contains(r.URL.Path, uid) {
			return false
		}
		w.WriteHeader(http.StatusInternalServerError)
		return true
	}
	h.kata.intercept.Store(&hook)
	return func() { h.kata.intercept.Store(nil) }
}

func TestACrunchRunIsNotEndedOverAReportItsLeadHasNotAccepted(t *testing.T) {
	h := newDriveHost(t)
	first, last := h.issue("First", 1), h.issue("Last", 1)
	record := h.begin().Run
	h.take(first, model.CrunchBegin{})
	h.take(last, model.CrunchBegin{})
	h.agentDrops(first, "crunch-first")
	h.idle()
	h.drive(h.gateway)
	// The last close comes long after the lead was told of the first.
	h.later(31 * time.Minute)
	h.agentDrops(last, "crunch-last")
	h.drive(h.gateway)
	if h.ended() {
		t.Fatal("ended before the lead was told of the last close")
	}
	// Silent for so long, the lead got the run paused; the person resumes it.
	h.edit(func(r *model.CrunchRun) error { return r.Resume() })
	h.leadSays(model.CrunchLeadNext, "")
	// The lead reads the reports, with no command for a while.
	h.later(5 * time.Minute)
	h.drive(h.gateway)
	if h.ended() {
		t.Fatal("ended while the lead was reading")
	}
	for _, uid := range []string{first, last} {
		if got := h.leadSays(model.CrunchLeadFinish, "demo#"+uid); got.Err != nil {
			t.Fatal(got.Err)
		}
	}
	if got := h.leadSays(model.CrunchLeadNext, ""); !h.ended() {
		t.Fatalf("not ended once all is accepted: %+v", got)
	}
	if got := strings.Join(h.comments(record.IssueUID), "\n"); strings.Contains(got, "without the lead") {
		t.Errorf("summary %q", got)
	}
}

func TestAStoppingCrunchRunWaitsForItsLeadToAcceptEveryClose(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Last", 1)
	record := h.begin().Run
	h.take(uid, model.CrunchBegin{})
	h.agentDrops(uid, "crunch-last")
	h.edit(func(r *model.CrunchRun) error { return r.Stop() })
	h.leadSays(model.CrunchLeadNext, "")
	h.later(5 * time.Minute)
	if h.drive(h.gateway); h.ended() {
		t.Fatal("ended while the lead was reading")
	}
	// The lead was told again, and does not answer.
	h.later(31 * time.Minute)
	if h.drive(h.gateway); !h.ended() {
		t.Fatal("a silent lead holds a stopped run for ever")
	}
	if got := strings.Join(h.comments(record.IssueUID), "\n"); !strings.Contains(got, "without the lead having accepted") {
		t.Errorf("summary %q", got)
	}
}

func TestASilentCrunchLeadPausesARunningRun(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Worked", 1)
	h.begin()
	h.take(uid, model.CrunchBegin{})
	h.agentDrops(uid, "crunch-worked")
	h.idle()
	h.drive(h.gateway)
	h.later(31 * time.Minute)
	h.drive(h.gateway)
	if h.ended() || h.record().State != model.CrunchPaused || h.record().Pause != "lead_silent" {
		t.Fatalf("ended %v", h.ended())
	}
}

func TestACrunchMessageThatDidNotArriveCountsForNoSilence(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Worked", 1)
	record := h.begin().Run
	h.take(uid, model.CrunchBegin{})
	h.agentDrops(uid, "crunch-worked")
	h.idle()
	restore := h.failWrites(record.IssueUID)
	run(t, h.gateway, model.DriveCrunch{Workspace: h.workspace, Headless: true, HostLoadedAt: time.Unix(1, 0)})
	restore()
	h.later(31 * time.Minute)
	h.drive(h.gateway)
	if h.ended() || h.record().State != model.CrunchRunning {
		t.Fatalf("ended %v: a lead nothing reached is not silent", h.ended())
	}
}

func TestCrunchPassesOnAClaimAnotherSessionOfTheActorTookOver(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Taken", 1)
	h.begin()
	h.take(uid, model.CrunchBegin{Worktree: t.TempDir()})
	h.kataCall(func(ctx context.Context, c *Client) error {
		return c.patchCrunch(ctx, uid, "dana", map[string]any{teammateKey: "other-9", "omp.session_id": "another"})
	})
	h.drive(h.gateway)
	if got := h.record().Issue(uid); got.Stage != model.CrunchPassed {
		t.Fatalf("entry %+v", got)
	}
}

func TestCrunchPassesAnIssueOnInKataBeforeTheRecord(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Taken", 1)
	h.begin()
	h.take(uid, model.CrunchBegin{Worktree: t.TempDir(), VerifyBefore: new(bool)})
	h.kataCall(func(ctx context.Context, c *Client) error {
		return c.patchCrunch(ctx, uid, "dana", map[string]any{teammateKey: "other-9"})
	})
	restore := h.failWrites(uid)
	got := h.leadSays(model.CrunchLeadFinish, "demo#"+uid)
	restore()
	if got.Err == nil || h.record().Issue(uid).Stage != model.CrunchWorking {
		t.Fatalf("finish %+v, entry %+v", got, h.record().Issue(uid))
	}
}

// failEnd runs the lead's `next` with the close of the run's Issue failing, after during ran.
func (h *driveHost) failEnd(during func()) {
	h.t.Helper()
	uid := h.record().IssueUID
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.Contains(r.URL.Path, uid) || !strings.HasSuffix(r.URL.Path, "/actions/close") {
			return false
		}
		during()
		w.WriteHeader(http.StatusInternalServerError)
		return true
	}
	h.kata.intercept.Store(&hook)
	got := h.leadSays(model.CrunchLeadNext, "")
	h.kata.intercept.Store(nil)
	if got.Err == nil {
		h.t.Fatalf("the end did not fail: %+v", got)
	}
}

func TestEachEndOfACrunchRunWritesItsOwnSummary(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Later", 4)
	record := h.begin().Run
	h.failEnd(func() {})
	// What happens after the failed end is in the next summary.
	h.take(uid, model.CrunchBegin{})
	h.close(uid)
	h.drive(h.gateway)
	if !h.ended() {
		h.leadSays(model.CrunchLeadNext, "")
	}
	if got := h.comments(record.IssueUID); len(got) != 2 || !strings.Contains(got[1], "demo#"+uid) {
		t.Errorf("summaries %q", got)
	}
}

func TestAStopGivenWhileACrunchEndIsWrittenStaysWhenItFails(t *testing.T) {
	h := newDriveHost(t)
	record := h.begin().Run
	h.failEnd(func() {
		// What `stop` does.
		if _, err := UpdateCrunchRun(h.runsFile(), record.IssueUID, func(r *model.CrunchRun) error {
			if r.State == model.CrunchStopping {
				return nil
			}
			return r.Stop()
		}); err != nil {
			t.Error(err)
		}
	})
	if got := h.record(); !got.Stopped || got.State != model.CrunchStopping {
		t.Errorf("record %+v", got)
	}
}

func TestEndingACrunchRunLeavesTheClaimThePersonMadeOnAReopenedIssue(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Reopened", 1)
	h.begin()
	h.take(uid, model.CrunchBegin{})
	h.close(uid)
	h.drive(h.gateway)
	h.kataCall(func(ctx context.Context, c *Client) error {
		shown, err := c.crunchShow(ctx, uid)
		if err != nil {
			return err
		}
		if err := c.ReopenCrunchIssue(ctx, shown, "dana"); err != nil {
			return err
		}
		if _, _, err := c.ClaimCrunchIssue(ctx, uid, "dana"); err != nil {
			return err
		}
		return c.patchCrunch(ctx, uid, "dana", map[string]any{teammateKey: nil})
	})
	for range 2 {
		if !h.ended() {
			h.leadSays(model.CrunchLeadNext, "")
		}
	}
	if got := h.state(uid); !h.ended() || got.Owner != "dana" {
		t.Errorf("ended %v, state %+v", h.ended(), got)
	}
}

func TestACrunchSummaryLeavesOutWhatAnotherSessionClosed(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Theirs", 1)
	record := h.begin().Run
	ref := "demo#" + uid
	h.edit(func(r *model.CrunchRun) error {
		r.Offered = append(r.Offered, model.CrunchOffer{UID: uid, Ref: ref, Title: "Theirs"})
		return nil
	})
	h.kataCall(func(ctx context.Context, c *Client) error {
		if _, _, err := c.ClaimCrunchIssue(ctx, uid, "dana"); err != nil {
			return err
		}
		return c.patchCrunch(ctx, uid, "dana", map[string]any{teammateKey: "other-9"})
	})
	h.agentDrops(uid, "other-9")
	if got := h.leadSays(model.CrunchLeadNext, ""); !h.ended() {
		t.Fatalf("next %+v", got)
	}
	if got := strings.Join(h.comments(record.IssueUID), "\n"); strings.Contains(got, ref) {
		t.Errorf("summary %q", got)
	}
}

func TestACrunchDriveReadsNoPreparedIssueThatIsStillOpen(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Prepared", 1)
	h.begin()
	h.edit(func(r *model.CrunchRun) error { return r.Prepare(uid, "demo#a", "Prepared", []string{"a"}, nil) })
	reads := 0
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/issues/"+uid) {
			reads++
		}
		return false
	}
	h.kata.intercept.Store(&hook)
	h.drive(h.gateway)
	h.kata.intercept.Store(nil)
	if reads != 0 {
		t.Errorf("read %d times", reads)
	}
}

func TestACrunchCloseOfAPreparedIssueByAnAgentIsJudged(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref := f.prepared("One", "a.txt")
	_, short, _ := strings.Cut(ref, "#")
	f.must(f.client.CloseCrunchIssue(kataclient.WithTeammate(f.ctx, "crunch-"+strings.ToLower(short)+"-1a2b3c"), uid, "tester",
		[]model.CloseEvidence{{Kind: model.EvidenceReviewed, Value: "a.txt"}}))
	text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if got := f.state(uid); got.Status != "open" || f.entry(uid).Stage != model.CrunchPrepared || !strings.Contains(text, "names no commit") {
		t.Errorf("issue %+v\n%s", got, text)
	}
}

func TestACrunchIssueClosedWhilePreparedAndReopenedIsWorkedAgain(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref := f.prepared("One", "a.txt")
	f.prepared("Two", "b.txt")
	f.closeByPerson(uid)
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	f.reopen(uid)
	text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if f.entry(uid).Stage != model.CrunchPrepared || !strings.Contains(text, "start "+ref) {
		t.Errorf("entry %+v\n%s", f.entry(uid), text)
	}
}
