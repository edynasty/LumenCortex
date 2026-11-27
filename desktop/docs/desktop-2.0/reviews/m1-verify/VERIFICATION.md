# 修复复核报告：模块 1 S3 轮与模块 3（M1V-IR）

## 1. 审核者与范围

| 项 | 值 |
|---|---|
| 审核者 | `M1FixVerification`（本报告的独立复核者，未参与下列任何一项修复） |
| 运行时报告的模型 | `local/combo/deepseek-v4.1-flash` |
| 工作树 | `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-verify-m1` |
| 分支 | `review/desktop-2.0-verify-m1` |
| 起点 HEAD | `b45f6d1`（审核前未改动任何源码） |
| 报告提交 | 本分支上只含本文件的唯一提交（`git log --oneline -1 -- docs/desktop-2.0/reviews/m1-verify/VERIFICATION.md`；不在报告里写它自身的 SHA，否则登记会改变该 SHA） |
| Playwright 端口 | 34135（临时 `frontend/playwright.review.config.ts`，未提交，结束前已删除） |

范围：`docs/desktop-2.0/REVIEW_LEDGER.md` 中状态为 **FIXED（待复核）** 的 14 项——模块 1 S3 轮的 11 项（摘入本分支的提交）与模块 3 的 3 项（`M3-L01`–`M3-L03`，随 `2cce87c`）。不包含未改动边界、不重跑无关模块。

方法（每一项都照此执行）：

1. 读台账行、`git show <fix>` 与它引用的设计条款（`module-1-shell/DESIGN.md` §3.3/§6.4/§6.5/§6.7/§6.8/§6.9/§6.11/§6.12、`module-3-ide/DESIGN.md`）。
2. 用一次性工作树 `/tmp/m1v-red`（`git worktree add --detach`）把**只含测试改动**的补丁放到该修复的父提交上跑红，再在 HEAD 上跑绿。红 / 绿都是我自己运行的，不引用台账自述数字（两处不符见 O1、O2）。
3. 检查修复的副作用：相邻行为、后续提交（`b49ccd6` 等）是否改写了它、以及是否有代码依赖修复前的 DOM/状态假设。
4. 逐项判定 VERIFIED / NOT VERIFIED / CANNOT VERIFY HERE。

按指示**没有**运行 `scripts/ui-probe/run.mjs` 或 `scripts/build-probe-macos.sh`（不向共享桌面发真实输入）；需要打包应用的步骤写在 §7。

## 2. 结论

**PASS**（14 / 14 项 VERIFIED；未新增缺陷，因此本分支没有修复提交）。

判定依据是可在此环境复现的证据：每个修复的测试改动单独放到父提交上为红、在 HEAD 上为绿，加上 HEAD 的 `tsc` / Vitest / Playwright（端口 34135）。**打包应用的人工 / 探针步骤 P1–P7 仍未执行**（§7 交给主代理；它们在我复核前就是 PENDING，不是本次判定的依据，也不是我运行过的证据）。

说明：`M3-L02`、`M3-L03` 按要求只做**只读**的代码 / 场景核实（不运行探针），结论是"逻辑已修正"，其打包应用证据来自实现者已记录、我未运行的两次 `m3-panel` / `m1-s0` 运行（§7）。

## 3. 本次审核新增的问题

没有发现需要修复的缺陷（P0–P3 均无）。以下 5 条是我为记录证据质量与残留风险而写下的**观察项**，不构成产品缺陷，未改代码。

