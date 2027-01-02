# Documentation Index

简体中文：[README.zh-CN.md](README.zh-CN.md)

LumenCortex is a Go-based cognitive coding-agent system (`edynasty/LumenCortex` monorepo: Core Go module at root + Wails Desktop submodule in `desktop/`). **Go is the sole production runtime.** Current baseline: `0.4.1-preview`, `Host API 1.25` (daemon wire `1.0`), SQLite schema `0001`–`0056`.

## Documentation Architecture (6 Layers)

| Layer | Directory | Authority | Purpose |
|---|---|---|---|
| **Layer 1 — Entry** | [`README.md`](../README.md), [`desktop/README.md`](../desktop/README.md), [`AGENTS.md`](../AGENTS.md) | Entrypoint | Project overview, quickstart, and repository guardrails |
| **Layer 2 — Architecture** | `docs/architecture/`, `docs/diagrams/`, `docs/assets/architecture/` | System design | System topology, diagrams, execution flow, and engineering principles |
| **Layer 3 — Reference** | `docs/reference/`, `docs/harness/`, `docs/cognitive-core/`, `docs/lumencortex.schema.json` | **Normative** | Exact contracts, schemas, runtime boundaries, and subsystem specs |
| **Layer 4 — Operations** | `docs/operations/`, [`benchmarks/`](../benchmarks/README.md) | Evidence & governance | Evidence map, validation status, readiness limits, and doc standards |
| **Layer 5 — Decisions** | `docs/adr/`, `docs/design-reasoning/` | Decision provenance | Architecture Decision Records (`ADR-0001`–`0030`) and causal reasoning (`DR-0001`) |
| **Layer 6 — Archive** | `docs/archive/`, `docs/reports/`, `docs/reviews/`, `docs/chat-archives/`, [`bench/evidence/`](../bench/evidence/README.md) | Historical (non-normative) | Retired designs, dated reports, formal audits, sanitized chat corpus, and evidence bundles |

> **Pinned files at `docs/` root**: [`embed.go`](embed.go), [`lumencortex.schema.json`](lumencortex.schema.json), and [`configuration-example.md`](configuration-example.md) remain at `docs/` root because Go `go:embed`, schema URLs, CI (`impact.yml`), and config tests reference their exact paths.

---

## Layer 2 — System Architecture

Start with the [Go runtime evidence map](operations/go-runtime-evidence.md) to trace current Go code and tests directly.

- [System overview](architecture/system-overview.md) · [中文](architecture/system-overview.zh-CN.md)
- [Architecture diagrams](architecture/architecture-diagrams.md) · [中文](architecture/architecture-diagrams.zh-CN.md) — `2027-01-02` Go monorepo baseline (`Host API 1.25`, SQLite `0001`–`0056`), with rendered 2× PNGs in [`assets/architecture/`](assets/architecture/README.md) and Mermaid sources in `diagrams/`
- [Architecture](architecture/architecture.md) · [中文](architecture/architecture.zh-CN.md) — Chinese is current Go overview; English retains v0.6 design history
- [Agent execution flow](architecture/execution-flow.md) · [中文](architecture/execution-flow.zh-CN.md)
- [Implementation principles](architecture/implementation-principles.md) · [中文](architecture/implementation-principles.zh-CN.md)
- **Desktop architecture & standards**: [Desktop Documentation Index](../desktop/docs/README.md) · [Desktop Architecture](../desktop/docs/architecture.md)

## Layer 3 — Normative Specifications & Subsystem Reference

### Core Runtime & Agent Harness
- [Harness overview](harness/README.md) · [中文](harness/README.zh-CN.md) · [Capabilities](harness/capabilities.md) · [Roadmap](harness/roadmap.md)
- [Agent runtime](reference/agent-runtime.md) · [中文](reference/agent-runtime.zh-CN.md)
- [Workflow Contract](reference/workflow-contract.md) · [中文](reference/workflow-contract.zh-CN.md)
- [Data model](reference/data-model.md) · [中文](reference/data-model.zh-CN.md)
- [Agent Hub](reference/agent-hub.md) · [中文](reference/agent-hub.zh-CN.md)
- [Agent debugger](reference/agent-debugger.md) · [中文](reference/agent-debugger.zh-CN.md)
- [DAP program debugger](reference/dap-debugger.md) · [中文](reference/dap-debugger.zh-CN.md)
- [Persistent Eval](reference/persistent-eval.md) · [中文](reference/persistent-eval.zh-CN.md)

### Host Contracts, Security & Extensibility
- [Host boundary](reference/host-boundary.md) · [中文](reference/host-boundary.zh-CN.md)
- [Runtime event contract](reference/runtime-event-contract.md) · [中文](reference/runtime-event-contract.zh-CN.md)
- [Runtime hooks](reference/runtime-hooks.md) · [中文](reference/runtime-hooks.zh-CN.md)
- [Security and trust](reference/security-and-trust.md) · [中文](reference/security-and-trust.zh-CN.md)
- [Execution platform security (Linux Broker / Bubblewrap)](reference/execution-platform-security.md)
- [Go provider configuration](reference/go-provider.md) · [中文](reference/go-provider.zh-CN.md)
- [Plugin and MCP templates](reference/plugins-mcp-templates.md) · [中文](reference/plugins-mcp-templates.zh-CN.md)
- [Validated YAML configuration example](configuration-example.md) · [JSON Schema](lumencortex.schema.json)

