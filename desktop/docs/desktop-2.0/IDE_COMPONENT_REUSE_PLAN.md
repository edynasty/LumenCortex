# DT-03 IDE 复用与产品补全计划（定稿版）

> 状态：**DESIGN_FINALIZED**（2026-12-01，审核后集中修订）；**未实施生产代码**。约束：`LC-D20`（复用成熟开源组件，绝不自己重写一套 VS Code 或自写语法高亮器）、`LC-D13` 准入条件 C1–C6（尤其 C2 内存上限、C3 防止 7.3 MiB 编辑器进 Agents 路径、V4 中文输入法）、`LC-D15`、`LC-D16`（编辑器组与 Tab 归 LC）、Host 冻结决策 HP-16（PTY）、HP-17（LSP / DAP）。

## 1. 现状核实（源码事实，`5721539` & Core `6180347`/`d0e631d`）

| 表面 | 现状 | 组件与契约事实 | `LC-D20` / 边界核实 |
|---|---|---|---|
| 文本编辑器 | `components/ide/code/engine.ts`、`CodeView.tsx` | `@codingame/monaco-vscode-editor-api@40.1.1` + 27 个 `monaco-vscode-*` 包；只读（`readOnly: true`），数据经 Core `ReadWorkspaceFile` / `SessionReadWorkspaceFile`（4 MiB 上限、修订 `Revision`、二进制拒绝）；仅 IDE 首次开文件时懒加载（7.3 MiB chunk，实测 C2 内存增量 +417.1 MiB） | 合规；写能力待 `CORE-REQ-02`（Q4 已立项）与 V4 中文输入法 Owner 验收 |
| Diff 差异（IDE / SCM / 会话变更） | `ide/editors.tsx`、`scm/ScmChangesView.tsx`、`review/ReviewWorkspace.tsx` → `ReviewDiffViewer.tsx` → `SyntaxLine` → `lib/syntax.ts` | **重要核实（`DT-DR-03`）**：① Core `GitDiff` / `SessionGitDiff`（`internal/repository/service.go:244-266`）仅返回 1 MiB 截断的 `--unified=3` 补丁文本，`ReadWorkspaceFile` 仅读工作区磁盘单侧，Core **无** `HEAD`/Index blob 读取、无重命名 `oldPath`、无未跟踪文件对比、无原子双侧快照；② `engine.ts:12` 导入的 `@codingame/monaco-vscode-diff-default-extension` 仅是 `.diff` 文件语法包，**不是** Diff Editor 服务，且 `TOKEN_COLORS` 无 `diffEditor.*` token | **语法高亮不合规（自写 72 行着色器）**；但在 Core 提供原子双侧接口（`CORE-REQ-18`）前，**禁止**从截断补丁伪造 Monaco Diff 双模型 |
| 对话代码块 | `thread/CodeBlock.tsx` → `lib/syntax.ts` | 自写 72 行关键字着色器 | **不合规**；同时**禁止**用 `monaco.editor.colorize` 替换——会于 Agents 首条含代码回复时运行时拉起 7.3 MiB Monaco + 2 个 Worker 击穿 C3（`DT-DR-03`） |
| `⌘L` 询问与选区引用 | `useWorkspaceCommands.ts:363`（仅聚焦 Composer，未携带选区）；`internal/backend/context.go`（`normalizeContextPaths` 用 `EvalSymlinks` 校验主工作区路径） | **重要核实（§3 #15）**：现有 `contextPaths []string` 与 `CreateSessionWithContext` **不支持**行范围、`revision` 或工作树路径（传入 `path:L1-L2@rev` 会被 `EvalSymlinks` 报错拒绝） | 可在 Track A 提前交付**诚实的编辑器选区引用芯片**，不塞入 `contextPaths`、不伪造 Core 权威引用身份 |
| Explorer / Search / SCM | LC 视图 + Core `ListDir` / `SearchText` / `Git*` | 遵循 Core 路径与权限边界 | 合规；扩展项待 `CORE-REQ-04` / `05` |
| 编辑器组与 Tab | `ide/EditorArea.tsx`、`EditorTabs.tsx`、`workbench/store` | LC Store 拥有（`LC-D16`），支持按 Worktree Tether 切换布局 | 合规 |
| 状态栏 | 尚未实现 | 见 `WORKBENCH_EXTENSION_DESIGN.md` §4.4（`DT-01e`） | 已修正 Tether LSP 与光标微 Store |
| 终端 | `inspector/TerminalPanel.tsx`（懒加载）+ Go `terminal.go` | `@xterm/xterm ^6` + `@xterm/addon-fit` + `creack/pty`（最多 8 个） | 合规；`DT-03g` 多终端作为 `TerminalPanel` 内部子 Tab 实施，不依赖取消的 `DT-01c` |
| LSP / DAP | Core 托管，Desktop 只做 UI | `useLSPController` 当前错绑 Agents `selected`（已在 `DT-01e` 修正）；编辑器内诊断待 `CORE-REQ-06`；DAP 待 `CORE-REQ-14/15` | 合规（HP-17） |

