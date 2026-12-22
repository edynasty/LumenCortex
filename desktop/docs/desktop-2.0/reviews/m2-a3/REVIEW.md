# A2-3（Focus Pulse 收件箱）— 独立审核报告

> 审核者：`M2A3IndependentReview`（没有参与 A2-3 的实现）。
> 运行时报告的模型：`local/combo/deepseek-v4.1-flash`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-m2a3`，分支 `review/desktop-2.0-m2-a3`，起始 `8e75bc1`（`feat/desktop-2.0-workbench` 的复制）。
> 四个修复提交排在本分支 HEAD 之前：`036093e`（闸门行的残留状态）、`9635123`（徽标关闭时的焦点）、`6a6570e`（记录更正）、`4a41108`（探针构建生成物的忽略规则）；随后是本报告所在的提交。

## 1. 范围

被审核的区间是 `e9aade4..8e75bc1`：`50f46e3`（探针场景 `m2-a3` 与只在 `uiprobe` 构建里的 `ProbeStartWithWorkflow`）、`56f218c`（收件箱实现）、`8e75bc1`（验收记录、运行记录、场景加一步看板）。

- `frontend/src/workbench/mode/{ModeSwitch.tsx,mode-switch.css,ModeSwitch.test.tsx}`：徽标成为单选组之后的独立按钮
- `frontend/src/app/{TitleModeSwitch.tsx,WorkspaceChrome.tsx,WorkspaceView.tsx}`、`frontend/src/app/hooks/{useNeedsYou.ts,useAgentActions.ts}`
- `frontend/src/components/sessions/{PulseInbox.tsx,PulseInbox.test.tsx,pulse-inbox.css,NeedsYouRow.tsx,SessionBriefRow.tsx,brief-row.css,useGateApprovals.ts,useKeepRowFocus.ts,sessions-model.ts}`、`frontend/src/components/home/HomeSections.tsx`
- `frontend/src/lib/{workflow-gate.ts,workflow-gate.test.ts}`、`frontend/src/lib/i18n/app-copy.ts`
- `frontend/visual-tests/workspace-modes.spec.ts`、`frontend/design-lab/inbox-screens.lab.ts`
- 探针：`internal/backend/runtime_uiprobe.go`、`uiprobe.go`、`scripts/ui-probe/scenarios/m2-a3/`（7 步）
- 记录：`docs/desktop-2.0/module-2-agents/{DESIGN.md §5/§9/§11,IMPLEMENTATION.md §8,ACCEPTANCE.md §5}`、`docs/desktop-2.0/ACCEPTANCE_MATRIX.md`、`docs/desktop-2.0/verification/runs/2026-11-27T12-2*`、`screenshots/README.md`

对照的契约：[DESIGN.md](../../module-2-agents/DESIGN.md) §5、§9、§11；[IMPLEMENTATION.md](../../module-2-agents/IMPLEMENTATION.md) §8；[ACCEPTANCE.md](../../module-2-agents/ACCEPTANCE.md) §5；[ACCEPTANCE_MATRIX.md](../../ACCEPTANCE_MATRIX.md)；`AGENTS.md`（前端强制规则、宽度 1440 / 1180 / 820 / 560、深浅两套）；[REVIEW_LEDGER.md](../REVIEW_LEDGER.md) 的严重度定义（P0 数据丢失 / 安全；P1 很可能出现的错误行为；P2 边界情况下的错误或有实际成本的可维护性问题；P3 轻微）。

没有修改：Core（任何工作树；`go.mod` 的 `v0.1.4` 与 `go.sum` 未动）、主实现工作树 `wt/desktop-2.0-workbench`、其它工作树、`REVIEW_LEDGER.md`。没有推送、合并、打标签、rebase。`CORE-F-GATE-EQ` 属 Core 仓库，不在本审核范围。

**结论：PASS WITH FIXES。** 两个代码缺陷（`M2A3-IR-F01` 为我在未修代码上复现的 P2，`M2A3-IR-F02` 为 P3）与两处记录 / 仓库卫生问题（`F03`、`F04`，均 P3）已在本分支修复并给出红 / 绿；契约项与记录其余部分经核对成立，另有五个观察项（P3，未修，理由见 §5）。

## 2. 行为核对（任务清单逐项）

| 要求 | 结果 | 证据 |
|---|---|---|
| 确认并继续只在 Core 报告没有剩余人工闸门时启动运行 | 通过 | `lib/workflow-gate.ts` 的 `approveGateAndContinue`：`ApproveWorkflowGate` → 只把 `type === "human"` 的 `pendingGates` 当作剩余闸门（条件闸门交给 Core）→ 为空时才 `startAgent`。`workflow-gate.test.ts` 4 项 + `PulseInbox.test.tsx` 的确认路径；我的探针 `m2-a3` 步骤 05 → 06：确认前摘要有一个人工闸门、确认后为零，会话跑到 `completed` |
| 重复点击不重复触发 | 通过 | `inFlight` ref 同步加锁 + `aria-disabled` + `pointer-events: none`（`.brief-item > .btn[aria-disabled="true"]`）；组件测试连点两次只调用一次 `ApproveWorkflowGate`；探针步骤 05 的真实点击与 06 的 `events` 记录一致 |
| 确认失败与启动失败区分 | 通过 | `failure.approved` 取自 `left !== null`（确认已生效 ⟺ 已收到 Core 的摘要）；文案两种："确认失败：…" 与 "已确认，但没能继续运行：…"；两种都有组件测试 |
| Escape / 轻关闭 / 焦点交回 | 通过（另修 `M2A3-IR-F02`） | Escape 由弹出层的 `onKeyDown`（`isComposing` 时忽略）→ 关闭后 `requestAnimationFrame` 交回焦点（`PulseInbox.test.tsx`、探针 07 落在当前模式的分段上）；轻关闭沿用 `useLightDismiss`（point 外面 / 焦点离开），焦点留在它去的地方，与 module-1 §8.3 一致。**用徽标自己再点一次关闭**时原本把焦点丢到页面上，见 `F02`（已修） |
| 徽标按钮的可访问名、`aria-expanded`、在单选组之外、键盘可达 | 通过 | `ModeSwitch.test.tsx` 断言按钮在 `radiogroup` 之外、`aria-haspopup="dialog"`、`aria-expanded` 跟随 `pulseOpen`、没有等待项时不出现；`workspace-modes.spec.ts` @1440 / @560 用可达名 `"Agents, 2 waiting: … Open inbox"`；探针 04 的 `inGroup=false`、`covers=true`、`topAtCentre=true`。DOM 顺序在单选组之后 → 单选组的一个 Tab 停靠点之后就是它；标题行 28 高、同一中线由 `responsive.spec.ts` / `titlebar-drag.spec.ts`（本次 51 项）约束 |
| 收件箱列表 = 侧栏"需要你"组（同源、含子会话） | 同源、同集合；顺序不同（见 `F03`、`O01`） | 以 9 个会话的夹具（父会话、停在闸门的子会话、归档的闸门会话、归档的子会话、未知状态、失败、已中断、运行中的子会话）比对 `needsYouEntries(sessionEntries(…))` 与 `buildSidebarGroups(…).attention`：集合逐一相同（归档项两边都不算、"需要你"的子会话两边都算）。顺序：收件箱按 DESIGN §5 是 Pulse 的（等待确认 → 失败 → 已中断，同类最近活动在前），侧栏组是 Core 的最近活动序。原 IMPLEMENTATION §8.1 称"同一顺序"且引用不存在的 `attentionEntries`，已更正 |
| 窄窗（560）在窗口内侧 | 通过 | 位置 = `min(400, 视口宽 − 16)` + 水平夹取（`PulseInbox` 的 `place()` 用 `getBoundingClientRect`）；`workspace-modes.spec.ts` @560 断言左 ≥ 8、右 ≤ 552、在徽标下方；夹具截图 `inbox-560-{dark,light}.png` |
| 减少动态效果下不淡出 | 通过（未逐帧测量） | `styles/tokens.css` 在 `prefers-reduced-motion: reduce` 下把 `--dur-*` 压到 1ms 并 `transition-duration: 0s !important`，`.brief-item.is-leaving` 的 `opacity` 立即生效；`workspace-modes.spec.ts` 的 Playwright 配置本来就跑在 `reducedMotion: "reduce"` 下且 51 项通过。见 §7 限制 |
| 不暴露隐藏推理或秘密 | 通过 | 行内容只有标题、状态词、Core 的 `error_json` cause 首行（`sessionCause`，既有路径）、闸门标题与"另有 N 个"；没有 reasoning / thinking 字段；探针只记录 DOM 事件与坐标 |
| `ProbeStartWithWorkflow` 只在 `uiprobe` 构建 | 通过（另修 `M2A3-IR-F04`） | `uiprobe.go` 与 `internal/backend/runtime_uiprobe.go` 都有 `//go:build uiprobe`；默认构建的 `TestDefaultBuildHasNoProbe`（反射列举 `*App` 的方法、断言没有 `Probe*` 且 `--version` 无 `probe` 键）在 `go test ./...` 里通过。我实际跑 `scripts/build-probe-macos.sh` 后，`frontend/wailsjs/go/main/App.{js,d.ts}` 里出现该绑定，而仓库没有任何忽略规则 → 见 `F04`（已加 `.gitignore`） |
| 行在"已确认并启动"之后又停在下一个闸门 | **缺陷 `M2A3-IR-F01`**（已修） | 未修时行永久停在 `is-leaving`（`opacity: 0`、`pointer-events: none`）并显示旧闸门名，见 §3.1 |

