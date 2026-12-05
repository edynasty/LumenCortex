# Design Decision Register — Host Platform

状态：**PROPOSED_OWNER_DECISION_PENDING**。本表是一次完整批量裁决包；所有推荐选 A，不代表 Owner 已批准。HP 编号是本轮新分支，不替换已有 E/Q/SR/R/FI 编号。批准架构方案也不自动构成生产实施、依赖、push 或发布授权。

## 一次性需要 Owner 裁决的四项

| 编号 | 唯一推荐 | 主要代价/影响 |
|---|---|---|
| HP-01 Host Platform 的范围与验收归属 | 采用 A；Host Contract 是新增阶段正式验收项，Daemon 属于 Core 仓库。 | 新增阶段需要独立验收预算；不重开七项Finding；TB2沿RC3基线继续；新阶段不自动获得实施/发布授权。 |
| HP-02 资源所有权与 Desktop 退出语义 | 采用 A；等待式退出用Quiescing，实际Shutdown用不可逆Stopping。 | 后台资源与费用须持续可见，需显式stop入口；新增准入交接、receipt及资源库存；不重写Run/Job/Recovery。 |
| HP-03 首版插件执行信任范围 | 采用 A；每条既有可信可执行路径保持显式信任，首版不新增任意执行loader。 | 复杂自定义UI和不可信worker推迟；插件贡献与生命周期纳入后续阶段；sandbox不是当前隐含交付项。 |
| HP-04 稳定契约的维护窗口 | 采用 A；首版最多维护当前和上一major，安全紧急拒绝有明确稳定错误。 | 需保留旧binary fixtures与有限adapter维护；新增兼容CI门禁；不改变Core先发布/统一产品版本。 |

其余20项为在既有冻结原则下的专业推荐，随整个方案确认；如Owner只对某项持不同意见，可按编号修改，不需要逐项重新调查。机器版见 [JSON](DESIGN_DECISION_REGISTER.json)，依赖/可执行frontier见 [Frontier](DESIGN_FRONTIER.json)。

## HP-01 Host Platform 的范围与验收归属

**裁决方式：** Owner 批量重大决策；状态 PROPOSED。

**当前设计：** RC3 已主线交割；Desktop 2.0 仍直接依赖 runtime；现有验收不包含完整独立 Daemon。

**可选方案：**

- **A**：作为 Core 2.0 后续 Host Platform 阶段，Host 合同先验收、Daemon 渐进交付，保留 RC3 结论
- **B**：把全部新能力追加入 RC3 收尾门禁
- **C**：仅作为 Desktop 私有适配项目

**成熟 ADE 实际做法：** Codex public app-server protocol 与宿主分开；Orca stable Host facade 独立于 runtime RPC。

**LC 适用性：** 公共契约属于 Core 平台责任，Cognitive 与既有 Runtime 继续为唯一权威。

**收益：** Desktop可先依契约开发；不重做已验收底座。

**代价：** 新增阶段需要独立验收预算。

**风险：** 若只建transport仍会泄漏内部类型；一次扩满则拖长关键路径。

**依赖：** Owner 本轮目标与已冻结 RC3 原则；无其他新决策前置。

**唯一推荐：A。** 采用 A；Host Contract 是新增阶段正式验收项，Daemon 属于 Core 仓库。

**理由：** 同时满足长期稳定与当前可交付性。

**对 Core 2.0 的影响：** 不重开七项Finding；TB2沿RC3基线继续；新阶段不自动获得实施/发布授权。

