---
type: Architecture Decision Record
title: Event messages reach an agent from its own extension, with no slot
description: Messages that follow from kata events, such as a blocking Issue closing, come from the agent's own extension with no notification slot.
status: stable
generated: { by: human:Dangerboi, at: 2026-11-08T00:33:25Z }
---

# Event messages reach an agent from its own extension, with no slot

Some messages to an omp agent are not written by anyone: they follow from something that happens in kata, such as an Issue that blocks the agent's Issue closing. tern-kata's omp extension delivers these itself, from the events it already follows, and writes no notification slot for them.

A person's comment on the agent's own Issue is the second reaction, when the agent opted in with `forward_comments` in `agent.toml`.

This builds on [ADR-0014](0014-messages-to-agents-through-tern-katas-omp-extension.md), whose extension already tails `kata events --tail --json --project <project>` with full payloads and knows its Issue from `KATA_REF`. It departs from ADR-0014's path for a person's message (the Pane writes a slot, the extension delivers the slot's value) for messages that have no sender, and it keeps ADR-0014's delivery call, `pi.sendUserMessage(text, { deliverAs: "aside" })`, the same `deliver` the slot path uses.

## Decisions

- **The extension reacts to events other than its slot.** One table in the follower maps an event type to its reaction, so a further reaction is one more entry beside the first. The first is a blocker's close: when an `issue.closed` names an Issue that blocks the agent's Issue, the agent is told "<blocker ref> closed: <title>. <ref> may be unblocked.", with how many of its other blockers are still open.
- **Blockers are read, not guessed.** The extension reads its Issue's blocking links with `kata show <ref> --json` at start, again after each stream restart and reset (a failed read or a link change in a purged range would otherwise leave the blockers stale), and again on an `issue.links_changed` that names its Issue, or names it in `blocks_added` or `blocks_removed` of another, and on an `issue.linked` or `issue.unlinked` that has its Issue at either end. When a blocker closes it reads what the close event lacks, the blocker's title and the blockers still open, with the same command. Parent and related links are never read as blockers.
- **Only events after the start are acted on.** A stream opened without a cursor replays up to 10 000 old events, so an event whose `created_at` is not after the follower's start is ignored. After the stream restarts with `--last-event-id`, the events since the cursor are acted on, each once by its event id. A blocker reopened and closed again is a new event and tells the agent again.
- **A person's comment is forwarded when the agent opted in.** With `forward_comments = true` in `agent.toml` (top level or per Project), the Pane starts the agent with `--forward-comments`, and an `issue.commented` on the agent's own Issue is delivered to it. Comments with a `teammate`, which omp agents the Pane starts write (the agent's own and any other's), are skipped. A comment without one reaches the agent, so an agent that writes no teammate (not omp, or a worker run) looks like a person to it. It is not trust-gated by `from` as a slot is: it relays kata's record of what was written on the Issue, not a command addressed to the agent. It has the same replay cutoff and own-Project limits as the blocker's close.
- **A coordinator's comment on the agent's Issue is forwarded whatever `forward_comments` says.** With `TERN_KATA_COORDINATOR=<actor>/<teammate>` set (a team's child), an `issue.commented` on the agent's own Issue whose `teammate` is the coordinator's is delivered as a comment from the coordinator. Any other teammate is still dropped. The slot path words the coordinator's slot with the person's authority (ADR-0014's `mayDeliver` decides delivery, as before).
- **A coordinator hears its children.** With `TERN_KATA_COORDINATING=1` the extension reads its Issue's children, in its own Project, with the same `kata show <ref> --json` read as the blockers (so at start, after each restart and reset), and again on an `issue.created` naming its Issue as parent, an `issue.links_changed` with `parent_set` or `parent_removed` naming it, or a link event touching it. It forwards, without a slot and only for events after it started: each comment on a child except its own (named `agent <actor>/<teammate>` for an agent, by author for a person), a child's close with the children still open, and a child's `work.attention` turning `needs-human` or `stuck` with `work.attention_msg`. An agent writes the attention before the message, so the message is read when the attention is delivered, and a message written after it is delivered once as a follow-up.
- **The cutoff reads two clocks.** "Not after the follower's start" compares the daemon's `created_at` with the agent machine's clock, so clock skew between the machines shifts the cutoff: a daemon clock behind the agent's drops fresh events, one ahead of it lets old ones through.
- **Reactions run one at a time, in stream order,** the read of the blockers at start being the first, and the read after each stream restart and reset the same way, so a close that arrives while a read is out waits for it.
- **A failed read costs a part of the message, not the message.** Without the blocker's title the text names the ref alone; without the Issue's blockers it omits the count.

## Considered and rejected

- **The Pane writes a slot per event:** the message would exist only while a Pane runs on the machine that started the agent, and a slot is one value per Issue and address, so two closes in a row would replace each other. The slot also asks the agent to clear it, which an event with no sender has no use for.
- **Reading the agent's Issue links on every close:** one `kata show` for every close in the Project; the blockers are read at start and when links change instead, and only a close of a known blocker reads more.

## Consequences

- Delivery works with the Pane closed and for an agent on another machine than any Pane, since the agent's own extension sees the stream.
- A closed blocker in another Project is reported too: the stream covers every Project (`kata events --all`), and the Issue's links name their blockers with the Project.
- A close that happened while the agent was not running, or before the extension started, is never delivered; an agent that starts on an Issue whose blockers are already closed reads that from the Issue.
- Each reaction costs a line check per stream line, a JSON parse only for the event types the table names.
- The extension is versioned with tern-kata, as in ADR-0014: a running agent keeps the one it loaded.
