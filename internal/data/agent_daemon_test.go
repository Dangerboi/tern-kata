package data

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	g "go.kenn.io/kata/pkg/client/generated"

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
	b := startKata(t, "0.25.0")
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
	pending, err := readPendingRemovals(filepath.Join(p.state, AgentsFile))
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
	stopped := as[model.AgentStopped](t, run(t, p.gateway, model.StopAgent{Connection: 1, Block: started.Entry.Block}))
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
	stopped := as[model.AgentStopped](t, run(t, p.gateway, model.StopAgent{Connection: 1, Block: "55"}))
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
	pinned := false // the pin comes before the record, which this start is refused at
	inner := p.gateway.runTern
	p.gateway.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		pinned = pinned || args[0] == "keep-awake"
		return inner(ctx, args)
	}
	got := as[model.AgentStarted](t, run(t, p.gateway, p.startCmd(0)))
	if !pinned {
		t.Error("the agent was not pinned before its record was written")
	}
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
	other := startKata(t, "0.25.0")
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
		// The coordinator's entry is on the team's parent, as after a start.
		if _, err := UpdateAgents(h.agentsFile(), func(l []model.AgentEntry) []model.AgentEntry {
			for i := range l {
				if l[i].Block == original.CoordinatorBlock {
					l[i].IssueUID = parent
				}
			}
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
	b := startKata(t, "0.25.0")
	h.gateway.install("beta", newLocator(b.target()).locate, "", nil, 1)
	started := h.runCount()
	got := h.driveOn(h.gateway, 0)
	if !got.NotSent || h.runCount() != started {
		t.Fatalf("drive %+v, runs %d→%d, want it not sent and nothing started", got, started, h.runCount())
	}
}

func readPendingRemovals(path string) ([]model.PendingRemoval, error) {
	removals, _, err := ReadPending(path)
	return removals, err
}

// failing makes the daemon answer the instance read with an error, counting the reads, and (when issues is set) every read of an Issue.
func failing(k *kataServer, instance *atomic.Int32, issues *atomic.Bool) {
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case strings.HasSuffix(r.URL.Path, "/instance"):
			if instance != nil {
				instance.Add(1)
				http.Error(w, "no", http.StatusInternalServerError)
				return true
			}
		case issues != nil && issues.Load() && strings.Contains(r.URL.Path, "/issues/") && r.Method == http.MethodGet:
			http.Error(w, "no", http.StatusInternalServerError)
			return true
		}
		return false
	}
	k.intercept.Store(&hook)
}

func (p *daemonPair) restartedPane(t *testing.T) *Gateway {
	t.Helper()
	g := newGateway(t, newLocator(p.kata.target()))
	g.workerDirs = p.gateway.workerDirs
	g.runTern = p.gateway.runTern
	return g
}

// While the Pane cannot read its daemon's uid, what is tagged is held like another daemon's: the removal waits, and so does the hand-off
// a stop writes, both in agents.json. The read is asked again after a short while (not by every caller), and once it answers, a Pane
// that was restarted meanwhile runs both. A hand-off whose Issue cannot be read stays pending.
func TestAnUnreadableDaemonHoldsTaggedWritesAndAPaneRestartRunsThemOnceItIsKnown(t *testing.T) {
	p := newDaemonPair(t)
	started := p.start(t, model.AgentSplit)
	clock := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	p.gateway.now = func() time.Time { return clock }
	var instance atomic.Int32
	var issuesDown atomic.Bool
	failing(p.kata, &instance, &issuesDown)
	p.switchTo(p.kata, 1) // a client that has not read the uid yet
	stopped := as[model.AgentStopped](t, run(t, p.gateway, model.StopAgent{Connection: 1, Block: started.Entry.Block, HoldHandOff: true}))
	if stopped.Err != nil {
		t.Fatalf("stop: %+v", stopped)
	}
	if got := p.records(t); len(got) != 1 {
		t.Fatalf("records %+v, want the record kept while the daemon is unknown", got)
	}
	removals, handOffs, err := ReadPending(filepath.Join(p.state, AgentsFile))
	if err != nil || len(removals) != 1 || len(handOffs) != 1 || handOffs[0].DaemonUID != p.uidA || removals[0].DaemonUID != p.uidA {
		t.Fatalf("pending %+v, %+v (%v), want one removal and one hand-off for daemon A", removals, handOffs, err)
	}
	// Callers in the window ask nothing more.
	asked := instance.Load()
	for range 5 {
		p.gateway.currentDaemonUID(context.Background())
	}
	if got := instance.Load(); got != asked {
		t.Fatalf("%d more instance reads inside the retry window, want none", got-asked)
	}
	clock = clock.Add(instanceRetryAfter + time.Second)
	if p.gateway.currentDaemonUID(context.Background()); instance.Load() != asked+1 {
		t.Fatalf("the read was not asked again after the window: %d reads, had %d", instance.Load(), asked)
	}
	// The daemon answers again, but its Issues do not: the removal and the hand-off stay.
	failing(p.kata, nil, &issuesDown)
	issuesDown.Store(true)
	restarted := p.restartedPane(t)
	if done := as[model.AgentsReconciled](t, run(t, restarted, model.ReconcileAgents{Workspace: p.work})); done.Err == nil {
		t.Fatal("a reconcile whose Issue reads fail reported no error")
	}
	if removals, handOffs, _ := ReadPending(filepath.Join(p.state, AgentsFile)); len(removals) != 1 || len(handOffs) != 1 {
		t.Fatalf("pending %+v, %+v after a failed release, want both kept", removals, handOffs)
	}
	issuesDown.Store(false)
	if done := as[model.AgentsReconciled](t, run(t, restarted, model.ReconcileAgents{Workspace: p.work})); done.Err != nil {
		t.Fatalf("reconcile: %v", done.Err)
	}
	if removals, handOffs, _ := ReadPending(filepath.Join(p.state, AgentsFile)); len(removals) != 0 || len(handOffs) != 0 {
		t.Fatalf("pending %+v, %+v, want both done", removals, handOffs)
	}
	if got := p.records(t); len(got) != 0 {
		t.Fatalf("records %+v, want the removal run", got)
	}
	if v := (issueFixture{kata: p.kata}).issue(t, p.uid).Metadata[model.WorkAttentionKey]; v != model.WorkAttentionNeedsHuman {
		t.Fatalf("work.attention is %v, want the held hand-off written", v)
	}
}

// While the daemon is unknown nothing tagged is synced or adopted at a Pane start, and a team tagged with a daemon waits.
func TestAnUnreadableDaemonSyncsNoTaggedAgentAndAdoptsNone(t *testing.T) {
	p := newDaemonPair(t)
	tagged, untagged := p.entry("55", p.uidA, p.uid, p.project.ID), p.entry("56", "", p.uid, p.project.ID)
	tagged.PaneBlock, untagged.PaneBlock = "9", "9"
	p.seed(t, tagged)
	p.seed(t, untagged)
	failing(p.kata, new(atomic.Int32), nil)
	p.switchTo(p.kata, 1)
	got := map[string]string{}
	for _, e := range p.prune(t) {
		got[e.Block] = e.PaneBlock
	}
	if got["55"] != "9" || got["56"] != "7" {
		t.Fatalf("pane blocks %v, want the tagged agent left alone and the untagged one adopted", got)
	}
	if blocks := blocksOf(p.records(t)); len(blocks) != 1 || blocks[0] != p.hostID(t)+"/56" {
		t.Fatalf("records %v, want only the untagged agent's published", blocks)
	}
}

