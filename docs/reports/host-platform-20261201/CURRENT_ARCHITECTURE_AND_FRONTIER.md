# 当前架构与设计树 Frontier

状态：SOURCE_AUDITED；新增设计为 PROPOSED，未实施。调查日期：2026-12-01。

## 1. 本次基线与权威顺序

| 对象 | 实际 revision | 本轮观察 |
|---|---|---|
| Core main | `d0e631d4830ee82b2f1e91bc1367e8b1915928da` | tree `4d54c1941362fa81f0e6c0064db493ea86a09451`；仅原有 `AGENTS.md` 修改 |
| Desktop main | `4a6c2f3ebae95f7832f32f2bcac3471047fae508` | 原有已修改/未跟踪文件保留；不是 2.0 工作台候选 |
| Desktop workbench | `06e59fc782382ce404f5ba75c6cb0bf550d44427` | 工作树干净；Core pin `v0.1.4` |
| Desktop harness | `86ef5c3380f6dec75a421aacb139b52fe89b4013` | 工作树干净；Core pin `v0.1.4` |
| 本设计 | Core 上述 SHA 的 `docs/core-host-platform-20261201` worktree | 仅文档；没有 commit、push、merge 或 tag |

源码链接均绑定上述 revision；完整文件与符号索引见 `evidence/LC_SOURCE_INDEX.json`。当前 Owner 需求、已批准 ADR 与后续裁决优先于旧方案中的候选状态。`CORE_CODE_DECISION_TRACEABILITY.json` 的初始状态绑定早期候选，不能把其中历史“尚未验证”重新当成 RC3 状态。当前交割由 workspace `bench/evidence/core-post-a4-20261129/final-remediation/main-publication/`、RC3 L4、独立 delta review 和 Sol 完成度矩阵共同证明。本轮没有重跑它们。

**Core 2.0 是这里的架构计划名称，不据此创建 v2.0.0 产品版本。** Q19 的产品版本范围、Core/Desktop 统一版本和 Core 先发布原则仍有效；本设计不批准发布。

## 2. 已完成的底座和仍未完成的领域

已批准的 E1、E2–E7、必要 E8、E9 已通过 RC3 与主线交割。七项最终 Finding 已在该提交闭环。它们提供此次 Host/Daemon 的底座，而不是等待重新实施的前置任务。历史 E8 可选项、TB2、Desktop、完整跨平台、正式发布、O07、缺定义的 Carbon FI 等仍按原范围保留。

