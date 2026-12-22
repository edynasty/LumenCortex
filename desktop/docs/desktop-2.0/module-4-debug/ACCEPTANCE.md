# 模块 4：调试 · 验收

> 设计见 [DESIGN.md](DESIGN.md)（§2.9 验收）；实现见 [IMPLEMENTATION.md](IMPLEMENTATION.md)。`AC-` 编号的完整定义见 [../LC_DESKTOP_ACCEPTANCE_CRITERIA.md](../LC_DESKTOP_ACCEPTANCE_CRITERIA.md) §3.8。
> 三类证据分开记录，互不替代：自动化（Vitest / Playwright-Chromium）、打包应用探针（真实 WKWebView + 真实 Go 适配层 + 真实 Core + 本地假模型，方法见 [../verification/UI_PROBE.md](../verification/UI_PROBE.md)）、OWNER_CHECK（执行环境做不到，需要 Owner 在打包应用里亲手确认）。结果取值同 [../module-1-shell/ACCEPTANCE.md](../module-1-shell/ACCEPTANCE.md) §1。

## 1. D4-1 Agent 执行调试

### 1.1 条件

探针 `m4-d1`（14 步，含一次退出重启）在打包应用里运行。**Core 是本地开发分支** `wt/core-req-02-host-file-read`（`b21049c` 系，`LC-D15`；报告里 `coreVersion (devel)`、`coreLocal: true`），不是钉住的 `v0.1.4`：`GetAgentDebugSnapshot` / `ControlAgentDebug` 与 Hub 命令只在这个 Core 上有。**这些结果不能用于发布**（`LC-D15`）。

模型是本地假模型：`[tool]` 回一个 `read_file` 调用，工具结果送回后再回一段文字，所以每轮有两次模型请求、一次工具调用。

输入的真实程度：

| 动作 | 方式 |
|---|---|
| 打开"单步到"菜单（步骤 04） | 真实鼠标点击（`CGEvent` 经窗口服务器），先点标题行拖动区让窗口成为活动窗口 |
| 在菜单里选"工具结束之后"（步骤 06） | 真实鼠标点击；激活窗口的那一下点在菜单自己的内边距上（在菜单内，不触发轻触关闭） |
| 发送、切换视图、添加 / 勾选暂停点、"继续"、"下一轮开始时暂停" | 页面内的 DOM 点击，不是真实输入 |
| 过期修订号（步骤 08） | 场景直接调用桥接 `ControlAgentDebug`，用当前修订号把运行自己的表再发一次，让 Core 的修订号前进；随即在界面上按"继续" |

### 1.2 设计要求的验收（DESIGN §2.9）

| 验收 | 要求 | 自动化 | 探针（打包应用，`m4-d1`） |
|---|---|---|---|
| `AC-D-01` | 发送前设暂停点"每次工具调用之前（`read_file`）"；运行停在 `BeforeToolCall`，边界条写出位置，原因是该暂停点；之后 2 s 内没有 `tool.end` | PASS（`TimelineView.test.tsx`"shows where a paused run stopped and why, in words…"；`agent-pause-points.test.ts`"…carries every point otherwise"） | PASS：步骤 02 在没有活运行时添加暂停点，只存在本机（`lcx-agent-debug`，Hub 报 `live: false`）；步骤 03 从对话发一轮：Core 这次运行的调试表正好是这一个点，运行停在 `BeforeToolCall`、`read_file`、第 3 步，`paused.reason` 是该点的 ID；边界条"停在 工具调用之前 · read_file · 第 3 步"、"原因：暂停点“每次工具调用之前 · 仅 read_file”"；三个按钮可用；不提示"应用到本次运行"；2 s 后 `tool.end` 仍是 1 个、状态仍是 `paused` |
| `AC-D-02` | 按"到工具结束后"：停在 `AfterToolCall`；按"继续"：运行完成 | PASS（"continues and steps through the Hub, carrying the view's revision; the step menu says where each stops"：菜单里的 `tool`；"sends each step with its own unit: next boundary is agent, the menu's are model, tool and turn"：四种单步各自的 `unit`，独立审核 `D41-IR-F03` 补上） | PASS：步骤 04–05 真实点击打开菜单：三项、说明行都没有截断，`aria-expanded="true"`，菜单在分体按钮下方、右缘与它对齐（菜单 995–1295，按钮 1173–1295）；步骤 06–07 真实点击"工具结束之后"：Core 执行了 `read_file`（`tool.end` 2 个），停在 `AfterToolCall`、原因 `step_tool`，边界条"停在 工具调用之后 · read_file · 第 3 步"、"原因：单步：到工具结束后"，菜单已关；步骤 09 按"继续"：运行 `completed`，边界条消失。"下一个边界"、"模型回复之后"、"下一次请求之前"三种单步只有自动化 |
| `AC-D-03` | 用旧修订号发一次命令后再按按钮：界面写"状态已变化"并已重读，第二次按下成功 | PASS（Hub 命令："shows the stale-revision refusal and reads the view again without pretending the command ran"；暂停点表："keeps the edit and says the run moved on when Core finds the debug revision stale"） | PASS：步骤 08 桥接命令让修订号从 4 变为 5；带 4 的"继续"被 Core 拒绝（列表里"Hub 命令 · 被拒绝"），详情写"命令已过期：Agent 状态已经变化，已重新读取，请再试一次。"；1 s 后运行仍停在 `AfterToolCall`、修订号 5；步骤 09 再按一次成功 |
| `AC-D-11` | 关闭暂停点后再发一轮：不停；"下一轮开始时暂停"打开后发一轮：停在第一个边界，开关已关上 | PASS（`agent-pause-points.test.ts`"…carries every point otherwise"：关掉的点以 `enabled: false` 进表；"turns pause-at-start off once a run took it, and keeps it when the start failed"） | PASS：步骤 10 取消勾选（本机保存 `enabled: false`）后发一轮：运行 `completed`，`agent.paused` 事件数不变，`tool.end` 3 个；步骤 11 打开开关后发一轮：停在 `BeforeModelCall` 第 7 步、原因 `pause`（"原因：按请求暂停"），这次运行里还没有 `tool.start` 与 `llm.complete`；本机保存的 `pauseNext` 与开关都已是关 |
| `AC-D-12` | 运行中添加暂停点：Core 的快照立即有它；重启应用后暂停点仍在列表里 | PASS（"saves a new pause point and sends the live run the whole table at its debug revision"；删除："removes a pause point and sends the live run the rest of the table"，`D41-IR-F03`） | PASS：步骤 12 运行停住时添加"交付之前"：Core 的快照有两个点（`read_file` 那个仍是关），不提示不一致；按"继续"后运行越过关掉的点执行 `read_file`（`tool.end` 4 个），停在 `BeforeDelivery` 第 8 步，原因是新点的 ID；步骤 13 继续到 `completed` 后退出重启；步骤 14 两个点按原样列出（关、开），开关为关，没有边界条，Hub 报 `live: false`，"启动于"写"—"（`M4-L01`） |

