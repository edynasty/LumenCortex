# Desktop Host 集成基线（Stable Host Contract 迁移前）

> **后续状态（2026-12-02）**：本文是 2026-12-01 的快照。其后 Core HP-P0 已冻结（`HOST_CONTRACT_V1_FREEZE.md`，`hostapi` @ `6a826de`，Schema `hostapi/schema/host-api-v1.json`；v1.1 见 `host-api-v1.1.json`）；HP-P1C 独立验收为 `REVISE_REQUIRED`，整改 `36ed3da` 待复核。当前准入状态以 [HOST_MIGRATION_DEPENDENCY_MATRIX.md](HOST_MIGRATION_DEPENDENCY_MATRIX.md) §1 为准；在 HP-P1C 复核 PASS 前不按契约改绑定。

日期：2026-12-01。状态：`DESKTOP_HOST_INTEGRATION_BASELINE_READY`。分支 `feat/desktop-2.0-host-baseline`（工作树 `wt/desktop-2.0-host-baseline`），自 `feat/desktop-2.0-harness-views` @ `1d0f995` 分出。

本文是 Owner 批准的 Core Host Platform 方案（Core `docs/core-host-platform-20261201`，`docs/reports/host-platform-20261201/`）在 Desktop 侧的**行为基线**：现在 Desktop 怎样调用 Core、页面看到什么、哪些行为是 Embedded Adapter（HP-P1）与 Daemon Client（HP-P2 起）都必须保持的。它不是新的架构研究；架构判断以 Core 设计包为准（`HP-23`：Core 是契约 owner，Desktop 是 UI 行为验收 owner）。迁移清单与等待契约冻结的事项见 [ADAPTER_MIGRATION.md](ADAPTER_MIGRATION.md)。

## 1. 基线版本

| 对象 | 版本 | 说明 |
|---|---|---|
| Desktop 源码 | `1d0f99520f4636d507440b6aca2dff341c5f8b49`（`feat/desktop-2.0-harness-views`） | 包含 workbench `06e59fc` 与 harness `86ef5c3` 的全部提交（`git rev-list` 0 / 104、0 / 95） |
| Core（基线参照） | `wt/core-req-02-host-file-read` `618034763c447570b7d0cf207fa6fd5b04406a8c` | 本分支历次打包验收用的本地 Core（`LC-D15`）；本文全部测试在它上面全绿 |
| Core RC3（对照） | `LumenCortex-Core` main `d0e631d4830ee82b2f1e91bc1367e8b1915928da` | Host Platform 工作的起点；对照结果见 §5 |
| `go.mod` pin | `github.com/edynasty/LumenCortex v0.1.4` | 未改；本地 Core 一律经 `scripts/with-local-core.sh`，退出时还原 `go.mod` / `go.sum` |
| Host Contract | **未冻结** | Core `feat/core-host-contract-v1` 只有未提交的 `hostapi/` 草稿（2026-12-01 13:54–14:01），没有冻结记录和机器可读 Schema；本轮不读它来改绑定 |

## 2. 实际边界（源码事实）

