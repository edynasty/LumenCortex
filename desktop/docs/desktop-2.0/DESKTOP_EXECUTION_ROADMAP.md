# LumenCortex Desktop 2.0 执行路线（DT-00 – DT-08）

> 状态：**DESIGN_FINALIZED / READY_FOR_IMPLEMENTATION_AUTHORIZATION**（2026-12-01，经 Gemini Neon 独立设计审核 `9a2ad98` 与总体规划者裁决集中定稿）。本轮只做设计修订、Finding 处置与实施准备；未改生产代码、未改 Core、未删分支、未合入 `main`、未建 Tag 或 Release。
>
> **2026-12-02 进展**：首批实施（`DT-01a/b/d/e`、`HB-UNK-01`、`DT-02a–d`、`DT-03b`、`DT-D12`）已在 `feat/desktop-2.0-dt-implementation` 完成并经工作包独立审核（`PASS_WITH_FINDINGS`，发现项已修复待复核），记录见 [DT_FIRST_IMPLEMENTATION_PLAN.md](DT_FIRST_IMPLEMENTATION_PLAN.md) §7。未合入 `main`、未改 Core、未发布。
>
> 本文是 Desktop 2.0 的**总路线**，接替 [IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md)（P1–P6，2026-11-28 快照，保留为历史；P 编号与 DT 编号的对照见 §7）。各工作包详细设计、本轮修订记录、Finding 处置与首批双轨实施计划见下表。

| 专项文档 | 内容 |
|---|---|
| [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) | DT-01 精简版 Extensible Workbench；DT-06 的 Desktop 侧插件接缝 |
| [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) | DT-02 修订版 Cognitive Workspace（自适应认知条、`ContextInspector`、`HB-UNK-01`、只读租约显示） |
| [IDE_COMPONENT_REUSE_PLAN.md](IDE_COMPONENT_REUSE_PLAN.md) | DT-03 修订版 IDE 复用与补全（Shiki 轻量高亮、两层 Diff、`⌘L` 只读选区引用） |
| [host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) | DT-04 Embedded 迁移（含 D4-1 调试边界与 `ResolveThread` P3 归属）；DT-05 Daemon Client；DT-08 切换 |
| [CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md) | 全部 Core 依赖（`CORE-REQ-01`–`15`、`16a/b/c`、`17`、`18`） |
| [DESKTOP_DECISION_REGISTER.md](DESKTOP_DECISION_REGISTER.md) | 决策索引、`DT-D01`–`DT-D14`、已裁决的 Q1–Q5、Git 事实与归档守卫 |
| [DT_DESIGN_REVISION_RECORD.md](DT_DESIGN_REVISION_RECORD.md) | 2026-12-01 审核后 16 项设计修订与变更对照记录 |
| [DT_FINDING_DISPOSITION.md](DT_FINDING_DISPOSITION.md) | `DT-DR-01`–`06`、`DT-NEON-F01`–`10`、`DT01-F01` 与 `REC-01`–`06` 完整处置账本 |
| [DT_FIRST_IMPLEMENTATION_PLAN.md](DT_FIRST_IMPLEMENTATION_PLAN.md) | 首批双轨（Track A / Track B）实施计划、文件所有权矩阵与合并顺序 |
| [host-integration/BASELINE.md](host-integration/BASELINE.md)、[ADAPTER_MIGRATION.md](host-integration/ADAPTER_MIGRATION.md) | 兼容性基线与行为 fixtures（已交付，`5721539`） |
| [reviews/neon-dt-roadmap/README.md](reviews/neon-dt-roadmap/README.md) | Gemini Neon 独立设计审核报告（`9a2ad98`，`PASS_WITH_REVISIONS`） |

## 1. 当前源码与 Git 基线（2026-12-01 19:39 +08:00 核实）

