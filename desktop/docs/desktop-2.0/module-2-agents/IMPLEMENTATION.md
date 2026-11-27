# 模块 2：Agents 工作区 — 实现记录

> 设计见 [DESIGN.md](DESIGN.md)；验收见 [ACCEPTANCE.md](ACCEPTANCE.md)；能力分级见 [CAPABILITY_INVENTORY.md](CAPABILITY_INVENTORY.md)。本文记录：变更、提交、测试结果、验证环境、已知问题、未完成项。

## 1. 提交

分支 `feat/desktop-2.0-workbench`（工作树 `../wt/desktop-2.0-workbench`）。**没有推送、没有合入 `main`、没有打 Tag；Core 未改动，钉住版本仍是 `v0.1.4`。**

| 提交 | 切片 | 内容 |
|---|---|---|
| `8546e43` | — | 能力清单（Core `v0.1.4` + 适配层）与本模块设计 |
| `a9a5a59` | A2-1 | 一套状态词汇（`sessionPhase`）；全部会话 Tab：文件夹侧栏、列表、看板、搜索、排序、合并与删除规则；活动栏入口；命令面板命令；探针场景 `m2-a1` 步骤 01–07 |
| `e5fe078` | A2-1 | 侧栏行与全部会话的行、卡片共用一份会话菜单（右键、`⇧F10`、"…"）；列表表头排序；删除与修改后页面即时更新；探针加入真实右键与 `F10`，`m2-a1` 步骤 08–12 |
| `b565bd6` | A2-1 | 会话菜单打开时，它的对象行（列表行、看板卡片、侧栏未选中的行）保持悬停底色；探针修正：`m2-a1/06` 等会话消息画出后再截图（原先与 05 的看板逐字节相同），回到看板拆为 07，步骤 10 在 WebKit 里核对底色；`m1-s2r/02`、`m1-s4/18–20`（§5） |
| `b8e8ddb` | A2-1 | 本文、验收记录、截图（含 768 / 560 的深浅两套）、运行记录；设计 §2 / §3 的文件夹名与实现对齐 |
| `7b44e3a` | A2-2 | 首页两个分区（需要你、继续）；侧栏分组改用全部会话的子会话规则；探针场景 `m2-a2`（§7） |
| 本文 §7 所在的文档提交 | A2-2 | 本文 §7、验收 §4、设计 §4 对齐、截图、运行记录（`m2-a2` 与回归批次） |
| `5a3927b`、`c64b589`、`16d71a4` | A2-2 审核 | 独立审核者的修复 `M2-R2-F01`（行布局：标题优先、当前情况先截断，回归 `visual-tests/home.spec.ts`）、重生成的首页截图、审核报告（[reviews/m2-a2/REVIEW.md](../reviews/m2-a2/REVIEW.md)），从 `review/desktop-2.0-m2-a2` cherry-pick |
| `50f46e3` | A2-3 | 探针场景 `m2-a3`（6 步）与只在探针构建里存在的 `ProbeStartWithWorkflow`（§8） |
| `56f218c` | A2-3 | 收件箱：Focus Pulse 徽标成为单独的按钮，打开"需要你"弹出层；停在人工闸门的会话就地"确认并继续"；带按钮的行分两行；首页"需要你"用同一行（§8） |
| 本文 §8 所在的文档提交 | A2-3 | 本文 §8、验收 §5、验收矩阵、运行记录；`m2-a3` 加入看板一步（共 7 步，`AC-A-05`） |
| `bb868e7` | A2-4 | Inspector 的主体与钉住：主体条、图钉、钉住在别处时各分页读主体会话、终端命令在主体会话的检出里执行；store v2 `agents.inspectorPin`；探针场景 `m2-a4`（6 步）、Playwright `inspector-pin.spec.ts`、原型截图脚本（§9） |
| `2ae0207` | A2-4 | `M2-L06`：从未运行的会话不显示"可以审阅"（§9.4） |
| 本文 §9 所在的文档提交 | A2-4 | 本文 §9、验收 §6、设计 §8 定稿、决策 `RC-ENH-02` 对齐、验收矩阵、审核台账、截图、运行记录 |

## 2. A2-1 变更文件

