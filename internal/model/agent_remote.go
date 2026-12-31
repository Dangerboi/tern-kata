package model

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/program"
)

// RemoteAgent is an agent another host started, as the Agent record on its Issue names it (ADR-0018). It has no relayed state: the
// record is static, and the Pane can only message it or Forget its record.
type RemoteAgent struct {
	AgentRecord
	// Unread is the first line of the message the Issue's metadata holds at the agent's address, which it has not cleared; "".
	Unread string
}

func (r RemoteAgent) Key() string { return AgentRecordKey(r.HostID, r.Block) }

func (r RemoteAgent) HostLabel() string { return cmp.Or(r.Host, r.HostID) }

// remoteAgentsIn reads the records in metadata that another host (a Host id other than hostID) published. With no Host id of
// its own the Pane cannot tell its own records from the others', so it lists none.
func remoteAgentsIn(metadata map[string]any, hostID string) []RemoteAgent {
	if hostID == "" {
		return nil
	}
	var agents []RemoteAgent
	for _, r := range AgentRecords(metadata) {
		if r.HostID != hostID {
			agents = append(agents, RemoteAgent{AgentRecord: r, Unread: unreadMessage(metadata, r.Address)})
		}
	}
	return agents
}

// RemoteHostOn is the label of the host of an agent another host id published on an Issue with this metadata, "" when there is none
// (or hostID is not known).
func RemoteHostOn(metadata map[string]any, hostID string) string {
	if agents := remoteAgentsIn(metadata, hostID); len(agents) > 0 {
		return agents[0].HostLabel()
	}
	return ""
}

// RemoteBranchesOn is the branches that the Agent records published by hosts other than hostID name on an Issue with this metadata;
// none when hostID is not known.
func RemoteBranchesOn(metadata map[string]any, hostID string) []string {
	var branches []string
	for _, r := range remoteAgentsIn(metadata, hostID) {
		if r.Branch != "" {
			branches = append(branches, r.Branch)
		}
	}
	return branches
}

func (m Model) RemoteAgents(issueUID string) []RemoteAgent {
	issue := m.issueByUID(issueUID)
	if issue == nil {
		return nil
	}
	return remoteAgentsIn(issue.Metadata, m.HostID)
}

// RemoteAgentRefusal is why an action only a local agent takes (go to it, interrupt, stop, send to the background) is off for a
// remote one.
func RemoteAgentRefusal(host string) string {
	return fmt.Sprintf("That agent runs on %s; this Pane can only message it or forget it.", host)
}

// remoteMessageRefusal is why a message reaches no remote agent r, "" when it can: its program takes no messages, it has no address, or the sender
// rule refuses (the agent is on another host, so the daemon must verify actors).
func (m Model) remoteMessageRefusal(r RemoteAgent) string {
	switch {
	case r.NoAddress == AgentNoMessages && !r.Runs().Abilities().Has(program.Messages):
		return r.Runs().Missing(program.Messages)
	case r.Address == "":
		return AgentWithoutAddressRefusal
	}
	return MessageSenderRefusal(m.MessageActor(), cmp.Or(r.Actor, AgentAddressActor(r.Address)), r.MessageFrom, true, m.VerifiedSenders)
}

func (m Model) newestRemoteAgentOn(issueUID string, match func(RemoteAgent) bool) (RemoteAgent, bool) {
	var target RemoteAgent
	found := false
	for _, r := range m.RemoteAgents(issueUID) {
		if match(r) && (!found || r.StartedAt.After(target.StartedAt)) {
			target, found = r, true
		}
	}
	return target, found
}

// AgentForgetLocalReason is why Forget is off on a row of this host's own agent.
const AgentForgetLocalReason = "That agent runs on this host; stop it from its own row."

// AddressUsedWords is what an agent's row says when another host's record held its address at start, so it published none.
func AddressUsedWords(host string) string {
	return "not published: " + host + " already uses its address"
}

// RemoteBadgeWords is what an Issue's badge says when only other hosts run agents on it: "agent on <host>", or "agents on N hosts".
func RemoteBadgeWords(remote []RemoteAgent) string {
	var hosts []string
	for _, r := range remote {
		if !slices.Contains(hosts, r.HostID) {
			hosts = append(hosts, r.HostID)
		}
	}
	if len(hosts) == 1 {
		return "agent on " + remote[0].HostLabel()
	}
	return fmt.Sprintf("agents on %d hosts", len(hosts))
}

// ForgetAgentRecord removes the Agent record of an agent on another host from its Issue, and clears any message left at its
// address. It never touches the other host. Actor is the Pane's, for kata's attribution.
type ForgetAgentRecord struct {
	// Connection is the daemon connection the write was asked on; the Gateway does not send it once another daemon is installed.
	Connection int
	Workspace  string
	ProjectID  int64
	UID        string
	Actor      string
	// HostID and Block make the record's key; Address is the agent's address ("" when it had none).
	HostID  string
	Block   string
	Address string
	Host    string
}

func (ForgetAgentRecord) cmd() {}

type AgentRecordForgotten struct {
	Host string
	Err  error
	// Connection is the connection the write was asked on; an answer from an older one is dropped. NotSent says the Gateway never
	// sent it because the Pane had switched daemons since.
	Connection int
	NotSent    bool
}

func (AgentRecordForgotten) msg() {}

func agentRecordForgotten(m Model, msg AgentRecordForgotten) Model {
	if msg.Err != nil {
		return m.fail(Cannot("forget", "the agent on "+msg.Host, msg.Err))
	}
	return m.say("Forgot the agent on " + msg.Host + ".")
}

// ErrNoRemoteScope is why agents on other hosts cannot be listed without an Issue: no KATA_REF and no Project the workspace is
// bound to say where to look.
var ErrNoRemoteScope = errors.New("no Project to look in: give --issue, run it where KATA_REF is set, or run it in a workspace bound to a kata Project")

// LoadRemoteAgents asks for the agents other hosts published (Agent records) that `tern-kata agents` and `tern-kata message` list:
// with Issue, the records on that Issue (any status); without it, on the open Issues of the Project ScopeRef (KATA_REF) names, else
// the Project the workspace is bound to. Records of this host's own id are left out; its agents come from agents.json.
type LoadRemoteAgents struct {
	Workspace string
	Issue     string
	ScopeRef  string
}

func (LoadRemoteAgents) cmd() {}

// RemoteAgentsLoaded answers LoadRemoteAgents with the remote agents, oldest start first within each Issue. NotFound says Issue
// names no Issue, which `message` takes to mean its target was an address; Err is every other failure.
type RemoteAgentsLoaded struct {
	Agents   []IssueAgent
	NotFound bool
	Err      error
}

func (RemoteAgentsLoaded) msg() {}

// RemoteIssueAgent is the agent an Agent record publishes on the Issue with ref, uid and projectID. Its state is unknown: records
// carry none.
func RemoteIssueAgent(r AgentRecord, issueRef, issueUID string, projectID int64) IssueAgent {
	return IssueAgent{
		AgentEntry: AgentEntry{
			IssueRef: issueRef, IssueUID: issueUID, ProjectID: projectID, Block: r.Block, Teammate: r.Name, Address: r.Address,
			StartedAt: r.StartedAt, NoAddress: r.NoAddress, Program: r.Program, MessageFrom: strings.Join(r.MessageFrom, ","), Actor: r.Actor, Branch: r.Branch,
		},
		Host: r.Host, HostID: r.HostID,
	}
}

func (a IssueAgent) Remote() bool { return a.HostID != "" }
