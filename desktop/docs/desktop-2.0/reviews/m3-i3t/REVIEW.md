# I3-T（工作树系留 `INN-TETHER`）与随附四项修正 — 独立审核报告

> 审核者：`I3TReview`（没有参与 I3-T 与随附四项修正的任何实现；`M2A6-V-F01` 的复核也由本审核承担，其作者不是本审核）。
> 运行时报告的模型：`combo/deepseek-v4.1-flash`（会话记录头为 `local/combo/deepseek-v4.1-flash`；本次运行不接受图像输入，所有观感结论都是测量值）。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-i3t`，分支 `review/desktop-2.0-i3t`，起始 `049cda7`。
> 一个修复提交 `6fdfc66`（`I3T-IR-F01`）排在本报告之前。

## 1. 范围

被审核的提交（都是 `049cda7` 的祖先）：

- `cf2cae6` Go 适配：会话作用域的 `SearchText` / `FindFiles` / `RevealInFinder` / `TerminalStart`（`app.go`、`app_inspector.go`、`internal/backend/runtime.go`、`files.go`、`app_inspector_test.go`、`internal/backend/worktree_test.go`）
- `3cbd061` 系留主体：Store（`workbench/store/types.ts`、`ide-reducer.ts`、`reducer.ts`、`persistence.ts`）、解析（`app/hooks/useTether.ts`）、调用面（`components/ide/checkout-endpoint.ts`）、检出段（`CheckoutSegment.tsx`）、消费者（`useCheckoutStatus`、`ExplorerView`、`SearchView`、`ScmView`、`editors.tsx`、`EditorArea`、`EditorTabs`、`IdeSideBar`、`CommandPalette`、`useIdeController`）、终端（`TerminalPanel.tsx`、`inspector.css`）、外壳（`WorkspaceChrome`、`WorkspaceLayers`、`LabTitleRow`）、文案与桥接（`app-copy.ts`、`bridge.ts`、`types.ts`）、测试与视觉夹具
- `37087d0` `M3-L05`（工作树根的 `.git` 指针文件）与 `M3-L06`（新终端拿键盘、启动期间输入排队）
- `fb9ef76` `M3-L04`（`SkillsPanel.test.tsx` 等正文到达）
- `d097c15` 探针场景 `scripts/ui-probe/scenarios/m3-tether/`（只读，未运行）
- `b6c7487` `M3-L07`（菜单选中项画对勾）与 `M3-L08`（终端标签的项目检出图标）
- `9812546` `M2-L13`（503 行测试的显式时限）
- `d863c3f` 的 `M2A6-V-F01` 部分：`frontend/src/components/thread/ApprovalCard.tsx` 与其测试（"确认并继续"只在只剩一个人工闸门时出现）
- 验收文档提交 `02e1ac2`（`ACCEPTANCE.md` §5、`IMPLEMENTATION.md` §5、截图 README、台账只读核对）

对照的契约：[DESIGN.md](../../module-3-ide/DESIGN.md) §4（4.2–4.12）、[LC_DESKTOP_ACCEPTANCE_CRITERIA.md](../../LC_DESKTOP_ACCEPTANCE_CRITERIA.md) §3.6 的 `AC-I-32`–`AC-I-39`、[ACCEPTANCE.md](../../module-3-ide/ACCEPTANCE.md) §5、[IMPLEMENTATION.md](../../module-3-ide/IMPLEMENTATION.md) §5、[screenshots/README.md](../../module-3-ide/screenshots/README.md) 的"工作树系留"、[REVIEW_LEDGER.md](../REVIEW_LEDGER.md) 的 `M3-L04`–`M3-L08` / `M2-L13` / `M2A6-V-F01`、[DESIGN_SYSTEM.md](../../DESIGN_SYSTEM.md) 的组件状态表、[AGENTS.md](../../../../AGENTS.md)。

没有修改：Core（`go.mod` 的 `v0.1.4` 未动，只读）、主实现工作树、其它审核工作树、`REVIEW_LEDGER.md`、`IMPLEMENTATION.md`、`ACCEPTANCE.md`、`DESIGN.md`。没有推送、合并、打标签；`frontend/dist/.keep`、`frontend/wailsjs/`、`frontend/package.json.md5` 未改动。审核用的临时 Playwright 配置与测量脚本在提交前已删除。

**结论：PASS WITH FIXES。** 没有 P0 / P1；一条 P3（`I3T-IR-F01`，切换项目后 IDE 的第一次读取与新终端仍经上一个项目的会话发出，Core 会拒绝）已复现、修复并给出红 / 绿。`AC-I-32`–`AC-I-38` 逐条核对通过（`AC-I-39` 为 N/A，触发条件未到）；`AC-I-32` 的"每个检出调用都落在正确的桥接函数上"本审核用一次性的路由测量独立证明（§5）。实现负责人的三条红 / 绿（`M3-L06`、`M3-L07`、`M2A6-V-F01`）由本审核独立复现，数字一致。`d097c15` 探针的断言确实证明了 `ACCEPTANCE.md` §5 对它声称的内容，两处"未覆盖"也如实写着。八条观察项记录在 §4，未作为缺陷修复。

## 2. 方法

1. 逐个读被审核的提交（`git show`）与它们触碰的接口：`useTether.ts`、`checkout-endpoint.ts`、`CheckoutSegment.tsx`、`TerminalPanel.tsx`、`ContextMenu.tsx`、`ApprovalCard.tsx`、`ide-reducer.ts`、`reducer.ts`、`persistence.ts`、`types.ts`、`useCheckoutStatus.ts`、`ExplorerView.tsx`、`SearchView.tsx`、`ScmView.tsx`、`editors.tsx`、`useIdeController.ts`、`WorkspaceChrome.tsx`、`useWorkbenchRoute.ts`、`useTerminalDock.ts`、`useDirTree.ts`、`store.ts`、`internal/backend/files.go`、`runtime.go`、`app.go`、`app_inspector.go`、`terminal.go`；以及 Core `v0.1.4` 的 `runtime/repository.go`、`internal/repository/listing.go`、`internal/repository/service.go`、`runtime/worktree.go`（只读，确认会话作用域调用的限定与 `owner` 的来源）。
2. 读契约与邻居：DESIGN §4 全节、`AC-I-32`–`AC-I-39` 的定义、ACCEPTANCE §5、IMPLEMENTATION §5、截图 README、台账五行、`DESIGN_SYSTEM.md` 的菜单例外、`AGENTS.md` 的前端/后端规则。
3. 按 DESIGN §4 的每条规则核对代码与测试，并自己用 Chromium 夹具量：检出段在 560 / 820 / 1440 × 深浅下的宽度与裁切、模式标记的显隐、命令中心与标题行右缘的关系、资源管理器标题、终端标签与"≠ IDE"、菜单的选中 / 悬停画法、键盘可达（`Enter` / `Space` / `↑↓` / `Esc`）、以及"两个检出各自的编辑器 + 重载后恢复"的整条流程。全部是数值（`getBoundingClientRect`、`scrollWidth`/`clientWidth`、`getComputedStyle`、`elementFromPoint`），没有看图。
4. 三条实现负责人声称的红 / 绿自己产生：先临时把组件换回旧提交的版本、跑、再从 `HEAD` 还原（`git checkout HEAD -- <file>`），命令与结果照抄在 §5。
5. 用一次性的 jsdom 实验确认"项目切换时 store 在 layout effect 里载入、而终端在 passive effect 里启动"的时序，再据此写出 `I3T-IR-F01` 的红测试。
6. 核对记录：`verification/runs/2026-11-27T17-23-35Z-m3-tether/report.json` 的十步 `value` 与 `pass`、`ACCEPTANCE.md` §5 的每一句声称、七张夹具原型的尺寸与区域亮度（判断主题与"警告图标在图上"，不看图）。
7. 全量验证在最终树上跑一遍：`tsc`、Vitest、Playwright（本审核自己的临时配置、自有端口）、`vite build`；Go 的 `go build` / `go vet` / `go test`。

## 3. 发现

| ID | 严重度 | 触发 | 影响 | 复现 | 根因 | 修复提交 | 红 / 绿 | 状态 |
|---|---|---|---|---|---|---|---|---|
| I3T-IR-F01 | P3 | 项目 A 的 IDE 系留在一个工作树（跟随或固定，`ide.checkout` 是工作树、`checkout.session` 是 A 的会话），终端面板开着（任一工作区），然后打开项目 B | 打开 B 的那一帧里 `workspace` 已经是 B，但 `workbench` 还是 A 的状态（`useWorkbenchRoute` 在 **layout** effect 里 `workbench.load`，晚于这次渲染）。`TerminalPanel` 的启动 effect 只依赖 `workspace`，于是它用 A 的 `SessionTerminalStart` 起新 shell：Core 在 B 的工作区里查不到 A 的会话，终端显示"无法启动"并停在那里，要手动按"新建终端"才恢复；同一帧的 `useCheckoutStatus` 也经 A 的会话读状态，源代码管理可能闪一次读取错误（下一次渲染自愈） | `frontend/src/app/hooks/useIdeController.test.tsx`（新）：把控制器渲染成"项目 B + 仍是 A 的状态（A 系留在 `/wt/a`）"，`result.current.checkout.key` 在未修复时是 `/wt/a`（红：`expected '/wt/a' to be ''`），修复后是 `""`，且 `endpoint.startTerminal(80,24)` 走 `TerminalStart("")` 而不是 `SessionTerminalStart("s-a")` | `useIdeController` 把"渲染所用的项目"和"store 里载入的项目"当成同一件事：I3-T 之后，每个检出调用都带会话 id，陈旧的渲染不再是无害的（I3-T 之前它们是项目作用域的，后端已经切到新工作区） | `6fdfc66` | 红：`npx vitest run src/app/hooks/useIdeController.test.tsx` → **1 failed / 1 passed**；绿：**2 / 2** | 已修复 |

严重度按台账定义：F01 需要"上一个项目的 IDE 系留在工作树 + 终端开着"这个具体状态，症状是一次失败的终端启动（一次点击即可恢复）与一次可能被看见的读取错误，不写入任何东西，记 P3。

### 3.1 I3T-IR-F01 的细节

`useWorkbenchRoute`（`frontend/src/app/hooks/useWorkbenchRoute.ts`）在 `useLayoutEffect` 里 `workbench.load(workspace)`；`useIdeController` 在同一个组件的**渲染期**从 `workbenchState` 取 `ide.checkout` 并 memo 出 `endpoint`。项目切换时：

1. 渲染：`workspace = B`，`workbenchState` 仍是 A（store 还没载入 B），`endpoint` = A 的检出（工作树 → `checkoutEndpoint({key:"/wt/a", session:"s-a"})`）。
2. layout effect：`workbench.load("/b")` → `notify()` → 排一次渲染。
3. passive effect（`TerminalPanel` 的启动 effect，依赖 `[workspace, workspaceOpen, generation, fit]`）：用第 1 步的 `start`，即 `SessionTerminalStart("s-a")`。`start` 不在依赖里（设计如此："运行中的 shell 不跟着走"），所以这次启动不会被纠正。
4. 重渲染：store 已是 B，`endpoint` 变，但启动 effect 不再跑。

一次性的 jsdom 实验（与应用的形状相同：父组件在 layout effect 里 `store.load`，子组件在渲染期从 store 派生值、在 passive effect 里使用它）确认了这个顺序：子组件的 effect 先看到旧检出（`B:/wt/a`），再看到新的（`B:project`）。`TerminalPanel` 只跑一次，因此留在旧的那个上。

修复（`useIdeController`）：

```ts
// The workbench state belongs to the project it was loaded for, and the render that first sees a new
// project still carries the previous one (useWorkbenchRoute loads the store in a layout effect, after
// this render). Until the store holds this project the IDE works on the project checkout: no read and
// no shell goes through another project's session, which Core would refuse. One frame, no call out.
const loaded = workbench.project() === workspace;
const checkout = loaded ? ide.checkout : PROJECT_CHECKOUT;
```

`checkout` 与 `endpoint` 一起被替换，所以同一帧里终端标签（`WorkspaceChrome` 的 `terminalCheckout` 由 `ide.checkout` 派生）与它实际启动的目录一致，`useCheckoutStatus` 也不会经另一个项目的会话读状态。一帧之后 `workbench.project()` 已经是 B，一切照旧；应用启动时 store 的 `project` 还是 `""`、`ide.checkout` 本来就是初始的 `PROJECT_CHECKOUT`，所以启动路径没有任何变化。

## 4. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 建议 |
|---|---|---|---|
| I3T-IR-O01 | — | `useTether` 返回的 `resolving` 从来没有消费者（`rg resolving` 只命中 `useTether.ts` 与 `IdeSideBar.test.tsx` 的假对象）。DESIGN §4.8 的"解析中显示正在读取…"是**菜单**的读取状态，由 `CheckoutSegment` 的 `choices === null` 单独实现 | 删掉 `resolving`（状态与六处 `setResolving`）或把它接到检出段（例如解析中给模式标记一个 `aria-busy`）。不是行为缺陷，记录以便清理 |
| I3T-IR-O02 | — | `SessionCheckoutRoot` 对"kind=worktree 但 `path` 为空"的会话回落到**项目检出**（`files.go`：`if identity.Kind == RuntimeWorktree && identity.Path != ""`，否则 `WorkspacePath()`）。JS 侧 `checkoutOf` 对同样情形返回项目检出，两边一致；Core 总会给工作树写 path，所以走不到。但"工作树的终端目录回落到项目根"与 DESIGN §4.5 的"目录取自 Core 的会话运行时"字面不符 | 把回落改成报错（`kind == worktree && path == ""` → 错误），或加一行注释说明这是不可达的防御分支 |
| I3T-IR-O03 | — | `checkoutEndpoint` 用 `session === ""` 判断"项目检出"，而不是 `key === ""`。两者由不变量 IDE-9 绑定（`(key==="")!==(session==="")` 即报错），所以现状正确；但若哪天有代码直接构造 `{key:"/wt/a", session:""}`，它会**静默**地拿到项目作用域的调用（正是 AC-I-32 要防的"工作树却读项目检出"） | 改用 `key === ""` 判断，或在不变量外再加一条断言，让这种构造立刻失败而不是静默降级 |
| I3T-IR-O04 | — | `ScmView` 的提交说明、`busy` 与 `error` 跨检出保留（组件一直挂着）。切换检出后 `staged` 为空、`canCommit` 为假，所以不会把 A 的说明提交到 B；但 A 的失败原因会留在 B 的列表上方，直到下一次动作 | DESIGN §4.6 只写"源代码管理的读取结果按检出重新开始"。若要更干净，在 `ScmView` 里按 `checkout` 重置 `message` / `error` |
| I3T-IR-O05 | — | `ACCEPTANCE.md` §5 对 AC-I-32 的"树、搜索、转到文件、源代码管理、差异编辑器、在访达中显示都落在该工作树"里，**搜索 / 找文件 / 显示 / 终端**的"经会话作用域桥接函数"这一环没有测试固定：`checkout-endpoint.test.ts` 只测 `.git` 隐藏，`SearchView.test.tsx` / `ExplorerView.test.tsx` 用的是 `fakeEndpoint`。本审核用一次性的路由测量确认六个调用（`listDir`/`searchText`/`findFiles`/`reveal`/`startTerminal`/`git.status`）对工作树**全部**落到 `Session*`、对项目检出**全部**落到项目作用域，零交叉（§5） | 把这次测量固化成 `checkout-endpoint.test.ts` 的第二项（两行 mock + 六次调用），否则这层约定只能靠读代码维持 |
| I3T-IR-O06 | — | 资源管理器的树在检出变化后晚一帧清空：`useDirTree` 的重置在 `effect` 里，所以切换的那一帧里标题已是新检出、行还是旧检出的（一次提交，肉眼不可见）。同一帧里 `state.groups`、`chat` 等也都是旧项目的状态，属于既有的一帧陈旧 | 记录。若以后要消掉这一帧，把 `useDirTree` 的键改成"渲染期重置"（`useState` + 键比较）而不是 effect |
| I3T-IR-O07 | — | `m3-tether/08` 往新终端里打字走的是 xterm 文本框上的合成 `InputEvent`，不是真实按键（步骤注释与 ACCEPTANCE §5 都写明了原因：Pinyin 输入源会把 `touch` 变成组合输入）。它证明的是"新 shell 跑在项目检出"，真实按键的证据在步骤 05–06 | 记录：现有分工是诚实的，无需改场景 |
| I3T-IR-O08 | — | `worktree_test.go` 的越界断言只检查 `err != nil`，不检查原因。当前错误确实来自 Core 的限定（`list("..")` → `path escapes workspace`），但换一个"父目录不存在"之类的失败也会让这条断言通过 | 断言错误文本包含 `escapes`（或 `not in the checkout listing`），让红的原因也被固定 |

## 5. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 类型 | `cd frontend && npx tsc --noEmit` | 退出码 0（起始树上一次、最终树上一次） |
| 单元 / 组件（全量，起始树 `049cda7`） | `npx vitest run` | **131 文件 / 966 项通过**（20.2 秒） |
| 单元 / 组件（全量，最终树） | 同上 | **132 文件 / 968 项通过**（23.9 秒；新增 F01 的两条回归） |
| Playwright（定向，起始树） | `npx playwright test -c tmp-ir-pw.config.ts visual-tests/workspace-modes.spec.ts visual-tests/titlebar-drag.spec.ts`（自有端口 34215，`reuseExistingServer: false`，不碰 34115） | **24 / 24**（31.6 秒），含新增的系留端到端一项与 IDE 标题行在 1440 / 820 / 560 的拖动区 |
| Playwright（全量，最终树） | `npx playwright test -c tmp-ir-pw.config.ts` | **220 / 220**（4.3 分钟，Chromium、1 worker；含新增的系留端到端一项），与 IMPLEMENTATION §5.3 的 220 一致 |
| `vite build` | `npx vite build` | 通过（2.9 秒；只有既有的 chunk 体积提示，与 IMPLEMENTATION §5.3 一致） |
| Go | `go build ./... && go vet ./... && go test -count=1 ./...` | 通过：根包 1.5 秒、`internal/backend` 22.0 秒（起始树与最终树各一次） |
| 声明 (a) `M3-L06` 红 / 绿 | `git show 3cbd061:frontend/src/components/inspector/TerminalPanel.tsx > …/TerminalPanel.tsx`，`npx vitest run src/components/inspector/TerminalPanel.test.tsx`；`git checkout HEAD -- …/TerminalPanel.tsx` 后与另两条一起重跑 | **红：2 failed / 2**（"sends what is typed while the shell starts…" 与 "drops what was typed for a shell that a newer one replaced…"，后者失败在 `expect(terminals[0].focused).toBe(focusedBefore + 1)`：`expected +0 to be 1`）；**绿：三个文件 14 / 14**。与实现负责人的"2 / 2 失败、修复后通过"一致 |
| 声明 (b) `M3-L07` 红 / 绿 | `git show d863c3f:frontend/src/components/primitives/ContextMenu.tsx > …/ContextMenu.tsx`，`npx vitest run src/components/primitives/ContextMenu.test.tsx`；从 `HEAD` 还原后重跑 | **红：1 failed / 9 passed**（`expect(all.querySelector(".menu-item-check")).not.toBeNull()`：`expected null not to be null`）；**绿：10 / 10**。与声称的"1 failed / 9 passed → 10 / 10"一致 |
| 声明 (c) `M2A6-V-F01` 红 / 绿 | `git show 4ba059e:frontend/src/components/thread/ApprovalCard.tsx > …/ApprovalCard.tsx`，`npx vitest run src/components/thread/ApprovalCard.test.tsx`；从 `HEAD` 还原后重跑 | **红：1 failed / 1 passed**（`["Approve", "Approve and continue"]` vs 期望 `["Approve", "Approve"]`）；**绿：2 / 2**。与声称一致。规则本身也核对通过：`humanGates.length === 1` ↔ `useGateApprovals` 的 `more = gates.length - 1` ↔ `approveGateAndContinue` 只在 `pendingHumanGates(summary).length === 0` 时 `startAgent`，三处同一条规则，且条件闸门（`type !== "human"`）在两边都被排除 |
| F01 红 / 绿 | `npx vitest run src/app/hooks/useIdeController.test.tsx`，先不修 `useIdeController.ts` | **红：1 failed / 1 passed**（`expected '/wt/a' to be ''`）；**绿（`6fdfc66`）：2 / 2** |
| 检出段几何（Chromium 夹具，560 / 820 / 1440 × 深浅） | 本审核的临时 Playwright 测量，只打印数值 | 段宽 560 **109.4**（命令中心 184→402，行右缘 560）、820 **150.6**（511→662）、1440 **166.6**（850→1017）；三种宽度都 ≥ 72px 下限、都在命令中心之内、命令中心都在标题行之内（**不裁切、不溢出**）；`mode` 标记在 560 / 820 `display: none`、1440 `display: flex`（与 IMPLEMENTATION §5.2 记录的"窄窗隐藏模式标记"一致）；`aria-label` 三种宽度都是 `The checkout the IDE works on: lumencortex/demo. Following: Provider settings refactor`，`aria-haspopup="menu"`、`aria-expanded` 随菜单开合变化 |
| 资源管理器标题 | 同上 | 1440：`Explorer` 62px + `lumencortex/demo` 112px，`scrollWidth === clientWidth`（不裁切）；标题行 `h2` 不让位（`.ide-view-head:has(.ide-view-sub) h2 { flex: none }`） |
| 终端标签与"≠ IDE" | 同上，先真实按键 `` ⌃` `` 开终端、再从菜单固定到项目检出 | 560：标签 176px（名称 116 + 提示 40），行 `scrollWidth === clientWidth`；820：762/762；1440：692/692；两个按钮都在行内；提示文字 `≠ IDE`，颜色 浅 `rgb(138, 79, 0)` / 深 `rgb(242, 189, 92)`（`--warn`，不是只靠颜色：有文字、有 `title`） |
| 菜单的选中与悬停画法（`M3-L07`） | 同上，指针停在"项目检出"上 | `menuitemcheckbox`（跟随）`aria-checked="true"`、背景 `rgba(0,0,0,0)`、有 `.menu-item-check`（`rgb(24,87,192)` = 浅色 `--accent-fg`）；`menuitemradio` 项目检出 `aria-checked="false"`、背景 `rgba(30,80,170,0.055)`（`--state-hover`）、无对勾；工作树项 `aria-checked="true"`、无背景、有对勾。**选中项与悬停项不再同画法** |
| 键盘（检出段与菜单） | 同上 | 段可聚焦；`Enter` 与 `Space` 都打开菜单；打开后第一项（复选框）拿到焦点，`↓` 到第一个单选；菜单内角色 / 勾选顺序 `menuitemcheckbox:true, menuitemradio:false, menuitemradio:true`；`Esc` 关闭并把焦点还给段（`aria-expanded="false"`）；键盘选中项目检出后段的可访问名变成 `…Project checkout. Pinned` |
| `AC-I-33` / `AC-I-35` 整条流程（Chromium 夹具） | 同上（`?tabs=keep` 让工作台状态跨重载保留） | 项目检出开 `README.md`（1 个编辑器）→ 跟随工作树会话：编辑器**空**（该检出自己的布局），开 `README.md` → 固定项目检出：项目检出的编辑器**回来**（数量一致）→ 固定回工作树 → 等 700ms 存盘 → `page.reload()`：**固定在 A、检出与它的编辑器都回来**（数量一致）→ 勾"跟随当前会话"：回到最近带到前面的会话。即 AC-I-33 的"固定 / 再跟随 / 重启后恢复"与 AC-I-35 的"每个检出各自的编辑器"在浏览器里端到端成立 |
| 端点路由（一次性测量，用于核对 AC-I-32） | `checkoutEndpoint({key:"/wt/a",session:"s-a"})` 与 `PROJECT_ENDPOINT` 各调用六次 | 工作树：`SessionListDir(s-a,"")`、`SessionSearchText(s-a,"q","",1)`、`SessionFindFiles(s-a,"p","",1)`、`SessionRevealInFinder(s-a,"f")`、`SessionTerminalStart(s-a,80,24)`、`SessionGitStatus(s-a)`，项目作用域调用 **0**；项目检出：六个项目作用域调用各 1 次，会话作用域 **0**。没有交叉（见 O05：这层约定目前没有测试固定） |
| 探针报告（只读核对，按指示未重跑） | `verification/runs/2026-11-27T17-23-35Z-m3-tether/report.json` | `result: pass`，10 步全 `ok`、`value.pass` 全 `true`；构建 `d863c3f-dirty`（Core `v0.1.4`，`coreLocal: false`），即不含 `M3-L07` / `M3-L08`（两者在 `d863c3f` 之后），与 `02e1ac2` 的说法一致。逐条对照见下表 |
| 夹具原型（只看数值） | 逐像素解码 7 张 PNG | 尺寸 `1440×900`（5 张）、`820×900`、`560×900`；平均亮度 26.9–28.3（深）/ 244.3–249.0（浅），与文件名标注的主题一致；`tether-failed-1440-dark.png` 的标题行里 `--warn` 色系像素 23 个、`tether-follow-1440-dark.png` 0 个——**警告图标确实只出现在"读不到"那张上** |

