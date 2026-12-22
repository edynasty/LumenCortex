# LumenCortex Desktop 2.0 — DT-00～DT-08 独立架构与产品审核（Gemini Neon）

> 审核结论：**`PASS_WITH_REVISIONS`**（2026-12-01）  
> 性质：只读独立设计审核（未修改任何 Desktop 生产代码、未修改 Core、未修改待审 Opus 分支、未删除分支或工作树、未合入 `main`）。

## 1. 审核元数据

| 项 | 核实事实 |
|---|---|
| 审核角色 | 独立首席产品架构师、桌面应用架构师、前端技术专家、交互设计专家 |
| 审核模型 | Gemini 4 Neon（XHigh） |
| 审核日期 | 2026-12-01（核对截止约 18:47 +08:00） |
| Desktop 仓库 | `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/LumenCortex-Desktop` |
| 待审分支 / Commit | `docs/desktop-2.0-dt-roadmap` @ `48a60a2a45b30bfca49863c0aa4f74dbc714eb8f` |
| 待审 Tree | `3345de4079d583229ae7084336584ffac5d8d2e2` |
| Desktop 生产基线 | `feat/desktop-2.0-host-baseline` @ `5721539c755472fe6af64b59bb743c345a40cc4e`（tree `cff03ffb6b4250b770c650a7572b9b1cba37fc40`） |
| Desktop `main` | 本地 `4a6c2f3`（含用户未提交修改，未触碰）；`origin/main` `65b0281`；`go.mod` 正式 pin Core `v0.1.4` |
| 本轮审核分支 / 工作树 | `review/desktop-2.0-dt-roadmap-neon` / `wt/desktop-2.0-review-dt-roadmap-neon`（基于 `48a60a2`） |

## 2. Core 参考状态分层（截至 2026-12-01 18:40 +08:00 实测）

本审核严格区分以下六类 Core 状态，**绝不将活动工作树中的未提交实现或未独立验收实现视为稳定生产契约**：

| 状态层级 | 精确对象 / 证据 | 对 Desktop 路线的含义 |
|---|---|---|
| **1. 已冻结设计** | Core ADR-0026 + HP-01～HP-24（`feat/core-host-contract-v1` @ `e1b169e`）；Owner 已批准的 `HB-S01..08`（全选 A）与 `HP-P1C` 范围 `C1..C5`（`wt/core-host-contract-v1/docs/adr/governance/host-platform-p1c-owner-approval-2026-12-01.md`，当前在活动工作树未提交） | 架构与阶段边界的权威约束；其中 `HP-P2` 明确处于 **`HOLD`** |
| **2. 已提交实现** | Core RC3 `main` @ `d0e631d`；Host Contract v1.0 生产候选 `6a826de` / 文档 `e1b169e`；本地开发对照 `feat/core-req-02-host-file-read` @ `6180347` | `6a826de` 已实现 25 个 v1.0 方法，但独立审核结论为 **`REVISE_REQUIRED`**（非可用默认基线） |
| **3. 已独立验收实现** | Core RC3 `d0e631d`（`main`） | Host Contract v1.0 (`6a826de`) **未通过**独立验收（`bench/evidence/host-contract-v1-independent-review-20261201/HOST_CONTRACT_V1_INDEPENDENT_REVIEW.md`：0 P0 / 5 P1 / 6 P2，`HP1-F01..F11`）；`HP-P1C` 尚未完成独立验收 |
| **4. Owner 已批准但尚未完成** | `HP-P1C`（修复 `HP1-F01..F11` + 实施 `C1..C5` + 三项发布前兼容纠偏） | 属于在途正式范围，完成并经独立验收后方可用于 Desktop 隔离开发联调 |
| **5. 活动工作树未提交实现** | `wt/core-host-contract-v1` 当前存在大量未提交修改与新增文件（`hostapi/schema/host-api-v1.1.json`、`host/approvals_v11.go`、`host/stop.go`、`runtime/toolpolicy.go` 等） | **严禁作为固定集成基线**；本报告仅将其治理授权文档作为 Core 范围演变依据，不以未提交代码宣告任何能力已交付 |
| **6. 已正式发布版本** | Core `v0.1.4`（最新 Git Tag） | Desktop 唯一可发布的 `go.mod` pin；尚无任何 Host Contract Tag 或 GitHub Release |

