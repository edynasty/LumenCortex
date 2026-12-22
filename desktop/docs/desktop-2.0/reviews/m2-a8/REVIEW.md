# A2-8（会话 Tab 的 Notebook 视图：安置、视图记忆与三处显示修复）— 独立审核报告

> 审核者：`M2A8Review`（没有参与 A2-8 与 `M2-L20`–`M2-L22` 的实现）。
> 运行时报告的模型：`local/combo/deepseek-v4.1-flash`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-a2-8`，分支 `review/desktop-2.0-a2-8`，起始 `664ef8a`。
> 修复提交 `a7ae41c`（`M2A8-IR-F03`）、`b4ebdf8`（`M2A8-IR-F01`）、`c604db1` + `544d869` + `fd3ef68`（`M2A8-IR-F02`）、`223f147`（`M2A8-IR-F04`）都排在本报告之前。

## 1. 范围

被审核的区间是 `32c2fc6..664ef8a`：

- `373a0f3` feat(agents) A2-8：`lib/execution-capability.ts`（新）、`components/notebook/notebook-view-memory.ts`（新）、`useExecutionNotebook.ts`、`ExecutionNotebookWorkspace.tsx`、`NotebookCellCard.tsx`、`notebook.css`、`components/inspector/ResourceInspector.tsx`、`runtime-inspector.css`、`app/workspace-route.ts`、`WorkspaceRouteContent.tsx`、`useWorkspaceCommands.ts`、`app-shell/PageBar.tsx`、`lib/i18n/app-copy.ts`、`visual/app-stub.ts`、`visual-main.tsx`；测试 `route-tabs.test.ts`、`ExecutionNotebookWorkspace.test.tsx`、`ResourceInspector.test.tsx`、`visual-tests/notebook-view.spec.ts`（新，7 项）；探针 `scripts/ui-probe/scenarios/m2-a8/**`（8 步）、`scripts/ui-probe/run.mjs`（`appEnv`）、`scripts/ui-probe/native-input.swift`（`[` / `]`）
- `664ef8a` docs：模块 2 `DESIGN.md` §15、`IMPLEMENTATION.md` §14、`ACCEPTANCE.md` §11、`LC_DESKTOP_ACCEPTANCE_CRITERIA.md` `AC-A-21`–`AC-A-23`、`ACCEPTANCE_MATRIX.md`、`REVIEW_LEDGER.md` `M2-L20`–`M2-L22`、`harness-integration/PLAN.md`、`IMPLEMENTATION_ROADMAP.md`、`verification/runs/2026-11-28T1*-m2-a8` 与同期回归运行、三张截图

对照的契约：[DESIGN.md](../../module-2-agents/DESIGN.md) §15（§15.1 何时出现、§15.3 显示修复、§15.4 离开与回来、§15.5 `KernelPanel`、§15.6 宽度与动效、§15.7 验收）；[IMPLEMENTATION.md](../../module-2-agents/IMPLEMENTATION.md) §14（§14.2 决定、§14.4 探针发现）；[ACCEPTANCE.md](../../module-2-agents/ACCEPTANCE.md) §11；`AC-A-21`–`AC-A-23`；[reviews/m2-a7/REVIEW.md](../m2-a7/REVIEW.md) 采用的同一套证据规则。

没有修改：Core（只读）、实现者工作树 `wt/desktop-2.0-ide-editor`、其他工作树；`go.mod` 保持 `v0.1.4`，本切片的四笔修复都没有 Go 改动，因此没有运行任何会触碰本地 Core 的 Go 命令；`REVIEW_LEDGER.md` 没有在本分支改动（建议行见 §6）。没有推送、合并、打标签。没有改 `frontend/dist/.keep`，三张截图（盘子）逐字节未变。

**结论：PASSED WITH FIXES。** 没有 P0 / P1。两条 P2（`F01` 保存晚于"回来"时旧草稿不结算；`F02` 停在 Notebook 的 Tab 在执行关闭时丢了 Inspector 与位置）与两条 P3（`F03` `GetEvalConfig` 答 `null` 抛进无处理拒绝、全量 Vitest 退出码 1；`F04` 命令面板不是"键盘离开不保存"）都已复现、修复、给出红 / 绿（§3）。§15 其余契约逐条核对通过（§2）。

## 2. 核对结果（无缺陷的部分）

| 契约 | 核对 | 结论 |
|---|---|---|
| §15.1 只在执行开启时出现 | `useExecutionEnabled` 一次读取；`PageBar` 的第四段与 `useWorkspaceCommands` 的"显示 Notebook"都由它把关；关闭时 `shownThreadView` 显示对话；`notebook-view.spec.ts` 关闭时只有三段、面板没有该命令 | 通过（读失败见 `F03`） |
| §15.1 位置保留、不改写历史 | `shownThreadView` 只改**显示**；`routeTarget`/`tabRoute` 仍按 `position.view` 往返；`route-tabs.test.ts` 新项 | 通过（两处仍读原始视图的地方见 `F02`） |
| §15.1 换视图是 Tab 历史的一步 | `threadRoute` + 既有 reducer；Playwright"palette command and a step of its history"里 `⌘[` 回到对话 | 通过 |
| §15.2 数据全部来自 Core、比较并交换 | `write()` 每次带 `nb.version`；版本过期走 `refresh(true)` 与 `notebookConflict`；既有"reports a stale write and refreshes instead of overwriting" | 通过 |
| §15.3 图片按自身尺寸 | `.nb-output-image { align-self: flex-start; max-width: 100% }`；Playwright 量到 64 px | 通过 |
| §15.3 序号是位置、执行序单列 | `NotebookCellCard` 的 `.nb-cell-index` 一律 `index + 1`，代码格的 `[n]` 单独一个 `.nb-cell-meta`，`title` 是 `notebookCellExecution`；中英两语都有 | 通过 |
| §15.3 资源检查随内核重读且不清空 | `refreshKey={kernels}`；`loading && resources === undefined && !error` 才画加载行；`ResourceInspector.test.tsx` 的"re-reads … keeping what it shows until Core answers"；`disposed` 挡住卸载后的 `setState` | 通过 |
| §15.4 打开哪本 Notebook | 载入时 `recallNotebookView` → 还在就开它，否则第一本；有测试 | 通过 |
| §15.4 未保存文本跨视图保留 | "keeps unsaved text across a view switch without writing it"；Playwright 的 `⌘[` / `⌘]` 真实键 | 通过 |
| §15.4 有界 32 个会话 | `MAX_SESSIONS`、先淘汰没有未保存文本的；新增单测覆盖两条淘汰规则 | 通过（边界见 `F01` 的第二段） |
| §15.4 保存晚于卸载不复活旧文本 | "does not bring back text whose save landed after the view closed"；`settleNotebookDraft` | 通过（保存晚于**回来**见 `F01`） |
| §15.5 `KernelPanel` 不挂载 | `grep` 没有挂载点；组件与测试保留 | 通过 |
| §15.6 560 宽不横向滚动 | Playwright `scrollWidth - clientWidth === 0`；盘子 `notebook-view-560-dark.png` | 通过 |
| 中英文案 | `notebookView`、`cmdShowNotebook`、`notebookCellExecution` 两边都有（`AppCopy` 的联合类型保证） | 通过 |
| 键盘路径与可访问名 | 分段控件是 `radiogroup` + `radio`，窄宽度只有图标但 `aria-label` 是名字（Playwright 用可访问名点击） | 通过 |
| 测试断言行为而非接线 | 逐条读了三份新测试：都是"页面上出现什么 / Core 收到什么"，没有断言内部函数调用次数（`ResourceInspector.test.tsx` 断言"重读时内容不塌"，不是"调用了 2 次"） | 通过 |
| 探针步骤与 ACCEPTANCE §11 的行 | 步骤 02 断言四段与 `GetEvalConfig.enabled`；03 断言 Core 文档的文本/语言/状态/输出与资源检查跟随；04–06 断言 `⌘[` 后 Core 版本不变、`⌘]` 后"未保存"还在；07–08 断言真实鼠标后版本 +1 | 通过 |
| 文档数字与归档 | `11-08-36Z` 的 `report.json`：02 的 `views` 恰为 `对话|变更|时间线|Notebook`、03 的 `cell` 为 `print(6 * 7)` / `python` / `ok` / `42\n` 且 `inspectorFollowed: true`、06 的 `value` 带未保存文本且 `version: 4`、08 的 `version: 5` 且 `dirty: false`；回归组 6 / 7 / 26 / 13 / 5 与正文一致 | 通过 |

## 3. 发现

| ID | 严重度 | 触发 / 影响 | 复现 | 根因 | 修复提交 | 红 / 绿 |
|---|---|---|---|---|---|---|
| M2A8-IR-F01 | P2 | 用 `⌘[` 离开、在**失焦保存还没落地时**用 `⌘]` 回来：页面从视图记忆里把那段文本当"未保存"加载。Core 随后接受它时，只有**已卸载**的那个页面在结算：屏上的页面仍标"未保存"，而且它手里的文档还是旧版本。此后任何一次失焦都会把同一段文本再写一遍——Agent 期间改过同一单元格时，就是用旧文本覆盖新文本（§15.4 明确要防的正是这件事）。同一处的第二段：记忆满 32 个会话且**每个**都持有未保存文本时，`rememberNotebookView` 淘汰的是刚写入的**最新**一项，于是"刚离开的这个会话"立刻丢掉打开的 Notebook 与刚输入的文字 | `ExecutionNotebookWorkspace.test.tsx`"settles the text it had loaded as a draft when its save lands after the view returned"；`notebook-view-memory.test.ts`"keeps the session just left when every older entry holds unsaved text"、"tells whoever is watching when Core accepts a cell's text" | 结算只写进模块级记忆（`settleNotebookDraft`），没有通道告诉**新挂载**的页面；淘汰循环从 Map 头部找"没有草稿的"，找不到就删第一个键（回退时恰好可能是刚 `set` 的那一项） | `b4ebdf8`：记忆模块新增 `onNotebookDraftSettled` 通知，页面订阅后丢弃同一段文本（内容一致时）并**重读 Core**，使显示的文档与版本回到 Core 的状态；淘汰时跳过刚写入的会话 | 红（去掉订阅、`HEAD` 前）：`expected { shown: 'print(2)', dirty: false } to deeply equal … { dirty: true }`；"keeps the session just left" 在 `664ef8a` 的模块上失败（`expected undefined to deeply equal { notebookId: 'nb-newest' … }`）；绿：全量 1196 项通过 |
| M2A8-IR-F02 | P2 | 停在 Notebook 的 Tab、执行关闭时页面显示对话（§15.1），但两处仍读**原始** `route.view`：① `WorkspaceChrome` 的 `agentsInspectorPage` 判否，于是这段对话没有 Inspector、工具栏没有面板开关、`⌘I` 不存在——同一个会话在正常对话里却都有；② 权限错误的恢复动作把位置改写成 `conversation`，用户离开时留下的 Notebook 位置被抹掉（执行再开也回不去），与 §15.1"位置保留"直接冲突 | `useWorkspaceCommands.views.test.tsx`"brings the notebook-positioned tab's conversation forward without rewriting the position"；`notebook-view.spec.ts`"a tab left on the Notebook shows the conversation while execution is off, and keeps its position"（真实浏览器，1440：`Activity panel` 按钮 1 个、`localStorage` 里仍是 `"view":"notebook"`） | 新加的 `shownThreadView` 只被 `PageBar`、`WorkspaceRouteContent`、命令面板用上；这两处漏了 | `c604db1`（两处改问"屏上是什么"），`544d869`（Playwright 断言），`fd3ef68`（把问题收进 `workspace-route.ts` 的 `carriesInspector` / `showsConversation`，并让 `WorkspaceChrome.tsx` 回到 350 行阈值内） | 红：`expected "vi.fn()" to not be called at all, but actually been called 1 times`（位置被改写）；浏览器红：`toggle: 0`；绿：`toggle: 1`、位置保留 |
| M2A8-IR-F03 | P3 | `GetEvalConfig` 回答 `null`（宿主没有可报告的配置）时，`(config) => config.enabled === true` 抛 `TypeError`，只被后续没有的处理器接住——`pending` 永远不结算，能力停在"未知=关"是巧合，而拒绝变成**无处理拒绝**：仓库自己的全量 Vitest 在这一项上退出码 1（`Errors 1 error`，`WorkspaceLayers.test.tsx`）。§15.1 说"读失败按关闭处理"，这里不成立。打包应用的绑定总归还一个对象，用户到不了；代价是仓库的"全量通过"不再等于退出码 0 | `execution-capability.test.ts`"is off when the host answers nothing"（同文件另有"未绑定、同步抛错、拒绝、只读一次"四项） | 只处理了 promise 的拒绝，没有处理"答应了一个空值" | `a7ae41c`：`config?.enabled === true` | 红：`expected [ TypeError: Cannot read properties of null (reading 'enabled') ] to deeply equal []`，且 `npx vitest run` 退出码 1 / `Errors 1 error`；绿：该文件 6 / 6，全量 157 文件 1196 项、退出码 0、无 `Errors` |
| M2A8-IR-F04 | P3 | DESIGN §15.4 把 `⌘[` 与**命令面板**并列为"键盘离开、不失焦、不保存"；实际 `⌘K` 把焦点移进面板输入框，单元格随之失焦并**保存**（`UpdateExecutionCell` 一次），与用鼠标点分段控件相同。验收行与 IMPLEMENTATION 的"探针前提"也沿用这句话 | `notebook-view.spec.ts`"leaving through the command palette blurs the cell, which saves its text" | 文档假设了两条键盘路径同构；实际只有 `⌘[` / `⌘]` 不走面板、不失焦 | `223f147`：改文档（DESIGN §15.4、§15.7；ACCEPTANCE §11 `AC-A-23`；IMPLEMENTATION §14.2 的探针前提），并用一条 Playwright 把当前行为钉住 | 文档改动；新 Playwright 在 `HEAD` 上通过，断言 `["UpdateExecutionCell"]` |

合并的红 / 绿（测试不动，只把 `useExecutionNotebook.ts`、`notebook-view-memory.ts`、`WorkspaceChrome.tsx`、`useWorkspaceCommands.ts`、`execution-capability.ts` 换回 `664ef8a`）：`npx vitest run src/components/notebook` 与 `src/app/useWorkspaceCommands.views.test.tsx` 共 **6 failed**；换回 `HEAD` 后全绿。`npx vitest run`（`664ef8a`）**154 文件 / 1176 项通过 + `Errors 1 error`，退出码 1**；`HEAD` **157 文件 / 1196 项通过，退出码 0**。

## 4. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 处置 / 建议 |
|---|---|---|---|
| M2A8-IR-O01 | — | 文档里的数字逐项核对成立：三份探针归档 `10-57-27Z`、`11-02-13Z`、`11-08-36Z` 都是 8 / 8（`report.json` 的 `ok` 计数），同期回归 `m2-a7` 6 / 6、`m2-a5` 7 / 7、`m1-s0` 26 / 26、`m1-s3` 13 / 13、`smoke` 5 / 5，与 ACCEPTANCE §11.2 的表一致。`11-02-13Z` 起步骤 03 才带资源检查的断言（`inspectorFollowed: true`、`inspector` 文本为"python · IDLE · 1"与受控进程 `#12879 eval running`）；`10-57-27Z` 那一步没有这两个字段，`M2-L20` 的证据是它的**截图** `03`，与 IMPLEMENTATION §14.4 的记述一致 | 无需处理 |
| M2A8-IR-O02 | P3 | 归档里的 `screencapture` 全部失败、图是 WKWebView 自己的渲染（`report.md` 每步写明 `document.hasFocus(): false`）。与 A2-6 `M2A6-IR-O05`、A2-7 `M2A7-IR-O02` 同类 | 已在 `verification/runs/README.md` 说明；不另改 |
| M2A8-IR-O03 | P3 | 本审核没能重跑打包应用探针（按指示为可选，且四笔修复都不碰打包路径——两笔在视图记忆、一笔在路由判定、一笔在能力读取的 `null` 兜底）。归档的 8 步证据本身被读过并逐项对照 | 留待下一次打包运行顺带覆盖 |
| M2A8-IR-O04 | P3 | §15.3 的"图片按自身尺寸"只对**内联**与**artifact** 两种 `img` 加了 `align-self`；`NotebookOutputView` 的富文本分支里 `nb-output-rich` 是列向 flex，`align-self` 正好作用于它的子项，因此成立。但将来若在 `.nb-cell-outputs` 下直接放图片（不经 `.nb-output-rich`），会重新被拉伸 | 建议（非本批）：把 `align-self` 提到 `.nb-cell-outputs > img`，或加一条测试钉住"图片宽度=自身宽度"的 CSS 断言 |
| M2A8-IR-O05 | P3 | VoiceOver 读单元格（"单元格 n"、状态、"未保存"、执行序）与中文输入法组字时的 `⌘Enter` 仍是 OWNER_CHECK，本审核无法核对 | 留 Owner（ACCEPTANCE §11 的 MANUAL_UAT_REQUIRED 已列） |
| M2A8-IR-O06 | P3 | `resetExecutionCapability()` 没有调用方（只在测试里用）；功能上无害（能力每进程读一次是设计），但它是唯一的"重置"入口，若将来窗口切换项目后要重读会需要 | 保留（测试专用，注释已写明） |

## 5. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 类型（开始 / 修复后） | `cd frontend && npx tsc --noEmit` | 退出码 0 / 0 |
| Vitest 全量（`664ef8a`，开始） | `cd frontend && npx vitest run` | **154 文件 / 1176 项通过，`Errors 1 error`，退出码 1**（`F03` 的无处理拒绝） |
| Vitest 全量（`HEAD`，修复后） | 同上 | **157 文件 / 1196 项通过，退出码 0，无 `Errors`**（新增 3 个测试文件、20 项） |
| 分组合格（修复后） | `npx vitest run src/components/notebook src/components/inspector src/app/useWorkspaceCommands.test.tsx src/app/useWorkspaceCommands.views.test.tsx src/lib/execution-capability.test.ts` | 16 文件 / 135 项通过 |
| 架构阈值 | `npx vitest run src/test/architecture.test.ts` | 8 / 8（`WorkspaceChrome.tsx` 350 行，`fd3ef68` 之前曾 354 行、该测试为红） |
| Playwright（开始） | `npx playwright test -c node_modules/.cache/pw-a2-8.config.mjs visual-tests/notebook-view.spec.ts`（本工作树自己的 Vite，端口 34519，`reuseExistingServer: false`） | **7 passed** |
| Playwright（修复后） | 同上 | **9 passed**（+2 项：命令面板离开、笔记本位置与 Inspector）；三张截图逐字节未变（`git status` 干净） |
| 依赖他人进程 | 未停止 `:34115`、`:34417` 上的开发服务（不是本审核启动的）；本审核的服务随 Playwright 结束退出 | — |
| 打包应用探针 | 未重跑（见 `O03`）；归档 `report.json` 逐项核对 | 见 §2、`O01` |
| Go / Core | 本切片无 Go 改动；未运行会触碰本地 Core 的命令，`go.mod` / `go.sum` 未变（`git status` 干净） | — |

## 6. 建议的台账行（`REVIEW_LEDGER.md` 的"独立审核"一节，本审核不直接改那一文件）

```
#### A2-8（2026-11-28）

审核者 `M2A8Review`，运行时报告的模型 `local/combo/deepseek-v4.1-flash`；工作树
`wt/desktop-2.0-review-a2-8`，分支 `review/desktop-2.0-a2-8`（起始 `664ef8a`，报告提交在本行之后）。
范围：`32c2fc6..664ef8a` 的 A2-8（Notebook 视图安置、视图记忆、三处显示修复）与 `M2-L20`–`M2-L22` 的核对。
结论：**PASSED WITH FIXES**。

| ID | 严重度 | 问题 | 负责人 | 修复 | 状态 |
|---|---|---|---|---|---|
| M2A8-IR-F01 | P2 | `⌘[` 后立刻 `⌘]`：保存晚于"回来"时，屏上的页面不结算从记忆加载的草稿，仍标"未保存"并持有旧版本，之后的失焦会用旧文本覆盖 Core（§15.4 要防的正是这条）；记忆满 32 个且都有草稿时淘汰刚写入的会话 | M2A8Review | `b4ebdf8` | **FIXED**（红：`dirty: true`、`keeps the session just left` 失败；绿：全量 1196 项） |
| M2A8-IR-F02 | P2 | 停在 Notebook、执行关闭时显示的对话没有 Inspector / `⌘I`；权限错误的恢复把位置改写成 conversation，违反"位置保留" | M2A8Review | `c604db1`、`544d869`、`fd3ef68` | **FIXED**（红：`onSetRoute` 被调用、浏览器 `toggle: 0`；绿：`toggle: 1`、位置仍在） |
| M2A8-IR-F03 | P3 | `GetEvalConfig` 答 `null` 时抛进无处理拒绝，全量 Vitest 退出码 1；§15.1"读失败按关闭处理"不成立 | M2A8Review | `a7ae41c` | **FIXED**（红：`expected [TypeError] to deeply equal []`；绿：6 / 6，全量退出码 0） |
| M2A8-IR-F04 | P3 | DESIGN §15.4 把命令面板当作"键盘离开不保存"；实际 `⌘K` 使单元格失焦并保存 | M2A8Review | `223f147`（文档 + Playwright） | **FIXED**（文档与行为一致，新 Playwright 通过） |
| M2A8-IR-O01–O06 | — | 归档数字核对成立、`screencapture` 同类问题、未重跑打包探针、图片 `align-self` 的作用面、VoiceOver / 输入法 OWNER_CHECK、`resetExecutionCapability` 无调用方 | — | — | 观察，见报告 §4 |
```