逐条契约的结论：

| 条目 | 结论 | 依据 |
|---|---|---|
| DESIGN §4.2 状态字段与"意图 = `pinned ?? followed`" | 通过 | `types.ts` 的 `Tether` / `Checkout` / `STASH_MAX`；`tetherIntent = pinned ?? followed`；`ide.checkout` 只由 `ideCheckout` 写入，而唯一的派发点是 `useTether` 的成功解析（`rg 'type: "ideCheckout"'` 只有两处，都在 `useTether.ts`） |
| §4.3 跟随谁、恢复不触发 | 通过 | `reducer.ts` 的 `follow` 比较前后 `frontSession(agents)` 与 `ide.chat.active`；`hydrate` 直接返回不 follow；`workbench.load` 不经 dispatch；`reducer.test.ts` 的随机动作测试（2000 步，含 `chatOpen`/`ideTether`/`ideCheckout`）每一步都校验不变量与"最多改一个工作区" |
| §4.4 解析时机、迟到结果、借用者、失败 | 通过 | `useTether` 在 `[workspace, intent]` 变化与 `window focus` 时各解析一次；`latest` 计数丢弃较早请求（测试"drops an answer for an intent that has since changed"）；`checkoutOf` 用 `runtime.owner \|\| sessionId`；失败只 `setError`、不动 `ide.checkout`（测试"keeps the checkout in front and reports why"）；`resolve` 读的是 store 的意图而不是渲染的（注释与实现一致） |
| §4.5 数据走向（部件只拿 endpoint） | 通过 | 资源管理器 / 搜索 / 找文件 / Git / 显示 / 新终端 / Go to File 全部经 `CheckoutEndpoint`；`rg 'bridge\.(listDir\|searchText\|findFiles\|revealInFinder\|gitStatus\|terminalStart)'` 在 IDE 侧只剩 `checkout-endpoint.ts` 一处（其余命中是评审页、Agents 的 Files 面板与 `useDirTree` 的默认值，都不在 IDE 的检出路径上）；路由测量见上表 |
| §4.6 编辑器按检出保存、最多 6 个、不静默切换 | 通过 | `switchCheckout` 的换出 / 换入、`slice(-STASH_MAX)`、空布局不入栈；`ide-reducer.test.ts` 五项（换出换入、同一检出只更新会话与分支、不存空布局、最多 6 个、`ideDrop` 清所有检出）；浏览器端到端见上表。`AC-I-39` 为 N/A（编辑器只读，没有未保存缓冲区） |
| §4.7 始终可见的检出段 | 通过（一处措辞见下） | 段与命令中心是一体控件、两段各自由按钮点亮、0.5px 分隔；图标 + 名称 + 模式标记；失败时警告图标 + `aria-label` / `title` 里的原因（不用颜色单独表达）；< 880px 时最宽 168px、模式标记隐藏、段仍在（实测 109 / 150 / 166px）。**一处措辞差异**：DESIGN 写"资源管理器标题…与命令中心一致"，实现对项目检出写项目名、对工作树写分支名，与 DESIGN 同一句前半段（"项目检出：项目名"）一致，与命令中心的"项目检出"标签不同——这是 DESIGN 自己两处写法的差别，不是实现偏离，记在此供摘入时统一 |
| §4.8 菜单 | 通过 | `menuitemcheckbox` 跟随 + 分隔线 + `menuitemradio`（项目检出，然后各不同工作树"分支 · 会话标题"）；打开时读一次（每个会话一次 `GetSessionRuntime`，最多 16 个），读取中显示禁用的"正在读取…"，失败的会话不列出，同一工作树只列一次（`loadCheckoutChoices` 按 `key` 去重，测试"offers each worktree once…"）；当前检出总在列表里；方向键 / `Esc` / 焦点回到触发器（实测） |
| §4.9 边界情况 | 通过 | 工作树被移除 → Core 改回 local → 下次解析得到项目检出（`SessionCheckoutRoot` 的 local 分支）；工作树在外部被删 → 根读取失败 → `role="alert"` + "重试" + "回到项目检出"（`ExplorerView.test.tsx` 两项）；会话被删 → 解析失败、检出不变、段带警告（`useTether.test.ts`）；分支变化 → 窗口聚焦重解析（`switchCheckout` 同一 `key` 只更新 branch）；已有终端 → 不改目录、不重启（启动 effect 不依赖 `checkout` / `start`；Playwright 断言 `≠ IDE` 只能在"没重启"时成立）；多 Agent 只跟最近带到前面的；切换模式不解析（`setMode` 不改意图，`follow` 无变化） |
| §4.10 三处细化 | 通过 | 面板对话参与跟随（`follow` 的 chat 分支 + `reducer.test.ts`）；两种模式（`pinned: null` / `""` / 会话 id，`ideTether` 与菜单一一对应）；以路径为身份（`switchCheckout` 按 `key`，借用者与所有者共享） |
| §4.11 动效 | 通过 | 检出段文字无动画（无 transition）；编辑器区随布局立即替换；菜单用既有下拉动效 |
| `AC-I-32` | 通过（探针 + 自动化） | 探针步骤 03–04：真实 `⌃⌘2` 进 IDE，段写 `lumencortex/ed374524c36c4cdc. 跟随会话：Alpha worktree`，资源管理器标题同一分支，树 `docs/src/README.md` 由 Core 从工作树列出、`.git` 指针被隐藏（Core 列出它）；搜索 / 找文件 / 显示 / 终端经会话作用域的约定由路由测量与 Go 测试（`TestSessionCheckoutScopesSearchFindAndReveal`）证明；差异编辑器由 `DiffEditor` 的缓存键含 `endpoint.key` 保证 |
| `AC-I-33` | 通过（探针 + 浏览器端到端） | 探针 07–10（真实点击固定、B 带到前面时固定不变、固定到 A 后真实退出重启、再跟随回到 B）；夹具里的"固定 → 重载 → 恢复"见上表；`persistence.test.ts` 覆盖保存 / 读取 / 旧数据读作跟随项目检出 / 损坏数据拒绝 |
| `AC-I-34` | 通过（自动化） | `reducer.test.ts` "follows the session brought to the front in either workspace, and nothing a restore brings"；`hydrate` 不 follow |
| `AC-I-35` | 通过（自动化 + 浏览器） | 见 §4.6 行与上表 |
| `AC-I-36` | 通过（探针 + 自动化） | 探针 05–08：真实按键 `touch tetherwt` 落在 A、不在项目；固定后旧标签保持 A 的分支并加"≠ IDE"；新终端写"项目检出"并拿到键盘；Go `TestSessionTerminalStartsInTheSessionCheckout` 证明目录来自 Core 的会话记录、未知会话被拒 |
| `AC-I-37` | 通过（自动化） | `useTether.test.ts` 的失败项 + `ExplorerView.test.tsx` 的"offers the project checkout…"；探针未覆盖（ACCEPTANCE 如实写着） |
| `AC-I-38` | 通过（自动化） | `useTether.test.ts`：经所有者、丢弃迟到结果、菜单每工作树一次并跳过 local 与读不到的；`ACCEPTANCE.md` 如实写"探针未覆盖" |
| `AC-I-39` | N/A | 编辑器只读（`CORE-REQ-02`），没有未保存缓冲区；条目本身写着触发条件 |
| `M3-L05` | 通过 | `withoutGitPointer` 只在 `listing.path === ""` 时去掉 `.git`，嵌套条目与项目检出不变（`checkout-endpoint.test.ts`）；探针 04 同时断言"Core 列出 `.git`、树里没有" |
| `M3-L06` | 通过（红 / 绿已独立复现） | 见上表；`onData` 在无 id 时入队、拿到 id 后按序一次写出、被取代 / 失败时丢队列；按钮 `focus()` |
| `M3-L07` | 通过（红 / 绿已独立复现 + 测量） | 见上表；`base.css` 删掉了 `.menu-item[aria-checked="true"]` 的底色，`DESIGN_SYSTEM.md` 记了"菜单例外" |
| `M3-L08` | 通过（测量） | 终端标签的图标按 `startedIn.key === "" ? "local" : "worktree"`，与检出段、菜单同一条规则 |
| `M3-L04` | 通过（读代码 + 全量运行） | 断言改成先等 `aria-busy` 消失，原有断言不变；最终树全量 968 / 968 通过（含该文件）。没有独立复现它声称的"延迟 50ms 即红"（见 §6） |
| `M2-L13` | 通过（读代码 + 全量运行） | 只加时限（20s / `waitFor` 10s），断言不变；最终树全量通过 |
| `M2A6-V-F01` | 通过（红 / 绿已独立复现） | 见上表；三处规则一致，与确认顺序无关 |

