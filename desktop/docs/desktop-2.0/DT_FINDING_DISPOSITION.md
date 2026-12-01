# Desktop DT Roadmap — Finding 与产品建议处置账本

> 状态：**DESIGN_FINALIZED / NO_PRODUCTION_CODE_MODIFIED**（2026-12-01）。本账本统一记录 Gemini Neon 独立审核（`9a2ad98`，`PASS_WITH_REVISIONS`）全部 16 项 Finding（`DT-DR-01`–`06`、`DT-NEON-F01`–`10`）、初稿调查登记 `DT01-F01` 以及产品架构建议 `REC-01`–`07` 的终局处置状态。
>
> **严正声明**：本轮仅完成**设计文档修订与实施准备**，**未修改任何生产代码，未修改任何 Core 代码，未删除任何历史分支**。因此本账本**绝不将任何设计文档修订宣称为生产代码缺陷已修复**；所有涉及代码实现的 Finding 必须保留 `IMPLEMENTATION_PENDING` 直至代码合入并通过工作包级红/绿验证与独立审核。

## 1. 状态词表（严格区分，禁止混用）

| 状态标记 | 精确含义 |
|---|---|
| **`DESIGN_RESOLVED`** | 设计文档、架构边界、契约归属或治理规则已完成定稿修订并消除新旧冲突（**不代表代码已实现或已验证**） |
| **`IMPLEMENTATION_PENDING`** | 对应的 Desktop 生产代码、测试或夹具尚未实施，待获实施授权后在对应 Track / 切片中落地并闭环 |
| **`BLOCKED_BY_CORE`** | 全部或部分能力依赖 Core 侧完成独立验收 PASS 或交付对应阶段正式契约（由 Core 聊天线负责，Desktop 不改 Core） |
| **`DEFERRED`** | 明确推迟至后续工作包（如 `DT-06`）或拆为独立治理任务（如 Q3 清理），不阻塞首批产品开发 |

## 2. 汇总统计

| 类别 | 总计 | `DESIGN_RESOLVED` | 含 `IMPLEMENTATION_PENDING` | 含 `BLOCKED_BY_CORE` | 含 `DEFERRED` | 生产代码已修复 |
|---|---:|---:|---:|---:|---:|---:|
| **DT 审核 Finding（`DT-DR-01`–`06` + `DT-NEON-F01`–`10`）** | **16** | **16** | **13** | **6** | **3** | **0**（本轮纯文档） |
| **初稿调查 Finding（`DT01-F01`）** | **1** | **1** | **1** | **0** | **0** | **0**（本轮纯文档） |
| **产品设计建议（`REC-01`–`07`）** | **7** | — | 采纳 `4` / 修订后采纳 `2` / 推迟 `1` | — | — | **0**（本轮纯文档） |

> 注：单项 Finding 可同时具备多个正交状态（例如设计已定稿但仍待 Desktop 实施且远期依赖 Core 契约：`DESIGN_RESOLVED` + `IMPLEMENTATION_PENDING` + `BLOCKED_BY_CORE`），绝不因其中一项完成而掩盖其余未闭环项。

## 3. 全部 Finding 逐项处置表（`DT-DR-01`–`06`、`DT-NEON-F01`–`10`、`DT01-F01`）

