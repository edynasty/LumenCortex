# ADR-0030: Verifiable Engineering Delivery Kernel, Delegation Envelopes, Orthogonal Scoped Ledgers, and CAS Delivery-Ref Merges (v2.2)

> **Accepted / Implemented (Core kernel Slices A–E; Desktop UI deferred to a separate slice).** [简体中文](0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md). v2.2 checks and publishes the same immutable commit; applying it to a user checkout requires separate authorization. Controller turns and dispatches draw from one balance. The versioned SQL in §4.2 corresponds to shipped migrations `0051`–`0055` (Host API `1.21`–`1.25`).

## Metadata

- **Status**: Accepted / Implemented (v2.2; Core kernel vertical slices `Slice A`–`Slice E` are **Implemented** under SQLite Schema `0051`–`0055` and Host API `1.21`–`1.25`; Desktop UI is deferred to a separate slice)
- **Date**: 2027-01-01
- **Owners**: LumenCortex Owner and Core maintainers
- **Verified Codebase Baseline**: `main @ 47c5579918fc5ccce6287f53865acfaf187d2e54` (SQLite Schema `0050`, Host API `1.20`)
- **Amends (Incremental, Non-Superseding)**:
  - [ADR-0029: Managed Bot Homes, durable Goals and continuous execution](0029-managed-bots-and-continuous-goals.md) (plans Slices 5–6: isolated-index `SealCandidateTree` with OS-sandboxed `GuardChecks`/`AcceptanceChecks`, `bot_delegation_envelopes`, lean single-store `bot_roster_seats`, orthogonal `usage_known × effect_confirmed` accounting, and unified `ReduceGoal` state reduction)
  - [ADR-0019: Execution runtime](0019-execution-runtime.md) & [ADR-0005: Session worktree ownership, leases and deletion](0005-session-worktree-ownership-and-deletion.md) (plans un-checked-out CAS delivery refs `refs/lcx/delivery/<goalId>` decoupled from explicit `CapGitWrite` main-checkout apply, `work_unit_id`-bound `blocked_contract_drift` exits, same-root bounded `fact_*` with selective-ACK blind-first-pass review, and canvas-estimated per-attachment `@vision` fallback)
- **Related**: [ADR-0009](0009-agent-catalog-and-model-lists.md), [ADR-0013](0013-project-inputs-and-workspace-trust.md), [ADR-0017](0017-approved-checks-and-closed-episodes.md), [ADR-0018](0018-request-provenance-and-fences.md), [ADR-0023](0023-unified-cognitive-lifecycle.md), [ADR-0025](0025-subagent-recovery-contract.md), [ADR-0026](0026-host-platform-and-stable-host-contract.md), [ADR-0027](0027-anchorfold-light-context-architecture.md)
- **Reasoning Lineage**: [DR-0001 v2](../design-reasoning/0001-bot-harness-swarm-continuum.md) and [`0001.forks.jsonl`](../design-reasoning/0001.forks.jsonl)
- **Chinese Counterpart**: [简体中文](0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md)

---

## 1. Context, Codebase Bottlenecks, and Empirical Red-Team Findings

Seven constraints follow from `main @ 47c5579918fc` and SQLite, Git and Go counterexamples. They motivate the design; they do not certify planned code.

1. **Pre-Hashed Reply Acceptance Spans Six Enforcement Points and Conflates Guard vs. Completion Checks**:
   - `internal/dispatch/contract.go:25-55,86-124`, `runtime/dispatch.go:255-259`, `internal/session/dispatch_target_result.go:71-95`, and `dispatch_home_result.go:43,160-164` enforce pre-known `FinalSHA256` digests end-to-end while rejecting cross-DB `RequiredKeys` / `Delivery`;
   - `runtime/dispatch_native.go:68-94,135` omits built-in read-only search tools `search_text` and `find_files` (`internal/toolset/toolset.go:416-420`), while `runtime/dispatch.go:209` hardcodes `session.CognitionDisabled`;
   - **Empirical Traps**: (a) using one `RequiredChecks` list for both per-order invariants and Goal completion prematurely completes the Goal on Order 1 when baseline tests are already green, or stalls out in 3 attempts when split sub-orders cannot turn a red end-to-end test green individually; (b) `evaluator.Satisfies(..., true)` produces false negatives whenever a check emits `.gitignore`-ignored build artifacts changing `IgnoredHash` (`evaluator.go:174-195`); (c) serializing raw `Fingerprint` strings containing `WorktreeID` filesystem paths breaches `0047`'s `16,384B` ceiling at 32 checks and leaks target paths into Home; (d) running `go test ./...` without an OS sandbox lets worker-authored test files mutate the main checkout and plant `.git/hooks`.
2. **In-Place Worktree `git commit` and Main-Checkout `git merge --ff-only` Are Non-Atomic**:
   - `internal/repository/dispatch_measure.go:238` enforces `base.head == now.head`; an in-place `git commit` followed by a crash before DB persistence causes re-measurement to fail scope verification, while `git add -A -- <Order.Paths>` exits `128` whenever an optional authorized directory was not created and commits pre-staged dirty index entries;
   - **Empirical Traps**: `git merge --ff-only` on a live user checkout is **not atomic**—if ref locking fails, Git exits `128` with `HEAD` unchanged while working-tree files and `.git/index` are already rewritten; plain fast-forwards overwrite colliding ignored user files, execute `.git/hooks/post-merge`, advance the wrong branch if the user ran `git switch -c` at the same `HEAD`, and block unattended flows that require a clean main checkout (`TargetDirty`).
3. **Single-Use `order_id` Bootstrap Deadlocks and Multi-Slot State-Machine Collisions**:
   - `0046_dispatch_home.sql:25,35,38-39` enforces `UNIQUE(order_id)`, `UNIQUE(attempt_id, execution_id, call_ref)`, and single-slot indexes, while `internal/migrate/migrate.go:341` (`checkCognitionSchema`) hard-requires `idx_dispatch_live` and `idx_dispatch_worker` on `v46+`;
   - `internal/session/dispatch_home_orders.go:75-81` (and 3 peer sites) enforce `o.issuer == client_id`, while `dispatch_controller.go:34-53` hides Home dispatch tools when zero orders exist;
   - **Empirical Traps**: (a) `dispatch_home_lease.go:166-193` (`dispatchAuthorized`) polls `g.State == "waiting_dispatch" && w.generation == g.Revision` every second, so waking the Goal on Slot 1 completion immediately revokes running Slots 2..8; (b) under Go SQLite's default `recursive_triggers = 0`, nested revocation triggers cancel only Slot 1; (c) an awakened controller turn with no new action returning to `ready` spins 3 times in 750ms and trips `StallBreaker`; (d) cold-target `openDone` in `dispatch_activation.go:21-105` serializes concurrent dispatches and foreground IDE opens.
4. **Child `Bot Homes` Violate Four Invariants, While Roster Tables Must Not Duplicate Ledgers**:
   - `internal/bot/memory.go:83-105` rejects code tokens, `reserveHome(16)` contends for workspace pool slots, and closing an `Engine` breaks `goalSource.NextDue`. Seats belong in the PM's single DB, must derive spend from reservations rather than duplicating `settled_*` columns, and must enforce `UNIQUE(seat_id)` globally across Goals.
5. **Ledger Conservation Preconditions (`unknown_tools`, Cleanup Overruns $E_d > Q_d$, Self-Counting, and `cancel_<digest>`)**:
   - `campaign_budgets` and `routine_usage` lack `unknown_tools`; `routine_campaign_usage` omits `routine_usage.unknown_*` and double-counts a batch's own `conditional` rows during `conditional -> held` promotion;
   - `runtime/dispatch.go:151-163,266-268` includes up to 30s post-deadline cleanup in `WallMS` ($E_{\text{ms}} > Q_{\text{ms}}$); and cancel-before-admit authoritative zero-spend receipts use `cancel_<digest>` (`runtime/dispatch_control.go:115-126`), not `result_<RunID>`.
6. **Cross-Principal Quarantine Authority and Privacy Scrub Completeness**:
   - Distinct `Bot Homes` or replacement `binding_id` rows can target the same `workspace_id` (`bot_bindings.go:152-164`), requiring physical unconfirmed-effect fences in the **Target Workspace DB**; meanwhile `0046` `dispatch_private_delete` must also scrub `readDeps`, `pinnedContracts`, and `protectedPaths`.
7. **`@vision` Base64 Estimation 205x Blowup and Frozen Host API Digests**:
   - `internal/window/estimate.go:86-124` estimates image canvas tiles only for `[]protocol.Message`, blowing up 205x on Base64 JSON when passed `protocol.ProviderRequest`; `hostapi/contract_test.go` freezes `v1.1..v1.20` snapshots and V1 `OrderDigest` JSON encoding.

---

## 2. Architecture and runtime contracts (D1–D6)

Home owns authorization and available budget. Target owns actual execution, cleanup and physical exclusion. Git identifies content; a Target certificate identifies the object checked under an approval. Alerts, UI and model messages only project these facts. **Three new business tables in total:** `bot_dispatch_merges` in B, `bot_delegation_envelopes` in C and `bot_roster_seats` in E. `0051` serves A alone.

```text
Owner → Home: frozen contract + grant → reservation → dispatch
                 ↑                                       ↓
       ReduceGoal(facts) ← receipt ← Target: ticket → witness → C → checks
                 ↑                                         ↓
              published ← ref CAS ← certified C or checked merge(H_k,C)
                 ↓
        explicit user authorization → Target checkout apply
```

### 2.1 D1: One manually authorized order, exact sealing and independent verification

**Signed subject.** A accepts only manually approved native `lcx` V2 orders. Resolve and freeze workspace/incarnation, target branch, `BaseOID`, paths, checks, deadline, budget, tool scope and execution configuration digest at preparation. A reopened client must be able to inspect the complete pending contract. Preserve V1 `OrderDigest`, Evidence bytes and receipt decoding. V2 has a separate fixed-field encoding: hash the UTF-8 bytes of `v2:` followed by canonical JSON, still returning `sha256:<64hex>` without a wire prefix (`host/dispatch_preflight.go:73`, `internal/session/dispatch_target.go:59`). Reject duplicate keys, unknown versions and unapproved changes; encode lists in defined order and sort and deduplicate sets. No floating-point quotas. Bind approval to version, revision and digest; exclude non-contract fields from recomputation. Persist `SpecVersion` and `acceptance_version`; never infer a version from zero values.

- `GuardChecks` must cover the exact sealed or integrated commit (valid proof for identical C may carry over under §2.4). `AcceptanceChecks` decide the parent Goal only on its designated terminal snapshot. `AllowedChecks` bounds autonomous execution. Each set has `0..32` checks identified by `(ID,SpecDigest,ApprovalEpoch)`. A `checks` write order needs at least one Guard; an empty Guard cannot certify engineering success. A `checks` order may have zero Acceptance checks; approval must explicitly show “no business acceptance criterion” and Guard success alone issues no business certificate. Record the baseline when creating the Goal; an already-green baseline needs explicit Owner `allowPrePassingAcceptance`. A uses the manually designated single-order C as terminal snapshot; from B onward use the exact published delivery OID. Child Guards are not Goal acceptance. `run_pinned_checks` is feedback, not terminal proof.
- Protect `.git/**`, `.lumencortex/**`, `PinnedContracts`, scripts and oracles resolved via `evaluator.ResolveInputs` and `config.Check.Files`, `scripts/**` and `.github/**` at any depth, and match these basenames recursively: `.gitattributes`, `vitest.config.*`, `vite.config.*`, `pnpm-lock.yaml`, `Makefile`, `GNUmakefile`, `Justfile`, `Taskfile.yml`, `package.json`, `pnpm-workspace.yaml`, `go.mod`, `go.sum`, `Cargo.toml` and `pyproject.toml`. `AllowProtectedEditPaths` requires itemized Owner approval for editable configuration; never allow Git metadata, active oracles or pinned contracts. Changed oracles require fresh approval. Enabling `search_text` and `find_files` in V2 does not widen effective read scope.

#### 1.21 approval: verification time and dependencies are contractual

`PrepareOrderRequestV2` and `workOrderV2` include `limits.verifyMs` and per-check `PinnedCheck.readOnlyDeps[] = {mount,artifactDigest,toolchainDigest}`. Target reviews and resolves the corresponding optional `config.Check` declarations. Bind only managed snapshots, normalized relative mounts and content digests, never model-supplied host directories. Include dependencies, locks, toolchain, sandbox and cache policies in the check definition digest. Reject symlink escapes, masking tracked content or oracles, mutable shared directories and digest drift. Missing declarations do not authorize borrowing the user's `node_modules`.

After approval but before any model request or Worker start, preflight every Guard on $H_0$ under the same isolation policy. Return a specific rejection and release unused capacity on missing dependencies, red baseline or unsupported isolation. Baseline Acceptance determines whether `allowPrePassingAcceptance` is required, not whether to reject a red baseline. Determine it at Prepare before Owner approval, cache the approval material by `(BaseOID, CheckSetDigest, ApprovalEpoch)` without spending `verifyMs` or blocking dispatch, and never auto-complete a Goal on all-green terminal Acceptance with an unknown or stale baseline unless the Owner explicitly approved `allowPrePassingAcceptance`. Core may warm **compilation dependencies** from a verified baseline and freeze a read-only snapshot. Give each check an independent copy or copy-on-write layer; cold-start on a miss. Trust only approved content-addressed compiler caches partitioned by base, toolchain, dependencies and platform. Never reuse passing test results (use Go `-count=1`), script output or another candidate's cache.

`verifyMs` is a separate local verification limit: integer `1..86400000` milliseconds for engineering work, zero without checks. Baseline preflight, warmup and final verification share a single dispatch allowance. B publication has its own manual or envelope-approved allowance. Absolute deadlines still apply; restart and retry grant no more time. The `run_pinned_checks` feedback tool runs on Worker time only and cannot drain final verification capacity.

$$
V_0=\mathrm{verifyMs},\quad 0<b_i\le\min(V_i,D-t_i),\qquad
V_{i+1}=V_i-b_i+\begin{cases} b_i-\min(b_i,\max(0,e_i)) & \text{closed}\\ 0 & \text{unknown}\end{cases}.
$$

For `VerifyCommit`, $V$ is remaining verification milliseconds per approval, $b_i$ the tranche reserved in advance, $t_i$ UTC start milliseconds and $e_i$ elapsed monotonic milliseconds. Take the earliest absolute deadline $D$ per operation: order, Goal and execution grant for dispatch; Goal, current publication approval or envelope and applicable parent authorities for independent publication. **Do not inherit a naturally expired execution window.** Freeze the upper bound in `bot_dispatch_merges.publish_deadline_ms` at approval; current authority may only tighten it at each tranche and before issue. Explicit withdrawal still stops unissued operations. Never start without positive time. Persist the debit first. Refund unused time at most once by tranche ID on closure, never on ambiguous crash. Persist the balance in `dispatch_tickets.verify_remaining_ms` (`bot_dispatch_merges.verify_remaining_ms` for publication), with tranche identity and active debit in `verify_step` in the same transaction. `ClaimDispatch` preserves the absolute deadline. In `runtime/dispatch.go` start `maxWallMs` only at actual Worker start after baseline checks. Recover `worker_started_ms` without resetting it. `WallMS` and §3.3 `observed_wall_ms` measure only Worker and its cleanup. Report `verifyMsUsed` separately; it does not debit Campaign requests, tools or `active_ms`. On check timeout terminate the process tree, record `verify_timeout` and do not certify; never recast a successful Worker reply as `budget_deadline`.

#### From physical changes to an immutable commit

1. **One witness.** `repository.CaptureDispatchBaseline` records identity, `HEAD=H_0=BaseOID`, index and disk in a clean managed checkout. Stop writers, confirm cleanup and hold the exclusive lease. `MeasureDispatchChanges` returns counts today (`internal/repository/dispatch_measure.go:229–277`); share its underlying snapshot to produce a local-only `DispatchWitness{Changes,BaseOID,Deliverable,Ignored}`. Scope and budget cover HEAD, index, disk and observed peaks, including ignored and staged-then-restored changes. Reject identity or HEAD changes, incomplete evidence, unauthorized scope, protected paths and exceeded limits. Filtering cannot excuse out-of-scope staging.
2. **Explicit deliverable.** Compare the base tree to final disk; never copy worker index entries. Tracked paths remain modifications or deletions even when newly ignored. Classify additions using frozen ignore rules from a separate $H_0$ checkout, never user-global or mutable local rules. On `.gitignore` changes, show exclusions and classification differences locally to the authorized reviewer. Deliver base-visible additions even if newly ignored. When a base-ignored addition becomes visible require signed per-path `ignoredDecisions` to include or exclude, otherwise withhold certification and request fresh approval. Exclude other base-ignored additions. Accept regular-file additions, updates and deletions only. Reject links, gitlinks, path aliases, unapproved conversions and ambiguous conflicts. Require byte and Git-mode equivalence; fail if conversion equivalence cannot be proven. Omit uncreated optional paths; an authorized directory prefix is not a change.
3. **Literal paths.** Use the hook-free, filter-free, no-lazy-fetch `dispatchGit` boundary and disable replace objects. Use a fresh private directory and a nonexistent `GIT_INDEX_FILE` inside it. Set `GIT_LITERAL_PATHSPECS=1` only for sealing pathspec commands (`rm`, `add`). Unset it for classification: feed validated `./`-prefixed relative paths from the repository root to `git check-ignore --no-index -z --stdin` to avoid path magic. Exit 1 means no match; other nonzero exits are errors. After `git read-tree H_0` run `git rm --cached --ignore-unmatch --` for deletions first, then `git add -f --` for the measured additions/updates only. Skip empty sets; use individual argv entries or NUL-delimited input. `--` alone still treats `[id].ts` as a pattern. Discard the temporary index on any nonzero exit; never accept partial staging. `git write-tree` yields T.
4. **Exact equality.** The raw `git diff-tree --no-renames --no-abbrev -r -z H_0 T` changes must equal the witness tuples `(raw path bytes, add/modify/delete, old/new mode, old/new Blob OID)` entry for entry. Recheck all frozen contracts and limits. Require $\Delta(H_0,T)=\Delta_{deliverable}$, not just containment in approved paths. Reject changed content, omissions or extra deletions. Leave worker HEAD and real index unchanged.
5. **Commit before attestation.** `PrepareDispatchTarget` persists `dispatch_tickets.(base_oid,created_ms)` before effects; the ticket key is `(home,dispatch_id)`. `git commit-tree T -p H_0` uses version-fixed author and committer, UTC seconds `floor(created_ms/1000)`, fixed message `lcx(dispatch): <dispatchID>` and no signing. Freeze `(T,C,seal_state=prepared)` by CAS on that Target ticket. C is not yet delivered. Never reseal changed disk over this identity after a crash. Block if a missing object cannot be rebuilt byte-for-byte from frozen inputs.
6. **Verify, pin, settle.** After all Guards pass, revalidate actual Run, authority, deadline and cleanup, then persist `verified` and the certificate. Partial Acceptance does not disqualify a valid candidate. Record a fenced `issuing` in Target using `dispatchEffect` before create-only `git update-ref refs/lcx/dispatch/<dispatchID> C ""`; require a valid, Core-generated direct ref. The same C permits completion of `pinned`; a different C means `outcome_unknown`, never overwrite. Create a missing ref only with live authority and proof the operation may continue. Commit `pinned` with `RecordDispatchResult` success. Recovery requires complete proof of the original completed Run; an object, ref, expired lease or partial certificate alone never proves success or permits rerunning the worker.

