# LC Desktop 现状审计（Desktop + Core）

> 基线、引用写法与证据等级见 [README.md](README.md) §2–§3。本文只陈述**读源码与运行只读命令能确认的事实**；没有启动应用，凡是"运行时会怎样"的陈述都标了 **[INF]**。
> 历史报告（`docs/reports/*`）未被当作当前事实使用。

## 0. 摘要

| # | 结论 | 影响 |
|---|---|---|
| 1 | **Desktop 钉住的是 Core `v0.1.4`，而 Core `main` 已领先 470 个提交**，公开 `Engine` 方法从 90 个增至 242 个。原设计依赖的事件存储、编辑修订（"CAS"）、DAP、Agent 调试、多 Agent 控制面，**全部只存在于 Core HEAD**，Desktop 目前一个都用不到 | 整个实施顺序由"何时发布新 Core 版本"决定（`OD-01`） |
| 2 | Core HEAD 的版本号仍是 `0.1.4-preview`，没有新 Tag；用 HEAD 编译 Desktop 适配层**失败**（1 处） | 升级不是改一行 `go.mod` |
| 3 | **Desktop 里没有代码编辑器**：没有任何编辑器依赖，也没有读写文件内容的桥接方法；Core 两个版本的公开 `Engine` 都没有面向宿主的读 / 写文件 API | IDE 模式是从零建设，不是"增强现有编辑器" |
| 4 | 应用外壳比原设计假设的成熟：统一工具栏、图标栏、可调宽侧栏、Inspector、底部终端面板、抽屉降级、键盘可达的分隔条都已存在且有测试 | Shell 应当演进而不是重写 |
| 5 | **没有 Tab 管理器、没有模式切换、没有每 Tab 的导航历史**。路由是一个 7 种取值的判别联合，单一主内容区 | Tab / Mode / Navigation 是真正的新建部分 |
| 6 | 事件桥是"事件即提示，随后刷新权威状态"，前端只保留 180 条事件尾巴，不靠回放重建状态 | 这一原则应保留；原设计的 `DesktopEvent` 不应新建 |
| 7 | Agent 运行是 Desktop 进程内的 goroutine：**退出应用即停止运行**；切换项目会关闭上一个项目的运行监督器 | 原设计约束 "应用关闭后 Agent 不被意外终止""Workspace 切换不改变 Agent Runtime" 在现架构下不成立 |
| 8 | Wails v2 **只有一个窗口**；原生菜单、PTY 终端只在 macOS / Unix 路径上实现 | 多窗口、跨平台不在现实范围内 |
| 9 | Core 没有逐命令的 Allow / Ask / Deny 审批，Desktop 的权限只有"工具黑名单 + 三档策略" | 验收场景 13–14 需要新的 Core 能力 |
| 10 | 设计系统、动效 Token、断点、减少动态效果、高对比度都已存在，并由架构测试约束 | 动效与 Token 工作是"对齐与扩充"，不是"建立" |
| 11 | **`main` 之外有一条未合入的集成分支**（`integ/harness-final-desktop-20261111`），已在未发布的 Core 之上桥接了 Hub、两类调试、编辑、带历史的运行时事件，状态为等待 Owner 审议整合（`CS-25`） | 第 1 条里"Desktop 一个都用不到"指的是 `main`；P3 应整合该分支而不是重写 |

## 1. Desktop：技术栈与工程约束

| 项 | 事实 | 证据 |
|---|---|---|
| HEAD / 分支 | `main` @ `4a6c2f3`，领先 `origin/main` 1 个提交 | `git status`、`git rev-list --left-right --count origin/main...HEAD` → `0 1` |
| 未提交变更 | 4 个已跟踪文件 + 若干未跟踪文件；不含 `frontend/src` 与 `*.go` | `git status --short` |
| 桌面容器 | Wails v2.16.0，单窗口，1440×900，最小 560×540，macOS 隐藏标题栏（内嵌红绿灯） | `go.mod:8`；`main.go:32-53` |
| 前端 | React 18.3.1 + TypeScript 5.7.3 + Vite 6.4.3；Vitest 4.1.11；Playwright（仅 Chromium） | `frontend/package.json`；`frontend/playwright.config.ts:12` |
| 运行时依赖 | 只有 5 个：`react`、`react-dom`、`lucide-react`、`@xterm/xterm`、`@xterm/addon-fit` | `frontend/package.json` |
| **不存在的依赖** | 编辑器（Monaco / CodeMirror）、语法高亮库、状态库、路由库、拖放库、动画库 | 同上；`rg -i 'monaco\|codemirror\|shiki\|prism'` 在 `frontend/src` 无命中 |
| 规模 | 273 个 `ts/tsx`、25 个 `css`、76 个测试文件，合计约 4 万行 | 目录统计 |
| Go 侧 | 根包 `main`（17 个文件，约 2180 行）+ `internal/backend`（37 个文件） | 目录统计 |
| Wails 导出方法 | `App` 上 114 个 | `rg '^func \(a \*App\) [A-Z]'`：`app.go` 104、`app_inspector.go` 7、`menu.go` / `titlebar.go` / `recent.go` 各 1 |
| 架构测试 | ① `window.go` / `window.runtime` 只能出现在 `lib/bridge.ts`；② 非测试 `.tsx` 不得超过 **350 行**；③ CSS 自定义属性与 keyframes 必须有定义 | `frontend/src/test/architecture.test.ts:14-24`、`:31-43`、`:47-65` |

第 ② 条对实施有直接约束：2.0 新增的 Shell、Tab、Workbench 组件必须按职责拆小，不能做成大文件。

## 2. Desktop：逐区域现状

状态取值：**已实现**（有代码且有测试）、**部分**（有代码，能力不全或无测试）、**无**。

