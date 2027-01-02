# 文档目录

English: [README.md](README.md)

LumenCortex 是基于 Go 构建的认知型编程 Agent 系统（`edynasty/LumenCortex` 单仓库：根目录为 Core Go 模块，`desktop/` 为 Wails 桌面端子模块）。**Go 是唯一正式生产 Runtime。** 当前基线：`0.4.1-preview`、`Host API 1.25`（Daemon 线协议 `1.0`）、SQLite Schema `0001`–`0056`。

## 文档工程分层（6 层结构）

| 层级 | 目录 | 权威等级 | 职责 |
|---|---|---|---|
| **第 1 层：入口与规范** | [`README.zh-CN.md`](../README.zh-CN.md)、[`desktop/README.md`](../desktop/README.md)、[`AGENTS.md`](../AGENTS.md) | 项目入口 | 项目定位、快速上手与仓库协作契约 |
| **第 2 层：系统架构** | `docs/architecture/`、`docs/diagrams/`、`docs/assets/architecture/` | 系统设计 | 总体拓扑、架构图、执行流程与工程原则 |
| **第 3 层：规范与参考** | `docs/reference/`、`docs/harness/`、`docs/cognitive-core/`、`docs/lumencortex.schema.json` | **规范权威** | 运行时契约、数据模型、安全边界、Provider 与子系统规格 |
| **第 4 层：验证与治理** | `docs/operations/`、[`benchmarks/`](../benchmarks/README.md) | 证据与治理 | 源码/测试证据映射、验证记录、就绪限制与文档编写规范 |
| **第 5 层：决策与推演** | `docs/adr/`、`docs/design-reasoning/` | 决策溯源 | 架构决策记录（`ADR-0001`–`0030`）与设计推理语料（`DR-0001`） |
| **第 6 层：历史归档** | `docs/archive/`、`docs/reports/`、`docs/reviews/`、`docs/chat-archives/`、[`bench/evidence/`](../bench/evidence/README.md) | 历史资料（非规范） | 已退役设计、阶段报告、正式审计、脱敏对话归档与证据包 |

> **`docs/` 根目录固定文件**：[`embed.go`](embed.go)、[`lumencortex.schema.json`](lumencortex.schema.json) 与 [`configuration-example.md`](configuration-example.md) 因 Go `go:embed`、公开 Schema URL、CI（`impact.yml`）与配置单测直接引用而保留在 `docs/` 根目录。

---

## 第 2 层：系统架构

**查当前 Go 行为**：先看 [Go 运行时证据索引](operations/go-runtime-evidence.md)，以源码与测试为准。

- [系统介绍](architecture/system-overview.zh-CN.md) · [English](architecture/system-overview.md)
- [架构图](architecture/architecture-diagrams.zh-CN.md) · [English](architecture/architecture-diagrams.md)（按 `2027-01-02` Go 单仓库基线更新：`Host API 1.25`、SQLite `0001`–`0056`；2× 渲染图见 [`assets/architecture/`](assets/architecture/README.md)，Mermaid 源码见 `diagrams/`）
- [总体架构](architecture/architecture.zh-CN.md) · [English](architecture/architecture.md)
- [Agent 执行流程](architecture/execution-flow.zh-CN.md) · [English](architecture/execution-flow.md)
- [LumenCortex 实现原则](architecture/implementation-principles.zh-CN.md) · [English](architecture/implementation-principles.md)
- **Desktop 桌面端文档**：[Desktop 文档总索引](../desktop/docs/README.md) · [Desktop 架构](../desktop/docs/architecture.md)

## 第 3 层：规范规格与子系统参考

### Core Runtime 与 Agent Harness（执行框架）
- [Harness 总览](harness/README.zh-CN.md) · [English](harness/README.md) · [能力清单](harness/capabilities.zh-CN.md) · [后续方向](harness/roadmap.zh-CN.md)
- [Agent Runtime](reference/agent-runtime.zh-CN.md) · [English](reference/agent-runtime.md)
- [Workflow Contract](reference/workflow-contract.zh-CN.md) · [English](reference/workflow-contract.md)
- [数据模型](reference/data-model.zh-CN.md) · [English](reference/data-model.md)
- [Agent Hub](reference/agent-hub.zh-CN.md) · [English](reference/agent-hub.md)
- [Agent 调试器](reference/agent-debugger.zh-CN.md) · [English](reference/agent-debugger.md)
- [DAP 程序调试](reference/dap-debugger.zh-CN.md) · [English](reference/dap-debugger.md)
- [持久化 Eval](reference/persistent-eval.zh-CN.md) · [English](reference/persistent-eval.md)