## 3. 发现

| ID | 严重度 | 触发 | 影响 | 复现 | 根因 | 修复提交 | 红 / 绿 |
|---|---|---|---|---|---|---|---|
| M2A3-IR-F01 | P2 | 在收件箱（或首页"需要你"）就地确认一个闸门并由 Core 启动运行后，同一个会话又停在下一个人工闸门（多闸门工作流：确认的第一个闸门启动运行后，运行在后面的动作里又停下等待人工确认） | 该行的动作状态被永久记成"已启动、正在离开"：行 `opacity: 0`、`pointer-events: none`，看不见也点不到，却仍占着一行、仍计入标题计数与徽标；按钮对已经确认过的旧闸门显示"正在确认…"并 `aria-disabled`，新的闸门无法在收件箱里确认（只能去侧栏 / 全部会话打开会话页）。首页"需要你"用的是同一份 `gates`，同样不可用 | `PulseInbox.test.tsx` 新增第 1 条：确认 `g1` 且 `started=true` 后把会话移回 `waiting_gate`、`updatedAt` 变化、摘要变成 `g2`；断言行不再 `is-leaving`、按钮名为"Approve and continue: Second gate"、不再出现 `First gate` | `useGateApprovals` 的 `actions` 按会话 id 保存、只在"该 id 不再停在闸门"时清理；`key`（`id@updatedAt`）变化只重读摘要，不清"done"动作 | `036093e` | 红：把 `useGateApprovals.ts` 还原成 `8e75bc1`，`npx vitest run src/components/sessions/PulseInbox.test.tsx` → 2 failed / 7 passed（两条新用例都失败）；绿：修复后 9 / 9。修法：一次新读到的是**另一个**闸门时丢掉该动作（"done" 或"失败"都算），读到的仍是它自己的那个闸门时保留（那是确认落地前的读） |
| M2A3-IR-F02 | P3 | 收件箱打开时，用鼠标再点一次徽标把它关掉 | 列表的焦点原本在某一行上；WebKit 不因点击而聚焦按钮，行随列表卸载后焦点落到 `<body>`，键盘 / 读屏的下一个 Tab 从页面开头开始。DESIGN §5 说"关闭后焦点回到徽标"，Escape 与轻关闭都在做，只有这条路径漏了 | 新增 `TitleModeSwitch.test.tsx`：渲染真的 `TitleModeSwitch`，用 `fireEvent.click`（不聚焦，模拟 WebKit）点开徽标 → 焦点在列表行上 → 再点徽标关闭 → 断言焦点在徽标 | `TitleModeSwitch` 的 `onOpenPulse` 只在"开"的一支里设置状态，"关"的一支没有交回焦点 | `9635123` | 红：未修代码 1 failed（`document.activeElement` 为 `<body>`）；绿：1 / 1，且 `ModeSwitch.test.tsx` 11 项同跑 12 / 12 |
| M2A3-IR-F03 | P3（记录） | 核对 IMPLEMENTATION §8 / ACCEPTANCE §5 / ACCEPTANCE_MATRIX §5 的陈述 | 六处陈述与代码 / 记录不符（§3.3 逐条列出）：不存在的函数名 `attentionEntries`；"与侧栏同一顺序"；"Vitest +17 项"（实测 +13）；`fake-model.log` 写作"运行目录外"（实际在运行目录的 `artifacts/` 下且未归档）；"焦点去向没有组件测试"（组件测试有）；矩阵重计数说明与自己的 §3 差额不符 | 见 §3.3 的逐条核对 | 记录先于最终代码 / 计数写定，未逐条对回证据 | `6a6570e` | 只改记录，不改验收状态与矩阵数字（重计后仍为 40 / 10 / 6 / 1 / 88 = 145） |
| M2A3-IR-F04 | P3 | 在任一探针工作树里跑 `wails build` / `scripts/build-probe-macos.sh` | `frontend/wailsjs/go/main/App.{js,d.ts}`、`frontend/package.json.md5`、`build/darwin/Info.plist` 被写进工作树；其中 `App` 绑定含 `ProbeStartWithWorkflow` 等探针方法，而仓库没有忽略它们——一次 `git add -A` 就会把只在探针构建里的接缝提交进正式前端目录 | 在我自己的探针构建后直接看生成物：`grep -n ProbeStartWithWorkflow frontend/wailsjs/go/main/App.d.ts`（第 168 行）与 `git status`（未跟踪）；全历史 `git log -- frontend/wailsjs` 为空（从未被提交过） | `wails build` 的生成物没有列进 `.gitignore`；这条接缝是 A2-3 新增的（之前探针方法也都是生成物，但这次明确要求"只在 `uiprobe` 构建里有"） | `4a41108` | 修复后 `git check-ignore -v frontend/wailsjs/go/main/App.d.ts frontend/package.json.md5 build/darwin/Info.plist` 三条都命中 |

