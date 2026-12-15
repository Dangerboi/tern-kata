package main

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// The rule of a bare short id for stop, agents, message and team (read, pause, resume): the daemon the command reaches (D0, uid
// "d1") answers the read `start` makes, and the answer decides which entries and teams the id names:
//
//	Found        D0's entries by the Issue's uid, entries of other daemons by its qualified ref
//	NotFound     the folder's Binding names the Issue: entries of other daemons by <binding>#<id>, D0's none
//	Unreachable  the Binding names the Issue for every entry
//	other error  refused
//
// An unbound folder falls back to the short part of the entries' refs.
//
// D0's uid is what the read answers (AgentTarget.DaemonUID): the commands below are given none of their own for a short id, and
// the unreachable answer, as in life, carries none. A ref that is no short id reads nothing, and D0 is asked of the command
// (LaunchPlan.ReachedDaemon).
type ruleEntry struct {
	name, uid, ref, daemon, block string
}

var (
	ruleHere       = ruleEntry{"here", "uid-demo-aa11", "demo#aa11", "d1", "1"}
	ruleUntagged   = ruleEntry{"untagged", "uid-demo-aa11", "demo#aa11", "", "2"}
	ruleAway       = ruleEntry{"away", "uid-away-aa11", "demo#aa11", "d2", "3"}
	ruleHereOther  = ruleEntry{"hereOther", "uid-other-aa11", "other#aa11", "d1", "4"}
	ruleAwayOther  = ruleEntry{"awayOther", "uid-away-other-aa11", "other#aa11", "d2", "5"}
	ruleHereStale  = ruleEntry{"hereStale", "uid-stale-aa11", "demo#aa11", "d1", "6"}
	ruleAllEntries = []ruleEntry{ruleHere, ruleUntagged, ruleAway, ruleHereOther, ruleAwayOther, ruleHereStale}
)

func (e ruleEntry) address() string { return "dana/omp-" + e.block }

func (e ruleEntry) agentEntry() model.AgentEntry {
	return model.AgentEntry{IssueUID: e.uid, IssueRef: e.ref, ProjectID: 3, Block: e.block, Teammate: "omp", Address: e.address(), DaemonUID: e.daemon, DaemonName: "away"}
}

func (e ruleEntry) team() model.Team {
	return model.Team{ParentUID: e.uid, ParentRef: e.ref, ProjectID: 3, Project: "demo", Limit: 2, State: model.TeamRunning, DaemonUID: e.daemon, DaemonName: "away"}
}

type ruleOutcome string

const (
	ruleFound       ruleOutcome = "found"
	ruleNotFound    ruleOutcome = "notfound"
	ruleUnreachable ruleOutcome = "unreachable"
	ruleOther       ruleOutcome = "other"
)

const daemonWords = `issue "aa11" not found`

// answer is D0's reply to the read `start` makes of the bare id.
func (o ruleOutcome) answer() model.AgentTarget {
	switch o {
	case ruleFound:
		return model.AgentTarget{Issue: model.Issue{UID: ruleHere.uid, QualifiedID: "demo#aa11", ProjectID: 3, ProjectName: "demo", Status: "open"}, DaemonUID: "d1"}
	case ruleNotFound:
		return model.AgentTarget{Err: errors.New(daemonWords), NotFound: true, DaemonUID: "d1"}
	case ruleUnreachable:
		return model.AgentTarget{Err: errors.New("no reachable kata daemon"), Unreachable: true}
	}
	return model.AgentTarget{Err: errors.New("the daemon answered 500: boom"), DaemonUID: "d1"}
}

// reachedFor is the ReachedDaemon of a command given ref: D0 is asked only for a ref no read answers, and a short id's read must
// supply it, so none is set for one (a call of it fails the test).
func reachedFor(t *testing.T, ref string) func() string {
	if bareIssueRef(ref) && !model.IsIssueUID(ref) {
		return func() string {
			t.Errorf("a short id asked the daemon that the read had answered")
			return ""
		}
	}
	return reaches("d1")
}

// ruleVerb runs one verb on the entries it is given, with the read answered as answer says, and says which entries it reached, the
// error it ended with and the reads of the Issue it made.
type ruleVerb struct {
	name string
	run  func(t *testing.T, ws, ref string, answer model.AgentTarget, entries []ruleEntry) (reached []string, reads int, err error)
}

