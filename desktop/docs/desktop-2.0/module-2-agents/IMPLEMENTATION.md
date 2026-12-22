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
| `1b0ea05` | A2-5 | 交付清单：变更视图顶部五个条件，结论只来自 Core 的回报；取代该视图的交接条、冲突横幅与检查摘要；"应用到主工作区"移到交接一行；原型截图脚本（§10） |
| `efd49af` | A2-5 | 探针场景 `m2-a5`（7 步） |
| `4482b49` | — | `M2-L07`：模式切换不调用 Core 的测试在满载时偶发失败（§10.5） |
| `cd522d8`、`b2458f7`、`1ffa515` | A2-4 审核 | 独立审核者的补测 `M2A4-IR-F02`（对话页的"可以审阅"规则）、修复 `M2A4-IR-F01`（读不了的钉住只丢掉这一项，不再作废整份已存状态）、审核报告（[reviews/m2-a4/REVIEW.md](../reviews/m2-a4/REVIEW.md)），从 `review/desktop-2.0-m2-a4` cherry-pick |
| 本文 §10 所在的文档提交 | A2-5 | 本文 §10、验收 §7、设计 §7 定稿、决策 `RC-NEW-04` 对齐、验收与追踪矩阵、审核台账、截图、运行记录 |
| `054f23d`、`709ede8`、`dbef978`、`82072aa`、`c3ee663`、`2ea2d8a` | A2-3 审核 | 独立审核者的四项修复从 `review/desktop-2.0-m2-a3` cherry-pick 与审核关闭（见 [审核台账](../REVIEW_LEDGER.md)） |
| `e1fd637` | A2-6 | `M2-L09`：Inspector 标题区的分页在英文下不再被截断（§11.4） |
| `ff3a555` | A2-6 | `M2-L10`：选择器先让出说明、值保持完整（§11.4） |
| `2447176` | A2-6 | 会话页的状态词汇：`PhaseMark`、`PHASE_HINT`、`ThreadIntro`、任务卡片排序与图标、子 Agent 树（含 `M2-L08`）、原型截图脚本（§11） |
| `f4a3892`、`e601c7e`、`fe050b2` | A2-5 审核 | 独立审核者的修复 `M2A5-IR-F01`（借来的工作树不是"目录不存在"）、`M2A5-IR-F02`（检查一行在 Core 回答之前的来源）、审核报告（[reviews/m2-a5/REVIEW.md](../reviews/m2-a5/REVIEW.md)），从 `review/desktop-2.0-m2-a5` cherry-pick |
| `f357216` | A2-6 | 闸门卡片与收件箱同一个按钮文案；中文"未结案"（§11.2） |
| `bb8fc2c` | A2-6 | 探针场景 `m2-a6`（5 步） |
| `b339da1` | A2-6 | `M2-L11`：有键盘焦点的侧栏行把时间藏在"…"按钮下（§11.4） |
| 本文 §11 所在的文档提交 | A2-6 | 本文 §11、验收 §8 与 §7 的审核状态、设计 §6 / §7 / §11 / §13、审核台账（`M2-L07`–`L11`、A2-5 审核）、追踪矩阵、路线图、截图、运行记录 |
| `b65e4b6`、`a2d9bfc` | A2-5 审核 | 独立审核者的修复 `M2A5-IR-F03`（借来的工作树不给"应用"：交付清单的交接一行不适用，清单与源代码管理的交接卡片都没有按钮）与报告更新，从 `review/desktop-2.0-m2-a5` cherry-pick |
| `c322b10` | A2-1b | 全部会话的多选与批量置顶 / 归档、应用级提示与撤销（§12） |
| `4c66425` | A2-1b | 探针场景 `m2-a1b`（9 步）；`m2-a1` 03 / 08 只数数据列 |
| `cd6c6b1` | A2-1 审核 | `M2A1-IR-O05`：读取失败时页顶栏区分有无上次结果（§12） |
| 本文 §12 所在的文档提交 | A2-1b | 本文 §12、验收 §9、设计 §3.7 / §3.8 / §13、审核台账 `M2A1-IR-O05`、验收与追踪矩阵、路线图、截图、运行记录 |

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
| 数据 | `app/hooks/useNeedsYou.ts`（新）、`components/sessions/sessions-model.ts` | 收件箱的条目：与侧栏"需要你"组同一组会话（`needsYouEntries`，含停下闸门的子会话）；顺序是 Pulse 的（等待确认、失败、已中断；同类按最近活动），侧栏组保持 Core 最近活动在前，两者只保证同一组、不保证同一顺序；继续运行用的 Agent 设置取自会话钉住值与输入框的权限 / 步数 |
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
| Vitest | 同上 | 119 个文件、871 项通过（对照 `e9aade4` 的 117 个文件、858 项：+2 文件、+13 项） |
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
| 状态 | `workbench/store/types.ts`、`reducer.ts`、`persistence.ts` | `AgentsState.inspectorPin`（"" 为跟随）；动作 `inspectorPin`；`drop` 命中钉住的会话时一并取消钉住（删除会话、载入时会话已不在列表）；读取早于此字段的已存状态时默认 ""；不变式 INV-9。（原实现在类型不对时作废整份已存状态，独立审核 `M2A4-IR-F01` 改为只把这一项读作 ""，`b2458f7`） |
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

## 10. A2-5 交付清单

### 10.1 变更文件

| 部分 | 文件 | 作用 |
|---|---|---|
| 结论 | `components/review/delivery-model.ts`（新） | `deliveryItems(sources, …)`：五个条件，每个的结论（满足 / 未满足 / 不适用 / 未知）、一句话、细节与来源只由对应的 Core 回报决定；读取中没有结论；`deliveryCounts` 只数非零项。纯函数，没有 I/O |
| 读取 | `components/review/useDeliveryReads.ts`（新） | 工作树检查或项目检出的 Git 状态、冲突检测、检查结果、Task State 四路读取。每份回报标上读它的会话：换会话时先显示"读取中"、迟到的上一个会话的回复丢弃；同一会话重读时保留上一次的结论直到回复到达，重读失败变为"未知"。读取时机见设计 §7.2 |
| 组件 | `components/review/DeliveryChecklist.tsx`（新）、`review.css`、`primitives/icons.ts` | 标题行（计数、运行中提示、刷新）；一行一个条件，结论图标形状各不同、结论词总是写出；有细节的行可展开，未满足与未知默认展开；主区窄于 560 时来源换行。刷新按钮同时让所在视图重读文件列表（`onRefreshView`） |
| 交接 | `components/review/WorktreeHandoffCard.tsx`、`useWorktreeHandoff.ts` | 取出 `handoffBlockedReason`（不能应用的原因，按人处理的先后）与 `HandoffApplyButton`（按钮 + 确认对话框），清单与 IDE 源代码管理的交接条共用。钩子按会话标记计划、丢弃迟到回复，读取失败（`readError`）与应用失败（`applyError`）分开 |
| 接线 | `components/review/ReviewWorkspace.tsx`、`app/WorkspaceReviewRoute.tsx`、`scm/ScmWorktreeView.tsx` | 变更视图顶部放清单，去掉原来的交接条、冲突横幅与 `CheckSummary`（删除）；会话状态传入（"还没有运行"）；文案对象整份传入，不再逐键抄写 |
| 共用文字 | `components/inspector/check-state.ts`、`task-obligation.ts`（新）；`ChecksPanel.tsx`、`TaskStatePanel.tsx` | 检查的状态与决定来源、义务名，Inspector 与清单用同一套文字 |
| 文案 | `lib/i18n/app-copy.ts` | `delivery*` 中英两套 |
| 夹具 | `visual/app-stub.ts` | 交接计划的提交改成 Core 实际给出的形状（`git cherry` 的完整哈希，没有标题） |
| 原型 | `frontend/design-lab/delivery-screens.lab.ts`（新） | 截图见 [screenshots/README.md](screenshots/README.md) |
| 探针 | `scripts/ui-probe/scenarios/m2-a5/`（新，7 步） | 见 [ACCEPTANCE.md](ACCEPTANCE.md) §7 |

