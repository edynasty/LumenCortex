# Devin Desktop 交互调查记录

> 来源代号（`[CL …]`、`[DOC …]`、`[PKG]`、`[OBS-1]`、`[OBS-2]`）定义见 [DEVIN_PRODUCT_RESEARCH.md](DEVIN_PRODUCT_RESEARCH.md) §2。

## 1. 调查方式与可操作性结论

| 探测 | 命令 / 方法 | 结果 |
|---|---|---|
| 应用版本 | `PlistBuddy` 读取 `Info.plist`；读取 `product.json` 的身份字段 | 3.14.30833，Bundle ID `com.exafunction.windsurf` |
| 运行实例 | `ps` | 仅 1 个 `Devin.app` 实例；其下有 3 个 `devin` CLI 进程。**执行本调查的会话就是其中之一**（进程链：`bash` ← `devin` ← `Devin Helper (Plugin)` ← `Devin`） |
| 窗口枚举 | `CGWindowListCopyWindowInfo` | 1 个窗口，1920×983 |
| 屏幕录制权限 | `CGPreflightScreenCaptureAccess()` | `true` → 可以被动截取该窗口 |
| 辅助功能权限 | `AXIsProcessTrusted()` | `false` → **无法注入点击与按键** |

结论：

- **被动观察可行**，已完成 `[OBS-1]`（单帧）与 `[OBS-2]`（14 帧帧差）。截图只针对 Devin 窗口，存放在 `/tmp`，未写入仓库（画面含 Owner 的会话内容）。
- **交互操作 BLOCKED**，原因有二，任何一条都足以阻塞：
  1. 技术上：没有辅助功能权限。
  2. 安全上：唯一的实例承载着 Owner 的在线会话。向它注入输入会抢占 Owner 的指针与键盘，误触 Stop、误向 Composer 键入、误改权限模式的后果都落在真实会话上。即使获得权限，也不应在无人监督时操作。
- 没有尝试启动第二个实例或新窗口：那会抢占前台焦点，且仍然无法在其中导航。

下文每一步的状态取值：

| 状态 | 含义 |
|---|---|
| `OBSERVED` | 本轮被动观察到 |
| `OFFICIAL` | 仅有官方文档 / Changelog 依据，未在 GUI 复核 |
| `PARTIAL` | 部分观察到，其余 BLOCKED |
| `BLOCKED` | 需要操作，本轮无法进行 |

## 2. 窗口区域结构（步骤 3，`OBSERVED`）

`[OBS-1]`：Agents 视图，窗口 1920×983（1x 显示器），一个正在运行的本地 Session。尺寸由截图量取，误差约 ±3 px，**不是官方数值**。

```text
┌────────────────────────────────────────────────────────────────────────────────────────────┐
│ ● ● ●  [侧栏开关]  Agents ⌄    ←  →   [◌ Session 标题…]  ＋                        标题行 ≈40 │
├────┬───────────────┬───────────────────────────────────────────────────────────────────────┤
│ 图 │ Sessions  … ▭ │ [本地图标] Session 标题…   [文件夹] LumenCortex          ⚑  …  [右栏开关] │
│ 标 │ ＋ New session│───────────────────────────────────────────────────────────────────────│
│ 栏 │ Devin Cloud   │                                              ┌──────┐                  │
│    │   No sessions │                                              │ 继续 │  用户气泡，右对齐 │
│≈52 │ Devin Local   │              ⌄ Thoughts                      └──────┘                  │
│    │ ◌ 标题…       │                …                                                       │
│    │   Working     │              正文                                                      │
│    │ · 标题…       │              ⌄ Working for 12m 34s                                     │
│    │   yesterday   │                Ran …（逐行，超长截断）                                  │
│    │ …             │                Thoughts ›                                              │
│    │ pi ACP        │              ✦ Analyzing                                               │
│    │               │           ┌───────────────────────────────────────────┐                │
│ ?  │    ≈256       │           │ Guide Devin while it works, or press ⌘↵…  │  Composer      │
│ ⚙  │               │           │ ＋  /  Bypass Permissions  ▭     Fusion ◔ 🎙 ■ │  ≈710×107     │
│ T  │               │           └───────────────────────────────────────────┘                │
└────┴───────────────┴───────────────────────────────────────────────────────────────────────┘
```