### Host 契约、安全与扩展性
- [Host 边界](reference/host-boundary.zh-CN.md) · [English](reference/host-boundary.md)
- [Runtime 事件约定](reference/runtime-event-contract.zh-CN.md) · [English](reference/runtime-event-contract.md)
- [Runtime 生命周期 Hook](reference/runtime-hooks.zh-CN.md) · [English](reference/runtime-hooks.md)
- [安全与信任](reference/security-and-trust.zh-CN.md) · [English](reference/security-and-trust.md)
- [执行平台安全契约（Linux Broker / Bubblewrap）](reference/execution-platform-security.md)
- [Go Provider 配置](reference/go-provider.zh-CN.md) · [English](reference/go-provider.md)
- [Plugin 与 MCP 模板](reference/plugins-mcp-templates.zh-CN.md) · [English](reference/plugins-mcp-templates.md)
- [受测 YAML 配置完整示例](configuration-example.md) · [JSON Schema](lumencortex.schema.json)

### Cognitive Core（认知核心）与 Context Space
- [Cognitive Core 总览](cognitive-core/README.zh-CN.md) · [English](cognitive-core/README.md)
- [认知 Go API](cognitive-core/COGNITIVE_CORE_API.zh-CN.md) · [English](cognitive-core/COGNITIVE_CORE_API.md)
- [认知数据模型](cognitive-core/COGNITIVE_CORE_DATA_MODEL.zh-CN.md) · [English](cognitive-core/COGNITIVE_CORE_DATA_MODEL.md)
- [认知总体架构](cognitive-core/architecture.zh-CN.md) · [English](cognitive-core/architecture.md)
- [认知能力现状](cognitive-core/capabilities.zh-CN.md) · [English](cognitive-core/capabilities.md)
- [记忆生命周期](cognitive-core/memory-lifecycle.zh-CN.md) · [English](cognitive-core/memory-lifecycle.md)
- [认知演进路线](cognitive-core/roadmap.zh-CN.md) · [English](cognitive-core/roadmap.md)
- [Context 与 Evidence](reference/context-evidence.zh-CN.md) · [English](reference/context-evidence.md)
- [Attention Light 算法](reference/attention-light-algorithm.zh-CN.md) · [English](reference/attention-light-algorithm.md)

## 第 4 层：验证、就绪度与文档治理

- [Go 运行时证据索引](operations/go-runtime-evidence.md) — 行为宣称到 Go 包与测试的直接映射
- [验证与测试证据](operations/validation.zh-CN.md) · [English](operations/validation.md)
- [独立运行状态与已知限制](operations/standalone-readiness.zh-CN.md) · [English](operations/standalone-readiness.md)
- [文档编写与维护规范](operations/documentation-guide.zh-CN.md) · [English](operations/documentation-guide.md)
- [基准评测与 TB2 框架](../benchmarks/README.md)

## 第 5 层：架构决策与设计推理

- [架构决策记录 ADR（`ADR-0001`–`0030`）](adr/README.zh-CN.md) · [English](adr/README.md)
- [产品与架构设计推理语料（`DR-0001`）](design-reasoning/README.zh-CN.md) · [English](design-reasoning/README.md)

## 第 6 层：历史归档与审计产物

- [历史文档归档总览](archive/README.zh-CN.md) · [English](archive/README.md)（已退役的 Node 迁移与旧控制平面文档）
- [实施与里程碑报告目录](reports/README.zh-CN.md) · [English](reports/README.md)
- [正式独立审查报告](reviews/README.md)
- [脱敏项目聊天记录归档（JSONL）](chat-archives/README.zh-CN.md) · [English](chat-archives/README.md)
- [归档验证证据包](../bench/evidence/README.md)

---

## 当前主要工程限制

不得仅凭架构图或历史快照宣称发布就绪，以下边界依然成立：

1. **本地 Shell 回滚**：未启用 Git Worktree 的本地会话中，任意 Shell 命令造成的外部修改不提供整次任务回滚；Worktree 隔离会话支持安全丢弃或经交付门禁合流。
2. **可选隔离**：Worktree 隔离按需启用，并非每次本地 Run 强制隔离。
3. **浏览器与电脑操作**：通过外部 MCP/插件接入，非 Core 内置能力（视觉工具调用由支持图像的模型与受信任 `@vision` 降级链提供）。
4. **CLI TUI 交互深度**：Go CLI 定位为预览入口，完整交互工作台位于 Desktop（`desktop/`）。
5. **模型校准与自主学习**：Cognitive Core v1.0（`0014`–`0017`+）与 ADR-0030 Slices A–E（`0051`–`0056`）均已合入 `main`，但长期自主学习迁移收益仍为 `causal_benefit_unmeasured`。旧 Jev/Laya 决策层与 Category 路由已在 M2.3 移除（[ADR-0004](adr/0004-m23-model-runtime-decisions.md)）。
6. **认知图治理**：分析、确定性规划与验证均为只读，模型 Curator 停用；[宿主受限生命周期变更](../runtime/cognitive_lifecycle.go)需显式核对归属与修订号。
7. **物理存储分层与 GC**：已有冷热元数据标记，但不宣称独立物理分层存储或破坏性认知垃圾回收。
8. **平台专属发布门禁**：Linux 真实 DAP、主机/VM cgroup 与 UID Broker、macOS Wails 原生交互均需各自平台的实测回执。
9. **协议版本解耦**：[Host API 1.25 与 Daemon 线协议 1.0](../hostapi/version.go) 独立演进，以协商能力为准。