| 区域 | 状态 | 实现要点 | 代码位置 | 测试证据 |
|---|---|---|---|---|
| 应用外壳 | 已实现 | 一条工具栏 + 图标栏 + 侧栏槽 + 主面板 + Inspector 槽 + 底部停靠区 + 左右抽屉 + 覆盖层 + 朗读区 | `frontend/src/components/app-shell/AppShell.tsx:187-291` | `frontend/visual-tests/app.spec.ts`；`frontend/src/components/primitives/Drawer.test.tsx` |
| 响应式断点 | 已实现 | `INSPECTOR_DOCK_MIN` 1240、`SIDEBAR_DOCK_MIN` 880、`COMPACT_MAX` 640、`NARROW_MAX` 1100、主面板最小 460；侧栏先于主面板让步 | `AppShell.tsx:25-30`、`:104-118` | 同上 |
| 布局偏好 | 已实现 | 侧栏折叠 / 宽度、Inspector 宽度、终端高度；`localStorage` 键 `lcx-layout`；**全局一份，不分项目、不分模式** | `frontend/src/lib/layout-preference.ts:4-15` | `frontend/src/lib/layout-preference.test.ts` |
| 分隔条 | 已实现 | ARIA `separator`、方向键调整（12 px，Shift 48 px）、双击恢复默认、指针捕获、拖过阈值折叠 | `frontend/src/components/app-shell/ResizeHandle.tsx:39`、`:59-63`、`:72-85` | 视觉测试 |
| 图标栏（Rail） | 已实现 | 5 个页面（会话 ⌘1、上下文 ⌘2、源代码管理 ⌘3、Agent ⌘4、插件 ⌘5）+ 固定的插件入口 + 底部设置；按钮 36×36；计数徽标（上限 "9+"）与圆点；提示用原生 `title` | `frontend/src/components/app-shell/Rail.tsx:32-38`、`:46-58`、`:79-89`；`shell.css:80-82` | `frontend/src/components/app-shell/Rail.test.tsx` |
| 路由 | 已实现 | 判别联合：`new-task` / `thread` / `review` / `scm` / `context` / `agents` / `plugins`；设置是覆盖在任意页面上的 Sheet，不是路由 | `frontend/src/app/workspace-route.ts:1-27` | `frontend/src/app/workspace-route.test.ts` |
| 页面记忆 | 部分 | 每个图标栏页面记住"上次显示的内容"（最后的会话、最后的 checkout），用 `useRef` 保存，**不持久、无历史栈** | `frontend/src/app/useWorkspaceCommands.ts:59-80` | `frontend/src/app/useWorkspaceCommands.test.tsx` |
| **Tab 管理** | **无** | 应用级没有 Tab。仅有 Inspector 内的 5 个固定分页（`task` / `files` / `window` / `checks` / `run`）与工具栏上的"对话 / 变更"切换 | `frontend/src/components/inspector/inspector-types.ts:12` | — |
| **模式切换** | **无** | 没有 Agents / IDE 模式概念 | — | — |
| **导航历史** | **无** | 没有后退 / 前进 | — | — |
| 侧栏 | 已实现 | 内容随页面切换（会话列表、SCM 侧栏等）；会话分组：需要处理 / 运行中 / 置顶 / 最近 / 已归档；子会话不显示在顶层 | `frontend/src/app/presentation-model.ts:51-105` | `frontend/src/app/presentation-model.test.ts`；`frontend/src/components/sidebar/ProjectMenu.test.tsx` |
| Inspector | 已实现 | 仅在会话相关页面存在；`⌘I` 开关；窄于 1240 时变抽屉，离开停靠范围时自动关闭 | `AppShell.tsx:119-127`、`:145-148` | `frontend/src/components/inspector/*.test.tsx`（5 个） |
| 底部面板 | 部分 | 只承载**一个**终端；`Ctrl+\`` 开关（捕获阶段监听，先于 xterm）；首次打开后保持挂载；高度 140–640，默认 280 | `AppShell.tsx:153-165`、`:249-265`；`layout-preference.ts:13` | Go 侧 `terminal_test.go`（5 个）；前端 `TerminalPanel` 无单元测试 |
| 终端 | 已实现 | Go 侧 PTY 管理器：最多 8 个会话、输出按 64 KiB / 12 ms 批量并 base64 编码、登录 Shell（`$SHELL -l`）、切换项目与退出时全部关闭；前端只创建 1 个 xterm（字号 12、回滚 5000 行、主题读 Token） | `terminal.go:19-34`、`:77`、`:105`、`:236`；`frontend/src/components/inspector/TerminalPanel.tsx:78-84` | `terminal_test.go` |
| 文件树 | 部分 | 懒加载目录（`ListDir`）、复制路径、在 Finder 中显示、刷新；`role="tree"`；**不能打开文件、无文件操作、无右键菜单、无方向键导航** | `frontend/src/components/inspector/FilesPanel.tsx:71`、`:114`、`:125`、`:143`、`:208` | `frontend/src/components/inspector/FilesPanel.test.tsx`；`internal/backend/files_test.go` |
| **编辑器** | **无** | 只有一个 16 行的逐行语法着色组件，用于 Diff 与代码块 | `frontend/src/components/code/SyntaxLine.tsx`；`frontend/src/lib/syntax.ts` | `frontend/src/lib/syntax.test.ts` |
| Diff 查看 | 已实现 | 自绘的统一 / 并排两种模式，只读 | `frontend/src/components/review/ReviewDiffViewer.tsx:15`、`:83-110` | `frontend/src/components/review/ReviewDiffViewer.test.tsx`、`diff.test.ts` |
| 源代码管理 | 已实现 | 主工作区与会话 Worktree 两类 checkout；暂存 / 取消暂存 / 还原 / 提交 / 推送；Worktree 交接计划、冲突、应用、清理。"分支图"由 Worktree 检查结果合成，**不是** `git log` | `frontend/src/components/scm/useSourceControlPage.tsx:69-72`、`:130` | `frontend/src/components/scm/*.test.tsx`；`internal/backend/worktree_test.go` |
| 命令面板 | 部分 | `⌘K`；只有"应用命令 + 最多 8 个会话"；按标题与目标文本过滤；`combobox` / `listbox` 语义完整。**没有文件、符号、设置项** | `frontend/src/components/app-shell/CommandPalette.tsx:8`、`:25-42`、`:72-83` | 视觉测试 |
| 快捷键 | 部分 | 分散在两个 `keydown` 监听器里硬编码：`⌘K`、`⌘,`、`⌘N`、`⌘1–5`、`⌘B`、`⌘I`、`Ctrl+\``。**没有注册表、不可配置** | `useWorkspaceCommands.ts:139-160`；`AppShell.tsx:136-165` | `useWorkspaceCommands.test.tsx` |
| 原生菜单 | 已实现（仅 macOS） | 文件：新建会话 `⌘N`、设置 `⌘,`、**隐藏窗口 `⌘W`**；视图：命令面板 `⌘K`、切换侧栏 `⌘B`。菜单拥有的键，网页侧监听器让位 | `menu.go:55-71`、`:90-95`、`:100-111`；`frontend/src/lib/native-menu.ts:23-25` | `menu_test.go`；`frontend/src/lib/native-menu.test.ts` |
| 设置 | 已实现（Sheet） | 8 个面板：通用、模型、权限、MCP、技能、插件、工作区、关于；打开过的模型面板保持挂载以保留未保存编辑 | `frontend/src/components/settings/SettingsSheet.tsx:21-31`、`:99-102` | `frontend/src/components/settings/*.test.tsx`（4 个） |
| 主题 | 已实现 | `html[data-theme]`，偏好存 `lcx-theme`；深 / 浅两套完整 Token；`prefers-contrast: more` 覆盖 | `frontend/src/styles/tokens.css:99`、`:186`、`:274`；`frontend/src/lib/theme.ts` | `frontend/src/lib/theme.test.ts` |
| 动效 | 已实现 | 5 个时长 Token + 3 条缓动；16 个 keyframes；退出动画由 `usePresence` 驻留；仅两处循环动画写死时长（加载点 1.2 s、运行图形 2.4 s） | `tokens.css:75-83`；`frontend/src/components/primitives/usePresence.ts:18-29` | `frontend/src/components/primitives/usePresence.test.tsx` |
| 基础组件 | 已实现 | Button、IconButton、TextField、Select、SegmentedControl、Dialog、Modal、Drawer、Popover、AnchoredPopover、Tooltip、EmptyState、LoadingState、StatusIndicator、焦点陷阱。**没有 Tabs、Tree、ContextMenu、Splitter 容器、虚拟列表** | `frontend/src/components/primitives/` | `Dialog` / `Drawer` / `Select` / `StateDisplay` / `usePresence` 测试 |
| 文案 | 已实现 | 集中在一个模块，中文默认 | `frontend/src/lib/i18n/app-copy.ts` | `frontend/src/lib/i18n/app-copy.test.ts` |
| LSP | 部分 | UI 只能启动 / 停止语言服务器、看状态、按文件取诊断；命令、参数、语言存在 `localStorage` | `internal/backend/lsp.go:13-44`；`frontend/src/app/hooks/useLSPController.ts:27-37` | `frontend/src/app/hooks/useLSPController.test.ts` |
| DAP | **无** | Desktop 无任何调试相关代码；钉住的 Core 版本里也没有调试器包 | — | — |
| 事件桥 | 已实现 | 见 `CS-12` | `app.go:59-78`；`frontend/src/lib/bridge.ts:336-380`；`frontend/src/app/hooks/useRuntimeEvents.ts` | `useSessionRuntimeState.test.ts`（`useRuntimeEvents` 本身无单元测试） |

