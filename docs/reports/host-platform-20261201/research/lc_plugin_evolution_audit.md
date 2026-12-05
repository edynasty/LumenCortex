# LC Plugin Platform 演进专项审计与建议

日期：2026-12-01。对象：父任务提供的 Core 源码副本，接受基线 RC3 `d0e631d4830ee82b2f1e91bc1367e8b1915928da`；不改用户代码、不运行测试。本文将当前实现、冻结契约与新建议分开。未复制到审计目录的 `internal/mcp` lifecycle 实现不冒充已逐行审查；相关限额语义来自 Accepted ADR-0021，已用 `runtime/capabilities.go`、`runtime/engine.go` 的调用与投影代码交叉核对。

## 1. 当前实装事实

| 领域 | 精确事实 | 证据 |
|---|---|---|
| Plugin API | `pluginapi.APIVersion == 1`，Manifest 必须精确相等；不是 SemVer range negotiation | `pluginapi/pluginapi.go:31–35`；`runtime/plugins.go:143–145` |
| 已知能力 | 仅 `session-import`、`events.subscribe`、`hooks.before-session-import`；未知能力直接 `ErrPluginCapability`，重复能力也拒绝 | `pluginapi/pluginapi.go:37–45`；`runtime/plugins.go:39–46,146–158` |
| 扩展加载 | 内置 OMP + `Options.Plugins []pluginapi.Plugin` 提供的已编入宿主代码；没有任意目录扫描、安装二进制或 Go plugin 动态加载 | `runtime/engine.go:93–95,455–466`；ADR-0012 D7/D9 |
| Registry | 每个 Engine 创建自己的 `PluginRegistry`，启动前注册，按 ID 启动、逆序停止 | `runtime/plugins.go:Register/StartAll/StopAll`；`runtime/engine.go:455` |
| 启用状态 | `<GlobalDir>/plugins.json` 只保存 version=1 和 disabled IDs；调用 Engine 即时应用，其他已开 Engine 等下次 Open | `runtime/plugins.go:SetEnabled/readPluginState/writePluginState`；`runtime/engine.go:624–627`；ADR-0012 D3 |
| 状态损坏 | plugins.json 不可读时当前 trusted plugins 仍视为 enabled，catalog 报 stateError；禁止覆盖写状态 | `runtime/plugins.go:PluginCatalog/StartAll/SetEnabled`；ADR-0012 D3 |
| Plugin Host | 只开放 SubscribeEvents 和 RegisterBeforeSessionImportHook；不交出 Engine、DB、事务、凭证或工具执行器 | `pluginapi/pluginapi.go:73–81`；ADR-0012 D4 |
| 生命周期界限 | Start/Stop/能力方法无 Core 强制 deadline；hook timeout 只终止等待、不终止 goroutine；插件自建 goroutine panic 仍可终止 Core | `pluginapi/pluginapi.go:9–23`；ADR-0012 D9 |
| 导入 | 插件返回 ImportBundle；Core 验证/派生 ID/去重/事务落库；不回放历史工具或隐藏推理 | `pluginapi/sessionimport.go:SessionImportSource/ImportTranscript`；ADR-0012 D5 |
| Event | `runtime.Event` 是 `pluginapi.Event` alias；事件带 durable Cursor/Sequence，但 SubscribeEvents 本身仍是有界 best-effort live stream | `runtime/events.go:17`；`pluginapi/pluginapi.go:75–76,84–106` |
| 工具目录 | Engine.Capabilities 是 Builtin、LSP、MCP、Local Adapter 的统一“可提供能力”投影；不是新执行器，也不是插件 UI registry | `runtime/capabilities.go:18–39,141–189`；ADR-0021 D1 |
| MCP 启用权威 | plugins.json 管 in-process plugin；mcp.json 的 disabled/include 管 server/tool；没有统一总开关复制状态 | `runtime/capabilities.go:519–665`；ADR-0021 D1、D4 |