## 2. 定稿技术选型（关闭 `DT-DR-03` 的唯一推荐方案）

### 2.1 代码高亮：以 Shiki（JS 引擎）作为首选候选，先过有限可行性门禁

- **放弃 `monaco.editor.colorize`**：即使做动态 `import()`，编码 Agent 首条含代码回复即会在 Agents 模式下加载整个 7.3 MiB Monaco 引擎与 `TextMateWorker`/`EditorWorker`，在运行时彻底违背 `LC-D13` C3（Agents 零 Monaco）。
- **首选候选方案**：`shiki` 细粒度入口（`shiki/core` + `shiki/engine/javascript` + 常用语言 TextMate 语法按需 `import()` + VS Code 默认 `dark-plus`/`light-plus` 主题），封装为单一模块 `frontend/src/lib/highlight.ts`，**统一接管**：
  1. `thread/CodeBlock.tsx`（Agents 与 IDE 面板对话代码块）；
  2. `review/ReviewDiffViewer.tsx`（IDE Diff、SCM 变更、会话“变更”页三处补丁视图）。
  接入完成后**彻底删除 `frontend/src/lib/syntax.ts` 与 `components/code/SyntaxLine.tsx`**，消除第二套手写高亮器（完全合规 `LC-D20`）。
- **有限可行性验证门禁（不提前宣称性能已通过）**：在正式合入 `DT-03b` 前，须执行一次有界实测（≤ 2 小时，记录数据后方准入）：
  1. **打包体积**：检查 `vite build` 产物——Agents 首屏入口 chunk **不含 `monaco` 且不含全部语言语法包**；Shiki 核心 + JS 引擎独立按需 chunk 的 gzip 增量须保持在合理轻量级（预期 ≤ 200 KiB gzip，实测为准）；
  2. **冷启动与长对话渲染**：在包含 20 个不同语言代码块的会话与 1000 行 Unified Diff 上测量首次着色耗时与滚动帧率，确认零 Web Worker 启动、零 Monaco chunk 下载、未加载完成前同步回退为无色等宽文本不闪烁；
  3. **WKWebView 兼容性**：确认纯 JS 正则引擎（无 Oniguruma WASM）在 macOS WKWebView (`wails://`) 下零报错、中英文与深浅主题对比度正常；
  4. **退路**：若实测 Shiki JS 引擎对个别语法或 WKWebView 存在不可接受问题，立即停止并改评轻量替代（如 `prismjs` / `highlight.js`），**不退回 `monaco.editor.colorize`**。

### 2.2 Diff 差异：严格拆分“轻量 Patch Review”与“全文件交互式 Monaco Diff”

不再强行把所有差异视图塞进同一个无法提供双侧完整文本的 `createDiffEditor`：