**证据与详细设计：** [CURRENT_ARCHITECTURE_AND_FRONTIER.md](CURRENT_ARCHITECTURE_AND_FRONTIER.md) · [CORE_2_0_INTEGRATION_PLAN.md](CORE_2_0_INTEGRATION_PLAN.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-02 资源所有权与 Desktop 退出语义

**裁决方式：** Owner 批量重大决策；状态 PROPOSED。

**当前设计：** Desktop 持有 Engine/Supervisor，退出会关闭；普通 Start 继承调用 context。

**可选方案：**

- **A**：Daemon拥有已准入Run，连接只拥有attachment；Daemon crash后仅对账和显式恢复
- **B**：Daemon仍随Desktop退出
- **C**：自动在Daemon重启后重放所有未完成执行

**成熟 ADE 实际做法：** Codex thread连接与client-owned command行为不同；OMP unit hold/survive分开；Claude SDK默认close终止CLI。

**LC 适用性：** 符合后台Agent目标，保留ADR-0025未知效果和明确恢复授权。

**收益：** 窗口崩溃不打断已授权执行；停止/断开语义可预测。

**代价：** 后台资源与费用须持续可见，需显式stop入口。

**风险：** 请求ctx误用会取消Run；自动恢复会重复外部副作用。

**依赖：** Owner 本轮目标与已冻结 RC3 原则；无其他新决策前置。

**唯一推荐：A。** 采用 A；等待式退出用Quiescing，实际Shutdown用不可逆Stopping。

**理由：** 执行所有权必须与网络连接分离，而恢复不能假定进程可重建。

**对 Core 2.0 的影响：** 新增准入交接、receipt及资源库存；不重写Run/Job/Recovery。

**证据与详细设计：** [DAEMON_LIFECYCLE_AND_RECOVERY.md](DAEMON_LIFECYCLE_AND_RECOVERY.md) · [DAEMON_ARCHITECTURE.md](DAEMON_ARCHITECTURE.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-03 首版插件执行信任范围

**裁决方式：** Owner 批量重大决策；状态 PROPOSED。

**当前设计：** 原API1与MCP/local-adapter为明示可信路径；没有可验证的通用不可信代码沙箱。

**可选方案：**

- **A**：先支持Data/Declarative和现有可信路径；新增不可信UI/worker待真实隔离验收
- **B**：第一版同时开放任意第三方可执行插件
- **C**：仅保留内置插件，拒绝所有本地扩展

**成熟 ADE 实际做法：** Orca区分执行profile；Paseo Function/child和VS Code Node extension均不能当任意代码沙箱。

**LC 适用性：** 保留ADR-0012/0021并扩展贡献描述；不会以隔离进程冒充权限限制。

**收益：** 可以实现后台能力与UI合作；不引入未经证明的强隔离承诺。

**代价：** 复杂自定义UI和不可信worker推迟。

**风险：** 同UID可执行代码可直接读用户文件；manifest声明并不执行权限。

**依赖：** Owner 本轮目标与已冻结 RC3 原则；无其他新决策前置。

**唯一推荐：A。** 采用 A；每条既有可信可执行路径保持显式信任，首版不新增任意执行loader。

**理由：** 声明式功能有产品价值且安全边界可落地。

**对 Core 2.0 的影响：** 插件贡献与生命周期纳入后续阶段；sandbox不是当前隐含交付项。

**证据与详细设计：** [PLUGIN_PLATFORM_EVOLUTION.md](PLUGIN_PLATFORM_EVOLUTION.md) · [DAEMON_SECURITY_MODEL.md](DAEMON_SECURITY_MODEL.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-04 稳定契约的维护窗口

**裁决方式：** Owner 批量重大决策；状态 PROPOSED。

**当前设计：** 产品统一版本已冻结；runtime目前无独立Host兼容窗口。

**可选方案：**

- **A**：Host/Wire同major保持兼容；破坏式major保留上一major至少一个产品minor且不少于90天
- **B**：严格同一产品build才能通信
- **C**：无明确窗口，仅尽力兼容

**成熟 ADE 实际做法：** T3有protocol refusal/旧客户端兼容路径；Codex有experimental opt-in；Orca维护since/deprecated/proposed。

**LC 适用性：** 产品SemVer仍一致；协议窗口服务升级与旧客户端而不制造独立产品版本。

**收益：** Core内部重构不迫使Desktop同步重写；有可测弃用路径。

**代价：** 需保留旧binary fixtures与有限adapter维护。

**风险：** 安全修复不能因窗口而延续漏洞；major过多会积累负担。

**依赖：** Owner 本轮目标与已冻结 RC3 原则；无其他新决策前置。

**唯一推荐：A。** 采用 A；首版最多维护当前和上一major，安全紧急拒绝有明确稳定错误。

**理由：** 把“稳定”变成可执行承诺与可计算成本。

**对 Core 2.0 的影响：** 新增兼容CI门禁；不改变Core先发布/统一产品版本。

**证据与详细设计：** [HOST_CONTRACT_DESIGN.md](HOST_CONTRACT_DESIGN.md) · [CORE_DESKTOP_COMPATIBILITY.md](CORE_DESKTOP_COMPATIBILITY.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-05 公共 API Facade 与 DTO

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** runtime有internal aliases、Engine指针、provider/hooks回调，不能原样成为wire。

**可选方案：**

- **A**：hostapi独立DTO+host单一用例层+hostclient；保留受信runtime embedding
- **B**：反射导出Engine所有方法
- **C**：另建独立业务Runtime

**成熟 ADE 实际做法：** Orca stable facade和internalRPC分开；Codex protocol生成schema；OpenCode graph与listener分开。

**LC 适用性：** 复用现有值语义、IDs和核心入口，隔离实现依赖。

**收益：** 内部重构只改映射；共享embedded与server权限行为。

**代价：** 需要维护显式映射及schema单一来源。

**风险：** 映射漏掉安全precondition；手抄DTO漂移。

**依赖：** HP-01, HP-04。

**唯一推荐：A。** 采用 A；Desktop通过一个Adapter迁移，不逐Panel引用runtime。

**理由：** 契约隔离是降低修改频率的核心。

**对 Core 2.0 的影响：** 新增包和类型映射，现有Runtime不复制。

**证据与详细设计：** [HOST_CONTRACT_DESIGN.md](HOST_CONTRACT_DESIGN.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-06 产品、Host、Wire、Plugin版本关系

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** Core/Desktop产品同版本；Plugin APIVersion=1 exact。

**可选方案：**

- **A**：产品统一，三种协议版本分别管理；同major附加能力协商
- **B**：把产品版本直接当所有协议版本
- **C**：允许Core/Desktop产品版本独立发散

**成熟 ADE 实际做法：** VS Code engines与API贡献、Codex初始化能力、Orca descriptor版本各有职责。

**LC 适用性：** 保留原产品决策，兼容性不依赖每次binary版本相等。

**收益：** 升级窗口可解释；不为内部变化升wire major。

**代价：** 版本表与兼容fixture需要维护。

**风险：** 把可用性误当版本许可。

**依赖：** HP-04。

**唯一推荐：A。** 采用 A。

**理由：** 产品交付与协议破坏性变化是不同维度。

**对 Core 2.0 的影响：** 只新增合同版本治理，无产品版本重定。

**证据与详细设计：** [HOST_CONTRACT_DESIGN.md](HOST_CONTRACT_DESIGN.md) · [PLUGIN_PLATFORM_EVOLUTION.md](PLUGIN_PLATFORM_EVOLUTION.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-07 本地 IPC 唯一方案

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** Go/Wails与JSON类型为主，未发现必须引入protobuf的现有要求。

**可选方案：**

- **A**：HTTP1.1 over UDS/npipe，typed JSON unary+NDJSON；同一Go Client
- **B**：gRPC或Connect/protobuf作为主协议
- **C**：裸JSON-RPC/自定义framing或多套并行协议

**成熟 ADE 实际做法：** Docker使用http.Transport Unix/npipe；go-winio提供ACL listener；Connect bidi需要HTTP2。

**LC 适用性：** Go优先、本地多客户端、UI bridge不直接碰socket，避免额外IDL迁移。

**收益：** stdlib为主，诊断清楚；跨平台只替换listener/dialer。

**代价：** 高频PTY输入需要有界批次；Windows需小平台适配包。

**风险：** HTTP不自带业务幂等/replay；不能用它掩盖权限缺口。

**依赖：** HP-02, HP-05。

**唯一推荐：A。** 采用 A；无公网/TCP fallback，不再维护第二通用RPC栈。

**理由：** 当前场景不要求框架级bidi；真正复杂度在生命周期与授权。

**对 Core 2.0 的影响：** macOS7项合成smoke已通过；正式实现/Windows依赖与验收尚未授权。

**证据与详细设计：** [IPC_PROTOCOL_DESIGN.md](IPC_PROTOCOL_DESIGN.md) · [research_omp_claude_ipc.md](research/research_omp_claude_ipc.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-08 未知字段、枚举与事件

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** 内部Go类型无面向独立旧客户端的统一未知项政策。

**可选方案：**

- **A**：显示数据宽容，安全必需约束失败关闭；received/applied分开
- **B**：所有未知字段都忽略
- **C**：所有新增信息均强制升级客户端

**成熟 ADE 实际做法：** Claude SDK对未知消息宽容而对不支持fail-closed hook拒绝；T3有事件opt-in。

**LC 适用性：** 维护安全边界同时容纳非关键扩展。

**收益：** 旧UI不因新可选字段失效；未知状态不被当成功。

**代价：** 需给事件criticality与能力语义。

**风险：** optional标签误用于安全事件。

**依赖：** HP-04, HP-05。

**唯一推荐：A。** 采用 A；mutation未知约束拒绝，response可选字段可忽略。

**理由：** 兼容不能弱化权限。

**对 Core 2.0 的影响：** 新增schema与跨版本fixture，不改现有工具默认权限。

**证据与详细设计：** [HOST_CONTRACT_DESIGN.md](HOST_CONTRACT_DESIGN.md) · [IPC_PROTOCOL_DESIGN.md](IPC_PROTOCOL_DESIGN.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-09 稳定错误语义

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** Desktop DAP有错误字符串匹配，runtime返回多层sentinel/依赖错误。

**可选方案：**

- **A**：稳定code+safe message+receipt phase/retry分类
- **B**：原err.Error直接过wire
- **C**：只依HTTP status表达所有业务状态

**成熟 ADE 实际做法：** OpenCode typed error vocabulary；Codex machine-readable drain原因。

**LC 适用性：** Core sentinel显式映射；不输出Provider body/DSN。

**收益：** UI行为不随文案变动；可准确处理unknown与reconcile。

**代价：** 需维护映射覆盖。

**风险：** 把deadline网络错误当未准入从而重试。

**依赖：** HP-05, HP-08。

**唯一推荐：A。** 采用 A。

**理由：** 重试策略需要稳定副作用语义。

**对 Core 2.0 的影响：** 映射局限Facade；旧错误字符串逻辑在Adapter迁移中消除。

**证据与详细设计：** [HOST_CONTRACT_DESIGN.md](HOST_CONTRACT_DESIGN.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-10 事件可靠性分类

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** RC3仅部分Session metadata持久；LLM/tool/PTY等不都进入EventStore。

**可选方案：**

- **A**：durable metadata、live progress、resource bytes分别声明保证
- **B**：把所有流宣传为持久且可恢复
- **C**：只做volatile live stream

**成熟 ADE 实际做法：** OMP completion/notify分开；OpenCode SSE明确volatile；T3持久orchestration独立。

**LC 适用性：** 继续使用EventStore，不另建事实源或扩大原保证。

**收益：** 重连行为真实；限制内存与磁盘增长。

**代价：** UI必须能展示gap和恢复中。

**风险：** 把progress收到当Task ACK。

**依赖：** HP-05。

**唯一推荐：A。** 采用 A。

**理由：** 事实恢复和逐字输出是不同需求。

**对 Core 2.0 的影响：** 新增Host envelope与cursor绑定，不复制存储。

**证据与详细设计：** [IPC_PROTOCOL_DESIGN.md](IPC_PROTOCOL_DESIGN.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-11 快照、replay与跨Engine收敛

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** GetRunSnapshot多次读取非原子；eventBus为Engine内；领域写入不全与event同事务。

**可选方案：**

- **A**：v1失效通知+权威重读、单flight dirty刷新、周期跨Engine再核验
- **B**：立刻改造全领域event sourcing与原子snapshot
- **C**：只靠本Engine live event且声称完整一致

**成熟 ADE 实际做法：** T3有真实投影/高水位机制；Paseo订阅缓冲不提供durable；不能直接套用。

**LC 适用性：** 保留已有Store与多进程锁，明确最终收敛及foreign-owner状态。

**收益：** 最少领域改造；可覆盖漏通知与外部writer。

**代价：** 需预算化周期重读；不是线性一致UI。

**风险：** opaque revision无法排序；跨进程无bus时静默旧态。

**依赖：** HP-10。

**唯一推荐：A。** 采用 A；revision只作相等性/CAS，未来单调projection另立契约。

**理由：** 当前代码不支持承诺原子snapshot+delta。

**对 Core 2.0 的影响：** 新增轻量再核验与cursor incarnation；不重写所有业务事务。

**证据与详细设计：** [IPC_PROTOCOL_DESIGN.md](IPC_PROTOCOL_DESIGN.md) · [CORE_DESKTOP_COMPATIBILITY.md](CORE_DESKTOP_COMPATIBILITY.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-12 请求幂等与未知结果

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** 已有特定Hub命令幂等，尚非统一Host start receipt；外部效果不能全局exactly-once。

**可选方案：**

- **A**：原Core准入事务关联receipt；server namespace+ID/digest/tombstone，结果与处置分开
- **B**：只用内存request去重
- **C**：网络失败自动新ID重试

**成熟 ADE 实际做法：** T3 command receipt独立于event replay；Codex区分drain拒绝与已接受请求。

**LC 适用性：** ADR-0025 unknown保持；不增加第二Run权威。

**收益：** 响应丢失不重复执行；GC后旧意图不能重新准入。

**代价：** 需狭窄schema/事务接缝与生命周期管理。

**风险：** receipt与准入分开提交会留下重复窗口。

**依赖：** HP-02, HP-05。

**唯一推荐：A。** 采用 A；phase/outcome/dispositionRef分开，原unknown不可改写成成功。

**理由：** 重连正确性依赖持久准入证据，不依赖输送成功。

**对 Core 2.0 的影响：** 新实现需独立测试，不称当前已具备通用幂等。

**证据与详细设计：** [DAEMON_LIFECYCLE_AND_RECOVERY.md](DAEMON_LIFECYCLE_AND_RECOVERY.md) · [HOST_CONTRACT_DESIGN.md](HOST_CONTRACT_DESIGN.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-13 本地客户端身份和权限入口

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** 可信Go宿主目前可构造Actor/Holder/Root/grant；IPC客户端不可继承该信任。

**可选方案：**

- **A**：OS用户边界+显式client登记凭据+每次scope授权；server派生authority字段
- **B**：只凭UID或可读token自动全权
- **C**：把客户端声明的Actor和approved直接传Core

**成熟 ADE 实际做法：** T3 RPC scope强制执行；OMP自报PID不能作身份；OpenCode保护socket但同UID仍有边界。

**LC 适用性：** 保留Core权限裁决并明确同UID恶意程序的OS局限。

**收益：** 阻止未登记调用和跨scope伪造；最小client/plugin grant。

**代价：** 登记/撤销与平台安全存储需要实现。

**风险：** 同UID已攻陷不能用0600或进程隔离防住；不作虚假承诺。

**依赖：** HP-02, HP-03。

**唯一推荐：A。** 采用 A；无基于自报client.id、PID或安装路径的信任。

**理由：** IPC扩大输入边界，必须重新派生可信身份。

**对 Core 2.0 的影响：** 新增Host认证层，不减弱Core既有fence/trust。

**证据与详细设计：** [DAEMON_SECURITY_MODEL.md](DAEMON_SECURITY_MODEL.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-14 多 Workspace 和 SQLite 所有权

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** Engine绑定workspace/state；run/schema锁已支持进程安全；WriteLease部分为内存。

**可选方案：**

- **A**：每用户/profile一个Daemon，每canonical workspace一个Engine，复用原锁并观察外部owner
- **B**：每workspace新建独立Runtime+重复数据库
- **C**：无锁共享一个Engine给不同根目录

**成熟 ADE 实际做法：** Codex/OMP有service lock与generation；OpenCode清理验证endpoint身份。

**LC 适用性：** 避免多进程状态误归属；兼容旧受信embedding但不绕过锁/迁移。

**收益：** 资源复用；数据与权限有清晰scope。

**代价：** 单Daemon故障可能影响多workspace。

**风险：** 内存lease不能被当跨进程锁；迁移须等所有schema持有者。

**依赖：** HP-02, HP-13。

**唯一推荐：A。** 采用 A。

**理由：** 当前Core已有workspace引擎边界，扩宿主而不拆业务。

**对 Core 2.0 的影响：** 新增Engine池/总预算与host lease映射；当前锁保持。

**证据与详细设计：** [DAEMON_ARCHITECTURE.md](DAEMON_ARCHITECTURE.md) · [DAEMON_SECURITY_MODEL.md](DAEMON_SECURITY_MODEL.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-15 插件全局配置写入与多 Engine 应用

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** plugins.json全局，每Engine Registry持有独立disabled集合；循环SetEnabled会覆盖状态。

**可选方案：**

- **A**：单writer写desired generation，各Registry无二次落盘reconcile并报告observed
- **B**：对每Engine循环SetEnabled作为广播
- **C**：新增Daemon独立enablement数据库

**成熟 ADE 实际做法：** Orca supervisor/generation与Paseo生命周期可参考，但LC原存储继续为权威。

**LC 适用性：** 补多workspace同步，不废弃ADR-0012 Registry。

**收益：** 防lost update；区分期望与实际激活状态。

**代价：** 需要拆分配置写入与本地应用入口。

**风险：** 某Engine无法stop时不能宣传全局已禁用。

**依赖：** HP-03, HP-14。

**唯一推荐：A。** 采用 A。

**理由：** 这是现有实现可见的真实多宿主接缝。

**对 Core 2.0 的影响：** 窄改plugins协调；install描述不复制enabled/include/grant。

**证据与详细设计：** [PLUGIN_PLATFORM_EVOLUTION.md](PLUGIN_PLATFORM_EVOLUTION.md) · [lc_plugin_evolution_audit.md](research/lc_plugin_evolution_audit.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-16 PTY 迁移范围

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** Desktop terminalManager持有PTY，退出CloseAll；并非Core Job。

**可选方案：**

- **A**：独立Core宿主terminal服务迁移现有操作，generation/控制租约/有界ring；分阶段交付
- **B**：直接宣称现有Core Jobs已覆盖PTY
- **C**：永远保留Desktop终端且声称全部资源可后台运行

**成熟 ADE 实际做法：** OMP FD继承仅计划exec；OpenCode有controller/observer和handoff边界。

**LC 适用性：** Agent宿主先交付，终端保活另一个明确工作包。

**收益：** 保留现有用户体验；真实区分视图与shell寿命。

**代价：** 需要新增资源API和平台测试。

**风险：** 输入未知不可自动重放；Daemon crash不恢复PTY堆。

**依赖：** HP-02, HP-07, HP-13。

**唯一推荐：A。** 采用 A；迁移前本地PTY明确显示临时所有权。

**理由：** 降低错误承诺与一次性切换范围。

**对 Core 2.0 的影响：** 增加HP-P4工作包，不能漏出最终声明的Daemon目标。

**证据与详细设计：** [DAEMON_ARCHITECTURE.md](DAEMON_ARCHITECTURE.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-17 LSP/DAP 生命周期与 buffer 边界

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** Core已有workspace LSP manager与DAP grant/context；Desktop视图目前直接桥接。

**可选方案：**

- **A**：Daemon管理服务，view只attach；DAP控制lease；未保存buffer另立版本化契约
- **B**：每关闭Tab就StopAll
- **C**：把任意editor扩展当文件与调试授权者

**成熟 ADE 实际做法：** VS Code有resource disposal但不能替LC权限；Codex资源按owner不同断连行为。

**LC 适用性：** 继承LC-D13/15/16，文件只读API先行，overlay不假称现有。

**收益：** 多个窗口共享服务；失联不误恢复paused target。

**代价：** 需inventory及idle策略。

**风险：** 旧stack reference和多个client未保存buffer混用。

**依赖：** HP-13, HP-14。

**唯一推荐：A。** 采用 A。

**理由：** UI局部生命周期不能成为全局runtime开关。

**对 Core 2.0 的影响：** 复用LSP/DAP；CORE-REQ-06仍需独立scope实施。

**证据与详细设计：** [DAEMON_ARCHITECTURE.md](DAEMON_ARCHITECTURE.md) · [CORE_2_0_INTEGRATION_PLAN.md](CORE_2_0_INTEGRATION_PLAN.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-18 恢复与 Cognitive 权威

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** RC3有ADR-0025/Inspector/launch contract；Cognitive框架掌握准入与隐私。

**可选方案：**

- **A**：Daemon仅宿主原恢复链和有限Cognitive投影，明确用户恢复
- **B**：新建Daemon恢复扫描器与自动Agent续跑
- **C**：把外部Agent SDK session当LC权威

**成熟 ADE 实际做法：** OMP restore与Claude resume只是各自数据/策略；不能导出LC安全保证。

**LC 适用性：** 不改变Cognitive目标、无idle parent自动调用、不持久hidden reasoning。

**收益：** 重用已验收安全契约；恢复语义一致。

**代价：** Daemon无法承诺所有子进程连续。

**风险：** UI把历史running当可直接resume。

**依赖：** HP-02, HP-12。

**唯一推荐：A。** 采用 A。

**理由：** 进程宿主变化不能推翻冻结认知和恢复决策。

**对 Core 2.0 的影响：** 仅Host入口、权限身份和状态展示新增。

**证据与详细设计：** [DAEMON_LIFECYCLE_AND_RECOVERY.md](DAEMON_LIFECYCLE_AND_RECOVERY.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-19 升级与优雅退出

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** 原Engine Shutdown确认后不可撤销并终止拥有资源；不等于等待式升级。

**可选方案：**

- **A**：Quiescing等自然完成，再Stopping调用原Shutdown；有界等待但不自动强杀
- **B**：复用Shutdown作为可取消drain
- **C**：v1实现跨版本FD/heap热迁移

**成熟 ADE 实际做法：** OMP Unix exec handoff不等于crash恢复；Codex区分draining请求。

**LC 适用性：** 保留原Shutdown语义与schema锁，不杀后台任务来完成自动升级。

**收益：** 已授权任务受保护；失败状态清楚。

**代价：** 长任务可能推迟升级，需显式Owner处置。

**风险：** 跨Engine停了一半不能宣称恢复Ready；旧binary不能降新schema。

**依赖：** HP-02, HP-12, HP-18。

**唯一推荐：A。** 采用 A；库存含PTY/DAP/LSP/MCP/plugin，不仅Run/Job。

**理由：** 最小可靠升级策略优于未验证热迁移。

**对 Core 2.0 的影响：** 新增宿主Quiescing层，原teardown保持。

**证据与详细设计：** [DAEMON_LIFECYCLE_AND_RECOVERY.md](DAEMON_LIFECYCLE_AND_RECOVERY.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-20 凭证权威与客户端隔离

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** Desktop使用Core FileCredentialStore/resolver注入ProviderFactory；不是现成Keychain体系。

**可选方案：**

- **A**：Daemon持有provider resolver，UI仅状态/写入删除；client-auth独立管理
- **B**：把provider key传WebView/插件
- **C**：另建重复Provider credential库

**成熟 ADE 实际做法：** Paseo local credential与endpoint绑定，但0600本身不证明application identity。

**LC 适用性：** 复用当前credential refs/store，区分新IPC认证与模型secret。

**收益：** 客户端最少secret暴露；配置权威单一。

**代价：** 受保护client登记和平台存储需实施。

**风险：** 同UID任意可信worker仍可绕过逻辑API；不虚称完全秘密隔离。

**依赖：** HP-13。

**唯一推荐：A。** 采用 A。

**理由：** 新连接认证不能引发旧Provider凭证双写。

**对 Core 2.0 的影响：** 移宿主resolver，不改变provider routing语义。

**证据与详细设计：** [DAEMON_SECURITY_MODEL.md](DAEMON_SECURITY_MODEL.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-21 Plugin manifest 与 Desktop contributions

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** API1仅三个已知capability；给旧manifest加ui.contributions会被拒绝。

**可选方案：**

- **A**：保留旧接口，外层版本化包描述关联同pluginId，optional contribution interface+schema
- **B**：改所有旧Plugin/Host必需方法
- **C**：另建独立Desktop插件平台与启用状态

**成熟 ADE 实际做法：** Orca manifest/contribution facade；Paseo同id backend/client split；VS Code declarative contributions。

**LC 适用性：** 复用原MCP/local adapter/Registry，UI配置不是后台权限。

**收益：** 旧插件新Host兼容；Integration一次安装关联双方能力。

**代价：** 需方向明确的版本预检与生命周期对齐。

**风险：** 新插件不能自动在旧Host运行；跨配置文件更新非原子。

**依赖：** HP-03, HP-05, HP-15。

**唯一推荐：A。** 采用 A；commands/views/sidebar/panels/settings/status/themes/keybindings/composer/timeline声明受支持子集。

**理由：** 同时扩展两宿主而不建第二平台。

**对 Core 2.0 的影响：** API1不破坏；新贡献逐能力验收、无marketplace。

**证据与详细设计：** [PLUGIN_PLATFORM_EVOLUTION.md](PLUGIN_PLATFORM_EVOLUTION.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-22 正式兼容门禁

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** 现有Core测试和RC3验收不等于新Host/Daemon兼容验收。

**可选方案：**

- **A**：冻结旧binary+schema+真实Desktop行为，24项生命周期/权限/恢复门禁
- **B**：只跑Go build和schema diff
- **C**：重复全量多模型审核直到没有观察项

**成熟 ADE 实际做法：** T3/Codex有显式协商与真实服务路径；公开SDK类型不是全部行为证明。

**LC 适用性：** 继承lc-testing，真实Engine/Store+确定性Provider，避免真实账单。

**收益：** 直接验证Owner要的旧Desktop可继续用；失败可定位与复现。

**代价：** 跨平台native与真实Wails行为成本必须计划。

**风险：** mock通过掩盖真实ctx/SQLite/进程问题。

**依赖：** HP-04, HP-05, HP-07, HP-11, HP-12, HP-13, HP-18, HP-19, HP-21。

**唯一推荐：A。** 采用 A；一次冻结最终候选完整验收，范围内充分验证后停止。

**理由：** 行为/生命周期/安全兼容无法用编译代替。

**对 Core 2.0 的影响：** 新增HP-G01..24，不冒用原SR/FI编号或修饰NOT_RUN。

**证据与详细设计：** [CORE_DESKTOP_COMPATIBILITY.md](CORE_DESKTOP_COMPATIBILITY.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-23 Core 与 Desktop 责任落位

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** 两者接口与生命周期耦合，Settings/权限/插件等名称跨层。

**可选方案：**

- **A**：Core拥有合同与权威服务，Desktop拥有产品UI和展示偏好，共同维护fixture
- **B**：Desktop自建运行状态与权限缓存为权威
- **C**：Core接管工作台布局与前端业务

**成熟 ADE 实际做法：** VS Code publicAPI/internalhost分离；Orca facade+贡献registry；Paseo分宿主部分。

**LC 适用性：** 符合用户既定职责表，纠正Settings、PTY、文件overlay等具体边界。

**收益：** 开发任务可按契约并行；减少跨repo反复返工。

**代价：** 双方需维护版本cohort与行为验收。

**风险：** 共管被误读成无owner。

**依赖：** HP-01。

**唯一推荐：A。** 采用 A；Core是contract owner，Desktop是UI行为验收owner。

**理由：** 共享规范不代表共享业务状态权威。

**对 Core 2.0 的影响：** 更新Roadmap映射而不改冻结ADR语义。

**证据与详细设计：** [CORE_2_0_INTEGRATION_PLAN.md](CORE_2_0_INTEGRATION_PLAN.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

## HP-24 渐进切换与 Embedded 退役

**裁决方式：** 专业推荐，依冻结原则；状态 PROPOSED。

**当前设计：** Desktop已进行2.0产品重构；现有UI和Core pin尚未统一到新Host。

**可选方案：**

- **A**：先Facade/Embedded稳定UI，再开发Daemon，同契约切换，门禁后退役产品Embedded路径
- **B**：Daemon全部完成后Desktop才继续
- **C**：长期同时维护两套业务Runtime与适配

**成熟 ADE 实际做法：** OpenCode application graph与listener分离、Codex in-process/public protocol模式证明可分宿主。

**LC 适用性：** 不让Desktop等待，也不因UI需求提前发布Core。

**收益：** 先切依赖边界再切进程；可分阶段验证与受控回退。

**代价：** 过渡期需双adapter fixture。

**风险：** 双owner同时开同workspace；把回退当任意旧schema恢复。

**依赖：** HP-05, HP-07, HP-22, HP-23。

**唯一推荐：A。** 采用 A；共享同一Facade，最终保留受信Go embedding能力而移除产品双路径。

**理由：** 一次性UI重构风险集中可测，后续内部变化不外溢。

**对 Core 2.0 的影响：** P0–P5推进；共享Engine/Store文件owner串行集成，独立UI/transport工作可并行。

**证据与详细设计：** [CORE_2_0_INTEGRATION_PLAN.md](CORE_2_0_INTEGRATION_PLAN.md)；上游逐文件证据统一见 [源码研究](ARCHITECTURE_RESEARCH.md)。