### 不应混用的三个 capability 名字空间

1. **`pluginapi.Manifest.Capabilities`**：插件能够使用哪个受控 Host 扩展接口，例如 `events.subscribe`。当前是三项封闭集合。
2. **`runtime.Capability`**：Agent Run 可被提供的工具目录，含 ToolID、Permission、Availability 和执行约束。它继续经既有 Toolset/permission/deadline 执行。
3. **未来 Host Contract discovery**：宿主/Daemon 提供哪些协议方法、事件族、行为特性与版本；属于新契约投影。

未来 Desktop contribution descriptors 是第四类描述数据，而不是把 command/view/theme 伪装成 Agent Tools。可以共享能力检索/命名规范，不要将四者合为一套无类型字符串开关，也不要复制四套执行注册表。

## 2. 必须纠正的兼容性说法

“加可选 `ui.contributions`，APIVersion 不升，所有旧宿主自动兼容”不成立。旧 `validatePluginManifest` 会拒绝该 capability，即使 `apiVersion` 仍是 1。

精确的兼容关系是：

| 组合 | 可承诺的行为 |
|---|---|
| 旧 v1 plugin → 扩展后的新 Host | 保留三项能力与旧接口，继续工作；应有行为回归 |
| 新 plugin 只使用旧三项能力 → 旧 Host | 满足原接口/构建条件时可工作；不能读取旧 SDK 不认识的新 DTO |
| 新 plugin 声明 `ui.contributions` → 旧 Host | 明确拒绝 `ErrPluginCapability`；不是静默降级，也不是旧宿主可加载 |
| 新 UI pack → 没有该 contribution schema 的 Desktop | 安装/激活前给出需要的 UI/Host API 版本；可展示元数据，不能执行未知 action |
| 旧 Embedded Go 代码 → 新 `pluginapi` | 需要编译兼容性验证；给现有 Host interface 添加方法会破坏外部实现/mock，给 exported struct 加字段也不应承诺兼容外部 positional literal |

**推荐：保留 `APIVersion=1` 的原语义，不将其改为 loose matching。** 对支持 UI 的新版 Host，新增一个有具体消费者的、可选 capability interface，例如 `DesktopContributionSource`，返回纯 DTO；不要把方法无条件加到现有 `pluginapi.Host`。新版 Registry 仅在声明对应能力时做 interface assertion。新包声明最低 Host/Contribution schema 要求，旧 Host 继续明确拒绝未知能力。只有原有语义或必需方法发生破坏性变化才需要新 Plugin API major。

该接口名与 capability 名是设计建议，不能标成已有符号。是否给现有 Manifest 加 optional metadata，需以现有公共 Go API 的 apidiff/外部 consumer fixture 决定；也可以先在同一插件身份下增加安装描述元数据，保持原 Manifest struct 与 Host interface 不动。两种序列化形式只选择一种，不长期双写。

## 3. UI contributions 的最小安全形态

### 第一阶段建议实现的描述型范围

- Commands：稳定 action ID、标题、可用条件和参数 schema，映射到宿主允许的命令。
- Views / Sidebar / Panels：声明位置和基于受控数据模型的 renderer kind。
- Settings：schema、默认值、作用域、敏感属性（secret 不作为普通 setting 值返回）。
- Status Bar、Themes、Keybindings、Composer Actions：数据或已批准命令映射。
- Timeline Renderers：按命名空间事件类型呈现受控投影，不接收 Core 内部对象。

插件不能以 contribution 提交任意 JS、shell string、Engine 方法名或数据库查询；command invocation 经过 Host Contract 的受控路由，重新验证插件身份、用户授权、workspace scope、权限和资源版本。UI 上“按钮可点击”不是执行授权。

现有插件入口由 Desktop 按能力派生（ADR-0012 D8）应保留为默认映射，直到正式 contribution 模型覆盖且通过行为回归。不能因为引入 descriptors 就让旧导入插件消失。