| 部分 | 文件 | 作用 |
|---|---|---|
| 状态词汇 | `lib/session-phase.ts`（新） | `sessionPhase(status, activeHere)`：设计 §2 的唯一分类；`phaseFolder`、`attentionTone`、`PHASE_GLYPH` / `statusGlyph`（图标与色调） |
| | `app/presentation-model.ts`、`workbench/pulse/focus-pulse.ts`、`components/scm/ScmSidebar.tsx`、`ScmWorktreeView.tsx`、`components/omp/OmpSessionList.tsx`、`components/sidebar/ThreadRow.tsx` | 改为调用它；`ThreadRow` 私有的图标表删除，`sessionStatusLabel` 变成 `phaseLabel(sessionPhase(…))` 的包装 |
| 数据 | `components/sessions/sessions-model.ts`（新） | 纯函数：`mergeSessions`（按 id 合并读取结果与实时窗口、取较新的一份、推断删除）、`sessionEntries`（阶段、子会话计数）、`inFolder` / `folderCounts`、`matchesQuery`、`sortEntries`（标题按本地化排序、数字按数值）、`boardColumns`、`situation`（"当前情况"一句话，设计 §3.6） |
| | `components/sessions/useAllSessions.ts`（新） | 页面可见时用 `ListSessions(500, offset)` 逐页读到底（上限 5000）；`reload`；`forget(ids)` 去掉删除对话框删掉的会话（含比实时窗口更旧的），不再读一次 Core |
| 页面 | `useSessionsPage.tsx`（新）、`SessionsFolders.tsx`、`SessionsPageBar.tsx`、`SessionsList.tsx`、`SessionsBoard.tsx`、`session-row-view.ts`、`sessions.css` | 侧栏六个文件夹与数量；页顶栏（搜索、排序、数量、列表 / 看板）；列表（容器查询决定列）；看板（四列、每列 50 张后"再显示"）；加载骨架、读取失败、空项目、过滤后为空 |
| 会话菜单 | `components/sessions/useSessionMenu.tsx`（新，`e5fe078`） | 重命名 / 固定 / 归档 / 删除，加重命名对话框；`ContextMenu` 门户到 `body`；`menuTriggers`（右键在指针处、`⇧F10` / 菜单键在元素下方）、`menuBelow`；侧栏与全部会话各宿主一个 |
| 路由与外壳 | `app/workspace-route.ts`、`route-tabs.ts`、`tab-views.ts`、`useWorkbenchRoute.ts`、`useWorkspacePages.tsx`、`WorkspaceRouteContent.tsx`、`WorkspaceView.tsx` | 资源 `page:sessions`；文件夹与视图入历史、搜索与排序替换位置（设计 §3.2）；删除对话框的结果转给页面（`onSessionsDeleted`） |
| | `components/app-shell/Rail.tsx`、`app/useWorkspaceCommands.ts`、`command-titles.ts`、`workbench/commands/default-keybindings.ts` | 活动栏第二项"全部会话"；命令面板"全部会话""全部会话：需要你"；`⌘F` 只在该 Tab 在前时接管 |
| | `app/hooks/useSessionMaintenanceActions.ts`（`e5fe078`） | `updateSessionUI` 改为插入或替换：Core 修改会话时更新 `updated_at`，所以从全部会话里改的旧会话应排到实时窗口最前 |
| 文案 | `lib/i18n/app-copy.ts` | 中英两套 |
| 探针 | `scripts/ui-probe/native-input.swift`、`run.mjs`、`scenarios/m2-a1/` | 副键按下（`rightclick`）、`F10`；场景 13 步 |
| 原型 | `frontend/design-lab/sessions-screens.lab.ts` | 生产组件 + 夹具数据的整窗截图（[screenshots/](screenshots/README.md)）：列表 1440 / 768 / 560 × 深浅，看板，无匹配，会话菜单 |

## 3. 实现中的决定

| 决定 | 理由 |
|---|---|
| 表头对读屏隐藏，排序的可访问途径是页顶栏控件 | 行是一组按钮（`↑↓` 在行间移动），不是带单元格导航的表格；`aria-sort` 需要 `columnheader` 宿主，给一组按钮加表格角色会让读屏宣读不存在的单元格。设计 §3.4 已同步 |
| 状态列 148（设计原为 120） | "在别处运行""本轮已结束"加图标在 120 内换行 |
| 看板列最小 232（设计原为 280） | 1440 宽窗口、侧栏停靠时主区约 1120，280 放不下四列；更窄时横向滚动 |
| 会话菜单是一份组件、每个界面一个宿主 | 侧栏原来每行各有一份弹出层和对话框；菜单门户到 `body` 后不被侧栏裁切（原先靠 `width: 200px` 和右对齐避开侧栏左缘） |
| 删除后不重读 Core | 删除对话框已经知道删了哪些（含子会话）；实时窗口推断不了比它最旧一项还旧的会话被删除（设计 §3.3） |
| 修改后插入实时窗口 | Core 的 `UpdateSessionUI` 更新 `updated_at`；Core 下一次 `GetState` 也会把它放在最前，提前一步与之一致 |
| 菜单的对象行保持悬停底色（`b565bd6`） | 焦点在菜单里、指针离开了行，页面上没有别的东西说明菜单是哪个会话的；Finder 与 VS Code 都这样标出右键的对象。选中的侧栏行保持自己的选中色 |
| 文件夹名"待启动""已结束"（设计原为"未开始""已完成"） | 与沿用的状态文案同词（`created` 一直写"待启动"）；"已完成"会被读成"任务已验证完成"，而 Core 的 `completed` 只说明这一轮运行结束 |

