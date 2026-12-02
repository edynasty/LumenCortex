# LumenCortex Desktop 2.0 — Carbon 产品体验 Finding 台账

> 审核基线：`feat/desktop-2.0-dt-implementation` @ `a19cf2cc653028bd1064377ed5a9ad04f6702a16`（tree `f3d1d1e0640b56aaa129622e23067801fd31d696`，生产代码 `063c445`）。  
> 分类词表严格遵循本轮要求：`PRODUCT_BLOCKER` / `UX_DEFECT` / `POLISH` / `INNOVATION`（详见 [PRODUCT_INNOVATION_PROPOSALS.md](PRODUCT_INNOVATION_PROPOSALS.md)）/ `CORE_DEPENDENCY` / `MANUAL_UAT_REQUIRED`。  
> 成本等级约定：`S`（≤ 0.5–1 天，局部组件/样式/单测）、`M`（1–3 天，跨组件状态/交互/多测试）、`L`（> 3 天或跨仓契约联调）。

---

## 汇总统计

| 分类 | 数量 | ID 列表 |
|---|---:|---|
| **`PRODUCT_BLOCKER`** | **3** | `CP-F01`、`CP-F02`、`CP-F03` |
| **`UX_DEFECT`** | **8** | `CP-F04`、`CP-F05`、`CP-F06`、`CP-F07`、`CP-F08`、`CP-F09`、`CP-F10`、`CP-F11` |
| **`POLISH`** | **1**（聚合 6 项） | `CP-F12` |
| **`INNOVATION`** | **6** | `INN-01`～`INN-06`（见 [PRODUCT_INNOVATION_PROPOSALS.md](PRODUCT_INNOVATION_PROPOSALS.md)） |
| **`CORE_DEPENDENCY`** | **5** | `CP-C01`、`CP-C02`、`CP-C03`、`CP-C04`、`CP-C05` |
| **`MANUAL_UAT_REQUIRED`** | **4** | `CP-U01`、`CP-U02`、`CP-U03`、`CP-U04` |

---

## 一、`PRODUCT_BLOCKER`（影响核心用户流程，3 项）

### `CP-F01` — 回复正文与 `最终结果` 交付卡片双份整段重复渲染（含全部代码块）

- **分类**：`PRODUCT_BLOCKER`
- **实际观察**：每当 Agent 完成一轮任务，对话流既通过 `MessageItem` 渲染最后一条 `assistant` 消息，又紧挨着在底部通过 `ThreadOutcome`（`最终结果`）把 `session.final` 完整再渲染一遍；多轮追问后若 `session.final` 仍停留在前序回合，底部甚至会回放过时的第 1 轮文本。
- **证据**：
  - 源码：`frontend/src/components/thread/ThreadWorkspace.tsx:247, 276`；`frontend/src/components/thread/ThreadOutcome.tsx:62-86`（无条件 `<Markdown text={session.final} />`，零去重判断）。
  - 打包应用真实 WKWebView 证据：[verification/runs/2026-12-01T23-32-11Z-m3-shiki/report.json](../../verification/runs/2026-12-01T23-32-11Z-m3-shiki/report.json) 第 40–131 行与 [03-shiki-dark.png](../../verification/runs/2026-12-01T23-32-11Z-m3-shiki/03-shiki-dark.png)：单次含 5 个代码块的回复被渲染成完全一致的 **10 个代码块**（每块 token 数 `50/25/10/15/2` 精确重复两遍）。
  - 隔离浏览器多轮实证：[screenshots/04-agents-files-leases-1440-light.png](screenshots/04-agents-files-leases-1440-light.png)：第 2 轮已返回 3 个代码块后，底部`最终结果`仍重印第 1 轮文本 `Diff rows now keep their gutter width...`。
- **影响用户的具体场景**：用户在每次任务结束阅读长篇解释或多段代码示例时，必须忍受 2 倍页面高度的完全重复内容，视觉噪音大且误以为模型重复输出或前端卡死。
- **推荐修订**：① 在 `ThreadWorkspace` / `ThreadOutcome` 中将 `session.final.trim()` 与最后一条（及倒数几条）`assistant` 消息内容比对：一致时**不再重复渲染第二份正文**，改为在对话末渲染紧凑的**单行交付尾条**（完成态图标 + 复制最终答复 + 跳转`变更`与`交付清单`按钮）；② 仅当 `session.final` 与最近助手消息确实不同且不是旧轮残留（或历史消息尚未加载完）时，才展示独立 `result-block`。
- **优先级**：**P1**
- **预计实现成本等级**：**S**
- **是否需要 Core 协调**：**否**（纯前端判定与呈现，不改 Core 字段）

