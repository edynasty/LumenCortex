#!/usr/bin/env bash
# From the Go module root: run-regex.sh [--run [--timeout=5m] [--race]] file_test.go ...
# Default stdout is an anchored selector, not a test result. Prefer --run, which
# checks actual JSON events and never executes with an empty target set.
set -euo pipefail
export GOWORK=off GOFLAGS=
fail() { printf 'run-regex.sh: %s\n' "$*" >&2; exit 2; }
here=$(cd "$(dirname "$0")" && pwd -P)
mode=regex; tags=(); race=(); timeout=5m; exclude=''; listed=''; native_only=0
while (($#)); do
  case "$1" in
    --run) mode=run;;
    --names) mode=names;; # used by runtime-group --check
    --timeout=*) timeout=${1#*=};;
    --race) race=(-race);;
    --tags=*) tags=("$1");;
    --exclude=*) exclude=${1#*=};; # exact, reviewed runtime exclusions
    --listed=*) listed=${1#*=};; # shared go test -list snapshot for audit only
    --native-only) native_only=1;; # group definitions deliberately span platforms
    --) shift; break;;
    -*) fail "unknown option: $1";;
    *) break;;
  esac
  shift
done
(($#)) || fail 'provide at least one *_test.go file'
[[ -z "$listed" || "$mode" == names ]] || fail '--listed is inventory-only'
if [[ "$mode" == run ]]; then
  [[ "$timeout" =~ ^([0-9]+h)?([0-9]+m)?([0-9]+s)?$ && "$timeout" =~ [1-9] ]] || fail 'give a positive bounded timeout (e.g. 5m or 30s)'
fi
command -v jq >/dev/null || fail 'jq is required for Go metadata and test events'
dir=''; files=()
for f in "$@"; do
  [[ "$f" == *_test.go && -f "$f" && ! -L "$f" ]] || fail "invalid test file: $f"
  parent=$(cd -- "$(dirname -- "$f")" && pwd -P)
  [[ -z "$dir" || "$dir" == "$parent" ]] || fail 'files span several packages; call once per package'
  dir=$parent
  files+=("${f##*/}")
done
tmp=$(mktemp -d "${TMPDIR:-/tmp}/lc-tests.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
if [[ -n "$exclude" ]]; then cp -- "$exclude" "$tmp/exclude"; else : > "$tmp/exclude"; fi
if [[ -n "$listed" ]]; then cp -- "$listed" "$tmp/listed"; fi
cd "$dir"
go list -e -mod=readonly ${tags[@]+"${tags[@]}"} ${race[@]+"${race[@]}"} -json . > "$tmp/package.json"
jq -er '.ImportPath' "$tmp/package.json" > "$tmp/package"
jq -jr '(.TestGoFiles // [], .XTestGoFiles // [])[] | . + "\u0000"' "$tmp/package.json" > "$tmp/active"
active=(); applicable=(); missing=0
while IFS= read -r -d '' f; do active+=("$f"); done < "$tmp/active"
for f in "${files[@]}"; do
  for a in ${active[@]+"${active[@]}"}; do
    if [[ "$f" == "$a" ]]; then applicable+=("./$f"); continue 2; fi
  done
  printf 'NOT_RUN(platform/build tags): %s\n' "$f" >&2
  if [[ "$mode" == run ]] && ((native_only == 0)); then missing=1; fi
done
((${#applicable[@]})) || fail 'no selected test file compiles for this build context'
((missing == 0)) || fail 'an explicitly requested test file was excluded; no tests executed'
jq -e 'if .Error then error(.Error.Err) else true end' "$tmp/package.json" >/dev/null
go run "$here/test-names.go" -- "${applicable[@]}" > "$tmp/declared"
if [[ -z "$listed" ]]; then
  go test -mod=readonly ${tags[@]+"${tags[@]}"} ${race[@]+"${race[@]}"} -timeout=2m -list '^Test' . > "$tmp/listed"
fi
# go test -list emits exact Go identifiers, then a package status line.
awk 'FILENAME == ARGV[1] { excluded[$0]=1; next }
     FILENAME == ARGV[2] { declared[$0]=1; next }
     ($0 in declared) && !($0 in excluded)' "$tmp/exclude" "$tmp/declared" "$tmp/listed" | LC_ALL=C sort -u > "$tmp/selected"
[[ -s "$tmp/selected" ]] || fail 'no selectable tests in the given files for this build context'
if [[ "$mode" == names ]]; then cat "$tmp/selected"; exit 0; fi
rx=$(paste -sd '|' "$tmp/selected")
if [[ "$mode" == regex ]]; then printf '^(%s)$\n' "$rx"; exit 0; fi

# Stream raw JSON for the receipt; capture the actual go/tee statuses before checking events.
status=()
go test -mod=readonly ${tags[@]+"${tags[@]}"} ${race[@]+"${race[@]}"} -count=1 -timeout="$timeout" -json -run "^($rx)$" . |
  tee "$tmp/events" && status=("${PIPESTATUS[@]}") || status=("${PIPESTATUS[@]}")
if ((status[0] != 0)); then exit "${status[0]}"; fi
if ((status[1] != 0)); then exit "${status[1]}"; fi
if ! jq -es --rawfile want "$tmp/selected" --rawfile pkg "$tmp/package" '
  ($want | split("\n") | map(select(length > 0))) as $tests |
  ($pkg | rtrimstr("\n")) as $p |
  [.[] | select(.Package == $p and (.Action == "pass" or .Action == "skip") and .Test != null)] as $outcomes |
  any(.[]; .Package == $p and .Test == null and .Action == "pass") and
  all(.[]; .Action != "fail" and .Action != "build-fail") and
  ($outcomes | map(select(.Action == "pass") | .Test) | any(. as $t | $tests | index($t) != null)) and
  ($tests - ($outcomes | map(.Test)) | length == 0)' "$tmp/events" >/dev/null; then
  fail 'no verified execution of the selected set: inspect JSON for missing targets, all skips or failed execution'
fi