## 3. 十五项重点核查

每项字段：**仓库 / 路径 / 符号 / 位置 / 实际状态 / 测试 / 依赖**。

### CS-01　当前 Desktop 是否已有 Tab Manager？　——　没有

| 字段 | 内容 |
|---|---|
| 仓库 | Desktop |
| 路径 / 符号 | `frontend/src/app/workspace-route.ts` — `WorkspaceRoute`、`WorkspacePage` |
| 位置 | `workspace-route.ts:1-27`；路由状态在 `frontend/src/App.tsx:32`（单个 `useState<WorkspaceRoute>`） |
| 实际状态 | 任一时刻只有一个路由值、一个主内容区。没有 Tab 列表、Tab 组、Pin、Preview、最近关闭、溢出菜单。应用内叫 "tab" 的只有 Inspector 的 5 个分页（`inspector-types.ts:12`）与工具栏的"对话 / 变更"切换 |
| 测试 | `frontend/src/app/workspace-route.test.ts`（路由映射） |
| 依赖 | 所有页面组件都以"当前路由"为输入（`frontend/src/app/WorkspaceRouteContent.tsx`、`WorkspaceView.tsx`）。引入 Tab 意味着"当前路由"变成"活动 Tab 的当前位置" |

### CS-02　是否存在可复用的 Workbench Layout？　——　有外壳，没有工作台布局模型

| 字段 | 内容 |
|---|---|
| 仓库 | Desktop |
| 路径 / 符号 | `AppShell`、`ResizeHandle`、`LayoutPreference` |
| 位置 | `AppShell.tsx:78-291`；`ResizeHandle.tsx`；`layout-preference.ts:4-51`；`shell.css:12-30`、`:64-68` |
| 实际状态 | 固定拓扑：图标栏 ｜ 侧栏 ｜ 主面板 ｜ Inspector，下方一个底部停靠区。可调尺寸 3 个、可折叠 3 个。**主面板不可分屏、面板不可换位、布局不可序列化成树**。窗口为单窗口（`main.go:32`；Wails v2.16.0 的 `pkg/runtime` 没有创建窗口的 API） |
| 测试 | `layout-preference.test.ts`；视觉测试覆盖 1440 / 1180 / 820 / 560 |
| 依赖 | 断点常量被文档声明为契约："the code is the contract"（`docs/design-system.md` §3） |
| 结论 | 可复用：外壳、断点、分隔条、抽屉降级、宽度过渡。需新建：主面板内的 Tab 组与分屏 |

### CS-03　是否已有模式切换机制？　——　没有

| 字段 | 内容 |
|---|---|
| 实际状态 | 最接近的是图标栏的 5 个页面（`Rail.tsx:32-38`）与 `navigate(page)`（`useWorkspaceCommands.ts:67-80`）。页面切换替换主内容与侧栏内容，不保存各页面的布局 |
| 测试 | `Rail.test.tsx`、`useWorkspaceCommands.test.tsx` |
| 依赖 | `⌘1–5` 目前绑定到这 5 个页面；引入模式后这组键位需要重新分配 |

### CS-04　是否有统一的 Workspace Context？　——　有状态，没有 Context

| 字段 | 内容 |
|---|---|
| 仓库 | Desktop |
| 路径 / 符号 | `useWorkspaceController`；Go 侧 `backend.WorkspaceState` |
| 位置 | `frontend/src/app/hooks/useWorkspaceController.ts:41-50`；`internal/backend/runtime.go:79-84`、`:166-190` |
| 实际状态 | `WorkspaceState` = `{ workspace, health, sessions, activeRuns }`，由 `GetState` 返回（会话最多取 100 条：`runtime.go:177`）。前端没有 React Context，也没有全局 Store；状态集中在 `App.tsx` 并逐层以 props 下传（`App.tsx:28-39`、`:104-109`）。"工作区" = 一个项目目录的绝对路径 |
| 测试 | `frontend/src/app/hooks/useWorkspaceController.test.ts`；`internal/backend/runtime_test.go` |
| 依赖 | 仓库规范明确不默认引入全局 Store（`docs/frontend-architecture.md` §7），但留了口子："multiple independent views need coordinated transient state"。Tab / 布局 / 模式正是这种情况 → `OD-11`。仓库内已有不引入依赖的先例：`frontend/src/lib/rail-plugins.ts:74` 用 `useSyncExternalStore` |

### CS-05　Agent Session 和 Project 的关系是什么？　——　Session 属于且仅属于一个项目目录

| 字段 | 内容 |
|---|---|
| 仓库 | Desktop + Core |
| 位置 | `internal/backend/runtime.go:113-146`（`OpenWorkspace`）；`:30-40`（`Runtime` 只持有一个 `engine` 与一个 `supervisor`） |
| 实际状态 | 打开项目 = 以该目录 `lcx.Open` 一个 Engine 并新建 `RunSupervisor`；Session 存在该项目自己的数据库里。**同一时刻只有一个 Engine**。打开另一个项目时，旧的 `supervisor.Close()` 与 `engine.Close()` 被调用（`runtime.go:139-144`）；`Close` 会对每个运行调用 `cancel()`（`core@HEAD:runtime/supervisor.go:402-420`）。前端在切换项目前**没有**检查是否有运行在进行：`activeRuns` 在前端只在 `App.tsx:124` 被读取 |
| **[INF]** | 因此：在有运行的情况下切换项目，旧项目的运行会被停止且没有确认。本轮未在运行的应用里复现 |
| 测试 | `internal/backend/lifecycle_test.go`、`runtime_test.go` |
| 依赖 | 114 个 Wails 方法都隐含"当前项目"。原设计的"Workspace 包含多个 Project""Session Move to Workspace"在此模型下都不成立 → `DR-05`、`OD-03` |

### CS-06　当前 Editor 是否支持多分组？　——　没有 Editor

| 字段 | 内容 |
|---|---|
| 实际状态 | 无编辑器组件、无编辑器依赖、无文件内容的读写桥接。`frontend/src/lib/bridge.ts` 的方法表里没有读 / 写 / 新建 / 重命名 / 删除文件；与文件相关的只有 `listDir`、`sessionListDir`、`searchText`、`findFiles`（`bridge.ts:259-262`）、`revealInFinder`、`pickContextFiles`、`pickContextDirectory`。其中 `searchText`、`findFiles`、`sessionListDir` 已桥接但**没有任何界面调用**（`rg 'bridge\.(searchText|findFiles|sessionListDir)'` 在非测试代码中无命中） |
| 依赖 | 见 `CS-11`、`CORE-REQ-02` |

