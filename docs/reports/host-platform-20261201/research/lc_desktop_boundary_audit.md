# LC Desktop 边界与设计 frontier：只读源码核查

日期：2026-12-01。范围：Core Stable Host Contract / Daemon 设计的 Desktop 侧输入。本文是**调查与建议**，不批准生产改动，不重开已验收的 Core RC3，不替代 Desktop 验收。

## 1. 基线、方法和结论

主审通过 CodeBridge 核实以下实际 HEAD；本子审读取对应的工作树源码及文档（另将必要文件复制到临时审计目录），未修改任何用户仓库、运行生产服务、读取凭证值或数据库，未运行测试。

| 基线 | Commit | Tree / 状态 |
|---|---|---|
| Core main / RC3 | `d0e631d4830ee82b2f1e91bc1367e8b1915928da` | `4d54c1941362fa81f0e6c0064db493ea86a09451`；保留既有 `AGENTS.md` 修改 |
| Desktop workbench，记为 W | `06e59fc782382ce404f5ba75c6cb0bf550d44427` | `0a30d7f469e0bf2ee00c5c168e7172f404d4df69`；干净 |
| Desktop harness，记为 H | `86ef5c3380f6dec75a421aacb139b52fe89b4013` | `b876d070081c2eeb55b6bbe5238831328a0f75f9`；干净 |
| Desktop main | `4a6c2f3ebae95f7832f32f2bcac3471047fae508` | 有既存改动；本审不以它替代 W/H，不写入 |

**结论：稳定契约有真实必要性，现有 Wails 单一入口也是可利用的迁移接缝。当前 Desktop 不只是调用 Core：它持有 Engine 和 RunSupervisor、注入凭证解析器、管理交互式 PTY，并把若干 runtime 类型直接暴露给前端。必须分别解决“类型/行为兼容”和“进程/资源寿命”两件事。仅把现有 Go 调用套成 RPC，不会自动做到退出 Desktop 后 Agent 继续运行。**

源码根：W/H 均位于 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-{workbench,harness}`。文中的 `H:path` / `W:path` 表示该精确基线内路径与关键符号。主审另核实 `runtime/workspace_file.go` 来自当前 Core main 原生读取，HEAD 为精确 RC3 且该文件无改动，因此其 host-read 实现已属于 RC3。其 `ReadWorkspaceFile` / `SessionReadWorkspaceFile` 与 Desktop 生产桥接是否接入是不同状态。

## 2. 当前进程和资源所有权

```mermaid
flowchart TB
  UI["Desktop React / TS"] --> Bridge["bridge.ts → Wails App"]
  Bridge --> Adapter["Desktop backend.Runtime"]
  Adapter --> Engine["Core Engine + RunSupervisor"]
  Adapter --> Cred["Core FileCredentialStore + ProviderFactory"]
  Bridge --> PTY["Desktop terminalManager / PTY"]
  Engine --> State["Core Session / Event / Job / Recovery"]
  Engine --> Services["Core LSP / DAP / MCP / Plugins"]
