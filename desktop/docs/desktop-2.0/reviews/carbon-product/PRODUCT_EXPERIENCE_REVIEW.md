# LumenCortex Desktop 2.0 — 真实产品体验专项审核报告（Carbon Max）

> 候选基线：`feat/desktop-2.0-dt-implementation` @ `a19cf2cc653028bd1064377ed5a9ad04f6702a16`（tree `f3d1d1e0640b56aaa129622e23067801fd31d696`，生产代码主要基线 `063c445`）。  
> 审核者：Gemini Carbon Max（独立产品设计与桌面交互架构视角；不重复 Neon 架构审核，不重审 Core）。

---

## 一、总评：距离成熟 ADE 的真实坐标

### 1.1 一句话判断

**LumenCortex Desktop 2.0 已经超越“套壳 CLI / 工程调试后台”阶段，具备了高完成度的原生 macOS 桌面壳、诚实的认知数据契约与清晰的 Agents / IDE 双透镜骨架；但在“日常编码—对话—审阅—修改”高频闭环的最后一公里上，仍存在 3 项直接破坏阅读与协作安全感的产品阻断（`PRODUCT_BLOCKER`）和 8 项零 Core 依赖即可显著提质的真实体验缺陷（`UX_DEFECT`），尚不能称为成熟的日常主力 ADE。**

### 1.2 已经做得很出色、应当坚定保留的资产

1. **视觉克制与原生桌面质感（Lumen Glass 2.0）**：40px 紧凑统一标题栏、28px 控件同基线、5 级同心圆角、低噪语义色、深浅主题高对比度（含 Shiki 对比度色板替换后 ≥ 4.67:1），整体精致度明显高于多数开源桌面壳（如早期 T3 Code / 通用 Electron 仪表盘）。
2. **双模式状态保留与 Active Worktree Tether**：`ModeStack` 切换不丢草稿/终端/滚动，Tether 将 IDE 的文件树、搜索、SCM、LSP 状态栏统一系留到会话对应的 Worktree 检出（并在切换失败时绝不静默错配），这是 LC 相比普通 IDE 插件与聊天壳的核心结构优势。
3. **诚实的认知与安全边界**：首批 DT 实施果断移除了伪造上下文 %、虚构美元花费和危险的 `EditingPanel`；`HB-UNK-01` 将未知状态独立归类；`FilesPanel` 只读呈现租约；`IdeStatusBar` 切工作区零 Core 冗余读取。工程纪律非常扎实。
4. **双栖调试器的信息收敛**：Run and Debug 侧栏里底部原生挂出 `Agents` 暂停小节，点击直达时间线边界调试，且 Monaco 断点槽、暂停行箭头与调试控制台在 1440 / 560 宽下均保持清晰无溢出。

### 1.3 对早期 Carbon 个人设计观点的独立复盘（不护旧）

基于真实实现，我明确推翻自己早期 Carbon 评审（`aa3fb3c`）中的三项旧主张，确认当前生产实现更成熟：
- **标题栏高度 40px 优于早期 Carbon 42px**：实测 macOS 紧凑统一工具栏交通灯中心在 `y=20`，40px 原生对齐比 42px 更稳健。
- **IDE 文件 Tab 归属编辑器组优于早期 Carbon“标题栏放 IDE Tab”**：真实 1024px 实测证明标题栏承载命令中心 + Tether 检出段更清晰，文件留在编辑器组符合 VS Code 肌肉记忆且零拖动区坍塌。
- **`⌃⌘1 / ⌃⌘2` 优于早期 Carbon `⌘E`**：避免了与 macOS 原生“用所选内容查找”冲突。

### 1.4 横向对标：与 Devin、Orca、Paseo、T3 Code、现代 IDE 的真实差距

