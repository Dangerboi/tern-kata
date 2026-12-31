package data

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	kataclient "go.kenn.io/kata/pkg/client"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// recordJSON is the run's record as it is written, for what a test cannot name.
func recordJSON(t *testing.T, run model.CrunchRun) string {
	t.Helper()
	raw, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func (f leadFixture) record() model.CrunchRun {
	f.t.Helper()
	runs, err := ReadCrunchRuns(f.file)
	f.must(err)
	return runs[0]
}

// crunchSubagent is the teammate of the subagent the run names for ref.
func crunchSubagent(ref string) string {
	return "crunch-" + strings.ToLower(shortIDOf(ref)) + "-1a2b3c"
}

// closeWithoutTest closes uid as its subagent, with the commit and no test.
func (f leadFixture) closeWithoutTest(ref, uid, sha string) {
	f.t.Helper()
	f.must(f.client.CloseCrunchIssue(kataclient.WithTeammate(f.ctx, crunchSubagent(ref)), uid, "tester",
		[]model.CloseEvidence{{Kind: model.EvidenceCommit, Value: sha}}))
}

func TestCrunchLeavesAStrangersCloseOfAnIssueItDoesNotHold(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, _ := f.prepared("One", "a.txt")
	f.prepared("Two", "b.txt")
	f.must(f.client.CloseCrunchIssue(kataclient.WithTeammate(f.ctx, "other-9"), uid, "tester",
		[]model.CloseEvidence{{Kind: model.EvidenceReviewed, Value: "a.txt"}}))
	text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if got := f.state(uid); got.Status != "closed" || f.entry(uid).Owed == model.CrunchOwesAccept || strings.Contains(text, "kata reopen") {
		t.Errorf("issue %+v, entry %+v\n%s", got, f.entry(uid), text)
	}
}

func TestCrunchAsksNobodyToAcceptAnotherSessionsClose(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref, _ := f.started("One", model.CrunchAgentCloses)
	f.claimUnder(uid, "other-9")
	f.must(f.client.CloseCrunchIssue(kataclient.WithTeammate(f.ctx, "other-9"), uid, "tester",
		[]model.CloseEvidence{{Kind: model.EvidenceReviewed, Value: "a.txt"}}))
	f.prepared("Two", "b.txt")
	text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if strings.Contains(text, "kata reopen "+ref) || f.entry(uid).Owed == model.CrunchOwesAccept {
		t.Errorf("entry %+v\n%s", f.entry(uid), text)
	}
}

func TestCrunchJudgesAnotherCloseOfAnAcceptedIssue(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref, entry := f.started("One", model.CrunchAgentCloses)
	sha := f.work(entry, "one.txt")
	f.closeAs(f.record().LeadTeammate, uid, sha)
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref})
	f.reopen(uid)
	f.closeWithoutTest(ref, uid, sha)
	f.refused(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref}, "names no test")
	if got := f.state(uid); got.Status != "open" || f.entry(uid).Stage != model.CrunchWorking {
		t.Errorf("issue %+v, entry %+v", got, f.entry(uid))
	}
}

func TestACrunchRunDoesNotEndOnACloseItNeverJudged(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref, entry := f.started("One", model.CrunchAgentCloses)
	sha := f.work(entry, "one.txt")
	f.closeAs(f.record().LeadTeammate, uid, sha)
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref})
	f.reopen(uid)
	f.closeWithoutTest(ref, uid, sha)
	text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	runs, err := ReadCrunchRuns(f.file)
	f.must(err)
	if got := f.state(uid); len(runs) == 0 || got.Status != "open" {
		t.Errorf("issue %+v\n%s", got, text)
	}
}

func TestACrunchLeadCanFailAReportItHasNotAccepted(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref, entry := f.started("One", model.CrunchAgentCloses)
	f.closeAs(f.record().LeadTeammate, uid, f.work(entry, "one.txt"))
	f.prepared("Two", "b.txt")
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFail, Ref: ref, Reason: "tests", Text: "they do not pass"})
	if got := f.state(uid); got.Status != "open" || got.Owner != "" || f.entry(uid).Stage != model.CrunchSkipped {
		t.Errorf("issue %+v, entry %+v", got, f.entry(uid))
	}
}

func TestARefusedCrunchCloseOfAPreparedIssueLeavesNoClaim(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref := f.prepared("One", "a.txt")
	f.claimUnder(uid, crunchSubagent(ref))
	f.closeWithoutTest(ref, uid, gitOutput(t, f.repo, "rev-parse", "HEAD"))
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if got := f.state(uid); got.Status != "open" || got.Owner != "" {
		t.Errorf("issue %+v", got)
	}
}

