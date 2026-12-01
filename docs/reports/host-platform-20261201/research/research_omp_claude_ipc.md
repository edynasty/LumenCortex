# OMP、Claude Agent SDK 与本地 IPC 源码研究

研究日期：2026-12-01。用途：LumenCortex Stable Host Contract / Daemon / Plugin 统一架构决策输入。全部是公开源码只读研究；没有运行模型，没有修改 LC，没有引入生产依赖。下面的 LC 建议是设计推论，不是这些项目对 LC 的保证。

## 1. 研究身份与证据边界

| 对象 | 实际仓库 | 固定 revision | 已读源码范围 |
|---|---|---|---|
| OMP / oh-my-pi | `can1357/oh-my-pi` | `aa144e7187bab4a84050dd257e2864914e011d56` | daemon protocol/server/unit lifecycle/store/children/modules、RPC mode/framing/output、session journal、subagent restore、extension/plugin loader |
| Claude Agent SDK Python | `anthropics/claude-agent-sdk-python` | `6c7754506a2643801223444cdefe6b891992e519` | client、subprocess transport、initialize/control protocol、message parser、session materialization、types/plugin configuration |
| Claude Code 公开仓库 | `anthropics/claude-code` | `b3b8f8301ce4e7031c189d95ec774c104c95791b` | public plugin manifests、hooks registration、early-access API declarations、repository license |
| Docker local HTTP transport | `docker/go-connections` | `72203a808f054f077b5b895e2f084fba814857e7` | unix/npipe `http.Transport.DialContext` |
| Windows named-pipe Go library | `microsoft/go-winio` | `62629cf958d03fbc744fd4b6ca1ae6a19f5a79dc` | `PipeConfig`、`ListenPipe`、`DialPipeContext`、remote-client rejection |
| Connect Go | `connectrpc/connect-go` | `82c454b1cec75fc534212829178f3bc2cc485ff6` | `connecthttp/protocol_connect.go`、`duplex_http_call.go`、`handler.go` |
| gRPC Go | `grpc/grpc-go` | `1bf0813a6cc0a874d8ebe45070687fbd8be58dbe` | HTTP/2 transport implementation；另核对官方 flow-control 文档 |

这些 revision 是调查时公开主线源码身份，不等于发布标签。OMP 的 revision 包含 Unreleased changelog，不能把每个观察到的能力都宣传为已发布稳定契约。Claude Code 的核心执行器没有在本次公开仓库中获得完整源码，因此不能声称已经审计其核心沙箱、持久化原子性或崩溃恢复。其公开 mods 类型文件明确标为 early access，不能作为长期兼容性榜样。

## 2. OMP：真实 daemon 与 AgentSession host 不是同一个概念

### 2.1 进程架构与契约

OMP 已有一个每用户 daemon，而非只有一个设计提案。`daemon/protocol.ts` 定义版本 `DAEMON_PROTOCOL_VERSION = 1`、`DaemonHello`、`DaemonWelcome`、`DaemonOp`。`server.ts` 的 `Daemon` 驱动一个监听端点，最初采用换行分隔 JSON 控制帧；成功 `attach` 后，该连接转为某个 unit 的原始字节隧道。默认端点为 Unix socket 或 Windows named pipe；另有环境变量可启用 TCP，LC 不应吸收这个目前不需要的选项。[OMP-1][OMP-2][OMP-3]

Hello 包含协议版本、token、client build 和进程信息；welcome 返回 daemon build 与 module kind→version 能力表。控制操作包括 `open/list/describe/watch/release/stop/restart/logs/wait/send/cancel/call/attach/subscribe/upgrade/shutdown`。`open` 以 `(kind, scope, key)` 为身份，复用已有 unit，并可返回连接租约。协议错误主要是字符串消息，适合参考易诊断性，不适合作为 LC 稳定错误代码的完整方案。[OMP-1]

