# D4-2c（IDE 调试控制台与求值）— 独立审核报告

> 审核者：`D42cReview`（没有参与 D4-2c 的实现）。
> 运行时报告的模型：`local-anthropic/combo/claude-opus-5-5`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-d4-2c`，分支 `review/desktop-2.0-d4-2c`，起始 `2d87b36`。
> 修复提交 `7e5de9d`（`D42c-IR-F01`）、`0f04d87`（`F02`）、`c7fd20e`（`F03`）排在本报告之前；本报告与台账、ACCEPTANCE §4.4 一起提交。

## 1. 范围

被审核的区间是 `ac43306..2d87b36`（分支 `feat/desktop-2.0-harness-views`）：`886e5ca`（功能）、`75ca4cf`（文档）、`2d87b36`（图版）。代码部分：底部面板（`usePanelDock.ts` 取代 `useTerminalDock.ts`、`WorkspacePanel.tsx`、`WorkspaceChrome.tsx` / `WorkspaceView.tsx` 接线、`TerminalPanel.tsx` `title`、`shell.css`）、键位（`default-keybindings.ts`、`useWorkspaceCommands.ts`、`command-titles.ts`、`EditorArea.tsx` 水印）、记录与求值（`useDebugConsole.ts`、`useIdeDebug.ts` `console`）、视图（`DebugConsole.tsx`、`debug.css`、`icons.ts`）、中英词条（`app-copy.ts`）、夹具（`visual/debug-fixture.ts`）与测试。

设计契约：module-4-debug DESIGN §3.12（已修订："运行代码"关时 Core 只按名字查变量）、§3.15 `AC-D-07`；IMPLEMENTATION"D4-2c"；ACCEPTANCE §4；模块 1：切换 Agents / IDE 不向 Core 发请求、不重建 / 停止终端、不丢未发送的输入；面板关闭时焦点回到打开前的位置（module-1-shell DESIGN §6.11）；终端焦点下的键位白名单（`LC_DESKTOP_DETAILED_INTERACTION_SPEC.md` §7.3）。对照的 Core（只读）：`wt/core-req-02-host-file-read`（`b21049c` 线）`internal/debugger/manager.go` `Evaluate`（`identifier` 正则、前 8 个作用域 × 前 100 个变量、`ErrDenied`、`not in bounded visible scopes`、`len(expression) > 1024` 与 `frame < 0` 也是 `ErrDenied`）、`lock`（主人 / epoch 不符返回 `ErrStale`，不是 `ErrDenied`）、`emit` 与 `events`（`debug.<DAP 事件>` 全部转出，字段 `reason` / `threadId` / `exitCode` / `stopEpoch`；`debug.session.started|attached|lost|stopped`）；Desktop Go 适配层 `internal/backend/dap_debugger.go` `ProgramDebugEvaluate`（`ErrEvaluateNotGranted` → `notGranted`，过期引用 → `stale`，其余照传）。

没有修改：Core、实现者工作树 `wt/desktop-2.0-ide-editor`、其他工作树、工作区 `TODO.md`。没有推送、合并、打标签。本工作树的 `frontend/node_modules` 原是指向实现者安装的符号链接：在它上面 `workspace-modes.spec.ts`"Explorer: a click previews…"稳定失败（TextMate 词法颜色只有 1 种，3 / 3），于是 `unlink` 该链接（实现者的目录未动）并在本工作树 `npm ci`，之后该用例通过（2 / 2），下文所有结果都基于本工作树自己的安装。本审核自己的 Vite（`127.0.0.1:34180`）与临时 Playwright 配置 `playwright.review.config.ts`（`baseURL` 指向它、`webServer: undefined`）跑完后停止 / 删除；临时用例 `zz-review-raf.spec.ts` 已删除；Playwright 重写的图版已还原为提交里的版本（修复不改变版式）。

**结论：PASSED WITH FIXES。** 两条 P2 / P3 产品缺陷与一条 P3 测试缺陷已复现、修复并给出红 / 绿（§3）；其余重点区域按 §2 核对通过；观察项 §4 不阻塞。

## 2. 核对结果

| 重点 | 核对（证据） | 结论 |
|---|---|---|
| (a) `usePanelDock`：每工作区开 / 关、视图首次显示才挂载、焦点 | `open` 按工作区记；`ideView` 只属于 IDE，Agents 的 `shown` 恒为终端；终端 / 控制台各自 `*Mounted`，首次 `reveal` 才置真，此后不卸（`WorkspacePanel` 用 `hidden`）。只开控制台不挂终端：`run-debug.spec.ts`"⇧⌘Y opens…"断言没有 `StartTerminal`。`⌃\``：显示终端时关、否则切到终端；`⇧⌘Y`：控制台在前时关、否则显示；`⌘J` 停在上次视图（单元与 Playwright 都覆盖）。从 Agents 按 `⇧⌘Y` 打开时，"打开前的焦点"记在 Agents 里一个即将 `inert` 的元素上 | `F02` 已修 |
| (b) `WorkspacePanel` / `WorkspaceChrome` 接线 | IDE 才有 Tab 行（`role="tablist"`，两个 `role="tab"` 带 `aria-controls`，视图容器 `role="tabpanel"`）；Agents 面板无 Tab 行、终端标题与"关闭终端 ⌃\`"照旧；IDE 里关闭按钮写"关闭面板 ⌘J"并关闭整个面板。IDE 顶栏终端按钮的按下态 = 面板开且终端在前；`bottomLabel` 随模式。切换模式只改 `mode` 派生值，不发 Core 请求、不重挂终端：`workspace-modes.spec.ts` 全部通过（含"a switch keeps the Agents composer's draft and focus, and the one terminal…"） | 通过（观察 `O06`） |
| (c) 键位 | `ctrl+\`` → `toggleTerminal`、`shift+mod+y` → `toggleDebugConsole`，都 `when: hasProject`、`inTerminal: true`；`useKeybindings` 在捕获阶段先于 xterm 处理；`run` 在模态层打开时统一拒绝。`toggleDebugConsole` 在非 IDE 时派发 `setMode: ide`（`useWorkspaceCommands.test.tsx`、`run-debug.spec.ts`"the Debug Console is the IDE's…"）。命令面板两项、水印改指 `toggleTerminal` | 通过（观察 `O07`） |
| (d) 记录：事件、按 `debugId`、500 行 / 16 会话 | 窗口一级 `onRuntimeEvent`，不按宿主过滤（DESIGN"控制台没打开也照记"、按会话分开）；`eventEntry` 只收 Core 实际发出的 `debug.session.started/attached/lost/stopped` 与 DAP 的 `stopped/continued/exited/terminated`，`debug.output` / `thread` / `module` 等返回 `null`；字段名与 Core `emit` 一致（`reason`、`threadId`、`exitCode`、`cleanupFailed`）。`appendLine`：超过 500 行丢最早一行，写入的会话移到最近，超过 16 个丢最久未写的；"清除"删当前会话 | 通过（观察 `O01`、`O02`、`O05`） |
| (e) 一次一个求值、只读拒绝的分类（`M4-L09` / `M4-L10`） | `busy` 引用 + `evaluating` 状态，`finally` 复位；关着"运行代码"时：输入不是标识符且 Core 说 `debug operation denied` → 只读规则；`not in bounded visible scopes` → "没有该变量"；其余照 Core 的话（`coreErrorText`）。核对 Core：只读路径里 `ErrDenied` 只来自非标识符、`> 1024` 字节或 `frame < 0`；1024 字节以上的输入必然不是 ASCII 标识符，`frame` 来自已读调用栈；`lock` 的主人 / epoch 不符是 `ErrStale`（"debug control epoch is stale"），不会被误归为只读规则 | 通过（观察 `O04`） |
| (f) `notGranted` / `stale`、副作用求值后重读、答复落地时会话 / 帧已变 | `notGranted` 与 `stale` 各自成行；`stale` 重读该停顿。但答复回来时用的是**发问那次渲染**的 `inspection.openFrame` / `reload`：其 `readable` 是旧的，读取却走 `controlRef`（此刻选中的会话）。期间换了会话：用旧会话的帧号去读新会话、写进新会话的视图；同会话里换了帧：选中帧被拉回发问的那一帧 | `F01` 已修 |
| (g) `DebugConsole`：IME、历史 / 草稿、1024、禁用原因、滚动、无障碍 | `Enter` 在 `isComposing` / `keyCode 229` 时不求值；`↑` 从最后一条开始、`↓` 走出历史还回 `kept` 草稿，输入或换会话时清空浏览状态；`maxLength=1024`（UTF-16 单位，DESIGN 已写明 Core 按字节）；不能求值时输入框 `disabled` 并 `aria-describedby` 原因；"运行代码"无授权时禁用并写"需要授权"。记录 `role="log"`（隐含 `aria-live=polite`）、可聚焦；在末尾时跟随新行，滚上去后不拉回。草稿在组件状态里，隐藏 / 切模式不卸载，不丢 | 通过（观察 `O01`、`O03`、`O08`） |
| (h) 中英词条 | 新增 34 个键（`cmdToggleDebugConsole`、`cmdToggleTerminal`、`panelViews`、`debugConsole`、`closePanel`、`dc*` 29 个）中、英各一次，占位符（`{name}`、`{what}`、`{reason}`、`{thread}`、`{code}`）一致；`tsc` 通过 | 通过 |
| (i) 夹具 | `EvaluateProgramDebug`：要副作用 → `notGranted`（与夹具授权 `allowEvaluate: false` 一致）；非标识符 → `Error("debug operation denied")`（= Core `ErrDenied` 文本）；找不到 → `variable "x" not in bounded visible scopes`（= Core `%q` 格式，ASCII 名下相同）；值取自夹具变量；注释与 screenshots/README 写明是夹具值。不模拟帧选择、1024 上限与状态检查，属夹具简化 | 通过 |
| (j) Playwright 用例与图版 | 基线 51 / 51 通过；但图版用例在 `⇧⌘Y` 后不等焦点就打字，本审核 13 次里失败 1 次 | `F03` 已修 |

