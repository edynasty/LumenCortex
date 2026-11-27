# A2-1b（全部会话的多选与批量操作）— 独立审核报告

> 审核者：`M2A1bReview`（没有参与 A2-1b 与 `M2A1-IR-O05` 的实现）。
> 运行时报告的模型：`combo/deepseek-v4.1-flash`（会话记录头为 `local/combo/deepseek-v4.1-flash`；本次运行不接受图像输入，所有观感结论都是测量值）。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-m2a1b`，分支 `review/desktop-2.0-m2-a1b`，起始 `cb753da`。
> 两个修复提交 `779e6e8fd1`（`M2A1b-IR-F01`）与 `63733c01fe`（`M2A1b-IR-F02`）排在本报告之前。

## 1. 范围

被审核的区间是 `9f43d04..cb753da` 的五个提交：

- `c322b10` feat(sessions): All Sessions multi-select, batch pin/archive and an app notice with Undo（21 个文件）
- `4c66425` test(probe): m2-a1b 打包应用场景（9 步）+ `m2-a1/03`、`m2-a1/08` 只数数据列
- `cd6c6b1` fix(sessions): `M2A1-IR-O05`，读取失败时页顶栏区分有无上次结果
- `816febe` docs(agents): 设计 §3.7 / §3.8 / §13、实现 §1 / §12、验收 §9、矩阵、追踪矩阵、路线图、截图与运行记录、审核台账 `M2A1-IR-O05` / `M2-L12`
- `cb753da` test(probe): `m1-s4` 步骤 10–11 记录真实 `Return`（`M2-L12` 诊断）

改动（代码与文档，只列审核实际读过的）：

- 规则：`frontend/src/components/sessions/sessions-selection.ts`（新，纯函数）
- 页面状态与键：`useSessionsBatch.ts`（新）、`SessionsBatchBar.tsx`（新）、`SessionsList.tsx`、`useSessionsPage.tsx`、`sessions.css`
- 应用级提示条与撤销：`frontend/src/app/NoticeToast.tsx`（新）、`WorkspaceOverlays.tsx`、`WorkspaceLayers.tsx`、`WorkspaceView.tsx`、`useWorkspacePages.tsx`、`App.tsx`、`app/hooks/useSessionMaintenanceActions.ts`、`styles/toast.css`
- 文案：`frontend/src/lib/i18n/app-copy.ts`（`sessions*` 批量段、`sessionsStale`）
- 读取：`useAllSessions.ts`（`stale`）
- 测试 / 原型 / 探针：`sessions-selection.test.ts`、`NoticeToast.test.tsx`、`useSessionsPage.test.tsx`、`useSessionMaintenanceActions.test.ts`、`frontend/visual-tests/sessions-batch.spec.ts`、`frontend/design-lab/sessions-screens.lab.ts`、`scripts/ui-probe/scenarios/m2-a1b/`、`scripts/ui-probe/scenarios/m2-a1/03-list.js`、`08-find-narrow.js`、`scripts/ui-probe/scenarios/m1-s4/10-all-tabs.js`、`11-all-tabs-picked.js`
- 记录：`module-2-agents/DESIGN.md` §3.7 / §3.8 / §11 / §13、`IMPLEMENTATION.md` §1 / §12、`ACCEPTANCE.md` §9、`ACCEPTANCE_MATRIX.md`、`FEATURE_TRACEABILITY_MATRIX.md` 第 48 行、`IMPLEMENTATION_ROADMAP.md` P3、`verification/runs/README.md`、`screenshots/README.md`、`REVIEW_LEDGER.md`（只读）

对照的契约：[DESIGN.md](../../module-2-agents/DESIGN.md) §3.8（选择与批量规则，含"焦点在哪里接这些键"与提示条表）、§3.7（读取失败的两句文案）、§11 的 A2-1b 行；[LC_DESKTOP_ACCEPTANCE_CRITERIA.md](../../LC_DESKTOP_ACCEPTANCE_CRITERIA.md) `AC-A-07`；[ACCEPTANCE.md](../../module-2-agents/ACCEPTANCE.md) §9；[DESIGN_SYSTEM.md](../../DESIGN_SYSTEM.md)（状态 token、浮层）；[LC_DESKTOP_MOTION_SPEC.md](../../LC_DESKTOP_MOTION_SPEC.md) 的提示条一行与减少动态效果；[REVIEW_LEDGER.md](../REVIEW_LEDGER.md) 的严重度定义。

没有修改：Core（`go.mod` 的 `v0.1.4` 未动，只读）、主实现工作树、其它审核工作树、`REVIEW_LEDGER.md`、`ACCEPTANCE_MATRIX.md` 等实现者文档。没有推送、合并、打标签；`frontend/dist/.keep`、`frontend/wailsjs/`、`frontend/package.json.md5` 未改动。审核用的临时 Playwright 配置、探针脚本与 `test-results/` 在提交前已删除。

**结论：PASS WITH FIXES。** 没有 P0 / P1；一条 P2（`M2A1b-IR-F01`，批量中途换项目把旧项目的会话写进新项目的状态）与一条 P3（`M2A1b-IR-F02`，归档什么都没改动时选择仍被清空）已复现、修复并给出红 / 绿；DESIGN §3.8 的每条规则与提示条表的每一行都核对通过（§5 的逐条结论）；`M2A1-IR-O05` 的红 / 绿由本审核独立复现；`cb753da` 的探针诊断不改变应用行为、也不会污染后续步骤的结论。十条观察项记录在 §4，未作为缺陷修复。

## 2. 方法

1. 逐个读被审核的提交（`git show`）与它们触碰的接口：`sessions-selection.ts` 全文、`useSessionsBatch.ts` 全文、`SessionsBatchBar.tsx`、`SessionsList.tsx`、`useSessionsPage.tsx`、`NoticeToast.tsx` 全文、`WorkspaceOverlays.tsx`、`toast.css`、`sessions.css` 的选择段、`useSessionMaintenanceActions.ts` 全文、`useAllSessions.ts` 全文、`app-copy.ts` 的 `sessions*` 段与 `BATCH_VERB_*`、`app-stub.ts` 的夹具（六行、一个本进程运行中）、`design-lab/sessions-screens.lab.ts`。
2. 读契约与它们的邻居：DESIGN §3.4（列表列与键盘）、§3.7、§3.8、§11、§13；`AC-A-07` 的定义；验收 §9；动效规格的提示条行；`base.css` / `tokens.css` 的 `--state-selected*`、`--state-hover`、减少动态效果块。
3. 按 §3.8 的每条规则核对代码与测试，并自己用 Chromium 夹具量：批量条与页顶栏同高同位、标题列不位移、选择列对齐、560 / 1440 × 深浅两种语言下的裁切与溢出、选中与未选中文字的对比度、提示条的位置与尺寸、提示条的生命周期与悬停、键盘可达、`role="status"` 的播报内容、减少动态效果下的时长。全部是数值（`boundingBox`、`getComputedStyle`、`scrollWidth > clientWidth`、`elementFromPoint`），没有看图（本运行不接受图像输入）。
4. 两条红 / 绿自己产生：先临时还原代码、跑、再还原（§5 两行，命令与结果照抄）。
5. 核对记录：三个归档运行的 `report.json` / `report.md`（红、绿、`m2-a1` 回归）、其余 14 个场景的 `report.json` 步数与 `m1-s4` 的四次重跑、两张批量原型与两张提示条原型的像素尺寸与明暗（用解码后的平均亮度判断主题，不看图）、`ACCEPTANCE_MATRIX.md` §3 的逐行重数。
6. 全量验证在修复后的树上跑一遍：`tsc`、Vitest、Playwright（定向与全量 219 项）、`vite build`。

## 3. 发现

| ID | 严重度 | 触发 | 影响 | 复现 | 根因 | 修复提交 | 红 / 绿 | 状态 |
|---|---|---|---|---|---|---|---|---|
| M2A1b-IR-F01 | P2 | 在项目 A 里选中若干会话、点"归档"（或"固定"），在批量跑完之前打开另一个项目（无运行中的会话时切换不问，`useProjectSwitch`） | 批量里每个 `UpdateSessionUI` 的回报都会写进应用状态。切换后状态已经是项目 B 的（`useWorkspaceController` 的 `setState(await bridge.openWorkspace(...))` 整体替换），`withUpdatedSession` 却把项目 A 的会话**插进 B 的 `sessions`**：侧栏、全部会话、首页分区、收件箱都会列出另一个项目的会话，点开它是一次跨项目的请求。下一次状态刷新才消失 | `useSessionMaintenanceActions.test.ts` 新增"keeps a batch out of the app's sessions when another project opens while it runs"：`setWorkspaceState` 的更新函数作用在 `{ workspace: "/elsewhere", sessions: [] }` 上。`cb753da` 上得到 `sessions: [{ id: "session-2", archived: true, … }]`（红）；修复后原样返回（绿） | `updateSessionsUI` 无条件写状态，批量不知道"这是哪个项目"；`useSessionsBatch.run` 只在批量结束后用 `latest.current.workspace !== at` 丢掉提示条与选择，管不到写入 | `779e6e8fd1` | 红：`npx vitest run src/app/hooks/useSessionMaintenanceActions.test.ts` 在 `cb753da` 上 **1 failed / 7 passed**（`written()` 得到旧项目的会话）；绿：修复后 **8 / 8** | 已修复 |
| M2A1b-IR-F02 | P3 | 选中的行**全部**是本进程运行中的会话（例如"进行中"文件夹里只有那一行），点"归档" | Core 一次也没被改（全部计为跳过），行仍在原处，但批量条与选择被清空、提示条说"没有会话被归档，跳过 1 项运行中的会话"。用户刚看到"什么都没发生"，选择却没了，要再归档得重新选；焦点也被送回列表 | `useSessionsPage.test.tsx` 新增"keeps the selection when archiving changed nothing, because the only row runs here"：在"进行中"文件夹里选中唯一一行并归档，`bar()` 在 `cb753da` 上是 `null`（红），修复后仍在、"已选 1 项"、行仍选中、没有撤销按钮（绿） | `run()` 对 archive / unarchive 无条件 `setSelection(NO_SELECTION)`；DESIGN §3.8 的理由是"这些行已离开当前文件夹"，而这一批一行也没离开 | `63733c01fe` | 红：`npx vitest run src/components/sessions/useSessionsPage.test.tsx -t "keeps the selection when archiving changed nothing"` 在 `cb753da` 上 **1 failed**（`expected null not to be null`）；绿：修复后该文件 **21 / 21** | 已修复 |

两条都不是协议本身的问题：F01 是批量跨越了它所属的项目，F02 是一条以"行已离开"为前提的清理在前提不成立时仍执行。严重度按台账定义：F01 在普通路径（批量期间换项目）把另一个项目的会话混进当前项目、可被点开，记 P2；F02 只是一次多余的清空、重选即可，记 P3。

### 3.1 M2A1b-IR-F01 的细节

`cb753da` 的 `updateSessionsUI`（`app/hooks/useSessionMaintenanceActions.ts`）：

```ts
for (const sessionId of sessionIds) {
  try {
    const updated = await bridge.updateSessionUI(sessionId, patch);
    done.push(sessionId);
    setWorkspaceState((current) => withUpdatedSession(current, updated));   // 不管 current 是哪个项目
  } catch (err) { failed.push({ id: sessionId, error: errorText(err) }); }
  onProgress?.(done.length + failed.length);
}
```

`withUpdatedSession` 对不在 `current.sessions` 里的会话是 `[updated, ...current.sessions]`（注释写的是"Core 移动了 `updated_at`，这个会话现在是最新的，所以加入窗口前端"——在它自己的项目里成立）。切换项目时 `pickWorkspace` / `openWorkspace` 用 `setState(await bridge.openWorkspace(path))` 整体替换状态，队列里还没执行的更新函数随后作用在新状态上。

修复（`779e6e8fd1`）让**状态自己**决定，而不是渲染时的闭包：

```ts
const project = openWorkspace.current;                                    // 批量开始时的项目
…
setWorkspaceState((current) => current.workspace === project ? withUpdatedSession(current, updated) : current);
…
if (openWorkspace.current !== project) return { done, failed };            // Tab 与运行时按项目，切换后这些 id 已不在屏上
```

`useSessionMaintenanceActions` 因此多一个 `workspace` 属性，`App.tsx` 传 `state.workspace`。写入判断放在更新函数里，因为它与状态同步：状态一定是切换后的那一份。第一版修复用 `ref` 在循环里判断，测试里用 `rerender` 模拟切换时 `act` 结束前渲染没有提交、`ref` 仍是旧值，修复后测试仍红；改成读状态才通过——记录在此，免得后人把它当成测试不稳。

批量在切换后仍会继续调用 Core（旧项目的引擎已被换掉，这些 id 在新项目里不存在，Core 会拒绝；应用不再写状态、也不弹提示）。这是有意的：用户在旧项目里点的归档仍然生效，`useSessionsBatch.run` 已经决定不提示（撤销属于离开的那个项目）。

### 3.2 M2A1b-IR-F02 的细节

```ts
// 修复前
if (kind === "archive" || kind === "unarchive") {
  if (document.activeElement?.closest(BAR)) refocus.current = { id: null };
  setSelection(NO_SELECTION);
}
```

`batchTargets("archive", [运行中的那一行])` 返回 `{ targets: [], skipped: ["…"] }`，`onUpdateSessions([], …)` 立刻返回 `{ done: [], failed: [] }`，于是 `batchNotice` 说"没有会话被归档，跳过 1 项运行中的会话"、`undoKind` 给出撤销但 `result.done.length === 0` 时不显示——都对；只有选择被清空是错的。修复（`63733c01fe`）把清理挂在 `result.done.length > 0` 上，与提示条"0 项被归档时没有撤销"、与 DESIGN "这些行已离开当前文件夹"的理由一致。Core 拒绝一部分（`done` 非空）时仍按原设计清空。

## 4. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 建议 |
|---|---|---|---|
| M2A1b-IR-O01 | P3 | DESIGN §3.8 写"搜索词变化不清空选择，但被隐藏的项不计数、不执行；清掉搜索词后它们仍是选中的"，但界面上走不到：有选中项时页顶栏被批量条取代，搜索框不在屏上（实测：选中状态下按 `⌘F`，搜索框不在 DOM 里、焦点留在行上）。能打字时列表里还没有选中项；先打字再勾选，之后也改不了词 | 要么让页顶栏在选中时仍可聚焦搜索（例如只把动作区换成批量条），要么把 DESIGN §3.8 的这句改成"搜索词在有选中项时不可改；清空选择后搜索框回来，词还在"（实测清空选择后输入框带回原来的词） |
| M2A1b-IR-O02 | P3 | 固定的"撤销"是批量条上随之变成"取消固定"的按钮，它不是按这一次改动的范围撤销：夹具里 1 个会话本来就固定，`⌘A` → "固定"改 5 个（"已固定 5 项"）→ 再按"取消固定"改 6 个（"已取消固定 6 项"），包括本来固定的那个。DESIGN §3.8 明确说按钮就是撤销，文案也没有撒谎（"6 项"），所以不算缺陷 | 若要更贴近"撤销"，可让取消固定只作用于这一批改过的项（与归档的撤销同一规则），或在 DESIGN 里写明"这里的相反动作是普通批量动作，不是本次改动的回滚" |
| M2A1b-IR-O03 | P3 | DESIGN §3.8 写"页顶栏换成批量条：同为 36px，交叉淡入，不产生布局位移"。实现是页顶栏立刻卸载、批量条 `fade-in var(--dur-fast)` 淡入（实测 `animationName: fade-in`），没有交叉；动效规格 §3 的表格里也没有"页顶栏 ↔ 批量条"这一行（只有提示条） | 把 DESIGN 改成"批量条淡入"，并在动效规格补一行（`fade-in` / `--dur-fast` / `--ease-out`，减少动态效果下 1ms），或真做交叉淡入（两个栏同时在场需要绝对定位，会牵动 §3.1 的 36px 布局） |
| M2A1b-IR-O04 | P3 | DESIGN §3.8 写选中行的悬停是"悬停色叠在上面"，实现是换成 `--state-selected-strong`（深色 0.16 → 0.24、浅色 0.11 → 0.17 的强调色），不是 `--state-hover` 叠在 `--state-selected` 上。观感一致、对比度更高，`base.css` 的 `.list-row.is-selected` 也是这么做的 | 把 DESIGN 的措辞改成"悬停时用 `--state-selected-strong`"，与 token 对齐 |
| M2A1b-IR-O05 | — | 有选中项时 List / Board 切换与搜索框都不在屏上，所以 DESIGN "换到看板：清空选择"只能先 `Esc`；批量条上也没有"切到看板"的入口 | 不是错误（DESIGN 就是这么排的），记录以便知道这条规则的可达路径只有"先取消选择" |
| M2A1b-IR-O06 | — | `IMPLEMENTATION.md` §12.3 记 Vitest "127 个文件、939 项"，§12.5 记"940 项"：两个数在各自提交上都是真的（`c322b10` 上 939，`cd6c6b1` 之后 940），本审核在最终树上加了 2 项回归，现为 **942**。Playwright 的 219 项与验收矩阵的 41 / 10 / 8 / 1 / 85 都核对无误（§5） | 摘入时把 §12.3 的数字改为 942 并注明其中 2 项来自独立审核，或在 §12 末尾加一行说明 |
| M2A1b-IR-O07 | — | 批量中途换项目后，`closeSessionTabs` / `resetSessionRuntime` 用一个渲染时赋值的 `ref` 判断（`openWorkspace.current !== project`）；若切换还没提交渲染，判断会滞后一次。实际影响为零：Tab 是每个项目各自的（`workbench.load(workspace)`），旧 id 找不到；`resetSessionRuntime` 要求 id 相等，跨项目不会相等。写入状态的判断不受影响（它读状态） | 记录。若以后要给 Tab 加"切回来时恢复"，把这段判断也改成读状态 |
| M2A1b-IR-O08 | — | `m2-a1b/02` 的激活点击在 `report.json` 里是 `activeBefore: false, activeAfter: false`，而下一步的点击是 `true/true`：激活生效但探测读得太早。步骤 03 的 `focus: "sessions-check"` 与"已选 5 项"证明 `⌘A` 确实到了页面 | 记录；场景无需改（它没有把这个字段写进 `pass`） |
| M2A1b-IR-O09 | P3 | `m1-s4/11` 用 `probe.wait(...).then(() => true, () => false)` 把**所有**异常都当成"没关"：`probe.wait` 的谓词里若抛脚本错误（例如页面已重载、`probe.qa` 内部报错），也会返回"没关 + 空记录"，报告会指向错误的原因 | 只把超时当"没关"，其余异常照常抛出（`catch (err) { if (!/timed out/.test(err.message)) throw err; }`），或把 `wait` 换成返回 `{ ok, reason }` 的版本 |
| M2A1b-IR-O10 | — | `cb753da` 的诊断监听器在 `window` 上 capture + bubble 记录 `Enter`：不 `preventDefault`、不 `stopPropagation`，只读 `defaultPrevented`（capture 时 false、bubble 时 true，报告里正是这样）；`window.__allTabsReturn` 由步骤 10 每次重置，步骤 11 只读一次。泄漏进后续步骤的只有记录本身；若步骤 10 在一次运行里被执行两次，监听器会重复（记录重复，不影响行为） | 记录：现状不影响应用行为，也不影响后续步骤的结论 |

## 5. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 类型 | `cd frontend && npx tsc --noEmit` | 退出码 0（修复前一次、修复后一次） |
| 单元 / 组件（全量，修复前） | `npx vitest run` | **127 文件 / 940 项通过**（19.3 秒） |
| 单元 / 组件（全量，修复后） | 同上 | **127 文件 / 942 项通过**（19.5 秒；新增 F01 / F02 两条回归） |
| Playwright（批量，修复前） | `npx playwright test -c <本审核的临时配置> visual-tests/sessions-batch.spec.ts`（自带 vite，端口不与别的工作树冲突） | **3 / 3**（4.9 秒） |
| Playwright（会话菜单，修复前） | 同上 `visual-tests/app.spec.ts -g "session menu"` | **1 / 1**（3.6 秒） |
| Playwright（全量，修复后） | 同上，不带 `-g` | **219 / 219**（4.4 分钟，Chromium、1 worker） |
| `vite build` | `npx vite build` | 通过（2.9 秒；只有既有的 chunk 体积提示） |
| 声明 (a) 红 / 绿：`⌘A` / `Esc` 由列表容器与批量条接收 | 用 `perl -0pi` 去掉 `SessionsList.tsx` 的容器 `tabIndex={-1}` 与 `SessionsBatchBar.tsx` 的 `tabIndex={-1}`，跑 `npx vitest run src/components/sessions/useSessionsPage.test.tsx -t "takes ⌘A and Esc"`；`git checkout --` 两个文件后重跑该文件 | **红：1 failed / 19 skipped**，失败在 `expect(list).toHaveFocus()`（没有 `tabindex` 的 div 在 jsdom 里拿不到焦点，`tabIndex` 断言先于它）；**绿：该文件 20 / 20**。与打包应用的红是同一个原因（WKWebView 把焦点留在 `.mode-view`），一个是"容器拿不到焦点"，一个是"焦点不在容器里" |
| 声明 (b) 红 / 绿：`M2A1-IR-O05` | `git checkout cd6c6b1^ -- frontend/src/components/sessions/useAllSessions.ts frontend/src/components/sessions/useSessionsPage.tsx`，跑 `npx vitest run src/components/sessions/useSessionsPage.test.tsx -t "on a failed re-read"`；`git restore --source=HEAD --staged --worktree` 两个文件后重跑 | **红：1 failed**，`getByText("Showing the last read")` 找不到（页顶栏仍是 "Showing recent sessions only"）；**绿：1 passed**。第一次还原用 `git checkout --`（从索引还原，索引里还是旧内容）仍是红的，第二次从 `HEAD` 还原才绿——记录在此，免得后人以为测试不稳 |
| F01 红 / 绿 | `npx vitest run src/app/hooks/useSessionMaintenanceActions.test.ts`，先 `git checkout HEAD -- …/useSessionMaintenanceActions.ts` | **红（`cb753da` 的 hook）：1 failed / 7 passed**，`written()` 得到 `sessions: [{ id: "session-2", archived: true, … }]`；**绿（`779e6e8fd1`）：8 / 8** |
| F02 红 / 绿 | `npx vitest run src/components/sessions/useSessionsPage.test.tsx -t "keeps the selection when archiving changed nothing"`，先不修 `useSessionsBatch.ts` | **红：1 failed**（`expected null not to be null`，批量条已消失）；**绿（`63733c01fe`）：该文件 21 / 21** |
| 批量条几何（Chromium 夹具，1440 / 560 × 深浅 × 中英） | 本审核的临时 Playwright 探针，只打印数值 | 批量条与页顶栏**同 x、同 y、同宽、同高 36**（1440：`x 316, y 40, w 1118, h 36`；560：`x 0, y 40, w 560, h 36`）；行区 `y 104` 前后一致；第一行标题 `x 516`（1440）/ `x 164`（560）前后一致——**选择列不移动标题**；表头框与批量条框 `x 337` 对齐，都是 14×14、`accent-color` 深色 `rgb(77, 151, 255)`；行框平时 `opacity 0`，悬停或选中后全部为 `1`；`已选 3 项` / `6 selected` 均不裁切；1440 下"取消选择"是文字（68px），560 下是 ✕ 图标（33px，名字仍为"取消选择"），`固定 / Pin`、`归档 / Archive` 不裁切（英文 38 / 64px）；页面 `scrollWidth - innerWidth = 0`（两种宽度、两种语言）；选中底色等于 `--state-selected`（深 `rgba(84,150,255,0.16)`、浅 `rgba(36,110,230,0.11)`） |
| 对比度（选中与未选中的文字） | 同上，按祖先背景逐层合成后算 WCAG 比 | 批量条计数：深 14.8、浅 16.0；选中行标题：深 9.99、浅 12.77；未选中行标题：14.8 / 16.0——都远高于 4.5 |
| 提示条几何与生命周期 | 同上 | 1440 与 560：`307×38`，主区底部居中（`y 838`，栈 `bottom: 24px`），文字 197px 不裁切，撤销按钮 44×26、关闭 26×26；与线程页输入框的发送按钮**不重叠**（1440：提示条 `x 722..1029`、发送 `x 1193`；560：提示条 `x 127..434`、发送 `x 514`）；5 秒时仍在，指针移上去再等 4.5 秒仍为 `data-state="open"`，移开 9 秒后消失；从第一行按 `Tab` **1 步**到达"撤销"；在其上按 `Esc` 后焦点回到 `.sessions-row`（1440 那次提示条已从 DOM 消失，560 那次正好在退场动画中，元素还在但已是 `closed`；关闭本身另有组件测试）；`toast-in` 0.16 秒（= `--dur-base`），`prefers-reduced-motion: reduce` 下 0.001 秒；`role="status"` 的 `sr-only` 区域只承载结果文字（进度时为空） |
| 夹具里的整条流程（与 `AC-A-07` 同形） | 同上 | `⌘A` 选中 6 个（含 1 个本进程运行中）→ 归档 → 提示条"已归档 5 项，跳过 1 项运行中的会话"、"已归档"计数 5、列表只剩 `Provider settings refactor`（`data-phase="running"`）、批量条退回页顶栏、无第二次撤销；换页面再回来提示条仍在 |
| 选择规则（Chromium 实测） | 同上 | 先勾第 2 行、`⇧` 点第 4 行 → 第 2–4 行；`⇧` 再点第 3 行 → 只剩第 3–4 行（锚点不动、回到锚点方向即收缩）；`⇧↑` 从第 3 行 → 第 1–3 行（回到锚点方向，范围按锚点重算）；`⇧` 点**行的空白处**（选择框外的 label）与点 14px 框本身都能扩展（`elementFromPoint`：label 在 dx 2/8/12/31，input 在 16/20/26）；`⌘` 点行不打开会话（页签仍是"全部会话"）；普通点击打开会话；换页面再回来选择仍在（6 个）；`⌘A` 后 `⇧` 点某行是"切换该行"（没有锚点，与 DESIGN 一致） |
| 只计可见项 | 同上 | 输入 `migration` 后 3 行，`⌘A` → "已选 3 项"、3 个框勾选；归档 → "已归档 3 项"；清空选择后搜索框带回 `migration`，列表回到空匹配状态 |
| 打包应用探针（只读核对，按指示未重跑） | — | `2026-11-27T15-41-20Z-m2-a1b`：`result: pass`，9 步全 `ok`；步骤 03 `focus: "sessions-check"`、`count: "已选 5 项"`、`checked/selectedTint 5`、`textSelection ""`、`barHeight 36`；步骤 04 `focus` 为批量条、`inBar true`；步骤 05 真实 `Esc` 后 `checked 0`、`focusedRow "Echo one"`；步骤 07 提示条"已归档 4 项，跳过 1 项运行中的会话"、Core 里 4 个 `ui.archived = true`、运行中的为 false、`counts.archived 4` / `all 1`；步骤 08 提示条"已恢复 4 项"、无第二个撤销、Core 里 4 个恢复；步骤 09 输入框选区 `0–4`、没有批量条。红的运行 `…15-40-32Z-m2-a1b-red`：步骤 04 `focus: "mode-view"`、`inBar false`，4 步里 3 步通过（`report.md` 的"3 / 4"） |
| `m2-a1` 回归 | 只读核对 | `…15-42-15Z-m2-a1` 13 / 13；步骤 03 `visibleHead 6`（7 列减去选择列，正是"只数数据列"），步骤 08 `head: ["status","title","runtime","time"]` |
| 其余 14 个场景的回归记录 | 只读核对 `report.json` 的步数 | 13 个场景全通过（smoke 5/5、m1-s0 26/26、m1-s2 8/8、m1-s2r 24/24、m1-r3 16/16、m1-s3 13/13、m1-s5 5/5、m3-panel 14/14、m2-a2 8/8、m2-a3 7/7、m2-a4 6/6、m2-a5 7/7、m2-a6 5/5）；`m1-s4` 10 / 22（停在步骤 11），重跑 22/22、22/22、12/22（步骤 13 的点击被搜狗输入法窗口挡住）、20/22（步骤 21 等不到"全部标签页"）——与 `IMPLEMENTATION.md` §12.6、`runs/README.md`、台账 `M2-L12` 的说法一致 |
| `M2-L12` 的诊断（`cb753da`） | 只读两次带记录的运行 | 步骤 11 的 `returnSeen` 都是 `[{phase: "capture", key: "Enter", keyCode: 13, isComposing: false, taken: false}, {phase: "bubble", …, taken: true}]`：真实 `Return` 到达页面、不是输入法键、被列表处理（`defaultPrevented`）——与提交说明一致；步骤 11 的早返回让失败带上记录而不是盲报 |
| 验收矩阵的汇总 | 按 §3 每一行取编号（区间展开、括号内说明去掉），每行 1–总数不重不漏 | 打包应用 PASS 41、仅自动化 10、部分 8、只剩 OWNER_CHECK 1、未执行 85，合计 **145**——与 §2 的汇总一致（`AC-T-05` / `11`、`AC-M-02` 各只计一次） |
| Playwright 总数 | `npx playwright test -c <临时配置> --list` | **219 项 / 9 个文件**——与 `IMPLEMENTATION.md` §12.3 的 219 一致 |
| 原型截图 | `file` 与逐像素解码（只看平均亮度与区域差异，不看图） | `sessions-batch-{1440,560}-{dark,light}.png` 尺寸 1440×900 / 560×900，深色版亮度 30–35、浅色版 245–252；提示条版与选中版在提示条区域（`x 730..1020, y 842..872`）差异明显（深 29.2 → 55.9、浅 251.7 → 236.5），说明提示条确实在图上、主题也对 |
| Go | — | 没有改 Go，未跑 `go build` / `go vet`；Core 只读 |

逐条契约的结论：

| must-examine | 结论 | 依据 |
|---|---|---|
| 有锚点的范围选择、无锚点、反向 | 通过 | `selectRange` 用 `base`（锚点设置时的选择）而不是当前选择，所以 `⇧` 来回是同一条范围的伸缩；锚点不在当前行里时退化为切换（`sessions-selection.test.ts` 三项 + Chromium 实测的 [2,3,4] → [3,4] → `⇧↓` 扩展） |
| `⇧↑/↓` 扩展 | 通过 | `extendByKey`：`cursor === focused` 时继续同一范围，否则以当前行为锚点并保留已有选择；`SessionsList` 先 `focus()` 下一行再 `batch.extend`，键盘焦点与选择同步（组件测试"⇧-click adds a range …"、Chromium 实测） |
| 只计可见项（筛选 / 搜索 / 换文件夹） | 通过（搜索的"隐藏后仍在"不可达，见 O01） | `visibleSelection(selection, rows)` 是计数与动作的唯一来源；换文件夹 / 换看板 / 换项目在渲染期清空（`scope` 比较）；行被删除或离开文件夹时自然不再计入（`useSessionsPage` 的 `forget` 与 `inFolder`） |
| 行消失后的选择 | 通过 | 选择保存的是 id 集合，行不见了只是不计入；计数归零时批量条消失、焦点交回列表（`apply` 的 `refocus`），没有残留的"已选 N 项" |
| 本进程运行中的会话跳过并说明，其余照常 | 通过 | `batchTargets` 只对 `phase === "running"` 跳过（"在别处运行"照常发给 Core，由 Core 决定）；提示条"已归档 4 项，跳过 1 项运行中的会话"；Chromium 实测 5 + 1 的夹具与打包应用步骤 07 都是 4 + 1；只剩被跳过项时选择保留（F02 修复后） |
| Core 拒绝一部分（原因显示、其余生效） | 通过 | `updateSessionsUI` 逐个 try/catch，拒绝进 `failed` 并带 Core 的文本，不打断其余；提示条写第一个原因，多个不同原因时加"等"/"(and other reasons)"（`batchNotice` 与两项测试） |
| 撤销只恢复实际改动的项，且不动别的 | 通过 | 撤销只对 `result.done` 发反向 patch（归档 → 恢复、恢复 → 重新归档），被跳过与被拒绝的不在其中；已归档 / 已固定的会话不在 `done` 里，不会被翻动（单元测试 + 打包应用步骤 08 的 Core 元数据） |
| 提示条的生命周期、悬停、键盘可达、`aria-live` | 通过 | 8 秒（`NOTICE_MS`），悬停或焦点在其中时暂停（实测 5 秒 + 悬停 4.5 秒仍开），`Esc` 关闭并还焦点，`Tab` 1 步可达"撤销"，`role="status"` 只播报结果（进度时为空），减少动态效果下 1ms；换项目时清空（`App.tsx` 的 `onSwitched`） |
| `⌘A` 与 `Esc` 的归属 | 通过 | 处理挂在列表容器与批量条上（两者 `tabIndex=-1`）；搜索框在页顶栏里，不是列表的后代，`⌘A` 在那里不被拦截（组件测试 + 打包应用步骤 09 的选区 0–4）；`Esc` 只在有选中项时拦截；行菜单在 portal 里，`Esc` 先到菜单 |
| `⌘A` 与"编辑 › 全选"的先后 | 通过 | 处理函数 `preventDefault` + `stopPropagation`；打包应用步骤 03 选中 5 项时 `getSelection()` 为空，说明菜单的全选没有同时发生；窗口不活动时页面收不到（场景已改为每批输入先激活窗口，红 / 绿两次运行的步骤 03 都是 5 项） |
| 选择列不移动标题 | 通过 | 列宽常量 `--check-w: 24px` 常驻（表头与行都用 `padding-left: calc(--sp-2 + --check-w)`），实测标题 x 前后一致（1440 `516`、560 `164`） |
| 560 / 1440 × 深浅、两种语言 | 通过（观感属 OWNER_CHECK） | 见上表的两行：无裁切、无溢出、对比度达标、560 收为图标；英文 560 的三个按钮也不裁切 |
| 三态选择框 | 通过 | 原生 `indeterminate`（实测 1/6 时表头与批量条都是 `checked false, indeterminate true`，VoiceOver 读"mixed"）；表头框在 `aria-hidden` 的表头里（鼠标入口），可访问替身是批量条上的同名框；行框名字"选择 <标题>"，`tabIndex=-1` 但不离开无障碍树 |
| `M2A1-IR-O05` | 通过（红 / 绿已独立复现） | `stale = status === "error" && ownFetched !== null`；有上次完整读取时页顶栏写"显示上次读取的结果"/"Showing the last read"，从未读成功时仍写"只显示最近的会话"（此时只有实时会话，为真）；DESIGN §3.7 已同步 |
| 批量条替换页顶栏、执行中禁用 | 通过 | 同高同位、无布局位移；执行中按钮 `aria-disabled`（仍可聚焦）且点击被 `run` 的 `running` 守卫挡住，计数文字换成进度；本轮没有用慢速 Core 实测进度文案（见 §6） |
| 换项目时提示条清空、撤销不会改错项目 | 通过（F01 修复后） | `App.tsx` 的 `onSwitched` 清空提示条；`run` / `runUndo` 在项目变了之后不再发提示；`updateSessionsUI` 的写入按状态里的项目过滤 |
| `m1-s4` 诊断不改变行为、不污染后续 | 通过（一处建议见 O09） | 监听器只记录、不拦截；`__allTabsReturn` 每次由步骤 10 重置、步骤 11 只读一次；两次带记录的运行里步骤 11 都是 `taken: false → true`，与"列表处理了 Return"一致 |
| 文档数字与证据 | 通过（一处计数说明见 O06） | 矩阵 41/10/8/1/85 = 145、Playwright 219、探针 9/9 与红的 3/4、`m2-a1` 13/13、回归 13/14 与 `m1-s4` 的四次重跑、截图尺寸与主题，全部与记录一致；`ACCEPTANCE.md` §9 对"提示条换页面仍在"如实写"未在打包应用里换页面" |

## 6. 限制（本审核未能证明的）

- **打包应用探针没有运行**：按指示不跑 `scripts/build-probe-macos.sh` 与 `scripts/ui-probe/run.mjs`（屏幕与输入可能被别的运行占用）。A2-1b 的打包证据仍是实现负责人的归档运行（`2026-11-27T15-41-20Z-m2-a1b`、红的 `…15-40-32Z-m2-a1b-red`、`…15-42-15Z-m2-a1`）；本审核只核对了它们的 `report.json` / `report.md` 与随附快照，没有独立复现真实鼠标点击、真实 `⌘A` / `Esc`、真实撤销。
- **没有看图**：本次运行的模型不接受图像输入，`docs/…/screenshots/` 的 6 张批量原型与 3 张 WebKit 快照都没有被"看"过；主题与提示条在图上，是由像素平均亮度判断的，版式结论全部来自 Chromium 夹具的测量。原型图的观感（间距、玻璃质感、深浅两色的平衡）仍需人眼确认，记在 §5 的 OWNER_CHECK 里。
- **真实键盘 / 触控板 / VoiceOver**：`⇧`-点击与 `⌘`-点击是 Playwright 的合成鼠标事件（含 `elementFromPoint` 的命中检查），不是触控板；VoiceOver 读"mixed"、"选择 <标题>"、提示条只播报结果都只有 jsdom 与 ARIA 属性支撑；减少动态效果只有 CSS token 与 Chromium 的 `emulateMedia`。
- **执行中的进度文案**：夹具的 `UpdateSessionUI` 立即返回，没有测到"正在归档 3 / 5"在屏上的那一瞬；这条只有代码核对（`running ? sessionsBatchProgress(...)`）与既有测试的间接覆盖。
- **F01 的跨项目场景**：由 hook 的单元测试（更新函数作用在另一个项目的状态上）与源码（`useWorkspaceController` 整体替换状态）证明，没有在打包应用里真的切一次项目；切项目还要经过 `useProjectSwitch` 的确认（有运行中的会话时）与 Core 的打开流程，界面上的时序没有实测。
- **Go / Core**：本切片没有改 Go，未跑 `go build` / `go vet`；Core 只读。
- **实现者文档**：`REVIEW_LEDGER.md` 按要求只读；`IMPLEMENTATION.md` / `ACCEPTANCE.md` 的测试数没有按本审核的 942 改写（见 O06），留给摘入时处理。

## 7. 提交

| 提交 | 内容 |
|---|---|
| `779e6e8fd1` | `M2A1b-IR-F01`：`useSessionMaintenanceActions.ts` 的 `updateSessionsUI` 按状态里的项目过滤写入、切换后不再收尾；`Options` 增加 `workspace`，`App.tsx` 传 `state.workspace`；`useSessionMaintenanceActions.test.ts` 加回归（红 / 绿见 §3.1、§5） |
| `63733c01fe` | `M2A1b-IR-F02`：`useSessionsBatch.ts` 只在 `result.done.length > 0` 时清空选择；`useSessionsPage.test.tsx` 加回归（红 / 绿见 §3.2、§5） |
| 本报告 | `docs/desktop-2.0/reviews/m2-a1b/REVIEW.md` |

摘入后请一并更新：`REVIEW_LEDGER.md` 的 `M2A1-IR-O05` 行（独立复核结论：红 / 绿已复现，可关闭）与新增的 `M2A1b-IR-F01` / `F02` 两行、`ACCEPTANCE.md` §9 末尾的"独立审核：INDEPENDENT_REVIEW_PENDING"、`IMPLEMENTATION.md` §12（两条修复与 942 的测试数）、`FEATURE_TRACEABILITY_MATRIX.md` 第 48 行与 `IMPLEMENTATION_ROADMAP.md` P3 的"A2-1b 独立审核待进行"。
