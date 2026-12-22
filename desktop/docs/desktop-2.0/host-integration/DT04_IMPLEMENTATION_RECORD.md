# DT-04 实施记录：Embedded Host Adapter 与 HB-S08 消费者联调

日期：2026-12-02。分支 `feat/desktop-2.0-dt04-host-integration`（工作树 `wt/desktop-2.0-dt04-host-integration`），自 `3daabe3` 分出。Core 只读参照：§1–§4.14 为 `wt/core-hp-p1c-consumer-1ef291d`（detached `1ef291d`）；§4.15 起为已接受的 Core 消费者候选 `wt/core-hb-s08-consumer-9ccc200`（detached `9ccc20075de0f07d472e2d250348a4cb66df616c`，Tree `e593758203bd14fa50c567178dd4fd956f8f8f9b`，干净）。`go.mod` 仍为 `v0.1.4`，经 `scripts/with-local-core.sh` 临时 replace，不提交 pin。实现者：Opus（实施与工程自验）；本文不含任何独立 PASS。

## 1. DT-04.0 准入（四项）

证据目录（工作区根，不在 Git 中）：`bench/evidence/desktop-hb-s08-dt04-1ef291d-20261202/`；下文 `logs/…` 与 `CONSUMER_DEPENDENCY_BINDING.json` 均指该目录内文件。

| 项 | 实测 | 结论 |
|---|---|---|
| 精确 Core 依赖 | 裁决 `HP_P1C_INDEPENDENT_ACCEPTANCE_PASS`（`bench/evidence/host-contract-p1c-accepted-handoff-1ef291d-20261202/HP_P1C_ACCEPTANCE_RULING.md`）；Commit `1ef291d1769388d681e8e3e46caacfe01aca2d6b`，Tree `b034917ec7170929db94b911f6a8e4bbb4811877`；`ACCEPTED_CONTRACT_SOURCE_SHA256SUMS` 135/135、目录 `SHA256SUMS` 4/4 与检出一致；`git status --porcelain` 为空。构建经 `scripts/with-local-core.sh`：`go list -m -json github.com/edynasty/LumenCortex` 的 `Replace.Dir` 就是该检出，`host` / `hostclient` / `runtime` 包目录均解析到同一路径（`CONSUMER_DEPENDENCY_BINDING.json`）。Go `go1.26.5 darwin/arm64`，Core `go.mod` 声明 `go 1.23.0` | PASS |
| Binding 与契约覆盖 | 按当前源码重新生成：Wails 绑定 191 个（`target`：host 172、desktop 7、desktop+host 7、desktop-resource 5）；Host API v1.0 25 方法 + v1.1 18 方法。两者不换算：迁移覆盖逐绑定登记于机器可读 `direct-allowlist.json`（§3） | PASS（数字与历史基线一致，不强行维持） |
| D4-1 调试启动意图 | `withRunDebug`（`frontend/src/lib/agent-pause-points.ts:185`）只在有断点或“下一轮开始即暂停”时给 `AgentConfig` 加 `debug`；Go `AgentConfig.Debug *lcx.AgentDebugOptions` 原样进入 `AgentOptions.Debug`；HP-P1C `StartIntentRequest` 没有调试字段（C2 明确排除）。调用前可确定性区分 → **方案 I**（`DT-D17`） | 方案 I |
| `HB-RC3-03` 产品签核 | Owner 在本任务中授权：保留真实 runtime notice 与顺序、区分用户消息与运行记录、按系统记录显示（`DT-D16`） | 已登记 |

## 2. DT-04a：Core 参照切换与 HB-RC3-01～05

| ID | 原行为（`5721539` + Core `6180347`） | `1ef291d` 实测 | Desktop 处理 | 证据 |
|---|---|---|---|---|
| `HB-RC3-01` | 绑定基线 `history/wails-binding-baseline-desktop5721539-core6180347.json`（原样保存，SHA256 `e1bef113…`） | 19 个绑定可达的 Core 类型变化：新增 `config.Budget`、`taskstate.ChildEffortInputs`、`agent.PromptProjection`、`protocol.InputUsage`/`TokenBucket`、`runtime.AcceptanceTarget`；`TaskBounds` 加 deadline/budget/childEffort，`TaskMark` 加 notification/generation/attempts/ACK/disposition，`TaskStateInfo` 加 `notifications`，`CheckInfo` 加 `specDigest/approved/acceptance/refused`，`ChecksInfo` 加 epoch/revision，`ActiveRun` 加 `runId`，`SessionRuntime` 加 `provisioning`，`HubSpend` 加 `inputUsage`，`workflow.Gate` 改为 Core 自定义 JSON。全部为**新增字段或 Core 自定义序列化**，没有删除页面读取的字段 | 新基线写回 `wails-binding-baseline.json`（SHA256 `83fb2ee1…`）；页面类型不复制这些 Core 内部结构；新增字段由页面忽略，类型化读取改走 HP-P1C DTO（DT-04c） | `TestHostBaselineWailsBindings`；`logs/03-dt04a-pinned-go-test.log` |
| `HB-RC3-02` | `docs/lumencortex.schema.json` 与 Core 不同 | Core canonical `docs/lumencortex.schema.json` | 字节复制（`cmp` 一致），不手工维护第二份；`TestSchemaIdentityWithCore` 保留 | 同上 |
| `HB-RC3-03` | 取消工具后续聊：`user assistant tool user assistant` | `user assistant tool user user(origin=runtime_notice) assistant`；notice 是 Core 的恢复证据，在用户后续输入之后 | 测试改为逐行断言角色与 `origin`；页面按 `origin=runtime_notice` 显示“运行时记录”（`lib/runtime-notice.ts`），不按正文前缀猜测 | `TestContinueAgentAfterCancelledToolLeavesPairedTranscript` |
| `HB-RC3-04` | 任务结果只认 `origin=task_result` | 首次投递是 `origin=runtime_notice` + 正文首行 `protocol.TaskResultHeader`，重投为 `task_result`；结果未丢 | Go 测试与页面 `taskResultOf` 同时接受两种来源，但 runtime notice 必须带 header；其他 runtime notice 不当作结果。读取不 ACK | `TestDelegationGrantProposalStartAndDelivery`；`execution-tasks.test.ts` |
| `HB-RC3-05` | 经 Desktop 直接 `StartAgent` 子会话可启动 | Core 对缺少原始 launch authority 的子执行直接 Start fail-closed（`ErrChildLaunchContract`） | 测试保留为负例：拒绝、无新 Run、无新消息行；borrower/dependents 语义（借用者阻止 owner 清理、结束后可删）不变。子任务完整控制归 HP-P3 | `TestBorrowerAndDependentsThroughDesktop` |

DT-04a 首轮在 `1ef291d` 上运行完整 Go 测试的失败与修正过程保留在 `logs/02-dt04a-post-go-test.log`（首轮 `HB-RC3-03` 断言写错位置而失败）与 `logs/03-dt04a-pinned-go-test.log`（修正后全绿）。

## 3. DT-04b：Host Adapter 与首批八个绑定

### 3.1 接缝（`internal/backend/host_adapter.go`）

- `OpenWorkspace` 在打开唯一 Engine 与 RunSupervisor 之后，用**同一对象**构造 `host.NewEmbedded`（Core 自身校验 `Supervisor.OwnsEngine(Engine)`），再以 `hostclient.Dial` 握手。没有第二个 Engine / Supervisor / Runtime；`Runtime.host` 与 engine / supervisor 在同一把锁下一起换上、一起清空。
- 关闭顺序：Host 先停止准入（`Embedded.Close`，之后的调用得 `SERVER_DRAINING`），再关 Supervisor，再关 Engine；切换项目与 `Close` 相同。
- Principal `desktop-user`（与原直连审批记录的 actor 相同）；Grants `nil`（受信进程内宿主，全部已支持能力）；`IntentAuthority{full, isolated}`（Desktop 用户现在可选的上限，Core 仍按 agent 收紧）。
- 能力：调用前按握手判 `supported` / `available`，不满足即 `NOT_SUPPORTED`；`permitted` 每次由 Host 当场判定，不缓存。
- 错误：Host 的 `*hostapi.Error` 原样返回（Wails 文本为 `CODE: message`）；Core 原始错误文本不再经已迁移绑定外泄。
- 零回落：已迁移绑定的代码路径不含对 Engine 的直接调用（`host_allowlist_test.go` 以类型检查的调用图证明，见 §3.3）。

### 3.2 八个绑定的处置

逐字段比对 HP-P1C DTO 与页面实际读取（`frontend/src` 源码）后：

| 绑定 | 处置 | 依据 |
|---|---|---|
| `CreateSession` | **MIGRATED_HOST**：`sessions.create` | 新会话无 metadata / usage / error / provider / model；`SessionView` 覆盖其全部字段。Core 存 `metadata` 为 `{}`，Host 路径省略，页面两者同读为"无 metadata"（`session-ui.ts`） |
| `ReadWorkspaceFile` | **MIGRATED_HOST**：`files.read` | `FileView` 与 `WorkspaceFile` 字段一一对应（path / revision / size / binary / content / bom / eol）。码映射：`NOT_FOUND`→不存在；`INVALID_ARGUMENT`→非普通文件；`PAYLOAD_TOO_LARGE`→过大；`PERMISSION_DENIED`→通用拒绝 `refused`（受保护路径、越出检出与未授权能力不区分；见 §4.9） |
| `ListSessions`、`GetSession` | **BLOCKED**（`DT04-CR-01`） | 迁移会丢失模型、运行时徽标、委托、错误原因、用量 |
| `UpdateSessionUI` | **BLOCKED**（`DT04-CR-02`） | 请求无 `delegation`，响应缺字段 |
| `GetSubagentTree` | **BLOCKED**（`DT04-CR-03`） | 节点无 mode / runtime / delivery / review / usage |
| `Plugins` | **BLOCKED**（`DT04-CR-04`） | 无 `importSource`（会话导入入口失效）与错误 / 状态字段 |
| `SessionReadWorkspaceFile` | **BLOCKED**（`DT04-CR-05`） | `ErrWorktreeMissing` 落为 `INTERNAL`，"工作树已删除"状态会丢 |

BLOCKED 绑定保持原 Embedded 直连、行为不变，不做部分迁移，不在 Desktop 侧补造字段（缺口登记于 `CORE_REQUIREMENTS_REGISTER.md` §3.1）。

**行为差异（已接受、已记录）**：越出检出目录的路径（`../x`、指向外部的符号链接）原先是错误，现在与受保护路径同为"受保护的路径"：Host 对 `ErrProtectedPath` / `ErrPathEscape` 同码 `PERMISSION_DENIED` 且不区分（`DT04-CR-06`）。说明文案改为覆盖两类（`ideFileProtectedBody`）。**过渡调用**：过大文件的大小曾在 Host 答复 `PAYLOAD_TOO_LARGE` 之后读 `Engine.ListDir`（`DT04-CR-07`）；按 2026-12-02 Core 裁决已移除，见 §4.9。

### 3.3 directAllowlist（`direct-allowlist.json`）

`host_allowlist_test.go` 用 `go list -export` 的导出数据对 `main` 与 `internal/backend` 做类型检查，从每个 `*App` 导出方法沿 Desktop 内部静态调用传递求出：Core 直接调用（`hostapi` / `hostclient` 之外的 Core 包）与 Host 调用。与 JSON 逐项比较；`MIGRATED_HOST` 须有 Host 调用，且任何 Core 直接调用都须有登记理由；`DESKTOP_ONLY` 不得调用 Core；新增未登记的直连调用即失败。191 个绑定的分类：

| 分类 | 数 | 说明 |
|---|---|---|
| `MIGRATED_HOST` | 2 | `CreateSession`、`ReadWorkspaceFile` |
| `BLOCKED` | 6 | 上表，Core 投影缺口 |
| `EMBEDDED_TRANSITION` | 17 | 15 个由 HP-P1C 覆盖、待 `DT-04c` 迁移；`OpenWorkspace` / `PickWorkspace` 为生命周期 owner（HP-P2 Daemon client 退役） |
| `DEFERRED_P2` | 23 | 配置、凭据、目录、信任写入 |
| `DEFERRED_P3` | 55 | 任务编辑、子任务 / Hub、Git、工作树、文件搜索、上下文、认知投影 |
| `DEFERRED_P4` | 67 | 调试、DAP、PTY、Notebook / Eval、MCP、LSP、插件生命周期与导入 |
| `DESKTOP_ONLY` | 7 | 窗口、菜单、对话框、本地检查 |
| `UNUSED` | 14 | 已绑定、无产品调用方（`frontend-call-map.json`） |

