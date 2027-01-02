# DR-0001: From Agent / Bot / Role Disambiguation to Trusted Principals, Bounded Work Orders, and Verifiable Merge Gates

- **Date**: 2026-12-31
- **Participants & Provenance**: Product & Systems Architect (LumenCortex Owner), Phase-I dialectical design session, and Phase-II cross-model adversarial codebase audit (Opus / Astra / Carbon); provenance class: `curated_session_and_codebase_audit`
- **Verified Codebase Baseline**: `main @ 47c5579918fc5ccce6287f53865acfaf187d2e54`
- **Related Canonical Documents**: [ADR-0009](../adr/0009-agent-catalog-and-model-lists.md), [ADR-0019](../adr/0019-execution-runtime.md), [ADR-0027](../adr/0027-anchorfold-light-context-architecture.md), [ADR-0029](../adr/0029-managed-bots-and-continuous-goals.md), [ADR-0030](../adr/0030-verifiable-delegation-seats-and-merge-gates.md)
- **Structured Fork Sidecar**: [`0001.forks.jsonl`](0001.forks.jsonl) (`DR-0001-F1` through `DR-0001-F8`)
- **Chinese Counterpart**: [简体中文](0001-bot-harness-swarm-continuum.zh-CN.md) (1:1 section numbering and `fork_id` parity)

---

## 1. Problem Genesis & Friction

As LumenCortex evolved, `Agent`, `Bot`, and `Role` surfaced simultaneously across configuration files, CLI commands, and desktop views, creating three concrete design tensions:

1. **Overlapping Abstractions**: All three appeared to specify "who executes work with what model, prompt, and tool permissions," threatening precedence ambiguity if configured in three separate places.
2. **Utility vs. Stateful Execution Tension**: If the primary user-facing counterpart is simplified to `Bot`, where do lightweight single-shot tasks (`title`, `commit`, `vision`) and noisy burn-after-use tasks (repository-wide search, isolated module edits, adversarial review) live without polluting persistent memory?
3. **Scaling Under Sparse Human Attention**: In large multi-module repositories, human attention bandwidth is the scarcest resource—how can one underlying runtime support both hands-on developer orchestration in a workspace ChatBox and hands-off goal delegation to an always-on `Bot`?

---

## 2. Phase I Dialectical Trace: Product Intuition Convergence (Turns 1–6, Contemporaneous View)

> Each turn below records the proposal under the information visible at that moment without hindsight spoiler tags. Hidden codebase and state-machine conflicts inside the Phase-I synthesis are exposed and overturned in Section 3 (Turn 7).

### 2.1 Turn 1: Classic CLI Coding-Harness Partition (Linked to `DR-0001-F1`)

- **Visible Context**: Mainstream CLI coding harnesses (Claude Code, Codex CLI, OpenCode, `omp`) typically expose one specialist catalog plus model tiers rather than three competing persona concepts.
- **Proposal**:
  1. Merge `Agent` and `Role` into a single `Agent Registry`, demoting model-only selectors to `Model Tiers`;
  2. Define `Bot` strictly as a stateless external IM/Webhook `Channel Binding` (Feishu/Telegram/Slack adapter) with no durable identity or cognitive state of its own.

### 2.2 Turn 2: Anchoring on the Meta Muse Paradigm — Embodied Principal vs. Job Contract (Linked to `DR-0001-F1`)

- **Injected Product Constraint (`human_reframe`)**: The designer clarified that `Bot` targets the Meta Muse paradigm, adding the intuition that when work is dispatched, a `Bot` carries a `Role`.
- **Revision**:
  Under a Meta Muse product boundary, treating `Bot` as a passive chat webhook adapter fails: users expect an embodied principal that continues advancing multi-day `Goals` after the window closes, retains owner preferences, and enforces its own trust boundary. Separating **stateful Principal (`Who`: `Bot`)** from **stateless job contract (`As What`: dispatch profile)** pinpointed the real overlap between static specialist `Agents` and dispatch `Roles`.

### 2.3 Turn 3: Initial Repository Inspection and Three-Tier Routing Draft (Linked to `DR-0001-F2`)

