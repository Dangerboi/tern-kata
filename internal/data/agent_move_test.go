package data

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

// ranLast records the process the agent of prompt was last run by.
func ranLast(t *testing.T, prompt string, pid int, started uint64) {
	t.Helper()
	if err := os.WriteFile(prompt+AgentPidSuffix, fmt.Appendf(nil, "%d %d\n", pid, started), 0o600); err != nil {
		t.Fatal(err)
	}
}

// gonePid is a process that has ended.
func gonePid(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// mapped writes a prompt file and the entry of its agent, in block, to a state folder.
func mapped(t *testing.T, state string, e model.AgentEntry) model.AgentEntry {
	t.Helper()
	prompt, err := writeAgentPrompt(filepath.Join(state, AgentPromptsFolder), "", "task")
	if err != nil {
		t.Fatal(err)
	}
	e.PromptFile = prompt
	if _, err := UpdateAgents(filepath.Join(state, AgentsFile), func(list []model.AgentEntry) []model.AgentEntry { return append(list, e) }); err != nil {
		t.Fatal(err)
	}
	return e
}

func entryOf(t *testing.T, state, prompt string) model.AgentEntry {
	t.Helper()
	entries, err := ReadAgents(filepath.Join(state, AgentsFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.PromptFile == prompt {
			return e
		}
	}
	t.Fatalf("no entry for %s in %+v", prompt, entries)
	return model.AgentEntry{}
}

func TestAnAgentsEntryFollowsItsRunIntoAnotherShell(t *testing.T) {
	f := newRecordFixture(t, "")
	e := f.start(t, model.AgentBackground).Entry
	// The start block's program has exited and the block stays open.
	ternScript(f.gateway, map[string]func() ([]byte, error){
		"ls":    ternOut(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[{"id":7},{"id":31,"exited":1},{"id":44},{"id":55}]}]}]}`),
		"close": ternOut(""),
	})
	move := func(block string) {
		t.Helper()
		ranLast(t, e.PromptFile, gonePid(t), 1)
		if runsIn, heldBy, err := f.gateway.MoveAgent(t.Context(), f.work, e.PromptFile, block); runsIn != "" || heldBy != "" || err != nil {
			t.Fatalf("runs in %q, %v", runsIn, err)
		}
	}
	move("44")

	got := entryOf(t, f.state, e.PromptFile)
	if got.Block != "44" || got.Address != "dana/omp-44" || got.Background || got.Open || !got.Moved || got.Placement != model.AgentTab {
		t.Fatalf("entry %+v", got)
	}
	if records := f.records(t); len(records) != 1 || records[0].Block != "44" || records[0].Address != "dana/omp-44" {
		t.Fatalf("records %+v", records)
	}
	if raw, _ := os.ReadFile(e.PromptFile + AgentPidSuffix); !strings.HasPrefix(string(raw), fmt.Sprintf("%d ", os.Getpid())) {
		t.Fatalf("recorded %q", raw)
	}
	// The shell is the person's: nothing closes it on its own, and the person's stop does.
	if closed := as[model.AgentClosed](t, run(t, f.gateway, model.CloseAgent{Block: "44"})); !closed.Kept {
		t.Fatalf("closed %+v", closed)
	}
	move("55")
	move("31")
	if got := entryOf(t, f.state, e.PromptFile); got.Block != "31" || got.Address != "dana/omp-31" {
		t.Fatalf("moved back %+v", got)
	}
	if records := f.records(t); len(records) != 1 || records[0].Block != "31" {
		t.Fatalf("records after moving back %+v", records)
	}
	move("44")
	if stopped := as[model.AgentStopped](t, run(t, f.gateway, model.StopAgent{Block: "44"})); stopped.Err != nil || len(stopped.Agents) != 0 {
		t.Fatalf("stop %+v", stopped)
	}
	if _, err := os.Stat(e.PromptFile + AgentPidSuffix); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the process record stayed: %v", err)
	}
}

func TestAnAgentsEntryMovesOnlyWhenItsLastRunIsGone(t *testing.T) {
	const open, exited = `{"id":31}`, `{"id":31,"exited":1}`
	now, _ := worker.ProcessStarted(os.Getpid())
	for name, c := range map[string]struct {
		pid     int // 0: a run that recorded no process
		started uint64
		block31 string // what Tern lists of the entry's block; "" leaves it out
		ternErr bool
		moves   bool
	}{
		"its process runs":                          {pid: os.Getpid(), started: now, block31: exited},
		"its process ended":                         {pid: -1, block31: open, moves: true},
		"its pid was reused":                        {pid: os.Getpid(), started: now + 1, block31: open, moves: true},
		"no process recorded, its block exited":     {block31: exited, moves: true},
		"no process recorded, its block is gone":    {moves: true},
		"no process recorded, its block is open":    {block31: open},
		"no process recorded, tern does not answer": {ternErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			g, dirs := agentGateway(t)
			e := mapped(t, dirs.State, model.AgentEntry{Block: "31"})
			blocks := `{"id":44}`
			if c.block31 != "" {
				blocks += "," + c.block31
			}
			ls := ternOut(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[` + blocks + `]}]}]}`)
			if c.ternErr {
				ls = func() ([]byte, error) { return nil, errors.New("no window") }
			}
			ternScript(g, map[string]func() ([]byte, error){"ls": ls})
			switch c.pid {
			case -1:
				ranLast(t, e.PromptFile, gonePid(t), 1)
			case 0:
			default:
				ranLast(t, e.PromptFile, c.pid, c.started)
			}
			before, _ := os.ReadFile(e.PromptFile + AgentPidSuffix)
			runsIn, _, err := g.MoveAgent(t.Context(), "", e.PromptFile, "44")
			if err != nil {
				t.Fatal(err)
			}
			got := entryOf(t, dirs.State, e.PromptFile)
			after, _ := os.ReadFile(e.PromptFile + AgentPidSuffix)
			switch {
			case c.moves && (runsIn != "" || got.Block != "44" || got.Address != ""):
				t.Fatalf("runs in %q, entry %+v", runsIn, got)
			case !c.moves && (runsIn != "31" || got.Block != "31" || got.Moved || string(after) != string(before)):
				t.Fatalf("runs in %q, entry %+v, record %q then %q", runsIn, got, before, after)
			}
		})
	}
}

