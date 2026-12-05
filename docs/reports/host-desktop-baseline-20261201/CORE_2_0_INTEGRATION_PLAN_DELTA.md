# Host Platform 实施路线补充（提案）

保持原六阶段 HP-P0..P5，增加拟议的 HP-P1C 兼容补齐工作包与分阶段产品用例归属。以下路线只是待批准的设计增量，本轮不实施任何生产代码。原 HP-P1 candidate 仍处于待独立审核状态；P2 没有授权。

| 阶段 | 交付与依赖 | 退出门槛 |
|---|---|---|
| P0（已有） | 24 项原决策与 ADR-0026 保持，追加本补充和 Desktop 5721539 provenance | 原 P0 不撤销；新增范围按 HB-S 批量裁决 |
| P1（已有候选） | 独审 e1b169e/6a826de；基于本补充核对实际代码/旧报告 | 真实发现分类 current violation / DESIGN_GAP / deferred；不机械要求所有后续模块在此完成 |
| HP-P1C（推荐新增） | HB-S01..08 细化批准后，定向修 P1 Findings；冻结 nested projections、start/cancel 约束、审批/工具 policy、WS/SES/APR/PERM 最小 API，真实 Desktop Embedded 代表性路径；HB-RC3-03 对账 | 与精确旧客户端/Schema fixture 兼容；无安全字段丢失、无旁路；P1 及增量独立通过；P2 另获授权 |
| P2 | HTTP/UDS Go Daemon，client auth、单实例、准入 receipt/context 交接，最小 workspace attach；真实 disconnect/quit/kill；HP-20 credentials，配置 schema/trust/agent/provider/并发/MCP scope 的单写者 | G09/10/12/14/17/18/23/24 对应新增范围；unknown effects 不重放，配置冲突不丢更新；HB-RC3-02 关闭条件 |
| P3 | 多 Workspace、跨连接 replay/resync/周期权威读、Hub、Task State edit/resolve、proposal/result、native-child recovery、subtree stop、agent model intent、file inventory/search/revision、Git/Worktree、lease/evidence、Cognitive/Check evidence、skills | HB-RC3-04/05 定向闭合；HB-RC3-01 所属投影全部隔离；LIFE-01 真实切换；P3 所有有生产调用者路径可由契约完成 |
| P4 | PTY、LSP/DAP、Notebook/Eval、shell、资源 inventory、MCP/插件/导入、Declarative contribution | 保持现有产品资源行为，真实 control/observer、crash/cleanup、权限和边界；G13/16/18/20/22/24；CORE-REQ-02 写入及 CORE-REQ-06 overlay 仍独立授权 |
| P5 | Desktop 默认 Daemon Client，关闭最后 legacy backend，既有 UI 真实打包与旧 client→新 daemon native 兼容，完整门禁与一次 L4 | 177 个生产调用者均有受支持用例或纯 Desktop/明确批准的产品下线；原 14 个无调用者不自动删；零产品 Runtime 直调/DB/配置旁路、零无依据权限降级；发布另批 |

P1C 不等于全部 Desktop 迁移完毕。P2/P3/P4 各自把使用中的能力逐域迁移，不能让暂不支持功能永久留在 direct path。当前 UI 可继续独立工作；在已实施并独审通过的契约子集上进行有明确能力门槛的 Embedded adapter 迁移，未批准的行为不得改生产。过渡期仅一个 Engine/Supervisor owner；现有未迁移调用只能在集中受信 Embedded backend，不能在 Host 拒绝时绕过，最终 Daemon profile 禁止该路径。

## M-01..15 与新工作包

| 迁移 | 归属及交接 |
|---|---|
| M-01 | P1C 单 workspace view；P2 attach/ownership；P3 多 workspace；HP-02 生命周期 |
| M-02 | P1C execution intent/stop；P2 receipt；P3 Hub/proposal/subtree |
| M-03 | 逐绑定矩阵 191 行；P1C/P2/P3/P4 分组，不包装 102 个 Engine 方法 |
| M-04 | HB-S02 nested typed DTO、Go/TS projection；按 phase fixture 校验 |
| M-05 | HB-S04 稳定 error code/refusal；逐阶段移除文本匹配 |
| M-06 | P1C 事件 catalog/tracker；P3 cursor/replay/Hub；P4 资源流 |
| M-07 | P2 host-owned credential resolver/store |
| M-08 | P1C tool policy；P2 配置 schema/CAS/单 writer；P3/P4 reconcile |
| M-09 | P4 Eval host opt-in capability、kernel/资源 |
| M-10 | P4 DAP/Agent debug grant、lease、generation；P2 认证 |
| M-11 | P1C Workflow/check actor；P3 ResolveThread actor；server 派生 |
| M-12 | P1C typed workflow summary/decision，非 any |
| M-13 | P4 PTY owner/lease/offset，不变更 Tab 语义 |
| M-14 | P4 插件/导入/贡献点，P3 global desired config |
| M-15 | P2 disconnect；P3 多 Workspace；P4 PTY/LSP/DAP/资源；P5 退出文案/默认切换 |

## 并行实施与交接

Core Opus 当前候选保留，不再自行开始 daemon；本补充提供给正在进行的 6.2 Sol 独审，不重新启动同范围审核。独审报告需引用固定 Desktop baseline 和本补充覆盖矩阵，辨别 P1 缺陷与 P1C 新范围。Desktop Opus 可继续不依赖 Core 变更的 UI、已完成行为 fixture 和基于正式稳定子集的 Adapter 计划；不要自行定义 public DTO，不提交未经授权的生产迁移。对于 HB-RC3-03/04/05，定向回归必须在隔离工作树绑定准确候选，不重新开发已验收 Recovery。

Core 权威包单一 owner；配置/credential/recovery/Store/Engine 共享接缝串行。Desktop UI、fixture、transport 独立可并行，集成后用真实路径验收。原 RC3 TB2 可独立准备，Host Platform 不是追溯性 RC3 门禁；正式版本发布仍需 Owner 单独批准。手机、远程、Relay、跨设备、插件市场、Node 后端不进入任何工作包。
