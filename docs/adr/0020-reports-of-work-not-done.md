# Work a job's author expected and did not get is reported to kata as a Run

A job the worker sets aside, and scheduled occurrences its overlap gate or catch-up drops, used to be visible only on the worker's machine: in `worker status`, `worker doctor`, its log and that machine's Jobs Page. From another machine, from `kata tui` or to an agent reading runs, a job that cannot run looked like one that is not due. The worker now writes both to kata as Runs, the way herdr-kata does (its jobs.md "Dropped occurrences" and "Unsupported definitions", operations.md "Unsupported report delivery").

This builds on [ADR-0011](0011-scheduling-triggers-and-catch-up.md) (set aside individually, the checkpoint and catch-up), [ADR-0007](0007-capacity-and-overlap.md) (the Overlap gate) and [ADR-0006](0006-crash-recovery-and-journals.md) (journals and replay-safe observations).

## Decisions

- **Unsupported report: adopt.** A job the worker would run but sets aside for its definition or for `worker.toml` gets one `failed` Run whose summary is `reason: unsupported` and the reason on the next line (line breaks become spaces, at most 4 KiB). It names the job's version and, when the job runs a workflow kata holds, the workflow's version. It is made once per job version, workflow version and reason: a changed cause reports again, a cause already reported does not, even after a restart. A job keyed to another adapter, disabled or archived is not the worker's and gets none, and neither does a job whose workflow could not be read for a reason other than kata not holding it, since that cause is passing.
- **Dropped report: adopt.** Each plan that drops scheduled occurrences writes one `cancelled` Run per job and reason: `reason: overlap_skipped` for occurrences that were already waiting while the job's own run held its `forbid` gate, `reason: catchup_missed` for the rest (catch-up policy, grace, the 7-day and 100-occurrence bounds). The next line counts them with the first and last instant, and says when occurrences before the 7-day window were not counted. Its occurrence key is the oldest dropped instant. Pending work a changed definition or a moved Issue date supersedes is not a drop, nor is a run request refused. A job set aside reports no drops: its unsupported report already says why nothing runs.
- **No Issue, no notification, no slot.** A report has no Issue, sends no inbox request and reserves no slot or gate. It is not a run journal, so the auto-pause count and the Runs a Pane opens a session for never see it.
- **A durable outbox apart from the run journals: adopt.** Each report is a file in `projects/<project uid>/reports/`, named by its identity (job, version and reason; or job, reason and first dropped occurrence), holding the observation frozen before it is sent. The worker sends pending reports on each schedule tick while it holds the Project's lease, the one tried longest ago first, as saved until kata answers. Kata replays an identical observation, so an answer lost on the way is sent again without making a second Run; a conflict is read back and counts as delivered only when kata holds the same status and summary. A refusal (a definitive 4xx or other evidence under that Run) marks the report refused: it is kept, listed by `worker status`, and never sent again. Any other failure leaves it pending and ends the pass.
- **A dropped report is saved before the checkpoint.** It carries the job's checkpoint after the drop. A restart between the two starts the job from the report's checkpoint, so the same occurrences are neither dropped nor reported twice.
- **Keep the barriers.** A delivered unsupported report stays, since its file is what stops the same report being made again. A delivered dropped report is removed after the run journals' retention (14 days); its checkpoint was saved long before.

## Considered and rejected

- **Writing the reports through the run journals:** a journal reserves a slot, may close a gate and is recovered as a run; a report is none of these.
- **A report per dropped occurrence:** an every-minute job blocked by a long run would write a Run a minute for each.
- **herdr-kata's failure alerts on a daily carrier Issue** for existing-Issue jobs. herdr-kata needs the carrier because it never writes to a job's existing Issue; tern-kata already comments there and notifies held runs on it (ADR-0005). Instead a failed run sends an Attention request on its own Issue, per-run or existing, to the Issue's owner or author, through the same journaled notify intent a held run uses: no Issue per job per failing day.

## Consequences

- Kata's Runs Page, `kata tui` and agents reading runs see a set-aside job as `failed` with its reason, and a dropped occurrence as `cancelled`, from any machine.
- A refused report needs a person: `worker status` names it, and deleting its file while the worker is stopped lets an unsupported report be made again under a new Run uid. A refused dropped report is only a record; deleting it does not resend it.
- An every-minute job that its own long run keeps blocking writes a dropped Run each time the worker plans it, about once a minute.
