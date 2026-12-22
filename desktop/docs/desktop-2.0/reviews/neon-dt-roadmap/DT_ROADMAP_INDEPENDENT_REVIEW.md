# LumenCortex Desktop 2.0 — DT-00～DT-08 独立架构与产品审核报告（Gemini Neon）

> 审核对象：Opus 5.5 交付的 DT-00～DT-08 设计包（分支 `docs/desktop-2.0-dt-roadmap` @ `48a60a2a45b30bfca49863c0aa4f74dbc714eb8f`，tree `3345de4079d583229ae7084336584ffac5d8d2e2`）  
> 生产代码基线：`feat/desktop-2.0-host-baseline` @ `5721539c755472fe6af64b59bb743c345a40cc4e`（tree `cff03ffb6b4250b770c650a7572b9b1cba37fc40`）  
> 审核者：Gemini 4 Neon（XHigh），独立首席产品架构师 / 桌面应用架构师 / 前端与交互专家  
> 审核日期：2026-12-01（只读设计审核，不修改生产代码与待审分支）

---

## 1. 总体裁决与实施准入结论

### 1.1 总体裁决：**`PASS_WITH_REVISIONS`**

Opus 5.5 的 DT-00～DT-08 设计包在**宏观边界上方向正确**：坚守 `Desktop → Stable Host Contract → Local IPC → Go Daemon → Core` 单一演进路径，尊重既有 `5721539` 兼容性基线与 15 条不可突破边界（不重写 Runtime、不重写 VS Code、不建插件市场、不引 Node 后端、不扩第三个全局模式、不扩 Inspector 5 页上限），也把此前分散的 `CORE-REQ-01..15`、决策索引与 Git 事实收口到了一处。**无需推倒重做整套路线。**

但本轮独立核查发现 **0 P0 / 5 P1 / 8 P2 / 3 P3** 共 **16 项明确 Finding**（完整证据见 [DT_ROADMAP_FINDINGS.md](DT_ROADMAP_FINDINGS.md)）。其中既有 6 项审查意见（`DT-DR-01`～`DT-DR-06`）**全部获源码与 Git 一手证实（6/6 `CONFIRMED`）**，且本轮独立发掘出多项足以影响开发正确性与交付效率的关键问题——包括 D4-1 调试注入与 HP-P1C C2 冲突、直接挂载 `EditingPanel` 带来无确认写锁释放与残缺样式、`GetContextGraph` 已有 `experience` 记忆节点被遗漏、`DT-03b` 以 `monaco.editor.colorize` 实质击穿 C3 懒加载承诺、`ResolveThread` 错配到 P1C 以及按 13 个微切片逐片截图和独立审核的过高成本。

### 1.2 关键实施准入裁决（逐项明确回答）

| 问题 | 明确结论 | 前置条件 / 说明 |
|---|---|---|
| **首批 `DT-01a/b` 是否可以实施？** | **可以（修订后立即启动）** | `DT-01a` 收敛为 `command-titles.ts` 单一元数据表（保留 `useWorkspaceCommands.ts` 穷尽 `switch`）；`DT-01b` 先按 `DT-DR-04` 修正“完整菜单 12 项 ≠ 带快捷键 11 项”校验逻辑并补齐 `native-menu.json` 的 `accelerator` / 双语 `labels` 字段；顺手并入加固后的 `DT-01d`（`ContributionBoundary`）。 |
| **`DT-02a/b` 是否可以实施？** | **按原稿禁止；修订 1 页设计后可立即启动** | **必须实施前关闭**：① 移除伪造上下文百分比（`DT-DR-01`）与不存在的花费估算（`DT-DR-02`）；② 取消独立 40px 监控条，改为状态自适应统一认知条并明确 IDE 窄 `AgentPanel` 表现与禁抢 `StartHubEvents`（`DT-NEON-F03`）；③ `DT-02b` 重构 `ContextEvidencePanel` 满足状态矩阵并正确展示已有 `experience` 节点（`DT-NEON-F05`/`F08`）；④ 否决 `DT-02c` 原样挂载 `EditingPanel`（`DT-NEON-F02`）。 |
| **`DT-03a/b` 是否存在准入阻塞？** | **原方案存在硬阻塞（`DT-DR-03`）；改用 Shiki 方案后 `DT-03b` 无阻塞** | **阻塞项**：① Core 无安全完整的双侧文件对比接口，禁止用 `GitDiff` 截断补丁伪造 Monaco Diff 双模型（`DT-03a` 全文件 Diff 须等新需求 `CORE-REQ-18`）；② 禁止用 `monaco.editor.colorize` 给对话代码块着色（会运行时击穿 C3）。**替代路径**：立即用 `shiki/core`（JS 引擎）替换 `lib/syntax.ts`，一次性升级对话代码块与 `ReviewDiffViewer` 着色。 |
| **哪些问题必须在首批实施前关闭？** | **文档/契约级前置门（耗时 < 0.5 天）** | `DT-DR-01`、`DT-DR-02`、`DT-NEON-F03`（阻塞 `DT-02a`）；`DT-DR-03`（阻塞 `DT-03a/b` 原稿）；`DT-DR-04`（阻塞 `DT-01b`）；`DT-NEON-F02`（阻塞 `DT-02c`）；`DT-DR-05`、`DT-NEON-F01`、`DT-NEON-F04`（阻塞 `DT-04` 启动，不阻塞 `DT-01`/`DT-02`/`DT-03b`）。 |
| **哪些问题可与实施并行修订？** | **不卡住开发起跑线** | `DT-DR-06`（分支清理归档方案，与开发正交）；`DT-NEON-F05`（`HB-UNK-01` 纳入 `DT-02a` 或 `DT-04a`）；`DT-NEON-F06`（精简 `DT-01c/f` 并修正 `DT-01e` 状态栏）；`DT-NEON-F07`（补 Desktop D-L0～D-L4 测试矩阵）；`DT-NEON-F08`（在 `DT-02b` 实施内解决）；`DT-NEON-F09`（`DT-06` 远期补细）；`DT-NEON-F10`（拆 `CORE-REQ-16a/b/c` 与记前端隐性耦合）。 |
| **Core 需要正式接收哪些需求？** | **4 组清晰输入（不要求改 Core 算法）** | ① **按既定计划完成 HP-P1C 独立验收**（`C1..C5` + `HP1-F01..F11`）产出可联调精确 Commit SHA；② **立项 `CORE-REQ-02` 写入**（CAS + WriteLease，HP-P3）解锁 IDE 编辑；③ **将 `CORE-REQ-16` 拆分为 `16a`（Session Token 窗口投影）/ `16b`（ContextGraph+Experience 稳定 DTO）/ `16c`（交付验证与恢复判定）纳入 HP-P3**；④ **新增 `CORE-REQ-18`（原子双侧 Git Diff 内容读取，含 `HEAD..Index`、`Index..Worktree`、重命名 `oldPath`、二进制/截断与快照修订）**，并确认 D4-1 `config.debug` 启动参数归 HP-P4 还是提前增补窄能力。 |
| **Q1～Q5 唯一推荐方案** | 见 §8 完整论证 | **Q1**：`Track 1 [DT-01a(精简)+b+d + DT-03b(Shiki)]` 立即启动 + `Track 2 [修订版 DT-02a+b]` 紧接并行 → Core HP-P1C 独审通过即切 `DT-04a..c`；**Q2**：`A_WITH_REVISION`（三级 Core 参照策略）；**Q3**：`A_WITH_ARCHIVE_AND_GUARDS`（先 `git bundle` 归档+脏工作树审计，再分批授权）；**Q4**：**A（立即立项授权 `CORE-REQ-02` 写入）**；**Q5**：**A_SPLIT（`CORE-REQ-16a/b/c` 分项进 HP-P3 + 新增 `CORE-REQ-18`）**。 |

