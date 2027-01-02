package main

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/model"
)

var workerForms = []string{"init", "add", "edit", "upgrade", "status", "stop", "supervised", "doctor", "service", "resume", "abandon", "report"}

var viewsForms = []string{"show", "add", "rm"}

func writeCompletion(shell string, out io.Writer) error {
	script := map[string]func() string{"bash": bashCompletion, "zsh": zshCompletion, "fish": fishCompletion}[shell]
	_, err := io.WriteString(out, script())
	return err
}

func dashed(names []string) string {
	flags := make([]string, len(names))
	for i, name := range names {
		flags[i] = "--" + name
	}
	return strings.Join(flags, " ")
}

func bashCompletion() string {
	return fmt.Sprintf(`# tern-kata completion for bash. Load it with: source <(tern-kata completion bash)
_tern_kata() {
	[[ -n $ZSH_VERSION ]] && setopt localoptions ksharrays # zsh's bash layer numbers COMP_WORDS from 1
	local cur=${COMP_WORDS[COMP_CWORD]} words=""
	if [[ $COMP_CWORD -eq 1 ]]; then
		words="%[1]s --issue --as --env --version --help"
	else
		case ${COMP_WORDS[1]} in
		migrate-attachments) [[ $cur == -* ]] && words="--as" ;;
		agents) [[ $cur == -* ]] && words="--issue" ;;
		team)
			if [[ $cur == -* ]]; then
				if [[ ${COMP_WORDS[2]} == start ]]; then words="%[12]s"; else words="--json --daemon"; fi
			elif [[ $COMP_CWORD -eq 2 ]]; then
				words="drive start pause resume"
			fi
			;;
		crunch)
			if [[ $cur == -* ]]; then
				case ${COMP_WORDS[2]} in
				status) words="--project --json" ;;
				pause | stop) words="--project" ;;
				*) words="%[13]s" ;;
				esac
			elif [[ $COMP_CWORD -eq 2 ]]; then
				words="%[14]s"
			fi
			;;
		crunch-lead)
			if [[ $COMP_CWORD -eq 2 ]]; then
				words="%[15]s"
			elif [[ $cur == -* ]]; then
				case ${COMP_WORDS[2]} in
%[16]s				esac
			fi
			;;
		run) ;;
		start) [[ $cur == -* ]] && words="%[9]s" ;;
		stop) [[ $cur == -* ]] && words="%[10]s" ;;
		worktree)
			if [[ $COMP_CWORD -eq 2 ]]; then
				words="remove"
			else
				[[ $cur == -* ]] && words="%[11]s"
			fi
			;;
		message) [[ $cur == -* ]] && words="--as --re --daemon" ;;
		recur) [[ $cur == -* ]] && words="%[2]s --stop --as" ;;
		snapshot) [[ $cur == -* ]] && words="--json" ;;
		views)
			if [[ $COMP_CWORD -eq 2 ]]; then
				words="%[6]s"
			else
				case ${COMP_WORDS[2]} in
				show) [[ $cur == -* ]] && words="--json --as" ;;
				add) [[ $cur == -* ]] && words="%[7]s --replace" ;;
				esac
			fi
			;;
		update) [[ $cur == -* ]] && words="--force --pause" ;;
		agent)
			if [[ $cur == -* ]]; then
				words="%[8]s"
				local i=0 w
				for w in "${COMP_WORDS[@]}"; do # after the lone -- the words are the command's
					[[ $i -ge $COMP_CWORD ]] && break
					[[ $i -ge 2 && $w == -- ]] && words=""
					i=$((i + 1))
				done
			fi
			;;
		completion) [[ $COMP_CWORD -eq 2 ]] && words="%[3]s" ;;
		worker)
			if [[ $COMP_CWORD -eq 2 ]]; then
				words="%[4]s --takeover --as"
			else
				case ${COMP_WORDS[2]} in
				init) words="%[5]s --as" ;;
				status) words="--json" ;;
				stop) words="--now" ;;
				doctor | resume | abandon) [[ $cur == -* ]] && words="--as" ;;
				esac
			fi
			;;
		*) [[ $cur == -* ]] && words="--issue --as --env" ;;
		esac
	fi
	if [[ -n $words ]]; then
		COMPREPLY=($(compgen -W "$words" -- "$cur"))
	fi
}
complete -o default -F _tern_kata tern-kata
`, strings.Join(subcommands, " "), dashed(model.RecurFlagNames), strings.Join(completionShells, " "), strings.Join(workerForms, " "), dashed(initFlagNames), strings.Join(viewsForms, " "), dashed(viewFlagNames), dashed(flagNames(agentFlags)), dashed(flagNames(startFlags)), dashed(flagNames(stopFlags)), dashed(flagNames(worktreeFlags)), dashed(flagNames(teamFlags)),
		dashed(flagNames(crunchFlags)), strings.Join(crunchWords, " "), strings.Join(crunchLeadVerbs(), " "), bashCrunchLeadCases())
}