需要划清一个容易误读的边界：`daemon/modules/agents.ts` 的 `RoomUnit` 是 agent mesh 的交换与成员状态服务；它明确没有 mailbox，目标不在线就失败。`modes/rpc/rpc-mode.ts` 则接受现有 `AgentSession`，通过 stdin/stdout 服务嵌入方。stdin EOF 会拒绝悬挂 UI/host-tool 请求、清理 bridge、drain 已接收工作并 dispose session。**服务 daemon 的存在，并不证明所有 AgentSession 推理循环都由它独立托管。** LC 的“Desktop 崩溃后 Agent 仍跑”必须落实到自身所有权，不可由 OMP 类比推出。[OMP-8][OMP-9]

### 2.2 生命周期、PTY 与真实恢复边界

`UnitPolicy` 把两类问题分开：

- `hold = leases / persist / detached` 决定什么维持 unit 存活。
- `survive = exec / detached / none` 决定 unit 怎样越过 daemon 替换或崩溃。

连接失去时，`UnitTable.#dropConnectionLeases` 释放连接租约，但先设 reconnect grace；显式 release 和意外 disconnect 并非同一语义。lease-held unit 仅在无租约且无 in-flight work 时启动 idle 回收。`generation` 每次重新启动更新，可防止旧 stop 请求误停新代 unit。LC 应继承“资源身份、运行代际、连接租约分开”的原则，而不是复用 OMP 字段名。[OMP-4][OMP-5]

Unix 正常 upgrade 支持 `execReplace`：先停止新请求、flush module、保存要继承的 raw fd、暂停输出读取、关闭 store、记录 handover、释放锁、exec 新映像。`children.ts` 使用 native fd 管理 pipe；PTY master fd 也可纳入继承集合。这是同一进程的有计划 re-exec，并非断电或任意 daemon crash 后重建内核 PTY。Windows upgrade 走 shutdown/respawn，不能沿用 Unix fd 继承承诺。[OMP-2][OMP-6]

`UnitTable.#restore` 使用持久 snapshot、PID start time、存活检查和 survive 策略恢复：detached 进程可重新采纳并从日志读 offset，但会标为不受 wait 监督；exec 资源只有在明确 resumed handover 且 fd 归属核验通过时可接回；不满足条件的旧 live unit 被结算为 daemon exited，并按代码处理残余进程。`UnitSnapshot.supervised=false` 显示“可观测但不知道退出码”的诚实差异。LC 既有的 owner/fence/outcome_unknown 安全语义必须优先，不可复制 OMP 的 PID 采纳与清理策略绕过现有禁止误杀约束。[OMP-5][OMP-6]

### 2.3 状态与事件

`DaemonStore` 使用自己的 SQLite WAL 数据库，按 unit 状态变化落盘而非每段输出；completion queue、owner subscription ID、输出 offset 与 process identity 有持久字段。`DaemonCompletionEvent` 会重复投递直到 `subscribe` 携带 ACK；`DaemonNotifyEvent` 是 best-effort、明确不重放。`watch` 的 unit transition 也不等价于全局 durable event log。LC 可参考事件分类，但应继续使用自身 Event Store/Task ledger，避免复制第二套业务事实库。[OMP-1][OMP-7]

RPC mode 的单帧上限为 1 MiB，v2 允许分块重组最多 64 MiB；ready frame 宣告支持版本和大小限制，成功 `negotiate_protocol` 才切换编码。`RpcOutputWriter` 在输出背压时落临时磁盘 spool，避免同步事件生产者无限占用内存。但这只解决交付排队，不自动提供跨进程重连的 durable cursor；磁盘用量限制和丢失语义仍须设计。[OMP-9][OMP-10]

`SessionManager` 管理 append-only conversation journal/tree。`task/restore.ts::restoreSession` 在显式 restore 时，按最新 activation 边界寻找中断、未 tombstone、具备 session_init contract 且可复活的子会话；先登记恢复的 children，再继续父回合，避免重复执行已 spawn 的 task 调用。这与 LC ADR-0025 有可比性，但 OMP 的恢复策略不能替换 LC 已批准的祖先权限、generation、Inspector barrier 与 request evidence。[OMP-11][OMP-12]

### 2.4 插件与安全

