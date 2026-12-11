package worker

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	g "go.kenn.io/kata/pkg/client/generated"
)

func TestTheTriggerOfARunFollowsKatasOwnDerivation(t *testing.T) {
	occurrence := time.Date(2026, 12, 9, 7, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		manual  bool
		started time.Time
		zero    bool
		want    string
	}{
		"manual":          {manual: true, started: occurrence, want: "request"},
		"on time":         {started: occurrence, want: "scheduled"},
		"two minutes":     {started: occurrence.Add(120 * time.Second), want: "scheduled"},
		"a second over":   {started: occurrence.Add(121 * time.Second), want: "catchup"},
		"no occurrence":   {started: occurrence, zero: true, want: ""},
		"manual and late": {manual: true, started: occurrence.Add(time.Hour), want: "request"},
	} {
		t.Run(name, func(t *testing.T) {
			j := &Journal{Manual: c.manual, Occurrence: occurrence, StartedAt: c.started}
			if c.zero {
				j.Occurrence = time.Time{}
			}
			if got := summaryV2(j, cronjob.RunRunning, "").Trigger; got != c.want {
				t.Fatalf("trigger %q, want %q", got, c.want)
			}
		})
	}
}

func TestARequestedRunsOccurrenceKeyMakesItsTriggerRequest(t *testing.T) {
	j := &Journal{OccurrenceKey: requestKey("01ABC"), Occurrence: time.Date(2026, 12, 9, 7, 0, 0, 0, time.UTC)}
	j.StartedAt = j.Occurrence.Add(time.Hour)
	if got := summaryV2(j, cronjob.RunRunning, "").Trigger; got != "request" {
		t.Fatalf("trigger %q, want request", got)
	}
}

func TestOnlyAReasonFirstLineIsAStructuredReason(t *testing.T) {
	if got := summaryV2(&Journal{}, cronjob.RunSucceeded, "interrupted: the agent's own words").Reason; got != "" {
		t.Fatalf("reason %q from an agent's final text, want none", got)
	}
}

func TestAWorkflowEndingOnAStepsTimeoutLeadsItsSummaryWithTheTimeoutCode(t *testing.T) {
	j := journalAt(PhaseAdmitted, "", func(j *Journal) {
		j.Workflow = &WorkflowPlan{Name: "w", Steps: []PlanStep{{Key: "a", Kind: cronjob.StepCommand}}}
		j.Steps = []StepRecord{{Key: "a", State: StepFailed, Tries: 1, Exit: &ExitRecord{TimedOut: true}, Summary: "slow"}}
	})
	if err := j.finishWorkflow(time.Now()); err != nil {
		t.Fatal(err)
	}
	if code := structuredReason(j.Outcome.Summary); code != "timeout" {
		t.Fatalf("summary %q, want it to lead with reason: timeout", j.Outcome.Summary)
	}
}

func TestAStructuredSummaryAlwaysFitsKatasLimit(t *testing.T) {
	plan := &WorkflowPlan{}
	var steps []StepRecord
	for i := range 16 {
		key := "s" + string(rune('a'+i))
		plan.Steps = append(plan.Steps, PlanStep{Key: key, Kind: cronjob.StepPrompt})
		steps = append(steps, StepRecord{Key: key, State: StepSucceeded, Tries: 1, Summary: strings.Repeat("é", 2500)})
	}
	j := &Journal{Workflow: plan, Steps: steps, Manual: true}
	message := strings.Repeat("m", 60*1024)
	v := summaryV2(j, cronjob.RunSucceeded, message)
	body := g.Summary{Version: 1, Message: &message}
	summaryWire(v, &body)
	raw, err := json.Marshal(body)
	if err != nil || len(raw) > 64*1024 {
		t.Fatalf("encoded summary of %d bytes (%v), want at most 64 KiB", len(raw), err)
	}
	if len(body.Steps) != 16 {
		t.Fatalf("%d steps kept, want all 16 with their messages trimmed", len(body.Steps))
	}
}

func TestTheReasonOfASummaryIsTheCodeOfItsMessage(t *testing.T) {
	j := &Journal{}
	if got := summaryV2(j, cronjob.RunFailed, cronjob.ReasonMessage("timeout", "timed out after 1m0s")).Reason; got != "timeout" {
		t.Fatalf("reason %q, want timeout", got)
	}
	if got := summaryV2(j, cronjob.RunFailed, "it broke").Reason; got != "" {
		t.Fatalf("reason %q, want none", got)
	}
}

