# 模块 3：IDE 工作区 — 验收

> 验收条目的完整定义见 [../LC_DESKTOP_ACCEPTANCE_CRITERIA.md](../LC_DESKTOP_ACCEPTANCE_CRITERIA.md) §3.6（`AC-I-`）。本文记录模块 3 的条目**如何执行、何时执行过、结果与证据**。结果取值与三类证据的分法同 [../module-1-shell/ACCEPTANCE.md](../module-1-shell/ACCEPTANCE.md) §1。
> 本文目前覆盖 Agent 面板（`LC-D12`）、终端几何（`LC-D14`）与工作树系留（`INN-TETHER`，§5）。编辑器、文件读写、LSP、DAP 的条目（`AC-I-01`–`24`）等 VS Code 工作台（`LC-D13`）与 `CORE-REQ-02`，在那之前是 PENDING。

## 1. 探针里的"真实按键"指什么

打包应用探针的步骤可以请运行器经窗口服务器发送真实事件（`scripts/ui-probe/native-input.swift`，方法见 [../verification/UI_PROBE.md](../verification/UI_PROBE.md) §4）：

- **按键**以 `CGEvent` 投递到应用进程（`postToPid`）。事件经过 AppKit：菜单的快捷键（`⌃⌘1` / `⌃⌘2` 是"视图"菜单的项）由 AppKit 匹配，其余键交给 WKWebView，再到应用的键位注册表。它**不经过** HID 层，所以系统或其它应用的全局快捷键是否抢键、输入法组字，都不在其中。
- 下表"探针"列写"真实按键"的，指的就是这条路径；写"合成"的，是页面内的 DOM 事件；写"窗口尺寸"的，是探针经 Go 调整窗口大小（不是拖动窗口边缘）。

## 2. Agent 面板与终端几何

