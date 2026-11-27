# S4V-F01 / S4V-F02 独立复核

> 复核者：`S4VFixVerify`（两项修复都不是本复核者所写，也没有参与其实现）。
> 运行时报告的模型：`local/combo/deepseek-v4.1-flash`（取自本次运行的 runtime 元数据）。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-verify-s4v`，分支 `review/desktop-2.0-verify-s4v`，起始 `e7dd81c`。
> 复核对象：`22c1eb3`（`S4V-F01`，父 `a90916d`）、`b591282`（`S4V-F02`，父 `22c1eb3`）。
> 契约：`docs/desktop-2.0/module-1-shell/DESIGN.md` §8.2（等待中的 `↩`：查询在答案到达前又改了就作废，包括改回同一文本）与 §8.3（弹出层在键盘焦点离开时关闭，焦点留在去处）。

## 1. 范围

- 读两个提交的 diff 与周边组件代码（`CommandPalette.tsx`、`AllTabsPopover.tsx`、`useLightDismiss.ts`、`TabStrip.tsx`、`Popover.tsx`）。
- 红 / 绿：保留新用例，只把**生产文件**退到修复的父版本；跑 `npx vitest run <file> -t "<用例>"` 记录失败原文，恢复后跑绿（单用例 + 整文件）。
- 回归探针（临时用例，跑完删除，不入库）：All Tabs 的 pick、Escape / Tab 的焦点、`rAF` 之前整树卸载；转到文件的同查询到达、无关重渲染、只改前缀。
- 没有修改主实现工作树 `wt/desktop-2.0-workbench`、Core、其它工作树；没有推送 / 合并 / 打标签；没有跑打包应用或 Playwright（按指示）。

## 2. 结论

| 项 | 结论 | 红（父版本生产文件 + 新用例） | 绿（本分支） |
|---|---|---|---|
| `S4V-F01`（`22c1eb3`）等待中的 `↩` 在查询改动后作废 | **VERIFIED** | `AssertionError: expected "vi.fn()" to not be called at all, but actually been called 1 times`，调用参数 `["src/foo.ts"]`（`CommandPalette.test.tsx:221`）；`Tests 1 failed \| 14 skipped (15)` | `-t` 单用例 `1 passed \| 14 skipped`；整文件 **15 / 15** |
| `S4V-F02`（`b591282`）All Tabs 的 `Esc` / `Tab` 只关闭一次且焦点回到按钮 | **VERIFIED** | `AssertionError: expected "vi.fn()" to be called 1 times, but got 2 times`（`TabStrip.test.tsx:356`）；`Tests 1 failed \| 32 skipped (33)` | `-t` 单用例 `1 passed \| 32 skipped`；整文件 **33 / 33** |

### 2.1 `S4V-F01` 代码核对

- 等待中的 `↩` 记下当时的完整查询；`useEffect` 每次渲染后先比较 `enterFor.current !== query`，不等即清空并返回，**先于** `files.waiting` 的判断。因此查询改动到再改回同一文本之间的任何一次已提交渲染都会作废它；只有查询未变、结果已到（`waiting === false`）才执行 `run(flat[0])`。
- 与 §8.2 一致：失败搜索（`found = null`、`error`）时 `flat` 为空，`run(undefined)` 什么也不做。

### 2.2 `S4V-F02` 代码核对

- `dismiss()` 先 `closeRef.current()`，再 `requestAnimationFrame(() => returnRef.current())`；`pick()` 不调用 `returnRef`。关闭导致 All Tabs 卸载、`useLightDismiss` 的 `focusin` 监听在 commit 清理阶段移除，下一帧还焦点时不再被读成第二次 dismissal。`Popover.tsx:44` 的 Escape 已经是同一模式。
- 两个现有 Escape 焦点断言改成 `waitFor`，行为（按钮获得焦点）不变；`onClose` 计数仍从 2 次降为 1 次（红 / 绿已证）。

## 3. 回归探针（临时，6 / 6 通过，未入库）

- `TabStrip` 真实消费端：`Enter` 选中 `t3`，活动 Tab 获得焦点，打开按钮未获得焦点，Tab 的 `onClose` 未被误调。
- 直接渲染 `AllTabsPopover` 并 pick：`onClose` 恰好 1 次，`returnFocus` 未被调用，打开按钮未获得焦点。
- `Tab` 关闭：`onClose` 1 次，打开按钮获得焦点。
- `Esc` 后立即整树 `unmount()`、再推进一帧 `requestAnimationFrame`：不抛错，`onClose` 仍为 1。
- 转到文件：等待中的 `↩` 经一次无关重渲染（查询不变）后，结果到达仍打开 `src/foo.ts`（同查询不被误作废）。
- 转到文件：`foo` → `/foo` 只改前缀、文件文本不变，等待中的 `↩` 仍被作废（符合"任何查询改动"）。
- 临时文件 `frontend/src/.../s4vv-probe.test.tsx` 两处，运行后已删除；工作树恢复干净。

## 4. 新发现

无。没有达到 `S4VV-Fnn` 级别的可复现缺陷；上述探针没有失败。

## 5. 实际运行

1. `cd frontend && npm ci`（183 packages）。
2. 绿 `npx vitest run src/components/app-shell/CommandPalette.test.tsx -t "an Enter left waiting is dropped when the query changes at all"`。
3. 红 `git checkout a90916d -- frontend/src/components/app-shell/CommandPalette.tsx` 后同一命令；`git checkout HEAD -- …` 恢复，整文件 15 / 15。
4. 绿 / 红 `npx vitest run src/workbench/tabs/TabStrip.test.tsx -t "Escape closes the list once and gives the focus back to the button"`；红用 `git checkout 22c1eb3 -- frontend/src/workbench/tabs/AllTabsPopover.tsx`，恢复后整文件 33 / 33。
5. 临时探针 `npx vitest run src/workbench/tabs/s4vv-probe.test.tsx src/components/app-shell/s4vv-probe.test.tsx` → 2 files / 6 tests 通过；随后删除。
6. 本分支最终 HEAD：`npx tsc --noEmit` → **exit 0**。
7. 本分支最终 HEAD：`npx vitest run` → **113 files / 799 tests 全部通过**。

## 6. 未能验证 / 限制

- 没有打包应用 / 真实 WKWebView：真实键盘、输入法组字、真实窗口失焦与后台标签对 `requestAnimationFrame` 的节流未验证；只按 §8.3 与代码路径核对。
- 焦点归还依赖消费端在 `onClose` 中同步卸载列表（`TabStrip` 的 `setAllTabsAt(null)` 即如此）。若未来有消费端保持挂载，延迟焦点仍可能触发第二次关闭；当前两个消费端都满足契约。
- 没有运行 Playwright、Go 测试或 `wails build`：本分支没有 Go / Wails / 应用行为改动。

## 7. 结论

两项修复均 **VERIFIED**：红都在父版本生产文件 + 新用例上复现，绿在本分支单用例与整文件上成立；要求的回归点（pick 的焦点、卸载不抛错、`Esc` 后焦点回按钮、同查询到达仍执行）都有探针证据。没有新增缺陷。
