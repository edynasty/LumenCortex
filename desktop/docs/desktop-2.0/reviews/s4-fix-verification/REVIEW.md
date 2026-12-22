# S4 四个修复与 S5 两项修复 — 独立复核报告

> 复核者：`S4FixVerification`（没有参与这四个修复，也没有参与 S5 的修复；S5 的两项由 `S5IndependentReview` 与 `Main` 所写）。
> 运行时报告的模型：`local/combo/deepseek-v4.1-flash`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-verify-s4`，分支 `review/desktop-2.0-verify-s4`，起始 `36f8c35`（`feat/desktop-2.0-workbench` 的复制）。
> 本报告所在的提交是本分支 HEAD；四个复核对象与两项 S5 修复按顺序排在其前。

## 1. 范围

**任务 A：复核 S4 审核的四个修复**（均不是本复核者所写）：

- `1d69027` `S4-IR-F01`（P2，修复者 `S4IndependentReview`）：All Tabs 的键盘光标在 Tab 条上层组件重渲染后被重置回第一行。`workbench/tabs/AllTabsPopover.tsx`、`TabStrip.test.tsx`。
- `06fbf7a` `S4-IR-F02`（P3，修复者 `S4IndependentReview`）：无前缀的命令面板查询把"命令"分区截到 8 条。`components/app-shell/CommandPalette.tsx`（+ 用例）。
- `38396fa` `S4-IR-O03`（修复者 `Main`）：新增 `components/primitives/useLightDismiss.ts`，五种弹出层（All Tabs、`AnchoredPopover`、`Popover`/`Select`、`ContextMenu`、`ProjectMenu`）在外部按下与键盘焦点离开时关闭，焦点留在去处；`ContextMenu` 只在焦点无处可去时还给打开者；`TabStrip` 打开 Tab 菜单时清掉待处理的"聚焦活动 Tab"。
- `f1b8fd5` `S4-IR-O01`（修复者 `Main`）：转到文件里，查询的结果还在路上时按 `↩` 记下该查询，等结果到达后打开第一条；查询再改就作废，失败则什么也不打开。`CommandPalette.tsx`（+2 用例）。

**任务 B：复核 S5 的两项修复**（`Main` 于本会话追加；均不是本复核者所写）：

- `fba8e77`（= `review/desktop-2.0-s5` 的 `d3ec81e`）`S5-IR-F01`：`src/test/architecture.test.ts` 的 `AC-M-01` 动效守卫读 `transition-property` / `animation-name` / `transition-delay` 长写属性、检查每一个时间值，并把 `transition-property` 的尺寸属性交给 §5 白名单；新增一个断言三种写法的用例。
- `4bbb633` `S5-IR-O01`：`scripts/ui-probe/scenarios/m1-s5/03-agents-motion.js` 的 `tabSwitch` 改为等"可见的 `.msg-user` / `.msg-assistant`（且不在 `.is-away` / `[hidden]` 里）"画出后才算动作完成，使 `probe.frames` 一帧后的采样能看到重播的 `rise-in`。**按指示没有运行打包应用探针**，只读代码与归档报告。

对照的契约：`module-1-shell/DESIGN.md` §8.2、§8.3、§8.5；`reviews/s4/REVIEW.md`；`LC_DESKTOP_MOTION_SPEC.md` §2、§5；`reviews/s5/REVIEW.md`（`c535260`，以 `git show` 读取）；`verification/runs/` 的两份归档报告。

没有修改：Core（`go.mod` 未动）、主实现工作树 `wt/desktop-2.0-workbench`、其它工作树、`REVIEW_LEDGER.md`、除本报告外的任何文档。没有推送、合并或打标签。没有运行 Playwright（可选）与打包应用探针（按指示）。

**红 / 绿的方法**：每项都在临时的分离工作树 `/tmp/s4v-<项>`（`git worktree add --detach`，`frontend/node_modules` 以符号链接指向本工作树）里，只把修复提交的**测试部分**（`git show <sha> -- <测试文件> | git apply`）加到其父提交的树上跑红，再在本分支跑绿。S5-IR-F01 的红按 S5 审核 §5 第 6 项同一方法：新测试文件 + 把守卫行为退回交付版（正则去掉三个长写属性、时间值只取第一个）。50 处计数用 `758c403` 的树 + 新守卫 + 一条临时探针用例（断言 `{total:50, noCurve:42, entrance:8}`）。临时用例与临时工作树都没有进入本分支，结束时已 `git worktree remove --force` 删除（只删自己建的）。

## 2. 四个 S4 修复的结论

| 项 | 结论 | 红（父提交，只加新用例） | 绿（本分支） |
|---|---|---|---|
| `S4-IR-F01`（`1d69027`，父 `8ca750d`）重渲染后保住键盘所在行 | **VERIFIED** | `FAIL … TabStrip overflow > keeps the arrowed-to row when the owner re-renders with the same tabs, so Enter opens that tab`：`Error: expect(element).toHaveTextContent()` / `Expected element to have text content: Source Control` / `Received: New thread`（`TabStrip.test.tsx:311`）；`Tests 1 failed、30 skipped（31）` | `-t "arrowed-to row"` → `1 passed、31 skipped（32）`；当时整文件 `32 / 32`（含 O03 新增用例） |
| `S4-IR-F02`（`06fbf7a`，父 `1d69027`）无前缀查询列出全部匹配命令 | **VERIFIED** | `AssertionError: expected [ <button …(6)>…(2)</button>, …(7) ] to have a length of 12 but got 8`（`CommandPalette.test.tsx:185`）；`1 failed、11 skipped（12）` | `-t "not the first eight"` → `1 passed、13 skipped（14）` |
| `S4-IR-O03`（`38396fa`，父 `f8db59f`）弹出层在焦点离开时关闭 | **VERIFIED** | `ContextMenu.test.tsx`：`AssertionError: expected <div role="menu" …(3)>…(5)</div> to be null`（`:142:60`）；`TabStrip.test.tsx`：`expect(screen.queryByRole("dialog", { name: "All tabs" })).toBeNull()` 失败，弹出层仍在（`:325:64`）；`2 failed、40 skipped（42）` | `-t "focus moves out"` → `2 passed、40 skipped（42）` |
| `S4-IR-O01`（`f1b8fd5`，父 `38396fa`）等待中的 `↩` | **VERIFIED** | `AssertionError: expected "vi.fn()" to not be called at all, but actually been called 1 times`，调用参数 `["src/foo.ts"]`（`CommandPalette.test.tsx:172`）；`1 failed、13 skipped（14）` | `-t "Enter before the latest answer"` → `1 passed、13 skipped（14）`；两条新用例都在整文件里通过（修复时 14/14；本分支加入新发现用例后 15/15） |

`useLightDismiss` 自己的三条用例（焦点离开 / 外部按下 / 关闭时不动）在父提交上无法运行（模块不存在），只有在本分支才能跑；它们与两种组件级用例一起覆盖 O03 的行为。

### 2.1 O03 的五种弹出层逐项核对（临时用例，未入库）

在临时工作树里用真实组件跑了一组消费端用例（6/6 通过），覆盖任务要求的风险点：

- `AnchoredPopover`：按下内部不关闭；外部按下关闭；`focus()` 到外部关闭且焦点留在外部；`window.dispatchEvent(new Event("blur"))` 不关闭。
- `Select`（`Popover`）：按下触发器不关闭；外部按下关闭。
- `AllTabsPopover`：按下列表内部不关闭；外部按下关闭；焦点离开关闭且留在去处（另见 `TabStrip.test.tsx` 入库用例）。
- `ProjectMenu`：按在自己的触发器上不关闭（触发器在 `inside` 里）；焦点离开关闭且留在去处。
- 嵌套：`AnchoredPopover` 里放一个 `DesktopSelect`，打开内层列表后外层仍在；焦点离开时内、外层一起关闭。`Select` 的内容渲染在自己的 `rootRef` 里（不是 portal），所以外层 `anchor.contains(node)` 为真——与实现一致。
- `ContextMenu`：`onClose` 在 Enter / Escape 路径都只调用一次；焦点离开后留在别处、不被拉回打开者（入库用例 + 计数核对）。"先声明 light dismiss、后声明还焦点"的顺序由 `ContextMenu.test.tsx` "runs the item and closes on Enter"（`onClose` 恰好 1 次）侧证：若监听器还在，还焦点会再触发一次关闭。

## 3. S5 两项修复的结论

| 项 | 结论 | 证据 |
|---|---|---|
| `S5-IR-F01`（`fba8e77`，父 `c535260`）守卫读长写属性与全部时间值 | **VERIFIED** | 红：在 `f8db59f` 的树上放新测试文件、把守卫行为退回交付版，`-t "catches a size transition"` → `AssertionError: expected [] to deeply equal [ …(3) ]`，`Received: []`（三行期望分别是 `transition-property: width` 的尺寸过渡、`transition-delay: 400ms` 的第六个时长、`animation` 的第二个时间值 `300ms`）；`1 failed、7 skipped（8）`。绿：本分支 `src/test/architecture.test.ts` **8 / 8**，含新用例。 |
| 同上：`758c403` 上的 50 处 | **与报告一致** | 在 `758c403` 的树上用新守卫跑临时探针：`{ total: 50, noCurve: 42, entrance: 8 }` 断言通过（`1 passed、8 skipped（9）`）；即 42 条 `no curve named (falls back to ease)`、8 条 `entrance … must ease out/in`，两类合计正好 50，没有新的类别。 |
| 同上：当前样式表无误报 | **通过** | 全量 Vitest（§5）里 `moves only with the motion tokens…` 与 `catches a size transition…` 都通过；113 个文件 / 799 个测试全绿。 |
| `S5-IR-O01`（`4bbb633`）`m1-s5/03` 等消息画出再采样 | **VERIFIED（按阅读与归档；未运行打包应用）** | 见 §3.1。红归档 `2026-11-27T05-12-21Z-m1-s5-red`：`commit c535260…-dirty`（`a2ed26c` 已撤掉），步骤 03 `ok:false`、`failures: ["tabSwitch #1: rise-in ran", "#2", "#3"]`、三次 `tabSwitch.animations` 都含 `rise-in`；2 / 3。绿归档 `2026-11-27T05-12-56Z-m1-s5`：`commit f1b8fd5…`（干净），步骤 03 `ok:true`、`failures: []`、`tabSwitch.animations` 为 `background-color, box-shadow, color, opacity`（无 `rise-in`）；5 / 5。 |

### 3.1 `S5-IR-O01` 的等待是否可靠（读代码）

问题：`until(drawn)` 会不会被**上一个 Tab 的消息**、**隐藏层**或 **IDE 的 Agent 面板**提前满足，使采样仍早于新会话的消息？

- 路由与 Tab 选择在同一次渲染里变化：`useWorkbenchRoute` 的 `route` 由 `activeTab(workbenchState.agents)` 直接 `useMemo` 得出（`useWorkbenchRoute.ts:26-28`），`selectedSessionId` 来自它；Tab 条的 `aria-selected` 也来自同一份 `activeTabId`。所以 `probe.tabs()[i].selected` 为真时，会话视图的 `selectedSessionId` 已经是新值。
- 上一个 Tab 的消息已经不在渲染结果里：`useSessionRuntimeState` 在 `dataSessionId !== selectedSessionId` 时返回 `NO_MESSAGES`（`:201-208`），`dataSessionId` 要等新会话的 `messagePage` 回来才更新。因此不存在"旧消息还可见"的窗口，等待只能由新会话的消息满足。
- 隐藏层与 IDE 面板被排除：`drawn` 过滤 `getClientRects().length > 0` 且 `!el.closest(".is-away, [hidden]")`；`ModeStack` 把不在前台的工作区标成 `.is-away`（`mode-stack.css:4`，且 `inert`），IDE 的 Agent 面板、保留下来的另一侧 Inspector 都在这种视图里（`InspectorFrame.tsx:26-27`、`Shell inspector` 样式）。`tabSwitch` 在 Agents 前台时测量（循环里先 `modeAgents`，再 `tabSwitch`）。
- 采样时机：`probe.frames` 在 `await action()` 后记 `applied`，再等**一个** `requestAnimationFrame` 采样动画（`prelude.js` `frames`）。`rise-in` 是 `--dur-base` 160 ms，一帧后仍在跑；归档红运行 3/3 都看到了 `rise-in`，说明等待确实晚于新消息画出（否则红运行会假绿）。
- 等待失败时：`probe.wait` 超时会抛错，步骤失败，不会静默采样。

## 4. 新发现（本复核者负责，已修复并提交）

| ID | 严重度 | 触发 | 影响 | 复现 | 根因 | 修复提交 | 红 / 绿 | 状态 |
|---|---|---|---|---|---|---|---|---|
| `S4V-F01` | P3 | 转到文件：输入 A，在结果到达前按 `↩`（被记下），接着把查询改成 B 又改回 A，仍未等到 A 的答案 | 记下的 `↩` 在 A 的答案到达时仍会执行，打开 A 的第一条；DESIGN §8.2 写的是"在此之前查询又改了就作废"，这里查询确实改过两次 | 新用例 "an Enter left waiting is dropped when the query changes at all, even back to the same text"：`type("foo")` → `Enter` → `type("bar")` → `type("foo")` → 推进 130 ms → 给出 `["src/foo.ts"]`；红：`expected "vi.fn()" to not be called at all, but actually been called 1 times`（参数 `["src/foo.ts"]`） | 等待中的 `↩` 只在答案到达时比较**最终文本**与记下的查询；中间的改动不可见 | `0b6c6f1` | 红：`1 failed、14 skipped（15）`；绿：`CommandPalette.test.tsx` **15 / 15** | FIXED（本复核者自验红→绿，待另一方复核） |
| `S4V-F02` | P3 | All Tabs 打开时按 `Esc`（或 `Tab`，两者都走 `dismiss()`） | `onClose` 被调用**两次**：`dismiss()` 先把焦点还给打开按钮（弹出层之外），此时 `useLightDismiss` 的 `focusin` 监听器还在（被动 effect 清理尚未运行），于是这次焦点移动被读成又一次"焦点离开"；当前唯一消费端的 `onClose` 是 `setAllTabsAt(null)`，幂等所以暂时无害，但 O03 自己在 `ContextMenu` 上专门用"先声明监听器、后还焦点"避免的正是这一情形，任何非幂等的 `onClose` 都会受影响 | 新用例 "Escape closes the list once and gives the focus back to the button"（直接渲染 `AllTabsPopover`，`onClose` 计数 + 打开按钮）：红 `expected "vi.fn()" to be called 1 times, but got 2 times`（`TabStrip.test.tsx:355`） | 还焦点与关闭在同一个调用栈里，监听器的移除要等下一次 effect 清理 | `a38ef0a` | 红：`1 failed、32 skipped（33）`；绿：`TabStrip.test.tsx` **33 / 33**（两条原有的焦点断言改为 `waitFor`，行为不变） | FIXED（同上） |

## 5. 观察项（不是缺陷，未改）

| ID | 内容 | 为什么不动 |
|---|---|---|
| `S4V-OB-01` | `useLightDismiss` 的 `inside` 只看 DOM 包含关系：若将来某个消费端把同一弹出层的子层 **portal 到 body**（现在没有；`Select` 的内容在自己的 root 里，All Tabs / ContextMenu / ProjectMenu 是单个 portal），焦点进入子层会被当成"离开"而关闭外层 | 当前五个消费端都不需要；`Select` 嵌套的临时用例已验证外层保持。将来若有，消费端把子层节点并进 `inside` 即可，不必改钩子 |
| `S4V-OB-02` | 窗口失焦：钩子依赖"窗口失去焦点时没有元素获得焦点，因此没有 `focusin`"。临时用例里派发 `window` 的 `blur` 事件不关闭，但这不等于真实 WKWebView 的行为 | 与 DESIGN §8.3 的写法一致（"离开窗口不关闭"）；真实窗口未运行，留给打包应用 |
| `S4V-OB-03` | `ContextMenu` 在"按在不可聚焦的空白处"关闭时，清理阶段焦点在 body，于是焦点回到打开者 | O03 之前的行为就是无条件还焦点；这是收紧后的既有语义，不是回归 |
| `S4V-OB-04` | `TabStrip.openTabMenu` 清掉 `focusActive` 这一改动没有独立用例（O03 提交只加了"焦点离开关闭"的用例） | 代码路径已读：菜单打开是一次新的渲染，若待处理的"聚焦活动 Tab"还在，会在该渲染后抢走菜单焦点并让它立刻关闭；清掉后整文件（含菜单相关用例）通过。要单独造这条回归需要伪造一个"改了状态但父组件没重渲染"的动作，超出本切片 |
| `S4V-OB-05` | All Tabs 的光标身份用 `shown.map(tab => tab.id).join("\n")`：过滤结果集不变时保持光标，Tab 增删/重排或标题改变导致集合变化时归零 | 与 `useListCursor` 的语义（列表变化才归零）一致；Tab id 不含换行，无碰撞风险 |
| `S4V-OB-06` | `AllTabsPopover` 用 `useLightDismiss(true, …)` 常量 `open`：只要挂载就监听 | `TabStrip` 只在 `allTabsAt` 非空时渲染它，挂载即打开，符合契约 |

## 6. 实际运行的命令与结果

1. 红 / 绿（每项的命令与断言见 §2、§3）：`npx vitest run <file> -t "<用例>"`，在 `/tmp/s4v-{f01,f02,o01,o03,s5red,s5-50}`（`node_modules` 软链）与 `/Users/.../wt/desktop-2.0-verify-s4/frontend` 各跑一次。红计数：F01 `1 failed、30 skipped`；F02 `1 failed、11 skipped`；O03 `2 failed、40 skipped`；O01 `1 failed、13 skipped`；S5-F01 `1 failed、7 skipped`；S5 50 处探针 `1 passed`（`{50,42,8}`）。绿计数：F01 `1 passed`、F02 `1 passed`、O03 `2 passed`、O01 `1 passed`、S5-F01 整文件 `8 / 8`。
2. O03 消费端临时用例（真实组件，未入库）：`npx vitest run src/components/primitives/scratch-o03.test.tsx` → **6 / 6 通过**（AnchoredPopover 内外按下与焦点离开、嵌套 Select、ProjectMenu 触发器、All Tabs 内外按下、Select 触发器、window blur）。结束后删除。
3. 关闭次数临时用例（未入库）：`AllTabsPopover` Escape 的 `onClose` 断言 1 次 → 红 `expected … 1 times, but got 2 times`；`ContextMenu` Escape 为 1 次。这是 `S4V-F02` 的证据；结束后删除。
4. 本分支最终 HEAD：`cd frontend && npx tsc --noEmit` → **exit 0**。
5. 本分支最终 HEAD：`npx vitest run` → **113 个文件 / 799 个测试通过**（含 `src/test/architecture.test.ts` 8 个、`TabStrip.test.tsx` 33 个、`CommandPalette.test.tsx` 15 个、`useLightDismiss.test.tsx` 3 个）。
6. `npx vitest run src/test/architecture.test.ts --reporter=verbose` → 8 个用例全过，含新用例 "catches a size transition and a time value after the first, written as longhands"。
7. `git cherry-pick fba8e77` → 干净，`88265b9`；`git cherry-pick 4bbb633` → `docs/desktop-2.0/verification/runs/README.md` 冲突（该提交新增的 04-57 / 04-59 两行在本分支还没有；另外两行是 05-12 红 / 绿），取全部新增行、清掉标记后 `git cherry-pick --continue`，`585c4f3`。
8. 归档报告读取（未运行探针）：`jq` 读 `2026-11-27T05-12-21Z-m1-s5-red/report.json` 与 `2026-11-27T05-12-56Z-m1-s5/report.json`，以及各自的 `report.md`（bundle 版本串给出 `c535260…-dirty` / `f1b8fd5…`，步骤 03 的 `ok` 与 `failures` 见 §3）。

## 7. 未能验证 / 限制

- **打包应用探针**（`scripts/ui-probe/run.mjs`）按指示没有运行；S5-IR-O01 的红 / 绿来自实现者归档的两份报告，我只核对了它们的 bundle 版本串、步骤 03 的结果与动画列表，并读了代码说明等待为什么不会提前满足。
- Playwright（可选）没有运行；本分支没有改应用行为（两处修复都在 Vitest 覆盖面上），全量 Vitest 与本会话的既有 Playwright 结论覆盖应用代码。
- 真实输入法组字、真实 WKWebView 的窗口失焦行为、`StrictMode` 下开发模式的双重 effect 没有在真实应用里验证；代码层面 `isComposing` / `keyCode 229` 与钩子 cleanup 已按契约核对。
- 没有运行 Go 测试 / `wails build`：本分支没有 Go 或 Wails 改动。

## 8. 结论

四个 S4 修复与两个 S5 修复均 **VERIFIED**：每项都有在父提交上先红、在本分支上转绿的命令与断言（S5-IR-O01 为归档红 / 绿 + 代码核对，打包应用未由我运行）。复核中另发现并修复两个 P3：`S4V-F01`（等待中的 `↩` 在查询改动后又回到原文本时复活）与 `S4V-F02`（All Tabs 的 `Esc` / `Tab` 关闭两次）。最终 HEAD 上 `tsc` 干净、全量 Vitest 113 / 799 通过；没有遗留的新缺陷。
