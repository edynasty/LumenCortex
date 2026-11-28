# 模块 4：调试 — 设计

> 范围：LumenCortex 的两类调试——**Agent 执行调试**（Agent 的运行停在边界、单步、暂停点）与**程序调试**（DAP：程序、断点、调用栈、变量、求值）——在 Desktop 2.0 里放在哪里、长什么样、怎样与 Core 交互。
> 来源：旧 Harness 分支"运行时"页的 `AgentDebuggerControls` 与 `ProgramDebugPanel`（[../harness-integration/PLAN.md](../harness-integration/PLAN.md) §3），交互规格 [../LC_DESKTOP_DETAILED_INTERACTION_SPEC.md](../LC_DESKTOP_DETAILED_INTERACTION_SPEC.md) §13，Carbon `RC-NEW-02`"双栖调试器"（[../DESIGN_DECISIONS.md](../DESIGN_DECISIONS.md)）。验收条目 `AC-D-01`–`AC-D-10`（[../LC_DESKTOP_ACCEPTANCE_CRITERIA.md](../LC_DESKTOP_ACCEPTANCE_CRITERIA.md) §3.8）。
> 能力：Core `b21049c` 系（本地分支 `wt/core-req-02-host-file-read`）；钉住 `v0.1.4` 的发布构建没有这些绑定（`LC-D15`，O-1）。本分支不可发布。

## 0. Core 的事实（2026-11-28 核对，`b21049c` 系）

设计只建立在下列事实上；每条都在 Core 源码里核对过（路径相对 Core 仓库）。

**Agent 执行调试**

| 事实 | 来源 |
|---|---|
| 每次运行都有一个调试控制器（不需要开启，也没有授权开关）；运行结束时关闭，之后快照是 `inactive` | `runtime/agent.go:381`、`runtime/revoke.go:125-128`、`runtime/agent_debugger.go:36` |
| 快照：`runId`、`state`（`running` / `pause_requested` / `paused` / `closed`）、`revision`、`boundary`（事件、步骤、工具名、工具调用 ID、Agent、失败、被拒——只有元数据，没有参数与模型内容）、`breakpoints`、`reason` | `internal/agent/debug_control.go:13-46` |
| 动作：`pause`（任何未关闭状态，停在下一个安全边界）；`continue`、`step_agent`（下一个任意边界）、`step_model`（模型回复后或交付前）、`step_tool`（工具结束后或交付前）、`step_turn`（下一次模型请求前或交付前）只在 `paused` 时有效；`breakpoints` 整表替换；`cancel` 取消运行 | `debug_control.go:146-165`、`:248-262`；`agent_debugger.go:61-64` |
| 停下的原因 `reason`：`pause`、`step_*`，或命中的断点 **ID** | `debug_control.go:243-270` |
| 断点：`{id, event, enabled, once, tool, agent, conditions}`；事件 10 种；至多 64 个；条件只是元数据的精确匹配，不是表达式；**不持久**，属于一次运行，运行开始时从 `AgentOptions.Debug` 读入 | `debug_control.go:23-82`；`docs/agent-debugger.md:19` |
| **Agent Hub 的暂停 / 继续 / 单步就是这个控制器**：`hubDebug` 调 `ControlAgentDebug`，Hub 视图的 `revision` 就是调试快照的修订号；两边共用一个状态机与一个修订计数 | `runtime/hub_control.go:503-519`、`:559-575`、`:119-120` |
| 每次状态变化发 `debug.agent.state`；停下时记录暂停（`run_pauses`，重启后 Hub 显示 `interrupted(paused)`）并发 `agent.paused{reason, boundary, step, revision}`，继续时 `agent.resumed` | `runtime/agent.go:382-386`、`hub_control.go:742-775` |
| Desktop 的 `AgentConfig.debug`（`pauseOnStart`、`breakpoints`）随启动 / 继续送到 Core | Desktop `internal/backend/runtime.go:77`、`:446`；`frontend/src/types.ts:648` |

**程序调试（DAP）**