| 维度 | 标杆产品的成熟做法 | LC Desktop (`a19cf2c`) 现状 | 差距本质（独立可修 vs Core 依赖） |
|---|---|---|---|
| **对话与交付阅读** | **Devin / T3 Code**：富 Markdown（表格/有序列表/引用）、代码块带行号与长块折叠、正文与交付摘要不重复 | 回复与 `ThreadOutcome` 卡片**整段双份重复渲染**（`m3-shiki` 10 块为证）；手写 84 行 `Markdown.tsx` 压扁所有表格与有序列表；代码块无行号且 420px 嵌套滚动陷阱 | **100% Desktop 独立可修**（最高 ROI） |
| **IDE ↔ Agent 协作闭环** | **Devin / Cursor**：任意文件/Diff 选区一键 `⌘L`（带鼠标入口）、跨工作树自动对齐或警示、审阅文件一键跳转 IDE | `⌘L` 仅支持 Monaco 纯文本、无工具栏按钮、**跨工作树切换 Tab 时摘录芯片静默泄漏无提示**；Agents 变更页与文件面板**无“在 IDE 中打开”** | **100% Desktop 独立可修** |
| **代码审阅与交付** | **Devin / GitHub / Orca**：Diff 占屏 ≥ 65%、可折叠交付头、词级行内差异、按组批量暂存 | Agents 变更页交付清单 327px 不可折叠 + 底部表单 140px，**Diff 仅剩 268px（29.8%）**；实红`还原`按钮喧宾夺主；IDE SCM 无“全部暂存” | **100% Desktop 独立可修**（全文件双侧 Diff 待 `CORE-REQ-18`） |
| **认知差异化价值** | **LC 独有愿景**：用历史经验反例与证据新鲜度主动防踩坑 | 反例藏在默认关闭的 Inspector 第二/三层；页面直出 `record_checked` / `needs_revision` 等后端原词；`sourceRef` 全为不可点击死文本 | **100% Desktop 独立可修**（真实 Token 分段待 `CORE-REQ-16a`） |
| **IDE 完整度** | **VS Code / Zed**：编辑器可写、实时诊断波浪线、跳转定义、正则搜索、分支管理 | 编辑器只读（`CORE-REQ-02`）；**Core 已有磁盘态 `GetLSPDiagnostics` 却只藏在 Agents 设置表单里，未接入 Monaco 波浪线**；搜索清空 `<2` 字留脏结果 | 磁盘态 LSP 诊断与搜索清理 **Desktop 立即可修**；写入/补全/正则/分支属 **Core 依赖** |
| **后台长程与断连重连** | **Paseo / Orca**：关闭窗口任务照跑、多工作区守护进程接管 | Embedded 模式关窗停跑，等待 Core HP-P1C 独审 → HP-P2 Daemon | **明确 Core 依赖**（不在 DT-07 越权处理） |

---

## 二、七大产品域逐项深度审核

### 2.1 Application Shell（§6.1）

**观察证据**：[01-agents-home-1440-dark.png](screenshots/01-agents-home-1440-dark.png)、[05-ide-editor-cmdL-quote-1440-dark.png](screenshots/05-ide-editor-cmdL-quote-1440-dark.png)、[06-ide-responsive-1024-dark.png](screenshots/06-ide-responsive-1024-dark.png)、[07-agents-narrow-560-dark.png](screenshots/07-agents-narrow-560-dark.png)；源码 `AppShell.tsx`、`WorkspaceChrome.tsx`、`WorkspaceTopbar.tsx`、`IdeStatusBar.tsx`、`Composer.tsx`。

- **做得好的部分**：
  - 40px 标题栏 + 28px 同高控件 + 96px/48px 拖动保留区 + Tab 溢出 24px 渐隐与关闭锁宽（`shell-s4` 行为验证），达到了原生桌面水准。
  - `IdeStatusBar` 24px 紧凑克制，只在 IDE 显示、切回 Agents 保持挂载隐藏零 Core 读取，且 `只读` 已从 `FileEditor` 顶栏移至状态栏消除重复。
  - `ModeSwitch` 在 `<1100px` 自动退化为图标 + Focus Pulse 徽标，极省横向空间。
