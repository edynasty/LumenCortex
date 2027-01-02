#!/usr/bin/env bash
# Exercise both real execution paths, then the runner in a tiny offline checkout.
set -euo pipefail
export GOWORK=off CGO_ENABLED=1 GOFLAGS= GOPROXY=off
cd "$(dirname "$0")/.."
runner=$PWD/scripts/test.sh
tmp=$(mktemp -d "${TMPDIR:-/tmp}/lcx-runner.XXXXXX")
events=$tmp/events
holder=''; waiter=''
cleanup() {
  for pid in "$holder" "$waiter"; do
    if [[ -n $pid ]]; then kill -TERM "$pid" 2>/dev/null || :; wait "$pid" || :; fi
  done
  rm -rf "$tmp"
}
trap cleanup EXIT

# The (?i) must reach the second alternative even though it is handled by
# go test, not by the runtime binary's -test.list. Include a short-mode skip.
scripts/test.sh --wait-lock --jobs=2 --short --json="$events" \
  --run='(?i)^testconcurrentpublishsubscribeandstats$|^testsystempromptfollowstherunpurpose$|^testr204measureprofile$' \
  ./runtime ./internal/agent
jq -es '
  [ .[] | select(.Test != null and (.Test | contains("/") | not) and
      (.Action == "pass" or .Action == "skip" or .Action == "fail")) | [.Test, .Action] ] | sort == [
    ["TestConcurrentPublishSubscribeAndStats", "pass"],
    ["TestR204MeasureProfile", "skip"],
    ["TestSystemPromptFollowsTheRunPurpose", "pass"]
  ]' "$events" >/dev/null

# A pass in the ordinary package must not mask an empty runtime selection.
if scripts/test.sh --wait-lock --jobs=2 --run='^TestSystemPromptFollowsTheRunPurpose$' ./runtime ./internal/agent >"$events" 2>&1; then
  echo 'empty runtime selection unexpectedly passed' >&2
  exit 1
fi
grep -q 'matched no runtime tests' "$events" || { cat "$events" >&2; exit 1; }

mkdir -p "$tmp/repo" "$tmp/bin"
cd "$tmp/repo"
module=github.com/edynasty/LumenCortex
printf 'module %s\n\ngo 1.25.0\n' "$module" > go.mod
# Two production hops, a test-only consumer, and an unrelated package.
for pkg in shared mid cmd/lcx observer other; do
  mkdir -p "$pkg"
  name=sample
  if [[ $pkg == cmd/lcx ]]; then name=main; fi
  printf 'package %s\n' "$name" > "$pkg/main.go"
  printf 'package %s\nimport "testing"\nfunc TestOK(t *testing.T) {}\n' "$name" > "$pkg/main_test.go"
done
printf 'import _ "%s/shared"\n' "$module" >> mid/main.go
printf 'import _ "%s/mid"\nfunc main() {}\n' "$module" >> cmd/lcx/main.go
printf 'package sample\nimport _ "%s/mid"\n' "$module" > observer/import_test.go
mkdir -p shared/presets
printf 'package sample\nimport "embed"\n//go:embed presets/*.md\nvar preset embed.FS\n' > shared/preset.go
echo hello > shared/presets/default.md
echo extra > shared/presets/extra.md
echo notes > shared/notes.md
cat > other/hold_test.go <<'GO'
package sample
import ("os"; "testing")
func TestHold(t *testing.T) {
    if os.Getenv("HOLD_GATE") != "yes" { return }
    if err := os.WriteFile("../../ready", []byte("ready\n"), 0600); err != nil { t.Fatal(err) }
    if _, err := os.ReadFile("../../release"); err != nil { t.Fatal(err) }
}
GO
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
git init -q
git config user.name 'Runner Test'
git config user.email 'runner@example.invalid'
git add .
git commit -qm fixture

