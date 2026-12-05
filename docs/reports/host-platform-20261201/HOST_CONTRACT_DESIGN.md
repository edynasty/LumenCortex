# Stable Host Contract 设计

状态：PROPOSED / NOT_IMPLEMENTED。依赖：HP-01、HP-02、HP-03、HP-04。当前代码证据见 [现状](CURRENT_ARCHITECTURE_AND_FRONTIER.md)；兼容门禁见 [Compatibility](CORE_DESKTOP_COMPATIBILITY.md)。

## 1. 唯一公共边界

推荐 Core 仓库新增 `hostapi` 契约、`host` 实现与 `hostclient` Go Client；具体包名在实施时遵守仓库惯例，但职责保持单一。

- `hostapi`：稳定 DTO、错误码、方法描述、版本和能力规范；只依赖标准库与经审查的稳定值类型，不 import `internal`、Engine、provider client 或 Wails。
- `host`：认证上下文后的用例处理、scope解析、幂等入口、DTO映射；复用 `runtime.Engine/RunSupervisor` 和现有 Store/Registry，不另写 Run、Task、Recovery。
- `hostclient`：同一契约的 Go Client、错误解码、分页、重连与通知去重；不含 UI、不自行重试未知副作用。
- Embedded Adapter 与 IPC Server 都调用同一 `host` 用例层。前者是迁移期宿主方式；后者为目标部署方式。两者不能各有一套准入、恢复或权限实现。

不把 `runtime.Engine` 整体标为稳定 wire，不反射导出 Engine 所有方法，不直接序列化内部 struct。现有受信 Go embedding API 保留；Desktop 新功能以 hostapi 为唯一契约依赖。

## 2. 复用与隔离

| 当前类型/能力 | 处理 | 理由 |
|---|---|---|
| Session/Run/Job/Task ID、Tool ID、modelRef、相对路径 | 复用语义，定义独立稳定标量 | ID不成为权限；不让客户端解析内部命名规则 |
| `pluginapi.Manifest` 与 `pluginapi.Event` | 保留旧 API；映射到 Host manifest/event view | 原API1 exact；wire需scope/兼容字段且不能被内部alias牵动 |
| `SessionInfo`、`WorkspaceFile`、使用量等值投影 | 字段审计后复用已有JSON语义；hostapi定义独立DTO并显式map | 避免无理由改名，同时阻断内部类型演进泄漏 |
| `RuntimeEventPage/Query`、`WriteLease`、`ApprovalRecord`、LSP/DAP aliases | 稳定DTO隔离 | 当前指向internal；authority字段需由server派生 |
| `SessionHandle`、Engine、RunSupervisor、store、channel、context、callback | 仅实现层 | 不能过wire，不是长期公共值类型 |
| provider raw error、opaque echo、raw config secrets | 不输出；稳定错误/安全投影代替 | 隐私、凭证与协议私有语义不能泄漏 |
| Cognitive graph内部节点结构 | 按Reader和授权投影成Evidence/Memory视图 | 不能让UI直接决定promotion、privacy、冲突和有效性 |

`protocol` 继续承担 provider/tool 的既有职责；`hostapi` 不借这个名称将两类协议混在一起。共用的 JSON leaf schema 通过单一来源生成，避免手抄二份。

## 3. 逻辑领域与真实入口

以下是一个方法目录的分组，不是十二个独立微服务。命令和查询都经过同一授权/版本入口。

| 逻辑域 | 首批稳定用例 | 当前复用/限制 |
|---|---|---|
| Workspace | discover/register/open、snapshot、trust view、release attachment、显式 close | `OpenContext`/StateInfo；open≠trust；close需库存确认 |
| Session | create/list/read/messages、UI metadata patch、archive/delete preview+confirm | Engine session API；UI patch仅允许UI namespace |
| Execution | start/read/cancel、Job list/read/cancel、shell result | Supervisor/Jobs；admission receipt持久后运行归Daemon |
| Agent | catalog、subagent tree、recovery plan/inspect/explicit recover | ADR-0025；不是另建Agent生命周期 |
| Task | TaskState read/edit、dispatch、result disposition、Hub commands | 原TaskMark/TaskState/Hub ledger；版本CAS |
| Events | subscribe/resume、snapshot/resync、event details | 原EventStore；不同可靠性通道明确区分 |
| Tools | capabilities/catalog、配置与允许范围、安全可用性 | Registry只描述；不提供绕过Run权限的万能 executeTool |
| Debug | Agent debugger view/control、DAP start/control/stop | current grant与epoch；UI断开不等于批准或resume |
| Cognitive | 状态、有限graph/evidence/memory查询、受权生命周期操作 | 原Framework准入/结算；不传隐藏推理 |
| Configuration | 有效配置投影、版本化patch、模型/凭证可用性 | Core做config merge；secret只做写入/删除/状态，不读回 |
| Permissions | trust、approval inventory、approve/deny/revoke | Host显示决定，Core重新检查scope/digest/epoch |
| Plugins | catalog、validate/install data package、enable/disable/remove、contributions | 原plugin/MCP registry；新可执行模型需单独安全门禁 |