#### Every check starts at the same commit

`VerifyCommit` takes the actual `SubjectOID` (C or integration commit $H_{int}$). Start each check at detached HEAD in a separate disposable Git repository with verified ownership and Git binding, `HEAD == SubjectOID`, index and tracked disk matching its tree and no untracked or ignored residue. `read-tree --reset -u T` does not switch HEAD; `write-tree` does not inspect disk. Neither proves this invariant. Clean up only invocation-owned directories; `validateManagedWorktreePath` is not ownership proof. Never run `clean` or `reset` on user or worker checkouts.

A linked worktree sharing `commondir` is not a check boundary. Core materializes only Subject objects and explicitly approved history in a private repository or mounts an equivalently scoped read-only object snapshot. Never expose the main object store, config, branches, reflogs, alternates or remote credentials. Use an empty template, controlled configuration and sanitized environment. Disable hooks, filters, replacements, external diff/merge, lazy fetching and submodule recursion. Verify host refs and config are undiscoverable before and after checks.

- The OS sandbox enforces read-only source, Git metadata and approved dependencies. Each check writes only to private scratch (empty `TMPDIR`, isolated `GOCACHE`, etc.) or explicit isolated output layer. No shared mutable cache, user checkout, private HOME or credentials. No network unless both the approved definition and current authority explicitly allow it. Probe actual support for macOS `sandbox-exec` or Linux `bwrap` / `landlock` with network isolation. Missing isolation, source-mutating checks or backend failure disable automatic checks and publication; retain only an explicitly unverified candidate. A multi-step build may be a single approved command, not implicit communication between checks.
- On macOS probe actual toolchain and Git invocation, checking both exit status and stderr. System `xcrun_db` may ignore `TMPDIR`. Prefer pinned real tool paths; if required, allow only an exact verified system-cache file, never the whole system temp directory. If cache writes cannot be isolated or diagnostics contaminate output, treat the backend as unavailable.
- Force a fresh `Evaluator` execution per check; disable reuse of cached/human results. Admissible results require `!verdict.Reused && ev.InRun(seq) && episode.Closed`, runtime provenance, an `EpisodeID` from this verification, unchanged definitions and approval epoch. Set a bit only for `verdict.Passed`. Every Guard bit is required. A valid Acceptance failure clears only its bit. Missing, unclosed or unverifiable results deny that set a certificate; execution errors are not business failures. Recheck actual disk, HEAD, index and inputs before and after; exclude isolated output from source comparison without weakening general `Satisfies`. `evaluator.SetDigest` sorts by ID but `Decide` executes input order. A `generate → assert → restore` permutation must not change which proof passes.

#### Fixed-field certificate and cross-store receipt

`VerificationCertificate` has a fixed field set: `{SubjectOID,TreeOID,BaseOID,CheckSetDigest,ApprovalEpoch,PassedBitmap,VerificationID,EvidenceDigest}`. OIDs are full 40/64 lowercase hex for the repository format; digests use `sha256:<64hex>`, `VerificationID` is 32 lowercase hex characters, epoch a positive int64, bitmap a uint32. Number bits by ascending check ID; compute the all-pass mask with a 64-bit intermediate at 32 items. `EvidenceDigest` covers only the ordered local evidence manifest (ID, SpecDigest, EpisodeID, seq, `OpaqueFingerprint`, sandbox policy and result), never itself. Check epoch and set against the signed contract. Store Guard and Acceptance separately as `certificate` and `acceptance_certificate`; never reuse Guard bits. Partial Acceptance reports only matching bits, not overall success.

Target retains per-check details under source fences. Keep `0047` identity, usage and cleanup fields across stores. V2 extensions are limited to `verifyMsUsed`, certificates, `MatchedKeyBitmap` or `StructuredDrift{ContractRev,WorkUnitID,ReasonCode,ArtifactSeq,PathsDigest}` (one set digest, not an unbounded `PathHashes[]`; IDs ≤128 bytes, reason enum ≤64 bytes). No absolute paths, per-check verdicts, diagnostic prose or model internals. Bound the **complete V2 receipt** to `<4096 B` of encoded UTF-8 JSON; preflight identifier and numeric limits. Never truncate to certify success: record bounded failure and retain local facts. V1 keeps the 16,384 B limit. Switch `ValidateSpec`, `runtime/dispatch.go`, `dispatch.Evaluate`, `proveDispatchSuccess`, `FinishDispatch` and `dispatchAcceptsGoal` together by version. `report_keys` uses strict `goalReport`; `final_sha256` still proves only response matching. Neither is engineering verification.

### 2.2 D2: Delegation, bootstrap and multiple slots

**One principal per Home.** `bot_delegation_envelopes` freeze `(GoalID,BindingID,workspace_id,incarnation,scope_generation,TargetRef)`, the real principal's `client_id/generation/authority_revision`, `AllowedPaths/ReadOnlyPaths/ProtectedPaths`, `AllowedProfiles/AllowedHarnesses`, all three check sets, network permissions, `MaxPerOrderLimits` (including `verifyMs` and a per-publication verification cap), activation and routing ceilings, `MaxCognitionMode`, `AllowAutoMerge/AllowSeatManagement` and `ExpiresMS`. The only `TargetRef` is this Goal's managed delivery ref. `workspace_order_derive` uses the real `issuer=client_id` and records `envelope_id`, `work_unit_id` and `contract_rev`. In `dispatchToolsFor`, either a valid envelope or an authorized order exposes the applicable controls; no seed order is required. Check the clock without waiting for an `expired` write. Keep `workspace_list` paginated at 16,384 B and mutation receipts at 2,048 B. A `RosterSeat` holds identity, binding, Profile, paths, state and soft limits only (17 columns, at most 16 active per Home). Aggregate reservations for usage. `idx_dispatch_seat_live` excludes concurrent reuse across Goals.

At most one `active` envelope per Goal. Expire or revoke the old one and activate the new one in the same transaction; do not rely on a sweeper to free the unique index. Exactly one of `manual_approval_id` and `envelope_id` must be present. FKs and SQL checks do not replace pre-issue revalidation of principal, digest, `allow_auto_merge`, time and revocation status.

**Atomic admission.** In one Home write transaction `workspace_dispatch` stores immutable `batch_id`, `batch_size`, unique `slot_no` and the complete membership, 1–8 orders on one Goal/Episode, target and base. Size is membership count, not the highest slot. Compare a single call's original `call_ref` directly; for batches verify `d.call_ref = x.derived_from || '#' || d.slot_no` plus original execution/attempt identity. Never split on the first `#`. Revoking one staged member aborts and releases the whole unissued batch. Do not promote a surviving subset. `settleStagedDispatch` checks the original set, clean interruption evidence and §3.2. Promote all and write start outboxes, or release all in one transaction. Revoking one after promotion leaves healthy siblings intact. Enqueue applicable automatic publication atomically with successful settlement. A finished sibling with an unresolved publication is still live for the last-slot decision. Home guarantees admission atomicity, not an atomic external execution.

**Cross-store boundary.** Home checks component-wise write intersections in the batch and across live rounds in the same workspace. Target rechecks workspace identity, OMP exclusion and cross-Home write intersections in its `PrepareDispatchTarget` transaction. `dispatch_tickets.write_paths` holds frozen local paths (`[]` means read-only; erase at terminal transition or withdrawal). An unprovable live scope covers the whole workspace. This is not part of the Home transaction. Reject with an authoritative negative receipt; §2.4 integration checks cover intervening changes.

**Claims and revocation (D).** Separate business `authority_epoch` from scheduling `revision`. The SQL state predicate in `dispatchAuthorized` is `(state='paused' AND reason='waiting_dispatch') OR state IN ('ready','running')`; the Go projection after `readGoal` accepts `waiting_dispatch/ready/running`, never ordinary pause. Also require `desired=active`, `Enabled`, matching Episode, policy and authority epochs, waiting wait, held reservation and valid original grant, applicable envelope, lease and deadlines. `wake_on_any` changes only revision. Real pause, cancellation or safety block invalidates the epoch. With `recursive_triggers=0`, explicitly cancel every affected slot, retain cleanup leases and persist one cancel per dispatch. Both `NextDispatchDue` and `ClaimDispatch` consider ownerless queued/cancelling work and expired leases even when another owner is healthy; expiry permits reconciliation/cleanup, never another Start. At most four dispatch workers per Home. Share a cold Target's `managed_ready` by reference; drain only after the last worker leaves and no foreground client is attached. Reserve two foreground workspace slots.

**Consuming results.** Transitions from live to terminal dispatch or publication allocate `result_seq` on the same Episode in the same transaction; read both tables by ordered `UNION ALL`. Insert nonterminal rows only; `issuing/outcome_unknown` are not terminal. Claim captures `observed_seq`. `appendDispatchNotices` takes the contiguous prefix of `(consumed_seq,observed_seq]` that fits the 4,096 B tail, not one `QueryRow`. Persist the last included `delivered_seq` and Run/Epoch; commit only that prefix after actual inclusion and safe consumption. Unconfirmed sends, full pages and crashes cannot skip unread facts. Deduplicate by fact identity; recover the attempt or redeliver, never replay business actions. Reduce again in the same write transaction on every commit and result arrival, including races with the last sibling's exit and a newly staged batch.

### 2.3 D3: Effect exclusion, reconciliation and pure reduction

1. **Exclude before issuing.** Without confirmed native cleanup, retain the `checkout_id` and forbid delivery and integration for that checkout without blocking independent disjoint ones. For OMP, recheck other live work and holds in the Target transaction of the first external `issuing`. Set `effect_unconfirmed=1` before issuing; exclude all other executions in the physical workspace. This gate applies across Homes and rebinding. A crash, missing receipt, privacy purge or lease expiry cannot release it; require affirmative cleanup or attributed manual resolution. Initially hold every legacy ticket with a checkout; trust a cleanup bit only after verifying receipt identity and digests. Fail closed if Target is unreadable or its incarnation changes with outstanding effects. A Home budget hold is not physical exclusion.
   - **Cancellation is not exit.** `dispatch_target.go:145–151` commits `cancelled` before `runtime/dispatch_control.go:105–139` requests termination. Set `executor_unconfirmed=effect_unconfirmed=1` on every Session allocation, including backfill. Re-read inside the transaction: INSERT `RETURNING` does not see AFTER-trigger writes. Cancellation, timeout or ownership change clears neither flag. Fence previous owners and prove no future start and actual exit or non-start of the Run, descendants and external sessions before clearing `executor_unconfirmed` by ticket identity, terminal state and fence CAS. Clearing `effect_unconfirmed` additionally requires checkout and other effect cleanup; both may clear atomically. Both OMP gates (admission and each external issue) exclude active tickets, executors without exit proof and unclean OMP. Narrow a native hold to its isolated checkout only after proven exit with just checkout cleanup outstanding.
   - **Local cleanup proof does not need Home.** On upgrade and startup Target joins `dispatch_tickets`, `dispatch_results` and required `dispatch_effects` by `(home,dispatch_id)`. CAS-release only terminal tickets with matching checkout, Run/Epoch, ticket and receipt identities, `ticket.digest == e.OrderDigest`, `result.digest == e.Digest == EvidenceDigest(e)`, positive `CleanupConfirmed` and no outstanding effects. Do not query a remote Home authority or reverse unknown Home usage here. Cancellation with no Run needs proof of no start and no residue; `cancelled` or ACK alone is insufficient. Home accounting still requires the next step.
   - **Orphan resolution.** The physical workspace Owner obtains current local ticket evidence and uses attached `worktrees.resolveDispatchHold` with `(workspace_id,incarnation,home,dispatch_id,checkout_id,expectedFence,digest)` even after Home removal or unbinding. Fence previous execution and confirm process-tree, checkout and external-session cleanup. Refuse live leases, identity drift or incomplete evidence. Atomically store content-free `effect_resolution` (command, approver, intent and proof digest) and local receipt, bump the fence, except for proven non-start below move any nonterminal orphan to `cancelled`, and clear both flags. Never invent success or usage or revive authority. Existing `bot.dispatch.effect.resolve` changes Home only and is not proof of Target cleanup. A native orphan with proven exit holds only its checkout. Live tickets still exclude shared OMP, and an unconfirmed OMP blocks new executions there until resolved.
   - **Proven non-start without a result.** This includes a crash after reserving `session_id/checkout_id` but before Session creation or Run start. Fence late starts first; prove from the original ticket, leases and execution history that nothing started, no model/tool use was charged, nothing external issued and cleanup is complete. A null Run, empty counters or Owner assertion alone is insufficient. Absent `dispatch_results`, automated or manual resolution uses `RecordDispatchResult` validation and encoding in the same Target transaction to write the unique `cancel_<sha256hex(home + NUL + dispatch_id)>`, original ticket target, order digest, `UsageKnown=true`, `CleanupConfirmed=true`, zero execution usage and `EvidenceDigest`, settle the ticket as `settled` and clear both flags. Evidence records cancellation, never success. Verify and reuse existing results, roll back conflicts and never overwrite on retry. `ReconcileDispatch` can now return the result to the original Home for one settlement under the next rule. Cleanup proof alone releases only physical exclusion, not unknown usage.
2. **Verify both digests independently.** Locate by `(home,dispatch_id)` and reuse `targetForJob` and `readDispatchResult` checks for order, grant, Episode, harness, workspace, incarnation and known Run. Require `ticket.digest == e.OrderDigest == home.order.digest` and `result.digest == e.Digest == EvidenceDigest(e)` plus matching ResultID. `dispatch_results.digest` is not the order digest. Account for zero-start `cancel_<digest>`, prepare rejection and `result_<RunID>` by evidence, not ID prefix. Frozen rows drive active `ReconcileFrozenDispatch` lookup; an ACK only acknowledges transport, never reruns work or discharges reconciliation. Retain synthetic records and the Target original; Home atomically stores authoritative ID, deltas and idempotent receipt. Keep insufficient evidence frozen. Later manual cleanup is independently idempotent and cannot debit usage again.
3. **A supplement does not rewrite a grant.** `goal.budget.updateV2` binds original Goal, Routine/Grant IDs, revision and digest, old/new limits, approver and unique operation ID. Record `bot_dispatch_commands` and CAS a monotone supplement without changing `Routine.spec/digest` or resetting usage. `Routine.matches`, `admittedRoutine`, `advanceRoutineTimer` and admission verify the same effective grant chain. Extending expiry or sublimits requires explicit approval. Never revive revoked, expired or independently blocked work. With a valid grant, resolved budget block and permitted resume policy, match Goal state `budget_exhausted` and the original concrete reason (e.g. `budget_requests`) to restore the Routine. The reason is not literally `budget_exhausted`. A `watch` without an Episode returns to `waiting_event`; schedule only with an Episode. Verify through the next real event and Claim.
4. **`session.ReduceGoal(current,facts,now) → Decision` performs no I/O.** Inputs include approvals, pause, pending publication, contiguous consumption, live work, free/reserved/frozen quota, unresolved effects and current delivery certificates. Read facts and commit decision, commands and alerts together. Perform Git, Target and model I/O outside the transaction and feed new facts back. Reuse `notification_events` types `goal.blocked`, `goal.stalled`, `goal.budget_exhausted`, `goal.reconciliation_required`. Advance source revision and insert idempotently for new alarm facts even without a main state change or while healthy siblings continue. Do not change the wait reason to send an alert. `GoalViewV2` projects unresolved facts regardless of notification delivery.

**Reconciliation alerts follow the facts.** On the first unresolved fact `ReduceGoal` advances revision and records the new value in `goals.reconcile_event_revision`. Coalesce further unresolved facts for that Goal into this generation; ordinary state changes leave it intact. Clear to NULL when the last is resolved. SQL suppresses only that generation's unsent alerts on closure. `notification_goal` must not cancel them on sibling completion or wait changes. In the same slice add a specific branch to `notificationWork.eligible` at `internal/session/notification_deliveries.go:72`: match V2 `goal.reconciliation_required` against the open alarm generation, not `goals.revision` and three terminal states. Retain channel, authority, source, explicit cancellation and TTL checks. Do not rewrite in-progress sends. Only Target owns checkout `partial`; project it separately to the attached Owner without assuming a notification transaction in another Home.

### 2.4 D4: Delivery ref, explicit apply and slot release

**Two actions, two authorities.** Interactive Queen Bee keeps live approval. Personal and Company use durable delegation. Share witnesses, certificates, scopes and Git primitives, not a scheduler. B's Home `bot_dispatch_merges` records publication only; no `checkout_apply` mode. A promises a candidate only. Manual B publication requires independent current approval, not a still-unexpired execution grant. C automatic publication relies on an active `allow_auto_merge` envelope rather than a single-use execution grant. A publication row binds exactly one authority kind.

**Manual decision window.** Freeze A's single-order acceptance vs. B's delivery mode at Goal creation; never reinterpret an active A. With a certified candidate awaiting a human and no other executable action, persist `paused / waiting_publish`, identifying C via successful `bot_dispatches` evidence and `GoalViewV2`. Until approved, create no empty merge row, claim no model turn and count no stall. `bot.dispatch.merge` verifies the Owner, current target and source, contract, certificates, authority generation and Goal revision; sign `(dispatch_id,C,target_ref,expected_old_oid,verifyMs,expiry,operation_id)` and atomically record `bot_dispatch_commands` and the merge. Explicit source-order withdrawal stops then-unissued operations, unlike natural expiry; a withdrawn approval cannot be replayed. Even without a merge row, explicit source withdrawal removes the candidate from pending approvals and re-reduces the current Episode. `bot.dispatch.cancelMerge` uses identity and revision CAS to decline a pending candidate or cancel unissued approval. Store a content-free decline receipt so restart cannot present the same candidate again. Re-reduce on approval, decline, expiry, revocation or source invalidation.

