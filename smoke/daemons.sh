#!/usr/bin/env bash
# The kata and Docbank daemons smoke runs start, found by the KATA_HOME or DOCBANK_HOME in their environment: every home a
# run uses lies in its mktemp folder, whoever starts the daemon (the script, a step, the Pane, kata's own `daemon recover`).
#   own <folder>   records the calling script (pid and start time) as the folder's owner, in <folder>/smoke-owner
#   stop <folder>  stops every daemon whose home is in <folder>: a script's cleanup
#   sweep          stops daemons whose mktemp folder is gone or whose owner has exited. A run killed before its cleanup
#                  (SIGKILL from a command timeout, the OOM killer) leaves those running, and nothing else stops them.
#                  Daemons of live runs, and daemons whose home is in no mktemp folder (the user's own), are left alone.
#   sweep-folders  removes smoke folders older than a day from ${TMPDIR:-/tmp}: a failed run keeps its folder for diagnosis and a
#                  killed run leaves one, and nothing else removes them. Only a tmp.* folder of the current user, not a symlink,
#                  whose own modification time is over 24 h old, and either (a) holds a smoke-owner file whose pid no longer runs
#                  (or runs with another start time), or (b) holds no smoke-owner but files only smoke runs make: launch.ctl,
#                  assert-tree.json, app/tern-kata, or tern-kata together with a failure.* file. A folder holding .git or go.mod
#                  (a copy of a checkout) is never touched, whatever its markers. Before removing a folder it stops that
#                  folder's kata and Docbank daemons and every process of the user with the folder as an argument prefix. It empties the folder with the marker files last, so a folder that cannot be emptied (a warning is
#                  printed, the sweep goes on) stays recognisable, and keeps its old modification time so the next sweep tries it again. Needs /proc (Linux); elsewhere it does nothing.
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

# owner_alive <file>: smoke-owner names a pid that still runs with the recorded start time.
owner_alive() {
  local pid start
  read -r pid start 2>/dev/null <"$1" || return 1
  [[ -n ${start:-} && $(start_of "$pid" || true) == "$start" ]]
}

# removable <folder>: see the header. Only markers a smoke run alone makes count without an owner file.
removable() {
  local marker
  [[ -d $1 && ! -L $1 ]] || return 1
  [[ ! -e $1/.git && ! -e $1/go.mod ]] || return 1
  if [[ -f $1/smoke-owner && ! -L $1/smoke-owner ]]; then
    ! owner_alive "$1/smoke-owner"
    return
  fi
  for marker in launch.ctl assert-tree.json app/tern-kata; do
    [[ -f $1/$marker && ! -L $1/$marker ]] && return 0
  done
  [[ -f $1/tern-kata && ! -L $1/tern-kata ]] && compgen -G "$1/failure.*" >/dev/null
}

# scan_processes: fills proc_pids, proc_args (each " " + the arguments) and proc_homes (the KATA_HOME or DOCBANK_HOME of a kata or
# Docbank daemon, else empty) for the user's processes, with builtins only.
scan_processes() {
  local dir argv comm var entry home
  proc_pids=() proc_args=() proc_homes=()
  for dir in /proc/[0-9]*; do
    [[ -O $dir && ${dir#/proc/} != "$$" && ${dir#/proc/} != "$PPID" ]] || continue
    mapfile -d '' -t argv 2>/dev/null <"$dir/cmdline" || continue
    (( ${#argv[@]} )) || continue
    home=
    read -r comm 2>/dev/null <"$dir/comm" || comm=
    if [[ ( $comm == kata || $comm == docbank ) && " ${argv[*]} " == *" daemon "* ]]; then
      [[ $comm == kata ]] && var=KATA_HOME= || var=DOCBANK_HOME=
      mapfile -d '' -t argv_env 2>/dev/null <"$dir/environ" || argv_env=()
      for entry in "${argv_env[@]}"; do [[ $entry == "$var"* ]] && home=${entry#"$var"}; done
    fi
    proc_pids+=("${dir#/proc/}")
    proc_args+=(" ${argv[*]}")
    proc_homes+=("$home")
  done
}

# stop_processes <folder>: every scanned process with the folder as an argument prefix, and the daemons whose home lies in it.
stop_processes() {
  local i
  for i in "${!proc_pids[@]}"; do
    if [[ ${proc_args[i]} == *" $1/"* || ${proc_homes[i]} == "$1"/* ]]; then kill "${proc_pids[i]}" 2>/dev/null || true; fi
  done
}

# empty_folder <folder>: removes everything but the markers, then (nothing else being left) the markers and the folder. A folder
# it cannot empty gets its old modification time back, so the next sweep finds it old again.
empty_folder() {
  local mtime
  mtime=$(stat -c %Y "$1")
  find "$1" -mindepth 1 -depth \
    -not -path "$1/smoke-owner" -not -path "$1/launch.ctl" -not -path "$1/assert-tree.json" -not -path "$1/tern-kata" \
    -not -path "$1/app/tern-kata" -not -path "$1/failure.*" -delete 2>/dev/null || true
  if [[ -n $(find "$1" -mindepth 1 -not -path "$1/smoke-owner" -not -path "$1/launch.ctl" -not -path "$1/assert-tree.json" \
    -not -path "$1/tern-kata" -not -path "$1/app" -not -path "$1/app/tern-kata" -not -path "$1/failure.*" -print -quit 2>/dev/null) ]]; then
    touch -d "@$mtime" "$1"
    return 1
  fi
  rm -rf -- "$1" 2>/dev/null || { touch -d "@$mtime" "$1" 2>/dev/null; return 1; }
}

sweep_folders() {
  local root=${TMPDIR:-/tmp} folder proc_pids proc_args proc_homes argv_env scanned=
  root=${root%/}
  while IFS= read -r -d '' folder; do
    removable "$folder" || continue
    [[ -n $scanned ]] || { scan_processes; scanned=1; }
    stop_processes "$folder"
    empty_folder "$folder" || printf 'smoke: could not remove %s\n' "$folder" >&2
  done < <(find "$root/" -mindepth 1 -maxdepth 1 -type d -name 'tmp.*' -user "$(id -u)" -mmin +1440 -print0 2>/dev/null)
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