### 10.2 实现中的决定

| 决定 | 理由 |
|---|---|
| 第四个结论词"不适用" | "没有必需的检查""没有待应用的提交""还没有运行"说"满足"是空成立（与 `M2-L06` 同类）；"不适用"不计入满足 |
| 结论由纯函数算出，组件只画 | 每一条"只来自 Core 的回报"的规则都能在 `delivery-model.test.ts` 里用 Core 回报的样本逐条核对，不经过渲染 |
| 本地会话的未提交文件写"不一定都是本会话的" | 本地会话与用户、别的本地会话共用项目检出，Core 不区分文件属于谁 |
| 冲突只列与本会话有关的 | Core 的冲突检测覆盖全部检出；别的两个会话之间的重叠不是本会话交付的条件 |
| 冲突的文字写"未提交修改" | Core 的 `WorktreeConflicts` 只比较各检出的未提交文件；已提交的重叠由交接计划判断。原稿"改了同样的文件"会让人以为提交过的修改也比较过（§10.4） |
| 提交只显示 7 位前缀，悬停看完整哈希 | Core 按 `git cherry` 给出完整哈希、没有标题；40 位哈希挤掉同行的来源与按钮 |
| 没有待应用的提交时不显示"应用"按钮 | 这时按钮永远不可用；行上已写"没有待应用的提交"，按钮只是噪音。被阻止（有提交但不能应用）时按钮仍在、不可用，原因写在行上 |
| 应用失败不把交接行变成"未知" | 计划是读到了的；失败原因写在该行（`role="alert"`），与读取失败分开 |
| 刷新同时重读文件列表 | 清单在文件列表之上；只重读清单时，清单说"没有未提交的文件"而下面仍列着文件（探针 `m2-a5/04–05` 遇到） |
| 不出现"已验证" | 那是 `VerifyDelivery`（Core T1，未钉住）的结论；文案测试守住 `delivery*` 文案中没有 "verif / 已验证 / 验证通过"，组件里没有写死的文字 |

### 10.3 测试结果

| 检查 | 基线 | 结果 |
|---|---|---|
| `npx tsc --noEmit` | `1b0ea05` | 通过 |
| Vitest | 同上 | 123 个文件、902 项通过（A2-4 与 `M2-L06` 之后 +2 文件；+17 项，删去 `CheckSummary` 的 2 项） |
| Playwright（`visual-tests/`，Chromium） | `4482b49` 的代码（提交前的同一工作树） | 全量 214 项通过（3.7 min）。此前一次全量（交付文案与按钮条件改正之前）213 / 214，失败一项即 `M2-L07`（§10.5）；变更视图相关 11 项在改正后另跑一次通过 |
| `vite build` | 同上 | 通过 |
| Go | — | 本切片没有改 Go；探针构建的自检通过 |
| 打包应用探针 | 见 [ACCEPTANCE.md](ACCEPTANCE.md) §7 | |

A2-5 新增的测试：`delivery-model.test.ts` 15 项（12 项实现自带，另 3 项是独立审核 `M2A5-IR-F01`/`F02`/`F03` 补的回归；只在 Core 的回报表明条件成立时说满足；空成立时说不适用；一项读取失败只让该项未知并写出 Core 的原因；读取中没有结论；看不见或无法确认归属的工作树不计文件；本地会话读项目检出并说明不一定都是它的；只保留与本会话有关的冲突并写出另一方；交接不能应用的原因按处理先后、Core 自己的原因原样写出；检查以 Core 在当前状态下的 `satisfied` 为准而不是命令退出码；不在 Git 中时说明检查结果不会被接受；写出剩余义务名、证据不可读为未知；文案里没有"已验证"）；`DeliveryChecklist.test.tsx` 6 项（换会话时显示读取中、迟到回复丢弃；同一会话重读时保留结论、重读失败为未知；应用失败写在交接行而计划不变为未知；被阻止时按钮不可用、没有待应用的提交时没有按钮；借来的工作树不给应用按钮；未满足与未知默认展开、展开按钮写明是哪一项）。删去 `ChecksPanel.test.tsx` 里 `CheckSummary` 的 2 项（组件已删除，检查的判定由 `delivery-model.test.ts` 覆盖）。

### 10.4 探针发现、提交前修正

`m2-a5` 第一次运行（未提交的代码）失败在步骤 03：场景让工作树提交了一个修改 `src/app.ts` 的提交，项目检出里同一文件有未提交修改，预期"没有冲突"为未满足，实际为满足。读 Core `runtime/worktree_conflicts.go`：冲突检测只比较各检出 `git status` 里的未提交文件，这是 Core 的规则，不是 Desktop 的错误；错的是原稿文案"没有别的检出改了同样的文件"。随之改正：

| 问题 | 改正 |
|---|---|
| 冲突文案说"改了同样的文件"，Core 只比较未提交的 | 文案改为"未提交修改"；设计 §7.1 写明 Core 比较什么、已提交的重叠由交接计划管；场景改为工作树里有未提交的同一文件 |
| 交接行列出 40 位提交哈希；夹具里的提交是"哈希 标题"，Core 从不这样给 | 显示 7 位前缀，`title` 为完整哈希；夹具改为完整哈希 |
| 应用之后"没有待应用的提交"一行旁边留着永远不可用的按钮 | 没有提交时不渲染按钮（组件测试先红后绿：去掉条件时"absent when nothing is left to apply"失败） |
| 刷新后清单说"没有未提交的文件"，下面的文件列表还是旧的 | 刷新同时重读文件列表；`m2-a5/05` 断言两者一致 |
| 场景脚本把确认框标题写成半角"?"，文案是全角"？" | 场景改正；不是应用的问题 |

### 10.5 实现期间发现的问题：模式切换的调用计数在满载时偶发失败（M2-L07）

