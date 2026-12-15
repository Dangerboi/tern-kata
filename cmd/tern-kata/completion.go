package main

import (
	"fmt"
	"io"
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
`, strings.Join(subcommands, " "), dashed(model.RecurFlagNames), strings.Join(completionShells, " "), strings.Join(workerForms, " "), dashed(initFlagNames), strings.Join(viewsForms, " "), dashed(viewFlagNames), dashed(flagNames(agentFlags)), dashed(flagNames(startFlags)), dashed(flagNames(stopFlags)), dashed(flagNames(worktreeFlags)), dashed(flagNames(teamFlags)))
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
	line("-n '__fish_seen_subcommand_from migrate-attachments recur run views completion worker update agent agents team message start stop worktree' -f")
	line("-n '__fish_seen_subcommand_from snapshot' -l json -d 'print JSON'")
	line("-n '__fish_seen_subcommand_from agents' -l issue -r -d 'only this Issue'")
	line("-n '__fish_seen_subcommand_from message' -l re -r -d 'comment the message asks the agent to answer'")
	line("-n '__fish_seen_subcommand_from message team' -l daemon -r -d 'the daemon the agent or team runs on'")
	line("-n '__fish_seen_subcommand_from team; and test (count (commandline -opc)) -eq 2' -a 'drive start pause resume' -d 'a team verb'")
	fishTeamFlags(line)
	fishTableFlags(line, startFlags, "start")
	fishTableFlags(line, stopFlags, "stop; and not __fish_seen_subcommand_from worker") // `worker stop` is the worker's own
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
