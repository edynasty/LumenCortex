# LumenCortex Desktop 2.0

> 本目录是 Desktop 2.0 的**正式项目文档**：整体索引与进度、每个模块的设计 / 实现 / 验收记录、审核台账。聊天记录不是项目文档。
> 工作方式（Owner 决定）：**Design → Build → Verify** 的迭代。每个模块依次完成：调查 Devin 的对应交互 → 核对 LC 现有代码与能力 → 详细设计 → 明确 Core 接口与数据 → 实现真实功能 → 自动化测试 → 在打包后的应用里验收 → 按实际结果修订设计 → 更新文档 → 独立审核 → 提交。

## 0. 进度

状态位的含义见 §0.2。**任何一位不是 PASS 的模块都不算完成。** **当前总路线（2026-12-01 起）见 [DESKTOP_EXECUTION_ROADMAP.md](DESKTOP_EXECUTION_ROADMAP.md)（DT-00–DT-08）**；P1–P6 阶段记录见 [IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md)；逐条验收状态见 [ACCEPTANCE_MATRIX.md](ACCEPTANCE_MATRIX.md)。

| 模块 | 设计 | 实现 | 自动化测试 | 打包应用验收 | 文档 | 独立审核 | 文档 |
|---|---|---|---|---|---|---|---|
| 1 Application Shell | PASS（S0–S5、R1–R3、S2-R 已设计） | PASS（S0–S5、R1–R3、S2-R 已实现；已知未达标：IDE 终端打开时侧栏开合的帧预算，P3） | PASS（已实现部分） | PARTIAL（探针 `m1-s0` 26 / 26、`m1-s2` 8 / 8、`m1-s2r` 24 / 24、`m1-r3` 16 / 16、`m1-s3` 13 / 13、`m1-s4` 22 / 22（`M2-L12`：A2-1b 包上 5 次中 3 次失败，原因未定）、`m1-s5` 5 / 5；依赖 AppKit 的项为 OWNER_CHECK） | PASS（截至已实现部分） | PASS WITH FIXES（R3、M1S3、S2-R、S4、S5 审核的修复均由未参与修复的审核者 VERIFIED，2026-11-27 关闭，见[路线](IMPLEMENTATION_ROADMAP.md) §2.1） | [设计](module-1-shell/DESIGN.md) · [实现](module-1-shell/IMPLEMENTATION.md) · [验收](module-1-shell/ACCEPTANCE.md) |
| 2 Agents Workspace | DONE（设计 §11 切片 A2-1…A2-8、A2-1b） | DONE（A2-1…A2-6 经 Core v0.1.4；A2-7 时间线/Hub、A2-8 Notebook 经本地 Core `6180347`） | PASS（Vitest + Playwright） | PARTIAL（探针 `m2-a1`…`m2-a8` 已覆盖；9 项 OWNER_CHECK；`M2-L04`、`M2-L12` 开放） | PASS | A2-1…A2-8 均 PASSED WITH FIXES | [设计](module-2-agents/DESIGN.md) · [实现](module-2-agents/IMPLEMENTATION.md) · [验收](module-2-agents/ACCEPTANCE.md) · [能力](module-2-agents/CAPABILITY_INVENTORY.md) |
| 3 IDE Workspace | PARTIAL（Agent 面板 `LC-D12`、终端几何 `LC-D14`、只读编辑器 `LC-D16` 及 DT-03 复用方案已定稿） | PARTIAL（Agent 面板、终端几何、工作树系留 I3-T、只读编辑器 I3-E1 均已合入统一基线 `feat/desktop-2.0-host-baseline` `5721539`，仍经本地 Core `6180347`，**不可发布**，`LC-D15`） | PASS（已实现部分） | PARTIAL（探针 `m3-panel` 14/14、`m3-tether` 10/10、`m3-editor` 15/15、`m3-editor-memory` 5/5；6 项 OWNER_CHECK 含 V4 中文输入法） | PASS（截至已实现部分） | I3-T、I3-E1 均 PASSED WITH FIXES | [设计](module-3-ide/DESIGN.md) · [实现](module-3-ide/IMPLEMENTATION.md) · [验收](module-3-ide/ACCEPTANCE.md) · [复用方案](IDE_COMPONENT_REUSE_PLAN.md)；`CORE-REQ-02` 写入已于 Q4 正式向 Core 立项 |
| 4 Debugger | DONE（D4-1 Agent 执行调试、D4-2a–c 程序调试） | DONE（已在统一基线 `5721539` 实现，经本地 Core `6180347`；Host 迁移归 HP-P4） | PASS（含程序调试单测与 Playwright） | PARTIAL（已打包验证真实 `lldb-dap`；5 项 OWNER_CHECK；`M4-L17` 待独审） | PASS（截至已实现部分） | D4-1、D4-2a–c、D4-2 打包均 PASSED WITH FIXES | [设计](module-4-debug/DESIGN.md) · [实现](module-4-debug/IMPLEMENTATION.md) · [验收](module-4-debug/ACCEPTANCE.md) · [Host 迁移边界](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) §4 规则 2a；发布待 Core 发版与 HP-P4 |
| 5 Cognitive Workspace | **DESIGN_FINALIZED**（[COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md)，经 Neon 独审 `9a2ad98` 定稿） | PENDING（首批 Track B 零新增 Core 依赖可实施；`DT-02e` 等 `CORE-REQ-16a/b/c`） | — | — | PASS（设计已定稿） | 设计审核 PASS_WITH_REVISIONS → 16 项修订已收口 | [设计](COGNITIVE_WORKSPACE_DESIGN.md) · [首批双轨计划](DT_FIRST_IMPLEMENTATION_PLAN.md) |
| 6 Visual Polish | PENDING（归入 DT-07） | PENDING | — | — | — | — | 随模块对齐，集中收口于 DT-07（见 [DESKTOP_EXECUTION_ROADMAP.md](DESKTOP_EXECUTION_ROADMAP.md)） |

