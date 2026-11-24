# Finding ledger

**R5-CACHE-01 | P2 | A: unstable prefix, caused by C: placement of mutable note state.** Owner: Devin, principal implementer. Affected baseline: Core `185b7d91e2c760ebac537df20aac8a3b2c6ac920`, `internal/agent/loop.go`, `internal/agent/send.go`, `internal/taskstate/render.go`, `internal/window/window.go`. Fix revision and test disposition: `IMPLEMENTATION_REPORT.md` / `CACHE_REGRESSION_TESTS.md`. Self-verified and independent approval are separate states.

- Trigger: record or replace an agent note in a full untrimmed transcript that already returns that exact note in a `note_write` receipt. The next render inserts the up-to-date Notes section near the front, before the old history.
- Reproduce: run `audit.py` per the test report; filter `requests.jsonl` on `change == "task_state"`. Trial/request IDs, snapshots, first differing UTF-8 offsets and cached counts resolve to the six rows in `R5_REQUEST_PREFIX_ANALYSIS.md`. The production projection replay checks the original and proposed state bytes by hash, not by quoting any private contents.
- Impact: 6/99 transitions, all 4,096 reads, including the last Configure request. These six account for 369,255 / 650,889 (56.73%) of conservative misses; their entire miss count is **not** avoidable. 93/99 transitions have no such defect. Not a measured cause of any task's pass or fail.
- Root cause: a valid current-state snapshot is serialized redundantly in front of an otherwise byte-identical history. Not timer churn, provider switching, map iteration, lost echo, default prompt length or a 35-tool schema reshuffle.
- Bounded correction: verify the latest visible typed receipts against every current durable note before replacing **only the duplicate notes representation** with a stable user-level locator. Fall back to canonical presentation if proof, budget or authority is insufficient.
- Expected improvement: six early message-level resets eliminated in fixed-trajectory replay; 247,066 fewer simulated uncached reference tokens. Actual provider improvement and model use of long-history receipts remain unverified. The compact reference adds a small cost in empty-note prompts and may reduce salience; do not trade away verification/task outcomes for cache percentage.

| Category | Disposition |
|---|---|
| A: system/instruction nondeterminism | Negative evidence: 1 system hash and parameter hash; no duplication of system layers. No fix. |
| B: tool schema instability | Negative evidence: 1 entire ordered wire array hash, 35 tools on all attempts. No fix. |
| C: transcript/window reconstruction | Negative for changed prior transcript rows or pruning. Positive only for the early duplicate state representation in R5-CACHE-01. |
| D: provider semantics | Cache-read quantization and best-effort persistence explain why byte LCP and billed read need not match. Exact reason for the server's choice of a 4,096 unit is unknown; not a runtime defect. |
| E: telemetry | Two missing cache fields are upstream absences, not a failed local extraction. The covered-only vs all-input denominator accounts for 0.23 percentage points (unrounded). No historical corrections or invented cache fields. |

Public widened TB2 figures (workspace `bench/public/PUBLIC_BASELINES.md` section 1.3): SpecPi 92.4%, Pi 92.8%, OpenCode/OMP 96.5%. Different attempts, task mix, route/conditions, context growth and cache accounting; not four R5 sessions replayed under each harness. We can explain the measured R5 discontinuity; we cannot assign the entire cross-harness difference to it.
