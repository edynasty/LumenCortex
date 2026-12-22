# LumenCortex Desktop 2.0 — Carbon 产品创新提案（`INN-01`–`INN-06`）

> 定位：面向成熟 ADE 日常工作流的 **6 项高价值、低膨胀产品创新**。  
> **严格约束**：全部 6 项创新均 **零新增全局模式、零新增重型独立面板、零 Core 协议抢跑、零自建编辑器/终端内核**，完全建立在 LumenCortex 现有已交付组件（Active Worktree Tether、`GetContextGraph`、`GetLSPDiagnostics`、Monaco `CodeView`、`DeliveryChecklist`、`ThreadProgress`、`SelectionQuotes`）之上，精准补足“减少视图来回切换、放大 LC Cognitive 差异化、形成完整人机交付闭环”的最后几步。

---

## 总览表

| ID | 创新主题 | 解决的核心断层 | 复用现有组件 | 预计成本 | 需 Core 协调 | 推荐落地时机 |
|---|---|---|---|---|---|---|
| **`INN-01`** | 认知反例低噪透出与 `sourceRef` 可跳转 | 反例藏在默认关闭的 Inspector 中，看得到跳不到 | `ThreadSignals`、`ContextInspector`、`GetContextGraph`、`ide.openFile` | **S** | **否** | 可与 `DT-04` 并行 |
| **`INN-02`** | 双透镜无摩擦往返（`Open in IDE` + 工作树感知 `⌘L`） | Agents 审阅完找不到 IDE 入口；`⌘L` 跨 Worktree 静默串台 | `PageBar`、`ReviewWorkspace`、`FilesPanel`、`useTether`、`SelectionQuotes` | **S–M** | **否** | `⌘L` 护栏立即修；其余并行 |
| **`INN-03`** | 零 Core 磁盘态 IDE 诊断波浪线 + “让 Agent 修复诊断”闭环 | 已有 `GetLSPDiagnostics` 藏在手填表单，Monaco 零报错提示 | `CodeView`/`engine.ts`、`IdeStatusBar`、`bridge.lspDiagnostics`、`SelectionQuotes` | **M** | **否**（磁盘态） | 可与 `DT-04` 并行 |
| **`INN-04`** | 可折叠证据交付条 + Diff 行级评论直发 Agent | 变更页 Diff 被压到 268px；反馈需手打文件名与行号 | `DeliveryChecklist`、`ReviewDiffViewer`、`ReviewWorkspace` | **M** | **否** | 交付条折叠立即修；行级评论并行 |
| **`INN-05`** | `ThreadProgress` 子智能体快跳浮层（免切 Timeline 监管多 Agent） | 查看并行子 Agent 与暂停边界必须切离当前对话 | `ThreadProgress`、`c.subagents`、按需 `GetHubView`、`AnchoredPopover` | **S** | **否** | 可与 `DT-04` 并行 |
| **`INN-06`** | 去重式结构化交付尾条（取代整段重复 `ThreadOutcome`） | 对话末尾整段重印回复和 5 个代码块，且缺下一步行动入口 | `ThreadOutcome`、`ThreadWorkspace`、`useThreadSignals` | **S** | **否** | **应立即实施（随 `CP-F01`）** |

---

## 逐项详细提案（含 7 项必填字段）

### `INN-01` — 认知反例低噪透出与 `sourceRef` 可跳转（Cognitive Whisper）

