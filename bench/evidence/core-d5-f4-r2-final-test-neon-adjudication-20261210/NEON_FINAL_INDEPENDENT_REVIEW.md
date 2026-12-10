# D5_F4_R2 — Neon Final Independent Engineering Adjudication

- **Independent Reviewer:** Gemini 4 Neon High (`effort: high`)
- **Review Mode:** Bounded, strictly read-only final closure review and cumulative adjudication
- **Date:** 2026-12-10
- **Environment:** `go1.26.5 darwin/arm64` (`Darwin 27.0.0 RELEASE_ARM64_T6000 arm64`), offline (`GOPROXY=off`, `GOWORK=off`, `GOTOOLCHAIN=local`), clean export of exact candidate into ephemeral `/tmp/lc-neon-final-src` (removed after verification)

---

## 1. Exact Candidate & Baseline Identities Verified

| Artifact / Revision | Commit SHA | Tree SHA | Parent SHA | Role / Status |
|---|---|---|---|---|
| Previously Neon-reviewed production candidate | `1d19e3df5edca8848ed7d62f520f52c92b1b14f8` | `3f79b8947c2be69006ac83fbe52991a2aba4b1ef` | `0efc89da52f532e62cd2c9dd3bf0840e1fabec1a` | Prior Neon review sealed (`REVISE_REQUIRED` solely on `NEON-F4R2-3P2-01`) |
| Prior Astra evidence-only child | `86d680654cdbf2c65494317422f837f59d71974a` | `c595c8818cc0433008bbf1686e3f1bc75688c02a` | `1d19e3df5edca8848ed7d62f520f52c92b1b14f8` | Sealed prior evidence (130 files = dual 64-entry packages) |
| **Final test-only candidate (reviewed target)** | `cac6b671d12e4ce31c1615b0c560662632e0c0d0` | `0a0b13ec9619017da4f94e1c250c7ffad964302a` | `86d680654cdbf2c65494317422f837f59d71974a` | Local branch `fix/core-d5-f4-r2-final-test-astra-20261210` (unpushed, HOLD) |
| **Final evidence-only child** | `cc7a4c5797a5b865c7b50bf5923e5677d48a2dfb` | `8afecb07efadd44ca47e541fb24286677a71f35a` | `cac6b671d12e4ce31c1615b0c560662632e0c0d0` | 0 non-evidence changes; 68/68 dual manifests (`a6a5d6b119ca99761ddc67bb0b50d9111453411745b0a312a95768eda51b96e3`) |

---

## 2. Production Immutability & Evidence Manifest Verification

Independently verified against local Git objects and sealed manifests (`raw_logs/08_immutability_and_manifests.log`):

1. **Zero production code changes:** Excluding `bench/evidence/` and `docs/reviews/core/`, `git diff --name-status 1d19e3df..cac6b671` reports **strictly one path**: `M config/catalog_three_p2_test.go`. Comparing `git ls-tree -r` across all remaining **2,817** non-evidence tracked paths (including all **571** production `.go` files) yields exit code `0` (byte-for-byte identical mode/type/blob identity).
2. **Exact test-only delta:** `git diff --full-index 86d68065..cac6b671` (`+149/-48` lines) matches `TEST_ONLY.patch` SHA-256 `e2580fa546ba69dcf63d06b6d6cd43dfcdc38ba37504d22212e484484bcf58ea`, modifying **only** `func TestThreeP2SettledMembership(t *testing.T)` (`config/catalog_three_p2_test.go:188-344`). No unrelated tests or existing assertions were modified or weakened.
3. **Pure evidence-only final child:** `git diff --name-status cac6b671..cc7a4c57` excluding `bench/evidence/` and `docs/reviews/core/` is empty (`0` paths).
4. **All manifests verified intact:**
   - Astra final evidence canonical & mirror: `68/68` OK (`diff -ru` = 0; manifest SHA-256 `a6a5d6b119ca99761ddc67bb0b50d9111453411745b0a312a95768eda51b96e3`).
   - Astra freeze receipt (`bench/evidence/core-d5-f4-r2-final-test-astra-20261210-freeze-receipt/`): `2/2` OK.
   - Prior Neon `three-p2` review canonical & mirror: `35/35` OK (`b66c04b82ede9070974d07f0f95a5d93bf082f9101a910bfb0e53984de1e227e`).
   - Prior Neon `eng01-08` review canonical & mirror: `40/40` OK (`b50f5a77c93141bfaccc1c6a39db58457dbfb53bc2dba01ed1f3f8ce44df4812`).
   - All Astra `REGRESSION_RESULTS.json` (8/8 JSONL streams), `MUTATION_MATRIX.json` (10/10 JSONL streams), and `BASELINE_CANDIDATE_COMPARISON.json` (4/4 JSONL streams) raw SHA-256 hashes and pass/fail/run/skip counts match raw JSONL streams exactly.