## 3. 发现

| ID | 严重度 | 触发 / 影响 | 复现（改前失败） | 根因 | 修复 | 红 / 绿 | 提交 |
|---|---|---|---|---|---|---|---|
| D42c-IR-F01 | P2 | 打开"运行代码"求值（适配器求值可等到 Core 的 15 s 上限），答复回来前在"运行和调试"或控制台标题的选择器里换到另一个停住的会话：旧会话的帧号被拿去向新会话的适配器读 `scopes`，结果连同旧帧号 / 线程写进新会话的视图（调用栈选中帧与变量错乱；读代码推断：新会话正在运行时，旧闭包的 `readable` 仍为真，读取会向运行中的会话发出并把 Core 的状态错误写进视图，未单独测量）；同一会话里在调用栈换了一帧：选中帧被拉回发问的那一帧（违背 DESIGN §3.12"保持所选帧"）。`stale` 答复同理会重读此刻显示的另一个会话 | `useDebugConsole.test.ts`"an answer that lands after the selection moved"三项，用真实的 `useDebugInspection`：① 换会话后不应再读任何东西、新会话帧仍为 50；② 换帧后应重读帧 10、不读帧 9、选中仍为 10；③ 换会话后 `stale` 不应重读新会话 | `evaluate` 在 `await` 之后调用闭包里的 `inspection.openFrame(threadId, frame)` / `inspection.reload()`；`openFrame` 用闭包里的旧 `readable`，读取目标却是 `controlRef.current`（此刻的会话），落地只受 `serial` 保护，而换会话后的新 `serial` 已在调用前递增 | `useDebugConsole` 用引用保存最新的 `{ session, inspection }`；副作用求值成功后，只在仍是同一会话、同一停顿（`view.stop === session.stopEpoch`、非 `frozen`）时重读**此刻选中**的帧；`stale` 只在仍是所问会话时 `reload` | 红：3 failed / 7 passed；绿：10 passed | `7e5de9d` |
| D42c-IR-F02 | P3 | 在 Agents（例如输入框里）按 `⇧⌘Y`：IDE 到前台、控制台拿到焦点；再按 `⇧⌘Y`（或 `⌘J`、关闭按钮）关闭面板：焦点被还给 Agents 里那个已 `inert` 的元素，`focus()` 无效，键盘落到 `<body>`，此后按键无处可去（module-1-shell §6.11"关闭时焦点回到打开前的位置"） | `run-debug.spec.ts`"⇧⌘Y from Agents and ⇧⌘Y again: the keyboard stays in the IDE"：关闭后 `document.activeElement` 为 `body`（期望在 IDE 里、可见）；`usePanelDock.test.ts`"from Agents, remembers where the IDE put focus on arrival…" | `reveal("ide", …)` 在按键当时记下 `document.activeElement`，那时 IDE 还没到前台，焦点仍在 Agents；本切片之前面板只在当前工作区打开，没有跨工作区的情形 | 目标工作区不在前台时不立即记，置 `arriving`；`usePanelDock` 的 `useLayoutEffect([mode])` 在该工作区到前台后记下焦点（此时子组件 `useModeFocus` 的布局副作用已把焦点放进 IDE；控制台自己的聚焦在下一帧）；关闭时清掉未完成的记录 | Playwright 红：1 failed（`Received: "body"`），绿：1 passed；Vitest 红：1 failed / 6 passed，绿：7 passed | `0f04d87` |
| D42c-IR-F03 | P3（测试） | `run-debug.spec.ts`"plate: the Debug Console at …"在 `⇧⌘Y` 后立即打字；控制台在下一动画帧才拿到焦点，先打的键落在别处，第一个结果永远不出现。本审核基线 13 次运行失败 1 次（1440 浅色） | 临时用例（已删除）把 `requestAnimationFrame` 延迟 150 ms：照原步骤 1 failed，先等输入框获得焦点 1 passed | 用例缺少其它控制台用例都有的 `await expect(consoleInput(page)).toBeFocused()` | 图版用例在打字前等输入框获得焦点 | 见左；修复后图版三项连同必跑集合通过 | `c7fd20e` |

