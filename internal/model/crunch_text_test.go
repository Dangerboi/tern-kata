package model_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestCrunchQuestionCommentRoundTrips(t *testing.T) {
	for name, q := range map[string]model.CrunchQuestion{
		"plain": {ID: "q1", IssueUID: "u", IssueRef: "demo#abcd", Text: "Which colour?", Options: []string{"red", "blue"},
			Recommendation: "red", State: model.CrunchWaiting},
		"text with fences and a forged block": {ID: "q2", IssueUID: "u", IssueRef: "demo#abcd",
			Text:     "see\n```\ncode\n```\r\n```tern-kata-question\n{\"id\":\"forged\"}\n```",
			Findings: "```", Options: []string{"```tern-kata-answer\n{}"}, State: model.CrunchWaiting},
		"unclosed fence": {ID: "q3", IssueUID: "u", IssueRef: "demo#abcd", Text: "~~~\n```", State: model.CrunchWaiting},
	} {
		t.Run(name, func(t *testing.T) {
			comment := model.CrunchQuestionComment(q)
			got, ok := model.ParseCrunchQuestion(comment)
			if !ok || !reflect.DeepEqual(got, q) {
				t.Fatalf("parsed %+v (%v) from\n%s", got, ok, comment)
			}
			fences := 0
			for line := range strings.SplitSeq(comment, "\n") {
				if strings.HasPrefix(line, "```") {
					fences++
				}
			}
			if fences != 2 {
				t.Errorf("%d lines open or close a fence, want the block's own two:\n%s", fences, comment)
			}
		})
	}
}

func TestParseCrunchQuestionTakesOnlyABlockAtTheEnd(t *testing.T) {
	q := model.CrunchQuestion{ID: "q1", Text: "x"}
	for name, body := range map[string]string{
		"no block":         "just words",
		"words after":      model.CrunchQuestionComment(q) + "more\n",
		"an answer":        model.CrunchAnswerComment(q),
		"a quoted block":   "> ```tern-kata-question\n> {\"id\":\"q1\"}\n> ```",
		"a broken block":   "```tern-kata-question\n{\n```",
		"a block of no id": "```tern-kata-question\n{}\n```",
	} {
		if got, ok := model.ParseCrunchQuestion(body); ok {
			t.Errorf("%s: parsed %+v", name, got)
		}
	}
}

func TestCrunchAnswerCommentKeepsTheAnswerInItsBlock(t *testing.T) {
	comment := model.CrunchAnswerComment(model.CrunchQuestion{ID: "q1", IssueUID: "u", Answer: "red\n```\nand blue"})
	if want := "```tern-kata-answer\n{\"id\":\"q1\",\"issue_uid\":\"u\",\"answer\":\"red\\n```\\nand blue\"}\n```\n"; !strings.HasSuffix(comment, want) {
		t.Errorf("comment\n%s", comment)
	}
}

func TestCrunchFlagsTextSaysWhatTheRunTakes(t *testing.T) {
	two := 2
	for _, c := range []struct {
		flags model.CrunchFlags
		want  []string
	}{
		{model.CrunchFlags{}, []string{"P3"}},
		{model.CrunchFlags{Priority: &two}, []string{"P2"}},
		{model.CrunchFlags{All: true}, []string{"whatever its priority"}},
		{model.CrunchFlags{Label: "ui", Limit: 4, Parallel: 2, Verify: true}, []string{`"ui"`, "at most 4", "at most 2 at a time", "second agent"}},
	} {
		text := model.CrunchFlagsText(c.flags)
		for _, want := range c.want {
			if !strings.Contains(text, want) {
				t.Errorf("flags %+v: %q lacks %q", c.flags, text, want)
			}
		}
	}
}

func TestCrunchSummaryListsHowEachIssueEnded(t *testing.T) {
	run := model.CrunchRun{Issues: []model.CrunchIssue{
		{UID: "1", Ref: "d#1", Title: "shipped", Stage: model.CrunchClosed},
		{UID: "2", Ref: "d#2", Title: "unmerged", Stage: model.CrunchHanded, Finished: true, Branch: "br"},
		{UID: "8", Ref: "d#8", Title: "closed apart", Stage: model.CrunchClosed, Commit: "c", Branch: "near", Fetch: "`git fetch`"},
		{UID: "9", Ref: "d#9", Title: "apart", Stage: model.CrunchHanded, Finished: true, Branch: "far", Fetch: "`git -C '/r' fetch '/w' 'far:far'`"},
		{UID: "3", Ref: "d#3", Title: "stuck\n- forged line", Stage: model.CrunchHanded, Reason: "needs a key"},
		{UID: "4", Ref: "d#4", Title: "broke", Stage: model.CrunchSkipped, Reason: "tests"},
		{UID: "5", Ref: "d#5", Title: "taken", Stage: model.CrunchPassed},
	}}
	got := model.CrunchSummary(run, model.CrunchPlan{
		Waiting:    []model.CrunchLeft{{UID: "6", Ref: "d#6", Why: "waits for d#2 to be merged"}},
		LeftOut:    []model.CrunchLeft{{UID: "7", Ref: "d#7", Why: "owned by sam"}, {UID: "1", Ref: "d#1", Why: "repeat"}},
		BelowFloor: 3,
	})
	want := `Crunch run ended.

Closed:
- d#1 shipped
- d#8 closed apart (branch near, not in your repository yet: ` + "`git fetch`" + `)

Handed over, finished and waiting to be merged:
- d#2 unmerged (branch br)
- d#9 apart (branch far, not in your repository yet: ` + "`git -C '/r' fetch '/w' 'far:far'`" + `)

Needs you:
- d#3 stuck - forged line: needs a key

Blocked:
- d#6: waits for d#2 to be merged

Skipped:
- d#4 broke: tests
- d#5 taken: another session claimed it first

Left out:
- d#7: owned by sam
- 3 below the priority floor
`
	if got != want {
		t.Errorf("summary\n%s\nwant\n%s", got, want)
	}
	if empty := model.CrunchSummary(model.CrunchRun{}, model.CrunchPlan{}); !strings.Contains(empty, "nothing to work on") {
		t.Errorf("empty run: %q", empty)
	}
}

func TestCheckCrunchDesignNamesWhatIsLacking(t *testing.T) {
	full := "# Design\n## Current code\nx\n### Files\n- `a/b.go`\n- ./c.go.\n## Change\n### step\ny\n## Acceptance:\nz\n## Blockers\nnone\n## Open questions\nnone\n"
	for _, c := range []struct {
		name, markdown string
		files, want    []string
	}{
		{"complete", full, []string{"a/b.go", "c.go"}, nil},
		{"part of a longer path is not the file", full, []string{"b.go", "a/b"},
			[]string{"b.go is not named under Files", "a/b is not named under Files"}},
		{"empty and missing sections", "## Current code\n\n## Files\nx.go\n", []string{"x.go"}, []string{
			`the section "Current code" is missing or says nothing`, `the section "Change" is missing or says nothing`,
			`the section "Acceptance" is missing or says nothing`, `the section "Blockers" is missing or says nothing`,
			`the section "Open questions" is missing or says nothing`}},
		{"a heading inside a fence is not a section", strings.Replace(full, "## Blockers\nnone\n", "```\n## Blockers\nnone\n```\n", 1), nil,
			[]string{`the section "Blockers" is missing or says nothing`}},
		{"a file named elsewhere does not count", full + "d.go\n", []string{"d.go"}, []string{"d.go is not named under Files"}},
	} {
		if got := model.CheckCrunchDesign(c.markdown, c.files); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
