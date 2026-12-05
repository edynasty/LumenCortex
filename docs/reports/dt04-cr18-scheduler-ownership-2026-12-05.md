# DT04-CR-18 Scheduler Ownership — Core Implementation Report & Desktop Wiring Handoff

- **Date:** 2026-12-05
- **Implementer / Model:** Gemini 4 Neon (High)
- **Task / Finding IDs:** `DT04-CR-18` (unblocks Core side of Round 3/4 `R3-SOL-03`, `SR-01`, `HB-D01`, `HB-D10`, `HBS08-NEON-F02`)
- **Worktree:** `wt/core-dt04-cr18-scheduler-ownership-20261205`
- **Branch:** `fix/core-dt04-cr18-scheduler-ownership-20261205`
- **Direct Baseline:** `9ccc20075de0f07d472e2d250348a4cb66df616c` (tree `e593758203bd14fa50c567178dd4fd956f8f8f9b`)
- **Status:** `SELF_VERIFIED / READY_FOR_REVIEW` (awaiting non-author incremental acceptance by GPT-6.2 Sol; **does NOT** self-grant independent PASS or clear Desktop Gate B / `COND-01` / `BLK-P2-TECH-GATE`)

---

## 1. Scope & Approved Contract

Implements the frozen `DT04-CR-18` contract on top of accepted consumer baseline `9ccc20075de0f07d472e2d250348a4cb66df616c` without reopening architecture or touching CR-19 (`612e89c8`), HP-P2, Checkpoint, Desktop production code, or the frozen Host API (`host/`, `hostapi/`):

1. **`runtime.Options.DeferScheduler bool`** (`runtime/engine.go`):
   - Default `false`: preserves existing `Open` / `OpenContext` / CLI / direct-embedding behavior — `engine.schedules.Start(ctx)` runs before `OpenContext` returns.
   - When `true`: `OpenContext` constructs and binds `engine.schedules` as usual, but does **not** invoke `engine.schedules.Start(ctx)`. Neither `applyMissed` nor the background loop runs until the caller explicitly calls `Engine.StartScheduler(ctx)` after committing workspace ownership.
2. **`(*runtime.Engine).StartScheduler(ctx context.Context) error`** (`runtime/schedules.go`):
   - Reuses the existing `internal/schedule.Scheduler` (`e.schedules`).
   - Returns `schedule.ErrClosed` if the receiver is nil, `e.schedules` is nil, or the Engine is closing/closed (`e.closing` under `e.runsMu`, plus `e.schedules.BeginClose()` from `Engine.beginShutdownLocked()`).
   - Treats `nil` context as `context.Background()`.
   - Delegates startup to `e.schedules.Start(ctx)`.
3. **Scheduler lifecycle & concurrency hardening** (`internal/schedule/scheduler.go`):
   - **Pre-start cancellation:** If `ctx.Err() != nil` before startup begins, `Start` returns `ctx.Err()` immediately without running `applyMissed`, mutating stored rows (`fire_count`, `enabled`, `last_status`, `next_run_at`), admitting jobs, or launching `s.loop`. The scheduler remains startable by a subsequent live `Start`.
   - **Mid-`applyMissed` cancellation & run lifetime separation:** Uses `runCtx, cancelRun := context.WithCancel(context.WithoutCancel(ctx))` guarded by `stopWatch := context.AfterFunc(ctx, cancelRun)` during `applyMissed(runCtx)`. Cancelling `ctx` or calling `Close()`/`BeginClose()` during `applyMissed` immediately cancels `runCtx` and aborts startup without launching `s.loop`. Once `applyMissed` succeeds and `stopWatch()` returns `true`, caller `ctx` is detached so subsequent cancellation of the caller's request context does **not** terminate either agent runs started during `applyMissed` or the background scheduling loop; only `Close()` stops them.
   - **Single-flight concurrent `Start`:** Tracks `starting` + `startDone` under `s.mu` so concurrent `Start` callers serialize on one `applyMissed` pass and launch at most one `s.loop` goroutine; repeated sequential or concurrent calls on an open scheduler are idempotent no-ops returning `nil`.
   - **`Start` / `Close` race safety:** Adds `BeginClose()` (invoked inside `Engine.beginShutdownLocked()` under leaf lock `s.mu`, preserving acyclic lock order `e.runsMu -> s.mu`) and updates `Close()` to cancel any in-flight `startCancel` and wait on `<-startDone` as well as `<-s.done` before returning, ensuring `Engine.Close()` never closes `e.jobs` or SQLite while `applyMissed` or `s.loop` is still active.
   - **Pre-start wake drain & loop entry check:** Drains any pre-start buffered `s.kick` token before launching `s.loop`, and checks `ctx.Err()` at the top of `applyMissed`'s loop and `s.loop`.

