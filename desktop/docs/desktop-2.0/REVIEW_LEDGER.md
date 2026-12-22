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

复核（2026-11-27）：`M1-L10`、`M1-L11` 由 S2-R 的独立审核者复核为 **VERIFIED**（[reviews/s2r/REVIEW.md](reviews/s2r/REVIEW.md) §5：确定性单测、审核者自己在独立端口跑的两个 Playwright 用例；`c88501f^` 中 `[OI]` 4 处、现在 0 处）。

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
| M1S3-IR-F01 | P2 | Focus Pulse 的到达动画在每次 Agents→IDE 切换时重放；到达后 400ms 内处理掉的项让 `is-fresh` 永久留下 | M1S3 审核者 | `0efc826` → `09ab634`（与 `9c6fd5d` 的朗读区冲突，两者都保留：每个模式一个 `useArrival`，计时器放进 ref） | **VERIFIED**（M1V-IR：父提交 2 红，HEAD 9 / 9） |
| M1S3-IR-F02 | P2 | 两个工作区都打开过终端后，在 Agents 关闭终端，焦点被送到 IDE 中一个隐藏、inert 的元素，而不是 Agents 里打开前的位置 | M1S3 审核者 | `b290df7` → `cd70e03` | **VERIFIED**（M1V-IR：1 红，2 / 2） |
| M1S3-IR-F03 | P2 | "在此文件中搜索"或清除范围芯片后，全检出的结果仍显示在文件范围下；单字符查询（按 Enter 才搜）时错误的标签一直留着 | M1S3 审核者 | `afd19b4` → `5860f2a` | **VERIFIED**（M1V-IR：2 红，2 / 2） |
| M1S3-IR-F04 | P2 | 用户折叠的、包含活动文件的文件夹，在任何视图切换、侧栏折叠或去 Agents 再回来后重新展开 | M1S3 审核者 | `83be240` → `3e80bd3` | **VERIFIED**（M1V-IR：1 红，4 / 4） |
| M1S3-IR-F05 | P2 | 根目录列表到达之前（或树为空 / 不可读）按 `⇧⌘E`，按键被吃掉，焦点不动 | M1S3 审核者 | `a431e4b` → `1f1f78d` | **VERIFIED**（M1V-IR：2 红，4 / 4） |
| M1S3-IR-F06 | P2 | 切回 IDE 时焦点被还原到期间已折叠的侧栏里，200ms 后落到 body；§6.4 要求此时去主区 | M1S3 审核者 | `5d8a695` → `43f4446` | **VERIFIED**（M1V-IR：1 红，2 / 2） |
| M1S3-IR-O1 | P3 | 保存的、IDE 不能显示的编辑器种类（如会话引用）被当作文件编辑器打开；`knownIdeRef` 写明加载时丢弃，却没有调用方 | M1S3 审核者 | `705ec13` → `d981ec7`（与 `chatDrop` 并存） | **VERIFIED**（M1V-IR：1 红，10 / 10） |
| M1S3-IR-O2 | P3 | `GitStatus` 重读失败会清掉上一次成功的状态：Explorer 装饰、活动栏计数、差异编辑器的"暂存"按钮在下次成功前消失 | M1S3 审核者 | 主设计师决定（2026-11-25）：保留上一次成功的状态并标为过期，Source Control 显示错误与"显示的是上次读到的状态"；换检出时清空。`ba1fda4` → `a265b4c`（`useCheckoutStatus` 增加 `stale`；文案 `ideScmStale`） | **VERIFIED**（M1V-IR：自述的 4 红中 3 条是类型级红，复核者另用只断言行为的临时测试补证红 / 绿，见 `M1V-IR-O2`） |
| M1S3-IR-O3 | P3 | 查询删到 2 个字符以下时，上一次的结果留在屏幕上 | — | — | 按设计（与 VS Code 一致），不修 |
| M1S3-IR-O4 | P3 | IDE 侧栏外层 `div` 有 `aria-label` 而无角色，标签被忽略（ARIA 1.2 对 generic 角色禁止命名） | M1S3 审核者 | `d116ec0` → `511a93a`（去掉无效标签；各视图仍是带名称的 section） | **VERIFIED**（M1V-IR：1 红，1 / 1） |
| M1S3-IR-O5 | P3 | 窄于 880px 时侧栏住在抽屉里，抽屉关闭即卸载内容：IDE 视图展开的文件夹、输入的搜索、写了一半的提交说明丢失，违背 §6.8"首次显示后保留" | M1S3 审核者 | 主设计师决定（2026-11-25）：停靠宽度以下，侧栏抽屉首次显示后保持挂载（关闭时隐藏且 inert），越过 880px 时重新挂载（已知限制，§6.12）。`7593eef` → `4fa9bf4`（`Drawer` 的 `keepMounted`；AppShell 只在 880 以下渲染侧栏抽屉；`.drawer[hidden]`；4 条把"关闭"当"移除"的 Playwright 断言改为"隐藏"） | **VERIFIED**（M1V-IR：`Drawer.test` 1 红、Playwright @820 1 红；绿） |
| M1S3-IR-O10 | P3 | `⌘,` 与命令面板的"设置"调用 `openSettings("general")`，把已打开的设置 Tab 重置到"通用"而不是保留当前分页（§3.3）；代码来自 S2（`fd79dc2c`），审核时列为范围外观察 | M1S3 审核者 | 决定：`⌘,` 与面板"设置"把已有设置 Tab 带到前面、保留其分页；指明分页的入口才切换。`5e1fa06` → `129063c` | **VERIFIED**（M1V-IR：2 红，31 / 31） |

摘入（实现负责人，2026-11-26）：发现者第二轮分支 `review/desktop-2.0-m1-s3-r2`（`5a48708` 之上，HEAD `2559675`）的 4 个修复按顺序 `cherry-pick -x` 到本分支，无冲突；`2559675`（为 350 行阈值压缩 AppShell 的抽屉写法）未摘入：本分支的 `e37cb54` 已把宽度计算移出，摘入后 AppShell 为 342 行。摘入后：`tsc` 通过；Vitest 109 个文件 / 742 个测试全部通过；Playwright 全量 188 / 189，唯一失败见 M1-L10。

发现者报告里需要打包应用验证的 6 个步骤（Pulse、终端焦点、折叠侧栏、Explorer、搜索范围、macOS 10.15 启动）列入 [module-1-shell/ACCEPTANCE.md](module-1-shell/ACCEPTANCE.md) 的人工 / 探针验收；其中 macOS 10.15 没有可用的机器，记为 MANUAL_UAT_REQUIRED。

#### 修复复核 M1V-IR（2026-11-27）

复核者 `M1FixVerification`（未参与任何一项被复核的修复），运行时报告的模型 `local/combo/deepseek-v4.1-flash`；工作树 `wt/desktop-2.0-verify-m1`，分支 `review/desktop-2.0-verify-m1`（报告提交 `b9db391`，本分支 `5a6710c`，只含报告）。范围：上表 11 个 FIXED 项与模块 3 的 `M3-L01`–`M3-L03`，在 `b45f6d1` 上逐项把只含测试的补丁放到修复的父提交上跑红、在 HEAD 跑绿。结论：**PASS**，14 / 14 VERIFIED，没有新缺陷。报告：[reviews/m1-verify/VERIFICATION.md](reviews/m1-verify/VERIFICATION.md)。

| ID | 严重度 | 观察 | 处置 |
|---|---|---|---|
| M1V-IR-O1 | P3 | `M3-L01` 自述"三个单测中两个对旧实现为红"，实测 3 / 3；"指针移动选中"本是对照，但旧实现没有 `onMouseMove`，所以也红 | 台账数字已更正（模块 3 节） |
| M1V-IR-O2 | P3 | `M1S3-IR-O2` 的 4 红中 3 条是类型级红（先读新字段） | 复核者以行为测试补证；今后的回归测试先断言可观察行为，再断言新字段 |
| M1V-IR-O3 | P3 | 某项在自己的工作区在前时到达，400ms 内切到另一个工作区，徽标仍播放一次到达动画 | 按设计接受（DESIGN §6.5：新增一项时出现一次） |
| M1V-IR-O4 | P3 | `m1-s0/15` 的 2° 容差在 300°/s 下约为 6.7ms 取样偏移，极重负载下仍可能偶发失败 | 保留；只有探针能量，偶发时再看 |
| M1V-IR-O5 | P3 | `useListCursor` 只夹显示的光标：打开期间列表先缩短再增长，高亮回到旧索引 | 不改：`↩` 总是执行屏幕上的那一行。S4 的两处新用法（命令面板、All Tabs）在查询变化时以新列表重置光标，不经过这条路径 |

#### S2-R（2026-11-27）

审核者 `S2RIndependentReview`（未参与 S2-R 实现），运行时报告的模型 `local/combo/deepseek-v4.1-flash`；工作树 `wt/desktop-2.0-review-s2r`，分支 `review/desktop-2.0-s2r`（`b45f6d1` 之上，HEAD `2031d79`）。范围：`f447de5..b45f6d1`。结论：**PASS WITH FIXES**。报告：[reviews/s2r/REVIEW.md](reviews/s2r/REVIEW.md)。修复以相同补丁进入本分支（`git patch-id --stable` 一致；审核分支 → 本分支）。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 → 本分支） | 状态 |
|---|---|---|---|---|---|
| S2R-IR-F01 | P2 | 探针 `m1-s2r/02`"活动栏没有智能体 / 插件页"的断言在中文界面里永远不会失败（`\b` 对 CJK 不成立），也发现不了多出来的第四页 | S2R 审核者 | `d00c7ba` → `ea3ee55` | VERIFIED（`S4IndependentReview`，[reviews/s4/REVIEW.md](reviews/s4/REVIEW.md) §4：新旧断言对归档与回归数据的确定性比较）。实现负责人 2026-11-27 在干净探针包 `18d1072` 上重跑：`railPages` 为"对话、上下文、源代码管理"，新断言通过（[verification/runs/](verification/runs/README.md) `2026-11-27T03-13-56Z-m1-s2r`） |
| S2R-IR-F02 | P2 | 模型与提供商：Provider 编辑表单有草稿时，同页的 API Key 区块保存了密钥，随后保存表单把旧的 `{env:…}` 写回，覆盖刚写入的 `{secret:…}` 引用，没有提示 | S2R 审核者 | `88d1870` → `aec15dc`（编辑表单打开时不显示 API Key 区块） | VERIFIED（`S4IndependentReview`，父提交上红、`8ca750d` 上绿） |
| S2R-IR-F03 | P3 | 设置搜索里整页结果的路径行写"设置"而不是所在分页 | S2R 审核者 | `9303344` → `b317c57` | VERIFIED（`S4IndependentReview`，红 / 绿） |
| S2R-IR-F04 | P3 | 没有结果时搜索框的 `aria-controls` 指向不存在的列表、`aria-expanded` 仍为真 | S2R 审核者 | 同上 | VERIFIED（`S4IndependentReview`，红 / 绿） |
| S2R-IR-O01 | P3 | 并发数与 Provider 的保存带的是"当前已读入"的摘要，不是"开始编辑时"的：草稿未保存期间若应用内发生过一次重新读取，更早的应用外修改会被当作基线而被覆盖，没有冲突提示 | 主设计师 | 决定（2026-11-27）：冲突的基线应是开始编辑时读到的摘要（高级 JSON 的草稿已经这样做）。需要三件事同时发生才会覆盖；评分 V1 R2 T1 E3 = 31（LOW） | DEFERRED（P3）：下次改动设置的保存路径时一并实现，或出现一次实际覆盖时立即做 |
| S2R-IR-O02 | P3 | 设置项定位只等 12 帧等锚点出现，等不到就聚焦分页标题；今天所有锚点同步渲染 | — | — | 不可复现，记录；出现依赖 Core 往返的锚点时处理 |
| S2R-IR-O03 | P3 | 并发数是全局值，草稿却按"项目 + 编辑器"存，切到别的项目看不到 | — | — | 按设计（DESIGN §7.3） |

审核者要求的打包应用目视（报告 §6 第 3 条）已由实现负责人用新增的探针步骤执行（`m1-s2r/23–24`，`2026-11-27T03-27-12Z-m1-s2r`，24 / 24）：打开编辑表单时 API Key 区块为 0 个、取消后回来；整页结果"模型与提供商"的路径行写"模型与提供商 · 下次运行生效"。这是实现负责人的证据，不代替复核。

#### S4（2026-11-27）

审核者 `S4IndependentReview`（未参与 S4 实现，也未参与 S2-R 的修复），运行时报告的模型 `local-anthropic/combo/claude-opus-5-5`；工作树 `wt/desktop-2.0-review-s4`，分支 `review/desktop-2.0-s4`（`8ca750d` 之上）。范围 `5a6710c..18d1072`；报告 [reviews/s4/REVIEW.md](reviews/s4/REVIEW.md)（`758c403`），结论 PASS WITH FIXES。

| ID | 严重度 | 问题 | 负责人 | 修复 | 状态 |
|---|---|---|---|---|---|
| S4-IR-F01 | P2 | All Tabs 打开期间 Tab 条的上层组件每渲染一次（运行中的对话每收到一条 Core 事件），键盘光标回到第一行，`↩` 激活第一个 Tab | S4 审核者 | `1d69027` | **VERIFIED**（`S5IndependentReview`：在 `8ca750d` 红，31 / 31 绿；[reviews/s5/REVIEW.md](reviews/s5/REVIEW.md) §4）；打包应用 `m1-s4/15–18` 通过 |
| S4-IR-F02 | P3 | 无前缀查询把"命令"截到 8 个，违反 DESIGN §8.2 | S4 审核者 | `06fbf7a` | **VERIFIED**（`S5IndependentReview`：在 `1d69027` 红，12 / 12 绿）；打包应用 `m1-s4/19–20` 通过 |
| S4-IR-O01 | P3 | 转到文件的新结果未到时，`↩` 打开旧查询结果里的行 | 设计负责人（需要设计决定） | 决定见 DESIGN §8.2；`f1b8fd5` | **VERIFIED**（`S4FixVerification`：在父提交红，15 / 15 绿；[reviews/s4-fix-verification/REVIEW.md](reviews/s4-fix-verification/REVIEW.md)） |
| S4-IR-O02 | P3 | 输入法组字中的 `Esc` 关闭对话框、丢掉查询（共用的 `useFocusTrap`） | — | — | DEFERRED：影响所有对话框，须用真实输入法验证（Owner 清单，ACCEPTANCE §4） |
| S4-IR-O03 | P3 | All Tabs 打开时 `F6` 把焦点移走，弹出层留在屏幕上 | 设计负责人（契约歧义） | 决定见 DESIGN §8.3（弹出层不是覆盖层，焦点离开即关闭）；`38396fa`（`useLightDismiss`，五种弹出层） | **VERIFIED**（`S4FixVerification`：父提交上 `ContextMenu`、`TabStrip` 两条红，绿；五种弹出层用真实组件扫一遍 6 / 6）；打包应用 `m1-s4/21–22` |
| S4-IR-O04–O06 | — | 见报告 | — | — | 不是缺陷 |

F01、F02、O01、O03 均已复核。

##### 复核中发现（2026-11-27）

复核者 `S4FixVerification`（未参与上述任何修复），运行时报告的模型 `local/combo/deepseek-v4.1-flash`；工作树 `wt/desktop-2.0-verify-s4`，分支 `review/desktop-2.0-verify-s4`（`36f8c35` 之上，HEAD `a533ac1`）；报告 [reviews/s4-fix-verification/REVIEW.md](reviews/s4-fix-verification/REVIEW.md)。两个修复与报告以 `22c1eb3`、`b591282`、`e7dd81c` 拣入本分支；该分支上的 `88265b9`、`585c4f3` 与本分支已有的 `fba8e77`、`4bbb633` 相同，未重复拣入。

| ID | 严重度 | 问题 | 负责人 | 修复 | 状态 |
|---|---|---|---|---|---|
| S4V-F01 | P3 | 转到文件：等待中的 `↩` 在查询改走又改回同一文字后复活；DESIGN §8.2 规定查询的任何改动都作废它 | 复核者 `S4FixVerification` | `0b6c6f1`（本分支 `22c1eb3`） | **VERIFIED**（`S4VFixVerify`：只换回父提交的生产文件即红，单条绿、整文件 15 / 15；无关重渲染时等待的 `↩` 仍为同一查询生效） |
| S4V-F02 | P3 | All Tabs 的 `Esc` / `Tab` 调用两次 `onClose`：焦点还给打开按钮时，共用的 `focusin` 监听还挂着，把这次移动读成第二次关闭 | 复核者 `S4FixVerification` | `a38ef0a`（本分支 `b591282`）：焦点在下一帧归还，与 `Popover` 的 `Esc` 一致 | **VERIFIED**（`S4VFixVerify`：父提交红 `expected … 1 times, but got 2 times`，整文件 33 / 33；选中一行时焦点不回到打开按钮，`Esc` 后立即卸载不抛错） |

二次复核者 `S4VFixVerify`（未参与两项修复），运行时报告的模型 `local/combo/deepseek-v4.1-flash`；工作树 `wt/desktop-2.0-verify-s4v`，分支 `review/desktop-2.0-verify-s4v`（`e7dd81c` 之上，HEAD `c37ed5f`）；报告 [reviews/s4v-fix-verification/REVIEW.md](reviews/s4v-fix-verification/REVIEW.md)，以 `ce8f4e0` 拣入本分支；无新发现；该分支上 `tsc` 通过、Vitest 113 个文件 799 条通过。打包应用与真实 WKWebView（`rAF` 节流、输入法）未验证，两项都只改前端交互、已由 Vitest 覆盖。

