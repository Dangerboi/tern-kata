package codexagent

import (
	"context"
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
