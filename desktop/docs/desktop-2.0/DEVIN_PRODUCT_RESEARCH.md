# Devin Desktop 产品研究

> 基线与证据等级见 [README.md](README.md)。本文只使用三类来源：Cognition/Devin **官方**页面与官方 Changelog、本机安装包的**身份信息**（版本号、Bundle ID 等非源码字段）、本机窗口的**被动观察**。未反编译、未读取私有源码、未绕过任何访问控制。

## 1. 结论摘要

1. **[FACT]** Devin Desktop 是 Windsurf 的改名与延续，不是新写的 Agent IDE。官方 FAQ："Devin Desktop is the new name for Windsurf. It's the same IDE, same editor, and has the same features"；官方公告："We took the IDE foundation of Windsurf and built Devin Desktop"。本机安装包的 Bundle ID 仍是 `com.exafunction.windsurf`，`product.json` 同时带有 `windsurfVersion` 与 `codeiumVersion` 字段。
2. **[FACT]** 产品由两个表面组成：**Agent Command Center（默认）** 与 **完整 IDE**。二者在同一窗口内原地切换："converts an editor window in place (no reload, no save prompt)" `[CL v3.8.20]`；也可用设置 `devin.agentWindow.location` 拆成独立窗口。
3. **[FACT]** 2026-10 的 "New Agent Window" `[CL v3.11.212]` 把 Agent 界面换成与 Devin Web App 相同的界面，并带来：最多 8 个 Session 并排、按 Workspace 分组、Files / Changes（含 "Since last seen"）/ Terminal、`Cmd/Ctrl+L` 引用选中代码、每个 Tab 独立的前进后退历史 `[CL v3.13.4]`。
4. **[FACT]** 权限模型是 Deny > Ask > Allow 三级规则 + 五种会话模式（Code / Smart / Ask / Plan / Bypass Permissions）；审批卡片支持"仅此一次 / 本会话 / 永久"三种授权并可**编辑命令后再批准**。
5. **[FACT]** 本地会话自 `[CL v3.13.4]` 起运行在**后台进程**中，关闭或重开 Devin Desktop 不会中断会话。这是"关闭应用后 Agent 不被终止"的实现前提，LC 目前没有等价结构（见 [LC_DESKTOP_CURRENT_STATE_AUDIT.md](LC_DESKTOP_CURRENT_STATE_AUDIT.md) `CS-16`）。
6. **官方没有公开任何动效时长、缓动曲线、像素尺寸。** 凡涉及这些数值，都不能声称"来自 Devin"。
7. 原设计引用的 Devin 事实大部分被官方资料证实；**有一条与官方记录不符**：`Cmd/Ctrl+.` 在官方 Changelog 里是"cycles the agent mode"（循环切换 Agent 的工作模式），不是 Agents/IDE 视图切换（§6 第 9 行）。
8. GUI 实际观察只完成了一次被动截图与一组帧差；所有需要点击、键入、拖动的步骤均为 **BLOCKED**（原因见 §9）。

## 2. 证据来源

| 代号 | 来源 | 性质 | 取得方式 |
|---|---|---|---|
| `[BLOG]` | `https://cognition.com/blog/introducing-devin-desktop`（2026-06-02，Scott Wu、Jeff Wang） | 官方公告 | 2026-11-24 下载全文后检索 |
| `[DOC faq]` | `https://docs.devin.ai/desktop/devin-desktop-faq` | 官方文档 | 同上（`.md` 形式） |
| `[DOC acc]` | `https://docs.devin.ai/desktop/agent-command-center` | 官方文档 | 同上 |
| `[DOC terminal]` | `https://docs.devin.ai/desktop/terminal` | 官方文档 | 同上 |
| `[DOC permissions]` | `https://docs.devin.ai/desktop/devin-local/permissions` | 官方文档 | 同上 |
| `[DOC modes]` | `https://docs.devin.ai/desktop/devin-local/modes` | 官方文档 | 同上 |
| `[DOC local]` | `https://docs.devin.ai/desktop/devin-local/overview` | 官方文档 | 同上 |
| `[DOC worktrees]` | `https://docs.devin.ai/desktop/devin-local/worktrees` | 官方文档 | 同上 |
| `[DOC previews]` | `https://docs.devin.ai/desktop/previews` | 官方文档 | 同上 |
| `[DOC quick-review]` | `https://docs.devin.ai/desktop/quick-review` | 官方文档 | 同上 |
| `[DOC tab]` | `https://docs.devin.ai/desktop/tab/overview` | 官方文档 | 同上 |
| `[CL vX]` | `https://docs.devin.ai/desktop/changelog`（约 98 KB，按版本条目引用） | 官方 Release Notes | 同上 |
| `[PKG]` | `/Applications/Devin.app` 的 `Info.plist` 与 `product.json` 身份字段 | 本机安装包 | `PlistBuddy` / 只读取版本类字段 |
| `[OBS-1]` | 本机 Devin 窗口被动截图 1 帧（1920×983，v3.14.30833，Agents 视图） | GUI 观察 | `screencapture -l <windowId>`，仅该窗口 |
| `[OBS-2]` | 连续 14 帧（间隔约 176 ms）的区域帧差 | GUI 观察 | 同上 + 像素比对脚本 |