### CS-07　LSP 能否完整接入当前 Editor？　——　不能；Core 的 LSP 是面向 Agent 的查询式接口

| 字段 | 内容 |
|---|---|
| 仓库 | Core + Desktop |
| 位置 | `core@HEAD:runtime/lsp.go`（`LSPStatus` `LSPStart` `LSPStop` `LSPHover` `LSPDefinition` `LSPReferences` `LSPDocumentSymbols` `LSPWorkspaceSymbols` `LSPDiagnostics` `LSPRename`——v0.1.4 的方法集合相同）；Desktop 只桥接了其中 4 个：`internal/backend/lsp.go:13-44` |
| 实际状态 | Core 的 LSP 管理器使用的协议方法只有：`initialize`、`textDocument/didOpen`、`didChange`、`definition`、`references`、`hover`、`documentSymbol`、`rename`、`diagnostic`、`publishDiagnostics`、`workspace/symbol`、`workspace/configuration`、`workspace/workspaceFolders`（`rg '"textDocument/'` 于 `core@HEAD:internal/lsp`）。**没有** `completion`、`signatureHelp`、`codeAction`、`formatting`、`semanticTokens`。文档同步是 Core 内部按磁盘内容做的，没有"宿主把未保存缓冲区推给语言服务器"的入口 |
| 版本差异 | HEAD 的 `LSPStatus` 返回 `[]LSPServerStatus`（多服务器），v0.1.4 返回单个 `LSPStatus`——这正是 `EXP-1` 的编译错误来源（`core@HEAD:runtime/lsp.go:22` 对 `core@v0.1.4:runtime/lsp.go:56`） |
| 测试 | Core：`core@HEAD:internal/lsp` 下 5 个测试文件；Desktop：`useLSPController.test.ts` |
| 依赖 | 编辑器级语言智能需要 `CORE-REQ-06` 或一条独立的编辑器侧 LSP 通道 → `OD-06` |

### CS-08　DAP Manager 实际完成到什么程度？　——　Core HEAD 已有完整实现与集成测试；钉住版本与 Desktop 均为零

| 字段 | 内容 |
|---|---|
| 仓库 | Core（仅 HEAD） |
| 路径 | `core@HEAD:internal/debugger/`（非测试约 3400 行，22 个测试文件）；`core@HEAD:runtime/dap_debugger.go`、`core@HEAD:runtime/dap_view.go` |
| 公开 API | `DebugAdapters` `SetDebugGrant` `DebugSessions` `DebugStart` `DebugAttach` `DebugCommand` `DebugControlAndWait` `DebugSetExceptionBreakpoints` `DebugDisconnect` `DebugTakeover` `DebugSetBreakpoints` `DebugInspect` `DebugEvaluate`（`core@HEAD:runtime/dap_debugger.go:70-281`）；`DebugView`、`DebugGrant`（`core@HEAD:runtime/dap_view.go:40-93`） |
| 适配器 | 内置预设：`lldb`（C）、`delve`（Go）、`debugpy`（Python）、`js-debug`（JavaScript）；只探测，不安装（`core@HEAD:internal/debugger/presets.go:85-200`） |
| 授权模型 | `DebugGrant{Enabled, AllowAttach, AllowEvaluate}` 是**宿主**对某个 Session 的授权，不接受工具输入、不落盘；撤销即关闭该 Session 拥有的所有适配器（`core@HEAD:runtime/dap_debugger.go:33-39`） |
| 所有权 | 调试会话归属于一个 Agent Session（`StartOptions.SessionID`、`Control.SessionID`：`core@HEAD:internal/debugger/manager.go:66-90`）；`DebugTakeover` 转移控制权；快照带 `Owner` 与 `Epoch`（`manager.go:91-107`） |
| 事件 | `debug.session.started` / `attached` / `stopped` / `lost`、`debug.module`、`dap.output` |
| 测试 | `go_integration_test.go`、`python_integration_test.go`、`node_integration_test.go`、`intellij_integration_test.go`、`dap_contract_test.go` 等（本轮未运行） |
| 本机适配器 | `dlv` 在 `PATH`；`lldb-dap` 可由 `xcrun` 找到；`debugpy` 未安装；`js-debug` 适配器本身未核实 |
| 钉住版本 | `v0.1.4` 的 `internal/` 下没有 `debugger` 目录 |
| 依赖 | 需要 `CORE-REQ-01`；断点槽位需要编辑器 |

**同时存在的第二类调试：Agent 执行调试**（仅 HEAD）。`AgentDebugSnapshot`、`ControlAgentDebug`（`core@HEAD:runtime/agent_debugger.go:14-40`）；断点挂在可观察的生命周期事件上——`BeforeModelCall`、`AfterModelCall`、`BeforeToolCall`、`AfterToolCall`、`ToolFailure`、`PermissionDenied`、`BeforeSubagentStart`、`AfterSubagentEnd` 等，条件是对可观察元数据的精确匹配，不是可执行表达式（`core@HEAD:internal/agent/debug_control.go:23-53`）；命令带 `RunID + Revision` 防止过期的 UI 操作控制新的运行。这与原设计 §8.1 的"两类调试、协议与生命周期独立"**完全吻合**。

### CS-09　Git Adapter 有哪些可调用能力？

| 字段 | 内容 |
|---|---|
| 仓库 | Core（两个版本方法集合相同）+ Desktop 全部桥接 |
| 位置 | `core@HEAD:runtime/repository.go:19-56`；类型 `core@HEAD:internal/repository/service.go:37-70`；Desktop `app.go` 的 `GitStatus` … `SessionGitPush` |
| 有 | 状态（每文件 `index` / `worktree` 两个标志）、Diff（单文件或全部，已暂存 / 未暂存，带截断标志）、暂存、取消暂存、还原、提交、推送；以上每个都有"主工作区"与"会话 Worktree"两个变体。Worktree：检查、冲突、交接计划、应用、移除、清理 |
| 没有 | 分支列表 / 创建 / 切换、拉取 / 获取、领先落后计数、提交历史、Blame、合并状态、Stash、按 Hunk 暂存或还原 |
| 测试 | Core `core@HEAD:internal/repository`（13 个测试文件）；Desktop `worktree_test.go`、`worktree_cleanup_test.go`、`ScmCheckoutView.test.tsx`、`useSourceControlPage.test.tsx` |
| 依赖 | 原设计 §7.1 的 "Push/Pull 状态""Merge 状态"、§6.7 状态栏的 "Sync 状态" 需要 `CORE-REQ-05` |

### CS-10　文件监听是否完整？　——　没有文件监听

| 字段 | 内容 |
|---|---|
| 实际状态 | Core 与 Desktop 的 `go.mod` 都没有 `fsnotify`。Desktop 对外部变化的唯一响应是：窗口重新获得焦点时重读配置与检查最近项目目录是否还在（`useWorkspaceController.ts:106-135`）。文件树只在用户点"刷新"或重新展开时更新 |
| HEAD 的替代手段 | 经 Core 写入路径的修改会发 `edit.committed` / `edit.conflict` 事件；`FileRevision(path)` 可随时取文件的内容修订（`core@HEAD:runtime/editing.go:132-140`）。外部程序的修改只能在下一次比对修订时发现 |
| 依赖 | `CORE-REQ-03` |