| ID | 严重度 | 观察 | 影响 | 处置 |
|---|---|---|---|---|
| M1V-IR-O1 | P3 | 台账 `M3-L01` 自述"三个单测中两个对旧实现为红"，实测 3 / 3 全红，其中"a pointer that moves over a row picks it"这条**对照**测试也红：旧 `CommandPalette` 只有 `onMouseEnter`，根本没有 `onMouseMove`。 | 该"对照"不是针对旧代码的对照，它只证明修复后真实移动仍然生效；"两个为红"的数字不可引用为旁证。修复本身正确。 | 记录；不改代码（改台账数字属主代理合并时的事，见 §8） |
| M1V-IR-O2 | P3 | `M1S3-IR-O2` 的自述红 4/5 成立，但其中 3 条是**类型级**红：新测试先读 `result.current.stale`（旧代码没有这个字段，`undefined`），断言在行为断言之前就失败；`ScmView` 那条红在 `getByText(labels.ideScmStale)`（旧 `app-copy` 没有该键，`getByText(undefined)` 抛错）。 | 单看这 5 条，不能证明"重读失败会清掉上一次状态"这个**行为**在旧代码上为红。我用自写的临时探针补证：旧代码（`e37cb54`）重读失败后 `status` 变为 `null`（红），HEAD 保持（绿）。 | 记录；修复本身正确，不改代码。今后这类回归测试应先断言可观察行为、再断言新字段 |
| M1V-IR-O3 | P3 | `M1S3-IR-F01` 修好后仍留一个 400ms 窗口：某项在**它自己的**工作区在前时到达（人已在屏幕上看得到），若在 400ms 内切到另一个工作区，该徽标仍会播放一次到达动画。 | 徽标内容准确、到达确实刚刚发生，语义上不是"重播旧到达"；与修复前"每次切换都重播"的缺陷不同量级。 | 按设计接受（`DESIGN.md` §6.5 只要求"新增一项时出现一次，之后静止"） |
| M1V-IR-O4 | P3 | `M3-L03` 的 2° 容差在 `.lumen-indicator` 的 `lumen-turn 1.2s`（= 300°/s，`src/styles/base.css:233`）下只等于约 6.7ms 的取样偏移；实测那次只有 1°（约 3.3ms）。 | 主机极重负载时三次 `getComputedStyle` 仍可能差出 3° 以上而再次偶发失败；容差再放宽会削弱"圈与时间轴对齐"这一断言的判别力，故不擅改。 | 保留现状；仅探针可量，见 §7 |
| M1V-IR-O5 | P3 | 新的 `useListCursor` 只把**显示**的光标夹到列表内，`state.index` 保留原值：列表在打开期间缩短（光标被夹到最后一行）后又增长，高亮会跳回旧索引，而不是停在人被弹到的那一行。 | 不是修复引入的回归（旧实现同样越界，且旧实现此时 `Enter` 什么也不做，正是被修的缺陷）；`Enter` 永远执行屏幕上那一行，无错误动作。 | 记录，不改（无用户可见的错误结果） |

## 4. 逐项验收表

红 / 绿数字均为本次运行结果。"父提交"列是该修复在本分支上的 `git rev-parse --short <fix>^`；红测是在该父提交上**只**应用该修复的测试改动后跑出的。

