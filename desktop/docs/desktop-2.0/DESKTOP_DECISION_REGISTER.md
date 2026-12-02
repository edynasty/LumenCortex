# Desktop 决策登记（总索引 + 定稿决策 + Q1–Q5 终局裁决）

> 状态：**DESIGN_FINALIZED / DOCUMENTATION**（2026-12-01，经 Gemini Neon 独立审核 `9a2ad98` 与总体规划者 Q1–Q5 裁决更新）。本文是 Desktop 所有决策来源的**总索引**与 DT 路线全部裁决的权威登记。本文不改写历史决策原文：`RC-*` 与 `LC-D01`–`LC-D20` 以 [DESIGN_DECISIONS.md](DESIGN_DECISIONS.md) 为准，`OD-*` 以 [LC_DESKTOP_OPEN_DECISIONS.md](LC_DESKTOP_OPEN_DECISIONS.md) 为准，`HP-*` 以 Core 冻结登记（ADR-0026，`DESIGN_DECISION_REGISTER.frozen.json`）为准。
>
> `DT-D01`–`DT-D08` 为初稿裁决（其中 `D02`–`D06`、`D08` 的修订已在下方标注并由 `DT-D09`–`DT-D14` 承接）；§4 的 Q1–Q5 已完成总体规划者终局裁决。

## 1. 决策来源与编号空间

| 前缀 | 范围 | 权威文件 | 数量 / 状态 |
|---|---|---|---|
| `RC-KEEP/CHG/ENH/DEL/DEF/NEW-*` | Carbon 评审 26 项逐项裁决 | [DESIGN_DECISIONS.md](DESIGN_DECISIONS.md) §2–§3 | 26，已裁决 |
| `LC-D01`–`LC-D20` | 2.0 设计与 Owner 决定 | [DESIGN_DECISIONS.md](DESIGN_DECISIONS.md) §4 | 20，生效 |
| `OD-01`–`OD-18` | 2026-11-24 基线阶段待决事项 | [LC_DESKTOP_OPEN_DECISIONS.md](LC_DESKTOP_OPEN_DECISIONS.md) | 见 §2 对账 |
| `HP-01`–`HP-24` | Core Host Platform（Core 为权威，Desktop 只引用） | Core 冻结登记（ADR-0026） | 24，全部 `FROZEN`、选 A |
| `DT-D01`–`DT-D14` | DT 路线定稿决策 | 本文 §3 | 14（含本轮审核修订 `DT-D09`–`DT-D14`） |
| `CORE-REQ-*` | Desktop 对 Core 的正式需求 | [CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md) | `01`–`15`、`16a/b/c`、`17`、`18` |

## 2. `OD-*` 对账（不改原文件，只记录实际状态）

| ID | 原状态 | 实际状态（证据） |
|---|---|---|
| `OD-01` Core 发版与钉住 | 待定 | **按 Q2 `A_WITH_REVISION` 分层处理**：`go.mod` 维持 `v0.1.4` 等 Core 发布正式 SemVer Tag（`CORE-REQ-01` / `DT-08`）；隔离开发联调（`DT-04a`–`04c`）以经独立验收的精确 Core HP-P1C Commit 为准入，不等待正式发版 |
| `OD-02` Agents 首页形态 | 待定 | 已按建议实现（A2-2“输入优先首页”）；视为**已执行**，未经 Owner 正式关闭 |
| `OD-04` 退出后 Agent 继续运行 | 待定 | Core **HP-02 已冻结选 A**：Daemon 拥有已准入运行，连接只拥有 attachment。Desktop Embedded 期间维持现状（`LIFE-01/02`），HP-P2 解阻后按 HP-02 改写 |
| `OD-05` 编辑器引擎 | 待定（原建议 CodeMirror 6） | **被 `LC-D13` / `LC-D20` 取代**：IDE 文本编辑器复用 VS Code 部件，禁止 CodeMirror |
| `OD-06` 编辑器 LSP 架构 | 待定 | Core **HP-17 冻结选 A**：服务由宿主管理，视图只 attach，未保存 buffer 另立版本化契约 |
| `OD-07` 交互式命令审批 | 待定 | 仍待 Core 立项（`CORE-REQ-07`）；与 Host `tool_policy` 阶段一致 |
| `OD-08` 模式开关形态 | 待定 | **已执行**：`LC-D05`（`⌃⌘1` / `⌃⌘2`）、`RC-CHG-03` 分段控件 |
| `OD-15` Hot Exit | 待定 | 2.0 不做（`RC-DEF-03`）；保持 |
| `OD-16` Devin 主动研究 | 待定 | 不在 DT 路线内；保持 |
| `OD-17` 并排会话上限 | 待定 | 不在 DT 路线内；保持初值 4 |

