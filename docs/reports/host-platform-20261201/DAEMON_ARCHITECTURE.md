# LC Daemon 架构

状态：PROPOSED / NOT_IMPLEMENTED。推荐为 Core 2.0 架构计划的后续 Host Platform 阶段；不改变 RC3 已完成的验收。

## 1. 目标与进程关系

```mermaid
flowchart TD
  UI[Desktop WebView 与工作台] --> BR[Desktop Go Bridge 与 Host Client]
  CLI[CLI Host Client] --> IPC[本地 HTTP IPC]
  BR --> IPC
  IPC --> DH[Go Daemon 与 Host Facade]
  DH --> EM[Workspace Engine 管理]
  EM --> E1[Workspace A Engine]
  EM --> E2[Workspace B Engine]
  E1 --> P1[既有 Store 与 Event Store]
  E2 --> P2[既有 Store 与 Event Store]
  E1 --> R1[Run Job Task Recovery Cognitive]
  E2 --> R2[Run Job Task Recovery Cognitive]
  EM --> X[受控 LSP DAP MCP 与 PTY]
```

以上新增宿主、IPC、Host契约与客户端适配均为设计；现有 Engine 与存储保持实现所有权。Daemon 归属 Core 仓库，入口推荐 `lcx-go daemon` 命令族，使用一个 Go binary 的服务模式；Desktop不包含Node业务后端。

第一版一个 OS 用户、一台机器、一个正常 profile 的 Daemon；测试 profile 使用完全独立目录和端点。一个 Daemon 管多个 canonical workspace，通常每 workspace 一个 Engine+Supervisor；同一路径的别名经现有state binding归一，不重复打开成两个逻辑 workspace。不同workspace不共享Session、数据库句柄、grant或文件根。

## 2. 做什么与复用什么

| Daemon 新宿主责任 | 必须复用的 Core 能力 |
|---|---|
| 端点、认证、客户端注册、版本协商、限流 | Host Facade；不把Registry的可用性当权限 |
| workspace handle与Engine cache/引用 | `OpenContext`/state binding/schema lock |
| 已准入Run的长期context及receipt查询 | `RunSupervisor`、BeginRun/epoch、原取消/终态路径 |
| 多client订阅与有界交付 | 原EventStore、Subscribe/Resume、稳定客户端重读 |
| 全局插件配置协调 | 原PluginRegistry/MCP Registry与既有enablement存储 |
| 聚合健康、日志、shutdown inventory | Engine Health/diagnostics/Shutdown；不伪造已终止 |
| 产品升级drain与binary handoff | 原schema migration/locking/recovery；不live迁移任意执行堆 |

不添加第二套Session DB、Run状态机、Task系统、Recovery扫描器、Cognitive调度器。Daemon自身只保存宿主元数据：client授权、endpoint/instance generation、显式打开workspace索引、安装描述引用。业务receipt尽量落现有Core命令事务；不得仅保存在daemon内存后声称重启幂等。

## 3. Workspace 生命周期

状态：`closed → opening → ready → quiescing → stopping → closed`；quiescing可取消，stopping不可取消；错误为 `open_failed/blocked_schema/needs_repair`。两个client同时open同一workspace合并为一次Engine打开。视图释放降低attachment引用，但活动Run/Job/Task、LSP/DAP或显式keep-open继续保持Engine。未运行且无attachment时可以按可观测闲置策略关闭；不能因UI tab消失触发Engine.Close。

`workspace.release` 只是释放连接引用。`workspace.close` 是带操作权限、库存摘要与版本precondition的业务命令；有工作时先给inventory，选择等待时只关闭新顶层准入，不调用原Shutdown；自然完成或明确确认终止后才走不可撤回的原Shutdown路径。多workspace的某个open或插件故障应标记其状态，不能无条件关闭其他workspace。

Engine资源上限保留；Daemon另有进程总内存/活跃workspace/stream预算与准入背压。它不扩大既有每Run/Job上限、不将资源不足静默变成无限队列。初始总量参数需在多workspace fixture实测后冻结，不在设计报告编造性能保证。

## 4. 运行所有权