---

## 2. 核心架构与边界审核

对照项目 15 条不可突破的边界及 Core 已冻结 Host Platform 原则（ADR-0026、HP-01～HP-24），本轮核查总体架构的健康度如下：

### 2.1 坚守到位的架构原则（应保留）

1. **单一适配接缝**：`React UI → lib/bridge.ts → Wails App → internal/backend.Runtime → Core`，并通过 `src/test/architecture.test.ts` 与 `TestHostBaselineWailsBindings` / `TestHostBaselineEmitSites` 守住。
2. **单一 Engine / Supervisor Owner**：`HOST_MIGRATION_DEPENDENCY_MATRIX.md` §4 #1 明确要求 `host.NewEmbedded` 包在同一对 `Engine` + `RunSupervisor` 上，禁止双 Engine 与 Host 拒绝后回落直连。
3. **技术栈与产品定位克制**：坚持 Go + Wails + React、无 Node 业务后端、无插件市场、无远程/手机端、无第三套编辑器内核（CodeMirror 明确禁入），也未将 LC 降级为第三方 Agent CLI 外壳。
4. **Desktop 与 Core 的权威划分**：Core 拥有权限、运行状态、凭证、插件启用状态与认知权威；Desktop 拥有窗口、菜单、布局偏好与可信 UI 渲染器。

### 2.2 本轮主动发现的架构与耦合缺陷

1. **Core 实时状态滞后与三层混淆（`DT-DR-05`）**：
   截至 2026-12-01 18:40，Core 侧的真实状态已经跨越 `e1b169e`：HP-P1 在 16:02 被判 **`REVISE_REQUIRED`**（5 P1 / 6 P2），Owner 已在 16:08 批准 `HB-S01..08`（全选 A）并授权实施 `HP-P1C`（`C1..C5`），且 `wt/core-host-contract-v1` 正在进行未提交的 HP-P1C 编码（`HP-P2` 保持 `HOLD`）。Opus `48a60a2` 既未同步这一状态，又把开发期联调与正式 SemVer 发版耦合在一起。
2. **未登记的前端 ↔ Core 隐性耦合（`DT-NEON-F01`、`DT-NEON-F10`）**：
   - `frontend/src/lib/agent-pause-points.ts:15-33, 185-216`：不仅硬编码了 Core `internal/agent/debug_control.go` 的 10 个内部调试边界名与 `MAX_PAUSE_POINTS=64`，还在每次 `StartAgent`/`ContinueAgent` 中自动注入 `config.debug`，直接撞上 HP-P1C C2 不含 Debug 的硬边界。
   - `frontend/src/lib/execution-capability.ts:10-40`：把 `evalConfig()` 做成进程级永固单例缓存，进入 Daemon / 动态工作区切换后必然失效。
   - `frontend/src/app/hooks/useLSPController.ts:41`（由 `App.tsx:156` 传入 Agents 的 `selected`）：与 IDE 的 Active Worktree Tether 解耦，挂进 IDE 状态栏会产生跨工作树错配。
3. **只读认知边界被内部调试残件击穿（`DT-NEON-F02`）**：
   将 `EditingPanel.tsx` 直接挂入 Inspector“文件”页，把无确认写操作 `ReleaseWriteLease` 混入声称“只读”的认知投影中，同时引入已删除的 `.pd-*` 样式类与“切页即失忆”的事件监听缺陷。
