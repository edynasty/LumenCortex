# LC 现有宿主接口到 Daemon 的集成边界审计

日期：2026-12-01。只读对象：主代理提供的 `/workspace/scratch/6ece81a1e982/lc-audit/LumenCortex-Core` 源码快照。该快照没有完整 Git 元数据；最终文档应由主代理将此表绑定其已核实的原仓 SHA/Tree。本轮没有修改生产代码，没有运行 LC，也没有读取凭证。

**结论：Core 已有可直接复用的运行所有权、Run锁、schema锁、Job管理、Recovery、事件历史、Shutdown、DAP/LSP及审批语义。新增工作是为跨进程、多客户端、不可信输入补足宿主契约与管理层，不能把现有可信进程内API的假设直接搬到IPC。下面均是新目标的集成要求，不是对已验收 RC3 的追溯缺陷判定。**

## 1. 代码证据与需要锁定的契约

| ID | 源码路径 / 符号 | 当前实际行为 | Stable Host / Daemon 必须做到 |
|---|---|---|---|
| DG-01 | `runtime/supervisor.go::RunSupervisor.Start/startWithCapacity`; `runtime/agent.go::executionContext` | 普通Start的run context派生自调用者ctx，且运行goroutine继续用这个ctx。只有私有`opts.sessionTask`路径在Start提交后detach caller cancellation，同时保留显式deadline，并检查父Run活跃性。 | Daemon长Run不能直接继承HTTP `r.Context()`。以Daemon/Engine拥有的execution context准入；request context只影响前置等待或取消未提交的admission。显式Execution.Cancel与连接断开分开。不能把所有调用一概`WithoutCancel`后丢掉真正的执行deadline。 |
| DG-02 | `runtime/supervisor.go` 的`prepareRun`后handoff及goroutine；`runtime/hub_control.go::Command/completeHubCommand/duplicateHubResult` | Start事务已提交后不放可失败步骤，返回事务中的info。Hub Command先持久reserve，重放返回duplicate/pending，不重新执行；complete使用独立5s写回。已有重复检查绑定session/verb，非完整HTTP principal/args digest。 | 复用这些执行路径和已有ledger；新增Host admission receipt/operation ID需绑定principal、workspace、method、canonical参数hash、precondition。回复丢失后可查同operation，不盲重试。不要建立另一套Run状态机或承诺任意外部副作用exactly-once。 |
| DG-03 | `runtime/runtime_events.go::GetRunSnapshot` | 先检查access，再读Session；再QueryRuntimeEvents取HighWatermark；再分别锁runs与eventBus读取Active/RunID，最后独立取EventStats。它是多源组合观测，并不是一个事务中的snapshot-at-cursor。 | 不把现有Cursor宣传成可直接丢弃之前delta的原子切点。第一版可使用事件作失效通知+带revision资源重读，实现收敛；如要严格snapshot+delta协议，须计划一个真正一致的projection/read-barrier primitive并测试竞态。 |
| DG-04 | `internal/session/runtime_events.go::QueryRuntimeEvents` | 单次page在SQLite显式`BEGIN`读事务内核对session/fence、prunedThrough、高水位和结果；按SessionID强制过滤，过滤后无更多时Cursor推进到HighWatermark；最多1000条/page。 | 保留page一致性；游标是存储cursor而非连续计数，过滤可能跳号。wire游标需绑定workspace/store incarnation/session/filter语义，防止重建数据库或串workspace误用；不把同cursor跨scope复用。 |
| DG-05 | `runtime/runtime_events.go::SubscribeRuntimeEvents/ResumeRuntimeEvents`; `runtime/events.go::subscribeSessionLoss/publish/gapEvent` | 已有先subscribe再query的接口说明、ID/Cursor去重、最大4096有界buffer、丢最老消息并记录durable cursor gap；producer不等待订阅者；每次交付前再次检查session access。 | 直接接入现有机制，补wire queue/frame限额、slow-client断流、resume cursor、未知event规则。不要第二次自建无界channel，不把HTTP ACK当业务ACK。断线只清理订阅，不触发Run.Cancel。 |
| DG-06 | `runtime/events.go::durableEvent`; `internal/session/runtime_events.go::AppendRuntimeEvent`; `pluginapi.Event` alias | 持久事件是经过投影的metadata，限16KiB，保留每session最近10000条；tool/LLM/DAP/shell/eval输出、subagent.event、edit事件不持久；sessionID空的workspace通知也不持久。Seq是进程内计数，Cursor/Sequence才有持久语义。 | timeline元数据replay不能称为所有输出完整恢复。重连通过session transcript、artifact、文件revision等各自权威读取恢复内容；PTY/DAP实时输出显示gap。workspace/plugin/config目录重新snapshot。不得以Seq作跨重启游标。 |
| DG-07 | `runtime/events.go::persistenceFailed`; `runtime/engine.go` 的events.onFailure | durable event落盘失败会记录不可用，取消对应tracked runs；Query/Subscribe拒绝把历史当完整。 | Host错误映射保持`unavailable`/不能证明完整，不掩盖成empty list或success；老Desktop也须显示执行/日志状态不可确认，不能继续乐观推进。 |
| DG-08 | `runtime/shutdown.go::Shutdown/ownedShutdownJobs/awaitShutdown`; `runtime/engine.go::close` | Shutdown确认inventory含该Engine的tracked sessions、自己RunnerID的active jobs、正在admit的jobs；以admission revision重读防漏。返回confirmation_required/draining/closed/unconfirmed，调用等待最多15s但真实cleanup继续。Close还会关闭scheduler、cognition、supervisor、eval、DAP、plugins、LSP、MCP、jobs、events、store。 | Daemon聚合多个Engine的inventory并补自身PTY、client streams、plugin worker等资源，保持已有完整close顺序。关闭tab/window/客户端只detach。DaemonShutdown须admin能力，确认与inventory版本/challenge绑定；不能将任意客户端传来的Confirm=true原样转发。draining/unconfirmed不能转成成功。 |
| DG-09 | `runtime/engine.go::OpenContext`; `runtime/statedir.go`相关定位；`runtime/engine.go::acquireRun/reconcileRunning` | state绑定canonical workspace，schema迁移有独占锁，Engine生命周期持共享锁；old binary拒绝too-new schema；每session跨进程Run锁，持锁的外进程session不被死主恢复。 | 一个canonical workspace只注册一个Daemon Engine，alias路径指向同实例。Daemon只调用Core open/migrate/reconcile，不直接写其SQLite、不实现第二个recovery。Embedded过渡不得与Daemon在同workspace同时承接execution；迁移时排空旧owner并核验锁。 |
| DG-10 | `runtime/editing.go::WriteLeaseRequest/resolveLease/AcquireWriteLease` | Root和Holder由可信host传入；resolveLease验证path相对**传入Root**的包含关系，并不把Root限制为Engine授权workspace。Holder通常为实际写入session；WriteLease仅并发协调，不赋文件权限。 | Wire不直接接受任意Root/Holder。Root由授权workspace/session checkout解析，holder由受认证client与真实session绑定；renew/release核验主体和lease代际。不能通过伪造holder解除别人lease，也不能把持lease当文件授权。 |
| DG-11 | `runtime/hub_leases.go::ClaimHubTask/RenewHubTaskLeases/ReleaseHubTaskLease` | Task lease是durable admission；检查任务dependency，默认15min、自动过期；仍依赖真实session policy/run lock/worktree。API允许host指定已存在的Root/Holder。 | 复用现有Task lease，禁止remote/plugin任意代称holder；workspace membership、祖先关系和operation权限在facade检查。client心跳和Task lease寿命分离：Desktop断线不停止worker续租。 |
| DG-12 | `runtime/approvals.go::ApproveChecksRequest/ApproveBindingRequest/ApproveChecks`; `internal/session/approvals.go` | 有current digest、新epoch、精确check set覆盖、stale拒绝等保护；Actor、ApprovedBy、DecisionRef是host供应的身份/来源声明。 | IPC不得由caller JSON自报`ApprovedBy=user`或`experiment-freeze`取得授权。Facade从认证身份、审批challenge和已核准decision得到这些字段；client呈现只是流程，Daemon落审计与再次核验。连接重建不能恢复已失效approval。 |
| DG-13 | `runtime/child_recovery.go::RecoverNativeChild`; `child_recovery_grant.go::AuthorizeNativeChildRecovery` | 公共方法明确是Host operation，内部加`session.WithHostRecovery`；拒绝工具伪造ParentResume；按旧RunID/epoch、原launch contract和worktree测量恢复；同命令可查结果。 | 只能授权Host主体调用，不给普通plugin/tool同等入口；wire command绑定parent/child/run/epoch和host decision。复用ADR-0025控制，禁止Daemon Open自动Resume任意child，也不自动重跑outcome_unknown副作用。 |
| DG-14 | `runtime/dap_debugger.go::initDebug/DebugStart/startProgramDebug/SetDebugGrant` | DAP manager与Engine同寿命，dapContext独立Background；Host DebugStart仅在启动期间联动caller cancel，成功返回后detach，manager lifetime约束执行；DebugGrant内存、session粒度，revocation关闭owned adapters。 | 这是可复用的“请求准入与运行寿命分离”实例。Daemon内client reconnect可继续看真实debug状态；daemon重启不自动恢复旧grant或debug adapter。Grant/Takeover必须绑定真实principal；agent evaluate与human evaluate仍保留区分。 |
| DG-15 | `runtime/lsp.go::lspManagerFor/lspForRun/LSPStart/LSPStop/LSPRename` | 每workspace缓存manager，按需起server；run trust决定能否启动新server；host可显式start；LSPStop会停止该workspace所有语言server并忘记manager。Rename仅返回workspace edit，不替host应用。 | 多client共用manager，关闭一个view不调用LSPStop。StopAll为workspace管理操作，需activity/lease协调。不得暴露任意LSPConfig command造成越权spawn。Rename写入仍过CAS/path guard/WriteLease；unsaved buffer overlay不应据此被宣布已经支持。 |
| DG-16 | `runtime/plugins.go::PluginRegistry`; `runtime/engine.go::SetPluginEnabled` | registry是进程内扩展；global enablement文件修改即时作用于当前Engine，其他已开的Engine在下次open才应用。 | 多workspaceDaemon要明确同一操作影响scope与传播时机，或集中协调对各Engine应用，不能UI显示全部disabled而其他Engine仍运行。复用registry，不引入第二套manifest/enablement事实库。 |
| DG-17 | `runtime/lsp.go`、`dap_debugger.go`、`runtime_events.go`等type aliases；`runtime/engine.go::Health/SessionInfo` | 公共runtime直接alias internal types，部分结果含RawMessage、filesystem paths、PID、store path；Event也alias pluginapi.Event。 | Host DTO只投影稳定identity/state/capabilities/errors；内部types可在adapter复用但不作为公开wire不可变promise。诊断路径/PID按权限最小暴露，配置和secret不原样序列化。 |

