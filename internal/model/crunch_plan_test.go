package model

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/program"
)

// planIssue is an open, ready, unowned Issue "abc#<id>" with uid <id>; a priority below 0 means none.
func planIssue(id string, priority int, edits ...func(*CrunchCandidate)) CrunchCandidate {
	c := CrunchCandidate{UID: id, Ref: "abc#" + id, Ready: true}
	if priority >= 0 {
		c.Priority = &priority
	}
	for _, edit := range edits {
		edit(&c)
	}
	return c
}

func blockedBy(uids ...string) func(*CrunchCandidate) {
	return func(c *CrunchCandidate) { c.BlockedBy, c.Ready = uids, false }
}

func labelled(label string) func(*CrunchCandidate) {
	return func(c *CrunchCandidate) { c.Labels = []string{label} }
}

func ownedBy(owner string) func(*CrunchCandidate) {
	return func(c *CrunchCandidate) { c.Owner, c.Ready = owner, false }
}

func planEntry(id string, stage CrunchStage, files ...string) CrunchIssue {
	return CrunchIssue{UID: id, Ref: "abc#" + id, Stage: stage, Files: files}
}

func preparedEntries(ids ...string) []CrunchIssue {
	out := make([]CrunchIssue, len(ids))
	for i, id := range ids {
		out[i] = planEntry(id, CrunchPrepared)
	}
	return out
}

func planQuestion(id, issue string, asked int) CrunchQuestion {
	return CrunchQuestion{ID: id, IssueUID: issue, IssueRef: "abc#" + issue, State: CrunchWaiting, Asked: asked}
}

func uidsOf(issues []CrunchCandidate) []string {
	var out []string
	for _, c := range issues {
		out = append(out, c.UID)
	}
	return out
}

func whys(left []CrunchLeft) map[string]string {
	out := map[string]string{}
	for _, l := range left {
		out[l.UID] = l.Why
	}
	return out
}

