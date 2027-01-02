# 全景架构蓝图与源码行号索引

[English](architecture-diagrams.md) | **简体中文**

本页完整收录 LumenCortex **2027-01-02 Go 单仓库基线**（`Core 0.4.1-preview`、`Host API 1.25`、Daemon 线协议 `1.0`、SQLite WAL `0001`–`0056`、ADR-0023 至 ADR-0030）的 **8 张中英双语高清架构蓝图**。全部蓝图由 [`docs/scripts/render-diagrams.py`](../scripts/render-diagrams.py) 确定性渲染为 2× Retina PNG（英文 `*.png` / 中文 `*.zh-CN.png`），并借鉴 RepoWiki 理念附带可点击直达 GitHub 对应源码行的行号引用（`file:start-end`）。

> [!TIP]
> 点击下方任意蓝图可在全屏灯箱中查看 2880px 高清原图；点击表格或正文中的 `file.go:L1–L2` 代码徽章可直接跳转至 GitHub 对应源码行区间。

## 图例说明

- **深蓝 / 靛蓝 / 青色 / 翠绿 / 紫色实线卡片**：已在 `main` 实现并由对应 Go / SQL 源码支撑。
- **玫红卡片 / 隔离横条**：硬安全气闸、展示思考单向隔离（`reasoning_text`）与失败关闭拒绝路径。
- **灰色虚线卡片**：计划中或显式保持禁用的能力（绝不将设计设想伪装为已上线能力）。

---

## 01 · 统一单仓系统总体架构

> Desktop、lcx 守护进程、Workflow/Bot 控制面、执行与认知双引擎及 SQLite 0001–0056 如何分层协作？

<p align="center">
  <img src="../assets/architecture/system-architecture.zh-CN.png" alt="LumenCortex 统一单仓系统总体架构图（中文）" width="100%">
</p>

| 模块层次 | 核验源码行号锚点 | 权威规范 |
|---|---|---|
| 独立 CLI 与 stdio ACP v1 入口 | `cmd/lcx/main.go:25-78` | [系统总体介绍](system-overview.zh-CN.md) |
| Desktop Wails UDS 客户端（`DT-08`，`0 coreCalls`） | `desktop/internal/backend/daemon.go:92-164` | [Host 边界契约](../reference/host-boundary.zh-CN.md) |
| Host API `1.25` 与线协议 `1.0` 契约 | `hostapi/version.go:1-24` | [ADR-0026](../adr/0026-host-platform-and-stable-host-contract.zh-CN.md) |
| Core `runtime.Engine` 与运行锁 | `runtime/engine.go:125-234`、`runtime/engine.go:671-706` | [Go 运行时证据索引 (EN)](../operations/go-runtime-evidence.md) |

_可维护 Mermaid 拓扑源文件：[`diagrams/system-architecture.mmd`](../diagrams/system-architecture.mmd)。_

---

## 02 · Agent 端到端单轮执行与确定性验证门禁闭环

> 从任务准入、候选上下文投影、单事务信封、流式思考隔离到沙箱验收与终态结算，单轮执行有哪些硬不变量？

<p align="center">
  <img src="../assets/architecture/agent-execution-flow.zh-CN.png" alt="LumenCortex Agent 端到端单轮执行与验证门禁闭环图（中文）" width="100%">
</p>

| 执行阶段 | 核验源码行号锚点 | 权威规范 |
|---|---|---|
| 回合主循环与 ContextEpoch 恢复 | `internal/agent/loop.go:220-355`、`internal/agent/context_epoch.go:62-143` | [Agent 执行流程](execution-flow.zh-CN.md) |
| 模型调用前的人工审批门禁预检 | `internal/workflow/runtime.go:389-416` | [Workflow Contract](../reference/workflow-contract.zh-CN.md) |
| 候选级上下文投影与单事务信封准入 | `internal/agent/send.go:110-289`、`internal/agent/envelope.go:498-584` | [ADR-0024](../adr/0024-candidate-context-projection-and-budget-guards.zh-CN.md) |
| 修订号 CAS 编辑与完工验证门禁 | `internal/editing/engine.go:454-576`、`internal/agent/verifygate.go:51-265` | [Agent Runtime](../reference/agent-runtime.zh-CN.md) |

_可维护 Mermaid 拓扑源文件：[`diagrams/agent-execution-flow.mmd`](../diagrams/agent-execution-flow.mmd)。_