`PluginManifest` 来自 package.json 的 omp/pi 字段，包含 tools、hooks、extensions、commands、features 和 settings；installed/runtime config 有 enabled、version、feature 覆盖。扩展 loader 在 Bun host 中加载模块工厂，通过 `ConcreteExtensionAPI` 注册；工厂失败时可 rollback pending provider registrations，且有 managed resource 辅助机制。但同进程任意 TS/JS 不是 OS 沙箱；捕获异常与清理回调不限制直接 filesystem/process 权限。[OMP-13][OMP-14]

daemon 的运行目录以 0700 创建，token 文件0600，持有生命周期 file lock，hello 检验 token 和精确协议 major。检查到的 `client.pid/build/exe` 是 hello 输入，不能当作可信 OS 身份证明。它的 upgrade 会使用客户端给出的可执行命令；LC 不应照抄成任意已连接客户端都能更换 daemon binary。LC 应把升级限为受信安装管理器、验证已安装构件身份并 drain 任务。[OMP-2][OMP-3]

**LC 适用结论：**值得吸收稳定 unit 身份+generation、连接和资源生命周期分离、可重放 completion 与短暂通知分开、显式升级/崩溃差异。不要复制 Bun 服务栈、TCP 开关、环境全量持久化、客户端驱动 exec 命令、同进程插件信任模型，也不要建立重复 Session/Job/Event Store。

## 3. Claude Code / Agent SDK：契约细节有价值，宿主生命周期不符合 LC 目标

### 3.1 可核实的实现

官方 Python SDK 的 `ClaudeSDKClient.connect` 构造 `SubprocessCLITransport`，默认 `connect` 启动 CLI 子进程。SDK 通过控制消息进行 initialize、权限请求、hooks、MCP、interrupt 等协作；不是把 Claude Code 核心执行器移进 Python 进程。自定义 transport 是注入点，但代码明确很多 CLI option 和 store-backed resume materialization 只适用于默认 subprocess 路径。[CC-1][CC-2][CC-3]

`SubprocessCLITransport.close` 关闭 stdin 并先给 CLI 持久化 session 的宽限，再 terminate，必要时 kill；每次 wait 有明确界限。`_ACTIVE_CHILDREN` 与 atexit handler 尝试在 parent 正常退出路径发送 SIGTERM。这个 cleanup 并不保证 SIGKILL 下可执行，但充分说明默认设计的所有权是 SDK host→CLI 子进程，**不能直接满足 Desktop 退出后 Agent 继续运行**。将 SDK/Agent host 放入 LC Daemon 才有可能得到所需生命周期。[CC-2]

### 3.2 Session 与恢复

`ClaudeAgentOptions` 包含 resume、continue、fork、resume_session_at 等控制。`client.py` 在 store-backed resume 时先把 session materialize 到临时 CLI 配置目录，再启动 subprocess；session store 有 append/load/list/delete 等接口。它支持延续对话数据，并不据此证明能恢复已失去的内核进程、PTY 或外部副作用。外部 SDK 接入 LC 时应作为受控 Agent Provider adapter，不能替代 LC 的 Session authority 或恢复 ledger。[CC-1][CC-4]

### 3.3 兼容性与权限的可借鉴点

`Query.initialize` 发送 callback ID、hook matcher、agent config，保存能力响应。对 `on_failure="block"` hook，若 responder 不支持 fail-closed 或表示 hooks 未实际应用，SDK 拒绝继续。这是很好的“新字段可忽略”例外：安全必需能力不能被旧 server 静默忽略。LC 应把 `requiredCapabilities` 与普通 optional field 区分，对必要权限/审批/recovery 能力协商失败关闭。[CC-3]

`message_parser.parse_message` 对未知消息类型记录 debug 并返回 None；origin object 保留不认识的字段。此宽容可以用于 UI 可选事件，不能让未知安全关键事件被当作已处理。LC 的事件 envelope 需要 durability、compatibility/criticality 分类；旧客户端遇到关键 state-required 事件应 snapshot/resync 或降级只读，不能 blind advance 已应用游标。[CC-5]

权限 callback 的细节尤其重要：`can_use_tool` 是替代“需要询问”场景，并非每次工具调用都会经过它；allowed_tools、permission mode、settings allow 或某些 PreToolUse allow 可以提前解决许可。SDK 已发出 shadow warning。LC 的 UI approval callback 也不该被描述成最终安全边界；最终裁决必须在 Core/Daemon 的每次 admission 和执行边界重新核验。[CC-6]

