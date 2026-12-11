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

// The card waits for the Page's first read, leaves out Needs review, and names the Issue updated last: by the first line of its
// first reason's message, or by its title when that reason has none.
func TestNeedsYouNamesTheNewestIssueThatWaitsOnAPerson(t *testing.T) {
	at := func(minute int) time.Time { return time.Date(2026, 12, 11, 9, minute, 0, 0, time.UTC) }
	held := model.AttentionRequest{IssueUID: "held", ProjectName: "tk", ShortID: "a1", Title: "Nightly sync", Updated: at(5), Group: model.AttentionRequestKind,
		Reasons: []model.AttentionReason{{Kind: model.AttentionRequestKind, Text: "Request to dana from worker: Run r1 is held: it timed out\nresume or abandon", Message: "Run r1 is held: it timed out\nresume or abandon"}}}
	stuck := model.AttentionRequest{IssueUID: "stuck", ProjectName: "tk", ShortID: "b2", Title: "Flaky build", Updated: at(2), Group: model.AttentionStuck,
		Reasons: []model.AttentionReason{{Kind: model.AttentionStuck, Text: "Stuck"}}}
	review := model.AttentionRequest{IssueUID: "review", ProjectName: "tk", ShortID: "c3", Title: "Check the result", Updated: at(9), Group: model.AttentionNeedsReview,
		Reasons: []model.AttentionReason{{Kind: model.AttentionNeedsReview, Text: "Needs review"}}}
	tests := []struct {
		name   string
		state  model.AttentionState
		ok     bool
		issues []string
		line   string
	}{
		{name: "nothing is known before the first read", state: model.AttentionState{Requests: []model.AttentionRequest{held}}},
		{name: "an empty Page clears the card", state: model.AttentionState{Loaded: true}, ok: true},
		{name: "needs review alone makes no card", state: model.AttentionState{Loaded: true, Requests: []model.AttentionRequest{review}}, ok: true},
		{name: "one request: its message's first line", state: model.AttentionState{Loaded: true, Requests: []model.AttentionRequest{held}}, ok: true,
			issues: []string{"held"}, line: "tk#a1: Run r1 is held: it timed out"},
		{name: "a signal without a message: the title", state: model.AttentionState{Loaded: true, Requests: []model.AttentionRequest{stuck}}, ok: true,
			issues: []string{"stuck"}, line: "tk#b2 Flaky build"},
		{name: "several: the count and the newest, whatever the Page's order", state: model.AttentionState{Loaded: true, Requests: []model.AttentionRequest{stuck, held, review}}, ok: true,
			issues: []string{"stuck", "held"}, line: "2 Issues need you. Newest, tk#a1: Run r1 is held: it timed out"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := model.Model{Attention: tt.state}.NeedsYou()
			if ok != tt.ok || !slices.Equal(got.Issues, tt.issues) || got.Line != tt.line {
				t.Fatalf("NeedsYou() = %+v, %v; want issues %v, line %q, %v", got, ok, tt.issues, tt.line, tt.ok)
			}
		})
	}
}
