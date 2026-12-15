package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// With no daemon answering the read of a short id, the folder's Binding alone names the Issue, and whose the matched entries are
// is not known. What each verb does with such a match is pinned here, beside the matrix of short_id_rule_test.go.

var errDown = errors.New("no reachable kata daemon")

// downTeamSend answers a team verb with the daemon down: the local writes land, every read and drive of the daemon fails.
func downTeamSend(wrote *int, driven *int) func(model.Cmd) model.Msg {
	down := ruleUnreachable.answer()
	return func(cmd model.Cmd) model.Msg {
		switch cmd := cmd.(type) {
		case model.LoadAgentTarget:
			return down
		case model.SetTeamPaused:
			*wrote++
			return model.TeamPausedSet{ParentRef: ruleAway.ref, Paused: cmd.Paused}
		case model.LoadTeamKids:
			return model.TeamKidsLoaded{Err: errDown}
		case model.DriveTeams:
			*driven++
			return model.TeamsDriven{Err: errDown}
		}
		panic("unexpected command")
	}
}

func downTeamFiles(teams ...model.Team) func() ([]model.Team, []model.AgentEntry, []model.AgentState, error) {
	return func() ([]model.Team, []model.AgentEntry, []model.AgentState, error) { return teams, nil, nil, nil }
}

func TestStopOfAnAgentTheBindingNamesHoldsItsHandOffWithTheDaemonDown(t *testing.T) {
	ws := boundWorkspace(t, "demo")
	for _, entry := range []ruleEntry{ruleHere, ruleAway} {
		f := newStopFake()
		f.hostAgents = agentsOf([]ruleEntry{entry})
		var out bytes.Buffer
		plan := stopPlan(t, nil, "aa11", "--hand-off")
		var reads int
		if err := runStop(plan, ws, f.hostAgents, ruleSend(ruleUnreachable.answer(), &reads, f.send), &out); err != nil {
			t.Errorf("%s: %v", entry.name, err)
		}
		stops := f.sentOf("StopAgent")
		if len(stops) != 1 || !stops[0].(model.StopAgent).HoldHandOff || len(f.sentOf("HandOffAgent")) != 0 || !strings.Contains(out.String(), "No hand-off was written") {
			t.Errorf("%s: sent %+v, out %q, want the stop with the hand-off held and none written", entry.name, f.sent, out.String())
		}
	}
}

func TestStopOfABlockWithTheDaemonDownHoldsTheHandOffOfATaggedAgent(t *testing.T) {
	f := newStopFake()
	f.hostAgents[0].DaemonUID, f.hostAgents[0].DaemonName = "d2", "work"
	var out bytes.Buffer
	plan := stopPlan(t, nil, "77", "--hand-off")
	plan.ReachedDaemon = reaches("")
	if err := runStop(plan, "/w", f.hostAgents, f.send, &out); err != nil {
		t.Fatal(err)
	}
	if stops := f.sentOf("StopAgent"); len(stops) != 1 || !stops[0].(model.StopAgent).HoldHandOff || len(f.sentOf("HandOffAgent")) != 0 {
		t.Errorf("sent %+v", f.sent)
	}
}

func TestTeamReadOfATeamTheBindingNamesPrintsItWithoutChildrenWithTheDaemonDown(t *testing.T) {
	ws := boundWorkspace(t, "demo")
	var wrote, driven int
	for _, asJSON := range []bool{false, true} {
		var out bytes.Buffer
		plan := LaunchPlan{Subcommand: "team", TargetRef: "aa11", JSON: asJSON}
		if err := runTeam(plan, ws, downTeamFiles(ruleAway.team()), teamNow, downTeamSend(&wrote, &driven), &out); err != nil {
			t.Fatalf("json %v: %v", asJSON, err)
		}
		if !strings.Contains(out.String(), "demo#aa11") || !strings.Contains(out.String(), "need the daemon") {
			t.Errorf("json %v: %q, want the team and the note that its children need the daemon", asJSON, out.String())
		}
		if asJSON {
			var got struct{ Children []any }
			if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Children == nil || len(got.Children) != 0 {
				t.Errorf("json %q: %v", out.String(), err)
			}
		}
	}
}

func TestTeamPauseAndResumeOfATeamTheBindingNamesWriteAndSucceedWithTheDaemonDown(t *testing.T) {
	ws := boundWorkspace(t, "demo")
	for _, verb := range []string{"pause", "resume"} {
		for _, asJSON := range []bool{false, true} {
			var wrote, driven int
			var out bytes.Buffer
			plan := LaunchPlan{Subcommand: "team", TeamVerb: verb, TargetRef: "aa11", JSON: asJSON}
			err := runTeamPause(plan, ws, downTeamFiles(ruleAway.team()), teamNow, downTeamSend(&wrote, &driven), &out)
			if err != nil || wrote != 1 || driven != 0 {
				t.Errorf("%s json %v: err %v, wrote %d, drove %d, out %q, want one write, no drive, exit 0", verb, asJSON, err, wrote, driven, out.String())
			}
			if asJSON && (!strings.Contains(out.String(), `"ParentRef":"demo#aa11"`) || strings.Count(out.String(), "\n") != 1) {
				t.Errorf("%s: %q, want the team as one JSON object", verb, out.String())
			}
		}
	}
}

