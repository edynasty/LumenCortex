# S5 Shell 范围的动效逐项核对与帧测量 — 独立审核报告

> 审核者：`S5IndependentReview`（没有参与 S5 的实现，也没有参与 S4 审核的修复）。
> 运行时报告的模型：`local/combo/deepseek-v4.1-flash`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-s5`，分支 `review/desktop-2.0-s5`，起始 `f8db59f`（与实现分支 `feat/desktop-2.0-workbench` 的 HEAD 相同）。
> 本报告所在的提交是本分支 HEAD；唯一的修复提交 `d3ec81e` 排在它之前。

## 1. 范围

**任务 A：S5 独立审核**（区间 `758c403..f8db59f`，均在本分支上）：

- `c852e17` 外壳：`components/app-shell/InspectorFrame.tsx`（两个工作区的右侧栏按工作区固定 DOM 顺序，模式切换不再移动节点）、`.rail-top` 淡入、停靠侧栏只靠宽度（去掉整块 `opacity` 淡入淡出、槽关闭后 `visibility: hidden`）、`InspectorFrame.test.tsx`
- `7f72850` Tab：注意圆点只出现一次、拖动落点线即时（`workbench/tabs/tabs.css`）
- `a2ed26c` 对话：已画出的历史在切回时不重播 `rise-in`（`components/thread/drawn-messages.ts` 的 `useSettledThrough`、`MessageItem.tsx`、`WorkGroup.tsx`、`ThreadWorkspace.tsx`、`drawn-messages.test.ts`、`thread.css`）
- `eb6484d` 动效：全部生产样式表写明曲线、进入 `--ease-out`、退出 `--ease-in`；`src/test/architecture.test.ts` 的动效约束（`AC-M-01`）
- `be2a847` 探针：`scripts/ui-probe/prelude.js` 的 `probe.frames`、`probe.motion`，`run.mjs` 的 `// @shown`，场景 `scripts/ui-probe/scenarios/m1-s5/`（**只读核对逻辑与断言，没有运行打包应用**）
- `f8db59f` 文档：DESIGN §9、IMPLEMENTATION §10、ACCEPTANCE §3.7、`verification/UI_PROBE.md` §5.1、`verification/runs/README.md` 的 2026-11-27T04-* 行、动效规格 §3.2 / §3.9 / §5 / §6 的修订

**任务 B：复核 S4 审核的两个修复**（另一位审核者 `S4IndependentReview` 所写，我没有参与）：`1d69027`（`S4-IR-F01`，All Tabs 在上层组件重新渲染时保住键盘光标所在行）、`06fbf7a`（`S4-IR-F02`，无前缀的查询列出全部匹配命令）。

对照的契约：[DESIGN.md](../../module-1-shell/DESIGN.md) §9（§9.3 已知未达标）、§6（模式切换）；[LC_DESKTOP_MOTION_SPEC.md](../../LC_DESKTOP_MOTION_SPEC.md) §2、§3.1–§3.5、§3.7、§3.9、§4、§5、§6；[IMPLEMENTATION.md](../../module-1-shell/IMPLEMENTATION.md) §10；[ACCEPTANCE.md](../../module-1-shell/ACCEPTANCE.md) §3.7、§4 第 13–14 条；[UI_PROBE.md](../../verification/UI_PROBE.md) §5.1；[runs/README.md](../../verification/runs/README.md) 的 2026-11-27T04-* 行；`LC_DESKTOP_ACCEPTANCE_CRITERIA.md` 的 `AC-M-01`…`AC-M-06`；[reviews/s4/REVIEW.md](../s4/REVIEW.md)。

没有修改：Core（`go.mod` 的 `v0.1.4` 未动）、主实现工作树 `wt/desktop-2.0-workbench`、其它工作树、`REVIEW_LEDGER.md`、除本报告外的任何文档（包括我发现数字对不上的 DESIGN §9.3 与 §9.1——本分支按指示不改文档，只能记录）。没有推送、合并、打标签、rebase。**没有运行打包应用探针**（按指示）。Playwright 只用 34146 端口（临时配置，见 §5）。

## 2. 发现

