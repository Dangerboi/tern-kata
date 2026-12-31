---
type: Architecture Decision Record
title: Claude Code, pi and Codex agents hear kata through tern-kata itself
description: tern-kata delivers messages to Claude Code, pi and Codex agents itself with omp's sender rules, and one table says what it can do with each program.
status: stable
generated: { by: omp/claude-opus-5-6, at: 2026-12-31T11:41:24Z }
---

# Claude Code, pi and Codex agents hear kata through tern-kata itself

`agent.toml` can start any program on an Issue, but only omp agents could be messaged, interrupted, brought back after a restart or put in a **Team**: all of it hung on tern-kata's omp extension or on a check for omp. Claude Code, pi and Codex agents now get the same, each through what the program offers.

This amends [ADR-0014](0014-messages-to-agents-through-tern-katas-omp-extension.md) (messages reach an agent through the omp extension), [ADR-0017](0017-a-team-is-a-coordinator-agent-and-a-queue-of-children.md) (a Team needs omp) and [ADR-0018](0018-agent-records-host-id-and-verified-senders.md) (whom an agent believes), and carries the event messages of [ADR-0015](0015-event-messages-come-from-the-agents-extension-without-a-slot.md) to the three programs.

## What was measured first

kata-plugin already delivers kata messages into live Claude Code and pi sessions, so giving the agent an Agent address might have been enough. A test on 2026-12-31 said no. It ran Claude Code 2.1.337 and 2.1.358, pi 1.8.0, and Codex 0.179.0 against a stand-in for the model API. The delivery built from it was then run live, logged in, with real models: Claude Code with `claude-haiku-5-5`, pi 1.12.0 with `claude-haiku-5-5`, and Codex 0.180.0 with `gpt-6-luna`.

- **The sender could be faked.** In both programs kata-plugin delivered a slot that another actor had written with `kata meta set` and the agent's own actor as `from`. It knows no `message_from`.
- **Messages got lost for the turn.** In Claude Code a message that arrived during the final answer started no turn, and neither did one after Escape. In pi a message sent while the agent was down started no turn once it was resumed.
- **Typing into Codex is dangerous.** A paste followed by Enter approved a pending command, answered an open question and submitted a half-typed line.
- **`codex queue` is safe.** It delivered each message once, at the end of the turn, and left the composer, open approvals and questions alone. It fails before the session's first message and waits after an interrupt.

## Decisions

- **tern-kata delivers itself.** pi loads an extension of tern-kata's with `-e`, Claude Code loads a plugin of tern-kata's with `--plugin-dir`, and for Codex `tern-kata agent` delivers. All are given per agent, so the person's own settings stay as they are and kata-plugin is not needed. Where it is installed, its live inbox is off in agents with an address (`KATA_PI_LIVE_INBOX=0`, `KATA_CLAUDE_LIVE_INBOX=off`), so no message comes twice.
- **The sender rules have one source.** `follow.ts` decides which slots, closed blockers, comments and children's events become a message, and how it is worded. omp's extension, pi's and Claude Code's plugin all run that file; each adds only how its program is handed a text. The rules of ADR-0014 and ADR-0018 therefore hold in all of them: a live slot counts only when the event's actor is its `from`.
- **Codex gets a follower in Go.** Codex has nothing that can listen, so `tern-kata agent` stays its parent process for as long as it runs, follows kata's events and queues what the agent must hear. The Go code is a port of `follow.ts`, since tern-kata ships no JavaScript runtime to run that file beside Codex. Both are tested against the same cases (`follow_cases.json`), so a rule changed in one alone fails a test.
- **Messages to Codex go through `codex queue`, never its terminal.** What the agent must hear is written to its state file together with what was delivered, what was cleared and how far kata's events were read, and is tried until Codex takes it, across a restart too. A message no command line can carry (a NUL byte, or longer than one argument may be) is set aside, noted on the Agent card, and does not block the ones behind it. Before the session has its first message, messages wait in the wrapper. A saved thread counts only while the line really continues it (`codex resume <thread>`). A message Codex refuses is tried again with a growing delay and the Agent card says why; after three refused tries of it those behind it go past. Before every try the slot must still hold the message. A `codex queue` still running when Codex ends is waited for, and a signal sent then ends that wait. Interrupt is the one key tern-kata types into the block: Escape, as for omp.
- **Claude Code can accept a message and never show it;** one accepted by the end of a turn that no row of the conversation carries afterwards is submitted once more. One list holds each message as waiting, being submitted or accepted, and only it changes them. A compaction counts as a turn under way.
- **A write from before the start is delivered only if the inbox still holds it,** in every follower; which writes those are is told by kata's newest event id at the start, not by clocks. kata resets a stream after a purge and when its database went back to an earlier state. After either, that newest id is asked again and the inbox read for the replay is dropped. The ids remembered per Issue are dropped only when the log went back, to below what was read of it, since a purge leaves the other events their ids. A restarted stream asks the newest id again too and goes on from the last event that was handled. Every one-shot kata read has a time limit, and a new stream waits for no read of the one before.
- **Codex runs without its shared background server** (`--no-daemon`). That server gives the agent's commands its own environment, so they would not see the agent's `KATA_REF`, address and teammate name.
- **A message that starts no turn is held and tried again.** The Claude Code plugin keeps a message the session refused, in order, and offers it again at the end of a later turn. The pi extension keeps messages itself while a run is on, since pi drops its own queue on Escape, and hands them over between two turns.
- **One table says what tern-kata can do with a program.** `internal/program` lists each program's abilities, and code asks for an ability where it used to ask whether the command is omp. A program is told by the base name of the command's first word, so a wrapper script or an `env` prefix is a program tern-kata does not know. Such an agent still starts and has none of the abilities. When something is off, the reason comes from the same package.