---

### `CP-F02` — 手写 `Markdown.tsx` 破坏表格、有序列表、引用块、链接与 4 反引号代码块

- **分类**：`PRODUCT_BLOCKER`
- **实际观察**：对话正文渲染器 `Markdown.tsx` 为 84 行极简手写正则切分器，不支持 GFM 表格、有序列表（`1. 2.`）、引用块（`>`）、斜体、链接、嵌套列表及 4 反引号围栏；所有表格行与编号列表行被 `paragraph.join(" ")` 压平成一整段无法阅读的纯文本。此外用户气泡（`MessageItem.tsx:125`）以裸文本渲染，导致 `⌘L` 发送后的代码围栏原文堆积在气泡内。
- **证据**：
  - 源码：`frontend/src/components/thread/Markdown.tsx:6-84`（第 27 行 `paragraph.join(" ")`；第 44/50 行仅检查 `startsWith("```")`；第 71 行仅匹配 `^[-*]\s+`）；`frontend/src/components/thread/MessageItem.tsx:122-133`。
  - 关联冲突：`frontend/src/app/hooks/useEditorSelectionQuotes.ts:119-122` 专门生成 ≥4 反引号围栏（`fenceFor`）以包裹含反引号的代码，但 `Markdown.tsx` 自身连 4 反引号都解析错误。
- **影响用户的具体场景**：编码 Agent 汇报修改文件表、测试结果矩阵、分步骤排障计划（`1. 2. 3.`）或文档/代码审查结论时，表格与编号步骤全部塌陷成乱码长段落，严重损害 ADE 的核心阅读与决策效率。
- **推荐修订**：引入成熟轻量的零运行时依赖/只读安全 Markdown 解析器（如 `marked` lexer 或 `markdown-it` 禁用原始 HTML，继续由 `CodeBlock` 承接 Shiki 高亮与自定义 React 渲染，严禁 `dangerouslySetInnerHTML`），完整支持 GFM 表格（带横向滚动容器）、有序/嵌套列表、引用块、斜体、安全外部链接与可变长度反引号围栏；同时对用户消息中的 `⌘L` 摘录区做折叠式摘录头美化呈现（仍明确标为“编辑器选区摘录”）。
- **优先级**：**P1**
- **预计实现成本等级**：**M**
- **是否需要 Core 协调**：**否**

---

### `CP-F03` — IDE `⌘L` 选区摘录缺乏按会话隔离与跨 Worktree 失配护栏，且缺发现入口与 Diff 支持

- **分类**：`PRODUCT_BLOCKER`
- **实际观察**：
  1. `useConversation.ts:63` 将 `useEditorSelectionQuotes()` 保存在组件级状态而未按 `sessionId` 分桶（不同于 `useComposerDraft`），切换 Agent Panel 会话 Tab 时，前一个会话里的摘录芯片**静默跟随到另一个会话的输入框**。
  2. `App.tsx:236-244` 执行 `⌘L` 时，不校验 IDE 当前检出（`shell.ide.checkout`）与 Agent Panel 目标会话检出（`panel.runtime`）是否一致，也无失配提示：用户从 `项目检出` 摘录代码后，切到运行于 `Worktree lumencortex/demo` 的会话，旧检出摘录悄无声息附在工作树会话里。
  3. `FileEditor` 顶栏（`editors.tsx:71-78`）与 Monaco 右键菜单均无“向 Agent 引用（`⌘L`）”按钮，鼠标用户零发现入口；IDE `DiffEditor` 中选中变更行按 `⌘L` 不起作用；芯片不可点击预览摘录内容或回跳代码行。
- **证据**：
  - 源码：`frontend/src/app/hooks/useConversation.ts:61-64`；`frontend/src/App.tsx:236-248`；`frontend/src/components/ide/editors.tsx:71-78`；`frontend/src/components/ide/code/CodeView.tsx:77-94`；`frontend/src/components/composer/SelectionQuotes.tsx:20-40`。
  - **实时复现截屏**：[screenshots/05-ide-editor-cmdL-quote-1440-dark.png](screenshots/05-ide-editor-cmdL-quote-1440-dark.png)（在 `项目检出` 选中 `runtime.go:16-20` 按 `⌘L`）→ [screenshots/06-ide-responsive-1024-dark.png](screenshots/06-ide-responsive-1024-dark.png)（点击 `Provider settings refactor` 切至 `Worktree lumencortex/demo` 后，原 `项目检出` 摘录芯片原样滞留于工作树会话输入框，DOM 实测 `hasMismatchWarning: false`）。