| ID | 严重度 | 触发 | 影响 | 复现 | 根因 | 修复提交 | 红 / 绿证据 | 状态 |
|---|---|---|---|---|---|---|---|---|
| S5-IR-F01 | P3 | 有人把尺寸过渡或第六个时长写成 CSS **长写属性**：`transition-property: width; transition-duration: var(--dur-panel)`、`transition-delay: 400ms`，或在 `animation` 的第二个时间值里写 `300ms` | `AC-M-01` 的两条保证——"尺寸过渡只在规格 §5 列出处""只用 5 个时长 Token"——可以这样被违反，而 `npx vitest run` 仍然全绿；这套自动约束是 `AC-M-01` 唯一的自动化证据，等于没有防线 | 在预修树上放一个临时样式表，写上面三种形式（再各加一个等价形式）：交付版守卫对它们**一个都不报**（见下）；修复后才报出 | 守卫的声明正则只认 `transition` / `animation` 与 `-duration` / `-timing-function`；每个层只看 `times[0]`，所以第二个时间值（延迟）逃过时长检查；`subject` 只在简写里取，`transition-property` 的尺寸属性因此也不进 §5 白名单 | `d3ec81e`（把遍历提成 `motionProblems(file, text)`，读 `-property` / `-name` / `-delay`，检查每一个时间值，`transition-property` 的尺寸属性同样过白名单；并加一个断言三种写法的常驻用例，守卫不能再悄悄变窄） | 红：在 `f8db59f` 上以交付版守卫（只替换行为、保留新用例）跑 → `AssertionError: expected [] to deeply equal [ …(3) ]`，`Received: []`；绿：`architecture.test.ts` 8 / 8，全量 `112 个文件 / 790 个测试`。另：新守卫在 `758c403` 上仍报**同样 50 处**（42 处无曲线 + 8 处进入曲线不对），没有误报 | **FIXED**（我自己写的修复，按工作区规则不能自称独立 PASS） |