### 0.1 模块 1 的切片

| 切片 | 内容 | 状态 |
|---|---|---|
| S0 | Tab Manager、每 Tab 的导航历史、统一键位与命令、原生菜单、活动栏按钮、切换项目确认（原 "Phase 1"） | 已实现；探针 26 / 26 |
| S1 | 打包应用内的验收探针（验收基础设施）；R3 起可发送真实输入 | 已实现 |
| S2 | 设置作为 Tab；只读的快捷键列表 | 已实现；探针 8 / 8 |
| R1 / R2 | Owner 反馈：Tab 移入标题行、对话控件移到页面栏、圆角加大 | 已实现；几何由 R3 取代 |
| R3 | 标题行 40pt 与 28px 控件、Tab 几何、拖动保留区（`CARBON-F01`）、活动指示（`LC-D10`）、宽度优先级（`LC-D11`） | 已实现；探针 16 / 16；独立审核 PASS WITH FIXES |
| S3 | Agents / IDE 模式切换；Store v2；按模式的 Tab 集与布局；活动栏视图集；侧栏视图容器；面板宿主；Focus Pulse | 已实现；探针 13 / 13；独立审核 PASS WITH FIXES，修复已 VERIFIED（M1V-IR） |
| S2-R | 设置重构（注册表、搜索、草稿、作用域，`RC-CHG-05`）与智能体配置移出活动栏（`RC-DEL-03`） | 已实现；探针 24 / 24（23–24 为审核修复）；独立审核 PASS WITH FIXES，`S2R-IR-F01`–`F04` 已由 S4 审核者复核 VERIFIED |
| S4 | 命令面板提供者、`F6` 区域循环、布局重置、All Tabs 过滤与关闭锁宽（Tab 拖动已在 R3 完成） | 已实现；探针 14 / 14；独立审核 PASS WITH FIXES（`S4-IR-F01`、`F02` 待复核） |
| S5 | Shell 范围的动效逐项核对与 WKWebView 测帧 | 已实现；探针 5 / 5；IDE 终端打开时侧栏开合超出帧预算（P3）；未独立审核 |

### 0.2 状态位

