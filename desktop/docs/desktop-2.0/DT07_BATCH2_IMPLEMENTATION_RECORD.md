# DT-07 Batch 2 产品精修实施记录

> 状态（2026-12-02）：**IMPLEMENTATION_COMPLETE（范围见 §2，含明确未做项）；IMPLEMENTER_VERIFIED；INDEPENDENT_REVIEW_PENDING**。
> 实现者：Opus 单会话（OMP，`local-anthropic/combo/claude-opus-5-5`）。本记录是实现者自验，不是独立 PASS；关闭须由未参与实现的审核者复核（工作区 `AGENTS.md` "Review ownership and finding closure"）。
> 原始 Finding：Carbon Max 产品体验审核 [reviews/carbon-product/PRODUCT_FINDINGS.md](reviews/carbon-product/PRODUCT_FINDINGS.md)；范围：[reviews/carbon-product/DT07_RECOMMENDED_SCOPE.md](reviews/carbon-product/DT07_RECOMMENDED_SCOPE.md) 桶 B。Batch 1 见 [DT07_BATCH1_IMPLEMENTATION_RECORD.md](DT07_BATCH1_IMPLEMENTATION_RECORD.md)。

## 1. 基线与边界

| 项 | 值 |
|---|---|
| 分支 / 工作树 | `feat/desktop-2.0-dt-implementation` / `wt/desktop-2.0-dt-implementation` |
| 起点 | `a84f858`（Batch 1 记录） |
| 生产代码提交 | `b9c4eb1`（57 个文件，+1752 / −182；含两个新探针步骤）。本记录、台账与运行报告在其后的文档提交 |
| Core | 开发参照 `6180347`（`wt/core-req-02-host-file-read`，经 `scripts/with-local-core.sh` 临时改写 `go.mod`，已还原）；正式 `go.mod` 仍为 `v0.1.4` |
| 边界 | 不改 Go 适配层、不改 Core、不定义 Host DTO、不把权限判断移到前端。所有读写仍经现有 Wails 绑定由 Core 决定（`GetSessionRuntime`、`ReadWorkspaceFile`/会话检出读取、`GetContextGraph`、`GitStatus`/`StageFile`/`UnstageFile`） |

一个提交而不是逐项提交：九项共用 `app-copy.ts`、`WorkspaceView.tsx`、`ThreadWorkspace.tsx`，拆开会让中间提交不能编译或测试互相依赖。逐项定位见 §2 的文件列。

## 2. 逐项实施

