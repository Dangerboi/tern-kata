package model

import (
	"errors"
	"testing"
)

// A write the Gateway refused because the Pane switched daemons meanwhile is answered NotSent: it releases what the Pane kept
// for it and shows no failure, asks no read and retries nothing. Each answer shape does so in its own way.
func TestANotSentWriteReleasesItsPendingStateAndShowsNoFailure(t *testing.T) {
	refused := errors.New("the daemon connection changed before the write was sent")
	tests := []struct {
		name     string
		model    Model
		answer   Msg
		released func(Model) bool
		quiet    func(Model) bool
	}{
		{
			name:     "clear attention",
			model:    Model{Attention: AttentionState{Clearing: []string{"u1", "u2"}}},
			answer:   AttentionCleared{UID: "u1", Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.attentionClearing("u1") && m.attentionClearing("u2") },
		},
		{
			name:     "move board card",
			model:    Model{Moving: "u1"},
			answer:   BoardCardMoved{UID: "u1", Err: refused, NotSent: true},
			released: func(m Model) bool { return m.Moving == "" && !m.moveAnswered },
		},
		{
			name:     "create token",
			model:    Model{TokenForm: TokenFormState{formCard: formCard{Open: true, Saving: true}}},
			answer:   TokenCreated{Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.TokenForm.Saving },
			quiet:    func(m Model) bool { return m.TokenForm.Err == nil && !m.TokenForm.Done },
		},
		{
			name:     "turn on embeddings",
			model:    Model{Embeddings: EmbeddingsSetup{Turning: true}},
			answer:   EmbeddingsTurnedOn{Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.Embeddings.Turning },
			quiet:    func(m Model) bool { return m.EmbeddingsCard.Err == nil },
		},
		{
			name:     "restart from the card",
			model:    Model{Embeddings: EmbeddingsSetup{Restarting: true, restartOut: true}},
			answer:   KataDaemonRestarted{Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.Embeddings.Restarting && !m.Embeddings.restartOut },
			quiet:    func(m Model) bool { return m.EmbeddingsCard.Err == nil },
		},
		{
			name:     "restart from the notice",
			model:    Model{Versions: Versions{restarting: true}},
			answer:   KataDaemonRestarted{Err: refused, NotSent: true},
			released: func(m Model) bool { return !m.Versions.restarting },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, cmds := Update(tt.model, tt.answer)
			if !tt.released(got) {
				t.Errorf("the pending state was not released: %+v", got)
			}
			if got.Notice != "" || got.NoticeKind == NoticeFail {
				t.Errorf("notice %q (kind %v), want none", got.Notice, got.NoticeKind)
			}
			if tt.quiet != nil && !tt.quiet(got) {
				t.Errorf("a not-sent answer left a failure on its card: %+v", got)
			}
			if len(cmds) != 0 {
				t.Errorf("a not-sent answer asked %v, want nothing", cmds)
			}
		})
	}
}