// A refresh with nothing to adopt sends the daemon no instance read.
func TestARefreshThatAdoptsNothingAsksTheDaemonNoInstanceRead(t *testing.T) {
	p := newDaemonPair(t)
	p.seed(t, p.entry("55", p.uidA, p.uid, p.project.ID)) // its Pane (7) is live: nothing to adopt
	var instance atomic.Int32
	failing(p.kata, &instance, nil)
	p.switchTo(p.kata, 1)
	got := as[model.AgentsRefreshed](t, run(t, p.gateway, model.RefreshAgents{PaneBlock: "7", Suspects: []string{"55"}}))
	if got.Err != nil || instance.Load() != 0 {
		t.Fatalf("refresh: %+v, %d instance reads, want none", got.Err, instance.Load())
	}
}

// The Pane start reads the uid on one connection and writes on that one: a switch landing after the read refuses the sync instead of
// sending A's agents to B.
func TestThePaneStartWritesOnTheConnectionItReadTheUidOn(t *testing.T) {
	p := newDaemonPair(t)
	p.seed(t, p.entry("55", p.uidA, p.bIssue, p.bProject.ID)) // an Issue B knows too, as a replica's does
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/instance") {
			p.switchTo(p.b, 1)
		}
		return false
	}
	p.kata.intercept.Store(&hook)
	p.switchTo(p.kata, 0)
	p.onB.watch(p.b)
	p.prune(t)
	if p.onB.writes.Load() != 0 || len(p.bRecords(t)) != 0 {
		t.Fatalf("the sync wrote %d times to B, which holds %v", p.onB.writes.Load(), p.bRecords(t))
	}
}

// An agent whose block went while the Pane was on B: the refresh drops its entry and holds the removal for A; the Pane on B writes
// nothing for it, and the removal runs when the Pane starts on A again.
func TestAnAgentThatExitedWhileThePaneWasOnAnotherDaemonHasItsRecordRemovedOnReturn(t *testing.T) {
	p := newDaemonPair(t)
	started := p.start(t, model.AgentSplit)
	p.live = []string{"7"} // its block is gone
	p.switchTo(p.b, 1)
	p.onB.writes.Store(0)
	if entries := p.prune(t); len(entries) != 0 {
		t.Fatalf("entries %+v, want the gone agent dropped", entries)
	}
	if p.onB.writes.Load() != 0 {
		t.Fatalf("daemon B was written %d times for an agent of A", p.onB.writes.Load())
	}
	removals, _ := readPendingRemovals(filepath.Join(p.state, AgentsFile))
	if len(removals) != 1 || removals[0].Block != started.Entry.Block || removals[0].DaemonUID != p.uidA {
		t.Fatalf("pending %+v, want the gone agent's removal for A", removals)
	}
	if got := p.records(t); len(got) != 1 {
		t.Fatalf("records %+v, want the record kept for now", got)
	}
	// A Pane that starts on A runs it (the Pane start, not only a switch).
	p.switchTo(p.kata, 2)
	p.prune(t)
	if got := p.records(t); len(got) != 0 {
		t.Fatalf("records %+v after the Pane start on A, want the removal run", got)
	}
	if left, _ := readPendingRemovals(filepath.Join(p.state, AgentsFile)); len(left) != 0 {
		t.Fatalf("pending %+v, want it dropped once done", left)
	}
}