- **影响用户的具体场景**：开发者在多个 Worktree 并行任务间交叉读代码时，极易把主分支或 A 工作树的代码片段误发给 B 工作树的 Agent，引发错误改码或跨工作树混乱，削弱 Worktree Tether 原本建立的安全感。
- **推荐修订**：① 按 `sessionId || newDraftKey` 隔离 `quotes` 映射（与草稿 `useComposerDraft` 一致）；② 在 `SelectionQuotes` 芯片上对比 `quote.checkoutLabel` 与当前会话 `runtime`：失配时以琥珀色徽标显式标注`来自 项目检出 ≠ 当前 lumencortex/demo`，并提供一键“移除 / 切至对应会话”；③ 在 `FileEditor` 顶栏增加轻量`询问 Agent ⌘L`图标按钮，支持芯片点击展开只读摘录预览与回跳对应文件行，并扩展 `⌘L` 读取 `DiffEditor` 选区文本。
- **优先级**：**P1**
- **预计实现成本等级**：**S–M**
- **是否需要 Core 协调**：**否**（保持客户端摘录语义，绝不污染 `contextPaths` 或伪造 Core 引用）

---

## 二、`UX_DEFECT`（明确的交互或视觉缺陷，8 项）

### `CP-F04` — Agents“变更”页交付清单不可折叠压碎 Diff 至 268px，且实红`还原`按钮视觉层级倒置

- **分类**：`UX_DEFECT`
- **实际观察**：在 `1440×900` 窗口下进入 Agents“变更”页，顶部 `DeliveryChecklist` 自动展开未满足项占 **327px** 且无整体折叠按钮；底部 `审查意见`（91px，即使 Agent 正在运行禁用时仍整块占位）+ `提交/推送`（49px）又占 140px，导致核心 `ReviewDiffViewer` 仅剩 **268px（约 12 行代码，占屏 29.8%）**。同时工具栏中实心红色 `还原` 按钮视觉强度碾压 `暂存` 与 `应用到主工作区`，且工作树路径以完整绝对路径直出占满半行。
- **证据**：
  - 实时像素测量与截屏：[screenshots/03-agents-changes-delivery-1440-dark.png](screenshots/03-agents-changes-delivery-1440-dark.png)（`checklistH: 327`, `diffH: 268`, `feedbackH: 91`, `footerH: 49`）。
  - 源码：`frontend/src/components/review/DeliveryChecklist.tsx:81-114`；`frontend/src/components/review/ReviewWorkspace.tsx:80-120, 165-211`。
- **影响用户的具体场景**：开发者在 Agents 模式审阅 Agent 生成的代码改动时，只能在窄缝里反复滚动 12 行代码，且时刻面对刺眼红按钮干扰视线。
- **推荐修订**：① 给 `DeliveryChecklist` 增加一键折叠为 36px 紧凑摘要条（保留`满足 N · 未满足 M`与`应用到主工作区`按钮），且用户选中文件开始审阅 Diff 时可一键收起；② `还原` 按钮改为 `variant="ghost"`（悬停时显现危险红字，仍保留确认对话框）；③ 变更工具栏去除重复绝对路径（PageBar 已有 Worktree 胶囊，悬停看路径即可），并将无暂存文件时的提交/审查表单收紧或按需展开，使 Diff 可视高度 ≥ 520px（≥ 58% 屏高）。
- **优先级**：**P1**
- **预计实现成本等级**：**M**
- **是否需要 Core 协调**：**否**

---

### `CP-F05` — Core 已有磁盘态 LSP 诊断能力却困在 Agents 设置表单，未接入 IDE Monaco 编辑器

- **分类**：`UX_DEFECT`
- **实际观察**：Desktop 后端早已桥接 `GetLSPDiagnostics(sessionId, path)`（可按需唤醒对应语言的磁盘态 LSP 服务器并返回行/列/严重度/消息），但前端仅在 Agents Inspector → 运行 → `LSPSettingsPanel` 中提供了一个让用户**手工输入文件路径并点刷新**的表单；IDE 的 Monaco 编辑器（`CodeView.tsx` / `engine.ts`）零 `setModelMarkers` 调用，IDE 状态栏点击 `LSP` 也仅静默刷新状态。
- **证据**：
  - 源码：`internal/backend/lsp.go:83-105`；`frontend/src/components/inspector/LSPSettingsPanel.tsx:163-204`；`frontend/src/components/ide/code/engine.ts`（全文 0 处 `setModelMarkers`）；`frontend/src/components/ide/IdeStatusBar.tsx:144-154`（点击仅调 `refresh()`）；[screenshots/05-ide-editor-cmdL-quote-1440-dark.png](screenshots/05-ide-editor-cmdL-quote-1440-dark.png) 状态栏显示 `typescript-language-server` 但编辑器零诊断标记。