| | Messages | Interrupt | Resume | Shows its question | Reports a provider error | Team | Leads a Crunch run |
|---|---|---|---|---|---|---|---|
| omp | yes | yes | yes | yes | yes | yes | yes |
| Claude Code | yes | yes | yes | yes | yes | yes | no |
| pi | yes | yes | yes | no | yes | yes | no |
| Codex (not on Windows) | yes | yes | yes | no | yes | yes | no |

- **The session is chosen or found, and followed, so a restart continues it.** tern-kata gives Claude Code and pi a session id at the start (`--session-id`). Codex takes none, so its thread is found among the session files its processes hold open, the one written last. The session the person moves to is recorded for all three: by the Claude Code plugin, by pi's extension, by the Codex watcher. The wrapper reports its own command line to the terminal, and marks beside the prompt file that it found the program to run. The task counts as sent once the program is known to have it: a turn started (pi's extension and Claude Code's plugin say so) or its transcript exists. A later run of a Claude Code or pi that is known never to have had it runs the line as the first did. Otherwise it never sends the task again: it continues the recorded session (`claude --resume`, `pi --session`, `codex resume`), or, when that cannot be found for certain, starts a new one and the Agent card says so. Codex says nothing of a task before it has answered, so for it this is never known. A command whose arguments already pick a session is not resumed, and a later run drops the flags that would take the newest session, which may be another agent's.
- **The state comes from Tern's session daemon.** Tern's agent list, which a window relays to the Pane, covers agent blocks and shells running omp only. The daemon knows every pane's state, and `tern events --filter status_changed` prints one line for each running pane as it subscribes, then one at each change. So a subscription made again holds the state as it is now: after a restart, in each of several windows, and after a missed line. The window keeps one subscription (`programstates.luau`) and adds these agents to Tern's list; a process with no window asks for the lines of the moment (`agent_states.go`). omp agents still come from Tern's list alone. The other source considered, the files tern-kata's plugin, extension and watcher write beside the prompt file, is left standing by a killed or restarted agent, has no record of a Codex approval, and would be a second idea of what "waiting" means.
- **Every agent is kept awake**, whatever its program: a sleeping one hears nothing. A woken or restored Claude Code, pi or Codex agent runs its wrapper line, under the rule above.
- **What the start read delivers is the own actor's requests only**, for all three as for omp. A `message_from` actor's write made while the agent was down arrives with the event that wrote it, which the stream reads again, while the slot still holds it; a shared case in `follow_cases.json` pins it.

## Considered and rejected

- **Leaving delivery to kata-plugin:** see the test above. Its fixes would also arrive with another repository's releases, the reason ADR-0014 gave for omp.
- **Pasting into the terminal:** it can approve a command nobody approved.
- **Codex's app server:** it can steer a running turn, but a message it accepted during an approval or a question is lost when that turn is interrupted.
- **Codex's `notify` and Stop hooks as the signal to deliver:** they do not fire for an interrupted or a failed turn.

## Consequences

- **After an interrupt, a message can wait for the person.** Claude Code refuses messages until the person types into its pane; the plugin holds them and the Agent card says how many. Codex keeps its queue until another turn starts; the Message card says so before a message is sent. In pi a held message goes with the next message or turn. An interrupted Claude Code or Codex coordinator therefore does not hear its children until someone types into it.
- **What is held in Claude Code or pi is held in memory.** If the agent ends first, a message in its slot is read again when the agent continues, but a held notice that has no slot (a closed blocker, a comment, a child's event) is gone.
- **A Codex thread the person has just moved to may not be seen yet.** It is followed once Codex writes its session file, or has held it open for two looks a second apart; a message queued before that goes to the thread left.
- **A Codex agent hears nothing inside a turn.** Its prompt says so, since an agent that sleeps until an answer comes would wait for ever.
- **Codex has no abilities on Windows,** which has no list of a process's open files to find the thread in. It starts there as a program tern-kata only starts, and Issue text never becomes a command-line argument.
- **pi and Codex show no question.** pi has no tool that asks one, and Codex records an open one nowhere tern-kata can read.
- **A command that picks its own session shows no question or provider error** on the Agent card for Claude Code: the plugin is given no state file then.
- **A changed rule is changed twice,** in `follow.ts` and in the Go port. The shared cases catch a difference only in what they cover.
- **A state needs the agent's block on the window's own host.** Elsewhere it reads unknown, as before. A window also has no state for one whose command it cannot read (no running line, as under cmd.exe).
- **A Crunch run still needs omp.** Its lead asks through omp's question form and works through omp's subagents ([ADR-0025](0025-a-crunch-run-is-a-record-a-plan-and-a-lead-agent.md)).