| 项 | 内容 |
|---|---|
| 现象 | 提交前的 Playwright 全量 214 项中 213 项通过；`workspace-modes.spec.ts`"a switch asks nothing of Core"失败，来回切换期间记到 `ListDir`、`GitStatus`、`ListDir`、`GetState`、`GetState` 等调用。单独运行 5 / 5、8 个并发 24 / 24 都通过 |
| 根因 | 两批本属于前面步骤的读取在机器满载时落进了"来回切换"的计数：（1）测试桩在页面载入 400 ms 后一次性发出夹具的运行事件，应用对 `run.started` 等以读取回应（`GetState` 与对话的读取）；（2）IDE 第一次出现时的读取（`ListDir`、`GitStatus`）。测试在记基线前、在第一次切换后都只固定等 300 ms。（1）已复现（见红 / 绿）；（2）由失败记录里的调用名推断，未单独复现。与 A2-5 无关；应用的行为（切换不调用 Core）没有变 |
| 修复 | `visual-main.tsx` 在事件发出后设 `window.__lcxEventsDelivered`；测试先等它，再在每次计数时一直收集，直到连续两个 250 ms 窗口没有新调用。等得更久只会多收到调用，断言（切换期间为空、终端变高只有一次 `TerminalResize`）因此不放松 |
| 红 / 绿 | 把桩的 400 ms 拉长到 1500 / 1800 / 2100 ms，原测试失败，多出的正是这批读取；修复后 1500 / 1800 / 2100 / 2700 ms 都通过，8 个并发重复 24 次 24 / 24 |
| 提交 | `4482b49` |

## 11. A2-6 会话页的状态词汇

设计 §6：对话页的标题、执行计划的任务卡片与 Inspector 的子 Agent 树，用侧栏、首页与全部会话已经在用的同一套阶段图标、状态词与色调（§2）。

### 11.1 变更文件

| 部分 | 文件 | 作用 |
|---|---|---|
| 阶段标记 | `components/sessions/PhaseMark.tsx`（新） | 会话阶段只有这一种画法：本进程正在运行的画活动环，其余画 §2 的阶段图标与色调。侧栏行、全部会话的列表与看板、首页的行、对话页标题、任务卡片、Inspector 子 Agent 树都用它；`SessionsList` 自己的 `StatusMark` 删除 |
| 词的色调 | `lib/session-phase.ts` | `PHASE_HINT`：阶段 → 文字色调类，只有这一张表；`session-row-view.ts` 的 `HINTS` 与 `ThreadRow` 的 `attentionTone` 属性删除 |
| 标题 | `components/thread/ThreadIntro.tsx`（新，自 `ThreadWorkspace` 拆出）、`thread.css` | 标题与一行元信息；状态小标签是中性底色，里面是 `PhaseMark` 与状态词，原来按状态整块着色的 `status-pill` 变体删除。`ThreadWorkspace` 拆出后回到架构测试的 350 行以内 |
| 任务卡片 | `components/thread/ExecutionTasks.tsx`、`tasks.css`、`lib/execution-tasks.ts` | 已启动的任务画子会话的 `PhaseMark`，提议画空心圆；`tasksInOrder`：子会话需要你（停在闸门、失败、中断）的任务在前，两组内新的在前；运行结束与尚未运行的子会话的词为中性 |
| 子 Agent 树 | `components/inspector/SubagentTreePanel.tsx`、`RunSettingsPanel.tsx`、`inspector-types.ts`、`inspector.css` | `phaseLabel` + `PHASE_HINT` 取代只认三种状态的 `subagentActive / Completed / Interrupted`（`M2-L08`） |
| 文案 | `lib/i18n/app-copy.ts`、`app/presentation-model.ts` | 任务卡片的闸门词与侧栏同为"等待确认 / Waiting for approval"；对话页闸门卡片用收件箱的同一条规则与两个键（只剩一个人工闸门时 `gateApproveContinue`，还有别的时 `gateApprove`），`approve` 键删除；中文 `taskResolutionOpen`"进行中"改为"未结案" |
| Inspector 标题区 | `app-shell/shell.css`、`inspector/inspector.css`、`inspector/Inspector.tsx` | `M2-L09` |
| 选择器 | `primitives/primitives.css` | `M2-L10` |
| 原型 | `frontend/design-lab/session-status-screens.lab.ts`（新） | 截图见 [screenshots/README.md](screenshots/README.md)"会话页状态" |
| 探针 | `scripts/ui-probe/scenarios/m2-a6/`（新，5 步） | 见 [ACCEPTANCE.md](ACCEPTANCE.md) §8 |

### 11.2 实现中的决定

| 决定 | 理由 |
|---|---|
| 标题的状态标签不再按状态整块着色 | §2：颜色只重复文字。整块着色让"失败""等待确认"成为页面上最响的东西，侧栏的同一行没有这样做。需要你的状态（失败、等待确认、已中断）在两处是同一个颜色；安静的状态（本轮已结束、待启动、在别处运行、未知）取各自表面的中性文字层级——标题标签 `--fg-2` / 600，侧栏行 `--fg-3` / 400——与周围文字的层级一致，而不是强行同色（`M2A6-IR-O01` 的裁决） |
| 任务卡片右上沿用任务自己的词，只换色调 | 任务的状态（提议、运行中、运行结束 · 待审阅）与子会话的阶段不是一回事；"运行结束"不等于目标完成，所以不再用 `--ok` |
| 运行结束、尚未运行的子会话为中性 | 与侧栏一致：安静的状态不着色，需要你的才着色 |
| 需要你的任务排在最前 | 设计 §6；与侧栏的"需要你"组同一判定（`sessionPhase`），本进程持有的运行不算需要你，不论 Core 存的是什么 |
| 闸门卡片与收件箱同一条规则、同一对键 | 两处调用同一个 `approveGateAndContinue`；只剩一个待确认的人工闸门时两处都说"确认并继续"，还有别的时都说"确认"（无论先确认哪一个，运行都不会继续，`useGateApprovals` 的 `more`；独立审核 `M2A6-IR-F01`，复核 `M2A6-V-F01`） |
| 中文"未结案" | "进行中"已是侧栏运行组的名字；探针 `m2-a6/02` 的快照里标题读作"等待确认 · 进行中"，像是说会话在运行 |

### 11.3 测试结果

| 检查 | 基线 | 结果 |
|---|---|---|
| `npx tsc --noEmit` | `b339da1` | 通过 |
| Vitest | 同上 | 125 个文件、913 项通过（A2-6 实现时）；独立审核加入 `ApprovalCard.test.tsx` 2 项后为 126 个文件、915 项。`2ea2d8a` 以来新增 7 项、删去 0 项：A2-6 的 `execution-tasks.test.ts` 3 项、`SubagentTreePanel.test.tsx` 2 项（共用词汇与色调、未知状态原样写出），A2-5 审核的 `delivery-model.test.ts` 2 项；独立审核再加 2 项（闸门卡片的按钮词，`M2A6-IR-F01`） |
| Playwright（`visual-tests/`，Chromium） | 同上 | 全量 216 项通过（3.8 min）：A2-5 时的 214 项 + `inspector-pin.spec.ts`"a picker in the Run pane …"+ `app.spec.ts`"a thread row that has the keyboard focus …" |
| `vite build` | 同上 | 通过 |
| Go | — | 本切片没有改 Go；探针构建的自检通过 |
| 打包应用探针 | `bb8fc2c` | `m2-a6` 5 / 5 与其余 14 个场景共 179 步全部通过，见 [ACCEPTANCE.md](ACCEPTANCE.md) §8.2 |