4. **Agents 与 IDE 的性能隔离边界被 `DT-03b` 暗中击穿（`DT-DR-03`）**：
   `LC-D13` C3（保护 Agents 不承担 7.3 MiB + 数百 MiB RSS 的 Monaco/VS Code 成本）被 `DT-03b` 简化成“入口静态 chunk 不含 `monaco`”，却放任 Agents 首条含代码回复触发动态加载整个 Monaco + 2 个 Worker。

---

## 3. 既有六项审查意见（`DT-DR-01`～`DT-DR-06`）独立核实总览

全部 6 项均经一手源码与 Git 实测验证，结论全部为 **`CONFIRMED`**，详细代码行号、符号与修订要求见 [DT_ROADMAP_FINDINGS.md](DT_ROADMAP_FINDINGS.md) 第一部分：

| ID | 核实结论 | 级别 | 核心一手证据摘要 |
|---|---|---|---|
| `DT-DR-01` | **`CONFIRMED`** | P1 | `internal/resource/manager.go:14-87` 为工作区 Go 工作内存（768 MiB / 1 GiB），且 `ReserveWorkingMemory` 全 Core **零生产调用者**（数值恒为 0%）；真实 LLM 上下文在 `internal/window/window.go:24-31` 以 Token 计，累计 `Usage.PromptTokens` ≠ 当轮窗口占用；Core 当前无 Session 上下文容量只读 API。 |
| `DT-DR-02` | **`CONFIRMED`** | P2 | `runtime/hub_control.go:84-91, 695-705` 与 `hub-types.ts:24-30` 的 `HubSpend` **根本没有 USD 字段**且 `costKnown` 恒为 `false`；`timeline-copy.ts:155-163` 先例已证明只展示真实请求与 Token 才是合规做法。 |
| `DT-DR-03` | **`CONFIRMED`** | P1 | `internal/repository/service.go:244-266` 仅输出 1 MiB 截断的 `--unified=3` Patch；`workspace_file.go` 仅读工作区单侧，无 `HEAD`/Index/重命名 `oldPath`/原子双侧快照；`engine.ts:12` 导入的是 `.diff` 语法包而非 Diff 服务；`DT-03b` 用 `monaco.editor.colorize` 运行时击穿 C3。**唯一推荐**：Shiki（JS 引擎）统一接管对话代码块与 Patch 高亮；全文件 Monaco Diff 仅在 IDE 内待 `CORE-REQ-18` 就位后接入。 |
| `DT-DR-04` | **`CONFIRMED`** | P2 | `menu.go:93` 的 `reset-layout` 为 `nil` accelerator（12 菜单项 vs 11 带快捷键项）；`WORKBENCH_EXTENSION_DESIGN.md:70` 双向相等断言自相矛盾，`:65` JSON 缺少 `accelerator`/`labels`，`:105` 存在自证测试风险。须拆分完整集（12）与快捷键子集（11）校验并保留独立行为断言。 |
| `DT-DR-05` | **`CONFIRMED`** | P1 | Core HP-P1 已在 16:02 判 `REVISE_REQUIRED`（`HP1-F01..F11`），HP-P1C 已在 16:08 获 Owner 授权并正在 `wt/core-host-contract-v1` 实施中（未提交）；Desktop 须建立“未验收/脏树禁止 → 独审通过精确 Commit 隔离联调 → 正式 SemVer Tag 发布”三级规则。 |
| `DT-DR-06` | **`CONFIRMED`** | P2 | 实测 16 个 `git cherry` 候选分支中 **15/16 被 `REVIEW_LEDGER.md` 显式引用（含 48 个原始审核 SHA）**、0/16 在 `origin`、4/16 工作树含未跟踪文件（含 `wt/desktop-2.0-review-r3` 审核配置）。直接删除并非“零信息损失”，须先 `git bundle` 归档校验 + 活动路径核查 + 精确批次授权。 |

---

## 4. Host Migration 专项审核（§8）

### 4.1 `HOST_MIGRATION_DEPENDENCY_MATRIX.md` §3 四项映射问题的独立重分类

原文档将 4 行统称为“两份 Core 文档之间的冲突，需等 Core 消除”。经对照 `DESKTOP_INTEGRATION_HANDOFF.md`（`e1b169e`）、`HOST_CONTRACT_DESIGN_SUPPLEMENT.md`、`HOST_CONTRACT_V1_INDEPENDENT_REVIEW.md`（16:02）与 Owner 批准的 `HP_P1C_IMPLEMENTATION_SCOPE.md`（16:08），四项本质不同且**均已在 Core HP-P1C 设计中给出唯一答案**（待 HP-P1C 实施完成并独立验收）：