文件读/CAS/lease、Git、LSP、PTY作为 Workspace/Execution 下的能力，不为满足领域列表复制业务逻辑。CORE-REQ-02写入和overlay等未实现能力返回 `NOT_SUPPORTED`，不由客户端临时直接写盘兜底。

## 4. DTO 与方法草案

以下是设计草案，不是现有可调用 Go API：

```go
// Sketch only; no production code is added by this package.
type Scope struct {
    WorkspaceID string `json:"workspaceId"`
    SessionID   string `json:"sessionId,omitempty"`
}
type Preconditions struct {
    RunID        string `json:"runId,omitempty"`
    SessionEpoch string `json:"sessionEpoch,omitempty"` // decimal string
    Revision     string `json:"revision,omitempty"`
}
type StartExecutionRequest struct {
    CommandID    string        `json:"commandId"`
    CommandNamespace string    `json:"commandNamespace"` // server-issued durable namespace
    Scope        Scope         `json:"scope"`
    Preconditions Preconditions `json:"preconditions"`
    Input        string        `json:"input"`
    AgentID      string        `json:"agentId"`
    RequiredCapabilities []string `json:"requiredCapabilities,omitempty"`
}
type CommandReceipt struct {
    CommandID string `json:"commandId"`
    Phase     string `json:"phase"` // rejected | admitted | settled
    Outcome   string `json:"outcome,omitempty"` // succeeded | failed | cancelled | outcome_unknown
    DispositionRef string `json:"dispositionRef,omitempty"` // additive inspection/handling record
    RunID     string `json:"runId,omitempty"`
    Epoch     string `json:"sessionEpoch,omitempty"`
    ResultRef string `json:"resultRef,omitempty"`
}
type HostError struct {
    Code      string `json:"code"`
    Message   string `json:"message"` // safe human explanation, not a matching key
    Retry     string `json:"retry"`   // never | same_command | after_reconcile
    Details   json.RawMessage `json:"details,omitempty"`
}
```

不加入客户端可伪造 `ApprovedBy`、OS PID、Root、Holder、parent grant 或ProviderFactory。被授权的父/子关系、工作区路径、租约owner均从server当前状态派生。`Input` 是用户明确提交的消息，不等于允许任意系统提示词/role覆盖。执行参数采用经catalog/contract约束的可选项；缺省值仍由Core解析。

`Revision` 是不透明相等性令牌，不能按大小比较；客户端刷新采用单个进行中请求和dirty重读。原执行 `outcome_unknown` 不因人工核验或处置完成而改成成功；后续处理由 `dispositionRef` 关联新记录。

请求超时、admission截止、Run绝对截止、Job总寿命是不同字段和不同预算。不能把HTTP30秒变成Agent30秒，也不能因重连或resume刷新原3600秒寿命。

## 5. 四种版本与兼容窗口

| 版本 | 管理对象 | 推荐规则 |
|---|---|---|
| Product SemVer | Core + Desktop发行物 | 继续同版本、Core先发；不使用Host API版本代替产品版本 |
| Host API | 方法/DTO/错误/生命周期/权限 | `1.x`只增兼容能力；安全行为变动必须做语义兼容审查 |
| Wire Protocol | framing、handshake、cursor envelope、stream控制 | `1.x`向后可读；major不兼容明确拒绝，不静默降级 |
| Plugin API | 原进程内API及可选贡献面 | 原APIVersion1 exact不变；新增独立贡献schema与能力协商；破坏原Plugin/Host接口才升major |

