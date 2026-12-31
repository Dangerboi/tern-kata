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

kata-plugin already delivers kata messages into live Claude Code and pi sessions, so giving the agent an Agent address might have been enough. A test on 2026-12-31 said no. It ran Claude Code 2.1.337 and 2.1.358, pi 1.8.0, and Codex 0.179.0 against a stand-in for the model API.

- **The sender could be faked.** In both programs kata-plugin delivered a slot that another actor had written with `kata meta set` and the agent's own actor as `from`. It knows no `message_from`.
- **Messages got lost for the turn.** In Claude Code a message that arrived during the final answer started no turn, and neither did one after Escape. In pi a message sent while the agent was down started no turn once it was resumed.
- **Typing into Codex is dangerous.** A paste followed by Enter approved a pending command, answered an open question and submitted a half-typed line.
- **`codex queue` is safe.** It delivered each message once, at the end of the turn, and left the composer, open approvals and questions alone. It fails before the session's first message and waits after an interrupt.

## Decisions

- **tern-kata delivers itself.** pi loads an extension of tern-kata's with `-e`, Claude Code loads a plugin of tern-kata's with `--plugin-dir`, and for Codex `tern-kata agent` delivers. All are given per agent, so the person's own settings stay as they are and kata-plugin is not needed. Where it is installed, its live inbox is off in agents with an address (`KATA_PI_LIVE_INBOX=0`, `KATA_CLAUDE_LIVE_INBOX=off`), so no message comes twice.
- **The sender rules have one source.** `follow.ts` decides which slots, closed blockers, comments and children's events become a message, and how it is worded. omp's extension, pi's and Claude Code's plugin all run that file; each adds only how its program is handed a text. The rules of ADR-0014 and ADR-0018 therefore hold in all of them: a live slot counts only when the event's actor is its `from`.
- **Codex gets a follower in Go.** Codex has nothing that can listen, so `tern-kata agent` stays its parent process for as long as it runs, follows kata's events and queues what the agent must hear. The Go code is a port of `follow.ts`, since tern-kata ships no JavaScript runtime to run that file beside Codex. Both are tested against the same cases (`follow_cases.json`), so a rule changed in one alone fails a test.
- **Messages to Codex go through `codex queue`, never its terminal.** A message is remembered as delivered only once Codex took it, and is tried again until then. Before the session has its first message, messages wait in the wrapper. Interrupt is the one key tern-kata types into the block: Escape, as for omp.
- **Codex runs without its shared background server** (`--no-daemon`). That server gives the agent's commands its own environment, so they would not see the agent's `KATA_REF`, address and teammate name.
- **A message that starts no turn is held and tried again.** The Claude Code plugin keeps a message the session refused, in order, and offers it again at the end of a later turn. The pi extension keeps messages itself while a run is on, since pi drops its own queue on Escape, and hands them over between two turns.
- **One table says what tern-kata can do with a program.** `internal/program` lists each program's abilities, and code asks for an ability where it used to ask whether the command is omp. A program is told by the base name of the command's first word, so a wrapper script or an `env` prefix is a program tern-kata does not know. Such an agent still starts and has none of the abilities. When something is off, the reason comes from the same package.

| | Messages | Interrupt | Resume | Shows its question | Reports a provider error | Team | Leads a Crunch run |
|---|---|---|---|---|---|---|---|
| omp | yes | yes | yes | yes | yes | yes | yes |
| Claude Code | yes | yes | yes | yes | yes | yes | no |
| pi | yes | yes | yes | no | yes | yes | no |
| Codex (not on Windows) | yes | yes | yes | no | yes | yes | no |

- **The session is chosen or found, so a restart continues it.** tern-kata gives Claude Code and pi a session id at the start (`--session-id`). Codex takes none, so its thread is found among the session files its processes hold open and kept beside the prompt file. The wrapper reports its own command line to the terminal. Each run of that line decides again: when the session exists it continues it without sending the task a second time (`claude --resume`, `pi --session`, `codex resume`), else it starts as before. A command whose arguments already pick a session is left alone.

## Considered and rejected

- **Leaving delivery to kata-plugin:** see the test above. Its fixes would also arrive with another repository's releases, the reason ADR-0014 gave for omp.
- **Pasting into the terminal:** it can approve a command nobody approved.
- **Codex's app server:** it can steer a running turn, but a message it accepted during an approval or a question is lost when that turn is interrupted.
- **Codex's `notify` and Stop hooks as the signal to deliver:** they do not fire for an interrupted or a failed turn.

## Consequences

- **After an interrupt, a message can wait for the person.** Claude Code refuses messages until the person types into its pane; the plugin holds them and the Agent card says how many. Codex keeps its queue until another turn starts; the Message card says so before a message is sent. In pi a held message goes with the next message or turn. An interrupted Claude Code or Codex coordinator therefore does not hear its children until someone types into it.
- **What is held in Claude Code or pi is held in memory.** If the agent ends first, a message in its slot is read again when the agent continues, but a held notice that has no slot (a closed blocker, a comment, a child's event) is gone.
- **A Codex agent hears nothing inside a turn.** Its prompt says so, since an agent that sleeps until an answer comes would wait for ever.
- **Codex has no abilities on Windows,** which has no list of a process's open files to find the thread in.
- **pi and Codex show no question.** pi has no tool that asks one, and Codex records an open one nowhere tern-kata can read.
- **Without a session id of tern-kata's own, a Claude Code agent shows no question or provider error** on the Agent card, because the plugin's state file is named after that id.
- **A changed rule is changed twice,** in `follow.ts` and in the Go port. The shared cases catch a difference only in what they cover.
- **A Crunch run still needs omp.** Its lead asks through omp's question form and works through omp's subagents ([ADR-0025](0025-a-crunch-run-is-a-record-a-plan-and-a-lead-agent.md)).
