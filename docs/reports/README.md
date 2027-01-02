# Implementation and Review Reports

- [Documentation Index](../README.md) · [Historical Archive Hub](../archive/README.md) · [中文报告目录](README.zh-CN.md)

> **Status: Historical Archive (Layer 6).** Reports are dated records of a specific implementation, review, or acceptance milestone. Chinese files are concise summaries; English reports remain authoritative for detailed findings and commit references. Both **Cognitive Core v1.0** and **Host Platform (`lcx` daemon, `Host API 1.25`)** described in the historical proposals below have since been implemented and merged into `main`; consult [`docs/operations/go-runtime-evidence.md`](../operations/go-runtime-evidence.md) for current `main` behavior.

## Host Platform Architecture Proposal (2026-12-01, Historical Design Package)

- [Unified Host Contract / Local Daemon / Plugin evolution decision package](host-platform-20261201/README.md).
- [Decision register](host-platform-20261201/DESIGN_DECISION_REGISTER.md) · [Recomputed frontier](host-platform-20261201/DESIGN_FRONTIER.json).
- Historical Chinese-language design package and pinned source research (subsequently implemented on `main` as `lcx` daemon + `hostapi v1.0–1.25`; preserved verbatim as a historical archive).

## Cognitive Core v1.0 Integration (2026-11-16, Merged into `main`)

- [Final report](FINAL_COGNITIVE_CORE_V1_REPORT.md) · [完整中文报告](FINAL_COGNITIVE_CORE_V1_REPORT.zh-CN.md). This pair has the same scope, verdict, test counts and limits; neither language weakens the contract.
- [Build / Vet / Test / Race and platform evidence](COGNITIVE_CORE_V1_VERIFICATION.md).
- [Migration verification](COGNITIVE_CORE_V1_MIGRATION.md).
- [Git integration and authorization-gated cleanup](COGNITIVE_CORE_V1_GIT.md).

