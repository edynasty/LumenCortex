# System overview

## What LumenCortex is

LumenCortex is a standalone persistent cognitive coding agent built as a Go monorepo (Core at repo root, Wails Desktop under `desktop/`).

It is not only an LLM wrapper, not only a workflow engine, and not only a graph-memory plugin. The runtime combines:

- a durable cognitive graph (`cognition_nodes` / `cognition_edges`),
- candidate-specific context projection, `ContextEpoch` (`sessions.context_base_seq`), and `AnchorFold`,
- a multi-turn coding Agent loop with display-thought isolation (`session_messages.reasoning_text`),
- deterministic Workflow Contracts and verifiable delivery merge gates (ADR-0030),
- Managed Bot Homes, persistent Goals, Watch/Sentinel, Routines, and Cards (ADR-0029),
- Desktop Wails Host communicating strictly via the `lcx` UDS daemon (`DT-08`, `0 coreCalls`, Host API `1.25`),
- external ACP harnesses (OMP, Antigravity, OpenCode; ADR-0028),
- workspace tools, sandboxed shell/checks, LSP, MCP, DAP, persistent Eval, and Subagents,
- SQLite WAL storage (schema `0001`–`0056`),
- evidence-driven validation.

The central design goal is to allow long coding tasks to retain useful knowledge without replaying the entire history into every model request.

## System architecture

<p align="center">
  <img src="../assets/architecture/system-architecture.png" alt="LumenCortex system architecture" width="100%">
</p>

_Maintainable topology source: [`diagrams/system-architecture.mmd`](../diagrams/system-architecture.mmd)._

Source: `docs/diagrams/system-architecture.mmd`.

### Diagram legend

- dark blue: entry surface,
- indigo: workflow / control-plane constraints,
- cyan: cognitive retrieval and attention,
- green: active execution,
- orange: external/runtime integration,
- purple: durable persistence,
- dashed gray: planned or incomplete.

## Three state domains

### 1. Workflow state

Workflow state answers:

> What stage is the task in, what may happen next, and what evidence is required before progress is accepted?

It contains:

- Facts,
- current Action,
- Routes,
- Outcomes,
- condition or human Gates,
- per-Action allowed tools.

Workflow state is deterministic runtime state. It is not model opinion.

### 2. Cognitive state

Cognitive state answers:

> What has the system observed, inferred, learned, contradicted, promoted, or needs to attend to now?

It contains:

- Evidence,
- Beliefs / hypotheses,
- negative knowledge,
- entities and abstractions,
- tool observations,
- Context Graph relations,
- Attention Light state,
- Cognitive Git history.

The persistent graph may grow while each individual model working set remains finite.

### 3. Execution state

Execution state performs work:

- Agent Loop,
- provider requests,
- tool calls,
- workspace reads and edits,
- shell/test processes,
- LSP,
- MCP,
- Subagents,
- Session persistence,
- cancellation and resume.

Workflow constrains execution. Cognitive state supplies relevant context to execution.

## Component responsibilities

| Component | Responsibility | Durable? |
|---|---|---:|
| TUI / CLI | user entry, events, session control | no |
| Agent Loop | reasoning/tool iteration and lifecycle | Session-backed |
| Workflow Contract | legal progress and completion evidence | yes, in Session metadata |
| Permission policy | scope-level tool authorization | configuration/runtime |
| Working-Set Pager | bound recent chat/tool rounds | no |
| Search index | exact/symbol candidate generation | yes |
| Attention Light | select task-relevant graph nodes | recomputed |
| Context Graph | durable cognitive memory | yes |
| Active Promotion | create abstractions without deleting detail | yes |
| Cognitive Git | version cognitive mutations | yes |
| Tool Registry | workspace/LSP/MCP/shell operations | no |
| Session Store | messages, steps, status, usage, workflow snapshot | yes |
| SQLite | canonical workspace persistence | yes |

## The core invariant

```text
Reality
   ↓
Evidence
   ↓
Persistent Context Graph
   ↓
Indexed retrieval
   ↓
Attention Light
   ↓
Finite Active Subgraph
   ↓
Bounded model working set
   ↓
LLM → tools → new observations
   ↓
Reality / Evidence updated
```

The LLM does not own durable truth. It performs temporary computation over selected evidence.

The historical Node.js v0.6 runtime included a Cognitive Kernel above its Agent Loop. That implementation is retained as read-only design history, not as a current production authority or a parity target. Go is the sole production Runtime. Current Go cognitive capabilities and limitations are defined by the Go source, Go tests, and the explicitly scoped [Cognitive control plane](../archive/cognitive-control-plane.md) record.

## Workflow and cognition are complementary

A common architectural mistake would be to merge Workflow state into the cognitive graph or make the cognitive graph decide task legality.

LumenCortex keeps them separate:

- a Workflow Fact such as `tests.passed=true` is deterministic progress state,
- a cognitive Evidence node may preserve the actual test output and provenance,
- a Workflow Action can prohibit edit tools,
- the cognitive graph can still remember an edit strategy,
- the graph cannot override the Workflow tool boundary,
- the Workflow does not decide which code evidence is relevant enough to attend to.

See [Workflow and Cognitive Graph dual control plane](architecture-diagrams.md#workflow-and-cognitive-graph-dual-control-plane).

## Persistence boundary

The canonical workspace state is:

```text
.lumencortex/
├── lumencortex.db
├── lumencortex.db-wal
├── lumencortex.db-shm
├── lsp.json          optional
└── mcp.json          optional
```

SQLite (`0001`–`0056`, built without SQLite `fts5`) stores:

- `cognition_nodes` / `cognition_edges` / `cognition_candidates` / `cognition_observations` / `cognition_applications` / `cognition_proposals` / `cognition_decisions`,
- Sessions (incl. `context_base_seq`, `harness`), messages (incl. display-only `reasoning_text`), and `agent_steps`,
- `request_envelopes`, `source_fences`, `session_context_marks`, `artifacts`, `derived_origins`, `task_states`, and `check_approvals`,
- Managed Bot Homes, Goals, Routines, Sentinel cards, and notification deliveries (`bot_*`, `goals*`, `routines*`, `sentinel_*`, `notification_*`),
- Verifiable delegation ledgers (`bot_work_orders`, `bot_delegation_envelopes`, `bot_dispatches`, `dispatch_tickets`, `bot_dispatch_merges`, `bot_roster_seats`, `worker_messages`).

## Current boundaries

Implemented architecture should not be confused with future target architecture.

Not yet represented as complete:

- mandatory real Git worktree isolation for every Agent run; Go supports explicit session worktrees and verified CAS delivery refs,
- whole-run rollback after arbitrary local-session shell mutations,
- vector/embedding retrieval and separate physical cold storage tiers,
- vision/browser automation,
- ADR-0029 Slices 5–6,
- autonomous Curator/Epoch governance (`causal_benefit_unmeasured`).

Use [Standalone readiness](../operations/standalone-readiness.md) for the current evidence gate.