### 3.1 M2A3-IR-F01 的细节

未修代码上的实际输出（`npx vitest run src/components/sessions/PulseInbox.test.tsx`，临时用例，事后删除）：

```text
classes: brief-item has-action is-leaving | text: Goal s1Waiting for approvalFirst gate3w agoApproving…
buttons: ['Goal s1 · Waiting for approval · First gate', 'Approving…: First gate']
```

也就是：行是 `is-leaving`（CSS：`opacity: 0; pointer-events: none`），文字还写着**已经确认过的** `First gate`，按钮存在但 `aria-disabled`。会话本身在 Core 里停在新闸门 `Second gate` 上，侧栏 / 看板 / 徽标仍然把它算作"需要你"。

修复（`036093e`）在"新读到摘要"这一处统一处理，而不是给 `done` 加定时器：`useGateApprovals` 的读取回调在 `setReads` 之后，若该会话上已有的动作记录的是**另一个**闸门 id，就丢掉这条动作（`state` 为 `done` 或带 `failure` 都一样）；若读到的是它自己那个闸门，就保留（那是一次在确认落地之前开始的读，不能把确认按钮拉回来）。同时失败动作也记录它是针对哪个闸门（`gate`），使上面的比较对"确认已生效但启动失败"的残留文案同样成立（新增第 2 条测试）。