| # | Desktop 绑定 | 原文档定性 | 本轮独立分类 | Core 正式规划状态（截至 2026-12-01） | Desktop 迁移策略 |
|---|---|---|---|---|---|
| 1 | `AcceptCheck` / `GetSessionChecks` | 两文档冲突 | **历史 Handoff 错误近似映射 + 契约缺口** | Core 独审已明确纠偏：`checks.approve` 是项目 Check Set 批准，不可替代会话检查接受。**HP-P1C C3 已设计闭合**：新增 `checks.sessionView` + `checks.acceptResult`（带 spec digest + epoch + workspace fingerprint CAS，无客户端 `actor`）。 | 严禁映射到 `checks.approve`；在 `DT-04c`（HP-P1C 独审通过后）直接接 `checks.acceptResult`。 |
| 2 | `StartAgent` / `ContinueAgent` | 两文档冲突 | **历史 Handoff 描述不全 + 部分闭合契约缺口** | **HP-P1C C2/C3 已设计闭合大部分参数**：`execution.startIntent`（`execution.intent.v1`）承接 `mode`、`policy`、`delegation`、`limits`（`maxSteps`/`maxToolCallsPerStep`/`maxTokens`/预算，只收紧不放宽）、`denylist`，配套 `tools.policy.get/update` 迁移 `.lumencortex/tool-permissions.json`。**明确缺失并延后者**：`Debug`（HP-P4）、`attachments`（HP-P3）、`temperature`（当前前端未发）。 | 常规启动在 `DT-04c` 切 `execution.startIntent`；**带 `config.debug` 的 D4-1 启动须按 `DT-NEON-F01` 显式路由留至 HP-P4**（严禁静默丢弃 `debug` 参数）。 |
| 3 | `CancelSubtree` | 两文档冲突 | **非文档冲突：v1.0 缺陷（`HP1-F03`）+ Subtree 契约缺口** | Handoff `:29` 本就写明 subtree cancel 不在 v1；真实缺陷是 v1.0 `execution.cancel` 接受空 `runId` 退化调用 `Cancel(sessionID)`（`HP1-F03`）。**HP-P1C C1 已设计闭合**：`execution.cancel` 强制非空 `runId`，新增 `execution.stopRun`（可带 `sessionEpoch`）与 `execution.stopSubtree`（绑定可核验目标 RunID/epoch，覆盖 idle parent 下同 supervisor 活动后代；跨 owner 归 P3）。 | 在 `DT-04c` 接入 `execution.stopRun` / `execution.stopSubtree`，绝不把无绑定 cancel 当可重试远程控制。 |
| 4 | `ApproveWorkflowGate` | 两文档冲突 | **非文档冲突：单纯契约缺口** | Handoff `:43` 与 Supplement 均一致写明不在 v1 / GAP。**HP-P1C C3 已设计闭合**：新增 `workflow.summary` + `workflow.approveGate`（带 gate identity + TaskState revision CAS，server principal 派生 actor，非 `any` 返回）。 | 在 `DT-04c` 直接迁至 typed `workflow.summary` / `workflow.approveGate`，同步消除 `M-12` 的 `any` 出口。 |

### 4.2 其他 Host 迁移关键契约维度审核

| 维度 | 核查结论与风险 | 要求修订 |
|---|---|---|
| **`ResolveThread` 可信 actor（`M-11`）** | `DT-04c` 声称删除全部 3 处 `"desktop-user"`，但 `ResolveThread`（`app.go:346`）归 **HP-P3 `task_edit`**，不在 HP-P1C（`DT-NEON-F04`）。 | `DT-04c` 仅删 `ApproveWorkflowGate`、`AcceptCheck` 两处；`ResolveThread` 明确移至 `DT-05b`（HP-P3）。 |
| **Stable Error Code（`M-05`）** | 策略正确：已迁移绑定按 `hostapi.CodeOf(err)` 与 retry class 分类，`lib/core-errors.json` 逐域清零。需注意迁移期不得出现“按新码处理失败后又回落文本匹配”的双轨残留。 | `DT-04b/c` 为每个已迁移绑定补上错误码映射负例（包括 `RECONCILIATION_REQUIRED`、`UNSUPPORTED`、`PERMISSION_DENIED`）。 |
| **Capability Discovery** | `lib/execution-capability.ts` 当前采用进程级永固缓存（`DT-NEON-F10`），仅适应 Embedded 环境变量，无法反映工作区切换或 Daemon 重连后的能力协商变化。 | `DT-04b` 起引入统一 `HostCapabilitySnapshot`（区分 `supported / available / permitted`），随 handshake / workspace open 刷新，淘汰进程级静态布尔缓存。 |
| **Unknown State（`HB-UNK-01`）** | `session-phase.ts:55-56, 79` 把 `unknown` 归入 `completed` 文件夹与 `idle` 图标且允许 `reviewReady`，与 HP-08 冲突；Owner 已在 `HB-S05` 批准修正，但 DT-02 文档误称已合规（`DT-NEON-F05`）。 | 在 `DT-02a` 或 `DT-04a` 落地 `HB-S05`：独立中性“未知/待核验”分组，`reviewReady` 拒绝 `unknown`，不派生停止/继续/审批资格。 |
| **Unknown Required Event & Replay / Resync** | Core `HP1-F07/F08/F11` 已暴露过滤游标缺查询身份、expiry 过早解除只读、旧代 `run.stopped` 清新代绑定等缺陷，均已纳入 HP-P1C C4。Desktop 侧 `HOST_MIGRATION_DEPENDENCY_MATRIX.md:58` 正确坚持了“`MarkApplied` 在 UI 更新后、gap/expiry/未知 required 事件转只读并权威重建”。 | `DT-04c` 必须以真实 Core HP-P1C 注入 slow-consumer gap、cursor expiry 与未知 required 事件做 Go 级行为验收，不以前端 mock 替代。 |
| **Receipt 与非幂等命令** | HP-P1C 仅提供进程内回执（重启后旧 namespace 返回 `RECONCILIATION_REQUIRED`，必须权威重读、禁止盲重发）；跨重启持久 receipt 属于 **HP-P2**。`HOST_MIGRATION_DEPENDENCY_MATRIX.md` 边界清晰，但需确保 `useAgentActions.ts` 每次用户点击生成稳定 `commandId` 并在收到 `RECONCILIATION_REQUIRED` 时转入读取收敛而非弹窗诱导重试。 | 在 `DT-04c` 补 `commandId` 生命周期管理与 `RECONCILIATION_REQUIRED` 收敛单测。 |
| **Embedded vs Daemon 生命周期 & 单一 Owner** | Embedded 期间保留 `LIFE-01/02`（切项目/退出停 Run）；HP-P2 Daemon 切入后改为 detach 不停 Run，并同步改写 `quit.go` 退出提示文案。单一 Engine/Supervisor owner 原则已由 Core `HP1-F04` 强制构造器校验加固。 | 严格保持 **HP-P1C/HP-P2 尚未完成的能力标注为 `NOT_VERIFIED`**；在 `DT-05a` Daemon profile 中以构建/运行态断言证明 `backend.Runtime` 的 legacy Engine 路径完全不可达（零旁路）。 |
| **过渡期直连路径退役条件** | 必须维护机器可扫描的 `directAllowlist`（精确列出未迁移方法及目标阶段 P2/P3/P4），每个切片完成后缩小名单并由测试守护“名单外零直连、Daemon profile 下全零直连”，直至 `DT-08` 清零。 | 在 `DT-04b` 即引入源码级直连白名单测试（比单纯检查“8 个绑定零直连”更能防止迁移期间新增隐性直连回退）。 |