| 层 | 事实 | 证据 |
|---|---|---|
| 页面 → Go | 所有 Wails 调用只经 `frontend/src/lib/bridge.ts`；其余文件不得出现 `window.go` / `window.runtime` | `src/test/architecture.test.ts` "keeps direct Wails globals inside the typed bridge" |
| 绑定面 | `App` 绑定 **191** 个方法（默认构建；`Probe*` 只在 `uiprobe` 构建）；Go 向页面推 5 种事件：`runtime:event`、`hub:event`、`terminal:output`、`terminal:exit`、`menu:command` | [wails-binding-baseline.json](wails-binding-baseline.json) |
| Core 类型泄漏 | 191 个方法中 **127** 个的 JSON 形状直接含 Core 定义的类型；页面经绑定看到 **179** 个 Core 命名类型，其中 **89** 个来自 Core 的 `internal/*` 包（`taskstate` 25、`repository` 9、`verify` 8、`debugger` 7、`mcp` 7、`session` 7、`workflow` 6……）；`internal/backend` 有 109 个指向 Core 的类型别名 | 同上，`coreTypes` 字段 |
| 无类型出口 | `GetWorkflowSummary`、`ApproveWorkflowGate` 返回 `any`；12 个线类型带 `json.RawMessage` / `any` 字段（会话 `metadata` / `usage` / `error`、事件 `data` 等）——它们的形状变化基线看不见，靠行为 fixture 覆盖 | 同上 |
| Go 适配层 | `internal/backend.Runtime` 持有 `*lcx.Engine` 与 `*lcx.RunSupervisor`（`lcx.Open` + `lcx.NewRunSupervisor`，`runtime.go:137-141`）；非测试代码调用 102 个 Engine 方法、10 个 Supervisor 方法，引用 22 个 `lcx.Err*` 与 4 个 `config.Err*` 哨兵错误 | `grep engine\.` / `supervisor\.` / `lcx\.Err` |
| 凭证 | Desktop 用 Core 的 `config.FileCredentialStore` 并把 resolver 注入 `ProviderFactory`（`credentials.go`） | HP-20 待决 |
| PTY | 交互终端由 Desktop 自己的 `terminalManager` 持有（最多 8 个，关窗或切项目全部关闭），不经 Core | `terminal.go`；HP-16 待决 |
| 事件 | `OpenWorkspace` 后 `App` 订阅 Core 运行时事件并逐条 `EventsEmit("runtime:event")`；Hub 流一窗一条，切项目停止 | `app.go`、`app_hub.go`、`app_lifetime_test.go` |
| 页面类型 | `frontend/src/types.ts` 152 个类型手写镜像 Go DTO；`TestWireTypesMatchGoDTOs` 校验字段集合，`TestBridgeDeclaresExactlyTheBoundAppMethods` 校验 `AppAPI` 与绑定一一对应 | `app_test.go` |
| 无调用方 | 14 个绑定没有生产代码调用（`RecentMessages`、`GetRunSnapshot`、`QueryRuntimeEvents`、`SaveExecutionNotebook` 等）；迁移时不需要为它们保留 UI 行为，但删除属于另一项决定 | [frontend-call-map.json](frontend-call-map.json) `callers: []` |

按 Host Contract 的 12 个逻辑域分（Core 设计包 `HOST_CONTRACT_DESIGN.md` §3）：

| 域 | 绑定 | 含 Core 类型 | 去向 |
|---|---:|---:|---|
| workspace（文件、Git、检出、WriteLease、LSP） | 45 | 36 | 40 个走 Host；5 个先原生对话框 / Finder 再调 Host |
| execution（运行、Shell、Eval、Notebook、PTY） | 40 | 26 | 33 Host；2 原生文件框 + Host；5 个 PTY 为 Desktop 资源（HP-16） |
| task（Task State、检查、Hub、Worker 消息） | 17 | 15 | Host |
| debug（Agent 调试、DAP） | 14 | 13 | Host |
| session | 10 | 10 | Host |
| configuration（Provider、凭证、MCP 配置、Eval 配置） | 19 | 6 | Host |
| tools（MCP、Skills） | 10 | 4 | Host |
| agent | 9 | 3 | Host |
| events | 7 | 5 | Host |
| permissions（信任、闸门审批、检查接受、工具禁用、调试授权） | 6 | 3 | Host |
| plugins（插件、会话导入） | 6 | 5 | Host |
| cognitive | 1 | 1 | Host |
| desktop（窗口、菜单、构建信息、本地路径检查、Notebook 文件框） | 7 | 0 | 留在 Desktop |

逐方法的签名、域、去向与 Core 类型在 [wails-binding-baseline.json](wails-binding-baseline.json)；逐方法的前端调用文件在 [frontend-call-map.json](frontend-call-map.json)。

## 3. 可执行基线

### 3.1 绑定面基线（`host_baseline_bindings_test.go`）

