# D4-2c（"运行和调试"的 Agent 小节）— 独立审核报告

> 审核者：`D42cAgentsReview`（没有参与 D4-2c 的实现）。
> 运行时报告的模型：`local/combo/deepseek-v4.1-flash`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-d4-2c-agents`，分支 `review/desktop-2.0-d4-2c-agents`，起始 `8fc3e33`（父 `2d87b36`）。
> 修复提交 `813368a`（`F01`、`F02` 的第一版）、`af75632`（`F02` 改正后的触发条件）排在本报告之前；本报告与图版一起提交。

## 1. 范围

被审核的区间是 `2d87b36..8fc3e33`：

- `69a625c` 功能：`frontend/src/components/ide/debug/usePausedAgents.ts`（新）、`DebugAgents.tsx`（新）、`DebugAgents.test.tsx`（新）、`DebugView.tsx`、`IdeSideBar.tsx`（+ 测试的 props）、`app/WorkspaceChrome.tsx`、`app/WorkspaceView.tsx`、`app/useWorkspaceCommands.ts`（`openTimeline`）、`debug.css`、`lib/i18n/app-copy.ts`（`rdAgents` / `rdAgentIn` / `rdAgentOpen`，中英各一）、`test/debug-harness.tsx`、`visual-tests/run-debug.spec.ts`
- `8fc3e33` 文档：DESIGN §3.13 与修订表、IMPLEMENTATION D4-2c、ACCEPTANCE §4、截图 README 与两张图版

设计契约：DESIGN §3.13（Agent 小节）与 §2.4（时间线的词）。§1 的"双栖"（`RC-NEW-02`）与模块 1 的"切换模式不向 Core 发请求、不停止运行、不重建终端"同时对照。

对照的 Core（只读）：`wt/core-req-02-host-file-read`：

- `runtime/hub_control.go` `View` / `hubAgent`（`HubAgent` 的状态、`Live`、`RunID`、`Boundary`、`Paused` 的投影）、`noteDebugState`（`agent.paused` / `agent.resumed` 何时发，`closed` 时只清不暂停记录）
- `runtime/supervisor.go` `Runs`（`activeRuns` 就是 supervisor 的 `runs`）、`Start` 的清理顺序（`run.stopped` 在离开 supervisor 之后）、`stopChildren`
- `runtime/subagents.go` `Spawn` / `childOptions`（子 Agent 的会话带 `subagent.parentSessionId`，标题是它被派发的目标）
- `runtime/agent.go` `prepareRun`（`noteDebugState` 的调用点）、`internal/agent/debug_control.go`（`Step`、`Reason`）
- `internal/session/hub.go` `RunPause` / `RecordRunPause`（持久暂停记录里带 `runId`）

没有修改：Core、实现者工作树 `wt/desktop-2.0-ide-editor`、其他工作树。没有推送、合并、打标签。

本审核自己的 Vite（`127.0.0.1:34191`）与临时 Playwright 配置 `playwright.review.config.ts`（`baseURL` 指向它、`webServer: undefined`）跑完即停止 / 删除；临时测量用例已删除；Playwright 重写的、与本切片无关的七张图版已还原为提交里的版本，只保留本切片的两张（`d4-2c-agents-1440-{light,dark}.png`，改动只在 Agent 行内，见 §2）。

**结论：PASSED WITH FIXES。** 没有 P0、没有 P1。三条 P2、一条 P3，全部已复现、修复并给出红 / 绿。四条观察不阻塞。

## 2. 核对结果

| 重点 | 核对（证据） | 结论 |
|---|---|---|
| `pausedOf` 的筛选语义 | Core `hub_control.go:283-315`：`Live` 只来自 supervisor 的 `runs`；`State` 在快照为 `paused` / `pause_requested` 时直接取快照，否则取会话的持久状态。所以 `live && state === "paused"` 正好是"这次运行停在边界"——不含 `pause_requested`（还没停）、不含 `interrupted(paused)`（运行已不在，`Live` 为假）。`RunID` 与 `Boundary` 也来自同一快照 | 通过 |
| 原因只属于当前运行 | `internal/session/hub.go:174-181`：暂停记录带 `runId` 并跨进程存活；`RecordRunPause` 在换运行时替换旧行，`ClearRunPause` 在继续 / 结束时清。所以读到的记录可能是上一次运行的。`usePausedAgents.ts:48-49` 只在 `paused.runId === runId` 时取 `reason`，`boundary.event` / `step` 也先取 `agent.boundary`（快照的），与时间线的 `AgentDebug.tsx:79` 同一规则；`DebugAgents.test.tsx` "keeps live agents held at a boundary, with Core's reason only when the pause is this run's" 钉住 | 通过（边界用快照、原因用记录，两侧都按 `runId` 判） |
| 事件与合并 | 订阅 `agent.paused` / `agent.resumed`，清旧定时器后 150 ms 一次（`usePausedAgents.ts:104-116`）；`generation` 在每次读取时自增，回答晚到即丢弃（`:70`、`:84`）；卸载时 `off()`、`clearTimeout`、`generation += 1`（`:117-122`）；`activeRunIds` 变化只影响 `key`，重读走同一个 `readRef` | 通过（端到端另见 `F02`：只订阅两个事件会漏掉"运行结束"，已修） |
| 读取失败与去重 | `Promise.allSettled` 跳过结束了的运行；同一 `sessionId` 只列一次 | 通过（去重时取哪一条见 `F01`，已修） |
| 渲染循环 / 读取风暴 | `WorkspaceView.tsx:226` 每次渲染新建 `{ activeRunIds, sessions }`，但 `DebugAgents` 只把 `runs.activeRunIds` 交给 hook，hook 的键是排序后 `join("\n")` 的字符串：只要集合不变，`useEffect` 不重跑。浏览器实测（本审核临时用例，已删除，`?debug=paused`，1440）：折叠 / 展开 Variables 与 Call Stack 各两次、在 Agent 面板输入草稿、再按 `⇧⌘D` 之后 `GetHubView` 调用数为 **0**；切到 Agents 让 IDE 留在后面 1.5 s 也为 **0** | 通过 |
| 未挂载时不读 | 没有运行时不出现、不读：`DebugAgents.test.tsx` "is absent with no run in progress and asks Core nothing"；浏览器里 Agents 在前、IDE 从未进前台时 `GetHubView` 为 **0** | 通过 |
| 小节的位置 | `DebugView.tsx:96-105`：`shell(content)` 在 `content` 之后固定放 `DebugAgents`，而所有状态（配置读失败、未配置、无宿主、无授权、正常）都经 `shell` 返回，所以它是每个状态下的最后一个分区。浏览器实测：未配置调试器时（`/visual.html` 无 `?debug=paused`）该分区仍在最后，且列出夹具里停住的 `reviewer` | 通过 |
| 行文 | 第二行 `boundaryWord` + 工具名 + `第 n 步` + `原因：…`，全部来自 §2.4 的词表（`DebugAgents.tsx:where()`）；边界不在词表时显示 Core 的事件名；原因不在词表且不是本机暂停点时写"不是在这台机器上设的暂停点" | 通过（名称见 `F01`） |
| 560 px 与长标题 | 浏览器实测（本审核临时用例，已删除）：560 × 900 深色，把名字与该行改成三倍长的标题 / 两倍长的原因后，`.rd-body` 的 `scrollWidth - clientWidth` 为 **0**，行内 `overflow: hidden` + `ellipsis`（名字）与 `overflow-wrap: anywhere`（第二行）都在起作用 | 通过 |
| 浅 / 深 | 两张图版本审核重拍，差别只在 Agent 行（`(136,501,284,513)` 像素框）；11 px 的名字第二行文字对比实测 6.07:1（浅）/ 7.51:1（深），暂停图形 5.84:1 / 10.99:1 | 通过（"在「…」中"的颜色见 `F03`，已修） |
| 无障碍 | 暂停状态有图形（`aria-hidden`）与词（无障碍名里的 `Paused`）；行是 `button`，`title` 说明点击去哪里；焦点环用 `--focus-ring` 内描边 | 通过（名字的分隔见 `F04`，已修） |
| 导航：`openTimeline` | `useWorkspaceCommands.ts:167-171` 先 `setMode: "agents"`，再 `onSetRoute(threadRoute(id, "timeline"))`；`useWorkbenchRoute.setRoute` 打开或聚焦该会话的 Tab 并写入 `{view:"timeline"}`。根会话不在 `sessions` 里时，`routeTarget` 不看会话表，Tab 照开、`ThreadUnavailable` 显示"这个对话不可用"并可关闭——不会静默失败。`useWorkspaceCommands.test.tsx` 两项钉住（含"打开的 Tab 与前后状态：`agents.tabs` 与 `ide.groups` 是同一对象"，即不丢 Tab、不丢编辑器） | 通过 |
| 模式切换的副作用 | `ModeStack` 让另一侧保持挂载（`visibility` + `inert`），不重挂；浏览器实测：打开时间线前后 `__lcxCalls` 只有 `GetHubView` / `GetWorkerMessages` / `ResumeRuntimeEvents` / `MessagePage` / `GetWorkflowSummary` / `GetSubagentTree` / `GetSessionCheckpoints` / `GetLSPStatus` / `StopHubEvents` / `GetAgentDebugSnapshot` / `StartHubEvents`，**没有 `StartAgent` / `ContinueAgent`**；切回 IDE 后 Agent 面板里未发送的草稿仍在，Run and Debug 仍写"Paused · breakpoint" | 通过 |
| 测试是否断言用户可见行为 | 11 个 Vitest（`pausedOf` 1 + 组件 10）与 3 个 Playwright 用例都按角色 / 文本 / 无障碍名断言，不读实现细节；`hubView` 的变化用 `findBy*` 与 `advanceTimersByTimeAsync` 推进，无真实等待 | 通过 |
| Playwright 用例确定性 | 新用例 `run-debug.spec.ts:272` 只用夹具的 `GetHubView`，`reducedMotion: "reduce"`，`expect` 自带 5 s 轮询；两张图版用例先折叠 Variables / Call Stack 再等行可见；本审核在自己的 dev server 上单独跑与整套跑都通过（21 / 21） | 通过 |

## 3. 发现

| ID | 严重度 | 触发 / 影响 | 复现（改前失败） | 根因 | 修复 | 红 / 绿 | 提交 |
|---|---|---|---|---|---|---|---|
| D42cA-IR-F01 | P2 | 子 Agent 自己的运行也是本项目的活运行（Core `supervisor.Runs` 列出它，`subagents.go:218` 经 `supervisor.Start` 启动），所以窗口会同时读它的 Hub 视图与父运行的树。去重"先到先留"：只要子 Agent 的 `sessionId` 排序在父之前（`session_` + 随机十六进制，随机），它自己视图里的这一条先留下——那条里它就是这个视图的**根**，于是行写"reviewer in <子会话 id 前 8 位>"（或在自己会话也在列表里时把"被派发的目标"当成名字显示），点击打开的是**子 Agent 的**时间线，不是对话的：用户看到的是子 Agent 的事件流，父对话的暂停点与控制都不在那里 | `DebugAgents.test.tsx` "keeps the conversation it is in when its own run answers first, and opens that conversation"、"names the catalog agent, not the goal the sub-agent was spawned with"（改前 2 failed；另有一条无障碍名的用例同因失败） | `pausedOf` 把 `root` 直接写成读它的那个视图的根；去重用 `Set` 保留第一次见到的对象，不知道哪一条"知道自己在哪" | `usePausedAgents.ts`：`pausedOf` 按视图的 `parentSessionId` 把每条归到它所在分支的顶（有界、防环，顶不是本视图根时归本视图的根）；去重时"所在分支有父的那条"取代"自己就是根的那条"。`DebugAgents.tsx`：子会话（`sessionUI().parentSessionId` 有值）不用会话标题当名字，改用目录里的 Agent 名；对话沿 spawn 链上溯到根，行里的"在「…」中"与点击目标都用它 | 红：3 failed（上述 2 + "separates who, where and why…"）；绿：12 / 12 | `813368a` |
| D42cA-IR-F02 | P2 | 停住的运行被别处结束（取消、宿主关闭项目、父运行结束带走子运行、单步后结束……）时，路由行不消失：Core `noteDebugState`（`runtime/hub_control.go:759-773`）对 `running` 发 `agent.resumed`，对 `closed` **只清暂停记录、不发事件**，`run.stopped` 在运行离开 supervisor 后才发（`supervisor.go:275`）。于是这一行会一直留着，直到别处发生某次暂停 / 继续；点它打开的是已经没有运行的时间线 | `DebugAgents.test.tsx` "reads again when any run ends…" 与 "reads again when a run outside the set ends…"（改前 2 failed） | 重读只由 `agent.paused` / `agent.resumed` 触发，而"运行结束"这一条路径不经过它们 | `usePausedAgents.ts:104-116`：`run.stopped` 与两者同列，走同一个 150 ms 合并。**第一版只认"正在读的运行自己的结束"，`af75632` 改正为任意运行**——子 Agent 自己的运行结束时，父对话还在跑，行却要消失 | 红 / 绿各见上（第一版在"运行不在集合里结束"那条上仍红，故有二修） | `813368a`、`af75632` |
| D42cA-IR-F03 | P2 | "在「对话标题」中"是**文字**却用 `--fg-4`；DESIGN_SYSTEM §3（`DESIGN_SYSTEM.md:34`）规定 `--fg-4` 只给非文字（≥3:1），文字用 `--fg-3`（≥4.5:1）。实测浅色主题 3.32:1，未达 AA：第二行最重要的一句"这个 Agent 属于哪个对话"在 11 px 下读不清 | 本审核在浏览器里量 `getComputedStyle`（`rgb(122,133,151)` on `rgb(238,242,248)` = 3.32）；修后 6.07 / 7.51 | 用错了令符：把"次要"当成"非文字" | `debug.css`：`.rd-agent-in` 改 `--fg-3`；同时把它的 `margin-left: 6px` 换成标记里的空格（见 `F04`） | 量测：浅 6.07:1、深 7.51:1（≥4.5） | `813368a` |
| D42cA-IR-F04 | P3 | 两行字在无障碍树里连在一起：`aria-hidden` 的图标不贡献名字，行名是 `"reviewerin Provider settings refactorBefore a tool call…"`——"reviewer"与"in"、对话标题与"Before"之间没有词界；读屏会念成 `reviewerin`。暂停状态只由被隐藏的图形承载，名字里没有"Paused"。侧栏 240 px 宽时名字被 `ellipsis` 截掉，读屏拿不到全文 | `DebugAgents.test.tsx` "separates who, where and why as words…"（改前 failed：`reviewerin`） | 词界只用 CSS 的 `margin`，不是空格；`button` 没有 `aria-label` | `DebugAgents.tsx`：行上给 `aria-label`——`"<谁> <在「…」中> · Paused · <在哪里·为什么>"`（两行之间用 `·`，与侧栏 `ThreadRow` 的 `aria-label` 同一写法）；名字元素上给 `title` 供指针看全文；标记里补一个真正的空格 | 红：`reviewerin` / 名字不以 `Paused` 结尾两项；绿：12 / 12；浏览器 `toHaveAccessibleName(/^reviewer in Provider settings refactor · Paused · Before a tool call/)` 通过 | `813368a` |

## 4. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 处置 |
|---|---|---|---|
| D42cA-IR-O01 | P3 | 至多 16 个运行被读（`MAX_PAUSED_ROOTS`），按 `sessionId` 排序取前 16。Core 的并发上限 `config.MaxMaxAgents` 是 16（`config/types.go:168`），所以今天就够；若上限提高，排在第 17 位之后的运行会静默不列。DESIGN §3.13 写的正是"至多 16 个"，与实现一致 | 记录；上限提高时同时改 DESIGN 与这里 |
| D42cA-IR-O02 | P3 | 每次暂停 / 继续都重读**所有**运行的全部视图（每个运行一个 `GetHubView`）。一次单步在父与子的视图里各发一次 `agent.paused`，合并后仍是一次；16 个运行同时跑时是 16 个读，与 DESIGN 的"每个有活运行的对话读一次"一致。没有增量的 Hub 订阅接口可用 | 记录；Core 若给出可增量读的投影，这里可以只读变化的那棵树 |
| D42cA-IR-O03 | — | 行打开的是**对话的**时间线（`conversationOf` 沿 spawn 链上溯）；被暂停的子 Agent 在时间线左侧的 Agent 树里默认不是选中项，用户要在那里再点一次才看到它的边界条。DESIGN §3.13 只要求"打开该运行所属对话的时间线"，所以与设计一致，但不是"直接跳到这个 Agent" | 记录；若要直达，需要在路由里带 Agent 的 `sessionId`（模块 2 的接口） |
| D42cA-IR-O04 | — | 一次全量 `npx vitest run` 报了 1 个失败（不在本切片的文件里），随后两次全量都通过（154 文件 / 1161 项）。IMPLEMENTATION D4-2c 已记过同类：与 Playwright 并行时 `TimelineView.test.tsx`、`DebugInspection.test.tsx` 超时。本审核没有把这次失败归给本切片，也没有复现 | 记录 |
| D42cA-IR-O05 | — | 夹具里 `subagent-1` 不在项目的会话列表里，所以"子 Agent 自己的会话在列表里、名字该用 Agent 名还是被派发的目标"这一条只在 Vitest 里用带 `metadata.subagent.parentSessionId` 的会话覆盖；浏览器里看到的是"用 Agent 名"。两者都断言了 | 记录 |

## 5. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 依赖 | 工作树已装好 `node_modules`（分配时说明） | — |
| 起点 | `cd frontend && npx vitest run src/components/ide/debug/DebugAgents.test.tsx src/components/ide/IdeSideBar.test.tsx` | 2 文件 / 8 项通过（实现者声明的 6 个用例） |
| 起点全量 | `cd frontend && npx vitest run` | 154 文件 / 1153 项通过 |
| 类型（每步与终点） | `cd frontend && npx tsc --noEmit` | 通过 |
| `F01`、`F04` 红 | 加 3 个用例后在 `8fc3e33` 的实现上跑 `DebugAgents.test.tsx` | 3 failed（`reviewerin`、认错对话、名字错），9 total |
| `F01`、`F04` 绿 | 修复后同上 | 12 / 12 |
| `F02` 红（第一版） | 加 2 个用例后在修复前的 hook 上跑 | 2 failed |
| `F02` 绿 | `af75632` 后同上 | 12 / 12 |
| 渲染循环 | 浏览器（34191）：折叠 / 展开、输入草稿、再按 `⇧⌘D`、切到 Agents 让 IDE 留在后面 | `GetHubView` 各 **0** 次 |
| 560 / 长标题 | 浏览器：560 × 900 深色，名字与第二行改成数倍长 | `.rd-body` 与行都不横向滚动（0） |
| 对比度 | 浏览器：两主题量 `getComputedStyle` | 名字 14.57 / 16.23；第二行 6.07 / 7.51；"在「…」中" 3.32 → 6.07 / 7.51；图形 5.84 / 10.99 |
| 导航副作用 | 浏览器：点行前后的 `__lcxCalls` | 无 `StartAgent` / `ContinueAgent`；切回 IDE 后草稿与调试状态都在 |
| 受影响的 Vitest | `npx vitest run src/components/ide/debug src/app/useWorkspaceCommands.test.tsx src/components/ide/IdeSideBar.test.tsx` | 11 文件 / 90 项通过 |
| Vitest 全量（终点） | `cd frontend && npx vitest run` | **154 文件 / 1161 项通过**（两次） |
| Playwright 本切片 | 自己的 Vite `npx vite --port 34191 --strictPort --host 127.0.0.1` + 临时 `playwright.review.config.ts`（`baseURL http://127.0.0.1:34191`，`webServer: undefined`，跑完删除）：`npx playwright test -c playwright.review.config.ts run-debug.spec.ts` | **21 passed**（含新增 3 个用例与 2 张图版） |
| 图版 | 审核重拍 `d4-2c-agents-1440-{light,dark}.png` | 与提交版相比差别只在 Agent 行的 `(136,501)–(284,513)`；逐张目视 |
| Go | 本切片没有 Go 改动 | 未运行 |

## 6. 局限（未能验证）

- 打包应用与真实 Hub：真实运行停在暂停点时小节出现、继续后消失（ACCEPTANCE §4.3 已列为 OWNER_CHECK）。本审核只在夹具与 jsdom 里验证。
- VoiceOver 朗读行名与"暂停"图形；真实键盘焦点环的观感。
- 交替主题以外的系统"增加对比度"下 `--fg-4` → `--fg-3` 的映射只看代码。

## 7. 结论

**PASSED WITH FIXES。** `F01`、`F02`、`F03`（P2）与 `F04`（P3）已在 `review/desktop-2.0-d4-2c-agents` 修复并给出红 / 绿；`O01`–`O05` 不阻塞。合并前请实现者按顺序拣选 `813368a`、`af75632` 与本报告提交。