| 状态位 | PASS 的条件 |
|---|---|
| 设计（DESIGN_COMPLETE） | 模块的 `DESIGN.md` 覆盖页面结构、组件、尺寸、视觉状态、交互、动效、Core 接口 / 事件 / 数据 / 持久化，且与实现一致 |
| 实现（IMPLEMENTATION_COMPLETE） | 设计范围内的功能全部是真实实现，没有占位或伪造的能力 |
| 自动化测试（AUTOMATED_TESTS_PASS） | 前端构建、Vitest、Go 测试、Playwright 视觉测试、打包构建全部通过，结果记录在 `IMPLEMENTATION.md` |
| 打包应用验收（PACKAGED_APP_VERIFIED） | 在打包后的应用（WKWebView + 真实 Go 适配层 + 真实 Core）里按 `ACCEPTANCE.md` 逐条执行并留有证据；自动化测试不能代替 |
| 文档（DOCUMENTATION_UPDATED） | 三份模块文档与本索引反映当前事实 |
| 独立审核（INDEPENDENT_REVIEW_PASSED） | 由未参与实现的审核者审核；其发现由发现者修复、由另一方复核关闭，记录在 [REVIEW_LEDGER.md](REVIEW_LEDGER.md) |

取值：`PASS`、`PARTIAL`（部分完成，文档里写明哪部分）、`PENDING`（未开始或进行中）、`BLOCKED`（写明被什么阻塞、由谁解除）。

### 0.3 文档地图

| 文档 | 内容 |
|---|---|
| [DESIGN_MASTER.md](DESIGN_MASTER.md) | 顶层设计：产品定义、原则、窗口结构、15 个页面的现状、LC 独有能力、视觉与动效摘要、架构边界 |
| [DESIGN_DECISIONS.md](DESIGN_DECISIONS.md) | Carbon 26 项建议与认知方向的逐项裁决；主设计师的决定 `LC-D01…` |
| [CARBON_INTEGRATION_RECORD.md](CARBON_INTEGRATION_RECORD.md) | Carbon 评审的来源、整合方式与客观 Finding；原文在 [reviews/carbon/](reviews/carbon/README.md) |
| [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md) | Token、组件状态、圆角、尺寸、主题 |
| [LC_DESKTOP_MOTION_SPEC.md](LC_DESKTOP_MOTION_SPEC.md) | 动效规格（即 Owner 要求的 MOTION_SPEC，持续更新，不另建） |
| [IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md) | 六个阶段的当前状态、下一步、阻塞与需要 Owner 决定的事 |
| [CHECKPOINT_2026-11-28.md](CHECKPOINT_2026-11-28.md) | Owner 暂停无界截图比较时的检查点：会话、分支与 HEAD、未提交内容、功能与测试状态、`LC-D20` 合规情况 |
| [FEATURE_TRACEABILITY_MATRIX.md](FEATURE_TRACEABILITY_MATRIX.md) | Owner 任务书 → 裁决 → 切片 → 实现 → 证据 |
| [ACCEPTANCE_MATRIX.md](ACCEPTANCE_MATRIX.md) | 145 条验收条目的状态快照；条目定义在 [LC_DESKTOP_ACCEPTANCE_CRITERIA.md](LC_DESKTOP_ACCEPTANCE_CRITERIA.md) |
| `module-N-*/DESIGN.md` | 该模块的设计：现状核对、Devin 对照、逐切片的详细设计、与基线规格不同之处及原因、修订记录 |
| `module-N-*/IMPLEMENTATION.md` | 变更文件、提交、测试结果、验证环境、已知问题、未完成项 |
| `module-N-*/ACCEPTANCE.md` | 验收条目、执行方式、每次执行的结果与证据 |
| [REVIEW_LEDGER.md](REVIEW_LEDGER.md) | 独立审核的发现台账（编号、严重度、发现者、修复提交、复核人、状态） |
| [design-lab/](design-lab/README.md)、`module-*/screenshots/` | 设计比较板（2 倍）与生产界面整窗截图（夹具数据，已标注） |
| [research/](research/DEVIN_AX_MEASUREMENTS.md) | Devin 本机的辅助功能读数（只读测量）与所用工具 |
| [verification/UI_PROBE.md](verification/UI_PROBE.md)、[verification/runs/](verification/runs/README.md) | 打包应用验收的方法、能证明什么、不能证明什么；保留在仓库里的运行报告 |
| [harness-integration/](harness-integration/) | 旧 Harness 集成分支的独立审计与整合计划 |
| [host-integration/](host-integration/BASELINE.md) | Stable Host Contract 迁移前的 Desktop 兼容基线、可执行行为 fixtures、Wails 绑定面基线与前端调用映射、Adapter 迁移清单（2026-12-01） |
| [DESKTOP_EXECUTION_ROADMAP.md](DESKTOP_EXECUTION_ROADMAP.md) | DT-00–DT-08 定稿总路线：基线、已完成能力、全部剩余事项、架构、双轨顺序、D-L0～D-L4 治理、风险与 Q1–Q5 终局裁决 |
| [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md)、[COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md)、[IDE_COMPONENT_REUSE_PLAN.md](IDE_COMPONENT_REUSE_PLAN.md) | DT-01（精简版）/ DT-02（诚实认知工作台）/ DT-03（Shiki + 两层 Diff + `⌘L`）的定稿详细设计 |
| [CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md)、[DESKTOP_DECISION_REGISTER.md](DESKTOP_DECISION_REGISTER.md)、[host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) | Core 需求总表（含 `16a/b/c` 与 `18`）、决策索引 `DT-D01`–`D14` 与 Q1–Q5 裁决、Host 迁移切片与安全边界 |
| [DT_DESIGN_REVISION_RECORD.md](DT_DESIGN_REVISION_RECORD.md)、[DT_FINDING_DISPOSITION.md](DT_FINDING_DISPOSITION.md)、[DT_FIRST_IMPLEMENTATION_PLAN.md](DT_FIRST_IMPLEMENTATION_PLAN.md) | 2026-12-01 审核后 16 项设计修订对照记录、16 项 Finding + `REC-01`–`07` 处置账本、Track A / Track B 首批双轨实施计划 |
| [reviews/neon-dt-roadmap/README.md](reviews/neon-dt-roadmap/README.md) | Gemini Neon 独立设计审核报告包（`9a2ad98`，`PASS_WITH_REVISIONS`） |
| [DT07_BATCH1_IMPLEMENTATION_RECORD.md](DT07_BATCH1_IMPLEMENTATION_RECORD.md)、[reviews/carbon-product/README.md](reviews/carbon-product/README.md) | DT-07 Batch 1 产品精修实施记录（`CP-F01`–`F04`、`F06`、`F07`、`F10`、`F11`；`CP-F05` 准入结论 BLOCKED_BY_CORE）与其来源 Carbon 产品体验审核 |
| [DT07_BATCH2_IMPLEMENTATION_RECORD.md](DT07_BATCH2_IMPLEMENTATION_RECORD.md) | DT-07 Batch 2 产品精修实施记录（`CP-F08`/`F09`/`F12`、`INN-01`/`02`/`04`/`05`；明确未做项与独立审核交接） |
| 下文 §1–§8 及同目录的 13 份 `DEVIN_*` / `LC_DESKTOP_*` 文档 | 2026-11-24 的调研、审计与**基线规格**。模块设计以它为起点；二者不一致时，以模块的 `DESIGN.md`（更晚、且经过实现校验）为准，并在其中写明差异 |

