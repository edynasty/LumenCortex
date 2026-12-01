# Core 2.0 统一集成计划

状态：PROPOSED；仅设计授权。实施、生产依赖、提交、推送、发布均未获本轮授权。基线与 Frontier 见 [当前架构](CURRENT_ARCHITECTURE_AND_FRONTIER.md)，批量决策见 [Register](DESIGN_DECISION_REGISTER.md)。

## 1. 与已交付 Core 的关系

**建议把 Host Platform 纳入 Core 2.0 长期架构，作为 RC3 主线之后的独立交付阶段。** Stable Host Contract 是这一新增阶段的正式验收项；Daemon 默认接入是稍后一个可单独验收的里程碑。已完成的 RC3/Core 主线验收不追加追溯性门禁，不把已有 E7/Recovery 重新标成待实施，不阻塞现有基线的 TB2 准备。

这个决定同时避免两个问题：只把 Daemon 当 Desktop 临时适配项目会继续泄漏 Core 内部类型；把全部 Daemon、第三方沙箱和编辑器功能一次塞回当前 Core 验收会扩大关键路径。推荐把公共契约先冻结，让 Desktop 立即针对同一契约继续开发；进程宿主迁移随后发生，UI 不必等到所有后台服务完成。

Core 与 Desktop 的产品 SemVer 继续一致；当前“Core 2.0”架构名不自动产生 v2.0.0 Tag。独立 Host/Wire/Plugin API 版本只管理兼容，不改变 Q19 和已批准发布顺序。

## 2. 职责边界及必要修正

| 责任方 | 权威职责 | 不应转移的边界 |
|---|---|---|
| Core Runtime / Framework | Cognitive、Harness、Session/Run/Job/Task/Subagent、Memory、工具执行、recovery、状态持久化、权限最终检查、workspace/worktree/CAS/lease | 不接受 Desktop 提供的“已经授权”布尔值作为权限事实；不让插件成为第二个状态权威 |
| Core Host / Daemon | 稳定 Facade、DTO、IPC server、Go client、客户端身份、Engine 池、宿主资源清理、跨连接准入、事件恢复交付 | 不重写 Agent loop、Job manager、Task ledger、Recovery 或 Event Store |
| Desktop | Agents/IDE、Application Shell、Tab/layout/editor、展示与交互、UI preference、Contribution Registry、UI 插件呈现、daemon client adapter | Core 配置与权限不是前端本地状态；Secret 不放进 WebView；关闭窗口不等于关闭 Engine |
| 共同维护 | 契约规范、兼容 fixtures、真实旧 Desktop 回归、生命周期与安全 E2E | Core 为公共契约 owner；Desktop 为用户行为验收 owner；双方均不能单方放宽权限语义 |

“Settings”需要拆成 Core 配置权威与 Desktop 展示偏好。“Permissions”由 Core 作最终裁决，Desktop 负责可信的人类交互。“Plugins”继续一个身份和现有 Registry；Core 管后台、Desktop 管贡献呈现。“LSP/DAP/PTy”目标所有权在 Daemon；编辑器缓冲区和终端视图仍在 Desktop。当前 PTY 由 Desktop 实现，迁移属于新增工作，不能视为已经包含在 Core Jobs 中。

## 3. 依赖链与实施 Frontier

```mermaid
flowchart TD
  B[已验收 RC3 底座] --> D[HP-P0 批量决策与契约冻结]
  D --> F[HP-P1 Facade 与 Embedded Adapter]
  F --> S[HP-P2 Daemon 准入与本地认证]
  F --> UI[Desktop 依契约继续开发]
  S --> R[HP-P3 重连与多 Workspace]
  R --> I[HP-P4 资源与插件集成]
  UI --> C[HP-P5 默认切换与旧路径退役]
  I --> C
  B --> T[TB2 独立基线准备]
```

这里的边表示正式集成依赖，不要求所有源码任务串行。设计可以并行；涉及同一权威状态或共享源码的集成应按下面的 ownership 顺序进行。

