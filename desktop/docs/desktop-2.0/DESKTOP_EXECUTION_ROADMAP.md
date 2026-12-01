# LumenCortex Desktop 2.0 执行路线（DT-00 – DT-08）

> 状态：**DESIGN_COMPLETE / OWNER_DECISION_PENDING**（2026-12-01）。本轮只做调查、设计与文档；未改生产代码、未改 Core、未合入 `main`、未建 Tag 或 Release。
>
> 本文是 Desktop 2.0 的**总路线**，接替 [IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md)（P1–P6，2026-11-28 快照，保留为历史；P 编号与 DT 编号的对照见 §7）。各工作包的详细设计在下列专项文档，本文只给结论、顺序、门禁与需要 Owner 决定的事。

| 专项文档 | 工作包 |
|---|---|
| [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) | DT-01 Extensible Workbench；DT-06 的 Desktop 侧接缝 |
| [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) | DT-02 Cognitive Workspace |
| [IDE_COMPONENT_REUSE_PLAN.md](IDE_COMPONENT_REUSE_PLAN.md) | DT-03 IDE 复用与产品补全 |
| [host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) | DT-04 Embedded 迁移；DT-05 Daemon Client；DT-08 切换 |
| [CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md) | 全部 Core 依赖（`CORE-REQ-01`–`17`） |
| [DESKTOP_DECISION_REGISTER.md](DESKTOP_DECISION_REGISTER.md) | 决策索引、`DT-D01`–`08`、Owner 最小决策集、Git 事实 |
| [host-integration/BASELINE.md](host-integration/BASELINE.md)、[ADAPTER_MIGRATION.md](host-integration/ADAPTER_MIGRATION.md) | 兼容性基线与行为 fixtures（已交付，`5721539`） |

## 1. 当前源码与 Git 基线

| 项 | 值 |
|---|---|
| Desktop 开发基线 | `feat/desktop-2.0-host-baseline` @ `5721539c755472fe6af64b59bb743c345a40cc4e`，tree `cff03ffb6b4250b770c650a7572b9b1cba37fc40`，已推送 `origin`，跟踪一致 |
| 本文分支 | `docs/desktop-2.0-dt-roadmap`（工作树 `wt/desktop-2.0-dt-roadmap`），自 `5721539` 分出，只含文档提交 |
| 历史开发线 | `feat/desktop-2.0-workbench`（`06e59fc`）、`-harness`（`86ef5c3`）、`-harness-views`（`1d0f995`）、`-ide-editor`（`712c8f5`）都是基线的祖先，0 个独有提交（`DT-D01`：冻结） |
| Desktop `main` | 本地 `4a6c2f3`（有 `AGENTS.md`、`README.md`、`docs/architecture.md` 的用户修改，不触碰）；`origin/main` `65b0281` |
| Core pin | `go.mod` 仍为 `v0.1.4`；A2-7、A2-8、D4、I3-E1 的开发与验收经 `scripts/with-local-core.sh` 对 `feat/core-req-02-host-file-read` `6180347`（`LC-D15`，不可发布） |
| Core RC3 | `main` = `d0e631d`；同一 Desktop 源码换到 RC3 时绑定基线有 15 处差异，记为 `HB-RC3-01`–`05`（BASELINE.md §5） |
| Core Host Contract v1 | `feat/core-host-contract-v1`：`65ad445`（冻结契约 + client）、`6a826de`（Embedded adapter，tree `cdfd4574…`）、`e1b169e`（ADR-0026 + HP-P1 证据）；状态 `HOST_CONTRACT_V1_READY_FOR_INDEPENDENT_REVIEW`，**未合入 Core main、未发布**；v1 含 25 个方法 |
| Core 补充设计 | `docs/core-host-desktop-baseline-20261201`（工作树 `wt/core-host-desktop-baseline-design`，**未提交**，`SHA256SUMS` 18/18 一致）：Desktop 191 绑定的逐项覆盖矩阵 |
| 分支与工作树规模 | 本地 56 个分支、52 个工作树、远端 4 个分支；16 个工作树有未提交内容（多为 Wails 生成物）；清理方案见 DECISION_REGISTER §5 与 Q3 |

## 2. 已完成的产品能力（以已有验收文档为准）