### 3.4 Plugin 与 Hook 状态

SDK 的 `SdkPluginConfig` 目前枚举 local，`SubprocessCLITransport._build_command` 转成 `--plugin-dir`；SDK 内嵌 MCP server 可在宿主进程处理，其他 MCP server 则依赖对应 transport。公开 Claude Code 仓库确有 `.claude-plugin/plugin.json`、hooks.json 和 TS register 实现；例如 privacy 模块展示 manifest/userConfig 和 hook 注册。[CC-2][CC-6][CC-7]

该仓库的 `mods/types/claude-code.d.ts` 明确标为 EARLY ACCESS、可无预告变化，声明 plugin hook 环境无 DOM/Node、具有自身 API；其校验工具还明确不是 security boundary。我们看到了公开的声明与模块，而没有看到完整执行沙箱实现，因此只能记录为公开 early-access API/模块实例，不能把“无 Node”的注释当成经过源码审计的强隔离保证。公开仓库 license 也非通常的开源核心授权；本报告没有反向工程闭源核心。[CC-8]

**LC 适用结论：**吸收 initialize 能力确认、fail-closed hook 条件、typed control messages、session数据接口、plugin manifest 的声明式体验。不要复制 SDK parent-close→terminate 为 Desktop 默认；不要把 permission prompt callback 误作全部访问控制，也不要把 early-access surface 定为 LC 稳定依赖。

## 4. IPC 选型：先分层，再比较

UDS 与 Named Pipe 是本地字节传输；HTTP、JSON-RPC、gRPC、Connect 是不同层的请求/协议安排。不能把“UDS vs JSON-RPC”当互斥二选一。JSON-RPC2 规定 request/response/error/notification，不规定消息 framing、流控、取消、durable replay 或授权；notification 本身没有 response，不能承载必须确认成功的审批或执行命令。[IPC-1]

| 方案 | Go / 类型契约 | 双向与大数据 | 取消、重连、演进 | 本地平台与维护判断 |
|---|---|---|---|---|
| 原始 UDS/npipe + 自定义帧 | net/平台 listener；所有 framing、dispatch、codegen 自担 | 全双工自由；须自行定义 size/credit/stream IDs | deadline/cancel/错误/重连均自建 | 功能可行，但自定义协议成本最高；不选 |
| JSON-RPC2 直接跑本地字节流 | 可用 Go JSON DTO；method catalog 需额外 schema | 可 server request；JSON-RPC无内建 streaming/大文件机制 | cancellation、版本和幂等均扩展 | 可用于已有LSP/DAP子协议；不再建通用 host 的裸流栈 |
| HTTP over UDS/npipe + typed JSON / event stream | Go net/http成熟；DTO+schema契约，Go Client统一映射 | unary+server stream；PTY输入独立命令/有界上传，不把大文件塞RPC | HTTP context/deadline辅助；replay/cursor/idempotency仍为LC契约 | 同协议替换 listener/dialer，最贴近Go/JSON现状；推荐 |
| gRPC over local transport | protobuf强生成类型；新IDL与工具链 | HTTP/2双向流与流控成熟；仍需消息限额 | deadline/cancel标准化；重连不会保证一次执行或事件重放 | 技术可行，但当前只本地/Go bridge，收益不足以抵消迁移 |
| Connect over local HTTP | protobuf生成、net/http、中间件；JSON/二进制可选 | server stream支持HTTP1.1；真实bidi要求HTTP2 | stable errors/deadline可复用；durability/权限仍自建 | 比gRPC轻，若LC既有protobuf可更优；本轮未发现引入该IDL的必要 |
| stdio subprocess | 小且简单 | 单父子连接；无法自然多客户端 | EOF常与子进程寿命绑定 | 可保留外部工具/MCP adapter，不能是全局Daemon生命周期基础 |

Docker `go-connections` 的 `ConfigureTransport/configureUnixTransport/configureNpipeTransport` 已证明同一个 net/http client 可通过 unix dialer 或 `winio.DialPipeContext` 工作。Go winio 返回 net.Listener/net.Conn，支持 SDDL security descriptor，创建 pipe 时拒绝远端客户端。这是源码可行性证据，未在此研究运行 LC 或 Windows native 测试。[IPC-2][IPC-3]

