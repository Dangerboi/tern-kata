package main

import (
	"errors"
	"fmt"
	"io/fs"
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
	case target.NotFound:
		return model.AgentTarget{}, issueNotFoundError{target.Err}
	case target.Err != nil:
		return model.AgentTarget{}, target.Err
	}
	return target, nil
}

// issueNotFoundError is the daemon's answer that a ref names no Issue: the daemon is up, so the verbs refuse with its words, as
// `start` does, and issueMatcher does not fall back to names.
type issueNotFoundError struct{ error }

func (e issueNotFoundError) Unwrap() error { return e.error }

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
// Projects can hold an agent on another Project's Issue with the same short id, so such a ref is resolved to its Issue (issueMatcher).
// Addresses and qualified refs (<project>#<short id>, <project>/<short id>) carry a Project already.
func bareIssueRef(ref string) bool {
	return ref != "" && !strings.ContainsAny(ref, "#/")
}

// issueMatcher is the one reading of an Issue ref every verb that takes one for the agents or teams on it uses (stop, agents,
// message, team read, pause and resume): the predicate that says an entry is on the Issue ref names. start, team start and
// worktree remove read the Issue the same way, through loadAgentTarget.
//
//   - A ref that names its Project (<project>#<short id>, <project>/<short id>) or is an Issue's uid matches the entry's own
//     fields (AgentEntry.OnIssue), with no read and no Binding.
//   - A short id alone is read as `start` reads it, through the daemon with the workspace's Binding, and matches the entries of that
//     Issue by uid only: another Project's entry of the same short id is never on it, and no name is compared.
//   - The daemon answering that no Issue has the short id is an error, as for `start`: the daemon is up.
//   - With that read failing (the daemon is down) it falls back to the names the
//     entries carry (otherProject): one Project among the matches is accepted, several are chosen by the Binding, and none that
//     picks one is an error naming the Projects and asking for <project>#<short id>.
//
// entries are every entry the verb could match, for the fallback's choice among Projects.
func issueMatcher(workspace, ref string, entries []model.AgentEntry, send func(model.Cmd) model.Msg) (func(model.AgentEntry) bool, error) {
	if !bareIssueRef(ref) || model.IsIssueUID(ref) {
		return func(e model.AgentEntry) bool { return e.OnIssue(ref) }, nil
	}
	target, err := loadAgentTarget(workspace, ref, send)
	if _, missing := errors.AsType[issueNotFoundError](err); missing {
		return nil, err
	}
	if err == nil {
		uid := target.Issue.UID
		return func(e model.AgentEntry) bool { return e.IssueUID == uid }, nil
	}
	drop, err := otherProject(workspace, ref, entries)
	if err != nil {
		return nil, err
	}
	return func(e model.AgentEntry) bool { return e.OnIssue(ref) && !drop(e) }, nil
}

// otherProject is the fallback of issueMatcher, for a bare ref whose Issue could not be read: it returns what tells an entry the
// short id reaches apart from the Issue of the workspace's Project: true for an entry on another Project's Issue. The match is
// local, read from each entry's IssueRef. The workspace's Binding (.kata.toml) is read only to choose among matches that span more
// than one Project, since its name can differ from the Project an IssueRef names (a Project renamed on the daemon, an identity that
// gave the name): when the matches are of one Project the ref is accepted whatever the Binding says, and when the Binding names none
// of several, or none can be read, err names the Projects (or the unreadable file) and asks for <project>#<short id>.
func otherProject(workspace, ref string, entries []model.AgentEntry) (drop func(model.AgentEntry) bool, err error) {
	keep := func(model.AgentEntry) bool { return false }
	var projects []string
	for _, e := range entries {
		if e.OnIssue(ref) && e.IssueUID != ref {
			if p := issueProject(e.IssueRef); !slices.Contains(projects, p) {
				projects = append(projects, p)
			}
		}
	}
	if len(projects) < 2 {
		return keep, nil
	}
	slices.Sort(projects)
	names := strings.Join(projects, ", ")
	bound, _, bindErr := data.ResolveBinding(workspace)
	switch {
	case bindErr != nil && !errors.Is(bindErr, fs.ErrNotExist):
		return nil, fmt.Errorf("%s is the short id of Issues in more than one Project (%s) and the Binding of this folder cannot be read (%w); name it as <project>#%s", ref, names, bindErr, ref)
	case !slices.Contains(projects, bound):
		why := "this folder is bound to none"
		if bound != "" {
			why = "this folder is bound to " + bound + ", which is none of them"
		}
		return nil, fmt.Errorf("%s is the short id of Issues in more than one Project (%s) and %s; name it as <project>#%s", ref, names, why, ref)
	}
	return func(e model.AgentEntry) bool {
		return e.OnIssue(ref) && e.IssueUID != ref && issueProject(e.IssueRef) != bound
	}, nil
}

func issueProject(issueRef string) string {
	project, _, _ := strings.Cut(issueRef, "#")
	return project
}

// onIssueRef is agents cut to the ones on the Issue ref names (issueMatcher).
func onIssueRef(workspace string, agents []model.IssueAgent, ref string, send func(model.Cmd) model.Msg) ([]model.IssueAgent, error) {
	match, err := issueMatcher(workspace, ref, agentEntries(agents), send)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(agents), func(a model.IssueAgent) bool { return !match(a.AgentEntry) }), nil
}

func agentEntries(agents []model.IssueAgent) []model.AgentEntry {
	entries := make([]model.AgentEntry, len(agents))
	for i, a := range agents {
		entries[i] = a.AgentEntry
	}
	return entries
}