func crunchLeadVerbs() []string {
	verbs := make([]string, len(crunchLeadForms))
	for i, f := range crunchLeadForms {
		verbs[i] = string(f.verb)
	}
	return verbs
}

// bashCrunchLeadCases is one case line per verb of `crunch-lead` that takes flags; a flag that names a file completes files
// through `complete -o default`.
func bashCrunchLeadCases() string {
	var b strings.Builder
	for _, f := range crunchLeadForms {
		if flags := f.flags(); len(flags) > 0 {
			fmt.Fprintf(&b, "\t\t\t\t%s) words=\"%s\" ;;\n", f.verb, dashed(flags))
		}
	}
	return b.String()
}

// zshCompletion is the bash script run through zsh's bash completion layer, so the two shells offer the same words.
func zshCompletion() string {
	return `# tern-kata completion for zsh. Load it with: source <(tern-kata completion zsh)
(( $+functions[compdef] )) || { autoload -U +X compinit && compinit }
autoload -U +X bashcompinit && bashcompinit
` + strings.SplitN(bashCompletion(), "\n", 2)[1]
}

func fishCompletion() string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, "complete -c tern-kata "+format+"\n", args...) }
	b.WriteString("# tern-kata completion for fish. Load it with: tern-kata completion fish | source\n")
	line("-n __fish_use_subcommand -f -a '%s'", strings.Join(subcommands, " "))
	line("-n __fish_use_subcommand -l issue -r -d 'open this Issue first'")
	line("-n __fish_use_subcommand -l as -r -d 'author for edits'")
	line("-n __fish_use_subcommand -l env -r -d 'set a daemon route variable'")
	line("-n '__fish_seen_subcommand_from migrate-attachments recur message' -l as -r -d 'author for edits'")
	line("-n '__fish_seen_subcommand_from views; and __fish_seen_subcommand_from show' -l as -r -d 'author for edits'")
	line("-n '__fish_seen_subcommand_from worker; and not __fish_seen_subcommand_from add edit upgrade status stop supervised' -l as -r -d 'author for edits'")
	line("-l version -d 'print the version and exit'")
	line("-s h -l help -d 'print the help and exit'")
	line("-n '__fish_seen_subcommand_from migrate-attachments recur run views completion worker update agent agents team crunch crunch-lead message start stop worktree' -f")
	line("-n '__fish_seen_subcommand_from snapshot' -l json -d 'print JSON'")
	line("-n '__fish_seen_subcommand_from agents' -l issue -r -d 'only this Issue'")
	line("-n '__fish_seen_subcommand_from message' -l re -r -d 'comment the message asks the agent to answer'")
	line("-n '__fish_seen_subcommand_from message team' -l daemon -r -d 'the daemon the agent or team runs on'")
	line("-n '__fish_seen_subcommand_from team; and test (count (commandline -opc)) -eq 2' -a 'drive start pause resume' -d 'a team verb'")
	fishTeamFlags(line)
	fishCrunch(line)
	fishTableFlags(line, startFlags, "start; and not __fish_seen_subcommand_from crunch-lead") // `crunch-lead start` is its own
	fishTableFlags(line, stopFlags, "stop; and not __fish_seen_subcommand_from worker crunch") // `worker stop` and `crunch stop` are their own
	line("-n '__fish_seen_subcommand_from worktree; and not __fish_seen_subcommand_from remove' -a remove")
	fishTableFlags(line, worktreeFlags, "worktree")
	fishTableFlags(line, agentFlags, "agent; and not contains -- -- (commandline -opc)") // after the lone -- the words are the command's, which bash completion leaves alone too
	line("-n '__fish_seen_subcommand_from update' -l force -d 'install even when a check refuses'")
	line("-n '__fish_seen_subcommand_from update' -l pause -d 'wait for Enter after a success'")
	line("-n '__fish_seen_subcommand_from completion' -a '%s'", strings.Join(completionShells, " "))
	for _, name := range model.RecurFlagNames {
		line("-n '__fish_seen_subcommand_from recur' -l %s -r", name)
	}
	line("-n '__fish_seen_subcommand_from recur' -l stop -d 'stop the Recurrence'")
	line("-n '__fish_seen_subcommand_from worker; and not __fish_seen_subcommand_from %[1]s' -a '%[1]s'", strings.Join(workerForms, " "))
	line("-n '__fish_seen_subcommand_from worker; and not __fish_seen_subcommand_from %s' -l takeover -d 'claim the Projects leases'", strings.Join(workerForms, " "))
	for _, name := range initFlagNames {
		line("-n '__fish_seen_subcommand_from init' -l %s -r", name)
	}
	line("-n '__fish_seen_subcommand_from views; and not __fish_seen_subcommand_from %[1]s' -a '%[1]s'", strings.Join(viewsForms, " "))
	for _, name := range viewFlagNames {
		line("-n '__fish_seen_subcommand_from views; and __fish_seen_subcommand_from add' -l %s -r", name)
	}
	line("-n '__fish_seen_subcommand_from views; and __fish_seen_subcommand_from add' -l replace -d 'save over a view of that name'")
	line("-n '__fish_seen_subcommand_from status show' -l json -d 'the status or the Issues as JSON'")
	line("-n '__fish_seen_subcommand_from worker; and __fish_seen_subcommand_from stop' -l now -d 'end the worker at once'")
	return b.String()
}

