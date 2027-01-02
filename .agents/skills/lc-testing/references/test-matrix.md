# Diff-to-Test matrix

Load for L2+, an exported API, `config`/`protocol`, or CI/scripts. The named examples were checked on `b21049c` and `7c032ae`; *(candidate)* marks examples that require the later feature. Use the base and exact target checkout supplied by the current task, not those historical SHAs. Confirm anchors on that checkout and record substitutions.

## 1. Compute the change set

```bash
.agents/skills/lc-testing/scripts/affected.sh            # BASE = merge-base with main
.agents/skills/lc-testing/scripts/affected.sh "$BASE_SHA" "$TARGET_SHA" # in clean TARGET checkout
```

Run from the Core module root (or invoke reviewed helpers by absolute path from an unmerged target root). The script uses NUL-delimited Git paths and current Go metadata, lists both sides of moves, and scans old/new Go content for risk hints. `GRAPH_INCOMPLETE` (exit 1) is a partial plan, not a test result: repair the graph, inspect callers manually and widen if needed. `UNKNOWN_FILES`/`NON_GO_CODE`/`CI_SCRIPTS` are not `DOCS_ONLY`. `DOCS_ONLY` requires an explicit document type, no detected build/embed/test input, and a complete graph; still confirm no direct fixture reads. Importers are direct only; trace API callers beyond one hop when needed.

Why importers are not run wholesale: `runtime` imports almost every package (its test closure covers 47 of 50 packages, Fable review 2026-11-26), so "all importers" degenerates into "the `runtime` package" (~12 min). Run the non-`runtime` importers in full, and `runtime` as the matching test group from §3 unless the row says the whole package.

## 2. Path → tags → minimum tests

"L2 packages" run in full. "Anchors" are tests that must appear in the plan and in the results (they usually run inside the package runs). A path that matches no row takes the row of its nearest parent area; never drop a path from the plan. A diff spanning several rows takes their union.

