#!/usr/bin/env bash
# The kata and Docbank daemons smoke runs start, found by the KATA_HOME or DOCBANK_HOME in their environment: every home a
# run uses lies in its mktemp folder, whoever starts the daemon (the script, a step, the Pane, kata's own `daemon recover`).
#   own <folder>   records the calling script (pid and start time) as the folder's owner, in <folder>/smoke-owner
#   stop <folder>  stops every daemon whose home is in <folder>: a script's cleanup
#   sweep          stops daemons whose mktemp folder is gone or whose owner has exited. A run killed before its cleanup
#                  (SIGKILL from a command timeout, the OOM killer) leaves those running, and nothing else stops them.
#                  Daemons of live runs, and daemons whose home is in no mktemp folder (the user's own), are left alone.
#   run-processes <id>  lists "<pid> <command line>" of the tern, kata, Docbank and python3 (http.server) processes that carry
#                  SMOKE_RUN_ID=<id> in their environment: what a full run (run.sh exports its pid as the id) started and left running
#   sweep-folders  removes the folders of smoke runs that are over a day old, from ${TMPDIR:-/tmp}: a failed run keeps its folder
#                  for diagnosis and a killed run leaves one, and nothing else removes them. A folder is removed only if it
#                  is a tmp.* folder of the current user (not a symlink), last modified over 24 h ago, holding a smoke-owner
#                  file (written by `own`) whose pid no longer runs (or runs with another start time). Anything without a
#                  smoke-owner is never touched. First it stops the run's leftovers: processes whose executable lies in the
#                  folder, kata and Docbank daemons whose home is in it, and tern, python3, kata and docbank processes with an
#                  argument that starts with <folder>/. It waits briefly for them to exit, then empties the folder with
#                  smoke-owner last. A folder it cannot empty prints a warning, stays recognisable and keeps its old
#                  modification time, so the next sweep tries again. Only one sweep runs at a time (a lock file,
#                  .smoke-sweep-<uid>.lock, in the temp folder); a run that finds it held skips the sweep. Needs /proc (Linux); elsewhere it does nothing.
#                  With `spare` it stops nothing: a folder whose processes still run is left and named, with their pids.
# Usage: smoke/daemons.sh own <folder> | stop <folder> | sweep | sweep-folders [spare]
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

# removable <folder>: a smoke run's folder (it holds a readable smoke-owner with a pid and a start time) whose owner has exited.
removable() {
  local pid start
  [[ -d $1 && ! -L $1 && -f $1/smoke-owner && ! -L $1/smoke-owner ]] || return 1
  read -r pid start 2>/dev/null <"$1/smoke-owner" || return 1
  [[ -n ${pid:-} && -n ${start:-} ]] || return 1
  [[ $(start_of "$pid" || true) != "$start" ]]
}