// fishTableFlags writes one fish completion per flag of table, offered where the subcommand condition holds.
func fishTableFlags(line func(string, ...any), table []tableFlag, condition string) {
	for _, f := range table {
		value := ""
		if f.takesValue {
			value = " -r"
		}
		line("-n '__fish_seen_subcommand_from %s' -l %s%s -d '%s'", condition, f.name, value, strings.ReplaceAll(f.what, "'", `\'`))
	}
}

// fishCrunch offers the words and flags of `crunch` and the verbs and flags of `crunch-lead`. --json of `crunch status` is offered
// with `views show`'s.
func fishCrunch(line func(string, ...any)) {
	words := strings.Join(crunchWords, " ")
	line("-n '__fish_seen_subcommand_from crunch; and not __fish_seen_subcommand_from %s' -a '%s'", words, words)
	fishTableFlags(line, crunchFlags, "crunch; and not __fish_seen_subcommand_from "+words)
	line("-n '__fish_seen_subcommand_from crunch; and __fish_seen_subcommand_from %s' -l project -x -d 'the Project whose run it is'", words)
	verbs := strings.Join(crunchLeadVerbs(), " ")
	line("-n '__fish_seen_subcommand_from crunch-lead; and not __fish_seen_subcommand_from %s' -a '%s'", verbs, verbs)
	for _, form := range crunchLeadForms {
		condition := "crunch-lead; and __fish_seen_subcommand_from " + string(form.verb)
		for _, name := range form.flags() {
			if name == "json" {
				line("-n '__fish_seen_subcommand_from %s' -l json -d 'print JSON'", condition)
				continue
			}
			i := slices.IndexFunc(crunchLeadFlags, func(f tableFlag) bool { return f.name == name })
			if name == "file" || name == "design-file" || name == "brief-file" {
				line("-n '__fish_seen_subcommand_from %s' -l %s -r -F -d '%s'", condition, name, strings.ReplaceAll(crunchLeadFlags[i].what, "'", `\'`))
				continue
			}
			fishTableFlags(line, crunchLeadFlags[i:i+1], condition)
		}
	}
}

// fishTeamFlags offers the flags of `team`: --json after any form, the rest after `start` (--daemon is offered with message's).
func fishTeamFlags(line func(string, ...any)) {
	for _, f := range teamFlags {
		switch f.name {
		case "daemon":
		case "json":
			fishTableFlags(line, []tableFlag{f}, "team")
		default:
			fishTableFlags(line, []tableFlag{f}, "team; and __fish_seen_subcommand_from start")
		}
	}
}
