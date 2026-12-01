# DT-03 IDE 复用与产品补全计划

> 状态：DESIGN_COMPLETE（2026-12-01）；未实施。约束：`LC-D20`（Owner 2026-11-28：复用成熟开源组件，绝不自己重写一套 VS Code）、`LC-D13` 准入条件 C1–C6（[module-3-ide/DESIGN.md](module-3-ide/DESIGN.md) §2.4）、`LC-D15`（`CORE-REQ-02` 只读）、`LC-D16`（编辑器组与 Tab 归 LC）、Host 冻结决策 HP-16（PTY）、HP-17（LSP / DAP）。
>
> 本文回答：每个 IDE 表面用哪个现成组件、LC 自己留哪部分、下一步做什么、哪些等 Core。

## 1. 现状（源码事实，`5721539`；依赖见 `frontend/package.json`、`go.mod`）

| 表面 | 现在 | 组件 | 只读？ | 写入路径 | `LC-D20` |
|---|---|---|---|---|---|
| 文本编辑器 | `components/ide/code/engine.ts`、`CodeView.tsx` | `@codingame/monaco-vscode-api` 与 `monaco-editor` → `@codingame/monaco-vscode-editor-api@40.1.1`，TextMate / 主题 / 语言包 40.1.1（27 个 `monaco-vscode-*` 依赖） | 是（`readOnly: true`，`engine.ts:170`） | 无。内容经 `ReadWorkspaceFile` / `SessionReadWorkspaceFile`（`CORE-REQ-02` 读，Core 功能分支） | 合规 |
| 差异 | `components/ide/editors.tsx` `DiffEditor` → `review/ReviewDiffViewer.tsx` → `code/SyntaxLine.tsx` → `lib/syntax.ts`（72 行关键字着色） | **LC 自写** | 是 | Stage / Unstage / Revert 经 Core Git | **不合规**：`engine.ts:12` 已导入 diff 扩展，但全仓库没有 `createDiffEditor` 调用 |
| 对话代码块 | `thread/CodeBlock.tsx` → `lib/syntax.ts` | LC 自写着色 | 是 | — | **不合规**（同一着色器） |
| Explorer | `ide/ExplorerView.tsx`、`lib/useDirTree.ts` | LC 视图，数据来自 Core 目录列举 | 是 | 只有"在 Finder 中显示" | 合规（`LC-D20`：Explorer 是 Core 之上的 LC 视图） |
| Search | `ide/SearchView.tsx` | LC 视图，Core `SearchText`（`rg --fixed-strings`） | 是 | — | 合规；选项不足见 `CORE-REQ-04` |
| SCM | `ide/ScmView.tsx`、`review/useReviewState.ts` | LC 视图，Core `Git*` / `SessionGit*`（7 个操作） | Git 操作外只读 | Core | 合规；分支 / 拉取等见 `CORE-REQ-05` |
| 编辑器组与 Tab | `ide/EditorArea.tsx`、`EditorTabs.tsx`、`workbench/store` | LC Store（`LC-D16`） | — | — | 合规（`LC-D16` 的有意选择） |
| 状态栏 | **无** | — | — | — | 缺（设计见 [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) §4 #6） |
| 终端 | `inspector/TerminalPanel.tsx`（懒加载）、Go `terminal.go` | `@xterm/xterm ^6`、`@xterm/addon-fit`；Go `creack/pty v1.1.24` | 否（用户 shell） | Desktop 原生例外；工作目录限于工作区或 Core 给出的检出根；最多 8 个、2 s 结束宽限 | 合规；归属见 HP-16 |
| LSP | `app/hooks/useLSPController.ts`、`internal/backend/lsp.go` | Core 的 LSP 管理器（查询式） | 是 | — | 编辑器**不消费诊断**（`CORE-REQ-06`） |
| DAP | `ide/debug/*`、`internal/backend/dap_debugger.go` | Core 的 DAP 管理器；Desktop 只做界面 | — | 断点 / 步进是 Core 调用 | 合规；程序输出与状态见 `CORE-REQ-14` / `15` |
| 文件修订与系留 | `app/hooks/useTether.ts`、`ide/checkout-endpoint.ts` | LC | 是 | 经所选检出的 Core 端点 | 合规 |

**不经 Core 写文件的路径**（全部有意且已记录）：Notebook 导出到用户选择的 `.ipynb`（`execution_notebooks.go:283`，内容由 Core 授权、目标路径由原生对话框决定）；终端 shell；应用自身状态与 `localStorage` 界面偏好；探针构建的输出。**没有**编辑器保存路径。

## 2. 复用决策（逐项）

