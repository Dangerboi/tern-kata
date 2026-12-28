package data

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func moveCalls(calls [][]string) int {
	return len(slices.DeleteFunc(slices.Clone(calls), func(c []string) bool { return c[0] != "move" }))
}

const twoWindows = `{"clients":[{"window":"","kind":"window"},{"window":"2","kind":"window"},{"window":"","kind":"cli"},{"window":"","kind":"remote"}]}`

// windowsTern answers a Tern with two windows: the Pane's own (key "") shows block 7, window 2 shows block 2^53+1 and has a
// parked pane 44. Commands that name no window are the Pane's.
func windowsTern(g *Gateway) *[][]string {
	return ternScript(g, map[string]func() ([]byte, error){
		"inspect":       ternOut(twoWindows),
		"ls":            func() ([]byte, error) { return lsOf("7"), nil },
		"ls --window 2": ternOut(`{"sessions":[{"id":9,"tabs":[{"id":5,"blocks":[{"id":9007199254740993}]}]}],"detached":[{"id":44}]}`),
	})
}

func TestAnAgentInAnotherWindowKeepsItsEntryAndAnAgentGoneFromEveryWindowIsPruned(t *testing.T) {
	g, dirs := agentGateway(t)
	file := seedAgent(t, dirs, model.AgentEntry{Block: "9007199254740993"})
	putAgents(t, file, model.AgentEntry{Block: "44"}, model.AgentEntry{Block: "7"}, model.AgentEntry{Block: "31"})
	windowsTern(g)
	got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{}))
	var kept []string
	for _, e := range got.Agents {
		kept = append(kept, e.Block)
	}
	if got.Err != nil || !slices.Equal(kept, []string{"9007199254740993", "44", "7"}) {
		t.Fatalf("kept %v (err %v), want the blocks of both windows and the parked one, not 31", kept, got.Err)
	}
}

func TestAStartedAgentMovedToAnotherWindowIsKeptAwakeThere(t *testing.T) {
	g, _ := agentGateway(t)
	calls := ternScript(g, map[string]func() ([]byte, error){
		"split":         ternOut(`{"session":1,"tab":2,"block":9007199254740993}`),
		"inspect":       ternOut(twoWindows),
		"ls":            func() ([]byte, error) { return lsOf("7"), nil },
		"ls --window 2": func() ([]byte, error) { return lsOf("9007199254740993"), nil },
	})
	inner := g.runTern
	var pins [][]string
	g.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] != "keep-awake" {
			return inner(ctx, args)
		}
		pins = append(pins, args)
		if !slices.Contains(args, "--window") {
			return []byte("no block\n"), errors.New("exit status 1")
		}
		return nil, nil
	}
	got := as[model.AgentStarted](t, run(t, g, model.StartAgent{Placement: model.AgentSplit, IssueRef: "demo#ab12", ProjectName: "demo", Workspace: "/bound", PaneBlock: "7"}))
	want := [][]string{{"keep-awake", "9007199254740993", "on"}, {"keep-awake", "9007199254740993", "on", "--window", "2"}}
	if got.Err != nil || got.Note != "" || !slices.EqualFunc(pins, want, slices.Equal[[]string]) {
		t.Fatalf("%+v, pinned with %q, want %q; ran %q", got, pins, want, *calls)
	}
}

func TestAParkedAgentKeepsItsEntryPromptAndWorktree(t *testing.T) {
	for name, listing := range map[string]string{
		"parked in its session": `{"sessions":[{"id":1,"tabs":[{"id":5,"blocks":[{"id":7}]}],"parked":[{"id":%s,"exited":%s}]}],"detached":[]}`,
		"detached":              `{"sessions":[{"id":1,"tabs":[{"id":5,"blocks":[{"id":7}]}]}],"detached":[{"id":%s,"exited":%s}]}`,
	} {
		for exit, exited := range map[string]bool{"null": false, "1": true} {
			g, repo, path := madeWorktree(t)
			file, err := g.agentsFile()
			if err != nil {
				t.Fatal(err)
			}
			list, err := ReadAgents(file)
			if err != nil || len(list) != 1 {
				t.Fatalf("agents %+v, %v", list, err)
			}
			agent := list[0]
			ternScript(g, map[string]func() ([]byte, error){"ls": ternOut(fmt.Sprintf(listing, agent.Block, exit))})
			got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{Workspace: repo, PaneBlock: "7"}))
			if got.Err != nil || len(got.Agents) != 1 || got.Agents[0].Block != agent.Block {
				t.Fatalf("%s, exited %s: prune %+v, want the parked agent kept", name, exit, got)
			}
			for _, kept := range []string{agent.PromptFile, path} {
				if _, err := os.Stat(kept); err != nil {
					t.Errorf("%s, exited %s: %v", name, exit, err)
				}
			}
			listed, _, err := g.blockListing(t.Context(), true)
			if err != nil || !listed.live[agent.Block] || listed.exited[agent.Block] != exited {
				t.Errorf("%s, exited %s: listed %+v, %v", name, exit, listed, err)
			}
		}
	}
}