### CS-11　CAS 编辑如何同步到 Editor？　——　目前无从同步；Core HEAD 具备所需的修订机制，但缺宿主入口

先澄清术语：LC 的 "CAS" 是 **compare-and-swap**（按修订比较后写入），不是内容寻址存储。

| 字段 | 内容 |
|---|---|
| 仓库 | Core（仅 HEAD）：`core@HEAD:internal/editing/`（约 7100 行，29 个测试文件） |
| 机制 | "the one write path for workspace files"：`Engine.Commit` 依次做路径守卫 → 每路径锁 → 写租约检查 → **比较修订** → 校验 → 在打开的描述符上做 compare-and-swap 写入 → 重新哈希 → 发布 edit 事件（`core@HEAD:internal/editing/doc.go:1-11`）。修订 = 原始字节 SHA-256 的前 40 位，8 个字符（`doc.go:35-40`）；任何字节变化（含 BOM、CRLF、末尾换行）都会改变修订。单文件上限 4 MiB（`doc.go:24-26`） |
| 冲突语义 | 错误码：`stale`、`conflict`、`lease_conflict`、`concurrent_write_detected`、`unknown_rev`、`not_utf8`、`too_large` 等（`core@HEAD:internal/editing/errors.go:13-50`）；发布状态含 `external_modification_detected`（`core@HEAD:internal/editing/engine.go:139-149`）。`FileChange.BaseRev` 不是当前修订时提交被拒绝；`RejectStaleRead` 让"基于旧读取的整文件写入"明确失败而不是静默覆盖（`core@HEAD:internal/editing/engine.go:87-114`） |
| 多 Agent | 写租约 `WriteLease`：路径或目录前缀、持有者、TTL。注释明确："The default execution model gives each writing agent its own work tree, so a lease is only needed when a work tree is really shared"（`core@HEAD:runtime/editing.go:15-31`） |
| 宿主可见的 API | 只有 `AcquireWriteLease` / `RenewWriteLease` / `ReleaseWriteLease` / `WriteLeases` / `FileRevision` / `EditDiff`（`core@HEAD:runtime/editing.go:35-151`）。**没有**宿主读文件内容、也**没有**宿主以某个身份提交写入的公开方法；`Actor` 只有 `Session` 与 `Run` 两个字段（`core@HEAD:internal/editing/engine.go:72-78`） |
| 钉住版本 | `v0.1.4` 没有 `editing` 包；Agent 的写入走旧的文件工具，没有修订 |
| Desktop | 无 |
| 依赖 | `CORE-REQ-01`、`CORE-REQ-02`；详见 [LC_DESKTOP_ARCHITECTURE_REVISIONS.md](LC_DESKTOP_ARCHITECTURE_REVISIONS.md) `AR-06` |

### CS-12　Agent 执行事件是否能实时订阅？　——　能；两个版本的能力差一代

| 字段 | v0.1.4（Desktop 在用） | HEAD |
|---|---|---|
| 事件信封 | `{Seq, At, Type, SessionID, Data}`（`core@v0.1.4:pluginapi/pluginapi.go:79-85`） | 增加 `ID`、`SchemaVersion`、`RunID`、`ParentRunID`、`WorkerID`、`TaskID`、`Sequence`、`Cursor`、`Phase`、`CorrelationID`、`CausationID`、`Sensitivity`、`Reliability`（`core@HEAD:pluginapi/pluginapi.go:78-99`） |
| 订阅 | `Engine.Events(buffer)`：进程内全局总线 | 另有 `SubscribeRuntimeEvents(sessionID)`：按 Session 订阅，缓冲溢出时先投递一条 `hub.events.gap{from,to,lost}`（`core@HEAD:runtime/runtime_events.go:30-76`） |
| 持久化与补读 | 无（事件只在内存） | `QueryRuntimeEvents` / `ResumeRuntimeEvents`：按游标分页，返回 `Cursor`、`PrunedThrough`、`HighWatermark`、`HasMore`；每 Session 保留 10000 条；游标过期返回 `ErrEventCursorExpired`（"reload snapshot"）（`core@HEAD:internal/session/runtime_events.go:15-36`；`core@HEAD:runtime/runtime_events.go:17-28`） |
| 快照 | `GetState`（Desktop 适配层聚合） | `GetRunSnapshot`：Session 信息 + `RunID` + `Active` + 当前游标（`core@HEAD:runtime/runtime_events.go:95-127`） |
| 事件类型 | 约 57 种，如 `run.started/stopped`、`session.*`、`tool.start/end/output`、`workflow.gate_waiting/approved`、`task_state.*`、`subagent.*`、`worktree.*`、`lsp.started/stopped` | 另增 `edit.committed/conflict`、`debug.*`、`dap.output`、`agent.paused/resumed/steer.*`、`attention.updated`、`job.state`、`hub.*`、`worker.*`、`verification.*`、`cognition.*` 等 |

Desktop 当前的桥：

| 环节 | 位置 |
|---|---|
| Go 转发：`backend.Events(256)` → `EventsEmit("runtime:event")`；打开项目时重建转发器 | `app.go:59-78`、`:93-105` |
| 桥：`onRuntimeEvent`、`onMenuCommand`、`onTerminalOutput`、`onTerminalExit` | `frontend/src/lib/bridge.ts:336-380` |
| 类型：`RuntimeEvent{seq, at, type, sessionId?, data?}` | `frontend/src/types.ts:435-441` |
| 消费：保留最近 180 条；6 种事件触发 `GetState` 刷新；3 种触发 LSP 状态刷新 | `frontend/src/app/hooks/useRuntimeEvents.ts:5`、`:22-44` |
| 原则："Wails runtime events are hints that state changed. They are not the source of truth." | `docs/frontend-architecture.md` §9 |

**[INF]** 现有做法对重复、乱序、丢失天然不敏感（任何一条提示都只会引发一次权威读取），代价是：没有可回放的时间线，UI 重载后活动记录丢失。原设计 §5.3 要求的断线重连、去重、乱序、版本兼容，HEAD 的信封与游标协议已经全部提供。

### CS-13　Settings 是否有统一配置管理？　——　有三处真实的配置来源，没有统一的"设置项注册表"

| 来源 | 内容 | 位置 |
|---|---|---|
| 全局配置文件 | `~/.config/lumencortex/lumencortex.json`：Provider、模型、Agent 目录、并发上限、受信任工作区 | `internal/backend/config.go`；`GetConfigState`、`SaveProviderCatalogScope`、`SaveConcurrency`、`SaveAgent`、`TrustWorkspace` |
| 项目配置文件 | `<项目>/lumencortex.json`（需要工作区受信任才生效）；项目级 MCP、技能、工具权限 | `GetProviderCatalogScope`、`GetMCPConfigsScope`、`GetSkills(scope)`、`GetToolPermissions` |
| 凭据存储 | Core 的文件型凭据库（`{secret:NAME}`），只经 `SaveProviderCredential` 写入 | `internal/backend/credentials.go` |
| 每次运行的参数 | `AgentConfig`：模型、努力等级、策略、步数、委派、Agent | `internal/backend/runtime.go:56-77` |
| 本机界面偏好 | `localStorage`：`lcx-locale`、`lcx-theme`、`lcx-layout`、`lcx-recent-projects`、`lcx-rail-plugins`、`lcx-lsp-*`、Composer 偏好、最近模型、Provider 作用域 | 见 `rg localStorage frontend/src` |

