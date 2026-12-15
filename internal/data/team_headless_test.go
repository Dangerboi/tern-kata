package data

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// headlessHost is a team host whose Tern lists the blocks it is told to, and whose Project has a checkout in agent.toml: a drive
// with no Pane starts its children there.
type headlessHost struct {
	*teamHost
	checkout string
	lsMu     sync.Mutex
	ls       string
	lsErr    error
	lsCalls  int
}

func lsListing(blocks ...string) string {
	var list []string
	for _, b := range blocks {
		if id, exited, ok := strings.Cut(b, ":exited"); ok {
			_ = exited
			list = append(list, fmt.Sprintf(`{"id":%s,"exited":1}`, id))
		} else {
			list = append(list, fmt.Sprintf(`{"id":%s}`, b))
		}
	}
	return `{"sessions":[{"id":1,"name":"main","shown":true,"tabs":[{"id":2,"blocks":[` + strings.Join(list, ",") + `]}]}]}`
}

func newHeadlessHost(t *testing.T, children int) *headlessHost {
	t.Helper()
	h := &headlessHost{teamHost: newTeamHost(t, children), checkout: t.TempDir()}
	toml := fmt.Sprintf("[projects.demo]\ncheckout = %q\n", filepath.ToSlash(h.checkout))
	if err := os.WriteFile(filepath.Join(h.dirs.Config, AgentConfigFile), []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	h.serve(h.gateway)
	return h
}

// serve makes g answer `ls` from the host's listing and everything else as the team host does.
func (h *headlessHost) serve(g *Gateway) {
	inner := g.runTern
	g.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "inspect" {
			return []byte(`{"clients":[]}`), nil
		}
		if args[0] == "ls" {
			h.lsMu.Lock()
			defer h.lsMu.Unlock()
			h.lsCalls++
			return []byte(h.ls), h.lsErr
		}
		return inner(ctx, args)
	}
}

func (h *headlessHost) another() *Gateway {
	g := h.teamHost.another()
	h.serve(g)
	return g
}

func (h *headlessHost) setLs(blocks ...string) {
	h.lsMu.Lock()
	defer h.lsMu.Unlock()
	h.ls, h.lsErr = lsListing(blocks...), nil
}

func (h *headlessHost) headless(g *Gateway) model.TeamsDriven {
	h.t.Helper()
	return as[model.TeamsDriven](h.t, run(h.t, g, model.DriveTeams{Workspace: h.workspace, Headless: true}))
}

// started is a team of limit children, its coordinator started by a Pane, its listing showing the coordinator.
func (h *headlessHost) started(limit int) model.AgentEntry {
	h.t.Helper()
	coordinator := h.startTeam(limit)
	if coordinator.Err != nil {
		h.t.Fatal(coordinator.Err)
	}
	h.setLs("7", coordinator.Entry.Block)
	return coordinator.Entry
}

func TestAHeadlessDriveStartsTheNextChildInTheCheckoutAgentTomlNames(t *testing.T) {
	h := newHeadlessHost(t, 2)
	h.started(1)
	got := h.headless(h.gateway)
	if got.Err != nil || len(got.Started) != 1 {
		t.Fatalf("drive %+v", got)
	}
	lines := h.runLines()
	if last := lines[len(lines)-1]; !strings.Contains(last, h.checkout) || strings.Contains(last, h.workspace) {
		t.Fatalf("the child ran %q, want it in agent.toml's checkout %s, not the folder the drive was asked from (%s)", last, h.checkout, h.workspace)
	}
	if got.Started[0].PaneBlock != "" {
		t.Fatalf("entry %+v: a drive with no Pane has no starting Pane to name", got.Started[0])
	}
}