func TestAWindowThatCannotBeListedPrunesNothing(t *testing.T) {
	g, dirs := agentGateway(t)
	file := seedAgent(t, dirs, model.AgentEntry{Block: "9007199254740993"})
	putAgents(t, file, model.AgentEntry{Block: "31"})
	ternScript(g, map[string]func() ([]byte, error){
		"inspect": ternOut(twoWindows),
		"ls":      func() ([]byte, error) { return lsOf("7"), nil },
		"ls --window 2": func() ([]byte, error) {
			return []byte("tern ls: no window has key 2\n"), errors.New("exit status 1")
		},
	})
	got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{}))
	if got.Err == nil || len(got.Agents) != 2 {
		t.Fatalf("%+v, want both entries kept and the failure reported", got)
	}
}

func TestATernWhoseInspectListsNoClientsFallsBackToTheOwnWindowsListing(t *testing.T) {
	for name, inspect := range map[string]func() ([]byte, error){
		"no clients field": ternOut(`{"sessions":[],"detached":[]}`),
		"no clients":       ternOut(`{"clients":[]}`),
	} {
		g, dirs := agentGateway(t)
		file := seedAgent(t, dirs, model.AgentEntry{Block: "7"})
		putAgents(t, file, model.AgentEntry{Block: "31"})
		calls := ternScript(g, map[string]func() ([]byte, error){"inspect": inspect, "ls": func() ([]byte, error) { return lsOf("7"), nil }})
		got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{}))
		if got.Err != nil || len(got.Agents) != 1 || got.Agents[0].Block != "7" {
			t.Errorf("%s: %+v, want only block 7 left", name, got)
		}
		for _, c := range *calls {
			if slices.Contains(c, "--window") {
				t.Errorf("%s: ran %q, want no window named", name, c)
			}
		}
	}
}

func TestAFailedOrUnreadableInspectPrunesNothing(t *testing.T) {
	for name, inspect := range map[string]func() ([]byte, error){
		"inspect fails": func() ([]byte, error) {
			return []byte("tern inspect: the daemon is busy\n"), errors.New("exit status 1")
		},
		"unreadable output": ternOut(`not json`),
	} {
		g, dirs := agentGateway(t)
		file := seedAgent(t, dirs, model.AgentEntry{Block: "9007199254740993"})
		putAgents(t, file, model.AgentEntry{Block: "31"})
		calls := ternScript(g, map[string]func() ([]byte, error){"inspect": inspect, "ls": func() ([]byte, error) { return lsOf("7"), nil }})
		got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{}))
		if got.Err == nil || !strings.Contains(got.Err.Error(), "tern inspect") || len(got.Agents) != 2 {
			t.Errorf("%s: %+v, want both entries kept and the failure reported; ran %q", name, got, *calls)
		}
	}
}

func TestFocusingAnAgentInAnotherWindowNamesThatWindow(t *testing.T) {
	g, _ := agentGateway(t)
	calls := windowsTern(g)
	inner := g.runTern
	g.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "focus" && !slices.Contains(args, "--window") {
			return []byte("tern focus: no block is called `9007199254740993`\n"), errors.New("exit status 1")
		}
		if args[0] == "focus" {
			*calls = append(*calls, args)
			return []byte(`{"block":9007199254740993}`), nil
		}
		return inner(ctx, args)
	}
	if got := g.focusAgent(context.Background(), model.FocusAgent{Block: "9007199254740993"}); got.Err != nil {
		t.Fatalf("focus: %v, ran %q", got.Err, *calls)
	}
	last := (*calls)[len(*calls)-1]
	if !slices.Equal(last, []string{"focus", "9007199254740993", "--window", "2"}) {
		t.Errorf("last call %q, want focus naming window 2", last)
	}
}

func TestAFocusThatFailsForAnotherReasonIsNotRetriedInAnotherWindow(t *testing.T) {
	g, _ := agentGateway(t)
	calls := windowsTern(g)
	inner := g.runTern
	g.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "focus" {
			return []byte("tern focus: the window is closing\n"), errors.New("exit status 1")
		}
		return inner(ctx, args)
	}
	// Block 7 is in the Pane's own window, 31 is in none.
	for _, block := range []string{"7", "31"} {
		if got := g.focusAgent(context.Background(), model.FocusAgent{Block: block}); got.Err == nil || !strings.Contains(got.Err.Error(), "closing") {
			t.Errorf("block %s: %v, want Tern's own words", block, got.Err)
		}
	}
	for _, c := range *calls {
		if c[0] == "focus" && slices.Contains(c, "--window") {
			t.Errorf("ran %q, want no retry", c)
		}
	}
}

func TestOpeningAnAgentOfAnotherWindowSaysSo(t *testing.T) {
	g, dirs := agentGateway(t)
	seedAgent(t, dirs, model.AgentEntry{Block: "9007199254740993", Background: true})
	calls := windowsTern(g)
	inner := g.runTern
	g.runTern = func(ctx context.Context, args []string) ([]byte, error) {
		if args[0] == "move" {
			return []byte("tern move: no block is called `9007199254740993`\n"), errors.New("exit status 1")
		}
		return inner(ctx, args)
	}
	got := as[model.AgentPlaced](t, run(t, g, model.OpenAgent{Block: "9007199254740993", PaneBlock: "7"}))
	if got.Err == nil || !strings.Contains(got.Err.Error(), "another Tern window") || !strings.Contains(got.Err.Error(), "no block is called") || got.Moved {
		t.Errorf("%+v, want the reason and Tern's words, nothing moved; ran %q", got, *calls)
	}
}