- **Injected Question & Initial Probe**: Asked how `vision`, `commit`, `title`, and burn-after-use tasks fit if `Bot` is the top-level user concept—and whether an LLM can decide when to invoke a `Bot` vs. a `Role`. A first look at the repository showed:
  - `RoleChain` in `config/roles.go` holds pure `provider/model[:effort]` failover lists;
  - `explore / worker / reviewer` in `config/agents.go` act as stateless worker presets;
  - `internal/bot/` implements daemon-managed `Bot Homes` with `SOUL.md`, `MEMORY.md`, and `Goals`.
- **Proposal**:
  Split routing across three tiers: **L0 Zero-Loop Auxiliary** (assuming Core deterministically routes `title`, `compaction`, `commit`, `vision`, and `watchdog` to `@slot`), **L1 Burn-After-Use Sub-Tasks** (active LLM selecting closed-enum worker profiles plus `StartBotTurn`), and **L2 Persistent Principal** (entry protocol and authorization gates governing `Bot / Goal`).

### 2.4 Turn 4: Sparse Human Attention and Rejecting Per-Specialist `Bot Homes` (Linked to `DR-0001-F3`)

- **Injected Scale Constraint (`human_reframe` + `invariant_violation`)**: In massive codebases, human attention is sparse; developers either nudge a frontend or backend specialist directly or rely on a ProjectManager workflow for Teamwork.
- **Counterexample & Convergence**:
  Modeling Frontend, Backend, and QA as separate heavyweight `Bot Homes` hits two structural penalties: single-runner Home leases force 4 parallel backend edits into a serial queue, and isolated SQLite stores fragment codebase memory. Leveraging `use: "both"` in `config/agents.go` led to **persistent specialist profiles executed as concurrent ephemeral `git worktree` runs**.

### 2.5 Turn 5: Control Seat Polymorphism and the Proactivity Control-Loop Hypothesis (Linked to `DR-0001-F4`)

- **Injected Product Vision**: Outlined two operating postures—(1) Boss mode, outsourcing a project to a `Bot` where a PM appoints, clones, names, and dismisses team bots while the human tracks value vs. cost and the `Bot` manages up; (2) Queen Bee mode, where the human commands workers directly in the ChatBox—while comparing against `agy` Swarm and asking why mid-sized Meta Muse feels far more proactive than ChatGPT `Dot`.
- **Proposal**:
  1. **Control Seat Polymorphism**: Share one team-control toolset whether the human sits on the Control Seat via ChatBox (Queen Bee) or a persistent `PM Bot` occupies the seat managing up via `Sentinel` cards (Boss), initially assuming strict zero-deviation literal obedience from workers;
  2. **Proactivity Control-Loop Hypothesis**: Attribute perceived proactivity to `Act-Until-Boundary` execution inside isolated sandboxes plus `Goal` evidence-gap continuation loops, pairing responsive mid-tier orchestration models with high-throughput worker models.

### 2.6 Turn 6: Relative Instruction Alignment, Continuum Knobs, and Two-Tier Boss Draft (Linked to `DR-0001-F4`, `DR-0001-F5`)

- **Designer Refinement (`human_reframe`)**:
  1. Rejected Turn-5 literal worker obedience as unrealistic in live codebases, proposing **Relative Instruction Alignment** instead;
  2. Proposed treating regular `Harness` and `Swarm` as a configuration continuum (toggling subagent count and a `shared_board` like `agy`);
  3. Split Boss mode into **Personal** (a personal `Bot` dispatching `Subagents` only) and **Company** (`PM Bot` dispatching and managing subordinate `Bots`).
- **Phase-I Synthesized Draft (Target Audited in Turn 7)**:
  Assembled those intuitions into an apparently complete specification:
  - Assumed Personal mode was largely wired via existing `workspace_dispatch`, relied on in-memory `WriteLeases` to fence multi-worktree paths, had workers send `contract_drift` messages while waiting for replies, and proposed a pull-based free-text `shared_board`;
  - Re-introduced subordinate specialist `Bot Homes` (`<stateDir>/bots/<childID>/`) for Company mode—expecting child `Bots` to accumulate domain expertise in their own `MEMORY.md`, hibernate their `Engine` when idle, and draw from static parent-child `CampaignBudget` carve-outs with dismissal clawback $\Delta_{j,d} = \max(0, Q_{j,d} - S_{j,d} - U_{j,d})$.

