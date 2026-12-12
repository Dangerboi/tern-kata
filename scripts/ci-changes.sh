#!/usr/bin/env bash
# Writes code=false to $GITHUB_OUTPUT (stdout when unset) when a pull request only edits or adds docs: Markdown files at the
# repo root, and Markdown files and PNG images under docs/, apart from docs/adr/, whose frontmatter and index
# scripts/adr-index.sh checks. Anything else, and every push, writes code=true. An edit to CHANGELOG.md counts as docs: the
# binary embeds it (changelog.go) as the What's new card's text, and no check reads that text; a deleted or renamed file
# counts as code, as the build may embed it.
set -euo pipefail

# docs_only reads changed paths, one per line, and says whether there is at least one and all are docs.
docs_only() {
  local f any=false
  while IFS= read -r f; do
    [[ -n $f ]] || continue
    any=true
    [[ -e $f ]] || return 1
    [[ $f != docs/adr/* ]] || return 1
    [[ ($f == docs/* && ($f == *.md || $f == *.png)) || ($f == *.md && $f != */*) ]] || return 1
  done
  $any
}

code=true
if [[ ${GITHUB_EVENT_NAME:-} == pull_request ]]; then
  # The checkout is the pull request's merge commit, whose first parent is the base branch's tip. --no-renames lists both names
  # of a renamed file.
  changed=$(git diff --name-only --no-renames HEAD^1 HEAD)
  if docs_only <<<"$changed"; then
    code=false
  fi
fi
echo "code=$code" >>"${GITHUB_OUTPUT:-/dev/stdout}"