`P4_DEFERRED_DEBUG_START` 是 `StartAgent` / `ContinueAgent` 内的调用路径而非整个绑定：两者在 `DT-04c` 之前整体为 `EMBEDDED_TRANSITION`，precondition 写明 `DT-D17` 的分流规则。本构建没有 Daemon profile；JSON 注明 Daemon profile 必须关闭所有 `coreCalls` 非空的入口。

### 3.4 DT-04b 测试（实现者自验，非独立 PASS）

| 测试 | 证明 |
|---|---|
| `TestHostCreateSessionIsTheEnginesSession` | Host 创建的会话就是 Runtime 自己 Engine 里的行；返回值与 Engine 读回逐字段一致；空 goal 为 `INVALID_ARGUMENT` |
| `TestHostRevokedGrantRefusesWithoutFallback` | `SetGrants([])` 后创建与读文件均得 `PERMISSION_DENIED`，Engine 无新会话；读文件是错误而非"受保护"；恢复 grant 后恢复 |
| `TestHostUnsupportedCapabilityIsRefused` | 未实现能力（`daemon.detach.v1`）调用前即 `NOT_SUPPORTED` |
| `TestHostAdapterFollowsTheWorkspace` | 切换项目得到新 Host / 新 workspace 身份；旧 Host 得 `SERVER_DRAINING`；`Close` 后无 Host、调用得 `ErrNoWorkspace` |
| `TestHostReadFileRevisionAndSymlinks` | 同字节同 revision、改字节换 revision；目录内符号链接可读，越界符号链接为"受保护"且无内容 |
| `TestReadWorkspaceFileReturnsTheFileOrCoresReason`（改） | 原有理由分类经 Host 保持；越界路径改为"受保护"（见上） |
| `TestHostBaseline_*`（未改） | WS-01、SES-01（经 App 创建会话，现走 Host）等基线行为保持 |
| `TestHostDirectAllowlist` | §3.3 |

命令（均经 `LCX_CORE_SOURCE=../core-hp-p1c-consumer-1ef291d scripts/with-local-core.sh`）：`go vet ./... && go build ./... && go test ./... -count=1` 通过（`logs/04-dt04b-go-test.log`）；`go test -race` 覆盖上述 Host 测试与 Host Baseline / allowlist 通过（`logs/05-dt04b-race.log`）；`frontend: tsc --noEmit` 通过。

### 3.5 DT-04b 之后

见 §4（DT-04c）。

## 4. DT-04c：工具策略、Stop 与启动意图

### 4.1 工具策略：`GetToolPermissions` / `SaveToolPermissions` → MIGRATED_HOST

- `tools.policy.get` / `tools.policy.update`。Core 是唯一写者：首次保存把旧 Desktop 文件 `.lumencortex/tool-permissions.json` 导入 Core 的记录，Desktop 不再读写该文件（`tool_permissions.go` 的文件读写、校验、大小限制全部删除，由 Core 负责）。
- 线上形状：`ToolPermissions` 增加 `revision`（CAS 令牌）与 `legacyChanged`（Binding 基线已按审阅更新）。
- `startAgent` 不再把策略并入运行的 denylist：Core 在每次 Start 自己读取并合并策略（`runtime/agent.go` `ToolPolicy` → `sortedUnion`），且在旧文件导入后被改动时拒绝启动（`ErrToolPolicySourceChanged`）。直连 Start 与 Host 由此对同一份策略生效，不存在 Desktop 侧的第二份。
- 面板：保存携带上次读取的 revision；被 Core 拒绝（策略已被他处修改，或未知失败）时显示错误、保留草稿并重新读取策略，再次保存即是基于新 revision 的明确覆盖。`legacyChanged` 时显示原因（`permissionsLegacyChanged`）。
- **行为差异（已接受）**：Core 规范化工具 id，`shell`（ADR-0019 之前的命令工具名）存为 `bash`。面板的内置项随之改为 `bash`；否则禁用 `shell` 后面板会显示 `shell` 仍启用、另有未知的 `bash` 已禁用。旧文件中的 `shell` 读出即为 `bash`。

### 4.2 Stop：`CancelSubtree` → MIGRATED_HOST

- `execution.previewStopSubtree`，只对 state 为 `active_here` 的目标调用 `execution.stopSubtree`。**更正（§4.14）**：原文"页面契约（返回已停止的 id）不变"不准确——`requested` 只是 Core 接受了停止请求，不是已停止的确认；原返回值也丢弃了 `truncated`、`foreign_or_unobserved`、`stale` / `not_admitted` / `not_selected` 与未知取值。§4.14 起改为返回按状态分类的 `StopOutcome`。
- Host 遍历持久化关系 `subagent` 与 `execution`，即直连遍历经 `parentID` 到达的同一批子运行（任务子会话测试 `TestCancelSubtreeStopsARunningTask` 原样通过）。Core 有意只停止预览中的精确代次，不追随预览后新准入的子运行；预览分页上限 200，远高于 Core 并发 Agent 上限（默认 4）。
- **行为差异（已接受）**：对不存在的会话，原先返回空列表，现在原样返回 Host 的 `NOT_FOUND`。
- state 取值未进入 `hostapi`（`DT04-CR-08`），引用 `runtime.HostStop*` 导出常量。

### 4.3 启动意图：`StartAgent` / `ContinueAgent` → BLOCKED（`DT04-CR-09`）

逐项比对后不迁移，保持原直连、行为不变：

- 页面按 Core 哨兵区分启动拒绝：`errorRecoveryKind` 对未知模型 / 不支持工具调用给出“打开 provider 设置”恢复动作，`error-presentation.ts` 本地化 runHeld、Agent 不适用等原因。Host `mapError` 把这些都变为固定文本码（多数为同一个 `INVALID_ARGUMENT`，未映射的 provider 配置错误为 `INTERNAL`），迁移会让恢复动作与本地化原因消失。
- 页面以返回的会话替换列表行；回执只有 session / run id，而唯一的 Host 会话读取 `SessionView` 有损（`DT04-CR-01`）。
- `AgentConfig.temperature` 没有对应的 intent 字段（目前无前端调用方设置它）。

`DT-D17` 不变：迁移之后 `Debug != nil` 的启动仍走直连（`P4_DEFERRED_DEBUG_START`）。

### 4.4 DT-04c 测试（实现者自验，非独立 PASS）

| 测试 | 证明 |
|---|---|
| `TestToolPermissionsSaveThroughTheHostUnderARevision` | 经 Host 保存、读取；id 规范化；过期 revision 为 `PRECONDITION_FAILED` 且不写入；空列表重新启用全部 |
| `TestToolPermissionsRejectInvalidAndOversizedLists` | 非法 id、超过 512 个为 `INVALID_ARGUMENT`，不写入 |
| `TestToolPermissionsImportTheRetiredDesktopFile` | 旧文件在首次保存前被读取并导入，Desktop 不改写它；导入后被改动：读取报告 `legacyChanged`、保存 `PRECONDITION_FAILED`、`StartAgent` 返回 `ErrToolPolicySourceChanged` |
| `TestToolPermissionsApplyToTheNextRun` | 对照：full 运行可见 `bash`；禁用后下一次运行发给模型的工具中没有 `bash`（Desktop 不再自行合并） |
| `TestHostStopWithoutGrantLeavesTheRunRunning` | 撤销 stop 授权：`PERMISSION_DENIED`，运行仍在，没有回落到 supervisor；恢复授权后 Stop 返回该会话 |
| `TestCancelSubtreeStopsARunningTask`、`TestHostBaseline_SES03_CancelInterrupts`、`TestContinueAgentAfterCancelledToolLeavesPairedTranscript`（未改） | Stop 经 Host 后：任务子运行被停止、二次 Stop 为空；运行中断原因为 cancelled，页面按序收到 `session.interrupted`、`run.stopped`；取消后继续的转录配对 |
| `ToolPermissionsPanel.test.tsx`（改 / 新增） | 保存携带读取到的 revision；被拒后重新读取、保留草稿、再次保存带新 revision；`legacyChanged` 显示原因 |
| `TestHostDirectAllowlist`、`TestHostBaselineWailsBindings` | 分类（MIGRATED_HOST 5、BLOCKED 8、EMBEDDED_TRANSITION 12）与绑定形状 |

命令：`go vet ./... && go build ./... && go test ./... -count=1` 通过（`logs/06-dt04c-go-test.log`，含 `TestHostStopWithoutGrantLeavesTheRunRunning` 末尾对未知会话 `NOT_FOUND` 的断言）；`go test -race` 覆盖 Host / 工具策略 / Stop / 文件读取测试与 Host Baseline / allowlist 通过（`logs/07-dt04c-race.log`）；前端 `vitest run` 177 文件 1355 项通过（`logs/08-dt04c-vitest.log`）；`npm run build`（`tsc && vite build`）通过（`logs/09-dt04c-frontend-build.log`）。首轮 `tsc` 因 `src/visual/fixture-data.ts` 的 `ToolPermissions` 缺少 `revision` 失败，已修正后通过。

### 4.5 工作流审批：`GetWorkflowSummary` / `ApproveWorkflowGate` → MIGRATED_HOST

- `workflow.summary` 映射到页面已有的摘要形状（无工作流时仍为 `null`），并附上读取时的审批基准：Task State `revision`、`runId`、`runEpoch`（不透明，原样交回）。`facts` 不在 Host 视图中（Core 有意排除），页面从未读取，已从线上形状删除。`WorkflowSummary` / `WorkflowGateSummary` 现为 Go 线上类型，纳入 `TestWireTypesMatchGoDTOs`。
- `ApproveWorkflowGate(sessionId, gateId, shown)`：绑定页面所展示摘要的 workflow / action / revision / run，经 `workflow.approveGate` 审批。审批人为 Host principal `desktop-user`，与直连记录的 actor 相同。
- **行为差异（有意）**：原直连“按闸门当前状态”审批；现在页面所见状态已变化（revision、run 身份、工作流动作）时 Core 拒绝（`PRECONDITION_FAILED` / `STALE_EPOCH`），不写入。会话卡在失败后重新读取线程；收件箱在未记录审批的失败后重新读取该会话的摘要，下一次审批以新摘要为前提。
- `RUN_HELD` 与 Core `ErrRunHeld` 一一对应，适配层还原为该哨兵，页面原有的本地化文案保持；其余 Host 码原样返回（页面尚无按 Host 码本地化的展示，文字为 `CODE: message`）。

### 4.6 检查：`GetSessionChecks` / `AcceptCheck` → BLOCKED（`DT04-CR-10`）

检查面板显示命令、结果 artifact（日志 / diff）与配置警告（含信任动作），`checks.sessionView` 均未提供；`checks.acceptResult` 的前提来自该视图，单独迁移 `AcceptCheck` 只能由 Desktop 临时读取目标、绑定一个页面未展示的状态。两者保持直连。

### 4.7 4.5 的测试（实现者自验，非独立 PASS）

| 测试 | 证明 |
|---|---|
| `TestHostBaseline_APR01_HumanGateWaitsForApproval`（改） | 经 Host：闸门列为待处理；以读到的摘要审批未知闸门被拒、不改变；以另一 revision 的摘要审批被拒、不改变；以读到的摘要审批后无待处理人工闸门，再次 Start 完成 |
| `TestHostRunHeldReachesThePageAsCoresText` | `RUN_HELD` 还原为 `ErrRunHeld`（页面本地化文案）；`PRECONDITION_FAILED` 原样返回 |
| `TestWireTypesMatchGoDTOs`（扩展） | `WorkflowSummary`、`WorkflowGateSummary` 与 `types.ts` 字段及可选性一致 |
| `workflow-gate.test.ts`、`useAgentActions.test.ts`、`PulseInbox.test.tsx`（改 / 新增） | 审批携带所展示的摘要；会话卡被拒后显示原因、不启动、重新读取线程；收件箱被拒后重新读取，下一次审批以新摘要（新 revision）为前提 |

命令：`go vet ./... && go build ./... && go test ./... -count=1` 通过（`logs/10-dt04c-wf-go-test.log`）；`go test -race` 覆盖 Host / 工具策略 / Stop 测试与 Host Baseline / allowlist / 线上类型通过（`logs/11-dt04c-wf-race.log`）；前端 `vitest run` 177 文件 1357 项通过（`logs/12-dt04c-wf-vitest.log`）；`npm run build` 通过（`logs/13-dt04c-wf-frontend-build.log`）。分类：MIGRATED_HOST 7、BLOCKED 10、EMBEDDED_TRANSITION 8。