| 项 | 值与精确状态 |
|---|---|
| Desktop 生产开发基线 | `feat/desktop-2.0-host-baseline` @ `5721539c755472fe6af64b59bb743c345a40cc4e`（tree `cff03ffb6b4250b770c650a7572b9b1cba37fc40`），已推送 `origin`，跟踪一致 |
| 原 DT 初稿分支 | `docs/desktop-2.0-dt-roadmap` @ `48a60a2a45b30bfca49863c0aa4f74dbc714eb8f`（tree `3345de4079d583229ae7084336584ffac5d8d2e2`），原样保留 |
| 本定稿审核分支 | `review/desktop-2.0-dt-roadmap-neon`（工作树 `wt/desktop-2.0-review-dt-roadmap-neon`），承接独立审核 `9a2ad98` 与本轮集中设计定稿，仅含文档提交 |
| 历史开发线 | `feat/desktop-2.0-workbench`（`06e59fc`）、`-harness`（`86ef5c3`）、`-harness-views`（`1d0f995`）、`-ide-editor`（`712c8f5`）均为基线祖先，0 个独有提交（`DT-D01`：冻结） |
| Desktop `main` | 本地 `4a6c2f3`（含 `AGENTS.md`、`README.md`、`docs/architecture.md` 用户未提交改动，不触碰）；`origin/main` `65b0281` |
| Desktop 正式 Core pin | `go.mod` 保持 `v0.1.4`（目前 Core 唯一正式发布 Tag）；本地开发与验收经 `scripts/with-local-core.sh` 对 `feat/core-req-02-host-file-read` `6180347`（`LC-D15`，不可发布） |
| Core RC3（已独立验收） | `main` = `d0e631d4830ee82b2f1e91bc1367e8b1915928da`；同一 Desktop 源码换到 RC3 时有 15 处绑定形状漂移与 4 项旧测试差异，记为 `HB-RC3-01`–`05`（BASELINE.md §5） |
| Core HP-P1 冻结与独审 | `feat/core-host-contract-v1` 历史候选 `6a826de` / `e1b169e`（25 方法）经 2026-12-01 独立审核判 **`REVISE_REQUIRED`**（0 P0 / 5 P1 / 6 P2，`HP1-F01..F11`）；Owner 同日批准 `HB-S01..08`（全选 A）与 `HP-P1C` 范围 `C1..C5`（`host-platform-p1c-owner-approval-2026-12-01.md`） |
| **Core HP-P1C 最新状态** | `feat/core-host-contract-v1`（工作树 `wt/core-host-contract-v1`）：生产提交 **`a407069261f6ade820cdcf58fcdd3547ece8dad2`**（tree `0e9399c7…`）、工程交接提交 **`dd0dbc8bb358d57ad3c6dc50be9d46ebe826ae9d`**（tree `34ed75af…`），**工作树已干净且已推 `origin`**；保留 v1.0 25 方法并新增 v1.1 18 方法（`hostapi/schema/host-api-v1.1.json`）。**当前仅为工程自验候选，尚未完成独立验收，不得提前接入 Desktop 生产代码** |
| **Core HP-P2–P5** | **`HOLD` / 未授权**；不得提前视为可用，不计入通过 |
| 分支与工作树治理 | 本地 56+ 分支、52+ 工作树；Q3 已裁决为 `A_WITH_ARCHIVE_AND_GUARDS`（独立治理任务，先 `git bundle` 归档校验再按精确批次报 Owner 授权，**不阻塞产品开发**） |

## 2. 已完成的产品能力（以已有验收文档为准）

| 模块 | 内容 | 状态 |
|---|---|---|
| 1 外壳 | 原生紧凑标题行、Agents / IDE 模式开关与 `⌃⌘1/2`、Tab 与拖动、All Tabs、活动栏、侧栏 / 面板宿主、命令面板、设置（双宿主、草稿、搜索、作用域）、动效与 Reduce Motion、布局持久化 v2、Focus Pulse 基础设施 | 实现、自动化、打包应用验证、独立审核通过；16 项 MANUAL_UAT（AppKit、输入法、VoiceOver） |
| 2 Agents | 输入优先首页、全部会话（列表 / 看板 / 多选批量）、需要你收件箱与就地审批、会话页、交付清单（A2-5）、Inspector 主体与钉住、状态词汇（A2-6）、时间线 + Agent Hub（A2-7）、Notebook（A2-8） | A2-1–A2-6 基于 `v0.1.4`；A2-7 / A2-8 基于本地 Core；均 PASSED WITH FIXES；9 项 MANUAL_UAT |
| 3 IDE | 右侧常驻 Agent 面板（`LC-D12`）、终端几何（`LC-D14`）、工作树系留（I3-T）、只读 VS Code 编辑器（I3-E1） | 部分；`AC-I-01`–`24` 待编辑能力；6 项 MANUAL_UAT（含 V4 中文输入法） |
| 4 调试 | Agent 执行调试（D4-1，时间线内）、程序调试 Run and Debug（D4-2a–c，真实 `lldb-dap`） | 实现并打包验证（本地 Core）；5 项 MANUAL_UAT |
| Host 基线 | 191 个绑定的基线快照、前端调用映射、Go 行为 fixtures（WS / SES / APR / PERM / TAB / LIFE）、Playwright 资源生命周期步骤、`HB-RC3-01`–`05`，审核发现 `HBR-01`–`10` 已修复并独立验证 | `DESKTOP_HOST_INTEGRATION_BASELINE_READY`（`5721539`） |
| 工作台视图表 | Agents 4 页 + IDE 4 视图单一声明点 `workbench/contributions/views.ts`（`0eb6eed`） | 已实现 |

