package data

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/filelock"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

// ranLast records the one process that ran the agent of prompt, and in which block.
func ranLast(t *testing.T, prompt, block string, pid int, started uint64) {
	t.Helper()
	if err := os.WriteFile(prompt+AgentPidSuffix, fmt.Appendf(nil, "%d %d %s\n", pid, started, block), 0o600); err != nil {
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
	shell55 := `,{"id":55}`
	ternScript(f.gateway, map[string]func() ([]byte, error){
		"ls": func() ([]byte, error) {
			return []byte(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[{"id":7},{"id":31,"exited":1},{"id":44}` + shell55 + `]}]}]}`), nil
		},
		"close": ternOut(""),
	})
	move := func(block string) {
		t.Helper()
		ranLast(t, e.PromptFile, "31", gonePid(t), 1)
		if runsIn, heldBy, err := f.gateway.MoveAgent(t.Context(), f.work, e.PromptFile, block, nil); runsIn != "" || heldBy != "" || err != nil {
			t.Fatalf("runs in %q, %v", runsIn, err)
		}
	}
	move("44")

	got := entryOf(t, f.state, e.PromptFile)
	if got.Block != "44" || got.Address != "dana/omp-44" || got.Background || got.Open || got.MovedFrom != "31" || got.Placement != model.AgentTab {
		t.Fatalf("entry %+v", got)
	}
	if records := f.records(t); len(records) != 1 || records[0].Block != "44" || records[0].Address != "dana/omp-44" {
		t.Fatalf("records %+v", records)
	}
	if raw, _ := os.ReadFile(e.PromptFile + AgentPidSuffix); !strings.HasPrefix(string(raw), fmt.Sprintf("%d ", os.Getpid())) {
		t.Fatalf("recorded %q", raw)
	}
	// The shell is the person's: nothing closes it on its own, and the person's stop does.
	if closed := as[model.AgentClosed](t, run(t, f.gateway, model.CloseAgent{Block: "44", PromptFile: e.PromptFile})); !closed.Kept {
		t.Fatalf("closed %+v", closed)
	}
	move("55")
	shell55 = `,{"id":55,"exited":0}`
	move("31")
	if got := entryOf(t, f.state, e.PromptFile); got.Block != "31" || got.Address != "dana/omp-31" || got.MovedFrom != "" {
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

func TestAfterARestartTheAgentStaysInTheShellThatStartsItAgain(t *testing.T) {
	wait, poll := agentReturnWait, agentReturnPoll
	t.Cleanup(func() { agentReturnWait, agentReturnPoll = wait, poll })
	agentReturnPoll = 5 * time.Millisecond
	const open = `{"id":31},{"id":44},{"id":55}`
	for name, c := range map[string]struct {
		copyIn string        // the block whose copy starts first; the entry is in 55, and the agent was started in 31
		blocks string        // what Tern lists; "" when it does not answer
		starts bool          // the shell starts the agent again too
		wait   time.Duration // how long the copy may wait
		stays  bool
	}{
		"the shell starts it a moment later":                    {copyIn: "31", blocks: open, starts: true, wait: time.Minute, stays: true},
		"a refused copy of a third shell starts first":          {copyIn: "44", blocks: open, starts: true, wait: time.Minute, stays: true},
		"the shell starts it while Tern does not answer":        {copyIn: "31", starts: true, wait: time.Minute, stays: true},
		"it sleeps in the shell":                                {copyIn: "31", blocks: `{"id":31},{"id":55,"hibernated":true}`, wait: time.Minute, stays: true},
		"the shell sits at its prompt":                          {copyIn: "31", blocks: open, wait: 50 * time.Millisecond},
		"the shell was closed":                                  {copyIn: "31", blocks: `{"id":31}`, wait: 50 * time.Millisecond},
		"the shell's program exited":                            {copyIn: "31", blocks: `{"id":31},{"id":55,"exited":0}`, wait: time.Minute},
		"the shell does not start it, and Tern does not answer": {copyIn: "31", wait: 50 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			agentReturnWait = c.wait
			g, dirs := agentGateway(t)
			e := mapped(t, dirs.State, model.AgentEntry{Block: "55", MovedFrom: "31"})
			ended := gonePid(t)
			if err := os.WriteFile(e.PromptFile+AgentPidSuffix, fmt.Appendf(nil, "%d 1 55\n%d 1 44\n", ended, ended), 0o600); err != nil {
				t.Fatal(err)
			}
			looked := make(chan struct{}, 1000)
			ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) {
				looked <- struct{}{}
				if c.blocks == "" {
					return nil, errors.New("no window")
				}
				return []byte(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[` + c.blocks + `]}]}]}`), nil
			}})
			var wg sync.WaitGroup
			if c.starts {
				wg.Go(func() {
					<-looked
					if runsIn, _, err := g.MoveAgent(t.Context(), "", e.PromptFile, "55", nil); runsIn != "" || err != nil {
						t.Errorf("the shell's own copy: runs in %q, %v", runsIn, err)
					}
				})
			}
			runsIn, _, err := g.MoveAgent(t.Context(), "", e.PromptFile, c.copyIn, nil)
			wg.Wait()
			want, told := c.copyIn, ""
			if c.stays {
				want, told = "55", "55"
			}
			if got := entryOf(t, dirs.State, e.PromptFile); err != nil || runsIn != told || got.Block != want {
				t.Errorf("runs in %q, %v, entry in %s; want %s", runsIn, err, got.Block, want)
			}
			if raw, _ := os.ReadFile(e.PromptFile + AgentPidSuffix); !ranIn(raw, c.copyIn) || strings.Count(string(raw), " "+c.copyIn+"\n") != 1 {
				t.Errorf("recorded %q", raw)
			}
		})
	}
}