### 4.9 Core 消费者裁决（2026-12-02）的 Desktop 侧执行

依据 `bench/evidence/host-platform-consumer-gate-ruling-20261202/CONSUMER_GATE_RULING.md`：

| 项 | 裁决 | Desktop 处置 |
|---|---|---|
| `DT04-CR-06` | 通用安全拒绝，不以后续握手回溯推断原因，不做路径 / 存在性 oracle | 删除 `hostAdapter.permittedNow`（第二次 `hostclient.Dial`）。`ReadWorkspaceFile` 的 `PERMISSION_DENIED` 一律为新原因 `refused`，文案"Core 拒绝读取"同时覆盖受保护路径、越出检出与当前不允许读取。**行为变化**：撤权后的读取原先是错误，现在与受保护路径同为 `refused`；页面仍不得到文件内容。`SessionReadWorkspaceFile` 仍是 Embedded 直连，保留 Core 哨兵 `protected` |
| `DT04-CR-07` | 不在 Host 拒绝之后直接读取以补全命令；大小诊断为可选 P3 | 删除 Host 答复后的 `Engine.ListDir`；`too_large` 不再带大小（文案省略"大小 N"）。allowlist 中该绑定的 `coreCalls` 为空、`transitionCalls` 删除。会话读取（Embedded）仍以 `listedSize` 给大小，测试移至 `TestSessionReadWorkspaceFileReadsTheSessionsCheckout` |
| `DT04-CR-08` | P2 契约卫生；`unknown` / `truncated` / `requested` 保持保守 | 不改契约：`CancelSubtree` 只对 `active_here` 发出停止，`requested` 只报告为"已请求"，其余状态与未知取值都不当作已停止（`StopOutcome`，§4.14） |
| `DT04-CR-01` / `02` / `09` | Core 侧最小契约补齐（独立验收后切换精确 SHA） | Desktop 保持 BLOCKED 直连，不预先猜测新字段；等待通过独立验收的 Core 候选 SHA 后完成 Session 与 Start/Continue |
| `DT04-CR-03` / `04` / `05` / `07` | P2 / P3 / P4，不再作为 HB-S08 前置阻断 | 对应绑定继续保持 Embedded 直连（BLOCKED 标签沿用以说明原因），不阻塞 HB-S08 |
| Debug | 保留启动前路由与显式不支持参数 | 不改：`config.debug` 的启动仍走预派发 Embedded 过渡，Host 路径失败不回落到 Engine |

测试（实现者自验）：`TestHostRevokedGrantRefusesWithoutFallback`（改：撤权读取为 `refused`、无内容、无错误，不再二次握手）；`TestReadWorkspaceFileReturnsTheFileOrCoresReason`（改：受保护与越出为 `refused`，过大无大小）；`TestHostReadFileRevisionAndSymlinks`（改：外部链接为 `refused`）；`TestSessionReadWorkspaceFileReadsTheSessionsCheckout`（新增过大文件的列举大小断言）；打包探针 `m3-editor/10-problems`、`11-too-large` 同步改断言（本轮未重跑打包探针）。

命令：`go vet ./... && go build ./... && go test ./... -count=1` 通过（`logs/14-cr0607-go-test.log`）；`go test -race`（Host / 文件读取 / Host Baseline / allowlist / 线上类型）通过（`logs/15-cr0607-race.log`）；`tsc --noEmit` 通过（`logs/16-cr0607-tsc.log`）；`vitest run` 177 文件 1357 项通过（`logs/17-cr0607-vitest.log`）；`npm run build` 通过（`logs/18-cr0607-frontend-build.log`）。

### 4.10 消息页：`MessagePage` → MIGRATED_HOST；删除与任务视图 → BLOCKED

- `MessagePage` 改走 `session.messages`（v1.0 原始页，`internal/backend/messages.go`），不再透出 `lcx.MessagePage`。Host 每行的 `content` 就是 Core 为宿主存储的行 JSON，页面的渲染（工具参数 / 输出、origin、任务结果行）不变。不选 `session.messageViews`：它按设计不带工具参数与输出，工作组会丢失内容。
- **行为差异（实现者记录，待独立审核确认）**：超过 `MaxMessageContentBytes`（1 MiB）的行只带大小（`contentOmitted` + `contentBytes`），对话里显示“这条消息过大，未显示”并给出大小，不再画成空回合；这种工具行不并入工作组。页由 Host 按行数与字节限界，从最旧行的 seq 继续翻页。
- `DeleteSession` → BLOCKED（`DT04-CR-11`）：Host 的拒绝丢掉了清理对话框依赖的子类与 details。
- `GetTaskState` → BLOCKED（`DT04-CR-12`）：`task.view` 缺上下文引用与历史窗口起点；`task.state.get` 虽带完整 state，但证据错误只是布尔、state 超 512 KiB 被拒绝，版本只有不透明 revision（独立审核 `DT04C-R-01` 更正）。
- 测试（实现者自验，非独立 PASS）：`TestHostMessagePageIsCoresTranscript`（真实 Core + 脚本化 provider：Host 页逐行等于 Core 存储行；超限行只带大小；翻页；收回读授权 → `PERMISSION_DENIED`；未知会话 → `NOT_FOUND`）；`TestWireTypesMatchGoDTOs` 增加 `Message` / `MessagePage`；`MessageItem.test.tsx` 增加超限行提示与分组用例。
- 命令：`go vet ./... && go build ./... && go test ./... -count=1`（Core `1ef291d`，`with-local-core.sh`）通过（`logs/19-dt04c-msg-go-test.log`）；前端 `tsc` 通过、`vitest run` 177 文件 1359 项通过、`npm run build` 通过（`logs/20`-`22`）。首次 vitest 因 `ThreadWorkspace.tsx` 超过 350 行拆分阈值失败一项，已合并标签行后重跑通过。

### 4.11 事件与工作区状态：`GetRuntimeEventDetails` → MIGRATED_HOST；`ResumeRuntimeEvents`、`GetState` → BLOCKED

- `GetRuntimeEventDetails` 改走 `events.detail`（`internal/backend/runtime_events.go`），Desktop 的 `RuntimeEventDetails` 不再是 `lcx` 别名：只带页面读取的 `contentStatus`、`arguments`、`result` 及 Host 的 `argumentsBytes` / `resultBytes` / `contentOmitted`；原 `event` 字段页面从未读取，已去掉（时间线行本身有事件）。
- **行为差异（实现者记录，待独立审核确认）**：超过 `MaxEventDetailBytes`（64 KiB）的参数或结果只带大小，详情说明“超过 64 KiB 的内容未显示”并列出大小；Core 未命名的状态为 `unavailable`，详情说明未显示，不当作完整内容。在 Core `1ef291d` 下 64 KiB 省略不可达：Core 用 `diag.EventPayload` 把参数与结果整体限制在 16 KiB（`maxRecordBytes`），更大的改写为 `{"withheld":"oversized event"}` 标记，页面在“有界副本”说明下显示该标记（与迁移前相同）；省略说明是对 Host 契约的防御（独立审核 `DT04C-R-02` 更正）。
- `ResumeRuntimeEvents` → BLOCKED（`DT04-CR-13`）：`events.history` 无搜索。时间线的实时事件仍来自 `OpenWorkspace` 订阅的 Engine 事件（生命周期 owner，HP-P2）。
- `GetState` → BLOCKED：会话列表依赖 `DT04-CR-01`，存储健康无 Host 投影（`DT04-CR-14`）；活动运行单独可由 `sessions.activeRuns` 覆盖，但不做部分迁移。
- 测试（实现者自验，非独立 PASS）：`TestHostEventDetailIsCoresDetail`（真实 Core + 脚本化 `read_file` 调用：Host 详情逐字节等于 Core 的参数与结果、大小一致；无工具调用的事件为 metadata_only；收回 `events.detail` 授权 → `PERMISSION_DENIED`）；`TestWireTypesMatchGoDTOs` 增加 `RuntimeEventDetails`；`TimelineView.test.tsx` 增加省略与 `unavailable` 用例。
- 命令：`go vet ./... && go build ./... && go test ./... -count=1`（Core `1ef291d`）通过（`logs/23-dt04c-evt-go-test.log`）；前端 `tsc` 通过、`vitest run` 177 文件 1361 项通过、`npm run build` 通过（`logs/24`-`26`）；`GetState` 改分类后重跑 `TestWireTypesMatchGoDTOs|TestHostDirectAllowlist|TestHostBaseline` 通过（`logs/27`）。

### 4.12 独立审核（`fc3866e..8db1c42`）

- 审核者：`DT04cDeltaReview`（OMP `reviewer`，实际模型 `local-anthropic/combo/claude-opus-5-5:high`），未参与实现。结论：无 P0-P2；分页、空 JSON 行、迁移与 BLOCKED 判断、测试均 PASS。
- `DT04C-R-01`（P3）：CR-12 只写了 `task.view`，漏掉 v1.0 `task.state.get` 已带引用与 `windowStartSeq`；真正缺口是证据错误文本、超 512 KiB state、版本不可排序。分类不变（BLOCKED），已更正登记表、allowlist 原因与 §4.10。
- `DT04C-R-02`（P3）：§4.11 对 64 KiB 省略的说明有误（实际 Core 先把整体限制在 16 KiB 并替换为标记），已更正。
- 偏差记录：本次审核以只读方式委派（任务说明禁止编辑），因此两项文档更正由实现者完成，再交原审核者核对关闭，而非“发现者修复”。审核者另提示一个未覆盖的测试缺口：按字节裁剪的页面（`hasMore` 且行数少于 limit）；已补 `TestHostMessagePageTrimmedByBytesPagesEveryRowOnce`（6 轮约 900 KiB 回复，最新页被字节裁剪，按 `before = 最旧 seq` 翻页，收集到的 seq 序列与 Core 完整页的 seq 序列逐个相等，即无重复、无遗漏；该测试只比较 seq，行内容的逐字节一致由 `TestHostMessagePageIsCoresTranscript` 覆盖）。
- 命令：`go vet ./... && go build ./... && go test ./... -count=1`（Core `1ef291d`）通过（`logs/29-dt04c-review-fix-go-test.log`）；allowlist / baseline / wire-type 测试通过（`logs/28`）。前端未改动。关闭状态：原审核者核对 `8db1c42..7bfc027`，`R-01` / `R-02` / 新测试均 CLOSED；其复核又提出 `DT04C-R-03`（本条测试描述过度）与 `DT04C-R-04`（§4.8 审核状态过时）两项 P3 文档问题，已在本节与 §4.8 更正。

### 4.13 CR-13 事件消费：Hub 流与时间线历史 → MIGRATED_HOST；搜索 → 登记的 EMBEDDED_TRANSITION

按交接 §4 CR-13（最高优先级）执行：实际消费路径改走 Host 的 `events.subscribeScoped` / `events.history` / `events.detail`，不因 `events.history` 无搜索阻塞普通事件迁移。