`AC-D-01` 与 `AC-D-02` 在 [../LC_DESKTOP_ACCEPTANCE_CRITERIA.md](../LC_DESKTOP_ACCEPTANCE_CRITERIA.md) 的原文是"打开 Agent 调试并暂停""每次单步恰好一步"。暂停本身在 A2-7 已于打包应用里验证（[../module-2-agents/ACCEPTANCE.md](../module-2-agents/ACCEPTANCE.md) §10，`AC-A-19`）；"恰好一步"在这里只验证了 `tool` 一种单位。

### 1.3 实现负责人在验收中发现并修复的问题

登记在 [../REVIEW_LEDGER.md](../REVIEW_LEDGER.md) 模块 4。

| ID | 现象 | 红 | 绿 |
|---|---|---|---|
| `M4-L01` | 运行结束的 Agent 详情"启动于"写 `08:05:43`：Core 对没有活运行的 Agent 送出 Go 的零时间 `0001-01-01T00:00:00Z`（`time.Time` 的 `omitempty` 不省略它），按本地时区换算成了上海 1 年的地方平时 | 运行 `04-29-06Z-m4-d1` 的快照 `14-after-restart.png`；新增的 Vitest 用例在修复前失败 | 同一用例通过；运行 `04-36-36Z-m4-d1` 步骤 14 断言"—" |
| `M4-L02` | 打包回归 `m2-a7` 步骤 05 超时：场景在动作行找"继续"，D4-1 已把停住时的"继续"移到边界条（DESIGN §2.1） | 运行 `04-33-54Z-m2-a7` | 运行 `04-37-06Z-m2-a7` 6 / 6 |
| `M4-L03` | 过期提示写"请刷新后重试"，要人去刷新；而 Desktop 已经自动重读，设计写的是"已刷新，请重试" | — | 文字改为"已重新读取，请再试一次"；步骤 08 按新文字断言 |

### 1.4 运行记录

全部运行在 [../verification/runs/](../verification/runs/)。探针包都是 `LCX_CORE_SOURCE=wt/core-req-02-host-file-read scripts/with-local-core.sh scripts/build-probe-macos.sh` 构建，自检通过；macOS 27.0.1。

