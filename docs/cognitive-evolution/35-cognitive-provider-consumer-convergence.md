# Cognitive Provider Consumer Convergence (Work Package A)

> Status: Completed (Offline Mock-Provider & Historical Fixture Verified; Zero Live Calls)
> Branch: `research/cognitive-consumer-aci-next`
> Merge Base: `c641452d3e6ea1d497d0c8e4d9a1149c471a13f7` (clean merge of Core Provider Compatibility `e4826a25` + Core ACI Integration `c1036623`)
> Protected Evidence Policy: Zero edits to `provider/**`, `runtime/**`, `protocol/**`, `LumenCortex-Desktop/`, `bench/evidence/**`, or `.lumencortex/lumencortex.db`.

---

## 1. A1 — Pre-Removal Audit: Call Graph & Field Mapping

Before deleting any Cognitive wire parsing code, `internal/cogevo/eca/aci_stage_a_wire_usage.go` and `internal/cogevo/eca/aci_stage_a_preregistration.go` were audited line-by-line against Core's accepted Provider Compatibility layer (`e4826a25b9f3869ee764f0557b5fa3249027447f`).

### 1.1 Duplicate Parser Inventory (Removed in A2)

| Legacy Symbol in `aci_stage_a_wire_usage.go` | Duplicate Responsibility | Core Canonical Replacement (`e4826a25`) | Action |
|---|---|---|---|
| `stageAWireUsageObserver` + `stageAWireTeeReadCloser` | Wrapped `http.Response.Body` to tee and re-parse every byte of SSE / JSON responses | `provider/openai` & `provider/anthropic` + `provider/internal/sse` + `provider/internal/wireusage` | **Deleted** (~760 lines removed) |
| `processSSELineLocked` / `feedSSEDataLocked` / `drainTrailingSSEBodyLocked` | Independent SSE `data:` framing, `[DONE]` detection, and 500ms trailing drain | `provider/internal/sse.Reader` + `ResponseMeta.Termination` + `ResponseMeta.DrainStatus` | **Deleted** |
| `parseResponseObjectLocked` / `decodeStrictJSONObject` / `parseUsageObjectLocked` | Independent JSON unmarshaling of `id`, `model`, `choices[].finish_reason`, `usage.*`, `cost` | `protocol.ProviderResponse{Message, FinishReason, Usage, Meta}` | **Deleted** |
| `stageATransport.RoundTrip` (legacy) | Injected body tee wrapper and parsed raw wire body on every request | Minimal 3-line non-body `stageARoundTripCorrelation` (records `RoundTrips`, `HTTPStatus`, `NetworkError` only) | **Converged** |
| `stageAProvider.Complete` | Built `StageAWireUsageEvidence` from custom body observer | Consumes `protocol.ProviderResponse` + `*protocol.ProviderError` directly via `EvaluateCanonicalProviderResponse` | **Converged** |

### 1.2 Field-by-Field Mapping (Core Canonical -> Cognitive Ledger)

