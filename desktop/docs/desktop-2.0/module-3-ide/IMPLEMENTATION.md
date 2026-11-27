# 模块 3：IDE 工作区 — 实现记录

> 设计见 [DESIGN.md](DESIGN.md)；验收见 [ACCEPTANCE.md](ACCEPTANCE.md)。本文记录：变更、提交、测试结果、验证环境、已知问题、未完成项。
> 本模块的 IDE 外壳（活动栏、侧栏视图、编辑器组、命令中心、终端）在模块 1 的 S3 交付，记录在 [../module-1-shell/IMPLEMENTATION.md](../module-1-shell/IMPLEMENTATION.md)。本文从 Owner 2026-11-25 的 IDE 修正开始。

## 1. 提交

分支 `feat/desktop-2.0-workbench`（工作树 `../wt/desktop-2.0-workbench`）。**没有推送、没有合入 `main`、没有打 Tag；Core 未改动，钉住版本仍是 `v0.1.4`。**

| 提交 | 内容 |
|---|---|
| `f052ed9` | 选择列表的光标（`⌘K` 命令面板、`⌘P` 转到文件）：静止指针下新排出的行不再抢走光标；列表在打开期间缩短后 `Enter` 仍执行看得见的那一行（`M3-L01`） |
| `2cce87c` | Agent 面板（`LC-D12`）；底部面板只在主区之下、右侧栏通高（`LC-D14`）；`⌘L`、`⌥⌘B`；IDE 在前时 `⌘N` 与命令面板里的对话在面板中打开；空编辑器水印的"询问 Agent ⌘L" |
| 本文所在的文档提交 | `LC-D14`、设计总纲 / 动效规格 / 模块 1 与模块 3 设计的同步修订；本文与验收记录；生产界面截图 |

## 2. 变更文件（`2cce87c`）

| 部分 | 文件 | 作用 |
|---|---|---|
| 会话模型 | `app/hooks/useConversation.ts`（新） | 一个 Composer 所显示的一段对话：会话的 Core 数据（消息、工作流、子 Agent、检查点）、Composer 状态（草稿、附件、运行环境、Agent、模型、推理强度）与动作。Agents 主区与 IDE 面板各持有一个 |
| | `app/ConversationView.tsx`（新） | 从 `WorkspaceRouteContent.tsx` 移出的对话渲染：新对话、对话 + Composer、已删除提示；`variant="page" / "panel"` |
| | `app/hooks/useAgentSelection.ts`（新）、`useAgentCatalog.ts` | 目录（`ListAgents`）每个窗口只读一次；每个 Composer 自己的 Agent 选择（原先目录与选择在一个 hook 里，只能有一个 Composer） |
| | `useComposerDraft.ts`、`useComposerAgents.ts`、`useComposerPreferences.ts`、`useAgentActions.ts`、`model-selection.ts` | 草稿按会话共用（同一会话在两边打开时是同一份）；新对话草稿各自一份；动作按调用方的会话 |
| 面板 | `app/AgentPanel.tsx`（新）、`components/agent-panel/AgentPanelFrame.tsx`（新）、`agent-panel.css`（新） | 头部（会话 Tab、＋、历史、⋯、×）与紧凑排版的对话、Composer |
| | `app/tab-views.ts` | 面板 Tab 的显示模型（状态图标、标题、运行中） |
| | `components/primitives/ContextMenu.tsx` | 菜单项可带第二行说明（历史菜单里的状态与时间） |
| | `components/composer/NewTaskComposer.tsx` | 面板版的新对话：较短的说明与占位文字，不自动聚焦 |
| 外壳 | `components/app-shell/AppShell.tsx`、`shell.css` | 右侧栏按工作区归属；底部面板移入主列（`.work-main`），右侧栏通高 |
| | `InspectorFrame.tsx`（新）、`inspector-column.ts`（新）、`useWindowWidth.ts`（新） | 两个工作区的右侧栏同时挂载（背后一侧 `visibility: hidden` + `inert`，保留宽度）；停靠 / 抽屉规则按各自的规格（`dockMin`：Inspector 1240，Agent 面板 1024） |
| | `app/WorkspaceChrome.tsx`、`WorkspaceView.tsx`、`WorkspaceLayers.tsx`、`WorkspaceRouteContent.tsx`、`App.tsx` | 两个 `useConversation`（Agents 主区、IDE 面板）；面板规格与开合；IDE 第一次进入前不挂载 IDE 一侧 |
| | `components/ide/IdeTopbar.tsx` | 标题行右端的 Agent 面板开关 |
| Store | `workbench/store/types.ts`、`ide-reducer.ts`、`reducer.ts`、`persistence.ts` | `IdeState.chat`（`ChatState`：会话 ID 列表、活动对话、开合）；`chatOpen` / `chatClose` / `chatDrop` / `chatPanel`；不变量 `IDE-8`；读取校验，旧数据缺字段时为空的新对话 |
| | `app/hooks/useWorkbenchRoute.ts` | 项目载入时与删除 / 归档对话时，从面板移除已不存在的会话 |
| 键位与命令 | `workbench/commands/default-keybindings.ts`、`app/useWorkspaceCommands.ts`、`app/command-titles.ts`、`components/ide/EditorArea.tsx` | `⌘L` = `agent.ask`；`⌥⌘B` = 开关右侧栏；IDE 在前时 `⌘N` 在面板开新对话；水印第一项"询问 Agent ⌘L" |
| 布局偏好 | `lib/layout-preference.ts` | `AGENT_PANEL_WIDTH`（320–720，初始 420）；IDE 的键升为 `lcx-layout-ide:v2`，旧键删除（旧键从未保存过面板宽度） |
| 文案 | `lib/i18n/app-copy.ts` | 中英两套面板文案 |
| 测试 | `ide-reducer.test.ts`、`persistence.test.ts`、`layout-preference.test.ts`、`inspector-column.test.ts`（新）、`useWorkspaceCommands.test.tsx`、`useComposerDraft.test.tsx`、`useAgentCatalog.test.ts`、`useAgentActions.test.ts`、`command-titles.test.ts`；`visual-tests/ide-agent-panel.spec.ts`（新，6 项）、`visual-tests/app.spec.ts`（终端几何改为 `LC-D14`） | 见 §4 |
| 探针 | `scripts/ui-probe/scenarios/m3-panel/`（新，14 步）；`m1-s3/03`、`10` | `m1-s3` 两步原先按 `[data-mode-view]` 数视图，右侧栏的 `InspectorFrame` 也带这个属性后改为只数 `.mode-stack` 的子项（行为断言不变） |

