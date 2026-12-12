package data

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

// instanceOf is the instance uid a daemon reports, which tags the agents started on it.
func instanceUIDOf(t *testing.T, k *kataServer) string {
	t.Helper()
	got, err := k.target().Client.InstanceWithResponse(context.Background())
	if err != nil || got.JSON200.InstanceUID == "" {
		t.Fatalf("instance of %s: %v", k.URL, err)
	}
	return got.JSON200.InstanceUID
}

// writes counts the requests a daemon gets that can change something, and reads the others, not counting its health.
type traffic struct{ writes, reads atomic.Int32 }

func (c *traffic) watch(k *kataServer) {
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		switch {
		case strings.HasSuffix(r.URL.Path, "/ping"), strings.HasSuffix(r.URL.Path, "/health"), strings.HasSuffix(r.URL.Path, "/instance"):
		case r.Method == http.MethodGet || strings.Contains(r.URL.Path, "/resolve"):
			c.reads.Add(1)
		default:
			c.writes.Add(1)
		}
		return false
	}
	k.intercept.Store(&hook)
}

// daemonPair is a host whose Pane can be on either of two daemons: kata A, the recordFixture's, and kata B with a Project and an Issue
// of its own. The agents entries it seeds point at B's Issue, as the entries of a replica that shares Issue uids with its hub would, so
// a write that reaches B for an agent of A shows on B's Issue.
type daemonPair struct {
	*recordFixture
	b          *kataServer
	bWork      string
	bProject   model.Project
	bIssue     string
	uidA, uidB string
	onA, onB   traffic
}

func newDaemonPair(t *testing.T) *daemonPair {
	t.Helper()
	f := newRecordFixture(t, "host = \"laptop\"\n")
	b := startKata(t, "0.21.0")
	t.Setenv("KATA_HOME", "")
	gatewayB := newGateway(t, newLocator(b.target()))
	p := &daemonPair{recordFixture: f, b: b, uidA: instanceUIDOf(t, f.kata), uidB: instanceUIDOf(t, b)}
	p.bWork, p.bProject = project(t, gatewayB, "demo")
	p.bIssue = createIssue(t, gatewayB, p.bWork, p.bProject, "Issue on B")
	p.onA.watch(f.kata)
	p.onB.watch(b)
	return p
}

// switchTo makes the Pane's connection number n the daemon of k, as a successful switch does.
func (p *daemonPair) switchTo(k *kataServer, n int) {
	name := ""
	if k == p.b {
		name = "beta"
	}
	p.gateway.install(name, newLocator(k.target()).locate, "", nil, n)
}

// entry is an agents.json entry for a live agent on the Issue uid of project, started on the daemon with instance uid daemon.
func (p *daemonPair) entry(block, daemon, issueUID string, projectID int64) model.AgentEntry {
	return model.AgentEntry{IssueUID: issueUID, IssueRef: "demo#ab12", ProjectID: projectID, Block: block, PaneBlock: "7", Teammate: "omp", Address: "dana/omp-" + block,
		Actor: "dana", StartedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), DaemonUID: daemon, DaemonName: map[string]string{p.uidA: "alpha", p.uidB: "beta"}[daemon]}
}

func (p *daemonPair) seed(t *testing.T, e model.AgentEntry) {
	t.Helper()
	seedAgent(t, workerDirsOf(p.recordFixture), e)
	p.live = append(p.live, e.Block)
}

func workerDirsOf(f *recordFixture) worker.Dirs { return worker.Dirs{Config: f.state, State: f.state} }

func (p *daemonPair) bRecords(t *testing.T) []string {
	t.Helper()
	return blocksOf(model.AgentRecords(issueFixture{kata: p.b}.issue(t, p.bIssue).Metadata))
}

func (p *daemonPair) pending(t *testing.T) []model.PendingRemoval {
	t.Helper()
	pending, err := ReadPendingRemovals(filepath.Join(p.state, AgentsFile))
	if err != nil {
		t.Fatal(err)
	}
	return pending
}