func TestPlanCrunch(t *testing.T) {
	two := 2
	tests := []struct {
		name    string
		run     CrunchRun
		issues  []CrunchCandidate
		prepare []string
		start   []string
		ask     []string
		holds   map[string][]string
		close   []string
		working []string
		waiting map[string]string
		leftOut map[string]string
		below   int
		done    bool
	}{
		{
			name:    "order is priority then Kata's order",
			issues:  []CrunchCandidate{planIssue("1", 2), planIssue("2", 1), planIssue("3", 2), planIssue("4", 0)},
			prepare: []string{"4", "2", "1", "3"},
		},
		{
			name: "an urgent issue lifts its blockers through chains, also from below the floor",
			issues: []CrunchCandidate{
				planIssue("2", 2), planIssue("5", 2), planIssue("4", 4),
				planIssue("3", 3, blockedBy("4")), planIssue("1", 1, blockedBy("3")),
			},
			prepare: []string{"4", "3", "1", "2", "5"},
		},
		{
			name:    "equal effective priority puts the blocker first",
			issues:  []CrunchCandidate{planIssue("1", 2, blockedBy("2")), planIssue("2", 2)},
			prepare: []string{"2", "1"},
		},
		{
			name:   "no priority is below every floor",
			issues: []CrunchCandidate{planIssue("1", -1), planIssue("2", 4)},
			below:  2,
			done:   true,
		},
		{
			name:    "no priority is taken with all",
			run:     CrunchRun{Flags: CrunchFlags{All: true}},
			issues:  []CrunchCandidate{planIssue("1", -1), planIssue("2", 4)},
			prepare: []string{"2", "1"},
		},
		{
			name:    "no priority is still worked as a blocker",
			issues:  []CrunchCandidate{planIssue("1", -1), planIssue("2", 1, blockedBy("1"))},
			prepare: []string{"1", "2"},
		},
		{
			name: "a label filter takes matching issues and their unlabelled blockers",
			run:  CrunchRun{Flags: CrunchFlags{Label: "ui", Priority: &two}},
			issues: []CrunchCandidate{
				planIssue("1", 1), planIssue("2", 3), planIssue("3", 2, labelled("ui"), blockedBy("2")),
				planIssue("4", 4, labelled("ui")),
			},
			prepare: []string{"2", "3"},
			below:   1,
		},
		{
			name: "left out issues are listed with the reason",
			issues: []CrunchCandidate{
				planIssue("1", 1, ownedBy("alice")),
				planIssue("2", 1, func(c *CrunchCandidate) { c.RunIssue = true }),
				planIssue("3", 1, func(c *CrunchCandidate) { c.Plan = true }),
				planIssue("9", 1),
				planIssue("4", 1, func(c *CrunchCandidate) { c.InTeam, c.ParentUID = true, "9" }),
				planIssue("5", 1, func(c *CrunchCandidate) { c.Finished = true }),
				planIssue("6", 1, func(c *CrunchCandidate) { c.PRURL = "https://example.test/pr/1" }),
				planIssue("7", 1, func(c *CrunchCandidate) { c.Finished, c.ChangesAsked = true, true }),
			},
			prepare: []string{"7"},
			waiting: map[string]string{"9": "waits for its child abc#4: child of abc#9, which has a team"},
			leftOut: map[string]string{
				"1": "owned by alice",
				"2": "the issue of a crunch run",
				"3": "a plan issue",
				"4": "child of abc#9, which has a team",
				"5": "finished, waiting to be merged",
				"6": "has an open pull request",
			},
		},
		{
			name:    "an old run's claim without a record is listed as owned",
			run:     CrunchRun{Actor: "me"},
			issues:  []CrunchCandidate{planIssue("1", 1, ownedBy("me"))},
			leftOut: map[string]string{"1": "owned by me"},
			done:    true,
		},
		{
			name: "earlier work merged since is closed",
			issues: []CrunchCandidate{
				planIssue("1", 1, func(c *CrunchCandidate) { c.Finished, c.Merged = true, true }),
			},
			close: []string{"1"},
		},
		{
			name: "dependents of a blocker that cannot be worked wait for it",
			run:  CrunchRun{Issues: []CrunchIssue{planEntry("8", CrunchSkipped)}},
			issues: []CrunchCandidate{
				planIssue("1", 1, ownedBy("alice")),
				planIssue("2", 1, blockedBy("1")),
				planIssue("3", 1, blockedBy("2")),
				planIssue("4", 1, func(c *CrunchCandidate) { c.Ready = false }),
				planIssue("5", 1, blockedBy("4")),
				planIssue("6", 1, blockedBy("7")),
				planIssue("7", 1, blockedBy("6")),
				planIssue("8", 1),
				planIssue("9", 1, blockedBy("8")),
				planIssue("10", 1, blockedBy("x")),
			},
			waiting: map[string]string{
				"2":  "waits for abc#1: owned by alice",
				"3":  "waits for abc#2, which cannot be worked on",
				"4":  "scheduled for later or for someday",
				"5":  "waits for abc#4: scheduled for later or for someday",
				"6":  "in a blocking cycle with abc#7",
				"7":  "in a blocking cycle with abc#6",
				"9":  "waits for abc#8, which was skipped",
				"10": "waits for an unknown blocker x",
			},
			leftOut: map[string]string{"1": "owned by alice"},
			done:    true,
		},
		{
			name:    "a blocker outside the list does not block a ready issue",
			issues:  []CrunchCandidate{planIssue("1", 1, func(c *CrunchCandidate) { c.BlockedBy = []string{"x"} })},
			prepare: []string{"1"},
		},
		{
			name: "work an earlier run closed and nobody merged holds its dependents back, though they may be prepared",
			run:  CrunchRun{Started: 1, Issues: []CrunchIssue{planEntry("1", CrunchPrepared)}},
			issues: []CrunchCandidate{
				planIssue("1", 1, func(c *CrunchCandidate) { c.Unmerged = []string{"abc#9"} }),
				planIssue("2", 1, func(c *CrunchCandidate) { c.Unmerged = []string{"abc#9"} }),
			},
			prepare: []string{"2"},
			waiting: map[string]string{"1": "waits for abc#9 to be merged"},
		},
		{
			name: "dependents of work this run finished wait for the merge",
			run: CrunchRun{Started: 2, Issues: []CrunchIssue{
				{UID: "1", Ref: "abc#1", Stage: CrunchClosed, Commit: "c1"},
				{UID: "2", Ref: "abc#2", Stage: CrunchHanded, Finished: true},
				planEntry("3", CrunchPrepared), planEntry("4", CrunchPrepared),
			}},
			issues: []CrunchCandidate{
				planIssue("2", 1), planIssue("3", 1, func(c *CrunchCandidate) { c.BlockedBy = []string{"1"} }),
				planIssue("4", 1, blockedBy("2")),
			},
			waiting: map[string]string{"3": "waits for abc#1 to be merged", "4": "waits for abc#2 to be merged"},
			done:    true,
		},
		{
			name: "a file of worked or unmerged work makes an issue wait, the changelog never",
			run: CrunchRun{Started: 2, Issues: []CrunchIssue{
				planEntry("1", CrunchWorking, "internal/x.go", "CHANGELOG.md", "docs/"),
				{UID: "2", Ref: "abc#2", Stage: CrunchHanded, Finished: true, Files: []string{"y.go"}},
				planEntry("3", CrunchPrepared, "./internal/x.go"),
				planEntry("4", CrunchPrepared, "docs/guide/a.md"),
				planEntry("5", CrunchPrepared, "y.go"),
				planEntry("6", CrunchPrepared, "sub/CHANGELOG.md", "CHANGELOG.md", "z.go"),
			}},
			issues: []CrunchCandidate{
				planIssue("1", 1), planIssue("3", 1), planIssue("4", 1), planIssue("5", 1), planIssue("6", 1),
			},
			start:   []string{"6"},
			working: []string{"abc#1"},
			waiting: map[string]string{
				"3": "changes internal/x.go, like abc#1",
				"4": "changes docs/guide/a.md, like abc#1",
				"5": "changes y.go, like abc#2",
			},
		},
		{
			name: "only the first of two issues with a shared file starts",
			run: CrunchRun{Issues: []CrunchIssue{
				planEntry("1", CrunchPrepared, "internal/a.go"), planEntry("2", CrunchPrepared, "internal/"),
			}},
			issues:  []CrunchCandidate{planIssue("1", 1), planIssue("2", 2)},
			start:   []string{"1"},
			waiting: map[string]string{"2": "changes internal/, like abc#1"},
		},
		{
			name: "parallel caps start but not prepare",
			run: CrunchRun{Flags: CrunchFlags{Parallel: 2}, Started: 1, Issues: append(preparedEntries("2", "3"),
				planEntry("1", CrunchWorking))},
			issues:  []CrunchCandidate{planIssue("1", 1), planIssue("2", 1), planIssue("3", 1), planIssue("4", 1), planIssue("5", 1)},
			prepare: []string{"4", "5"},
			start:   []string{"2"},
			working: []string{"abc#1"},
		},
		{
			name: "limit caps start and prepare, closed in preparation does not count",
			run: CrunchRun{Flags: CrunchFlags{Limit: 3}, Started: 1, Issues: []CrunchIssue{
				planEntry("1", CrunchWorking), planEntry("2", CrunchPrepared), planEntry("9", CrunchClosed),
			}},
			issues:  []CrunchCandidate{planIssue("1", 1), planIssue("2", 1), planIssue("3", 1), planIssue("4", 1)},
			prepare: []string{"3"},
			start:   []string{"2"},
			working: []string{"abc#1"},
		},
		{
			name: "an answered aside issue continues past a reached limit",
			run: CrunchRun{Flags: CrunchFlags{Limit: 1}, Started: 1, Issues: []CrunchIssue{
				planEntry("1", CrunchAside), planEntry("2", CrunchPrepared),
			}},
			issues:  []CrunchCandidate{planIssue("1", 1), planIssue("2", 1)},
			start:   []string{"1"},
			waiting: map[string]string{"2": "over the limit of 1"},
		},
		{
			name: "a started issue that is prepared again is not counted twice against the limit",
			run: CrunchRun{Flags: CrunchFlags{Limit: 2}, Started: 1, Issues: []CrunchIssue{
				{UID: "1", Ref: "abc#1", Stage: CrunchPrepared, StartedAt: &time.Time{}}, planEntry("2", CrunchPrepared),
			}},
			issues: []CrunchCandidate{planIssue("1", 1), planIssue("2", 1)},
			start:  []string{"1", "2"},
		},
		{
			name: "an issue started before starts again past a reached limit",
			run: CrunchRun{Flags: CrunchFlags{Limit: 1}, Started: 1, Issues: []CrunchIssue{
				{UID: "1", Ref: "abc#1", Stage: CrunchPrepared, StartedAt: &time.Time{}},
			}},
			issues: []CrunchCandidate{planIssue("1", 1)},
			start:  []string{"1"},
		},
		{
			name: "a continued issue counts for parallel",
			run: CrunchRun{Flags: CrunchFlags{Parallel: 1}, Started: 2, Issues: []CrunchIssue{
				planEntry("1", CrunchWorking), planEntry("2", CrunchAside),
			}},
			issues:  []CrunchCandidate{planIssue("1", 1), planIssue("2", 1)},
			working: []string{"abc#1"},
		},
		{
			name:    "nothing starts before the first preparation is through",
			run:     CrunchRun{Issues: preparedEntries("1")},
			issues:  []CrunchCandidate{planIssue("1", 1), planIssue("2", 1)},
			prepare: []string{"2"},
		},
		{
			name: "a question counts as prepared for the first start",
			run:  CrunchRun{Issues: preparedEntries("1"), Questions: []CrunchQuestion{planQuestion("q", "2", 0)}},
			issues: []CrunchCandidate{
				planIssue("1", 1), planIssue("2", 1),
			},
			start:   []string{"1"},
			waiting: map[string]string{"2": "waits for the answer to its question"},
		},
		{
			name:    "newcomers during work hold nothing back",
			run:     CrunchRun{Started: 1, Issues: append(preparedEntries("2"), planEntry("1", CrunchWorking))},
			issues:  []CrunchCandidate{planIssue("1", 1), planIssue("2", 1), planIssue("3", 0)},
			prepare: []string{"3"},
			start:   []string{"2"},
			working: []string{"abc#1"},
		},
		{
			name: "a question keeps its issue, what it blocks and what is held for it",
			run: CrunchRun{
				Issues: []CrunchIssue{
					planEntry("1", CrunchPrepared), planEntry("2", CrunchPrepared),
					{UID: "3", Ref: "abc#3", Stage: CrunchPrepared, HeldFor: []string{"q"}}, planEntry("4", CrunchPrepared),
				},
				Questions: []CrunchQuestion{planQuestion("q", "1", 0)},
			},
			issues: []CrunchCandidate{
				planIssue("1", 1), planIssue("2", 1, blockedBy("1")), planIssue("3", 1), planIssue("4", 1),
			},
			start: []string{"4"},
			waiting: map[string]string{
				"1": "waits for the answer to its question",
				"2": "waits for the answer to a question on abc#1",
				"3": "waits for the answer to a question on abc#1",
			},
		},
		{
			name: "the first questions go out while the unaffected work runs, the one holding most first",
			run: CrunchRun{
				Started:   1,
				Issues:    append(preparedEntries("2", "3", "4", "5"), planEntry("1", CrunchWorking)),
				Questions: []CrunchQuestion{planQuestion("one", "2", 0), planQuestion("three", "3", 0)},
			},
			issues: []CrunchCandidate{
				planIssue("1", 1), planIssue("2", 1), planIssue("3", 1), planIssue("4", 1, blockedBy("3")),
				planIssue("5", 1, blockedBy("4")),
			},
			ask:     []string{"three", "one"},
			holds:   map[string][]string{"three": {"abc#3", "abc#4", "abc#5"}, "one": {"abc#2"}},
			working: []string{"abc#1"},
			waiting: map[string]string{
				"2": "waits for the answer to its question",
				"3": "waits for the answer to its question",
				"4": "waits for the answer to a question on abc#3",
				"5": "waits for the answer to a question on abc#3",
			},
		},
		{
			name: "a question from the work waits until nothing is being worked",
			run: CrunchRun{
				Started:   2,
				Issues:    []CrunchIssue{planEntry("1", CrunchWorking), planEntry("2", CrunchAside)},
				Questions: []CrunchQuestion{planQuestion("q", "2", 0)},
			},
			issues:  []CrunchCandidate{planIssue("1", 1), planIssue("2", 1)},
			working: []string{"abc#1"},
			waiting: map[string]string{"2": "waits for the answer to its question"},
		},
		{
			name: "a question asked once comes back when nothing else is left",
			run: CrunchRun{
				Started:   1,
				Issues:    preparedEntries("1"),
				Questions: []CrunchQuestion{planQuestion("q", "1", 1)},
			},
			issues:  []CrunchCandidate{planIssue("1", 1)},
			ask:     []string{"q"},
			holds:   map[string][]string{"q": {"abc#1"}},
			waiting: map[string]string{"1": "waits for the answer to its question"},
		},
		{
			name: "a question asked twice is not asked again",
			run: CrunchRun{
				Issues:    preparedEntries("1"),
				Questions: []CrunchQuestion{planQuestion("q", "1", 2)},
			},
			issues:  []CrunchCandidate{planIssue("1", 1)},
			waiting: map[string]string{"1": "waits for the answer to its question"},
			done:    true,
		},
		{
			name:    "work that is still running is not done",
			run:     CrunchRun{Started: 1, Issues: []CrunchIssue{planEntry("1", CrunchWorking)}},
			issues:  []CrunchCandidate{planIssue("1", 1)},
			working: []string{"abc#1"},
		},
		{
			name: "an empty record over an empty project is done",
			done: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := PlanCrunch(tc.run, tc.issues)
			for _, list := range []struct {
				name      string
				got, want []string
			}{
				{"prepare", uidsOf(got.Prepare), tc.prepare},
				{"start", uidsOf(got.Start), tc.start},
				{"ask", got.Ask, tc.ask},
				{"close", uidsOf(got.Close), tc.close},
				{"working", got.Working, tc.working},
			} {
				if !slices.Equal(list.got, list.want) {
					t.Errorf("%s = %q, want %q", list.name, list.got, list.want)
				}
			}
			if !maps.EqualFunc(got.Holds, tc.holds, slices.Equal[[]string]) {
				t.Errorf("holds = %q, want %q", got.Holds, tc.holds)
			}
			if !maps.Equal(whys(got.Waiting), tc.waiting) {
				t.Errorf("waiting = %q, want %q", whys(got.Waiting), tc.waiting)
			}
			if !maps.Equal(whys(got.LeftOut), tc.leftOut) {
				t.Errorf("left out = %q, want %q", whys(got.LeftOut), tc.leftOut)
			}
			if got.BelowFloor != tc.below || got.Done != tc.done {
				t.Errorf("below floor %d, done %v; want %d, %v", got.BelowFloor, got.Done, tc.below, tc.done)
			}
		})
	}
}