未采用为事实来源：devincentral.com、apidog.com、producthunt.com 及其他社区文章（原设计的资料表中列出了它们；其中与本文相关的陈述，凡能在官方 Changelog 找到对应条目的，已改用官方条目）。

## 3. 谱系与定位

| 事实 | 证据 |
|---|---|
| Windsurf 于 2026-06-02 更名为 Devin Desktop，以常规 OTA 更新交付 | `[DOC faq]` "On June 2, 2026, Windsurf is becoming Devin Desktop" |
| 是同一个 IDE、同一个编辑器 | `[DOC faq]` |
| Agent Command Center 成为主视图，经典体验（editor、extensions、keybindings、workflows、LSPs）完整保留 | `[DOC faq]`、`[BLOG]` |
| Agent 管理器被做进完整 IDE，并与 Windsurf 完全向后兼容 | `[BLOG]` "we built the agent manager into the full IDE, which remains fully backwards-compatible with Windsurf" |
| 发布节奏沿用 VS Code 模式 | `[DOC faq]` "This follows the same model as Microsoft's VSCode" |
| 基于 Electron | `[CL v3.11.212]` "Electron 42.11.16 and Node.js 24.22.1 for the remote server"；`[PKG]` 进程列表含 `Electron Framework`、`Devin Helper (Renderer)` |
| 本机版本 | `[PKG]` `CFBundleShortVersionString` = 3.14.30833；`product.json`：`applicationName` = `devin-desktop`、`version` = 1.141.2、`windsurfVersion` = 3.14.30833、`quality` = stable、日期 2026-11-20 |
| Session Tab 内嵌 VS Code 实例 | `[CL v3.14.30819]` "Hidden background session tabs no longer start an embedded VS Code instance until you switch to them" |

**[INF]** 由以上可知：Devin 的 IDE 成熟度来自 VS Code 系工作台（编辑器、扩展宿主、LSP 客户端、DAP 客户端、终端），Agent Command Center 是叠加在其上的新表面。LC 没有这层基础（见 `CS-06`），所以"达到相同的交互完整度"的成本主要在 IDE 一侧，而不在 Agent 一侧。

## 4. 产品结构

```mermaid
flowchart TB
  subgraph Window["Devin Desktop 窗口（Electron）"]
    Title["标题行：模式选择器 · 后退/前进 · Tab · 新建 Tab"]
    subgraph ACC["Agent Command Center（默认）"]
      Rail["左侧图标栏"]
      Sessions["Sessions 侧栏：Cloud / Local / ACP 分组"]
      Session["Session 视图：Transcript · Composer"]
      Extra["Files · Changes · Terminal · Preview（Tab 内）"]
    end
    subgraph IDE["完整 IDE（VS Code 系工作台）"]
      Explorer["Explorer · Search · SCM · Debug · Extensions"]
      Editor["Editor Groups"]
      Panel["Terminal · Problems · Output"]
      Chat["Agent 面板"]
    end
  end
  BG["后台进程：本地 Session（自 v3.13.4）"]
  Cloud["Devin Cloud：云端 Session（各自的 VM）"]
  ACPAgents["ACP Agent：第三方 Agent"]
  ACC --- IDE
  ACC --> BG
  ACC --> Cloud
  ACC --> ACPAgents
  IDE --> BG
```

图中 IDE 一侧的分区名称来自"经典 IDE 完整保留"的官方陈述与 VS Code 工作台的公开结构，属于 **[INF]**；本轮没有观察到 IDE 视图（BLOCKED）。ACC 一侧的分区来自 `[OBS-1]` 与 `[CL v3.11.212]`。

