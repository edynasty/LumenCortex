# D5_F4_R2 — Evidence Carry-Forward & Completeness Adjudication

## 1. Question Addressed

On frozen final test-only candidate `cac6b671d12e4ce31c1615b0c560662632e0c0d0` (tree `0a0b13ec9619017da4f94e1c250c7ffad964302a`), Astra executed **10/12** mutants cleanly (`KILLED`), left **2/12** mutants (`NM-SUCC01-TRUST-REVERT`, `NM-SUCC01-SCOPE-REVERT`) as `NOT_RUN`, and did not replay the **7/7** historical defect witnesses (`W1`–`W7`). This document records Gemini 4 Neon High's formal adjudication distinguishing:

1. Current-round execution completeness.
2. Cumulative engineering evidence sufficiency.
3. Compliance with same-round procedural requirements.

---

## 2. Cryptographic Identity Proof for Carry-Forward

Comparing `1d19e3df5edca8848ed7d62f520f52c92b1b14f8` (previously audited by Neon) against `cac6b671d12e4ce31c1615b0c560662632e0c0d0`:

- Non-evidence diff (`git diff --name-status 1d19e3df..cac6b671 -- . ':!bench/evidence/' ':!docs/reviews/core/'`) contains **one single file**: `config/catalog_three_p2_test.go`.
- All **2,817** remaining tracked non-evidence files (including all **571** production `.go` files) are **byte-identical** (`git ls-tree` diff empty).
- Specifically, every artifact exercised by the carried-forward checks has verified identical SHA-256 across `1d19e3df` and `cac6b671`:
  - `config/catalog_trust_transaction.go`: `786e02c6754c0d30fd38983fe2a4b11ceb3162ec94eec124223edfadf62491bc`
  - `config/catalog_participant.go`: `7636dca849626526d834a33e50649e61e32ee34ce394206b616b11b98e7b4ce2`
  - `internal/mcp/catalog_scope_transaction.go`: `8b490003a9f5776ac9457e91fc2beee06f7282008ba23270878fc73c7ea3e868`
  - `internal/mcp/catalog_scope_writer.go`: `4aba0c8ffa214e31299770703da3ee3133e458d7203b14253deb6281723d38aa`
  - `internal/safefs/catalog_retry.go`: `4200a71c37bfaeb98c1ee4ae00e308d2ad8344ae11c755f6b9f984dd16c99f28`
  - `internal/mcp/catalog_three_p2_test.go`: `90fdfc0a480983fc0b9e3fedca63b73693f89d0faa668f6a363d94e1552fe52e`
  - `internal/daemon/catalog_three_p2_test.go`: `718b97bf6a43c28d13a85fe317475ee893ec1a3027cf22ff768327bb564cb22c`
  - `runtime/catalog_eng_remediation_test.go`: `f9241bebf070a1a3171c1fc0652427b661ce87b7f9a2c5908e4e85847507791d`
  - Prefix & suffix of `config/catalog_three_p2_test.go` outside `TestThreeP2SettledMembership`: `5498bfcf5c2138db7aa0952fe9dd9feac16763b18722d167aff93fc6730f4ba1` and `d9df0283490677196a3f94beaa23990328e3336f55adaa3f14b2c2369256ac3a`.
- Both sealed Neon prior review manifests (`35/35` on `1d19e3df` and `40/40` on `1b43f0fd`) verify 100% intact.

---

## 3. Separate Adjudications

### Conclusion 1 — Current-Round Execution Completeness (`INCOMPLETE`)
- Astra's `cac6b671` round ran and killed **10/12** mutants cleanly (`M4`, `P2T`, `P2S`, `P2D`, `P2O`, `P2E`, `NM-SUCC02-CONTRA`, `NM-SUCC02-BOUND-TRUE`, `NM-SUCC02-BOUND-LEQ`, `NM-SUCC03-RPC`).
- Astra left **NM-SUCC01-TRUST-REVERT**, **NM-SUCC01-SCOPE-REVERT**, and all **7** historical witness replays (`W1`–`W7`) as **`NOT_RUN`**. Those `NOT_RUN` items are **not** misrepresented as newly executed kills or fresh witness runs.
- Astra's two optional 45-second outer-timeout runs of `TestThreeP2ScopePendingObservation` are recorded as incomplete timeouts; Neon independently executed unmodified `TestThreeP2ScopePendingObservation` in full Normal (`20.749s`, `13/13` events, `rc=0`) and Race (`22.837s`, `13/13` events, `rc=0`) modes cleanly on `cac6b671`.

### Conclusion 2 — Cumulative Mutation & Witness Evidence Sufficiency (`SUFFICIENT`)
- **Carried forward safely:**
  - `NM-SUCC01-TRUST-REVERT` -> depends strictly on `config/catalog_trust_transaction.go` (`config/catalog_three_p2_test.go` prefix unchanged, `TestThreeP2TrustPendingObservation` passes inside unfiltered `./config` `141/141`).
  - `NM-SUCC01-SCOPE-REVERT` -> depends strictly on `internal/mcp/catalog_scope_transaction.go` and `internal/mcp/catalog_three_p2_test.go` (both byte-identical, `TestThreeP2ScopePendingObservation` independently passes `13/13` Normal & Race on `cac6b671`).
  - Historical witnesses `W1`–`W7` -> exercise unmodified production binaries (`config`, `internal/mcp`, `internal/daemon`, `runtime`), where 100% of production Go files are byte-identical to `1d19e3df` where all `7/7` witnesses flipped at `rc=1` (`19_old_bug_witnesses_flipped.log`).
- **Freshly executed on `cac6b671`:** All four `settledMembership()` mutants whose applicable test *did* change (`P2O`, `NM-SUCC02-CONTRA`, `NM-SUCC02-BOUND-TRUE`, `NM-SUCC02-BOUND-LEQ`) were freshly re-executed by both Astra and Neon and cleanly **KILLED** at the exact expected assertions.
- Therefore, **cumulative evidence satisfies 12/12 mutant behavioral kills and 7/7 defect witness flips** for engineering closure (`D5_F4_R2_NEON_TARGETED_ENGINEERING_FINAL_PASS`).

### Conclusion 3 — Compliance with Same-Round Validation Procedures (`PROCEDURAL_GAP_NO_TECHNICAL_BLOCKER`)
- If governance requires literally zero `NOT_RUN` entries inside the same commit round's `MUTATION_MATRIX.json` / `OLD_WITNESSES.json` (which caused Astra's automated `LOCAL_FREEZE_RECEIPT.json` gate to stamp `HOLD: ORIGINAL_MATRIX_INCOMPLETE`), that procedural requirement remains formally unmet in the `cac6b671` round.
- **Assessment:** This is strictly a **procedural governance question**, **not** an engineering defect and **not** a reason to hold `NEON-F4R2-3P2-01` or production code open. Owner / GPT-6.2 Sol can close the procedural gap by formally accepting verified carry-forward from `1d19e3df` with zero source modifications.