## 3. 审核范围

1. **DT-00～DT-08 设计包全文**（`48a60a2` 修改的 10 个文档，核心为 7 份专项与总路线文档）。
2. **既有 6 项审查意见核实（`DT-DR-01`～`DT-DR-06`）**，逐项对照 Desktop（`5721539`/`48a60a2`）与 Core（`6180347`、`d0e631d`、`e1b169e`、`wt/core-host-desktop-baseline-design`、`bench/evidence/host-contract-v1-independent-review-20261201`）一手源码与 Git 事实。
3. **产品与工作台架构专项审核**：Cognitive Workspace、Extensible Workbench、Desktop Plugin Platform、IDE 开源组件复用（对照 Devin、T3 Code、Orca、Paseo、VS Code 与 Core 既有源码研究）。
4. **Host Migration 专项审核**：4 项映射冲突重分类、`ResolveThread` / `Debug` / `ToolPermissions` / 未知状态 / 错误码 / 事件重放 / 生命周期边界。
5. **Owner 决策包 Q1～Q5 独立评估与唯一推荐**。
6. **测试与验收治理审核**：对照 `lc-testing` 风险驱动原则、`REVIEW_LEDGER.md` 与 `ACCEPTANCE_MATRIX.md`。

## 4. 报告入口

| 文件 | 内容 |
|---|---|
| [DT_ROADMAP_INDEPENDENT_REVIEW.md](DT_ROADMAP_INDEPENDENT_REVIEW.md) | 总体裁决、架构审核、产品设计审核摘要、Host 迁移审核、测试治理审核、DT-00～DT-08 逐包裁决与准入矩阵、Q1～Q5 唯一推荐 |
| [DT_ROADMAP_FINDINGS.md](DT_ROADMAP_FINDINGS.md) | 完整 Finding Ledger：`DT-DR-01`～`DT-DR-06` 核实结论 + Neon 独立发现 `DT-NEON-F01`～`DT-NEON-F10`（含 13 项标准证据字段、责任归属与非缺陷产品建议索引） |
| [PRODUCT_DESIGN_RECOMMENDATIONS.md](PRODUCT_DESIGN_RECOMMENDATIONS.md) | Cognitive Workspace、Extensible Workbench、Desktop Plugin Platform、IDE 复用与交互体验的深度替代方案、改进前后对比、成本与优先级 |
| [README.md](README.md) | 本索引与审核边界说明 |

## 5. 已知限制与未验证项

- **未执行运行态/打包验证**：本轮按授权为纯只读设计审核，未重新运行 Go 全量套件、Vitest、Playwright、Wails 打包应用（`scripts/ui-probe`）或真实 `lldb-dap`/输入法测试；相关数值（如 VS Code 探针内存 +492/+505 MiB、7.3 MiB 编辑器 chunk、155 条验收矩阵）引用自仓库已有实测记录（`VSCODE_PROBE.md`、`module-3-ide/DESIGN.md`、`ACCEPTANCE_MATRIX.md`）。
- **未修改或运行 Core 未提交代码**：未在 `wt/core-host-contract-v1` 上运行 `go test`，也不对该工作树中正在编写的 HP-P1C 代码质量作任何验收背书。
- **外部开源组件体积评估**：关于 Shiki（`shiki/core` + `shiki/engine/javascript`）替代 `monaco.editor.colorize` 的体积与渲染优势基于其公开架构及与当前 `package.json`（27 个 `@codingame/monaco-vscode-*` 包、7.3 MiB 编辑器包）的对照，尚未在 `frontend/` 中安装实测精确打包字节数（列为 `DT-03b` 实施前 15 分钟验证项）。
- **本机实机体验（MANUAL_UAT）**：VoiceOver、搜狗/中文输入法组合态、`m1-s4` 间歇拖动失败（`M2-L04`/`M2-L12`）与 ProMotion 帧率未在本轮实测。
- **Finding 修订责任声明**：按照工作区 `AGENTS.md`（Review ownership and finding closure），本轮由 Gemini Neon 新发现并登记的 `DT-NEON-F01`～`DT-NEON-F10`（以及经本轮独立证实并扩展的 `DT-DR-01`～`DT-DR-06` 修订项）由发现方承担后续文档修订与核验责任；因本轮仅授权只读设计审核，实际修订待总体规划者与 Owner 统一授权后执行。
