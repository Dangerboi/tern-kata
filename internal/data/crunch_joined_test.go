package data

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	kataclient "go.kenn.io/kata/pkg/client"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func (f leadFixture) reopen(uid string) {
	f.t.Helper()
	shown, err := f.client.crunchShow(f.ctx, uid)
	f.must(err)
	f.must(f.client.ReopenCrunchIssue(f.ctx, shown, "tester"))
}

func (f leadFixture) closeWithCommitAs(name, uid, sha string) {
	f.t.Helper()
	f.must(f.client.CloseCrunchIssue(kataclient.WithTeammate(f.ctx, name), uid, "tester",
		[]model.CloseEvidence{{Kind: model.EvidenceCommit, Value: sha}}))
}

func TestACrunchClaimAndCloseOfAnAgentOfItsOwnAreTheRuns(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, ref, entry := f.working("One")
	agent := "omp-" + entry.Block
	if !slices.Contains(entry.Teammates, agent) {
		t.Fatalf("teammates %q", entry.Teammates)
	}
	f.claimUnder(uid, agent)
	sha := f.work(entry, "one.txt")
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref, Commit: sha, Tests: []string{"go test"}})
	if got := f.entry(uid); got.Stage != model.CrunchClosed {
		t.Fatalf("its own claim was not the run's: %+v", got)
	}
	// Another close by the same agent is judged, not read as another session's.
	f.reopen(uid)
	f.closeWithCommitAs(agent, uid, sha)
	f.refused(model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: ref}, "names no test")
}

func TestACrunchLeadThatOnlyWaitsForItsAgentsIsNotSilent(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, _, _ := f.working("One")
	writeAgents(t, f.agents, append(f.entries(), model.AgentEntry{Block: "7", IssueUID: f.record().IssueUID, Teammate: "lead", Address: "tester/omp-7", StartedAt: time.Unix(1, 0)})...)
	start := time.Now()
	drive := func(after time.Duration) model.CrunchRun {
		now := start.Add(after)
		f.gateway.now = func() time.Time { return now }
		// Drives looked all along.
		f.change(func(r *model.CrunchRun) { r.DroveAt = &now })
		f.gateway.driveCrunch(context.Background(), model.DriveCrunch{Workspace: f.repo, Actor: "tester"})
		return f.record()
	}
	drive(20 * time.Minute)
	if got := drive(55 * time.Minute); got.State != model.CrunchRunning || got.ToldAt != nil {
		t.Fatalf("a reminder to a waiting lead counted: %s %s, told %v, unsent %q", got.State, got.Pause, got.ToldAt, got.UnsentWhy)
	}
	// Its agent reports: the lead has something to do, and its silence counts from the message.
	f.report(uid, "omp-101", "Done.")
	drive(70 * time.Minute)
	drive(80 * time.Minute)
	if got := drive(120 * time.Minute); got.Pause != model.CrunchPauseLeadSilent {
		t.Fatalf("after a report: %s %s, told %v, unsent %q", got.State, got.Pause, got.ToldAt, got.UnsentWhy)
	}
}

func TestACrunchCloseBesideAnOpenPullRequestKeepsItWaiting(t *testing.T) {
	f := newPRFixture(t, model.CrunchFlags{Merge: true})
	uid, ref, sha, _ := f.finished("one")
	f.ok(prCall(ref))
	f.closeAs("worker-1", uid, sha)
	got := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if !strings.Contains(got, "goes on waiting for its pull request") || strings.Contains(got, "the run is over") {
		t.Errorf("next said %q", got)
	}
	if entry := f.entry(uid); entry.Stage != model.CrunchMerging {
		t.Errorf("entry %+v", entry)
	}
	if state := f.state(uid); state.Status != "open" || state.Mark == nil {
		t.Errorf("status %s, mark %v", state.Status, state.Mark)
	}
}
