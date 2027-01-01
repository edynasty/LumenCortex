# Architecture Decision Records

ADRs record durable architectural decisions and their trade-offs.

Use an ADR when a decision changes a major boundary or creates a compatibility constraint.

## Naming

```text
0001-short-decision-title.md
0002-next-decision.md
```

Use the next sequential number.

## Status

Use one of:

- Proposed
- Accepted
- Superseded
- Rejected

When superseding a decision, link both directions.

## Good ADR candidates

- transactional Git worktree isolation,
- rollback semantics,
- embedding retrieval architecture,
- Skills packaging/discovery,
- browser/vision trust boundaries,
- persistence format changes.

Ordinary implementation details and bug fixes do not need ADRs.

Use [0000-template.md](0000-template.md) as the starting point.


## Accepted decisions

- [0025 — Subagent launch, recovery and result delivery](0025-subagent-recovery-contract.md) (contract; not implementation acceptance)
- [0026 — Host Platform and the Stable Host Contract v1](0026-host-platform-and-stable-host-contract.md) (HP-P0/HP-P1 authorized; implementation reviewed separately)
- [0027 — AnchorFold + Light context architecture](0027-anchorfold-light-context-architecture.md) (Accepted; Slices 1–3 Implemented / Validated; MoveLight opt-in)
- [0028 — External ACP harnesses are Core run executors](0028-external-acp-harnesses.md)
- [0029 — Managed Bot Homes, durable Goals and continuous execution](0029-managed-bots-and-continuous-goals.md) (contract; implementation validated per slice)

- [0001 — Go runtime migration](0001-go-runtime-migration.md)
- [0002 — Bounded-memory runtime invariants](0002-bounded-memory-runtime.md)
- [0003 — Adaptive cognitive control plane](0003-adaptive-cognitive-control-plane.md)
- [0004 — M2.3 model runtime cutover decisions (D1–D6)](0004-m23-model-runtime-decisions.md)
- [0005 — Session worktree ownership, leases and deletion](0005-session-worktree-ownership-and-deletion.md)
- [0006 — Task context, resolution and conversational execution](0006-task-context-resolution-and-conversational-execution.md)
- [0007 — Cognitive layer status and growth path](0007-cognitive-layer-status.md)
- [0008 — Configurable agent concurrency](0008-configurable-agent-concurrency.md)
- [0009 — Agent catalog and per-agent model lists](0009-agent-catalog-and-model-lists.md)
- [0010 — Thread notes and recall over the session store](0010-thread-notes-and-recall.md)
- [0011 — OMP session import](0011-omp-session-import.md)
- [0012 — Core plugin platform and session import sources](0012-core-plugin-platform.md)
- [0013 — Project inputs and workspace trust](0013-project-inputs-and-workspace-trust.md)
- [0023 — Unified cognitive lifecycle and observed application](0023-unified-cognitive-lifecycle.md) (accepted in the isolated candidate; not merge/release approval)
- [0024 — Candidate-specific context projection, causal repair floors, and deterministic budget guards](0024-candidate-context-projection-and-budget-guards.md) (accepted for implementation in isolated candidate; merge/release approval remains with Owner)

## Proposed decisions

- [0014 — Per-call approval for a tool call above the run's ceiling](0014-per-call-approval-above-the-ceiling.md)
- [0019 — Execution runtime: tool timeouts, run deadlines, background jobs, timers, diagnostics](0019-execution-runtime.md)
- [0020 — The agent's working notebook](0020-agent-notebook.md)
- [0030 — Verifiable engineering delivery, delivery-ref CAS publication vs. explicit checkout application, delegated budgets and multi-slot collaboration](0030-verifiable-delegation-seats-and-merge-gates.md) (v2.2, Proposed amendment to 0019/0029; A–E all Planned, each with its own Schema `0051`–`0055` and Host API Minor `1.21`–`1.25`)