expect() {
  local expected=$1 actual; shift
  "$runner" --json="$events" "$@" > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
  actual=$(jq -rs --arg prefix "$module/" '[.[] | select(.Action=="pass" and .Test=="TestOK") |
    .Package | ltrimstr($prefix)] | sort | join(" ")' "$events")
  [[ $actual == "$expected" ]] || { echo "expected '$expected', got '$actual'"; exit 1; }
}
expect_exit() {
  local expected=$1 rc=0; shift
  "$@" > "$tmp/out" 2>&1 || rc=$?
  if ((rc != expected)); then
    cat "$tmp/out" >&2
    echo "expected exit $expected, got $rc: $*" >&2
    exit 1
  fi
}
expect_exit 2 "$runner" --direct --affected
expect_exit 2 "$runner" --direct ''
expect_exit 2 "$runner" --affected ''
expect_exit 2 "$runner" --runtime-run=Test --no-runtime
expect_exit 2 "$runner" --runtime-run=Test --run=Test ./other
expect_exit 2 "$runner" --runtime-run=Test ./other
expect_exit 2 "$runner" --direct --jobs=2 ./other
expect_exit 2 "$runner" --runtime-run=Test/subcase ./other
expect_exit 2 "$runner" --jobs=0 ./other
expect_exit 2 "$runner" --shard= ./other
expect_exit 2 "$runner" --shard=0/2 ./other
expect_exit 2 "$runner" --shard=1/0 ./other
expect_exit 2 "$runner" --shard=3/2 ./other
expect_exit 2 "$runner" --shard=a/b ./other
expect_exit 2 "$runner" --shard=1/2 --shard=2/2 ./other
no_tests() { expect '' --affected; grep -q '0 affected Core packages' "$tmp/out"; }
no_tests
echo docs > README.md
no_tests
mkdir desktop
printf 'module %s/desktop\n\ngo 1.25.0\n' "$module" > desktop/go.mod
echo invalid > desktop/backend.go
no_tests
echo '// edit' >> cmd/lcx/main.go
expect cmd/lcx --affected
expect cmd/lcx --affected
grep -Fq '(cached)' "$events"
expect cmd/lcx --affected --uncached
if grep -Fq '(cached)' "$events"; then exit 1; fi
git commit -qam leaf
expect cmd/lcx --affected HEAD~1
expect cmd/lcx --direct=HEAD~1
if "$runner" --affected missing-ref > "$tmp/out" 2>&1; then exit 1; fi
no_tests
mkdir -p 'shared/testdata/nested dir'
echo data > 'shared/testdata/nested dir/item.go'
expect 'cmd/lcx mid observer shared' --affected
git add shared/testdata && git commit -qm fixture-data
echo change >> shared/presets/default.md
expect 'cmd/lcx mid observer shared' --affected
git commit -qam embed
rm shared/notes.md
no_tests
rm shared/presets/extra.md
expect 'cmd/lcx mid observer shared' --affected
git commit -qam removed
echo '// staged' >> shared/main.go
git add shared/main.go
expect 'cmd/lcx mid observer shared' --affected
git commit -qm staged
echo >> go.mod
expect 'cmd/lcx mid observer other shared' --affected
expect 'cmd/lcx mid observer other shared' --direct
git commit -qam wiring
mkdir scripts
echo '# build' > scripts/build.sh
expect 'cmd/lcx mid observer other shared' --direct
rm scripts/build.sh
echo '{}' > config.yaml
expect 'cmd/lcx mid observer other shared' --direct
rm config.yaml
expect 'cmd/lcx mid observer other shared' --cached
expect 'cmd/lcx mid observer other shared' --cached
grep -Fq '(cached)' "$events"
expect 'cmd/lcx mid observer other shared'
if grep -Fq '(cached)' "$events"; then exit 1; fi

