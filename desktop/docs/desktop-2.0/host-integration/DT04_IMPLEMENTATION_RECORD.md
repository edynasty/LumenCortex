# DT-04 实施记录：Embedded Host Adapter 与 HB-S08 消费者联调

日期：2026-12-02。分支 `feat/desktop-2.0-dt04-host-integration`（工作树 `wt/desktop-2.0-dt04-host-integration`），自 `3daabe3` 分出。Core 只读参照 `wt/core-hp-p1c-consumer-1ef291d`（detached `1ef291d`）。实现者：Opus（实施与工程自验）；本文不含任何独立 PASS。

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
| `ReadWorkspaceFile` | **MIGRATED_HOST**：`files.read` | `FileView` 与 `WorkspaceFile` 字段一一对应（path / revision / size / binary / content / bom / eol）。码映射：`NOT_FOUND`→不存在；`INVALID_ARGUMENT`→非普通文件；`PAYLOAD_TOO_LARGE`→过大；`PERMISSION_DENIED`→仅当新鲜握手证明能力仍被授予时才算"受保护"，否则原样作为错误返回（撤权不是文件属性） |
| `ListSessions`、`GetSession` | **BLOCKED**（`DT04-CR-01`） | 迁移会丢失模型、运行时徽标、委托、错误原因、用量 |
| `UpdateSessionUI` | **BLOCKED**（`DT04-CR-02`） | 请求无 `delegation`，响应缺字段 |
| `GetSubagentTree` | **BLOCKED**（`DT04-CR-03`） | 节点无 mode / runtime / delivery / review / usage |
| `Plugins` | **BLOCKED**（`DT04-CR-04`） | 无 `importSource`（会话导入入口失效）与错误 / 状态字段 |
| `SessionReadWorkspaceFile` | **BLOCKED**（`DT04-CR-05`） | `ErrWorktreeMissing` 落为 `INTERNAL`，"工作树已删除"状态会丢 |

BLOCKED 绑定保持原 Embedded 直连、行为不变，不做部分迁移，不在 Desktop 侧补造字段（缺口登记于 `CORE_REQUIREMENTS_REGISTER.md` §3.1）。

**行为差异（已接受、已记录）**：越出检出目录的路径（`../x`、指向外部的符号链接）原先是错误，现在与受保护路径同为"受保护的路径"：Host 对 `ErrProtectedPath` / `ErrPathEscape` 同码 `PERMISSION_DENIED` 且不区分（`DT04-CR-06`）。说明文案改为覆盖两类（`ideFileProtectedBody`）。**过渡调用**：过大文件的大小仍在 Host 答复 `PAYLOAD_TOO_LARGE` 之后读 `Engine.ListDir`（`DT04-CR-07`），登记为该绑定唯一的 `transitionCalls`，不替代读取本身。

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

### 3.5 尚未完成（DT-04c 及之后）

`DT-04c`（start intent / receipt / stop / approval / tool policy / message / task / events）尚未实施；`HB-S08` 正式证据目录尚未生成；`DT04-CR-01`-`07` 待 Core 处置。DT-04a/b 尚无独立审核。
