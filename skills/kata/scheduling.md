# Parking, deadlines and recurring work

Every flag is in `kata schedule --help`, `kata deadline --help` and `kata cron job create --help` (which carries full JSON examples); the job format is in kata's [cron reference](https://www.katatracker.com/docs/reference/cron/).

## Park and set deadlines

```bash
kata schedule <ref> 2026-11-01 --agent                   # hidden from ready/next until then; '-' clears
kata meta set <ref> someday true --json-value --agent     # parked without a date; kata meta unset <ref> someday
kata deadline <ref> 2026-11-15 --agent                   # shown, never hides the issue; '-' clears
```

- Dates are `YYYY-MM-DD`, local `YYYY-MM-DDTHH:MM`, or RFC 3339 with `Z`; words like `monday` are refused. Append `[<IANA zone>]` (`2026-12-10T09:00[America/New_York]`) to pin a zone; otherwise kata uses the issue's timezone, then the daemon's, then UTC.
- When the date arrives, the owner (or the author, if unowned) gets an inbox request.
- In `--json` rows read `scheduled_on_date` and `deadline_on_date`, the calendar dates in the issue's timezone, instead of converting `scheduled_on` yourself.

## Pick the mechanism

| Want | Use |
|---|---|
| The same issue comes back after it is done, on a calendar rule | A **recurrence** on the issue |
| A new child issue plus an inbox request every period, done or not | A **native cron job** on a parent issue |
| An agent runs a prompt on a schedule | A job for the tern-kata worker: [`worker-jobs.md`](worker-jobs.md) |

## Recurrences

```bash
kata schedule <ref> 2026-11-02 --repeat 'FREQ=WEEKLY;BYDAY=MO' --timezone Europe/Paris --agent
kata schedule <ref> --repeat - --agent      # stop
kata show <ref> --agent                     # rule, zone and next occurrence
```

- The issue becomes the first occurrence and its scheduled date moves to the first date, so a future start hides it from `ready` until then.
- With the `tern-kata` binary on `PATH` (`command -v tern-kata`), `tern-kata recur <ref> --frequency weekly --on mon,thu` does the same without an RRULE (see the `tern-kata` skill).
- Closing an occurrence `--done` creates the next one; `--wontfix`, `--duplicate-of` and `--superseded-by` create none, so the series stalls.
- A stopped issue can never recur again: start a new recurrence from a new issue. An issue that parents a cron job can't recur. Occurrences can't be `kata move`d.

## Native cron jobs

```bash
kata cron job create --parent <ref> --notify --recipient current-owner-or-author \
  --name "Weekly dependency review" --title "Review dependencies" \
  --cron "0 9 * * 1" --timezone UTC --enabled --overlap allow --catchup latest --json   # prints the job uid
kata cron job list --json
kata cron job show <job-uid> --json
```

- The parent stays open as the standing commitment. Each run adds a child titled `<title> — <UTC timestamp>` and an inbox request to the parent's owner (or author); clear it with `kata notify <child> --to <addr> --clear`.
- On a retry after an uncertain response, pass the printed uid with `--uid` and check `kata cron job show <uid>` first, so the job isn't created twice.
- `update`, `delete` and `restore` need the current `.job.definition_event_uid` from `show` (`--expected-event-uid <uid>`). `update` takes the whole definition again (`--file`) and fails without `--parent <ref>`. `kata cron job edit` opens an editor: leave it to people.
- Children carry `cron.occurrence` metadata and the parent `cron.progress.<job uid>`; kata refuses writes to both. Treat each child as that period's instance, not one-off work.
- Closing or deleting the parent, disabling or pausing the job (`kata cron job pause`) or archiving the project stops runs, silently. Reopening the parent or turning the job back on (`kata cron job resume`, or `enabled` true through `update`) with `catchup: "all"` creates every run missed meanwhile at once (about 30 for a daily job paused a month), so switch the job to `latest` or `skip` first unless that backlog is wanted.
- The daemon delivers runs, so it must be running.
