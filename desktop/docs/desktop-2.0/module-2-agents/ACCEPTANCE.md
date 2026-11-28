# 模块 2：Agents 工作区 · 验收

> 设计见 [DESIGN.md](DESIGN.md)（§11 切片与验收）；实现见 [IMPLEMENTATION.md](IMPLEMENTATION.md)。`AC-` 编号的完整定义见 [../LC_DESKTOP_ACCEPTANCE_CRITERIA.md](../LC_DESKTOP_ACCEPTANCE_CRITERIA.md)。
> 三类证据分开记录，互不替代：自动化（Vitest / Playwright-Chromium）、打包应用探针（真实 WKWebView + 真实 Go 适配层 + 真实 Core `v0.1.4` + 本地假模型，方法见 [../verification/UI_PROBE.md](../verification/UI_PROBE.md)）、OWNER_CHECK（执行环境做不到，需要 Owner 在打包应用里亲手确认）。结果取值同 [../module-1-shell/ACCEPTANCE.md](../module-1-shell/ACCEPTANCE.md) §1。

## 1. A2-1 全部会话

### 1.1 设计要求的验收（DESIGN §11）

| 要求 | 自动化 | 探针（打包应用，`m2-a1`） | 证据 |
|---|---|---|---|
| `sessionPhase` 全表：每个 Core 状态 × 本进程是否在跑 → 阶段、文件夹 | PASS（`lib/session-phase.test.ts`，12 行表 + 色调） | — | |
| 侧栏分组在重构前后对同一输入逐项相同 | PASS（一次性对照，未入库：`a9a5a59^` 的 `buildSidebarGroups` 与当前实现，9 种状态含空与未知 × 5 种元数据（置顶 / 归档 / 子会话）× 3 组"本进程在跑"，45 个会话的输出 JSON 逐字节相同；结果覆盖 9 种文字 / 色调组合）；常驻的是 `app/presentation-model.test.ts` | — | 本文 §3 |
| `mergeSessions`：按 id 去重、新旧、删除规则 | PASS（`sessions-model.test.ts`） | PASS：步骤 05 运行结束后卡片从"进行中"移到"已结束"，期间 `ListSessions` 调用 0 次 | |
| 位置编码往返与历史规则（文件夹 / 视图进历史，搜索 / 排序替换当前位置） | PASS（`route-tabs.test.ts`、`useSessionsPage.test.tsx`） | PASS：步骤 07 回到 Tab 时仍是看板 | |
| 文件夹计数、列表排序、看板列、空 / 错 / 加载、键盘 | PASS（`sessions-model.test.ts`、`useSessionsPage.test.tsx`） | PASS：步骤 03 计数（全部 4、需要你 1、进行中 1、待启动 1、已结束 1、已归档 0）且"需要你"与活动栏徽标相同；步骤 04 四列与各自的卡片 | |
| 截图：1440 / 768 / 560 × 深浅 | PASS（夹具，Chromium，[screenshots/](screenshots/README.md)：列表 3 宽 × 2 主题、看板 1440 × 2 与 560 深、无匹配、会话菜单 × 2） | WebKit 快照见运行记录 | |
| 真实 Core 里建会话，全部会话全部列出，状态与侧栏一致 | — | PASS：步骤 02 经 Core 建 4 个会话（结束 / 失败 / 待启动 / 运行中，`GetSession` 核对），步骤 03 四行、各在其状态的阶段 | |
| 打开一张卡片进入会话 | — | PASS：步骤 05 真实鼠标点击失败会话的卡片；步骤 06 它的 Tab 在前、消息已画出 | |

### 1.2 会话菜单与键位（DESIGN §3.4、§10）

| 要求 | 自动化 | 探针 | 备注 |
|---|---|---|---|
| 右键在指针处打开会话菜单，四项与侧栏相同，焦点在第一项，对象行保持悬停底色 | PASS（`visual-tests/app.spec.ts` "right-click opens the session menu…"；去掉底色规则时红：`rgba(0, 0, 0, 0)`） | PASS：步骤 09–10 真实右键；WebKit 自己的上下文菜单（重新载入、检查元素）没有出现；底色在 WebKit 里也不同于普通行 | |
| 菜单里点"归档"经 Core `UpdateSessionUI` 生效，会话离开"全部"进入"已归档" | — | PASS：步骤 11 真实点击；Core 的元数据 `ui.archived = true` | |
| `⇧F10` 在行下方、左缘对齐打开同一菜单；`Escape` 关闭，焦点回到行 | PASS（`useSessionsPage.test.tsx`） | PASS：步骤 12–13 真实按键（`⇧F10` 带 fn，与键盘功能键一致） | |
| `⌘F` 在页面在前时聚焦搜索框 | PASS | PASS：步骤 07 真实 `⌘F`，步骤 08 焦点在搜索框；查询把看板缩到唯一匹配 | WKWebView 没有自己的查找，原生菜单不占用 `⌘F` |
| 窄主区按容器宽度隐藏列 | PASS（截图 768 / 560） | PASS：步骤 08 窗口 700 宽（侧栏为抽屉），表头只剩状态、会话、运行位置、最近活动，无横向溢出 | |

### 1.3 `AC-` 条目

| 验收 | 本切片的结果 | 说明 |
|---|---|---|
| AC-V-07 状态六处一致 | 部分 PASS | 侧栏、全部会话列表、看板、首页（A2-2）、Focus Pulse、源代码管理的 Worktree 行用同一个 `sessionPhase`；探针核对了列表、看板、首页与活动栏徽标（`m2-a1/03`、`m2-a2/04`）。Inspector（A2-4）尚未实现，六处的完整核对随 A2-4 |
| AC-A-05 看板随状态换列 | PASS（A2-3 补齐） | 运行中 → 已结束（步骤 05）在真实 Core 里换列。停在闸门的一列：`m2-a3/03` 闸门会话的卡片在"需要你"列、`data-phase="gate"`；收件箱确认并运行结束后，`m2-a3/07` 同一张卡片在"已结束"列（见 §5）。卡片不可拖动：卡片是按钮，没有拖放处理 |
| AC-A-06 列表与看板同一组过滤 | PASS（自动化） | 两个视图读同一份过滤结果（`sessions-model.ts`）；探针步骤 08 在看板上过滤 |
| AC-A-07 多选归档与撤销 | PASS（A2-1b） | 见 §9：打包应用里真实点击与真实 `⌘A` 选中 5 个（其中 1 个在本进程运行），真实点击"归档"经 Core 归档 4 个、跳过运行中的 1 个，提示条写明；真实点击"撤销"在 Core 里恢复这 4 个 |

## 2. 运行记录

完整的运行目录与报告见 [../verification/runs/README.md](../verification/runs/README.md)。探针包 `b565bd6-dirty`（07:16Z）：未提交的已跟踪文件只有本模块的 `DESIGN.md`，应用代码与场景即 `b565bd6`。

| 时间（UTC） | 构建 | 场景 | 结果 | 记录 |
|---|---|---|---|---|
| 07:20 | `b565bd6` | `m2-a1` | PASS 13 / 13 | `2026-11-27T07-20-38Z-m2-a1`（7 张 WebKit 快照） |
| 07:16–07:20 | 同上 | `smoke`、`m1-s0`、`m1-s2`、`m1-s2r`、`m1-r3`、`m1-s3`、`m1-s4`、`m1-s5`、`m3-panel` | PASS，全部步骤 | 同目录下 9 份报告 |
| 07:21–07:27 | 同上 | `m1-s4` 再跑 5 次（后 2 次带拖动诊断） | PASS 5 / 5 | `M2-L04`：该包上 `m1-s4` 共 6 / 6 |
| 07:02–07:10 | `e5fe078`（修正前） | `m1-s2r`、`m1-s4` | FAIL，已处理：`M2-L02`、`M2-L03` 是场景缺陷，已改；`M2-L04` 见下 | `…-fail` 四份报告 |

