#!/usr/bin/env bash
# From the Core root: scripts/test.sh [--short] [--run=REGEXP|--runtime-run=REGEXP]
#   [--no-runtime] [--race] [--jobs=N] [--shard=I/N] [--timeout=30m] [--json=FILE]
#   [--cached|--uncached] [--wait-lock|--no-lock]
#   [--affected [base-ref] | --direct [base-ref] | package ...] (default: fresh ./...)
# --affected selects working tree changes plus optional base...HEAD and consumers;
# --direct omits reverse-dependency fan-out. --runtime-run filters only ./runtime
# while running ordinary packages in full. --no-runtime skips ./runtime.
# --shard=I/N deterministically runs shard I of N (disjoint union across 1..N).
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
shard=''; shard_idx=1; shard_total=1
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
    --shard=*)
      val=${1#*=}
      [[ -z $shard || $shard == "$val" ]] || fail 'conflicting --shard options'
      [[ $val =~ ^[1-9][0-9]*/[1-9][0-9]*$ ]] || fail '--shard expects I/N with 1 <= I <= N'
      shard_idx=${val%%/*}
      shard_total=${val##*/}
      ((shard_idx <= shard_total)) || fail '--shard expects I/N with 1 <= I <= N'
      shard=$val
      ;;
    --timeout=*) timeout=${1#*=} ;;
    --json=*) json=${1#*=} ;;
    -h|--help) sed -n '2,11p' "$0"; exit 0 ;;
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
tmp_root=${TMPDIR:-/tmp}
while [[ $tmp_root == *//* ]]; do tmp_root=${tmp_root//\/\//\/}; done
if [[ $tmp_root != / ]]; then tmp_root=${tmp_root%/}; fi
tmp=$(mktemp -d "${tmp_root:-/tmp}/lcx-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
source "$here/test-process.sh"

runtime=github.com/edynasty/LumenCortex/runtime
# Heavy packages sharded across workers during fresh multi-worker runs.
# Ordered longest-critical-path first so the unified Wave 2 batch pool starts
# slow packages immediately and backfills the tail with shorter batches.
sharded_order=(
  github.com/edynasty/LumenCortex/runtime
  github.com/edynasty/LumenCortex/internal/daemon
  github.com/edynasty/LumenCortex/host
  github.com/edynasty/LumenCortex/internal/session
  github.com/edynasty/LumenCortex/internal/mcp
  github.com/edynasty/LumenCortex/cmd/lcx
  github.com/edynasty/LumenCortex/internal/migrate
  github.com/edynasty/LumenCortex/evalruntime
  github.com/edynasty/LumenCortex/internal/jobs
  github.com/edynasty/LumenCortex/internal/agent
  github.com/edynasty/LumenCortex/internal/toolset
  github.com/edynasty/LumenCortex/internal/acp
  github.com/edynasty/LumenCortex/internal/repository
  github.com/edynasty/LumenCortex/internal/evaluator
)

if [[ $mode != explicit ]]; then
  python3 "$here/test-affected.py" "--$mode" "$base" "$tmp/fresh" ${race[@]+"${race[@]}"} > "$tmp/all_packages"
  if [[ -f $tmp/fresh ]]; then cache=--uncached; fi
else
  go list ${race[@]+"${race[@]}"} "$@" > "$tmp/all_packages"
fi

if [[ $mode == explicit && -n $runtime_run ]] && ! grep -qxF "$runtime" "$tmp/all_packages"; then
  fail '--runtime-run requires ./runtime in the explicit package selection'
fi
if $no_runtime; then
  grep -vxF "$runtime" "$tmp/all_packages" > "$tmp/eligible_packages" || :
else
  cp "$tmp/all_packages" "$tmp/eligible_packages"
fi
if [[ ! -s $tmp/eligible_packages ]]; then
  [[ $mode != explicit ]] || fail 'no packages match'
  if [[ -n $json ]]; then : > "$json"; fi
  exit 0
fi

runtime_slice_idx=0
runtime_slice_total=1
if ((shard_total > 1)); then
  shard_flags=()
  if $no_runtime; then shard_flags+=(--no-runtime); fi
  python3 "$here/test-shard.py" ${shard_flags[@]+"${shard_flags[@]}"} "$shard_idx" "$shard_total" < "$tmp/eligible_packages" > "$tmp/shard_plan"
  IFS=' ' read -r _ runtime_slice_idx runtime_slice_total < "$tmp/shard_plan"
  tail -n +2 "$tmp/shard_plan" > "$tmp/packages"
  if [[ ! -s $tmp/packages ]]; then
    if [[ -n $json ]]; then : > "$json"; fi
    printf 'ok  0 passed, 0 failed, 0 skipped in %ss (shard %s/%s empty)\n' "$SECONDS" "$shard_idx" "$shard_total"
    exit 0
  fi
else
  cp "$tmp/eligible_packages" "$tmp/packages"
fi

fresh=false
if [[ $cache == --uncached || ($cache == auto && $mode == explicit && -z $run && -z $runtime_run && $short == false) ]]; then
  fresh=true
fi

# Partition selected packages into Wave 1 (ordinary packages, preserving cache
# reuse when fresh=false) and Wave 2 (sharded precompiled binaries).
sharded_pkgs=()
: > "$tmp/sharded"
if ! $no_runtime && grep -qxF "$runtime" "$tmp/packages"; then
  sharded_pkgs+=("$runtime")
  printf '%s\n' "$runtime" >> "$tmp/sharded"
fi
if $fresh && ((jobs > 1)) && [[ -z $run ]]; then
  for pkg in "${sharded_order[@]}"; do
    if [[ $pkg == "$runtime" ]]; then continue; fi
    if grep -qxF "$pkg" "$tmp/packages"; then
      sharded_pkgs+=("$pkg")
      printf '%s\n' "$pkg" >> "$tmp/sharded"
    fi
  done
fi
# Always exclude runtime from Wave 1 (including when --no-runtime is set).
{ printf '%s\n' "$runtime"; cat "$tmp/sharded"; } | sort -u > "$tmp/exclude"
awk 'NR==FNR { ex[$0]=1; next } !ex[$0]' "$tmp/exclude" "$tmp/packages" > "$tmp/rest"

run_sharded() {
  mkdir -p "$tmp/shards" "$tmp/batches" "$tmp/homes" "$tmp/out" "$tmp/list"
  local idx=0 batch_idx=0 compile_failed=0 pkg dir bin listed n b pattern flag_name bf out home compile_jobs compile_p
  go list ${race[@]+"${race[@]}"} -f '{{.ImportPath}}	{{.Dir}}' "${sharded_pkgs[@]}" > "$tmp/shards/dirs"
  # Compile the first sharded package (runtime when present) at full -p width to warm
  # GOCACHE for shared Core packages, then compile remaining sharded binaries with
  # bounded parallelism to overlap single-threaded CGO linking without OOM pressure.
  printf '%s\n' "${sharded_pkgs[0]}" > "$tmp/shards/0.pkg"
  if ! go test -c -p "$jobs" ${race[@]+"${race[@]}"} -o "$tmp/shards/0.test" "${sharded_pkgs[0]}"; then
    compile_failed=1
  fi
  if ((${#sharded_pkgs[@]} > 1)); then
    compile_jobs=$jobs
    if [[ -n ${race[0]:-} ]]; then
      if ((compile_jobs > 2)); then compile_jobs=2; fi
    elif ((compile_jobs > 4)); then
      compile_jobs=4
    fi
    compile_p=$(( (jobs + compile_jobs - 1) / compile_jobs ))
    if ((compile_p < 1)); then compile_p=1; fi
    for ((idx = 1; idx < ${#sharded_pkgs[@]}; idx++)); do
      printf '%s\n' "${sharded_pkgs[idx]}" > "$tmp/shards/$idx.pkg"
      printf '%s\n%s\n' "$idx" "${sharded_pkgs[idx]}" > "$tmp/shards/$(printf '%05d' "$idx").cspec"
    done
    if ! printf '%s\0' "$tmp"/shards/*.cspec | xargs -0 -n 1 -P "$compile_jobs" bash -c '
      compile_p=$1; race_flag=$2; shards_dir=$3; spec=$4
      {
        IFS= read -r idx
        IFS= read -r pkg
      } < "$spec"
      if [[ -n $race_flag ]]; then
        go test -c -p "$compile_p" "$race_flag" -o "$shards_dir/$idx.test" "$pkg"
      else
        go test -c -p "$compile_p" -o "$shards_dir/$idx.test" "$pkg"
      fi
    ' _ "$compile_p" "${race[0]:-}" "$tmp/shards"; then
      compile_failed=1
    fi
  fi
  idx=0
  for pkg in "${sharded_pkgs[@]}"; do
    bin="$tmp/shards/$idx.test"
    listed="$tmp/shards/$idx.listed"
    if [[ ! -x $bin ]]; then
      if ((compile_failed)); then
        idx=$((idx + 1))
        continue
      fi
      if [[ $pkg == "$runtime" ]]; then
        fail "missing test binary for $pkg"
      fi
      idx=$((idx + 1))
      continue
    fi
    dir=$(awk -F '\t' -v p="$pkg" '$1 == p { print $2; exit }' "$tmp/shards/dirs")
    (cd "$dir" && TMPDIR="$tmp/list" "$bin" -test.list '^(Test|Fuzz|Example)') | LC_ALL=C sort > "$listed"
    if [[ ! -s $listed && $pkg != "$runtime" ]]; then
      idx=$((idx + 1))
      continue
    fi
    # TestMain can write arbitrary stdout. Never interpolate that into -run: only distinct
    # Go identifiers are safe literal alternatives, including non-ASCII letters and digits.
    jq -Rne '[inputs] | length > 0 and length == (unique | length) and
      all(.[]; test("^(Test|Fuzz|Example)[\\p{L}\\p{Nd}_]*$"))' < "$listed" >/dev/null ||
      fail "empty, duplicate or invalid test names in $pkg"
    pattern=''
    if [[ $pkg == "$runtime" ]]; then
      pattern=${runtime_run:-$run}
      flag_name=--run
      if [[ -n $runtime_run ]]; then flag_name=--runtime-run; fi
    fi
    # Let Go match the regexp, then intersect with the validated inventory (not
    # benchmarks or TestMain output). The user pattern never enters a batch command.
    if [[ $pkg == "$runtime" && -n $pattern ]]; then
      mv "$listed" "$tmp/shards/$idx.all"
      (cd "$dir" && TMPDIR="$tmp/list" "$bin" -test.list "$pattern") > "$tmp/shards/$idx.matches"
      grep -Fxf "$tmp/shards/$idx.matches" "$tmp/shards/$idx.all" > "$listed" || fail "$flag_name matched no runtime tests"
    fi
    if [[ $pkg == "$runtime" && $runtime_slice_total -gt 1 ]]; then
      mv "$listed" "$tmp/shards/$idx.full"
      awk -v r="$runtime_slice_idx" -v R="$runtime_slice_total" '(NR - 1) % R == r' "$tmp/shards/$idx.full" > "$listed"
      if [[ ! -s $listed ]]; then
        idx=$((idx + 1))
        continue
      fi
    fi
    n=$(wc -l < "$listed" | tr -d ' ')
    if [[ $pkg == "$runtime" ]]; then
      b=$((jobs * 4))
      if [[ -n $pattern ]] && ((n <= b)); then
        # Avoid paying for four process starts per worker on a small selection.
        b=$jobs
      fi
    else
      # Target ~8+ tests per shard (up to 2*jobs) so heavy packages get tight
      # work-stealing tails while amortizing per-process template init.
      b=$(( (n + 7) / 8 ))
      if ((b < 2)); then b=2; fi
      if ((b > jobs * 2)); then b=$((jobs * 2)); fi
    fi
    if ((n < b)); then b=$n; fi
    if ((b < 1)); then b=1; fi
    # Deal neighbouring (often similarly expensive) tests to different workers.
    awk -v n="$b" -v out="$tmp/shards/$idx.batch." '{ print > (out ((NR - 1) % n)) }' "$listed"
    for bf in "$tmp/shards/$idx.batch."*; do
      if [[ ! -f $bf ]]; then continue; fi
      out="$tmp/out/$(printf '%05d' "$batch_idx").jsonl"
      home="$tmp/homes/$batch_idx"
      printf '%s\n%s\n%s\n%s\n%s\n%s\n' "$pkg" "$dir" "$bin" "$bf" "$out" "$home" > "$tmp/batches/$(printf '%05d' "$batch_idx").spec"
      batch_idx=$((batch_idx + 1))
    done
    idx=$((idx + 1))
  done
  if ((batch_idx > 0)); then
    local rc=0
    printf '%s\0' "$tmp"/batches/*.spec | xargs -0 -n 1 -P "$jobs" bash -c '
      short=$1; timeout=$2; spec=$3
      {
        IFS= read -r pkg
        IFS= read -r dir
        IFS= read -r bin
        IFS= read -r bf
        IFS= read -r out
        IFS= read -r home
      } < "$spec"
      mkdir -p "$home"
      export TMPDIR="$home"
      cd "$dir"
      go tool test2json -t -p "$pkg" "$bin" -test.v=test2json -test.paniconexit0 -test.short="$short" \
        -test.timeout="$timeout" -test.run "^($(paste -sd "|" "$bf"))\$" > "$out"
    ' _ "$short" "$timeout" || rc=$?
    if ((rc != 0)); then return "$rc"; fi
  fi
  if ((compile_failed)); then return 1; fi
}

# Wave 1 warms GOCACHE at full width. wait_jobs records failure in the shared
# status without preventing Wave 2 from running and collecting its own events.
if [[ -s $tmp/rest ]]; then
  flags=()
  # Go splits top-level alternatives in -run, but not -list. Keep switches
  # such as (?i) in scope for the entire regexp on both paths.
  if [[ -n $run ]]; then flags+=("-run=($run)"); fi
  if [[ $short == true ]]; then flags+=(-short); fi
  if $fresh; then flags+=(-count=1); fi
  xargs go test -json ${flags[@]+"${flags[@]}"} -timeout="$timeout" -p "$jobs" ${race[@]+"${race[@]}"} < "$tmp/rest" > "$tmp/rest.jsonl" &
  pids=($!)
  wait_jobs
fi
if ((${#sharded_pkgs[@]} > 0)); then
  run_sharded &
  pids=($!)
  wait_jobs
fi

# Do not ingest files a crashing test left in its temporary home.
{
  if [[ -f $tmp/rest.jsonl ]]; then cat "$tmp/rest.jsonl"; fi
  for f in "$tmp"/out/*.jsonl; do
    if [[ -f $f ]]; then cat "$f"; fi
  done
} > "$tmp/events"
if [[ -n $json ]]; then cp "$tmp/events" "$json"; fi

# The output of what failed: tests, packages that failed outside a test, and builds.
jq -js 'def id: "\(.Package) \(.Test // "")";
  (map(select(.Action == "fail") | {key: id, value: true}) | from_entries) as $failed
  | .[] | select(.Action == "build-output" or (.Action == "output" and $failed[id] and .Output != "PASS\n")) | .Output' "$tmp/events"

# A batch that dies early or a pattern that misses must not pass for a full run.
allow_empty_slice=false
if ((${#sharded_pkgs[@]} > 0)); then
  any_expected=false
  for idx in "${!sharded_pkgs[@]}"; do
    pkg=${sharded_pkgs[idx]}
    listed="$tmp/shards/$idx.listed"
    if [[ ! -s $listed ]]; then
      if [[ $pkg != "$runtime" ]]; then continue; fi
      if [[ $runtime_slice_total -gt 1 && -s $tmp/shards/$idx.full ]]; then continue; fi
    fi
    any_expected=true
    jq -r --arg p "$pkg" 'select(.Package == $p and .Test != null and (.Test | contains("/") | not)
      and (.Action == "pass" or .Action == "fail" or .Action == "skip")) | .Test' "$tmp/events" | sort > "$tmp/shards/$idx.ran"
    if [[ ! -s $listed ]] || ! sort "$listed" | cmp -s - "$tmp/shards/$idx.ran"; then
      status=1
      printf 'test.sh: %s tests without exactly one result:\n' "$pkg"
      if [[ -f $listed ]]; then sort "$listed" | comm -3 - "$tmp/shards/$idx.ran"; fi
    fi
  done
  if ((shard_total > 1)) && [[ ! -s $tmp/rest ]] && ! $any_expected; then
    allow_empty_slice=true
  fi
fi

jq -rs --arg wall "$SECONDS" --argjson status "$status" --argjson allow_empty "$allow_empty_slice" '
  map(select(.Test != null and (.Test | contains("/") | not)) | .Action) as $a
  | def n($x): $a | map(select(. == $x)) | length;
  "\(n("pass")) passed, \(n("fail")) failed, \(n("skip")) skipped in \($wall)s" as $counts
  | if $status == 0 and (n("pass") > 0 or $allow_empty) and all(.[]; .Action != "fail" and .Action != "build-fail")
    then "ok  \($counts)" else "FAIL  \($counts)", ("" | halt_error(1)) end' "$tmp/events"