func TestABlockListedOnlyUnderARemoteWindowsKeyIsKept(t *testing.T) {
	g, dirs := agentGateway(t)
	file := seedAgent(t, dirs, model.AgentEntry{Block: "55"})
	putAgents(t, file, model.AgentEntry{Block: "31"})
	ternScript(g, map[string]func() ([]byte, error){
		"inspect":       ternOut(`{"clients":[{"window":"","kind":"window"},{"window":"3","kind":"remote"},{"window":"3","kind":"cli"},{"window":"9","kind":"cli"}]}`),
		"ls":            func() ([]byte, error) { return lsOf("7"), nil },
		"ls --window 3": ternOut(string(lsOf("55"))),
	})
	got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{}))
	if got.Err != nil || len(got.Agents) != 1 || got.Agents[0].Block != "55" {
		t.Fatalf("%+v, want block 55 kept and 31 pruned, and no listing of the cli client's key 9", got)
	}
}

const oneWindow = `{"clients":[{"window":"","kind":"window"}]}`

const (
	refusedFocus = "tern focus: block 31 is in no tab"
	refusedMove  = "tern move: block 31 is in no tab"
	refusedPark  = "tern unpark: the window is closing"
)

type ternReply struct {
	out string
	err string
}

func says(out string) ternReply    { return ternReply{out: out} }
func refuses(why string) ternReply { return ternReply{err: why} }

// parkedTern answers each command line with its replies in order, the last one for good, and records every command run. A command
// with no reply succeeds with no output.
func parkedTern(g *Gateway, replies map[string][]ternReply) *[]string {
	var calls []string
	g.runTern = func(_ context.Context, args []string) ([]byte, error) {
		line := strings.Join(args, " ")
		calls = append(calls, line)
		queue := replies[line]
		if len(queue) == 0 {
			return nil, nil
		}
		if len(queue) > 1 {
			replies[line] = queue[1:]
		}
		if queue[0].err != "" {
			return []byte(queue[0].err + "\n"), errors.New("exit status 1")
		}
		return []byte(queue[0].out), nil
	}
	return &calls
}

// parkedIn is a listing with block 7 in a tab of session "work", block 12 in the hidden session unless it is left out, and block
// 31 parked by the session named.
func parkedIn(session string, hiddenBlock bool) string {
	work, hidden, tab := "", "", ""
	if hiddenBlock {
		tab = `{"id":6,"blocks":[{"id":12}]}`
	}
	if session == model.AgentSession {
		hidden = `{"id":31}`
	} else {
		work = `{"id":31}`
	}
	return `{"sessions":[{"name":"work","tabs":[{"id":5,"blocks":[{"id":7}]}],"parked":[` + work + `]},` +
		`{"name":"` + model.AgentSession + `","tabs":[` + tab + `],"parked":[` + hidden + `]}]}`
}

// ownParked is a Tern with one window, which has block 31 parked.
func ownParked(listing string) map[string][]ternReply {
	return map[string][]ternReply{"inspect --json": {says(oneWindow)}, "ls --json": {says(listing)}}
}

// elsewhere is a Tern whose second window holds block 31, in a tab or parked.
func elsewhere(parked bool) map[string][]ternReply {
	other := `{"sessions":[{"name":"work","tabs":[{"id":8,"blocks":[{"id":31}]}]}]}`
	if parked {
		other = `{"sessions":[{"name":"work","tabs":[],"parked":[{"id":31}]}]}`
	}
	return map[string][]ternReply{
		"inspect --json":       {says(`{"clients":[{"window":"","kind":"window"},{"window":"2","kind":"window"}]}`)},
		"ls --json":            {says(string(lsOf("7")))},
		"ls --window  --json":  {says(string(lsOf("7")))},
		"ls --window 2 --json": {says(other)},
	}
}

func parkedAgent(t *testing.T) (*Gateway, string) {
	t.Helper()
	g, dirs := agentGateway(t)
	return g, seedAgent(t, dirs, model.AgentEntry{Block: "31"})
}

func ran(t *testing.T, calls *[]string, want ...string) {
	t.Helper()
	if !slices.Equal(*calls, want) {
		t.Errorf("ran %q, want %q", *calls, want)
	}
}

func wantErr(t *testing.T, err error, text string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), text) {
		t.Errorf("error %v, want %q", err, text)
	}
}

func seeded(t *testing.T, file string) model.AgentEntry {
	t.Helper()
	list, err := ReadAgents(file)
	if err != nil || len(list) != 1 {
		t.Fatalf("agents %+v, %v", list, err)
	}
	return list[0]
}

func focus31(g *Gateway) error {
	return g.focusAgent(context.Background(), model.FocusAgent{Block: "31"}).Err
}

func open31(g *Gateway) model.AgentPlaced {
	return g.openAgent(context.Background(), model.OpenAgent{Block: "31", PaneBlock: "7"})
}

func back31(g *Gateway) model.AgentPlaced {
	return g.sendAgentBack(context.Background(), model.SendAgentBack{Block: "31", IssueRef: "demo#ab12", Asked: true})
}

