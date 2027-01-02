# 历史文档归档

English: [README.md](README.md)

> **状态：历史归档 / 非规范性文档。** 本目录及下方索引的归档目录用于保存已完成的迁移记录、已取代的设计、历史阶段报告与审计/对话语料，**不得**直接作为当前 `main` 生产行为的规范依据。当前行为请查阅 [`docs/architecture/`](../architecture/system-overview.zh-CN.md)、[`docs/reference/`](../README.zh-CN.md#第-3-层规范规格与子系统参考) 及 [`docs/operations/go-runtime-evidence.md`](../operations/go-runtime-evidence.md)。

## 已退役设计记录（本目录）

| 文档 | English | 退役范围 | 当前权威入口 |
|---|---|---|---|
| [Go Runtime 迁移历史](go-runtime-migration.zh-CN.md) | [English](go-runtime-migration.md) | 历史 Node.js → Go 迁移过渡记录（旧 Node Core 已永久移除） | [系统概览](../architecture/system-overview.zh-CN.md)、[Go 运行时证据索引](../operations/go-runtime-evidence.md) |
| [认知控制平面](cognitive-control-plane.zh-CN.md) | [English](cognitive-control-plane.md) | 历史 Jev/Laya 决策层与 Category 路由设计（已于 M2.3 移除） | [ADR-0004](../adr/0004-m23-model-runtime-decisions.md)、[Go Provider 配置](../reference/go-provider.zh-CN.md)、[Cognitive Core](../cognitive-core/README.zh-CN.md) |

## 仓库归档目录总览

| 目录 | 用途 | 保留与脱敏原则 |
|---|---|---|
| [`docs/reports/`](../reports/README.zh-CN.md) | 带日期的实施、迁移与验收报告 | 历史只读快照；已脱敏本机路径与私网域名 |
| [`docs/reviews/`](../reviews/README.md) | 正式独立审查与审计报告 | 每次正式审计保留单份 Markdown；日常迭代审查不入库 |
| [`docs/chat-archives/`](../chat-archives/README.zh-CN.md) | 按月脱敏的 OMP/Antigravity/Paseo 开发对话归档 | 已剔除工具输出与隐藏思考，零 PII/密钥泄漏 |
| [`bench/evidence/`](../../bench/evidence/README.md) | 归档验证与集成证据包（含 `SHA256SUMS`） | 证据包唯一权威目录（已清理 `docs/reviews/` 中的冗余镜像） |
| [`desktop/docs/desktop-2.0/`](../../desktop/docs/desktop-2.0/README.md) | Desktop 2.0 历史设计与探针验收记录 | 保留追溯记录；`host-integration/*.json` 仍作为契约测试夹具生效 |
