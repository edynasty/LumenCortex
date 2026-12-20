#!/usr/bin/env bash
# Offline, disposable fixture. Optional argument: a baseline Skill directory for red checks.
set -euo pipefail
export GOWORK=off GOFLAGS= GOPROXY=off GOSUMDB=off LC_ALL=C
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=Fixture GIT_AUTHOR_EMAIL=fixture@example.invalid
export GIT_COMMITTER_NAME=$GIT_AUTHOR_NAME GIT_COMMITTER_EMAIL=$GIT_AUTHOR_EMAIL
skill=$(cd "$(dirname "$0")/.." && pwd -P)
fixture_scripts=$skill/scripts
if (($#)); then skill=$(cd "$1" && pwd -P); fi
S=$skill/scripts
report=$skill/../../../docs/reports/lc-testing-v1
tmp=$(mktemp -d "${TMPDIR:-/tmp}/lc-regression.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
ok=0; bad=0; out=$tmp/out; err=$tmp/err; status=0
run() { status=0; "$@" > "$out" 2> "$err" || status=$?; }
line() { grep -Eq -- "$1" "$out"; }
diag() { grep -Eq -- "$1" "$err"; }
no_docs() { ! line '^DOCS_ONLY'; }
check() {
  local name=$1; shift
  if "$@"; then printf 'PASS %s\n' "$name"; ok=$((ok+1)); else
    printf 'FAIL %s (command exit=%s)\n' "$name" "$status"; cat "$out" "$err"; bad=$((bad+1));
  fi
}
exit_is() { [[ "$status" == "$1" ]]; }
rejected() { [[ "$status" != 0 && ! -s "$out" ]] && diag "$1"; }
partial() { exit_is 1 && line '^GRAPH_INCOMPLETE' && line '^== RUNTIME GROUPS' && no_docs; }
tracked() { exit_is 0 && line "$1" && line '^example.invalid/fixture/pkg$' && line '^example.invalid/fixture/caller$' && no_docs; }
fixture_owner() {
  flag '^TEST_CHANGE:' && ! line '^UNKNOWN_FILES:' &&
    [[ $(sed -n '/^== PACKAGES$/,/^== IMPORTERS/{ /^== /!p; }' "$out") == "example.invalid/fixture$1" ]] &&
    { [[ -z "$1" ]] || line '^example[.]invalid/fixture/caller$'; }
}
doc_only() { exit_is 0 && line '^DOCS_ONLY'; }
all_risks() { flag '^CONCURRENCY:' && line '^PERSISTENCE:' && line '^PROCESS:' && line '^PLATFORM:' && line '^PERMISSIONS:' && line '^PROVIDER_WIRE:'; }
capabilities() { flag '^TOOLS_TRUST' && line '^runtime/capabilities.go: Prompt MCP'; }
unknown_runtime() { exit_is 0 && line '^runtime/unknown_surface.go: RUNTIME_FALLBACK'; }
test_main() { exit_is 0 && line '^SHARED_TEST_HELPER:.*RUNTIME_FALLBACK'; }
both_paths() { partial && line '^moving/value.go$' && line '^moved/value.go$'; }
before_stale() { rejected 'stale glob.*schema_test.go'; }
provider_deleted() { partial && line '^PROVIDER_WIRE'; }
missing_name() { exit_is 1 && diag '^TestHelperNewButReal$'; }
failure_event() { exit_is 1 && line '"Action":"fail".*"Test":"TestFail"'; }
pass_group() { exit_is 0 && line '"Action":"pass".*"Test":"Test_prompt"'; }
inventory_optional() { exit_is 0 && line '^INVENTORY total=' && diag '^OPTIONAL_CANDIDATE_RULE_ABSENT'; }
timeout_event() { exit_is 1 && line 'test timed out'; }
no_tests_event() { reject_events && line 'no tests to run'; }
bad_exec_status() { exit_is 37 && diag 'injected go tool failure'; }
flag() { exit_is 0 && line "$1" && no_docs; }
reject_events() { [[ "$status" != 0 ]] && diag 'no verified execution'; }
pass_selected() {
  exit_is 0 && jq -es '([.[] | select(.Action == "pass" and .Test != null and (.Test | contains("/") | not)) | .Test] | sort) == ["TestMultiLine","TestOtherName","TestSpaced","TestUnderscore"]' "$out" >/dev/null
}
policy() {
  grep -Fq 'Ordinary delivery runs the L1/L2/L3' "$skill/SKILL.md" &&
  grep -Fq 'ordinary delivery uses impact/risk-required L1/L2/L3' "$skill/references/test-matrix.md" &&
  grep -Fq 'Decided: minimal sufficient iteration' "$report/LC_TESTING_DESIGN.md" &&
  ! grep -ERq 'pending planner decision|until it is decided|LT-D1 open|run the whole group before hand-off|go test[^`]*-run "\$\(' "$skill/SKILL.md" "$skill/references" "$report"
}
portability() {
  grep -Fq '.agents/skills/lc-testing/scripts/affected.sh' "$skill/references/acceptance.md" &&
  ! grep -Eq 'bench/evidence/[^ /`]+-[0-9]{8}|7c032ae' "$skill/references/acceptance.md"
}

mkdir -p "$tmp/module"; cd "$tmp/module"
git init -q -b main; git config core.quotepath true
mkdir -p 'pkg/testdata/含 空格' caller docs internal/agent provider/sample runtime
printf 'module example.invalid/fixture\n\ngo 1.23\n' > go.mod
printf 'package fixture\n' > root.go
printf 'package pkg\nconst Value = 1\n' > pkg/value.go
printf 'package caller\nimport "example.invalid/fixture/pkg"\nconst Value = pkg.Value\n' > caller/use.go
cat > pkg/embed.go <<'EOF'
package pkg
import "embed"
//go:embed text*.md
var messages embed.FS
EOF
printf 'one\n' > pkg/text1.md; printf 'two\n' > pkg/text2.md
cat > docs/schema.go <<'EOF'
package docs
import _ "embed"
//go:embed lumencortex.schema.json
var schema string
EOF
printf '{}\n' > docs/lumencortex.schema.json
printf 'base\n' > 'pkg/testdata/含 空格/文件.txt'
cat > pkg/risk.go <<'EOF'
//go:build darwin || linux
package pkg
import ("sync"; "database/sql"; "os/exec")
var mu sync.Mutex
var db *sql.DB
var cmd *exec.Cmd
var permissionRevoked bool
type ProviderRequest struct{}
EOF
printf 'package runtime\n' > runtime/runtime.go
printf 'package runtime\n' > runtime/capabilities.go
printf 'package runtime\n' > runtime/unknown_surface.go
printf 'package agent\n' > internal/agent/transcript.go
printf 'package sample\n' > provider/sample/wire.go
printf 'package runtime\n' > runtime/projection_other.go
printf 'package runtime\n' > runtime/governor_more.go
printf 'package runtime\n' > runtime/experience_more.go
printf 'package runtime\n' > runtime/cognitive_more.go
cat > runtime/renamed_setup_test.go <<'EOF'
package runtime
import "testing"
func TestMain(m *testing.M) { m.Run() }
EOF
for f in prompt agents catalog capability_sample interactive models schema; do
  printf 'package runtime\nimport "testing"\nfunc Test_%s(t *testing.T) {}\n' "$f" > "runtime/${f}_test.go"
done
printf '# Plain docs\n' > README.md
git add .; git commit -qm fixture
base=$(git rev-parse HEAD)
rewind() { git reset -q --hard "$base"; git clean -qfd; }
run "$S/affected.sh" invalid; check 'A24 invalid base' exit_is 2
printf '\nchange\n' >> README.md
run "$S/affected.sh"; check 'A25 explicit non-embedded doc' doc_only
rewind
for phase in untracked staged unstaged deleted; do
  name='pkg/testdata/含 空格/文件.txt'
  case "$phase" in
    untracked) name='pkg/testdata/new 中文.txt'; printf 'new\n' > "$name" ;;
    staged) printf 'changed\n' >> "$name"; git add -- "$name" ;;
    unstaged) printf 'changed\n' >> "$name" ;;
    deleted) rm -- "$name" ;;
  esac
  run "$S/affected.sh"; check "A09–A11 UTF-8/space $phase" tracked "^$name$"
  rewind
