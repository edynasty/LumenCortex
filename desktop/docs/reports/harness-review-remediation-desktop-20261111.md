# Harness review remediation: Desktop (DFR-01..08)

Status: PASS after owner remediation and independent delta review. No P0-P2 remains in this scope; F1/F2 were P3 follow-up findings and are closed by the focused re-review.

- Baseline: Desktop `bb3b00ce7ae1ebfca775c7753f2f10ba515b45ae` (`feat/harness-evolution-impl-ui`), built against
  Core `f5a0e0b708c876543c054d796592c4226e0b0d1c` through `scripts/with-local-core.sh`; the committed pin stays
  `github.com/edynasty/LumenCortex v0.1.4` with no `replace` (every receipt records go.mod/go.sum restored).
- Branch: `fix/harness-review-desktop-20261111`. Findings: the full independent review,
  `bench/evidence/agent-harness-full-independent-review-20261111/raw/DesktopFullReview/DESKTOP_FULL_REVIEW.json`.
- Receipts (command, cwd, HEAD, uncommitted files, env, exit code, stdout/stderr):
  `bench/evidence/agent-harness-review-remediation-20261111/raw/DesktopFullReview/`. No model request left the
  process (scripted providers); kernels use the host's python3/node.

## Findings and fixes

| Finding | Sev | Defect | Fix | Commit | Regression (red at `bb3b00c` -> green) |
|---|---|---|---|---|---|
| DFR-07 | P3 | `ErrHubWorktreeOwned` (L9) failed the bridge instead of being a refusal | `worktree_owned` outcome code + bilingual copy | `d127325` | `TestHubHandoffOfAWorktreeOwnerIsARefusal` |
| DFR-01 | P1 | Start/Retry/Handoff run cancelled when the Wails call returned | `ControlHub` detaches run-starting verbs (`context.WithoutCancel`) | `efd1b90` | `TestHubRunStartedByACommandOutlivesTheCall`, `TestControlHubRetryRunOutlivesTheCall` (App binding) |
| DFR-02 | P1 | Console cell killed at the 10s inspection timeout, kernel state lost | `App.ExecuteEvalKernel` runs under the app lifetime; Core's wall budget bounds the cell | `2eac6e5` | `TestKernelConsoleCellIsBoundedByCoreNotTheCall`; `TestKernelConsoleCellStopsAtShutdown` keeps app close |
| DFR-05 | P2 | Panel could not interrupt its own cell; JS interrupt (L4) offered as a plain interrupt | Interrupt stays available while the panel's cell runs (kernel row read every 500ms); manifest interrupt capability in the host view, "state is lost" label and Core's note; Reset/Restart backend comments are corrected (Reset wipes the workspace); external interrupts refresh kernel state | `8b2e057`, `5e70f43` | `TestEvalKernelsReportHowAnInterruptStops`; two `KernelPanel` tests plus external-interrupt refresh regression |
| DFR-04 | P2 | Late read showed the previous session's notebook | Notebook page keyed by session | `356a728` | `ExecutionNotebookWorkspace` session-switch test |
| DFR-03 | P1 | Hub view and gating stale until manual Refresh | Debounced re-read on run/session/tool/subagent/task/task_state/worker/job/debug/eval events and after non-command actions | `fee2c2d` | two `AgentHubPanel` refresh tests |
| DFR-06 | P2 | Stream never resumed from a cursor, its end was silent, replay stopped at 8 pages | Replay until history is exhausted; closed notice with reason; panel starts at the view cursor, reconnects from the delivered cursor with 1s..30s backoff, polls while down | `40e34c8`, `5aaf4c7` | `TestHubEventStreamReportsItsEnd`, `TestHubEventStreamReplaysEveryDurableEvent` (1600 of 1701 at baseline); three `AgentHubPanel` stream tests |
| DFR-08 | P3 | Developer absolute path in the tools report | Relative `LCX_CORE_SOURCE` | `5ce51b1` | text check |
| DOC-01 | P3 | Stale claim that `docs/architecture.md` still says the branch uses a local Core `replace` | Corrected architecture dependency description; this report now records the correction | `ce564d1`, `bfc0002` | verified `go.mod` has no replace |
| F1 | P3 | Interrupting an external cell left the kernel row stale | Refresh kernel state after the interrupt returns when the panel is not running that cell | `5e70f43` | pre-fix test fails; focused test passes 10/10 |
| F2 | P3 | Architecture text did not state that the unreleased Core checkout is required | Document APIs absent from `v0.1.4` and the `with-local-core.sh` build requirement | `5e70f43` | standalone pin build fails as documented; unreleased-Core build succeeds |

`5aaf4c7` moves the stream lifecycle into `frontend/src/components/inspector/useHubStream.ts` without behavior
change: `40e34c8` grew `AgentHubPanel.tsx` to 391 lines and failed the 350-line component gate of
`src/test/architecture.test.ts` (receipt `final-vitest`, exit 1).

## Validation

Baseline red with the final tests and baseline production code (`red2-*`): backend 5 fail, App 2 fail
(`TestKernelConsoleCellStopsAtShutdown` passes, as intended), frontend 8 fail of 41. Each commit has its own
green receipts (`green-DFR-*`). Final:

| Receipt | HEAD | Command | Result |
|---|---|---|---|
| `final-vet` | `40e34c8` | `scripts/with-local-core.sh go vet ./...` | exit 0 |
| `final-go-test` | `40e34c8` | `scripts/with-local-core.sh go test -count=1 -json -timeout 1200s ./...` | exit 0; 135 backend + 21 App top-level passes, 0 fail, 0 skip |
| `final2-tsc` | `5aaf4c7` | `npx tsc --noEmit -p .` | exit 0 |
`5aaf4c7`, `5ce51b1`, `ce564d1`, `5e70f43` and `1525cb9` change no Go file, so the Go receipts at
`40e34c8` cover the final Go code.


## Limits

- Not run: the native Wails app, browser/Playwright UI, Linux. UI behavior is covered by vitest with a stubbed
  bridge; backend and App behavior by the real Engine.
- The JS kernel interrupt still terminates the worker (Core L4); Desktop now says so instead of fixing it.
- `docs/architecture.md` states the committed `v0.1.4` pin is not sufficient for this branch: local builds require
  `scripts/with-local-core.sh` against the unreleased Core checkout. Publication still needs a published Core SemVer
  and an updated Desktop pin.