- **影响用户的具体场景**：用户在 IDE 中审阅 Agent 刚改完的文件时，即便后台语言服务器已配置，也看不到任何编译/类型报错波浪线与错误数，必须手切终端或去 Agents 侧栏手敲文件路径查诊断。
- **推荐修订**：在 `FileEditor` / `CodeView` 打开文件及检出 `revision` 刷新时（当该检出存在可用 LSP 服务器），按需调用既有 `bridge.lspDiagnostics(endpoint.session, path)`，通过 `monaco.editor.setModelMarkers` 渲染磁盘态 Error/Warning 波浪线；并将 `IdeStatusBar` 的 LSP 项升级为可点击弹出层，展示当前文件诊断列表（点击跳行）与服务器状态。明确标明为“磁盘态诊断”，不与 `CORE-REQ-06` 未保存缓冲区能力混淆。
- **优先级**：**P1**
- **预计实现成本等级**：**M**
- **是否需要 Core 协调**：**否**（完全复用现有 `GetLSPStatus` / `GetLSPDiagnostics`；未保存 overlay 与补全仍归 `CORE-REQ-06`）

---

### `CP-F06` — 双常驻 `Composer` 在 `window` 注册冲突快捷键监听器（`⌘/` 与 `⌘⇧M`）

- **分类**：`UX_DEFECT`
- **实际观察**：`Composer.tsx:151-165` 直接在 `window` 上注册全局 `keydown` 监听 `⌘/`（聚焦输入框）和 `⌘⇧M`（打开模型选择器）。由于 `AppShell` 通过 `ModeStack` 与 `keptInspector` 同时保持 Agents 与 IDE 的 `Composer` 处于挂载状态，用户访问 IDE 后切回 Agents，按 `⌘/` 与 `⌘⇧M` 会同时触发两个实例，隐藏态的 IDE 面板实例抢走焦点或后台弹窗。
- **证据**：
  - 源码：`frontend/src/components/composer/Composer.tsx:151-165`；`frontend/src/app/WorkspaceChrome.tsx:278-280`（`keptInspector` 保持双侧常驻）。
- **影响用户的具体场景**：键盘重度用户在 Agents 与 IDE 间切换一次后，`⌘/` 聚焦失效、`⌘⇧M` 行为异常，破坏统一键位体系的可预期性。
- **推荐修订**：移除 `Composer.tsx` 内的自建 `window.addEventListener("keydown")`，将 `⌘/` 与 `⌘⇧M` 收归统一键位表 `default-keybindings.ts` + `useWorkspaceCommands.ts` 按当前前景模式分发（或至少检查 `innerTextareaRef.current?.closest('[hidden], [inert], [aria-hidden="true"]') == null` 后再响应）。
- **优先级**：**P2**
- **预计实现成本等级**：**S**
- **是否需要 Core 协调**：**否**

---

### `CP-F07` — 现有线程底部跟进输入框误显示“开始另一个任务”

- **分类**：`UX_DEFECT`
- **实际观察**：在已打开的会话线程（包含正在运行中的线程和已完成线程）中，底部跟进输入框的占位符与 `aria-label` 显示为`开始另一个任务`（英文 `Start another task`），而提交该输入框实际执行的是**继续当前会话**（发送按钮标签也是`继续`）。
- **证据**：
  - 源码：`frontend/src/components/composer/Composer.tsx:212-213, 309-310`；`frontend/src/lib/i18n/app-copy.ts:855, 2726`。
  - 实屏证据：打包应用 WKWebView [03-shiki-dark.png](../../verification/runs/2026-12-01T23-32-11Z-m3-shiki/03-shiki-dark.png)；隔离浏览器 [02](screenshots/02-agents-thread-cognitive-1440-dark.png)、[04](screenshots/04-agents-files-leases-1440-light.png)、[06](screenshots/06-ide-responsive-1024-dark.png)、[07](screenshots/07-agents-narrow-560-dark.png)。