为什么按"闸门 id"而不是按 `updatedAt` 判：Core 的 `ApproveWorkflowGate` 会写 Task State、`StartAgent` 再写会话状态，确认前后 `updated_at` 都可能变；把动作绑在时间戳上会在"已确认但启动失败"的文案刚出现时把它清掉。按"下一次读到的闸门是不是同一个"判断，语义正好是 DESIGN §5 的"这一行是关于哪个决定的"。

### 3.2 M2A3-IR-F02 的细节

`TitleModeSwitch` 的打开 / 关闭是同一个按钮的两支。关闭的一支只 `setInbox(null)`，没有像 Escape 那样 `requestAnimationFrame(returnFocus)`。WebKit 点按钮不聚焦它（探针步骤 06 的事件记录也证明按钮被点时不获得焦点），所以列表里那一行被卸载时浏览器把焦点交给 `<body>`。修复：关闭的一支在 `setInbox(null)` 之后 `requestAnimationFrame(() => returnFocus(anchor))`，复用 Escape 已有的"徽标还在就回徽标、徽标已消失就回当前模式的分段"。

### 3.3 M2A3-IR-F03 的逐条核对

| 记录 | 声称 | 实际 |
|---|---|---|
| IMPLEMENTATION §8.1（数据行） | 收件箱条目"与侧栏『需要你』组、Pulse 同一组会话、同一顺序（`attentionEntries`）" | 函数名是 `needsYouEntries`，没有 `attentionEntries`；集合与侧栏相同（含子会话），但顺序是 Pulse 的，侧栏组是 Core 的最近活动序（实测见 §2 第 6 行）。已改为"同一组会话；顺序是 Pulse 的；侧栏保持 Core 的最近活动在前，两者只保证同一组" |
| IMPLEMENTATION §8.4 | Vitest "119 个文件、871 项通过（A2-2 之后 +2 文件、+17 项）" | 119 / 871 本身对（我在 `8e75bc1` 实测同数）；差额实测是 +2 文件 / +13 项：`e9aade4` 的导出树跑出 117 / 858（`git archive` 到 `/tmp`，复用本工作树 `node_modules`）。已改为"对照 `e9aade4` 的 117 个文件、858 项：+2 文件、+13 项" |
| ACCEPTANCE §5.1（第一行） | "运行目录外的 `fake-model.log`（只有一行）" | 它在运行目录里：`/tmp/lcx-ui-probe/2026-11-27T12-27-55-848Z/artifacts/fake-model.log`，一行，`2026-11-27T12:28:05.340Z`（在步骤 06 的真实点击之后，与"整个运行只有 1 次模型请求"一致）；`/tmp` 不归档。已改为运行目录的 `artifacts/` 下、未归档 |
| ACCEPTANCE §5.1（"行离开…焦点"） | "部分（行淡出后离开的组件测试；焦点去向没有组件测试）" | `PulseInbox.test.tsx` 明确断言了两处焦点去向：行离开后焦点到其位置上的行（"approves a gate…"用例末尾）、按钮消失后焦点仍在行上（"…Start that failed"用例）。只有"列表空了焦点移到底部入口"是探针独有。已改为按实际覆盖描述，状态仍是"部分"（那一项还要真实 VoiceOver 等，属 OWNER_CHECK） |
| ACCEPTANCE_MATRIX §5（重计数说明） | "汇总按 §3 重新计数（A2-1 的 AC-A-14…、AC-A-06…此前未计入汇总）" | 数字本身在重计后是对的（见 §4.3）；但旧汇总与旧 §3 的差额是打包 PASS 少 2、仅自动化少 1、未执行多 3，而那两个条目只能解释少 1 / 少 1 / 多 2，剩下的差额无从归因。已改为只陈述可核实的差额与逐行结果，不归因到具体条目 |

