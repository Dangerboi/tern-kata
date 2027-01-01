package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/model"
)

const stopUsage = "usage: tern-kata stop <ref|block> [--hand-off] [--json] [--as <actor>]"

// stopFlags is the flag table of `stop`: its parser and both completions read it.
var stopFlags = []tableFlag{
	{"hand-off", false, "after the stop, hand the Issue to a person as X does", func(p *LaunchPlan, _ string) { p.HandOff = true }},
	{"json", false, "print the stop as JSON", func(p *LaunchPlan, _ string) { p.JSON = true }},
	{"as", true, "an actor", func(p *LaunchPlan, v string) { p.fallbackAuthor = v }},
}

// planStop parses `tern-kata stop <ref|block>`: one non-empty operand, an agent's block or an Issue ref. The actor writes the
// hand-off only.
func planStop(args []string, lookup func(string) (string, bool)) (LaunchPlan, error) {
	plan := LaunchPlan{Subcommand: "stop"}
	operands, err := scanOperands(args, flagReader("stop", args, &plan))
	if err != nil {
		return LaunchPlan{}, fmt.Errorf("%w; %s", err, stopUsage)
	}
	if len(operands) != 1 || strings.TrimSpace(operands[0]) == "" {
		return LaunchPlan{}, errors.New(stopUsage)
	}
	plan.TargetRef = strings.TrimSpace(operands[0])
	plan.Actor, plan.InboxUser = callerActor(plan.fallbackAuthor, lookup)
	return plan, nil
}

// stoppedJSON is what `stop --json` prints: Go field names, one object. Note says why a requested hand-off was not written.
type stoppedJSON struct {
	Issue     string
	Block     string
	Stopped   bool
	HandedOff bool
	Note      string
}

// stopTarget finds the one agent of this host plan.TargetRef names: a block agents.json lists, else an Issue's agent. Exited
// agents count only when no running one is on the Issue, and are refused with the Agent card's words. An Issue with no agent here
// is refused, with the card's reason when another host runs it. ref is how the Issue is named in a refusal; verdict says whose the
// agent is (which daemon it runs on, as against the one this command reaches).
func stopTarget(plan LaunchPlan, workspace string, agents []model.IssueAgent, send func(model.Cmd) model.Msg) (agent model.IssueAgent, ref string, verdict issueRef, err error) {
	refuse := func(ref, reason string) error {
		return subcommandError{errors.New(model.Refused("stop", "an agent on "+ref, model.Clause(reason)))}
	}
	ref = plan.TargetRef
	var found []model.IssueAgent
	if i := slices.IndexFunc(agents, func(a model.IssueAgent) bool { return a.Block == ref }); i >= 0 {
		found = agents[i : i+1]
		verdict = issueRef{reached: plan.ReachedDaemon}
	} else {
		if found, verdict, err = onIssueRef(workspace, agents, ref, plan.ReachedDaemon, send); err != nil {
			return model.IssueAgent{}, "", issueRef{}, subcommandError{errors.New(model.Cannot("stop", "an agent on "+ref, err))}
		}
	}
	if len(found) == 0 {
		loaded, ok := send(model.LoadRemoteAgents{Workspace: workspace, Issue: ref}).(model.RemoteAgentsLoaded)
		switch {
		case !ok:
			return model.IssueAgent{}, "", verdict, subcommandError{errors.New("the agents on other hosts were not read")}
		case loaded.Err != nil:
			return model.IssueAgent{}, "", verdict, subcommandError{errors.New(model.Cannot("stop", "an agent on "+ref, fmt.Errorf("cannot read the agents on other hosts: %w", loaded.Err)))}
		case len(loaded.Agents) > 0:
			return model.IssueAgent{}, ref, verdict, refuse(ref, model.RemoteAgentRefusal(hostName(loaded.Agents[0])))
		}
		return model.IssueAgent{}, ref, verdict, refuse(ref, "no agent runs on it.")
	}
	ref = found[0].IssueRef
	live := slices.DeleteFunc(slices.Clone(found), func(a model.IssueAgent) bool { return a.State == model.AgentExited })
	switch len(live) {
	case 0:
		return model.IssueAgent{}, ref, verdict, refuse(ref, model.AgentCardExitedReason)
	case 1:
		return live[0], ref, verdict, nil
	}
	blocks := make([]string, len(live))
	for i, a := range live {
		blocks[i] = "block " + a.Block
		if a.Teammate != "" {
			blocks[i] += " (" + a.Teammate + ")"
		}
	}
	return model.IssueAgent{}, ref, verdict, refuse(ref, fmt.Sprintf("it has %d agents here: %s; stop one with `tern-kata stop <block>`", len(live), strings.Join(blocks, ", ")))
}