### 11.4 实现期间发现的问题（M2-L08–M2-L11）

| ID | 现象 | 根因 | 修复 | 红 / 绿 | 提交 |
|---|---|---|---|---|---|
| `M2-L08` | Inspector 子 Agent 树只认运行中、运行结束、中断三种状态，其余原样显示 Core 的字符串：停在闸门的子会话写着 `waiting_gate` | `SubagentTreePanel` 自己的 `statusLabel` 早于 §2 的共用词汇 | 改用 `phaseLabel` 与 `PHASE_HINT` | 新测试"writes every known status in the shared vocabulary"放在旧组件上失败（渲染出 `waiting_gate`，1 失败 / 4 通过），新组件 5 / 5 | `2447176` |
| `M2-L09` | 英文界面里 Inspector 的五个分页标签全部被截断 | 标题行 R3（`a97bda4`）给 `.toolbar-spacer` 设了 96px 的拖动保留宽度（`flex: 1 0 var(--drag-reserve)`），这条规则也作用于 Inspector 标题区里的同名占位，分页被挤窄 | 保留宽度只给 `.toolbar-main > .toolbar-spacer`；Inspector 标题区去掉占位（关闭按钮 `margin-left: auto`），分页的内边距随窗格宽度在 7px 到 4px 之间收缩 | 红：三个文件换回 `e1fd637^`，`inspector-pin.spec.ts`"at its narrowest"（280 宽，中英两种语言）失败，五个英文分页都 `clipped`；绿：该文件 3 / 3。打包应用 `m2-a6/05` 在 280 宽量得 35 / 35 / 54 / 51 / 30 px，都不截断 | `e1fd637` |
| `M2-L10` | 英文的运行分页里权限选择器显示"W.. Edit project files and run project commands"：值被截成一个字母，说明完整 | 触发器里值（`<span>`，`overflow: hidden`，最小宽度 0）与说明（`<small>`，不换行，最小宽度 auto）同一行，空间不够时让出的是值。Desktop 2.0 之前就有（`git log -S` 指向 `e01bd11` / `9d3a010`），中文因为说明短而没有显露 | 说明先让（`flex-shrink: 1000`、最小宽度 0、自己的省略号），说明没了才截值 | Playwright"a picker in the Run pane shows its value whole …"在修复前失败（`value: true, description: false`，即值被截、说明完整），修复后通过；打包应用 `m2-a6/04–05` 在 WKWebView 里 320 与 280 宽值都完整 | `ff3a555` |
| `M2-L11` | 侧栏行有键盘焦点（鼠标在别处）时，"…"按钮与时间叠画，按钮左侧露出时间的首位数字 | `:focus-within` 显示按钮，时间只在 `:hover` 与菜单打开时隐藏（`0dd0bd7` 起）。WKWebView 的鼠标点击不聚焦行，所以只有键盘用户遇到；Chromium 点击会聚焦，A2-6 的闸门原型图里看到 | 时间在显示按钮的同三种条件下隐藏 | 新测试修复前失败（`visibility` 为 `visible`），修复后通过；重截的原型图里不再露出 | `b339da1` |

## 12. A2-1b 全部会话的多选与批量操作

设计 §3.8：列表视图里多选，批量固定 / 取消固定 / 归档 / 恢复，应用级提示条带撤销。Core `v0.1.4` 没有批量接口，逐个调用 `UpdateSessionUI`。

### 12.1 变更文件

| 部分 | 文件 | 作用 |
|---|---|---|
| 选择的规则 | `components/sessions/sessions-selection.ts`（新） | 纯函数：切换、锚点范围（无锚点时等于切换）、`⇧↑/↓` 扩展、只计可见项、可用动作、每种动作的目标与跳过（本进程运行中的不归档）、`patch`、提示条文案、撤销的动作。没有 React，单元测试直接覆盖 |
| 页面状态与键 | `components/sessions/useSessionsBatch.ts`（新） | 选择、换文件夹 / 视图 / 项目清空、`⌘A` 与 `Esc`、执行与进度、提示条与撤销；项目在批量中途切换时不发出提示（撤销属于原项目） |
| 批量条 | `components/sessions/SessionsBatchBar.tsx`（新） | 三态全选框（`indeterminate`）与"已选 N 项"、动作按钮（执行中 `aria-disabled`）、取消选择（窄于 600 收为图标，名字不变） |
| 列表 | `components/sessions/SessionsList.tsx`、`sessions.css` | 每行的选择框是行按钮的兄弟元素、`tabIndex=-1`、名字"选择 <标题>"；表头三态框；`⌘`-点击切换不打开、`⇧`-点击范围；选中底色；`⌘A` / `Esc` / `⇧↑↓` 的处理挂在列表容器上，容器 `tabIndex=-1`（§12.4） |
| 页面 | `components/sessions/useSessionsPage.tsx` | 有选中项时批量条取代页顶栏 |
| 应用的批量调用 | `app/hooks/useSessionMaintenanceActions.ts` | `updateSessionsUI`：一个完成再发下一个；每个结果立即进入应用的会话；Core 拒绝的带回原因、不打断其余；归档成功的会话关闭它们的 Tab（与单个归档相同） |
| 提示条 | `app/NoticeToast.tsx`（新）、`app/WorkspaceOverlays.tsx`、`styles/toast.css`、`App.tsx` | 应用级（换页面仍在）；8 秒；指针悬停或焦点在其中时暂停；焦点在其中时 `Esc` 关闭并把焦点还回去；`role="status"` 礼貌播报，进度不播报；与错误提示条在同一个以底边为锚的栈里（提示在上），后到的不推动先到的；换项目时清掉 |
| 布线 | `app/WorkspaceView.tsx`、`app/useWorkspacePages.tsx`、`app/WorkspaceLayers.tsx` | `WorkspaceView` 的属性包含 `WorkspacePagesInput`，不再重复声明页面要的回调（`WorkspaceView.tsx` 回到架构测试的 350 行以内） |
| 文案 | `lib/i18n/app-copy.ts` | 中英：已选 N 项、选择 <标题>、进度、完成 / 撤销完成、跳过、失败（第一个原因 +"等"） |
| 测试 | `sessions-selection.test.ts`（新，13 项）、`NoticeToast.test.tsx`（新，4 项）、`useSessionsPage.test.tsx`（+6 项）、`visual-tests/sessions-batch.spec.ts`（新，3 项） | 见 §12.3 |
| 原型 | `design-lab/sessions-screens.lab.ts` | 批量条 1440 / 560 × 深浅、归档后的提示条 1440 × 深浅；列表与菜单的截图因新增选择列重截 |
| 探针 | `scripts/ui-probe/scenarios/m2-a1b/`（新，9 步）；`m2-a1/03`、`m2-a1/08` | `m2-a1` 的两步数表头的列，改为不计选择列（它们问的是数据列） |

### 12.2 实现中的决定