验收矩阵（`ACCEPTANCE_MATRIX.md`）：155 项中 57 项打包应用 PASS、10 项仅自动化 PASS、12 项部分、1 项仅 OWNER_CHECK、**75 项未执行**（主要受只读编辑器与模块 5 / 6 影响；另 I3-T 与 I3-E1 的 16 条已按条目验收但尚未计入汇总，记于 `M2-L19`）。

## 3. 剩余事项（全部）

### 3.1 产品功能

| 来源 | 剩余 | 归入 |
|---|---|---|
| 模块 2 | 运行中回复逐段出现（`M2-L18`） | Core 可选未来能力（`CORE-REQ-13` / `HB-STREAM-01`），Desktop 无独立阻塞工作 |
| 模块 3 | Shiki 轻量代码高亮（替代 `lib/syntax.ts`）、只读编辑器 `⌘L` 选区引用、Tether 对齐的 IDE 状态栏、多终端；全文件 Monaco Diff（等 `CORE-REQ-18`）、编辑与保存（等 `CORE-REQ-02` 写入）、编辑器内诊断（等 `CORE-REQ-06`）、Search / Git 扩展（等 `CORE-REQ-04` / `05`） | DT-03、DT-01e |
| 模块 5 | 状态自适应统一认知条、`ContextInspector`（含 `experience` 经验与反例、新鲜度）、`HB-UNK-01` 未知状态独立分类、只读文件租约徽标、上下文页改名“线程与文件”；真实 Token 窗口分段/稳定 DTO/验证结论/恢复判断等 Core `CORE-REQ-16a/b/c` | DT-02 |
| 模块 6 | 全局视觉一致性、动效、快捷键、响应式、无障碍、性能、真实 macOS 验收与 MANUAL_UAT 清单汇总 | DT-07 |
| 扩展性 | 命令元数据单一表、原生菜单单一数据源（12 菜单 vs 11 快捷键分离校验）、加固 `ContributionBoundary`、IDE 状态栏；Panels / SettingsPaneBody / Timeline 表推迟至有真实外部消费者时 | DT-01（精简版） |
| 插件 | 声明式贡献宿主、生命周期过渡态与有界数据外壳 | DT-06，等 Core HP-21 schema |

### 3.2 未挂载的 Harness 面板处置

| 部件 | 去向 |
|---|---|
| `ContextEvidencePanel` | **重构后归入 DT-02b**：产品化为 Lumen Glass `ContextInspector`（修复刷新清屏、过期感知、原始错误直出，并专项渲染 `experience` 经验与反例）挂入 Inspector“上下文”页 |
| `EditingPanel` | **正式否决直接挂载（`DT-NEON-F02` / `DT-D09`）**：原组件含无确认写操作 `releaseWriteLease`、4096 字符手工 revision 框、已删 `.pd-*` 样式及切页卸载丢事件缺陷。改为在 DT-02c 提供**只读**租约与冲突徽标，并清理该内部调试残件 |
| `KernelPanel` | **保持不挂载**（`module-2-agents/DESIGN.md` §15.5：同一内核的第二个运行入口） |
| `ResourceInspector`、`ExecutionNotebookWorkspace`、`AgentHubPanel` | 已挂载 |
| `RuntimeInspectorWorkspace`、`AgentDebuggerControls`、`ProgramDebugPanel` | 已删除，由 A2-7 / D4-1 / D4-2 取代 |