## 4. 测试结果

| 检查 | 基线 | 结果 |
|---|---|---|
| `npx tsc --noEmit` | `b565bd6` 的代码（之后只改了文档、截图生成脚本与 `m1-s4/07–08` 的诊断） | 通过 |
| Vitest | 同上 | 116 个文件、846 项通过 |
| Playwright（`visual-tests/`，Chromium） | 同上 | 205 项通过（3.5 分钟；比 `e5fe078` 多右键菜单一项） |
| Go | A2-1 没有改 Go 代码；探针构建（`scripts/build-probe-macos.sh`）编译并通过包内自检 | 通过 |
| 打包应用探针 | 探针包 `b565bd6-dirty`（未提交的已跟踪文件只有 `DESIGN.md`，应用代码即 `b565bd6`） | 10 个场景全部通过；见 [ACCEPTANCE.md](ACCEPTANCE.md) §2 |

A2-1 新增的测试：`lib/session-phase.test.ts`（设计 §2 全表）、`components/sessions/sessions-model.test.ts`（合并、去重、删除推断、计数、过滤、排序、看板列、当前情况）、`useSessionsPage.test.tsx`（逐页读取、文件夹、看板、会话菜单与运行中的限制、表头排序、删除不重读、输入法组字时不过滤、键盘、读取失败、空项目、隐藏时不读 Core）、`useSessionMaintenanceActions.test.ts`（插入或替换）、`route-tabs.test.ts`（位置编码往返与历史）、`visual-tests/app.spec.ts`（侧栏行菜单在视口内、`Escape` 后焦点回到"…"；全部会话里右键在指针处打开菜单、对象行保持底色、`Escape` 后焦点回到行并去掉底色——去掉该 CSS 规则时此项失败）。侧栏分组重构前后的等价由一次性对照证明（[ACCEPTANCE.md](ACCEPTANCE.md) §3），未入库。

## 5. 探针的发现

| 编号 | 发现 | 处理 |
|---|---|---|
| `M2-L01` | 每批真实输入开始时窗口不是活动窗口（运行器每步之后把激活交还），第一次按下只激活窗口。步骤 09 原先第一下就点菜单的"归档"，结果只激活了窗口，菜单还开着，步骤 10 等不到归档。诊断场景记录了 DOM 事件：右键批次里激活与 `contextmenu` 都到达；单独一次左键点"归档"时页面没有收到任何指针事件 | 场景改为先在菜单的分隔线上按一下（在菜单内，无论是否送达都不会关闭菜单），再点"归档"。这是 WKWebView 不接受"第一次点击"的已知行为（`m1-s3/04`），不是本切片的缺陷 |
| `M2-L02` | `m1-s2r/02` 断言活动栏恰好 3 项；A2-1 加入"全部会话"后为 4 项而失败 | 断言改为 4 项且第二项是"全部会话"；退役项的检查不变 |
| `M2-L03` | `m1-s4/20` 在命令面板打开时测量标题行的拖动区，面板盖住标题行，量到的长度为 0，激活点击落在窗口左缘 `x 0`（历次运行的报告里都是 0）。多数时候仍能激活窗口，2026-11-27 07:06 的一次没有，步骤 21 等不到 All Tabs | 拖动区改在步骤 18（没有浮层）测量并保存，步骤 18 断言其长度大于 0 |
| `M2-L04` | `m1-s4/08` 在 `e5fe078` 包上 4 次中失败 2 次（07:04Z 侧栏宽度 0、07:10Z 267，应约 344）：步骤 07 的真实拖动没有把侧栏拉宽 80；重置回到 264 正常。`b565bd6` 包上 6 / 6 通过 | 未定因，开放。步骤 07–08 加了拖动柄的指针事件记录，下次失败可区分探针 / 系统与应用。见 [ACCEPTANCE.md](ACCEPTANCE.md) §2 |
| — | 一次 `m1-s4` 运行在步骤 20 被 native-input 拒绝：点击处被"搜狗输入法"的窗口盖住 | 环境：输入法的浮窗。工具拒绝向不属于应用的窗口发送事件，这是预期行为 |