func TestAnAgentStartedOnADaemonIsTaggedWithItsInstanceUid(t *testing.T) {
	p := newDaemonPair(t)
	started := p.start(t, model.AgentSplit)
	if started.Entry.DaemonUID != p.uidA {
		t.Fatalf("the entry is tagged %q, want the instance uid %q", started.Entry.DaemonUID, p.uidA)
	}
	stored, err := ReadAgents(filepath.Join(p.state, AgentsFile))
	if err != nil || len(stored) != 1 || stored[0].DaemonUID != p.uidA {
		t.Fatalf("agents.json holds %+v, %v, want the tag kept", stored, err)
	}
}

func TestAnAgentStartedWhenTheInstanceReadFailsIsUntaggedAndStillPublished(t *testing.T) {
	p := newDaemonPair(t)
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/instance") {
			http.Error(w, "no", http.StatusInternalServerError)
			return true
		}
		return false
	}
	p.kata.intercept.Store(&hook)
	started := p.start(t, model.AgentSplit)
	if started.Entry.DaemonUID != "" {
		t.Fatalf("the entry is tagged %q although the instance read failed", started.Entry.DaemonUID)
	}
	if got := p.records(t); len(got) != 1 {
		t.Fatalf("records %+v, want the agent's record written as before", got)
	}
}

// A stop or close from a Pane on another daemon closes the block but leaves the agent's record where it is, and holds its removal.
func TestStoppingAnAgentOfAnotherDaemonHoldsItsRecordRemovalUntilThePaneIsBack(t *testing.T) {
	p := newDaemonPair(t)
	started := p.start(t, model.AgentSplit)
	p.switchTo(p.b, 1)
	stopped := as[model.AgentStopped](t, run(t, p.gateway, model.StopAgent{Block: started.Entry.Block}))
	if stopped.Err != nil || len(stopped.Agents) != 0 {
		t.Fatalf("stop: %+v", stopped)
	}
	if got := p.onB.writes.Load(); got != 0 {
		t.Fatalf("daemon B was written %d times for an agent of A", got)
	}
	if got := p.records(t); len(got) != 1 {
		t.Fatalf("A's records %+v, want the agent's record kept until the Pane is back on A", got)
	}
	held := p.pending(t)
	if len(held) != 1 || held[0].DaemonUID != p.uidA || held[0].Block != started.Entry.Block || held[0].IssueUID != p.uid || held[0].ProjectID != p.project.ID || held[0].Address != started.Entry.Address {
		t.Fatalf("pending removals %+v, want the stopped agent's, for daemon A", held)
	}
	p.switchTo(p.kata, 2)
	if done := as[model.AgentsReconciled](t, run(t, p.gateway, model.ReconcileAgents{Connection: 2, Workspace: p.work})); done.Err != nil || done.NotSent {
		t.Fatalf("reconcile on A: %+v", done)
	}
	if got := p.records(t); len(got) != 0 {
		t.Fatalf("A's records %+v after the Pane came back, want the removal run", got)
	}
	if left := p.pending(t); len(left) != 0 {
		t.Fatalf("pending removals %+v, want each dropped once done", left)
	}
	before := p.onA.writes.Load()
	run(t, p.gateway, model.ReconcileAgents{Connection: 2, Workspace: p.work})
	if after := p.onA.writes.Load(); after != before {
		t.Fatalf("a second reconcile wrote %d more times, want the work done once", after-before)
	}
}