- **影响用户的具体场景**：用户想在当前会话追问或补充约束时，看到“开始另一个任务”会误以为提交会覆盖/新建会话，造成认知迟疑。
- **推荐修订**：新增独立文案键 `followUpPlaceholder`（中文：`继续此对话，补充要求或追问…`；英文：`Follow up on this thread…`；运行中可提示：`运行中可先起草跟进内容…`），不再复用 `startAnother`。
- **优先级**：**P2**
- **预计实现成本等级**：**S**
- **是否需要 Core 协调**：**否**

---

### `CP-F08` — Cognitive Inspector 直出后端英文枚举/字段名、首屏说明冗长、节点不可跳且反例未透出到主区

- **分类**：`UX_DEFECT`
- **实际观察**：
  1. `ContextInspector.tsx:39` 未翻译 `node.status`，实屏直出 `needs_revision`、`validated`、`included`、`waiting_gate`、`failed` 7 处英文原词；第 107 行说明文案直接夹带 `record_checked` 后端标识符。
  2. Inspector“上下文”页顶部先展示 160px 灰色禁用重置区与免责文案，高价值的`关注项`被挤到下半屏，且同一条反例在`关注项`与`经验记忆`重复展示两遍。
  3. 所有 `sourceRef`（文件路径、经验 ID）均为不可交互死文本；`FilesPanel.tsx:253` 租约持有人显示原始 `session-running` ID；当存在 `experience_counterexample` 时主对话区零提醒（Inspector 默认关闭）。
- **证据**：
  - 源码：`frontend/src/components/inspector/ContextInspector.tsx:39, 43, 107, 122-140`；`frontend/src/components/thread/ThreadSignals.tsx:90-120`；`frontend/src/components/inspector/FilesPanel.tsx:253`。
  - 实屏证据：[screenshots/02-agents-thread-cognitive-1440-dark.png](screenshots/02-agents-thread-cognitive-1440-dark.png)（右栏）、[screenshots/04-agents-files-leases-1440-light.png](screenshots/04-agents-files-leases-1440-light.png)（右栏 `session-running`）。
- **影响用户的具体场景**：非 Core 开发者的真实用户打开“上下文”页只觉得像内部数据库调试视图，无法一眼看到“有历史反例需核对”，也无法点路径跳代码，LC 最具差异化的认知资产被埋没。
- **推荐修订**：① 为常见 `node.status`（`needs_revision`/`validated`/`included`/`failed`/`waiting_gate` 等）补齐中英文映射，重写 `contextEvidenceHint` 消除 `record_checked` 术语并将其移至页脚信息图标 tooltip；② 将`关注项`置顶并避免在下方分组重复渲染已置顶项（或加轻标折叠）；③ 将文件类 `sourceRef` 做成可点击跳转 IDE 的按钮，将租约 `holder` 匹配映射为会话标题；④ 在主对话 `ThreadIntro` 信号区透出 1 枚轻量化`1 条反例`可点击芯片（仅当存在时出现）。
- **优先级**：**P2**
- **预计实现成本等级**：**S–M**
- **是否需要 Core 协调**：**否**（基于既有 `GetContextGraph` 与本地会话列表）

---

### `CP-F09` — IDE 与 Agents 跨视图高频交互断点（缺批量暂存、缺 `Open in IDE`、搜索清不掉、文件树不可点开）

- **分类**：`UX_DEFECT`
- **实际观察**：存在 5 处无需任何 Core 改动即可补齐的日常 IDE 体验断点：
  1. **IDE SCM 无“全部暂存 / 全部取消暂存”**（`ScmView.tsx:68-73`，[08](screenshots/08-ide-scm-patch-1440-light.png) 实证 `scmSectionHeaderButtons: 0`），Agent 改多文件时只能逐一点击等待串行刷新。
  2. **IDE 搜索删空留脏结果**（`SearchView.tsx:120-124`）：`if (query.trim().length < MIN_TYPED) return;` 未在清空输入时清除上次 `result`，且无清空 `×` 按钮与“全部折叠/展开”。
  3. **Agents 变更页、文件面板与 Worktree 胶囊缺“在 IDE 中打开”**（`ReviewWorkspace.tsx`、`FilesPanel.tsx:161`、`PageBar.tsx`，亦对应 `ACCEPTANCE_MATRIX.md` `AC-S-08` 未执行）：Agents `FilesPanel` 里文件行是不可点击的 `<span>`（实测 `fileRowsNonClickable: 4`），审阅完改动无法一键跳进 IDE 对应 Worktree 打开该文件。
  4. **Untracked 新建文件 Diff 空态死胡同**（`editors.tsx:238-242`）：点开 Agent 新建文件的 Diff 只看到“未跟踪文件没有差异”提示，缺少就地`打开文件`主操作按钮。
  5. **面包屑静态不可点**（`editors.tsx:27-39`）。
