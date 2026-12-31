# ADR-0023: Unified cognitive lifecycle and observed application

On child continuation, [ADR-0025](0025-subagent-recovery-contract.md) requires the original
launch contract and current parent authority. Its barrier uses this ADR's existing settlement
path; neither recovery nor a later project activation can widen the admitted posture.

- **Status:** Accepted for the isolated completion candidate; merge/release approval remains with Owner.
- **Date:** 2026-11-13
- **Owners:** Astra, Cognitive Core implementation owner
- **Supersedes:** Candidate-only host-demo application and tool-end-as-use assumptions; no historical evidence is rewritten.
- **Superseded by:** none

## Context

### Session posture on continuation

A new session inherits current activation at admission. A continuation intersects the newest
executed posture with current activation and the requested restriction; enabling a project cannot
grant an existing session cognitive tools, writes or settlement it previously lacked. An explicit
opt-out also remains an opt-out for host-origin use. Admission and execution start are separate
checkpoints: failed preparation is not a grant. A child's first delegated start requires the live
parent credential; a host-approved deferred launch can instead use the related parent's committed
ceiling. Parent deletion and revocation invalidate the grant. A relation or posture alone does not
restore a child's budget, deadline or tool authority: an uncontracted child restart is refused
before preparation pending the session launch contract.

The imported `91af861` candidate has scoped evidence, native graph revisions, privacy fences and conditional Experience APIs. Ordinary Agent runs did not traverse the Experience lifecycle; unrelated successful tools could be mistaken for strategy reuse. Graph retention, pinned dependencies and evidence-aware decisions needed a shared execution/state boundary.

### Candidate discovery is pull-only

Enabling cognition offers tools; it does not request a search. Neither ordinary Start nor admitted Host preparation may read candidate records, fingerprint files for cognition, execute candidate checks or insert locators in the transcript, system prompt or Task State. Existing Task State constraints, terminal maintenance, recovery and the fences on historical `origin=knowledge` messages are independent of this rule.

An explicit `read_knowledge` lists candidates, searches by topic or opens an ID. Only a top-level tool reader can rerun approved checks. Across its calls, `knowledgeReader.revalidate` attempts each bound check at most once, at most `MaxRevalidations` (2) distinct checks in total. Its remaining check time starts at `RevalidationBudget` (15 s) and decreases by the elapsed wall time of each `runChecks.Decide` call; no further checks run at or below zero. A timeout is not evidence. Caller cancellation propagates. The reader reloads scope and support after an attempt. `Engine.ReadKnowledge` is a read-only host diagnostic, not a run. Tool results commit their source dependencies under `source_fences` before disclosure; a non-reader acquires no candidate edge.

For a focused query, `matchingKnowledge` uses `cognitiveRelevance`: the score is the cardinality of the intersection of distinct `threadctx.Tokens` from the query and from the claim type, rendered assertion and cited paths. Discard zero matches. Order by conflict, unknown, current, stale; within a class use descending score, retaining newest-first order on ties. Return up to 6 matches among the newest 200 qualified records. This ranking is not authority; a match itself carries maintenance provenance.

## Decision

1. Reuse one Engine, Agent Loop, SQLite Store, evaluator, source graph, Governor and existing maintenance lease. No new service, database, scheduler or autonomous Agent.
2. Add small shared native fields: epistemic class, optional model confidence, pinned `NodeRef` dependencies, host `MemoryPolicy` and revision reason. Do not invent a universal memory object. Stored qualification is historical; applicability is computed for a reader now.
3. Offer bounded propose/recall/adopt/apply/assess tools only on cognition-enabled ordinary runs. Session/run identity is framework-bound. Host retains check approval, lifecycle, sharing and privacy authority.
4. Application is explicit and matches the complete original tool sequence and canonical argument digests. Conditions are checked at adoption and again before application/actions. Ordinary policy, workflow, hooks, budgets and timeouts still apply. Stored prose is never replayed automatically; exact-action reuse is the deliberate conservative boundary.
5. Persist admission and settled execution IDs separately from outcome evidence. A complete settled failed action is an observation; denied, interrupted, incomplete or unknown execution is not confirmed use. Only an independently executed approved outcome check determines success/failure feedback, and it is executed when the application's last action has settled: the observation is kept on the receipt and no later check replaces it.
6. Finalize proposals/feedback after the existing task terminal boundary. Recovery holds the existing session run lock, marks abandoned pending applications unknown and finishes memory settlement, never repeating actions. Memory errors remain separate from task results.
7. Host Governor Apply may change tiers, archive owned unprotected nodes and canonicalize equivalent evidence. Every batch is CAS/all-or-nothing; canonical targets cannot change within it. Restore checks current sources, time and dependencies and cannot revive invalidated identities. Branch/promote/epoch remain advisory because they introduce new claims.
8. Preserve historical versions and source/consumer privacy. Reads/mutation replies project only the reader's Uses. Dependency and decision exposure use `derived_origins`; all new content participates in existing privacy purge/recovery.

