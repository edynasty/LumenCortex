# Architecture Blueprints & Code Citations

**English** | [简体中文](architecture-diagrams.zh-CN.md)

This visual atlas covers the **2027-01-02 Go monorepo baseline** (`Core 0.4.1-preview`, `Host API 1.25`, daemon wire `1.0`, SQLite WAL `0001`–`0056`, ADR-0023 through ADR-0030). Every blueprint is rendered in paired **English (`*.png`)** and **Simplified Chinese (`*.zh-CN.png`)** 2× Retina editions via [`docs/scripts/render-diagrams.py`](../scripts/render-diagrams.py), and every claim is anchored with RepoWiki-style verified source-line citations (`file:start-end`).

> [!TIP]
> Click any diagram below to inspect it at full 2880px width in the lightbox, or click any monospace `file.go:L1–L2` badge to jump straight to those verified lines on GitHub.

## Visual Legend

- **Solid blue / indigo / cyan / emerald / violet cards**: implemented on `main` and backed by cited Go / SQL code.
- **Rose cards / airgap dividers**: hard isolation barriers, display-thought exclusion (`reasoning_text`), and fail-closed rejection paths.
- **Dashed slate cards**: planned or explicitly disabled capabilities (never presented as shipped).

---

## 01 · Unified Monorepo System Architecture

> What are the major runtime layers, and how do Desktop, `lcx`, Control/Delegation, Execution, Cognition, and SQLite WAL interact?

<p align="center">
  <img src="../assets/architecture/system-architecture.png" alt="LumenCortex unified monorepo system architecture" width="100%">
</p>

| Component | Verified Source Anchor | Governing Contract |
|---|---|---|
| Standalone CLI & ACP Server Entry | `cmd/lcx/main.go:25-78` | [System Overview](system-overview.md) |
| Desktop Wails UDS Client (`DT-08`, `0 coreCalls`) | `desktop/internal/backend/daemon.go:92-164` | [Host Boundary](../reference/host-boundary.md) |
| Host API `1.25` & Wire `1.0` Constants | `hostapi/version.go:1-24` | [ADR-0026](../adr/0026-host-platform-and-stable-host-contract.md) |
| Core `runtime.Engine` & Run Locks | `runtime/engine.go:125-234`, `runtime/engine.go:671-706` | [Go Runtime Evidence](../operations/go-runtime-evidence.md) |

_Maintainable Mermaid topology source: [`diagrams/system-architecture.mmd`](../diagrams/system-architecture.mmd)._

---

## 02 · End-to-End Agent Turn Loop & Verification Gates

> What exact invariants govern a turn from Goal/Ticket admission to tool execution, verification, and terminal settlement?

<p align="center">
  <img src="../assets/architecture/agent-execution-flow.png" alt="LumenCortex end-to-end agent turn loop and verification gates" width="100%">
</p>

| Stage | Verified Source Anchor | Governing Contract |
|---|---|---|
| Turn Admission & Epoch Restore | `internal/agent/loop.go:220-355`, `internal/agent/context_epoch.go:62-143` | [Execution Flow](execution-flow.md) |
| Pre-LLM Human Gate Check | `internal/workflow/runtime.go:389-416` | [Workflow Contract](../reference/workflow-contract.md) |
| Candidate Projection & Envelope Admission | `internal/agent/send.go:110-289`, `internal/agent/envelope.go:498-584` | [ADR-0024](../adr/0024-candidate-context-projection-and-budget-guards.md) |
| Revision-CAS Editing & Completion Gate | `internal/editing/engine.go:454-576`, `internal/agent/verifygate.go:51-265` | [Agent Runtime](../reference/agent-runtime.md) |

_Maintainable Mermaid topology source: [`diagrams/agent-execution-flow.mmd`](../diagrams/agent-execution-flow.mmd)._

---

## 03 · Workflow Legality × Cognitive Bounded-Attention Dual Plane