- **证据**：上述源码行号 + [03](screenshots/03-agents-changes-delivery-1440-dark.png)、[04](screenshots/04-agents-files-leases-1440-light.png)、[08](screenshots/08-ide-scm-patch-1440-light.png)。
- **影响用户的具体场景**：开发者在 IDE 和 Agents 之间来回审阅、暂存与查代码时步骤冗余、操作碰壁，感觉不像“一体双透镜 IDE”。
- **推荐修订**：补齐 SCM 组头全部暂存/取消暂存（串行或受控批调既有 `git.stage/unstage`）、清空搜索即清结果 + 清除钮、在 `ReviewWorkspace`/`FilesPanel`/`PageBar` 增加“在 IDE 中打开（自动系留该工作树）”并让 `FilesPanel` 文件行可点开、Untracked 空态内加`打开文件`主按钮。
- **优先级**：**P2**
- **预计实现成本等级**：**S–M**
- **是否需要 Core 协调**：**否**

---

### `CP-F10` — `run-debug.spec.ts` 9 例版面测试与 `shell-s4` 复位测试选择器缺陷（误报为历史失败）

- **分类**：`UX_DEFECT`（验收可靠性缺陷，非 Debugger UI 回归）
- **实际观察**：Playwright 249/259 中的全部 10 例失败均非产品 UI 退化：① `run-debug.spec.ts` 9 例 `plate:` 测试统一卡死在 `settled(page)` 第 110 行 `.view-line span span:not(.mtk1).first().toBeVisible()`，原因是 Monaco 对空行渲染无 class 的零宽高 `<span></span>` 命中 `:not(.mtk1)` 且被判定 `hidden`（加之 `DT-01e` 24px 状态栏将 `runtime.go` 首可见行从 13 行推至空行 14 行）；② `shell-s4.spec.ts:232,239` 的 `getByRole("textbox").first()` 命中侧栏筛选输入框而非主区 Composer。
- **证据**：
  - 源码：`frontend/visual-tests/run-debug.spec.ts:110`；`frontend/visual-tests/shell-s4.spec.ts:232, 239`。
  - 隔离单项实测日志：`14 × locator resolved to <span></span> - unexpected value "hidden"`，失败瞬间截屏证明代码已完全着色、Debugger 与状态栏布局零错位。
- **影响用户的具体场景**：CI/回归信号长期挂红 10 例，遮蔽未来真正的 Debugger 或 Shell 布局回归，并导致跑回归测试时意外覆写文档目录图片。
- **推荐修订**：① `run-debug.spec.ts:110` 选择器改为 `.view-line span span[class*="mtk"]:not(.mtk1)`，并将文档图版输出开关与常规断言解耦（如环境变量控制写盘）；② `shell-s4.spec.ts:232,239` 显式定位 `.composer textarea`。
- **优先级**：**P2**
- **预计实现成本等级**：**S**
- **是否需要 Core 协调**：**否**

---

### `CP-F11` — 对话代码块与窄屏阅读缺陷（无行号、420px 嵌套滚动陷阱、硬编码英文复制钮、正文字号倒挂、560px 藏复制）

- **分类**：`UX_DEFECT`
- **实际观察**：
  1. `CodeBlock.tsx:34` 硬编码 `aria-label="Copy code"`，缺少本地化与 `title` 提示，无行号槽。
  2. `thread.css:197` 固定 `max-height: 420px; overflow: auto` 形成嵌套滚动陷阱，既没有折叠/展开长代码块的开关，也未显示行数。
  3. `thread.css:170` 助手正文 `.thread-markdown` 用 `--text-sm`（13px），小于用户气泡 `.msg-user-bubble` 的 `--text-md`（14px），违背 `DESIGN_SYSTEM.md` §7（对话正文 14px）。
  4. `thread.css:217` 在 `≤560px` 直接把 `.msg-assistant .msg-action` 设为 `display: none`，窄窗下无法复制或记住助手答复。
  5. `ReviewDiffViewer` 仅整行着色，缺少词级/字符级行内差异高亮。