---

## 3. Verification & Closure of `NEON-F4R2-3P2-01`

Inspected `config/catalog_three_p2_test.go:188-344` line by line and ran independent Go/mutation checks on exact commit `cac6b671`:

- **Fixture isolation & state construction:** Filesystem subtests (`exact-and-unrelated-disappearance`, `inode-replaced-untracked`) each use a fresh `setup(t)` instance with independent `t.TempDir()`, `t.Cleanup` verifying journal (`trust.v2`) and config document bytes are unchanged after read-only recovery (`L211-L220`). All five synthetic boundary subtests (`L293-L343`) construct independent `trustTable` and `membershipObservation` objects with zero mutable state carried over from `contradictory-live-row`.
- **No premature rejection through unrelated predicates:** Both `inode-replaced-untracked` (`L274-L280`) and the synthetic boundary table (`L331-L338`) explicitly assert `obs.prior(...)` returns `!exact` and verify all non-under-test row/live invariants (`tab.witness(live, tc.liveMember)` and `len(tab.rows) == 1+tc.unseen`) before calling `obs.settledMembership(tab)`.
- **All required cases verified passing (Normal & Race, zero skips, `01..04_*.log`):**
  - `exact-and-unrelated-disappearance`: valid settled acceptance + recovery when `untracked` and `b` vanish sequentially.
  - `inode-replaced-untracked`: parks `untracked` at `untracked-parked`, creates distinct inode at `untracked`, proves `len(obs.missing) == 0`, proves both `obs.settledMembership(tab) == false` (`L283`) and end-to-end `j.recover(...)` returns `errTrustUnknown` (`L285-L287`).
  - `zero-missing-one-unseen` (`1, 0, true -> false`), `below-one-of-two` (`1, 2, true -> true`), `equal-one-of-one` (`1, 1, true -> false`), `above-two-of-one` (`2, 1, true -> false`), `contradictory-live-row` (`0, 1, false -> false`, with spare missing capacity `missing=1 > unseen=0` proving live contradiction check independently).
- **Independent Neon regression & positive scope control runs (`raw_logs/00..06_*.log`):**
  - `gofmt -l config/catalog_three_p2_test.go`: empty, `rc=0`; `go vet ./config`: `rc=0`.
  - Focused `^TestThreeP2SettledMembership$`: **8/8** PASS in Normal (`0.965s`) and Race (`1.685s`), `0` skips.
  - Unfiltered `./config`: **102 top-level / 141 total PASS** in Normal (`4.490s`) and Race (`5.936s`), `0` skips.
  - Independent completion of Astra's timed-out unmodified positive scope control (`^TestThreeP2ScopePendingObservation$` in `./internal/mcp`): **1 top-level / 13 total PASS** in Normal (`20.749s`) and Race (`22.837s`), `0` skips.
- **Independent Neon safe mutation kills (`raw_logs/07_safe_mutations.json`):**
  - `P2O`: **KILLED** (`rc=1`, `5` pass, failed leaves: `exact-and-unrelated-disappearance`, `below-one-of-two`).
  - `NM-SUCC02-CONTRA`: **KILLED** (`rc=1`, `6` pass, failed leaf: `contradictory-live-row`).
  - `NM-SUCC02-BOUND-TRUE`: **KILLED** (`rc=1`, `136` pass, **4 expected failed leaves**: `inode-replaced-untracked`, `zero-missing-one-unseen`, `equal-one-of-one`, `above-two-of-one`).
  - `NM-SUCC02-BOUND-LEQ`: **KILLED** (`rc=1`, `138` pass, **2 expected failed leaves**: `inode-replaced-untracked`, `equal-one-of-one`).
- **Disposition:** **`NEON-F4R2-3P2-01` is CONCLUSIVELY CLOSED.**