| 事实 | 来源 |
|---|---|
| 调试器配置归宿主：Desktop 只从环境变量 `LCX_DEBUG_CONFIG` 指向的文件读 `DebugOptions`（`discover` 探测 lldb / delve / debugpy / js-debug 预设）；没有时 Core 不建调试管理器，适配器列表为空。从访达打开的打包应用没有这个环境变量 | Desktop `internal/backend/dap_debugger.go:103-137`；Core `runtime/dap_debugger.go:23-31`、`:70-73`、`internal/debugger/presets.go:88-100` |
| 授权按会话、只在内存：允许调试 / 允许附加 / 允许求值（有副作用的求值与条件断点），默认全关；撤销任何一项关闭该会话的适配器 | Core `runtime/dap_debugger.go:33-39`、`:83-113`、`:147-149`、`:283-287`；`internal/debugger/manager.go:826-832` |
| 调试会话挂在一个对话会话下：工作目录是该会话的运行路径（工作树会话即工作树），程序必须在其中；用户启动的归用户（`human`），Agent 工具启动的归 Agent；接管 / 交还换主人并使旧主人的 `epoch` 过期 | `runtime/dap_debugger.go:122-124`、`:141`；`manager.go:277-289`、`:488`、`:783-806` |
| 状态：`starting` → `prepared`（等附加）/ `configuring` → `running` / `stopped` → `terminated` → `stopping` → `closed` / `cleanup_failed`；适配器意外退出为 `lost`（事件 `debug.session.lost`） | `manager.go:323-617`、`:1076-1090` |
| 断点按源文件、至多 128 个，只能发给**活着的**会话；Core 不保存、不在下次启动时重放 | `manager.go:809-838` |
| 停下的信息：原因、线程、栈顶至多 5 帧、异常；检视：线程 / 调用栈（20）/ 作用域 / 变量（100），字符串 8 KiB，超出标 `truncated`；旧停顿的引用标 `stale` | `internal/debugger/control.go:51-63`、`manager.go:639-666`、`:869-890`；`runtime/dap_view.go:49-69` |
| **被调试程序的输出不出 Core**：DAP `output` 事件只以 `debug.output{reason, threadId, exitCode}` 转出，正文被丢弃 | `manager.go:591-592` |
| 两个调试器都没有能力标志；有没有以数据为准（程序调试看适配器列表） | Desktop `version.go:34-49`；Core `runtime/dap_debugger.go:70-73` |

## 1. 两类调试放在哪里（`LC-D18`）

| | Agent 执行调试 | 程序调试 |
|---|---|---|
| 调试的对象 | Agent 的一次运行：模型请求、工具调用、子 Agent、交付 | 一个进程：源码行、线程、帧、变量 |
| 位置 | **会话 Tab 的时间线视图**，Agent 详情栏（[../module-2-agents/DESIGN.md](../module-2-agents/DESIGN.md) §14.7） | **IDE 的"运行和调试"视图** + 编辑器的断点槽与当前行 + 调试工具条 + 底部面板的"调试控制台" |
| 为什么 | Hub 的暂停 / 继续 / 单步就是 Agent 调试器本身（§0）。时间线已经有这三个动作；在别处再放一套，就是同一个控制器的两套按钮，彼此的修订号互相作废。暂停点与单步需要看着事件流下一步，事件就在旁边 | 断点、当前行、调用栈都指向源码，源码在编辑器里；VS Code 的布局是 Owner 熟悉的 |
| 双栖（`RC-NEW-02`） | "运行和调试"视图里的"Agent"小节列出本项目中**停在边界**的 Agent（会话标题 · 边界 · 原因），点击打开该会话的时间线；不在 IDE 里复制控制 | 时间线的 Agent 事实里写出该 Agent 拥有的程序调试会话数（已有）；点击进入 IDE 的"运行和调试" |

这修订 `LC-D17` 的最后一句（"调试器……不进时间线视图"）：**Agent 执行调试进入时间线**（它与 Hub 是一件事），**程序调试**仍然不进。

