# LumenCortex Desktop 2.0 独立产品设计与交互架构评审总索引（Carbon Review）

> **独立评审声明**：本目录（`docs/desktop-2.0/reviews/carbon/`）由独立首席产品设计师 & 桌面交互架构师在隔离评审工作树 `wt/desktop-2.0-review-carbon`（分支 `review/desktop-2.0-carbon`）中完成，未修改任何生产代码、Core 仓库或主设计文档。  
> **核实冻结基线**：
> - Desktop 实现工作树 `feat/desktop-2.0-workbench` @ `74b6c444dee60b7f396f05a2c9e6792e7c194368`
> - Desktop 主干 `main` @ `4a6c2f3ebae95f7832f32f2bcac3471047fae508`（`go.mod` 钉住 Core `v0.1.4`）
> - Desktop 未合入集成分支 `integ/harness-final-desktop-20261111` @ `27880d8`
> - Core 主干 `main` @ `b21049cee148d9273313de2eadd4e2ad29bc10a1`
> - 本机基准对比：`/Applications/Devin.app`（`1.141.2` / `windsurf@3.14.30833`）+ `/opt/homebrew/bin/devin`（`3000.14.30821`）

---

## 交付文档导航（13 份专项规格）

| # | 文档 | 核心解答的问题 |
|---|---|---|
| 1 | [CARBON_PRODUCT_VISION.md](CARBON_PRODUCT_VISION.md) | 为什么 LC 最佳形态是 **One Runtime, Dual-Lens Cognitive Workbench（单一运行时 · 双透镜认知工作台）**，而非 Devin 翻版 |
| 2 | [CARBON_DEVIN_RESEARCH.md](CARBON_DEVIN_RESEARCH.md) | Devin Desktop 实机与文档 25 维实证调研（明确标注 `UNKNOWN` 与 `TCC -25211` 边界），6 项可学精华与 5 项必避糟粕 |
| 3 | [CARBON_INFORMATION_ARCHITECTURE.md](CARBON_INFORMATION_ARCHITECTURE.md) | 11 大 Shell 结构域、Object 层级、`42px` 标题甲板拓扑、4 档宽度断点适配及 `lcx-workbench:v2` 持久化模型 |
| 4 | [CARBON_FULL_PAGE_DESIGN.md](CARBON_FULL_PAGE_DESIGN.md) | **全部 15 个核心页面**的精确尺寸、组件树、视觉层次、完整 **8 态矩阵**与用户操作结果映射 |
| 5 | [CARBON_TAB_AND_NAVIGATION_DESIGN.md](CARBON_TAB_AND_NAVIGATION_DESIGN.md) | 保留标题行 Tab 但修复拖拽死区与胶囊失衡、分透镜 Tab 集、Preview Tab、`⌘\` 伴随分屏、拖拽状态机与冲突审计后键位表 |
| 6 | [CARBON_AGENTS_IDE_INTERACTION.md](CARBON_AGENTS_IDE_INTERACTION.md) | `⌘E` 分段透镜开关、Active Worktree Tether 自动系留、`48px` Activity Bar 视图分配、零隐藏 CoT 的三层 Agent 可观测体验 |
| 7 | [CARBON_DESIGN_SYSTEM.md](CARBON_DESIGN_SYSTEM.md) | **Lumen Precision Glass 2.0**：Dark/Light 全量色板（新增 `--lease` 与 `--evidence`）、排版、4px 间距、同心圆角校准与双密度系统 |
| 8 | [CARBON_MOTION_DESIGN.md](CARBON_MOTION_DESIGN.md) | 210ms 硬上限时长矩阵，**13 项核心动效场景 × 9 项严格参数表**及 WKWebView P95 ≤ 16.7ms 优化纪律 |
| 9 | [CARBON_SETTINGS_DESIGN.md](CARBON_SETTINGS_DESIGN.md) | Settings 6 大领域 IA、4 级作用域（含 `ADR-0013` Trust 门）、`⌘F` 即时搜索、显式 `SettingsDraftStore` 状态机与 `Agents` 目录收编 |
| 10 | [CARBON_COGNITIVE_UX_INNOVATIONS.md](CARBON_COGNITIVE_UX_INNOVATIONS.md) | **6 项 LC 独有创新**（Write-Lease 非锁死共编、Agent+DAP 双栖接管、Context Budget X-Ray、证据门禁交付台、Focus Pulse、`⌘L` 血统总线） |
| 11 | [CARBON_EXISTING_DESIGN_REVIEW.md](CARBON_EXISTING_DESIGN_REVIEW.md) | 对 `74b6c44` 15 项汇报现状逐条源码核实、四向归因对照表，以及与 **Go Core 11 个子系统**的逐项对齐与 `CORE-REQ-*` 提案 |
| 12 | [CARBON_RECOMMENDED_CHANGES.md](CARBON_RECOMMENDED_CHANGES.md) | 6 大类别（必保 / 必改 / 增强 / 删除 / 延期 / 新增）逐条 9 维度可执行修改意见 |
| 13 | [CARBON_IMPLEMENTATION_PRIORITY.md](CARBON_IMPLEMENTATION_PRIORITY.md) | 基于 `8V + 5R + 4T + 3E` 评分的 `M0 → M5` 工程路线图、Owner 门禁（`OD-01` / `CORE-REQ-02` / `OD-05`）与三层验收矩阵 |

---

## 核心决策摘要（一句话明确立场）

1. **产品形态**：**单一运行时 · 双透镜认知工作台**（`Agents` 监督透镜 + `IDE` 工艺透镜），以 **Active Worktree Tether** 绑定上下文。
2. **当前最大问题**：① `go.mod` 仍钉在 Core `v0.1.4` 卡住全部认知/调试/编辑能力；② `74b6c44` 标题行拖拽保留区缺失导致多 Tab 拖不动窗口 + `R2` 圆角膨胀失同心；③ `27880d8` 把运行时堆进巨型瀑布路由；④ `Agents` 配置误占活动栏、Settings 缺显式草稿与搜索。
3. **标题行 Tab 与模式切换**：**保留标题行单行 Tab**，但顶栏瘦身至 `42px`、硬锁 `96px` 拖拽保留、改用 `8px` 同心精雕矩形、分透镜拆开 Tab 集、用 `⌘\` 伴随分屏解决并排对比；使用顶栏分段开关 `[ Agents ｜ IDE ]` + **`⌘E`** 切换。
4. **IDE 完整度目标**：做成 **Zed 级锐利度的 Agent 原生工作台 IDE**（CodeMirror 6 + 写租约护栏 + Core LSP + 双栖调试 + 多终端），绝不克隆 VS Code 扩展生态与 Electron 多进程泥潭。