// runStop is `stop`: it finds the agent, sends the StopAgent the Agent card's X sends and, with --hand-off, the HandOffAgent that
// follows it there. agents are every entry of agents.json with its state. Nothing is sent before a refusal.
func runStop(plan LaunchPlan, workspace string, agents []model.IssueAgent, send func(model.Cmd) model.Msg, out io.Writer) error {
	agent, ref, verdict, err := stopTarget(plan, workspace, agents, send)
	if err != nil {
		return err
	}
	// The Gateway holds the hand-off for another daemon's agent for a Pane of that daemon to write; a stop that asked for none must
	// leave nothing held, or that Pane writes a hand-off the caller never wanted.
	hold := plan.HandOff && verdict.held(agent.AgentEntry)
	stopped, ok := send(model.StopAgent{Block: agent.Block, PromptFile: agent.PromptFile, HoldHandOff: hold}).(model.AgentStopped)
	label := model.AgentLabel(agent.AgentEntry)
	switch {
	case !ok:
		return subcommandError{errors.New("the stop was not answered")}
	case stopped.Err != nil:
		return subcommandError{errors.New(model.Cannot("stop", label, stopped.Err))}
	case stopped.Gone:
		return subcommandError{errors.New(model.Refused("stop", label, "it was already gone"))}
	}
	var handedOff bool
	var note string
	var handErr error
	if plan.HandOff {
		handedOff, note, handErr = handOffAfterStop(plan, workspace, agent, hold, verdict.bindingOnly, send)
	}
	if plan.JSON {
		line, err := json.Marshal(stoppedJSON{Issue: ref, Block: agent.Block, Stopped: true, HandedOff: handedOff, Note: note})
		if err != nil {
			return subcommandError{err}
		}
		_, err = fmt.Fprintln(out, string(line))
		return cmpErr(err, handErr)
	}
	text := "Stopped " + label + "."
	switch {
	case handedOff:
		text += " Handed " + ref + " to a human."
	case note != "":
		text += " No hand-off was written: " + note + "."
	}
	_, err = fmt.Fprintln(out, text)
	return cmpErr(err, handErr)
}

// cmpErr is the first of a failed write to out and a failed hand-off, the hand-off as a subcommandError (exit 1).
func cmpErr(write, handOff error) error {
	if write != nil {
		return write
	}
	if handOff != nil {
		return subcommandError{handOff}
	}
	return nil
}

// handOffAfterStop writes what the Pane writes after X: work.attention and its message, and ready-for-agent swapped for ready-for-human
// when the Issue holds it. It writes nothing for an Issue that is not open, an entry that does not name the Issue's Project, or an
// agent of another daemon (the Gateway holds that hand-off for the daemon), nor for a tagged one when no daemon answered the read
// of the ref (bindingOnly); note says why. err is a hand-off that was asked for and failed, after the stop went through.
func handOffAfterStop(plan LaunchPlan, workspace string, agent model.IssueAgent, hold, bindingOnly bool, send func(model.Cmd) model.Msg) (handedOff bool, note string, err error) {
	failed := func(reason error) error {
		return fmt.Errorf("the agent was stopped but no hand-off was written: %w", reason)
	}
	needsDaemon := failed(errors.New("the hand-off needs the daemon, which did not answer, and an agent started before tern-kata tagged its daemon cannot have it held"))
	// unreachable is the read's own failure: only an untagged agent's hand-off is explained by having no tag to hold it for.
	unreachable := func(readErr error) error {
		if agent.DaemonUID == "" {
			return needsDaemon
		}
		return failed(readErr)
	}
	switch {
	case hold && bindingOnly:
		return false, "no daemon answered, so its hand-off is held for the daemon it ran on (" + agent.OnDaemonLine() + ")", nil
	case hold:
		return false, "it ran " + agent.OnDaemonLine() + ", which holds its hand-off for that daemon", nil
	case agent.ProjectID == 0:
		return false, "its entry does not name the Issue's Project (it started with an older tern-kata)", nil
	case bindingOnly:
		return false, "", needsDaemon
	}
	// A block names its agent with no read of the ref, so the daemon's silence shows only here, at the read of the Issue.
	target, loadErr := askAgentTarget(workspace, agent.IssueUID, send)
	switch {
	case loadErr != nil:
		return false, "", failed(loadErr)
	case target.Unreachable:
		return false, "", unreachable(target.Err)
	case target.NotFound:
		return false, "", failed(issueNotFoundError{target.Err})
	case target.Err != nil:
		return false, "", failed(target.Err)
	}
	if target.Issue.Status != "open" {
		return false, "the Issue is closed", nil
	}
	actor := verifiedActor(plan.Actor, daemonVerified(workspace, send))
	handed, ok := send(model.HandOffAgent{Workspace: workspace, ProjectID: agent.ProjectID, UID: agent.IssueUID, Actor: actor,
		Message: model.AgentStopHandOffMessage, SwapLabels: slices.Contains(target.Issue.Labels, "ready-for-agent")}).(model.AgentHandedOff)
	switch {
	case !ok:
		return false, "", failed(errors.New("the write was not answered"))
	case handed.Err != nil:
		return false, "", failed(handed.Err)
	case handed.NotSent:
		return false, "", failed(errors.New("the daemon changed before it was sent"))
	}
	return true, "", nil
}