**模块 1 独立复核关闭（2026-11-27）**：S2-R、S3、S4、S5 的全部代码修复均为 VERIFIED；`S5-IR-O03`、`O04` 是文档数字与出处的更正（未另行复核）；保留的只有 DEFERRED 的 `S4-IR-O02`（输入法组字中的 `Esc`，Owner 清单）与 `S5-IR-O09`（P3，已评分并写明触发条件）。

#### S5（2026-11-27）

审核者 `S5IndependentReview`（未参与 S5 实现），运行时报告的模型 `local/combo/deepseek-v4.1-flash`；工作树 `wt/desktop-2.0-review-s5`（已移除），分支 `review/desktop-2.0-s5`（`f8db59f` 之上，HEAD `2212060`）。范围：S5 动效（`c852e17..be2a847`）、帧测量、归档运行；报告 [reviews/s5/REVIEW.md](reviews/s5/REVIEW.md)，结论 PASS WITH FIXES。两个提交以 `fba8e77`、`c535260` 拣入本分支。

| ID | 严重度 | 问题 | 负责人 | 修复 | 状态 |
|---|---|---|---|---|---|
| S5-IR-F01 | P3 | `AC-M-01` 的守卫只读 `transition` / `animation` 简写与第一个时间值：`transition-property` 写尺寸属性、`transition-delay`、第二个时间值都能绕过 | S5 审核者 | `d3ec81e`（本分支 `fba8e77`） | **VERIFIED**（`S4FixVerification`：对 `f8db59f` 交付的守卫红，绿；在 `758c403` 的样式表上报 50 处，无误报） |
| S5-IR-O01 | P3 | 探针 `m1-s5/03` 在 Tab 选中后一帧采样，消息尚未从 Core 取回，"切回不重播"的检查不可能失败 | 实现负责人（探针是 S5 的交付） | 步骤改为等消息画出再采样 | **VERIFIED**（`S4FixVerification`：读代码与两次归档运行；等待条件不可能提前满足；探针未重跑）：撤掉 `a2ed26c` 的探针包上红（`2026-11-27T05-12-21Z-m1-s5-red`），`f1b8fd5` 探针包上绿（`…05-12-56Z-m1-s5`，5 / 5） |
| S5-IR-O02 | — | `probe.motion` 的"响应"边界比文档晚一帧 | 实现负责人 | 不是缺陷：`rAF` 时间戳是一帧开始处理的时刻，`applied` 后第二个时间戳才是新状态那一帧的结束；UI_PROBE §5.1 写明推理 | 文档澄清 |
| S5-IR-O03 | P3 | DESIGN §9.3、规格 §6 用的是诊断运行的 21–29 ms，验收运行是 21–41 / p95 28–32 | 实现负责人 | 两处改为验收运行的数字，诊断运行单独注明 | FIXED（文档） |
| S5-IR-O04 | P3 | "淡入淡出 1–9 → 0–1 个慢帧"没有归档运行 | 实现负责人 | DESIGN §9.1、IMPLEMENTATION §10 注明"一次性诊断，未归档"；结论（去掉整块淡入淡出）由规格 §3.1 本身支持，不依赖这组数字 | FIXED（文档） |
| S5-IR-O05 | P3 | 规格 §3.9"面板换会话无动效"与实现不符：从未画过的对话首次画出时消息浮入 | 设计负责人 | 决定：两个工作区同一规则（画过即静止，首次画出按"新消息"进入一次），规格 §3.9 修订 | 规格修订，实现不变 |
| S5-IR-O06 | — | `.tool-list` 自己的 `fade-in` 不受 `.is-settled` 约束 | — | 今天不可达（settled 的组重挂时一定收起）；若以后保留展开状态，补 `.work-group.is-settled .tool-list { animation: none }` | 记录 |
| S5-IR-O07 | — | 后台期间到达的消息在切回时一起浮入 | 设计负责人 | 决定：保留。它们对这位用户是新的，一次进入正好标出"你离开后新增的部分"；与"重播已看过的历史"不同 | 设计决定 |
| S5-IR-O08 | — | `.rail-top` 在首次绘制与跨 1180 宽度时也淡入 | — | 无害 | 记录 |
| S5-IR-O09 | — | 尺寸白名单识别不了注册的自定义属性 | 设计负责人 | 决定：驱动布局的注册自定义属性算尺寸属性。评分 V1 R2 T1 E4 = 34（LOW，P3）；触发条件：出现第三个逐帧驱动布局的注册长度时，把 `--[a-z-]+` 纳入 `LAYOUT`、白名单写明这两个 | DEFERRED（P3） |

## 模块 2

### 实现期间由实现负责人审阅发现并修复的问题（非独立审核）

详细的触发与处理见 [module-2-agents/IMPLEMENTATION.md](module-2-agents/IMPLEMENTATION.md) §5。

| ID | 严重度 | 问题 | 修复提交 |
|---|---|---|---|
| M2-L01 | P3 | 探针 `m2-a1/09` 第一下就点菜单的"归档"，而窗口每批真实输入开始时不是活动窗口，这一下只激活窗口（WKWebView 不接受第一次点击），步骤 10 等不到归档 | `e5fe078`（场景先在菜单分隔线上按一下） |
| M2-L02 | P3 | 探针 `m1-s2r/02` 断言活动栏恰好 3 项，A2-1 加入"全部会话"后过时 | `b565bd6` |
| M2-L03 | P3 | 探针 `m1-s4/20` 在命令面板盖住标题行时测量拖动区，量到 0，激活点击落在窗口左缘 `x 0`；一次运行因此没有激活窗口 | `b565bd6`（改在步骤 18 测量并断言大于 0） |
| M2-L04 | 未定 | `m1-s4/08`：`e5fe078` 包上 4 次中 2 次，步骤 07 的真实拖动之后侧栏没有变宽约 80（0、267，应约 344）；`b565bd6` 包上 6 / 6 通过。A2-1 没有改 `ResizeHandle` 与侧栏布局 | 未定因，**OPEN**。`b8e8ddb` 让步骤 07–08 记下并报告拖动柄收到的指针事件，下次失败可区分"事件没到"与"应用没跟上" |
| M2-L05 | P2 | 侧栏分组（`buildSidebarGroups`）一律跳过子会话；Focus Pulse 与活动栏数字取自侧栏"需要你"组，停在闸门或失败的子智能体因此在侧栏与 Pulse 中都不出现，而全部会话的"需要你"文件夹列出它（`a9a5a59` 起），两处数字不同。A2-2 实现首页时发现 | `7b44e3a`（侧栏改用 `listedAtTop`，带"在 <父会话>"；新测试对 `5665869` 的实现为红，详见 [module-2-agents/ACCEPTANCE.md](module-2-agents/ACCEPTANCE.md) §4.2） |
| M2-L06 | P3 | 从未运行的会话（Core 状态 `created`）在对话页标题下与 Inspector 任务分页显示"可以审阅"。Core 的 `ReadyForReview` 是"未结案、没有剩余义务、没有被接受的证据"，在第一次运行之前也成立（空成立）；Desktop 原样显示，于是建议审阅一个没人做过的任务。A2-4 探针 `m2-a4/03` 的快照里看到。Desktop 只在展示上收紧：`reviewReady` 对 `created` 不说"可以审阅"，其余状态照 Core 的值；Core 的值不变 | `2ae0207`（`TaskStatePanel.test.tsx` 新测试对改前的规则为红、改后为绿；详见 [module-2-agents/IMPLEMENTATION.md](module-2-agents/IMPLEMENTATION.md) §9.4）。**VERIFIED**：`M2A4IndependentReview` 复核（Inspector 一处换回旧规则 1 failed / 6 passed，复原后绿）；对话页一处原先没有测试，由 `M2A4-IR-F02` 补上 |
| M2-L07 | P3 | Playwright"a switch asks nothing of Core"在满载的全量运行中失败一次（213 / 214）：测试桩载入后 400 ms 发出的运行事件引起的读取、IDE 第一次出现时的读取，落在固定 300 ms 等待之后的"来回切换"计数里。应用行为没有变；A2-5 全量回归时发现 | `4482b49`（桩在事件发出后设 `__lcxEventsDelivered`，测试先等它，每次计数收集到连续两个 250 ms 窗口无调用为止，断言不放松）。红：桩的事件延到 1500–2100 ms 时原测试失败；绿：1500–2700 ms 通过、8 并发 24 / 24；详见 [module-2-agents/IMPLEMENTATION.md](module-2-agents/IMPLEMENTATION.md) §10.5。**VERIFIED**：`M2A5IndependentReview` 在最终树上把桩的事件延后，确认测试等待事件投递、断言没有放松（[reviews/m2-a5/REVIEW.md](reviews/m2-a5/REVIEW.md) §5） |
| M2-L08 | P2 | Inspector 子 Agent 树只认运行中、运行结束、中断三种状态，其余原样显示 Core 的字符串：停在闸门的子会话写着 `waiting_gate`，失败、待启动、在别处运行同样。A2-6 统一状态词汇时发现 | `2447176`（改用 `phaseLabel` 与 `PHASE_HINT`）。红：新测试放在 `2ea2d8a` 的组件上 1 failed / 4 passed（渲染出 `waiting_gate`）；绿：5 / 5。详见 [module-2-agents/IMPLEMENTATION.md](module-2-agents/IMPLEMENTATION.md) §11.4。**VERIFIED**：`M2A6Review2` 把 `SubagentTreePanel.tsx` 换回 `2447176^`，1 failed / 4 passed（`found <small>waiting_gate</small>`），还原后 14 passed |
| M2-L09 | P2 | 英文界面里 Inspector 标题区的五个分页标签全部被截断。标题行 R3（`a97bda4`）给 `.toolbar-spacer` 的 96px 拖动保留宽度也作用于 Inspector 标题区里的同名占位。A2-6 截原型图时发现 | `e1fd637`（保留宽度只给标题行；Inspector 标题区去掉占位，分页内边距随窗格收缩）。红：把三个文件换回 `e1fd637^`，`inspector-pin.spec.ts`"at its narrowest"失败，五个英文分页全部 `clipped`；绿：该文件 3 / 3；打包应用 `m2-a6/05` 在 280 宽量得 35 / 35 / 54 / 51 / 30 px、无截断。**VERIFIED**：`M2A6Review2` 换回三个文件，"at its narrowest"失败、五个英文分页 `clipped`，还原后 3 / 3 |
| M2-L10 | P3 | 选择器触发器的值与说明在同一行、空间不够时让出的是值：英文运行分页的权限显示"W.. Edit project files …"。Desktop 2.0 之前就有，中文因说明短而不显露。A2-6 截原型图时发现 | `ff3a555`（说明先让，值最后截）。红：`inspector-pin.spec.ts` 新测试修复前失败（值被截、说明完整），修复后通过；打包应用 `m2-a6/04–05` 在 320 与 280 宽值完整。**VERIFIED**：`M2A6Review2` 换回 `primitives.css`，`@320` 收到 `{value: true, description: false}`，还原后通过 |
| M2-L11 | P3 | 侧栏行有键盘焦点时 `:focus-within` 显示"…"按钮，而时间只在 `:hover` 与菜单打开时隐藏，两者叠画：按钮左侧露出时间的首位数字。`0dd0bd7`（2026-10-18）起就有；WKWebView 的鼠标点击不聚焦行，所以只有键盘用户遇到。A2-6 的闸门原型图里看到（Chromium 点击会聚焦按钮） | `b339da1`（时间在显示按钮的同三种条件下隐藏）。红：`app.spec.ts` 新测试修复前 `visibility` 为 `visible`；绿：通过。**VERIFIED**：`M2A6Review2` 换回 `sidebar.css`，`Expected "hidden", Received "visible"`，还原后通过 |
| M2-L12 | 未定 | 探针 `m1-s4` 在 A2-1b 的包上 5 次中 3 次失败、每次不在同一步：步骤 11 真实 `Return` 发出且窗口在前，"全部标签页"没有关闭；步骤 13 的真实点击被搜狗输入法的窗口挡住（`covered by 搜狗输入法`）；步骤 21 等不到"全部标签页"打开。另 2 次全部通过。A2-1b 没有改标签条、"全部标签页"与键位路径。本机当前输入源为搜狗拼音，它的窗口会盖住探针的点击点，可能也影响其它两处 | 未定因，**OPEN**。场景步骤 10–11 现在记下 `Return` 在页面上的 `keydown`（是否到达、是否输入法键、焦点、列表是否处理），失败时报告；之后两次运行步骤 11 都记到 `Enter`（`keyCode` 13）并被列表处理。17:26Z 的 `d863c3f-dirty` 包上又通过一次（22 / 22，[runs/](verification/runs/README.md) `2026-11-27T17-26-04Z-m1-s4`）。下一步：在 ABC 输入源下重复运行，区分输入法窗口与应用本身。详见 [module-2-agents/IMPLEMENTATION.md](module-2-agents/IMPLEMENTATION.md) §12.6 |
| M2-L13 | P3 | Vitest `useSessionsPage.test.tsx`"reads Core's pages to the end…"在全量并行运行中失败一次（5847 ms，超过 5 s 默认时限）。该测试要渲染 `SESSIONS_PAGE + 3` = 503 行（证明翻过一整页），单独运行约 1.0 s。I3-T 收尾的全量运行中发现；与 I3-T 的改动无关（A2-1 的测试） | `9812546`：测试的时限 20 s、`waitFor` 10 s，断言不变。**没有确定性的红**（负载相关）：证据是那一次失败；修改后全量 131 个文件、964 项通过，该项单独 944 ms |
| M2-L14 | P3 | 时间线运行组的可访问名称把标题与状态连成一个词：WebKit 读出"运行 · 11:04:46已结束"（组以 `aria-labelledby` 指向组头的两个 `span`，间距只是 CSS）。A2-7 打包探针 `m2-a7` 步骤 02 发现 | `4f4ebe8`：视觉隐藏的" · "；`TimelineView.test.tsx` 断言组名，去掉分隔符为红。重建后的探针包读出"运行 · 11:24:43 · 已结束 · 192 毫秒" |
| M2-L15 | P3 | 探针 `m1-s3/05` 仍断言编辑器写着"缺少 CORE-REQ-02"，I3-E1（`8a259ff`）之后编辑器显示 Core 读到的内容，该步每次都失败。I3-E1 的打包回归没有跑 `m1-s3`。A2-7 的回归发现 | `224cd1e`：断言 README.md 的文字与 Core 读到的一致、输入框标为只读；之后 3 次 13 / 13 |
| M2-L16 | P3 | 探针 `m1-s3/02` 在 Core 列出新会话之后、发送打开它的 Tab 之前（约 50 ms）数 Tab，3 次中 2 次只数到 2 个。A2-7 的回归发现 | `224cd1e`：发送后等到该会话的 Tab；之后 3 次 13 / 13 |
| M2-L17 | P3 | 探针 `m1-s4/17` 假定对话在运行中逐段变长，只等 6 s。对话只在 Core 存下回复后才显示它（`M2-L18`），本地 Core 下回复落在该步第 7.5 s，连续 3 次失败 | `224cd1e`：等待覆盖约 10 s 回复的剩余时间，注释写明增长的是存下的回复；之后 3 次 22 / 22（与 `M2-L12` 的间歇失败不同：那是不同步、不确定的失败，仍 OPEN） |
| M2-L18 | P2 | 运行中的回复不逐段出现在对话里：40 段、约 10 s 的回复，每 500 ms 采样主区一直 238 个字符，运行结束时一次增长 616（整条回复）。本地 Core `b21049c` 不发文本增量事件（`llm.delta` 只出现在 `durableEvent` 的非持久列表里，没有发送者）；Desktop 只在 `session.complete`、`tool.end` 等事件后重读消息。交互规格"流式输出：文本直接追加"未满足。钉住的 `v0.1.4` 未单独核对 | **OPEN**，Core 依赖：工作区 `TODO.md` `CORE-REQ-13`（P2，score 51） |
| M2-L19 | P3 | [ACCEPTANCE_MATRIX.md](ACCEPTANCE_MATRIX.md) 的 `AC-I` 行仍是 31 条：I3-T 的 `AC-I-32`–`AC-I-39` 与 I3-E1 的 `AC-I-40`–`AC-I-47` 已在模块 3 按条目验收，但没有计入矩阵的条数与汇总（`AC-I-40`–`AC-I-47` 也还没有写进 [LC_DESKTOP_ACCEPTANCE_CRITERIA.md](LC_DESKTOP_ACCEPTANCE_CRITERIA.md)）。A2-7 更新矩阵时发现 | DT-07 Batch 2（2026-12-02）：矩阵计入 `AC-I-32`–`47`（总数 155 → 171），`AC-I-40`–`47` 写进验收标准。FIXED，待独立复核 |
| M2-L20 | P2 | Notebook 视图里的资源检查只在挂载时读 Core：第一次运行后内核行已是活着的 Python 内核，资源检查仍写"此会话尚无 Kernel"、受控进程 0，要离开再回来才对（打包应用 `m2-a8`，运行 `2026-11-28T10-57-27Z-m2-a8` 快照 `03`）。同一处：受控进程列表的类名 `.pd-breakpoints` 在 D4-2a 删掉 `program-debug.css` 后没有规则，显示成浏览器默认列表 | `373a0f3`：内核列表作为刷新键、重读时保留内容；`.ri-processes` 样式。先红后绿：`ResourceInspector.test.tsx`；探针步骤 03 加断言，`2026-11-28T11-02-13Z-m2-a8` 起通过 |
| M2-L21 | P3 | Notebook 单元格前的数字对代码格是内核执行序、对 Markdown 格是位置："Markdown、代码、代码、代码"读作 1、1、2、3（Chromium 原型截图） | `373a0f3`：数字一律是位置，执行序单列 `[n]`。先红后绿："numbers cells by position…" |
| M2-L22 | P2 | `useExecutionEnabled` 在没有 Wails 绑定的宿主里让 `bridge.evalConfig()` 的同步抛错进入渲染，设计"读失败按关闭处理"不成立；路由与命令测试组 37 项失败。打包应用里绑定总在，用户到不了 | `373a0f3`：调用移进 promise 链。既有 37 项即红，修复后全量 Vitest 154 个文件 1176 项通过 |