| 验收 | 内容 | 自动化 | 探针（打包应用） | 备注 |
|---|---|---|---|---|
| AC-I-25 | 第一次进入 IDE：面板停靠、新对话、Composer 不抢焦点 | PASS（`ide-agent-panel.spec.ts` 第 1 项，含"不抢焦点"断言） | PASS（`m3-panel/02–03`：真实 `⌃⌘2` 进入 IDE，面板停靠在新对话上） | 探针没有断言焦点；焦点只由 Chromium 测试证明 |
| AC-I-26 | 面板里发送任务；运行期间去 Agents 再回来 | PASS（第 1 项：Agents 标题行不多 Tab；第 3 项：往返零 Core 读取、Tab 与草稿不变） | PASS（`m3-panel/03–07`：真实 Core 会话，假模型约 10 秒的流；运行中切到 Agents，标题行没有该对话的 Tab、侧栏列出它；切回后状态 `completed`、面板里是完整回复 `part 0 … part 39`；空闲时再往返一次，零 Core 读取，草稿与面板位置不变；模式切换都是真实 `⌃⌘1` / `⌃⌘2`） | "零 Core 读取"在空闲往返上测量（`05 → 07`）；运行中的往返会收到运行事件，不计数 |
| AC-I-27 | 打开终端、拖高终端：面板不动，终端与编辑器区同宽 | PASS（第 2 项：打开后面板矩形不变；拖动分隔条拉高 120px 后面板仍不变，编辑器区让出同样的高度） | PASS（`m3-panel/07–08`：真实 `` ⌃` `` 打开终端；面板前后都是 `x 1014 · y 40 · 420 × 854`；终端 `692 × 280`，右缘与编辑器区对齐） | 拖高只在 Chromium 验证。红 / 绿：恢复旧结构的临时副本上第 2 项失败（面板高 854 → 568），见 [IMPLEMENTATION.md](IMPLEMENTATION.md) §4 |
| AC-I-28 | `⌘L`（焦点在终端）；空 Composer 的 `Esc`；`⌘I` / `⌥⌘B` | PASS（第 4、5 项） | PASS（`m3-panel/08–11`：焦点在终端时真实 `⌘L` 把光标放进面板 Composer，草稿还在；真实 `⌥⌘B` 关闭面板、编辑器区变宽；再按一次重开，同一对话、同一草稿） | 空 Composer 的 `Esc` 与 `⌘I` 只在 Chromium 验证 |
| AC-I-29 | 窗口窄于 1024：不停靠；`⌘L` 以抽屉打开；`Esc` 关闭；变宽后回到停靠 | PASS（第 6 项） | PASS（`m3-panel/11–13`：窗口尺寸改为 900 → 面板不显示；真实 `⌘L` → 抽屉里是同一对话，光标在 Composer；真实 `Escape` → 抽屉关闭；窗口尺寸改回 1440 → 面板回到停靠） | |
| AC-I-30 | 重启后面板 Tab、活动对话、开合恢复；草稿不保存；保存的数据里没有对话内容 | PASS（`persistence.test.ts`：两个对话与开合的保存与读取、旧数据与损坏数据） | PASS（`m3-panel/13–14`：真实退出并重启进程；IDE 在前，面板 Tab 与活动对话一致，回复从 Core 重新读出；草稿为空；本机保存的工作台数据 435 字符，不含回复文本与草稿） | 探针里面板只有一个对话；两个对话由 Vitest 覆盖 |
| AC-I-31 | 删除 / 归档面板里的对话；第 9 个对话 | PASS（`useWorkbenchRoute.test.tsx`：删除与归档都从面板移除，项目载入时移除不存在的会话——这两项对去掉面板移除逻辑的实现为红；`ide-reducer.test.ts`：第 9 个对话时最前面的 Tab 让出） | PENDING（探针场景未覆盖） | |
| — | 两个工作区的右侧栏同时挂载，背后一侧不可交互 | PASS（`inspector-column.test.ts`；视觉测试） | PASS（`m3-panel/05–07`：往返后面板位置、草稿、焦点不变） | |

## 3. 回归：模块 1 的打包应用场景

`2cce87c` 改动了外壳（右侧栏、底部面板的位置）与 Composer 的数据层，模块 1 的四个场景在同一个探针包上重跑。

| 场景 | 结果 | 说明 |
|---|---|---|
| `m1-s3`（IDE 外壳，13 步） | 13 / 13 | 两步的视图计数选择器改为只数 `.mode-stack` 的子项（[IMPLEMENTATION.md](IMPLEMENTATION.md) §2），行为断言不变 |
| `m1-r3`（标题行，16 步） | 16 / 16 | |
| `m1-s2`（设置，8 步） | 8 / 8 | |
| `m1-s0`（Tab、导航、运行中的对话等，26 步） | 第一次在第 15 步失败（运行器在第一个失败处停止，14 / 15）；断言不变重跑两次都是 26 / 26；修正断言后 26 / 26 | 第 15 步三个活动圈读到 49° / 50° / 50°，断言要求完全相等；重跑时读数都相等（79° / 79° / 79° 等）。这是逐个读取的时间差，不是圈没有同步（`M3-L03`，[../REVIEW_LEDGER.md](../REVIEW_LEDGER.md)） |

## 4. 执行记录

每次执行追加一行；失败的执行保留。运行报告与快照的副本在 [../verification/runs/](../verification/runs/README.md)。

| 日期 | 方式 | 基线 | 环境 | 结果 | 证据 |
|---|---|---|---|---|---|
| 2026-11-25 | 自动化：`npm run build`、Vitest、Playwright（Chromium）、`go build / vet / test` | `2cce87c` 的内容（提交前的工作区） | macOS 27.0.1（arm64）；Playwright Chromium | 构建通过；Vitest 102 个文件 714 项通过；Playwright 159 项通过；Go 通过 | [IMPLEMENTATION.md](IMPLEMENTATION.md) §4 |
| 2026-11-25 12:47 | 探针 `m3-panel`（14 步） | 探针包 `8194097-dirty`，构建于 12:46Z，前端与 Go 代码即 `2cce87c` | 同上；Core `v0.1.4`；本地假模型 | **14 / 14**。发现 `M3-L02`：终端里的 zsh 读了 Owner 的 `~/.zshenv`（快照可见报错与 jenv 输出） | `runs/2026-11-25T12-47-19Z-m3-panel/` |
| 2026-11-25 12:55–13:00 | 探针回归 `m1-s3`、`m1-r3`、`m1-s0`、`m1-s2`；`m1-s0` 失败后断言不变重跑两次，修正断言（13:00:35Z）后再跑一次 | 同一探针包 | 同上 | 见 §3 | `runs/2026-11-25T12-55-28Z-m1-s3/`、`…T12-56-06Z-m1-r3/`、`…T12-56-35Z-m1-s0/`（失败的一次）、`…T12-57-11Z-m1-s2/`、`…T12-58-26Z-m1-s0/`、`…T12-59-09Z-m1-s0/`、`…T13-00-46Z-m1-s0/`（修正后） |
| 2026-11-25 13:07 | 探针 `m3-panel`，`M3-L02` 修复后 | 同一探针包；运行器把 `ZDOTDIR` 指向隔离的主目录 | 同上 | **14 / 14**；终端只显示系统默认的提示符 | `runs/2026-11-25T13-07-13Z-m3-panel/` |
| 2026-11-25 | Playwright：`ide-agent-panel.spec.ts`（加"不抢焦点"与"拖高终端"后） | 工作区 | Chromium | 6 / 6 | — |
| 2026-11-25 | Vitest：`useWorkbenchRoute.test.tsx`（面板随删除 / 归档 / 载入移除） | 工作区 | jsdom | 9 / 9；去掉两处 `chatDrop` 的副本上两项为红 | — |
| 2026-11-28 | 自动化：`go build / vet / test`、`tsc`、Vitest、Playwright（Chromium） | `cf2cae6`–`d097c15` 与本节提交 | 同上 | 见 [IMPLEMENTATION.md](IMPLEMENTATION.md) §5.3 | — |
| 2026-11-27 17:23（UTC） | 探针 `m3-tether`（10 步） | 探针包 `d863c3f-dirty`，构建于 17:23Z；未提交的是本切片的设计 / 实现 / 验收条目文档（截图脚本 `design-lab/tether-screens.lab.ts` 不进应用），应用代码即 `d863c3f`。`M3-L07`、`M3-L08` 两处界面修正在这之后，**不在这个包里**（由 Vitest 与夹具截图覆盖） | 同上；Core `v0.1.4`；不发模型请求（两个会话都没有启动） | **10 / 10** | `runs/2026-11-27T17-23-35Z-m3-tether/`（4 张 WebKit 网页快照；该报告 `hasFocus` 为假，快照证明 DOM 与计算值，不证明窗口层面的绘制） |
| 2026-11-27 17:23–17:30（UTC） | 探针回归：`smoke`、`m1-s0`、`m1-s2`、`m1-s2r`、`m1-r3`、`m1-s3`、`m1-s4`、`m1-s5`、`m3-panel`、`m2-a1`、`m2-a1b`、`m2-a2`、`m2-a3`、`m2-a4`、`m2-a5`、`m2-a6` | 同一探针包 | 同上 | 16 个场景全部通过，188 步（连同 `m3-tether` 共 17 个场景、198 步） | `runs/2026-11-27T17-23-58Z-smoke/` 至 `…T17-29-55Z-m2-a6/`（只存报告） |

## 5. 工作树系留（`INN-TETHER`，DESIGN §4）

探针 `m3-tether` 在打包应用里经真实 Core 运行：一个临时 Git 项目，两个会话（A 在自己的工作树，B 在项目检出），都**没有启动**，所以不发模型请求。"真实按键 / 点击"指 §1 的路径。

| 验收 | 自动化 | 探针（打包应用，`m3-tether`） | 备注 |
|---|---|---|---|
| AC-I-32 跟随工作树会话 | PASS（`workspace-modes.spec.ts`"the IDE follows a worktree session…"；`useTether.test.ts` 6 项；`ExplorerView.test.tsx`、`SearchView.test.tsx`、`useCheckoutStatus.test.tsx` 经 endpoint 读另一个检出；Go `worktree_test.go` 会话作用域的搜索 / 找文件 / 显示） | PASS（`03–04`：侧栏点开 A，真实 `⌃⌘2`；检出段 `lumencortex/ed374524c36c4cdc. 跟随会话：Alpha worktree` 带链接标记；资源管理器标题写同一分支；树 `docs`、`src`、`README.md` 由 Core 从 A 的工作树列出，`.git` 指针文件在根上隐藏（`M3-L05`）） | 源代码管理、差异编辑器、转到文件在探针里没有逐一点开；由 Vitest 的 endpoint 测试覆盖 |
| AC-I-33 固定、再跟随、重启 | PASS（`ide-reducer.test.ts`"pins and unpins…"；`persistence.test.ts` 系留的保存与读取、旧数据读作跟随项目检出、损坏数据拒绝；Playwright 同上一项的固定与再跟随） | PASS（`07–10`：真实点击打开检出菜单，"跟随当前会话"已勾、A 的工作树已勾，选项菜单打开时从 Core 读取；真实点击固定到项目检出；Agents 里把 B 带到前面，固定不变；固定到 A 的工作树后真实退出并重启：IDE 在前、固定在 A、树从 Core 重新读出；再勾选跟随，回到最近带到前面的 B，即项目检出） | |
| AC-I-34 面板里切换会话 | PASS（`reducer.test.ts`"follows the session brought to the front in either workspace, and nothing a restore brings"） | 未覆盖 | |
| AC-I-35 两个检出来回切换 | PASS（`ide-reducer.test.ts`：换出 / 换入编辑器布局、同一检出只更新会话与分支、不存空布局、最多 6 个、移除不存在的资源） | 未覆盖（探针里没有打开编辑器） | |
| AC-I-36 运行中的终端不跟着走 | PASS（Playwright：固定后旧终端标签加"≠ IDE"，新终端写"Project checkout"并拿到键盘；Go `app_inspector_test.go`：会话终端在会话工作树启动、未知会话被拒） | PASS（`04–08`：真实 `` ⌃` `` 打开终端，标签写 A 的分支；真实按键 `touch tetherwt` + Return，Core 的 A 状态里出现这个未跟踪文件、项目检出里没有；固定到项目检出后旧终端标签保持 A 的分支并加"≠ IDE"；新终端写"项目检出"，在其中键入 `touch tetherpj` 后文件出现在项目检出、不在 A） | 第二个终端的键入走 xterm 自己的输入路径（文本框上的合成 `insertText`），不是真实按键：真实按键会经过当前输入法，在 Owner 的机器上是拼音（17:10Z 的一次运行在提示符上看到"投产 tetherpj"）。真实按键进 shell 由步骤 05 证明 |
| AC-I-37 会话或工作树不见了 | PASS（`useTether.test.ts`"keeps the checkout in front and reports why…"；`ExplorerView.test.tsx`"offers the project checkout when a worktree's root cannot be read"） | 未覆盖 | 夹具截图 `tether-failed-1440-dark.png` |
| AC-I-38 借用者、迟到结果、去重 | PASS（`useTether.test.ts`：经所有者访问、丢弃较早意图的迟到结果、菜单里每个工作树只列一次并跳过本地与读不到的会话） | 未覆盖 | |
| AC-I-39 未保存的编辑器 | N/A：编辑器只读，没有未保存的缓冲区；触发条件见条目定义（`CORE-REQ-02`） | — | |

