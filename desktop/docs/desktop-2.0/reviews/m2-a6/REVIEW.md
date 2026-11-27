# A2-6（会话页的状态词汇）— 独立审核报告

> 审核者：`M2A6Review2`（没有参与 A2-6 与 `M2-L08`–`M2-L11` 的实现）。
> 运行时报告的模型：`local/combo/deepseek-v4.1-flash`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-m2a6`，分支 `review/desktop-2.0-m2-a6`，起始 `0e5b62d`。
> 修复提交 `c74ba1e9e1`（`M2A6-IR-F01`）排在本报告之前。

## 1. 范围

被审核的区间是 `0e5b62d` 之前的七个提交：

- `e1fd637` fix(inspector) `M2-L09`：标题行的 96px 拖动保留宽度也作用在 Inspector 标题区，英文五个分页全被截断
- `ff3a555` fix(primitives) `M2-L10`：选择器的值先于说明让出宽度
- `2447176` feat(agents) A2-6：`PhaseMark`、`PHASE_HINT`、`ThreadIntro` 的标题状态标签、任务卡片的图标与 `tasksInOrder`、Inspector 子 Agent 树（含 `M2-L08`）、原型截图脚本
- `f357216` copy：闸门卡片的按钮改用收件箱的词，中文任务状态"进行中"→"未结案"
- `bb8fc2c` test(probe) `m2-a6`（5 步）
- `b339da1` fix(sidebar) `M2-L11`：有键盘焦点的侧栏行把时间藏在"…"按钮下
- `0e5b62d` docs：模块 2 的 DESIGN §6 / §7 / §11 / §13、IMPLEMENTATION §1 / §11、ACCEPTANCE §8（与 §7 的审核状态行）、`screenshots/README.md`、`REVIEW_LEDGER.md`（`M2-L07`–`L11` 与 A2-5 审核）、追踪矩阵、路线图、`verification/runs/`（`m2-a6` 与 14 份回归报告）

实际读过的代码与测试：

- 模型：`frontend/src/lib/session-phase.ts`（全文）、`lib/execution-tasks.ts`（全文）、`app/presentation-model.ts` 的 `phaseLabel` / `sessionStatusLabel` / `buildSidebarGroups` / `threadWorkspaceLabels`
- 视图：`components/sessions/PhaseMark.tsx`（新）、`SessionsList.tsx`、`SessionsBoard.tsx`、`SessionBriefRow.tsx`、`session-row-view.ts`、`components/sidebar/ThreadRow.tsx`、`ThreadsSidebar.tsx`、`sidebar/sidebar.css`、`components/thread/ThreadIntro.tsx`（新）、`ThreadWorkspace.tsx`、`ExecutionTasks.tsx`、`tasks.css`、`thread.css`、`ApprovalCard.tsx`、`components/inspector/SubagentTreePanel.tsx`、`RunSettingsPanel.tsx`、`inspector-types.ts`、`inspector/inspector.css`、`app-shell/shell.css`、`primitives/primitives.css`、`styles/base.css` 的状态色、`lib/i18n/app-copy.ts` 的 `waiting` / `active` / `task*` / `gate*` / `approve` 键
- 测试 / 原型 / 探针：`lib/session-phase.test.ts`、`lib/execution-tasks.test.ts`、`components/inspector/SubagentTreePanel.test.tsx`、`visual-tests/inspector-pin.spec.ts`、`visual-tests/app.spec.ts`（两处）、`design-lab/session-status-screens.lab.ts`、`scripts/ui-probe/scenarios/m2-a6/01–05`、`verification/runs/2026-11-27T14-45-40Z-m2-a6/report.json` 与 `report.md`

对照的契约：[DESIGN.md](../../module-2-agents/DESIGN.md) §2（状态词汇全表）、§6（会话页）、§11 的 A2-6 行、§13；[IMPLEMENTATION.md](../../module-2-agents/IMPLEMENTATION.md) §11（§11.1 变更文件、§11.2 决定、§11.4 问题）；[ACCEPTANCE.md](../../module-2-agents/ACCEPTANCE.md) §8；[DESIGN_SYSTEM.md](../DESIGN_SYSTEM.md) §3（语义色永远同时配图标或文字）与 §10；工作区规则 `AGENTS.md`（宽度 1440 / 1180 / 820 / 560、文案集中、颜色用共享 token）。

没有修改：Core（`go.mod` 的 `v0.1.4` 未动，Core 源码只读）、主实现工作树 `wt/desktop-2.0-workbench`、`REVIEW_LEDGER.md`、A2-5 的代码（`f4a3892`、`e601c7e`、`fe050b2`，已复核，不在本次范围）、A2-1…A2-4 与 A2-6 无关的代码。没有推送、合并、打标签；`frontend/dist/`、`frontend/wailsjs/` 未提交。

**结论：PASS WITH FIXES。** 没有 P0 / P1；一条 P3（`M2A6-IR-F01`：闸门卡片在其后还有人工闸门时仍写"确认并继续"，而确认不会让运行继续）已复现、修复并给出红 / 绿。§2 的词与色调、需要你的三种状态、`tasksInOrder` 的两条规则、状态不只靠颜色、标题与侧栏一致、中英两语、280 宽的 Inspector 与 560 宽的窗口、深 / 浅两套颜色、子 Agent 树的共用词汇全部核对通过；`M2-L08`–`M2-L11` 四条由本审核独立做了红 / 绿。九条观察项在 §4，均未作为缺陷修复（其中三条属于 A2-1 的既有范围或 Core 侧，留 Owner 裁决）。

## 2. 方法

1. 逐个读被审核的提交（`git show`）与它们触碰的接口，读上面的契约原文。
2. 读 Core `v0.1.4`（只读）核对外部前提：
   - `internal/workflow/runtime.go:187` 的 `PendingGates` 返回当前 action 所有未满足的闸门 → 一个 action 可以同时有多个待确认的人工闸门，"其后还有闸门"可达（`M2A6-IR-F01` 的前提）。
   - `internal/taskstate/tasks.go:85` 的 `addTask` 用 `append` 追加 → Task State 的 `tasks` 是创建顺序（旧在前），`tasksInOrder` 的 `reverse` 前提成立。
3. 自己产生红 / 绿：把具体文件换回 `<sha>^` 的版本、跑命名的测试、再还原（§5）。四条都做了。
4. 用 DOM 几何与计算样式在 Chromium 夹具（`visual.html`，生产组件 + 内存 Core）上测量，不看图：标题标签与侧栏行的词、色调类、字形类、计算颜色、字重；任务卡片的顺序、字形与词色；560 宽窗口的溢出；Inspector 280 宽的子 Agent 树；1440 英文的分页与选择器。
5. 打包应用探针只读核对归档（`report.json` 的 `result` 与各步 `value`、`report.md` 的构建信息），没有重跑（按要求）。
6. 逐条核对文档里的数字与说法（测试数、步数、宽度、PNG 尺寸、"两次未归档的运行"）。

## 3. 发现

| ID | 严重度 | 触发 | 影响 | 复现 | 根因 | 修复提交 | 红 / 绿 | 状态 |
|---|---|---|---|---|---|---|---|---|
| M2A6-IR-F01 | P3 | 一个工作流的当前 action 带**两个待确认的人工闸门**（Core 的 `PendingGates` 会返回两个），在对话页看闸门卡片 | 第一张卡片的按钮写"确认并继续 / Approve and continue"，但确认它之后运行仍停在第二个闸门，**不会继续**。同一个会话在收件箱里写的是"确认 / Approve"（`useGateApprovals` 的 `more`），两处对同一个动作给出不同的承诺；`f357216` 之前卡片写"确认"，在单闸门时反而少说了"继续" | `ApprovalCard.test.tsx` 的"两个待确认闸门时第一张卡片是 Approve"：把卡片标签固定为 `continue`（`f357216` 的行为）时 1 failed / 1 passed，收到 `['Approve and continue', 'Approve and continue']`；修复后 2 passed | `f357216` 把卡片传给 `ApprovalCard` 的 `approveLabel` 写死成 `gateApproveContinue`，忽略了"其后还有人工闸门"这一条件；收件箱按 `more` 在两个键之间切换，卡片没有 | `c74ba1e9e1` | 红：`npx vitest run src/components/thread/ApprovalCard.test.tsx`，1 failed / 1 passed；绿：同一命令 2 passed | FIXED（待实现负责人复核） |

### 3.1 M2A6-IR-F01 的细节

Core 的一面（`v0.1.4`，只读）：

```go
func (r *Runtime) PendingGates() []GateSummary {
	out := []GateSummary{}
	for _, gate := range r.Action().Gates {
		if !r.gateSatisfied(gate) {
			out = append(out, gateSummary(gate))
		}
	}
	return out
}
```

一个 action 的多个 `human` 闸门可以同时未满足。收件箱因此有两个词（`NeedsYouRow`）：

```tsx
// With another human gate after this one, approving does not continue the run yet.
const verb = gate.more ? labels.gateApprove : labels.gateApproveContinue;
```

`f357216` 之后卡片（`ApprovalCard`，每张卡片一个闸门）只有：

```tsx
approveLabel={labels.gateApproveContinue}
```

修复（`c74ba1e9e1`）：卡片按位置取词，与收件箱同一条规则、同一对键：

```tsx
{index === humanGates.length - 1 ? approveLabels.continue : approveLabels.approve}
```

严重度按台账定义：只有文案，动作与结果都不变，且只在"同一 action 有多个待确认人工闸门"时出现，记 P3。探针 `m2-a6/02` 的会话只有一个闸门，所以归档证据里卡片写"确认并继续"是对的。

## 4. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 处置 / 建议 |
|---|---|---|---|
| M2A6-IR-O01 | P3 | "安静"阶段（本轮已结束、待启动、在别处运行、未知）在标题标签里与侧栏行里**颜色与字重不同**：`PHASE_HINT` 给它们的是 `is-quiet`，而这个类没有全局规则，各表面用自己的默认。实测（Chromium 夹具）：浅色下标题 `rgb(63, 75, 94)` / 字重 600，侧栏 `rgb(80, 91, 114)` / 400；深色下 `rgb(182, 192, 209)` / 600 对 `rgb(152, 164, 185)` / 400。需要你的两种（等待确认、失败）四处完全一致：词、色调类、字形类、计算颜色都相同 | 不是错误（`is-quiet` 的含义就是"取本表面的默认"），但 IMPLEMENTATION §11.2 说"同一状态在两处的分量应当相同"。建议给 `.status-pill .is-quiet` 一条规则（`--fg-3`、中等字重），或在 §2 / §6 写明安静状态取各表面的默认文字色 |
| M2A6-IR-O02 | P3 | `interrupted` 的**字形**色调与 §2 不符：`PHASE_GLYPH.interrupted.tone = "is-interrupted"`，而 `base.css:241` 把 `.status-glyph.is-interrupted` 定为 `--fg-3`（灰），§2 的该行"色调"是**危险**；词是 `hint-failed`（`--bad`），所以一个状态里字形灰、词红。`a9a5a59`（A2-1）起就如此，A2-6 没有改 `base.css` | A2-1 的范围，不在本次改。建议要么把 `.status-glyph.is-interrupted` 改为 `--bad`（与词一致），要么把 §2 的该行写清（字形灰、词红） |
| M2A6-IR-O03 | P3 | `running`（本进程不跑）的词：§2 写"在别处运行"，界面（`app-copy.ts` 的 `runningElsewhere`，A2-1 起）写"在其他位置运行" | 建议文档按界面改写，或反过来；本次不改（§2 不是 A2-6 触碰的章节） |
| M2A6-IR-O04 | — | 任务卡片的状态词仍用旧的一套 `tone-*` 类（`ExecutionTasks` 的 `phaseTone` 表 + `tasks.css`），与会话阶段的 `hint-*`（`PHASE_HINT` + `base.css`）是两套类名、两处定义，颜色相同。`2447176` 的提交说明"`PHASE_HINT` 是唯一的词-色调表"只对**会话阶段**成立（任务卡片的 `TaskPhase` 含 proposed / finished，与会话阶段不是同一枚举） | 不是错误；记录，供以后合并（把 `TaskPhase` 的词色也指向 §2 的 token 或让 `phaseTone` 复用 `PHASE_HINT` 的类名） |
| M2A6-IR-O05 | P3 | 归档的 3 张"打包应用"图是 **WebKit 网页快照**，不是窗口截图：`report.md` 对三步都写 `capture failed: … screencapture …`，同一份报告写 `document.hasFocus(): false`（应用不是活动应用）。它们证明 DOM 与计算值（这正是 `M2-L09` / `M2-L10` 需要的），不证明窗口层面的绘制 | 建议在 ACCEPTANCE §8.2 加一句：三张是网页快照，窗口截图失败；`document.hasFocus()` 为 false |
| M2A6-IR-O06 | P3 | ACCEPTANCE §8.2 说 `m2-a6` "此前在开发中的探针包上跑过两次（14:42Z、14:44Z），都通过"，仓库里没有这两次的报告（`verification/runs/` 只有 14:45Z 的归档） | 不可核对。建议补存报告，或把这句改成"未归档" |
| M2A6-IR-O07 | P3 | "在别处运行"（Core 报 `running`、本进程不跑）没有夹具：`visual/app-stub.ts` 的 6 个会话里没有这一种，端到端（标题与侧栏、任务卡片、子 Agent 树）没有量过；只有 `session-phase.test.ts` 的全表与类映射 | 建议加一个夹具会话（`status: "running"` 且不在 `activeRuns` 里），或在探针里构造 |
| M2A6-IR-O08 | P3 | DESIGN §7.1 的"借用者的交接一行不适用"描述了本分支**尚未实现**的行为（`M2A5-IR-F03` 仍 OPEN，修复在 A2-5 审核分支） | A2-5 范围，随 `F03` 落地；在此之前文档与代码不一致，实现负责人摘入时注意顺序 |
| M2A6-IR-O09 | — | 子 Agent 树的状态词用的 `.subagent-status` 类没有样式定义，安静状态靠继承 `.subagent-tree-copy small` 的 `--fg-3`；`hint-*` 由 `base.css` 提供 | 不是错误；若以后给 `small` 改色，树的安静状态会跟着变，值得在那时补一条显式规则 |

## 5. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 类型（审核开始时） | `cd frontend && npx tsc --noEmit` | 退出码 0 |
| 类型（修复后） | 同上 | 退出码 0 |
| 单元 / 组件（审核开始时，全量） | `cd frontend && npx vitest run` | **125 文件 / 913 项通过**（20.4 s） |
| 单元 / 组件（修复后，全量） | 同上 | **126 文件 / 915 项通过**（25.5 s，新增 `ApprovalCard.test.tsx` 2 项） |
| Playwright（Inspector） | `cd frontend && CI=1 npx playwright test -c tmp-ir-pw.config.ts visual-tests/inspector-pin.spec.ts` | **3 passed**（含"at its narrowest"与"a picker in the Run pane …"） |
| Playwright（侧栏行） | `… visual-tests/app.spec.ts -g "thread row"` | **3 passed**（含 `M2-L11` 的新测试） |
| Playwright（全量，最终树） | `… CI=1 npx playwright test -c tmp-ir-pw.config.ts` | **216 passed**（4.7 min）——与 IMPLEMENTATION §11.3 的 216 一致 |
| 构建 | `cd frontend && npx vite build` | 通过（3.2 s；chunk > 500 kB 的警告是既有的） |
| `M2-L08` 红 | `git show 2447176^:frontend/src/components/inspector/SubagentTreePanel.tsx > src/components/inspector/SubagentTreePanel.tsx`；`npx vitest run src/components/inspector/SubagentTreePanel.test.tsx` | **1 failed / 4 passed**：`expected document not to contain element, found <small>waiting_gate</small>`；还原后 `SubagentTreePanel.test.tsx` + `execution-tasks.test.ts` **14 passed** |
| `M2-L09` 红 | 三个文件（`app-shell/shell.css`、`inspector/Inspector.tsx`、`inspector/inspector.css`）换回 `e1fd637^`；`… playwright test -g "at its narrowest"` | **1 failed**：`subject strip @en`，`+ "tab \"Task\" clipped" … "tab \"Run\" clipped"`（五条）；还原后 **1 passed**，整文件 3 / 3 |
| `M2-L10` 红 | `components/primitives/primitives.css` 换回 `ff3a555^`；`… -g "a picker in the Run pane"` | **1 failed**：`@320` 期望 `{value: false, description: true}`，收到 `{value: true, description: false}`（值被截、说明完整）；还原后通过（整文件 3 / 3、全量 216） |
| `M2-L11` 红 | `components/sidebar/sidebar.css` 换回 `b339da1^`；`… app.spec.ts -g "shows its menu button in place of the time"` | **1 failed**：`Expected "hidden", Received "visible"`（重试 14 次）；还原后 **1 passed** |
| 标题标签与侧栏行（DOM 测量） | 临时 spec（已删除，未提交）在 `visual.html` 上读 `.task-intro .status-pill` 与 `.sidebar .thread-row` 的词、色调类、字形类、计算颜色 | 等待确认：两处 `hint-gate` / `is-gate` / `rgb(138, 79, 0)`（浅）与 `rgb(242, 189, 92)`（深）；失败：两处 `hint-failed` / `is-failed` / `rgb(176, 42, 42)`（浅）、`rgb(255, 122, 122)`（深）；本轮已结束：两处 `is-quiet` / `is-ended`，颜色与字重不同（见 `O01`） |
| 任务卡片顺序与字形（DOM 测量，中英） | 同上，读 5 张卡片的 `phase-*`、词、词色、字形 | 顺序 `waiting_gate, failed, proposed, running, finished`（等待确认与失败在前，两组内新的在前）；字形 `is-gate` / `is-failed` / 空心圆（`svg`）/ 活动环 / `is-ended`；词色 `--warn` / `--bad` / `--fg-3` / `--accent-fg` / `--fg-3`；英文同序，词为 "Waiting for approval" / "Failed" / "Awaiting your start" / "Running" / "Finished · review" |
| 560 宽窗口（DOM 测量，中英） | 同上，560 × 900 | ledger、卡片、`.task-meta` 的 `scrollWidth - clientWidth` 全为 0；五个状态词都有正宽高（中文 44 / 22 / 44 / 33 / 87 px，英文 110 / 33 / 104 / 45 / 92 px） |
| Inspector 280 宽的子 Agent 树（DOM 测量，英文） | 同上，Home 键到 280 | 一行 `Active · lumencortex/demo`，`hint-running`，活动环，未截断；1440 的任务会话树四行 `Turn ended` / `Failed` / `Waiting for approval` / `Active`，色调 `is-quiet` / `hint-failed` / `hint-gate` / `hint-running`，都未截断 |
| 1440 英文 Inspector（DOM 测量） | 同上 | 五个分页 `Task / Files / Window / Checks / Run` 都 `scrollWidth === clientWidth`，标题区不滚动；权限选择器的值 "Workspace" 完整、说明被截断——与 `screenshots/README.md` 的说法一致 |
| `M2-L11` 的截图说法（DOM 测量） | 点侧栏行后读该行 | `:focus-within` 为真、时间 `visibility: hidden`、按钮 `opacity: 1`（Chromium 点击会聚焦）——与 `screenshots/README.md` 的说法一致 |
| 打包应用探针（只读） | `jq` 读 `verification/runs/2026-11-27T14-45-40Z-m2-a6/report.json` 与 `report.md` | `result: pass`；步骤 02：`status: waiting_gate`，标题与侧栏都是 `is-gate` / "等待确认" / `hint-gate` / `rgb(242, 189, 92)`，`gateButton: "确认并继续"`，`resolution: "未结案"`；步骤 04（320）分页 41 / 41 / 60 / 57 / 36，步骤 05（280）35 / 35 / 54 / 51 / 30，`clipped` 全 false，`headerScrolls: false`，`closeInside: true`，权限值 "Workspace" 完整、说明被截；构建 `bb8fc2c…-dirty`，Core `v0.1.4` |
| 步数与场景数 | 对 `verification/runs/2026-11-27T14-*` 逐份用 `jq` 读 `report.json` 的 `steps` 长度并求和 | 15 个场景、**179 步**（`m2-a6` 5 步 + 其余 14 个场景 174 步），全部 `result: pass`——与 ACCEPTANCE §8.2 一致 |
| PNG 尺寸 | `file` 读文件头 | 3 张探针快照 1440 × 900；原型图 1440 × 900 与 560 × 900——与 `screenshots/README.md` 的表格一致 |

逐条契约的结论：

| must-examine | 结论 | 依据 |
|---|---|---|
| 每个 Core 状态映射到 §2 的词与色调 | 通过（字形色调见 `O02`，`elsewhere` 的词见 `O03`） | `sessionPhase` 全表由 `session-phase.test.ts` 的 12 行 `it.each` 覆盖（含 `activeHere` 压过存储状态）；`phaseLabel` 对未知状态返回 Core 的原字符串，`SubagentTreePanel.test.tsx` 用 `paused` 断言；词来自 `app-copy.ts` 的 `waiting` / `created` / `completed` / `interrupted` / `failed` / `active` / `runningElsewhere` / `unknown`，与 §2 的中文逐字一致（`runningElsewhere` 除外，见 `O03`） |
| "需要你"= 停在闸门 / 失败 / 已中断 | 通过 | `phaseFolder` 把三种归 `attention`；`attentionTone` 只给这三种；侧栏分组、首页、全部会话、任务卡片排序都经同一个函数 |
| `tasksInOrder`：需要你的在前；中断算需要你；本进程持有的运行不算；两组内新的在前 | 通过 | `execution-tasks.test.ts` 三项：`["gate-new", "failed", "gate-old", "idea", "running", "done"]`、`["stopped", "live"]`（`interrupted` 在前、`active` 的 `waiting_gate` 不算）、`["c", "b", "a"]`（都不需要你时仍新的在前，树里找不到的子会话留在原位）；Core 的 `addTask` 用 `append`，`reverse` 的前提成立 |
| 状态不只靠颜色 | 通过 | 每个表面都是"字形 + 词"：标题标签（`PhaseMark` + 词）、任务卡片（`block-icon` + `task-state` 词）、子 Agent 树（`PhaseMark` + `.subagent-status` 词）、侧栏行、列表、看板。`DESIGN_SYSTEM.md` §3 的要求（语义色永远配图标或文字）满足；`Icon` 与 `LumenIndicator` 都是 `aria-hidden`，读屏只读词 |
| 标题标签与侧栏行一致 | 通过（安静状态见 `O01`） | 两者都经 `sessionPhase` + `phaseLabel` + `PHASE_HINT` + `PhaseMark`；需要你的两种在 DOM 里词、类、字形、计算颜色四项全同（§5 测量表）；探针步骤 02 在 WKWebView 里对闸门状态得到同样的四项相同 |
| 中英两语 | 通过 | 卡片、标签、树、按钮、任务状态的词都有中英两套；测量覆盖中英两种（560 与 1440）；`f357216` 的中文"未结案"与英文 "Open" 在夹具里读到 |
| 窄宽度：280 的 Inspector、560 的窗口 | 通过 | 280：`inspector-pin.spec.ts` 两种语言、探针 04–05（WKWebView，35 / 35 / 54 / 51 / 30 px）；560：卡片与元信息行无溢出（§5） |
| 深 / 浅两套 | 通过（只看数值） | 闸门 `--warn` 与失败 `--bad` 的浅 / 深值都与 `tokens.css` 一致（`#8a4f00` / `#f2bd5c`、`#b02a2a` / `#ff7a7a`）；静音状态的两套差异见 `O01` |
| 闸门按钮与收件箱同一个动作名 | 通过（`F01` 修正后） | 两处调用 `approveGateAndContinue`；修正后两处用同一条规则与同一对键（最后一个待确认闸门"确认并继续"，其后还有闸门"确认"）；`ApprovalCard.test.tsx` 2 项 + 探针步骤 02（单闸门，故为"确认并继续"） |
| 中文任务状态"未结案"不与运行组同名 | 通过 | `taskResolutionOpen` 为"未结案"，`runningThreads` 仍为"进行中"；探针步骤 02 读到"未结案"；`rg "进行中"` 只剩侧栏组名 |
| 子 Agent 树写共用词汇（`M2-L08`） | 通过 | 树的 `statusLabel` 与三个 `subagent*` 键删除；`phaseLabel` + `PHASE_HINT`；测试覆盖闸门 / 失败 / 在别处 / 待启动 / 本进程运行五种词与色调、一个活动环、未知状态原样；`tsc` 无遗留读者 |
| 任务卡片：图标与侧栏相同、运行结束与尚未运行中性 | 通过 | `PhaseMark` 取代 `phaseIcon`；`tone-completed` 不再用 `--ok`（结果块的图标改为 `--fg-3`，卡片状态词改为中性的空色调）；实测词色见 §5 |
| 文档与证据 | 通过（两处已改，两条观察） | 913 / 216 / 179 / PNG 尺寸都对得上；`M2-L08`–`L11` 的红 / 绿描述与本审核一致；修正 DESIGN §6 的元信息行（原文写"Agent"，实测该行是状态、任务状态、提供方、模型、运行位置）与闸门按钮的说法；`O05`、`O06` 留作观察 |