- **发现的真实问题**：
  1. **双 `Composer` 全局快捷键监听器碰撞（`CP-F06`，P2）**：`WorkspaceChrome` 用 `ModeStack` + `keptInspector` 保持 Agents 与 IDE 双方常驻挂载，而 `Composer.tsx:151-165` 直接在 `window` 上绑定了 `keydown` 监听 `⌘/` 与 `⌘⇧M`。用户访问一次 IDE 后切回 Agents，按 `⌘⇧M` 会同时打开隐藏态 IDE 面板与前景 Agents 的模型选择器，按 `⌘/` 会被后挂载的隐藏态 IDE Composer 抢走焦点。
  2. **1024px–1180px 下 IDE 三栏并行挤压主编辑器（`CP-F12`，P3）**：`AppShell.tsx:32` 将 `AGENT_PANEL_DOCK_MIN` 设为 `1024`，`SIDEBAR_DOCK_MIN` 设为 `880`。实测 1024×900 下（[06-ide-responsive-1024-dark.png](screenshots/06-ide-responsive-1024-dark.png) 与 `test-failed-1.png`），Rail(52) + Sidebar(216–264) + AgentPanel(344) 吃掉 624px+，中间 Monaco 代码区仅剩 **350–400px**，几乎每行 Go 代码都在函数签名处横向截断。建议在 `1024–1180px` 区间采用“打开 AgentPanel 时自动折叠左侧栏（或将三栏同停靠门槛提至 `1180px`）”。
  3. **Agents 首页与侧栏的“需要你”排序不一致（`CP-F12`，P3）**：[01-agents-home-1440-dark.png](screenshots/01-agents-home-1440-dark.png) 左侧栏先排`等待确认`再排`失败`，主区首页先排`失败`再排`等待确认`，细微但造成双栏扫视跳动。
  4. **原生菜单与打包壳未验证限制**：`DT-01b` 的 `native-menu.json` 单源化与 12/11 校验在 Go/Vitest 已过，但真实 macOS 菜单栏点击与非焦点态 AppKit 毛玻璃需人工验收（`CP-U02`）。

---

### 2.2 Agents Workspace（§6.2）

**观察证据**：打包应用真实 WKWebView [03-shiki-dark.png](../../verification/runs/2026-12-01T23-32-11Z-m3-shiki/03-shiki-dark.png) + [report.json](../../verification/runs/2026-12-01T23-32-11Z-m3-shiki/report.json)；隔离浏览器 [01](screenshots/01-agents-home-1440-dark.png)、[02](screenshots/02-agents-thread-cognitive-1440-dark.png)、[03](screenshots/03-agents-changes-delivery-1440-dark.png)、[04](screenshots/04-agents-files-leases-1440-light.png)；源码 `ThreadWorkspace.tsx`、`ThreadOutcome.tsx`、`MessageItem.tsx`、`Markdown.tsx`、`Composer.tsx`、`ReviewWorkspace.tsx`、`TimelineView.tsx`。

- **专项核查结论：回复与交付卡片存在真实的整段重复渲染缺陷（`CP-F01`，P1 `PRODUCT_BLOCKER`）**
  - **事实证据**：
    1. 源码 `ThreadWorkspace.tsx:247` 渲染全部 `messages`（含最后一条 `assistant` 回复），紧接着第 276 行渲染 `ThreadOutcome.tsx:62-86`，无条件把 `session.final` 整段喂给 `<Markdown text={session.final} />`，**完全没有与最后一条助手消息去重**。
    2. 在真实 Core + 假模型跑出的打包应用探针 [m3-shiki/report.json](../../verification/runs/2026-12-01T23-32-11Z-m3-shiki/report.json) 第 40–131 行中，单轮 5 个代码块（`tsx/go/css/python/shellscript`）被渲染成**完全相同的 10 个代码块**（前 5 块在 `.msg-assistant`，后 5 块紧挨着在 `.result-block` 中整段重印！）。
    3. 在多轮会话夹具 [04-agents-files-leases-1440-light.png](screenshots/04-agents-files-leases-1440-light.png) 中，当第 2 轮已追问并展示 3 个代码块后，底部 `.result-block`（`最终结果`）反而回放了第 1 轮的旧文本 `Diff rows now keep their gutter width...`。
  - **严格区分**：合理的“交付摘要”（如变更文件数、检查状态、跳转按钮与一键复制）是有价值的；把**完全相同的长篇正文与多个代码块原封不动渲染两遍**是明确的重复渲染缺陷，直接毁掉内容优先的阅读体验。
- **手写 `Markdown.tsx` 严重拖累编码 Agent 阅读体验（`CP-F02`，P1 `PRODUCT_BLOCKER`）**：
  - `Markdown.tsx:1-84` 仅支持 `#` 标题、`-/*` 无序列表、行内 `` ` ``、`**` 与 3 反引号代码块；**完全不支持 Markdown 表格、有序列表（`1. 2.` 被 `paragraph.join(" ")` 挤成一整段）、引用块 `>`、斜体、链接与 4 反引号嵌套围栏**。现代编码 Agent 极频繁使用表格汇报文件改动清单与测试矩阵，当前全部沦为不可读的竖线乱码串；此外 `MessageItem.tsx:125` 将用户消息渲染为纯文本，导致 `⌘L` 发送后的代码围栏在用户气泡里以裸 ` ```go ` 原文堆积。
