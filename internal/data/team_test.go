package data

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

// teamHost is one host's state folder, tern and kata daemon, with one Project, a parent Issue and children of it.
type teamHost struct {
	t         *testing.T
	kata      *kataServer
	dirs      worker.Dirs
	gateway   *Gateway
	workspace string
	project   model.Project
	parent    string
	children  []string

	mu    sync.Mutex
	runs  [][]string // every `tern split|new` command line, in order
	block int
	pins  []string // the blocks `tern keep-awake <block> on` named, in order
	// pinErr fails every keep-awake.
	pinErr error
}

var childTitles = []string{"Alpha rollout", "Bravo migration", "Charlie telemetry", "Delta billing"}

func newTeamHost(t *testing.T, children int) *teamHost {
	t.Helper()
	h := &teamHost{t: t, kata: startKata(t, "0.25.0"), block: 100}
	for _, name := range []string{"KATA_HOME", "KATA_SERVER", "KATA_AUTH_TOKEN_FILE", "KATA_ALLOW_INSECURE"} {
		t.Setenv(name, "")
	}
	h.gateway = newGateway(t, newLocator(h.kata.target()))
	h.dirs, _ = h.gateway.workerDirs()
	h.fakeTern(h.gateway)
	h.workspace, h.project = project(t, h.gateway, "demo")
	h.parent = createIssue(t, h.gateway, h.workspace, h.project, "Quarterly planning spec")
	for i := range children {
		h.children = append(h.children, h.child(childTitles[i]))
	}
	return h
}

func (h *teamHost) child(title string) string {
	created := as[model.IssueCreated](h.t, run(h.t, h.gateway, model.CreateIssueCmd{Workspace: h.workspace, Actor: "tester", ProjectID: h.project.ID, Title: title, Body: "body", ParentUID: h.parent}))
	if created.Err != nil {
		h.t.Fatal(created.Err)
	}
	return created.UID
}

// fakeTern answers tern as a window with no hidden session: every start gets the next block id.
func (h *teamHost) fakeTern(g *Gateway) {
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		switch args[0] {
		case "ls":
			return []byte(lsWithoutAgents), nil
		case "rename", "close":
			return nil, nil
		case "keep-awake":
			h.pins = append(h.pins, args[1])
			return nil, h.pinErr
		case "inspect":
			return []byte(`{"clients":[]}`), nil
		}
		h.runs = append(h.runs, args)
		h.block++
		return []byte(`{"session":3,"tab":9,"block":` + strconv.Itoa(h.block) + `}`), nil
	}
}

// another is a second Pane on the same host: its own gateway on the same state folder and daemon.
func (h *teamHost) another() *Gateway {
	g := newGateway(h.t, newLocator(h.kata.target()))
	g.workerDirs = h.gateway.workerDirs
	h.fakeTern(g)
	return g
}

func (h *teamHost) teamsFile() string  { return filepath.Join(h.dirs.State, TeamsFile) }
func (h *teamHost) agentsFile() string { return filepath.Join(h.dirs.State, AgentsFile) }

func (h *teamHost) startTeam(limit int) model.TeamStarted {
	h.t.Helper()
	return as[model.TeamStarted](h.t, run(h.t, h.gateway, model.StartTeam{Placement: model.AgentSplit, IssueUID: h.parent, IssueRef: "demo#parent", IssueTitle: "The parent",
		ProjectID: h.project.ID, ProjectName: "demo", Workspace: h.workspace, PaneBlock: "7", Actor: "dana", Limit: limit}))
}

func (h *teamHost) drive(g *Gateway, exited ...string) model.TeamsDriven {
	h.t.Helper()
	return as[model.TeamsDriven](h.t, run(h.t, g, model.DriveTeams{Workspace: h.workspace, PaneBlock: "7", Actor: "dana", BoundProjectID: h.project.ID, Exited: exited}))
}

func (h *teamHost) team() model.Team {
	h.t.Helper()
	teams, err := ReadTeams(h.teamsFile())
	if err != nil || len(teams) != 1 {
		h.t.Fatalf("teams.json %+v, %v", teams, err)
	}
	return teams[0]
}

func (h *teamHost) runCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.runs)
}

func (h *teamHost) runLines() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var lines []string
	for _, r := range h.runs {
		lines = append(lines, strings.Join(r, " "))
	}
	return lines
}

func childUIDs(t model.Team) []string {
	var out []string
	for _, c := range t.Children {
		out = append(out, c.UID)
	}
	return out
}

func (h *teamHost) close(uid string) {
	h.t.Helper()
	if done := as[model.CloseResultMsg](h.t, run(h.t, h.gateway, model.CloseIssueCmd{Workspace: h.workspace, UID: uid, Actor: "tester", ProjectID: h.project.ID, Quick: true, Key: "k-team-close-" + uid})); done.Err != nil {
		h.t.Fatal(done.Err)
	}
}

func (h *teamHost) setState(state model.TeamState) {
	h.t.Helper()
	if _, err := updateTeamsNow(h.teamsFile(), func(l []model.Team) []model.Team {
		l[0].State = state
		return l
	}); err != nil {
		h.t.Fatal(err)
	}
}

func TestStartingATeamRunsTheCoordinatorAndRecordsTheTeam(t *testing.T) {
	h := newTeamHost(t, 3)
	got := h.startTeam(2)
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	line := h.runLines()
	if len(line) != 1 || !strings.Contains(line[0], "--coordinating") || strings.Contains(line[0], "--coordinator=") || !strings.HasPrefix(line[0], "split 7 right") {
		t.Fatalf("coordinator ran %q", line)
	}
	team := h.team()
	if team.ParentUID != h.parent || team.ParentRef != "demo#parent" || team.Project != "demo" || team.ProjectID != h.project.ID || team.Limit != 2 || team.State != model.TeamRunning ||
		team.CoordinatorBlock != got.Entry.Block || team.CoordinatorAddress != "dana/omp-"+got.Entry.Block || len(team.Children) != 0 {
		t.Fatalf("team %+v", team)
	}
	again := h.startTeam(2)
	if again.Err == nil || again.Err.Error() != model.TeamExistsReason || h.runCount() != 1 {
		t.Fatalf("second team: %+v, %d runs", again, h.runCount())
	}
}

func TestATeamIsRefusedWithItsReasonAndStartsNothing(t *testing.T) {
	for name, c := range map[string]struct {
		toml     string
		children int
		limit    int
		want     string
	}{
		"an agent that is not omp":     {"command = [\"aider\"]\n", 1, 2, "not omp"},
		"a name too long to be a mate": {"name = \"" + strings.Repeat("a", 50) + "\"\n", 1, 2, "cannot be a teammate"},
		"no open child":                {"", 0, 2, "no open child in the Project demo"},
		"a limit out of range":         {"", 1, 9, "1 to 8"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newTeamHost(t, c.children)
			writeAgentFile(t, filepath.Join(h.dirs.Config, "agent.toml"), c.toml)
			got := h.startTeam(c.limit)
			if got.Err == nil || !strings.Contains(got.Err.Error(), c.want) {
				t.Fatalf("got %+v, want an error with %q", got, c.want)
			}
			if h.runCount() != 0 {
				t.Errorf("a refused team ran %q", h.runLines())
			}
			if teams, _ := ReadTeams(h.teamsFile()); len(teams) != 0 {
				t.Errorf("a refused team left %+v", teams)
			}
		})
	}
}

