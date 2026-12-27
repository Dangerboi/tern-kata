#!/usr/bin/env bash
# Checks run.sh's whole-job rerun on a real shard command line (not run in the suite; about 10 s): three steps in a scratch
# folder, the second failing once. The job must be reported FLAKY and rerun from its first step, each step once per run.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
# The shards make their folders under TMPDIR, which is the scratch folder, so removing it removes every artifacts folder too.
# `own` marks it as this script's, so if the check is killed `smoke/daemons.sh sweep-folders` can stop its daemons and remove it.
"$repo/smoke/daemons.sh" own "$work"
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/steps" "$work/bin"
(cd "$repo" && CGO_ENABLED=0 go build -buildvcs=false -o "$work/tern-kata" ./cmd/tern-kata)
for n in 01-a 02-b 03-c; do printf 'echo %s >>"$MARK"\n' "$n" >"$work/steps/$n.sh"; done
printf 'echo 02-b >>"$MARK"\nif [[ ! -e "$MARK.failed" ]]; then touch "$MARK.failed"; echo boom >&2; false; fi\n' >"$work/steps/02-b.sh"
# The functions come from run.sh itself; $0 inside them must be run.sh, as in a real run.
export TMPDIR=$work SMOKE_RUN_ID=$$ SMOKE_SHARD=1 SMOKE_BIN="$work/tern-kata" MARK="$work/mark" WORK="$work" REPO="$repo"
bash -c '
  bin_dir=$WORK/bin durations=$WORK/bin/durations extra_scripts=(worker-card.sh) repo=$REPO
  source <(sed -n "/^  load_now()/,/^  export SMOKE_RUN_ID/p" "$REPO/smoke/run.sh" | sed "\$d")
  source <(sed -n "/^  rerun_failures() {/,/^  if (( failed )); then/p" "$REPO/smoke/run.sh" | sed "\$d")
  timed "steps 01-03" "$0" "$WORK"/steps/01-a.sh "$WORK"/steps/02-b.sh "$WORK"/steps/03-c.sh || true
  rerun_failures
  [[ ! -s $bin_dir/final ]] || { echo "rerun left failures:"; cat "$bin_dir/final"; exit 1; }
' "$repo/smoke/run.sh" | tee "$work/out"
grep -q '^FLAKY 02-b.sh' "$work/out" || { echo "no FLAKY line" >&2; exit 1; }
grep -q '^  load average when it failed: ' "$work/out" || { echo "no load line" >&2; exit 1; }
grep -q "^  this run's servers running when it failed:" "$work/out" || { echo "no servers heading" >&2; exit 1; }
[[ $(paste -sd' ' "$MARK") == "01-a 02-b 01-a 02-b 03-c" ]] || { echo "unexpected steps run: $(paste -sd' ' "$MARK")" >&2; exit 1; }
echo "rerun-check ok"
