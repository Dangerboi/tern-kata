package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/data"
)

const agentSynopsis = "[--as <actor>] [--ref <ref>] [--address-prefix <actor>/<name> [--forward-comments] [--message-from <actor>]... [--coordinator <address> | --coordinating]] [--crunch <run>] [--crunch-worker <run>:<name>] [--env <name>=<value>]... [--forked-from <block>] [--prompt-file <file>] [--home <dir>] [--db <file>] [--schema <name>] [--dsn-file <file>] [--env-file <file>] [--daemon <name> [--socket <address>] [--token-file <file>] [--auth-file <file>] | --server <url> [--token-file <file>] [--auth-file <file>] [--allow-insecure] [--trust-private-network]] -- <command> [args...]"

const agentUsage = "usage: tern-kata agent " + agentSynopsis

// tableFlag is one flag of a subcommand with a flag table (`agent`, `agents`): its parser and the completion scripts read the
// table, so a flag is one row there; the usage synopsis and the help text are prose and name it by hand (a test checks they do).
type tableFlag struct {
	name       string // without its dashes
	takesValue bool
	what       string // the value a flag takes, or what a flag without one does
	set        func(plan *LaunchPlan, value string)
}

var routeFlags = slices.Concat([]tableFlag{
	{"home", true, "a kata home folder", func(p *LaunchPlan, v string) { p.AgentRoute.Home = v }},
	{"db", true, "the Pane's KATA_DB path", func(p *LaunchPlan, v string) { p.AgentRoute.DB = v }},
	{"schema", true, "the Pane's KATA_POSTGRES_SCHEMA", func(p *LaunchPlan, v string) { p.AgentRoute.Schema = v }},
	{"socket", true, "the Unix socket address the Pane's preflight found for the daemon", func(p *LaunchPlan, v string) { p.AgentRoute.Socket = v }},
	{"daemon", true, "a daemon catalog name", func(p *LaunchPlan, v string) { p.AgentRoute.Daemon = v }},
	{"server", true, "a kata server URL", func(p *LaunchPlan, v string) { p.AgentRoute.Server = v }},
	{"auth-file", true, "the Pane's KATA_AUTH_TOKEN_FILE path", func(p *LaunchPlan, v string) { p.AgentRoute.AuthFile = v }},
	{"allow-insecure", false, "reach a server over plain http", func(p *LaunchPlan, _ string) { p.AgentRoute.AllowInsecure = true }},
	{"trust-private-network", false, "trust a server on a private network", func(p *LaunchPlan, _ string) { p.AgentRoute.TrustPrivate = true }},
}, secretFileFlags())

// secretFileFlags are the flags that name the private files the Pane wrote: one row per data.SecretFiles entry.
func secretFileFlags() []tableFlag {
	flags := make([]tableFlag, len(data.SecretFiles))
	for i, s := range data.SecretFiles {
		flags[i] = tableFlag{s.Flag, true, s.What, func(p *LaunchPlan, v string) { *s.File(&p.AgentRoute) = v }}
	}
	return flags
}

var agentFlags = slices.Concat([]tableFlag{
	{"as", true, "an actor", func(p *LaunchPlan, v string) { p.fallbackAuthor = v }},
	{"ref", true, "a qualified Issue ref", func(p *LaunchPlan, v string) { p.AgentRef = v }},
	{"forward-comments", false, "tell the agent of a person's comment on its Issue", func(p *LaunchPlan, _ string) { p.AgentForwardComments = true }},
	{"message-from", true, "an actor whose messages the agent acts on, besides its own (repeatable)", func(p *LaunchPlan, v string) { p.AgentMessageFrom = append(p.AgentMessageFrom, v) }},
	{"coordinator", true, "the Agent address of this child's coordinator", func(p *LaunchPlan, v string) { p.AgentCoordinator = v }},
	{"coordinating", false, "mark this agent as the coordinator of a team", func(p *LaunchPlan, _ string) { p.AgentCoordinating = true }},
	{"crunch", true, "the Issue uid of the Crunch run this agent leads", func(p *LaunchPlan, v string) { p.AgentCrunch = v }},
	{"crunch-worker", true, "<run uid>:<name> of the agent a Crunch run started on an Issue", func(p *LaunchPlan, v string) { p.AgentCrunchWorker = v }},
	{"env", true, "a NAME=value the agent's program needs (repeatable)", func(p *LaunchPlan, v string) { p.AgentEnv = append(p.AgentEnv, v) }},
	{"address-prefix", true, "an Agent address up to its block id", func(p *LaunchPlan, v string) { p.AgentAddressPrefix = v }},
	{"forked-from", true, "the block of the chat Tern forked this one from", func(p *LaunchPlan, v string) { p.AgentForkedFrom = v }},
	{"prompt-file", true, "the agent's prompt file", func(p *LaunchPlan, v string) { p.AgentPromptFile = v }},
}, routeFlags)

