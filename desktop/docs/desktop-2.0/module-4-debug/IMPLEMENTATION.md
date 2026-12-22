# 模块 4：调试 — 实现记录

## D4-1 Agent 执行调试（2026-11-28，分支 `feat/desktop-2.0-harness-views`）

设计：[DESIGN.md §2](DESIGN.md)。Core 能力：`GetAgentDebugSnapshot` / `ControlAgentDebug`（暂停点表）与 Hub 命令 `resume` / `step`（继续、单步），均为 Desktop 当前绑定已有的接口，本切片不改 Go 侧。

| 部分 | 文件 | 说明 |
|---|---|---|
| 暂停计划 | `frontend/src/lib/agent-pause-points.ts` | 本机按会话保存暂停点与"下一轮开始时暂停"（键 `lcx-agent-debug`，读时逐项校验，最多 64 个会话、每会话 64 个点）；`withRunDebug` 把启用的点与一次性的 `pauseOnStart` 合并进 `AgentConfig.debug`；`startAgentRun` / `continueAgentRun` 发出后清掉 `pauseNext`；`sameBreakpoints` 按"哪里会停"比较；`forgetPausePlans` 在删除会话后（`useSessionMaintenanceActions.completeWorktreeCleanup`）清掉这些会话的计划（独立审核 `D41-IR-F02`） |
| 启动路径 | `frontend/src/app/hooks/useAgentActions.ts`、`frontend/src/lib/workflow-gate.ts` | 启动、继续、重试、评审反馈、确认闸门后继续都经上面两个函数；IDE 的 Agent 面板走同一个 Hook |
| 边界条与暂停点 | `frontend/src/components/timeline/AgentDebug.tsx`、`agent-debug-copy.ts`、`AgentDetail.tsx`、`timeline.css` | `AgentPauseBar`（停在哪里、原因、继续、"下一个边界"分体按钮 + "单步到"菜单）；`PauseNextToggle`；`PausePoints`（增删、启用、与运行的表不一致时"应用到本次运行" / "清除"）；`useRunDebug` 只在活的运行上读快照，随 Hub 视图修订号重读，不轮询 |
| 菜单 | `frontend/src/components/primitives/ContextMenu.tsx` | 新增可选 `className`（用 `option-menu` 变体让说明行完整换行）与 `at.endX` / `at.endY`（从控件打开的菜单向左 / 向上翻转时以控件右缘 / 上缘为终点，不盖住控件；`endY` 由独立审核 `D41-IR-F01` 补上）；不传时行为不变 |
| 图标与词 | `frontend/src/components/primitives/icons.ts`（`step`）、`frontend/src/lib/i18n/app-copy.ts` | 中英两套 `dbg*` 词；`tlUsage` 与 `dbgPointsForeign` 改为按数量取单复数的函数 |
| 旧控件 | 删除 `frontend/src/components/inspector/AgentDebuggerControls.tsx`；`ProgramDebugPanel.tsx` 的继续 / 暂停改用 `dbgContinue` / `hubPause` | Agent 调试只在时间线一处（`LC-D18`），旧的 500 ms 轮询控件不再保留 |
| 视觉夹具 | `frontend/src/visual/fixture-data.ts`、`app-stub.ts` | 子 Agent `reviewer` 停在暂停点 `pp-review`；`GetAgentDebugSnapshot` 返回其表（标明是夹具） |

### 已运行的检查（实现者自检）

| 检查 | 结果 |
|---|---|
| `npx tsc --noEmit` | 通过 |
| `npx vitest run`（全量） | 144 个文件、1096 个测试通过 |
| Playwright `timeline.spec.ts`、`sessions-batch.spec.ts`、`ide-agent-panel.spec.ts`（本工作树 dev 服务 34331） | 15 / 15 通过；新增"a paused agent's detail…"断言分体按钮、单步菜单三项与 Escape 关闭、已一致时不提示应用 |
| 边界条几何（Chromium 1440） | 详情栏 360 px；边界条 90 px 高（改前五个按钮折三行 122 px）；按钮行 244 / 301 px |
| 截图 | [screenshots/README.md](screenshots/README.md)，已逐张目视检查 |

### 打包应用验收与随之的修复

打包应用对真实 Core（本地开发分支，`LC-D15`）的验收：探针 `m4-d1`（14 步）全部通过，`AC-D-01`–`AC-D-03`、`AC-D-11`、`AC-D-12` 的证据与真实输入的范围见 [ACCEPTANCE.md](ACCEPTANCE.md) §1。验收中发现并修复三项（[../REVIEW_LEDGER.md](../REVIEW_LEDGER.md) 模块 4）：