四处记录更正后数值不变：矩阵仍 40 / 10 / 6 / 1 / 88 = 145，`AC-A-05` 仍为打包应用 PASS，Vitest 仍 119 文件 / 871 项（`8e75bc1`）。

### 3.4 M2A3-IR-F04 的细节

`scripts/build-probe-macos.sh` 走 `wails build -tags uiprobe`，Wails 会把前端绑定写进 `frontend/wailsjs/`（`App.d.ts` 第 168 行：`export function ProbeStartWithWorkflow(arg1:string,arg2:string):Promise<any>;`）。`.gitignore` 原来只忽略 `/build/bin/`、`frontend/node_modules/`、`frontend/dist/*`、`build/{local,probe,candidates,releases}/` 等；`frontend/wailsjs/`、`frontend/package.json.md5`、`build/darwin/Info.plist` 没有条目，而 `build/darwin/iconfile.icns` 是跟踪的，所以该项只加文件、不加整个目录。正常构建会重新生成不带探针方法的绑定，所以这只是"提交卫生"问题，不是正式构建的行为问题——但它正好是这次要求核实的那条边界。

## 4. 记录核验（声称 vs 证据）

### 4.1 IMPLEMENTATION §8.4 的检查清单

| 检查 | 声称 | 我实测 |
|---|---|---|
| `npx tsc --noEmit` | 通过 | 通过（`8e75bc1` 与修复后各一次） |
| Vitest | 119 文件 / 871 项 | 119 / 871（`8e75bc1`）；本审核 HEAD 120 / 874（`PulseInbox.test.tsx` 2 条 + 新 `TitleModeSwitch.test.tsx` 1 条，+1 文件） |
| Playwright（受影响三个文件） | 51 项通过 | 51 passed（1.5 分钟；`workspace-modes` / `responsive` / `titlebar-drag`，其中 `workspace-modes` 的收件箱流程 @1440 / @560 在内） |
| Go | `go vet ./...`、`go vet -tags uiprobe ./...`、`go test ./...` | 三者都通过；另 `go test -tags uiprobe -run 'TestProbe|TestDefaultBuild' ./...` 也通过 |
| 打包应用探针 | 见 ACCEPTANCE §5 | 我自己在 HEAD 上重建探针包（`6a6570e`）并重跑：`m2-a3` 7 / 7、`smoke` 5 / 5（§6） |

