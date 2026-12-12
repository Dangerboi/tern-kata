package model_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestAStepThatChangesNoInputOfTheNeedsCardKeepsItsVersion(t *testing.T) {
	m := attentionPane()
	m.Page = model.PageAttention
	m.Attention = model.AttentionState{Loaded: true, Selected: "u1", Requests: []model.AttentionRequest{agentRequest("u1", "a"), agentRequest("u2", "b")}}
	before := m.NeedsVersion()
	next, _ := model.Update(m, model.KeyMsg{Chord: "down"})
	if next.Attention.Selected == m.Attention.Selected {
		t.Fatalf("the key did not move the selection from %q", m.Attention.Selected)
	}
	if next.NeedsVersion() != before {
		t.Fatalf("version %d after a selection move, want %d", next.NeedsVersion(), before)
	}
}

func TestEachInputOfTheNeedsCardChangingStepsItsVersion(t *testing.T) {
	exitedRaise := func(t *testing.T) (model.Model, model.RaiseAgentAttention) {
		m, cmds := relay(t, exitedPane("open"), st("11", "exited", ""))
		return m, attentionWrites(cmds)[0].(model.RaiseAgentAttention)
	}
	waitingRaise := func(t *testing.T) (model.Model, model.RaiseAgentAttention) {
		m, cmds := relay(t, attentionPane(), st("13", "waiting_input", "which table?"))
		return m, attentionWrites(cmds)[0].(model.RaiseAgentAttention)
	}
	tests := []struct {
		name string
		step func(t *testing.T) (before, after model.Model)
	}{
		{"an Attention read lands", func(t *testing.T) (model.Model, model.Model) {
			m := attentionPane()
			m, cmds := model.Update(m, model.StreamOpened{Generation: m.StreamGeneration})
			after, _ := answerReads(m, cmds, agentRequest("u9", "x"))
			return m, after
		}},
		{"a raise answer sets From", func(t *testing.T) (model.Model, model.Model) {
			m, raise := waitingRaise(t)
			after, _ := model.Update(m, model.AgentAttentionWritten{UID: "u2", Raise: raise, From: "kata-account"})
			return m, after
		}},
		{"an exit raise fails", func(t *testing.T) (model.Model, model.Model) {
			m, raise := exitedRaise(t)
			after, _ := model.Update(m, model.AgentAttentionWritten{UID: "u1", Raise: raise, Err: errors.New("down")})
			return m, after
		}},
		{"an agent starts waiting", func(t *testing.T) (model.Model, model.Model) {
			m := attentionPane()
			after, _ := relay(t, m, st("13", "waiting_input", "which table?"))
			return m, after
		}},
		{"a daemon switch", func(t *testing.T) (model.Model, model.Model) {
			m, ask := switchDaemon(t, failedStatusRead(t))
			after, _ := model.Update(m, model.DaemonSwitched{Request: ask.Request, Name: "other", Daemon: model.Daemon{Name: "other", Kind: model.DaemonRemote}})
			return m, after
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before, after := tt.step(t)
			if after.NeedsVersion() == before.NeedsVersion() {
				t.Fatalf("version stayed %d", before.NeedsVersion())
			}
		})
	}
}

// Showing the card only when the version differs gives the card computed after every step.
func TestTheGuardedNeedsCardEqualsTheUnguardedOne(t *testing.T) {
	m, cmds := relay(t, attentionPane(), st("13", "waiting_input", "which table?"))
	raise := attentionWrites(cmds)[0].(model.RaiseAgentAttention)
	shown, version := m.NeedsYou(), m.NeedsVersion()
	steps := []model.Msg{
		model.StreamOpened{Generation: m.StreamGeneration},
		model.KeyMsg{Chord: "down"},
		model.AgentAttentionWritten{UID: "u2", Raise: raise, From: "kata-account"},
		model.AgentStatesMsg{States: []model.AgentState{st("13", "working", "")}},
		model.AgentAttentionWritten{UID: "u2", Clear: true},
		model.AttentionLoaded{Request: 1, Requests: []model.AttentionRequest{agentRequest("u3", "other")}},
		model.KeyMsg{Chord: "down"},
		model.DaemonSwitched{Request: 1, Name: "other", Daemon: model.Daemon{Name: "other", Kind: model.DaemonLocal}},
	}
	for i, msg := range steps {
		m, cmds = model.Update(m, msg)
		for _, c := range cmds {
			if load, ok := c.(model.LoadAttention); ok {
				m, _ = model.Update(m, model.AttentionLoaded{Request: load.Request, Requests: []model.AttentionRequest{agentRequest("u3", "other")}})
			}
		}
		if v := m.NeedsVersion(); v != version {
			shown, version = m.NeedsYou(), v
		}
		if want := m.NeedsYou(); !reflect.DeepEqual(shown, want) {
			t.Fatalf("step %d (%T): guarded card %+v, unguarded %+v", i, msg, shown, want)
		}
	}
}
