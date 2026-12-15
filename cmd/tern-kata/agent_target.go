package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/data"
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
// Projects can hold an agent on another Project's Issue with the same short id, so such a ref is matched by the Project each entry's
// IssueRef carries (otherProject). Addresses and qualified refs (<project>#<short id>, <project>/<short id>) carry a Project already.
func bareIssueRef(ref string) bool {
	return ref != "" && !strings.ContainsAny(ref, "#/")
}

// otherProject returns what tells an entry a bare ref reaches by its short id alone apart from the Issue of the workspace's Project:
// true for an entry on another Project's Issue. The match is local, read from the workspace's Binding (.kata.toml) and each entry's
// IssueRef, so it needs no daemon. Without a Binding the short id must belong to one Project among the entries it matches; when it
// spans several, err asks for <project>#<short id>. A ref that is not bare, or the uid of an entry's Issue, never drops an entry.
func otherProject(workspace, ref string, entries []model.AgentEntry) (drop func(model.AgentEntry) bool, err error) {
	keep := func(model.AgentEntry) bool { return false }
	if !bareIssueRef(ref) {
		return keep, nil
	}
	var projects []string
	for _, e := range entries {
		if e.OnIssue(ref) && e.IssueUID != ref {
			if p := issueProject(e.IssueRef); !slices.Contains(projects, p) {
				projects = append(projects, p)
			}
		}
	}
	if len(projects) == 0 {
		return keep, nil
	}
	if bound, _, bindErr := data.ResolveBinding(workspace); bindErr == nil && bound != "" {
		return func(e model.AgentEntry) bool {
			return e.OnIssue(ref) && e.IssueUID != ref && issueProject(e.IssueRef) != bound
		}, nil
	}
	if len(projects) > 1 {
		slices.Sort(projects)
		return nil, fmt.Errorf("%s is the short id of Issues in more than one Project (%s) and this folder is bound to none; name it as <project>#%s", ref, strings.Join(projects, ", "), ref)
	}
	return keep, nil
}

func issueProject(issueRef string) string {
	project, _, _ := strings.Cut(issueRef, "#")
	return project
}

// onIssueRef is agents cut to the ones on the Issue ref names (model.AgentsOnIssue), without those on another Project's Issue when
// ref is a bare short id (otherProject).
func onIssueRef(workspace string, agents []model.IssueAgent, ref string) ([]model.IssueAgent, error) {
	drop, err := otherProject(workspace, ref, agentEntries(agents))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(model.AgentsOnIssue(agents, ref), func(a model.IssueAgent) bool { return drop(a.AgentEntry) }), nil
}

// notOnOtherIssues is agents without those a bare ref reaches by short id only: on another Project's Issue than the workspace's.
func notOnOtherIssues(workspace string, agents []model.IssueAgent, ref string) ([]model.IssueAgent, error) {
	drop, err := otherProject(workspace, ref, agentEntries(agents))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(agents), func(a model.IssueAgent) bool { return drop(a.AgentEntry) }), nil
}

func agentEntries(agents []model.IssueAgent) []model.AgentEntry {
	entries := make([]model.AgentEntry, len(agents))
	for i, a := range agents {
		entries[i] = a.AgentEntry
	}
	return entries
}