### 4.1 两个表面如何关联（官方证实的部分）

| 行为 | 证据 |
|---|---|
| 同一窗口原地切换，不重载、不提示保存 | `[CL v3.8.20]` |
| 可拆成独立窗口 | `[CL v3.8.20]` 设置 `devin.agentWindow.location` |
| 切换时辅助窗口不再关闭再恢复 | `[CL v3.1.7]` "Smoothed switching between Agent and Editor modes so auxiliary windows no longer close and restore" |
| IDE 模式下打开设置是开一个编辑器 Tab，不切换模式 | `[CL v3.12.32]` |
| Agent 模式默认隐藏状态栏；切回 IDE 时状态栏应当恢复 | `[CL v3.5.17]`、`[CL v3.11.228]` |
| 切换 Session 时文件树跟随该 Session 的工作目录 | `[CL v3.10.23]` |
| Worktree 的合并入口在 IDE 视图 | `[DOC worktrees]` "go to the IDE view. Click Merge in the changes toolbar" |
| ACC 不取代编辑器，随时可回到编辑器做收尾修改 | `[DOC acc]` |

## 5. 25 个研究主题

列说明：**官方** = 官方文档 / Changelog 证实；**观察** = `[OBS-1]`/`[OBS-2]`；**未确认** = 本轮无法核实的部分。