| 模块 | 内容 | 状态 |
|---|---|---|
| 1 外壳 | 原生紧凑标题行、Agents / IDE 模式开关与 `⌃⌘1/2`、Tab 与拖动、All Tabs、活动栏、侧栏 / 面板宿主、命令面板、设置（双宿主、草稿、搜索、作用域）、动效与 Reduce Motion、布局持久化 v2、Focus Pulse 基础设施 | 实现、自动化、打包应用验证、独立审核通过；16 项 MANUAL_UAT（AppKit、输入法、VoiceOver） |
| 2 Agents | 输入优先首页、全部会话（列表 / 看板 / 多选批量）、需要你收件箱与就地审批、会话页、交付清单（A2-5）、Inspector 主体与钉住、状态词汇（A2-6）、时间线 + Agent Hub（A2-7）、Notebook（A2-8） | A2-1–A2-6 基于 `v0.1.4`；A2-7 / A2-8 基于本地 Core；均 PASSED WITH FIXES；9 项 MANUAL_UAT |
| 3 IDE | 右侧常驻 Agent 面板（`LC-D12`）、终端几何（`LC-D14`）、工作树系留（I3-T）、只读 VS Code 编辑器（I3-E1） | 部分；`AC-I-01`–`24` 待编辑能力；6 项 MANUAL_UAT |
| 4 调试 | Agent 执行调试（D4-1，时间线内）、程序调试 Run and Debug（D4-2a–c，真实 `lldb-dap`） | 实现并打包验证（本地 Core）；5 项 MANUAL_UAT |
| Host 基线 | 191 个绑定的基线快照、前端调用映射、Go 行为 fixtures（WS / SES / APR / PERM / TAB / LIFE）、Playwright 资源生命周期步骤、`HB-RC3-01`–`05`，审核发现 `HBR-01`–`10` 已修复并独立验证 | `DESKTOP_HOST_INTEGRATION_BASELINE_READY`（`5721539`） |
| 工作台视图表 | Agents 4 页 + IDE 4 视图单一声明点 `workbench/contributions/views.ts`（`0eb6eed`） | 已实现 |

验收矩阵（`ACCEPTANCE_MATRIX.md`）：155 项中 57 项打包应用 PASS、10 项仅自动化 PASS、12 项部分、1 项仅 OWNER_CHECK、**75 项未执行**（多数属模块 3 编辑与模块 5 / 6）。

## 3. 剩余事项（全部）

### 3.1 产品功能

| 来源 | 剩余 | 归入 |
|---|---|---|
| 模块 2 | 运行中回复逐段出现（`M2-L18`） | Core（`CORE-REQ-13`），Desktop 无独立工作 |
| 模块 3 | 编辑与保存、差异编辑器（I3-E2）、状态栏、多终端、编辑器内诊断、`⌘L` 引用选区、变更摘要条、Search / Git 扩展 | DT-03、DT-01e；部分等 `CORE-REQ-02` 写入 / `04` / `05` / `06` |
| 模块 5 | Cognitive Overview、上下文与预算、证据、记忆引用、验证结论、恢复判断 | DT-02；部分等 `CORE-REQ-16` |
| 模块 6 | 全局视觉一致性、动效、快捷键、响应式、无障碍、性能、真实 macOS 验收 | DT-07 |
| 扩展性 | 命令 / 菜单 / 设置分页 / 面板 / 状态栏 / 时间线渲染的声明表；局部错误隔离 | DT-01 |
| 插件 | 声明式贡献渲染 | DT-06，等 HP-21 schema |

### 3.2 未挂载的 Harness 面板

| 部件 | 去向 |
|---|---|
| `ContextEvidencePanel` | DT-02b：Inspector "上下文"页 |
| `EditingPanel` | DT-02c：Inspector "文件"页 |
| `KernelPanel` | **保持不挂载**（`module-2-agents/DESIGN.md` §15.5：同一内核的第二个运行入口）；预算显示并入 `ResourceInspector`（DT-02 后续，非必须） |
| `ResourceInspector`、`ExecutionNotebookWorkspace`、`AgentHubPanel` | 已挂载 |
| `RuntimeInspectorWorkspace`、`AgentDebuggerControls`、`ProgramDebugPanel` | 已删除，由 A2-7 / D4-1 / D4-2 取代 |

### 3.3 未关闭的 Finding（来自 `REVIEW_LEDGER.md`）