// Switching back to A publishes the records of A's live tagged agents, and a switch to B writes nothing for them.
func TestSwitchingBackPublishesTheLiveTaggedAgentsOnceAndNeverOnTheOtherDaemon(t *testing.T) {
	p := newDaemonPair(t)
	p.seed(t, p.entry("55", p.uidA, p.uid, p.project.ID))
	p.seed(t, p.entry("56", p.uidA, p.bIssue, p.bProject.ID)) // an A agent whose Issue uid B knows too, as a replica does
	p.switchTo(p.b, 1)
	if done := as[model.AgentsReconciled](t, run(t, p.gateway, model.ReconcileAgents{Connection: 1, Workspace: p.work})); done.Err != nil {
		t.Fatalf("reconcile on B: %v", done.Err)
	}
	if got := p.onB.writes.Load(); got != 0 {
		t.Fatalf("the reconcile on B wrote %d times for agents of A", got)
	}
	if got := p.bRecords(t); len(got) != 0 {
		t.Fatalf("B holds records %v for agents of A", got)
	}
	p.switchTo(p.kata, 2)
	run(t, p.gateway, model.ReconcileAgents{Connection: 2, Workspace: p.work})
	if got := blocksOf(p.records(t)); len(got) != 1 || got[0] != p.hostID(t)+"/55" {
		t.Fatalf("A's records %v, want the live agent's record published", got)
	}
	before := p.onA.writes.Load()
	run(t, p.gateway, model.ReconcileAgents{Connection: 2, Workspace: p.work})
	if after := p.onA.writes.Load(); after != before {
		t.Fatalf("a second reconcile wrote %d more times, want each record published once", after-before)
	}
}

// A reconcile for a daemon the Pane has left is not sent.
func TestAReconcileAskedOnAnOlderConnectionIsNotSent(t *testing.T) {
	p := newDaemonPair(t)
	p.seed(t, p.entry("55", p.uidA, p.uid, p.project.ID))
	p.switchTo(p.b, 2)
	got := as[model.AgentsReconciled](t, run(t, p.gateway, model.ReconcileAgents{Connection: 1, Workspace: p.work}))
	if !got.NotSent || !errors.Is(got.Err, errStaleConnection) || got.Connection != 1 {
		t.Fatalf("reconcile asked on connection 1 answered %+v, want it not sent", got)
	}
	if p.onB.writes.Load() != 0 || p.onB.reads.Load() != 0 {
		t.Fatalf("daemon B got %d reads and %d writes", p.onB.reads.Load(), p.onB.writes.Load())
	}
}

// A Pane that starts on B syncs the records of the entries that are B's, and those with no tag, and leaves A's for A.
func TestThePaneStartOnADaemonSyncsOnlyItsOwnAndUntaggedAgents(t *testing.T) {
	p := newDaemonPair(t)
	p.seed(t, p.entry("55", p.uidA, p.bIssue, p.bProject.ID))
	p.seed(t, p.entry("56", "", p.bIssue, p.bProject.ID))
	p.seed(t, p.entry("57", p.uidB, p.bIssue, p.bProject.ID))
	p.switchTo(p.b, 1)
	p.prune(t)
	hostID := p.hostID(t)
	if got := p.bRecords(t); len(got) != 2 || got[0] != hostID+"/56" || got[1] != hostID+"/57" {
		t.Fatalf("B's records %v, want the untagged and B's own agents only", got)
	}
}

// A Pane never takes over an agent of another daemon, though the Pane that started it is gone.
func TestAPaneDoesNotAdoptAnAgentOfAnotherDaemon(t *testing.T) {
	p := newDaemonPair(t)
	foreign, own := p.entry("55", p.uidA, p.bIssue, p.bProject.ID), p.entry("56", "", p.bIssue, p.bProject.ID)
	foreign.PaneBlock, own.PaneBlock = "9", "9" // block 9 is not live
	p.seed(t, foreign)
	p.seed(t, own)
	p.switchTo(p.b, 1)
	got := map[string]string{}
	for _, e := range p.prune(t) {
		got[e.Block] = e.PaneBlock
	}
	if got["55"] != "9" || got["56"] != "7" {
		t.Fatalf("pane blocks after the prune %v, want A's agent left to its Pane (9) and the untagged one adopted (7)", got)
	}
}