- **Hub 流（`StartHubEvents` → MIGRATED_HOST）**：`internal/backend/host_events.go` 取代 `hub_events.go`（删除，原 Engine `SubscribeRuntimeEvents` / `ResumeRuntimeEvents` 直连）。一条流 = 一个 `events.subscribeScoped` 订阅 + 一个 `hostclient.Tracker`：先开订阅并让 Tracker 绑定 open（instance / filter / schema），再读历史，所以两者之间提交的事件不会丢；已接收游标与已应用游标分开；持久事件、gap 或新服务端的未知项一律从 `events.history`（应用游标之后）读取并按历史顺序 `MarkApplied`；live 项只是提示（输出流照常显示）；`refresh` / `stale` 类事件只让面板重读 Core 的 Hub 视图。停止条件：Desktop 无法证明可忽略的事件（Tracker 的 required / 未发布类别且不在 Desktop 已处理事件族内、更新的 schema、绑定不符）→ `resync`，应用游标停在该事件之前，面板从 Core 视图重建，下一条流从历史末尾开始；`CURSOR_EXPIRED` → `cursor_reset`（同上，不续用游标）；`PERMISSION_DENIED` → `revoked`；排空 → `closed`；其余 → `failed`。调用方自己停止的流不再发任何通知。
- **新流从历史末尾开始**：Hub 视图的数字游标不再用于续流（Host 游标不透明）。首个通知 `opened` 让面板重读视图一次，覆盖打开前发生的事；之后按最后通知的应用游标续流。
- **事件族**：`desktopEventFamilies` 覆盖 Host 事件类目录的全部族（`TestDesktopHandlesEveryPublishedEventFamily` 检查）以及 Core 发出但未发布类别的族。Core 发出、目录未收录的类型登记为 `DT04-CR-15`（P3，非阻塞：族判定即可正确工作，族外新类型会安全地停止并重建）。
- **时间线历史（新绑定 `GetEventsHistory` → MIGRATED_HOST）**：无搜索时 `useTimelineEvents` 逐页读 `events.history`；行按读取顺序排序（Host 游标不透明，只回传，不显示——事件详情去掉了"游标"一栏）；`reset` 时从头重读（起点本身被拒绝则报错停止，不循环）；页面声称还有但游标不前进则报错停止。Engine 的 `runtime:event` 广播（仍由生命周期 owner `OpenWorkspace` 订阅，HP-P2）只作唤醒：带游标的持久事件触发一次历史读取而不并入；无游标的 live-only 事件（如 `edit.committed`）照旧即时显示。
- **搜索（`ResumeRuntimeEvents` → EMBEDDED_TRANSITION，原 BLOCKED）**：只在有搜索词时、在调用前分流到 Core 搜索；Host 历史读取失败不回落到搜索入口，搜索失败也不用 Host 历史作答（`useTimelineEvents.test.ts` 的 search 组）。Daemon 配置下无时间线搜索，直至 Core 补历史搜索（`DT04-CR-13` 剩余项）。
- **`StopHubEvents` → DESKTOP_ONLY**：只停止窗口自己的订阅，不调用 Core 或 Host。
- **行为差异（实现者记录，待独立审核确认）**：Host 事件不带 `correlationId`，工具行的调用 id 取负载 `toolCallId`（Core 的工具事件都带）；时间线不再显示数字游标；Hub 流的 gap 只报告丢失数量（Host 不透露数字范围）。
- **发现并修复的缺陷**：窗口上下文已关闭时，`emitHubNotice` 在流自身的 goroutine 上同步调用 stop，而 stop 等待该 goroutine 退出——自等待，goroutine 与订阅永不释放。改为在另一个 goroutine 上停止。红/绿：`TestUndeliverableNoticeFromTheStreamStopsIt` 在同步版本上 10 s 超时失败（`logs/33-cr13-deadlock-red.log`），修复后通过。
- **测试（实现者自验，非独立 PASS）**：真实 Core（Engine + 进程内 Host + Core 事件总线，事件来自真实 Hub `attach` 命令）：`TestHubStreamOpensAtTheEndAndDeliversNewEvents`、`TestHubStreamResumesEveryEventAfterItsCursor`（450 条，超过两页追赶，按历史顺序恰好一次）、`TestHubStreamRepairsAGapFromHistory`（缓冲 1 + 阻塞投递 → Host 报 gap，修复后与历史逐个相等）、`TestHubStreamReportsItsEnd`、`TestHubStreamEndsWhenItsAuthorizationIsRevoked`（`SetGrants` 收回 → `revoked`，新流与历史读取均 `PERMISSION_DENIED`）、`TestHubStreamStopsAtARequiredUnknownEvent`（应用游标不越过未知事件）、`TestHostEventCursorOfAnotherFilterIsAReset`（他 filter 游标 → `cursor_reset`；历史读取返回 `filter_changed`）、`TestHostEventsHistoryIsCoresHistory`（Host 分页历史与 Core 历史 id 序列相等）；前端 `useTimelineEvents.test.ts`（历史 / 搜索分流、reset、不前进、失败不回落）、`TimelineView.test.tsx`（流从末尾开始、opened / refresh 重读、resync 后不续用游标、按游标重连）。
- **命令**（Core `1ef291d`，`with-local-core.sh`；日志在工作区 `bench/evidence/desktop-hb-s08-dt04-1ef291d-20261202/logs/`）：`go vet ./... && go build ./... && go test ./... -count=1` 通过（`30-cr13-go-test.log`，修 stop 自等待之前）；修复后 `go vet ./... && go build ./... && go test -race . ./internal/backend/ -count=1` 通过（`34-cr13-go-race-green.log`）；前端 `tsc` 通过、`npm run build` 通过（`30-cr13-build.log`）。首次全量 `vitest run`（与 Go 全量并发）有一项失败：未改动的 `useAgentCatalog.test.ts` 在负载下 `expected 'agent' to be 'reviewer'`（`30-cr13-vitest.log`），单独连跑 3 次通过，串行全量重跑 177 文件 1370 项通过（`32-cr13-vitest-rerun.log`）。`direct-allowlist.json` / `wails-binding-baseline.json` 以 `-update-host-allowlist -update-host-baseline` 重新生成后人工核对差异；`frontend-call-map.json` 以脚本重新生成（其中与本次无关的计数与调用方漂移是该快照此前未刷新所致）。
- **独立审核（`DT04Cr13Review`，OMP `reviewer`，实际模型 `local-anthropic/combo/claude-opus-5-5:high`，未参与实现，只读）**：`59784f9` PASS WITH FINDINGS。`DT04-CR13-R-01`（P2）：`desktopEventFamilies` 让 Tracker 对已知族内的事件返回 `apply`，而 Hub 只对 steer 与 `VIEW_EVENTS` 前缀重读视图，`budget.spend`、`llm.complete`、`hub.state.error`、`worktree.created`、`checks.approved` 被应用却不重读。`DT04-CR13-R-02`（P3）：开启、live 提示与追赶通知不检查流是否已停止；替换流时旧流通知可能晚于新流开启通知。修复见 §4.14。

### 4.14 StopOutcome（CR-08）、Delete 经 Host（CR-11 最小路径）与 CR-13 审核修复

- **Stop（`CancelSubtree`）**：返回 `StopOutcome{requested, elsewhere, changed, unknown, truncated}`（`internal/backend/tasks.go`）。`requested` 只表示 Core 接受了停止请求；`foreign_or_unobserved` → `elsewhere`；`stale` / `not_admitted` / `not_selected` → `changed`（未被请求停止）；`ended` 不列出；未知取值，以及 apply 后仍为 `active_here` 的目标 → `unknown`；预览或 apply 截断 → `truncated`。前端 `stopOutcomeNotice` 对截断与未知以 danger 提示，不把任何一类说成已停止；Stop 后照旧从 Core 重读状态，页面不在本地把会话标成 interrupted。
- **Delete（`DeleteSession` → MIGRATED_HOST）**：`session.delete`。`PRECONDITION_FAILED` → 通用拒绝 `refused`（Host 不说明原因、不带检查结果，对话框重新读取 `InspectSessionWorktree` 并以新状态约束下一次选择）；`RUN_HELD` → `runHeld`；`LEASE_CONFLICT` → `busy`；`PERMISSION_DENIED`、`NOT_FOUND`、内部失败与 Core 已持久为 `cleanup_pending` 后的失败都保持为错误，页面不显示删除成功，也不回落 Engine 删除。**行为变化**：删除路径不再列出依赖会话、不再区分被借用 / 有改动（`DT04-CR-11`，丰富对话框后置）；移除 Worktree（`RemoveSessionWorktree`）仍是 Embedded 直连，保留原分类。
- **R-01 修复**：`useAgentHub` 对后端应用的每个持久非输出事件都重读 Core 的 Hub 视图（不论事件族）；live 提示仍按 `VIEW_EVENTS`。红/绿：新增 `TimelineView.test.tsx` 的 5 个 `re-reads the view for an applied <type> event` 用例在旧 `useAgentHub.ts` 上 5/5 失败（`logs/35-r01-red.log`），修复后通过（`logs/36-r01-stop-green.log`）。
- **R-02 修复**：所有非结束通知经 `hubFeed.send`（流已被要求停止时不投递）；`App.StartHubEvents` 先停止旧流（`stop` 等待其 goroutine 退出）再打开新流，所以旧流通知不会排在新流开启通知之后。顺序本身没有确定性的红测试，只有代码路径与既有流测试回归。
- **测试（实现者自验，非独立 PASS）**：真实 Core：`TestHostDeleteRefusesWithoutGrantAndNeverFallsBack`（撤权 → `PERMISSION_DENIED`，会话与 Worktree 均在；运行中 → `runHeld` 且运行未停；未知会话 → `NOT_FOUND`；授权后删除，Worktree 目录移除）、`TestWorktreeCleanup…/delete session is a different operation`（脏 Worktree → `refused`、无 inspection、文件未动，按检查结果丢弃后删除）、`TestBorrowerAndDependentsThroughDesktop`、`TestHostStopWithoutGrantLeavesTheRunRunning`、`TestCancelSubtreeStopsARunningTask`（二次 Stop 无 requested / changed / unknown）；`TestStopOutcomeSortsEveryTargetState`（真实 Core 单进程无法布置的状态：他进程、截断、预览后代次变化、未知取值）；前端 `execution-tasks.test.ts`（`stopOutcomeNotice`）、`WorktreeCleanupDialog.test.tsx`（通用拒绝后重读并约束下一次丢弃）。命令：`go vet ./... && go build ./... && go test -race . ./internal/backend/ -run "Stop|Cancel|Delete|Worktree|Borrower|Hub|HostEvent|Undeliverable|ProjectSwitch|SES03|TaskState"` 通过（Core `1ef291d`，`logs/37-workpack-go.log`）；`tsc` 通过；受影响 vitest 6 文件 95 项通过。
- **未在 Desktop 复现、继承 Core 证据**：Active Job Guard（`ErrJobsStillActive`）与 `cleanup_pending` 的崩溃 / 恢复由 Core `runtime/host_delete_test.go`、`deletion_crash_unix_test.go` 证明；Desktop 只验证其可观察结果（拒绝或错误，无伪造成功、无回落）。

### 4.15 绑定 Core `9ccc2007`（Host API 1.2）：会话行、展示补丁、启动意图（`244eef7`）

依据 `bench/evidence/host-hb-s08-core-consumer-accepted-handoff-9ccc200-20261202/`（CORE_CONSUMER_HANDOFF、ACCEPTANCE_RULING）。模块解析与 146 个契约源文件哈希核对：`logs/01-module-resolution.log`、`logs/02-core-checkout-and-source-hashes.log`（工作区 `bench/evidence/desktop-hb-s08-dt04-9ccc200-20261202/`，下同）。

| 绑定 | 分类 | 实现 |
|---|---|---|
| `ListSessions` / `GetSession` / `GetState`（会话列表） | MIGRATED_HOST（`DT04-CR-01` 关闭） | `session.rows.list/get`（`sessions.read.v1`）；`Session` 是 `hostapi.SessionRow` 的 Wails 形状；Core 未给出的 runtime / usage 保持未知，不由 Desktop 补造；分页带令牌，失败页是错误 |
| `UpdateSessionUI` | MIGRATED_HOST（`DT04-CR-02` 部分） | 标题 / 置顶 / 归档走 `session.presentation.patch`，写后经授权行读取，不重发。**带 `delegation` 的补丁**仍为登记的 Embedded 预派发（Host 无委托写入，Core V12-01 P2），在任何 Host 调用前决定，保留"运行中不可归档"拒绝 |
| `StartAgent` / `ContinueAgent` | MIGRATED_HOST（`DT04-CR-09` 关闭） | `execution.startIntent` + `CapStartRefusals`。每个用户意图一个命令 id，只发送一次；答复丢失或 `after_reconcile` 时按同 namespace / id 读回执，读不到为 `StartOutcomeUnknown`（页面重读状态，不说已启动，不重发）。拒绝原因经 `start-refusals.json` 映射为本地化文案（Go 测试保持两边一致）。`temperature` 没有对应的 intent 字段：Desktop 在构造 Host 请求之前就以 `ErrStartOptionUnsupported: temperature` 拒绝（`start_intent.go`），不静默丢弃，也不会到达 Core（HBS08-NEON-F05 更正此前"由 Core 拒绝"的说法）。**Debug 意图**仍为启动前 Embedded 预派发（`P4_DEFERRED_DEBUG_START`，`DT-NEON-F01`），Host 路径失败不回落 |
| `GetHealth` | EMBEDDED_TRANSITION（`DT04-CR-14`） | 从 `GetState` 拆出的存储健康只读；`GetState` 其余部分已迁移 |

