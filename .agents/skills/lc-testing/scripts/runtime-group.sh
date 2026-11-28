#!/usr/bin/env bash
# From the Core module root (checked-out tree or archive):
#   runtime-group.sh [--run [--timeout=20m] [--race]] Group ...
#   runtime-group.sh --list
#   runtime-group.sh --check [--require-candidate]  # reconcile native go test -list by name
# The default stdout is a selector, not execution evidence. Prefer --run.
set -euo pipefail
export GOWORK=off GOFLAGS= LC_ALL=C
here=$(cd "$(dirname "$0")" && pwd -P)
fail() { printf 'runtime-group.sh: %s\n' "$*" >&2; exit 2; }

groups=(Prompt Provider Context Cognitive Persistence Lifecycle Process Worktree MCP Debugger Eval Hub)
globs() {
  case $1 in
    Prompt)      echo "prompt_test.go agents_test.go catalog_test.go capabilit*_test.go interactive_test.go models_test.go schema_test.go v2_prompt*_test.go" ;;
    Provider)    echo "auto_*_test.go astra_provider_error_test.go request_envelope_test.go echo_test.go e2e_provenance_test.go review_metering_test.go cache_*_test.go" ;;
    Context)     echo "context_*_test.go projection_test.go window_test.go taskstate_test.go threads_test.go messages_test.go readback_test.go receipt_*_test.go v2_note*_test.go" ;;
    Cognitive)   echo "cognition*_test.go cognitive*_test.go experience*_test.go governor*_test.go checks_test.go verification_*_test.go derived_test.go constraints*_test.go" ;;
    Persistence) echo "statedir_test.go globaldir_test.go state_test.go session_*_test.go deletion*_test.go journal_whitelist_test.go metadata_ownership_test.go txcount_engine_test.go commitcount_test.go run_id_test.go" ;;
    Lifecycle)   echo "agent_test.go agent_intelligence*_test.go lifecycle*_test.go checkpoint_resume_test.go crash_combined_unix_test.go execution_crash_unix_test.go execution_retry_test.go execution_test.go request_crash_unix_test.go runlock*_test.go revoke*_test.go start_*_test.go supervisor_test.go delivery*_test.go bench003_timeout_test.go jobgate_test.go engine_test.go events_test.go runtime_events_test.go approvals_test.go tasks_test.go" ;;
    Process)     echo "jobs*_test.go schedules_test.go crossprocess_unix_test.go command_hook_test.go hooks_platform_test.go" ;;
    Worktree)    echo "worktree*_test.go editing*_test.go git_cost_test.go readexits_test.go" ;;
    MCP)         echo "mcp_*_test.go plugins_test.go" ;;
    Debugger)    echo "dap*_test.go agent_debugger_test.go inspector_test.go lsp_test.go diagnostics_test.go" ;;
    Eval)        echo "eval*_test.go notebooks*_test.go execution_notebooks*_test.go xreview_process_*_test.go" ;;
    Hub)         echo "hub*_test.go subagents_test.go delegation_agents_test.go xreview_hub*_test.go" ;;
    *) return 2 ;;
  esac
}
# These optional rules describe features absent on pre-candidate trees. On a
# target expected to have them, --require-candidate also checks their presence.
candidate_rule() {
  case "$1" in agent_intelligence\*_test.go|cache_\*_test.go|receipt_\*_test.go|v2_note\*_test.go|v2_prompt\*_test.go) return 0;; *) return 1;; esac
}

case ${1:-} in
  -h|--help) sed -n '2,6p' "$0"; exit 0 ;;
  --list)
    (($# == 1)) || fail 'unexpected --list argument'
    for g in "${groups[@]}"; do printf '%-12s %s\n' "$g" "$(globs "$g")"; done
    exit 0 ;;
  --suggest)
    shift
    set -f
    for f in "$@"; do
      s=${f##*/}; s=${s%.go}; s=${s%_test}
      case "$s" in *_unix|*_linux|*_darwin|*_windows) s=${s%_*};; esac
      hits=''
      case "$s" in
        testutil|commitcount|experience_application) hits='SHARED_TEST_HELPER: RUNTIME_FALLBACK: run ./runtime (probe first)' ;;
        capabilities) hits='Prompt MCP (add Worktree for file tools)' ;;
        instructions|skills) hits='Prompt' ;;
        knowledge) hits='Cognitive' ;;
        repository) hits='Worktree' ;;
        templates) hits='MCP Prompt' ;;
        transcript|projection*) hits='Context' ;;
        *)
          for g in "${groups[@]}"; do
            patterns=$(globs "$g")
            for p in $patterns; do
              if [[ ${s}_test.go == $p || ${s%%_*}_test.go == $p || ${s%%_*}_x_test.go == $p ]]; then
                hits="${hits:+$hits }$g"; break
              fi
            done
          done ;;
      esac
      printf '%s: %s\n' "$f" "${hits:-RUNTIME_FALLBACK: map dependencies manually or run ./runtime (probe first)}"
    done
    exit 0 ;;