`TestHostBaselineWailsBindings` 用反射生成当前绑定面（方法、签名、人工审定的域 / 去向、每个方法 JSON 能到达的 Core 类型、每个命名类型的 JSON 字段与 `omitempty`、自定义序列化），与已审定的 `wails-binding-baseline.json` 比对。以下任一变化都会失败并逐项列出：新增 / 删除 / 改签名的绑定、未分类的新绑定、线类型字段变化、推送事件的载荷变化。反射看不到发送点，所以 `TestHostBaselineEmitSites` 读源码里的每个 `EventsEmit` / 终端 `emit` 调用以及 App 发送包装（`emitTerminal`、`emitHubEvent`、`emitRuntimeEvent`）的每处使用，并与已审定的列表比对：新增事件或从新位置发送都会失败；`internal/backend` 引用 Wails 也会失败。有意的变化用 `-update-host-baseline` 重新生成并在评审里看 diff。

意义：迁移期间页面看到的方法与 JSON 形状不能悄悄改变；Adapter 替换 `backend.Runtime` 之后，同一测试证明页面面不变，或把变化逐项摆出来供评审。

### 3.2 行为 fixtures

全部经 Wails 绑定的 `App` 方法（或 `internal/backend.Runtime`）驱动**真实 Core**：Engine、RunSupervisor、SQLite、Task State、工作流闸门；模型端是进程内脚本化的 OpenAI 兼容端点（不发出任何真实模型请求）。断言页面能观察到的东西：返回值、`App` 推给页面的事件顺序、之后读到的持久状态。

- **INVARIANT**：Embedded Adapter 与 Daemon Client 都必须保持。
- **EMBEDDED_ONLY**：Desktop 自己持有 Engine 时的现状；HP-02（Owner 待决）预计改变它，fixture 把它钉住，改变时必须有意识地改测试。
- **DAEMON**（DT-08，HP-02 A）：Desktop 只走受管外部 Daemon 之后有意改变的行为；原 EMBEDDED_ONLY 行改为此类，fixtures 驱动测试自己的受管 `lcx-go` Daemon。