---

## 3. Phase II Codebase & State-Machine Secondary Falsification (Turn 7: Cross-Model Adversarial Audit)

Auditing the seemingly converged Turn-6 draft line-by-line against `main @ 47c5579918fc`, concurrency lock boundaries, and ledger invariants exposed **five structural falsifications** (including an Anti-Regression Gate violation), driving a decisive architectural compression.

### 3.1 Falsification 1: Refuting Subordinate `Bot Homes` and Domain Memory in Company Mode (`DR-0001-F5`, Anti-Regression Gate Triggered)

- **Anti-Regression Violation**: Turn 4 rejected per-role `Bot Homes` due to single-runner queuing and split SQLite memory; Turn 6 reintroduced the exact same topology under named seats (`FE-Alice`, `BE-Order`) without resolving either counterexample.
- **Four Source-Code Counter-Proofs (`code_probe` + `invariant_violation`)**:
  1. **`MEMORY.md` Forbids Code and Engineering Knowledge**: `internal/bot/memory.go:83-105` (`validContent`, `prose`, `transient`) restricts `MEMORY.md` to owner-asserted single-line `Preference:` / `Fact:` prose ($\le 256\text{B}$) and rejects `/`, `_`, `:`, backticks, and engineering tokens (`func`, `package`, `task`, `workspace`, `tool`); [ADR-0029](../adr/0029-managed-bots-and-continuous-goals.md) forbids importing code knowledge into `Bot Memory`, and dispatched runs execute with `session.CognitionDisabled` (`runtime/dispatch.go:209`).
  2. **Resident Pool Contention & Boot Storm**: `internal/daemon/bot_manager.go:49-69,137-148` (`restore`, `WorkspaceManager.reserveHome`) eagerly opens all `Enabled` Homes on daemon boot, competing directly with open user workspaces for the default `16`-slot engine pool (`CodeCapacityExceeded`).
  3. **Self-Wake Circular Dependency Under Hibernation**: `internal/daemon/goal_controller.go:24-63` (`goalSource.NextDue`) queries the live `Engine.BotStore()` to discover due Goals, Watches, Cards, Routines, and Dispatches; closing the `Engine` removes the scheduler source needed to wake it.
  4. **Single-Dispatch Lease Prevents Hibernation and Parallelism**: `internal/daemon/dispatch_controller.go:108` limits each Home to one live dispatch worker while holding the Home store open to renew leases.
- **Converged Reconstruction**:
  **`1 Bot Home = 1 independent human trust, revocation, and private-preference Principal`**—never a unit of intra-project role scaling. In Company mode, appointing, cloning, naming, and dismissing `FE-Alice` or `BE-Order-1/2` maps to lightweight **`RosterSeat` rows inside the PM Bot's single SQLite store**; owner preferences stay in `PM MEMORY.md`, while repository architecture and domain lessons live in the target workspace's **`Cognitive Core`**. Separate `Bot Homes` are instantiated only across distinct human principals or compliance isolation boundaries.

### 3.2 Falsification 2: Refuting "Existing `workspace_dispatch` Already Supports Subagent Fan-Out and Engineering Verification" (`DR-0001-F6`)

- **Source-Code Evidence (`code_probe`)**:
  1. **Restricted Native Dispatch Surface**: `runtime/bot_home.go:83` sets `disableSubagents: true`, and `runtime/dispatch_native.go:88-94,135` exposes only `list_dir`, `read_file`, and three file-edit tools (`WorkUnitToolsEnabled() == false`, no search, no shell, no child fan-out).
  2. **`Verified` Checks Reply-Text SHA-256, Not Code Validity**: `internal/dispatch/contract.go:28` (`ValidateSpec`) requires a pre-approved `FinalSHA256` digest at order creation; `runtime/dispatch.go:259` (`ev.Verified = ev.FinalSHA256 == job.Order.FinalSHA256`) and `internal/session/dispatch_home_result.go:162` (`dispatchAcceptsGoal`) compare final reply text digests. Open-ended coding tasks cannot pre-hash prose replies, and a matching `"accepted"` string does not prove code compiles or passes tests.
  3. **Brittle Failure Transition**: `internal/session/dispatch_home_result.go:114` transitions any `outcome != "succeeded"` directly to `blocked`, reserving `stall_count` retry (`<3` attempts back to `ready`, lines 136–144) only for runs that `succeeded` without satisfying acceptance.