V12-01（Core 接受裁定要求的消费者证据）：`TestV12PresentationPatchesNeverLandInsideADelegationWrite`（真实 Core：委托清除与标题 / 置顶 / 归档交错；下一次 Start 的 `start_task` 提供）与 `TestV12ArchiveOfARunningSessionWritesNothing`（`RUN_HELD` 归档不写入）。去掉 `presentationMu` 后红（`logs/11-v12-red-without-presentationMu.log`），恢复后 `-race` 绿（`logs/10-v12-consumer-race-green.log`）。

回执对账补测（本轮，`start_reconcile_test.go`）：`TestStartLostAnswerReconcilesFromTheReceipt`——Core 已接纳但答复丢失时，页面得到回执中的 run，意图只发一次、模型只被请求一次；答复在到达 Core 前丢失时为 `StartOutcomeUnknown`，不重发、什么也没运行。红：把对账改为换 id 重发的变异，第一种情况失败（第二次发送被 `RUN_HELD` 拒绝，`logs/15-start-reconcile-red-resend-mutation.log`）。

### 4.16 事件应用游标、精确事件类型与线程 Stop（`9beb792`，DT04 §12）

- **应用游标**：Hub 流通知带 `StartHubEvents` 返回的流编号与流内 `seq`；通知的游标是后端已处理位置；页面只把"通知之后开始、并成功完成的视图读取"所覆盖的游标提升为可续流游标（`useHubStream` 的 `beginRead` / `viewRead`）。apply 失败、`seq` 缺口、读取失败、reset、旧流迟到通知、切换会话、卸载各有用例；对旧 hook 红（`logs/13-hubstream-red-previous-useHubStream.log`，9 项失败）。流存活时每 30 s 与 Core 视图对账一次。
- **精确事件类型**：`desktopKnowsEvent` 由事件族前缀改为已审阅的精确类型：Host 类目录（测试钉住与 `hostapi.EventClasses` 完全相等）加 Core `9ccc2007` 实际发出、未发布类别的类型。同族未审阅的类型（如 `session.frobnicated`）经 Core 的 Tracker 走 resync 而非 apply。对族前缀规则红（`logs/12-event-types-red-family-prefix.log`）。`DT04-CR-15` 仍待 Core 为未发布类型给出类别，Desktop 不再依赖族名。
- **线程 Stop**：线程工具栏的 Stop 显示 Core 的 `StopOutcome`（`elsewhere` / `changed` 为提示，`unknown` / `truncated` 为错误），不在本地标记 interrupted，随后重读状态。丢弃 outcome 的旧实现上 3 项红（`logs/14-thread-stop-red-outcome-dropped.log`）。

### 4.17 HB-S08 冻结场景（真实 Desktop 消费者，Core `9ccc2007`）

全部经 Wails 绑定的 `App` 方法（或其委托的 `backend.Runtime`），真实 Engine / RunSupervisor / SQLite / 进程内 `host.Embedded`，本地确定性 scripted provider，无付费模型请求。

| 场景 | 测试 | 证明 |
|---|---|---|
| WS-01 | `TestHostBaseline_WS01_OpenWorkspaceState`、`TestHBS08_WS01_AliasOpensTheCanonicalProjectIdempotently` | 规范路径（经符号链接打开即规范目录）；会话与 activeRuns 为数组而非 null；经两种路径重复打开幂等，不新增会话 |
| SES-01 | `TestHostBaseline_SES01_SessionCreateListReadPatch`、`TestHBS08_SES01_PresentationPersistsAcrossApps` | Create → List → Patch(title) → Get；标题与置顶由新 App 从 Core 行读回 |
| SES-02 | `TestHostBaseline_SES02_RunEventsAndReply`、`TestHBS08_SES02_StartReceiptHistoryAndRow` | 回执带被接纳的 run id 与 phase；持久历史按序含该 run 的 `run.started`、`session.complete`、`run.stopped`；实际模型请求 1 次；回复为持久消息；行记录模型；activeRuns 清空 |
| SES-03 | `TestHostBaseline_SES03_CancelInterrupts`、`TestHBS08_SES03_ExactStopNeverStopsAReplacementRun` | 精确 Stop（Hub cancel，带 run id 与视图 revision）中断在途请求，会话 `interrupted` / `cancelled`，历史有该 run 的 `run.stopped`；同一 Stop 在替代 run 存活时为 `stale_revision`，替代 run 不被停止；子树 Stop 返回 `StopOutcome`（`requested` 含该会话、无 unknown / truncated）并结束替代 run |
| SES-04 | `TestHBS08_SES04_ResumeAfterAProcessExit`（真实 OS 进程：重新执行测试二进制，子进程 pid 不同且已退出）；同进程新 App 的 `TestHostBaseline_SES04_ResumeInANewApp`（原名 `…InANewProcess`，按 §15"不得冒充"更名） | 第一进程完成第一轮（回复 A）后退出；本进程打开同一项目，列出该会话为 completed、历史只有 A；`ContinueAgent` 第二轮回复 B 接在 A 之后，第一轮历史不被改写，模型共 2 次 |
| APR-01 | `TestHostBaseline_APR01_HumanGateWaitsForApproval` | 人工门在模型请求前停在 `waiting_gate`；未知门或其他 revision 的摘要被拒绝且无变化；经 Host 审批后再次 Start 完成 |
| PERM-01 / 02 | `TestHostBaseline_PERM01_DisabledToolIsNotRun`、`TestHostBaseline_PERM02_ReadOnlyPolicyRefusesWrites` | 工具策略经 Host 保存；模型发出 `write_file` 时文件不存在（Core 实际执行拒绝）；未知策略被拒绝 |
| TAB-01 | Vitest `useWorkspaceCommands.test.tsx`（"closing and switching tabs sends nothing to Core"）；Playwright `workspace-modes.spec.ts`（"a switch asks nothing of Core…"，整个外壳挂载，只读调用允许名单：Get / List / Read / Recent / Query / Search / Inspect / Describe） | 关闭运行中会话的 Tab、关闭其他、切换 Agents / IDE：不调用 Stop、删除、中断、重启、释放或写入；运行继续 |
| HB-UNK-01 | `sessions-model.test.ts`、`useSessionsPage.test.tsx`、`session-phase.test.ts`、`ThreadSignals.test.tsx` | 未知状态独立中性，不归入 completed / idle / review-ready |
| LIFE-01 / 02 | `TestHostBaseline_LIFE01_ProjectSwitchStopsTheRun`、`TestHostBaseline_LIFE02_ShutdownStopsTheRun` | Embedded 现状：切换项目与退出中断运行（`cancelled`），关闭的窗口不再收到事件；不套用 Daemon detach 语义 |

打包应用（`build/probe`，`uiprobe` 标签、本地 Core `9ccc2007`）：`smoke` 5/5、`m2-a3`（工作流人工门：看板、IDE 徽标、收件箱审批、Agents 一致）7/7、`dt07-thread` 4/4（`probe/` 目录，报告与截图）。构建记录的 commit 带 `-dirty`：唯一改动是 Wails 构建删除被跟踪的 `frontend/dist/.keep`，构建后已恢复。

### 4.18 HP-P1C 受影响安全回归（消费者侧）

| 项 | Desktop 消费者测试 | 继承的 Core 证据（不在 Desktop 重证） |
|---|---|---|
| Delete | `TestHostDeleteRefusesWithoutGrantAndNeverFallsBack`（撤权 `PERMISSION_DENIED`、运行中 `runHeld` 且运行不停、未知 `NOT_FOUND`、授权后删除含 Worktree）；`TestWorktreeCleanupOutcomes/delete session is a different operation`（脏 Worktree 通用拒绝、文件未动）；新增 `TestHostDeleteStaleDiscardAndRedelete`（过期丢弃检查被拒绝、不删除、不回落；删除后再删为 `NOT_FOUND`，不出现第二次成功） | Active Job Guard、已授权清理与 fence、`cleanup_pending` 崩溃 / 恢复：Core `runtime/host_delete_test.go`（`TestRefusedHostDeleteLeavesJobWorktreeAndSessionIntact` 等）、`deletion_crash_unix_test.go`、`1ef291d1` 的 job guard 修正。公共消费者无法在无存活 run 时稳定布置活动 job 或在 purge 步骤之间杀进程 |
| Canonical Workspace | `TestHBS08_WS01_…`（别名打开）；新增 `TestDesktopWorkspaceAliasRetargetKeepsTheBinding`（打开后改链接目标：已打开项目的状态、新会话与工具策略仍属原目录；重新经链接打开另一目录，会话与工具策略独立；原目录可读回改目标后创建的会话） | managed checkout 与 Lease 在别名下的保护：Core `runtime/workspace_binding_alias_test.go`（`TestPersistedWorktreeSpellingThroughAnAliasStaysUsable` 等） |
| Scoped Stream / History | `TestHubStream*`（scope、replay、gap、revoke、unknown required）、`TestHostEventCursorOfAnotherFilterIsAReset`（filter 绑定）、`TestHostEventsHistoryIsCoresHistory`、新增 `TestHostEventsHistoryIsScopedToTheSession`（会话历史只含本会话事件；他会话游标为 `CURSOR_SCOPE_MISMATCH`）；应用游标见 §4.16 | 订阅 / 历史线性化与游标绑定的服务端实现：Core `ab278573` 及其测试 |

### 4.19 最终集成回归（候选 `1d3a1dd`，Core `9ccc2007`）

日志：`logs/20`–`29`。`tsc --noEmit` 通过；`vitest run` 178 文件 / 1400 例通过；`npm run build` 通过；`go vet ./...`、`go build ./...`、`go test ./... -count=1` 通过；`go test -race . ./internal/backend` 通过；Host 聚焦集（`TestHostBaseline|TestHBS08|TestHostDirectAllowlist|TestHost*|TestHubStream|TestDesktopKnows…`，`-race -v`）43 PASS、1 SKIP（SES-04 子进程入口，设计如此）；打包探针构建通过。Playwright：首跑 `logs/23` 因本机缺 Chromium headless shell 全部无法启动浏览器（环境，非产品）；安装后重跑 `logs/23b` 为 259 / 260。

唯一失败与随后发现的同类问题都是 `244eef7` 迁到 Host 会话行后**测试仍按旧形状造数据或读数据**，产品行为没有变：

- `visual-tests/home.spec.ts`"@1440: the situation gives way before the title"：用旧 `error.message` 原文造失败会话；Host 行只带原因种类（`cause.kind`），原文不再存在，于是没有可截断的情况行。改为 Host 行形状：用一段很长的最终答复首行作为必须让位的情况，另加一行 `cause: {kind: "provider"}` 的失败会话。修正后该 spec 5 / 5。
- 打包探针 `m2-a1/11-archived`、`m2-a1b/04-pinned`、`07-archived`、`08-undone` 按旧 `ListSessions(500, 0)` 数组与 `metadata.ui` 读 Core 状态；改为 `ListSessions(500, "").sessions` 与行上的 `archived` / `pinned`。重跑：`m2-a1` 13 / 13（`logs/30-probe-m2-a1.log`）；`m2-a1b` 首跑在步骤 08 因 macOS 通知中心横幅遮住点击目标中止（环境，见 `probe/m2-a1b-run1-notification-covered`，此前 04、07 已通过），重跑 9 / 9（`logs/30-probe-m2-a1b-rerun.log`）。

未对全量 Playwright 再跑一遍：改动只在该 spec 与探针脚本。§4.15 的回执对账测试在该候选之后提交，单独 `-race` 通过。

### 4.20 HB-S08 独立审核的统一修复（候选 `255cba5` 之后）

两份独立审核：Sol（`bench/evidence/desktop-hb-s08-independent-review-20261202/HB_S08_FINDINGS.md`，`HB-D01`–`HB-D15`）与 Neon（`bench/evidence/desktop-hb-s08-neon-independent-review-20261202/FINDINGS.md`，`HBS08-NEON-F01`–`F06`）。按"谁发现谁修复"的规则，这些 Finding 的修复本应由发现者完成；本轮按 Owner 指令由 Desktop 实现者统一修复，**全部为实现者自验，独立 PASS 仍需另一位未参与修复的审核者**。每项修复都有 red/green：在未修复源码（`git show HEAD:<file>` 覆盖）上新回归失败，修复后通过。