func inOutput(out string, entries []ruleEntry, mark func(ruleEntry) string) []string {
	var reached []string
	for _, e := range entries {
		if strings.Contains(out, mark(e)) {
			reached = append(reached, e.name)
		}
	}
	return reached
}

func ruleSend(answer model.AgentTarget, reads *int, rest func(model.Cmd) model.Msg) func(model.Cmd) model.Msg {
	return func(cmd model.Cmd) model.Msg {
		if _, ok := cmd.(model.LoadAgentTarget); ok {
			*reads++
			return answer
		}
		return rest(cmd)
	}
}

func agentsOf(entries []ruleEntry) []model.IssueAgent {
	list := make([]model.AgentEntry, len(entries))
	for i, e := range entries {
		list[i] = e.agentEntry()
	}
	return running(list...)
}

var ruleVerbs = []ruleVerb{
	{"stop", func(t *testing.T, ws, ref string, answer model.AgentTarget, entries []ruleEntry) ([]string, int, error) {
		var reached []string
		var reads int
		var failed error
		// stop acts on one agent: each entry is tried alone
		for _, e := range entries {
			f := newStopFake()
			f.hostAgents = agentsOf([]ruleEntry{e})
			plan := stopPlan(t, nil, ref)
			plan.ReachedDaemon = reachedFor(t, ref)
			err := runStop(plan, ws, f.hostAgents, ruleSend(answer, &reads, f.send), &bytes.Buffer{})
			if len(f.sentOf("StopAgent")) == 1 {
				reached = append(reached, e.name)
			} else {
				failed = err
			}
		}
		return reached, reads, failed
	}},
	{"agents", func(t *testing.T, ws, ref string, answer model.AgentTarget, entries []ruleEntry) ([]string, int, error) {
		var reads int
		var out bytes.Buffer
		s := &sender{}
		err := runAgents(LaunchPlan{TargetRef: ref, ReachedDaemon: reachedFor(t, ref)}, ws, agentsOf(entries), ruleSend(answer, &reads, s.send), &out)
		return inOutput(out.String(), entries, ruleEntry.address), reads, err
	}},
	{"message", func(t *testing.T, ws, ref string, answer model.AgentTarget, entries []ruleEntry) ([]string, int, error) {
		var reads int
		var out bytes.Buffer
		s := &sender{verified: true, account: "dana"}
		plan := message(t, map[string]string{"KATA_AUTHOR": "dana"}, ref, "-m", "hi")
		plan.ReachedDaemon = reachedFor(t, ref)
		err := runMessage(plan, ws, agentsOf(entries), ruleSend(answer, &reads, s.send), &out)
		return inOutput(out.String(), entries, ruleEntry.address), reads, err
	}},
	{"team read", func(t *testing.T, ws, ref string, answer model.AgentTarget, entries []ruleEntry) ([]string, int, error) {
		var reached []string
		var reads int
		var failed error
		for _, e := range entries {
			teams := []model.Team{e.team()}
			files := func() ([]model.Team, []model.AgentEntry, []model.AgentState, error) { return teams, nil, nil, nil }
			send := ruleSend(answer, &reads, func(cmd model.Cmd) model.Msg { return model.TeamKidsLoaded{} })
			err := runTeam(LaunchPlan{Subcommand: "team", TargetRef: ref, ReachedDaemon: reachedFor(t, ref)}, ws, files, teamNow, send, &bytes.Buffer{})
			if err == nil || refusedByDaemon(err) {
				reached = append(reached, e.name)
			} else {
				failed = err
			}
		}
		return reached, reads, failed
	}},
	{"team pause", func(t *testing.T, ws, ref string, answer model.AgentTarget, entries []ruleEntry) ([]string, int, error) {
		var reached []string
		var reads int
		var failed error
		for _, e := range entries {
			teams := []model.Team{e.team()}
			files := func() ([]model.Team, []model.AgentEntry, []model.AgentState, error) { return teams, nil, nil, nil }
			wrote := false
			send := ruleSend(answer, &reads, func(cmd model.Cmd) model.Msg {
				if _, ok := cmd.(model.SetTeamPaused); ok {
					wrote = true
					return model.TeamPausedSet{ParentRef: e.ref}
				}
				return model.TeamKidsLoaded{}
			})
			err := runTeamPause(LaunchPlan{Subcommand: "team", TeamVerb: "pause", TargetRef: ref, ReachedDaemon: reachedFor(t, ref)}, ws, files, teamNow, send, &bytes.Buffer{})
			if wrote && e.daemon == "d2" && !answer.Unreachable {
				t.Errorf("team pause wrote to the team of another daemon: %s", e.name)
			}
			if wrote || err != nil && refusedByDaemon(err) {
				reached = append(reached, e.name)
			} else {
				failed = err
			}
		}
		return reached, reads, failed
	}},
}

