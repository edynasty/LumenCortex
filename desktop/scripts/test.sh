#!/usr/bin/env bash
# desktop/scripts/test.sh [--race] [--jobs=N] [--run=REGEXP] [--affected [base-ref]]
#   [--wait-lock|--no-lock] [package ...]
# Run from either module. All packages share one private daemon executable.
# --affected skips building lcx and running Desktop suites when neither Desktop
# Go/contract inputs nor ./cmd/lcx production dependencies changed.
set -euo pipefail
fail() { printf 'desktop/scripts/test.sh: %s\n' "$*" >&2; exit 2; }
export GOWORK=off CGO_ENABLED=1 GOFLAGS=
root=$(cd "$(dirname "$0")/../.." && pwd -P)
if [[ ${1:-} != --no-lock ]]; then
  exec python3 "$root/scripts/test-lock.py" "$root" "$BASH" "$0" "$@"
fi
shift

flags=(); is_race=false; jobs=''; affected=false; base=''
while (($#)); do
  case $1 in
    --race) is_race=true; flags+=(-race) ;;
    --jobs=*) jobs=${1#*=}; [[ $jobs =~ ^[1-9][0-9]*$ ]] || fail '--jobs takes a positive number' ;;
    --run=*) [[ -n ${1#*=} ]] || fail 'empty --run regexp'; flags+=("-run=${1#*=}") ;;
    --affected)
      affected=true
      if (($# > 1)) && [[ $2 != -* && $2 != . && $2 != ./* ]]; then
        [[ -n $2 ]] || fail 'empty base ref'
        base=$2; shift
      fi
      ;;
    --affected=*) affected=true; base=${1#*=}; [[ -n $base ]] || fail 'empty base ref' ;;
    -h|--help) sed -n '2,6p' "$0"; exit 0 ;;
    -*) fail "unknown option: $1" ;;
    *) break ;;
  esac
  shift
done
(($#)) || set -- ./internal/backend .

if [[ -z $jobs ]]; then
  if $is_race; then
    jobs=4
    if [[ $(uname -s) == Darwin ]]; then
      ram=$(sysctl -n hw.memsize 2>/dev/null || :)
      if [[ ! $ram =~ ^[0-9]+$ ]] || ((ram <= 24 * 1024**3)); then jobs=2
      elif ((ram < 48 * 1024**3)); then jobs=3; fi
    fi
  else
    jobs=4
    ncpu=$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 4)
    if [[ $ncpu =~ ^[1-9][0-9]*$ ]] && ((ncpu < jobs)); then jobs=$ncpu; fi
  fi
fi

cd "$root"
if $affected; then
  # Only an explicit skip is success. A bad ref, git error or broken daemon
  # graph must stop the gate before any build, never look like a clean diff.
  decision=$(python3 scripts/test-affected.py --desktop "$base")
  case $decision in
    run) ;;
    skip) echo 'desktop/scripts/test.sh: 0 affected Desktop/daemon inputs; skipping' >&2; exit 0 ;;
    *) fail 'invalid affected selection' ;;
  esac
fi

# The tests replace HOME: without this each run downloads every module again, read-only, into $dir.
GOMODCACHE=$(go env GOMODCACHE)
export GOMODCACHE
dir=$(mktemp -d /tmp/lcx-dev-XXXXXX)
cleanup() {
  trap '' INT TERM HUP
  # daemon ensure starts a separate session. An interrupted test cannot run
  # t.Cleanup, so stop only this invocation's private instances before unlink.
  local instance
  for instance in "$dir"/lcx*-*; do
    [[ -S $instance/run/daemon.sock ]] || continue
    LCX_DAEMON_TOKEN= "$dir/lcx" daemon stop --confirm --runtime-dir "$instance/run" \
      --state-dir "$instance/state" >/dev/null || echo "failed to stop $instance" >&2
  done
  rm -rf "$dir"
}
trap cleanup EXIT
source "$root/scripts/test-process.sh"
run() {
  "$@" &
  pids=($!)
  wait_jobs
  if ((status)); then exit "$status"; fi
}
export LCX_WAVE0_DAEMON="$dir/lcx" LCX_DESKTOP_TEST_ROOT="$dir"
run go build -mod=readonly -o "$LCX_WAVE0_DAEMON" ./cmd/lcx
cd desktop
mkdir "$dir/tmp"
export TMPDIR="$dir/tmp"
# The external binary isn't a tracked input of go test's result cache.
run go test -count=1 -timeout=15m -p "$jobs" ${flags[@]+"${flags[@]}"} "$@"