| 表面 | 决策 | 不做 |
|---|---|---|
| 文本编辑器 | 保持 VS Code 编辑器部件；编辑与保存只在 `CORE-REQ-02` 写入（CAS + WriteLease）获授权后接入，写入走 Core，编辑器只产生意图 | 不自写保存、不在前端判断冲突 |
| 差异 | **换成 VS Code 差异编辑器**（`monaco.editor.createDiffEditor`，组件已在依赖里）：IDE 差异、SCM 变更、审阅页三处共用一个 `DiffView` 包装；内容仍是 Core 给出的两侧文本 | 不再扩展 `ReviewDiffViewer`；`LC-D13` 规定它在替换前只修缺陷 |
| 对话代码块 | 用 `monaco.editor.colorize`（同一 TextMate 语法与主题，无编辑器实例）替换 `lib/syntax.ts`；首次需要时懒加载，未加载时显示无色等宽文本 | 不为对话代码块实例化编辑器（内存）；不保留第二套着色器 |
| Explorer / Search / SCM | 保留 LC 视图（`LC-D20` 明确 LC 负责）；只补 Core 已提供的能力；视觉与 VS Code 的密度对齐由 DT-07 处理 | 不引入 VS Code 的 Explorer / Search 视图部件（它们需要 VS Code 文件系统提供者，绕开 Core 的权限） |
| 编辑器组与 Tab | 保持 LC Store（`LC-D16`） | 不挂 `renderEditorPart` |
| 状态栏 | LC 宿主 + 声明式项（DT-01e） | 不挂 VS Code 状态栏部件（它的项来自 VS Code 服务，不是 Core） |
| 终端 | 保持 xterm.js；多终端（`RC-ENH-03`）在 DT-01c 面板表就位后做；进程归属等 HP-16 | 不自写终端模拟 |
| LSP 诊断 | 等 `CORE-REQ-06`（编辑器向 LSP：未保存缓冲区同步、诊断订阅）；到来后用 Monaco 的 `setModelMarkers` 显示，不建第二个 LSP 客户端 | 不在 Desktop 起语言服务器、不用 `monaco-languageclient` 直连（权限与进程归属在 Core，HP-17） |
| DAP | 保持现状，修 `CORE-REQ-14` / `15` 落地后的界面 | 不在 Desktop 起调试适配器 |
| 快捷键 | 沿用 C4：编辑器文本作用域归 VS Code，窗口 / 工作区作用域归 LC 键位表 | 不自写编辑器键位体系 |

## 3. 实施切片

| 切片 | 内容 | 验收 | 依赖 |
|---|---|---|---|
| DT-03a VS Code 差异编辑器 | `DiffView` 包装 `createDiffEditor`（只读、并排 / 内联切换、跟随主题、按需加载）；三处调用方换过去；`ReviewDiffViewer` 删除 | Vitest：模型生命周期（关闭 Tab 释放两个模型）；Playwright：`ide`、`scm`、`review` 现有用例 + 两套主题截图；打包应用：首次打开差异的等待与 RSS 增量不超过 C2 的上限 | 无 |
| DT-03b 对话代码块着色 | `colorize` 替换 `lib/syntax.ts`；删除 `lib/syntax.ts` 与 `SyntaxLine` | Vitest：未加载时无色文本、加载后有 token；Agents 首屏字节不增（C3）：对话页不得静态导入 Monaco | DT-03a 之后（共用懒加载入口） |
| DT-03c Explorer / Search / SCM 精修 | 只做缺陷与视觉对齐（行高、图标、焦点环、空状态），不加功能 | 现有 IDE Playwright；`visual-tests` 截图 | DT-07 视觉规范 |
| DT-03d 状态栏 | 见 DT-01e | — | DT-01 |
| DT-03e 编辑与保存 | 编辑器可写；保存 = Core CAS 写入 + WriteLease；冲突显示 Core 的 `edit.conflict` | 真实 Core Embedded 测试（保存、冲突、租约过期） | **Owner 授权 `CORE-REQ-02` 写入** + Core 实现；Host 能力 `files.write.cas.v1`（v1 定义但不支持） |
| DT-03f 编辑器内诊断 | `setModelMarkers` | 真实 LSP 的 Embedded 测试 | `CORE-REQ-06`、HP-17 |
| DT-03g 多终端 | 面板内多个终端 Tab | 资源回收：关 Tab 结束对应 shell，关面板不结束 | DT-01c；HP-16 裁决进程归属 |

## 4. 风险

| 风险 | 处理 |
|---|---|
| 差异编辑器增加内存 | 与文本编辑器共享服务，C2 上限照用；超出即不合入 |
| 中文输入法（C5） | 差异编辑器只读，不涉及组字；DT-03e 可写前必须重新通过 V4 Owner 验收 |
| 对话页误引入 Monaco 静态依赖 | DT-03b 加一个构建检查：Agents 入口 chunk 不含 `monaco` |
| 着色结果与现在不同 | 是预期的改进（TextMate 比关键字表准确）；视觉基线有意更新，评审看 diff |

## 5. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-12-01 | 建立：逐表面现状、复用决策、七个切片、风险 |