建议支持整个 Host/Wire major 内的旧客户端；破坏式major至少同时保留前一major一个统一产品minor窗口，且不少于90天，取较长者。该维护成本由 Owner 在 HP-04 决定。首个v1没有承诺兼容不存在的旧wire；现有Desktop受Embedded migration fixture保护。安全紧急撤权可以拒绝旧客户端的危险操作，但必须给稳定错误和可诊断原因，不以“兼容”放宽权限。

弃用顺序：新增替代→能力和文档标记deprecated/since/replacement→记录无敏感数据的旧调用计数→支持窗口与Owner迁移确认→下一major删除。公开Go struct不增加无默认方法要求；新增service接口采用独立可选接口/客户端方法，避免给第三方mock/interface强制新增方法。

## 6. 未知项的处理

| 情况 | 客户端/服务端行为 |
|---|---|
| response新增可选字段 | 旧客户端忽略，保留已知语义 |
| 新增状态枚举 | 显示unknown/raw label、保守禁用危险按钮；不可当success/idle |
| 未知可选事件 | 收到且验证envelope后可推进传输cursor；必要时刷新资源，不能形成业务ACK |
| 未知required事件或unsupported schema | resync/readonly；必要操作拒绝；禁止假装已应用 |
| 新请求字段 | 只有协商支持才发送；mutation未识别字段拒绝。尤其precondition/authority不得忽略 |
| unknown required capability | `NOT_SUPPORTED`；不得降级为更强权限或更弱校验 |
| plugin未知required capability | 拒绝激活；可选贡献只有双方支持才提供 |

分开 `receivedCursor` 与 `appliedRevision`；事件已显示、请求已准入、Task结果已消费、用户已批准，是四个不同事实。

## 7. Capability Discovery

握手报告 `hostApi`、`wireProtocol`、`productVersion`、server instance与能力版本。工作区级 capabilities 复用Registry并加Host方法可用性：`supported / available / permitted` 分开。显示一个Capability不是授权；切换trust、禁用插件、父Session撤销或grant过期后，每次真正执行重新校验。

能力名示例：`execution.start.v1`、`events.session.resume.v1`、`files.read.v1`、`files.write.cas.v1`、`recovery.native-child.v1`、`terminal.attach.v1`、`plugins.declarative.v1`。这些是候选命名，schema冻结后纳入兼容基线；不存在的能力不会因为握手字段预留而变为available。

## 8. 稳定错误语义

| 稳定码族 | 映射原则 |
|---|---|
| `NOT_AUTHENTICATED/PERMISSION_DENIED/WORKSPACE_UNTRUSTED` | 认证、操作grant、项目trust分开，统一不执行 |
| `RUN_HELD/CAPACITY_EXCEEDED/LEASE_CONFLICT` | 同时存在的真实资源约束；不能重置已有Run |
| `PRECONDITION_FAILED/STALE_EPOCH/IDEMPOTENCY_CONFLICT` | 本次意图和当前身份不一致，先刷新，不换commandId盲重试 |
| `RECONCILIATION_REQUIRED/OUTCOME_UNKNOWN` | 未知副作用保持未知；不自动重放 |
| `CURSOR_EXPIRED/CURSOR_SCOPE_MISMATCH` | 明确重建视图，不能静默当从0完整重放 |
| `SCHEMA_TOO_NEW/NOT_SUPPORTED/VERSION_INCOMPATIBLE` | 拒绝不安全替代；旧binary不自动降库 |
| `SERVER_DRAINING/UNAVAILABLE/DEADLINE_EXCEEDED` | 结合receipt阶段判断可重试性；网络失败≠未准入 |

由Core已有sentinel/typed错误映射，未认识的内部错误统一安全 `INTERNAL` 并给诊断ID；不向UI泄漏DSN、secret、raw Provider body或依赖错误格式。错误文案可改，code与副作用保证不能悄悄改变。

## 9. 对 Desktop 修改频率的承诺

Agent loop、compaction、Cognitive检索/结算、数据库迁移、Provider routing、Tool scheduler、Memory retrieval、Harness策略在既有契约语义不变时，应不要求Desktop UI/业务改动。Embedded阶段Core升级需重建/更新模块pin；IPC阶段兼容服务升级可继续服务旧客户端。DTO mapping变化应限于Core Facade；Wails桥事件shape调整限于Desktop Adapter。新增可见产品能力、交互安全授权、编辑器协作模型改变才需要UI演进。

不承诺“一次适配后任何变化永不修改Desktop”。承诺是让必须修改的位置、原因、兼容窗口和验收证据可预测。