## 6. 限制（本审核未能证明的）

- **没有看任何图片**：运行时不接受图像输入（上一轮审核者因此中断）。所有视觉结论来自 DOM 几何、`getComputedStyle`、`scrollWidth > clientWidth` 与归档 `report.json` 的数值。以下属于 `OWNER_CHECK`，本审核既没有推翻也没有执行：`ACCEPTANCE.md` §8.1 的三项（VoiceOver 读标题状态、键盘在侧栏行上移动时"…"与时间的替换观感、深色下任务卡片里闸门与失败两种色调的区分度）；`screenshots/README.md` 里"好不好看"的部分（排布、留白、截断是否自然）；`session-status-*.png` 与重截的 `inspector-*.png` 的实际画面。
- **打包应用探针没有重跑**（按要求）：A2-6 的打包证据仍是实现负责人的归档运行（`2026-11-27T14-45-40Z-m2-a6`，5 / 5；14 份回归报告 174 步）。本审核核对了 `report.json` 与 `report.md` 的每个数值，没有独立复现 WKWebView 里的分页宽度与选择器。
- **多闸门的卡片没有在浏览器里看过**：`F01` 由组件测试（jsdom）与 Core 源码证明；夹具里的闸门会话只有一个闸门，没有为它改夹具（夹具属实现范围）。
- **"在别处运行"没有端到端证据**（`O07`）：没有夹具会话，只有单元测试与类映射。
- **真实 Core 的子会话没有构造**：`M2-L08` 的修复由组件测试与归档的 Run 分页快照间接支持（夹具的子 Agent 是 `active` 的）；探针也没有在真实 Core 里造执行任务或子会话（ACCEPTANCE §8.1 已如实写"未在打包应用里构造"）。
- **`F01` 的修复没有在打包应用里验证**：只由组件测试与 `tsc` 证明；它改的是一个按钮的词，单闸门路径由全量 Playwright 216 项覆盖（`app.spec.ts` 的"a human gate offers Approve and continue …"）。
- **偏差**：`CI=1` 无法用仓库的 `playwright.config.ts` 跑——端口 34115 被主实现工作树的 vite（pid 23846）占用，`strictPort` 下 `CI=1` 不会复用。本审核用一个临时配置（端口 34131，`CI=1` 时自起服务）跑全部 Playwright；该文件未提交、跑完即删。
- **Go**：本切片没有改 Go，未跑 `go build` / `go vet`；Core 只读。

