# 独立审核台账

规则（工作区 `AGENTS.md`，"Review ownership and finding closure"）：发现问题的审核者是该问题的负责人，负责复现、定位、修复、回归与举证；**实现者 / 修复者不能给自己独立 PASS**，修复由未参与该修复的另一方复核后才能关闭。

| 字段 | 含义 |
|---|---|
| ID | `M<模块>-R<轮次>-F<序号>`；实现过程中由实现负责人在审阅时发现并已修复的问题记为 `M<模块>-L<序号>`（不计入独立审核） |
| 严重度 | P0 数据丢失 / 安全；P1 很可能出现的错误行为；P2 边界情况下的错误或有实际成本的可维护性问题；P3 轻微 |
| 状态 | OPEN → FIXED（发现者已修复并自验）→ VERIFIED（另一方复核通过）；或 DEFERRED（写明原因与需要的决定） |

## 模块 1

### 实现期间由实现负责人审阅发现并修复的问题（非独立审核）

| ID | 严重度 | 问题 | 修复提交 |
|---|---|---|---|
| M1-L01 | P3 | `move` 动作对非有限的目标位置没有防护，可能把 Tab 插到首页之前；随机测试的 Tab ID 池很快失效 | `37f6d9a` |
| M1-L02 | P1 | 发送后切换 Tab，稍后返回的读取把上一个对话的消息写入当前对话，当前对话变空 | `5e62ccb` |
| M1-L03 | P2 | 新建对话时 Tab 先于会话列表渲染，出现一帧"对话不可用" | `5e62ccb` |
| M1-L04 | P2 | 对话已不存在的 Tab 显示新建任务输入框 | `5e62ccb` |
| M1-L05 | P2 | "深色主题"视觉测试实际运行在浅色下 | `5e62ccb` |
| M1-L06 | P2 | 视觉测试桩默认跨加载保留 Tab，削弱了其它测试的干净起点 | `5e62ccb` |
| M1-L07 | P2 | `⌃Tab` 绕过模态层规则，可在对话框背后切换 Tab | `fd79dc2` |
| M1-L08 | P2 | 560 宽、对话 Tab 活动时，标题行的 Tab 列表只剩 72px，活动 Tab（最小 104px）被切掉；列表滚动时活动 Tab 的图标或关闭按钮落在 24px 渐隐里。打包应用 `m1-s0/23` 发现；Chromium 回归测试只在"设置"Tab 活动时量过。根因之一：`min-width: min(var(--tab-min-w), max-content)` 不是合法值（数学函数不接受固有尺寸），声明被丢弃后 `min-width: auto` 让非活动 Tab 保持整段标题。修复见 `LC-D11` | `e5c23dc` |
| M1-L09 | P2 | 刚发送任务就切换项目时没有确认，运行被停止：确认依据的是窗口自己的运行数，它比 Core 晚一个往返（StartAgent 的回复、`run.started`）。打包应用 `m1-s0/16` 发现。现在请求切换时向 Core 读取运行数，读不到时才用窗口的数（`useProjectSwitch`；两个新单测对旧实现为红） | `dbe39b2` |
| M1-L10 | P3 | `app.spec.ts`"⌘W 关闭设置 Tab，重新打开保留未保存的修改"偶发失败：重新打开后"同时运行的 Agent"显示已保存的 4，而不是输入的 9（失败截图里 Tab 与"通用"分页都正常）。只在主机高负载时出现过两次（全量 1/189、单测重复 1/3，1 分钟负载约 8、15 分钟约 30）；正常负载下 20/20、页面 CPU 节流 4×/8× 下 20/20、逐步插桩 30/30 都没有复现，故机制未定。已确认：桩的配置是常量，不会经 `setDraft(null)` 重置；`SettingsView` 在"通用"以外的分页**卸载** `GeneralPane`，草稿只存在组件状态里，任何一次分页抖动或重新挂载都会丢失它。另外测试名写"provider edit"，实际改的是并发数。处置：根治放进 S2-R——草稿移入显式 `DraftStore`，跨分页、关闭重开、Agents / IDE 宿主移动都保留，用确定性测试（切走分页再切回、卸载再挂载）证明；同时更正测试名并为 Playwright 打开失败时保留 trace。**FIXED（2026-11-26，实现负责人自验；待独立复核）**：草稿在 `DraftStore`（module-1-shell DESIGN §7.3）。红 / 绿：同一组步骤（通用里输入 6 → 切到模型 → 关闭 → 回到通用）在修复前的 `f447de5` 上读回已保存的 4（红；临时工作树里的一次性测试，用后删除），在修复后为 6（`SettingsSheet.test.tsx` "keeps an unsaved edit across pane switches and closing the sheet, and marks its pane"）。Playwright 用例更名为 "an unsaved concurrency edit survives a pane switch, ⌘W and reopening, and the IDE host"，模型面板另有 `AC-G-03` 用例；`playwright.config.ts` 失败时保留 trace；Playwright 全量 193 / 193；打包应用 `m1-s2r/12–17`（`2026-11-26T08-30-53Z`）与模型面板 `19–22`（22 / 22，`2026-11-27T01-51-20Z`）。原先的偶发触发始终没有复现，修复去掉的是这一类失败（草稿只在组件状态里），不是某个时序 | `f8a3bbb`；trace 与两个 Playwright 用例 `9290fa7` |
| M1-L11 | P3 | Provider 表单的协议选项与说明写作"[OI] Compatible"（中英文都是），视觉测试桩的 OpenAI Provider 名为"[OI]"；同一页的快速添加写的是"OpenAI"。来源 `7d9fa49`（2026-10-19），把原来的"OpenAI Compatible"整体替换掉了，那次的报告没有说明原因。打包应用 `m1-s2r/21` 的快照里发现。改回"OpenAI Compatible"，与同级的"Anthropic Messages"一样用协议本身的英文名；包 ID `openai-compatible` 不变，不需要迁移。组件测试改为按新名称断言（没有单独在旧文案上跑红）；快照 `2026-11-27T01-51-20Z-m1-s2r/21-model-reopened.png` | `c88501f` |

