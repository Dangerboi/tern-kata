package model_test

import (
	"reflect"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

const approvalAsk = "waiting for approval: bash"

func TestAWaitingRaiseNamesThePromptFileAndAnExitRaiseNone(t *testing.T) {
	m := issueIs("open")
	m.AgentMapping[0].PromptFile = "/p/1.md"
	_, cmds := relay(t, m, st("11", "waiting_input", "a"))
	want := raise("u1", 3, "a")
	want.PromptFile = "/p/1.md"
	if got := attentionWrites(cmds); !reflect.DeepEqual(got, []model.Cmd{want}) {
		t.Fatalf("cmds %v, want %v", got, want)
	}
	_, cmds = relay(t, m, st("11", "exited", ""))
	got := attentionWrites(cmds)
	if len(got) != 1 || got[0].(model.RaiseAgentAttention).PromptFile != "" {
		t.Fatalf("cmds %v, want one exit raise with no prompt file", got)
	}
}

func TestTheClearOfARaiseTakesTheApprovalWordsThatWentOut(t *testing.T) {
	m, _ := relay(t, attentionPane(), st("11", "waiting_input", "a"))
	m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u1", Raise: raise("u1", 3, "a"), From: "dana", Written: approvalAsk})
	_, cmds := relay(t, m, st("11", "working", ""))
	if want := []model.Cmd{clearOf("u1", 3, "a", approvalAsk)}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
}

func TestARaiseOfAnApprovalAnsweredAfterItsClearIsClearedByTheWordsThatWentOut(t *testing.T) {
	m, _ := relay(t, attentionPane(), st("11", "waiting_input", "a"))
	m, _ = relay(t, m, st("11", "working", ""))
	_, cmds := model.Update(m, model.AgentAttentionWritten{UID: "u1", Raise: raise("u1", 3, "a"), From: "dana", Written: approvalAsk})
	if want := []model.Cmd{clearOf("u1", 3, approvalAsk)}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("cmds %v, want %v", cmds, want)
	}
}

func TestAgentCardShowsAWaitingApprovalOnlyWhileTheAgentWaits(t *testing.T) {
	m := cardModel(entry("a", "1", 1))
	m, cmds := press(m, "w")
	m, _ = model.Update(m, model.AgentSessionsRead{Request: sessionRead(t, cmds).Request, Sessions: []model.AgentSessionFacts{
		{Block: "1", Model: "m", Approval: "waiting for approval: bash: ls", ApprovalAsk: approvalAsk},
	}})
	approval := model.AgentCardFact{Label: "Approval", Text: "waiting for approval: bash: ls"}
	for state, want := range map[model.AgentStateWord]bool{model.AgentWaitingInput: true, model.AgentWorking: false, model.AgentExited: false} {
		relayedTo, _ := relayed(m, model.AgentState{Block: "1", State: state})
		got := false
		for _, f := range relayedTo.AgentCardFacts("1") {
			got = got || f == approval
		}
		if got != want {
			t.Errorf("%s: shown %v, want %v (%v)", state, got, want, relayedTo.AgentCardFacts("1"))
		}
	}
}