- **分类**：`INNOVATION`
- **实际观察**：Core 的 `GetContextGraph` 已稳定输出 `experience_counterexample`（历史翻车反例）与 `stale`（过期验证），`ContextInspector` 也已将它们做成高辨识度卡片（[02-agents-thread-cognitive-1440-dark.png](screenshots/02-agents-thread-cognitive-1440-dark.png)）；但 Inspector 默认收起，主对话区对此零感知，且卡片里的 `sourceRef`（文件路径/来源）全部是不可点击的死 `<code>` 文本。
- **证据**：`frontend/src/components/thread/ThreadSignals.tsx:90-120`（未感知 `attention`）；`frontend/src/components/inspector/ContextInspector.tsx:43, 133`（纯 `<code>`）。
- **影响用户的具体场景**：Agent 正在修改 SQLite 迁移脚本，LC 认知图已匹配到“历史经验：SQLite 升级在隐式 rowid 上曾翻车”，但因为用户没手动按 `⌘I` 切到“上下文”页，该高价值警示全程隐身。
- **推荐修订 / 设计方案**：
  1. 在 `ThreadIntro` 既有 `SignalChips` 行（零新增独立横栏）仅当 Core 存在 `experience_counterexample` 或 `stale` 验证时，显示 1 枚轻琥珀/警示芯片（如 `▲ 1 条经验反例`），点击直接展开 Inspector 到“上下文”页并高亮该关注项。
  2. 在 `ContextInspector` 中将路径型 `sourceRef`（如 `internal/store/migrations`）渲染为可点击链接按钮，点击直接切至 IDE（自动系留该会话 Worktree）打开对应文件。
  3. 数据获取严守低开销：仅在会话打开或回合结束时点读一次 `GetContextGraph`（与 Inspector 共享单份轻缓存，不轮询、不碰 `StartHubEvents`）。
- **现有组件复用**：100% 复用 `SignalChips`、`ContextInspector`、`ide.openFile` 与 `useTether`。
- **优先级**：**P2**
- **预计实现成本等级**：**S**
- **是否需要 Core 协调**：**否**

---

### `INN-02` — 双透镜无摩擦往返：`Open in IDE` 与工作树感知 `⌘L` 闭环

- **分类**：`INNOVATION`
- **实际观察**：Active Worktree Tether 已能把 IDE 精准系留到工作树，但入口是单向的：从 IDE 可以按 `⌘L` 或点“在 Agents 中打开”去对话，但从 Agents 审阅变更（`ReviewWorkspace`）、浏览文件（`FilesPanel`）或点击 `PageBar` Worktree 胶囊时，**没有任何一键“在 IDE 中打开此文件/工作树”的入口**；反过来，从 IDE `⌘L` 摘录代码时，跨工作树切换 AgentPanel 会话会发生静默串台（`CP-F03`），且 `DiffEditor` 无法 `⌘L`。
- **证据**：`PageBar.tsx:48-70`、`ReviewWorkspace.tsx:127-148`、`FilesPanel.tsx:161`、`App.tsx:236-248`；[06-ide-responsive-1024-dark.png](screenshots/06-ide-responsive-1024-dark.png) 实锤串台。
- **影响用户的具体场景**：开发者在 Agents 模式审完 Agent 的改动想进 IDE 看上下文/打断点，或在 IDE Diff 页选中 5 行改坏的代码想直接 `⌘L` 问对应工作树的 Agent，都不得不手动切模式 + 对工作树 + `⌘P` 找文件。
- **推荐修订 / 设计方案**：
  1. **Agents → IDE 一步直达**：在 `ReviewWorkspace` 文件行/Diff 顶栏、`FilesPanel` 文件行与 `PageBar` `WorktreePill` 中增加`在 IDE 中打开`动作——点击后自动把 IDE Tether 切换/系留到该会话工作树，切入 IDE 并打开目标文件（兑现 `AC-S-08`）。
  2. **IDE → Agent 检出对齐护栏**：当 `SelectionQuotes` 中的 `quote.checkoutLabel` 与当前 AgentPanel 会话检出不一致时，芯片左侧显现琥珀色检出标签（`项目检出 ≠ lumencortex/demo`），并提供 1 键操作：`切至匹配工作树会话` 或 `以该检出新建对话`。
  3. **多源 `⌘L` 与芯片回跳**：除 Monaco 文本选区外，在 `DiffEditor` 与聊天 `CodeBlock` 中选区按 `⌘L` 也能摘录；点击已附芯片可弹出只读代码预览并带`跳至该行`按钮。
- **现有组件复用**：复用 `workbench.dispatch({ type: "setMode", mode: "ide" })`、`ide.pin`、`ide.openFile`、`SelectionQuotes`、`AnchoredPopover`。
- **优先级**：**P1**（其中按会话隔离与失配警示属 `CP-F03` 立即修；`Open in IDE` 与 Diff `⌘L` 可与 `DT-04` 并行）
- **预计实现成本等级**：**S–M**
- **是否需要 Core 协调**：**否**