func TestAParkedAgentThatGoesBackByItselfStaysParked(t *testing.T) {
	g, file := parkedAgent(t)
	before := seeded(t, file)
	auto := func() model.AgentPlaced {
		return g.sendAgentBack(context.Background(), model.SendAgentBack{Block: "31", IssueRef: "demo#ab12"})
	}
	stays := func(got model.AgentPlaced) {
		t.Helper()
		if after := seeded(t, file); got != (model.AgentPlaced{Block: "31", Back: true}) || after.Open != before.Open || after.Background != before.Background {
			t.Errorf("%+v, entry %+v, want it left parked and no error", got, after)
		}
	}
	calls := parkedTern(g, ownParked(parkedIn("work", true)))
	stays(auto())
	ran(t, calls, "ls --json")

	replies := elsewhere(true)
	replies["ls --json"] = []ternReply{says(`{"sessions":[{"name":"` + model.AgentSession + `","tabs":[{"id":6,"blocks":[{"id":12}]}]}]}`)}
	replies["move 31 right-of 12 --json"] = []ternReply{refuses(refusedMove)}
	calls = parkedTern(g, replies)
	stays(auto())
	ran(t, calls, "ls --json", "move 31 right-of 12 --json", "ls --json", "inspect --json", "ls --window  --json", "ls --window 2 --json")

	// With no block left in the hidden session, the other window is asked before a shell is made.
	calls = parkedTern(g, elsewhere(true))
	stays(auto())
	ran(t, calls, "ls --json", "inspect --json", "ls --window  --json", "ls --window 2 --json")

	calls = parkedTern(g, ownParked(parkedIn("work", false)))
	stays(auto())
	ran(t, calls, "ls --json")

	// The person parks the agent after the first listing.
	newShell := "new tab " + model.AgentSession + " --json"
	for name, c := range map[string]struct {
		hiddenBlock bool
		want        []string
	}{
		"a block left in the hidden session": {true, []string{"ls --json", "move 31 right-of 12 --json", "ls --json", "inspect --json"}},
		"no block left": {false, []string{"ls --json", newShell, "move 31 right-of 40 --json", "ls --json", "inspect --json",
			"close 40 --json"}},
	} {
		t.Run(name, func(t *testing.T) {
			replies := ownParked(parkedIn("work", c.hiddenBlock))
			replies["ls --json"] = []ternReply{says(inView(c.hiddenBlock)), says(parkedIn("work", c.hiddenBlock))}
			replies[newShell] = []ternReply{says(`{"block":40}`)}
			replies["move 31 right-of 12 --json"] = []ternReply{refuses(refusedMove)}
			replies["move 31 right-of 40 --json"] = []ternReply{refuses(refusedMove)}
			calls = parkedTern(g, replies)
			stays(auto())
			ran(t, calls, c.want...)
		})
	}
}

// inView is parkedIn before the person parked block 31: it is in a tab of session "work".
func inView(hiddenBlock bool) string {
	tab := ""
	if hiddenBlock {
		tab = `{"id":6,"blocks":[{"id":12}]}`
	}
	return `{"sessions":[{"name":"work","tabs":[{"id":5,"blocks":[{"id":7},{"id":31}]}]},` +
		`{"name":"` + model.AgentSession + `","tabs":[` + tab + `]}]}`
}

func TestAnAgentBroughtBackSinceTheRefusalIsShownAndPlaced(t *testing.T) {
	g, _ := parkedAgent(t)
	replies := ownParked(string(lsOf("7", "31")))
	replies["focus 31"] = []ternReply{refuses(refusedFocus), says("")}
	replies["move 31 right-of 7 --json"] = []ternReply{refuses(refusedMove), says("{}")}
	calls := parkedTern(g, replies)
	if err := focus31(g); err != nil {
		t.Fatal(err)
	}
	ran(t, calls, "focus 31", "ls --json", "inspect --json", "focus 31")
	*calls = nil
	if got := open31(g); got.Err != nil || !got.Moved {
		t.Fatalf("%+v", got)
	}
	ran(t, calls, "move 31 right-of 7 --json", "ls --json", "inspect --json", "move 31 right-of 7 --json")
}

func TestAFailedUnparkInAnotherWindowSaysWhereToTakeTheAgentFrom(t *testing.T) {
	g, _ := parkedAgent(t)
	replies := elsewhere(true)
	replies["focus 31"] = []ternReply{refuses(refusedFocus)}
	replies["focus 31 --window 2"] = []ternReply{refuses("tern focus: block 31 is in no tab")}
	replies["unpark 31 --window 2"] = []ternReply{refuses("no Tern window on this machine shows the sessions of window key 2")}
	calls := parkedTern(g, replies)
	err := focus31(g)
	wantErr(t, err, "take it from the parked panes of its Tern window")
	wantErr(t, err, "no Tern window on this machine")
	want := []string{"focus 31", "ls --json", "inspect --json", "ls --window  --json", "ls --window 2 --json", "unpark 31 --window 2", "focus 31 --window 2"}
	ran(t, calls, want...)

	// Brought back in that window since the listing: the second focus names the window too, and nothing is wrong.
	replies["focus 31 --window 2"] = []ternReply{says("")}
	*calls = nil
	if err := focus31(g); err != nil {
		t.Fatal(err)
	}
	ran(t, calls, want...)
}

const refusedRemote = "no Tern window on this machine shows the sessions of window key"

// remoteAgent is parkedAgent with a prompt file, whose window is on another machine: Tern refuses every unpark.
func remoteAgent(t *testing.T, replies map[string][]ternReply) (g *Gateway, file, open string) {
	t.Helper()
	g, dirs := agentGateway(t)
	file = seedAgent(t, dirs, model.AgentEntry{Block: "31", PromptFile: filepath.Join(dirs.State, AgentPromptsFolder, "prompt-7-345.md")})
	replies["focus 31"] = []ternReply{refuses(refusedFocus)}
	replies["unpark 31"] = []ternReply{refuses(refusedRemote)}
	replies["unpark 31 --no-focus"] = []ternReply{refuses(refusedRemote)}
	return g, file, "open --preview " + filepath.Join(dirs.State, unparkAskFolder, "prompt-7-345.md")
}