| Changed path | Tags | L2 packages (minimum) | Anchors / L3 |
|---|---|---|---|
| `runtime/prompt*.go`, `runtime/agents*.go`, `runtime/{instructions,skills}.go`, `internal/instructions/**`, `internal/skills/**`, system prompt in `internal/agent/loop.go` | PROMPT, CONTRACT, TRUST | changed pkg, `internal/agent`; `runtime` group *Prompt* | `TestEffectivePromptMatchesARealRun`, `TestToolCatalogsMatchAFullPolicyRun`, `TestSystemPromptFollowsTheRunPurpose`, `TestAgentInstructionsAppendedAfterDefaultPrompt`; skills registry tests and race. Load `prompt-tools-cache.md` |
| `runtime/capabilities.go`, `internal/toolset/**`, `internal/agent/stepspecs.go`, `internal/agent/argschema.go` | TOOLS, TRUST, CONCURRENCY | `internal/toolset`, `internal/agent`; `runtime` groups *Prompt* + *MCP* (+ *Worktree* for file tools) | `internal/agent/schema_test.go` `TestRequestToolSchemasAreValidJSONSchema`; `internal/agent/envelope_test.go` `TestToolSpecsDigestFollowsWhatTheModelSees`; `internal/agent/stepspecs_test.go`; `runtime/mcp_lifecycle_test.go` `TestToolSchemaCost`; race `internal/toolset` (`create_race_test.go`) |
| `provider/**`, `protocol/echo*.go`, `protocol/usage.go` *(candidate)*, cache/effort settings in `config/**` (also the `config` row) | WIRE, REASONING | changed provider pkg, `provider/...`, `protocol`, `internal/agent`; `runtime` group *Provider* | `provider/anthropic/wire_test.go` (`budgetGolden`), `provider/anthropic/engine_test.go` (`fakeAnthropic` SSE server), `provider/openai/*_test.go`, `internal/agent/envelope_test.go`, `runtime/request_envelope_test.go` `TestRealEngineEnvelopesMatchTheRequestsSent`. Load `prompt-tools-cache.md` |
| `internal/window/**`, `internal/taskstate/**`, `internal/session/projection*.go`, `internal/agent/{send,envelope,transcript,context_epoch,window_loop}*.go`, `runtime/{projection,transcript}*.go` | CONTEXT_CACHE, REASONING, PERSISTENCE | changed pkg, `internal/session`, `internal/agent`; `runtime` group *Context* | `TestBuildProperties`, `TestE5Regression`, `internal/agent/context_space_stage{2,3}_test.go`, `runtime/context_space_{stage1,t3,t4}_test.go`. Load `context-cognitive.md` |
| `runtime/{cognition,cognitive,governor,experience,knowledge}*.go`, `internal/cognition/**`, `internal/knowledge/**`, `internal/session/run_posture*.go` | COGNITIVE, LIFECYCLE, PERSISTENCE, CONCURRENCY | changed pkg, `internal/session`, `internal/migrate`; `runtime` group *Cognitive* | `docs/cognitive-core/COGNITIVE_CORE_TEST_PLAN.md`; `internal/migrate/cognition_test.go`. Load `context-cognitive.md` (L3) |
| `internal/migrate/**` (incl. `sql/`), store code in `internal/session/**` | PERSISTENCE, REASONING, CONCURRENCY | `internal/migrate`, `internal/session`, `cmd/lcx`; `runtime` group *Persistence* | `internal/migrate` in full, normal and `-race`; `internal/session/downgrade_test.go`; `internal/migrate/migrate_test.go` `TestNoReasoningAtRest`. Load `reliability.md` §1 (L3) |
| `runtime/agent.go`, `runtime/lifecycle*.go`, `runtime/delivery*.go`, `runtime/checkpoint*.go`, `internal/agent/{loop,execution,callback}*.go` | LIFECYCLE, CONCURRENCY, PERSISTENCE | `internal/agent`; `runtime` group *Lifecycle* (whole `runtime` when the run state machine itself changes) | `runtime/lifecycle_test.go` `TestCancelDuringShellSleepEndsInterruptedCancelled`; `runtime/checkpoint_resume_test.go` `TestInterruptedRunResumesFromPersistedSafeBoundaryWithoutToolReplay`; `runtime/request_crash_unix_test.go` `TestKilledAroundARequestIsUnknownAndNotResent`. Load `reliability.md` (L3) |
| `internal/shell/**`, `internal/procrt/**`, `internal/jobs/**`, `internal/runlock/**`, `internal/schedule/**`, `internal/cgroupv2/**` | PROCESS, CONCURRENCY, PLATFORM | changed pkg, `internal/toolset`, `internal/mcp`, `evalruntime` when imported; `runtime` group *Process* | `internal/shell/process_crash_unix_test.go`, `internal/jobs/restart_unix_test.go`, `internal/runlock/runlock_kill_unix_test.go`; `-race` on the changed pkg; `*_linux_test.go` → `NOT_RUN(platform)` + cross-compile. Load `reliability.md` (L3) |
| `internal/editing/**` | TRUST, CONCURRENCY, PLATFORM | `internal/editing`, `internal/editing/goedit`, `internal/toolset`; `runtime` group *Worktree* | race: `internal/editing/{concurrency,create_race,xreview_editing_concurrency}_test.go`; fault matrix `internal/editing/r7_create_fault_matrix_test.go` |
| `internal/repository/**`, `runtime/worktree*.go` | TRUST, LIFECYCLE | `internal/repository`, `internal/toolset`; `runtime` group *Worktree* | `runtime/worktree_safety_test.go`; `runtime/deletion_crash_unix_test.go`. Load `reliability.md` §4 |
| `internal/mcp/**`, `runtime/mcp*.go` | LIFECYCLE, CONCURRENCY | `internal/mcp`, `internal/toolset`; `runtime` group *MCP* | `runtime/mcp_lifecycle_test.go` (the test binary is the MCP server via `LCX_TEST_MCP`, modes `crash`/`hang`); `internal/mcp/registry_test.go` `TestAgentToolNameIsBoundedAndDeterministic` |
| `internal/debugger/**`, `runtime/dap*.go` | LIFECYCLE, PLATFORM | `internal/debugger/...`, `internal/toolset`; `runtime` group *Debugger* | fake adapter `internal/debugger/dapfake`; real adapters env-gated (`LC_TEST_LLDB`, `LC_TEST_DELVE`) → `SKIP` unless the change touches them |
| `runtime/hub*.go`, `runtime/subagents*.go`, `runtime/delegation*.go`, `internal/session/hub.go` | LIFECYCLE, CONCURRENCY, TRUST | changed pkg; `runtime` group *Hub* (+ *Lifecycle* when run state changes) | child authority only narrows (`runtime/prompt_test.go` `TestEffectivePromptChildAuthority`); lease/expiry and collaboration probes `runtime/xreview_hub_*_test.go`. Load `reliability.md` §2 |
| `evalruntime/**`, `evalapi/**`, `runtime/eval*.go` | TRUST, PLATFORM, CONTRACT | `evalapi`, `evalruntime` (~2–3 min), `internal/toolset`; `runtime` group *Eval* | Linux isolation tests `NOT_RUN(platform)`; Python/Node workers env-dependent |
| `internal/evaluator/**`, `internal/verify/**`, `runtime/checks*.go`, `runtime/verification*.go` | TRUST, LIFECYCLE | changed pkg, `internal/agent`, `internal/toolset`; `runtime` files `checks_test.go`, `verification_*_test.go` via `run-regex.sh` (they sit in group *Cognitive*) | a run's own writes never satisfy or rewrite its gates (ADR-0017) |
| `config/**`, `docs/lumencortex.schema.json`, `config/presets/*.md` | CONTRACT | imported almost everywhere → full module run | `config` tests incl. `config/testdata/{valid,invalid}` |
| `protocol/**` | CONTRACT, WIRE | imported almost everywhere → full module run | `protocol` tests + provider row |
| `pluginapi/**`, exported `runtime` Engine API, event JSON, CLI output | CONTRACT | callers: `internal/ompsession`, `internal/session`, `cmd/lcx`; `runtime` group of the API | contract tests and callers; record Desktop impact (verified in the Desktop repo, not here) |
| `cmd/lcx/**`, `cmd/**` | CONTRACT | changed cmd pkg | CLI tests build nested binaries: `GOFLAGS` must be unset |
| `*_test.go`, `testdata/**`, shared test helpers (e.g. `runtime/testutil_test.go`, other `TestMain` files) | TEST | each affected package; shared `runtime` helpers → whole `runtime` (probe first) | L1 per changed test + Test changes table (SKILL.md §5) |
| `go.mod`, `go.sum` | WIDE | full module run | `go mod verify` |
| `scripts/**`, `.github/workflows/**` | CI | — | `bash -n`; `.agents/skills/lc-testing/tests/parallel.sh` for the shard runner; `scripts/release-check.sh --mode local --allow-dirty --skip-tests`; hosted CI `NOT_RUN(hosted)` unless an authorized push runs it |
| `src/**`, `tests/**`, `package*.json` (Node reference) | reference | — | `npm test`; historical reference only, not Go acceptance (`docs/operations/validation.md`) |
| `benchmarks/**`, workspace `bench/**` | harness | — | the harness's own offline tests; no Docker, trial or model request without Owner authorization |
| Core `bench/evidence/**` (committed review evidence; own `go.mod`, so outside `./...`) | evidence | — | sealed: never edit; its probe `_test.go` files are history, not part of any gate |
| Explicitly non-embedded Markdown/reST or license text | docs | — | L0 links/format; verify no fixture reads. Skill executable changes additionally run `.agents/skills/lc-testing/tests/regression.sh` with Bash |

