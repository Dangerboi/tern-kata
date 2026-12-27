mkdir -p "$tmp/fallback-bin"
cat >"$tmp/fallback-bin/kata" <<'SH'
#!/bin/sh
printf '%s\n' "$$" "$KATA_AUTHOR" "$@" >"$FALLBACK_RESULT"
SH
chmod +x "$tmp/fallback-bin/kata"
# Without a terminal that speaks TSP the binary execs `kata tui` in the same process, with the author and the arguments.
env -u TERN_TSP -u TMUX -u STY -u ZELLIJ PATH="$tmp/fallback-bin:$PATH" FALLBACK_RESULT="$tmp/fallback-result" "$tmp/tern-kata" --as "smoke actor" --project smoke &
child=$!
wait "$child"
expected=$(printf '%s\n' "$child" "smoke actor" tui --project smoke)
[[ $(cat "$tmp/fallback-result") == "$expected" ]]