`LC_DESKTOP_OPEN_DECISIONS.md` 本身保留历史原样，以本表为最新对账。

## 3. DT 路线定稿决策（`DT-D01`–`DT-D14`）

| ID | 决策 | 状态 | 理由与依据 |
|---|---|---|---|
| `DT-D01` | **唯一开发基线**为 `feat/desktop-2.0-host-baseline`（`5721539`，已推送）。`feat/desktop-2.0-workbench`、`-harness`、`-harness-views`、`-ide-editor` 全部是其祖先（0 独有提交），冻结为历史 | 生效 | 三条历史线已收敛；§5 Git 事实 |
| `DT-D02` | Workbench 贡献按“最小必要声明表”组织于 `workbench/contributions/`；内置 ID 不变；插件命名空间 `<pluginId>:<localId>` 预留；**推迟无真实消费者的注册表重构** | **经 `DT-D11` 修订** | [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) |
| `DT-D03` | 认知投影不新增全局模式、不增加 Inspector 页数、不增加会话视图；“窗口”页改称“上下文”、“检查”页改称“证据”（页 ID 不变）；**取消 40px 常驻监控栏，改用状态自适应统一认知条** | **经 `DT-D09` 修订** | `LC-D06`、`LC-D17`；[COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) |
| `DT-D04` | **推翻初稿 `monaco.editor.colorize` 与 `GitDiff` 伪造 Monaco Diff 方案**；改为 Shiki 轻量高亮首选候选（含有限可行性门禁）+ 轻量 Patch Review 与 IDE 全文件 Monaco Diff（等 `CORE-REQ-18`）分层 | **由 `DT-D10` 取代** | `DT-DR-03`；守住 `LC-D20` 与 Agents 零 Monaco 的 C3 门禁 |
| `DT-D05` | Host 迁移按 Core 覆盖矩阵分阶段切片（`DT-04.0` 起），每片以真实 Core fixtures 原样通过为完成条件；**以 Core HP-P1C 独立验收 PASS 精确 Commit 为准入，明确 D4-1 Debug 边界与 `ResolveThread` P3 归属** | **经 `DT-D13` 补强** | [HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) |
| `DT-D06` | Desktop 插件平台只渲染 Core 已校验的声明式贡献，使用 Desktop 可信渲染器；不执行第三方 JS，不做 iframe 或远程 UI；补齐生命周期过渡态、`instanceGeneration`、有界 Data Shell 与布局清理 | **经 `DT-D14` 补全** | HP-03 / HP-21；WORKBENCH_EXTENSION_DESIGN §6 |
| `DT-D07` | 无 Core 能力的投影诚实显示“未提供/不支持”，严禁用空表、0、进程内存或客户端猜价冒充；“已验证”只由 Core 给出 | 生效（由 `DT-D09` 严厉执行） | `RC-NEW-04`、HP-08；COGNITIVE_WORKSPACE_DESIGN §6 |
| `DT-D08` | 历史分支与工作树清理作为独立治理任务按批次执行：先 `git bundle` 归档与校验、排查未跟踪文件与活动进程，再按精确名单报 Owner 批复；本轮不删除任何分支或工作树 | **经 Q3 补强守卫** | `DT-DR-06`；§5 |
| **`DT-D09`** | **认知工作台纠偏与安全边界（`DT-DR-01/02`、`DT-NEON-F02/03/05/08`）**：① 彻底删除将 `Health.usedBytes/hardBytes`（工作区 Go 内存）作 Session Token 上下文 % 的错误设计；② 删除无来源美元花费估算；③ 采用状态自适应统一认知条（复用 `ThreadIntro`/`ThreadProgress`/`Focus Pulse`，IDE 窄 `AgentPanel` 用 `@container`，禁抢唯一 `StartHubEvents` 流）；④ 重构 `ContextInspector` 复用 `GetContextGraph` 呈现 `experience`、反例与新鲜度；⑤ 落地 `HB-UNK-01`（未知状态不得归入 `completed`/`idle`/`reviewReady`）；⑥ **正式否决直接挂载 `EditingPanel`**，改为只读租约/冲突徽标，绝不引入未经授权的强制释放动作 | **本轮新增，生效** | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) |
| **`DT-D10`** | **Shiki 首选候选门禁与两层 Diff 分离（`DT-DR-03`）**：将完整文件 Monaco Diff（IDE 模式，等 `CORE-REQ-18`）与轻量 Patch Review（`ReviewDiffViewer`）彻底分离；对话代码块与 Patch Review 选用 **Shiki（`shiki/core` + JS 引擎）** 作为首选轻量高亮候选，先通过有限可行性门禁（gzip 体积、冷启动 ms、WKWebView 与零 Monaco/Worker 校验）再替换并删除 `lib/syntax.ts`，不提前宣称性能已通过 | **本轮新增，生效** | [IDE_COMPONENT_REUSE_PLAN.md](IDE_COMPONENT_REUSE_PLAN.md) |
| **`DT-D11`** | **精简 DT-01、原生菜单分离校验与故障隔离加固（`DT-DR-04`、`DT-NEON-F06`）**：① `DT-01a` 保留 `useWorkspaceCommands.ts` 既有类型安全穷尽 `switch`，只归并 `command-titles.ts` 元数据；② 取消/推迟无实际消费者的 Panels、SettingsPaneBody、Timeline 注册表重构；③ `DT-01b` 补全 `native-menu.json` schema，分开校验完整 12 项菜单集合与带快捷键 11 项子集（不给 `reset-layout` 强加快捷键），并保留独立行为测试防止自证循环；④ `DT-01d` 为 `ContributionBoundary` 补齐 `resetKeys`、异步错误出口与资源清理；⑤ `DT-01e` IDE 状态栏 LSP 对齐 Active Worktree Tether、光标走独立微 Store | **本轮新增，生效** | [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) |
| **`DT-D12`** | **提前交付只读编辑器 `⌘L` 诚实选区引用（`REC-06`）**：核实 `internal/backend/context.go` 仅接受工作区相对路径（不支持 `path:L1-L2@rev` 或工作树路径），因此在 Track A 以独立前端只读 `EditorSelectionQuote` 芯片实现 `⌘L` 选区引用（带 `path`、行号范围、`WorkspaceFile.Revision` 与检出标签，显式标为编辑器选区摘录并在发送时拼入用户消息），**绝不塞入 `contextPaths`、绝不伪造 Core 权威 `Reference` 身份** | **本轮新增，生效** | [IDE_COMPONENT_REUSE_PLAN.md](IDE_COMPONENT_REUSE_PLAN.md) §5 |
| **`DT-D13`** | **Host 迁移安全边界与准入校正（`DT-NEON-F01`、`DT-NEON-F04`、`DT-DR-05`）**：① D4-1 `config.debug` 严禁在迁移时静默丢弃；HP-P1C 未覆盖带调试启动意图时，明确在 `directAllowlist` 登记 Embedded 过渡边界，若无法安全分离普通与调试 Start/Continue 则宁可整体延后该用例迁移；② 严禁在 Host 拒绝后回落直连 Runtime；③ Daemon profile 零 Runtime 旁路；④ `ResolveThread` actor 迁移归 HP-P3（`DT-05b`），`DT-04c` 只删 2 处 `"desktop-user"`；⑤ `DT-04.0` 以独立验收 PASS 的精确 Core Commit 为开发联调准入，不等待正式发版，正式 `go.mod` 与发版仍守统一版本规则 | **本轮新增，生效** | [HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) |
| **`DT-D14`** | **Desktop D-L0～D-L4 风险驱动测试治理与插件接缝补全（`DT-NEON-F07`、`DT-NEON-F09`）**：建立 Desktop 专属 `D-L0`–`D-L4` 测试矩阵，取代对 Core 专属 `lc-testing` 的错误引用；不要求每个前端微切片跑完整 Go / Playwright / 打包与独审；动态截图内容强制确定性夹具；历史 PASS 证据按影响范围继承；独立审核按工作包组织。同时在 `WORKBENCH_EXTENSION_DESIGN.md` §6 补齐插件生命周期、`instanceGeneration`、有界分页/取消与布局清理设计（不提前定义 HP-21 协议） | **本轮新增，生效** | [DESKTOP_EXECUTION_ROADMAP.md](DESKTOP_EXECUTION_ROADMAP.md) §9、[WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) §6 |
| **`DT-D15`** | **`DT-04.0` 消费者联调准入（2026-12-02）**：Core 消费者基线定为 HP-P1C 正式接受的 `1ef291d1769388d681e8e3e46caacfe01aca2d6b`（Tree `b034917e…`，裁决 `bench/evidence/host-contract-p1c-accepted-handoff-1ef291d-20261202/`，135/135 契约源码与 4/4 交接文件 SHA256 核对一致，Core 检出 `wt/core-hp-p1c-consumer-1ef291d` 无改动）。构建只经 `LCX_CORE_SOURCE=../core-hp-p1c-consumer-1ef291d scripts/with-local-core.sh`，`go list -m -json` 实测 Replace 指向该检出；正式 `go.mod` 维持 `v0.1.4`，不提交 replace。历史 `36ed3da` / `a407069` / `dd0dbc8` 记录保留不改 | **本轮新增，生效** | [host-integration/DT04_IMPLEMENTATION_RECORD.md](host-integration/DT04_IMPLEMENTATION_RECORD.md) §1 |
| **`DT-D16`** | **`HB-RC3-03` 产品签核（Owner 在 DT-04 任务中明确授权）**：Core 取消工具后续聊时写入的恢复提示是 `role=user, origin=runtime_notice` 的真实持久行，**保留**该行与原消息顺序（`user assistant tool user user assistant`），不删、不改 Core 存储角色、不伪造历史；页面按 `origin` 字段（不按正文前缀）把它显示为系统运行记录（“运行时记录 / Runtime record”），与用户本人发言区分 | **本轮新增，生效** | `HB_RC3_COMPATIBILITY.md` §3 |
| **`DT-D17`** | **D4-1 调试启动采用方案 I（`P4_DEFERRED_DEBUG_START`）**：调试意图在调用之前即可确定性区分——Go `AgentConfig.Debug` 非 nil 当且仅当页面启用了断点 / 暂停点（`frontend/src/lib/agent-pause-points.ts` 的 `withRunDebug`）。`Debug == nil` 的 Start / Continue 走 Host `execution.startIntent`；`Debug != nil` 直接走登记的 Embedded 过渡路径（`directAllowlist` 记 `P4_DEFERRED_DEBUG_START`，目标 HP-P4 `agent_debug`），**从不先调 Host 再回落**，也不剥离 `debug` | **本轮新增，生效** | `DT04_IMPLEMENTATION_RECORD.md` §4 |

