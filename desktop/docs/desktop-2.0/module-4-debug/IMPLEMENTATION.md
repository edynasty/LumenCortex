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