| 阶段 | 交付物与真实依赖 | 退出条件 | 对当前工作的影响 |
|---|---|---|---|
| HP-P0 | Owner 四项批量裁决；方法目录、schema、错误、事件语义、兼容范围冻结；恢复继承表 | HP-01..04 已裁决；其余推荐纳入批准范围；明确未实施能力 | 本包完成研究；不启动生产修改 |
| HP-P1 | `hostapi` + 单一 Facade；先覆盖现有 Desktop 实际依赖；Embedded Adapter；旧 UI 行为 fixtures | HP-G01..07、HP-G22/23 的契约基线及 Embedded 行为通过；安全字段由可信 principal 派生 | Desktop Adapter 可先迁移；其余 UI/布局不等待 Daemon |
| HP-P2 | Go daemon、单实例、本地认证、workspace 注册、execution receipt 与生命周期 context 接缝 | 接受回执后杀 Desktop 不杀 Agent；断线重试不重复执行；拒绝未注册客户端；HP-G08..12/16/17 | 最小 Runtime 修改仅限准入提交后的所有权交接；不是重写 Supervisor |
| HP-P3 | 多客户端、event replay/resync、resource revision、全局配置 generation、Engine 资源预算 | 并发写入/重连/游标过期/慢客户端可收敛；workspace 互不串数据；HP-G05/08/09/12/18 | 先接已有 Session/Run/Task/Hub 真实路径，不宣称原子全量 snapshot |
| HP-P4 | LSP/DAP 宿主权、PTY 单独迁移、Plugin 数据包/声明贡献、原 Registry reconcile | HP-G13..21/24；关闭视图与显式终止区分；插件 disable 完成或诚实报告仍 draining | 工具 UI 可分别并行；未完成能力保持 disabled/unsupported |
| HP-P5 | Daemon Client 成为 Desktop 默认；升级 drain、冷恢复、真实旧 Desktop 回归；退役产品 Embedded 开关 | 24 项门禁按受支持 profile 有正式回执；现有产品行为回归；一次最终整体验收 | 删除生产双路径，保留 Core 受信 Go embedding 能力及测试入口；不长期维护两套 Runtime |

阶段间允许使用已批准的小范围 experimental capability，但不能用 feature flag 绕过权限、持久准入或数据迁移门禁。标记 `available=false` 的能力，不通过前端直接访问数据库、文件系统或 Core 内部对象临时替代。

## 4. 当前依赖究竟缺什么

不缺：Engine 生命周期、Session Store、Job owner/fence、Task State、原 Event Store、native child recovery、workspace/worktree 管理、MCP 目录和核心权限路径。它们已存在并完成相关 RC3 验收。

需要新的狭窄接缝：

1. **准入与 context 所有权。**普通 `Supervisor.Start` 仍继承 caller；增加可验证的提交点和 daemon-owned lifetime。幂等 receipt 应落在已有执行权威及其事务附近，不能用旁路 daemon DB 假造原子性。
2. **稳定资源 revision 与恢复投影。**当前 `GetRunSnapshot` 非原子；v1 采用通知失效+权威重读，补相应 scope/incarnation/revision，不能把 cursor 直接等同 snapshot revision。
3. **多 Engine 的插件/全局配置更新。**一个 writer 持久化 desired generation，原 Registry 无重复写文件地 reconcile；重用权限和 Start/Stop。
4. **客户端身份及可信宿主字段映射。**grant、lease holder、approval approver 等不再来自不受信 request JSON。
5. **PTY。**当前 Desktop `terminalManager` 不是 Core Job；新宿主资源需明确 generation、writer lease、输出窗口、清理与崩溃终态。

其他 Deferred Transaction、历史格式、可选 E8、OBS-1/N10、无原始定义的 Carbon FI-01..14 仍遵循原台账；本项目不能顺带修复或宣告验证。

## 5. 并行开发与冲突控制

| 工作包 owner | 可先并行的范围 | 串行接缝 |
|---|---|---|
| Contract owner（Core） | DTO/schema/错误与兼容 fixtures、文档、生成流程设计 | 先冻结字段和语义，再允许 Adapter/Server 实现绑定；禁止各自手抄结构 |
| Runtime owner（Core） | 准入/receipt/recovery 接缝、existing Store 迁移设计 | `supervisor.go`、`engine.go`、session migration 单一实施者；与其他 Core 任务按提交串行集成 |
| Transport owner（Core） | 独立 listener/dialer、HTTP 限额、认证、NDJSON codec，使用 fake facade | 不以 fake 测试代替真实 Start/断连/恢复验收；不自行修改 Runtime |
| Desktop Adapter owner | 保持 Wails/frontend 现有 shape，把内部 runtime 依赖集中到 Adapter；UI 独立继续 | 切换真实 Facade/Daemon 时按稳定契约验收；不同时修改 Core 权限策略 |
| Plugin owner（Core + Desktop） | 贡献描述 schema、UI registry、安装校验和状态呈现 | `plugins.json` 只有一个 writer；原 Registry 生命周期修改由 Core owner 集成 |
| Resource owner | PTY、LSP/DAP 的 adapter 和行为 fixtures | 同一资源生命周期只有一个权威；先关闭旧 owner 再转新 owner，禁止双重控制 |