func TestATeamStartsTheLimitAsBackgroundChildrenAndTheNextWhenOneExits(t *testing.T) {
	h := newTeamHost(t, 3)
	coordinator := h.startTeam(2).Entry
	driven := h.drive(h.gateway)
	if driven.Err != nil || len(driven.Failures) != 0 || len(driven.Started) != 2 {
		t.Fatalf("drive: %+v", driven)
	}
	lines := h.runLines()
	for _, line := range lines[1:] {
		if !strings.HasPrefix(line, "new session kata agents") || !strings.Contains(line, "--coordinator="+coordinator.Address+" ") || strings.Contains(line, "--coordinating") {
			t.Errorf("child ran %q", line)
		}
	}
	// kata ready lists the most recently updated first, and the queue follows that order, so which two start is kata's to say.
	left := slices.Clone(h.children)
	for _, e := range driven.Started {
		if !e.Background || !slices.Contains(left, e.IssueUID) {
			t.Errorf("started %+v", e)
		}
		left = slices.DeleteFunc(left, func(uid string) bool { return uid == e.IssueUID })
	}
	team := h.team()
	if !slices.Equal(childUIDs(team), []string{driven.Started[0].IssueUID, driven.Started[1].IssueUID}) || team.Children[0].Block != driven.Started[0].Block {
		t.Fatalf("team %+v", team)
	}
	if again := h.drive(h.gateway); len(again.Started) != 0 || h.runCount() != 3 {
		t.Fatalf("a full team started %+v", again.Started)
	}
	third := h.drive(h.gateway, driven.Started[0].Block)
	if len(third.Started) != 1 || third.Started[0].IssueUID != left[0] {
		t.Fatalf("after an exit: %+v", third.Started)
	}
	if more := h.drive(h.gateway, driven.Started[0].Block, driven.Started[1].Block, third.Started[0].Block); len(more.Started) != 0 || h.runCount() != 4 {
		t.Fatalf("a child already run started again: %+v", more.Started)
	}
}

func TestATeamsAgentsAreKeptAwakeAndAChildThatIsNotIsSaid(t *testing.T) {
	h := newTeamHost(t, 2)
	coordinator := h.startTeam(2).Entry
	h.pinErr = errors.New("tern refused.\nTry again.")
	driven := h.drive(h.gateway)
	if driven.Err != nil || len(driven.Failures) != 0 || len(driven.Started) != 2 {
		t.Fatalf("drive: %+v", driven)
	}
	if want := []string{coordinator.Block, driven.Started[0].Block, driven.Started[1].Block}; !slices.Equal(h.pins, want) {
		t.Errorf("pinned %q, want %q", h.pins, want)
	}
	for _, e := range driven.Started {
		if want := "The agent on " + e.IssueRef + " started, but cannot keep it awake, so Tern may put it to sleep while idle: tern refused."; !strings.Contains(driven.Note, want) || strings.Contains(driven.Note, "\n") {
			t.Errorf("note %q does not say %q", driven.Note, want)
		}
	}
}

func TestAChildCreatedLaterJoinsTheQueueAndSkippedChildrenAreNotStarted(t *testing.T) {
	h := newTeamHost(t, 2)
	h.startTeam(1)
	// A child with a running agent, and one somebody owns, are not started.
	seedAgent(t, h.dirs, model.AgentEntry{IssueUID: h.children[0], IssueRef: "demo#c1", Block: "900"})
	owned := as[model.IssueCreated](t, run(t, h.gateway, model.CreateIssueCmd{Workspace: h.workspace, Actor: "tester", ProjectID: h.project.ID, Title: "Zulu ownership transfer", Body: "b", Owner: "someone", ParentUID: h.parent}))
	if owned.Err != nil {
		t.Fatal(owned.Err)
	}
	stranger := createIssue(t, h.gateway, h.workspace, h.project, "Yankee unrelated chore")
	first := h.drive(h.gateway)
	if len(first.Started) != 1 || first.Started[0].IssueUID != h.children[1] {
		t.Fatalf("started %+v, want only the second child", first.Started)
	}
	later := h.child("Xray late arrival")
	h.close(h.children[1])
	next := h.drive(h.gateway, first.Started[0].Block)
	if len(next.Started) != 1 || next.Started[0].IssueUID != later {
		t.Fatalf("started %+v, want the child created later (not %s, not %s)", next.Started, owned.UID, stranger)
	}
}

func TestTwoPanesDrivingOneTeamStartEachChildOnce(t *testing.T) {
	h := newTeamHost(t, 3)
	h.startTeam(2)
	panes := []*Gateway{h.gateway, h.another(), h.another()}
	var wg sync.WaitGroup
	for _, g := range panes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.drive(g)
		}()
	}
	wg.Wait()
	team := h.team()
	if len(team.Children) != 2 || h.runCount() != 3 {
		t.Fatalf("team %+v after %d runs, want two children and the coordinator started once", team, h.runCount())
	}
	seen := map[string]bool{}
	for _, c := range team.Children {
		if seen[c.UID] || c.Block == "" {
			t.Fatalf("children %+v", team.Children)
		}
		seen[c.UID] = true
	}
	entries, _ := ReadAgents(h.agentsFile())
	if len(entries) != 3 {
		t.Fatalf("agents.json holds %d entries, want the coordinator and two children", len(entries))
	}
}

func TestAPausedTeamStartsNothingAndNeverEnds(t *testing.T) {
	h := newTeamHost(t, 2)
	h.startTeam(2)
	h.setState(model.TeamPaused)
	if got := h.drive(h.gateway); len(got.Started) != 0 || h.runCount() != 1 {
		t.Fatalf("a paused team started %+v", got.Started)
	}
	for _, c := range h.children {
		h.close(c)
	}
	h.drive(h.gateway)
	if team := h.team(); team.State != model.TeamPaused {
		t.Fatalf("a paused team ended or moved: %+v", team)
	}
	if held := h.slotOnParent("dana/omp-" + h.team().CoordinatorBlock); held != "" {
		t.Fatalf("a paused team wrote %s", held)
	}
}

func TestACoordinatorThatExitedStopsNewStartsAndTheRecordGoesWithTheLastChild(t *testing.T) {
	h := newTeamHost(t, 3)
	coordinator := h.startTeam(1).Entry
	child := h.drive(h.gateway).Started[0]
	// The coordinator exits: no new child starts although the limit would allow it once the child is done.
	got := h.drive(h.gateway, coordinator.Block)
	if len(got.Started) != 0 || h.team().State != model.TeamStopping {
		t.Fatalf("after the coordinator exited: %+v, team %+v", got.Started, h.team())
	}
	if h.drive(h.gateway, coordinator.Block); h.team().State != model.TeamStopping {
		t.Fatalf("the record went while a child runs: %+v", h.team())
	}
	got = h.drive(h.gateway, coordinator.Block, child.Block)
	if len(got.Started) != 0 || len(got.Teams) != 0 {
		t.Fatalf("with the last child exited: %+v", got)
	}
	if teams, err := ReadTeams(h.teamsFile()); err != nil || len(teams) != 0 {
		t.Fatalf("teams.json %+v, %v", teams, err)
	}
	// A coordinator whose entry is gone (its block closed) stops the team as well.
	h2 := newTeamHost(t, 1)
	h2.startTeam(1)
	if _, err := UpdateAgents(h2.agentsFile(), func([]model.AgentEntry) []model.AgentEntry { return nil }); err != nil {
		t.Fatal(err)
	}
	h2.drive(h2.gateway)
	if teams, _ := ReadTeams(h2.teamsFile()); len(teams) != 0 {
		t.Fatalf("a coordinator that closed left %+v", teams)
	}
}