| ID | 文件 | 修复 |
|---|---|---|
| `M4-L01` | `frontend/src/components/timeline/timeline-copy.ts`（`coreTime`）、`AgentDetail.tsx`、`TimelineView.test.tsx` | Core 的零时间（`0001-01-01T…`）当作没有时间，"启动于"写"—" |
| `M4-L02` | `scripts/ui-probe/scenarios/m2-a7/05-pause.js`、`06-resume.js` | 停住时到边界条里找"继续"，并断言动作行已没有"暂停" |
| `M4-L03` | `frontend/src/lib/i18n/app-copy.ts`（`hubCommandStale`，中英） | 过期提示写"已重新读取，请再试一次"，不再要人去刷新 |

修复后：`npx tsc --noEmit` 通过；`npx vitest run` 144 个文件、1097 个测试通过；打包回归见 ACCEPTANCE.md §1.4。

### 未完成

- 独立复核：已进行，PASSED WITH FIXES（[../reviews/d4-1/REVIEW.md](../reviews/d4-1/REVIEW.md)，`D41-IR-F01`–`F03`）。

## D4-2a 程序调试：设置与 Run and Debug 视图（2026-11-28，工作树 `wt/desktop-2.0-ide-editor`，分支 `feat/desktop-2.0-harness-views`）

设计：[DESIGN.md §3.1–§3.8、§3.14](DESIGN.md)。Core 能力：本地开发分支（`LC-D15`）的 `DebugOptions.Discover` 预置发现、`ProgramDebugState` / `Start` / `SetBreakpoints` / `ControlAndWait` / `Inspect` / `Stop` / `Transfer` 与授权；Desktop 只加一个开关与一次读取，不复制 Core 的调试逻辑。

| 部分 | 文件 | 说明 |
|---|---|---|
| 调试器配置（Go） | `internal/backend/dap_debugger.go`、`runtime.go`、`app_dap_debugger.go` | `hostDebugOptions`：有 `LCX_DEBUG_CONFIG` 用它（来源 `environment`），否则设置打开时交给 Core 的预置发现（`setting`），否则没有调试器；`OpenWorkspace` 记下来源，`Close` 清掉。`SetProgramDebugDiscovery` 只记开关，下一次打开项目生效；`GetProgramDebugHost` 不需要会话，报环境变量是否决定、开关、本项目打开时的来源与适配器 |
| 设置 | `frontend/src/lib/debug-discovery.ts`、`components/settings/DebugPane.tsx`、`debug-pane.css`、`settings-registry.ts`、`SettingsNav.tsx`、`SettingsPaneBody.tsx`、`SettingsSearch.tsx`、`SettingsView.tsx` | Settings → Debugging："查找这台 Mac 上的调试器"开关（本机偏好 `lcx-debug-discover`，`bridge.openWorkspace` 每次打开前交给 Go）；开关与本项目打开时不一致时写"重新打开项目后生效"并给"重新打开"；环境变量决定时开关不可用并说明；列出本项目的适配器及 Core 给的不可用原因 |
| 宿主对话 | `components/ide/debug/debug-model.ts`（`debugHost`）、`app/hooks/debug-conversation.ts` | 项目检出里宿主是 Agent 面板的对话，且只取在项目检出里运行的对话；没有时由用户点"新建调试对话"创建（不发模型请求），从不隐式创建；工作树检出里宿主是跟随的会话 |
| 视图 | `components/ide/debug/DebugView.tsx`、`DebugSection.tsx`、`DebugGrant.tsx`、`DebugLaunch.tsx`、`DebugSessionBar.tsx`、`DebugStack.tsx`、`DebugVariables.tsx`、`debug-copy.ts`、`debug.css` | §3.14 的状态阶梯：没有调试器 → 需重开 → 没有宿主 → 读取失败 → 授权卡 → 启动表单 / 会话；会话状态是圆点加文字；控制（继续 / 暂停、三种单步、停止）只在主人是你时可用，Agent 控制时给"接管"，你控制时给"交还给 Agent"；停止对话框三选一（终止 / 分离 / 取消）；断开写原因 |
| 数据 | `components/ide/debug/useProgramDebug.ts`、`useDebugInspection.ts`、`launch-memory.ts`、`lib/program-breakpoints.ts` | 按宿主读 `ProgramDebugState`，在宿主的 `debug.*` 事件上合并重读（100 ms），不轮询；动作串行；启动 = Start → 逐文件发送已保存断点（单个文件失败不终止启动）→ `configure` 并等 2 s；调用栈 / 变量按需分页读取，`stale` 引用重读而不当作空；每个检出记住上次的调试器、程序与参数 |
| 入口与壳 | `components/ide/IdeSideBar.tsx`、`app/WorkspaceChrome.tsx`、`WorkspaceLayers.tsx`、`WorkspaceView.tsx`、`route-tabs.ts`、`useWorkspaceCommands.ts`、`App.tsx`、`primitives/icons.ts` | IDE 活动栏"Run and Debug"（`⇧⌘D`），视图与其它侧栏视图一样常驻挂载 |
| 旧面板 | 删除 `components/inspector/ProgramDebugPanel.tsx`、`.test.tsx`、`program-debug.css` 及其独占的中英词条 | 程序调试只在 Run and Debug 一处（`LC-D18`）；编辑 / 内核 / 资源面板仍用的 `.pd-row` / `.pd-value` 移到 `runtime-inspector.css` |
| 视觉夹具 | `frontend/src/visual/debug-fixture.ts`、`visual-main.tsx`（`?debug=paused`） | 一个停在断点的程序（夹具数据，只用于版式；启动、单步、停止在夹具里仍然失败） |

