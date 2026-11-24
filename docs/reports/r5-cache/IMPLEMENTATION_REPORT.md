# R5 cache investigation | handoff to Claude Fable 5.2 Max

**Status: `CACHE_OPTIMIZATION_IMPLEMENTED_PENDING_INDEPENDENT_REVIEW`.** Baseline `185b7d91e2c760ebac537df20aac8a3b2c6ac920`; local fix `f5f244384aa7fedb0a7490e9faf74ac2c4e3fdec` is its direct child on `fix/r5-cache-prefix-stability`, worktree `wt/core-r5-cache-prefix`. Review only the candidate delta; do not patch the original R5 checkout, main, or frozen evidence. Reviewer not yet engaged; **no independent PASS**.

## Decision

The largest preventable discontinuity is a **user-role Task State note update ahead of otherwise identical history**. All six updates returned 4,096 reads; none involved a schema, system, route, context profile or old transcript change. The 93 clean extensions give a within-trial comparison unavailable from external leaderboards. The server's exact cache unit inventory, private tokenizer/template and the size of a causal cross-harness gap are unknowable from the trace.

The candidate changes only the presentation of proven duplicate **agent** notes in eligible complete task windows. It leaves prompt purpose, policy, actual tools, durable notes/refs, user notes, workflow, delivery and transcript intact. A note result is still data, not a grant or proof. Default tools, Cognitive Core and Context Space remain enabled. This does not establish behavioral equivalence of actual model outputs.

Frozen R5 task outcomes remain Raman/Sanitize 1.0, PyTorch 0.0, Configure ungraded (`INTEGRITY_UNKNOWN`, not a model failure); two certified passes in four slots. A high cache hit is not evidence of task success: PyTorch's last request hit 98.6% but the trial failed one verifier test. The candidate has no formal reward, tool-use success rate or bill.

## What to inspect

| Question | Evidence |
|---|---|
| What was measured, and how are missing fields handled? | `CACHE_BASELINE_AUDIT.md`, `requests.jsonl`, `metrics.json` |
| Why did Configure #35 differ from the other final calls? | `R5_REQUEST_PREFIX_ANALYSIS.md`, request `ffe05d257e30489fb2d9209bedd7d22d`: state content byte 705, `ts:v1 -> v2`, 75 old transcript rows unchanged |
| Which layer was unstable? Which were not? | `PROMPT_LAYER_AUDIT.md`, `TOOL_SCHEMA_STABILITY.md`, `CONTEXT_SPACE_CACHE_ANALYSIS.md`, `PROVIDER_CACHE_SEMANTICS.md` |
| What is the fix and its boundary? | `CACHE_ROOT_CAUSE_FINDINGS.md`, `CACHE_OPTIMIZATION_DESIGN.md`, `DEFAULT_PROMPT_V2.md` |
| Does the actual Go candidate produce the simulated layout? | `CACHE_REGRESSION_TESTS.md`, `r5_projection_test.gotxt`; 103 immutable-state comparisons, no inference |
| How much can it save? | `CACHE_COST_ANALYSIS.md`: 93/99 -> 99/99 extensions; 247,066 fewer non-reused reference tokens on the same trajectory. Actual savings, paid cache hit, quality and bill unmeasured. |

## Historical integrity

Verified all **308/308** original formal-manifest entries in place by read-only `shasum -a 256 -c --quiet SHA256SUMS`; original manifest SHA-256 `bbe7120938d17682b353b2dbe17ae6580a83cb2552cee6dd03956ec3d51c911d`. Verified 103 request and 103 response blobs by length and SHA. Per-request redacted ledger SHA-256 `6427779cfda6272505ae5653ad82b778a075ba3f067266f400554d1f067fb244`. No new trial, model request, change to keys, Sub2API, official verifier, reward, task, routing or historical accounting. No push, merge, tag or release.

## Self-verification

The scripted trace, focused Go tests, agent race check, `go build ./...`, `go vet ./...`, and the final 103-request projection overlay passed. The default `go test -count=1 ./...` did **not** return success: the `runtime` package hit Go's cumulative 10-minute package alarm at 600.638s. The test named on the final stack had run for 2s, not 10 minutes, and passed in isolation. The other packages returned success or had no tests. Do not translate that stack into a diagnosis of a hanging test.

**Final package gate cleared:** `go test -count=1 -timeout=25m ./runtime` on frozen fix `f5f2443` finished successfully, `ok .../runtime 830.469s`, exit 0. No tests skipped, production timeout changed, or additional model requests made to clear this gate. All packages are covered across the two commands; the default-timeout whole-tree invocation itself remains recorded as a timeout.

The report directory's `SHA256SUMS` covers the reports, analysis programs, redacted measurements, overlay and changed source/tests; verify in this directory with `shasum -a 256 -c SHA256SUMS`. Frozen source blobs and the separately pinned public tokenizer are intentionally not copied into Core.

## Independent review checklist

1. Start from the fix commit and frozen baseline. Compare the two request IDs around Configure #35; inspect hashes and state refs, not private contents. Check the other five resets and the 93 control pairs.
2. Check receipt admission against strict identity, superseded/missing/refused and user-authored notes. Verify fallback for compact/repair/eviction and authority changes; no state/echo/lineage loss in fallback. Review actual cost/window accounting.
3. Reproduce the tokenizer measurement and Go overlay using the commands in `CACHE_REGRESSION_TESTS.md`. Keep local unit-test outcome, independent review, public-format simulation and real cache-read outcome as four distinct facts.
4. Consider the salience trade-off: exact information in a long tool receipt need not be used by a model like a front-loaded summary. Only a separately authorized, controlled new experiment can settle that or claim actual 92% / better task success. Do not rerun formal R5.