## 4. Q1–Q5 终局裁决（2026-12-01 总体规划者已裁决）

| # | 问题 | 原选项摘要 | **最终裁决** | 执行边界与责任归属 |
|---|---|---|---|---|
| **Q1** | 首批生产实施路线 | A：DT-01a+b；B：DT-02a+b；C：DT-03a | **采用修订后的双轨实施路线** | **Track A**（`DT-01a精简` → `DT-01b + DT01-F01` → `DT-01d` → `DT-03b Shiki 门禁与接入` → `⌘L` 选区引用）与 **Track B**（`HB-UNK-01` → `DT-02a` 自适应认知条 → `DT-02b ContextInspector` + `experience`/反例 → `DT-02d`/`02c`）按明确文件所有权并行推进，详见 [DT_FIRST_IMPLEMENTATION_PLAN.md](DT_FIRST_IMPLEMENTATION_PLAN.md) |
| **Q2** | Core pin 过渡与开发联调准入 | A：维持 `v0.1.4` 等发版；B：切本地分支 | **`A_WITH_REVISION`** | 正式 `go.mod` 维持 `v0.1.4` 并遵守统一产品版本发版规则；Core HP-P1C 经**独立验收 PASS** 产出干净精确 Commit SHA 后，即可经 `scripts/with-local-core.sh` 启动隔离开发联调（`DT-04a`–`04c`），**无需等待正式发版** |
| **Q3** | 历史分支与工作树清理 | A：删 16 个 `git cherry` 等价分支；B：扩至有独有补丁分支；C：不清理 | **`A_WITH_ARCHIVE_AND_GUARDS`** | **作为独立治理任务推进，不阻塞产品开发**。必须先完成 `git bundle` 归档 + `SHA256SUMS` 校验 + 脏工作树未跟踪文件盘点 + 活动进程检查，再凭精确名单报 Owner 批复后删除 |
| **Q4** | `CORE-REQ-02` 宿主文件写入 | A：立项宿主写入（CAS + WriteLease）；B：保持只读 | **`A`** | `CORE-REQ-02` 写入**正式向 Core 立项**；由 **Core 聊天线**负责后续设计与实施授权，Desktop 不修改 Core |
| **Q5** | `CORE-REQ-16` 认知投影与双侧 Diff | A：纳入 HP-P3；B：后置扩展 | **`A_SPLIT`** | `CORE-REQ-16` 拆分为 `16a`（Token 窗口遥测）、`16b`（ContextGraph + Experience DTO）、`16c`（验证与恢复投影），并新增 **`CORE-REQ-18`**（原子双侧 Git Diff 内容对），一并向 Core 聊天线提请纳入 HP-P3 |

