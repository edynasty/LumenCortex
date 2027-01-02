# Architecture visual assets

This directory contains the reader-facing architecture diagrams used by the README and technical documentation.

## Files

- `system-architecture.png` — 2027-01 Go monorepo: Entry Surface (CLI/Desktop `DT-08`/ACP/External Harnesses), Control & Autonomy (`Host API 1.25`, ADR-0029/0030), Context & Cognition (`ContextEpoch`, `AnchorFold`, `cognition_*`), Execution & Editing, Runtime Integrations, and SQLite WAL `0001`–`0056`.
- `agent-execution-flow.png` — Go runtime loop: Session/`ContextEpoch`/gate load, candidate projection (`send.go`), envelope admission (`envelope.go`), provider streaming with display-thought isolation, tool execution, and Evaluator Guard/Acceptance completion gating.
- `workflow-cognitive-dual-plane.png` — Workflow & verifiable merge gates (authority, leases, blind review, Evaluator checks) versus Cognitive & context plane (scoped evidence, `cognition_*`, budgeted projection).
- `persistence-data-flow.png` — SQLite WAL schema `0001`–`0056` table groups, display-thought isolation, managed Git worktrees and CAS delivery refs, and planned vector/cold-storage extensions.

## Maintenance model

The corresponding `docs/diagrams/*.mmd` files are the maintainable logical/topology sources. PNGs are rendered from those sources with Mermaid CLI 12.2.0 and Chromium, then reviewed for labels, boundaries, implemented/planned distinction, and readability.

When architecture semantics change:

1. update the relevant `.mmd`,
2. render the corresponding PNG from the Mermaid source,
3. decode and visually inspect the PNG (not just its file signature),
4. review labels and arrows against current code,
5. update canonical documentation and validation/readiness claims where applicable,
6. commit source and presentation asset together.

Do not infer implementation status from visual polish. `docs/operations/standalone-readiness.md` and `docs/operations/validation.md` remain authoritative for capability claims.