# Synchronize with a real blocked test, not a sleep. Never use the developer's lock.
mkfifo "$tmp/ready" "$tmp/release" "$tmp/waiting"
exec 3<>"$tmp/ready" 4<>"$tmp/waiting"
HOLD_GATE=yes "$runner" --timeout=30s ./other > "$tmp/holder" 2>&1 &
holder=$!
read -r -t 30 ready <&3 || { cat "$tmp/holder"; exit 1; }
if "$runner" --affected > "$tmp/refused" 2>&1; then exit 1; fi
grep -Eq "pid=$holder age=[0-9]+s argv=.*test.sh .*\\./other" "$tmp/refused"
"$runner" --no-lock --affected
"$runner" --wait-lock --affected 2> "$tmp/waiting" &
waiter=$!
read -r -t 10 message <&4
[[ $message == *"pid=$holder "* ]]
kill -0 "$waiter"
printf 'release\n' > "$tmp/release"
wait "$holder"; holder=''
wait "$waiter"; waiter=''
# The last owner's PID is dead. Metadata on the persistent inode must not block a new gate.
no_tests

# After SIGKILL the Bash PID is stale, but its worker must finish before a
# replacement gate enters. Keep the killed shell's scratch under our own trap.
mkdir "$tmp/crash"
HOLD_GATE=yes TMPDIR="$tmp/crash" "$runner" --timeout=15s ./other > "$tmp/orphan" 2>&1 &
holder=$!
read -r -t 30 ready <&3
kill -KILL "$holder"
wait "$holder" 2>/dev/null || :; holder=''
rc=0; "$runner" --affected > "$tmp/after-kill" 2>&1 || rc=$?
printf 'release\n' > "$tmp/release"
[[ $rc != 0 ]] && grep -q 'active gate' "$tmp/after-kill" || exit 1
expect '' --wait-lock --affected
no_tests

# Observe the actual -p passed to Go, including the explicit CI override.
printf '#!/bin/sh\necho Darwin\n' > "$tmp/bin/uname"
printf '#!/bin/sh\necho "$RAM"\n' > "$tmp/bin/sysctl"
printf '#!/bin/sh\necho 12\n' > "$tmp/bin/getconf"
chmod +x "$tmp/bin/"*
race_jobs() {
  local gib=$1 jobs=$2; shift 2
  PATH="$tmp/bin:$PATH" RAM=$((gib * 1024**3)) GORACE=atexit_sleep_ms=0 \
    bash -x "$runner" --no-lock --race "$@" ./other > "$tmp/trace" 2>&1 || { cat "$tmp/trace"; exit 1; }
  grep -E "go test .* -count=1 .* -p $jobs -race" "$tmp/trace" >/dev/null
}
race_jobs 24 2
race_jobs 32 3
race_jobs 48 4
race_jobs 16 7 --jobs=7
# Fixtures read by tests or built in a subprocess don't appear in Deps.
mkdir -p hostapi/schema examples/workflows internal/workflow runtime cmd/lcx/testdata/fixture
for pkg in hostapi internal/workflow runtime; do
  printf 'package sample\nimport "testing"\nfunc TestOK(t *testing.T) {}\n' > "$pkg/main_test.go"
done
cat > cmd/lcx/fixture_test.go <<'GO'
package main
import ("os/exec"; "path/filepath"; "testing")
func TestFixture(t *testing.T) {
    cmd := exec.Command("go", "build", "-o", filepath.Join(t.TempDir(), "server"), "./testdata/fixture")
    if b, err := cmd.CombinedOutput(); err != nil { t.Fatalf("%v: %s", err, b) }
}
GO
printf 'package main\nfunc main() {}\n' > cmd/lcx/testdata/fixture/main.go
echo '{}' > hostapi/schema/version.json
echo '{}' > examples/workflows/example.json
git add hostapi examples internal runtime cmd && git commit -qm fixtures
echo '[]' > hostapi/schema/version.json
expect hostapi --affected
rm hostapi/schema/version.json
expect hostapi --affected
git commit -qam schema
echo '[]' > examples/workflows/example.json
expect 'internal/workflow runtime' --affected
rm examples/workflows/example.json
expect 'internal/workflow runtime' --affected
git commit -qam workflow
expect cmd/lcx --cached ./cmd/lcx