协议、状态与授权始终分开：Agent 调试没有授权开关（Core 没有），程序调试的三个授权只在程序调试的视图里出现；两者的状态词各用各的词表，不混用。

## 2. Agent 执行调试（切片 D4-1）

### 2.1 停住时：边界条

Agent 处于 `paused`（含重启后的 `interrupted(paused)` 不在此列——那时运行已不在，见 §2.6）时，Agent 详情的状态行与动作之间出现一条**边界条**：

```text
┌─────────────────────────────────────────────────────────────┐
│ ⏸ 停在 工具调用之前 · read_file · 第 3 步                   │
│   原因：暂停点"每次工具调用之前（read_file）"                │
│ [▶ 继续] [⤼ 下一个边界 | ⌄]                                   │
└─────────────────────────────────────────────────────────────┘
                         ┌ 单步到 ─────────────────────────────┐
                         │ ⤼ 模型回复之后                       │
                         │   停在模型回复之后；这一轮已经没有…   │
                         │ ⤼ 工具结束之后 …                     │
                         │ ⤼ 下一次请求之前 …                   │
                         └─────────────────────────────────────┘
```

- 第一行：边界的人话词（§2.4）· 工具名（有时）· 第 n 步；`boundary.failed` / `denied` 时追加"工具失败" / "权限被拒"的词。
- 第二行：原因（§2.4）。原因是断点 ID 时，用本会话保存的暂停点（§2.3）找出它的描述；找不到（例如子 Agent 由别处设置的）写"暂停点"。
- 按钮：继续，以及一个分体按钮——左半"下一个边界"（`unit: agent`，最常用的一步），右半 `⌄`（`aria-label`"单步到"、`aria-haspopup="menu"`）打开另外三种单步的菜单：模型回复之后（`model`）/ 工具结束之后（`tool`）/ 下一次请求之前（`turn`）。单步经 Hub 命令 `step`，与暂停 / 继续同一条路径：带视图的修订号；Core 回报修订过期时自动重读视图并写"命令已过期：Agent 状态已经变化，已重新读取，请再试一次。"（`AC-D-03`，沿用 A2-7 的语义），未记录结果时不重发。
- 为什么是菜单（2026-11-28 实现时修订，原设计为五个并排按钮）：详情栏 360 px 宽，五个按钮在 1440 也折成三行（实测边界条 122 px 高），而后三种单步一次运行里很少用。分体按钮后边界条一行（实测 90 px 高、按钮行 244 / 301 px）。菜单用 `ContextMenu` 的 `option-menu` 变体：每项下面一行完整写出它停在哪里（不截断）；菜单从分体按钮的左缘展开，右侧放不下时以它的右缘为终点向左展开；在按钮下方，下方放不下时（窗口最小高度 540）以按钮上缘为终点在上方展开，从不盖住按钮（`D41-IR-F01`）。
- "下一个边界"的 `title` 写"停在下一个任意边界"；菜单项的说明行写各自停在哪里（"停在模型回复之后；这一轮已经没有模型请求时停在交付之前"）。
- 状态为 `pause_requested` 时边界条写"正在暂停：Agent 会停在下一个边界"，按钮全部不可用。
- 外观：`--surface-card` 底、`--line` 1px 内描边、`--r-md` 圆角、内边距 10 / 12 / 10 / 14 px；左端 3px 的 `--warn` 竖条与暂停图标——"停住"既有颜色也有图标与词。出现时 `rise-in`（`--dur-fast` · `--ease-out`）。

原来动作行的"暂停 / 继续"保留（运行中只有"暂停"），停住时"继续"移入边界条，动作行只留取消与重试。

### 2.2 下一轮开始时暂停

动作行下方一个开关："下一轮开始时暂停"。打开后，Desktop 为这个会话启动的下一次运行带上 `debug.pauseOnStart`，运行在第一个边界停下；这次启动之后开关自动关上（一次性：它是"我要从头单步"的意图，不是一个常驻的设置）。运行中打开它不影响这次运行，说明写明"从下一轮起"。

### 2.3 暂停点