---

### `INN-03` — 零 Core 磁盘态 IDE 诊断波浪线 + “让 Agent 修复诊断”一键闭环

- **分类**：`INNOVATION`
- **实际观察**：Core 已提供磁盘态 `GetLSPDiagnostics(sessionId, path)`，但当前被埋在 Agents Inspector → 运行设置里一个需要手填路径的调试表单中；IDE 编辑器零报错波浪线，状态栏点击 `LSP` 仅静默刷新。
- **证据**：`internal/backend/lsp.go:97-105`、`LSPSettingsPanel.tsx:163-204`、`IdeStatusBar.tsx:144-154`、`engine.ts`（0 处 `setModelMarkers`）。
- **影响用户的具体场景**：Agent 在工作树里修改了 Go/TS 代码，用户在 IDE 点开文件却看不出哪一行编译报错，必须另开终端跑 `tsc` / `go test` 再手工复制报错贴回 Agent。
- **推荐修订 / 设计方案**：
  1. 在 `FileEditor` 加载文件成功且当前检出存在已配置语言服务器时，异步读取 `bridge.lspDiagnostics(endpoint.session, path)`，调用 `monaco.editor.setModelMarkers(model, "lcx-lsp", markers)` 在代码里渲染真实的磁盘态红/黄波浪线与行内悬停报错说明。
  2. 在 `IdeStatusBar` 紧邻 `LSP` 展示当前文件计数（如 `⊗ 2  ▲ 1`，零错误时静默不占位）；点击弹出轻量 `AnchoredPopover` 列出诊断行（点击跳行），顶部提供 1 个高价值按钮——**`让 Agent 修复这 N 个问题`**，自动将诊断文件、行号、报错摘要与对应代码片段生成一条诚实的客户端 `EditorSelectionQuote` 送入 AgentPanel 输入框（用户确认后再发送，绝不静默发付费请求）。
  3. 明确标注“基于磁盘文件状态”，待 Core `CORE-REQ-06` 交付未保存 overlay 后无缝升级。
- **现有组件复用**：复用 `bridge.lspDiagnostics`、Monaco 原生 `setModelMarkers`、`IdeStatusBar`、`AnchoredPopover`、`useEditorSelectionQuotes`。
- **优先级**：**P1**
- **预计实现成本等级**：**M**
- **是否需要 Core 协调**：**否**（磁盘态零新增 Core 需求；实时编辑态归 `CORE-REQ-06`）

---

### `INN-04` — 可折叠交付摘要条 + Diff 行级评论直发 Agent

- **分类**：`INNOVATION`
- **实际观察**：Agents 变更页中 `DeliveryChecklist` 327px 常驻展开，将 Diff 压至 268px（[03](screenshots/03-agents-changes-delivery-1440-dark.png)）；下方 `审查意见` 虽支持针对当前文件发指令，但无法精确指向某个 Hunk 或某几行，开发者仍需手敲“把第 19 行到第 24 行改成…”。
- **证据**：`ReviewWorkspace.tsx:61-71, 165-189`、`DeliveryChecklist.tsx:81-114`、`ReviewDiffViewer.tsx:122-133`。
- **影响用户的具体场景**：代码审阅时既看不全上下文，提修改意见又像在写纯文本邮件，效率远低于 GitHub PR Review / Devin Review。
- **推荐修订 / 设计方案**：
  1. `DeliveryChecklist` 增加折叠态切换（折叠为单行 36px 胶囊条：`交付清单 · 满足 3 · 未满足 2 [展开详情] [应用到主工作区]`），选中文件看 Diff 时默认留出 ≥ 60% 视口高度给代码。
  2. 在 `ReviewDiffViewer` 的行号槽增加极轻的 `+` 悬停图标（与 GitHub PR 一致），点击（或 `Shift`-点选多行）自动在底部 `审查意见` 注入精确定位锚点（`ProviderSettingsPanel.tsx:19-24`）并聚焦输入框，发送时随反馈一并提交给当前会话。
  3. 为 `ReviewDiffViewer` 补齐轻量行内词级高亮（同一 hunk 内相邻删/增行做 token 级 LCS diff），大幅降低单字符改动审查成本。