---

## 03 · Workflow 合法性控制面 × Cognitive 有界认知面正交分离

> 为什么必须将“确定性权限与交付门禁”与“认知图谱记忆”拆分为两个严格正交的平面？

<p align="center">
  <img src="../assets/architecture/workflow-cognitive-dual-plane.zh-CN.png" alt="Workflow 合法性控制面与 Cognitive 有界认知面正交分离图（中文）" width="100%">
</p>

| 平面 / 防火墙 | 核验源码行号锚点 | 核心职责 |
|---|---|---|
| Workflow 工具白名单与路由推进 | `internal/workflow/runtime.go:60-252` | 确定性任务合法性与每步工具权限裁决 |
| Evaluator 沙箱规范与验收裁决 | `internal/evaluator/evaluator.go:251-322` | 拒绝模型口头自证，仅采信真实沙箱证据 |
| 来源撤销围栏（`source_fences`） | `internal/session/fences.go:60-136` | 撤销来源立即阻断全部下游模型与记忆读取 |
| 四维上下文图谱与 MoveLight | `internal/session/cognitive_graph.go:72-193`、`internal/agent/movelight.go:116-231` | 受预算与围栏约束的任务相关性召回 |

_可维护 Mermaid 拓扑源文件：[`diagrams/workflow-cognitive-dual-plane.mmd`](../diagrams/workflow-cognitive-dual-plane.mmd)。_

---

## 04 · SQLite WAL（`0001`–`0056`）、隔离列与崩溃恢复拓扑

> 进程崩溃或重启后哪些数据完整保留？未完成运行如何保证失败关闭（Fail-Closed）？

<p align="center">
  <img src="../assets/architecture/persistence-data-flow.zh-CN.png" alt="SQLite WAL 0001–0056 与工作树持久化架构图（中文）" width="100%">
</p>

| 持久化组件 | 核验源码行号锚点 | 核心不变量 |
|---|---|---|
| 最新 ContextEpoch 迁移（`0056`） | `internal/migrate/sql/0056_context_base_seq.sql:1-8` | 精确区分有效序列 `0` 与未钉住的 `NULL` |
| ContextEpoch 存储与基线推进 | `internal/session/context_epoch.go:60-107` | 重启恢复仅重放必须回执，无需全量加载历史 |
| 崩溃重启失败关闭对账 | `runtime/engine.go:686-706` | 未完成运行绝不恢复或伪装为成功 |
| 展示思考独立展示列 | `internal/session/display_thoughts.go:15-104` | `reasoning_text` 仅作历史展示，绝不回流上下文 |

_可维护 Mermaid 拓扑源文件：[`diagrams/persistence-data-flow.mmd`](../diagrams/persistence-data-flow.mmd)。_

---

## 05 · 候选级有界上下文投影、`ContextEpoch` 与 `AnchorFold` 预算架构

> 长周期任务如何保持每次模型输入严格有界、最大化 Prompt Cache 命中且杜绝思考泄漏？

<p align="center">
  <img src="../assets/architecture/context-projection-budget.zh-CN.png" alt="候选级有界上下文投影、ContextEpoch 与 AnchorFold 预算架构图（中文）" width="100%">
</p>

| 预算与投影机制 | 核验源码行号锚点 | 关联 ADR |
|---|---|---|
| 候选级投影与稳定前缀定价 | `internal/agent/send.go:110-289` | [ADR-0024](../adr/0024-candidate-context-projection-and-budget-guards.zh-CN.md) |
| 运行级 ContextEpoch 绑定与恢复 | `internal/agent/context_epoch.go:35-180` | [ADR-0024](../adr/0024-candidate-context-projection-and-budget-guards.zh-CN.md) |
| MoveLight 移出历史线索召回 | `internal/agent/movelight.go:116-231` | [ADR-0027](../adr/0027-anchorfold-light-context-architecture.zh-CN.md) |
| 信封摘要计算与来源围栏校验 | `internal/agent/envelope.go:348-584` | [ADR-0018](../adr/0018-request-provenance-and-fences.zh-CN.md) |

---

## 06 · 托管 Bot、互斥席位并行委托、独立盲审与 CAS 交付门禁

> 主干已落地的 ADR-0029（Slices 1–4）与 ADR-0030（Slices A–E）如何安全调度多 Worker 并行交付？

