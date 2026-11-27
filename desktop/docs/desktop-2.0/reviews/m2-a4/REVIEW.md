# A2-4（Inspector 主体与钉住）— 独立审核报告

> 审核者：`M2A4IndependentReview`（没有参与 A2-4 与 M2-L06 的实现）。
> 运行时报告的模型：`local/combo/deepseek-v4.1-flash`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-m2a4`，分支 `review/desktop-2.0-m2-a4`，起始 `8c1b50f`。
> 本报告所在的提交是本分支 HEAD；两个修复提交 `8a263e3`（`M2A4-IR-F02` 的回归测试）与 `ff64b9c`（`M2A4-IR-F01` 的读取修复）排在它之前。

## 1. 范围

被审核的区间是 `8e75bc1..8c1b50f`：

- `bb868e7` feat(agents): A2-4 inspector subject strip and pin
- `2ae0207` fix(agents): never-started sessions are not 'ready for review'（M2-L06）
- `8c1b50f` docs: A2-4 实现 / 验收 / 证据

改动（代码与文档）：

- 主体：`frontend/src/app/hooks/useInspectorSubject.ts`（新）、`frontend/src/app/AgentsInspector.tsx`、`frontend/src/app/WorkspaceView.tsx`、`frontend/src/App.tsx`、`frontend/src/components/inspector/inspector-types.ts`
- 头部：`frontend/src/components/inspector/{Inspector.tsx,WorkspaceInspector.tsx,inspector.css}`
- 运行分页 / 终端：`frontend/src/components/inspector/RunSettingsPanel.tsx`、`frontend/src/app/hooks/useSessionMaintenanceActions.ts`
- 状态：`frontend/src/workbench/store/{types.ts,reducer.ts,persistence.ts}`、`frontend/src/lib/session-phase.ts`、`frontend/src/app/ThreadTasksLayer.tsx`、`frontend/src/components/inspector/TaskStatePanel.tsx`
- 文案 / 原型 / 探针：`frontend/src/lib/i18n/app-copy.ts`、`frontend/design-lab/inspector-pin-screens.lab.ts`、`frontend/visual-tests/inspector-pin.spec.ts`、`scripts/ui-probe/scenarios/m2-a4/`（6 步）
- 记录：`module-2-agents/{DESIGN.md §8、§11、§13 片段,IMPLEMENTATION.md §9,ACCEPTANCE.md §6,screenshots/README.md}`、`DESIGN_DECISIONS.md`（`RC-ENH-02`）、`FEATURE_TRACEABILITY_MATRIX.md`、`ACCEPTANCE_MATRIX.md`、`REVIEW_LEDGER.md`（M2-L06 行）、`verification/runs/2026-11-27T13-0*`

对照的契约：[DESIGN.md](../../module-2-agents/DESIGN.md) §8、§11 A2-4 行、§13 的 2026-11-27 修订；[DESIGN_DECISIONS.md](../DESIGN_DECISIONS.md) `RC-ENH-02`；[IMPLEMENTATION.md](../../module-2-agents/IMPLEMENTATION.md) §9（含 §9.4）；[ACCEPTANCE.md](../../module-2-agents/ACCEPTANCE.md) §6；[REVIEW_LEDGER.md](../REVIEW_LEDGER.md) 的严重度定义与模块 2 格式。工作区规则：`AGENTS.md`（前端强制规则、宽度 1440 / 1180 / 820 / 560、文案集中、图标用 Lucide、颜色用共享 token）。

没有修改：Core（`go.mod` 的 `v0.1.4` 未动，Core 源码只读）、主实现工作树 `wt/desktop-2.0-workbench`、A2-3 审核工作树 `wt/desktop-2.0-review-m2a3`、其它工作树、`REVIEW_LEDGER.md`、任何与两个修复无关的文档。没有推送、合并、打标签、rebase；`frontend/wailsjs/` 未提交。

**结论：PASS WITH FIXES。** 没有 P0 / P1 / P2；两条 P3 已复现、修复并给出红 / 绿（`8a263e3`、`ff64b9c`）；DESIGN §8 与 §11 的会话主体与钉住、钉住生命周期、运行分页在别处时的输入框设置、M2-L06 的两个调用点、280px 与中英文几何、打包应用探针的归档结论全部核对通过。八条观察项记录在 §4，未作为缺陷修复。

## 2. 方法

1. 读被审核的提交与它们触碰的接口：工作台账（`store.ts`、`reducer.ts` 的 `drop` / `removeTabs` / `checkAgentsInvariants`、`persistence.ts` 的 `parseAgents` / `deserialize`、`types.ts`）、`useInspectorSubject`、`Inspector` / `WorkspaceInspector` / `AgentsInspector` / `RunSettingsPanel` / `TaskStatePanel` / `useTaskState` / `useChecks`、`ThreadTasksLayer`、`useWorkbenchRoute`（项目载入的 `drop` 与 `closeSessionTabs`）、`useSessionRuntimeState`（`refreshCurrent` 的写入门槛与 `dataSessionId`）、`useConversation`、`session-phase`、`session-ui`、`IconButton`、`inspector.css` 与 `tokens.css`。
2. 对"命令在正确的检出里执行"的契约，读 Core `v0.1.4` 的 `runtime/engine.go:542 SessionHandle.RunShell`（只读）：命令的 cwd 由 `leaseWorkspace(ctx, s.ID)` 解析成该会话自己的工作树；因此前端唯一要保证的是把**主体会话的 id** 送到 `RunShell`。核对每个会话级调用（`RunShell`、Task State 的六个动作、检查、检查点、子 Agent、重置上下文）是否都取主体的 id。
3. 按契约逐项核对 DESIGN §8：主体条（32px、安静 / 强调底色、"已钉住"在标题前、图钉在标题区之外）、链接只在主体在别处时出现、钉住生命周期（删除与载入时未知 → 取消；归档 / 关闭 Tab / 关闭全部 → 不取消；不在 Core 列表 → 回到前台）、v2 往返与旧状态、运行分页的输入框设置与语言服务在别处时不显示。
4. 核对 M2-L06：`reviewReady` 的规则、两个调用点各拿到哪个会话的状态、红 / 绿是否真实（审核者自己把规则换回旧实现跑红）。
5. 核对归档证据与记录：`verification/runs/2026-11-27T13-03-42Z-m2-a4/report.json` 的步骤 03–06 字段与 `restarts`、探针快照 `03-pin-a.png`、截图 `inspector-pinned-1440-light.png`，逐条对 `ACCEPTANCE.md` §6.1 与 `IMPLEMENTATION.md` §9.3 的说法。
6. 实际执行 §5 表里的检查；红 / 绿都用审核者自己的命令产生，不依赖实现者的自述。

## 3. 发现

| ID | 严重度 | 触发 | 影响 | 复现 | 根因 | 修复提交 | 红 / 绿 | 状态 |
|---|---|---|---|---|---|---|---|---|
| M2A4-IR-F01 | P3 | 已保存的项目状态里 `agents.inspectorPin` 不是字符串（`null`、`7`；只有手工改写或被另一个形状的构建写过才会出现，但一旦出现就是持久化的） | `parseAgents` 返回 null，`deserialize` 返回 null，`workbench.load` 落到 `initialState()`：该项目的 Tab、关闭 Tab 的历史、IDE 编辑器 / 关闭编辑器 / Agent 面板会话与模式**全部丢弃**，只剩一个首页 Tab。其余字段本都是合法的；只有"面板钉在哪个会话"这个偏好读不懂 | `frontend/src/workbench/store/persistence.test.ts` 的"keeps the inspector pin … drops a malformed one alone"：把 `inspectorPin` 置为 `7` 后 `deserialize` 为 null（`expected undefined to be ''`），置为 `null` 同样 | `if (typeof inspectorPin !== "string") return null;`——把一个可选偏好按必填字段处理，与同文件 `parseIde` 对可选字段的既有做法（`closed === undefined ? []`、`chat === undefined ? initialChat()`）相反 | `ff64b9c`：非字符串读作 `""`（跟随前台），其余状态照常解析 | 红：在 `8c1b50f` 上 `1 failed`、`20 passed`（21 项）；绿：修复后 `21 passed (21)` | FIXED（审核者自验） |
| M2A4-IR-F02 | P3 | 以后有人改动 `ThreadTasksLayer` 的结案标签、把 `reviewReady` 换回 Core 原值（M2-L06 修的就是这里） | 对话页标题下"可以审阅"在从未运行的会话上回归，而测试集保持全绿：L06 的红 / 绿只覆盖 Inspector 任务分页（`TaskStatePanel.test.tsx`），探针发现该缺陷时**对话页也在显示它**（`m2-a4/03` 快照），那也是用户最先看到的一处 | 把该处改回 `info.readyForReview ? "review" : "open"`：整份测试集没有一条失败（检索 `taskReadyForReview` 只命中 `TaskStatePanel.test.tsx`）；新测试在该实现上 `1 failed (1)` | 只有覆盖率缺口；实现本身正确（`useThreadTasks({ sessionId: session.id })` 拿到的是该线程自己的状态，第二个调用点传的就绪值与会话状态都对） | `8a263e3`：新增 `frontend/src/app/ThreadTasksLayer.test.tsx`（`created` 不说、`completed` 照 Core 的值） | 红：把该处规则换回 Core 原值时 `1 failed (1)`；绿：`1 passed (1)`；全量 888 项中同样绿 | FIXED（审核者自验） |

两条都是 P3：错的是"读取一个偏好"的边界处理与回归覆盖，不是钉住协议本身。按台账的严重度定义（P2 = 边界情况下的错误行为或**有实际成本**的可维护性问题），F01 丢弃全部 Tab 的代价不小，但触发需要外部改写或跨形状的构建；F02 是覆盖缺口。如果主设计师认为 F01 应按 P2 计，修复与证据已经就位，只需改严重度。

### 3.1 M2A4-IR-F01 的细节

`parseAgents` 在 `8c1b50f` 上：

```ts
const { tabs, activeTabId, mru, closed, nextId, inspectorPin = "" } = value;
…
if (typeof inspectorPin !== "string") return null;
```

`null` 不会命中解构默认值（只有 `undefined` 会），所以 `null` 与 `7` 都让整份 `agents` 状态无效；`deserialize` 对 `agents` 为 null 直接返回 null，于是 `store.read()` 依次尝试旧的 v1 键与 `initialState()`。测试用的 `sample()` 状态（首页 + 两个会话 Tab、固定 Tab 的顺序、IDE 有编辑器、模式 `ide`）只把该字段改成 `7`，`deserialize` 就返回 null——对用户就是回到初始状态（一个首页 Tab、Agents 模式，Tab、关闭历史与 IDE 全丢）。修复后的读取（`ff64b9c`）：

```ts
const pin = typeof inspectorPin === "string" ? inspectorPin : "";
```

证据：`persistence.test.ts` 断言 `7` 与 `null` 都读作 `""`，并且 `keys(restored) === ["", "b", "a"]`（样例里 B 是固定 Tab，排在 A 前）、`mode === "ide"`。红在 `8c1b50f` 上（`expected undefined to be ''`，`1 failed`、`20 passed`），绿在修复后（`21 passed`）。

**记录需要随之更正**：`IMPLEMENTATION.md` §9.1 现在的括号里写"类型不对时整份状态作废（与其它字段同规则）"——修复后应改为"类型不对时读作未跟随"。这条由实现负责人在摘入时更新（审核者不改实现记录）。

### 3.2 M2A4-IR-F02 的细节

`ThreadTasksLayer.tsx:86` 的规则与 Inspector 分页共用 `reviewReady`，代码本身没有问题；缺的是它自己的回归。新增的测试不渲染整个对话页，只把这一层渲染出来并读到它交给对话页的结案标签（`children` 拿到的 `resolution.label`），因此不依赖消息流、卡片与权限控件：

```tsx
const layer = (status: string) => (
  <ThreadTasksLayer session={session(status)} … delegationCeiling="propose">
    {({ resolution }) => <span data-testid="resolution">{resolution?.label ?? "none"}</span>}
  </ThreadTasksLayer>
);
// created + Core readyForReview:true → labels.taskResolutionOpen，且没有 taskReadyForReview；
// rerender completed → labels.taskReadyForReview。
```

红 / 绿与 `8a263e3` 见 §3 的表。

## 4. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 处置 / 建议 |
|---|---|---|---|
| M2A4-IR-O01 | P3 | 主体条与 `sessionStatus` 都要求主体会话在 `state.sessions` 里；前台的线程若不在 Core 的最近一页（100 个）里，Inspector 就没有主体条，`reviewReady` 的第二个参数也是 `undefined`（于是照 Core 的值说"可以审阅"）。可达路径只有 `useWorkbenchRoute` 写明的已知限制"比最近一页更旧的线程" | 不是缺陷，是已有窗口限制的延伸。若以后把会话窗口做成可翻页，"主体条"应改为按 id 读会话而不依赖窗口；那时一并处理 |
| M2A4-IR-O02 | P3 | 钉住只在这一会话位于 Core 最近一页时有效：更旧的被钉会话在重启后按"不在列表 → 回到前台"落地，下一次载入时它的 Tab 被丢弃，钉住一并取消。DESIGN §8 明说了这条规则，实现与记录都一致 | 按设计接受；在 `IMPLEMENTATION.md` §9.2 的"回到前台"决定里已有对应说明，不必改 |
| M2A4-IR-O03 | P3 | `useTaskState` / `useChecks` 在 effect 里清空显示数据，effect 在提交之后运行：主体从 A 换成 C 时，可能出现一帧"C 的标题、A 的任务状态 / 检查结果"。这是 Tab 切换早就有的模式，两个 hook 本切片未改；钉住 / 取消只是增加了一个触发入口。`useInspectorSubject` 自己的子 Agent 与检查点已经按 `loaded.sessionId` 挡住，没有这个问题 | 不在本次范围（未改动的模块）。若以后的帧测量抓到这一帧，按 `useSessionRuntimeState` 的做法用 `dataSessionId` 挡显示 |
| M2A4-IR-O04 | P3 | 标题链接的无障碍名称用 `labels.inspectorOpenSubject.replace("{title}", subject.title)`；`String.replace` 会把替换串里的 `$&`、`` $` `` 等当成特殊模式，标题里带这些字符时名称会变形 | 现在的标题来自 Core / 用户输入，出现 `$&` 才会触发；若标题成为可自由输入的字段，改用 replacer 函数（`replace(pattern, () => title)`） |
| M2A4-IR-O05 | P3 | 钉住在别处时，即使 Inspector 关闭（或在 IDE 模式下作为 `keptInspector` 挂在后面），`useInspectorSubject` 仍会在该会话自己的 `subagent.*` 事件后读一次子 Agent 与检查点。次数与前台会话的对话相同，没有放大 | 记录；若 Inspector 关闭期间 Core 调用成为瓶颈，再按打开状态门控读取 |
| M2A4-IR-O06 | P3（模块 2，A2-3 的测试） | 第一次全量 Vitest 运行时 `src/components/sessions/PulseInbox.test.tsx` 的"closes on Escape, then hands the focus back once the list is gone"失败一次（`1 failed`、`887 passed`）；该文件单独跑 4 / 4 通过，第二次全量运行 888 / 888 通过。A2-4 没有改它，失败信息没有留下焦点时序细节 | 与 `M1-L10` 同类的并行负载偶发，不归本切片。若再出现，由 A2-3 的负责人按焦点归还的时序查（`requestAnimationFrame` 与 jsdom 的焦点事件） |
| M2A4-IR-O07 | — | `IMPLEMENTATION.md` §9.3 的 Vitest "886 项"与 §9.4 的"887 项"不是矛盾：前者是 `bb868e7` 基线（M2-L06 的测试还没加），后者是 `2ae0207` 之后。审核者在 `8c1b50f` 上实测 121 文件 / 887 项，与 §9.4 一致 | 不是缺陷 |
| M2A4-IR-O08 | — | 文案与设计一致，包括设计自己那句略去"最大步数"的说明（实现逐字使用它）；"面板钉在另一个会话上……"在中文与英文都出现，且只有钉住在别处时出现 | 不是缺陷 |