---

## 4. Cumulative Mutation & Witness Adjudication Summary

*(Full per-mutant schema in `CUMULATIVE_MUTATION_MATRIX.json` and detailed proof in `EVIDENCE_CARRY_FORWARD_DECISION.md`.)*

1. **Current-round execution completeness (`cac6b671`):**
   - Astra executed **10/12** mutants (`M4`, `P2T`, `P2S`, `P2D`, `P2O`, `P2E`, `NM-SUCC02-CONTRA`, `NM-SUCC02-BOUND-TRUE`, `NM-SUCC02-BOUND-LEQ`, `NM-SUCC03-RPC` -> all `KILLED`) and left **2/12** (`NM-SUCC01-TRUST-REVERT`, `NM-SUCC01-SCOPE-REVERT`) as `NOT_RUN`, plus **0/7** fresh historical witness (`W1`–`W7`) replays (`NOT_RUN`), and **2** optional supplemental 45s scope timeouts (positive control independently completed by Neon in Normal & Race).
   - Neon safely re-verified the **4** `settledMembership()` mutants directly (`P2O`, `NM-SUCC02-CONTRA`, `NM-SUCC02-BOUND-TRUE`, `NM-SUCC02-BOUND-LEQ` -> `4/4` `KILLED`), audited Astra's raw JSONL streams for all **10/10** current `KILLED` mutants, and did **not** re-run the guard-disabling pending-state mutants or historical witnesses.
2. **Cumulative mutation & witness evidence sufficiency:**
   - **12/12 mutants KILLED (and 7/7 historical witnesses verified flipped)** under strict byte-identical carry-forward: both omitted mutants (`NM-SUCC01-TRUST-REVERT` and `NM-SUCC01-SCOPE-REVERT`) mutate `config/catalog_trust_transaction.go` (`786e02c6...`) and `internal/mcp/catalog_scope_transaction.go` (`8b490003...`) and rely strictly on `TestThreeP2TrustPendingObservation` (lines `1..186` of `config/catalog_three_p2_test.go`, byte-identical per `unchangedPrefixSHA256 = 5498bfcf...`) and `TestThreeP2ScopePendingObservation` (`internal/mcp/catalog_three_p2_test.go`, blob `90fdfc0a...`). Likewise, all 7 historical defect witnesses `W1`–`W7` exercise unmodified production code across `1d19e3df` == `cac6b671`. Cumulative engineering evidence is **SUFFICIENT**.
3. **Same-round validation compliance:**
   - **Procedural gap acknowledged explicitly:** Strictly defined, Astra's same-round execution on `cac6b671` is `10_KILLED_2_NOT_RUN` (plus `0/7` fresh historical witness replays), reflected by `HOLD: ORIGINAL_MATRIX_INCOMPLETE` in `LOCAL_FREEZE_RECEIPT.json`. Because `1d19e3df..cac6b671` modified **only** `TestThreeP2SettledMembership` while leaving every production file and every SUCC-01/SUCC-03 test byte-identical, no technical engineering uncertainty remains; formal closure rests on accepting sealed carry-forward evidence from `1d19e3df` (no code rework needed; Owner/Planner procedural acceptance noted separately).

---

## 5. Final Finding Closure

| Finding | Final Verdict | Basis |
|---|---|---|
| `NEON-F4R2-SUCC-01` | **CLOSED** | Production immutable since Neon review on `1d19e3df`; Astra `P2T/P2S/P2D` KILLED on `cac6b671`; Neon completed `TestThreeP2ScopePendingObservation` Normal/Race (`13/13`); `NM-SUCC01-TRUST-REVERT` & `NM-SUCC01-SCOPE-REVERT` carried forward on byte-identical prod & test code. |
| `NEON-F4R2-SUCC-02` | **CLOSED** | Production immutable & sound on `1d19e3df`; test-validity blocker `NEON-F4R2-3P2-01` fixed in `cac6b671`; `P2O`, `NM-SUCC02-CONTRA`, `NM-SUCC02-BOUND-TRUE` (4 leaves), `NM-SUCC02-BOUND-LEQ` (2 leaves) all KILLED; focused (8/8) & unfiltered `./config` (141/141) PASS Normal/Race. |
| `NEON-F4R2-SUCC-03` | **CLOSED** | Production & daemon RPC test immutable since Neon review on `1d19e3df`; `P2E` & `NM-SUCC03-RPC` KILLED on `cac6b671`; `./config` Normal/Race & `TestThreeP2MembershipRPC` PASS. |
| `NEON-F4R2-3P2-01` | **CLOSED** | Rewritten `TestThreeP2SettledMembership` eliminates shared mutable leak, covers all 11 boundary/isolation checks, passes Normal & Race (8/8 focused, 141/141 `./config`), and kills all 4 `settledMembership()` mutants. |
| `ENG-01/03/04/06/07/08` | **PRESERVED (PASS_NO_REGRESSION)** | Zero edits to any production code or unrelated tests since `1d19e3df`; `M4` KILLED on `cac6b671`; prior Neon review verdicts preserved intact. |

