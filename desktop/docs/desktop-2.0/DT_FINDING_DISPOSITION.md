# Desktop DT Roadmap — Finding 与产品建议处置账本

> 状态：**2026-12-02 按实际实施对齐**。本账本记录 Gemini Neon 独立审核（`9a2ad98`，`PASS_WITH_REVISIONS`）的 16 项 Finding（`DT-DR-01`–`06`、`DT-NEON-F01`–`10`）、初稿调查登记 `DT01-F01`、产品架构建议 `REC-01`–`07`，以及 Carbon Max 产品体验审核（`2606d56`）的 `CP-*` Finding。
>
> 2026-12-01 定稿时本账本只有设计修订，全部代码项为 `IMPLEMENTATION_PENDING`。此后 DT 首批实施（`aa32b2a`–`063c445`）已经提交并通过工作包级独立审核（`DtImplReview`，`PASS_WITH_FINDINGS`，审核发现 `DTI-R-01`–`06`、`DTI-R-V1`–`V3`、`V2a`–`V2c` 全部 VERIFIED，见 [REVIEW_LEDGER.md](REVIEW_LEDGER.md) "DT 首批实施"），但本账本仍停在 `IMPLEMENTATION_PENDING`。本次修订（DT-07 Batch 1）逐项按提交与审核记录改正，没有提交或审核证据的项保持原状态。

## 1. 状态词表（严格区分，禁止混用）

| 状态标记 | 精确含义 |
|---|---|
| **`DESIGN_RESOLVED`** | 设计文档、架构边界、契约归属或治理规则已完成定稿修订（**不代表代码已实现或已验证**） |
| **`IMPLEMENTATION_PENDING`** | 对应的 Desktop 生产代码、测试或夹具尚未实施 |
| **`IMPLEMENTED`** | 生产代码已提交到开发分支（附提交） |
| **`IMPLEMENTER_VERIFIED`** | 实现者已跑红 / 绿与回归；**不是独立 PASS** |
| **`INDEPENDENTLY_VERIFIED`** | 未参与实现的审核者复核通过（写明审核者与范围；"工作包级"指审核覆盖该切片所在的整个工作包） |
| **`BLOCKED_BY_CORE`** | 全部或部分能力依赖 Core 独立验收 PASS 或正式契约（Desktop 不改 Core） |
| **`DEFERRED`** | 明确推迟至后续工作包或独立治理任务 |
| **`MANUAL_UAT_REQUIRED`** | 只能由 Owner 在真实输入 / 系统权限下确认 |

## 2. 汇总统计（2026-12-02）

| 类别 | 总计 | 含 `IMPLEMENTED` | 其中 `INDEPENDENTLY_VERIFIED` | 仍含 `IMPLEMENTATION_PENDING` | 含 `BLOCKED_BY_CORE` | 含 `DEFERRED` |
|---|---:|---:|---:|---:|---:|---:|
| **DT 审核 Finding（`DT-DR-01`–`06` + `DT-NEON-F01`–`10`）** | 16 | 10 | 9（工作包级） | 2（`DT-NEON-F01`、`F10`，均随 `DT-04`） | 7 | 3 |
| **初稿调查 Finding（`DT01-F01`）** | 1 | 1 | 1（工作包级） | 0 | 0 | 0 |
| **Carbon 产品 Finding（DT-07 Batch 1 范围）** | 9 | 8 | 0（待独立审核） | 0 | 1（`CP-F05`） | 0 |
| **Carbon 产品 Finding（DT-07 Batch 2 范围：`CP-F08`/`F09`/`F12`、`INN-01`/`02`/`04`/`05`）** | 7 | 7（`CP-F08`、`F12` 为部分） | 0（待独立审核） | 0 | 0（`INN-03` 随 `CP-F05` 计在 Batch 1） | 2（`CP-F08` ②③、`CP-F12` ②） |
| **产品设计建议（`REC-01`–`07`）** | 7 | 6 | — | — | — | 1 |

> 单项 Finding 可同时具备多个正交状态（例如首批切片已实现并经工作包审核，但完整能力仍等 Core 契约：`IMPLEMENTED` + `INDEPENDENTLY_VERIFIED` + `BLOCKED_BY_CORE`），不因其中一项完成而掩盖其余未闭环项。

