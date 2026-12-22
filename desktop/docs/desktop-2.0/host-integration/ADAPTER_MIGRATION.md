# Host Contract 接入映射与 Adapter 迁移清单

> **后续状态（2026-12-02）**：本文是 2026-12-01 的快照。其后 Core HP-P0 已冻结（`HOST_CONTRACT_V1_FREEZE.md`，`hostapi` @ `6a826de`，Schema `hostapi/schema/host-api-v1.json`；v1.1 见 `host-api-v1.1.json`）；HP-P1C 独立验收为 `REVISE_REQUIRED`，整改 `36ed3da` 待复核。当前准入状态以 [HOST_MIGRATION_DEPENDENCY_MATRIX.md](HOST_MIGRATION_DEPENDENCY_MATRIX.md) §1 为准；在 HP-P1C 复核 PASS 前不按契约改绑定。

日期：2026-12-01。前提与基线见 [BASELINE.md](BASELINE.md)。Core 侧权威：Core 仓库 `docs/core-host-platform-20261201` 分支的 `docs/reports/host-platform-20261201/`（下称"设计包"；`HOST_CONTRACT_DESIGN.md`、`CORE_2_0_INTEGRATION_PLAN.md`、`DESIGN_DECISION_REGISTER.md`）。

## 1. 约束（本轮与之后）

- Core 是 Host Contract 的唯一权威（HP-23）。Desktop **不**定义公共 Host DTO、不复制 Core 业务 Service、不把权限判断搬到前端、不直接访问 Core 数据库、不为适配改 Core。
- HP-P0 冻结记录与机器可读 Schema 出现之前，绑定与适配层不按草稿改动。截至本文，Core `feat/core-host-contract-v1` 只有未提交的 `hostapi/` 草稿，**未冻结**。
- 迁移接缝是现有的单一入口：页面 → `lib/bridge.ts` → Wails `App` → `internal/backend.Runtime` → Core。Embedded Adapter 先替换 `backend.Runtime` 的内部（经 Core Facade 而不是 `*lcx.Engine` / `*lcx.RunSupervisor`），`App` 绑定与页面类型先不动；页面类型改成契约 DTO 是随后一次有意的基线更新（`-update-host-baseline`，评审看 diff）。
- 判定迁移完成的不是"编译通过"，而是 [BASELINE.md](BASELINE.md) §3 的 fixtures 在新 Adapter 上按原样通过（`EMBEDDED_ONLY` 行按 HP-02 的裁决有意改写）。

## 2. 依赖 Core 内部实现的位置

`internal/backend` 共 26 个非测试文件引用 Core 包（另有根包 `version.go`）；下表按依赖种类列出位置、目标域与冻结后的动作。