| 层次 | 适用表面 | 数据输入 | 组件方案 | 准入条件 |
|---|---|---|---|---|
| **Layer 1：轻量 Patch Review** | 会话“变更”页（`ReviewWorkspace`）、SCM 快速变更（`ScmChangesView`）、当前 IDE 差异页 | 现有 Core `GitDiff` / `SessionGitDiff`（Unified Patch，如实保留截断、二进制、删除、未跟踪提示） | 保留 `ReviewDiffViewer`（139 行，已有分块渲染与 Unified/Split 切换），**升级为 Shiki 高亮**（可选后续加轻量行内 word-diff） | **零 Core 阻塞**（随 `DT-03b` 同步完成）；Agents 模式维持 0 MiB Monaco 税 |
| **Layer 2：全文件交互式 Monaco Diff Editor** | **仅限 IDE 模式**全文件对比（含未来 `DT-03e` 右侧可编辑 Diff） | 新正式 Core 需求 **`CORE-REQ-18`**（原子、有界双侧文件对比接口：区分 `staged`=`HEAD..Index` 与 `unstaged`=`Index..Worktree`，处理新增/删除/未跟踪/重命名 `oldPath`/二进制/4 MiB 上限，带单一快照 `snapshotRevision` 杜绝 Worktree Tether 下 TOCTOU 竞态） | 复用 IDE 已加载的 Monaco 引擎调用 `monaco.editor.createDiffEditor`，补齐 `engine.ts` 中 `diffEditor.*` 主题 token，严格遵循 C2 内存上限与关闭 Tab 释放双模型 | **阻塞于 `CORE-REQ-18`**；绝不从截断 Patch 伪造双侧模型 |

### 2.3 只读编辑器 `⌘L` 选区引用（Track A 前置规划，不伪造引用身份）

- **现状契约核实**：`internal/backend/context.go:14-105` 的 `normalizeContextPaths` 通过 `filepath.EvalSymlinks` 校验主工作区路径，且 `CreateSessionWithContext` 与 `composeFollowUpInput` 仅支持纯文件路径字符串数组 `contextPaths []string`。因此**绝不能**把 `path:L10-L25@rev` 塞进 `contextPaths`，也**绝不能**在前端伪造 Core 权威的 Task State `Reference` 身份。
- **诚实的两阶段设计**：
  1. **Track A 立即交付（零 Core 变更）**：
     - 在只读 `CodeView` 暴露受控选区读取器（返回当前非空选中文本、`startLine`、`endLine`）；当用户在 IDE 编辑器中按下 `⌘L`（`agent.ask`）时，除按 `LC-D12` 打开并聚焦右侧 Agent 面板 Composer 外，若存在有效选区，向 Composer 的局部草稿状态添加一个**“编辑器选区引用（Selection Quote）”芯片**：
       ```ts
       type EditorSelectionQuote = {
         id: string;
         path: string;          // 相对检出路径
         startLine: number;     // 1-based
         endLine: number;       // 1-based
         revision?: string;     // 来自 WorkspaceFile.Revision（只读观测值，非 Core 校验锁）
         checkoutLabel: string; // 来自 Active Worktree Tether（项目根 / 工作树名）
         snippet: string;       // 有界截断（如单条 ≤ 8 KiB / 200 行，最多 8 条）
       };
       ```
     - **诚实标注与序列化**：芯片明确以“选区摘录”样式与普通文件附件区分（悬停显示完整路径、行范围、观测修订短码与检出源，注明为客户端摘录）；用户提交消息时，由纯函数显式拼接进用户发送文本（含路径、行号、观测 `revision` 与代码块），让用户与 Core 均明确知道这是**用户随消息提交的代码引用文本**，而非 Core 持久化的权威上下文引用。
     - 若无选区，维持既有 `LC-D12` 行为（直接聚焦 Agent Composer）。
  2. **HP-P3 演进**：待 Core 在 `session_creation_context` / rich input 提供结构化引用字段后，将提交载体无感升级为 Typed Host DTO，UI 芯片交互不变。

## 3. 其余 IDE 表面复用边界（不变）

- **文本编辑器写能力（`DT-03e`）**：已由 Q4 正式向 Core 立项 `CORE-REQ-02` 写入（CAS + WriteLease）。Desktop 在 Core 契约落地且 Owner 完成 V4 中文输入法实机验收后开启可写模式，写入一律走 Core，冲突按 `edit.conflict` 呈现。
- **Explorer / Search / SCM**：保持 LC 视图，遵守 Core 路径/权限边界；Search 选项待 `CORE-REQ-04`，Git 分支/Hunk 待 `CORE-REQ-05`。
- **Editor Groups & Tabs / Status Bar**：保持 LC Store（`LC-D16`）与 LC 状态栏（`DT-01e`）。
- **Terminal / LSP / DAP**：保持 xterm.js（`DT-03g` 多终端作为 `TerminalPanel` 内部子 Tab，独立于取消的 `DT-01c`）；LSP 诊断待 `CORE-REQ-06` 后经 `setModelMarkers` 展示，不引入 `monaco-languageclient`；DAP 待 `CORE-REQ-14/15`。