> Why are Workflow Contract and Context Graph strictly separated behind an orthogonality firewall?

<p align="center">
  <img src="../assets/architecture/workflow-cognitive-dual-plane.png" alt="Workflow legality plane and Cognitive bounded-attention plane" width="100%">
</p>

| Plane / Barrier | Verified Source Anchor | Responsibility |
|---|---|---|
| Workflow Tool Allowlist & Route Progress | `internal/workflow/runtime.go:60-252` | Deterministic legality & per-step tool authority |
| Evaluator Spec & Check Verdict | `internal/evaluator/evaluator.go:251-322` | Sandboxed verification—never trusts model self-claims |
| Source Retraction Fences | `internal/session/fences.go:60-136` | Immediate downstream block on revoked inputs |
| 4D Context Graph & MoveLight | `internal/session/cognitive_graph.go:72-193`, `internal/agent/movelight.go:116-231` | Scoped, provenance-backed recall under token budgets |

_Maintainable Mermaid topology source: [`diagrams/workflow-cognitive-dual-plane.mmd`](../diagrams/workflow-cognitive-dual-plane.mmd)._

---

## 04 · SQLite WAL (`0001`–`0056`), Isolation & Fail-Closed Recovery

> What survives crashes or restarts, where is it persisted, and how do incomplete runs reconcile fail-closed?

<p align="center">
  <img src="../assets/architecture/persistence-data-flow.png" alt="SQLite WAL 0001–0056 persistence and recovery topology" width="100%">
</p>

| Storage Surface | Verified Source Anchor | Invariant |
|---|---|---|
| Latest ContextEpoch Migration (`0056`) | `internal/migrate/sql/0056_context_base_seq.sql:1-8` | Distinguishes active seq `0` from unset `NULL` |
| ContextEpoch Store Persistence | `internal/session/context_epoch.go:60-107` | Anchors replay without reloading full transcript |
| Crash Restart Reconciliation | `runtime/engine.go:686-706` | Incomplete runs never recover as succeeded |
| Display-Thought Airgap Column | `internal/session/display_thoughts.go:15-104` | `reasoning_text` is display-only under source fences |

_Maintainable Mermaid topology source: [`diagrams/persistence-data-flow.mmd`](../diagrams/persistence-data-flow.mmd)._

---

## 05 · Candidate Context Projection, `ContextEpoch` & `AnchorFold`

> How does LumenCortex keep every LLM input finite, cache-stable across candidate models, and free of leaked reasoning?

<p align="center">
  <img src="../assets/architecture/context-projection-budget.png" alt="Candidate context projection, ContextEpoch, and AnchorFold budget architecture" width="100%">
</p>

| Mechanism | Verified Source Anchor | Governing ADR |
|---|---|---|
| Candidate Projection & Prefix Pricing | `internal/agent/send.go:110-289` | [ADR-0024](../adr/0024-candidate-context-projection-and-budget-guards.md) |
| Run-Level Epoch State & Restoration | `internal/agent/context_epoch.go:35-180` | [ADR-0024](../adr/0024-candidate-context-projection-and-budget-guards.md) |
| MoveLight Evicted-History Recall | `internal/agent/movelight.go:116-231` | [ADR-0027](../adr/0027-anchorfold-light-context-architecture.md) |
| Envelope Digests & Fence Validation | `internal/agent/envelope.go:348-584` | [ADR-0018](../adr/0018-request-provenance-and-fences.md) |

---

## 06 · Managed Bots, Exclusive Roster Seats, Blind Review & CAS Merge Gates

> How do ADR-0029 & ADR-0030 orchestrate parallel workers in isolated worktrees without allowing unverified merges?

<p align="center">
  <img src="../assets/architecture/verifiable-delegation-flow.png" alt="Managed Bots, exclusive roster seats, blind review, and CAS merge gates" width="100%">
</p>