### 3.3 未关闭的 Finding（来自 `REVIEW_LEDGER.md` 与 `DT_FINDING_DISPOSITION.md`）

- **DT 审核设计 Finding（16 项，`DT-DR-01`–`06` + `DT-NEON-F01`–`10`）**：2026-12-01 完成设计修订；首批实施（`aa32b2a`–`063c445`）后，10 项含 `IMPLEMENTED`、其中 9 项经工作包级独立审核（`DtImplReview`），2026-12-02 已按提交与审核记录在 [DT_FINDING_DISPOSITION.md](DT_FINDING_DISPOSITION.md) 改正；`DT-NEON-F01`、`F10` 仍 `IMPLEMENTATION_PENDING`（随 `DT-04`）。
- **Carbon 产品 Finding（DT-07 Batch 1）**：`CP-F01`–`F04`、`F06`、`F07`、`F10`、`F11` 已实施并经实现者自验，待独立审核；`CP-F05` 为 `BLOCKED_BY_CORE`（`CORE-REQ-19`）。见 [DT07_BATCH1_IMPLEMENTATION_RECORD.md](DT07_BATCH1_IMPLEMENTATION_RECORD.md)。
- **Carbon 产品 Finding（DT-07 Batch 2）**：`CP-F08`/`F09`/`F12`、`INN-01`/`02`/`04`/`05` 已实施（`b9c4eb1`，`CP-F08` ②③ 与 `CP-F12` ② 除外）并经实现者自验，待独立审核；`INN-03` 随 `CP-F05` 阻塞于 Core。见 [DT07_BATCH2_IMPLEMENTATION_RECORD.md](DT07_BATCH2_IMPLEMENTATION_RECORD.md)。
- **历史 OPEN**：`M2-L04`、`M2-L12`（`m1-s4` 打包探针间歇失败，疑似输入法浮窗）→ 本环境无辅助功能权限、未能复现，仍 OPEN，需在 Owner 机器上按 3 次上限复现定性；`M2-L18`（Core）；`M2-L19` 已在 DT-07 Batch 2 补齐矩阵与验收条目（待独立复核）；`M4-L17` 待独立审核。
- **历史 DEFERRED（P3）**：`S2R-IR-O01`、`S4-IR-O02`（Owner）、`S5-IR-O09`、`M2A1-IR-O04/O08`、`M2A3-IR-O02/O04`、`M2A4-IR-O01/O03/O04`、`M2A5-IR-O03/O04`、`M2A6-IR-O04/O07`、`R3-IR-O2–O9`。
- **历史 Core 依赖**：`M2A5-IR-O02`、`HB08-IR-O01/O02`、`HB-02`、`HB-04`。
- **DT01-F01（P3）**：已随 `DT-01b`（`ecca9eb`）实施，工作包级独立审核覆盖。

### 3.4 验收缺口与当前阻塞

- **验收缺口**：打包应用 75 项未执行；36 项 MANUAL_UAT（含 V4 中文输入法）待 Owner 在真实 macOS 执行；任何 Daemon 能力在 DT-05 前一律记为 `NOT_VERIFIED`。
- **当前阻塞**：

| 阻塞 | 影响 | 解除条件 |
|---|---|---|
| Core HP-P1C（`a407069` / `dd0dbc8`）尚未完成独立验收 | `DT-04.0`–`DT-04c` 不得开始写代码 | Core HP-P1C 完成独立审核 PASS 产出干净精确 Commit SHA（**无需等待正式发版**，Q2 `A_WITH_REVISION`） |
| Core 尚未发布含 Host Contract 的正式 SemVer Tag（`CORE-REQ-01`） | `DT-08` 正式发版与 `go.mod` 升级 | Core 按 ADR-0026 发布正式版本（不阻塞 DT-01～DT-04 隔离开发联调） |
| `CORE-REQ-02` 写入待 Core 聊天线设计与实施（Q4 已立项） | `DT-03e` 编辑器可写与保存 | Core 完成 CAS + WriteLease 写入契约 + Owner 通过 V4 中文输入法验收 |
| `CORE-REQ-16a/b/c` 与 `CORE-REQ-18` 待 Core 聊天线排入 HP-P3（Q5 `A_SPLIT`） | `DT-02e` 真实 Token 窗口分段等、`DT-03a` 全文件 Monaco Diff | Core HP-P3 交付；就绪前 Desktop 保持诚实降级与轻量 Patch Review |