| Finding | 修复 | 回归（red → green） |
|---|---|---|
| HB-D01、NEON-F02（WS-01） | 经别名或规范路径重新打开已打开的项目是幂等的：不替换 Engine、Supervisor，不停 run、Hub 流与终端，只重读状态。唯一例外：调试器设置（module-4-debug §3.1"项目打开时生效"，调试页"重新打开项目"链接）改变且**没有运行中的 run** 时，同项目重开照旧重建 Engine 以应用设置；有 run 时保留 Engine，设置等下次打开（统一回归首跑发现幂等重开使该链接失效，`TestProgramDebugHostFollowsTheSettingAtOpen` 红，随即修正） | `TestHBS08R_WS01_ReopenKeepsTheRunStreamAndTerminal`；`TestHBS08R_SwitchToAnotherProjectStillStopsTheRun`（LIFE-01 不变）；`TestReopenAppliesTheDebugSettingOnlyWithoutARun`、`TestProgramDebugHostFollowsTheSettingAtOpen` |
| HB-D12 附带 | `TestListDirListsTheOpenWorkspace`、`TestRevealInFinderConfinesToTheListing` 原先钉住打开时的拼写（`/var/…`），改为规范路径（`/private/var/…`），与 HB-D12 的规范路径约定一致 | 同上两测 |
| HB-D10 | 打开失败（状态读不出）不切换：原项目、其 run 与订阅保留；前端 `useProjectSwitch` / `useWorkspaceController` 在失败时不清选中、不改路由 | `TestHBS08R_FailedOpenKeepsTheOpenProject`；`useProjectSwitch.test.ts`、`useWorkspaceController.test.ts` |
| HB-D12、NEON-F02 | Desktop 侧路径（工具策略、上下文附件、worktree 检查）一律用打开时的规范目录，别名改指向后不漂移 | `TestHBS08R_AliasRetargetKeepsDesktopPathsOnTheOpenProject` |
| HB-D09 | Start 的 Host 调用内 Core 构造 provider：`credentialResolver` 不再二次取 `r.mu` 读锁，排队的写者不会与之死锁 | `TestHBS08R_StartProviderFactoryDoesNotDeadlockAQueuedWriter`（未修复时超时） |
| NEON-F01 | 经回执对账的三类 INTERNAL 拒绝保留类型化原因（`start-refusals.json` / `desktop-errors.json` 本地化），不降为通用错误 | `TestHBS08R_ReconciledStartRefusalsKeepTheirTypedReason`；`error-presentation.test.ts` |
| HB-D11 | 组合框新建会话：Core 不能承载的输入（超长目标等）在写之前拒绝；已写入但行读失败时仍以其 id 与目标回答，不谎称失败 | `TestHBS08R_ComposerCreateRefusesWhatCoreCannotCarry`、`TestHBS08R_CreatedSessionKeepsItsIdentityWhenTheRowReadFails` |
| HB-D02 | Hub 流的应用游标：流内出现空洞（缺号、应用失败、持有溢出）时以已应用游标重放历史（有界：每 60 s 至多 3 次），不再由视图读取把游标推过只在流里出现的事件 | `useHubStream.test.ts`（12 例）、`useAgentHub.recovery.test.ts`"replays the lost applied steer…" |
| HB-D03 | **部分修复，余项交 Core（`DT04-CR-16`）**。本轮在 Core `9ccc2007` 上用审核者探针复现：持久的 `agent.steer.applied` 被 Core 的 journal 白名单去掉 `commandId`，只剩 `steerSeq` / `requestSeq`，命令结果也不返回 `steerSeq`，Desktop 无契约字段可关联。Desktop 侧：收到不可关联的 applied 时，把该会话"已排队"的行改为"状态未知"（不按顺序或时间猜测哪条被应用）；流重置后同样标为未知并说明事件可能丢失 | `useAgentHub.recovery.test.ts`"marks the session's queued steer unknown on an applied steer Core does not identify"（载荷取自审核日志）、"marks a queued steer unknown…"；审核探针 `TestIndependent_HostSteerAppliedKeepsCommandIdentity` 仍失败（Core 缺口，预期） |
| HB-D04 | 删除 / 清理对话框：上一个会话迟到的检查结果不再填入另一会话的对话框 | `WorktreeCleanupDialog.test.tsx`"never lets a late inspection of the previous session…" |
| HB-D05 | 工具策略草稿绑定其编辑时的策略 revision 与基线；保存发送草稿自己的 revision；读到更新的策略时只把本人的改动重放到 Core 当前策略上（`rebasePermissions`），不撤销他处的限制；策略读到之前不允许编辑 / 保存 | `ToolPermissionsPanel.test.tsx` 4 例（返回面板重放、拒绝后重放、读前不保存、重放规则） |
| HB-D06、NEON-F03 | Timeline 任务的 Stop 显示 Core 的 `StopOutcome`（其他进程、已变化、未知、截断、无运行），未知 / 截断为 alert；操作错误显示在 Stop 按钮旁 | `useAgentHub.recovery.test.ts`"shows a worker Stop's outcome"（5 种）、`TaskDetail.test.tsx` |
| HB-D07 | 审批已成立而 Start 结果未知（`start outcome unknown`）：收件箱行与对话都说明"运行可能已开始"，重读状态，不重发审批或 Start | `PulseInbox.test.tsx`、`useAgentActions.test.ts` 各 1 例 |
| HB-D08 | 子会话（`parentSessionId` 或行 `kind: child`）不再提供页面栏 Start / Resume 与结果区 Retry（Core 对其直接 Start fail-closed，HB-RC3-05）；改为说明须从父会话的任务重新开始。顶层会话不变 | `PageBar.test.tsx`、`ThreadOutcome.test.tsx` |
| HB-D13 | All Sessions 合并：Core 报告 live 窗口还有更多（`sessionsMore`）时，即使窗口短于 100 行也视为不完整，窗口之外的旧会话不当作已删除 | `sessions-model.test.ts`"in a short window Core says is incomplete…" |
| HB-D14 | Hub 的 retry 无法保留原 Host Start 的全部限制（`maxSteps` / `maxToolCallsPerStep` / `maxTokens` / `toolDenylist` 等）：Desktop 后端在询问 Core 之前拒绝顶层会话的 Hub retry（`retry_in_thread`，无 run、无 journal、无会话变化）；Timeline 对顶层 Agent 引导“在对话中继续”，对话中明确提示以当前运行设置开始新回合且须用户手动确认（绝不声称继承原运行上限）；子 Agent 同样阻断直接 Hub Retry（见 SR-09）。DFR-01 生命周期测试改用带显式上限的 Hub `start`。忠实保留原运行限制的 Retry 已正式登记为 Core 需求 `DT04-CR-17` | `TestHubControlPlaneDrivesARealRun`、`TestSR08_TopLevelHubRetryRefusalIsHonest`、`ThreadOutcome.sr08.test.tsx`、`AgentDetail.test.tsx` |
| HB-D15 | All Sessions 截断：读到的行数超过 5,000（最后一页跨界且无下一页）也报告 `capped` | `useAllSessions.test.ts`（恰好 5,000 / 跨界 / 有下一页三种边界） |
| NEON-F05 | `frontend-call-map.json` 重新生成（补 `GetHealth`，193 项）并加一致性测试；本记录 §4.15 `temperature` 归因更正；归档运行中会话的 `RUN_HELD` 映射为 `ErrArchiveActive`（其他补丁为 `ErrRunHeld`），命中本地化文案 | `TestHostBaselineManifestsListTheSameBindings`（未重新生成时 192 vs 193）；`TestV12ArchiveOfARunningSessionWritesNothing` |
| NEON-F06 | ①`host_allowlist_test.go` 写明 AST 遍历的盲区与现存的每个间接接缝；②`EventsHistory` 对 `SchemaVersion > hostapi.SupportedEventSchema` 的页整体拒绝（`ErrEventSchemaUnsupported`）；③Hub 视图与 worker 消息轮询失败后退避重读（3 s 起翻倍，30 s 封顶），不再永久停止；④`execution-capability.ts` 的进程级缓存保持 HP-P4 迁移时移除（未改） | ②`TestHostEventsHistoryRefusesANewerEventSchema`（Core 1.2 只发 schema 1，页在测试中构造）；③`useAgentHub.recovery.test.ts`"keeps polling the view after a failed read…" |
| NEON-F04 | 证据闭环：统一回归在干净候选上采集（每个日志带 commit、`git status --short` 与 `dirty` 标记），TAB-01 以真实 Core 打包探针 `m1-s0/15-running-close-reopen` 补测 | 见工作区 `bench/evidence/desktop-hb-s08-remediation-20261202/`（Round 1）与 `bench/evidence/desktop-hb-s08-remediation-round2-20261202/`（Round 2）（`HBS08-NEON-R-F01` 修正原无效 `§4.21` 指向） |

不在本轮：HB-D03 的精确关联（`DT04-CR-16`，需 Core 合同）；HB-D14 的忠实 retry（`DT04-CR-17`，需 Core 合同）；`execution-capability.ts` 缓存（HP-P4）。

### 4.21 HB-S08 第二轮整改（SR-01～SR-09，候选 `d532569` 之后）

承接 GPT-6.2 Sol 独立工程复审 `f82c38c`（`HB_S08_SOL_REMEDIATION_REVISE_REQUIRED`，提出 `SR-01`–`SR-09`）与 Gemini Neon 独立复审 `78b1f89`（提出 `HBS08-NEON-R-F01`）。本轮由 Gemini Neon XHigh 担任实施者完成全部 9 个工作包（A–I）生产修复与红→绿验证，**全部为实现者自验，不自签独立 PASS，须交 GPT-6.2 Sol 独立复验**。完整逐项台账、红/绿原日志、Sol 复现探针复跑日志与打包 WKWebView 探针结果位于工作区 `bench/evidence/desktop-hb-s08-remediation-round2-20261202/`。

| 工作包 | Finding | 关键生产修复 | 对应回归 |
|---|---|---|---|
| A | `SR-01`（P1，含 `HB-D01` / `NEON-F02` / `LIFE-01/02`） | `Runtime.OpenWorkspace` 同目录 Debug 重建在 `r.mu.Lock()` 下通过 Host `ActiveRuns` 原子复核空闲态，发现并发准入即中止切换并释放候选；`startDebugEmbedded` / `StartProposedTask` / `ControlHub(start/retry)` 持 `r.mu.RLock()` 覆盖准入；`App.OpenWorkspace` 与 `App.shutdown` 以 `lifecycleMu` 串行化并加 `closed` / `generation` 保护 | `sr01_lifecycle_test.go`、`app_sr01_lifecycle_test.go`（`-race`） |
| B | `SR-02`（P1，含 `HB-D02` / `NEON-F06`） | `useHubStream` 首次 `StartHubEvents` 失败后清流态并按指数退避重连；`App.StartHubEvents` 先开新流再停旧流（失败保留原健康流、成功门控切换无重叠）；`useAgentHub` 分离错误槽、`WorkerMessages` 逐页提交游标不丢页且不覆盖旧页；静默流周期性经 `events.history` 有界补偿尾部丢通知 | `app_sr02_hub_test.go`、`useAgentHub.sr02.test.ts` |
| C | `SR-03`（P2，独立于 Core `DT04-CR-16`） | `useAgentHub` 按 session 记录未标识 `agent.steer.applied` 代次与 `onLost` 代次；在途 steer 若在 `ControlHub` 返回前已收到未标识 `applied` 或发生流重置，则以 `unknown` 入行（不按顺序/时间猜测），后续新 steer 保持独立 `queued`，切换 `rootSessionId` 清空状态 | `useAgentHub.sr03.test.ts` |
| D | `SR-04`（P2，含 `HB-D04`） | `WorktreeCleanupDialog` 绑定 `(workspace, sessionId, mode, instance, inspectSeq)` 完整操作身份（同会话 `remove`↔`delete` 切换立即隔离并重检）；已提交的 `deleteSession`/`removeSessionWorktree` 在对话框已关闭后仍按同工作区通知父级清理 Tab/列表/状态，且不误关其他会话对话框 | `WorktreeCleanupDialog.sr04.test.tsx` |
| E | `SR-05`（P2，含 `HB-D07` / `APR-01`） | `approveGateAndContinue` 将 `onApproved` 展示刷新异常与已提交审批及后续 `startAgentRun` 解耦，引入 `GateStartError` 区分 6 种状态；`useAgentActions` 与 `useGateApprovals`（PulseInbox）在 `StartOutcomeUnknown` 后主动触发权威工作区/会话状态对账（`bridge.state()` + `workflowSummary`） | `workflow-gate.sr05.test.tsx` |
| F | `SR-06`（P1，含 `HB-D11` / `SES-01`） | `CreateSessionWithRuntime(worktree)` 写前执行只读 Git/HEAD 预检（非 Git/无提交/无效基线零写入）；若写后 `AttachWorktree` 仍失败则通过 `Session.WorktreeError` 返回已持久化 Session ID 与失败原因（更新 `wails-binding-baseline.json`），前端绑定并导航到该会话、提示失败原因且绝不静默本地自动启动 | `app_sr06_creation_probe_test.go`、`sr06_worktree_create_test.go`、`useAgentActions.sr06.test.ts` |
| G | `SR-07`（P2，含 `HB-D13` / `HB-D15`） | `useAllSessions` 增加按工作区与请求代次记录的 `forget` tombstone（在途分页不再复活已删会话），并在 `mergeSessions` 合并 `live` 后强制执行 `SESSIONS_MAX=5000` 裁剪与 `capped` 判定 | `useAllSessions.sr07.test.ts` |
| H | `SR-08`（P2，含 `HB-D14` / `HBS08-NEON-R-F01`） | 修正 ZH/EN 文案与 `hub.go` 拒绝文本，诚实说明在对话中以当前设置继续新回合、须用户显式点击确认且不继承原运行 Token 上限或单次工具禁用列表；在 `CORE_REQUIREMENTS_REGISTER.md` 正式登记 `DT04-CR-17`；补齐 `host_allowlist_test.go` 间接接缝清单与本文档 `§4.21` 指向 | `sr08_hub_retry_test.go`、`ThreadOutcome.sr08.test.tsx` |
| I | `SR-09`（P2，含 `HB-D08`） | 统一子会话直接执行入口拦截：`AgentDetail` 隐藏子会话 Hub Retry；`ThreadComposer` 为子会话呈现只读提示（保留运行中 Stop）；`useAgentActions` 阻断子会话 Start/Continue/Retry/Review；后端 `ControlHub` 前置拒绝子会话 `retry`/`start`（`child_requires_parent`），完整保留父级 `StartProposedTask` 与子会话只读/Stop | `sr09_child_guards_test.go`、`sr09_child_guards.test.tsx`、`AgentDetail.test.tsx` |