| Finding | 实施内容 | 主要文件 | 测试 |
|---|---|---|---|
| `CP-F08` + `INN-01`（P2） | 线程上的"认知低语"：Core 上下文快照的关注项里只有经验反例、过期证据、需核对条件的经验会出现，一行，按此顺序取最紧要的一类并带数量；点击把该项聚焦到检查器"上下文"页（滚入并闪一下，只用一次）。快照由线程与检查器共用（`context-graph-store.ts`，每线程一次读取，运行结束再读，最多 8 个会话）。上下文页：长说明收进标题旁"关于此视图"图标；来源标出种类（文件 / 记录 / 记忆 / 会话 / 未知），会话检出内的文件来源可"在 IDE 中打开"。状态词仍走既有 `contextWord` 映射（本批未改） | `lib/context-graph-store.ts`（新）、`lib/context-inspector.ts`、`ThreadSignals.tsx`、`ContextInspector.tsx`、`WindowPane.tsx` | `context-inspector.test.ts`、`ContextInspector.test.tsx`、`ThreadSignals.test.tsx` |
| `CP-F09` + `INN-02`（P2） | Agents → IDE：交付尾条"在 IDE 中审阅"、变更页 Diff 头"在 IDE 中打开"、文件面板、上下文来源、摘录芯片"跳转到源位置"都经同一个 `useIdeNavigate`：检出取 Core 对该会话的答复（`GetSessionRuntime`），摘录取其读取时的检出键并与已打开会话的检出比对，**不按名字匹配**；文件先经该检出的 Core 读取，读不到（不存在、受保护、非普通文件、工作树缺失）就报告且不打开；摘录修订已变时打开文件但不定位到原行并说明。用户把 IDE 固定在另一检出时先询问（`IdeSwitchDialog`，写明两边），IDE 跟随前台线程时不为其自身检出设固定。另一检出的编辑器只在跟随切换完成后才前置，文件不会开进正被收起的那组。Diff 选区（工作区范围，新侧即磁盘文件）可 `⌘L` 摘录，芯片标明"取自工作区差异（未记录修订）" | `app/hooks/useIdeNavigate.ts`（新）、`app/IdeSwitchDialog.tsx`（新）、`review/diff-selection.ts`（新）、`WorkspaceView.tsx`、`SelectionQuotes.tsx`、`useEditorSelectionQuotes.ts`、`FilesPanel.tsx` | `useIdeNavigate.test.tsx`（新）、`diff-selection.test.tsx`（新）、`SelectionQuotes.test.tsx`、`FilesPanel.test.tsx` |
| `CP-F09` SCM / Search / 未跟踪 | IDE 源代码管理组头"全部暂存 / 全部取消暂存"：逐文件调用 Core 既有的 stage / unstage（不新增批量接口），悬停或组内聚焦时出现；未跟踪文件的 Diff 空态给"打开文件"主按钮；Search 有清除按钮，清空输入（键入删除或按钮）即清结果并丢弃途中的答复。`Escape` 不清搜索：它属于侧栏抽屉（关闭并保留已输入内容，`workspace-modes.spec.ts` 既有行为） | `ScmView.tsx`、`editors.tsx`、`SearchView.tsx`、`ide.css` | `ScmView.test.tsx`（新）、`SearchView.test.tsx` |
| `INN-04` + `CP-F11` 第 5 点（P2） | 变更页 Diff 行号可点，在审阅意见框追加"第 N 行 `代码`: "（删除行写"删除的原第 N 行"），聚焦输入框，**不自动发送**；运行中或 Agent 忙时不可点。单行修改的改动词跨 Shiki token 用一个 `<mark>` 标出 | `ReviewWorkspace.tsx`、`ReviewDiffViewer.tsx`、`review/diff.ts`（`wordChanges`）、`code/HighlightedLine.tsx`、`review.css` | `ReviewDiffViewer.test.tsx`、`diff.test.ts` |
| `INN-05`（P2） | `ThreadProgress` 的子 Agent 数变为按钮，弹出运行中子 Agent 列表，逐个打开其线程；不能打开另一线程的位置仍只显示数量 | `ThreadProgress.tsx`、`ThreadWorkspace.tsx`、`thread.css` | `ThreadProgress.test.tsx`（新） |
| `CP-F01` 加固 | 最终结果卡只与**最后一条**回复比较（原先向前找任意相同回复），历史消息窗口不判定 | `thread-outcome.ts`、`ThreadOutcome.tsx` | `ThreadOutcome.transcript.test.tsx`（新） |
| `CP-F12`（P3） | ① `ThreadProgress` 状态词只出现一次，无步骤名时主行是当前工具；③ 首页与侧栏"需要你"统一为 待确认 > 失败 > 已中断，同级按最近活动倒序（`needsYouRank`）；④ 变更页两处英文 ARIA 改为本地化文案；⑤ 文件面板目录与根读取错误走 `RegionErrorBanner` 分类文案，不显示 Core 原文 | `ThreadProgress.tsx`、`sessions-model.ts`、`presentation-model.ts`、`ReviewWorkspace.tsx`、`FilesPanel.tsx`、`ContributionBoundary.tsx` | `HomeSections.test.tsx`、`sessions-model.test.ts`、`FilesPanel.test.tsx` |
| `M2-L19`（P3 文档） | `ACCEPTANCE_MATRIX.md` 计入 `AC-I-32`–`AC-I-47`（总数 155 → 171，`AC-I` 31 → 47）；`AC-I-40`–`AC-I-47` 补进 `LC_DESKTOP_ACCEPTANCE_CRITERIA.md` | 两份文档 | — |

