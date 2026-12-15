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
	target, err := askAgentTarget(workspace, ref, send)
	switch {
	case err != nil:
		return model.AgentTarget{}, err
	case target.NotFound:
		return model.AgentTarget{}, issueNotFoundError{target.Err}
	case target.Err != nil:
		return model.AgentTarget{}, target.Err
	}
	return target, nil
}

// askAgentTarget is the read loadAgentTarget makes, with its answer as it came: found, NotFound, Unreachable or another error.
func askAgentTarget(workspace, ref string, send func(model.Cmd) model.Msg) (model.AgentTarget, error) {
	target, ok := send(model.LoadAgentTarget{Workspace: workspace, Ref: ref}).(model.AgentTarget)
	if !ok {
		return model.AgentTarget{}, errors.New("the Issue was not read")
	}
	return target, nil
}

// issueNotFoundError is the daemon's answer that a ref names no Issue: the daemon is up, so the verbs refuse with its words, as
// `start` does.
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
// worktree remove read the Issue the same way, through loadAgentTarget. daemonUID is the daemon the command reaches (D0); an entry
// is D0's when it carries that uid or none. entries are every entry the verb could match.
//
//   - A ref that names its Project (<project>#<short id>, <project>/<short id>), an Issue's uid, or an address or block, matches the
//     entry's own fields (AgentEntry.OnIssue) on every daemon, with no read.
//   - A short id alone is read on D0 as `start` reads it:
//     found: D0's entries match by the Issue's uid, entries of other daemons (whose uids differ) by its qualified ref;
//     no such Issue: entries of other daemons match by the Binding's Project (<project>#<short id>), D0's none, and the daemon's
//     words are the refusal when nothing matched;
//     unreachable: every entry matches by the Binding's Project;
//     any other failure is the refusal, as for `start`.
//   - With no Binding (an unbound folder) and the short id not resolvable on D0, entries match by the short part of their ref:
//     one Project among them is accepted, several are refused naming them and asking for <project>#<short id>.
func issueMatcher(workspace, ref, daemonUID string, entries []model.AgentEntry, send func(model.Cmd) model.Msg) (func(model.AgentEntry) bool, error) {
	if !bareIssueRef(ref) || model.IsIssueUID(ref) {
		return func(e model.AgentEntry) bool { return e.OnIssue(ref) }, nil
	}
	read, err := askAgentTarget(workspace, ref, send)
	if err != nil {
		return nil, err
	}
	switch {
	case read.NotFound || read.Unreachable:
		binding, err := folderProject(workspace)
		if err != nil {
			return nil, err
		}
		if binding == "" {
			return unboundMatcher(ref, entries)
		}
		qualified := binding + "#" + ref
		if read.Unreachable {
			return func(e model.AgentEntry) bool { return e.IssueRef == qualified }, nil
		}
		match := func(e model.AgentEntry) bool { return e.OnOtherDaemon(daemonUID) && e.IssueRef == qualified }
		if !slices.ContainsFunc(entries, match) {
			return nil, issueNotFoundError{read.Err}
		}
		return match, nil
	case read.Err != nil:
		return nil, read.Err
	}
	uid, qualified := read.Issue.UID, read.Issue.QualifiedID
	return func(e model.AgentEntry) bool {
		if e.OnOtherDaemon(daemonUID) {
			return qualified != "" && e.IssueRef == qualified
		}
		return e.IssueUID == uid
	}, nil
}

// folderProject is the Project the workspace's .kata.toml binds it to, "" for a folder with none. A .kata.toml that cannot be read is
// an error naming the file.
func folderProject(workspace string) (string, error) {
	bound, _, err := data.ResolveBinding(workspace)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return bound, nil
}

// unboundMatcher is the match of a short id in a folder with no Binding, which the daemon cannot resolve: the entries whose ref
// carries the short id, when they are all of one Project; with several Projects it refuses, naming them.
func unboundMatcher(ref string, entries []model.AgentEntry) (func(model.AgentEntry) bool, error) {
	named := func(e model.AgentEntry) bool {
		_, short, _ := strings.Cut(e.IssueRef, "#")
		return short == ref
	}
	var projects []string
	for _, e := range entries {
		if p := issueProject(e.IssueRef); named(e) && !slices.Contains(projects, p) {
			projects = append(projects, p)
		}
	}
	if len(projects) > 1 {
		slices.Sort(projects)
		return nil, fmt.Errorf("%s is the short id of Issues in more than one Project (%s) and this folder is bound to none; name it as <project>#%s", ref, strings.Join(projects, ", "), ref)
	}
	return named, nil
}

func issueProject(issueRef string) string {
	project, _, _ := strings.Cut(issueRef, "#")
	return project
}

// onIssueRef is agents cut to the ones on the Issue ref names (issueMatcher).
func onIssueRef(workspace string, agents []model.IssueAgent, ref, daemonUID string, send func(model.Cmd) model.Msg) ([]model.IssueAgent, error) {
	match, err := issueMatcher(workspace, ref, daemonUID, agentEntries(agents), send)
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