| 区域 | 量取值（约） | 观察到的内容 |
|---|---|---|
| 标题行 | 高 40 px | 窗口控制按钮、侧栏开关、模式选择器、后退 / 前进、Tab、"+"；与窗口标题栏合一，没有单独的 Tab 行 |
| 左侧图标栏 | 宽 52 px；图标间距约 38 px | 上：Home（带圆角底色，选中）、3 个图标、"…"；下：帮助、定制、设置、头像 |
| Sessions 侧栏 | 宽 256 px；行距约 45 px | 标题行 "Sessions" + "…" + 收件箱图标；"New session"；三个分组；Session 行两行：标题、状态 / 时间 |
| Session 头部 | 高 40 px | 左：运行位置图标 + 标题 + 文件夹图标与项目名；右：旗标、"…"、右侧面板开关 |
| Transcript 列 | 宽约 666 px，水平居中 | 内容不随窗口变宽而拉伸 |
| Composer | 约 710×107 px，水平居中，圆角容器 | 第一行占位符；第二行左侧四个控件、右侧模型名 / 环形指示 / 麦克风 / 停止 |
| 状态栏 | 未显示 | 与 `[CL v3.5.17]` "ACC 默认隐藏状态栏" 一致 |
| 底部面板、右侧面板 | 未显示 | 右侧面板开关存在，面板处于关闭 |

## 3. 26 个调查步骤

### 步骤 1 — 检查版本　`OBSERVED`

- 结果：3.14.30833（2026-11-20 发布，`[CL v3.14.30833]` 为当日条目）。
- 对 LC 的参考价值：本文所有观察都对应这一版本；Devin 的 Agent 表面每周都在变（见研究文档 §7），任何逐像素的对照都会很快过期。

### 步骤 2 — 打开 Agents View　`OBSERVED`（初始即为该视图）

- 初始状态：窗口已处于 Agents 视图，模式选择器显示 "Agents"。
- 操作（进入该视图的动作）：BLOCKED。
- 官方：可在不离开编辑器的情况下切到 ACC `[DOC acc]`；原地转换 `[CL v3.8.20]`。

### 步骤 3 — 窗口区域结构　`OBSERVED`

见 §2。

### 步骤 4 — 顶部导航　`PARTIAL`

- 观察：单行。后退箭头比前进箭头亮（前进箭头为弱化色），与"当前没有可前进的历史"一致。
- 官方：标题栏箭头在 Inbox 与已打开的 Session 之间导航 `[CL v3.9.19]`；`Cmd/Ctrl+[`、`Cmd/Ctrl+]` `[CL v3.11.212]`；每个 Tab 独立历史 `[CL v3.13.4]`。
- 未观察：点击后的界面变化、禁用态的 Tooltip。
- 参考价值：导航控件并入标题行，不另占一行。Tab 也在这一行，但其下每个会话还有一行头部；LC 是否照搬 Tab 的位置见 `DR-01`。

### 步骤 5 — Mode Selector　`PARTIAL`

- 观察：文字 "Agents" + 下拉箭头，位于侧栏开关右侧。
- 未观察（BLOCKED）：菜单项、勾选样式、Hover、切换过程、快捷键。
- 官方：切换是原地转换，无重载、无保存提示 `[CL v3.8.20]`；切换后 IDE 的状态栏、窗口控制按钮曾出现过不恢复的缺陷并被修复 `[CL v3.11.228]`、`[CL v3.14.30819]`。
- 参考价值：这两条修复记录说明"模式切换后外壳部件的可见性"是容易出错的点，LC 的切换状态机必须把外壳部件的显隐写成模式的纯函数（交互规格 §4）。

### 步骤 6 — Sessions Sidebar　`PARTIAL`

- 观察：见 §2。运行中的行：标题前有运行图形，第二行 "Working"；其余行第二行为相对时间 "yesterday"；选中行有底色。空分组显示 "No sessions"。
- 官方：按 Workspace 过滤 / 排序 / 分组；右键重命名、整理进文件夹、新建子 Session `[DOC acc]`；双击重命名、分组标题吸顶、锁定（只读）Session 置灰 `[CL v3.6.21]`；"Mark unread" `[CL v3.12.43]`；数千条缓存 Session 时只处理实际取回显示的部分 `[CL v3.7.25]`。
- 未观察：右键菜单、过滤面板、拖动。
- 参考价值：行信息密度（两行、约 45 px）与 LC 现有 Thread 行（`docs/design-system.md` §13：44–52 px）一致。

### 步骤 7 — 新建 Session　`BLOCKED`