| ID | 级别 | 问题描述 | 当前精确状态 | 设计修订落点 | 剩余闭环门禁（代码 / Core / 治理） | 归属 |
|---|---|---|---|---|---|---|
| **`DT-DR-01`** | P1 | 误将 `Health.usedBytes/hardBytes`（工作区 Go 内存，零生产调用）作 Session Token 上下文 % | **`DESIGN_RESOLVED`** + **`IMPLEMENTATION_PENDING`** + **`BLOCKED_BY_CORE`** | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) §2–§4；[CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md) §2（`CORE-REQ-16a`） | ① Track B `DT-02a/b` 确保零处把 `Health` 渲染为上下文 %（D-L2 回归）；② 真实单轮 Token 窗口等待 Core HP-P3 `CORE-REQ-16a` | Track B / Core HP-P3 |
| **`DT-DR-02`** | P2 | `HubSpend` 无美元字段且 `costKnown` 恒 `false`，原案编造 `花费 ≈$0.14` | **`DESIGN_RESOLVED`** + **`IMPLEMENTATION_PENDING`** | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) §2–§3 | Track B `DT-02a` 仅显示真实请求数与 Token，单测保证无伪造 `$` 估算 | Track B |
| **`DT-DR-03`** | P1 | 截断 `GitDiff` 无法驱动双侧 Monaco Diff；`monaco.editor.colorize` 击穿 Agents C3 | **`DESIGN_RESOLVED`** + **`IMPLEMENTATION_PENDING`** + **`BLOCKED_BY_CORE`** | [IDE_COMPONENT_REUSE_PLAN.md](IDE_COMPONENT_REUSE_PLAN.md) §3–§4；[CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md) §2（`CORE-REQ-18`） | ① Track A `DT-03b` 先过 Shiki 有限可行性门禁，达标后替换 `lib/syntax.ts` 并证明 Agents 零 Monaco/Worker 增量；② IDE 全文件 Monaco Diff 等待 Core HP-P3 `CORE-REQ-18` | Track A / Core HP-P3 |
| **`DT-DR-04`** | P2 | 原生菜单 12 项与带快捷键 11 项混淆；`native-menu.json` 缺字段且测试有自证循环 | **`DESIGN_RESOLVED`** + **`IMPLEMENTATION_PENDING`** | [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) §2、§7 | Track A `DT-01b` 落地完整 `native-menu.json`（含 `accelerator`/`labels`），分离 12 项菜单集合校验与 11 项快捷键子集校验，保留独立行为断言并同步关闭 `DT01-F01` | Track A |
| **`DT-DR-05`** | P1 | Core 状态记载过时；开发联调错误绑定正式 SemVer 发版 | **`DESIGN_RESOLVED`** + **`BLOCKED_BY_CORE`** | [DESKTOP_EXECUTION_ROADMAP.md](DESKTOP_EXECUTION_ROADMAP.md) §1；[HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) §1、§4 规则 8、§5 | 等待 Core 聊天线对已提交干净候选 `a407069`/`dd0dbc8` 完成独立验收 PASS 并给出精确 Commit SHA 后，开启 `DT-04.0`（正式 `go.mod` 仍维持 `v0.1.4` 等 `CORE-REQ-01`） | Core HP-P1C 独审 / `DT-04.0` |
| **`DT-DR-06`** | P2 | 表 B 15/16 分支共 48 SHA 被 `REVIEW_LEDGER.md` 引用、0/16 在 `origin`、4 工作树含未跟踪文件 | **`DESIGN_RESOLVED`** + **`DEFERRED`** | [DESKTOP_DECISION_REGISTER.md](DESKTOP_DECISION_REGISTER.md) §4（Q3）、§5 | 作为独立治理任务执行，**不阻塞首批产品开发**；删除前必须完成 `git bundle` + `SHA256SUMS` 校验、未跟踪文件盘点、活动进程核查并获 Owner 精确批次签字 | 独立治理任务（Q3） |
| **`DT-NEON-F01`** | P1 | D4-1 `withRunDebug` 注入 `config.debug` 与 HP-P1C `C2` 排除 `Debug` 冲突 | **`DESIGN_RESOLVED`** + **`IMPLEMENTATION_PENDING`** + **`BLOCKED_BY_CORE`** | [HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) §4 规则 2a、§5；[CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md) §3 | ① `DT-04c` 前核查普通/调试启动事前确定性可分离性，按方案 I（`P4_DEFERRED_DEBUG_START`）或方案 II（整体延后 `start_run`）实施并过双向 D-L3 负例；② 彻底迁入 Host 等待 Core HP-P4 `agent_debug` | `DT-04c` / Core HP-P4 |
| **`DT-NEON-F02`** | P1 | 直接挂载 `EditingPanel` 带入无确认 `releaseWriteLease`、4096 框、已删 `.pd-*` 与丢事件缺陷 | **`DESIGN_RESOLVED`** + **`IMPLEMENTATION_PENDING`** | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) §4；[DESKTOP_EXECUTION_ROADMAP.md](DESKTOP_EXECUTION_ROADMAP.md) §3.2 | Track B `DT-02c` 实现纯只读文件租约/状态/冲突徽标，删除废弃 `EditingPanel.tsx`，D-L2 断言无未经授权的强制释放写按钮 | Track B |
| **`DT-NEON-F03`** | P2 | 独立 40px 监控栏重复 `ThreadIntro`/`ThreadProgress`/Focus Pulse、漏 IDE 340px `AgentPanel`、风险抢占 `StartHubEvents` | **`DESIGN_RESOLVED`** + **`IMPLEMENTATION_PENDING`** | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) §2 | Track B `DT-02a` 实现状态自适应统一认知条、`@container` 窄面板适配，单测断言对话页零调用 `StartHubEvents` 且固定高度不叠加监控条 | Track B |
| **`DT-NEON-F04`** | P2 | `ResolveThread` 实属 HP-P3 而非 P1C；原矩阵 §3 四项“文档冲突”分类失准 | **`DESIGN_RESOLVED`** + **`BLOCKED_BY_CORE`** | [HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) §3、§5 | `DT-04c` 只删 2 处 `"desktop-user"`（等 HP-P1C 独审）；`ResolveThread` actor 迁移在 `DT-05b` 随 Core HP-P3 实施 | `DT-04c` / `DT-05b` |
| **`DT-NEON-F05`** | P2 | 忽略 `GetContextGraph` 已有 `experience`/反例投影；`session-phase.ts` 将 `unknown` 误入 `completed`/`idle`/`reviewReady` | **`DESIGN_RESOLVED`** + **`IMPLEMENTATION_PENDING`** | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) §3、§5 | ① Track B 首批 `HB-UNK-01` 修复 `session-phase.ts` 并补红/绿单测；② `DT-02b` 在 `ContextInspector` 正确渲染 `experience` 与 `experience_counterexample` | Track B |
| **`DT-NEON-F06`** | P2 | DT-01 过度抽象（强拆命令执行/面板/设置/时间线）、`ContributionBoundary` 缺 `resetKeys`/异步出口、IDE 状态栏 LSP 错绑且缺光标微 Store | **`DESIGN_RESOLVED`** + **`IMPLEMENTATION_PENDING`** + **`DEFERRED`** | [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) §2–§4、§7 | ① Track A 实施 `DT-01a(精简)`、`DT-01d` 加固与 `DT-01e` 状态栏修正；② Panels / SettingsPaneBody / Timeline 表明确 **`DEFERRED`** 至 `DT-06`（有真实外部消费者时） | Track A / `DT-06` |
| **`DT-NEON-F07`** | P2 | 错误引用 Core 专属 `lc-testing`；逐微切片全量测试与独审成本失控 | **`DESIGN_RESOLVED`** + **`IMPLEMENTATION_PENDING`** | [DESKTOP_EXECUTION_ROADMAP.md](DESKTOP_EXECUTION_ROADMAP.md) §9；[DT_FIRST_IMPLEMENTATION_PLAN.md](DT_FIRST_IMPLEMENTATION_PLAN.md) §5 | 在首批 Track A / Track B 实施中严格按 `D-L0`–`D-L4`、冻结时钟夹具与工作包级独立审核执行并沉淀证据 | Track A & B 治理 |
| **`DT-NEON-F08`** | P3 | `ContextEvidencePanel` 刷新清屏、漏原始错误、无新鲜度、调试 CSS | **`DESIGN_RESOLVED`** + **`IMPLEMENTATION_PENDING`** | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) §3 | Track B `DT-02b` 重构为 Lumen Glass `ContextInspector` 并补刷新保旧值、错误分类与过期标记单测 | Track B |
| **`DT-NEON-F09`** | P3 | 插件平台缺少过渡态、`instanceGeneration`、有界分页/取消与布局清理设计 | **`DESIGN_RESOLVED`** + **`BLOCKED_BY_CORE`** + **`DEFERRED`** | [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) §6 | 设计预期已补齐且不抢跑 HP-21 公共协议；代码实施推迟至 `DT-06`（等 Core HP-21 schema 与 HP-P4） | `DT-06` / Core HP-P4 |
| **`DT-NEON-F10`** | P3 | `CORE-REQ-16` 过粗、缺双侧 Diff 需求、漏登记 2 处前端隐性 Core 耦合 | **`DESIGN_RESOLVED`** + **`BLOCKED_BY_CORE`** + **`IMPLEMENTATION_PENDING`** | [CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md) §2–§3；[HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) §4 规则 4 | ① `CORE-REQ-16a/b/c` 与 `CORE-REQ-18` 已正式向 Core 聊天线提请纳入 HP-P3；② `execution-capability.ts` 永久缓存与 `agent-pause-points.ts` 枚举耦合在 `DT-04` 实施中清除 | Core HP-P3 / `DT-04` |
| **`DT01-F01`** | P3 | `native-menu.test.ts:10` 手抄 11 项清单漏检 `reset-layout`（共 12 项） | **`DESIGN_RESOLVED`** + **`IMPLEMENTATION_PENDING`** | [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) §2、§7；[REVIEW_LEDGER.md](REVIEW_LEDGER.md) | 随 Track A `DT-01b` 与 `DT-DR-04` 一并红/绿闭环 | Track A |