Application actions share the ordinary Workflow observer and hooks. Their exact execution ID/outcome, Task State and nested result provenance settle atomically before the next action; live authority is recomputed, background jobs are refused, and a human gate or denied transition stops the sequence. No time/tool/digest search may infer invocation identity. Generic Node proposals cannot create or rewrite canonical bindings; an unchanged inactive alias pin is retained history, not a precondition for withdrawal. `read_thread` Attention includes bounded conditional Experience locators and checked counterexample warnings without promoting them to facts.

## Invariants

- No model self-verification, permission increase, inferred execution, fake PASS or unknown→fact shortcut.
- Retrieval rank, access frequency, importance and confidence do not replace evidence.
- Equal supported conflicting claims remain conflict; evidence array order cannot decide truth.
- Low-frequency safety knowledge and counterexamples are protected; capacity pressure is explicit, not destructive LRU/TTL eviction.
- Old source/revision/fence cannot overwrite new state. Privacy deletion overrides history retention.
- No hidden model reasoning, credentials or raw command text is introduced as durable cognitive memory. Commands remain in the existing observable transcript; Experience records contain digests/locators.

## Alternatives considered

- **Store summaries and credit any later successful tool:** rejected; unrelated actions and pre-existing artifacts falsely appear as learning.
- **Automatic parameterized replay / arbitrary graph promotion:** rejected; the Framework cannot establish semantic equivalence or grant new action authority. A changed method needs a genuinely observed candidate and new checks.
- **Another learning loop/database or embedding service:** rejected; existing Go contracts support the required lifecycle and small lexical retrieval without duplicated ownership.
- **TTL/LRU deletion or lossy fact merging:** rejected; recency and similarity cannot justify deleting safety/negative evidence or dropping provenance.

## Persistence and compatibility

Migration 0017 adds bounded STRICT application, proposal, decision and reader-access records plus a native kind index after unchanged Hub 0013 and cognitive 0014–0016. Existing history is not backfilled into success. The normal migration runner supplies locking, backup and rollback. Missing current tables and historical branch collisions are refused before mutation. Downgrade refuses completion rows or completion-only native metadata rather than discard evidence. Production/user databases are not migrated by this task.

The final candidate stores per-action `outcome` instead of a success boolean. Older pre-freeze candidate receipts without that exact outcome remain unconfirmed; no historical feedback or receipt is rewritten to invent credit. This is a candidate JSON contract correction, not a production schema migration.

### v1.0 integration clarification (2026-11-16)

Owner selected `8c30f75` as the sole input, accepted V-D1 fail-closed shared-Experience withdrawal and V-002/V-003 limitations, and froze SQL 0014–0017. No migration 0018 or early-candidate data conversion is authorized. A Uses-only revision preserves a pinned Experience premise; a definition, validation, state, scope or host memory-policy change does not. Started-run identity uses transactional `agent.start` checkpoint sequence, never wall-clock ordering.

The two record families share evidence/source/privacy authority but retain separate lifecycles and read paths. Experience is a Verified Procedural Macro, not general semantic learning. Native belief/negative/abstraction creation and Governor retention remain host SDK operations; model-selected tools are not automatic background behavior. V-D1 may withdraw the whole aggregate after one consumer deletion, without fencing origin-only dependent sessions; their premises become stale.

Cognitive Core and Context Space are orthogonal responsibilities within the same Go module, composed only by `runtime`. Neither directly imports the other; existing Start/tool disclosure transactions remain intact. This clarification adds no ProjectPrefix, Reference Directory, safepoint compaction, second manager or Core version/tag change. [v1.0 report](../reports/FINAL_COGNITIVE_CORE_V1_REPORT.md).

## Consequences and validation

Conditional learning, correction and governed memory are reachable through normal Agent execution. Exact-action matching, eight Uses per record and 64 KiB node bounds limit generalization and scale; no universal transfer or longitudinal benefit is claimed. Deterministic local providers drive real Engine/tools/checks/SQLite in integration tests and the public offline demo. Red/green findings, full build/vet/tests, affected Race, migration and platform results are recorded in the [completion report](../reports/cognitive-core-final-completion-2026-11-13.md), with independent status separate.

[中文](0023-unified-cognitive-lifecycle.zh-CN.md) · [Architecture](../cognitive-core/architecture.md) · [Memory lifecycle](../cognitive-core/memory-lifecycle.md).