// slotOnParent is the raw message held at address on the parent Issue, "" when none.
func (h *teamHost) slotOnParent(address string) string {
	h.t.Helper()
	var raw string
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := h.gateway.call(ctx, h.workspace, func(ctx context.Context, c *Client) (model.Msg, error) {
		var err error
		raw, _, err = c.readSlot(ctx, h.project.ID, h.parent, model.NotificationKey(address))
		return nil, err
	}); err != nil {
		h.t.Fatal(err)
	}
	return raw
}

func TestTheEndMessageIsWrittenOnceAndTheRecordGoes(t *testing.T) {
	h := newTeamHost(t, 2)
	coordinator := h.startTeam(2).Entry
	started := h.drive(h.gateway).Started
	for _, c := range h.children[:1] {
		h.close(c)
	}
	blocks := []string{started[0].Block, started[1].Block}
	h.drive(h.gateway, blocks[0])
	if held := h.slotOnParent(coordinator.Address); held != "" || h.team().State != model.TeamRunning {
		t.Fatalf("a team with a child running ended: %q, %+v", held, h.team())
	}
	// The other exits with its Issue open: nothing is left to start, so the message names both.
	h.drive(h.gateway, blocks...)
	raw := h.slotOnParent(coordinator.Address)
	slot, err := model.ReadNotificationSlot(model.NotificationKey(coordinator.Address), raw)
	if err != nil {
		t.Fatalf("slot %q: %v", raw, err)
	}
	if slot.From != "dana" || slot.Teammate != "" || !strings.Contains(slot.Message, "Children closed (1): ") || !strings.Contains(slot.Message, "Children still open (1): ") ||
		!strings.Contains(slot.Message, "Alpha") || !strings.Contains(slot.Message, "Bravo") {
		t.Fatalf("end message %+v", slot)
	}
	if teams, _ := ReadTeams(h.teamsFile()); len(teams) != 0 {
		t.Fatalf("the record stayed after the message: %+v", teams)
	}
	other := h.another()
	if _, err := other.call(context.Background(), h.workspace, func(ctx context.Context, c *Client) (model.Msg, error) {
		_, err := c.clearSlot(ctx, h.project.ID, h.parent, "dana", model.NotificationKey(coordinator.Address), raw)
		return nil, err
	}); err != nil {
		t.Fatal(err)
	}
	h.drive(other, blocks...)
	if held := h.slotOnParent(coordinator.Address); held != "" {
		t.Fatalf("the end message was written twice: %s", held)
	}
}

func TestAnUnreadCoordinatorMessageIsNeverReplacedAndTheEndMessageFollowsOnceItClears(t *testing.T) {
	h := newTeamHost(t, 1)
	coordinator := h.startTeam(1).Entry
	child := h.drive(h.gateway).Started[0]
	h.close(h.children[0])
	// The coordinator holds a message nobody read.
	ctx := context.Background()
	if _, err := h.gateway.call(ctx, h.workspace, func(ctx context.Context, c *Client) (model.Msg, error) {
		sent, err := c.SendAgentMessage(ctx, model.SendAgentMessage{ProjectID: h.project.ID, UID: h.parent, Actor: "dana", Address: coordinator.Address, Message: "a child asks"})
		if sent.Held != "" {
			t.Fatalf("held %s", sent.Held)
		}
		return nil, err
	}); err != nil {
		t.Fatal(err)
	}
	held := h.slotOnParent(coordinator.Address)
	h.drive(h.gateway, child.Block)
	if now := h.slotOnParent(coordinator.Address); now != held {
		t.Fatalf("the unread message was replaced: %s", now)
	}
	if team := h.team(); team.State != model.TeamEnding {
		t.Fatalf("team %+v, want ending", team)
	}
	h.drive(h.gateway, child.Block)
	if now := h.slotOnParent(coordinator.Address); now != held || h.team().State != model.TeamEnding {
		t.Fatalf("a later drive replaced the unread message or moved the team: %s, %+v", now, h.team())
	}
	// The coordinator clears it: the end message follows and the record goes.
	if _, err := h.gateway.call(ctx, h.workspace, func(ctx context.Context, c *Client) (model.Msg, error) {
		_, err := c.clearSlot(ctx, h.project.ID, h.parent, "dana", model.NotificationKey(coordinator.Address), held)
		return nil, err
	}); err != nil {
		t.Fatal(err)
	}
	h.drive(h.gateway, child.Block)
	slot, err := model.ReadNotificationSlot(model.NotificationKey(coordinator.Address), h.slotOnParent(coordinator.Address))
	if err != nil || !strings.Contains(slot.Message, "Children closed (1)") {
		t.Fatalf("end message %+v, %v", slot, err)
	}
	if teams, _ := ReadTeams(h.teamsFile()); len(teams) != 0 {
		t.Fatalf("the record stayed: %+v", teams)
	}
}