### 独立审核

A2-1（`a9a5a59`、`e5fe078`、`b565bd6`、`b8e8ddb`）：**PASS WITH FIXES**，审核者 `M2A1IndependentReview`（运行模型 `local/combo/deepseek-v4.1-flash`，未参与 A2-1 实现），报告 [reviews/m2-a1/REVIEW.md](reviews/m2-a1/REVIEW.md)；审核分支 `review/desktop-2.0-m2-a1`（起于 `5665869`）的 `5b590de`、`94cba3f`、`1e9cea6` 已 cherry-pick 为本分支 `5fd95e7`、`c2934bc`、`4319bc0`。`5b590de` 与 A2-2 的 `7b44e3a`（侧栏改用 `listedAtTop`）冲突：合并时不另立规则，而是给 `listedAtTop` 加上"已归档"参数，侧栏与 `inFolder` 仍调同一个函数，审核者的三条新测试与 A2-2 的子会话测试一并保留。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 → 本分支） | 状态 |
|---|---|---|---|---|---|
| M2A1-IR-F01 | P2 | 归档的子会话不在任何文件夹、任何侧栏分组（子会话规则先于归档判定）；同一顺序让"需要你"的子会话同时出现在"全部" | `M2A1IndependentReview` | `5b590de` → `5fd95e7`（合并形式见上） | **VERIFIED**：实现负责人（未参与该修复）把 `sessions-model.ts`、`presentation-model.ts`、`useSessionsPage.tsx` 换回 `9d6b96b` 的版本，`presentation-model.test.ts` 与 `components/sessions/` 5 failed / 32 passed（F01 四条、F02 一条），复原后 37 / 37 |
| M2A1-IR-F02 | P2 | 读取失败且实时窗口里没有会话时，主区说"没有符合条件的会话"并给"清除筛选"，而横幅已说明读取失败 | `M2A1IndependentReview` | `94cba3f` → `c2934bc` | **VERIFIED**：同上一次换回运行，`failed read with nothing to show` 为红，复原后绿 |
| M2A1-IR-O01 | P2 | 在别的进程里运行的会话，菜单里归档 / 删除可用，由 Core 拒绝 | 设计负责人裁决 | 不改：本进程无法判断那个进程是否还在，置灰会让死进程留下的会话无法整理；Core 的拒绝原样显示。写入 DESIGN §3.4 | 已裁决 |
| M2A1-IR-O02 | P3 | "…"菜单开在按钮下方，DESIGN §3.4 写的是行下方 | 设计负责人裁决 | 实现正确（与 VS Code 一致），DESIGN §3.4 改为按钮下方 | 已裁决，文档随本提交 |
| M2A1-IR-O03 | P3 | 搜索词与排序不进 Tab 位置，DESIGN §3.2 写进了 `anchor` | 设计负责人裁决 | 实现正确，DESIGN §3.2 改为"不进位置、不产生历史"，理由写在该节 | 已裁决，文档随本提交 |
| M2A1-IR-O04 | P3 | `⌘F` 在设置与全部会话之间靠 `when` 互斥，缺自动化守卫 | — | 当前代码正确；守卫测试随下一次改动 `sessions.search` / `settings.search` 的提交补 | 观察，DEFER |
| M2A1-IR-O05 | P3 | 读取失败但已有旧结果时，页顶栏说"只显示最近的会话"，实际是上一次的完整结果 | — | 按触发条件随 A2-1b 处理：`useAllSessions` 报告 `stale`（上一次完整读取仍在），页顶栏改说"显示上次读取的结果"；从未读成功时仍为"只显示最近的会话"（此时为真）。回归测试"on a failed re-read …"修复前失败（页顶栏为 "Showing recent sessions only"），修复后通过 | 已修复 `cd6c6b1`（实现者自测；独立复核随 A2-1b 审核） |
| M2A1-IR-O06 | P3 | 表头排序按钮在 `aria-hidden` 容器里仍可被鼠标聚焦（Chromium） | — | WebKit 不聚焦被点的按钮，打包应用不出现；键盘已用 `tabIndex=-1` 挡住 | 观察 |
| M2A1-IR-O07 | P3 | 看板 `is-single` 类名没有任何样式 | 设计负责人 | 删除（单列沿用 232–340 列宽，DESIGN §3.5 不变） | 随本提交 |
| M2A1-IR-O08 | P3 | 列表 5000 行不虚拟化 | — | 有上限；触发条件：单项目会话数 > 1000 或可测的滚动掉帧 | 观察，DEFER |
| M2A1-IR-O09 | P3 | IMPLEMENTATION 的测试数会过期；ACCEPTANCE 的"全部"计数 6 把 F01 的第二个症状写成了正确行为 | — | 测试数以每次运行记录为准；计数期望已由 F01 的修复改正 | 已处理 |

A2-2（`7b44e3a`、`a325826`，含 `M2-L05`）：**PASS WITH FIXES**，审核者 `M2A2IndependentReview`（运行模型 `local/combo/deepseek-v4.1-flash`，未参与 A2-2 实现），报告 [reviews/m2-a2/REVIEW.md](reviews/m2-a2/REVIEW.md)；审核分支 `review/desktop-2.0-m2-a2` 的 `92ae368`、`ce88477`、`549ef84` 已 cherry-pick 为本分支 `5a3927b`、`c64b589`、`16d71a4`。`M2-L05` 由审核者独立复核：对 `5665869` 的实现为红（输出 `[["running",["parent"]]]`，与验收记录一致），HEAD 为绿，12 个会话的不变式下 Pulse、侧栏、首页、"需要你"文件夹计数相同且无重复列出 → **VERIFIED**。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 → 本分支） | 状态 |
|---|---|---|---|---|---|
| M2-R2-F01 | P2 | 首页行的标题有 `max-width: 60%`，而"状态词 + 当前情况"的包裹层吃掉其余宽度：标题需要超过行宽 60% 时被截断，包裹层却还有空闲，与 DESIGN §4"标题优先，'当前情况'先截断"相反（1440 下 664px 的行，440px 的标题被截到约 398px）。夹具标题都短，截图与探针没有覆盖 | `M2A2IndependentReview` | `92ae368` → `5a3927b`（行改为单层：标题按内容宽度、只在整行放不下时收缩，状态词与时间不收缩，当前情况 `flex: 1 1 0` 先让位）；`ce88477` → `c64b589`（7 张含行的首页截图重生成）；回归 `visual-tests/home.spec.ts` 5 条 | **VERIFIED**：实现负责人（未参与该修复）在本分支把两个生产文件换回 `7b44e3a` 的版本，`home.spec.ts` 2 failed / 3 passed（两条 @1440，标题被截 51px；审核者的运行为 146 / 157px，数值随运行不同，方向一致），复原后 5 / 5；状态词颜色在首页与侧栏按同一 `hint-*` 计算一致（深色主题实测失败 / 等待确认 / 运行中 / 结束四种） |
| M2-R2-O01 | P3 | 归档且不需要你的子会话不在任何文件夹、任何侧栏分组：`listedAtTop` 的子会话规则先于"归档"判定，与 DESIGN §2"归档的会话只在'已归档'里出现"不符；A2-2 把规则接进侧栏后侧栏也看不到它 | 发现者 `M2A2IndependentReview`；规则属 A2-1 的 `sessions-model.ts`，复现与最小修复已转给并行审核 A2-1 的 `M2A1IndependentReview`（避免两人改同一文件） | 与 `M2A1-IR-F01` 同一缺陷，由其修复 `5fd95e7` 关闭 | **VERIFIED**（见 `M2A1-IR-F01`） |
| M2-R2-O02 | P3 | "继续"取实时窗口（最近 100 个）"全部"的前 4 项；子会话不进"全部"，子会话占满窗口的项目里可能少于 4 行 | — | 不修：DESIGN §4 要求首页与侧栏同一份数据；需要 100 个以上且子会话占多数才出现 | 观察 |

A2-3（`8e75bc1` 及之前的 A2-3 提交）：**PASS WITH FIXES**，审核者 `M2A3IndependentReview`（运行模型 `local/combo/deepseek-v4.1-flash`，未参与 A2-3 实现），报告 [reviews/m2-a3/REVIEW.md](reviews/m2-a3/REVIEW.md)；审核分支 `review/desktop-2.0-m2-a3`（起于 `8e75bc1`）的 `036093e`、`9635123`、`6a6570e`、`4a41108`、`adf312e` 已 cherry-pick 为本分支 `709ede8`、`054f23d`、`dbef978`、`82072aa`、`c3ee663`。`6a6570e` 与 A2-4 / A2-5 在验收矩阵修订记录里追加的两行冲突：取审核者改正后的一行，A2-4、A2-5 两行原样保留。审核者在自己的工作树打包并运行了 `m2-a3` 7 / 7、`smoke` 5 / 5（包 `6a6570e`）。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 → 本分支） | 状态 |
|---|---|---|---|---|---|
| M2A3-IR-F01 | P2 | 就地确认启动的运行又停在**另一个**人工闸门时，`useGateApprovals` 仍保留已结束的确认动作：行停在 `is-leaving`（透明、不可点），写着已确认的那个闸门与"正在确认…"，徽标与分区标题却仍计入它 | `M2A3IndependentReview` | `036093e` → `709ede8`（新一次读取到别的闸门时丢弃旧动作；失败动作也记下所属闸门） | **VERIFIED**：实现负责人（未参与该修复）在本分支把 `useGateApprovals.ts` 换回 `37a763d` 的版本，`PulseInbox.test.tsx` 2 条新测试为红；复原后通过 |
| M2A3-IR-F02 | P3 | 点徽标关闭它打开的列表时焦点掉到 `<body>`（WebKit 不聚焦被点的按钮，持有焦点的行随列表卸载） | `M2A3IndependentReview` | `9635123` → `054f23d`（与 `Escape` 同样把焦点交回徽标） | **VERIFIED**：同一次换回运行（`TitleModeSwitch.tsx` 换回 `37a763d`），新测试为红；合计 3 failed / 7 passed，复原后 10 / 10 |
| M2A3-IR-F03 | P3 | A2-3 记录里六处说法与代码 / 记录不符（不存在的 `attentionEntries`、"与侧栏同序"、Vitest 增量、`fake-model.log` 位置、"焦点去向没有组件测试"、矩阵重算说明） | `M2A3IndependentReview` | `6a6570e` → `dbef978` | **VERIFIED**：实现负责人逐处对照代码与运行记录，改正成立；没有改变任何验收状态或计数 |
| M2A3-IR-F04 | P3 | 探针构建写出的 `frontend/wailsjs/`（含 `ProbeStartWithWorkflow`）、`frontend/package.json.md5`、`build/darwin/Info.plist` 没有被忽略，`git add -A` 会把探针接缝提交进正式前端 | `M2A3IndependentReview` | `4a41108` → `82072aa` | **VERIFIED**：cherry-pick 后本工作树 `git status` 不再列出这三项 |
| M2A3-IR-O01 | P3 | 收件箱与侧栏"需要你"组同一组会话、不同顺序 | 设计负责人裁决 | 按 DESIGN §5 接受：收件箱是待处理队列，按 Pulse 的轻重排序；侧栏是会话目录，按最近活动 | 已裁决 |
| M2A3-IR-O02 | P3 | `useNeedsYou` 在不显示收件箱时也为每个停在闸门的会话读工作流摘要 | — | 上界是停在闸门的会话数，每次状态变化一次本地调用；Focus Pulse 的徽标需要它在任何模式下都准确 | 观察，DEFER（触发：闸门会话数 > 20 或可测的 IPC 开销） |
| M2A3-IR-O03 | P3 | 确认成功后淡出中的行仍在 Tab 顺序与可访问树里（一两百毫秒） | 设计负责人裁决 | 按 DESIGN §5 / §9 接受；焦点由 `useKeepRowFocus` 移到下一行，VoiceOver 的实际观感列入 OWNER_CHECK | 已裁决 |
| M2A3-IR-O04 | P3 | `AC-A-05` 的打包应用 PASS 由两次真实换列与同批运行的列位置支撑，没有一次运行让同一张卡片走完四个状态 | — | 记录如实；在同一场景里走完四态的探针步骤随下一次改看板时补 | 观察，DEFER（触发：改看板列或状态词汇） |
| M2A3-IR-O05 | P3 | 探针接缝 `ProbeStartWithWorkflow` 绕过 `StartAgent` 的策略与推理强度校验 | — | 只在 `uiprobe` 构建里，参数是常量，默认构建没有该方法（`TestDefaultBuildHasNoProbe`） | 观察 |

A2-4（`bb868e7`、`2ae0207`、`8c1b50f`，含 `M2-L06`）：**PASS WITH FIXES**，审核者 `M2A4IndependentReview`（运行模型 `local/combo/deepseek-v4.1-flash`，未参与 A2-4 实现），报告 [reviews/m2-a4/REVIEW.md](reviews/m2-a4/REVIEW.md)；审核分支 `review/desktop-2.0-m2-a4`（起于 `8c1b50f`）的 `8a263e3`、`ff64b9c`、`0d54ebf` 已 cherry-pick 为本分支 `cd522d8`、`b2458f7`、`1ffa515`。审核者没有运行打包应用探针（当时屏幕被另一次运行占用），打包应用的证据仍是实现负责人的 `m2-a4` 6 / 6。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 → 本分支） | 状态 |
|---|---|---|---|---|---|
| M2A4-IR-F01 | P3 | 已存状态里 `agents.inspectorPin` 不是字符串（`null`、数字）时 `parseAgents` 返回 null，`deserialize` 因此作废**整份**已存状态（Tab、关闭历史、IDE 编辑器、模式），而不是只丢掉这一项偏好 | `M2A4IndependentReview` | `ff64b9c` → `b2458f7`（读不了的钉住按"跟随前台"处理，与早于该字段的状态相同） | **VERIFIED**：实现负责人（未参与该修复）在本分支把 `persistence.ts` 换回 `8c1b50f` 的版本，`persistence.test.ts` 1 failed / 20 passed（"drops a malformed one alone"），复原后 21 / 21 |
| M2A4-IR-F02 | P3 | `M2-L06` 在对话页（`ThreadTasksLayer`，快照里看到缺陷的那一处）没有回归测试，只有 Inspector 一处有 | `M2A4IndependentReview` | `8a263e3` → `cd522d8`（新 `ThreadTasksLayer.test.tsx`） | **VERIFIED**：实现负责人在本分支把该处换回 `info.readyForReview`，新测试 1 failed，复原后 1 passed |
| M2A4-IR-O01 | P3 | 主体条与 `sessionStatus` 要求主体会话在 Core 最近一页里；更旧的前台线程没有主体条 | — | 已有窗口限制的延伸；会话窗口可翻页时改为按 id 读会话 | 观察，DEFER（触发：会话窗口翻页） |
| M2A4-IR-O02 | P3 | 更旧的被钉会话在重启后回到前台、钉住随 Tab 丢弃一并取消 | 设计负责人裁决 | 按 DESIGN §8 接受 | 已裁决 |
| M2A4-IR-O03 | P3 | `useTaskState` / `useChecks` 在提交后的 effect 里清空数据，换主体时可能有一帧旧数据（本切片未改的模块，Tab 切换早有） | — | 帧测量抓到时按 `dataSessionId` 挡显示 | 观察，DEFER |
| M2A4-IR-O04 | P3 | 主体链接的名称用 `String.replace` 填入标题，标题含 `$&` 等时名称变形 | 设计负责人裁决 | 实现负责人核对后范围更大：前端 43 处 `模板.replace("{x}", 值)`，其中会话标题、设置搜索词、项目名、Core 的错误文字等都可能含 `$` 模式；A2-5 的 `fill`（`delivery-model.ts`）与 `config-warnings.ts` 用替换函数，没有此问题。按 V1 R2 T1 E4 = 34 分（低）记入 `TODO.md` P3：一个共用的 `fill` 并迁移全部调用处，不在单处打补丁 | DEFER（P3，触发：下一次改 i18n 填充，或出现变形的标题） |
| M2A4-IR-O05 | P3 | Inspector 关闭时仍在钉住会话的子 Agent 事件后读取 | — | 次数与前台对话相同；成为瓶颈时按打开状态门控 | 观察 |
| M2A4-IR-O06 | P3 | `PulseInbox.test.tsx` 在全量并行时偶发失败一次，单独与第二次全量都通过 | — | 与 `M2-L07` 同类的负载偶发，机制未定；再出现时由 A2-3 负责人查焦点归还的时序 | 观察 |
| M2A4-IR-O07、O08 | — | 测试数 886 / 887 的差别、文案与设计一致 | — | 不是缺陷 | 已处理 |

