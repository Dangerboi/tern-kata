#!/usr/bin/env bash
# Writes docs/adr/index.md from the frontmatter of each ADR (docs/adr/NNNN-*.md). With --check it writes nothing and fails when an
# ADR's frontmatter breaks the rules in docs/agents/domain.md or index.md differs from what it would write.
# docs/adr/ is an Open Knowledge Format (https://okf.md/spec/) v0.3 bundle: each ADR is a concept, index.md its bundle-root index.
set -euo pipefail

cd "$(dirname "$0")/.."
dir=docs/adr
index=$dir/index.md
# generated: who made the last content edit and when, as `{ by: <producer>/<model>, at: <UTC time> }` or `{ by: human:<login>, at: … }`.
generated_re='^\{ by: (human:[A-Za-z0-9_-]+|[A-Za-z0-9._-]+/[A-Za-z0-9._/:@-]*[A-Za-z0-9]), at: [0-9]{4}-[01][0-9]-[0-3][0-9]T[0-2][0-9]:[0-5][0-9]:[0-5][0-9]Z \}$'
type_name='Architecture Decision Record'

problems=()
entries=
fail() { problems+=("$f: $*"); }

for f in "$dir"/*.md; do
  name=${f##*/}
  [[ $name == index.md ]] && continue
  [[ -s $f ]] || { fail 'is empty'; continue; }
  type= title= description= status= superseded_by= generated= heading=
  state=start
  while IFS= read -r line; do
    case $state in
      start)
        [[ $line == --- ]] || { fail 'does not start with a --- frontmatter line'; break; }
        state=frontmatter
        ;;
      frontmatter)
        if [[ $line == --- ]]; then
          state=body
          continue
        fi
        if [[ ! $line =~ ^([a-z_-]+):\ (.+)$ ]]; then
          fail "frontmatter line is not 'key: value': $line"
          continue
        fi
        key=${BASH_REMATCH[1]} value=${BASH_REMATCH[2]}
        case $key in
          title | description)
            # A plain YAML value, read here without a parser: no quote mark, nothing YAML reads as a key or a comment, and none of its indicators in front.
            if [[ $value == *'"'* || $value == *': '* || $value == *: || $value == *' #'* || $value == [\'\`\#\&\*\!\|\>\%\@\[\{\]\},\ ]* || $value == [-?:]\ * || $value == *\  ]]; then
              fail "$key must be one plain YAML line (the rules are in docs/agents/domain.md)"
              continue
            fi
            printf -v "$key" %s "$value"
            ;;
          type | status | superseded_by) printf -v "$key" %s "$value" ;;
          generated)
            [[ $value =~ $generated_re ]] || fail "generated is not '{ by: <producer>/<model> or human:<login>, at: <YYYY-MM-DDThh:mm:ssZ> }'"
            generated=$value
            ;;
          x-tern-kata-*) ;;
          *) fail "unknown frontmatter key $key (keys of our own start with x-tern-kata-)" ;;
        esac
        ;;
      body)
        [[ -z $line ]] && continue
        heading=$line
        break
        ;;
    esac
  done <"$f"
  [[ $state == start ]] && continue
  if [[ $state == frontmatter ]]; then
    fail 'frontmatter has no closing --- line'
    continue
  fi
  [[ $type == "$type_name" ]] || fail "type is not \"$type_name\""
  [[ -n $title ]] || fail 'no title'
  [[ -n $description ]] || fail 'no description'
  [[ -n $generated ]] || fail 'no generated'
  [[ $heading == "# $title" ]] || fail "first heading is not '# $title'"
  note=
  case $status in
    stable) [[ -z $superseded_by ]] || fail 'superseded_by on a stable ADR (set status: deprecated)' ;;
    deprecated)
      if [[ -z $superseded_by ]]; then
        fail 'deprecated without superseded_by'
      elif [[ ! -f $dir/$superseded_by ]]; then
        fail "superseded_by names $superseded_by, which is not in $dir"
      else
        note=" Superseded by [${superseded_by%%-*}]($superseded_by)."
      fi
      ;;
    *) fail 'status is not stable or deprecated' ;;
  esac
  entries+="* [$title]($name) - $description$note"$'\n'
done

if ((${#problems[@]})); then
  printf '%s\n' "${problems[@]}" >&2
  exit 1
fi

want=$(
  cat <<'EOF'
---
okf_version: "0.3"
title: tern-kata architecture decisions
description: Read the decisions behind tern-kata's worker, Pane and agents before changing them.
license: MIT
---

<!-- Written by scripts/adr-index.sh from each ADR's frontmatter: run it after adding or changing an ADR. -->

# Decisions

EOF
  printf '%s' "$entries"
)

if [[ ${1:-} == --check ]]; then
  if [[ ! -f $index ]] || ! diff -u "$index" <(printf '%s\n' "$want") >&2; then
    printf '%s is out of date: run scripts/adr-index.sh\n' "$index" >&2
    exit 1
  fi
else
  printf '%s\n' "$want" >"$index"
fi