### 独立审核

#### R3（2026-11-24）

审核者 `R3IndependentReview`，运行时报告的模型 `local/combo/deepseek-v4.1-flash`；工作树 `wt/desktop-2.0-review-r3`，分支 `review/desktop-2.0-r3-independent`。范围：`a0ff287`（探针）、`a97bda4`（标题行 R3）与 Carbon 发现 CARBON-F01 的复核。结论：**PASS WITH FIXES**。按指示没有运行会向共享桌面发送真实输入的打包应用探针（原生几何与真实拖动见 [module-1-shell/ACCEPTANCE.md](module-1-shell/ACCEPTANCE.md)）。

| ID | 严重度 | 问题 | 负责人 | 修复 | 状态 |
|---|---|---|---|---|---|
| CARBON-F01 | P1 | 打开多个 Tab 后标题行的可拖动区坍缩（1440 宽 24px，560 宽 12px） | Carbon 提出；实现负责人修复 | `a97bda4` | **VERIFIED**（R3 审核者：修复前 24 / 24 / 24 / 12px 为红，修复后 104 / 104 / 56 / 56px 为绿） |
| R3-IR-F01 | P1 | 列表与内容同宽时（Tab 少的常见情形），指针拖动的 Tab 落不到最后一位：落点取自被夹在列表内的绘制位置，最多到达最后一个 Tab 的中心 | R3 审核者 | 审核分支 `5b72791`，摘入本分支为 `dcf214b` | **VERIFIED**（M1S3 审核者：jsdom 用例在 `7d45bdd` 为红、HEAD 为绿；真实鼠标用例在全量运行中通过） |
| R3-IR-O1 | P3 | `setToolbarStyle:` 没有 macOS 11 版本保护，而 Wails 以 10.13 为最低版本构建 | 观察项，实现负责人修复 | `72486be` | **VERIFIED**（M1S3 审核者：`clang -fsyntax-only -mmacosx-version-min=10.13 -Werror=unguarded-availability-new` 对父提交报错、对修复后通过） |
| R3-IR-O6 | P3 | 设计系统写"钉住 Tab 标题截断到 12 字"，代码是 8 | 实现负责人 | 文档改为 8 个字符（文档以代码为准），随本次文档提交 | **VERIFIED**（`DESIGN_SYSTEM.md` 与 `TabStrip.tsx` `PINNED_TITLE_CHARS = 8` 一致，按码点计） |
| R3-IR-O7 | P3 | `native-input.swift` 注释说按层级跳过 Dock，实际按进程 | 实现负责人 | `cf3e250` | FIXED |
| R3-IR-O2 / O3 / O4 / O5 / O9 | P3 | 只在探针构建中的代码：快照超时的泄漏；快照路径不解析符号链接；拖动只对起点做命中测试；`findAppPid` 在同一包并行运行时可能认错进程；`compactTitlebarState` 跨线程读普通静态变量（只有探针读它） | — | — | DEFERRED：没有可达的触发路径；探针开始接受不受信页面内容或并行运行时再处理 |
| R3-IR-O8 | — | `.tabstrip` 外层与"＋"之间的 4px 间隙可拖动窗口 | — | — | 按设计：间隙不是控件，属于拖动区 |