命令先由当前client grant、workspace trust、Session/Run precondition校验；Core准入与receipt在清晰提交边界关联。准入前caller取消仍可阻止启动；提交后必须由Daemon持有的服务context拥有执行，HTTP返回、连接掉线或Desktop退出不再取消它。

既有 `RunSupervisor.Start` 普通路径继承caller，因此实施需要一个窄的宿主准入接缝，或能够证明等价的daemon-owned context交接；不能简单 `context.Background()` 然后忽略准入前取消。新接缝必须保留 `trackRun`、source fence、budget、epoch、worktree lease和显式cancel。其正确性是HP-G09/G10门禁。

Daemon crash后重新启动复用Core对账；不会根据上次UI显示running就再次发起模型调用。后台任务持续运行的保证只跨**客户端**生命周期，不跨任意Daemon/OS失败。

## 5. PTY、LSP、DAP 与插件资源

实际Desktop `app_inspector.go`/`terminal.go` 创建并持有交互PTY，使用 `creack/pty`；退出和换workspace `CloseAll`。这些PTY当前不是Core Job。迁移它们是新宿主能力，不能声称已有Core PTY可直接复用。

推荐目标是一个Core仓库下的终端服务封装，复用既有路径/权限/进程所有权原则，吸收Desktop现有PTY操作代码；不把所有终端伪装成Run Job。终端拥有 `terminalId/generation`、workspace绑定、输入controller lease、多个只读observer、短有界输出ring和显式stop。断开attachment不会关闭daemon-owned终端；断线输入不重放。Daemon crash后v1报告 `lost`，不承诺恢复PTY master fd、shell heap或退出码。

迁移期旧Desktop本地PTY明确标为临时资源，保持原退出语义，不能宣传它已经后台保活。正式宣布Daemon产品完成前，所承诺的终端功能须迁移并通过门禁；不因为先交付Agent宿主而把它虚报完成。

LSP按workspace共享，按消费者引用和闲置策略管理，不能把一个视图关闭映射成 `LSPStop` 停全部server。磁盘文件服务先行；多client未保存文档以独立bufferId/version隔离，overlay能力在CORE-REQ-06另立接口，不能用当前全局documentVersion猜测。

DAP由显式Session/调试grant拥有；detach UI不自动resume/approve。最后observer离开时默认继续保留调试会话但不新执行求值，发出可见状态；用户可显式stop。paused target消耗资源，退出/升级库存必须包含。Daemon crash后不可恢复call frame引用；重新启动新Debug generation并要求重新授权。

插件worker/language-server/MCP出错记录为具体资源失败，不等于Engine失败。内置进程内插件仍可能影响整个Daemon，见安全文档；不得承诺进程级完全隔离所有现有插件。

## 6. 启停、健康与部署

推荐按需启动的每用户服务：macOS由用户级launchd宿主管理，Linux对应user service；不安装root系统服务，不默认开机发起Agent，不默认后台登录模型。统一Go入口提供ensure/start/status/stop；平台只适配宿主安装与listener。服务管理器重启Daemon仅恢复状态服务，不自动重放待执行副作用。

启动流程：锁定service identity→验证端点目录→载入授权/协议→监听受保护本地端点→按显式workspace清单懒Open→报告ready/degraded。服务已监听不代表全部workspace已健康；握手必须可在workspace迁移失败时给诊断。

健康分 liveness、readiness、workspace health、resource pressure、event persistence health；敏感信息需认证，未认证探测仅返回最小存在信息或拒绝。日志带requestId/commandId/RunId与脱敏错误，不记录secret、隐藏推理、全量工具入参或无授权文本。

## 7. 故障范围与后续扩展

一个Go进程管理多个Engine是首版唯一推荐，降低进程和缓存重复。某个不受控in-process插件panic goroutine、OOM或runtime故障仍可能影响所有workspace；这是受信代码边界，不伪装成workspace故障隔离。若未来有实测资源/可靠性需求，再引入受控workspace worker，但不能提前复制Runtime或给当前方案附带第二进程架构。

远程网络、手机、Relay、多设备同步和集中plugin注册中心均不在此设计依赖链；将来可以在同一Host Contract外加受审transport/auth，但不能据此在v1开放TCP监听。