func TestAnAgentParkedInAWindowOnAnotherMachineIsBroughtBackByThatWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		replies := ownParked(parkedIn("work", true))
		g, file, open := remoteAgent(t, replies)
		// The window's layout reaches the host only after it has answered the open.
		replies["focus 31"] = []ternReply{refuses(refusedFocus), refuses(refusedFocus), refuses(refusedFocus), says("")}
		replies["move 31 right-of 7 --json"] = []ternReply{refuses(refusedMove), refuses(refusedMove), says("{}")}
		replies["move 31 right-of 12 --json"] = []ternReply{refuses(refusedMove), refuses(refusedMove), says("{}")}
		calls := parkedTern(g, replies)
		if err := focus31(g); err != nil {
			t.Fatal(err)
		}
		ran(t, calls, "focus 31", "ls --json", "inspect --json", "unpark 31", "focus 31", open, "focus 31", "focus 31")

		*calls = nil
		if got := open31(g); got.Err != nil || !got.Moved || !seeded(t, file).Open {
			t.Errorf("%+v, want it open beside the Pane", got)
		}
		ran(t, calls, "move 31 right-of 7 --json", "ls --json", "inspect --json", "unpark 31 --no-focus", "move 31 right-of 7 --json", open,
			"move 31 right-of 7 --json")

		if got := back31(g); got.Err != nil || !got.Moved || !seeded(t, file).Background {
			t.Errorf("%+v, want it in the hidden session", got)
		}
	})
}

func TestAnAgentParkedInAnotherWindowKeyIsAskedOfThatWindow(t *testing.T) {
	replies := elsewhere(true)
	g, _, open := remoteAgent(t, replies)
	replies["unpark 31 --window 2"] = []ternReply{refuses(refusedRemote + " 2")}
	replies["focus 31 --window 2"] = []ternReply{refuses(refusedFocus), says("")}
	calls := parkedTern(g, replies)
	if err := focus31(g); err != nil {
		t.Fatal(err)
	}
	ran(t, calls, "focus 31", "ls --json", "inspect --json", "ls --window  --json", "ls --window 2 --json", "unpark 31 --window 2", "focus 31 --window 2",
		open+" --window 2", "focus 31 --window 2")
}

func TestAWindowThatDoesNotBringTheAgentBackLeavesTheUnparksError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		replies := ownParked(parkedIn("work", true))
		g, file, open := remoteAgent(t, replies)
		calls := parkedTern(g, replies)
		err := focus31(g)
		wantErr(t, err, refusedRemote)
		wantErr(t, err, "tern-kata may need an update there")
		// The file has to be there for a window whose plugin does not claim it, which shows it.
		if text, err := os.ReadFile(strings.TrimPrefix(open, "open --preview ")); err != nil || !strings.Contains(string(text), "parked panes yourself") {
			t.Errorf("the asked file holds %q, %v", text, err)
		}
		if n := len(*calls); n < 10 || n > 40 {
			t.Errorf("%d commands, want the focus tried again for about two seconds", n)
		}
		removePrompt(seeded(t, file).PromptFile)
		if _, err := os.Stat(strings.TrimPrefix(open, "open --preview ")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the asked file outlived the agent's prompt file: %v", err)
		}

		replies[open] = []ternReply{refuses("no window answers")}
		*calls = nil
		err = focus31(g)
		wantErr(t, err, refusedRemote)
		wantErr(t, err, "no window answers")
		ran(t, calls, "focus 31", "ls --json", "inspect --json", "unpark 31", "focus 31", open, "focus 31", "ls --json", "inspect --json")

		// The window brought the agent back, and only its answer was lost.
		replies["focus 31"] = []ternReply{refuses(refusedFocus), refuses(refusedFocus), says("")}
		if err := focus31(g); err != nil {
			t.Error(err)
		}
	})
}

func TestAMoveThatFailsAfterTheWindowBroughtTheAgentBackShowsItsError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		replies := map[string][]ternReply{
			"inspect --json": {says(oneWindow)},
			"ls --json":      {says(parkedIn("work", true)), says(string(lsOf("7", "31")))},
		}
		g, _, _ := remoteAgent(t, replies)
		replies["move 31 right-of 7 --json"] = []ternReply{refuses(refusedMove), refuses(refusedMove), refuses("tern move: no room")}
		parkedTern(g, replies)
		got := open31(g)
		wantErr(t, got.Err, "no room")
		if got.Moved || strings.Contains(got.Err.Error(), "is parked") {
			t.Errorf("%+v, want the move's own error", got)
		}
	})
}

func TestAnOpenThatNamesAWindowDoesNotSayWhichBlockItRunsIn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tern"), []byte("#!/bin/sh\necho \"${TERN_PANE-none} $TERN_PANE_SOCKET\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("TERN_PANE", "7")
	t.Setenv("TERN_PANE_SOCKET", "/s")
	for line, want := range map[string]string{
		"open --preview /f --window 2": "none /s",
		"open --preview /f":            "7 /s",
		"focus 31 --window 2":          "7 /s",
	} {
		out, err := execTern(t.Context(), strings.Fields(line))
		if got := strings.TrimSpace(string(out)); err != nil || got != want {
			t.Errorf("tern %s ran with block and socket %q (%v), want %q", line, got, err, want)
		}
	}
}