---

## 5. 产品与工作台设计专项审核摘要

本节给出四项产品与架构专题的核心裁决，完整对比、交互线框、响应式规格与开源组件选型论证见 [PRODUCT_DESIGN_RECOMMENDATIONS.md](PRODUCT_DESIGN_RECOMMENDATIONS.md)：

1. **Cognitive Workspace（7.1）**：
   - **判断**：目标（3 秒回答 5 个核心问题）极佳，但**承载形态失焦**。在移除 2 个假数据（`DT-DR-01`/`02`）与 2 个重复项（状态、需要你）后，独立的 40px 监控横条只剩冗余 Chrome，且完全遗漏了 IDE 340px 窄 `AgentPanel` 与窗口级单 `HubStream` 竞争；同时又把内部调试残件 `EditingPanel` 塞进“文件”页，却漏掉了 `GetContextGraph` 已经存在的 `experience` 长期经验记忆节点。
   - **替代方案**：合并进既有 `ThreadIntro` + `ThreadProgress` 形成**状态自适应统一认知条**（空闲零新增高度、运行期合一、阻塞态一键行动、IDE 面板 `@container` 单行芯片），把真正的产品差异化押注在 **Experience 经验反例卡 + 证据新鲜度 + 交付门禁直达 + 未来 `CORE-REQ-16a` 真实 Token 窗口 X-Ray** 上。
2. **Extensible Workbench（7.2）**：
   - **判断**：`views.ts`、`default-keybindings.ts`、`settings-registry.ts` 已奠定良好基础，但 DT-01 把 10 个异构点强套 9 个统一字段、急于重做 `Panels`（2 项）、`SettingsPaneBody`（11 项异构 props）、`Timeline renderers`（90 行纯 switch）与 `useWorkspaceCommands` 处理器对象，属于**为尚不存在的外部消费者提前抽象**；反而在 `ContributionBoundary`（缺异步错误/重置/资源释放）与 IDE 状态栏（LSP 错绑 Agents 会话、光标位置未接通）留下实打实的技术缺口（`DT-NEON-F06`）。
   - **收敛方案**：聚焦 4 个高价值动作——`DT-01a(精简)`（命令元数据单表）、`DT-01b`（完整 `native-menu.json` + `DT-DR-04` 修正）、`DT-01d`（加固错误与资源边界）、`DT-01e`（Tether 对齐的 IDE 状态栏 + 独立光标微 store）；砍掉/推迟 `DT-01c`（Panels/Settings 强拆）与 `DT-01f`（Timeline 表）至 `DT-06`。
3. **Desktop Plugin Platform（7.3）**：
   - **判断**：坚守“Core 管启用/权限/后台、Desktop 只做可信声明式 UI、首版零任意第三方 JS/iframe”完全符合 HP-03/HP-21 与 Orca/Paseo/VS Code 源码教训。但对 `degraded`/`disabling` 过渡态、声明式视图的有界数据协议（分页/取消/刷新）以及未知布局 ID 清理机制留白过多（`DT-NEON-F09`）。
   - **演进建议**：在不与 HP-21 竞争协议的前提下，明确三阶段能力演进与 Desktop 宿主数据外壳预期（详见产品建议报告 §3）。
4. **IDE 开源组件复用（7.4）**：
   - **判断**：整体坚持“Monaco 只做编辑器部件、LC 保留编辑器组/Tab/Explorer/Search/SCM、xterm.js 做终端、LSP/DAP 归 Core”是成熟且克制的边界（避免整壳搬 VS Code 导致绕过 Core 权限）。唯一重大选型失误在 Diff 与对话代码高亮（`DT-DR-03`）。
   - **唯一推荐**：**Shiki（`shiki/core` + JS 引擎）** 统一接管 Chat `CodeBlock` 与 `ReviewDiffViewer` 高亮（零 Monaco 税、零 Worker、完全合规 `LC-D20` 与 `LC-D13` C3）；Diff 明确拆分为 **Patch Review（立即可做）** 与 **IDE 全文件 Monaco Diff Editor（等 `CORE-REQ-18` 原子双侧读）**。此外强烈建议在只读编辑器阶段提前交付 **`⌘L` 选区引用到 Agent**（零 Core 写依赖、高协作价值）。

---

## 6. 测试与验收治理审核（§10）

对照 Core `lc-testing` 的风险驱动哲学与 Owner “杜绝连续两三天追微小截图差异、杜绝无止境微切片循环”的明确诉求，本轮核查发现原方案 §8–§9 存在 **6 项治理成本问题**（`DT-NEON-F07`）：

