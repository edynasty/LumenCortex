# D4-1（时间线里的 Agent 执行调试）— 独立审核报告

> 审核者：`D41Review`（没有参与 D4-1 与 `M4-L01`–`M4-L03` 的实现）。
> 运行时报告的模型：`local-anthropic/combo/claude-opus-5-5`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-d4-1`，分支 `review/desktop-2.0-d4-1`，起始 `c10e2d8`。
> 修复提交 `c20a251`（`D41-IR-F01`）、`8a1eb25`（`F02`）、`14591be`（`F03`）排在本报告之前；本报告与归档运行、台账、ACCEPTANCE §1.6 一起提交。

## 1. 范围

被审核的区间是 `9dac4ac..c10e2d8`（分支 `feat/desktop-2.0-harness-views`）：

- `49f3a4b` feat(debug) D4-1：`components/timeline/AgentDebug.tsx`（`useRunDebug`、`AgentPauseBar`、`PauseNextToggle`、`PausePoints`）、`agent-debug-copy.ts`、`AgentDetail.tsx`、`timeline.css`；`lib/agent-pause-points.ts` 及测试；启动路径 `app/hooks/useAgentActions.ts`、`lib/workflow-gate.ts`；`primitives/ContextMenu.tsx`（`className`、`at.endX`）、`icons.ts`（`step`）；`app-copy.ts`；删除 `inspector/AgentDebuggerControls.tsx`，`ProgramDebugPanel` 换词；视觉夹具；`visual-tests/timeline.spec.ts`
- `314e1f0` 文档：module-4-debug DESIGN / IMPLEMENTATION / 截图
- `c002242` `M4-L01`（`coreTime`）、`68f3cc2` `M4-L03`（过期提示文字）
- `e7e6b25` 探针 `scenarios/m4-d1/`（14 步，一次重启）与 `m2-a7` 05 / 06（`M4-L02`）
- `24a5b44`、`c10e2d8` 文档：module-4-debug ACCEPTANCE、`ACCEPTANCE_MATRIX`、`LC_DESKTOP_ACCEPTANCE_CRITERIA`（`AC-D-11` / `12`）、`REVIEW_LEDGER` 模块 4、`verification/runs/`、`harness-integration/PLAN.md` §3

对照的 Core（只读）：`wt/core-req-02-host-file-read`（HEAD `6180347`，`b21049c` 系 + CORE-REQ-02）：`internal/agent/debug_control.go`（快照、`Boundary` 的原因计算、`Command`、`ErrDebugStale` 文本、`copyBreakpoints` 的上限与校验）、`runtime/agent_debugger.go`（`AgentDebugSnapshot` 无运行时为 `inactive`、`ControlAgentDebug` 的运行 ID / 修订号检查）、`runtime/hub_control.go`（`HubAgent` 字段与 `StartedAt`、`step` 的 `unit` → `step_*`、`hubDebug` 的过期映射、`noteDebugState` 每次停下都写 `run_pauses` 并清除于继续）、`internal/session/hub.go`（`RunPause` 的 JSON 形状）。

没有修改：Core、实现者工作树 `wt/desktop-2.0-ide-editor`、其他工作树；`go.mod` 保持 `v0.1.4`（Go 命令与探针构建经 `scripts/with-local-core.sh`，之后 `git diff --quiet go.mod go.sum` 成立）。没有推送、合并、打标签。按实现者的通知，`DESIGN_DECISIONS.md`（`LC-D18` 行）与 `docs/architecture.md` 由实现者在其分支修，本分支不动。

**结论：PASSED WITH FIXES。** 没有 P0 / P1。一条 P2（`F01`：最小窗口高度下"单步到"菜单盖住分体按钮，再点 `⌄` 会发出一次单步）与两条 P3（`F02` 删除会话不清暂停点；`F03` 验收记录引用的测试与所述不符、设计要求的"删除发整表"无测试）已复现、修复、给出红 / 绿；修复后打包重跑 `m4-d1` 14 / 14、`m2-a7` 6 / 6。其余契约逐条核对通过（§2）。

## 2. 核对结果

| 契约 | 核对 | 结论 |
|---|---|---|
| 边界条的位置与原因 | Core 的原因只有 `pause`、`step_agent/model/tool/turn` 与命中断点的 ID（`debug_control.go` `Boundary`）；`pauseOnStart` 在 `NewDebugControl` 里置 `pause_requested`，停下时原因 `pause`——"按请求暂停"同时覆盖两者成立。`pauseReasonWord` 先用 Hub 的 `paused.reason`（只在 `paused.runId === runId` 时），再退到快照；Core 每次停下都重写 `run_pauses`（`noteDebugState`），所以单步后的原因是新的（打包 07：`step_tool`）。未知 ID 写"不是本机设置的暂停点"（Vitest "says a stop at a pause point this machine did not set…"）。事件词表 10 种与 `ValidDebugEvent` 一致，中英齐 | 通过（`O03`） |
| `interrupted(paused)` | 只有 `!Live && Paused && Interrupted` 时 Core 报它；`held` 要求 `agent.live`，所以没有边界条、没有单步，写"运行已随应用退出结束……"，不读快照（Vitest "offers no steps for a pause whose run ended with the app"） | 通过 |
| 单步走 Hub `step` | `hub.command(id, "step", { unit })`，`useAgentHub.command` 带视图的 `runId` 与 `expectedRevision`；Core 把 `agent/model/tool/turn` 映射为 `step_*`、空值为 `model`；过期 → `stale_revision` → 提示 + `scheduleRefresh()`，不重发。四种 `unit` 现在都有测试（`F03`） | 通过 |
| 暂停点：存储 | `lcx-agent-debug`；读时逐项校验（ID 非空、≤128、不重复、事件合法；工具只在工具类事件保留、≤128）；每会话 ≤64（Core `copyBreakpoints` 上限 64）；≤64 个会话按 `usedAt` 丢最旧；写失败不报错。`pp-<uuid>` 39 字符 < 128 | 通过（`usedAt` 只随编辑更新，`O06`；删除见 `F02`） |
| 暂停点：合并进启动 | `useAgentActions` 的启动、继续、新建后启动、评审反馈、改写后继续与 `workflow-gate` 都经 `startAgentRun` / `continueAgentRun`（`grep bridge.startAgent\|bridge.continueAgent` 只剩这两个函数）；整表（含 `enabled:false`）进 `debug.breakpoints`；Go 侧 `AgentConfig.Debug` 原样进 Core（`internal/backend/runtime.go:77`、`:446`）；没有计划时 config 原样返回，普通发送不受影响；`pauseNext` 只在桥接调用成功后清（失败保留，有测试） | 通过 |
| 暂停点：运行中 | 编辑后整表经 `ControlAgentDebug{action:"breakpoints"}`，带快照的 `runId` / `revision`（与 Hub 视图修订号同一计数，`hub_control.go` `Revision`）；过期写 `hubCommandStale`、重读快照与视图，不重发（Core 的 `ErrDebugStale` 文本含 `stale`）；增、删（`F03` 补测试）、启停都发整表 | 通过 |
| 不一致与"清除" | 只比较已启用的点（ID、事件、工具）；Core 表里带 `once` / `agent` / `conditions` 的点算差异；保存的表有启用的点 →"应用到本次运行"，否则 →"清除"（发保存的表：全是关掉的点或空表，两者对 Core 都是"不停"）；Desktop 不自动发 | 通过（措辞的一个边角见 `O01`） |
| 启动路径不回归 | 全量 Vitest；Playwright `sessions-batch`、`ide-agent-panel`；打包 `m4-d1` 03 / 10 / 11（从对话发出的普通跟进） | 通过 |
| `ContextMenu` `option-menu` | `aria-haspopup="menu"`、`aria-expanded` 随开合；回车打开、焦点到第一项、`↓` 移动、`Esc` 关闭并回到 `⌄`（Playwright 1440 × 900 / 1440 × 540 / 560 × 540 / 560 × 900 / 768 × 540 实测，560 的覆盖层里 `Esc` 只关菜单）；宽 300、说明行不截断（打包 05）；右侧放不下时以按钮右缘为终点。向上翻转时盖住按钮 | `F01` 已修 |
| `M4-L01` `coreTime` | 改动的视图里 Core 的可选时间只有 `HubAgent.startedAt`（Go `time.Time` + `omitempty`），已用 `coreTime`；`message.createdAt`、`lease.expiresAt`、事件 `at` 都是 Core 必填；`paused.pausedAt` 不渲染。归档快照 `04-29-06Z-m4-d1/14-after-restart.png` 可见"启动于 08:05:43"，修复后打包 14 写"—" | 通过 |
| `M4-L02` / `L03` | `m2-a7` 05 / 06 到边界条里找"继续"并断言动作行没有"暂停"；过期提示中英都写"已重新读取"，而 `useAgentHub` 与 `PausePoints` 确实在过期后重读 | 通过 |
| Desktop 不重复运行时逻辑 | 原因、边界、单步语义都取自 Core；Desktop 只做词表、保存与比较；不轮询（旧控件 500 ms 轮询已删） | 通过 |
| 中英文案 / 架构 | `AppCopy` 为两语联合类型，`tsc` 通过；`dbg*` 两语齐；`AgentDebug.tsx` 218 行（修复后 219）、`AgentDetail.tsx` 191 行（< 350）；全量 Vitest 含架构测试通过 | 通过 |
| 文档数字 | `m4-d1` 两次 14 / 14、`m2-a7` 失败在 05（4 / 5 ok）后 6 / 6、19 个回归场景的步数逐个与 `report.md` 相符；探针包提交与 `builtAt` 相符；矩阵 48 + 10 + 11 + 1 + 82 = 152；实现者的 1097 项与本审核起点同数；Playwright 三份 15 项与本审核同数 | 通过（`AC-D-02` 的引用见 `F03`） |

## 3. 发现

| ID | 严重度 | 触发 / 影响 | 复现 | 根因 | 修复 | 红 / 绿 | 提交 |
|---|---|---|---|---|---|---|---|
| D41-IR-F01 | P2 | 窗口高度 540（`main.go` `MinHeight`）、1440 宽时分体按钮在 y 331–357；菜单约 197 高放不下，向上翻转后落在 y 164–361，盖住整个分体按钮（560 × 540、768 × 540 同样）。DESIGN §2.1 写"始终在按钮下方"。打开后再点 `⌄`（常见的"再点一次收起"）时，按下先轻触关闭菜单——但按下的位置是菜单项"下一次请求之前"，于是向 Core 发出 `step turn`，运行多走到下一次模型请求 | Playwright（审核时的临时用例，修复前）：`elementFromPoint(⌄ 中心)` 命中 `Next request…` 菜单项；修复后为 `none` | `ContextMenu` 向上翻转以 `at.y`（按钮下方 4 px）为终点；`at.endX` 只处理了水平方向 | `ContextMenu` 增加可选 `at.endY`（控件上缘：向上翻转时以它为终点，与 `endX` 对称）；`AgentPauseBar` 传 `rect.top - 4`；DESIGN §2.1、IMPLEMENTATION 同步 | 红：Vitest "keeps a menu opened from a control clear of it…" `Expected "126px" / Received "160px"`；Playwright "the step menu opens above the split button when there is no room under it" `Expected <= 331.14 / Received 361.33`。绿：两者通过；`timeline.spec.ts` 6 / 6 | `c20a251` |
| D41-IR-F02 | P3 | 删除一个有暂停点（或打开了"下一轮开始时暂停"）的会话后，它的计划仍留在 `lcx-agent-debug`，占 64 个会话名额之一；DESIGN §2.3 写"会话删除后其暂停点随之清除" | Vitest "forgets the pause points of every deleted session, and only theirs" | 存储没有删除入口，删除流程也没有调用 | `agent-pause-points.ts` `forgetPausePlans(ids)`；`useSessionMaintenanceActions.completeWorktreeCleanup` 对 Core 报告删除的会话（含子会话）调用；DESIGN §2.3 改为实际做法（Desktop 之外删除的会话由 64 个上限兜底） | 红：`pausePlan("session-1")` 仍有 `pp-1`（`- Expected + Received`）；绿：通过 | `8a1eb25` |
| D41-IR-F03 | P3 | ACCEPTANCE §1.2 `AC-D-02` 的自动化一栏称所引测试覆盖"四种单步各自的 `unit`"；DESIGN §2.9 要求"暂停点增删发整表"的测试 | `git show c10e2d8:frontend/src/components/timeline/TimelineView.test.tsx \| grep -n "unit:"` 只有 `unit: "tool"`（429、430 行）；`grep "dbgPointRemove"` 无结果 | 记录写过了测试 | 新增 "sends each step with its own unit: next boundary is agent, the menu's are model, tool and turn" 与 "removes a pause point and sends the live run the rest of the table"；ACCEPTANCE 引用它们 | 文档不符的红是上面的 `grep`；两项新测试在原实现上直接通过（实现是对的，缺的是证据） | `14591be` |

## 4. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 处置 / 建议 |
|---|---|---|---|
| D41-IR-O01 | P3 | 运行中关掉一个本机设的点而发送失败（修订号过期）时，保存的表只剩关掉的点、运行的表里它还开着：提示写"这次运行带着 1 个不是本机设置的暂停点。清除"——点其实是本机设的。动作（发保存的表）是对的，只有措辞不准；设计 §2.3 的两种说法没有涵盖这种状态 | 记录。需要时把 ID 在保存表里出现的点另说为"本机已关、这次运行仍开着" |
| D41-IR-O02 | — | DESIGN §2.3 写事件选择"按 Before/After 分组"；实现是按运行经过的顺序平铺 10 项（`ToolFailure` / `PermissionDenied` / `WorkflowTransition` 不属于两组之一） | 记录；分组方式待设计说明后再做 |
| D41-IR-O03 | — | DESIGN §2.1 说未知原因写"暂停点"，§2.4 说其他原因原样显示 Core 的字符串。Core 现有的原因只有 `pause`、`step_*` 与断点 ID，所以实现（一律当作别处设的暂停点）今天两者等价 | 记录；Core 增加新的原因种类时按 §2.4 处理 |
| D41-IR-O04 | — | §1 表里"运行和调试"视图的"Agent"小节（双栖，`RC-NEW-02`）不在 D4-1 内；该视图随 D4-2 出现 | 无需处理 |
| D41-IR-O05 | — | `DESIGN_DECISIONS.md` 没有 `LC-D18` 行（DESIGN、IMPLEMENTATION、PLAN 都引用它） | 实现者已认领并在其分支修复（含 `docs/architecture.md` 的调试章节）；本分支不改，待其提交后核对 |
| D41-IR-O06 | — | 64 个会话的淘汰按 `usedAt`，它只在编辑与"下一轮开始时暂停"被取走时更新，不随每次带着暂停点启动更新；DESIGN 原写"最久未用" | 已在 `F02` 的提交里把 DESIGN 改为"最久未改"，与实现一致 |
| D41-IR-O07 | P3 | 归档与本审核重跑的图都是 WebKit 网页快照：`report.md` 每步写 `screencapture` 失败、`document.hasFocus(): false`；真实输入只有步骤 04、06 的两次鼠标点击，其余为 DOM 点击（ACCEPTANCE §1.1 如实写了） | 与 `M2A7-IR-O02` 同类；不另改 |
| D41-IR-O08 | — | 打包快照里根 Agent 的"用量"写"0 Token · 8 次请求"，时间线的用量行写"≈13,861 Token · 2 次请求"：Hub 的 `spend` 投影（`sessionUsage`）与事件不同源。`tlUsage` 只改了单复数，不是本区间引入 | 记录，不属本区间 |

## 5. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 类型（起点 / 修复后） | `cd frontend && npx tsc --noEmit -p .` | 通过 / 通过 |
| Vitest 全量（起点 `c10e2d8`） | `cd frontend && npx vitest run` | **144 文件 / 1097 项通过** |
| Vitest 全量（修复后 `14591be`） | 同上 | **144 文件 / 1101 项通过**（新增 4 项） |
| Playwright（起点） | `CI=1 npx playwright test -c playwright.review.config.ts visual-tests/timeline.spec.ts`（配置是仓库 `playwright.config.ts` 的未提交副本，端口 34391，`npx vite --port 34391 --strictPort`） | 5 passed |
| Playwright（修复后） | 同上，`timeline.spec.ts sessions-batch.spec.ts ide-agent-panel.spec.ts` | **16 passed** |
| Playwright 全量（修复后） | `CI=1 npx playwright test -c playwright.review.config.ts` | 224 passed / 2 failed（`workspace-modes.spec.ts` 的 Explorer 与 Search，与探针构建同时运行）；随后单独重跑 `workspace-modes.spec.ts` **15 passed** |
| Playwright 菜单与键盘探查 | 临时用例（已删除）：1440 × 900 / 1440 × 540 / 560 × 540 / 560 × 900 / 768 × 540 打开"单步到"、`↓`、`Esc` | 见 §2 与 `F01` |
| Go | `LCX_CORE_SOURCE=$HOME/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read scripts/with-local-core.sh bash -c 'go build ./... && go vet ./... && go test -count=1 ./internal/backend/...'` | 通过；`ok …/internal/backend 55.4s`；之后 `git diff --quiet go.mod go.sum` 成立 |
| 探针构建 | `LCX_CORE_SOURCE=… scripts/with-local-core.sh scripts/build-probe-macos.sh` | 通过；`commit 14591be…-dirty`（只有 Wails 构建删掉的 `frontend/dist/.keep`，构建后已恢复）、`core (devel) (runtime 0.1.4-preview)`、`builtAt 05:08:10Z`、自检 ok |
| 打包应用 `m4-d1` | 先确认没有探针在跑；`node scripts/ui-probe/run.mjs --scenario scripts/ui-probe/scenarios/m4-d1 --app "build/probe/LumenCortex Desktop Probe.app"` | **14 / 14**，归档 [`2026-11-28T05-09-51Z-m4-d1`](../../verification/runs/2026-11-28T05-09-51Z-m4-d1/report.md)：05 菜单 995–1295、上缘 353，在分体按钮（下缘 349）之下，`aria-expanded="true"`；08 修订号 4 → 5，过期后重读；14"启动于"为"—" |
| 打包应用 `m2-a7` | 同上，`--scenario scripts/ui-probe/scenarios/m2-a7` | **6 / 6**，归档 [`2026-11-28T05-10-30Z-m2-a7`](../../verification/runs/2026-11-28T05-10-30Z-m2-a7/report.md) |
| 归档核对 | `jq` 读 `2026-11-28T04-*` 各 `report.json` 的 `result`、步数、`bundleVersion.commit` / `builtAt`；查看 `04-29-06Z-m4-d1/14-after-restart.png` | 与 ACCEPTANCE §1.4、runs README 相符（§2 末行） |

## 6. 局限（需要 Owner 在打包应用里确认）

- 真实键盘：`Tab` 到 `⌄`、`↩` / `Space` 打开、`↑↓`、`Esc` 回焦——本审核只在 Chromium 里按键，打包应用里没有真实按键。
- VoiceOver：边界条分组"Agent 停住的位置"、位置与原因的朗读，`⌄`"单步到"的展开 / 收起。
- 最小窗口高度下菜单在按钮上方展开的观感（`F01` 的修复只在 Chromium 与单元测试里验证；打包重跑是 1440 × 900，菜单在下方）。
- 删除会话后暂停点被清除（`F02`）没有打包场景覆盖，只有组件级测试。
- 边界条与菜单的深浅两色观感、出现动效；560 / 768 宽窗口里的边界条只在 Chromium 里看过。

## 7. 结论

**PASSED WITH FIXES。** `D41-IR-F01`（P2）、`F02`（P3）、`F03`（P3）已在 `review/desktop-2.0-d4-1` 上修复并给出红 / 绿；观察 `O01`–`O08` 不阻塞。合并前请实现者拣选 `c20a251`、`8a1eb25`、`14591be` 与本报告提交，并在其 `LC-D18` 修复提交后核对 `O05`。