func TestCrunchPlanKey(t *testing.T) {
	a := []CrunchCandidate{{UID: "1"}}
	base := CrunchPlan{Prepare: a}
	same := CrunchPlan{Prepare: a, Working: []string{"abc#2"}, Waiting: []CrunchLeft{{UID: "3"}}, BelowFloor: 4}
	if base.Key() != same.Key() {
		t.Errorf("key changed with nothing new to do: %q, %q", base.Key(), same.Key())
	}
	for name, other := range map[string]CrunchPlan{
		"start": {Start: a},
		"ask":   {Prepare: a, Ask: []string{"q"}},
		"close": {Prepare: a, Close: a},
		"done":  {Prepare: a, Done: true},
	} {
		if base.Key() == other.Key() {
			t.Errorf("%s: key %q did not change", name, base.Key())
		}
	}
}

// A lead whose program closes no question form by itself would wait at one while its work goes on, so it asks only once nothing
// is being worked; omp's form times out, and it asks the first round at once.
func TestCrunchPlanAsksALeadWithoutATimeLimitOnlyWhenNothingIsWorked(t *testing.T) {
	issues := []CrunchCandidate{planIssue("1", 1), planIssue("2", 1)}
	run := CrunchRun{Issues: []CrunchIssue{{UID: "1", Stage: CrunchWorking}}, Questions: []CrunchQuestion{planQuestion("q", "2", 0)}}
	for p, ask := range map[program.Program][]string{"": {"q"}, program.Claude: nil, program.Pi: nil, program.Codex: nil} {
		run.LeadProgram = p
		if got := PlanCrunch(run, issues); !slices.Equal(got.Ask, ask) {
			t.Errorf("lead %q with work under way: ask %q, want %q", p, got.Ask, ask)
		}
	}
	run.LeadProgram, run.Issues = program.Claude, []CrunchIssue{{UID: "1", Stage: CrunchClosed}}
	if got := PlanCrunch(run, issues[1:]); !slices.Equal(got.Ask, []string{"q"}) {
		t.Errorf("claude with nothing under way: ask %q", got.Ask)
	}
}