| ID | 类 | 行为 | 测试 |
|---|---|---|---|
| WS-01 | INVARIANT | 打开项目返回规范路径；`sessions` / `activeRuns` 在线上是 `[]` 不是 `null`；重复打开同一项目幂等 | `TestHostBaseline_WS01_OpenWorkspaceState` |
| SES-01 | INVARIANT | 新建会话 `created` 且被列出；UI 元数据补丁（标题）持久 | `TestHostBaseline_SES01_SessionCreateListReadPatch` |
| SES-02 | INVARIANT | 运行活过绑定调用；页面按序收到 `run.started` → `session.complete` → `run.stopped`；回复在持久历史里，会话 `completed`，无活动运行。回复随 `session.complete` 后重读消息出现，不是文本增量（`M2-L18`） | `TestHostBaseline_SES02_RunEventsAndReply` |
| SES-03 | INVARIANT | 页面的停止（`CancelSubtree`）取消在途模型请求；会话 `interrupted`、原因 `kind: cancelled`；页面按序收到 `session.interrupted` → `run.stopped` | `TestHostBaseline_SES03_CancelInterrupts` |
| SES-04 | INVARIANT | 会话与历史活过 App；新 App 打开同一项目列出它（同状态同回复），`ContinueAgent` 的第二轮回复进入同一历史。两个 App 在同一 OS 进程内；真实进程退出后的恢复见 HB-S08 场景 `TestHBS08_SES04_ResumeAfterAProcessExit` | `TestHostBaseline_SES04_ResumeInANewApp` |
| APR-01 | INVARIANT | 带人工闸门的工作流在任何模型请求之前停在 `waiting_gate`；闸门列为待处理；审批未知闸门、或以另一 Task State revision 的摘要审批（DT-04c 起审批绑定页面所见状态）被拒且不改变任何东西；以页面读到的摘要、`desktop-user` 审批后不再有待处理人工闸门，再次 Start 完成会话（会话卡与收件箱共用的路径，`lib/workflow-gate.ts`） | `internal/backend` `TestHostBaseline_APR01_HumanGateWaitsForApproval` |
| PERM-01 | INVARIANT | 设置里禁用的工具（`SaveToolPermissions`）不被执行：模型请求 `write_file`，文件不出现，运行照常结束。页面只保存列表，不做权限判断 | `TestHostBaseline_PERM01_DisabledToolIsNotRun` |
| PERM-02 | INVARIANT | 只读策略由 Core 执行：`write_file` 被拒、文件不出现；未知策略被拒 | `TestHostBaseline_PERM02_ReadOnlyPolicyRefusesWrites` |
| LIFE-01 | DAEMON（DT-08，HP-02 A；原 EMBEDDED_ONLY） | 切换项目只释放窗口对旧项目的附着；Daemon 保留旧项目的在途运行，回到该项目看到它仍在运行，随后正常完成，没有取消 | `TestHostBaseline_LIFE01_ProjectSwitchKeepsTheRun` |
| LIFE-02 | DAEMON（DT-08，HP-02 A；原 EMBEDDED_ONLY） | 退出 App 只释放其附着，不再弹退出确认（`quit.go` 删除）；下一个 App 打开该项目看到运行仍在 Daemon 中进行，随后正常完成；已关闭的窗口不再收到事件 | `TestHostBaseline_LIFE02_QuitKeepsTheRun` |
| TAB-01 | INVARIANT（前端） | Tab 是视图。Vitest：经 `useWorkspaceCommands` 的命令关闭运行中会话的 Tab、关闭其他、切到 IDE 再切回，不调用任何 bridge 方法。Playwright（整个外壳挂载、桥为替身、终端打开、运行中的会话在前台）：Agents / IDE 来回切换三次零 Core 调用；⌘W 关闭运行中会话的 Tab 之后只允许读取调用（`Get` / `List` / `Read` / `Recent` / `Query` / `Search` / `Inspect` / `Describe`，读下一个 Tab 要显示的内容；以及 `WatchSessionEvents`，把窗口的只读事件观察流移到下一个 Tab，DT-08），停止、删除、中断、重启、释放或写入都失败，终端仍在。停止只能是会话自己的 Stop | `useWorkspaceCommands.test.tsx` "closing and switching tabs sends nothing to Core"；`visual-tests/workspace-modes.spec.ts` "a switch asks nothing of Core…" |

APR-01 与 PERM-01/02 做过红绿核对：把禁用列表换成 `shell`、把策略换成 `workspace` 后两个 PERM 测试失败（文件被写出），还原后通过。

独立审核（`HostBaselineReview`，见 §6）发现的弱断言修复后也做了红绿核对：模型端回复改成无关文本时 SES-02 失败（只看 assistant 行，用户目标不再含回复文本）；第二轮回复与第一轮相同时 SES-04 失败；去掉 `App.shutdown` 里的 `stopEventForwarder()` 时 LIFE-02 失败（事件计数在退出之前取）；`app.go` 多发一个事件时 `TestHostBaselineEmitSites` 失败；Tab 关闭时调用 `CancelSubtree` 时 Playwright 的 TAB-01 步骤失败。

### 3.3 已有、并入基线的回归（不重写）