// An entry with no tag is the current daemon's, as it was before the tag.
func TestAnUntaggedEntryIsRemovedFromTheCurrentDaemonAtOnce(t *testing.T) {
	p := newDaemonPair(t)
	p.seed(t, p.entry("55", "", p.bIssue, p.bProject.ID))
	p.switchTo(p.b, 1)
	stopped := as[model.AgentStopped](t, run(t, p.gateway, model.StopAgent{Block: "55"}))
	if stopped.Err != nil {
		t.Fatal(stopped.Err)
	}
	if p.onB.reads.Load() == 0 {
		t.Fatal("the removal of an untagged entry never reached the current daemon")
	}
	if held := p.pending(t); len(held) != 0 {
		t.Fatalf("pending removals %+v, want none for an untagged entry", held)
	}
}

// startThenSwitch scripts a tern that switches the Pane to daemon k (connection n) once it has launched the agent's block, and
// records which blocks it was asked to close.
func (p *daemonPair) startThenSwitch(k *kataServer, n int) *[]string {
	var closed []string
	inner := p.gateway.runTern
	p.gateway.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		out, err := inner(ctx, args)
		switch args[0] {
		case "split":
			p.switchTo(k, n)
		case "close":
			closed = append(closed, args[1])
		}
		return out, err
	}
	return &closed
}

func (p *daemonPair) startCmd(connection int) model.StartAgent {
	return model.StartAgent{Connection: connection, Placement: model.AgentSplit, IssueUID: p.uid, IssueRef: "demo#ab12", IssueTitle: "Agent at work",
		ProjectID: p.project.ID, ProjectName: "demo", Workspace: p.work, PaneBlock: "7", Actor: "dana"}
}

// A start whose Pane switched daemons while it ran is refused as not sent and undone: the agent that started on A is closed again and
// leaves no entry, and nothing of it reaches B.
func TestAStartThatStraddlesASwitchIsRefusedAndRolledBack(t *testing.T) {
	p := newDaemonPair(t)
	closed := p.startThenSwitch(p.b, 1)
	got := as[model.AgentStarted](t, run(t, p.gateway, p.startCmd(0)))
	if !got.NotSent || !errors.Is(got.Err, errStaleConnection) || got.Connection != 0 {
		t.Fatalf("answer %+v, want the start not sent on connection 0", got)
	}
	if len(*closed) != 1 || (*closed)[0] != "31" {
		t.Fatalf("closed blocks %v, want the block the start launched", *closed)
	}
	if entries, err := ReadAgents(filepath.Join(p.state, AgentsFile)); err != nil || len(entries) != 0 {
		t.Fatalf("agents.json holds %+v, %v, want the rolled-back agent gone", entries, err)
	}
	if held := p.pending(t); len(held) != 0 {
		t.Fatalf("pending removals %+v, want none: no record was written", held)
	}
	if p.onB.writes.Load() != 0 || p.onB.reads.Load() != 0 {
		t.Fatalf("daemon B got %d reads and %d writes from a start asked on A", p.onB.reads.Load(), p.onB.writes.Load())
	}
}

// A start asked on a connection the Pane has already left launches nothing.
func TestAStartAskedOnAnOlderConnectionLaunchesNothing(t *testing.T) {
	p := newDaemonPair(t)
	var launched atomic.Int32
	inner := p.gateway.runTern
	p.gateway.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "split" {
			launched.Add(1)
		}
		return inner(ctx, args)
	}
	p.switchTo(p.b, 1)
	got := as[model.AgentStarted](t, run(t, p.gateway, p.startCmd(0)))
	if !got.NotSent || launched.Load() != 0 {
		t.Fatalf("answer %+v, launched %d, want it not sent and nothing launched", got, launched.Load())
	}
}