func TestAHeadlessDriveLeavesATeamWithNoRecordedActorToAPane(t *testing.T) {
	h := newHeadlessHost(t, 1)
	h.started(1)
	if _, err := updateTeamsNow(h.teamsFile(), func(l []model.Team) []model.Team { l[0].Actor = ""; return l }); err != nil {
		t.Fatal(err)
	}
	ran := h.runCount()
	got := h.headless(h.gateway)
	if got.Err != nil || len(got.Started) != 0 || h.runCount() != ran || len(h.team().Children) != 0 {
		t.Fatalf("drive %+v after %d runs, team %+v: a team with no recorded actor is a Pane's to drive", got, h.runCount(), h.team())
	}
}

func TestAHeadlessDriveRetiresATeamWithNoRecordedActorWhoseCoordinatorIsGone(t *testing.T) {
	h := newHeadlessHost(t, 1)
	h.started(1)
	if _, err := updateTeamsNow(h.teamsFile(), func(l []model.Team) []model.Team { l[0].Actor = ""; return l }); err != nil {
		t.Fatal(err)
	}
	h.setLs("7")
	if got := h.headless(h.gateway); got.Err != nil {
		t.Fatal(got.Err)
	}
	if teams, err := ReadTeams(h.teamsFile()); err != nil || len(teams) != 0 {
		t.Fatalf("teams.json %+v, %v", teams, err)
	}
}

func TestAHeadlessDriveStartsAChildUnderItsTeamsRecordedActor(t *testing.T) {
	h := newHeadlessHost(t, 1)
	h.started(1)
	got := as[model.TeamsDriven](t, run(t, h.gateway, model.DriveTeams{Workspace: h.workspace, Headless: true, Actor: "erin", PaneBlock: "7", BoundProjectID: h.project.ID}))
	if got.Err != nil || len(got.Started) != 1 || got.Started[0].Actor != "dana" || got.Started[0].PaneBlock != "" {
		t.Fatalf("drive %+v, want the child started under dana, the team's actor, whatever the command names", got)
	}
}

func TestAHeadlessDriveFreesTheSlotOfAChildListedAsExitedAndKeepsItsEntry(t *testing.T) {
	h := newHeadlessHost(t, 2)
	coordinator := h.started(1)
	first := h.headless(h.gateway)
	if len(first.Started) != 1 {
		t.Fatalf("first drive %+v", first)
	}
	child := first.Started[0]
	h.setLs("7", coordinator.Block, child.Block)
	if again := h.headless(h.gateway); len(again.Started) != 0 {
		t.Fatalf("a child that is alive holds its place, started %+v", again.Started)
	}
	h.setLs("7", coordinator.Block, child.Block+":exited")
	next := h.headless(h.gateway)
	if len(next.Started) != 1 || next.Started[0].IssueUID == child.IssueUID {
		t.Fatalf("started %+v, want the second child once the first is listed as exited", next.Started)
	}
	entries, _ := ReadAgents(h.agentsFile())
	if !slices_ContainsBlock(entries, child.Block) {
		t.Fatalf("entries %+v: an exited block still listed keeps its entry until it closes", entries)
	}
}

func slices_ContainsBlock(entries []model.AgentEntry, block string) bool {
	for _, e := range entries {
		if e.Block == block {
			return true
		}
	}
	return false
}

