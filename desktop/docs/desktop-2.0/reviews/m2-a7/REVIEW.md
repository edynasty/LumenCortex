# A2-7（会话 Tab 的时间线视图与 Agent Hub）— 独立审核报告

> 审核者：`M2A7Review`（没有参与 A2-7 与 `M2-L14`–`M2-L19` 的实现）。
> 运行时报告的模型：`local-anthropic/combo/claude-opus-5-5`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-a2-7`，分支 `review/desktop-2.0-a2-7`，起始 `9baa42c`。
> 修复提交 `de49596`、`dc64ba2`、`5caba89`、`1b866ee`、`6199b5b`、`38f3b89`、`7b23937`（`M2A7-IR-F01`–`F07`）排在本报告之前；`F08` 只改文档，随本报告提交。

## 1. 范围

被审核的区间是 `fcf946e..9baa42c`：

- `b97aebc` feat(agents) A2-7：`components/timeline/**`（`TimelineView`、`TimelineList`、`TimelineToolbar`、`TimelineAgents`、`AgentDetail`、`EventDetail`、`TaskDetail`、`timeline-model.ts`、`timeline-copy.ts`、`useTimelineEvents.ts`、`useAgentHub.ts`、`useHubStream.ts`、`timeline.css`）、路由与工作区（`workspace-route.ts`、`route-tabs.ts`、`useWorkbenchRoute.ts`、`WorkspaceRouteContent.tsx`、`WorkspaceChrome.tsx`、`useWorkspaceCommands.ts`、`PageBar.tsx`）、删除旧的运行时页（`RuntimeInspectorWorkspace`、`AgentHubPanel` 及其测试）、`app-copy.ts`、`icons.ts`、单元 / 组件测试、`visual-tests/timeline.spec.ts`
- `5389396` 探针场景 `scripts/ui-probe/scenarios/m2-a7/`（6 步）与 `fake-model.mjs` 的 `[tool]`、`run.mjs` 的上下文 32,000
- `4f4ebe8` 运行组的可访问名称（`M2-L14`）
- `224cd1e` 探针 `m1-s3/02`、`m1-s3/05`、`m1-s4/17`（`M2-L15`–`M2-L17`）
- `27c5163`、`9baa42c` 文档：模块 2 DESIGN §14、ACCEPTANCE §10、IMPLEMENTATION §13、`LC_DESKTOP_ACCEPTANCE_CRITERIA.md` AC-A-16–20、`ACCEPTANCE_MATRIX.md`、`DESIGN_DECISIONS.md`（`LC-D17`）、`REVIEW_LEDGER.md` `M2-L14`–`L19`、追踪矩阵、`harness-integration/PLAN.md` §3、`verification/runs/README.md` 与 `2026-11-28T03-*` 的归档运行、截图

对照的 Core（只读）：`wt/core-req-02-host-file-read`（`b21049c` 系 + CORE-REQ-02 读取）：`runtime/events.go`（`publish`、`durableEvent`）、`runtime/agent.go`（`subagent.event` 的转发）、`runtime/subagents.go`（`subagentEventData`）、`runtime/hub_control.go`（Hub 状态全集，含 `HubStateInterruptedStop = "interrupted(paused)"`）、`runtime/inspector.go`（`GetRuntimeEventDetails` 与 `contentStatus`）、`internal/diag/events.go`（事件载荷的清洗与有界）、`internal/session/runtime_events.go`（`prunedThrough`、游标过期）、`internal/agent/loop.go`（`tool.start` / `tool.end`、`llm.request` 的载荷）。

没有修改：Core、实现者工作树 `wt/desktop-2.0-ide-editor`、其他工作树；`go.mod` 保持 `v0.1.4`（所有 Go 命令经 `scripts/with-local-core.sh`，退出后复原，已核对 `git diff --quiet go.mod go.sum`）。没有推送、合并、打标签。

**结论：PASSED WITH FIXES。** 没有 P0 / P1。两条 P2（`F01` 子 Agent 的实时转发成了父会话时间线的行；`F02` 实时开关关掉时换 Agent / 搜索 / 刷新显示空列表）与五条 P3 已复现、修复、给出红 / 绿；一条 P3 文档不符（`F08`）已改文档。§14 的其余契约逐条核对通过（§2）。

## 2. 核对结果（无缺陷的部分）

| 契约 | 核对 | 结论 |
|---|---|---|
| 路由 / 位置往返与 Tab 历史 | `workspace-route.ts` 的 `threadView` / `threadRoute`；对话视图不写 `view`，旧位置的 `review` 读成 `changes`，未知视图回到对话；`route-tabs.test.ts`、`useWorkbenchRoute.test.tsx`、Playwright"the view is a step of the tab's history" | 通过 |
| 事件描述表与工具开始 / 结束配对 | `timelineRows` 以 `toolCallId` 配对（只有开始、开始 + 结束、乱序、缺 ID 各有测试）；行只读 Core 存下的字段（`tool.start` 只存 `name` / `step` / `toolCallId`，`internal/agent/loop.go`） | 通过 |
| 连续窗口 | 读历史期间到达的实时事件暂存、读完并入；按 ID 去重；500 条裁剪与提示；`prunedThrough`；游标过期（Core `ErrEventCursorExpired` 的文本）从头重读；失败保留窗口、重试从游标继续 | 通过（另见 `F01`、`F02`、`F04`） |
| 运行分组 | `session.start` 在运行 ID 之前归入随后的运行；终止事件的类型决定组头的词 | 通过（色调见 `F05`） |
| Hub 命令 | 修订号随命令发出；过期拒绝后重读视图；结果未记录时不重发（`pending`）；引导排队 → 送达；交接 | 通过（12 项从 `AgentHubPanel.test.tsx` 迁入：10 项同名、2 项改名，另外 2 项按 IMPLEMENTATION §13 所说由别的测试覆盖——逐名核对） |
| 暂停 / 继续 | 打包应用 `m2-a7` 05 / 06：边界 `AfterModelCall`，暂停期间 `llm.request` 保持 1 | 通过（本审核重跑，§5） |
| 三种宽度与键盘 | `TimelineView.test.tsx` 的布局三项；Playwright 560 的覆盖与 `Esc` 回焦 | 通过 |
| 不显示隐藏推理（AC-A-15） | Core 发布前 `diag.EventPayload` 删掉键名含 `reasoning` / `thinking` / `scratchpad` 的字段与 `type` 为这些的对象；事件详情与"原始事件"只显示 Core 给出的载荷；前端没有读取或渲染推理字段的代码 | 通过 |
| 中英文案对齐 | `AppCopy = (typeof copy)[Locale]` 是两种语言的联合类型，只在一种语言里有的键在使用处 `tsc` 报错；比较 `tl*` 键两边一致；新增 `tlContentBounded` 两语都加 | 通过 |
| 设计 token | `timeline.css` 颜色、时长、缓动全部用 token；字号用 `--text-*` | 通过（图标见 `F07`） |
| 可访问名称 | 列表 `listbox`、组 `aria-labelledby`（`M2-L14` 修复已核对：归档 `03-04-38Z` 运行组头为"运行 · 11:04:46已结束"，`03-24-38Z` 之后有分隔） | 通过；VoiceOver 读出为 OWNER_CHECK，未核对 |

## 3. 发现

| ID | 严重度 | 触发 / 影响 | 复现 | 根因 | 修复提交 | 红 / 绿 |
|---|---|---|---|---|---|---|
| M2A7-IR-F01 | P2 | 根会话有子 Agent（Hub 的常态）时，Core 把子 Agent 的**每个**事件（含 `tool.output`、`llm.delta` 等输出片段）作为 `subagent.event` 实时转发给父会话（`runtime/agent.go` 885 行），且从不存储（`runtime/events.go` `durableEvent`）。时间线把每条转发列成一行（标题是原始类型名），重开后全部消失；子 Agent 输出越多，根会话自己存下的事件越快被挤出 500 条窗口 | `timeline-model.test.ts`"leaves Core's live relay of a sub-agent's events out of the parent's rows"；`useTimelineEvents.test.ts`"leaves out Core's live relay of a sub-agent's events to its parent" | 过滤只排除输出类（`isOutputEvent`），没有排除 `subagent.event` | `de49596`：`isTimelineEvent`（非输出且非 `subagent.event`）用于读页、实时并入与成行三处；DESIGN §14.6 写明 | 红：收到 `['run.started', 'subagent.event']`、`['relay', 'e1']`；绿：两项通过 |
| M2A7-IR-F02 | P2 | 关掉"实时"后选另一个 Agent、改搜索词或按刷新：窗口重置并开始新读取，但显示的事件只在实时开着时更新，列表停在空的，工具条写 0 条、列表写"没有事件"——会话其实有事件 | `useTimelineEvents.test.ts`"shows a new read while live is off: another session, a search or a reload is not frozen as empty" | 冻结作用于整个读取过程，包括新读取的第一次赶上 | `dc64ba2`：历史读完（赶上）时把当前窗口显示出来，之后才冻结；DESIGN §14.3 写明 | 红：`expected [] to deeply equal ['e7']`；绿：通过 |
| M2A7-IR-F03 | P3 | 暂停中的运行所在进程结束后，Core 报 `interrupted(paused)`（`runtime/hub_control.go` `HubStateInterruptedStop`）；DESIGN §14.8 的表给它"已暂停"与暂停图标，界面写原始字符串 `interrupted(paused)` 与空闲图标 | `timeline-model.test.ts`"has a word for every Hub agent state in the design table, in both locales"中新增的断言 | `hubState` 缺这一种 | `5caba89` | 红：收到 `{ word: 'interrupted(paused)', … }`；绿：中英都为"已暂停 / Paused"、图标 `paused` |
| M2A7-IR-F04 | P3 | 没有游标的事件（只在实时里的 `edit.committed`、`debug.module` 等）与同一秒的其他事件排序错：Core 以 RFC 3339 写时间并去掉小数尾零，`localeCompare` 让 `.1` 排在 `.12` 之后、整秒排在它的小数之后 | `timeline-model.test.ts`"orders events without a cursor by their instant, whatever the length of Core's fraction of a second"；`node -e` 直接比较：`"…05.1Z".localeCompare("…05.12Z") = 1` | 按字符串比较时间 | `1b866ee`：解析为毫秒 + 其下的纳秒再比较，解析不了时退回字符串 | 红：收到以 `…05.12Z` 开头的顺序；绿：`05Z, 05.1Z, 05.12Z, 05.300000001Z` |
| M2A7-IR-F05 | P3 | 中断的运行组头：`groupHeader` 给色调 `warn`（DESIGN §14.4"中断" `--warn`），`timeline.css` 只有 `.tl-group-state.is-bad` 一条规则，"中断"以组头的次要文字色画出 | `timeline-model.test.ts`"says how a run ended by its terminal event's type"中新增的断言（读 `timeline.css`，与 `figma-delivery-manifest.test.ts` 读文件同一做法） | 缺 CSS 规则 | `6199b5b`：`.tl-group-state.is-warn { color: var(--warn); }` | 红：`is-warn` 的正则不匹配（`is-bad` 匹配）；绿：通过 |
| M2A7-IR-F06 | P3 | AC-A-18 要求详情"参数与结果来自对话记录并标明有界"，ACCEPTANCE §10 把它记为 PASS；Core 对这种情况回 `contentStatus: "bounded_transcript"`（每个字符串在 `diag.EventPayload` 截到 8 KiB、整体 16 KiB），界面对它什么也不写 | `TimelineView.test.tsx`"says the arguments and result are Core's bounded copy from the transcript" | `EventDetail` 的状态句只处理 `metadata_only` 与 `withheld` | `38f3b89`：新增 `tlContentBounded`（中英）；ACCEPTANCE §10 的 AC-A-18 行改为引用新测试（随本报告） | 红：`Unable to find an element with the text: Read from the transcript as Core's bounded copy…`；绿：通过；打包应用重跑的快照可见该句（§5） |
| M2A7-IR-F07 | P3 | 详情里"交接""实时输出""原始事件"三个折叠区的展开标记是 CSS 的文本字形 `"›"`；仓库规定界面图标用 Lucide（Desktop `AGENTS.md`），`icons.ts` 已有 `expand`（`ChevronRight`） | `TimelineView.test.tsx`"draws the disclosure of a folded section with the icon set, not a text glyph" | 用伪元素画字形 | `7b23937`：`<Icon name="expand" className="tl-disclosure" />`，展开时旋转 90°，时长与缓动用原来的 token；隐藏 WebKit 默认标记 | 红：`expected null not to be null`；绿：通过 |
| M2A7-IR-F08 | P3 | DESIGN §14.3 写工具条 36px，实现与"变更"视图的工具条同为 `min-height: 44px`（`timeline.css` 第 7 行、`review.css` 第 4 行） | 读两处 CSS | 文档与实现不一致；实现与相邻视图一致，以实现为准 | 随本报告（DESIGN §14.3 与修订记录） | 文档改动，无测试 |

合并的红 / 绿（最终测试不动，只把六个源文件 `timeline-model.ts`、`useTimelineEvents.ts`、`timeline-copy.ts`、`timeline.css`、`EventDetail.tsx`、`AgentDetail.tsx` 换回 `9baa42c`）：`npx vitest run src/components/timeline` **8 failed / 41 passed（49）**；换回 `HEAD` 后 **49 passed**。

## 4. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 处置 / 建议 |
|---|---|---|---|
| M2A7-IR-O01 | — | 文档里的数字逐项核对成立：三份时间线测试 12 / 9 / 22 = 43 项（`9baa42c`）；全量 143 文件 / 1077 项（本审核在 `9baa42c` 上同数）；`AgentHubPanel.test.tsx` 14 项中 10 项同名、2 项改名迁入，余 2 项与 IMPLEMENTATION §13 所述一致；`verification/runs/README.md` 的 `2026-11-28T03-*` 各行的结果与 `report.json` 一致（失败的 `03-06-18Z` / `03-06-43Z` `m1-s3` 分别卡在 02 / 05，`03-17-07Z` `m1-s4` 卡在 17 的"reply grew"超时；探针包提交 `6f6a0f0-dirty` 与 `5389396-dirty`） | 无需处理 |
| M2A7-IR-O02 | P3 | 归档 `03-24-38Z-m2-a7` 的 4 张图是 WebKit 网页快照，`report.md` 每步都写 `screencapture` 失败、`document.hasFocus(): false`；本审核的重跑相同 | 与 A2-6 的 `M2A6-IR-O05` 同类，runs README 第 8 行已说明；不另改 |
| M2A7-IR-O03 | — | `m2-a7` 第一次归档（`03-04-38Z`，探针包 `6f6a0f0-dirty`）的组头"运行 · 11:04:46已结束"正是 `M2-L14` 的证据；`4f4ebe8` 之后的归档有分隔 | 无需处理 |
| M2A7-IR-O04 | — | 本切片没有改 Go；Go build / vet / test 仍按要求在本地 Core 上跑过，全部通过 | 无需处理 |
| M2A7-IR-O05 | P3 | VoiceOver 读出（运行组名称、列表选择）为 OWNER_CHECK，本审核无法核对 | 留 Owner |

## 5. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 类型（开始 / 修复后） | `cd frontend && npx tsc --noEmit` | 退出码 0 / 0 |
| 构建（开始 / 修复后） | `cd frontend && npm run build` | 通过（15.3 s / 14.3 s；chunk 大小警告是既有的） |
| Vitest 全量（`9baa42c`） | `cd frontend && npx vitest run` | **143 文件 / 1077 项通过** |
| Vitest 全量（修复后，`7b23937`） | 同上 | **143 文件 / 1083 项通过**（新增 6 项） |
| Vitest 时间线（修复后） | `npx vitest run src/components/timeline` | 3 文件 / 49 项通过 |
| Playwright | `CI=1 npx playwright test -c node_modules/.cache/pw-local.config.mjs visual-tests/timeline.spec.ts`（配置是实现者工作树那份的副本，根目录换成本工作树、端口 34377） | **4 passed**（修复后的树）；全量 Playwright 未跑 |
| Go | `LCX_CORE_SOURCE=…/wt/core-req-02-host-file-read scripts/with-local-core.sh go build ./...`、`… go vet ./...`、`… go test -timeout 600s ./...` | 通过；`ok …/LumenCortex-Desktop 14.7s`、`ok …/internal/backend 53.0s` |
| 探针构建 | `… scripts/with-local-core.sh scripts/build-probe-macos.sh` | 通过；`commit 7b23937…-dirty`（未提交的只有文档）、`core (devel) (runtime 0.1.4-preview)`、自检 ok |
| 打包应用 `m2-a7` | 先 `pgrep -fl "LumenCortex Desktop Probe"`（无）；`node scripts/ui-probe/run.mjs --scenario scripts/ui-probe/scenarios/m2-a7 --app "build/probe/LumenCortex Desktop Probe.app"` | **6 / 6**，归档 [`2026-11-28T03-51-44Z-m2-a7`](../../verification/runs/2026-11-28T03-51-44Z-m2-a7/report.md)：步骤 04 `contentStatus` `bounded_transcript`，快照可见有界句与 Lucide 箭头；步骤 05 `requests {before 1, pausedAt 1, after 1}`、边界 `AfterModelCall` 第 1 步；步骤 06 `completed` |
| 计数核对 | `grep -cE '^\s*it\('` 三份时间线测试；逐名比较 `fcf946e` 的 `AgentHubPanel.test.tsx` 与 `9baa42c` 的 `TimelineView.test.tsx` | 见 `O01` |
| 时间比较反例 | `node -e` 比较 `"2026-11-28T10:00:05.1Z".localeCompare("…05.12Z")`、`"…05Z".localeCompare("…05.3Z")` | 都为 1（前者被排在后面） |