---

## 2. Changed Files

| File | Summary |
|---|---|
| `internal/schedule/scheduler.go` | Single-flight `Start(ctx)` with `ctx.Err()` / `context.AfterFunc` cancellation, `BeginClose()`, `Close()` waiting on `startDone` + `done`, and loop/applyMissed `ctx.Err()` guards. |
| `internal/schedule/schedule_test.go` | Added 5 targeted unit & `-race` regressions (`TestSchedulerStartRespectsCancelledContext`, `TestSchedulerConcurrentStartRunsApplyMissedOnceAndClosesCleanly`, `TestSchedulerStartCloseRaceWaitsForInFlightApplyMissed`, `TestSchedulerStartCloseStressRace`, `TestSchedulerStartCancelledMidApplyMissedThenLiveStart`). |
| `runtime/engine.go` | Added `Options.DeferScheduler bool`, gated `engine.schedules.Start(ctx)` on `!opts.DeferScheduler`, and called `e.schedules.BeginClose()` in `beginShutdownLocked()`. |
| `runtime/schedules.go` | Added exported `(*Engine).StartScheduler(ctx context.Context) error`. |
| `runtime/schedules_test.go` | Added 4 end-to-end Engine + real SQLite + real job queue + local scripted provider regressions (`TestDeferredSchedulerFailedCandidateAtoBHasZeroSideEffectsAndOwnerConsumes`, `TestEngineStartSchedulerIdempotentCancelledAndClosed`, `TestEngineStartSchedulerCloseRace`, `TestEngineDefaultOpenPreservesImmediateSchedulerStart`). |
| `docs/reports/dt04-cr18-scheduler-ownership-2026-12-05.md` | This report and Desktop wiring handoff. |

No existing test assertions were weakened or modified (`Test changes: none` — purely additive new regressions).

---

## 3. Invariants & Verification Summary

- **Layer:** `L3` (exported `runtime` API + concurrency/cancellation/lifecycle + real SQLite persistence & job admission).
- **Platform:** `darwin/arm64`, Go `1.26.5`, `CGO_ENABLED=1`.
- **Hermeticity:** All tests use `t.TempDir()`, explicit `RepoDir`, isolated `XDG_CONFIG_HOME` (`useGlobalConfig`), and local offline scripted providers (`answeringProvider`). Zero access to user schedules, real home directories, or paid providers.

| Invariant | Verification Tests |
|---|---|
| Failed candidate A→B (`DeferScheduler: true`) performs zero `applyMissed`, zero `fire_count`/one-shot mutations (`run_once`, `skip`, within-grace `tick`, agent), zero job admissions, zero loop ticks across Open+NewRunSupervisor+Close | `TestDeferredSchedulerFailedCandidateAtoBHasZeroSideEffectsAndOwnerConsumes` (RED via overlay mutant → GREEN normal & `-race`) |
| Committed owner B consumes overdue `run_once` shell, advances `skip` to `missed`, fires within-grace tick task, and launches overdue agent task after `StartScheduler(ctx)` | `TestDeferredSchedulerFailedCandidateAtoBHasZeroSideEffectsAndOwnerConsumes` |
| Duplicate sequential & concurrent `StartScheduler(ctx)` is idempotent (`applyMissed` once, 1 loop, 1 firing) | `TestEngineStartSchedulerIdempotentCancelledAndClosed/duplicate_start_sequential_and_concurrent`, `TestSchedulerConcurrentStartRunsApplyMissedOnceAndClosesCleanly` |
| Cancelled/expired `ctx` before or during `applyMissed` causes zero mutations/admissions and leaves scheduler startable; cancelling `ctx` after `StartScheduler` returns keeps loop & overdue agent runs alive | `TestEngineStartSchedulerIdempotentCancelledAndClosed/cancelled_before_start_then_live_start`, `TestSchedulerStartRespectsCancelledContext`, `TestSchedulerStartCancelledMidApplyMissedThenLiveStart` |
| Closed Engine (never started or started-then-closed) refuses `StartScheduler` with `schedule.ErrClosed` and leaves unstarted schedules untouched | `TestEngineStartSchedulerIdempotentCancelledAndClosed/closed_without_start_and_closed_after_start`, `TestEngineSchedulerStopsWithTheEngine` |
| Concurrent `StartScheduler` / `Close` race waits for in-flight `applyMissed` before teardown, never panics/races/leaks | `TestEngineStartSchedulerCloseRace`, `TestSchedulerStartCloseRaceWaitsForInFlightApplyMissed`, `TestSchedulerStartCloseStressRace` |
| Default `Open` / `OpenContext` (`DeferScheduler: false`) preserves immediate scheduler startup for CLI & direct embedding | `TestEngineDefaultOpenPreservesImmediateSchedulerStart`, existing `runtime` `Process` & `Lifecycle` suites, `cmd/lcx-go`, `host` |