func TestOfTwoCopiesThatWaitForAnIdleShellOneTakesTheAgent(t *testing.T) {
	wait, poll := agentReturnWait, agentReturnPoll
	t.Cleanup(func() { agentReturnWait, agentReturnPoll = wait, poll })
	agentReturnWait, agentReturnPoll = 50*time.Millisecond, 5*time.Millisecond
	g, dirs := agentGateway(t)
	e := mapped(t, dirs.State, model.AgentEntry{Block: "55", MovedFrom: "31"})
	ended := gonePid(t)
	if err := os.WriteFile(e.PromptFile+AgentPidSuffix, fmt.Appendf(nil, "%d 1 55\n%d 1 44\n", ended, ended), 0o600); err != nil {
		t.Fatal(err)
	}
	g.runTern = func(context.Context, []string) ([]byte, error) { return nil, errors.New("no window") }
	blocks, runsIn, waited := []string{"31", "44"}, make([]string, 2), make([]string, 2)
	var wg, both sync.WaitGroup
	both.Add(len(blocks))
	for i, block := range blocks {
		wg.Go(func() {
			runsIn[i], _, _ = g.MoveAgent(t.Context(), "", e.PromptFile, block, func(shell string) {
				waited[i] = shell
				both.Done()
				both.Wait()
			})
		})
	}
	wg.Wait()
	got := entryOf(t, dirs.State, e.PromptFile).Block
	if !(got == "31" && runsIn[0] == "" && runsIn[1] == "31" || got == "44" && runsIn[1] == "" && runsIn[0] == "44") {
		t.Errorf("entry in %s, the copies were told %q", got, runsIn)
	}
	if waited[0] != "55" || waited[1] != "55" {
		t.Errorf("the copies waited for %q", waited)
	}
}

func TestACopyThatWaitsFollowsTheAgentToAnotherShell(t *testing.T) {
	for name, shell55 := range map[string]string{"asleep": `"hibernated":true`, "exited": `"exited":0`, "open": `"hibernated":false`} {
		t.Run(name, func(t *testing.T) {
			g, dirs := agentGateway(t)
			e := mapped(t, dirs.State, model.AgentEntry{Block: "55", MovedFrom: "31"})
			ranLast(t, e.PromptFile, "55", gonePid(t), 1)
			ternScript(g, map[string]func() ([]byte, error){"ls": ternOut(
				`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[{"id":31},{"id":55,` + shell55 + `},{"id":66,"hibernated":true}]}]}]}`)})
			// The person ran the agent in 66 meanwhile, where it is asleep now.
			runsIn, _, err := g.MoveAgent(t.Context(), "", e.PromptFile, "31", func(string) {
				if _, err := UpdateAgents(filepath.Join(dirs.State, AgentsFile), func(list []model.AgentEntry) []model.AgentEntry {
					list[0].Block = "66"
					return list
				}); err != nil {
					t.Error(err)
				}
			})
			if got := entryOf(t, dirs.State, e.PromptFile); runsIn != "66" || err != nil || got.Block != "66" {
				t.Errorf("runs in %q, %v, entry in %s", runsIn, err, got.Block)
			}
		})
	}
}