两处界面修正在本节验收时发现（[../REVIEW_LEDGER.md](../REVIEW_LEDGER.md) 模块 3）：菜单里选中项与悬停项同为一块底色，在检出菜单里看不出哪个是当前的（`M3-L07`）；终端标签对项目检出也画工作树图标，与检出段不一致（`M3-L08`）。

截图：夹具 [screenshots/README.md](screenshots/README.md)"工作树系留"；真实 Core 的网页快照在 `runs/2026-11-27T17-23-35Z-m3-tether/`。

**独立审核**：INDEPENDENT_REVIEW_PASSED WITH FIXES（`I3TReview`，[../reviews/m3-i3t/REVIEW.md](../reviews/m3-i3t/REVIEW.md)）。一项 P3（`I3T-IR-F01`：打开另一个项目的第一帧经上一个项目的会话启动终端、读源代码管理）由审核者修复，实现负责人复核红 / 绿 **VERIFIED**；审核者在 Chromium 里补量了 `AC-I-32` 的六个调用零交叉、`AC-I-33` / `AC-I-35` 含重载的往返、560 / 820 / 1440 × 两套主题下检出段与终端标签不裁切。观察项的处理见 [../REVIEW_LEDGER.md](../REVIEW_LEDGER.md) 模块 3（`aadf023`）。修复后的打包应用回归（探针包 `aadf023-dirty`，22:58Z，应用代码即 `aadf023`）：`m3-tether` 10 / 10、`m3-panel` 14 / 14、`m1-s3` 13 / 13（`runs/2026-11-27T22-59-*`）。`F01` 走的路径（打开另一个项目的第一帧）不在场景里，由 Vitest 证明。