func TestARunInTheAgentsOwnShellOnlyRecordsItsProcess(t *testing.T) {
	g, dirs := agentGateway(t)
	e := mapped(t, dirs.State, model.AgentEntry{Block: "31", Background: true})
	for name, prompt := range map[string]string{"its own block": e.PromptFile, "before its entry is written": mapped(t, dirs.State, model.AgentEntry{Block: "9"}).PromptFile} {
		block := "31"
		if name != "its own block" {
			block = "9"
			if _, err := UpdateAgents(filepath.Join(dirs.State, AgentsFile), func(list []model.AgentEntry) []model.AgentEntry { return list[:1] }); err != nil {
				t.Fatal(err)
			}
		}
		if runsIn, _, err := g.MoveAgent(t.Context(), "", prompt, block); runsIn != "" || err != nil {
			t.Fatalf("%s: %q, %v", name, runsIn, err)
		}
		if raw, _ := os.ReadFile(prompt + AgentPidSuffix); !strings.HasPrefix(string(raw), fmt.Sprintf("%d ", os.Getpid())) {
			t.Errorf("%s: recorded %q", name, raw)
		}
	}
	if got := entryOf(t, dirs.State, e.PromptFile); got.Moved || !got.Background {
		t.Errorf("entry %+v", got)
	}
}