func TestATeamsJSONRoundTripsAndEveryChangeStartsFromTheFileAsItIs(t *testing.T) {
	path := filepath.Join(t.TempDir(), TeamsFile)
	if teams, err := ReadTeams(path); err != nil || teams != nil {
		t.Fatalf("a missing file read %+v, %v", teams, err)
	}
	want := model.Team{ParentUID: "P", ParentRef: "demo#p", ProjectID: 3, Project: "demo", CoordinatorBlock: "5", CoordinatorAddress: "dana/omp-5", Limit: 2, State: model.TeamPaused, Worktree: true,
		Children: []model.TeamChild{{UID: "C", Ref: "demo#c", Block: "6", StartedAt: time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)}}}
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team { return append(l, want) }); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	for _, key := range []string{`"parent_uid"`, `"parent_ref"`, `"project_id"`, `"coordinator_block"`, `"coordinator_address"`, `"limit"`, `"state": "paused"`, `"children"`, `"block": "6"`, `"worktree": true`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("teams.json lacks %s:\n%s", key, raw)
		}
	}
	got, err := ReadTeams(path)
	if err != nil || len(got) != 1 || got[0].State != want.State || !got[0].Worktree || !reflect.DeepEqual(got[0].Children[0], want.Children[0]) {
		t.Fatalf("read %+v, %v", got, err)
	}
	// A team recorded before the mode reads as the shared checkout, and one in the shared checkout writes no key.
	if err := os.WriteFile(path, []byte(`{"teams":[{"parent_uid":"Q","limit":2,"state":"running","children":[]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if old, err := ReadTeams(path); err != nil || len(old) != 1 || old[0].Worktree {
		t.Fatalf("an older record read %+v, %v", old, err)
	}
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team { return l }); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(path); strings.Contains(string(raw), "worktree") {
		t.Errorf("an older record gained a mode:\n%s", raw)
	}
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadTeams(path); err == nil {
		t.Error("a broken teams.json was read")
	}
}

func TestAgentCommandLinePassesTheTeamFlagsOnlyWithAnAddress(t *testing.T) {
	has := func(line []string, flag string) bool { return slices.Contains(line, flag) }
	child := AgentCommandLine("me", "demo#ab12", AgentMessaging{AddressPrefix: "dana/omp", Coordinator: "dana/omp-7"}, AgentRoute{}, []string{"omp"}, "/p.md")
	if !slices.Contains(child, "--coordinator=dana/omp-7") || has(child, "--coordinating") {
		t.Errorf("child %q", child)
	}
	coordinator := AgentCommandLine("me", "demo#ab12", AgentMessaging{AddressPrefix: "dana/omp", Coordinating: true}, AgentRoute{}, []string{"omp"}, "/p.md")
	if !has(coordinator, "--coordinating") || hasFlag(coordinator, "--coordinator") {
		t.Errorf("coordinator %q", coordinator)
	}
	bare := AgentCommandLine("me", "demo#ab12", AgentMessaging{Coordinator: "dana/omp-7", Coordinating: true}, AgentRoute{}, []string{"omp"}, "/p.md")
	if hasFlag(bare, "--coordinator") || has(bare, "--coordinating") {
		t.Errorf("without an address: %q", bare)
	}
}

func (h *teamHost) pause(paused bool) model.TeamPausedSet {
	h.t.Helper()
	return as[model.TeamPausedSet](h.t, run(h.t, h.gateway, model.SetTeamPaused{ParentUID: h.parent, ParentRef: "demo#parent", Paused: paused}))
}

func TestPausingWritesPausedAndResumingLetsTheQueueGoOn(t *testing.T) {
	h := newTeamHost(t, 2)
	h.startTeam(2)
	if got := h.pause(true); got.Err != nil || len(got.Teams) != 1 || got.Teams[0].State != model.TeamPaused || h.team().State != model.TeamPaused {
		t.Fatalf("pause: %+v, file %+v", got, h.team())
	}
	if got := h.drive(h.gateway); len(got.Started) != 0 || h.runCount() != 1 {
		t.Fatalf("a paused team started %+v", got.Started)
	}
	if got := h.pause(true); got.Err != nil || h.team().State != model.TeamPaused {
		t.Fatalf("pausing twice: %+v", got)
	}
	if got := h.pause(false); got.Err != nil || h.team().State != model.TeamRunning {
		t.Fatalf("resume: %+v, file %+v", got, h.team())
	}
	if got := h.drive(h.gateway); len(got.Started) != 2 {
		t.Fatalf("a resumed team started %d children, want 2", len(got.Started))
	}
}

func TestPausingRefusesAStoppingEndingOrMissingTeamAndLeavesTheFileAsItIs(t *testing.T) {
	h := newTeamHost(t, 1)
	h.startTeam(1)
	for state, reason := range map[model.TeamState]string{model.TeamStopping: model.TeamStoppingReason, model.TeamEnding: model.TeamEndingReason} {
		h.setState(state)
		if got := h.pause(true); got.Err == nil || got.Err.Error() != reason || h.team().State != state {
			t.Errorf("%s: %+v, file %+v", state, got, h.team())
		}
	}
	if got := as[model.TeamPausedSet](t, run(t, h.gateway, model.SetTeamPaused{ParentUID: "nobody", ParentRef: "demo#x", Paused: true})); got.Err == nil || got.Err.Error() != model.TeamNoneReason {
		t.Errorf("a missing team: %+v", got)
	}
}

func TestAFailingChildStartIsNotRetriedBeforeItsClaimExpires(t *testing.T) {
	h := newTeamHost(t, 1)
	h.startTeam(2)
	ran := h.runCount()
	h.gateway.runTern = func(_ context.Context, args []string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(lsWithoutAgents), nil
		}
		h.mu.Lock()
		h.runs = append(h.runs, args)
		h.mu.Unlock()
		return []byte("tern: refused\n"), os.ErrInvalid
	}
	first := h.drive(h.gateway)
	if len(first.Failures) != 1 || len(first.Started) != 0 || h.runCount() != ran+1 {
		t.Fatalf("first drive: %+v after %d runs", first, h.runCount())
	}
	if again := h.drive(h.gateway); len(again.Failures) != 0 || h.runCount() != ran+1 {
		t.Fatalf("a failed start was retried: %+v after %d runs", again, h.runCount())
	}
	if team := h.team(); len(team.Children) != 1 || team.Children[0].Block != "" {
		t.Fatalf("team %+v, want the claim kept", team)
	}
}

func TestAnExpiredClaimWhoseAgentRunsTakesItsBlockAndIsNotStartedAgain(t *testing.T) {
	h := newTeamHost(t, 1)
	h.startTeam(2)
	ran := h.runCount()
	claimed := time.Now().Add(-10 * time.Minute).UTC().Truncate(time.Second)
	if _, err := updateTeamsNow(h.teamsFile(), func(l []model.Team) []model.Team {
		l[0].Children = []model.TeamChild{{UID: h.children[0], Ref: "demo#c1", StartedAt: claimed}}
		return l
	}); err != nil {
		t.Fatal(err)
	}
	seedAgent(t, h.dirs, model.AgentEntry{IssueUID: h.children[0], IssueRef: "demo#c1", Block: "900", StartedAt: claimed.Add(time.Minute), Coordinator: h.team().CoordinatorAddress})
	got := h.drive(h.gateway)
	team := h.team()
	if len(got.Started) != 0 || h.runCount() != ran || len(team.Children) != 1 || team.Children[0].Block != "900" {
		t.Fatalf("started %+v after %d runs, team %+v", got.Started, h.runCount(), team)
	}
}

func TestAPaneOfAnotherActorDoesNotDriveATeam(t *testing.T) {
	h := newTeamHost(t, 1)
	h.startTeam(1)
	if team := h.team(); team.Actor != "dana" {
		t.Fatalf("team %+v, want the starting Pane's actor", team)
	}
	other := as[model.TeamsDriven](t, run(t, h.gateway, model.DriveTeams{Workspace: h.workspace, PaneBlock: "7", Actor: "erin", BoundProjectID: h.project.ID}))
	if len(other.Started) != 0 || h.runCount() != 1 {
		t.Fatalf("another actor started %+v", other.Started)
	}
	own := h.drive(h.gateway)
	if len(own.Started) != 1 {
		t.Fatalf("the team's actor started %+v", own.Started)
	}
	// A record written before the actor was kept is driven by any Pane.
	if _, err := updateTeamsNow(h.teamsFile(), func(l []model.Team) []model.Team { l[0].Actor = ""; return l }); err != nil {
		t.Fatal(err)
	}
	h.close(h.children[0])
	legacy := as[model.TeamsDriven](t, run(t, h.gateway, model.DriveTeams{Workspace: h.workspace, PaneBlock: "7", Actor: "erin", BoundProjectID: h.project.ID, Exited: []string{own.Started[0].Block}}))
	if legacy.Err != nil {
		t.Fatal(legacy.Err)
	}
	if teams, err := ReadTeams(h.teamsFile()); err != nil || len(teams) != 0 {
		t.Fatalf("teams.json %+v, %v: a Pane of any actor must finish a team recorded without one", teams, err)
	}
}

func TestAChildWithAnAgentOnAnotherHostIsNotStarted(t *testing.T) {
	h := newTeamHost(t, 2)
	h.startTeam(2)
	hostID, err := ReadHostID(h.dirs.State)
	if err != nil {
		t.Fatal(err)
	}
	record := model.AgentRecord{Address: "dana/omp-9", Host: "desk", HostID: "feed0001", Block: "9", Name: "omp", Actor: "dana", MessageFrom: []string{}}
	own := model.AgentRecord{Address: "dana/omp-3", Host: "laptop", HostID: hostID, Block: "3", Name: "omp", Actor: "dana", MessageFrom: []string{}}
	for uid, r := range map[string]model.AgentRecord{h.children[0]: record, h.children[1]: own} {
		_, err = h.kata.target().Client.PatchIssueMetadataWithResponse(context.Background(), &g.PatchIssueMetadataRequestOptions{
			PathParams: &g.PatchIssueMetadataPath{ProjectID: h.project.ID, Ref: uid},
			Body:       &g.PatchIssueMetadataBody{Actor: new("tester"), Patch: map[string]any{model.AgentRecordKey(r.HostID, r.Block): r}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	got := h.drive(h.gateway)
	if len(got.Started) != 1 || got.Started[0].IssueUID != h.children[1] {
		t.Fatalf("started %+v, want only the child whose agent is not on another host (a record of this host id does not hold a child)", got.Started)
	}
	kids := as[model.TeamKidsLoaded](t, run(t, h.gateway, model.LoadTeamKids{Workspace: h.workspace, ProjectID: h.project.ID, ParentUID: h.parent}))
	if kids.Err != nil {
		t.Fatal(kids.Err)
	}
	rows := model.TeamRows(h.team(), nil, nil, kids.Kids, time.Now())
	found := false
	for _, r := range rows {
		if r.UID == h.children[0] {
			found = r.State == model.TeamChildOnHost("desk")
		}
	}
	if !found {
		t.Fatalf("rows %+v, want the first child as having an agent on desk", rows)
	}
}

func TestAnExpiredClaimDoesNotTakeAnAgentAPersonStartedByHand(t *testing.T) {
	h := newTeamHost(t, 2)
	h.startTeam(2)
	claimed := time.Now().Add(-10 * time.Minute).UTC().Truncate(time.Second)
	if _, err := updateTeamsNow(h.teamsFile(), func(l []model.Team) []model.Team {
		l[0].Children = []model.TeamChild{{UID: h.children[0], Ref: "demo#c1", StartedAt: claimed}}
		return l
	}); err != nil {
		t.Fatal(err)
	}
	seedAgent(t, h.dirs, model.AgentEntry{IssueUID: h.children[0], IssueRef: "demo#c1", Block: "901", StartedAt: claimed.Add(time.Minute)})
	h.drive(h.gateway)
	for _, c := range h.team().Children {
		if c.Block == "901" {
			t.Fatalf("team %+v adopted an agent no team started", h.team())
		}
	}
}

func TestAPaneOfAnotherActorRetiresATeamWhoseCoordinatorExited(t *testing.T) {
	h := newTeamHost(t, 1)
	coordinator := h.startTeam(1).Entry
	got := as[model.TeamsDriven](t, run(t, h.gateway, model.DriveTeams{Workspace: h.workspace, PaneBlock: "7", Actor: "erin", BoundProjectID: h.project.ID, Exited: []string{coordinator.Block}}))
	if got.Err != nil || len(got.Started) != 0 {
		t.Fatalf("driven %+v", got)
	}
	if teams, err := ReadTeams(h.teamsFile()); err != nil || len(teams) != 0 {
		t.Fatalf("teams.json %+v, %v: a Pane of another actor must retire the team", teams, err)
	}
}

func TestATeamWithAChildHeldByAnotherHostDoesNotEnd(t *testing.T) {
	h := newTeamHost(t, 1)
	h.startTeam(2)
	record := model.AgentRecord{Address: "dana/omp-9", Host: "desk", HostID: "feed0001", Block: "9", Name: "omp", Actor: "dana", MessageFrom: []string{}}
	if _, err := h.kata.target().Client.PatchIssueMetadataWithResponse(context.Background(), &g.PatchIssueMetadataRequestOptions{
		PathParams: &g.PatchIssueMetadataPath{ProjectID: h.project.ID, Ref: h.children[0]},
		Body:       &g.PatchIssueMetadataBody{Actor: new("tester"), Patch: map[string]any{model.AgentRecordKey(record.HostID, record.Block): record}},
	}); err != nil {
		t.Fatal(err)
	}
	h.drive(h.gateway)
	if team := h.team(); team.State != model.TeamRunning {
		t.Fatalf("team %+v, want it running while a child waits on another host's agent", team)
	}
}

func TestATeamWithAReadyChildAPersonRunsAnAgentOnDoesNotEnd(t *testing.T) {
	h := newTeamHost(t, 1)
	h.startTeam(1)
	seedAgent(t, h.dirs, model.AgentEntry{IssueUID: h.children[0], IssueRef: "demo#c1", Block: "900"})
	got := h.drive(h.gateway)
	if got.Err != nil || len(got.Started) != 0 {
		t.Fatalf("drive %+v, want nothing started and no error", got)
	}
	if team := h.team(); team.State != model.TeamRunning {
		t.Fatalf("team %+v, want it running while a person's agent works on the only child", team)
	}
}

// worktreeTeam is a team host whose checkout is a git repository, so its children can have worktrees.
func worktreeTeam(t *testing.T, children int) *teamHost {
	t.Helper()
	h := newTeamHost(t, children)
	gitRepoAt(t, h.workspace)
	return h
}

func (h *teamHost) startWorktreeTeam(limit int) model.TeamStarted {
	h.t.Helper()
	return as[model.TeamStarted](h.t, run(h.t, h.gateway, model.StartTeam{Placement: model.AgentSplit, IssueUID: h.parent, IssueRef: "demo#parent", IssueTitle: "The parent",
		ProjectID: h.project.ID, ProjectName: "demo", Workspace: h.workspace, PaneBlock: "7", Actor: "dana", Limit: limit, Worktree: true}))
}

func (h *teamHost) worktreesDir() string {
	return filepath.Join(filepath.Dir(h.workspace), filepath.Base(h.workspace)+"-worktrees")
}

func TestATeamInWorktreeModeStartsEachChildInItsOwnWorktreeAndTheCoordinatorInTheCheckout(t *testing.T) {
	h := worktreeTeam(t, 2)
	// The first child's Issue already names its branch: the drive passes it on, so the worktree is made under that name.
	if err := h.gateway.withDaemon(context.Background(), h.workspace, func(c *Client) error {
		return c.patchRecords(context.Background(), h.project.ID, h.children[0], "tester", map[string]any{model.WorkBranchKey: "omp/chosen-branch"})
	}); err != nil {
		t.Fatal(err)
	}
	got := h.startWorktreeTeam(2)
	if got.Err != nil || got.Entry.Worktree != "" || got.Entry.Branch != "" {
		t.Fatalf("team start: %+v", got)
	}
	if line := h.runLines(); len(line) != 1 || !strings.Contains(line[0], "--cwd "+h.workspace+" ") {
		t.Fatalf("the coordinator ran %q, want the checkout %s", line, h.workspace)
	}
	if team := h.team(); !team.Worktree {
		t.Fatalf("team %+v, want worktree mode recorded", team)
	}
	if raw, _ := os.ReadFile(h.teamsFile()); !strings.Contains(string(raw), `"worktree": true`) {
		t.Errorf("teams.json:\n%s", raw)
	}
	driven := h.drive(h.gateway)
	if driven.Err != nil || len(driven.Failures) != 0 || len(driven.Started) != 2 {
		t.Fatalf("drive: %+v", driven)
	}
	seen := map[string]bool{}
	for _, e := range driven.Started {
		if e.Worktree == "" || e.Backend != "git" || filepath.Dir(e.Worktree) != h.worktreesDir() || e.Branch == "" || seen[e.Worktree] {
			t.Errorf("child entry %+v, want its own worktree under %s", e, h.worktreesDir())
		}
		seen[e.Worktree] = true
		if e.IssueUID == h.children[0] && e.Branch != "omp/chosen-branch" {
			t.Errorf("the child whose Issue names a branch works on %q", e.Branch)
		}
		if upstream := gitOutput(t, e.Worktree, "rev-parse", "--abbrev-ref", "@{u}"); upstream != "main" {
			t.Errorf("%s tracks %q", e.Branch, upstream)
		}
	}
	for _, line := range h.runLines()[1:] {
		if !strings.Contains(line, "--cwd "+h.worktreesDir()+"/") {
			t.Errorf("child ran %q, want a start in its worktree", line)
		}
	}
	if n := worktreesOf(t, h.workspace); n != 3 {
		t.Errorf("%d worktrees, want the checkout and two children's", n)
	}
	prompt, err := os.ReadFile(driven.Started[0].PromptFile)
	if err != nil || !strings.Contains(string(prompt), "You work in your own worktree") || strings.Contains(string(prompt), "share the checkout") {
		t.Errorf("child prompt %q, %v", prompt, err)
	}
}

func TestATeamWithoutWorktreeModeStartsChildrenInTheSharedCheckout(t *testing.T) {
	h := worktreeTeam(t, 1)
	if got := h.startTeam(2); got.Err != nil {
		t.Fatal(got.Err)
	}
	if team := h.team(); team.Worktree {
		t.Fatalf("team %+v", team)
	}
	if raw, _ := os.ReadFile(h.teamsFile()); strings.Contains(string(raw), "worktree") {
		t.Errorf("teams.json records a mode that is off:\n%s", raw)
	}
	driven := h.drive(h.gateway)
	if len(driven.Started) != 1 || driven.Started[0].Worktree != "" || worktreesOf(t, h.workspace) != 1 {
		t.Fatalf("drive: %+v", driven)
	}
}

func TestAWorktreeTeamOnACheckoutThatCannotHostWorktreesIsRefusedBeforeTheCoordinatorStarts(t *testing.T) {
	notGit := newTeamHost(t, 1)
	detached := worktreeTeam(t, 1)
	gitOutput(t, detached.workspace, "checkout", "-q", "--detach")
	for name, c := range map[string]struct {
		h    *teamHost
		want string
	}{"not a git repository": {notGit, "git repository"}, "a detached HEAD": {detached, "no branch checked out"}} {
		t.Run(name, func(t *testing.T) {
			got := c.h.startWorktreeTeam(2)
			if got.Err == nil || !strings.Contains(got.Err.Error(), c.want) || !strings.Contains(got.Err.Error(), "worktree") {
				t.Fatalf("got %+v, want a refusal naming %q", got, c.want)
			}
			if c.h.runCount() != 0 {
				t.Errorf("a refused team ran %q", c.h.runLines())
			}
			if teams, _ := ReadTeams(c.h.teamsFile()); len(teams) != 0 {
				t.Errorf("a refused team left %+v", teams)
			}
		})
	}
}

func TestAChildRefusedForItsWorktreePausesTheTeamAndKeepsItsClaim(t *testing.T) {
	h := worktreeTeam(t, 2)
	if got := h.startWorktreeTeam(2); got.Err != nil {
		t.Fatal(got.Err)
	}
	// The checkout loses its branch after the team started: no child can have a worktree now.
	gitOutput(t, h.workspace, "checkout", "-q", "--detach")
	ran := h.runCount()
	driven := h.drive(h.gateway)
	if driven.Err != nil || len(driven.Started) != 0 || len(driven.Failures) != 1 || h.runCount() != ran {
		t.Fatalf("drive: %+v after %d runs", driven, h.runCount())
	}
	if f := driven.Failures[0]; !strings.HasPrefix(f, "Cannot start an agent on demo#") || !strings.Contains(f, " for the team on demo#parent: ") || !strings.Contains(f, "no branch checked out") {
		t.Errorf("failure %q", f)
	} else if !strings.HasSuffix(f, ".") {
		t.Errorf("failure %q does not end in a period, so a Notice that adds the note after it runs two sentences together", f)
	}
	team := h.team()
	if team.State != model.TeamPaused || len(team.Children) != 1 || team.Children[0].Block != "" {
		t.Fatalf("team %+v, want it paused with the failing child's claim kept", team)
	}
	if len(driven.Teams) != 1 || driven.Teams[0].State != model.TeamPaused {
		t.Errorf("driven teams %+v", driven.Teams)
	}
}

func TestAChildsOwnWorktreeRefusalIsItsFailureAloneAndTheDriveGoesOnToTheNextChild(t *testing.T) {
	h := worktreeTeam(t, 2)
	// A branch name git rejects belongs to this child's Issue, not to the checkout.
	if err := h.gateway.withDaemon(context.Background(), h.workspace, func(c *Client) error {
		return c.patchRecords(context.Background(), h.project.ID, h.children[0], "tester", map[string]any{model.WorkBranchKey: "bad..name"})
	}); err != nil {
		t.Fatal(err)
	}
	if got := h.startWorktreeTeam(2); got.Err != nil {
		t.Fatal(got.Err)
	}
	driven := h.drive(h.gateway)
	if driven.Err != nil || len(driven.Started) != 1 || len(driven.Failures) != 1 || !strings.Contains(driven.Failures[0], "bad..name") && !strings.Contains(driven.Failures[0], "not a valid") {
		t.Fatalf("drive: %+v", driven)
	}
	if team := h.team(); team.State == model.TeamPaused {
		t.Errorf("a refusal of one child's branch paused the team: %+v", team)
	}
}

func TestAChildWhoseStartOutlastsTheClaimWindowKeepsItsClaimAndNoSecondPaneStartsIt(t *testing.T) {
	old := claimRenewEvery
	claimRenewEvery = time.Millisecond
	t.Cleanup(func() { claimRenewEvery = old })
	h := newTeamHost(t, 1)
	h.startTeam(1)
	other := h.another()
	var skew atomic.Int64
	clock := func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }
	h.gateway.now, other.now = clock, clock
	ran := h.runCount()
	original := h.gateway.runTern
	var during model.TeamsDriven
	h.gateway.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "ls" || args[0] == "rename" || args[0] == "close" || args[0] == "keep-awake" {
			return original(ctx, args)
		}
		// The start is still under way (the worktree is being made) after the claim window passed: the claim has been renewed
		// by the time another Pane drives the team.
		skew.Store(int64(model.TeamPendingMaxAge + time.Minute))
		deadline := time.Now().Add(10 * time.Second)
		for {
			teams, err := ReadTeams(h.teamsFile())
			if err == nil && len(teams) == 1 && len(teams[0].Children) == 1 && !teams[0].Children[0].ClaimExpired(clock()) {
				break
			}
			if time.Now().After(deadline) {
				t.Errorf("the claim was not renewed: %+v, %v", teams, err)
				break
			}
		}
		during = h.drive(other)
		return original(ctx, args)
	}
	got := h.drive(h.gateway)
	if len(got.Started) != 1 || len(during.Started) != 0 || len(during.Failures) != 0 || h.runCount() != ran+1 {
		t.Fatalf("started %+v, the other Pane %+v, %d runs after %d", got.Started, during, h.runCount(), ran)
	}
	if team := h.team(); len(team.Children) != 1 || team.Children[0].Block == "" {
		t.Fatalf("team %+v, want the child's block recorded", team)
	}
}

func TestAClaimIsNotExpiredWhileItsStartRenewsIt(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	c := model.TeamChild{UID: "c", StartedAt: now.Add(-10 * time.Minute)}
	if !c.ClaimExpired(now) {
		t.Fatal("an unrenewed old claim is not expired")
	}
	c.RenewedAt = now.Add(-30 * time.Second)
	if c.ClaimExpired(now) {
		t.Error("a claim renewed 30s ago is expired")
	}
	if !c.ClaimExpired(now.Add(model.TeamPendingMaxAge)) {
		t.Error("a claim stays live for good once its renewals stop")
	}
}

// olderPaneRewrite is what a Pane of an older tern-kata does to teams.json: it reads each record into the fields it knows and writes
// those back, so what is named in teamKeys and childKeys is gone.
func olderPaneRewrite(t *testing.T, path string, teamKeys, childKeys []string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Teams []map[string]json.RawMessage `json:"teams"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, rec := range doc.Teams {
		for _, k := range teamKeys {
			delete(rec, k)
		}
		var children []map[string]json.RawMessage
		if err := json.Unmarshal(rec["children"], &children); err != nil {
			t.Fatal(err)
		}
		for _, c := range children {
			for _, k := range childKeys {
				delete(c, k)
			}
		}
		rec["children"], _ = json.Marshal(children)
	}
	out, _ := json.Marshal(doc)
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestATeamsWorktreeModeSurvivesAnOlderPanesRewrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), TeamsFile)
	team := model.Team{ParentUID: "P", CoordinatorBlock: "5", Limit: 2, State: model.TeamRunning, Worktree: true, Children: []model.TeamChild{}}
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team { return append(l, team) }); err != nil {
		t.Fatal(err)
	}
	olderPaneRewrite(t, path, []string{"worktree"}, nil)
	if raw, _ := os.ReadFile(path); strings.Contains(string(raw), "worktree") {
		t.Fatalf("the simulated rewrite kept the mode:\n%s", raw)
	}
	if got, err := ReadTeams(path); err != nil || len(got) != 1 || !got[0].Worktree {
		t.Fatalf("read after the older Pane's rewrite: %+v, %v", got, err)
	}
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team { return l }); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(path); !strings.Contains(string(raw), `"worktree": true`) {
		t.Errorf("an update did not restore the mode:\n%s", raw)
	}
}