## 5a. 只读文件编辑器（切片 I3-E1，DESIGN §2.5）

在 `feat/desktop-2.0-ide-editor`（起于 `feat/desktop-2.0-harness` `86ef5c3`）上、经本地 Core（`wt/core-req-02-host-file-read`，`CORE-REQ-02` 读取）构建；该分支不可发布（`LC-D15`）。打包应用的运行在探针包 `8a259ff-dirty` 上：01:00Z 一次的应用代码即 `8a259ff`，01:08Z 一次另含本节末"补充"的 `listedSize`；记录在 [verification/runs/](../verification/runs/README.md)。

| 验收 | 条件 | 自动化 | 打包应用 | 备注 |
|---|---|---|---|---|
| AC-I-40 打开真实内容 | 从资源管理器、搜索结果、转到文件、源代码管理打开一个文件：显示 Core 读到的内容，TextMate 高亮；`L<n>` 位置滚到并高亮该行；`⌘F` 查找可用 | PASS（`workspace-modes.spec.ts`"Explorer: a click previews…"：资源管理器打开 `README.md`，`mtk*` 记号类多于 3 种；搜索结果打开 `runtime.go`，活动行号为 42） | PASS（`m3-editor/03`：资源管理器双击 `util.ts`，第一次打开 504 ms、着色 656 ms（01:00Z；01:08Z 一次为 462 ms、着色 626 ms），7 种记号类；`/07`：真实 `⌘F` 进入编辑器的查找框；`/11`：真实 `⌘P` 打开 LC 的转到文件并从中打开 `big.txt`） | 从源代码管理打开没有逐一点开：它与资源管理器走同一个 `openFile` 动作 |
| AC-I-41 走对检出 | 跟随工作树会话时读工作树里的版本，固定到项目检出时读项目检出的版本；两个检出同一路径内容不同时各显示各的 | PASS（`checkout-endpoint.test.ts`：工作树的 `readFile` 只走 `sessionReadWorkspaceFile(<会话>)`，项目检出只走 `readWorkspaceFile`；把工作树一侧改成项目调用时 2 项失败；Go `TestSessionReadWorkspaceFileReadsTheSessionsCheckout`：同一路径在工作树与项目检出读出不同内容） | 未覆盖 | 打包应用的系留场景（`m3-tether`）没有在工作树里打开文件 |
| AC-I-42 只读 | 键入、粘贴、删除都不改变内容，出现只读提示，提示写明原因；没有保存入口 | PASS（Playwright：键入 `x` 后内容不变、提示原文"Editing and saving need Core's host write…"，可访问名带"read-only"） | PASS（`m3-editor/05–06`：真实点击编辑器、真实按 `x`；内容不变，提示"编辑与保存需要 Core 的宿主写入，尚未授权。"） | 粘贴与删除没有单独按：VS Code 的 `readOnly` 对所有编辑命令是同一道闸，三者走同一路径 `[INFERENCE]` |
| AC-I-43 读不出来的文件 | 二进制、超过 4 MiB（写出大小）、LumenCortex 状态文件、不存在（已删除，可关闭 Tab）、非普通文件各有一句说明；其他错误显示原文与"重试" | PASS（Go `TestReadWorkspaceFileReturnsTheFileOrCoresReason`：五种原因与越出检出的错误；过大文件的大小取自 Core 的目录列表，去掉时红"size 0, want 4194305"；`useWorkspaceFile.test.ts`：删除后成为 `not_found`、失败显示原文、"重试"再读；Playwright：`logo.png` 显示"Binary file…"） | PASS（`m3-editor/10`：打包的适配层对七个路径给出 `too_large`、`binary`、`protected`、`text`（`.lumencortex/mcp.json` 不受保护，与 Core 测试一致）、`not_regular`、`not_found`、越出检出为错误；`/11`、`/12`：过大与二进制的说明） | 过大文件的大小见本节末"2026-11-28 补充" |
| AC-I-44 新鲜度 | 磁盘上的文件被改后，重新激活 Tab 或窗口重获焦点显示新内容；修订没变时重新激活不动光标、滚动与选区 | PASS（`useWorkspaceFile.test.ts`：同一修订再读时状态对象不变（编辑器据此保留视图状态），新修订替换；把这条规则去掉时该项失败；`edit.committed` 只对同一路径再读） | PASS（`m3-editor/04–05`：探针终端改写 `util.ts`，修订 `tw4ezu3d` → `yccfmbbx`；打开 `README.md` 切走，再点回 `util.ts` 的 Tab（`probe.click`，合成的 DOM 事件，不是真实点击），显示新内容） | 光标与滚动的保留由状态对象不变推出，打包应用里没有逐项量 |
| AC-I-45 首次加载 | 第一次打开文件前不加载编辑器代码；加载期间显示骨架、不白屏；之后打开文件不再等待加载 | PASS（生产构建对比：`index.html` 首屏资源 2 个，HEAD 1096.6 KiB、`7aed37e` 1088.6 KiB；入口不引用 `@codingame`、不静态导入 `engine-*`；编辑器块 `engine-*.js` 7.3 MiB（gzip 1.89 MiB）只被动态导入） | PASS（`m3-editor/02`：Agents 在前时页面里没有 `engine-*` 的 `link` / `script`，`MonacoEnvironment` 未定义；`m3-editor-memory/03`：IDE 在前、资源管理器已列出、未打开文件时 `MonacoEnvironment` 仍未定义；`m3-editor/03` 打开文件后才加载 `engine-*`） | **条件修订**：原写"首屏字节与 `c19d7cb` 相同"。入口长了 8.0 KiB（包装组件、读取钩子、文案），不可能逐字节相同；C3 要守的是 7.3 MiB 的编辑器不进首屏，这一条成立。见 DESIGN 修订记录。加载中的骨架没有截到：第一次打开 504 ms（01:08Z 一次 462 ms）内完成，探针在就绪后才截图 |
| AC-I-46 键位 | 编辑器聚焦时 `⌘F`、`⌘G`、`⌘/` 归编辑器；`⌘L` 询问 Agent；`⌘W` 关闭 LC 的 Tab；`⌘P` 打开 LC 的转到文件；`⌃⌘1` 回到 Agents | PASS（`useKeybindings.test.tsx`：代码编辑器不算文本框，`⌥⌘←/→` 仍在编辑器之间切换） | PASS（真实按键：`/07` `⌘F` 进查找；`/08` `⌘L` 焦点到 Composer；`/09` `⌘W` 关掉 LC 的 `util.ts` Tab；`/10–11` `⌘P` 打开 LC 的转到文件） | `⌘G`、`⌘/`、`⌃⌘1`（从编辑器内）没有在打包应用里按；`⌘G`、`⌘/` 是 VS Code 自己的键，LC 不绑定 |
| AC-I-47 外观与内存 | 浅 / 深两套界面颜色来自 LC token；560 / 1024 / 1440 宽不裁切；打包应用 IDE 就绪后 WebContent RSS 增量不超过 +505 MiB（C2）；没有扩展宿主 Worker（C6） | PASS（Playwright 的 IDE 用例在 1440 宽；`engine.ts` 把编辑器背景、行号、光标、选区、查找、滚动条、浮层等 34 项映射到 LC token；C6 由代码保证：`getExtensionServiceOverride({ enableWorkerExtensionHost: false })`，`getWorker` 只建编辑器与 TextMate 两种 Worker） | PASS（`/03` 深色 1440、`/14` 浅色 1440（背景 `rgb(255, 255, 255)` 即浅色 `--surface-content-solid`）、`/15` 浅色 560：编辑器头的范围标记与动作都在组内，页面里没有 `iframe`。内存见下） | 语法颜色来自 VS Code 默认主题（Dark / Light Modern），不是 LC token：LC 只有五个语法色，表达不了 TextMate 主题（`engine.ts` 注释）。1024 宽没有在打包应用里截；打包应用里没有枚举运行中的 Worker |