### 实现中发现并修复

| ID | 问题 | 修复 | 红 / 绿 |
|---|---|---|---|
| `M4-L04` | 叶子变量的按钮是 `disabled`：不能聚焦、没有提示，被侧栏截断的值无法读全 | 叶子行保持可聚焦，`aria-disabled` 只用于运行中不可展开的行；提示写全 `名: 类型 = 值` | `DebugView.test.tsx`"keeps a paused program's leaf values focusable and readable in full"：改前覆盖文件上失败，改后通过 |
| `M4-L05` | `SettingsSheet.test.tsx` 新的 Debugging 页在 jsdom 里调用 Wails 桥而失败 | 该测试模拟 `programDebugHost`，与 Provider 页的做法一致 | 全量 Vitest 由 2 个失败变为通过 |
| `M4-L06` | 1024 宽时调用栈每一帧的 `文件:行` 都被截断（`runtime.g…`），而函数名占了固定的 60% | 函数名先让出宽度（`flex: 1`），位置不缩（最多 65%） | `run-debug.spec.ts`"plate: paused at 1024"断言没有被截断的位置：改前覆盖文件上 4 个位置被截断而失败，改后通过 |

### 已运行的检查（实现者自检）

| 检查 | 结果 |
|---|---|
| `npx tsc --noEmit` | 通过 |
| `npx vitest run`（全量） | 145 个文件、1105 个测试通过（新增 `DebugView.test.tsx` 8 个，含 `M4-L04` 的回归测试；`DebugPane.test.tsx` 3 个） |
| `scripts/with-local-core.sh`（`LCX_CORE_SOURCE=../core-req-02-host-file-read`）`go build ./...`、`go vet ./...`、`go test -count=1 ./...` | 通过；`go.mod` / `go.sum` 由脚本还原 |
| Playwright `run-debug.spec.ts`（新，6 个）+ `ide-agent-panel.spec.ts`、`workspace-modes.spec.ts`（本工作树 dev 服务 34125，临时配置跑完删除） | 28 / 28 通过；`M4-L06` 修复后 `run-debug.spec.ts` 重跑 6 / 6 |
| Playwright 全量（同一临时配置） | 第一次 230 / 232：`app.spec.ts` 的"the active tab is marked without colour…（light）"与"⇧⌘T reopens the closed tab; Control+Tab…"失败，失败现场被随后的运行清掉；那次运行与另一个 Playwright 运行、`M4-L06` 的临时 CSS 覆盖同时使用同一个 dev 服务。两项单独各重复 3 次 9 / 9 通过；全量重跑 232 / 232 通过。原因未确定，没有证据指向本切片 |
| 截图 | [screenshots/README.md](screenshots/README.md)，已逐张目视检查 |

### 未完成