func TestCrunchStartLeavesAReopenedIssueThePersonClaimed(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref, entry := f.started("One", model.CrunchAgentCloses)
	f.closeAs(f.record().LeadTeammate, uid, f.work(entry, "one.txt"))
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref})
	f.reopen(uid)
	if _, _, err := f.client.ClaimCrunchIssue(f.ctx, uid, "tester"); err != nil {
		t.Fatal(err)
	}
	f.must(f.client.patchCrunch(f.ctx, uid, "tester", map[string]any{teammateKey: nil}))
	f.refused(model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: ref, Again: true}, "not the run's to take back")
	if got := f.entry(uid); got.Stage != model.CrunchClosed {
		t.Errorf("entry %+v", got)
	}
}

func TestAPausedCrunchRunGivesItsLeadNoStepItCannotTake(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	uid, ref, entry := f.started("One", model.CrunchAgentCloses)
	f.closeAs(f.record().LeadTeammate, uid, f.work(entry, "one.txt"))
	f.change(func(r *model.CrunchRun) { r.PauseFor(model.CrunchPauseAsked, "") })
	text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if strings.Contains(text, "--again") || strings.Contains(text, "send it back, then") {
		t.Errorf("%s", text)
	}
	f.reopen(uid)
	f.refused(model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: ref, Again: true}, "paused")
	if got := f.entry(uid); got.Stage != model.CrunchClosed {
		t.Errorf("a refused start changed the record: %+v", got)
	}
}

func TestACrunchLeadsNextCommandLiftsThePauseForItsSilence(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	f.change(func(r *model.CrunchRun) { r.PauseFor(model.CrunchPauseLeadSilent, "silent") })
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadState})
	if got := f.record(); got.State != model.CrunchRunning || got.Pause != "" {
		t.Errorf("record %+v", got)
	}
	f.change(func(r *model.CrunchRun) { r.PauseFor(model.CrunchPauseAsked, "") })
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadState})
	if got := f.record(); got.State != model.CrunchPaused {
		t.Errorf("another pause lifted too: %+v", got)
	}
}

func TestACrunchPauseForSilenceThePersonConfirmsStays(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	f.change(func(r *model.CrunchRun) { r.PauseFor(model.CrunchPauseLeadSilent, "silent") })
	run := f.record()
	if set := f.gateway.setCrunchState(t.Context(), model.SetCrunchState{IssueUID: run.IssueUID, IssueRef: run.IssueRef}); set.Err != nil {
		t.Fatal(set.Err)
	}
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadState})
	if got := f.record(); got.State != model.CrunchPaused || got.Pause != model.CrunchPauseAsked {
		t.Errorf("record %+v", got)
	}
}

func TestACrunchProviderErrorIsNoSignOfTheLead(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	f.change(func(r *model.CrunchRun) { r.PauseFor(model.CrunchPauseLeadSilent, "silent") })
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadProviderError, Status: 500, Text: "overloaded"})
	if got := f.record(); got.State != model.CrunchPaused {
		t.Errorf("the extension's report lifted the pause: %+v", got)
	}
}

func TestACrunchUsageLimitOutlastsThePauseForASilentLead(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{})
	f.change(func(r *model.CrunchRun) { r.PauseFor(model.CrunchPauseLeadSilent, "silent") })
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadProviderError, Status: 429, Text: "limit reached"})
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadState})
	if got := f.record(); got.State != model.CrunchPaused || got.Pause != model.CrunchPauseQuota {
		t.Errorf("record %s %s", got.State, got.Pause)
	}
}

func TestCrunchKnowsADelegateByTheNameThePluginMakesOfIt(t *testing.T) {
	run := model.CrunchRun{LeadSessions: []string{"s1"}}
	state := CrunchIssueState{Teammate: "fix-auth-1a2b3c", Subagent: "Fix:Auth", Session: "s1"}
	if !crunchDelegated(run, state) {
		t.Error("a delegate with a colon in its id is taken for another session's")
	}
}

func TestACrunchLeadThatAnsweredIsNotSilentAfterTheClockWentBack(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Worked", 1)
	h.begin()
	h.take(uid, model.CrunchBegin{})
	// A message recorded before the clock was set back lies ahead of the lead's answer.
	h.edit(func(r *model.CrunchRun) error {
		ahead := h.clock().Add(time.Hour)
		r.ToldAt = &ahead
		return nil
	})
	h.leadSays(model.CrunchLeadState, "")
	h.later(2 * time.Hour)
	h.drive(h.gateway)
	if got := h.record(); got.State != model.CrunchRunning {
		t.Errorf("paused: %s", got.PauseNote)
	}
}

// silent has a message reach the lead and leaves it unanswered for longer than its patience.
func (h *driveHost) silent() {
	h.t.Helper()
	h.idle()
	h.drive(h.gateway)
	h.later(31 * time.Minute)
}