func TestMessageToAnIssueTheBindingNamesDeliversThenFailsWithTheDaemonDown(t *testing.T) {
	s := &sender{verified: true, account: "dana", remoteErr: errDown, issueErr: errDown}
	var out bytes.Buffer
	plan := message(t, map[string]string{"KATA_AUTHOR": "dana"}, "aa11", "-m", "hi")
	err := runMessage(plan, boundWorkspace(t, "demo"), agentsOf([]ruleEntry{ruleAway}), s.send, &out)
	if len(s.sent) != 1 || err == nil {
		t.Errorf("sent %d, err %v, want the local agent written and an error", len(s.sent), err)
	}
}

// An untagged agent's hand-off cannot be held with no daemon answering (the Gateway holds only tagged entries), so none is written and
// the output says the hand-off needs the daemon, whether the agent is named by its Issue or by its block.
func TestStopHandOffOfAnUntaggedAgentSaysItNeedsTheDaemonWhenNoneAnswers(t *testing.T) {
	for _, ref := range []string{"aa11", ruleUntagged.block} {
		f := newStopFake()
		f.hostAgents = agentsOf([]ruleEntry{ruleUntagged})
		var out bytes.Buffer
		var reads int
		plan := stopPlan(t, nil, ref, "--hand-off")
		err := runStop(plan, boundWorkspace(t, "demo"), f.hostAgents, ruleSend(ruleUnreachable.answer(), &reads, f.send), &out)
		if err == nil || !strings.Contains(err.Error(), "the hand-off needs the daemon") || len(f.sentOf("HandOffAgent")) != 0 || len(f.sentOf("StopAgent")) != 1 {
			t.Errorf("%s: err %v, sent %+v, want the stop and an error saying the hand-off needs the daemon", ref, err, f.sent)
		}
	}
}

// A tagged agent named by its block whose daemon drops between the command's connection and the read of the Issue is not an untagged
// one: the output carries the connection error, not the untagged-agent clause.
func TestStopHandOffOfATaggedAgentWhoseDaemonDroppedReportsTheConnectionError(t *testing.T) {
	f := newStopFake()
	f.hostAgents = agentsOf([]ruleEntry{ruleHere})
	var out bytes.Buffer
	var reads int
	plan := stopPlan(t, nil, ruleHere.block, "--hand-off")
	plan.ReachedDaemon = reaches("d1")
	err := runStop(plan, boundWorkspace(t, "demo"), f.hostAgents, ruleSend(ruleUnreachable.answer(), &reads, f.send), &out)
	if err == nil || !strings.Contains(err.Error(), "no reachable kata daemon") || strings.Contains(err.Error(), "started before tern-kata tagged") || len(f.sentOf("HandOffAgent")) != 0 {
		t.Errorf("err %v, sent %+v, want the connection error with no untagged-agent clause and no hand-off", err, f.sent)
	}
}

// Under a match named by the Binding only, two teams of one Issue on different daemons cannot be told apart: neither is picked.
func TestTeamVerbsRefuseSeveralTeamsTheBindingNamesAndNameTheirDaemons(t *testing.T) {
	ws := boundWorkspace(t, "demo")
	home, away := ruleHere.team(), ruleAway.team()
	home.DaemonName = "home"
	files := downTeamFiles(home, away)
	var wrote, driven int
	for _, verb := range []string{"", "pause", "resume"} {
		var out bytes.Buffer
		plan := LaunchPlan{Subcommand: "team", TeamVerb: verb, TargetRef: "aa11"}
		var err error
		if verb == "" {
			err = runTeam(plan, ws, files, teamNow, downTeamSend(&wrote, &driven), &out)
		} else {
			err = runTeamPause(plan, ws, files, teamNow, downTeamSend(&wrote, &driven), &out)
		}
		if err == nil || !strings.Contains(err.Error(), "home") || !strings.Contains(err.Error(), "away") || wrote != 0 {
			t.Errorf("%q: err %v, wrote %d, want a refusal naming both daemons and no write", verb, err, wrote)
		}
	}
}

// A resume that only the Binding named starts no child now, and its --json says so in Note.
func TestTeamResumeJSONOfATeamTheBindingNamesSaysNoChildWasStarted(t *testing.T) {
	var wrote, driven int
	var out bytes.Buffer
	plan := LaunchPlan{Subcommand: "team", TeamVerb: "resume", TargetRef: "aa11", JSON: true}
	if err := runTeamPause(plan, boundWorkspace(t, "demo"), downTeamFiles(ruleAway.team()), teamNow, downTeamSend(&wrote, &driven), &out); err != nil {
		t.Fatal(err)
	}
	var got struct{ Note string }
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || !strings.Contains(got.Note, teamNoDriveNeedsDaemon) {
		t.Errorf("out %q, err %v, want Note to say no child was started now", out.String(), err)
	}
}