- **Converged Reconstruction**:
  First prove that one manually authorized native order delivers exactly what passed verification. Reply matching and `report_keys` establish only their respective output claims. Engineering checks freeze `(ID, SpecDigest, ApprovalEpoch)` and distinguish `GuardChecks`, Goal `AcceptanceChecks` and the `AllowedChecks` ceiling. After `SealCandidateTree`, construct the deterministic commit before independent checks. Only clean, in-scope failures are eligible for batch-scoped `StallBreaker` retries.

### 3.3 Falsification 3: Refuting Cross-Worktree `WriteLeases`, Slot-Holding `contract_drift`, and Free-Text `shared_board` (`DR-0001-F4`, `DR-0001-F7`)

- **Codebase & Concurrency Counterexamples (`code_probe` + `invariant_violation`)**:
  1. **In-Memory `WriteLeases` Are No-Ops Across Worktrees**: `internal/editing/store.go:484-494` (`LeaseStore.checkLocked`) tracks physical paths in memory and permits writes whenever `requiredLeaseID == ""` and no other holder locks that path—`/wt/a/api.go` and `/wt/b/api.go` never collide, nor does `LeaseStore` act as a crash-persistent authorization whitelist.
  2. **Silent Semantic Tears Without File Overlap & Non-Atomic Main-Checkout `--ff-only`**: `runtime/worktree_handoff.go:152-231` (`ApplySessionWorktree`) checks only `OverlappingFiles`, allowing cross-package signature/unit mismatches to break builds silently; furthermore, empirical Git red-teaming proved that user main checkouts commonly carry uncommitted drafts and `git merge --ff-only` is non-atomic—mutating working-tree files and index before failing `exit 128` on a ref lock, overwriting colliding ignored user files, and firing user `post-merge` hooks.
  3. **Hold-and-Wait Slot Deadlock on `contract_drift`**: Concurrent child slots are capped (default `8`, max `32` in `config/types.go:214`), and `runtime/tasks.go:572` (`workerPrompt`) currently states `"never deviate or add scope"`. Workers lack a blocking wait tool; polling while holding all 8 slots blocks the parent from spawning an integrator task.
  4. **$O(N^2)$ Board Amplification & Reviewer Contamination**: `internal/session/worker_messages.go:54-92` already supports sibling-to-sibling messaging under one `RootID` (1,000-message cap). Broadcasting free-text posts across $N=32$ workers at $b=256$ tokens costs $N(N-1)b = 253,952$ input tokens on initial reads plus extra inference turns, while exposing independent `reviewers` to peer guesses destroys review independence.
- **Converged Reconstruction**:
  - **Separate write scope, publication and user application.** Persistent repo-relative `PathFence` excludes `ProtectedPaths`. Pin batch `H0` from the latest delivery OID. Target serializes `VerifyAndPublishDeliveryRef` per ref under `mergeQueueLeaseID`. With `H_k = H0` and valid proof, publish the same `C` directly. Otherwise run `git merge-tree` under isolated Git configuration, audit paths and all `PinnedContracts`, construct `H_int` and verify that exact commit. Home's `bot_dispatch_merges` records publication only: persist `issuing` before CAS on `refs/lcx/delivery/<goalId>` without touching the user checkout.
  - **Resource-Releasing, Prose-Free `blocked_contract_drift` Terminal Exit**: Align `workerPrompt` and require workers hitting contract mismatches to seal clean in-fence progress and exit immediately with structured `blocked_contract_drift` bound to Core-inherited `work_unit_id` and `contract_rev` (retaining free-text prose in Target only so Target text never enters PM Home).
  - **Bounded facts and blind first review.** Route `path@rev` typed facts by dependency through same-root `worker_messages`, with root-wide `RootID` caps on both events and fan-out deliveries plus a per-turn injection budget. Independent dispatches relay through the PM. Withhold sibling messages until the first verdict and acknowledge only injected rows via `seq IN (...)`.

### 3.4 Falsification 4: Refuting Static Budget Pre-Carve-Out and Isolating Accounting vs. Effect Holds (`DR-0001-F8`)