1. **Batch base.** Initialize the non-checked-out `refs/lcx/delivery/<goalId>` once from the approved OID of the frozen target branch. Verify Goal and workspace ownership of existing refs. Every batch captures the current delivery OID as $H_0$ in order and Target ticket. Both `plannedWorktree` and `createDispatchCheckout` use that OID, never re-resolve user `HEAD` at `runtime/dispatch.go:55` or `dispatch_checkout.go:45`. Later batches see earlier publications.
2. **Fast path and three-way composition.** Target holds exclusive `mergeQueueLeaseID` per physical repository and ref. Persist owner, fence and expiry and reconcile outstanding actions on takeover. No main checkout lock or SQLite writer across Git I/O. Both paths check authority, cleanup and inputs. Validate the proposed delta relative to $H_k$, modes, protected inputs and every `PinnedContracts` Blob OID across the tree. Unchanged trees give `no_change`, never empty advances.
   - When $H_k=H_0$, C has only parent $H_0$ and the certificate still matches Subject, tree, check set, approval epoch, dependencies and sandbox policy exactly, set $H_{int}=C$ and use the same `issuing` and CAS. No merge commit or duplicate Guard. Run missing Goal Acceptance on C only. An invalidated Guard requires fresh approval and verification. Tree equality never transfers a certificate across OIDs.
   - Otherwise require Git ≥ 2.38 and probe `merge-tree --write-tree`. Run `git merge-tree --write-tree H_k C` in a private object repository without user config. Disable custom merge/filter drivers, external commands, hooks, system/global configuration, replacements and fetching. Inspect attributes on both tips and merge bases and effective config first. Deny external drivers or ambiguous inputs; disabling hooks alone is insufficient. Do not issue on conflict or failure. Recheck scope and whole-tree pins on the composed tree, make $H_{int}$ with fixed identity, time, message and ordered parents `-p H_k -p C`, then independently run Guards and required Acceptance on that commit. Import verified objects before CAS. Both paths credit Acceptance only after publishing the exact OID.
3. **Issue boundary.** A conditional `verifying → issuing` update matches owner, fence, unexpired lease and expected state. Recheck current business authority, binding epoch, policy, source, expiry, certificate and latest evidence of Target exclusion in the same transaction. Persist `(target_ref,expected_old_oid,candidate_oid,candidate_tree)`. Do nothing unless exactly one row changed. Target holds physical exclusion and the exclusive ref lease and rechecks the workspace; there is no distributed transaction. Before this boundary revoke staged/queued/verifying and invalidate the fence. After it keep issuing evidence and reconcile; never fabricate cancellation or retry without renewed authority. Publish only via hook-disabled `git update-ref <target_ref> <H_int> <H_k>`.
4. **Reconcile against the ref.** If equal to the candidate or proven to contain it on the managed monotone chain, record `applied`. If still at $H_k$, retry the identical CAS only after revalidating authority, lease and certificate. If advanced without the candidate, record `superseded_base` and require new approval or revalidate the envelope before recomposing and rechecking in a new operation. Missing ref, rewritten history, missing objects, ancestry errors or ambiguous identity mean `outcome_unknown`; hold the lane. A command error is not proof of non-ancestry. If still at $H_k$ with lapsed authority, fence the old owner, prove the old Git process has exited and exclude late writes. CAS to `cancelled` against the original fence only when managed history and operation records prove no effect. Otherwise retain `outcome_unknown`. `bot.dispatch.resolveMerge` requires current human authority, `merge_id`, expected fence, observed OID and evidence digest. Reacquire the exclusive lock and reread the ref. Only record a proven `applied`, `cancelled` or `superseded_base` as above. Never write Git or revive old authority. Lease expiry or ref equality alone cannot release the hold.
5. **Explicit apply.** `worktrees.verifyAndApply` is a separate Target command against exact `DeliveryOID`, not a dispatch, even for completed Goals. Require current human authority, valid source and proof. Hold the workspace write lease. Under stable checkout identity save `host_command_receipts.(apply_checkout,apply_state,apply_proof)` including branch, old HEAD, `PreIndexTree`, affected disk preimage digest and destination OID. Require correct branch, clean index and tree and no ignored collisions. Persist `issuing` before `git -c core.hooksPath=/dev/null merge --ff-only --no-overwrite-ignore <DeliveryOID>`. Reject normal divergence first. Recompose, retest and ask again; never silently change the approved subject.
6. **No cross-process Git atomicity claim.** Regardless of return code, or on recovering issuing, compare branch name, original branch tip, HEAD, index and disk. Only the full postimage is `applied`; require complete preimage and proof of non-execution for `unchanged`. Known partial writes are `partial`; a branch switch at the same HEAD or ambiguous causality is `outcome_unknown`. Preserve the scene, notify and prohibit automatic reset, retry or receipt deletion. Only human review through `worktrees.resolveApply` releases the hold. Exit zero does not prove the correct branch moved.

#### Apply receipts and ref lifetime (ship in B)

Change `internal/session/host_receipts.go` and `internal/migrate/migrate.go` together. Define `U = apply_state IN ('issuing','partial','outcome_unknown')` only for workspace stores with the `0052` columns. Never reference them in global Control or pre-52 stores.

- Before writing, persist `admitted / cleanup_pending / issuing` (possibly no `run_id`). For partial or ambiguous outcomes use `settled / outcome_unknown / partial|outcome_unknown`. Both principal and store-wide counts in `CheckHostReceiptAdmissionIn` count each row matching existing unresolved duties **OR U** once. In `cleanReceiptPredicate` retain existing H1 and other guards and append `AND (r.apply_state IS NULL OR r.apply_state NOT IN ('issuing','partial','outcome_unknown'))`. `RotateHostNamespace`, prune, maintenance and `CompactRetiredHostReceipts` share this predicate. Skip unresolved rows rather than aborting a batch through `apply_keep_unresolved`, a final deletion guard only.
- `AcknowledgeHostReceiptOutcomeUnknownIn` rejects U before generic ACK/tombstone logic. `ReconcileOrphanedHostReceipts` scans U first, including `admitted` without a Run. Inspect as in step 6 outside the transaction and CAS against the original receipt, state and proof; generic recovery cannot overwrite it first. Include U in `refuseActiveReceipts` only from version 52 and check before crossing below 52, not only below 31.
- `worktrees.resolveApply` resolves an existing obligation, including a retired namespace. Require current Owner, original identity tuple, expected state and proof digest; forbid Git writes. Persist a dedicated resolution receipt with unique command ID, actor, intent digest and outcome inside the original row. Set `resolved` and clear disposition atomically while retaining the original result. This only releases one existing duty; no new receipt admission is needed even at capacity. Reject changed intent for the same ID and reuse of the execution ID. No other command may bypass capacity.

**Ref retention.** `refs/lcx/*` are local delivery refs, not a confidentiality boundary. Core pushes only explicitly selected branches, never mirror or wildcard refspecs including this namespace. Warn that external `git push --mirror` can export them. Candidates become collectible after publication or final decline; delivery refs after Goal closure and application or explicit abandonment. Require Owner retention expiry and no retry, reconciliation, pending apply or evidence dependency. Under the ref lease delete only with expected-old-OID CAS. Keep and alert on identity mismatch. Never touch user refs or force GC. Deleting refs does not erase Git history.

**Drift and blind review.** `report_contract_drift` preserves only verified in-scope progress, never publishes unverified success. Release `ChildSlot` immediately; store `blocked` with `reason='contract_drift'`, project `blocked_contract_drift`. Core inherits `work_unit_id` from managed identity; retries and revisions cannot mint a fresh unit. Deduplicate by `(work_unit_id,contract_rev)` and CAS the revision. Two consecutive different drifting revisions require one writer or a human. Only the parent may use `hub.respawnDriftedTask`.

Only the interactive tree with a common `RootID` uses `fact_*`. Give each recipient row its own `factmsg_<random16>`; coalesce older undelivered revisions by recipient, anchor and kind. PM relays between independent dispatch sessions. Only for blind reviewers with `first_review_verdict_seq IS NULL`, hide non-parent messages consistently in queries, pending checks, inbox and `steer.go`; unlock on the first valid verdict. `MarkWorkerMessagesDelivered` and `AckWorkerMessages` act only on the recipient's actually injected `seq IN (...)`, never cumulative through-ACK.

### 2.5 D5: Profile, cognition and per-attachment `@vision`

Resolve Profiles from approved Target `config.Agents`; empty retains native defaults. The order mask only narrows project switches. `disabled` denies automatic recall and cognition tools; `read_only` denies automatic recall and exposes only `recall_experiences` and `assess_cognition`. Only `read_propose` can expose `adopt_experience` and `propose_experience` subject to source fences. Derived checks still require sandbox and allowlist.

Keep `imageSlots` at both gates in `internal/agent/loop.go`; allow fallback only with an approved `@vision` trust chain, enabled policy and viable route. `runtime/vision_fallback.go` uses `window.Estimate(visionReq.Messages)` for local canvas units, not Base64 request bytes or provider billing tokens.

$$
N_{req}=1+n,\quad 0\le n\le4,\qquad N_{req}\le R_{req}^{free}.
$$

`AdmitRequest` first checks available request count $R_{req}^{free}$ for the current Run and lease. $n$ counts images requiring fallback, plus one `PurposeMain`; direct multimodal or no image gives $n=0$. Reject an unaffordable group before sending any image. Register `PurposeVision="vision"` and `SourceAttachment="attachment"` in `internal/session/provenance.go`. At `requests.go:288` allow only authorized `PurposeVision` in addition to Main for `manual` (including `bot_chats`) and native `target`. Retain Run, Turn/Ticket, Epoch, source and policy gates. Check the entire group first, then admit serially in the Run without charging twice. Four fallback images need five requests. Target increments `dispatch_tickets.requests` via `admitDispatchUnit`; Home folds it into Campaign only on settlement. Managed control turns use `admitCampaignUnit` and `campaign_ledger`. A purely manual chat uses its own Run limit and Usage, not an invented Goal. Use distinct logical IDs. Never resend answered requests; stop on unknown delivery and release only proven non-sends. Recheck remaining group capacity, lease and sources before each send; a preflight is not ongoing authority.

**Storage and withdrawal.** Use `attachment_ref=sessionID:msgSeq:imgIdx:imgSHA256` with zero-based index and SHA-256 of the original validated image file bytes after transport decoding (64 lowercase hex digits). Parse from the right to support colons in session IDs. Each vision request reads one image, `first_seq=last_seq=msgSeq`, with `att:<sha256hex(attachment_ref)>` in `refs_json`. Verify full identity against the original message and position in the admission transaction, never trusting the digest alone.

- **Persist tool image identity first.** `loop.go:1502–1524` currently commits only text. After `takeToolImages` checks authority, count, format and budget, pass ordered digests to `CommitToolResult` and freeze them with the tool message's `session_id,seq`, Run/call identity and provenance in one transaction. `session_messages.tool_image_digests` is a compact JSON array of 1–4 lowercase 64-hex strings in original order, each validated by Core; NULL for legacy rows or no images. Verify the call and the current Run's actual image. Pixels stay in Run memory, never in messages, hooks or logs. Build authorized fallback input before `withoutToolImages` at `send.go:591`. After restart reuse only proven, unfenced captions; never reconstruct pixels from a digest or substitute a new image.
- **Track the actual wire projection.** After trimming and candidate selection, `agent/envelope.go:495–554` adds `att:` for each direct image and `caption:<64hex>` (artifact digest) for each description to `PurposeMain.refs_json`, including native multimodal delivery with $n=0$. Omit unused images. Both fit the 96-byte `refRE` limit. Include existing refs when checking `MaxEnvelopeRefs`, encoded size and lineage limits. Reject before sending or reproject and revalidate on overflow; never truncate refs alone. Withdrawal hashes the full identity to `att:` and can reach Main directly without a vision subrequest.
- `0055` extends `0004.artifacts.kind` with `vision_caption`. In one transaction `SettleVisionCaption` rechecks fences, settles the answered non-Main request, writes canonical `{attachment_ref,request_id,text}` addressed by session and content digest (UTF-8, ≤16 KiB including framing, accepted caption only), and records two complete `derived_origins(kind='artifact',target_ref=hash)` edges from `attachment` and `request`. Identical captions for different images have distinct wrapped digests. Only authorized projections may read them, never the check-log API by hash. `AppendAnswered` remains Main-only. Never put text in `decision_json`; failure, ambiguity or withdrawal yields no visible caption. Exclude displayed thoughts, hidden reasoning, signatures and Echo from storage and replay in this channel.
- Propagate `source_fences(scope_kind='source',scope_ref='attachment:'||attachment_ref)` through vision refs, artifact edges, Main refs, answer sequence and downstream origins. Check the actual source closure in a consistent snapshot for `rawSourcesFenced` (including physical windows and history splice at `requests.go:414`), `contextEvidenceFenced` / `contextFoldsFenced` in `context_marks.go`, retry, Resume, cache, display and export. Match the actual projected images or artifacts, not any edge in the session. `answered_seq` alone misses vision requests without answer rows. Fail closed on missing edges, missing sources or incomplete closure. Fence before erasing caption bodies and derived caches, retaining minimal audit identity. Only the selected image and its descendants become invalid. A joint answer citing all four becomes unusable; the three independent captions remain available.

### 2.6 D6: Versions, permissions and business receipts

Use the sequential schemas in §4.2 and distinct Host minors in §4.3. Update `IsBotMethod`, `IsGoalMethod`, `IsDispatchMethod`, Roster classification, `DispatchRequired`, attached capabilities, decoding, registration, SDK, Desktop and execution-time enforcement together. Classification is not method authorization. `MethodAvailableAt` only compares negotiated versions. Never add methods to a published minor or change `host-api-v1.1..v1.20.json`.

Reserve global commands through `RunGlobalDurable`. In the Home business transaction persist `NativeCommandID(namespace,command,Home incarnation)`, actor, action, `contract_minor`, intent digest and the original content-free outcome in `bot_dispatch_commands`. This includes `goal.createV2` with random IDs, budget supplements, envelopes, Roster and publication. On retry verify identity and intent and restore the original method-specific result, not mutable Goal/Seat state. In `internal/daemon/bot_receipts.go` recover by method and original Home before generic orphan handling. Only absent proof yields `outcome_unknown`. Global `host_command_receipts` and Home reside in different databases; the global record alone is not a second witness. Checkout apply relies only on the Target-local receipt.

## 3. Equations, units and code owners

### 3.1 Five-Way Authority Intersection and Dual-Bound Check Derivation (`session.verifyDerivedOrderAgainstEnvelope`)

$$
\text{Authority}_{\text{eff}} = \text{Auth}_{\text{Principal}} \cap \text{Auth}_{\text{OrderGrant}} \cap \text{Auth}_{\text{WorkspaceTrust}} \cap \text{Auth}_{\text{ProfileCeiling}} \cap \text{Auth}_{\text{HarnessCap}}
$$

For an order $o$ derived under active Envelope $\mathcal{E}$ (inheriting $o.\text{Issuer} = \mathcal{E}.\text{ClientID}$, $o.\text{GoalID} = \mathcal{E}.\text{GoalID}$, and Core-managed `work_unit_id`):

$$
\text{ValidDerived}(o, \mathcal{E}, t) \iff \begin{cases}
\mathcal{E}.\text{state} = \text{'active'} \;\land\; t < \min(D_g, E_{\text{env}}) \;\land\; o.\text{BindingID} = \mathcal{E}.\text{BindingID} \\
\text{PathSubset}(o.\text{Paths},\ \mathcal{E}.\text{AllowedPaths}) \;\land\; \text{PathDisjoint}(o.\text{Paths},\ \mathcal{E}.\text{ProtectedPaths}) \\
o.\text{Profile} \in \mathcal{E}.\text{AllowedProfiles} \;\land\; o.\text{Harness} \in \mathcal{E}.\text{AllowedHarnesses} \\
\text{rank}(o.\text{CognitionMode}) \le \text{rank}(\mathcal{E}.\text{MaxCognitionMode}) \;\land\; (o.\text{Limits.ExternalFallback} \implies \mathcal{E}.\text{MaxPerOrderLimits.ExternalFallback}) \\
\forall c \in \mathcal{C}_{\text{int}}:\ 0 \le o.\text{Limits}_c \le \mathcal{E}.\text{MaxPerOrderLimits}_c \\
o.\text{GuardChecks} \subseteq \mathcal{E}.\text{AllowedChecks} \;\land\; \big(\neg\text{IsReadOnly}(o) \implies \mathcal{E}.\text{GuardChecks} \subseteq o.\text{GuardChecks}\big)
\end{cases}
$$

All rows are conjunctive. First check all §2.2 identities, path normalization and validity. $D_g,E_{env},t$ are UTC milliseconds. Read only within `AllowedPaths ∪ ReadOnlyPaths`; intersect writes with Seat paths as well. Subtract only signed, permissible §2.1 exceptions from protected paths. Read-only orders have an empty write set. Also require `o.GuardChecks ⊆ o.AllowedChecks ⊆ envelope.AllowedChecks`. `run_pinned_checks` may use only approved members; Goal Acceptance must also stay within its approved set. Without an envelope a human signs the same ceilings.

### 3.2 One allocator, scoped exclusion of replaced reservations

`session.AvailableBudget` serves `ClaimGoal`, `dispatchCapacity`, `settleStagedDispatch` and budget views. Scope $x$ is Goal lifetime, applicable `(RoutineGrant,Episode)`, `(RoutineGrant,UTC window)` and Seat lifetime. Freeze membership at Claim/first reservation, never move settlement across midnight. Dimension $d$ covers `attempts,requests,tools,active_ms` for control and native orders; V2 OMP uses `attempts,ext_dispatches,ext_wall_ms`, never invented native token usage. Counts are integers and time is milliseconds. Only a zero Seat soft limit omits that layer. A zero hard limit disables that resource. Preserve signed V1 mappings; new V2 dimensions require explicit approval.

$$
R_{x,d}^{\neg B}=\sum_{a\in LiveAttempts(x)}Q_{a,d}
 +\sum_{k\in (Conditional(x)\cup Held(x))\setminus B}Q_{k,d},\quad
A_{x,d}^{\neg B}=L_{x,d}-S_{x,d}-U_{x,d}-R_{x,d}^{\neg B},\qquad
\forall x,d:\ \sum_{j\in B\cap x}Q_{j,d}\le A_{x,d}^{\neg B}.
$$

$L,S,U,R,Q$ mean effective limit, settled, unknown hold, live reservation and per-item cap. $B$ identifies the exact replaced rows. A new Claim or initial admission excludes no existing rows. Settle the handing-off Attempt into $S,U$ before computing promotion in the same transaction, or use an equivalent atomic projection (`goal_decision.go:223,246,299`). Never subtract a whole Attempt again after charging it. Lock out further Attempt spend before relying on handoff at staging. `routine_campaign_usage` already includes live or settled dispatch contributions and settled control usage. Deduplicate by `attempt_id/dispatch_id`; add outstanding control reservations only once. Commit only if all scopes, authority, deadlines and paths pass. Example: cap 10, spent 2, sibling holds 6. Claim at most 2, not 8; promoting that same 2 must not charge it twice.

### 3.3 Settle deltas and release physical holds independently