# --direct skips reverse-dependency fan-out; --no-runtime skips ./runtime;
# --runtime-run filters only ./runtime while running other packages in full;
# two-wave scheduling gives full --jobs width to both waves sequentially.
echo '// direct leaf edit' >> shared/main.go
echo '// same package' >> shared/main_test.go
echo '// isolated test' >> other/main_test.go
expect 'other shared' --direct
expect 'cmd/lcx mid observer other shared' --affected --runtime-run='^TestAbsent$'
git checkout -q -- shared/main.go shared/main_test.go other/main_test.go

echo '[]' > examples/workflows/example.json
expect internal/workflow --affected --no-runtime
expect internal/workflow --direct --no-runtime
rm examples/workflows/example.json

cat >> runtime/main_test.go <<'GO'
func TestTargetedRuntimeOnly(t *testing.T) {}
GO
git commit -qam runtime-targeted
expect '' --affected --no-runtime
echo '// runtime-only edit' >> runtime/main_test.go
expect '' --affected --no-runtime
expect '' --direct --no-runtime
expect runtime --direct --runtime-run='^TestOK$'
git checkout -q -- runtime/main_test.go

"$runner" --jobs=2 --json="$events" --runtime-run='^TestTargetedRuntimeOnly$' ./other ./runtime > "$tmp/out" 2>&1 || {
  cat "$tmp/out"; exit 1
}
jq -es --arg mod "$module" '
  [ .[] | select(.Action == "pass" and .Test != null) | [(.Package | ltrimstr($mod + "/")), .Test] ] | sort == [
    ["other", "TestHold"],
    ["other", "TestOK"],
    ["runtime", "TestTargetedRuntimeOnly"]
  ]' "$events" >/dev/null || { cat "$events" >&2; exit 1; }
expect_exit 1 "$runner" --jobs=2 --runtime-run='^TestMissingRuntimeCase$' ./other ./runtime
grep -q 'matched no runtime tests' "$tmp/out" || { cat "$tmp/out" >&2; exit 1; }

# Observe both widths and order at the boundary with the real Go processes.
# Failures from either wave must survive the other wave and keep both logs.
export REAL_GO=$(command -v go) WAVE_LOG="$tmp/waves"
cat > "$tmp/bin/go" <<'SH'
#!/bin/sh
case "$1 $2" in
  'test -json')
    "$REAL_GO" "$@"; code=$?
    echo "end $*" >> "$WAVE_LOG"
    exit "$code" ;;
  'test -c') echo "start $*" >> "$WAVE_LOG" ;;
esac
exec "$REAL_GO" "$@"
SH
chmod +x "$tmp/bin/go"
PATH="$tmp/bin:$PATH" "$runner" --no-lock --jobs=2 ./other ./runtime > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
awk 'NR==1 && /^end test -json .* -p 2 / { ordinary=1 }
     NR==2 && /^start test -c -p 2 / { runtime=1 }
     END { exit !(NR==2 && ordinary && runtime) }' "$WAVE_LOG" || { cat "$WAVE_LOG"; exit 1; }
for pkg in other runtime; do
  cat > "$pkg/fail_test.go" <<GO
package sample
import ("os"; "testing")
func TestFailure(t *testing.T) {
    if os.Getenv("FAIL_WAVE") == "$pkg" { t.Fatal("$pkg failed") }
}
GO
done
for pkg in other runtime; do
  FAIL_WAVE=$pkg expect_exit 1 "$runner" --jobs=2 --json="$events" ./other ./runtime
  grep -q "$pkg failed" "$tmp/out" || { cat "$tmp/out"; exit 1; }
  jq -es --arg bad "$module/$pkg" '
    [.[] | select(.Test=="TestFailure" and (.Action=="pass" or .Action=="fail"))] |
    length == 2 and any(.[]; .Package==$bad and .Action=="fail") and
    any(.[]; .Package!=$bad and .Action=="pass")' "$events" >/dev/null