### DTO 边界

可复用 Manifest 身份、版本、语义 Icon、导入 source ID，以及已有 Event 的标识字段的语义；新 Wire DTO 不应直接导出 `json.RawMessage` 中的所有内部 event payload。服务器按已认证客户端、workspace、session、sensitivity 生成公开事件投影。

`pluginapi.Event.Cursor/Sequence` 的存在不使 live subscription 自动耐久：Desktop replay/reconnect 应使用既有 Event Store 的授权公开接口。插件自己的 transient telemetry 使用单独明确的 best-effort channel；重要执行事实由 Core 持久化，不能由插件自行宣称 terminal/success/permission-granted。

## 4. 信任层级建议与本轮安全范围

| 层级 | 推荐能力与进程位置 | 实际隔离承诺 |
|---|---|---|
| Data | 内置/本地审查过的 JSON、主题、语言和固定显示描述 | 不执行任意代码；拒绝外部加载资源与可执行字段；内容仍需大小、路径、格式校验 |
| Declarative UI | Desktop 受控贡献点与 Core brokered action | UI 仅描述；每次 action 经原权限链，不能绕过 Core 认知/执行裁决 |
| Isolated UI | 将来经验证的 WKWebView/frame，最窄消息桥 | 条件能力；未实测网络/导航/文件/原生 bridge 限制前不宣称安全沙箱，也不默认允许加载任意本地 JS |
| Trusted in-process | 当前 pluginapi 的内置/宿主编译集成 | 延续完整 Core 进程权限、协作取消限制；不是第三方隔离层 |
| Trusted local worker / MCP | 当前 ADR-0021 stdio/Unix socket 适配器；未来受监督 Go worker | 进程故障隔离、deadline、显式配置；同 UID OS 访问仍可越过 broker，不能承诺任意二进制不能碰 DB/文件/凭证 |

**MVP 不新增任意不可信 executable plugin loader。** 保留当前 owner 信任并显式启用的 MCP/local adapter 路径，但明确它不满足“恶意第三方二进制无权读取同 UID 文件”的保证。对于新的第三方不可信 code/plugin 分发，只支持无执行代码的 Data/Declarative 内容；需要执行代码时拒绝激活，直到对应 OS authority boundary 被单独设计、批准并验收。

这不是撤销现有 ADR-0021，而是区分已有全权本地程序与未来细粒度第三方插件安全承诺。进程身份、0700 socket、0600 token、独立 working directory 和清理环境变量，都不能独立阻止同 UID 代码读取用户可读的 Core DB 或凭证文件。若 Owner 要第一版即支持强隔离第三方 workers，这是实质范围/平台安全决策，不能以“subprocess”替代方案。

## 5. 沿用 MCP 的能力和边界

ADR-0021 已定义：每 (workspace,server) 一个生命周期；Engine.Open 不启动 MCP；未知 catalog 在 Run 需要时有限发现；单飞启动；闲置关闭；显式 stop/edit/disable/delete/Engine.Close 清理；tool permission/deadline/event 与原执行路径一致。

冻结默认限额是 catalog start 8s、Run discovery 总预算 10s、失败 backoff 2min、call 120s、idle 10min、并发 4、单结果 1MiB、catalog 512 tools/1MiB。`runtime/capabilities.go` 读取现有 mcp 默认值并投影，不新增另一个限流器。新 Daemon/Plugin facade 应沿用当前 registry 调用，避免 UI“查看目录”启动进程或执行新 catalog discovery。

精确限制：

