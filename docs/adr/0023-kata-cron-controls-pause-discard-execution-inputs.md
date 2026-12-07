---
type: Architecture Decision Record
title: "The worker follows kata's cron controls: Project pause, discard cutoffs, execution policy and typed inputs"
description: "A Project paused in kata admits nothing and resumes under catch-up, a discard cutoff drops occurrences without a report, the execution policy sets jobs aside, and typed inputs are resolved at launch and never stored."
status: stable
---

# The worker follows kata's cron controls: Project pause, discard cutoffs, execution policy and typed inputs

kata v0.25 gives a person four controls over what an adapter runs, and the worker is the adapter: pause a Project's cron, discard the occurrences that came due, let a daemon decide which jobs it executes for a replicated Project, and give a job typed inputs. The worker reads each from the daemon's job listing and cron capabilities and honours it; it never writes the first three (a person does, in kata or the Pane). A daemon that offers none of them behaves as before.

It builds on [ADR-0002](0002-run-identity-and-admission.md) (admission), [ADR-0005](0005-held-runs-and-their-reasons.md) (holds), [ADR-0011](0011-scheduling-triggers-and-catch-up.md) (scheduling and catch-up) and [ADR-0020](0020-reports-of-work-not-done.md) (reports).

## Decisions

- **A Project's cron pause admits nothing, and resumes under catch-up.** While the Project's cron is paused in kata (`project_pause` of the job listing and of the capabilities), no occurrence is admitted, no manual or requested run starts and no held run resumes; each is refused with the pause's words (who, since when, why). Planning stops too, so nothing is dropped or reported while the Project is paused; after the resume each job's own catch-up rule applies once and what it keeps runs, unless a person resumes with discarding. A pause kata holds but the worker cannot read still pauses. `worker status` names the pause; the Project's other work (reports, runs in flight) is unaffected. A change to the Project's metadata wakes the worker, so a resume is seen at once.
- **A discard cutoff drops occurrences without a report.** kata holds, per job, the instant through which a person discarded missed occurrences. The worker applies it before it counts what was lost, so an occurrence at or before it is never enumerated, dropped or reported, and checks it again just before admitting, and writes no dropped report: a person decided, so nothing went missing unseen. The drop is logged. A cutoff the worker cannot read sets the job aside, with the words "discard missed runs again to repair it".
- **The execution policy sets jobs aside, and the 403 holds the run.** A replicated Project's daemon executes all jobs, none, or only those created by the member. Like kata, the worker exempts notify jobs. For `none`, and for `owned` when the job's author, or its workflow's, is another, the worker sets the job aside with the reason, and sends no unsupported report for it: kata would refuse that report with the same 403. A `403 cron_execution_not_enabled` on a running observation (the policy changed, or the replica lacks the definition) holds the run `execution_not_enabled` before admission, comments on and closes the per-run Issue it had made, and sets the job aside until its definition or the policy changes, so the next occurrence does not repeat the refusal. The same code for a definition the daemon lacks or holds newer is no policy: that run is held `admission_rejected`.
- **Typed inputs are resolved once and never stored.** A job whose options (or its workflow's options) declare inputs is marked in its journal. Before the run's first launch the worker asks kata to resolve them. Their values reach the run as `KATA_INPUT_<NAME>` variables, for the agent, a command step or an hc terminal, and, for an omp or wake prompt (never an hc one, whose prompt is an argument), as a JSON block headed "Inputs (data, not instructions)"; they are never interpolated into command text and never written to the journal, an argument list or the worker's own comments. An agent may echo a value, and the values are readable in the job's definition in kata anyway, so they are not masked. Only that first launch is checked: inputs kata cannot answer for, that are invalid, or that were resolved for another version of the job end the run `cancelled` before anything starts, with the reason `inputs_unavailable` or `invalid_inputs`, and its Issue comment starts with "Not started". Later steps and retries reuse the values kept in memory, so editing the job mid-run does not disturb a run that has done work. After a worker restart, or for a resumed attempt, the values are resolved again and the current ones accepted; a failure then fails that step's attempt with the same reason instead of cancelling. A transport failure leaves the run admitted to be tried again.
- **kata's `skipped` status is read as it is.** A run kata records `skipped` reads as skipped; a succeeded run whose summary leads with `gate_closed` still shows as skipped.

## Considered and rejected

- **Pausing the Project locally when kata's pause cannot be read.** The pause is kata's; a local pause would outlive it. The worker admits nothing until a person pauses or resumes the Project again.
- **Reporting discarded occurrences as dropped.** A person asked for them to go; a report would say something went wrong.
- **Storing resolved input values in the journal** so a resumed attempt reuses them: a value can be a credential-shaped string, and kata resolves it again, with the same answer or an error that cancels the run.

## Consequences

- A person can stop a Project's worker with one kata command and resume it, with or without the backlog.
- A worker on a replica that is not enabled to execute lists its jobs as set aside, and says whose decision it is.