**C2 内存（`m3-editor-memory`，探针包 `8a259ff-dirty`）。** 外部采样器每 250 ms 读一次本次新起的 WebContent 进程的 RSS（`ps`），每个状态保持 8 s，取其中位数：

| 状态 | 样本 | RSS 中位数 | 相对"IDE 在前、未打开文件" |
|---|---|---|---|
| IDE 在前、资源管理器已列出、未打开文件 | 23 | 102.6 MiB | — |
| 打开并着色 `util.ts` | 22 | 455.9 MiB | +353.3 MiB |
| 再打开 `README.md` | 25 | 519.4 MiB | +416.9 MiB |

整次运行的峰值比基线高 +417.1 MiB，低于 C2 的 +505 MiB。原始采样（`rss.log`，时间戳 / pid / KiB）与运行前已有的 WebContent pid 一并存档：[verification/runs/2026-11-28T01-02-26Z-m3-editor-memory](../verification/runs/2026-11-28T01-02-26Z-m3-editor-memory/report.md)。只量了两个小文件；大文件与多组的内存没有量。

**2026-11-28 补充：过大文件写出大小（`2bcff4b`）。** 第一次验收时 `too_large` 的说明没有大小（Core 只在错误文字里给大小，适配层按设计不解析错误文字）。现在适配层从同一检出的目录列表取该文件的大小（`listedSize`，Core 的 `DirEntry.Size`），页面写"大小 4.8 MB；超过 4 MiB 的文件…"；列表里已经没有它时不写大小。Go 测试见上；打包应用 `m3-editor/11` 断言该文字（运行 `2026-11-28T01-08-48Z-m3-editor`，15 / 15）。

