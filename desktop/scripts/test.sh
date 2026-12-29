#!/usr/bin/env bash
# desktop/scripts/test.sh [--race] [--run=REGEXP] [--wait-lock] [package ...]
# Run from either module. All packages use the same private daemon executable.
set -euo pipefail
export GOWORK=off CGO_ENABLED=1 GOFLAGS=
root=$(cd "$(dirname "$0")/../.." && pwd -P)
if [[ ${1:-} != --no-lock ]]; then
  exec python3 "$root/scripts/test-lock.py" "$root" "$BASH" "$0" "$@"
fi
shift

flags=()
while (($#)); do
  case $1 in
    --race) flags+=(-race) ;;
    --run=*) flags+=("-run=${1#*=}") ;;
    -h|--help) sed -n '2,3p' "$0"; exit 0 ;;
    -*) echo "test.sh: unknown option: $1" >&2; exit 2 ;;
    *) break ;;
  esac
  shift
done
(($#)) || set -- ./internal/backend .

cd "$root"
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
run go test -count=1 -timeout=15m -p 2 ${flags[@]+"${flags[@]}"} "$@"
