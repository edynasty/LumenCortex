# D5_F4_R2 — Owner Evidence Acceptance & Publication Record

- **Date:** 2026-12-10
- **Authorization Authority:** Owner
- **Independent Adjudication Basis:** `D5_F4_R2_NEON_TARGETED_ENGINEERING_FINAL_PASS` (Gemini 4 Neon High, `effort: high`)
- **Final Publication Branch:** `fix/core-d5-f4-r2-final-test-astra-20261210`

---

## 1. Explicit Owner Acceptance Decision

Based on the final independent Neon adjudication (`D5_F4_R2_NEON_TARGETED_ENGINEERING_FINAL_PASS`), the Owner explicitly accepts verified cumulative evidence carry-forward and closes targeted D5_F4_R2 engineering remediation:

- **`SUFFICIENT_12_OF_12_VIA_VERIFIED_CARRY_FORWARD`** — Accepted.
- **`ALL_FOUR_CLOSED`** (`NEON-F4R2-SUCC-01`, `NEON-F4R2-SUCC-02`, `NEON-F4R2-SUCC-03`, `NEON-F4R2-3P2-01`) — Accepted.
- **`PRESERVED_PASS_NO_REGRESSION`** (`ENG-01`, `ENG-03`, `ENG-04`, `ENG-06`, `ENG-07`, `ENG-08`) — Accepted.
- **`HOLD: ORIGINAL_MATRIX_INCOMPLETE`** — **Resolved** through explicit Owner acceptance of verified carry-forward from immutable production candidate `1d19e3df5edca8848ed7d62f520f52c92b1b14f8`.

---

## 2. Historical Fact Preservation (No Backfilling / No Rewriting)

`INCOMPLETE_SAME_ROUND_PROCEDURAL_GAP` is explicitly preserved verbatim as a permanent historical execution fact:

- On final test-only candidate `cac6b671d12e4ce31c1615b0c560662632e0c0d0`, Astra executed **10/12** mutants cleanly (`M4`, `P2T`, `P2S`, `P2D`, `P2O`, `P2E`, `NM-SUCC02-CONTRA`, `NM-SUCC02-BOUND-TRUE`, `NM-SUCC02-BOUND-LEQ`, `NM-SUCC03-RPC` -> `KILLED`), left **2/12** guard-disabling mutants (`NM-SUCC01-TRUST-REVERT`, `NM-SUCC01-SCOPE-REVERT`) as **`NOT_RUN`**, and left all **7/7** historical defect witnesses (`W1`–`W7`) as **`NOT_RUN`**.
- `NOT_RUN` is **never** rewritten as `KILLED`.
- It is **not** claimed that all 12 mutants were executed inside the final `cac6b671` round.
- Engineering sufficiency (`12/12` cumulative kills + `7/7` witness flips) is established exclusively because all **571** production `.go` files and **2,817** remaining tracked non-evidence paths—including the target production/test files for `NM-SUCC01-TRUST-REVERT` (`config/catalog_trust_transaction.go`, `config/catalog_three_p2_test.go` unchanged prefix `5498bfcf5c2138db7aa0952fe9dd9feac16763b18722d167aff93fc6730f4ba1`), `NM-SUCC01-SCOPE-REVERT` (`internal/mcp/catalog_scope_transaction.go`, `internal/mcp/catalog_three_p2_test.go`), and `W1`–`W7`—are cryptographically byte-identical between Neon-reviewed `1d19e3df` and `cac6b671`, and Neon independently completed unmodified `TestThreeP2ScopePendingObservation` (`13/13` Normal & Race) plus all 4 safe `settledMembership()` mutants (`P2O`, `NM-SUCC02-CONTRA`, `NM-SUCC02-BOUND-TRUE`, `NM-SUCC02-BOUND-LEQ`) directly on `cac6b671`.

---

## 3. Immutable Candidate & Sealed Evidence Chain