func flagNames(table []tableFlag) []string {
	names := make([]string, len(table))
	for i, f := range table {
		names[i] = f.name
	}
	return names
}

func parseTableFlag(table []tableFlag, command, usage string, args []string, i *int, plan *LaunchPlan) (matched bool, err error) {
	arg := args[*i]
	if !strings.HasPrefix(arg, "--") {
		return false, nil
	}
	name, value, hasValue := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
	fi := slices.IndexFunc(table, func(f tableFlag) bool { return f.name == name })
	if fi < 0 {
		return false, nil
	}
	flag := table[fi]
	if !flag.takesValue {
		if hasValue {
			return true, fmt.Errorf("%s: --%s takes no value (got %q); %s", command, name, value, usage)
		}
		flag.set(plan, "")
		return true, nil
	}
	value, err = parseFlagValue(args, i, "--"+name, flag.what, false)
	if err != nil {
		return true, fmt.Errorf("%s: %w; %s", command, err, usage)
	}
	flag.set(plan, value)
	return true, nil
}

func planAgent(args []string) (LaunchPlan, error) {
	end := slices.Index(args, "--")
	if end < 0 {
		return LaunchPlan{}, fmt.Errorf("agent: the command must follow --; %s", agentUsage)
	}
	plan := LaunchPlan{Subcommand: "agent", Operands: args[end+1:]}
	for i := 1; i < end; i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "--") {
			return LaunchPlan{}, fmt.Errorf("agent: unexpected argument %s; %s", arg, agentUsage)
		}
		matched, err := parseTableFlag(agentFlags, "agent", agentUsage, args[:end], &i, &plan)
		if err != nil {
			return LaunchPlan{}, err
		}
		if !matched {
			return LaunchPlan{}, fmt.Errorf("agent: unknown flag %s", arg)
		}
	}
	if len(plan.Operands) == 0 {
		return LaunchPlan{}, fmt.Errorf("agent: no command after --; %s", agentUsage)
	}
	if route := plan.AgentRoute; route.Daemon != "" && (route.Server != "" || route.AllowInsecure || route.TrustPrivate) {
		return LaunchPlan{}, fmt.Errorf("agent: --daemon takes its server and credential from the catalog entry, so it excludes --server, --allow-insecure and --trust-private-network; %s", agentUsage)
	}
	if route := plan.AgentRoute; route.Socket != "" && route.Daemon == "" {
		return LaunchPlan{}, fmt.Errorf("agent: --socket needs --daemon, the local catalog entry the socket belongs to; %s", agentUsage)
	}
	for _, pair := range plan.AgentEnv {
		if name, _, ok := strings.Cut(pair, "="); !ok || name == "" {
			return LaunchPlan{}, fmt.Errorf("agent: --env needs <name>=<value>, got %q; %s", pair, agentUsage)
		}
	}
	if plan.AgentAddressPrefix == "" {
		for _, f := range []struct {
			flag string
			set  bool
		}{{"--forward-comments", plan.AgentForwardComments}, {"--message-from", len(plan.AgentMessageFrom) > 0}, {"--coordinator", plan.AgentCoordinator != ""}, {"--coordinating", plan.AgentCoordinating}} {
			if f.set {
				return LaunchPlan{}, fmt.Errorf("agent: %s needs --address-prefix; %s", f.flag, agentUsage)
			}
		}
	}
	plan.Actor = plan.fallbackAuthor
	return plan, nil
}