## 5. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 类型 | `cd frontend && npx tsc --noEmit -p .` | 通过，退出码 0（`8c1b50f` 上一次，两个修复后一次） |
| 单元 / 组件（基线） | `cd frontend && npx vitest run` | **121 文件 / 887 项通过**（在 `8c1b50f` 上；与 `IMPLEMENTATION.md` §9.4 的数字一致） |
| 单元 / 组件（修复后） | 同上 | **122 文件 / 888 项通过**（新增 1 个文件 / 1 项；第一次全量运行有一次无关的 `PulseInbox` 偶发，见 `M2A4-IR-O06`，第二次全量为上述数字） |
| Playwright（受影响的 2 个 spec） | `cd frontend && env -u CI npx playwright test visual-tests/inspector-pin.spec.ts visual-tests/app.spec.ts` | **140 通过 / 0 失败**（2.4 分钟，Chromium，在 `8c1b50f` 上）。两个修复只改"读一个坏掉的钉住字段"的路径，这两个 spec 不经过它，故未重跑（没有用会占用共享屏幕的打包应用探针） |
| Playwright（规模核对） | `npx playwright test --list` | `Total: 214 tests in 8 files`——复现 `IMPLEMENTATION.md` §9.3 的"全量 214 项" |
| M2-L06 红（Inspector 分页） | 把 `reviewReady` 换回 `return readyForReview;` 后 `npx vitest run src/components/inspector/TaskStatePanel.test.tsx` | `1 failed`、`6 passed`（共 7 项）（"says ready for review only once the thread has run"）；复原后通过 |
| M2A4-IR-F02 红 / 绿 | 把 `ThreadTasksLayer` 的规则换回 `info.readyForReview` 后 `npx vitest run src/app/ThreadTasksLayer.test.tsx`；复原后同命令 | 红 `1 failed (1)`；绿 `1 passed (1)` |
| M2A4-IR-F01 红 / 绿 | `git show 8c1b50f:frontend/src/workbench/store/persistence.ts > …` 后 `npx vitest run src/workbench/store/persistence.test.ts`；修复后同命令 | 红 `1 failed`、`20 passed`（21 项）（`expected undefined to be ''`）；绿 `21 passed (21)` |
| 受影响的定向回归 | `npx vitest run src/workbench/store/persistence.test.ts src/app/ThreadTasksLayer.test.tsx src/components/inspector/TaskStatePanel.test.tsx` | 29 项全绿（修复后） |
| 探针 / 截图证据（只读核对，未重跑） | `report.json` 的 `steps[03..06].value`、`restarts`；快照 `03-pin-a.png`；截图 `inspector-pinned-1440-light.png` | 与 `ACCEPTANCE.md` §6.1 逐条一致：步骤 04 `settingsHidden: true`、`inA: true`、`inProject: false`、`runtimeA` 是工作树路径、`activity` 有 A 的 `tool.end`；步骤 05 存储的钉住是 A；`restarts` 96545 → 96633（1.852 s）；步骤 06 恢复为"已钉住"+ 按下、链接把 A 带到前台、取消后 `pins: [""]`。快照 `03` 里"可以审阅"出现在从未启动的会话上，**证实 M2-L06 的陈述** |
| Go | — | 没有改 Go，未跑 `go build` / `go vet`；Core 只读（`runtime/engine.go` 的 `RunShell`） |