## 4. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 处置 / 建议 |
|---|---|---|---|
| D42c-IR-O01 | P3 | 滚动跟随用一个 `atEnd` 引用，不分会话：在会话 A 的记录里滚上去后换到会话 B，B 的记录不会停在末尾，直到读者自己滚到底 | 记录；需要时换会话时把 `atEnd` 复位为真 |
| D42c-IR-O02 | P3 | 历史（每会话 ≤ 100 条）与"运行代码"开关按会话存在引用 / 状态里，不随记录的 16 个会话上限淘汰；随窗口里出现过的会话数增长（量很小） | 记录；可在 `appendLine` 淘汰会话时一并删 |
| D42c-IR-O03 | P3 | "一次一个"是窗口级的：会话 A 的求值在等时，切到会话 B 按 `Enter` 什么也不发生，草稿保留，但界面没有"正在求值"的提示（`evaluating` 只用于拦截） | 记录；可在输入行显示忙碌状态 |
| D42c-IR-O04 | — | "运行代码"开时，超过 1024 字节但不足 1024 个字符的输入（中文）被 Core 以 `denied` 拒绝，显示"调试操作被拒绝"；DESIGN §3.12 已写明 | 与设计一致；需要时在前端按 UTF-8 字节限制 |
| D42c-IR-O05 | — | IntelliJ（MCP）路径下 Core 的 `debug.stopped` 只带 `status`，没有 `reason` / `threadId`，控制台会写"已停住："后面为空；`lost` 的原因是 Core 的英文原文（与"运行和调试"一致） | 记录；接入 IntelliJ 时给空原因一个词 |
| D42c-IR-O06 | P3 | 面板 Tab 行（`role="tablist"`）没有方向键切换与游走 `tabIndex`，两个 Tab 都是 Tab 键停靠点；与 `AgentEditor` 的 Tab 行一致，`EditorTabs` 则有方向键 | 记录；VoiceOver 打包验收时一并看 |
| D42c-IR-O07 | — | `⇧⌘Y` 没有 `ideFront` 条件，Agents 的终端有焦点时也不交给 Shell（随后把 IDE 带到前台，与 DESIGN §3.12 一致）；交互规范 §7.3 写的是"IDE 在前时另有……`⇧⌘Y`"，措辞比实现窄 | 文档措辞，留给实现者 |
| D42c-IR-O08 | — | 读代码：IDE 从未到过前台时在 Agents 按 `⇧⌘Y`，调试器配置尚在读取，控制台只显示"正在读取"，没有可聚焦的输入 / 记录，焦点停在 `useModeFocus` 给 IDE 的位置；配置读到后不会再把焦点移进输入框。未在浏览器里测量 | 记录；需要时在配置到达且请求过焦点时补一次聚焦 |