- **Codebase & Ledger Counterexamples (`code_probe` + `invariant_violation`)**:
  1. **Quota Hoarding & Cross-DB Non-Atomicity**: Upfront seat carve-outs starve active critical-path workers while idle seats hoard quota, and separate SQLite databases cannot execute atomic cross-DB transfers ([ADR-0029](../adr/0029-managed-bots-and-continuous-goals.md)).
  2. **Zero clawback and global blocking are distinct**: `internal/session/dispatch_home_lease.go:69-74` (`settleDispatchBudget`) freezes $U = \max(0, Q - S)$ whenever `!UsageKnown || !CleanupConfirmed`, collapsing Turn-6 clawback to $\Delta = \max(0, Q - S - U) \equiv 0$; worse, `internal/session/goal_attempt.go:14` (`CampaignBudget.Exhausted`) and `dispatch_home_lease.go:22` globally block the entire parent `Goal` whenever `UnknownRequests > 0 || UnknownMS > 0`—a single non-critical worker timeout halts 90% remaining capacity. With $Q=10,S=3,U=7$, $S+U=Q$ conserves the slice exactly. Zero clawback is correct. F8 violates `disjoint_progress` by blocking unrelated work despite independent unreserved capacity.
  3. **`OMP` Unmetered Requests & Post-Exhaustion Card Lockout**: `internal/dispatch/contract.go:53` mandates `Requests == 0 && Tools == 0 && ExternalFallback == true` for `OMP`, which cannot share an integer request conservation law; and once budget hits zero, `ClaimGoal` denies model admission so PM Bot cannot run a turn to emit `show_card`.
- **Convergence (Planned)**:
  - **Two-way admission.** `ClaimGoal` and dispatch share `AvailableBudget`, each respecting reservations by other control turns and orders. Transfer the current Attempt from reserved to settled in one transaction; `conditional → held` excludes only its own batch's reservations. Apply the same accounting to Goal, Routine and applicable seat limits; clamp `billed_active_ms` and record cleanup spillover as `overrun_ms`.
  - **Separate usage and effects.** `usage_known × effect_confirmed` are independent. Revocation can erase the order body, so cleanup and settlement use the reservation's frozen limits. Charge missing usage at the remaining upper bound without locking unrelated slots. Mark external `OMP` requests and tools as `unmetered`, bounding `ext_dispatches` and `ext_wall_ms` separately. OMP fences the shared workspace across Homes at `issuing`; an unconfirmed native checkout holds only itself. Even without Home, Target can release a physical hold on local cleanup proof or explicit Owner resolution. Home separately reconciles `frozen` rows against the order and recomputed evidence digests.
  - **Process outstanding facts before declaring exhaustion.** Waiting for a dispatch, human publication or reconciliation must not revoke the authority needed to finish. Model these as `paused` reasons (`waiting_dispatch`, `waiting_publish`, `waiting_reconcile`), not terminal `blocked` transitions. Allow authorized zero-model work and reduce again when the hold clears. Ordinary Goal revisions cannot suppress reconciliation alerts while the fact remains unresolved. A Routine top-up requires separate authority bound to the original approval digest without editing the Spec. Acceptance requires the next real trigger, Episode creation and successful Claim.

### 3.5 Falsification 5: Calibrating Auxiliary Routing and Measurable Proactivity (`DR-0001-F2`)

- **Source-Code Calibrations**:
  - `watchdog` is purely local and sends zero model requests (`runtime/auxiliary.go:44`);
  - `Engine.auxiliaryCompletion` (`runtime/auxiliary.go:34`) refuses calls when `hasModelLimit(r.Budget)` is true and records no `source_fences`;
  - `StartBotTurn` (`runtime/bot_home.go:91-169`) runs inside `Bot Home` loading `SOUL.md` / `MEMORY.md` (L2 single-turn, not stateless L1);
  - `usage_status` (`runtime/subagents.go:146-158`) reports local priced USD, unpriced tokens, and slot counts while returning `ProviderQuota: "unknown"`.