func TestAStoppedCrunchRunLetsGoOfNoWorkOfASilentLead(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Worked", 1)
	record := h.begin().Run
	h.take(uid, model.CrunchBegin{})
	h.edit(func(r *model.CrunchRun) error { return r.Stop() })
	h.silent()
	h.drive(h.gateway)
	if h.ended() || h.state(uid).Owner != "dana" {
		t.Fatalf("ended %v, issue %+v", h.ended(), h.state(uid))
	}
	if got := recordJSON(t, *h.record()); !strings.Contains(got, "30 minutes after a message reached it") {
		t.Errorf("record %s", got)
	}
	// Closing the lead's terminal ends the run.
	h.setLs("7")
	h.drive(h.gateway)
	h.later(2 * time.Minute)
	h.drive(h.gateway)
	if !h.ended() || h.state(record.IssueUID).Status != "closed" {
		t.Fatal("not ended once the lead was gone")
	}
}

func TestACrunchLeadsAnswerKeepsAStoppedRunAboutToEnd(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Read", 1)
	h.begin()
	h.take(uid, model.CrunchBegin{})
	h.agentDrops(uid, "crunch-read")
	h.drive(h.gateway)
	h.edit(func(r *model.CrunchRun) error { return r.Stop() })
	h.silent()
	// The lead's command lands while the end looks at the closed Issues, after the drive judged it silent.
	reads := 0
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/issues/"+uid) {
			reads++
			if _, err := UpdateCrunchRun(h.runsFile(), h.record().IssueUID, func(r *model.CrunchRun) error {
				now := h.clock()
				r.LeadSeen, r.ToldAt = &now, nil
				return nil
			}); err != nil {
				t.Error(err)
			}
		}
		return false
	}
	h.kata.intercept.Store(&hook)
	h.drive(h.gateway)
	h.kata.intercept.Store(nil)
	if reads == 0 || h.ended() {
		t.Fatalf("reads %d, ended %v", reads, h.ended())
	}
}

func TestACrunchLeadNoMessageReachesPausesTheRun(t *testing.T) {
	for name, cut := range map[string]func(*driveHost) func(){
		"the send fails": func(h *driveHost) func() { return h.failWrites(h.record().IssueUID) },
		"no address": func(h *driveHost) func() {
			h.edit(func(r *model.CrunchRun) error { r.LeadAddress = ""; return nil })
			return func() {}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newDriveHost(t)
			uid := h.issue("Worked", 1)
			h.begin()
			h.take(uid, model.CrunchBegin{})
			h.agentDrops(uid, "crunch-worked")
			h.idle()
			restore := cut(h)
			defer restore()
			drive := model.DriveCrunch{Workspace: h.workspace, Headless: true, HostLoadedAt: time.Unix(1, 0)}
			run(t, h.gateway, drive)
			h.later(31 * time.Minute)
			run(t, h.gateway, drive)
			if got := h.record(); got.State != model.CrunchPaused || got.Pause != "lead_unreached" || got.PauseNote == "" {
				t.Fatalf("record %+v", got)
			}
		})
	}
}

func TestAStoppedCrunchRunIsNotEndedWithoutTellingItsLeadToStopASubagent(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Taken", 1)
	h.begin()
	h.take(uid, model.CrunchBegin{Worktree: t.TempDir()})
	h.edit(func(r *model.CrunchRun) error { return r.Stop() })
	h.kataCall(func(ctx context.Context, c *Client) error {
		return c.patchCrunch(ctx, uid, "dana", map[string]any{teammateKey: "other-9"})
	})
	h.drive(h.gateway)
	if h.ended() {
		t.Fatal("ended before the lead was told")
	}
	if text := h.next(); !h.ended() || !strings.Contains(text, "Stop its subagent") {
		t.Errorf("ended %v: %s", h.ended(), text)
	}
}

func TestACrunchSessionMarkLeftByADelegateDoesNotHideATakeover(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Taken", 1)
	h.begin()
	h.take(uid, model.CrunchBegin{Worktree: t.TempDir()})
	h.edit(func(r *model.CrunchRun) error { r.LeadSessions = []string{"lead-session"}; return nil })
	h.kataCall(func(ctx context.Context, c *Client) error {
		return c.patchCrunch(ctx, uid, "dana", map[string]any{teammateKey: "other-9", "omp.session_id": "lead-session", "omp.subagent_id": "Crunch-taken"})
	})
	h.drive(h.gateway)
	if got := h.record().Issue(uid); got.Stage != model.CrunchPassed {
		t.Fatalf("entry %+v", got)
	}
}

func TestACrunchRunsIssueSaysWhatTheRunWaitsForFromItsLead(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Read", 1)
	record := h.begin().Run
	h.take(uid, model.CrunchBegin{})
	h.agentDrops(uid, "crunch-read")
	h.drive(h.gateway)
	var raw []byte
	h.kataCall(func(ctx context.Context, c *Client) error {
		shown, err := c.crunchShow(ctx, record.IssueUID)
		if err != nil {
			return err
		}
		raw, err = json.Marshal(shown.Issue.Metadata[crunchRunKey])
		return err
	})
	if !strings.Contains(string(raw), "crunch-lead finish") {
		t.Errorf("progress %s", raw)
	}
}