| Cognitive Field / Concept | Legacy Duplicate Source | Converged Core Canonical Source | Guarantee |
|---|---|---|---|
| `PromptTokens` | Local JSON `prompt_tokens` | `resp.Usage.PromptTokens` (when `InputUsage.CompleteInputs > 0`) | Inclusive of cache for both OpenAI & Anthropic (Core normalizes Anthropic `PromptTokens = Ordinary + Read + Write`) |
| `CompletionTokens` | Local JSON `completion_tokens` | `resp.Usage.CompletionTokens` (when `InputUsage.CompleteOutputs > 0`) | Disjoint from prompt |
| `TotalTokens` (raw wire vs derived) | Local JSON `total_tokens` | `resp.Usage.InputUsage.RawWireTotal.Tokens` (when `RawWireTotal.Known == 1`), else `RawWireTotalTokens = nil` + `WireTotalDerived = true` with additive `TotalTokens = prompt + completion` | Never silently substitutes or fabricates raw wire `total_tokens` provenance (e.g. Anthropic Messages) |
| `PositiveTotalDiscrepancy` / `ExtraTokens` | Local `total > prompt + completion` math | `InputUsage.PositiveTotalDiscrepancyCount == 1` & `PositiveTotalDiscrepancyTokens` | Only accepted when `InvalidTotals == 1`, `RawWireTotal.Known == 1`, and `ResponseMeta.Model == expectedModel` |
| `CacheReadTokens` / `CacheWriteTokens` / `CacheMissTokens` | Local cache field parsing | `InputUsage.Read`, `InputUsage.Write`, `InputUsage.Ordinary` (`Known == 1` -> `*int64`, else `nil` UNKNOWN) | Missing optional counters remain `nil` (`UNKNOWN`), never auto-zeroed; `CacheInclusiveInPrompt=true` prevents double counting |
| `ReasoningTokens` | Local `completion_tokens_details.reasoning_tokens` | `OutputUsage.Reasoning` (`Known == 1` -> `*int64`, else `nil` UNKNOWN) | Missing optional counter stays `nil` (`UNKNOWN`); `ExtraTokens` never disguised as reasoning |
| `ProviderInlineCostHintUSD` | Local JSON `usage.cost` | `resp.Meta.ProviderInlineCostHintUSD` | Stored strictly as unverified provider hint (`INLINE_HINT_UNVERIFIED`), **never** as `ActualCostUSD` |
| `ActualCostUSD` | N/A (`nil`) | Always `nil` (`UNKNOWN`) until Plane 3c Sub2API / upstream billing reconciliation (`RECONCILED_ACTUAL`) | Strict billing separation preserved |
| `UpstreamResponseModel` | Local JSON `model` | `resp.Meta.Model` (validated ASCII printable, <=128 chars, exact match to expected model) | Drift/mismatch triggers `MODEL_MISMATCH` hard gate |
| `ResponseIDSHA256` | Local SHA-256 of JSON `id` | `resp.Meta.ResponseIDSHA256` (pre-hashed by Core; raw ID never persisted) | Privacy-safe identity binding |
| `StreamMode` / `StreamComplete` / `Termination` / `DrainStatus` | Local SSE state machine | `resp.Meta.Termination` (`done_sentinel`, `finish_reason_eof`, `message_stop`, `non_streaming`) + `resp.Meta.DrainStatus` (`eof_clean`, `not_applicable`) | Unclean drain (`cap_exceeded`, `timeout`, `read_error`) keeps `ExecutionValid` while locking `UsageConfirmed=false` |
| `ToolExecutionValidity` | Ad-hoc | `resp.Message.ToolCalls` (non-empty unique ID + non-empty name + valid JSON object arguments) + `ProviderError` (`MALFORMED_TOOL_CALL_*`) | Malformed, blank-ID, or duplicate-ID tool calls trigger hard gate and block dispatch |
| `ExecutionValidity` / `StageAFailureClass` | Local error string checks | Structured `*protocol.ProviderError` (`Class`, `Reason`, `Status`, `PreSend`) + `context.Canceled`/`DeadlineExceeded` | Shared error taxonomy with Agent Runtime |

---

## 2. A2 — Unified Consumer Contract & Documented Consumer Contract Gaps

Cognitive now executes through the exact same Core `provider.FromModel(...)` adapters (`provider/openai` and `provider/anthropic`) and consumes `protocol.ProviderResponse` + `*protocol.ProviderError` via `internal/cogevo/eca/provider_consumer_contract.go` (`EvaluateCanonicalProviderResponse`).

Per Owner authorization, **zero edits** were made to `provider/**`, `runtime/**`, or `protocol/**`, and **no second wire parser** was introduced in Cognitive. The following five **Consumer Contract Gaps** were observed during convergence and are documented as minimal Core follow-up recommendations:

1. **Gap 1 — `ResponseMeta.HTTPStatus` is absent on 2xx responses**: Core surfaces HTTP status codes on `*protocol.ProviderError` for non-2xx failures, but `protocol.ResponseMeta` does not carry the 2xx `HTTPStatus`. Cognitive currently reads the status code via the 3-line non-body `stageATransport` round-trip correlation hook without touching `resp.Body`. *Minimal Core recommendation*: populate `HTTPStatus int` on `protocol.ResponseMeta`.
2. **Gap 2 — Post-`[DONE]` trailing payload classification (`<= 4 KiB`)**: `provider/internal/sse/reader.go` (`Drain(4 KiB)`) catches `POST_TERMINAL_DRAIN_TIMEOUT`, `POST_TERMINAL_DRAIN_CAP_EXCEEDED`, and `POST_FINISH_NON_EMPTY_CHOICES` before `[DONE]`, and cleanly discards trailing bytes `<= 4 KiB` after `[DONE]` without distinguishing trailing SSE comments from late non-comment frames. *Minimal Core recommendation*: emit an optional diagnostic (`POST_DONE_TRAILING_NON_COMMENT_DATA`) if non-comment lines appear after `[DONE]` during drain.
3. **Gap 3 — Identical duplicate JSON keys inside a single JSON object**: Core's `wireusage` catches conflicting duplicate usage keys (sticky invalid) and post-finish choices, while standard Go `encoding/json` allows identical duplicate keys inside one `usage` object or last-key-wins duplicate `finish_reason` within a single JSON object. *Minimal Core recommendation*: no change needed for normal runtime; if strict JSON key-uniqueness audit is ever needed, add an opt-in strict decoder in Core `wireusage` rather than Cognitive.
4. **Gap 4 — Cumulative streaming `total_tokens` monotonicity**: Core treats streaming `total_tokens` and `completion_tokens` as monotonic cumulative counters (`140 -> 141` valid; rollback `141 -> 140` sticky invalid; `prompt_tokens` drift `80 -> 90` sticky invalid). This is strictly more faithful to real SSE streams than the removed static Stage A observer.
5. **Gap 5 — Cache-reconstructed `CompleteInputs`**: `provider/internal/wireusage/usage.go` sets `CompleteInputs = 1` when `prompt_tokens` is omitted on the wire but both `prompt_cache_hit_tokens` and `prompt_cache_miss_tokens` are present, which is indistinguishable from an explicit `prompt_tokens`. *Minimal Core recommendation*: expose an optional `PromptDerived bool` flag in `InputUsage` if downstream audits need to distinguish explicit vs reconstructed prompt totals.