复核结果（M1S3 审核者，2026-11-25）：上表 FIXED 项与模块 1 的 M1-L08、M1-L09 均 **VERIFIED**。M1-L08：新的 `titlebar-drag.spec.ts` 在父提交 `806288f` 上 @1440 / 1180 / 820 / 560 为红，修复后 9/9 为绿；M1-L09：两个新单测在 `e5c23dc` 为红、HEAD 为绿，`countActiveRuns` 读 `GetState`（即 `supervisor.Runs()`，与 `quit.go` 同源）。

#### M1S3（2026-11-25）

审核者 `M1S3IndependentReview`，运行时报告的模型 `local-anthropic/combo/claude-opus-5-5`（另用两个只读 `scout` 子代理找问题，其提出的每个问题由审核者本人复现并修复）；工作树 `wt/desktop-2.0-review-m1s3`，分支 `review/desktop-2.0-m1-s3`（`31fae2d` 之上 7 个提交，HEAD `705ec13`）。范围：截至 `31fae2d` 的 S3（模式切换、IDE 外壳、Focus Pulse）及上节 FIXED 项的复核。结论：**PASS WITH FIXES**。"红 / 绿"指新测试单独放到 `31fae2d` 上失败、在修复后通过。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 → 本分支） | 状态 |
|---|---|---|---|---|---|
| M1S3-IR-F01 | P2 | Focus Pulse 的到达动画在每次 Agents→IDE 切换时重放；到达后 400ms 内处理掉的项让 `is-fresh` 永久留下 | M1S3 审核者 | `0efc826` → `09ab634`（与 `9c6fd5d` 的朗读区冲突，两者都保留：每个模式一个 `useArrival`，计时器放进 ref） | FIXED（红 2/2，绿 8/8）；待复核 |
| M1S3-IR-F02 | P2 | 两个工作区都打开过终端后，在 Agents 关闭终端，焦点被送到 IDE 中一个隐藏、inert 的元素，而不是 Agents 里打开前的位置 | M1S3 审核者 | `b290df7` → `cd70e03` | FIXED（红 1，绿 2/2）；待复核 |
| M1S3-IR-F03 | P2 | "在此文件中搜索"或清除范围芯片后，全检出的结果仍显示在文件范围下；单字符查询（按 Enter 才搜）时错误的标签一直留着 | M1S3 审核者 | `afd19b4` → `5860f2a` | FIXED（红 2/2，绿 2/2）；待复核 |
| M1S3-IR-F04 | P2 | 用户折叠的、包含活动文件的文件夹，在任何视图切换、侧栏折叠或去 Agents 再回来后重新展开 | M1S3 审核者 | `83be240` → `3e80bd3` | FIXED（红 1，绿 2/2）；待复核 |
| M1S3-IR-F05 | P2 | 根目录列表到达之前（或树为空 / 不可读）按 `⇧⌘E`，按键被吃掉，焦点不动 | M1S3 审核者 | `a431e4b` → `1f1f78d` | FIXED（红 2/2，绿 4/4）；待复核 |
| M1S3-IR-F06 | P2 | 切回 IDE 时焦点被还原到期间已折叠的侧栏里，200ms 后落到 body；§6.4 要求此时去主区 | M1S3 审核者 | `5d8a695` → `43f4446` | FIXED（红 1，绿 2/2）；待复核 |
| M1S3-IR-O1 | P3 | 保存的、IDE 不能显示的编辑器种类（如会话引用）被当作文件编辑器打开；`knownIdeRef` 写明加载时丢弃，却没有调用方 | M1S3 审核者 | `705ec13` → `d981ec7`（与 `chatDrop` 并存） | FIXED（红 1，绿 10/10）；待复核 |
| M1S3-IR-O2 | P3 | `GitStatus` 重读失败会清掉上一次成功的状态：Explorer 装饰、活动栏计数、差异编辑器的"暂存"按钮在下次成功前消失 | M1S3 审核者 | 主设计师决定（2026-11-25）：保留上一次成功的状态并标为过期，Source Control 显示错误与"显示的是上次读到的状态"；换检出时清空。`ba1fda4` → `a265b4c`（`useCheckoutStatus` 增加 `stale`；文案 `ideScmStale`） | FIXED（红 4/5，绿 5/5）；待复核 |
| M1S3-IR-O3 | P3 | 查询删到 2 个字符以下时，上一次的结果留在屏幕上 | — | — | 按设计（与 VS Code 一致），不修 |
| M1S3-IR-O4 | P3 | IDE 侧栏外层 `div` 有 `aria-label` 而无角色，标签被忽略（ARIA 1.2 对 generic 角色禁止命名） | M1S3 审核者 | `d116ec0` → `511a93a`（去掉无效标签；各视图仍是带名称的 section） | FIXED（红 1，绿 1）；待复核 |
| M1S3-IR-O5 | P3 | 窄于 880px 时侧栏住在抽屉里，抽屉关闭即卸载内容：IDE 视图展开的文件夹、输入的搜索、写了一半的提交说明丢失，违背 §6.8"首次显示后保留" | M1S3 审核者 | 主设计师决定（2026-11-25）：停靠宽度以下，侧栏抽屉首次显示后保持挂载（关闭时隐藏且 inert），越过 880px 时重新挂载（已知限制，§6.12）。`7593eef` → `4fa9bf4`（`Drawer` 的 `keepMounted`；AppShell 只在 880 以下渲染侧栏抽屉；`.drawer[hidden]`；4 条把"关闭"当"移除"的 Playwright 断言改为"隐藏"） | FIXED（红：`Drawer.test` 1、`workspace-modes` @820 1；绿 25/25 + Playwright）；待复核 |
| M1S3-IR-O10 | P3 | `⌘,` 与命令面板的"设置"调用 `openSettings("general")`，把已打开的设置 Tab 重置到"通用"而不是保留当前分页（§3.3）；代码来自 S2（`fd79dc2c`），审核时列为范围外观察 | M1S3 审核者 | 决定：`⌘,` 与面板"设置"把已有设置 Tab 带到前面、保留其分页；指明分页的入口才切换。`5e1fa06` → `129063c` | FIXED（红 2/3，绿 28/28）；待复核 |