- `AC-D-04`–`AC-D-06`、`AC-D-08`–`AC-D-10` 要在打包应用里对真实 `lldb-dap` 验收（D4-2 打包验收）；夹具只证明版式。
- 编辑器断点栏、当前行、调试工具条与 F5 系列键位（D4-2b，见下节），调试控制台与求值（D4-2c，`AC-D-07`）。
- 独立复核：已进行，PASSED WITH FIXES（[../reviews/d4-2a/REVIEW.md](../reviews/d4-2a/REVIEW.md)，`D42a-IR-F01`–`F10`）；修复已拣选到本分支（`0561fbd`–`af7ed91`）。

## D4-2b 编辑器断点栏、当前行、调试工具条与键位（2026-11-28，同一工作树与分支）

设计：[DESIGN.md §3.9–§3.11](DESIGN.md)。Core 能力与 D4-2a 相同，另用 `SetProgramExceptionBreakpoints`；没有新的 Go 代码。

| 部分 | 文件 | 说明 |
|---|---|---|
| 窗口级状态 | `components/ide/debug/useIdeDebug.ts`（新）、`app/hooks/useWorkspaceDebug.ts`（新）、`app/WorkspaceView.tsx`、`WorkspaceChrome.tsx`、`components/ide/IdeSideBar.tsx`、`DebugView.tsx` | 程序调试从侧栏视图移到窗口：配置、宿主、Core 的会话、选中会话的调用栈与变量、检出的断点、当前行，全窗口一份。Run and Debug、编辑器槽、工具条与键位读同一份，所以侧栏关着时 F 键与断点也可用。配置在 IDE 第一次到前台时按"项目 · 开关 · 打开次数"读一次，之后切换模式不再读（`M4-L08`） |
| 断点槽与当前行 | `components/ide/code/engine.ts`（`debugGutter`）、`CodeView.tsx`（`debug`、`cursorLineIn`）、`code.css`、`editors.tsx`、`EditorArea.tsx`（`codeDebug`） | 行号左侧一个 glyph 同时承载断点与帧箭头，不叠两个元素；悬停空行显示淡点；实心 / 空心 / 灰色由 `breakpointStatus` 决定，悬停写适配器说明或"已绑定到第 n 行"。停住时栈顶帧在检出内则以预览 Tab 打开该文件并整行底色 + 箭头；选中其他帧用选中色；每个"停止 · 帧"只滚动到该行一次 |
| 断点数据 | `lib/program-breakpoints.ts`、`components/ide/debug/debug-model.ts`（`breakpointStatus`） | 检出内按路径保存 `{line, enabled}`（每文件 128、总数 512）；异常过滤器按调试器记在本机（`lcx-debug-exception-filters`，每个调试器至多 16 个，至多 16 个调试器）。适配器尚未回答的行保持"已设置"，不闪成空心 |
| 发送 | `components/ide/debug/useProgramDebug.ts` | 启动：断点逐文件 → 已记住且适配器声明过的异常过滤器 → `configure`；过滤器失败不中止启动，写原因。本窗口启动的活会话在断点改动时立即整表发送该文件；Agent 的会话保留 Agent 的断点。勾选过滤器：记住，并在会话活着且主人是你时立即发送 |
| "断点"分区 | `components/ide/debug/DebugBreakpoints.tsx` | 按文件分组：勾选启用、`文件:行`、验证状态、移除；"全部移除"；"中断于异常"组只列适配器声明的过滤器 |
| 工具条 | `components/ide/debug/DebugToolbar.tsx`（新）、`EditorTabs.tsx`（`trailing`）、`debug.css` | 最右编辑器组 Tab 行右端：状态点 + 状态词、继续 / 暂停、三种单步、停止；Agent 控制时"Agent 控制中" + "接管"；该组没有编辑器时占一条同高空行。窗口唯一的停止对话框也在这里，工具条、侧栏与 `⇧F5` 共用（`M4-L07`） |
| 键位 | `workbench/commands/default-keybindings.ts`、`app/hooks/useKeybindings.ts`（`codeFocus`）、`app/useWorkspaceCommands.ts`、`command-titles.ts`、`components/settings/settings-registry.ts` | `F5` / `⇧F5` / `F10` / `F11` / `⇧F11` 只在 IDE 在前时，终端里也生效；`F9` 只在代码编辑器有焦点时，取该编辑器的光标行，diff 不设断点。键位表新增"调试"分组 |
| 读取 | `components/ide/debug/useDebugInspection.ts` | 记下读到的 `stopEpoch` 与停住的线程，当前行只用本次停止读到的栈顶 |
| 夹具 | `frontend/src/visual/debug-fixture.ts` | 栈顶改为夹具 `runtime.go` 真实存在的第 34 行（原第 132 行超出文件，编辑器上的当前行无从显示）；`lldb` 声明 `cpp_throw` / `cpp_catch` |
| 测试工具 | `frontend/src/test/debug-harness.tsx`（新） | 组件测试用的"窗口提供的 Run and Debug"：`useIdeDebug` + `DebugView` + 停止对话框；三个调试测试文件共用 |

