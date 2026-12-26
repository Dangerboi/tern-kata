package worker

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

func TestARunsCapIsTheLowestOfItsJobsAndProfilesAndNeedsProfilesThatCanEnforceIt(t *testing.T) {
	cfg := Config{Profiles: map[string]Profile{
		"default": {}, "three": {MaxCost: 3}, "two": {MaxCost: 2},
		"hc": {Kind: ProfileKindHC}, "other": {Command: "agent"},
		"flag": {Args: []string{"--max-cost", "1"}}, "flag=": {Args: []string{"--max-cost=9", "--max-cost=4"}},
		"unreadable": {Args: []string{"--max-cost", "lots"}}, "other flag": {Command: "agent", Args: []string{"--max-cost", "1"}},
	}}
	cases := []struct {
		name     string
		job      any
		wake     string
		profiles []string
		want     float64
		why      string
	}{
		{"no cap", nil, "", []string{"default"}, 0, ""},
		{"the job's", 5.0, "", []string{"default"}, 5, ""},
		{"the profile's under the job's", 5.0, "", []string{"three"}, 3, ""},
		{"the job's under the profile's", 1.0, "", []string{"three"}, 1, ""},
		{"the lowest of a workflow's prompt steps", nil, "", []string{"three", "two"}, 2, ""},
		{"a workflow with no prompt step", 5.0, "", nil, 5, ""},
		{"zero", 0.0, "", []string{"default"}, 0, "options.max_cost"},
		{"not a number", "5", "", []string{"default"}, 0, "options.max_cost"},
		{"a wake", 5.0, "reviewer", []string{"default"}, 0, "woken agent"},
		{"an hc profile", 5.0, "", []string{"hc"}, 0, `profile "hc"`},
		{"a program that is not omp", 5.0, "", []string{"other"}, 0, `profile "other"`},
		{"one step of several that cannot", nil, "", []string{"two", "other"}, 0, `profile "other"`},
		{"no cap on a run that could not enforce one", nil, "reviewer", []string{"hc"}, 0, ""},
		{"the flag in args under the job's", 100.0, "", []string{"flag"}, 1, ""},
		{"the last flag=value under the job's", 100.0, "", []string{"flag="}, 4, ""},
		{"the job's under the flag in args", 0.5, "", []string{"flag"}, 0.5, ""},
		{"the flag in args alone", nil, "", []string{"flag"}, 0, ""},
		{"args alone beside a profile that cannot cap", nil, "", []string{"flag", "hc"}, 0, ""},
		{"args alone are no cap on the other steps", nil, "", []string{"three", "flag"}, 3, ""},
		{"an unreadable flag beside a job cap", 5.0, "", []string{"unreadable"}, 0, `profile "unreadable"`},
		{"an unreadable flag alone is omp's to refuse", nil, "", []string{"unreadable"}, 0, ""},
		{"another program's flag is no cap", nil, "", []string{"other flag"}, 0, ""},
		{"a wake under a capped profile", nil, "reviewer", []string{"three"}, 0, ""},
		{"a wake under a profile with the flag", nil, "reviewer", []string{"flag"}, 0, ""},
	}
	for _, c := range cases {
		job := cronjob.Job{Definition: cronjob.Definition{Options: map[string]any{"max_cost": c.job}}}
		got, why := runCap(cfg, job, c.wake, c.profiles)
		if got != c.want || (c.why == "") != (why == "") || !strings.Contains(why, c.why) {
			t.Errorf("%s: cap %v, %q; want %v, %q", c.name, got, why, c.want, c.why)
		}
	}
}

func TestAProfilesMaxCostIsRefusedWhereItCannotBeEnforced(t *testing.T) {
	const base = "executor = \"laptop\"\n[profiles.default]\n"
	for name, c := range map[string]struct{ body, want string }{
		"zero":               {"max_cost = 0\n", "above 0"},
		"negative":           {"max_cost = -1\n", "above 0"},
		"a non-omp command":  {"command = \"agent\"\nmax_cost = 1\n", "--max-cost"},
		"beside the flag":    {"args = [\"--max-cost\", \"2\"]\nmax_cost = 1\n", "cannot be combined"},
		"beside flag=value":  {"args = [\"--max-cost=2\"]\nmax_cost = 1\n", "cannot be combined"},
		"the flag by itself": {"args = [\"--max-cost\", \"2\"]\n", ""},
		"a whole number":     {"max_cost = 3\n", ""},
	} {
		_, err := load(t, base+c.body)
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want %q", name, err, c.want)
		}
	}
}