A2-5（`1b0ea05`、`efd49af`、`4482b49`、`37a763d`，含 `M2-L07`）：**PASS WITH FIXES**，审核者 `M2A5IndependentReview`（运行模型 `local/combo/deepseek-v4.1-flash`，未参与 A2-5 实现），报告 [reviews/m2-a5/REVIEW.md](reviews/m2-a5/REVIEW.md)；审核分支 `review/desktop-2.0-m2-a5`（起于 `37a763d`）的 `32c2a74`、`a4d46fe`、`0cb36b3`、`9f3f7e4`、`408d20b` 已 cherry-pick 为本分支 `f4a3892`、`e601c7e`、`fe050b2`、`b65e4b6`、`a2d9bfc`。审核者读了 `m2-a5` 的报告与快照，没有另跑打包应用。三条修复均已由实现负责人复核，A2-5 审核关闭。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 → 本分支） | 状态 |
|---|---|---|---|---|---|
| M2A5-IR-F01 | P2 | 借来的工作树（Core `role: borrower`）的"修改都已提交"写成未知"工作树目录不存在"，DESIGN §7.1 要求不适用"由所属会话交付"。Core 对 borrower 在 stat 之前就返回（`runtime/worktree_safety.go`，`v0.1.4` 第 229–231 行，实现负责人核对），`exists` 恒为 false，borrower 分支走不到 | `M2A5IndependentReview` | `32c2a74` → `f4a3892`（borrower 判断移到 `exists` 之前） | **VERIFIED**：实现负责人把 `delivery-model.ts` 换回 `f4a3892^` 的版本，新测试 1 failed / 13 skipped，复原后 14 / 14 |
| M2A5-IR-F02 | P3 | 检查一行在读取中与读取失败时的来源写"不在 Git 中，结果不会被接受"——那是 Core 回答之后才有的结论，读取失败时一行里说了两件互相矛盾的事 | `M2A5IndependentReview` | `a4d46fe` → `e601c7e`（默认来源"Core 检查结果"） | **VERIFIED**：同法换回 `e601c7e^`，新测试 1 failed（期望"Core check results"，实际带"not in git"），复原后 14 / 14 |
| M2A5-IR-F03 | P3 | 由审核者的 `O02` 升级（设计负责人裁决）：Core 的 `WorktreeHandoffPlan` 不看角色（`v0.1.4` `runtime/worktree_handoff.go:40` 起），`ApplySessionWorktree` 对 borrower 返回 `ErrWorktreeBorrowed`（同文件第 139–140 行，实现负责人核对），界面因此对借来的工作树写"N 个提交可以应用"、给出可用但必然失败的按钮，与上一行的"属于另一个会话"矛盾。IDE 源代码管理的交接卡片同样给出这个按钮。Desktop 不需要 Core 改动就能说对：借用者的交接一行不适用、清单与源代码管理都没有按钮（DESIGN §7.1 已改） | `M2A5IndependentReview`（发现者） | `9f3f7e4` → `b65e4b6`（检查结果为 borrower 时交接一行不适用；`DeliveryChecklist` 与 `WorktreeHandoffCard` 对借用者不给按钮；检查读取中或失败时仍按计划） | **VERIFIED**：实现负责人把四个源文件换回 `b65e4b6^`、保留新测试，`delivery-model` / `DeliveryChecklist` / `useSourceControlPage` 三个测试文件 3 failed / 26 passed（三个新测试：结论 `met` 而非 `na`、找不到"Not applicable"、出现了按钮），复原后 29 / 29；摘入后全量 Vitest 125 个文件 916 项、`tsc` 通过，Playwright"changes"相关 6 项通过。打包应用里没有构造借用者 |
| M2A5-IR-O01 | P3 | DESIGN §7.1 / §7.2 写"主检出"，界面与验收记录写"主工作区" | 设计负责人裁决 | 改文档：DESIGN 两处改为"主工作区"，界面不变 | 已处理 |
| M2A5-IR-O02 | P3（Core 侧） | 同 `F03` 的 Core 一面：计划不看角色 | — | Desktop 一面由 `F03` 处理；Core 一面记入 `TODO.md`（Core 的计划对 borrower 给出 `blockedReason`），不阻塞 | DEFER（Core） |
| M2A5-IR-O03 | P3 | 一次打开变更视图读两次 `WorktreeConflicts`（变更视图与清单各一次），两份快照可能短暂不一致 | — | 每行仍只来自一份 Core 回报；合并读取要改变更视图的结构，收益小 | 观察，DEFER（触发：冲突读取成为可测的开销，或两处出现可见的不一致） |
| M2A5-IR-O04 | P3 | 点一次清单的刷新发出两轮读取（`refresh` 的计数与 `onRefreshView` 引起的 `revision` 各一轮），第一轮的回复多半被丢弃 | — | 结论正确，只是浪费一轮本地调用；V1 R1 T1 E4 = 29 分（低） | 观察，DEFER（触发：下一次改清单的读取时机） |
| M2A5-IR-O05 | P3 | 应用失败的提示在之后一次成功的读取后仍在 | 设计负责人裁决 | 保留：提示说的是上一次"应用"的结果，读取不改变那次应用失败的事实；下一次应用时清除。DESIGN §7.2 写明 | 已裁决 |
| M2A5-IR-O06 | — | 确认框打开时换会话会应用新会话的提交 | — | 今天走不到（模态层与命令门控挡住换会话的路径）；改模态规则时给 `HandoffApplyButton` 加 `key={sessionId}` | 观察 |
| M2A5-IR-O07、O08 | — | `checkState` 提取后 satisfied 无 deciding 的文字变化不可观察；记录与实现一致 | — | 不是缺陷 | 已处理 |

A2-6（`e1fd637`、`ff3a555`、`2447176`、`f357216`、`bb8fc2c`、`b339da1`、`0e5b62d`，含 `M2-L08`–`M2-L11`）：**PASS WITH FIXES**，审核者 `M2A6Review2`（运行模型 `local/combo/deepseek-v4.1-flash`，未参与 A2-6 实现），报告 [reviews/m2-a6/REVIEW.md](reviews/m2-a6/REVIEW.md)；审核分支 `review/desktop-2.0-m2-a6`（起于 `0e5b62d`）的 `c74ba1e`、`c67491d` 已 cherry-pick 为本分支 `4ba059e`、`34be235`（DESIGN 修订记录与 A2-1b 的一行冲突，两行都保留）。同一范围误派了第二位审核者 `M2A6Review2-2`（同一工作树），第一位发布结论后由实现负责人停止，它没有提交。`M2-L08`–`M2-L11` 四项由审核者 **VERIFIED**（见模块 2 上表）。审核者没有重跑打包应用探针，打包应用证据仍是实现负责人的 `m2-a6` 5 / 5。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 → 本分支） | 状态 |
|---|---|---|---|---|---|
| M2A6-IR-F01 | P3 | `f357216` 把对话页闸门卡片的按钮写死为"确认并继续"；同一 action 同时有多个未满足的人工闸门时（Core `v0.1.4` `workflow/runtime.go` `PendingGates`），确认其中一个后运行仍停着，"并继续"不成立；收件箱按 `useGateApprovals` 的 `more` 在两个词之间切换，卡片没有 | `M2A6Review2` | `c74ba1e` → `4ba059e`（卡片按位置：最后一张"确认并继续"，前面的"确认"） | **VERIFIED WITH FOLLOW-UP**：实现负责人（未参与该修复）把三个源文件换回 `4ba059e^`、保留新测试，2 failed（旧卡片的 `approveLabel` 属性测试不再传入，按钮无字；行为上的红见审核者的 1 failed / 1 passed），复原后 2 / 2。复核中发现按位置的规则对"先确认后一个闸门"不成立，另立 `M2A6-V-F01` |
| M2A6-V-F01 | P3 | `4ba059e` 的规则让最后一张卡片说"确认并继续"，但 `approveGateAndContinue` 只在一个人工闸门都不剩时启动运行：两个闸门都待确认时先点最后一张，运行不继续，按钮的话仍不成立。收件箱的规则（`more = gates.length - 1`）与确认的先后无关 | 实现负责人（复核时发现） | `d863c3f`：卡片在只剩一个待确认的人工闸门时说"确认并继续"，否则每张都说"确认"；`ApprovalCard.test.tsx` 两个闸门时期望两张都是"Approve"。红：新测试放在 `4ba059e` 的卡片上 1 failed / 1 passed（第二张是 "Approve and continue"）；绿：2 / 2。DESIGN §6、ACCEPTANCE §8.1、IMPLEMENTATION §11 随之改写 | **VERIFIED**：`I3TReview`（未参与该修复）把 `ApprovalCard.tsx` 换回 `4ba059e`，1 failed / 1 passed（`["Approve","Approve and continue"]`），复原后 2 / 2；并核对规则与 `useGateApprovals` 的 `more`、`approveGateAndContinue`"不剩人工闸门才启动"一致，与确认先后无关 |
| M2A6-IR-O01 | P3 | 安静阶段在标题标签与侧栏行里颜色、字重不同（`is-quiet` 没有全局规则） | 设计负责人裁决 | 按设计接受：需要你的状态两处同色；安静的状态取各表面的中性文字层级（标题 `--fg-2` / 600，侧栏 `--fg-3` / 400），与周围文字的层级一致。IMPLEMENTATION §11.2 的"分量应当相同"改写为这一条 | 已裁决，文档在 `d863c3f` |
| M2A6-IR-O02 | P3 | "已中断"的图标是灰色（`base.css`），文字是危险色，§2 写危险 | 设计负责人裁决 | §2 不改，图标改为危险色，与"失败"同一条规则（`base.css`）。一次性 Playwright 计算值检查（未提交）：深色 `rgb(255, 122, 122)`、浅色 `rgb(176, 42, 42)`，图标 = 文字 = 失败图标，`is-idle` 仍为中性 | 已修复，`d863c3f` |
| M2A6-IR-O03 | P3 | §2 写"在别处运行"，界面写"在其他位置运行" | 设计负责人裁决 | 界面向 §2 看齐：`runningElsewhere` 与 `taskRunningElsewhere` 的中文改为"在别处运行"（更短，§5 状态列 148px 的宽度按它计算）；英文不变 | 已修复，`d863c3f` |
| M2A6-IR-O04 | — | 任务卡片的状态词用 `tone-*` 一套类，会话阶段用 `hint-*`，两套定义、颜色相同 | — | 不是缺陷：`TaskPhase` 与会话阶段不是同一枚举。合并的触发条件：下一次改任务卡片的词或色调 | 观察，DEFER |
| M2A6-IR-O05 | P3 | 归档的 3 张"打包应用"图是 WebKit 网页快照，窗口截图失败、`document.hasFocus()` 为假 | — | ACCEPTANCE §8.2 写明 | 已处理，`d863c3f` |
| M2A6-IR-O06 | P3 | ACCEPTANCE §8.2 提到的 14:42Z、14:44Z 两次运行没有归档 | — | 两次运行仍在 `/tmp`：报告与快照补存为 `verification/runs/2026-11-27T14-42-12Z-m2-a6`、`…T14-44-35Z-m2-a6`；第一次的快照可见"等待确认 · 进行中"与按钮"确认"，与记述一致 | 已处理，`d863c3f` |
| M2A6-IR-O07 | P3 | "在别处运行"没有夹具，端到端没有量过 | — | 加一个夹具会话会改变全部截图与计数；触发条件：下一次改视觉夹具的会话列表，或改 `elsewhere` 的画法 | 观察，DEFER |
| M2A6-IR-O08 | P3 | DESIGN §7.1 描述了审核分支上尚未实现的 `M2A5-IR-F03` | — | 本分支已有 `M2A5-IR-F03`（`b65e4b6`），文档与代码一致 | 已处理（本分支不成立） |
| M2A6-IR-O09 | — | `.subagent-status` 没有样式，安静状态靠继承 | — | 不是缺陷；给 `small` 改色时补显式规则 | 观察 |

A2-1b（`c322b10`、`4c66425`、`cd6c6b1`（`M2A1-IR-O05`）、`816febe`、`cb753da`）：**PASS WITH FIXES**，审核者 `M2A1bReview`（运行模型 `local/combo/deepseek-v4.1-flash`，未参与 A2-1b 实现），报告 [reviews/m2-a1b/REVIEW.md](reviews/m2-a1b/REVIEW.md)；审核分支 `review/desktop-2.0-m2-a1b`（起于 `cb753da`，工作树 `wt/desktop-2.0-review-m2a1b`）的 `779e6e8`、`63733c0`、`bfd98dc` 已 cherry-pick 为本分支 `60b82a0`、`d9459d5`、`c187351`，无冲突。实现者的两项红 / 绿声明（`⌘A` / `Esc` 依赖两个 `tabIndex=-1`；`M2A1-IR-O05` 的过时文案）由审核者独立 **VERIFIED**。审核者没有跑打包应用探针。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 → 本分支） | 状态 |
|---|---|---|---|---|---|
| M2A1b-IR-F01 | P2 | 批量执行中打开另一个项目，`withUpdatedSession` 无条件把旧项目的会话写进新项目的状态：它们出现在新项目的侧栏、全部会话、首页，点开时以新项目的身份请求 | `M2A1bReview` | `779e6e8` → `60b82a0`（写入时比较状态里的项目与批量开始时的项目） | **VERIFIED**：实现负责人（未参与该修复）把 `useSessionMaintenanceActions.ts`、`App.tsx` 换回 `60b82a0^`、保留新测试，1 failed（旧项目的 `session-2` 写进 `/elsewhere`），复原后 8 / 8。测试没有覆盖第二处判断（换项目后跳过关闭 Tab），见 `O07` |
| M2A1b-IR-F02 | P3 | 全部选中项都被跳过（都在本进程运行）的归档什么也没改变，却清空了选择、收起了批量条 | `M2A1bReview` | `63733c0` → `d9459d5`（只有 `done` 非空时清空） | **VERIFIED**：实现负责人把 `useSessionsBatch.ts` 换回 `d9459d5^`，新测试 1 failed（`bar()` 为 null），复原后 21 / 21。DESIGN §3.8 随之改写 |
| M2A1b-IR-O01 | P3 | DESIGN 写"搜索词变化不清空选择，被隐藏的项…"，界面上走不到：有选中项时批量条取代页顶栏，搜索框不在屏上，`⌘F` 不做事 | 设计负责人裁决 | 实现正确（选择期间是一个专注的状态，与 Finder 的批量条、Mail 的编辑模式同类），DESIGN §3.8 改为写实际规则：搜索词在选择期间不变、先输入的词继续限定可见的选中项、要改词先 `Esc` | 已裁决，文档随本提交 |
| M2A1b-IR-O02 | P3 | "取消固定"作用于全部选中项（含本来就固定的），不是只撤销这一批 | 设计负责人裁决 | 保留：文案照实写数量；DESIGN §3.8 写明它是普通批量动作。若 Owner 用起来觉得意外，再改为与归档撤销同一规则 | 已裁决，文档随本提交 |
| M2A1b-IR-O03 | P3 | DESIGN 写"交叉淡入"，实现是页顶栏立刻让位、批量条淡入；动效规格没有这一行 | 设计负责人裁决 | 实现正确（交叉淡入要两条栏同时在场、绝对定位，牵动 36px 布局）；DESIGN §3.8 与动效规格 §3.8 补写（`fade-in`、`--dur-fast`、`--ease-out`，减少动态效果 1ms，`tokens.css` 的全局规则） | 已裁决，文档随本提交 |
| M2A1b-IR-O04 | P3 | DESIGN 写选中行悬停"悬停色叠在上面"，实现用 `--state-selected-strong` | 设计负责人裁决 | 实现正确，DESIGN 措辞对齐 token | 已裁决，文档随本提交 |
| M2A1b-IR-O05 | — | 选择期间看板切换不在屏上，"换到看板清空选择"只能先 `Esc` | — | 并入 `O01` 的 DESIGN 改写 | 已处理 |
| M2A1b-IR-O06 | — | IMPLEMENTATION §12.3 / §12.5 的 939 / 940 各在其提交上为真 | — | IMPLEMENTATION §12.7 写明；本分支摘入后为 966 | 已处理，随本提交 |
| M2A1b-IR-O07 | — | 批量中途换项目后关闭 Tab 的判断读渲染时赋值的 `ref`，可能滞后一次；实际影响为零（Tab 按项目分开，旧 id 找不到） | — | 记录；若以后 Tab 有"切回来时恢复"，改为读状态 | 观察 |
| M2A1b-IR-O08 | — | `m2-a1b/02` 的 `activeAfter: false` 是读得太早，下一步证明激活生效 | — | 记录；该字段不进 `pass` | 观察 |
| M2A1b-IR-O09 | P3 | `m1-s4/11` 的 `.then(() => true, () => false)` 被认为会把脚本错误也当成"没关" | — | **不成立**：`probe.wait` 吞掉谓词里的异常、只以超时拒绝（`scripts/ui-probe/prelude.js` 第 28–30 行）；页面重载时整段步骤脚本失去应答，运行器报"no answer from the app"，不会走到这个分支。不改 | 已处理（不成立） |
| M2A1b-IR-O10 | — | `cb753da` 的诊断监听器只读不改，记录由步骤 10 重置 | — | 不影响行为 | 观察 |

#### A2-7（2026-11-28）

