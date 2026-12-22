# LumenCortex Desktop 2.0 — Carbon 产品体验与创新专项审核（总索引）

> **独立审核声明**：本目录由 **Gemini Carbon Max**（独立首席产品设计师、ADE 产品专家、桌面应用交互架构师）在隔离审核工作树 `wt/desktop-2.0-carbon-product`（分支 `review/desktop-2.0-carbon-product`）中基于精确实现候选完成，**未修改任何生产代码、未修改 Core、未触碰待审实施分支、未更新任何测试快照、未删除任何工作树或分支**。
>
> **客观立场**：虽曾参与 Desktop 2.0 早期创新评审（[reviews/carbon/](../carbon/README.md)），本轮完全以当前真实代码与实机界面表现为依据独立判断，不维护历史个人观点（对早期建议中已被更优实现证伪的部分如实承认并采纳当前更优方案）。

---

## 一、审核对象与精确候选身份

| 项 | 核实值（2026-12-02） |
|---|---|
| Desktop 仓库 | `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/LumenCortex-Desktop` |
| 待审实施分支 | `feat/desktop-2.0-dt-implementation`（工作树 `wt/desktop-2.0-dt-implementation`，干净且已推 `origin`） |
| **待审候选 Commit** | `a19cf2cc653028bd1064377ed5a9ad04f6702a16` |
| **待审 Tree SHA** | `f3d1d1e0640b56aaa129622e23067801fd31d696` |
| 生产代码主要基线 | `063c44543d57621840501f157bc584268980796e`（`a19cf2c` 相对 `063c445` 仅增探针脚本、文档与一处注释） |
| 设计定稿基线 | `a3c5fc0a41e7234969c6251ac27c34821dc0f3ad`（19 个后续提交，129 文件 `+5765 / -874`） |
| 本审核分支与工作树 | `review/desktop-2.0-carbon-product`（`wt/desktop-2.0-carbon-product`，自 `a19cf2c` 分出） |

---

## 二、实际运行环境、观察范围与未验证限制

本轮严格区分三类证据来源，**绝不将浏览器替身等同于真实原生窗口，绝不将部分验证或环境阻断标为完整 PASS**：

| 证据类别 | 实际环境与范围 | 能证明什么 | 明确未验证 / 限制 |
|---|---|---|---|
| **1. 源码静态审计** | `wt/desktop-2.0-carbon-product`（`a19cf2c`）全部 7 个产品域及 19 个 DT 新增提交 | 真实数据流、状态隔离、键盘监听、Markdown/Shiki/Monaco/LSP 接线与错误语义 | 不能代替真实 macOS 焦点、输入法与 VoiceOver |
| **2. 隔离浏览器实时交互观察** | Vite `127.0.0.1:34115/visual.html`（生产前端 App + 确定性内存 Core 夹具 `app-stub.ts`，**零真实付费模型调用、零连接 Owner 生产会话**），经 Chromium + Chrome DevTools MCP 实时交互与截图（覆盖 `1440 / 1024 / 820 / 560` 宽度、深浅双主题、`⌘L` 真实按键、Tether 切换） | 真实布局几何、响应式断点、`@container` 行为、Shiki 着色、Monaco 编辑器交互、`⌘L` 跨工作树泄漏复现、视觉对比度与空间利用率 | **非 WKWebView，非真实 Go/Core，非真实原生窗口交通灯与菜单栏** |
| **3. 定向单项 Playwright 诊断** | 仅运行 1 条 `run-debug.spec.ts` 用例（`plate: paused at 1024 (dark)`，未重跑全量、未改动任何快照） | 精确复现并定位 9 例 `run-debug.spec.ts` 失败的单一根因（`settled()` 第 110 行选择器命中 Monaco 空行 `<span></span>`） | 未修改测试或快照 |
| **4. 既有打包应用原生探针证据** | 审阅 `docs/desktop-2.0/verification/runs/2026-12-01T23-32-*`（基于 `063c445` + 本地 Core `6180347` + 本地假模型） | `m3-shiki` 5/5 与 `smoke` 5/5 在 macOS 27.0.1 WKWebView 下着色与对比度达标；**并直接暴露真实 Core 回复与交付卡片双份重复渲染（10 个代码块）** | ① 图像实为 WebView snapshot，原生 `screencapture` 失败；② `document.hasFocus(): false`；③ 仅测 5/25 门语言；④ `m3-tether`/`m3-panel`/`m3-editor`/`m2-a5` 因缺 macOS Accessibility 权限阻断（**未绕过 TCC，记为 `MANUAL_UAT_REQUIRED`**） |

---

## 三、核心裁决摘要

