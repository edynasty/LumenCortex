# Historical Documentation Archive

简体中文：[README.zh-CN.md](README.zh-CN.md)

> **Status: Historical / Non-Normative.** Documents in this directory and the archive directories indexed below preserve completed transitions, superseded designs, dated milestone reports, and historical audit/conversation artifacts. Do not cite them as current `main` runtime authority; use [`docs/architecture/`](../architecture/system-overview.md), [`docs/reference/`](../README.md#layer-3--normative-specifications--subsystem-reference), and [`docs/operations/go-runtime-evidence.md`](../operations/go-runtime-evidence.md) for current Go Core behavior.

## Retired Design Records (In This Directory)

| Document | Chinese | Retired Scope | Current Authority |
|---|---|---|---|
| [Go runtime migration history](go-runtime-migration.md) | [中文](go-runtime-migration.zh-CN.md) | Historical Node.js → Go cutover (legacy Node Core permanently removed) | [System overview](../architecture/system-overview.md), [Go runtime evidence](../operations/go-runtime-evidence.md) |
| [Cognitive control plane](cognitive-control-plane.md) | [中文](cognitive-control-plane.zh-CN.md) | Historical Jev/Laya Decision Layer & Category routing design (removed in M2.3) | [ADR-0004](../adr/0004-m23-model-runtime-decisions.md), [Go provider configuration](../reference/go-provider.md), [Cognitive Core](../cognitive-core/README.md) |

## Repository Archive Directories

| Directory | Purpose | Retention & Privacy Rule |
|---|---|---|
| [`docs/reports/`](../reports/README.md) | Dated implementation, migration, and acceptance reports | Read-only historical snapshots; sanitized of local paths and private endpoints |
| [`docs/reviews/`](../reviews/README.md) | Formal independent audit and review reports | One Markdown report per formal audit; routine incremental reviews stay inline |
| [`docs/chat-archives/`](../chat-archives/README.md) | Sanitized monthly OMP/Antigravity/Paseo development logs | Tool outputs and hidden reasoning stripped; zero PII/secrets |
| [`bench/evidence/`](../../bench/evidence/README.md) | Archived review/integration verification bundles (`SHA256SUMS`) | Single source of truth for evidence bundles (duplicate `docs/reviews/` mirrors removed) |
| [`desktop/docs/desktop-2.0/`](../../desktop/docs/desktop-2.0/README.md) | Historical Desktop 2.0 design records and probe verification runs | Preserved for traceability; `host-integration/*.json` fixtures remain active contract tests |