- **OPEN**：`M2-L04`、`M2-L12`（`m1-s4` 打包探针间歇失败，疑似输入法浮窗）→ DT-07 先复现；`M2-L18`（Core）；`M2-L19`（验收矩阵计数未更新）→ DT-07 文档项；`M4-L17` 待独立审核 → DT-07 第一项。
- **DEFERRED（P3，逐项有分数与触发条件）**：`S2R-IR-O01`、`S4-IR-O02`（需 Owner）、`S5-IR-O09`、`M2A1-IR-O04/O08`、`M2A3-IR-O02/O04`、`M2A4-IR-O01/O03/O04`、`M2A5-IR-O03/O04`、`M2A6-IR-O04/O07`、`R3-IR-O2–O9`。DT-07 按分数处理，不阻塞 DT-01–DT-03。
- **Core 依赖**：`M2A5-IR-O02`、`HB08-IR-O01/O02`、`HB-02`（哨兵错误 → Host 错误码后消失）、`HB-04`（P3 性能）。
- **本轮新发现**：`DT01-F01`（P3，原生菜单测试清单手抄）→ DT-01b。
- **文档不一致**：`README.md` 模块 4 状态仍写 PENDING；`README.md` §0.4 仍写分支 `feat/desktop-2.0-workbench` 与"不推送"——本轮在 README 加入指向本文的说明，原表在 DT-07 文档整理时更新。

### 3.4 验收缺口

- 打包应用：75 项未执行；模块 1 探针步骤 P1–P5、P7 待执行；`AC-M-04`（28–32 ms p95，未达）。
- MANUAL_UAT：36 项（16 + 9 + 6 + 5），全部需要 Owner 在真实 macOS 上执行；DT-07 汇总成一张逐项清单。
- 真实 Core 集成：Host 基线 fixtures 只在 Embedded + 真实 Engine 下成立；任何 Daemon 能力**未验证**，不计为通过。

### 3.5 当前阻塞

| 阻塞 | 影响 | 解除 |
|---|---|---|
| Core 未发布含新能力的版本（`CORE-REQ-01` / `OD-01`） | Desktop 无法发布；A2-7 / A2-8 / D4 / I3-E1 只能在不可发布分支 | Core 按 ADR-0026 发布 |
| Host Contract v1 未独立审核、未合入 Core main；两份 Core 文档对 v1 范围有 4 处冲突 | DT-04 不能开始实现 | Core 消除冲突并合入（HOST_MIGRATION_DEPENDENCY_MATRIX §3） |
| `CORE-REQ-02` 写入未授权 | IDE 编辑 | Owner（Q4） |
| `CORE-REQ-16` 未进入 Core 范围 | 预算分段、记忆引用 | Owner / Core（Q5） |

## 4. 推荐架构（不变的部分与本轮的补充）

```text
页面（React）
  ├─ workbench/contributions/*   声明表：views / commands / menus / settings / panels / status / timeline   (DT-01)
  ├─ 认知投影组件                 只读、能力驱动、未知可见                                                 (DT-02)
  ├─ VS Code 编辑器与差异部件 + xterm.js                                                                   (DT-03)
  └─ lib/bridge.ts               唯一调用入口；页面不知道 Embedded / Daemon
        │ Wails 绑定（App）       191 个方法；基线快照守护
        ▼
internal/backend.Runtime         今天：持有 *lcx.Engine / *lcx.RunSupervisor（M-01–M-15）
        │                         DT-04：换成 Core 的 hostclient + Embedded transport；绑定与页面先不动
        ▼                         DT-05：同一 hostclient 换成 Daemon transport（UDS），fixtures 增一列
Core Host Contract（Core 权威：DTO、错误码、能力、事件、权限）
```

不变：Core 是契约、权限、运行状态、凭证、插件启用的唯一权威；Desktop 不定义公共 DTO、不在前端判断权限、不直接读 Core 数据库、不为适配改 Core（HP-23、BASELINE §1）。Desktop 自有：窗口、菜单、原生对话框、标题栏、布局与展示偏好、可信渲染器。

## 5. 详细产品设计（摘要；全文见专项文档）

