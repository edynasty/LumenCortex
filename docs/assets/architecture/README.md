# Architecture Visual Assets (Bilingual 2× Retina Blueprints)

This directory contains all **16 reader-facing architecture blueprints** (8 English `*.png` + 8 Simplified Chinese `*.zh-CN.png`) used across `README*.md`, canonical `docs/`, and the bilingual GitHub Pages documentation portal.

## Blueprint Catalog

| # | English Asset | Simplified Chinese Asset | Scope |
|---|---|---|---|
| `01` | `system-architecture.png` | `system-architecture.zh-CN.png` | Unified Go monorepo topology, `DT-08` Desktop UDS, Host API `1.25`, SQLite `0001`–`0056` |
| `02` | `agent-execution-flow.png` | `agent-execution-flow.zh-CN.png` | End-to-end turn loop, pre-LLM human gates, `envelope.go`, thought isolation, verification gates |
| `03` | `workflow-cognitive-dual-plane.png` | `workflow-cognitive-dual-plane.zh-CN.png` | Orthogonality firewall between Workflow legality plane and Cognitive bounded-attention plane |
| `04` | `persistence-data-flow.png` | `persistence-data-flow.zh-CN.png` | Six SQLite WAL table families (`0001`–`0056`), fail-closed recovery, Git worktrees & CAS refs |
| `05` | `context-projection-budget.png` | `context-projection-budget.zh-CN.png` | 5-segment per-candidate prompt window, `ContextEpoch`, `AnchorFold` / `MoveLight`, exclusion airgap |
| `06` | `verifiable-delegation-flow.png` | `verifiable-delegation-flow.zh-CN.png` | ADR-0029 Bots/Goals & ADR-0030 exclusive roster seats, blind review, and CAS merge gates |
| `07` | `security-trust-isolation.png` | `security-trust-isolation.zh-CN.png` | `DT-08` UDS boundary, workspace trust, Seatbelt/bwrap sandbox, `source_fences`, external ACP limits |
| `08` | `cognitive-experience-lifecycle.png` | `cognitive-experience-lifecycle.zh-CN.png` | 4D Context Graph, Attention Light recall, Verified Experience, Host Governor & disabled items |

## Deterministic Regeneration

All 16 assets are rendered deterministically at `2×` Retina resolution (`2880px` wide) with inline verified source-line anchors (`path/to/file.go:start-end`) by:

```bash
python3 docs/scripts/render-diagrams.py
```

The companion `docs/diagrams/*.mmd` files remain maintained as lightweight text topologies embedded interactively on the docs portal. Do not infer implementation status from visuals alone; `docs/operations/standalone-readiness.md` and `docs/operations/validation.md` remain authoritative for capability claims.