摘入（实现负责人，2026-11-26）：发现者第二轮分支 `review/desktop-2.0-m1-s3-r2`（`5a48708` 之上，HEAD `2559675`）的 4 个修复按顺序 `cherry-pick -x` 到本分支，无冲突；`2559675`（为 350 行阈值压缩 AppShell 的抽屉写法）未摘入：本分支的 `e37cb54` 已把宽度计算移出，摘入后 AppShell 为 342 行。摘入后：`tsc` 通过；Vitest 109 个文件 / 742 个测试全部通过；Playwright 全量 188 / 189，唯一失败见 M1-L10。

发现者报告里需要打包应用验证的 6 个步骤（Pulse、终端焦点、折叠侧栏、Explorer、搜索范围、macOS 10.15 启动）列入 [module-1-shell/ACCEPTANCE.md](module-1-shell/ACCEPTANCE.md) 的人工 / 探针验收；其中 macOS 10.15 没有可用的机器，记为 MANUAL_UAT_REQUIRED。

## 模块 3

### 实现期间由实现负责人审阅发现并修复的问题（非独立审核）

| ID | 严重度 | 问题 | 修复提交 |
|---|---|---|---|
| M3-L01 | P2 | `⌘K` 命令面板与 `⌘P` 转到文件：在静止的指针下新排出的行触发 `mouseenter`（WebKit 还会在原地补一个 `mousemove`），光标被挪到指针下的行，`Enter` 执行的不是第一项；打开期间列表缩短后光标指向列表之外，`Enter` 什么也不做。在打包应用里操作命令面板时发现。现在光标只随真实的指针移动而动，并始终夹在列表内（`useListCursor`）；三个单测中两个对旧实现为红 | `f052ed9` |
| M3-L02 | P3 | 探针的隔离不完整：`open` 把运行器所在进程的环境带给应用，`ZDOTDIR` 指向 Owner 的主目录，探针终端里的 zsh 因此执行了 Owner 的 `~/.zshenv`（`HOME` 已隔离也没用）。打包应用 `m3-panel/08` 的快照里可见该文件的报错与 jenv 的输出。运行器现在把 `ZDOTDIR` 也指向隔离的主目录；修复后同一步骤的终端只显示系统默认提示符（[verification/runs/](verification/runs/README.md) 中 12:47 与 13:07 两次运行） | 随本次提交 |
| M3-L03 | P3 | 探针 `m1-s0/15` 偶发失败：逐个读取三个活动圈的角度时，读数之间相隔的时间足以差 1°（一次运行读到 49° / 50° / 50°），而断言要求完全相等。改为相差不超过 2°（含 360° 回绕）；没有对齐时间轴的圈仍会差出任意角度而失败 | 随本次提交 |

M3-L01 至 M3-L03 与 `2cce87c`（Agent 面板、`LC-D14`）一起交给未参与实现的审核者复核。

## 旧 Harness 集成分支

独立只读审计的发现记录在 [harness-integration/AUDIT.md](harness-integration/AUDIT.md)。该审计是只读的（分支不在本任务的修改授权范围内），其发现的修复随整合进行，届时在此登记。