## 3. DT Finding 逐项处置表（`DT-DR-01`–`06`、`DT-NEON-F01`–`10`、`DT01-F01`）

"工作包级 IV"= `DtImplReview` 对 `a3c5fc0..66283d4` 的独立审核（OMP `reviewer`，实际模型 `local-anthropic/combo/claude-opus-5-5:high`）及其修复复核 `66283d4..063c445`。

| ID | 级别 | 问题描述 | 当前精确状态（2026-12-02） | 实施提交 / 设计落点 | 剩余闭环门禁 | 归属 |
|---|---|---|---|---|---|---|
| **`DT-DR-01`** | P1 | 误将 `Health.usedBytes/hardBytes`（工作区 Go 内存）作 Session Token 上下文 % | **`IMPLEMENTED`** + **`INDEPENDENTLY_VERIFIED`（工作包级）** + **`BLOCKED_BY_CORE`** | `897d8c0`（`DT-02a`：信号只取 Core 报告值，无上下文 %）；[COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) §2–§4 | 真实单轮 Token 窗口等待 Core HP-P3 `CORE-REQ-16a` | Track B / Core HP-P3 |
| **`DT-DR-02`** | P2 | `HubSpend` 无美元字段，原案编造 `花费 ≈$0.14` | **`IMPLEMENTED`** + **`INDEPENDENTLY_VERIFIED`（工作包级）** | `897d8c0`（只显示请求数与 Token，无美元） | — | Track B |
| **`DT-DR-03`** | P1 | 截断 `GitDiff` 无法驱动双侧 Monaco Diff；`monaco.editor.colorize` 击穿 Agents C3 | **`IMPLEMENTED`**（Shiki 部分）+ **`INDEPENDENTLY_VERIFIED`（工作包级；门禁 4 见 `DTI-R-04`）** + **`BLOCKED_BY_CORE`** | `4d39980`（Shiki 替代 `lib/syntax.ts`）、`f12ad2b`（`m3-shiki` 门禁 4）；[IDE_COMPONENT_REUSE_PLAN.md](IDE_COMPONENT_REUSE_PLAN.md) §3–§4 | IDE 全文件 Monaco Diff 等待 Core HP-P3 `CORE-REQ-18` | Track A / Core HP-P3 |
| **`DT-DR-04`** | P2 | 原生菜单 12 项与带快捷键 11 项混淆；`native-menu.json` 缺字段且测试自证循环 | **`IMPLEMENTED`** + **`INDEPENDENTLY_VERIFIED`（工作包级）** | `ecca9eb`、`8a58e50` | — | Track A |
| **`DT-DR-05`** | P1 | Core 状态记载过时；开发联调错误绑定正式 SemVer 发版 | **`DESIGN_RESOLVED`** + **`BLOCKED_BY_CORE`** | [DESKTOP_EXECUTION_ROADMAP.md](DESKTOP_EXECUTION_ROADMAP.md) §1；[HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) | HP-P1C 已有验收修复候选 `36ed3da`（`feat/core-host-contract-v1`，已推 `origin`），2026-12-02 未在 Core 仓库找到其正式独立 PASS 记录；PASS 精确 SHA 出现前不启动 `DT-04.0` | Core HP-P1C 独审 / `DT-04.0` |
| **`DT-DR-06`** | P2 | 15/16 分支共 48 SHA 被台账引用、0/16 在 `origin`、4 工作树含未跟踪文件 | **`DESIGN_RESOLVED`** + **`DEFERRED`** | [DESKTOP_DECISION_REGISTER.md](DESKTOP_DECISION_REGISTER.md) §4（Q3）、§5 | 独立治理任务，须 `git bundle` + `SHA256SUMS`、未跟踪文件盘点、活动进程核查与 Owner 批次签字 | 独立治理任务（Q3） |
| **`DT-NEON-F01`** | P1 | D4-1 `withRunDebug` 注入 `config.debug` 与 HP-P1C `C2` 排除 `Debug` 冲突 | **`DESIGN_RESOLVED`** + **`IMPLEMENTATION_PENDING`** + **`BLOCKED_BY_CORE`** | [HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) §4 规则 2a | `DT-04c` 前核查普通/调试启动的可分离性并过双向 D-L3 负例；完全迁入 Host 等待 Core HP-P4 `agent_debug`。D4-1 现有行为保持，Playwright `run-debug.spec.ts` 全绿 | `DT-04c` / Core HP-P4 |
| **`DT-NEON-F02`** | P1 | 直接挂载 `EditingPanel` 带入无确认 `releaseWriteLease` 等缺陷 | **`IMPLEMENTED`** + **`INDEPENDENTLY_VERIFIED`（工作包级；`DTI-R-02` 修复已复核）** | `2727fdd`、`918cf81`（只读租约徽标；删除 `EditingPanel`） | — | Track B |
| **`DT-NEON-F03`** | P2 | 独立 40px 监控栏重复、漏 IDE 340px `AgentPanel`、风险抢占 `StartHubEvents` | **`IMPLEMENTED`** + **`INDEPENDENTLY_VERIFIED`（工作包级；`DTI-R-05` 修复已复核）** | `897d8c0` | — | Track B |
| **`DT-NEON-F04`** | P2 | `ResolveThread` 实属 HP-P3 而非 P1C | **`DESIGN_RESOLVED`** + **`BLOCKED_BY_CORE`** | [HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) §3、§5 | `DT-04c` 只删 2 处 `"desktop-user"`（等 HP-P1C 独审）；`ResolveThread` actor 迁移在 `DT-05b` 随 HP-P3 | `DT-04c` / `DT-05b` |
| **`DT-NEON-F05`** | P2 | 忽略 `experience`/反例投影；`session-phase.ts` 将 `unknown` 误入完成态 | **`IMPLEMENTED`** + **`INDEPENDENTLY_VERIFIED`（工作包级）** | `1ec6ca3`（`HB-UNK-01`）、`3e96404`（`DT-02b`） | — | Track B |
| **`DT-NEON-F06`** | P2 | DT-01 过度抽象、`ContributionBoundary` 缺 `resetKeys`、IDE 状态栏 LSP 错绑 | **`IMPLEMENTED`** + **`INDEPENDENTLY_VERIFIED`（工作包级；`DT-L1`、`DTI-R-06` 已复核）** + **`DEFERRED`** | `aa32b2a`、`7e2fe79`、`8fe98e3`、`f1ba70e`、`a35e011` | Panels / SettingsPaneBody / Timeline 表 `DEFERRED` 至 `DT-06`（有真实外部消费者时） | Track A / `DT-06` |
| **`DT-NEON-F07`** | P2 | 错误引用 Core 专属 `lc-testing`；逐微切片全量测试与独审成本失控 | **`IMPLEMENTED`**（治理已执行） | D-L0–D-L4 用于首批与 DT-07；工作包级审核一次（[DESKTOP_EXECUTION_ROADMAP.md](DESKTOP_EXECUTION_ROADMAP.md) §9） | 持续执行，无代码门禁 | Desktop 治理 |
| **`DT-NEON-F08`** | P3 | `ContextEvidencePanel` 刷新清屏、漏原始错误、无新鲜度、调试 CSS | **`IMPLEMENTED`** + **`INDEPENDENTLY_VERIFIED`（工作包级；`DTI-R-01`/`06` 已复核）** | `3e96404`、`063c445` | — | Track B |
| **`DT-NEON-F09`** | P3 | 插件平台缺过渡态、`instanceGeneration`、有界分页/取消与布局清理设计 | **`DESIGN_RESOLVED`** + **`BLOCKED_BY_CORE`** + **`DEFERRED`** | [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) §6 | 代码推迟至 `DT-06`（等 Core HP-21 schema 与 HP-P4） | `DT-06` / Core HP-P4 |
| **`DT-NEON-F10`** | P3 | `CORE-REQ-16` 过粗、缺双侧 Diff 需求、漏登记 2 处前端隐性 Core 耦合 | **`DESIGN_RESOLVED`** + **`BLOCKED_BY_CORE`** + **`IMPLEMENTATION_PENDING`** | [CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md) §2–§3 | `16a/b/c`、`18` 已提请 Core；`execution-capability.ts` 永久缓存与 `agent-pause-points.ts` 枚举耦合在 `DT-04` 清除 | Core HP-P3 / `DT-04` |
| **`DT01-F01`** | P3 | `native-menu.test.ts` 手抄 11 项清单漏检 `reset-layout` | **`IMPLEMENTED`** + **`INDEPENDENTLY_VERIFIED`（工作包级）** | `ecca9eb` | — | Track A |