## 6. 需要 Owner 在打包应用里确认的（OWNER_CHECK）

1. 中文输入法：在面板 Composer 里组字时按 `Esc` 不把焦点交回编辑器、按 `Enter` 选字不发送。
2. 在你的机器上真实按下 `⌘L`、`⌥⌘B`、`⌃⌘1` / `⌃⌘2`：各自生效，没有被系统或其它应用的全局快捷键抢走（探针的按键不经过这一层，见 §1）。
3. VoiceOver：面板的会话 Tab（标题、运行中）、历史菜单（标题、状态、时间）的朗读。
4. 观感：1440 宽下面板的密度与留白；窄窗抽屉的出现与收起（参考截图 [screenshots/](screenshots/README.md)）。
5. 系留：在一个真实的工作树会话里切到 IDE，检出段与资源管理器写的是你预期的分支；固定 / 跟随在你的日常切换里是否打扰；终端里用拼音输入时组字与提交正常（探针没有走输入法）；VoiceOver 读检出段（"IDE 当前操作的检出：…，跟随会话：…"）。
6. 只读编辑器：真实打开几个你常用语言的文件，看语法颜色与 LC 的深浅主题是否协调（语法色来自 VS Code 默认主题，`AC-I-47` 备注）；在编辑器里按 `⌘G`、`⌘/`、`⌃⌘1`；用拼音输入法在只读编辑器里按键，提示照常出现、没有残留的组字框。