1. **错误引用 Core 专属规范**：`lc-testing`（`SKILL.md:3`）明文声明 *"Not for Desktop"*，Desktop 路线却多处写“按 `lc-testing` 定向回归”，却未给出 Desktop 自身的风险分层矩阵。
2. **微切片全链路测试膨胀**：10～13 个小切片“每片”都要求跑 Go + `with-local-core.sh` + `TestHostBaseline*` + Playwright + 双主题视觉截图 + 独立审核，纯 TS 重构切片也背全套重门禁。
3. **自证式测试风险**：`DT-01b` 计划让 `native-menu.test.ts` 从生产 `native-menu.json` 动态推导期望，丧失对 JSON 自身被误改的防线（`DT-DR-04`）。
4. **动态内容污染视觉截图**：`ContextEvidencePanel` 渲染实时 `toLocaleTimeString()`，Overview 显示动态耗时/工具态，若按原稿每切片刷 6 张 Playwright 截图，极易因时间/字体微漂移制造假红。
5. **审核分支与工作树失控**：过去已累计 25+ 个审核分支与 52 个工作树；继续按每个小切片单开审核分支将雪上加霜。
6. **未明示既往 PASS 证据继承边界**：未明确列出哪些已通过模块（如模块 1 外壳、D4-1/D4-2、I3-T/I3-E1）只需在受影响接口变更时触发定向回归。

### 推荐的 Desktop 风险驱动验证矩阵（D-L0～D-L4）

| 层级 | 适用变更 | 必跑检查 | 明确不跑 | 独立审核粒度 |
|---|---|---|---|---|
| **D-L0 文档/治理** | 仅 `.md` 设计与台账 | 链接/引用/Git 事实抽核 | 全部 Go / 前端 / 浏览器 / 打包 | 按设计包一次性审核 |
| **D-L1 纯前端重构/纯逻辑** | `DT-01a(精简)`、`DT-01d`、纯状态模型、文案修订 | `tsc --noEmit` + 受影响 Vitest（含红绿用例） | Go、`with-local-core.sh`、Playwright 视觉截图、打包探针 | **不逐微切片独审**；合并到所属工作包（如整包 `DT-01`）出口一次独审 |
| **D-L2 UI 交互/视觉变更** | `DT-01b/e`、`DT-02a/b`、`DT-03b(Shiki)` | `tsc` + 定向 Vitest + 定向 Playwright **行为与布局几何断言**（冻结时钟/固定夹具）；仅结构级里程碑截 1 组代表图（双主题） | 全量 Playwright 套件；每微切片刷图；无关 Go 测试（`DT-01b` 改了 `menu.go` 才跑 `go test -run TestMenu .`） | 按工作包合并独审；单个视觉问题严格遵守 `LC-D20` **最多 3 次有效复现上限** |
| **D-L3 真实 Core/Host/权限/生命周期** | `DT-04a/b/c`、`DT-05a/b/c`、`DT-03e`、任何绑定或安全边界变更 | 真实 Core Go fixtures（`TestHostBaseline*` + 定向 `-race` + 撤权/拒绝/竞态负例）+ 受影响 `scripts/ui-probe` 场景 | 绝不以 `visual/app-stub.ts` 或前端 mock 冒充真实 Core 集成；不重跑未触及的旧模块探针 | 每个 Host 阶段里程碑（`DT-04a+b`、`DT-04c`、`DT-05a`）独立审核一次 |
| **D-L4 候选发布** | `DT-08` 正式切换与发版 | 完整 `release-check.sh --mode release` + 打包验证 + Owner MANUAL_UAT 清单一次性集中走查 | — | 最终发布前单次完整独立验收 |

---

## 7. DT-00～DT-08 逐包裁决与执行依赖