## 3. `runtime` test groups

`runtime` had 667 top-level tests (634 s) on the historical main baseline. Start with minimal sufficient tests; ordinary delivery uses impact/risk-required L1/L2/L3, plus affected build/vet. Run whole `runtime` only when the row, shared helpers, unbounded impact or L4 requires it. `WIDE` is a specific shared-input escalation, not a default. BENCH remains separately authorized and accepted.

Groups are defined by test file. `RUNTIME_FALLBACK` means a stem does not establish coverage: trace dependencies or run `./runtime` after a probe. `capabilities.go` touches *Prompt* and *MCP* (also *Worktree* for file tools).

```bash
S=.agents/skills/lc-testing/scripts
"$S/runtime-group.sh" --list
"$S/runtime-group.sh" --check # native inventory, not execution
"$S/runtime-group.sh" --run --timeout=20m Worktree Persistence
"$S/run-regex.sh" --run runtime/projection_test.go
```

Measured on `b21049c` (serial durations sum; groups are disjoint; together they cover all tests except `TestHelper*` process entry points and the `LCX_T1_PERF` measurement):

| Group | Tests | Time | Group | Tests | Time |
|---|---|---|---|---|---|
| Prompt | 41 | 8 s | Process | 29 | 68 s |
| Provider | 29 | 4 s | Worktree | 29 | 29 s |
| Context | 17 | 13 s | MCP | 38 | 17 s |
| Cognitive | 184 | 383 s | Debugger | 33 | 7 s |
| Persistence | 48 | 14 s | Eval | 52 | 10 s |
| Lifecycle | 98 | 61 s | Hub | 60 | 22 s |

