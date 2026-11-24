# CF-CACHE Stage 2 — CF-01 implementation

**Baseline:** `b21049c`

**Status:** CF-01 implemented and focused tests passed

**Scope:** CF-01 integration only. CF-02 and the unrelated Notes worktree are out of scope.

The usage model keeps inclusive totals and ordinary/cache-read/cache-write
buckets distinct, with explicit split-completeness and reported/invalid-total
counters. Configured cache rates are single effective rates per model/TTL;
incomplete usage is estimated without being represented as an actual bill.

## RED

Copied the authorized fixtures from
`bench/evidence/universal-cache-stage2-20261124/`:

- `usage_openai_test.gotxt` → `provider/openai/cache_accounting_test.go`
- `usage_anthropic_test.gotxt` → `provider/anthropic/cache_accounting_test.go`

On the unwired `b21049c` baseline,
`go test -count=1 ./provider/openai ./provider/anthropic -run Stage2`
failed as intended: OpenAI cache observations collapsed to identical
`protocol.Usage`; Anthropic message and stream usage reported `10/7/17`
instead of `910/7/917`.

## Implementation

- OpenAI and Anthropic adapters now use the shared wire-usage normalizers.
  OpenAI stream usage merges cumulative fields; Anthropic message-start and
  message-delta usage merge through the same typed adapter.
- Agent spend accumulates cache coverage, prices exact versus estimated usage,
  records incomplete local-estimate remainders without double-counting reported
  totals, and reserves the highest configured input/cache rate for hard-limit
  admission. An observed missing cache tariff is estimated and counted unknown;
  subsequent requests are fenced under an active hard cost limit.
- A reported total suppresses local split remainders; invalid totals remain
  flagged. Review token settlement uses the same input estimate as review
  admission and review cost estimation.
- A non-object OpenAI `prompt_tokens_details` value invalidates cache telemetry
  without rejecting the model response.
- Admitted review requests increment usage request counts and add exact or
  estimated review cost without classifying failed or unpriced calls as known
  zero. An internal, non-serialized review marker preserves both the estimate
  and unknown-rate signal when a cache tariff is missing. `llm.complete`
  carries normalized usage; Hub spend projects optional input coverage.
- Config cloning preserves cache-rate pointers, and the schema/provider guide
  document optional `cacheRead` and `cacheWrite` rates.
- Legacy `protocol.Usage` totals remain supported. Missing usage still uses
  local token estimates. Configured list prices remain estimates, not actual
  provider billing; no live inference or billing query was run.

## Verification

- **Focused suite:** `go test -count=1 ./provider/openai ./provider/anthropic ./protocol ./config ./internal/agent ./runtime -run 'Stage2|CacheUsage|CacheAccounting|Budget|Metering|SessionUsage|HubSpend'`
  initially found a missing `protocol` import in `runtime/hub_control.go`.
  The initially passing packages were `provider/openai` (0.430s), `protocol`
  (0.385s), `config` (0.404s) and `internal/agent` (0.528s). After the import
  fix, the packages that failed were rerun with
  `go test -count=1 ./provider/anthropic ./runtime -run 'Stage2|CacheUsage|CacheAccounting|Budget|Metering|SessionUsage|HubSpend'`;
  both passed (`provider/anthropic` 0.562s, `runtime` 5.433s). After the final
  review-cost accounting changes, `go test -count=1 ./internal/agent ./runtime
  -run 'Stage2|CacheUsage|CacheAccounting|Budget|Metering|SessionUsage|HubSpend'`
  passed (`internal/agent` 1.193s, `runtime` 5.314s).
- **GREEN:** `go test -count=1 ./provider/internal/wireusage -run 'CacheUsage'`
  passed (0.380s).
- `git diff --check` passed on the final report and implementation revision.
- `python3 -m json.tool docs/lumencortex.schema.json >/dev/null` passed.
- Full test, build, and vet gates were outside the CF-01 focused verification.

### CF-01 review follow-up

- `go test -count=1 ./provider/internal/wireusage ./config ./internal/agent ./runtime -run 'Stage2|CacheUsage|Metering'` passed (`0.894s`, `0.378s`, `0.545s`, `0.867s`, respectively).
- `go test -count=1 ./provider/openai -run 'Stage2|CacheUsage'` passed (0.418s), covering malformed details in the response decoder.
- `git diff --check` passed after the review fixes and formatting.

## Compatibility notes

- Legacy `protocol.Usage` totals without cache metadata continue to be accepted;
  an entirely absent usage record uses local input/output token estimates.
- Partial cache buckets remain partial rather than being presented as exact;
  incomplete input/output coverage adds only a nonnegative local estimate
  remainder. Explicit zero cache rates are known free rates, while a missing
  rate for a reported cache bucket remains estimated and unknown.