## 3. 实施记录

### 3.1 已实现（按 [DESIGN.md](DESIGN.md) §3）

| 设计 | 实现 |
|---|---|
| §3.1 位置与尺寸 | 右侧栏槽；初始 420，拖动 320–720；窗口 ≥ 1024 停靠，更窄时不显示（记住的"打开"不变），`⌘L` 以抽屉打开；默认打开；通高（`LC-D14`） |
| §3.2 头部 | `TabStrip`（与标题行同一组件，无钉住、无拖动）；＋、历史（最近 12 个，带状态与时间）、⋯（在 Agents 中打开、关闭其他、全部关闭）、×；最多 8 个会话 Tab |
| §3.3 内容 | 与 Agents 同一套 `ThreadTasksLayer` + `ThreadWorkspace`，面板排版；新对话：说明 + 最近 5 个会话；已删除的会话显示"对话不可用"与关闭 |
| §3.4 与 Agents 的关系 | 同一个 Core 会话；各自的 Tab；草稿按会话共用；切换模式零 Core 调用（探针计数）；"在 Agents 中打开"；IDE 在前时命令面板的对话在面板中打开 |
| §3.5 键位 | `⌘L`、`⌘I`、`⌥⌘B`、空 Composer 的 `Esc`（输入法组字期间不处理） |
| §3.6 持久化 | `ide.chat`（Tab、活动对话、开合）在 Store v2；宽度在 `lcx-layout-ide:v2`；草稿只在内存 |
| §3.7 动效 | 沿用右侧栏的宽度过渡与抽屉动画；Tab 切换无动画 |

### 3.2 设计随实现修订的地方

| 原设计 | 现在 | 原因 |
|---|---|---|
| 面板开合存在 IDE 的布局偏好 | 存在 Store v2 的 `ide.chat.open`（每个项目一份） | 开合属于"这个项目的 IDE 工作区"，与 Tab 同存同取；宽度是窗口级偏好 |
| 窗口变窄时关闭面板 | 不显示、但不改记住的"打开"；窗口变宽时回到停靠 | 拖窄窗口再拖回来，面板应当回来；只有用户的操作改变偏好（`inspector-column.ts`） |
| `⇧F10` 打开 ⋯ 菜单 | `⇧F10` / 菜单键打开该 Tab 的菜单 | 与标题行 Tab、编辑器 Tab 一致；⋯ 用指针或 Tab 键到达 |
| 第 9 个会话让"最早打开的非活动 Tab"让出 | 新 Tab 加在最后并成为活动，最前面的 Tab 让出 | 面板 Tab 不能拖动，顺序就是打开顺序，两者等价；实现更简单 |
| `⌘L` 只在有选区时接管（`RC-NEW-06`） | 始终是"询问 Agent"，有选区时附加引用（引用随 VS Code 编辑器） | 见 [../DESIGN_DECISIONS.md](../DESIGN_DECISIONS.md) `RC-NEW-06` 的修订 |
| 终端横跨主区与右侧栏（`65b0281`） | 终端只在主区之下 | `LC-D14` |

