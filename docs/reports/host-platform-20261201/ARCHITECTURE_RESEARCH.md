# 成熟 ADE 源码研究与 LC 取舍

日期：2026-12-01。方法：固定 revision 的实际源码读取，辅以官方协议文档；不是 README 汇编。没有运行上游应用或模型，没有构建全部上游仓库。源码主线存在不等于某个已发布版本承诺；实验、预留及不可核实内核在下表分别标明。

## 1. 仓库、revision 与核实范围

| 对象 | 仓库及固定 revision | 实际状态与边界 |
|---|---|---|
| T3 Code | [pingdotgg/t3code](https://github.com/pingdotgg/t3code/tree/772e3d4d694ca689c8e7e4f089358177ad4ea167) · `772e3d4d694ca689c8e7e4f089358177ad4ea167` | 已实现 typed RPC、持久 orchestration events/receipts；本次未建立一般第三方 Plugin Platform 的证据 |
| Orca | [stablyai/orca](https://github.com/stablyai/orca/tree/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca) · `3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca` | stable Host facade、分级执行、manifest 实际存在；若干 contribution point 仅 reserved-empty |
| Paseo | [getpaseo/paseo](https://github.com/getpaseo/paseo/tree/0f3ed9118b848331aa5fe750df78d0764f7784d0) · `0f3ed9118b848331aa5fe750df78d0764f7784d0` | 实际 daemon/client/server plugin/provider；client bundle 与 server child 均不能据此宣称 OS 沙箱 |
| OMP | [can1357/oh-my-pi](https://github.com/can1357/oh-my-pi/tree/aa144e7187bab4a84050dd257e2864914e011d56) · `aa144e7187bab4a84050dd257e2864914e011d56` | 实际 local daemon/unit/PTY；含 Unreleased 变更；并非全部 AgentSession 均 daemon-owned |
| OpenCode | [anomalyco/opencode](https://github.com/anomalyco/opencode/tree/484289a4e84d69af90658066b3b920017a752486) · `484289a4e84d69af90658066b3b920017a752486`（dev） | 新 core/server/protocol/client 布局，真实 Rust process-daemon；event feed 为 experimental volatile，GUI plugin 为 gui-experimental |
| Codex | [openai/codex](https://github.com/openai/codex/tree/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a) · `092fc09d9a5cfa67a512b4af673cc0ba7dc4402a` | 真实 App Server/managed daemon；daemon_auto_start 标 Stable；压缩与插件面需分别看 feature 状态 |
| Claude Agent SDK | [anthropics/claude-agent-sdk-python](https://github.com/anthropics/claude-agent-sdk-python/tree/6c7754506a2643801223444cdefe6b891992e519) · `6c7754506a2643801223444cdefe6b891992e519` | SDK subprocess、control/hook/session materialization 可核实；不能等同完整 Claude Code 引擎源码审计 |
| Claude Code 公开部分 | [anthropics/claude-code](https://github.com/anthropics/claude-code/tree/b3b8f8301ce4e7031c189d95ec774c104c95791b) · `b3b8f8301ce4e7031c189d95ec774c104c95791b` | 公开 plugin/hooks/mod 类型；mods 标 early access；完整内核与沙箱实现不可核实 |
| VS Code | [microsoft/vscode](https://github.com/microsoft/vscode/tree/a56913b9e9d509030cbdd1aef2ccebd176d1ca3b) · `a56913b9e9d509030cbdd1aef2ccebd176d1ca3b` | 实际 Extension Host/manifest/contributions；extHost.protocol 是内部 RPC，不等于稳定 vscode API |

详细研究含每项进程、生命周期、API、事件、插件、权限、恢复、利弊和 LC 适用判断：

- [T3 / OpenCode / Codex](research/research_client_protocols.md)，源码文件摘要在 [source index](evidence/research_client_protocols_sources.json)。
- [Orca / Paseo / VS Code](research/research_plugin_hosts.md)，源码文件摘要在 [source index](evidence/research_plugin_hosts_sources.json)。
- [OMP / Claude / IPC](research/research_omp_claude_ipc.md)，文末为固定 revision 的文件与符号索引。
- LC 自身的 [Runtime 缺口](research/lc_daemon_gap_audit.md)、[Plugin 审计](research/lc_plugin_evolution_audit.md)、[Desktop 边界](research/lc_desktop_boundary_audit.md)。

## 2. 吸收的设计与不适用部分

| 项目 | 关键源码/符号 | 对 LC 有用的实现 | 成本、限制与不采用的部分 |
|---|---|---|---|
| T3 | `packages/contracts/src/rpc.ts`；server `ws.ts`、`LiveStreamBudget`、`EventStoreV2`、`OrchestrationCommandReceiptRepository` | 外置 typed contract、按方法 scope 授权、先订阅后 replay、持久 receipt、按条数与字节限流 | snapshot/replay 本身复杂；Desktop backend pool 的 finalizer 会 stop，不保证 quit survival；不引入 Effect/Node 和远程链路 |
| Orca | `plugin-host-api.ts::PLUGIN_HOST_API`、`gatePluginHostCall`、`derivePluginExecutionProfile`、`PluginSupervisor` | 稳定 facade 与内部 RPC 分离；since/deprecated/proposed 元数据；manifest层级与运行时执行gate | trusted-worker 是可信代码；沙箱 UI 的平台边界不应照搬；reserved agentHarnesses/skills 等不可当已实现贡献 |
| Paseo | `PluginRuntime/spawnPluginChild`、`createPluginClientRuntime`、`ProviderRegistration`、`SessionDelivery` | 同 plugin ID 的 backend/UI 合作，Provider 能力归一，按真实连接和来源所有的订阅 | Function evaluator 和 child 不是安全沙箱；subscribe 首帧缓冲不等于 durable replay；不引入 Relay/mobile |
| OMP | `daemon/protocol.ts`、`UnitTable`、`UnitPolicy`、`DaemonStore`、`rpc-mode.ts` | 资源 hold/survive 分开、generation fencing、完成通知 ACK 与短暂通知分开、计划升级不同于 crash | exec 继承 fd 不适用于断电；detached 可观测不等于已知退出码；不复制 PID 采纳/清理或任意客户端 exec 升级 |
| OpenCode | `AppOptions/HttpListenerOptions/EmbeddedRoutesOptions`、`EventFeed`、Rust process-daemon | 同一服务图支持 embedded/server；插件多宿主入口；进程 handoff generation；流溢出明确断开 | volatile SSE 不能替代 LC Event Store；普通 owner 断开可能停进程；GUI仍实验；不复刻 Rust第二守护进程或Node服务 |
| Codex | app-server-protocol 类型生成、`InitializeParams`、`connection_closed`、daemon rendezvous | 可生成公开DTO、initialize能力、protected endpoint、pending approval delivery、drain | thread 与 client-owned command 断线行为不同；并非所有通知都持久；不能把其线程模型替换 LC Cognitive/Session authority |
| Claude SDK | `ClaudeSDKClient`、`SubprocessCLITransport.close`、`Query.initialize`、`parse_message` | 显式control protocol、安全必需hook不支持时拒绝、Session数据恢复边界 | close/atexit终止CLI不适合Desktop寿命；permission callback并非每次tool执行；闭源核心保证未核实 |
| VS Code | `registerExtensionPoint`、`validateExtensionManifest`、`ExtensionHostCrashTracker`、`_deactivateAll` | contributions与engine range、稳定/拟议API区分、disposables、bounded restart/circuit breaker | 扩展host可靠性≠沙箱，多个扩展可共进程；不用其私有RPC作Host合同，也不由组件复用引入第三方VS扩展 |

## 3. 对关键争议的源码结论

### 3.1 稳定性来自明确公共契约

T3 的 contract package、Codex 的 public protocol crate、Orca 的 stable Host API 都显示：仅仅把内部方法套 RPC 并不会隔离内部演进。LC 当前 `runtime` aliases、trusted callbacks、Engine pointers 和 grant 参数需要 DTO/authority mapping。可复用现有稳定字段语义，不复制业务状态机。

### 3.2 “有 Daemon”不能推出“Agent 一定后台继续”

T3 backend 生命周期依附 pool scope；OMP AgentSession RPC EOF 仍 dispose；OpenCode process-daemon 普通 owner disconnect 不等于计划 handoff；Claude SDK 默认 parent close 清理 child。LC 必须自己定义已准入 Run 归 daemon、view/connection detach 不 cancel，以及显式 shutdown 与 crash 的不同结算。

### 3.3 通知、重放、幂等是三种机制

T3 提供 retained orchestration events 和独立 command receipts。OpenCode 的 SSE 明确 volatile。Paseo 的首事件缓冲只解决订阅 handshake。OMP 区分 ACK completion 与 best-effort notification。LC 应复用原 Event Store，给持久metadata、临时progress和PTYbytes不同保证；请求重试由 receipt 处理，不能靠“我看见同一事件”断定未重复执行。

### 3.4 Plugin tier 需要真实执行边界

Orca 的声明与worker profile值得参考，VS Code可执行扩展的同用户权限也提供反例。进程隔离只降低崩溃污染，不能阻止同UID任意代码读取用户可读的数据库/凭证。LC首版支持声明式贡献和现有明示可信路径，真正不可信worker在OS约束证明前不开放。它不改变原 Plugin API 或 Capability Registry 的权威。

### 3.5 HTTP over local transport 的选择

Docker `go-connections` 的 Unix/Named-Pipe dialer、`go-winio` 的 listener/ACL、Go标准HTTP共同提供成熟传输材料。JSON-RPC不自带stream replay；Connect双向流要求HTTP/2；gRPC需要额外IDL/codegen。LC已有Go/JSON和Go Desktop bridge，第一版单一HTTP1.1/JSON/NDJSON最少引入新结构，具体比较见 [IPC](IPC_PROTOCOL_DESIGN.md)。这些是LC约束下的取舍，不表示gRPC或Connect不成熟。

## 4. 可行性验证与严格边界

本轮仅执行一个标准库小程序，位于新建临时目录，与LC代码/数据库隔离。macOS Go 1.26.5 / darwin arm64、网络依赖关闭：HTTP/private UDS、逐帧 NDJSON、取消订阅、不随订阅取消的合成worker、body limit、显式stop、清理，共7项断言通过，exit0。记录见 [结果](evidence/ipc-feasibility/macos-result.json) 与 [stdout](evidence/ipc-feasibility/macos-stdout.log)。

该证据不验证真实 Core 准入、身份认证、peer UID、Windows Named Pipe、持久幂等、崩溃恢复或Desktop行为；这些已列为将来gate。未执行上游套件，也未以公开repo声明替代闭源实现证据。所有 schema/API 代码块均为设计草案；不应复制进生产即视为实施授权。

