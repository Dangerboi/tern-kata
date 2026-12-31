package data

import (
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
	g "go.kenn.io/kata/pkg/client/generated"
)

// A lead at its question form, or waiting inside a turn for its subagents, cannot run a command: it must not be paused as
// silent, and has its 30 minutes anew once the wait is over.
func TestACrunchLeadThatWaitsInItsTurnIsNotSilent(t *testing.T) {
	h := newDriveHost(t)
	h.issue("Urgent", 1)
	h.begin()
	h.idle()
	h.drive(h.gateway)
	if h.record().ToldAt == nil {
		t.Fatal("the lead was not told")
	}
	waiting := func(over bool) {
		t.Helper()
		got := h.gateway.crunchLead(t.Context(), model.CrunchLeadCall{RunUID: h.record().IssueUID, Verb: model.CrunchLeadWaiting, Over: over})
		if got.Err != nil {
			t.Fatal(got.Err)
		}
	}
	for range 31 {
		waiting(false)
		h.later(time.Minute)
	}
	// What the drive read before the wait was reported must not pause the run after it.
	before := *h.record()
	before.LeadWait = nil
	waiting(false)
	var out model.CrunchDriven
	if err := h.gateway.pauseUnheardLead(h.runsFile(), before, model.CrunchPauseLeadSilent, "", h.clock(), &out); err != nil {
		t.Fatal(err)
	}
	h.drive(h.gateway)
	if r := h.record(); r.State != model.CrunchRunning {
		t.Fatalf("a waiting lead was paused: %s %s", r.State, r.Pause)
	}
	waiting(true)
	h.later(29 * time.Minute)
	h.drive(h.gateway)
	if r := h.record(); r.State != model.CrunchRunning {
		t.Fatalf("paused %s before the 30 minutes after the wait", r.Pause)
	}
	h.later(2 * time.Minute)
	h.drive(h.gateway)
	if r := h.record(); r.Pause != model.CrunchPauseLeadSilent {
		t.Fatalf("state %s %s, want the silent pause", r.State, r.Pause)
	}
}

// pi's and Codex's leads ask in their chat and end their turn: with nothing changed they are not told there is work, and do
// not ask again.
func TestACrunchQuestionAskedInTheChatIsNotNudgedAbout(t *testing.T) {
	h := newDriveHost(t)
	uid := h.issue("Urgent", 1)
	h.begin()
	var id string
	h.edit(func(r *model.CrunchRun) (err error) {
		r.LeadProgram = program.Codex
		if err := r.Prepare(uid, "demo#a", "Urgent", nil, nil); err != nil {
			return err
		}
		id, err = r.AddQuestion(model.CrunchQuestion{IssueUID: uid, IssueRef: "demo#a", Text: "Which way?"})
		return err
	})
	if text := h.next(); !strings.Contains(text, "Which way?") {
		t.Fatalf("not asked: %s", text)
	}
	turnOver := func(cut bool) {
		t.Helper()
		got := h.gateway.crunchLead(t.Context(), model.CrunchLeadCall{RunUID: h.record().IssueUID, Verb: model.CrunchLeadTurnOver, Cut: cut})
		if got.Err != nil {
			t.Fatal(got.Err)
		}
	}
	later := func() model.CrunchRun {
		t.Helper()
		h.clearMessage(h.record())
		h.edit(func(r *model.CrunchRun) error { r.Nudged, r.NudgedAt, r.ToldAt = "", nil, nil; return nil })
		h.idle()
		h.later(time.Hour)
		h.drive(h.gateway)
		return *h.record()
	}
	// Printing the question is not asking it: nothing has said yet how the turn ended.
	if later().NudgedAt == nil {
		t.Fatalf("not told of the question %s while its turn may still be cut short", id)
	}
	// The turn was cut short before the lead asked.
	turnOver(true)
	if later().NudgedAt == nil {
		t.Fatalf("not told of the question %s it never asked", id)
	}
	if text := h.next(); !strings.Contains(text, "Which way?") {
		t.Fatalf("not asked again: %s", text)
	}
	turnOver(false)
	// A later turn that is cut short takes nothing back.
	turnOver(true)
	if r := later(); r.NudgedAt != nil || r.State != model.CrunchRunning {
		t.Fatalf("nudged while the question %s stands: %+v", id, r)
	}
	h.clearMessage(h.record())
	h.edit(func(r *model.CrunchRun) error {
		_, err := r.AddQuestion(model.CrunchQuestion{IssueUID: uid, IssueRef: "demo#a", Text: "And this?"})
		return err
	})
	h.drive(h.gateway)
	if h.record().NudgedAt == nil {
		t.Fatal("a new question was not told of")
	}
}