| Stage | Verified Source Anchor | Governing ADR |
|---|---|---|
| Delegation Accounting & Batch Schema | `internal/migrate/sql/0053_delegation_accounting.sql:1-40`, `internal/migrate/sql/0054_dispatch_batches.sql:1-40` | [ADR-0030](../adr/0030-verifiable-delegation-seats-and-merge-gates.md) |
| Cross-Goal Exclusive Roster Seats | `internal/session/roster.go:74-226` | [ADR-0030](../adr/0030-verifiable-delegation-seats-and-merge-gates.md) |
| Isolated Blind Review & Sandboxed Checks | `internal/agent/verifygate.go:455-493`, `internal/evaluator/candidate_sandbox.go:223-309` | [ADR-0030](../adr/0030-verifiable-delegation-seats-and-merge-gates.md) |
| Atomic CAS Delivery Publication | `internal/session/dispatch_home_merge.go:148-315`, `internal/dispatch/delivery.go:5-25` | [ADR-0030](../adr/0030-verifiable-delegation-seats-and-merge-gates.md) |

---

## 07 · Workspace Trust, Sandboxing, Retraction Fences & Display-Thought Airgap

> Where are the exact trust boundaries between Desktop, workspaces, sandboxes, retracted sources, and external ACP engines?

<p align="center">
  <img src="../assets/architecture/security-trust-isolation.png" alt="Workspace trust, sandboxing, source fences, and display-thought airgap" width="100%">
</p>

| Trust Boundary | Verified Source Anchor | Security Guarantee |
|---|---|---|
| Desktop `DT-08` UDS Client Grants | `desktop/internal/backend/daemon.go:44-164` | `0 coreCalls`; negotiated capability grants |
| Candidate Sandbox (Seatbelt / bwrap) | `internal/evaluator/candidate_sandbox.go:223-339` | Isolated check execution & toolchain fingerprinting |
| Cascading Revocation & Fences | `internal/session/fences.go:60-227` | Halts jobs & blocks derived lineage downstream |
| External ACP Non-Sandboxed Boundary | `internal/acpclient/launch.go:70-194` | Explicit user-space trust & budget-gate refusal |

---

## 08 · Cognitive Core v1.0, Verified Experience & Host Lifecycle Governor

> How does Cognitive Core model Scope/Time/Evidence/Belief, validate Experience reuse, and restrict governance to the Host?

<p align="center">
  <img src="../assets/architecture/cognitive-experience-lifecycle.png" alt="Cognitive Core v1.0, Verified Experience, and Host Lifecycle Governor" width="100%">
</p>

| Cognitive Responsibility | Verified Source Anchor | Current Status |
|---|---|---|
| Immutable 4D Context Graph & Visibility | `internal/session/cognitive_graph.go:72-258`, `internal/session/cognitive_graph.go:312-410` | Implemented & tested on `main` |
| Verified Experience Commit & Settlement | `internal/session/experience.go:177-437` | Requires host-approved check proof |
| Host-Only Lifecycle Governor | `internal/cognition/governor.go:153-289`, `internal/cognition/governor.go:331-465` | Deterministic CAS tx (Model Curator & Autonomous Epoch disabled) |

---

## Historical Control-Plane Reference & Honesty Boundary

- **Historical Node.js Control-Plane Diagram**: [`diagrams/cognitive-control-plane.en.mmd`](../diagrams/cognitive-control-plane.en.mmd) documents the retired Node.js M2.2 prototype (`Jev/Laya` advisory layers were removed from Go in M2.3; see [ADR-0004](../adr/0004-m23-model-runtime-decisions.md)).
- **Explicit Non-Claims**: Diagrams do not override test evidence. Vector/embedding retrieval, separate physical cold storage tiers, Linux host/VM cgroup/UID Broker acceptance, and measured long-term cognitive learning gain (`causal_benefit_unmeasured`) remain explicitly unshipped or gated. See [Standalone Readiness](../operations/standalone-readiness.md) and [Validation](../operations/validation.md).