| ID | 严重度 | 触发 | 红（父提交 + 仅测试） | 绿（HEAD `b45f6d1`） | 副作用核查 | 判定 |
|---|---|---|---|---|---|---|
| M1S3-IR-F01 | P2 | 每次 Agents→IDE 切换时 Focus Pulse 的到达动画重放；到达后 400ms 内集合缩小 / 换项让 `is-fresh` 永久留下 | 父 `90e5f7b`：`ModeSwitch.test.tsx` **2 failed / 7 passed**（9 条），两条新用例都是 `is-fresh` 残留 | `ModeSwitch.test.tsx` 9 / 9 | 每个模式一个 `useArrival`（hook 调用顺序固定，合法）；与 `9c6fd5d` 的朗读区两存不冲突（`spoken` 状态与 `fresh[item]` 独立）；`pulse` 缺省 `{}` 时两个 tracker 输入为 `null`，首值不判为到达。残留 400ms 窗口见 O3 | **VERIFIED** |
| M1S3-IR-F02 | P2 | 两个工作区都开过终端后，在 Agents 关闭面板，焦点被送到 IDE 里隐藏 / inert 的元素 | 父 `09ab634`：`useTerminalDock.test.ts` **1 failed / 1 passed**（composer 未获焦） | 2 / 2 | 关闭只清当前工作区的记录；`setOpen(true)` 只在由关到开时发生（`WorkspaceChrome.tsx:279/285/320/330` 全部走 `!open` 或 `onClose`），不会把面板内元素误记为"打开前位置"；`rAF` 里 `isConnected` 守卫保留 | **VERIFIED** |
| M1S3-IR-F03 | P2 | "在此文件中搜索"或清除范围芯片后，全检出结果仍挂在文件范围下；1 字符查询（回车才搜）时错误标签一直留着 | 父 `cd70e03`：`SearchView.test.tsx` **2 failed / 2** | 2 / 2 | 范围变化先丢结果再作废在途请求（`latest` 自增），随后按 `[query, scope]` 重新等 300ms 搜索；`run()` 内自增保持不变，新请求仍被接受；`workspace` 变化的重置单独存在，未被打乱 | **VERIFIED** |
| M1S3-IR-F04 | P2 | 用户折叠的、包含活动文件的文件夹在视图切换 / 侧栏折叠 / 去 Agents 再回来后重新展开 | 父 `5860f2a`：`ExplorerView.test.tsx` **1 failed / 1 passed**（`aria-expanded` 回到 true） | 4 / 4 | 每条活动文件回溯一次；隐藏期间推迟；`collapseAll` / 用户折叠不再被覆盖。原先担心的"换项目后同一路径不再展开"不成立：`WorkspaceChrome.tsx:260` 用 `key={props.workspace}` 渲染 `IdeSideBar`，换项目即重挂载，`revealed` ref 归零 | **VERIFIED** |
| M1S3-IR-F05 | P2 | 根目录列表未到（或空 / 不可读）时按 `⇧⌘E`，按键被吃掉、焦点不动 | 父 `3e80bd3`：`ExplorerView.test.tsx` **2 failed / 2 passed**（4 条） | 4 / 4 | 树 `tabIndex={-1}` 只吃程序化焦点，不进 Tab 序列；"行到达后交棒"效果先判 `document.activeElement === list`，不会从别处抢焦点；有行时 `focusRequest` 行为不变 | **VERIFIED** |
| M1S3-IR-F06 | P2 | 切回 IDE 时焦点被还原到期间已折叠的侧栏，200ms 后落到 body（§6.4 要求去主区） | 父 `1f1f78d`：`useModeFocus.test.tsx` **1 failed / 1 passed** | 2 / 2 | 判据 `[aria-hidden="true"], [hidden], [inert]` 与 `AppShell.tsx:248` 的 `aria-hidden={!sidebarInline}` 及 O5 后的抽屉 `hidden` 对齐；拒绝后落到 `[data-mode-view][data-mode-main]`（`ModeStack.tsx:31-32` 存在）；未折叠时仍回到原处（第一条用例） | **VERIFIED** |
| M1S3-IR-O1 | P3 | 保存的、IDE 不能显示的编辑器种类（如会话引用）被当作文件编辑器打开 | 父 `43f4446`：`useWorkbenchRoute.test.tsx` **1 failed / 9 passed**（编辑器列表多出 `session:s1`） | 10 / 10 | `knownIdeRef`（`settings` 仅 `key===""`，其余走 `editorPath`）在项目加载时与 `drop`/`chatDrop` 同批派发；`ideDrop` 同时清理 `closed` 列表；`b49ccd6` 之后仍保留（`useWorkbenchRoute.ts:59`） | **VERIFIED** |
| M1S3-IR-O2 | P3 | `GitStatus` 重读失败清掉上一次成功状态：装饰、活动栏计数、差异编辑器的"暂存"都消失 | 父 `e37cb54`：`useCheckoutStatus.test.tsx` **4 failed / 1 passed**（其中 3 条为类型级，见 O2）；补证探针（只断行为）在父提交 **1 failed**：`status` 变 `null` | 5 / 5；补证探针在 HEAD **1 passed** | `stale` 由 `status !== null && error !== ""` 派生，`answered` 仍为 true → 不会进自动重读循环；换项目仍清空（`[workspace]` 效果）；`ScmView` 只在有 status 时保留列表与提交框，首次失败仍只显示错误（有专门用例）；活动栏的未提交计数取 `ide.checkout.status?.files.length ?? 0`（`WorkspaceChrome.tsx:186`），status 留住即有计数 | **VERIFIED** |
| M1S3-IR-O4 | P3 | IDE 侧栏外层 `div` 带 `aria-label` 而无 role（ARIA 1.2 对 generic 禁止命名） | 父 `a265b4c`：`IdeSideBar.test.tsx` **1 failed / 1**（`ignored` 非空） | 1 / 1 | 各视图仍是带名称的 `section`（region）；`ideViewLabel` 仍被活动栏使用；探针 / Playwright 只按 CSS `.ide-sidebar` 定位，无依赖该标签 | **VERIFIED** |
| M1S3-IR-O5 | P3 | <880px 侧栏抽屉关闭即卸载：展开的文件夹、输入的搜索、写了一半的提交说明丢失（§6.8） | 父 `511a93a`：`Drawer.test.tsx` **1 failed / 1 passed**；Playwright `workspace-modes` @820 新用例 **1 failed**（关闭后 `.ide-sidebar` 计数 0） | `Drawer.test.tsx` 2 / 2；`workspace-modes.spec.ts` **12 / 12**（含 @820 用例）；`responsive` + `ide-agent-panel` **35 / 35**；`app.spec.ts` **137 / 137** | 抽屉只在停靠宽度以下渲染（`AppShell.tsx`），不会与停靠槽重复挂载（@820 用例断言 `.ide-sidebar` 唯一）；`hidden` + `inert`，`.drawer[hidden]{display:none}`（`shell.css:226`）覆盖 `.drawer` 的 `display:flex`；关闭后 `visible=false` → `useDirTree(enabled=false)` 不再读书目；右侧 Agent 面板抽屉仍不 keepMounted（其未发送草稿在 `useConversation`，新增 Playwright 用例证明重开仍在）；三处旧断言"关闭=未挂载"已改为"隐藏"；跨 880 的换宿主重挂载作为已知限制写入 §6.12 | **VERIFIED** |
| M1S3-IR-O10 | P3 | `⌘,` 与命令面板"设置"调用 `openSettings("general")`，把已打开的设置 Tab 重置到"通用"（§3.3） | 父 `4fa9bf4`：`useWorkspaceCommands.test.tsx` **2 failed / 26 passed**（第 3 条新用例在旧代码即已正确，故绿） | **31 / 31**（HEAD 该文件在 S2-R 后已增至 31 条） | 在 HEAD（`b49ccd6` 之后）复核：`openSettings()` 无 pane → Agents 侧 `activate` 已有设置 Tab、IDE 侧 `ideOpen` 不带 position，分页保留；指明分页的入口仍切换；无项目时仍落到 `general`。打包应用真实 `⌘,` 已在前一轮探针 PASS（ACCEPTANCE P8 / `m1-s2r/17–18`） | **VERIFIED** |
| M3-L01 | P2 | 静止指针下新排出的行（`mouseenter`，WebKit 还补同点 `mousemove`）抢走光标，`Enter` 执行的不是第一项；打开期间列表缩短后 `Enter` 无动作 | 父 `8194097`：`CommandPalette.test.tsx` **3 failed / 3**（旧实现只有 `onMouseEnter`，见 O1） | 3 / 3 | `useListCursor` 在渲染期以"列表身份"重置（React 官方 prop 跟随模式，不会循环）；`cursor` 恒夹在 `[0, count-1]`，空列表为 `-1`；`QuickOpen` 的 `open()` 自带 `if (!path) return`，空列表回车无动作；两处列表的"列表身份"分别是 `query` 与 `paths`，列表真正变化时才回第一行 | **VERIFIED** |
| M3-L02 | P3 | 探针隔离不全：终端 zsh 读 Owner 的 `~/.zshenv` | —（只读核实） | 运行器代码：`scripts/ui-probe/run.mjs:339` 在 `open` 的 `--env` 列表中传 `ZDOTDIR=${dirs.home}`，`dirs.home` 即本次运行目录下隔离的 `home/`（`run.mjs:21`）；首次启动与每次 `@restart` 都走同一个 `launchApp`；`README.md` §Isolation 与 `UI_PROBE.md` 已记明原因；`m3-panel/08-terminal.js` 的 `shell` 字段就是为此而取 | 未发现遗漏的第二条启动路径（`grep /usr/bin/open` 只有 `launchApp`） | **VERIFIED（只读；运行证据为实现者 13:07 `m3-panel` 14/14，非本次运行）** |
| M3-L03 | P3 | `m1-s0/15` 逐个读三个活动圈角度，读数间差 1°（49/50/50）而旧断言要求完全相等 | —（只读核实） | `scenarios/m1-s0/15-running-close-reopen.js`：`inStep` 用 `Math.abs(((angle - angles[0] + 540) % 360) - 180) <= 2`，回绕正确（0°→0、−358°→2、180°→180 判负）；两处取样（当前与 150ms 后）都走同一判据，仍有 `reducedMotion ||` 之后的"确实在转动"断言；未对齐时间轴的圈仍会差出任意角度 | 容差余量见 O4 | **VERIFIED（只读；运行证据为实现者 13:00 `m1-s0` 26/26，非本次运行）** |

