# 架构决策记录（ADR）

ADR 用来记录重要架构决定、选择原因和长期约束。英文文件是原始决策记录；本目录的 .zh-CN.md 文件提供中文说明。若中英文有差异，以英文原文和后续正式修订为准。

## 状态含义
- **Proposed**：提议中，尚未正式接受。
- **Accepted**：已接受。
- **Superseded**：已被后续决策取代。
- **Rejected**：明确不采用。

## 决策索引

| 编号 | 决策 | 中文说明 |
|---|---|---|
| 0001 | Go Runtime 迁移 | [中文](0001-go-runtime-migration.zh-CN.md) |
| 0002 | Runtime 内存上限 | [中文](0002-bounded-memory-runtime.zh-CN.md) |
| 0003 | 认知控制平面 | [中文](0003-adaptive-cognitive-control-plane.zh-CN.md) |
| 0004 | M2.3 模型 Runtime | [中文](0004-m23-model-runtime-decisions.zh-CN.md) |
| 0005 | Session Worktree 所有权 | [中文](0005-session-worktree-ownership-and-deletion.zh-CN.md) |
| 0006 | 任务上下文和执行状态 | [中文](0006-task-context-resolution-and-conversational-execution.zh-CN.md) |
| 0007 | 认知层现状 | [中文](0007-cognitive-layer-status.zh-CN.md) |
| 0008 | Agent 并发配置 | [中文](0008-configurable-agent-concurrency.zh-CN.md) |
| 0009 | Agent 目录和模型列表 | [中文](0009-agent-catalog-and-model-lists.zh-CN.md) |
| 0010 | Notes 和历史检索 | [中文](0010-thread-notes-and-recall.zh-CN.md) |
| 0011 | OMP Session 导入 | [中文](0011-omp-session-import.zh-CN.md) |
| 0012 | Core Plugin 平台 | [中文](0012-core-plugin-platform.zh-CN.md) |
| 0013 | 项目输入和工作区信任 | [中文](0013-project-inputs-and-workspace-trust.zh-CN.md) |
| 0014 | 单次工具调用额外批准 | [中文](0014-per-call-approval-above-the-ceiling.zh-CN.md) |
| 0015 | Skill 发现和加载 | [中文](0015-skill-discovery-and-catalog-loading.zh-CN.md) |
| 0016 | 外部状态和工作区绑定 | [中文](0016-external-state-and-workspace-binding.zh-CN.md) |
| 0017 | 获准检查和任务经历 | [中文](0017-approved-checks-and-closed-episodes.zh-CN.md) |
| 0018 | 请求来源和 Fence | [中文](0018-request-provenance-and-fences.zh-CN.md) |
| 0019 | 执行 Runtime | [中文](0019-execution-runtime.zh-CN.md) |
| 0020 | Agent 工作笔记本 | [中文](0020-agent-notebook.zh-CN.md) |
| 0021 | Capability Registry 和 MCP 生命周期 | [中文](0021-capability-registry-and-mcp-lifecycle.zh-CN.md) |
| 0022 | 可观察、可控制的执行平台 | [中文](0022-cognitive-execution-platform.zh-CN.md) |
| 0023 | 统一认知生命周期与实际应用证据（已合入 `main`；`causal_benefit_unmeasured`） | [中文](0023-unified-cognitive-lifecycle.zh-CN.md) |
| 0024 | 候选级上下文确定性投影、因果修复下界与精确预算守卫（已合入 `main`，含 `ContextEpoch` 迁移 `0056` `sessions.context_base_seq`） | [中文](0024-candidate-context-projection-and-budget-guards.zh-CN.md) |
| 0025 | 子 Agent 的启动、恢复与结果交付（架构方向已接受，实施另行验收） | [中文](0025-subagent-recovery-contract.zh-CN.md) |
| 0026 | Host Platform 与稳定 Host 契约 v1（已授权 HP-P0/HP-P1，实施另行验收） | [中文](0026-host-platform-and-stable-host-contract.zh-CN.md) |
| 0027 | AnchorFold + Light 上下文架构（已接受；切片 1–3 已实现、已验证；MoveLight 默认关闭） | [中文](0027-anchorfold-light-context-architecture.zh-CN.md) |
| 0028 | 外部 ACP 引擎由 Core 托管 | [中文](0028-external-acp-harnesses.zh-CN.md) |
| 0029 | 受管 Bot Home、持久化 Goal 与持续执行（接受架构契约，切片 1–4 已验证，切片 5–6 计划中） | [中文](0029-managed-bots-and-continuous-goals.zh-CN.md) |
| 0030 | 可验证工程交付、交付引用 CAS 发布与显式工作区应用、委托预算及多槽协作（v2.2，已接受/已实现：Slice A–E 及 Desktop UI 已合入 `main`，Schema `0051`–`0055`、Host API `1.21`–`1.25`） | [中文](0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md) |

模板：[ADR 中文模板](0000-template.zh-CN.md)。新增 ADR 使用下一个编号；取代旧决策时必须双向链接。普通 Bug 修复不需要 ADR。