## 6. 未完成（本切片之外）

- A2-1b：列表多选与批量归档 / 置顶（设计 §11）。
- 按内容找（Core `Recall`，语义检索）没有接入；搜索只匹配标题与目标。
- 超过 5000 个会话时只显示最近的 5000 个（页顶栏注明）；两页读取之间有会话被删除时，下次打开 Tab 才更正。
- A2-3 收件箱、A2-4 Inspector 钉住、A2-5 交付清单。

## 7. A2-2 首页

### 7.1 变更文件

| 部分 | 文件 | 作用 |
|---|---|---|
| 数据 | `components/sessions/sessions-model.ts` | `listedAtTop(parentId, folder)`：原私有的 `listed` 导出，侧栏与全部会话共用；`homeSections(entries)`：按最近活动排序，"需要你"= `inFolder(…, "attention")` 前 3 项与总数，"继续"= "全部"里其余前 4 项；`HOME_NEEDS_YOU_ROWS` / `HOME_CONTINUE_ROWS` |
| | `app/presentation-model.ts` | `buildSidebarGroups` 不再一律跳过子会话：用 `listedAtTop`，需要你的子会话进入"需要你"组并带 `parent`（"在 <父会话>"） |
| 行 | `components/sessions/SessionBriefRow.tsx`、`brief-row.css`（新） | 一行 36px 的会话按钮：状态图标（复用 `StatusMark`）、标题、状态词、当前情况、时间；收件箱（A2-3）用同一组件 |
| 分区 | `components/home/HomeSections.tsx`、`home.css`（新） | `useHomeSections(sessions, activeRunIds)` 返回模型或 `null`（没有可显示的会话）；`HomeSections` 画两个分区，标题、数量、"全部 →"，分区内 `↑↓` / `Home` / `End`（复用 `moveRowFocus`）；容器查询：列宽 < 420 时隐藏时间 |
| 页面 | `components/composer/NewTaskComposer.tsx`、`new-task-composer.css` | `sections` 插槽：有分区时 `.has-sections`，输入块上移到 `clamp(24px, 9vh, 96px)`，页面可滚动；没有时与之前相同（垂直居中） |
| | `app/ConversationView.tsx`、`WorkspaceRouteContent.tsx`、`WorkspaceView.tsx` | `newSections` / `homeSections` 透传；`WorkspaceView` 用 `state.sessions`（侧栏的同一份）建模型，"全部 →"调用 `openSessionsFolder`，行调用 `onSetRoute({ kind: "thread" })` |
| | `components/sidebar/Sidebar.tsx`、`ThreadsSidebar.tsx`、`ThreadRow.tsx`、`components/app-shell/shell.css` | 侧栏行显示 `parent`，并写进行的可访问名称 |
| 文案 | `lib/i18n/app-copy.ts` | `homeContinue`、`homeSeeAll`、`homeSeeAllIn(section)`，中英两套；"需要你"沿用 `attentionThreads` |
| 原型 | `frontend/design-lab/home-screens.lab.ts`（新）、`src/visual/app-stub.ts`、`src/visual-main.tsx` | 首页整窗截图；`?sessions=none` 打开一个没有会话的项目 |
| 探针 | `scripts/ui-probe/scenarios/m2-a2/`（新，8 步） | 见 [ACCEPTANCE.md](ACCEPTANCE.md) §4 |

### 7.2 实现中的决定

| 决定 | 理由 |
|---|---|
| 侧栏分组改用 `listedAtTop` | 原来侧栏一律不列子会话。Focus Pulse 与活动栏的数字都取自侧栏的"需要你"组（`WorkspaceChrome`），停在闸门的子智能体因此不在任何地方被提示，而全部会话的"需要你"文件夹会列出它，两处的数字不同。改后首页、侧栏、文件夹、Pulse 是同一条规则、同一个数 |
| 首页数据取 `state.sessions`，不读 `ListSessions` | 侧栏、活动栏、Focus Pulse 都用这份实时窗口（最近 100 个）；首页只显示前 3 + 4 行，比窗口更旧的会话不会排进来。再读一次 Core 只会让首页与侧栏有机会不一致 |
| 行加入状态词 | 设计原图只有图标与当前情况。状态只靠图标形状与颜色表达不够（设计原则：状态不只靠颜色）；侧栏与全部会话列表都写状态词，首页一致 |
| 时间在列宽 < 420 时隐藏（设计原为"主区 < 560"） | 560 窗口（最小窗口）侧栏为抽屉，列宽 536，截图与探针步骤 08 都显示标题、状态、时间放得下；隐藏只损失信息。列宽 < 420 只出现在侧栏与 Inspector 同时停靠的较窄窗口 |
| 分区没有入场动效 | 设计 §9：输入框首帧可用，分区在数据到达时直接出现 |
| 分区不抢焦点 | 输入框的聚焦规则不变；`Tab` 按文档顺序从输入框进入"全部 →"与各行 |