func TestEachStepOfAWorkflowKeepsItsStateAsKatasStatus(t *testing.T) {
	start := time.Date(2026, 12, 9, 7, 0, 0, 0, time.UTC)
	steps := []StepRecord{
		{Key: "a", State: StepSucceeded, Tries: 1, StartedAt: start, EndedAt: start.Add(time.Second), Exit: &ExitRecord{Code: 0, At: start.Add(time.Second)}},
		{Key: "b", State: StepFailed, Tries: 2, Summary: "cancelled by ann"},
		{Key: "c", State: StepFailed, Tries: 1, Summary: "exit 3", StartedAt: start.Add(time.Hour), Exit: &ExitRecord{Code: 3, At: start}},
		{Key: "d", State: StepSkipped, Summary: "skipped: a step it runs after did not succeed"},
		{Key: "e", State: StepRunning, Tries: 1},
		{Key: "f", State: StepFailed, Tries: 1, Exit: &ExitRecord{Code: -1, TimedOut: true, At: start}},
		{Key: "g"},
	}
	plan := &WorkflowPlan{Steps: make([]PlanStep, len(steps))}
	for i, s := range steps {
		plan.Steps[i] = PlanStep{Key: s.Key, Kind: cronjob.StepCommand}
	}
	j := &Journal{Workflow: plan, Steps: steps, Phase: PhaseFinished}
	got := summaryV2(j, cronjob.RunFailed, "x").Steps
	want := map[string]string{"a": "succeeded", "b": "cancelled", "c": "failed", "d": "skipped", "e": "running", "f": "failed"}
	if len(got) != len(want) {
		t.Fatalf("steps %+v, want %d (the pending one left out)", got, len(want))
	}
	for _, s := range got {
		if s.Status != want[s.Key] {
			t.Errorf("step %s is %q, want %q", s.Key, s.Status, want[s.Key])
		}
	}
	byKey := map[string]SummaryStep{}
	for _, s := range got {
		byKey[s.Key] = s
	}
	if a := byKey["a"]; a.Attempts != 1 || a.ExitCode == nil || *a.ExitCode != 0 || !a.EndedAt.Equal(start.Add(time.Second)) {
		t.Errorf("step a %+v, want one attempt, exit 0 and its end", a)
	}
	if c := byKey["c"]; c.ExitCode == nil || *c.ExitCode != 3 || !c.EndedAt.IsZero() {
		t.Errorf("step c %+v, want exit 3 and no end before its start", c)
	}
	if f := byKey["f"]; f.ExitCode != nil || f.Reason != "timeout" {
		t.Errorf("step f %+v, want no exit code and the timeout reason", f)
	}
}

func TestAHeldStepIsUnknownInTheSummary(t *testing.T) {
	j := journalAt(PhaseStarted, "", func(j *Journal) {
		j.Workflow = &WorkflowPlan{Steps: []PlanStep{{Key: "a", Kind: cronjob.StepCommand}}}
		j.Steps = []StepRecord{{Key: "a", State: StepRunning, Tries: 1}}
		j.Outcome = &Outcome{Status: cronjob.RunUnknown, Hold: HoldInterrupted}
	})
	if got := summaryV2(j, cronjob.RunUnknown, "x").Steps; len(got) != 1 || got[0].Status != "unknown" {
		t.Fatalf("steps %+v, want the held step unknown", got)
	}
}

func TestAStepMessageIsCutToKatasLimitOnACharacter(t *testing.T) {
	got := summaryStepMessage(strings.Repeat("é", 3000) + "\x00")
	if len(got) > 4096 || !utf8.ValidString(got) || strings.ContainsRune(got, 0) {
		t.Fatalf("message of %d bytes, valid=%v", len(got), utf8.ValidString(got))
	}
	if got := summaryStepMessage("a\x00b"); got != "ab" {
		t.Fatalf("message %q, want the NUL gone", got)
	}
}