```

### 2.1 Engine 与运行生命周期

`H:internal/backend/runtime.go` 的 `Runtime` 直接持有 `*lcx.Engine`、`*lcx.RunSupervisor`、单一 `workspace` 字符串。`OpenWorkspace` 调用 `lcx.Open` 和 `lcx.NewRunSupervisor`，替换字段后关闭旧 supervisor 和旧 Engine；`Close` 同样关闭二者。`H:app.go` 的 `shutdown` 停止事件转发、Hub 流和所有 PTY，随后 `backend.Close()`。`quit.go` 的退出对话框明确告诉用户“退出会中止”运行，关闭唯一窗口也走退出请求。

因此当前 **单项目选择、Engine 生存期、Desktop 应用生存期存在直接绑定**。新 daemon 的多 Workspace 能力可以允许多个已授权 Workspace 的 Engine 同时存在，但不必因此推翻 Desktop `OD-03` 的单项目产品范围，也不必立即做多窗口 UI。Workspace 的“离开视图 / 取消附着”和“排空并关闭宿主资源”应成为不同操作；切换 UI Workspace 不能隐式杀死另一 Workspace 的 daemon-owned Run。

迁移的一个具体陷阱是请求取消。当前 `app.go` 多数调用传 `context.Background()`；Core `runtime/supervisor.go:startWithCapacity` 对普通 Start 保留调用方取消，只有内部 `opts.sessionTask` 路径在准入交接时进行特定解绑。RPC handler 若直接把请求 context 传普通 `Start`，请求返回或连接关闭可能取消已经接纳的运行。Host facade 必须定义“准入前取消”和“准入成功后由 daemon 所有的 Run”，复用现有 Core supervisor，并以显式执行控制处理后者。不能把 `context.WithoutCancel` 当作任意绕开取消/截止时间的通用补丁，更不能自行宣称现有公开 API 已具备该交接语义。

### 2.2 PTY 当前属于 Desktop，不能写成已有 Core 资源

`H:terminal.go` 的 `terminalManager` 调用 `exec.Command`、`pty.StartWithSize` 启动登录 shell，继承 `os.Environ()` 并增加 `TERM=xterm-256color`；内存 map 持有 `*exec.Cmd` 和 PTY 文件；每应用上限 8 个。输出以 64 KiB / 12 ms 批次经 Wails 发送，base64 保留任意字节；无可跨进程重启的持久终端身份、输出游标或重连协议。

`H:app_inspector.go:TerminalStart` 对 cwd 做 `EvalSymlinks` 与 Workspace 根内检查；`SessionTerminalStart` 使用 Core 返回的 Session checkout 根。**cwd 限制是启动目录检查，不是 shell 的文件系统沙箱**；终端仍是用户本机 shell。`app.go:shutdown/OpenWorkspace` 都调用 `CloseAll`。现代码关闭 PTY 后安排 2 秒延迟 kill，`pump/finish` 负责读取与回收；不能从这里推出所有孙进程都被完整回收或能跨 daemon crash 恢复。

建议在统一架构中明确最终归属为 daemon 的受控终端服务，但把现有 Desktop PTY 的迁移作为独立、可验收的阶段。daemon v1 的 Agent/Job 退出独立性不能自动扩张成 PTY 持久化承诺。过渡期若保留 Desktop-native PTY，应在 capability 与 UI 明示它随 Desktop 退出结束；这不产生第二套 Agent Runtime。该阶段仅可标记 execution-host 可用；要宣布完成包含 PTY 的正式 Daemon 目标，仍须完成相应所有权迁移与验收。后续迁移需补全授权身份、输入控制权、会话关联、输出流/背压、重连以及 lost 状态。不要把“用户本机终端”权限自然授予任意本地客户端、插件或模型工具。

## 3. 当前兼容性耦合的具体证据

### 3.1 类型和 API

`W/H:internal/backend/runtime.go` 同时 import `config`、`protocol`、`provider`、`runtime`。其中 13 个类型直接 alias 到 runtime：`Health`、`SessionInfo`、`Message`、`ShellResult`、`Event`、`ActiveRun`、`SearchResult`、`FileResult`、`GitStatus`、`GitDiff`、`GitActionResult`、`MessagePage`、`SessionUIPatch`。`AgentConfig.Debug` 也是 `*lcx.AgentDebugOptions`。Harness 另 alias `RuntimeEventQuery/Page`、`RunSnapshot`、`WorkerTree`、`RuntimeEventDetails`、`WriteLease`、DAP 控制及快照等类型，部分 DTO 又嵌入 runtime 类型。

这不等于当前类型有缺陷，但表示 **Desktop Go 编译边界和 Wails JSON 形状会跟随 runtime 包变化**，没有独立、受兼容策略保护的宿主 DTO。建议逐域复用成熟字段语义，形成 `hostapi` 中拥有独立声明的 DTO；冻结它们的身份、含义、空值/缺省规则、错误和安全行为。避免一次机械复制所有 Engine 方法；workspace/session/execution/events 可作首批，小众认知与调试能力按 discovery 按需暴露。Cognitive 内部算法、Provider 实现对象、DB schema 与 Go 对象指针不进入契约。

已有成功隔离例子也要保留：`H:internal/backend/lsp.go:lspServerStatuses` 已将 Core 的 `*time.Time` 转成 UTC RFC3339 毫秒字符串，并将空列表规范成 `[]`。适合复用这种显式投影。相反，`WorkflowSummary` / `ApproveWorkflowGate` 的 Go 返回 `any`，前端却假定具体 `WorkflowSummary`；这是应该纳入 schema/行为测试的边界。

### 3.2 已发生的真实漂移

`H:docs/desktop-2.0/harness-integration/INTEGRATION.md` §2 记录 Core `LSPStatus` 改为 `[]LSPServerStatus` 后，旧 Desktop 适配无法编译，需要 `6f3f9af` 的 LSP 修复、Wails 与前端类型调整。这是稳定 Host facade 需求的直接例证。该报告还记录配置 schema byte identity 漂移，显示仅建立一个 Go interface 并不足以让配置读取行为稳定。

`H:internal/backend/dap_debugger.go:isStaleReference` 用 `strings.Contains(err.Error(), "debug reference is from an earlier stop")` 识别过期引用，文档列为 `HB-02`。未来 facade 应提供稳定错误码（例如语义性的 reference-stale）、可机器读取的作用域和可重试信息；展示文案可变化。对 `ErrEvaluateNotGranted` 则已有 `errors.Is` 映射为 `NotGranted` 的正确区分，必须保留，不可被“兼容兜底”吞成普通成功。

### 3.3 前端接缝和事件同步

`H:frontend/src/lib/bridge.ts` 声明手写 `AppAPI` 类型，统一取 `window.go.main.App`；运行时事件从 Wails `EventsOn` 取得并进行 TypeScript cast。它提供清晰单入口，但静态类型本身不验证跨版本载荷。建议保持组件依赖该入口，后端以稳定 Host client 替换 Engine 直接调用，避免让 WebView 直接持有 daemon 凭证或自行连接本地 socket。

`H:internal/backend/hub_events.go:SubscribeHubEvents` 已实现先订阅、再 durable replay，按 cursor 去重，遇 `hub.events.gap` 重新读取持久区间；replay page 200、live buffer 默认 256。流异常关闭带 `Closed/Error/Cursor`，调用者取消则结束，不伪造完整结果。这一能力应复用到 Host client SDK/服务订阅协议中，而不是在 UI 重新设计第二套恢复逻辑。普通 `runtime:event` 转发不等于全部事件都有相同持久性；不要从 Hub 的保证扩大到 PTY 字节、所有临时 delta、插件事件。

新的跨语言 cursor 不宜直接冻结为 JS `number` 的任意 uint64。应明确安全整数边界或使用不透明字符串；存储仍可复用 Core 的 cursor，外层加入 Workspace/stream 身份及 epoch，并显式处理 retained-history gap。未知安全事件必须拒绝控制或刷新 authoritative snapshot；未知展示事件可忽略并记录。客户端的最后显示状态不能作为恢复真相。

## 4. 凭证、配置及安全权威

`H:internal/backend/credentials.go` 调用 Core `config.DefaultCredentialStorePath/NewFileCredentialStore`，以 `{secret:NAME}` 引用写配置，返回 `CredentialStatus` 而不返回密钥；`runtime.go:providerFactory` 调 `provider.FromModel(... Credentials: r.credentialResolver())` 注入解析器。当前实际是 Core 文件凭证存储（注释说明 0600），不能因 `app.go` 某处写“platform secret store”就推断已采用 Keychain。

daemon 模式应把 resolver、ProviderFactory、运行时配置读写和凭证解析权威移到 daemon 宿主，UI 仍负责采集/展示状态。保留现有 Core store，避免复制密钥仓库或持续由 UI 向每个 Run 传密钥。`SaveCredential` 可作为受授权写入动作传入一次 secret，响应只给状态；禁止进入事件重放、普通请求日志、诊断导出、插件上下文。`{env:NAME}` 必须明确以 daemon 启动环境为准，GUI 与 shell 环境差异须可诊断；不能静默把 UI 的全量环境注入 daemon。

权限由 Core 执行；facade 应传递用户的请求意图与可验证调用者身份，不把 UI 传来的 actor 字符串当作授权凭据。`AgentConfig` 里 delegation 是用户 grant、有效权限由 Core Agent ceiling 再收紧，此语义必须保持。多客户端将引入重复操作、审批回复竞争、控制权与资源 owner 的新问题，不能只增加一个 RPC request ID 就声称 exactly-once。

## 5. 冻结 Desktop 决策与真实 frontier

| 项 | 当前证据 / 状态 | 本设计应如何继承 |
|---|---|---|
| `LC-D12` Agents / IDE 双模式 | 同一个 Core Session 的不同 UI 承载；右侧 Agent 面板由 Desktop 管理 | facade 不改变模式、Tab、布局、草稿与认知权威 |
| `LC-D13` VS Code 组件复用 | 2026-11-28 有条件准入；V4 IME 待 Owner，C1–C6 限制含延迟加载、内存、无第三方扩展；禁止 Node 业务后端 | 继续使用 Wails/Go，VS Code provider 走统一 Host 接缝；插件 UI 研究不自动放开 VS Code 扩展执行 |
| `LC-D15` / `CORE-REQ-02` | Owner 仅批准 host-file **read** 和 Harness H1 开发集成；4 MiB、checkout confinement、同一 revision；写入另行授权 | read 能力不能被 daemon 设计解释成 host write 已批准；CAS/WriteLease 写接口另列增量设计/验收 |
| `LC-D16` | LC Store 拥有 editor groups / tabs / reopen / history / per-checkout layout；VS Code 提供 editor widget | 不新增 VS Code 与 LC 的第二份 editor ownership；daemon 只拥有文件/执行状态，不拥有窗口布局 |
| I3-E1 readonly editor | W 的 `module-3-ide/DESIGN.md` §2.5 已有设计；Core RC3 `runtime/workspace_file.go` 已实现读取；当前 W/H 源码核查未找到 host-file read 生产桥接；W 文案仍表示 v0.1.4 无读取能力 | Core reader 已完成，Desktop 端接入尚未完成；不合并成“已交付”或继续误报 Core 未实现 |
| `CORE-REQ-06` unsaved overlay | `RC-DEF-02` 明确仍是 Desktop 2.0 目标，Core dependency blocked；先做磁盘态 LSP | daemon 不会自动提供 overlay；必须定义 buffer/version/owner、冲突及重连语义 |
| `OD-04` / `CORE-REQ-10` | 旧 open decisions 建议 2.0 暂不做退出后继续，尚待独立评估；本次 Owner 新需求明确发起该评估 | 新方案应登记为新增待批准的进程边界决策，不能伪称旧方案已采纳 daemon |
| `OD-03` / `OD-13` | Desktop 单项目、单窗口产品范围 | daemon 多 Workspace/多客户端架构不迫使 UI 同时做多项目/多窗口 |
| Harness H1 | `INTEGRATION.md` 步骤 1/2/5 完成；导入面板编译/自身测试通过但**未挂载**；步骤 3/4/6 未做 | 可在已授权开发模式推进 UI 安置；不要把 Core main 集成视作 Desktop 联调完成 |
| `OD-01` / Harness O-1 | W/H `go.mod` 都 pin `v0.1.4`；Harness 通过临时 `replace` 对本地 Core；记录的验收 Core 仍是 `b21049c` | RC3 未发布 Tag，不能称 Desktop 已升级 RC3；先精确 SHA 联调，正式统一产品版本按既有发版规则 |

三份规划文档有时间层次：`LC_DESKTOP_OPEN_DECISIONS.md` 仍包含 CodeMirror 候选、旧快捷键和“P3 全阻塞”等早期描述，后来 `DESIGN_DECISIONS.md` 的 LC-D13/15/16 与 Roadmap 更新已取代相应选择。新决策包应加 superseded/linked 状态，保留历史，不再次问 Owner 已定事项。Roadmap §3 的“等待 A/B/C 选择”旧行也不能覆盖 §5 的 Owner 2026-11-28 已选 A。

## 6. 最小可落地迁移边界与验证

建议一个 Host DTO/行为契约、一个 Core 执行实现；Embedded 和 IPC 只是两个短期 client adapter。Wails 仍负责窗口、文件选择器、Finder、系统菜单、输入法等本机 UI。不要把所有 `AppAPI` 方法原封不动公开到 daemon：native window 命令属于 Desktop，workspace 文件与执行能力属于 Host；已有 Core API 用 facade 映射，不重建 Run/Session/Event Store。

迁移顺序：先为正在接入的 Workspace/Session/Execution/Events/Files 能力冻结 DTO、错误与 capability，并在 EmbeddedAdapter 下做现有 Desktop 回归；daemon 单独复用同一 facade，补本地认证、Host 生命周期、单写所有权与订阅；Go SDK 切换到 IPC 后做断连/重连和多客户端测试；完成行为等价与实际资源寿命验收再移除 Embedded adapter。不要让 Desktop 等所有认知内部优化完成，也不应为“接口稳定”冻结内部 pipeline、provider 路由或 DB。

必须有的针对性验收：相同 Desktop 场景在两 adapter 下取得等价 authoritative 状态；Core 内部重构后旧 DTO 和错误 fixture 不变；断线不取消已准入 Agent、准入前取消无副作用；窗口关闭只取消订阅；显式 shutdown/drain 保留 Core 当前安全行为；并发客户端不能越权取消/批准、重复 start 有明确裁决；Hub replay/gap 修复跨进程可靠；未知 enum/event 有可解释退化；WriteLease/CAS、worktree 边界及 host read guard 不弱化；Provider credential 无返回/重放泄漏；DAP stale/permission/lost 和 detach-vs-terminate 保持区分；PTY 每种阶段的生命周期与清理声明分别兑现。

本轮未编译或测试上述行为；它们是下一阶段 contract gate 的设计要求。已接受 RC3 的 L4/独立审核可继承为 Core 基线证据，不能替代新的 Desktop facade / daemon 跨进程验收。

## 7. 关键证据索引

| 证据 | 源码与符号 |
|---|---|
| Engine/单 Workspace 所有权 | H/W `internal/backend/runtime.go:Runtime`, `OpenWorkspace`, `Close`, `startAgent`, `agentOptionsFor` |
| Desktop 退出行为 | H `app.go:shutdown`, `OpenWorkspace`；`quit.go:onBeforeClose`, `quitPromptFor` |
| 当前 PTY 所有者 | H `terminal.go:terminalManager`, `Start`, `CloseAll`, `pump`, `finish`；`app_inspector.go:TerminalStart`, `SessionTerminalStart` |
| DTO 泄漏与局部投影 | H/W `runtime.go` 类型 alias；H `runtime_events.go`、`editing.go`、`dap_debugger.go`；`lsp.go:lspServerStatuses` |
| 稳定错误需求 | H `dap_debugger.go:staleReferenceMarker`, `isStaleReference`, `ProgramDebugEvaluate`；`INTEGRATION.md` HB-02 |
| 本机桥接入口 | H `frontend/src/lib/bridge.ts:AppAPI`, `api`, `bridge`, `onRuntimeEvent`, `onHubEvent` |
| durable 事件恢复 | H `internal/backend/hub_events.go:SubscribeHubEvents`, `replayHubEvents`, `decodeHubGap` |
| 凭证与 Provider 注入 | H `internal/backend/credentials.go:defaultCredentialStore`, `SaveProviderCredential`, `GetProviderCredentialStatus`；`runtime.go:providerFactory` |
| 构建不等于发布 | H/W `go.mod`；H `scripts/with-local-core.sh`；`docs/desktop-2.0/harness-integration/{PLAN,INTEGRATION}.md` |
| 当前决策优先关系 | W `docs/desktop-2.0/{DESIGN_DECISIONS,LC_DESKTOP_OPEN_DECISIONS,IMPLEMENTATION_ROADMAP}.md`；`module-3-ide/DESIGN.md` §2.5 |
| Core 上下文寿命 | Core `runtime/supervisor.go:startWithCapacity`, `Close`；daemon 需复用 `runtime/shutdown.go:Shutdown` |

附：现有 Core `docs/host-boundary.md` 是 Eval FA-07 宿主安全证明文档（pidfd/cgroup/UID/Harbor boundary），不是 Desktop Stable Host API 文档。它的名称相近不构成等价文档，不应覆盖或改写成此次 API facade 设计。
