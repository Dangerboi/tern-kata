package main

import (
	"errors"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// loadAgentTarget reads the Issue ref names, for every verb that starts, stops or tidies an Issue's agents: kata's own ref forms (a
// short id in the workspace's Binding, <project>#<short id>, a ULID), the Issue as the Agent card holds it and this host's id. The
// refusals each verb asks come from the model's lifted functions (model.StartRefusal, TeamStartRefusal, TeamPauseRefusal,
// WorktreeRemoveRefusal), so the card and the command line word them alike. The load is a read: nothing is written before it ends.
func loadAgentTarget(workspace, ref string, send func(model.Cmd) model.Msg) (model.AgentTarget, error) {
	target, ok := send(model.LoadAgentTarget{Workspace: workspace, Ref: ref}).(model.AgentTarget)
	switch {
	case !ok:
		return model.AgentTarget{}, errors.New("the Issue was not read")
	case target.Err != nil:
		return model.AgentTarget{}, target.Err
	}
	return target, nil
}

// verifiedActor is the actor a write is made as: the account of a daemon that verifies the actor of every write, else actor (see
// model.Model.MessageActor). auth asks the daemon once.
func verifiedActor(actor string, auth func() (verified bool, account string)) string {
	if verified, account := auth(); verified && account != "" {
		return account
	}
	return actor
}

// callerActor is the actor of a command line and the Agent address it was run from: --as's value fallback, else inside an agent (the
// environment `tern-kata agent` sets: KATA_INBOX_USER in address form next to KATA_REF) the owner of that address, else KATA_AUTHOR,
// USER and git. A person's own KATA_INBOX_USER (the Attention Page address) does not make them an agent. inboxUser is the address
// when the caller is an agent.
func callerActor(fallback string, lookup func(string) (string, bool)) (actor, inboxUser string) {
	actor = resolveActor(fallback, lookup)
	inbox, _ := lookup("KATA_INBOX_USER")
	ref, _ := lookup("KATA_REF")
	if inbox = strings.TrimSpace(inbox); strings.Contains(inbox, "/") && strings.TrimSpace(ref) != "" {
		inboxUser = inbox
		if fallback == "" {
			actor = model.AgentAddressActor(inbox)
		}
	}
	return actor, inboxUser
}

// bareIssueRef says ref names an Issue by a short id or uid alone, with no Project in it: agents.json of a host serving several
// Projects can hold an agent on another Project's Issue with the same short id, so such a ref is matched by uid, read from the Issue
// it names in the workspace's Project (issueUIDOf). Addresses and qualified refs (<project>#<short id>, <project>/<short id>) carry a
// Project already.
func bareIssueRef(ref string) bool {
	return ref != "" && !strings.ContainsAny(ref, "#/")
}

// issueUIDOf is the uid of the Issue a bare ref names, read as loadAgentTarget reads it; a ref that is the uid of an agent's Issue
// needs no read. ok is false for a ref that carries its Project.
func issueUIDOf(workspace, ref string, agents []model.IssueAgent, send func(model.Cmd) model.Msg) (uid string, ok bool, err error) {
	if !bareIssueRef(ref) {
		return "", false, nil
	}
	if slices.ContainsFunc(agents, func(a model.IssueAgent) bool { return a.IssueUID == ref }) {
		return ref, true, nil
	}
	target, err := loadAgentTarget(workspace, ref, send)
	if err != nil {
		return "", false, err
	}
	return target.Issue.UID, true, nil
}

// onIssueRef is agents cut to the ones on the Issue ref names: model.AgentsOnIssue, and for a bare ref only those of the Issue uid
// names, not another Project's Issue that shares the short id.
func onIssueRef(agents []model.IssueAgent, ref string, uid string, bare bool) []model.IssueAgent {
	if bare {
		return model.AgentsOnIssue(agents, uid)
	}
	return model.AgentsOnIssue(agents, ref)
}

// notOnOtherIssues is agents without those a bare ref reaches by short id only: on another Project's Issue than the one uid names.
func notOnOtherIssues(agents []model.IssueAgent, ref, uid string) []model.IssueAgent {
	return slices.DeleteFunc(slices.Clone(agents), func(a model.IssueAgent) bool { return a.OnIssue(ref) && a.IssueUID != uid })
}
