---
type: Guide
title: Crunch
description: Have a lead agent work through a Project's ready issues, and pause, resume or stop the run.
generated: { by: omp/claude-opus-5-6, at: 2026-12-31T10:20:00Z }
---

# Crunch

A Crunch run works through the ready Issues of one Project until none is left that it can work on. It starts one agent, the **lead**, in a terminal of its own. The lead prepares each Issue, asks you what only you can decide, and gives each Issue to a subagent, which works in a worktree on a branch of its own. By default a run never pushes, merges or opens a pull request: you merge the branches. [`--pr`](#open-pull-requests-with---pr) and [`--merge`](#merge-them-with---merge) change that.

To put agents on the children of one parent Issue, use a [Team](agents.md#teams) instead.

A run needs:

- omp, Claude Code, pi or Codex as the agent command in [`agent.toml`](agents.md#agenttoml). A run with another program is refused. See [Agent programs](#agent-programs).
- a checkout in git with a branch checked out, since each Issue gets a worktree.
- a kata connection that can write.

A Project has at most one run at a time on a machine. Another Project can have its own.

## Agent programs

The lead and, with `--full-agents`, each Issue's agent run the program the agent command names. The rules and options are the same for all four. What differs for a lead:

| | omp | Claude Code | pi | Codex |
|---|---|---|---|---|
| Works the Issues with | its subagents | its subagents (Agent tool) | agents of their own only | its subagents |
| Asks you with | its `ask` form, closed after 10 minutes | its question tool, with no time limit | the chat | the chat |
| Told the run's state after a compaction | yes | yes | yes | no |

- **pi has no subagents**, so a run with a pi lead needs `--full-agents` and is refused without it. The lead explores by itself, and `--verify`, which has a second subagent check each design, is refused.
- **A lead without a time limit on its question** asks only once nothing can be started, nothing is being worked and no pull request waits to be merged. The Crunch page takes answers meanwhile. A question asked in the chat is not asked again, and the run sends no reminder of it, until something changes. It counts as asked once the lead's turn ended normally: after a turn you interrupted, or one that failed, the lead is told to ask it again. A Claude Code question form that is open stays open until you answer or close it in the lead's terminal, also when you answered on the page.
- **A Codex lead** is not told about a compaction. Its first message tells it to run `tern-kata crunch-lead state` when it has lost track.
- What a lead works without is named when the run starts and on the run's card.

Messages, activity for [stuck agents](#stuck-agents) and pauses on a provider's usage limit, login or model error work with all four. Codex hands a message over only between its turns, and has no support on Windows.

The programs run with your own settings. tern-kata adds no permission or sandbox flag, so an agent that asks before it runs a command waits for you. Claude Code, pi and Codex may also ask on their first start in a folder whether you trust it: the agent waits until you answer in its terminal. Codex asks again for each new Issue worktree. A run with `--full-agents` says so when it starts. A Codex agent that waits for you to approve a command looks like one running it, so it is not called stuck.

## Start a run

**In the Pane:** press `Shift+Z` on the Issues Page or the [Crunch Page](#the-crunch-page), or click **Crunch** above the list (hidden in a narrow Pane), or choose **Crunch** in the Menu. The card holds the options. **Project** is the one shown, or the one of your folder when the list shows no single Project. You can choose any other that has no run. Under **Label** it names the Project's labels that start with what you typed: `↓`/`↑` pick one (with a preview shown they scroll that), and `Ctrl+Space` fills it in. **Preview** (`Ctrl+R`) shows what a run would work on, and **Split** (`Ctrl+S`), **Tab** (`Ctrl+T`) or **Background** (`Ctrl+G`) starts it with the lead in that place. A start that would find nothing to work on makes no run: the card opens again and says why, such as a label no open Issue has.

![The Crunch card for acme-shop: the Project field, "p" typed into Label with the labels payments (picked) and performance under it, then Lowest priority on P3, Every priority, Limit, Parallel and Verify, and the buttons Split, Tab, Background, Preview and Cancel](../images/crunch-card.png)

**From a shell**, in a folder bound to the Project:

```sh
tern-kata crunch --dry-run                      # what a run would do; starts nothing
tern-kata crunch                                # start, with the lead in a new tab
tern-kata crunch --label bug --priority P2 --limit 5 --parallel 2
tern-kata crunch --project shop --label bug     # the Project shop, from any folder
```

Without `--project` the command works on the Project of the folder you are in. `status`, `pause` and `stop` take `--project` too.

**The Project's folder.** A run needs the folder with the Project's code, and kata does not keep track of it. For a Project other than the one of your folder or Pane, tern-kata takes the first of these:

1. The folder its run already works in.
2. Its `checkout` in `agent.toml`, or else the first checkout `worker.toml` lists for it ([Agents](agents.md)).
3. A folder of that Project that you opened tern-kata in before, or ran `tern-kata crunch` in. It remembers the first one and keeps it while it is there, in `folders.json` in its state folder. Linked worktrees, ovnfs checkouts of a git repository and other folders whose git directory is elsewhere are not remembered: name those as `checkout`.

With none of them, or a `checkout` that is not a folder of that Project, the command is refused and says what to do. It also says when the daemon has no active Project of that name, unless a run of that name is recorded.

A start that would find nothing to work on fails with the reason, and `--dry-run` gives the same one.

| Option | On the card | Does |
|---|---|---|
| `--priority <P0-P4>` | Lowest priority | The least urgent priority to take, P3 unless you change it. `P2`, `p2` and `2` mean the same. |
| `--all` | Every priority | Take every priority, and Issues without one. Not together with `--priority`. |
| `--label <label>` | Label | Take only Issues with this label, and what blocks them. |
| `--limit <n>` | Limit | Start work on at most this many Issues. No limit unless you set one. Issues the lead closes while preparing do not count. |
| `--parallel <n>` | Parallel | Work on at most this many Issues at once, and prepare as many at once. No limit unless you set one. |
| `--verify` | Verify | Have a second agent confirm each Issue's work ([below](#confirm-the-work-with---verify)). |
| `--full-agents` | Full agents | Work each Issue with an agent in a terminal of its own ([below](#full-agents-with---full-agents)). |
| `--pr` | Pull requests | Push each finished branch and open a pull request ([below](#open-pull-requests-with---pr)). |
| `--merge` | Merge | As `--pr`, and merge the pull requests. |
| `--tab`, `--split`, `--background` | Tab, Split, Background | Where the lead opens. From a shell a new tab is the default, and `--split` needs `TERN_PANE`. |
| `--dry-run` | Preview | Show what a run would do, and which Issues carry a label that means something is still to settle (`needs-triage`, `needs-exploration`, `needs-review`). It reads kata, and with `--pr` or `--merge` GitHub, which tells whether you may merge, so it cannot tell what the lead will find out while preparing. |

Without `--limit` and `--parallel`, a run in a Project with many ready Issues can use a lot of your model quota. Look at the preview first.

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

A question can also come up during the work. That Issue is set aside with its commits kept, and continues in the same worktree after your answer. The lead asks it once no other Issue can start or is being worked. A pull request still to be merged can free more work, so a question is not over while one waits.

Your answers are saved as comments on the Issues too.

## The Crunch page

The Crunch Page (`7`) shows the run of the Project shown, and with no Project the runs of all. **New run…** (`N`) opens the start card, also while a run is on: you then choose another Project.

**Without a run** the Page lists the Project's last ten runs with what became of their Issues. `Enter` or a click opens a run's own ticket, with its summary.

**Runs in other Projects** are listed in both cases, with how many questions wait for you. A click shows that Project's run, and `S` goes from one to the next.

**While a run is on or paused**, the waiting questions come first, the one that holds up most at the top, each with its ticket, its findings, its choices with the recommendation marked, and the tickets it holds up. Below them is the state of the run: being worked, waiting on pull requests, waiting and for what, closed, handed over, skipped and left out.

![The Crunch Page with two waiting questions: the first, "Should the badge count items or products?", shows its findings and the choices "Count items everywhere (recommended)" and "Count products everywhere", with Own words, Put off and Take all recommendations; below, the two Issues that wait for an answer](../images/crunch-page.png)

| Key or button | Does |
|---|---|
| `←`/`→`, then `Enter`, or a click on a choice | Answer with that choice |
| `O`, **Own words** | Write your own answer |
| `P`, **Put off** | Leave the question for later. The lead asks it again once nothing else can be started or is being worked. Putting it off does not count as asking it. |
| `A`, **Take all recommendations** | Answer every listed question that has a recommendation and is not put off |

The keys act on the selected question, also when the list reorders. Once it is answered, replaced or gone, nothing is selected until you move. The same holds when another run comes onto the open Page, also after `S`. A question that changed since the Page was drawn is not answered, and the Notice says what changed. If your own words cannot be sent, the card stays with them, also when the run ends meanwhile.

An answer is written on the ticket and the lead is told which questions were answered. With `--full-agents` the ticket's own agent is told too, and waits for the lead to say when to go on. The first answer counts: a form the lead has open stays open, and its answer to the same question is refused with the first one. A question that replaces another says which one, and only the new one can be answered.

A waiting question raises an Attention request on its ticket (one per ticket, at your inbox), so it also shows on the [Attention Page](pages-and-board.md). It is cleared when the ticket's last question is settled or the run ends. A request someone else wrote there is left as it is.

On a read-only connection, and for a run another person started, the Page shows the run and its actions are off with the reason.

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

A run with `--pr` also counts work as merged when its pull request is, however it was merged. A run without it asks GitHub too about an Issue that an earlier run left on a pull request, and only reads: after a squash or a rebase it closes the Issue, and what depends on it waits until you have pulled the merge. Without a `gh` that can tell, or while GitHub names no merge commit for a merged pull request, the Issue is left open, and the run says why and does not wait for it. A blocker in another Project that has a pull request also counts once that merge is in its own repository's default branch as last fetched.

## Open pull requests with `--pr`

The run pushes each finished branch to `origin` and opens a pull request for it. When the checkout has an `upstream` remote, as in a fork, the pull request is opened in that repository, else in origin's. It goes into the repository's default branch.

This needs a GitHub `origin` remote and a `gh` that is logged in and can reach the repository. Without them the run is refused before it claims anything. Without `--pr` the run never pushes, and runs `gh` only to read the pull request an earlier run left.

For each Issue:

1. When its agent is done, the lead does the repository's own review and gate steps in the worktree.
2. `tern-kata crunch-lead pr` pushes the branch, with your push hooks, never forced. It refuses a worktree with uncommitted changes and a head that is not the finished commit or built on it. The run never takes over a pull request it did not open: one already open for the branch, or going into another branch, is named and parked for you to merge. With `--verify`, a commit made after the confirmation has to be confirmed before it is pushed.
3. The Issue's `work.pr_url` names the pull request. The run releases the Issue and parks it there for you to merge. The end summary lists these pull requests.

Issues that depend on a parked Issue wait until the pull request is merged. The run closes every Issue itself, so `--closes` has no effect. With `--verify`, the confirmation is checked before anything is pushed.

The run fetches the default branch when it starts and after it sees a merge, and starts each new Issue branch from what it fetched, so commits you have not pushed are not part of it. A branch that exists already stays where it is. Your checked-out branch and your files are not changed.

## Merge them with `--merge`

`--merge` does what `--pr` does, and then merges the pull requests the run opened, so that a chain of dependent Issues can finish in one run. It needs write access to the repository the pull requests go to: with less, the run says so at the start, opens the pull requests and leaves them parked.

The run merges one pull request at a time, and looks at each on GitHub at most once a minute. It merges only when all of this holds in one fresh read:

- it is open, not a draft, and goes into the default branch
- its head is the commit the run pushed
- every check has finished and passed (skipped and neutral count as passed), and no workflow run of the head is queued or running. A head without any check counts as unchecked while the latest commit of the base, or another pull request of the run, has checks
- under `--verify`, or where the Issue asks for verification, the confirmation of its commit still stands, and no question about the Issue is open
- at least two minutes have passed since the push, and two looks a minute or more apart found the same passed checks
- each reviewer's last approval, request for changes or dismissal is no request for changes, whatever they commented or were asked again since, and a required approval is there
- it has no conflict, is not behind its base, and GitHub's own merge state agrees

The merge uses the first of squash, merge commit and rebase that the repository allows. It is refused if the head moved after the read, or the pull request was made a draft. To hold one back, make it a draft, ask for changes or pause the run. A pause, a stop, a hand-over or a question given while the run prepares a merge calls it off. Once the merge call has gone to GitHub it cannot be held back: a pause or a stop then says that a merge is under way, and the lead cannot hand the Issue over until it is through. GitHub lets a closed pull request be merged, so closing one in the seconds in which the run merges it does not stop the merge. The run never uses `--admin` or `--auto`, skips no hook and changes no branch rule. After a merge it fetches the base, closes the Issue with the pull request as evidence, and starts what waited for it.

When a pull request cannot merge as it is, the lead is told what to do, then pushes again with `tern-kata crunch-lead pr`:

| What happened | What the lead does |
|---|---|
| The branch is behind the base | Merges the base into the branch and runs the checks |
| It conflicts with the base | Merges the base, resolves the conflicts and runs the checks |
| A check failed | Fixes the cause. There is one such round: if a check fails again, the Issue is handed to you |
| Somebody else pushed to the branch | Merges what was pushed, reads it and runs the checks |

These stay for you to merge, whatever their checks say. The pull request is parked, and the end summary names the files or the reason:

- it changes CI, release or publish steps, credentials, permissions, git hooks, or the hooks and settings of agents (such as `.github/workflows/`, `ci/`, `CODEOWNERS`, `.husky/`, `.claude/`, `.omp/`, `.agents/`), a renamed file under either name. Git hooks count wherever they lie: by their names (such as `pre-push`), in any `hooks` folder, and in the folder `core.hooksPath` names. A `hooks` folder of application code counts too
- it changes what a `package.json` runs or publishes: its scripts, hook tools, publish and release settings, or version. One that cannot be read counts as changed
- the run found it ready three times and could not merge it: GitHub refused, or reading it took more than five minutes (not counted when the machine slept during the read, or just after a sleep or a pause)
- its list of files cannot be read in full
- the run did not open it
- its base takes pull requests through a merge queue
- GitHub has blocked the merge for ten minutes with nothing running
- GitHub has refused for ten minutes to let the run read it (this and the other ten-minute limits start over after a pause, or when the machine slept)
- a check that ran on an earlier head has not run on this one ten minutes after the push, or no check ran at all where the repository has them
- a question about its Issue was not answered

A pull request you merge yourself is noticed, and its Issue closed, also one the lead handed over or failed. If GitHub says it is merged but no merge commit of it shows in the base for ten minutes (a rewritten base never gets it), the Issue is handed to you to check. One you close without merging is handed back to you, and so is one merged into another branch or without the commit the run pushed. They are watched while the run is on or stopping, and looked at once more when it ends.

A pause merges nothing and leaves the pull requests open. A stop, or the end of the run, leaves those still open parked for you.

## Full agents with `--full-agents`

By default the lead works each Issue with a subagent of its own. With `--full-agents`, or "Full agents" on the start card, each started Issue gets an agent of its own in a terminal, in that Issue's worktree. Its program is the one the agent command names when the Issue is started. The terminals open in the background (the hidden `kata agents` session); open one to watch the agent or write to it. The lead still explores with subagents.

The lead writes each agent's task, and the agent reports with a comment on its Issue and a message to the lead. The same checks close an Issue, `--verify` included.

- **They go on without the lead.** When the lead stops, the run pauses and nothing new starts, but the agents already at work carry on. A resumed run's new lead takes over the ones still running and starts none twice.
- **A closed terminal is noticed** once Tern has not listed it for a minute, as for Team agents. If the work was not finished, the lead checks what was done, and either finishes it or starts a new agent in the same worktree. That happens once for each Issue: if the new agent goes too, the Issue is finished or handed to you.
- **Waiting for them is not silence.** A lead that only waits for its agents does not count as [silent](#when-a-run-pauses-by-itself) for not answering a reminder that nothing changed. Once there is something for it to do, such as an agent that has reported or whose terminal is gone, it does.
- **`stop` waits for them.** When the lead is gone, it waits for an agent only while it works: once the agent has shown no work for two checks, or its work is finished, you are handed the Issue with its branch and told which terminal it is in. A comment from the agent alone does not end the wait.
- **An Issue the run lets go of while its agent still runs** says so, with the terminal, so that nothing commits there unseen: handed over, parked on its pull request, set aside, merged by someone else or passed to another session.
- **After a provider error** a resume tells the agents to go on, also when the run was paused for another reason at the time.
- **A provider error in any of them pauses the run**, as one in the lead does.
- **The run closes no terminal.** With a kata Pane open, one you have not opened closes once its Issue is closed and its agent is idle or has exited, as for any [Background agent](agents.md#background-agents). Close the others yourself.

Each full agent is a whole session of its program, so a run with them uses considerably more memory than one with subagents. omp's limit on subagents does not apply to omp ones, and there is no other cap unless `--parallel` sets one.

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
- Stopping a run whose lead is gone hands you the Issues that have work in them, with their branches, and releases the others. With `--full-agents` it first waits for the agents still at work.
- Closing the run's own Issue in kata stops the run in the same way, also a paused one.
- The run goes on with no kata Pane open: the plugin looks after it about every 10 seconds. When the lead goes quiet while there is something for it to do, the run sends it a message.
- The run's own Issue shows where the run stands in its metadata (`tern-kata.crunch.run`): the state, why it is paused and how many Issues are at each stage.

## Stuck agents

While an agent works on an Issue, the run looks every 5 minutes for a new commit, a change to a file in its worktree, a new comment on the Issue and activity that the agent's program reports. A tool call that is still running counts as activity, so a long build or test is not stuck. An agent that ended its turn to wait for background work counts as at work for up to an hour: a dev server left running would otherwise hide a hung agent for good.

- **A report.** An agent that commented on the Issue has something for the lead to read, also when others commented after it, and is not called stuck until the lead has been told. From then on the checks count again, since a comment does not show that the agent is still alive.
- **Finished work.** Once `finish` has taken an Issue's work, it is not stuck, however long the review and gate steps before `pr` take.
- **A pull request being put right.** Once the lead has been told to mend one, that work is checked, recovered and handed over like the first work, and `stop` waits for it. An open question about the Issue stops the mend, and the checks with it.
- **A first-start dialog.** A Claude Code or Codex full agent that waits for you to trust its folder or close an update notice has not started. The lead is told so, with the terminal, and no recovery is used up.

After two looks in a row without any of these, the lead is told to look at what the agent does. It gets one recovery: the lead tells it to go on, or starts another agent in the same worktree. If there is still no progress, the lead stops the agent and hands you the Issue with its branch. The run itself never stops an agent.

A paused run is not looked at, and after a resume or after the machine slept the run starts counting again.

When the lead's context is compacted, it gets the state of the run again and is told to check which of its subagents still run before it starts anything.

## When a run pauses by itself

The card and `tern-kata crunch status` name the reason. A pause does not use up an Issue's try, or a place under `--limit`. Fix the cause, then resume. The run does not check whether the cause is gone: if it isn't, it pauses again. After a resume the lead starts the subagents that stopped again, in their worktrees.

| Reason | What to do |
|---|---|
| The lead does not answer: it ran no command for 30 minutes after a message from the run reached it | A lead whose question form is open, or that waits inside its turn for a subagent (Claude Code and Codex), does not count as silent for up to 4 hours of one wait. A wait for a subagent stops counting once an agent is [stuck](#stuck-agents): the lead then has 30 minutes from that, and the pause names the agent's Issue. An open question form keeps its 4 hours. Its program says every minute that it waits; 30 minutes after it last did, the lead counts as silent. Only time in which tern-kata watched the run counts: after the machine slept, the 30 minutes and the 4 hours start over. Nothing was ended or released. The lead's next command resumes the run by itself; if none comes, look at its terminal and get it going again. |
| The lead cannot be reached: no message could be delivered to it for 30 minutes | The pause names the reason. Fix it, then resume. A lead without an address cannot be fixed: close its terminal first, and the resume starts a new one. |
| The lead is gone: its terminal was closed or its program exited | Resume. If its program exited and its terminal is still open, you can also run the lead's own line again in any shell: the run goes on with it by itself. A new lead continues the Issues being worked in their worktrees. Those with no commit and no change yet go back to prepared and are started again. |
| The model provider's usage limit is reached | Wait until the limit resets, or change the model. |
| The provider refused the login | Sign in to the provider in the agent's program. |
| The model is not available | Choose another model for the agent. |
| No worktree can be made from the run's checkout: it is not in git, has no branch checked out, or the Project's binding is wrong | Fix the checkout or the binding. |
| kata could not be reached | Check the daemon with `kata daemon status`. |
| GitHub could not be reached for ten minutes while a `--merge` run waited to merge | Check `gh auth status` and your connection. |
| Three Issues in a row failed for the same reason | Read the reason, which often lies outside the Issues, such as a broken build. The three are tried again after you resume. |

A paused run never ends by itself. Only the pause for a silent lead lifts by itself, with the lead's next command. Running the lead's line again in another shell also lifts a pause for a lead that is gone, silent or cannot be reached.

## How an Issue ends

| End | What it means | In kata |
|---|---|---|
| Closed | The work is done, with the commit and its tests as evidence. The branch still has to be merged. | Closed as done |
| Handed over, finished | The work is done, but this repository does not count a local commit as done. Merge the branch. | Open, `needs-review`, `needs-human` with the branch |
| Handed over, needs you | Only you can go on. The message says why. | Open, `needs-review`, `needs-human` with the message |
| Parked | With `--pr`: the pull request is open and waits for you to merge it. | Open and unowned, with `work.pr_url` |
| Skipped | Its one try failed, or its question got no answer. | Open and unowned. With an unanswered question also `needs-review` and `needs-human` |
| Passed | Another session claimed it first or took it over. | As that session left it |

Handed-over Issues show on the [Attention Page](pages-and-board.md).

The run checks every Issue it holds or has prepared that is closed as done. A close you make yourself is accepted and never reopened. One by an agent needs a commit on the Issue's branch past where the work started and a test, and under the rules of `--verify` also a confirmed claim that names the commit. Without them the run reopens the Issue and gives it back to its subagent. kata tells the two apart by the teammate name: a close without one is yours. An agent's claim is the run's when it is under a name the run knows (a lead's, a subagent's, or that of an agent the run started for the Issue), or kata-plugin records that a lead of the run delegated it to that subagent; otherwise another session has the Issue, and the run passes on it. A close the lead makes while it is preparing needs no commit. With `--pr` a close by an agent is taken back, since only the merge finishes the work; an Issue waiting for its pull request goes on waiting for it, and the lead is told once. A close is accepted once: when the Issue is reopened and closed again, the new close is checked like the first. Another session's close, of an Issue it claimed or of one the run does not hold, is neither checked nor reopened, and the lead has nothing to accept. When the lead fails or hands over a closed Issue it has not accepted yet, the run reopens it first. A prepared Issue that is closed and then reopened is worked again. While a closed Issue's commits are not merged, what depends on it waits.

## When the run ends

A closed Issue waits for the lead to accept it: the lead reads the report and runs `finish`, or reopens the Issue and starts it again. An Issue you closed, or one the lead closed while preparing it, needs no accepting, and neither does one closed because its pull request is merged: the lead ran `finish` before it opened it. A running run ends when the lead runs `next` with everything done and accepted; the run sends it a message when that is so. A run whose lead does not answer is [paused](#when-a-run-pauses-by-itself), never ended. A stopped run ends once nothing is being worked and every close is accepted, or when its lead is gone, or does not answer while nothing is being worked; the summary then lists the closes nobody accepted. A stopped run also waits until the lead has been told to stop the subagent of an Issue that was closed or taken over under it. While closes wait to be accepted, the card, `crunch status` and the run's Issue name them.

The run writes a summary as a comment on its own Issue, titled "Crunch run", and closes that Issue. The summary lists what was closed, handed over, needs you, is blocked and by what, was skipped and was left out, and the questions that got no answer. After a stop it also lists what was not started. Every Issue the run took is linked to it as related.

For an Issue handed to you as finished, the summary and the message on the Issue name the branch and the folder it was made in. The branch of a git worktree is in your repository already. An ovnfs checkout has a repository of its own: `git fetch <folder> <branch>:<branch>`, run in your repository, brings the branch over. Take another name after the colon when you have that branch already.

These stay after the run:

- the branches and worktrees, also of closed Issues. Remove a worktree with `Shift+W` on the Issue's Agent card or `tern-kata worktree remove <ref>`. While a run holds an Issue, its worktree cannot be removed.
- the designs, questions and answers, as comments on the Issues.
- the lead's terminal, until you close it. One started in the background that you have not opened is closed by an open kata Pane once the lead is idle.

## Together with kata-plugin

kata-plugin and its todo list work alongside a run:

- A subagent may close its Issue itself or leave it open for the run. Either works: when the commit is on the Issue's branch and the lead names a test that was run, the run closes the Issue.
- The plan Issues that the todo list makes are never taken as work.
- The lead adds an Issue to its todo list only after the run has started it. When a todo list claimed the Issue earlier, the start is refused with the `kata unassign` command that drops the claim.
