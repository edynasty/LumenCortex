# A2-2（输入优先首页）— 独立审核报告

> 审核者：`M2A2IndependentReview`（没有参与 A2-2 的实现）。
> 运行时报告的模型：`local/combo/deepseek-v4.1-flash`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-m2a2`，分支 `review/desktop-2.0-m2-a2`，起始 `a325826`（`feat/desktop-2.0-workbench` 的复制）。
> 本报告所在的提交是本分支 HEAD；两个修复提交 `92ae368`（行布局）与 `ce88477`（截图重生成）排在它之前。

## 1. 范围

被审核的区间是 `5665869..a325826`，即代码提交 `7b44e3a` 与记录提交 `a325826`：

- `frontend/src/components/home/{HomeSections.tsx,home.css,HomeSections.test.tsx}`（新）
- `frontend/src/components/sessions/{SessionBriefRow.tsx,brief-row.css}`（新）、`sessions-model.ts`（`listedAtTop`、`homeSections`、`HOME_*_ROWS`）、`sessions-model.test.ts`
- `frontend/src/app/{presentation-model.ts,presentation-model.test.ts,WorkspaceView.tsx,WorkspaceRouteContent.tsx,ConversationView.tsx}`
- `frontend/src/components/composer/{NewTaskComposer.tsx,new-task-composer.css}`、`components/sidebar/{Sidebar.tsx,ThreadRow.tsx,ThreadsSidebar.tsx}`、`components/app-shell/shell.css`、`lib/i18n/app-copy.ts`
- 视觉桩 `frontend/src/visual-main.tsx`（`?sessions=none`）、`frontend/src/visual/app-stub.ts`、`frontend/design-lab/home-screens.lab.ts`
- 探针 `scripts/ui-probe/scenarios/m2-a2/`（8 步）
- 记录：`docs/desktop-2.0/module-2-agents/{DESIGN.md §4/§13, IMPLEMENTATION.md §7, ACCEPTANCE.md §4}`、`screenshots/README.md`、`verification/runs/2026-11-27T08-0*`、`IMPLEMENTATION_ROADMAP.md` P3、`FEATURE_TRACEABILITY_MATRIX.md` §7.1

对照的契约：[DESIGN.md](../../module-2-agents/DESIGN.md) §2–§4、§9、§11、§13；[IMPLEMENTATION.md](../../module-2-agents/IMPLEMENTATION.md) §7；[ACCEPTANCE.md](../../module-2-agents/ACCEPTANCE.md) §4；`AGENTS.md`（前端强制规则、宽度 1440 / 1180 / 820 / 560）、`docs/frontend-development-standard.md`；[REVIEW_LEDGER.md](../REVIEW_LEDGER.md) 的严重度定义。

没有修改：Core（`go.mod` 的 `v0.1.4` 未动）、主实现工作树 `wt/desktop-2.0-workbench`、A2-1 审核工作树 `wt/desktop-2.0-review-m2a1`、其它工作树、`REVIEW_LEDGER.md`、除本报告与两个修复提交内的截图外的任何文档。没有推送、合并、打标签、rebase。`sessions-model.ts` 归 A2-1 审核者，本审核没有改它（见 §5 观察项 O01）。

**结论：PASS WITH FIXES。** 一个 P2 缺陷已复现、修复并给出红 / 绿（`92ae368`）；`M2-L05` 独立复核为成立；其余契约项与记录经核对无误，包含两处观察项（P3，未修，理由见 §5）。

## 2. `M2-L05` 的独立复核：成立

陈述（ACCEPTANCE §4.2、IMPLEMENTATION §7.2）：`buildSidebarGroups` 原先一律跳过子会话，停在闸门上的子智能体因此既不在侧栏，也不进 Focus Pulse；修复改用 `listedAtTop`，这类子会话带"在 <父会话>"进入"需要你"。

复核方法（不依赖实现者的自述）：

1. `git checkout 5665869 -- frontend/src/app/presentation-model.ts`，让新的 `presentation-model.test.ts` 在旧实现上跑：**1 failed / 1 passed**（`expected [["attention",[...]],…] received [["running",["parent"]]]`）。
2. 另写一个只打印旧实现输出的临时用例（用完删除），旧树在同一输入上得到 **`[["running",["parent"]]]`**——与 ACCEPTANCE §4.2 写的"只得到 `running: [parent]`"逐字一致。
3. `git checkout HEAD -- …` 复原后同一用例 **2 / 2 通过**（绿）。
4. 顺带核对：`HomeSections.test.tsx` 的第一条用例把首页"需要你"的行与 `buildSidebarGroups` 的 `attention` 组按集合比较，所以侧栏与首页的数字此后不可能各自漂移；`WorkspaceChrome.tsx:117,146,158` 确认 Focus Pulse 与活动栏计数都取自该组的 `sessions.length`。

结论：**M2-L05 成立，修复有效**，且未发现"双重列出"：一个临时不变式用例（子会话 × 父会话 × 归档 × 孤儿 × 置顶 × 未知状态，12 个会话）在 HEAD 上得到 `duplicatedInSidebar: []`、`pulseTotal = sidebarAttention = homeCount = folderAttention = 4`、`archivedGroup = folderCounts.archived = 2`。

## 3. 发现

| ID | 严重度 | 触发 | 影响 | 复现 | 根因 | 修复提交 | 红 / 绿 | 状态 |
|---|---|---|---|---|---|---|---|---|
| M2-R2-F01 | P2 | 首页一行里标题需要超过行宽 60%，而"当前情况"为空或很短（真实会议话标题很容易到 400–500px：1440 下 664px 的行，60% 是 398px） | DESIGN §4 明写"标题优先，'当前情况'先截断"，`brief-row.css` 的注释也这么写，但实际相反：标题被截，而装"状态词 + 当前情况"的包裹层还留着整块空闲。1440 实测：无当前情况的 440px 标题被截到 398px（丢字）；带原因的同一标题丢掉 189px 文字，同一行里包裹层还有 120px 空着 | 见下 | `.brief-row-title` 有 `max-width: 60%`，而 `.brief-row-detail`（`flex: 1 1 0`）在标题封顶后吃掉全部余量；标题只在到达 60% 时才收缩，标题与情况不共享同一条伸缩规则 | `92ae368` | 红：去掉修复后 `visual-tests/home.spec.ts` 的 2 条 @1440 用例失败（`Expected 0, Received 146` / `Received 157`）；绿：修复后 5 / 5 通过 | **FIXED**（待另一名审核者复核） |

### 3.1 M2-R2-F01 的细节

**测量（修复前，Chromium，1440×900，行宽 664px）**

| 行的内容 | 标题可用 | 标题实得 | 标题被截 | 包裹层实得 | 包裹层内容宽 | 包裹层空闲 |
|---|---|---|---|---|---|---|
| 长标题，无当前情况 | 578 | 389 | **189** | 180 | 60 | **120** |
| 短标题 + 长原因 | 94 | 94 | 0 | 474 | 468 | 6 |

第二行是设计想要的样子（原因截断）；第一行不是：标题明明可以直接拿到 475px（整行扣掉图标、状态词、时间与间隙），却被 60% 封顶截断。

**修复（`92ae368`）**

- `SessionBriefRow.tsx`：把 `状态词` 与 `当前情况` 从包裹层里取出，直接作为行的子元素（DOM 上少一层）。
- `brief-row.css`：去掉 `.brief-row-title` 的 `max-width: 60%`；`.brief-row-status` 与 `.brief-row-time` 保持 `flex: none`；`.brief-row-situation` 改为 `flex: 1 1 0`，即"当前情况"先让位。整体仍是单行 36px，不换行、不横向滚动。

**修复后的实测（同一夹具，行宽 664 / 536）**

| 行 | 1440 标题被截 | 1440 情况被截 | 560 标题被截 | 560 情况被截 | 状态词 / 时间 |
|---|---|---|---|---|---|
| 长标题，无情况 | 0 | — | 94（行宽 536，标题需 474） | — | 完整 |
| 长标题 + 长原因 | 0 | 743 | 67 | 805 | 完整 |
| 短标题 + 长原因 | 0 | 439 | 0 | 567 | 完整 |
| 最短列（404px，侧栏与检查器都最宽） | 标题 324，全部部件都在行内 | — | — | — | 时间按设计隐藏 |

**回归测试**：新增 `frontend/visual-tests/home.spec.ts`（5 条，Playwright / Chromium）。它把 Core 报的会话换成三种形状（长标题无情况、长标题 + 长原因、短标题无情况），因为夹具自带的标题短到两种规则都放得下——这正是这条缺陷逃过夹具截图与探针的原因。断言：标题不被行的某个比例截断（不许被封顶）、"当前情况"先截断、状态词与时间永远完整且不越出行、行永远是一行 36px 且不横向滚动。

红：把两个生产文件还原成 `7b44e3a` 的版本（`git show 7b44e3a:… > …`），2 条 @1440 用例失败。绿：修复后 5 / 5。

**附带处理**：修复改变了 7 张首页截图的像素（行内容），用同一条 lab 命令与同一份夹具重新生成，作为 `ce88477` 提交；`home-empty-*` 与其它截图未重生成（逐字节未受影响，实测只有含行的 7 张有差异）。

## 4. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 为什么不修 / 建议 |
|---|---|---|---|
| M2-R2-O01 | P3（归 A2-1） | `listedAtTop` 的子会话规则在"归档"之前判定：**归档且不需要你的子会话在任何文件夹、任何侧栏分组里都不出现**。实测 `sessionEntries` 里一个"归档 + completed + 子会话"的条目：`visibleEntries(…,"archived")` 为空、`folderCounts.archived` 为 0、六个文件夹的 `inFolder` 全为 false、`buildSidebarGroups` 没有 `archived` 组；命令面板的会话行也取自 `groups`，所以界面上无法到达它。与 DESIGN §2"归档的会话……只在『已归档』文件夹里出现"不符。A2-2 把这个规则接进侧栏后，影响面从"全部会话"扩到"侧栏也看不到" | `sessions-model.ts` 归 A2-1 审核者（`wt/desktop-2.0-review-m2a1`），并行审核期间不改同一文件。已带复现与最小改法直接发给 `M2A1IndependentReview`。最小改法：`inFolder` 先判 `archived`（`if (entry.archived) return folder === "archived";`），`buildSidebarGroups` 改为 `if (!ui.archived && !listedAtTop(ui.parentSessionId, folder)) continue;` |
| M2-R2-O02 | P3 | 首页"继续"分区取的是实时窗口（最近 100 个）里"全部"的前 4 项；子会话不进"全部"，所以一个只有"父会话 + 子会话"的项目里，窗口被大量子会话占满时，"继续"可能少于 4 行。探针场景里父会话总是最近活动，故未暴露 | 设计 §4 明确要求首页与侧栏同一份数据（不另读 `ListSessions`），窗口 100 对 4 行的展示绰绰有余；真正出现需要先有 100 个以上、且子会话占多数的工作区。记录，不修 |
| M2-R2-O03 | — | 记录与实现一致，没有夸大：IMPLEMENTATION §7.3 的自述（117 文件 / 854 项、205 项 Playwright）在本工作树上实测相同（`npx vitest run` 117 / 854；Playwright 在自有端口上 205 → 加本审核的 5 条为 210）；打包应用探针 `m2-a2` 与 `smoke` 在本审核自建的探针包（`a325826`）上 8 / 8、5 / 5，与归档的 `2026-11-27T08-02-11Z` / `08-03-06Z` 数字一致。归档报告里的 `steps[].ok` 全为 true，`result: pass` | 不是缺陷 |

## 5. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 类型 | `cd frontend && npx tsc --noEmit -p tsconfig.json` | 通过（修复前后各一次，0 错误） |
| 单元 / 组件 | `cd frontend && npx vitest run` | **117 文件 / 854 项通过**（修复后；修复前同） |
| Playwright（自有源码，隔离端口 34177） | 临时 `playwright.review.config.ts`（导入基础配置，`webServer` 换成 `npx vite --port 34177 --strictPort`），`npx playwright test -c playwright.review.config.ts` | **210 通过 / 0 失败**（205 项既有 + 本审核新增 5 项；3.8 分钟）。34115 上跑的是主实现工作树，未使用 |
| 新增回归 | `npx playwright test -c playwright.review.config.ts visual-tests/home.spec.ts` | 红：在 `7b44e3a` 的行实现上 2 failed / 3 passed；绿：5 / 5 |
| `M2-L05` 红 | `git checkout 5665869 -- frontend/src/app/presentation-model.ts` 后 `npx vitest run src/app/presentation-model.test.ts` | 1 failed / 1 passed；另打印旧实现输出 `[["running",["parent"]]]`；复原后 2 / 2 绿 |
| 打包应用探头（本工作树自建） | `scripts/build-probe-macos.sh` → `build/probe/LumenCortex Desktop Probe.app`（`92ae368`） | 编译、签名、包内自检通过 |
| 探针 `m2-a2` | `flock /tmp/lcx-ui-probe.lock node scripts/ui-probe/run.mjs --scenario scripts/ui-probe/scenarios/m2-a2` | **8 / 8 通过**（`/tmp/lcx-ui-probe/2026-11-27T11-20-50-608Z`）；`04-home` 的 `needsYou` = 侧栏 = 活动栏 1、`resume` 三项、`rowHeights` 四个 36；`08-narrow` 列宽 536、四个时间可见、无横向溢出 |
| 探针 `smoke` | 同上，`--scenario scripts/ui-probe/scenarios/smoke` | **5 / 5 通过**（`…11-21-17-395Z`） |
| 首页几何（临时用例，用完删除） | 各宽度测量 | 1440 / 1180 / 820 列宽 664 / 664 / 688；560 列宽 536；行高全部 36；无横向滚动；最短列 404px（1240 窗口、侧栏 380 + 检查器 336）时时间按设计隐藏、标题与状态词仍在行内 |
| 组件级核对（临时用例，用完删除） | 分类 / 计数不变式 | `pulseTotal = sidebarAttention = homeCount = folderAttention`；侧栏无重复 id；孤儿子会话带不带父名正确；状态词颜色仍由 `hint-*` 决定（失败红 / 等待确认琥珀 / 运行中强调 / 结束灰） |
| 截图重生成 | `npx playwright test -c playwright.lab.config.ts design-lab/home-screens.lab.ts`（自有端口 34178） | 9 / 9；只有含行的 7 张像素变化，其余逐字节不变 |

## 6. 限制（本审核未能证明的）

- **VoiceOver / 真实键盘**：`home.spec.ts` 与探针都没有发送真实按键；焦点顺序（`Tab` 从输入框进入"全部 →"与各行）、`↑↓` / `Home` / `End` 只有 jsdom 组件测试（`HomeSections.test.tsx`）与 Chromium 夹具截图的证据。ACCEPTANCE §4.3 已把这条列为 OWNER_CHECK，本次没有推翻。
- **减少动态效果**：首页分区本来没有入场动效（DESIGN §9），只核对到 `.home-section-all` 的悬停过渡，没有在该设置下逐帧测量。
- **输入法**：没有用真实输入法验证组字期间的键盘行为（与 `S4-IR-O02` 同类风险，未在本切片引入新路径）。
- **探针的真实输入**：`m2-a2/05–06` 的点击是 `native`（真实 CGEvent），但步骤 06 的窗口在 `document.hasFocus() === false` 下运行；真实活动窗口下的首点行为未单独验证（与已归档运行的条件相同）。
- **Core 侧**：本审核没有构造真实的"子 Agent 停在闸门"会话（需要 Core 的多智能体配置），`M2-L05` 的行为由纯函数与组件测试证明，探针只用四个平级会话。ACCEPTANCE 把闸门场景排在 A2-3，与本审核的结论不冲突。

## 7. 提交

| 提交 | 内容 |
|---|---|
| `92ae368` | 修复 `M2-R2-F01`：行布局（`SessionBriefRow.tsx`、`brief-row.css`）+ 新回归 `frontend/visual-tests/home.spec.ts`（5 条，红 / 绿见 §3） |
| `ce88477` | 同一条 lab 命令重生成的 7 张首页截图（`home-{1440,768,560}-{dark,light}`、`home-focus-1440-dark`） |
| 本报告 | 本分支 HEAD |