func TestAnAgentThatGoesBackByItselfStaysWhenTheOtherWindowsCannotBeListed(t *testing.T) {
	g, _ := parkedAgent(t)
	calls := parkedTern(g, map[string][]ternReply{
		"ls --json":      {says(string(lsOf("7")))},
		"inspect --json": {refuses("tern inspect: busy")},
	})
	got := g.sendAgentBack(context.Background(), model.SendAgentBack{Block: "31", IssueRef: "demo#ab12"})
	if got != (model.AgentPlaced{Block: "31", Back: true}) {
		t.Errorf("%+v, want it left where it is and no error", got)
	}
	ran(t, calls, "ls --json", "inspect --json")
}

func TestGoingToAnAgentInATabFocusesItAndAsksNothingElse(t *testing.T) {
	g, _ := parkedAgent(t)
	calls := parkedTern(g, nil)
	if err := focus31(g); err != nil {
		t.Fatal(err)
	}
	ran(t, calls, "focus 31")
}

func TestGoingToAnAgentParkedInThePanesWindowUnparksIt(t *testing.T) {
	g, _ := parkedAgent(t)
	replies := ownParked(parkedIn("work", true))
	replies["focus 31"] = []ternReply{refuses(refusedFocus)}
	calls := parkedTern(g, replies)
	if err := focus31(g); err != nil {
		t.Fatal(err)
	}
	ran(t, calls, "focus 31", "ls --json", "inspect --json", "unpark 31")
}

func TestGoingToAnAgentParkedInAnotherWindowUnparksItThere(t *testing.T) {
	g, _ := parkedAgent(t)
	replies := elsewhere(true)
	replies["focus 31"] = []ternReply{refuses(refusedFocus)}
	calls := parkedTern(g, replies)
	if err := focus31(g); err != nil {
		t.Fatal(err)
	}
	ran(t, calls, "focus 31", "ls --json", "inspect --json", "ls --window  --json", "ls --window 2 --json", "unpark 31 --window 2")
}

func TestOpeningAParkedAgentUnparksItAndMovesIt(t *testing.T) {
	g, file := parkedAgent(t)
	replies := ownParked(parkedIn("work", true))
	replies["move 31 right-of 7 --json"] = []ternReply{refuses(refusedMove), says("{}")}
	calls := parkedTern(g, replies)
	if got := open31(g); got.Err != nil || !got.Moved || !got.Open {
		t.Fatalf("%+v", got)
	}
	ran(t, calls, "move 31 right-of 7 --json", "ls --json", "inspect --json", "unpark 31 --no-focus", "move 31 right-of 7 --json")
	if !seeded(t, file).Open {
		t.Error("agents.json does not read open")
	}
}

func TestSendingBackAParkedAgentUnparksIt(t *testing.T) {
	newShell := "new tab " + model.AgentSession + " --json"
	blockLeft := []string{"ls --json", "move 31 right-of 12 --json", "ls --json", "inspect --json", "unpark 31 --no-focus",
		"move 31 right-of 12 --json", "move 31 new-tab --json", "rename session kata agents kata agents", "rename 31 demo#ab12"}
	noBlockLeft := []string{"ls --json", newShell, "move 31 right-of 40 --json", "ls --json", "inspect --json", "unpark 31 --no-focus",
		"move 31 right-of 40 --json", "close 40 --json", "rename session kata agents kata agents", "rename 31 demo#ab12"}
	for name, c := range map[string]struct {
		listings []ternReply
		want     []string
	}{
		"parked by a session in view":             {[]ternReply{says(parkedIn("work", true))}, blockLeft},
		"parked by the hidden session":            {[]ternReply{says(parkedIn(model.AgentSession, true))}, blockLeft},
		"the only block of the hidden session":    {[]ternReply{says(parkedIn(model.AgentSession, false))}, noBlockLeft},
		"parked since the listing":                {[]ternReply{says(inView(true)), says(parkedIn("work", true))}, blockLeft},
		"parked since the listing, no block left": {[]ternReply{says(inView(false)), says(parkedIn("work", false))}, noBlockLeft},
	} {
		t.Run(name, func(t *testing.T) {
			g, file := parkedAgent(t)
			replies := ownParked("")
			replies["ls --json"] = c.listings
			replies[newShell] = []ternReply{says(`{"block":40}`)}
			replies["move 31 right-of 12 --json"] = []ternReply{refuses(refusedMove), says("{}")}
			replies["move 31 right-of 40 --json"] = []ternReply{refuses(refusedMove), says("{}")}
			calls := parkedTern(g, replies)
			if got := back31(g); got.Err != nil || !got.Moved {
				t.Fatalf("%+v", got)
			}
			ran(t, calls, c.want...)
			if !seeded(t, file).Background {
				t.Error("agents.json does not read background")
			}
		})
	}
}