### 4.2 运行记录

- `2026-11-27T12-2*` 的归档批：`12-22-19Z-smoke` 5/5、`…12-22-24Z-m1-s0` 26/26、`…12-22-59Z-m1-s2` 8/8、`…12-23-08Z-m1-s2r` 24/24、`…12-23-26Z-m1-r3` 16/16、`…12-23-48Z-m1-s3` 13/13、`…12-24-14Z-m1-s4` 22/22、`…12-24-52Z-m1-s5` 5/5、`…12-25-32Z-m3-panel` 14/14、`…12-25-57Z-m2-a1` 13/13、`…12-26-23Z-m2-a2` 8/8，合计 **154 步**。ACCEPTANCE §5.3 的"全部 160 步"另含那次未归档的 6 步 `m2-a3`（154 + 6 = 160），文字里已说明它"未归档"，一致。
- `2026-11-27T12-27-55Z-m2-a3`：`report.json` 的 `result: pass`、7 个 step 的 `ok` 全为 true、`bundleVersion.commit` 为 `56f218c19c2f…`（probe: true、core v0.1.4）；步骤 03 `column is-attention / phase gate`、步骤 07 `is-completed / completed` 且 `sidebarAttention 0`、`homeNeedsYou false`。窗口截图仍因执行进程没有屏幕录制权限失败，WebKit 快照 5 张都在，与报告一致。

### 4.3 ACCEPTANCE_MATRIX 的逐行重计数

我用 §3 的行逐条点算（`01–10` 这类区间按项数展开）：

- 打包应用 PASS：V 1 + S 7（01、03、04、05、06、07、10）+ T 10（01–10）+ N 6（01、02、03、04、06、07）+ A 2（05、14）+ G 4 + I 6（25–30）+ X 1（02）+ P 3（01、02、04） = **40**
- 仅自动化 PASS：S 1（09）+ T 3（11、12、17）+ A 1（06）+ I 1（31）+ M 3（01–03）+ P 1（03） = **10**
- 部分：T 1（16）+ N 1（05）+ G 2（05、06）+ M 1（04）+ X 1（01） = **6**
- 只剩 OWNER_CHECK：X 1（03） = **1**
- 未执行：V 6 + S 2 + T 3 + N 1 + A 12 + G 1 + I 24 + R 8 + D 10 + M 2 + X 4 + P 5 + B 10 = **88**

合计 40 + 10 + 6 + 1 + 88 = **145**，与 `LC_DESKTOP_ACCEPTANCE_CRITERIA.md` 里 13 个系列的条目数（同一脚本点算 145）一致。旧汇总 37 / 9 / 7 / 1 / 91 与它自己的 §3 相差（PASS −2、自动 −1、未执行 +3、部分相同），本次重计后一致（说明见 `F03`）。

`AC-A-05` 的证据：`AC-A-05` 要求"未开始 → 运行中 → 等待放行 → 已完成"依次换列、且卡片不可拖动。归档的打包应用证据是"运行中 → 已结束"（`m2-a1/05`）与"停在闸门 → 确认后已结束"（`m2-a3/03` 与 `/07`）；另外两态（待启动、进行中）在同批运行的列里都出现过（`m2-a1/04`），但**没有一次运行把同一张卡片依次走过四态**。矩阵与模块记录都把实际跑到的两次换列写明，没有虚报；这一条我按观察项 `O04` 记录，不擅自改状态。