Agent 详情里一个可折叠小节"暂停点（n）"，有暂停点时默认展开。

| 部分 | 规格 |
|---|---|
| 列表 | 一行一个：启用复选框 · 描述（事件的人话 + "仅 `<工具>`"）· 删除（`×`，`aria-label`"删除暂停点 `<描述>`"）。行高 28 |
| 添加 | 一行：事件选择（10 种，人话，按 Before/After 分组）· 工具名输入（只在工具类事件出现，可空 = 任意工具）· "添加"。超过 64 个时"添加"不可用并写原因 |
| 保存在哪 | **本机，按会话**（Core 不保存断点，§0）。Desktop 为该会话启动的每一次运行都带上已启用的暂停点（`debug.breakpoints`）；运行中修改时立即把整表发给这次运行（`ControlAgentDebug` 的 `breakpoints`，带 Hub 视图的运行 ID 与修订号） |
| 与 Core 不一致 | 比较的是**哪里会停**：两边已启用的暂停点（ID、事件、工具）相同即一致，顺序与未启用的点不算差异；Core 表里带 Desktop 不设的字段（`once` / `agent` / `conditions`）的点算差异。不一致时小节自动展开，列表上方一行文字加行内链接：保存的表有启用的点 →"这次运行没有带上这些暂停点。应用到本次运行"（例如子 Agent、Hub 的重试）；保存的表没有启用的点、而运行带着别处设的点 →"这次运行带着 n 个不是本机设置的暂停点。清除"（发空表）。Desktop 不自动发 |
| 修订过期 | 与 §2.1 相同：重读、提示、不重发 |
| 不提供 | Core 的 `once` 与 `conditions`。`once` 命中后 Core 在本次运行里把它关掉，而保存的表还开着，两份状态就分叉；`conditions` 的键只有 step / tool / agent / failed / denied 的精确匹配，工具已有输入框，其余在实际使用中没有出现需求。需要时再加 |
| 子 Agent | 子 Agent 有自己的会话；它的暂停点同样按它的会话保存，但它的运行由 Core 启动，Desktop 带不进去，所以只能"应用到本次运行"——说明里写明 |

暂停点不是 Agent 的设置：不进设置页、不随项目同步；会话删除后其暂停点随之清除（Desktop 删除会话时连同随之删除的子会话一并清除，`D41-IR-F02`；在 Desktop 之外删除的会话由保存上限兜底：至多 64 个会话，最久未改的先丢）。

### 2.4 词表（中 / 英）

| 边界事件 | 中 | 英 |
|---|---|---|
| `BeforeModelCall` | 模型请求之前 | Before a model request |
| `AfterModelCall` | 模型回复之后 | After a model reply |
| `BeforeToolCall` | 工具调用之前 | Before a tool call |
| `AfterToolCall` | 工具调用之后 | After a tool call |
| `ToolFailure` | 工具失败时 | When a tool fails |
| `PermissionDenied` | 权限被拒时 | When permission is denied |
| `BeforeSubagentStart` | 子 Agent 启动之前 | Before a subagent starts |
| `AfterSubagentEnd` | 子 Agent 结束之后 | After a subagent ends |
| `WorkflowTransition` | 工作流转换时 | At a workflow transition |
| `BeforeDelivery` | 交付之前 | Before delivery |

暂停点的描述用"每次"+ 上表（"每次工具调用之前"）；边界条用上表本身（"停在 工具调用之前"）。

| 原因 | 中 | 英 |
|---|---|---|
| `pause` | 按请求暂停 | Pause requested |
| `step_agent` / `step_model` / `step_tool` / `step_turn` | 单步：下一个边界 / 到模型回复后 / 到工具结束后 / 到下一次请求前 | Step: next boundary / until the model replies / until the tool finishes / until the next request |
| 断点 ID | 暂停点"描述" | Pause point "description" |

`pauseOnStart` 在 Core 里就是一次预先的暂停请求（`debug_control.go:105` 置 `pause_requested`，`:246` 给出原因 `pause`），所以"按请求暂停"同时覆盖"你按了暂停"与"下一轮开始时暂停"，不再区分。其他原因（不在上表、也不是已知暂停点的 ID）原样显示 Core 的字符串。