## 4. Carbon 产品 Finding（DT-07 Batch 1，2026-12-02）

来源：[reviews/carbon-product/PRODUCT_FINDINGS.md](reviews/carbon-product/PRODUCT_FINDINGS.md)（发现者 Carbon Max，只读审核）；实施与证据：[DT07_BATCH1_IMPLEMENTATION_RECORD.md](DT07_BATCH1_IMPLEMENTATION_RECORD.md)（实现者 Opus）。按工作区规则，只读审核者的 Finding 由实现者修复时，须由未参与修复的第三方复核后才算 `INDEPENDENTLY_VERIFIED`；本轮不以同一模型的实现者自验代替。

| ID | 级别 | 问题 | 当前状态 | 提交 | 剩余门禁 |
|---|---|---|---|---|---|
| `CP-F03` | P1 | `⌘L` 摘录未按会话隔离，工作树匹配依赖显示名 | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED` | `e489578` | 独立审核 |
| `CP-F01` + `INN-06` | P1 | 回复与"最终结果"整段重复 | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED` | `63072c2` | 独立审核（父提交上只有模块级红，需行为对照） |
| `CP-F02` | P1 | 手写 Markdown 压扁表格 / 有序列表 / 长围栏 | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED` | `6f1a601` | 独立审核 |
| `CP-F04` | P1 | 变更页交付清单挤占 Diff，"还原"实红抢眼 | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED` | `806b3f1` | 独立审核 |
| `CP-F06` | P2 | 双常驻 `Composer` 的 `window` 快捷键冲突 | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED` | `0f6588c` | 独立审核 |
| `CP-F07` | P2 | 线程跟进框占位"开始另一个任务" | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED` | `0f6588c` | 独立审核 |
| `CP-F10` | P2 | 10 例 Playwright 选择器假红 | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED`（全量 260 / 260） | `a357cd6` | 独立审核 |
| `CP-F11` | P2 | 代码块无行号 / 折叠 / 本地化复制；正文 13px；窄窗隐藏复制 | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED`（词级 Diff 高亮除外，归 `INN-04`） | `faa8a6e` | 独立审核 |
| `CP-F05` | P1 | IDE Monaco 无磁盘态 LSP 诊断 | **`BLOCKED_BY_CORE`**（`CORE-REQ-19`）；行为未变 | — | Core：宿主只附着不启动的诊断读取 + 结果带内容 revision |
| `CP-F08`/`F09`/`F12`、`INN-01`–`05` | P2–P3 | 见原报告 | 见下方 §4.1（Batch 2） | `b9c4eb1` | — |
| `CP-C01`–`C05` | — | Core 后续阶段能力 | `BLOCKED_BY_CORE` | — | 见 [CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md) |