| # | 主题 | 官方 | 观察 | 未确认 | 对 LC 的含义 |
|---|---|---|---|---|---|
| 1 | Agents / IDE 模式切换 | 原地转换、不重载；可拆窗；v3.1.7 起平滑化 | 标题行有模式选择器，当前值 "Agents" 带下拉箭头 | 下拉项内容、切换动画、切换快捷键 | 共用 Shell 的方向成立；快捷键不能照抄（§6-9） |
| 2 | Application Shell | 标题栏左对齐 `[CL v3.7.16]` | 单行标题区承载：窗口控制、侧栏开关、模式选择器、后退/前进、Tab、"+" | IDE 视图下的 Shell | 导航可并入标题行；Tab 条的位置 LC 不照搬（需要分组，见 `DR-01`） |
| 3 | Navigation | `Cmd/Ctrl+[`、`Cmd/Ctrl+]` 后退/前进 `[CL v3.11.212]`；标题栏箭头在 Inbox 与 Session 间导航 `[CL v3.9.19]` | 标题行有后退、前进箭头 | 历史记录粒度 | 每 Tab 历史成立 |
| 4 | Tab System | ACC Tab，各自独立前进/后退历史 `[CL v3.13.4]`；圆角胶囊 Tab，带状态 / PR 图标 `[CL v3.6.21]`；文件 Tab 有未保存标记 `[CL v3.7.16]`、`[CL v3.13.4]`；拖动的 Session Tab 保留名称 `[CL v3.7.16]`；关闭最后一个 Tab 关闭面板 `[CL v3.6.22]`；关闭 Tab 后再打开，Session 仍可接收消息 `[CL v3.13.4]` | 一个 Session Tab，标题截断，左侧有运行中图形；右侧 "+" | Pin、Preview、溢出菜单、恢复已关闭 Tab 的具体行为 | Tab 关闭 ≠ Session 终止，官方有对应修复记录 |
| 5 | Activity Bar | Codemaps 图标回到 ACC 的 activity bar `[CL v3.6.22]` | 左侧窄栏：上部 Home（选中）、3 个图标与 "…"；底部帮助、定制、设置、头像 | 各图标的确切目的地；IDE 模式的图标集 | ACC 的图标集与 IDE 的不是同一套 |
| 6 | Sidebar | 过滤、排序、按 Workspace 分组；右键重命名、文件夹、子 Session `[DOC acc]`；双击重命名、分组标题吸顶 `[CL v3.6.21]`；"Mark unread" `[CL v3.12.43]`；每组的 "+" `[CL v3.11.212]` | 标题 "Sessions" + "…" + 收件箱图标；"New session"；分组 "Devin Cloud / Devin Local / pi ACP"；行 = 标题 + 状态行（"Working" 或相对时间） | 过滤面板 UI | 侧栏按"Agent 来源"分组是 Devin 的多后端结构所致，LC 不需要照搬 |
| 7 | Multi-Session | "Drag a session from the sidebar onto an open session to view up to 8 sessions side by side" `[CL v3.11.212]`；任意数量的 Agent 窗口可并排 `[CL v3.8.20]` | — | 分屏的最小宽度、拖放提示 | 上限 8 是 Devin 的产品数字，LC 应按可用宽度与内存预算定上限 |
| 8 | Agent Command Center | 管理本地与云端 Agent 的统一表面 `[DOC acc]`；看板式视图按状态组织 `[CL Windsurf 2.0]`；"Sessions board and list views" `[CL v3.7.25]`；Inbox 列表视图带逐行复选框批量归档 `[CL v3.9.19]` | 未观察到 Board / List 页面 | 看板列定义、卡片字段、卡片能否拖动 | Board 是否可拖动改状态**没有任何官方依据** |
| 9 | Session Workspace | Add to chat、Duplicate session、@ 菜单中的规则、可编辑的排队消息 `[DOC acc]`；Enter 引导当前轮、`Cmd/Ctrl+Enter` 排队 `[CL v3.11.212]`；子 Agent 输出嵌套并显示数量 `[CL v3.13.4]` | 居中 Transcript 列；右对齐用户气泡；可折叠 "Thoughts"；"Working for 12m 34s" 分组内逐行 "Ran …"；状态行 "Analyzing"；Composer 占位符 "Guide Devin while it works, or press ⌘↵ to queue" | — | "引导"与"排队"是两个不同动作 |
| 10 | Agent Inspector | Session 头部 "..." 菜单查看 / 开关 MCP `[CL v3.12.32]` | Session 头部右侧：旗标、"…"、右侧面板开关（面板为关闭状态） | 右侧面板的内容 | Devin 没有与 LC Inspector 对等的强项，这是 LC 的差异化空间 |
| 11 | IDE Workspace | 经典 IDE 完整保留 `[DOC faq]` | — | 全部（BLOCKED） | — |
| 12 | Explorer | Files 视图显示本地工作目录或云端机器的文件树 `[CL v3.11.212]`；从 Explorer 拖文件到 Agent 面板生成 chip `[CL v3.12.43]` | — | — | 文件 → Composer 的拖放是已验证交互 |
| 13 | Editor | 内嵌编辑器支持 code actions 与 rename `[CL v3.11.212]`；`Cmd/Ctrl+S` 保存、未保存 Tab 带圆点 `[CL v3.13.4]`；Agent 编辑默认直接写入文件，diff zones 默认关闭，且不触发 format-on-save `[CL v3.11.212]` | — | — | Agent 编辑与用户保存动作分离 |
| 14 | Source Control | Changes Tab：逐文件 Diff + "Since last seen" `[CL v3.11.212]`；该截止点跨 Tab 切换与重启保留 `[CL v3.12.43]`；Agent 创建的 worktree 默认不显示在 SCM 面板 `[DOC worktrees]` | — | — | "上次查看之后的变更"是值得吸收的审阅范围 |
| 15 | Terminal | `Cmd/Ctrl+I` 命令模式；选中后 `Cmd/Ctrl+L` 发送到 Agent；@ 提及终端；Agent 专用终端与用户终端分离 `[DOC terminal]`；Session 的 "add-tab" 菜单可开终端 `[CL v3.11.212]`；终端卡片跟随最新输出 `[CL v3.8.20]` | — | — | 见权限行 |
| 16 | Debugger | 无 Devin 专属说明（继承自 VS Code 系 IDE） | — | — | Devin 没有"Agent 执行调试"的公开能力；LC Core HEAD 有（`CS-08`） |
| 17 | Settings | 设置与键盘快捷键默认作为普通编辑器 Tab 打开 `[CL v3.7.16]`；IDE 模式下打开设置不切模式 `[CL v3.12.32]`；Appearance 可选界面字体与代码字体 `[CL v3.11.212]`；定制面板支持跨分区搜索 `[CL v3.7.16]` | 底部图标栏有设置入口 | 分类全貌 | Settings 作为 Tab 有官方依据 |
| 18 | Command Palette | `⌘K`，与 Web App 一致 `[CL v3.11.212]`；可搜索本地 Session 的内容而不仅是标题；ACC 内重新设计过样式 `[CL v3.5.17]` | — | — | LC 现有 `⌘K` 与之同键 |
| 19 | Keyboard Shortcuts | 见 §5.1 | Composer 占位符显示 `⌘↵` | 全量键位表 | — |
| 20 | Motion Design | 仅有定性记录：切换平滑化 `[CL v3.1.7]`、长 Transcript 滚动更平滑 `[CL v3.11.212]`、"cheaper loading spinners" `[CL v3.10.23]`、去除 `Cmd+P` 开合闪烁 `[CL v3.7.16]` | `[OBS-2]`：运行中图形在 Tab 与侧栏行同时循环变化，静态控件帧间完全不变 | 所有时长与曲线 | 见 [DEVIN_VISUAL_AND_MOTION_AUDIT.md](DEVIN_VISUAL_AND_MOTION_AUDIT.md) |
| 21 | Notifications | Session 完成或需要输入且应用在后台时，发一条原生系统通知；设置 `devin.agentNotifications`，**默认关闭** `[DOC acc]`、`[CL v3.6.21]` | — | — | 每个 Session 一条，而非每个表面一条 |
| 22 | Workspace Persistence | 侧栏与 Board/List 用每 Session 缓存预填充 `[CL v3.7.25]`；重开的本地 Session 保留工作目录 `[CL v3.12.32]` | — | Tab 是否跨重启恢复 | 启动时先用缓存渲染，再向后端校正 |
| 23 | Agent Permissions | 三级规则、三种授权范围、编辑命令、快捷键、会话级授权覆盖子 Agent `[DOC permissions]`、`[DOC terminal]`；MCP 工具默认需审批，Allow / Reject `[CL v3.11.212]` | Composer 下方显示当前模式 "Bypass Permissions" | — | LC Core 没有等价机制（`CS-18`） |
| 24 | Multi-Agent Collaboration | Spaces 让相关 Agent 共享上下文 `[BLOG]`；Space 内的 Session 显示在父 Session 之下；子 Session；ACP 第三方 Agent `[CL v3.11.212]`、`[BLOG]` | 侧栏有 "pi ACP" 分组 | Space 的 UI | LC 的对应物是 Core HEAD 的 Hub（任务图 + Worker），语义不同 |
| 25 | Window and Panel Management | 任意数量 Agent 窗口并排；ACC 可拆窗 `[CL v3.8.20]`；更聪明的 Pane 放置，文件不再遮住 Session Tab `[CL v3.6.21]` | 观察时右侧面板与底部面板均未显示，也没有状态栏 | 分隔条行为、最小尺寸 | LC 受限于单窗口（`CS-02`） |