func TestTheUsageNamesTheOneModelTheRunUsedAndItsCostInMicros(t *testing.T) {
	cost := 0.04125
	prompt := func(model string) PlanStep { return PlanStep{Kind: cronjob.StepPrompt, Profile: Profile{Model: model}} }
	for name, c := range map[string]struct {
		j     *Journal
		model string // empty: no usage
	}{
		"a prompt job": {&Journal{Launched: true, Profile: Profile{Model: "m1"}, Outcome: &Outcome{CostUSD: &cost}}, "m1"},
		"one model across steps": {&Journal{Workflow: &WorkflowPlan{Steps: []PlanStep{prompt("m1"), prompt("m1")}}, Steps: []StepRecord{{Tries: 1}, {Tries: 1}},
			Outcome: &Outcome{CostUSD: &cost}}, "m1"},
		"two models":                           {&Journal{Workflow: &WorkflowPlan{Steps: []PlanStep{prompt("m1"), prompt("m2")}}, Steps: []StepRecord{{Tries: 1}, {Tries: 1}}}, ""},
		"a step that never ran is not counted": {&Journal{Workflow: &WorkflowPlan{Steps: []PlanStep{prompt("m1"), prompt("m2")}}, Steps: []StepRecord{{Tries: 1}, {}}}, "m1"},
		"a prompt job held before launch":      {&Journal{Profile: Profile{Model: "m1"}}, ""},
		"a woken agent":                        {&Journal{Launched: true, PersistentAgent: "a", Profile: Profile{Model: "m1"}}, ""},
		"no model":                             {&Journal{}, ""},
		"model of 129 bytes":                   {&Journal{Profile: Profile{Model: strings.Repeat("m", 129)}}, ""},
		"model with a control character":       {&Journal{Profile: Profile{Model: "m\n1"}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			u := summaryV2(c.j, cronjob.RunSucceeded, "").Usage
			if c.model == "" {
				if u != nil {
					t.Fatalf("usage %+v, want none", u)
				}
				return
			}
			if u == nil || u.Model != c.model {
				t.Fatalf("usage %+v, want model %q", u, c.model)
			}
			if c.j.Outcome != nil && (u.CostMicros == nil || *u.CostMicros != 41250) {
				t.Fatalf("cost %v, want 41250 micros", u.CostMicros)
			}
		})
	}
	if u := summaryV2(&Journal{Profile: Profile{Model: "m1"}}, cronjob.RunRunning, "").Usage; u != nil {
		t.Fatalf("a running observation carries usage %+v", u)
	}
}

func TestAJobSetAsideForAnUnknownStepKindLeadsItsReportWithKatasCode(t *testing.T) {
	step := func(kind cronjob.StepKind) *Workflow {
		return &Workflow{WorkflowDefinition: cronjob.WorkflowDefinition{Version: 1, Steps: []cronjob.WorkflowStep{{Key: "a", Kind: kind, Command: "x"}}}}
	}
	if got := unsupportedCode(step("shell")); got != cronjob.ReasonUnsupportedStep {
		t.Errorf("an unknown kind leads with %q, want unsupported_step", got)
	}
	named := step(cronjob.StepCommand)
	named.Steps[0].Options = map[string]any{"profile": "fast"}
	if got := unsupportedCode(named); got != cronjob.ReasonUnsupported {
		t.Errorf("a profile refusal leads with %q, want unsupported", got)
	}
	if got := unsupportedCode(nil); got != cronjob.ReasonUnsupported {
		t.Errorf("no workflow leads with %q, want unsupported", got)
	}
}

