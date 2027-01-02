package main

import (
	"fmt"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/model"
)

// gitUserNameKey is the lookup key under which main supplies `git config user.name`; the launch module never execs.
const gitUserNameKey = "git config user.name"

type LaunchPlan struct {
	IssueRef string
	// ReachedDaemon asks the instance uid of the daemon `stop`, `message` and `team` reach, for the refs and targets that no read of
	// the Issue answers (a short id's read carries it); "" is unknown, which counts as every agent's and team's daemon. It connects
	// once, when first asked.
	ReachedDaemon func() string
	// Daemon is `--daemon NAME` of `message` and `team`: the catalog daemon they reach instead of the default one.
	Daemon string
	// Pending is what agents.json keeps for daemons, which `agents` lists per daemon.
	Pending model.PendingWrites
	// StartPage is the Page or Collection the Pane opens on (model.Start.Page); only a serve client sets it.
	StartPage string
	Actor     string
	// InboxUser is KATA_INBOX_USER, trimmed: the address the Attention Page reads when not blank, else the actor's.
	InboxUser    string
	Version      string
	VersionJSON  bool // --json beside --version
	Help         bool
	FallbackArgs []string
	// TUIArgs are the arguments only `kata tui` takes (FallbackArgs without the --issue translation); inside Tern nothing reads
	// them, so main refuses them there instead of dropping them unseen.
	TUIArgs []string
	// Env are the NAME=VALUE pairs of the Pane's --env options (only the daemon route's variables): main sets them in the Pane's
	// environment before anything reads it. kata tui never sees them.
	Env        []string
	Subcommand string
	// Placements are the placement flags `start` was given; StartPlacement is the one it uses (the background when none), Worktree is
	// `start --worktree`, and PaneBlock the starter block of a --split start: the caller's TERN_PANE.
	Placements     []model.AgentPlacement
	StartPlacement model.AgentPlacement
	Worktree       bool
	PaneBlock      string
	// TeamVerb is `team start`, `team pause` or `team resume`, "" for the read; TeamLimit and NoWorktrees are `team start`'s --limit
	// (1 to 8, default 2) and --no-worktrees. Its placement is StartPlacement and its starter block PaneBlock, as `start`'s.
	TeamVerb    string
	TeamLimit   int
	NoWorktrees bool
	limitRaw    string
	// HandOff is `stop --hand-off`.
	HandOff bool
	// TargetRef is the Issue as recur and run take it (what `kata show` takes: a short id, <project>#<short id> or a ULID),
	// unlike IssueRef; Operands are the arguments after it.
	TargetRef  string
	Operands   []string
	RecurFlags map[string]string
	Stop       bool
	// Drive is `team drive`: one headless drive of the teams (see runTeamDrive); TargetRef is empty.
	Drive bool
	// HostLoadedAt is when the host half that ran `team drive` was loaded (HostLoadedEnv); zero without it.
	HostLoadedAt time.Time
	// Takeover is `worker --takeover`: claim the served Projects' leases even from another live worker.
	Takeover  bool
	Now       bool
	JSON      bool
	ViewFlags map[string]string
	Replace   bool
	InitFlags map[string]string
	// ReportFlags are `worker report --status` and `--summary`.
	ReportFlags map[string]string
	// Force and Pause are `update --force` and `update --pause`. Preflight is `update --preflight`, the check one release
	// runs of another, and PreflightText its `--text` form for the install scripts; neither is for people, so usage and
	// completion leave them out.
	Force, Pause, Preflight, PreflightText bool
	// MessageText is `message -m`: the text to send. Teammate is the sender's KATA_TEAMMATE, which the slot carries so the receiving
	// agent knows a peer wrote it; empty when a person sends. `agents --issue` and `message`'s address or ref are TargetRef.
	MessageText string
	Teammate    string
	// ScopeRef is the sender's KATA_REF, the Issue whose Project `agents` and `message` look in for agents on other hosts.
	ScopeRef  string
	MessageRe string
	AgentRef  string
	// AgentAddressPrefix is `agent --address-prefix`: the agent's Agent address up to its block id, <actor>/<name>. The wrapper sets
	// KATA_INBOX_USER to the address with the block id from TERN_PANE, and KATA_OMP_LIVE_INBOX=0; empty leaves both out.
	AgentAddressPrefix string
	// AgentForwardComments is `agent --forward-comments`: the wrapper sets TERN_KATA_FORWARD_COMMENTS=1, which turns on the omp
	// extension's delivery of a person's comment on the agent's Issue; it is read only with an address prefix.
	AgentForwardComments bool
	// AgentMessageFrom is every `agent --message-from`: the actors, besides the agent's own, whose messages it acts on. The wrapper sets
	// TERN_KATA_MESSAGE_FROM to them, comma-separated; it is read only with an address prefix.
	AgentMessageFrom []string
	// AgentVerifiedSenders is what the wrapper found on the agent's route at start: the daemon verifies the actor of every write
	// (data.VerifiedAuthKind). It sets TERN_KATA_VERIFIED_SENDERS=1, and is only asked for with --message-from.
	AgentVerifiedSenders bool
	// AgentCoordinator is `agent --coordinator`: the Agent address of the coordinator of this child's team, which the wrapper sets as
	// TERN_KATA_COORDINATOR; AgentCoordinating is `agent --coordinating`, which sets TERN_KATA_COORDINATING=1 for the coordinator itself.
	// Both are read only with an address prefix, and an inherited value of either variable is dropped then.
	AgentCoordinator  string
	AgentCoordinating bool
	// AgentCrunch is `agent --crunch`: the Issue uid of the Crunch run this agent leads, "" for every other agent.
	AgentCrunch string
	// AgentCrunchWorker is `agent --crunch-worker`: `<run uid>:<name>` of the agent a Crunch run started on an Issue, "" for every
	// other agent.
	AgentCrunchWorker string
	// AgentEnv is every `agent --env`: the NAME=value pairs the agent's program needs.
	AgentEnv []string
	// AgentForkedFrom is `agent --forked-from`: the block of the chat Tern forked this one from, which the host half's reopen hook
	// adds to a fork's line. The wrapper then reads its own copies of the Pane's secret files (data.AgentRoute.Forked).
	AgentForkedFrom string
	// AgentPromptFile is `agent --prompt-file`: the agent's prompt file, which the host half's reopen hook names where it drops a
	// reopened chat's `@<prompt>` word. The wrapper names it to the omp extension in ompext.PromptFileEnv.
	AgentPromptFile string
	// Found, set for an agent whose line can be run again, records that the program to run was found.
	Found      func()
	AgentRoute data.AgentRoute
	// Crunch is what a `crunch` command line says, Lead what a `crunch-lead` one does.
	Crunch         crunchArgs
	Lead           crunchLeadArgs
	fallbackAuthor string
}

// version is the release build's version, set with -ldflags "-X main.version=...".
var version string

var pseudoVersion = regexp.MustCompile(`[-.][0-9]{14}-[0-9a-f]{12}(\+.*)?$`)