### 3.3 没有实现的（去向见 [DESIGN.md](DESIGN.md) §4）

- VS Code 工作台（编辑器、状态栏、底部面板多分页、编辑器 ←→）：`LC-D13`。V1–V8 准入已做（[VSCODE_PROBE.md](VSCODE_PROBE.md)），有条件准入（[DESIGN.md](DESIGN.md) §2.4）；生产接入等 `CORE-REQ-02`（条件 C1）。
- 文件内容的读取与编辑、WriteLease、CAS：`CORE-REQ-02`（Owner 决定 A / B / C）。
- `⌘L` 附加选区引用；变更摘要条；活动工作树系留。

### 3.4 后续接手时需要知道的

- `App.tsx` 里有两个 `useConversation`：`conversation`（Agents 主区，跟随路由）与 `panel`（跟随 `ide.chat.active`）。运行时事件分发给两者，各自按会话过滤；同一个会话在两边打开时，两边各自读一次 Core（只在打开时）。
- IDE 一侧（侧栏、编辑器区、Agent 面板）在第一次进入 IDE 时才挂载（`WorkspaceChrome` 的 `ideSeen`），此后与 Agents 一侧同时挂载。
- `InspectorFrame` 给每个工作区一个按工作区作 key 的盒子；背后的盒子 `visibility: hidden`、`inert`、保持自己的宽度，所以切回来时滚动位置、展开状态、未发送的输入都在。
- 面板的 Tab 与 Agents 的 Tab 互不影响；删除对话（`closeSessionTabs`）同时从两边移除；归档只关闭 Agents 的 Tab（可重开），面板不保留已关闭的对话，所以也移除。
- 项目载入时，Tab 中不在 Core 最近会话页里的会话会被移除（Agents 与面板同一规则，已知限制：比最近一页更早的会话也会被移除）。

## 4. 实际运行的检查

| 日期 | 检查 | 基线 | 结果 |
|---|---|---|---|
| 2026-11-25 | `npm run build`（`tsc` + Vite） | `8194097` + 工作区未提交修改（即 `f052ed9` + `2cce87c` 的内容） | 通过；Vite 提示主包超过 500 kB（构建警告，不是失败） |
| 2026-11-25 | Vitest | 同上 | 102 个文件、714 项通过 |
| 2026-11-25 | Playwright（Chromium，`npm run visual:test`） | 同上 | 159 项通过（2.7 分钟），含 `ide-agent-panel.spec.ts` 6 项 |
| 2026-11-25 | `go build ./...`、`go vet ./...`、`go test ./...` | 同上 | 通过 |
| 2026-11-25 | 红 / 绿：`CommandPalette.test.tsx` 对 `8194097` 的命令面板 | `f052ed9` | 静止指针与列表缩短两项在旧实现上失败、在新实现上通过（第三项"指针移动选中"是新行为的正向对照，旧实现用 `mouseenter`，在该测试里也不触发） |
| 2026-11-25 | 红 / 绿：`ide-agent-panel.spec.ts`"the terminal opens under the editors" | 在 `/tmp` 的临时副本里把 `AppShell` 恢复为旧结构（终端在主区与右侧栏之下） | 旧结构失败：打开终端后面板高 854 → 568；新结构通过。临时副本已删除 |
| 2026-11-25 | 生产界面截图（`design-lab/screens.lab.ts`、`design-lab/ide-panel-screens.lab.ts`） | 同上 | 15 张重新生成；模块 1 的 7 张因 `LC-D14` 变化（终端只在主区之下）随之更新 |
| 2026-11-25 | 打包应用探针 `m3-panel`（14 步）、回归 `m1-s3`、`m1-r3`、`m1-s0`、`m1-s2` | 探针包 `8194097-dirty`（构建于 12:46Z，代码即 `2cce87c`） | 见 [ACCEPTANCE.md](ACCEPTANCE.md) §3 |

## 5. 切片 I3-T：工作树系留（`INN-TETHER`，2026-11-28）

