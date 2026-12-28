#!/usr/bin/env bash
# From the module root: scripts/test.sh [--short] [--run=REGEXP] [--race] [--jobs=N]
#   [--timeout=30m] [--json=FILE] [package ...]     (default: fresh ./...)
# --run needs explicit packages and a Go regexp for top-level names only.
# --run or --short allows cached go test results outside ./runtime. Runtime always
# executes fresh batches, one package event each in --json. Run go vet separately.
set -euo pipefail
fail() { printf 'test.sh: %s\n' "$*" >&2; exit 2; }

race=(); jobs=$(getconf _NPROCESSORS_ONLN); timeout=30m; json=''; run=''; short=false
while (($#)); do
  case $1 in
    --race) race=(-race) ;;
    --short) short=true ;;
    --run=*)
      run=${1#*=}
      [[ -n $run && $run != */* ]] || fail '--run needs a nonempty top-level regexp (no /)'
      ;;
    --jobs=*) jobs=${1#*=} ;;
    --timeout=*) timeout=${1#*=} ;;
    --json=*) json=${1#*=} ;;
    -h|--help) sed -n '2,6p' "$0"; exit 0 ;;
    -*) fail "unknown option: $1" ;;
    *) break ;;
  esac
  shift
done
if [[ -n $run ]] && (($# == 0)); then fail '--run requires explicit packages'; fi
(($#)) || set -- ./...
[[ $jobs =~ ^[1-9][0-9]*$ ]] || fail '--jobs takes a positive number'
if ((${#race[@]} && jobs > 4)); then jobs=4; fi # bound links and runtime processes together
command -v jq >/dev/null || fail 'jq is required'
export GOWORK=off CGO_ENABLED=1 GOFLAGS=

# macOS's /usr/bin/git asks xcrun for the developer directory on every call, which costs more than the
# git command itself, and the suites start tens of thousands. Put the directory it would pick before it.
if [[ $(command -v git) == /usr/bin/git ]] && real=$(/usr/bin/xcrun --find git 2>/dev/null); then
  path=":$PATH:"
  path=${path/:\/usr\/bin:/:${real%/*}:/usr/bin:}
  path=${path#:}
  export PATH=${path%:}
fi

SECONDS=0
tmp=$(mktemp -d "${TMPDIR:-/tmp}/lcx-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
set -m # each background job leads a process group, so an interrupt reaches the test processes
pids=()
status=0
interrupt() {
  trap '' INT TERM
  local p
  for p in ${pids[@]+"${pids[@]}"}; do kill -TERM -- "-$p" 2>/dev/null || :; done
  # A test or helper can ignore TERM even after xargs and its group leader exit.
  sleep 0.2
  for p in ${pids[@]+"${pids[@]}"}; do kill -KILL -- "-$p" 2>/dev/null || :; done
  wait || :
  exit 130
}
trap interrupt INT TERM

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

runtime=github.com/edynasty/LumenCortex/runtime
go list ${race[@]+"${race[@]}"} "$@" > "$tmp/packages"
[[ -s $tmp/packages ]] || fail 'no packages match'
grep -vxF "$runtime" "$tmp/packages" > "$tmp/rest" || :
shards=0; width=$jobs
if grep -qxF "$runtime" "$tmp/packages"; then
  shards=$jobs
  if [[ -s $tmp/rest ]] && ((jobs > 1)); then
    share=$(((jobs + 2) / 3))
    if ((share < width)); then width=$share; fi
    shards=$((jobs - width))
  fi
fi

run_runtime() {
  go test -c -p "$shards" ${race[@]+"${race[@]}"} -o "$tmp/runtime.test" "$runtime"
  dir=$(go list ${race[@]+"${race[@]}"} -f '{{.Dir}}' "$runtime")
  cd "$dir"
  mkdir "$tmp/homes"
  export TMPDIR="$tmp/homes"
  "$tmp/runtime.test" -test.list '^(Test|Fuzz|Example)' > "$tmp/listed"
  # TestMain can write arbitrary stdout. Never interpolate that into -run: only distinct
  # Go identifiers are safe literal alternatives, including non-ASCII letters and digits.
  jq -Rne '[inputs] | length > 0 and length == (unique | length) and
    all(.[]; test("^(Test|Fuzz|Example)[\\p{L}\\p{Nd}_]*$"))' < "$tmp/listed" >/dev/null ||
    fail 'empty, duplicate or invalid runtime test names'
  # Let Go match the regexp, then intersect with the validated inventory (not
  # benchmarks or TestMain output). The user pattern never enters a batch command.
  local batches=$((shards * 4))
  if [[ -n $run ]]; then
    mv "$tmp/listed" "$tmp/all"
    "$tmp/runtime.test" -test.list "$run" > "$tmp/matches"
    grep -Fxf "$tmp/matches" "$tmp/all" > "$tmp/listed" || fail '--run matched no runtime tests'
    # Avoid paying for four process starts per worker on a small selection.
    if (($(wc -l < "$tmp/listed") <= batches)); then batches=$shards; fi
  fi
  # Deal neighbouring (often similarly expensive) tests to different workers.
  awk -v n="$batches" -v out="$tmp/batch." '{ print > (out NR % n) }' "$tmp/listed"
  printf '%s\0' "$tmp"/batch.* | xargs -0 -n 1 -P "$shards" bash -c '
    go tool test2json -t -p "$1" "$2" -test.v=test2json -test.paniconexit0 -test.short="$4" \
      -test.timeout="$3" -test.run "^($(paste -sd "|" "$5"))\$" > "$5.jsonl"' _ "$runtime" "$tmp/runtime.test" "$timeout" "$short"
}

if [[ -s $tmp/rest ]]; then
  flags=()
  # Go splits top-level alternatives in -run, but not -list. Keep switches
  # such as (?i) in scope for the entire regexp on both paths.
  if [[ -n $run ]]; then flags+=("-run=($run)"); fi
  if [[ $short == true ]]; then flags+=(-short); fi
  if ((${#flags[@]} == 0)); then flags+=(-count=1); fi
  xargs go test -json "${flags[@]}" -timeout="$timeout" -p "$width" ${race[@]+"${race[@]}"} < "$tmp/rest" > "$tmp/rest.jsonl" &
  pids+=($!)
  if ((jobs == 1 && shards)); then wait_jobs; fi
fi
if ((shards)); then
  run_runtime &
  pids+=($!)
fi
wait_jobs

# Do not ingest files a crashing test left in its temporary home.
for f in "$tmp"/*.jsonl; do
  if [[ -f $f ]]; then cat "$f"; fi
done > "$tmp/events"
if [[ -n $json ]]; then cp "$tmp/events" "$json"; fi

# The output of what failed: tests, packages that failed outside a test, and builds.
jq -js 'def id: "\(.Package) \(.Test // "")";
  (map(select(.Action == "fail") | {key: id, value: true}) | from_entries) as $failed
  | .[] | select(.Action == "build-output" or (.Action == "output" and $failed[id] and .Output != "PASS\n")) | .Output' "$tmp/events"

# A batch that dies early or a pattern that misses must not pass for a full run.
if ((shards)); then
  jq -r --arg p "$runtime" 'select(.Package == $p and .Test != null and (.Test | contains("/") | not)
    and (.Action == "pass" or .Action == "fail" or .Action == "skip")) | .Test' "$tmp/events" | sort > "$tmp/ran"
  if [[ ! -s $tmp/listed ]] || ! sort "$tmp/listed" | cmp -s - "$tmp/ran"; then
    status=1
    printf 'test.sh: runtime tests without exactly one result:\n'
    if [[ -f $tmp/listed ]]; then sort "$tmp/listed" | comm -3 - "$tmp/ran"; fi
  fi
fi

jq -rs --arg wall "$SECONDS" --argjson status "$status" '
  map(select(.Test != null and (.Test | contains("/") | not)) | .Action) as $a
  | def n($x): $a | map(select(. == $x)) | length;
  "\(n("pass")) passed, \(n("fail")) failed, \(n("skip")) skipped in \($wall)s" as $counts
  | if $status == 0 and n("pass") > 0 and all(.[]; .Action != "fail" and .Action != "build-fail")
    then "ok  \($counts)" else "FAIL  \($counts)", ("" | halt_error(1)) end' "$tmp/events"