func resolveVersion(linker string, buildInfo func() (*debug.BuildInfo, bool)) string {
	if linker != "" {
		return linker
	}
	if info, ok := buildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" && !pseudoVersion.MatchString(info.Main.Version) {
		return info.Main.Version
	}
	return "dev"
}

func buildVersion() string { return resolveVersion(version, debug.ReadBuildInfo) }

// usageError is a command line tern-kata refuses before doing anything: main exits 2, the Unix status for bad usage.
type usageError struct{ error }

func (e usageError) Unwrap() error { return e.error }

var subcommands = []string{"migrate-attachments", "recur", "run", "views", "worker", "update", "agent", "agents", "team", "crunch", "crunch-lead", "message", "start", "stop", "worktree", "snapshot", "completion"}

var completionShells = []string{"bash", "zsh", "fish"}

// PlanLaunch parses args (without the program name). --version before a lone -- wins over everything else, then --help or -h
// before it. Unknown arguments are kept for `kata tui`. Every refusal is a usageError.
// The actor is the first non-empty of --as, KATA_AUTHOR, USER, the gitUserNameKey lookup, then "anonymous".
func PlanLaunch(args []string, lookup func(string) (string, bool), version string) (LaunchPlan, error) {
	plan, err := planLaunch(args, lookup, version)
	if err != nil {
		return LaunchPlan{}, usageError{err}
	}
	return plan, nil
}

func flagReader(sub string, args []string, plan *LaunchPlan) func(i *int) error {
	return func(i *int) error {
		matched, err := subcommandFlag(sub, args, i, plan)
		if err == nil && !matched {
			err = fmt.Errorf("%s: unknown flag %s", sub, args[*i])
		}
		return err
	}
}

// subcommandFlag reads the flag at args[*i] that subcommand sub takes, as the planners and scanFlags both read it: it records
// into plan and moves *i past a separate value; matched is false for any other argument. --as is the flag of every subcommand
// that writes as an actor and has no flag table of its own.
func subcommandFlag(sub string, args []string, i *int, plan *LaunchPlan) (matched bool, err error) {
	switch arg := args[*i]; {
	case sub == "update" && arg == "--force":
		plan.Force = true
		return true, nil
	case sub == "update" && arg == "--pause":
		plan.Pause = true
		return true, nil
	case sub == "update" && arg == "--preflight":
		plan.Preflight = true
		return true, nil
	case sub == "update" && arg == "--text":
		plan.PreflightText = true
		return true, nil
	case sub == "worker" && arg == "--takeover":
		plan.Takeover = true
		return true, nil
	case sub == "worker" && arg == "--now":
		plan.Now = true
		return true, nil
	case sub == "crunch-lead" && parseCrunchLeadText(args, i, plan):
		return true, nil
	case (sub == "worker" || sub == "views" || sub == "snapshot" || sub == "crunch" || sub == "crunch-lead") && arg == "--json":
		plan.JSON = true
		return true, nil
	case sub == "views" && arg == "--replace":
		plan.Replace = true
		return true, nil
	}
	switch sub {
	case "worker":
		if matched, err = parseInitFlag(args, i, plan); !matched && err == nil {
			matched, err = parseNamedFlag(args, i, reportFlagNames, &plan.ReportFlags, false)
		}
	case "recur":
		matched, err = parseRecurFlag(args, i, plan)
	case "views":
		matched, err = parseViewFlag(args, i, plan)
	case "agent":
		matched, err = parseTableFlag(agentFlags, "agent", agentUsage, args, i, plan)
	case "agents":
		matched, err = parseTableFlag(agentsFlags, "agents", agentsUsage, args, i, plan)
	case "start":
		matched, err = parseTableFlag(startFlags, "start", startUsage, args, i, plan)
	case "stop":
		matched, err = parseTableFlag(stopFlags, "stop", stopUsage, args, i, plan)
	case "worktree":
		matched, err = parseTableFlag(worktreeFlags, "worktree", worktreeUsage, args, i, plan)
	case "team":
		matched, err = parseTableFlag(teamFlags, "team", teamUsage, args, i, plan)
	case "crunch":
		matched, err = parseTableFlag(crunchFlags, "crunch", crunchUsage, args, i, plan)
	case "crunch-lead":
		matched, err = parseTableFlag(crunchLeadFlags, "crunch-lead", crunchLeadUsage, args, i, plan)
	}
	if matched || err != nil || sub == "completion" || sub == "update" || sub == "team" || sub == "crunch" || sub == "crunch-lead" || sub == "run" || sub == "worktree" || sub == "snapshot" {
		return matched, err // these write as no actor, or read their own --as
	}
	actor, matched, err := parseAs(args, i)
	if matched {
		plan.fallbackAuthor = actor
	}
	return matched, err
}

// scanFlags reports whether flag appears in flags at a flag position, not as the value of a flag. Inside a subcommand it runs the
// subcommand's own flag parsers to find those values (so `worker init --command -h` is judged by --command), and stops at the
// first flag the subcommand does not know (--issue there), so the unknown-flag error wins over a later -h. At the top level it
// skips the value --as or --issue takes (a separate value not starting with --), so `--as -h` is judged by --as.
func scanFlags(flags []string, flag string) bool {
	subcommand := ""
	if len(flags) > 0 && slices.Contains(subcommands, flags[0]) {
		subcommand = flags[0]
	}
	var scratch LaunchPlan // the parsers record into it; only the position they stop at matters
	for i := 0; i < len(flags); i++ {
		arg := flags[i]
		if subcommand == "message" && arg == "-m" { // the text after it is no flag, whatever it starts with
			i++
			continue
		}
		if subcommand == "message" && arg == "--re" && i+1 < len(flags) && !strings.HasPrefix(flags[i+1], "--") {
			i++ // the value; the loop step moves past it
			continue
		}
		if arg == flag {
			return true
		}
		if subcommand == "" {
			if (arg == "--as" || arg == "--issue" || arg == "--env") && i+1 < len(flags) && !strings.HasPrefix(flags[i+1], "--") {
				i++
			}
			continue
		}
		if i == 0 || !strings.HasPrefix(arg, "--") || arg == "--help" || arg == "--version" {
			continue
		}
		if matched, _ := subcommandFlag(subcommand, flags, &i, &scratch); !matched {
			return false // unknown flag: planSubcommand refuses it
		}
	}
	return false
}