| 决定 | 理由 |
|---|---|
| 逐个调用、不并发 | 设计 §3.8；本地调用很快（打包应用里固定 5 个，连同真实点击与步骤的检查共 0.3 秒：探针步骤 03 → 04）；结果的顺序与失败的位置可说明 |
| 撤销只作用于这一次实际改动了的会话 | 被跳过与被拒绝的会话本来就没变；撤销它们会改动用户没有让改的东西 |
| 固定 / 取消固定保留选择，没有撤销 | 按钮随之变为相反的动作，它就是撤销；归档 / 恢复后行离开当前文件夹，选择随之清空 |
| 提示条属于应用、换项目时清掉 | 撤销作用于提示条所属项目的会话；另一个项目里的撤销按钮会改错项目 |
| 撤销的进度写在提示条里，不播报 | 读屏只听到结果（"已恢复 4 项"），不听到"正在恢复 1 / 4…" |
| 选择框 `tabIndex=-1`，不进 Tab 顺序 | 500 行就是 500 个停靠点；键盘用 `⌘A` 与 `⇧↑↓`，读屏用每行的选择框（它们在无障碍树里） |
| 表头的三态框对读屏隐藏 | 表头整体对读屏隐藏（§3.4）；它的可访问替身是批量条上的同一个框 |

### 12.3 测试结果

| 检查 | 结果 |
|---|---|
| `npx tsc --noEmit` | 通过 |
| Vitest | 127 个文件、939 项通过。本切片新增 23 项：`sessions-selection.test.ts` 13 项、`NoticeToast.test.tsx` 4 项、`useSessionsPage.test.tsx` 6 项（`AC-A-07` 的组件级流程、Core 拒绝的原因、`⇧`-点击 / `⌘`-点击 / `⇧↓`、固定与 `Esc`、换文件夹与搜索框里的 `⌘A`、§12.4 的焦点） |
| Playwright（Chromium） | `sessions-batch.spec.ts` 3 / 3：`AC-A-07`（选 5、其中 1 个在本进程运行 → 归档 4、提示条写明跳过 1 → 换页面后提示条仍在 → 撤销 → 4 个恢复、已归档计数回到 0）；批量条与页顶栏同高同位、选择列不移动标题；560 宽按钮文字完整、取消选择为图标。全量 219 项通过（4.0 min）：A2-6 时的 216 项 + 这 3 项 |
| `vite build` | 通过 |
| Go | 本切片没有改 Go；探针构建的自检通过 |
| 打包应用探针 | `m2-a1b` 9 / 9、`m2-a1` 13 / 13 与其余场景的回归，见 [ACCEPTANCE.md](ACCEPTANCE.md) §9 |

### 12.4 实现期间发现的问题：WKWebView 里点击批量条的按钮后，`Esc` 与 `⌘A` 到不了页面

| 项 | 内容 |
|---|---|
| 现象 | 打包应用里，点"固定"之后焦点落在 `.mode-view`（批量条之外）。这时 `Esc` 不能取消选择，`⌘A` 不被页面拦截、交给"编辑"菜单的全选。Vitest 与 Playwright 全部通过：jsdom 与 Chromium 都会因点击聚焦按钮 |
| 根因 | WKWebView 只在按钮与复选框显式写了 `tabindex` 时才因点击聚焦它们，否则聚焦最近的可聚焦祖先。处理键的元素（原先是行的 `ul` 与批量条）都不可聚焦，最近的可聚焦祖先是更外层的 `.mode-view`。行的选择框不受影响：它写了 `tabIndex=-1`，所以点击会聚焦它（探针步骤 03：`focus` 为 `sessions-check`） |
| 修复 | 处理移到列表容器，容器与批量条都设 `tabIndex=-1`（可被点击聚焦，不进 Tab 顺序），二者自身不画焦点环 |
| 红 / 绿（WKWebView） | 同一个场景 `m2-a1b`，只去掉这两个 `tabIndex` 的包：步骤 04 失败，`focus` 为 `mode-view`、`inBar` 为 false（`2026-11-27T15-40-32Z-m2-a1b-red`）；修复后的包：步骤 04 `focus` 为批量条，步骤 05 真实 `Esc` 清空了选择、焦点回到行（`2026-11-27T15-41-20Z-m2-a1b`） |
| 红 / 绿（Vitest） | 新测试"takes ⌘A and Esc when a press left the focus on the list or the bar itself"把焦点放在 WebKit 放的位置：两个 `tabIndex` 去掉时失败（1 失败），恢复后该文件 19 / 19 |
| 同时发现 | 探针第一次运行时 `⌘A` 在窗口激活之前发出，页面没有收到（批量条没有出现）。场景改为在同一批真实输入里先点击标题行的拖动区激活窗口，与人的操作相同 |

### 12.5 随本切片关闭的审核观察 `M2A1-IR-O05`

| 项 | 内容 |
|---|---|
| 现象 | 之前读成功过、这一次重读失败时，页顶栏写"只显示最近的会话"；实际显示的是上一次读到的完整结果与实时会话的合并 |
| 修复 | `useAllSessions` 报告 `stale`（最近一次读取失败、该项目之前有完整读取）；页顶栏此时写"显示上次读取的结果"，从未读成功时仍写"只显示最近的会话"（此时只有实时会话，这句话为真）。设计 §3.7 同步 |
| 红 / 绿 | 新测试"on a failed re-read, says the rows are the last read's rather than only the recent sessions"：修复前失败（页顶栏为 "Showing recent sessions only"），修复后通过；全量 Vitest 127 个文件、940 项通过 |

### 12.6 打包应用回归

A2-1b 的包上依次运行其余 14 个场景（`smoke`、`m1-s0`、`m1-s2`、`m1-s2r`、`m1-r3`、`m1-s3`、`m1-s4`、`m1-s5`、`m3-panel`、`m2-a2` 至 `m2-a6`）：13 个通过；`m1-s4` 第一次在步骤 11 失败（真实 `Return` 发出且窗口在前，但"全部标签页"没有关闭），单独重跑两次都通过。之后为该场景加了 `Return` 的记录（步骤 10 在页面上记下 `keydown` 是否到达、是否为输入法键、焦点在哪、列表是否处理），再跑两次：一次步骤 13 的真实点击被搜狗输入法的窗口挡住（`covered by 搜狗输入法`），一次步骤 21 等不到"全部标签页"打开；两次步骤 11 都记到 `Enter`（`keyCode` 13、非输入法）并被列表处理。这些失败都不在 A2-1b 改动的代码路径上（全部会话页、`NoticeToast`、批量条）；原因未定，登记为 `M2-L12`。

### 12.7 独立审核之后

审核 `M2A1bReview`（[reviews/m2-a1b/REVIEW.md](../reviews/m2-a1b/REVIEW.md)）的两项修复摘入为 `60b82a0`（`M2A1b-IR-F01`）、`d9459d5`（`M2A1b-IR-F02`），报告为 `c187351`。