- include 空集合表示所有工具，不是无工具；当前禁用最后一个 include 工具会要求关闭整个 server，不能在新 UI 中反转这个意义。
- Tool 的 enable/disable 是现有 scope 的 mcp.json include 写入；server 开关是同一配置的 disabled。
- `CapabilityQuery.Allowlist` 的 nil 不限、empty 不提供任何工具，必须保留。
- Tool catalog 是配置指纹绑定缓存，不是实时探测证据；新 UI 应保留 lastError、availability.detail 与来源。
- 原 ADR 文本曾写 availability=`unknown`，当前投影代码对未发现 include 工具保留状态并用 Detail 说明；不要依据旧文档制造新 enum 或假定真实工具 schema 已知。
- 长寿命 MCP 资源的 session binding、可信 workspace、凭证 `{env:NAME}` 引用和授权方编辑 catalog 指纹规则必须原样经过原实现；Facade 不能变成无约束 MCP.Call 旁路。

## 6. Integration 插件只有一份身份，不增加第二份启用权威

当前仓库没有完整的“第三方安装记录”，只有注册的 Go 插件、plugins.json disabled 偏好与 mcp.json server definitions。新的 integration identity/inventory 是提议的组合视图，不能写成已存在统一安装系统。

推荐一份 `IntegrationDescriptor`（名称待与主文档一致）记录 plugin ID/version/content digest、UI descriptor、引用的 builtin plugin ID、MCP server ID/scope、Host/Plugin/UI API requirements。它描述组成和关联，不再存 `enabled`、tool include 或权限副本：

- Backend 的事实：仍从 plugins.json + Registry 或 mcp.json + MCP Registry 读取。
- UI 的本机显示偏好：Desktop 管隐藏/位置；不代表 backend enabled 或 grant。
- Effective state：Host 组合为 enabled/disabled/partial/needs-configuration/needs-trust/failed 等投影，逐组件解释。
- 启用/停用：分别调用既有 `SetPluginEnabled`、`SetMCPServerEnabled`、`SetCapabilityEnabled`。若提供整体操作，需要新受控编排回执明确哪些组件改变/失败，不能假称两个文件操作已原子提交。
- 安装：第一版内置与明确本地包；校验身份、路径/content hash、版本和权限，初始不自动 enable MCP。没有市场、云 registry、隐式依赖下载。
- 卸载：先停入口和新请求，撤销 grant/订阅/注册，停止组件后移除本 integration 独占文件；共享 MCP、用户数据、凭证须有明确归属和保留策略。不能删除同 ID 名称相似的用户自建配置。

新 metadata 是软件清单，不得成为第二个 grant/enablement store。对现有配置的 alias/rename 只在 projection 层建立明确映射，保留 plugin/source/native import IDs。

## 7. Daemon 多 Workspace 引入的真实新 frontier

既有 D3 允许打开的 Engine 暂不同步 global plugin switch。Daemon 长期驻留并管理多个 Workspace 后，这会变成可见和安全重要的生命周期行为；不能假定每个 Engine 自己 watch 文件即可解决。

推荐 Daemon 仅作协调者：一次授权变更由一个全局 writer 更新现有 plugins.json，再对其管理的 Engine Registry 分发明确 generation 的 reconcile，分别报告 desired/observed 状态。不可简单对所有 Engine 重复调用现有 SetEnabled：每个 Registry 的旧 disabled snapshot 可能覆盖别的更新，且每次都写同一路径。

Registry 仍是插件 Start/Stop/hooks/subscriptions 的所有者；Daemon 不创建第二套 Plugin Runtime。实现需要一个不重复落盘的内部 apply/reconcile 入口和协调测试，属于后续生产变更。新 privileged admission 应先观察最新授权/期望状态；旧的 in-flight trusted 调用仍受协作取消限制，禁止宣称已被强制杀死。未达到 quiescence 显示 draining/restart-required。

同一 stateful `Options.Plugins` 实例不能未经判断共享给多个 Engine。Daemon 必须使用 per-Engine instance/factory 或明确可共享的内置实现；本轮不将这个新 factory 签成已有 API。MCP 生命周期仍按既有 workspace/server 隔离。