func TestSendingBackAnAgentBroughtBackSinceTheListingMovesIt(t *testing.T) {
	newShell := "new tab " + model.AgentSession + " --json"
	for name, c := range map[string]struct {
		hiddenBlock bool
		want        []string
	}{
		"a block left in the hidden session": {true, []string{"ls --json", "move 31 right-of 12 --json", "move 31 new-tab --json",
			"rename session kata agents kata agents", "rename 31 demo#ab12"}},
		"no block left": {false, []string{"ls --json", newShell, "move 31 right-of 40 --json", "close 40 --json", "rename session kata agents kata agents", "rename 31 demo#ab12"}},
	} {
		t.Run(name, func(t *testing.T) {
			g, _ := parkedAgent(t)
			replies := ownParked(parkedIn("work", c.hiddenBlock))
			replies[newShell] = []ternReply{says(`{"block":40}`)}
			replies["unpark 31 --no-focus"] = []ternReply{refuses(refusedPark)}
			calls := parkedTern(g, replies)
			if got := back31(g); got.Err != nil || !got.Moved {
				t.Fatalf("%+v", got)
			}
			ran(t, calls, c.want...)
		})
	}
}

func TestAnAgentBroughtBackSinceTheListingIsShownAndPlaced(t *testing.T) {
	g, _ := parkedAgent(t)
	replies := ownParked(parkedIn("work", true))
	replies["focus 31"] = []ternReply{refuses(refusedFocus), says("")}
	replies["unpark 31"] = []ternReply{refuses(refusedPark)}
	replies["unpark 31 --no-focus"] = []ternReply{refuses(refusedPark)}
	replies["move 31 right-of 7 --json"] = []ternReply{refuses(refusedMove), says("{}")}
	calls := parkedTern(g, replies)
	if err := focus31(g); err != nil {
		t.Fatal(err)
	}
	ran(t, calls, "focus 31", "ls --json", "inspect --json", "unpark 31", "focus 31")
	*calls = nil
	if got := open31(g); got.Err != nil || !got.Moved {
		t.Fatalf("%+v", got)
	}
	ran(t, calls, "move 31 right-of 7 --json", "ls --json", "inspect --json", "unpark 31 --no-focus", "move 31 right-of 7 --json")
}

func TestPlacingAnAgentOfAnotherWindowUnparksNothing(t *testing.T) {
	for name, parked := range map[string]bool{"in a tab": false, "parked": true} {
		t.Run(name, func(t *testing.T) {
			g, _ := parkedAgent(t)
			replies := elsewhere(parked)
			replies["move 31 right-of 7 --json"] = []ternReply{refuses(refusedMove)}
			calls := parkedTern(g, replies)
			got := open31(g)
			wantErr(t, got.Err, "another Tern window")
			ran(t, calls, "move 31 right-of 7 --json", "ls --json", "inspect --json", "ls --window  --json", "ls --window 2 --json")

			replies["new session "+model.AgentSession+" --json"] = []ternReply{says(`{"block":40}`)}
			replies["move 31 right-of 40 --json"] = []ternReply{refuses(refusedMove)}
			*calls = nil
			got = back31(g)
			wantErr(t, got.Err, "another Tern window")
			ran(t, calls, "ls --json", "new session "+model.AgentSession+" --json", "move 31 right-of 40 --json",
				"ls --json", "inspect --json", "ls --window  --json", "ls --window 2 --json", "close 40 --json")
		})
	}
}

func TestAnAgentThatIsGoneOrCannotBeFoundKeepsTheFirstError(t *testing.T) {
	for name, listing := range map[string]ternReply{"gone": says(string(lsOf("7", "12"))), "windows not listed": refuses("tern ls: busy")} {
		t.Run(name, func(t *testing.T) {
			g, _ := parkedAgent(t)
			replies := map[string][]ternReply{"inspect --json": {says(oneWindow)}, "ls --json": {listing},
				"focus 31": {refuses(refusedFocus)}, "move 31 right-of 7 --json": {refuses(refusedMove)}}
			calls := parkedTern(g, replies)
			probe := []string{"ls --json"}
			if listing.err == "" {
				probe = append(probe, "inspect --json")
			}
			wantErr(t, focus31(g), refusedFocus)
			ran(t, calls, append([]string{"focus 31"}, probe...)...)

			*calls = nil
			wantErr(t, open31(g).Err, refusedMove)
			ran(t, calls, append([]string{"move 31 right-of 7 --json"}, probe...)...)
		})
	}

	// Send back reads the hidden session before anything: a gone block is refused at the move, an unreadable window at that read.
	g, _ := parkedAgent(t)
	replies := ownParked(`{"sessions":[{"name":"` + model.AgentSession + `","tabs":[{"id":6,"blocks":[{"id":12}]}]}]}`)
	replies["move 31 right-of 12 --json"] = []ternReply{refuses(refusedMove)}
	calls := parkedTern(g, replies)
	wantErr(t, back31(g).Err, refusedMove)
	ran(t, calls, "ls --json", "move 31 right-of 12 --json", "ls --json", "inspect --json")

	replies["ls --json"] = []ternReply{refuses("tern ls: busy")}
	*calls = nil
	wantErr(t, back31(g).Err, "tern ls: busy")
	ran(t, calls, "ls --json")
}

