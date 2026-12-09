package cronjob_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

func TestReadRunStatus(t *testing.T) {
	cases := []struct {
		text string
		want cronjob.RunStatus
	}{
		{"running", cronjob.RunRunning},
		{"succeeded", cronjob.RunSucceeded},
		{"failed", cronjob.RunFailed},
		{"cancelled", cronjob.RunCancelled},
		{"skipped", cronjob.RunSkipped},
		{"unknown", cronjob.RunUnknown},
		{"paused", cronjob.RunUnknown},
		{"Succeeded", cronjob.RunUnknown},
		{"", cronjob.RunUnknown},
	}
	for _, tc := range cases {
		if got := cronjob.ReadRunStatus(tc.text); got != tc.want {
			t.Errorf("ReadRunStatus(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestOnlyASucceededRunWhoseStepSkipExitedShowsAsSkipped(t *testing.T) {
	cases := []struct {
		status  cronjob.RunStatus
		summary string
		want    cronjob.RunStatus
	}{
		{cronjob.RunSucceeded, "reason: gate_closed\nWorkflow \"w\" skipped", cronjob.RunSkipped},
		{cronjob.RunSucceeded, "Workflow \"w\" succeeded", cronjob.RunSucceeded},
		{cronjob.RunFailed, "reason: gate_closed\nWorkflow \"w\" failed", cronjob.RunFailed},
		{cronjob.RunUnknown, "reason: interrupted\nthe worker stopped", cronjob.RunUnknown},
	}
	for _, tc := range cases {
		if got := (cronjob.Run{Status: tc.status, Summary: tc.summary}).Shown(); got != tc.want {
			t.Errorf("a %s Run with summary %q shows as %q, want %q", tc.status, tc.summary, got, tc.want)
		}
	}
}

func TestAStructuredReasonWinsOverASummaryThatLeadsWithAnother(t *testing.T) {
	for _, tc := range []struct {
		name         string
		run          cronjob.Run
		code, detail string
	}{
		{"summary only", cronjob.Run{Summary: "reason: timeout\nslow"}, "timeout", "slow"},
		{"same code", cronjob.Run{Summary: "reason: timeout\nslow", SummaryReason: "timeout"}, "timeout", "slow"},
		{"other code", cronjob.Run{Summary: "reason: failed\nboom", SummaryReason: "timeout"}, "timeout", "reason: failed\nboom"},
		{"plain summary", cronjob.Run{Summary: "boom", SummaryReason: "timeout"}, "timeout", "boom"},
		{"neither", cronjob.Run{Summary: "boom"}, "", "boom"},
	} {
		if code, detail := tc.run.Reason(); code != tc.code || detail != tc.detail {
			t.Errorf("%s: (%q, %q), want (%q, %q)", tc.name, code, detail, tc.code, tc.detail)
		}
	}
	gate := cronjob.Run{Status: cronjob.RunSucceeded, Summary: "all good", SummaryReason: cronjob.ReasonGateClosed}
	if gate.Shown() != cronjob.RunSkipped {
		t.Errorf("a succeeded run with the structured reason gate_closed shows %q, want skipped", gate.Shown())
	}
}
