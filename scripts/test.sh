#!/usr/bin/env bash
# From the Core root: scripts/test.sh [--short] [--run=REGEXP|--runtime-run=REGEXP]
#   [--no-runtime] [--race] [--jobs=N] [--timeout=30m] [--json=FILE]
#   [--cached|--uncached] [--wait-lock|--no-lock]
#   [--affected [base-ref] | --direct [base-ref] | package ...] (default: fresh ./...)
# --affected selects working tree changes plus optional base...HEAD and consumers;
# --direct omits reverse-dependency fan-out. --runtime-run filters only ./runtime
# while running ordinary packages in full. --no-runtime skips ./runtime.
# --affected, --direct, --run, --runtime-run or --short allow result caching unless
# --uncached. Runtime shards always run fresh. Python 3 and jq required.
set -euo pipefail
fail() { printf 'test.sh: %s\n' "$*" >&2; exit 2; }

export GOWORK=off CGO_ENABLED=1 GOFLAGS=
here=$(cd "$(dirname "$0")" && pwd -P)
if [[ ${1:-} != --no-lock ]]; then
  exec python3 "$here/test-lock.py" "$PWD" "$BASH" "$0" "$@"
fi
shift

race=(); jobs=''; timeout=30m; json=''; run=''; runtime_run=''; short=false
mode=explicit; base=''; cache=auto; no_runtime=false
while (($#)); do
  case $1 in
    --race) race=(-race) ;;
    --short) short=true ;;
    --affected|--direct)
      [[ $mode == explicit || $mode == "${1#--}" ]] || fail '--affected and --direct are mutually exclusive'
      mode=${1#--}
      if (($# > 1)) && [[ $2 != -* ]]; then
        [[ -n $2 ]] || fail 'empty base ref'
        base=$2; shift
      fi
      ;;
    --affected=*|--direct=*)
      kind=${1%%=*}; kind=${kind#--}
      [[ $mode == explicit || $mode == "$kind" ]] || fail '--affected and --direct are mutually exclusive'
      mode=$kind; base=${1#*=}; [[ -n $base ]] || fail 'empty base ref'
      ;;
    --no-runtime) no_runtime=true ;;
    --cached|--uncached)
      [[ $cache == auto || $cache == "$1" ]] || fail '--cached and --uncached are mutually exclusive'
      cache=$1 ;;
    --run=*)
      run=${1#*=}
      [[ -n $run && $run != */* ]] || fail '--run needs a nonempty top-level regexp (no /)'
      ;;
    --runtime-run=*)
      runtime_run=${1#*=}
      [[ -n $runtime_run && $runtime_run != */* ]] || fail '--runtime-run needs a nonempty top-level regexp (no /)'
      ;;
    --jobs=*) jobs=${1#*=}; [[ $jobs =~ ^[1-9][0-9]*$ ]] || fail '--jobs takes a positive number' ;;
    --timeout=*) timeout=${1#*=} ;;
    --json=*) json=${1#*=} ;;
    -h|--help) sed -n '2,10p' "$0"; exit 0 ;;
    -*) fail "unknown option: $1" ;;
    *) break ;;
  esac
  shift
done
[[ -z $run || -z $runtime_run ]] || fail '--run and --runtime-run are mutually exclusive'
if $no_runtime && [[ -n $runtime_run ]]; then fail '--no-runtime and --runtime-run are mutually exclusive'; fi
if [[ $mode != explicit ]]; then
  (($# == 0)) || fail "--$mode cannot be combined with package arguments"
else
  if [[ -n $run ]] && (($# == 0)); then fail '--run requires explicit packages, --affected or --direct'; fi
  (($#)) || set -- ./...
fi
if [[ -z $jobs ]]; then
  jobs=$(getconf _NPROCESSORS_ONLN)
  if [[ -n ${race[0]:-} ]]; then
    cap=4
    if [[ $(uname -s) == Darwin ]]; then
      ram=$(sysctl -n hw.memsize 2>/dev/null || :)
      if [[ ! $ram =~ ^[0-9]+$ ]] || ((ram <= 24 * 1024**3)); then cap=2
      elif ((ram < 48 * 1024**3)); then cap=3; fi
    fi
    if ((jobs > cap)); then jobs=$cap; fi
  fi
fi
command -v jq >/dev/null || fail 'jq is required'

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
source "$here/test-process.sh"

runtime=github.com/edynasty/LumenCortex/runtime
if [[ $mode != explicit ]]; then
  python3 "$here/test-affected.py" "--$mode" "$base" "$tmp/fresh" ${race[@]+"${race[@]}"} > "$tmp/packages"
  if [[ -f $tmp/fresh ]]; then cache=--uncached; fi
else
  go list ${race[@]+"${race[@]}"} "$@" > "$tmp/packages"
fi
# Split the selection once. A failed read must not look like an empty diff.
awk -v runtime="$runtime" '$0 != runtime' "$tmp/packages" > "$tmp/rest"
shards=0
if ! $no_runtime && grep -qxF "$runtime" "$tmp/packages"; then
  shards=$jobs
elif [[ $mode == explicit && -n $runtime_run ]]; then
  fail '--runtime-run requires ./runtime in the explicit package selection'
elif [[ ! -s $tmp/rest ]]; then
  [[ $mode != explicit ]] || fail 'no packages match'
  if [[ -n $json ]]; then : > "$json"; fi
  exit 0
fi

run_runtime() {
  local pattern=${runtime_run:-$run} flag_name=--run
  if [[ -n $runtime_run ]]; then flag_name=--runtime-run; fi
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
  if [[ -n $pattern ]]; then
    mv "$tmp/listed" "$tmp/all"
    "$tmp/runtime.test" -test.list "$pattern" > "$tmp/matches"
    grep -Fxf "$tmp/matches" "$tmp/all" > "$tmp/listed" || fail "$flag_name matched no runtime tests"
    # Avoid paying for four process starts per worker on a small selection.
    if (($(wc -l < "$tmp/listed") <= batches)); then batches=$shards; fi
  fi
  # Deal neighbouring (often similarly expensive) tests to different workers.
  awk -v n="$batches" -v out="$tmp/batch." '{ print > (out NR % n) }' "$tmp/listed"
  printf '%s\0' "$tmp"/batch.* | xargs -0 -n 1 -P "$shards" bash -c '
    go tool test2json -t -p "$1" "$2" -test.v=test2json -test.paniconexit0 -test.short="$4" \
      -test.timeout="$3" -test.run "^($(paste -sd "|" "$5"))\$" > "$5.jsonl"' _ "$runtime" "$tmp/runtime.test" "$timeout" "$short"
}

# Wave 1 warms GOCACHE at full width. wait_jobs records failure in the shared
# status without preventing Wave 2 from running and collecting its own events.
if [[ -s $tmp/rest ]]; then
  flags=()
  # Go splits top-level alternatives in -run, but not -list. Keep switches
  # such as (?i) in scope for the entire regexp on both paths.
  if [[ -n $run ]]; then flags+=("-run=($run)"); fi
  if [[ $short == true ]]; then flags+=(-short); fi
  if [[ $cache == --uncached || ($cache == auto && $mode == explicit && -z $run && -z $runtime_run && $short == false) ]]; then
    flags+=(-count=1)
  fi
  xargs go test -json ${flags[@]+"${flags[@]}"} -timeout="$timeout" -p "$jobs" ${race[@]+"${race[@]}"} < "$tmp/rest" > "$tmp/rest.jsonl" &
  pids=($!)
  wait_jobs
fi
if ((shards)); then
  run_runtime &
  pids=($!)
  wait_jobs
fi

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