### 2.1 本批未做（明确列出）

| 项 | 原因 |
|---|---|
| `CP-F05` + `INN-03` 编辑器诊断波浪线 | 仍 `BLOCKED_BY_CORE`（`CORE-REQ-19`，见 Batch 1 §3）；行为未变 |
| `CP-F12` ② 1024–1180px 打开 Agent 面板时自动收起侧栏 | 现状是经验收的设计：`module-3-ide/DESIGN.md` §3.1 规定 1024 时侧栏 216 + 编辑器 400（`IDE_MAIN_MIN`）+ 面板 344 正好放下，并由 `responsive.spec.ts` 在 560–2560 实测；自动收起侧栏会改变用户的布局选择。改动需设计负责人 / Owner 决定，不在精修内单方面做 |
| `CP-F12` ⑥ C++ / Ruby 纯文本降级 | Carbon 原文判为"诚实可接受"，记录不改 |
| `CP-F08` ② 关注项在下方分组中重复出现、③ 租约持有人显示会话 ID 而非标题 | 未实施。去重需要决定"同一节点两处出现"的展示规则；持有人映射需要按会话 ID 查标题（数据在前端已有，但持有人不一定是会话）。留作后续 P3 |
| `M2-L04`、`M2-L12`（`m1-s4` 探针间歇失败） | 不能在本环境复现：该场景依赖真实拖动与按键，本执行进程没有辅助功能权限（Batch 1 已记录同类阻断）。保持 **OPEN**；Owner 机器上按 3 次上限复现定性 |
| `M4-L17` | 修复在 `568b851`，需独立审核；实现者不能自签 |

## 3. 验证（实现者自验）

| 检查 | 结果 |
|---|---|
| `tsc --noEmit` | 通过 |
| Vitest（全量一次，`b9c4eb1` 工作树） | 177 文件 / 1351 例全部通过（Batch 1 时 172 / 1312）。其间 `architecture.test.ts` 两处失败已修正：`ThreadWorkspace.tsx` 超出 350 行上限（把低语接线移到 `ThreadSignals.tsx` 的 `useContextWhisper`），`review.css` 一处字面圆角改为 token |
| Playwright（全量一次） | 259 / 260；唯一失败 `@820: the side bar drawer keeps a typed search across closing and reopening`，由本批 Search 的 `Escape` 清空引起（真实回归，不是选择器问题）。修正为不绑定 `Escape` 后该 spec 文件 16 / 16 通过；未再跑全量 |
| Go：`go vet ./...`、`go build ./...`、`go test ./...`（经 `with-local-core.sh` → `6180347`） | 通过；`go.mod`/`go.sum` 已还原 |
| 打包应用 | 见 §4 |

红 / 绿重放：把本批改动或新增的 17 个 Vitest 文件叠加到 `a84f858`（父提交，`git archive` 导出到 `/tmp`，共用 `node_modules`）运行：

| 结果 | 文件 |
|---|---|
| 模块级红（新模块 / 新导出不存在） | `useIdeNavigate.test.tsx`、`diff-selection.test.tsx`、`ContextInspector.test.tsx` |
| 行为红 | `SelectionQuotes`（1/4）、`HomeSections`（2/4）、`ScmView`（3/3）、`SearchView`（2/4）、`FilesPanel`（3/11）、`ReviewDiffViewer`（2/5）、`diff`（2/6）、`sessions-model`（1/22）、`ThreadOutcome.transcript`（2/5）、`ThreadProgress`（3/3）、`ThreadSignals`（2/12）、`context-inspector`（4/9） |
| 父提交上也通过（只是随接口调整的回归更新） | `useAgentActions.test.ts`、`useEditorSelectionQuotes.test.ts` |

`ContextInspector` 只有模块级红：行为红需审核者用旧组件对照（聚焦与来源打开）。

## 4. 打包应用

