# Stable Host Contract v1 — compatibility results (HP-P1)

**Tested object:** commit `6a826de1c11eda2f292ee59e2ae3a47f0b4358c5`, tree `cdfd4574615f8a5f3e4e0475b56960bd5e1b6a03`, clean worktree, `go1.26.5 darwin/arm64`, finished 2026-12-01T06:50:04Z. Raw logs and exit codes: [evidence/](evidence/) (`gates.json`, `summary.tsv`, `<gate>.log`, `<gate>.exit`); script: [evidence/run_gates.sh](evidence/run_gates.sh).

**Classification:** implementer self-verification (lc-testing L1–L3 for the changed packages). Not independent review. No paid model request; every test uses a scripted in-process provider against real Core (Engine, RunSupervisor, SQLite store, event store, jobs).

## Gate runs

| Gate | Command | Exit | Result |
|---|---|---|---|
| gofmt | `gofmt -l host hostapi hostclient` + changed Core files | 0 | none unformatted |
| build | `go build ./...` | 0 | |
| vet | `go vet ./...` | 0 | |
| contract | `go test -count=1 -v ./hostapi ./hostclient` | 0 | 6 PASS, 0 FAIL, 0 SKIP |
| embedded | `go test -count=1 -v ./host` | 0 | 24 PASS, 0 FAIL, 0 SKIP |
| race | `go test -race -count=1 ./host ./hostapi` | 0 | no race reported |
| lifecycle | `go test -run <lc-testing Lifecycle group, 155 names> ./runtime` | 0 | ok (92.3 s) |
| toolset | `go test -count=1 ./internal/toolset` | 0 | ok (44.1 s) |

The Lifecycle group is the lc-testing selection for `runtime/engine.go` and `runtime/supervisor.go` (`affected.sh` → RUNTIME GROUPS). `internal/toolset` covers the `ErrPathEscape` wrap. Importers of the changed packages (`cmd/lcx-go`, `cmd/lcx-experience-demo`, `internal/agent`, `provider/anthropic`) are covered by build and vet; their behaviour is unchanged.

## HP-P1 gates (CORE_DESKTOP_COMPATIBILITY)

| Gate | Requirement | Evidence (test → file) | Self-verified |
|---|---|---|---|
| HP-G01 Public API | Old fixture source compiles unchanged; no runtime/internal dependency in client boundary | `TestFrozenV1ClientRunsAgainstCore`, `TestFrozenV1ClientImportsOnlyTheContract` (host); `TestContractPackagesImportOnlyTheStandardLibrary`, `TestDTOsExposeNoCoreTypes` (hostapi) | yes |
| HP-G02 Wire schema | Old payloads still decode; new security fields not silently ignored | `TestV1WireFixturesStillDecode` (46 fixtures, strict decode + round trip, newer-server field tolerated); `TestSchemaMatchesTheDTOs`; `TestRequestsDecodeStrictly` | yes |
| HP-G03 Error semantics | Each code with retry class; code and receipt phase consistent; no raw text or secret | `TestCatalogIsConsistent`; `TestCoreErrorsMapToStableCodesWithoutLeakingText`; `TestRejectedStartIsReceiptedAndNeverRetried` | yes |
| HP-G04 Discovery | major/minor; required vs optional; supported ≠ permitted; revocation immediate | `TestHandshakeReportsSupportAvailabilityAndPermissionSeparately`, `TestHandshakeRefusesWhatTheServerCannotHonour`, `TestRevokedGrantTakesEffectImmediately` | yes |
| HP-G05 Unknown fields/enums | Old UI does not crash; unknown never shown as success; unknown mutation constraint refused | `TestUnknownEnumValuesAreConservative`; `TestV1WireFixturesStillDecode` (added response field); `TestRequestsDecodeStrictly` | yes |
| HP-G06 Unknown events | received vs applied cursor; required unknown → resync/read-only | `TestTrackerDegradesSafelyOnUnknowns`; `TestDurableHistoryAppliesOnceAndMatchesCore` | yes |
| HP-G07 Replay | subscribe/query interleave, duplicates, filter, expiry reset, scope binding, second-Engine convergence | `TestDurableHistoryAppliesOnceAndMatchesCore`, `TestCursorsAreScopedAndOpaque`, `TestTrackerDegradesSafelyOnUnknowns`, `TestAnotherEnginesWritesConvergeThroughAuthoritativeReads` | yes (P1 baseline; periodic re-verification is HP-P3) |
| HP-G22 Resource streams | Large messages bounded, gaps visible, totals bounded | `TestMessagePagesAreBoundedAndNeverSkipARow`; gap items in `TestTrackerDegradesSafelyOnUnknowns` | message-page baseline only; PTY offsets/controller generation are HP-P4 |
| HP-G23 Idempotency | Same intent once; intent conflict; receipt loss; disposition never overwrites unknown | `TestStartExecutionIsAdmittedOnceAndSettlesFromCoreState`, `TestConcurrentDuplicateStartsAdmitOneRun`, `TestRejectedStartIsReceiptedAndNeverRetried`, `TestCancelIsBoundToTheRunAndSettlesCancelled` | process-scoped baseline; crash-surviving receipts are HP-P2 |