// B shares A's Issues (a replica): the sync on B does not drop the record of an agent of A whose removal is held.
func TestTheSyncOnAReplicaLeavesTheRecordsOfAnotherDaemonsAgents(t *testing.T) {
	p := newDaemonPair(t)
	hostID := p.hostID(t)
	record := model.AgentRecord{Address: "dana/omp-77", Host: "laptop", HostID: hostID, Block: "77", Name: "omp", Actor: "dana", MessageFrom: []string{}}
	if _, err := p.b.target().Client.PatchIssueMetadataWithResponse(context.Background(), &g.PatchIssueMetadataRequestOptions{
		PathParams: &g.PatchIssueMetadataPath{ProjectID: p.bProject.ID, Ref: p.bIssue},
		Body:       &g.PatchIssueMetadataBody{Actor: new("tester"), Patch: map[string]any{model.AgentRecordKey(hostID, "77"): record}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := p.gateway.holdRemovals([]model.PendingRemoval{{DaemonUID: p.uidA, ProjectID: p.bProject.ID, IssueUID: p.bIssue, Block: "77", Address: record.Address}}); err != nil {
		t.Fatal(err)
	}
	p.switchTo(p.b, 1)
	p.prune(t)
	if got := p.bRecords(t); len(got) != 1 {
		t.Fatalf("B's records %v, want the record of A's agent left", got)
	}
}

// A pending removal is one per daemon, block and Issue; a list that cannot be kept is an error the caller sees.
func TestPendingRemovalsAreKeyedByDaemonBlockAndIssueAndAFailedKeepIsAnError(t *testing.T) {
	g, dirs := agentGateway(t)
	same := model.PendingRemoval{DaemonUID: "A", ProjectID: 3, IssueUID: "u1", Block: "5"}
	other := same
	other.IssueUID = "u2"
	if err := g.holdRemovals([]model.PendingRemoval{same, same, other}); err != nil {
		t.Fatal(err)
	}
	if got, _ := readPendingRemovals(filepath.Join(dirs.State, AgentsFile)); len(got) != 2 {
		t.Fatalf("pending %+v, want two: the same removal kept once, another Issue's apart", got)
	}
	writeAgentFile(t, filepath.Join(dirs.State, AgentsFile), "{broken")
	if err := g.holdRemovals([]model.PendingRemoval{same}); err == nil {
		t.Fatal("a removal that could not be kept returned no error")
	}
}

// A rewrite of agents.json keeps the fields this binary does not know: an entry's, the document's, and the pending lists.
func TestRewritingAgentsJSONKeepsWhatABinaryDoesNotKnow(t *testing.T) {
	path := filepath.Join(t.TempDir(), AgentsFile)
	writeAgentFile(t, path, `{"agents":[{"issue_uid":"u1","issue_ref":"demo#ab12","block":"1","started_at":"2026-12-01T09:00:00Z","prompt_file":"","pane_block":"7","background":false,"open":false,"future_entry_field":{"a":[1,2]}}],`+
		`"pending_removals":[{"daemon_uid":"A","project_id":3,"issue_uid":"u1","block":"9"}],"future_document_field":"kept"}`)
	if _, err := UpdateAgents(path, func(l []model.AgentEntry) []model.AgentEntry { l[0].Open = true; return l }); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"future_entry_field"`, `"future_document_field"`, `"pending_removals"`, `"open": true`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("the rewrite lost %s:\n%s", want, raw)
		}
	}
}

// A clear asked on a connection the Pane has left is not sent.
func TestAClearOfAnAddressAskedOnAnOlderConnectionIsNotSent(t *testing.T) {
	p := newDaemonPair(t)
	p.switchTo(p.b, 1)
	got := as[model.AgentAddressCleared](t, run(t, p.gateway, model.ClearAgentAddress{Connection: 0, Workspace: p.work, ProjectID: p.project.ID, UID: p.uid, Actor: "dana", Block: "5", Address: "dana/omp-5"}))
	if !got.NotSent || got.Connection != 0 || p.onB.writes.Load() != 0 {
		t.Fatalf("answer %+v, %d writes to B, want it not sent", got, p.onB.writes.Load())
	}
}

// A start that the Pane's switch refuses leaves no work.branch behind on the Issue it was refused for: the record is published first,
// the branch after, so a switch that lands as the branch is written either refuses nothing (the agent is the old daemon's, whole) or
// refuses before anything was written.
func TestAStartRefusedForASwitchLeavesNoBranchOnTheIssue(t *testing.T) {
	f := branchFixture(t)
	b := startKata(t, "0.25.0")
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			if bytes.Contains(body, []byte(model.WorkBranchKey)) {
				f.gateway.install("beta", newLocator(b.target()).locate, "", nil, 1)
			}
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	got := as[model.AgentStarted](t, run(t, f.gateway, model.StartAgent{Connection: 0, Placement: model.AgentSplit, IssueUID: f.uid, IssueRef: "demo#ab12", IssueTitle: "Agent at work",
		ProjectID: f.project.ID, ProjectName: "demo", Workspace: f.work, PaneBlock: "7", Actor: "dana", Worktree: true}))
	_, branch := (issueFixture{kata: f.kata}).issue(t, f.uid).Metadata[model.WorkBranchKey]
	if got.NotSent && branch {
		t.Fatalf("a refused start left work.branch on the Issue: %+v", got)
	}
	if !got.NotSent && (got.Err != nil || !branch) {
		t.Fatalf("start %+v, branch written %v, want the agent whole on its own daemon", got, branch)
	}
}

// A refused end message is named as the end message of its team.
func TestADriveRefusedAtTheEndMessageNamesIt(t *testing.T) {
	h := newTeamHost(t, 1)
	h.startTeam(1)
	h.setState(model.TeamEnding)
	b := startKata(t, "0.25.0")
	// A client that has not read the uid yet: the switch lands as the drive reads it, before the end message is written.
	h.gateway.install("", newLocator(h.kata.target()).locate, "", nil, 0)
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/instance") {
			h.gateway.install("beta", newLocator(b.target()).locate, "", nil, 1)
		}
		return false
	}
	h.kata.intercept.Store(&hook)
	got := h.driveOn(h.gateway, 0)
	if !got.NotSent || got.Refused != "the end message of team demo#parent" {
		t.Fatalf("drive %+v, want the end message named as refused", got)
	}
}

// A team tagged with a daemon waits while the Pane cannot read its own daemon's uid.
func TestATaggedTeamWaitsWhileTheDaemonIsUnknown(t *testing.T) {
	h := newTeamHost(t, 2)
	if got := h.startTeam(2); got.Err != nil || got.Entry.DaemonUID == "" {
		t.Fatalf("team %+v", got)
	}
	failing(h.kata, new(atomic.Int32), nil)
	h.gateway.install("", newLocator(h.kata.target()).locate, "", nil, 1)
	started := h.runCount()
	if got := h.driveOn(h.gateway, 1); len(got.Started) != 0 || h.runCount() != started {
		t.Fatalf("a drive with an unknown daemon started %+v", got.Started)
	}
}

func (p *daemonPair) doc(t *testing.T) agentsDoc {
	t.Helper()
	doc, err := readJSONDoc[agentsDoc](filepath.Join(p.state, AgentsFile))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// The Gateway keeps a stop's hand-off exactly when the Pane asks it to: it never decides on its own, so the hand-off is neither lost
// (the Pane thinks the Gateway holds it) nor written twice.
func TestAStopHoldsTheHandOffOnlyWhenAskedTo(t *testing.T) {
	for _, hold := range []bool{false, true} {
		p := newDaemonPair(t)
		started := p.start(t, model.AgentSplit)
		p.switchTo(p.b, 1)
		stopped := as[model.AgentStopped](t, run(t, p.gateway, model.StopAgent{Connection: 1, Block: started.Entry.Block, HoldHandOff: hold}))
		if stopped.Err != nil || stopped.HoldHandOff != hold {
			t.Fatalf("hold %v: %+v", hold, stopped)
		}
		if got := len(p.doc(t).HandOffs); got != map[bool]int{false: 0, true: 1}[hold] {
			t.Errorf("hold %v: %d hand-offs kept", hold, got)
		}
		if hold && p.doc(t).HandOffs[0].StoppedAt.IsZero() {
			t.Error("the kept hand-off does not say when the agent was stopped")
		}
	}
}

// The uid read that failed at the Pane's connect is asked again, and answered once the daemon does.
func TestReadDaemonUIDHealsWhenTheDaemonAnswers(t *testing.T) {
	p := newDaemonPair(t)
	clock := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	p.gateway.now = func() time.Time { return clock }
	var instance atomic.Int32
	failing(p.kata, &instance, nil)
	p.switchTo(p.kata, 1)
	if got := as[model.DaemonUIDRead](t, run(t, p.gateway, model.ReadDaemonUID{Connection: 1, Workspace: p.work})); got.UID != "" || got.Connection != 1 {
		t.Fatalf("answer %+v while the daemon does not say", got)
	}
	failing(p.kata, nil, nil)
	clock = clock.Add(instanceRetryAfter + time.Second)
	if got := as[model.DaemonUIDRead](t, run(t, p.gateway, model.ReadDaemonUID{Connection: 1, Workspace: p.work})); got.UID != p.uidA {
		t.Fatalf("answer %+v after it heals, want uid %q", got, p.uidA)
	}
}

// A held hand-off is dropped, not written, when an agent started on the Issue since the stop, or an agent's record on it shows one works there.
func TestAHeldHandOffIsDroppedWhenAnAgentWorksOnTheIssueAgain(t *testing.T) {
	stoppedAt := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for name, setup := range map[string]func(p *daemonPair){
		"an agent started since": func(p *daemonPair) {
			e := p.entry("60", p.uidA, p.uid, p.project.ID)
			e.StartedAt = stoppedAt.Add(time.Hour)
			p.seed(t, e)
		},
		"a record of another host's agent": func(p *daemonPair) {
			p.put(t, model.AgentRecord{Address: "dana/omp-70", Host: "desk", HostID: "feed0001", Block: "70", Name: "omp", Actor: "dana", MessageFrom: []string{}})
		},
	} {
		p := newDaemonPair(t)
		setup(p)
		if err := p.gateway.holdHandOff(model.PendingHandOff{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Block: "59", Actor: "dana", StoppedAt: stoppedAt}); err != nil {
			t.Fatal(err)
		}
		if done := as[model.AgentsReconciled](t, run(t, p.gateway, model.ReconcileAgents{Workspace: p.work})); done.Err != nil {
			t.Fatalf("%s: %v", name, done.Err)
		}
		if v := (issueFixture{kata: p.kata}).issue(t, p.uid).Metadata[model.WorkAttentionKey]; v != nil {
			t.Errorf("%s: work.attention is %v, want no hand-off written", name, v)
		}
		if left := p.doc(t).HandOffs; len(left) != 0 {
			t.Errorf("%s: %+v left, want the stale hand-off dropped", name, left)
		}
	}
}

// Two Panes running what is held for a daemon run each item once: what one has taken, the other does not see. The second Pane runs
// while the first reads the Issue for its hand-off.
func TestTwoPanesRunWhatIsHeldOnce(t *testing.T) {
	p := newDaemonPair(t)
	started := p.start(t, model.AgentSplit)
	p.switchTo(p.b, 1)
	run(t, p.gateway, model.StopAgent{Connection: 1, Block: started.Entry.Block, HoldHandOff: true})
	p.switchTo(p.kata, 2)
	second := p.restartedPane(t)
	var handOffs atomic.Int32
	var inner atomic.Bool
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet && strings.Contains(r.URL.Path, "metadata") {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			if bytes.Contains(body, []byte(model.WorkAttentionKey)) {
				handOffs.Add(1)
			}
		}
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/issues/") && inner.CompareAndSwap(false, true) {
			run(t, second, model.ReconcileAgents{Workspace: p.work})
		}
		return false
	}
	p.kata.intercept.Store(&hook)
	if done := as[model.AgentsReconciled](t, run(t, p.gateway, model.ReconcileAgents{Connection: 2, Workspace: p.work})); done.Err != nil {
		t.Fatal(done.Err)
	}
	if got := handOffs.Load(); got != 1 {
		t.Fatalf("the hand-off was written %d times, want once", got)
	}
}

// A held item that fails is put back for the next time; one the daemon says is gone is dropped.
func TestAHeldItemThatFailsIsPutBack(t *testing.T) {
	p := newDaemonPair(t)
	if err := p.gateway.holdBranch(model.PendingBranch{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Actor: "dana", Branch: "omp/ab12-x"}); err != nil {
		t.Fatal(err)
	}
	down := true
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if down && r.Method != http.MethodGet && !strings.HasSuffix(r.URL.Path, "/instance") {
			http.Error(w, "no", http.StatusInternalServerError)
			return true
		}
		return false
	}
	p.kata.intercept.Store(&hook)
	if done := as[model.AgentsReconciled](t, run(t, p.gateway, model.ReconcileAgents{Workspace: p.work})); done.Err == nil {
		t.Fatal("a failed release reported no error")
	}
	if got := p.doc(t).Branches; len(got) != 1 {
		t.Fatalf("branches %+v, want the failed one put back", got)
	}
	down = false
	run(t, p.gateway, model.ReconcileAgents{Workspace: p.work})
	if v := (issueFixture{kata: p.kata}).issue(t, p.uid).Metadata[model.WorkBranchKey]; v != "omp/ab12-x" || len(p.doc(t).Branches) != 0 {
		t.Fatalf("work.branch %v, branches %+v, want it written and dropped", v, p.doc(t).Branches)
	}
}

// An agent that went while the Pane was on another daemon is held with its entry, and comes back as an exit when a Pane is on its
// daemon: at a switch, or at a Pane start.
func TestHeldExitsComeBackAtASwitchAndAtAPaneStart(t *testing.T) {
	for _, atStart := range []bool{false, true} {
		p := newDaemonPair(t)
		started := p.start(t, model.AgentSplit)
		p.live = []string{"7"}
		p.switchTo(p.b, 1)
		p.prune(t)
		if got := p.doc(t).Exits; len(got) != 1 || got[0].Entry.Block != started.Entry.Block {
			t.Fatalf("exits %+v, want the gone agent held", got)
		}
		p.switchTo(p.kata, 2)
		var exited []model.AgentEntry
		if atStart {
			exited = as[model.AgentsPruned](t, run(t, p.gateway, model.PruneAgents{Workspace: p.work, PaneBlock: "7"})).Exited
		} else {
			exited = as[model.AgentsReconciled](t, run(t, p.gateway, model.ReconcileAgents{Connection: 2, Workspace: p.work, PaneBlock: "7"})).Exited
		}
		if len(exited) != 1 || exited[0].Block != started.Entry.Block || len(p.doc(t).Exits) != 1 {
			t.Fatalf("atStart %v: exited %+v, held %+v, want the exit handed back and kept, claimed, until the Pane confirms it", atStart, exited, p.doc(t).Exits)
		}
		if confirmed := as[model.ExitsConfirmed](t, run(t, p.gateway, model.ConfirmExits{Exits: exited})); confirmed.Err != nil || len(p.doc(t).Exits) != 0 {
			t.Fatalf("atStart %v: confirmed %+v, held %+v, want the exit gone once confirmed", atStart, confirmed, p.doc(t).Exits)
		}
	}
}

// What a quitting Pane held for a daemon is cleared when a Pane is on it again.
func TestAHeldClearRunsWhenThePaneIsBackOnItsDaemon(t *testing.T) {
	p := newDaemonPair(t)
	raised := as[model.AgentAttentionWritten](t, run(t, p.gateway, model.RaiseAgentAttention{Workspace: p.work, ProjectID: p.project.ID, UID: p.uid, Actor: "dana", Address: "dana", Message: "which table?"}))
	if raised.Err != nil {
		t.Fatal(raised.Err)
	}
	slot := func() any {
		return (issueFixture{kata: p.kata}).issue(t, p.uid).Metadata[model.NotificationKey("dana")]
	}
	if slot() == nil {
		t.Fatal("the raise left no slot")
	}
	held := as[model.AgentClearsHeld](t, run(t, p.gateway, model.HoldAgentClears{Clears: []model.PendingClear{{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Actor: "dana", From: raised.From, Address: "dana", Messages: []string{"which table?"}}}}))
	if held.Err != nil || len(p.doc(t).Clears) != 1 {
		t.Fatalf("held %+v, %+v", held, p.doc(t).Clears)
	}
	run(t, p.gateway, model.ReconcileAgents{Workspace: p.work})
	if slot() != nil || len(p.doc(t).Clears) != 0 {
		t.Fatalf("slot %v, clears %+v, want it cleared and dropped", slot(), p.doc(t).Clears)
	}
}

// The held items keep the fields this binary does not know.
func TestPendingItemsKeepUnknownFields(t *testing.T) {
	raw := `{"pending_removals":[{"daemon_uid":"A","block":"1","future":1}],"pending_handoffs":[{"daemon_uid":"A","block":"1","future":2}],` +
		`"pending_clears":[{"daemon_uid":"A","future":3}],"pending_branches":[{"daemon_uid":"A","future":4}]}`
	var doc agentsDoc
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"future":1`, `"future":2`, `"future":3`, `"future":4`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("a rewrite lost %s: %s", want, out)
		}
	}
}

// A describe whose instance read failed is not followed by another read at once: the Gateway would otherwise read what the Pane
// did not, and the two would disagree about which daemon the agents belong to.
func TestADescribeThatFailedIsNotFollowedByAnotherInstanceRead(t *testing.T) {
	p := newDaemonPair(t)
	var instance atomic.Int32
	failing(p.kata, &instance, nil)
	p.switchTo(p.kata, 1)
	c, err := p.gateway.client(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.describe(context.Background()); got.UID != "" || instance.Load() != 1 {
		t.Fatalf("describe %+v after %d reads", got, instance.Load())
	}
	for range 3 {
		p.gateway.currentDaemonUID(context.Background())
	}
	if got := instance.Load(); got != 1 {
		t.Fatalf("%d instance reads, want the one describe made", got)
	}
}

// Stop is pressed, the Pane switches while the block closes: the Gateway sees the connection left at the kata part and keeps the hand-off
// for the agent's daemon though the Pane asked for none held; the answer carries the connection it was asked on.
func TestAStopThatStraddlesASwitchHoldsTheHandOff(t *testing.T) {
	p := newDaemonPair(t)
	started := p.start(t, model.AgentSplit)
	inner := p.gateway.runTern
	p.gateway.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		out, err := inner(ctx, args)
		if args[0] == "close" {
			p.switchTo(p.b, 1)
		}
		return out, err
	}
	stopped := as[model.AgentStopped](t, run(t, p.gateway, model.StopAgent{Connection: 0, Block: started.Entry.Block}))
	if stopped.Err != nil || stopped.Connection != 0 || !stopped.HoldHandOff {
		t.Fatalf("stopped %+v, want the hand-off kept and the connection echoed", stopped)
	}
	if got := p.doc(t).HandOffs; len(got) != 1 || got[0].DaemonUID != p.uidA {
		t.Fatalf("hand-offs %+v, want one for daemon A", got)
	}
	if got := p.onB.writes.Load(); got != 0 {
		t.Fatalf("daemon B was written %d times", got)
	}
}

// A held hand-off is dropped for an agent started at the second of the stop, but not for this host's own record of a block with no entry.
func TestAHandOffSkipIsPreciseAboutLiveAgents(t *testing.T) {
	stoppedAt := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	p := newDaemonPair(t)
	e := p.entry("60", p.uidA, p.uid, p.project.ID)
	e.StartedAt = stoppedAt // the same second
	p.seed(t, e)
	hold := func(p *daemonPair) {
		if err := p.gateway.holdHandOff(model.PendingHandOff{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Block: "59", Actor: "dana", StoppedAt: stoppedAt}); err != nil {
			t.Fatal(err)
		}
	}
	hold(p)
	run(t, p.gateway, model.ReconcileAgents{Workspace: p.work})
	if v := (issueFixture{kata: p.kata}).issue(t, p.uid).Metadata[model.WorkAttentionKey]; v != nil {
		t.Errorf("an agent started in the second of the stop did not stop the hand-off: %v", v)
	}
	q := newDaemonPair(t)
	// This host's own record of a block agents.json does not hold is no live agent: the hand-off goes.
	q.put(t, model.AgentRecord{Address: "dana/omp-80", Host: "laptop", HostID: q.hostID(t), Block: "80", Name: "omp", Actor: "dana", MessageFrom: []string{}})
	hold(q)
	run(t, q.gateway, model.ReconcileAgents{Workspace: q.work})
	if v := (issueFixture{kata: q.kata}).issue(t, q.uid).Metadata[model.WorkAttentionKey]; v != model.WorkAttentionNeedsHuman {
		t.Errorf("work.attention is %v, want the hand-off written past a record with no live agent", v)
	}
}

// A kept item stays in the list, claimed. A Pane takes it over once its claimer's block is no longer live, not before.
func TestAClaimedItemIsTakenOverOnlyOnceItsClaimerIsGone(t *testing.T) {
	for _, claimer := range []string{"99", "7"} { // block 99 is not listed by tern; block 7 is
		p := newDaemonPair(t)
		removal := model.PendingRemoval{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Block: "31", Address: "dana/omp-31"}
		removal.ClaimedBy, removal.ClaimedAt = claimer, time.Now()
		if err := p.gateway.holdRemovals([]model.PendingRemoval{removal}); err != nil {
			t.Fatal(err)
		}
		other := p.restartedPane(t)
		run(t, other, model.ReconcileAgents{Workspace: p.work, PaneBlock: "8"})
		left := p.doc(t).Pending
		if gone := claimer == "99"; gone && len(left) != 0 || !gone && (len(left) != 1 || left[0].ClaimedBy != claimer) {
			t.Errorf("claimer %s: pending %+v after another Pane ran", claimer, left)
		}
	}
	p := newDaemonPair(t)
	old := model.PendingRemoval{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Block: "31"}
	old.ClaimedBy, old.ClaimedAt = "7", time.Now().Add(-model.ClaimExpiry-time.Minute)
	if err := p.gateway.holdRemovals([]model.PendingRemoval{old}); err != nil {
		t.Fatal(err)
	}
	run(t, p.restartedPane(t), model.ReconcileAgents{Workspace: p.work, PaneBlock: "8"})
	if left := p.doc(t).Pending; len(left) != 0 {
		t.Errorf("an expired claim was not taken over: %+v", left)
	}
}

// An agent that went while the Pane was on another daemon is always kept for its daemon, whichever Pane removed it: Pane 7 prunes it on B
// while its starting Pane 9 is live, 9 restarts (as block 11) before it is back on A, and the exit is still raised by the new Pane.
func TestAnExitSurvivesAnotherPanesPruneAndTheStartingPanesRestart(t *testing.T) {
	p := newDaemonPair(t)
	e := p.entry("55", p.uidA, p.uid, p.project.ID)
	e.PaneBlock = "9"
	p.seed(t, e)
	p.live = []string{"7", "9"} // the agent's own block 55 is gone; its starting Pane 9 is live
	p.switchTo(p.b, 1)
	if got := as[model.AgentsPruned](t, run(t, p.gateway, model.PruneAgents{Workspace: p.work, PaneBlock: "7"})); got.Err != nil {
		t.Fatal(got.Err)
	}
	if n := len(p.doc(t).Exits); n != 1 {
		t.Fatalf("%d exits kept, want the pruned agent's exit kept though its Pane is live", n)
	}
	// Pane 7, the pruner, does not take it: the starting Pane (or one that replaces it) does.
	p.switchTo(p.kata, 2)
	if got := as[model.AgentsReconciled](t, run(t, p.gateway, model.ReconcileAgents{Connection: 2, Workspace: p.work, PaneBlock: "7"})); len(got.Exited) != 0 {
		t.Fatalf("a Pane that did not start the agent, while its starter is live, was handed %+v", got.Exited)
	}
	p.live = []string{"7", "11"} // Pane 9 was restarted as 11
	restarted := p.restartedPane(t)
	got := as[model.AgentsReconciled](t, run(t, restarted, model.ReconcileAgents{Workspace: p.work, PaneBlock: "11"}))
	if len(got.Exited) != 1 || got.Exited[0].Block != "55" {
		t.Fatalf("the restarted Pane was handed %+v, want the exit", got.Exited)
	}
}

// Clears are one per request: another request of the Issue is kept beside, the same one once.
func TestHeldClearsAreKeyedByRequest(t *testing.T) {
	p := newDaemonPair(t)
	one := model.PendingClear{DaemonUID: p.uidA, IssueUID: "u1", Address: "dana", Messages: []string{"a"}}
	two := one
	two.Messages = []string{"b"}
	run(t, p.gateway, model.HoldAgentClears{Clears: []model.PendingClear{one, two, one}})
	run(t, p.gateway, model.HoldAgentClears{Clears: []model.PendingClear{one}})
	if got := p.doc(t).Clears; len(got) != 2 {
		t.Fatalf("clears %+v, want one per request", got)
	}
}

// A held branch is written only while the Issue still holds the value it had when it was kept.
func TestAHeldBranchIsWrittenOnlyIfTheIssueIsUnchanged(t *testing.T) {
	for _, current := range []string{"", "someone/else"} {
		p := newDaemonPair(t)
		if current != "" {
			if err := p.patchBranch(current); err != nil {
				t.Fatal(err)
			}
		}
		if err := p.gateway.holdBranch(model.PendingBranch{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Actor: "dana", Branch: "omp/ab12-x", Was: ""}); err != nil {
			t.Fatal(err)
		}
		run(t, p.gateway, model.ReconcileAgents{Workspace: p.work})
		got, _ := (issueFixture{kata: p.kata}).issue(t, p.uid).Metadata[model.WorkBranchKey].(string)
		if want := map[string]string{"": "omp/ab12-x", "someone/else": "someone/else"}[current]; got != want || len(p.doc(t).Branches) != 0 {
			t.Errorf("Issue held %q: work.branch %q, branches %+v, want %q and the item done", current, got, p.doc(t).Branches, want)
		}
	}
}

func (p *daemonPair) patchBranch(branch string) error {
	_, err := p.kata.target().Client.PatchIssueMetadataWithResponse(context.Background(), &g.PatchIssueMetadataRequestOptions{
		PathParams: &g.PatchIssueMetadataPath{ProjectID: p.project.ID, Ref: p.uid},
		Body:       &g.PatchIssueMetadataBody{Actor: new("tester"), Patch: map[string]any{model.WorkBranchKey: branch}},
	})
	return err
}

// A branch the daemon fails to take (a 5xx) is kept for it; the note is gone.
func TestABranchThatFailedOnTheDaemonIsKept(t *testing.T) {
	f := branchFixture(t)
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			if bytes.Contains(body, []byte(model.WorkBranchKey)) {
				http.Error(w, "no", http.StatusInternalServerError)
				return true
			}
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	got := f.shiftStart(t, "", f.project.ID)
	if got.Err != nil || strings.Contains(got.Note, "cannot record its branch") || !strings.Contains(got.Note, "could not record its branch yet; it is written when the daemon answers") {
		t.Fatalf("start %+v, want the note that the branch is written when the daemon answers", got)
	}
	doc, err := readJSONDoc[agentsDoc](filepath.Join(f.state, AgentsFile))
	if err != nil || len(doc.Branches) != 1 || doc.Branches[0].Was != "" || doc.Branches[0].Branch != got.Entry.Branch {
		t.Fatalf("branches %+v (%v), want the branch kept with the value the Issue held", doc.Branches, err)
	}
}

// A removal the daemon answers is gone counts as removed.
func TestARemovalOfAnIssueTheDaemonLacksIsDropped(t *testing.T) {
	p := newDaemonPair(t)
	if err := p.gateway.holdRemovals([]model.PendingRemoval{{DaemonUID: p.uidA, ProjectID: p.project.ID + 1000, IssueUID: p.uid, Block: "31", Address: "dana/omp-31"}}); err != nil {
		t.Fatal(err)
	}
	if done := as[model.AgentsReconciled](t, run(t, p.gateway, model.ReconcileAgents{Workspace: p.work})); done.Err != nil || len(p.doc(t).Pending) != 0 {
		t.Fatalf("reconcile %+v, pending %+v, want the removal counted done", done, p.doc(t).Pending)
	}
}

// A held branch is written as one guarded write: an Issue whose branch is set between the read and the write is left, and the item is done.
func TestAHeldBranchLosesARaceToSomeonesOwn(t *testing.T) {
	p := newDaemonPair(t)
	if err := p.gateway.holdBranch(model.PendingBranch{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Actor: "dana", Branch: "omp/ab12-x"}); err != nil {
		t.Fatal(err)
	}
	var raced atomic.Bool
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet && raced.CompareAndSwap(false, true) {
			_ = p.patchBranch("someone/else") // lands after the Pane's read, before its write
		}
		return false
	}
	p.kata.intercept.Store(&hook)
	if done := as[model.AgentsReconciled](t, run(t, p.gateway, model.ReconcileAgents{Workspace: p.work})); done.Err != nil {
		t.Fatalf("reconcile: %v", done.Err)
	}
	if got, _ := (issueFixture{kata: p.kata}).issue(t, p.uid).Metadata[model.WorkBranchKey].(string); got != "someone/else" || len(p.doc(t).Branches) != 0 {
		t.Fatalf("work.branch %q, branches %+v, want the other branch kept and the item dropped", got, p.doc(t).Branches)
	}
}