探针断言与 `ACCEPTANCE.md` §5 声称的对应（逐条核对，未运行）：

| 步骤 | `report.json` 里的关键值 | 证明了 §5 的哪一句 |
|---|---|---|
| 03 | `runtime.kind = worktree`、`path` 在项目之外、真实 `⌃⌘2` | "在 Agents 里打开 A，进 IDE" |
| 04 | `label` 逐字相等、`head` 含分支、`rows = [docs, src, README.md]`、`listedByCore` 含 `.git`、`rows` 不含 | AC-I-32 的检出段 / 标题 / 树，以及 `M3-L05` |
| 05 | `head = 终端lumencortex/…`、无 `≠ IDE`、真实按键序列 | 终端在 A 的工作树启动并写它 |
| 06 | `typed: 15`、`inA: true`、`inProject: false`、`listed: true` | 真实按键落在 A、项目检出没有；资源管理器刷新后列出 |
| 07 | 菜单三项的角色与勾选（`checkbox:true`、`项目检出:false`、`分支:true`） | 菜单结构、勾选与"打开时从 Core 读取" |
| 08 | `pinned.label` 已固定、`shell` 保持 A 的分支 + `≠ IDE`、`fresh = 终端项目检出` | 固定后旧终端不动、新终端在项目检出；`M3-L08` 的图标规则不在断言里（文字断言） |
| 09 | `inProject: true`、`inA: false`、`held` 固定不变、`saved.tether.pinned = a`、`saved.checkout.key = A 的工作树` | 新终端确实跑在项目检出；固定跨"另一个会话带到前面"；退出前确实存了 tether 与 checkout |
| 10 | `restored` 已固定在 A、`following = …项目检出. 跟随会话：Bravo checkout` | 重启后固定与检出恢复；再跟随回到最近带到前面的 B |