### 7.3 测试结果

| 检查 | 基线 | 结果 |
|---|---|---|
| `npx tsc --noEmit` | A2-2 工作树 | 通过 |
| Vitest | 同上 | 117 个文件、854 项通过（A2-1 之后 +1 文件、+8 项） |
| Playwright（`visual-tests/`，Chromium） | 同上 | 205 项通过（3.8 分钟）；A2-2 没有新增此类测试，首页的行为由组件测试与探针覆盖 |
| Go | A2-2 没有改 Go 代码；探针构建编译并通过包内自检 | 通过 |
| 打包应用探针 | 探针包 `5665869-dirty`（A2-2 未提交的工作树） | `m2-a2` 8 / 8；回归批次见 [ACCEPTANCE.md](ACCEPTANCE.md) §4 |

A2-2 新增的测试：`sessions-model.test.ts` 的 `homeSections`（分组、排序、与"需要你"文件夹同序、截断但计总数、空项目与只有归档）；`presentation-model.test.ts`（子会话只在需要你时进入侧栏顶层并带父会话名，孤儿子会话不带）；`components/home/HomeSections.test.tsx`（"需要你"与侧栏"需要你"组同一组会话、计数、父会话与失败原因进入可访问名称、"继续"只有顶层且不含归档、整行打开、"全部 →"打开对应文件夹、方向键、空项目返回 `null`）。

## 8. A2-3 收件箱

### 8.1 变更文件

| 部分 | 文件 | 作用 |
|---|---|---|
| 徽标按钮 | `workbench/mode/ModeSwitch.tsx`、`mode-switch.css` | 徽标仍画在分段里（不可聚焦、`aria-hidden`），另有一个按钮排在单选组之后、叠在徽标上：与开关同高、在中线上；宽窗口从徽标到分段末端，紧凑时以徽标为中心宽 20。位置用 `offsetLeft` 量出（与滑块同一个 `useLayoutEffect`），不用算 |
| | `app/TitleModeSwitch.tsx`（新）、`app/WorkspaceChrome.tsx` | 原在 `WorkspaceChrome` 里的 Pulse 计数与开关接线移到这里；持有收件箱开 / 关，返回焦点的去处（徽标还在时回徽标，已消失时回当前模式的分段） |
| 收件箱 | `components/sessions/PulseInbox.tsx`、`pulse-inbox.css`（新） | 挂在徽标下、贴窗口内侧的弹出层（`createPortal` 到 `body`，`position: fixed`），沿用 `.popover` 材质；轻关闭用现有 `useLightDismiss`；打开时聚焦第一行，`↑↓` 复用 `moveRowFocus` |
| 行 | `components/sessions/NeedsYouRow.tsx`（新）、`SessionBriefRow.tsx`、`brief-row.css` | 停在人工闸门的会话：第二行写闸门标题，右侧"确认并继续"（还有下一个人工闸门时写"确认"）；其它行只打开会话。带按钮的行用网格分两行（52px） |
| 确认 | `components/sessions/useGateApprovals.ts`（新）、`lib/workflow-gate.ts`（新） | 每个停在闸门的会话按 `updatedAt` 读一次 Core 的工作流摘要；确认与继续调用 `approveGateAndContinue`：`ApproveWorkflowGate`，没有剩余人工闸门时 `StartAgent`。对话页的确认卡片（`useAgentActions`）改用同一个函数 |
| 焦点 | `components/sessions/useKeepRowFocus.ts`（新） | 持有焦点的行离开时，焦点移到其位置上的行，没有行时移到底部入口；首页"需要你"同样使用 |
| 数据 | `app/hooks/useNeedsYou.ts`（新）、`components/sessions/sessions-model.ts` | 收件箱的条目：与侧栏"需要你"组、Pulse 同一组会话、同一顺序（`attentionEntries`）；继续运行用的 Agent 设置取自会话钉住值与输入框的权限 / 步数 |
| 页面 | `app/WorkspaceView.tsx`、`components/home/HomeSections.tsx` | 收件箱的"打开"与"查看全部"先切到 Agents；首页"需要你"的行换成 `NeedsYouRow` |
| 文案 | `lib/i18n/app-copy.ts` | 收件箱、闸门按钮与失败文案，中英两套 |
| 原型 | `frontend/design-lab/inbox-screens.lab.ts`（新） | 截图见 [screenshots/README.md](screenshots/README.md) |
| 探针 | `scripts/ui-probe/scenarios/m2-a3/`（新，7 步）；`internal/backend/runtime_uiprobe.go`（新）、`uiprobe.go` | 只在 `uiprobe` 构建里有 `ProbeStartWithWorkflow`：以工作流定义启动一个会话，与 `lcx-go --workflow` 相同（Core 在第一次 Start 时把它写进 Task State）。正式应用没有写工作流的入口 |

