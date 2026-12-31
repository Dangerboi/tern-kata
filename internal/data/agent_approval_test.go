package data

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func callLine(id, name string, args map[string]any) string {
	raw, err := json.Marshal(args)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf(`{"type":"message","message":{"role":"assistant","model":"m","content":[{"type":"toolCall","id":%q,"name":%q,"arguments":%s}]}}`, id, name, raw)
}

func requestLine(id, parent, tool string) string {
	return fmt.Sprintf(`{"type":"custom","customType":"tool_approval_requested","data":{"toolCallId":%q,"parentToolCallId":%q,"toolName":%q,"reason":"runs hunter2"}}`, id, parent, tool)
}

func resolvedLine(id string) string {
	return fmt.Sprintf(`{"type":"custom","customType":"tool_approval_resolved","data":{"toolCallId":%q,"approved":false}}`, id)
}

func toolResultLine(id string) string {
	return fmt.Sprintf(`{"type":"message","message":{"role":"toolResult","toolCallId":%q,"content":[]}}`, id)
}

func TestSessionTailNamesTheToolApprovalThatWaits(t *testing.T) {
	bash := callLine("c1", "bash", map[string]any{"command": "git push origin main\ncurl hunter2", "env": map[string]any{"K": "hunter2"}})
	write := callLine("c2", "write", map[string]any{"path": "/etc/hosts", "content": "hunter2"})
	req1, req2 := requestLine("c1", "", "bash"), requestLine("c2", "", "write")
	const one = "waiting for approval: bash"
	const onePush = one + ": git push origin main"
	for name, tt := range map[string]struct {
		lines     []string
		card, ask string
	}{
		"one pending":                   {[]string{bash, req1}, onePush, one},
		"a file tool":                   {[]string{write, req2}, "waiting for approval: write: /etc/hosts", "waiting for approval: write"},
		"several, oldest first":         {[]string{bash, write, req1, req2}, "waiting for approval (1 of 2): bash: git push origin main", "waiting for approval (1 of 2): bash"},
		"the oldest resolved":           {[]string{bash, write, req1, req2, resolvedLine("c1")}, "waiting for approval: write: /etc/hosts", "waiting for approval: write"},
		"nested in an eval":             {[]string{callLine("e", "eval", map[string]any{"code": "hunter2"}), requestLine("n", "e", "bash")}, one, one},
		"the eval got its result":       {[]string{requestLine("n", "e", "bash"), toolResultLine("e")}, "", ""},
		"a repaired call's result":      {[]string{bash, req1, toolResultLine("c1")}, "", ""},
		"a later assistant message":     {[]string{bash, req1, callLine("c9", "read", nil)}, "", ""},
		"a later user message":          {[]string{bash, req1, userLine}, "", ""},
		"the process exited":            {[]string{bash, req1, `{"type":"custom","customType":"session_exit","data":{}}`}, "", ""},
		"written before its message":    {[]string{req1, bash}, onePush, one},
		"the call outside what is read": {[]string{req1}, one, one},
		"no records":                    {[]string{bash}, "", ""},
		"control characters": {[]string{callLine("c1", "bash", map[string]any{"command": "ls\x1b]8;;x\a\u202e -l"}), req1},
			one + ": ls ]8;;x -l", one},
		"a long command": {[]string{callLine("c1", "bash", map[string]any{"command": strings.Repeat("é", 300)}), req1},
			one + ": " + strings.Repeat("é", 200), one},
	} {
		got := parse(t, strings.Join(tt.lines, "\n")+"\n", 1<<20)
		if got.Approval != tt.card || got.ApprovalAsk != tt.ask {
			t.Errorf("%s: card %q ask %q, want %q and %q", name, got.Approval, got.ApprovalAsk, tt.card, tt.ask)
		}
	}
}

func TestSessionTailThatCutTheRequestOffNamesNoApproval(t *testing.T) {
	last := toolResultLine("zz")
	text := requestLine("c1", "", "bash") + "\n" + last + "\n"
	if got := parse(t, text, int64(len(last))+2); got.ApprovalAsk != "" {
		t.Errorf("got %+v", got)
	}
}

func TestARaiseSendsTheWaitingApprovalWithoutItsArguments(t *testing.T) {
	f := newAttentionFixture(t)
	uid := createIssue(t, f.gateway, f.work, f.workP, "Waiting")
	dir := t.TempDir()
	prompt := filepath.Join(dir, "prompt-1.md")
	raise := func(address string) model.AgentAttentionWritten {
		t.Helper()
		got := as[model.AgentAttentionWritten](t, run(t, f.gateway, model.RaiseAgentAttention{
			Workspace: f.work, ProjectID: f.workP.ID, UID: uid, Actor: "dana-agent", Address: address, Message: "pushing now", PromptFile: prompt,
		}))
		if got.Err != nil || got.Raise.Message != "pushing now" {
			t.Fatalf("raise: %+v", got)
		}
		return got
	}
	message := func(address string) string {
		t.Helper()
		slots := f.read(t, address).Requests
		if len(slots) != 1 {
			t.Fatalf("slots of %s: %+v", address, slots)
		}
		return slots[0].Slot.Message
	}
	if got := raise("dana"); got.Written != "" || message("dana") != "pushing now" {
		t.Fatalf("with no session file: written %q, slot %q", got.Written, message("dana"))
	}
	// Claude Code records what it waits on beside the prompt; a permission is named by its tool alone there too.
	state := `{"question":"Bash: git push","ask":"waiting for approval: Bash"}`
	if err := os.WriteFile(prompt+ClaudeStateSuffix, []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := raise("dana"); got.Written != "waiting for approval: Bash" || message("dana") != "waiting for approval: Bash" {
		t.Fatalf("Claude Code: written %q, slot %q", got.Written, message("dana"))
	}
	session := filepath.Join(dir, "s.jsonl")
	lines := callLine("c1", "bash", map[string]any{"command": "git push https://u:hunter2@host"}) + "\n" + requestLine("c1", "", "bash") + "\n"
	for path, text := range map[string]string{session: lines, prompt + AgentSessionSuffix: session + "\n"} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const want = "waiting for approval: bash"
	if got := raise("dana"); got.Written != want || message("dana") != want {
		t.Fatalf("written %q, slot %q, want %q", got.Written, message("dana"), want)
	}
}