### Exact Commands Executed Locally (Darwin/arm64, `CGO_ENABLED=1`)

Raw logs and `SHA256SUMS` live outside Git at `../../bench/evidence/core-dt04-cr18-scheduler-ownership-20261205/`.

1. **RED (unfixed `9ccc2007` `internal/schedule`):** `env -u GOFLAGS go test -v -count=1 -race -timeout=2m -run '^(TestSchedulerStartRespectsCancelledContext|TestSchedulerConcurrentStartRunsApplyMissedOnceAndClosesCleanly|TestSchedulerStartCloseRaceWaitsForInFlightApplyMissed|TestSchedulerStartCloseStressRace)$' ./internal/schedule` → `FAIL` (exit 1; 3/4 behavioral assertions failed on unfixed `9ccc2007`).
2. **RED (`runtime` overlay mutant disabling `!opts.DeferScheduler` guard):** `env -u GOFLAGS go test -v -count=1 -timeout=5m -overlay .../overlay.json -run '^(TestDeferredSchedulerFailedCandidateAtoBHasZeroSideEffectsAndOwnerConsumes|TestEngineStartSchedulerIdempotentCancelledAndClosed|TestEngineDefaultOpenPreservesImmediateSchedulerStart)$' ./runtime` → `FAIL` (exit 1; reproduced `R3-SOL-03` `LastStatus:fired FireCount:1` on candidate B).
3. **Static & Build checks:** `gofmt -l` (clean), `go mod verify` (`all modules verified`), `go vet ./...` (exit 0), `go build ./...` (exit 0), `go build -o /dev/null ./cmd/lcx-go` (exit 0), `CGO_ENABLED=0 go build ./...` (`COMPILE_ONLY`, exit 0).
4. **Normal package suite (`internal/schedule`, `host`, `cmd/lcx-go`, `cmd/lcx-experience-demo`, `provider/anthropic`):** exit 0 — 190 top + 76 subtests `PASS`, 0 `FAIL`, 0 `SKIP` (`cmd/lcx-experience-demo` has `[no test files]`).
5. **Race package suite (`internal/schedule`, `host`):** exit 0 — 94 top + 12 subtests `PASS`, 0 `FAIL`, 0 `SKIP` (all 5 new `internal/schedule` tests individually confirmed `pass`).
6. **`runtime` `Process` group normal (`runtime-group.sh --run --timeout=20m Process`):** exit 0 — 36 top + 16 subtests `PASS`, 0 `FAIL`, 1 helper-process `SKIP` (`TestHelperE1JobEngine`).
7. **`runtime` `Process` group race (`runtime-group.sh --run --timeout=20m --race Process`):** exit 0 — 36 top + 16 subtests `PASS`, 0 `FAIL`, 1 helper-process `SKIP` (`TestHelperE1JobEngine`); all 4 new `runtime` tests + 3 subtests individually confirmed `pass`.
8. **`runtime` `Lifecycle` group normal (`runtime-group.sh --run --timeout=25m Lifecycle`):** exit 0 — 153 top + 85 subtests `PASS`, 0 `FAIL`, 2 helper-process `SKIP` (`TestHelperNativeChildRecoveryOwner`, `TestHelperPausedEffectInspection`).
9. **`runtime` `Lifecycle` focused race (`run-regex.sh --run --timeout=15m --race runtime/engine_test.go runtime/lifecycle_test.go runtime/runlock_test.go runtime/supervisor_test.go`):** exit 0 — 21 top + 14 subtests `PASS`, 0 `FAIL`, 0 `SKIP`.