### 8.2 实现中的决定

| 决定 | 理由 |
|---|---|
| 徽标按钮叠放，不嵌进分段 | 分段是 `radio`，里面不能再嵌可交互元素；按分段只切换模式。叠放的按钮在可访问树里是单选组之后的一个 Tab 停靠点 |
| 命中区与开关同高、在中线上（设计原文写的是紧凑时 20 × 20） | 20 × 20 会让标题行出现唯一一个不在中线上、不是 28 高的控件；`responsive.spec.ts` 与 `titlebar-drag.spec.ts` 的"每个控件 28 高、同一中线"规则因此失败（实现初版，提交前发现并改正）。设计 §5 已改 |
| 忙碌用 `aria-disabled`，不用 `disabled` | 禁用按钮会让 WebKit 把焦点丢到 `body` |
| "已确认、启动失败"单列一种文案，并去掉按钮 | Core 已记下确认，再按"确认"会被 Core 拒绝（没有待确认的闸门）；从会话页继续 |
| 闸门后继续用不带输入的 `StartAgent` | 与对话页确认卡片一致；`ContinueAgent` 需要用户输入（设计原文写错，已改） |
| 委派提案的就地"启动"推迟 | 见 DESIGN §5 的理由与重开条件 |

### 8.3 Core 缺陷：没有写 `equals` 的人工闸门不会停（CORE-F-GATE-EQ）

探针 `m2-a3` 初版的工作流照 Core 文档只写了 `"type": "human"` 与 `fact`，没写 `equals`。Core 没有停在闸门，直接请求了模型（假模型日志有一行请求，会话 `completed`）。

| 项 | 内容 |
|---|---|
| 根因 | `internal/workflow`：`Gate.UnmarshalJSON` 以键是否存在设 `HasEquals`；`Validate` 用 JSON 往返 `clone` 定义，而 `Gate` 没有 `MarshalJSON`，序列化时写出 `"equals": null`，读回后 `HasEquals = true`、`Equals = nil`。人工闸门于是等待"事实为 null"，未设置的事实正是 null，闸门在第一次检查时就已满足。持久化的 Task State 也写着 `"equals": null` |
| 影响 | 任何没写 `equals` 的人工闸门都不拦运行，Agent 不经人确认继续执行。写了 `equals`（任何值）的闸门不受影响。Core `v0.1.4`（Desktop 钉住的版本）与 Core `main` `b21049c` 都有 |
| 复现 | Core 测试 `TestHumanGateWithoutEqualsWaitsThroughCloneAndRestore`：对 `b21049c` FAIL（解析后 `HasEquals` 已为真）；修复后 PASS |
| 修复 | Core 分支 `fix/workflow-human-gate-equals`（工作树 `wt/core-fix-human-gate-equals`，从 `b21049c` 起）：`Gate.MarshalJSON` 只在定义写了 `equals`（或 Go 代码给了值）时输出它。**未合入 Core `main`、未发版、未推送**：需要 Owner 决定合入与发版，Desktop 才能更新钉住版本 |
| Desktop 侧 | 无需改动：Desktop 显示 Core 报告的待确认闸门；探针的工作流写明 `"equals": true`，在 `v0.1.4` 上也停在闸门 |
| 已存的会话 | 修复前写入 Task State 的定义带 `"equals": null`，修复后读回仍是"等待 null"；对这类会话再以不同序列化的同一定义启动，Core 的 Seed 比较会报"定义不同"。当前没有生产数据，只影响开发中的会话 |

### 8.4 测试结果

| 检查 | 基线 | 结果 |
|---|---|---|
| `npx tsc --noEmit` | A2-3 工作树 | 通过 |
| Vitest | 同上 | 119 个文件、871 项通过（A2-2 之后 +2 文件、+17 项） |
| Playwright（`visual-tests/`，Chromium） | 同上 | 全量一次：8 项失败，都在 `responsive.spec.ts` 与 `titlebar-drag.spec.ts` 的"标题行每个控件在中线上"（紧凑命中区偏离 9px，§8.2）；改正后受影响的三个文件（含 `workspace-modes.spec.ts` 的收件箱流程 @1440 / @560）51 项通过 |
| Go | `go vet ./...`、`go vet -tags uiprobe ./...`、`go test ./...` | 通过 |
| 打包应用探针 | 见 [ACCEPTANCE.md](ACCEPTANCE.md) §5 | |