### 5.1 官方记录的快捷键

| 键位 | 行为 | 证据 |
|---|---|---|
| `Cmd/Ctrl+K` | 命令面板（Agent Window） | `[CL v3.11.212]` |
| `Cmd/Ctrl+Shift+P` | 命令面板（IDE） | `[DOC local]` |
| `Cmd/Ctrl+L` | 把选中的 Transcript 文本 / 编辑器代码 / 终端内容加入聊天 | `[DOC acc]`、`[CL v3.11.212]`、`[DOC terminal]` |
| `Cmd/Ctrl+I` | 终端内的 Command 模式 | `[DOC terminal]` |
| `Cmd/Ctrl+O` | 在 Agent Window 打开本地文件 | `[CL v3.11.212]` |
| `Cmd/Ctrl+Shift+F` | 搜索 Session 文件内容 | `[CL v3.11.212]` |
| `Cmd/Ctrl+[`、`Cmd/Ctrl+]` | 后退 / 前进 | `[CL v3.11.212]` |
| `Cmd/Ctrl+.` | "cycles the agent mode" | `[CL v3.11.212]`（另见 `[CL v3.2.16]` 的 "mode-toggle shortcut"，未说明是哪一种模式） |
| `Cmd/Ctrl+Shift+L` | 复制 Session 链接 | `[CL v3.11.212]` |
| `Cmd/Ctrl+Shift+E` | 标记 Session 完成 | `[CL v3.11.212]` |
| `Enter`（运行中） | 引导当前轮 | `[CL v3.11.212]` |
| `Cmd/Ctrl+Enter`（运行中） | 排队到本轮结束 | `[CL v3.11.212]`、`[OBS-1]` |
| `Cmd/Ctrl+S` | 保存内嵌 IDE 的文件 | `[CL v3.13.4]` |
| `Cmd/Ctrl+W` | 关闭 Tab（关闭最后一个时关闭面板） | `[CL v3.6.21]` |
| `Tab` / `Esc` | 接受 / 取消补全建议 | `[DOC tab]` |
| 直接键入 | 聚焦 Composer | `[CL v3.11.212]` "Typing anywhere focuses the composer" |