| 变更 | 文件 | 说明 |
|---|---|---|
| 批量中途换项目，Core 的回答不写进新项目 | `app/hooks/useSessionMaintenanceActions.ts`、`App.tsx` | 写入状态时比较状态里的项目与批量开始时的项目（读状态，不读渲染时的值）；`App` 传入 `state.workspace` |
| 一项都没改变的归档 / 恢复保留选择 | `components/sessions/useSessionsBatch.ts` | 只有 `done` 非空时清空选择 |
| 设计对齐 | DESIGN §3.8、[LC_DESKTOP_MOTION_SPEC.md](../LC_DESKTOP_MOTION_SPEC.md) §3.8 | 上面两条规则；有选中项时搜索与看板切换不在屏上（`O01`、`O05`）；"取消固定"是普通批量动作（`O02`）；批量条淡入、不交叉淡入（`O03`）；选中行悬停的 token（`O04`） |

§12.3 的"127 个文件、939 项"是 `c322b10` 上的数，§12.5 的 940 是 `cd6c6b1` 之后的数；审核加 2 项后为 942（审核分支上）。本分支摘入时已有 I3-T 与 A2-6 的测试，数字见下表（`O06`）。

| 检查 | 结果 |
|---|---|
| 红 / 绿 `F01`（实现负责人复核，未参与该修复） | 把 `useSessionMaintenanceActions.ts` 与 `App.tsx` 换回 `60b82a0^`、保留新测试：1 failed（旧项目的 `session-2` 被写进 `/elsewhere` 的状态）；复原后 8 / 8 |
| 红 / 绿 `F02`（同上） | 把 `useSessionsBatch.ts` 换回 `d9459d5^`：新测试 1 failed（`bar()` 为 null）；复原后该文件 21 / 21 |
| 摘入后的本分支（`c187351` + 本节文档） | `tsc` 通过；Vitest 131 个文件、966 项通过；Playwright `sessions-batch.spec.ts` 与 `app.spec.ts -g "session\|batch\|select"` 11 passed |
| 打包应用回归（探针包 `c187351-dirty`，17:44Z UTC，应用代码即 `c187351`） | `m2-a1b` 9 / 9、`m2-a1` 13 / 13、`m2-a2` 8 / 8。两项修复走的路径（全部被跳过的归档、批量中途换项目）不在场景里，由 Vitest 证明 |

## 13. A2-7 时间线视图与 Agent Hub（Harness 整合 PLAN 步骤 3–4 第一批）

设计 §14、`LC-D17`。旧 Harness 分支的"运行时"页（`RuntimeInspectorWorkspace` + `AgentHubPanel`）在 2.0 上编译通过但从未挂载（[../harness-integration/INTEGRATION.md](../harness-integration/INTEGRATION.md)）；本切片把事件时间线与 Agent Hub 放进会话 Tab 的"时间线"视图，删除那一页。分支 `feat/desktop-2.0-harness-views`，本地 Core `wt/core-req-02-host-file-read`（`b21049c` 系，`LC-D15`）；钉住 `v0.1.4` 的发布构建没有这些绑定。提交 `b97aebc`（代码）、`5389396`（探针）。

### 13.1 变更文件

| 部分 | 文件 | 作用 |
|---|---|---|
| 路由 | `app/workspace-route.ts`、`route-tabs.ts`、`hooks/useWorkbenchRoute.ts`、`WorkspaceRouteContent.tsx`、`WorkspaceChrome.tsx`、`useWorkspaceCommands.ts`、`app-shell/PageBar.tsx` | `thread` 路由带 `view`（`changes` / `timeline`），取代 `review` 种类；`threadView` / `threadRoute` 是唯一的读写入口；对话视图不写 `view`，所以 Tab 位置的往返不变。页顶栏分段三项；命令面板"显示对话 / 变更 / 时间线"，当前视图不列出 |
| 事件窗口 | `timeline/useTimelineEvents.ts`（新） | §14.6：从游标 0 分页读到最新，期间到达的实时事件暂存，读完再并入；按 ID 去重；500 条 / 2 MiB；每秒从游标续读一页；`prunedThrough`；读取失败保留窗口、停止续读，重试从游标继续；实时开关冻结显示 |
| 读事件 | `timeline/timeline-model.ts`、`timeline-copy.ts`（新） | 纯函数：哪些事件成行、工具开始 / 结束配对、按运行分组、类别与"问题"；每种 Core 事件的人话标题、次要信息与结果词。**只读 Core 存下的元数据**（§13.2） |
| 视图 | `timeline/TimelineView.tsx`、`TimelineToolbar.tsx`、`TimelineList.tsx`、`TimelineAgents.tsx`、`EventDetail.tsx`、`AgentDetail.tsx`、`TaskDetail.tsx`、`timeline.css`（新） | 按视图自身宽度三 / 二 / 一栏（`ResizeObserver`，绘制前测量）；`listbox` 与 `aria-activedescendant`；一栏时详情覆盖、`Esc` 还焦点 |
| Hub | `timeline/useAgentHub.ts`（新）、`useHubStream.ts`（自 `inspector/` 移入，未改） | 从 `AgentHubPanel` 拆出的状态与命令：视图修订号、修订过期重读、首次执行无记录不重发、引导排队 → 送达、交接、Worker 消息、任务启动 / 取消执行者 |
| 删除 | `inspector/RuntimeInspectorWorkspace.tsx`、`AgentHubPanel.tsx`（及 `Actions` / `Agents` / `Tasks`、测试、`agent-hub.css`）、`useExecutionInspector.ts`（及测试）；`runtime-inspector.css` 去掉整页布局 | 旧页的去向全部落地（§14.11）；剩下的 `.ri-*` 样式由仍待各自模块的面板（编辑租约、内核、资源）使用 |
| 文案与图标 | `lib/i18n/app-copy.ts`、`primitives/icons.ts` | 中英：视图名、工具条、每种事件的标题、Hub 状态词全表、详情的事实名、状态与错误 |
| 夹具 | `visual/fixture-data.ts`、`visual/app-stub.ts` | 两次运行、子 Agent、三个任务的 Hub 视图；事件只带 Core 存下的字段，工具的参数与结果在 `visualToolTranscript`，`GetRuntimeEventDetails` 按关联 ID 读出 |
| 测试 | `timeline-model.test.ts`（12 项）、`useTimelineEvents.test.ts`（9 项）、`TimelineView.test.tsx`（22 项）、`route-tabs.test.ts`、`useWorkbenchRoute.test.tsx`、`workspace-route.test.ts`；`visual-tests/timeline.spec.ts`（4 项） | 见 §13.3。旧 `AgentHubPanel.test.tsx` 的 14 项中 12 项迁入 `TimelineView.test.tsx`（同名，两项名字补了一句：失败后"并轮询"、修订过期"并重读视图"）；"渲染树、租约与输出通道"由三种宽度与任务详情的测试覆盖；"命令平面之外的动作后重读"由"给选中的 Agent 发消息并在发送后重读视图"覆盖 |
| 原型 | `design-lab/timeline-screens.lab.ts`（新） | 1440 / 1024 / 768 / 560 × 深浅、子 Agent、英文任务详情，见 [screenshots/README.md](screenshots/README.md) |
| 探针 | `scripts/ui-probe/scenarios/m2-a7/`（新，6 步）；`fake-model.mjs`（`[tool]`）；`run.mjs`（探针模型上下文 8,000 → 32,000，§13.4） | 见 [ACCEPTANCE.md](ACCEPTANCE.md) §10 |

