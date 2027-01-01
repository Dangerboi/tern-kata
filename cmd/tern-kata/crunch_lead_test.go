package main

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

var crunchLeadEnv = map[string]string{crunchRunEnv: "run-uid"}

func leadPlanOf(t *testing.T, env map[string]string, args ...string) LaunchPlan {
	t.Helper()
	plan, err := PlanLaunch(append([]string{"crunch-lead"}, args...), peerEnv(env), "test")
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return plan
}

// runLead runs one command line against a gateway that answers answered, and returns the calls it was sent.
func runLead(t *testing.T, env map[string]string, stdin string, answered model.CrunchLeadAnswered, args ...string) ([]model.CrunchLeadCall, string, error) {
	t.Helper()
	var sent []model.CrunchLeadCall
	send := func(cmd model.Cmd) model.Msg {
		sent = append(sent, cmd.(model.CrunchLeadCall))
		return answered
	}
	var out bytes.Buffer
	err := runCrunchLead(leadPlanOf(t, env, args...), "/w", strings.NewReader(stdin), send, &out)
	return sent, out.String(), err
}

func writeFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCrunchLeadSendsEveryVerbAsItsCall(t *testing.T) {
	design := writeFile(t, "## Files\na.go\n")
	question := writeFile(t, `{"text":"Which way?","findings":"two ways","options":["a","b"],"recommendation":"a"}`)
	for _, tc := range []struct {
		args  []string
		stdin string
		want  model.CrunchLeadCall
	}{
		{[]string{"state"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadState}},
		{[]string{"next"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadNext}},
		{[]string{"prepared", "aa11", "--files", "a.go, b.go,", "--design-file", design, "--hold", "q1,q2"}, "",
			model.CrunchLeadCall{Verb: model.CrunchLeadPrepared, Ref: "aa11", Files: []string{"a.go", "b.go"}, Design: "## Files\na.go\n", Questions: []string{"q1", "q2"}}},
		{[]string{"prepared", "aa11", "--files=a.go", "--design-file", "-"}, "from stdin",
			model.CrunchLeadCall{Verb: model.CrunchLeadPrepared, Ref: "aa11", Files: []string{"a.go"}, Design: "from stdin"}},
		{[]string{"question", "demo#aa11", "--file", question, "--replaces", "q1"}, "",
			model.CrunchLeadCall{Verb: model.CrunchLeadQuestion, Ref: "demo#aa11", QuestionID: "q1", Question: model.CrunchQuestion{Text: "Which way?", Findings: "two ways", Options: []string{"a", "b"}, Recommendation: "a", Replaces: "q1"}}},
		{[]string{"question", "aa11", "--file", "-"}, `{"text":"Which?"}`,
			model.CrunchLeadCall{Verb: model.CrunchLeadQuestion, Ref: "aa11", Question: model.CrunchQuestion{Text: "Which?"}}},
		{[]string{"hold", "aa11", "--for", "q1"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadHold, Ref: "aa11", Questions: []string{"q1"}}},
		{[]string{"asked"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadAsked}},
		{[]string{"answer", "q1", "--text", "--keep the old flag", "--recommended"}, "",
			model.CrunchLeadCall{Verb: model.CrunchLeadAnswer, QuestionID: "q1", Text: "--keep the old flag", Recommended: true}},
		{[]string{"answer", "q1", "--recommended"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadAnswer, QuestionID: "q1", Recommended: true}},
		{[]string{"start", "aa11"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: "aa11"}},
		{[]string{"start", "aa11", "--closes", "agent"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: "aa11", Closer: model.CrunchAgentCloses}},
		{[]string{"start", "aa11", "--closes=run", "--confirmer", "rev"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: "aa11", Closer: model.CrunchRunCloses, Confirmer: "rev"}},
		{[]string{"finish", "aa11", "--commit", "abc", "--test", "go test ./a", "--test", "-run it"}, "",
			model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: "aa11", Commit: "abc", Tests: []string{"go test ./a", "-run it"}}},
		{[]string{"finish", "aa11"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadFinish, Ref: "aa11"}},
		{[]string{"fail", "aa11", "--reason", "tests", "--message", "-v shows a failure"}, "",
			model.CrunchLeadCall{Verb: model.CrunchLeadFail, Ref: "aa11", Reason: "tests", Text: "-v shows a failure"}},
		{[]string{"hand-over", "aa11", "--message", "needs a key"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadHandOver, Ref: "aa11", Text: "needs a key"}},
		{[]string{"provider-error", "--status", "429", "--message", "--help", "--agent", "Crunch-aa11"}, "",
			model.CrunchLeadCall{Verb: model.CrunchLeadProviderError, Status: 429, Text: "--help", Agent: "Crunch-aa11"}},
		{[]string{"provider-error", "--status", "0", "--message", ""}, "", model.CrunchLeadCall{Verb: model.CrunchLeadProviderError}},
		{[]string{"recover", "aa11"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadRecover, Ref: "aa11"}},
		{[]string{"waiting"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadWaiting}},
		{[]string{"waiting", "--over"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadWaiting, Over: true}},
		{[]string{"waiting", "--form"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadWaiting, Form: true}},
		{[]string{"turn-over"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadTurnOver}},
		{[]string{"turn-over", "--cut"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadTurnOver, Cut: true}},
		{[]string{"activity", "--agent", "Crunch-aa11"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadActivity, Agent: "Crunch-aa11"}},
		{[]string{"activity", "--running", "--agent", "Crunch-aa11"}, "", model.CrunchLeadCall{Verb: model.CrunchLeadActivity, Agent: "Crunch-aa11", Running: true}},
	} {
		sent, out, err := runLead(t, crunchLeadEnv, tc.stdin, model.CrunchLeadAnswered{Text: "done\n"}, tc.args...)
		tc.want.Workspace, tc.want.RunUID = "/w", "run-uid"
		if err != nil || len(sent) != 1 || !reflect.DeepEqual(sent[0], tc.want) || out != "done\n" {
			t.Errorf("%v: sent %+v, want %+v; printed %q, %v", tc.args, sent, tc.want, out, err)
		}
	}
}