done
rm other/fail_test.go runtime/fail_test.go

# Heavy non-runtime packages (e.g. cmd/lcx) are sharded in Wave 2 on fresh
# multi-worker runs, stay cacheable in Wave 1 under --cached, and enforce exact
# shard completeness when a batch exits early.
: > "$WAVE_LOG"
PATH="$tmp/bin:$PATH" "$runner" --no-lock --jobs=2 --json="$events" ./other ./cmd/lcx > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
awk 'NR==1 && /^end test -json .* -p 2 / { ordinary=1 }
     NR==2 && /^start test -c -p 2 / { sharded=1 }
     END { exit !(NR==2 && ordinary && sharded) }' "$WAVE_LOG" || { cat "$WAVE_LOG"; exit 1; }
jq -es --arg mod "$module" '
  [ .[] | select(.Action == "pass" and .Test != null) | [(.Package | ltrimstr($mod + "/")), .Test] ] | sort == [
    ["cmd/lcx", "TestFixture"],
    ["cmd/lcx", "TestOK"],
    ["other", "TestHold"],
    ["other", "TestOK"]
  ]' "$events" >/dev/null || { cat "$events" >&2; exit 1; }
: > "$WAVE_LOG"
PATH="$tmp/bin:$PATH" "$runner" --no-lock --cached --jobs=2 ./other ./cmd/lcx > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
awk 'NR==1 && /^end test -json .* -p 2 / { ordinary=1 }
     END { exit !(NR==1 && ordinary) }' "$WAVE_LOG" || { cat "$WAVE_LOG"; exit 1; }
cat > cmd/lcx/shard_crash_test.go <<'GO'
package main
import ("os"; "path/filepath"; "testing")
func TestShardA(t *testing.T) {
    if got := os.TempDir(); got != filepath.Clean(got) {
        t.Fatalf("unclean TMPDIR leaked into shard: %q", got)
    }
    if os.Getenv("CRASH_SHARD") == "1" { os.Exit(1) }
}
func TestShardB(t *testing.T) {}
func TestShardC(t *testing.T) {}
GO
mkdir -p "$tmp/trailing"
TMPDIR="$tmp/trailing/" "$runner" --jobs=2 ./cmd/lcx > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
CRASH_SHARD=1 expect_exit 1 "$runner" --jobs=2 ./cmd/lcx
grep -q "cmd/lcx tests without exactly one result:" "$tmp/out" || { cat "$tmp/out"; exit 1; }
grep -q "TestShardC" "$tmp/out" || { cat "$tmp/out"; exit 1; }
rm cmd/lcx/shard_crash_test.go

# --shard=I/N forms an exact disjoint union across 1..N (zero omissions, zero
# duplicates), includes brand-new unlisted packages, compiles non-runtime packages
# on at most one shard, and composes cleanly with --no-runtime, --race, and --run.
mkdir -p internal/brandnew
printf 'package brandnew\nimport "testing"\nfunc TestBrandNew(t *testing.T) {}\n' > internal/brandnew/main_test.go
cat >> runtime/main_test.go <<'GO'
func TestRuntimeShardTwo(t *testing.T) {}
func TestRuntimeShardThree(t *testing.T) {}
GO
git add internal/brandnew runtime/main_test.go && git commit -qm shard-fixture

collect_tests() {
  jq -rs --arg mod "$module" '
    [ .[] | select(.Test != null and (.Test | contains("/") | not) and (.Action == "pass" or .Action == "skip")) |
      [(.Package | ltrimstr($mod + "/")), .Test] ] | sort' "$@"
}
assert_disjoint_union() {
  local want_file=$1; shift
  jq -s --slurpfile want "$want_file" '
    [ .[] | .[] ] as $all
    | ($all | length) == ($all | unique | length)
      and ($all | sort) == $want[0]' "$@" >/dev/null || {
    echo "shard union mismatch against $want_file" >&2
    exit 1
  }
}