### 0.4 提交与治理

- **唯一生产开发基线**：`feat/desktop-2.0-host-baseline` @ `5721539c755472fe6af64b59bb743c345a40cc4e`（已推送 `origin`）；历史分支 `feat/desktop-2.0-workbench`、`-harness`、`-harness-views`、`-ide-editor` 全部冻结为基线祖先（`DT-D01`）。当前设计定稿分支：`review/desktop-2.0-dt-roadmap-neon`（仅含文档提交）。
- **版本与发布守卫**：不合入 `main`、不改动 Core、不升 `go.mod`（维持 `v0.1.4`）、不建 Tag / Release，直到满足对应准入并获 Owner 明确授权；获准提交的分支按工作区规则及时推送对应远端分支。
- **测试与审核治理**：采用 Desktop 专属 **D-L0～D-L4** 风险驱动测试矩阵（[DESKTOP_EXECUTION_ROADMAP.md](DESKTOP_EXECUTION_ROADMAP.md) §9），按工作包组织独立审核；审核遵循工作区 `AGENTS.md` 原则“谁发现谁修复”，设计定稿绝不等同于代码缺陷已关闭。

---

以下 §1–§8 是 2026-11-24 调研与审计阶段的记录，保留原样。

## 1. 任务与边界

| 项 | 内容 |
|---|---|
| 任务 | 主审计 Agent：Devin 实际产品调查 + LC 代码核实 + 原设计 21 项评审 + 修订后的详细设计 |
| 执行日期 | 2026-11-24 |
| 实际执行模型 | Devin CLI，模型路由显示为 **Fusion（Claude Fable 5.2 Max + Claude Haiku 5.5 Medium）**。原计划写的是 "Opus 5.5"；本报告不声称由 Opus 执行 |
| 不在本轮范围 | 独立 UX 审核（`DESKTOP_UX_INDEPENDENT_REVIEW.md`，由第二个 Agent 另行完成）、最终架构复核（第三个 Agent）。Owner 随后指示设计完成后直接实现，因此这两步尚未进行；它们的结论可能要求修订本目录与已实现的 Phase 1 |
| 原始需求存档 | 本会话的用户消息全文；评审所指的"原设计"章节号（§1–§18、一–十）均指该消息 |