| 运行 | 探针包 | 结果 |
|---|---|---|
| `2026-11-28T04-29-06Z-m4-d1` | `314e1f0-dirty`，04:28Z（未提交的只有 `m4-d1` 场景） | 14 / 14；快照 `14-after-restart` 暴露 `M4-L01` |
| `2026-11-28T04-33-54Z-m2-a7` | `314e1f0-dirty`，04:33Z（加上 `M4-L01` 的修复） | 失败：步骤 05（`M4-L02`） |
| `2026-11-28T04-36-36Z-m4-d1` | `314e1f0-dirty`，04:35:51Z（加上 `M4-L01`–`L03` 的修复） | 14 / 14；7 张快照 |
| `2026-11-28T04-37-06Z-m2-a7` | 同上 | 6 / 6 |
| `2026-11-28T04-38-36Z-smoke` 至 `…04-45-34Z-m3-editor-memory`（19 个场景，只存报告） | 同上 | 全部通过：`smoke` 5、`m1-s0` 26、`m1-r3` 16、`m1-s2` 8、`m1-s2r` 24、`m1-s3` 13、`m1-s4` 22、`m1-s5` 5、`m2-a1` 13、`m2-a1b` 9、`m2-a2` 8、`m2-a3` 7、`m2-a4` 6、`m2-a5` 7、`m2-a6` 5、`m3-panel` 14、`m3-tether` 10、`m3-editor` 15、`m3-editor-memory` 5。D4-1 改了启动路径（`useAgentActions`、`workflow-gate`）与 `ContextMenu`，这一轮是它的打包回归 |

### 1.5 MANUAL_UAT_REQUIRED（OWNER_CHECK）

- 边界条与"单步到"菜单的观感（深浅两色）、菜单展开的动效。
- 键盘：`Tab` 到分体按钮右半、`↩` / `Space` 打开菜单、`↑↓` 选择、`Esc` 关闭并把焦点还给按钮（Vitest 与 Playwright 覆盖，打包应用里未用真实按键做）。
- VoiceOver 读边界条（"Agent 停住的位置"分组、位置与原因）与分体按钮右半（"单步到"、已展开 / 已收起）。
- 560 / 768 宽窗口里的边界条（只有 Chromium 夹具截图，[screenshots/README.md](screenshots/README.md)）。

### 1.6 独立审核

**PASSED WITH FIXES**（`D41Review`，[../reviews/d4-1/REVIEW.md](../reviews/d4-1/REVIEW.md)）：`D41-IR-F01`（P2，最小窗口高度下"单步到"菜单盖住分体按钮）、`F02`（P3，删除会话不清暂停点）、`F03`（P3，`AC-D-02` 自动化引用不符）在审核分支修复；修复后打包重跑 `2026-11-28T05-09-51Z-m4-d1` 14 / 14、`…05-10-30Z-m2-a7` 6 / 6。

## 2. D4-2a 程序调试：设置与 Run and Debug 视图

状态：**IMPLEMENTATION_COMPLETE（D4-2a）· AUTOMATED_TESTS_PASS · 打包验收未进行 · INDEPENDENT_REVIEW_PENDING**。D4-2b（断点栏、当前行、工具条与键位）与 D4-2c（调试控制台）尚未实现，所以 `AC-D-05`–`AC-D-07` 在本切片只能部分覆盖。

### 2.1 设计要求的验收（DESIGN §3.15）

| ID | 自动化（Vitest / Playwright-Chromium） | 打包应用（真实 `lldb-dap`） |
|---|---|---|
| `AC-D-04` | PASS（`DebugView.test.tsx`"asks for the grant before anything can start…"：没有授权时没有启动按钮，授权只发勾选的项） | 未进行 |
| `AC-D-05` | 部分：启动顺序（Start → 逐文件断点 → `configure` 等 2 s）PASS（"launches, sends the checkout's saved breakpoints file by file…"）；调用栈与变量的版式 PASS（`run-debug.spec.ts`，夹具）。编辑器打开文件与当前行属 D4-2b | 未进行 |
| `AC-D-06` | 未覆盖：单步结果只能对真实程序验证 | 未进行 |
| `AC-D-07` | 属 D4-2c | — |
| `AC-D-08` | 未覆盖：需要 Agent 启动的会话（本地假模型调用调试工具） | 未进行 |
| `AC-D-09` | 部分：对话框三个选项、取消不调用 Core PASS（`run-debug.spec.ts`"Stop asks how…"）；终止 / 分离的效果要真实程序 | 未进行 |
| `AC-D-10` | 未覆盖：需要外部结束 `lldb-dap` | 未进行 |

### 2.2 设计中的其它约束

| 约束 | 证据 |
|---|---|
| 没有调试器时不读调试状态，给"打开设置" | `run-debug.spec.ts`"⇧⌘D opens Run and Debug…"（`__lcxCalls` 里没有 `GetProgramDebugState`）；`DebugView.test.tsx` |
| 设置改了但项目未重开：说明并给"重新打开" | `DebugView.test.tsx`、`DebugPane.test.tsx` |
| 宿主只取项目检出里的对话；新建调试对话只由用户触发 | `DebugView.test.tsx` 两项；`run-debug.spec.ts`"the host follows the Agent panel's conversation" |
| `LCX_DEBUG_CONFIG` 决定时设置开关不可用 | `DebugPane.test.tsx` |
| 不可用的调试器列出 Core 的原因且不能启动 | `DebugView.test.tsx` |
| 被截断的值仍可读（`M4-L04`）；1024 宽时帧的位置不截断（`M4-L06`） | 见 [IMPLEMENTATION.md](IMPLEMENTATION.md) D4-2a，两项均有改前失败 / 改后通过 |