**Cleanup must not depend on erased text.** From A, `ClaimDispatch`, `settleDispatchBudget` and later C's `ReconcileFrozenDispatch` read `bot_dispatch_reservations.(max_requests,max_tools,max_ms,max_verify_ms)` by `dispatch_id` and Episode in the transaction, plus `max_ext_dispatches,max_ext_ms` from C. This is the sole authority for $Q_d$. V2 `limits` in `dispatch_private_delete` projects only known numbers for compatibility diagnostics. Never copy unknown keys or rehash or authorize from this projection. Freeze and investigate missing or mismatched reservations; do not assume zero. `cancelling/reconciling` can renew a separate bounded cleanup lease, never execution authority. Inspect, clean up and settle without another Start.

$$
E_{ms}=\min(Q_{ms},\max(0,observed\_wall\_ms)),\qquad overrun_{ms}=\max(0,observed\_wall\_ms-Q_{ms}).
$$

$$
(S'_d,U'_d,state')=\begin{cases}
(0,0,\mathrm{released}) & zeroStart\land u\land e\\
(E_d,0,\mathrm{settled}) & \neg zeroStart\land u\land e\\
(E_d,Q_d-E_d,\mathrm{frozen}) & \neg u\\
(E_d,0,\mathrm{frozen}) & u\land\neg e
\end{cases}
\qquad (\Delta S_d,\Delta U_d)=(S'_d-S_d,U'_d-U_d).
$$

`session.settleDispatchBudget` and `Store.ReconcileFrozenDispatch` share this transition. $u$ is `usage_known`; $e$ is `effect_confirmed` including cleanup. Old amounts are this reservation's contribution, not Goal totals. Retire the live reservation once; reconcile deltas only. Clamp only billed elapsed time and retain `overrun_ms`. Counts are proven lower bounds; counts above reservation are a protocol error. Retain the observation, block and investigate, never truncate it into valid spend. Valid unknown rows conserve $S'_d+U'_d=Q_d$. Synthetic disconnect sets $E=0,U'=Q$ with observed time in `provisional_ms` only. An authoritative zero-start receipt reverses all holds. If 2 known and 3 unknown settle to 4, post $(+2,-3)$, not another 4. `usage_known=1,effect_confirmed=0` holds no additional quota but keeps physical exclusion.

### 3.4 Current acceptance vs. historical progress (`session.ReduceGoal`)

$$
1\le K\le62,\quad W_{want}=2^K-1,\quad W_{now}=W(DeliveryOID,ContractRev,ApprovalEpoch),\quad
newBits=W_{now}\mathbin{\&}\neg highWater,\quad highWater'=highWater\mathbin{\vert}W_{now}.
$$

Number only Goal criteria and mask to $K$ bits. A uses designated C; text uses current authorized result identity. Completion requires current $W_{now}=W_{want}$, no pending publication, live writer or unconfirmed effect and §4.1. Never OR passes across commits. `goal_episodes.high_water` only suppresses repeated progress; a changed contract requires a fresh acceptance baseline. Reduce each **settled decision batch** once by identity. Reset on new bits, a published tree change or a valid same-unit drift revision (fewer than two consecutive drifts); otherwise increment. Use Attempt ID for a real no-order decision. Waiting for siblings, pagination and redelivery are not decisions. `no_change`, new parents alone and repeated reports are not progress. At three consecutive misses with no live work, block as `stall_no_progress`.

### 3.5 Fan-out, prompt cost and merge queues

$$
N_{emit}\le4\cdot8=32\quad(\text{per sender per turn}),\qquad N_{root}+N_{new}-N_{coalesced}\le1000-N_{directReserve}.
$$

In `internal/session/worker_messages.go` use the actual Root count in a single write transaction to coalesce, reserve direct capacity and admit or reject the whole fan-out. With 32 senders, 1,024 rows are possible. Append tail deltas only; preserve the stable prompt prefix. Limit fact injection to `min(1024, remaining ViewCap)` local `window.Estimate` units; never ACK omitted messages. Measure injected units, cache hits and actual Usage per page. Local estimates are not billable tokens. Given median work time $T_w$ and serial merge-check time $C_m$ in the same units, suggest $\min(8,\max(1,\lfloor T_w/C_m\rfloor))$ slots. Use 1 without samples or for $C_m\le0$. This is a heuristic, neither a throughput guarantee nor authority to exceed worker limits.

## 4. Reduction, versioned migrations and external contracts

### 4.1 Decision order in `ReduceGoal`

First append facts, update accounting and holds, and emit required alerts. Then choose a scheduling decision in priority order. With `active_attempt`, only its fenced completion or cancellation path may finalize it. Asynchronous receipts never clear its owner or issue another Claim. Preserve `0040` constraints on `ready ⇔ due_ms IS NOT NULL` and `active_attempt`. `N_live` includes staged, executing, cleaning and unresolved publication operations.

**Waiting is not stopping.** Store all three waits as `desired='active', state='paused', due_ms=NULL` with distinct reasons. Preserve them in `readGoal` and `GoalViewV2`. While healthy slots are running, use only `waiting_dispatch` among the three waits; never switch those slots to a human or reconciliation wait. `waiting_publish` needs a human, `waiting_reconcile` needs evidence. Neither claims a model turn, counts a stall or revokes authority. Reserve `blocked` for actual stops. `NextDispatchDue` and publication/reconciliation workers reclaim expired leases and handle cancellation and bounded retries without depending on a model due time. `waitAvailable` no longer treats every frozen row as a global ban.

**Every mutation needs an exit.** B already implements the single-slot subset of reduction. On merge settlement, revocation of the last authorized slot or C envelope stop, SQL marks affected waiting Goals `ready / reduce_pending` with `due_ms`. Cancel unissued publications before revoking grants, preserve issued evidence and recheck aggregate facts last, independent of SQLite trigger ordering. This is a model-free reduction obligation, never permission to claim a model. Normal writers reduce at transaction end; restart scanning and `ClaimGoal` must drain residual markers before budget checks. With an active Attempt its fenced finalizer reduces concurrent revocation and completion. Recovery also scans old waits with no valid object. **Accounting reconciliation, top-ups, manual decisions and final receipts** each re-reduce in the same transaction. Revalidate original authority, policy and deadlines before leaving a wait. Never require an invalid `resume` from `blocked`.

| Priority fact | Decision and wake source |
|---|---|
| Real pause, cancellation, safety block or loss of Goal authority | Stop new actions, clean up and verify issued effects. Order or envelope revocation stops the affected work only; evaluate remaining facts below. |
| Only unresolved effects, `issuing/outcome_unknown` or `budget_unknown` remain and no independent action is possible | `paused / waiting_reconcile`; retain the relevant hold and alert. Probe actively or use explicit human resolution. If healthy work remains, isolate only the affected scope and continue below. |
| Certified candidate | With valid approval prefer model-free `VerifyAndPublishDeliveryRef`, still checking cleanup, expiry and verification budget. In manual mode with no approval pending issue or running sibling, enter `paused / waiting_publish`. Never write `budget_exhausted` just to wait for a human. |
| Current acceptance met, `N_live=0`, no unresolved effects | Record final evidence and explicitly archive the terminal tail in the transaction, not as model delivery. `continuous → completed`; `watch` settles the Episode and returns to `waiting_event`. Reconcile outstanding usage separately. |
| `watch` with no active Episode | `waiting_event`; a supplement is not an event and cannot create an empty Episode. |
| Unread `result_seq > consumed_seq` (including unpaged older results) and an affordable turn | `ready`; next Claim resumes from the contiguous watermark, even if this turn also dispatched a new batch. |
| No new action with `N_live>0`, or funds only temporarily held by siblings | `paused / waiting_dispatch`, no stall. Recompute on sibling completion, revocation, durable retry or reconciliation. |
| Nothing valid to wait for | If there is neither authority to continue nor an approvable candidate, stop as `blocked / dispatch_revoked` or `envelope_revoked`. Holds alone lead to `waiting_reconcile`, actual exhaustion to `budget_exhausted / budget_<dimension>`, and stalls follow §3.4. Return to `ready` for other affordable actions only. |

### 4.2 SQLite `0051`–`0055`: one version and standalone DOWN per slice

Extractable design SQL follows. Each pair gives bodies for `internal/migrate/sql/<name>.sql` and `internal/migrate/sql/down/<name>.down.sql`; the migrator owns transactions and `user_version`. Enable FKs and verify with `recursive_triggers=0`. Allow lossless DOWN only; failing a temporary `keep_*` CHECK rolls back the version. Never erase evidence to downgrade. Quiesce claims for upgrade. Complete backfill and verification before advertising new features; older Targets cannot accept new contracts.

Preserve the outer `?1 < 46 OR …` in `checkCognitionSchema` at `internal/migrate/migrate.go:341`. A–C retain both old indexes. **Replace** only the old two-index predicate **in D**; E adds the last line. Never import E into A. Each slice also adds its own `?1 < version OR …` column, table, trigger and index definition checks in the same commit. Validate index key order and WHERE semantics in addition to name and partial/unique flags; check old versions against their original contracts.

```text
((?1<54 AND (SELECT count(*) FROM pragma_index_list('bot_dispatches')
 WHERE name IN ('idx_dispatch_live','idx_dispatch_worker') AND "unique"=1 AND partial=1)=2)
 OR (?1>=54 AND (SELECT count(*) FROM pragma_index_list('bot_dispatches')
 WHERE name IN ('idx_dispatch_goal_slot','idx_dispatch_batch') AND "unique"=1 AND partial=1)=2
 AND EXISTS(SELECT 1 FROM pragma_index_list('bot_dispatches') WHERE name='idx_dispatch_owner' AND "unique"=0 AND partial=1)
 AND NOT EXISTS(SELECT 1 FROM pragma_index_list('bot_dispatches') WHERE name IN ('idx_dispatch_live','idx_dispatch_worker'))))
AND (?1<55 OR EXISTS(SELECT 1 FROM pragma_index_list('bot_dispatches') WHERE name='idx_dispatch_seat_live' AND "unique"=1 AND partial=1))
```

#### Slice A · `0051_candidate_verification`

No publication, envelope, batch or Seat dependency. For V2 non-answer acceptance store explicit empty `0047.final_digest`; do not infer version. After withdrawal, clean up from reservation and content-free identities rather than rehashing erased text.

**UP**

```sql
ALTER TABLE goals ADD COLUMN acceptance_version INTEGER NOT NULL DEFAULT 1 CHECK(acceptance_version IN (1,2));

ALTER TABLE bot_work_orders ADD COLUMN spec_version INTEGER NOT NULL DEFAULT 1 CHECK(spec_version IN (1,2));

ALTER TABLE bot_dispatch_commands ADD COLUMN contract_minor INTEGER NOT NULL DEFAULT 0 CHECK(contract_minor=0 OR contract_minor>=21);

ALTER TABLE dispatch_tickets ADD COLUMN spec_version INTEGER NOT NULL DEFAULT 1 CHECK(spec_version IN (1,2));
ALTER TABLE dispatch_tickets ADD COLUMN acceptance_mode TEXT NOT NULL DEFAULT 'final_sha256' CHECK(acceptance_mode IN ('final_sha256','checks','report_keys'));
ALTER TABLE dispatch_tickets ADD COLUMN base_oid TEXT NOT NULL DEFAULT '';
ALTER TABLE dispatch_tickets ADD COLUMN created_ms INTEGER NOT NULL DEFAULT 0 CHECK(created_ms>=0);
ALTER TABLE dispatch_tickets ADD COLUMN candidate_tree TEXT NOT NULL DEFAULT '';
ALTER TABLE dispatch_tickets ADD COLUMN candidate_oid TEXT NOT NULL DEFAULT '';
ALTER TABLE dispatch_tickets ADD COLUMN seal_state TEXT NOT NULL DEFAULT 'none' CHECK(seal_state IN ('none','prepared','verified','pinned','blocked','outcome_unknown'));
ALTER TABLE dispatch_tickets ADD COLUMN certificate TEXT CHECK(certificate IS NULL OR (json_valid(certificate) AND json_type(certificate)='object' AND length(CAST(certificate AS BLOB))<4096));

ALTER TABLE dispatch_tickets ADD COLUMN acceptance_certificate TEXT CHECK(acceptance_certificate IS NULL OR (json_valid(acceptance_certificate) AND json_type(acceptance_certificate)='object' AND length(CAST(acceptance_certificate AS BLOB))<4096));

ALTER TABLE bot_dispatch_reservations ADD COLUMN max_verify_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_verify_ms BETWEEN 0 AND 86400000);
ALTER TABLE dispatch_tickets ADD COLUMN worker_started_ms INTEGER NOT NULL DEFAULT 0 CHECK(worker_started_ms>=0);
ALTER TABLE dispatch_tickets ADD COLUMN verify_remaining_ms INTEGER NOT NULL DEFAULT 0 CHECK(verify_remaining_ms BETWEEN 0 AND 86400000);
ALTER TABLE dispatch_tickets ADD COLUMN verify_step TEXT CHECK(verify_step IS NULL OR (json_valid(verify_step) AND json_type(verify_step)='object'));

DROP TRIGGER dispatch_private_delete;
CREATE TRIGGER dispatch_private_delete AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active'
  AND order_id IN (SELECT order_id FROM bot_work_orders WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref));
 -- Only trusted identity and numeric cleanup inputs survive. Never copy unknown V2 keys.
 UPDATE bot_work_orders SET spec=CASE WHEN spec_version=1 THEN json_set(spec,'$.objective','', '$.paths',json('[]'))
  ELSE json_object('goalId',goal_id,'bindingId',binding_id,'harness',CASE json_extract(spec,'$.harness') WHEN 'omp' THEN 'omp' WHEN 'lcx' THEN 'lcx' END,
   'limits',json_object('maxRequests',CAST(json_extract(spec,'$.limits.maxRequests') AS INTEGER),
    'maxTools',CAST(json_extract(spec,'$.limits.maxTools') AS INTEGER),
    'maxWallMs',CAST(json_extract(spec,'$.limits.maxWallMs') AS INTEGER),
    'verifyMs',CAST(json_extract(spec,'$.limits.verifyMs') AS INTEGER),
    'deadlineMs',CAST(json_extract(spec,'$.limits.deadlineMs') AS INTEGER))) END
  WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
 UPDATE bot_dispatch_instructions SET body='' WHERE dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref));
 UPDATE goals SET
  objective=CASE WHEN NEW.scope_kind='privacy' THEN '' ELSE objective END,
  acceptance=CASE WHEN NEW.scope_kind='privacy' THEN '{}' ELSE acceptance END,
  state=CASE WHEN active_attempt IS NOT NULL THEN 'recovering' WHEN state IN ('completed','failed','cancelled') THEN state ELSE 'blocked' END,
  reason='session_fenced',due_ms=NULL,revision=revision+1
  WHERE acceptance_version=2 AND (reason<>'session_fenced' OR (NEW.scope_kind='privacy' AND (objective<>'' OR acceptance<>'{}')))
   AND goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
    UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
    UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
END;
```

**DOWN**

```sql
CREATE TEMP TABLE keep_51(ok INTEGER CHECK(ok=1));
INSERT INTO keep_51 SELECT
 NOT EXISTS(SELECT 1 FROM goals WHERE acceptance_version<>1)
 AND NOT EXISTS(SELECT 1 FROM bot_work_orders WHERE spec_version<>1)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=21)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_reservations WHERE max_verify_ms<>0)
 AND NOT EXISTS(SELECT 1 FROM dispatch_tickets WHERE worker_started_ms<>0 OR verify_remaining_ms<>0 OR verify_step IS NOT NULL OR spec_version<>1 OR acceptance_mode<>'final_sha256' OR base_oid<>'' OR created_ms<>0 OR candidate_tree<>'' OR candidate_oid<>'' OR seal_state<>'none' OR certificate IS NOT NULL OR acceptance_certificate IS NOT NULL);
DROP TABLE keep_51;

DROP TRIGGER dispatch_private_delete;
CREATE TRIGGER dispatch_private_delete AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref));
 UPDATE bot_work_orders SET spec=json_set(spec,'$.objective','', '$.paths',json('[]')) WHERE goal_id IN
  (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
 UPDATE bot_dispatch_instructions SET body='' WHERE dispatch_id IN
  (SELECT d.dispatch_id FROM bot_dispatches d JOIN bot_work_orders o USING(order_id) WHERE json_extract(o.spec,'$.objective')='');
END;

ALTER TABLE dispatch_tickets DROP COLUMN verify_step;
ALTER TABLE dispatch_tickets DROP COLUMN verify_remaining_ms;
ALTER TABLE dispatch_tickets DROP COLUMN worker_started_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN max_verify_ms;
ALTER TABLE dispatch_tickets DROP COLUMN acceptance_certificate;
ALTER TABLE dispatch_tickets DROP COLUMN certificate;
ALTER TABLE dispatch_tickets DROP COLUMN seal_state;
ALTER TABLE dispatch_tickets DROP COLUMN candidate_oid;
ALTER TABLE dispatch_tickets DROP COLUMN candidate_tree;
ALTER TABLE dispatch_tickets DROP COLUMN created_ms;
ALTER TABLE dispatch_tickets DROP COLUMN base_oid;
ALTER TABLE dispatch_tickets DROP COLUMN acceptance_mode;
ALTER TABLE dispatch_tickets DROP COLUMN spec_version;
ALTER TABLE bot_dispatch_commands DROP COLUMN contract_minor;
ALTER TABLE bot_work_orders DROP COLUMN spec_version;
ALTER TABLE goals DROP COLUMN acceptance_version;
```

#### Slice B · `0052_delivery_publication`

Manual approval uses `manual_approval_id=operation_id` referencing a `bot_dispatch_commands` publication receipt in the same transaction. The execution grant is not current approval. B requires manual approval; C adds the envelope and enforces exactly one source. Use a new operation on redispatch or rebase. Target serializes ref writes by repository identity; Home indexes exclude only local contention. Unresolved apply requires stable `apply_checkout` and bounded path-free `apply_proof`.

**UP**

```sql
CREATE TABLE bot_dispatch_merges (
 merge_id TEXT PRIMARY KEY, operation_id TEXT NOT NULL UNIQUE,
 goal_id TEXT NOT NULL, episode_id TEXT NOT NULL,
 dispatch_id TEXT NOT NULL REFERENCES bot_dispatches(dispatch_id),
 binding_id TEXT NOT NULL REFERENCES bot_workspace_bindings(binding_id),
 manual_approval_id TEXT REFERENCES bot_dispatch_commands(operation_id)
  CHECK(manual_approval_id IS NULL OR manual_approval_id=operation_id),
 target_ref TEXT NOT NULL, source_commit TEXT NOT NULL, source_tree TEXT NOT NULL,
 expected_old_oid TEXT NOT NULL DEFAULT '', candidate_oid TEXT NOT NULL DEFAULT '', candidate_tree TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL CHECK(state IN ('staged','queued','verifying','issuing','applied','no_change',
  'superseded_base','conflict','check_failed','outcome_unknown','cancelled','blocked')),
 reason TEXT NOT NULL DEFAULT '',
 certificate TEXT CHECK(certificate IS NULL OR (json_valid(certificate) AND json_type(certificate)='object' AND length(CAST(certificate AS BLOB))<4096)),
 acceptance_certificate TEXT CHECK(acceptance_certificate IS NULL OR (json_valid(acceptance_certificate) AND json_type(acceptance_certificate)='object' AND length(CAST(acceptance_certificate AS BLOB))<4096)),
 owner TEXT NOT NULL DEFAULT '', fence INTEGER NOT NULL DEFAULT 0 CHECK(fence>=0),
 lease_ms INTEGER NOT NULL DEFAULT 0 CHECK(lease_ms>=0), created_ms INTEGER NOT NULL, settled_ms INTEGER,
 publish_deadline_ms INTEGER NOT NULL CHECK(publish_deadline_ms>created_ms),
 FOREIGN KEY(goal_id,episode_id) REFERENCES goal_episodes(goal_id,episode_id),
 CHECK((state IN ('staged','queued','verifying','issuing','outcome_unknown'))=(settled_ms IS NULL)),
 CHECK(state NOT IN ('issuing','applied') OR (expected_old_oid<>'' AND candidate_oid<>'' AND candidate_tree<>'' AND certificate IS NOT NULL))
) STRICT;
CREATE UNIQUE INDEX idx_dispatch_merge_active ON bot_dispatch_merges(dispatch_id)
 WHERE state IN ('staged','queued','verifying','issuing','outcome_unknown','applied','no_change');
CREATE UNIQUE INDEX idx_merge_ref_owner ON bot_dispatch_merges(binding_id,target_ref)
 WHERE state IN ('verifying','issuing','outcome_unknown');
CREATE INDEX idx_dispatch_merge_goal ON bot_dispatch_merges(goal_id,state,created_ms);

ALTER TABLE bot_dispatch_merges ADD COLUMN verify_remaining_ms INTEGER NOT NULL DEFAULT 0 CHECK(verify_remaining_ms BETWEEN 0 AND 86400000);
ALTER TABLE bot_dispatch_merges ADD COLUMN verify_step TEXT CHECK(verify_step IS NULL OR (json_valid(verify_step) AND json_type(verify_step)='object'));

CREATE TRIGGER merge_manual_required BEFORE INSERT ON bot_dispatch_merges
WHEN NEW.manual_approval_id IS NULL BEGIN
 SELECT RAISE(ABORT,'manual publication approval required');
END;
CREATE TRIGGER merge_approval_identity BEFORE INSERT ON bot_dispatch_merges
WHEN NEW.manual_approval_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands
 WHERE operation_id=NEW.manual_approval_id AND action='bot.dispatch.merge' AND contract_minor>=22) BEGIN
 SELECT RAISE(ABORT,'unrecognized publication approval');
END;
CREATE TRIGGER merge_approval_immutable BEFORE UPDATE OF manual_approval_id,operation_id,dispatch_id,goal_id,episode_id,binding_id,target_ref,source_commit,source_tree,publish_deadline_ms ON bot_dispatch_merges BEGIN
 SELECT RAISE(ABORT,'immutable publication identity');
END;
CREATE TRIGGER merge_terminal_wake AFTER UPDATE OF state ON bot_dispatch_merges
WHEN OLD.settled_ms IS NULL AND NEW.settled_ms IS NOT NULL BEGIN
 UPDATE goals SET state='ready',due_ms=CAST(unixepoch('subsec')*1000 AS INTEGER),reason='reduce_pending',revision=revision+1
  WHERE goal_id=NEW.goal_id AND episode_id=NEW.episode_id AND state='paused' AND desired='active' AND reason IN ('waiting_dispatch','waiting_publish','waiting_reconcile');
END;

DROP TRIGGER dispatch_grant_stop;
CREATE TRIGGER dispatch_grant_stop AFTER UPDATE OF state ON bot_execution_grants
WHEN NEW.state='revoked' AND OLD.state='active' BEGIN
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE grant_id=NEW.grant_id AND state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='grant_revoked',control_revision=control_revision+1
  WHERE grant_id=NEW.grant_id AND state IN ('staged','queued','admitting','running','reconciling');
 UPDATE goals SET state='blocked',reason='dispatch_revoked',revision=revision+1
  WHERE acceptance_version=1 AND state='paused' AND reason='waiting_dispatch' AND goal_id IN
   (SELECT goal_id FROM bot_dispatches WHERE grant_id=NEW.grant_id AND state='cancelling');

 UPDATE goals SET state='ready',due_ms=CAST(unixepoch('subsec')*1000 AS INTEGER),reason='reduce_pending',revision=revision+1
  WHERE acceptance_version=2 AND state='paused' AND desired='active' AND reason IN ('waiting_dispatch','waiting_publish','waiting_reconcile')
   AND EXISTS(SELECT 1 FROM bot_dispatches d WHERE d.grant_id=NEW.grant_id AND d.goal_id=goals.goal_id
    AND (d.state IN ('cancelling','cancelled') OR (goals.reason='waiting_publish' AND d.state='succeeded' AND d.episode_id=goals.episode_id)))
   AND NOT EXISTS(SELECT 1 FROM bot_dispatches s JOIN bot_execution_grants a USING(grant_id)
    WHERE s.goal_id=goals.goal_id AND a.state='active' AND s.state IN ('staged','queued','admitting','running','reconciling'))
   AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges m WHERE m.goal_id=goals.goal_id AND m.settled_ms IS NULL);
END;

ALTER TABLE host_command_receipts ADD COLUMN apply_checkout TEXT;
ALTER TABLE host_command_receipts ADD COLUMN apply_state TEXT CHECK(apply_state IN ('issuing','applied','partial','outcome_unknown','unchanged','resolved'));
ALTER TABLE host_command_receipts ADD COLUMN apply_proof TEXT
 CHECK(apply_proof IS NULL OR (json_valid(apply_proof) AND json_type(apply_proof)='object' AND length(CAST(apply_proof AS BLOB))<=4096))
 CHECK(apply_state IS NULL OR (method='worktrees.verifyAndApply' AND coalesce(length(apply_checkout),0)>0 AND apply_proof IS NOT NULL AND
  CASE apply_state WHEN 'issuing' THEN phase='admitted' AND disposition='cleanup_pending'
   WHEN 'partial' THEN phase='settled' AND disposition='outcome_unknown'
   WHEN 'outcome_unknown' THEN phase='settled' AND disposition='outcome_unknown'
   ELSE phase IN ('settled','tombstone') AND disposition='' END));

CREATE UNIQUE INDEX idx_apply_unresolved ON host_command_receipts(apply_checkout)
 WHERE apply_state IN ('issuing','partial','outcome_unknown');
CREATE TRIGGER apply_keep_proof BEFORE UPDATE ON host_command_receipts
WHEN OLD.apply_state IN ('issuing','partial','outcome_unknown') AND
 (NEW.apply_state IS NULL OR NEW.apply_checkout IS NOT OLD.apply_checkout OR NEW.apply_proof IS NOT OLD.apply_proof
  OR (OLD.apply_state IN ('partial','outcome_unknown') AND NEW.apply_state NOT IN ('partial','outcome_unknown','resolved'))) BEGIN
 SELECT RAISE(ABORT,'preserve checkout evidence');
END;
CREATE TRIGGER apply_keep_unresolved BEFORE DELETE ON host_command_receipts
WHEN OLD.apply_state IN ('issuing','partial','outcome_unknown') BEGIN
 SELECT RAISE(ABORT,'checkout requires reconciliation');
END;

CREATE TRIGGER merge_goal_stop AFTER UPDATE OF state,desired ON goals WHEN NEW.desired<>'active' OR NEW.state IN ('blocked','cancelled','failed','completed','budget_exhausted') BEGIN
 UPDATE bot_dispatch_merges SET state='cancelled',reason='goal_stopped',fence=fence+1,settled_ms=CAST(unixepoch('subsec')*1000 AS INTEGER)
  WHERE state IN ('staged','queued','verifying') AND goal_id=NEW.goal_id;
END;

CREATE TRIGGER merge_grant_stop AFTER UPDATE OF state ON bot_execution_grants WHEN NEW.state='revoked' AND OLD.state='active' BEGIN
 UPDATE bot_dispatch_merges SET state='cancelled',reason='grant_revoked',fence=fence+1,settled_ms=CAST(unixepoch('subsec')*1000 AS INTEGER)
  WHERE state IN ('staged','queued','verifying') AND dispatch_id IN
   (SELECT dispatch_id FROM bot_dispatches WHERE grant_id=NEW.grant_id);
END;

CREATE TRIGGER merge_private_stop AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_dispatch_merges SET state='cancelled',reason='session_fenced',fence=fence+1,settled_ms=CAST(unixepoch('subsec')*1000 AS INTEGER)
  WHERE state IN ('staged','queued','verifying') AND goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
END;
```

**DOWN**

```sql
CREATE TEMP TABLE keep_52(ok INTEGER CHECK(ok=1));
INSERT INTO keep_52 SELECT
 NOT EXISTS(SELECT 1 FROM bot_dispatch_merges)
 AND NOT EXISTS(SELECT 1 FROM goals WHERE reason IN ('reduce_pending','waiting_publish','waiting_reconcile'))
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=22)
 AND NOT EXISTS(SELECT 1 FROM host_command_receipts WHERE method='worktrees.verifyAndApply' OR method='worktrees.resolveApply' OR apply_state IS NOT NULL OR apply_checkout IS NOT NULL OR apply_proof IS NOT NULL);
DROP TABLE keep_52;

DROP TRIGGER dispatch_grant_stop;
CREATE TRIGGER dispatch_grant_stop AFTER UPDATE OF state ON bot_execution_grants
WHEN NEW.state='revoked' AND OLD.state='active' BEGIN
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE grant_id=NEW.grant_id AND state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='grant_revoked',control_revision=control_revision+1
  WHERE grant_id=NEW.grant_id AND state IN ('staged','queued','admitting','running','reconciling');
 UPDATE goals SET state='blocked',reason='dispatch_revoked',revision=revision+1
  WHERE state='paused' AND reason='waiting_dispatch' AND goal_id IN
   (SELECT goal_id FROM bot_dispatches WHERE grant_id=NEW.grant_id AND state='cancelling');
END;
DROP TRIGGER merge_terminal_wake;
DROP TRIGGER merge_approval_identity;
DROP TRIGGER merge_approval_immutable;
DROP TRIGGER merge_manual_required;
DROP TRIGGER merge_private_stop;
DROP TRIGGER merge_grant_stop;
DROP TRIGGER merge_goal_stop;
DROP TRIGGER apply_keep_proof;
DROP TRIGGER apply_keep_unresolved;
DROP INDEX idx_apply_unresolved;

ALTER TABLE host_command_receipts DROP COLUMN apply_proof;
ALTER TABLE host_command_receipts DROP COLUMN apply_state;
ALTER TABLE host_command_receipts DROP COLUMN apply_checkout;

DROP TABLE bot_dispatch_merges;
```

#### Slice C · `0053_delegation_accounting`

Treat legacy `frozen` rows as uncertain without duplicating known contributions. Hold legacy checkouts first; same-version Go verifies historical evidence per §2.3 before releasing proven cleanup. Scan unresolved work at startup and recovery. Reconcile any unmapped unknown control charges in `campaign_ledger` individually, adding only unaccounted deltas. Never guess historical usage. Migrate `routine_campaign_usage` callers to explicit columns in this slice.

**Round-trip scope.** Exact restoration of 347 objects applies to the ten SQL bodies starting from `0050` without relevant business facts. Any legacy `session_id IS NOT NULL` ticket, even successful, initially gets `executor_unconfirmed=effect_unconfirmed=1`. Immediate SQL-only DOWN must refuse. After Target verifies and clears holds, every `keep_*` condition still applies, including unknown balances, open alerts, manual resolution evidence and new commands. Do not erase history to downgrade.

**UP**

```sql
CREATE TABLE bot_delegation_envelopes (
 envelope_id TEXT PRIMARY KEY,
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
 bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id),
 authority_revision INTEGER NOT NULL CHECK(authority_revision>0),
 goal_id TEXT NOT NULL REFERENCES goals(goal_id),
 binding_id TEXT NOT NULL REFERENCES bot_workspace_bindings(binding_id),
 scope_generation INTEGER NOT NULL,
 workspace_id TEXT NOT NULL,
 incarnation TEXT NOT NULL,
 target_ref TEXT NOT NULL DEFAULT '',
 spec TEXT NOT NULL CHECK(json_valid(spec) AND json_type(spec)='object'),
 digest TEXT NOT NULL,
 actor TEXT NOT NULL DEFAULT '',
 client_id TEXT NOT NULL DEFAULT '',
 generation TEXT NOT NULL DEFAULT '',
 expires_ms INTEGER NOT NULL,
 state TEXT NOT NULL DEFAULT 'draft' CHECK(state IN ('draft','active','revoked','expired')),
 reason TEXT NOT NULL DEFAULT '',
 created_ms INTEGER NOT NULL
) STRICT;
CREATE UNIQUE INDEX idx_delegation_active_goal ON bot_delegation_envelopes(goal_id) WHERE state='active';
CREATE INDEX idx_delegation_envelope_goal ON bot_delegation_envelopes(goal_id,binding_id,state);

ALTER TABLE bot_work_orders ADD COLUMN envelope_id TEXT REFERENCES bot_delegation_envelopes(envelope_id);
ALTER TABLE bot_work_orders ADD COLUMN work_unit_id TEXT NOT NULL DEFAULT '';
ALTER TABLE bot_work_orders ADD COLUMN contract_rev INTEGER NOT NULL DEFAULT 0 CHECK(contract_rev>=0);

DROP TRIGGER merge_manual_required;
ALTER TABLE bot_dispatch_merges ADD COLUMN envelope_id TEXT REFERENCES bot_delegation_envelopes(envelope_id)
 CHECK((manual_approval_id IS NOT NULL) <> (envelope_id IS NOT NULL));
CREATE TRIGGER merge_envelope_binding BEFORE INSERT ON bot_dispatch_merges
WHEN NEW.envelope_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM bot_delegation_envelopes e
 JOIN bot_work_orders o ON o.envelope_id=e.envelope_id JOIN bot_dispatches d ON d.order_id=o.order_id
 WHERE e.envelope_id=NEW.envelope_id AND e.state='active' AND e.goal_id=NEW.goal_id
 AND e.binding_id=NEW.binding_id AND e.target_ref=NEW.target_ref AND d.dispatch_id=NEW.dispatch_id
 AND d.goal_id=NEW.goal_id AND d.episode_id=NEW.episode_id) BEGIN
 SELECT RAISE(ABORT,'unbound publication envelope');
END;
CREATE TRIGGER merge_envelope_immutable BEFORE UPDATE OF envelope_id ON bot_dispatch_merges BEGIN
 SELECT RAISE(ABORT,'immutable publication envelope');
END;
ALTER TABLE goals ADD COLUMN reconcile_event_revision INTEGER CHECK(reconcile_event_revision IS NULL OR reconcile_event_revision>0);

ALTER TABLE routines ADD COLUMN contract_version INTEGER NOT NULL DEFAULT 1 CHECK(contract_version IN (1,2));

ALTER TABLE campaign_budgets ADD COLUMN unknown_tools INTEGER NOT NULL DEFAULT 0 CHECK(unknown_tools>=0);
ALTER TABLE campaign_budgets ADD COLUMN unknown_attempts INTEGER NOT NULL DEFAULT 0 CHECK(unknown_attempts>=0);
ALTER TABLE campaign_budgets ADD COLUMN max_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_dispatches>=0);
ALTER TABLE campaign_budgets ADD COLUMN max_ext_wall_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_wall_ms>=0);
ALTER TABLE campaign_budgets ADD COLUMN ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(ext_dispatches>=0);
ALTER TABLE campaign_budgets ADD COLUMN ext_wall_ms INTEGER NOT NULL DEFAULT 0 CHECK(ext_wall_ms>=0);
ALTER TABLE campaign_budgets ADD COLUMN unknown_ext_ms INTEGER NOT NULL DEFAULT 0 CHECK(unknown_ext_ms>=0);
ALTER TABLE campaign_budgets ADD COLUMN unknown_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(unknown_ext_dispatches>=0);

ALTER TABLE routine_usage ADD COLUMN unknown_tools INTEGER NOT NULL DEFAULT 0 CHECK(unknown_tools>=0);

ALTER TABLE bot_dispatch_reservations ADD COLUMN usage_known INTEGER NOT NULL DEFAULT 1 CHECK(usage_known IN (0,1));
ALTER TABLE bot_dispatch_reservations ADD COLUMN effect_confirmed INTEGER NOT NULL DEFAULT 1 CHECK(effect_confirmed IN (0,1));
ALTER TABLE bot_dispatch_reservations ADD COLUMN reconciled_from_result_id TEXT;

ALTER TABLE bot_dispatch_reservations ADD COLUMN provisional_ms INTEGER NOT NULL DEFAULT 0 CHECK(provisional_ms>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN overrun_ms INTEGER NOT NULL DEFAULT 0 CHECK(overrun_ms>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN unknown_attempts INTEGER NOT NULL DEFAULT 0 CHECK(unknown_attempts>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN max_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_dispatches>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN max_ext_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_ms>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(ext_dispatches>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN unknown_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(unknown_ext_dispatches>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN ext_wall_ms INTEGER NOT NULL DEFAULT 0 CHECK(ext_wall_ms>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN unknown_ext_ms INTEGER NOT NULL DEFAULT 0 CHECK(unknown_ext_ms>=0);

ALTER TABLE dispatch_tickets ADD COLUMN contract_rev INTEGER NOT NULL DEFAULT 0 CHECK(contract_rev>=0);
ALTER TABLE dispatch_tickets ADD COLUMN effect_unconfirmed INTEGER NOT NULL DEFAULT 0 CHECK(effect_unconfirmed IN (0,1));

CREATE INDEX idx_work_order_envelope ON bot_work_orders(envelope_id) WHERE envelope_id IS NOT NULL;
CREATE INDEX idx_work_order_unit ON bot_work_orders(goal_id,work_unit_id) WHERE work_unit_id<>'';
CREATE INDEX idx_target_omp_hold ON dispatch_tickets(workspace_id) WHERE harness='omp' AND effect_unconfirmed=1;

UPDATE bot_dispatch_reservations SET usage_known=0,effect_confirmed=0,unknown_attempts=1-attempts WHERE state='frozen';
UPDATE campaign_budgets SET unknown_attempts=coalesce((SELECT sum(r.unknown_attempts)
 FROM bot_dispatch_reservations r JOIN bot_dispatches d USING(dispatch_id)
 WHERE d.goal_id=campaign_budgets.goal_id AND r.state='frozen'),0), unknown_tools=coalesce((SELECT sum(r.unknown_tools)
 FROM bot_dispatch_reservations r JOIN bot_dispatches d USING(dispatch_id)
 WHERE d.goal_id=campaign_budgets.goal_id AND r.state='frozen'),0);
-- Quarantine first. Release only from verified local Target evidence, not from Home availability.
ALTER TABLE dispatch_tickets ADD COLUMN effect_resolution TEXT CHECK(effect_resolution IS NULL OR
 (json_valid(effect_resolution) AND json_type(effect_resolution)='object' AND length(CAST(effect_resolution AS BLOB))<=2048));
ALTER TABLE dispatch_tickets ADD COLUMN executor_unconfirmed INTEGER NOT NULL DEFAULT 0
 CHECK(executor_unconfirmed IN (0,1) AND (executor_unconfirmed=0 OR (session_id IS NOT NULL AND effect_unconfirmed=1)));
UPDATE dispatch_tickets SET executor_unconfirmed=1,effect_unconfirmed=1 WHERE session_id IS NOT NULL;
CREATE TRIGGER target_hold_init AFTER INSERT ON dispatch_tickets WHEN NEW.session_id IS NOT NULL BEGIN
 UPDATE dispatch_tickets SET executor_unconfirmed=1,effect_unconfirmed=1
  WHERE home=NEW.home AND dispatch_id=NEW.dispatch_id;
END;
CREATE TRIGGER target_hold_admit BEFORE INSERT ON dispatch_tickets
WHEN NEW.state='preparing' AND EXISTS(SELECT 1 FROM dispatch_tickets t WHERE t.workspace_id=NEW.workspace_id
 AND ((t.harness='omp' AND (t.effect_unconfirmed=1 OR t.state IN ('preparing','running')))
 OR (NEW.harness='omp' AND (t.executor_unconfirmed=1 OR t.state IN ('preparing','running'))))) BEGIN
 SELECT RAISE(ABORT,'shared workspace busy');
END;
CREATE TRIGGER target_hold_issue BEFORE INSERT ON dispatch_effects
WHEN NEW.stage='issuing' AND NEW.effect IN ('acp_launch','acp_session','acp_prompt') BEGIN
 SELECT CASE WHEN NOT EXISTS(SELECT 1 FROM dispatch_tickets t WHERE t.home=NEW.home AND t.dispatch_id=NEW.dispatch_id
  AND t.harness='omp' AND t.state IN ('preparing','running') AND NOT EXISTS(
   SELECT 1 FROM dispatch_tickets s WHERE s.workspace_id=t.workspace_id AND (s.home<>t.home OR s.dispatch_id<>t.dispatch_id)
    AND ((s.harness='omp' AND s.effect_unconfirmed=1) OR s.executor_unconfirmed=1 OR s.state IN ('preparing','running')))) THEN RAISE(ABORT,'shared workspace not exclusive') END;
 UPDATE dispatch_tickets SET effect_unconfirmed=1 WHERE home=NEW.home AND dispatch_id=NEW.dispatch_id;
END;

DROP VIEW routine_campaign_usage;
CREATE VIEW routine_campaign_usage AS
 SELECT grant_id,episode_id,window_ms,attempt_id,NULL AS dispatch_id,attempts,
  requests+unknown_requests AS requests, tools+unknown_tools AS tools, active_ms+unknown_ms AS active_ms,
  0 AS ext_dispatches, 0 AS ext_wall_ms FROM routine_usage
 UNION ALL
 SELECT grant_id,episode_id,window_ms,NULL,dispatch_id,
  CASE WHEN state IN ('conditional','held') THEN 1 ELSE attempts+unknown_attempts END,
  CASE WHEN state IN ('conditional','held') THEN max_requests ELSE requests+unknown_requests END,
  CASE WHEN state IN ('conditional','held') THEN max_tools ELSE tools+unknown_tools END,
  CASE WHEN state IN ('conditional','held') THEN max_ms ELSE active_ms+unknown_ms END,
  CASE WHEN state IN ('conditional','held') THEN max_ext_dispatches ELSE ext_dispatches+unknown_ext_dispatches END,
  CASE WHEN state IN ('conditional','held') THEN max_ext_ms ELSE ext_wall_ms+unknown_ext_ms END
 FROM bot_dispatch_reservations WHERE grant_id IS NOT NULL AND state<>'released';

DROP TRIGGER notification_goal;
CREATE TRIGGER notification_goal AFTER UPDATE OF state,reason ON goals WHEN OLD.state<>NEW.state OR OLD.reason<>NEW.reason OR NEW.reason='session_fenced' BEGIN
 UPDATE notification_deliveries SET state='suppressed',reason='goal_changed',revision=revision+1,due_ms=NULL
 WHERE event_id IN (SELECT event_id FROM notification_events WHERE goal_id=NEW.goal_id AND
  ((source_kind='goal' AND (event_type<>'goal.reconciliation_required' OR NEW.reconcile_event_revision IS NULL
    OR source_revision<>NEW.reconcile_event_revision)) OR (source_kind='card' AND NEW.state='cancelled')
    OR NEW.desired='cancelled' OR NEW.reason='session_fenced'))
 AND state IN ('queued','retry_wait','delivery_unknown');
 INSERT OR IGNORE INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,binding_id,session_id,goal_id)
 SELECT 'goal',NEW.goal_id,NEW.revision,
 CASE WHEN NEW.reason='stall_no_progress' THEN 'goal.stalled'
      WHEN NEW.reason IN ('effect_outcome_unknown','budget_unknown','effect_unconfirmed','merge_partial') THEN 'goal.reconciliation_required'
      ELSE 'goal.'||NEW.state END,
 NEW.bot_id,NEW.authority_revision,NEW.binding_id,NEW.control_session_id,NEW.goal_id
 WHERE NEW.state IN ('completed','blocked','budget_exhausted')
 AND (NEW.acceptance_version=1 OR NEW.reason NOT IN ('effect_outcome_unknown','budget_unknown','effect_unconfirmed','merge_partial'))
 AND NEW.reason<>'session_fenced' AND NEW.objective<>'';
END;

CREATE TRIGGER notification_reconcile AFTER UPDATE OF reconcile_event_revision ON goals
WHEN OLD.reconcile_event_revision IS NOT NEW.reconcile_event_revision BEGIN
 UPDATE notification_deliveries SET state='suppressed',reason='reconciliation_closed',revision=revision+1,due_ms=NULL
 WHERE state IN ('queued','retry_wait','delivery_unknown') AND event_id IN
  (SELECT event_id FROM notification_events WHERE source_kind='goal' AND source_id=NEW.goal_id
   AND event_type='goal.reconciliation_required' AND source_revision=OLD.reconcile_event_revision);
 INSERT OR IGNORE INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,binding_id,session_id,goal_id)
 SELECT 'goal',NEW.goal_id,NEW.reconcile_event_revision,'goal.reconciliation_required',NEW.bot_id,
  NEW.authority_revision,NEW.binding_id,NEW.control_session_id,NEW.goal_id
 WHERE NEW.reconcile_event_revision IS NOT NULL AND NEW.desired<>'cancelled'
  AND NEW.reason<>'session_fenced' AND NEW.objective<>'';
END;

CREATE TRIGGER delegation_envelope_stop AFTER UPDATE OF state ON bot_delegation_envelopes
WHEN NEW.state IN ('revoked','expired') AND OLD.state IN ('draft','active') BEGIN
 UPDATE bot_dispatch_merges SET state='cancelled',reason='envelope_revoked',fence=fence+1,settled_ms=CAST(unixepoch('subsec')*1000 AS INTEGER)
  WHERE state IN ('staged','queued','verifying') AND (envelope_id=NEW.envelope_id OR dispatch_id IN
   (SELECT d.dispatch_id FROM bot_dispatches d JOIN bot_work_orders o USING(order_id) WHERE o.envelope_id=NEW.envelope_id));
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1
  WHERE state='active' AND order_id IN (SELECT order_id FROM bot_work_orders WHERE envelope_id=NEW.envelope_id);
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT d.dispatch_id FROM bot_dispatches d JOIN bot_work_orders o USING(order_id) WHERE o.envelope_id=NEW.envelope_id AND d.state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='envelope_revoked',control_revision=control_revision+1
  WHERE state IN ('staged','queued','admitting','running','reconciling') AND order_id IN
   (SELECT order_id FROM bot_work_orders WHERE envelope_id=NEW.envelope_id);
 INSERT OR IGNORE INTO bot_dispatch_outbox(dispatch_id,kind)
  SELECT d.dispatch_id,'cancel' FROM bot_dispatches d JOIN bot_work_orders o USING(order_id)
   WHERE o.envelope_id=NEW.envelope_id AND d.state='cancelling';
 UPDATE goals SET state='ready',due_ms=CAST(unixepoch('subsec')*1000 AS INTEGER),reason='reduce_pending',revision=revision+1
  WHERE OLD.state='active' AND goal_id=NEW.goal_id AND state='paused' AND desired='active' AND reason IN ('waiting_dispatch','waiting_publish','waiting_reconcile')
   AND NOT EXISTS(SELECT 1 FROM bot_dispatches d JOIN bot_execution_grants a USING(grant_id)
    WHERE d.goal_id=NEW.goal_id AND a.state='active' AND d.state IN ('staged','queued','admitting','running','reconciling'))
   AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE goal_id=NEW.goal_id AND settled_ms IS NULL);
END;

CREATE TRIGGER envelope_private_stop AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_delegation_envelopes SET state='revoked',reason='session_fenced',spec='{}',revision=revision+1
  WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
END;

CREATE TRIGGER envelope_goal_stop AFTER UPDATE OF state,desired ON goals
WHEN NEW.desired='cancelled' OR NEW.state IN ('cancelled','failed','completed') BEGIN
 UPDATE bot_delegation_envelopes SET state='revoked',reason='goal_stopped',revision=revision+1
  WHERE goal_id=NEW.goal_id AND state IN ('draft','active');
END;
CREATE TRIGGER envelope_authority_stop AFTER UPDATE ON bot_authority
WHEN NEW.revoked OR NEW.revision<>OLD.revision OR NEW.generation<>OLD.generation OR NEW.client_id<>OLD.client_id BEGIN
 UPDATE bot_delegation_envelopes SET state='revoked',reason='authority_revoked',revision=revision+1
  WHERE bot_id=NEW.bot_id AND state IN ('draft','active');
END;
CREATE TRIGGER envelope_binding_stop AFTER UPDATE ON bot_workspace_bindings
WHEN NEW.state<>'active' OR NEW.db_incarnation<>OLD.db_incarnation OR NEW.scope_generation<>OLD.scope_generation BEGIN
 UPDATE bot_delegation_envelopes SET state='revoked',reason='binding_changed',revision=revision+1
  WHERE binding_id=NEW.binding_id AND state IN ('draft','active');
END;
```

**DOWN**

```sql
CREATE TEMP TABLE keep_53(ok INTEGER CHECK(ok=1));
INSERT INTO keep_53 SELECT
 NOT EXISTS(SELECT 1 FROM bot_delegation_envelopes)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=23)
 AND NOT EXISTS(SELECT 1 FROM bot_work_orders WHERE envelope_id IS NOT NULL OR work_unit_id<>'' OR contract_rev<>0)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE envelope_id IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM routines WHERE contract_version<>1)
 AND NOT EXISTS(SELECT 1 FROM campaign_budgets WHERE unknown_tools<>0 OR unknown_attempts<>0 OR max_ext_dispatches<>0 OR max_ext_wall_ms<>0 OR ext_dispatches<>0 OR ext_wall_ms<>0 OR unknown_ext_ms<>0 OR unknown_ext_dispatches<>0)
 AND NOT EXISTS(SELECT 1 FROM routine_usage WHERE unknown_tools<>0)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_reservations WHERE state='frozen' OR usage_known<>1 OR effect_confirmed<>1 OR reconciled_from_result_id IS NOT NULL
  OR provisional_ms<>0 OR overrun_ms<>0 OR unknown_attempts<>0 OR max_ext_dispatches<>0 OR max_ext_ms<>0
  OR ext_dispatches<>0 OR unknown_ext_dispatches<>0 OR ext_wall_ms<>0 OR unknown_ext_ms<>0)
 AND NOT EXISTS(SELECT 1 FROM goals WHERE reconcile_event_revision IS NOT NULL OR reason='waiting_reconcile')
 AND NOT EXISTS(SELECT 1 FROM dispatch_tickets WHERE contract_rev<>0 OR executor_unconfirmed<>0 OR effect_unconfirmed<>0 OR effect_resolution IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM host_command_receipts WHERE method IN ('hub.respawnDriftedTask','worktrees.resolveDispatchHold'));
DROP TABLE keep_53;

DROP TRIGGER envelope_binding_stop;
DROP TRIGGER envelope_authority_stop;
DROP TRIGGER envelope_goal_stop;
DROP TRIGGER envelope_private_stop;
DROP TRIGGER delegation_envelope_stop;

DROP TRIGGER notification_reconcile;
DROP TRIGGER notification_goal;
CREATE TRIGGER notification_goal AFTER UPDATE OF state,reason ON goals WHEN OLD.state<>NEW.state OR NEW.reason='session_fenced' BEGIN
 UPDATE notification_deliveries SET state='suppressed',reason='goal_changed',revision=revision+1,due_ms=NULL
 WHERE event_id IN (SELECT event_id FROM notification_events WHERE goal_id=NEW.goal_id AND
  (source_kind='goal' OR (source_kind='card' AND NEW.state='cancelled') OR NEW.reason='session_fenced'))
 AND state IN ('queued','retry_wait','delivery_unknown');
 INSERT INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,binding_id,session_id,goal_id)
 SELECT 'goal',NEW.goal_id,NEW.revision,
 CASE WHEN NEW.reason='stall_no_progress' THEN 'goal.stalled' WHEN NEW.reason IN ('effect_outcome_unknown','budget_unknown') THEN 'goal.reconciliation_required' ELSE 'goal.'||NEW.state END,
 NEW.bot_id,NEW.authority_revision,NEW.binding_id,NEW.control_session_id,NEW.goal_id
 WHERE NEW.state IN ('completed','blocked','budget_exhausted') AND NEW.reason<>'session_fenced' AND NEW.objective<>'';
END;

DROP VIEW routine_campaign_usage;
CREATE VIEW routine_campaign_usage AS
 SELECT grant_id,episode_id,window_ms,attempts,requests,tools,active_ms FROM routine_usage
 UNION ALL SELECT grant_id,episode_id,window_ms,attempts,requests,tools,active_ms FROM bot_dispatch_reservations WHERE grant_id IS NOT NULL;

DROP TRIGGER target_hold_issue;
DROP TRIGGER target_hold_admit;
DROP TRIGGER target_hold_init;
DROP TRIGGER merge_envelope_immutable;
DROP TRIGGER merge_envelope_binding;
DROP INDEX idx_target_omp_hold;
DROP INDEX idx_work_order_unit;
DROP INDEX idx_work_order_envelope;

ALTER TABLE goals DROP COLUMN reconcile_event_revision;
ALTER TABLE dispatch_tickets DROP COLUMN executor_unconfirmed;
ALTER TABLE dispatch_tickets DROP COLUMN effect_resolution;
ALTER TABLE dispatch_tickets DROP COLUMN effect_unconfirmed;
ALTER TABLE dispatch_tickets DROP COLUMN contract_rev;
ALTER TABLE bot_dispatch_reservations DROP COLUMN unknown_ext_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN ext_wall_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN unknown_ext_dispatches;
ALTER TABLE bot_dispatch_reservations DROP COLUMN ext_dispatches;
ALTER TABLE bot_dispatch_reservations DROP COLUMN max_ext_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN max_ext_dispatches;
ALTER TABLE bot_dispatch_reservations DROP COLUMN unknown_attempts;
ALTER TABLE bot_dispatch_reservations DROP COLUMN overrun_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN provisional_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN reconciled_from_result_id;
ALTER TABLE bot_dispatch_reservations DROP COLUMN effect_confirmed;
ALTER TABLE bot_dispatch_reservations DROP COLUMN usage_known;
ALTER TABLE routine_usage DROP COLUMN unknown_tools;
ALTER TABLE campaign_budgets DROP COLUMN unknown_ext_dispatches;
ALTER TABLE campaign_budgets DROP COLUMN unknown_ext_ms;
ALTER TABLE campaign_budgets DROP COLUMN ext_wall_ms;
ALTER TABLE campaign_budgets DROP COLUMN ext_dispatches;
ALTER TABLE campaign_budgets DROP COLUMN max_ext_wall_ms;
ALTER TABLE campaign_budgets DROP COLUMN max_ext_dispatches;
ALTER TABLE campaign_budgets DROP COLUMN unknown_attempts;
ALTER TABLE campaign_budgets DROP COLUMN unknown_tools;
ALTER TABLE routines DROP COLUMN contract_version;
ALTER TABLE bot_dispatch_merges DROP COLUMN envelope_id;
ALTER TABLE bot_work_orders DROP COLUMN contract_rev;
ALTER TABLE bot_work_orders DROP COLUMN work_unit_id;
ALTER TABLE bot_work_orders DROP COLUMN envelope_id;

DROP TABLE bot_delegation_envelopes;
CREATE TRIGGER merge_manual_required BEFORE INSERT ON bot_dispatch_merges
WHEN NEW.manual_approval_id IS NULL BEGIN
 SELECT RAISE(ABORT,'manual publication approval required');
END;
```

#### Slice D · `0054_dispatch_batches`

Import unread `0046` single-slot `ready` notices as a contiguous prefix. B/C terminal publications must already have reduced in their original single-slot transaction; outstanding ones receive sequence numbers on settlement. Ship index replacement, claims, notice injection, revocation and watermarks together.

**UP**

```sql
ALTER TABLE goals ADD COLUMN authority_epoch INTEGER NOT NULL DEFAULT 1 CHECK(authority_epoch>0);

ALTER TABLE goal_episodes ADD COLUMN result_seq INTEGER NOT NULL DEFAULT 0 CHECK(result_seq>=0);
ALTER TABLE goal_episodes ADD COLUMN consumed_seq INTEGER NOT NULL DEFAULT 0 CHECK(consumed_seq>=0);

ALTER TABLE goal_attempts ADD COLUMN observed_seq INTEGER NOT NULL DEFAULT 0 CHECK(observed_seq>=0);
ALTER TABLE goal_attempts ADD COLUMN delivered_seq INTEGER NOT NULL DEFAULT 0 CHECK(delivered_seq>=0);

ALTER TABLE bot_dispatches ADD COLUMN batch_id TEXT NOT NULL DEFAULT '';
ALTER TABLE bot_dispatches ADD COLUMN batch_size INTEGER NOT NULL DEFAULT 1 CHECK(batch_size BETWEEN 1 AND 8);
ALTER TABLE bot_dispatches ADD COLUMN slot_no INTEGER NOT NULL DEFAULT 1 CHECK(slot_no BETWEEN 1 AND 8);
ALTER TABLE bot_dispatches ADD COLUMN result_seq INTEGER CHECK(result_seq>0);

ALTER TABLE bot_dispatch_merges ADD COLUMN result_seq INTEGER CHECK(result_seq>0);
ALTER TABLE bot_dispatch_merges ADD COLUMN ordinal INTEGER NOT NULL DEFAULT 1 CHECK(ordinal BETWEEN 1 AND 8);

ALTER TABLE bot_dispatch_waits ADD COLUMN authority_epoch INTEGER NOT NULL DEFAULT 1 CHECK(authority_epoch>0);

DROP INDEX idx_dispatch_live;
DROP INDEX idx_dispatch_worker;
CREATE UNIQUE INDEX idx_dispatch_goal_slot ON bot_dispatches(goal_id,slot_no)
 WHERE state NOT IN ('cancelled','blocked','failed','succeeded');
CREATE INDEX idx_dispatch_owner ON bot_dispatches(owner) WHERE owner<>'';
CREATE UNIQUE INDEX idx_dispatch_batch ON bot_dispatches(goal_id,batch_id,slot_no) WHERE batch_id<>'';
CREATE UNIQUE INDEX idx_dispatch_notice ON bot_dispatches(episode_id,result_seq) WHERE result_seq IS NOT NULL;
CREATE UNIQUE INDEX idx_merge_notice ON bot_dispatch_merges(episode_id,result_seq) WHERE result_seq IS NOT NULL;

-- Import unseen 0046 notices only. A live v50 Home has at most one live dispatch per Goal.
WITH pending AS (SELECT d.dispatch_id,row_number() OVER (PARTITION BY d.episode_id ORDER BY d.created_ms,d.dispatch_id) n
 FROM bot_dispatches d JOIN bot_dispatch_waits w USING(dispatch_id) WHERE w.state='ready')
UPDATE bot_dispatches SET result_seq=(SELECT n FROM pending WHERE pending.dispatch_id=bot_dispatches.dispatch_id)
 WHERE dispatch_id IN (SELECT dispatch_id FROM pending);
UPDATE goal_episodes SET result_seq=coalesce((SELECT max(d.result_seq) FROM bot_dispatches d WHERE d.episode_id=goal_episodes.episode_id),0);
CREATE TRIGGER dispatch_notice AFTER UPDATE OF state ON bot_dispatches
WHEN OLD.result_seq IS NULL AND OLD.state NOT IN ('cancelled','blocked','failed','succeeded')
 AND NEW.state IN ('cancelled','blocked','failed','succeeded') BEGIN
 UPDATE goal_episodes SET result_seq=result_seq+1 WHERE episode_id=NEW.episode_id;
 UPDATE bot_dispatches SET result_seq=(SELECT result_seq FROM goal_episodes WHERE episode_id=NEW.episode_id)
  WHERE dispatch_id=NEW.dispatch_id;
END;
CREATE TRIGGER merge_notice AFTER UPDATE OF state ON bot_dispatch_merges
WHEN OLD.settled_ms IS NULL AND NEW.settled_ms IS NOT NULL AND OLD.result_seq IS NULL BEGIN
 UPDATE goal_episodes SET result_seq=result_seq+1 WHERE episode_id=NEW.episode_id;
 UPDATE bot_dispatch_merges SET result_seq=(SELECT result_seq FROM goal_episodes WHERE episode_id=NEW.episode_id)
  WHERE merge_id=NEW.merge_id;
END;
CREATE TRIGGER batch_aborted AFTER UPDATE OF state ON bot_dispatches
WHEN OLD.batch_id<>'' AND OLD.state='staged' AND NEW.state='cancelled' BEGIN
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE goal_id=OLD.goal_id AND batch_id=OLD.batch_id);
 UPDATE bot_dispatches SET state='cancelled',reason='batch_aborted',control_revision=control_revision+1
  WHERE goal_id=OLD.goal_id AND batch_id=OLD.batch_id AND state='staged';
END;
CREATE TRIGGER dispatch_epoch_stop AFTER UPDATE OF desired,state ON goals
WHEN OLD.desired='active' AND (NEW.desired<>'active' OR (NEW.state IN ('blocked','cancelled','failed','completed','budget_exhausted')
 AND OLD.state NOT IN ('blocked','cancelled','failed','completed','budget_exhausted'))) BEGIN
 UPDATE goals SET authority_epoch=authority_epoch+1 WHERE goal_id=NEW.goal_id;
END;

DROP TRIGGER dispatch_goal_stop;
CREATE TRIGGER dispatch_goal_stop AFTER UPDATE OF state,desired ON goals
WHEN NEW.desired<>'active' OR NEW.state IN ('blocked','cancelled','failed','completed','budget_exhausted') BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE goal_id=NEW.goal_id);
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE goal_id=NEW.goal_id AND state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='goal_stopped',control_revision=control_revision+1
  WHERE goal_id=NEW.goal_id AND state IN ('staged','queued','admitting','running','reconciling');
 INSERT OR IGNORE INTO bot_dispatch_outbox(dispatch_id,kind)
  SELECT dispatch_id,'cancel' FROM bot_dispatches WHERE goal_id=NEW.goal_id AND state='cancelling';
END;

DROP TRIGGER dispatch_authority_stop;
CREATE TRIGGER dispatch_authority_stop AFTER UPDATE ON bot_authority
WHEN NEW.revoked OR NEW.revision<>OLD.revision OR NEW.generation<>OLD.generation OR NEW.client_id<>OLD.client_id BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active';
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='authority_revoked',control_revision=control_revision+1
  WHERE state IN ('staged','queued','admitting','running','reconciling');
 INSERT OR IGNORE INTO bot_dispatch_outbox(dispatch_id,kind)
  SELECT dispatch_id,'cancel' FROM bot_dispatches WHERE state='cancelling';
END;

DROP TRIGGER dispatch_binding_stop;
CREATE TRIGGER dispatch_binding_stop AFTER UPDATE ON bot_workspace_bindings
WHEN NEW.state<>'active' OR NEW.db_incarnation<>OLD.db_incarnation OR NEW.scope_generation<>OLD.scope_generation BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE binding_id=NEW.binding_id);
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT d.dispatch_id FROM bot_dispatches d JOIN bot_work_orders o USING(order_id) WHERE o.binding_id=NEW.binding_id AND d.state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='binding_changed',control_revision=control_revision+1
  WHERE state IN ('staged','queued','admitting','running','reconciling') AND order_id IN
   (SELECT order_id FROM bot_work_orders WHERE binding_id=NEW.binding_id);
 INSERT OR IGNORE INTO bot_dispatch_outbox(dispatch_id,kind)
  SELECT d.dispatch_id,'cancel' FROM bot_dispatches d JOIN bot_work_orders o USING(order_id)
   WHERE o.binding_id=NEW.binding_id AND d.state='cancelling';
END;

ALTER TABLE dispatch_tickets ADD COLUMN write_paths TEXT CHECK(write_paths IS NULL OR (json_valid(write_paths) AND json_type(write_paths)='array'));
CREATE TRIGGER target_paths_private AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE dispatch_tickets SET write_paths=NULL WHERE session_id=NEW.scope_ref;
END;
CREATE TRIGGER target_paths_clear AFTER UPDATE OF state ON dispatch_tickets WHEN NEW.state IN ('cancelled','settled') BEGIN
 UPDATE dispatch_tickets SET write_paths=NULL WHERE home=NEW.home AND dispatch_id=NEW.dispatch_id;
END;
```

**DOWN**

```sql
CREATE TEMP TABLE keep_54(ok INTEGER CHECK(ok=1));
INSERT INTO keep_54 SELECT
 NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=24)
 AND NOT EXISTS(SELECT 1 FROM dispatch_tickets WHERE write_paths IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM goals WHERE authority_epoch<>1)
 AND NOT EXISTS(SELECT 1 FROM goal_episodes WHERE result_seq<>0 OR consumed_seq<>0)
 AND NOT EXISTS(SELECT 1 FROM goal_attempts WHERE observed_seq<>0 OR delivered_seq<>0)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatches WHERE batch_id<>'' OR batch_size<>1 OR slot_no<>1 OR result_seq IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE result_seq IS NOT NULL OR ordinal<>1)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_waits WHERE authority_epoch<>1)
 AND NOT EXISTS(SELECT 1 FROM (SELECT count(*) n FROM bot_dispatches WHERE owner<>'') WHERE n>1);
DROP TABLE keep_54;

DROP TRIGGER target_paths_clear;
DROP TRIGGER target_paths_private;
ALTER TABLE dispatch_tickets DROP COLUMN write_paths;

DROP TRIGGER dispatch_epoch_stop;
DROP TRIGGER batch_aborted;
DROP TRIGGER merge_notice;
DROP TRIGGER dispatch_notice;

DROP TRIGGER dispatch_goal_stop;
CREATE TRIGGER dispatch_goal_stop AFTER UPDATE OF state,desired ON goals
WHEN NEW.desired<>'active' OR NEW.state IN ('blocked','cancelled','failed','completed','budget_exhausted') BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE goal_id=NEW.goal_id);
END;

DROP TRIGGER dispatch_authority_stop;
CREATE TRIGGER dispatch_authority_stop AFTER UPDATE ON bot_authority
WHEN NEW.revoked OR NEW.revision<>OLD.revision OR NEW.generation<>OLD.generation OR NEW.client_id<>OLD.client_id BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active';
END;

DROP TRIGGER dispatch_binding_stop;
CREATE TRIGGER dispatch_binding_stop AFTER UPDATE ON bot_workspace_bindings
WHEN NEW.state<>'active' OR NEW.db_incarnation<>OLD.db_incarnation OR NEW.scope_generation<>OLD.scope_generation BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE binding_id=NEW.binding_id);
END;

DROP INDEX idx_merge_notice;
DROP INDEX idx_dispatch_notice;
DROP INDEX idx_dispatch_batch;
DROP INDEX idx_dispatch_owner;
DROP INDEX idx_dispatch_goal_slot;

ALTER TABLE bot_dispatch_waits DROP COLUMN authority_epoch;
ALTER TABLE bot_dispatch_merges DROP COLUMN ordinal;
ALTER TABLE bot_dispatch_merges DROP COLUMN result_seq;
ALTER TABLE bot_dispatches DROP COLUMN result_seq;
ALTER TABLE bot_dispatches DROP COLUMN slot_no;
ALTER TABLE bot_dispatches DROP COLUMN batch_size;
ALTER TABLE bot_dispatches DROP COLUMN batch_id;
ALTER TABLE goal_attempts DROP COLUMN delivered_seq;
ALTER TABLE goal_attempts DROP COLUMN observed_seq;
ALTER TABLE goal_episodes DROP COLUMN consumed_seq;
ALTER TABLE goal_episodes DROP COLUMN result_seq;
ALTER TABLE goals DROP COLUMN authority_epoch;

CREATE UNIQUE INDEX idx_dispatch_live ON bot_dispatches(goal_id) WHERE state NOT IN ('cancelled','blocked','failed','succeeded');
CREATE UNIQUE INDEX idx_dispatch_worker ON bot_dispatches((1)) WHERE owner<>'';
```

#### Slice E · `0055_roster_and_review`

No duplicate Seat balances; blind-review watermark and cognition preserve V1 defaults. The original `0004.artifacts` CHECK admits only `log/diff`. Rebuild that table inside the same transaction for `vision_caption`, not a new permanent artifact table. Preflight temporary space and copy existing rows verbatim. Never edit `sqlite_schema`. Update all artifact read, export, retention, withdrawal and access paths for the new kind.

**UP**

```sql
CREATE TABLE bot_roster_seats (
 seat_id TEXT PRIMARY KEY,
 bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id),
 authority_revision INTEGER NOT NULL CHECK(authority_revision>0),
 binding_id TEXT NOT NULL REFERENCES bot_workspace_bindings(binding_id),
 origin_session_id TEXT NOT NULL DEFAULT '',
 display_name TEXT NOT NULL CHECK(length(CAST(display_name AS BLOB))<=160),
 profile_id TEXT NOT NULL,
 paths_json TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(paths_json) AND json_type(paths_json)='array'),
 state TEXT NOT NULL DEFAULT 'active' CHECK(state IN ('active','paused','archived')),
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
 max_requests INTEGER NOT NULL DEFAULT 0 CHECK(max_requests>=0),
 max_tools INTEGER NOT NULL DEFAULT 0 CHECK(max_tools>=0),
 max_active_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_active_ms>=0),
 max_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_dispatches>=0),
 max_ext_wall_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_wall_ms>=0),
 created_ms INTEGER NOT NULL,
 updated_ms INTEGER NOT NULL
) STRICT;
CREATE INDEX idx_roster_seat_bot ON bot_roster_seats(bot_id,state);
CREATE INDEX idx_roster_seat_binding ON bot_roster_seats(binding_id,state);

ALTER TABLE bot_dispatches ADD COLUMN seat_id TEXT REFERENCES bot_roster_seats(seat_id);

ALTER TABLE dispatch_tickets ADD COLUMN cognition_mode TEXT NOT NULL DEFAULT 'disabled' CHECK(cognition_mode IN ('disabled','read_only','read_propose'));

ALTER TABLE session_messages ADD COLUMN tool_image_digests TEXT CHECK(tool_image_digests IS NULL OR
 (role='tool' AND json_valid(tool_image_digests) AND json_type(tool_image_digests)='array'
 AND json_array_length(tool_image_digests) BETWEEN 1 AND 4 AND length(CAST(tool_image_digests AS BLOB))<=269));
ALTER TABLE sessions ADD COLUMN first_review_verdict_seq INTEGER CHECK(first_review_verdict_seq IS NULL OR first_review_verdict_seq>=0);
ALTER TABLE worker_messages ADD COLUMN msg_kind TEXT NOT NULL DEFAULT 'direct' CHECK(msg_kind IN ('direct','fact_interface_frozen','fact_finding','fact_blocker'));
ALTER TABLE worker_messages ADD COLUMN anchor_path TEXT NOT NULL DEFAULT '';
ALTER TABLE worker_messages ADD COLUMN anchor_rev TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX idx_dispatch_seat_live ON bot_dispatches(seat_id) WHERE seat_id IS NOT NULL AND state NOT IN ('cancelled','blocked','failed','succeeded');

CREATE INDEX idx_worker_messages_facts ON worker_messages(session_id,recipient_id,msg_kind,seq);

CREATE TRIGGER delegation_seat_archive_guard BEFORE UPDATE OF state ON bot_roster_seats
WHEN NEW.state='archived' AND EXISTS(
 SELECT 1 FROM bot_dispatches WHERE seat_id=NEW.seat_id AND state NOT IN ('cancelled','blocked','failed','succeeded')
) BEGIN
 SELECT RAISE(ABORT,'roster seat has active dispatches');
END;

CREATE TRIGGER seat_authority_stop AFTER UPDATE ON bot_authority
WHEN NEW.revoked OR NEW.revision<>OLD.revision OR NEW.generation<>OLD.generation OR NEW.client_id<>OLD.client_id BEGIN
 UPDATE bot_roster_seats SET state='paused',revision=revision+1 WHERE bot_id=NEW.bot_id AND state='active';
END;
CREATE TRIGGER seat_binding_stop AFTER UPDATE ON bot_workspace_bindings
WHEN NEW.state<>'active' OR NEW.db_incarnation<>OLD.db_incarnation OR NEW.scope_generation<>OLD.scope_generation BEGIN
 UPDATE bot_roster_seats SET state='paused',revision=revision+1 WHERE binding_id=NEW.binding_id AND state='active';
END;
CREATE TRIGGER seat_private_stop AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_roster_seats SET display_name='',paths_json='[]',profile_id='',
  state=CASE WHEN state='active' THEN 'paused' ELSE state END,revision=revision+1
  WHERE origin_session_id=NEW.scope_ref OR (NEW.scope_kind='privacy' AND origin_session_id='' AND bot_id IN
   (SELECT bot_id FROM goals WHERE control_session_id=NEW.scope_ref UNION SELECT bot_id FROM bot_chats WHERE session_id=NEW.scope_ref));
 UPDATE worker_messages SET anchor_path='',anchor_rev='',body=CASE WHEN msg_kind='direct' THEN body ELSE '[withdrawn]' END
  WHERE session_id=NEW.scope_ref OR sender_id=NEW.scope_ref OR recipient_id=NEW.scope_ref;
END;

ALTER TABLE artifacts RENAME TO artifacts_migrating;
CREATE TABLE artifacts (
  session_id TEXT NOT NULL,
  hash TEXT NOT NULL CHECK (length(hash) = 71 AND substr(hash,1,7) = 'sha256:'),
  kind TEXT NOT NULL CHECK (kind IN ('log','diff','vision_caption')),
  size INTEGER NOT NULL CHECK (size >= 0),
  truncated INTEGER NOT NULL DEFAULT 0 CHECK (truncated IN (0,1)),
  created_at TEXT NOT NULL,
  data BLOB NOT NULL,
  CHECK (kind<>'vision_caption' OR (truncated=0 AND size=length(data) AND size BETWEEN 1 AND 16384)),
  PRIMARY KEY (session_id, hash),
  FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
) STRICT;
INSERT INTO artifacts(session_id,hash,kind,size,truncated,created_at,data)
 SELECT session_id,hash,kind,size,truncated,created_at,data FROM artifacts_migrating;
DROP TABLE artifacts_migrating;
```

**DOWN**

```sql
CREATE TEMP TABLE keep_55(ok INTEGER CHECK(ok=1));
INSERT INTO keep_55 SELECT
 NOT EXISTS(SELECT 1 FROM bot_roster_seats)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=25)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatches WHERE seat_id IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM dispatch_tickets WHERE cognition_mode<>'disabled')
 AND NOT EXISTS(SELECT 1 FROM sessions WHERE first_review_verdict_seq IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM worker_messages WHERE msg_kind<>'direct' OR anchor_path<>'' OR anchor_rev<>'')
 AND NOT EXISTS(SELECT 1 FROM artifacts WHERE kind='vision_caption')
 AND NOT EXISTS(SELECT 1 FROM session_messages WHERE tool_image_digests IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM request_envelopes WHERE purpose='vision')
 AND NOT EXISTS(SELECT 1 FROM request_envelopes r, json_each(r.refs_json) j
  WHERE j.value GLOB 'att:*' OR j.value GLOB 'caption:*')
 AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref LIKE 'attachment:%')
 AND NOT EXISTS(SELECT 1 FROM derived_origins WHERE source_kind='attachment');
DROP TABLE keep_55;

ALTER TABLE artifacts RENAME TO artifacts_migrating;
CREATE TABLE artifacts (
  session_id TEXT NOT NULL,
  hash TEXT NOT NULL CHECK (length(hash) = 71 AND substr(hash,1,7) = 'sha256:'),
  kind TEXT NOT NULL CHECK (kind IN ('log','diff')),
  size INTEGER NOT NULL CHECK (size >= 0),
  truncated INTEGER NOT NULL DEFAULT 0 CHECK (truncated IN (0,1)),
  created_at TEXT NOT NULL,
  data BLOB NOT NULL,
  PRIMARY KEY (session_id, hash),
  FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
) STRICT;
INSERT INTO artifacts(session_id,hash,kind,size,truncated,created_at,data)
 SELECT session_id,hash,kind,size,truncated,created_at,data FROM artifacts_migrating;
DROP TABLE artifacts_migrating;

DROP TRIGGER seat_private_stop;
DROP TRIGGER seat_binding_stop;
DROP TRIGGER seat_authority_stop;
DROP TRIGGER delegation_seat_archive_guard;

DROP INDEX idx_worker_messages_facts;
DROP INDEX idx_dispatch_seat_live;

ALTER TABLE worker_messages DROP COLUMN anchor_rev;
ALTER TABLE worker_messages DROP COLUMN anchor_path;
ALTER TABLE worker_messages DROP COLUMN msg_kind;
ALTER TABLE sessions DROP COLUMN first_review_verdict_seq;
ALTER TABLE session_messages DROP COLUMN tool_image_digests;
ALTER TABLE dispatch_tickets DROP COLUMN cognition_mode;
ALTER TABLE bot_dispatches DROP COLUMN seat_id;

DROP TABLE bot_roster_seats;
```

### 4.3 Host release by minor and reviewable V2 approval

Take the **union** of required capabilities below without weakening parent or runtime gates. `Q` covers binding and dispatch queries, `Detail` adds reviewable content, `Exec` adds explicit management and execution, `Attached` covers attached commands initiating execution or editing a checkout. OMP execution additionally requires `External`. Queries have no business receipt. All Home commands follow §2.6; workspace commands use local `host_command_receipts`.

```text
Q        = CapBotInspect + CapBotBindingManage + CapDispatchInspect
Detail   = Q + CapBotInteract + CapBotMemoryRead + CapGoalInspect
Exec     = Detail + CapDispatchExecute + CapBotManage + CapGoalManage
           + CapGoalAuthorize + CapWorkspace + CapExecutionIntent
External = CapDispatchExternal + CapExternalHarness + CapDaemonDetach
Attached = CapWorkspace + CapDaemonDetach + CapReceiptsDurable + CapExecutionRead + CapExecutionIntent
Control  = Q + CapBotManage + CapGoalAuthorize + CapDispatchControl
Resolve  = Q + CapBotManage + CapGoalAuthorize + CapDispatchResolve
HoldRead = CapWorkspace + CapDaemonDetach + CapExecutionRead + CapWorktreesManage
HoldCAS  = HoldRead + CapReceiptsDurable + CapDispatchResolve
```

| Version | RPC (repeated group prefix omitted) | Required capabilities | Request → result |
|---|---|---|---|
| 1.21 A | `goal.createV2` | `CapGoalManage + CapGoalAuthorize` | `GoalCreateRequestV2 → GoalResult` |
| 1.21 A | `goal.getV2 / goal.budget.getV2` | `CapGoalInspect` | `GoalQuery → GoalViewV2 / GoalBudgetViewV2` |
| 1.21 A | `bot.dispatch.prepareOrderV2 / authorizeV2 / startV2 / revokeV2` | `Exec / Exec / Exec / Control` | `PrepareOrderRequestV2 / OrderCASV2 → OrderReceiptV2 / DispatchReceiptV2` |
| 1.21 A | `bot.dispatch.workOrderV2 / evidenceV2` | `Detail` | `OrderQueryV2 / DispatchQueryV2 → WorkOrderV2 / EvidenceV2` |
| 1.22 B | `goal.createDelivery` | `CapGoalManage + CapGoalAuthorize` | `GoalCreateRequestV2 → GoalResult` |
| 1.22 B | `bot.dispatch.merge / merges / cancelMerge / resolveMerge` | `Exec / Detail / Control / Resolve` | `DispatchMergeRequest / MergeQuery / MergeDecision / MergeResolution → DispatchMergeView / MergePage` |
| 1.22 B | `worktrees.verifyAndApply / worktrees.resolveApply` | `Attached + CapWorktreesManage + CapGitWrite` | `WorktreesVerifyApplyRequest / ApplyResolution → WorktreesVerifyApplyView` |
| 1.22 B | `worktrees.pendingApply` | `Attached + CapWorktreesManage + CapGitWrite` | `WorktreesPendingApplyRequest → WorktreesVerifyApplyView` |
| 1.23 C | `goal.budget.updateV2` | `CapGoalManage + CapGoalAuthorize` | `GoalBudgetUpdateRequestV2 → GoalResult` |
| 1.23 C | `bot.delegation.prepare / authorize / revoke / list` | `Exec / Exec / Control / Detail` | `PrepareEnvelopeRequest / EnvelopeCAS / EnvelopeQuery → EnvelopeResult / EnvelopePage` |
| 1.23 C | `worktrees.dispatchHolds / worktrees.resolveDispatchHold` | `HoldRead / HoldCAS` | `DispatchHoldQuery / DispatchHoldResolution → DispatchHoldPage / DispatchHoldReceipt` |
| 1.23 C | `hub.respawnDriftedTask` | `Attached + CapHubControl + CapWP8HubView + CapSessionsRead + CapSessionsWrite + CapExecutionStart` | `HubRespawnDriftedRequest → HubCommandOutcome` |
| 1.24 D | `bot.dispatch.startBatch` | `Exec` | `DispatchStartBatchRequest → DispatchBatchResult` |
| 1.25 E | `bot.roster.appoint / clone / update / archive / list` | `Exec / Exec / Exec / Exec / Detail` | `RosterSeatAppointRequest / SeatCAS / SeatQuery → SeatReceipt / SeatPage` |

`Control` and `Resolve` preserve the primary capability and additional `DispatchRequired` checks in `hostapi/dispatch.go` 1.18. `bot.dispatch.revokeV2` and `bot.delegation.revoke` need Control only; `bot.dispatch.resolveMerge` needs Resolve and verified facts. Generic command middleware must not add `CapDispatchExecute`, `CapExecutionIntent`, external execution or body access to these or `cancelMerge`. `worktrees.resolveDispatchHold` requires the current workspace Owner, not the original Home issuer test in `visibleDispatch`. It permits no Git writes or external execution. Limit logs and responses to essential status and digests. Keep applicable authorization, caller identity and binding checks. After revocation only in-scope containment is allowed, never redispatch.

`workOrderV2` by `order_id` returns the complete reviewed version, revision, digest, paths, tools, limits, base, `verifyMs`, `readOnlyDeps`, `ignoredDecisions`, check identities and authorization status. Check authority and provenance first; never replay withdrawn content. Bind `authorizeV2/startV2` to `expectedRevision,expectedDigest`; reject V2 through legacy `workOrder/authorize/start`, never treat absent fields as consent. Permit only fields published in the negotiated minor. Extend by new DTO/method or explicitly versioned payload; older clients reject approvals of unknown versions. Paginate `list`. `goal.getV2` projects content-free status; sensitive details require `Detail`. Attached methods additionally check actual attachment, current human or parent session, identity and scope. Children cannot respawn on behalf of parents. Freeze the corresponding `v121Catalog`–`v125Catalog` snapshot per slice; old negotiations cannot see later methods.

### 4.4 Desktop: three postures, one permission boundary

- Global operations use the closed `museOperations` in `desktop/internal/backend/muse.go`, `muse-types.ts` and `app_agents_hub.go:MuseCall`. Attached `VerifyAndApplySessionWorktree` and `ResolveWorktreeApply` plus `DispatchHolds` and `ResolveDispatchHold` belong in `app_sessions.go`; `RespawnDriftedHubTask` belongs in `app_agents_hub.go`. Update all three binding baselines. Enforce `DT-08` in every slice: `0 coreCalls`, no direct Desktop SQLite, Git or private Core access.
- Personal and Company in `MuseView.tsx` distinguish sealed candidate, verified publication and applied branch. A supports reopening the review. B shows diff, original branch, target OID and unresolved recovery. Dirty checkout does not block publication; reconfirm before apply. Offer human reconciliation only for `partial/outcome_unknown`. From C, `GoalViewV2` distinguishes reserved capacity, exhaustion, pending approval and reconciliation; standalone Target can list and resolve orphan holds. Queen Bee in `AgentsPage.tsx` reads local drift details only and lets the parent respawn. Gate controls on negotiated version and authority. Cover `1440 / 1180 / 820 / 560 px`, pagination and errors.

## 5. Rejected designs and minimal counterexamples

1. **An allowlist is not proof of delivery.** Ordinary pathspec deletion of `src/[id].ts` and `src/[user]/edit.ts` can also select `i.ts`, `d.ts` and `u/edit.ts` under the same directory. All five paths are authorized. Literal paths plus an exact witness require exactly two deletions.
2. **The same tree is not the same execution environment.** After only `read-tree -u`, `git rev-parse HEAD` can still name the old commit. A shared ignored sentinel can make check two depend on check one. Create C first; use separate read-only source and empty output per check, without changing general `Satisfies`.
3. **Fast-forward is not a multi-file transaction.** Ref-lock failure can leave old HEAD with new index and disk; a concurrent process can switch branches at the same OID. Publish only an unchecked-out ref by default. Applying requires independent durable recovery proof.
4. **One pass or freeze flag is insufficient.** An old commit passing A and a new commit passing only B do not prove A+B on either. Known usage with uncertain cleanup does not justify freezing the whole amount again. Require current certificates and independent facts.
5. **No additional scheduling center.** Do not clone child Homes or duplicate balances on Seats. No separate alerts or Home quarantine table. Home owns dispatch, Target owns physical effects, Git owns content. Only checkout apply needs user worktree write authority.

## 6. Vertical slices and mandatory gates (planned)

Each slice must compile, boot, negotiate, upgrade and recover on the preceding slice alone, without later columns, DTOs, jobs or UI. These are acceptance criteria, not existing tests or pass claims.

| Slice | Minimum independent loop | Gates |
|---|---|---|
| A · 0051 / 1.21 | One manual native order → literal exact seal → sandbox checks of C → candidate ref, receipt and single-order acceptance. No envelope, automated publication, batches, Seat, cognition or vision. | A specifics, G11–12 |
| B · 0052 / 1.22 | Manual wait and publication, same-commit fast path, three-way object merge, checks on $H_{int}$, CAS, independent checkout apply and human resolution. Consume durable publication outcomes directly in one slot. | G09–12 |
| C · 0053 / 1.23 | Bootstrap from envelope without seed orders, single-slot automation, shared admission and reducer, OMP exclusion, supplements and drift respawn. | G05–08 (single), G11–12 |
| D · 0054 / 1.24 | Batches of 2–8, concurrent claims, authority epoch, watermarks, shared activation, batch stalls. | G01, G03–08 (multi), G11–12 |
| E · 0055 / 1.25 | Seats, cognition, blind review and per-attachment vision. | G02, G06 (Seat), G11–12, E specifics |

### Slice A: require falsifiable cases first

- `TestSealCandidateLiteralBracketDeletion` — Delete exactly two in §5; preserve other bytes and modes.
- `TestSealCandidateIgnoredArtifactFiltering` — Exclude new ignored files, include tracked changes matching ignore and reject out-of-scope staging.
- `TestSealCandidateExactDelta` — Omit absent optional paths; reject substitution of any allowed path, mode or Blob.
- `TestVerifyCandidateHeadMatchesSubject` — Check sees C; reject index T with baseline HEAD.
- `TestVerifyCandidateCheckOrderIndependence` — No permutation of generate/assert/restore passes by inheriting mutations.
- `TestVerifyCandidateIgnoredCacheIsolation` — Each cache starts empty or as a private copy of the same read-only base; deny automated checks and certification without OS isolation.
- `TestVerifyCandidateRejectsReusedVerdict` — All Guards and only one of two Acceptance checks pass: pin C but do not complete the Goal. Reject Reused, stale Episode or unclosed evidence; full 32-check V2 receipt stays under 4,096 B.
- `TestSealCandidateCrashAfterRefBeforeTicket` — Repair identical C, block a different C; retry across seconds without another start.
- `TestV2OrderApprovalAfterClientRestart` — Reopen for full review; reject legacy blind approval and changed inputs.
- `TestV51MinimalMigrationAndLegacyDigest` — Boot with 0051 alone, preserve V1 digest bytes and reject lossy DOWN with V2 rows.
- `TestVerificationBudgetSurvivesRestart` — Preflight and final checks preserve the Worker limit. Restart cannot double-refund or exceed absolute expiry.
- `TestGuardPreflightRequiresPinnedDeps` — Missing Vitest, dependency drift or red baseline costs zero model requests. Approved read-only dependencies work.
- `TestSealCandidateIgnoreRuleChange` — Flip ignore both ways. Require explicit decisions on previously ignored files; no omission or smuggling. Cover `check-ignore` exiting 128 with an inherited literal environment; never treat errors as visibility.
- `TestProtectNestedCheckInputs` — Deny unapproved changes to `desktop/frontend/package.json`, `desktop/go.mod`, `vitest.config.ts` and nested `.gitattributes`.
- `TestVerifyPrivateGitMetadata` — Host private refs and config stay hidden. Probe macOS `xcrun_db` diagnostics without opening the temp tree.
- `TestV2CleanupAfterSourceFence` — Retain numeric limits after live withdrawal, remove unknown nested keys and account from the reservation, not erased text.

### G01–G12: retain gates from the first applicable slice

- **G01** — Dispatch 2–8 from a call containing `#`. Revocation or failure of one staged member releases all with no start left. After promotion revoke one slot only.
- **G02** — Only one of eight connections across Goals wins a `seat_id`; deny archive with live work.
- **G03** — With A succeeded and `verifying`, revoke B without cancelling A’s publication. After slot 1 wakes via `wake_on_any`, siblings pass `CheckDispatch`. Real pause revokes. Full revocation persists every cancel with recursive triggers off. A healthy owner cannot starve queued or expired leases. Cover grant withdrawal after success with publication pending, envelope withdrawal with publication only and simultaneous publication plus sibling withdrawal. Also withdraw the source before human approval, with no merge row yet. No `waiting_dispatch` or `waiting_publish` without a wake source.
- **G04** — Interleave dispatch and merge results with full pages, crash before send, final sibling exit and new staging at settlement. Consume only delivered prefixes, without lost wakes or idle stalls.
- **G05** — Cover §3.2 balance 10/2/6, Attempt handoff and batch self-exclusion. Keep original membership across UTC rollover.
- **G06** — Exercise all four knowledge/confirmation pairs, old frozen rows, unknown tools and external quota, cleanup overrun, late cancellation/rejection, wrong digest and duplicate ACK. Enforce OMP pre-issue exclusion across two Homes and rebinding. With missing Home, auto-release locally proven cleanup and require attached resolution without proof. Reject another Home's OMP admission and issue between the `cancelled` commit and Run exit. Allow OMP after native exit is proven with only checkout cleanup outstanding; unclean OMP must still block new execution. Crash after reserving a Session but before start: issue one cancellation result for Home settlement. Cleanup alone must not release unknown usage.
- **G07** — The final order may exhaust model quota and still publish. Unmet business criteria forbid completion. Half-passes across versions, empty advances and repeated drift cannot fake success or progress. A manual candidate waits three scheduling ticks with zero model calls and stalls. With order expiry at 10:00 and Goal expiry at 12:00, approve at 10:05 until 11:00 against an advanced base. Three-way synthesis and re-verification must be possible; no fresh issue at 11:00.
- **G08** — Supplement against concrete budget reasons without changing signed digests. A `watch` with no Episode returns to `waiting_event` and can Claim the next event. Do not revive revoked or independently blocked work. Ordinary sibling settlement preserves reconciliation alerts. Only final resolution closes them and resumes reduction.
- **G09** — Publish despite 100+ dirty files. Inject a ref-lock failure during explicit apply. Detect `partial`, preserve disk and receipt and deny automatic repair by retries. Four other clean rows in the same store remain reclaimable. Retirement, compaction, generic ACK, full capacity and restart without a Run preserve the scene until dedicated resolution.
- **G10** — After revocation during `issuing` with the ref still at its old value, cover both proven non-effect and unresolved outcomes. Distinguish same-HEAD branch changes, ignored collisions, impostor directories, pinned drift, lease loss and revocation before/after issuing. Cover ref arrival, containment, supersession, disappearance and ancestry errors. Also cover unchanged-base CAS to C, mandatory recheck on proof drift, old Git and external driver refusal with no driver invocation, and exclusion of held refs from cleanup and built-in pushes.
- **G11** — Withdraw Home, Target and individual attachments. Cover orders, envelopes, Seats, ticket paths, fact bodies, provenance and display caches. Never leak `readDeps/pinnedContracts/protectedPaths` or erase effect holds or replay identities.
- **G12** — For each slice cover clean and populated upgrades, corrupt index refusal, injected rollback, lossless DOWN and rejection with new facts. Preserve V1 digests, historical receipts and frozen snapshots. Deny each missing required capability. Crash after Home commit but before global receipt still yields one effect. A caller without execution rights can stop with Control or reconcile with Resolve. Swapping them or omitting required additional grants must fail.

**E specifics.** Test concurrent coalescing, Root capacity and direct reservation; interleave hidden and visible blind-review messages on one page and ACK only selected rows. A `512×512` noisy PNG must not be estimated as Base64. Withdrawing one of four images in a message invalidates only its descendants; settle four fallback images as 4+1. At `request_limit=1` send nothing for four-image fallback; native direct input may still use one request. Cover manual/target, identical captions, post-fold withdrawal, failure and restart. Check APIs cannot read captions. Exercise real `read_file` and authorized MCP tool images: fallback precedes stripping and no pixels survive restart. Withdrawing one of four direct inputs fences the joint answer; withdrawing an unused sibling image does not. A full ref list must never allow untracked input.

## 7. Documentation boundaries

[ADR-0029](0029-managed-bots-and-continuous-goals.md) · [ADR-0019](0019-execution-runtime.md) · [ADR](README.md) · [DR-0001](../design-reasoning/0001-bot-harness-swarm-continuum.md) · [L1–L3](../design-reasoning/README.md) · [Runtime](../reference/agent-runtime.md) · [Data model](../reference/data-model.md) · [`0001.forks.jsonl`](../design-reasoning/0001.forks.jsonl)

Component documents now mark planned equations without replacing current behavior. Update `agent-runtime`, `data-model`, `host-boundary`, `validation`, `standalone-readiness`, frozen snapshots and Desktop baselines with each implementation slice. Corpus data evaluates design decisions; it never grants runtime authority.
