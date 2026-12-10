# Three P2 remediation: implementation and review handoff

**Purpose:** targeted independent engineering review, not an independent PASS, CI waiver, deployment or HP2 integration. Implementation model: `gpt-6.2-astra`, reasoning effort `max`, using direct CodeBridge operations only. No nested coding agents or paid model requests.

## Source and freeze

New source `1d19e3df5edca8848ed7d62f520f52c92b1b14f8`, tree `3f79b8947c2be69006ac83fbe52991a2aba4b1ef`, parent `0efc89da52f532e62cd2c9dd3bf0840e1fabec1a`. Published predecessor production `1b43f0fddbd523f3b04af8b571750784263cb7b8` / `172f628cccc67da22e3aa53d1818a0686de50821`; the parent of that production is `6bdbb4fdafa552aa0b973e593836f8907f95f8ff`. The prior evidence-only child is the parent of the new source, so earlier receipts remain in history. Only four production files plus three new Go test files changed. All changes in SOURCE.patch are derived from the actual Git objects; SHA-256 `afda0cb73cb008c001b90140444fbe8fefcf48b98cac28301db157faba300cdd`. No Runtime, retention, migration, evaluator, HP2, public RPC, SQLite or durable-format changes. The Engine integration fixture is evidence-only and never modifies the Runtime tree.

The dedicated review branch is `fix/core-d5-f4-r2-three-p2-astra-20261210`. The intended evidence-only child directly follows the source; its identity cannot appear in its own content. Verify the branch tip, parent's source/tree, zero non-evidence paths, and both manifests. Post-publication identity is reported separately. Do not treat this pre-push file as proof of a completed push.

## Three findings

- **SUCC-01 (ENG-05):** Trust Hold, writer and reconciliation, as well as Scope writer and reconciliation, compare the physically observed document to the *specific transaction stage*. Prearmed accepts only the preimage; committed accepts only a present target. When starting or outcome-unknown the previous bytes do not establish non-publication, and a legitimate observed target can still go through re-sync and forward settlement. An incompatible observation sets the existing durable quarantine marker under the same lock, retaining pending evidence. Storage-fault paths retain process-local denial, not a fictitious durable success. Ordinary stale CAS errors are separate; no unobserved ABA or cross-restart guarantee is claimed after a failed fence write.
- **SUCC-02 (ENG-02):** Settled reconciliation verifies known reconstructed membership and tracked bits when the set digest proves the whole set. If an untracked member is opaque, it compares positively visible tracked keys and accounts for the number of distinct missing active rows. A live contradictory row or an unexplained mismatch still refuses. This fallback never enrolls, grants, changes the journal, or derives an identity from a missing spelling. A healthy known workspace keeps its own independent physical witness. The real Engine test exercises two opens/closes, refresh, primary health, upsert and delete with an untracked sibling unavailable. Tracked, opaque and mixed cases are distinguished. The bounded membership-changing refusal remains unchanged.
- **SUCC-03 (ENG-02):** Partial revocation with two disappeared tracked members and addition of a previously nonexistent path now report the typed `ErrTrustMembershipUnresolved` plus the existing no-publication outcome. The original RPC maps it to `PRECONDITION_FAILED` with only `GTA_OPAQUE_MEMBERSHIP_RECOVERY_LIMITATION`. Real isolated daemon/SQLite tests cover both cases and replay. Physical config and Trust journal are unchanged by refusal; caller-visible details contain no path or digest. No API or durable receipt schema change.

## What actually ran

All authoritative runs use the exact source commit/tree above, clean tracked source and `-count=1`. On native Darwin/arm64, all of these passed in both Normal and Race:

| Scope | Top-level / test+subtest identities in each mode |
|---|---:|
| Entire `./config` | 102 / 134 |
| Entire `./internal/mcp` | 101 / 203 |
| Entire `./internal/safefs` | 12 / 17 |
| Targeted daemon, including both new RPC cases and all eight original F4 matrix cases | 7 / 22 |
| Real managed Engine lifecycle with missing sibling (two cycles) | 1 / 1 |
| Engine restart, historical retirement, bounded refresh and diagnostic-isolation controls | 4 / 9 |
| Inspection-only CLI control | 1 / 1 |

No skips in those runs. Read TEST_MATRIX.json and per-run event streams for exact identities. Transport timed out while waiting on two broad batches; the process receipts and complete raw streams were independently verified after completion. No command was replayed to infer a success. The four precommit runs (301–304) are marked separately and are not substituted for the exact source. Raw runner outputs are retained privately and hashed; only test identity/outcome streams, not fixture transcripts or private filesystem information, are in the public package.

Seven build/static gates passed: format of the seven changed files, Git whitespace check, affected vet/build, no-CGO CLI/Host build, Linux/amd64 and Windows/amd64 cross-build. Cross-builds are **not** native platform tests.

## Mutations and open gates

Six non-permissive, isolated mutants were behaviorally killed by their expected named assertion (M4 and five additional variants; see MUTATION_RECEIPT.json). These cover overly restrictive pending recovery, error and availability discrimination, volatile fault reporting and immediate lock backpressure. Historical M1–M3 remove projection or quarantine protections and were not recreated or executed; the existing review's killed results apply only to its old candidate. The new positive fixtures establish that unexpected bytes and impossible stages produce a fence; none require running a historical authorization-bypass repro.

Full-repository Normal/Race **NOT_RUN**: the broad runtime package contains a separately documented historical adversarial replay, not part of this authorization. Hosted CI **NOT_RUN**: the dedicated branch's actual push definitions do not target this branch; no full-conformance dispatch, PR or new workflow. Physical native Linux/Windows **NOT_RUN**. Preserve historical 030/031 as NOT_RUN. Runtime: `BASELINE_FAILURE_SUPPORTED_BY_EVIDENCE` / `RUNTIME_REGRESSION_UNRESOLVED`. Deployment: `D5_F4_R2_DEPLOYMENT_ADMISSION_BLOCKED`. HP2 anchor `604db79988d06eabe055a69958cd40dfa9d00e5a` not changed or integrated. Earlier ENG-01/03/04/06/07/08 closures have not been reopened.

Prior manifests: 13 manifests, 861/861 named entries across the tracked F4 evidence, targeted independent Neon inputs, and previous loose candidate; no prior files were rewritten. The source was produced without executing optional hooks in other checkouts, changing settings, or modifying main. See SOL_INDEPENDENT_REVIEW_PROMPT.md for the independent handoff; no new review has been dispatched or claimed.