设计见 [DESIGN.md](DESIGN.md) §4；验收条目 `AC-I-32`–`AC-I-39`（[ACCEPTANCE.md](ACCEPTANCE.md) §5）。Core 未改动：用到的会话作用域接口（`SessionListDir`、`SessionGit*`、`SessionSearchText`、`SessionFindFiles`、会话运行时）都在 `v0.1.4` 里。

提交：`cf2cae6`（Go 适配：会话作用域的搜索、找文件、显示、终端）、`fb9ef76`（`M3-L04`）、`3cbd061`（系留：Store、解析、endpoint、检出段、终端标签）、`37087d0`（`M3-L05`、`M3-L06`）、`d097c15`（探针 `m3-tether`），`b6c7487`（`M3-L07`、`M3-L08`），以及验收文档的提交（截图、本节与 ACCEPTANCE §5）。

### 5.1 变更文件

| 部分 | 文件 | 作用 |
|---|---|---|
| Go 适配 | `internal/backend/runtime.go`、`files.go` | `SessionSearchText`、`SessionFindFiles`（Core 做同样的限定与上限）；`SessionRevealInFinder`：按该检出的目录列表确认条目存在后才打开，规则与项目检出的 `RevealInFinder` 相同 |
| | `app.go`、`app_inspector.go` | 绑定上面三个方法与 `SessionTerminalStart`：终端目录取自 Core 的会话运行时（`GetSessionRuntime`），界面只传会话 id，不传路径 |
| | `app_inspector_test.go`、`internal/backend/worktree_test.go` | 会话终端在会话的工作树启动、未知会话被拒；会话作用域的搜索 / 找文件 / 显示落在工作树、不碰项目检出，越出检出的路径被拒 |
| Store | `workbench/store/types.ts`、`ide-reducer.ts`、`reducer.ts`、`persistence.ts` | `ide.tether`（`followed`、`pinned`）、`ide.checkout`、`ide.stash`（其它检出的编辑器布局，最多 6 个）；`ideCheckout` 换出 / 换入编辑器布局，同一检出只更新会话与分支；`ideTether` 固定 / 跟随不动编辑器；跟随规则（`reducer.ts`：每个动作后比较前后的 Agents 活动会话与面板活动对话，恢复状态不触发）；不变量 `IDE-9`；读取校验，旧数据读作"跟随、项目检出" |
| 解析 | `app/hooks/useTether.ts`（新） | 意图（`pinned ?? followed`）变化、项目载入、窗口重新获得焦点时各解析一次（`GetSessionRuntime`）；较早一次的迟到结果丢弃；借用者用所有者访问；失败时检出不变并给出原因；`loadCheckoutChoices`：菜单打开时读取打开着的会话（最多 16 个）的各不相同的工作树 |
| 调用面 | `components/ide/checkout-endpoint.ts`（新） | `CheckoutEndpoint`：一个检出的列表 / 搜索 / 找文件 / Git / 显示调用，项目检出走项目作用域、工作树走会话作用域；部件只拿 endpoint |
| | `useCheckoutStatus.ts`、`ExplorerView.tsx`、`SearchView.tsx`、`ScmView.tsx`、`editors.tsx`、`EditorArea.tsx`、`EditorTabs.tsx`、`IdeSideBar.tsx`、`CommandPalette.tsx`、`app/hooks/useIdeController.ts` | 改为经 endpoint；检出变化时按检出重新开始（展开状态、搜索结果、Git 状态，不显示上一个检出的结果）；资源管理器读取失败时"重试"与"回到项目检出"；资源管理器标题写检出名 |
| 始终可见 | `components/ide/CheckoutSegment.tsx`（新）、`IdeTopbar.tsx`、`ide.css` | 命令中心的检出段：图标 + 检出名 + 模式标记（链接 / 图钉），解析失败时警告图标；菜单（"跟随当前会话"复选，项目检出与工作树单选）；窄窗下检出段最宽 168px，模式标记隐藏 |
| 终端 | `components/inspector/TerminalPanel.tsx`、`inspector.css` | 新终端在 IDE 的检出启动（工作树经 `SessionTerminalStart`）；标签写终端启动时的检出；IDE 换了检出后加"≠ IDE"（悬停说明写明终端不改目录） |
| 外壳 | `app/WorkspaceChrome.tsx`、`WorkspaceLayers.tsx`、`design-lab/LabTitleRow.tsx` | 把解析结果、endpoint、固定动作交给 IDE 一侧与终端 |
| 文案 | `lib/i18n/app-copy.ts`、`lib/bridge.ts`、`types.ts` | 中英文案；新桥接方法 |
| 测试 | `useTether.test.ts`（新）、`ide-reducer.test.ts`、`reducer.test.ts`、`persistence.test.ts`、`useCheckoutStatus.test.tsx`、`ExplorerView.test.tsx`、`SearchView.test.tsx`、`IdeSideBar.test.tsx`、`CommandPalette.test.tsx`、`test/fake-endpoint.ts`（新）；`visual-tests/workspace-modes.spec.ts` | 见 §5.3 |
| 视觉夹具 | `visual/app-stub.ts`、`visual/fixture-data.ts` | 夹具里的会话作用域方法（标明为夹具数据） |
| 探针 | `scripts/ui-probe/scenarios/m3-tether/`（新，10 步） | 打包应用里经真实 Core 的端到端场景，见 [ACCEPTANCE.md](ACCEPTANCE.md) §5 |
| 截图 | `design-lab/tether-screens.lab.ts`（新） | 夹具截图 7 张，见 [screenshots/README.md](screenshots/README.md)"工作树系留" |
| 验收收尾的修正 | `components/primitives/ContextMenu.tsx`、`base.css`、`ContextMenu.test.tsx` | 选中的菜单项画对勾，不再用与悬停相同的底色（`M3-L07`） |
| | `components/inspector/TerminalPanel.tsx` | 终端标签对项目检出用本地图标，与检出段一致（`M3-L08`） |

