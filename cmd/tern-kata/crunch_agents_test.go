package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestOnlyACrunchRunsAgentIsMarkedAsOne(t *testing.T) {
	inherited := []string{crunchWorkerEnv + "=run:Other", "TERN_KATA_BIN=/old"}
	has := func(env []string, prefix string) bool {
		return slices.ContainsFunc(env, func(pair string) bool { return strings.HasPrefix(pair, prefix) })
	}
	worker := agentEnv(inherited, LaunchPlan{AgentCrunchWorker: "run:Crunch-ab12"}, false)
	if !slices.Contains(worker, crunchWorkerEnv+"=run:Crunch-ab12") || !has(worker, "TERN_KATA_BIN=") || has(worker, "TERN_KATA_CRUNCH=") {
		t.Errorf("the agent's environment %q", worker)
	}
	for name, plan := range map[string]LaunchPlan{"another agent": {}, "a lead": {AgentCrunch: "run"}} {
		if env := agentEnv(inherited, plan, false); has(env, crunchWorkerEnv+"=") {
			t.Errorf("%s inherited %q", name, env)
		}
	}
}

func TestCrunchLeadTellsAnAgentsCallFromTheLeads(t *testing.T) {
	plan, err := PlanLaunch([]string{"crunch-lead", "provider-error", "--status", "429", "--message", "limit"},
		peerEnv(map[string]string{crunchWorkerEnv: "run:Crunch-ab12"}), "test")
	if err != nil {
		t.Fatal(err)
	}
	if call := plan.Lead.Call; call.RunUID != "run" || call.Worker != "Crunch-ab12" || call.Agent != "Crunch-ab12" || call.Verb != model.CrunchLeadProviderError {
		t.Errorf("call %+v", call)
	}
}