---

## 3. A3 — Six-Dimension Validity & Data-Quality Separation

`CanonicalProviderEvaluation` (`internal/cogevo/eca/provider_consumer_contract.go`) explicitly separates six orthogonal dimensions so telemetry imperfections never corrupt execution truth, billing truth, or statistical accounting:

1. **`ExecutionValidity`**: `VALID` | `INVALID` | `CANCELLED` | `INFRA_ERROR`.
2. **`ToolExecutionValidity`**: `NOT_APPLICABLE` | `VALID` | `MALFORMED_TOOL_CALL` | `PERMISSION_DENIED`.
3. **`ExperimentIdentityValidity`**: `VALID` | `MODEL_MISMATCH` | `MODEL_UNATTESTED` | `ROUTE_MISMATCH` | `ARM_MISMATCH` | `REQUEST_CORRELATION_MISMATCH` | `CONFLICTING_RESPONSE_IDENTITY`.
4. **`UsageQuality`**: `EXACT_CONFIRMED` | `POSITIVE_DISCREPANCY_CONFIRMED` | `ANOMALOUS_UNCONFIRMED` | `ABSENT_UNCONFIRMED`.
5. **`BillingQuality`**: `UNKNOWN` | `INLINE_HINT_UNVERIFIED` | `RECONCILED_ACTUAL` (actual spend remains `nil` / `UNKNOWN` until Plane 3c reconciliation).
6. **`StatisticalEligibility`**: `ELIGIBLE` | `ELIGIBLE_WITH_DISCLOSURE` | `EXCLUDED_USAGE_UNCONFIRMED` | `EXCLUDED_IDENTITY_INVALID` | `EXCLUDED_EXECUTION_INVALID` | `EXCLUDED_OUTCOME_MISSING`.

### Invariants Enforced

- Missing optional `cache` or `reasoning` fields keep `ExecutionValidity = VALID` and remain `nil` (`UNKNOWN`) — **never auto-zeroed**.
- Positive `ExtraTokens` (`total_tokens > prompt_tokens + completion_tokens`) stays explicit (`UsagePositiveDiscrepancyConfirmed`, `DiscrepancyCode = POSITIVE_TOTAL_DISCREPANCY_CAUSE_UNCONFIRMED`) and is **never disguised** as reasoning or cache tokens.
- Invalid or absent usage telemetry does **not** retroactively mark a valid model response as execution-invalid; it decouples `ExecutionValidity = VALID` from `UsageConfirmed = false` and `StatisticalEligibility = EXCLUDED_USAGE_UNCONFIRMED`.
- Missing task outcomes are **never silently dropped** (`EvaluateTaskStatisticalEligibility(..., outcomeRecorded=false)` returns `EXCLUDED_OUTCOME_MISSING`).
- **Hard gates retained**: malformed tool calls, model/ID drift or mid-stream conflict, arm mismatch, privacy leak, permission violation, and budget gate violation all set `HardGateBlocked = true`.

---

## 4. A4 — Historical Data & Protected Asset Verification

- **ACI Stage A R2 (`bench/evidence/aci-stage-a-20261206-r2/stage-a-summary.json`)**: Untouched and remains `HARD-LOCKED` (`hasUnconfirmedAccountingLock=true`, `unconfirmedLocked=true`, `actualCostUsdStatus="unknown"`, `checkpointAttested=false`, `templatesFrozen=false`, `stageBAuthorized=false`, `productionAciEnabled=false`).
- **Historical ledgers & Holdout** (`EXP-010`, `EXP-011`, `EXP-012`, Haiku Stage 1, DeepSeek Stage 1B, ACI Stage A R1/R2, Holdout): Zero modifications.
- **Protected Database (`.lumencortex/lumencortex.db`)**: Untouched; SHA-256 verified unchanged at `6a9e950f0af433c0eef183064671b33185013d5a65c09eb46b2ff0e436cbe6ad`.