### 2.3 MANUAL_UAT_REQUIRED（OWNER_CHECK）

- 全部真实调试行为（上表"打包应用"一列），在 D4-2 打包验收里对真实 `lldb-dap` 进行。
- 深浅两色观感、560 / 768 宽、VoiceOver 读状态行与调用栈。

### 2.4 独立审核

**PASSED WITH FIXES**（`D42aReview`，2026-11-28，[reviews/d4-2a/REVIEW.md](../reviews/d4-2a/REVIEW.md)）：`D42a-IR-F01`–`F10`（四条 P1、四条 P2、两条 P3）已在 `review/desktop-2.0-d4-2a` 修复并有红 / 绿，已由实现者拣选到 `feat/desktop-2.0-harness-views`（`0561fbd`–`af7ed91`，顺序与审核给出的一致，无冲突）；`O01`–`O04` 不阻塞（`O02` 异常过滤器在 D4-2b 实现）。打包应用与真实 `lldb-dap` 未在审核中运行。

## 3. D4-2b 编辑器断点栏、当前行、调试工具条与键位

状态：**IMPLEMENTATION_COMPLETE（D4-2b）· AUTOMATED_TESTS_PASS · 打包验收未进行 · INDEPENDENT_REVIEW: PASSED WITH FIXES（§3.4）**。

### 3.1 设计要求的验收（DESIGN §3.15 中与本切片相关的部分）

| ID | 自动化（Vitest / Playwright-Chromium，夹具） | 打包应用（真实 `lldb-dap`） |
|---|---|---|
| `AC-D-05` | 编辑器一侧 PASS：`run-debug.spec.ts`"a stop opens its file as a preview at the paused line…"——停住后栈顶文件以预览 Tab 打开，箭头与行号 34 对齐，整行底色只有一行；在调用栈选另一帧打开它的文件 | 未进行 |
| `AC-D-06` | 部分：`F10` 在 IDE 在前时发出 `ControlAndWaitProgramDebug`，切到 Agents 后 `F5` / `F10` 不发（`run-debug.spec.ts`"F10 and ⇧F5 drive the session only while the IDE is in front"）；`useWorkspaceCommands.test.tsx` 两项。单步后的行与函数只能对真实程序验证 | 未进行 |
| `AC-D-09` | 部分：`⇧F5` 打开同一个停止对话框（同上测试） | 未进行 |

### 3.2 设计中的其它约束

| 约束 | 证据 |
|---|---|
| 槽里点击 / `F9` 增删断点，断点分区同步列出 | `run-debug.spec.ts`"the gutter and F9 add and remove a breakpoint…" |
| 不是本窗口启动的会话不接收本窗口的断点 | 同上：加断点后 `__lcxCalls` 里没有 `SetProgramBreakpoints` |
| 已验证实心 / 未验证空心带说明 / 停用灰色 / 已绑定到另一行；未回答时不闪空心 | `debug-model.test.ts` 6 项 |
| `F9` 只在代码编辑器有焦点时 | `useWorkspaceCommands.test.tsx`"F9 is the code editor's: with the keyboard in a field it is left alone" |
| 异常过滤器来自适配器；勾选立即发送；按调试器记住；启动时只发适配器声明过的、在 `configure` 之前 | `run-debug.spec.ts`"exception filters come from the adapter…"；`DebugView.test.tsx`"sends the remembered exception filters…"与"a filter ticked on your live session…" |
| 工具条不覆盖编辑器行内任何控件（`M4-L07`） | `run-debug.spec.ts`在 1440 与 1024 的重叠断言；768 / 560 临时脚本测量 |
| 切换模式不向 Core 发请求（模块 1 规则，`M4-L08`） | `workspace-modes.spec.ts`、`ide-agent-panel.spec.ts` |

### 3.3 MANUAL_UAT_REQUIRED（OWNER_CHECK）

- 打包应用里真实 `lldb-dap`：断点验证状态、停住时打开文件与当前行、`F5` / `F10` / `F11` / `⇧F11` / `⇧F5` / `F9`（WKWebView 与 macOS 是否先拿走 F 键，例如"使用 F1、F2 等键作为标准功能键"关闭时需要按 fn）。
- 深浅两色观感、VoiceOver 读工具条状态与断点槽。

### 3.4 独立审核

**PASSED WITH FIXES**（`D42bReview`，2026-11-28，[reviews/d4-2b/REVIEW.md](../reviews/d4-2b/REVIEW.md)）：`D42b-IR-F01`（P2，停止对话框在其会话自己结束后仍"已询问"，下一个被选中的会话出现时自己弹出）已在 `review/desktop-2.0-d4-2b` 修复（`25f16dc`）并有红 / 绿，已拣选到 `feat/desktop-2.0-harness-views`（`9d8a570`，审核记录 `ac43306`）；拣选后全量 Vitest 通过（IMPLEMENTATION D4-2c"已运行的检查"）。`O01`–`O04` 不阻塞。打包应用、真实 `lldb-dap` 与 VoiceOver 未在审核中运行。