- **成熟度判断**：LumenCortex Desktop 2.0（`a19cf2c`）已是一套视觉精良、骨架清晰、边界诚实的 macOS 桌面工作台，在 **Active Worktree Tether、双栖调试（Agent + DAP）、交付门禁和只读认知诚实性** 上已建立鲜明优势；但**尚未达到“零摩擦日常主力 ADE”水准**。
- **问题统计（共 27 项）**：
  - `PRODUCT_BLOCKER`：**3 项**（P1：`CP-F01` 回复与交付卡片整段重复渲染、`CP-F02` 手写 `Markdown.tsx` 破坏表格与有序列表、`CP-F03` `⌘L` 跨工作树静默泄漏且缺会话隔离）
  - `UX_DEFECT`：**8 项**（2 P1 + 6 P2：`CP-F04` 变更页 Diff 挤压至 268px 与视觉倒置、`CP-F05` 已有磁盘态 Core LSP 诊断未接入 Monaco 编辑器、`CP-F06` 双 `Composer` 全局快捷键 `⌘/` `⌘⇧M` 碰撞、`CP-F07` 会话内占位文案“开始另一个任务”误导、`CP-F08` `ContextInspector` 暴露原始枚举且隐藏反例告警、`CP-F09` IDE 零 Core 依赖交互断点、`CP-F10` 9 例 Debugger 版面测试与 `shell-s4` 选择器缺陷、`CP-F11` 对话代码块阅读与窄屏复制缺陷）
  - `POLISH`：**1 项聚合（含 6 处精修，P3）**（`CP-F12`）
  - `INNOVATION`：**6 项**（`INN-01`–`INN-06`，全部零新增全局模式、零新增 Core 协议抢跑）
  - `CORE_DEPENDENCY`：**5 项**（`CP-C01`–`CP-C05`，归属明确，不要求 Desktop 越权自建）
  - `MANUAL_UAT_REQUIRED`：**4 项**（`CP-U01`–`CP-U04`，明确待 Owner 实机权限验收）

---

## 四、交付文档导航

| 文件 | 核心内容 |
|---|---|
| [PRODUCT_EXPERIENCE_REVIEW.md](PRODUCT_EXPERIENCE_REVIEW.md) | 7 大产品域逐项深度体验审核、Devin / Orca / Paseo / T3 Code / 现代 IDE 横向差距判断、Debugger 9 例失败根因裁决与早期 Carbon 观点复盘 |
| [PRODUCT_FINDINGS.md](PRODUCT_FINDINGS.md) | 全部 21 项问题/依赖/人工验收台账（`PRODUCT_BLOCKER` / `UX_DEFECT` / `POLISH` / `CORE_DEPENDENCY` / `MANUAL_UAT_REQUIRED`，逐项含 7 项必填证据与成本） |
| [PRODUCT_INNOVATION_PROPOSALS.md](PRODUCT_INNOVATION_PROPOSALS.md) | 6 项面向日常 ADE 闭环的轻量高价值产品创新方案（`INN-01`–`INN-06`） |
| [DT07_RECOMMENDED_SCOPE.md](DT07_RECOMMENDED_SCOPE.md) | **唯一推荐的 DT-07 第一批产品精修范围**（四分桶：应立即修复 / 可与 DT-04 并行 / 需 Core 后续阶段 / 不值得实施） |

---

## 五、本轮采集的代表性视觉证据（均在 `screenshots/`）

> **来源标注**：以下 8 张均为 **隔离浏览器 `visual.html`（Chromium + 确定性内存夹具 `app-stub.ts`）** 实时截屏；打包应用真实 WKWebView 证据见既有运行目录 [2026-12-01T23-32-11Z-m3-shiki](../../verification/runs/2026-12-01T23-32-11Z-m3-shiki/report.md)。

| 文件 | 视口与主题 | 关键实证内容 |
|---|---|---|
| [01-agents-home-1440-dark.png](screenshots/01-agents-home-1440-dark.png) | `1440×900` 深色 | Agents 新任务首页、侧栏与首页“需要你”排序差异、信任横幅与紧凑 40px 标题栏 |
| [02-agents-thread-cognitive-1440-dark.png](screenshots/02-agents-thread-cognitive-1440-dark.png) | `1440×900` 深色 | 进行中会话、`执行中` 双重重复、`开始另一个任务` 误导占位、`ContextInspector` 暴露 `record_checked` / `needs_revision` 与重复反例项 |
| [03-agents-changes-delivery-1440-dark.png](screenshots/03-agents-changes-delivery-1440-dark.png) | `1440×900` 深色 | Agents 变更页：不可折叠的 327px 交付清单把 Diff 压至 268px（29.8%）、高噪实红`还原`按钮、工具栏泄露绝对路径、Shiki Patch 高亮清晰 |
| [04-agents-files-leases-1440-light.png](screenshots/04-agents-files-leases-1440-light.png) | `1440×900` 浅色 | 浅色主题高对比度 Shiki 代码块、只读 `写入租约` 显示原始 `session-running` ID、不可点开的文件行，以及 `最终结果` 重复回放第 1 轮旧答复 |
| [05-ide-editor-cmdL-quote-1440-dark.png](screenshots/05-ide-editor-cmdL-quote-1440-dark.png) | `1440×900` 深色 | IDE 完整路径：Monaco 选区 + `⌘L` 摘录芯片 `runtime.go:16-20` + 焦点进入 AgentPanel + IDE 状态栏（且 `FileEditor` 顶栏缺 `⌘L` 可发现按钮） |
| [06-ide-responsive-1024-dark.png](screenshots/06-ide-responsive-1024-dark.png) | `1024×900` 深色 | **实锤复现 `CP-F03`**：切到 `lumencortex/demo` worktree 会话后，`项目检出` 的 `runtime.go:16-20` 摘录芯片静默泄漏且零失配提示；同时实测 1024px 三栏并排时中间编辑器被压至 400px |
| [07-agents-narrow-560-dark.png](screenshots/07-agents-narrow-560-dark.png) | `560×900` 深色 | 560px 窄窗响应式验证：零横向溢出、`@container` 隐藏用量芯片保留检查芯片，实证助手回复复制按钮在 `≤560px` 被 `display:none` 隐藏 |
| [08-ide-scm-patch-1440-light.png](screenshots/08-ide-scm-patch-1440-light.png) | `1440×900` 浅色 | IDE 浅色 SCM 与 Patch Diff：视觉层次清爽，但分组缺“全部暂存/取消暂存”，Diff 缺“向 Agent 提问”与 `⌘L` 选区支持 |
