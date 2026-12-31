---
type: Guide
title: Crunch
description: Have a lead agent work through a Project's ready issues, and pause, resume or stop the run.
generated: { by: omp/claude-opus-5-6, at: 2026-12-31T10:20:00Z }
---

# Crunch

A Crunch run works through the ready Issues of one Project until none is left that it can work on. It starts one agent, the **lead**, in a terminal of its own. The lead prepares each Issue, asks you what only you can decide, and gives each Issue to a subagent, which works in a worktree on a branch of its own. A run never pushes, merges or opens a pull request: you merge the branches.

To put agents on the children of one parent Issue, use a [Team](agents.md#teams) instead.

A run needs:

- `omp` as the agent command in [`agent.toml`](agents.md#agenttoml). A run with another agent is refused.
- a checkout in git with a branch checked out, since each Issue gets a worktree.
- a kata connection that can write.

A Project has at most one run at a time on a machine. Another Project can have its own.

## Start a run

**In the Pane:** press `Shift+Z` on the Issues Page while it shows a Project, or click **Crunch** above the list (hidden in a narrow Pane), or choose **Crunch** in the Menu. The card holds the options. **Preview** (`Ctrl+R`) shows what a run would work on, and **Split** (`Ctrl+S`), **Tab** (`Ctrl+T`) or **Background** (`Ctrl+G`) starts it with the lead in that place.

**From a shell**, in a folder bound to the Project:

```sh
tern-kata crunch --dry-run                      # what a run would do; starts nothing
tern-kata crunch                                # start, with the lead in a new tab
tern-kata crunch --label bug --priority P2 --limit 5 --parallel 2
```

| Option | On the card | Does |
|---|---|---|
| `--priority <P0-P4>` | Lowest priority | The least urgent priority to take, P3 unless you change it. `P2`, `p2` and `2` mean the same. |
| `--all` | Every priority | Take every priority, and Issues without one. Not together with `--priority`. |
| `--label <label>` | Label | Take only Issues with this label, and what blocks them. |
| `--limit <n>` | Limit | Start work on at most this many Issues. No limit unless you set one. Issues the lead closes while preparing do not count. |
| `--parallel <n>` | Parallel | Work on at most this many Issues at once, and prepare as many at once. No limit unless you set one. |
| `--verify` | Verify | Have a second agent confirm each Issue's work ([below](#confirm-the-work-with---verify)). |
| `--tab`, `--split`, `--background` | Tab, Split, Background | Where the lead opens. From a shell a new tab is the default, and `--split` needs `TERN_PANE`. |
| `--dry-run` | Preview | Show what a run would do, and which Issues carry a label that means something is still to settle (`needs-triage`, `needs-exploration`, `needs-review`). It reads kata only, so it cannot tell what the lead will find out while preparing. |

Without `--limit` and `--parallel`, a run in a Project with many ready Issues can use a lot of your model quota. Look at the preview first.

`--pr`, `--merge` and `--full-agents` are not available yet and are refused.

## What is worked, and in which order

- The most urgent priority goes first. Issues of the same priority keep kata's ready order.
- An Issue that blocks a more urgent one takes over its priority. It is worked even when its own priority or label would leave it out.
- An Issue waits until everything that blocks it is closed **and**, for work a run did, merged into the branch its worktree starts from ([below](#where-the-work-is)).
- A parent is prepared and worked only after all its children are closed and their finished work is merged. A child the run will not work, such as one that was skipped, handed to you, owned by someone or below the lowest priority, holds it up too: the run lists the parent as waiting and names that child.
- Two Issues that change the same file are not worked at the same time. The second waits until the first is merged. `CHANGELOG.md` does not count.
- Issues created while the run is going join it by the same rules.

These are left out, and the run says why for each:

- an Issue someone owns, or one with an open pull request
- finished work of an earlier run that is not merged yet
- a child of a parent that has a Team on this machine
- a plan Issue made by an agent's todo list (labels `kata-plan`, `kata-session-parent`, `omp-session`)
- the Issue of a Crunch run

Issues scheduled for later or for someday wait. Issues below the lowest priority are only counted.

## Preparation and questions

The lead prepares first and changes no code while it does. For each Issue it writes a design as a comment: the current code, the files, the change, what counts as done, blockers and open questions. What counts as done has to name something that can be checked. The lead links blockers it finds in kata and removes the label the design settled. It may close an Issue that turns out to be fixed already or a duplicate, and split one that is too big into children of it. No work starts until every Issue in the run is prepared, and with `--verify` until a second subagent has confirmed each design. Issues that turn up later do not hold the others back.

What only you can decide becomes a question, saved as a comment on its Issue. The lead then:

1. starts every Issue the questions do not affect.
2. asks all the questions in one form in its terminal, while that work goes on. The first choice accepts all its recommendations. Nothing is chosen for you, and you can leave questions open.
3. waits 10 minutes. After that the form closes by itself.

A form that closed without an answer is never taken as a yes. The Issue, those it blocks and those the answer could affect keep waiting, and everything else goes on. The lead asks once more when there is nothing else left to do. Without an answer then either, the question is over for this run: its Issue is handed to you with the question, and the others that waited for it are not worked.

A question can also come up during the work. That Issue is set aside with its commits kept, and continues in the same worktree after your answer. The lead asks it once no other Issue can start or is being worked.

Your answers are saved as comments on the Issues too.

## Where the work is

Each Issue is worked in its own [Issue worktree](agents.md#agents-in-an-issue-worktree), on the branch its `work.branch` names. Your checkout is not touched. If files change there during the run, the lead tells you and leaves them alone.

**Merge finished branches while the run goes on.** Until a branch is merged, the Issues that depend on it, or that change the same files, do not start. If nothing else is left to do, the run ends with them listed as blocked. What counts as merged:

- **With a git remote:** the commit is in the remote's default branch (`upstream` before `origin`), as your checkout last fetched it. The run never fetches, so run `git fetch` after you merge on the server.
- **Without a remote:** the commit is in the branch checked out in the run's checkout.

A new worktree starts from the branch checked out in the run's checkout, so an Issue that depends on merged work starts only when the commit is in that branch too. After merging on the server, pull it.

When a branch the run handed to you is merged during the run, the run closes its Issue and starts what waited for it. When you merge after the run has ended, the next run closes the Issue. If kata refuses that close, the run leaves the Issue to you and lists it in the summary.

When no worktree can be made for one Issue, the lead tries again or fails it, and after the same refusal twice the Issue is skipped.

A run that starts later holds the same Issues back: each Issue closed on a commit carries a mark with that commit (`tern-kata.crunch.finished`), and what it blocks waits until the commit is merged. That goes by the commit itself, so merge the branch as it is: after a squash or a rebase the commit never arrives and the dependents keep waiting. To free them then, remove the mark from the blocker with `kata meta unset <ref> tern-kata.crunch.finished`.

To have finished work changed instead of merging it, reply on its Issue. The next run takes it up again on the same branch.

## Confirm the work with `--verify`

Without `--verify`, the lead reads each subagent's report and the run checks that the commit is on the Issue's branch. With it, a subagent that did not write a design checks it first and confirms or refutes the design comment. The run also sets kata's `verify.required` on each Issue it takes. The subagent posts a claim that names its commit, and the lead checks the work and confirms the claim. When the lead did the work itself, another agent has to confirm it. Kata counts a confirmation only from a different teammate name than the claim's, so the brief gives each subagent a name of its own to write under. Work without a confirmed claim stays open. The setting is put back when an Issue leaves the run open.

An Issue that had `verify.required` before the run is closed by these rules too, also without `--verify`.

## Follow, pause, resume and stop

While the Project has a run, `Shift+Z` shows its state, its options and its Issues, with these keys:

| Key | From a shell | Does |
|---|---|---|
| `P` | `tern-kata crunch pause` | Start nothing more. Subagents at work finish, and the run stays. |
| `P` | `tern-kata crunch` | Resume a paused run, with the options it was started with. |
| `S`, `T`, `G` | `tern-kata crunch --split`, `--tab`, `--background` | Resume a run whose lead is gone, with a new lead in that place. |
| `X` | `tern-kata crunch stop` | Start nothing more, and end the run once the Issues being worked are finished and the lead has accepted every closed one. |
| `Enter` | | Go to the lead's terminal |
| | `tern-kata crunch status [--json]` | Show where the run stands, with the reason for every Issue that waits or is left out. |

- To change the options, stop the run and start another one.
- Stopping ends the run at once when no Issue is being worked and the lead has accepted every closed one. If the lead still has to hear which subagent to stop, it ends right after that. A lead that does not answer keeps the Issues it works, as its subagents may still be at work: `crunch status` says so, and closing the lead's terminal ends the run. With nothing being worked, a silent lead does not hold it: the run ends and the summary lists the closes nobody accepted.
- Stopping a run whose lead is gone hands you the Issues that have work in them, with their branches, and releases the others.
- Closing the run's own Issue in kata stops the run in the same way, also a paused one.
- The run goes on with no kata Pane open: the plugin looks after it about every 10 seconds. When the lead goes quiet while there is something for it to do, the run sends it a message.
- The run's own Issue shows where the run stands in its metadata (`tern-kata.crunch.run`): the state, why it is paused and how many Issues are at each stage.

## When a run pauses by itself

The card and `tern-kata crunch status` name the reason. A pause does not use up an Issue's try, or a place under `--limit`. Fix the cause, then resume. The run does not check whether the cause is gone: if it isn't, it pauses again. After a resume the lead starts the subagents that stopped again, in their worktrees.

| Reason | What to do |
|---|---|
| The lead does not answer: it ran no command for 30 minutes after a message from the run reached it | Nothing was ended or released. The lead's next command resumes the run by itself; if none comes, look at its terminal and get it going again. |
| The lead cannot be reached: no message could be delivered to it for 30 minutes | The pause names the reason. Fix it, then resume. |
| The lead is gone: its terminal was closed or its program exited | Resume. A new lead continues the Issues being worked in their worktrees. Those with no commit and no change yet go back to prepared and are started again. |
| The model provider's usage limit is reached | Wait until the limit resets, or change the model. |
| The provider refused the login | Sign in to the provider in omp. |
| The model is not available | Choose another model for the agent. |
| No worktree can be made from the run's checkout: it is not in git, has no branch checked out, or the Project's binding is wrong | Fix the checkout or the binding. |
| kata could not be reached | Check the daemon with `kata daemon status`. |
| Three Issues in a row failed for the same reason | Read the reason, which often lies outside the Issues, such as a broken build. The three are tried again after you resume. |

A paused run never ends by itself. Only the pause for a silent lead lifts by itself, with the lead's next command.

## How an Issue ends

| End | What it means | In kata |
|---|---|---|
| Closed | The work is done, with the commit and its tests as evidence. The branch still has to be merged. | Closed as done |
| Handed over, finished | The work is done, but this repository does not count a local commit as done. Merge the branch. | Open, `needs-review`, `needs-human` with the branch |
| Handed over, needs you | Only you can go on. The message says why. | Open, `needs-review`, `needs-human` with the message |
| Skipped | Its one try failed, or its question got no answer. | Open and unowned. With an unanswered question also `needs-review` and `needs-human` |
| Passed | Another session claimed it first or took it over. | As that session left it |

Handed-over Issues show on the [Attention Page](pages-and-board.md).

The run checks every Issue it holds or has prepared that is closed as done. A close you make yourself is accepted and never reopened. One by an agent needs a commit on the Issue's branch past where the work started and a test, and under the rules of `--verify` also a confirmed claim that names the commit. Without them the run reopens the Issue and gives it back to its subagent. kata tells the two apart by the teammate name: a close without one is yours. An agent's claim is the run's when it is under a name the run knows, or kata-plugin records that a lead of the run delegated it to that subagent; otherwise another session has the Issue, and the run passes on it. A close the lead makes while it is preparing needs no commit. A close is accepted once: when the Issue is reopened and closed again, the new close is checked like the first. Another session's close, of an Issue it claimed or of one the run does not hold, is neither checked nor reopened, and the lead has nothing to accept. When the lead fails or hands over a closed Issue it has not accepted yet, the run reopens it first. A prepared Issue that is closed and then reopened is worked again. While a closed Issue's commits are not merged, what depends on it waits.

## When the run ends

A closed Issue waits for the lead to accept it: the lead reads the report and runs `finish`, or reopens the Issue and starts it again. An Issue you closed, or one the lead closed while preparing it, needs no accepting. A running run ends when the lead runs `next` with everything done and accepted; the run sends it a message when that is so. A run whose lead does not answer is [paused](#when-a-run-pauses-by-itself), never ended. A stopped run ends once nothing is being worked and every close is accepted, or when its lead is gone, or does not answer while nothing is being worked; the summary then lists the closes nobody accepted. A stopped run also waits until the lead has been told to stop the subagent of an Issue that was closed or taken over under it. While closes wait to be accepted, the card, `crunch status` and the run's Issue name them.

The run writes a summary as a comment on its own Issue, titled "Crunch run", and closes that Issue. The summary lists what was closed, handed over, needs you, is blocked and by what, was skipped and was left out, and the questions that got no answer. After a stop it also lists what was not started. Every Issue the run took is linked to it as related.

These stay after the run:

- the branches and worktrees, also of closed Issues. Remove a worktree with `Shift+W` on the Issue's Agent card or `tern-kata worktree remove <ref>`. While a run holds an Issue, its worktree cannot be removed.
- the designs, questions and answers, as comments on the Issues.
- the lead's terminal, until you close it.

## Together with kata-plugin

kata-plugin and its todo list work alongside a run:

- A subagent may close its Issue itself or leave it open for the run. Either works: when the commit is on the Issue's branch and the lead names a test that was run, the run closes the Issue.
- The plan Issues that the todo list makes are never taken as work.
- The lead adds an Issue to its todo list only after the run has started it. When a todo list claimed the Issue earlier, the start is refused with the `kata unassign` command that drops the claim.