func TestAFailedUnparkShowsItsErrorAndMovesNothing(t *testing.T) {
	g, file := parkedAgent(t)
	replies := ownParked(parkedIn(model.AgentSession, true))
	replies["focus 31"] = []ternReply{refuses(refusedFocus)}
	replies["move 31 right-of 7 --json"] = []ternReply{refuses(refusedMove)}
	replies["move 31 right-of 12 --json"] = []ternReply{refuses(refusedMove)}
	replies["unpark 31"] = []ternReply{refuses(refusedPark)}
	replies["unpark 31 --no-focus"] = []ternReply{refuses(refusedPark)}
	calls := parkedTern(g, replies)
	before := seeded(t, file)

	const elsewhere = "take it from the parked panes of its Tern window"
	wantErr(t, focus31(g), refusedPark)
	wantErr(t, focus31(g), elsewhere)
	*calls = nil
	_ = focus31(g)
	ran(t, calls, "focus 31", "ls --json", "inspect --json", "unpark 31", "focus 31")

	*calls = nil
	placed := open31(g).Err
	wantErr(t, placed, refusedPark)
	wantErr(t, placed, elsewhere)
	ran(t, calls, "move 31 right-of 7 --json", "ls --json", "inspect --json", "unpark 31 --no-focus", "move 31 right-of 7 --json")

	*calls = nil
	got := back31(g)
	wantErr(t, got.Err, refusedPark)
	wantErr(t, got.Err, elsewhere)
	ran(t, calls, "ls --json", "move 31 right-of 12 --json", "ls --json", "inspect --json", "unpark 31 --no-focus",
		"move 31 right-of 12 --json")
	if after := seeded(t, file); got.Moved || after.Open != before.Open || after.Background != before.Background {
		t.Errorf("%+v, entry %+v, want nothing moved", got, after)
	}
}

func TestAMoveThatFailsAfterTheUnparkShowsItsError(t *testing.T) {
	g, file := parkedAgent(t)
	replies := ownParked(parkedIn("work", true))
	replies["move 31 right-of 7 --json"] = []ternReply{refuses(refusedMove), refuses("tern move: no room")}
	calls := parkedTern(g, replies)
	got := open31(g)
	wantErr(t, got.Err, "no room")
	ran(t, calls, "move 31 right-of 7 --json", "ls --json", "inspect --json", "unpark 31 --no-focus", "move 31 right-of 7 --json")
	if got.Moved || seeded(t, file).Open {
		t.Errorf("%+v, want nothing moved", got)
	}

	newShell := "new tab " + model.AgentSession + " --json"
	blockLeft := []string{"ls --json", "move 31 right-of 12 --json", "ls --json", "inspect --json", "unpark 31 --no-focus",
		"move 31 right-of 12 --json"}
	noBlockLeft := []string{"ls --json", newShell, "move 31 right-of 40 --json", "ls --json", "inspect --json", "unpark 31 --no-focus",
		"move 31 right-of 40 --json", "close 40 --json"}
	for name, c := range map[string]struct {
		session     string
		hiddenBlock bool
		hidden      bool
		want        []string
	}{
		"back in view":                              {"work", true, false, blockLeft},
		"back in the hidden session":                {model.AgentSession, true, true, blockLeft},
		"back in view, no block left":               {"work", false, false, noBlockLeft},
		"back in the hidden session, no block left": {model.AgentSession, false, true, noBlockLeft},
	} {
		t.Run(name, func(t *testing.T) {
			g, file := parkedAgent(t)
			replies := ownParked(parkedIn(c.session, c.hiddenBlock))
			replies[newShell] = []ternReply{says(`{"block":40}`)}
			replies["move 31 right-of 12 --json"] = []ternReply{refuses(refusedMove), refuses("tern move: no room")}
			replies["move 31 right-of 40 --json"] = []ternReply{refuses(refusedMove), refuses("tern move: no room")}
			calls := parkedTern(g, replies)
			got := back31(g)
			wantErr(t, got.Err, "no room")
			ran(t, calls, c.want...)
			if got.Moved != c.hidden || seeded(t, file).Background != c.hidden {
				t.Errorf("%+v, entry %+v, want in the hidden session: %t", got, seeded(t, file), c.hidden)
			}
		})
	}
}

// The Pane is in window 2, so a `tern ls` that names no window lists that one, and Tern's first window has the key "".
func TestAnAgentInTheFirstWindowIsFoundFromAPaneInAnother(t *testing.T) {
	g, file := parkedAgent(t)
	replies := map[string][]ternReply{
		"inspect --json":       {says(`{"clients":[{"window":"2","kind":"window"},{"window":"","kind":"remote"}]}`)},
		"ls --json":            {says(string(lsOf("7")))},
		"ls --window 2 --json": {says(string(lsOf("7")))},
		"ls --window  --json":  {says(string(lsOf("31")))},
		"focus 31":             {refuses(refusedFocus)},
	}
	calls := parkedTern(g, replies)
	if got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{})); got.Err != nil || len(got.Agents) != 1 {
		t.Errorf("%+v, want the agent of the first window kept", got)
	}
	seeded(t, file)
	*calls = nil
	if err := focus31(g); err != nil {
		t.Fatal(err)
	}
	ran(t, calls, "focus 31", "ls --json", "inspect --json", "ls --window 2 --json", "ls --window  --json", "focus 31 --window ")

	// The Pane's own window has no client (its machine is away): only the asking command names its key.
	replies["inspect --json"] = []ternReply{says(`{"clients":[{"window":"","kind":"window"},{"window":"2","kind":"cli"}]}`)}
	if got := as[model.AgentsPruned](t, run(t, g, model.PruneAgents{})); got.Err != nil || len(got.Agents) != 1 {
		t.Errorf("%+v, want the agent of the only attached window kept", got)
	}

	replies["ls --window  --json"] = []ternReply{says(parkedIn("work", true))}
	*calls = nil
	if err := focus31(g); err != nil {
		t.Fatal(err)
	}
	if last := (*calls)[len(*calls)-1]; last != "unpark 31 --window " {
		t.Errorf("last ran %q, want the first window to unpark it", last)
	}
}