**`M2-L04`（未定因，开放）**：`e5fe078` 包上 `m1-s4` 跑了 4 次，其中 2 次步骤 07 的真实拖动之后侧栏宽度为 0 与 267（应约 344）；`b565bd6` 包上 6 / 6 通过。两次失败都在 07:04–07:10 之间，同一时段另一次运行被"搜狗输入法"的浮窗挡住而拒绝点击，输入法浮窗是可能的干扰源，但没有证据。A2-1 没有改 `ResizeHandle` 与侧栏布局。步骤 07 现在记下拖动柄收到的每个指针事件，步骤 08 报告"按下 / 移动次数与起止 x / 松开"，下一次失败能区分"事件没到"（探针或系统）与"事件到了、宽度没跟上"（应用）。复现时由本模块负责处理。

**OWNER_CHECK**：在打包应用里用触控板与鼠标各右键一次会话行（菜单在指针处、行保持底色）；`⇧F10` 在实体键盘上（不按 fn 时 F10 若是媒体键，需 fn + ⇧F10）。

## 3. 一次性对照的方法

`a9a5a59` 把侧栏分组从私有的 `isRunningElsewhere` / `sessionStatusLabel` 分支改为调用 `sessionPhase`。对照方法：把 `a9a5a59^` 的 `frontend/src/app/presentation-model.ts` 原样复制到 `frontend/src/` 下的临时目录，与当前实现对同一输入各调用一次 `buildSidebarGroups`，比较 `JSON.stringify` 的结果；再确认输出覆盖了足够多的分支（36 个顶层线程，9 种"文字 / 色调"组合），避免两边都输出空数组而"相同"。对照文件用完即删，没有入库：它锁定的是一次重构的等价，以后的有意修改不该被它拦住。

## 4. A2-2 首页

### 4.1 设计要求的验收（DESIGN §4、§11）

| 要求 | 自动化 | 探针（打包应用，`m2-a2`） | 证据 |
|---|---|---|---|
| 新项目只有输入框且居中 | PASS（`HomeSections.test.tsx`：没有会话时模型为 `null`，不传分区） | PASS：步骤 02 Core 里 0 个会话，没有分区，输入块上下留白 232 / 232 | 快照 `02-home-empty-1440`；夹具截图 `home-empty-1440-{dark,light}` |
| 有会话时两个分区与侧栏的"需要你"一致 | PASS（`HomeSections.test.tsx` 与 `buildSidebarGroups` 的"需要你"组比较；`sessions-model.test.ts` 与"需要你"文件夹同序） | PASS：步骤 03 经 Core 建 4 个会话（结束 / 失败 / 待启动 / 运行中），步骤 04"需要你"= 侧栏"需要你"组 = `[fail] Bravo provider error`，分区数量 1 = 活动栏数字 1；"继续"按最近活动为运行中、结束、待启动三项；行高 36；输入框在页面上半部（上缘 215 / 页高 854） | 快照 `04-home-1440` |
| 行的内容：状态、当前情况 | PASS（失败原因、父会话名进入可访问名称） | PASS：失败行的可访问名称为"标题 · 失败 · 提供商拒绝了请求 · model probe/model: provider HTTP 400…"，运行中的行带运行指示 | 同上 |
| 实时更新 | — | PASS：步骤 05 慢运行结束，它的行在原处从"运行中"变为"本轮已结束" | |
| 整行可点 | PASS（`HomeSections.test.tsx`） | PASS：步骤 05–06 真实鼠标点击失败会话的行（先一下激活窗口），它的 Tab 在前、消息已画出 | 快照 `06-home-opened-thread` |
| "全部 →"打开全部会话的对应文件夹 | PASS（"需要你"→ `attention`，"继续"→ `all`） | PASS：步骤 07"需要你"的"全部"打开全部会话，当前文件夹 `attention`，唯一一行是失败会话 | 快照 `07-home-see-all` |
| 焦点规则 | PASS（分区内 `↑↓` / `End`）；首页打开即聚焦输入框的既有测试不变（`visual-tests/workspace-modes.spec.ts` 首帧焦点项通过） | 快照 `08-home-560` 里插入点在输入框 | 夹具截图 `home-focus-1440-dark`（键盘焦点环） |
| 窄窗 | PASS（截图 768 / 560 × 深浅） | PASS：步骤 08 窗口 560 宽（最小窗口，侧栏为抽屉），分区列宽 536，4 行都在一行 36px 内放下标题与时间，无横向溢出 | 快照 `08-home-560` |
| 标题优先，当前情况先截断 | 初版 FAIL（独立审核 `M2-R2-F01`：标题封顶在行宽 60%）；`5a3927b` 之后 PASS（`visual-tests/home.spec.ts` 5 条：1440 长标题不被截、当前情况先截断、1180 / 820 / 560 状态词与时间完整、一行 36px、无横向滚动） | 审核者在其探针包（`92ae368`）上 `m2-a2` 8 / 8、`smoke` 5 / 5 | 重生成的首页截图（`c64b589`） |

### 4.2 侧栏分组的修正（本切片发现）

| 项 | 内容 |
|---|---|
| 发现 | 侧栏分组（`buildSidebarGroups`）一律跳过子会话。Focus Pulse 与活动栏的数字取自侧栏的"需要你"组，所以停在工作流闸门或失败的子智能体不在侧栏、不进 Pulse；全部会话的"需要你"文件夹却列出它（`a9a5a59` 起的规则），两处数字不同 |
| 修复 | 侧栏改用全部会话的同一条规则 `listedAtTop`；这类子会话出现在"需要你"并带"在 <父会话>" |
| 红 / 绿 | 新测试"lists a child session at the top only while it needs you…"对 `HEAD`（`5665869`）的 `buildSidebarGroups`：FAIL（只得到 `running: [parent]`）；对修复后：PASS。方法同 §3：旧文件复制到临时目录运行，用完即删 |
| 回归 | `presentation-model.test.ts` 原有分组用例不变并通过；探针回归批次全部通过（下表） |

### 4.3 运行记录

探针包 `5665869-dirty`（08:01Z）：未提交的是 A2-2 的改动；构建之后只改了文档，应用代码与场景即本切片的提交。

| 时间（UTC） | 场景 | 结果 | 记录 |
|---|---|---|---|
| 08:02 | `m2-a2` | PASS 8 / 8 | `2026-11-27T08-02-11Z-m2-a2`（5 张 WebKit 快照） |
| 08:03–08:07 | `smoke`、`m1-s0`、`m1-s2`、`m1-s2r`、`m1-r3`、`m1-s3`、`m1-s4`、`m1-s5`、`m3-panel`、`m2-a1` | PASS，全部步骤 | 同目录下 10 份报告 |

**MANUAL_UAT_REQUIRED（OWNER_CHECK）**：在打包应用里用真实 `Tab` 从输入框进入首页各行、`↑↓` 移动、`↩` 打开；VoiceOver 读出一行（标题 · 状态 · 当前情况）；减少动态效果开启时分区出现没有变化（本来就没有动效）。`m2-a2` 只发送了真实鼠标点击，没有发送按键；键盘行为只有组件测试（jsdom）与夹具截图（Chromium）的证据。

**独立审核**：PASS WITH FIXES（[reviews/m2-a2/REVIEW.md](../reviews/m2-a2/REVIEW.md)）；`M2-L05` VERIFIED，`M2-R2-F01` 已修复并由实现负责人复核为 VERIFIED，`M2-R2-O01`（归档的子会话无处可见，属 A2-1 的规则）随 A2-1 审核关闭。见 [REVIEW_LEDGER.md](../REVIEW_LEDGER.md) 模块 2。

## 5. A2-3 收件箱

### 5.1 设计要求的验收（DESIGN §5、§11）

探针 `m2-a3`（7 步）在打包应用里对真实 Core 运行：会话以带人工闸门的工作流启动（只在探针构建里有的 `ProbeStartWithWorkflow`），Core 自己停在闸门；所有点击都是经窗口服务器的真实鼠标事件。