## 2. 基线（所有 `文件:行号` 引用都以此为准）

| 仓库 | 分支 / HEAD | 工作区状态 |
|---|---|---|
| LumenCortex-Desktop | `main` @ `4a6c2f3ebae95f7832f32f2bcac3471047fae508`（领先 `origin/main` 1 个提交） | 既有未提交改动：`AGENTS.md`、`README.md`、`docs/architecture.md`（修改）、构建产物目录下的占位文件（删除），以及若干未跟踪文件。**`frontend/src` 与全部 `*.go` 与 HEAD 一致**，因此源码行号可复现 |
| LumenCortex-Core（HEAD） | `main` @ `ef10ca7c8e8031e75fdf27f449924b8254f0e2bb` | 仅 `AGENTS.md` 有改动。**审计期间 Core `main` 前进了 9 个提交到 `b21049c`（均为文档合并）**；本目录的 `core@HEAD` 一律指 `ef10ca7`，可用 `git show ef10ca7:<路径>` 复现 |
| LumenCortex-Core（Desktop 钉住版本） | tag `v0.1.4` = `42ee23424f8cfd3bfdcee4b1c9270bcb9bac6dba` | `go.mod:7` `github.com/edynasty/LumenCortex v0.1.4`，无 `replace`、无 `go.work` |
| LumenCortex-Desktop（未合入的集成分支） | `integ/harness-final-desktop-20261111` @ `27880d8` | 领先 `main` 42 个提交，未合入、未发布；已桥接多项 Core HEAD 能力。本目录**没有**审计它的代码，只记录其存在与范围（`CS-25`） |
| Devin Desktop（本机） | `/Applications/Devin.app` 3.14.30833（`product.json` 日期 2026-11-20） | 仅被动观察，未发送任何输入 |

引用写法约定：

- Desktop 仓库内路径直接写相对路径，例如 `frontend/src/components/app-shell/AppShell.tsx:25-30`。
- Core 写 `core@HEAD:路径:行` 或 `core@v0.1.4:路径:行`。**两者差 470 个提交，能力差异极大，任何结论都必须注明版本。**
- Devin 官方资料写 `[CL vX.Y.Z]`（官方 Changelog 对应版本条目）或 `[DOC 页面名]`（`docs.devin.ai/desktop/...`）。

## 3. 证据等级

| 标记 | 含义 |
|---|---|
| **[FACT]** | 可复现的事实：源码行、命令输出、官方文档/官方 Changelog 原文 |
| **[OBS]** | 本机 GUI 的实际观察（本轮只有被动截图与帧差，无交互操作） |
| **[INF]** | 由事实推出的推断，写明前提 |
| **[REC]** | 建议，不是事实 |
| **BLOCKED** | 无法在本轮核实，写明阻塞原因与解除条件 |
| **UNKNOWN** | 证据不足，不作判断 |

评审裁决：`ACCEPT` / `ACCEPT_WITH_CHANGE` / `REJECT` / `NEEDS_EXPERIMENT` / `UNKNOWN`。

## 4. 文档索引与阅读顺序