- **DT-01**：十个贡献点的统一字段（`id`、`source`、`modes`、`scope`、`when`、`requires`、`order`、`component`），每个贡献点一张表；命令从三处 `switch` 收为一张表；原生菜单 Go / TS 共读一份 JSON；新增 IDE 状态栏（4 项，全部有真实数据源）；`ContributionBoundary` 局部错误隔离；已打开内容的贡献消失时原地显示"不可用"而不清布局。
- **DT-02**：会话标题下一行 Overview（状态、正在、需要你、上下文、检查、花费；实际 / 估算 / 未知分开）；Inspector "窗口"→"上下文"（预算 + 来源，挂载 `ContextEvidencePanel`），"检查"→"证据"，"文件"页挂载 `EditingPanel`，页 ID 不变；上下文页改称"线程与文件"消除同名混淆；十种状态的统一表现。
- **DT-03**：VS Code 差异编辑器替换 LC 自写差异与 72 行着色器；对话代码块用 `colorize`；Explorer / Search / SCM 保持 LC 视图只做精修；编辑与保存、诊断、多终端等 Core。

## 6. Core 依赖与正式需求

全部见 [CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md)。与本路线直接相关：

| 工作包 | 依赖 | 无依赖时 Desktop 的做法 |
|---|---|---|
| DT-01 | 无（DT-06 部分等 HP-21 / `CORE-REQ-17`） | 全部可做 |
| DT-02 | a–d 无；e 等 `CORE-REQ-16`、`VerifyDelivery`、HP-P3 | 显示"不支持" |
| DT-03 | a–d 无；e 等 `CORE-REQ-02` 写入；f 等 `CORE-REQ-06` / HP-17；g 等 HP-16 | 保持只读、无诊断、单终端 |
| DT-04 | Host v1 合入 Core main + 冲突消除 + 可钉住版本 | 继续 Embedded 现状，fixtures 守护 |
| DT-05 | HP-P2 Daemon、UDS 传输、客户端身份（HP-13） | 不开始 |
| DT-06 | HP-21 schema、HP-P4 | 只显示 Core 报告的插件入口 |
| DT-08 | Core 发布 + Desktop 发布授权 | 不发布 |

## 7. 工作包与优先级

| 包 | 内容 | 优先级 | 可开始 | 对应旧 P |
|---|---|---|---|---|
| DT-00 | 开发基线与治理整合：本文与六份专项文档；分支清理方案（只提出） | P1 | **本轮完成** | — |
| DT-01 | Extensible Workbench | P1 | 立即 | P2 延续 |
| DT-02 | Cognitive Workspace | P1 | 立即（a–d） | P5 认知部分 |
| DT-03 | IDE 复用与补全 | P2 | 立即（a–d） | P4 |
| DT-04 | Host Embedded 迁移 | P1（解除阻塞后） | Core 条件满足后 | 新增 |
| DT-05 | Daemon Client | P2 | HP-P2 后 | 新增 |
| DT-06 | Desktop 插件平台 | P3 | HP-21 schema 后 | 新增 |
| DT-07 | 产品精修与验收 | P2（持续） | 立即（Finding 与清单），全局精修在 DT-01–03 之后 | P6 |
| DT-08 | 生产切换 | P1（终点） | Core 发布 + Owner 授权 | P3 / P5 的发布部分 |

## 8. 实施切片（推荐顺序）

| 序 | 切片 | 依赖 | 规模 | 退出条件 |
|---|---|---|---|---|
| 1 | DT-01a 命令表 + DT-01b 菜单单一数据源（修 `DT01-F01`） | 无 | 小 | 命令只在一处声明；菜单只在一处声明；行为与截图不变 |
| 2 | DT-02a Cognitive Overview | 无 | 中 | §6 状态矩阵测试；两套主题 × 三宽度截图；打包截图 |
| 3 | DT-02b "上下文"页 + 挂载 `ContextEvidencePanel` | 本地 Core | 中 | 能力缺失显示"不支持"；真实 Engine 下有数据 |
| 4 | DT-03a VS Code 差异编辑器 | 无 | 中 | 三处调用方换完；C2 内存上限；`ReviewDiffViewer` 删除 |
| 5 | DT-03b `colorize` 替换 `lib/syntax.ts` | 4 | 小 | Agents 首屏不含 Monaco |
| 6 | DT-01d `ContributionBoundary` | 无 | 小 | 单视图崩溃不影响其余区域 |
| 7 | DT-01c 设置分页与面板表；DT-01e IDE 状态栏 | 1 | 中 | 状态栏 4 项都有数据源 |
| 8 | DT-02c / DT-02d | 3 | 小 | — |
| 9 | DT-01f 时间线渲染表 | 无 | 小 | 行为不变 |
| 10 | DT-07 第一批：`M4-L17` 复审、`M2-L04` / `M2-L12` 复现、`M2-L19` 计数、README 状态 | 无 | 小 | 账本更新 |
| — | DT-04.0 起（见 HOST_MIGRATION_DEPENDENCY_MATRIX §5） | Core 条件 | — | INVARIANT fixtures 在 Adapter 上原样通过 |