| 要求 | 自动化 | 探针（打包应用，`m2-a3`） | 证据 |
|---|---|---|---|
| Core 停在人工闸门、不发模型请求 | — | PASS：步骤 02 Start 后会话 `waiting_gate`，工作流摘要只有一个待确认的人工闸门 `apply-0007`；整个运行只有 1 次模型请求，时间在步骤 06 的真实点击之后 | `report.json`；该次运行的 `artifacts/fake-model.log`（只有一行，2026-11-27T12:28:05Z；运行目录在 `/tmp/lcx-ui-probe/` 下，未归档） |
| 徽标是单独的按钮 | PASS（`ModeSwitch.test.tsx`：单选组之后、名称、`aria-expanded`；没有等待项时不出现） | PASS：步骤 04 IDE 在前，Agents 分段徽标"1"，按钮的名称"Agents，1 项待处理：1 个待审批。打开收件箱"，不在单选组内，覆盖徽标，徽标中心点上的元素就是它 | 快照 `04-ide-badge` |
| 徽标打开收件箱，留在 IDE | PASS（`workspace-modes.spec.ts` @1440 / @560） | PASS：步骤 04→05 真实点击徽标（先一下激活窗口）；弹出层在徽标下 6px、在窗口内侧；`aria-expanded="true"`；IDE 分段仍是选中项 | 快照 `05-inbox-open` |
| 行写出闸门，就地"确认并继续" | PASS（`PulseInbox.test.tsx`） | PASS：唯一一行的可访问名称"Echo apply the session tags migration · 等待确认 · Apply migration 0007_session_tags"，按钮名称"确认并继续：Apply migration 0007_session_tags" | 同上；夹具截图 `inbox-*` |
| 确认由 Core 执行，并继续运行 | PASS（`workflow-gate.test.ts`、`PulseInbox.test.tsx`） | PASS：步骤 05→06 真实点击按钮；Core 的工作流摘要没有待确认的闸门，会话运行到 `completed`（假模型） | 快照 `06-inbox-approved` |
| 行离开，徽标消失，焦点不掉出列表 | 部分（行离开后焦点在其位置上的行、按钮消失后焦点留在行上都有组件测试；列表空了焦点移到底部入口只有探针证据） | PASS：行离开，收件箱写"没有需要你处理的事项"，徽标与其按钮消失；焦点落在底部"在 Agents 中查看全部"。事件记录：点按钮时 WebKit 把焦点从行上移走（macOS 上按钮被点不获得焦点），`useKeepRowFocus` 先把焦点放回行，行离开后再移到底部入口 | 同上；`report.json` 步骤 06 的 `events` |
| Escape 关闭，焦点交回 | PASS（`PulseInbox.test.tsx`） | PASS：步骤 07 Escape 关闭收件箱；徽标已消失，焦点落在当前模式的分段上 | — |
| 各处一致 | PASS（`useNeedsYou` 与侧栏"需要你"组同一组会话） | PASS：步骤 03 看板卡片在"需要你"列（`gate`）；步骤 07 回到 Agents，看板同一张卡片在"已结束"列，侧栏没有"需要你"组，首页没有"需要你"分区 | 快照 `03-board-gate`、`07-agents-after` |
| 窄窗 | PASS（`workspace-modes.spec.ts` @560；截图 `inbox-560-*`：弹出层贴窗口内侧，标题先截断，状态词与时间保留） | 未在 560 窗口执行 | 夹具截图 |
| 标题行不变形 | PASS（`responsive.spec.ts`、`titlebar-drag.spec.ts`：每个控件 28 高、同一中线、保留拖动区；初版紧凑命中区违反中线规则，提交前已改正） | 回归批次 `m1-r3` 16 / 16 | — |

### 5.2 Core 缺陷（本切片发现）：没有写 `equals` 的人工闸门不会停

CORE-F-GATE-EQ，详见 [IMPLEMENTATION.md](IMPLEMENTATION.md) §8.3。初版场景的闸门没写 `equals`，Core（`v0.1.4`）没有停，直接请求了模型并结束。场景改为写明 `"equals": true`（与默认含义相同），在 `v0.1.4` 上停在闸门。修复在 Core 分支 `fix/workflow-human-gate-equals`，未合入、未发版；Desktop 的钉住版本不变，应用里的行为仍取决于工作流是否写了 `equals`。

### 5.3 运行记录

探针包 `56f218c`（12:21Z，干净的工作树：A2-3 的代码已提交）。场景从 6 步增加到 7 步（看板一步）只改了场景脚本，与应用包无关。

| 时间（UTC） | 场景 | 结果 | 记录 |
|---|---|---|---|
| 12:22–12:26 | `m2-a3`（6 步）、`smoke`、`m1-s0`、`m1-s2`、`m1-s2r`、`m1-r3`、`m1-s3`、`m1-s4`、`m1-s5`、`m3-panel`、`m2-a1`、`m2-a2` | PASS，全部 160 步 | 回归的 11 份报告见 [运行记录](../verification/runs/README.md)；6 步的 `m2-a3` 被下一行取代，未归档 |
| 12:27 | `m2-a3`（7 步，加入看板） | PASS 7 / 7 | `2026-11-27T12-27-55Z-m2-a3`（5 张 WebKit 快照） |

快照里弹出层背后的文字清晰透出：WebKit 快照不画 `backdrop-filter`（[UI_PROBE.md](../verification/UI_PROBE.md)），真实窗口里是模糊的底色。窗口截图仍因执行进程没有屏幕录制权限而失败。

**MANUAL_UAT_REQUIRED（OWNER_CHECK）**：在打包应用里用键盘 `Tab` 到徽标、`↩` 打开收件箱、`↓` 移到行、`Tab` 到"确认并继续"、`Space` 确认；VoiceOver 读出徽标按钮的名称与"已展开"；减少动态效果开启时行直接离开、不淡出；在 560 宽窗口里打开收件箱。`m2-a3` 只发送了真实鼠标点击与一次合成的 `Escape`。

**独立审核**：INDEPENDENT_REVIEW_PASSED WITH FIXES（`M2A3IndependentReview`，[../reviews/m2-a3/REVIEW.md](../reviews/m2-a3/REVIEW.md)）。一项 P2、三项 P3 由审核者修复（`M2A3-IR-F01` 确认后又停在另一个闸门的行重新成为待处理项；`F02` 徽标关闭列表时交回焦点；`F03` 记录改正；`F04` 忽略探针构建生成的文件），实现负责人在本分支换回修复前的代码复现为红（3 failed / 7 passed）、复原后 10 / 10，记为 VERIFIED；五项观察的裁决见 [REVIEW_LEDGER.md](../REVIEW_LEDGER.md)。

## 6. A2-4 Inspector 主体与钉住

### 6.1 设计要求的验收（DESIGN §8、§11）

探针 `m2-a4`（6 步）在打包应用里对真实 Core `v0.1.4` 运行：两个会话都只创建、不启动（没有模型请求）。A 用 `CreateSessionWithRuntime(…, "worktree", "HEAD")` 建在自己的工作树里，B 在项目检出。图钉是经窗口服务器的真实鼠标点击（先在主体条标题上点一下激活窗口）；切换会话与其余点击是合成事件。