## 4. 推荐架构（定稿边界）

```text
页面（React）
  ├─ workbench/contributions/*   精简内置表：views / commands 元数据 / native-menu.json / status bar  (DT-01)
  ├─ ContributionBoundary        resetKeys + 异步错误出口 + 订阅与模型资源清理                          (DT-01d)
  ├─ 认知投影组件                 自适应统一认知条 + ContextInspector(含 experience) + 只读租约徽标     (DT-02)
  ├─ 编辑器与高亮分层             IDE 文本编辑器(Monaco) + Chat/Patch 高亮(Shiki) + xterm.js            (DT-03)
  │                              └─ 全文件 Monaco Diff 仅在 IDE 内等 CORE-REQ-18 就绪后接入
  └─ lib/bridge.ts               唯一调用入口；页面不知道 Embedded / Daemon
        │ Wails 绑定（App）       191 个方法；基线快照守护
        ▼
internal/backend.Runtime         今天：持有 *lcx.Engine / *lcx.RunSupervisor（M-01–M-15）
        │                         DT-04：接入经独立验收的 Core HP-P1C 精确 Commit（hostclient + Embedded）
        ▼                         DT-05：仅换 Daemon transport（UDS），legacy 直连零可达；fixtures 增 Daemon 列
Core Host Contract（Core 权威：DTO、错误码、能力、事件、权限）
```

不变原则：Core 是契约、权限、运行状态、凭证、插件启用的唯一权威（HP-23）；Desktop 不定义公共 DTO、不在前端判断权限、不直接读 Core 数据库、不静默剥离安全/调试约束、不在 Host 拒绝后回落直连 Runtime。

## 5. 详细产品设计摘要（定稿修订版）

- **DT-01（精简务实版）**：`DT-01a` 只合并 `command-titles.ts` 元数据表并保留 `useWorkspaceCommands.ts` 穷尽 `switch`；`DT-01b` 用含 `id/menu/command/accelerator/labels` 的 `native-menu.json` 统一两端，并分离校验完整 12 项与带快捷键 11 项（不给 `reset-layout` 强加快捷键）；取消/推迟无消费者的 Panels/SettingsPaneBody/Timeline 注册表；`DT-01d` 补齐 `resetKeys`/异步错误/清理；`DT-01e` IDE 状态栏对齐 Active Worktree Tether LSP 与独立光标微 Store。
- **DT-02（诚实认知工作台）**：删除伪造的 `usedBytes/hardBytes` 上下文 % 与不存在的美元花费；取消 40px 独立监控条，改用复用 `ThreadIntro`/`ThreadProgress`/`Focus Pulse` 的**状态自适应统一认知条**（IDE 340px `AgentPanel` 走 `@container` 单行芯片，且禁抢唯一 `StartHubEvents` 流）；`DT-02b` 重构 `ContextInspector` 呈现既有 `GetContextGraph` 的 `experience` 记忆节点、反例告警与新鲜度；落地 `HB-UNK-01`（未知状态独立分类、不进 `completed`/`idle`/`reviewReady`）；否决挂载 `EditingPanel`，改为只读文件租约与冲突徽标；上下文页改名“线程与文件”。
- **DT-03（分层复用与前置协作）**：对话代码块与三处 `ReviewDiffViewer` 统一以 **Shiki（`shiki/core` + JS 引擎）** 为首选候选，先过有限可行性门禁再接入并删除 `lib/syntax.ts`（守住 Agents 零 Monaco 的 C3 底线）；全文件 Monaco Diff 严格与轻量 Patch Review 分离，等待 `CORE-REQ-18`；提前在 Track A 交付基于只读 Monaco 选区的诚实 **`⌘L` 编辑器选区引用芯片**（不伪造 Core 引用身份，不塞入 `normalizeContextPaths`）。

## 6. Core 依赖与正式需求交接

完整台账见 [CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md)。核心交接（由 Core 聊天线负责设计与实施授权，Desktop 不改 Core）：