- **会话内跟进输入框占位文案误导（`CP-F07`，P2 `UX_DEFECT`）**：
  - `Composer.tsx:212` 在 `variant === "thread"` 时硬编码使用 `copy.startAnother`（中文`开始另一个任务` / 英文 `Start another task`），而右侧发送按钮 `aria-label` 却是 `copy.resume`（继续）。实机截图 [03-shiki-dark.png](../../verification/runs/2026-12-01T23-32-11Z-m3-shiki/03-shiki-dark.png)、[02](screenshots/02-agents-thread-cognitive-1440-dark.png)（甚至在运行中停止按钮旁！）与 [06](screenshots/06-ide-responsive-1024-dark.png) 全部显示`开始另一个任务`，直接违背用户心智。
- **Agents 变更页空间利用率倒置（`CP-F04`，P1 `UX_DEFECT`）**：
  - 如 [03-agents-changes-delivery-1440-dark.png](screenshots/03-agents-changes-delivery-1440-dark.png) 实测：`DeliveryChecklist` 占 **327px**（无整体折叠开关）+ `review-feedback` 91px + `review-footer` 49px + 工具栏与页眉，导致 **900px 窗口里真正看代码的 Diff 仅剩 268px（12 行代码，占比 29.8%）**。同时工具栏里实心红色 `还原`（`variant="danger"`）是全屏最刺眼元素，且工具栏直接拼出完整绝对路径 `/Users/demo/Projects/.lumencortex-worktrees/session-demo`。
- **Timeline / Agent Hub / Notebook 评价**：三栏式 Timeline 与 Agent Debugger 的交互结构清晰（见 `agent-debug-paused-1440-dark-zh.png`），支持按宽度自动降级为中/窄覆盖层；Notebook 视图按 `executionEnabled` 能力显隐，定位合理。但从 Conversation 切到 Timeline 才能看到多子 Agent 进展，存在不必要视角切换（见 `INN-05`）。

---

### 2.3 Cognitive Workspace（§6.3）

**观察证据**：[02-agents-thread-cognitive-1440-dark.png](screenshots/02-agents-thread-cognitive-1440-dark.png)、[04-agents-files-leases-1440-light.png](screenshots/04-agents-files-leases-1440-light.png)、[07-agents-narrow-560-dark.png](screenshots/07-agents-narrow-560-dark.png)；源码 `ThreadIntro.tsx`、`ThreadProgress.tsx`、`ThreadSignals.tsx`、`WindowPane.tsx`、`ContextInspector.tsx`、`context-inspector.ts`、`FilesPanel.tsx`、`session-phase.ts`。

逐条回答 §6.3 的 7 个核心判断问题：

1. **用户能否快速理解 Agent 当前行为？** —— **基本可以，但存在冗余与首屏滚动遮挡。** `ThreadProgress` 在运行中显示了当前工具与步数（`正在：shell · 第 4 步 · 1 子 Agent`），但无 workflow 步名时把`执行中`重复写了两次（[02](screenshots/02-agents-thread-cognitive-1440-dark.png)）；另因打开会话默认滚到底部，`ThreadIntro` 及其末端的 `SignalChips`（检查 1/2、请求/Token）常被滚出视野顶部。
2. **是否存在技术名词过多的问题？** —— **明确存在（`CP-F08`，P2）。**
   - `ContextInspector.tsx:39` 直接用 `<code className="ctx-word is-raw">{node.status}</code>` 未做本地化，在中文界面直出 **`needs_revision`、`validated`、`included`、`waiting_gate`、`failed`**（实测 7 处！）。
   - `ContextInspector.tsx:107` 提示文案把 Core 内部字段名 **`record_checked`** 直接写给终端用户阅读，且顶部 160px 充斥“不会授予权限或完成任务”“此 Core 版本暂不提供 Token 窗口分段”两段免责式工程说明。
   - `FilesPanel.tsx:253` 直接把租约持有者显示为原始 ID `session-running`，未映射到会话标题。