`plugins.json` 读取失败时当前启用所有 trusted plugins 的冻结行为可保留在 Legacy Trusted Embedded 路径；新权限系统读取失败绝不能默认给新 executable/UI bridge grant。这需要独立的授权记录语义，不能将旧 enabled bit 当作所有权限的许可。

## 8. 必须进入兼容性门禁

1. 原三项 capability 插件在新宿主的 Manifest/Start/Stop/import/hooks/events 全部行为不变。
2. 旧 Host 明确拒绝 ui.contributions；新 Host 拒绝未实现 capability interface、未知必需 schema 与未知安全 action。
3. APIVersion1 精确匹配继续成立；新接口不破坏旧 Host mocks/SDK 编译消费者。
4. 未知 semantic icon 回退；未知 renderer/event 显示通用降级；未知权限和 mutation 参数拒绝。
5. 停用/revoke 后新操作被阻止，等待中的审批作废；旧 in-flight 调用状态准确呈现，不能假称杀死。
6. Multi-Engine global mutation 不丢更新；desired/observed generation 可查；单 Engine Start failure 不阻止其他 Workspace 打开。
7. Capability list 不启动 MCP；缺 catalog、untrusted、disabled、missing env/binary 不误报可执行。
8. include 空含义、Allowlist nil/empty、MCP session binding、catalog fingerprint 和 credential redaction 回归。
9. UI contribution 权限不提升 Agent/child launch contract，不能读未授权 Workspace/Session 或跨 identity/plugin storage。
10. 移除/崩溃/断连清理 registration、subscription、pending RPC 和 UI contributions，不能用 live event delivery 冒充 durable completion。

## 9. 专业推荐与需 Owner 决策的区分

**可由冻结原则直接推出：** 保留 pluginapi + Registry；沿用 ADR-0021 MCP；不重建执行器；facade DTO 不暴露 DB/Engine；旧 capabilities 严格拒绝规则不削弱；事件不授予认知/权限裁决权；只用本地安装、不建市场；Go 优先。

**应纳入批量 Owner 包的范围/安全决策：** 第一版只做 Data/Declarative + 既有 trusted builtin/MCP，任意不可信 executable/isolation postponed；是否要求 Daemon 第一版跨 Workspace enable/revoke 即时协调；独立 UI 执行是否进入后续里程碑；强隔离 worker 是否属于 Core 2.0 必达还是单独平台安全项目。推荐上述保守 MVP，不让 Desktop 的贡献点开发等待任意插件执行环境。

## 10. 精确引用文件

- `pluginapi/pluginapi.go`: `APIVersion`, `Manifest`, `Plugin`, `Host`, `Event`、信任/超时说明。
- `pluginapi/sessionimport.go`: `SessionImportSource`, `ImportBundle`, `ImportTranscript`。
- `runtime/plugins.go`: `knownCapabilities`, `validatePluginManifest`, `PluginRegistry.Register`, `StartAll`, `StopAll`, `SetEnabled`, `fail`, `pluginHost`、state file读写。
- `runtime/engine.go`: `Options.Plugins`、每 Engine 注册创建、`Close`、`SetPluginEnabled`。
- `runtime/capabilities.go`: `CapabilityQuery`, `Capabilities`, `mcpCapabilities`, `mcpAvailability`, `SetCapabilityEnabled`, `SetMCPServerEnabled`, `discoverMCPCatalogs`。
- `runtime/events.go`: `Event` alias、live subscriber loss/gap机制。
- `docs/adr/0012-core-plugin-platform.md`: Accepted D1–D9、2026-11-01 amendment。
- `docs/adr/0021-capability-registry-and-mcp-lifecycle.md`: Accepted D1–D7 与不重复 enablement store 原则。

本文未将建议写回冻结 ADR。后续宜以新 Accepted 决策/明确 amendment 连接其边界，并保持 RC3 验收历史原样。