- 官方：新 Tab 默认使用 Devin Local；右下角的 Agent 选择器可更换 `[DOC local]`；Worktree 只能在 Session 开始时选择 `[DOC worktrees]`；新 Session 使用在 Settings > Agents 里加星的 Agent，或上次选择的 Agent `[CL v3.13.4]`。
- 参考价值：运行位置（本地 / Worktree）在开始前确定且之后不可更改——LC 的 `CreateSessionWithRuntime` 是同一约束（`app.go` 中的同名方法）。

### 步骤 8 — Board / List　`BLOCKED`

- 官方：存在看板视图与列表视图 `[CL Windsurf 2.0]`、`[CL v3.7.25]`；Inbox 列表有逐行复选框用于批量归档 / 取消归档 `[CL v3.9.19]`；卡片内的链接可点击 `[CL v3.14.30819]`。
- **没有官方依据**：列的定义、卡片字段、卡片是否可拖动、拖动是否改变状态。
- 参考价值：原设计 §5.2 "支持拖动卡片…执行真实状态转换" 不能以 Devin 为依据。

### 步骤 9 — Session 打开、关闭、切换　`BLOCKED`

- 官方：关闭 Tab 不再把 Session 从 Past Conversations 移除；重开的本地 Session 保留工作目录与附加文件夹 `[CL v3.12.32]`；关闭 Tab 再打开后 Session 仍可接收消息 `[CL v3.13.4]`；切换 Session 时文件树跟随 `[CL v3.10.23]`。
- 参考价值：三条都是"Tab 与业务实体分离"被违反后的修复，可直接转成 LC 的验收条目（`AC-T-06`、`AC-T-07`）。

### 步骤 10 — 多 Tab　`PARTIAL`

- 观察：一个 Tab + "+"。Tab 为圆角形状，带运行图形与截断标题。
- 官方：`[CL v3.13.4]`、`[CL v3.6.21]`（胶囊 Tab，带状态 / PR 图标）。

### 步骤 11 — Tab 拖动、关闭、恢复　`BLOCKED`

- 官方：拖动中的 Session Tab 保留其名称 `[CL v3.7.16]`；用 Tab 的 "x" 关闭最后一个 Tab 与 `Cmd/Ctrl+W` 行为一致——关闭面板而不是再开一个空白 Tab `[CL v3.6.21]`、`[CL v3.6.22]`；把侧栏的 Session 拖到已打开的 Session 上形成并排 `[CL v3.11.212]`。
- 未知：是否有"恢复最近关闭的 Tab"。

### 步骤 12 — Back / Forward　`PARTIAL`

见步骤 4。

### 步骤 13 — Sidebar 折叠与展开　`BLOCKED`

- 观察：标题行有侧栏开关。
- 官方：折叠状态下存在侧栏浮出层（flyout），指针移到其头部控件时不应关闭 `[CL v3.14.30833]`。
- 参考价值：折叠后的侧栏仍可通过悬停浮出访问，是一个比"展开 / 收起二选一"更省操作的做法；是否采用列入 UX 审核。

### 步骤 14 — Activity Bar 入口　`PARTIAL`

- 观察：图标位置与数量见 §2；除 Home（选中）与底部的设置、帮助、头像外，其余图标的目的地未能确认。
- 官方：Codemaps 图标位于 ACC 的 activity bar `[CL v3.6.22]`；ACC 内含 Automations、Review、Wiki 等页面 `[CL v3.11.212]`。

### 步骤 15 — Settings 分类　`BLOCKED`

- 官方提到的路径（不构成完整分类）：`Settings > Agents`（加星默认 Agent）`[CL v3.13.4]`；`Settings → Preferences → Appearance`（界面字体、代码字体与字号）`[CL v3.11.212]`；`Devin Settings → Editor → User Interface`（Auto-open edited files、Agent diff zones）`[CL v3.11.212]`；"System notifications" 开关 `[CL v3.11.212]`；`Devin Local settings` 下的 Allow / Deny / Ask `[DOC permissions]`；Customizations 面板（skills、subagents、rules、hooks、plugins、MCP servers）带跨分区搜索 `[CL v3.7.16]`。
- 官方：设置与键盘快捷键默认以普通编辑器 Tab 打开，可用 `workbench.editor.useModal` 改回模态 `[CL v3.7.16]`。

### 步骤 16–18 — IDE View、Editor、Explorer　`BLOCKED`