每片：独立提交；文档与代码同一提交或紧随；实现者不给自己独立 PASS（工作区规则）；分片按 lc-testing 定向回归，不跑全量。

## 9. 测试门禁

| 层 | 内容 | 何时 |
|---|---|---|
| 静态 | `go build ./...`、`go vet`、`tsc --noEmit`、`vite build` | 每片 |
| 单元 | 该片相关 Vitest；Go 测试经 `with-local-core.sh` | 每片 |
| 绑定与行为基线 | `TestHostBaselineWailsBindings`、`TestHostBaselineEmitSites`、`TestHostBaseline*` fixtures | 每片（任何绑定或事件变化都会失败，需评审基线 diff） |
| 浏览器 | 受影响的 Playwright 规格（`shell-s4`、`workspace-modes` 等）+ 视觉截图两套主题 | 每片 |
| 打包应用 | `scripts/ui-probe` 相关场景；新界面截图一次 | 用户可见的切片 |
| 真实 Core | Embedded + 真实 Engine 的 fixtures；**不以 `visual/app-stub.ts` 或 Mock 宣称集成** | DT-02b、DT-04 起每片 |
| MANUAL_UAT | 登记到 DT-07 清单，Owner 执行 | 用户可见的切片 |
| 独立审核 | 另一位审核者只看该片 diff 与受影响接口 | 每片 |

Daemon 能力在 DT-05 之前一律记为"未验证"，不计入通过。

## 10. 风险

| 风险 | 影响 | 处理 |
|---|---|---|
| Core Host v1 范围在两份文档中冲突 | DT-04 返工 | 冲突消除前不实现（DT-D05） |
| 长期停在不可发布分支 | 2.0 无法交付 | `CORE-REQ-01` 列为 Owner 最小决策；路线内工作不依赖发布 |
| 认知投影被做成"数据大屏" | 违背产品方向 | DT-D03 / DT-D07：位置与"不支持"规则先行 |
| VS Code 部件内存与冷启动 | IDE 体验 | `LC-D13` C2 / C3 上限照用 |
| 打包探针间歇失败（`M2-L04` / `M2-L12`） | 验收证据不稳 | DT-07 第一批复现，三次复现上限（`LC-D20`） |
| 52 个工作树、40+ 本地分支 | 误用旧线、误删用户改动 | DT-D01 冻结；Q3 分批清理；有未提交内容的工作树不动 |

## 11. 需要 Owner 决定的最小集合

见 [DESKTOP_DECISION_REGISTER.md](DESKTOP_DECISION_REGISTER.md) §4：

1. **Q1 首个生产任务**：推荐 DT-02a + DT-02b（Cognitive Overview 与上下文页），DT-01a + b 作为并行的小前置。
2. **Q2 Core pin 过渡**：推荐保持现状直到 Core 发布 Host v1 版本。
3. **Q3 分支清理第一批**：推荐只删补丁已全部等价合入的 16 个分支及其干净工作树。
4. **Q4 `CORE-REQ-02` 写入**：由 Owner 依优先级定。
5. **Q5 `CORE-REQ-16` 进入 Core HP-P3**：推荐进入。

## 12. 推荐的首个生产实施任务

**DT-02a Cognitive Overview + DT-01a/b 命令与菜单单一数据源**，在新分支（自 `5721539` 或本文分支）上实施：

- 范围：会话标题下 Overview 摘要行与任务页概览卡（只组合 `GetTaskState`、`GetState().Health`、`GetSessionChecks`、`GetHubView`、收件箱计数）；`contributions/commands.ts` 与 `native-menu.json`。不改 Core、不改绑定（绑定基线测试保持不变即证明）。
- 验收：§9 的静态、单元、绑定基线、Playwright、打包截图；Overview 的空 / 未知 / 不支持 / 截断各一例；`DT01-F01` 红绿证明。
- 不做：预算分段、记忆、"已验证"（等 Core）。

## 13. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-12-01 | 建立：DT-00 至 DT-08 总路线，接替 `IMPLEMENTATION_ROADMAP.md` 作为当前路线 |