## 4. D4-2c 调试控制台与求值、"Agent"小节

状态：**IMPLEMENTATION_COMPLETE（D4-2c）· AUTOMATED_TESTS_PASS · 打包验收见 §5 · INDEPENDENT_REVIEW: PASSED WITH FIXES（§4.4）**。

### 4.1 设计要求的验收（DESIGN §3.15 中与本切片相关的部分）

| ID | 自动化（Vitest / Playwright-Chromium，夹具） | 打包应用（真实 `lldb-dap`） |
|---|---|---|
| `AC-D-07` | 部分：关着"运行代码"时变量名求值成功、表达式被拒并写只读规则（不是"调试失败"）、未授权时开关不可用并写"需要授权"（`useDebugConsole.test.ts`、`DebugConsole.test.tsx`、`run-debug.spec.ts`"⇧⌘Y opens the Debug Console…"）；授权后求值走 `sideEffects: true` 并重读所选帧（`useDebugConsole.test.ts`"runs code only with the grant…"）。夹具按 Core 只读规则回答，值是夹具的 | 未进行 |

### 4.2 设计中的其它约束

| 约束 | 证据 |
|---|---|
| 只打开调试控制台不启动 shell | `run-debug.spec.ts`"⇧⌘Y opens the Debug Console without starting a shell…"：`__lcxCalls` 里没有 `StartTerminal` |
| `⌃\`` 切换终端、`⇧⌘Y` 切换控制台、`⌘J` 停在上次的视图 | `run-debug.spec.ts`"⌃\` switches the panel to the terminal…"；`usePanelDock.test.ts` |
| 控制台属于 IDE：Agents 的面板只有终端；从 Agents 按 `⇧⌘Y` 把 IDE 带到前台 | `run-debug.spec.ts`"the Debug Console is the IDE's…"；`useWorkspaceCommands.test.tsx` |
| 记录 Core 的 `debug.*` 事件，按会话分开，每会话 500 行、窗口 16 个会话 | `useDebugConsole.test.ts`"records Core's session events…"与"keeps the newest 500 lines…" |
| 输入法的 `Enter` 不求值；`↑` / `↓` 翻历史并还回草稿；不能求值时禁用并写原因 | `DebugConsole.test.tsx` |
| 过期帧重读并写明 | `useDebugConsole.test.ts`"a stale frame is read again and said so" |
| 窄窗口（560）不横向滚动 | `run-debug.spec.ts`"plate: the Debug Console at 560 (dark)" |
| 切换模式不向 Core 发请求、终端不重建（模块 1 规则） | `workspace-modes.spec.ts` 全部通过（面板改为两个视图后） |
| "Agent"小节（§3.13）：列出停在边界的 Agent，行文用时间线的词，点击切到 Agents 并打开根对话的时间线 | `run-debug.spec.ts`"Run and Debug lists the Agent held at a boundary…"；`DebugAgents.test.tsx`"lists a held sub-agent with who, where and why…" |
| 没有活运行时不出现、不向 Core 读；`agent.paused` / `agent.resumed` 一串只重读一次；晚到的旧读取丢弃；同一 Agent 只列一次 | `DebugAgents.test.tsx`（"drops a read that a newer one overtook"去掉守卫后红、恢复后绿） |

### 4.3 MANUAL_UAT_REQUIRED（OWNER_CHECK）

- 打包应用里真实 `lldb-dap`：变量名求值、表达式被拒、授权后表达式求值与重读帧。
- `⇧⌘Y` 在打包应用里先到达本应用（macOS"服务 → 新建便笺"默认用同一组合键，取决于用户的服务设置）；中文输入法在求值框里按 `Enter` 确认候选不触发求值。
- VoiceOver 读面板 Tab、记录（`role="log"`）与禁用原因。
- 打包应用里真实 Hub：本地假模型的运行停在暂停点时"Agent"小节出现该 Agent，继续后消失（D4-2 打包验收一并做）。

### 4.4 独立审核

**PASSED WITH FIXES**（`D42cReview`，2026-11-28，[reviews/d4-2c/REVIEW.md](../reviews/d4-2c/REVIEW.md)）：`D42c-IR-F01`（P2，"运行代码"求值的答复在换了会话 / 帧之后落地，重读了别的会话或把选中帧拉回）、`D42c-IR-F02`（P3，从 Agents 按 `⇧⌘Y` 打开再关闭后键盘落到 `<body>`）、`D42c-IR-F03`（P3，图版用例不等焦点就打字）已在 `review/desktop-2.0-d4-2c` 修复（`7e5de9d`、`0f04d87`、`c7fd20e`）并有红 / 绿，已由实现者拣选到 `feat/desktop-2.0-harness-views`（`e98d8e9`、`075a49e`、`088a641`，审核记录 `3629f4c`）；`O01`–`O08` 不阻塞。打包应用、真实 `lldb-dap`、`⇧⌘Y` 与"服务"快捷键的先后、VoiceOver 未在审核中运行。