A2-7（`b97aebc`、`5389396`、`4f4ebe8`（`M2-L14`）、`224cd1e`（`M2-L15`–`L17`）、`27c5163`、`9baa42c`）：**PASSED WITH FIXES**，审核者 `M2A7Review`（运行模型 `local-anthropic/combo/claude-opus-5-5`，未参与 A2-7 实现），报告 [reviews/m2-a7/REVIEW.md](reviews/m2-a7/REVIEW.md)；审核分支 `review/desktop-2.0-a2-7`（起于 `9baa42c`，工作树 `wt/desktop-2.0-review-a2-7`）。修复 `de49596`..`af3bff5` 已快进并入实现分支 `feat/desktop-2.0-harness-views`（2026-11-28）；实现负责人复核：`tsc --noEmit` 通过，时间线三个测试文件 49 / 49 通过。下表状态为审核者的修复结论，实现负责人复核未改动。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支） | 状态 |
|---|---|---|---|---|---|
| M2A7-IR-F01 | P2 | Core 把子 Agent 的每个事件（含输出片段）以 `subagent.event` 实时转发给父会话且不存储；时间线把每条列成一行，重开后消失，并把根会话存下的事件挤出 500 条窗口 | `M2A7Review` | `de49596`（`isTimelineEvent`：读页、实时并入、成行三处排除 `subagent.event`；DESIGN §14.6） | FIXED（红：`['run.started', 'subagent.event']`、`['relay', 'e1']`；绿） |
| M2A7-IR-F02 | P2 | 实时开关关掉后换 Agent / 搜索 / 刷新，新读取不显示，列表写"没有事件" | `M2A7Review` | `dc64ba2`（历史读完时显示当前窗口，之后才冻结；DESIGN §14.3） | FIXED（红：`expected [] to deeply equal ['e7']`；绿） |
| M2A7-IR-F03 | P3 | Core 的 `interrupted(paused)` 写成原始字符串与空闲图标，DESIGN §14.8 为"已暂停" | `M2A7Review` | `5caba89` | FIXED（红 / 绿，中英） |
| M2A7-IR-F04 | P3 | 无游标事件按时间字符串 `localeCompare` 排序，Core 去掉小数尾零后 `.1` 排在 `.12` 之后 | `M2A7Review` | `1b866ee`（按毫秒 + 纳秒比较） | FIXED（红 / 绿） |
| M2A7-IR-F05 | P3 | 中断运行的组头色调 `warn` 没有 CSS 规则，"中断"不是警示色 | `M2A7Review` | `6199b5b` | FIXED（红 / 绿） |
| M2A7-IR-F06 | P3 | AC-A-18 的"标明有界"记为 PASS，但界面对 `bounded_transcript` 不写任何话 | `M2A7Review` | `38f3b89`（`tlContentBounded` 中英）；ACCEPTANCE §10 的 AC-A-18 行随报告提交改写 | FIXED（红 / 绿；打包应用 `2026-11-28T03-51-44Z-m2-a7` 快照可见） |
| M2A7-IR-F07 | P3 | 折叠区的展开标记是 CSS 文本字形 `"›"`，不是 Lucide 图标 | `M2A7Review` | `7b23937`（`expand` 图标，展开时旋转） | FIXED（红 / 绿） |
| M2A7-IR-F08 | P3 | DESIGN §14.3 写工具条 36px，实现与"变更"视图同为 44px | `M2A7Review` | 随报告提交（DESIGN §14.3 与修订记录） | FIXED（文档） |
| M2A7-IR-O01 | — | 文档里的测试数、迁移的测试名、归档运行的结果与提交逐项核对成立 | — | — | 观察 |
| M2A7-IR-O02 | P3 | `m2-a7` 的快照是 WebKit 网页快照，窗口截图失败、`document.hasFocus()` 为假（本审核重跑相同） | — | runs README 已说明 | 观察 |
| M2A7-IR-O03 | — | 第一次归档的组头"11:04:46已结束"是 `M2-L14` 的证据，修复后的归档有分隔 | — | — | 观察 |
| M2A7-IR-O04 | — | 本切片没有改 Go；Go build / vet / test 在本地 Core 上通过 | — | — | 观察 |
| M2A7-IR-O05 | P3 | VoiceOver 读出为 OWNER_CHECK，审核未核对 | Owner | — | 观察 |

#### A2-8（2026-11-28）

A2-8（`373a0f3`、`664ef8a`，含 `M2-L20`–`M2-L22`）：**PASSED WITH FIXES**，审核者 `M2A8Review`（会话记录的运行模型 `local/combo/deepseek-v4.1-flash`，另有一次 `combo/claude-opus-5-5` 的自动思考判定调用；未参与 A2-8 实现），报告 [reviews/m2-a8/REVIEW.md](reviews/m2-a8/REVIEW.md)；审核分支 `review/desktop-2.0-a2-8`（起于 `664ef8a`，工作树 `wt/desktop-2.0-review-a2-8`）。修复 `a7ae41c`..`7bdf48b` 已拣选进实现分支 `feat/desktop-2.0-harness-views`，依次为 `049a965`（F03）、`2dd2b41`（F01）、`5da1981`（F02）、`943a61f`（F04）、`d3899d5`、`6743b62`（F02 测试与重构）、`e1f2fc3`（报告），无冲突。实现负责人复核（2026-11-28）：读过四笔修复的代码；`tsc --noEmit` 通过；Vitest 全量第一次 1195 / 1196（`useAgentCatalog.test.ts` "keeps each composer's pick its own"，与本批无关，单独 3 次 12 / 12，记入工作区 `TODO.md` `TEST-FLAKE-001`），第二次 1196 / 1196；一个临时测试确认 F01 新加的监听在同一页面的普通失焦保存后不多读 Core（读次数 1 → 1，测试已删）；Playwright `notebook-view` 与 `workspace-modes` 24 / 24（新起的 Vite；早上起的 34417 服务两项 Monaco 用例报"Cannot register two commands with the same id"，在新服务上通过，是长时间运行的开发服务的模块状态，不是代码）；打包应用探针 `m2-a8` 在 `e1f2fc3` 上 8 / 8（`2026-11-28T13-29-48Z-m2-a8`，覆盖 `O03`）。下表状态为审核者的修复结论，实现负责人复核未改动。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 → 本分支） | 状态 |
|---|---|---|---|---|---|
| M2A8-IR-F01 | P2 | `⌘[` 后立刻 `⌘]`：保存晚于"回来"时，屏上的页面不结算从记忆加载的草稿，仍标"未保存"并持有旧版本，之后的失焦会用旧文本覆盖 Core（DESIGN §15.4 要防的正是这条）；记忆满 32 个且都有草稿时淘汰刚写入的会话 | `M2A8Review` | `b4ebdf8` → `2dd2b41`（`onNotebookDraftSettled` 通知屏上页面丢掉草稿并重读；淘汰跳过刚写入的会话） | FIXED（红：`dirty: true`、`keeps the session just left`；绿） |
| M2A8-IR-F02 | P2 | 停在 Notebook、执行关闭时显示的对话没有 Inspector / `⌘I`；权限错误的恢复把位置改写成 conversation，违反"位置保留" | `M2A8Review` | `c604db1`、`544d869`、`fd3ef68` → `5da1981`、`d3899d5`、`6743b62`（`showsConversation`、`carriesInspector` 按屏上的页面判定） | FIXED（红：`onSetRoute` 被调用、浏览器 `toggle: 0`；绿：`toggle: 1`、位置仍在） |
| M2A8-IR-F03 | P3 | `GetEvalConfig` 答 `null` 时抛进无处理拒绝，全量 Vitest 退出码 1；DESIGN §15.1"读失败按关闭处理"不成立 | `M2A8Review` | `a7ae41c` → `049a965`（`config?.enabled`） | FIXED（红：`expected [TypeError] to deeply equal []`；绿，全量退出码 0） |
| M2A8-IR-F04 | P3 | DESIGN §15.4 把命令面板当作"键盘离开不保存"；实际 `⌘K` 使单元格失焦并保存 | `M2A8Review` | `223f147` → `943a61f`（文档 + Playwright） | FIXED（文档与行为一致，新 Playwright 通过） |
| M2A8-IR-O01 | — | 归档的探针结果与 ACCEPTANCE §11.2 逐项核对成立 | — | — | 观察 |
| M2A8-IR-O02 | P3 | 归档快照是 WKWebView 网页快照，`screencapture` 失败、`document.hasFocus()` 为假 | — | runs README 已说明 | 观察 |
| M2A8-IR-O03 | P3 | 审核没有重跑打包应用探针 | 实现负责人 | 已覆盖：`2026-11-28T13-29-48Z-m2-a8` 8 / 8（包 `e1f2fc3`，脏标记只是 `frontend/dist/.keep`） | 已处理 |
| M2A8-IR-O04 | P3 | 图片的 `align-self` 只对 `.nb-output-rich` 的子项成立；将来直接放在 `.nb-cell-outputs` 下的图片会被拉伸 | — | 现有结构成立，不改；改输出结构时一并处理 | 观察 |
| M2A8-IR-O05 | P3 | VoiceOver 读单元格与中文输入法组字时的 `⌘Enter` 未核对 | Owner | ACCEPTANCE §11 的 MANUAL_UAT_REQUIRED | OWNER_CHECK |
| M2A8-IR-O06 | P3 | `resetExecutionCapability()` 只有测试调用 | — | 测试专用，注释写明；不改 | 观察 |

## 模块 3

### 实现期间由实现负责人审阅发现并修复的问题（非独立审核）

| ID | 严重度 | 问题 | 修复提交 |
|---|---|---|---|
| M3-L01 | P2 | `⌘K` 命令面板与 `⌘P` 转到文件：在静止的指针下新排出的行触发 `mouseenter`（WebKit 还会在原地补一个 `mousemove`），光标被挪到指针下的行，`Enter` 执行的不是第一项；打开期间列表缩短后光标指向列表之外，`Enter` 什么也不做。在打包应用里操作命令面板时发现。现在光标只随真实的指针移动而动，并始终夹在列表内（`useListCursor`）；三个单测对旧实现全部为红（原记"两个"，复核者实测 3 / 3，`M1V-IR-O1`） | `f052ed9` |
| M3-L02 | P3 | 探针的隔离不完整：`open` 把运行器所在进程的环境带给应用，`ZDOTDIR` 指向 Owner 的主目录，探针终端里的 zsh 因此执行了 Owner 的 `~/.zshenv`（`HOME` 已隔离也没用）。打包应用 `m3-panel/08` 的快照里可见该文件的报错与 jenv 的输出。运行器现在把 `ZDOTDIR` 也指向隔离的主目录；修复后同一步骤的终端只显示系统默认提示符（[verification/runs/](verification/runs/README.md) 中 12:47 与 13:07 两次运行） | 随本次提交 |
| M3-L03 | P3 | 探针 `m1-s0/15` 偶发失败：逐个读取三个活动圈的角度时，读数之间相隔的时间足以差 1°（一次运行读到 49° / 50° / 50°），而断言要求完全相等。改为相差不超过 2°（含 360° 回绕）；没有对齐时间轴的圈仍会差出任意角度而失败 | 随本次提交 |

M3-L01 至 M3-L03 由 `M1FixVerification` 复核：`M3-L01` **VERIFIED**（3 红，3 / 3）；`M3-L02`、`M3-L03` 只读核实为逻辑已修正（**VERIFIED**，打包应用证据为实现负责人的运行，见模块 1 节"修复复核 M1V-IR"）。`2cce87c`（Agent 面板、`LC-D14`）本身的独立审核尚未进行。

I3-T（工作树系留）期间：

| ID | 严重度 | 问题 | 修复提交 |
|---|---|---|---|
| M3-L04 | P3 | `SkillsPanel.test.tsx`"keeps edit, save and delete…"在全量并行时偶发失败（`readonly=""`）：字段在正文到达前就显示并在读取期间只读（`aria-busy`），负载下断言时读取可能还没回来。测试改为等正文到达。红 / 绿：把内容读取延迟 50 ms，旧断言以同样的错误失败，新断言通过 | `fb9ef76` |
| M3-L05 | P3 | 工作树根目录的 `.git` 是一个**文件**（指向主仓库 Git 数据），Core 列出它（只省略 `.git` 目录），资源管理器把它当作检出里的文件显示。打包应用 `m3-tether` 发现。`checkoutEndpoint` 在工作树根的列表里去掉它（与 VS Code 默认的 `files.exclude` 一致），嵌套的同名条目与项目检出不变；`checkout-endpoint.test.ts` | `37087d0` |
| M3-L06 | P2 | "新建终端"重启了 shell 但键盘留在原处；重启到 Core 返回 id 之间键入的内容被丢弃（`onData` 只在有 id 时写入）。按钮现在把焦点给终端，启动期间的输入排队、拿到 id 后按序发送一次，被取代或失败的启动丢弃队列。红 / 绿：`TerminalPanel.test.tsx`（新）对 `3cbd061` 的实现 2 / 2 失败、修复后通过；`workspace-modes.spec.ts` 的焦点断言去掉 `focus` 调用时失败 | `37087d0` |
| M3-L07 | P3 | 菜单里选中项（`aria-checked="true"`）与悬停 / 键盘焦点项同为一块底色：检出菜单里指针停在另一项上时，看不出哪个检出是当前的。截检出菜单的图时发现。选中项改为在行尾画对勾（`menu-item-check`，强调色），底色只表示悬停与焦点；影响所有用 `checked` 的菜单（检出菜单、Agent 面板的最近对话、标题栏"更多"里的开关）。红 / 绿：`ContextMenu.test.tsx` 对 `d863c3f` 的实现 1 failed / 9 passed，修复后 10 / 10 | `b6c7487` |
| M3-L08 | P3 | 终端标签对项目检出也画工作树图标，检出段与菜单对项目检出画本地图标。打包应用 `m3-tether/08` 的快照里看到。改为与检出段同一条规则 | `b6c7487` |

I3-T（`cf2cae6`、`fb9ef76`、`3cbd061`、`37087d0`、`d097c15`、`b6c7487`、`02e1ac2`）：**PASS WITH FIXES**，审核者 `I3TReview`（运行模型 `local/combo/deepseek-v4.1-flash`，未参与 I3-T 实现），报告 [reviews/m3-i3t/REVIEW.md](reviews/m3-i3t/REVIEW.md)；审核分支 `review/desktop-2.0-i3t`（起于 `049cda7`，工作树 `wt/desktop-2.0-review-i3t`）的 `6fdfc66`、`bb939ec` 已 cherry-pick 为本分支 `5648805`、`dca49c6`，无冲突。审核者独立复现并 **VERIFIED**：`M3-L06`（2 failed → 14 / 14）、`M3-L07`（1 failed / 9 passed → 10 / 10）、`M2A6-V-F01`（见模块 2 A2-6 节）；`M3-L04`、`M2-L13` 只读核实（只改测试、断言不变，红依赖负载未复现）。审核者没有跑打包应用探针。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 → 本分支） | 状态 |
|---|---|---|---|---|---|
| I3T-IR-F01 | P3 | 打开另一个项目的第一次渲染仍带着上一个项目的 IDE 状态（`useWorkbenchRoute` 在 layout effect 里载入 Store）。有了系留，这份状态指向上一个项目的工作树**与会话**：开着的终端经 `SessionTerminalStart(<上个项目的会话>)` 重启一次，Core 拒绝，面板停在启动失败直到按"新建终端"；源代码管理经同一个过时的端点读取 | `I3TReview` | `6fdfc66` → `5648805`（Store 还不是本项目时，IDE 用项目检出，检出与端点一起换） | **VERIFIED**：实现负责人（未参与该修复）把 `useIdeController.ts` 换回 `5648805^`、保留新测试，1 failed（`expected '/wt/a' to be ''`），复原后 2 / 2 |
| I3T-IR-O01 | — | `useTether` 的 `resolving` 没有消费者 | 实现负责人 | `aadf023`：删除 | 已处理 |
| I3T-IR-O02 | — | `SessionCheckoutRoot` 对"工作树但无路径"的会话回落到项目根 | 实现负责人 | `aadf023`：改为报错（今天走不到；项目根不能替另一个检出） | 已处理 |
| I3T-IR-O03 | — | `checkoutEndpoint` 用 `session === ""` 判断项目检出，手工构造的坏组合会静默降级到项目作用域 | 实现负责人 | `aadf023`：改用 `key === ""`。红：新测试在旧判断下 1 failed / 3 passed；绿 4 / 4 | 已处理 |
| I3T-IR-O04 | — | 源代码管理的提交说明与失败原因跨检出保留 | 实现负责人 | `aadf023`：`ScmView` 以检出为 `key`。红：`IdeSideBar.test.tsx` 新测试在加 `key` 前失败；绿 | 已处理 |
| I3T-IR-O05 | — | `AC-I-32` 依赖的端点路由没有测试（审核者用一次性测量确认六个调用零交叉） | 实现负责人 | `aadf023`：`checkout-endpoint.test.ts` 固定两个方向的路由 | 已处理 |
| I3T-IR-O06 | — | 检出变化后资源管理器的树晚一帧清空 | — | 记录：与切换项目时其余状态的一帧陈旧同类，肉眼不可见；触发条件：以后要消掉这一帧时把 `useDirTree` 改为渲染期重置 | 观察 |
| I3T-IR-O07 | — | `m3-tether/08` 往终端打字用合成输入（Pinyin 输入源的原因已写明） | — | 记录：分工诚实，真实按键在步骤 05–06 | 观察 |
| I3T-IR-O08 | — | Go 越界断言只查 `err != nil` | 实现负责人 | `aadf023`：断言原因含 `escapes` | 已处理 |

`aadf023` 的六项处理由实现负责人完成，属于对观察项的清理，不是独立审核结论；下一次模块 3 审核时一并复看。

I3-E1（只读文件编辑器，`8a259ff`、`2bcff4b`、`3c3e30c`）：独立审核 **PASS WITH FIXES**（2026-11-28，审核者 `local-anthropic/combo/claude-opus-5-5`，分支 `review/desktop-2.0-i3e1`）。代码无缺陷；两项验收文档的证据说法与存档运行不符，由审核者修复（`8d0af34`，已拣入本分支为 `72afafd`）。审核者的检查：Go 适配层对照 Core 哨兵错误、两种越出检出的符号链接、`with-local-core.sh` 下全量 `go build / vet / test`、Monaco 40.1.1 源码中每条编辑路径的只读检查、`vite build` 首屏体积、`tsc` 与 Vitest 1047 项、各 `report.json` 与 `rss.log` 的复算。