| 领域 | 当前实现及证据 | 对新架构的含义 |
|---|---|---|
| Cognitive | `runtime/cognitive_lifecycle.go`、`cognition_posture.go`、`cognitive_assessment.go`；ADR-0023 | 继续由 Framework 处理证据、准入、应用、结算和隐私；Daemon 不运行第二套 cognition |
| Context/Compaction | `runtime/transcript.go`、`projection.go`、`internal/agent/send.go`；ADR-0024 | 真实请求投影/预算、回执与 ContextEpoch 属于 Core；客户端读取投影而不复现算法 |
| Engine | `runtime/engine.go::OpenContext/Close` | 一个 Engine 绑定一个规范化 workspace/state；持 schema shared lock；Open 持锁对账 |
| Run | `runtime/supervisor.go::Start`、`internal/session/start.go` | Run lock、容量、准入、worktree lease、epoch、持久 Start 和终态；不能用连接是否在线替代 |
| Job | `runtime/jobs.go`、`internal/jobs`、ADR-0019/0025 | 归属、run/epoch、守护清理、容量及超时均存在；Daemon 仅接管宿主寿命 |
| Task/Subagent | `runtime/tasks.go`、`launch_contract.go`、`child_recovery.go` | Task State/关系/不可变契约为真相；不另建 daemon task/run 数据库 |
| Crash Recovery | `internal/session/reconcile.go`、`runtime/child_reconciliation.go` | 对账不等于重启；unknown 不等于成功；有未清 Job 的子会话拒绝恢复 |
| Subagent Recovery | ADR-0025、`RecoverNativeChild`、Inspector、Host grant | 显式命令、祖先/epoch/预算/当前权限检查；不会自动唤醒闲置父 Agent |
| Event Store | `runtime/events.go`、`runtime/runtime_events.go`、`internal/session/runtime_events.go` | 已有持久 cursor、每 Run sequence、10,000/session retention、gap/replay；不是完整 event-sourced 业务状态 |
| Workspace/Worktree | `runtime/statedir.go`、`worktree.go`、`worktree_safety.go`；ADR-0005/0016 | 规范路径和绑定、OS lease、安全删除/交割仍归 Core；客户端目录字符串不是权限 |
| 文件/CAS/WriteLease | `workspace_file.go`、`editing.go`、`internal/editing` | Host read 已在 RC3；写入仍需复用现有编辑提交路径，不能转为 Desktop 直接写盘 |
| LSP | `runtime/lsp.go` | 按工作区 manager 管理、磁盘路径服务；未保存 buffer overlay 是另一个明确需求 |
| DAP | `runtime/dap_debugger.go` | Host grant 与 Engine dapContext 已存在；调试进程/stack 不可承诺 crash 后恢复 |
| Plugin | `pluginapi/pluginapi.go`、`runtime/plugins.go`；ADR-0012 | 可信进程内导入/监听/hook；精确 API 1、未知 capability 拒绝；不是任意插件沙箱 |
| Capability Registry | `runtime/capabilities.go`；ADR-0021 | builtin/core-optional/mcp/local-adapter 统一目录；工具执行仍走原权限和期限路径 |
| 公共接口 | `runtime`、`protocol`、`config`、`pluginapi` | 有公共 Go API，但缺面向独立客户端的统一版本/错误/授权/兼容性承诺 |

### 对象关系

```mermaid
flowchart TD
  W[Workspace Engine] --> S[Session 与不可变契约]
  S --> R[Run ID 与 Session epoch]
  S --> T[Task State 与通知]
  S --> C[Child Session 关系]
  R --> J[Job 与执行记录]
  C --> CR[Child Run]
  W --> WT[Worktree 与租约]
  R -.持有.-> WT
  J -.保护.-> WT
```

Session 是持久身份；Run 是一次执行；Job 是由 Core 管理的进程工作；Task 是任务与交付状态，不能与 Job 混用；Subagent 是有父子关系和独立契约的 Session。同步 child 属于父 Run；明确后台 child 属于父 Session。普通 turn 结束、显式 stop、source revoke、Session deletion、Engine shutdown 是不同操作。

## 3. 已查明的接缝

### 3.1 当前 runtime 不能原样暴露为稳定 IPC

`Options` 含 `ProviderFactory`、插件对象、hooks、Eval/Debug 等可信宿主对象；这些不是 wire DTO。`runtime` 中大量公开类型直接 alias `internal/session`、`internal/agent`、`internal/editing`、`internal/debugger` 等。公开 Go 可见性并不等于可独立版本管理。`protocol` 主要是 provider/tool 协作类型，不能把它直接改成宿主控制协议。

`ApproveChecksRequest.Actor/ApprovedBy`、`WriteLeaseRequest.Root/Holder`、DebugGrant 和恢复 grant 目前依赖可信宿主。IPC 若照搬参数，会把“由可信代码构造”的前提变成“客户端随意声明”。Facade 必须从认证 principal、注册 workspace、Session 和当前 epoch 派生这些值。

### 3.2 生命周期不能只换 transport

普通 `RunSupervisor.Start` 派生调用者 context；只有内部 `sessionTask` 路径在准入提交后脱离 caller cancellation。HTTP request context 不能直接传入长期执行。新宿主需明确 admission receipt 与 commit 边界，再把执行交给 Daemon 生命周期。现有 DAP Start 的提交后 detach 可作为局部模式参考，不能把其 grant 自动扩成其他域。

### 3.3 事件重放已有，强一致 snapshot+delta 尚不能宣称