### 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 为什么不动 / 最小可选做法 |
|---|---|---|---|
| S5-IR-O01 | P3 | 探针 `m1-s5/03` 的 `absent: { tabSwitch: ["rise-in"] }` **抓不到它要抓的回归**。`probe.frames` 在动作后**一帧**采样一次 `document.getAnimations()`；而切 Tab 之后对话的消息不是同步到的：`useSessionRuntimeState` 在会话变化时把消息清空（`shown === false` → `NO_MESSAGES`），再等 `bridge.messagePage` 回来才重绘（`useSessionRuntimeState.ts:36,66-77,203-204`）。归档运行 `2026-11-27T04-28-33Z-m1-s5` 三次 `tabSwitch` 的 `animations` 都只有 `background-color, box-shadow, color, opacity`（Tab 的悬停 / 激活过渡），没有消息节点，正说明采样时消息还没画出来。所以"切回已显示过的对话没有 `rise-in`"这条只能由 `drawn-messages.test.ts` 证明，打包应用里没有证据 | 修它要改探针的采样方式（把整个测量窗口里出现过的动画名累积起来，或用 `until` 等到消息节点出现后再采样），而本次审核**不能运行打包应用**，改了也无法证明红 / 绿。列为 §6 第 1 项 |
| S5-IR-O02 | P3 | `probe.motion` 的 `response` / `moving` 分界比文档**晚一帧**：代码取 `first = after[1]`，`moving = after.slice(2)`（`prelude.js`），即 `applied` 之后的第一、二个间隔都算"响应"，第三个起才算"运动中"；而 [UI_PROBE.md](../../verification/UI_PROBE.md) §5.1 与 DESIGN §9.2 写的是"到**第一帧**结束"为响应、其后为运动中。后果：落在 `applied` 后第二帧的卡顿只受 100 ms 的响应预算约束——一次 200 ms 的过渡里约 33 ms（约 16% 的帧）不受 20 ms 约束 | 这是"多算一帧"的宽松，不是收紧；判定与验收记录仍成立（归档里 IDE 侧栏的慢帧是在 `moving` 池里被看到的）。最小改法：`response = after[0].at`、`moving = after.slice(1)`。改动属探针，同样无法在本次审核里运行验证 |
| S5-IR-O03 | P3 | DESIGN §9.3 的数字与验收运行对不上：§9.3 写"每次开合在约第 55 ms 有一帧 **21–29 ms**（运动中第 95 百分位 **22–30 ms**）"，而归档验收运行 `2026-11-27T04-28-33Z-m1-s5` 的同一步骤是 `sidebarClose` p95 **32 ms**、max **41 ms**（慢帧在 `at=57/67/76`，`gap=24/32/41`），`sidebarOpen` p95 **28**、max 30；21–29 / p95 22 只属于 `2026-11-27T04-22-58Z-sidebar-terminal-ab` 那一次。IMPLEMENTATION §10 与 ACCEPTANCE §3.7 用的是宽的 21–41 / 28–32，只有 DESIGN §9.3 与动效规格 §6 用窄的 | 文档数字，本分支不能改。最小改法：DESIGN §9.3 与 MOTION_SPEC §6 改引验收运行的 21–41 / p95 28–32，A/B 诊断的 21–29 单独注明来源 |
| S5-IR-O04 | P3 | "侧栏的整块淡入淡出……每轮 12 次开合中有 **1–9** 个间隔超过 20 ms（多轮），去掉后每轮 **0–1** 个"（DESIGN §9.1、IMPLEMENTATION §10、`c852e17` 说明）在归档里**没有对应运行**：`04-22-58Z` 是终端开 / 关的 A/B，不是淡入淡出的 A/B；最接近的 `04-12-56Z-m1-s5`（修复前的 S5 工作树）`sidebarClose` 是 p95 19、max 22、1 个慢帧 | 数字来自一次性诊断，没有留档。最小改法：补一次"淡入淡出开 / 关"的诊断运行并归档，或把这句话改成"一次性诊断测得，未归档" |
| S5-IR-O05 | P3 | 动效规格 §3.9 的"Agent 面板的会话 Tab 切换／无／内容立即替换"对**本窗口从未画过**的对话不成立：面板里 `ConversationView` 只有一个，`ThreadTasksLayer key={current.id}` 每次换会话都重挂，`useSettledThrough` 于是以 `drawnThrough(新会话) = -1` 起手，消息从 Core 到达时**每条都做 `rise-in`**（`agent-panel-conversation` → `ThreadWorkspace`） | 不是 S5 引入的：`a2ed26c` 之前所有消息本来就都浮入。要不要给面板单独一条"换会话即静止"的规则属于产品决定（面板是模块 3）。最小做法：`ConversationView` 的 `variant === "panel"` 传一个"挂载即全部 settled"的开关，或把 §3.9 那一行改成"首次画出可淡入" |
| S5-IR-O06 | — | `.tool-list`（`thread.css:120`）有自己的 `fade-in`，而 `.work-group.is-settled { animation: none }` 只关掉组本身、不会传给子元素；如果某个 settled 的组在重挂时是展开的，它的工具时间线仍会重播 | 今天看不到：`WorkGroup` 的 `expanded` 在挂载时重置为 `Boolean(live)`，而 settled 的组不会是 live，所以重挂时一定是收起的，`.tool-list` 根本没渲染。将来若"展开状态跨重挂保留"，需要补 `.work-group.is-settled .tool-list { animation: none }` |
| S5-IR-O07 | — | 在 Tab **关闭期间**到达的消息，在切回时仍然浮入（静止截止线是"上次画出时的最后一条"）；一次长时间后台运行之后，切回会看到一截消息一起浮入，观感上像 §3.3 要禁止的重播 | 按 §3.3 的字面（"仅新内容淡入"）这是对的；但"切回一个活着但不可见的面板不做动画"也说得通。若要后者，最小改法是"重挂一律视为已缓存"（把 settled 截止线设为 `Infinity`）。留给设计负责人 |
| S5-IR-O08 | — | `.rail-top` 的 `fade-in` 不只在模式切换时播：首次绘制会播一次；窗口跨 1180（`COMPACT_MAX`）时活动栏在窗口主体与抽屉之间搬移（重挂）也会播一次 | 无害，记录在此，免得把"改变窗口宽度时图标淡入"当成模式切换的缺陷 |
| S5-IR-O09 | — | §5 白名单识别不了**自定义属性**：`.lc-window { transition: --sidebar-current …, --inspector-current … }` 通过，因为 `--sidebar-current` 不在 `LAYOUT` 列表里；将来第三个注册长度做逐帧布局也不会被报出。规格 §5 只允许这两个 | 需要一句设计判断（自定义属性算不算"尺寸属性"）。最小做法：`LAYOUT` 加 `--[a-z-]+`，白名单里补上这两个；本次不动，因为它会改变一条判定口径而不是修一个错误 |

## 3. 契约逐项核对

