# 现有 Plugin Platform 的渐进演进

状态：PROPOSED；承接 ADR-0012、ADR-0021，未创建第二套插件运行时。详细源码对照见 `research/lc_plugin_evolution_audit.md`。

## 1. 当前边界必须如实保留

`pluginapi.APIVersion=1` 精确匹配。`Manifest.Capabilities` 的当前已知集合是 `session-import`、`events.subscribe`、`hooks.before-session-import`，未知能力被拒绝。`Host`仅有订阅事件与注册import hook两类方法。插件在Engine内按ID启动、逆序停止；启动/能力方法没有Core强制deadline，hook timeout只结束等待，不杀死handler goroutine。插件自建goroutine panic、os.Exit、资源耗尽仍可能影响Core。

`runtime.PluginRegistry`负责可信内置/宿主编译代码；ADR-0021的MCP/local-adapter负责进程外工具。Capability Registry统一描述tools、可用性和限制，实际执行仍经原权限、deadline、events、execution records。不能用新UI contribution直接调用隐藏执行器。

## 2. 一个插件身份，三种贡献领域

| 领域 | 贡献 | Owner |
|---|---|---|
| Core extension | 现有session import、events、hooks；MCP/tools/local adapter；将来受控服务 | Core Registry与Daemon lifecycle |
| Desktop extension | commands/views/sidebar/panels/settings/status/themes/keybindings/composer/timeline的声明 | Desktop Workbench Contribution Registry |
| Integration extension | 同一plugin ID关联后台与UI，例如GitHub/Jenkins/Docker/用量/Session Import | 后台归Core/Daemon，UI归Desktop；共享中性DTO/schema |

三者是同平台的不同贡献面，不是三个独立安装、启用或权限系统。Host discovery聚合catalog但保留source、trust与availability；不把Plugin manifest capability、Agent tool capability、Host method capability和UI贡献ID混成一个字符串权限开关。

## 3. Manifest 与版本兼容策略

推荐保留旧 `Plugin` 和 `Host` 接口；为新贡献采用可选能力interface与声明式package描述，不往原Host接口塞新的必需方法。外层package引用既有plugin ID/MCP定义与贡献schema，不包含Engine指针、数据库路径或可执行任意Host方法的callback。

候选描述（设计例，不是现有可安装格式）：

```json
{
  "schemaVersion":1,
  "id":"example.github",
  "version":"1.0.0",
  "requires":{"hostApi":"^1.0","desktopContributions":"^1.0"},
  "executionProfile":"declarative",
  "core":{"mcpReference":{"id":"github","scope":"global"}},
  "desktop":{"commands":[{"id":"example.github.open-prs","title":"Pull Requests","action":"integration.github.list"}],"views":[{"id":"example.github.prs","kind":"table","dataAction":"integration.github.list"}]},
  "requestedPermissions":["integration.github.read"]
}
```

`requestedPermissions` 只是请求，不是已授予。action是已登记的typed Host action，不是任意URL/shell/Go method。server依plugin principal与scope检查；UI不可把manifest内容直接eval。

| 组合 | 支持策略 |
|---|---|
| 旧API1插件 → 新Host | 保留三个已知能力及原接口，通过旧fixture验证 |
| 新插件仅旧能力 → 旧Host | 依原API1契约；不要因新package版本假定必然可用 |
| 新插件声明新required capability → 旧Host | 明确拒绝；旧Registry会拒绝unknown，不能宣称透明兼容 |
| 新UI descriptor → 不支持的Desktop | 预检隐藏/拒绝不支持的贡献，后台是否独立可用由manifest说明；不悄悄丢必需安全UI |
| 改变Plugin/Host必需方法或语义 | 新Plugin API major/adapter窗口；不是随产品版本自动改变 |

产品Core/Desktop统一版本与plugin自身version并不冲突；Plugin API/贡献schema有独立兼容范围。添加 `ui.contributions` 可以保持新Host的API1旧插件兼容，但不能让旧Host接受它；这是方向性兼容。

## 4. 四种执行profile与本轮建议范围

| Profile | 能做什么 | 隔离事实 | 首版 |
|---|---|---|---|
| Data | 模板、主题token、声明式静态数据、导入格式说明 | 不执行代码；仍校验路径、大小、HTML/SVG等内容风险 | 纳入 |
| Declarative | 受限schema组合commands/views/settings/status/composer/timeline | Desktop自己的可信renderer处理；所有后台action重新授权 | 纳入，先实现有消费者的贡献点 |
| Isolated UI | 独立realm/webview中的定制UI | 只有CSP、origin、bridge、network、storage、native-message等实测后才有隔离保证；iframe不是充分条件 | 设计接口，默认关闭，后续gate |
| Trusted Worker | 本地受信进程/adapter服务 | 有进程故障边界，无自动OS沙箱；不能承诺阻止其读用户文件 | 保留既有显式可信MCP；新增通用worker loader后续 |