`Cognitive` is 60% of the historical package time: start with relevant files and run the whole group only if impact requires it. Add targets outside the suggested group when needed. `--check` reconciles actual `go test -list` names against all groups and prints exact exclusions. Run it in each relevant checkout; use `--require-candidate` where the candidate features are expected. Missing required globs and ungrouped names fail; explicitly optional pre-candidate globs are diagnosed. In `--run`, stdout is JSON, Go failure/timeout stays nonzero, and success requires a terminal result for every selected name and at least one selected pass. A skipped required anchor does not satisfy its gate. Platform-inapplicable files are `NOT_RUN(platform/build tags)` even when other files run.

## 4. Counting results from `go test -json`

```bash
scripts/test.sh --timeout=45m --json=go-test.jsonl 2> go-test.stderr; echo "exit=$?" > go-test.exit
# top-level tests vs subtests by outcome
jq -r 'select(.Test != null and (.Action=="pass" or .Action=="fail" or .Action=="skip"))
  | [(if (.Test|contains("/")) then "subtest" else "top" end), .Action] | @tsv' go-test.jsonl | sort | uniq -c
# package outcomes with seconds (runtime: one row per parallel batch); build failures have no test events
jq -r 'select(.Test == null and (.Action=="pass" or .Action=="fail" or .Action=="skip")) | [.Action, .Package, (.Elapsed // "")] | @tsv' go-test.jsonl | sort -k3 -nr
jq -r 'select(.Action=="build-fail") | .ImportPath' go-test.jsonl
# slowest tests
jq -r 'select(.Test != null and (.Test|contains("/")|not) and .Action=="pass") | [.Elapsed, .Package, .Test] | @tsv' go-test.jsonl | sort -nr | head -20
# skip reasons
jq -rs '[.[] | select(.Test != null)] | group_by([.Package, .Test]) | map(select(any(.[]; .Action == "skip")))
  | .[] | "\(.[0].Package) \(.[0].Test): " + ([.[] | select(.Action == "output") | .Output
  | select(test("^(=== |--- SKIP)") | not)] | join("") | gsub("\\s+"; " "))' go-test.jsonl
```

Report exit, top-level/subtest pass/fail/skip, build failures and each required anchor's result. `[no test files]` and `[no tests to run]` are not PASS. No target match, all targets skipped, or only unrelated tests passing does not verify the target. Mismatched or missing events are `UNKNOWN` until explained; a timeout is never PASS.
