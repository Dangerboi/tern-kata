---
type: Guide
title: Runs
description: Inspect job and workflow runs and their results.
generated: { by: codex/gpt-6.1-terra, at: "2026-12-19T18:50:45Z" }
---

# Runs

`3` in a Project opens the Runs Page. It lists the Project's **Runs**, newest first as kata lists them (by when each was first observed).

A Run is kata's record of one execution of a Cron job or workflow, written by whoever ran it: an adapter, a worker here or another machine's. The Pane shows what kata holds, whoever the executor was.

![The Runs Page with runs as cards, newest first, each with its status, and the selected run's facts beside them](../images/runs.png)

The heading reads `Runs 5`, with scope clauses `· job Nightly triage` while the list is narrowed to a job, `· status failed` while `T` narrows it to a status and `· older runs not shown` while `M` has more to read. On a kata v0.25 or newer daemon it also says how the Project's runs have gone over the last 30 days: `· 88% succeeded in 30 days` and, while the newest runs failed, `· 2 failed in a row` (narrowed to a job, that job's). The facts are left out when kata does not answer them. With none, the Page reads "No runs" / "Runs from jobs and workflows appear here."; narrowed to a job it reads "No runs" / "This job has not run yet." with an **All runs** button. Each card has:

- a status badge, the job's or workflow's name and, muted, the executor (its label, else the actor); the badge is `running`, `succeeded`, `skipped` (a run kata records as skipped: an occurrence that was dropped or skipped by a condition, or a run whose command step exited with its [skip exit](worker-reference.md#workflow-runs)), `failed`, `cancelled`, `held` or `unknown`. A running run that kata marks stale, because its executor stopped reporting, also has a warning `stale` badge, and its detail says `Stale since <time>`;
- the Issue the run is for, as a link ref (mono) and its title;
- a muted line with the reason in words and the first line of its summary, as in `Quota reached · the provider answered 429`; a held run shows its hold the same way, and a running run shows no summary line;
- when it started (`18:21`, or the date when it was not today) and how long it took (so far, while it runs).

Reason codes show as words: Quota reached, Login required, Interrupted, Launch not confirmed, No receipt from the agent, Process group not confirmed, Invalid prompt, Execution error, Admission rejected, Create rejected and Secret unavailable, for runs of [hc profiles](worker-reference.md#holds-of-hc-runs) Needs a person, No result from the agent, No activity, Agent did not start, Agent error, Agent lost, Terminal changed, Launch ambiguous and Timeout not confirmed (a run that failed on its timeout reads Timed out), for runs that [wake an agent already running](worker-reference.md#waking-an-agent-already-running) Wake not confirmed and Not delivered, Skip exit for a run whose [command step exited with its skip exit](worker-reference.md#workflow-runs), and for the worker's [reports of work not done](worker-reference.md#reports-of-work-not-done) Unsupported, Overlap skipped and Catch-up missed; a code a newer kata sends shows as it is. There are no `reason:` or `held:` prefixes.

## Skipped occurrences

On a kata v0.25 daemon those skips are also `skipped` Runs, one per job, condition and day (reason Condition skipped), which show in the list like any run. A job with [conditions](jobs.md#conditions) that skipped due occurrences shows them as **one row** at the top of the list, in both views: a warning badge with how many occurrences were skipped (`2 skips`, however many there are), a line with the latest skip's condition in words and its reason (`Daily run limit · <reason>`; the conditions read `No new commits`, `Daily run limit` and `Weekly run limit`), and `Not run · 18:26` for when that skip happened. The row comes from this machine's worker status (`tern-kata worker status` lists the same skips), not from kata: the worker keeps the skip records locally and a skipped occurrence starts no run (a v0.25 daemon gets one `skipped` Run per job, condition and day, nothing on an older one), so the count is the skips the worker still holds, bounded by how long it keeps its run journals.

The row is not a Run. It cannot be selected or opened, and `Enter`, `I`, `O`, `U`, `Shift+A` and `Shift+X` leave it alone; `J` and `K` move through the runs below it. The job filter (`F`, or `R` from the Jobs Page) narrows it to its job like the runs, and `/` matches it by job, condition and reason. With no worker running on this machine, or one that does not serve the Project, the Page shows runs only.

## Keys

| Key | Action |
|---|---|
| Enter or Tab | Open the detail; Enter reads the run from kata again |
| Esc or Tab | Back to the list (on the list, Esc first ends a search) |
| `I` | Open the run's Issue on the Issues Page, from the list or the detail (a run with no Issue leaves a Notice) |
| `F` | Narrow the list to the selected run's job, or show every run again |
| `T` | Narrow the list to one status, stepping through running, failed, skipped, succeeded, cancelled and unknown, then every status again. A kata v0.25 or newer daemon filters the read itself; an older one is read as before and the Pane keeps the matching runs of each page |
| `M` | Read the next older 100 runs |
| `/` | Search the loaded runs: type to keep the runs whose status, name, Issue, executor, start, duration, reason, hold or summary holds the text (case-insensitive); Enter keeps the search and returns to the list, Esc ends it and brings every run back. An empty result says so under the search |
| `Ctrl+R` | Read the newest page again |
| `O` | Open the omp session of a finished or held run of this machine in a new Tern tab |
| `U` | Resume the selected held run through the worker |
| `Shift+A` | Abandon a held run, or cancel a run still running (on kata v0.25, through kata's cancel request; Run now of a notify job, or on a daemon of unknown version, uses the worker's socket) |
| `Shift+X` | Mark a stale running run unknown (kata's reap, on kata v0.26 or newer); refused for a run that is not running or not stale, and by an older daemon ("this needs kata v0.26 or newer"); a second press while the reap is out does nothing. Any machine can reap; a worker that still has the run's journal (still running it, or restarting with it) sends its real result over the reap |
| `N` | Switch to the [since-you-last-looked mode](#since-you-last-looked), or back to the list of every run |
| `S` | In that mode, mark the runs that ended so far as seen (offered only once `seen.toml` was read without error) |

`R` on the [Jobs Page](jobs.md) opens the Runs Page filtered to the selected job.

## Since you last looked

`N` switches the Page to a mode that answers "what ran while I was away". `N` again brings back the list of every run, which stays the default. The mode is remembered for each Project, across Pane restarts.

In the mode the list has two halves around a **Now** line:

- Above it, the runs that ended since you last looked on this machine, newest first and highlighted: succeeded, failed, cancelled, `unknown` and held runs alike, drawn in the normal tone. A run still running has not ended and is not listed. A run that ended without an end time counts from when kata last updated it. A Project never marked seen lists every ended run it has read, and says "Nothing new yet." when there is none. While the runs are still being read it says "Loading runs…".
- Below it, the Project's next runs, the time first and then the job. A native job shows its next time, soonest first, worked out as on the [Jobs Page](jobs.md). A native cron job in the daemon's own zone (`Local`) shows `—` and "in the daemon's time zone", after the timed ones: kata fires it in the daemon's zone, not this machine's, so the Pane cannot say when. An adapter job shows `—` and "the worker starts it": only the worker knows when it starts it, so the Pane cannot say. A paused, archived or manual job is left out. While the jobs are being read it says "Loading next runs…"; with none it says "No scheduled runs."

The heading reads `Runs 6 · new since 2026-11-17 09:00` (with `· job <name>` while filtered). With nothing new the top half is one line, "Nothing new since 2026-11-17 09:00." (the time of the last mark, as `09:00` when it was today).

`S` marks the runs read so far as seen: the highlighted runs leave the list and the mark moves to the end of the newest ended run among them, not to the clock, so a run that ended before the key but was not read yet, or whose executor's clock is behind, still shows as new. With no ended run read the mark stays. While a job filter, a status filter or the Page search is on, `S` does nothing but say "Cannot mark runs seen: clear the job filter, the status filter and the search first, or it would also cover runs not shown.", because the mark is per Project and would also cover runs the list does not show. The mark is per machine, as kata has nowhere to keep it, so two machines disagree. It is `seen.toml` in tern-kata's config folder, beside `filters.toml`: one table per Project UID.

```toml
["01JABC..."]
seen = 2026-11-07T08:00:00Z
timeline = true
```

`seen` is the last mark and `timeline = true` is the remembered mode. The file is written atomically. A file that cannot be read is left alone: the Page says why in either view, `S` is not offered and nothing is saved until it is fixed.

### Folding

Up to eight new results are listed one by one. With more than eight, one job's ended runs fold into a single row: a neutral badge `3 runs` with the job's name, and a line with their counts by status and when the newest ended (`2 succeeded, 1 failed · last ended 18:26`). A failed run is never folded: it stays listed by itself, and so does a job's only run. A folded row cannot be selected; `N` brings back the list of every run, where each run can be opened.

`F` narrows the mode to the selected run's job, like the list, and the next runs to that job. `/` searches the new runs (before they fold) and the next runs by job name. `M` still reads older runs.

## Detail

Enter (or Tab) opens the **detail** as label and value rows: Status (`held` for a run held on this machine, never kata's `unknown`), Why (`Interrupted · the worker stopped while the agent ran`), Trigger (`request`, `scheduled` or `catchup`; marked `(derived)` when kata worked it out from the occurrence), Job, Workflow, Issue, Executor, Actor, Teammate, Started, Ended, Duration, Attempt (only above 1), Worker (only when it differs from Status), Not yet reported to kata, Summary (when it is not the Why detail), one `Step <key>` row per step of kata's structured summary (shown only when this machine's worker detail has no steps of its own) (status, then attempts, exit code, reason and the first line of its message), Model, Cost (`0.04125 USD`), Cache read and Cache write, Log (kata v0.26), Steps (`prompt · held`, no code), Output, Stderr, Tokens in and Tokens out. The ids kata holds (the run UID `tern-kata worker resume` takes, the occurrence, job and workflow ids and versions, the Issue UID and the session id) sit in a hovercard on the run's name. A resume the worker would refuse shows as a warning line above the rows: "Cannot resume yet: its hold is still being reported to kata." or "Cannot resume: <refusal>." At 140 columns and wider the detail sits beside the list, narrower only the focused column shows.

## Reading and filtering

- On the Runs Page `F` narrows the list to the selected run's job, or shows every run again. The filter stays, like the selection and the older runs already read, while another Page is shown and until the Project changes. A run of a workflow alone has no job to narrow to.
- kata lists at most 100 runs a page, filters them only by job (a run that names a workflow alone matches no job, and there is no filter by status or workflow) and names none of them by job or workflow. The Pane reads the newest 100, `M` reads the next older 100 and adds them, and it looks up each job's, workflow's and Issue's name itself. `Ctrl+R` and daemon events read the newest page again.
- The [Workflows Page](workflows.md) shows each workflow's latest run on its card and its latest runs in its inspector. It reads the Project's newest 100 runs and then older pages (up to 1000 runs) until every workflow has its latest run and the selected one the five its inspector lists: a workflow whose runs are all older than that shows none.

## Runs of this machine

A run whose executor label is this machine's worker's is also read from the worker's local state, over its control socket. A run of another executor shows only what kata holds.

- A **held** run (the worker could not prove what its agent did) shows the badge `held` and its hold in words on its card. The detail says why it is held, what the worker knew, whether `U` would be accepted and, when not, why. See [held runs](worker-reference.md#recovery-and-held-runs).
- The detail also lists the run's **steps** (kind and state, as `prompt · held`), the **tail of the agent's output** (its last assistant messages, at most 4 KiB), the end of its stderr while it runs or is held, and the omp session id (in the hovercard).
- While a run is running the page asks the worker every 2 seconds and reads the newest runs again, so the output grows and the status turns `succeeded` or `failed` without a key.

### Open the session, resume, abandon

- `O` opens the omp session of a finished or held run of this machine in a new Tern tab: `tern new tab --cwd <the run's checkout> -- omp --resume <session id> --session-dir <the run's session folder>`. The tab opens in Tern's session daemon and is not focused; the Notice says it opened. It is refused for a run still running, a run with no session, and a run of another machine. Needs `tern` and `omp` on the Pane's `PATH`.
- `U` resumes the selected **held** run through the worker and `Shift+A` abandons it, or cancels a run still running (on a kata v0.25 daemon it asks kata to cancel it, which the worker holding the run answers by stopping its agent's process group and recording the run cancelled, from any machine's Pane; on an older daemon, or one whose version is not known yet, only a run of this machine, through the worker's socket; Run now of a notify job also goes through the socket), like `tern-kata worker resume` and `abandon`. The worker's refusal (its Project's lease is held elsewhere, no free slot, the agent's process group is still present) is shown as the Notice, in the form "Cannot resume the run: <reason>." (the same for abandoning, running a job now and opening a session). Both are refused for a run that is not held and for a run of another executor.

The Runs Page needs a Project like the Board Page and ends when you switch to a Collection that is not a Project.