// A merge still to come can free work: a question is not over before it, and a lead whose form has no limit does not wait at
// one until then. The question that keeps its own pull request back is asked, or neither would ever move.
func TestCrunchPlanDoesNotTakeAMergeToComeForNothingToDo(t *testing.T) {
	issues := []CrunchCandidate{planIssue("1", 1), planIssue("2", 1)}
	q := planQuestion("q", "2", 0)
	run := CrunchRun{Issues: []CrunchIssue{{UID: "1", Stage: CrunchMerging}, {UID: "2", Stage: CrunchAside}}, Questions: []CrunchQuestion{q}}
	run.LeadProgram = program.Claude
	if got := PlanCrunch(run, issues); got.Ask != nil {
		t.Errorf("claude asks %q while a merge is to come", got.Ask)
	}
	run.LeadProgram, run.Questions[0].Asked = program.Omp, 1
	if got := PlanCrunch(run, issues); got.Ask != nil {
		t.Errorf("omp asks %q a second time while a merge is to come", got.Ask)
	}
	run.LeadProgram, run.Questions, run.Issues = program.Claude, []CrunchQuestion{planQuestion("q", "1", 0)}, run.Issues[:1]
	if got := PlanCrunch(run, issues[:1]); !slices.Equal(got.Ask, []string{"q"}) || !got.AskLast {
		t.Errorf("the question holding the only merge: ask %q, last %v", got.Ask, got.AskLast)
	}
}