## 7. 提交

| 提交 | 内容 |
|---|---|
| `c74ba1e9e1` | `M2A6-IR-F01`：`ApprovalCard` 按位置取词（最后一个待确认闸门"确认并继续"，其余"确认"），`ThreadWorkspace` / `presentation-model` 透传 `gateApprove`；`ApprovalCard.test.tsx` 2 项（红 / 绿见 §3.1）；DESIGN §6（按钮规则、元信息行）、§13、IMPLEMENTATION §11.1 / §11.2 / §11.3、ACCEPTANCE §8.1 随之更新 |
| 本报告 | `REVIEW.md` |

摘入后请一并更新：`REVIEW_LEDGER.md` 的 `M2-L08`–`M2-L11` 四行的"待独立复核"改为复核结论，并新增 A2-6 的独立审核小节（本报告 §3、§4）；模块 2 的 `ACCEPTANCE.md` §8 末尾"独立审核：INDEPENDENT_REVIEW_PENDING"改为 PASS WITH FIXES 并链接本报告；`IMPLEMENTATION.md` §1 加入 `c74ba1e9e1` 与本报告；`FEATURE_TRACEABILITY_MATRIX.md` 第 51 行（父子会话、多 Agent）的"A2-6 独立审核待做"改为完成；`IMPLEMENTATION_ROADMAP.md` P3 行的"A2-6 独立审核待做"同理；`screenshots/README.md` 与 `verification/runs/README.md` 无需改（数值已核对）。`O02`、`O03` 建议由设计负责人裁决后进 `REVIEW_LEDGER.md`；`O05`、`O06` 建议在 ACCEPTANCE §8.2 各补一句。