// refusedByDaemon says err is the refusal of a matched team of another daemon, or of one whose daemon cannot be told.
func refusedByDaemon(err error) bool {
	return strings.Contains(err.Error(), "--daemon") || strings.Contains(err.Error(), "cannot tell which daemon")
}

func TestAShortIdIsReadOnTheDaemonTheCommandReachesAndMatchesPerDaemon(t *testing.T) {
	cases := []struct {
		outcome ruleOutcome
		ws      string // a Project name binds the folder to it; "" leaves it unbound
		want    []string
	}{
		{ruleFound, "demo", []string{"here", "untagged", "away"}},
		{ruleFound, "renamed", []string{"here", "untagged", "away"}},
		{ruleNotFound, "demo", []string{"away"}},
		{ruleUnreachable, "demo", []string{"here", "untagged", "away", "hereStale"}},
		{ruleNotFound, "", []string{"here", "untagged", "away", "hereStale"}},
		{ruleUnreachable, "", []string{"here", "untagged", "away", "hereStale"}},
		{ruleOther, "demo", nil},
	}
	for _, c := range cases {
		for _, verb := range ruleVerbs {
			t.Run(verb.name+"/"+string(c.outcome)+"/"+c.ws, func(t *testing.T) {
				ws := "/unbound"
				if c.ws != "" {
					ws = boundWorkspace(t, c.ws)
				}
				entries := ruleAllEntries
				if c.ws == "" {
					entries = []ruleEntry{ruleHere, ruleUntagged, ruleAway, ruleHereStale} // one Project, or the folder asks for the Project
				}
				reached, reads, err := verb.run(t, ws, "aa11", c.outcome.answer(), entries)
				names := map[string]bool{}
				for _, n := range reached {
					names[n] = true
				}
				for _, e := range entries {
					if want := slicesContainsName(c.want, e.name); names[e.name] != want {
						t.Errorf("%s: reached %v, want %v", e.name, reached, c.want)
						break
					}
				}
				if reads == 0 {
					t.Error("the Issue was never read")
				}
				if c.outcome == ruleOther && (err == nil || !strings.Contains(err.Error(), "500: boom")) {
					t.Errorf("err %v, want the daemon's error", err)
				}
			})
		}
	}
}

