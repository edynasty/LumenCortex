#!/usr/bin/env bash
# HP-P1 verification gates. Run from the Core worktree root on a clean checkout; each gate writes
# <name>.log and <name>.exit next to this script, and gates.json records the commit and tree tested.
set -uo pipefail
export GOWORK=off GOFLAGS= GIT_OPTIONAL_LOCKS=0
root=$(git rev-parse --show-toplevel)
cd "$root"
out=$(cd "$(dirname "$0")" && pwd -P)
if [[ -n "$(git status --porcelain -- . ":(exclude)$(realpath --relative-to="$root" "$out" 2>/dev/null || echo docs/reports/host-contract-v1-20261201/evidence)")" ]]; then
  echo "worktree is dirty outside the evidence directory; refusing to record gates" >&2
  exit 2
fi
commit=$(git rev-parse HEAD)
tree=$(git rev-parse HEAD^{tree})
lifecycle=$(bash .agents/skills/lc-testing/scripts/runtime-group.sh Lifecycle 2>/dev/null | tail -1)

gate() {
  local name=$1; shift
  local start=$(date -u +%s)
  { echo "\$ $*"; "$@"; } > "$out/$name.log" 2>&1
  local code=$?
  echo "$code" > "$out/$name.exit"
  printf '%s\t%s\t%ss\n' "$name" "$code" "$(( $(date -u +%s) - start ))" | tee -a "$out/summary.tsv"
}

: > "$out/summary.tsv"
gate gofmt       bash -c 'files=$(gofmt -l host hostapi hostclient runtime/engine.go runtime/supervisor.go internal/toolset/path.go); echo "${files:-<none>}"; [[ -z "$files" ]]'
gate build       go build ./...
gate vet         go vet ./...
gate contract    go test -count=1 -v ./hostapi ./hostclient
gate embedded    go test -count=1 -v -timeout=10m ./host
gate race        go test -race -count=1 -timeout=15m ./host ./hostapi
gate lifecycle   go test -count=1 -timeout=30m -run "$lifecycle" ./runtime
gate toolset     go test -count=1 -timeout=15m ./internal/toolset

jq -n --arg commit "$commit" --arg tree "$tree" --arg go "$(go version)" --arg uname "$(uname -sm)" \
  --arg finished "$(date -u +%Y-%m-%dT%H:%M:%SZ)" --rawfile summary "$out/summary.tsv" \
  '{commit:$commit, tree:$tree, go:$go, platform:$uname, finished:$finished,
    gates: ($summary | split("\n") | map(select(length>0) | split("\t") | {name:.[0], exit:(.[1]|tonumber), seconds:.[2]}))}' > "$out/gates.json"