写入带乐观并发：全局文件的写操作携带 `globalDigest`（`frontend/src/lib/bridge.ts` 中 `trustWorkspace`、`saveConcurrency`、`saveAgent`、`deleteAgent` 的参数）。配置在窗口重新获得焦点时重读。

结论：真实的作用域是**全局 / 项目 / 单次运行（Session）**三层，加一类"本机界面偏好"。原设计的四级 `Global > Project > Workspace > Session` 里，"Workspace" 没有对应物。测试：`internal/backend/config_test.go`（22 个）、`SettingsPanes.test.tsx` 等。

### CS-14　当前是否存在重复的状态管理？　——　没有发现第二份执行状态；有两处值得注意的派生

| 检查 | 结果 | 证据 |
|---|---|---|
| "是否在运行"的来源 | 唯一：Go 侧 `RunSupervisor.Runs()` → `WorkspaceState.activeRuns`；前端只派生 `activeRunIds` | `runtime.go:181-184`；`App.tsx:124` |
| 持久状态与活动状态 | 明确区分：`session.status` 是持久生命周期；"本进程在跑"是 `activeRuns`；二者不一致时显示"在别处运行"而不是"已中断" | `frontend/src/lib/session-status.ts:23-27`；`frontend/src/app/presentation-model.ts:38-49` |
| 会话列表 | 一份（`state.sessions`）；侧栏分组、命令面板都从它派生 | `App.tsx:144`；`CommandPalette.tsx:27-37` |
| 事件尾巴 | 一份有界数组，仅用于活动显示 | `useRuntimeEvents.ts:20-23` |
| 值得注意 ① | 选中会话的运行时状态由 `useSessionRuntimeState` 单独维护，**只为一个会话**。多 Session 并排需要把它改成"每个可见会话一份、有界" | `frontend/src/app/hooks/useSessionRuntimeState.ts` |
| 值得注意 ② | 页面级"上次位置"用 `useRef` 保存在 `useWorkspaceCommands` 里，与路由状态分离 | `useWorkspaceCommands.ts:59-65` |

### CS-15　是否存在可复用的动效和组件体系？　——　有，且受测试约束

见 §2 的"动效""基础组件""主题"三行，以及 [DEVIN_VISUAL_AND_MOTION_AUDIT.md](DEVIN_VISUAL_AND_MOTION_AUDIT.md) §5。补充三点：

1. 侧栏 / Inspector 的展开是通过 `@property` 注册的长度属性做过渡，目的是"工具栏、侧栏槽、面板一起移动且不重新挂载"（`AppShell.tsx:9-10`；`shell.css:12-19`）。
2. 仓库规范禁止为基础过渡引入动画库（`docs/motion-design.md` §10）。
3. 缺少的基础组件：Tabs、Tree、ContextMenu、虚拟列表、可拖放的列表项。

## 4. 追加核查（原设计未列出，但会改变设计结论）

### CS-16　应用退出后 Agent 能否继续运行？　——　不能

| 字段 | 内容 |
|---|---|
| 位置 | `quit.go:36-45`（`onBeforeClose`）；`app.go:42-48`（`shutdown` 关闭转发器、终端与后端）；`docs/interaction-spec.md` §13 |
| 实际状态 | 运行是 Desktop 进程内的 goroutine。`⌘W` 隐藏应用（`menu.go:90-95`），运行继续；`⌘Q` 或关闭唯一窗口时，若有运行则弹出原生确认（默认"保持运行"），选择退出即停止运行。下次打开项目时，遗留的 `running` 被恢复为 `interrupted`（`docs/frontend-architecture.md` §4），可由用户继续 |
| Core | 没有可供 Desktop 连接的常驻进程模式：`cmd/` 下只有 `lcx-go`、`lcx-experience-demo`、`lcx-broker`（后者仅 Linux，root 管理入口） |
| 对照 | Devin 自 v3.13.4 把本地 Session 移到后台进程 |
| 测试 | `quit_test.go`（4 个） |
| 结论 | 原设计验收场景 20"确认运行中的 Agent 没有意外终止"在现架构下只能表述为：**隐藏窗口不终止；退出需确认；重启后可从中断处继续**。要做到"退出后继续运行"需要 `CORE-REQ-10` → `OD-04` |

### CS-17　多 Agent 控制面（Command Center 的数据来源）

| 字段 | v0.1.4 | HEAD |
|---|---|---|
| 会话清单 | `ListSessions`、`RunSupervisor.Runs()` | 同左 |
| 单会话树 | `SubagentTree`、`StartProposedTask`、`CancelSubtree`（Desktop 已桥接：`GetSubagentTree`、`StartProposedTask`、`CancelSubtree`） | `RunSupervisor.View(root)` 返回 `HubView{Root, GeneratedAt, Cursor, Agents, Tasks, Leases}`（`core@HEAD:runtime/hub_control.go:130-138`、`:182`） |
| 每个 Agent 的投影 | 无 | `HubAgent`：`Role`（main / subagent / execution_task）、`Agent`、`Model`、`State`、`Live`、`Boundary`、`CurrentTool`、`StartedAt`、`Spend`、`Debug`、`Jobs`、`Holdings`、`Revision`、`Paused`；只含元数据，不含目标正文与模型内容（`hub_control.go:99-128`） |
| 状态取值 | 持久状态 `created`、`running`、`interrupted`、`waiting_gate`、`failed`、`completed`（`core@v0.1.4:internal/agent/types.go:173-177`） | 另有 `idle`、`pause_requested`、`paused`、`cancelling`、`interrupted(paused)`（`hub_control.go:43-55`） |
| 控制动词 | 开始 / 继续、取消 | `start` `pause` `resume` `step` `cancel` `retry` `steer` `handoff` `attach` `detach`；命令带幂等的 `CommandID` 与 `ExpectedRevision`（防止过期的 UI 操作）（`hub_control.go:20-31`、`:142-149`、`:365`） |
| 运行中插话 | 无 | `SteerAgent`：持久化的自由文本指令，在下一次请求窗口生效（`hub_control.go:648-652`） |
| 任务图 | Task State（`GetTaskState` 等） | `ConfigureHub(root, specs)`：1–100 个带依赖的任务；`HubTask` 含 `State`、`WorkerID`、`Verification`、`Lease`（`core@HEAD:runtime/hub.go:16-43`） |

**没有** "Queued""Blocked" 这两种 *会话* 状态。"blocked" 只出现在任务 / 工作单元层面（事件 `worker.task.blocked`、`work_unit.blocked_final`）。原设计 §5.2 的看板列需要按上表重定义。

### CS-18　命令审批（Allow / Ask / Deny，可编辑命令）　——　Core 没有