## 5. 我没有改成缺陷的风险点（供主代理判断）

- `M1S3-IR-F01` 的 400ms 残留窗口（O3）：属于"到达确实刚发生"，不是重播缺陷。
- `useListCursor` 弹回旧索引（O5）：`Enter` 永远执行可见行，无误动作。
- `M3-L03` 的 2° 容差（O4）：放宽会削弱判别力，收窄会重新引入偶发失败；只有打包应用能测，留给探针。
- O2 的"类型级红"（O2）：修复行为本身已由我的补证探针证明红 / 绿，无需再改测试；但后续同类测试应沿用"先行为后新字段"的写法。

## 6. 实际运行的命令与结果

一次性工作树（结束前已删除，`git worktree remove` + `git worktree prune`）：

```text
git worktree add --detach /tmp/m1v-red 31fae2d
cp -a frontend/node_modules /tmp/m1v-red/frontend/node_modules   # 本工作树自己的安装，非符号链接
```

每项红测（示例，全部 12 个单测项同形）：

```text
cd /tmp/m1v-red
git checkout -f --detach <fix 的父提交>
git show <fix> -- <该修复的测试文件> | git apply
cd frontend && npx vitest run <该测试文件>
```

结果（逐项，`failed / passed`）：

| 项 | 父提交 | 测试文件 | 红 | 绿（HEAD） |
|---|---|---|---|---|
| F01 | `90e5f7b` | `src/workbench/mode/ModeSwitch.test.tsx` | 2 / 7（9） | 9 / 9 |
| F02 | `09ab634` | `src/app/hooks/useTerminalDock.test.ts` | 1 / 1（2） | 2 / 2 |
| F03 | `cd70e03` | `src/components/ide/SearchView.test.tsx` | 2 / 0（2） | 2 / 2 |
| F04 | `5860f2a` | `src/components/ide/ExplorerView.test.tsx` | 1 / 1（2） | 4 / 4（含 F05 两条） |
| F05 | `3e80bd3` | 同上 | 2 / 2（4） | 4 / 4 |
| F06 | `1f1f78d` | `src/workbench/mode/useModeFocus.test.tsx` | 1 / 1（2） | 2 / 2 |
| O1 | `43f4446` | `src/app/hooks/useWorkbenchRoute.test.tsx` | 1 / 9（10） | 10 / 10 |
| O2 | `e37cb54` | `src/components/ide/useCheckoutStatus.test.tsx` | 4 / 1（5）+ 补证探针 1 / 0 | 5 / 5 + 补证探针 1 / 1 |
| O4 | `a265b4c` | `src/components/ide/IdeSideBar.test.tsx` | 1 / 0（1） | 1 / 1 |
| O5 | `511a93a` | `src/components/primitives/Drawer.test.tsx` | 1 / 1（2） | 2 / 2 |
| O10 | `4fa9bf4` | `src/app/useWorkspaceCommands.test.tsx` | 2 / 26（28） | 31 / 31 |
| M3-L01 | `8194097` | `src/components/app-shell/CommandPalette.test.tsx` | 3 / 0（3，见 O1） | 3 / 3 |