func TestAStaleSidecarLineNeverTurnsALaterTeamOnTheSameParentIntoWorktreeMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), TeamsFile)
	worktree := model.Team{ParentUID: "P", CoordinatorBlock: "5", Limit: 2, State: model.TeamRunning, Worktree: true, Children: []model.TeamChild{}}
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team { return append(l, worktree) }); err != nil {
		t.Fatal(err)
	}
	// An older Pane ends the team: the record goes and the sidecar keeps its line. An older Pane then starts a shared-checkout team on
	// the same parent, in a coordinator block of its own, and a newer Pane reads and updates it.
	shared := model.Team{ParentUID: "P", CoordinatorBlock: "9", Limit: 2, State: model.TeamRunning, Children: []model.TeamChild{}}
	raw, _ := json.Marshal(teamsDoc{Teams: []model.Team{shared}})
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadTeams(path); err != nil || len(got) != 1 || got[0].Worktree {
		t.Fatalf("the later team reads %+v, %v", got, err)
	}
	if got, err := updateTeamsNow(path, func(l []model.Team) []model.Team { return l }); err != nil || len(got) != 1 || got[0].Worktree {
		t.Fatalf("the later team after an update: %+v, %v", got, err)
	}
	if raw, _ := os.ReadFile(path); strings.Contains(string(raw), "worktree") {
		t.Errorf("the later team was written in worktree mode:\n%s", raw)
	}
}