No new blocking findings were discovered. Previously recorded non-blocking P3 / informational observations (`Obs-T1`, `Obs-T2`, `Obs-P3-1`, `Obs-E1`) remain preserved and non-blocking.

---

## 6. Preserved Unrelated Gates

- **Runtime gate:** `RUNTIME_REGRESSION_UNRESOLVED` (`runtimeCausality`: `BASELINE_FAILURE_SUPPORTED_BY_EVIDENCE`; zero runtime/session edits).
- **Deployment admission:** `D5_F4_R2_DEPLOYMENT_ADMISSION_BLOCKED`.
- **HP2 integration:** `NOT_INTEGRATED` (anchor `604db79988d06eabe055a69958cd40dfa9d00e5a` untouched).
- **Unexecuted gates (kept strictly `NOT_RUN` / `NOT_ATTEMPTED`):** `Full Repository Normal/Race` = `NOT_RUN`, `Hosted CI` = `NOT_RUN`, `Native Linux` = `NOT_RUN`, `Native Windows` = `NOT_RUN`, `Remote publication` = `NOT_ATTEMPTED_LOCAL_ONLY` (branch remains local-only on HOLD).

---

## 7. Eight Separate Conclusions & Final Targeted Engineering Verdict

1. **Production correctness:** **`PASS`** (byte-identical to reviewed `1d19e3df5edca8848ed7d62f520f52c92b1b14f8`).
2. **Final test-validity defect closure (`NEON-F4R2-3P2-01`):** **`CLOSED`**.
3. **Cumulative mutation evidence sufficiency:** **`SUFFICIENT_12_OF_12_VIA_VERIFIED_CARRY_FORWARD`** (`10/12` current `KILLED` + `2/12` verified carry-forward from `1d19e3df`, plus `7/7` verified witness carry-forward from `1d19e3df`).
4. **Same-round validation completeness:** **`INCOMPLETE_SAME_ROUND_PROCEDURAL_GAP`** (`10/12` current mutants + `2/12` `NOT_RUN` + `0/7` fresh witness replays; procedurally noted, zero technical blocker).
5. **Targeted engineering finding closure:** **`ALL_FOUR_CLOSED`** (`SUCC-01`, `SUCC-02`, `SUCC-03`, `3P2-01` all `CLOSED`; `ENG-01/03/04/06/07/08` preserved).
6. **Runtime gate:** **`RUNTIME_REGRESSION_UNRESOLVED`** (`BASELINE_FAILURE_SUPPORTED_BY_EVIDENCE`).
7. **Deployment admission:** **`D5_F4_R2_DEPLOYMENT_ADMISSION_BLOCKED`**.
8. **HP2 integration:** **`NOT_INTEGRATED`**.

### Authoritative Final Targeted Engineering Verdict

**`D5_F4_R2_NEON_TARGETED_ENGINEERING_FINAL_PASS`**

Targeted engineering scope for D5 F4-R2 (`SUCC-01`, `SUCC-02`, `SUCC-03`, and `NEON-F4R2-3P2-01`) is engineering-complete and independently closed on frozen commit `cac6b671d12e4ce31c1615b0c560662632e0c0d0` (tree `0a0b13ec9619017da4f94e1c250c7ffad964302a`). This verdict closes targeted D5 engineering remediation ONLY; it does NOT authorize remote push/merge, HP2 integration, Runtime sign-off, or Deployment Admission, and leaves the same-round `2/12` + `0/7` carry-forward procedural governance decision explicitly visible to the Owner/Planner.