| 区域 | 已有测试 | 运行在 |
|---|---|---|
| 绑定 / 页面类型一致 | `TestBridgeDeclaresExactlyTheBoundAppMethods`、`TestWireTypesMatchGoDTOs`、`TestDefaultBuildHasNoProbe`、`FrontendCoreErrorMarkersMatchCoreSentinels`、`FrontendCoreLimitsMatchCore` | Go，真实 Core |
| 运行活过调用、取消、Hub 流 | `app_lifetime_test.go`（5）、`hub_test.go`（8）、`tasks_test.go` `CancelSubtreeStopsARunningTask`、`lifecycle_test.go`、`runtime_test.go` `CloseCancelsActiveAgentBeforeClosingEngine` | Go，真实 Core |
| 子 Agent / 任务 | `DelegationGrantProposalStartAndDelivery`、`interactive_test.go`、`worktree_cleanup_test.go` | Go，真实 Core |
| 退出 | `quit_test.go`（只在有在途运行时询问；启动前不阻塞；文案随菜单语言） | Go |
| Provider 设置与凭证 | `config_test.go`、`credentials_test.go`（含 `ProviderRunAndAPINeverLeakTheSecret`）、`reasoning_test.go`、`models_test.go` | Go，真实 Core |
| 信任 | `TrustWorkspace*`、`MCPStartRefusesProjectServerOfUntrustedWorkspace`、`EffectivePromptReportsProjectInstructionsByTrust` | Go，真实 Core |
| LSP / DAP / PTY | `lsp_test.go`、`dap_debugger_test.go`、`dap_debugger_real_test.go`（真实 `lldb-dap`，无则跳过）、`terminal_test.go`、`app_inspector_test.go` | Go |
| 插件 / 导入 | `session_import_test.go`（含 `DisablingImportPluginRemovesItsSource`） | Go，真实 Core |
| 未知状态降级 | `lib/session-phase.test.ts`（未知状态 → `unknown`、原样显示、无警示色）、`timeline-model.test.ts` "writes a type this build does not describe as Core's type name"、`session-status.test.ts`（未知 kind / origin 原样显示） | Vitest |
| Tab 与资源生命周期 | `TabStrip.test.tsx`、`reducer.test.ts`、`ide-reducer.test.ts`、`useWorkspaceCommands.test.tsx`（⌘W、重开、模式切换零 Core 调用） | Vitest |
| 打包应用 | `scripts/ui-probe/scenarios/*`（真实 WebKit、真实 Core、真实输入；结果见 `verification/runs/`） | 打包 `.app` |

### 3.4 运行

```sh
cd wt/desktop-2.0-host-baseline
LCX_CORE_SOURCE=../core-req-02-host-file-read scripts/with-local-core.sh go test -count=1 -run 'TestHostBaseline' . ./internal/backend
LCX_CORE_SOURCE=../core-req-02-host-file-read scripts/with-local-core.sh go test -count=1 ./...
(cd frontend && npx tsc --noEmit && npx vitest run)
node scripts/host-baseline/frontend-call-map.mjs   # 重新生成调用映射
```

## 4. 本基线不证明什么

- HP-P1 时不证明任何 Daemon 能力（Daemon 列一律 NOT_RUN）；DT-08 起 fixtures 经 Host Client 驱动测试自己的受管 `lcx-go` Daemon（每个 `TestMain` 从固定的 Core 模块构建，不静默跳过），但仍只证明本机单 Daemon，不证明多机或远程。
- 前端 Vitest 用替身 bridge，只证明页面行为（例如关 Tab 不调用 Core），**不是** Core 集成验收；Core 集成由 Go fixtures（真实 Core）与打包探针承担。
- 脚本化模型端不证明真实 Provider 的流式、重试与计费。
- `EMBEDDED_ONLY` 行不是目标行为，只是现状；DT-08 之后已无 EMBEDDED_ONLY 行（LIFE-01/02 改为 DAEMON）。
- §2 现状表是 HP-P1 基线时刻的快照（Embedded Adapter）；DT-08 之后 `internal/backend.Runtime` 不再持有 Engine / RunSupervisor，绑定的现行 Core 调用以 [direct-allowlist.json](direct-allowlist.json)（`coreCalls` 全空、无 `transitionCalls`）与 [wails-binding-baseline.json](wails-binding-baseline.json) 为准。

## 5. 对照：同一 Desktop 源码换到 RC3

在 Core RC3 `d0e631d` 上跑同一套测试（`LCX_CORE_SOURCE=../../LumenCortex-Core`）：

