# 模块 4：调试 — 截图

Playwright（Chromium）对 `visual.html`（生产 App + `src/visual/app-stub.ts` 的内存 Core）。夹具：示例会话"Provider settings refactor"的子 Agent `reviewer` 停在第 2 步 `read_file` 的工具调用之前，原因是暂停点 `pp-review`；本机保存的计划里有该点（启用）与"交付之前"（未启用），与运行的表一致，所以不提示"应用到本次运行"。夹具数据，不是真实运行；真实 Core 的同一视图见打包应用验收（ACCEPTANCE.md）。

| 文件 | 尺寸 | 主题 | 内容 |
|---|---|---|---|
| `agent-debug-paused-1440-{light,dark}.png` | 1440 × 900 | 浅 / 深 | 时间线三栏，右栏 `reviewer` 详情：边界条"Stopped: Before a tool call · read_file · step 2"、原因"Pause point “Before a tool call · only read_file”"；一行按钮：继续（主按钮）、"Next boundary"与 `⌄` 的分体按钮；其下取消 / 重试、"下一轮开始时暂停"、暂停点（2） |
| `agent-debug-paused-1440-dark-zh.png` | 1440 × 900 | 深 | 同上，中文 |
| `agent-debug-paused-560-{light,dark}.png` | 560 × 900 | 浅 / 深 | 一栏：详情覆盖事件列表，边界条与分体按钮一行 |
| `agent-debug-step-menu-1440-{light,dark}.png` | 裁切 380 × 420 | 浅 / 深 | "Step to"菜单展开：Model reply / Tool end / Next request，每项下面完整写出停在哪里；菜单以分体按钮右缘为终点向左展开 |

重拍：在 `frontend/` 起 `npm run dev`，`visual-tests/timeline.spec.ts` 的"a paused agent's detail…"场景是同一组状态的断言。

## D4-2a 程序调试（Run and Debug）

夹具 `?debug=paused`（`src/visual/debug-fixture.ts`）：项目以"查找这台 Mac 上的调试器"打开，`lldb` 可用、`delve` / `debugpy` 不可用并带原因；Agent 面板里选中"Provider settings refactor"后，它的一个调试会话停在断点 `runtime.go:34`（D4-2b 起；之前是夹具文件里不存在的第 132 行），主人是你。夹具数据，只证明版式；启动、单步、停止在夹具里仍然失败，真实 `lldb-dap` 见打包验收。

| 文件 | 尺寸 | 主题 | 内容 |
|---|---|---|---|
| `d4-2a-paused-1440-{light,dark}.png` | 1440 × 900 | 浅 / 深 | 侧栏 Run and Debug：宿主"In Provider settings refactor"；状态"Paused · breakpoint"（圆点 + 文字）与"Controlled by you"；控制条五个图标与"Hand Back to Agent"；Variables 展开 Locals（悬停在 `path` 上）；Call Stack：`main` 带"Paused"，栈顶选中，项目外的 `runtime.goexit` 变灰 |
| `d4-2a-paused-1024-{light,dark}.png` | 1024 × 900 | 浅 / 深 | 同一状态在 1024 宽 |

D4-2b 起四张都已重拍：编辑器按停止打开 `runtime.go`，第 34 行底色与箭头，Tab 行右端是调试工具条，"Breakpoints"分区多了"Break on Exceptions"。重拍：`visual-tests/run-debug.spec.ts` 的"plate: paused at 1024"写出 1024 的两张（等编辑器显示当前行后才截图）；1440 的两张用同一夹具、相同步骤（IDE → ⇧⌘D → Agent 面板选"Provider settings refactor" → 等当前行 → 悬停 `path`）。D4-2c"Agent"小节起，由 spec 写出的 `d4-2a-paused-1024-*`、`d4-2b-paused-editor-1440-*`、`d4-2c-console-*` 已重拍，Run and Debug 底部多出"Agents"分区（夹具的 `reviewer` 停住）；手动步骤的 `d4-2a-paused-1440-*` 未重拍，仍是没有该分区的版本。