## 6. 原设计所引 Devin 事实的核对

| # | 原设计的陈述（位置） | 核对结果 | 证据 |
|---|---|---|---|
| 1 | Devin Desktop 是 Windsurf 的下一代，保留 IDE 基础（一） | **证实** | `[BLOG]`、`[DOC faq]`、`[PKG]` |
| 2 | Agent Command Center 是默认入口，完整 IDE 仍可访问（1.1） | **证实** | `[BLOG]`、`[DOC faq]` |
| 3 | 新 Agent Window 与 Web App 统一，最多 8 个 Session 并排、按 Workspace 分组、Files / Changes / Terminal / 命令面板（1.1） | **证实**（原设计引的是第三方站点，此处已替换为官方条目） | `[CL v3.11.212]` |
| 4 | 每个 Tab 独立前进 / 后退历史（1.2、3.2） | **证实** | `[CL v3.13.4]` |
| 5 | Changes 支持逐文件 Diff 与 Since last seen（1.2） | **证实** | `[CL v3.11.212]`、`[CL v3.12.43]` |
| 6 | 编辑器选中代码可引用到聊天（1.2、2.3） | **证实**，键位 `Cmd/Ctrl+L` | `[CL v3.11.212]` |
| 7 | Settings 可作为编辑器 Tab 打开（1.2、3.6） | **证实**（限定：IDE 模式；且可用设置改回模态） | `[CL v3.12.32]`、`[CL v3.7.16]` |
| 8 | 多 Session 统一 OS 通知（1.2） | **证实**，但默认关闭 | `[DOC acc]` |
| 9 | `Cmd/Ctrl + .` 循环切换 Agents / IDE 模式（3.1） | **与官方记录不符**。官方写的是 "cycles the agent mode"，即 Code / Smart / Ask / Plan / Bypass 这一组；早期条目 "mode-toggle shortcut" 未说明对象。GUI 核实 BLOCKED | `[CL v3.11.212]`、`[CL v3.2.16]`、`[DOC modes]` |
| 10 | 终端命令经 Allow / Ask / Deny 控制，可编辑待批准命令，可把终端选中内容发给 Agent（1.2） | **证实** | `[DOC terminal]`、`[DOC permissions]` |
| 11 | "顶部左侧采用 Devin 式下拉选择器"（3.1） | **观察到**标题行左侧有带下拉箭头的 "Agents" 选择器；菜单内容未观察 | `[OBS-1]` |
| 12 | Session 侧栏：Workspace 分组、过滤、排序、右键菜单（1.2） | **证实** | `[DOC acc]`、`[CL v3.6.21]` |
| 13 | Board / List（1.1、2.2） | **证实**存在看板与列表两种视图；列定义、卡片字段、拖动行为**无官方描述** | `[CL Windsurf 2.0]`、`[CL v3.7.25]` |
| 14 | "Devin 的动效比 LC 好"（四） | **无法用数据核实**：官方无动效参数；本轮无交互观察 | — |

## 7. 与本设计相关的版本演进

| 版本 | 日期 | 与本设计相关的变化 |
|---|---|---|
| Windsurf 2.0 | 2026 年早些时候 | Agent Command Center、看板视图、Spaces、Devin in Windsurf |
| v3.0.x / v3.1.7 | 2026-06 | 更名为 Devin Desktop；Agent / Editor 模式切换平滑化 |
| v3.5.17 | — | ACC 命令面板重新设计；ACC 默认隐藏状态栏 |
| v3.6.21 / v3.6.22 | — | Agent Window 视觉刷新（Inter、胶囊 Tab）；侧栏右键菜单 / 分组 / 过滤；统一通知；权限快捷键；关闭最后一个 Tab 的行为 |
| v3.7.16 / v3.7.25 | — | 设置作为编辑器 Tab；标题栏左对齐；启动时用缓存预填充侧栏与 Board / List |
| v3.8.20 | — | 原地转换编辑器窗口；可拆窗；侧栏过滤排序改进 |
| v3.9.19 | 2026-09-08 | Inbox 列表批量归档；标题栏前进 / 后退 |
| v3.10.23 – v3.10.48 | 2026-09 | 后台 Transcript 内存有界；文件树跟随活动 Session；内存泄漏修复 |
| v3.11.212 | 2026-10-23 | New Agent Window：8 Session 并排、Files / Changes / Terminal、新快捷键、Enter 引导 / `Cmd+Enter` 排队 |
| v3.12.32 / v3.12.43 | 2026-11-08 / 09 | IDE 模式设置开 Tab；"Since last seen" 持久；Mark unread |
| v3.13.4 | 2026-11-17 | ACC Tab + 每 Tab 历史；本地 Session 移入后台进程 |
| v3.14.30819 – 30833 | 2026-11-17 – 20 | 后台 Tab 懒启动内嵌 VS Code；关闭 Tab 释放内存 |

