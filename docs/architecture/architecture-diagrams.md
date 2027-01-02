# Architecture diagrams

This visual index reflects the **2027-01-02 Go monorepo baseline** (`Host API 1.25`, daemon wire `1.0`, SQLite schema `0001`–`0056`, ADR-0023/0024/0027/0028/0029/0030). See the [Go runtime evidence map](../operations/go-runtime-evidence.md) for direct code and test anchors.

Curated static visuals are stored under `docs/assets/architecture/` and are the primary presentation layer. Reusable Mermaid topology sources remain under `docs/diagrams/` for maintainable architecture logic.

## Legend

- navy: entry/user surface,
- indigo: Workflow and policy control,
- cyan: cognitive retrieval/attention,
- green: execution,
- orange: host/external integration,
- purple: durable persistence,
- dashed gray: planned/incomplete.

## System architecture

Question answered:

> What are the major runtime layers, and how do they interact?

<p align="center">
  <img src="../assets/architecture/system-architecture.png" alt="LumenCortex system architecture" width="100%">
</p>

_Maintainable topology source: [`diagrams/system-architecture.mmd`](../diagrams/system-architecture.mmd)._

Source: `docs/diagrams/system-architecture.mmd`.

## Cognitive control plane

Question answered:

> How do Decision Layer judgments, framework routing, Category model chains, dynamic Think effort, Agent execution, and Graph Governor fit together?

The maintainable English diagram source is:

- [`diagrams/cognitive-control-plane.en.mmd`](../diagrams/cognitive-control-plane.en.mmd)

It reflects the implemented Node.js baseline:

```text
Decision Layer
    -> Cognitive Kernel / Framework Router
        -> Category Model Chains
        -> Think / Agent Execution
            -> Context Graph / Cognitive Git

Graph Governor
    <-> durable cognitive state
```

Historical design: Jev/Laya were advisory Decision Layer providers and Category chains contained generative execution/reasoning models only. Both were removed from Go in M2.3 (`09d83f8b`, [ADR-0004](../adr/0004-m23-model-runtime-decisions.md)).

## Agent execution logic

Current Go execution flow: `Goal / Resume / Bot Turn / Dispatch Ticket` loads `Session`, `ContextEpoch` (`sessions.context_base_seq`), source fences, and Workflow state; checks approval/human gates; projects a candidate context window (`internal/agent/send.go`); admits a request envelope with refs, image proofs, and staged tail (`internal/agent/envelope.go`, `internal/session/requests.go`); streams from the provider (isolating display thoughts in `session_messages.reasoning_text`); and gates completion via Workflow + Evaluator (`Guard` + `Acceptance`) checks before committing an anchored answer or verified delivery ref.

> What exactly happens from a user goal until completion, pause, or resume?

<p align="center">
  <img src="../assets/architecture/agent-execution-flow.png" alt="LumenCortex agent execution flow" width="100%">
</p>

_Maintainable topology source: [`diagrams/agent-execution-flow.mmd`](../diagrams/agent-execution-flow.mmd)._

Source: `docs/diagrams/agent-execution-flow.mmd`.

[Execution flow](execution-flow.md) explains the historical model; Go uses a budgeted window built in [send.go](../../internal/agent/send.go).

## Workflow and Cognitive Graph dual control plane

Question answered:

> Why are Workflow Contract and Context Graph separate instead of being one graph?

<p align="center">
  <img src="../assets/architecture/workflow-cognitive-dual-plane.png" alt="Workflow and Cognitive Graph dual control plane" width="100%">
</p>

_Maintainable topology source: [`diagrams/workflow-cognitive-dual-plane.mmd`](../diagrams/workflow-cognitive-dual-plane.mmd)._

Source: `docs/diagrams/workflow-cognitive-dual-plane.mmd`.

The invariant is:

```text
Workflow: what is legal / proven
Cognition: what is remembered / attended
Execution: what actually happens
```

## Persistence and data flow

Question answered:

> What survives process restart and where is it stored?

<p align="center">
  <img src="../assets/architecture/persistence-data-flow.png" alt="LumenCortex persistence and data flow" width="100%">
</p>

_Maintainable topology source: [`diagrams/persistence-data-flow.mmd`](../diagrams/persistence-data-flow.mmd)._

Source: `docs/diagrams/persistence-data-flow.mmd`.

Covers SQLite WAL schema `0001`–`0056` (`sessions`, `session_messages`, `request_envelopes`, `source_fences`, `session_context_marks`, `artifacts`, `derived_origins`, `bot_*`/`goals`/`routines`/`sentinel_cards`/`notification_*`, `bot_work_orders`/`bot_dispatches`/`dispatch_tickets`/`bot_dispatch_merges`/`bot_roster_seats`, and `cognition_*`), plus managed Git worktrees and CAS delivery refs.

## Long-task invariant

The bounded-input goal remains; the Attention Light and Active Subgraph sequence below is a historical illustration, not the Go implementation.

```text
Durable Session + Context Graph may grow
                 │
                 ▼
      retrieval narrows candidates
                 │
                 ▼
       Attention Light moves
                 │
                 ▼
        finite Active Subgraph
                 │
                 ▼
       bounded recent tool rounds
                 │
                 ▼
             finite LLM input
```

LumenCortex does not require the entire durable history to be sent to the model every turn.

## Implementation vs target

The diagrams show planned components as dashed gray.

Implemented on `main` (`2027-01-02`):
- Managed Git worktrees, isolated candidate verification commits, and CAS delivery refs (ADR-0005, ADR-0030).
- Desktop Wails Host communicating exclusively over the `lcx` UDS daemon (`DT-08`, `0 coreCalls`).
- `ContextEpoch` (`context_base_seq`), `AnchorFold`, and display-thought isolation (`session_messages.reasoning_text`).

Still planned / not claimed:
- vector/embedding retrieval (Go builds without SQLite `fts5`),
- separate physical cold storage tiers,
- whole-run rollback for arbitrary local-session shell mutations,
- vision/browser automation.

Check [Go runtime evidence](../operations/go-runtime-evidence.md) and the target revision's tests before using any diagram or readiness row as an implementation claim.