### 2.5 数据

- 状态、边界、原因、修订号来自 Hub 视图（`HubAgent.state / boundary / revision / paused.reason`），Hub 已经随 `debug.`、`agent.` 事件重读（A2-7）；不新增轮询。
- Core 的暂停点表只在 Agent 是活的且详情打开时读一次 `GetAgentDebugSnapshot`，之后随 Hub 视图的修订号变化再读（修订号每次命令、每次停下都会变）；旧页每 500 ms 轮询一次快照，本节不这样做。
- 保存：`lib/agent-pause-points.ts`（与 `lib/rail-plugins.ts` 同一种本机偏好的写法：按原文缓存、`useSyncExternalStore` 订阅，读时逐项校验，坏数据丢弃，写失败不报错）。键 `lcx-agent-debug`，值 `{ [sessionId]: { points, pauseNext, usedAt } }`。
- 启动：`useAgentActions` 的启动、继续、重试、评审反馈经 `startAgentRun` / `continueAgentRun`，确认闸门后继续经 `workflow-gate`，发出前合并该会话的 `debug`（启用的暂停点 + 一次性的 `pauseOnStart`），启动成功后清掉 `pauseNext`。IDE 的 Agent 面板走同一个 Hook，因此同样生效。

### 2.6 状态

| 状态 | 表现 |
|---|---|
| 运行中 | 动作行"暂停"；暂停点可编辑（立即发给本次运行） |
| 正在暂停 | 边界条"正在暂停……"，按钮不可用 |
| 停住 | 边界条（§2.1） |
| 没有运行 | 动作行"重试"；暂停点可编辑（下一次运行带上）；"下一轮开始时暂停"可用 |
| 重启后 `interrupted(paused)` | Core 已不在这次运行里：状态词"已暂停（已中断）"（A2-7 词表），没有边界条与单步，说明"运行已随应用退出结束；重试会从最后的安全状态重新开始"——不假装还能继续 |
| 读取暂停点失败 | 小节内一行 Core 的原因 +"重试"；保存的表照常可编辑 |

### 2.7 动效

边界条出现：`opacity` 0 → 1 + `translateY(-4px → 0)`，`--dur-fast` · `--ease-out`；消失：直接移除（继续后立刻回到运行，不让旧的"停在……"多留一帧）。减少动态效果时只有出现时的透明度。暂停点的增删：无动画。

### 2.8 键位

本切片不加键位。`F5` / `F10` / `F11` / `⇧F11` 归程序调试（§3），与 VS Code 一致；Agent 的单步要看着按钮上的说明按，误按的代价（多跑一步模型请求）高于省下的一次点击。

### 2.9 验收（`AC-D-01`–`AC-D-03`，以及新增 `AC-D-11`–`AC-D-12`）

| 条目 | 打包应用（真实 Core、本地假模型） |
|---|---|
| `AC-D-01` | 发送前设暂停点"每次工具调用之前（`read_file`）"；运行停在 `BeforeToolCall`，边界条写"工具调用之前 · read_file · 第 n 步"、原因是该暂停点；之后 2 s 内不再有 `tool.end` |
| `AC-D-02` | 按"到工具结束后"：停在 `AfterToolCall`；按"继续"：运行完成 |
| `AC-D-03` | 用旧修订号发一次命令（场景直接调用桥接）后再按按钮：界面写"状态已变化"并已重读，第二次按下成功 |
| `AC-D-11`（新） | 关闭暂停点后再发一轮：不停；"下一轮开始时暂停"打开后发一轮：停在第一个边界，开关已关上 |
| `AC-D-12`（新） | 运行中添加暂停点：Core 的快照立即有它；重启应用后暂停点仍在列表里 |