| Role | Commit SHA | Tree SHA | Notes |
|---|---|---|---|
| Prior published ancestor (`origin/fix/core-d5-f4-r2-neon-eng01-08-remediation-20261210`) | `0efc89da52f532e62cd2c9dd3bf0840e1fabec1a` | `9535038b3bd9f28e3ce26376ca19ef99e7fa6dfe` | Untouched remote ancestor |
| Previously Neon-reviewed production candidate | `1d19e3df5edca8848ed7d62f520f52c92b1b14f8` | `3f79b8947c2be69006ac83fbe52991a2aba4b1ef` | Production bytes frozen; source of carried-forward `12/12` & `W1`–`W7` checks |
| Prior Astra evidence-only child | `86d680654cdbf2c65494317422f837f59d71974a` | `c595c8818cc0433008bbf1686e3f1bc75688c02a` | Untouched (64/64 dual packages) |
| **Final test-only candidate** | `cac6b671d12e4ce31c1615b0c560662632e0c0d0` | `0a0b13ec9619017da4f94e1c250c7ffad964302a` | Single test-function delta in `config/catalog_three_p2_test.go:188-344` (`TEST_ONLY.patch` SHA-256 `e2580fa546ba69dcf63d06b6d6cd43dfcdc38ba37504d22212e484484bcf58ea`) |
| **Final Astra evidence-only child** | `cc7a4c5797a5b865c7b50bf5923e5677d48a2dfb` | `8afecb07efadd44ca47e541fb24286677a71f35a` | Untouched (`68/68` dual manifests, `SHA256SUMS` `a6a5d6b119ca99761ddc67bb0b50d9111453411745b0a312a95768eda51b96e3`) |

Referenced sealed evidence packages verified intact:
- `bench/evidence/core-d5-f4-r2-final-test-neon-adjudication-20261210/` (and governed mirror `docs/reviews/core/d5-f4-r2-final-test-neon-adjudication-20261210/`): `16/16` OK (`SHA256SUMS` SHA-256 `567b319161d78af4289d4ea80f32c3118e9c505e34badf994bda33a7b3d2d2a6`).
- `bench/evidence/core-d5-f4-r2-three-p2-neon-review-20261210/` (and mirror): `35/35` OK (`SHA256SUMS` SHA-256 `b66c04b82ede9070974d07f0f95a5d93bf082f9101a910bfb0e53984de1e227e`).
- `bench/evidence/core-d5-f4-r2-eng01-08-neon-targeted-review-20261210/` (and mirror): `40/40` OK (`SHA256SUMS` SHA-256 `b50f5a77c93141bfaccc1c6a39db58457dbfb53bc2dba01ed1f3f8ce44df4812`).
- `bench/evidence/core-d5-f4-r2-final-test-astra-20261210-freeze-receipt/`: `2/2` OK (`SHA256SUMS` SHA-256 `fdc891e50569fd929ce9f75a82d0b4591eb82cd1474e6cc20597eb45a59c7319`).

---

## 4. Preserved Remaining Gates (Blocking Deployment / Integration)

This acceptance closes **targeted D5_F4_R2 engineering remediation only**. The following gates remain strictly preserved and open:

- **`RUNTIME_REGRESSION_UNRESOLVED`** (`runtimeCausality`: `BASELINE_FAILURE_SUPPORTED_BY_EVIDENCE`) — handed off separately under `bench/evidence/core-runtime-remediation-handoff-20261210/`.
- **`D5_F4_R2_DEPLOYMENT_ADMISSION_BLOCKED`**
- **`HP2_NOT_INTEGRATED`** (frozen anchor `604db79988d06eabe055a69958cd40dfa9d00e5a`, tree `fdf71709cc61e1772760ddf23b9df0ed6130bb3c`)
- **`Full Repository Normal/Race`**: `NOT_RUN`
- **`Hosted CI`**: `NOT_RUN`
- **`Native Linux`**: `NOT_RUN`
- **`Native Windows`**: `NOT_RUN`
- **`main` merge & release**: `NOT_AUTHORIZED` (`main` untouched at `955e3f2a5cdd25088c7660c09d31521c3739d421`)