| 工作包 | Core 依赖 | 无依赖时 Desktop 做法 |
|---|---|---|
| DT-01（精简版） | 无（DT-06 部分等 HP-21 / `CORE-REQ-17`） | 全部可做 |
| DT-02 | Track B（`DT-02a/b/d` + `HB-UNK-01`）零新增 Core 依赖；`DT-02e` 等 `CORE-REQ-16a/b/c` | 不显示伪造上下文 % 与美元；展示真实请求/Token 与已有 `experience`/证据 |
| DT-03 | `DT-03b(Shiki)` 与 `⌘L` 选区引用零 Core 依赖；`DT-03a` Phase 2 等 `CORE-REQ-18`；`DT-03e` 等 `CORE-REQ-02` 写入；`DT-03f` 等 `CORE-REQ-06` / HP-17；`DT-03g` 多终端视图不阻塞（进程归属等 HP-16） | 保留轻量 Patch Review + Shiki、只读编辑器与诚实选区引用 |
| DT-04 | **Core HP-P1C 独立验收 PASS 精确 Commit SHA**（无需等正式发版）；D4-1 `config.debug` 过渡边界明确 | 未验收前不写 Adapter 代码；继续 `6180347` 基线与 fixtures 守护 |
| DT-05 | HP-P2 解除 HOLD 并独立验收（含 UDS、持久 receipt、客户端身份）；HP-P3（含 `ResolveThread`） | 不开始，一律标 `NOT_VERIFIED` |
| DT-06 | HP-21 schema、HP-P4 | 只展示 Core 已报告插件入口 |
| DT-08 | Core 正式 SemVer Tag 发布 + Owner 发布授权 | `go.mod` 维持 `v0.1.4`，不发布 |

## 7. 工作包、优先级与总体实施顺序

| 包 | 内容 | 优先级 | 可开始时机 | 对应旧 P |
|---|---|---|---|---|
| DT-00 | 基线同步、审核 Finding 收口、双轨计划与测试治理定稿 | P1 | **本轮完成**（Q3 清理单列治理任务） | — |
| DT-01 | 精简版 Extensible Workbench（`01a/b/d` + `01e` 状态栏） | P1 | **首批（Track A）** | P2 延续 |
| DT-02 | 修订版 Cognitive Workspace（`02a/b` + `HB-UNK-01` + `02d` + 只读 `02c`） | P1 | **首批（Track B，与 Track A 并行）** | P5 认知部分 |
| DT-03 | IDE 复用与补全（`03b Shiki` + `⌘L` 先行；`03a` 全文件 Diff / `03e` 写入等 Core） | P1（首批）/ P2（后续） | **`03b` 与 `⌘L` 归 Track A 立即做**；`03a/e/f` 等 Core | P4 |
| DT-04 | Host Embedded 迁移（`04.0` → `04a` → `04b` → `04c`） | P1（解阻后最高优） | **已实施至 HB-S08 消费者证据（2026-12-02，`feat/desktop-2.0-dt04-host-integration`，Core `9ccc2007`）**：18 个绑定 MIGRATED_HOST（`direct-allowlist.json`），冻结场景与 HP-P1C 消费者回归见 [DT04_IMPLEMENTATION_RECORD.md](host-integration/DT04_IMPLEMENTATION_RECORD.md) §4.17–§4.19；§4.14 之后的增量待独立审核；HB-S08 接受与 HP-P2 准入由 Owner / 规划者裁定 | 新增 |
| DT-05 | Daemon Client（`05a` → `05b` 含 `ResolveThread` → `05c` 含资源与 D4-1 debug） | P2 | Core HP-P2/P3/P4 各自独立验收并获授权后 | 新增 |
| DT-06 | Desktop 插件平台 | P3 | HP-21 schema 与 HP-P4 后 | 新增 |
| DT-07 | 产品精修、残账清理与集中验收（含 MANUAL_UAT 清单） | P2 | **Batch 1 已实施（2026-12-02，`e489578`–`a357cd6`）；Batch 2 已实施（2026-12-02，`b9c4eb1`）；均待独立审核**。剩余：`CP-F08` ②③、`CP-F12` ②（待设计决定）、MANUAL_UAT 清单 | P6 |
| DT-08 | 生产切换与正式发版 | P1（终点） | Core 正式发布 + Owner 授权 | P3 / P5 发布部分 |

## 8. 首批双轨实施顺序（摘要；完整计划见 [DT_FIRST_IMPLEMENTATION_PLAN.md](DT_FIRST_IMPLEMENTATION_PLAN.md)）