func slicesContainsName(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

// With the daemon answering that no Issue has the id, an entry of another daemon is matched by the Binding's Project; with none
// matched the verb refuses with the daemon's words, and with one matched it does not.
func TestShortIdTheDaemonSaysNamesNoIssueIsRefusedOnlyWhenNothingMatched(t *testing.T) {
	ws := boundWorkspace(t, "demo")
	for _, verb := range ruleVerbs {
		t.Run(verb.name, func(t *testing.T) {
			reached, _, err := verb.run(t, ws, "aa11", ruleNotFound.answer(), []ruleEntry{ruleHere, ruleHereOther, ruleAwayOther})
			if len(reached) != 0 || err == nil || !strings.Contains(err.Error(), daemonWords) {
				t.Errorf("nothing matches: reached %v, err %v, want the daemon's words", reached, err)
			}
			reached, _, err = verb.run(t, ws, "aa11", ruleNotFound.answer(), []ruleEntry{ruleHere, ruleAway})
			if len(reached) != 1 || reached[0] != "away" || (verb.name == "agents" || verb.name == "message") && err != nil && strings.Contains(err.Error(), daemonWords) {
				t.Errorf("one matches: reached %v, err %v", reached, err)
			}
		})
	}
}

// In a folder with no Binding the id is matched by the short part of the entries' refs: one Project is accepted, several are
// refused naming them and asking for <project>#<id>.
func TestShortIdInAnUnboundFolderOfAnotherProjectMatchesLocallyAndRefusesSeveralProjects(t *testing.T) {
	for _, outcome := range []ruleOutcome{ruleNotFound, ruleUnreachable} {
		for _, verb := range ruleVerbs {
			t.Run(verb.name+"/"+string(outcome), func(t *testing.T) {
				if verb.name == "stop" || strings.HasPrefix(verb.name, "team") {
					return // these act on one entry or team: the several-Projects refusal is run through a list below
				}
				_, _, err := verb.run(t, "/unbound", "aa11", outcome.answer(), []ruleEntry{ruleHere, ruleHereOther})
				if err == nil || !strings.Contains(err.Error(), "<project>#aa11") || !strings.Contains(err.Error(), "demo, other") {
					t.Errorf("err %v, want the ask for <project>#aa11 naming demo and other", err)
				}
			})
		}
	}
	for _, outcome := range []ruleOutcome{ruleNotFound, ruleUnreachable} {
		f := newStopFake()
		f.hostAgents = agentsOf([]ruleEntry{ruleHere, ruleHereOther})
		var reads int
		plan := stopPlan(t, nil, "aa11")
		err := runStop(plan, "/unbound", f.hostAgents, ruleSend(outcome.answer(), &reads, f.send), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "<project>#aa11") || len(f.sentOf("StopAgent")) != 0 {
			t.Errorf("stop, %s: %v, sent %+v", outcome, err, f.sent)
		}
		teams := []model.Team{ruleHere.team(), ruleHereOther.team()}
		if _, _, _, err := teamOnRef(teams, "aa11", reaches("d1"), "/unbound", ruleSend(outcome.answer(), &reads, nil)); err == nil || !strings.Contains(err.Error(), "<project>#aa11") {
			t.Errorf("team, %s: %v", outcome, err)
		}
	}
}

// A ref that names its Project or an Issue's uid never reads the Issue, and matches by the entries' own fields across every daemon:
// the entries named are exactly the ones on that Issue, whichever daemon they run on.
func TestAQualifiedRefOrUidIsMatchedAcrossDaemonsWithNoRead(t *testing.T) {
	ulid := "01HZZZZZZZZZZZZZZZZZZZZZZZ"
	byUID := ruleHere
	byUID.uid = ulid
	entries := []ruleEntry{byUID, ruleUntagged, ruleAway, ruleHereOther, ruleAwayOther, ruleHereStale}
	for ref, want := range map[string][]string{
		"demo#aa11": {"here", "untagged", "away", "hereStale"},
		"demo/aa11": {"here", "untagged", "away", "hereStale"},
		ulid:        {"here"},
	} {
		for _, verb := range ruleVerbs {
			reached, reads, _ := verb.run(t, "/unbound", ref, ruleOther.answer(), entries)
			if reads != 0 {
				t.Errorf("%s %s: read the Issue", verb.name, ref)
			}
			slices.Sort(reached)
			if wanted := slices.Sorted(slices.Values(want)); !slices.Equal(reached, wanted) {
				t.Errorf("%s %s: reached %v, want %v", verb.name, ref, reached, wanted)
			}
		}
	}
}

// With no daemon to say which Issue the id names, the Binding does: a Binding that cannot be read is an error naming the file, and a
// Binding of another name than the entries' Project reaches none of them.
func TestShortIdWithTheDaemonUnreachableReadsTheBindingOrRefuses(t *testing.T) {
	for _, verb := range ruleVerbs {
		t.Run(verb.name, func(t *testing.T) {
			reached, _, err := verb.run(t, brokenWorkspace(t), "aa11", ruleUnreachable.answer(), []ruleEntry{ruleHere})
			if len(reached) != 0 || err == nil || !strings.Contains(err.Error(), ".kata.toml") {
				t.Errorf("unreadable Binding: reached %v, err %v, want the file named", reached, err)
			}
			if reached, _, _ := verb.run(t, boundWorkspace(t, "renamed"), "aa11", ruleUnreachable.answer(), []ruleEntry{ruleHere, ruleAway}); len(reached) != 0 {
				t.Errorf("a Binding of another name reached %v", reached)
			}
		})
	}
}

// With the daemon down the Binding names the Issue, and what it names is this daemon's: a tagged team is paused and a tagged agent
// messaged, there being no daemon to ask which one is D0. In a folder with no Binding nothing claims it: a tagged entry stays held
// as one whose daemon cannot be told.
func TestShortIdWithTheDaemonDownClaimsTheBoundIssueForThisDaemonOnly(t *testing.T) {
	down := ruleUnreachable.answer()
	if down.DaemonUID != "" {
		t.Fatalf("an unreachable answer carries the uid %q", down.DaemonUID)
	}
	var reads int
	paused := false
	pauseSend := ruleSend(down, &reads, func(cmd model.Cmd) model.Msg {
		if _, ok := cmd.(model.SetTeamPaused); ok {
			paused = true
			return model.TeamPausedSet{ParentRef: ruleAway.ref}
		}
		return model.TeamKidsLoaded{}
	})
	files := func() ([]model.Team, []model.AgentEntry, []model.AgentState, error) {
		return []model.Team{ruleAway.team()}, nil, nil, nil
	}
	pause := func(ws string) error {
		paused = false
		plan := LaunchPlan{Subcommand: "team", TeamVerb: "pause", TargetRef: "aa11", ReachedDaemon: reachedFor(t, "aa11")}
		return runTeamPause(plan, ws, files, teamNow, pauseSend, &bytes.Buffer{})
	}
	if err := pause(boundWorkspace(t, "demo")); err != nil || !paused {
		t.Errorf("team pause, bound: err %v, paused %v, want the tagged team paused", err, paused)
	}
	if err := pause("/unbound"); err == nil || !strings.Contains(err.Error(), "cannot tell which daemon") || paused {
		t.Errorf("team pause, unbound: err %v, paused %v, want the team held as one of an unknown daemon", err, paused)
	}
	message := func(ws string) (string, error) {
		var out bytes.Buffer
		s := &sender{verified: true, account: "dana"}
		plan := message(t, map[string]string{"KATA_AUTHOR": "dana"}, "aa11", "-m", "hi")
		plan.ReachedDaemon = reachedFor(t, "aa11")
		err := runMessage(plan, ws, agentsOf([]ruleEntry{ruleAway}), ruleSend(down, &reads, s.send), &out)
		return out.String(), cmpWritten(err, s)
	}
	if out, err := message(boundWorkspace(t, "demo")); err != nil {
		t.Errorf("message, bound: %v\n%s, want the tagged agent written", err, out)
	}
	if out, err := message("/unbound"); err == nil || !strings.Contains(out, "cannot tell which daemon") {
		t.Errorf("message, unbound: %v\n%s, want the agent held as one of an unknown daemon", err, out)
	}
}

// cmpWritten is err, or a failure when the fake wrote no message.
func cmpWritten(err error, s *sender) error {
	if err == nil && len(s.sent) == 0 {
		return errors.New("nothing was written")
	}
	return err
}

// A folder bound to a Project that only another daemon has: the reached daemon (d1) says the Project is not set up, which is no
// Issue there, so `stop aa11` finds the agent of d2 on demo#aa11 by the Binding, and an agent of d1 on the same ref is not matched.
func TestStopFindsTheAgentOfADaemonThatHasTheBoundProjectWhenTheReachedDaemonLacksIt(t *testing.T) {
	ws := boundWorkspace(t, "demo")
	words := `Project "demo" is not set up on this daemon.`
	lacks := model.AgentTarget{Err: errors.New(words), NotFound: true, DaemonUID: "d1"}
	for _, tc := range []struct {
		entry   ruleEntry
		stopped bool
	}{{ruleAway, true}, {ruleHere, false}} {
		f := newStopFake()
		f.hostAgents = agentsOf([]ruleEntry{tc.entry})
		plan := stopPlan(t, nil, "aa11")
		var reads int
		err := runStop(plan, ws, f.hostAgents, ruleSend(lacks, &reads, f.send), &bytes.Buffer{})
		if got := len(f.sentOf("StopAgent")) == 1; got != tc.stopped || !tc.stopped && (err == nil || !strings.Contains(err.Error(), words)) {
			t.Errorf("%s: stopped %v, err %v, want stopped %v", tc.entry.name, got, err, tc.stopped)
		}
	}
}