## 4. 产品设计建议处置表（`REC-01`–`REC-07`）

来源：[reviews/neon-dt-roadmap/PRODUCT_DESIGN_RECOMMENDATIONS.md](reviews/neon-dt-roadmap/PRODUCT_DESIGN_RECOMMENDATIONS.md) §5。

| 编号 | 建议内容 | 处置裁决 | 理由与修订要点 | 目标归属与触发条件 |
|---|---|---|---|---|
| **`REC-01`** | 状态自适应统一认知条 + IDE 窄 `AgentPanel` 容器适配 + 禁抢 `StartHubEvents` | **`ADOPTED`** | 消除 40px 监控栏视觉噪音与重复 Chrome，同时修好 IDE 340px 窄面板可读性与流订阅竞态 | Track B `DT-02a`（首批实施） |
| **`REC-02`** | 产品化 `ContextInspector` + 突出 `experience` 反例警示与证据新鲜度 | **`ADOPTED`** | 零新增 Core 依赖即可释放 LC Cognitive Core 最具差异化的经验反例与过期溯源价值 | Track B `DT-02b`（首批实施） |
| **`REC-03`** | 用只读文件租约/冲突徽标替代挂载 `EditingPanel` | **`ADOPTED`** | 守住只读边界、消除无确认 `releaseWriteLease` 写风险与废弃调试残件 | Track B `DT-02c`（首批实施） |
| **`REC-04`** | Shiki（`shiki/core` + JS 引擎）统一接管对话与 Patch Diff 高亮，替换 `lib/syntax.ts` | **`ADOPTED_WITH_REVISION`** | 采纳 Shiki 为首选轻量高亮候选，但**强制增加有限可行性验证门禁**（实测 gzip 体积增量、冷启动 ms、WKWebView 渲染与 Agents 零 Monaco/Worker 增量），达标前不提前宣称性能通过 | Track A `DT-03b`（首批实施；先过门禁再替换） |
| **`REC-05`** | 精简 DT-01 贡献表 + 加固 `ContributionBoundary` + 修 IDE 状态栏数据源 | **`ADOPTED`** | 砍掉无消费者抽象（Panels/Settings/Timeline），把工程精力聚焦于真实故障隔离与 Tether 状态准确性 | Track A `DT-01a/b/d`（首批）+ `DT-01e`（紧随） |
| **`REC-06`** | 前置交付只读编辑器 `⌘L` 选区引用到 Agent | **`ADOPTED_WITH_REVISION`** | 采纳前置至 Track A；经源码核实 `internal/backend/context.go:14-105` 不支持行范围/`revision`/工作树路径，修订为独立前端只读 `EditorSelectionQuote` 芯片显式标注摘录，**绝不塞入 `contextPaths` 或伪造 Core `Reference` 身份** | Track A `⌘L` 切片（紧随 `DT-03b`） |
| **`REC-07`** | 三阶段插件声明式有界数据外壳预期（分页/取消/过滤/过渡态） | **`DEFERRED`** | 方向合理，设计预期已记入 `WORKBENCH_EXTENSION_DESIGN.md` §6；因 HP-21 协议归 Core 权威，Desktop 绝不抢跑定义公共契约 | `DT-06`（待 Core HP-21 schema 与 HP-P4 落地时复访） |

## 5. 关闭条件声明

任何一项处于 `IMPLEMENTATION_PENDING` 的 Finding，仅在满足以下全部条件后方可在 [REVIEW_LEDGER.md](REVIEW_LEDGER.md) 中流转为 `VERIFIED`：
1. 对应 Track / 切片的生产代码合入开发分支并附精确 Commit SHA；
2. 完成对应 `D-L1` / `D-L2` / `D-L3` 红/绿自动化回归验证（含明确负例）；
3. 通过未参与代码实现的独立审核者按工作包复核确认。