<p align="center">
  <img src="../assets/architecture/verifiable-delegation-flow.zh-CN.png" alt="托管 Bot、互斥席位并行委托、独立盲审与 CAS 交付门禁架构图（中文）" width="100%">
</p>

| 委托与门禁阶段 | 核验源码行号锚点 | 关联 ADR |
|---|---|---|
| 委托账本与多槽批派发 Schema | `internal/migrate/sql/0053_delegation_accounting.sql:1-40`、`internal/migrate/sql/0054_dispatch_batches.sql:1-40` | [ADR-0030](../adr/0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md) |
| 跨 Goal 互斥席位排他调度 | `internal/session/roster.go:74-226` | [ADR-0030](../adr/0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md) |
| 隔离盲审裁决与沙箱检查执行 | `internal/agent/verifygate.go:455-493`、`internal/evaluator/candidate_sandbox.go:223-309` | [ADR-0030](../adr/0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md) |
| 原子 CAS 本地交付发布与撤回 | `internal/session/dispatch_home_merge.go:148-315`、`internal/dispatch/delivery.go:5-25` | [ADR-0030](../adr/0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md) |

---

## 07 · 工作区信任、沙箱隔离、来源撤销围栏与展示思考单向气闸

> Desktop、未信任工作区、沙箱校验、撤销会话与外部 ACP 引擎的安全信任边界分别划在哪里？

<p align="center">
  <img src="../assets/architecture/security-trust-isolation.zh-CN.png" alt="工作区信任、沙箱隔离、来源撤销围栏与展示思考单向气闸架构图（中文）" width="100%">
</p>

| 安全边界 / 气闸 | 核验源码行号锚点 | 安全保证 |
|---|---|---|
| Desktop `DT-08` UDS 能力授权 | `desktop/internal/backend/daemon.go:44-164` | `0 coreCalls`；经本机 UDS 协商权限与协议版本 |
| 候选检查沙箱（Seatbelt / bwrap） | `internal/evaluator/candidate_sandbox.go:223-339` | 隔离执行验收命令并记录确定性工具链指纹 |
| 级联来源撤销围栏 | `internal/session/fences.go:60-227` | 撤销即刻停止在途作业并封锁全部派生引用 |
| 外部 ACP 非沙箱诚实边界 | `internal/acpclient/launch.go:70-194` | 显式以当前用户身份运行，非零预算上限直接拒绝启动 |

---

## 08 · Cognitive Core v1.0、受验经验闭环与 Host Lifecycle Governor

> Cognitive Core 如何通过四维图谱、获批检查驱动的经验复用与 Host 独占治理实现可溯源记忆？

<p align="center">
  <img src="../assets/architecture/cognitive-experience-lifecycle.zh-CN.png" alt="Cognitive Core v1.0、受验经验闭环与 Host Lifecycle Governor 架构图（中文）" width="100%">
</p>

| 认知职责域 | 核验源码行号锚点 | 当前状态 |
|---|---|---|
| 不可变四维上下文图谱与可见性过滤 | `internal/session/cognitive_graph.go:72-258`、`internal/session/cognitive_graph.go:312-410` | 已合入 `main` 并受测 |
| 受验经验提交与重启安全结算 | `internal/session/experience.go:177-437` | 必须具备 Host 获批检查实证 |
| Host 独占 Lifecycle Governor | `internal/cognition/governor.go:153-289`、`internal/cognition/governor.go:331-465` | 确定性 CAS 事务（Model Curator 与 Autonomous Epoch 显式禁用） |

---

## 历史控制面参考与诚实工程边界

- **历史 Node.js 控制面拓扑**：[`diagrams/cognitive-control-plane.en.mmd`](../diagrams/cognitive-control-plane.en.mmd) 仅用于追溯已退役的 Node.js M2.2 原型（`Jev/Laya` 辅助层已于 M2.3 从 Go 中移除，见 [ADR-0004](../adr/0004-m23-model-runtime-decisions.zh-CN.md)）。
- **明确未宣称边界**：架构图不替代测试实证。向量/Embedding 检索（Go 构建不含 SQLite `fts5`）、独立物理冷热存储层、Linux 主机/VM cgroup/UID Broker 验收，以及长期自主学习增益因果证明（`causal_benefit_unmeasured`）均明确未宣称或属于独立平台门禁。权威能力状态以 [独立运行状态](../operations/standalone-readiness.zh-CN.md) 和 [验证记录](../operations/validation.zh-CN.md) 为准。
