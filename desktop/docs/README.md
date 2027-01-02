# LumenCortex Desktop Documentation Index

Desktop (`desktop/`) is the Wails v2 + Go + React/TypeScript submodule inside the `edynasty/LumenCortex` monorepo. For Core runtime architecture, contracts, and ADRs, see the root [Documentation Index](../../docs/README.md).

## 1. Engineering Contracts & Standards (Normative)

| Document | Scope |
|---|---|
| [Desktop README](../README.md) · [Desktop AGENTS](../AGENTS.md) | Submodule overview, DT-08 (`0 coreCalls` via external `lcx` UDS daemon), and mandatory agent guardrails |
| [Desktop Architecture](architecture.md) | Managed daemon boundary, provider credential handling, native macOS window integration, Inspector & terminal |
| [Frontend Architecture](frontend-architecture.md) | React/TypeScript module boundaries, state ownership, bounded buffers, Wails bridge patterns |
| [Frontend Development Standard](frontend-development-standard.md) | UI/UX, responsive layout, icons, provider UX, i18n, and frontend acceptance rules |
| [AI Development Standard](ai-development-standard.md) | Implementation discipline, security boundaries, bounded-memory rules, and definition of done |
| [Design System](design-system.md) | Semantic tokens, typography, spacing, themes, and component primitives |
| [Release Process](release-process.md) | Core-first pinning, `desktop/vX.Y.Z` tagging, macOS universal signing, and verification gates |
| [`lumencortex.schema.json`](lumencortex.schema.json) | Byte-identical mirror of Core's canonical configuration schema (verified by `desktop/internal/backend/config_test.go`) |

## 2. Product & UX Specifications (Reference)

- [Product Requirements](product-requirements.md)
- [Information Architecture](information-architecture.md)
- [Interaction Spec](interaction-spec.md)
- [Screen Specs](screen-specs.md)
- [Motion Design](motion-design.md)
- [UI Product Blueprint](ui-product-blueprint.md)
- [UI Design Audit](ui-design-audit.md)
- Visual design assets: `design/app-icon/`, `design/loading/`

## 3. Historical Archives & Active Contract Fixtures

| Path | Status | Notes |
|---|---|---|
| [`desktop-2.0/README.md`](desktop-2.0/README.md) | Historical (with active fixtures) | Desktop 2.0 design records, audit ledgers, and packaged probe runs. **Active contract fixtures** in `desktop-2.0/host-integration/*.json` (`direct-allowlist.json`, `wails-binding-baseline.json`, `frontend-call-map.json`) are loaded directly by Go contract tests and must not be moved without updating test paths. |
| `reports/` | Historical | Dated 2026-10 Desktop slice implementation and UX completion reports. |