# running <pid> <start>: the process still runs (a zombie does not) with that start time.
running() {
  local stat
  read -r stat 2>/dev/null <"/proc/$1/stat" || return 1
  stat=${stat##*) }
  set -- "$1" "$2" $stat
  [[ $3 != Z && ${22} == "$2" ]]
}

# scan_processes: fills, for the user's processes and with builtins but one find for the executables: proc_pids, proc_starts,
# proc_comms, proc_args (each argument after a \001), proc_homes (the KATA_HOME or DOCBANK_HOME of a kata or Docbank daemon,
# else empty) and the proc_exe map (pid to executable path).
scan_processes() {
  local dir pid argv comm var entry home start link
  proc_pids=() proc_starts=() proc_comms=() proc_args=() proc_homes=() proc_exe=()
  while IFS= read -r -d '' entry; do
    link=${entry#*$'\t'}
    [[ -n $link ]] && proc_exe[${entry%%/*}]=$link
  done < <(find /proc -mindepth 2 -maxdepth 2 -name exe -user "$(id -u)" -printf '%P\t%l\0' 2>/dev/null)
  for dir in /proc/[0-9]*; do
    pid=${dir#/proc/}
    [[ -O $dir && $pid != "$$" && $pid != "$PPID" ]] || continue
    mapfile -d '' -t argv 2>/dev/null <"$dir/cmdline" || continue
    (( ${#argv[@]} )) || continue
    start=$(start_of "$pid") || continue
    read -r comm 2>/dev/null <"$dir/comm" || comm=
    home=
    if [[ ( $comm == kata || $comm == docbank ) && " ${argv[*]} " == *" daemon "* ]]; then
      [[ $comm == kata ]] && var=KATA_HOME= || var=DOCBANK_HOME=
      mapfile -d '' -t env_entries 2>/dev/null <"$dir/environ" || env_entries=()
      for entry in "${env_entries[@]}"; do [[ $entry == "$var"* ]] && home=${entry#"$var"}; done
    fi
    proc_pids+=("$pid")
    proc_starts+=("$start")
    proc_comms+=("$comm")
    printf -v entry '\001%s' "${argv[@]}"
    proc_args+=("$entry")
    proc_homes+=("$home")
  done
}

# belongs <index> <folder> <real folder>: the scanned process is the run's: its executable lies in the folder, its daemon home does, or it is a
# tern, python3, kata or docbank process with a whole argument that starts with <folder>/ (a pager on a file there is not).
belongs() {
  local i=$1
  [[ $2 == /?* && $3 == /?* ]] || return 1 # an empty folder would match every path
  [[ ${proc_exe[${proc_pids[i]}]:-} == "$3"/* || ${proc_homes[i]} == "$2"/* ]] && return 0
  case ${proc_comms[i]} in
    tern | python3* | kata | docbank) [[ ${proc_args[i]} == *$'\001'"$2/"* ]] ;;
    *) return 1 ;;
  esac
}

# stop_processes <folder> <real folder>: stops the run's processes and waits up to about 3 s for them to exit. A pid is re-checked (start time and
# arguments) just before its kill, so one reused since the scan is left alone.
stop_processes() {
  local i killed=() tries argv entry
  [[ $1 == /?* && $2 == /?* ]] || return 0
  for i in "${!proc_pids[@]}"; do
    belongs "$i" "$1" "$2" || continue
    [[ $(start_of "${proc_pids[i]}" || true) == "${proc_starts[i]}" ]] || continue
    mapfile -d '' -t argv 2>/dev/null <"/proc/${proc_pids[i]}/cmdline" || continue
    printf -v entry '\001%s' "${argv[@]}"
    [[ $entry == "${proc_args[i]}" ]] || continue
    kill "${proc_pids[i]}" 2>/dev/null && killed+=("$i") || true
  done
  for ((tries = 0; tries < 30 && ${#killed[@]}; tries++)); do
    for i in "${!killed[@]}"; do
      running "${proc_pids[killed[i]]}" "${proc_starts[killed[i]]}" || unset 'killed[i]'
    done
    if (( ${#killed[@]} )); then sleep 0.1; fi
  done
  return 0
}

# empty_folder <folder>: removes everything but smoke-owner, then smoke-owner and the folder. A folder it cannot empty gets its old
# modification time back, so the next sweep finds it old again.
empty_folder() {
  local mtime
  mtime=$(stat -c %Y "$1")
  find "$1" -mindepth 1 -depth -not -path "$1/smoke-owner" -delete 2>/dev/null || true
  if [[ -n $(find "$1" -mindepth 1 -not -path "$1/smoke-owner" -print -quit 2>/dev/null) ]]; then
    touch -d "@$mtime" "$1" 2>/dev/null || true
    return 1
  fi
  rm -rf -- "$1" 2>/dev/null || { touch -d "@$mtime" "$1" 2>/dev/null || true; return 1; }
}

sweep_folders() {
  local root folder real i pids proc_pids proc_starts proc_comms proc_args proc_homes env_entries scanned=
  local -A proc_exe
  # Absolute but not resolved: a run's arguments and daemon homes spell the folder the way TMPDIR does, symlinks
  # included; each folder's real path is resolved below for the executable check.
  root=$(cd -- "${TMPDIR:-/tmp}" 2>/dev/null && pwd) || return 0
  [[ $root == /?* ]] || return 0
  # One folder sweep at a time: a second run finding the lock held skips the sweep. The braces keep the redirection of
  # stderr to this exec alone, so later warnings still show; >> never truncates what the name points to.
  { exec 9>>"$root/.smoke-sweep-$(id -u).lock"; } 2>/dev/null || return 0
  flock -n 9 || return 0
  while IFS= read -r -d '' folder; do
    removable "$folder" || continue
    real=$(cd -P -- "$folder" 2>/dev/null && pwd -P) || continue
    [[ -n $real ]] || continue
    [[ -n $scanned ]] || { scan_processes; scanned=1; }
    if [[ ${1:-} == spare ]]; then
      pids=()
      for i in "${!proc_pids[@]}"; do ! belongs "$i" "$folder" "$real" || pids+=("${proc_pids[i]}"); done
      if (( ${#pids[@]} )); then
        printf 'warning: smoke: %s is a dead run'"'"'s and still used by %s; `smoke/daemons.sh sweep-folders` stops them and removes it\n' "$folder" "${pids[*]}" >&2
        continue
      fi
    else
      stop_processes "$folder" "$real"
    fi
    empty_folder "$folder" || printf 'smoke: could not remove %s\n' "$folder" >&2
  done < <(find "$root/" -mindepth 1 -maxdepth 1 -type d -name 'tmp.*' -user "$(id -u)" -mmin +1440 -print0 2>/dev/null)
}

# run_processes <id>: the processes of one full run that still run, found by the SMOKE_RUN_ID every child of that run inherits.
run_processes() {
  local dir comm entry found env_entries
  for dir in /proc/[0-9]*; do
    read -r comm 2>/dev/null <"$dir/comm" || continue
    case $comm in tern | tern-kata | kata | docbank | python3) ;; *) continue ;; esac
    mapfile -d '' -t env_entries 2>/dev/null <"$dir/environ" || continue
    found=
    for entry in "${env_entries[@]}"; do [[ $entry == "SMOKE_RUN_ID=$1" ]] && found=1; done
    [[ -n $found ]] || continue
    printf '%s %s\n' "${dir#/proc/}" "$(tr '\0' ' ' 2>/dev/null <"$dir/cmdline")"
  done
}

usage() { printf 'Usage: smoke/daemons.sh own <folder> | stop <folder> | sweep | sweep-folders [spare] | run-processes <id>\n' >&2; exit 2; }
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
  sweep-folders) [[ -z ${2:-} || $2 == spare ]] || usage; sweep_folders "${2:-}" ;;
  run-processes) [[ -n ${2:-} ]] || usage; run_processes "$2" ;;
  *) usage ;;
esac