| # | 依赖 | 位置 | 契约域 | 冻结后的动作 | 依赖的裁决 |
|---|---|---|---|---|---|
| M-01 | 打开并持有 Engine：`lcx.Open(Options{Workspace, ProviderFactory, Eval, Debug})`、切项目时关闭旧 Engine | `runtime.go:118-180`（`OpenWorkspace`、`Close`） | Workspace（open / release / close） | 换成 Host 的 open / attach；切项目变为释放视图而非关 Engine（取决于 HP-02） | HP-02、HP-14、HP-24 |
| M-02 | 持有 `RunSupervisor`（10 个方法）：`Start`、`CancelSubtree`、`Active`、`Runs`、`Command`、`View`、`SubagentTree`、`GetWorkerTree`、`StartProposedTask`、`Close` | `runtime.go`、`tasks.go`、`subagents.go`、`hub.go`、`runtime_events.go`、`runtime_uiprobe.go` | Execution、Agent、Task | 调契约的 start / cancel / read 与 Hub 命令；admission receipt 之后运行归宿主 | HP-02、HP-12 |
| M-03 | 非测试代码直调 102 个 `Engine` 方法 | `runtime.go`（25 处：会话、消息、工作流、事件）、`execution_notebooks.go`、`worktree.go`、`mcp.go`、`taskstate.go`、`files.go`、`session_import.go`、`lsp.go`、`skills.go`、`runtime_events.go`、`checks.go`、`context.go`、`hub_events.go`、`prompt.go`、`subagents.go`；`editing.go`、`eval*.go`、`dap_debugger.go`、`agent_debugger.go`、`context_evidence.go` 经 `lcx` 类型与宿主选项依赖 Core | 按 [wails-binding-baseline.json](wails-binding-baseline.json) 的 `domain` | 逐域换成契约方法；契约标 `NOT_SUPPORTED` 的能力保持禁用，不由 Desktop 旁路 | HP-05 |
| M-04 | 109 个 Core 类型别名；页面经绑定看到 179 个 Core 类型（89 个 `internal/*`） | `internal/backend/*.go`；`frontend/src/types.ts` 手写镜像 | 全部 | 别名换成契约 DTO；`types.ts` 同步改，`TestWireTypesMatchGoDTOs` 与绑定基线一起更新 | HP-05、HP-06 |
| M-05 | 非测试代码引用 22 个 `lcx.Err*` 与 4 个 `config.Err*` 哨兵错误（`errors.Is`）；前端按错误文本标记判断（`lib/core-errors.json`、`error-presentation.ts`） | `internal/backend/*.go`、`frontend/src/lib/core-errors.*`、`error-presentation.ts` | 稳定错误语义 | 改按契约错误码与 retry 语义；不再匹配消息文本 | HP-09 |
| M-06 | 运行时事件：`SubscribeRuntimeEvents`、`ResumeRuntimeEvents`、Hub 事件流（游标、补洞） | `runtime_events.go`、`hub_events.go`、`app.go`（`runtime:event` 转发）、`app_hub.go` | Events | 换成契约订阅 / 续传 / resync；页面事件名可保持，`data` 形状跟随契约 | HP-08、HP-10、HP-11 |
| M-07 | 凭证：`config.FileCredentialStore` + resolver 注入 `ProviderFactory` | `credentials.go`、`runtime.go` | Configuration（只写 / 删 / 状态，不读回） | 交给宿主；Desktop 只保留设置界面 | HP-20 |
| M-08 | 直接读写配置文件与 Schema：`config` 包的目录、作用域、摘要冲突；`docs.ConfigSchema` | `config.go`、`agents.go`、`credentials.go` | Configuration | 改为有效配置投影 + 版本化 patch；`docs/lumencortex.schema.json` 的同步改由契约给出 | HP-05、HP-15 |
| M-09 | Eval 宿主选项（`evalapi` / `evalruntime`，宿主显式 opt-in） | `eval.go`、`eval_kernels.go`、`context_evidence.go` | Execution capability | 改为能力发现；opt-in 归宿主配置 | HP-05 |
| M-10 | DAP 宿主选项与发现、调试授权 | `dap_debugger.go`、`agent_debugger.go` | Debug | 换成契约的 grant / epoch；UI 断开不等于批准或继续 | HP-17 |
| M-11 | 决定者由 Desktop 写死：`ApproveWorkflowGate(..., "desktop-user")`、`ResolveThread(..., "desktop-user")`、`AcceptCheck(..., "desktop-user")` | `app.go:321`、`app.go:346`、`app.go:366` | Permissions | 删除客户端传入的 actor，由宿主从可信 principal 派生（设计包 §4 不允许客户端伪造 `ApprovedBy`） | HP-13 |
| M-12 | 无类型出口：`GetWorkflowSummary`、`ApproveWorkflowGate` 返回 `any` | `app.go`、`runtime.go:478-496` | Task / Permissions | 换成契约的类型化结果；页面 `WorkflowSummary` 改为契约 DTO | HP-05 |
| M-13 | 交互 PTY 由 Desktop 持有 | `terminal.go`、`app_inspector.go` | Execution（PTY） | HP-16 裁决前不动；若迁入宿主，`terminal:*` 事件改为契约流 | HP-16 |
| M-14 | 插件启用与导入源：`SetPluginEnabled`、导入插件的 source | `runtime.go`、`session_import.go`；页面 `lib/plugins.ts`、`Rail.tsx` 的插件入口 | Plugins | 启用状态只在 Core；声明式贡献等 HP-21 的 schema | HP-15、HP-21 |
| M-15 | 退出与资源回收：`App.shutdown` 依次停事件转发、Hub 流、关全部 PTY、`backend.Close()`（取消运行再关 Engine）；退出前按 `countActiveRuns` 询问 | `app.go:60-67`、`quit.go` | Workspace / Execution 生命周期 | Daemon 下关窗只释放 attachment；"退出会停止运行"的提示随 HP-02 改写 | HP-02、HP-19 |

留在 Desktop、不迁移：窗口、菜单、标题栏双击、原生文件框与 Finder（`target: desktop` / `desktop+host` 的原生部分）、构建信息、最近项目的路径存在性检查、页面的布局 / Tab / 模式 / 主题等展示偏好。

