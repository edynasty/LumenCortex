# 文档目录

LumenCortex 是 Go 实现的认知型编程 Agent。Go 是唯一正式生产 Runtime；历史 Node.js 代码只用于理解旧设计，不能算作当前生产能力。

## 从这里开始

**当前 Go 行为**：先看 [Go 运行时证据索引](go-runtime-evidence.md)。以实际候选的 Go 源码、测试和实测回执为准。英文 v0.6 执行流程与 Agent Runtime、旧架构图只记录历史设计，不能当作当前请求组装逻辑。

- [系统介绍](system-overview.zh-CN.md)
- [总体架构](architecture.zh-CN.md)
- [架构图](architecture-diagrams.zh-CN.md)（已按 `2027-01-02` Go 单仓库基线更新：`Host API 1.25`、SQLite Schema `0001`–`0056`）
- [Agent 执行流程](execution-flow.zh-CN.md)
- [Agent Runtime](agent-runtime.zh-CN.md)
- [Go Runtime 和迁移历史](go-runtime-migration.zh-CN.md)

## Agent Harness（执行框架）

- [Harness 总览（中文）](harness/README.zh-CN.md) · [English](harness/README.md)
- [Harness 能力清单（中文）](harness/capabilities.zh-CN.md) · [English](harness/capabilities.md)
- [Harness 后续方向（中文）](harness/roadmap.zh-CN.md) · [English](harness/roadmap.md)
- [Hashline 和 AST 编辑](reports/harness-evolution-editing-20261110.md)
- [DAP 程序调试](dap-debugger.zh-CN.md)
- [持久化 Eval](persistent-eval.zh-CN.md)
- [Agent Hub](agent-hub.zh-CN.md)
- [Agent 调试器](agent-debugger.zh-CN.md)
- [Workflow Contract](workflow-contract.zh-CN.md)
- [安全与信任](security-and-trust.zh-CN.md)
- [Host 边界](host-boundary.zh-CN.md)

## Cognitive Core（认知核心）

- [Cognitive Core 总览（中文）](cognitive-core/README.zh-CN.md) · [English](cognitive-core/README.md)
- [Cognitive Core v1.0 整合报告（中文）](reports/FINAL_COGNITIVE_CORE_V1_REPORT.zh-CN.md) · [English](reports/FINAL_COGNITIVE_CORE_V1_REPORT.md)：`8c30f75` 独立整合，未合并、未发布。
- [认知 Go API（中文）](cognitive-core/COGNITIVE_CORE_API.zh-CN.md) · [English](cognitive-core/COGNITIVE_CORE_API.md)；[认知数据模型（中文）](cognitive-core/COGNITIVE_CORE_DATA_MODEL.zh-CN.md) · [English](cognitive-core/COGNITIVE_CORE_DATA_MODEL.md)。
- [总体架构（中文）](cognitive-core/architecture.zh-CN.md) · [English](cognitive-core/architecture.md)
- [能力现状（中文）](cognitive-core/capabilities.zh-CN.md) · [English](cognitive-core/capabilities.md)
- [记忆管理（中文）](cognitive-core/memory-lifecycle.zh-CN.md) · [English](cognitive-core/memory-lifecycle.md)
- [后续工作（中文）](cognitive-core/roadmap.zh-CN.md) · [English](cognitive-core/roadmap.md)
- [认知控制平面（历史设计）](cognitive-control-plane.zh-CN.md)
- [Attention Light 算法](attention-light-algorithm.zh-CN.md)
- [Context 与 Evidence](context-evidence.zh-CN.md)
- [数据模型](data-model.zh-CN.md)
- [架构决策记录 ADR](adr/README.zh-CN.md) · [English](adr/README.md)
- [产品与架构设计推理语料](design-reasoning/README.zh-CN.md) · [English](design-reasoning/README.md)（含 [DR-0001：从 Agent/Bot/Role 概念消歧到受托主体、有限工单与可验证合流架构](design-reasoning/0001-bot-harness-swarm-continuum.zh-CN.md) 及 [`0001.forks.jsonl`](design-reasoning/0001.forks.jsonl)）
- [脱敏项目聊天记录归档](chat-archives/README.zh-CN.md) · [English](chat-archives/README.md)（按月分卷、剔除工具大包与隐藏思考的 OMP/Antigravity/Paseo 脱敏对话记录）
- [LumenCortex 实现原则](implementation-principles.zh-CN.md) · [English](implementation-principles.md)
- [实施与审查报告目录](reports/README.zh-CN.md) · [English](reports/README.md)

## 开发与验证

- [独立运行状态和已知限制](standalone-readiness.zh-CN.md)
- [验证记录](validation.zh-CN.md)
- [Go Provider 配置](go-provider.zh-CN.md)
- [Plugin 和 MCP 模板](plugins-mcp-templates.zh-CN.md)
- [Runtime 事件约定](runtime-event-contract.zh-CN.md)
- [Runtime 生命周期 Hook](runtime-hooks.zh-CN.md)
- [文档编写规范](documentation-guide.zh-CN.md)

## 当前主要限制

以下能力不能仅凭设计文档或候选分支宣称已经交付：

1. **Shell 回滚**：本地 Session 中任意 Shell 命令造成的外部修改，不能保证整次任务回滚。
2. **强制隔离**：Worktree 隔离可以使用，但不是每次 Agent Run 都强制启用。
3. **视觉和浏览器自动化**：不是 Core 内置能力。
4. **TUI 交互**：当前 Go CLI 不是完整 IDE。
5. **模型校准**：真实模型路由和长期效果仍需单独确认。
6. **认知治理**：分析、确定性规划和验证只读，模型 Curator 停用。宿主可以另行[提交受限生命周期变更](../runtime/cognitive_lifecycle.go)，须核对归属和修订号；并非模型自主执行整份计划。
7. **物理存储分层和垃圾回收**：已有冷热标记不代表已经建立独立物理存储。
8. **Linux 和 Desktop 发布门槛**：真实 Linux DAP、主机/VM cgroup 与 UID Broker、Wails 原生交互需要各自的验证。
9. **Host API 与线协议**：[Host API 1.25 与 Daemon 线协议 1.0](../hostapi/version.go) 彼此独立；Cognitive Core v1.0 与 ADR-0030 Slice A–E 已合入 `main`，但长期自主学习收益仍为 `causal_benefit_unmeasured`。

历史 Node.js 功能只能作为历史资料，不能写成当前 Go 生产能力。
