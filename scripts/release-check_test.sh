#!/usr/bin/env bash
# Run with bash scripts/release-check_test.sh. The real script runs in a
# temporary module; Git and Go are recording stubs, never a real release.
set -euo pipefail

tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir "$tmp/scripts" "$tmp/runtime" "$tmp/bin"
cp "$(dirname "$0")/release-check.sh" "$tmp/scripts/"
cd "$tmp"
echo 'module github.com/edynasty/LumenCortex' >go.mod
echo 'const GoRuntimePreviewVersion = "1.2.3-preview"' >runtime/engine.go
cat >bin/git <<'STUB'
#!/bin/sh
echo "git $*" >>calls
case "$*" in
  'rev-parse HEAD') echo abc123 ;;
  'rev-parse --abbrev-ref HEAD') echo fixture ;;
  'describe --tags --exact-match HEAD') test -n "$TAG" && echo "$TAG" ;;
  'status --porcelain --untracked-files=normal') printf '%s' "$DIRTY" ;;
  '--version') echo 'git version fixture' ;;
  *) exit 88 ;;
esac
STUB
cat >bin/go <<'STUB'
#!/bin/sh
echo "go $*" >>calls
case "$*" in
  version) echo 'go version fixture' ;;
  'env CGO_ENABLED') echo 1 ;;
  *) echo "$*" >>checks; if [ "$1" = "$FAIL_AT" ]; then exit 42; fi ;;
esac
STUB
chmod +x bin/git bin/go
export PATH="$tmp/bin:/usr/bin:/bin" TAG=v1.2.3 DIRTY='' FAIL_AT=''
all_checks='mod verify
build ./...
vet ./...
test -count=1 -timeout=30m ./...'

fail() {
  echo "FAIL: $args: $1 (exit $rc)" >&2
  cat output calls >&2
  exit 1
}

run() {
  args="$*"
  : >calls
  : >checks
  rc=0
  bash scripts/release-check.sh "$@" >output 2>&1 || rc=$?
}

invalid() {
  run "$@"
  [[ $rc == 2 && ! -s calls ]] || fail 'expected usage error before Git or Go'
  ! grep -Eq 'Repository state|check passed|PREFLIGHT_STATIC_ONLY' output || fail 'validation began'
  echo "ok invalid: $args"
}

invalid --mode release --skip-tests
invalid --skip-tests --mode=release
invalid --mode=release --allow-dirty
invalid --mode release --mode local --skip-tests
invalid --mode=local --mode release
invalid --mode release --help
invalid --help --mode=release
invalid --mode release --unknown
invalid --mode
invalid --mode=
invalid --mode other

run --help
[[ $rc == 0 && ! -s calls ]] && grep -q 'Usage:' output || fail 'help'
echo 'ok standalone help'

static() {
  run "$@"
  [[ $rc == 0 && ! -s checks ]] || fail 'local preflight must not run Go checks'
  grep -q 'PREFLIGHT_STATIC_ONLY.*NOT_A_RELEASE_PASS' output || fail 'missing static-only status'
  ! grep -q 'check passed' output || fail 'false success banner'
  echo "ok static: $args"
}
static --skip-tests
DIRTY=' M work.go' static --mode local --allow-dirty --skip-tests

reject() {
  local reason=$1
  shift
  run "$@"
  [[ $rc == 1 && ! -s checks ]] && grep -Fq "$reason" output || fail "$reason"
  ! grep -Eq 'check passed|PREFLIGHT_STATIC_ONLY' output || fail 'false success banner'
  echo "ok rejected: $reason ($args)"
}
DIRTY=' M work.go' reject 'working tree is not clean' --mode release
DIRTY='?? new' reject 'working tree is not clean' --skip-tests
TAG='' reject 'requires the exact tag' --mode=release
TAG=v1.2.4 reject 'does not agree' --mode release

for stage in mod build vet test; do
  FAIL_AT=$stage run --mode release
  [[ $rc == 42 && $(tail -1 checks) == "$stage "* ]] || fail "did not stop at $stage"
  ! grep -q 'check passed' output || fail 'false success banner'
  echo "ok stop on $stage failure"
done

full() {
  local mode=$1
  shift
  run "$@"
  [[ $rc == 0 && $(cat checks) == "$all_checks" ]] || fail 'mandatory command sequence'
  grep -q "^OK: $mode check passed (mode=$mode," output || fail 'full result'
  ! grep -q 'PREFLIGHT_STATIC_ONLY' output || fail 'misreported full result'
  echo "ok complete stub sequence: $mode ($args)"
}
full release --mode release
full release --mode=release
TAG='' full local
DIRTY=' M work.go' full local --allow-dirty --mode local