探针包：`scripts/build-probe-macos.sh`（经 `with-local-core.sh` → Core `6180347`），`b9c4eb1-dirty`，2026-12-02 04:05Z；脏标记为未提交的文档与构建期间临时改写的 `go.mod`/`go.sum`。真实 WKWebView、真实 Go 适配层与 Core、本地假模型，无付费调用。

| 运行 | 结果 | 证明什么 |
|---|---|---|
| `2026-12-02T04-06-45Z-dt07-thread` | 4 / 4 | 步骤 02：Batch 1 的交付尾条回归仍通过。步骤 03（新，`INN-04`）：从交付尾条进入变更页，Core 报告的 `src/app.ts` 单行修改只标出新侧的 ` changed`，旧侧无标记；点新侧行号后意见框为 ``第 1 行 `export const app = () => 'probe changed';`: `` 并获得焦点，未发送。步骤 04（新，`CP-F09` + SCM）：Diff 头"在 IDE 中打开"切到 IDE 并打开 `app.ts`；源代码管理"全部暂存"后 **Core 的 `GitStatus`** 报告 `A  scratch.txt`、`M  src/app.ts`，组头变为"全部取消暂存" |

报告与两张缩小到 720px 宽的快照存于 [verification/runs/2026-12-02T04-06-45Z-dt07-thread](verification/runs/README.md)。

不能证明：真实键盘与鼠标路径（行号点击、"全部暂存"悬停出现、`⌘L` 摘录 Diff 选区、IDE 切换询问对话框）——本环境没有辅助功能权限，这些只有 Vitest 与 Chromium Playwright 证据，属 **MANUAL_UAT_REQUIRED**。会话检出为工作树、IDE 固定在另一检出时的询问路径没有打包证据（夹具会话在项目检出上运行）。

## 5. Finding 状态与归属

| Finding | 状态 |
|---|---|
| `CP-F08`+`INN-01`（部分，见 §2.1）、`CP-F09`+`INN-02`、`INN-04`、`INN-05`、`CP-F12`（①③④⑤）、`CP-F01` 加固 | `IMPLEMENTED` + `IMPLEMENTER_VERIFIED`；`INDEPENDENT_REVIEW_PENDING` |
| `CP-F11` 第 5 点（词级 Diff） | 随 `INN-04` 实施；同上 |
| `M2-L19` | 文档已补；`INDEPENDENT_REVIEW_PENDING` |
| `CP-F05` + `INN-03` | `BLOCKED_BY_CORE`（`CORE-REQ-19`） |
| `CP-F12` ②、`CP-F08` ②③ | `DEFERRED`（§2.1） |
| `M2-L04`、`M2-L12` | OPEN（环境无辅助功能权限，未复现） |
| `M4-L17` | `INDEPENDENT_REVIEW_PENDING`（`568b851`） |

## 6. 独立审核交接

审核范围：`a84f858..b9c4eb1` 的生产代码与测试，加 `568b851`（`M4-L17`）。审核者须未参与本批实现；建议非 Opus 模型。重点（按风险）：

1. **检出身份与读取门**（`useIdeNavigate.ts`）：检出只来自 Core 答复或摘录的检出键；读取失败时不打开；固定在另一检出时先询问；切换未完成前不把文件开进旧检出的编辑器组。对照用例：工作树会话被删除、两会话同名检出、摘录后文件修订变化。
2. **Diff 摘录**（`diff-selection.ts`、`ReviewDiffViewer.tsx` 的 `quotePath`）：只有工作区范围（新侧即磁盘文件）可摘录，暂存范围不可；芯片不伪造修订。
3. **共享上下文快照**（`context-graph-store.ts`）：会话切换竞态、8 会话上限的淘汰、聚焦只消费一次、运行结束刷新不重复读取。
4. **批量暂存**（`ScmView.tsx`）：逐文件调用中途失败时的状态与提示；忙时禁用。
5. **最终结果判定**（`thread-outcome.ts`）：只比最后一条回复；历史窗口不出卡。
6. 回归检查：`Escape` 在 IDE Search 中仍交给侧栏抽屉。