## 5. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 为什么不修 / 建议 |
|---|---|---|---|
| M2A3-IR-O01 | P3 | 收件箱与侧栏"需要你"组对**同一组**会话给出不同顺序：收件箱按 Pulse 的（等待确认 → 失败 → 已中断，同类最近活动在前），侧栏组按 Core 的最近活动序。实测夹具 `[failed-new(30s), gate-old, failed-old, gate-new]` 在侧栏里就是这个序，在收件箱里是 `[gate-new, gate-old, failed-new, failed-old]` | DESIGN §5 明确要求收件箱按 Pulse 序，且只要求"四处是同一个数据源（§2）"；§2 没有给侧栏组规定顺序，改成 Pulse 序会动 A2-1/A2-2 的界面。记录里"同一顺序"的说法已更正（`F03`）。若 Owner 希望三处同序，应作为 A2-1/A2-2 的一个设计决定 |
| M2A3-IR-O02 | P3 | `useNeedsYou` 在 `WorkspaceView` 里无条件挂载，所以每个停在闸门的会话都会在它的 `updatedAt` 变化时读一次 `GetWorkflowSummary`，哪怕当前既不在首页也不在 Agents 模式。读取上界是"停在闸门的会话数"（实时窗口最多 100），每次变化 N 次本地 IPC | DESIGN §5 接受每行读一次摘要；DESIGN §12 拒绝的是"每张卡片都读"。要按可见性收敛，需要把 `useGateApprovals` 的实例从 `WorkspaceView` 移到展示方（首页 / 收件箱各一个，或加可见性参数），会改动 A2-3 已定的"同一份 gates"共享方式，收益与风险不成比例。记录，不修 |
| M2A3-IR-O03 | P3 | 确认成功后、Core 的状态还没把会话移出"需要你"之前，行一直是 `is-leaving`（`opacity: 0`、`pointer-events: none`）但仍在 DOM 与 Tab 顺序里，读屏也仍能到达它；减少动态效果时这会是一瞬间，正常动效下也是一两百毫秒 | DESIGN §5/§9 指定的就是 `opacity` 淡出、"状态刷新后离开列表"，与实现一致。要把它移出可访问树，得在淡出期间把它从焦点候选里过滤掉（`useKeepRowFocus` 的 `rowSelector` 目前只看 `.brief-row`），会给刚验证过的焦点行为加新分支。记录，不修 |
| M2A3-IR-O04 | P3 | `AC-A-05` 的"打包应用 PASS"由两次真实换列（运行中 → 已结束、闸门 → 确认后已结束）与"待启动 / 进行中卡片在各自列"的同批证据支撑；没有一次打包应用运行把同一张会话依次走过四个状态（见 §4.3） | 矩阵与模块记录都把实际跑到的两次写明了，不属于虚报；补足需要新的探针步骤（例如在同一场景里建会话、启动、停在闸门、确认、跑完），属后续增强，不在本审核擅自改动 |
| M2A3-IR-O05 | P3 | 探针接缝 `ProbeStartWithWorkflow` 直接用 `supervisor.Start` + `agentOptionsFor(AgentConfig{MaxSteps: 4}, nil, "")`，绕过了 `StartAgent` 的 `validPolicy` / `validEffort` 校验；默认构建里不存在该方法（`TestDefaultBuildHasNoProbe`），正式应用也没有写工作流的入口 | 只在 `uiprobe` 构建里、参数是常量、没有生产可达路径；为它加一套与正式入口相同的参数校验会把探针变成第二条启动路径。记录，不修 |

## 6. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 依赖 | `cd frontend && npm ci` | exit 0 |
| 类型 | `cd frontend && npx tsc --noEmit` | 通过（`8e75bc1`、修 `036093e` 后、修 `9635123` 后、最终 HEAD 各一次，0 错误） |
| 单元 / 组件（被审核的 HEAD） | `cd frontend && npx vitest run` | **119 文件 / 871 项通过** |
| 单元 / 组件（区间起点，用来核对差额） | `git archive e9aade4 \| tar -x -C /tmp/a3base` + 复用本工作树的 `node_modules`；`npx vitest run` | **117 文件 / 858 项通过** |
| 单元 / 组件（本审核 HEAD） | 同上 | **120 文件 / 874 项通过** |
| 新增回归红 | 把 `useGateApprovals.ts` 还原成 `8e75bc1`；`npx vitest run src/components/sessions/PulseInbox.test.tsx` | 2 failed / 7 passed（两条新用例） |
| 新增回归绿 | 恢复修复；同一命令 | 9 / 9 |
| 焦点回归红 / 绿 | 未修 `TitleModeSwitch.tsx`；`npx vitest run src/app/TitleModeSwitch.test.tsx` | 红 1 failed（`activeElement` 是 `<body>`）；绿 1 / 1（与 `ModeSwitch.test.tsx` 同跑 12 / 12） |
| Go | `go vet ./...`、`go vet -tags uiprobe ./...`、`go test ./...`、`go test -tags uiprobe -run 'TestProbe\|TestDefaultBuild' ./...` | 全部通过（`internal/backend` 17.951s；探针 tag 下 `no tests to run` 的部分是 `internal/backend`，main 包的 3 条 `TestProbe*` 测试通过（`-v` 各自 PASS）） |
| Playwright（受影响的三个 spec，自有端口 34130） | 临时 `playwright.tmp-review.config.ts`（`webServer` 换成 `npx vite --port 34130 --strictPort`，`reuseExistingServer: false`），`npx playwright test --config=… visual-tests/workspace-modes.spec.ts visual-tests/responsive.spec.ts visual-tests/titlebar-drag.spec.ts`（`env -u CI`） | **51 passed**（1.5 分钟）。34115 上跑的是主实现工作树的 dev server（`CI=true` 会让基础配置拒用已占用端口），我没有用它，也没有停它 |
| 探针包（本工作树自建） | `scripts/build-probe-macos.sh` | 编译、打包、自签、包内自检通过；bundle commit `6a6570e9db5c…`（无 `-dirty`）、`probe: true`、core `v0.1.4`（runtime 0.1.4-preview）；产物 `build/probe/LumenCortex Desktop Probe.app`（gitignore） |
| 探针 `m2-a3` | `node scripts/ui-probe/run.mjs --scenario scripts/ui-probe/scenarios/m2-a3` | **7 / 7 通过**，`/tmp/lcx-ui-probe/2026-11-27T13-45-00-351Z`；步骤 06 `focus: "pulse-inbox-all"`、步骤 07 `is-completed` 且侧栏 / 首页同步；窗口截图仍失败（无屏幕录制权限），WebKit 快照 5 张在 |
| 探针 `smoke` | 同上，`--scenario scripts/ui-probe/scenarios/smoke` | **5 / 5 通过**，`…13-45-45-460Z` |
| 忽略规则 | `git check-ignore -v frontend/wailsjs/go/main/App.d.ts frontend/package.json.md5 build/darwin/Info.plist` | 三条都命中 `.gitignore` |