"$runner" --jobs=2 --json="$tmp/full.jsonl" ./... > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
collect_tests "$tmp/full.jsonl" > "$tmp/full.tests"
"$runner" --jobs=2 --shard=1/1 --json="$tmp/s11.jsonl" ./... > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
collect_tests "$tmp/s11.jsonl" > "$tmp/s11.tests"
cmp -s "$tmp/full.tests" "$tmp/s11.tests" || { echo "--shard=1/1 diverged from full run" >&2; exit 1; }

: > "$WAVE_LOG"
shard_files=()
for s in 1 2 3 4; do
  PATH="$tmp/bin:$PATH" "$runner" --no-lock --jobs=2 --shard="$s/4" --json="$tmp/s${s}_4.jsonl" ./... > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
  collect_tests "$tmp/s${s}_4.jsonl" > "$tmp/s${s}_4.tests"
  shard_files+=("$tmp/s${s}_4.tests")
done
assert_disjoint_union "$tmp/full.tests" "${shard_files[@]}"
grep -Fq '"internal/brandnew"' "$tmp/full.tests" || { echo "brandnew missing from full run" >&2; exit 1; }
# Non-runtime heavy package cmd/lcx must be compiled by exactly one shard across 1/4..4/4.
[[ $(grep -c "start test -c .* $module/cmd/lcx" "$WAVE_LOG") -eq 1 ]] || { cat "$WAVE_LOG"; exit 1; }

# --no-runtime + --shard=1/2..2/2
"$runner" --jobs=2 --no-runtime --json="$tmp/nort.jsonl" ./... > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
collect_tests "$tmp/nort.jsonl" > "$tmp/nort.tests"
shard_files=()
for s in 1 2; do
  "$runner" --jobs=2 --no-runtime --shard="$s/2" --json="$tmp/nort_${s}.jsonl" ./... > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
  collect_tests "$tmp/nort_${s}.jsonl" > "$tmp/nort_${s}.tests"
  shard_files+=("$tmp/nort_${s}.tests")
done
assert_disjoint_union "$tmp/nort.tests" "${shard_files[@]}"

# --race + --shard=1/2..2/2
shard_files=()
for s in 1 2; do
  "$runner" --jobs=2 --race --shard="$s/2" --json="$tmp/race_${s}.jsonl" ./other ./runtime > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
  collect_tests "$tmp/race_${s}.jsonl" > "$tmp/race_${s}.tests"
  shard_files+=("$tmp/race_${s}.tests")
done
"$runner" --jobs=2 --json="$tmp/or.jsonl" ./other ./runtime > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
collect_tests "$tmp/or.jsonl" > "$tmp/or.tests"
assert_disjoint_union "$tmp/or.tests" "${shard_files[@]}"

# Shards > packages (./other across 4 shards) and shards > matched runtime tests (1 test across 4 shards)
"$runner" --jobs=2 --json="$tmp/other_full.jsonl" ./other > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
collect_tests "$tmp/other_full.jsonl" > "$tmp/other_full.tests"
shard_files=()
for s in 1 2 3 4; do
  "$runner" --jobs=2 --shard="$s/4" --json="$tmp/other_${s}.jsonl" ./other > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
  collect_tests "$tmp/other_${s}.jsonl" > "$tmp/other_${s}.tests"
  shard_files+=("$tmp/other_${s}.tests")
done
assert_disjoint_union "$tmp/other_full.tests" "${shard_files[@]}"

shard_files=()
for s in 1 2 3 4; do
  "$runner" --jobs=2 --shard="$s/4" --run='^TestTargetedRuntimeOnly$' --json="$tmp/rt1_${s}.jsonl" ./runtime > "$tmp/out" 2>&1 || { cat "$tmp/out"; exit 1; }
  collect_tests "$tmp/rt1_${s}.jsonl" > "$tmp/rt1_${s}.tests"
  shard_files+=("$tmp/rt1_${s}.tests")