func TestAnUnusableCapSetsAPromptJobAndAWorkflowJobAside(t *testing.T) {
	cfg := Config{Profiles: map[string]Profile{"default": {}}}
	wf := &Workflow{Name: "flow"}
	wf.Version = 1
	wf.Steps = []cronjob.WorkflowStep{{Key: "review", Kind: cronjob.StepPrompt, Prompt: "Review."}}
	for name, action := range map[string]cronjob.Action{
		"a prompt job":   {Kind: cronjob.ActionExecute, Prompt: "Do it."},
		"a workflow job": {Kind: cronjob.ActionExecute, WorkflowUID: "flow"},
	} {
		job := cronjob.Job{Definition: cronjob.Definition{
			Enabled: true, Trigger: cronjob.Trigger{Kind: cronjob.TriggerManual}, Action: action,
			Issue: &cronjob.IssuePolicy{Kind: cronjob.IssuePerRun, Title: "t"}, Overlap: "allow", Catchup: "skip",
			Options: map[string]any{"max_cost": "lots"},
		}}
		if why, _, _ := jobProblem(cfg, ProjectConfig{Name: "demo"}, job, wf, nil, nil); !strings.Contains(why, "options.max_cost") {
			t.Errorf("%s: set aside for %q, want options.max_cost", name, why)
		}
	}
}

func TestTheWorkersCapFollowsTheProfilesArguments(t *testing.T) {
	args := agentArgs(Profile{Args: []string{"--max-cost", "9"}}, "/run", "/p", "", "", 0.25)
	if i := slices.Index(args, "0.25"); i < 1 || args[i-1] != "--max-cost" || i < slices.Index(args, "9") {
		t.Fatalf("args %v", args)
	}
	// Another step's max_cost must not loosen the limit this profile's args set for its own attempts.
	args = agentArgs(Profile{Args: []string{"--max-cost=1"}}, "/run", "/p", "", "", 3)
	if i := slices.Index(args, "--max-cost"); i < 0 || args[i+1] != "1" {
		t.Fatalf("args %v, want the args value of 1 kept", args)
	}
	if args := agentArgs(Profile{}, "/run", "/p", "", "", 0); slices.Contains(args, "--max-cost") {
		t.Fatalf("an uncapped run got a cap: %v", args)
	}
}

func TestAnExitOfTheCostGateIsReportedAsTheCap(t *testing.T) {
	const refusal = `{"type":"notice","level":"error","source":"cost-gate","message":"Cost cap reached: spent $1."}`
	const warning = `{"type":"notice","level":"warning","source":"cost-gate","message":"Cost warning."}`
	cases := []struct {
		name   string
		code   int
		lines  []string
		capped bool
	}{
		{"refused and exit 3", 3, []string{warning, refusal}, true},
		{"only a warning", 3, []string{warning}, false},
		{"exit 3 with no notice", 3, nil, false},
		{"a refusal after the final answer", 0, []string{refusal}, false},
	}
	for _, c := range cases {
		r := parse(c.lines...)
		r.Terminal, r.StopReason, r.ErrorText, r.ErrorStatus = true, "error", "request refused", 429
		j := &Journal{Result: &r, Exit: &ExitRecord{Code: c.code}}
		got := classify(j).Summary
		if strings.HasPrefix(got, "stopped at its cost cap: Cost cap reached") != c.capped {
			t.Errorf("%s: summary %q", c.name, got)
		}
		if hold, _ := providerHold(j); (hold == "") != c.capped && c.code != 0 {
			t.Errorf("%s: provider hold %q", c.name, hold)
		}
	}
}

func TestACancelRecoveredWithNoSavedExitKeepsTheCostInTheSessionFiles(t *testing.T) {
	w, j := newSessionTestWorker(t, Hooks{})
	writeTranscript(t, filepath.Join(sessionFolder(w.store.RunDir(j.RunUID)), "t_root.jsonl"), sessionHeader, turnLine(2))
	j, err := w.store.Update(j.RunUID, "started", func(j *Journal) error {
		j.Phase, j.Launch, j.Cancel = PhaseStarted, &LaunchRecord{}, &CancelRecord{By: "ann", At: time.Now()}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.concludeCancel(j); err != nil {
		t.Fatal(err)
	}
	saved, err := w.store.Load(j.RunUID)
	if err != nil || saved.Outcome == nil || saved.Outcome.CostUSD == nil || *saved.Outcome.CostUSD != 2 {
		t.Fatalf("outcome %+v, %v, want a cost of 2", saved.Outcome, err)
	}
}