| 契约 | 结论 | 证据 |
|---|---|---|
| §2 只用 5 个时长、3 条曲线 | 符合（守卫已补强，见 F01） | `tokens.css:75-83` 是唯一的 token 来源；`architecture.test.ts` 的 `DURATIONS` / `EASINGS`；`758c403` 上报出 42 处没有曲线，`eb6484d` 逐条写明 |
| §2 进入 `--ease-out`、退出 `--ease-in` | 符合 | 守卫的 `ENTER` / `EXIT` 集合；`758c403` 上 8 处用 `--ease-standard` 的进入被报出（`.sidebar-body`、`.main-pane`、`.scrim`、`.ide-sidebar-view`、`.tp-pane`、`.draft-bar-in`、`.tool-list`、`.tab`），`eb6484d` 全部改正 |
| §3.1 停靠侧栏只有宽度（`--dur-panel` · `--ease-out`） | 符合 | `.sidebar-frame` 已无 `opacity` 过渡（`shell.css:124-132`）；`--sidebar-current` 的一条过渡带动槽、标题行前段与主区（`shell.css:20`）；槽 `overflow: hidden` 裁剪；关闭 200 ms 后才 `visibility: hidden` |
| §3.1 右侧栏只有宽度（`--inspector-current`） | 符合 | 同上；`InspectorFrame` 的两个视图宽度由 `--inspector-w` / 行内 `width` 给，隐藏的一侧 `position: absolute` 不参与布局 |
| §3.1 抽屉进 / 出、遮罩 | 符合 | `drawer-start` / `drawer-end` `--dur-panel` · `--ease-out`，`*-out` `--dur-fast` · `--ease-in`（`shell.css:220-231`）；`.scrim` 进 `--dur-base` · `--ease-out`、出 `fade-out --dur-fast --ease-in`（`shell.css:215,229`） |
| §3.1 底部面板开合 / 最大化：无动画 | 符合 | `.bottom-dock` 没有过渡，`[hidden]` 直接 `display: none`；`bottom-dock` 只随 `--terminal-h` 变高，无高度过渡（`shell.css:88-91`） |
| §3.2 模式切换：滑块 `transform`+宽度、`.rail-top` 图标集、侧栏内容、主区内容淡入，外框不动 | 符合 | `mode-switch.css:22-24`（`transform` / `width` `--dur-base` · `--ease-standard`，且在 §5 白名单里）；`shell.css` 的 `.rail-top`；`.sidebar-body`、`.main-pane` 的 `fade-in --dur-base --ease-out`；`.rail` / `.toolbar` 无过渡。归档 `modeIde` 采样到 `transform, width, color, fade-in` |
| §3.2 两个工作区宽度不同时直接到位 | 符合 | `AppShell` 的 `is-snapping`（一次提交关闭过渡，`useLayoutEffect` 里先强制读一次样式），`shell.css:27` |
| §3.2 留在后面的工作区里什么都不重播 | 符合 | `InspectorFrame` 固定顺序（按 `mode` 排序），`InspectorFrame.test.tsx` 用 `MutationObserver` 断言切换无 `childList` 变动；归档红运行 `04-12-56Z` 报出 3 个重播（`inspectorEnter @ sheet inspector`、`fade-in @ tp-pane`、`fade-in @ tab is-active`），修复后的验收运行 `behind` 为空 |
| §3.2 整个切换不超过 `--dur-page` | 符合 | 最长的元素是 `--dur-base` 160 ms；滑块也是 160；`--dur-page` 220 只用于设置命中项与（不存在的）模式交叉 |
| §3.3 Tab 悬停 / 激活 / 新 Tab 出现 / 关闭 / 内容切换 / 圆点 / 溢出滚动 | 符合 | `tabs.css`：`.tab` 的 `background`/`color` `--dur-fast` · `--ease-standard`、`fade-in --dur-fast --ease-out`；`.tab-dot` `fade-in --dur-base --ease-out`（出现一次后静止，无 `infinite`）；关闭无动画（直接移除）；`useTabListScroll.ts:21` 直接写 `scrollLeft`（非平滑） |
| §3.3 已缓存的内容切回不做动画 | 符合（代码 + 单测；打包应用见 O01） | `drawn-messages.ts` 的 `useSettledThrough`；`thread.css:40` 的 `.is-settled { animation: none }`；`drawn-messages.test.ts` 两个用例（重挂后静止、之后到达的仍浮入、同一视图换对话重新读取）；`InspectorFrame` 之上的 `ThreadTasksLayer key` 让"切回"必然是重挂，符合注释里的假设 |
| §3.4 Tab 组 | 不在本切片 | 编辑器组在模块 3（§9.4） |
| §3.5 拖动：落点线 `--dur-instant`、其余即时、拖动期间关闭过渡 | 符合 | `.tab-drop` `fade-in --dur-instant --ease-out`（`hidden` 解除时 WebKit / Chromium 重新开始动画，见 `LumenIndicator.tsx:12` 的同一结论）；`.tabstrip-list.is-reordering .tab { transition: none; animation: none }` |
| §3.7 Inspector 主体 / 分页切换 `--dur-fast` · `--ease-out` | 符合 | `inspector.css` 的 `.tp-pane` 由 `--dur-base` · `--ease-standard` 改为 `--dur-fast` · `--ease-out`（`eb6484d`） |
| §3.9 活动栏切换侧栏视图 `--dur-fast` · `--ease-out`（切回已显示过的视图同样淡入） | 符合 | `.ide-sidebar-view:not(.is-away) { animation: fade-in var(--dur-fast) var(--ease-out) }`；归档 `viewSwitch` 采样到 `fade-in`，`duration` 120 |
| §3.9 Agent 面板会话 Tab 切换：无 | **不符合**（本窗口未画过的对话） | 见 O05 |
| §4 减少动态效果：进入 / 退出即时，宽度即时，运行指示静止，信息不靠动画传达 | Chromium 符合；WKWebView 未验证 | `tokens.css:270-274`：`--dur-*: 1ms`、`transition-duration: 0s !important`、`animation-duration: 1ms !important`；`visibility` 的 200 ms 延迟随之降到 1 ms；Playwright 全程 `reducedMotion: "reduce"` |
| §5 可动画属性 / 尺寸过渡白名单 | 符合（守卫已补强） | `LAYOUT` + `LAYOUT_ALLOWED` 四条：模式滑块宽度、Tab 条解锁宽度（两条）、记忆用量条；`--sidebar-current` / `--inspector-current` 属 §3.1 的例外（见 O09 的口径说明） |
| §5 模式切换时同时进行的动画元素 ≤ 4 | 符合（代码层面 4 处） | `.rail-top`、`.sidebar-body`、`.main-pane`、`InspectorFrame` 的前台视图；探针按名字去重（`transform, width, color, fade-in`），不能数元素个数，所以这一条只有代码证据 |
| §5 动画期间不读布局 / 终端跟手 | 符合 | 每次布局所有权变化只在 `useLayoutEffect` 里读一次 `getComputedStyle`（`AppShell.tsx:158`），不是逐帧；终端由 `ResizeObserver` 随容器重算：归档 `04-28-33Z` 每次侧栏 / Agent 面板过渡 `ptyResizes = 2`、`gridChanges = 2`，侧栏视图切换 `0 / 0` |
| §5 帧预算（响应 ≤ 100 ms；运动中 p95 ≤ 20 ms） | 部分（与验收记录一致） | 归档 `04-28-33Z`：Agents 侧栏开 18 / 合 23、768 抽屉进 18 / 出 25、IDE 侧栏（终端打开）合 32 / 开 28、其余 ≤ 19；`04-12-56Z`（修复前）侧栏合 19。见 O02（分界口径） |
| §6 风险与退路：IDE 侧栏 + 终端 | 已知未达标，记录方式符合 | DESIGN §9.3（P3，评分 28）、IMPLEMENTATION §10、ACCEPTANCE §3.7 都写了；`04-22-58Z` 的 A/B（终端关闭 112 帧无超 20、终端打开 110 帧中 8 个 21–29 且都在约第 55 ms）支持"终端打开才有"。数字口径见 O03 |
| `AC-M-01` | 符合（本次补强守卫） | `architecture.test.ts`；`758c403` 红 50 处；F01 补上长写属性与延迟 |
| `AC-M-02` | Chromium 符合；打包应用未执行 | 见 §4 的 OWNER 第 14 条 |
| `AC-M-03`（关闭菜单 / 关闭 Tab / 卡片换列无退出动画、无收拢动画） | 符合 | Tab 关闭直接移除：`TabStrip` 不用 `usePresence`，`tabs.css` 没有退出动画；上下文菜单与弹出层只有进入（`pop-in` / `pop-in-up`，`primitives.css:13-15`、`base.css:163`），没有 `*-out`；退出动画只存在于对话框与抽屉（`usePresence` 只被 `Dialog` / `Drawer` / 错误提示条使用），属规格 §3.1 / §3.8 明列的部分。卡片换列不在本切片 |
| `AC-M-04` | 部分（Shell 范围） | 见上表与 ACCEPTANCE §3.7 |
| `AC-M-05`、`AC-M-06` | 只有代码核对 | `is-resizing` / `is-resizing-row` / `is-reordering` 关闭过渡；CSS 过渡可中途改向。§9.4 已把"过渡中打断、拖动期间测帧"留给下一轮 |
| DESIGN §9.1 现状核对表的十条处置 | 除 O03 / O04 的同一句外，逐条对得上 | 曲线 42 / 进入 8 / 总计 50（我在 `758c403` 上复现，数字与 `eb6484d` 的实际改动一致）；侧栏去掉 opacity；`.rail-top`；`InspectorFrame`；`drawn-messages`；圆点与落点线；终端规则改为每过渡 1–3 次（归档实测 2）；滑块已改为滑动（S3）；无 `will-change`（全仓 grep 为空）；溢出滚动即时 |
| DESIGN §9.2 帧预算的判定方式 | 与代码基本一致，分界差一帧 | 见 O02；"响应 ≤ 100 ms、运动中 p95 ≤ 20 ms、每次运行必须看到规格要求的动画在跑"三条都在 `m1-s5/03-05` 里实现 |
| DESIGN §9.4 不在本切片 | 与范围一致 | §3.4、§3.6–§3.9 其余、`AC-M-05` / `AC-M-06`、活动窗口 / 120 Hz |
| DESIGN §9.5 验收 | 符合（`§3.3` 与探针一项见 O01） | `AC-M-01` 架构测试；`AC-M-04` 逐项归档；`§3.2` 后面的工作区（`behind` 数组）；`§5` 终端尺寸 |
| IMPLEMENTATION §10 | 对得上 | 提交清单；"其余 12 个样式表只改曲线"（`base`、`overlays`、`composer`、`context`、`ide`、`inspector`、`primitives`、`review`、`scm`、`draft-bar`、`plugins`、`sidebar`）；"实际 42 处没有曲线、8 处进入曲线不对"；`m1-s5` 5 / 5；其余 8 场景 16 / 26 / 8 / 24 / 13 / 14 / 14 / 5（我逐份 `report.json` 数过步数） |
| ACCEPTANCE §3.7 的数字 | 逐项对得上 | 响应 39–54（`modeIde` 39、`modeIdeFirst` 43、`modeAgents` 54、`inspectorOpen` 49、`inspectorClose` 50、`newTab` 46）、p95 17–18；Tab 切换 41、`⌘T` 33 且无过渡；Agents 侧栏开 18 / 合 23（34 帧、2 个 23–24）；抽屉 18 / 25（18 帧、1 个 25）；IDE Agent 面板 18 / 18、视图切换 6 次 19（`04-19-10Z` 另一次 22）、侧栏 28–32；"实测都是 2 个尺寸"（`ptyResizes` 全为 2、视图切换 0）。Vitest "112 个文件 / 789 个测试"与我在 `f8db59f` 上跑出的一致；"Playwright 全量 204 / 204"与我在 34146 上跑出的一致 |
| `verification/runs/README.md` 的 04-* 行 | 对得上 | `04-12-56Z` 的三条失败原文与 `report.json` 逐字相同；`04-19-10Z` / `04-19-51Z` 的 budget（31/29/22、30/28）；`04-22-58Z` 的 112 帧 / 110 帧 8 个 21–29；`04-28-33Z` 5 / 5 与 budget（23、32/28、25）；其余 8 个场景的步数。唯一无法从归档核对的是一句"代码与 `be2a847` 相同（尚未提交）"（构建号只写了 `758c403-dirty`） |
| UI_PROBE §5.1 的 `probe.frames` / `probe.motion` 描述 | 基本一致，`response` 的定义差一帧；`@shown` 确实接上 `placeWindow` | `run.mjs:283-302,379-390`；`prelude.js` 的 `frames` / `motion`。见 O02 |
| MOTION_SPEC §3.2 / §3.9 / §5 / §6 的本次修订 | 与实现一致（§6 的数字见 O03） | 滑块改为"`transform` 与宽度"（S3）；`.rail-top`；"后面什么都不重播"；§3.9 新增活动栏视图切换一行并写明 `--dur-fast`；§5 的尺寸白名单与终端规则 |