### 实现中发现并修复

| ID | 问题 | 修复 | 红 / 绿 |
|---|---|---|---|
| `M4-L07` | 设计的浮动工具条（编辑器区顶部居中、Tab 行下 6 px）落在编辑器自己那一行上：1440 宽盖住面包屑，1024 宽盖住面包屑、检出范围标签与"在此文件中搜索" | 改为最右编辑器组 Tab 行右端的占位条；DESIGN §3.11 修订 | 红：几何测量脚本（Chromium，`?debug=paused`），1440 重叠 1 个元素，1024 重叠 3 个。绿：`run-debug.spec.ts`"a stop opens its file as a preview…"在 1440 与 1024 断言编辑器行内的按钮、导航、范围标签与工具条无重叠，通过。该断言没有对浮动版本运行过 |
| `M4-L08` | 窗口级的配置读取以"IDE 在前"为依赖，每次切到 IDE 都调用 `GetProgramDebugHost`，违反模块 1 的"切换模式不向 Core 发请求" | 按"项目 · 开关 · 打开次数 · 重试"只读一次；IDE 退到后台期间到达的回答仍按最新请求落地 | 红：`workspace-modes.spec.ts`"a switch asks nothing of Core…"与 `ide-agent-panel.spec.ts`"a switch leaves the panel's conversation…"各得到 3 次 `GetProgramDebugHost` 而失败。绿：修复后这两个文件与 `run-debug.spec.ts` 34 / 34 通过 |

与 D4-2a 独立审核修复的合并：审核分支的 12 个提交先拣选，D4-2b 的改动再叠上去；冲突在 `useProgramDebug.ts`（启动时发送过滤器，保留审核的 `current()` 检查，过滤器失败的提示也只在宿主未变时出现）与 `DebugView.tsx`（会话数改用审核的 `program.live`）。审核新增的两个测试文件改用共用的测试工具。

### 已运行的检查（实现者自检）

| 检查 | 结果 |
|---|---|
| `npx tsc --noEmit` | 通过 |
| `npx vitest run src/components/ide/debug src/app` | 282 个测试通过（新增 `debug-model.test.ts` 6 个、`DebugView.test.tsx` 中启动时发送过滤器与勾选后记住 2 个、`useWorkspaceCommands.test.tsx` 中调试键 2 个） |
| Playwright `run-debug.spec.ts`（12 个，D4-2b 新增 6 个）+ `ide-agent-panel.spec.ts`、`workspace-modes.spec.ts`（本工作树 dev 服务 34125，临时配置） | 34 / 34 通过 |
| 窄宽度（临时脚本，跑完删除） | 768 浅、560 深：工具条 208 px，Tab 列表 478 / 328 px，无溢出、无重叠；560 时 Agent 面板按既有窄布局覆盖编辑器，关掉面板后工具条可见 |
| 截图 | [screenshots/README.md](screenshots/README.md)，已逐张目视检查 |

### 未完成

- D4-2 打包验收：真实 `lldb-dap` 下的断点验证、当前行、单步与 F 键（WKWebView 里 F 键是否先被系统或 Monaco 拿走也要在打包应用里确认）。
- 每个检出 × 调试器记住上次的启动（D4-2a 审核 `O01`）：仍按检出记一份，未改。
- 独立复核：已进行，PASSED WITH FIXES（[../reviews/d4-2b/REVIEW.md](../reviews/d4-2b/REVIEW.md)，`D42b-IR-F01`）；修复与审核记录已拣选到本分支（`9d8a570`、`ac43306`）。

## D4-2c 调试控制台与求值、"Agent"小节（2026-11-28，同一工作树与分支）

