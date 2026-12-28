#!/usr/bin/env bash
# Sourced by both runners. Keep each background job in its own process group;
# unlike waiting for a foreground command, `wait` is interruptible by traps.
set -m
pids=()
status=0
interrupt() {
  trap '' INT TERM HUP
  local p
  for p in ${pids[@]+"${pids[@]}"}; do kill -TERM -- "-$p" 2>/dev/null || :; done
  # A test or helper can ignore TERM even after xargs and its group leader exit.
  sleep 0.2
  for p in ${pids[@]+"${pids[@]}"}; do kill -KILL -- "-$p" 2>/dev/null || :; done
  wait || :
  exit 130
}
trap interrupt INT TERM HUP

wait_jobs() {
  local i
  for i in "${!pids[@]}"; do
    if ! wait "${pids[i]}"; then
      status=1
      # A panic or timeout can strand helpers in this job's group.
      kill -KILL -- "-${pids[i]}" 2>/dev/null || :
    fi
    unset 'pids[i]'
  done
}