## 2. 必须明确的三个实现接缝

### 2.1 Admission commit 与 request cancellation

Daemon应拥有每workspace Engine和RunSupervisor。`Execution.Start`需要两个不同的取消领域：准入尚未提交时可以响应request timeout；提交后Run仅受明确执行deadline、用户Cancel、revoke、daemon shutdown等控制。现有普通Start不能通过直接传HTTP ctx得到这个边界，私有sessionTask也不应作为外部host的捷径。

建议计划一个小而明确的Core宿主admission能力，或Daemon受控命令处理层在其自有context里执行现有Start，并通过持久command receipt承接断线。后一方案必须清楚说明：HTTP取消后命令可能已经被接受，client应查询operation；不能宣称“断线即未开始”。不另造Agent loop，不把调度和检查复制到Daemon。

### 2.2 Snapshot 与 cursor

现有`QueryRuntimeEvents`具有页面内部的一致读，`GetRunSnapshot`没有跨Session/LiveRun/EventBus的共同cut。可以立即做的安全方案是：先订阅，获得查询基线，读当前资源snapshot，按id/cursor去重继续消费；事件当失效通知触发权威资源重读，用run epoch/revision阻止旧事件覆盖新状态。它是最终收敛方案，必须这样命名。

若Host v1宣称snapshot对应某个精确cursor且之后只应用delta，则需要独立设计一致projection：业务状态和可重放事件的事务对应关系、live-only状态epoch、snapshot watermark原子边界，以及retention失效时的完整reset。只在Facade给现在的结果改字段名无法建立该保证。不要为了wire再建一个可分叉的状态数据库。