func TestATeamStartAskedOnAnOlderConnectionIsNotSentAndNothingIsRecorded(t *testing.T) {
	h := newTeamHost(t, 2)
	other := startKata(t, "0.21.0")
	h.gateway.install("beta", newLocator(other.target()).locate, "", nil, 1)
	got := as[model.TeamStarted](t, run(t, h.gateway, model.StartTeam{Connection: 0, Placement: model.AgentSplit, IssueUID: h.parent, IssueRef: "demo#parent", IssueTitle: "The parent",
		ProjectID: h.project.ID, ProjectName: "demo", Workspace: h.workspace, PaneBlock: "7", Actor: "dana", Limit: 2}))
	if !got.NotSent || h.runCount() != 0 {
		t.Fatalf("answer %+v, runs %d, want the team start not sent and nothing launched", got, h.runCount())
	}
	if teams, _ := ReadTeams(h.teamsFile()); len(teams) != 0 {
		t.Fatalf("teams.json holds %+v", teams)
	}
}

func (h *teamHost) driveOn(g *Gateway, connection int, exited ...string) model.TeamsDriven {
	h.t.Helper()
	return as[model.TeamsDriven](h.t, run(h.t, g, model.DriveTeams{Connection: connection, Workspace: h.workspace, PaneBlock: "7", Actor: "dana", BoundProjectID: h.project.ID, Exited: exited}))
}

// A team of A waits while the Pane is on B: no child starts and no end message is written, though B can read the parent (as a replica,
// which shares Issue uids with its hub, can). It goes on when the Pane is back on A.
func TestATeamOfAnotherDaemonWaitsAndGoesOnWhenThePaneIsBack(t *testing.T) {
	h := newTeamHost(t, 2)
	team := h.startTeam(2)
	if team.Err != nil || team.Entry.DaemonUID == "" || h.team().DaemonUID != team.Entry.DaemonUID {
		t.Fatalf("team %+v: want it tagged with the daemon it started on", team)
	}
	// B knows the team's parent and has two ready children of it.
	b := newTeamHost(t, 2)
	var onB traffic
	onB.watch(b.kata)
	original := h.team()
	repoint := func(parent string, project int64) {
		t.Helper()
		if _, err := updateTeamsNow(h.teamsFile(), func(l []model.Team) []model.Team {
			l[0].ParentUID, l[0].ProjectID = parent, project
			return l
		}); err != nil {
			t.Fatal(err)
		}
	}
	repoint(b.parent, b.project.ID)
	h.gateway.install("beta", newLocator(b.kata.target()).locate, "", nil, 1)
	started := h.runCount()
	if got := h.driveOn(h.gateway, 1); len(got.Started) != 0 || got.Err != nil || h.runCount() != started {
		t.Fatalf("a drive on B started %+v (err %v), want the team to wait", got.Started, got.Err)
	}
	h.setState(model.TeamEnding)
	h.driveOn(h.gateway, 1)
	if h.team().State != model.TeamEnding || onB.writes.Load() != 0 {
		t.Fatalf("the end message went to B: team %+v, %d writes", h.team(), onB.writes.Load())
	}
	repoint(original.ParentUID, original.ProjectID)
	h.setState(model.TeamRunning)
	h.gateway.install("", newLocator(h.kata.target()).locate, "", nil, 2) // the default daemon, which has no catalog entry
	if got := h.driveOn(h.gateway, 2); len(got.Started) != 2 || got.Err != nil {
		t.Fatalf("back on A the drive started %d children (err %v, failures %v), want 2", len(got.Started), got.Err, got.Failures)
	}
}

// A drive that straddles a switch is refused as not sent and starts no child on the new daemon.
func TestADriveAskedOnAnOlderConnectionIsNotSent(t *testing.T) {
	h := newTeamHost(t, 1)
	h.startTeam(1)
	b := startKata(t, "0.21.0")
	h.gateway.install("beta", newLocator(b.target()).locate, "", nil, 1)
	started := h.runCount()
	got := h.driveOn(h.gateway, 0)
	if !got.NotSent || h.runCount() != started {
		t.Fatalf("drive %+v, runs %d→%d, want it not sent and nothing started", got, started, h.runCount())
	}
}