## 5. D4-2 打包验收（真实 Core、真实 `lldb-dap`）

状态：**PACKAGED_APP_VERIFIED（`AC-D-04`–`AC-D-10`，条件见 §5.1）· MANUAL_UAT_REQUIRED（§5.5）· INDEPENDENT_REVIEW: PASSED WITH FIXES（§5.6）**。

### 5.1 条件

探针 `m4-d2`（21 步）在打包应用里运行。**Core 是本地开发分支** `wt/core-req-02-host-file-read`（报告里 `coreVersion (devel)`、`coreLocal: true`），不是钉住的 `v0.1.4`，**结果不能用于发布**（`LC-D15`）。调试器是本机 Xcode 的 `lldb-dap`（`/Applications/Xcode.app/Contents/Developer/usr/bin/lldb-dap`），被调试程序由场景的 `setup.mjs` 用 `xcrun clang -g -O0`（Apple clang 21.0.0）编译进夹具项目：`src/main.c` 的 `main` 在第 13 行循环调用 `add`（第 6–7 行），之后按参数秒数睡眠，独立运行输出 `total=6`。模型是本地假模型：`[call <tool> <json>]` 让它调用一次工具，`[hold]` 把这次调用留到 runner 放行（[../../../scripts/ui-probe/README.md](../../../scripts/ui-probe/README.md)）。界面语言英文，与 Playwright 用同一套文字。

输入的真实程度：

| 动作 | 方式 |
|---|---|
| 在编辑器第 13 行的断点槽里设断点（步骤 03） | 真实鼠标点击（`CGEvent` 经窗口服务器），先点标题行拖动区让窗口成为活动窗口 |
| `F11`、`F10`、`⇧F11`、`F5`（步骤 04–07，带 `fn`，与键盘实际发出的一致）、`⇧⌘Y`（步骤 08） | 真实按键 |
| 授权、启动、停止对话框、控制台输入、设置里的信任、Agent 面板的权限、接管 | 页面内的 DOM 点击与输入，不是真实输入 |
| 外部结束 `lldb-dap`（步骤 14） | runner 对该进程发 `SIGKILL`；只对应用启动的进程（应用的子孙、命令未变）执行 |
| 程序是否仍在 / 已结束 | runner 读进程表（`find` / `alive`），不经 Core |

### 5.2 设计要求的验收（DESIGN §3.15）

| ID | 结果 | 证据（运行 `2026-11-28T09-04-36Z-m4-d2`；`AC-D-05` 的"交还给 Agent"见重跑 `2026-11-28T10-06-46Z-m4-d2`） |
|---|---|---|
| `AC-D-04` | PASS | 步骤 02：Core 的调试配置来源 `setting`，`lldb` 可用并带版本；新项目没有对话，视图给"New Debug Conversation"且不自己创建（按下前 Core 的调试会话数 0）；按下后是授权卡"Allow program debugging in “Debug”"，没有启动表单、没有 Start，Core 的授权读回全关。步骤 03 只勾主授权，Core 读回 `enabled: true`、附加与副作用求值仍关。Agent 一侧：默认权限下 Agent 调用 `debug_start` 被 Core 拒绝（"tool is not allowed in the current working set"，开发运行 `/tmp/lcx-ui-probe/2026-11-28T08-51-36Z` 步骤 16 的失败快照，促成 `M4-L15`），授权卡写明前提 |
| `AC-D-05` | PASS | 步骤 03 真实点击后断点槽第 13 行有断点、"Breakpoints"列出 `main.c:13`；步骤 04 以 `build/app 30` 启动：停在断点（"Paused · breakpoint"），调用栈 `main main.c:13` / `start`，编辑器 `main.c` 箭头与底色在第 13 行（底色只一行），局部变量 `argc 2`、`total 0`、`i 1`、`seconds 1`，"Controlled by you"。`09-04-36Z` 的探针包早于 `M4-L16`（`d1d572d`），其快照 `04-d2-paused` 里你自己启动的会话上**仍有**"Hand Back to Agent"（`M4-L16` 正是从这张快照发现的），步骤 04 当时也不断言它（`D42P-IR-F03`）。重跑 `10-06-46Z`（探针包 `1effe07`，含 `M4-L16` 与 `D42P-IR-F01`）：步骤 04 断言并读到 `owner: "Controlled by you"`、`handBack: false`，快照 `04-d2-paused` 上没有该按钮；步骤 17 接管 Agent 的会话后按钮出现（`handBack: true`），21 / 21 |
| `AC-D-06` | PASS | 真实按键逐步：`F11` 进入 `add main.c:6`（`a 0`、`b 1`、`sum 0`，栈 `add` / `main` / `start`）；`F10` 到 `main.c:7`（`sum 1`）；`⇧F11` 回到 `main main.c:13`，变量里有 `(Return Value) 1`；`F5` 再停在断点 `main.c:13`，`total 1`、`i 2`。每步编辑器当前行随之移动 |
| `AC-D-07` | PASS | 步骤 08 真实 `⇧⌘Y` 打开调试控制台；步骤 09：`total` 答 `1`，`total + 1` 被拒并写只读规则，"Run code"不可用写"Needs grant"，记录里有会话事件（启动、停住、继续）。步骤 10：运行中打开"evaluation with side effects"，Core 授权读回为开，同一会话"Run code"不可用写"Restart needed"，"Permissions"写明只作用于之后启动的会话（`M4-L12`）。步骤 12：第二次启动（授权之后）停在断点，打开"Run code"，`i * 10 + total` 答 `10`，帧重读后局部变量不变 |
| `AC-D-08` | PASS | 步骤 16：照用户做法信任项目（设置 > Workspace trust）、Agent 面板权限选 Full access，对话里的 Agent 经 `debug_start` 启动 `build/app 30`：Core 的会话 `owner: agent`、`epoch 1`、带 `runId`；视图"Controlled by the Agent"、说明、"Take Over"，单步按钮全不可用。步骤 17：接管后 Core `owner: human`、`epoch 2`，视图"Controlled by you"。步骤 18：runner 放行 Agent 留住的 `debug_continue`（带旧 `epoch 1`），工具结果为 Core 的 `debug control epoch is stale`；运行结束时 Core 关闭该运行启动的调试会话（包括已接管的），视图"Disconnected" |
| `AC-D-09` | PASS | 步骤 11：停止对话框三个选项（Cancel / Detach, Keep Running / Terminate Program），只有一个对话框；取消后会话仍停住；分离后提示"Detached; the debugger no longer controls the program. A program lldb started may have ended with it."（`M4-L13`）。程序是否仍在只记录：本次仍在、已不在应用之下（7 次运行中 1 次随即结束，`DEBUG-DETACH-001`）。步骤 13：第二个会话"Terminate Program"，提示"The program was terminated."；步骤 14 runner 确认该程序的 pid 已不在 |
| `AC-D-10` | PASS | 步骤 14：去掉断点后第三次启动，程序自由运行，Core 仍报 `configuring`，视图"Running"（`M4-L14`）；runner 对该会话的 `lldb-dap` 发 `SIGKILL`。步骤 15：状态"Disconnected"，提示"Debug session disconnected · adapter exited unexpectedly"，不是"Running"；控制台记录"Debugger disconnected: adapter exited unexpectedly"、"Debug session closed" |