单元与组件：保存的读写与校验（坏数据、上限、清除）；启动路径合并 `debug`；边界条的词与原因（含未知断点 ID）；单步走 Hub `step` 且带修订号；暂停点增删发整表；修订过期的重读与提示；`interrupted(paused)` 不给单步；不一致的两种说法与"清除"发空表；未启用的点不算差异。Playwright：停住的详情（分体按钮、单步菜单、已一致的暂停点不提示应用）；图 1440 / 560 × 深浅、中文 1440 深、单步菜单 1440 × 深浅。

## 3. 程序调试（切片 D4-2 起，设计在下一批细化）

结构已定，细节在实现前补齐：

| 部分 | 规格（交互规格 §13.2，按本模块的事实修订） |
|---|---|
| 调试器配置 | 设置里新增"调试"分类："查找本机调试器"开关（默认关，**宿主所有**：存在 Desktop 的用户设置里，不读仓库文件，与 `docs/architecture.md` 的约束一致）；打开后下一次打开项目时以 `discover` 探测预设。环境变量 `LCX_DEBUG_CONFIG` 仍优先（测试与高级用户）。关闭时"运行和调试"视图写"没有配置调试器"并给出打开设置的按钮 |
| 宿主会话 | 程序调试必须挂在一个对话会话下（§0）：用 IDE Agent 面板当前的对话，且它的检出必须是 IDE 的检出（跟随模式下天然一致）；不一致或没有对话时，启动按钮不可用并写原因。Agent 因此能看见并接管这次调试 |
| 运行和调试视图 | 顶部：调试器选择 + 程序 + 参数 + 启动；其下授权三开关（默认关，关时启动不可用并指向开关）、"当前由你 / `<Agent>` 控制"与接管 / 交还；然后可折叠的变量、监视、调用栈、断点四个分区；最后"Agent"小节（§1） |
| 断点 | 编辑器行号槽点击；Core 不保存断点也不能在会话之前设置，所以 Desktop 按检出与路径保存，会话启动后（`configuring`）逐文件发送，再 `configure`；未验证的断点画空心并带适配器的说明 |
| 调试工具条 | 编辑器区顶部居中浮动：继续 / 暂停、单步跳过、单步进入、单步跳出、停止；`F5` / `F10` / `F11` / `⇧F11` / `⇧F5` |
| 当前行 | 停住时编辑器打开栈顶帧的文件并高亮该行；点调用栈的帧跳到对应位置 |
| 调试控制台 | 底部面板新增一个 Tab（与终端并列）：求值输入（"允许副作用"开关默认关）、求值结果、会话状态消息。**程序输出不在其中**：Core 丢弃了 DAP `output` 的正文（§0），需要 `CORE-REQ-14`；控制台写明这一点，不显示空白 |
| 结束 | 停止时询问"同时终止被调试的程序？"（终止 / 分离 / 取消）；分离对 lldb 启动的程序不可靠（工作区 `TODO.md` `DEBUG-DETACH-001`），选项旁写明 |
| 丢失 | `lost` / `cleanup_failed`：视图写"调试会话已断开"+ 原因，保留最后一次的调用栈只读；不再发控制命令（Core 对 `cleanup_failed` 仍接受控制，Desktop 不发） |

## 4. 本模块不包含

- Agent 调试的 `once` / `conditions`（§2.3）。
- 程序调试的远程附加、多会话并行视图、日志点、数据断点。
- 被调试程序的输出（`CORE-REQ-14`）。

## 5. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-11-28 | 建立本文：Core 事实核对（§0）、两类调试的位置（`LC-D18`，修订 `LC-D17`）、D4-1 Agent 执行调试的完整设计、程序调试的结构 |
| 2026-11-28 | D4-1 实现修订：单步从四个并排按钮改为"下一个边界"分体按钮 + "单步到"菜单（§2.1，实测理由）；菜单内的词去掉"到"（§2.1 与词表）；不一致改为按"哪里会停"比较，并增加运行带着别处设的点时的"清除"（§2.3）；保存模块与值的形状按实现改正（§2.5） |
| 2026-11-28 | 打包验收后：过期提示的文字按实现改正（§2.1，`M4-L03`）；验收结果见 [ACCEPTANCE.md](ACCEPTANCE.md) |