## Other required checks

| Check | Evidence |
|---|---|
| Embedded vs direct Core parity | `TestSessionsThroughTheHostAreCoreSessions` (session, metadata, full transcript walk, deletion), `TestJobsThroughTheHostAreCoreJobs`, `TestTaskStateAndReadOnlyViewsMatchCore`, `TestDurableHistoryAppliesOnceAndMatchesCore` |
| Workspace isolation | `TestScopeIsBoundToTheServedWorkspace`, `TestCursorsAreScopedAndOpaque` |
| Original permission and refusal semantics | `TestWorkspaceTrustIsReportedNotGranted`, `TestApprovalRecordsThePrincipalAndCoreRechecksTheDigest`, `TestRevokedGrantTakesEffectImmediately` |
| Cancellation and cleanup | `TestCancelIsBoundToTheRunAndSettlesCancelled`, `TestClosingTheAdapterDrainsCallsButRunsEndWithTheirSupervisor`, Lifecycle group |
| Configuration refusal | `TestNewEmbeddedRefusesAnIncompleteConfiguration` |

## Red checks (fault injection on the implementation)

Each mutant was applied to the working copy, the named test run, then the original restored and re-run green. Mutants are not committed.

| Mutant | Test | Observed |
|---|---|---|
| `boundMessages`: drop the page-byte bound | `TestMessagePagesAreBoundedAndNeverSkipARow` | FAIL: page holds 4609794 bytes, bound 4194304 |
| `boundMessages`: never omit oversized content | same | FAIL: row 1 over the content bound was sent (1049633 bytes) |
| `boundMessages`: `nextBefore` one row too low | same | FAIL: paged 11 rows, Core holds 12 |
| `CommandReceipt.dispositionRef` JSON name renamed | `TestSchemaMatchesTheDTOs`, `TestV1WireFixturesStillDecode` | FAIL: schema out of date; fixture `unknown field "dispositionRef"` |
| Remove the adapter's `before = 0` → newest mapping (the original defect) | `TestSessionsThroughTheHostAreCoreSessions`, `TestFrozenV1ClientRunsAgainstCore` | FAIL: `messages 0, Core 2`; fixture: `empty transcript after a run` |

## Not covered

- Platforms other than macOS arm64 (Linux/Windows not run for this candidate).
- HP-G08..G21, G24 and the later-phase parts of G22/G23 (daemon, durable receipts, PTY, LSP/DAP, plugins, multi-workspace, upgrade).
- Full-repository L4 (not required for HP-P1; reserved for the frozen final candidate under HP-22).
- Real Desktop UI behaviour (Desktop's acceptance; Desktop production code untouched).