### 4.22 HB-S08 第三轮整改（工作包 A–E，候选 `561458e` 之后）

承接 GPT-6.2 Sol Round 2 独立复验 `9d58049`（`HB_S08_SOL_ROUND2_REMEDIATION_REVISE_REQUIRED`，提出 `R2-SOL-01`–`R2-SOL-05` 及若干子审查边界）。本轮由 Gemini Neon XHigh 担任实施者完成工作包 A（Workspace 资源所有权）、B（事件可靠性与有界重连）、C（跨 Workspace 删除与墓碑投影）、D（审批隔离与 Review 草稿保护）、E（Worktree 创建工作区固定），并正式登记 `DT04-CR-18`。**全部为实现者自验，不自签独立 PASS，须交 GPT-6.2 Sol 独立复验**。完整逐项台账、红/绿日志、Sol Round 1 & Round 2 原样探针复跑日志与打包 WKWebView 探针结果位于工作区 `bench/evidence/desktop-hb-s08-remediation-round3-20261203/`。

| 工作包 | 覆盖项 | 关键生产修复 | 对应回归 |
|---|---|---|---|
| A | `R2-SOL-01`（P1）、A2–A5（`SR-01` / `HB-D01` / `NEON-F02` / `LIFE-01`） | 为 Hub 事件流、PTY 终端与 runtime 事件转发器引入统一 `WorkspaceOwner` generation 所有权；`App.OpenWorkspace` 收尾仅清理 `< newOwner.Generation` 的旧资源，不破坏新发布的 B 资源；`Runtime` 跟踪 `activeHandoffs` 阻断交接中同目录 Debug 重建（不跨 20s 等待持有读锁）；消除同目录 Debug 推测性候选创建并在 `CORE_REQUIREMENTS_REGISTER.md` 登记 `DT04-CR-18`；`StopHubEvents` 引入 `hubStopEpoch` 拦截晚返回订阅 | `app_r3_ownership_test.go`、`r3_ownership_test.go`（`-race`）、Sol `app-round2.go.txt` |
| B | `R2-SOL-02`（P1）、`R2-SOL-03`（P2）、B3–B5（`SR-02` / `SR-03` / `HB-D02` / `HB-D03` / `NEON-F06`） | `useHubStream` 改为单所有权直连与有限自动重连预算（`MAX_AUTO_RECONNECT_ATTEMPTS = 5`），耗尽后进入显式降级轮询并提供手动 `reconnectStream`；`useAgentHub` 跨 History/Live/重连/reset 维护有界 durable 事件去重集（4096）防止旧 `agent.steer.applied` 重放污染新 Steer；`EventsHistory` 补齐 `hostclient.Tracker` 同构 fail-closed（`ErrEventTypeUnsupported` / `ErrEventCursorSchemaUnsupported`）且前端拒绝时不推游标；超过 5 页历史保留第 5 页游标并按有界续读定时续跑；`WorkerMessages` 对未 `acked` 消息从 `oldestUnackedSeq - 1` 原地刷新 `delivery` 并在全部 `acked` 后恢复增量轮询 | `r3_events_test.go`（`-race`）、`useAgentHub.r3.test.ts`、Sol `state-round2.review.test.ts` |
| C | `R2-SOL-04`（P2）、`R2-SOL-05`（P2）、C1–C3（`SR-04` / `SR-07` / `HB-D04` / `HB-D13`） | `WorktreeCleanupDialog` 严格校验 `workspace`、`workspaceGeneration` 与 `inspectedOwner`（含 `checkoutPath`），切出 workspace 立即失效关闭，同项目通过 1-arg `onCompleted`、跨项目通过 `onCrossWorkspaceDeleted` 隔离；`useSessionMaintenanceActions` 增加单调 `workspaceGenRef` 防止 A→B→A 晚到刷新回写并立即从 active `workspaceState` 裁剪已删 ID；`useAllSessions` 对 `fetched` 与 `live` 合并前均过滤每工作区有界 LRU tombstone，仅在更新代次 live 与完整分页均缺失且无旧在途加载时淘汰 | `r3_delete_projection.test.tsx`、Sol `state-round2.review.test.ts` |
| D | D1–D3（`SR-05` / `SR-09` / `HB-D07` / `HB-D08`） | `useAgentActions` 引入 `(workspace, sessionId, epoch)` 所有权快照隔离跨线程及 A→B→A 审批回调；`reconcileAuthoritative` 与 `useSessionRuntimeState.refreshCurrent` 改为 `Promise.allSettled` 独立回读（`bridge.state()` 失败不再阻断 `workflowSummary` 刷新）；`sendReviewInstruction` 返回显式 `ReviewInstructionOutcome`，`ReviewWorkspace` 仅在 `sent` 时清空草稿，子会话拦截或失败时保留草稿并展示拒绝原因 | `r3_approval_isolation.test.tsx` |
| E | E1–E3（`SR-06` / `HB-D11`） | `CreateSessionWithRuntime` 固定单一 `workspacePin` 贯穿 preflight → create → attach → row 回读，跨切边界分别返回 `ErrWorkspaceChanged`（create 前零写入、create 后保留 A 真实 ID + `WorktreeError`、attach 中线性化于 A 引擎，对 B 零写入）；`preflightWorktree` 改用 `git rev-parse --git-dir` 支持 bare 仓库并将精确 `"-"` 映射为 `"@{-1}^{commit}"`，同时维持旗标注入零写入拒绝 | `r3_worktree_binding_test.go`（`-race`） |

### 4.23 HB-S08 第四轮整改（工作包 A–F + Core 阻塞 G，候选 `bff7f82` 之后）

承接 GPT-6.2 Sol Round 3 独立复验 `155d59b5`（`HB_S08_SOL_ROUND3_REMEDIATION_REVISE_REQUIRED`，提出 `R3-SOL-01`–`R3-SOL-07` 与两项观察项 `R3-SOL-O1`/`O2`）。本轮由 Gemini Neon XHigh 担任实施者完成 Desktop 侧全部 6 项修复（工作包 A–F）并如实保留 `R3-SOL-03` 的 Core 门禁阻塞（`BLOCKED_BY_CORE_DT04_CR18`，不改 Core、不绕过 Core Scheduler）。**全部为实现者自验，不自签独立 PASS，须交 GPT-6.2 Sol 独立复验**。完整逐项台账、红/绿原日志、Sol Round 1–3 全量原样探针复跑日志与打包 WKWebView 探针结果位于工作区 `bench/evidence/desktop-hb-s08-remediation-round4-20261203/`。

| 工作包 | 覆盖项 | 关键生产修复 | 对应回归 |
|---|---|---|---|
| A | `R3-SOL-01`（P1，含 `R2-SOL-02` / `SR-02` / `HB-D02`） | `useHubStream` 仅在真实收到有效事件进展或流健康存活满 30s 后才重置失败预算；单独 `Opened`、重复 `Opened`、`Opened→Resync/Reset` 循环不重置失败计数且连续 resync 计入有限上限（`MAX_AUTO_RECONNECT_ATTEMPTS = 5`）；`manualReconnect` 单所有权防重叠订阅；按 `(workspace, workspaceGeneration, rootSessionId)` 独立分配全新预算 | `useAgentHub.r4.reconnect.test.ts`、Sol R3 `reconnect-reset.review.test.ts` |
| B | `R3-SOL-02`（P1）、`R3-SOL-O1`/`O2`（`SR-05` / `HB-D07` / `APR-01`） | `useSessionRuntimeState` 用 4 个独立域归属槽位（`messages` / `workflow` / `subagents` / `checkpoints`，各自绑定 `{workspace, workspaceGeneration, sessionId, selectionEpoch}`）替换单一 `dataSessionId` 门控，B 的 `workflowSummary` 成功而 `messagePage` 失败时结构上不可能把 A 的 transcript 展示给 B；同步加固 `useAgentActions` / `useConversation` / `useGateApprovals`（按 `(workspace, workspaceGeneration)` 隔离）、`ReviewWorkspace`（按 session 有界草稿表 `O1`）与 `app.go` 运行时事件转发器（校验 `isClosed()` 与 `Generation()` `O2`） | `r4_thread_isolation.test.tsx`、Sol R3 `round3-boundaries.review.test.ts`（partial approval） |
| C | `R3-SOL-04`（P2，含 `R3-B3` / `R3-B4`） | `useAgentHub` 区分终态契约拒绝（schema/type/cursor/permission 仍 fail-closed 重置且不跳页）与瞬时传输/服务错误（保留上次成功已应用游标如 `c6`、不触发 `handleHistoryReset`，以有界指数退避在无新 Live 通知时自动续读恢复，超限停止并支持手动 `refresh()` 从 `c6` 续读） | `useAgentHub.r4.history_dedup.test.ts`、Sol R3 `round3-boundaries.review.test.ts`（history） |
| D | `R3-SOL-05`（P2，含 `R2-SOL-03` / `SR-03` / `HB-D03`） | 将未标识 `agent.steer.applied` 的去重表（`seenUnidentifiedSteerApplied`，上限 4096）与普通持久事件去重表（`seenDurableEvents`）完全隔离，按 `(workspace, workspaceGeneration, root, schema, session)` 建键；海量非 Steer 填充事件绝不淘汰旧 Steer；>4096 条独立未标识 Steer 饱和时拒绝静默 FIFO 淘汰，诚实上报 `eventsLost` 并将未知态显式暴露 | `useAgentHub.r4.history_dedup.test.ts`、Sol R3 `round3-boundaries.review.test.ts`（dedup） |
| E | `R3-SOL-06`（P2，含 `R2-SOL-05` / `SR-07` / `HB-D13`） | `useAllSessions` 对 `absentFromLive` 改为双向追踪（旧 `live` 回流立即清零），且淘汰前必须满足当前 `live` 与 `fetched` 均不含该 ID；超 `TOMBSTONE_MAX = 2000` 时优先裁剪非活跃条目并令旧在途分页失效，若活跃投影内已删条目仍超限则立即失效不可信旧快照并触发权威重载，绝不静默丢弃保护导致已删会话复活 | `useAllSessions.r4.test.ts`、Sol R3 `round3-boundaries.review.test.ts`（tombstone x2） |
| F | `R3-SOL-07`（P2，按 P1 数据风险处理，含 `R2-SOL-04` / `SR-04` / `HB-D04`） | 端到端贯通 `WorkspaceState.workspaceGeneration`、桌面侧 `WorktreeInspection`（附加 `workspace`/`workspaceGeneration`/`inspectionToken`）与 `WorktreeCleanup`（附加 `expectedWorkspace`/`expectedWorkspaceGeneration`/`expectedCheckoutPath`/`expectedOperation`/`inspectionToken`）；`App.DeleteSession` / `App.RemoveSessionWorktree` 在 Wails 边界 fail-closed 强制要求绑定，并在 `Runtime.mu.RLock()` 内原子校验全部归属字段（不向 `MIGRATED_HOST` 引入直连 Core 调用，`directAllowlist` 与 193 项绑定基线通过），跨工作区同 `sessionId` 切换 A→B、A→B→A 代际变更、operation/checkout 漂移均以 `ErrDeleteTargetStale` 拒绝且对新工作区 B 发出 0 个变更请求；`WorkspaceOverlays`/`WorktreeCleanupDialog`/`TimelineView`/`useNeedsYou`/`App` 全链透传 `workspaceGeneration` | `r4_delete_binding_test.go`、`r4_delete_binding_app_test.go`（`-race`）、`r4_delete_binding.test.tsx` |
| G | `R3-SOL-03`（P1 门禁，**`BLOCKED_BY_CORE_DT04_CR18`**） | 维持不改 Core 边界；已在 `CORE_REQUIREMENTS_REGISTER.md` 将 `DT04-CR-18` 升级为 P1 Core Blocker；Sol `scheduler-failed-open.review.go.txt` 保持如实复现与记录，待 Core 提供 `DeferScheduler` / 显式 `StartScheduler` 后再解除 HB-S08 门禁 | `10b-core-blocked-r3-sol-03.log`（预期 Core 阻塞） |