func TestAPlanWithoutWorkSaysWhy(t *testing.T) {
	zero, three := 0, 3
	ready := func(uid string, priority *int, labels ...string) CrunchCandidate {
		return CrunchCandidate{UID: uid, Ref: "demo#" + uid, Priority: priority, Labels: labels, Ready: true}
	}
	owned := ready("o", &zero, "ui")
	owned.Owner = "sam"
	held := ready("h", &zero, "bug")
	held.Ready, held.BlockedBy = false, []string{"o"}
	merged := ready("m", &zero)
	merged.Finished, merged.Merged = true, true
	for _, c := range []struct {
		name   string
		flags  CrunchFlags
		issues []CrunchCandidate
		want   string
	}{
		{"no Issue has the label", CrunchFlags{Label: "crunch-trail"}, []CrunchCandidate{ready("a", &zero, "crunch-trial")}, `no open Issue has the label "crunch-trail"`},
		{"no Issue at all", CrunchFlags{}, nil, "no Issue at P3 or above is ready"},
		{"all below the priority", CrunchFlags{Priority: &zero}, []CrunchCandidate{ready("a", &three), ready("b", nil)}, "no Issue at P0 or above is ready; left out for a lower priority or none: 2"},
		{"the label's only Issue is owned", CrunchFlags{Label: "ui", All: true}, []CrunchCandidate{owned, ready("a", &zero)}, `no Issue with the label "ui" is ready (demo#o: owned by sam)`},
		{"what waits is named before its blocker", CrunchFlags{Label: "bug"}, []CrunchCandidate{owned, held}, `no Issue with the label "bug" at P3 or above is ready (demo#h: waits for demo#o: owned by sam, and 1 more)`},
		{"an earlier run's merged Issue does not hide the label", CrunchFlags{Label: "crunch-trail"}, []CrunchCandidate{merged}, `no open Issue has the label "crunch-trail"`},
	} {
		plan := PlanCrunch(CrunchRun{Flags: c.flags, State: CrunchRunning}, c.issues)
		if got := plan.Nothing(c.flags); !plan.Refused() || got != c.want {
			t.Errorf("%s: refused %v, %q, want %q", c.name, plan.Refused(), got, c.want)
		}
	}
}