---

## 5. A5 — Verification Suite & Performance Benchmark

### 5.1 12-Scenario Offline Verification Matrix (`TestProviderConsumerConvergence_12ScenarioMatrix`)

Executed with `go test -race -count=1 -v ./internal/cogevo/eca -run TestProviderConsumerConvergence` (all 12 scenarios + 5 subtests **PASS** in `1.852s`):

| # | Scenario | Result | Key Verification |
|---|---|---|---|
| 01 | Standard OpenAI non-streaming JSON | PASS | Exact counters (`42+8=50`), `cached_tokens=12`, `reasoning=nil`, `ActualCostUSD=nil` |
| 02 | Standard OpenAI SSE streaming | PASS | Delta assembly `"hello"`, `done_sentinel` + `eof_clean`, `cache_hit=10`, `cache_miss=20` |
| 03 | DeepSeek thinking-enabled SSE (sanitized 2026-12-06 `80+1->140` fixture) | PASS | `ExtraTokens=59`, `ReasoningTokens=1`, `Cache=nil`, `BillingInlineHintUnverified`, raw ID & private CoT absent from output |
| 04 | Anthropic Messages usage (JSON + SSE) | PASS | Inclusive normalization (`100+40+10=150`, `total=175`) with zero cache double-counting |
| 05 | Missing optional cache & reasoning fields | PASS | `ExecutionValid`, `UsageConfirmed=true`, `Cache=nil`, `Reasoning=nil` (never auto-zeroed) |
| 06 | Positive `ExtraTokens` transparency | PASS | `ExtraTokens=50` preserved explicitly, never disguised as reasoning/cache |
| 07 | Invalid usage decoupled from execution validity (5 subcases) | PASS | Negative total, malformed total, cache conflict, `reasoning > completion`, and absent usage keep `ExecutionValid` while setting `UsageConfirmed=false` & `EXCLUDED_USAGE_UNCONFIRMED` |
| 08 | SSE clean completion vs drain cap exceeded vs truncated stream | PASS | `finish_reason+EOF` confirmed; `cap_exceeded` keeps `ExecutionValid` with `UsageConfirmed=false`; truncated stream classifies as `StageAFailureSSETruncation` |
| 09 | Tool-call round-trip & malformed hard gates | PASS | Valid structured call passes; truncated JSON arguments and missing tool name trigger `ToolExecutionMalformedCall` + `HardGateBlocked` |
| 10 | Cancellation & infra recovery | PASS | `context.Canceled` -> `ExecutionCancelled`; HTTP 429 -> `ExecutionInfraError` + `StageAFailureRateLimit429` (recoverable) |
| 11 | Request identity binding, arm mismatch, privacy/permission/budget gates & missing outcome | PASS | Mid-stream ID conflict, arm mismatch, privacy/permission/budget hard gates all block; missing outcome -> `EXCLUDED_OUTCOME_MISSING` |
| 12 | Ledger persistence & Agent-vs-Cognitive protocol parity | PASS | Normal Agent `provider.FromModel` response and Cognitive `ExecuteStageAHandshake` SQLite ledger (including close + reopen) match bit-for-bit on `StageAWireUsageEvidence`, counters, `ExtraTokens`, model, and `ActualCostUSD=nil` |

In addition, all 18 existing Stage A tests + 38 subtests (`go test -race -count=1 ./internal/cogevo/eca -run TestStageA`) pass without regression.

### 5.2 Performance Benchmark (`BenchmarkProviderConsumerConvergence`, Apple M1 Pro `darwin/arm64`)

```
BenchmarkProviderConsumerConvergence/ConvergedCanonicalConsumer-10                      6071354     191.7 ns/op     88 B/op     6 allocs/op
BenchmarkProviderConsumerConvergence/LegacyDuplicateSSEAndJSONReparseBaseline-10         434960    2844   ns/op    616 B/op    17 allocs/op
```

- **Latency**: `191.7 ns/op` vs `2844 ns/op` (**14.8x faster**, `-93.3%` consumer overhead).
- **Memory**: `88 B/op` vs `616 B/op` (**-85.7%** bytes/op) and `6 allocs/op` vs `17 allocs/op` (**-64.7%** allocations/op).