| 要求 | 自动化 | 探针（打包应用，`m2-a4`） | 证据 |
|---|---|---|---|
| 跟随时主体条安静地写出前台会话 | PASS（`Inspector.test.tsx`；`inspector-pin.spec.ts`） | PASS：步骤 03 A 在前，主体条"Alpha pinned worktree"，没有"已钉住"，图钉 `aria-pressed="false"`，图钉中心点上的元素就是它 | 快照 `03-pin-a` |
| 真实点击图钉钉住 | PASS（组件、Playwright） | PASS：步骤 03→04 两次真实点击都送达（`ok`，第二次时应用已是活动应用）；A 在前时主体条"已钉住"、标题是纯文字（没有链接） | `report.json` 步骤 04 的 `activate`、`click`、`pinnedOnA` |
| 钉住 A 后切到 B，Inspector 仍是 A（`RC-ENH-02`） | PASS（`useInspectorSubject.test.ts`；`inspector-pin.spec.ts`） | PASS：步骤 04 B 在前，主体条"已钉住Alpha pinned worktree"，标题按钮名称"打开 Alpha pinned worktree" | 快照 `04-pinned-b-in-front` |
| 钉住在别处时不显示前台输入框的设置 | PASS（`Inspector.test.tsx`） | PASS：步骤 04 运行分页没有模型选择与步数输入，有说明"面板钉在另一个会话上……" | 同上 |
| 面板里的命令在主体会话的检出里执行 | PASS（`useSessionMaintenanceActions.test.ts`：命令发给给定会话） | PASS：步骤 04 B 在前时在面板里执行 `touch m2a4-pinned-shell.txt`；Core 的 `SessionGitStatus(A)` 列出该文件（A 的工作树 `<run>/.project.lumencortex-worktrees/<A>`），项目检出的 `GitStatus` 没有；A 的 `tool.end` 事件出现在面板的活动列表（"shell · touch m2a4-pinned-shell.txt · exit 0"） | `report.json` 步骤 04 的 `inA`、`inProject`、`runtimeA`、`runtimeB`、`activity` |
| 钉住随项目的 Tab 保存，重启后保留 | PASS（`persistence.test.ts`；`inspector-pin.spec.ts` 重载） | PASS：步骤 05 存储 `lcx-workbench:v2:<项目>` 的 `agents.inspectorPin` 是 A；真实退出并重启（pid 96545 → 96633，1.9 s）；步骤 06 B 在前，主体条"已钉住Alpha pinned worktree"，图钉按下 | `report.json` 步骤 05–06、`restarts`；快照 `06-after-restart` |
| 链接把 A 带到前台；取消后跟随前台 | PASS（`Inspector.test.tsx`、`inspector-pin.spec.ts`） | PASS：步骤 06 点链接后 A 在前、标题变回纯文字；点图钉取消，切回 B 后主体条"Bravo in front"、没有"已钉住"，运行分页的模型与步数回来；存储的钉住为 "" | `report.json` 步骤 06 |
| 最窄 280px 不挤掉分页、标签与图钉 | PASS（`inspector-pin.spec.ts`，中英两种语言：分页不溢出、主体条不滚动、长标题截断、图钉不出界） | 未在打包应用里核对 | — |
| 浅色 / 深色、768 抽屉 | 原型截图 `inspector-*`（Chromium，夹具数据） | 探针快照为深色 1440 | [screenshots/README.md](screenshots/README.md) |

`AC-A-13`（钉住后再点别处主体保持不变）：**部分**。会话主体的钉住在打包应用里 PASS；"点工具调用的详情切换主体""返回"需要工具调用主体，随时间线切片实现。

### 6.2 运行记录

探针包 `bb868e7`（13:03Z）。构建标记为 `-dirty`：未提交的已跟踪改动只有本切片的文档（`DESIGN.md`、`screenshots/README.md`）与工作树里早已存在的 `frontend/dist/.keep` 删除，应用代码就是 `bb868e7`。

| 时间（UTC） | 场景 | 结果 | 记录 |
|---|---|---|---|
| 13:03 | `m2-a4`（6 步） | PASS 6 / 6 | `2026-11-27T13-03-42Z-m2-a4`（3 张 WebKit 快照） |
| 13:03–13:10 | `smoke`、`m1-s0`、`m1-s2`、`m1-s2r`、`m1-r3`、`m1-s3`、`m1-s4`、`m1-s5`、`m3-panel`、`m2-a1`、`m2-a2`、`m2-a3` | PASS，全部 161 步 | 12 份报告见 [运行记录](../verification/runs/README.md) |

`M2-L06`（从未运行的会话显示"可以审阅"，`2ae0207`）在本批运行之后提交，未重建探针包复核：它只决定一个标签是否出现，场景里没有对它的断言；红 / 绿见 [IMPLEMENTATION.md](IMPLEMENTATION.md) §9.4。

**MANUAL_UAT_REQUIRED（OWNER_CHECK）**：键盘 `Tab` 到图钉、`Space` 钉住与取消；VoiceOver 读出图钉的名称"钉住活动面板"与按下 / 未按下状态、链接的"打开 <标题>"；减少动态效果下主体条的底色切换没有过渡；在 768 窗口里钉住（Inspector 为抽屉）后切换会话再打开 Inspector；主体条在浅色主题下的强调色浅底是否足够区分（截图 `inspector-pinned-1440-light`）。`m2-a4` 只有图钉是真实鼠标点击。

**独立审核**：INDEPENDENT_REVIEW_PASSED WITH FIXES（`M2A4IndependentReview`，[../reviews/m2-a4/REVIEW.md](../reviews/m2-a4/REVIEW.md)）。两项 P3 由审核者修复（`M2A4-IR-F01` 读不了的钉住只丢掉这一项；`M2A4-IR-F02` 对话页"可以审阅"的回归测试），实现负责人在本分支换回旧代码复核为红、复原为绿，见 [../REVIEW_LEDGER.md](../REVIEW_LEDGER.md)。审核者没有运行打包应用探针；`F01` 之后的打包应用复核见 §7.2。

## 7. A2-5 交付清单

### 7.1 设计要求的验收（DESIGN §7、§11）

探针 `m2-a5`（7 步）在打包应用里对真实 Core `v0.1.4` 运行，没有模型请求：两个会话只创建、不启动；W 用 `CreateSessionWithRuntime(…, "worktree", "HEAD")` 建在自己的工作树里，L 在项目检出、只借它的终端经 Core 改项目检出。所有改动经 Core 的 `RunShell`。刷新、"应用到主工作区"与确认框里的"应用"都是经窗口服务器的真实鼠标点击（每次先在标题上按一下激活窗口）；打开会话与切到"变更"是合成事件。

| 要求 | 自动化 | 探针（打包应用，`m2-a5`） | 证据 |
|---|---|---|---|
| 每项结论只来自对应的 Core 回报 | PASS（`delivery-model.test.ts` 15 项：12 项实现自带，另 3 项是独立审核 `M2A5-IR-F01`/`F02`/`F03` 的回归） | PASS：步骤 02 Core 的 `InspectSessionWorktree` 回报 W 有 1 个未提交文件 `src/app.ts`、1 个未应用提交；步骤 03 清单"修改都已提交"未满足"1 个文件未提交"，来源"Core 工作树检查" | `report.json` 步骤 02–03 |
| 冲突写出另一方与范围（只比较未提交文件） | PASS（同上，"只保留与本会话有关的冲突并写出另一方"） | PASS：步骤 03"没有冲突"未满足"1 个文件在别的检出里也有未提交修改"，细节 `src/app.ts` · 本地，来源"Core 冲突检测" | 快照 `03-delivery-blocked` |
| 交接不能应用时写出第一个要处理的原因，按钮不可用 | PASS（模型：原因的先后；组件：被阻止时按钮不可用） | PASS：步骤 03"可以应用到主工作区"未满足，文字是 Core 的原因"Worktree 还有未提交更改，请先提交或还原。"，细节是提交的 7 位前缀 `e696c3d`，按钮 `disabled` | 同上 |
| 空成立说"不适用"，不说"满足" | PASS（模型） | PASS：步骤 03"必需的检查"不适用"没有必需的检查"、"没有剩余义务"不适用"还没有运行"；步骤 07 没有待应用的提交时"可以应用"不适用 | 快照 `03-…`、`07-…` |
| 清单不轮询；真实点击刷新后重读 Core，文件列表一并重读 | PASS（组件：同一会话重读时保留结论） | PASS：步骤 04 经 Core 清理两边后清单仍是上一次读到的"未满足"；真实点击刷新（名称"刷新交付清单"，点位上的元素就是它），步骤 05 三项满足、"1 个提交可以应用到 main"、按钮可用，下方文件列表为空 | `report.json` 步骤 04–05；快照 `05-delivery-ready` |
| 应用必须先确认；确认前 Core 没有应用 | PASS（组件） | PASS：步骤 05 真实点击按钮，步骤 06 确认框"应用这些提交？"打开，此时 Core 的交接计划仍有 1 个提交 | 快照 `06-delivery-confirm` |
| 应用经 Core 生效；该行变为不适用、按钮消失；结果写在该行 | PASS（组件：应用失败写在交接行、计划不变为未知；没有提交时没有按钮） | PASS：步骤 06 真实点击确认；步骤 07 Core 的交接计划为空，项目检出最新提交是"Deliver probe change"且干净；清单"满足 2 · 不适用 3"，该行"没有待应用的提交"、没有按钮，状态行"已应用：[main 15d93b0] …"；确认框已关闭 | `report.json` 步骤 07；快照 `07-delivery-applied` |
| 任何时候不出现"已验证 / Verified" | PASS（文案测试：`delivery*` 文案中没有） | PASS：步骤 03、07 在清单全文中检查 | 同上 |
| 原型截图：1440 深 / 浅（中英）、768 浅、560 深 | Chromium 夹具，[screenshots/README.md](screenshots/README.md)"交付清单" | 探针快照为深色 1440 | — |