func TestOfTwoRunsStartedAtOnceOnlyOneTakesTheAgent(t *testing.T) {
	g, dirs := agentGateway(t)
	for range 20 {
		_ = os.Remove(filepath.Join(dirs.State, AgentsFile))
		e := mapped(t, dirs.State, model.AgentEntry{Block: "31"})
		ranLast(t, e.PromptFile, gonePid(t), 1)
		var wg sync.WaitGroup
		blocks := []string{"44", "45"}
		runsIn := make([]string, len(blocks))
		for i, block := range blocks {
			wg.Go(func() { runsIn[i], _, _ = g.MoveAgent(t.Context(), "", e.PromptFile, block) })
		}
		wg.Wait()
		got := entryOf(t, dirs.State, e.PromptFile).Block
		if !(got == "44" && runsIn[0] == "" && runsIn[1] == "44" || got == "45" && runsIn[1] == "" && runsIn[0] == "45") {
			t.Fatalf("entry in %s, the runs were told %q", got, runsIn)
		}
	}
}

func TestAMovedTeamChildStillHoldsItsPlace(t *testing.T) {
	h := newTeamHost(t, 2)
	h.startTeam(1)
	h.drive(h.gateway)
	child := h.team().Children[0]
	entries, err := ReadAgents(h.agentsFile())
	if err != nil {
		t.Fatal(err)
	}
	var e model.AgentEntry
	for _, entry := range entries {
		if entry.Block == child.Block {
			e = entry
		}
	}
	ranLast(t, e.PromptFile, gonePid(t), 1)
	runs := h.runCount()
	if _, _, err := h.gateway.MoveAgent(t.Context(), h.workspace, e.PromptFile, "900"); err != nil {
		t.Fatal(err)
	}
	if got := h.team().Children[0].Block; got != "900" {
		t.Fatalf("the child is in block %s", got)
	}
	h.drive(h.gateway)
	if h.runCount() != runs {
		t.Errorf("the team started another child: %v", h.runLines())
	}
}

func TestACrunchRunFollowsItsLeadIntoAnotherShell(t *testing.T) {
	for name, pausedFirst := range map[string]bool{"while it runs": false, "after it was paused for a gone lead": true} {
		t.Run(name, func(t *testing.T) {
			h := newDriveHost(t)
			got := h.begin()
			old := got.Lead.Block
			task := h.issue("Worked by an agent of its own", 1)
			h.edit(func(r *model.CrunchRun) error {
				r.Issues = append(r.Issues, model.CrunchIssue{UID: task, Ref: "demo#task", Stage: model.CrunchPrepared, LeadBlock: old})
				if pausedFirst {
					r.PauseFor(model.CrunchPauseLeadGone, "The lead's block is gone.")
				}
				return nil
			})
			ranLast(t, got.Lead.PromptFile, gonePid(t), 1)
			if _, _, err := h.gateway.MoveAgent(t.Context(), h.workspace, got.Lead.PromptFile, "900"); err != nil {
				t.Fatal(err)
			}
			h.setLs("7", "900")
			r := h.record()
			lead := "omp-900"
			if r.LeadBlock != "900" || !strings.HasSuffix(r.LeadAddress, lead) || r.LeadTeammate != lead || len(r.PastTeammates) != 1 {
				t.Fatalf("run %+v", r)
			}
			if issue := r.Issue(task); issue.LeadBlock != "900" {
				t.Errorf("the Issue's lead is %s", issue.LeadBlock)
			}
			if !pausedFirst {
				h.drive(h.gateway)
				if r = h.record(); r.State != model.CrunchRunning {
					t.Errorf("the run is %s (%s)", r.State, r.PauseNote)
				}
				return
			}
			runs := h.runCount()
			cmd := h.startCmd()
			cmd.Resume = true
			resumed := as[model.CrunchStarted](t, run(t, h.gateway, cmd))
			if resumed.Err != nil || !resumed.Resumed || h.runCount() != runs {
				t.Errorf("resume %+v, %d starts", resumed, h.runCount()-runs)
			}
		})
	}
}