A2-3 新增的测试：`PulseInbox.test.tsx` 7 项（与 Pulse 同序；确认并继续，带该行的设置，行淡出后离开；还有人工闸门时只确认不继续并写出下一个闸门；确认失败说一次原因并恢复按钮；确认生效而启动失败时说明且不再提供确认；读不到闸门时不提供确认、行仍可打开；Escape 关闭后焦点交回）；`workflow-gate.test.ts` 4 项（没有剩余人工闸门才启动，条件闸门由 Core 判定；还有人工闸门时不启动、不读设置；确认失败不启动；只列人工闸门且按 Core 的顺序）；`ModeSwitch.test.tsx` 2 项（徽标按钮在单选组之后；没有可打开的或没有等待项时不出现按钮）；`workspace-modes.spec.ts` 1 项 × 2 宽度（徽标打开收件箱，就地确认，行在 Agents 中打开会话）。行离开时焦点的去向没有单独的组件测试，由探针 `m2-a3/05` 在 WebKit 里核对（焦点落在底部入口）。

## 9. A2-4 Inspector 主体与钉住

### 9.1 变更文件

| 部分 | 文件 | 作用 |
|---|---|---|
| 主体 | `app/hooks/useInspectorSubject.ts`（新） | `inspectorSubject(pin, front, sessions)`：钉住且仍在 Core 的会话列表里时是钉住的会话，否则是前台的会话。钉住在别处时自己从 Core 读该会话的子 Agent 与检查点（前台会话的这两项已在它的对话里），在该会话自己的 `subagent.*` 事件后重读；回复先核对仍是同一主体再写入，钉住先换走时丢弃 |
| 接线 | `App.tsx`、`app/WorkspaceView.tsx`、`app/AgentsInspector.tsx` | 运行事件按主体会话过滤后交给 Inspector；运行中取主体会话是否在 Core 的活动运行里（前台时仍取对话自己的状态）；"打开 <标题>"把主体会话带到前台 |
| 头部 | `components/inspector/Inspector.tsx`、`inspector.css`、`inspector-types.ts`、`WorkspaceInspector.tsx` | 头部下方 32px 的主体条：标题（在别处时是按钮）、"已钉住"标签、图钉开关（`aria-pressed`）。Inspector 网格在有主体时多一行；标题先截断，标签与图钉不缩 |
| 运行分页 | `components/inspector/RunSettingsPanel.tsx` | `composerSettings` 为假（钉住在别处）时不渲染模型、权限、最大步数与语言服务，改为一句说明；子 Agent、终端、活动不变 |
| 终端 | `app/hooks/useSessionMaintenanceActions.ts` | `runShell` 收会话 id（Inspector 的主体），不再取前台会话 |
| 状态 | `workbench/store/types.ts`、`reducer.ts`、`persistence.ts` | `AgentsState.inspectorPin`（"" 为跟随）；动作 `inspectorPin`；`drop` 命中钉住的会话时一并取消钉住（删除会话、载入时会话已不在列表）；读取早于此字段的已存状态时默认 ""，类型不对时整份状态作废（与其它字段同规则）；不变式 INV-9 |
| 文案 | `lib/i18n/app-copy.ts` | 钉住 / 取消钉住、"已钉住"、"打开 <标题>"、钉住在别处时的说明，中英两套；终端提示改为"在面板所示会话的检出里执行"（原文"用于调试当前会话"在钉住时说错了会话） |
| 原型 | `frontend/design-lab/inspector-pin-screens.lab.ts`（新） | 截图见 [screenshots/README.md](screenshots/README.md) |
| 探针 | `scripts/ui-probe/scenarios/m2-a4/`（新，6 步） | 见 [ACCEPTANCE.md](ACCEPTANCE.md) §6 |

### 9.2 实现中的决定