| # | 文档 | 回答什么 |
|---|---|---|
| 1 | [DEVIN_PRODUCT_RESEARCH.md](DEVIN_PRODUCT_RESEARCH.md) | Devin 的产品结构、官方证实的能力、原设计中 Devin 事实的逐条核对 |
| 2 | [DEVIN_INTERACTION_AUDIT.md](DEVIN_INTERACTION_AUDIT.md) | 26 个调查步骤的逐项记录（官方 / 观察 / BLOCKED） |
| 3 | [DEVIN_VISUAL_AND_MOTION_AUDIT.md](DEVIN_VISUAL_AND_MOTION_AUDIT.md) | 视觉结构与动效的可验证部分 |
| 4 | [LC_DESKTOP_CURRENT_STATE_AUDIT.md](LC_DESKTOP_CURRENT_STATE_AUDIT.md) | LC Desktop 与 Core 的真实实现，15 项重点核查 |
| 5 | [LC_DESKTOP_FEATURE_GAP_MATRIX.md](LC_DESKTOP_FEATURE_GAP_MATRIX.md) | 原设计每项能力 × Desktop 现状 × Core v0.1.4 × Core HEAD × 差距 |
| 6 | [LC_DESKTOP_DESIGN_REVIEW.md](LC_DESKTOP_DESIGN_REVIEW.md) | 21 项裁决、五组挑战问题、设计补充 |
| 7 | [LC_DESKTOP_ARCHITECTURE_REVISIONS.md](LC_DESKTOP_ARCHITECTURE_REVISIONS.md) | 修订后的技术架构、事件模型、文件同步、编辑器选型、数据结构、API 对照 |
| 8 | [LC_DESKTOP_DETAILED_INTERACTION_SPEC.md](LC_DESKTOP_DETAILED_INTERACTION_SPEC.md) | 页面 IA、组件树、状态机、Tab 生命周期、快捷键、各状态、响应式 |
| 9 | [LC_DESKTOP_MOTION_SPEC.md](LC_DESKTOP_MOTION_SPEC.md) | 动效 Token、逐场景参数、实现规则、验收方法 |
| 10 | [LC_DESKTOP_IMPLEMENTATION_PLAN.md](LC_DESKTOP_IMPLEMENTATION_PLAN.md) | 分阶段实施、依赖、涉及文件、每阶段门禁 |
| 11 | [LC_DESKTOP_ACCEPTANCE_CRITERIA.md](LC_DESKTOP_ACCEPTANCE_CRITERIA.md) | 视觉 / 交互 / 真实业务三层验收与 20 个场景脚本 |
| 12 | [LC_DESKTOP_OPEN_DECISIONS.md](LC_DESKTOP_OPEN_DECISIONS.md) | 需要 Owner 决策的事项、选项、后果、建议 |

统一编号：`CS-`（现状核查项）、`G-`（差距）、`DR-`（设计评审裁决）、`AR-`（架构修订）、`CORE-REQ-`（需要 Core 提供的能力）、`ADP-`（Desktop 适配层工作）、`EXP-`（实验）、`OD-`（Owner 决策）、`AC-`（验收条目）。

## 5. 与仓库既有规范文档的关系

Desktop 仓库已有一套生效中的规范：`docs/design-system.md`、`docs/motion-design.md`、`docs/interaction-spec.md`、`docs/information-architecture.md`、`docs/frontend-architecture.md`、`docs/screen-specs.md`、`docs/product-requirements.md`、`docs/ui-product-blueprint.md`。

- 本目录**不替换**这些文档；在 Owner 冻结之前，它们仍是当前产品的契约。
- 原设计与既有规范存在多处直接冲突（见 [LC_DESKTOP_DESIGN_REVIEW.md](LC_DESKTOP_DESIGN_REVIEW.md) §2"与既有规范的冲突清单"）。每一处都需要 Owner 明确选择"修订既有规范"或"修订 2.0 设计"，见 `OD-14`。
- 冻结后的同步方式：在 Phase 1 的第一个提交里把被取代的章节改写并指向本目录，避免出现两套并存的事实来源。

## 6. 本轮实际执行的检查