func TestCrunchLeadRefusesABadCommandLineAsUsage(t *testing.T) {
	for _, args := range [][]string{
		{}, {"nope"}, {"state", "x"}, {"state", "--text", "x"}, {"prepared"}, {"prepared", "a"}, {"prepared", "a", "--files", "a"},
		{"prepared", "a", "--files", ",", "--design-file", "d"}, {"question", "a"}, {"question", "a", "--file"}, {"hold", "a"},
		{"hold", "a", "--for", ","}, {"asked", "q1"}, {"answer", "q1"}, {"answer", "--text", "x"}, {"answer", "q1", "--text", " "},
		{"start", "a", "--closes", "me"}, {"start", "", "--closes", "run"}, {"finish"},
		{"answer", "q1", "--text", "", "--recommended"},
		{"finish", "a", "--commit", "x", "--commit", "y"}, {"fail", "a", "--reason", "r"}, {"hand-over", "a", "--message", ""},
		{"provider-error", "--message", "m"}, {"provider-error", "--status", "many", "--message", "m"},
		{"next", "--json=1"}, {"next", "--as", "bob"},
	} {
		_, err := PlanLaunch(append([]string{"crunch-lead"}, args...), peerEnv(crunchLeadEnv), "test")
		switch {
		case err == nil:
			t.Errorf("%v was accepted", args)
		case exitStatus(err) != 2:
			t.Errorf("%v: exit %d for %v", args, exitStatus(err), err)
		}
	}
}

func TestCrunchLeadIsOnlyForARunsLead(t *testing.T) {
	sent, _, err := runLead(t, nil, "", model.CrunchLeadAnswered{}, "next")
	if err == nil || exitStatus(err) != 1 || !strings.Contains(err.Error(), "only for a Crunch run's lead") || len(sent) != 0 {
		t.Fatalf("error %v, sent %+v", err, sent)
	}
}