done
for name in testdata/main.go testdata/server/main.go pkg/testdata/main.go pkg/testdata/fakeserver/main.go pkg/testdata/sub/testdata/main.go; do
  mkdir -p "${name%/*}"
  printf 'package main\nfunc main() {}\n' > "$name"
  case "$name" in pkg/*) owner=/pkg;; *) owner='';; esac
  run "$S/affected.sh"; check "A3 Go fixture owner: $name" fixture_owner "$owner"
  rewind
done
mkdir -p pkg/testdata/fakeserver
printf 'package main\nfunc main() {}\n' > pkg/testdata/fakeserver/main.go
printf 'fixture\n' > pkg/testdata/fakeserver/input.txt
git add pkg/testdata; git commit -qm 'nested executable fixture'
run "$S/affected.sh" "$base" HEAD; check 'A3 committed Go fixture and data share owner' fixture_owner /pkg
rm pkg/testdata/fakeserver/input.txt
run "$S/affected.sh" HEAD; check 'A3 deleted input next to Go helper' fixture_owner /pkg
rewind
for name in scripts/release-check.sh src/index.js benchmarks/run.py unknown.xyz; do
  case "$name" in */*) mkdir -p "${name%/*}";; esac
  printf 'fixture\n' > "$name"
  run "$S/affected.sh"
  case "$name" in
    unknown.xyz) check "A19 $name" flag '^UNKNOWN_FILES:' ;;
    scripts/*) check "A18 $name" flag '^CI_SCRIPTS:' ;;
    *) check "A19 $name" flag '^NON_GO_CODE:' ;;
  esac
  rewind
done
printf '{"changed":true}\n' > docs/lumencortex.schema.json
run "$S/affected.sh"; check 'A12 embedded schema is wide' flag '^WIDE:'; rewind
printf 'changed\n' > pkg/text1.md
run "$S/affected.sh"; check 'A14 arbitrary embed Markdown' tracked '^pkg/text1.md$'; rewind
rm pkg/text1.md
run "$S/affected.sh"; check 'A14 removed member of a surviving embed glob' tracked '^pkg/text1.md$'; rewind
rm pkg/risk.go
run "$S/affected.sh"; check 'A03 deleted Go file retains both content/path risks' all_risks; rewind
printf 'package pkg\n' > pkg/risk.go; git add pkg/risk.go
printf 'package pkg\ntype ProviderRequest struct{}\n' > pkg/risk.go
run "$S/affected.sh"; check 'A03 old content survives a staged replacement' all_risks; rewind
rm provider/sample/wire.go
run "$S/affected.sh"; check 'A03 removed provider path' provider_deleted; rewind
rm pkg/*.go
run "$S/affected.sh"; check 'A05/A08 deleted package with remaining importer' partial; rewind
mkdir moving moved; git mv pkg/value.go moving/value.go
printf 'package caller\nimport pkg "example.invalid/fixture/moving"\nconst Value = pkg.Value\n' > caller/use.go
git add caller/use.go; git commit -qm 'move fixture setup'
git mv moving/value.go moved/value.go
run "$S/affected.sh"; check 'A06 cross-package move with broken state' both_paths; rewind
mkdir 'bad pkg'; printf 'package bad\n' > 'bad pkg/bad.go'
run "$S/affected.sh"; check 'A23 malformed import path' partial; rewind
cat > caller/broken_test.go <<'EOF'
package caller
import _ "example.invalid/fixture/absent"
EOF
run "$S/affected.sh"; check 'A05 test-only broken dependency' partial; rewind
mkdir moved; git mv pkg/value.go moved/value.go
printf 'package caller\nimport "example.invalid/fixture/moved"\nconst Value = moved.Value\n' > caller/use.go
git add caller/use.go; git commit -qm move
range_move() { exit_is 0 && line '^example.invalid/fixture/pkg$' && line '^example.invalid/fixture/moved$'; }
run "$S/affected.sh" "$base" HEAD; check 'A07 committed move with repaired imports' range_move; rewind
for name in internal/agent/transcript.go runtime/projection_other.go runtime/governor_more.go runtime/experience_more.go runtime/cognitive_more.go; do
  printf '\n// changed\n' >> "$name"
  run "$S/affected.sh"
  case "$name" in
    *transcript*|*projection*) check "A20 $name" flag '^CONTEXT_CACHE' ;;
    *) check "A20 $name" flag '^COGNITIVE' ;;
  esac
  rewind
done
printf '\n// changed\n' >> runtime/capabilities.go
run "$S/affected.sh"; check 'A22 capabilities selects Prompt and MCP' capabilities; rewind
printf '\n// changed\n' >> runtime/unknown_surface.go
run "$S/affected.sh"; check 'A22 unknown runtime surface falls back' unknown_runtime; rewind
printf '\n// changed\n' >> runtime/renamed_setup_test.go
run "$S/affected.sh"; check 'A22 arbitrary TestMain file is shared' test_main; rewind

run "$S/runtime-group.sh" TypoGroup; check 'R01 unknown group' rejected 'unknown group'
run "$S/runtime-group.sh" Prompt TypoGroup; check 'R02 mixed valid and invalid groups' rejected 'unknown group'
run "$S/runtime-group.sh" --run --timeout=5s Prompt TypoGroup; check 'R01 safe executor rejects typo before Go execution' rejected 'unknown group'
run "$S/runtime-group.sh" --run --timeout=5s Prompt; check 'R02 valid group executes selected tests' pass_group
rm runtime/schema_test.go
run "$S/runtime-group.sh" Prompt; check 'R03 stale required glob' before_stale; rewind
run "$S/runtime-group.sh" --check absent_ref; check 'R06 invalid check argument' rejected 'checkout|invalid object'

# Supply one actual test per required glob. Leave the explicitly optional rules absent.
"$fixture_scripts/runtime-group.sh" --list > "$tmp/rules"
number=0
while read -r group rules; do
  set -f
  for rule in $rules; do
    case "$rule" in 'agent_intelligence*_test.go'|'cache_*_test.go'|'receipt_*_test.go'|'v2_note*_test.go'|'v2_prompt*_test.go') continue;; esac
    f=runtime/${rule//\*/fixture}
    if [[ ! -f "$f" ]]; then
      number=$((number+1))
      printf 'package runtime\nimport "testing"\nfunc TestGenerated%s(_ *testing.T) {}\n' "$number" > "$f"
    fi
  done
  set +f