| 检查 | 结果 |
|---|---|
| `EXP-1`：以临时 `GOWORK`（位于 `/tmp`，不触碰两个仓库）用 Core HEAD 编译 Desktop 的 `./internal/backend` | **失败，1 个编译错误**：`internal/backend/lsp.go:40:9`，`engine.LSPStatus` 在 HEAD 返回 `[]runtime.LSPServerStatus`。说明升级钉住版本不是源码兼容的 |
| `EXP-2`：Devin 窗口被动截图 1 帧 + 连续 14 帧帧差 | 取得 Agents 视图的区域结构与"运行中"指示的循环动画证据；截图保存在 `/tmp`，未入库 |
| 两个 Core 版本的公开 `Engine` 方法集合比对 | v0.1.4：90 个；HEAD：242 个；删除 0 个，新增 152 个 |
| Devin 官方文档 22 页与官方 Changelog 全文下载后按主题检索 | 见研究文档的引用 |
| 文档内 `文件:行号` 引用与 Mermaid 语法的机械核对 | 见 §8 |
| 实施前的基线健康检查（Desktop `main` @ `4a6c2f3`，未改动任何代码） | `npm run build` 通过；`npm run test` 76 个文件 / 411 个测试全部通过；`go build ./...`、`go vet ./...` 通过；`go test -count=1 ./...` 2 个包通过；`npm run visual:test` 97 个中 95 个通过，2 个失败（`visual-tests/app.spec.ts:199` 终端停靠区拖动、`visual-tests/app.spec.ts:1068` 命令面板关闭），这两个单独重跑通过——**基线上就存在的、与顺序或时序有关的不稳定测试**，不是本次改动引入 |

**设计阶段没有执行的检查**：任何 Devin GUI 交互操作、任何运行时行为验证、Wails 打包构建。实施阶段的检查见 §11。

## 7. 限制与未核实事项

1. **Devin GUI 交互调查为 BLOCKED。** 本机唯一的 Devin 实例正承载 Owner 的在线会话（包含执行本任务的会话），且当前进程链没有 macOS 辅助功能权限（`AXIsProcessTrusted=false`），无法也不应注入点击与按键。26 个调查步骤中凡需要操作的，都以官方文档为依据并标注 BLOCKED，解除条件见 `OD-16`。
2. **Devin 的动效时长、缓动曲线、精确像素尺寸没有任何官方公开数据。** 本目录的动效参数全部是 LC 自己的设计值，不是"Devin 的数值"。
3. **Core HEAD 的行为兼容性未验证**，只验证了一次编译。
4. 所有"现有代码在运行时会怎样"的陈述都来自阅读源码，未在运行的应用中复现；涉及此类陈述处均已注明。
5. 第三方站点（devincentral、apidog、producthunt 等）未被用作产品事实来源。
6. **未合入的集成分支没有被审计**（`CS-25`）。现状审计、差距矩阵中"Desktop 未桥接"的陈述都针对 `main`。
7. **独立 UX 审核与最终架构复核没有进行**（原计划的第 2、4 步）。本目录的结论只经过作者自己的核对与机械检查。

## 8. 机械核对记录

脚本保存在仓库之外（`/tmp/lc-redesign/verify/`，不入库）：`check_docs.py` 检查引用与交叉引用，`check_mermaid.mjs` 用 mermaid 12.3.0 解析每个图。最后一次运行（全部 13 个文档）的结果：

| 检查 | 结果 |
|---|---|
| `路径:行号` 引用（含 `core@HEAD`、`core@v0.1.4`、省略文件名的续写） | 204 处，全部解析到存在的文件且行号在范围内。`core@HEAD` 按基线提交 `ef10ca7` 读取 |
| 不带行号的路径引用 | 167 处：142 处存在；24 处是规格中**提议新建**的模块（预期不存在）；1 处是本文对一个已删除占位文件的描述（已改写） |
| Mermaid 图 | 10 个，全部解析通过 |
| 文档间链接 | 51 处，全部指向存在的文件 |
| 编号（`CS-` `G-` `DR-` `AR-` `CORE-REQ-` `ADP-` `EXP-` `OD-` `AC-` `C-`） | 定义 375 个；被引用但未定义的 0 个；重复定义 0 个 |
| `交互规格 §N` 引用 | 49 处，全部对应到存在的章节 |

第一次运行发现 9 处问题（Core 路径漏写 `core@HEAD:` 前缀 8 处、对已删除文件的引用 1 处），均已修正。**机械核对只证明引用存在、行号在范围内，不证明引用的内容支持所在的论述**；后者由作者在撰写时逐条阅读源码保证，没有第二人复核。

`CS-25` 加入之后未重新运行脚本；它引用的路径位于另一条分支上，文中已注明。

## 9–11. 提交状态、后续步骤、实施记录

已移入各模块的文档：模块 1 见 [module-1-shell/IMPLEMENTATION.md](module-1-shell/IMPLEMENTATION.md) 与 [module-1-shell/ACCEPTANCE.md](module-1-shell/ACCEPTANCE.md)；整体进度见本文 §0。