// A branch held beside a claimed one for the same Issue is added, not written over it, so the claimer's finish does not remove it.
func TestAHeldBranchIsAddedBesideAClaimedOne(t *testing.T) {
	p := newDaemonPair(t)
	claimed := model.PendingBranch{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Branch: "omp/one"}
	claimed.ClaimedBy, claimed.ClaimedAt = "7", time.Now()
	if err := p.gateway.holdBranch(claimed); err != nil {
		t.Fatal(err)
	}
	if err := p.gateway.holdBranch(model.PendingBranch{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Branch: "omp/two"}); err != nil {
		t.Fatal(err)
	}
	if got := p.doc(t).Branches; len(got) != 2 || got[0].Branch != "omp/one" || !got[0].Claimed() {
		t.Fatalf("branches %+v, want the claimed one kept and the new one added", got)
	}
	if err := p.gateway.finishPending(filepath.Join(p.state, AgentsFile), "7", pendingWork{branches: []model.PendingBranch{claimed}}, pendingWork{}); err != nil {
		t.Fatal(err)
	}
	if got := p.doc(t).Branches; len(got) != 1 || got[0].Branch != "omp/two" {
		t.Fatalf("branches %+v after the claimer finished, want the new one left", got)
	}
}

// The held-only retry runs what is kept and publishes nothing: a Pane that stays on one daemon gets its held branch written soon.
func TestAHeldOnlyReconcileRunsWhatIsKeptAndPublishesNothing(t *testing.T) {
	p := newDaemonPair(t)
	p.seed(t, p.entry("55", p.uidA, p.uid, p.project.ID)) // a live agent with no record yet
	if err := p.gateway.holdBranch(model.PendingBranch{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Actor: "dana", Branch: "omp/ab12-x"}); err != nil {
		t.Fatal(err)
	}
	run(t, p.gateway, model.ReconcileAgents{Workspace: p.work, HeldOnly: true})
	if got, _ := (issueFixture{kata: p.kata}).issue(t, p.uid).Metadata[model.WorkBranchKey].(string); got != "omp/ab12-x" {
		t.Errorf("work.branch %q, want the held branch written", got)
	}
	if got := p.records(t); len(got) != 0 {
		t.Errorf("records %+v, want none published by a held-only run", got)
	}
}

