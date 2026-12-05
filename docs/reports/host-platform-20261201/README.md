# LumenCortex Host Platform — 统一架构与批量决策包

日期：2026-12-01（Asia/Shanghai）。状态：**DESIGN_COMPLETE / OWNER_DECISION_PENDING / NOT_IMPLEMENTED**。

本包是 Owner 新增 Stable Host Contract、Local Daemon、Plugin Platform 演进需求的完整设计提案。它以已主线交割的 Core RC3 为基础，不重签或撤销原验收；也不是已实现 Daemon 的发布声明。研究与设计以中文为主，附固定 revision 的原始英文/中文源码研究；已接受 ADR 仍为现有权威。

## 1. 主要结论

**先固定公共 Host 契约，再改变进程宿主；由同一 Core Facade 承接两步。** Daemon 归 Core 仓库，以 Go 实现，复用 Engine、Store、Recovery、Task、Registry 和权限。Desktop 负责可扩展工作台与交互，经 Go Client/Adapter 使用公开 DTO，不再把 Core 内部 alias 和对象带进 UI。

唯一 IPC 推荐：HTTP/1.1 over UDS（macOS/Linux）或受保护 Named Pipe（Windows），typed JSON unary + 有界 NDJSON；无 TCP 监听、无第二套通用 RPC 实现、无 Node 业务后端。进程分离只解决宿主寿命，稳定性还必须覆盖 DTO、错误、事件、权限和版本承诺。

Core 内部 Loop/Compaction/Cognitive/Provider/Tool Scheduler/Memory/数据库重构在合同不变时不要求 Desktop UI 修改。Embedded 过渡期升级需更新 pin/重建；Daemon 阶段可在支持窗口内服务旧客户端。新增用户可见能力和安全交互仍可能需要 UI 演进。

## 2. 已核实的基线

- Core：`d0e631d4830ee82b2f1e91bc1367e8b1915928da`，Tree `4d54c1941362fa81f0e6c0064db493ea86a09451`。
- Desktop workbench：`06e59fc782382ce404f5ba75c6cb0bf550d44427`。
- Desktop harness：`86ef5c3380f6dec75a421aacb139b52fe89b4013`。
- 两个 Desktop 分支仍 pin Core `v0.1.4`，现有集成记录不能自动代替 RC3/新Host兼容验收。
- 本文档位于从 RC3 建立的独立 `docs/core-host-platform-20261201` worktree，未 commit/push；原 Core/桌面工作区保持原状态。

本轮检查相关符号和行为，不声称逐行审核整个LC或全部上游。原生固定提交文件索引60项，均校验Git blob；另有上游固定revision源码索引。现有RC3 L4/CI/主线交割只作为已存在证据继承，没有重复执行。

## 3. 先读哪些文档

| 文档 | 解决的问题 |
|---|---|
| [当前架构与Frontier](CURRENT_ARCHITECTURE_AND_FRONTIER.md) | 当前事实、已完成底座、真实Desktop依赖、新增接缝 |
| [Host Contract](HOST_CONTRACT_DESIGN.md) | 稳定DTO、12逻辑域、方法草案、错误/版本/兼容策略 |
| [Daemon Architecture](DAEMON_ARCHITECTURE.md) | 进程图、多workspace、资源所有权、部署与健康 |
| [IPC Protocol](IPC_PROTOCOL_DESIGN.md) | 唯一技术选型、envelope/cursor、重连、限额、幂等边界 |
| [Lifecycle and Recovery](DAEMON_LIFECYCLE_AND_RECOVERY.md) | 退出/崩溃/断线/重启/升级矩阵，状态机与原恢复链 |
| [Security Model](DAEMON_SECURITY_MODEL.md) | 客户端登记、scope/authority、同UID威胁、凭证/SQLite/lease |
| [Plugin Evolution](PLUGIN_PLATFORM_EVOLUTION.md) | 原API1兼容、声明式贡献、双宿主合作、权限与生命周期 |
| [Compatibility](CORE_DESKTOP_COMPATIBILITY.md) | 变化矩阵、24项明确门禁、旧binary和真实Desktop行为 |
| [Core 2.0 Integration Plan](CORE_2_0_INTEGRATION_PLAN.md) | 职责、P0–P5、依赖/并行、ADR/Roadmap更新、关键路径 |
| [Architecture Research](ARCHITECTURE_RESEARCH.md) | 8项目实际源码对照、正式/实验/不可核实边界与取舍 |
| [Decision Register](DESIGN_DECISION_REGISTER.md) | 24项完整比较、唯一推荐、4项Owner批量裁决 |
| [Decision JSON](DESIGN_DECISION_REGISTER.json) / [Frontier JSON](DESIGN_FRONTIER.json) | 可检查的决策ID、依赖和授权状态 |

## 4. 一次性 Owner Frontier

| 决策 | 唯一推荐 A | 必须由Owner确认的原因 |
|---|---|---|
| HP-01 范围 | 纳入Core 2.0长期架构的后续Host Platform阶段，Host Contract正式验收，保留RC3已完成结论 | 改变后续交付范围与验收预算 |
| HP-02 生命周期 | 已准入Agent归Daemon，Desktop退出不停止；Daemon重启只对账，不自动重放；升级先Quiescing再Stopping | 改变产品退出行为、后台资源和用户预期 |
| HP-03 插件信任范围 | 首版Data/Declarative及现有可信路径；新增任意可执行插件待真实隔离门禁 | 决定第三方执行的安全承诺与首版范围 |
| HP-04 兼容窗口 | 同Host/Wire major兼容；下一major保留上一major至少一个产品minor且不少于90天 | 有持续维护和旧版本测试成本 |

其余20项是基于冻结原则的专业推荐，完整利弊、依赖与上游证据已列在Register。Owner可以一次确认“HP-01至04采用A”，或按编号修改；无需再逐项调查。**架构裁决与正式生产实施/发布授权分开**，本包不自动触发后者。

## 5. 重要边界

当前并不缺新的Runtime/Recovery重写，而缺公共契约、提交后执行寿命、稳定客户端状态同步与身份、全局插件协调、PTY宿主迁移。事件v1采用通知失效+权威重读的最终收敛；opaque revision只作相等性，不假装原子snapshot。另一Engine写入可能不触发本bus，需预算化周期核验。

等待式升级的Quiescing不调用现有Engine.Shutdown；真正Stopping不可撤回。未知执行结果与后续处置分开，原unknown永不改成成功。第三方进程不是安全沙箱，同UID恶意执行代码的限制写入威胁模型；凭证不会因此暴露到UI。

## 6. 本轮验证与未运行事项

- 仅标准库的macOS私有UDS/HTTP/NDJSON实验，7断言PASS、exit0；实际源码与日志归档在 [IPC feasibility](evidence/ipc-feasibility/macos-result.json)。
- 对文档进行决策依赖、链接、JSON、基线和文件摘要校验，结果见 [Design Validation](evidence/DESIGN_VALIDATION.md)。
- 一次设计一致性复核修正revision比较、跨Engine收敛、可取消等待与不可取消Shutdown、receipt结果/处置以及无ACK的背压计量，见 [Review Corrections](evidence/DESIGN_REVIEW_CORRECTIONS.md)。
- **未运行**新Core/Daemon集成、Windows原生IPC、真实Desktop行为、生产代码修改、完整L4、付费Provider、TB2。24项正式Host门禁仍为NOT_RUN。

本包只包含设计、源索引和非侵入式实验归档。研究中发现的未实现宿主能力不是对RC3新增阻断Finding，也不把旧延期/缺定义项写成PASS。