"Agent"小节（DESIGN §3.13）在真实 Hub 上：步骤 19 在 Agents 的时间线上加暂停点"Before a tool call · only read_file"；步骤 20 再发一轮，Core 让运行停在 `read_file` 之前，IDE 的 Run and Debug 出现"Agents"小节，行文"Before a tool call · read_file · step 3 · Reason: Pause point …"（停住之前没有这个小节）；步骤 21 点该行切到 Agents、打开该对话的时间线，在那里继续后运行完成，回到 IDE 小节消失。

快照（1440 宽、深色，由 2880 宽的 WKWebView 快照缩小）：[../verification/runs/2026-11-28T09-04-36Z-m4-d2/](../verification/runs/2026-11-28T09-04-36Z-m4-d2/) 与重跑 [../verification/runs/2026-11-28T10-06-46Z-m4-d2/](../verification/runs/2026-11-28T10-06-46Z-m4-d2/) 下 `02-d2-grant`、`04-d2-paused`、`09-d2-console-readonly`、`10-d2-console-restart`、`12-d2-console-code`、`15-d2-lost`、`16-d2-agent-controls`、`20-d2-agents-part`。两次运行的 `15-d2-lost` 与 `20-d2-agents-part`（启动表单展开）里，Run and Debug 侧栏底部有横向滚动条（`M4-L17`，见 §5.3）。

### 5.3 打包验收中发现并修复的问题

`M4-L12`–`M4-L16`，红 / 绿见 [IMPLEMENTATION.md](IMPLEMENTATION.md)"实现中发现并修复"：运行中放宽的授权不到达已在运行的会话（`L12`）；分离提示声称程序继续运行（`L13`）；`lldb-dap` 不发 `continued` 时启动的会话一直"配置中"（`L14`，Core 侧 `CORE-REQ-15`）；授权卡没写 Agent 使用调试工具的前提（`L15`）；你自己启动的会话也给"交还给 Agent"（`L16`，截图复查发现）。

`M4-L17`（重跑 `10-06-46Z` 的快照复查发现，两次运行都有）：真实 `lldb-dap` 报的版本是 `lldb-dap: LLVM (http://llvm.org/):`，启动表单"Debugger"下拉的描述因此比侧栏宽，侧栏横向滚动、下拉的箭头被挤出可见区。夹具的版本是 `lldb-dap 19.1`，Playwright 的"侧栏不横向滚动"断言又是在启动表单收起时做的，所以没发现。根因在 `DesktopSelect` 原语：`inline-flex` 的触发按钮不会比它的最小内容窄，描述与值都不换行，`min-width: 0` 不起作用。修复：触发按钮 `max-width: 100%`（`primitives.css`），描述先让出、再截断值。回归：夹具改用真实版本串，`run-debug.spec.ts`"a paused program …"展开启动表单后再量侧栏——修复前 `scrollWidth − clientWidth = 31`（红），修复后 0（绿）。