- 官方（Agent Window 内嵌编辑器）：code actions、rename `[CL v3.11.212]`；`Cmd/Ctrl+S` 保存、未保存标记 `[CL v3.13.4]`；Files 视图 `[CL v3.11.212]`；PDF 预览、CSV / TSV 表格 `[CL v3.13.4]`；Markdown 预览 `[CL v3.12.32]`；Agent 编辑直接写文件、diff zones 默认关闭、Agent 编辑不触发 format-on-save `[CL v3.11.212]`。
- 官方（Tab 补全）：`tab` 接受、`esc` 取消、继续键入则建议消失 `[DOC tab]`。

### 步骤 19 — Terminal　`OFFICIAL`

| 字段 | 内容 |
|---|---|
| 功能 | Agent 执行命令的权限控制与终端 → Agent 的上下文传递 |
| 初始状态 | Agent 想执行一条命令 |
| 判定 | 规则优先级 Deny > Ask > Allow；无规则覆盖时按会话模式：Code 询问、Smart 由快速模型判断、Bypass 直接执行（组织策略优先） |
| 交互 | 审批卡片：运行一次 / 本会话允许 / 永久允许（写入规则）；点击卡片中的命令可编辑；"魔杖"可用自然语言描述修改，由快速模型改写后再由用户确认；有快捷键，提示显示在按钮与下拉项上 |
| 最终状态 | 命令执行或被拒绝；会话级授权对根 Agent 与子 Agent 都生效 |
| 其它 | 选中终端内容 `Cmd/Ctrl+L` 发送到 Agent；`Cmd/Ctrl+I` 命令模式；Agent 使用独立于用户终端的专用终端 |
| 证据 | `[DOC terminal]`、`[DOC permissions]`、`[DOC modes]`、`[CL v3.6.21]` |
| 对 LC | 这是原设计验收场景 13–14 的依据。LC Core 当前没有逐命令审批（`CS-18`），需要 `CORE-REQ-07` |

### 步骤 20 — 底部面板　`BLOCKED`

Agents 视图中未显示底部面板。官方：Problems 面板的动作可把问题发给 Devin Local `[CL v3.9.19]`。

### 步骤 21 — Agent Chat / Composer　`PARTIAL`

| 字段 | 内容 |
|---|---|
| 观察（运行中） | 占位符 "Guide Devin while it works, or press ⌘↵ to queue"；左下：附加（＋）、斜杠命令、模式 "Bypass Permissions"、文件夹；右下：模型 "Fusion"、环形指示、麦克风、停止（实心方块） |
| 官方 | Enter 引导当前轮，`Cmd/Ctrl+Enter` 排队 `[CL v3.11.212]`；排队消息在发送前可编辑 `[DOC acc]`；模式选择器在输入框下方，也可用 `/code` 等斜杠命令 `[DOC modes]`；直接键入聚焦 Composer `[CL v3.11.212]`；发送失败时草稿恢复到输入框 `[CL v3.8.20]`；从 Explorer 或编辑器 Tab 拖文件 / 文件夹到面板生成 chip `[CL v3.12.43]` |
| 未观察 | 空闲态的占位符与按钮、排队消息的呈现、@ 菜单 |
| 对 LC | 运行中 Composer 不禁用，而是改变语义（引导 / 排队）；停止按钮取代发送按钮的位置 |

### 步骤 22 — 右侧辅助面板　`PARTIAL`

观察到开关，面板关闭。官方：浏览器预览在 Agent 旁边的内置浏览器面板打开 `[DOC previews]`；云端 Code scan 的 Findings 视图在聊天旁打开 `[CL v3.11.212]`。

### 步骤 23 — 快捷键　`OFFICIAL`

见 [DEVIN_PRODUCT_RESEARCH.md](DEVIN_PRODUCT_RESEARCH.md) §5.1。未能在 GUI 中逐一验证。

### 步骤 24 — Hover、Tooltip、Dropdown、Modal　`BLOCKED`

官方仅有零散记录：Transcript 时间戳在悬停时出现 `[CL v3.8.20]`；权限按钮与下拉项显示快捷键提示 `[CL v3.6.21]`。

### 步骤 25 — 动画与过渡　`PARTIAL`

| 字段 | 内容 |
|---|---|
| 方法 | 连续截取 14 帧（结束时间 169–2465 ms，间隔约 176 ms），比较 5 个固定区域的像素均差（0–255） |
| 结果 | Tab 上的运行图形：每对相邻帧均不同（1.43–2.07）；侧栏行的运行图形：每对相邻帧均不同（1.55–2.26），与前者同步起伏；模式选择器、Composer 的环形指示、停止按钮：全部为 0.00 |
| 可以确定 | Session 运行期间，Tab 与侧栏行各有一个小尺寸的循环动画在持续运行；静态控件没有任何持续动画 |
| 不能确定 | 动画周期（采样率约 5.7 fps，差值大约每 4 帧重复一次，约 0.7 s，不排除混叠）、缓动、是否在减少动态效果时停止 |
| 其余过渡 | 全部 BLOCKED（需要触发） |