O5 的 Playwright 红（父 `511a93a`，只应用该新增用例）：

```text
cd /tmp/m1v-red/frontend && npx playwright test -c playwright.review.config.ts -g "the side bar drawer keeps a typed search"
→ 1 failed: expect(locator('.ide-sidebar')).toHaveCount(1) — Received: 0（关闭即卸载）
```

HEAD 上的绿（全部在本工作树、端口 34135、`reuseExistingServer:false`）：

```text
cd frontend && npx tsc --noEmit                      → OK
npx vitest run                                       → 109 files / 763 tests passed
npx vitest run <上表 11 个测试文件>                   → 71 tests passed
npx playwright test -c playwright.review.config.ts visual-tests/workspace-modes.spec.ts
                                                      → 12 passed
npx playwright test -c playwright.review.config.ts visual-tests/responsive.spec.ts visual-tests/ide-agent-panel.spec.ts
                                                      → 35 passed
npx playwright test -c playwright.review.config.ts visual-tests/app.spec.ts
                                                      → 137 passed
```

补证探针（O2 行为红 / 绿）：临时文件 `src/components/ide/o2-behaviour.test.tsx`（只断言 `status` 在重读失败后仍在），在 `/tmp/m1v-red` 的 `e37cb54` 上 **1 failed**（`status` 为 `null`），复制到 HEAD 上 **1 passed**，随后删除（未提交）。

清理：

```text
rm frontend/playwright.review.config.ts（未提交）
git worktree remove /tmp/m1v-red && git worktree prune
rm -rf frontend/test-results（Playwright 失败截图，gitignore 内）
```