func TestABlockHoldsOneAgentsEntry(t *testing.T) {
	now, _ := worker.ProcessStarted(os.Getpid())
	for name, c := range map[string]struct {
		from  string // the block of the agent's own entry; "44" is a run again in its block
		alive bool   // the other agent's process runs
	}{
		"moving where an agent is gone":                 {from: "31"},
		"moving where an agent still runs":              {from: "31", alive: true},
		"run again where an agent took its block":       {from: "44", alive: true},
		"run again where an agent that took it is gone": {from: "44"},
	} {
		t.Run(name, func(t *testing.T) {
			g, dirs := agentGateway(t)
			other := mapped(t, dirs.State, model.AgentEntry{Block: "44", IssueRef: "demo#other"})
			ours := mapped(t, dirs.State, model.AgentEntry{Block: c.from, IssueRef: "demo#ours"})
			ranLast(t, ours.PromptFile, gonePid(t), 1)
			if c.alive {
				ranLast(t, other.PromptFile, os.Getpid(), now)
			} else {
				ranLast(t, other.PromptFile, gonePid(t), 1)
			}
			before, _ := os.ReadFile(ours.PromptFile + AgentPidSuffix)
			runsIn, heldBy, err := g.MoveAgent(t.Context(), "", ours.PromptFile, "44")
			if err != nil || runsIn != "" {
				t.Fatalf("runs in %q, %v", runsIn, err)
			}
			entries, err := ReadAgents(filepath.Join(dirs.State, AgentsFile))
			if err != nil {
				t.Fatal(err)
			}
			if c.alive {
				after, _ := os.ReadFile(ours.PromptFile + AgentPidSuffix)
				if heldBy != "demo#other" || len(entries) != 2 || entryOf(t, dirs.State, ours.PromptFile).Block != c.from || string(after) != string(before) {
					t.Fatalf("held by %q, entries %+v", heldBy, entries)
				}
				return
			}
			if heldBy != "" || len(entries) != 1 || entries[0].PromptFile != ours.PromptFile || entries[0].Block != "44" {
				t.Fatalf("held by %q, entries %+v", heldBy, entries)
			}
			// The replaced agent's line runs on unlisted, and takes nothing back.
			if _, err := os.Stat(other.PromptFile); err != nil {
				t.Errorf("its prompt file went: %v", err)
			}
			if _, _, err := g.MoveAgent(t.Context(), "", other.PromptFile, "44"); err != nil {
				t.Fatal(err)
			}
			if left, _ := ReadAgents(filepath.Join(dirs.State, AgentsFile)); len(left) != 1 || left[0].PromptFile != ours.PromptFile {
				t.Errorf("entries %+v", left)
			}
		})
	}
}

func TestStopAfterAnAgentReplacedAnotherReachesOnlyIt(t *testing.T) {
	f := newRecordFixture(t, "")
	first := f.start(t, model.AgentSplit).Entry
	// Another Issue's agent, gone from the shell it was in, which is the one this agent's line now runs in.
	otherUID := createIssue(t, f.gateway, f.work, f.project, "Another")
	other := mapped(t, f.state, model.AgentEntry{Block: "44", IssueUID: otherUID, IssueRef: "demo#other", ProjectID: f.project.ID, Address: "dana/omp-44", Actor: "dana"})
	if _, err := f.gateway.publishAgent(t.Context(), f.work, agentDirs{config: filepath.Dir(f.state), state: f.state}, filepath.Join(f.state, AgentsFile), other); err != nil {
		t.Fatal(err)
	}
	otherRecords := func() int {
		return len(model.AgentRecords(issueFixture{kata: f.kata}.issue(t, otherUID).Metadata))
	}
	if otherRecords() != 1 {
		t.Fatal("no record to remove")
	}
	ranLast(t, other.PromptFile, gonePid(t), 1)
	ranLast(t, first.PromptFile, gonePid(t), 1)
	if _, _, err := f.gateway.MoveAgent(t.Context(), f.work, first.PromptFile, "44"); err != nil {
		t.Fatal(err)
	}
	if n := otherRecords(); n != 0 {
		t.Errorf("the replaced agent keeps %d records", n)
	}
	stopped := as[model.AgentStopped](t, run(t, f.gateway, model.StopAgent{Block: "44"}))
	if stopped.Err != nil || len(stopped.Agents) != 0 {
		t.Fatalf("stop %+v", stopped)
	}
	if len(f.records(t)) != 0 {
		t.Errorf("records %+v", f.records(t))
	}
}