- **证据**：源码 `CodeBlock.tsx:12-48`、`thread.css:44, 170, 197, 217`；[07-agents-narrow-560-dark.png](screenshots/07-agents-narrow-560-dark.png)（实测 `msgActionDisplay: "none"`）。
- **影响用户的具体场景**：日常读 Agent 输出的长代码块、窄分屏窗口复制命令或代码、以及微调 Diff 审查时体验卡顿别扭。
- **推荐修订**：① 本地化 `CodeBlock` 复制按钮并加可见“复制/已复制”轻文字反馈、可选行号与长块（如 >30 行）默认折叠/一键展开（避免 420px 嵌套滚轮截留）；② 将 `.thread-markdown` 字体对齐 `DESIGN_SYSTEM.md` §7 的 `--text-md`（14px，面板窄变体可维持 13px）；③ 560px 窄窗保留紧凑可见的复制/记住操作而非 `display: none`；④ 为 `ReviewDiffViewer` 增轻量单行词级差异高亮。
- **优先级**：**P2**
- **预计实现成本等级**：**S–M**
- **是否需要 Core 协调**：**否**

---

## 三、`POLISH`（产品精修，聚合 1 项 / 6 处）

### `CP-F12` — 多处低成本交互与视觉精修（`ThreadProgress` 重复词、1024px 三栏挤压、首页/侧栏排序、ARIA 与错误文案、C++/Ruby 说明）

- **分类**：`POLISH`
- **实际观察与证据**：
  1. `ThreadProgress.tsx:25, 38` 无 workflow 步名时标题与状态同时渲染`执行中`（见 [02](screenshots/02-agents-thread-cognitive-1440-dark.png)、[06](screenshots/06-ide-responsive-1024-dark.png)、[07](screenshots/07-agents-narrow-560-dark.png)）；
  2. `AppShell.tsx:32` 在 1024–1180px 窗口同时停靠 Sidebar(216–264px) 与 AgentPanel(344px)，IDE 中间编辑器仅剩 350–400px（[06](screenshots/06-ide-responsive-1024-dark.png) & `test-failed-1.png`）；
  3. 侧栏与首页`需要你`排序规则不一致（[01](screenshots/01-agents-home-1440-dark.png)）；
  4. `ReviewWorkspace.tsx:95, 106` 硬编码英文 `ariaLabel="Diff scope"` / `"Diff layout"`；
  5. `FilesPanel.tsx:140, 262` 目录错误仍直出 Core 原文，未统一走 `RegionErrorBanner`；
  6. `highlight.ts:44-45` C++/Ruby 按纯文本降级体验诚实可接受（记录影响，不强扩语种以守主线程预算）；`ContextInspector` / `DeliveryChecklist` 中少量英文技术串（如 `ignored checks.e2e`）可做温和排版区分。
- **影响用户的具体场景**：高频使用中的细节毛刺与 1024px 笔记本小屏上的代码裁切感。
- **推荐修订**：合并 `ThreadProgress` 重复状态词（无步名时直接以`正在：tool · 第 N 步`为主行）；1024–1180px 打开 AgentPanel 时提供自动收起侧栏协同策略；统一“需要你”排序（待确认优先于失败，同级按时间倒序）；补齐 2 处中文 ARIA 与 `FilesPanel` 错误分类横幅。
- **优先级**：**P3**
- **预计实现成本等级**：**S**
- **是否需要 Core 协调**：**否**

---

## 四、`CORE_DEPENDENCY`（明确等待 Core 能力，绝不越权自建，5 项）