---

## 4. Desktop Wiring Handoff (Consumer Adoption Guide)

Desktop production code is intentionally **not** modified by this Core change. Once GPT-6.2 Sol completes independent acceptance of this Core candidate (and Desktop pins the accepted Core revision or unified candidate), Desktop should adopt `DT04-CR-18` in `internal/backend/runtime.go` (`OpenWorkspace`) as follows:

1. **Both candidate `lcx.Open` sites (`sameProject` debug rebuild and cross-project switch):**
   - Pass `DeferScheduler: true` in `lcx.Options{Workspace: abs, ProviderFactory: r.providerFactory, Eval: execution, Debug: debug, DeferScheduler: true}` (or `lcx.OpenContext(ctx, ...)` with `DeferScheduler: true`).
2. **Failure / abort path before owner commit:**
   - Keep existing `release(...)` (`host.close()`, `nextSupervisor.Close()`, `next.Close()`). Do **not** call `next.StartScheduler`. Candidate B is guaranteed to produce zero schedule mutations or job admissions.
3. **Owner commit & scheduler activation:**
   - Atomically install `r.engine = next`, `r.supervisor = nextSupervisor`, `r.host = nextHost`, `r.workspace = ...`, `r.generation++` under `r.mu.Lock()`, then unlock `r.mu`.
   - Close `previousHost`, `previousSupervisor`, and `previous` (so for same-project debug rebuild the old Engine's scheduler is closed before the new Engine's scheduler starts).
   - Call `next.StartScheduler(context.Background())` (or a context representing owner activation; note that once `StartScheduler` returns `nil`, the loop outlives `ctx` until `next.Close()`, while passing `context.Background()` ensures a late cancellation of the already-committed `OpenWorkspace(ctx)` call cannot abort scheduler startup on the newly published owner!).
   - **Important detail for Desktop:** Once `r.mu.Lock()` has committed `next` as the active owner and closed `previous`, calling `next.StartScheduler(context.Background())` (while holding `r.lifecycle.Lock()` so it serializes with `Close()` / the next `OpenWorkspace()`) guarantees that if `OpenWorkspace`'s caller cancelled `ctx` *after* the owner swap already committed, the committed owner's scheduler still starts unless `Runtime.Close()` runs (in which case `next.Close()` closes the scheduler cleanly and `StartScheduler` returns `schedule.ErrClosed`).
4. **Desktop verification after wiring:**
   - Re-run Sol Round 3 probe `TestSolR3_FailedWorkspaceOpenDoesNotConsumeSchedule` (previously `BLOCKED_BY_CORE_DT04_CR18` in `10b-core-blocked-r3-sol-03.log`) against the wired Desktop + accepted Core candidate to confirm `fire_count=0`, `status=""`, `job_admitted=false` on failed B open, and normal consumption on committed B open.

---

## 5. Unverified Boundaries & Non-Claims

- **Desktop adoption & Gate B:** `NOT_RUN` (out of scope for this Core-only increment; Desktop production worktree untouched). Desktop Gate B, `COND-01`, and `BLK-P2-TECH-GATE` remain unchanged and **not** cleared.
- **Full-module local `go test ./...` on macOS:** `NOT_RUN(local L3 cadence per lc-testing LT-D1)` — covered instead by L3 affected packages + `runtime` `Process`/`Lifecycle` groups locally, plus hosted Linux `go-runtime.yml` (`go test -count=1 -timeout=30m ./...`) triggered on push (exact CI run recorded in external evidence directory after push).
- **Linux-only / Windows-only native tests:** `NOT_RUN(platform)` on macOS; `CGO_ENABLED=0 go build ./...` is `COMPILE_ONLY`, not SQLite runtime proof.
- **TB2 / paid model benchmarks:** `NOT_RUN(authorization)`.
- **Independent acceptance:** Pending GPT-6.2 Sol non-author incremental review on the frozen commit/tree.