- **构建通过，新增行为 fixtures 全部通过**（WS / SES / APR / PERM / LIFE / TAB）。
- **绑定面基线失败，且 Desktop 源码一行没改**：6 个 Core 类型新增进页面的 JSON、7 个改了形状（`taskstate.TaskBounds` / `TaskMark`、`workflow.Gate` 改为自定义序列化、`EffectivePromptResult`、`HubSpend`、`SessionRuntime`、`TaskStateInfo`），波及 15 个绑定（`GetTaskState`、`GetHubView`、`ControlHub`、`GetSessionRuntime`、`GetEffectivePrompt` 等）。`workflow.Gate` 的变化经 `GetWorkflowSummary` 的 `any` 出口，基线本身看不见。这正是 Stable Host Contract 要解决的问题：Core 内部类型的变化直接改变 UI 收到的 JSON。
- **既有 4 个测试失败**（基线参照 Core 上全绿）：`TestSchemaIdentityWithCore`（Desktop 的 `docs/lumencortex.schema.json` 与 RC3 不同）、`TestContinueAgentAfterCancelledToolLeavesPairedTranscript`（取消后续聊的消息角色序列变化）、`TestDelegationGrantProposalStartAndDelivery`（任务结果为空）、`TestBorrowerAndDependentsThroughDesktop`（"child execution requires its original launch authority and limits"）。它们是 Desktop 迁到 RC3 / Host Contract 时的第一批具体工作，记入 [ADAPTER_MIGRATION.md](ADAPTER_MIGRATION.md) §4；本轮不改，因为 Core pin 的选择与 Embedded Adapter 都等契约冻结。

## 6. 独立审核

`HostBaselineReview`（reviewer，`local-anthropic/combo/claude-opus-5-5:high`，只读）审核 `1d0f995..0eb6eed`：视图贡献表重构 PASS（逐项比对顺序、图标、无障碍名、`data-ide-view`、Tab 标题、命令面板 id 与提示，无可见变化）；绑定基线确实在真实漂移时失败。发现 8 项，审核者只读、不能改文件，由实现者在同一分支修复：

| ID | 级别 | 问题 | 处理 |
|---|---|---|---|
| HBR-01 | P2 | SES-02 的回复断言被用户目标文本满足 | 只看 assistant 行；目标改为不含回复文本 |
| HBR-02 | P2 | LIFE-02 "关闭的窗口不再收到事件" 在退出之后才计数，不会失败 | 退出前（事件静止后）计数 |
| HBR-03 | P2 | TAB-01 只走 reducer，未挂载会在卸载时回收资源的组件 | Vitest 改走 hook 的命令；整个外壳挂载的 Playwright 场景加入 ⌘W 关闭运行中会话的 Tab |
| HBR-04 | P3 | SES-04 两轮回复相同，第二轮丢失也通过 | 两轮回复不同，逐一断言 |
| HBR-05 | P3 | 推送事件是手写列表，新增发送点不会失败 | `TestHostBaselineEmitSites` 读源码比对 |
| HBR-06 | P3 | 未隔离 `XDG_STATE_HOME`，Core 的工作区数据库可能写到真实目录 | 基线与既有测试辅助函数（`isolateEnv`、`useConfigDir`、`isolatedApp`）都设到临时目录 |
| HBR-07 | P3 | M-11 漏了 `ResolveThread` 的写死 actor | 补入 |
| HBR-08 | P3 | 位置与计数含测试文件或遗漏文件 | 改为非测试代码的计数，补全 M-02 / M-03 文件 |
| HBR-09 | P3 | （复核发现）经 `a.emitTerminal` 等包装新增的发送不被 `TestHostBaselineEmitSites` 发现 | 包装的每处使用也记入发送点；`startup` 里加 `a.emitTerminal("app:ready", nil)` 时失败 |
| HBR-10 | P3 | （复核发现）Playwright TAB-01 的拒绝名单漏了 `Interrupt*` / `Restart*` | 改为只读允许名单；Tab 关闭时调用 `interruptExecutionNotebook` 时失败 |

HBR-01…08 的修复由未参与修复的 `HostBaselineFixVerify`（reviewer，同模型）复核：8 项全部 VERIFIED，每个加强的断言在审核所用的变异上失败，LIFE-02 在 `-count=10`、`-race -count=10`、`-cpu 1 -count=10` 下稳定，`go test ./...` 通过。复核另发现 HBR-09、HBR-10（P3），由实现者修复并做红绿核对，再交同一复核者确认。