## 4. 任务 B：S4 审核修复的复核

方法：在临时分离工作树里，把**只有**回归用例的那部分 diff（`git diff <fix>^ <fix> -- <测试文件>`）应用到修复的父提交上跑红；再在本分支（`f8db59f`，含两项修复）上跑绿。两棵临时工作树都在 `/tmp`，`node_modules` 以符号链接指向本工作树的依赖，结束时已 `git worktree remove`。

| 项 | 结论 | 红（父提交） | 绿（本分支） |
|---|---|---|---|
| `S4-IR-F01`（`1d69027`，父 `8ca750d`）All Tabs 在"同样的一组 Tab 的新数组"重渲染后保住键盘所在行 | **VERIFIED** | 在 `8ca750d` 上只加新用例：`FAIL src/workbench/tabs/TabStrip.test.tsx > TabStrip overflow > keeps the arrowed-to row when the owner re-renders with the same tabs, so Enter opens that tab`，`Error: expect(element).toHaveTextContent()` / `Expected element to have text content: Source Control` / `Received: New thread`（`TabStrip.test.tsx:311`）；`Tests 1 failed、30 skipped（31）` | `Test Files 1 passed (1)`、`Tests 31 passed (31)` |
| `S4-IR-F02`（`06fbf7a`，父 `1d69027`）无前缀查询列出全部匹配命令 | **VERIFIED** | 在 `1d69027` 上只加新用例：`AssertionError: expected [ <button …(6)>…(2)</button>, …(7) ] to have a length of 12 but got 8`（`CommandPalette.test.tsx:185`）；`Tests 1 failed` | `Test Files 1 passed (1)`、`Tests 12 passed (12)` |

