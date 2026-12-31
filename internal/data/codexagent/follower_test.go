package codexagent

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"
)

func compact(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// The extension's follower runs the same file (ompext/follow.cases.test.ts).
func TestTheFollowerDecidesAsTheExtensionDoes(t *testing.T) {
	raw, err := os.ReadFile("../ompext/testdata/follow_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name      string
		Config    Config
		Show      map[string]json.RawMessage
		Inbox     json.RawMessage
		Lines     []json.RawMessage
		Delivered []string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			delivered := []string{}
			f := NewFollower(c.Config, nil, time.Unix(0, 0), func(args ...string) (string, bool) {
				if args[0] == "inbox" {
					return string(c.Inbox), true
				}
				shown, ok := c.Show[args[1]]
				return string(shown), ok
			}, func(m Message) { delivered = append(delivered, m.Text) })
			f.Read()
			for _, line := range c.Lines {
				f.Line(compact(t, line))
			}
			if !slices.Equal(delivered, c.Delivered) {
				t.Errorf("delivered %q\nwant %q", delivered, c.Delivered)
			}
		})
	}
}

// A resumed agent reads its inbox and then the events it missed, which hold the history of the very slot just read.
func TestReplayedHistoryDoesNotRepeatWhatTheInboxReadDelivered(t *testing.T) {
	config := Config{Address: "ann/codex-p1", Project: "app", Ref: "app#me"}
	var delivered []Message
	f := NewFollower(config, map[string]Record{"app#me": {EventID: 3, Value: "earlier"}}, time.Now(), func(args ...string) (string, bool) {
		if args[0] == "inbox" {
			return `{"requests":[{"ref":"me","from":"ann","message":"while dead"}]}`, true
		}
		return "", false
	}, func(m Message) { delivered = append(delivered, m) })
	f.Read()
	key := slotKey(config.Address)
	write := func(id, to, at string) string {
		return `{"event_id":` + id + `,"type":"issue.metadata_updated","project_name":"app","issue_short_id":"me","actor":"ann","created_at":"` + at +
			`","payload":{"diff":{"` + key + `":{"to":` + to + `}}}}`
	}
	past := time.Now().Add(-time.Minute).Format(time.RFC3339Nano)
	f.Line(write("4", "null", past))
	f.Line(write("5", `{"from":"ann","message":"while dead"}`, past))
	if len(delivered) != 1 {
		t.Fatalf("delivered %d messages, want the one from the inbox: %v", len(delivered), delivered)
	}
	later := time.Now().Add(time.Minute).Format(time.RFC3339Nano)
	f.Line(write("6", "null", later))
	f.Line(write("7", `{"from":"ann","message":"while dead"}`, later))
	if len(delivered) != 2 {
		t.Fatalf("the same text sent again after a clear is a new message; delivered %d", len(delivered))
	}
}
