# Formal Audit & Review Reports

This directory holds standalone Markdown reports produced for formal independent reviews and audits.

## Policy (Per [`AGENTS.md`](../../AGENTS.md))

- **Routine iteration**: Incremental review passes are reported inline in the conversation; do not commit `SHA256SUMS`-sealed multi-round audit directories here.
- **Formal audits**: Write one concise Markdown report per formal review (zero secrets, zero local personal paths, zero hidden reasoning).
- **Evidence single source of truth**: Archived multi-file verification bundles belong in [`bench/evidence/`](../../bench/evidence/README.md), not mirrored inside `docs/reviews/`.

## Tracked Formal Reports

| Report | Scope | Date |
|---|---|---|
| [`desktop/2027-01-02-0930-astra-independent-review.md`](desktop/2027-01-02-0930-astra-independent-review.md) | Desktop D08 Muse same-ID inspection independent incremental review | 2027-01-02 |
| [`desktop/desktop-astra-20270102-0930.md`](desktop/desktop-astra-20270102-0930.md) | Desktop D08 Muse same-ID inspection author audit & repair record | 2027-01-02 |
| [`core/2026-12-31-host120-muse-p0-carbon-review.md`](core/2026-12-31-host120-muse-p0-carbon-review.md) | Host API 1.20 & Muse P0 Carbon review | 2026-12-31 |
| [`core/2026-12-30-slice14-acp-carbon-review.md`](core/2026-12-30-slice14-acp-carbon-review.md) | Slice 14 ACP Carbon review | 2026-12-30 |
| [`benchmarks/core-2.0-tb2-w13-20261222.md`](benchmarks/core-2.0-tb2-w13-20261222.md) | Core 2.0 Terminal-Bench 2.0 W13 benchmark review | 2026-12-22 |
| [`core/astra-phase1-closeout.md`](core/astra-phase1-closeout.md) | Core Astra Phase 1 review closeout | 2026-12 |
| [`core/astra-phase0-closeout.md`](core/astra-phase0-closeout.md) | Core Astra Phase 0 review closeout | 2026-12 |