| 字段 | 内容 |
|---|---|
| Desktop 现有 | 工具黑名单：每项目一个 `disabledTools` 列表，合并进 `AgentConfig.ToolDenylist`（`internal/backend/tool_permissions.go:21`、`:128`）；三档策略 `read-only` / `workspace` / `full`（`frontend/src/components/inspector/inspector-types.ts:4`） |
| Core 现有的"需要人"的机制 | ① 工作流闸门：事件 `workflow.gate_waiting`，`ApproveWorkflowGate` 放行；② 委派提案：`start_task` 返回 `approval_required`，用户用 `StartProposedTask` 启动；③（HEAD）检查审批 `ApproveChecks` / `RevokeApproval`；④（HEAD）Agent 调试断点可停在 `BeforeToolCall`；⑤（HEAD）宿主生命周期钩子可 `continue` / `deny` / `modify_allowed_fields`（`core@HEAD:runtime/verification.go:72-79`），但单次钩子**最长 30 秒**（`core@HEAD:internal/verify/hooks.go:146-150`），不能承载人的决策时间 |
| 缺口 | 按命令 / 路径 / URL 匹配的规则、"询问"时的持久挂起、带"一次 / 本会话 / 永久"范围的回应、批准前修改参数 |
| 结论 | 原设计验收场景 13–14 需要 `CORE-REQ-07`（应由 Core 以 ADR 形式设计），不能在 Desktop 里拼凑 |

### CS-19　搜索能力

| 字段 | 内容 |
|---|---|
| 位置 | `core@HEAD:internal/repository/service.go:18-19`、`:88-100`（v0.1.4 同为 `--fixed-strings`：`core@v0.1.4:internal/repository/service.go:99`） |
| 实际状态 | `SearchText(query, path, limit)` 调用 `rg --fixed-strings`：**只支持字面量**；无正则、大小写、整词、包含 / 排除 Glob、上下文行。上限 1000 条结果 / 512 KiB 输出。`FindFiles(pattern, path, limit)` 按文件名匹配 |
| Desktop | 已桥接（`bridge.ts:259-260`），无界面 |
| 缺口 | 原设计 §6.3 的正则、大小写、Glob、排除目录 → `CORE-REQ-04` |

### CS-20　平台范围

| 项 | 事实 | 证据 |
|---|---|---|
| 原生菜单 | 仅 `darwin` 安装；其它平台返回 `false`，由网页侧监听器处理快捷键 | `menu.go:100-103` |
| 终端 | `creack/pty`（Unix PTY）；登录 Shell 默认 `/bin/zsh` | `terminal.go:105`、`:119-124` |
| 标题栏 | macOS `TitleBarHiddenInset`；CSS 以 `data-chrome="mac-inset"` 预留红绿灯空间 | `main.go:47-48`；`shell.css:33` |
| 发布物 | 发布契约只描述 macOS 的 `.app` / `.dmg` / `.zip` | 工作区 `AGENTS.md` "Release and versioning policy" |
| 结论 | 原设计 §2.3 的 "macOS / Windows / Linux 窗口控制" 超出现有平台范围 → `OD-12` |

### CS-21　Wails v2.16.0 提供、但 Desktop 尚未使用的宿主能力

| 能力 | API | 用途 |
|---|---|---|
| 系统通知 | `InitializeNotifications`、`SendNotification` | 原设计"通知中心" |
| 文件拖入 | `OnFileDrop`、`OnFileDropOff` | 文件 → Composer |
| 窗口位置与屏幕 | `WindowGetPosition`、`WindowSetPosition`、`WindowGetSize`、`ScreenGetAll` | 多显示器下恢复窗口 |
| **不提供** | 创建第二个窗口 | 多窗口不可行 → `OD-13` |

以上由检索模块缓存中的 `github.com/wailsapp/wails/v2@v2.16.0/pkg/runtime` 得到；未做运行验证（`EXP-10`）。

### CS-22　图片输入

Core 的 `protocol` 包在 v0.1.4 与 HEAD 都没有任何图片 / 多模态输入的定义（`rg -i image protocol/` 无命中）。原设计 §5.5 Composer 的"图片"没有运行时支持 → `CORE-REQ-11`。

### CS-23　会话的复制、子会话、跨项目移动

| 操作 | 现状 |
|---|---|
| 重命名、置顶、归档 | 有：`UpdateSessionUI`（Core 持久化） |
| 删除 | 有：`DeleteSession`，带 Worktree 安全检查与清理对话框 |
| 复制（Duplicate） | 无 Core API |
| 用户发起的子会话 | 无；子会话由 Agent 的 `start_task` 提出，用户批准启动 |
| 移动到另一个 Workspace | 不可能：会话存于项目自己的数据库（`CS-05`） |

→ `CORE-REQ-09`；"Move to Workspace" 应从设计中删除。

### CS-24　视觉与性能证据所用的渲染引擎

视觉测试在 Chromium 里对着 Vite + 桩数据运行（`frontend/playwright.config.ts:11-12`）；正式应用运行在 WKWebView（WebKit）。二者在滚动、字体渲染、`@property` 过渡、输入法行为上可能不同。**任何 60 fps 或输入延迟的结论都必须在打包后的应用里测量**，不能引用 Playwright 结果。

### CS-25　未合入 `main` 的 Desktop 集成分支（实现开始前才发现，改变 P3 的做法）

本文其余部分描述的都是 Desktop `main`（`4a6c2f3`）。实现开始前核对分支时发现：Desktop 仓库里存在一条**未合入 `main`** 的集成分支，已经桥接了本文标为"Desktop 尚未桥接"的多项 Core HEAD 能力。

| 项 | 内容 |
|---|---|
| 分支 | `integ/harness-final-desktop-20261111` @ `27880d8`（2026-11-11）；领先 `main` 42 个提交、落后 0 个；`git diff --stat main...` 为 91 个文件、+11671 / −83 |
| 工作树 | `../wt/desktop-harness-final-integration-20261111`（相对 Desktop 仓库） |
| 新增的适配层文件 | 根包：`app_hub.go`、`app_agent_debugger.go`、`app_dap_debugger.go`、`app_editing.go`、`app_runtime_events.go`、`app_notebooks.go`、`app_eval_kernels.go`、`app_context_evidence.go`；`internal/backend/`：`hub.go`、`hub_events.go`、`agent_debugger.go`、`dap_debugger.go`、`editing.go`、`execution_notebooks.go`、`eval_kernels.go`、`context_evidence.go` 等（以上路径只存在于该分支） |
| 新增的界面 | Inspector 内的 Agent Hub（任务、Agent、动作）、Agent 调试控制、程序调试面板、编辑面板（租约 / 修订 / 差异）、上下文证据、内核面板、带可恢复历史的运行时 Inspector、可执行 Notebook 工作区 |
| Core 依赖 | `go.mod` 仍写 `v0.1.4`，没有 `replace`；本地构建经 `scripts/with-local-core.sh` 指向本地 Core（提交 `feb7397` 的说明）。即：**它依赖尚未发布的 Core** |
| 状态 | 工作区 `TODO.md` 的 `HARNESS-FINAL-ACCEPTANCE-20261111`：最终独立复核 `PASS_WITH_FINDINGS`，"可审批组合为 Core `208ad6b` + Desktop `27880d8`；未合并或发布；下一步由 Owner 审议整合，再发布 Core SemVer、升级 Desktop 精确依赖" |
| 它也改动的 Shell 文件 | `frontend/src/app/WorkspaceChrome.tsx`、`frontend/src/app/WorkspaceRouteContent.tsx`、`frontend/src/app/useWorkspaceCommands.ts`、`frontend/src/app/workspace-route.ts`、`frontend/src/components/app-shell/WorkspaceTopbar.tsx`、`frontend/src/lib/bridge.ts`、`frontend/src/types.ts` |