done < "$tmp/rules"
run "$S/runtime-group.sh" --check; check 'R03 pre-candidate rules diagnosed, inventory passes' inventory_optional
run "$S/runtime-group.sh" --check --require-candidate; check 'R03 required candidate rule cannot be missing' rejected 'stale glob.*v2_prompt'
cat > runtime/new_surface_test.go <<'EOF'
package runtime
import "testing"
func TestHelperNewButReal(_ *testing.T) {}
EOF
run "$S/runtime-group.sh" --check; check 'R05 catches new executable test even with TestHelper prefix' missing_name
rewind

cat > pkg/ok_test.go <<'EOF'
package pkg
import tt "testing"
/*
func TestInsideBlockComment(t *testing.T) {}
*/
func TestOtherName(test *tt.T) { test.Run("sub", func(_ *tt.T) {}) }
func TestUnderscore(_ *tt.T) {}
func TestMultiLine(
    target *tt.T,
) {}
EOF
cat > 'pkg/with space_test.go' <<'EOF'
package pkg
import "testing"
func TestSpaced(t *testing.T) {}
EOF
cat > pkg/irrelevant_test.go <<'EOF'
package pkg
import "testing"
func TestIrrelevant(t *testing.T) {}
EOF
cat > pkg/helper_test.go <<'EOF'
package pkg
/*
func TestNotADeclaration(t *testing.T) {}
*/
func helper() {}
EOF
cat > pkg/excluded_test.go <<'EOF'
//go:build lc_fixture_explicit
package pkg
import "testing"
func TestExcluded(t *testing.T) {}
EOF
cat > pkg/fail_test.go <<'EOF'
package pkg
import "testing"
func TestFail(t *testing.T) { t.Fatal("fixture failure") }
EOF
cat > pkg/slow_test.go <<'EOF'
package pkg
import ("testing"; "time")
func TestTimeout(t *testing.T) { <-time.After(time.Minute) }
EOF
cat > pkg/skip_test.go <<'EOF'
package pkg
import "testing"
func TestSkip(t *testing.T) { t.Skip("fixture skip") }
EOF
run "$S/run-regex.sh" pkg/ok_test.go ./pkg/ok_test.go 'pkg/with space_test.go'
check 'X06/X07/X09/X10 Go syntax and equivalent paths' line '^\^\(TestMultiLine\|TestOtherName\|TestSpaced\|TestUnderscore\)\$$'
run "$S/run-regex.sh" --run pkg/ok_test.go ./pkg/ok_test.go 'pkg/with space_test.go'
check 'X01 executed exactly selected top-level targets' pass_selected
run "$S/run-regex.sh" --run pkg/helper_test.go; check 'X04 empty set (comment-only test)' rejected 'no selectable tests'
run "$S/run-regex.sh" pkg/helper_test.go; check 'X04 selector mode also diagnoses zero matches' rejected 'no selectable tests'
run "$S/run-regex.sh" --run pkg/excluded_test.go; check 'X05 build-tag excluded is not PASS' rejected 'NOT_RUN\(platform'
run "$S/run-regex.sh" --run pkg/ok_test.go pkg/excluded_test.go; check 'X05 mixed explicit platform targets do not execute' rejected 'excluded; no tests executed'
run "$S/run-regex.sh" --run --tags=lc_fixture_explicit pkg/excluded_test.go; check 'X05 same tag for discovery and execution' line '"Action":"pass".*"Test":"TestExcluded"'
run "$S/run-regex.sh" --run pkg/fail_test.go; check 'X02 preserve test failure' failure_event
run "$S/run-regex.sh" --run --timeout=1s pkg/slow_test.go; check 'X03 preserve timeout' timeout_event
run "$S/run-regex.sh" --run pkg/skip_test.go; check 'X12 all selected skipped' reject_events
run "$S/run-regex.sh" pkg/ok_test.go runtime/prompt_test.go; check 'X08 multiple packages' rejected 'several packages'
run "$S/run-regex.sh" pkg/missing_test.go; check 'X11 missing path' rejected 'invalid test file'

