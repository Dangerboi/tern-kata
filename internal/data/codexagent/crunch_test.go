package codexagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func writeRollout(t *testing.T, name string, at time.Time, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout-"+name+".jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return path
}

const (
	subagentMeta = `{"type":"session_meta","payload":{"id":"s","source":{"subagent":{"thread_spawn":{"agent_path":"/root/crunch_ab12"}}}}}`
	otherMeta    = `{"type":"session_meta","payload":{"id":"o","source":"exec"}}`
	callLine     = `{"type":"response_item","payload":{"type":"custom_tool_call","call_id":"c1"}}`
	refusedLine  = `{"type":"event_msg","payload":{"type":"task_complete","turn_id":"t1","error":{"message":"You have hit your usage limit","codex_error_info":"usage_limit_exceeded"}}}`
)

// A lead reports what its Crunch subagents write, once a minute, keeps reporting a tool call that lasts, and tells of a
// refused turn once; another conversation the process holds is not the run's.
func TestACrunchLeadReportsItsSubagentsSessions(t *testing.T) {
	var calls []string
	run := func(_ context.Context, name string, args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		return "", nil
	}
	start := time.Now()
	c := &Crunch{Bin: "tk"}
	c.look(t.Context(), run, start, "", nil)
	sub := writeRollout(t, "sub", start.Add(time.Second), subagentMeta, callLine)
	other := writeRollout(t, "other", start.Add(time.Second), otherMeta)
	for _, at := range []time.Duration{2 * time.Second, 3 * time.Second, 90 * time.Second} {
		c.look(t.Context(), run, start.Add(at), "", []string{sub, other})
	}
	want := []string{"crunch-lead activity --agent Crunch-ab12", "crunch-lead activity --agent Crunch-ab12 --running"}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls %q, want %q", calls, want)
	}
	calls = nil
	if err := os.WriteFile(sub, []byte(subagentMeta+"\n"+refusedLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(sub, start.Add(3*time.Minute), start.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	c.look(t.Context(), run, start.Add(3*time.Minute), "", []string{sub})
	c.look(t.Context(), run, start.Add(5*time.Minute), "", []string{sub})
	want = []string{"crunch-lead provider-error --status 429 --message You have hit your usage limit --agent Crunch-ab12", "crunch-lead activity --agent Crunch-ab12"}
	if !slices.Equal(calls, want) {
		t.Errorf("calls %q, want %q", calls, want)
	}
}

// A full agent reports its own conversation under the run's name for it and learns who leads now; what an earlier run of the
// session wrote is not reported.
func TestACrunchAgentReportsItsOwnSessionAndLearnsTheLead(t *testing.T) {
	var calls []string
	run := func(_ context.Context, name string, args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		return "me/lead-7\n", nil
	}
	start := time.Now()
	c := &Crunch{Bin: "tk", Worker: "Crunch-cd34"}
	old := writeRollout(t, "main", start.Add(-time.Hour), otherMeta, refusedLine)
	if lead := c.look(t.Context(), run, start, old, nil); lead != "" || len(calls) != 0 {
		t.Fatalf("an earlier run's file: lead %q, calls %q", lead, calls)
	}
	if err := os.Chtimes(old, start.Add(time.Second), start.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	lead := c.look(t.Context(), run, start.Add(2*time.Minute), old, nil)
	if lead != "me/lead-7" || !slices.Contains(calls, "crunch-lead activity --agent Crunch-cd34") {
		t.Errorf("lead %q, calls %q", lead, calls)
	}
}

// The error names are Codex 0.180.0's; a name or status left unread would leave a refused agent to be called stuck.
func TestCodexTurnErrorsKeepTheirStatus(t *testing.T) {
	for info, want := range map[string]int{
		`"usage_limit_exceeded"`: 429, `"rate_limit_exceeded"`: 429, `"project_spend_limit_exceeded"`: 429,
		`"unauthorized"`: 401, `"model_not_found"`: 404, `"server_overloaded"`: 0,
		`{"response_too_many_failed_attempts":{"http_status_code":429}}`:  429,
		`{"response_stream_connection_failed":{"http_status_code":401}}`:  401,
		`{"http_connection_failed":{"http_status_code":403}}`:             403,
		`{"response_too_many_failed_attempts":{"http_status_code":null}}`: 0,
	} {
		rollout := writeRollout(t, "e", time.Now(), `{"type":"event_msg","payload":{"type":"task_complete","turn_id":"t","error":{"message":"m","codex_error_info":`+info+`}}}`)
		turn, err := LastTurn(rollout)
		if err != nil || turn.Status != want {
			t.Errorf("%s: status %d, %v; want %d", info, turn.Status, err, want)
		}
	}
}

// A call that a later turn left behind runs no more, so it must not keep a hung agent from being called stuck.
func TestAnOrphanedCodexCallIsNotRunning(t *testing.T) {
	start := `{"type":"event_msg","payload":{"type":"task_started","turn_id":"t2"}}`
	aborted := `{"type":"event_msg","payload":{"type":"turn_aborted"}}`
	for _, lines := range [][]string{{callLine, start}, {callLine, aborted}} {
		if open := openCalls(writeRollout(t, "c", time.Now(), lines...)); len(open) != 0 {
			t.Errorf("%v left open %v", lines, open)
		}
	}
}

// A lead inside a `wait_agent` takes no message and runs no command; the run has to know, and has to know when it is over.
func TestACodexLeadSaysWhenItWaitsForASubagent(t *testing.T) {
	var calls []string
	run := func(_ context.Context, _ string, args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		return "", nil
	}
	start := time.Now()
	c := &Crunch{Bin: "tk"}
	wait := `{"type":"response_item","payload":{"type":"function_call","name":"wait_agent","call_id":"w"}}`
	done := `{"type":"response_item","payload":{"type":"function_call_output","call_id":"w"}}`
	main := writeRollout(t, "main", start.Add(time.Second), wait)
	c.look(t.Context(), run, start, main, nil)
	if err := os.WriteFile(main, []byte(wait+"\n"+done+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(main, start.Add(2*time.Second), start.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	c.look(t.Context(), run, start.Add(2*time.Second), main, nil)
	if want := []string{"crunch-lead waiting", "crunch-lead waiting --over"}; !slices.Equal(calls, want) {
		t.Errorf("calls %q, want %q", calls, want)
	}
}

// A run that has ended refuses the report for good: it is not made again every second.
func TestACodexErrorReportIsGivenUp(t *testing.T) {
	reports := 0
	run := func(_ context.Context, _ string, args ...string) (string, error) {
		if args[1] == "provider-error" {
			reports++
		}
		return "", errors.New("that Crunch run has ended")
	}
	start := time.Now()
	c := &Crunch{Bin: "tk", Worker: "Crunch-ab12"}
	c.look(t.Context(), run, start, "", nil)
	main := writeRollout(t, "main", start.Add(time.Second), refusedLine)
	for i := range 6 {
		c.look(t.Context(), run, start.Add(time.Duration(i+2)*time.Second), main, nil)
	}
	if reports != reportTries {
		t.Errorf("%d reports, want %d", reports, reportTries)
	}
}

// A resumed session still holds the failure that paused the run; writing to the file again must not report it anew.
func TestAResumedCodexDoesNotReportItsOldError(t *testing.T) {
	var calls []string
	run := func(_ context.Context, _ string, args ...string) (string, error) {
		calls = append(calls, args[1])
		return "", nil
	}
	start := time.Now()
	old := `{"timestamp":"` + start.Add(-time.Hour).UTC().Format(time.RFC3339Nano) + `",` + strings.TrimPrefix(refusedLine, "{")
	c := &Crunch{Bin: "tk", Worker: "Crunch-ab12"}
	c.look(t.Context(), run, start, "", nil)
	c.look(t.Context(), run, start.Add(2*time.Second), writeRollout(t, "main", start.Add(time.Second), old), nil)
	if slices.Contains(calls, "provider-error") {
		t.Errorf("calls %q", calls)
	}
}

// An exploring subagent's usage limit pauses the run like any other, though its activity says nothing of an Issue.
func TestACodexLeadReportsTheErrorOfAnExploringSubagent(t *testing.T) {
	var calls []string
	run := func(_ context.Context, _ string, args ...string) (string, error) {
		calls = append(calls, strings.Join(args[1:], " "))
		return "", nil
	}
	start := time.Now()
	c := &Crunch{Bin: "tk"}
	c.look(t.Context(), run, start, "", nil)
	explore := strings.ReplaceAll(subagentMeta, "crunch_ab12", "explore_auth")
	c.look(t.Context(), run, start.Add(2*time.Second), "", []string{writeRollout(t, "x", start.Add(time.Second), explore, refusedLine)})
	if want := []string{"provider-error --status 429 --message You have hit your usage limit --agent explore_auth"}; !slices.Equal(calls, want) {
		t.Errorf("calls %q, want %q", calls, want)
	}
}