代码层面另核对：`S4-IR-F01` 把列表身份改成 `shown.map((tab) => tab.id).join("\n")`，`useListCursor` 用 `Object.is` 比较，字符串相等即不归零——过滤（行数变）与关闭 Tab（id 变）仍会归零，符合 `useListCursor` 的注释。`S4-IR-F02` 只取消命令分区的截断，会话与设置仍 `slice(0, SECTION_MAX)`（`CommandPalette.tsx:166,173`）。

## 5. 实际运行的命令与结果

1. `cd frontend && npm ci` — 成功（`npm` 只警告 `esbuild`、`fsevents` 的安装脚本未在 allowScripts 中）。没有使用主实现工作树的 `node_modules`。
2. 起点 `f8db59f`：`npx tsc --noEmit` **exit 0**；`npx vitest run` **112 个文件 / 789 个测试通过**（与 ACCEPTANCE §3.7 的数字一致）；`go build ./...`、`go vet ./...` 通过；`go test -count=1 ./...` — `LumenCortex-Desktop ok 0.746s`、`internal/backend ok 22.765s`，exit 0。
3. 起点 `f8db59f`：`npx playwright test -c playwright.review.config.ts`（临时配置：`baseURL http://127.0.0.1:34146`，`webServer: npx vite --port 34146 --strictPort`，`url …/visual.html`，`reuseExistingServer: false`，其余与 `playwright.config.ts` 相同；未提交，结束时已删除）— **204 passed（3.7 m）**。
4. `git worktree add --detach /tmp/s5rv-red 758c403`（`node_modules` 软链到本工作树），把 `eb6484d` 的 `architecture.test.ts` 放到它的 `src/test/` 上跑动效约束：`AssertionError: expected [ …(50) ] to deeply equal []` — **50 处**，其中 42 条 `no curve named (falls back to ease)`、8 条 `entrance … must ease out`（`.sidebar-body`、`.main-pane`、`.scrim`、`.ide-sidebar-view`、`.tp-pane`、`.draft-bar-in`、`.tool-list`、`.tab`）。这同时回答"这套约束能不能失败"与 DESIGN §9.1 的 42 / 8 / 50。
5. 同树、同一份守护，放一个临时 `src/test/__probe_motion.css`（8 种写法）跑动效约束：交付版只报出 `duration 160ms` / `curve ease` / `animation 300ms` 这类简写形式，对 `transition-property: width`、`transition-delay: 400ms`、`animation … 300ms`（第二个时间值）、`transition … 400ms`（第二个时间值）、`transition: --sidebar-current …` **一个都不报**（即 F01 的红）。临时文件与临时工作树结束前已删。
6. F01 红：把本分支的新用例放到 `f8db59f` 的树上、**只把守卫的行为退回交付版**（保留 `motionProblems` 提取与新用例）→ `AssertionError: expected [] to deeply equal [ …(3) ]`，`Received: []`。修复后：`npx vitest run src/test/architecture.test.ts` **8 / 8 通过**。
7. F01 无误报核对：把修复后的守卫放到 `758c403` 的树上跑 → 仍是 **50 处**（42 + 8），与 `eb6484d` 交付时的数字相同。
8. 修复后本分支：`npx tsc --noEmit` **exit 0**；`npx vitest run` **112 个文件 / 790 个测试通过**（多出 F01 的一个用例）。Playwright 与 Go 的结论沿用第 2、3 项：本次唯一的改动是 Vitest 用的 `architecture.test.ts`，不在 Playwright 的 `testDir`（`visual-tests`）里，也没有改 Go 代码，所以 204 / 204 与两个 Go 包覆盖的正是 HEAD 的应用代码。
9. 任务 B 的红 / 绿：见 §4（`npx vitest run src/workbench/tabs/TabStrip.test.tsx -t "arrowed-to row"` 与 `…/CommandPalette.test.tsx -t "not the first eight"`，`--reporter=verbose` 取判定输出）。
10. 归档只读取证：`jq` 读 `docs/desktop-2.0/verification/runs/2026-11-27T04-{12-56,19-10,19-51,22-58,26-24,26-47,27-22,27-30,27-47,28-13,28-33,29-13,29-37}Z-*/report.json`，逐项核对 §3 表里的响应 / p95 / 慢帧时刻 / `ptyResizes` / `gridChanges` / 每个场景的步数。