`AC-R-05`（应用一个有冲突的 Worktree：显示交接计划与冲突；不可应用）：**部分**。会话"变更"视图里打包应用 PASS（`m2-a5/03`）；IDE 源代码管理视图里同一操作未核对（模块 3）。Core 对这个场景给出的不能应用的原因是"工作树还有未提交更改"，冲突本身不进交接计划的判断，清单分两行写出。

### 7.2 运行记录

探针包 `4482b49-dirty`（13:55Z）。未提交的已跟踪改动只有 A2-5 的文档与早已存在的 `frontend/dist/.keep` 删除，应用代码就是 `4482b49`。

| 时间（UTC） | 场景 | 结果 | 记录 |
|---|---|---|---|
| 13:55 | `m2-a5`（7 步） | PASS 7 / 7 | `2026-11-27T13-55-50Z-m2-a5`（4 张 WebKit 快照） |
| 13:56–14:01 | `smoke`、`m1-s0`、`m1-s2`、`m1-s2r`、`m1-r3`、`m1-s3`、`m1-s4`、`m1-s5`、`m3-panel`、`m2-a1`、`m2-a2`、`m2-a3`、`m2-a4` | PASS，全部 167 步 | 13 份报告见 [运行记录](../verification/runs/README.md) |
| 14:01–14:03 | `m2-a4`、`m1-s3`、`m1-s0`，探针包 `1ffa515-dirty`（`M2A4-IR-F01` 之后，应用代码即 `1ffa515`） | PASS 6 / 6、13 / 13、26 / 26 | 3 份报告 |

此前在开发中的探针包上 `m2-a5` 失败过两次，都已处理：一次是冲突一行的文案说"改了同样的文件"而 Core 只比较未提交文件（设计与文案改正，见 DESIGN §13）；一次是场景把文案中的全角"？"写成半角（场景改正）。

**MANUAL_UAT_REQUIRED（OWNER_CHECK）**：键盘 `Tab` 到每行的展开按钮与刷新、`Space` / `Enter` 展开；VoiceOver 读出每行的结论词与来源（结论不只靠颜色：图标形状与文字）；减少动态效果下展开没有过渡；560 窗口里清单换行后来源是否仍可读（截图 `delivery-560-dark`）；"已应用"状态行直接显示 Core 返回的 git 输出（多行），是否需要只留第一行由 Owner 看实际观感决定。

**独立审核**：PASS WITH FIXES（`M2A5IndependentReview`，[reviews/m2-a5/REVIEW.md](../reviews/m2-a5/REVIEW.md)）；`M2A5-IR-F01`、`F02`、`F03`（借用者的交接一行不适用、清单与源代码管理都不给"应用"）均已由实现负责人复核（[审核台账](../REVIEW_LEDGER.md)），审核关闭。打包应用 `m2-a5` 在 A2-6 之后的包（`bb8fc2c`）上重跑 7 / 7（§8.2）；`F03`（`b65e4b6`）在这个包之后，由组件测试覆盖，打包应用里没有构造借用者。

## 8. A2-6 会话页的状态词汇

### 8.1 设计要求的验收（DESIGN §6、§11）

探针 `m2-a6`（5 步）在打包应用里对真实 Core `v0.1.4` 运行，没有模型请求：会话以带人工闸门的工作流启动（`ProbeStartWithWorkflow`，同 `m2-a3`），Core 在第一次模型请求之前停在 `waiting_gate`。打开会话是对侧栏行的合成点击；Inspector 调到 280 宽是对它的拉手发出的合成 `Home` 按键。本场景没有真实输入。

| 要求 | 自动化 | 探针（打包应用，`m2-a6`） | 证据 |
|---|---|---|---|
| 标题的状态与侧栏行同一图标、同一词、同一色调 | PASS（`PhaseMark` 与 `PHASE_HINT` 是唯一实现；`session-phase.test.ts`"gives a tone only to the phases that need you"） | PASS：步骤 02 Core 状态 `waiting_gate`；标题与侧栏都是 `is-gate` 图标、"等待确认"、`hint-gate`、计算后的颜色 `rgb(242, 189, 92)` | `report.json` 步骤 02；快照 `02-gate-header` |
| 闸门按钮与收件箱同一条规则、同一个动作 | PASS（Playwright"a human gate offers Approve and continue …"；`ApprovalCard.test.tsx`：一个闸门时"Approve and continue"，两个待确认闸门时两张卡片都是"Approve"，`M2A6-V-F01`） | PASS：步骤 02 只有一个闸门，按钮"确认并继续" | 同上 |
| 任务状态的"未结束"词不与运行组同名 | — | PASS：步骤 02 标题的任务状态"未结案" | 同上 |
| 子 Agent 树写共用词汇，不写 Core 的原始字符串（`M2-L08`） | PASS（`SubagentTreePanel.test.tsx` 5 项，含每种状态的词与色调） | 未在打包应用里构造子会话 | — |
| 任务卡片：需要你的在前，图标与侧栏相同 | PASS（`execution-tasks.test.ts` 新增 3 项） | 未在打包应用里构造执行任务（需要模型提出委派） | 原型截图 `session-status-tasks-*` |
| 英文 Inspector 分页标签完整（`M2-L09`） | PASS（`inspector-pin.spec.ts`"at its narrowest"两种语言） | PASS：步骤 04（320）分页 41 / 41 / 60 / 57 / 36 px，步骤 05（280）35 / 35 / 54 / 51 / 30 px，都没有截断；标题区不滚动；关闭按钮在面板内 | `report.json` 步骤 04–05；快照 `04-inspector-320`、`05-inspector-280` |
| 选择器的值完整、说明先让（`M2-L10`） | PASS（`inspector-pin.spec.ts`"a picker in the Run pane …"） | PASS：步骤 04–05 权限的值"Workspace"完整，说明被截 | 同上 |
| 原型截图：1440 深 / 浅（中英）、560 深 | Chromium 夹具，[screenshots/README.md](screenshots/README.md)"会话页状态" | 探针快照为深色 1440 | — |

### 8.2 运行记录

探针包 `bb8fc2c-dirty`（14:45Z）。未提交的已跟踪改动只有本切片的文档、重截的原型图与早已存在的 `frontend/dist/.keep` 删除，应用代码就是 `bb8fc2c`。之后的 `b339da1`（`M2-L11`，侧栏一条 CSS）不在这个包里，由 Playwright 覆盖。

| 时间（UTC） | 场景 | 结果 | 记录 |
|---|---|---|---|
| 14:45 | `m2-a6`（5 步） | PASS 5 / 5 | `2026-11-27T14-45-40Z-m2-a6`（3 张 WebKit 网页快照：同一份报告里窗口截图三次都失败、`document.hasFocus()` 为假，所以它们证明 DOM 与计算值，不证明窗口层面的绘制；`M2A6-IR-O05`） |
| 14:45–14:51 | `smoke`、`m1-s0`、`m1-s2`、`m1-s2r`、`m1-r3`、`m1-s3`、`m1-s4`、`m1-s5`、`m3-panel`、`m2-a1`、`m2-a2`、`m2-a3`、`m2-a4`、`m2-a5` | PASS，全部 174 步 | 14 份报告见 [运行记录](../verification/runs/README.md) |