// Nothing kept for the daemon costs Tern a listing.
func TestRunningNothingHeldAsksTernNothing(t *testing.T) {
	p := newDaemonPair(t)
	var asked atomic.Int32
	inner := p.gateway.runTern
	p.gateway.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		asked.Add(1)
		return inner(ctx, args)
	}
	run(t, p.gateway, model.ReconcileAgents{Workspace: p.work, HeldOnly: true})
	if asked.Load() != 0 {
		t.Fatalf("tern was asked %d times with nothing kept", asked.Load())
	}
}

// Removing an agent's record asks Tern nothing: a Pane on one daemon pays no `tern ls` for it.
func TestRemovingRecordsAsksTernNothing(t *testing.T) {
	p := newDaemonPair(t)
	var asked atomic.Int32
	inner := p.gateway.runTern
	p.gateway.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		asked.Add(1)
		return inner(ctx, args)
	}
	own, other := p.entry("55", "", p.uid, p.project.ID), p.entry("56", p.uidB, p.uid, p.project.ID)
	if err := p.gateway.removeAgentRecordsOf(context.Background(), []model.AgentEntry{own, other}); err != nil {
		t.Fatal(err)
	}
	if asked.Load() != 0 {
		t.Fatalf("tern was asked %d times to remove records", asked.Load())
	}
}

