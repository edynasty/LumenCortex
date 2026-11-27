# A2-5（交付清单）— 独立审核报告

> 审核者：`M2A5IndependentReview`（没有参与 A2-5 与 M2-L07 的实现）。
> 运行时报告的模型：`local/combo/deepseek-v4.1-flash`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-m2a5`，分支 `review/desktop-2.0-m2-a5`，起始 `37a763d`。
> 三个修复提交 `32c2a74506`（`M2A5-IR-F01`）、`a4d46fe341`（`M2A5-IR-F02`）与 `9f3f7e4b64`（`M2A5-IR-F03`）排在本报告之前。

## 1. 范围

被审核的区间是 `37a763d` 之前的四个提交：

- `1b0ea05` feat(agents): A2-5 delivery checklist（21 个文件）
- `efd49af` test(probe): m2-a5 打包应用场景（7 步）
- `4482b49` test(shell): M2-L07，模式切换的调用计数
- `37a763d` docs(agents): A2-5 设计定稿、验收、运行记录、A2-4 审核归档

改动（代码与文档，只列审核实际读过的）：

- 模型 / 读取：`frontend/src/components/review/delivery-model.ts`（新）、`useDeliveryReads.ts`（新）、`DeliveryChecklist.tsx`（新）、`useWorktreeHandoff.ts`、`WorktreeHandoffCard.tsx`
- 视图：`frontend/src/components/review/ReviewWorkspace.tsx`、`review.css`、`frontend/src/app/WorkspaceReviewRoute.tsx`、`frontend/src/components/scm/ScmWorktreeView.tsx`
- 共用文案：`frontend/src/components/inspector/check-state.ts`（新）、`task-obligation.ts`（新）、`ChecksPanel.tsx`、`TaskStatePanel.tsx`、`frontend/src/lib/i18n/app-copy.ts`
- 删除：`frontend/src/components/review/CheckSummary.tsx`
- 测试 / 原型 / 探针：`delivery-model.test.ts`、`DeliveryChecklist.test.tsx`、`frontend/design-lab/delivery-screens.lab.ts`、`scripts/ui-probe/scenarios/m2-a5/`、`frontend/src/visual-main.tsx`、`frontend/visual-tests/workspace-modes.spec.ts`
- 记录：`module-2-agents/DESIGN.md` §7 / §11 / §13、`IMPLEMENTATION.md` §10、`ACCEPTANCE.md` §7、`DESIGN_DECISIONS.md`（`RC-NEW-04`）、`FEATURE_TRACEABILITY_MATRIX.md`、`ACCEPTANCE_MATRIX.md`、`REVIEW_LEDGER.md`（`M2-L07`）、`screenshots/README.md`、`verification/runs/2026-11-27T13-55-50Z-m2-a5`

对照的契约：[DESIGN.md](../../module-2-agents/DESIGN.md) §7（含 §7.1 表格与 §7.2 布局 / 交互 / 读取）、§11 的 A2-5 行、§13 的 2026-11-27 修订；[IMPLEMENTATION.md](../../module-2-agents/IMPLEMENTATION.md) §10（含 §10.4、§10.5）；[ACCEPTANCE.md](../../module-2-agents/ACCEPTANCE.md) §7；[REVIEW_LEDGER.md](../REVIEW_LEDGER.md) 的严重度定义。工作区规则：`AGENTS.md`（前端强制规则、宽度 1440 / 1180 / 820 / 560、文案集中、图标用 Lucide、颜色用共享 token）。

没有修改：Core（`go.mod` 的 `v0.1.4` 未动，Core 源码只读）、主实现工作树 `wt/desktop-2.0-workbench`、其它审核工作树、`REVIEW_LEDGER.md`、与三个修复无关的实现文档。没有推送、合并、打标签；`frontend/wailsjs/`、`frontend/package.json.md5`、`frontend/dist/` 未提交。

**结论：PASS WITH FIXES。** 没有 P0 / P1；一条 P2（`M2A5-IR-F01`）与两条 P3（`M2A5-IR-F02`、`M2A5-IR-F03`）已复现、修复并给出红 / 绿；DESIGN §7 的四个结论词、空成立、未知与读取中、换会话与迟到回复、应用与确认、布局与展开、取代三处旧 UI 全部核对通过；`M2-L07` 的测试改动没有放松断言。七条观察项记录在 §4，未作为缺陷修复（其中原 `M2A5-IR-O02` 由设计负责人裁决升为 `M2A5-IR-F03`，见 §3；Core 侧的根因仍记在 Core 台账名下）。

## 2. 方法

1. 逐个读被审核的提交（`git show`）与它们触碰的接口：`delivery-model.ts` 全文（245 行）、`useDeliveryReads.ts`、`DeliveryChecklist.tsx`、`useWorktreeHandoff.ts`、`ReviewWorkspace.tsx`、`WorkspaceReviewRoute.tsx`、`review.css` 的交付段、`check-state.ts`、`task-obligation.ts`、`app-copy.ts` 的 `delivery*` 与共用键、`icons.ts`、`app-stub.ts` 的交付夹具、`visual-main.tsx` 与 `workspace-modes.spec.ts` 的 `M2-L07` 改动。
2. 读 Core `v0.1.4`（只读）确认每一份回报的形状：`runtime/worktree_safety.go`（`inspectWorktree` 与 `worktreeRole` 的角色、早返回与 `exists` / `dirtyFiles`）、`runtime/worktree_handoff.go`（`CanApply` 的四种拒绝与 Apply 的角色检查）、`runtime/worktree_conflicts.go`（只列 ≥ 2 个所有者、`appendOwner` 按 Kind+Path 去重）、`runtime/checks.go`（`Satisfied` 在当前指纹、`Env.Head` 为空即不在 Git）、`internal/taskstate/resolution.go`（三个 resolution 状态与义务规则）、Desktop 的绑定透传（`app.go` 的检查绑定、`internal/backend/worktree.go:143`、`internal/backend/checks.go:29`）。
3. 按 §7 的每条契约核对代码与测试：结论来源、空成立、读取失败 / 无法归属 / 读取中、没有"已验证"、换会话与迟到回复、同会话重读、应用失败与读取失败、按钮条件与确认、容器查询与内部滚动、默认展开、每行来源、取代三处旧界面。
4. 自己产生红 / 绿：三条缺陷都先写回归测试在未修代码上跑红，再最小修复跑绿（§3、§5）。
5. 核对记录：`report.json` 的 `result` 与七个步骤的 `value`、两张截图（`delivery-560-dark`、`delivery-1440-dark`）逐条对 `ACCEPTANCE.md` §7 与 `screenshots/README.md` 的说法。
6. `M2-L07`：读改动与测试；在最终树上把测试桩的事件延后，验证测试真的等待事件投递（§5 的 `M2-L07` 行）。

## 3. 发现

| ID | 严重度 | 触发 | 影响 | 复现 | 根因 | 修复提交 | 红 / 绿 | 状态 |
|---|---|---|---|---|---|---|---|---|
| M2A5-IR-F01 | P2 | 打开一个**借来的工作树**会话（Core `role: borrower`，例如在 Inspector 里点它的子 Agent 打开子会话，或子会话失败 / 归档后出现在侧栏）的"变更"视图 | "修改都已提交"一行说**未知**，理由是"工作树目录不存在"——而目录存在、属于另一个会话。DESIGN §7.1 要求这一行是**不适用**（"工作树属于另一个会话，由它交付"）。这是对真实状态的错误陈述，会让人以为工作树坏了并去找清理 / 重建 | `delivery-model.test.ts` 新增的"leaves a borrowed worktree's files to the session that owns them…"：`inspection({ role: "borrower", exists: false, dirtyFiles: undefined })` 在 `1b0ea05` 上 `1 failed | 12 passed`，收到 `unknown` / `The worktree directory does not exist`；修复后 `13 passed` | `delivery-model.ts` 的 `committed` 先测 `!inspection.exists` 再测 `role === "borrower"`；Core 的 `inspectWorktree` 对 borrower 在 stat 之前就返回（`runtime/worktree_safety.go:229`），所以 borrower 的回报里 `exists` 恒为 false、`dirtyFiles` 为空——borrower 分支永远走不到。原测试的夹具给了 `role: "borrower"` 但 `exists: true`，与 Core 的形状不符，所以没发现 | `32c2a74506` | 红在 `1b0ea05`（`1 failed`、`12 passed`）；绿在修复后（`13 passed`） | FIXED（待实现负责人复核） |
| M2A5-IR-F03 | P3 | 借来工作树（`role: borrower`）的"变更"视图或 IDE 源代码管理视图：Core 的计划不检查角色，只要工作树干净、有未应用提交、主检出干净且无重叠就报 `canApply: true`，而 Apply 对 borrower 永远返回 `ErrWorktreeBorrowed` | 清单的交接行写"N 个提交可以应用到 main"（满足）并给出**可用的**"应用"按钮，点下去必然失败；同一页面上方一行又写"工作树属于另一个会话，由它交付"。源代码管理视图的交接条同样给出这个永不成功的按钮。原为观察项 `M2A5-IR-O02`，设计负责人裁决升为缺陷（发现者修 Desktop 侧） | `delivery-model.test.ts` 新增"leaves a borrowed worktree's handoff…"：`worktree: ok(inspection({ role: "borrower", exists: false }))` + `handoff: ok(plan({ canApply: true }))` 在未修代码上 `1 failed`、`28 passed`（该次三文件合跑：`3 failed | 26 passed`/29），收到 `met` 与来源 `Core handoff plan`；`DeliveryChecklist.test.tsx` 新增"offers no Apply…"：行的 `Not applicable` 找不到（`Unable to find an element with the text: Not applicable`）；`useSourceControlPage.test.tsx` 新增"offers no Apply … in Source Control"：`expected <button …> to be null` 收到一个 Apply `<button>` | `WorktreeHandoffPlan` 没有角色检查（`runtime/worktree_handoff.go:40`），`ApplySessionWorktree` 在 `:140` 才拒绝（`ErrWorktreeBorrowed`）；清单按 DESIGN §7.1 只读 `canApply`，于是把 Core 计划的事实当成了可交付的结论 | `9f3f7e4b64` | 红在 `0cb36b3` 上（三个新测试都失败，见左栏）；绿在修复后：`delivery-model.test.ts` 15 项、`DeliveryChecklist.test.tsx` 6 项、`useSourceControlPage.test.tsx` 7 项全通过（三文件 29 / 29） | FIXED（待实现负责人复核） |
| M2A5-IR-F02 | P3 | 检查行的读取**还在进行**，或读取**失败**（Core 报错、数据库锁、工作区不可读） | 该行的来源写着"Core 检查结果 · 不在 Git 中，结果不会被接受"——这是 Core 对工作区的一个**结论**，此时并没有任何回报支持它；失败时同一行还会同时说"读取失败"与"不在 Git 中"，自相矛盾。DESIGN §7.1 只允许在 Core 回答之后、`env.head` 为空时写这句 | `delivery-model.test.ts` 新增的"names the check results report, not a workspace outside git…"：`loading` 状态下 `checks.source` 在未修代码上是 `Core check results · not in git, results are not accepted`（`1 failed`、`13 passed`）；修复后 14 项全绿 | `checks()` 把 `labels.deliverySourceChecksNoGit` 当作 `item()` 的**默认**来源；`item()` 在读取中与读取失败时原样保留默认来源，只有成功的决定才会覆盖它 | `a4d46fe341` | 红在 `32c2a74506` 上（`1 failed`、`13 passed`）；绿在修复后（`14 passed`） | FIXED（待实现负责人复核） |

三行按发现次序排列（F03 原为观察项 O02，设计负责人裁决后升为缺陷，见 §4 的说明）。三条都不是协议本身的问题：F01 是分支顺序与一份与 Core 形状不符的夹具，F02 是一个默认值被当成了结论，F03 是 Core 计划不检查角色而 Desktop 只读 `canApply`。严重度按台账定义：F01 在普通路径（打开子 Agent 会话）给出错误结论与错误理由，记 P2；F02 只在读取中 / 失败时的一行来源上错，记 P3；F03 给出一个必然失败的按钮，点一次就失败、没有数据损失，记 P3。

### 3.1 M2A5-IR-F01 的细节

Core（`runtime/worktree_safety.go`，只读）：

```go
role, owner, reason, err := e.worktreeRole(ctx, sessionID, identity)
out.Role, out.Owner, out.Uncertain = role, owner, reason
if role == WorktreeBorrower {
    return out, nil // a borrower never touches the disk
}
```

borrower 在 `os.Stat` 与 `GitWorktreeStatus` 之前返回，因此 `exists` 保持零值 `false`、`dirtyFiles` 为 `nil`。Core 自己的 `worktree_safety_test.go:244` 只断言 `Role` 与 `Owner`，不断言 `exists`。

Desktop 在 `1b0ea05` 的 `committed`：

```ts
if (inspection.role === "uncertain" || inspection.uncertain) { … }
if (!inspection.exists) return { conclusion: "unknown", text: labels.deliveryWorktreeMissing };
if (inspection.role === "borrower") return { conclusion: "na", text: labels.deliveryBorrowed };
```

`borrower` 永远到不了。修复（`32c2a74506`）把它移到 `exists` 之前并写清理由：

```ts
if (inspection.role === "borrower") return { conclusion: "na", text: labels.deliveryBorrowed };
```

原来的 `role: "borrower"` 测试（`exists: true`）保留，新增的测试用 Core 的真实形状（`exists: false`、没有 `dirtyFiles`），于是红 / 绿都对得上。

### 3.2 M2A5-IR-F02 的细节

`checks()` 在 `1b0ea05`：

```ts
return item("checks", labels.deliveryChecks, labels.deliverySourceChecksNoGit, sources.checks, …)
```

`item()` 的行为是：`loading` 返回 `{ conclusion: null, text: 读取中, source }`；`error` 返回 `{ conclusion: "unknown", text: 读取失败：…, source }`。两者都用传入的默认来源，只有成功的 `decide` 才会给出 `decision.source`。所以在首帧（读取中）与失败时，行上写着 Core 对工作区的判断，而 Core 没有说过那句话。

修复（`a4d46fe341`）：新增文案 `deliverySourceChecksBase`（中文"Core 检查结果"，英文"Core check results"），作为默认来源；`decide` 成功时仍写 `Core 检查结果 · HEAD <7 位>`，`env.head` 为空时仍写"不在 Git 中，结果不会被接受"。文案测试（`delivery*` 中没有 verif / 已验证）扫描新键，仍通过。

## 4. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 处置 / 建议 |
|---|---|---|---|
| M2A5-IR-O01 | P3 | DESIGN §7.1 的行标题是"可以应用到主检出"，界面是"可以应用到主工作区"（`deliveryHandoff`，中英各一处）；`ACCEPTANCE.md` §7 也用"主工作区"。界面内部是一致的（交接条、确认框、`handoffTargetDirty` 都用"主工作区"），只有设计文档用了另一个词 | 建议把 DESIGN §7.1 / §7.2 的"主检出"改为界面已用的"主工作区"（改文档，不改界面）；若坚持"主检出"，则要连同交接条与确认框一起改，不在本次范围 |
| M2A5-IR-O02 | P3（Core 侧；已升为 `M2A5-IR-F03`） | 设计负责人裁决把这条升为缺陷 `M2A5-IR-F03`（Desktop 侧已修：清单与源代码管理的交接条都不再给 borrower 应用按钮）。**Core 侧的根因仍在**：`WorktreeHandoffPlan`（`runtime/worktree_handoff.go:40`）不检查工作树角色，借来的工作树仍会得到 `CanApply = true`，而 `ApplySessionWorktree` 在 `:140` 拒绝（`ErrWorktreeBorrowed`）。Desktop 现在按检查的角色挡住，但任何其他宿主（或以后的新界面）读到这份计划仍会被误导 | 推荐记入 Core 台账：`WorktreeHandoffPlan` 要么按角色拒绝（`BlockedReason = "session borrows its worktree from another session"`），要么返回 `CanApply=false`；本审核不能改 Core，只改了 Desktop 侧的两处 |
| M2A5-IR-O03 | P3 | `WorktreeConflicts` 在一次"变更"视图打开时被读两次：`useReviewState.refresh`（供 SCM / 变更视图自己的横幅）与 `useDeliveryReads`（供清单）各一次；点清单刷新时是三次（含 `review.refresh` 的重新读）。两次是两个快照，清单的"没有冲突"与别处的横幅可能短暂不一致 | 不是错误（每行仍只来自一份 Core 回报）。后续可让变更视图复用同一份冲突读取；A2-5 不为此改结构 |
| M2A5-IR-O04 | P3 | 点一次清单的刷新按钮会发出**两轮**五项读取：先 `refresh()` 的 nonce，再 `onRefreshView()` 引起的 `revision` 递增（同一个 effect 依赖两者）。第一轮的回复通常在第二轮开始时被丢弃。一次点击 → 最多十次 Core 读取（加交接计划） | 无害但浪费；若要收敛，可让清单的刷新只依赖 `revision`（`review.refresh` 之后），或合并两个计数器。记录，不在本次改 |
| M2A5-IR-O05 | P3 | 应用失败后，`applyError` 不会被之后一次成功的**读取**清掉（`refresh()` 成功只写 `plan` / `readError` / `loading`），行下的 `role="alert"` 一直留到下一次应用 | DESIGN 没有要求清除；留给 Owner 决定是否"读到新计划就收起上一次失败"。记录 |
| M2A5-IR-O06 | — | 确认框的 `confirmOpen` 是 `HandoffApplyButton` 的内部状态，不按会话打标签；若在确认框打开时换了会话，且两边都有提交，点确认会应用**新会话**的提交 | 今天走不到：`Dialog` 的 `modal-layer` 覆盖整窗，且 `useWorkspaceCommands.run` 在 `modalOpen()` 时只放行命令面板与设置（`app/useWorkspaceCommands.ts:412`），所以换会话的鼠标与快捷键路径都被挡住。记录在此，供以后改动这条规则时一并处理（最省事的是给 `HandoffApplyButton` 一个 `key={sessionId}`） |
| M2A5-IR-O07 | — | 提取 `checkState` 时，"Core 报告 satisfied 但没有 deciding"的行为从"尚未运行"变成"当前状态已满足"；Core 的 `SatisfiedAll` 对每个 satisfied 都返回非空的 deciding（`evaluator/run.go:141`），所以界面上没有可观察的变化。删掉的 `CheckSummary` 两项测试（Core 的判定、四项状态）已在 `delivery-model.test.ts`（同一组四项检查）重新覆盖 | 不是缺陷；记录以便知道旧测试为什么不见了 |
| M2A5-IR-O08 | — | 记录与实现一致：`report.json` 的 `result` 是 `pass`，步骤 2–7 的 `value.pass` 全为 true（步骤 1 是重载步骤，没有 `pass` 字段）；步骤 3 的计数、文本、来源、7 位前缀与 `applyDisabled`，步骤 7 的计数、`已应用` 状态行、没有按钮、确认框关闭，都与 `ACCEPTANCE.md` §7 的说法一致。本次审核给 `delivery-model.test.ts` 增加三条回归、给 `DeliveryChecklist.test.tsx` 增加一条，`ACCEPTANCE.md` §7 与 `IMPLEMENTATION.md` §10 的测试数随之改为 15 项与 6 项 | 不是缺陷 |

## 5. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 类型 | `cd frontend && npx tsc --noEmit` | 退出码 0（修复前一次，修复后一次） |
| 单元 / 组件（定向，修复前） | `npx vitest run src/components/review src/components/inspector src/app` | **43 文件 / 287 项通过** |
| 单元 / 组件（定向，修复后） | 同上 | **43 文件 / 289 项通过**（新增 2 项回归） |
| 单元 / 组件（全量，修复前） | `npx vitest run` | **124 文件 / 903 项通过**（14.3 秒） |
| 单元 / 组件（全量，F01 / F02 之后） | 同上 | **124 文件 / 905 项通过**（23.2 秒） |
| Playwright（变更 / 差异 / 模式切换） | `npx playwright test -c playwright.review.config.ts -g "changes｜Changes｜diff｜switch asks nothing"`（自带 vite 端口 `34119`） | **11 通过 / 0 失败**（16.8 秒），含 `changes @560 / @820 / @1180 / @1440 / @1568` 的裁切检查与 `a switch asks nothing of Core`（4.2 秒） |
| Playwright（全量，第一次） | `npx playwright test -c playwright.review.config.ts` | **214 通过 / 0 失败**（4.1 分钟，Chromium、1 worker）。这一跑与两个修复的落地重叠（vite 热更新可能在后半段用了修复后的代码），因此修复后又在最终树上重跑一次 |
| Playwright（全量，F01 / F02 之后，最终树） | 同上 | **214 通过 / 0 失败**（3.8 分钟） |
| M2A5-IR-F01 红 / 绿 | `npx vitest run src/components/review/delivery-model.test.ts` | 红在 `1b0ea05` 的模型上：`1 failed`、`12 passed`（收到 `unknown` / `The worktree directory does not exist`）；绿在 `32c2a74506` 上：`13 passed` |
| M2A5-IR-F02 红 / 绿 | 同上 | 红在 `32c2a74506` 上：`1 failed`、`13 passed`（来源是 `… outside git …`）；绿在 `a4d46fe341` 上：`14 passed`（F03 之后该文件 15 项） |
| M2A5-IR-F03 红 / 绿 | `npx vitest run src/components/review/delivery-model.test.ts src/components/review/DeliveryChecklist.test.tsx src/components/scm/useSourceControlPage.test.tsx` | 红在 `0cb36b3` 上：**3 failed / 26 passed**（29 项）——模型 `met` / 来源 `Core handoff plan`；清单行找不到 `Not applicable`；源代码管理 `expected <button …> to be null` 收到 Apply 按钮。绿在 `9f3f7e4b64` 上：同一命令 **29 / 29** |
| 单元 / 组件（F03 之后，定向四目录） | `npx vitest run src/components/review src/components/inspector src/app src/components/scm` | **45 文件 / 301 项通过**（5.0 秒） |
| 单元 / 组件（全量，F03 之后） | `npx vitest run` | **124 文件 / 908 项通过**（14.1 秒） |
| Playwright（F03 之后，变更视图） | `npx playwright test -c playwright.review.config.ts -g "changes\|Changes"`（自带 vite 端口 `34119`） | **6 通过 / 0 失败**（8.5 秒）：`changes @1568 / @1440 / @1180 / @820 / @560` 与"Conversation, Changes, then Back and Forward" |
| `M2-L07` 断言强度与红 / 绿 | 读 `4482b49` 的 diff；把 `visual-main.tsx` 的事件延后改成 2000 ms，先跑**旧测试体**（`4482b49^` 的 `workspace-modes.spec.ts`），再跑当前测试体；两次都把文件还原 | 断言没有放松：切换后仍要求 `toEqual([])`，终端仍要求 `toEqual(["TerminalResize"])`。`quiet()` 只在"连续两个 250 ms 窗口没有调用"时返回，最多等 40 轮（10 秒）；等得更久只会**多**抓到调用，不会少。**红**（旧测试体 + 2000 ms）：`1 failed`，终端计数得到 `["TerminalResize", "GetState", "GetLSPStatus", "MessagePage", "GetWorkflowSummary", …]` 共 14 项——启动事件引起的 13 次读取落在了"更高的终端"那一步的固定 300 ms 计数里（实现者的红落在切换那一步，机制相同）。**绿**（当前测试体 + 同一个 2000 ms）：`1 passed`（6.2 秒）；把桩改回 400 ms 后全量 214 项通过 |
| 打包应用探针（只读核对，未重跑） | — | `report.json`：`result` = `pass`，步骤 2–7 `value.pass` 全 true；步骤 3 `counts` = "未满足 3 · 不适用 2"、`applyDisabled: true`、`verifiedWord: false`；步骤 7 `counts` = "满足 2 · 不适用 3"、`handoff` = "没有待应用的提交"、`note` 以"已应用"开头、`applyButton: false`、`dialogGone: true`。逐条对 `ACCEPTANCE.md` §7 |
| 原型截图 | `docs/desktop-2.0/module-2-agents/screenshots/delivery-1440-dark.png`、`delivery-560-dark.png` 目视 | 1440：五行各一行，来源在右（`Core 工作树检查` / `Core 冲突检测` / `Core 交接计划` / `Core 检查结果 · HEAD 5f3c2a9` / `Core 任务状态`），未满足两行展开，计数"满足 3 · 未满足 2"，"运行中，结论会变化"，应用按钮在交接行。560：来源换到结论下方（容器查询 ≤ 559），清单在自己的高度内滚动（第五行在折叠线下），展开与计数同上 |
| Go | — | 没有改 Go，未跑 `go build` / `go vet`；Core 只读 |

逐条契约的结论：

| must-examine | 结论 | 依据 |
|---|---|---|
| 每项结论只来自对应的 Core 回报 | 通过（F02 / F03 修正后） | `committed` ← `InspectSessionWorktree` / `SessionGitStatus`；`conflicts` ← `WorktreeConflicts`（只列 ≥2 个所有者，`appendOwner` 去重）；`handoff` ← `WorktreeHandoffPlan`，借来工作树时改由 `InspectSessionWorktree` 的角色决定（来源也写它）；`checks` ← `GetSessionChecks`（`satisfied` 是当前指纹的判定，Core 对不在 Git 的工作区从不判 satisfied）；`obligations` ← `GetTaskState`（`resolution` / `obligations` / `evidenceError`）与会话状态。测试 `delivery-model.test.ts` 的每一项各喂一份报告；探针步骤 3 的来源列与 Core 的报告逐行对应 |
| 空成立说"不适用"，不说"满足" | 通过 | 没有必需检查（`deliveryChecksNone` / `…NoneOptional`）、没有待应用提交且不脏（`deliveryHandoffNothing`）、会话仍 `created`（`deliveryNotStarted`）、已放弃（`deliveryResolvedDropped`）、借来的工作树（F01 / F03 修好后，committed 与交接两行）都是 `na`。`WorktreeHandoffPlan` 对零提交一定返回 `CanApply=false`，所以"0 个提交可以应用"的假满足不可达；`dropped` 与 `created` 在模型里先于读取判断 |
| 读取失败 / 无法归属 → 未知并写出原因；读取中无结论 | 通过 | 五项读取各自 settle；`error` 只让该项 `unknown` 并写 `presentError` 后的原因；`uncertain` 写 Core 的原始 reason；`loading` 的 `conclusion` 为 `null`，计数不数它。`DeliveryChecklist.test.tsx` 断言同一会话重读失败后从"满足"变"未知"，并写 Core 的字符串 |
| 没有"已验证" | 通过 | 文案测试扫描全部 `delivery*` 键（中英）不含 `verif` / `已验证` / `验证通过`；组件里没有写死的文字；清单显示的 `checksSatisfied` / `handoffApplied` 等共用键也不含验证措辞；探针步骤 3、7 在清单全文上做同样的检查，结果为 false |
| 换会话不显示上一个会话的结论；迟到回复丢弃；同会话重读保留 | 通过 | `useDeliveryReads` 把结论按 `runtimeKind:sessionId` 打标签，键不匹配时返回全加载；effect 清理置 `live=false`，迟到回复被丢；同键重读从上一份继续。`useWorktreeHandoff` 的 `update` 用 `current.current` 挡掉别会话的回复，`mine` 只在会话匹配时返回。组件测试两项（换会话、同会话重读失败）；探针步骤 3–7 的刷新路径 |
| 应用失败与读取失败分开；按钮条件；确认 | 通过 | `readError` 只把交接行变未知；`applyError` 写在行下的 `role="alert"`，行结论仍是应用前的计划（组件测试"writes a failed Apply …"）。按钮只在 `plan.commits.length > 0` 时出现，`enabled = canApply && !loading && !readError`，`busy` 含运行中与编辑器忙；借来的工作树不给按钮（F03，清单与源代码管理两处）；`HandoffApplyButton` 先开确认框，确认后才调 `apply`（组件测试与探针步骤 5–6 的真实点击） |
| 布局：559px 容器查询、40% 内部滚动、未满足 / 未知默认展开 | 通过 | `review.css` 的 `.delivery { container: delivery / inline-size; max-height: 40%; overflow-y: auto }` 与 `@container delivery (max-width: 559px)`；行 `min-height: 30px`；展开按钮带 `aria-expanded` / `aria-controls`，默认 `open[entry.id] ?? (unmet ‖ unknown)`。`changes @560` 的裁切检查与两张截图 |
| 每行写出源；不在 Git 时的措辞 | 通过（F02 / F03 修正后） | 五项都有来源；检查行成功时写 `HEAD <7 位>`，`env.head` 为空时写"不在 Git 中，结果不会被接受"；读取中 / 失败时写"Core 检查结果"（F02 之前这里错）；借来工作树的交接行写"Core 工作树检查"（F03：结论来自检查的角色，不是计划） |
| 取代该视图的三处旧界面，SCM 保留交接条 | 通过 | `ReviewWorkspace` 不再渲染 `WorktreeHandoffCard`（该视图）、冲突横幅与 `CheckSummary`；`ScmChangesView` / `ScmWorktreeView` 仍用交接条，并把读取 / 应用失败的一句话交给它。`CheckSummary.tsx` 已删除，`rg` 无引用；`.review-checks` / `.review-check*` 的样式与它一并删除（`.review-conflicts` 留给 SCM 的横幅） |
| 读取时机 | 通过 | 打开（挂载 effect）、换会话（effect 重跑 + 键打标签）、视图刷新（`revision`，暂存 / 提交 / 还原 / 推送之后）、运行开始与结束（`running`）、应用之后（`onAfterApply` → `review.refresh`）、点刷新（nonce + 交接计划 + 视图）都覆盖；不轮询（探针步骤 4 在经 Core 清理两边后清单仍是上一次的结论） |

## 6. 限制（本审核未能证明的）

- **打包应用探针没有运行**：按指示最多两次，但共享屏幕与输入被其它会话占用（工作树 `wt/desktop-2.0-workbench` 的 vite 服务在 `34115` / `34116` / `34126` 上运行，我没有去抢）。A2-5 的打包证据仍是实现负责人的归档运行（`2026-11-27T13-55-50Z-m2-a5`，7 / 7）；本审核只核对了它的 `report.json`、快照与截图，没有独立复现真实鼠标点击刷新、应用与确认。
- **M2-L07 的红**：实现负责人的红是把桩的事件延到 1500–2100 ms 后原测试失败（落在切换计数）。本审核把桩延到 2000 ms、用 `4482b49^` 的旧测试体，也复现了失败——读到的 13 次启动读取落在"更高的终端"那一步（那一步的断言更窄，先失败）。机制相同，具体落到哪一步取决于时序。**绿**：同一个 2000 ms 下当前测试体通过。没有在打包应用或真实 WKWebView 上验证（这条本来就是 Chromium 桩测试）。
- **真实键盘 / VoiceOver / 减少动态效果**：只有 jsdom 组件测试与 Chromium 夹具；`ACCEPTANCE.md` §7 的 `OWNER_CHECK` 清单（`Tab` 到展开按钮、`Space` / `Enter` 展开、VoiceOver 读出结论词与来源、减少动态效果、560 窗口的来源可读性、状态行是否只留第一行）没有被本审核推翻，也没有被本审核执行。
- **Core 侧**：没有构造真实的多 Agent / 借来工作树会话；F01 的根因由 Core 源码与 Desktop 的透传（`internal/backend/worktree.go:143` 原样返回 Core 的结构）证明，界面结果由模型测试复现，没有在打包应用里点开一个 borrower 会话。`M2A5-IR-F03` 的 Core 根因（计划不检查角色）同理，只由 Core 源码比对得出；Desktop 侧的修复由模型与两个组件测试证明（清单与源代码管理），没有在打包应用里看那张交接条。
- **全量 Playwright 与修复**：全量在修复前跑过一次（214 / 214，4.1 分钟）；F01 / F02 之后在最终树上又跑一次（214 / 214，3.8 分钟）。三个修复只改模型的分支顺序、一个默认来源与文案、以及 `canApply` 之外的角色判断，所有 spec 都不直接断言这些字符串，但 F01 / F02 后的那次重跑仍以最终树为准；F03 之后按指示只跑了 `-g "changes|Changes"` 的 6 项。
- **记录数字**：`ACCEPTANCE.md` §7 的"13 场景 / 167 步"回归、`ACCEPTANCE_MATRIX.md` 的 40 / 10 / 8 / 1 / 86 = 145 统计没有核对（属于别的运行记录，不在本次范围）。

## 7. 提交

| 提交 | 内容 |
|---|---|
| `32c2a74506` | `M2A5-IR-F01`：`delivery-model.ts` 把 borrower 的判断移到 `exists` 之前，`delivery-model.test.ts` 用 Core 的真实形状加回归（红 / 绿见 §3.1） |
| `a4d46fe341` | `M2A5-IR-F02`：`delivery-model.ts` 与 `app-copy.ts`（`deliverySourceChecksBase`）让读取中 / 失败时只写"Core 检查结果"，`delivery-model.test.ts` 加回归（红 / 绿见 §3.2） |
| `9f3f7e4b64` | `M2A5-IR-F03`：`delivery-model.ts` 让借来工作树的交接行为不适用（来源写"Core 工作树检查"），`DeliveryChecklist.tsx` 不给应用按钮，`WorktreeHandoffCard.tsx` / `ScmWorktreeView.tsx` 让源代码管理的交接条同样不给（`borrowed`）；`delivery-model.test.ts`、`DeliveryChecklist.test.tsx`、`useSourceControlPage.test.tsx` 三条回归（红 / 绿见 §3、§5） |
| 本报告 | `REVIEW.md`；`ACCEPTANCE.md` §7 与 `IMPLEMENTATION.md` §10 的测试数由 12 改为 15（模型）、5 改为 6（清单；含三条独立审核回归） |

摘入后请一并更新：`REVIEW_LEDGER.md` 的 `M2-L07` 行（独立复核结论）与模块 2 的 A2-5 独立审核表、`ACCEPTANCE.md` §7 末尾的"独立审核：INDEPENDENT_REVIEW_PENDING"、`IMPLEMENTATION.md` §10.4 的修正清单（F01 / F02 / F03）、`FEATURE_TRACEABILITY_MATRIX.md` / `README.md` 的 A2-5 审核状态；`M2A5-IR-O02` 的 Core 侧根因（`WorktreeHandoffPlan` 不检查角色）建议进 Core 台账（本审核不能改 Core）。