## 7. 需要打包应用 / 探针的步骤（PROBE_REQUIRED，由主代理执行）

`docs/desktop-2.0/module-1-shell/ACCEPTANCE.md` §3.4 已有对应步骤，状态仍是 PENDING，我按指示没有运行：

| 步骤 | 内容（照原表） | 对应 | 状态 |
|---|---|---|---|
| P1 | 一个对话等待批准时切到 IDE，再 `⌃⌘1` / `⌃⌘2` 往返三次：Agents 徽标每次出现时都不播放到达动画；IDE 在前时另一个对话失败，徽标只动一次随后静止 | M1S3-IR-F01 | PROBE_REQUIRED |
| P2 | Agents 中点 Composer 后 `` ⌃` ``；`⌃⌘2` 后点 Explorer、`` ⌃` ``；`⌃⌘1` 后再 `` ⌃` ``：光标回到 Composer | M1S3-IR-F02 | PROBE_REQUIRED |
| P3 | 1440 宽 IDE 中 `⇧⌘F` 输入后 `⌘B` 折叠侧栏，`⌃⌘1`、点 Composer、`⌃⌘2`：焦点落在编辑器区，而不是 body | M1S3-IR-F06 | PROBE_REQUIRED |
| P4 | 打开 `src/x.ts`，折叠 `src`，再 `⇧⌘F`、`⇧⌘E`、`⌃⌘1`、`⌃⌘2`：`src` 仍折叠；大仓库首次切到 IDE 后立刻 `⇧⌘E`，键盘进入树，行出现后 `↓` 可移动 | M1S3-IR-F04 / F05 | PROBE_REQUIRED |
| P5 | 输入 `x` 回车，再在文件编辑器里选"在此文件中搜索"：旧结果消失；再输入一个字符只显示该文件的匹配 | M1S3-IR-F03 | PROBE_REQUIRED |
| P7 | 约 820 宽，IDE 中 `⇧⌘F` 输入查询，`Esc` 关闭侧栏抽屉，再用侧栏按钮打开：查询仍在，关闭时没有闪烁或布局跳动；拉宽越过 880 再缩回：查询消失（§6.12 已知限制） | M1S3-IR-O5 | PROBE_REQUIRED |
| P8 | `⌘,` 回到设置 Tab 的"快捷键"分页 | M1S3-IR-O10 | 已 PASS（`m1-s2r/17–18`，非本次运行） |

我另外建议的两步（现有表格未列，因 `M3-L01` 的触发条件是 WebKit 在静止指针下补发同点 `mousemove`，Chromium 复现不了该事件序列的原始形态）：

| 步骤 | 内容 | 对应 |
|---|---|---|
| M3P1 | 打包应用里打开 `⌘K`（光标停在窗口中部不动，用真实 `⌘K` 唤起），立即 `Enter`：执行列表第一项，而不是指针下的那一行；再把指针真实移到第三行（不点击）后 `Enter`：执行第三行 | M3-L01 |
| M3P2 | 运行 `scripts/ui-probe/run.mjs --scenario m1-s0`（26 步）与 `--scenario m3-panel`（14 步），确认在 HEAD 上仍全绿；`m1-s0/15` 的角度容差与 `m3-panel/08` 的终端提示符是 `M3-L02` / `M3-L03` 的打包应用证据 | M3-L03 / M3-L02 |

`M1S3-IR-O1`、`O2`、`O4` 没有打包应用步骤：三者都是可在 jsdom / Chromium 完整观察的界面状态（编辑器整形的丢弃、SCM 的过期提示与列表、侧栏的可访问名称），本报告的绿测已覆盖；若主代理希望在 WebKit 的 Core 往返下再看一遍，可按 P4 的同一路径顺带观察 `O1`（保存一个会话编辑器后重启应用，编辑器不应以会话 ID 为名打开）。

## 8. 台账状态建议（供主代理合并时使用）

下列行可从 `FIXED（待复核）` 改为 `VERIFIED`，证据为本报告 §4：

`M1S3-IR-F01`、`F02`、`F03`、`F04`、`F05`、`F06`、`O1`、`O2`、`O4`、`O5`、`O10`、`M3-L01`（附 O1 的证据更正）、`M3-L02`、`M3-L03`（后两者标注"只读核实 + 既有探针运行"）。

我没有修改 `docs/desktop-2.0/REVIEW_LEDGER.md`：该文件同时是另一审核分支的落点，避免并发冲突，状态翻转留给合并者。