func TestAHeadlessDriveRetiresTheEntryOfABlockTernNoLongerListsAndItsPromptFile(t *testing.T) {
	h := newHeadlessHost(t, 1)
	coordinator := h.started(1)
	prompt := filepath.Join(t.TempDir(), "prompt.md")
	if err := os.WriteFile(prompt, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	seedAgent(t, h.dirs, model.AgentEntry{IssueUID: "u-gone", IssueRef: "demo#gone", Block: "555", PromptFile: prompt, Background: true})
	h.setLs("7", coordinator.Block)
	got := h.headless(h.gateway)
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	entries, _ := ReadAgents(h.agentsFile())
	if slices_ContainsBlock(entries, "555") || !slices_ContainsBlock(entries, coordinator.Block) {
		t.Fatalf("entries %+v, want the unlisted block's entry retired and the listed coordinator kept", entries)
	}
	if _, err := os.Stat(prompt); !os.IsNotExist(err) {
		t.Fatalf("prompt file: %v, want it removed with its entry", err)
	}
}

func TestAHeadlessDriveStopsATeamWhoseCoordinatorIsGoneAndEndsItWhenNoChildRuns(t *testing.T) {
	h := newHeadlessHost(t, 1)
	coordinator := h.started(1)
	child := h.headless(h.gateway).Started[0]
	h.setLs("7", child.Block)
	if got := h.headless(h.gateway); got.Err != nil || len(got.Started) != 0 {
		t.Fatalf("drive %+v", got)
	}
	if team := h.team(); team.State != model.TeamStopping {
		t.Fatalf("team %+v, want stopping while a child runs", team)
	}
	h.setLs("7")
	if got := h.headless(h.gateway); got.Err != nil {
		t.Fatal(got.Err)
	}
	if teams, err := ReadTeams(h.teamsFile()); err != nil || len(teams) != 0 {
		t.Fatalf("teams.json %+v, %v", teams, err)
	}
	_ = coordinator
}

func TestAHeadlessDriveEndsATeamWhoseChildrenAreDone(t *testing.T) {
	h := newHeadlessHost(t, 1)
	h.started(1)
	child := h.headless(h.gateway).Started[0]
	h.close(h.children[0])
	h.setLs("7", h.team().CoordinatorBlock, child.Block+":exited")
	if got := h.headless(h.gateway); got.Err != nil || len(got.Failures) != 0 {
		t.Fatalf("drive %+v", got)
	}
	if teams, err := ReadTeams(h.teamsFile()); err != nil || len(teams) != 0 {
		t.Fatalf("teams.json %+v, %v: the end message is written and the record removed", teams, err)
	}
}

func TestTwoHeadlessDrivesStartAChildOnce(t *testing.T) {
	h := newHeadlessHost(t, 3)
	h.started(2)
	drivers := []*Gateway{h.gateway, h.another(), h.another()}
	var wg sync.WaitGroup
	for _, g := range drivers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.headless(g)
		}()
	}
	wg.Wait()
	if team := h.team(); len(team.Children) != 2 || h.runCount() != 3 {
		t.Fatalf("team %+v after %d runs, want two children and the coordinator, each started once", team, h.runCount())
	}
}

func TestAHeadlessDriveChangesNothingWhenTernListsNoBlockOrCannotBeAsked(t *testing.T) {
	for name, fail := range map[string]func(h *headlessHost){
		"zero blocks": func(h *headlessHost) { h.setLs() },
		"ls fails": func(h *headlessHost) {
			h.lsMu.Lock()
			defer h.lsMu.Unlock()
			h.lsErr = fmt.Errorf("tern is not running")
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHeadlessHost(t, 1)
			h.started(1)
			fail(h)
			ran := h.runCount()
			beforeAgents, _ := ReadAgents(h.agentsFile())
			got := h.headless(h.gateway)
			afterAgents, _ := ReadAgents(h.agentsFile())
			if got.Err == nil || len(got.Started) != 0 || h.runCount() != ran || len(afterAgents) != len(beforeAgents) || h.team().State != model.TeamRunning {
				t.Fatalf("drive %+v: a listing that cannot be trusted must change nothing and say so", got)
			}
		})
	}
}

func TestAHeadlessDriveWithNothingToDriveAsksNobody(t *testing.T) {
	h := newHeadlessHost(t, 0)
	got := h.headless(h.gateway)
	if got.Err != nil || len(got.Started) != 0 || h.lsCalls != 0 || h.runCount() != 0 {
		t.Fatalf("drive %+v, %d ls, %d runs", got, h.lsCalls, h.runCount())
	}
}