| ID | 严重度 | 问题 | 负责人 | 修复 | 状态 |
|---|---|---|---|---|---|
| I3E1-IR-F01 | P3 | AC-I-40 / AC-I-45 写首次打开 540 ms、着色 697 ms，两次存档运行里都没有这组数（01:00Z 为 504 / 656 ms，01:08Z 为 462 / 626 ms） | 审核者（发现者） | `8d0af34`：改引存档值；红：核对脚本 `UNSUPPORTED 540/697` 退出 1，绿：退出 0 | FIXED，审核者自验；文档项，不再另行复核 |
| I3E1-IR-F02 | P3 | AC-I-44 写 `util.ts` Tab"真实点回"，场景 `m3-editor/05` 实际用的是合成的 `probe.click`；真实输入只有其后点进编辑器与键入 `x` | 审核者（发现者） | `8d0af34`：如实写成合成点击 + 真实点击编辑器与键入 | FIXED，同上 |
| I3E1-IR-O01 | — | `vite.config.ts` 的 `textmateImportShape` 只检查路径匹配的文件；升级 Monaco 时文件改名或表达式出现在新文件里会静默通过，产出不着色的编辑器 | — | 记录：包版本精确钉在 40.1.1；触发条件：升级 `@codingame/monaco-vscode-*` 时先复核该检查 | 观察 |
| I3E1-IR-O02 | — | 检出内指向外部的悬空符号链接显示为"不存在"而非越界错误：Core 的 `EvalSymlinks` 先因 ENOENT 失败，越界检查没有机会运行。不会读到检出外的内容 | — | 记录：Core 侧的检查顺序，Desktop 对哨兵的映射正确 | 观察 |
| I3E1-IR-O03 | — | macOS"增强对比度"在编辑器打开期间变化时，颜色覆盖只在主题切换时重算 | — | 记录：触发条件：编辑器跟随系统对比度变化成为需求时，让 `engine.ts` 同时监听 `prefers-contrast` | 观察 |

## 模块 4

### 实现期间由实现负责人审阅发现并修复的问题（非独立审核）

D4-1 Agent 执行调试的打包验收（[module-4-debug/ACCEPTANCE.md](module-4-debug/ACCEPTANCE.md) §1.3）中发现 `M4-L01`–`L03`；D4-2a 实现与夹具截图中发现 `M4-L04`–`L06`（[module-4-debug/IMPLEMENTATION.md](module-4-debug/IMPLEMENTATION.md) D4-2a）；D4-2b 实现中发现 `M4-L07`–`L08`（同文件 D4-2b）；D4-2c 实现中发现 `M4-L09`–`L11`（同文件 D4-2c）；D4-2 打包验收（`m4-d2`，真实 Core 与 `lldb-dap`）中发现 `M4-L12`–`L16`（[module-4-debug/ACCEPTANCE.md](module-4-debug/ACCEPTANCE.md) §5.3）。

| ID | 严重度 | 问题 | 修复提交 |
|---|---|---|---|
| M4-L01 | P3 | 没有活运行的 Agent 详情"启动于"写 `08:05:43`。Core 的 `HubAgent.StartedAt` 是带 `omitempty` 的 `time.Time`，零值仍被序列化为 `0001-01-01T00:00:00Z`（Core 只在有活运行时赋值，`runtime/hub_control.go` 约 293 行，所以凡是没有活运行的 Agent 都如此）；`clockTime` 按本地时区换算，得到上海 1 年的地方平时。打包快照 `2026-11-28T04-29-06Z-m4-d1/14-after-restart.png` 发现 | `c002242`：`coreTime` 把 Go 的零时间当作没有时间；新增 Vitest 用例修复前红、修复后绿；`m4-d1` 步骤 14 断言"—" |
| M4-L02 | P3 | 打包回归 `m2-a7` 步骤 05 超时：场景在动作行找"继续"，D4-1（`49f3a4b`）把停住时的"继续"移到了边界条（module-4 DESIGN §2.1）。D4-1 的自检没有跑打包回归 | `e7e6b25`：场景到边界条里找"继续"并断言动作行已没有"暂停"；红 `2026-11-28T04-33-54Z-m2-a7`，绿 `…04-37-06Z-m2-a7` 6 / 6 |
| M4-L03 | P3 | 过期提示写"请刷新后重试"，要人去刷新；Desktop 在 `stale_revision` 后已自动重读，设计写的是"已刷新，请重试"。界面与设计不一致 | `68f3cc2`：中英文改为"已重新读取，请再试一次"；DESIGN §2.1 同步；`m4-d1` 步骤 08 按新文字断言 |
| M4-L04 | P2 | D4-2a 调试视图里叶子变量的按钮是 `disabled`：不能聚焦、没有提示；侧栏把长值截断后无法读到全文（键盘与鼠标都读不到）。实现者对 `?debug=paused` 夹具截图时发现 | `71b919b`：叶子行保持可聚焦，`aria-disabled` 只用于运行中不可展开的行，提示写全 `名: 类型 = 值`；`DebugView.test.tsx`"keeps a paused program's leaf values focusable and readable in full"改前覆盖文件上红、改后绿 |
| M4-L05 | P3 | `SettingsSheet.test.tsx` 的"has every registered item's anchor on its pane"在新的 Debugging 页调用 Wails 桥而失败（jsdom 里没有桥） | `71b919b`：该测试模拟 `programDebugHost`，同 Provider 页；全量 Vitest 由 2 个失败变为通过 |
| M4-L06 | P3 | 1024 宽时调用栈每一帧的 `文件:行` 都被截断（`runtime.g…`），函数名占固定 60%；人靠位置判断在哪里停 | `71b919b`：函数名先让出宽度，位置不缩（最多 65%）；`run-debug.spec.ts`"plate: paused at 1024"断言没有被截断的位置，改前覆盖文件上红（4 个位置被截断）、改后绿 |
| M4-L07 | P2 | D4-2b 按设计实现的浮动调试工具条（编辑器区顶部居中、Tab 行下 6 px）落在编辑器自己那一行上：1440 宽盖住面包屑，1024 宽盖住面包屑、检出范围标签与"在此文件中搜索"按钮。实现者用几何测量脚本发现 | D4-2b 提交：工具条改为最右编辑器组 Tab 行右端的占位条，DESIGN §3.11 修订；`run-debug.spec.ts` 在 1440 / 1024 断言无重叠，通过。红只有测量脚本，该断言未对浮动版本运行 |
| M4-L08 | P2 | D4-2b 把配置读取移到窗口级后，每次切到 IDE 都调用 `GetProgramDebugHost`，违反模块 1"切换模式不向 Core 发请求" | D4-2b 提交：按"项目 · 开关 · 打开次数 · 重试"只读一次；红：`workspace-modes.spec.ts` 与 `ide-agent-panel.spec.ts` 的切换测试各 3 次多余调用而失败；绿：两文件与 `run-debug.spec.ts` 34 / 34 |
| M4-L09 | P2 | D4-2c 设计的"允许副作用"开关关着时"计算没有副作用的表达式"；Core 的只读路径只按名字查变量、不执行目标代码，照设计做会把 Core 的正常拒绝显示成"调试失败" | `886e5ca`：改为"运行代码"，关时只按变量名查找，被拒写规则；DESIGN §3.12 同步 |
| M4-L10 | P3 | Core 对"非变量名的只读求值"与"控制被拒"都回 `debug operation denied`，只看字符串会把后者也说成只读规则 | `886e5ca`：输入不是标识符时才归为只读规则 |
| M4-L11 | P3 | 调试控制台输入框的全局 `:focus-visible` 描边与输入行的焦点线叠成两层框 | `886e5ca`：整行一圈焦点环 |
| M4-L12 | P2 | 会话运行中才打开"允许有副作用的求值"：Core 读回为开，但该会话求值被 Core 以 `notGranted` 拒绝（Core 在会话启动时定下权限），界面却让开关可开并误写"需要授权" | `4deff80`：授权放宽前已有的会话写"需要重新启动"；"权限"写明只作用于之后启动的会话；打包 `m4-d2` 步骤 10、12 |
| M4-L13 | P2 | 分离后写"程序继续运行"，但 Core 不报告启动的程序的 pid；打包实测 7 次中 1 次程序随即结束 | `4deff80`：只写调试器已放手，lldb 时写可能随之结束；`DEBUG-DETACH-001` 记录实测 |
| M4-L14 | P2 | `lldb-dap` 在 `configurationDone` 后不发 `continued`，Core 一直报 `configuring`，没有断点的程序显示"配置中"、暂停不可用 | `4deff80`：本窗口已配置的会话显示为运行中；Core 侧 `CORE-REQ-15` |
| M4-L15 | P3 | 授权卡说 Agent 可以用调试，但默认权限 / 未受信任项目下 Core 不给 Agent 调试工具 | `4deff80`：授权卡写明"完全访问"与受信任项目两个前提 |
| M4-L16 | P2 | 你自己启动的会话也给"交还给 Agent"；Core 只让 Agent 控制它自己的运行启动的会话，交出去就没人能单步它。截图复查发现 | `d1d572d`：只在会话带 `runId` 时给；`m4-d2` 步骤 04 / 17 断言；打包重跑 `2026-11-28T10-06-46Z-m4-d2` 步骤 04 `handBack: false`、步骤 17 `true` |
| M4-L17 | P2 | 真实 `lldb-dap` 的版本串 `lldb-dap: LLVM (http://llvm.org/):` 让启动表单的"Debugger"下拉比侧栏宽：Run and Debug 横向滚动 28 px、下拉箭头不可见（打包 `m4-d2` 两次运行的步骤 15、20 快照）。根因是 `DesktopSelect` 触发按钮（`inline-flex`）不比其不换行内容窄；夹具版本串短、断言在启动表单收起时做 | 本提交：`.desktop-select-trigger { max-width: 100% }`；夹具改用真实版本串，`run-debug.spec.ts` 展开启动表单后量侧栏，修复前 31（红）、后 0（绿）。INDEPENDENT_REVIEW_PENDING |

观察（不修）：Core 的 `omitempty` 对 `time.Time` 无效，同一形状的字段在 Core 里还有若干（`runtime/hub_control.go:112` 等）。Desktop 侧以 `coreTime` 统一处理时间线里的这一处；其它界面若显示 Core 的可选时间，应复用它。

### 独立审核

#### D4-1（2026-11-28）

D4-1（`49f3a4b`、`314e1f0`、`c002242`（`M4-L01`）、`68f3cc2`（`M4-L03`）、`e7e6b25`（`M4-L02`）、`24a5b44`、`c10e2d8`）：**PASSED WITH FIXES**，审核者 `D41Review`（运行模型 `local-anthropic/combo/claude-opus-5-5`，未参与 D4-1 实现），报告 [reviews/d4-1/REVIEW.md](reviews/d4-1/REVIEW.md)。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 `review/desktop-2.0-d4-1`） | 状态 |
|---|---|---|---|---|---|
| D41-IR-F01 | P2 | 窗口高度不够（最小高度 540）时"单步到"菜单向上翻转后以按钮下方那一点为终点，盖住分体按钮；再点一次 `⌄` 落在"下一次请求之前"上，向 Core 发出 `step turn` | `D41Review` | `c20a251`（`ContextMenu` 的 `at.endY`，`AgentPauseBar` 传按钮上缘；DESIGN §2.1） | FIXED（红：Vitest `top` 收到 `160px`、Playwright 菜单下缘 361 > 按钮上缘 331，按钮中心命中"Next request"；绿） |
| D41-IR-F02 | P3 | DESIGN §2.3 写会话删除后暂停点随之清除；删除会话后计划仍留在 `lcx-agent-debug`，占 64 个会话名额之一 | `D41Review` | `8a1eb25`（`forgetPausePlans`，`completeWorktreeCleanup` 对被删会话及其子会话调用；DESIGN §2.3） | FIXED（红：`pausePlan("session-1")` 仍有点；绿） |
| D41-IR-F03 | P3 | ACCEPTANCE `AC-D-02` 的自动化写"四种单步各自的 `unit`"，所引测试只按了 `tool`；DESIGN §2.9 要求的"删除发整表"没有测试 | `D41Review` | `14591be`（两项新测试；ACCEPTANCE 引用） | FIXED（文档与测试对齐） |

整合（实现负责人，2026-11-28）：四个提交拣选到 `feat/desktop-2.0-harness-views`，依次为 `55b130a`（F01）、`96a564a`（F02）、`baa7586`（F03）、`8256183`（报告）；拣选后 `ContextMenu.test.tsx`、`TimelineView.test.tsx`、`useSessionMaintenanceActions.test.ts` 共 55 / 55 通过。观察的处置：

| ID | 处置 |
|---|---|
| D41-IR-O01 | 记录（P3，只有措辞）：触发——再改 §2.3 的不一致提示时，把保存表里有、已关掉而运行表里仍开着的点另说为"本机已关、这次运行仍开着" |
| D41-IR-O02 | 已修文档：DESIGN §2.3 改为按运行经过的顺序平铺（工具失败、权限被拒、工作流转换不属于"之前 / 之后"任何一组），与实现一致 |
| D41-IR-O03 | 记录：Core 增加新的原因种类时按 §2.4 原样显示 |
| D41-IR-O04 | 随 D4-2c（DESIGN §3.13） |
| D41-IR-O05 | 已修：`DESIGN_DECISIONS.md` 增加 `LC-D18`（与 D4-2 设计的 `LC-D19` 同一提交）；`docs/architecture.md` 的"Agent execution control"一节改写为时间线里的实际做法（不再是 Inspector 的 500 ms 轮询控件） |
| D41-IR-O06 | 审核者已在 `96a564a` 改正 DESIGN |
| D41-IR-O07、O08 | 记录，不属本区间 |

#### D4-2a（2026-11-28）

D4-2a（`fd92821`、`71b919b`、`e30c4e7`）：**PASSED WITH FIXES**，审核者 `D42aReview`（运行模型 `local-anthropic/combo/claude-opus-5-5`，未参与 D4-2a 实现），报告 [reviews/d4-2a/REVIEW.md](reviews/d4-2a/REVIEW.md)。工作树 `wt/desktop-2.0-review-d4-2a`，分支 `review/desktop-2.0-d4-2a`，起始 `e30c4e7`。终点 Vitest 149 文件 / 1118 项、Go build / vet / test 与 `-race`（`internal/backend`）通过、Playwright 全量 232 通过；没有运行打包应用。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 `review/desktop-2.0-d4-2a`） | 状态 |
|---|---|---|---|---|---|
| D42a-IR-F01 | P2 | 停止 → 分离后提示写"程序已结束"：Core 对终止与分离都报清理值 `disconnect` | `D42aReview` | `7a22596`（`cleanupText` 按所选区分） | FIXED（红 / 绿：`DebugSessions.test.tsx`） |
| D42a-IR-F02 | P1 | 适配器崩溃的会话被 Core 随即关闭并不再列出，视图里会话直接消失，不写"已断开"与原因（`AC-D-10`） | `D42aReview` | `46c9ef4`（依 `debug.session.lost` 保留只读行；DESIGN §3.8） | FIXED（红 / 绿） |
| D42a-IR-F03 | P1 | 切换宿主后，旧宿主的启动结果选中其会话、停止结果的提示出现在新宿主下 | `D42aReview` | `53b19f2`（`act` 的 `current()` 护住选择与提示） | FIXED（红 / 绿） |
| D42a-IR-F04 | P1 | 切换宿主的那一次渲染把新检出的断点发给旧宿主的会话并改写其"已发送"记录 | `D42aReview` | `408a9f7`（状态带所属宿主） | FIXED（红 / 绿） |
| D42a-IR-F05 | P1 | 重新打开项目（含同一文件夹、设置页"重新打开"）后仍显示旧引擎的授权与会话及可用控制 | `D42aReview` | `6fa94f1`（`useProgramDebug({ opened })`） | FIXED（红 / 绿） |
| D42a-IR-F06 | P2 | 变量只读第一页（Core 每次 ≤ 100），第 101 个起读不到且无提示 | `D42aReview` | `bb94bb7`（"加载更多变量"，`rdMoreVariables`） | FIXED（红 / 绿：`DebugInspection.test.tsx`） |
| D42a-IR-F07 | P2 | 程序继续后才回来的停住读取被当作当前（不冻结） | `D42aReview` | `2409fab` | FIXED（红 / 绿） |
| D42a-IR-F08 | P2 | 用户操作遇过期引用时静默重读，不写"程序已继续，请重新读取" | `D42aReview` | `06c9a3d` | FIXED（红 / 绿） |
| D42a-IR-F09 | P3 | 超过 4096 字符的参数行被记住后读回为空（表单接受 16384） | `D42aReview` | `91d5841`（`MAX_PROGRAM` / `MAX_ARGS`） | FIXED（红 / 绿：`launch-memory.test.ts`） |
| D42a-IR-F10 | P3 | DESIGN §3.1 / 注释把 Core 的会话上限写成每个对话；Core 按整个项目计数 | `D42aReview` | `09ab4cb`（DESIGN §3.1、§3.4，`debug-model.ts` 注释） | FIXED（文档） |

验证测试（无行为变化）：`bb5b856` `lib/debug-discovery.test.ts` 钉住"每次打开项目前把开关交给 Go"。

| ID | 处置 |
|---|---|
| D42a-IR-O01 | 记录（P3）：DESIGN §3.4"按检出与调试器记住"，实现每检出一条；由实现者在 D4-2b 前定 |
| D42a-IR-O02 | 随 D4-2b：异常过滤器的保存与发送（§3.9） |
| D42a-IR-O03 | 记录：`-race` 通过但无并发专测，锁的正确性来自读代码 |
| D42a-IR-O04 | 与设计一致：`cleanup_failed` 不发控制 |