设计：[DESIGN.md §3.12–§3.13](DESIGN.md)（按 Core 事实修订："运行代码"关时 Core 只按变量名查找，不执行目标代码）。Core 能力：`EvaluateProgramDebug`（D4-2a 已有的 Go 适配层，`internal/backend/dap_debugger.go`）、Core 的 `debug.*` 事件、`GetHubView`（Harness 已有）与 `agent.paused` / `agent.resumed`（`runtime/hub_control.go` `noteDebugState`）；没有新的 Go 代码。对照的 Core 源码：`b21049c` `internal/debugger/manager.go` `Evaluate`（只读路径 `identifier` 正则、前 8 个作用域 × 每个前 100 个变量、`ErrDenied`、"not in bounded visible scopes"）与 `emit` 的事件名、字段。

| 部分 | 文件 | 说明 |
|---|---|---|
| 底部面板 | `app/hooks/usePanelDock.ts`（新，取代 `useTerminalDock.ts`）、`app/WorkspacePanel.tsx`（新）、`WorkspaceChrome.tsx`、`WorkspaceView.tsx`、`components/inspector/TerminalPanel.tsx`（`title`）、`shell.css` | IDE 面板两个视图"终端 \| 调试控制台"，以分段控件作 Tab 行放在视图标题处；Agents 面板只有终端、没有 Tab 行。视图第一次显示时挂载，之后隐藏不卸载：只打开控制台不启动 shell，切视图或切模式不丢正在运行的命令和未发送的表达式。每个工作区记自己的开 / 关，关闭时焦点回到打开前的位置 |
| 键位 | `default-keybindings.ts`、`useWorkspaceCommands.ts`、`command-titles.ts`、`EditorArea.tsx`（水印） | `⌃\`` 改为"切换终端"（显示终端时关闭，否则显示终端）；新增 `⇧⌘Y`"切换调试控制台"（从 Agents 按会把 IDE 带到前台）；`⌘J` 仍是切换面板、停在上次的视图。命令面板新增这两项 |
| 记录 | `components/ide/debug/useDebugConsole.ts`（新） | 窗口一级收听 Core 的 `debug.session.started/attached/stopped/lost`、`debug.stopped/continued/exited/terminated`，按 `debugId` 分开；每会话至多 500 行、窗口至多 16 个会话（最近写入的保留），只在内存。`debug.output` 等不记 |
| 求值 | 同上 + `useIdeDebug.ts`（`console`） | 在调用栈选中的帧求值，一次一个；"运行代码"按会话记、默认关，只有宿主会话有"允许有副作用的求值"授权时可开。关：Core 拒绝非变量名时写"只读求值只能查变量名"，变量不在可见作用域时写"所选帧里没有该变量"，其余错误照 Core 的话；开：成功后重读所选帧。`notGranted` / `stale` 各自写明，过期时重读该停顿。不能求值时（没有会话 / 已结束 / Agent 控制 / 运行中 / 正在读取或读到的是旧停顿）输入框禁用并写原因 |
| 视图 | `components/ide/debug/DebugConsole.tsx`（新）、`debug.css`、`icons.ts`（`clearLog`） | 记录（`role="log"`，等宽，时间列）在上、输入行在下；首行固定说明"程序输出不在这里"（`CORE-REQ-14`）。输入：`Enter` 求值，输入法的 `Enter`（`isComposing` / `keyCode 229`）只确认候选；`↑` / `↓` 翻本会话历史并在走出历史时还回草稿；至多 1024 个字符。会话多于一个时标题里有选择器（与 Run and Debug 的选择是同一个）。读者滚上去时新行不拉回底部 |
| 夹具 | `frontend/src/visual/debug-fixture.ts` | `EvaluateProgramDebug` 按 Core 的只读规则回答（名字查夹具变量，其余拒绝；要副作用时回 `notGranted`），值是夹具的 |
| "Agent"小节（§3.13，双栖） | `components/ide/debug/usePausedAgents.ts`（新）、`DebugAgents.tsx`（新）、`DebugView.tsx`（`agentRuns`、`links.onOpenTimeline`）、`IdeSideBar.tsx`、`WorkspaceChrome.tsx`、`WorkspaceView.tsx`（`openTimeline`）、`debug.css`、`app-copy.ts`（`rdAgents` / `rdAgentIn` / `rdAgentOpen`）、`test/debug-harness.tsx` | 每个活运行（`activeRuns`，至多 16 个）读一次 `GetHubView`，留 `live` 且 `paused` 的 Agent；`agent.paused` / `agent.resumed` 合并 150 ms 后重读，晚到的旧读取丢弃，同一 Agent 只列一次，读取失败的运行跳过。行文用时间线的词（`boundaryWord` / `pauseReasonWord`），点击切到 Agents、打开根对话的时间线。没有停住的 Agent 时不出现；有时在视图任何状态下都排在最后。只读，不发控制命令 |

