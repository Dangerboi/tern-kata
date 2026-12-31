---
type: Architecture Decision Record
title: A Crunch run is a record on this machine, a pure plan and a lead agent with subagents
description: A Crunch run works through a Project's ready Issues with a record of its own, one function that decides order and scope, and an interactive lead whose subagents each work in an Issue worktree.
status: stable
generated: { by: omp/claude-opus-5-6, at: 2026-12-31T10:20:00Z }
---

# A Crunch run is a record on this machine, a pure plan and a lead agent with subagents

A Project can have dozens of ready Issues that need no parent and no common plan. Working through them by hand means reading each one, starting an agent, answering its questions one by one and remembering what depends on what. A **Crunch run** does that for a whole Project: a **Lead** prepares the Issues, asks the person once for all of them, and has each worked by a subagent until none is left that can be worked on.

This builds on [ADR-0014](0014-messages-to-agents-through-tern-katas-omp-extension.md) (messages to an agent), [ADR-0017](0017-a-team-is-a-coordinator-agent-and-a-queue-of-children.md) (a drive any Pane or the host half can make) and [ADR-0019](0019-worktree-agents-merge-their-own-branch.md) (the Issue worktree).

## Decisions

- **The run is a record in `crunch.json`.** It sits beside `teams.json` in the state folder and holds the flags, the state, the lead's block and address, and each Issue and question with where it stands. There is at most one run per Project and daemon. Every change is a guarded write that checks the stage it leaves, so of two processes making the same move one wins. The lead can crash, be compacted or be replaced, and the run goes on from the record. Kata keeps what people read: designs, questions, answers, claims, closes and the summary.
- **One pure function decides order and scope.** `PlanCrunch` takes the record and the Project's open Issues and says what can be prepared, checked, asked, started or closed now, and why the rest waits. A parent waits until all its children are closed, whether or not the run works them, and under `--verify` an Issue starts only once another agent has confirmed its design. The lead's commands, the drive, `--dry-run`, `status` and the card's preview all call it, so they cannot disagree.
- **The lead changes the run only through `tern-kata crunch-lead`.** `next` says what to do, and the other commands record that it was done and refuse what the plan does not allow. The judgement (designs, questions, whether a report meets the acceptance) is the model's. The bookkeeping (claims, worktrees, limits, evidence) is code, so it does not depend on the lead remembering a rule.
- **The lead is an interactive omp session.** It has to ask the person, and omp's question form needs a terminal. It opens in a new tab by default, since a form in the background is easily missed. It works on the run's own Issue, so it has an Agent address like any agent. An agent command that is not omp is refused.
- **Each Issue is worked by a subagent of the lead in the Issue worktree tern-kata makes.** omp starts a subagent in the lead's folder, so the brief names the worktree and tells the subagent to run everything there. `finish` checks that the commit is on the Issue's branch and lies past its start, and names files that changed in the lead's checkout without touching them.
- **Prepare everything first, then ask once.** No code changes before every Issue in scope has a design or a question. The person answers in one sitting, and Issues the answers cannot affect start before the form is shown.
- **Silence is never an answer.** The form closes after ten minutes, so an unattended run goes on with what the question does not touch. A question is asked once more when nothing else can be done, and is then over for this run: its Issue goes to the person.
- **Dependents wait for the merge, not for the close.** An Issue closed on its own branch is not in the branch the next worktree starts from. The run never merges, so what depends on its work, or changes the same files, waits until the commit is merged (in the remote's default branch as last fetched, or the checked-out branch without a remote) and is in the checked-out branch, which the next worktree starts from.
- **Who closes is chosen per Issue.** Where a local commit counts as done, the subagent closes its Issue, or leaves it open and the run closes it with the same evidence, so either behaviour of kata-plugin works. Where the repository wants a pull request or a merge, the run marks the work as finished and hands the Issue over. Under `--verify` the run closes only with a confirmed claim that names the commit.
- **One function judges every close.** Whoever finds a held or prepared Issue closed as done, `finish`, the drive or the end of a run, judges it the same way, and a close is accepted once, by the time it was made: another close of the same Issue is judged again. A close without a teammate name is the person's and is never reopened. An agent's needs a commit on the Issue's branch and a test, and under `--verify` the confirmed claim, or the Issue is reopened; the lead's own close of an Issue it is preparing is not judged, and neither is another session's: one of an Issue it claims, or one under a teammate the run does not know of an Issue the run does not hold. Whose claim it is has one answer too: the run's under a teammate it knows, or one kata-plugin records as delegated by a lead of the run to the subagent of that name.
- **The lead ends the run, after accepting every close.** An agent's close waits for `finish`, so that no timer stands in for the lead having read the report. `next` ends the run; the drive ends only a stopped one. A lead that leaves a delivered message unanswered for 30 minutes, or that no message reaches for 30 minutes, pauses a running run. It loses its hold on a stopped one only while nothing is being worked, and the summary then names the closes nobody accepted: a silent lead may still have subagents at work, so only a lead that is gone loses them.
- **An Issue is worked by nobody only when its start stopped.** A running `start` renews a sign of life in the record, and only a claim whose sign is old is settled as crashed. `start --again` repeats the steps that are missing and prints the brief again for a lead whose subagent is gone.
- **One try per Issue, and faults that are not the Issue's pause the run.** A failed Issue is released and skipped. A provider error (login, quota, model), a lead that is gone, does not answer or cannot be reached, kata that cannot be reached, a checkout no worktree can be made from and three equal failures in a row pause the run without using up a try or a place under `--limit`. An outage is never read as an empty queue. Only the person resumes, except from the pause for a silent lead: nothing else was wrong, so the lead's next command lifts it. A lead that its program says waits inside a turn, at its question form or for a subagent, is not silent.
- **The drive is the Teams' drive.** A Pane on its relays and the host half through `tern-kata team drive` move the runs too, a failure of one never stopping the other. The drive pauses a run whose lead is gone, settles claims a crash left half made, notices Issues closed or taken over by others, nudges an idle lead and ends a stopped run.

## Considered and rejected

- **A mode of Team:** a Team has a parent, a limit of 8, children that are full agents and merge their own branches, and no preparation or questions. A run shares none of these. Both use the same code for starting agents, worktrees, messages and the drive, and they keep apart: a run leaves out the children of a parent that has a Team, and a Team takes only unowned Issues.
- **The lead's session as the state machine:** the run would live in a conversation that compacts, crashes and closes. Nothing could go on, pause or end the run without it, and no other process could show where it stands.
- **omp's isolated workspaces for the subagents:** they return the work to the lead's checkout. A run needs a branch per Issue that outlasts a pause, an open question and the lead itself.
- **A cap on agents by default:** the right number depends on the machine and the account, which tern-kata does not know. `--parallel` sets one, and a provider's limit pauses the run without costing an Issue its try.

## Amendment: Claude Code, pi and Codex

The lead and the full agents run whichever program the agent command names ([ADR-0026](0026-claude-code-pi-and-codex-agents-hear-kata-through-tern-kata.md)). The record holds the lead's program, and `internal/program` names one ability for each thing only some programs have: subagents, a question tool, a time limit on it, and being told the state after a compaction. The lead's prompt and the answers of `crunch-lead` are worded from those.

- **What omp's extension reports is reported where each program lets it be seen:** Claude Code through hooks of tern-kata's plugin, pi through the extension running in pi, and Codex, which has no hooks tern-kata can add without the person's trust, by `tern-kata agent` reading the session files the process holds open.
- **A subagent is told apart by what its program shows:** Claude Code by the teammate in its brief, Codex by the task name in its session file. The lead's text asks for both.
- **A lead whose question has no time limit asks only once nothing is being worked,** since it would wait at the question while work ends around it. omp keeps its first round.
- **pi needs full agents,** having no subagents to explore with beside its own reading or to work an Issue.

## Consequences

- Without a merge a run can end with Issues still blocked by its own finished work. The summary names what each one waits for.
- Unmerged work outlives the record: an Issue closed on a commit, or handed over as finished, carries a mark with that commit (`tern-kata.crunch.finished`), and a later run holds what it blocks until git finds the commit merged. A squash or rebase merge leaves the commit out, so its dependents wait until the mark is removed. Files two Issues share are remembered only while the record exists.
- The record is on one machine. Elsewhere, or after the state folder is lost, the Issues of a run are simply owned, and nothing takes them over.
- A confirmation proves an actor, not a teammate: every agent of one person writes as that actor, so `--verify` is only as strong as the person's trust in their own agents, as ADR-0014 says of messages.
- The worktrees stay after the run, since the branches wait to be merged. The person removes them.