## D4-2b 编辑器断点栏、当前行、调试工具条

| 文件 | 尺寸 | 主题 | 内容 |
|---|---|---|---|
| `d4-2b-paused-editor-1440-{light,dark}.png` | 1440 × 900 | 浅 / 深 | 编辑器：`runtime.go` 停在第 34 行（整行警告色弱底 + 槽里箭头）；第 38 行在槽里点出的断点（实心红点，夹具的会话不是本窗口启动的，所以没有验证状态）；Tab 行右端工具条"Paused"、继续、三种单步、停止（红）。侧栏 Breakpoints 列出 `runtime.go:38`，"Break on Exceptions"列出 `lldb` 声明的 `cpp_throw` / `cpp_catch` |

重拍：`visual-tests/run-debug.spec.ts` 的"plate: paused in the editor at 1440"。

## D4-2c 调试控制台

同一夹具 `?debug=paused`。`EvaluateProgramDebug` 在夹具里按 Core 的只读规则回答（名字查夹具变量，其它拒绝），值是夹具的，不是真实程序。

| 文件 | 尺寸 | 主题 | 内容 |
|---|---|---|---|
| `d4-2c-console-1440-{light,dark}.png` | 1440 × 900 | 浅 / 深 | IDE 底部面板，Tab 行"Terminal \| Debug Console"选中后者，旁边"lldb · Paused"，右侧清除与关闭。首行说明程序输出不在这里；之后依次求值 `path`、`engine`（得到值）、`path + 1`（警告色：只读只能查变量名）、`missing`（警告色：所选帧里没有该变量），每行左侧时间。输入行聚焦（一圈焦点环），占位"Variable name"，右侧"Run code"不可用并写"Needs grant" |
| `d4-2c-console-560-dark.png` | 560 × 900 | 深 | 同样四次求值后把窗口收窄到 560：Agent 面板按窄布局收起，面板占满宽度，长值与说明折行，不横向滚动 |

重拍：`visual-tests/run-debug.spec.ts` 的"plate: the Debug Console at …"。控制台每行带时刻，所以图版的时钟固定在 `2026-11-28T10:00:00Z`（`page.clock.setFixedTime`，计时器照常走），按本机时区显示。

**已知限制（2026-11-28，3 次有效复现后停止，`LC-D20` 的节奏）**：编辑器右缘概览标尺上的一个 Monaco 自己画的标记（约 13 × 2 px，蓝色，LC 没有给任何装饰设 `overviewRuler`）晚于其它内容出现，时有时无。证据：同一代码连跑，`1440-light` 第 1 次有、第 2 次无；`settled()` 加"两次相隔 400 ms 读概览标尺画布一致"之后，`1440-{light,dark}` 第 3、4、5 次一致，`560-dark` 第 3、4 次无、第 5 次有（`x 547–560, y 433–435`）。原因：该标记在之后某一帧绘制，没有可等待的 DOM 状态，来源未定位。影响：只是图版上的这几个像素；没有断言依赖它，功能测试不受影响。重拍后这几个像素的差异不需要再追。

### "Agent"小节（§3.13）

| 文件 | 尺寸 | 主题 | 内容 |
|---|---|---|---|
| `d4-2c-agents-1440-{light,dark}.png` | 1440 × 900 | 浅 / 深 | "运行和调试"折起 Variables 与 Call Stack 后，最后的"Agents"分区（计数 1）：暂停图形 + "reviewer  in Provider settings refactor"，第二行"Before a tool call · read_file · step 2 · Reason: A pause point not set on this machine"（夹具的 Hub 视图；这台"机器"的本地存储里没有该暂停点，所以原因是"不是在这台机器上设的暂停点"） |

重拍：`visual-tests/run-debug.spec.ts` 的"plate: Run and Debug with an Agent held at a boundary at 1440 …"。