## 6. 限制（本审核未能证明的）

- **打包应用探针没有运行**：按指示不跑 `scripts/build-probe-macos.sh` 与 `scripts/ui-probe/run.mjs`（会驱动真实屏幕、与其它工作冲突）。`m3-tether` 的打包证据仍是实现负责人的归档运行（`2026-11-27T17-23-35Z-m3-tether`，`result: pass`，10/10）；本审核只核对了 `report.json` 的每一步 `value`、`pass` 与构建信息，没有独立复现真实点击、真实 `⌃`` `、真实按键与真实退出重启。
- **没有看图**：本次运行的模型不接受图像输入。7 张夹具原型与 4 张 WebKit 快照都没有被"看"过；主题与"警告图标只在失败那张上"是用解码后的区域亮度与 `--warn` 色系像素计数判断的。版式结论全部来自 Chromium 夹具的测量。原型的观感（间距、图标与分支名的平衡、深色下 `≠ IDE` 的对比）仍需人眼确认，`OWNER_CHECK` 第 5 项已经包含"在真实工作树会话里日常使用一次"。
- **VoiceOver**：检出段的可访问名、菜单项的 `aria-checked`、对勾的 `aria-hidden`、`≠ IDE` 的文字与 `title` 都只有 ARIA 属性与 Chromium 的测量支撑；`≠ IDE` 里的 `≠`（U+2260）被读成什么没有验证，`OWNER_CHECK` 第 5 项已要求 VoiceOver 过一遍检出段。
- **`M3-L04` 的红**：它声称"把内容读取延迟 50ms，旧断言以 `readonly=""` 失败"。本审核只读了改动（先等 `aria-busy` 消失，其余断言不变）并在最终树的全量运行里确认通过，没有构造那个延迟去复现红。
- **`M2-L13` 的红**：它是负载相关的偶发失败（5847ms vs 5s 默认时限），没有确定性的红；本审核确认改动只加时限、断言不变，最终树全量通过。
- **F01 的跨项目症状**：由 `useIdeController` 的单元测试（渲染成"新项目 + 旧状态"）与一次性的时序实验证明，没有在打包应用里真的切换一次项目（切换还要经过 `useProjectSwitch` 的确认与 Core 的打开流程）。"终端显示无法启动"这一步是由代码路径推出的（Core 在 B 的工作区查不到 A 的会话 → `SessionTerminalStart` 报错 → `status: "failed"`），没有实测那句错误文本。
- **真实工作树会话**：`AC-I-32`/`AC-I-36` 的真实 Core 证据全部来自归档的探针报告；本审核没有自己创建带工作树的会话，也没有在真实 pty 里打字。
- **`m3-tether/08` 的输入路径**：它用合成 `InputEvent` 而不是真实按键（原因见 O07），本审核没有验证"在 Pinyin 输入源下真实按键会变成组合输入"这一诊断。

## 7. 提交

| 提交 | 内容 |
|---|---|
| `6fdfc66` | `I3T-IR-F01`：`useIdeController` 在 store 尚未载入当前项目时把检出收敛到项目检出（`checkout` 与 `endpoint` 一起）；`useIdeController.test.tsx`（新）两条回归（红 / 绿见 §3.1、§5） |
| 本报告 | `docs/desktop-2.0/reviews/m3-i3t/REVIEW.md` |
