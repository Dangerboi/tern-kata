package main

import (
	"bytes"
	"errors"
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
		return model.AgentTarget{Issue: model.Issue{UID: ruleHere.uid, QualifiedID: "demo#aa11", ProjectID: 3, ProjectName: "demo", Status: "open"}}
	case ruleNotFound:
		return model.AgentTarget{Err: errors.New(daemonWords), NotFound: true}
	case ruleUnreachable:
		return model.AgentTarget{Err: errors.New("no reachable kata daemon"), Unreachable: true}
	}
	return model.AgentTarget{Err: errors.New("the daemon answered 500: boom")}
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
			plan.DaemonUID = "d1"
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
		err := runAgents(LaunchPlan{TargetRef: ref, DaemonUID: "d1"}, ws, agentsOf(entries), ruleSend(answer, &reads, s.send), &out)
		return inOutput(out.String(), entries, ruleEntry.address), reads, err
	}},
	{"message", func(t *testing.T, ws, ref string, answer model.AgentTarget, entries []ruleEntry) ([]string, int, error) {
		var reads int
		var out bytes.Buffer
		s := &sender{verified: true, account: "dana"}
		plan := message(t, map[string]string{"KATA_AUTHOR": "dana"}, ref, "-m", "hi")
		plan.DaemonUID = "d1"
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
			err := runTeam(LaunchPlan{Subcommand: "team", TargetRef: ref, DaemonUID: "d1"}, ws, files, teamNow, send, &bytes.Buffer{})
			if err == nil || strings.Contains(err.Error(), "--daemon") {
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
			err := runTeamPause(LaunchPlan{Subcommand: "team", TeamVerb: "pause", TargetRef: ref, DaemonUID: "d1"}, ws, files, teamNow, send, &bytes.Buffer{})
			if wrote && e.daemon == "d2" {
				t.Errorf("team pause wrote to the team of another daemon: %s", e.name)
			}
			if wrote || err != nil && strings.Contains(err.Error(), "--daemon") {
				reached = append(reached, e.name)
			} else {
				failed = err
			}
		}
		return reached, reads, failed
	}},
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
		if _, _, err := teamOnRef(teams, "aa11", "d1", "/unbound", ruleSend(outcome.answer(), &reads, nil)); err == nil || !strings.Contains(err.Error(), "<project>#aa11") {
			t.Errorf("team, %s: %v", outcome, err)
		}
	}
}

// A ref that names its Project, an Issue's uid or an address never reads the Issue, and matches across every daemon.
func TestAQualifiedRefOrUidIsMatchedAcrossDaemonsWithNoRead(t *testing.T) {
	ulid := "01HZZZZZZZZZZZZZZZZZZZZZZZ"
	byUID := ruleHere
	byUID.uid = ulid
	for _, ref := range []string{"demo#aa11", "demo/aa11", ulid} {
		entries := []ruleEntry{byUID, ruleUntagged, ruleAway, ruleHereOther, ruleAwayOther, ruleHereStale}
		want := []string{"untagged", "away", "hereStale"}
		if ref == ulid {
			want = []string{"here"}
		} else {
			want = append(want, "here")
		}
		for _, verb := range ruleVerbs {
			reached, reads, _ := verb.run(t, "/unbound", ref, ruleOther.answer(), entries)
			if reads != 0 {
				t.Errorf("%s %s: read the Issue", verb.name, ref)
			}
			if len(reached) != len(want) {
				t.Errorf("%s %s: reached %v, want %v", verb.name, ref, reached, want)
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