逐条契约的结论：

| must-examine | 结论 | 依据 |
|---|---|---|
| 1. 命令的目标会话 | 通过 | `AgentsInspector` 把 `subject.sessionId` 传给 `onRunShell`；`useSessionMaintenanceActions.runShell(event, sessionId)` 原样送 `bridge.runShell`；Core `SessionHandle.RunShell` 用 `leaseWorkspace(ctx, s.ID)` 解析该会话的检出（工作树会话就是它的工作树）。会话级的 Task State 六个动作、检查、检查点、子 Agent 全部按主体 id 读。命令在提交时取当时的主体 id，钉住之后改变不影响在途命令；`refreshCurrent(subjectId)` 只有当它是前台会话时才写对话数据（`selectedRef`），不会把 A 的数据写进 B 的对话。钉住会话中途被删：Core 报错，界面给原因，不写别的会话 |
| 2. 过期数据 | 通过 | `useInspectorSubject` 的 `target` 在写入前核对仍是同一主体（`useInspectorSubject.test.ts` 6 项含"钉住已换走时丢弃回复"）；`elsewhere` 时在读到自己的数据之前显示空而不是前台的；任务 / 检查 / 窗口 / 运行分页的事件、子 Agent、检查点都按主体 id 取；前台对话的 `dataSessionId` 门槛未改 |
| 3. 钉住生命周期 | 通过（F01 已修） | `drop` 命中钉住的会话时取消（删除、载入时未知：`closeSessionTabs(…,"deleted")` 走 `drop`；`useWorkbenchRoute` 的载入 `drop` 同一条 match）；归档走 `close`，关闭 Tab / 关闭全部走 `removeTabs` / `closeAll`，都不碰钉住（`reducer.test.ts` 4 项）；不在列表 → 回前台（`inspectorSubject` 的两项）；store v2 往返、旧状态读作未钉住、坏值只丢钉住（`persistence.test.ts`） |
| 4. 运行分页在别处 | 通过 | `composerSettings={!subject?.elsewhere}` 同时关掉模型、权限 / 最大步数与语言服务，改为一句说明；这些写操作只在被关掉的区块里，`Inspector.test.tsx` 断言模型选择、最大步数与语言服务命令都消失、取消钉住后回来（权限选择与最大步数在同一个被关掉的区块里，没有单独断言，读代码确认）。子 Agent、终端、活动照旧 |
| 5. M2-L06 | 通过 | `reviewReady` 只对 Core 状态 `created` 收紧；Inspector 分页拿到主体会话的状态（`subjectSession?.status`），对话页拿到该线程自己的状态；两个调用点的红 / 绿在 §5（实现者的测试 + 本审核 `8a263e3` 补齐的第二个调用点） |
| 6. 无障碍与几何 | 通过 | 图钉是原生 `<button>`，`aria-pressed` 由 `IconButton` 的 `active` 给出；标题链接的名称是"打开 <标题>"（`inspectorOpenSubject`）；`inspector-pin.spec.ts` 在 280px、中英两种语言下量到分页不溢出、主体条不滚动、长标题截断、图钉不出界（本审核跑绿）；`--accent-soft` / `--accent-fg` 存在于 `tokens.css`，浅色截图核对 |
| 7. 记录准确性 | 基本准确 | §5 的证据核对行逐条对过 `ACCEPTANCE` §6.1 与 `IMPLEMENTATION` §9.3 的说法；唯一需要更正的是 `IMPLEMENTATION.md` §9.1 的括号（F01 之后已不成立），见 §3.1 |