## 5. Git 事实与 Q3 归档守卫实证（2026-12-01，`LumenCortex-Desktop`；只读核查，未改动）

- 远端 `origin`（除本轮新增审核分支 `review/desktop-2.0-dt-roadmap-neon` 外）仅有 4 个基础分支：`main`、`feat/desktop-2.0-host-baseline`、`feature/agent-runner-ui`、`feature/desktop-foundation`。本地 56+ 个分支，52+ 个工作树。
- 方法：`git rev-list --count feat/desktop-2.0-host-baseline..<b>`（提交可达）与 `git cherry`（补丁等价）。

**表 A：基线本身及其祖先（13 个分支，0 个独有提交）** — `feat/desktop-2.0-host-baseline` 本身，以及 `feat/desktop-2.0-workbench`、`-harness`、`-harness-views`、`-ide-editor`、`review/desktop-2.0-a2-7`、`-s4`、`-carbon`、`p0/ui-fixes` 与两个 `archive/merged/*`、`main`、`docs/desktop-2.0-dt-roadmap`。

**表 B：提交不可达但补丁已全部等价合入（16 个，须守 Q3 归档守卫）** — `lab/desktop-2.0-vscode-probe`（8）、`review/desktop-2.0-a2-8`（7）、`-m2-a5`（5）、`-s2r`（4）、`-d4-1`（4）、`-d4-2a`（12）、`-m2-a4`、`-m2-a2`、`-m2-a1b`（各 3）、`-s5`、`-i3t`、`-d4-2b`（各 2）、`-verify-s4v`、`-verify-m1`、`-r3-independent`、`-i3e1`（各 1）。