# TestMain can return success without m.Run(): Go lists no names in that case.
mkdir noop
cat > noop/noop_test.go <<'EOF'
package noop
import "testing"
func TestMain(_ *testing.M) {}
func TestNeverRan(t *testing.T) { t.Fatal("not reached") }
EOF
run "$S/run-regex.sh" --run noop/noop_test.go; check 'X13 TestMain suppresses discovery' rejected 'no selectable tests'

# A controlled Go shim exercises exit propagation and JSON validation after real discovery.
real_go=$(command -v go); export real_go
mkdir "$tmp/bin"
cat > "$tmp/bin/go" <<'EOF'
#!/bin/sh
for arg do
  [ "$arg" = -json ] || continue
  [ "$1" = test ] || continue
  case "$INJECT" in
    error) echo 'injected go tool failure' >&2; exit 37 ;;
    unrelated) exec "$real_go" test -json -count=1 -run '^TestIrrelevant$' . ;;
    none) exec "$real_go" test -json -count=1 -run '^TestDoesNotExist$' . ;;
  esac
done
exec "$real_go" "$@"
EOF
chmod +x "$tmp/bin/go"
run env PATH="$tmp/bin:$PATH" INJECT=error "$S/run-regex.sh" --run pkg/ok_test.go
check 'X14 Go exit code and stderr propagate, even through JSON stream' bad_exec_status
run env PATH="$tmp/bin:$PATH" INJECT=unrelated "$S/run-regex.sh" --run pkg/ok_test.go
check 'X15 unrelated tests passing is not verification' reject_events
run env PATH="$tmp/bin:$PATH" INJECT=none "$S/run-regex.sh" --run pkg/ok_test.go
check 'X16 Go exit 0 with no tests to run is not verification' no_tests_event

: > "$out"; : > "$err"; status=0
check 'D01 LT-D1 cadence and safe examples consistent' policy
check 'D02 L4 uses task scope and module-root helpers' portability
printf 'SUMMARY pass=%s fail=%s\n' "$ok" "$bad"
((bad == 0))