`QueryRuntimeEvents` 在读事务内读取一页；`SubscribeRuntimeEvents` 有先订阅、gap、去重契约。但是 `GetRunSnapshot` 分别读取 Session、事件水位、活跃 Run map、RunID map、计数，不是单个原子截面。领域变更和每条通知也不都在同一事务中。v1 推荐“持久通知用于失效，权威资源重新读取”的收敛模型；需要精确 reducer 的将来接口，必须增加真实 revision/投影边界后才承诺。

持久事件是有界 metadata；`llm.delta`、tool/DAP/shell output、edit live notification、无 Session 的工作区事件等不在同一 durable 保证内。不得把重连描述为逐字恢复全部输出。

### 3.4 多工作区与插件的一致性

Core 每个 Engine 已有资源管理；Daemon 聚合它们，不共享错误的 workspace 对象。当前插件 enablement 的 global file 更新立即影响调用 Engine，其他 Engine 下次 Open 才读取。新宿主需明确 desired/observed generation 的应用策略；不应悄悄改变 ADR-0012 行为。

## 4. Desktop 实际依赖与迁移约束

两个 2.0 分支均由 Go backend 直接持有 `*runtime.Engine` 和 `*runtime.RunSupervisor`，并 alias 多个 runtime 类型。`OpenWorkspace` 创建 next Engine 后关闭 previous supervisor/Engine；`Close` 同样关闭它们。Credential resolver 由 Desktop 注入 ProviderFactory。Harness 的 `hub_events.go` 已处理订阅、历史重放、缺口和去重，应该迁到共享客户端适配层，而不是在 UI 再做一份。

当前 Editor 约束保持：LC 管 editor groups/tabs，复用 VS Code editor 组件；文件/终端/Git 权限不转交编辑器。CORE-REQ-02 的只读 Host 文件 API 已进入 Core；Host 文件写入与 CORE-REQ-06 未保存 buffer overlay 不因本设计自动完成或获得实施授权。

## 5. 重算 Frontier

| 分支 | 当前状态 | 处理 |
|---|---|---|
| E1–E7、必要 E8/E9、七项修复、主线交割 | CLOSED_WITH_SCOPED_EVIDENCE | 不重开，不重跑全仓 L4 |
| ADR-0012/0021/0023/0025、Q1–Q19 已裁决部分 | LOCKED_BASELINE | 本方案通过新增宿主层承接；修改语义须显式标注 |
| HP-F0：契约边界、Daemon 范围、信任模型、兼容窗口 | OWNER_FRONTIER | 本包集中四项 Major 决策，详见 Register |
| HP-F1：DTO/schema、Embedded Adapter、兼容 fixture | DESIGN_READY_AFTER_F0 | 无需等待新的 Recovery 研发；它已在 RC3 |
| HP-F2：本地 server、执行准入 detach、事件恢复、身份 | DEPENDS_ON_F1 | 可分包实现，但主副作用文件单一 owner |
| HP-F3：PTY迁移、LSP/DAP/插件生命周期集成 | DEPENDS_ON_F2_CORE_CONTRACT | 与 UI 展示并行，不能提前宣称全过程恢复 |
| HP-F4：Daemon默认接入、旧 Desktop行为回归与退役Embedded产品路径 | DEPENDS_ON_F2_F3_GATES | 验收通过才切换；不保留第二套Runtime |
| TB2 与 Desktop UI 构建 | SEPARATE_ACTIVE_TRACKS | 不因本设计失去当前可运行基线；新语义只在新cohort验收 |
| Remote/mobile/relay/marketplace/热迁移任意进程 | OUT_OF_SCOPE | 无隐藏实施依赖 |

旧 `DECISION_TREE.md` 的 Q12–Q19“待决”字样是历史快照；2026-11-29 ruling 与 RC3 主线交割已推进这些节点。本包不篡改旧证据。新 Frontier 不是把旧任务重排一遍，而是在已稳定底座之上增加 Host 平台分支。