### 13.2 实现中的决定

| 决定 | 理由 |
|---|---|
| 行只读 Core 存下的元数据，不读实时事件里的内容字段 | Core 存事件时只留元数据投影（`internal/session` `journalPayloadStrings`）。第一版的行写"命令或路径摘要"和"运行结束（原因）"，夹具里一切正常；打包探针第一次运行（`m2-a7` 步骤 02）显示存下的 `tool.start` 只有 `name` / `step` / `toolCallId`、`run.stopped` 是 `{}`——同一行在运行中写 `README.md`、重开后变空，运行的"出错结束"重开后消失。改为行只读已存字段（工具名 + 第 n 步），参数与结果在详情（来自对话记录）。夹具随之改为与 Core 的存储投影一致。想在列表里直接看命令需要 Core 存一个有界、去敏的摘要（工作区 `TODO.md` `CORE-REQ-12`，P3） |
| 运行怎样结束看终止事件的类型 | 同上：`run.stopped` 的错误不存。`session.failed` → "出错结束"、`session.interrupted` → "中断"，二者都是存下的事件类型 |
| 一轮的 `session.start` 归入它打开的运行 | Core 在运行拿到 ID 之前发出它；按 `runId` 分组时每一轮前面多出一个只有"本轮开始"的"运行之外"组（探针步骤 02 第一次运行）。只在下一行就是该运行的 `run.started` 时归入，否则仍在"运行之外" |
| 只用 Hub 的 Agent 树，不再读 `GetWorkerTree` | 同一棵树画两遍；Hub 的树带状态、修订与控制（§14.11） |
| `useHubStream` 原样移入 | 它的游标与重连规则已有独立审核（Harness 分支）；本切片只改挂载位置 |
| 布局按视图自身宽度，不按窗口宽度 | 侧栏与 Inspector 改变主区宽度；1024 窗口收起侧栏时视图 ≥ 760 是两栏，展开时 < 760 是一栏 |

### 13.3 测试结果

| 检查 | 结果 |
|---|---|
| `npx tsc --noEmit`、`npm run build` | 通过 |
| Vitest | 143 个文件、1077 项通过（`b97aebc` 工作树；`4f4ebe8` 之后再跑一次，同数通过，那次只在已有测试里加了一句断言）。时间线三个文件 43 项 |
| Playwright（Chromium） | `timeline.spec.ts` 4 / 4（`4f4ebe8` 之后再跑一次 4 / 4）；全量 224 passed（4.6 min，`b97aebc`） |
| 原型 | `timeline-screens.lab.ts` 12 / 12 |
| Go | 本切片没有改 Go；探针构建的自检通过 |
| 打包应用探针 | `m2-a7` 6 / 6 与其余 18 个场景的回归，见 [ACCEPTANCE.md](ACCEPTANCE.md) §10 |

### 13.4 探针发现、提交前修正

| 发现 | 处理 |
|---|---|
| 存下的事件没有内容字段（§13.2 第一行） | 行与组头改为只读已存字段；`timeline-model.test.ts` 新增"按类型、不按错误文本判断问题"与"运行的结束看终止事件类型"，实时 `run.stopped` 带 `error` 时不再标"出错结束" |
| `session.start` 自成一组（§13.2 第三行） | 分组规则 + 单元测试"puts a turn's session.start … in the run it opens" |
| 继续之后的运行失败：`window.overflow`，"newest group does not fit in 278 available tokens"（`session.failed` kind `window_overflow`） | 不是 Desktop 的缺陷：探针模型声明上下文 8,000、输出 1,000，Core 报告给最新一组只剩 278 个 Token，`[slow] [tool]` 的 40 段回复加 `README.md` 放不下（系统提示与工具定义各占多少没有单独测量）。探针模型的上下文改为 32,000（`run.mjs`，带注释）；改后步骤 06 通过，Core 报 `completed` |
| 夹具与 Core 不一致 | 夹具的事件带着 Core 不存的参数、错误文本、路径与分支，原型因此显示了生产里不会出现的内容。已改为只带已存字段 |
| 组的可访问名称把两个词连在一起：WebKit 读出"运行 · 11:04:46已结束"（`m2-a7` 步骤 02 的 `groups`） | 组头的标题与状态是两个 `span`，间距是 CSS；组以 `aria-labelledby` 指向组头，名称取文字。加一个视觉隐藏的" · "（`.sr-only`），可见的组头不变。`TimelineView.test.tsx` 断言组名以"数字 · 进行中"结尾：去掉分隔符为红，加上为绿。`4f4ebe8`；重建后的探针包读出"运行 · 11:24:43 · 已结束 · 192 毫秒" |
| 回归中 `m1-s3` 两步失败 | 步骤 05 断言编辑器写着"缺少 CORE-REQ-02"：I3-E1（`8a259ff`）之后编辑器显示 Core 读到的内容，该步每次都失败。I3-E1 的回归没有跑 `m1-s3`，是那次漏掉的；改为断言 README.md 的文字与 Core 读到的一致、输入框标为只读。步骤 02 在 3 次中 2 次只数到 2 个 Tab：Core 列出新会话后约 50 ms 发送才打开它的 Tab（只含步骤 01–02 的诊断场景跑 4 次，2 次在中间读到，未存），场景改为等到该会话的 Tab。`224cd1e`；改后连跑 2 次与重建后 1 次 13 / 13 |
| 回归中 `m1-s4` 步骤 17 连续 3 次失败 | 步骤假定对话在运行中逐段变长。实际对话只在 Core 存下回复后才显示它：诊断场景（步骤 01–16 加一个每 500 ms 采样主区的步骤，未存）里，运行中一直 238 个字符，运行结束时一次变为 854（多出 616，即整条回复）。之前钉住 `v0.1.4` 的通过也是 616，只是回复落在 6 s 等待之内；本地 Core 下落在第 7.5 s。场景的等待改为覆盖约 10 s 回复的剩余时间，注释写明增长的是存下的回复。`224cd1e`；改后连跑 2 次与重建后 1 次 22 / 22。对话不逐段显示回复本身见 [REVIEW_LEDGER.md](../REVIEW_LEDGER.md) `M2-L18` |

## 14. A2-8 Notebook 视图（Harness 整合 PLAN 步骤 3–4 第四批）

设计 §15、`LC-D17`、`LC-D20`。Notebook 页面来自 Harness 分支，步骤 1 已合入但从未挂载（旧分支用独立的 `notebook` 路由种类，2.0 没有）。本切片把它安置为会话 Tab 的第四个视图，加上离开与回来的视图记忆，修三处显示问题；页面的读写、版本、内核与运行逻辑不重写。

### 14.1 变更文件