// The Pane's read of an agent's Issue goes to the daemon it was asked on, and says when the daemon answers it is not there.
func TestReadAgentIssueSaysGoneAndIsNotSentAfterASwitch(t *testing.T) {
	p := newDaemonPair(t)
	got := as[model.AgentIssueRead](t, run(t, p.gateway, model.ReadAgentIssue{Workspace: p.work, ProjectID: p.project.ID + 1000, UID: p.uid}))
	if got.Err == nil || !got.Gone {
		t.Fatalf("read %+v, want it gone", got)
	}
	if open := as[model.AgentIssueRead](t, run(t, p.gateway, model.ReadAgentIssue{Workspace: p.work, ProjectID: p.project.ID, UID: p.uid})); open.Err != nil || open.Status != "open" || open.Gone {
		t.Fatalf("read %+v, want the open Issue", open)
	}
	p.switchTo(p.b, 1)
	stale := as[model.AgentIssueRead](t, run(t, p.gateway, model.ReadAgentIssue{Connection: 0, Workspace: p.work, ProjectID: p.project.ID, UID: p.uid}))
	if !stale.NotSent || stale.Gone || stale.Connection != 0 || p.onB.reads.Load() != 0 {
		t.Fatalf("read %+v, %d reads of B, want it refused", stale, p.onB.reads.Load())
	}
}