func TestASidecarWriteKeepsWhatAnotherPaneWroteSinceItRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), TeamsFile)
	a := model.Team{ParentUID: "A", CoordinatorBlock: "1", Worktree: true, Children: []model.TeamChild{}}
	b := model.Team{ParentUID: "B", CoordinatorBlock: "2", Worktree: true, Children: []model.TeamChild{}}
	first := true
	err := editTeamSidecar(path, func(doc *teamSidecarDoc) {
		if first {
			first = false
			// Another Pane records its team between this Pane's read and its write.
			if err := recordTeamSidecar(path, time.Now(), []model.Team{b}); err != nil {
				t.Error(err)
			}
		}
		doc.lineOf(a, time.Now()).Worktree = true
	})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := readJSONDoc[teamSidecarDoc](teamSidecarPath(path))
	if err != nil || len(doc.Teams) != 2 {
		t.Fatalf("the sidecar holds %+v, %v; the other Pane's line was lost or this one's not written", doc, err)
	}
}

func TestAChildsClaimRenewalSurvivesAnOlderPanesRewriteAndItsUnknownFieldsStay(t *testing.T) {
	path := filepath.Join(t.TempDir(), TeamsFile)
	started := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	now := started.Add(5 * time.Minute)
	team := model.Team{ParentUID: "P", CoordinatorBlock: "5", Limit: 2, State: model.TeamRunning,
		Children: []model.TeamChild{{UID: "C", Ref: "demo#c", StartedAt: started, Extra: map[string]json.RawMessage{"flavour": json.RawMessage(`7`)}}}}
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team { return append(l, team) }); err != nil {
		t.Fatal(err)
	}
	// The start renews the claim; an older Pane rewrites teams.json without renewed_at.
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team {
		l[0].Children[0].RenewedAt = now.Add(-10 * time.Second)
		return l
	}); err != nil {
		t.Fatal(err)
	}
	olderPaneRewrite(t, path, nil, []string{"renewed_at"})
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "renewed_at") || !strings.Contains(string(raw), `"flavour"`) {
		t.Fatalf("the simulated rewrite is not what an older Pane writes:\n%s", raw)
	}
	got, err := ReadTeams(path)
	if err != nil || len(got) != 1 || got[0].Children[0].ClaimExpired(now) {
		t.Fatalf("the renewal did not survive the older Pane's rewrite: %+v, %v", got, err)
	}
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team {
		settleClaims(&l[0], nil, now)
		return l
	}); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if !strings.Contains(string(raw), `"uid": "C"`) || !strings.Contains(string(raw), `"flavour": 7`) {
		t.Errorf("settling the claims dropped the renewed child or its unknown field:\n%s", raw)
	}
	// Once the child has its block the renewal is not kept.
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team { l[0].Children[0].Block = "8"; return l }); err != nil {
		t.Fatal(err)
	}
	if side, _ := os.ReadFile(teamSidecarPath(path)); strings.Contains(string(side), "renewals") {
		t.Errorf("a renewal outlived the start:\n%s", side)
	}
}