| 决定 | 理由 |
|---|---|
| 图钉放在主体条，不放在头部 | 头部五个分页在 280px 时自然宽度共 235px（英文），第六个控件会把分页名挤成省略号；`inspector-pin.spec.ts` 在两种语言下核对最窄时分页、标签与图钉都不被裁 |
| 跟随时也显示主体条 | 图钉需要一个固定位置；跟随时的主体条只是安静的一行标题，让人在钉住之前就知道面板说的是哪个会话 |
| 钉住存进项目的 Tab 状态，不存进 `lcx-layout` | `lcx-layout` 是整个窗口的偏好、不分项目；钉住的会话只属于一个项目。重启后保留由 `m2-a4/05–06` 在真实退出重启中核对 |
| 钉住的会话不在列表里时回到前台，不立即清掉钉住 | Core 的会话列表在刷新时可能短暂缺少它；真正删除时 `drop` 清掉钉住。主体条的标题变化本身说明了发生了什么，不做提示条 |
| 归档不取消钉住 | 归档只关闭 Tab，会话仍在列表里、仍可查看；用户主动钉住的东西不应被另一个动作顺带改掉 |
| 运行分页在别处时不显示输入框设置 | 这些设置是前台输入框下一次发送用的；显示在一个写着别的会话名的面板里，会被理解为在改那个会话 |
| 终端命令跟随主体 | 面板写着 A，命令就在 A 的检出里执行。探针在真实 Core 上核对：A 是工作树会话，B 在项目检出，B 在前台时面板里执行的 `touch` 只出现在 A 的工作树 |
| 只做会话主体 | 工具调用、任务、文件主体需要时间线与 IDE 的选择来源，随对应切片加入（`AC-A-13` 记为部分） |

### 9.3 测试结果

| 检查 | 基线 | 结果 |
|---|---|---|
| `npx tsc --noEmit` | `bb868e7` | 通过 |
| Vitest | 同上 | 121 个文件、886 项通过（A2-3 之后 +2 文件、+15 项） |
| Playwright（`visual-tests/`，Chromium） | `bb868e7` 之前的同一代码（只差终端提示的一句文案） | 全量 214 项通过；文案改后受影响的 `inspector-pin.spec.ts` 2 项与原型截图脚本 5 项重跑通过 |
| `vite build` | 同上 | 通过 |
| Go | — | 本切片没有改 Go；探针构建的自检通过 |
| 打包应用探针 | 见 [ACCEPTANCE.md](ACCEPTANCE.md) §6 | |

A2-4 新增的测试：`useInspectorSubject.test.ts` 6 项（钉住且在列表里是钉住的会话；无钉住或钉住的会话不在列表里时跟随前台；跟随时用前台的数据、不读 Core；钉住在别处时从 Core 读、读到之前不显示前台的数据；钉住已换走时丢弃回复；只在该会话自己的子 Agent 事件后重读）；`Inspector.test.tsx` 4 项（主体是项目时没有图钉；跟随时可钉住且不多说；钉住在别处时文字说明、链接打开、图钉取消；运行分页在别处时不显示输入框设置）；`reducer.test.ts` 4 项（钉住 / 取消不碰 Tab；关闭该会话的 Tab 或全部 Tab 不取消钉住；丢弃该会话（删除、载入时未知）时取消；丢弃别的会话或同 key 的页面时保留）；`persistence.test.ts` 1 项（往返、旧状态读作未钉住、类型错误作废）；`useSessionMaintenanceActions.test.ts` 改 1 项（命令在给定会话里执行）；`inspector-pin.spec.ts` 2 项（钉住后切换、重载后保留、链接、取消；280px 两种语言的几何）。

### 9.4 实现期间发现的问题：从未运行的会话显示"可以审阅"（M2-L06）

| 项 | 内容 |
|---|---|
| 现象 | 探针 `m2-a4/03` 的快照：只创建、从未启动的会话，对话页标题下有"可以审阅"标签；Inspector 任务分页的结案区同样写"可以审阅" |
| 根因 | Core `internal/taskstate` 的 `ReadyForReview` = 未结案 且 没有剩余义务 且 没有被接受的证据。从未运行的会话三者都成立（空成立）。Desktop 两处都原样显示 Core 的布尔值 |
| 修复 | `lib/session-phase.ts` 的 `reviewReady(readyForReview, status)`：Core 报告状态为 `created` 时不说"可以审阅"，其余状态照 Core 的值。对话页（`ThreadTasksLayer`）与 Inspector 任务分页（`TaskStatePanel`，经 `WorkspaceInspector` 取主体会话的状态）共用它。Core 的值与规则不动 |
| 红 / 绿 | `TaskStatePanel.test.tsx` 新测试"says ready for review only once the thread has run"：把规则换回"照 Core 的值"时在 `created` 一步失败；改回后通过。Vitest 全量 121 个文件、887 项通过；Playwright `app.spec.ts` 与 `inspector-pin.spec.ts` 140 项通过 |
| 范围外 | 是否让 Core 的 `ReadyForReview` 本身在第一次运行前为假，是 Core 的规则问题；Desktop 不依赖它改动，未提交 Core 变更 |
| 打包应用 | `2ae0207` 未单独重建探针包复核；该改动只影响一个标签是否出现，探针场景没有对它的断言 |