### 2.3 Trusted Host API 与 IPC principal

现有Go API的Actor、ApprovedBy、Root、Holder、DebugGrant、HostRecovery依赖进程内宿主的可信身份。这不是现有设计错误；跨IPC后它们成为攻击输入，必须由facade生成或核验。

推荐边界：`AuthenticatedPrincipal → workspace authorization → typed operation validation → existing Core API`。不向插件暴露Engine对象；不让JSON中的actor替代认证主体；未知安全字段和required capability fail closed。query/replay/subscription每次交付仍受revocation影响；读取旧cursor不绕过当前权限。

## 3. 最小验收增量（新Daemon门禁，不重开RC3）

1. 启动Run后关闭HTTP连接，原Run继续且没有第二个Run；同operation再次查询得到相同receipt；commit前拒绝与commit后不确定响应被区分。
2. GetRunSnapshot并发Start/Stop/事件落盘/retention期间，UI按声明的收敛语义恢复，不使用未证明的原子cut；如采用新一致projection，测试必须能击穿旧组合读取。
3. 两个client观察同Run，一方关闭tab或unsubscribe，另一方与Run均继续；一方无管理员权限不能Shutdown/StopAll LSP/GrantDebug。
4. replay包含gap、cursor-expired、未知事件、非durable输出、workspace空session通知；客户端不把遗漏输出显示成完整。
5. 伪造Actor/ApprovedBy/Root/Holder/Recovery/Debug owner被facade拒绝；当前Core权限、CAS、祖先和worktree限制均保持。
6. Daemon Shutdown inventory覆盖多个workspace与Daemon自有资源；过期确认、并发admission、cleanup timeout、unconfirmed都如实呈现。
7. Daemon重启后恢复持久Session/Task/Job真实状态，旧process-local Hub retry不被伪装为可用，DebugGrant不自动复活，DAP/PTY不能恢复时报告丢失。
8. 两个workspace alias归一到一Engine；另一个workspace无法经SessionID/Root/query filter访问；旧Embedded writer未排空时拒绝切换。
9. 双client LSP共用与view detach不误停；Rename结果写回仍通过现有file guard与CAS/lease；同一终端/DAP控制采用受授权lease或generation防旧客户端控制新资源。

## 4. 审计限制

这是定向宿主接缝审计。复制目录仅有选定的runtime/internal文件；`internal/debugger`、`internal/lsp`完整manager源码未包含，因此没有推断其底层进程重建能力、request ctx全部传播细节或跨平台真实行为。没有执行新测试，没有将新需求登记成RC3生产Finding。正式实施前应在完整仓库针对新增契约补最小源码核对与验收，而非重复全仓审核。