// The exit is kept by the write that drops the entry, so there is no moment after the entry is gone when a confirmation would not find it:
// the first request to the daemon after the write (the Pane start's sync) is such a moment, and nothing is handed back after it.
func TestAnExitConfirmedRightAfterTheEntryIsDroppedIsNotHandedBack(t *testing.T) {
	p := newDaemonPair(t)
	e := p.entry("55", p.uidA, p.uid, p.project.ID)
	e.PaneBlock = "9"
	p.seed(t, e)
	p.live = []string{"7", "9"}
	p.switchTo(p.b, 1)
	heldMidRetire := -1
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/instance") && !strings.HasSuffix(r.URL.Path, "/ping") && !strings.HasSuffix(r.URL.Path, "/health") {
			if heldMidRetire < 0 {
				heldMidRetire = len(p.doc(t).Exits)
			}
			run(t, p.gateway, model.ConfirmExits{Exits: []model.AgentEntry{e}}) // the starting Pane's confirmation, mid-retire
		}
		return false
	}
	p.b.intercept.Store(&hook)
	if got := as[model.AgentsPruned](t, run(t, p.gateway, model.PruneAgents{Workspace: p.work, PaneBlock: "7"})); got.Err != nil {
		t.Fatal(got.Err)
	}
	if heldMidRetire != 1 {
		t.Fatalf("%d exits were kept when the starting Pane confirmed, want the one the dropping write kept", heldMidRetire)
	}
	if left := p.doc(t).Exits; len(left) != 0 {
		t.Fatalf("exits %+v kept after the starting Pane confirmed them", left)
	}
}

// Held items older than 30 days are dropped when the list is read, and left out of what `agents` lists.
func TestOldHeldItemsAreDropped(t *testing.T) {
	p := newDaemonPair(t)
	old, fresh := time.Now().Add(-model.HeldExpiry-time.Hour), time.Now()
	doc := agentsDoc{Pending: []model.PendingRemoval{{DaemonUID: "A", Block: "1", HeldAt: old}, {DaemonUID: "A", Block: "2", HeldAt: fresh}, {DaemonUID: "A", Block: "3"}}}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	writeAgentFile(t, filepath.Join(p.state, AgentsFile), string(raw))
	pending, err := p.gateway.ReadPendingWrites()
	if err != nil || len(pending.Removals) != 2 {
		t.Fatalf("listed %+v (%v), want the 30-day-old one dropped and the undated one kept", pending.Removals, err)
	}
	if err := p.gateway.holdRemovals([]model.PendingRemoval{{DaemonUID: "A", Block: "4"}}); err != nil {
		t.Fatal(err)
	}
	for _, r := range p.doc(t).Pending {
		if r.Block == "1" {
			t.Fatal("the stale item stayed in the file after a write")
		}
	}
}

// A held branch the daemon refuses with a 4xx is dropped (one with no actor is such a refusal: kata requires an actor, as patchRecords
// finds too); one with an actor is written; and a run with nothing to take leaves the file as it is.
func TestHeldBranchesDropOn4xxWriteWithoutAnActorAndAnIdleRunWritesNothing(t *testing.T) {
	p := newDaemonPair(t)
	if err := p.gateway.holdBranch(model.PendingBranch{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Actor: "dana", Branch: "omp/ab12-x"}); err != nil {
		t.Fatal(err)
	}
	run(t, p.gateway, model.ReconcileAgents{Workspace: p.work})
	if got, _ := (issueFixture{kata: p.kata}).issue(t, p.uid).Metadata[model.WorkBranchKey].(string); got != "omp/ab12-x" || len(p.doc(t).Branches) != 0 {
		t.Fatalf("work.branch %q, items %+v, want the branch written", got, p.doc(t).Branches)
	}
	n := newDaemonPair(t)
	if err := n.gateway.holdBranch(model.PendingBranch{DaemonUID: n.uidA, ProjectID: n.project.ID, IssueUID: n.uid, Branch: "omp/ab12-x"}); err != nil {
		t.Fatal(err)
	}
	if done := as[model.AgentsReconciled](t, run(t, n.gateway, model.ReconcileAgents{Workspace: n.work})); done.Err != nil || len(n.doc(t).Branches) != 0 {
		t.Fatalf("reconcile %+v, items %+v, want a branch no actor can write dropped", done, n.doc(t).Branches)
	}
	q := newDaemonPair(t)
	if err := q.gateway.holdBranch(model.PendingBranch{DaemonUID: q.uidA, ProjectID: q.project.ID, IssueUID: q.uid, Actor: "dana", Branch: "omp/ab12-x"}); err != nil {
		t.Fatal(err)
	}
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			if bytes.Contains(body, []byte(model.WorkBranchKey)) {
				http.Error(w, "no", http.StatusBadRequest)
				return true
			}
		}
		return false
	}
	q.kata.intercept.Store(&hook)
	if done := as[model.AgentsReconciled](t, run(t, q.gateway, model.ReconcileAgents{Workspace: q.work})); done.Err != nil || len(q.doc(t).Branches) != 0 {
		t.Fatalf("reconcile %+v, items %+v, want a refused branch dropped", done, q.doc(t).Branches)
	}
	r := newDaemonPair(t)
	claimed := model.PendingBranch{DaemonUID: r.uidA, ProjectID: r.project.ID, IssueUID: r.uid, Branch: "omp/x"}
	claimed.ClaimedBy, claimed.ClaimedAt = "7", time.Now()
	if err := r.gateway.holdBranch(claimed); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(r.state, AgentsFile)
	before, _ := os.Stat(file)
	run(t, r.restartedPane(t), model.ReconcileAgents{Workspace: r.work, PaneBlock: "8"})
	if after, _ := os.Stat(file); !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("a run with nothing to take rewrote agents.json (%v, then %v)", before.ModTime(), after.ModTime())
	}
}

