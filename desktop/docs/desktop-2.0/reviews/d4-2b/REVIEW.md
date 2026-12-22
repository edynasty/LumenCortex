# D4-2b（编辑器断点栏、当前行、调试工具条与键位）— 独立审核报告

> 审核者：`D42bReview`（没有参与 D4-2b 的实现）。
> 运行时报告的模型：`local-anthropic/combo/claude-opus-5-5`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-d4-2b`，分支 `review/desktop-2.0-d4-2b`，起始 `4cbce3e`（父 `af7ed91`）。
> 修复提交 `25f16dc`（`D42b-IR-F01`）排在本报告之前；本报告与台账、ACCEPTANCE §3.4 一起提交。

## 1. 范围

被审核的区间是 `af7ed91..4cbce3e`（分支 `feat/desktop-2.0-harness-views`，单个提交 `4cbce3e`）：窗口级调试状态（`useIdeDebug`、`useWorkspaceDebug`、`WorkspaceView` / `WorkspaceChrome` / `IdeSideBar` / `DebugView` 的接线）、编辑器断点槽与当前行（`engine.ts` `debugGutter` / `revealIfHidden`、`CodeView.tsx`、`code.css`、`editors.tsx`、`EditorArea.tsx`）、断点数据与异常过滤器存储（`lib/program-breakpoints.ts`、`debug-model.ts` `breakpointStatus`）、发送（`useProgramDebug.ts`）、"断点"分区（`DebugBreakpoints.tsx`）、工具条与窗口唯一的停止对话框（`DebugToolbar.tsx`、`EditorTabs.tsx` `trailing`、`debug.css`）、键位（`default-keybindings.ts`、`useKeybindings.ts` `codeFocus`、`useWorkspaceCommands.ts`、`command-titles.ts`、`settings-registry.ts`）、`useDebugInspection.ts` 的 `stop` / `stoppedThread`、中英词条、夹具、测试与文档。没有 Go 改动。

设计契约：DESIGN §3.9–§3.11（§3.11 已修订：工具条在最右编辑器组 Tab 行右端；`F9` 只在代码编辑器有焦点时），模块 1 的"切换模式不向 Core 发请求"。对照的 Core（只读）：`wt/core-req-02-host-file-read` `internal/debugger/control.go`（`SetExceptionBreakpoints`：每次至多 16 个、只接受适配器声明的）、`manager.go`（声明的过滤器至多 32 个，随会话快照的 `exceptionFilters`）。

没有修改：Core、实现者工作树 `wt/desktop-2.0-ide-editor`、其他工作树。没有推送、合并、打标签。本审核自己的 Vite（`127.0.0.1:34170`）与临时 Playwright 配置 `playwright.review.config.ts`（`baseURL` 指向它、`webServer: undefined`）跑完后停止 / 删除；两个临时测量用例已删除；Playwright 重写的四张截图已还原为提交里的版本。

**结论：PASSED WITH FIXES。** 一条 P2（`F01`：停止对话框在其会话自己结束后被隐藏但仍"已询问"，下一个被选中的会话出现时自己弹出，"终止程序"会结束没人要求停止的程序），已复现、修复并给出红 / 绿。其余重点区域按下表核对通过；四条观察不阻塞。

## 2. 核对结果

| 重点 | 核对（证据） | 结论 |
|---|---|---|
| (a) 配置只读一次（`asked`） | `useIdeDebug.ts:62-71`：键为"项目 · 开关 · 打开次数 · 重试序号"；只在 IDE 在前且键未问过时读；回答只在 `asked.current === key` 时落地，并带所属项目（`read.workspace`），渲染时另一项目的回答不显示。逐一推演：IDE 在后时改开关 → 键变、不读，IDE 回到前台时读一次（由设置变化引起，不是切换本身）；在途回答在键变化后被丢弃；切项目 A→B（`noteProjectOpened` 在 `OpenWorkspace` 返回后计数，`bridge.ts:356`、`:362`）→ 新键重读，旧回答被 `mine` 过滤；Retry → 序号 +1 → 重读，读到前保留旧回答不闪。`workspace-modes.spec.ts`"a switch asks nothing of Core…"与 `ide-agent-panel.spec.ts`"a switch leaves the panel's conversation…"通过 | 通过 |
| (b) 启动时的异常过滤器与 `current()` | `useProgramDebug.ts` `launch`：断点逐文件 → 记住的且本会话适配器声明过的过滤器 → `configure`；过滤器失败不中止，提示只在 `current()` 时写；选择仍受 `current()` 保护（D42a-IR-F03 的合并保留）。`DebugView.test.tsx`"sends the remembered exception filters…"钉住顺序与交集 | 通过（观察 `O01`、`O02`） |
| (c) 断点只发给本窗口启动、主人是你的活会话 | 重发效果只遍历 `sent.current` 有记录的会话（只在 `launch` 里写），并跳过 `owner !== "human"` 与已结束的；`run-debug.spec.ts`"the gutter and F9…"对夹具会话断言没有 `SetProgramBreakpoints`；验证状态只对活着的选中会话显示 | 通过 |
| (d) 槽的装饰、模型切换、一次性显示、释放 | 模型效果先于标记效果（同一次提交按声明顺序），`file` 变化即重设；同组 Tab 切换（同一个 `CodeView` 实例，`key="file"`）的临时用例：`runtime.go` → `app.go` → `runtime.go` 后箭头与整行底色各 1；新文件尚在读取时 `file` 为空、不显示也不记"已显示"；`useWorkspaceFile` 对新路径只用该路径的缓存，不会把新路径的 `reveal` 用在旧模型上；悬停提示点与帧箭头同一行时 Monaco 合并为一个字形（量得同一元素 `lc-bp is-hint … lc-frame is-top`，槽宽 20 px 不变、代码不横移）；`dispose` 先清集合再销毁编辑器 | 通过 |
| (e) `F9` 路由与 F 键 | `F9` 的 `when` 含 `codeFocus`（`.monaco-editor` 内），命令取 `activeElement.closest("[data-ide-group]")` 的组与活动编辑器，非文件（diff）返回 false 不拦截；不带 `inTerminal`，终端里不触发。`F5` / `⇧F5` / `F10` / `F11` / `⇧F11` 带 `ideFront`、`inTerminal`；模态层打开时 `run` 统一拒绝（`useWorkspaceCommands.ts:453-456`），所以停止对话框打开时 `F10` 不会在背后单步。Agents 在前时不发（`run-debug.spec.ts`"F10 and ⇧F5…"、`useWorkspaceCommands.test.tsx` 两项） | 通过 |
| (f) 工具条停靠 | 只交给 `state.groups` 的最后一组；本切片没有拆分编辑器组的动作（`IdeAction` 无 split），所以实际只有一组。该组无编辑器时为 `.ide-tabs.is-bare` 行：关掉全部 Tab 后量得行高 36 px、工具条 28 px，在行内。窄宽度（先在 1440 停住，再缩窗口）：560 / 640 / 768 × 浅 / 深，工具条 208 px 全在窗口内（右缘 552 / 626 / 754），Tab 列表 328 / 350 / 478 px，`elementFromPoint` 在"停止"中心命中"停止"本身（无遮挡）；560 深色截图目视：Tab、工具条、面包屑互不覆盖 | 通过 |
| (g) 异常过滤器存储 | `lcx-debug-exception-filters`：读时只收对象、每个调试器 ≤ 16 个、去重、id 1–128 字符、≤ 16 个调试器；写时把刚改的调试器放到最后、超过 16 个丢最早的；`setItem` 失败只是不记住 | 通过（观察 `O01`） |
| (h) 中英词条 | 新增 15 个键（`rdBreakpoints`、`rdBpEmpty`、`rdBpRemoveAll`、`rdBpEnable`、`rdBpRemove`、`rdBpDisabled`、`rdBpUnverified`、`rdBpBound`、`rdBpLimit`、`rdExceptionFilters`、`rdFiltersFailed`、`rdFloatAgent`、`cmdDebugStart`、`cmdToggleBreakpoint`、`shortcutsDebug`）中、英各一次，占位符（`{where}`、`{line}`、`{file}`、`{total}`、`{reason}`）一致；`tsc` 通过 | 通过 |
| 停止对话框 | 窗口唯一一个（`EditorArea` 内），工具条、侧栏与 `⇧F5` 共用；显示条件原为 `stopAsked && controlled` | `F01` 已修 |

## 3. 发现

| ID | 严重度 | 触发 / 影响 | 复现（改前失败） | 根因 | 修复 | 红 / 绿 | 提交 |
|---|---|---|---|---|---|---|---|
| D42b-IR-F01 | P2 | 按 `⇧F5`（或工具条 / 侧栏的停止）打开"停止调试"后，程序自己结束（或会话换了主人、选中了别的会话）：对话框消失，但"已询问"仍为真；下一次选中一个你控制的活会话（例如再按 `F5` 启动的新会话）时对话框自己弹出，"终止程序"会结束一个没人要求停止的程序 | `IdeDebug.test.tsx`"does not reopen by itself for the next session after the one it was asked for ended"：`d1` 停住 → 停止 → Core 报 `d1` 已关闭（对话框消失）→ 新会话 `d2` 停住被选中 → 断言对话框不在 | `useIdeDebug` 的 `stopAsked` 是布尔值，显示为 `stopAsked && controlled`；只有取消 / 选择 / 关闭对话框会清零，会话自己离开"你控制的活会话"时没人清 | 记下所问会话的 `id:epoch`；只在它仍是选中的、你控制的活会话时显示；不再适用时效果清零。`stop()` 仍作用于选中会话，此时必与所问一致 | 红（`4cbce3e` + 新测试）：`expected <button … Terminate Program> to be null`（第 81 行，对话框已在第 76 行消失后又出现）；绿：`1 passed`；全量 Vitest 通过 | `25f16dc` |

## 4. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 处置 / 建议 |
|---|---|---|---|
| D42b-IR-O01 | P3 | Core 让适配器声明至多 32 个过滤器（`manager.go` 初始化），一次请求至多 16 个（`control.go:177`）；"断点"分区可勾选声明的全部过滤器，勾到第 17 个时整表被 Core 以 `denied` 拒绝（存储侧已截到 16）。现有适配器声明的都远少于 16（`lldb-dap` 6 个、`debugpy` 3 个、`dlv` 无），所以目前不可达 | 记录；若接入声明更多过滤器的适配器，在勾选处限制到 16 |
| D42b-IR-O02 | — | 过滤器勾选显示的是"本机为该调试器记住的"，不是会话当前的。对本窗口启动的会话两者一致；对接管来的会话（Agent 启动、或上一个窗口启动）勾选框可能显示已勾而会话并未收到。Core 没有读取会话当前过滤器的接口 | 记录；与 DESIGN §3.9"按调试器记住勾选"一致，是否对非本窗口会话另行说明留给设计 |
| D42b-IR-O03 | — | 当前行只对你控制的停住会话显示（`useIdeDebug` 的 `reading`）；Agent 控制的会话 D4-2a 起就不读调用栈（`useDebugInspection` `readable`），所以编辑器里也没有它的当前行。DESIGN §3.10 未限定主人 | 记录；Agent 会话在编辑器里的呈现随 D4-2c（§3.13）确认 |
| D42b-IR-O04 | — | 夹具的 `app.go` 没有文本（`visualReadFile` 给一行占位），所以 `run-debug.spec.ts` 选第二帧时只断言打开了 `app.go`，"选中帧用选中色"在浏览器里没有被看到；逻辑（`paused` 的 `selected` 项、`.lc-frame-line.is-selected`）只读代码确认 | 记录；需要时给夹具补一个有第 88 行的 `app.go` |

## 5. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 依赖 | `cd frontend && npm ci` | 通过 |
| 基线 Playwright（起点 `4cbce3e`） | Vite `npx vite --port 34170 --strictPort --host 127.0.0.1`；`npx playwright test -c playwright.review.config.ts run-debug.spec.ts ide-agent-panel.spec.ts workspace-modes.spec.ts` | **34 passed**（1.2 分钟） |
| 临时测量（已删除） | 窄宽度 560 / 640 / 768 × 浅 / 深；同组 Tab 切换后的标记；关掉全部 Tab 后的空行；当前行上的悬停提示 | 6 + 1 + 1 passed，数字见 §2 |
| `F01` 红 | 在 `4cbce3e` 上加 `IdeDebug.test.tsx`：`npx vitest run src/components/ide/debug/IdeDebug.test.tsx` | 1 failed（见 §3） |
| `F01` 绿 | 修复后同上 | 1 passed |
| 类型（终点 `25f16dc`） | `cd frontend && npx tsc --noEmit -p .` | 通过 |
| Vitest 全量（终点） | `cd frontend && npx vitest run` | **151 文件 / 1129 项通过** |
| Playwright 必跑（终点） | 同一临时配置：`run-debug.spec.ts ide-agent-panel.spec.ts workspace-modes.spec.ts` | **34 passed**（1.1 分钟） |
| Playwright 全量（终点） | 同一临时配置，不带文件参数 | **238 passed**（6.0 分钟；没有失败与重试） |

Go：D4-2b 没有 Go 改动，本审核没有运行 Go 构建与测试。

## 6. 局限（未能验证，需要打包验收或 Owner 确认）

- 打包应用与真实 `lldb-dap`：断点验证状态（实心 / 空心 / "已绑定到第 n 行"）、停住时打开文件与当前行、单步后的行、异常过滤器对真实适配器的效果；WKWebView / macOS 是否先拿走 `F5`–`F11`（`F11` 默认为"显示桌面"）。本审核没有运行打包应用。
- VoiceOver 朗读工具条状态、断点槽与"断点"分区。
- 深浅两色观感只看了临时截图（560 深色等），没有更新提交里的图版（修复不改变版式）。
- 多个编辑器组下的停靠：本切片无法创建第二个组，只按代码确认"最后一组"。

## 7. 结论

**PASSED WITH FIXES。** `F01`（P2）已在 `review/desktop-2.0-d4-2b` 修复并给出红 / 绿；观察 `O01`–`O04` 不阻塞。合并前请实现者按顺序拣选 `25f16dc` 与本报告提交。