### 5.4 运行记录

探针包都是 `LCX_CORE_SOURCE=wt/core-req-02-host-file-read scripts/with-local-core.sh scripts/build-probe-macos.sh` 构建，自检通过；macOS 27.0.1。

| 运行 | 探针包 | 结果 |
|---|---|---|
| `/tmp/lcx-ui-probe/2026-11-28T08-27-41Z` 至 `…09-01-55Z`（12 次，只在本机） | `5767d03-dirty`，08:26Z–09:00Z | 开发中的运行：场景与修复逐步完成，失败分别促成 `M4-L12`–`L15` 或场景修正；其中 7 次到达分离步骤，用于 `M4-L13` 的计数 |
| `2026-11-28T09-04-36Z-m4-d2` | `5767d03-dirty`，09:00:02Z；未提交的前端 / Go 改动即之后提交的 `4deff80`（场景脚本 `285f873` 不进探针包） | 21 / 21；8 张快照 |
| `2026-11-28T10-06-46Z-m4-d2` | `1effe07-dirty`，10:04:25Z（含 `M4-L16` `d1d572d`、`D42P-IR-F01`–`F03` 与 D4-2c 审核修复；`-dirty` 只因工作树里已跟踪的 `frontend/dist/.keep` 被构建删除，非源码改动）；不含 `M4-L17` | 21 / 21；8 张快照。步骤 04 断言并读到 `handBack: false`，步骤 17 接管后 `handBack: true` |
| `/tmp/lcx-ui-probe/2026-11-28T09-12-41Z`、`…09-14-11Z`（`m4-d2`），`…09-12-56Z`、`…09-14-23Z`（`m4-d1`） | `285f873-dirty`，09:11:13Z（未提交的只有本目录里的运行记录） | 未完成：步骤 03 的真实点击被 runner 拒绝，点击位置被"通知中心"的全屏窗口盖住（窗口服务器报告其 layer 21、覆盖整个屏幕），属环境，不是应用 |
| `/tmp/lcx-ui-probe/2026-11-28T09-13-13Z-m3-panel` | 同上 | 13 / 14：步骤 14 读到的"重启前记下的期望"为空（重启前写入 `localStorage` 的键没有留下）；同一探针包重跑 `…09-14-39Z-m3-panel` 14 / 14，`M4` 改动不涉及重启路径，按偶发记录 |

`M4-L16` 修复（`d1d572d`）之后的打包证据是重跑 `10-06-46Z`。`D42P-IR-F01`（换宿主再回来）不在 `m4-d2` 的步骤里，证据只有 Vitest 红 / 绿；`M4-L17` 的证据是 Playwright 红 / 绿，修复后尚未在打包应用里重拍。

### 5.5 MANUAL_UAT_REQUIRED（OWNER_CHECK）

- 授权卡、调用栈、断点槽、调试控制台在打包应用里的观感（深浅两色；探针快照只有深色 1440）。
- 键盘：未开"使用 F1、F2 等键作为标准功能键"时直接按 `F5` / `F10` / `F11`（探针按键带 `fn`，等同于开着该选项或按住 `fn`）；`⇧⌘Y` 与 macOS"服务 → 新建便笺"在用户自己的服务设置下谁先到。
- 中文输入法在控制台输入框里按 `Enter` 确认候选不触发求值（只有 Vitest）。
- VoiceOver 读状态行、主人、调用栈、断点槽与控制台记录。
- 560 / 768 宽窗口里的 Run and Debug 与控制台（只有 Chromium 夹具截图）。
- 分离后程序是否继续运行：观察到两种结果（`DEBUG-DETACH-001`），提示已不作断言。

### 5.6 独立审核

**PASSED WITH FIXES**（`D42PReview`，2026-11-28，[reviews/d4-2-packaged/REVIEW.md](../reviews/d4-2-packaged/REVIEW.md)）：审核 `M4-L12`–`M4-L16`（`4deff80`、`d1d572d`）、探针 `m4-d2`（`285f873`）与本节文档。`D42P-IR-F01`（P2，换宿主再回来后忘掉"授权之前启动"与"已配置"）、`D42P-IR-F02`（P3，探针：运行结束时仍被留住的假模型答复让 runner 多活至多 120 s）、`D42P-IR-F03`（P3，`AC-D-05` 引用的运行与其快照矛盾）已在 `review/desktop-2.0-d4-2-packaged` 修复（`f87cb7a`、`f266c2f`、`cede43c`）并有红 / 绿，待实现者拣选；`O01`–`O08` 不阻塞。审核中没有重跑打包应用（通知中心全屏窗口仍在）、真实 `lldb-dap` 与 VoiceOver。
