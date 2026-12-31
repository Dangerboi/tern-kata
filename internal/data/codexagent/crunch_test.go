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
// The run drops a wait it hears nothing of, so it is said again each minute, a report that failed included.
func TestACodexLeadSaysWhenItWaitsForASubagent(t *testing.T) {
	var calls []string
	run := func(_ context.Context, _ string, args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		if len(calls) == 1 {
			return "", errors.New("the record is locked")
		}
		return "", nil
	}
	start := time.Now()
	c := &Crunch{Bin: "tk"}
	wait := `{"type":"response_item","payload":{"type":"function_call","name":"wait_agent","call_id":"w"}}`
	done := `{"type":"response_item","payload":{"type":"function_call_output","call_id":"w"}}`
	main := writeRollout(t, "main", start.Add(time.Second), wait)
	for _, at := range []time.Duration{0, time.Second, time.Minute, time.Minute + time.Second} {
		c.look(t.Context(), run, start.Add(at), main, nil)
	}
	if err := os.WriteFile(main, []byte(wait+"\n"+done+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(main, start.Add(2*time.Minute), start.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	c.look(t.Context(), run, start.Add(2*time.Minute), main, nil)
	c.look(t.Context(), run, start.Add(4*time.Minute), main, nil)
	got := slices.DeleteFunc(calls, func(call string) bool { return !strings.HasPrefix(call, "crunch-lead waiting") })
	if want := []string{"crunch-lead waiting", "crunch-lead waiting", "crunch-lead waiting --over"}; !slices.Equal(got, want) {
		t.Errorf("calls %q, want %q", got, want)
	}
}

// A wait for the person is told apart from one for a subagent, and a call whose turn or Codex is gone is no wait.
func TestACodexLeadSaysWhatItWaitsFor(t *testing.T) {
	form := `{"type":"response_item","payload":{"type":"function_call","name":"request_user_input","call_id":"q"}}`
	wait := `{"type":"response_item","payload":{"type":"function_call","name":"wait_agent","call_id":"w"}}`
	aborted := `{"type":"event_msg","payload":{"type":"turn_aborted","turn_id":"t"}}`
	start := time.Now()
	for name, tc := range map[string]struct {
		written time.Time
		lines   []string
		want    []string
	}{
		"form":        {start.Add(time.Second), []string{wait, form}, []string{"waiting --form"}},
		"subagent":    {start.Add(time.Second), []string{wait}, []string{"waiting"}},
		"ended turn":  {start.Add(time.Second), []string{wait, aborted}, nil},
		"earlier run": {start.Add(-time.Hour), []string{wait}, nil},
	} {
		var calls []string
		run := func(_ context.Context, _ string, args ...string) (string, error) {
			if args[1] == "waiting" {
				calls = append(calls, strings.Join(args[1:], " "))
			}
			return "", nil
		}
		c := &Crunch{Bin: "tk"}
		c.look(t.Context(), run, start, writeRollout(t, "main", tc.written, tc.lines...), nil)
		if !slices.Equal(calls, tc.want) {
			t.Errorf("%s: calls %q, want %q", name, calls, tc.want)
		}
	}
}

// A lost report of a turn's end would leave a question that was asked to be asked again.
func TestALostCodexTurnReportIsMadeAgain(t *testing.T) {
	reports := 0
	run := func(_ context.Context, _ string, args ...string) (string, error) {
		if args[1] != "turn-over" {
			return "", nil
		}
		if reports++; reports == 1 {
			return "", errors.New("the record is locked")
		}
		return "", nil
	}
	start := time.Now()
	c := &Crunch{Bin: "tk"}
	main := writeRollout(t, "main", start.Add(time.Second), `{"type":"event_msg","payload":{"type":"task_complete","turn_id":"t"}}`)
	for i := range 120 {
		c.look(t.Context(), run, start.Add(time.Duration(i)*time.Second), main, nil)
	}
	if reports != 2 {
		t.Errorf("%d reports, want the failed one and one more", reports)
	}
}

// A chat question counts as asked only after a normal end of the turn, so the run is told how each of the lead's turns ended.
func TestACodexLeadSaysHowItsTurnEnded(t *testing.T) {
	var calls []string
	run := func(_ context.Context, _ string, args ...string) (string, error) {
		if args[1] == "turn-over" {
			calls = append(calls, strings.Join(args[1:], " "))
		}
		return "", nil
	}
	start := time.Now()
	c := &Crunch{Bin: "tk"}
	main := writeRollout(t, "main", start.Add(time.Second), `{"type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}`)
	c.look(t.Context(), run, start, main, nil)
	for i, line := range []string{
		`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"t1"}}`,
		`{"type":"event_msg","payload":{"type":"turn_aborted","turn_id":"t2"}}`,
		`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"t3","error":{"message":"m","codex_error_info":"other"}}}`,
	} {
		at := start.Add(time.Duration(i+2) * time.Second)
		if err := os.WriteFile(main, []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		// The same turn is read again after any later write.
		for _, at := range []time.Time{at, at.Add(time.Millisecond)} {
			if err := os.Chtimes(main, at, at); err != nil {
				t.Fatal(err)
			}
			c.look(t.Context(), run, at, main, nil)
		}
	}
	if want := []string{"turn-over", "turn-over --cut", "turn-over --cut"}; !slices.Equal(calls, want) {
		t.Errorf("calls %q, want %q", calls, want)
	}
}

// What refuses the report for a moment must not outlast every try, and a run that has ended refuses it for good: the
// tries are spaced out, and end.
func TestACodexErrorReportIsTriedAgainLaterAndGivenUp(t *testing.T) {
	var at []time.Duration
	var now time.Time
	start := time.Now()
	run := func(_ context.Context, _ string, args ...string) (string, error) {
		if args[1] == "provider-error" {
			at = append(at, now.Sub(start))
		}
		return "", errors.New("that Crunch run has ended")
	}
	c := &Crunch{Bin: "tk", Worker: "Crunch-ab12"}
	c.look(t.Context(), run, start, "", nil)
	main := writeRollout(t, "main", start.Add(time.Second), refusedLine)
	for i := 1; i < 900; i++ {
		now = start.Add(time.Duration(i) * time.Second)
		c.look(t.Context(), run, now, main, nil)
	}
	want := []time.Duration{time.Second, 11 * time.Second, 71 * time.Second, 371 * time.Second}
	if !slices.Equal(at, want) {
		t.Errorf("reported at %v, want %v", at, want)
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