func TestAHeadlessDriveClaimsNoChildWhenNoCheckoutIsKnown(t *testing.T) {
	h := newHeadlessHost(t, 1)
	h.started(1)
	if err := os.Remove(filepath.Join(h.dirs.Config, AgentConfigFile)); err != nil {
		t.Fatal(err)
	}
	ran := h.runCount()
	got := h.headless(h.gateway)
	if len(got.Started) != 0 || h.runCount() != ran || len(h.team().Children) != 0 {
		t.Fatalf("drive %+v, team %+v: no checkout means no claim, which would keep a Pane from starting the child for two minutes", got, h.team())
	}
}

func TestAHeadlessDriveKeepsDrivingTheOtherTeamsWhenOneFails(t *testing.T) {
	h := newHeadlessHost(t, 1)
	h.started(1)
	if _, err := updateTeamsNow(h.teamsFile(), func(l []model.Team) []model.Team {
		broken := l[0]
		broken.ParentUID, broken.ParentRef, broken.CoordinatorBlock = "01YYYYYYYYYYYYYYYYYYYYYYYY", "demo#broken", "9999"
		return append([]model.Team{broken}, l...)
	}); err != nil {
		t.Fatal(err)
	}
	got := h.headless(h.gateway)
	if len(got.Started) != 1 {
		t.Fatalf("drive %+v: a team the drive cannot move must not starve the next", got)
	}
}

// The listing a drop is confirmed with is as untrusted as the first: an entry goes only on a listing that shows blocks.
func TestAHeadlessDriveRetiresNothingWhenTheConfirmingListingIsEmptyOrFails(t *testing.T) {
	for name, second := range map[string]func(h *headlessHost){
		"zero blocks": func(h *headlessHost) { h.ls = lsListing() },
		"ls fails":    func(h *headlessHost) { h.lsErr = fmt.Errorf("tern is not running") },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHeadlessHost(t, 1)
			coordinator := h.started(1)
			prompt := filepath.Join(t.TempDir(), "prompt.md")
			if err := os.WriteFile(prompt, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			seedAgent(t, h.dirs, model.AgentEntry{IssueUID: "u-gone", IssueRef: "demo#gone", Block: "555", PromptFile: prompt, Background: true})
			h.setLs("7", coordinator.Block)
			inner := h.gateway.runTern
			asked := 0
			h.gateway.runTern = func(ctx context.Context, args []string) ([]byte, error) {
				if len(args) > 0 && args[0] == "ls" {
					h.lsMu.Lock()
					asked++
					if asked == 2 {
						second(h)
					}
					h.lsMu.Unlock()
				}
				return inner(ctx, args)
			}
			got := h.headless(h.gateway)
			entries, _ := ReadAgents(h.agentsFile())
			if _, err := os.Stat(prompt); err != nil || !slices_ContainsBlock(entries, "555") || !slices_ContainsBlock(entries, coordinator.Block) {
				t.Fatalf("entries %+v, prompt file %v: nothing may be retired on a confirming listing that shows no block (drive %+v, %d ls)", entries, err, got, asked)
			}
		})
	}
}

// An entry's block is judged exited on the listing the drive confirms with, not on the first one: a block the first listing omits
// but the confirming one shows is alive, so its team keeps running.
func TestAHeadlessDriveJudgesExitedOnTheConfirmingListing(t *testing.T) {
	h := newHeadlessHost(t, 1)
	coordinator := h.started(1)
	child := h.headless(h.gateway).Started[0]
	h.setLs("7", coordinator.Block, child.Block)
	withBoth := h.ls
	h.ls = lsListing("7", child.Block)
	inner := h.gateway.runTern
	asked := 0
	h.gateway.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		if len(args) > 0 && args[0] == "ls" {
			h.lsMu.Lock()
			asked++
			if asked == 2 {
				h.ls = withBoth
			}
			h.lsMu.Unlock()
		}
		return inner(ctx, args)
	}
	got := h.headless(h.gateway)
	if got.Err != nil || asked < 2 {
		t.Fatalf("drive %+v after %d ls", got, asked)
	}
	if team := h.team(); team.State == model.TeamStopping {
		t.Fatalf("team %+v: the coordinator the confirming listing shows is alive", team)
	}
}
