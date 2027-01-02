# 架构图目录

本页汇总 LumenCortex **2027-01-02 Go 单仓库基线**（`Host API 1.25`、Daemon 线协议 `1.0`、SQLite Schema `0001`–`0056`、ADR-0023/0024/0027/0028/0029/0030）的主要架构图。静态图片用于阅读，Mermaid 文件用于维护结构。

## 图例

- 深蓝：入口和用户界面
- 靛蓝：Workflow 和权限控制
- 青色：认知检索和注意力
- 绿色：任务执行
- 橙色：Host 和外部集成
- 紫色：持久化存储
- 灰色虚线：计划中或尚未完成

## 系统架构

回答的问题：系统有哪些主要层次，它们如何协作？

<p align="center">
  <img src="../assets/architecture/system-architecture.png" alt="LumenCortex 系统总体架构图" width="100%">
</p>

_可维护拓扑源文件：[`diagrams/system-architecture.mmd`](../diagrams/system-architecture.mmd)。_

## 认知控制平面

回答的问题：判断信号、框架路由、模型链、Think 和 Graph Governor 在历史目标设计中如何配合？

结构源文件：[`diagrams/cognitive-control-plane.en.mmd`](../diagrams/cognitive-control-plane.en.mmd)

注意：该图反映历史 Node.js 设计基线，不代表当前 Go main 的完整实现。

## Agent 执行流程

当前 Go 执行主路径：从 `Goal / Resume / Bot Turn / Dispatch Ticket` 加载 `Session`、`ContextEpoch`（`sessions.context_base_seq`）、来源围栏与 Workflow；检查人工审批门禁；经 `internal/agent/send.go` 做候选级上下文投影；经 `internal/agent/envelope.go` 与 `internal/session/requests.go` 在写事务内完成请求信封准入（引用、图片凭证、暂存尾行与围栏核验）；流式调用 Provider 并隔离展示思考至 `session_messages.reasoning_text`；最终通过 Workflow 与 Evaluator（Guard + Acceptance 检查）后才提交锚定答复或已验证交付引用。代码锚点见 [Go 运行时证据索引](../operations/go-runtime-evidence.md)。

<p align="center">
  <img src="../assets/architecture/agent-execution-flow.png" alt="LumenCortex Agent 执行流程图" width="100%">
</p>

_可维护拓扑源文件：[`diagrams/agent-execution-flow.mmd`](../diagrams/agent-execution-flow.mmd)。_

具体执行语义见 [Agent 执行流程](execution-flow.zh-CN.md)。

## Workflow 与 Cognitive Graph

两者解决不同问题：

- Workflow：当前任务允许做什么、哪些条件必须满足。
- Cognition：系统保存了什么、当前应该关注什么。
- Execution：Agent 实际做了什么。

<p align="center">
  <img src="../assets/architecture/workflow-cognitive-dual-plane.png" alt="Workflow 与 Cognitive Graph 双控制平面图" width="100%">
</p>

_可维护拓扑源文件：[`diagrams/workflow-cognitive-dual-plane.mmd`](../diagrams/workflow-cognitive-dual-plane.mmd)。_

## 持久化和数据流

回答的问题：进程重启后哪些数据还在，分别保存在哪里？

<p align="center">
  <img src="../assets/architecture/persistence-data-flow.png" alt="LumenCortex 持久化与数据流图" width="100%">
</p>

_可维护拓扑源文件：[`diagrams/persistence-data-flow.mmd`](../diagrams/persistence-data-flow.mmd)。_

覆盖 SQLite WAL Schema `0001`–`0056`（`sessions`、`session_messages`、`request_envelopes`、`source_fences`、`session_context_marks`、`artifacts`、`derived_origins`、`bot_*`/`goals`/`routines`/`sentinel_cards`/`notification_*`、`bot_work_orders`/`bot_dispatches`/`dispatch_tickets`/`bot_dispatch_merges`/`bot_roster_seats` 与 `cognition_*`），以及已实现的受管 Git Worktree 与 CAS 交付引用。

## 长任务的上下文限制

有限输入仍是设计目标。下面的 Attention Light 和 Active Subgraph 步骤属于历史示意，不是当前 Go 每轮的必经路径：

```text
完整历史
  -> 检索候选
  -> Attention Light 排序
  -> 有限 Active Subgraph
  -> 有限近期工具轮次
  -> 有限模型输入
```

不需要每轮都把全部历史发送给模型。

## 图与实现状态

架构图中灰色虚线表示计划中或尚未完成的能力。

`main`（`2027-01-02`）已实现：受管 Git Worktree、隔离候选提交验证与 CAS 交付引用（ADR-0005、ADR-0030）；经 `lcx` UDS 通信的 Desktop Wails 宿主（`DT-08`，`0 coreCalls`）；`ContextEpoch`（`context_base_seq`）、`AnchorFold` 与展示思考隔离（`session_messages.reasoning_text`）。

仍为计划中 / 未宣称：向量/Embedding 检索（Go 构建不含 SQLite `fts5`）、独立物理冷热存储层、本地 Session 任意 Shell 变更全流程回滚、Vision/Browser 自动化。

当前实现状态以 [独立运行状态](../operations/standalone-readiness.zh-CN.md) 和 [能力清单](../harness/capabilities.zh-CN.md) 为准。