func TestAJournalHoldingTheOldNeedsHumanCodeLoadsAsTheNewOne(t *testing.T) {
	store := NewStore(Dirs{Config: t.TempDir(), State: t.TempDir()}, Hooks{})
	j := journalAt(PhaseFinished, "", func(j *Journal) {
		j.Version = 1
		j.Outcome = &Outcome{Status: cronjob.RunUnknown, Hold: "needs_human"}
		j.Resume = &ResumeRecord{Hold: "needs_human"}
	})
	if err := store.Create(j, "test"); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load(j.RunUID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Outcome.Hold != HoldNeedsHuman || got.Resume.Hold != HoldNeedsHuman {
		t.Fatalf("holds %q and %q, want %q", got.Outcome.Hold, got.Resume.Hold, HoldNeedsHuman)
	}
}

// fitCase is a message and steps of the given sizes as a structured summary, before and after fitSummary.
func fitCase(t *testing.T, message string, steps, stepBytes int) (before, after g.Summary) {
	t.Helper()
	plan := &WorkflowPlan{}
	var records []StepRecord
	for i := range steps {
		key := "s" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		plan.Steps = append(plan.Steps, PlanStep{Key: key, Kind: cronjob.StepCommand})
		records = append(records, StepRecord{Key: key, State: StepFailed, Tries: 3, Summary: strings.Repeat("x", stepBytes), Exit: &ExitRecord{Code: 1}})
	}
	v := summaryV2(&Journal{Workflow: plan, Steps: records, Manual: true}, cronjob.RunFailed, message)
	v.Reason = "timeout"
	build := func() g.Summary {
		body := g.Summary{Version: 1, Message: &message}
		summaryWire(v, &body)
		return body
	}
	raw := g.Summary{Version: 1, Message: &message}
	summaryMembers(v, &raw)
	return raw, build()
}

func TestTheSummaryBudgetTrimsStepMessagesBeforeAnythingElse(t *testing.T) {
	message := strings.Repeat("m", 40*1024)
	before, after := fitCase(t, message, 8, 4000)
	if encodedSummarySize(&before) <= maxEncodedSummary {
		t.Fatalf("setup: %d bytes does not exceed the limit", encodedSummarySize(&before))
	}
	for _, s := range after.Steps {
		if s.Message == nil || len(*s.Message) == 0 || len(*s.Message) > 1024 {
			t.Fatalf("a kept step message is %v, want 1 to 1024 bytes", s.Message)
		}
	}
	if *after.Message != message || len(after.Steps) != 8 || after.Trigger == nil || after.Reason == nil || encodedSummarySize(&after) > maxEncodedSummary {
		t.Fatalf("after: message intact %v, %d steps, size %d", *after.Message == message, len(after.Steps), encodedSummarySize(&after))
	}
}

func TestTheSummaryBudgetMeasuresWhatThisClientEncodesWithItsEscapes(t *testing.T) {
	plan := &WorkflowPlan{}
	var records []StepRecord
	for i := range 16 {
		key := "s" + string(rune('a'+i))
		plan.Steps = append(plan.Steps, PlanStep{Key: key, Kind: cronjob.StepCommand})
		records = append(records, StepRecord{Key: key, State: StepFailed, Tries: 1, Summary: strings.Repeat("<a>&", 500)})
	}
	message := strings.Repeat("m", 8*1024)
	v := summaryV2(&Journal{Workflow: plan, Steps: records}, cronjob.RunFailed, message)
	body := g.Summary{Version: 1, Message: &message}
	summaryMembers(v, &body)
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(body)
	if buf.Len() > maxEncodedSummary || encodedSummarySize(&body) <= maxEncodedSummary { // setup: only the escapes push it over
		t.Fatalf("setup: unescaped %d, escaped %d; want unescaped within %d and escaped over", buf.Len(), encodedSummarySize(&body), maxEncodedSummary)
	}
	fitSummary(&body)
	if raw, _ := json.Marshal(body); len(raw) > 63*1024 || *body.Message != message {
		t.Fatalf("escaped summary of %d bytes, want at most 63 KiB with the message intact", len(raw))
	}
}

func TestTheSummaryBudgetDropsTheStepsWhenTheirKeysAloneDoNotFit(t *testing.T) {
	message := strings.Repeat("m", 64*1024-1024-300)
	before, after := fitCase(t, message, 40, 100)
	withoutMessages := before
	withoutMessages.Steps = append([]g.SummaryStep(nil), before.Steps...)
	for i := range withoutMessages.Steps {
		withoutMessages.Steps[i].Message = nil
	}
	if encodedSummarySize(&withoutMessages) <= maxEncodedSummary {
		t.Fatalf("setup: %d bytes without step messages still fits", encodedSummarySize(&withoutMessages))
	}
	if *after.Message != message || len(after.Steps) != 0 || after.Trigger == nil || after.Reason == nil {
		t.Fatalf("after: message intact %v, %d steps, trigger %v, reason %v", *after.Message == message, len(after.Steps), after.Trigger, after.Reason)
	}
}

func TestTheSummaryBudgetSendsAPlainSummaryWhenEvenTheMessageAloneIsTooNearTheLimit(t *testing.T) {
	message := strings.Repeat("m", 64*1024-1024-20)
	before, after := fitCase(t, message, 0, 0)
	noSteps := before
	if encodedSummarySize(&noSteps) <= maxEncodedSummary {
		t.Fatalf("setup: %d bytes fits", encodedSummarySize(&noSteps))
	}
	if *after.Message != message || len(after.Steps) != 0 || after.Trigger != nil || after.Reason != nil || after.Usage != nil {
		t.Fatalf("after: %+v, want the message alone", after)
	}
}

func TestAStepsTimeoutSummaryCarriesNoReasonLineOfItsOwn(t *testing.T) {
	j := &Journal{TimeoutSeconds: 60, Exit: &ExitRecord{TimedOut: true}}
	if o := classifyCommand(j, ""); strings.HasPrefix(o.Summary, "reason:") {
		t.Fatalf("step summary %q leads with a reason; the run's own summary does", o.Summary)
	}
	j.Workflow = &WorkflowPlan{}
	j.Result = &AgentResult{}
	if o := classify(j); strings.HasPrefix(o.Summary, "reason:") {
		t.Fatalf("prompt step summary %q leads with a reason", o.Summary)
	}
}

func TestAnIssueCommentReadsAReasonLineAsItsWordsThenItsDetail(t *testing.T) {
	if got := reasonText(cronjob.RunFailed, cronjob.ReasonMessage(cronjob.ReasonTimeout, "timed out after 1m0s")); got != "Timed out: timed out after 1m0s" {
		t.Fatalf("comment text %q", got)
	}
	if got := reasonText(cronjob.RunFailed, cronjob.ReasonMessage(cronjob.ReasonAgentNotStarted, "no sign of work")); got != "Agent did not start: no sign of work" {
		t.Fatalf("comment text %q", got)
	}
	if got := reasonText(cronjob.RunFailed, "the agent exited with status 3"); got != "the agent exited with status 3" {
		t.Fatalf("comment text %q", got)
	}
}

func TestASummaryMessageIsCutToTheSizeTheClientEncodes(t *testing.T) {
	for name, unit := range map[string]string{"angle brackets": "<>&", "quotes": `"\`, "newlines": "\n", "control bytes": "\x01", "line separators": "\u2028", "plain": "é", "invalid bytes": "\xff"} {
		t.Run(name, func(t *testing.T) {
			text := strings.Repeat(unit, 100<<10)
			got := truncateSummary(text)
			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if len(raw) > maxSummaryBytes+2 {
				t.Fatalf("the %d-byte message encodes to %d bytes, over %d", len(got), len(raw)-2, maxSummaryBytes)
			}
			if !utf8.ValidString(got) && utf8.ValidString(text) {
				t.Fatal("the cut ended inside a character")
			}
			if !strings.HasPrefix(text, got) {
				t.Fatal("the cut is not a prefix of the message")
			}
			if len(raw)-2 < maxSummaryBytes-12 {
				t.Fatalf("the message was cut to %d encoded bytes, well under the %d allowed", len(raw)-2, maxSummaryBytes)
			}
		})
	}
	if got := truncateSummary("short <b>"); got != "short <b>" {
		t.Fatalf("a short message came back as %q", got)
	}
}

func TestAShortenedObservationKeepsItsReasonLineAndDropsTheStructuredMembers(t *testing.T) {
	message := "reason: timeout\n\ntimed out after 1h0m0s\n\n" + strings.Repeat("<>&", 50000)
	got := shortened(Observation{Message: message, V2: &SummaryV2{Reason: "timeout"}, Sessions: []cronjob.RunSession{{}}, SessionsIncomplete: true})
	if !strings.HasPrefix(got.Message, "reason: timeout\n\ntimed out after 1h0m0s\n\n<>&") || len(got.Message) > shortSummaryBytes {
		t.Fatalf("the shortened message is %d bytes: %.80q", len(got.Message), got.Message)
	}
	if got.V2 != nil || got.Sessions != nil || got.SessionsIncomplete {
		t.Fatalf("the structured members were kept: %+v", got)
	}
}
