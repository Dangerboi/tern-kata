package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/model"
)

const startUsage = "usage: tern-kata start <ref> [--background|--split|--tab] [--worktree] [--daemon <name>] [--json] [--as <actor>]"

// placementFlags are the placement flags of `start` and `team start`: they only record themselves, placementOf refuses two of them.
var placementFlags = []tableFlag{
	{"background", false, "start the agent in the hidden session (the default)", func(p *LaunchPlan, _ string) { p.Placements = append(p.Placements, model.AgentBackground) }},
	{"split", false, "split right of this block (TERN_PANE)", func(p *LaunchPlan, _ string) { p.Placements = append(p.Placements, model.AgentSplit) }},
	{"tab", false, "start the agent in a new tab", func(p *LaunchPlan, _ string) { p.Placements = append(p.Placements, model.AgentTab) }},
}

// startFlags is the flag table of `start`: its parser and both completions read it.
var startFlags = slices.Concat(placementFlags, []tableFlag{
	{"worktree", false, "start in the Issue's worktree, making it on the first start", func(p *LaunchPlan, _ string) { p.Worktree = true }},
	{"daemon", true, "a daemon catalog name", func(p *LaunchPlan, v string) { p.Daemon = v }},
	{"json", false, "print the started agent as JSON", func(p *LaunchPlan, _ string) { p.JSON = true }},
	{"as", true, "an actor", func(p *LaunchPlan, v string) { p.fallbackAuthor = v }},
})

// placementOf settles plan.StartPlacement from the placement flags the command line gave: the background when none, an error when
// two. The starter block is the caller's TERN_PANE, kept for --split only: a background or tab start has no starter, so a Pane
// adopts it as it adopts the team drive's children.
func placementOf(plan *LaunchPlan, command, usage string, lookup func(string) (string, bool)) error {
	if len(plan.Placements) > 1 {
		return fmt.Errorf("%s: give one of --background, --split and --tab; %s", command, usage)
	}
	plan.StartPlacement = model.AgentBackground
	if len(plan.Placements) == 1 {
		plan.StartPlacement = plan.Placements[0]
	}
	if block, _ := lookup("TERN_PANE"); plan.StartPlacement == model.AgentSplit {
		plan.PaneBlock = strings.TrimSpace(block)
	}
	return nil
}

// planStart parses `tern-kata start <ref>`: one non-empty ref and at most one placement flag, the background when none is given.
func planStart(args []string, lookup func(string) (string, bool)) (LaunchPlan, error) {
	plan := LaunchPlan{Subcommand: "start"}
	operands, err := scanOperands(args, flagReader("start", args, &plan))
	if err != nil {
		return LaunchPlan{}, fmt.Errorf("%w; %s", err, startUsage)
	}
	if len(operands) != 1 || strings.TrimSpace(operands[0]) == "" {
		return LaunchPlan{}, errors.New(startUsage)
	}
	if err := placementOf(&plan, "start", startUsage, lookup); err != nil {
		return LaunchPlan{}, err
	}
	plan.TargetRef = strings.TrimSpace(operands[0])
	plan.Actor, plan.InboxUser = callerActor(plan.fallbackAuthor, lookup)
	return plan, nil
}

// startRefusal is why `start` cannot go on before anything is sent, "" when it can: --split needs the block it splits beside.
func startRefusal(plan LaunchPlan) string {
	if plan.StartPlacement == model.AgentSplit && plan.PaneBlock == "" {
		return "--split splits beside the block named by TERN_PANE, which is not set: run it from a Tern terminal, or start in the background or a tab"
	}
	return ""
}

// startedJSON is what `start --json` prints: Go field names, one object.
type startedJSON struct {
	Issue     string
	Block     string
	Placement string
	Worktree  string
	Branch    string
	Address   string
	Note      string
}

// runStartCommand is `start` as the dispatcher runs it: the --split refusal first, then --daemon's switch on connection 0 (the
// start's route and Agent record carry that daemon), then runStart. Nothing is sent before a refusal.
func runStartCommand(plan LaunchPlan, workspace string, send func(model.Cmd) model.Msg, out io.Writer) error {
	if reason := startRefusal(plan); reason != "" {
		return subcommandError{errors.New(reason)}
	}
	if plan.Daemon != "" {
		switched, ok := send(model.SwitchDaemon{Workspace: workspace, Name: plan.Daemon}).(model.DaemonSwitched)
		if !ok || switched.Err != nil {
			return subcommandError{fmt.Errorf("daemon %q: %w", plan.Daemon, cmp.Or(switched.Err, errors.New("the switch was not answered")))}
		}
	}
	return runStart(plan, workspace, send, out)
}

// runStart is `start`: it loads the Issue, asks the refusals the Agent card asks, and sends the StartAgent the card sends. The
// Workspace is "" so the gateway takes the checkout from agent.toml or worker.toml whatever the working directory is.
func runStart(plan LaunchPlan, workspace string, send func(model.Cmd) model.Msg, out io.Writer) error {
	target, err := loadAgentTarget(workspace, plan.TargetRef, send)
	if err != nil {
		return subcommandError{err}
	}
	ref := target.Issue.QualifiedID
	if reason := model.StartRefusal(&target.Issue, model.AgentCardNewBackground); reason != "" {
		return subcommandError{errors.New(model.Refused("start", "an agent on "+ref, model.Clause(reason)))}
	}
	actor := verifiedActor(plan.Actor, daemonVerified(workspace, send))
	started, ok := send(model.NewStartAgent(target.Issue, model.AgentStartAsk{Placement: plan.StartPlacement, Worktree: plan.Worktree,
		PaneBlock: plan.PaneBlock, Actor: actor, HostID: target.HostID})).(model.AgentStarted)
	if !ok {
		return subcommandError{errors.New("the start was not answered")}
	}
	if started.Err != nil {
		return subcommandError{errors.New(model.Cannot("start", "an agent on "+ref, started.Err))}
	}
	if plan.JSON {
		line, err := json.Marshal(startedJSON{Issue: ref, Block: started.Entry.Block, Placement: string(plan.StartPlacement), Worktree: started.Entry.Worktree,
			Branch: started.Entry.Branch, Address: started.Entry.Address, Note: started.Note})
		if err != nil {
			return subcommandError{err}
		}
		_, err = fmt.Fprintln(out, string(line))
		return err
	}
	_, err = fmt.Fprintln(out, started.Sentence(cmp.Or(started.IssueRef, ref)))
	return err
}
