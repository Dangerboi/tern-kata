#!/usr/bin/env bash
# The kata and Docbank daemons smoke runs start, found by the KATA_HOME or DOCBANK_HOME in their environment: every home a
# run uses lies in its mktemp folder, whoever starts the daemon (the script, a step, the Pane, kata's own `daemon recover`).
#   own <folder>   records the calling script (pid and start time) as the folder's owner, in <folder>/smoke-owner
#   stop <folder>  stops every daemon whose home is in <folder>: a script's cleanup
#   sweep          stops daemons whose mktemp folder is gone or whose owner has exited. A run killed before its cleanup
#                  (SIGKILL from a command timeout, the OOM killer) leaves those running, and nothing else stops them.
#                  Daemons of live runs, and daemons whose home is in no mktemp folder (the user's own), are left alone.
#   sweep-folders  removes smoke folders older than a day whose owner has exited, from ${TMPDIR:-/tmp}: a failed run keeps its
#                  folder for diagnosis and a killed run leaves one, and nothing else removes them. A smoke folder is a
#                  mktemp folder (tmp.*) of the current user, not a symlink, holding a regular file smoke-owner,
#                  launch.ctl, assert-tree.json, tern-kata or app/tern-kata. Its age is its own modification time. Its owner
#                  has exited when smoke-owner names a pid whose start time differs now; a folder with no readable
#                  smoke-owner (left by a run from before the file existed) counts as exited once it is a day old.
# Usage: smoke/daemons.sh own <folder> | stop <folder> | sweep | sweep-folders
set -euo pipefail

# start_of <pid>: the process's start time (field 22 of /proc/<pid>/stat), which a reused pid does not share.
start_of() {
  local stat
  read -r stat 2>/dev/null <"/proc/$1/stat" || return 1
  stat=${stat##*) }
  set -- $stat
  printf '%s' "${20}"
}

# folder_of <home>: the mktemp folder (the first tmp.* component of the path) that holds <home>.
folder_of() {
  local parts part path=
  IFS=/ read -ra parts <<<"${1#/}"
  for part in "${parts[@]}"; do
    path+=/$part
    if [[ $part == tmp.* ]]; then
      printf '%s' "$path"
      return 0
    fi
  done
  return 1
}

# stale <home>: the home's folder is gone, or its owner no longer runs. A folder without an owner is not a smoke run's.
stale() {
  local folder pid start
  folder=$(folder_of "$1") || return 1
  [[ -d $folder ]] || return 0
  read -r pid start 2>/dev/null <"$folder/smoke-owner" || return 1
  [[ -n ${start:-} ]] || return 1
  [[ $(start_of "$pid" || true) != "$start" ]]
}

# each_daemon <command...>: runs <command...> <pid> <home> for every kata and Docbank daemon that has a home. A process can exit
# between any two reads of /proc; a failed read skips it.
each_daemon() {
  local dir comm var args home
  for dir in /proc/[0-9]*; do
    read -r comm 2>/dev/null <"$dir/comm" || continue
    case $comm in
      kata) var=KATA_HOME ;;
      docbank) var=DOCBANK_HOME ;;
      *) continue ;;
    esac
    args=$(tr '\0' ' ' 2>/dev/null <"$dir/cmdline") || continue
    [[ " $args" == *" daemon "* ]] || continue
    home=$(tr '\0' '\n' 2>/dev/null <"$dir/environ" | sed -n "s/^$var=//p") || continue
    [[ -n $home ]] || continue
    "$@" "${dir#/proc/}" "$home"
  done
}

stop_in() { [[ $3 != "$1"/* ]] || kill "$2" 2>/dev/null || true; }
stop_stale() { ! stale "$2" || kill "$1" 2>/dev/null || true; }

# is_smoke_folder <folder>: a real directory (not a symlink) with one of the markers a run writes.
is_smoke_folder() {
  local marker
  [[ -d $1 && ! -L $1 ]] || return 1
  for marker in smoke-owner launch.ctl assert-tree.json tern-kata app/tern-kata; do
    [[ -f $1/$marker && ! -L $1/$marker ]] && return 0
  done
  return 1
}

# sweep_folders: see the header. find keeps to folders directly under the temp folder, owned by the user and a day old.
sweep_folders() {
  local root=${TMPDIR:-/tmp} folder pid start
  root=${root%/}
  while IFS= read -r -d '' folder; do
    is_smoke_folder "$folder" || continue
    if read -r pid start 2>/dev/null <"$folder/smoke-owner" && [[ -n ${start:-} && $(start_of "$pid" || true) == "$start" ]]; then
      continue
    fi
    rm -rf -- "$folder"
  done < <(find "$root" -mindepth 1 -maxdepth 1 -type d -name 'tmp.*' -user "$(id -u)" -mmin +1440 -print0 2>/dev/null)
}

usage() { printf 'Usage: smoke/daemons.sh own <folder> | stop <folder> | sweep | sweep-folders\n' >&2; exit 2; }
[[ -d /proc ]] || exit 0
case ${1:-} in
  own | stop)
    # An empty folder would make stop match every home on the machine.
    folder=${2:-}
    folder=${folder%/}
    [[ -n $folder ]] || usage
    if [[ $1 == own ]]; then
      start=$(start_of "$PPID")
      printf '%s %s\n' "$PPID" "$start" >"$folder/smoke-owner"
    else
      each_daemon stop_in "$folder"
    fi
    ;;
  sweep) each_daemon stop_stale ;;
  sweep-folders) sweep_folders ;;
  *) usage ;;
esac
