# Desktop harness integration — tools slice (debugger, eval kernels, editing)

Date: 2026-11-11
Worktree: `wt/desktop-harness-evo-tools`, branch `feat/harness-evo-desktop-tools` (base `feb7397`)
Core under integration: `wt/core-harness-evolution-impl-20261110` @ `9959752`
(`e259011` host revision/diff API, `ed3a655` created-file oldRev fix, `11edc60`/`9959752` run-exit and pause fixes; verified on `9959752`)

## 1. Inventory: what existed, what the new Core API adds

| Desktop surface (before) | Backing Core API (v0.1.4-era) | New Core API now used |
| --- | --- | --- |
| `ProgramDebugPanel`: adapter ids only, sessions, grant, start/attach, continue/pause/step, breakpoint set (no verification), threads/stack/variables, evaluate | `DebugStart/Attach/Command/Takeover/SetBreakpoints/View/Evaluate`, `DebugGrant` | `DebugAdapters()` with `Available/Version/Reason/Preset`, `DebugControlAndWait` + `DebugStopInfo` (reason/frames/exception), `DebugSetExceptionBreakpoints`, adapter-verified `breakpoints[].verified/line/message`, `ErrStaleReference` (via message), `ErrEvaluateNotGranted`, `DebugDisconnect` cleanup method |
| No lost-state display, no async/timeout stop state, no exception filters, no evaluate-refusal state | — | `Snapshot.State="lost"/"cleanup_failed"`, `StopInfo.Reason="pending"/"timeout"/"lost"` |
| Notebook kernels only (`ExecutionKernels`, reset/close per language), no kernel console, no inspect, no enforcement display | `EvalRuntimes/EvalSessions/CreateEvalSession/ExecuteEval/EvalInterrupt/EvalReset/EvalClose` | `EvalRestart` (vs `EvalReset`), `EvalInspect` (names/types, no value rendering), `Session.Enforcement` (hard/runtime/supervised/none + limit + poll), `Result.Limit`/`Result.Enforcement`/`StateStatus="lost"`, `Engine.Processes` census |
| `ResourceInspector`: kernel health/limits/last usage only | `EvalHealth`, manifest `Limits` | `ProcessInfo` rows: owner, PID, state, CPU/RSS/peak, per-resource enforcement, polls, notes |
| Files panel is a pure directory tree; no revisions, no leases, no edit events | — | `WriteLeases/Acquire/Renew/Release`, live `edit.committed` / `edit.conflict`, `Engine.FileRevision`, `Engine.EditDiff` |
| Inspector workspace mounted only debugger + hub panels | — | adds `KernelPanel`, `EditingPanel` |

Gap found and reported (`agent://Main`): Core had no host revision read or diff for a committed
change. Core added `Engine.FileRevision` (`e259011`) and `Engine.EditDiff` (`e259011`), and fixed a
created file's `edit.committed` `oldRev` being undiffable (`ed3a655`). `internal/editing.Error` is
unexported, so an evicted revision surfaces as Core's message (`unknown_rev ...`), never as a
silently empty diff. The stale-reference sentinel is likewise package-private
(`debugger.ErrStaleReference`); the adapter matches Core's documented message
`"debug reference is from an earlier stop"` and otherwise falls back to a plain error.

## 2. What changed

### Backend (`internal/backend`, Wails exposers)

- `dap_debugger.go`: adapter projection with availability/version/reason/preset; `ProgramDebugStop`
  (control-and-wait result), `ProgramDebugStopResult` (cleanup method), typed breakpoint
  verification (`ProgramDebugBreakpointResult` with per-line `verified/line/message/source`),
  `ProgramDebugExceptionResult`, `ProgramDebugEvaluation` (`NotGranted`, `Stale`),
  `ProgramDebugInspection.Stale`. `stop` through control-and-wait routes to `DebugDisconnect`.