3. **认知能力是否形成真正的用户价值？** —— **目前只兑现了一半。** `ContextInspector` 对 `experience_counterexample`（经验反例）与 `stale`（已过期）用红/琥珀色高亮卡片置顶，视觉辨识度很好；**但存在两大断层**：① 主对话区（Inspector 默认关闭）对存在反例告警零提示，绝大多数用户根本看不到；② 所有 `sourceRef`（如 `internal/store/migrations`、`cognition:x-sqlite@3`）全是**不可点击的死 `<code>` 文本**，看得到却跳不过去。
4. **是否重复已有状态、Timeline 或审批信息？** —— **主区克制较好，但 `ContextInspector` 内部与 `ThreadProgress` 有小幅重复。** 取消独立 40px 监控栏非常正确，未与 Focus Pulse/审批卡冲突；但 `ContextInspector` 中同一反例节点既出现在`关注项`，又在下方`经验记忆`原样重复渲染了一遍（[02](screenshots/02-agents-thread-cognitive-1440-dark.png) 右栏）。
5. **上下文和证据的组织是否直观？** —— **整体清晰，需倒置首屏信息权重。** `任务 / 文件 / 上下文 / 证据 / 运行` 五页边界清楚，`HostMemorySection` 正确归位“运行”页且绝未冒充上下文 %，`HB-UNK-01` 未知态干净隔离；但“上下文”页顶部应把高信号的`关注项`（反例/过期验证）放到最上面，把“重置上下文”与未支持提示折叠/下移，而不是先看 160px 灰色说明再滚下去看反例。
6. **哪些信息应默认可见，哪些按需展开？**
   - *默认可见*：当前阶段、正在执行的工具/步数、等待审批/失败行动带、**存在反例/过期证据时的 1 枚低噪提示芯片**、以及完成后紧凑的交付结果条。
   - *按需展开*：完整 `ContextGraph` 来源分组、拒绝候选数与快照版本号、检查产物原文、宿主运行内存（`Health`）与历史检查点。
7. **在窄 IDE `AgentPanel`（~340px）中是否仍然清晰？** —— **整体可读，但有两点失焦。** `@container thread` 正确在 `<680px` 隐去用量、`<480px` 隐去检查芯片，零横向溢出（[06](screenshots/06-ide-responsive-1024-dark.png)）；但 340px 面板里未受信任项目提示框（~110px）+ `ThreadProgress` 双行重复`执行中` + `开始另一个任务` 占去过多首屏空间。

---

### 2.4 IDE Workspace 与端到端核心用户路径评估（§6.4）

**核心用户路径端到端实测**：
`打开工作区 → 浏览文件 → 打开代码 → 选中代码 → ⌘L → Agent Composer → 讨论修改 → 查看变更与交付证据`