Connect 当前实现的 `duplexHTTPCall` 对 HTTP<2 的 bidi 响应直接报错；官方 protocol 也写明该限制。gRPC transport/官方文档有 stream flow control，但成功 Send 仅代表交给框架，不代表对端应用已处理。因此不能用“框架自带背压”替代 LC 的 slow-client policy、durable cursor 和业务 ACK。[IPC-4][IPC-5]

### 唯一建议的本地 profile

选择 **HTTP over Unix Domain Socket（macOS/Linux）/Named Pipe（Windows），versioned typed JSON 的命令与查询，加一种有界事件流**。Host façade 是唯一业务语义实现，EmbeddedAdapter 与 DaemonAdapter 都调用同一 façade。Windows只替换 socket adapter，不维护第二套 RPC 业务。Desktop 的 Go bridge 使用 Go SDK，WebView 不直接连接 UDS，也不放 daemon token 到 JavaScript。

建议 JSON request 的操作名、稳定 DTO/error envelope 由一个 Host Contract 定义。若主审决定采用 JSON-RPC2 的 request envelope，可采用单一 HTTP profile，但须显式说明事件流是 LC 的应用协议扩展，不谎称 JSON-RPC 标准带这些能力。不要同时实现 REST、gRPC、WebSocket和JSON-RPC四套等价业务接口。

第一版可以固定 HTTP1.1 unary+server streaming，不把原生 bidi 作为前提：审批回答为 unary command，事件为 server stream，PTY读为有界字节stream、写/resize为带generation/sequence的命令。明确每连接队列上限、每消息字节上限、写超时、吞吐/内存边界；slow UI断流再从cursor恢复，不能堵住Agent。大型artifact使用受权限保护的分段读取接口，不能任意本机路径/任意URL下载。

需注意传输 cancel 与业务 cancel 的区别：query/stream 断开可以取消请求；`Execution.Start`一旦有持久 admission receipt，HTTP断开不撤销任务，`Execution.Cancel`是独立授权操作。服务器返回前断线必须可通过同一幂等key查询，不能让SDK盲重发产生第二个Run。升级、迁移、写入lease都属于更高层契约，IPC框架不会替LC实现。

## 5. 不可弱化的本地安全结论

1. 0700私有runtime目录、0600 pathname socket/token、Unix peer credentials / Windows用户SID ACL防止其他OS用户访问；不用Linux abstract socket规避文件权限，不开放TCP listener。UDS路径长度需平台检测与短路径策略。[IPC-6]
2. UID/SID相等只证明同一OS主体，不证明是受批准Desktop/CLI。Daemon每连接还需client enrollment/credential、scope和capability；插件不得继承宿主所有权token。
3. 同UID恶意程序通常也可能读普通0600文件或干扰同用户进程；因此不能声称纯文件token+进程隔离防住已全面入侵的同UID主机。若Owner要求强应用身份，需Keychain/签名或受限制辅助进程等平台方案，额外授权与验收。
4. 每次执行按真正用户、workspace、plugin principal重新授权；未知权限、过期approval、未知安全必需capability失败关闭。可选UI字段宽容不等于权限语义宽容。
5. 请求id只做传输关联，业务幂等key独立持久化，绑定principal/workspace/method/normalized args hash；不一致复用拒绝。Exactly-once外部副作用不是任何IPC可免费承诺的能力。
6. 正常关窗/断线不拥有Agent的取消权；daemon正常退出有drain/取消策略；crash后按LC持久事实和owner/fence认定interrupted/outcome_unknown，不能按照最后一个UI事件伪造still-running或success。
7. plugin worker进程隔离是fault boundary，不自动是FS/network/credential sandbox。未授权文件与凭证需broker+现有安全机制；第一版不应把任意本地可执行插件等同可信builtin。

## 6. Source index（immutable link + inspected symbols）

每个引用对应实际读取的公开源码；除协议规范外均固定完整SHA。

