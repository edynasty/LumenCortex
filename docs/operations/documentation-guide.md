# Documentation Guide & Governance

简体中文：[documentation-guide.zh-CN.md](documentation-guide.zh-CN.md)

This document defines how LumenCortex documentation is structured, written, sanitized, and maintained across the `edynasty/LumenCortex` monorepo.

Its objective is to prevent four common engineering failures:

1. `README.md` turning into an unstructured architecture dump,
2. capability claims getting ahead of code and test evidence,
3. duplicate or conflicting descriptions across multiple files,
4. local paths, usernames, private endpoints, or secrets leaking into a public repository.

## 6-Layer Documentation Architecture

### Layer 1 — Entry (`README.md`, `desktop/README.md`, `AGENTS.md`)

Answers: What is LumenCortex? Why does it exist? How do I install/run it? What are the main capabilities and workspace guardrails? Where are the detailed docs?
Do not put deep data-model tables, proofs, or benchmark history in `README.md`.

### Layer 2 — System Architecture (`docs/architecture/`, `docs/diagrams/`, `docs/assets/architecture/`)

Canonical documents:
- `docs/architecture/system-overview(.zh-CN).md`
- `docs/architecture/architecture(.zh-CN).md`
- `docs/architecture/architecture-diagrams(.zh-CN).md`
- `docs/architecture/execution-flow(.zh-CN).md`
- `docs/architecture/implementation-principles(.zh-CN).md`

Desktop subsystem architecture lives symmetrically in `desktop/docs/` (indexed by [`desktop/docs/README.md`](../../desktop/docs/README.md)).

### Layer 3 — Normative Specifications & Reference (`docs/reference/`, `docs/harness/`, `docs/cognitive-core/`)

Exact behavior, schemas, protocols, and boundaries:
- `docs/reference/agent-runtime(.zh-CN).md`, `workflow-contract(.zh-CN).md`, `data-model(.zh-CN).md`
- `docs/reference/host-boundary(.zh-CN).md`, `runtime-event-contract(.zh-CN).md`, `runtime-hooks(.zh-CN).md`
- `docs/reference/security-and-trust(.zh-CN).md`, `execution-platform-security.md`
- `docs/reference/go-provider(.zh-CN).md`, `plugins-mcp-templates(.zh-CN).md`
- `docs/reference/agent-hub(.zh-CN).md`, `agent-debugger(.zh-CN).md`, `dap-debugger(.zh-CN).md`, `persistent-eval(.zh-CN).md`
- `docs/reference/context-evidence(.zh-CN).md`, `attention-light-algorithm(.zh-CN).md`
- `docs/harness/` and `docs/cognitive-core/` subsystem reference sets
- Root-pinned machine-consumed specs at `docs/`: `embed.go`, `lumencortex.schema.json`, `configuration-example.md`

### Layer 4 — Operations, Evidence & Governance (`docs/operations/`, `benchmarks/`)

Answers: **What has actually been proven, and what limits remain?**
- `docs/operations/go-runtime-evidence.md`
- `docs/operations/validation(.zh-CN).md`
- `docs/operations/standalone-readiness(.zh-CN).md`
- `docs/operations/documentation-guide(.zh-CN).md`

Never mix target architecture and validation evidence without labeling the distinction.

### Layer 5 — Decision & Reasoning Provenance (`docs/adr/`, `docs/design-reasoning/`)

- `docs/adr/` — Architecture Decision Records (`ADR-0001`+) for decisions that would otherwise be re-litigated.
- `docs/design-reasoning/` — Curated causal design reasoning records (`DR-0001`+) explaining why an architectural frontier was chosen.

### Layer 6 — Historical Archive & Audit Artifacts (`docs/archive/`, `docs/reports/`, `docs/reviews/`, `docs/chat-archives/`, `bench/evidence/`)

- `docs/archive/` — Retired design records (e.g., `go-runtime-migration`, `cognitive-control-plane`).
- `docs/reports/` — Dated implementation/milestone reports (read-only snapshots).
- `docs/reviews/` — Formal independent audit reports (one Markdown file per formal audit; routine reviews stay inline per [`AGENTS.md`](../../AGENTS.md)).
- `docs/chat-archives/` — Sanitized, tool-stripped monthly development conversation logs.
- `bench/evidence/` — Single source of truth for archived multi-file verification bundles (do not mirror duplicates into `docs/reviews/`).

## One Canonical Document Per Question (SSoT)