内置插件继续可进程内运行；动态Go plugin、任意JS模块加载进Daemon/WebView、Node业务后端均不推荐。若用户明确要求执行不可信worker，必须选择真正受限runtime或OS身份隔离并通过安全验收；本包不以Trusted Worker标签掩盖未经授权访问。

### 声明式贡献的最小优先级

先稳定 commands、settings、views/panels、status和timeline数据renderer；sidebar定位、theme/keybinding使用现有Workbench registry；composer actions仅产生受控输入/typed action，不可直接提交高权限调用。没有具体消费者的贡献点登记reserved，不生成空运行系统。保留LC拥有tabs/groups/布局及VS Code editor复用决定，不自动加载第三方VS Code扩展。

## 5. 安装与生命周期

首版仅内置与明确选取的本地package，不建市场/云registry。安装步骤是验证身份/版本/schema、canonical package根、内容摘要、路径边界和所需能力，生成disabled安装描述；不运行postinstall、shell prepare或自动联网下载。package asset只能从批准根读，拒绝路径穿越/指向根外symlink。

`installed_disabled → enabling → active/degraded → disabling → disabled → removing → removed`。每次激活有instance generation，注册的hook/subscription/lease/handle均挂在同一资源scope，Stop/disable时幂等撤销。in-flight调用按当前契约完成或合作取消；对忽略context的进程内代码不得声称已终止。需要真正kill的工作只放到受控进程host。

启用前分别验证backend和UI兼容/permission；两者独立optional时可报告partial active。涉及 `plugins.json` 与 `mcp.json` 的组合变更报告逐组件结果，不假称两个现有文件具有共同原子事务。禁用UI不能自动停被其他Session使用的共享MCP；禁用backend会撤回相应UI动作，但不清空未授权删除的数据。

卸载先withdraw新调用→关闭属于此plugin的资源→等待/报告未决effects→删除安装描述与owned cache。保留用户配置/历史结果的策略显式显示；删除持久plugin数据需Owner确认且不删除Core Session/event证据。出错保留diagnostic，不能反复自动重启造成无限副作用。

## 6. 多Workspace enablement的一致性

当前Registry每Engine持有disabled snapshot、写全局plugins.json并只应用自己。Daemon不可循环调用多个Engine.SetPluginEnabled来“广播”，因为各自旧snapshot可能回写覆盖其他变更。

推荐一个全局desired-state写入者，新增跨进程配置协调锁/revision-CAS，并复用现有原子文件写入；当前Registry的mutex/rename不是跨Engine CAS。一次写入后增加generation，向各已打开Registry发送**不再次写配置**的reconcile，报告desired/observed generation与pending/error。Registry仍负责实际Start/Stop、hook和事件资源。MCP保留每scope配置和include/disabled权威；新installation记录只关联，不复制enabled状态。

升级后的SetEnabled/CLI入口统一交给该协调器；同一Daemon管理期内不支持旧binary直接并发写plugins.json作为受保证的配置操作。对手工或旧程序改写用文件fingerprint变化检测，暂停冲突更新并重新核验，而不声称能够阻止不合作的同UID writer。允许受信旧embedding执行任务不等于承诺它的旧全局配置setter具备新事务语义。

这需要一个窄的Registry协调接缝，是Host阶段新增设计，不暗示RC3已即时同步所有Engine。无法读取新worker授权状态必须fail closed；原plugins.json读取失败对内置trusted代码“默认enabled+stateError”不能套到不可信worker。

## 7. 权限、存储与故障

插件仅拿到plugin-scoped client/Host broker，按workspace、方法、资源和instance generation授权；凭证通过引用与server端连接使用，不给token值。存储为plugin namespace的受限KV/asset接口，限额与删除语义明确，不能给任意路径或直接数据库连接。Core/Daemon可信实现仍执行全部privacy和reader投影。

进程外MCP现有能力继续复用：按需启动、catalog fingerprint、include、timeout/concurrency/result bounds、session binding cleanup、trust gating、credentials reference。`include=[]`目前代表全部暴露工具，不可在新adapter中误翻成none；nil/empty allowlist也必须保持原义。

外部worker崩溃只能重建服务，不能自动重放unknown mutation。可重试只针对可证明幂等的read/初始化；设有界restart breaker，持续失败禁用实例并报告。非关键plugin telemetry可以best effort；重要任务结果必须由Core现有ledger持久化，不能信任plugin自称成功。

## 8. 上游做法的取舍

Orca的稳定facade、方法schema/scope、能力deny与实例generation重检适用；其Node trusted-worker和部分reserved-empty贡献点不复制。Paseo同一plugin身份两侧entry/shared DTO与resource cleanup适用；无沙箱的服务进程/客户端Function执行不复制。VS Code的contribution registry、activation/disposable/compatibility gate适用；私有extHost RPC与Node同UID权限不当作LC公共稳定协议或沙箱。完整固定revision证据在[Research](ARCHITECTURE_RESEARCH.md)。