### 实现中发现并修复

| ID | 问题 | 修复 | 红 / 绿 |
|---|---|---|---|
| `M4-L09` | 原设计写"允许副作用"开关、关时"计算没有副作用的表达式"。Core 的只读路径不执行任何目标代码，只按名字查变量：`a + b` 关着时一定被拒，照原设计做会把 Core 的正常拒绝显示成"调试失败" | DESIGN §3.12 改为"运行代码"，关时占位"变量名"，被拒写规则而非失败 | 源码事实（`manager.go:1010-1013`）；`useDebugConsole.test.ts`"looks a name up without running code…"与 Playwright"⇧⌘Y opens the Debug Console…"断言拒绝写规则 |
| `M4-L10` | Core 对"非变量名的只读求值"与"控制被拒"都返回 `debug operation denied`，只看字符串会把后者也说成只读规则 | 只有输入不是标识符时才归为只读规则，否则照 Core 的话 | `useDebugConsole.test.ts` 同一测试最后一步（名字被拒 → 显示 `rdErrorDenied`） |
| `M4-L11` | 输入框自带的全局 `:focus-visible` 描边与输入行的焦点线叠成两层框（截图可见） | 输入不画自己的描边，整行一圈焦点环 | 目视：`d4-2c-console-1440-*` 重拍前后 |
| `M4-L12` | 打包验收 D4-2（真实 Core + 真实 `lldb-dap`）发现：会话运行中才打开"允许有副作用的求值"，Core 的授权读回为开，但该会话的"运行代码"被 Core 以 `notGranted` 拒绝——Core 在会话启动时定下权限（`runtime/dap_debugger.go` `startProgramDebug` 写 `opts.AllowEvaluate`），之后放宽不传到已在运行的会话。原实现以对话授权决定开关可用，于是开关可开、求值被拒、并误写"需要在'权限'里允许" | `useProgramDebug` 记下授权放宽前 Core 列出的会话（放宽前再读一次 Core，含 Agent 刚启动的；授权为关时读到的会话也记），`runsCode(session)` 对它们为假；控制台对这些会话的开关不可用并写"需要重新启动"；Core 仍拒绝时再读 Core 的授权：开着 → 写"会话在授权之前启动"并记下该会话，关了 → 写"需要授权"；"权限"分区有活会话时写明放宽只作用于之后启动的会话（DESIGN §3.3） | 红：撤回四个实现文件后 `DebugSessions.test.tsx`"lets only sessions started after the grant run code"、`useDebugConsole.test.ts`"says a session started before the grant…"、`DebugConsole.test.tsx`"…needs a restart (M4-L12)"失败；绿：全部通过；打包 `m4-d2` 步骤 10（授权后同一会话"需要重新启动"）与 12（之后启动的会话 `i * 10 + total` = 10） |
| `M4-L13` | 同一次打包验收：分离后的提示写"已分离，程序继续运行"，但 Core 不报告启动的程序的 pid（`targetPid` 只在附加时有），Desktop 无从确认；lldb 启动的程序分离后可能随之结束（`DEBUG-DETACH-001`）。探针按进程表记录：同一程序（`build/app 30`）停在断点时分离，7 次运行（`/tmp/lcx-ui-probe/2026-11-28T08-41-56Z` 至 `…09-04-36Z`）中 1 次随即结束（`08-41-56Z`），6 次仍在运行、已不在应用之下 | 分离提示改为"已分离，调试器不再控制这个程序"，适配器是 lldb 时加"lldb 启动的程序可能已随之结束"（DESIGN §3.7）；打包步骤按进程表记录程序是否仍在，不作为通过条件 | 红：`cleanupText` 回到旧文案时 `DebugSessions.test.tsx`"reports a detach as a detach…"失败；绿：通过；打包步骤 11 的提示文字与 runner 的 `alive` / `find` 记录 |
| `M4-L14` | 同一次打包验收：没有断点时启动，程序在运行，视图却一直是"配置中"——Core 只在适配器的 `continued` 事件上把会话改成 `running`（`internal/debugger/manager.go` 事件循环），`lldb-dap` 在 `configurationDone` 之后不发它；暂停按钮因此不可用 | `useProgramDebug` 记下本窗口启动、且 Core 已执行 `configure` 的会话；Core 仍报 `configuring` 时这些会话显示为"运行中"（控制随之可用）。Agent 启动的会话 Desktop 不知是否已配置，照 Core 的词。Core 侧缺口登记为 `CORE-REQ-15` | 红：去掉记下已配置的一行后 `DebugSessions.test.tsx`"shows a launched session running once Core carried out its configure"失败；绿：通过；打包步骤 14（Core `configuring`、视图"运行中"） |
| `M4-L15` | 同一次打包验收：授权卡写"对话里的 Agent 也可以用它启动和控制调试"，但默认（"工作区"权限、未受信任的项目）下 Agent 调用 `debug_start` 被 Core 以"tool is not allowed in the current working set"拒绝——Core 只在运行权限为"完全访问"、项目受信任、运行开始时已授权时给出调试工具（`runtime/dap_tools.go` `debugTools`） | 授权卡说明写明前两项（DESIGN §3.3）；不替用户提升权限或信任。打包步骤 16 照用户的做法：设置 > 工作区信任 > 信任此项目，Agent 面板的权限选"完全访问" | 文案变化，无行为可测；打包步骤 02 记录授权卡说明，步骤 16 记录信任读回为真与 Agent 的会话 |
| `M4-L16` | 打包验收截图复查：你自己启动的会话（快照没有 `runId`）也给"交还给 Agent"。Core 只让 Agent 控制它自己的运行启动的会话（`runtime/dap_tools.go` `runDebugger.control`，否则"debug session belongs to another run"），所以交出去后 Agent 不能用它，你的控制也随主人变化而不可用，直到再按"接管" | `DebugSessionBar` 只在会话带 `runId` 时给"交还给 Agent"（DESIGN §3.5） | 红：`DebugSessions.test.tsx`"offers Hand Back to Agent only on a session the Agent's run started"在修复前失败（你启动的会话上出现按钮）；绿：通过，Agent 的会话被接管后按钮仍在并以其 `epoch` 调用 Core `Transfer`；打包重跑见 ACCEPTANCE §5 |