**[INF]** 这条时间线说明两点：其一，Devin 的 Agent 表面是在五个月里通过约二十个版本逐步补齐的，许多条目是"修复切换后状态栏消失""关闭 Tab 后 Session 不再接收消息"这类一致性缺陷——这正是原设计 §13 列出的那类约束，说明它们在真实产品里确实会出错。其二，内存与流式渲染的有界化在多个版本反复出现，多 Session 并排的成本是真实的。

## 8. 对 LC 的启示

| 启示 | 依据 | 落到 LC 的做法 |
|---|---|---|
| 共用 Shell、原地切换 | `[CL v3.8.20]` | `DR-01`、`DR-02` |
| Tab 与 Session 生命周期分离 | `[CL v3.13.4]`、`[CL v3.12.32]` | `DR-06` |
| 资源在当前模式内打开，不强制切模式 | `[CL v3.12.32]` | `DR-06` 的"宿主能力矩阵" |
| "引导"与"排队"分开 | `[CL v3.11.212]` | 交互规格 §9.4 |
| 审批卡片：一次 / 本会话 / 永久 + 可编辑 | `[DOC permissions]` | 依赖 `CORE-REQ-07` |
| 通知默认关闭、每 Session 一条 | `[DOC acc]` | 交互规格 §14 |
| Agent 模式隐藏状态栏 | `[CL v3.5.17]` | `DR-01` |
| 启动先渲染缓存，再校正 | `[CL v3.7.25]` | 架构修订 `AR-09` |
| 后台 Tab 懒加载、关闭即释放 | `[CL v3.14.30819]`、`[CL v3.14.30833]` | 性能预算（验收 `AC-P`） |

不应照搬的部分：

1. **按 Agent 来源分组的侧栏**（Cloud / Local / ACP）。这是 Devin 多后端的产物；LC 只有本地 Core，一个分组维度就够了。
2. **8 个并排的固定上限**。原设计 §4.4 已正确指出应以窗口空间和性能为限。
3. **`Cmd+.`**。见 §6-9；并且在 VS Code 系编辑器里 `Cmd/Ctrl+.` 是 Quick Fix 的惯用键，将来 LC 有编辑器时会冲突。
4. **Inter 字体**。LC 的规范是系统字体 + PingFang SC（`docs/design-system.md` §9），更贴近"native-feeling"与中文优先。

## 9. 未能确认的事项与解除条件

| 事项 | 状态 | 原因 | 解除条件 |
|---|---|---|---|
| 26 个调查步骤中所有需要操作的步骤 | BLOCKED | 唯一运行中的 Devin 实例承载 Owner 的在线会话（本任务也运行在其中）；当前进程链无辅助功能权限，无法注入输入；即使有权限，注入输入会抢占 Owner 的指针与键盘 | `OD-16`：Owner 在空闲时授权一次受监督的操作窗口，或提供按 [DEVIN_INTERACTION_AUDIT.md](DEVIN_INTERACTION_AUDIT.md) 清单录制的屏幕录像 |
| IDE 视图的布局 | BLOCKED | 同上 | 同上 |
| Board / List 的列与卡片 | BLOCKED | 同上，且官方文档未描述 | 同上 |
| 所有动效的时长与曲线 | BLOCKED | 官方未公开；需要 60 fps 录屏逐帧测量 | 同上 |
| 不同窗口尺寸下的布局收敛 | BLOCKED | 需要调整窗口大小 | 同上 |
| `Cmd+.` 的真实行为 | BLOCKED | 需要按键 | 同上 |
| 云端 Session、Spaces、Automations、Review、Wiki | BLOCKED | 需要账号权限与云端环境；与 LC 的本地优先定位关系较弱 | 不建议投入 |