## 6. 限制（本审核未能证明的）

- **打包应用探针**：按指示**没有运行** `scripts/ui-probe`（另一轮探针正在使用屏幕）。A2-4 的打包证据仍是实现负责人的归档运行（`2026-11-27T13-03-42Z-m2-a4`，6 / 6）；本审核只核对了它的 `report.json` 与快照，没有独立复现真实鼠标点击图钉、A 的工作树里执行命令、真实退出重启后保留这三件事。若要独立 PASS，需要一次不与他人并行的探针运行。
- **真实键盘 / VoiceOver**：`Tab` 到图钉、`Space` 切换、VoiceOver 读出名称"钉住活动面板"与按下状态、链接名称，只有 jsdom 组件测试与 Chromium 夹具的证据；ACCEPTANCE §6.2 已把它们列为 MANUAL_UAT_REQUIRED，本审核没有推翻。
- **减少动态效果**：主体条底色的 `transition` 在 `prefers-reduced-motion` 下的表现没有逐帧测量（`inspector-pin.spec.ts` 用 `emulateMedia(reducedMotion: reduce)` 只保证没有位移动画干扰测量）。
- **浅色 / 深色覆盖**：核对了归档的 `inspector-{following,pinned}-1440-light` 与深色探针快照，没有自己重新生成截图；`inspector-pinned-768-light` 只看了文件存在与 README 的描述。
- **全量 Playwright**：只跑了受影响的 2 个 spec（140 项）；`app.spec.ts` 与 `inspector-pin.spec.ts` 之外没有重跑（`--list` 的 214 项总数已核对）。两个修复之后没有重跑 Playwright（改动只影响坏值的读取路径）。
- **Core 侧**：没有构造真实的多智能体 / 工作树会话；"命令在 A 的工作树里"由 Core 的 `RunShell` 代码与实现负责人的探针证明，不由本审核的行为测试证明。
- **偶发**：`PulseInbox.test.tsx` 的一次并行负载失败（`M2A4-IR-O06`）没有在第二次全量中复现，机制未定。

## 7. 提交

| 提交 | 内容 |
|---|---|
| `8a263e3` | `M2A4-IR-F02`：`frontend/src/app/ThreadTasksLayer.test.tsx`（对话页"可以审阅"的回归；红 / 绿见 §3.2） |
| `ff64b9c` | `M2A4-IR-F01`：`persistence.ts` 把非字符串的 `agents.inspectorPin` 读作 `""`，`persistence.test.ts` 断言坏值只丢钉住、Tab / 顺序 / 模式保留（红 / 绿见 §3.1） |
| 本报告 | 本分支 HEAD |

摘入后请一并更新：`IMPLEMENTATION.md` §9.1 的括号（F01）、§9.4 的测试数量（888 项 / 122 文件）、`REVIEW_LEDGER.md` 的 M2-L06 行（独立复核结论）与模块 2 的 A2-4 独立审核表、`FEATURE_TRACEABILITY_MATRIX.md` 的"独立审核 PENDING"。