func TestACopyKeepsWaitingWhileAnotherRunHoldsTheRecord(t *testing.T) {
	g, dirs := agentGateway(t)
	e := mapped(t, dirs.State, model.AgentEntry{Block: "55", MovedFrom: "31"})
	ranLast(t, e.PromptFile, "55", gonePid(t), 1)
	ternScript(g, map[string]func() ([]byte, error){"ls": ternOut(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[{"id":31},{"id":55}]}]}]}`)})
	wait := agentReturnWait
	t.Cleanup(func() { agentReturnWait = wait })
	agentReturnWait = time.Minute
	var wg sync.WaitGroup
	runsIn, _, err := g.MoveAgent(t.Context(), "", e.PromptFile, "31", func(string) {
		record, err := os.OpenFile(e.PromptFile+AgentPidSuffix, os.O_RDWR, 0o600)
		if err == nil {
			err = filelock.Wait(record, agentMoveTimeout)
		}
		if err != nil {
			t.Error(err)
			return
		}
		// Past the wait for the lock of one look.
		wg.Go(func() {
			defer record.Close()
			time.Sleep(agentMoveTimeout + 500*time.Millisecond)
			if err := recordRun(record, nil, "55"); err != nil {
				t.Error(err)
			}
			filelock.Unlock(record)
		})
	})
	wg.Wait()
	if got := entryOf(t, dirs.State, e.PromptFile); runsIn != "55" || err != nil || got.Block != "55" {
		t.Errorf("runs in %q, %v, entry in %s", runsIn, err, got.Block)
	}
}

func TestACopyThatWaitsForAnAgentThePersonStopsClaimsNothing(t *testing.T) {
	g, dirs := agentGateway(t)
	e := mapped(t, dirs.State, model.AgentEntry{Block: "55", MovedFrom: "31"})
	ranLast(t, e.PromptFile, "55", gonePid(t), 1)
	ternScript(g, map[string]func() ([]byte, error){"ls": ternOut(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[{"id":31},{"id":55}]}]}]}`)})
	runsIn, heldBy, err := g.MoveAgent(t.Context(), "", e.PromptFile, "31", func(string) {
		removePrompt(e.PromptFile)
		if _, err := UpdateAgents(filepath.Join(dirs.State, AgentsFile), func([]model.AgentEntry) []model.AgentEntry { return nil }); err != nil {
			t.Error(err)
		}
	})
	if runsIn != "" || heldBy != "" || err != nil {
		t.Errorf("runs in %q, held by %q, %v", runsIn, heldBy, err)
	}
	if _, err := os.Stat(e.PromptFile + AgentPidSuffix); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the process record came back: %v", err)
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
				ranLast(t, e.PromptFile, "31", gonePid(t), 1)
			case 0:
			default:
				ranLast(t, e.PromptFile, "31", c.pid, c.started)
			}
			before, _ := os.ReadFile(e.PromptFile + AgentPidSuffix)
			runsIn, _, err := g.MoveAgent(t.Context(), "", e.PromptFile, "44", nil)
			if err != nil {
				t.Fatal(err)
			}
			got := entryOf(t, dirs.State, e.PromptFile)
			after, _ := os.ReadFile(e.PromptFile + AgentPidSuffix)
			switch {
			case c.moves && (runsIn != "" || got.Block != "44" || got.Address != ""):
				t.Fatalf("runs in %q, entry %+v", runsIn, got)
			case !c.moves && (runsIn != "31" || got.Block != "31" || got.MovedFrom != "" || !strings.HasPrefix(string(after), string(before))):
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
		if runsIn, _, err := g.MoveAgent(t.Context(), "", prompt, block, nil); runsIn != "" || err != nil {
			t.Fatalf("%s: %q, %v", name, runsIn, err)
		}
		if raw, _ := os.ReadFile(prompt + AgentPidSuffix); !strings.Contains(string(raw), fmt.Sprintf("%d ", os.Getpid())) {
			t.Errorf("%s: recorded %q", name, raw)
		}
	}
	if got := entryOf(t, dirs.State, e.PromptFile); got.MovedFrom != "" || !got.Background {
		t.Errorf("entry %+v", got)
	}
}