| ID | 能力与影响场景 | 证据与对应 `CORE-REQ` | 推荐修订（Desktop 侧边界） | 优先级 | 预计成本 | 需 Core 协调 |
|---|---|---|---|---|---|---|
| **`CP-C01`** | **IDE 编辑器写入、保存、新建/重命名/删除与 WriteLease 协同编辑**：当前编辑器只读，完成阅读与 `⌘L` 提问后无法在 IDE 内直接微调保存 | `CodeView.tsx:170` `readOnly: true`；`CORE-REQ-02`（Q4 已向 Core 立项 HP-P3） | Desktop 保持诚实只读，不自建无 CAS/Lease 的本地文件直写；Core 交付后按 `DT-03e` 接入 | P1 | L | **是（`CORE-REQ-02`）** |
| **`CP-C02`** | **IDE 全文件交互式 Monaco Diff**：当前仅能看截断 unified=3 补丁，审阅大型重构缺少上下文折叠与行内导航 | `editors.tsx:167-263`；`CORE-REQ-18`（Q5 已提请 HP-P3） | 严禁从截断 Patch 伪造双侧完整文件；先做 `CP-F04/F11` 轻量补丁增强，等 `CORE-REQ-18` 落地 `DT-03a` Phase 2 | P1 | M | **是（`CORE-REQ-18`）** |
| **`CP-C03`** | **真实单轮 Session Token 窗口分段、稳定 ContextGraph/Experience Host DTO 与权威验证/恢复投影**：当前“上下文”页无法显示真实模型窗口余量与压缩点 | `WindowPane.tsx:33`；`CORE-REQ-16a/b/c`（Q5 已拆分提请 HP-P3） | 严禁将 `Health` 进程内存冒充 Token 窗口；先做好 `CP-F08` 体验整理，等 `16a/b/c` 落地 `DT-02e` | P2 | M | **是（`CORE-REQ-16a/b/c`）** |
| **`CP-C04`** | **IDE 高阶检索、Git 分支/Hunk、未保存缓冲区 LSP 补全/跳转、回复实时流式到达与 DAP 完整输出** | `SearchView.tsx` 固定串、`ScmView.tsx` 7 操作、`M2-L18`、`DebugConsole` 无 stdout；`CORE-REQ-04/05/06/13/14/15` | 清晰标注能力边界，先落地零 Core 依赖的磁盘态诊断（`CP-F05`）与批量暂存（`CP-F09`） | P2 | L | **是（`CORE-REQ-04/05/06/13/14/15`）** |
| **`CP-C05`** | **Host Contract 迁移（`DT-04`）与 Daemon 关窗不中断运行（`DT-05`）** | Core HP-P1C 尚待独立验收；HP-P2 `HOLD`；`CORE-REQ-10` | 严格遵循 `DT-04.0` 独立验收精确 SHA 准入，不抢跑、不伪造 Daemon 通过 | P1 | L | **是（HP-P1C 独审 / HP-P2）** |

---

## 五、`MANUAL_UAT_REQUIRED`（受 TCC/硬件/焦点限制，绝不标为 PASS，4 项）

| ID | 必须人工实机验收项 | 实际观察与限制证据 | 影响场景 | 推荐验收动作 | 优先级 | 成本 | 需 Core |
|---|---|---|---|---|---|---|---|
| **`CP-U01`** | **4 个因 macOS Accessibility 权限阻断的打包应用探针**（`m3-tether`、`m3-panel`、`m3-editor`、`m2-a5`） | [verification/runs/2026-12-01T23-32-40Z-m3-tether-blocked/report.md](../../verification/runs/2026-12-01T23-32-40Z-m3-tether-blocked/report.md) 等 4 份报告均在首个真实输入处报 `no permission to post events` | 无法用本批次探针证明 DT 改动后真实原生窗口内的 Tether、AgentPanel、Monaco 编辑器与交付清单端到端无回归 | 在已获 Owner 授权辅助功能权限的交互终端会话重跑这 4 个探针（严禁绕过 TCC） | P1 | S | 否 |
| **`CP-U02`** | **真实原生窗口焦点态渲染、`screencapture` 窗口整帧、原生菜单栏与毛玻璃观感** | `m3-shiki` 与 `smoke` 报告均记录 `document.hasFocus(): false` 且 `/usr/sbin/screencapture` 失败，保留图像仅为 WebView snapshot | 焦点态选区色、失活窗口标题栏降噪、真实 macOS 原生菜单栏 12 项点击（`DT-01b`）与浮层毛玻璃未实屏验证 | Owner 前台打开打包 App 实测原生菜单栏点击、聚焦/失焦对比与真实窗口截图 | P2 | S | 否 |
| **`CP-U03`** | **V4 中文输入法（IME）组字与真实 macOS 全局/系统快捷键冲突** | `ACCEPTANCE_MATRIX.md` §4 登记 36 项 OWNER_CHECK（含 Monaco V4 IME、Composer/搜索框 IME、`⌘L`/`⌥⌘B`/`⌃⌘1/2`/`F5–F11`） | 中文输入法按回车确认候选词是否误发送消息、系统快捷键是否抢键、终端按键是否误截 | Owner 实机以中文拼音输入法在 Monaco、Composer、设置搜索与终端走查一次 | P1（写入前置） | S | 否 |
| **`CP-U04`** | **VoiceOver 无障碍朗读、ProMotion 流畅度与旧版 WebKit Shiki 降级核验** | Shiki 仅在 macOS 27.0.1 验证 5/25 门语法；VoiceOver 朗读与 `IDE 终端开合侧栏帧预算(P3)` 未实机复验 | 无障碍可用性与旧系统（WebKit < 17）纯文本降级稳定性 | 在 DT-07 集中收口期按 `MANUAL_UAT` 清单抽核（Shiki 剩余 20 门语言可由自动化探针补齐） | P3 | S | 否 |