| 部分 | 文件 | 作用 |
|---|---|---|
| 能力 | `lib/execution-capability.ts`（新） | `GetEvalConfig` 每个进程读一次，`useExecutionEnabled()`；读失败为关闭 |
| 路由 | `app/workspace-route.ts`、`WorkspaceRouteContent.tsx`、`useWorkspaceCommands.ts`、`app-shell/PageBar.tsx` | `ThreadView` 加 `notebook`；`shownThreadView` 在执行关闭时显示对话而不改位置；页顶栏第四段与命令"显示 Notebook"只在开启时出现 |
| 视图记忆 | `notebook/notebook-view-memory.ts`（新）、`useExecutionNotebook.ts` | §15.4：按会话记住打开的 Notebook 与未保存文本（32 个会话，先淘汰没有未保存文本的）；文档载入后才记，载入时文档与草稿一起设置；保存成功（含卸载后才完成的）把那段文本移出记忆 |
| 显示修复 | `notebook/notebook.css`、`NotebookCellCard.tsx`、`inspector/ResourceInspector.tsx`、`runtime-inspector.css`、`ExecutionNotebookWorkspace.tsx` | §15.3：图片按自身尺寸；序号是位置、执行序 `[n]` 单列；资源检查以内核列表为刷新键、重读时保留内容；受控进程 `.ri-processes` 样式（原 `.pd-breakpoints` 无规则） |
| 文案 | `lib/i18n/app-copy.ts` | `cmdShowNotebook`、`notebookCellExecution`（中英） |
| 夹具 | `visual/app-stub.ts`、`visual-main.tsx` | 桩默认执行关闭（与未设 `LCX_EVAL_ENABLED` 的宿主相同），`?notebook=on` 开启；夹具 Notebook 的单元格文本按版本写入、过期版本被拒，其余写操作仍是视觉空操作 |
| 测试 | `route-tabs.test.ts`、`ExecutionNotebookWorkspace.test.tsx`、`ResourceInspector.test.tsx`；`visual-tests/notebook-view.spec.ts`（新，7 项，含三张截图） | 见 §14.3 |
| 探针 | `scripts/ui-probe/scenarios/m2-a8/`（新，8 步）；`run.mjs`（场景的 `setup` 可返回 `appEnv` 加到应用环境并写进报告）；`native-input.swift`（`leftbracket` / `rightbracket` 键码 33 / 30） | 见 [ACCEPTANCE.md](ACCEPTANCE.md) §11 |

### 14.2 实现中的决定

| 决定 | 理由 |
|---|---|
| 能力读一次、不订阅 | 执行由宿主在打开项目时按环境开启（`internal/backend/eval.go`），进程内不变；没有变化可订阅 |
| 执行关闭时显示对话但不改写位置 | 改写会在 Tab 历史里留下一步用户没有做的导航；位置保留，执行再开时回到 Notebook |
| 视图记忆在内存、不写磁盘 | 未保存文本要与 Core 的版本对账才能安全持久化（重启后版本可能已变）；本批只解决视图切换丢字 |
| 资源检查以内核列表为刷新键，而不是让它订阅事件 | 视图已在每次运行、重置、关闭后重读内核；同一信号驱动两处，不多一条事件路径 |
| `KernelPanel` 不挂载 | §15.5：同一批内核上的第二个运行入口 |
| 探针用真实 `⌘[` / `⌘]` 离开与回来，用真实鼠标点分段让单元格失焦（命令面板不是"键盘离开不保存"的路径：它把焦点移进自己的输入框，单元格随之失焦保存；`M2A8-IR-F04`） | 合成点击不让 `textarea` 失焦，测不到"鼠标离开即保存"；键盘离开不失焦是 §15.4 的前提，要在 WKWebView 里看到 |

### 14.3 测试结果

| 检查 | 结果 |
|---|---|
| `npx tsc --noEmit`、`npm run build` | 通过（构建照旧删除 `frontend/dist/.keep`，不提交） |
| Vitest | 全量 154 个文件、1176 项通过（§14.4 全部修正之后）。改动期间：`components/notebook`、`components/inspector`、`src/lib/i18n`、`src/test/architecture.test.ts` 14 个文件 90 项；`src/app`、`src/hooks`、`src/components/app-shell`、`src/lib` 61 个文件 391 项 |
| 先红后绿 | `ResourceInspector`"re-reads Core when the refresh key changes…"：修复前失败（`executionResources` 只调用 1 次，应 2 次）；`ExecutionNotebookWorkspace`"numbers cells by position…"：修复前失败（第二格显示执行序 `7`，应为位置 `2`）；"does not bring back text whose save landed after the view closed"：提交前临时去掉保存成功后的 `settleNotebookDraft` 再跑，失败，恢复后 24 / 24 |
| Playwright（Chromium） | `notebook-view.spec.ts` 7 / 7（对本工作树的开发服务 `:34417`；默认端口 `:34115` 被 `wt/desktop-2.0-workbench` 的开发服务占用，未停止它） |
| Go | 本切片没有改 Go；探针构建自检通过 |
| 打包应用探针 | `m2-a8` 8 / 8 及回归，见 [ACCEPTANCE.md](ACCEPTANCE.md) §11 |

### 14.4 探针发现、提交前修正

| 发现 | 处理 |
|---|---|
| 资源检查在第一次运行后仍写"此会话尚无 Kernel"（运行 `2026-11-28T10-57-27Z-m2-a8` 的截图 `03`） | §14.1"显示修复"；步骤 03 加断言"资源检查随运行列出 Python 内核"，修复后的运行 `2026-11-28T11-02-13Z-m2-a8` 通过 |
| 受控进程列表是浏览器默认样式（修复后的运行截图 `06` 显示新样式） | 同上 |
| 原型截图里序号读作 1、1、2、3 | 同上 |
| 探针自身：第一次 `[role="dialog"] input` 取到的是另一个挂载但隐藏的对话框；选择语言后同一轮就点"创建"，React 尚未应用选择，Notebook 以 JavaScript 建立、`print` 报 `ReferenceError`；合成 `blur` 不经 React 的失焦处理，保存没有发生 | 场景改为在显示中的对话框里取元素、等触发器显示 `python` 后再创建、输入后等"未保存"出现再运行；失焦改用真实鼠标（步骤 07）。均为探针问题，不是应用缺陷：Core 在 JavaScript 内核上如实运行并报错，页面如实显示 |
| 路由与命令的测试组 37 项失败（列出的前 19 项都在 `useWorkspaceCommands.test.tsx`）："Wails bridge is not available"。`useExecutionEnabled` 读能力时，没有绑定的宿主在 `bridge.evalConfig()` 里同步抛错，`.then(…, () => false)` 只接住被拒绝的 promise，错误抛进了渲染：设计 §15.1"读失败按关闭处理"在这条路径上不成立 | 调用移进 promise 链（`Promise.resolve().then(() => bridge.evalConfig())`），同步抛错也成为"关闭"。现有测试即复现（先红），修复后 `src/app`、`src/hooks`、`src/components/app-shell`、`src/lib` 61 个文件 391 项通过。打包应用里绑定总在，这条路径到不了；`m2-a8` 回归所用的探针包构建于这处修复之前 |