| 工作包 | 裁决 | 核心问题与必须修订项 | 推荐执行时机 | 并行/串行关系 |
|---|---|---|---|---|
| **DT-00 基线与治理** | **PASS_WITH_REVISIONS** | 同步 Core 实时状态（`DT-DR-05`）、修正 Q3 分支清理归档守卫（`DT-DR-06`）、拆 `CORE-REQ-16a/b/c` 并增 `CORE-REQ-18`（`DT-NEON-F10`）、补 D-L0～D-L4 测试矩阵（`DT-NEON-F07`）。 | 立即（文档修订 < 0.5 天） | 所有后续包的事实基线 |
| **DT-01 Extensible Workbench** | **PASS_WITH_REVISIONS** | 精简砍掉 `DT-01c`（Panels/Settings 强拆）与 `DT-01f`（Timeline 表）；`DT-01a` 仅合并命令元数据表；`DT-01b` 修 `DT-DR-04`（12 vs 11 + 完整 JSON + 反自证）；`DT-01d` 补异步/重置/清理；`DT-01e` 状态栏对齐 IDE Tether LSP 与独立光标微 Store（`DT-NEON-F06`）。 | **首批立即可干**（`DT-01a/b/d` 先行；`DT-01e` 紧随） | 零 Core 依赖，可与 `DT-03b(Shiki)`、`DT-02a/b` 并行 |
| **DT-02 Cognitive Workspace** | **REVISE_BEFORE_IMPL**（局部重设计后 PASS） | 彻底修正 `DT-DR-01`（不拿工作内存冒充上下文 %）、`DT-DR-02`（不编造美元花费）；取消 40px 独立监控条，改状态自适应统一认知条并覆盖 IDE 窄 `AgentPanel` 与禁抢 `HubStream`（`DT-NEON-F03`）；`DT-02b` 重构 `ContextEvidencePanel` 并展示已有 `experience` 节点（`DT-NEON-F05`/`F08`）；**否决 `DT-02c` 原样挂载 `EditingPanel`**（`DT-NEON-F02`）；纳入 `HB-UNK-01` 修正 `session-phase.ts`。 | 修订 1 页设计稿后立即启动（`DT-02a/b/d`）；`DT-02e` 等 Core `CORE-REQ-16a/b/c` | 与 `DT-01`、`DT-03b` 并行；不阻塞于 HP-P1C |
| **DT-03 IDE 复用与补全** | **REVISE_BEFORE_IMPL**（`DT-03a/b` 换方案） | 取消 `DT-03b` 的 `monaco.editor.colorize` 改用 **Shiki（JS 引擎）** 统一接管对话代码块与 `ReviewDiffViewer`（`DT-DR-03`）；全文件 Monaco Diff Editor（`DT-03a` Phase 2）明确等待 `CORE-REQ-18`；提前交付零 Core 写依赖的 **`⌘L` 选区引用**；`DT-03e`（编辑保存）推动 Q4 立即授权 Core 立项 `CORE-REQ-02` 写入；`DT-03g` 多终端不必依赖 `DT-01c` 面板注册表（它是 Terminal 内部子 Tab）。 | **`DT-03b(Shiki)` 首批立即可干**；`⌘L` 选区引用随后；`DT-03a(Monaco Diff)` 等 `CORE-REQ-18`；`DT-03e` 等 `CORE-REQ-02` 写 | `DT-03b` 与 `DT-01`、`DT-02` 并行；`DT-03e/f` 与 Core HP-P3/P4 串行 |
| **DT-04 Host Embedded 迁移** | **PASS_WITH_REVISIONS** | 按 `DT-DR-05` 解绑正式发版，以 **HP-P1C 独立验收通过的精确 Commit SHA** 作为 `DT-04.0` 准入门；重分类 §3 四项问题；修正 `ResolveThread` 移至 P3（`DT-NEON-F04`）；显式处理 D4-1 `config.debug` 路由避免回归（`DT-NEON-F01`）；增加源码级直连白名单测试。 | **Core HP-P1C 独审 PASS 当日即启动**（最高架构优先级） | 强串行依赖 Core HP-P1C 独立验收，**禁止**接入当前脏工作树或 `6a826de` |
| **DT-05 Daemon Client** | **PASS（保持 HOLD）** | 维持 HP-P2 `HOLD` 边界不变；补充 `execution-capability.ts` 去除进程永固缓存（`DT-NEON-F10`）以及 Daemon profile 下 legacy backend 零可达断言。 | Core HP-P2/P3/P4 各自独立验收并获新授权后 | 强串行依赖 `DT-04c` + Core HP-P2 授权与验收 |
| **DT-06 Desktop 插件平台** | **PASS_WITH_REVISIONS（远期）** | 保持不早于 HP-21 定义竞争协议；补足 `degraded`/`disabling` 过渡态、声明式视图有界数据外壳及布局清理策略（`DT-NEON-F09`）。 | HP-P4 / HP-21 schema 冻结后 | 串行依赖 HP-P4，当前不投研发人力 |
| **DT-07 产品精修与验收** | **PASS_WITH_REVISIONS** | 首批清理小账（`M4-L17` 复审、`M2-L19` 矩阵补计数、`README` 过时状态更新、`M2-L04/L12` 限时 3 次复现定性）合理；但应合并进统一打包收口窗口，避免碎片化打断主线；MANUAL_UAT 36 项汇总为单份 Owner 走查表。 | 小文档项随 DT-00/DT-01 顺手关；全局视觉/性能精修放 `DT-01..03` 后 | 与主线低冲突并行 |
| **DT-08 生产切换** | **PASS** | 严格遵守“Core 先打 SemVer Tag 发布 → Desktop 更新 `go.mod` 正式 pin → `--mode release` + L4 + Owner 授权发版”；严禁把隔离联调冒充发布授权。 | 全部上游闭合 + Owner 发布授权 | 终点串行门 |

---

## 8. Owner 决策包（Q1～Q5）独立评估与唯一推荐

本轮不盲从 Opus 或 ChatGPT 的既有排序，结合产品真实痛点（75/155 验收项因 IDE 只读未执行、对话与 Diff 着色仍用 72 行关键字表、DT-02 原稿存在两处数据幻觉）与 Core 实时节奏（HP-P1C 正在冲刺、预计近期进入独立审核），提出**更短、更可靠、零返工**的唯一决策组合：