#### D4-2b（2026-11-28）

D4-2b（`4cbce3e`，父 `af7ed91`）：**PASSED WITH FIXES**，审核者 `D42bReview`（运行模型 `local-anthropic/combo/claude-opus-5-5`，未参与 D4-2b 实现），报告 [reviews/d4-2b/REVIEW.md](reviews/d4-2b/REVIEW.md)。工作树 `wt/desktop-2.0-review-d4-2b`，分支 `review/desktop-2.0-d4-2b`，起始 `4cbce3e`。终点 `tsc` 通过、Vitest 151 文件 / 1129 项通过、Playwright 必跑三份 34 通过、全量 238 通过；D4-2b 无 Go 改动；没有运行打包应用、真实 `lldb-dap` 与 VoiceOver。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 `review/desktop-2.0-d4-2b`） | 状态 |
|---|---|---|---|---|---|
| D42b-IR-F01 | P2 | 停止对话框打开后其会话自己结束（或换主人、换选中）：对话框消失但"已询问"仍为真，下一个被选中的你控制的会话出现时自己弹出，"终止程序"会结束没人要求停止的程序 | `D42bReview` | `25f16dc`（`useIdeDebug` 记下所问会话的 `id:epoch`，不再适用时清零） | FIXED（红 / 绿：`IdeDebug.test.tsx`） |

| ID | 处置 |
|---|---|
| D42b-IR-O01 | 记录（P3）：Core 允许声明 32 个过滤器、一次请求至多 16 个；"断点"分区不限制勾选数。现有适配器都少于 16 个，目前不可达 |
| D42b-IR-O02 | 记录：过滤器勾选显示本机记住的值，接管来的会话可能未收到；Core 无读取接口，留给设计 |
| D42b-IR-O03 | 记录：Agent 控制的会话在编辑器里没有当前行（D4-2a 起不读其调用栈）；随 D4-2c §3.13 确认 |
| D42b-IR-O04 | 记录：夹具 `app.go` 无文本，"选中帧用选中色"未在浏览器里看到 |

#### D4-2c（2026-11-28）

D4-2c（`ac43306..2d87b36`：`886e5ca`、`75ca4cf`、`2d87b36`）：**PASSED WITH FIXES**，审核者 `D42cReview`（运行模型 `local-anthropic/combo/claude-opus-5-5`，未参与 D4-2c 实现），报告 [reviews/d4-2c/REVIEW.md](reviews/d4-2c/REVIEW.md)。工作树 `wt/desktop-2.0-review-d4-2c`，分支 `review/desktop-2.0-d4-2c`，起始 `2d87b36`。终点 `tsc` 通过、Vitest 153 文件 / 1151 项通过、Playwright 必跑四份 52 通过、全量 245 通过；D4-2c 无 Go 改动；没有运行打包应用、真实 `lldb-dap` 与 VoiceOver。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 `review/desktop-2.0-d4-2c`） | 状态 |
|---|---|---|---|---|---|
| D42c-IR-F01 | P2 | "运行代码"求值的答复回来前换了会话或换了帧：发问那次渲染的 `openFrame` 用此刻会话的控制读旧会话的帧号并写进新会话的视图，或把选中帧拉回发问的那一帧；`stale` 答复会重读此刻显示的另一个会话 | `D42cReview` | `7e5de9d`（`useDebugConsole` 以引用取此刻的会话与检视，只在同一会话、同一停顿时重读此刻选中的帧；`stale` 只重读所问会话） | FIXED（红 / 绿：`useDebugConsole.test.ts` 3 项） |
| D42c-IR-F02 | P3 | 从 Agents 按 `⇧⌘Y` 打开 IDE 的面板后再关闭：焦点被还给 Agents 里已 `inert` 的元素，键盘落到 `<body>` | `D42cReview` | `0f04d87`（`usePanelDock` 跨工作区打开时，在目标工作区到前台后的布局副作用里记下焦点） | FIXED（红 / 绿：`usePanelDock.test.ts`、`run-debug.spec.ts`） |
| D42c-IR-F03 | P3（测试） | 控制台图版用例在 `⇧⌘Y` 后不等焦点就打字，偶发失败（13 次 1 次） | `D42cReview` | `c7fd20e`（打字前等输入框获得焦点） | FIXED（红 / 绿：延迟动画帧的临时用例） |

| ID | 处置 |
|---|---|
| D42c-IR-O01 | 记录（P3）：滚动跟随的 `atEnd` 不分会话，换会话后可能不在末尾 |
| D42c-IR-O02 | 记录（P3）：历史与"运行代码"开关不随 16 个会话的上限淘汰 |
| D42c-IR-O03 | 记录（P3）：窗口级"一次一个"，另一会话在等时 `Enter` 无提示 |
| D42c-IR-O04 | 与设计一致：中文输入超过 1024 字节时 Core 以 `denied` 拒绝 |
| D42c-IR-O05 | 记录：IntelliJ 路径的 `debug.stopped` 没有原因，控制台写空；`lost` 原因为 Core 英文原文 |
| D42c-IR-O06 | 记录（P3）：面板 Tab 行无方向键与游走 `tabIndex`，随 VoiceOver 验收 |
| D42c-IR-O07 | 文档措辞：交互规范 §7.3 把 `⇧⌘Y` 写在"IDE 在前时"，实现对 Agents 的终端也生效（与 DESIGN §3.12 一致） |
| D42c-IR-O08 | 读代码：IDE 首次由 `⇧⌘Y` 带到前台、配置尚在读取时，控制台没有可聚焦的输入，配置到达后不补聚焦 |

#### D4-2 打包验收的修复与探针（2026-11-28）

D4-2 打包验收（`5767d03..378d5ea`：`4deff80`、`d1d572d`、`285f873`、`cf7eb38`、`ce305c1`、`378d5ea`，`M4-L12`–`L16` 与探针 `m4-d2`）：**PASSED WITH FIXES**，审核者 `D42PReview`（运行模型 `local-anthropic/combo/claude-opus-5-5`，未参与 D4-2 实现与打包验收），报告 [reviews/d4-2-packaged/REVIEW.md](reviews/d4-2-packaged/REVIEW.md)。工作树 `wt/desktop-2.0-review-d4-2-packaged`，分支 `review/desktop-2.0-d4-2-packaged`，起始 `378d5ea`。终点 `tsc` 通过、Vitest 154 文件 / 1163 项通过、`run-debug.spec.ts` 22 / 22；没有重跑打包应用（通知中心全屏窗口仍覆盖屏幕）、真实 `lldb-dap` 与 VoiceOver。

| ID | 严重度 | 问题 | 负责人 | 修复（审核分支 `review/desktop-2.0-d4-2-packaged`） | 状态 |
|---|---|---|---|---|---|
| D42P-IR-F01 | P2 | 宿主（Agent 面板的对话）换走再换回后，`useProgramDebug` 忘掉"授权之前启动"（`M4-L12`）与"本窗口已配置"（`M4-L14`）：Core 仍拒绝代码的会话又可开"运行代码"，在运行的 lldb 会话回到"配置中"、暂停不可用 | `D42PReview` | `f87cb7a`（两个集合按 `debugId` 保留，不随宿主清空） | FIXED（红 / 绿：`DebugSessions.test.tsx`） |
| D42P-IR-F02 | P3（探针） | 运行结束时仍被 `[hold]` 留住的假模型答复不随 `close()` 结束：runner 写完报告后再活至多 120 s，并在报告之后写日志 | `D42PReview` | `f266c2f`（`close()` 以 `closed` 结束所有留住并关闭连接） | FIXED（红 / 绿：临时复现脚本，退出码 124 → 228 ms 退出） |
| D42P-IR-F03 | P3（证据） | ACCEPTANCE §5.2 `AC-D-05` 说运行 `09-04-36Z-m4-d2` 里你自己的会话没有"Hand Back to Agent"，该运行早于 `M4-L16`，其快照 `04-d2-paused` 上有该按钮 | `D42PReview` | `cede43c`（改写该行，写明修复后的证据只有 Vitest 与图版） | FIXED |

| ID | 处置 |
|---|---|
| D42P-IR-O01 | 记录（P3）：放宽授权前的读取与 Core 应用授权之间启动的会话、或本窗口从未在授权为关时读到的会话不被记；Core 拒绝一次后补记。精确判断需要 Core 在快照里给出会话权限 |
| D42P-IR-O02 | 记录（P3，读代码）：`ProgramDebugState` 先读授权再列会话，非原子，极窄窗口里可能把放宽后启动的会话误记为"之前" |
| D42P-IR-O03 | 记录（P3）：runner 收尾只停 `host` 动作见过的子孙；README 的说法比代码宽 |
| D42P-IR-O04 | 文案：中文 `rdGrantBody` 用直引号 |
| D42P-IR-O05 | 记录（P3，范围外）：已有的 `rdCleanupKilled`"程序随之结束"同样无从确认 |
| D42P-IR-O06 | 设计缺口：接管一个 Agent 尚未配置的会话后人没有"配置"操作；Agent 配置过的 lldb 会话仍显示"配置中"（`CORE-REQ-15`） |
| D42P-IR-O07 | 记录：授权卡未写"授权须在运行开始前给出"（DESIGN §3.3 已写） |
| D42P-IR-O08 | 记录：`AC-D-04` 的 Agent 被拒与 `M4-L13` 的 7 次计数证据只在本机 `/tmp`；本审核核对计数属实 |

## 旧 Harness 集成分支

独立只读审计的发现记录在 [harness-integration/AUDIT.md](harness-integration/AUDIT.md)。该审计是只读的（分支不在本任务的修改授权范围内），其发现的修复随整合进行，届时在此登记。

| ID | 严重度 | 问题 | 负责人 | 修复 | 状态 |
|---|---|---|---|---|---|
| HB-08 | P3 | HB-01 的回归测试在程序运行中分离，8 次失败 2 次；同时 `ProgramDebugControlWait` 按请求而不是按 Core 实际的清理方式报告停止原因，Core 杀掉适配器时仍报"已分离"。之后发现停在断点时分离也会失败：分离后的程序收到 SIGHUP 而结束。程序调试面板目前未挂载，界面没有用户可见影响 | 实现负责人（发现者） | `9438a02`：原因取自 Core 的清理方式（`stopReason`）。`8e90ada`：停在断点时分离，被调试程序忽略 SIGHUP（红 3 / 3、绿 10 / 10 与并行负载下 20 / 20）。SIGHUP 的来源未核实，记为 Core / 适配器依赖（工作区 `TODO.md` `DEBUG-DETACH-001`）。证据见 [harness-integration/INTEGRATION.md](harness-integration/INTEGRATION.md) §4"HB-08"、§5 | **VERIFIED**（2026-11-28，I3-E1 同一审核者）：两条停止路径都把调用方的选择原样传给 Core；`stopReason` 与 Core `debugger/control.go` 的清理值一致；绿 5 / 5（未跳过），把 `DebugDisconnect` 临时改为 `true` 后红 3 / 3。去掉 SIGHUP 忽略后 6 / 10 失败且都报 `detached`：只掩盖 Core / 适配器行为，不掩盖 Desktop 缺陷 |
| HB08-IR-O01 | P2（Core 依赖） | 被调试程序不忽略 SIGHUP 时，报告"已分离"的停止之后程序常常随之结束；`bridge.ts` 注释"the program left running"说得过满 | 实现负责人 | 注释改为"Core 只请求适配器不结束程序，lldb-dap 下程序仍可能结束（DEBUG-DETACH-001）"；行为修复属 Core / 适配器 `DEBUG-DETACH-001` | 注释已改；行为 DEFERRED 至 Core |
| HB08-IR-O02 | P3（Core 依赖） | 会话已关闭时按停止，Core 返回清理值 `kill`（`control.go` 232–236），界面会写"已杀死"，实际什么都没杀 | — | 需要 Core 给出区分的清理值；程序调试面板重新安置（模块 4）时，已关闭的会话不再提供停止按钮 | DEFERRED（Core）；面板侧随模块 4 处理 |

## DT 路线（2026-12-01）

### 初稿调查登记

只读的路线设计调查中发现；本轮不改生产代码，设计已随 `DT-DR-04` 修订定稿，代码修复随 `DT-01b` 进行。

| ID | 严重度 | 问题 | 负责人 | 设计修订 / 计划修复 | 当前状态 |
|---|---|---|---|---|---|
| `DT01-F01` | P3 | `frontend/src/lib/native-menu.test.ts:10` 用手抄的 11 项菜单命令清单（不含 `reset-layout`）断言映射与"原生键位双向一致"；`menu.go` 与 `lib/native-menu.ts` 实际有 12 项。菜单新增或遗漏一项时该测试不会发现 | 设计负责人 / Track A 实施者 | 经 `DT-DR-04` 修订：`DT-01b` 使用完整 `native-menu.json` schema，分开校验完整 12 项菜单集合与带快捷键 11 项子集（不给 `reset-layout` 强加快捷键），并保留独立行为测试（[WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) §2、§7） | **`DESIGN_RESOLVED` + `IMPLEMENTATION_PENDING`**（未修改生产代码，不计为已修复） |

### DT Roadmap 独立设计审核（Gemini Neon，2026-12-01，`9a2ad98`）及集中定稿处置

独立审核对象：`docs/desktop-2.0-dt-roadmap` @ `48a60a2`（tree `3345de40`）；审核者：Gemini Neon（未参与原方案撰写）；裁决：**`PASS_WITH_REVISIONS`**（0 P0 / 5 P1 / 8 P2 / 3 P3，共 16 项）；报告见 [reviews/neon-dt-roadmap/DT_ROADMAP_INDEPENDENT_REVIEW.md](reviews/neon-dt-roadmap/DT_ROADMAP_INDEPENDENT_REVIEW.md) 与 [DT_FINDING_DISPOSITION.md](DT_FINDING_DISPOSITION.md)。总体规划者接受全部 16 项 Finding 及 Q1–Q5 终局裁决，已在 `review/desktop-2.0-dt-roadmap-neon` 后继文档提交中完成全部设计修订。

> **状态纪律**：本表严格区分 `DESIGN_RESOLVED`（设计修订完成）、`IMPLEMENTATION_PENDING`（生产代码尚未实施）、`BLOCKED_BY_CORE`（等待 Core 正式契约/验收）、`DEFERRED`（明确推迟或独立治理）。**严禁将设计修订宣称为生产代码缺陷已修复。**