// The Pane start names the uid it synced only when the sync succeeded, so a failed one is tried again when the uid becomes known.
func TestThePaneStartNamesItsUidOnlyWhenTheSyncSucceeded(t *testing.T) {
	p := newDaemonPair(t)
	p.seed(t, p.entry("55", p.uidA, p.uid, p.project.ID))
	if got := as[model.AgentsPruned](t, run(t, p.gateway, model.PruneAgents{Workspace: p.work, PaneBlock: "7"})); got.UID != p.uidA {
		t.Fatalf("a sync that worked named uid %q, want %q", got.UID, p.uidA)
	}
	var down atomic.Bool
	down.Store(true)
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if down.Load() && r.Method == http.MethodGet && !strings.HasSuffix(r.URL.Path, "/instance") {
			http.Error(w, "no", http.StatusInternalServerError)
			return true
		}
		return false
	}
	p.kata.intercept.Store(&hook)
	if got := as[model.AgentsPruned](t, run(t, p.gateway, model.PruneAgents{Workspace: p.work, PaneBlock: "7"})); got.UID != "" {
		t.Fatalf("a sync that failed named uid %q", got.UID)
	}
}

// Of two held branches for one Issue the newer is the one written; one written first hands its branch to the newer as the value it
// replaces.
func TestAnOlderClaimedBranchDoesNotBeatANewerOne(t *testing.T) {
	p := newDaemonPair(t)
	older := model.PendingBranch{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Actor: "dana", Branch: "omp/old", HeldAt: time.Now().Add(-time.Hour)}
	older.ClaimedBy, older.ClaimedAt = "99", time.Now() // claimed by a block that is gone: this run takes it over with the newer one
	newer := model.PendingBranch{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Actor: "dana", Branch: "omp/new", HeldAt: time.Now()}
	if err := p.gateway.holdBranch(older); err != nil {
		t.Fatal(err)
	}
	if err := p.gateway.holdBranch(newer); err != nil {
		t.Fatal(err)
	}
	if len(p.doc(t).Branches) != 2 {
		t.Fatalf("branches %+v, want both kept (the older is claimed)", p.doc(t).Branches)
	}
	run(t, p.gateway, model.ReconcileAgents{Workspace: p.work})
	if got, _ := (issueFixture{kata: p.kata}).issue(t, p.uid).Metadata[model.WorkBranchKey].(string); got != "omp/new" || len(p.doc(t).Branches) != 0 {
		t.Fatalf("work.branch %q, items %+v, want the newer branch written and both done", got, p.doc(t).Branches)
	}
}

func TestAWrittenBranchIsTheValueTheNewerOneReplaces(t *testing.T) {
	p := newDaemonPair(t)
	older := model.PendingBranch{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Branch: "omp/old", HeldAt: time.Now().Add(-time.Hour)}
	older.ClaimedBy, older.ClaimedAt = "7", time.Now()
	newer := model.PendingBranch{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Branch: "omp/new", HeldAt: time.Now()}
	for _, b := range []model.PendingBranch{older, newer} {
		if err := p.gateway.holdBranch(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.gateway.finishPending(filepath.Join(p.state, AgentsFile), "7", pendingWork{branches: []model.PendingBranch{older}, wrote: []model.PendingBranch{older}}, pendingWork{}); err != nil {
		t.Fatal(err)
	}
	if got := p.doc(t).Branches; len(got) != 1 || got[0].Branch != "omp/new" || got[0].Was != "omp/old" {
		t.Fatalf("branches %+v, want the newer one now replacing the written branch", got)
	}
}

// On one daemon nothing of this is kept: a prune of the agents of a dead Pane drops their entries as it always did, keeping no exit for
// a Pane to raise, whether the entry is tagged with the daemon the Pane is on or has no tag.
func TestAPruneOnOneDaemonKeepsNoExit(t *testing.T) {
	p := newDaemonPair(t)
	for _, daemon := range []string{p.uidA, ""} {
		e := p.entry("5"+map[string]string{p.uidA: "5", "": "6"}[daemon], daemon, p.uid, p.project.ID)
		e.PaneBlock = "9" // a Pane that is gone
		p.seed(t, e)
	}
	p.live = []string{"7"}
	got := as[model.AgentsPruned](t, run(t, p.gateway, model.PruneAgents{Workspace: p.work, PaneBlock: "7"}))
	if got.Err != nil || len(got.Agents) != 0 {
		t.Fatalf("prune %+v, want the dead Pane's agents dropped", got)
	}
	if doc := p.doc(t); len(doc.Exits) != 0 || len(doc.Pending) != 0 || len(got.Exited) != 0 {
		t.Fatalf("kept exits %+v, removals %+v, handed back %+v, want nothing kept on one daemon", doc.Exits, doc.Pending, got.Exited)
	}
}

// A held branch answered with a passing 4xx (401, 408, 429) stays held; any other 4xx drops it.
func TestHeldBranchesStayOnAPassingRefusal(t *testing.T) {
	for status, stays := range map[int]bool{http.StatusUnauthorized: true, http.StatusRequestTimeout: true, http.StatusTooManyRequests: true, http.StatusBadRequest: false, http.StatusForbidden: false} {
		p := newDaemonPair(t)
		if err := p.gateway.holdBranch(model.PendingBranch{DaemonUID: p.uidA, ProjectID: p.project.ID, IssueUID: p.uid, Actor: "dana", Branch: "omp/ab12-x"}); err != nil {
			t.Fatal(err)
		}
		hook := func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method != http.MethodGet {
				body, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(body))
				if bytes.Contains(body, []byte(model.WorkBranchKey)) {
					http.Error(w, "no", status)
					return true
				}
			}
			return false
		}
		p.kata.intercept.Store(&hook)
		run(t, p.gateway, model.ReconcileAgents{Workspace: p.work})
		if left := p.doc(t).Branches; (len(left) == 1) != stays {
			t.Errorf("status %d: %d items left, want stays=%v", status, len(left), stays)
		}
	}
}