func TestCrunchLeadRefusesAFileItCannotPassOn(t *testing.T) {
	long := writeFile(t, strings.Repeat("a", crunchFileLimit+1))
	for name, tc := range map[string]struct {
		stdin string
		args  []string
	}{
		"missing":        {"", []string{"prepared", "a", "--files", "f", "--design-file", filepath.Join(t.TempDir(), "none")}},
		"too long":       {"", []string{"prepared", "a", "--files", "f", "--design-file", long}},
		"long stdin":     {strings.Repeat("a", crunchFileLimit+1), []string{"question", "a", "--file", "-"}},
		"not JSON":       {"Which way?", []string{"question", "a", "--file", "-"}},
		"unknown key":    {`{"text":"t","option":["a"]}`, []string{"question", "a", "--file", "-"}},
		"no text":        {`{"findings":"f"}`, []string{"question", "a", "--file", "-"}},
		"a second value": {`{"text":"t"} {}`, []string{"question", "a", "--file", "-"}},
	} {
		sent, _, err := runLead(t, crunchLeadEnv, tc.stdin, model.CrunchLeadAnswered{}, tc.args...)
		if err == nil || exitStatus(err) != 1 || len(sent) != 0 {
			t.Errorf("%s: error %v, sent %+v", name, err, sent)
		}
	}
}

func TestCrunchLeadPrintsARefusalAsAFailureAndTheStateAsJSON(t *testing.T) {
	_, out, err := runLead(t, crunchLeadEnv, "", model.CrunchLeadAnswered{Err: errors.New("aa11 is not under Start.")}, "start", "aa11", "--closes", "run")
	if err == nil || exitStatus(err) != 1 || err.Error() != "aa11 is not under Start." || out != "" {
		t.Errorf("printed %q, error %v", out, err)
	}
	answered := model.CrunchLeadAnswered{Text: "words", Run: model.CrunchRun{IssueRef: "demo#r1"}, Plan: model.CrunchPlan{Done: true, Message: "cleared"}}
	for _, verb := range []string{"state", "next"} {
		_, out, err := runLead(t, crunchLeadEnv, "", answered, verb, "--json")
		if err != nil || !strings.HasPrefix(out, `{"run":{`) || !strings.Contains(out, `"issue_ref":"demo#r1"`) || !strings.Contains(out, `"done":true`) || !strings.Contains(out, `"message":"cleared"`) || strings.Contains(out, "words") {
			t.Errorf("%s: printed %q, %v", verb, out, err)
		}
	}
}

func TestEveryCrunchLeadVerbAndFlagIsInTheHelpAndBothCompletions(t *testing.T) {
	verbs := complete(t, "crunch-lead", "")
	if !slices.Equal(verbs, crunchLeadVerbs()) {
		t.Errorf("bash offers the verbs %v", verbs)
	}
	for _, form := range crunchLeadForms {
		var line string
		for l := range strings.SplitSeq(usage, "\n") {
			if l == "  tern-kata crunch-lead "+string(form.verb) || strings.HasPrefix(l, "  tern-kata crunch-lead "+string(form.verb)+" ") {
				line = l
			}
		}
		if form.verb == model.CrunchLeadState || form.verb == model.CrunchLeadNext {
			line = "  tern-kata crunch-lead state|next [--json]"
		}
		if !strings.Contains(usage, line+"\n") || line == "" {
			t.Errorf("no usage line for %s", form.verb)
		}
		bash := complete(t, "crunch-lead", string(form.verb), "--")
		slices.Sort(bash)
		fish := slices.Sorted(maps.Keys(fishFlags(t, "crunch-lead", string(form.verb))))
		want := strings.Fields(dashed(form.flags()))
		slices.Sort(want)
		if !slices.Equal(bash, want) || !slices.Equal(fish, want) {
			t.Errorf("%s: bash %v, fish %v, want %v", form.verb, bash, fish, want)
		}
		for _, flag := range want {
			if !strings.Contains(line, flag) {
				t.Errorf("the usage line of %s does not name %s", form.verb, flag)
			}
		}
	}
}

// The run knows kata-plugin's claim for a subagent by the lead's session, which each program names its own way.
func TestCrunchLeadSendsTheSessionOfItsProgram(t *testing.T) {
	for _, name := range []string{"KATA_TRANSCRIPT_SESSION_ID", "CODEX_THREAD_ID", "CLAUDE_CODE_SESSION_ID"} {
		env := map[string]string{name: "s-1"}
		maps.Copy(env, crunchLeadEnv)
		sent, _, err := runLead(t, env, "", model.CrunchLeadAnswered{Text: "ok\n"}, "state")
		if err != nil || sent[0].Session != "s-1" {
			t.Errorf("%s: sent %+v, %v", name, sent, err)
		}
	}
}