## 5. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 类型（起点 `2d87b36`） | `cd frontend && npx tsc --noEmit -p .` | 通过 |
| Vitest 全量（起点，符号链接安装） | `cd frontend && npx vitest run` | **153 文件 / 1147 项通过** |
| 基线 Playwright（起点，符号链接安装） | Vite `npx vite --port 34180 --strictPort --host 127.0.0.1`；`npx playwright test -c playwright.review.config.ts run-debug.spec.ts workspace-modes.spec.ts ide-agent-panel.spec.ts shell-s4.spec.ts` | 49 passed / 2 failed：`workspace-modes`"Explorer: a click previews…"（TextMate 颜色 1 种；随后单跑 3 / 3 失败）、图版 1440 浅色（`F03`；随后图版 ×4 重复 12 / 12 通过） |
| 依赖 | `unlink node_modules && npm ci`，Vite `--force` 重启 | 通过；"Explorer…"单跑 2 / 2 通过 |
| 基线 Playwright（起点，本工作树安装） | 同上四个文件 | **51 passed** |
| `F01` 红 / 绿 | `npx vitest run src/components/ide/debug/useDebugConsole.test.ts` | 红 3 failed / 7 passed；绿 10 passed |
| `F02` 红 / 绿 | `npx vitest run src/app/hooks/usePanelDock.test.ts`；`npx playwright test -c playwright.review.config.ts run-debug.spec.ts -g "keyboard stays in the IDE"` | Vitest 红 1 failed / 6 passed，绿 7 passed；Playwright 红 1 failed（`body`），绿 1 passed |
| `F03` 红 / 绿 | 临时 `zz-review-raf.spec.ts`（`requestAnimationFrame` 延迟 150 ms，已删除） | 不等焦点 1 failed，等焦点 1 passed |
| 类型（终点 `c7fd20e`） | `npx tsc --noEmit -p .` | 通过 |
| Vitest 全量（终点） | `npx vitest run` | **153 文件 / 1151 项通过** |
| Playwright 必跑（终点） | 同一临时配置：`run-debug.spec.ts workspace-modes.spec.ts ide-agent-panel.spec.ts shell-s4.spec.ts` | **52 passed**（2.3 分钟） |
| Playwright 全量（终点） | 同一临时配置，不带文件参数 | **245 passed**（6.7 分钟；没有失败与重试） |

Go：D4-2c 没有 Go 改动，本审核没有运行 Go 构建与测试。

## 6. 局限（未能验证，需要打包验收或 Owner 确认）

- 打包应用与真实 `lldb-dap`：变量名求值、表达式被拒、授权后表达式求值与重读帧（`AC-D-07` 打包部分）；本审核没有运行打包应用。
- `⇧⌘Y` 在打包应用里是否先到达本应用（macOS"服务 → 新建便笺"）；WKWebView 里中文输入法在求值框按 `Enter` 的 `isComposing` 行为。
- VoiceOver 朗读面板 Tab、`role="log"` 记录与禁用原因。
- 观感只看了 Playwright 失败截图与重拍的临时图（未提交）；提交里的三张图版未改。

## 7. 结论

**PASSED WITH FIXES。** `F01`（P2）、`F02`（P3）、`F03`（P3，测试）已在 `review/desktop-2.0-d4-2c` 修复并给出红 / 绿；观察 `O01`–`O08` 不阻塞。合并前请实现者按顺序拣选 `7e5de9d`、`0f04d87`、`c7fd20e` 与本报告提交；修复需由未参与修复的另一方复核后才能在台账里记为 VERIFIED。