func TestATeamIsWrittenWhenOnlyTheSidecarCleanUpFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), TeamsFile)
	team := model.Team{ParentUID: "P", CoordinatorBlock: "5", Limit: 2, State: model.TeamRunning, Worktree: true, Children: []model.TeamChild{}}
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team { return append(l, team) }); err != nil {
		t.Fatal(err)
	}
	// A lock the sidecar's write cannot take: the team leaving needs no line added, only one dropped after the write.
	lock := teamSidecarPath(path) + ".lock"
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	next, note, err := (&Gateway{now: time.Now}).updateTeams(path, func([]model.Team) []model.Team { return nil })
	if err != nil || note == nil || len(next) != 0 {
		t.Fatalf("updateTeams = %+v, note %v, err %v", next, note, err)
	}
	if got, err := updateTeamsNow(path, func(l []model.Team) []model.Team { return l }); err != nil || len(got) != 0 {
		t.Errorf("the team is still on file or the update failed: %+v, %v", got, err)
	}
	var out model.TeamsDriven
	noteTeamWrite(&out, note)
	if !strings.Contains(out.Note, TeamSidecarFile) {
		t.Errorf("note %q", out.Note)
	}
}

func TestATeamKeepsTheFieldsOfARecordThisBinaryDoesNotKnow(t *testing.T) {
	path := filepath.Join(t.TempDir(), TeamsFile)
	raw := `{"teams":[{"parent_uid":"P","limit":2,"state":"running","children":[],"flavour":{"a":1}}]}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team { l[0].Limit = 3; return l }); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Teams []map[string]json.RawMessage `json:"teams"`
	}
	written, _ := os.ReadFile(path)
	if err := json.Unmarshal(written, &doc); err != nil || len(doc.Teams) != 1 {
		t.Fatalf("%s, %v", written, err)
	}
	var flavour bytes.Buffer
	_ = json.Compact(&flavour, doc.Teams[0]["flavour"])
	if flavour.String() != `{"a":1}` || string(doc.Teams[0]["limit"]) != "3" {
		t.Errorf("the rewrite lost an unknown field or the change:\n%s", written)
	}
}

func TestASidecarLineOfNoTeamIsDroppedOnceOlderThanTheClaimWindowButNotBefore(t *testing.T) {
	path := filepath.Join(t.TempDir(), TeamsFile)
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return clock }
	p := model.Team{ParentUID: "P", CoordinatorBlock: "5", Limit: 2, State: model.TeamRunning, Worktree: true, Children: []model.TeamChild{}}
	q := model.Team{ParentUID: "Q", CoordinatorBlock: "6", Limit: 2, State: model.TeamRunning, Children: []model.TeamChild{}}
	if _, _, err := (&Gateway{now: now}).updateTeams(path, func(l []model.Team) []model.Team { return append(l, p, q) }); err != nil {
		t.Fatal(err)
	}
	// An older Pane ends the team on P, and the line stays; another Pane has recorded a line for R and not yet written teams.json.
	raw, _ := json.Marshal(teamsDoc{Teams: []model.Team{q}})
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := recordTeamSidecar(path, clock, []model.Team{{ParentUID: "R", CoordinatorBlock: "7", Worktree: true}}); err != nil {
		t.Fatal(err)
	}
	touch := func() {
		t.Helper()
		if _, _, err := (&Gateway{now: now}).updateTeams(path, func(l []model.Team) []model.Team { return l }); err != nil {
			t.Fatal(err)
		}
	}
	has := func(block string) bool {
		side, _ := os.ReadFile(teamSidecarPath(path))
		return strings.Contains(string(side), `"coordinator_block": "`+block+`"`)
	}
	clock = clock.Add(model.TeamPendingMaxAge - time.Second)
	touch()
	if !has("5") || !has("7") {
		t.Fatal("a line was dropped inside the claim window")
	}
	clock = clock.Add(2 * time.Second)
	touch()
	if has("5") || has("7") {
		t.Errorf("a line no team holds outlived the claim window")
	}
}

func TestAFailedWriteOfTeamsLeavesTheCurrentTeamsSidecarLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), TeamsFile)
	b2 := model.Team{ParentUID: "P", CoordinatorBlock: "b2", Limit: 2, State: model.TeamRunning, Worktree: true, Children: []model.TeamChild{}}
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team { return append(l, b2) }); err != nil {
		t.Fatal(err)
	}
	// This Pane works from a list that still has the earlier instance b1 of the parent; recording it must not touch b2's line.
	stale := model.Team{ParentUID: "P", CoordinatorBlock: "b1", Limit: 2, State: model.TeamRunning, Children: []model.TeamChild{}}
	if err := recordTeamSidecar(path, time.Now(), []model.Team{stale}); err != nil {
		t.Fatal(err)
	}
	doc, err := readJSONDoc[teamSidecarDoc](teamSidecarPath(path))
	if err != nil || len(doc.Teams) != 1 || doc.Teams[0].CoordinatorBlock != "b2" || !doc.Teams[0].Worktree {
		t.Fatalf("b2's line after the stale record: %+v, %v", doc, err)
	}
}

func TestTheFirstUpdateOfASharedCheckoutTeamWritesNoSidecar(t *testing.T) {
	path := filepath.Join(t.TempDir(), TeamsFile)
	team := model.Team{ParentUID: "P", CoordinatorBlock: "5", Limit: 2, State: model.TeamRunning, Children: []model.TeamChild{}}
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team { return append(l, team) }); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{TeamSidecarFile, TeamSidecarFile + ".lock"} {
		if _, err := os.Stat(filepath.Join(filepath.Dir(path), name)); err == nil {
			t.Errorf("%s was written for a team with nothing to keep", name)
		}
	}
}

func TestPausingATeamSaysWhenOnlyTheSidecarCleanUpFailed(t *testing.T) {
	path := filepath.Join(t.TempDir(), TeamsFile)
	renewed := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	team := model.Team{ParentUID: "P", CoordinatorBlock: "5", Limit: 2, State: model.TeamRunning, Children: []model.TeamChild{{UID: "C", StartedAt: renewed, RenewedAt: renewed}}}
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team { return append(l, team) }); err != nil {
		t.Fatal(err)
	}
	// The child now has its block, so the renewal is to be pruned after the write, and the sidecar lock cannot be taken.
	lock := teamSidecarPath(path) + ".lock"
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"teams":[{"parent_uid":"P","coordinator_block":"5","limit":2,"state":"running","children":[{"uid":"C","started_at":"2026-11-30T12:00:00Z","block":"8"}]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, note, err := (&Gateway{now: time.Now}).writeTeamPaused(path, "P", true)
	if err != nil || note == nil || teamWriteNote(note) == "" {
		t.Fatalf("writeTeamPaused: note %v, err %v", note, err)
	}
}

// updateTeamsNow is the update on the wall clock, for tests that care for nothing else.
func updateTeamsNow(path string, change func([]model.Team) []model.Team) ([]model.Team, error) {
	next, _, err := (&Gateway{now: time.Now}).updateTeams(path, change)
	return next, err
}

func TestAWriteKeepsTheSidecarLineAnotherInstanceOfTheParentJustRecorded(t *testing.T) {
	path := filepath.Join(t.TempDir(), TeamsFile)
	b1 := model.Team{ParentUID: "P", CoordinatorBlock: "b1", Limit: 2, State: model.TeamRunning, Children: []model.TeamChild{}}
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team { return append(l, b1) }); err != nil {
		t.Fatal(err)
	}
	// Another Pane has recorded the line of a new instance of the parent and not yet written teams.json; this Pane's list still has b1.
	if err := recordTeamSidecar(path, time.Now(), []model.Team{{ParentUID: "P", CoordinatorBlock: "b2", Worktree: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := updateTeamsNow(path, func(l []model.Team) []model.Team { return l }); err != nil {
		t.Fatal(err)
	}
	doc, err := readJSONDoc[teamSidecarDoc](teamSidecarPath(path))
	if err != nil || len(doc.Teams) != 1 || doc.Teams[0].CoordinatorBlock != "b2" {
		t.Errorf("the sidecar after the write: %+v, %v", doc, err)
	}
}

func TestEveryProgramCanMakeATeam(t *testing.T) {
	for _, p := range []program.Program{program.Claude, program.Pi, program.Codex} {
		if !p.Abilities().Has(program.LeadsTeam) {
			continue // Codex on Windows
		}
		if reason := teamRefusal(AgentSettings{Command: []string{string(p)}}, "dana"); reason != "" && strings.Contains(reason, "team of") {
			t.Errorf("%s: %s", p, reason)
		}
	}
}