## 3. 前端调用边界

- 所有调用经 `lib/bridge.ts`；逐方法的调用文件见 [frontend-call-map.json](frontend-call-map.json)（`scripts/host-baseline/frontend-call-map.mjs` 生成）。迁移改的是 bridge 之下；组件层只在 DTO 字段改名时随之改。
- 运行时事件的消费者：`useRuntimeEvents`、`useTimelineEvents`、`useWorkspaceFile`、`useDebugConsole`、`usePausedAgents`、`useProgramDebug`、`EditingPanel`；Hub 流只有 `useHubStream`。它们按 `event.type` 分支（`run.*`、`session.*`、`tool.*`、`workflow.*`、`lsp.*`、`debug.*`、`subagent.*` 等约 50 种），未知类型按 Core 的类型名原样显示（`timeline-model.test.ts`）。HP-08 / HP-10 冻结后需要逐一核对哪些是 required 事件。
- 权限：页面只提交用户的决定（审批闸门、接受检查、保存工具禁用列表、信任工作区、调试授权），判定全在 Core（PERM-01 / PERM-02 / APR-01 证明）。迁移后保持。

## 4. 已知差异（迁移的第一批具体工作）

| ID | 差异 | 证据 | 处理 |
|---|---|---|---|
| HB-RC3-01 | 同一 Desktop 源码在 RC3 上 15 个绑定的 JSON 形状改变（6 个新增 Core 类型、7 个改形状） | [BASELINE.md](BASELINE.md) §5 | 不在 Desktop 吸收；等契约 DTO 隔离 |
| HB-RC3-02 | `TestSchemaIdentityWithCore`：Desktop 的配置 Schema 与 RC3 不同 | 同上 | Core pin 切到 RC3 / 契约版本时同步 |
| HB-RC3-03 | `TestContinueAgentAfterCancelledToolLeavesPairedTranscript`：RC3 取消工具后续聊的消息角色序列为 `user assistant tool user user assistant`，测试期望 `user,assistant,tool,user,assistant` | 同上 | 迁移时确认 RC3 的序列是否为 Core 有意行为，再改断言或报 Core |
| HB-RC3-04 | `TestDelegationGrantProposalStartAndDelivery`：RC3 上任务结果为空 | 同上 | 同上；涉及 Task 域交付语义 |
| HB-RC3-05 | `TestBorrowerAndDependentsThroughDesktop`：RC3 报 "child execution requires its original launch authority and limits" | 同上 | Desktop 经 `StartProposedTask` 启子执行的方式需按 RC3 授权语义调整，属 Execution / Agent 域 |
| HB-UNK-01 | 未知会话状态的阶段是 `unknown`、原样显示、无警示色，但归入"已结束"文件夹（模块 2 DESIGN §2，已冻结）；设计包 §6 要求新增状态"不可当 success / idle" | `lib/session-phase.ts`、`session-phase.test.ts` | 不改冻结的产品决定；HP-08 冻结后由设计负责人决定是否另设"未知"归类 |
| HB-STREAM-01 | 运行中回复不逐段出现（`M2-L18`，Core 不发文本增量） | SES-02 | 等契约的事件可靠性分类（HP-10）给出增量通道 |

## 5. 必须等 HP-P0 冻结后才能做的事

1. 依冻结的方法目录与 Schema 实现 Embedded Adapter（M-01 至 M-12），让 [BASELINE.md](BASELINE.md) 的 INVARIANT fixtures 在 Adapter 上原样通过。
2. 把 `types.ts` 与绑定 DTO 换成契约 DTO，重新生成并评审 `wails-binding-baseline.json`。
3. 错误处理改按契约错误码（M-05），删除按消息文本的匹配。
4. 审批 / 解决 / 接受的 actor 改为宿主派生（M-11，三处）。
5. 事件订阅 / 续传 / resync 换成契约语义，核对 required 事件（M-06）。
6. 按 HP-02 的裁决改写 LIFE-01 / LIFE-02（Daemon 下切项目与退出不停止运行）以及退出确认文案。
7. HP-16（PTY）、HP-17（LSP / DAP）、HP-20（凭证）、HP-21（插件贡献）各自裁决后分别迁移 M-13、M-10、M-07、M-14。
8. Core pin 改到契约所在的 Core 版本，处理 §4 的 HB-RC3-02 至 05。
9. Daemon Client（HP-P2 起）：本轮明确不做；它出现后在同一组 fixtures 上加一列。