- **Track A（Workbench 核心收口 + Shiki + `⌘L`）**：
  1. `DT-01a`（精简：仅 `command-titles.ts` 命令元数据表）
  2. `DT-01b`（完整 `native-menu.json` + 修复 `DT01-F01` / `DT-DR-04`）
  3. `DT-01d`（加固 `ContributionBoundary`）
  4. `DT-03b`（Shiki 有限可行性门禁 → 达标后接入 Chat `CodeBlock` 与 `ReviewDiffViewer` 并删除 `lib/syntax.ts`）
  5. `⌘L` 只读编辑器选区引用芯片（不改 `contextPaths` 契约，不伪造引用身份）
  6. （衔接）`DT-01e`（Tether 对齐的 IDE 状态栏）
- **Track B（诚实 Cognitive Workspace）**：
  1. `HB-UNK-01`（`session-phase.ts` 独立中性 `unknown` 归类，排除出 `completed`/`idle`/`reviewReady`）
  2. `DT-02a`（状态自适应统一认知条，复用 `ThreadIntro`/`ThreadProgress`/`Focus Pulse`，IDE 窄 `AgentPanel` `@container` 适配，禁抢 `StartHubEvents`）
  3. `DT-02b`（重构 `ContextInspector` 挂载 `GetContextGraph`，呈现 `experience` 经验与反例、证据新鲜度与过期刷新）
  4. `DT-02d`（Agents 活动栏“上下文”页改名“线程与文件”）与 `DT-02c`（只读租约与冲突徽标，清理废弃 `EditingPanel`）

两条轨的文件所有权边界、共享文件（`app-copy.ts`、`App.tsx`、`WorkspaceView.tsx`、`types.ts`）修改顺序与合并纪律详见 [DT_FIRST_IMPLEMENTATION_PLAN.md](DT_FIRST_IMPLEMENTATION_PLAN.md) §3。

## 9. Desktop 风险驱动测试与验收治理（D-L0～D-L4）

> Core 的 `lc-testing` Skill 明确声明仅适用于 Core（*"Not for Desktop"*），本文以 **D-L0～D-L4** 正式取代此前对 `lc-testing` 的误引用。原则：**按风险选层、不逐微切片全量跑测与刷图、动态内容使用确定性夹具、既有 PASS 证据按影响范围继承、独立审核按工作包组织。**

| 层级 | 适用范围 | 必跑验证 | 明确免跑 | 独立审核与停止条件 |
|---|---|---|---|---|
| **D-L0 文档与治理** | 纯 Markdown 设计/台账/计划 | 链接、行号、Git 事实与编号一致性抽核 | Go、前端构建、Vitest、Playwright、打包 | 按设计包一次审核 |
| **D-L1 纯前端重构/纯逻辑** | `DT-01a(精简)`、`DT-01d`、`HB-UNK-01` 纯函数、只读状态模型 | `tsc --noEmit` + 定向 Vitest（含红/绿用例） | Go、`with-local-core.sh`、Playwright 视觉截图、打包探针 | **不逐微切片独审**；并入所属工作包（Track A / Track B）出口集中审核一次 |
| **D-L2 UI 交互与结构变更** | `DT-01b/e`、`DT-02a/b/c/d`、`DT-03b(Shiki)`、`⌘L` | `tsc --noEmit` + `vite build` + 定向 Vitest + 定向 Playwright **行为/布局几何断言**（冻结时钟与固定夹具，杜绝动态时间戳致抖）；仅结构变更里程碑截 1 组代表性双主题图；改动 Go 文件（如 `DT-01b` 的 `menu.go`）时补定向 `go test -run TestMenu .` | 全量 Playwright 套件；逐微切片反复刷图；无关 Go 包与全量 `TestHostBaseline*` | 按工作包合并独审；单一视觉问题严格执行 `LC-D20` **最多 3 次有效复现上限**，超限记为已知限制而非死循环 |
| **D-L3 真实 Core / Host / 权限 / 生命周期** | `DT-04a/b/c`、`DT-05a/b/c`、`DT-03e`、任何绑定/安全/资源所有权变更 | 经 `with-local-core.sh` 指向精确 Core Commit 的真实 Core Go fixtures（`TestHostBaseline*` + 定向 `-race` + 撤权/拒绝/竞态负例）+ 受影响打包 `scripts/ui-probe` 场景 | 绝不以 `visual/app-stub.ts` 或前端 mock 宣称真实 Core 集成通过；不重跑未触及旧模块的探针 | 按 Host 阶段里程碑（`DT-04a+b`、`DT-04c`、`DT-05a`）独立审核一次 |
| **D-L4 候选发布** | `DT-08` 正式切换与发版 | `scripts/release-check.sh --mode release` + 打包签名校验 + Owner MANUAL_UAT 清单一次走查 | — | 最终发布前单次完整独立验收 |