- **现有组件复用**：完全基于既有 `DeliveryChecklist`、`ReviewDiffViewer`、`onSendInstruction`。
- **优先级**：**P2**（折叠条属 `CP-F04` 立即修；行级锚点与词级 diff 可与 `DT-04` 并行）
- **预计实现成本等级**：**M**
- **是否需要 Core 协调**：**否**

---

### `INN-05` — `ThreadProgress` 子智能体快跳浮层（免切视图监管多 Agent）

- **分类**：`INNOVATION`
- **实际观察**：多 Agent 协作时，主对话页的 `ThreadProgress` 只显示静态文本 `🤖 1 子 Agent`（[02](screenshots/02-agents-thread-cognitive-1440-dark.png)）；用户想知道这个子 Agent 在干什么、有没有停在审批/调试边界、或者点进去看它，必须先切走页面去三栏式 `时间线`（Timeline）或翻侧栏列表。
- **证据**：`ThreadProgress.tsx:45`（纯 `<span>` 不可点）；`ThreadWorkspace.tsx:199` 已有 `c.subagents` 与 `activeSubagents`。
- **影响用户的具体场景**：复杂任务委派 2–4 个子 Agent 并行调研/编码/测试时，主对话与子 Agent 之间上下文割裂，用户被迫在`对话`和`时间线`之间高频来回切换。
- **推荐修订 / 设计方案**：
  - 将 `ThreadProgress` 中已有的 `N 个子 Agent` 标签升级为可点击按钮，点击打开轻量 `AnchoredPopover`（零新面板、零常驻高度），展示每个子 Agent 的名称、当前状态（运行中 / 暂停边界 / 等待确认 / 已完成）、简要当前动作，并提供两个直达按钮：`查看子对话` 与 `在时间线调试`。点击打开浮层时才按需点查一次 `GetHubView`（绝不调用 `StartHubEvents`，不与时间线抢流）。
- **现有组件复用**：复用 `ThreadProgress`、`AnchoredPopover`、`c.subagents`、`onOpenSession` / `onSetRoute(..., "timeline")`。
- **优先级**：**P2**
- **预计实现成本等级**：**S**
- **是否需要 Core 协调**：**否**

---

### `INN-06` — 去重式结构化交付尾条（对话正文与交付动作清晰分离）

- **分类**：`INNOVATION`（同步彻底根治 `CP-F01`）
- **实际观察**：当前 `ThreadOutcome` 把 `session.final` 整段原样重印在最后一条助手回复下方，导致真实运行里 5 个代码块变 10 个代码块，且没有给用户任何“下一步去哪验货”的快捷动作。
- **证据**：`ThreadOutcome.tsx:62-86`；[m3-shiki/report.json](../../verification/runs/2026-12-01T23-32-11Z-m3-shiki/report.json) 10 代码块重复实证。
- **影响用户的具体场景**：Agent 跑完任务后，用户真正需要的是“读一遍排版清晰的最终回复 → 一眼看到改了几个文件、检查过没过 → 一键点开变更页或 IDE 验货”，而不是把整篇回答连带 5 个代码块再看第二遍。
- **推荐修订 / 设计方案**：
  - 当 `session.final` 与最近助手消息语义等价（`trim` 一致）时，**不重印正文**，改为渲染 1 条高信息密度的单行 **交付动作尾条**：
    `✓ 本轮已完成 · 检查 2/3 · [查看变更与交付清单] [在 IDE 中审阅] [复制最终答复]`
  - 仅当 `session.final` 确实是一份独立于最后回复的摘要（或因历史分页最后回复未在视窗内）时，才展开紧凑 `result-block` 呈现该摘要。
- **现有组件复用**：复用 `ThreadOutcome`、`useThreadSignals` 的 `checks`、既有路由切换回调。
- **优先级**：**P1**（作为 `CP-F01` 的最优落地方案，**应立即实施**）
- **预计实现成本等级**：**S**
- **是否需要 Core 协调**：**否**