## 4. 修订后的实施切片

| 切片 | 归属 / 状态 | 内容 | 门禁层级（D-L0～D-L4） | 依赖 |
|---|---|---|---|---|
| **DT-03b（Shiki）** | **Track A（首批）** | ① 先跑 Shiki JS 引擎有限可行性验证门禁；② 达标后以 `lib/highlight.ts` 替换 `CodeBlock.tsx` 与 `ReviewDiffViewer.tsx` 高亮；③ 删除 `lib/syntax.ts` 与 `SyntaxLine.tsx` | **D-L2** + 可行性实测报告（体积、耗时、Agents 零 Monaco/Worker 证明） | 无 |
| **DT-03-Quote（`⌘L` 选区引用）** | **Track A（首批）** | 只读 Monaco 选区读取 + Composer `EditorSelectionQuote` 芯片（路径/行范围/观测 `revision`/检出/有界代码）+ 显式消息序列化 | **D-L2**：`tsc` + 选区边界/截断/序列化 Vitest + IDE `AgentPanel` Playwright 行为测试 | 无 |
| **DT-03d（状态栏）** | **Track A 衔接** | 见 `WORKBENCH_EXTENSION_DESIGN.md` `DT-01e` | **D-L2** | `DT-01a/d` |
| **DT-03c（侧栏精修）** | P2 | Explorer / Search / SCM 行高、图标、焦点环与空状态精修 | **D-L2** | DT-07 视觉规范 |
| **DT-03g（多终端）** | P2 | `TerminalPanel` 内多终端子 Tab（关 Tab 杀对应 shell，关面板保活，沿用 8 上限） | **D-L2 / D-L3**（真实 PTY 生命周期测试） | 无（进程所有权迁移等 HP-16） |
| **DT-03a（IDE 全文件 Monaco Diff）** | `BLOCKED_BY_CORE` | IDE 内接入 `createDiffEditor` + `diffEditor.*` token + 模型释放生命周期 | **D-L3**（真实 Core 原子双侧读 + C2 内存检查） | **`CORE-REQ-18`** |
| **DT-03e（编辑与保存）** | `BLOCKED_BY_CORE` | 编辑器可写 + Core CAS/WriteLease 保存与冲突处理 | **D-L3**（真实 Core 并发/租约测试）+ **Owner V4 中文 IME** | **`CORE-REQ-02` 写入**（Q4 已立项）+ V4 |
| **DT-03f（编辑器内诊断）** | `BLOCKED_BY_CORE` | 消费 Core LSP 诊断并经 `setModelMarkers` 呈现 | **D-L3** | `CORE-REQ-06`、HP-17 |

## 5. 风险与控制

| 风险 | 处理 |
|---|---|
| Shiki JS 引擎体积或 WKWebView 表现不及预期 | 受有限可行性验证门禁约束，未实测达标前不合入，备选轻量高亮器而不回退到 `monaco.editor.colorize` |
| `⌘L` 选区引用误混入 `contextPaths` 或冒充 Core 引用 | 独立状态类型 `EditorSelectionQuote`，架构/单测断言绝不传给 `CreateSessionWithContext` 的 `paths` 参数，UI 显式标“选区摘录” |
| 未来 Monaco Diff 内存超 C2 | 仅限 IDE 内按需复用既有编辑器引擎，关闭 Tab 强制 `dispose` 双模型 |
| 中文输入法（C5 / V4） | Track A 所有功能均只读不涉编辑器组字；`DT-03e` 开启写入前必须先获 Owner V4 PASS |

## 6. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-12-01（初稿 `48a60a2`） | 建立：逐表面现状、复用决策、七个切片、风险 |
| 2026-12-01（Neon 审核后定稿） | 关闭 `DT-DR-03`：分离轻量 Patch Review 与 IDE 全文件 Monaco Diff（挂钩新 `CORE-REQ-18`）；取消 `monaco.editor.colorize` 改以 Shiki JS 引擎为首选候选并加有限可行性门禁；新增 Track A 诚实只读 `⌘L` 选区引用设计（核实 `context.go` 边界）；解耦 `DT-03g` 与取消的 `DT-01c` |