### Cognitive Core & Context Space
- [Cognitive Core overview](cognitive-core/README.md) · [中文](cognitive-core/README.zh-CN.md)
- [Cognitive Go API](cognitive-core/COGNITIVE_CORE_API.md) · [中文](cognitive-core/COGNITIVE_CORE_API.zh-CN.md)
- [Cognitive data model](cognitive-core/COGNITIVE_CORE_DATA_MODEL.md) · [中文](cognitive-core/COGNITIVE_CORE_DATA_MODEL.zh-CN.md)
- [Unified cognitive architecture](cognitive-core/architecture.md) · [中文](cognitive-core/architecture.zh-CN.md)
- [Cognitive capability matrix](cognitive-core/capabilities.md) · [中文](cognitive-core/capabilities.zh-CN.md)
- [Memory lifecycle](cognitive-core/memory-lifecycle.md) · [中文](cognitive-core/memory-lifecycle.zh-CN.md)
- [Cognitive roadmap](cognitive-core/roadmap.md) · [中文](cognitive-core/roadmap.zh-CN.md)
- [Context and Evidence](reference/context-evidence.md) · [中文](reference/context-evidence.zh-CN.md)
- [Attention Light algorithm](reference/attention-light-algorithm.md) · [中文](reference/attention-light-algorithm.zh-CN.md)

## Layer 4 — Verification, Readiness & Governance

- [Go runtime evidence map](operations/go-runtime-evidence.md) — direct mapping from behavior claims to Go packages and tests
- [Validation status](operations/validation.md) · [中文](operations/validation.zh-CN.md)
- [Standalone readiness & known gaps](operations/standalone-readiness.md) · [中文](operations/standalone-readiness.zh-CN.md)
- [Documentation guide & governance](operations/documentation-guide.md) · [中文](operations/documentation-guide.zh-CN.md)
- [Benchmarks & TB2 harness](../benchmarks/README.md)

## Layer 5 — Architecture Decisions & Design Reasoning

- [Architecture Decision Records (`ADR-0001`–`0030`)](adr/README.md) · [中文](adr/README.zh-CN.md)
- [Open Product Design Reasoning Corpus (`DR-0001`)](design-reasoning/README.md) · [中文](design-reasoning/README.zh-CN.md)

## Layer 6 — Historical Archive & Audit Artifacts

- [Historical Documentation Archive Hub](archive/README.md) · [中文](archive/README.zh-CN.md) (retired Node migration & control-plane docs)
- [Implementation & Milestone Reports](reports/README.md) · [中文](reports/README.zh-CN.md)
- [Formal Independent Reviews](reviews/README.md)
- [Sanitized Project Chat Archives (JSONL)](chat-archives/README.md) · [中文](chat-archives/README.zh-CN.md)
- [Archived Verification Evidence Bundles](../bench/evidence/README.md)

---

## Explicit Engineering Limits

Do not infer release readiness from architecture diagrams or historical snapshots. Current limits remain:

1. **Local-session rollback** — arbitrary shell mutations outside a Git worktree have no whole-run rollback; isolated session worktrees can be safely discarded or applied via verified delivery gates.
2. **Optional isolation** — Worktree execution is opt-in, not forced on every local run.
3. **Browser & computer-use** — integrated via external MCP/plugins, not built-in Core runtime claims (tool-capable vision models accept pasted/tool images with trusted `@vision` fallback).
4. **CLI TUI depth** — the Go CLI is a preview surface; rich interactive workflows live in Desktop (`desktop/`).
5. **Model calibration & autonomous learning** — Cognitive Core v1.0 (`0014`–`0017`+) and ADR-0030 Slices A–E (`0051`–`0056`) are merged in `main`, while long-horizon autonomous learning gains remain `causal_benefit_unmeasured`. The Jev/Laya Decision Layer and Category routing were removed in M2.3 ([ADR-0004](adr/0004-m23-model-runtime-decisions.md)).
6. **Graph governance** — analysis, deterministic planning, and validation are read-only; model Curator stays disabled; [host-selected lifecycle changes](../runtime/cognitive_lifecycle.go) require explicit ownership and revision checks.
7. **Physical storage tiers & GC** — hot/warm/cold metadata exists without separate physical stores or destructive cognitive GC.
8. **Platform-specific release gates** — real Linux DAP, host/VM cgroup/UID Broker, and native interactive Wails acceptance require platform-specific receipts.
9. **Version independence** — [Host API 1.25 and daemon wire 1.0](../hostapi/version.go) evolve independently; always verify negotiated capabilities.
