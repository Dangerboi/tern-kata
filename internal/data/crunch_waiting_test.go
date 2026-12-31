package data

import (
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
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
	waiting(false)
	h.later(31 * time.Minute)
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
	h.idle()
	h.later(time.Hour)
	h.drive(h.gateway)
	if r := h.record(); r.NudgedAt != nil || r.State != model.CrunchRunning {
		t.Fatalf("nudged while the question %s stands: %+v", id, r)
	}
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