- `eval_kernels.go`: `EvalKernel` (state/alive/generation/active request/budget/enforcement/
  interrupt capability/lease), `EvalKernels`, `CreateEvalKernel`, `ExecuteEvalKernel` (inputs =
  session artifacts; the Wails call runs under the app lifetime, so Core's wall budget bounds the cell),
  `InspectEvalKernel`, `RestartEvalKernel`, `ResetEvalKernel`, `InterruptEvalKernel(request,
  generation)`, `CloseEvalKernel`, `ProcessCensus`.
- `editing.go`: `WriteLeases`/`Acquire`/`Release`, `FileRevision`, `EditDiff`, `EditSnapshot`,
  `EditEvent` + `EditEventOf` projection, `WatchEditEvents` subscriber over the Engine event bus.
- Exposers: `app_dap_debugger.go` (rewritten), `app_eval_kernels.go`, `app_editing.go`;
  `app_runtime_events.go` gained `controlContext` (35 s, above Core's 30 s wait cap) and
  `secondsToDuration` (0/negative = Core default, clamped to 30 s).

New Wails methods: `ControlAndWaitProgramDebug`, `StopProgramDebug`,
`SetProgramExceptionBreakpoints`, `SetProgramBreakpoints` (now returns verification),
`InspectProgramDebug` (stale flag), `EvaluateProgramDebug` (structured refusal), `EvalKernels`,
`CreateEvalKernel`, `ExecuteEvalKernel`, `InspectEvalKernel`, `RestartEvalKernel`,
`ResetEvalKernel`, `InterruptEvalKernel`, `CloseEvalKernel`, `ProcessCensus`, `WriteLeases`,
`AcquireWriteLease`, `ReleaseWriteLease`, `GetFileRevision`, `GetEditDiff`, `GetEditSnapshot`.

### Frontend

- `program-debug-types.ts`, new `eval-kernel-types.ts`, new `editing-types.ts` (incl.
  `editEventOf` projector), `bridge.ts` + `AppAPI` (typed), `visual/app-stub.ts` fixture.
- `ProgramDebugPanel`: adapter rows with availability/version/reason (unavailable adapters are
  disabled with the reason), lost session display with its error, wait seconds + async toggle,
  StopInfo panel (reason, top frames, exception), cleanup method, adapter-verified breakpoints,
  exception filter toggles, stale-reference notice + stack refresh, not-granted notice.
- New `KernelPanel`: language picker (python / javascript), create, execute with stdout/stderr/
  error/limit/enforcement/usage, lost-state notice, inspect names and types, interrupt the active
  request (also the cell the panel itself runs; a runtime without cooperative interrupt is offered as
  "stop, the kernel state is lost" with Core's note), restart ("keeps workspace files") vs reset
  ("wipes workspace"), close.
- New `EditingPanel`: live `edit.committed`/`edit.conflict` list (path, old→new revision, actor,
  tool; conflict code/hint/holder/current revision), diff of the selected commit, on-demand file
  revision, lease list with holder/expiry and release.
- `ResourceInspector`: Core's supervised process census (owner, PID, state, per-resource
  enforcement, poll interval, RSS).
- `RuntimeInspectorWorkspace` mounts both new panels; copy added to both locales (`zh-CN` default
  and `en`), no copy in components.

## 3. Verification (commands and results)

Core is never committed as a `replace`; every command runs through the pin restorer.

```sh
LCX_CORE_SOURCE=../core-harness-evolution-impl-20261110 \
  scripts/with-local-core.sh bash -c 'go build ./... && go vet ./internal/backend && go test -count=1 -timeout 600s -json ./internal/backend'
# exit 0, 164 passing test actions
```

Real Core paths (macOS, real `lldb-dap` via `LC_TEST_LLDB=$(xcrun --find lldb-dap)`):

| Test | Proves |
| --- | --- |
| `TestProgramDebuggerRealLLDB` | discovery reports lldb available + version; breakpoint verified at line 4; configure-and-wait stops with `reason=breakpoint` and frames; x=41 from scopes/variables; read-grant evaluation; step mints a new stop so the old scope reference is stale; stop cleanup `disconnect` |
| `TestProgramDebuggerEvaluateWithoutGrant` | side-effecting evaluation on a session without the grant returns `notGranted`; session still reads `y=7` afterwards |
| `TestProgramDebuggerHostWithoutAdapters` | unconfigured host exposes no adapter and no grant |
| `TestEvalPythonKernelLifecycle` | state across cells (`x=42`), inspect `x:int`, restart keeps `keep.txt` and raises the generation, reset wipes the workspace, census lists the worker (`memory:supervised`, poll 200 ms), close |
| `TestEvalInterruptStopsOnlyTheTargetExecution` | interrupt names `ActiveRequestID`; outcome `interrupted`; cell `cancelled` |
| `TestEvalLostWorkerIsReported` | `os._exit(3)` yields `status=crashed state=lost`; next cell recovers in a new generation |
| `TestEvalJavaScriptKernelPersistsAcrossCalls` | `var counter=7` survives; `console.log(counter+1)` = 8; inspect reports `counter` |
| `TestEvalKernelsRequireHostOptIn` | `LCX_EVAL_ENABLED` unset creates no kernel |
| `TestEditingLeasesAndLiveEvents` | lease by another holder → `edit.conflict` with holder/hint/code; after release → `edit.committed` with actor/tool/oldRev/newRev; `FileRevision` equals newRev; `EditDiff` shows `+alpha` |

Frontend:

```sh
cd frontend && npm ci && npm run build   # exit 0 (tsc + vite)
npx vitest run                            # 82 files, 454 tests passed
```

Raw evidence:

- `bench/evidence/agent-harness-implementation-20261110/raw/desktop/tools-backend-test.json`
- `bench/evidence/agent-harness-implementation-20261110/raw/desktop/tools-backend-test.err`
- `bench/evidence/agent-harness-implementation-20261110/raw/desktop/tools-core-paths.log`
- `bench/evidence/agent-harness-implementation-20261110/raw/desktop/tools-frontend-build.txt`
- `bench/evidence/agent-harness-implementation-20261110/raw/desktop/tools-vitest.txt`

## 4. Status

| Capability | Level | Evidence / limitation |
| --- | --- | --- |
| Program debugger: adapters, breakpoints, wait stops, inspection, evaluate, stop cleanup | **Desktop Integrated** | `TestProgramDebuggerRealLLDB` against real `lldb-dap` through the Desktop adapter |
| Debugger lost state, exception filters | Integrated (partial evidence) | lost state rendered from snapshot state; filters exercised with the adapter's own list and an unsupported refusal |
| Python kernel: run/inspect/restart/reset/interrupt/close/lost | **Desktop Integrated** | `TestEvalPythonKernelLifecycle`, `TestEvalInterrupt...`, `TestEvalLostWorkerIsReported` |
| JavaScript kernel | Desktop Integrated | `TestEvalJavaScriptKernelPersistsAcrossCalls`; Core's JS worker declares interrupt unsupported, so its interrupt terminates the worker group and loses the kernel state; the panel labels it that way (`TestEvalKernelsReportHowAnInterruptStops`) |
| Enforcement display (hard/runtime/supervised/none, limit, poll) | Desktop Integrated | kernel `Enforcement` + census rows in tests; a result's `Limit`/`Enforcement` is only populated when a bound fires, and no test forces a memory/OOM kill (would need a >2 GiB allocation) |
| Process census | Desktop Integrated (macOS/Linux in-process) | `ProcessCensus` test; on a Linux UID-broker host the registry is empty by design and the panel says so |
| Editing: leases, live events, revision, diff | **Desktop Integrated** | `TestEditingLeasesAndLiveEvents`; edit events are live-only (Core does not persist them), so the panel shows what this run observed |
| Edit diff of a revision evicted from Core's bounded history | Partial | Core refuses with `unknown_rev`; the panel shows Core's message, not a fabricated diff |
| Wails GUI smoke run | Not run | headless environment; backend drives the real Engine, the UI is covered by vitest with a stubbed bridge |

## 5. Limitations and follow-ups

- The stale-reference sentinel and `internal/editing.Error` are not exported by Core. The adapter
  matches their documented message; an exported sentinel (`ErrStaleDebugReference`, `ErrUnknownRev`)
  would remove the string dependency.
- Interrupt is cooperative only for Python; a JavaScript interrupt terminates the worker group and the
  kernel state is lost (L4), which the panel says before the user presses it.
- `dbx`/no paid model calls: no provider request is made by any test (scripted local server only).
- Linux kernel tests need the UID broker (`LCX_EVAL_BROKER_SOCKET`/`GRANT`); the census is then empty
  by design.