没有运行：打包应用探针（`scripts/ui-probe/run.mjs`，按指示）、`vite build`、`scripts/build-macos.sh`、`wails build`。

## 6. 需要实现者在打包应用里做的事（PROBE_REQUIRED）

1. **§3.3 的探针断言要能失败（O01）**。现在的 `absent: { tabSwitch: ["rise-in"] }` 只在动作后一帧看一次动画，而消息是之后从 Core 到的。做法：让 `probe.frames` 在测量窗口内**累积**见过的动画名（每帧 `document.getAnimations()` 取并集），或先 `until(() => probe.q(".thread-view .msg-assistant"))` 再采样；然后在 `a2ed26c^` 的探针包上跑 `m1-s5/03`，该步应**红**（`tabSwitch` 里出现 `rise-in`），在含 `a2ed26c` 的包上为绿。否则 ACCEPTANCE §3.7 的"§3.3 探针 PASS"应改成"只有单测"。
2. **§3.9 Agent 面板换会话（O05）**：IDE 模式下，面板里开两个对话的 Tab，交替点第二个 / 第一个（其中至少一个是本窗口第一次打开）；看消息是否整批浮入。若要按 §3.9 的"内容立即替换"，请改代码；若接受"首次画出可淡入"，请改规格那一行。
3. **侧栏关闭后的焦点顺序与 VoiceOver（代码层面无法替代）**：把焦点放进侧栏（Tab 到某条对话行），按 `⌘B` 收起；再按 Tab，焦点**不应**进入已隐藏的侧栏；VoiceOver 也不应读到它。再展开，确认焦点落点合理（`visibility` 的 200 ms 延迟期间控件仍可聚焦，减少动态效果时该延迟为 1 ms）。
4. **`AC-M-02`（减少动态效果）在 WKWebView 下**：系统设置 > 辅助功能 > 显示 > 减少动态效果，重复 Owner 清单第 13 条（模式切换、侧栏与 Inspector 开合、768 抽屉），确认全部即时、运行指示静止、信息都在（这是验收 §4 第 14 条的未完成部分）。
5. **`.rail-top` 淡入（O08）**：在真实窗口里确认模式切换时只有活动栏的图标集淡入、外框不动；再改变窗口宽度跨 1180，确认活动栏搬进 / 搬出抽屉时的淡入可以接受。
6. **已知未达标项复测**：IDE 里终端打开时开合侧栏的那一帧（DESIGN §9.3）。复测时机是终端随 VS Code 工作台（`LC-D13`）换渲染时；数字请按 O03 统一为验收运行的 21–41 ms / p95 28–32。
7. **O04 的补测**：若保留"去掉侧栏淡入淡出后慢帧从每轮 1–9 个降到 0–1 个"这句话，请做一次"淡入淡出开 / 关"的诊断运行并归档；否则改口径。

