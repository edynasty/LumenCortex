# Three different questions, three different denominators

## 1. Measured R5

4,468,489 input, 3,817,600 known cached, 638,819 known uncached, 12,070 cache-unknown input, 130,075 output. Upper bound on uncached: 650,889. Reported hit **85.67%**; conservative **85.43%**. Mean prompt per **model request**: 43,383.39; mean cumulative prompt per **Harbor trial attempt**: 1,117,122.25 (4 attempts, 103 requests). These are different metrics.

Frozen off-peak catalog reference (USD per million: hit 0.003, miss 0.15, output 0.60): `$0.187131150` upper bound, retaining official per-trial references `$0.049725660 / $0.038513106 / $0.058352766 / $0.040539618` for Configure / PyTorch / Raman / Sanitize. Formula `(cached*.003 + uncached*.15 + output*.60)/1e6`. **Actual bill UNKNOWN**. Changing cache coverage or pretending the two unknowns are cache hits is not an optimization.

## 2. Offline fixed-trajectory reference simulation

Start from each historical wire request; no new completions. Use the published V4.1 Flash 1017 `encoding.py` and pinned tokenizer (`audit.py` checks both digests). Pass the visible OpenAI-style message sequence, place the same tool list on the system message as in the publisher's reference formatter, choose `thinking_mode="chat"` and **exclude private provider echo**. Never decode it and do not invent missing server instructions. Compute the exact longest prefix of tokenizer IDs with the immediately preceding request of that same trial. First request counts as cold; no cross-trial cache, eviction, output-end persistence, inferred billing blocks or server warmup in this estimator. Apply the identical procedure to the candidate. Tokenization is exact *for these reference strings*, not the production server strings.

| Reference-only quantity | Frozen layout | Candidate layout | Difference |
|---|---:|---:|---:|
| Total input | 3,250,327 | 3,250,301 | -26 |
| Theoretically reusable adjacent-prefix tokens | 2,793,757 | 3,040,797 | +247,040 |
| Non-reused input tokens | 456,570 | 209,504 | **-247,066** |
| Token-weighted reusable fraction | 85.95% | **93.55%** | **+7.60 pp** |
| Mean prompt / model request | 31,556.57 | 31,556.32 | -0.25 |
| Mean cumulative prompt / trial attempt | 812,581.75 | 812,575.25 | -6.50 |
| Adjacent requests preserving *all* prior messages | 93/99 | **99/99** | +6 |
| Aggregate count of identical leading messages across the 99 pairs | 2,954 | 3,300 | +346 |
| Illustrative catalog cost, holding R5 output fixed | $0.154911771 | $0.118592991 | -$0.036318780 |

| Trial | Reference-only before -> after reusable fraction | Non-reused input avoided | Total input before -> after |
|---|---:|---:|---:|
| Configure | 87.14% -> 94.93% | 63,413 | 813,783 -> 813,461 |
| PyTorch | 84.57% -> 94.15% | 74,436 | 776,877 -> 776,800 |
| Raman | 85.94% -> 92.41% | 42,305 | 654,248 -> 654,425 |
| Sanitize | 86.07% -> 92.73% | 66,912 | 1,005,419 -> 1,005,615 |

The fixed locator adds 29 reference prompt tokens on each initial request, and empty-note requests predominate (87/103). The improvement is **reuse**, not a material reduction in total prompt size. Two trials actually get longer. Configure #35's reference LCP is 5,677 -> 40,716 (local input 41,508 -> 41,226); this is **not** a claim of 40,716 paid cache-read tokens. Per-attempt input, reference LCP and state-token costs are in `requests.jsonl`.

### Sensitivity on the observed token scale (not a second experiment)

On unchanged R5 extensions, `floor(previous input / 128)*128` matches the actual read 93/93. Simply applying that pattern to the six baseline resets would give 386,688 reads instead of 24,576, a **362,112-token opportunity**, not a guarantee. To include the wording's cost, set each modeled input to historical input plus its reference-format input delta; use the prior modeled input rounded down to 128 at all 99 extensions. Keep first-request reads as reported, treating the same two absent fields conservatively. Result: 4,468,463 input, 4,181,120 hypothetical reads, 287,343 hypothetical misses (363,546 below the conservative baseline), 93.57% conservative, $0.133689810 illustrative upper-bound reference at fixed output. This is an **optimistic conditional scenario**, not a fitted provider model or an error bar for the 247,066 estimate. A changed prefix may start cold and a changed prompt may change the trajectory.

## 3. What remains a live question

No new model requests are authorized or needed for this delivery. Future validation requires separate Owner approval and fresh job IDs. Compare the frozen baseline and candidate on matched tasks, model/endpoint and provider conditions, independent sessions, stable tool/profile/permissions, verifier/timeouts, and documented cache warmth/order. Measure request-level field coverage and both weighted hit rates, input/uncached tokens per request and per completed trial, output, request count, wall time, task success and actual tool correctness (in particular note replacement/reuse and delivery checks). Observe billed cost only if an attributable billing record exists. Never modify or rerun the frozen formal R5 as part of this change. Independent code review is not a live performance or task-quality verdict.
