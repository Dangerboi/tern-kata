package codexagent

import (
	"bytes"
	"cmp"
	"encoding/json"
	"os"
	"slices"
	"strings"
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
		// Head is the newest event kata holds at the start: 0 when the case names none, null when kata does not say.
		Head json.RawMessage
		// Heads are the newest event at each ask in turn, the last one for every later ask: a database restored meanwhile.
		Heads      []json.RawMessage
		InboxFails bool
		// HeadFails head reads fail first; with HeadHangs none ever answers, so each runs into its time limit.
		HeadFails int
		HeadHangs bool
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			delivered := []string{}
			headFails := 0
			f := NewFollower(c.Config, nil, time.Unix(0, 0), func(args ...string) (string, bool) {
				switch args[0] {
				case "events":
					if c.HeadHangs {
						return "", false
					}
					if headFails < c.HeadFails {
						headFails++
						return "", false
					}
					head := cmp.Or(string(c.Head), "0")
					if len(c.Heads) > 0 {
						head = string(c.Heads[0])
						if len(c.Heads) > 1 {
							c.Heads = c.Heads[1:]
						}
					}
					return `{"reset_required":true,"reset_after_id":` + head + `}`, head != "null"
				case "inbox":
					return string(c.Inbox), !c.InboxFails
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

// An agent ran, its message was cleared and the same text sent again while it was down: the inbox read finds what was
// delivered before, and only the stream shows that it is a new message.
func TestTheSameTextSentAgainWhileDownIsDelivered(t *testing.T) {
	config := Config{Address: "ann/codex-p1", Project: "app", Ref: "app#me"}
	key := slotKey(config.Address)
	write := func(id, to string) string {
		return `{"event_id":` + id + `,"type":"issue.metadata_updated","project_name":"app","issue_short_id":"me","actor":"ann","payload":{"diff":{"` +
			key + `":{"to":` + to + `}}}}`
	}
	const again = `{"from":"ann","message":"continue"}`
	head := "0"
	inbox := `{"requests":[{"ref":"me","from":"ann","message":"continue"}]}`
	var delivered []Message
	follow := func(kept map[string]Record) *Follower {
		f := NewFollower(config, kept, time.Now(), func(args ...string) (string, bool) {
			switch args[0] {
			case "events":
				return `{"reset_required":true,"reset_after_id":` + head + `}`, true
			case "inbox":
				return inbox, true
			}
			return "", false
		}, func(m Message) { delivered = append(delivered, m) })
		f.Read()
		return f
	}
	first := follow(nil)
	head = "7"
	second := follow(first.Delivered())
	second.Line(write("6", "null"))
	second.Line(write("7", again))
	if len(delivered) != 2 {
		t.Fatalf("delivered %d messages, want the one before and the one sent again: %v", len(delivered), delivered)
	}
}

// Messages written and cleared while the stream was down are read again by the new one, which must take them for history.
func TestARestartedStreamDoesNotBringBackWhatWasWrittenWhileItWasDown(t *testing.T) {
	config := Config{Address: "ann/codex-p1", Project: "app", Ref: "app#me"}
	write := func(id, to string) string {
		return `{"event_id":` + id + `,"type":"issue.metadata_updated","project_name":"app","issue_short_id":"me","actor":"ann","payload":{"diff":{"` +
			slotKey(config.Address) + `":{"to":` + to + `}}}}`
	}
	head, inbox := "5", `{"requests":[]}`
	var delivered []string
	f := NewFollower(config, nil, time.Now(), func(args ...string) (string, bool) {
		switch args[0] {
		case "events":
			return `{"reset_required":true,"reset_after_id":` + head + `}`, true
		case "inbox":
			return inbox, true
		}
		return "", false
	}, func(m Message) { delivered = append(delivered, m.Text) })
	f.Read()
	head, inbox = "8", `{"requests":[{"ref":"me","from":"ann","message":"new"}]}`
	f.Read()
	f.Line(write("6", `{"from":"ann","message":"withdrawn"}`))
	f.Line(write("7", "null"))
	f.Line(write("8", `{"from":"ann","message":"new"}`))
	if len(delivered) != 1 || !strings.Contains(delivered[0], "new") {
		t.Errorf("delivered %q", delivered)
	}
}

// An idle Codex agent of a Crunch writes nothing to its session file, so a replaced lead is learned when it writes.
func TestAFollowerAsksWhoLeadsWhenANewTeammateWrites(t *testing.T) {
	config := Config{Address: "ann/codex-p1", Project: "app", Ref: "app#me", Coordinator: "ann/lead-p1"}
	var delivered []string
	f := NewFollower(config, nil, time.Now(), func(...string) (string, bool) { return "", false },
		func(m Message) { delivered = append(delivered, m.Text) })
	f.CurrentCoordinator = func() string { return "ann/lead-p2" }
	f.Line(`{"event_id":1,"created_at":"` + time.Now().Add(time.Second).UTC().Format(time.RFC3339Nano) + `","type":"issue.commented","project_name":"app","issue_short_id":"me","actor":"ann","payload":{"comment_uid":"c1","body":"go on","author":"ann","teammate":"lead-p2"}}`)
	if len(delivered) != 1 || !strings.Contains(delivered[0], "your coordinator ann/lead-p2") {
		t.Errorf("delivered %q", delivered)
	}
}