- [OMP-1] [daemon/protocol.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/daemon/protocol.ts): `DAEMON_PROTOCOL_VERSION`, `DaemonHello`, `DaemonWelcome`, `DaemonOp`, `DaemonCompletionEvent`, `DaemonNotifyEvent`。
- [OMP-2] [daemon/server.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/daemon/server.ts): `Daemon`, `readOrCreateToken`, `#onLine`, `#replace`, `shutdown`, `startDaemonFromEnvironment`。
- [OMP-3] [daemon/paths.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/daemon/paths.ts): endpoint/token/lock/handover paths。
- [OMP-4] [daemon/daemon-types.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/daemon/daemon-types.ts): `UnitPolicy`, `UnitSnapshot`。
- [OMP-5] [daemon/units.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/daemon/units.ts): `UnitTable`, `#restore`, `#adoptExec`, `#dropConnectionLeases`, `#evaluateIdle`。
- [OMP-6] [daemon/children.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/daemon/children.ts): `RawManagedChild`, `isSameProcess`, `processStartTime`。
- [OMP-7] [daemon/store.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/daemon/store.ts): `DaemonStore`, `StoredUnit`, migration。
- [OMP-8] [daemon/modules/agents.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/daemon/modules/agents.ts): `RoomUnit`, `Forward`。
- [OMP-9] [modes/rpc/rpc-mode.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/modes/rpc/rpc-mode.ts): `runRpcMode`, ready/negotiation, EOF teardown。
- [OMP-10] [rpc-frame.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/modes/rpc/rpc-frame.ts) 与 [rpc-output.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/modes/rpc/rpc-output.ts): `RpcFrameEncoder`, `RpcOutputWriter`。
- [OMP-11] [session/session-manager.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/session/session-manager.ts): `SessionManager` append-only journal/tree。
- [OMP-12] [task/restore.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/task/restore.ts): `restoreSession`, `findRevivals`, `previousActivation`, `continuingOf`。
- [OMP-13] [extensibility/plugins/types.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/extensibility/plugins/types.ts): `PluginManifest`, `PluginFeature`, `InstalledPlugin`。
- [OMP-14] [extensibility/extensions/loader.ts](https://github.com/can1357/oh-my-pi/blob/aa144e7187bab4a84050dd257e2864914e011d56/packages/coding-agent/src/extensibility/extensions/loader.ts): `importExtensionModule`, `runExtensionFactory`, `bindPreparedExtensions`。
- [CC-1] [client.py](https://github.com/anthropics/claude-agent-sdk-python/blob/6c7754506a2643801223444cdefe6b891992e519/src/claude_agent_sdk/client.py): `ClaudeSDKClient.connect`, `_connect_inner`。
- [CC-2] [subprocess_cli.py](https://github.com/anthropics/claude-agent-sdk-python/blob/6c7754506a2643801223444cdefe6b891992e519/src/claude_agent_sdk/_internal/transport/subprocess_cli.py): `SubprocessCLITransport.connect/close/_build_command`, `_kill_active_children`。
- [CC-3] [query.py](https://github.com/anthropics/claude-agent-sdk-python/blob/6c7754506a2643801223444cdefe6b891992e519/src/claude_agent_sdk/_internal/query.py): `Query.initialize`, `_handle_control_request`, `interrupt`。
- [CC-4] [session_store.py](https://github.com/anthropics/claude-agent-sdk-python/blob/6c7754506a2643801223444cdefe6b891992e519/src/claude_agent_sdk/_internal/session_store.py): `InMemorySessionStore`；与client materialization路径相互核对。
- [CC-5] [message_parser.py](https://github.com/anthropics/claude-agent-sdk-python/blob/6c7754506a2643801223444cdefe6b891992e519/src/claude_agent_sdk/_internal/message_parser.py): `parse_message`, `_parse_origin`。
- [CC-6] [types.py](https://github.com/anthropics/claude-agent-sdk-python/blob/6c7754506a2643801223444cdefe6b891992e519/src/claude_agent_sdk/types.py): `SdkPluginConfig`, `ClaudeAgentOptions.can_use_tool`, `_configure_can_use_tool`。
- [CC-7] [privacy plugin manifest](https://github.com/anthropics/claude-code/blob/b3b8f8301ce4e7031c189d95ec774c104c95791b/mods/privacy/.claude-plugin/plugin.json)、[hooks declaration](https://github.com/anthropics/claude-code/blob/b3b8f8301ce4e7031c189d95ec774c104c95791b/mods/privacy/hooks/hooks.json)、[register implementation](https://github.com/anthropics/claude-code/blob/b3b8f8301ce4e7031c189d95ec774c104c95791b/mods/privacy/hooks/register.ts)。
- [CC-8] [early-access declarations](https://github.com/anthropics/claude-code/blob/b3b8f8301ce4e7031c189d95ec774c104c95791b/mods/types/claude-code.d.ts)、[license](https://github.com/anthropics/claude-code/blob/b3b8f8301ce4e7031c189d95ec774c104c95791b/LICENSE.md)。
- [IPC-1] [JSON-RPC 2.0 specification](https://www.jsonrpc.org/specification)：transport-agnostic request/response、notification无确认。
- [IPC-2] [Docker sockets.go](https://github.com/docker/go-connections/blob/72203a808f054f077b5b895e2f084fba814857e7/sockets/sockets.go)、[Windows dialer](https://github.com/docker/go-connections/blob/72203a808f054f077b5b895e2f084fba814857e7/sockets/sockets_windows.go)。
- [IPC-3] [go-winio pipe.go](https://github.com/microsoft/go-winio/blob/62629cf958d03fbc744fd4b6ca1ae6a19f5a79dc/pipe.go)：`PipeConfig`, `ListenPipe`, `DialPipeContext`, `FILE_PIPE_REJECT_REMOTE_CLIENTS`。
- [IPC-4] [Connect protocol source](https://github.com/connectrpc/connect-go/blob/82c454b1cec75fc534212829178f3bc2cc485ff6/connecthttp/protocol_connect.go)、[duplex source](https://github.com/connectrpc/connect-go/blob/82c454b1cec75fc534212829178f3bc2cc485ff6/connecthttp/duplex_http_call.go)、[protocol specification](https://connectrpc.com/docs/protocol/)。
- [IPC-5] [gRPC Go HTTP2 transport](https://github.com/grpc/grpc-go/blob/1bf0813a6cc0a874d8ebe45070687fbd8be58dbe/internal/transport/http2_client.go)、[official flow control](https://grpc.io/docs/guides/flow-control/)。
- [IPC-6] [Linux unix(7)](https://man7.org/linux/man-pages/man7/unix.7.html)：pathname/abstract区别、permissions与peer credentials。

## 7. 可复用的查证提示

公开源码已精确checkout到本轮临时研究目录 `rs-omp`、`rs-claude-sdk`、`rs-claude-code`，仅用于查证。GitHub web open对固定blob返回DisabledError，不能把那些失败的web ref当证据；实际源码从只读git clone和GitHub connector读取，以上固定链接是可复查来源。有效web引用：JSON-RPC `turn289371671view1`、Connect `turn289371671view0`、gRPC `turn289371671view2`、unix `turn289371671view3`。主代理如需GenUI引用须自行open对应页面。

初始研究容器的`go`并非Go编译器，后来经主代理指派，在Owner授权的Mac上用`/opt/homebrew/bin/go`完成了独立标准库可行性实验（Go1.26.5 darwin/arm64）。全部源码和缓存位于新建的`/tmp/lc-host-ipc-feasibility-xzjp4mam`，已清理；没有使用LC代码、外部Go依赖或TCP监听。HTTP/UDS、增量NDJSON、请求取消结束订阅、已接受的synthetic service-owned worker继续运行、显式取消worker、64byte请求上限与清理共7项断言通过，exit0、6.612s。归档见`../evidence/ipc-feasibility/ipc_feasibility.go.txt`、`../evidence/ipc-feasibility/macos-stdout.log`、`../evidence/ipc-feasibility/macos-result.json`；执行源码SHA256 `b85759c64f9df20ed3956f93ee8ed4446e16ad323465e741510118e625576790`。这只证明本地传输与合成生命周期模型可行，不验证Core集成、认证/peer UID、Windows、持久幂等或daemon crash recovery；Windows仍需原生named-pipe验收。