每个包独立 worktree，集成前冻结 SHA/Tree。对 Engine/Store/Registry 等共享文件，以一名 owner 的串行提交为准。并行只读研究和无共享状态测试可以执行；真实进程/SQLite/故障注入测试使用独立目录、数据库和 endpoint，避免相互污染。最终 gate 不因模型数量增加而反复执行。

## 6. ADR、设计树与 Roadmap 更新映射

本轮仅创建 dated PROPOSED 设计包并挂到现有报告目录；不修改已接受 ADR 的历史文本。Owner 裁决后再执行文档晋升：

| 现有权威 | 保持的语义 | 后续需登记的新增内容 |
|---|---|---|
| ADR-0012 Core Plugin Platform | 原 Plugin ID/API1、hook/subscription 生命周期、unknown capability 拒绝 | 可选 contribution schema、多宿主 desired/observed generation、安装包与信任 profile |
| ADR-0021 Capability Registry | builtin/optional/MCP/local-adapter 目录；权限/期限执行路径 | Host discovery 的 supported/available/permitted；不合并成一个权限布尔值 |
| ADR-0025 Subagent Recovery Contract | immutable launch contract、RunID/epoch、Inspector barrier、显式恢复、unknown 不重放 | 连接断开不改变恢复授权；daemon 启动仍走原 barrier；批准者身份映射 |
| ADR-0019 / runtime event contract | bounded metadata、游标与gap、原 Job 寿命/准入语义 | 独立 Host delivery envelope、incarnation、客户端 resync；不扩大旧持久化保证 |
| ADR-0023/0024 | Framework authority、隐私、Context projection/compaction | 仅稳定 Cognitive 投影，内部算法和私有推理不成为 UI 合同 |
| LC-D12/13/15/16 与 Desktop Roadmap | 双模式、条件组件复用、只读 Host API、LC拥有编辑器组/Tab | Embedded→Daemon Adapter、UI贡献注册和实际行为 gate |
| 旧 Core decision tree/master plan/TODO | CLOSED 节点、原 scope/延期和发布策略 | 新 HP 分支及 P0–P5 依赖；由 `DESIGN_FRONTIER.json` 提供待批准增量，不改写历史结论 |

新增 ADR 建议主题为“Stable Host Boundary and Local Runtime Hosting”，编号在落 ADR 时分配，避免并发设计抢编号。IPC、安全、插件演进若篇幅独立，引用本包相应设计作为 supporting docs。接受后由 Roadmap 指向该 ADR 和 gate 清单，保留本研究 revision 快照。

## 7. 验收、回滚和发布

每阶段需要对精确 SHA 的工程验收；不能使用旧 RC3 L4 证明新增 IPC 已通过。最终按项目 lc-testing 的实际受影响范围和发布门禁运行，不自创一个“少跑测试也叫 L4”的流程。旧 Desktop 的 build 只是必要条件，还需实际连接/重连、审批、工作区切换、订阅与清理行为。

在共享存储发生不可逆 migration 前，升级检查、备份/恢复边界、旧 binary 拒绝新 schema 必须验证。默认 drain 先进入可逆 Quiescing：停止新的顶层准入，已运行 Agent/Job 及其授权内的必要工具/child继续至终态或 Owner 显式取消；等待不允许重置其原 deadline。随后进入不可逆 Stopping 才调用 Engine.Shutdown；超时不得把正在 teardown 的 Engine 宣告恢复 Ready。旧版本回退仅在 schema/契约兼容且没有新所有权冲突时进行，不能将 old Embedded 与 daemon 同时接管同一 live Run。UI回退与Runtime接管是两个不同操作。

首个正式 Daemon 发行只有在 Owner 批准范围和安全模型、全部该 profile gate 有证据、Desktop 绑定同一产品版本后才安排。Core 先发、Desktop 验证锁定后再发；本轮不创建任何 Tag/Release，不宣布 `DAEMON_READY` 或新的 `CORE_PASS`。