func planLaunch(args []string, lookup func(string) (string, bool), version string) (LaunchPlan, error) {
	flags := args
	if end := slices.Index(args, "--"); end >= 0 {
		flags = args[:end] // after a lone --, --help and --version are refs, not flags
	}
	if scanFlags(flags, "--version") {
		return LaunchPlan{Version: version, VersionJSON: !slices.Contains(subcommands, flags[0]) && scanFlags(flags, "--json")}, nil
	}
	if scanFlags(flags, "--help") || scanFlags(flags, "-h") {
		return LaunchPlan{Help: true}, nil
	}
	if len(args) > 0 && slices.Contains(subcommands, args[0]) {
		return planSubcommand(args, lookup)
	}
	var plan LaunchPlan
	plan.FallbackArgs = make([]string, 0, len(args))
	issueSet := false
	for i := 0; i < len(args); i++ { //nolint:intrange // parseAs and parseFlagValue move i past a flag's value through &i
		arg := args[i]
		if arg == "--" { // flags end here: the rest is kata tui's, or a name
			plan.TUIArgs = append(plan.TUIArgs, args[i:]...)
			break
		}
		if actor, matched, err := parseAs(args, &i); err != nil {
			return LaunchPlan{}, err
		} else if matched {
			plan.fallbackAuthor = actor
		} else if arg == "--env" || strings.HasPrefix(arg, "--env=") {
			pair, err := parseEnvFlag(args, &i)
			if err != nil {
				return LaunchPlan{}, err
			}
			plan.Env = append(plan.Env, pair)
		} else if arg == "--issue" || strings.HasPrefix(arg, "--issue=") {
			// An empty value is allowed through so ParseIssueRef names it in its own error.
			value, err := parseFlagValue(args, &i, "--issue", "<project>/<short_id>", true)
			if err != nil {
				return LaunchPlan{}, err
			}
			issueSet, plan.IssueRef = true, value
		} else {
			plan.TUIArgs = append(plan.TUIArgs, arg)
		}
	}
	words := barePositionals(plan.TUIArgs)
	if len(words) > 1 {
		// kata tui takes at most one positional, the ref, so these cannot be its arguments.
		return LaunchPlan{}, fmt.Errorf("unexpected arguments: %s", strings.Join(words[1:], " "))
	}
	if len(words) == 1 && !issueSet && !isKataIssueRef(words[0]) {
		// kata tui reads its one positional as an issue ref and fails late on anything else; refuse it here.
		return LaunchPlan{}, fmt.Errorf("unexpected argument %q: kata tui takes an issue ref", words[0])
	}
	plan.FallbackArgs = append(plan.FallbackArgs, plan.TUIArgs...)
	if issueSet {
		project, shortID, err := model.ParseIssueRef(plan.IssueRef)
		if err != nil {
			return LaunchPlan{}, err
		}
		// kata tui takes one positional: the ref, so a name after -- would be a second.
		dash := slices.Index(plan.FallbackArgs, "--")
		if dash >= 0 && dash < len(plan.FallbackArgs)-1 || len(words) > 0 {
			return LaunchPlan{}, fmt.Errorf("--issue cannot be combined with another argument for kata tui")
		}
		translated := []string{"--project", project, project + "#" + shortID}
		if dash < 0 {
			dash = len(plan.FallbackArgs)
		}
		plan.FallbackArgs = slices.Insert(plan.FallbackArgs, dash, translated...)
	}
	plan.Actor = resolveActor(plan.fallbackAuthor, lookup)
	if inbox, ok := lookup("KATA_INBOX_USER"); ok {
		plan.InboxUser = strings.TrimSpace(inbox)
	}
	return plan, nil
}

// kataIssueRef and kataUID are the shapes kata tui accepts as its positional (kata's own parser is internal to kata): a
// short id of 4 to 26 lowercase Crockford characters, optionally behind "<project>#", or a 26-character UID.
var (
	kataIssueRef = regexp.MustCompile(`^(.+#)?[0-9a-hjkmnp-tv-z]{4,26}$`)
	kataUID      = regexp.MustCompile(`(?i)^[0-9A-HJKMNP-TV-Z]{26}$`)
)

func isKataIssueRef(word string) bool {
	return kataIssueRef.MatchString(word) || kataUID.MatchString(word)
}

// barePositionals returns the words before a lone -- that kata tui would read as positionals: a bare word is a positional
// unless the flag before it may take it as a value (kata tui's flags are unknown here).
func barePositionals(tuiArgs []string) []string {
	var words []string
	for j, arg := range tuiArgs {
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") && (j == 0 || !strings.HasPrefix(tuiArgs[j-1], "-")) {
			words = append(words, arg)
		}
	}
	return words
}

// parseEnvFlag reads one `--env NAME=VALUE` and returns the pair; a name outside data.PaneEnvNames is refused.
func parseEnvFlag(args []string, i *int) (string, error) {
	pair, err := parseFlagValue(args, i, "--env", "NAME=VALUE", false)
	if err != nil {
		return "", err
	}
	name, _, found := strings.Cut(pair, "=")
	if !found {
		return "", fmt.Errorf("--env requires NAME=VALUE")
	}
	if !slices.Contains(data.PaneEnvNames, name) {
		return "", fmt.Errorf("--env: %s is not a variable the Pane carries (%s)", name, strings.Join(data.PaneEnvNames, ", "))
	}
	return pair, nil
}

// An explicitly empty actor is refused.
func parseAs(args []string, i *int) (actor string, matched bool, err error) {
	if name, _, _ := strings.Cut(args[*i], "="); name != "--as" {
		return "", false, nil
	}
	actor, err = parseFlagValue(args, i, "--as", "an actor", false)
	return actor, true, err
}

// parseFlagValue reads the value of flag, as `flag value` or `flag=value`, from args[*i], moving *i past a separate value; every
// flag of every subcommand goes through it. A missing value, or a separate one that starts with "--" (--flag=--x passes it), is
// refused as missing, leaving *i on flag so the caller judges that word on its own; what names the value in that refusal. An
// explicitly empty value is refused unless allowEmpty.
func parseFlagValue(args []string, i *int, flag, what string, allowEmpty bool) (string, error) {
	value, ok := strings.CutPrefix(args[*i], flag+"=")
	if !ok {
		if *i+1 == len(args) || strings.HasPrefix(args[*i+1], "--") {
			return "", fmt.Errorf("%s requires %s", flag, what)
		}
		*i++
		value = args[*i]
	}
	if value == "" && !allowEmpty {
		return "", fmt.Errorf("%s must be non-empty", flag)
	}
	return value, nil
}

func resolveActor(flag string, lookup func(string) (string, bool)) string {
	actor := flag
	for _, key := range []string{"KATA_AUTHOR", "USER", gitUserNameKey} {
		if actor != "" {
			break
		}
		if value, ok := lookup(key); ok {
			actor = value
		}
	}
	if actor == "" {
		actor = "anonymous"
	}
	return actor
}