done
printf '[["runtime","TestTargetedRuntimeOnly"]]\n' > "$tmp/rt1_want.tests"
assert_disjoint_union "$tmp/rt1_want.tests" "${shard_files[@]}"
expect_exit 1 "$runner" --jobs=2 --shard=2/4 --run='^TestAbsent$' ./runtime
grep -q 'matched no runtime tests' "$tmp/out" || { cat "$tmp/out" >&2; exit 1; }

git rm -rfq internal/brandnew
git checkout -q HEAD~1 -- runtime/main_test.go
git commit -qm cleanup-shard-fixture

# Put the Desktop runner and its helpers in the disposable checkout: it resolves
# the root relative to itself and must never inspect the caller's dirty tree.
mkdir -p desktop/scripts desktop/internal/backend desktop/frontend/src/lib desktop/docs
cp "${runner%/*}"/test-{affected.py,process.sh,lock.py} scripts/
cp "${runner%/*}/../desktop/scripts/test.sh" desktop/scripts/
desk=$PWD/desktop/scripts/test.sh
printf 'package desktop\n' > desktop/backend.go
cat > desktop/internal/backend/gate_test.go <<'GO'
package backend
import ("os"; "os/exec"; "testing")
func TestDaemon(t *testing.T) {
    if err := exec.Command(os.Getenv("LCX_WAVE0_DAEMON")).Run(); err != nil { t.Fatal(err) }
}
GO
echo keep > shared/presets/keep.md
git add desktop scripts README.md shared/presets/keep.md
git commit -qm desktop
skip_desktop() {
  expect_exit 0 "$desk" --affected "$@"
  grep -q 'skipping' "$tmp/out" || { cat "$tmp/out"; exit 1; }
}
run_desktop() {
  expect_exit 0 /bin/bash -x "$desk" --no-lock --jobs=3 --affected "$@"
  grep -Eq 'go test .* -p 3 ' "$tmp/out" && grep -Fq "$module/desktop/internal/backend" "$tmp/out" || { cat "$tmp/out"; exit 1; }
}
skip_desktop
expect_exit 2 "$desk" --jobs=0
expect_exit 2 "$desk" --affected ''
expect_exit 128 "$desk" --affected missing-ref
echo notes >> desktop/docs/guide.md
echo notes >> README.md
skip_desktop
echo '// visual only' > desktop/frontend/src/view.ts
skip_desktop
echo '// probe tooling' > desktop/scripts/probe.js
skip_desktop
rm desktop/scripts/probe.js
printf 'package main\n' > cmd/lcx/extra_windows.go
skip_desktop
rm cmd/lcx/extra_windows.go
echo '// test only' >> shared/main_test.go
skip_desktop
echo '// production dependency' >> shared/main.go
run_desktop ./internal/backend
git commit -qam mixed
run_desktop HEAD~1 ./internal/backend
echo 'package backend' > desktop/internal/backend/gate.go
run_desktop
rm desktop/internal/backend/gate.go
echo '// wire contract' > desktop/frontend/src/lib/bridge.ts
run_desktop
rm desktop/frontend/src/lib/bridge.ts
rm shared/presets/default.md
run_desktop
# Removing the last embed breaks go list: that is an error, not a skip.
rm shared/presets/keep.md
expect_exit 1 "$desk" --affected
grep -q 'no matching files found' "$tmp/out"
git checkout -q -- shared/presets/default.md shared/presets/keep.md
rm desktop/docs/guide.md desktop/frontend/src/view.ts

printf 'package main\nfunc main() { missingFixtureSymbol() }\n' > cmd/lcx/testdata/fixture/main.go
if "$runner" --affected > "$tmp/broken" 2>&1; then exit 1; fi
grep -q 'missingFixtureSymbol' "$tmp/broken" || { cat "$tmp/broken"; exit 1; }
echo 'ok  selection, direct/runtime filters, two-wave scheduling and failures, Desktop affected, cache, locks and race job budgets'