// An agent of its own that hit a usage limit while the run was paused for another reason is told to go on once it runs.
func TestACrunchAgentStoppedDuringAnotherPauseIsWokenLater(t *testing.T) {
	f := newLeadFixture(t, model.CrunchFlags{FullAgents: true})
	if _, err := UpdateCrunchRun(f.file, f.run, func(r *model.CrunchRun) error {
		r.PauseFor(model.CrunchPauseAsked, "")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got := f.gateway.crunchLead(f.ctx, model.CrunchLeadCall{RunUID: f.run, Worker: "Crunch-ab12", Agent: "Crunch-ab12",
		Verb: model.CrunchLeadProviderError, Status: 429, Text: "limit"})
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	runs, err := ReadCrunchRuns(f.file)
	f.must(err)
	if !runs[0].WakeAgents || runs[0].Pause != model.CrunchPauseAsked {
		t.Errorf("record %+v", runs[0])
	}
}

// omp is told what it was told before other programs could lead, word for word: a form that timed out still ends with
// `asked`, or the question would be asked without end.
func TestACrunchQuestionToolLeadRunsAskedAfterTheFormCloses(t *testing.T) {
	for _, p := range []program.Program{program.Omp, program.Claude} {
		prompt := CrunchLeadPrompt(model.StartAgent{Lead: &model.CrunchLead{}}, "", nil, p)
		if !strings.Contains(prompt, "A form that timed out or was dismissed is no answer. Then run `") {
			t.Errorf("%s rules: %s", p, prompt)
		}
		if step := crunchWordsOf[p].step; !strings.Contains(step, "A form that timed out or was dismissed is no answer. When it closes, run") {
			t.Errorf("%s step: %s", p, step)
		}
	}
	omp := CrunchLeadPrompt(model.StartAgent{Lead: &model.CrunchLead{}}, "", nil, program.Omp)
	if !strings.Contains(omp, "since a form that times out sends what is preselected), no field is required.") {
		t.Errorf("omp rules: %s", omp)
	}
	for _, p := range []program.Program{program.Codex, program.Pi} {
		if step := crunchWordsOf[p].step; !strings.Contains(step, "Once they have answered") {
			t.Errorf("%s step: %s", p, step)
		}
	}
}

// The step as the lead reads it names the command to answer with, for every program.
func TestTheCrunchQuestionStepNamesItsCommands(t *testing.T) {
	for p := range crunchWordsOf {
		h := newDriveHost(t)
		uid := h.issue("Urgent", 1)
		h.begin()
		h.edit(func(r *model.CrunchRun) error {
			r.LeadProgram = p
			if err := r.Prepare(uid, "demo#a", "Urgent", nil, nil); err != nil {
				return err
			}
			_, err := r.AddQuestion(model.CrunchQuestion{IssueUID: uid, IssueRef: "demo#a", Text: "Which way?"})
			return err
		})
		text := h.next()
		if !strings.Contains(text, "`"+crunchLeadCmd+" answer <id> --text T`") || !strings.Contains(text, "`"+crunchLeadCmd+" asked`") || strings.Contains(text, "%!") {
			t.Errorf("%s: %s", p, text)
		}
	}
}

// Codex refuses a task name in use, and only a number after the name is counted for the Issue.
func TestACodexLeadIsToldHowToNameALaterSubagent(t *testing.T) {
	prompt := CrunchLeadPrompt(model.StartAgent{Lead: &model.CrunchLead{}}, "", nil, program.Codex)
	if !strings.Contains(prompt, "ending in `_2`, `_3`") {
		t.Errorf("rules: %s", prompt)
	}
}

// kata-plugin for Claude Code and Codex names its subagent by its own name, in its own namespace, on the Issue it claims.
func TestACrunchClaimMadeForAClaudeOrCodexSubagentIsTheRuns(t *testing.T) {
	run := model.CrunchRun{Actor: "tester", LeadSessions: []string{"s1"}}
	for name, metadata := range map[string]map[string]any{
		"claude": {"teammate": "fix-auth-1a2b3c", "claude.session_id": "s1", "claude.subagent_id": "a1b2", "claude.subagent_name": "Fix Auth"},
		"codex":  {"teammate": "root-fix-9f9f9f", "codex.session_id": "s1", "codex.subagent_id": "root/fix"},
		"stale omp marks": {"teammate": "fix-auth-1a2b3c", "omp.session_id": "other", "omp.subagent_id": "Old", "claude.session_id": "s1",
			"claude.subagent_id": "a1b2", "claude.subagent_name": "Fix-Auth"},
	} {
		var state CrunchIssueState
		state.claimMarks(metadata)
		if !crunchDelegated(run, state) {
			t.Errorf("%s: not the run's: %+v", name, state)
		}
	}
}

// A start that died leaves Launching set. Only a live one vouches for a teammate the run does not know yet.
func TestACrunchStartThatDiedMakesNoClaimTheRunsOwn(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	run := model.CrunchRun{Actor: "tester"}
	claim := CrunchIssueState{Owner: run.Claimant(), Teammate: "somebody-9"}
	for age, foreign := range map[time.Duration]bool{time.Second: false, model.TeamPendingMaxAge: true} {
		sign := now.Add(-age)
		issue := model.CrunchIssue{Launching: true, StartSign: &sign}
		if crunchForeign(run, issue, claim, now) != foreign {
			t.Errorf("a sign of life %s old: foreign %v", age, !foreign)
		}
	}
	if !crunchForeign(run, model.CrunchIssue{Launching: true}, claim, now) {
		t.Error("a start that ended still vouches")
	}
}

// What an agent wrote before its lead was told to mend the pull request is no report that the mend is done.
func TestACrunchReportFromBeforeAMendIsNotOfTheMend(t *testing.T) {
	told := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	issue := model.CrunchIssue{Stage: model.CrunchMerging, StartedAt: new(told.Add(-time.Hour)), PR: &model.CrunchPR{Head: "abc", Failing: []string{"test"}}}
	issue.MendTold("7", told)
	comment := g.CommentOut{Teammate: new("worker-1")}
	for after, report := range map[time.Duration]bool{-time.Minute: false, time.Minute: true} {
		comment.CreatedAt = told.Add(after)
		if crunchReport(model.CrunchRun{}, issue, comment) != report {
			t.Errorf("a comment %s after the lead was told: report %v", after, !report)
		}
	}
}

// A paused run lists no stuck agent, so the pause itself has to say which one the lead left unread.
func TestTheCrunchPauseForASilentLeadNamesTheStuckIssue(t *testing.T) {
	h := newDriveHost(t)
	h.issue("Urgent", 1)
	stuck := h.issue("Stuck", 2)
	h.begin()
	h.idle()
	h.drive(h.gateway)
	h.edit(func(r *model.CrunchRun) error {
		r.Issues = append(r.Issues, model.CrunchIssue{UID: stuck, Ref: "demo#stuck", Stage: model.CrunchWorking, Progress: &model.CrunchProgress{Still: 2}})
		return nil
	})
	h.later(31 * time.Minute)
	h.drive(h.gateway)
	if r := h.record(); r.Pause != model.CrunchPauseLeadSilent || !strings.Contains(r.PauseNote, "demo#stuck") {
		t.Fatalf("%s %s: %q", r.State, r.Pause, r.PauseNote)
	}
}