探针本次是**顺序**运行（先 `m2-a3` 再 `smoke`），没有加 m2-a2 报告里的 `flock /tmp/lcx-ui-probe.lock`；两次都干净退出。

## 7. 限制（本审核未能证明的）

- **真实键盘与 VoiceOver**：没有发送真实 `Tab` / `↩` / `Space` 到徽标与按钮，也没有 VoiceOver 朗读；"徽标是单选组之后的 Tab 停靠点""`aria-expanded`""关闭后焦点回到徽标"的键盘侧只有 jsdom 组件测试与探针的 DOM 状态。ACCEPTANCE §5.1 已把这条列为 MANUAL_UAT_REQUIRED，本次没有推翻。
- **560 宽的打包应用**：探针场景固定在 1440 × 900，窄窗证据只有 Playwright（Chromium）与夹具截图；真实 WKWebView 在 560 宽下打开收件箱未执行。
- **减少动态效果的逐帧**：只核对了 token 覆盖（`--dur-*` 1ms、`transition-duration: 0s !important`）与 Playwright 默认在 reduce 下通过；没有在打包应用里测帧或截图。
- **窗口截图**：执行进程仍没有屏幕录制权限，`screencapture` 全部失败，只有 WebKit 快照；两次探针都在 `document.hasFocus() === false` 下运行（与归档运行相同的条件）。
- **Core 侧**：没有构造"运行继续后再停在另一个人工闸门"的真实 Core 会话（`F01` 的复现是组件级：真实 Core 路径是 `ApproveWorkflowGate` 后 `StartAgent`，两次写会话；我按这个顺序驱动夹具状态）。Core 缺陷 `CORE-F-GATE-EQ` 不在本审核范围。

## 8. 提交

| 提交 | 内容 |
|---|---|
| `036093e` | 修复 `M2A3-IR-F01`：`useGateApprovals` 的残留动作（读到另一个闸门时丢掉；失败动作记录它的闸门）+ `PulseInbox.test.tsx` 两条回归 |
| `9635123` | 修复 `M2A3-IR-F02`：`TitleModeSwitch` 在徽标自己关闭列表时交回焦点 + 新 `TitleModeSwitch.test.tsx` |
| `6a6570e` | 修复 `M2A3-IR-F03`：六个陈述（IMPLEMENTATION §8.1 两处、§8.4，ACCEPTANCE §5.1 两处，ACCEPTANCE_MATRIX §5） |
| `4a41108` | 修复 `M2A3-IR-F04`：`.gitignore` 忽略 Wails 生成的 `frontend/wailsjs/`、`frontend/package.json.md5`、`build/darwin/Info.plist` |
| 本报告 | 本分支 HEAD |