### 步骤 26 — 不同窗口尺寸　`BLOCKED`

只有 1920×983 一个尺寸的观察。该尺寸下 Transcript 与 Composer 保持固定宽度居中，两侧留白。

## 4. 清单之外值得记录的交互（均为 `OFFICIAL`）

| 交互 | 内容 | 证据 | 对 LC 的参考价值 |
|---|---|---|---|
| Add to chat | 选中 Transcript 文本，用按钮或 `Cmd/Ctrl+L` 送入输入框 | `[DOC acc]` | 与编辑器、终端共用一个"引用到 Composer"动作 |
| Duplicate session | 从回复底部分叉出新会话 | `[DOC acc]` | LC Core 无对应 API（`CORE-REQ-09`） |
| 运行中锁定 | "Sessions are locked while their agent is running: they appear greyed out and are read-only until the agent finishes" | `[DOC acc]` | 与"运行中可引导"并存，具体指哪类操作被锁，官方未说明——不作为 LC 设计依据 |
| 标记完成 | `Cmd/Ctrl+Shift+E` | `[CL v3.11.212]` | LC 有 `ResolveThread`（`app.go`） |
| 通知 | 完成或需要输入时一条原生通知；默认关闭 | `[DOC acc]` | 交互规格 §14 |
| 预览取元素 | 预览页 "Send element"，元素作为 @ 提及插入当前输入 | `[DOC previews]` | 不在 LC 2.0 范围（无预览能力） |
| Quick Review | 独立的审阅 Agent 分析本地变更，反馈显示在编辑器内 | `[DOC quick-review]` | LC 的 Checks / Verification 是不同机制，不应混同 |
| 会话分享 | 上传脱敏 Transcript 并返回链接 | `[DOC local]` | 与 LC 本地优先定位不符 |
| Restricted Mode | 工作区未受信任时，Agent 与 hooks 全部不可用 | `[DOC local]`、`[CL v3.8.20]` | LC 已有等价机制：`ErrUntrustedWorkspace` 与 `TrustWorkspace`（`internal/backend/runtime.go:24-27`） |

## 5. 解除 BLOCKED 的录制清单（供 `OD-16`）

如果 Owner 选择提供录屏，请用 60 fps 录制，并在录制前把窗口调到指定宽度。每条 10–20 秒即可。

| # | 内容 | 需要看清的东西 |
|---|---|---|
| R1 | 点击模式选择器 → 选 IDE → 再切回 | 菜单项与勾选；切换时哪些区域变化、哪些不动；有无整体闪烁 |
| R2 | 模式切换的快捷键（依次试 `Cmd+.` 与菜单里标注的键位） | `Cmd+.` 的真实行为 |
| R3 | 新建 3 个 Tab；拖动排序；关闭中间一个；关闭最后一个 | Tab 出现 / 消失 / 让位的动画；关闭后焦点落在哪 |
| R4 | 在一个 Tab 内前进 / 后退，再切到另一个 Tab 前进 / 后退 | 历史是否按 Tab 隔离 |
| R5 | 折叠 / 展开侧栏；折叠状态下悬停图标 | 宽度动画、内容渐显、浮出层 |
| R6 | 打开 Sessions 的 Board 与 List | 列、卡片字段、能否拖动卡片 |
| R7 | 侧栏行右键；把一个 Session 拖到另一个打开的 Session 上 | 菜单项；分屏的落点提示 |
| R8 | 打开 Settings，逐个点左侧分类 | 分类全貌、搜索、是否为 Tab |
| R9 | IDE 视图：Explorer、编辑器、底部面板、右侧 Agent 面板、状态栏 | 整体布局与分隔条 |
| R10 | 让 Agent 请求一次命令审批；编辑命令后批准 | 审批卡片的三个范围与编辑态 |
| R11 | Agent 运行时：Enter 引导一次；`Cmd+Enter` 排队一次并编辑排队消息 | 两种消息的呈现 |
| R12 | 把窗口依次缩到约 1440、1180、820、560 宽 | 各区域的收敛顺序 |
| R13 | 系统开启"减少动态效果"后重复 R1、R3、R5 | 降级行为 |
| R14 | 悬停图标栏图标、Tab、按钮 | Tooltip 延迟与样式 |