此前在开发中的探针包上 `m2-a6` 跑过两次（14:42Z、14:44Z），都通过；报告与快照在审核后补存（`2026-11-27T14-42-12Z-m2-a6`、`…T14-44-35Z-m2-a6`，`M2A6-IR-O06`）。第一次的快照 `02-gate-header.png` 里是"等待确认 · 进行中"与闸门按钮"确认"，随后改了文案（`f357216`）并给步骤 02 加上这两项断言；第二次的步骤 02 读到 `gateButton: "确认并继续"`、`resolution: "未结案"`。

**MANUAL_UAT_REQUIRED（OWNER_CHECK）**：VoiceOver 读标题的状态（图标是装饰，词是文字）；键盘在侧栏行上移动时"…"与时间的替换（`M2-L11`）在真实窗口里的观感；深色下任务卡片里闸门与失败两种色调的区分度（形状也不同）。

**独立审核**：INDEPENDENT_REVIEW_PASSED WITH FIXES（`M2A6Review2`，[reviews/m2-a6/REVIEW.md](../reviews/m2-a6/REVIEW.md)）：`M2-L08`–`M2-L11` 四项 VERIFIED；一项 P3 `M2A6-IR-F01` 已修复并由实现负责人复核，复核时发现的 `M2A6-V-F01`（P3）已修复、待另一位审核者复核；观察项的裁决见 [REVIEW_LEDGER.md](../REVIEW_LEDGER.md) A2-6。

## 9. A2-1b 全部会话的多选与批量操作

### 9.1 设计要求的验收（DESIGN §3.8、§11）

探针 `m2-a1b`（9 步）在打包应用里对真实 Core `v0.1.4` 运行：4 个会话经 Core 新建（未运行），第 5 个从输入框发出、由本进程运行（本地假模型的 `[slow]` 约 10 秒），所以批量开始时它仍在运行。选择、`⌘A`、`Esc`、固定、归档、撤销都是真实输入（`CGEvent` 经窗口服务器），每批输入先点击标题行的拖动区激活窗口。

| 要求 | 自动化 | 探针（打包应用，`m2-a1b`） | 证据 |
|---|---|---|---|
| 点击行的选择框选中且不打开会话；`⌘A` 选中当前文件夹全部可见行，且"编辑 › 全选"不再选中文字 | PASS（`useSessionsPage.test.tsx`、`sessions-selection.test.ts`） | PASS：步骤 03 真实点击 + 真实 `⌘A`：5 个框勾选、5 行着色、"已选 5 项"，`getSelection()` 为空，运行中的会话仍在运行 | `report.json` 步骤 03；快照 `03-sessions-batch-selected` |
| 批量条取代页顶栏，同高同位，选择列不移动标题 | PASS（`sessions-batch.spec.ts`） | PASS：步骤 03 批量条高 36 | 原型 `sessions-batch-*` |
| 固定保留选择，按钮变为"取消固定" | PASS | PASS：步骤 04 真实点击"固定"后 5 个仍选中，动作为"取消固定 / 归档 / 取消选择" | 步骤 04 |
| 点击批量条的按钮后 `Esc` 仍能取消选择，焦点回到行（§12.4 的缺陷） | PASS（"takes ⌘A and Esc when a press left the focus …"） | PASS：步骤 04 焦点在批量条；步骤 05 真实 `Esc` 后 0 个勾选、焦点在行"Echo one"。修复前的包：步骤 04 焦点在 `.mode-view`，FAIL | 步骤 04–05；红的运行见 §9.2 |
| 归档跳过本进程运行中的会话，提示条写明 | PASS（`sessions-batch.spec.ts` `AC-A-07`） | PASS：步骤 07 真实点击"归档"：Core 里 4 个 `ui.archived = true`、运行中的为 false；提示条"已归档 4 项，跳过 1 项运行中的会话"；全部 1、已归档 4；批量条退回页顶栏 | 步骤 07；快照 `07-sessions-batch-archived` |
| 撤销只恢复这一次改动的会话，且没有第二次撤销 | PASS | PASS：步骤 08 真实点击"撤销"：Core 里 4 个 `ui.archived = false`，运行中的未被改动；提示条"已恢复 4 项"，无撤销按钮；5 行回到全部 | 步骤 08；快照 `08-sessions-batch-undone` |
| 搜索框里 `⌘A` 是输入框自己的全选，不选会话 | PASS | PASS：步骤 09 真实点击搜索框 + 真实 `⌘A`：选区 0–4（"Echo"全部），没有批量条，焦点仍在输入框 | 步骤 09 |
| 提示条换页面仍在 | PASS（`sessions-batch.spec.ts`） | 未在打包应用里换页面 | — |
| 原型截图 1440 / 560 × 深浅、提示条 1440 × 深浅 | Chromium 夹具，[screenshots/README.md](screenshots/README.md) | WebKit 快照为深色 1440 | — |

`m2-a1` 的两步（03、08）数表头的列，选择列加入后改为只数数据列；全量 13 / 13。

### 9.2 运行记录

探针包 `9f43d04-dirty`：未提交的是 A2-1b 的全部改动。

| 时间（UTC） | 构建 | 场景 | 结果 | 记录 |
|---|---|---|---|---|
| 15:41 | 修复后 | `m2-a1b`（9 步） | PASS 9 / 9 | `2026-11-27T15-41-20Z-m2-a1b`（3 张 WebKit 快照） |
| 15:40 | 去掉列表容器与批量条的 `tabIndex` | `m2-a1b` | FAIL（预期的红）：步骤 04 `focus` 为 `mode-view` | `2026-11-27T15-40-32Z-m2-a1b-red` |
| 15:42 | 修复后 | `m2-a1`（13 步） | PASS 13 / 13 | `2026-11-27T15-42-15Z-m2-a1` |
| 17:44 | `c187351-dirty`：独立审核的 `F01`、`F02` 摘入后（应用代码即 `c187351`） | `m2-a1b`、`m2-a1`、`m2-a2` | PASS 9 / 9、13 / 13、8 / 8 | `2026-11-27T17-44-31Z-m2-a1b`、`…17-44-57Z-m2-a1`、`…17-45-26Z-m2-a2` |

开发中另有几次未存的运行：第一次 `⌘A` 在窗口激活前发出、批量条没有出现（场景缺陷，已改）；`m2-a1` 的一次失败是表头列数把选择列算了进去（场景缺陷，已改）。

**MANUAL_UAT_REQUIRED（OWNER_CHECK）**：触控板上 `⇧`-点击范围选择；VoiceOver 读每行的选择框（"选择 <标题>"）与提示条（只读结果，不读进度）；提示条在指针悬停时不消失。

**独立审核**：INDEPENDENT_REVIEW_PASSED WITH FIXES（`M2A1bReview`，[reviews/m2-a1b/REVIEW.md](../reviews/m2-a1b/REVIEW.md)）：一项 P2（`M2A1b-IR-F01`，批量中途换项目把旧项目的会话写进新项目的状态）、一项 P3（`F02`，全部被跳过的归档清空了选择）由审核者修复，实现负责人复核两项的红 / 绿均 **VERIFIED**；十项观察的裁决见 [REVIEW_LEDGER.md](../REVIEW_LEDGER.md) A2-1b。两项修复走的路径不在打包应用场景里，由 Vitest 证明。

## 10. A2-7 时间线视图与 Agent Hub

### 10.1 设计要求的验收（DESIGN §14.12）