- **Implication for managed `@vision`**: Four images require four vision requests and one main request, not one request for the turn. Preflight the bounded batch against the Run budget using `window.Estimate(visionReq.Messages)`, not Base64 bytes. An `attachment_ref` fence must also prevent replay of its description and downstream artifacts through their derivation lineage.
- **Converged Framing**: Replace duration-based L0/L1/L2 buckets with a **Proposal / Admission / Execution Authority Matrix**, and retain `Act-Until-Boundary` plus `Goal` high-water evidence continuation (`internal/session/goal_decision.go`) while measuring proactivity via **time-to-first-verified-progress, human interventions per accepted goal, futile retry ratio, and total cost per verified delivery** rather than uncontrolled model-size claims.

### 3.6 Empirical revision: what counts as the same delivery (`DR-0001-F6`, `DR-0001-F7`, `DR-0001-F8`)

- **Scope is not proof of content.** Deleting `src/[id].ts` with a nonliteral pathspec can also match `src/i.ts`. A changed `.gitignore` can even change what plain `git add` accepts. Target derives `DispatchWitness` from the same HEAD, index and disk snapshots. Select by `H0` ignore rules, counting but omitting new ignored artifacts and retaining tracked changes. Use `git add -f --` only on selected literal paths in the isolated index and compare the exact path, mode and object delta, including deletions. Protect build configuration and `.gitattributes` at every depth.
- **A clean final state does not prove independence.** One check can rewrite input, another read it and a third restore it. Preflight baseline Guards with frozen read-only dependencies before spending model budget. Give verification its own `verifyMs` outside Worker `maxWallMs`, still capped by the parent deadline. Construct `C` first, then require fresh checks at detached `HEAD=C` with independent Git metadata, OS-enforced read-only inputs, private scratch and a separate cache copy per check. The candidate ref is create-only; only a bounded, path-free `VerificationCertificate` crosses stores as proof.
- **Publication and application recover differently.** A shared dispatch uniqueness key can block legitimate application after publication. Human publication relies on independent current approval and proof, not a surviving execution grant. Recover by ref state: record success if included, recheck before retrying at the original tip, or synthesize and verify again if advanced without inclusion. An OID-only change is not tree progress. Target's `worktrees.verifyAndApply` requires separate human authority and new synthesis and verification if mainline advances. Application is not atomic; GC retains unresolved receipts, and `partial` / `outcome_unknown` blocks retries on that checkout pending reconciliation, including explicit human resolution.
- **Observed does not mean available or consumed.** With a limit of three requests, two spent and one held by a sibling, the controller cannot claim one more. Observing two results but consuming only the first cannot advance the cursor to two. Revoking the last slot or cancelling a merge must not strand unread results waiting for a Worker that no longer exists. These counterexamples constrain the proposed concurrency design; they do not demonstrate an implementation.

---

## 4. Architectural Delta & Canonical Mapping

Honoring the [Documentation guide](../operations/documentation-guide.md) ("One canonical document per question"), this section records only the compressed object model, current implementation status, and proposed ADR amendments rather than duplicating a parallel runtime specification.

### 4.1 Compressed "2 Config + 3 Runtime Objects" Model

- **Static Configuration Catalog (2 Objects)**:
  1. **`Model Route` (`config/roles.go`, `config/lease.go`)**: provider/model failover chains and explicitly trusted auxiliary routes.
  2. **`Agent Profile` (`config/agents.go`)**: specialist instructions, allowed usage (`conversation | delegation | both`), and authority ceilings.
- **Runtime concepts (three categories, not three authoritative stores; extensions below are design targets)**:
  1. **`Principal` (Human or `internal/bot.Home`)**: holds durable identity (`SOUL.md`), owner-asserted preferences (`MEMORY.md`), and trust boundaries; intra-domain team rosters project as lean single-store `RosterSeat` rows.
  2. **`Goal / WorkOrder` (`internal/session/goals.go`, `internal/dispatch/`)**: freezes the five-way authority intersection ($\text{Principal} \cap \text{OrderGrant} \cap \text{WorkspaceTrust} \cap \text{ProfileCeiling} \cap \text{HarnessCapability}$), repo-relative `PathFence` and `ProtectedPaths`, `GuardChecks` / `AcceptanceChecks` / `AllowedChecks`, `contractRev`, and bounded reservation slices.
  3. **`Run` (`runtime/`)**: execution facts and evidence on one unified engine, where concurrency width, reviewer blind-review isolation, and pure object-store 3-way synthesis + OS-sandboxed checks + Git CAS delivery-ref merge gates follow task dependency and evidence independence.

