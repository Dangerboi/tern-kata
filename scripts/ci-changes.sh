#!/usr/bin/env bash
# Writes code=false to $GITHUB_OUTPUT (stdout when unset) when a pull request changes only docs: Markdown files and files under
# docs/, apart from docs/adr/, whose frontmatter and index scripts/adr-index.sh checks. Anything else, and every push, writes
# code=true. CHANGELOG.md counts as docs: the binary embeds it as text for the What's new card, and no check reads it.
set -euo pipefail

# docs_only reads changed paths, one per line, and says whether there is at least one and all are docs.
docs_only() {
  local f any=false
  while IFS= read -r f; do
    [[ -n $f ]] || continue
    any=true
    [[ $f != docs/adr/* ]] || return 1
    [[ $f == docs/* || $f == *.md ]] || return 1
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