探针 `m2-a7`（6 步）在打包应用里运行，**Core 是本地开发分支** `wt/core-req-02-host-file-read`（`b21049c` 系，`LC-D15`；报告里 `coreVersion (devel)`、`coreLocal: true`），不是钉住的 `v0.1.4`：时间线读的 `ListRuntimeEvents` / `GetRuntimeEventDetails` 与 Hub 命令只在这个 Core 上有。模型是本地假模型：`[tool]` 回一个 `read_file` 调用，`[slow] [tool]` 先用约 10 s 流出 40 段再调用工具。选工具行是真实点击（`CGEvent` 经窗口服务器，先点标题行拖动区激活窗口）；发送、切到"时间线"、"暂停""继续"是页面内的 DOM 点击，不是真实输入。

| 验收 | 要求 | 自动化 | 探针（打包应用，`m2-a7`） | 证据 |
|---|---|---|---|---|
| `AC-A-16` | 会话 Tab 的三个视图在页顶栏切换；每次切换是 Tab 历史的一步，后退回到上一个视图；不认识的视图显示对话 | PASS（`route-tabs.test.ts`、`workspace-route.test.ts`、`useWorkbenchRoute.test.tsx`；`TimelineView.test.tsx`） | 部分：步骤 02、05 从分段控件切到"时间线"（DOM 点击）；打包应用里没有按后退 | 步骤 02 |
| `AC-A-17` | 时间线按运行分组列出 Core 存下的事件；工具的开始与结束配成一行，带时长与结果词；问题按事件类型判断 | PASS（`timeline-model.test.ts` 12 项：开始与结束配成一行且结束到达时行的键不变、缺工具调用 ID 时按关联 ID 配对、没有开始的结束单列、两边都没有 ID 不配对、按 Core 游标排序、按类型不按错误文本判断问题、运行怎样结束看终止事件；`visual-tests/timeline.spec.ts`） | PASS：步骤 02 一个运行组"运行 · 11:24:43 · 已结束 · 192 毫秒"（本轮的 `session.start` 在组内），14 个事件；`read_file` 一行"第 1 步 · 3 毫秒 · 成功" | 步骤 02；快照 `02-timeline-run` |
| `AC-A-18` | 选中一行，详情读 Core 的事件详情：事实，以及来自对话记录、写明有界的参数与结果 | PASS（`TimelineView.test.tsx`"follows the keyboard with the detail and reads Core's event details for the row"；"写明有界"在独立审核 `M2A7-IR-F06` 之前界面并没有写，修复后由"says the arguments and result are Core's bounded copy from the transcript"覆盖） | PASS：步骤 03–04 真实点击工具行：类型"tool.start → tool.end"、运行、步骤 1、工具调用 ID 与 Core 的 `tool.end` 一致、可靠性"持久"；`contentStatus` 为 `bounded_transcript`，参数 `{"path": "README.md"}`，结果是该文件的内容；焦点留在列表 | 步骤 04；快照 `04-timeline-detail` |
| `AC-A-19` | 从时间线暂停 / 继续一个运行中的 Agent：Core 在下一个边界停下，暂停期间不发模型请求，继续后运行完成；Hub 命令带视图的修订号，过期时重读、未记录结果时不重发 | PASS（`TimelineView.test.tsx` 中由旧 `AgentHubPanel.test.tsx` 迁入的 12 项：修订号、过期重读、未记录不重发、引导排队到送达、交接、Worker 消息） | PASS：步骤 05 运行中按"暂停"：Hub 报 `paused`、边界 `AfterModelCall` 第 1 步；详情的状态词为"已暂停"、出现可用的"继续"，列表有"已暂停"一行；此后再等 2.5 s，仍为 `paused`、运行仍在，`llm.request` 数保持 1（按下前 1、停下时 1、等后 1）。步骤 06 按"继续"：Core 调用工具、发出第 2 步请求，状态 `completed`，列表有"已继续"与成功的 `read_file` | 步骤 05–06；快照 `05-timeline-paused`、`06-timeline-resumed` |
| `AC-A-20` | 布局按视图自身宽度：宽三栏、中两栏（Agent 树收进工具条菜单）、窄一栏（详情覆盖列表，`Esc` 返回）；`↑` / `↓` 在列表里移动并带动详情 | PASS（`TimelineView.test.tsx` 布局 3 项与键盘项；`timeline.spec.ts`） | 只验证宽三栏（窗口 1440）；中、窄两档与真实 `↑` / `↓` / `Esc` 未在打包应用里做 | 原型 1440 / 1024 / 768 / 560 × 深浅（Chromium 夹具，[screenshots/README.md](screenshots/README.md)） |

`AC-A-13`（工具调用为 Inspector 主体、"返回"）不随本切片变化：工具调用的详情在时间线视图自己的详情栏，不是 Inspector 主体，仍为**部分**。

### 10.2 运行记录

全部运行在 [../verification/runs/](../verification/runs/)。探针包都是 `scripts/with-local-core.sh scripts/build-probe-macos.sh` 用上面的本地 Core 构建，自检通过；macOS 27.0.1。

| 时间（UTC） | 探针包 | 场景 | 结果 | 记录 |
|---|---|---|---|---|
| 03:04–03:06 | `6f6a0f0-dirty`，03:03Z（应用代码即 `b97aebc`） | `m2-a7`、`smoke`、`m1-s0`、`m1-r3`、`m1-s3` | 6 / 6、5 / 5、26 / 26、16 / 16；`m1-s3` 步骤 02 只数到 2 个 Tab（FAIL） | `2026-11-28T03-04-38Z-m2-a7` 等；`…03-06-18Z-m1-s3` |
| 03:06 | 同上 | `m1-s3` 重跑 | 步骤 02 通过，步骤 05 FAIL：断言 I3-E1 之前的"缺少 CORE-REQ-02" | `…03-06-43Z-m1-s3` |
| 03:09–03:10 | 同上，场景改后（`224cd1e` 的 `m1-s3` 部分） | `m1-s3` × 2 | 13 / 13、13 / 13 | `…03-09-37Z-m1-s3`、`…03-10-06Z-m1-s3` |
| 03:10–03:16 | 同上 | `m1-s2`、`m1-s2r`、`m1-s4`、`m1-s5`、`m2-a1`、`m2-a1b`、`m2-a2`–`m2-a6`、`m3-panel`、`m3-tether`、`m3-editor`、`m3-editor-memory` | 除 `m1-s4` 外全部通过（8 / 8、24 / 24、5 / 5、13 / 13、9 / 9、8 / 8、7 / 7、6 / 6、7 / 7、5 / 5、14 / 14、10 / 10、15 / 15、5 / 5）；`m1-s4`（22 步）前 16 步通过，步骤 17 FAIL、其后未执行 | `…03-10-42Z-m1-s2` 至 `…03-16-09Z-m3-editor-memory`，含 `…03-11-16Z-m1-s4` |
| 03:17 | 同上 | `m1-s4` × 2 | 都同上：等对话变长 6 s 超时，失败快照里回复已完整、"本轮已结束" | `…03-17-07Z-m1-s4`（含失败快照）、`…03-17-44Z-m1-s4` |
| 03:22–03:23 | 同上，场景改后（`224cd1e` 的 `m1-s4` 部分） | `m1-s4` × 2 | 22 / 22、22 / 22（步骤 17 对话增长 616 个字符） | `…03-22-16Z-m1-s4`、`…03-23-01Z-m1-s4` |
| 03:24–03:26 | `5389396-dirty`，03:23Z（应用代码即 `4f4ebe8`，场景即 `224cd1e`） | `m2-a7`、`m1-s3`、`m1-s4` | 6 / 6、13 / 13、22 / 22；组名读出"运行 · 11:24:43 · 已结束 · 192 毫秒" | `…03-24-38Z-m2-a7`（4 张 WebKit 快照）、`…03-25-03Z-m1-s3`、`…03-25-31Z-m1-s4` |

开发中另有未存的运行：`m2-a7` 第一次运行暴露存下的事件没有内容字段、`session.start` 自成一组、继续后 `window.overflow`（[IMPLEMENTATION.md](IMPLEMENTATION.md) §13.4）；两个诊断场景（`m1-s3` 步骤 02 的 Tab 计数时序、`m1-s4` 运行中主区的字数采样）。