**这对本目录的结论意味着什么**

1. `CS-08`、`CS-11`、`CS-12` 等处"Desktop 没有桥接"的陈述，在 `main` 上成立；在这条分支上，Hub、两类调试、编辑（租约 / 修订 / 差异）、带历史的运行时事件**已经有适配层与界面，并经过独立复核**。本轮没有审计该分支的代码，只核对了它的存在、范围与状态。
2. 差距矩阵里 `ADP-02`、`ADP-03`、`ADP-05`、`ADP-06` 的工作**不应重写**。P3 的第一步是由 Owner 审议并整合这条分支（连同 Core 发版），然后在它之上补齐 2.0 需要而它没有的部分（按会话的订阅与游标补读接入会话视图、时间线作为会话 Tab 的视图、能力探测）。
3. 它把这些能力都放进了 Inspector 的面板。2.0 的信息架构（调试是 IDE 模式的视图、时间线是会话的视图、Inspector 分页不超过 5 个）要求在整合之后**重新安置**这些面板，而不是再加分页。
4. P1 与这条分支改动同一批 Shell 文件，二者整合时会有合并冲突，需要人工处理；P1 的改动应尽量集中在新文件里以减小冲突面。

## 5. Core：两个版本的能力对照

"钉住" = `v0.1.4`（Desktop 实际可用）；"HEAD" = `ef10ca7`（未发布）。

| 能力域 | 钉住 | HEAD | 说明 |
|---|---|---|---|
| Agent 运行与监督 | 有 | 有（增强） | `RunSupervisor`：钉住版本 `Start` / `Cancel` / `Active` / `Runs` / `Close`；HEAD 另有 `Hub` / `View` / `Command` / `Wake` / `Handoff` / `GetWorkerTree` |
| Session 存储、消息分页、导入 | 有 | 有 | `MessagePage`、`ImportSession` 等 |
| Task State | 有 | 有（增强） | HEAD 增加声明 / 验证（`SessionClaims`、`SessionVerification`） |
| 工作流闸门 | 有 | 有 | `WorkflowSummary`、`ApproveWorkflowGate` |
| 检查（Checks） | 有 | 有（增强） | HEAD 增加 `ApproveChecks`、`RevokeApproval` |
| 事件：内存总线 | 有 | 有 | `Events(buffer)` |
| 事件：持久、游标、补读、快照 | **无** | 有 | `CS-12` |
| 运行时检查器 | **无** | 有 | `GetRuntimeEventDetails`、`GetExecutionTimeline`、`GetWorkerTree` |
| 编辑修订与写租约 | **无** | 有 | `CS-11` |
| 宿主读写文件内容 | **无** | **无** | `CORE-REQ-02` |
| Git | 有 | 有（相同） | `CS-09` |
| Worktree | 有 | 有 | — |
| 文件列表 / 查找 / 文本搜索 | 有 | 有（相同） | `CS-19` |
| 文件监听 | **无** | **无** | `CS-10` |
| LSP（查询式） | 有 | 有（多服务器） | `CS-07` |
| LSP（补全、代码动作、格式化、缓冲区同步） | **无** | **无** | `CORE-REQ-06` |
| DAP 程序调试 | **无** | 有 | `CS-08` |
| Agent 执行调试 | **无** | 有 | `CS-08` |
| 多 Agent 控制面（Hub） | **无** | 有 | `CS-17` |
| 运行中引导（Steer） | **无** | 有 | `CS-17` |
| 后台任务（Jobs） | **无** | 有 | 持久队列、固定工作池、输出落盘（`core@HEAD:internal/jobs/jobs.go:1-7`） |
| 逐命令审批 | **无** | **无** | `CS-18` |
| MCP、技能、插件 | 有 | 有（增强） | HEAD 增加 `Capabilities`、`SetCapabilityEnabled`、模板 |
| 认知：图快照、Governor | 有 | 有 | `CognitiveGraphSnapshot`、`GovernorAnalyze` / `Plan` / `Validate` |
| 认知：记忆、经验、知识、评估 | **无** | 有 | `CognitionState`、`CognitiveMemory`、`RecallExperiences`、`ReadKnowledge`、`AssessCognition` 等 |
| 上下文图 | **无** | 有 | `GetContextGraph` |
| 诊断与日志导出 | **无** | 有 | `DiagnosticLogs`、`DiagnosticStats`、`DiagnosticTrace`、`ExportDiagnostics` |
| 存储信息、删除预览 | **无** | 有 | `StateInfo`、`DeletionPreview` |
| 定时任务、Notebook、Eval | **无** | 有 | 与本设计关系较弱 |
| 图片输入 | **无** | **无** | `CS-22` |
| 常驻进程 / 远程连接 | **无** | **无** | `CS-16` |

方法集合的比对方式：`git grep -h -o -E '^func \([a-z]+ \*Engine\) [A-Z][A-Za-z0-9]*' <rev> -- 'runtime/*.go'` 去重排序后做差集；结果 90 对 242，删除 0。

**版本号未变**：`runtime.GoRuntimePreviewVersion` 在两处都是 `"0.1.4-preview"`（`core@v0.1.4:runtime/engine.go:34`、`core@HEAD:runtime/engine.go:44`）。按 Core 的发布契约，新 Tag 需要先改这个常量并通过 `scripts/release-check.sh --mode release`。

## 6. 实验记录

### EXP-1　用 Core HEAD 编译 Desktop 适配层（已执行，只读）

| 项 | 内容 |
|---|---|
| 目的 | 判断"升级钉住版本"是否源码兼容 |
| 方法 | 在 `/tmp` 建一个 `go.work`（`use` 两个仓库目录），以 `GOWORK=<该文件> GOFLAGS=-mod=readonly go build ./internal/backend` 在 Desktop 目录执行。两个仓库均未被写入 |
| 工具链 | `go1.26.5 darwin/arm64` |
| 结果 | **失败**，共 1 条错误：`internal/backend/lsp.go:40:9: cannot use engine.LSPStatus(ctx, sessionID) (value of type []"github.com/edynasty/LumenCortex/runtime".LSPServerStatus) as LSPStatus value in return statement` |
| 解读 | 源码层面的不兼容点至少有 1 处（LSP 状态由单值变为列表）。由于 `internal/backend` 未通过，依赖它的根包未被检查，**可能还有更多**。行为层面（测试）完全未验证 |
| 后续 | `EXP-6`：在独立工作树里修掉这一处后跑 `go test ./internal/backend`，得到真实的升级工作量 |

### EXP-2　Devin 被动观察（已执行）

见 [DEVIN_INTERACTION_AUDIT.md](DEVIN_INTERACTION_AUDIT.md) §1–§3。

## 7. 本文未核实的事项

| 事项 | 原因 |
|---|---|
| 所有运行时行为（切换项目时运行是否真的停止、退出确认的实际表现、终端在隐藏后是否存活等） | 未启动应用 |
| Core HEAD 各能力的实际质量 | 只读了公开 API 与包文档，未运行其测试 |
| `js-debug` 适配器在本机是否可用 | 只确认了 `node` 存在 |
| v0.1.4 与 HEAD 之间**相同方法**的行为差异 | 只比对了方法名集合与个别签名 |
| WKWebView 中现有界面的帧率 | 未测量 |