func TestOfTwoRunsStartedAtOnceOnlyOneTakesTheAgent(t *testing.T) {
	g, dirs := agentGateway(t)
	for range 20 {
		_ = os.Remove(filepath.Join(dirs.State, AgentsFile))
		e := mapped(t, dirs.State, model.AgentEntry{Block: "31"})
		ranLast(t, e.PromptFile, "31", gonePid(t), 1)
		var wg sync.WaitGroup
		blocks := []string{"44", "45"}
		runsIn := make([]string, len(blocks))
		for i, block := range blocks {
			wg.Go(func() { runsIn[i], _, _ = g.MoveAgent(t.Context(), "", e.PromptFile, block, nil) })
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
	ranLast(t, e.PromptFile, "31", gonePid(t), 1)
	runs := h.runCount()
	if _, _, err := h.gateway.MoveAgent(t.Context(), h.workspace, e.PromptFile, "900", nil); err != nil {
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
	for name, pausedFirst := range map[string]model.CrunchPause{"while it runs": "", "after it was paused for a gone lead": model.CrunchPauseLeadGone,
		"after it was paused for a silent lead": model.CrunchPauseLeadSilent, "after it was paused for a lead out of reach": model.CrunchPauseLeadUnreached} {
		t.Run(name, func(t *testing.T) {
			h := newDriveHost(t)
			got := h.begin()
			old := got.Lead.Block
			task := h.issue("Worked by an agent of its own", 1)
			h.edit(func(r *model.CrunchRun) error {
				r.Issues = append(r.Issues, model.CrunchIssue{UID: task, Ref: "demo#task", Stage: model.CrunchPrepared, LeadBlock: old})
				return nil
			})
			// The lead was told of the waiting work just before it went.
			h.idle()
			h.drive(h.gateway)
			if h.record().NudgedAt == nil {
				t.Fatal("no nudge")
			}
			h.clearMessage(h.record())
			h.edit(func(r *model.CrunchRun) error {
				r.LeadWait = &model.CrunchWait{}
				if pausedFirst != "" {
					r.PauseFor(pausedFirst, "The lead is not there.")
				}
				return nil
			})
			ranLast(t, got.Lead.PromptFile, "31", gonePid(t), 1)
			if _, _, err := h.gateway.MoveAgent(t.Context(), h.workspace, got.Lead.PromptFile, "900", nil); err != nil {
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
			h.drive(h.gateway)
			if r = h.record(); r.State != model.CrunchRunning {
				t.Errorf("the run is %s (%s)", r.State, r.PauseNote)
			}
			// The lead sits idle in its new shell: it is told again, and its silence counts from there.
			h.idle()
			h.drive(h.gateway)
			if r = h.record(); !strings.Contains(h.message(r), "crunch-lead next") || r.ToldAt == nil || r.LeadWait != nil {
				t.Errorf("the lead was not told: %q, told %v, wait %+v", h.message(r), r.ToldAt, r.LeadWait)
			}
		})
	}
}

func TestABlockHoldsOneAgentsEntry(t *testing.T) {
	now, _ := worker.ProcessStarted(os.Getpid())
	for name, c := range map[string]struct {
		from  string // the block of the agent's own entry; "44" is a run again in its block
		alive bool   // the other agent's process runs
		// unknown: nothing says which process it is
		unknown bool
	}{
		"moving where an agent is gone":                 {from: "31"},
		"moving where an agent still runs":              {from: "31", alive: true},
		"run again where an agent took its block":       {from: "44", alive: true},
		"run again where an agent that took it is gone": {from: "44"},
		"moving where one of an older tern-kata is":     {from: "31", alive: true, unknown: true},
	} {
		t.Run(name, func(t *testing.T) {
			g, dirs := agentGateway(t)
			other := mapped(t, dirs.State, model.AgentEntry{Block: "44", IssueRef: "demo#other"})
			ours := mapped(t, dirs.State, model.AgentEntry{Block: c.from, IssueRef: "demo#ours"})
			ranLast(t, ours.PromptFile, "31", gonePid(t), 1)
			switch {
			case c.unknown:
			case c.alive:
				ranLast(t, other.PromptFile, "44", os.Getpid(), now)
			default:
				ranLast(t, other.PromptFile, "44", gonePid(t), 1)
			}
			runsIn, heldBy, err := g.MoveAgent(t.Context(), "", ours.PromptFile, "44", nil)
			if err != nil || (runsIn != "") != c.alive {
				t.Fatalf("runs in %q, %v", runsIn, err)
			}
			entries, err := ReadAgents(filepath.Join(dirs.State, AgentsFile))
			if err != nil {
				t.Fatal(err)
			}
			if c.alive {
				if heldBy != "demo#other" || len(entries) != 2 || entryOf(t, dirs.State, ours.PromptFile).Block != c.from {
					t.Fatalf("held by %q, entries %+v", heldBy, entries)
				}
				return
			}
			if heldBy != "" || len(entries) != 1 || entries[0].PromptFile != ours.PromptFile || entries[0].Block != "44" {
				t.Fatalf("held by %q, entries %+v", heldBy, entries)
			}
			// The replaced agent is gone for good, as after its block closed.
			if _, err := os.Stat(other.PromptFile); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("its prompt file stayed: %v", err)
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
	ranLast(t, other.PromptFile, "44", gonePid(t), 1)
	ranLast(t, first.PromptFile, "31", gonePid(t), 1)
	// The moved agent's record is published before anything of the replaced one is tidied up.
	var writes []string
	hook := func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet {
			writes = append(writes, r.URL.Path)
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	if _, _, err := f.gateway.MoveAgent(t.Context(), f.work, first.PromptFile, "44", nil); err != nil {
		t.Fatal(err)
	}
	f.kata.intercept.Store(nil)
	if len(writes) < 2 || !strings.Contains(writes[0], first.IssueUID) {
		t.Errorf("kata was written %q", writes)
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

// A stale Pane's close of a block the agent left, or that another agent has.
func TestAFinishedAgentsCloseNeedsItsEntryInTheBlock(t *testing.T) {
	g, dirs := agentGateway(t)
	e := mapped(t, dirs.State, model.AgentEntry{Block: "44", Background: true})
	calls := ternScript(g, map[string]func() ([]byte, error){"close": ternOut("")})
	for name, cmd := range map[string]model.CloseAgent{
		"no entry in the block": {Block: "31", PromptFile: e.PromptFile},
		"another agent's block": {Block: "44", PromptFile: e.PromptFile + "x"},
	} {
		if got := as[model.AgentClosed](t, run(t, g, cmd)); !got.Kept || len(*calls) != 0 {
			t.Errorf("%s: %+v, ran %q", name, got, *calls)
		}
	}
}

// Another agent's line took the shell while the person was asked about stopping the one before.
func TestAStopReachesOnlyTheAgentThePersonWasAskedAbout(t *testing.T) {
	g, dirs := agentGateway(t)
	e := mapped(t, dirs.State, model.AgentEntry{Block: "44"})
	calls := ternScript(g, map[string]func() ([]byte, error){"close": ternOut("")})
	if got := as[model.AgentStopped](t, run(t, g, model.StopAgent{Block: "44", PromptFile: e.PromptFile + "x"})); !got.Gone || got.PromptFile != e.PromptFile+"x" || len(got.Agents) != 1 || len(*calls) != 0 {
		t.Errorf("another agent's stop: %+v, ran %q", got, *calls)
	}
	if got := as[model.AgentStopped](t, run(t, g, model.StopAgent{Block: "44", PromptFile: e.PromptFile})); got.Gone || got.Err != nil || len(got.Agents) != 0 || len(*calls) != 1 {
		t.Errorf("its own stop: %+v, ran %q", got, *calls)
	}
}

func TestAnExitsRepublishTakesTheEntryAsItStands(t *testing.T) {
	f := newRecordFixture(t, "")
	stale := f.start(t, model.AgentSplit).Entry
	ranLast(t, stale.PromptFile, "31", gonePid(t), 1)
	if _, _, err := f.gateway.MoveAgent(t.Context(), f.work, stale.PromptFile, "44", nil); err != nil {
		t.Fatal(err)
	}
	published := as[model.AgentRecordPublished](t, run(t, f.gateway, model.PublishAgentRecord{Workspace: f.work, Entry: stale}))
	if published.Err != nil {
		t.Fatal(published.Err)
	}
	if records := f.records(t); len(records) != 1 || records[0].Block != "44" {
		t.Errorf("records %+v", records)
	}
}

// The runs a line was given stay on file while they live: a second one in the same shell, and one that was refused.
func TestEveryLivingRunOfAnAgentKeepsIt(t *testing.T) {
	now, _ := worker.ProcessStarted(os.Getpid())
	for name, second := range map[string]string{"run again in its shell": "31", "refused in another shell": "55"} {
		t.Run(name, func(t *testing.T) {
			g, dirs := agentGateway(t)
			e := mapped(t, dirs.State, model.AgentEntry{Block: "31"})
			// This process stands for the run that is suspended, then for the second one.
			ranLast(t, e.PromptFile, "31", os.Getpid(), now)
			if _, _, err := g.MoveAgent(t.Context(), "", e.PromptFile, second, nil); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(e.PromptFile + AgentPidSuffix)
			if err != nil || strings.Count(string(raw), "\n") != 2 || !strings.HasSuffix(string(raw), " "+second+"\n") {
				t.Fatalf("recorded %q, %v", raw, err)
			}
			// The second run has ended, the first lives on.
			first, _, _ := strings.Cut(string(raw), "\n")
			if err := os.WriteFile(e.PromptFile+AgentPidSuffix, fmt.Appendf(nil, "%s\n%d 1 %s\n", first, gonePid(t), second), 0o600); err != nil {
				t.Fatal(err)
			}
			if runsIn, _, err := g.MoveAgent(t.Context(), "", e.PromptFile, "66", nil); err != nil || runsIn != "31" {
				t.Errorf("runs in %q, %v", runsIn, err)
			}
			if raw, _ := os.ReadFile(e.PromptFile + AgentPidSuffix); strings.Count(string(raw), "\n") != 2 {
				t.Errorf("the ended run stayed: %q", raw)
			}
		})
	}
}

// Another agent comes to the shell between the look and the write.
func TestAnAgentThatTookTheShellMeanwhileKeepsIt(t *testing.T) {
	g, dirs := agentGateway(t)
	ours := mapped(t, dirs.State, model.AgentEntry{Block: "31"})
	ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) {
		mapped(t, dirs.State, model.AgentEntry{Block: "44", IssueRef: "demo#other"})
		return lsOf("44"), nil
	}})
	runsIn, heldBy, err := g.MoveAgent(t.Context(), "", ours.PromptFile, "44", nil)
	if err != nil || heldBy != "demo#other" || runsIn != "44" || entryOf(t, dirs.State, ours.PromptFile).Block != "31" {
		t.Errorf("runs in %q, held by %q, %v", runsIn, heldBy, err)
	}
}

func TestAReplacedAgentsEntryFilesAndRecordGo(t *testing.T) {
	g, dirs := agentGateway(t)
	other := mapped(t, dirs.State, model.AgentEntry{Block: "44", IssueUID: "u-other", ProjectID: 1, DaemonUID: "another-daemon"})
	secret := writeAgentFile(t, other.PromptFile+agentTokenSuffix, "secret")
	ranLast(t, other.PromptFile, "44", gonePid(t), 1)
	ours := mapped(t, dirs.State, model.AgentEntry{Block: "31"})
	ranLast(t, ours.PromptFile, "31", gonePid(t), 1)
	if _, _, err := g.MoveAgent(t.Context(), "", ours.PromptFile, "44", nil); err != nil {
		t.Fatal(err)
	}
	doc, err := readJSONDoc[agentsDoc](filepath.Join(dirs.State, AgentsFile))
	if err != nil || len(doc.Exits) != 0 || len(doc.Pending) != 1 || doc.Pending[0].IssueUID != "u-other" {
		t.Errorf("held %+v %+v, %v", doc.Exits, doc.Pending, err)
	}
	if _, err := os.Stat(secret); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the secret file stayed: %v", err)
	}
}

func TestATeamsCoordinatorDoesNotFollowItsLine(t *testing.T) {
	h := newTeamHost(t, 1)
	h.startTeam(1)
	coordinator := h.team().CoordinatorBlock
	entries, err := ReadAgents(h.agentsFile())
	if err != nil {
		t.Fatal(err)
	}
	e := entries[slices.IndexFunc(entries, func(e model.AgentEntry) bool { return e.Block == coordinator })]
	ranLast(t, e.PromptFile, coordinator, gonePid(t), 1)
	runsIn, heldBy, err := h.gateway.MoveAgent(t.Context(), h.workspace, e.PromptFile, "900", nil)
	if !errors.Is(err, ErrCoordinatorStays) || runsIn != coordinator || heldBy != "" {
		t.Fatalf("%q %q %v", runsIn, heldBy, err)
	}
	if raw, _ := os.ReadFile(e.PromptFile + AgentPidSuffix); !strings.Contains(string(raw), fmt.Sprintf("%d ", os.Getpid())) {
		t.Errorf("the copy is not recorded: %q", raw)
	}
	if got := entryOf(t, h.dirs.State, e.PromptFile); got.Block != coordinator || got.Address != e.Address {
		t.Errorf("entry %+v", got)
	}
}

// A block another Issue's agent has now is not the lead's or the child's.
func TestAnotherIssuesAgentInTheBlockIsNotTheAgent(t *testing.T) {
	h := newDriveHost(t)
	lead := h.begin().Lead
	if _, err := UpdateAgents(filepath.Join(h.dirs.State, AgentsFile), func(list []model.AgentEntry) []model.AgentEntry {
		for i := range list {
			if list[i].Block == lead.Block {
				list[i].IssueUID = "another"
			}
		}
		return list
	}); err != nil {
		t.Fatal(err)
	}
	h.drive(h.gateway)
	if run := h.record(); run.Pause != model.CrunchPauseLeadGone {
		t.Errorf("the run is %s (%s)", run.State, run.Pause)
	}
}

// A run that no process is known for, an older tern-kata's, stays on file while Tern lists its block.
func TestARefusalOnTernsWordKeepsTheRunItCannotName(t *testing.T) {
	g, dirs := agentGateway(t)
	e := mapped(t, dirs.State, model.AgentEntry{Block: "31"})
	// The earlier run left its note, as every run does.
	writeAgentFile(t, e.PromptFile+AgentRunSuffix, "")
	blocks := `{"id":31},{"id":55},{"id":66}`
	ternScript(g, map[string]func() ([]byte, error){"ls": func() ([]byte, error) {
		return []byte(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[` + blocks + `]}]}]}`), nil
	}})
	move := func(block, want string) {
		t.Helper()
		if runsIn, _, err := g.MoveAgent(t.Context(), "", e.PromptFile, block, nil); err != nil || runsIn != want {
			t.Fatalf("run in %s: runs in %q, %v", block, runsIn, err)
		}
	}
	// Each run that follows is over at once: only the unknown one is left on file.
	over := func() {
		t.Helper()
		if err := os.WriteFile(e.PromptFile+AgentPidSuffix, func() []byte {
			raw, _ := os.ReadFile(e.PromptFile + AgentPidSuffix)
			first, _, _ := strings.Cut(string(raw), "\n")
			return fmt.Appendf(nil, "%s\n%d 1 55\n", first, gonePid(t))
		}(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Run again in its own block, the older run suspended there.
	move("31", "")
	if raw, _ := os.ReadFile(e.PromptFile + AgentPidSuffix); !strings.HasPrefix(string(raw), "0 0 31\n") {
		t.Fatalf("recorded %q", raw)
	}
	over()
	if err := os.Remove(e.PromptFile + AgentPidSuffix); err != nil {
		t.Fatal(err)
	}
	move("55", "31")
	over()
	move("66", "31")
	blocks = `{"id":31,"exited":1},{"id":55},{"id":66}`
	over()
	move("66", "")
	if got := entryOf(t, dirs.State, e.PromptFile); got.Block != "66" {
		t.Errorf("entry %+v", got)
	}
}

// A run is on file whatever became of its move.
func TestEveryRunThatHoldsTheLockIsRecorded(t *testing.T) {
	g, dirs := agentGateway(t)
	e := mapped(t, dirs.State, model.AgentEntry{Block: "31"})
	writeAgentFile(t, filepath.Join(dirs.State, AgentsFile), "{")
	if _, _, err := g.MoveAgent(t.Context(), "", e.PromptFile, "44", nil); err == nil {
		t.Fatal("agents.json was read")
	}
	if raw, _ := os.ReadFile(e.PromptFile + AgentPidSuffix); !strings.HasPrefix(string(raw), fmt.Sprintf("%d ", os.Getpid())) {
		t.Errorf("recorded %q", raw)
	}
}

// A held removal is over once an agent of the Issue is in the block again: the record there is its own.
func TestAHeldRemovalForABlockAnAgentIsBackInIsDropped(t *testing.T) {
	g, dirs := agentGateway(t)
	file := seedAgent(t, dirs, model.AgentEntry{Block: "31", IssueUID: "u", DaemonUID: "d"})
	// The same block and Issue on another daemon is another record.
	if err := g.holdRemovals([]model.PendingRemoval{{DaemonUID: "d", Block: "31", IssueUID: "u"}, {DaemonUID: "d", Block: "31", IssueUID: "other"}, {DaemonUID: "x", Block: "31", IssueUID: "u"}}); err != nil {
		t.Fatal(err)
	}
	taken, err := g.claimPending(file, "d", "7", nil)
	if err != nil || len(taken.removals) != 1 || taken.removals[0].IssueUID != "other" {
		t.Errorf("taken %+v, %v", taken.removals, err)
	}
	if removals, _, err := ReadPending(file); err != nil || len(removals) != 2 {
		t.Errorf("held %+v, %v", removals, err)
	}
}

// A first run has left no note: nothing says an earlier run could still live.
func TestAFirstRunKeepsNoUnknownRun(t *testing.T) {
	g, dirs := agentGateway(t)
	e := mapped(t, dirs.State, model.AgentEntry{Block: "31"})
	if _, _, err := g.MoveAgent(t.Context(), "", e.PromptFile, "31", nil); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(e.PromptFile + AgentPidSuffix); !strings.HasPrefix(string(raw), fmt.Sprintf("%d ", os.Getpid())) {
		t.Errorf("recorded %q", raw)
	}
}

func TestAMoveSaysThatTheCrunchRunWasNotUpdated(t *testing.T) {
	g, dirs := agentGateway(t)
	e := mapped(t, dirs.State, model.AgentEntry{Block: "31"})
	ranLast(t, e.PromptFile, "31", gonePid(t), 1)
	writeAgentFile(t, CrunchFile(dirs.State), "{")
	if _, _, err := g.MoveAgent(t.Context(), "", e.PromptFile, "44", nil); err == nil || !strings.Contains(err.Error(), "Crunch run") {
		t.Errorf("err %v", err)
	}
}

// An agent that came back after its removal was claimed keeps its record.
func TestAClaimedRemovalLooksAgainBeforeItRuns(t *testing.T) {
	f := newRecordFixture(t, "")
	first := f.start(t, model.AgentSplit).Entry
	uid := f.gateway.currentDaemonUID(t.Context())
	// The first removal is of no agent; while it runs, the second one's agent comes back.
	if err := f.gateway.holdRemovals([]model.PendingRemoval{
		{DaemonUID: uid, ProjectID: f.project.ID, IssueUID: first.IssueUID, Block: "9"},
		{DaemonUID: uid, ProjectID: f.project.ID, IssueUID: first.IssueUID, Block: "31", Address: first.Address},
	}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(f.state, AgentsFile)
	entry := entryOf(t, f.state, first.PromptFile)
	if _, err := UpdateAgents(file, func([]model.AgentEntry) []model.AgentEntry { return nil }); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	hook := func(http.ResponseWriter, *http.Request) bool {
		if taken, _ := readJSONDoc[agentsDoc](file); len(taken.Pending) == 2 && taken.Pending[1].Claimed() {
			once.Do(func() {
				_, _ = UpdateAgents(file, func(list []model.AgentEntry) []model.AgentEntry { return append(list, entry) })
			})
		}
		return false
	}
	f.kata.intercept.Store(&hook)
	_, err := f.gateway.runPending(t.Context(), f.work, uid, "7")
	f.kata.intercept.Store(nil)
	if err != nil {
		t.Fatal(err)
	}
	if records := f.records(t); len(records) != 1 {
		t.Errorf("records %+v", records)
	}
}