esac

check=0; require_candidate=0; run_args=()
if [[ ${1:-} == --check ]]; then
  shift; check=1
  if [[ ${1:-} == --require-candidate ]]; then shift; require_candidate=1; fi
  (($# == 0)) || fail 'run --check in the intended checkout; REF arguments do not validate compiled tests'
  set -- "${groups[@]}"
elif [[ ${1:-} == --run ]]; then
  shift; run_args=(--run --timeout=20m)
  while (($#)); do
    case "$1" in --timeout=*|--race|--tags=*) run_args+=("$1"); shift;; *) break;; esac
  done
fi
(($#)) || fail 'provide at least one group'
# Validate the entire request before touching the package or expanding globs.
for g in "$@"; do globs "$g" >/dev/null || fail "unknown group '$g' (groups: ${groups[*]})"; done
[[ -f go.mod && -d runtime ]] || fail 'run from the Go module root containing runtime/'
tmp=$(mktemp -d "${TMPDIR:-/tmp}/lc-groups.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/excluded" <<'EOF'
TestHelperCrashAfterATool
TestHelperCrashAtRequestPoint
TestHelperCrashAtToolPoint
TestHelperCrossProcess
TestHelperHoldRun
TestHelperKillDuringDeletion
TestHelperOpenWorkspace
TestHelperRuntimeMCPServer
TestT1PerfBaseline
EOF
sort -o "$tmp/excluded" "$tmp/excluded"
: > "$tmp/covered"
if ((check)); then
  go test -mod=readonly -timeout=2m -list '^Test' ./runtime > "$tmp/listed"
  awk '/^Test[^[:space:]]*$/ { print }' "$tmp/listed" | sort -u > "$tmp/all"
fi

files=()
shopt -s nullglob
for g in "$@"; do
  pattern_text=$(globs "$g")
  read -r -a patterns <<< "$pattern_text"
  group_files=()
  for p in "${patterns[@]}"; do
    matches=()
    for f in runtime/$p; do
      if [[ -f "$f" ]]; then matches+=("$f"); fi
    done
    if ((${#matches[@]} == 0)); then
      if ((require_candidate == 0)) && candidate_rule "$p"; then
        printf 'OPTIONAL_CANDIDATE_RULE_ABSENT %s %s\n' "$g" "$p" >&2
      else
        fail "stale glob in $g: $p matches no source files"
      fi
    else
      group_files+=("${matches[@]}")
    fi
  done
  ((${#group_files[@]})) || fail "empty source group: $g"
  if ((check)); then
    "$here/run-regex.sh" --names --listed="$tmp/listed" --exclude="$tmp/excluded" "${group_files[@]}" > "$tmp/group"
    while IFS= read -r name; do printf '%s\t%s\n' "$g" "$name"; done < "$tmp/group"
    cat "$tmp/group" >> "$tmp/covered"
  else
    files+=("${group_files[@]}")
  fi
done
if ((check == 0)); then
  "$here/run-regex.sh" --native-only ${run_args[@]+"${run_args[@]}"} --exclude="$tmp/excluded" "${files[@]}"
  exit
fi

sort "$tmp/covered" > "$tmp/sorted"
uniq -d "$tmp/sorted" > "$tmp/overlap"
sort -u "$tmp/covered" > "$tmp/union"
comm -23 "$tmp/all" "$tmp/union" > "$tmp/ungrouped"
comm -23 "$tmp/ungrouped" "$tmp/excluded" > "$tmp/missing"
comm -12 "$tmp/ungrouped" "$tmp/excluded" > "$tmp/intentional"
while IFS= read -r name; do printf 'EXCLUDED\t%s\n' "$name"; done < "$tmp/intentional"
if [[ -s "$tmp/missing" || -s "$tmp/overlap" || ! -s "$tmp/all" ]]; then
  printf 'runtime-group.sh: discovery mismatch; uncovered and overlapping tests:\n' >&2
  cat "$tmp/missing" "$tmp/overlap" >&2
  exit 1
fi
printf 'INVENTORY total=%s grouped=%s excluded=%s\n' "$(awk 'END {print NR}' "$tmp/all")" "$(awk 'END {print NR}' "$tmp/union")" "$(awk 'END {print NR}' "$tmp/intentional")"
