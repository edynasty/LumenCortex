# LumenCortex 系统介绍

LumenCortex 是一个面向长时间软件开发任务的认知型 Coding Agent。它有自己的 Go Agent Runtime 和 Harness，并通过 Cognitive Core 提供知识、上下文和经验能力。

它不是某个模型的简单包装，也不是对其他 Agent 产品的直接复制。

<p align="center">
  <img src="../assets/architecture/system-architecture.zh-CN.png" alt="LumenCortex 系统总体架构图（中文）" width="100%">
</p>

_全套 8 张中英双语架构蓝图与代码行号依据详见 [架构图目录](architecture-diagrams.zh-CN.md)。核心源码锚点：`cmd/lcx/main.go:25-78`、`hostapi/version.go:1-24`、`runtime/engine.go:125-234`、`desktop/internal/backend/daemon.go:92-164`。_

## 系统由什么组成？

### Agent Runtime

负责模型请求、工具调用、Session、取消、恢复和任务执行。

### Agent Harness

负责工具权限、代码编辑、Shell、调试、Eval、Agent Hub、工作流和任务交付。

### Cognitive Core

负责保存和使用知识、来源、证据、经验及其状态。它的目标是让过去任务中形成的可靠信息能够帮助后续任务。

### Host / Desktop

Desktop Wails 宿主（`desktop/`）通过外部托管的 `lcx` UDS 守护进程与 Core 通信（`DT-08`，`0 coreCalls`，Host API `1.25` / 线协议 `1.0`），并接入外部 ACP 引擎（OMP、Antigravity、OpenCode；ADR-0028）。

### 受管 Bot 与可验证委托

Core 提供受管 Bot Home、持久化 Goal、Watch/Sentinel、Routine 与待决卡片（ADR-0029，切片 1–4 已验证），以及基于隔离候选提交验证、独立盲审与 CAS 交付合流门禁的可验证委托（ADR-0030 Slice A–E 与 Desktop UI 已合入 `main`）。

### 存储与隔离

SQLite WAL（Schema `0001`–`0056`，不含 SQLite `fts5` 模块）持久保存 `sessions`（含 `context_base_seq`）、隔离的展示思考列 `session_messages.reasoning_text`、`request_envelopes` / `source_fences` / `session_context_marks`、`bot_*` / `goals*` / `sentinel_*` / `notification_*`、`bot_work_orders` / `bot_dispatch_*` / `dispatch_tickets` / `bot_roster_seats` 与 `cognition_*`。

## 核心原则

- Go 是唯一正式生产 Runtime。
- 模型可以提出判断和经验，不能自行批准。
- Framework 负责权限、验证、持久化、隐私和恢复。
- 任务历史、知识和经验必须保留来源。
- 未知、冲突和过期状态必须明确表达。
- 不能把保存历史或检索内容直接称为学习。

## 当前状态

具体能力以 [Harness 能力清单](../harness/capabilities.zh-CN.md) 和 [Cognitive Core 能力现状](../cognitive-core/capabilities.zh-CN.md) 为准。未合并候选不能算作 main 已有能力。