> **DR-06 审核补充实证（推翻原“零信息损失”说法）**：
> 1. **审计链依赖**：表 B 的 16 个分支中有 **15 个分支共 48 个精确 Commit SHA 被 `REVIEW_LEDGER.md` 直接引用**作为独立审核修复凭证；
> 2. **远端无备份**：这 16 个分支中 **0 个已推送至 `origin`**，直接删除分支并待 GC 后上述 48 个 SHA 将不可恢复；
> 3. **脏工作树未跟踪文件**：关联工作树中至少 4 个含未跟踪文件（含 `wt/desktop-2.0-review-r3/frontend/playwright.review.config.ts`、`vite.review.config.ts` 等）。
>
> **Q3（`A_WITH_ARCHIVE_AND_GUARDS`）执行前硬性四步守卫**：
> 1. 为待删分支集合生成只读冷归档 `git bundle` 与 `SHA256SUMS`（并执行 `git bundle verify` 验证可完整还原 48 个 SHA）；
> 2. 逐一检查待删工作树的 `git status --short --ignored` 与未跟踪文件，确认无遗留用户/审核资产；
> 3. 检查本机无运行中的 Agent、终端或构建进程占用待删工作树路径；
> 4. 提交精确分支名、工作树路径、归档文件路径及校验和供 Owner 逐批签字授权后，方可执行删除。

**表 C：有独有补丁（维持历史盘点，后续批次独立评估与归档）**

| 分支 | 独有补丁 / 提交 |
|---|---|
| `review/desktop-2.0-m1-s3` | 2 / 7 |
| `review/desktop-2.0-d4-2c` | 2 / 4 |
| `review/desktop-2.0-verify-s4`、`-m2-a3`、`-m1-s3-r2`、`-d4-2-packaged`、`-m2-a1`、`-d4-2c-agents`、`-m2-a6` | 各 1 |
| 1.x 时期历史分支（`integ/harness-final-desktop-20261111` 等 12 个）及杂项分支（6 个） | 多数已被重写吸收，删除前须独立归档校验并由 Owner 单独授权 |

**未提交改动的工作树（不触碰）**：`LumenCortex-Desktop`（`main`：`AGENTS.md`、`README.md`、`docs/architecture.md` 用户修改）；`.worktrees/desktop-p0`、`.worktrees/desktop-workbench`；`wt/desktop-2.0-review-r3`、`-r3-red` 等。

## 6. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-12-01（初稿 `48a60a2`） | 建立：编号空间索引、`OD-*` 对账、`DT-D01`–`DT-D08`、Q1–Q5 待决表、Git 事实 |
| 2026-12-01（Neon 审核后定稿） | 修订 `DT-D02`–`D06`/`D08`，新增 `DT-D09`–`DT-D14`；Q1–Q5 升级为终局裁决；补充 `DT-DR-06` 审计链与脏工作树实证及 Q3 四步归档守卫 |
| 2026-12-02（DT-04） | 新增 `DT-D15`（`1ef291d` 消费者准入）、`DT-D16`（`HB-RC3-03` 运行记录签核）、`DT-D17`（D4-1 方案 I） |