// planSubcommand parses the subcommands (args[0] is the subcommand). --as may stand anywhere; a lone -- ends the flags, so a
// ref may be named like one, even --help.
func planSubcommand(args []string, lookup func(string) (string, bool)) (LaunchPlan, error) {
	switch args[0] {
	case "agent":
		return planAgent(args)
	case "agents":
		return planAgents(args, lookup)
	case "team":
		return planTeam(args, lookup)
	case "crunch":
		return planCrunch(args, lookup)
	case "crunch-lead":
		return planCrunchLead(args, lookup)
	case "message":
		return planMessage(args, lookup)
	case "start":
		return planStart(args, lookup)
	case "stop":
		return planStop(args, lookup)
	case "worktree":
		return planWorktree(args)
	}
	plan := LaunchPlan{Subcommand: args[0]}
	operands, err := scanOperands(args, flagReader(plan.Subcommand, args, &plan))
	if err != nil {
		return LaunchPlan{}, err
	}
	switch hcErr := workerHCFormError(plan, operands); {
	case plan.Subcommand == "migrate-attachments" && len(operands) != 0:
		return LaunchPlan{}, fmt.Errorf("usage: tern-kata migrate-attachments [--as <actor>]")
	case plan.Subcommand == "recur" && len(operands) != 1:
		return LaunchPlan{}, fmt.Errorf("usage: tern-kata recur <ref> [--frequency daily|weekly|monthly|yearly ... | --rule <rrule> | --stop]")
	case plan.Stop && len(plan.RecurFlags) > 0:
		return LaunchPlan{}, fmt.Errorf("recur: --stop takes no schedule flags")
	case plan.Subcommand == "run" && len(operands) != 1:
		return LaunchPlan{}, fmt.Errorf("usage: tern-kata run <job-uid>")
	case hcErr != nil:
		return LaunchPlan{}, hcErr
	case plan.Subcommand == "worker" && !isHCExecForm(operands) && !settlesHeldRun(operands, plan.Takeover) && !(len(operands) == 2 && operands[0] == "service") && (len(operands) > 1 || len(operands) == 1 && (!slices.Contains(workerForms, operands[0]) || slices.Contains(heldRunForms, operands[0]))):
		return LaunchPlan{}, fmt.Errorf("usage: tern-kata worker [--takeover] | tern-kata worker init | tern-kata worker add | tern-kata worker edit | tern-kata worker upgrade | tern-kata worker status [--json] | tern-kata worker stop [--now] | tern-kata worker supervised | tern-kata worker doctor | tern-kata worker service install|uninstall|status | tern-kata worker resume <run-uid> | tern-kata worker abandon <run-uid> | %s", strings.TrimPrefix(reportUsage, "usage: "))
	case plan.Subcommand == "worker" && plan.Now && !slices.Equal(operands, []string{"stop"}):
		return LaunchPlan{}, fmt.Errorf("worker: --now applies to `tern-kata worker stop` only")
	case len(plan.InitFlags) > 0 && !slices.Equal(operands, []string{"init"}):
		return LaunchPlan{}, fmt.Errorf("worker: --executor, --actor, --command, --model and --thinking apply to `tern-kata worker init` only")
	case plan.Subcommand == "worker" && plan.JSON && !slices.Equal(operands, []string{"status"}):
		return LaunchPlan{}, fmt.Errorf("worker: --json applies to `tern-kata worker status` only")
	case plan.Subcommand == "worker" && len(operands) >= 1 && plan.Takeover:
		return LaunchPlan{}, fmt.Errorf("worker: --takeover applies to `tern-kata worker` only")
	case plan.Subcommand == "snapshot" && !plan.JSON:
		return LaunchPlan{}, fmt.Errorf("usage: tern-kata snapshot --json [<folder>...]")
	case plan.Subcommand == "views" && !validViewsForm(operands):
		return LaunchPlan{}, fmt.Errorf("usage: tern-kata views | tern-kata views show <name> [--json] | tern-kata views add <name> [--base <collection>|project:<name>] [--project <name>] [--status open|closed|all] [--owner <actor>|@me] [--label <label>] [--relationship <kind>] [--search <text>] [--replace] | tern-kata views rm <name>")
	case plan.Subcommand == "views" && plan.JSON && !(len(operands) > 0 && operands[0] == "show"):
		return LaunchPlan{}, fmt.Errorf("views: --json applies to `tern-kata views show` only")
	case plan.Subcommand == "views" && (plan.Replace || len(plan.ViewFlags) > 0) && !(len(operands) > 0 && operands[0] == "add"):
		return LaunchPlan{}, fmt.Errorf("views: --base, --project, --status, --owner, --label, --relationship, --search and --replace apply to `tern-kata views add` only")
	case plan.fallbackAuthor != "" && !readsActor(plan.Subcommand, operands):
		return LaunchPlan{}, fmt.Errorf("%s: --as applies to %s only", plan.Subcommand, asForms[plan.Subcommand])
	case plan.Subcommand == "update" && len(operands) > 0:
		return LaunchPlan{}, fmt.Errorf("usage: tern-kata update [--force] [--pause]")
	case plan.Subcommand == "update" && plan.PreflightText && !plan.Preflight:
		return LaunchPlan{}, fmt.Errorf("update: --text applies to `tern-kata update --preflight` only")
	case plan.Subcommand == "completion" && (len(operands) != 1 || !slices.Contains(completionShells, operands[0])):
		return LaunchPlan{}, fmt.Errorf("usage: tern-kata completion bash|zsh|fish")
	}
	plan.Actor = resolveActor(plan.fallbackAuthor, lookup)
	if plan.Subcommand == "worker" || plan.Subcommand == "completion" || plan.Subcommand == "views" || plan.Subcommand == "update" || plan.Subcommand == "migrate-attachments" || plan.Subcommand == "snapshot" {
		plan.Operands = operands
		return plan, nil
	}
	plan.TargetRef, plan.Operands = operands[0], operands[1:]
	return plan, nil
}

func scanOperands(args []string, onFlag func(i *int) error) ([]string, error) {
	var operands []string
	flagsEnded := false
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if flagsEnded || !strings.HasPrefix(arg, "--") {
			operands = append(operands, arg)
			continue
		}
		if arg == "--" {
			flagsEnded = true
			continue
		}
		if err := onFlag(&i); err != nil {
			return nil, err
		}
	}
	return operands, nil
}

func validViewsForm(operands []string) bool {
	return len(operands) == 0 || len(operands) == 2 && slices.Contains(viewsForms, operands[0])
}

var viewFlagNames = []string{"base", "project", "status", "owner", "label", "relationship", "search"}

func parseViewFlag(args []string, i *int, plan *LaunchPlan) (matched bool, err error) {
	return parseNamedFlag(args, i, viewFlagNames, &plan.ViewFlags, true)
}

// parseNamedFlag reads one of names as --name value or --name=value at args[*i], moving *i past a separate value, and records
// it in *given; matched is false for any other argument. A flag may be given once. An empty value is refused unless allowEmpty.
func parseNamedFlag(args []string, i *int, names []string, given *map[string]string, allowEmpty bool) (matched bool, err error) {
	name, _, _ := strings.Cut(strings.TrimPrefix(args[*i], "--"), "=")
	if !strings.HasPrefix(args[*i], "--") || !slices.Contains(names, name) {
		return false, nil
	}
	value, err := parseFlagValue(args, i, "--"+name, "a value", allowEmpty)
	if err != nil {
		return true, err
	}
	if _, twice := (*given)[name]; twice {
		return true, fmt.Errorf("--%s given twice", name)
	}
	if *given == nil {
		*given = map[string]string{}
	}
	(*given)[name] = value
	return true, nil
}