### 4.1 DT-07 Batch 2（2026-12-02）

实施与证据：[DT07_BATCH2_IMPLEMENTATION_RECORD.md](DT07_BATCH2_IMPLEMENTATION_RECORD.md)（实现者 Opus，单一提交 `b9c4eb1`）。

| ID | 级别 | 当前状态 | 剩余门禁 |
|---|---|---|---|
| `CP-F08` + `INN-01` | P2 | `IMPLEMENTED`（低语、聚焦、来源种类与文件来源打开、说明收进图标）+ `IMPLEMENTER_VERIFIED`；② 关注项去重、③ 租约持有人映射 `DEFERRED` | 独立审核；②③ 后续 P3 |
| `CP-F09` + `INN-02` | P2 | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED`（打包：Diff 头打开 IDE、全部暂存经 Core 核对） | 独立审核；IDE 切换询问、`⌘L` Diff 摘录的真实输入属 MANUAL_UAT |
| `INN-04`（含 `CP-F11` 第 5 点） | P2 | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED`（打包：词级标记、行号写意见） | 独立审核 |
| `INN-05` | P2 | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED` | 独立审核 |
| `CP-F12` | P3 | ①③④⑤ `IMPLEMENTED` + `IMPLEMENTER_VERIFIED`；② `DEFERRED`（已验收的 §3.1 布局，需设计 / Owner 决定）；⑥ 按 Carbon 原文接受，不改 | 独立审核 |
| `CP-F01` 加固 | P1 | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED`（只比最后一条回复，历史窗口不判定） | 随 `CP-F01` 一并独立审核 |
| `INN-03` | P1 | `BLOCKED_BY_CORE`（随 `CP-F05`，`CORE-REQ-19`） | Core |