| 步骤 | 实际观察与焦点/视觉反馈 | 现状评分与断点 |
|---|---|---|
| **1. 打开工作区 & 浏览文件** | Command Center + Explorer 树键盘导航完整（`↑↓←→ Enter Space`），Git 脏标清晰，Tether 明确标示当前检出 | **良好**。缺口：从 Agents 切来时无法一步带入特定文件（缺 `Open in IDE`，`AC-S-08`）。 |
| **2. 打开代码（Monaco 只读）** | 懒加载流畅、TextMate 主题贴合 Lumen Glass、黏性滚动与断点槽专业；`只读` 与 `行/列` 移入状态栏清爽 | **中上**。**重大零 Core 缺口（`CP-F05`）**：Core 已有磁盘态 `GetLSPDiagnostics`，但编辑器零波浪线、零诊断计数；面包屑纯静态不可点；无 `⌘L` 工具栏/右键入口。 |
| **3. 选中代码 → `⌘L` → Agent Composer** | 实测选 `runtime.go:16-20` 按 `⌘L`：自动展开/聚焦 AgentPanel 输入框，出现诚实摘录芯片并带修订号 tooltip（[05](screenshots/05-ide-editor-cmdL-quote-1440-dark.png)） | **存在 `PRODUCT_BLOCKER`（`CP-F03`）**：① **跨工作树静默泄漏**——在 `项目检出` 摘录代码后，切 AgentPanel 到 `Worktree lumencortex/demo` 会话，芯片原样留在新会话输入框且**零工作树失配警告**（[06](screenshots/06-ide-responsive-1024-dark.png) 实锤）；② `quotes` 未按会话隔离；③ IDE `DiffEditor` 内按 `⌘L` 无效；④ 芯片不可点击预览或回跳代码行。 |
| **4. 讨论修改** | 发送时将摘录以 Markdown 围栏拼入用户消息，Agent 在面板内执行 | 用户气泡纯文本显示裸 ```` ```go ```` 围栏不够整洁；Agent 回复若含表格/有序列表被 `Markdown.tsx` 压扁（`CP-F02`）；结束后正文与 `最终结果` 双份重复（`CP-F01`）。 |
| **5. 查看变更与交付证据** | IDE SCM 列表单文件 Diff + 暂存/提交可用（[08](screenshots/08-ide-scm-patch-1440-light.png)）；完整交付清单在 Agents“变更”页 | **体验割裂**：① IDE SCM 缺**全部暂存 / 全部取消暂存**（Agent 改 12 个文件需点 12 次等 12 次刷新）；② Untracked 新建文件在 Diff 里只给死胡同空态，未就地放“打开文件”主按钮；③ 搜索框删空或 `<2` 字时旧结果滞留（`SearchView.tsx:121`）；④ IDE 内看不到交付清单摘要，切去 Agents 变更页后 Diff 又被压至 268px 且无法一键回跳 IDE。 |

**结论**：LC 的 IDE 骨架已经远远超过“把 Monaco 塞进窗口”——Tether、Editor Groups、Monaco 复用、Run and Debug、状态栏都像真正的 IDE；但在 **LSP 诊断入编、`⌘L` 跨工作树护栏与多入口、SCM 批量操作、以及 IDE ↔ Agents 双向跳转** 补齐之前，开发者仍会在两个模式间反复手动寻路。

---

### 2.5 Debugger 专项审核与 9 例失败根因定性（§6.5）

#### 2.5.1 9 例 `run-debug.spec.ts` 失败 + `shell-s4` 失败精确分类

通过源码核查与隔离单项复现（`plate: paused at 1024 (dark)`，失败截屏见实证分析），结论**百分之百明确**：

| 失败项 | 精确分类 | 实证根因 | 是否真实 UI 回归 |
|---|---|---|---|
| **`run-debug.spec.ts` 全部 9 例 `plate:` 失败** | **测试选择器缺陷（Test Harness Bug）**，受 `DT-01e` 24px 状态栏视口微移放大，**非**截图基线过期（该 spec 并未调用 `toHaveScreenshot`）、**非**真实布局回归 | `run-debug.spec.ts:110` `settled(page)` 断言 `code(page).locator(".view-line span span:not(.mtk1)").first().toBeVisible()`。Monaco 对**空行**（如 `runtime.go` 第 14 行）渲染无 class 的零宽高 `<span></span>`，恰好匹配 `:not(.mtk1)`，Playwright 判定为 `hidden` 致 5s 超时。失败瞬间的实际截屏显示：代码已 100% 语法着色、断点槽/暂停行箭头/变量树/调用栈/Agents 小节/状态栏全部完整无错位。 | **否（0 处 Debugger UI 回归）** |
| **`shell-s4 › Reset Layout` 间歇失败** | **不稳定测试选择器缺陷** | `shell-s4.spec.ts:232, 239` 使用 `page.getByRole("textbox").first()`，DOM 中侧栏筛选输入框（`ThreadsSidebar.tsx:74`）排在主区 Composer 之前，导致断言错误命中侧栏筛选框或随布局状态漂移。 | **否** |

**建议修复（不直接改代码，交 DT-07 Batch 1）**：① 将 `run-debug.spec.ts:110` 改为 `.view-line span span[class*="mtk"]:not(.mtk1)`；② 将文档图版生成（写盘到 `docs/desktop-2.0/module-4-debug/screenshots/`）与常规 Playwright 回归断言分离，避免跑回归测试顺带污染受追踪文档图片；③ 将 `shell-s4.spec.ts:232,239` 改为显式定位 `.composer textarea`。

#### 2.5.2 Agent Debugger 与 Program Debugger 信息层次评价

- **一致与亮点**：两类调试统一采用“状态点 + 文字词（绝不单靠颜色）+ 明确归属（`由你控制` / `Agent 控制`）+ 安全退出确认（终止/分离/取消）”，且 Run and Debug 侧栏底部的 `Agents` 小节把被暂停的子 Agent 直接桥接到时间线视图，是极具差异化的双栖调试体验。
- **小幅体验短板**：
  - `DebugSessionBar` 顶部`由你控制`与下方工具栏图标完整，但在 1024px 下无悬停时 5 个纯图标按钮密集；
  - 调试控制台中程序输出缺失（`CORE-REQ-14`）与启动后停留 `configuring`（`CORE-REQ-15`）已诚实写明原因，属明确 Core 依赖；
  - 从 IDE 侧栏点击暂停的 Agent 跳去 Agents 时间线继续后，缺少一键返回 IDE 调试现场的快捷返回提示（只能用 `⌃⌘2`）。

---

### 2.6 Shiki 与代码阅读体验（§6.6）

不重新选型（Shiki 预编译 JS 引擎已通过有限性能与 WKWebView 门禁）。基于 `CodeBlock.tsx`、`ReviewDiffViewer.tsx`、`highlight.ts`、`thread.css` 及深浅主题实屏（[03-shiki-dark.png](../../verification/runs/2026-12-01T23-32-11Z-m3-shiki/03-shiki-dark.png)、[03](screenshots/03-agents-changes-delivery-1440-dark.png)、[04](screenshots/04-agents-files-leases-1440-light.png)）：

- **优势**：深浅主题对比度扎实（实测最低 4.67:1 浅 / 4.99:1 深），零 Monaco/Worker 泄露入 Agents 模式，`ReviewDiffViewer` 按双侧拼文保持多行注释/字符串着色不断裂。
- **真实阅读短板（`CP-F11`，P2）**：
  1. **无行号**：对话代码块缺失行号槽，开发者难以与 Agent 指称“看上面第 14 行”。
  2. **长代码块嵌套滚动陷阱且无折叠/展开**：`thread.css:197` 固定 `max-height: 420px; overflow: auto`，滚轮滑过对话流时极易被长代码块截留滚动，同时无法一键“展开全部 / 收起为预览”。
  3. **复制按钮本地化缺失**：`CodeBlock.tsx:34` 硬编码英文 `aria-label="Copy code"` 且缺 `title` 与文字反馈。
  4. **Patch Diff 缺词级行内差异（word/char diff）**：整行绿/红高亮在单变量名或参数微调时需肉眼逐字符比对。
  5. **语言降级影响记录**：C++ 与 Ruby 因语法首次执行超主线程预算被排除而按纯文本显示（`highlight.ts:44-45`），对后端 C++/Rails 用户阅读体验有可感知下降，但当前降级策略安全诚实（且在 `shellscript` 简单两行片段中仅 2 token 着色偏素，属 TextMate 语法特性）；同时 WebKit `< 17`（未装 Safari 17+ 的旧 macOS 12–13 及更早）全部降级纯文本已在文档如实写明。

---

### 2.7 Visual, Motion & Responsive（§6.7）

实测覆盖 **1440 / 1024 / 820 / 560** 四档宽度、深浅双主题及 **~340px IDE `AgentPanel`**：

- **做得好的**：
  - 全档宽度（`1440 / 1024 / 820 / 560`）实测 `overflowX === 0`，零水平滚动条泄漏。
  - 圆角严格受架构测试约束无字面量越界，边框层级克制（0.5px `--line` + 内容框清晰两层材质），浅色与深色主题气质统一。
  - `Reduce Motion` 规范严谨（`tokens.css` 过渡时长归零避免 `visibility` 丢焦点）。
- **需修复的视觉与可访问性细节**：
  1. **对话正文与用户气泡字号倒挂（`CP-F11`）**：`DESIGN_SYSTEM.md` §7 规定对话正文为 `--text-md`（14px），`.msg-user-bubble` 用了 14px，但 `.thread-markdown`（占 85% 阅读量的助手回复！）在 `thread.css:170` 实际用了 `--text-sm`（13px）。
  2. **560px 窄窗隐藏助手消息操作按钮（`CP-F11`）**：`thread.css:217` `@media (max-width: 560px) { .msg-assistant .msg-action { display: none; } }`，导致 560px 窄窗下无法复制或记住助手答复（已实测 `msgActionDisplay: "none"`）。
  3. **变更页视觉层级倒置（`CP-F04`）**：实红 `还原` 按钮视觉权重盖过所有正常审阅与提交操作。
  4. **混合语言 ARIA 与原始错误**：`ReviewWorkspace.tsx:95,106` 硬编码 `"Diff scope"` / `"Diff layout"`；`FilesPanel.tsx:140,262` 目录读取失败仍直出原始错误串。
  5. **已记录但未闭合的动效/UAT 项**：IDE 终端打开时开合侧栏超帧预算（P3 既有记录）、WKWebView 真实毛玻璃观感与中文 IME 组字均列于 `MANUAL_UAT_REQUIRED`。