// asForms names, for each subcommand with forms that ignore the actor, the forms that read it.
var asForms = map[string]string{
	"views":  "`tern-kata views show`",
	"worker": "`tern-kata worker` (foreground), init, doctor, resume and abandon",
}

// readsActor reports whether the form of sub named by operands reads the --as actor: every other subcommand either does or
// refuses --as in its own parser.
func readsActor(sub string, operands []string) bool {
	switch sub {
	case "views":
		return len(operands) > 0 && operands[0] == "show"
	case "worker":
		return len(operands) == 0 || slices.Contains([]string{"init", "doctor", "resume", "abandon"}, operands[0])
	}
	return true
}

var heldRunForms = []string{"resume", "abandon"}

func settlesHeldRun(operands []string, takeover bool) bool {
	return len(operands) == 2 && slices.Contains(heldRunForms, operands[0]) && !takeover
}

var initFlagNames = []string{"executor", "actor", "command", "model", "thinking"}

func parseInitFlag(args []string, i *int, plan *LaunchPlan) (matched bool, err error) {
	return parseNamedFlag(args, i, initFlagNames, &plan.InitFlags, false)
}

func parseRecurFlag(args []string, i *int, plan *LaunchPlan) (matched bool, err error) {
	if args[*i] == "--stop" {
		plan.Stop = true
		return true, nil
	}
	return parseNamedFlag(args, i, model.RecurFlagNames, &plan.RecurFlags, true)
}