**Four facts have distinct authorities.** Frozen contracts, approval digests and epochs establish authority. Home reservations and settlement establish budget use. Target tickets, effects and results establish execution and side effects. Exact Git OIDs, certificates and the delivery ref establish verification and delivery. Model replies, disconnect estimates and the current checkout cannot substitute for that evidence.

### 4.2 Implementation Status & Proposed ADR Amendments

| Capability | Baseline Status (`47c55799`) | Canonical Code / ADR Anchor | Planned Evolution & ADR Boundary |
|---|---|---|---|
| **Model Routes & `title`/`compaction` Auxiliary Calls** | **Implemented** | `config/roles.go`, `config/lease.go`, `runtime/auxiliary.go` | Budgeted `@vision` fallback (`window.Estimate(Messages)` + per-image `attachment_ref` fences) and `@commit` remain **Planned** |
| **Stateless Agent Profiles & Sibling Messaging** | **Implemented** | `config/agents.go`, `internal/session/worker_messages.go` ([ADR-0009](../adr/0009-agent-catalog-and-model-lists.md), [ADR-0019](../adr/0019-execution-runtime.md)) | Root-wide bounded `path@rev` typed facts and selective `seq IN (...)` ACK blind-first-pass review are **Planned** |
| **Bot Home, Persistent Chats, Goals, Sentinel & Single Dispatch** | **Implemented** | `internal/bot/`, `runtime/bot_home.go`, `runtime/dispatch*.go` ([ADR-0029](../adr/0029-managed-bots-and-continuous-goals.md)) | Current `workspace_dispatch` requires `FinalSHA256` reply digest and 1 active dispatch per Home |
| **Candidate verification and delivery** | **Planned (A, B)** | [ADR-0030 v2.2](../adr/0030-verifiable-delegation-seats-and-merge-gates.md) §2.1, §2.4 (D1, D4); amends ADR-0019/0029 | CAS to verified `C` on an unchanged base with valid proof; otherwise verify `H_int` first. Explicit application needs separate authority. |
| **Delegation, budgets and multiple slots** | **Planned (C, D)** | ADR-0030 §2.2–2.4 (D2–D4), §3 equations; amends ADR-0029 | Envelopes retaining `client_id` allow derivation without pre-existing orders; two-way budget handoff, orthogonal reconciliation, authority epochs and actual consumption prefixes. |
| **Seats, cognition, blind review, modality and staged compatibility** | **Planned (E; compatibility throughout A–E)** | ADR-0030 §2.2, §2.4–2.6 (D2, D4–D6), §4.2 staged migrations | Single-store `RosterSeat`, root-wide fact limits and per-image retraction. Three new business tables in total across five slices, not a single migration. |

---

## 5. Decision Fork Ledger

For forks and source anchors see [`0001.forks.jsonl`](0001.forks.jsonl). Under the [corpus v2 contract](README.md), conditional reversal is a **single-axis patch** on the chosen design, not a return to the entire rejected bundle. In F7 only the lock inside a shared physical checkout changes to require `requiredLeaseID`; cross-worktree integration checks, blind review and the ban on all-to-all free-text boards remain intact.