### 4.24 HB-S08 第五轮整改（工作包 D：破坏性目标身份，候选 `21904818` 之后）

承接 Round 4 冻结候选 `21904818`（Core `9ccc200`）与 DT-04 消费者不变量第 4 条。**全部为实现者自验，不自签独立 PASS，须交独立复验**。证据与契约缺口见 `bench/evidence/desktop-hb-s08-remediation-round5-20261203/`。

| 覆盖项 | 事实（Core `9ccc200`） | Desktop 修复 | 回归 |
|---|---|---|---|
| 删除/移除的已知过期目标 | `runtime/worktree_safety.go` `planCleanup`：`opts.Discard` 的 head/digest 比较只在 owner 分支且 `Discard != nil` 时发生；`Role == ""`（local 会话）在比较 digest **之前**直接返回 `Action "none"`；`DeleteSessionRequest` 只有可选 `head`/`digest`（`WorktreeDiscard`），没有会话/checkout 身份 CAS | `WorktreeCleanup` 增加 Desktop 自有 `expectedHead`/`expectedStatusDigest`；`validateInspectedCleanup` 在派发前要求：discard 仅限 `owner` 且 head/digest 必须等于 Desktop 签发检查；移除仍存在的 owner checkout 必须携带检查得到的 head/digest；discard 与 keepBranch 互斥 | `TestR5DeleteRefusesDiscardForNonOwnerBeforeDispatch`、`TestR5DeleteRefusesDiscardDigestNotFromInspectionBeforeDispatch`、`TestR5DeleteRequiresInspectedHeadAndDigestForOwnerRemoval`、`TestR5AppRefusesOwnerRemovalWithoutInspectedIdentity`、`TestR5AppRefusesDiscardForLocalSession` |
| 派发前已知变化的检查 | 同上：Core 只在自身租约内重新检查，Desktop 无身份 CAS | Embedded `Remove` 缝在派发前重新 `InspectSessionWorktree` 并比较 `role`/`owner`/`path`/`branch`/`exists`/`registered`/`branchExists`/`head`/`statusDigest`/`uncertain`，任一差异即 `ErrDeleteTargetStale` 且 0 次派发 | `TestR5RemoveRefusesChangedHeadBeforeDispatch`、`TestR5RemoveRefusesLocalToWorktreeDriftBeforeDispatch` |
| Host-only `Delete` 可观察的漂移 | `session.delete` 请求不含运行时种类或 checkout 身份；`SessionRow.Runtime`（`kind` + 受约束的 `branch`）是 Host 唯一可读的权威运行时身份 | 带 `inspectionToken` 时派发前读 `sessions.read`（`GetSessionRow`），`deleteRuntimeDrift` 比较运行时种类与 **worktree branch**：已知不同即拒绝；owner 目标的 branch 读不到时 fail-closed（borrower/uncertain 不触盘故放行）；`NOT_FOUND` 交由 Host 自身删除（`cleanup_pending` 必须可续），其他读失败即停止；不引入 Engine 直连 | `TestR5DeleteRefusesChangedCheckoutBeforeDispatch`（Round 4 保存探针 `delete-round4.review.go.txt` 场景）、`TestR5DeleteRefusesWorktreeToLocalDriftBeforeDispatch`、`TestR5DeleteRuntimeDriftComparesHostBranch`、`TestR5DeleteRefusesHostBranchNotNamedByInspectionBeforeDispatch` |
| 前端确认面 | — | `InspectedWorktreeOwner` 携带 `role`/`head`/`statusDigest`；`buildBoundWorktreeCleanup` 附带 `expectedHead`/`expectedStatusDigest`；`discardAllowedForRole` 使非 owner 目标既不展示 discard 也不发送 discard | `worktree-cleanup.test.ts`、`WorktreeCleanupDialog.test.tsx` |
| 预派发停止的对外处置 | — | `staleTargetRefusal` 把 Desktop 自己的 `ErrDeleteTargetStale` 转成既有 `WorktreeRefusalStale` outcome（其余错误保持为错误）：陈旧停止没有尝试任何变更，对话框据既有回退文案提示「没有删除任何内容」并重新 inspect，用户无需关闭重开。`App.DeleteSession`/`App.RemoveSessionWorktree` 签名不变，Wails 绑定数不变 | `TestR5DeleteRefusesChangedCheckoutBeforeDispatch`、`r4_delete_binding_test.go`/`r4_delete_binding_app_test.go` 的 `wantStale` 断言 |
| 契约缺口（**未关闭**） | 普通清理不在 mutation 锁内比较确认时的 checkout 身份；local 分支可忽略 `Discard` | Desktop 的 Delete / Remove 分别签发检查凭证；已知漂移返回 `stale`。仍须由 Core 提供原子目标前提；`PARTIAL_BLOCKED_BY_CORE_DT04_CR19` | `TestR5RefusesOperationMismatchBeforeDispatch`；`CORE_REQUIREMENTS_REGISTER.md` |

**边界**：Desktop 预检查不是 Core 锁。`DeleteSession` 继续走 `MIGRATED_HOST`，`RemoveSessionWorktree` 保留已登记的 Embedded 路径。Core 对清理实施自身 run lock、worktree lease 和 discard 比较；这些不能替代对 Desktop 确认目标的原子比较。Wails 仍为 193 个方法。

### 4.25 HB-S08 Round 5 定向整改（`OPUS-R5-D01`、`OPUS-R5-A01`，候选 `975a1a51` 之后）

承接 Opus Round 5 独立审核 `02f1d28d` 登记的两项 Desktop 缺陷（Core `9ccc200` 不变）。**全部为实现者自验，不自签独立 PASS，须交独立复验**。证据见 `bench/evidence/desktop-hb-s08-targeted-closure-opus-20261203/`。

| 覆盖项 | 缺陷 | Desktop 修复 | 回归 |
|---|---|---|---|
| `OPUS-R5-D01`（P1）Host-only `Delete` 的目标漂移 | 用户按检查 I 确认 KeepBranch 后，owner checkout 出现被忽略文件（如 `.env`）；Host 行只有运行时种类与 branch，看不到 head/digest，确认原样到达 Core，Core 矩阵接受带 ignored 的 KeepBranch 并删除目录 | 对话框在 Delete 前经已登记的 `InspectSessionWorktree` 重读 Core 检查；`bindWorktreeInspection` 把每次重读与**重读开始前**已签发的同 owner 记录比较（`worktreeIdentityDrift`）：目标不同即删除该记录，相同则标记已重读。`DeleteSession` 只接受「存在且已被确认后启动的读取验证未变」的凭证，否则 `stale`、0 次派发；接受即消耗该次重读（`consumeRereadConfirmation`），Host 拒绝后再次发送同一凭证须重新读取。发送的始终是用户确认的凭证，不是重读结果；重读失败即报错、不删除；`stale` 后对话框显示最新检查并等待新选择，不自动重发；`DeleteSession` 仍不直连 Engine | `r5_delete_reread_test.go`、`r5_delete_reread_matrix_test.go`（未跟踪文件、已跟踪改动、HEAD 变化、同分支 checkout 移动、默认清理、Discard、local↔worktree、授权撤销与一次重读只用一次）、A/B 同 Session ID、A→B→A、operation 混用（均含重读）、`WorktreeCleanupDialog.test.tsx` |
| `OPUS-R5-A01`（P2）完整快照被单行补丁作废 | 所有 `WorkspaceState` 写入共用一个序号：Stop 后先完成的单行补丁（`interrupted`）使更早发出的权威 State 快照被丢弃，`activeRuns` 停在旧值，线程显示仍在运行 | 完整快照（值）与局部补丁（函数）分开提交边界：快照只被更新的快照取代；补丁按原规则被任何更晚提交取代。迟到快照安装时，把其发出后才提交的补丁按序重新叠加（删除剪除、新建行、行补丁均保留）；行冲突以 Core `updatedAt` 取较新者，不以请求完成顺序代替数据版本。最多保留 64 个补丁，超限时抬高快照下限，更早的快照被拒绝而不是缺补丁安装。Owner 切换清空补丁。生产中唯一的函数式 `setWorkspaceState`（`useSessionMaintenanceActions.ts:83` 删除剪除）经 controller `setState` 取新序号与 owner，属提交边界内的删除事实补丁 | `useWorkspaceController.a01.test.ts`、`useWorkspaceProjection.r5.test.ts`、`workspaceCommit.a01.composition.test.tsx`（Controller、线程读取、运行时通知、Agent 操作与会话维护的生产组合：Stop 两种完成顺序、生命周期通知竞争、线程与 State 反序、部分失败、删除与在途 State、A→B 同 Session ID、普通 State 回读不换 owner、A→B→A、审批回读、Stop 后 Continue/Retry/Review 可用） |

**协议变化**：`DeleteSession` 的检查凭证必须在其后一次 `InspectSessionWorktree` 验证后才可使用，且每次 `DeleteSession` 消耗一次重读；只检查一次即删除、或在一次重读上发送第二次 Delete 的调用返回 `stale`。Round 4 原样探针 `delete-round4.review.go.txt` 第 37 行（单次检查后直接删除应到达授权边界）因此不再成立，同一场景加上重读后仍恰好一次到达边界（`TestR5DeleteRefusesChangedCheckoutBeforeDispatch`）。

**边界**：重读与派发之间仍有窗口，Desktop 重读不是 Core 锁；该窗口及普通清理的原子目标前提仍归 `DT04-CR-19`（`PARTIAL_BLOCKED_BY_CORE_DT04_CR19`）。Wails 仍为 193 个方法。

### 4.8 尚未完成

- `EMBEDDED_TRANSITION`：生命周期 owner（`OpenWorkspace`、`PickWorkspace`，HP-P2 Daemon 客户端退役）；`ResumeRuntimeEvents`（仅时间线搜索，`DT04-CR-13`）；`GetHealth`（`DT04-CR-14`）。
- 登记的预派发：带 `delegation` 的 `UpdateSessionUI`（Core V12-01 P2）、带 Debug 的 `StartAgent` / `ContinueAgent`（HP-P4 `agent_debug`）。
- **HB-S08 Core 阻塞门禁**：`DT04-CR-18`（`R3-SOL-03`，`BLOCKED_BY_CORE_DT04_CR18` — Core `9ccc2007` `lcx.Open` 返回前无条件启动 Scheduler 并执行 `applyMissed`）。
- **HB-S08 Gate A 剩余部分阻塞**：`DT04-CR-19`（`PARTIAL_BLOCKED_BY_CORE_DT04_CR19`，Core 缺少清理目标身份的原子比较）。
- 其他待 Core 处置：`DT04-CR-03` / `04` / `05` / `07` / `10` / `11`（丰富删除对话框）/ `12` / `13`（搜索）/ `14` / `15`（未发布类型的类别）/ `16`（steer 精确关联）/ `17`（忠实 Hub Retry）。
- 独立审核：§4.12、§4.13、§4.21、§4.22 已有独立审核记录；§4.23（`bff7f82..` Round 4 候选）全部为实现者自验，待 GPT-6.2 Sol 独立复验。HB-S08 的接受与 HP-P2 准入由 Owner / 规划者裁定，Desktop 不自签。