| Question | Canonical Location |
|---|---|
| What is the system? | [`docs/architecture/system-overview.md`](../architecture/system-overview.md) |
| How are subsystems structured? | [`docs/architecture/architecture.md`](../architecture/architecture.md) & [`architecture-diagrams.md`](../architecture/architecture-diagrams.md) |
| What happens during a run? | [`docs/architecture/execution-flow.md`](../architecture/execution-flow.md) & [`docs/reference/agent-runtime.md`](../reference/agent-runtime.md) |
| How do Providers, routing chains, and effort work? | [`docs/reference/go-provider.md`](../reference/go-provider.md) & [`ADR-0004`](../adr/0004-m23-model-runtime-decisions.md) |
| How does Attention Light retrieve, rank, and budget context? | [`docs/reference/attention-light-algorithm.md`](../reference/attention-light-algorithm.md) |
| How does Workflow work? | [`docs/reference/workflow-contract.md`](../reference/workflow-contract.md) |
| How are things persisted? | [`docs/reference/data-model.md`](../reference/data-model.md) |
| What are the security and host boundaries? | [`docs/reference/security-and-trust.md`](../reference/security-and-trust.md), [`execution-platform-security.md`](../reference/execution-platform-security.md), [`host-boundary.md`](../reference/host-boundary.md) |
| How does Desktop connect to Core? | [`desktop/docs/architecture.md`](../../desktop/docs/architecture.md) |
| What is actually proven, and what is still missing? | [`docs/operations/go-runtime-evidence.md`](go-runtime-evidence.md), [`validation.md`](validation.md), [`standalone-readiness.md`](standalone-readiness.md) |

Other documents should link to the canonical document rather than restating large sections.

## Public-Repository Sanitization Gate

`edynasty/LumenCortex` is a **public repository**. Before committing any document, report, review, or archive:

- Never commit personal home paths (`/Users/<name>/...`), local machine hostnames, personal emails, private proxy/gateway domains, LAN/Tailscale IPv4 addresses, API keys, OAuth/Git tokens, PEM private keys, or hidden model reasoning (`thinking` / `thoughtSignature` / `Echo`).
- Use neutral placeholders: `<WORKSPACE_ROOT>`, `<USER_HOME>`, `<LOCAL_HOST>`, `<REDACTED_USER>`, `<REDACTED_ENDPOINT>`, `<REDACTED_PRIVATE_IP>`.
- Synthetic test tokens in unit tests (e.g., `sk-test-...`) must remain clearly artificial and confined to test fixtures.

## Status Language

Use these terms precisely:

- **Implemented**: Code exists in `main`.
- **Validated**: Automated or runtime evidence exercises the same execution path.
- **Partial**: Meaningful capability or platform scope is missing.
- **Planned**: Design only.
- **Evidence gap**: Code exists, but required real-world or platform proof is missing.
- **Historical**: Retired or dated record; not normative for current `main`.

Avoid marketing adjectives such as “fully safe,” “production ready,” “100% replacement,” or universal latency guarantees.

## Architecture Diagrams

Use two layers:
- `docs/diagrams/*.mmd` — maintainable logical/topology source,
- `docs/assets/architecture/*.png` — curated 2× presentation visuals used by README and architecture docs.

Rules:
1. Each diagram answers one architectural question.
2. Update both `.mmd` and `.png` in the same change when topology changes.
3. Keep planned components visually distinct (dashed/gray) and never hide known gaps.
4. Render with Mermaid CLI 12.2.0+ (`--size 1568 -s 2 -b white`) and visually inspect every PNG before committing.

## Change-to-Document Matrix

| Code Change | Documents That Normally Change |
|---|---|
| Agent Loop lifecycle | `docs/architecture/execution-flow.md`, `docs/reference/agent-runtime.md`, `docs/operations/validation.md` |
| Workflow schema/semantics | `docs/reference/workflow-contract.md`, `docs/architecture/execution-flow.md`, `docs/reference/data-model.md`, tests |
| Tool permission / host boundary / sandbox | `docs/reference/security-and-trust.md`, `docs/reference/host-boundary.md`, `docs/reference/execution-platform-security.md` |
| Cognitive Graph / Attention Light / Experience | `docs/cognitive-core/`, `docs/reference/attention-light-algorithm.md`, diagrams, `docs/operations/validation.md` |
| SQLite schema/migrations | `docs/reference/data-model.md`, diagrams, migration tests |
| Provider / reasoning / prompt cache | `docs/reference/go-provider.md`, `docs/configuration-example.md`, `docs/lumencortex.schema.json`, tests |
| Context budget / watermark / quota / scoring / billing formula | Governing ADR + canonical Layer 3 reference (`.md` & `.zh-CN.md`), unit/symbol table, tests |
| Desktop architecture / Wails bridge / UI contract | `desktop/docs/architecture.md`, `desktop/docs/frontend-architecture.md`, `desktop/README.md` |
| New architecture decision | Add ADR in `docs/adr/` (update `docs/adr/README*.md`) |

## Documentation Definition of Done

A change affecting documented behavior is not finished until:

- [ ] Canonical Layer 2/3 behavior document is updated (EN & ZH where paired),
- [ ] Critical formulas (budgets, watermarks, quotas, scoring, calibration, billing) record closed-form equations, symbol/unit definitions, boundary cases, and Go function mappings in both the ADR and canonical Layer 3 docs,
- [ ] Architecture `.mmd` and `.png` diagrams are updated if topology changed,
- [ ] Evidence (`docs/operations/validation.md`, `go-runtime-evidence.md`) and limits (`standalone-readiness.md`) match reality,
- [ ] Zero broken internal Markdown links and zero PII/local-path/secret leaks.