**既有 PASS 证据继承规则**：模块 1 外壳（`S0–S5/R3/S2-R`）、模块 2（`A2-1..A2-8`）、模块 3（`I3-T/I3-E1`）、模块 4（`D4-1/D4-2`）与 Host 基线（`5721539`）已通过的证据默认继承，仅当新改动触及其接口、样式 token 或共享状态时触发对应定向回归。Daemon 能力在 `DT-05` 前一律标 `NOT_VERIFIED`。

## 10. 风险与控制

| 风险 | 影响 | 处理 |
|---|---|---|
| Core HP-P1C 尚未独立验收 | 提前接入会返工或带入未闭合缺陷 | `DT-04.0` 硬门禁：仅在独立验收 PASS 的干净精确 Commit SHA 产出后启动 `DT-04a` |
| D4-1 `config.debug` 随 `DT-04c` 回归 | Agent 调试断点静默失效 | 明确保留受登记的 Embedded 过渡边界或延后整个带调试启动用例，绝不静默丢弃或失败回落 |
| Shiki 在 WKWebView/打包体积不达预期 | 影响 Agents 首屏或渲染流畅度 | `DT-03b` 先执行有限可行性验证门禁（实测 gzip 体积、冷启动 ms、零 Monaco/Worker），不提前宣称通过 |
| Track A 与 Track B 并行踩踏共享文件 | 合并冲突与状态回归 | 按 `DT_FIRST_IMPLEMENTATION_PLAN.md` §3 严格划分文件所有权与共享文件顺序合并 |
| 历史分支清理误毁审计链 | `REVIEW_LEDGER.md` 中 48 个审核 SHA 失效 | Q3 独立治理任务：`git bundle` 归档 + `SHA256SUMS` + 脏工作树与活动进程检查后再报 Owner 批复 |

## 11. 已裁决的 Owner / 总体规划者决策集（Q1–Q5）

全部 5 项决策已由总体规划者最终裁决（详见 [DESKTOP_DECISION_REGISTER.md](DESKTOP_DECISION_REGISTER.md) §4）：

1. **Q1**：采用修订后的 **Track A + Track B 双轨实施路线**（详见 §8 与 [DT_FIRST_IMPLEMENTATION_PLAN.md](DT_FIRST_IMPLEMENTATION_PLAN.md)）。
2. **Q2**：**`A_WITH_REVISION`**——正式 `go.mod` 维持 `v0.1.4`；HP-P1C 独立验收产出精确 Commit 后即可隔离开发联调，不等待正式发版。
3. **Q3**：**`A_WITH_ARCHIVE_AND_GUARDS`**——作为独立治理任务推进，先归档校验与排查脏工作树，不阻塞产品开发。
4. **Q4**：**`A`**——`CORE-REQ-02` 写入正式向 Core 立项（由 Core 聊天线负责后续设计与实施授权）。
5. **Q5**：**`A_SPLIT`**——`CORE-REQ-16` 拆分为 `16a/16b/16c` 纳入 HP-P3，并新增 `CORE-REQ-18`（原子双侧 Git Diff 内容对）。

## 12. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-12-01（初稿 `48a60a2`） | 建立：DT-00 至 DT-08 总路线，接替 `IMPLEMENTATION_ROADMAP.md` 作为当前路线 |
| 2026-12-01（Neon 审核后定稿） | 同步 Core HP-P1C 最新提交 `a407069`/`dd0dbc8`（干净树、未独审、HP-P2 HOLD）；吸纳 `DT-DR-01`–`06` 与 `DT-NEON-F01`–`10` 全部 16 项修订；确定 Q1–Q5 终局裁决、双轨实施顺序与 Desktop D-L0～D-L4 风险驱动测试治理 |