**MANUAL_UAT_REQUIRED（OWNER_CHECK）**：VoiceOver 读运行组名（"运行 · 时间 · 已结束 · 时长"）与行；真实键盘在列表里 `↑` / `↓` 与窄窗口的 `Esc` 返回；1024 与 768 宽下 Agent 树菜单与详情覆盖；真实鼠标按"暂停""继续"与分段控件后的后退。

**独立审核**：INDEPENDENT_REVIEW_PASSED WITH FIXES（`M2A7Review`，[../reviews/m2-a7/REVIEW.md](../reviews/m2-a7/REVIEW.md)）：两项 P2、六项 P3 由审核者修复并快进并入；裁决见 [../REVIEW_LEDGER.md](../REVIEW_LEDGER.md) A2-7。

## 11. A2-8 Notebook 视图

### 11.1 设计要求的验收（DESIGN §15.7）

探针 `m2-a8`（8 步）在打包应用里运行，**Core 是本地开发分支** `wt/core-req-02-host-file-read`（`6180347`，`b21049c` 系，`LC-D15`；报告里 `coreVersion (devel)`、`coreLocal: true`），不是钉住的 `v0.1.4`。场景的 `setup` 给应用加 `LCX_EVAL_ENABLED=1`（报告写明）；Python 是宿主 `PATH` 上的 `Python 3.11.9`，由 Core 自己解析。模型是本地假模型，不发真实模型请求。

| 验收 | 要求 | 自动化 | 探针（打包应用，`m2-a8`） | 证据 |
|---|---|---|---|---|
| `AC-A-21` | 执行关闭时没有 Notebook 段与命令，停在 Notebook 的 Tab 显示对话、位置不变；开启时有第四段与命令，切换是 Tab 历史的一步 | PASS（`route-tabs.test.ts`"keeps a tab left on the Notebook on the Notebook…"；`notebook-view.spec.ts` 关闭时无段无命令、命令面板进入后 `⌘[` 回到对话） | **部分**：开启时页顶栏四段"对话、变更、时间线、Notebook"（步骤 02，`GetEvalConfig.enabled: true`）；真实 `⌘[` / `⌘]` 在对话与 Notebook 之间往返（步骤 04–06）。关闭的宿主与命令面板入口只有自动化 | `…11-08-36Z-m2-a8` 步骤 02、05、06 |
| `AC-A-22` | 在视图里新建、加代码格并运行：Core 的真实内核执行，文档存下文本、语言、状态、输出；内核行与资源检查随运行；序号是位置 | PASS（`ExecutionNotebookWorkspace.test.tsx` 既有的运行与版本项、"numbers cells by position…"；`ResourceInspector.test.tsx`"re-reads Core when the refresh key changes…"） | **PASS**：在显示中的对话框建 Python Notebook，加格，运行 `print(6 * 7)`；Core 的单元格 `language python`、`status ok`、输出流 `42\n`；Core 列出活着的 Python 内核（`IDLE`，第 1 代）；资源检查不离开视图即列出"python · IDLE · 1"、最近 Cell 用量与受控进程 `#… eval running`（步骤 03） | 同上 步骤 03；截图 `03-notebook-run-1440.png` |
| `AC-A-23` | 键盘离开不写入、回来文本与"未保存"都在；失焦后 Core 接受、版本 +1；卸载后才完成的保存不复活旧文本 | PASS（"keeps unsaved text across a view switch without writing it"；"does not bring back text whose save landed after the view closed"，去掉修复即失败；`notebook-view.spec.ts` `⌘[` 离开不写入、鼠标离开保存后版本 +1、命令面板离开经失焦保存） | **PASS**：输入第二行不保存，焦点在格内，真实 `⌘[` → 对话，Core 版本仍 4、文本不变（步骤 04–05）；真实 `⌘]` → Notebook，文本与"未保存"都在，输出 `42` 还在（步骤 06）；真实鼠标点格内、再点"对话"段 → Core 版本 5、文本为新文本，再回 Notebook 无"未保存"（步骤 07–08）。"卸载后才完成的保存"只有自动化 | 同上 步骤 04–08；截图 `06-notebook-restored-1440.png` |

`AC-A-16`（会话 Tab 的视图与 Tab 历史）不随本切片变化：Notebook 是第四个视图，往返由 `AC-A-21` 记录。

### 11.2 运行记录

全部运行在 [../verification/runs/](../verification/runs/)。探针包都是 `LCX_CORE_SOURCE=<Core 工作树绝对路径> scripts/with-local-core.sh scripts/build-probe-macos.sh` 用上面的本地 Core 构建，自检通过；macOS 27.0.1。包上的 `-dirty` 来自本切片未提交的改动与构建自己删除的 `frontend/dist/.keep`。

| 时间（UTC） | 探针包 | 场景 | 结果 | 记录 |
|---|---|---|---|---|
| 10:51–10:56 | `32c2fc6-dirty`，10:50Z | `m2-a8` × 4 | 失败，都是探针问题（[IMPLEMENTATION.md](IMPLEMENTATION.md) §14.4"探针自身"一行）：取到隐藏对话框的输入框；Notebook 以 JavaScript 建立；合成 `blur` 不保存 | 未存 |
| 10:57 | 同上 | `m2-a8` | 8 / 8；截图 `03` 暴露资源检查不随运行（"此会话尚无 Kernel"）与受控进程无样式 | `2026-11-28T10-57-27Z-m2-a8` |
| 11:02 | `32c2fc6-dirty`，11:01Z（资源检查修复后） | `m2-a8`（步骤 03 加资源检查断言） | 8 / 8 | `2026-11-28T11-02-13Z-m2-a8` |
| 11:08–11:11 | `32c2fc6-dirty`，11:07Z（再加序号修复；应用代码即 `373a0f3`，除 [IMPLEMENTATION.md](IMPLEMENTATION.md) §14.4 末行的 `execution-capability.ts` 修复，打包应用到不了那条路径） | `m2-a8`、`m2-a7`、`m2-a5`、`m1-s0`、`m1-s3`、`smoke` | 8 / 8、6 / 6、7 / 7、26 / 26、13 / 13、5 / 5 | `2026-11-28T11-08-36Z-m2-a8`（2 张 WebKit 快照）、`…11-08-52Z-m2-a7`、`…11-09-19Z-m2-a5`、`…11-09-39Z-m1-s0`、`…11-10-22Z-m1-s3`、`…11-10-55Z-smoke` |
| 13:29 | `e1f2fc3-dirty`，13:28Z（独立审核的修复拣选之后；脏标记只是 `frontend/dist/.keep`） | `m2-a8` | 8 / 8 | `2026-11-28T13-29-48Z-m2-a8`（2 张 WebKit 快照） |

窗口截图（`screencapture`）在这些运行里都失败，截图是 WKWebView 自己的渲染（[../verification/runs/README.md](../verification/runs/README.md)）。

**MANUAL_UAT_REQUIRED（OWNER_CHECK）**：在自己的机器上用 `LCX_EVAL_ENABLED=1` 打开应用，确认 Notebook 段出现、运行一个格；中文输入法在单元格里组字（`⌘Enter` 运行与组字的冲突）；VoiceOver 读单元格（"单元格 n"、状态、"未保存"、执行序）；560 宽的观感；不设 `LCX_EVAL_ENABLED` 时没有 Notebook 段。

**独立审核**：INDEPENDENT_REVIEW_PASSED WITH FIXES（`M2A8Review`，[../reviews/m2-a8/REVIEW.md](../reviews/m2-a8/REVIEW.md)）：两项 P2（`M2A8-IR-F01` 保存晚于回来时屏上草稿不结算；`F02` 停在 Notebook 而执行关闭时对话没有 Inspector、权限恢复改写位置）、两项 P3（`F03` 宿主答空时的无处理拒绝；`F04` 命令面板离开会保存）由审核者修复并拣选进本分支；审核未重跑的打包探针由实现负责人补跑（上表 13:29）；裁决见 [../REVIEW_LEDGER.md](../REVIEW_LEDGER.md) A2-8。