const usageTemplate = `tern-kata: browse and edit kata Issues in a native Tern Pane.

Usage:
  tern-kata [--issue <project>/<short_id>] [--as <actor>] [--env NAME=VALUE]... [kata tui args...]
  tern-kata migrate-attachments [--as <actor>]
  tern-kata recur <ref> [--frequency daily|weekly|monthly|yearly [--every N] [--on mon,thu]
                   [--day 15|last|"2nd tue"] [--month 1-12] [--until DATE | --count N]
                   | --rule <rrule>] [--start DATE] [--zone <iana>] [--stop] [--as <actor>]
  tern-kata run <job-uid>
  tern-kata views
  tern-kata views show <name> [--json] [--as <actor>]
  tern-kata views add <name> [--base <collection>|project:<name>] [--project <name>]
                   [--status open|closed|all] [--owner <actor>|@me] [--label <label>]
                   [--relationship <kind>] [--search <text>] [--replace]
  tern-kata views rm <name>
  tern-kata worker [--takeover] [--as <actor>]
  tern-kata worker init [--executor <name>] [--actor <actor>] [--command <cmd>]
                        [--model <model>] [--thinking <level>] [--as <actor>]
  tern-kata worker add
  tern-kata worker edit
  tern-kata worker upgrade
  tern-kata worker status [--json]
  tern-kata worker stop [--now]
  tern-kata worker supervised
  tern-kata worker doctor [--as <actor>]
  tern-kata worker service install|uninstall|status
  tern-kata worker resume <run-uid> [--as <actor>]
  tern-kata worker resume <job-uid>
  tern-kata worker abandon <run-uid> [--as <actor>]
  tern-kata worker report --status succeeded|failed|needs-human --summary <text|->
  tern-kata snapshot --json [<folder>...]
  tern-kata update [--force] [--pause]
  tern-kata agents [--issue <ref>]
  tern-kata team <ref> [--json] [--daemon <name>]
  tern-kata team start <ref> [--limit <1-8>] [--no-worktrees] [--background|--split|--tab] [--json] [--daemon <name>] [--as <actor>]
  tern-kata team pause <ref> [--json] [--daemon <name>]
  tern-kata team resume <ref> [--json] [--daemon <name>]
  tern-kata team drive [--daemon <name>]
  tern-kata crunch pause|stop [--project <name>]
  tern-kata crunch status [--project <name>] [--json]
  tern-kata crunch [--project <name>] [--label <label>] [--priority <P0-P4>] [--all] [--limit <n>] [--parallel <n>] [--verify] [--pr] [--merge] [--full-agents] [--split|--tab|--background] [--dry-run]
  tern-kata crunch-lead state|next [--json]
  tern-kata crunch-lead prepared <ref> --files <a,b> --design-file <file> [--hold <q,q>]
  tern-kata crunch-lead question <ref> --file <q.json> [--replaces <id>]
  tern-kata crunch-lead hold <ref> --for <q,q>
  tern-kata crunch-lead asked
  tern-kata crunch-lead answer <id> --text <text>|--recommended
  tern-kata crunch-lead start <ref> [--closes agent|run] [--confirmer <name>] [--again] [--brief-file <file>]
  tern-kata crunch-lead finish <ref> [--commit <sha>] [--test <command>]...
  tern-kata crunch-lead pr <ref> --title <title> --body-file <file>
  tern-kata crunch-lead fail <ref> --reason <word> --message <text>
  tern-kata crunch-lead hand-over <ref> --message <text>
  tern-kata crunch-lead provider-error --status <n> --message <text> [--agent <name>]
  tern-kata crunch-lead recover <ref>
  tern-kata crunch-lead activity --agent <name> [--running]
  tern-kata crunch-lead waiting [--over] [--form]
  tern-kata crunch-lead turn-over [--cut]
  tern-kata message <address|ref> -m <text> [--re <comment>] [--daemon <name>] [--as <actor>]
  tern-kata start <ref> [--background|--split|--tab] [--worktree] [--daemon <name>] [--json] [--as <actor>]
  tern-kata stop <ref|block> [--hand-off] [--json] [--as <actor>]
  tern-kata worktree remove <ref> [--json]
  tern-kata agent {agent}
  tern-kata completion bash|zsh|fish
  tern-kata --version [--json]
  tern-kata --help

Flags:
  --issue <project>/<short_id>  open this Issue first
  --as <actor>                  author for edits; an empty value is refused (default:
                                $KATA_AUTHOR, $USER, git config user.name, then "anonymous")
  --env NAME=VALUE              set a daemon route variable (KATA_HOME, KATA_SERVER,
                                KATA_AUTH_TOKEN_FILE, KATA_ALLOW_INSECURE,
                                KATA_TRUST_PRIVATE_NETWORK, KATA_DB, KATA_POSTGRES_SCHEMA);
                                repeatable. Tern's restore of the Pane uses it
  --version [--json]            print the version and exit; --json adds the build kind and whether update replaces it
  -h, --help                    print this help and exit
  --                            end the flags: a ref after it may be named like one, even --help

Subcommands (only as the first argument; they never open a Pane or need Tern):
  migrate-attachments           one-off: upload the files that the workspace's Project's
                                old keys point to on this machine to
                                kata's Docbank attachments, clear the keys and delete the
                                local copies; files on other machines are listed. Run it
                                from a workspace bound to the Project.
  recur <ref>                   print the Issue's schedule in words and the next Occurrence's
                                date, or say it doesn't recur
  recur <ref> --frequency ...   make the Issue recur, or change its schedule when it already
                                recurs (a schedule changed meanwhile is printed, not overwritten);
                                --rule <rrule> replaces the frequency flags; the start date
                                defaults to the Issue's scheduled date or today, the zone to
                                this machine's IANA zone or UTC; an Issue that already recurs
                                keeps its stored start and zone
  recur <ref> --stop            stop the Recurrence; existing Occurrences stay
  run <job-uid>                 ask this machine's worker to run an adapter prompt job now,
                                prints the new run's uid once the worker has saved it
  views                         list the fixed Collections (inbox, today, upcoming, deadlines,
                                all-open, logbook), then the saved views with their base and the
                                filters they set; a view whose base Project is gone or archived says
                                so, and an unreadable views.toml is reported after the fixed Collections
  views show <name>             print the Issues of a fixed Collection (by key or title) or a saved
                                view, ignoring case, as the Pane groups them: "Overdue", "Today", one
                                heading per Project, and so on. One line per Issue: <project>#<id>,
                                status, priority, the dates of a dated Collection, title. @me in a
                                view's owner is the --as actor. Needs no Binding. An unknown name
                                exits 2 and lists the names
  views show <name> --json      print a JSON array with one object per group:
                                  {"id", "title", "issues": [{"ref": "<project>#<id>", "uid", "title",
                                  "status", "priority", "owner", "labels": [...], "scheduled_on",
                                  "deadline_on", "closed_on"}]}
                                priority, owner and the three dates are null when unset, labels is
                                [] when there are none; the dates are YYYY-MM-DD in this machine's zone
  views add <name> ...          save a view in views.toml (this machine only): --base is a Collection
                                key or title or project:<name> (default all-open); --project, --status
                                (open, closed or all), --owner (an actor or @me), --label,
                                --relationship (parent, child, blocks, blocked_by or related) and
                                --search are the Filter card's fields. A Project is looked up by name
                                in the daemon and saved by its uid. Refuses a name that is taken,
                                unless --replace saves over it, and a views.toml changed meanwhile
  views rm <name>               delete a saved view without asking; a fixed Collection or an
                                unknown name is refused
  snapshot --json [<folder>...] print, as JSON, each folder's Binding (the Project its .kata.toml
                                names, or that it has none) and the ready Issues of each Project
                                named: at most 20, in priority order, each with its short id, title
                                and priority, and the count of all of them. A folder defaults to
                                the working directory; a Project the daemon does not list says so.
                                The Kata sidebar and the plugin's host half read it. The keys are
                                the Go field names (Folders, Projects, ReadyTotal, Ready, ...)
  worker                        run the worker in the foreground: it runs the adapter jobs of the
                                Projects listed in worker.toml (tern-kata's config folder) through
                                omp and records each run in kata; --takeover claims the Projects'
                                leases from another machine's worker
  worker init                   write worker.toml for the Project bound to this directory: it serves
                                that Project from this checkout through the omp default profile;
                                refuses when the file exists or the directory is not bound;
                                --executor, --actor, --command, --model and --thinking set those
                                values in it (default: a name from this host, the --as actor
                                left commented, command omp, no model or thinking)
  worker add                    add the Project bound to this directory (and its checkout) to an
                                existing worker.toml, leaving every other line as it is
  worker edit                   edit worker.toml in $VISUAL or $EDITOR: the result must load before it
                                replaces the file, else the editor reopens with the problem as a comment
                                at the top; an unchanged or empty result cancels. Says whether a worker
                                runs and that ` + "`tern-kata worker stop`" + ` makes it reload
  worker upgrade                give the jobs that exist today what they had before a Project had to list
                                its secrets and allow command steps: add secrets = [...] (the secrets its
                                jobs use) and commands = true (a workflow has a command step) to each
                                [[projects]] table that lacks the key, leaving every other line and any
                                key you wrote as it is. Says what it added and what it could not, and
                                that a running worker reloads with ` + "`tern-kata worker stop`" + `
  worker status [--json]        say what the running worker serves, runs and refuses; --json prints
                                the status as the worker's control socket answers it
  worker stop [--now]           stop the running worker: it admits nothing new, lets its runs in flight
                                finish and report, then exits 0; --now ends it at once and the runs it
                                interrupts are held interrupted and resumable. Says whether the plugin
                                starts a fresh worker. Config changes take effect by restarting it
  worker supervised             exit 0 and print worker.toml's text when the plugin supervises the worker
                                (worker.toml exists and worker.manual does not) and none runs; exit 4
                                and print one line naming the worker when one already runs; else exit 1
                                with nothing on stdout: the plugin's host half asks it
  worker doctor                 check worker.toml, the checkouts, agent commands, secrets, the kata
                                daemon and each Project's lease, and say how to fix what is missing
  worker resume <run-uid>       continue a held run: the worker starts a new headless omp attempt on
                                the run's saved session (--resume) with a prompt that warns the
                                previous turn may have partly run; the run goes back to running
  worker resume <job-uid>       lift the pause the worker put on a job after repeated failed runs
                                (pause_after_failures in worker.toml): turns the job back on in kata
                                when the pause is kata's job pause; worker status names it
  worker abandon <run-uid>      give up a held run: kata records it cancelled ("abandoned by <actor>")
                                and the run's slot and overlap gate are freed. A running run is stopped
                                first (SIGTERM, SIGKILL after 10 s); a run this machine lost the state of
                                is recorded unknown ("local state lost"), a quarantined one acknowledged
  worker report --status S --summary T
                                for an agent in a worker's hc terminal: write the attempt's result
                                (S is succeeded, failed or needs-human; T - reads stdin)
  update [--force] [--pause]    bring this machine's tern-kata to the latest release: reads
                                version.txt, downloads this OS's archive and checks its SHA-256
                                against checksums.txt, then swaps the running binary (on Windows
                                the old file is renamed aside, so Panes and the worker may keep
                                running). Says "up to date" and leaves the binary alone when this
                                is the latest release, and never downgrades; either way it updates
                                this machine's installed tern-kata plugin copy to match, and after a
                                swap gives a supervised Worker an idle stop so it comes back as the
                                new binary. Only a release build updates itself: a go install or
                                source build prints what to run instead. TERN_KATA_BASE_URL points
                                it at another dist/ folder. --force installs even when the new
                                release's pre-flight refuses this machine (a kata daemon too old, a
                                worker.toml it rejects); --pause waits for Enter after a success,
                                so a Pane shows the result before it closes.
                                Exit 0 when the binary is at the latest version, else 1
  agents [--issue <ref>]        list the agents that have not exited: Issue, agent name, host
                                (- for this machine), daemon, state (from the Pane's latest
                                relay, and from Tern for a pi, Claude Code or Codex agent),
                                Agent address (- when no message reaches it) and branch (- in
                                the shared checkout). Daemon and state are - for an agent on
                                another host, and when not known. Agents other machines' Panes started are
                                listed from their Agent records: on --issue's Issue, else on
                                the open Issues of KATA_REF's Project or the workspace's bound
                                Project; --issue cuts the list to one Issue
  team <ref>                    print the team on that parent Issue: its state, limit and
                                coordinator's Agent address, then each child with its ref,
                                state (the agent's own, starting, queued, ran: closed, ran:
                                exited with the Issue open, skipped: other Project, not ready)
                                and Agent address. <ref> takes the forms agents --issue does.
                                A team started on another daemon is refused: --daemon <name>
                                reaches the daemon (a catalog name) it runs on.
                                No team on the Issue: says so, exit status 1. --json prints the
                                team as one object: ParentRef, State, Limit, Coordinator,
                                Worktree, Children (Ref, State, Address, Branch) and, when
                                there is one, Note
  team start <ref> [--limit <1-8>] [--no-worktrees] [--background|--split|--tab]
                [--json] [--daemon <name>] [--as <actor>]
                                start a team on the parent Issue: its coordinator, then the
                                queue of its open children. --limit is how many run at once
                                (default 2); every child works in its own Issue's worktree
                                unless --no-worktrees. The coordinator goes in the background
                                by default; --split splits beside this block (TERN_PANE),
                                --tab opens a tab. The checkout is the one agent.toml or
                                worker.toml names, whatever the working folder is. It then
                                drives the queue once, so the first child starts at once, and
                                prints what it started and a "Note: " line for what went
                                wrong in that drive (--json: the team, as team <ref>
                                --json). Refused like the Agent card's c: a closed Issue, a
                                team already on it, no open child in its Project
  team pause <ref> [--json] [--daemon <name>]
  team resume <ref> [--json] [--daemon <name>]
                                pause the team's queue (children running keep running) or
                                resume it, which drives once at once. Writing the state it is
                                already in is no error. Refused for a team that is stopping
                                or ending, as the card's p is; --json prints the team
  team drive [--daemon <name>]  one drive of the teams with no Pane: end a team whose
                                coordinator closed, retire the agents whose block Tern no
                                longer lists, start the next child of each team its own actor
                                started (in the checkout agent.toml or worker.toml names). The
                                plugin's host half runs it every poll, so teams move with no
                                kata Pane open; prints a line per agent started and a "Note: "
                                line for what went wrong beside it, nothing when there is
                                nothing to do, exit status 1 on a failure.
                                --daemon <name> drives the teams of that daemon instead.
                                It drives the Crunch runs too, a failure of one never stopping
                                the other, and prints their lines the same way
  crunch [--project <name>] [--label <label>] [--priority <P0-P4>] [--all] [--limit <n>]
         [--parallel <n>] [--verify] [--pr] [--merge]
         [--full-agents] [--split|--tab|--background] [--dry-run]
                                work through the ready Issues of the folder's Project, or of
                                the one --project names from any folder (also for pause, stop
                                and status). That Project's folder is this one when it is the
                                Project's, else the one its run works in, its checkout in
                                agent.toml or worker.toml, or the main checkout tern-kata was
                                opened or ran Crunch in. A lead
                                agent on the run's own Issue prepares each one, asks you what it
                                cannot settle, and has a subagent work it in a worktree of its
                                own. It takes P3 and more urgent; --priority moves that floor
                                (P2, p2 and 2 are the same) and --all takes every ready Issue.
                                --label takes only Issues with that label, and what blocks them;
                                --limit caps the Issues started, --parallel those worked at once,
                                --verify has a second agent confirm each one's work. The lead
                                opens in a new tab; --split and --background put it elsewhere.
                                --full-agents works each Issue with an agent in a
                                terminal of its own, in the hidden session, instead of a
                                subagent; it goes on when the lead stops.
                                --dry-run prints what a run would do and starts nothing.
                                Finished work stays on its branch, and Issues that wait for it
                                do not start until it is merged. --pr pushes each finished
                                branch to origin and opens a pull request (in upstream's
                                repository when there is that remote); it needs a GitHub remote
                                and a logged-in gh. --merge does the same and merges each one
                                once its checks and reviews allow. A Project has one run: on a
                                paused one "crunch" resumes it, with the flags it was started with
  crunch pause                  start nothing more; agents at work finish, and "crunch" resumes
  crunch stop                   start nothing more and end the run once the Issues being worked
                                are finished and the lead has accepted every closed one, with a
                                summary on the run's Issue. It does not wait for a lead that is
                                gone, nor, with nothing being worked, for one that is silent;
                                agents of their own still at work are waited for
  crunch status [--json]        print the run and what it can do now, in run order, with the
                                reason for every Issue that waits or is left out; --json prints
                                {run, plan}
  crunch-lead <verb>            the commands of a Crunch run's lead, which tern-kata starts with
                                TERN_KATA_CRUNCH naming the run; without it they refuse. state
                                and next say where the run stands and what to do (--json prints
                                {run, plan}); prepared, question, hold, asked and answer record
                                the designs and the person's answers; start, finish, fail,
                                hand-over and provider-error move an Issue, and pr pushes a
                                finished one's branch and opens its pull request. finish also
                                accepts a closed Issue whose report the lead has read. start --again
                                prints the brief of an Issue being worked whose subagent is
                                gone, without using up its try. --design-file,
                                --file and --brief-file read a file, - standard input, of at most
                                256 KiB; a question is JSON with text, findings, options,
                                recommendation. --brief-file is the task of the Issue's agent in
                                a run with full agents. Such an agent has TERN_KATA_CRUNCH_WORKER
                                instead, and only provider-error and activity take it
  message <address|ref> -m <text> [--re <comment>] [--daemon <name>]
                                write a message to the agent at that Agent address, or to every
                                agent that can receive one on that Issue, as the --as actor
                                (else, inside an agent, the actor of its own address; else
                                KATA_AUTHOR) and, inside an agent, with its KATA_TEAMMATE
                                on it: the receiving agent is told it is from a peer, not the
                                person's instruction. An agent started on another daemon is
                                refused; --daemon <name> reaches that daemon. --re names the comment (c:<handle>) the message
                                asks the agent to answer: its reply to that comment with
                                kata comment --reply settles the request. An address that holds a message its agent
                                has not cleared is not written over: that agent is named and
                                exit status 1 says so. Messages to an agent on another host,
                                or as an actor other than the agent's own, need kata's identity
                                mode ([auth] require_token_identity) and a sender the agent
                                lists (message_from); the refusal says which. An address or
                                ref is looked for among the agents on other hosts too, in the
                                open Issues of KATA_REF's Project or the workspace's Project.
                                Unknown address or ref, or no agent that can receive it, is
                                refused
  start <ref> [--background|--split|--tab] [--worktree] [--daemon <name>] [--json]
                                start an interactive agent on that Issue exactly as the Agent
                                card's S, T and G keys do (Shift with --worktree): the prompt is
                                written, the Issue worktree made or found, the agent launched through
                                tern and recorded for tern-kata agents, message and the Panes. The
                                default placement is the background; --split splits right of the
                                block in TERN_PANE (refused without it), --tab makes a new tab.
                                The agent runs in the checkout agent.toml names (else worker.toml's),
                                whatever the working directory is; --daemon <name> starts it on that
                                daemon. <ref> takes the forms agents --issue does. The agent's actor is
                                the one message writes as (--as, else the owner of an agent caller's
                                address, KATA_AUTHOR ...). Another agent on the
                                Issue does not refuse the start. A closed Issue, an Issue with no
                                checkout, an unknown ref or a daemon refusal prints one line and exits 1;
                                --json prints {Issue, Block, Placement, Worktree, Branch, Address, Note}
  stop <ref|block> [--hand-off] [--json]
                                stop an agent of this host as the Agent card's X does: its block
                                is closed and its entry and prompt file removed. <ref> names the
                                Issue (it must have exactly one running agent here, else the
                                blocks are listed), <block> the agent's block id, as tern ls lists it
                                (tern ls --window for another window).
                                Unlike X it hands nothing off unless --hand-off is given: then
                                work.attention and its message are set on an open Issue and
                                ready-for-agent is swapped for ready-for-human (written as --as,
                                else as start does). An agent of another host, an exited agent
                                and an Issue with no agent print one line and exit 1;
                                --json prints {Issue, Block, Stopped, HandedOff, Note}
  worktree remove <ref> [--json]
                                remove the Issue's worktree on this host as the Agent card's
                                Shift+W does: a tree with changes is never forced, and the
                                branch goes only once it is merged (the output says when it was
                                kept). Refused while an agent still runs in the worktree and when
                                the Issue has none here; --json prints {Issue, Branch, BranchKept}
  agent {agent}
                                run the command with KATA_AUTHOR set to the actor (replacing
                                any value; without --as it is left as inherited) and KATA_REF
                                to the qualified Issue ref, with no KATA_INBOX_USER unless
                                --address-prefix gives <actor>/<name>: then KATA_INBOX_USER is
                                <actor>/<name>-<block id>, the block id from TERN_PANE, and
                                KATA_TEAMMATE is <name>-<block id> (left unset when kata would
                                refuse it); --forward-comments (needs --address-prefix) sets
                                TERN_KATA_FORWARD_COMMENTS=1, so the agent is told of a person's
                                comment on its Issue; each --message-from (needs --address-prefix) adds
                                an actor whose messages the agent acts on, joined with commas into
                                TERN_KATA_MESSAGE_FROM, and TERN_KATA_VERIFIED_SENDERS=1 is set when
                                the daemon on the agent's route verifies actors (identity mode;
                                it is asked only when --message-from is given);
                                --coordinator <address> (needs --address-prefix) sets
                                TERN_KATA_COORDINATOR to the address of the coordinator of this
                                child's team, --coordinating TERN_KATA_COORDINATING=1 for the
                                coordinator itself; --crunch <run>
                                marks the agent as the lead of the Crunch run whose Issue uid <run>
                                is, setting TERN_KATA_CRUNCH to it and TERN_KATA_BIN to this
                                tern-kata (both are dropped from every other agent's environment);
                                --crunch-worker <run>:<name> marks it as the agent that run
                                started on an Issue, setting TERN_KATA_CRUNCH_WORKER to that and
                                TERN_KATA_BIN likewise; each --env <name>=<value> sets one variable
                                the agent's program needs; its
                                arguments passed on as typed and its exit status as ours;
                                -- is required. --home sets KATA_HOME; --daemon names a catalog entry
                                (its url and allow_insecure become KATA_SERVER and KATA_ALLOW_INSECURE,
                                a local one its home or the current one, or --socket's unix:///
                                address as KATA_SERVER); --server and --allow-insecure
                                set KATA_SERVER and KATA_ALLOW_INSECURE; --trust-private-network sets
                                KATA_TRUST_PRIVATE_NETWORK; --token-file names a private file whose
                                token becomes KATA_AUTH_TOKEN; --auth-file sets KATA_AUTH_TOKEN_FILE;
                                --db and --schema set KATA_DB and KATA_POSTGRES_SCHEMA, and --dsn-file
                                names a private file whose content becomes KATA_DSN; --env-file names a
                                private file of NAME=value lines (the Pane's token_env values) set
                                as they are, except names the route owns (KATA_HOME, KATA_SERVER ...),
                                ignored for a remote --daemon entry or a switched profile with its own
                                home. The files are read, not deleted, so a chat Tern reopens can read
                                them again; the Pane deletes the ones it wrote when the agent is gone.
                                --forked-from <block> (Tern's fork of the chat in that block) reads
                                the fork's own copies of the files the Pane wrote, made on its first
                                start, so the fork outlives the agent; the Pane deletes them with the
                                fork's block.
                                Any of them first drops
                                the inherited KATA_SERVER, KATA_AUTH_TOKEN, KATA_AUTH_TOKEN_FILE,
                                KATA_ALLOW_INSECURE, KATA_TRUST_PRIVATE_NETWORK, KATA_DSN, KATA_DB and
                                KATA_POSTGRES_SCHEMA. The Pane passes them so the agent's kata reaches
                                the Pane's daemon; a token or DSN is never an argument.
                                --prompt-file <file> names the agent's prompt file, which the omp
                                extension writes the session path beside: the host half's reopen
                                hook sets it where it drops the @<prompt> word of a reopened chat.
  completion <shell>            print the completion script for bash, zsh or fish; load it with
                                source <(tern-kata completion bash) (or zsh), or
                                tern-kata completion fish | source
<ref> is a short id in this workspace's Project, <project>#<short id>, or a ULID.
The Issue's Project must be this workspace's Binding (views is the exception: it spans Projects).

Any other flag is passed to ` + "`kata tui`" + ` when Tern is unavailable; inside Tern it is refused. Before ` + "`--`" + `, a bare word
that does not follow a flag is kata tui's issue ref (` + "`<short_id>`, `<project>#<short_id>` or a ULID" + `): at most one, and any
other word there is refused.

Exit status: 0 on success, 1 when a subcommand fails, 2 for a command line it refuses, 3 when the Pane
fails, and 128 plus the signal's number when a signal stops a subcommand (130 for ctrl+c).

Inside Tern, it opens a Pane. Outside Tern, it runs ` + "`kata tui`" + ` instead.
In a directory bound to a kata Project (a .kata.toml in it or a parent), it opens
that Project's Issues; elsewhere it opens Inbox.

Environment: KATA_AUTHOR, USER (actor), KATA_INBOX_USER (the Inbox address the Attention Page reads, else the actor), VISUAL, EDITOR (external Draft editing; VISUAL wins), TZ (time zone).

Docs: https://github.com/Dangerboi/tern-kata#readme
`

// usage is the help text with the agent subcommand's synopsis (agentSynopsis) filled in, the one spelling the usage line, the help
// entry and the parser's errors share.
var usage = strings.ReplaceAll(usageTemplate, "{agent}", agentSynopsis)

func (p LaunchPlan) found() {
	if p.Found != nil {
		p.Found()
	}
}