| Fork ID | Falsifier Type | Steelman Rejected Branch | Converged Chosen Branch | Reversal Boundary (`reconsider_when`) |
|---|---|---|---|---|
| **`DR-0001-F1`** | `human_reframe` | Demote `Bot` to a stateless external IM/Webhook transport adapter | `Bot` as a stateful embodied Principal (`SOUL/MEMORY/Goal` + trust boundary) | Stateless single-shot CLI scope where external chat acts purely as a text relay with zero cross-session ownership |
| **`DR-0001-F2`** | `code_probe` | Duration-based L0/L1/L2 routing `watchdog`/`vision` via `auxiliaryCompletion` and `StartBotTurn` in stateless L1 | Proposal / Admission / Execution Authority Matrix; local `watchdog`, budgeted/per-image-fenced `vision`, L2 `StartBotTurn` | Only if `auxiliaryCompletion` is extended to participate in run budget admission and per-attachment `source_fences` |
| **`DR-0001-F3`** | `invariant_violation` | Dedicated permanent `Bot Home` per specialist role | Persistent stateless `Agent Profile` + concurrent ephemeral `git worktree` runs | Distinct human principals or compliance domains requiring physically isolated credentials and independent revocation |
| **`DR-0001-F4`** | `invariant_violation` | Zero-deviation literal obedience, or holding `ChildSlot` while polling for `contract_drift` replies | Tactical autonomy inside `PathFence` + frozen Checks; slot-releasing structured `blocked_contract_drift` exit bound to `work_unit_id` | Runtime support for zero-slot, zero-lock suspended continuations |
| **`DR-0001-F5`** | `code_probe` (counter-sycophancy audit) | Company mode cloning hibernatable child `Bot Homes` storing domain expertise in `MEMORY.md` | Lean single-DB `RosterSeat` rows in PM `BotStore`; preferences in `MEMORY.md`, domain knowledge in workspace `Cognitive Core` | Multi-owner trust isolation after daemon-level cold-wake indexing exists outside `Engine.BotStore()` |
| **`DR-0001-F6`** | `code_probe` | Treat pre-approved reply `FinalSHA256` and `Verified` as proof of code correctness | Exact tree sealing, independent checks on the deterministic commit, separate `GuardChecks` and `AcceptanceChecks` | Only deterministic fixed text can switch to reply-digest matching; it cannot prove code correctness |
| **`DR-0001-F7`** | `invariant_violation` | In-memory cross-worktree `WriteLeases`, merging on file disjointness alone and all-to-all `shared_board` | Persistent `PathFence`, actual integration commit checks, delivery-ref CAS and bounded facts with blind review | Only cooperative writes inside one physical checkout can use `LeaseStore` with explicit `requiredLeaseID` |
| **`DR-0001-F8`** | `code_probe` | Upfront static sub-budget carve-out plus global parent freeze on any `Unknown > 0` | Single-ledger self-excluding ancestor-cap slices + clamped billed time + orthogonal `usage_known × effect_confirmed` holds & `OMP` `ext_*` caps | Unbounded or non-idempotent external financial side-effects requiring immediate global halt on any uncertainty |

---

## 6. Known Limitations, Open Empirical Questions & Priorities

1. **Empirical Questions Awaiting Measurement**:
   - **Merge throughput**: Measure independent OS-sandboxed checks, synthesis and queuing in mixed Go and TypeScript repositories. The concurrency knee is an estimate to calibrate, not a queue-free guarantee; see ADR-0030 §3 for equations.
   - **Upstream Prompt-Cache Affinity Under Parallel Fan-Out**: `internal/agent/loop.go:307` currently scopes cache affinity per `SessionID`; whether sharing root-prefix affinity keys across same-profile workers reduces cold-start input cost requires live provider billing receipts.
   - **Public baseline and corpus scale**: Check baseline reachability before public replication. `DR-0001` is a single seed family, restricted to `split="test"` under corpus v2. Measure position, length and ID heuristics on concrete exports; reversal or rehashing cannot prove universal zero scores. L3 export and regression gates remain planned, separate from runtime acceptance.
2. **Vertical roadmap and acceptance** ([ADR-0030 v2.2 §6](../adr/0030-verifiable-delegation-seats-and-merge-gates.md), **Proposed**; all A–E Planned, `G01`–`G12` are requirements, not results):
   - **A · `0051` / Host `1.21`**: One manually authorized native order, reopened approval, exact tree sealing, independent verification and candidate-ref recovery.
   - **B · `0052` / Host `1.22`**: Continuous delivery baseline, delivery-ref CAS and separate explicit workspace application.
   - **C · `0053` / Host `1.23`**: Envelope derivation, two-way budget handoff, orthogonal accounting, Target-side physical isolation and authorized top-ups.
   - **D · `0054` / Host `1.24`**: Whole-batch admission, multi-slot revocation, authority epochs and wakeups based on the contiguous prefix actually consumed.
   - **E · `0055` / Host `1.25`**: Lean seats, cognition, root-wide bounded facts and blind first review, managed `@vision` and three Desktop postures (`0 coreCalls`).