| ID | 严重度 | 问题摘要 | 归属 | 处置状态（2026-12-01 定稿） | 跟踪与闭环位置 |
|---|---|---|---|---|---|
| `DT-DR-01` | P1 | 误将 `Health.usedBytes/hardBytes`（工作区 Go 内存，零生产调用者）作 Session Token 上下文 % | Track B / Core HP-P3 | **`DESIGN_RESOLVED` + `IMPLEMENTATION_PENDING` + `BLOCKED_BY_CORE`**（真实窗口投影待 `CORE-REQ-16a`） | `COGNITIVE_WORKSPACE_DESIGN.md`、`CORE_REQUIREMENTS_REGISTER.md`、`DT-02a/b` |
| `DT-DR-02` | P2 | `HubSpend` 无美元字段且 `costKnown` 恒 `false`，原案编造 `花费 ≈$0.14` | Track B | **`DESIGN_RESOLVED` + `IMPLEMENTATION_PENDING`** | `COGNITIVE_WORKSPACE_DESIGN.md`、`DT-02a` |
| `DT-DR-03` | P1 | `GitDiff` 仅截断补丁不可伪造双侧 Monaco Diff；`monaco.editor.colorize` 击穿 Agents C3 | Track A / Core HP-P3 | **`DESIGN_RESOLVED` + `IMPLEMENTATION_PENDING` + `BLOCKED_BY_CORE`**（全文件 Monaco Diff 待 `CORE-REQ-18`） | `IDE_COMPONENT_REUSE_PLAN.md`、`DT-03b(Shiki)` |
| `DT-DR-04` | P2 | 原生菜单 12 项与带快捷键 11 项混淆；`native-menu.json` 缺字段且测试有自证循环 | Track A | **`DESIGN_RESOLVED` + `IMPLEMENTATION_PENDING`** | `WORKBENCH_EXTENSION_DESIGN.md`、`DT-01b` |
| `DT-DR-05` | P1 | Core 历史状态过时且 `DT-04` 联调错误绑定正式发版 | DT-00 / Core HP-P1C 独审 | **`DESIGN_RESOLVED` + `BLOCKED_BY_CORE`**（等 Core `a407069`/`dd0dbc8` 独立验收 PASS 精确 Commit） | `DESKTOP_EXECUTION_ROADMAP.md`、`HOST_MIGRATION_DEPENDENCY_MATRIX.md` |
| `DT-DR-06` | P2 | 表 B 15/16 分支共 48 SHA 被本台账引用且 0/16 在 `origin`、4 脏工作树 | 独立治理任务（Q3） | **`DESIGN_RESOLVED` + `DEFERRED`**（独立治理，须过 4 步归档守卫与 Owner 批复，不阻塞产品开发） | `DESKTOP_DECISION_REGISTER.md` §4–§5 |
| `DT-NEON-F01` | P1 | D4-1 `withRunDebug` 注入 `config.debug` 与 HP-P1C C2 排除 `Debug` 冲突 | Host 迁移（`DT-04c`）/ Core HP-P4 | **`DESIGN_RESOLVED` + `IMPLEMENTATION_PENDING` + `BLOCKED_BY_CORE`**（完全迁移待 HP-P4 `agent_debug`） | `HOST_MIGRATION_DEPENDENCY_MATRIX.md` §4 规则 2a |
| `DT-NEON-F02` | P1 | 直接挂载 `EditingPanel` 带入无确认 `releaseWriteLease`、4096 框、已删 `.pd-*` 与丢事件缺陷 | Track B | **`DESIGN_RESOLVED` + `IMPLEMENTATION_PENDING`**（已否决挂载，改为只读租约徽标） | `COGNITIVE_WORKSPACE_DESIGN.md`、`DT-02c` |
| `DT-NEON-F03` | P2 | 40px 独立监控条重复 `ThreadIntro`/`ThreadProgress`/Focus Pulse、漏 IDE 窄面板、风险抢占 `StartHubEvents` | Track B | **`DESIGN_RESOLVED` + `IMPLEMENTATION_PENDING`** | `COGNITIVE_WORKSPACE_DESIGN.md`、`DT-02a` |
| `DT-NEON-F04` | P2 | `ResolveThread` 实属 HP-P3 而非 P1C；原 §3 四项分类不准确 | Host 迁移（`DT-04c`/`DT-05b`） | **`DESIGN_RESOLVED` + `BLOCKED_BY_CORE`**（随 HP-P1C / HP-P3 实施） | `HOST_MIGRATION_DEPENDENCY_MATRIX.md` §3、§5 |
| `DT-NEON-F05` | P2 | 忽略 `GetContextGraph` 已有 `experience`/反例投影；`session-phase.ts` 将 `unknown` 误入 `completed`/`idle`/`reviewReady` | Track B | **`DESIGN_RESOLVED` + `IMPLEMENTATION_PENDING`** | `COGNITIVE_WORKSPACE_DESIGN.md`、`HB-UNK-01`、`DT-02b` |
| `DT-NEON-F06` | P2 | DT-01 过度抽象（强拆命令执行/面板/设置/时间线）、`ContributionBoundary` 缺 `resetKeys`/异步出口、IDE 状态栏错绑 LSP 与无光标源 | Track A | **`DESIGN_RESOLVED` + `IMPLEMENTATION_PENDING` + `DEFERRED`**（Panels/Settings/Timeline 表推迟至 DT-06） | `WORKBENCH_EXTENSION_DESIGN.md`、`DT-01a/d/e` |
| `DT-NEON-F07` | P2 | 误引 Core 专属 `lc-testing`、全量测试与逐微切片独审成本过高 | Desktop 治理 | **`DESIGN_RESOLVED` + `IMPLEMENTATION_PENDING`**（D-L0～D-L4 已定稿，随首批实施落地） | `DESKTOP_EXECUTION_ROADMAP.md` §9、`DT_FIRST_IMPLEMENTATION_PLAN.md` |
| `DT-NEON-F08` | P3 | `ContextEvidencePanel` 刷新清屏、漏原始错误、无新鲜度、调试 CSS | Track B | **`DESIGN_RESOLVED` + `IMPLEMENTATION_PENDING`** | `COGNITIVE_WORKSPACE_DESIGN.md`、`DT-02b` |
| `DT-NEON-F09` | P3 | 插件平台缺过渡态、`instanceGeneration`、有界分页/取消与布局清理设计 | DT-06 / Core HP-P4 | **`DESIGN_RESOLVED` + `BLOCKED_BY_CORE` + `DEFERRED`**（等 HP-21 正式 schema） | `WORKBENCH_EXTENSION_DESIGN.md` §6 |
| `DT-NEON-F10` | P3 | `CORE-REQ-16` 过粗、缺双侧 Diff 需求、遗漏 2 处前端隐性 Core 耦合 | Core 需求 / `DT-04` | **`DESIGN_RESOLVED` + `BLOCKED_BY_CORE` + `IMPLEMENTATION_PENDING`**（`16a/b/c` 与 `18` 已向 Core 提请；前端耦合随 `DT-04` 消除） | `CORE_REQUIREMENTS_REGISTER.md` §2–§3 |

### DT 首批实施工作包独立审核（2026-12-02，`a3c5fc0..66283d4`）

审核者：`DtImplReview`（OMP `reviewer`，实际模型 `local-anthropic/combo/claude-opus-5-5:high`，未参与实现）；只读；裁决 **`PASS_WITH_FINDINGS`**（0 P0 / 0 P1 / 3 P2 / 3 P3）。审核者自跑 `tsc --noEmit` 与 16 个定向 Vitest 文件 150/150；未跑 Playwright 与 Go。本轮审核为只读，按本分支先例由实现者修复，修复须由未参与修复的另一方复核后才能记为 VERIFIED。

| ID | 严重度 | 问题 | 修复 | 红 / 绿证据 | 状态 |
|---|---|---|---|---|---|
| `DTI-R-01` | P2 | 新任务页没有会话，Inspector 上下文页仍以 `""` 调 `GetContextGraph`，显示 Core 的 "runtime events require a session" 红色错误 | `ContextInspector` 无会话时不读取、不渲染 | 新用例"reads nothing and shows nothing without a session"：在 `a35e011` 上红，`063c445` 上绿 | FIXED（`063c445`） |
| `DTI-R-02` | P2 | 工作树会话的 `edit.conflict` 路径相对于其工作树，却被标到项目检出的同名文件上 | `FilesPanel` 只记录工作于项目检出（`sessionRuntime(...).kind === "local"`）的会话的被拒写入 | "marks a file under a directory lease…" 增加工作树会话断言：红 → 绿 | FIXED（`063c445`） |
| `DTI-R-03` | P3 | 带引用的新线程在 `UpdateSessionUI` 失败时已在 Core 创建却不加入、不启动，再次发送会建第二个 | 标题写入失败时沿用 Core 的标题继续加入并启动 | 新用例"keeps and starts a new quoted thread when its title cannot be written"：红 → 绿 | FIXED（`063c445`） |
| `DTI-R-04` | P2 | Shiki 门禁 4（WKWebView，`v` 标志）记为"待验证"，却已删除 `syntax.ts` | 打包应用探针 `m3-shiki`：正则特性全部可用，10 个代码块深浅两主题全部着色、对比度 ≥ 4.5:1 | [runs/2026-12-01T23-32-11Z-m3-shiki](verification/runs/2026-12-01T23-32-11Z-m3-shiki/report.md)；`DT_FIRST_IMPLEMENTATION_PLAN.md` §4.1 | VERIFIED（附 `DTI-R-V2` 范围说明） |
| `DTI-R-05` | P3 | 同一线程的每次重读先清空检查与用量芯片，造成闪烁与换行 | 只在切换线程时清空 | 新用例"keeps the last signals while it re-reads the same thread…"：红 → 绿 | FIXED（`063c445`） |
| `DTI-R-06` | P3 | `RegionErrorBanner` 无人使用；Context、写入租约与 LSP 状态项直接显示 Core 原始错误文本（可能含路径） | 三处改用 `RegionErrorBanner` / 错误类别；原始文本只进 console；删除不再使用的原文文案 | ContextInspector、FilesPanel、新 `IdeStatusBar.test.tsx` 用例：红 → 绿 | FIXED（`063c445`） |

另：实现者在合并前的集成回归中发现并修复 `DT-L1`（P2）：`f1ba70e` 的 IDE 状态栏在每次切回 IDE 时重新挂载并读取 `GetLSPStatus`，违反"切换工作区不向 Core 读取"（`ide-agent-panel` / `workspace-modes` Playwright 失败）。`a35e011` 改为首次进入 IDE 后常驻、在 Agents 中隐藏，隐藏期间不读取、错过 `lsp.*` 事件时再显示才读取；两份 spec 转绿，`IdeStatusBar.test.tsx` 覆盖读取规则。非独立审核发现。

**修复复核**（2026-12-02，`DtImplReview` 复核 `66283d4..063c445`，未参与修复）：`DT-L1`、`DTI-R-01`–`06` 全部 VERIFIED；复核者自跑 `tsc --noEmit` 与 54 个定向 Vitest 文件 375/375，并在 `a35e011` 导出副本上叠加新测试独立复现 8 例红。新发现均为文档准确性问题（只读复核，由实现者修文档）：

| ID | 严重度 | 问题 | 修复 | 状态 |
|---|---|---|---|---|
| `DTI-R-V1` | P2 | 计划头部称"受影响场景"已在打包应用中验证，实际 `m3-tether`/`m3-panel`/`m3-editor`/`m2-a5` 因无辅助功能权限在第一个真实输入处中止 | 头部与 §7 改为只认 Shiki 门禁 4 与冒烟；四个运行以 `-blocked` 存入 `verification/runs/` 并登记 | VERIFIED（`DtDocVerify`） |
| `DTI-R-V2` | P3 | §4.1 门禁 4 删去了"`v` 标志需 macOS 14+、否则纯文本"的说明；证据只覆盖 macOS 27.0.1、5/25 门语法 | 补回范围与降级说明 | VERIFIED（`DtDocVerify`） |
| `DTI-R-V3` | P3 | 证据说明漏写本地 Core 构建（`go.mod` 临时改写）；`verification/runs/README.md` 未登记本分支的运行 | 补写构建来源；README 登记全部运行（含阻断） | VERIFIED（`DtDocVerify`） |

**文档修复复核**（2026-12-02，`DtDocVerify`，OMP `reviewer`，实际模型 `local-anthropic/combo/claude-opus-5-5:high`，未参与修复）：`DTI-R-V1`–`V3` VERIFIED（逐项对照 `verification/runs/` 报告、`build/darwin/Info.plist` 与 `highlight.ts`）。新发现 3 项 P3 措辞问题，由实现者修文档：

| ID | 严重度 | 问题 | 修复 | 状态 |
|---|---|---|---|---|
| `DTI-R-V2a` | P3 | 内置语法写成 26 门，`highlight.ts` `GRAMMARS` 实为 25 门（C++、Ruby 已排除） | 改为 25、5/25 | VERIFIED（`DtDocVerify`，`d35b588`） |
| `DTI-R-V2b` | P3 | "macOS 13 及更早全部纯文本"过度：Safari 17（WebKit 17）也提供给 macOS 12–13 | 改为"WebKit 低于 17 时（10.13–11 全部；12–13 未装 Safari 17+ 时）"；`highlight.ts` 注释同改 | VERIFIED（`DtDocVerify`，`d35b588`） |
| `DTI-R-V2c` | P3 | 计划头部标 `AUTOMATED_TESTS_PASS` / `PACKAGED_APP_VERIFIED`，与 README §0.2 定义冲突（Playwright 9 例既有失败、4 个打包场景阻断） | 头部改为 `PARTIAL` 并写明覆盖部分 | VERIFIED（`DtDocVerify`，`d35b588`） |

复核时补证：Vitest 在 `d35b588` 上重跑 167 文件 1276 例全部通过（相对 `063c445` 只改了一处注释）。至此 DT 首批实施工作包的审核发现全部 VERIFIED。

### DT-07 Batch 1 产品精修（2026-12-02，`2606d56..a357cd6`）

发现者：Carbon Max 产品体验审核（只读，`2606d56`，[reviews/carbon-product/PRODUCT_FINDINGS.md](reviews/carbon-product/PRODUCT_FINDINGS.md)）。实现者：Opus 单会话。只读审核者的 Finding 由实现者修复，关闭须由未参与修复的第三方复核；**以下全部为实现者自验，尚无独立复核**。证据：[DT07_BATCH1_IMPLEMENTATION_RECORD.md](DT07_BATCH1_IMPLEMENTATION_RECORD.md)。

| ID | 严重度 | 问题 | 修复 | 红 / 绿（父提交 → 本提交，叠加该提交的测试文件） | 状态 |
|---|---|---|---|---|---|
| `CP-F03` | P1 | `⌘L` 摘录未按会话隔离；工作树匹配依赖显示名 | `e489578` | 17 失败 / 28 → 28 / 28 | FIXED（待独立复核） |
| `CP-F01` + `INN-06` | P1 | 回复与"最终结果"整段重复；多轮回放旧 `session.final` | `63072c2` | 测试文件在父提交无法加载（模块级红）→ 7 / 7 | FIXED（待独立复核；需行为对照） |
| `CP-F02` | P1 | 手写 Markdown 压扁表格、有序列表、长围栏 | `6f1a601` | 6 失败 / 18 → 18 / 18 | FIXED（待独立复核） |
| `CP-F06` / `CP-F07` | P2 | 双 `Composer` 的 `window` 快捷键冲突；跟进框占位误导 | `0f6588c` | 8 失败 / 75 → 75 / 75 | FIXED（待独立复核） |
| `CP-F04` | P1 | 交付清单挤占 Diff；"还原"实红 | `806b3f1` | 1 失败 / 17 → 17 / 17；Playwright 1440×900 Diff 286 → 577px | FIXED（待独立复核） |
| `CP-F11` | P2 | 代码块无行号 / 折叠 / 本地化复制；13px 正文；窄窗隐藏复制 | `faa8a6e` | 2 失败 / 3 → 3 / 3 | FIXED（待独立复核） |
| `CP-F10` | P2 | 10 例 Playwright 选择器假红 | `a357cd6` | 全量 Playwright 249 / 259 → 260 / 260 | FIXED（待独立复核） |
| `CP-F05` | P1 | IDE 编辑器无磁盘态 LSP 诊断 | 未改代码 | 准入核实：宿主诊断读取会启动语言服务器、结果无 revision（记录 §3） | **BLOCKED_BY_CORE**（`CORE-REQ-19`） |

集成回归（`a357cd6`，实现者）：`tsc --noEmit` 通过；Vitest 172 文件 / 1312 例通过；`vite build` 通过；Playwright 全量 260 / 260；Go `vet`/`build`/`test`（本地 Core `6180347`）通过；打包探针 `smoke` 5/5、`m3-shiki` 5/5、新 `dt07-thread` 2/2。需要辅助功能权限的四个场景仍为 MANUAL_UAT_REQUIRED（本轮未重试）。

### DT-07 Batch 2 产品精修（2026-12-02，`a84f858..b9c4eb1`）

发现者：Carbon Max（同上）。实现者：Opus 单会话。**以下全部为实现者自验，尚无独立复核**。证据：[DT07_BATCH2_IMPLEMENTATION_RECORD.md](DT07_BATCH2_IMPLEMENTATION_RECORD.md)。单一提交 `b9c4eb1`；红 / 绿为把本批 17 个测试文件叠加到父提交 `a84f858` 运行。

| ID | 严重度 | 问题 | 红（父提交） | 状态 |
|---|---|---|---|---|
| `CP-F08` + `INN-01` | P2 | 认知反例不透出到主区；来源不可跳；说明冗长 | `context-inspector` 4/9 失败、`ThreadSignals` 2/12、`ContextInspector` 模块级 | FIXED（部分：②③ DEFERRED；待独立复核） |
| `CP-F09` + `INN-02` | P2 | 缺 Open in IDE、批量暂存；搜索清不掉；未跟踪 Diff 空态 | `useIdeNavigate`、`diff-selection` 模块级；`ScmView` 3/3、`SearchView` 2/4、`SelectionQuotes` 1/4、`FilesPanel` 3/11 | FIXED（待独立复核） |
| `INN-04` | P2 | Diff 行号写意见、词级标记 | `ReviewDiffViewer` 2/5、`diff` 2/6 | FIXED（待独立复核） |
| `INN-05` | P2 | 子 Agent 快跳 | `ThreadProgress` 3/3 | FIXED（待独立复核） |
| `CP-F12` | P3 | 重复状态词、排序、英文 ARIA、错误原文 | `HomeSections` 2/4、`sessions-model` 1/22 | FIXED（①③④⑤；② DEFERRED；待独立复核） |
| `CP-F01` 加固 | P1 | 最终结果卡比对范围过宽 | `ThreadOutcome.transcript` 2/5 | FIXED（待独立复核） |
| `M2-L19` | P3 | 验收矩阵未计入 `AC-I-32`–`47` | 文档 | FIXED（待独立复核） |

集成回归（实现者）：`tsc` 通过；Vitest 177 文件 / 1351 例通过；Playwright 全量 259 / 260，唯一失败是本批 Search `Escape` 引入的真实回归，修正后该 spec 16 / 16（未再跑全量）；Go `vet`/`build`/`test`（本地 Core `6180347`）通过；打包探针 `dt07-thread` 4 / 4（`b9c4eb1`）。`M2-L04`/`M2-L12` 本环境无辅助功能权限，未复现，仍 OPEN。

### DT-04 Host 迁移至 HB-S08 消费者证据（2026-12-02，`f50e948..` 当前候选，Core `9ccc2007`）

实现者：Opus（单会话）。**以下全部为实现者自验，尚无独立审核**；HB-S08 的接受与 HP-P2 准入不由 Desktop 自签。证据：[host-integration/DT04_IMPLEMENTATION_RECORD.md](host-integration/DT04_IMPLEMENTATION_RECORD.md) §4.14–§4.19，工作区 `bench/evidence/desktop-hb-s08-dt04-9ccc200-20261202/`。

| 范围 | 提交 | 红 / 绿 | 状态 |
|---|---|---|---|
| StopOutcome、Delete 经 `session.delete`、CR-13 审核修复 | `f50e948` | `logs/35`、`36`（1ef291d 证据目录） | 待独立审核 |
| 会话行、展示补丁、启动意图（CR-01/02/09）、V12-01 | `244eef7` | `logs/10`、`11` | 待独立审核 |
| 应用游标、精确事件类型、线程 Stop | `9beb792` | `logs/12`、`13`、`14` | 待独立审核 |
| HB-S08 冻结场景、HP-P1C 消费者回归、回执对账 | `c3b7183` 及之后 | `logs/15`（回执对账变异红） | 待独立审核 |

