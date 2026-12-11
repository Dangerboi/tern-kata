package model_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestInboxAddressFollowsKatasRecipientRules(t *testing.T) {
	tests := []struct {
		name         string
		actor, inbox string
		want         string
		refused      string
	}{
		{name: "the actor when no inbox user is set", actor: "dana", want: "dana"},
		{name: "the inbox user over the actor", actor: "dana", inbox: "coordinator/pip", want: "coordinator/pip"},
		{name: "a blank inbox user falls back to the actor", actor: "dana", inbox: "   ", want: "dana"},
		{name: "the inbox user is trimmed", actor: "dana", inbox: "  pip  ", want: "pip"},
		{name: "a blank actor is refused", actor: " ", refused: "blank"},
		{name: "128 bytes is allowed", actor: strings.Repeat("a", 128), want: strings.Repeat("a", 128)},
		{name: "129 bytes is refused", actor: strings.Repeat("a", 129), refused: "128 bytes"},
		{name: "invalid UTF-8 is refused", actor: "dana\xff", refused: "UTF-8"},
		{name: "a control character is refused", actor: "da\tna", refused: "control"},
		{name: "a format character is refused", actor: "da\u200bna", refused: "control"},
		{name: "a refused inbox user is not replaced by the actor", actor: "dana", inbox: "p\x00ip", refused: "control"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := model.Model{Actor: tt.actor, InboxUser: tt.inbox}.InboxAddress()
			if tt.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tt.refused) {
					t.Fatalf("address %q, error %v; want a refusal naming %q", got, err, tt.refused)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("address %q, error %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestSlotsDecodeThroughTheSharedReaderIntoAttentionRows(t *testing.T) {
	const comment = "01JABCDEFGHJKMNPQRSTVWXYZ0"
	key := model.NotificationKey("dana")
	tests := []struct {
		name    string
		key     string
		value   string
		invalid bool
		sender  string
		handle  string
		first   string
	}{
		{name: "a request", key: key, value: `{"from":"bob","message":"Need a decision\nsecond line"}`, sender: "bob", first: "Need a decision"},
		{name: "a teammate sender", key: key, value: `{"from":"bob","teammate":"pip","message":"m"}`, sender: "bob/pip", first: "m"},
		{name: "a request naming a comment", key: key, value: `{"from":"bob","message":"m","re":"` + comment + `"}`, sender: "bob", handle: "c:vwxyz0", first: "m"},
		{name: "a reply kind", key: key, value: `{"from":"bob","message":"latest: confirm","kind":"confirm","re":"` + comment + `"}`, sender: "bob", handle: "c:" + strings.ToLower(comment[len(comment)-6:]), first: "latest: confirm"},
		{name: "a broadcast", key: key, value: `{"from":"bob","message":"m","broadcast":true}`, sender: "bob", first: "m"},
		{name: "an invalid teammate is dropped", key: key, value: `{"from":"bob","teammate":"-bad","message":"m"}`, sender: "bob", first: "m"},
		{name: "malformed optional fields are dropped", key: key, value: `{"from":"bob","message":"m","re":7,"kind":["x"],"broadcast":"yes","teammate":3}`, sender: "bob", first: "m"},
		{name: "a missing sender", key: key, value: `{"message":"m"}`, invalid: true},
		{name: "a blank message", key: key, value: `{"from":"bob","message":"  "}`, invalid: true},
		{name: "not an object", key: key, value: `"text"`, invalid: true},
		{name: "not JSON", key: key, value: `{`, invalid: true},
		{name: "an undecodable key", key: "notify.!!", value: `{"from":"bob","message":"m"}`, invalid: true},
		{name: "a key that is not a slot", key: "scheduled_on", value: `{"from":"bob","message":"m"}`, invalid: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			slot, err := model.ReadNotificationSlot(tt.key, tt.value)
			if tt.invalid {
				if err == nil {
					t.Fatalf("read %+v, want the slot refused", slot)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if slot.Address != "dana" || slot.Raw != tt.value {
				t.Errorf("address %q raw %q", slot.Address, slot.Raw)
			}
			request := model.AttentionRequest{ProjectName: "work", ShortID: "ab12", Slot: slot}
			if request.Sender() != tt.sender || request.CommentHandle() != tt.handle || request.FirstLine() != tt.first {
				t.Errorf("sender %q handle %q first %q; want %q %q %q",
					request.Sender(), request.CommentHandle(), request.FirstLine(), tt.sender, tt.handle, tt.first)
			}
			if request.QualifiedID() != "work#ab12" {
				t.Errorf("qualified id %q", request.QualifiedID())
			}
		})
	}
}

// The card carries the requests held for the Inbox address once the Page has been read on the current daemon: an Issue that is
// only stuck or needs review makes none, and neither does the request this Pane raised for an agent of its own that waits (Tern
// shows that agent's card), while one it raised for an agent that exited does. The worker writes its held and failed runs as you
// with its executor as teammate, and an agent writing kata notify itself names a teammate too: both count. Each request is an
// item by its Issue and its words; the line names the Issue updated last by its request's first line, and the title the daemon.
func TestNeedsYouCarriesTheRequestsForYouAndNamesTheNewest(t *testing.T) {
	at := func(minute int) time.Time { return time.Date(2026, 12, 11, 9, minute, 0, 0, time.UTC) }
	request := func(uid, short string, minute int, from, teammate, message string) model.AttentionRequest {
		return model.AttentionRequest{IssueUID: uid, ProjectName: "tk", ShortID: short, Updated: at(minute), Group: model.AttentionRequestKind,
			Reasons: []model.AttentionReason{{Kind: model.AttentionRequestKind, Message: message}},
			Slot:    model.NotificationSlot{From: from, Teammate: teammate, Message: message}}
	}
	held := request("held", "a1", 5, "dana", "ubuntu-coder", "Run r1 is held: it timed out\nresume or abandon")
	agentWaits := request("agent", "d4", 9, "dana", "omp", "which table?")
	agentExited := request("agent", "d4", 9, "dana", "omp", "agent exited without closing tk#d4")
	agentAsks := request("asks", "g7", 6, "dana", "omp", "a question from my agent")
	askedBySam := request("asked", "f6", 7, "sam", "", "please decide")
	stuck := model.AttentionRequest{IssueUID: "stuck", ProjectName: "tk", ShortID: "b2", Updated: at(8), Group: model.AttentionStuck,
		Reasons: []model.AttentionReason{{Kind: model.AttentionStuck, Message: "CI is red"}}}
	stuckAndAsked := stuck
	stuckAndAsked.IssueUID, stuckAndAsked.ShortID = "stuck-asked", "e5"
	stuckAndAsked.Reasons = append(slices.Clone(stuck.Reasons), model.AttentionReason{Kind: model.AttentionRequestKind, Message: "Please unblock CI"})
	review := model.AttentionRequest{IssueUID: "review", ProjectName: "tk", ShortID: "c3", Updated: at(9), Group: model.AttentionNeedsReview,
		Reasons: []model.AttentionReason{{Kind: model.AttentionNeedsReview}}}
	waiting := []model.RaisedAttention{{UID: "agent", Message: "which table?"}}
	exited := []model.RaisedAttention{{UID: "agent", Message: "agent exited without closing tk#d4", Exited: true, Seen: []string{"which table?"}}}
	loaded := func(requests ...model.AttentionRequest) model.AttentionState {
		return model.AttentionState{Loaded: true, Requests: requests}
	}
	const heldItem = "held\nRun r1 is held: it timed out\nresume or abandon"
	const heldLine = "tk#a1: Run r1 is held: it timed out"
	tests := []struct {
		name   string
		state  model.AttentionState
		raised []model.RaisedAttention
		daemon model.Daemon
		items  []string
		line   string
		title  string
	}{
		{name: "nothing read on this daemon yet: no card", state: model.AttentionState{Requests: []model.AttentionRequest{held}}, title: "kata Attention"},
		{name: "an empty Page", state: loaded(), title: "kata Attention"},
		{name: "stuck and needs review alone make no card", state: loaded(stuck, review), title: "kata Attention"},
		{name: "a held run the worker wrote as you: its first line, the title naming the daemon", state: loaded(held), daemon: model.Daemon{Name: "work", Kind: model.DaemonLocal},
			items: []string{heldItem}, line: heldLine, title: "kata Attention · work"},
		{name: "an unnamed daemon is named by its kind", state: loaded(held), daemon: model.Daemon{Kind: model.DaemonLocal},
			items: []string{heldItem}, line: heldLine, title: "kata Attention · local"},
		{name: "a stuck Issue with a request for you counts by its request", state: loaded(stuckAndAsked),
			items: []string{"stuck-asked\nPlease unblock CI"}, line: "tk#e5: Please unblock CI", title: "kata Attention"},
		{name: "this Pane's waiting agent is left to Tern's own card", state: loaded(held, agentWaits), raised: waiting,
			items: []string{heldItem}, line: heldLine, title: "kata Attention"},
		{name: "an exited agent's request counts", state: loaded(held, agentExited), raised: exited,
			items: []string{heldItem, "agent\nagent exited without closing tk#d4"}, line: "2 Issues need you. Newest, tk#d4: agent exited without closing tk#d4", title: "kata Attention"},
		{name: "the waiting words an exit replaces stay off until a read shows the exit", state: loaded(held, agentWaits), raised: exited,
			items: []string{heldItem}, line: heldLine, title: "kata Attention"},
		{name: "a request an agent wrote itself counts", state: loaded(agentAsks), raised: waiting,
			items: []string{"asks\na question from my agent"}, line: "tk#g7: a question from my agent", title: "kata Attention"},
		{name: "several: the count and the newest, whatever the Page's order", state: loaded(stuck, held, review, askedBySam),
			items: []string{heldItem, "asked\nplease decide"}, line: "2 Issues need you. Newest, tk#f6: please decide", title: "kata Attention"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := model.Model{Actor: "dana", Attention: tt.state, AgentAttention: tt.raised, Daemon: tt.daemon}.NeedsYou()
			if !slices.Equal(got.Items, tt.items) || got.Line != tt.line || got.Title != tt.title {
				t.Fatalf("NeedsYou() = %+v; want items %q, line %q, title %q", got, tt.items, tt.line, tt.title)
			}
		})
	}
}