### 5.2 设计随实现修订的地方

| 原设计（DESIGN.md §4） | 现在 | 原因 |
|---|---|---|
| 窗口 < 880px 时检出段最短 72px | 最宽 168px，随命令中心收缩，模式标记隐藏，不隐藏检出段 | 560 / 820 宽实测：132px 时分支名几乎总被截成"lumencortex/…"，看不出是哪个工作树；168px 下命令中心仍保住标题行拖动区（`titlebar-drag.spec.ts` 560 / 820 两项通过） |
| 资源管理器标题写检出名 | 视图名（"资源管理器"）不让位，检出名在其后、先被截断 | 1440 宽实测：两者平分时视图名被截成"EXPLOR…" |

### 5.3 实际运行的检查

| 日期 | 检查 | 基线 | 结果 |
|---|---|---|---|
| 2026-11-28 | `go build ./...`、`go vet ./...`、`go test -count=1 ./...` | `c525186` + 本切片未提交修改 | 通过 |
| 2026-11-28 | `tsc --noEmit`；`npm run build` | 同上 | 通过（Vite 主包超过 500 kB 的警告，不是失败） |
| 2026-11-28 | Vitest（全部） | 同上 | 128 个文件、959 项中 958 项通过；`SkillsPanel.test.tsx`"keeps edit, save and delete…"一次失败，单独重跑两次 8 / 8 通过（与本切片无关的文件；只在全量并行时出现，记为 `M3-L04`） |
| 2026-11-28 | Playwright：`workspace-modes`、`titlebar-drag`、`responsive`、`shell-s4`、`ide-agent-panel` | 同上 | 70 / 70，含新增的系留端到端一项 |
| 2026-11-28 | Playwright（截图）：`design-lab/tether-screens.lab.ts` | `d863c3f` + 本节修改 | 7 / 7；窄窗两张第一次在侧栏点会话时超时（窄窗下侧栏是抽屉），改为在 1440 宽进入 IDE 后再调整宽度 |
| 2026-11-28 | 红 / 绿：`ContextMenu.test.tsx`（`M3-L07`） | 把 `ContextMenu.tsx` 换回 `d863c3f` | 旧实现 1 failed / 9 passed（选中项没有对勾），新实现 10 / 10 |
| 2026-11-28 | `tsc --noEmit`；Vitest `src/components/primitives`、`src/components/inspector` | 同上 | 通过；14 个文件、63 项 |
| 2026-11-27 17:23–17:30（UTC） | 打包应用探针 `m3-tether` 与 16 个回归场景 | 探针包 `d863c3f-dirty`（不含 `M3-L07`、`M3-L08`） | 17 个场景、198 步全部通过，见 [ACCEPTANCE.md](ACCEPTANCE.md) §4 |
| 2026-11-28 | Vitest（全部，`M3-L07`、`M3-L08` 之后） | 同上 | 第一次 131 个文件、964 项中 963 项通过：`useSessionsPage.test.tsx`"reads Core's pages to the end…"5847 ms 超时（A2-1 的测试，渲染 503 行；记为 `M2-L13`，给出明确时限）；之后全量 964 / 964 |
| 2026-11-28 | Playwright（全部，同上） | 同上；复用工作树里已在运行的 `vite` 开发服务器（34115 端口被一个 33 小时前启动的进程占用，不是本任务启动的，没有停止它） | 220 passed（4.2 min） |