| 决策 | Opus 建议 | ChatGPT 建议 | **Gemini Neon 独立唯一推荐** | 独立理由（为什么比前两者更优） |
|---|---|---|---|---|
| **Q1 首个生产任务与优先级** | B（`DT-02a+b`）为主，A（`DT-01a+b`）并行 | B + A（`DT-02a/b` + `DT-01a/b`） | **两路并行 + 一路抢跑**：<br>**Track 1（当日可开，零设计返工）**：`DT-01a(精简)+b+d`（命令单表 + 修正版 `native-menu.json` + 加固 `ContributionBoundary`）+ **`DT-03b(Shiki)`**（彻底删除 `lib/syntax.ts`，一次性升级对话代码块与三处 Diff 高亮且守住 C3）。<br>**Track 2（改完 1 页设计稿即并行）**：**修订版 `DT-02a+b`**（状态自适应统一认知条 + 真实请求/Token + 重构版 `ContextInspector` 呈现已有 `experience` 节点 + `HB-UNK-01`）。<br>**Track 3（Core HP-P1C 独审 PASS 即切入最高优）**：`DT-04a→b→c`。 | 原版 `DT-02a/b` 有 `DT-DR-01`/`02` 与 `DT-NEON-F03`/`08` 四项必须先改的设计问题，不宜原样先写；而 `DT-01a(精简)+b+d` 与 `DT-03b(Shiki)` **零 Core 阻塞、零假数据、立即提升 Agents 与 IDE 双方核心日常体验**。同时明确：**不必先完成整个 DT-01（尤其取消 `DT-01c/f`）** 就能推进 DT-02 和 DT-03！ |
| **Q2 Core pin 过渡策略** | A（维持 `v0.1.4` + `6180347`，等 Core 发布 Host v1 正式版） | `A_WITH_REVISION`（保留正式 pin，允许验收后精确 Commit 联调） | **`A_WITH_REVISION`（三级参照硬纪律）**：正式 `go.mod` 维持 `v0.1.4` 不动；在 HP-P1C 完成独立验收前维持 `6180347`；一旦 Core HP-P1C 产出**独立验收 PASS 的干净精确 Commit SHA**，立即经授权在隔离集成开发分支通过 `with-local-core.sh` 切换至该 SHA 推进 `DT-04a..c`，不空等正式 SemVer Tag；**严禁**接入未提交的 `wt/core-host-contract-v1` 或 `REVISE_REQUIRED` 的 `6a826de`。 | 完全认同 DR-05 解除伪串行阻塞，同时以“独立验收干净 SHA”守住不被在途脏工作树污染的底线。 |
| **Q3 历史分支清理第一批** | A（直接删除 16 个 `git cherry` 等价分支及干净工作树，称零损失） | `A_WITH_GUARDS`（安全候选分批清理） | **`A_WITH_ARCHIVE_AND_GUARDS`（必须先建 `git bundle` 归档）**：拒绝原版无归档直接删除（实测 15/16 分支被 `REVIEW_LEDGER.md` 引用且不在远端，4/16 工作树有未跟踪文件）。先对 16 个精确分支+SHA 打只读 `git bundle` + `SHA256SUMS` 归档并校验，再排查 `wt/desktop-2.0-review-r3` 等 4 个脏工作树及活动进程，最后由 Owner 对精确批次清单授权执行。不阻塞首批开发。 | 用最小成本（一条 `git bundle` 命令 + 校验清单）保住整个 Desktop 2.0 独立审核证据链不断裂。 |
| **Q4 `CORE-REQ-02` 宿主文件写入** | 交 Owner 依优先级定（未表态） | A（正式立项） | **推荐 A（立即授权 Core 立项设计与实现 `CORE-REQ-02` 写入，排入 HP-P3，不干扰 HP-P1C 收口）**，并同步前置两项零等待配套：① Desktop 提前做 **`⌘L` 选区引用**（只读即用）；② Owner 抽空完成 **V4 中文输入法实机验收**（当前是编辑器可写的唯一非 Core 门槛）。 | **IDE 编辑能力应提高产品优先级**：当前 75/155 未执行验收项大头卡在只读编辑器，不早立项 Core 写入，Desktop 2.0 在很长一段时间内只能做“只读代码浏览器”，无法闭环 Devin 级“Agent 改 → 人手修 → Agent 验”的 ADE 体验。Core 内部已有 `internal/editing`（CAS/WriteLease），工程基础已经具备。 |
| **Q5 `CORE-REQ-16` 纳入 Core HP-P3** | A（整包纳入 HP-P3） | A（纳入 HP-P3） | **推荐 `A_SPLIT`（拆分为 `16a`/`16b`/`16c` 纳入 HP-P3，并增补 `CORE-REQ-18`）**：优先保证 `CORE-REQ-16a`（基于现有 `internal/window` 的 Session Token 窗口投影，根治 `DT-DR-01`）与 `CORE-REQ-16b`（`GetContextGraph`+`experience` 稳定 DTO）随 HP-P3 落地，`16c`（交付验证与恢复判定）按需衔接；同时独立登记 **`CORE-REQ-18`（原子双侧 Git Diff 内容对）** 归入 HP-P3 `repository` 组以解锁 IDE 全文件 Monaco Diff。 | 拆细后 Core 可分片低风险交付，不会因为“恢复判定”或“记忆授权模型”拖住最急需的 Token 上下文窗口投影。 |

### 推荐的最短可靠交付路径图

```text
现在（Week 1，零 Core 新依赖）
  ├─ [文档快修 <0.5d] 关闭 DT-DR-01/02/03/04、DT-NEON-F02/F03、补 D-L0..D-L4 矩阵
  ├─ [Track 1 并行]   DT-01a(精简) + DT-01b(修正) + DT-01d(加固) ──▶ DT-01e(Tether 状态栏)
  ├─ [Track 1b 并行]  DT-03b(Shiki 接管 Chat + Patch Diff, 删 syntax.ts) ──▶ ⌘L 选区引用
  └─ [Track 2 并行]   修订版 DT-02a(统一认知条 + HB-UNK-01) + DT-02b(重构 ContextInspector + experience 节点) + DT-02d(改名“线程与文件”)

Core HP-P1C 独立验收 PASS（产出干净精确 SHA）
  └─ [Track 3 最高优] DT-04.0 准入 ──▶ DT-04a(RC3+P1C 基线与 HB-RC3-01..05) ──▶ DT-04b(8 映射 + 白名单) ──▶ DT-04c(P1C 组，含 D4-1 debug 路由边界，删 2 处 desktop-user)

Core HP-P2 / HP-P3 各自独立验收 + 授权
  ├─ [DT-05a]         Daemon UDS 传输（LIFE-01/02 改写、配置/凭证单写者、capability 动态刷新）
  ├─ [DT-05b + 产品]  多工作区 + ResolveThread(第 3 处 actor) + DT-02e(16a/b/c) + DT-03a Phase2(CORE-REQ-18 Monaco Diff) + DT-03e(CORE-REQ-02 编辑保存)
  └─ [DT-05c + DT-06] 资源迁移(PTY/LSP/DAP/Debug 启动) + 声明式插件平台(HP-21) ──▶ DT-07 集中收口 ──▶ DT-08 正式发版
```