### 4.2 DT-04 Host 迁移相关（2026-12-02，Core `9ccc2007`）

实施与证据：[host-integration/DT04_IMPLEMENTATION_RECORD.md](host-integration/DT04_IMPLEMENTATION_RECORD.md) §4.15–§4.19；日志在工作区 `bench/evidence/desktop-hb-s08-dt04-9ccc200-20261202/`。

| ID | 级别 | 当前状态 | 剩余门禁 |
|---|---|---|---|
| `DT-NEON-F01` | P1 | 普通启动 `IMPLEMENTED`（`execution.startIntent`）；带 Debug 的启动为登记的启动前 Embedded 预派发（`P4_DEFERRED_DEBUG_START`），Host 路径失败不回落；`IMPLEMENTER_VERIFIED` | 独立审核；完全迁移待 HP-P4 `agent_debug`（`BLOCKED_BY_CORE`） |
| `DT04-CR13-R-01` / `R-02` | P2 / P3 | `IMPLEMENTED`（§4.14）；§4.16 改为精确事件类型与应用游标边界后行为加严；`IMPLEMENTER_VERIFIED` | 独立复核 |
| `V12-01`（Core 接受裁定的消费者证据） | P2 | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED`（真实 Core 交错测试，去掉 `presentationMu` 红） | 独立审核；Core 侧委托写入为 P2 |

## 5. 产品设计建议处置表（`REC-01`–`REC-07`）

来源：[reviews/neon-dt-roadmap/PRODUCT_DESIGN_RECOMMENDATIONS.md](reviews/neon-dt-roadmap/PRODUCT_DESIGN_RECOMMENDATIONS.md) §5。

| 编号 | 建议内容 | 处置裁决 | 理由与修订要点 | 实施状态 |
|---|---|---|---|---|
| **`REC-01`** | 状态自适应统一认知条 + IDE 窄 `AgentPanel` 容器适配 + 禁抢 `StartHubEvents` | **`ADOPTED`** | 消除 40px 监控栏噪音，修好 IDE 340px 窄面板可读性与流订阅竞态 | `IMPLEMENTED`（`897d8c0`） |
| **`REC-02`** | 产品化 `ContextInspector` + 突出 `experience` 反例与证据新鲜度 | **`ADOPTED`** | 零新增 Core 依赖 | `IMPLEMENTED`（`3e96404`） |
| **`REC-03`** | 用只读文件租约/冲突徽标替代挂载 `EditingPanel` | **`ADOPTED`** | 守住只读边界 | `IMPLEMENTED`（`2727fdd`） |
| **`REC-04`** | Shiki 统一接管对话与 Patch Diff 高亮 | **`ADOPTED_WITH_REVISION`** | 先过有限可行性门禁 | `IMPLEMENTED`（`4d39980`；门禁见 [DT_FIRST_IMPLEMENTATION_PLAN.md](DT_FIRST_IMPLEMENTATION_PLAN.md) §4.1） |
| **`REC-05`** | 精简 DT-01 贡献表 + 加固 `ContributionBoundary` + 修 IDE 状态栏数据源 | **`ADOPTED`** | 聚焦真实故障隔离与 Tether 准确性 | `IMPLEMENTED`（`aa32b2a`、`8fe98e3`、`f1ba70e`） |
| **`REC-06`** | 前置交付只读编辑器 `⌘L` 选区引用 | **`ADOPTED_WITH_REVISION`** | 独立前端 `EditorSelectionQuote`，不进 `contextPaths`、不伪造 Core `Reference` | `IMPLEMENTED`（`d4639f0`；隔离与身份见 `CP-F03` `e489578`） |
| **`REC-07`** | 三阶段插件声明式有界数据外壳 | **`DEFERRED`** | HP-21 协议归 Core 权威 | `DT-06` |

## 6. 关闭条件声明

任何 Finding 仅在满足以下全部条件后方可在 [REVIEW_LEDGER.md](REVIEW_LEDGER.md) 中流转为 `VERIFIED`：
1. 生产代码合入开发分支并附精确 Commit SHA；
2. 完成对应 `D-L1` / `D-L2` / `D-L3` 红/绿回归（含明确负例）；
3. 通过未参与代码实现的独立审核者复核确认。
