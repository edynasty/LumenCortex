# R5 | observed, not simulated

Core `185b7d91e2c760ebac537df20aac8a3b2c6ac920`; Harness `9eebfdd2462548fd1b12c7995d723afd5cdcdb68`. Rehashed the frozen Linux binary: `071b62828324874137a9fec318718c9fa4e9eec24b3b3269a6655c558d39957a`. Job `540868e3-5238-4227-a38c-23ed9bb7f701`. No new inference or trial. The configured route permits a combo, but the Owner confirms one provider served the 103 requests; its identity is not disclosed in the traces. No routing investigation or change.

| Trial | Requests with cache / total | Input | Known cached | Reported hit | Conservative hit | Output |
|---|---:|---:|---:|---:|---:|---:|
| Configure | 35/35 | 1,289,462 | 1,128,320 | 87.50% | 87.50% | 36,949 |
| PyTorch | 27/27 | 938,587 | 788,352 | 83.99% | 83.99% | 22,688 |
| Raman | 20/21 | 1,122,797 | 950,272 | 85.09% | 84.63% | 49,372 |
| Sanitize | 19/20 | 1,117,643 | 950,656 | 85.52% | 85.06% | 21,066 |
| **Cohort** | **101/103** | **4,468,489** | **3,817,600** | **85.67%** | **85.43%** | **130,075** |

Reported is `3,817,600 / 4,456,419`; conservative is `3,817,600 / 4,468,489`. Misses on the reported subset: 638,819. Raman #1 (6,027) and Sanitize #1 (6,043) have no cache field in the terminal SSE usage itself, not a dropped Core join. Thus **650,889 is an upper bound**, not exactly measured misses. Never count cached input twice. Total observed input + output = 4,598,564. Actual charge UNKNOWN.

| Disjoint class | Requests | Input | Known cached | Uncached incl. unknown as miss |
|---|---:|---:|---:|---:|
| First in session | 4 | 23,972 | 8,192 | 15,780 |
| Adjacent request strictly extended in messages | 93 | 4,050,686 | 3,784,832 | 265,854 |
| Existing Task State prefix changed | 6 | 393,831 | 24,576 | 369,255 |

The six include genuinely new suffixes: not all 369,255 misses are recoverable. Even perfect stability cannot cache unseen tool output by merely reordering a prompt. The 93 extensions alone achieved 93.44%. This decomposes R5, not a causal ranking of other harnesses.

## Chain of custody

- Formal results: workspace `bench/evidence/tb2-main-b21049c-r5-20261124/`. Trial data: `bench/evidence/cognitive-core-v1-tb2-minimal-formal-20261123/` (`$C`).
- `$C/execution/trace/<trial>/attempts/*.json` -> `request_ref`/`response_ref` content-addressed blobs. Verified size and SHA-256 of all 206. Complete request bodies exist; retained measurements are hashes/metadata, not copies.
- Join admission `request_end` and `$C/jobs/<cohort>/<trial>/agent/MODEL_USAGE_LEDGER.jsonl` by proxy request ID. Validate session/trial, status, model, client/response IDs, response SHA and final SSE usage. HTTP client, gateway and Core IDs are separate namespaces.
- Within a trial sort on trace start, assert non-overlap. Match the *adjacent ordered* SQLite main envelope and `llm.request` event by step/session/attempt, message count and contiguous first/last seq. This is not an equality join of Core-generated and proxy IDs. Immutable read-only SQLite, only with empty/absent WAL.
- Frozen official cohort cost and token totals agree. Harbor's partially populated top-level cache total is not the 103-request numerator. No changes to historic results, task, verifier, grades, key or gateway.