### 已运行的检查（实现者自检）

| 检查 | 结果 |
|---|---|
| `npx tsc --noEmit` | 通过 |
| `npx vitest run`（全量，含拣选的 D4-2b 审核修复） | 控制台：153 个文件 1147 个测试通过（新增 `useDebugConsole.test.ts` 6 个、`DebugConsole.test.tsx` 5 个、`usePanelDock.test.ts`、`useWorkspaceCommands.test.tsx` 中面板键 2 个；`useTerminalDock.test.ts` 随文件删除，其断言并入 `usePanelDock.test.ts`）。"Agent"小节后：154 个文件 1153 个测试通过（新增 `DebugAgents.test.tsx` 6 个；去掉"晚到的旧读取丢弃"一行后"drops a read that a newer one overtook"失败、恢复后通过）。与 Playwright 同时跑的一次全量里 `TimelineView.test.tsx`"says why the stream ended…"与 `DebugInspection.test.tsx`"reads a scope's variables past the first 100…"超时失败，单独跑与随后单独的全量都通过——负载下的计时，记录不修 |
| 架构阈值 | 第一次全量 `architecture.test.ts` 报 `WorkspaceView.tsx` 354 行（上限 350）：`openTimeline` 移入 `useWorkspaceCommands`（与 `openThread` 同处），`WorkspaceView.tsx` 回到 350 行以内 |
| Playwright `app`、`ide-agent-panel`、`shell-s4`、`titlebar-drag`、`workspace-modes`、`run-debug`（本工作树 dev 服务 34171，临时配置，跑完删除） | 193 / 193 通过（加控制台用例前）；`run-debug.spec.ts` 加 6 个控制台用例与 3 个"Agent"小节用例后，`run-debug` + `workspace-modes` + `timeline` 42 / 42 通过（"the host follows…"的宿主按钮选择器加 `exact`：小节的行也含对话标题） |
| 截图 | `d4-2c-console-{1440-light,1440-dark,560-dark}.png`、`d4-2c-agents-1440-{light,dark}.png`，已逐张目视检查 |

### 未完成

- 打包应用对真实 `lldb-dap` 的求值（`AC-D-07`）与 `⇧⌘Y` 是否先到达本应用（macOS"服务 → 新建便笺"的默认键），并入 D4-2 打包验收。
- 被调试程序的输出：Core 丢弃 DAP `output` 正文（`CORE-REQ-14`），控制台只写明这一点。
- 独立复核：未进行。