## 7. 结论

**PASS WITH FIXES**。S5 的四项代码改动（`InspectorFrame` 固定顺序、`.rail-top` 淡入、侧栏只靠宽度、注意圆点与落点线、已画出的历史不重播、全部样式表写明曲线）在代码、Vitest、Playwright（Chromium，全程减少动态效果）、Go 与归档的打包应用测量层面与 DESIGN §9、动效规格 §2 / §3.1–§3.5 / §3.7 / §3.9 / §5 对得上；`AC-M-04` 的 Shell 范围实测成立，IDE 侧栏 + 终端那一项按文档记为 P3 未达标。我另发现并修复 1 个 P3：`AC-M-01` 的架构守卫只认简写，尺寸过渡与第六个时长可以写成长写属性绕过去（`S5-IR-F01`）。九条观察项按理由保留：`O01`、`O02` 是探针的采样 / 分界口径（改探针无法在本次审核里运行验证），`O03`、`O04` 是文档数字与归档对不上（本分支不改文档），`O05`、`O07` 需要产品 / 设计决定，`O06`、`O08`、`O09` 今天看不到影响或属判定口径。任务 B：`S4-IR-F01`、`S4-IR-F02` 两项在独立复核下都是 **VERIFIED**（红在父提交上、绿在本分支上）。

`f8db59f` 之后的本分支提交（按顺序）：

1. `d3ec81e` `test(motion): the guard reads the longhands too - a size transition, or a time value after the first, can no longer be written past AC-M-01 (S5-IR-F01)`
2. 本报告所在的文档提交