- Reported totals settle once without adding local split estimates; invalid
  totals remain distinguishable from a valid total-only report. Malformed
  non-object OpenAI prompt details invalidate cache buckets without discarding
  the response.
- Configured prices are list-price estimates, not observed upstream billing.

## Changed paths

- Adapters and fixtures: `provider/openai/wire.go`,
  `provider/openai/cache_accounting_test.go`,
  `provider/anthropic/wire.go`,
  `provider/anthropic/cache_accounting_test.go`,
  `provider/anthropic/client_test.go`,
  `provider/anthropic/response_test.go`,
  `provider/internal/wireusage/usage_test.go`.
- Protocol and agent accounting: `protocol/agent.go`, `protocol/usage.go`,
  `protocol/cache_usage_test.go`,
  `internal/agent/loop.go`, `internal/agent/verifygate.go`,
  `internal/agent/send.go`, `internal/agent/budget.go`,
  `internal/agent/cache_accounting_test.go`,
  `internal/agent/review_gate_test.go`, `internal/verify/review.go`.
- Runtime, config and docs: `runtime/hub_control.go`,
  `runtime/verification.go`, `runtime/cache_accounting_test.go`,
  `runtime/review_metering_test.go`, `config/merge.go`,
  `config/resolve.go`, `config/types.go`, `config/cost.go`,
  `config/cache_cost_test.go`,
  `docs/lumencortex.schema.json`, `docs/go-provider.md`.
- Usage normalization: `provider/internal/wireusage/usage.go`,
  `provider/internal/wireusage/usage_test.go`.
- Report: `docs/reports/CF_CACHE_STAGE2_2026-11-24.md`.

## CF02 — opt-in Anthropic prompt caching

**Baseline:** `0cf717f` (CF01 accepted)
**Status:** Implemented and focused tests passed
**Scope:** Explicit per-model prompt-cache policy, Anthropic wire markers,
typed cache-unsupported signaling, and same-candidate run-local retry only.
CF02 changes remain in the Core worktree. No real provider inference or
Notes/window changes are in scope.

The accepted behavior is that absent/`off` stays inert; `5m` and `1h` are
explicit capability opt-ins for a declared Anthropic model/endpoint.
Cache markers apply only to eligible generated wire blocks. A structured,
specific HTTP 400 may signal opt-out for later requests in the same run/model;
the adapter itself never retries. Under a hard cost limit, missing cache rates
disable caching, and independent review calls always opt out.

The prompt-cache schema rejection was demonstrated before implementation.

CF02 adds `model.promptCache` (`off`, `5m`, `1h`) as an explicit opt-in, validates
Anthropic-only enablement by normalized package, and carries the policy through
model resolution into the adapter. Markers are added only to the last tool,
last nonblank system block, and eligible final blocks of the two most recent
distinct user wire messages. The cache-off/disabled path leaves the request
body unchanged. A single adapter HTTP attempt may carry a typed unsupported
reason only for an exact structured 400 after marked bytes were sent.

The run loop keeps unsupported state per model and run, retries only the same
candidate under existing recovery limits, and admits the retry as a new request.
Hard cost-limited requests opt out when either cache tariff is missing;
independent review requests always opt out.

The request decorator relies on fresh wire requests: it marks the final tool,
eligible system block, and at most the final block in each of the latest two
merged user messages. It does not scan older message bodies, and inserts the
user marker without re-encoding the generated block so future fields remain
intact. The classifier accepts only the approved cache-control path/reason
combinations in a structured Anthropic invalid-request body. Standalone judge
requests opt out as well.

### CF02 verification

- `go test -count=1 ./provider/anthropic ./config ./internal/agent -run 'Stage2|CachePolicy|CacheFallback|ClassifyWithJudge'` passed (`0.549s`, `0.427s`, `0.539s`).
- `git diff --check` passed.
- The full repository test/build/vet gate is tracked separately and has not
  been run for this local CF02 candidate. No real provider inference was used.

### CF02 changed paths

- Config/schema: `config/types.go`, `config/merge.go`, `config/resolve.go`,
  `config/cache_policy_test.go`, `docs/lumencortex.schema.json`,
  `docs/go-provider.md`.
- Protocol and Anthropic adapter: `protocol/agent.go`,
  `protocol/provider_error.go`, `provider/anthropic/cache.go`,
  `provider/anthropic/cache_test.go`, `provider/anthropic/client.go`,
  `provider/anthropic/factory.go`, `provider/anthropic/wire.go`.
- Runtime fallback and review opt-out: `internal/agent/loop.go`,
  `internal/agent/send.go`, `internal/agent/cache_fallback_test.go`,
  `internal/agent/auto.go`, `internal/agent/auto_test.go`,
  `runtime/verification.go`.
