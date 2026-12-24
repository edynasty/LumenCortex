#!/usr/bin/env bash
# Offline end-to-end tests of scripts/test.sh using a disposable two-package module.
set -euo pipefail
runner=$(cd "$(dirname "$0")/../../../.." && pwd -P)/scripts/test.sh
export GOPROXY=off GOWORK=off GOFLAGS=
tmp=$(mktemp -d "${TMPDIR:-/tmp}/lcx-shards.XXXXXX")
child=''; parent=''
cleanup() {
  if [[ -n $parent ]]; then kill -TERM "$parent" 2>/dev/null || :; wait "$parent" || :; fi
  if [[ -n $child ]]; then kill -KILL "$child" 2>/dev/null || :; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
cd "$tmp"
mkdir runtime plain raceonly scratch
export TMPDIR=$PWD/scratch
printf 'module github.com/edynasty/LumenCortex\n\ngo 1.25.0\n' > go.mod
cat > runtime/sample_test.go <<'GO'
package runtime
import ("flag"; "fmt"; "os"; "os/signal"; "syscall"; "testing"; "time")
func TestMain(m *testing.M) {
    flag.Parse()
    if os.Getenv("SCENARIO") == "bad-list" && flag.Lookup("test.list").Value.String() != "" {
        fmt.Println("Test.*|TestBogus")
    }
    status := m.Run()
    if os.Getenv("SCENARIO") == "mask" { status = 0 }
    os.Exit(status)
}
func TestA(t *testing.T) {
    switch os.Getenv("SCENARIO") {
    case "mask": t.Fatal("masked failure")
    case "bad-list": os.WriteFile("../ran", nil, 0600)
    case "crash": os.Exit(23)
    case "timeout": time.Sleep(time.Minute)
    case "cancel":
        signal.Ignore(syscall.SIGTERM)
        f, err := os.OpenFile("../ready", os.O_WRONLY, 0600)
        if err != nil { t.Fatal(err) }
        fmt.Fprintln(f, os.Getpid())
        f.Close()
        time.Sleep(time.Minute)
    }
}
func TestAA(t *testing.T) { t.Run("x/y|z", func(t *testing.T) {}) }
func TestA_1(t *testing.T) {}
func Test世界(t *testing.T) {}
func TestSkipped(t *testing.T) { t.Skip("fixture") }
func FuzzSeed(f *testing.F) { f.Add(1); f.Fuzz(func(t *testing.T, i int) {}) }
func Example() { fmt.Println(1) // Output: 1
}
GO
cat > plain/sample_test.go <<'GO'
package plain
import ("os"; "testing"; "time")
func TestOrdinary(t *testing.T) {
    if os.Getenv("SCENARIO") == "serial" { time.Sleep(2*time.Second) }
}
GO
cat > raceonly/sample_test.go <<'GO'
//go:build race

package raceonly
import "testing"
func TestRaceOnly(t *testing.T) { t.Fatal("race-only failure") }
GO
bad=0
check() {
  if "$@"; then printf 'PASS %s\n' "$SCENARIO"; else
    printf 'FAIL %s (exit %s)\n' "$SCENARIO" "$rc"; cat out; bad=1
  fi
}
run() {
  export SCENARIO=$1; shift
  rc=0
  "$runner" --json="$tmp/$SCENARIO.jsonl" "$@" > out 2>&1 || rc=$?
}
failed() { [[ $rc != 0 ]] && grep -q "$1" out; }
serial() {
  [[ $rc == 0 ]] && jq -es '
    [.[] | select(.Test != null and (.Test|contains("/")|not) and (.Action=="pass" or .Action=="skip")) | .Test] as $names |
    ($names|sort) == (["TestA","TestAA","TestA_1","Test世界","TestSkipped","Example","FuzzSeed","TestOrdinary"]|sort) and
    ([.[] | select(.Test=="TestOrdinary" and .Action=="pass") | .Time][0] <
     ([.[] | select(.Package|endswith("/runtime")) | .Time]|min))' serial.jsonl >/dev/null
}
run serial --jobs=1 ./plain ./runtime; check serial
run mask --jobs=2 ./runtime; check failed 'masked failure'
invalid_list() { [[ $rc != 0 && ! -e ran ]]; }
run bad-list --jobs=2 ./runtime; check invalid_list
run crash --jobs=2 ./runtime; check failed 'FAIL'
run timeout --jobs=2 --timeout=200ms ./runtime; check failed 'timed out'
run race --race --jobs=2 ./plain ./raceonly/...; check failed 'race-only failure'
export SCENARIO=cancel
mkfifo ready
exec 3<>ready
"$runner" --jobs=2 ./runtime > out 2>&1 3>&- &
parent=$!
read -r -t 30 child <&3 || { cat out; exit 1; }
kill -TERM "$parent"
rc=0; wait "$parent" || rc=$?; parent=''
cancelled() { [[ $rc == 130 ]] && ! kill -0 "$child" 2>/dev/null; }
check cancelled
if kill -0 "$child" 2>/dev/null; then kill -KILL "$child" 2>/dev/null || :; fi
child=''
printf 'package runtime\nvar _ = missingSymbol\n' > runtime/broken_test.go
run compile --jobs=2 ./runtime; check failed 'missingSymbol'
exit "$bad"
