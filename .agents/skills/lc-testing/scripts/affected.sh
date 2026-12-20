#!/usr/bin/env bash
# Usage: affected.sh [BASE [TARGET]] from the Core Git worktree root (or a subdirectory).
# TARGET selects a committed range. For an authoritative graph, use its clean checkout.
# Exit 0: plan emitted (not a test result); 1: GRAPH_INCOMPLETE; 2: invalid invocation.
set -euo pipefail
export GIT_OPTIONAL_LOCKS=0 GOWORK=off GOFLAGS=
here=$(cd "$(dirname "$0")" && pwd -P)
root=$(git rev-parse --show-toplevel 2>/dev/null) || { echo 'affected.sh: not inside a Git worktree' >&2; exit 2; }
cd "$root"
root=$(pwd -P)
(($# <= 2)) && [[ -f go.mod ]] || { echo 'usage: affected.sh [BASE [TARGET]] in a Go module worktree' >&2; exit 2; }
command -v jq >/dev/null || { echo 'affected.sh: jq is required to read Go package metadata' >&2; exit 2; }
head=$(git rev-parse HEAD)
base=${1:-$(git merge-base HEAD main 2>/dev/null || true)}
rev() { git rev-parse --verify -q --end-of-options "$1^{commit}"; }
base=$(rev "$base") || { echo 'affected.sh: cannot resolve BASE; pass a valid commit' >&2; exit 2; }
target=$head
if (($# == 2)); then target=$(rev "$2") || { echo 'affected.sh: unknown TARGET' >&2; exit 2; }; fi
before=$(git merge-base "$base" "$target")
tmp=$(mktemp -d "${TMPDIR:-/tmp}/lc-affected.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

# Disable rename collapsing: both paths matter. Keep NUL framing until display.
git diff --no-renames --name-only -z "$before" "$target" > "$tmp/paths"
dirty=$(git status --porcelain)
if (($# == 1 || $# == 0)); then
  git diff --cached --no-renames --name-only -z HEAD >> "$tmp/paths"
  git diff --no-renames --name-only -z >> "$tmp/paths"
  git ls-files --others --exclude-standard -z >> "$tmp/paths"
  printf 'BASE %s  HEAD %s  dirty=%s\n' "$before" "$head" "$(if [[ -n "$dirty" ]]; then echo yes; else echo no; fi)"
else
  printf 'BASE %s  TARGET %s  (committed range)\n' "$before" "$target"
fi

printf '== CHANGED\n'
seen=(); paths=(); dirs=(); non_go=0; unknown=0; ci=0; wide=0; docs=1; incomplete=0
: > "$tmp/go-content"
: > "$tmp/runtime"
while IFS= read -r -d '' f; do
  for old in ${seen[@]+"${seen[@]}"}; do [[ "$f" != "$old" ]] || continue 2; done
  seen+=("$f")
  # Render ordinary paths literally; escape control characters only for the report.
  if [[ "$f" =~ [[:cntrl:]] ]]; then printf '%q\n' "$f"; else printf '%s\n' "$f"; fi
  paths+=("$f")
  if [[ "$f" == *.go ]]; then
    # Keep all available sides, including a staged edit subsequently changed in the worktree.
    for tree in "$before" "$target"; do git show "$tree:$f" >> "$tmp/go-content" 2>/dev/null || :; printf '\n' >> "$tmp/go-content"; done
    if (($# < 2)); then
      git show ":$f" >> "$tmp/go-content" 2>/dev/null || :; printf '\n' >> "$tmp/go-content"
      if [[ -f "$f" && ! -L "$f" ]]; then cat -- "$f" >> "$tmp/go-content"; printf '\n' >> "$tmp/go-content"; fi
    fi
    if [[ "$f" == runtime/*.go && "${f#runtime/}" != */* ]]; then
      printf '%s\0' "$f" >> "$tmp/runtime"
      for tree in "$before" "$target"; do git show "$tree:$f" 2>/dev/null || :; printf '\n'; done > "$tmp/runtime-side"
      if (($# < 2)); then
        git show ":$f" >> "$tmp/runtime-side" 2>/dev/null || :; printf '\n' >> "$tmp/runtime-side"
        if [[ -f "$f" && ! -L "$f" ]]; then cat -- "$f" >> "$tmp/runtime-side"; fi
      fi
      if grep -Eq '^[[:space:]]*func[[:space:]]+TestMain[[:space:]]*\(' "$tmp/runtime-side"; then
        : > "$tmp/shared"
      fi
    fi
  fi
done < "$tmp/paths"
if ((${#paths[@]} == 0)); then echo '(none)'; fi

# A single graph includes test variants so broken test-only imports also surface.
# Do not borrow a graph from a different or dirty checkout in committed range mode.
: > "$tmp/graph.json"
if (($# == 2)) && [[ "$target" != "$head" || -n "$dirty" ]]; then
  echo 'affected.sh: use the clean TARGET checkout for package metadata' >&2
  incomplete=1
elif ! go list -mod=readonly -e -test -json ./... > "$tmp/graph.json"; then
  incomplete=1
fi
if ! jq -es 'length > 0 and all(.[]; (.Incomplete != true) and (.Error == null) and ((.DepsErrors // []) | length == 0))' "$tmp/graph.json" >/dev/null; then
  incomplete=1
fi
if ! jq -s --arg root "$root" 'map(select((.Dir // "" | . == $root or startswith($root + "/")) and ((.ForTest // "") == "") and (.ImportPath | endswith(".test") | not)))' "$tmp/graph.json" > "$tmp/local.json"; then
  printf '[]\n' > "$tmp/local.json"
  incomplete=1
fi
module=$(go list -mod=readonly -m 2>/dev/null) || { module=''; incomplete=1; }

# Active Go embeds (including external/internal tests), by path. Ignored Go files
# with embed directives are handled conservatively in the ancestor check below.
jq -jr --arg root "$root" '.[] | (.Dir | ltrimstr($root) | ltrimstr("/")) as $d |
  (.EmbedFiles // [], .TestEmbedFiles // [], .XTestEmbedFiles // [])[] | (if $d == "" then "" else $d + "/" end) + . + "\u0000"' "$tmp/local.json" > "$tmp/embeds"
jq -jr '.[] | .Dir as $d | (.IgnoredGoFiles // [])[] | $d + "/" + . + "\u0000"' "$tmp/local.json" > "$tmp/ignored"
jq -jr '.[] | select([.EmbedPatterns, .TestEmbedPatterns, .XTestEmbedPatterns] | any(. != null and length > 0)) | .Dir + "\u0000"' "$tmp/local.json" > "$tmp/embed-owners"
: > "$tmp/inactive-embeds"
while IFS= read -r -d '' source; do
  if grep -Eq '^//go:embed[[:space:]]' "$source"; then
    printf '%s\0' "${source%/*}" >> "$tmp/inactive-embeds"
  fi
done < "$tmp/ignored"

# Match non-Go inputs against metadata before applying the docs allowlist.
context=0; cognitive=0; tools=0; provider=0; migration=0; test=0; runtime=0
for f in ${paths[@]+"${paths[@]}"}; do
  case "$f" in */*) d=${f%/*} ;; *) d=. ;; esac
  case "$f" in
    go.mod|go.sum|go.work|go.work.sum|config/*|protocol/*|docs/lumencortex.schema.json) wide=1; docs=0 ;;
  esac
  case "$f" in provider/*|protocol/*) provider=1;; esac
  case "$f" in internal/migrate/*) migration=1;; esac
  case "$f" in *_test.go|testdata/*|*/testdata/*) test=1;; esac
  case "$f" in runtime/*.go) runtime=1;; esac
  case "$f" in internal/window/*|internal/taskstate/*|internal/session/projection*.go|internal/agent/send*.go|internal/agent/envelope*.go|internal/agent/transcript*.go|internal/agent/receipt_notes*.go|internal/agent/window_loop*.go|runtime/projection*.go|runtime/transcript*.go) context=1;; esac
  case "$f" in runtime/cognit*.go|runtime/governor*.go|runtime/experience*.go|runtime/knowledge*.go|internal/cognition/*|internal/knowledge/*|internal/session/run_posture*.go) cognitive=1;; esac
  case "$f" in internal/toolset/*|internal/agent/stepspecs*.go|internal/agent/argschema*.go|runtime/capabilities*.go) tools=1;; esac
  case "$f" in .github/*|scripts/*|.agents/skills/*/scripts/*|.agents/skills/*/tests/*) ci=1; docs=0;; esac

  embedded=0
  while IFS= read -r -d '' input; do
    if [[ "$f" == "$input" ]]; then embedded=1; break; fi
  done < "$tmp/embeds"
  if ((embedded == 0)); then
    while IFS= read -r -d '' owner; do
      if [[ "$root/$f" == "$owner/"* ]]; then embedded=1; break; fi
    done < "$tmp/inactive-embeds"
  fi
  # A removed path no longer appears in EmbedFiles, even if its old bytes
  # were part of a still-nonempty glob. Treat removals under embed owners as inputs.
  if ((embedded == 0)) && [[ ! -e "$f" && ! -L "$f" ]]; then
    while IFS= read -r -d '' owner; do
      if [[ "$root/$f" == "$owner/"* ]]; then embedded=1; break; fi
    done < "$tmp/embed-owners"
  fi
  # ./... skips testdata trees, even if a fixture is a complete Go program.
  # Start the owner search above the outermost testdata, for all fixture types.
  case "$f" in
    testdata/*) d=. ;;
    */testdata/*) d=${f%%/testdata/*} ;;
    .agents/skills/*/scripts/*.go|.agents/skills/*/tests/*.go) ;; # standalone helper/fixture, not a Core package
    *.go) dirs+=("$d"); docs=0; continue ;;
  esac
  case "$f" in *.sh|*.bash|*.py|*.js|*.mjs|*.cjs|*.ts|*.rb|*.pl) non_go=1; docs=0;; esac
  case "$f" in
    testdata/*|*/testdata/*|*.c|*.h|*.cc|*.s|*.S|*.syso|*.sql) input_kind=1 ;;
    *) input_kind=$embedded ;;
  esac
  if ((input_kind)); then
    docs=0
    probe=$d
    while :; do
      for source in "$probe"/*.go; do
        if [[ -f "$source" ]]; then dirs+=("$probe"); break 2; fi
      done
      [[ "$probe" != . ]] || { unknown=1; break; }
      case "$probe" in */*) probe=${probe%/*};; *) probe=.;; esac
    done
  else
    case "$f" in
      *.md|*.rst|LICENSE|NOTICE) ;;
      go.mod|go.sum|go.work|go.work.sum|.github/*|scripts/*|.agents/skills/*/scripts/*|.agents/skills/*/tests/*|*.sh|*.bash|*.py|*.js|*.mjs|*.cjs|*.ts|*.rb|*.pl) ;;
      *) unknown=1; docs=0;;
    esac
  fi
done

printf '== PACKAGES\n'
: > "$tmp/packages"
for dir in ${dirs[@]+"${dirs[@]}"}; do
  absolute=$root; [[ "$dir" == . ]] || absolute=$root/$dir
  name=$(jq -r --arg d "$absolute" '.[] | select(.Dir == $d and .Error == null) | .ImportPath' "$tmp/local.json" | sort -u)
  if [[ -z "$name" ]]; then
    name=${module:-'(unknown module)'}; [[ "$dir" == . ]] || name=$name/$dir
    printf '  %q (deleted or not buildable)\n' "$name"
    incomplete=1
  else
    printf '%s\n' "$name" >> "$tmp/packages"
  fi
done
if [[ -s "$tmp/packages" ]]; then sort -u "$tmp/packages"; elif ((${#dirs[@]} == 0)); then echo '(no package resolved; see flags)'; fi
printf '== IMPORTERS (direct in-module production and test imports)\n'
if ((incomplete)); then printf '(not authoritative: incomplete dependency graph)\n'; fi
jq -r --rawfile pkg "$tmp/packages" '($pkg | split("\n") | map(select(length > 0))) as $names |
  .[] | .ImportPath as $p | select(($names | index($p)) == null) |
  select(any(((.Imports // []) + (.TestImports // []) + (.XTestImports // []))[]; . as $i | $names | index($i) != null)) | $p' "$tmp/local.json" | sort -u > "$tmp/importers"
if [[ -s "$tmp/importers" ]]; then cat "$tmp/importers"; else echo '(none resolved)'; fi

printf '== FLAGS\n'
if ((incomplete)); then echo 'GRAPH_INCOMPLETE: repair/verify dependency graph, inspect changed areas and callers manually; broaden build/test scope if impact cannot be bounded'; fi
if ((docs && ! incomplete && ${#paths[@]} > 0)); then echo 'DOCS_ONLY: check links/format and confirm no direct fixture reads (L0)'; fi
if ((${#paths[@]} == 0)); then echo 'NO_CHANGES'; fi
if ((unknown)); then echo 'UNKNOWN_FILES: classify inputs manually; no docs-only shortcut'; fi
if ((non_go)); then echo 'NON_GO_CODE: use the affected language/harness checks; check Go consumers too'; fi
if ((ci)); then echo 'CI_SCRIPTS: run applicable syntax and tool/script regressions'; fi
if ((wide)); then echo 'WIDE: shared build/contract input changed; full module regression on the final tree'; fi
if ((runtime)); then echo 'RUNTIME: select groups by impact; honor RUNTIME_FALLBACK below'; fi
if ((migration)); then echo 'MIGRATION: schema/migration -> L3 (reliability.md §1)'; fi
if ((provider)); then echo 'PROVIDER_WIRE -> prompt-tools-cache.md'; fi
if ((context)); then echo 'CONTEXT_CACHE -> context-cognitive.md, prompt-tools-cache.md'; fi
if ((cognitive)); then echo 'COGNITIVE -> context-cognitive.md (L3)'; fi
if ((tools)); then echo 'TOOLS_TRUST -> prompt-tools-cache.md; test schema, permissions and ordering'; fi
if ((test)); then echo 'TEST_CHANGE: inspect changed assertions and fixtures'; fi
flag() { if grep -Eq "$2" "$tmp/go-content"; then printf '%s\n' "$1"; fi; }
flag 'CONCURRENCY: inspect -race scope (L3)' '(^|[^[:alnum:]_])go[[:space:]]|sync[./"]|atomic[./"]|<-|make\(chan'
flag 'PERSISTENCE: transaction/close-reopen tests (L3)' 'database/sql|[.]ExecContext\(|[.]QueryContext\(|BeginTx\(|(^|[^[:alnum:]_])COMMIT([^[:alnum:]_]|$)'
flag 'PROCESS: exit/timeout/orphan cleanup tests (L3)' 'os/exec|exec[.]Command|syscall[.](Kill|Setpgid|SIGKILL)|Setpgid|Process[.]Kill'
flag 'PLATFORM: build constraints -> native or compile-only (reliability.md §6)' '^//(go:build|[[:space:]]*\+build)[[:space:]]'
flag 'PERMISSIONS: verify authorization/trust boundaries (L3)' '[Pp]ermission|[Aa]uthoriz|[Rr]evok|[Ff]ence|[Tt]rusted|[Cc]onfinement|[Ss]andbox'
flag 'PROVIDER_WIRE: verify provider/wire contracts if changed' '([Pp]rovider(Request|Response|Client)|[Tt]oolSpecsDigest|[Ff]akeProvider|/provider/|[Pp]romptCache)'

printf '== RUNTIME GROUPS\n'
if [[ -s "$tmp/runtime" ]]; then
  if [[ -e "$tmp/shared" ]]; then echo 'SHARED_TEST_HELPER: TestMain changed; RUNTIME_FALLBACK: run the package (probe first)'; fi
  files=()
  while IFS= read -r -d '' f; do files+=("$f"); done < "$tmp/runtime"
  "$here/runtime-group.sh" --suggest "${files[@]}"
else
  echo '(none from changed runtime paths)'
fi
if ((incomplete)); then exit 1; fi
