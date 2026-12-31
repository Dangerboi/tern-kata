#!/usr/bin/env bash
# Runs the project's checks: static (gofmt, go vet and golangci-lint for Linux and Windows, every Luau test (test/*_test.luau) with the
# luau command line, no merge conflict markers in tracked files, the ADR frontmatter and index (scripts/adr-index.sh --check), the CI job lists (.github/ci/check-legs.sh, needs jq), the build and the release cross-builds), test (go
# test, and bun test for the omp extension) or smoke (smoke/run.sh); no argument runs all three.
# `static` takes an optional part, so CI can run the parts in separate jobs: linux (gofmt, go vet and golangci-lint for Linux), windows
# (go vet and golangci-lint for Windows), rest (the Luau tests, the conflict markers, the ADR index, the CI job lists, the build and the cross-builds);
# no part runs all of them.
# The static checks run side by side; each prints "CHECK <name> ok" or "CHECK <name> FAIL" (after its output) when it ends.
# Every mode ends with one line: "CHECKS ok", or "CHECKS FAIL: <names>" (static: the failed checks; test, smoke, all: the failed group).
# CHECK_OUT (default: a temporary folder, deleted on exit) receives the go test -json stream as gotest.jsonl and each static
# check's output under log/.
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
cd "$repo"
export CGO_ENABLED=0
if [[ -n ${CHECK_OUT:-} ]]; then
  out=$CHECK_OUT
else
  out=$(mktemp -d)
  trap 'rm -rf "$out"' EXIT
fi
mkdir -p "$out/log"

check() { # check <name> <command...>: starts the check in the background and adds it to pids
  local name=$1
  shift
  (
    if "$@" >"$out/log/$name" 2>&1; then
      printf 'CHECK %s ok\n' "$name"
    else
      cat "$out/log/$name"
      printf 'CHECK %s FAIL\n' "$name"
      : >"$out/log/$name.fail"
      exit 1
    fi
  ) &
  pids+=($!)
}
gofmt_clean() {
  local unformatted
  unformatted=$(gofmt -l cmd internal)
  [[ -z $unformatted ]] || { printf '%s\n' "$unformatted" >&2; return 1; }
}

luau_tests() {
  local t
  for t in test/*_test.luau; do luau "$t" || return 1; done
}

no_conflict_markers() {
  local hits
  hits=$(git grep -nE '^(<<<<<<<|>>>>>>>) ' -- . ':!*.patch' || true)
  [[ -z $hits ]] || { printf 'unresolved merge conflict:\n%s\n' "$hits" >&2; return 1; }
}

static() {
  local part=${1:-all} status=0 pid pids=()
  rm -f "$out"/log/*.fail # a kept CHECK_OUT still holds the markers of earlier runs
  if [[ $part == all || $part == linux ]]; then
    check fmt gofmt_clean
    check vet-linux go vet ./...
    # The two lints share golangci-lint's cache, which takes concurrent writers; the flag lifts the one-run-at-a-time lock.
    check lint-linux golangci-lint run --allow-parallel-runners ./...
  fi
  if [[ $part == all || $part == windows ]]; then
    check vet-windows env GOOS=windows go vet ./...
    check lint-windows env GOOS=windows golangci-lint run --allow-parallel-runners ./...
  fi
  if [[ $part == all || $part == rest ]]; then
    check luau-tests luau_tests
    check conflict-markers no_conflict_markers
    check adr-index scripts/adr-index.sh --check
    check ci-legs sh .github/ci/check-legs.sh
    check build go build -o /dev/null ./cmd/tern-kata
    for os in linux darwin windows; do
      for arch in amd64 arm64; do
        check "cross-$os-$arch" env GOOS="$os" GOARCH="$arch" go build -trimpath -o /dev/null ./cmd/tern-kata
      done
    done
  fi
  for pid in "${pids[@]}"; do wait "$pid" || status=1; done
  return "$status"
}

failures='
  [.[] | select(.Action == "fail") | [.Package, .Test]] as $failed
  | .[]
  | select(
      .Action == "build-output"
      or (.Action == "output" and ([.Package, .Test] | IN($failed[])))
    )
  | .Output
'
tests() {
  go test -json ./... >"$out/gotest.jsonl" || { jq -js "$failures" "$out/gotest.jsonl"; return 1; }
  bun test internal/data/ompext internal/data/piext internal/data/claudeplugin
}

smoke() { ./smoke/run.sh; }

failed=()
group() { # group <name> <function> [argument...]: runs it, recording the group's name when it fails
  local name=$1
  shift
  "$@" || { failed+=("$name"); return 1; }
}
case ${1:-all} in
  static)
    case ${2:-all} in all|linux|windows|rest) ;; *) printf 'usage: scripts/check.sh static [linux|windows|rest]\n' >&2; exit 2 ;; esac
    group static static "${2:-all}" || true ;;
  test) group test tests || true ;;
  smoke) group smoke smoke || true ;;
  all) group static static && group test tests && group smoke smoke || true ;;
  *) printf 'usage: scripts/check.sh [static [linux|windows|rest]|test|smoke|all]\n' >&2; exit 2 ;;
esac
if (( ${#failed[@]} )); then
  if [[ ${1:-all} == static ]]; then
    names=
    for marker in "$out"/log/*.fail; do
      [[ ! -e $marker ]] || names+="${names:+ }$(basename "$marker" .fail)"
    done
    failed=("${names:-static}")
  fi
  printf 'CHECKS FAIL: %s\n' "${failed[*]}"
  exit 1
fi
printf 'CHECKS ok\n'
