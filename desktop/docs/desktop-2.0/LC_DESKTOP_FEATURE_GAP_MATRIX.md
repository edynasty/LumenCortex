# LC Desktop 2.0 功能差距矩阵

> 依据：[LC_DESKTOP_CURRENT_STATE_AUDIT.md](LC_DESKTOP_CURRENT_STATE_AUDIT.md)（`CS-` 编号）与 [DEVIN_PRODUCT_RESEARCH.md](DEVIN_PRODUCT_RESEARCH.md)。"钉住" = Core `v0.1.4`；"HEAD" = Core `ef10ca7`。

## 1. 读法

**差距类别**

| 类别 | 含义 | 需要谁 |
|---|---|---|
| **A** | 已具备，只需界面重组或小改 | Desktop 前端 |
| **B** | 前端新建，钉住版本即可完成，不需要任何 Core / 适配层新能力 | Desktop 前端 |
| **C** | Core 钉住版本已有能力，Desktop 适配层尚未桥接或界面未使用 | Desktop 适配层 + 前端 |
| **D** | 能力只在 Core HEAD，需先发布并升级钉住版本（`CORE-REQ-01`） | Core 发布 + Desktop |
| **E** | Core 两个版本都没有，需要新增公开能力 | Core 设计与实现 |
| **F** | 当前平台或架构不支持 | 架构决策 |
| **X** | 建议删除或推迟，理由见"说明" | — |

**阶段**（定义见 [LC_DESKTOP_IMPLEMENTATION_PLAN.md](LC_DESKTOP_IMPLEMENTATION_PLAN.md)）：`P1` 工作台基础；`P2` Agents 工作区；`P3` Core 升级与事件桥 v2；`P4` IDE-0 只读代码浏览；`P5` IDE-1 编辑；`P6` IDE-2 语言智能与调试；`P7` 打磨与验收；`—` 不排期。

## 2. 矩阵

### 2.1 Application Shell 与 Mode

| ID | 原设计条目 | Devin 依据 | Desktop 现状 | 钉住 | HEAD | 类别 | 所需工作 | 阶段 |
|---|---|---|---|---|---|---|---|---|
| G-01 | 统一 Shell（§2.1） | 原地切换 `[CL v3.8.20]` | `AppShell` 已是统一外壳（`CS-02`） | — | — | A | 在工具栏行加入模式选择器、导航、Tab 条 | P1 |
| G-02 | 尺寸表（§2.2） | 无官方数值 | 已有 Token：48 / 52 / 264 / 320 / 280（`CS-02`） | — | — | A | 沿用现值；新增状态栏高度 Token | P1 |
| G-03 | 拖动、双击复位、隐藏恢复、最小尺寸保护 | — | 全部已有（`ResizeHandle`、断点） | — | — | A | 无 | — |
| G-04 | 面板位置调整（§2.1"面板位置调整"、§5.6"重新定位"） | 未观察 | 无 | — | — | X | 推迟：固定拓扑已能覆盖常见布局；换位带来的状态组合与测试成本高 | — |
| G-05 | 布局按模式、按工作区分别保存（§2.4、§3.2） | — | 全局一份（`lcx-layout`） | — | — | B | 布局偏好改为 `按项目 × 按模式` | P1 |
| G-06 | Mode Selector（§2.4、3.1） | 标题行下拉 `[OBS-1]` | 无（`CS-03`） | — | — | B | 新建；快捷键另定（`OD-08`） | P1 |
| G-07 | Status Bar（§6.7） | ACC 默认隐藏 `[CL v3.5.17]` | 无；侧栏底部有运行状态 | 部分 | 部分 | B / E | 骨架为 B；Git 同步、诊断计数需 `CORE-REQ-05`、`CORE-REQ-06` | P4 |
| G-08 | Header 紧凑模式、窗口尺寸变化 | — | 已有 `compact` / `narrow` 两档 | — | — | A | Tab 条的溢出规则 | P1 |
| G-09 | Windows / Linux 窗口控制（§2.3） | — | 仅 macOS（`CS-20`） | — | — | F | `OD-12` | — |
| G-10 | 多窗口、多显示器（六、§5.6） | 可拆窗 `[CL v3.8.20]` | 单窗口（`CS-02`、`CS-21`） | — | — | F / C | 多窗口：`OD-13`；多显示器下恢复窗口位置：Wails API 已有，属 C | P7 |

### 2.2 Activity Bar 与 Sidebar

| ID | 原设计条目 | Devin 依据 | Desktop 现状 | 钉住 | HEAD | 类别 | 所需工作 | 阶段 |
|---|---|---|---|---|---|---|---|---|
| G-11 | Activity Bar 9 个入口（§2.5） | ACC 与 IDE 的图标集不同 `[OBS-1]` | Rail：5 页 + 插件 + 设置 | — | — | A | 改为"按模式的视图集 + 公共底部区"（`DR-03`） | P1 |
| G-12 | 点击区 ≥ 40 px、统一 Tooltip | — | 按钮 36×36；提示用原生 `title` | — | — | A | 按钮 40×40；改用 `Tooltip` 基础组件 | P1 |
| G-13 | 徽标（待审批数量） | — | 已有计数徽标 | 有 | 有 | A | 数据源改为"需要处理"的会话数 | P2 |
| G-14 | 视图排序、隐藏、右键菜单 | 未观察 | 仅插件入口可隐藏 | — | — | X | 推迟：固定 4–6 个视图时收益低 | — |
| G-15 | Sidebar 视图容器（§3.4） | — | 内容随页面切换 | — | — | A | 视图状态存入工作台 Store，不靠保持挂载 | P1 |
| G-16 | 会话搜索、状态过滤、排序 | 过滤 / 排序 / 分组 `[DOC acc]` | 有过滤输入框与分组 | 有 | 有 | A / B | 增加状态过滤与排序选项 | P2 |
| G-17 | 收藏（Favorites） | — | 已有"置顶"（Core 持久化） | 有 | 有 | A | 不新增概念，沿用"置顶" | — |
| G-18 | 右键菜单：重命名、归档、删除 | 右键菜单 `[CL v3.6.21]` | 行内"…"菜单已有这些动作 | 有 | 有 | B | 新建 `ContextMenu` 基础组件，复用同一动作表 | P1 |
| G-19 | 复制 Session、新建子会话 | Duplicate、child session `[DOC acc]` | 无（`CS-23`） | 无 | 无 | E | `CORE-REQ-09` | — |
| G-20 | Move to Workspace（§5.4） | — | 不可能（`CS-05`） | — | — | X | 删除 | — |
| G-21 | 按 Workspace 分组（§2.2、§5.3） | 按 workspace 分组 `[CL v3.11.212]` | 单项目 | — | — | F | 取决于 `OD-03` | — |

### 2.3 Workspace、Tab、Navigation

| ID | 原设计条目 | Devin 依据 | Desktop 现状 | 钉住 | HEAD | 类别 | 所需工作 | 阶段 |
|---|---|---|---|---|---|---|---|---|
| G-22 | Workspace 含多个 Project（§3.2） | Spaces、多根工作区 | 一次一个项目、一个 Engine（`CS-05`） | — | — | F | `OD-03` | — |
| G-23 | Workspace 创建 / 重命名 / 收藏 | — | 最近项目列表（8 个） | — | — | X | 在 Workspace = Project 的前提下无意义 | — |
| G-24 | Tab 类型与生命周期（§4.1） | ACC Tab `[CL v3.13.4]` | 无（`CS-01`） | — | — | B | 工作台 Store + Tab 条 | P1 |
| G-25 | Pin、Preview、Dirty、关闭、排序、溢出、右键 | 未保存标记 `[CL v3.13.4]` | 无 | — | — | B | Preview 只用于文件 / Diff / 搜索结果 | P1（Dirty：P5） |
| G-26 | 每 Tab 独立前进 / 后退（§3.3） | `[CL v3.13.4]` | 无 | — | — | B | 每 Tab 一个有界历史栈 | P1 |
| G-27 | 恢复最近关闭的 Tab | 未知 | 无 | — | — | B | 有界栈（20） | P1 |
| G-28 | Tab Group：Split Right（§4.4） | 最多 8 并排 `[CL v3.11.212]` | 无；选中会话的运行时状态只有一份（`CS-14`） | — | — | B | 每可见会话一份有界状态；上限按宽度计算 | P2 |
| G-29 | Split Down、Maximize、Move to Group | — | 无 | — | — | X | 推迟到 IDE 编辑阶段之后 | — |
| G-30 | Tab 持久化与恢复（§4.5） | 启动先用缓存 `[CL v3.7.25]` | 无 | — | — | B | 每项目一份、带版本号、恢复时校验资源 | P1 |
| G-31 | Dirty 状态的恢复策略 | — | 无 | — | — | X / E | 2.0 不做 Hot Exit；退出时提示（`OD-15`） | P5 |
| G-32 | 统一快捷键注册、可配置（1.2、§14） | — | 两处硬编码监听（`CS` §2） | — | — | B | 命令注册表 + 键位表 + 上下文；自定义界面后置 | P1（自定义：P7） |
| G-33 | `⌘W` 关闭 Tab | `[CL v3.6.21]` | `⌘W` = 隐藏窗口（原生菜单） | — | — | B | 改原生菜单与契约（`OD-09`） | P1 |

### 2.4 Agents 工作区

| ID | 原设计条目 | Devin 依据 | Desktop 现状 | 钉住 | HEAD | 类别 | 所需工作 | 阶段 |
|---|---|---|---|---|---|---|---|---|
| G-34 | Command Center 首页（§5.1） | ACC 为默认表面 | 默认是新建任务页；规范禁止"dashboard-first" | 有 | 有 | B | Composer 优先的首页（`OD-02`） | P2 |
| G-35 | Board 视图（§5.2） | 看板存在；列与拖动无官方描述 | 无 | 部分 | 有 | B / D | 列由 Core 状态派生；钉住版本可做 5 列，暂停类状态需 HEAD | P2 / P3 |
| G-36 | 拖动卡片改变状态 | 无依据 | 无 | — | — | X | 删除，改为卡片上的显式动作（`DR-08`） | — |
| G-37 | List 视图：过滤、排序、搜索 | `[CL v3.9.19]` | 侧栏有分组列表 | 有 | 有 | B | 表格式列表 | P2 |
| G-38 | 多选批量操作 | 批量归档 `[CL v3.9.19]` | 无 | 有（归档） | 有 | B | 批量归档 / 取消归档；批量删除不做（Worktree 安全检查逐项进行） | P2 |
| G-39 | 卡片字段：当前任务、当前工具 | — | 任务简述来自 Task State | 部分 | 有 | C / D | 钉住：任务简述；当前工具需 `HubAgent.CurrentTool` | P2 / P3 |
| G-40 | 卡片字段：待审批、分支、变更摘要 | — | 各有独立接口 | 有 | 有 | C | 仅对可见卡片懒取、缓存 | P2 |
| G-41 | Session Workspace 主体（§5.5） | — | 已实现（会话视图、Composer、审批卡片、执行任务） | 有 | 有 | A | 放入 Tab | P1 |
| G-42 | Composer：文件 / 目录引用 | 拖入生成 chip `[CL v3.12.43]` | 有上下文附件（文件、目录选择器） | 有 | 有 | A / C | 增加拖放（Wails `OnFileDrop`） | P2 |
| G-43 | Composer：代码引用、终端输出引用、Diff 引用 | `Cmd/Ctrl+L` | 无 | 有（作为文本） | 有 | B | "引用到 Composer"统一动作 | P2（终端）/ P4（代码） |
| G-44 | Composer：图片 | — | 无 | 无 | 无 | E | `CORE-REQ-11` | — |
| G-45 | Composer：Tool / MCP 引用 | MCP 可 @ 提及 `[CL v3.11.212]` | 无 | 未核实 | 未核实 | UNKNOWN | 需确认 Core 是否接受结构化的工具引用 | — |
| G-46 | 运行中排队消息，可编辑可撤销 | Enter 引导、`Cmd+Enter` 排队 | 无 | 无 | 引导有；排队可在客户端实现 | D / B | 引导：`SteerAgent`；排队：客户端延迟发送，明确标注未提交 | P3 / P2 |
| G-47 | Task Timeline（§5.6） | — | 有界事件尾巴（180），重载即丢 | 内存事件 | 持久时间线 | D | `GetExecutionTimeline` | P3 |
| G-48 | 审批卡片（工作流闸门、委派提案） | — | 已实现 | 有 | 有 | A | 汇总到"需要处理" | P2 |
| G-49 | 命令审批：一次 / 本会话 / 永久、可编辑 | `[DOC permissions]` | 无（`CS-18`） | 无 | 无 | E | `CORE-REQ-07` | — |
| G-50 | 暂停 / 继续 / 单步 / 重试 / 交接 | — | 只有停止与继续 | 无 | 有（Hub 动词） | D | Hub 适配 | P3 |
| G-51 | 通知中心、系统通知（1.2） | `[DOC acc]` | 无；有朗读区播报 | 事件有 | 有 `attention.updated` | C | Wails `SendNotification`；默认关闭 | P2 |

### 2.5 Inspector

| ID | 原设计条目 | Devin 依据 | Desktop 现状 | 钉住 | HEAD | 类别 | 所需工作 | 阶段 |
|---|---|---|---|---|---|---|---|---|
| G-52 | 按当前对象切换内容（§3.5） | — | 固定跟随选中会话 | — | — | B | Inspector 主体协议 + 提供者注册 | P2 |
| G-53 | 主体：Session、Project | — | 已有（任务、运行设置、窗口、检查） | 有 | 有 | A | 归并为 ≤5 个分页 | P2 |
| G-54 | 主体：Task（父子、依赖） | — | 子 Agent 树、执行任务 | 部分 | 有（Hub 任务图） | C / D | — | P2 / P3 |
| G-55 | 主体：Tool Call（参数、结果、耗时、审批） | — | 消息里有工具调用与结果 | 部分 | 有 `GetRuntimeEventDetails` | A / D | 耗时需事件时间戳 | P2 / P3 |
| G-56 | 主体：File（来源、修改者、Diff） | — | 无 | Git Diff | `edit.committed`、`EditDiff` | D | 归属需 HEAD 的编辑事件 | P5 |
| G-57 | 主体：Debug Session | — | 无 | 无 | 有 | D | — | P6 |
| G-58 | Agent Inspector 的 Memory、Diagnostics（§5.7） | — | 无 | 无 | 有 | D | — | P3 |

### 2.6 IDE 工作区

| ID | 原设计条目 | Devin 依据 | Desktop 现状 | 钉住 | HEAD | 类别 | 所需工作 | 阶段 |
|---|---|---|---|---|---|---|---|---|
| G-59 | Explorer：文件树、Git 状态、复制路径、过滤、隐藏文件 | Files 视图 | 懒加载文件树、复制路径、Finder | `ListDir`、`GitStatus` | 同 | A / C | 移入侧栏；叠加 Git 状态；方向键导航 | P4 |
| G-60 | Explorer：新建、删除、重命名、拖动 | — | 无 | 无 | 无 | E | `CORE-REQ-02` | P5 |
| G-61 | Explorer：多项目树 | 多根工作区 | 无 | — | — | F | `OD-03` | — |
| G-62 | Explorer：外部修改监听 | — | 无（`CS-10`） | 无 | 修订比对 | D / E | 先用聚焦时比对 `FileRevision`；监听为 `CORE-REQ-03` | P5 |
| G-63 | 文件预览 / 只读查看 | PDF、CSV、Markdown 预览 | 无 | 无 | 无 | E | `CORE-REQ-02` 的读取部分 | P4 |
| G-64 | Search：文件名、全文 | `Cmd+Shift+F` | 桥接已有、无界面（`CS-19`） | 有（字面量） | 同 | C | 搜索视图 + 结果预览 + 跳转 | P4 |
| G-65 | Search：正则、大小写、Glob、排除 | — | 无 | 无 | 无 | E | `CORE-REQ-04` | P4 之后 |
| G-66 | Editor：语法高亮、多 Tab、Dirty、保存 | 保存 `Cmd+S` | 无（`CS-06`） | 无 | 修订机制有、宿主入口无 | E | 编辑器选型（`EXP-3`、`OD-05`）+ `CORE-REQ-02` | P5 |
| G-67 | Editor：Hover、定义、引用、符号 | — | 无 | Core 有、未桥接（`CS-07`） | 同 | C | 桥接 6 个 LSP 查询 | P4（只读查看器即可用） |
| G-68 | Editor：补全、代码动作、格式化、内联诊断 | code actions、rename | 无 | 无 | 无 | E | `CORE-REQ-06`（`OD-06`） | P6 |
| G-69 | Editor：Rename Symbol | rename | 无 | `LSPRename` 有、未桥接 | 同 | C | 桥接 + 预览改动 | P6 |
| G-70 | Editor：Diff Editor | — | 自绘只读 Diff | — | — | A / B | 只读沿用；可编辑 Diff 随编辑器 | P4 / P5 |
| G-71 | Editor：多编辑器分组 | — | 无 | — | — | B | 复用 Tab Group | P5 |
| G-72 | Agent Chat 右侧常驻面板（§6.5） | IDE 的 Agent 面板 | Inspector 槽可承载；会话组件已存在 | 有 | 有 | A / B | 同一会话组件的紧凑布局，不做第二套 | P4 |
| G-73 | Bottom Panel：多终端 | add-tab 开终端 | 1 个 xterm；Go 侧支持 8 个 | — | — | B | 终端 Tab 化 | P4 |
| G-74 | Bottom Panel：Problems | Problems 面板 | 按文件取诊断 | 按文件 | 按文件 | C / E | 已打开文件的诊断为 C；全工作区订阅为 `CORE-REQ-06` | P4 / P6 |
| G-75 | Bottom Panel：Output、Logs | — | 无 | 无 | `DiagnosticLogs`、`JobOutput` | D | 合并为一个 Output，按通道切换 | P3 |
| G-76 | Bottom Panel：Debug Console | — | 无 | 无 | `dap.output` | D | — | P6 |
| G-77 | 终端选中内容发送给 Agent | `Cmd/Ctrl+L` | 无 | — | — | B | xterm 选区 → Composer 引用 | P2 |

### 2.7 Source Control 与 Diff Review

| ID | 原设计条目 | Devin 依据 | Desktop 现状 | 钉住 | HEAD | 类别 | 所需工作 | 阶段 |
|---|---|---|---|---|---|---|---|---|
| G-78 | 变更、暂存、提交、推送（§7.1） | — | 已实现（主工作区 + 会话 Worktree） | 有 | 有 | A | 移入 IDE 模式侧栏 | P4 |
| G-79 | 分支、拉取、合并状态、同步状态 | — | 无 | 无 | 无 | E | `CORE-REQ-05` | — |
| G-80 | 区分 Agent / User / External / Git 变更（§7.2） | — | 只能靠 Worktree 隔离区分"哪个会话" | 无 | `edit.committed` 带 Session / Run | D + E | Agent 变更：HEAD；用户变更：编辑器经 Core 写入（`CORE-REQ-02`）；外部变更：修订不匹配 | P5 |
| G-81 | 文件级 Accept / Reject / Revert（§7.3） | — | 暂存 / 还原 / 应用 Worktree | 有 | 有 | A | 明确每个动作的目标与撤销（`DR-12`） | P4 |
| G-82 | Hunk 级接受 / 拒绝 | diff zones（默认关闭） | 无 | 无 | 无 | E | `CORE-REQ-05` | — |
| G-83 | "自上次查看以来"的变更范围 | "Since last seen" | 无 | 无 | 编辑事件 + 游标 | D | 每会话记录上次查看的游标 | P5 |
| G-84 | Open in Editor、Jump to Source | — | 无 | — | — | B | 依赖文件查看器 | P4 |

### 2.8 Debug

| ID | 原设计条目 | Devin 依据 | Desktop 现状 | 钉住 | HEAD | 类别 | 所需工作 | 阶段 |
|---|---|---|---|---|---|---|---|---|
| G-85 | 程序调试：断点、调用栈、变量、控制（§8.1） | 继承自 IDE | 无 | 无 | 有（`CS-08`） | D | 适配层 + 界面；断点槽位需编辑器 | P6 |
| G-86 | Watch、Debug Console 求值 | — | 无 | 无 | `DebugEvaluate`（需授权） | D | 授权开关界面 | P6 |
| G-87 | Agent 执行调试：状态、断点、单步（§8.1） | Devin 无公开对应物 | 无 | 无 | 有（`CS-08`） | D | 不依赖编辑器，可先于程序调试交付 | P3 |
| G-88 | 调试会话的所有权与接管 | — | 无 | 无 | `Owner`、`DebugTakeover` | D | 原设计未涉及，需补充界面（`DR-13`） | P6 |

### 2.9 Settings

| ID | 原设计条目 | Devin 依据 | Desktop 现状 | 钉住 | HEAD | 类别 | 所需工作 | 阶段 |
|---|---|---|---|---|---|---|---|---|
| G-89 | Settings 作为 Tab（§3.6） | `[CL v3.7.16]`、`[CL v3.12.32]` | Sheet，8 个面板 | — | — | A | 现有面板迁入 Tab 页 | P1 |
| G-90 | 设置搜索 | 定制面板搜索 `[CL v3.7.16]` | 无 | — | — | B | 设置项注册表（标题、关键字、所在面板） | P1 |
| G-91 | Personal：General、Appearance | Appearance 字体 | 语言、主题已有 | — | — | A | — | P1 |
| G-92 | Personal：Keyboard Shortcuts | 快捷键页 | 无 | — | — | B | 先只读列表，后可编辑 | P1 / P7 |
| G-93 | Personal：Notifications | 通知开关 | 无 | — | — | C | 随 G-51 | P2 |
| G-94 | Workspace：Editor、Files | — | 无 | — | — | B | 随编辑器 | P5 |
| G-95 | Workspace：Terminal、Layout | — | 无 | — | — | B | 字号、回滚行数、恢复默认布局 | P4 |
| G-96 | Agents：Models、Providers、Runtime、Sessions | — | 模型 / Provider / 并发 / Agent 目录已有 | 有 | 有 | A | 现有 Agent 页并入 | P1 |
| G-97 | Cognitive：Memory、Context、Learning、Evidence、Retrieval | — | 上下文页、认知图快照 | 部分 | 有 | D | 钉住版本只显示已有的上下文页；其余等 HEAD | P3 |
| G-98 | Tools & Security：Tools、MCP、Permissions | — | 已有 | 有 | 有 | A | — | P1 |
| G-99 | Tools & Security：Approvals、Sandbox | — | 无 | 无 | 部分（`ApproveChecks`、沙箱选项） | D / E | 命令审批规则：`CORE-REQ-07` | — |
| G-100 | Integrations：Git、Plugins、Connections | — | 插件已有 | 有 | 有 | A | — | P1 |
| G-101 | Advanced：Storage、Diagnostics、Logs | — | 关于页有构建信息 | 无 | 有 | D | — | P3 |
| G-102 | 每项声明：默认值、作用域、校验、生效时机、恢复默认 | — | 分散在各面板 | — | — | B | 设置项描述符（交互规格 §15） | P1 |
| G-103 | 四级作用域 Global > Project > Workspace > Session | — | 实际三层 + 本机偏好（`CS-13`） | — | — | X | 改为三层 + 本机偏好 | — |

### 2.10 Motion、Tokens、Events、Persistence、A11y、Performance

| ID | 原设计条目 | Desktop 现状 | 类别 | 所需工作 | 阶段 |
|---|---|---|---|---|---|
| G-104 | Motion System（§10） | 已有 5 个时长、3 条缓动、减少动态效果 | A | 新场景映射到现有 Token；不加 280 ms | P1 起随功能 |
| G-105 | Design Tokens（§11） | 已有 | A | 增补 Tab、状态栏、编辑器、拖放相关 Token | 随功能 |
| G-106 | 统一事件模型（§5.3、§12） | 提示式事件 + 权威读取（`CS-12`） | D | 采用 Core HEAD 的信封与游标，不新建 `DesktopEvent` | P3 |
| G-107 | 多窗口订阅 | 单窗口 | F | 不适用 | — |
| G-108 | UI 状态可从可靠数据源重建（§12） | 是（现原则） | A | 工作台状态恢复时逐项校验 | P1 |
| G-109 | 完整键盘导航、F6 区域循环 | 部分 | B | Tab 条、树、分屏的键盘模型 | P1 起 |
| G-110 | 高对比度、减少动态效果、不只靠颜色 | 已有 | A | 新组件沿用 | 随功能 |
| G-111 | 长 Transcript 虚拟化或分段加载（§15） | 分页加载（`MessagePage`、"加载更早"） | A | 多会话并排时每会话有界 | P2 |
| G-112 | 大文件列表虚拟化 | 文件树懒加载；无虚拟列表 | B | 搜索结果、列表视图需要虚拟列表基础组件 | P2 / P4 |
| G-113 | 性能指标的测量方式 | 视觉测试仅 Chromium（`CS-24`） | B | 在打包应用内测量的方法与脚本 | P7（方法在 P1 定） |

## 3. 需要 Core 提供的能力（`CORE-REQ`）

| ID | 能力 | 触发它的差距 | 现有基础 | 必要性 |
|---|---|---|---|---|
| CORE-REQ-01 | **发布一个包含 HEAD 能力的 Core 版本**（改版本常量、打 Tag），供 Desktop 钉住 | 所有含 D 的行（23 项，其中 19 项以 D 为主类别） | HEAD 已有实现与测试 | P3 的前置条件；越早越好 |
| CORE-REQ-02 | 宿主文件内容 API：读（内容 + 修订 + 行尾 / BOM / 大小 / 是否二进制，受 4 MiB 上限约束）；写（经 `editing.Engine.Commit`，带 `BaseRev` 与"用户"身份）；新建、重命名、删除、建目录 | G-60、G-63、G-66、G-80 | HEAD 的编辑引擎与修订 | IDE-0（读）与 IDE-1（写）的前置条件 |
| CORE-REQ-03 | 工作区文件变化通知（外部修改） | G-62 | HEAD 的 `FileRevision` 可做比对 | 可后置；先用比对替代 |
| CORE-REQ-04 | `SearchText` 选项：正则、大小写、整词、包含 / 排除 Glob、上下文行 | G-65 | 现为 `rg --fixed-strings` | 中 |
| CORE-REQ-05 | Git 扩展：当前分支与领先 / 落后、获取 / 拉取、分支列表与切换、合并状态、按 Hunk 应用 | G-07、G-79、G-82 | 现有 7 个 Git 操作 | 中；Hunk 级为低 |
| CORE-REQ-06 | 面向编辑器的 LSP：未保存缓冲区同步、补全、签名帮助、代码动作、格式化、工作区诊断订阅 | G-68、G-74、G-07 | 现有查询式 LSP 管理器 | IDE-2 的前置条件；架构选择见 `OD-06` |
| CORE-REQ-07 | 交互式工具审批：按命令 / 路径 / URL 的 Allow / Ask / Deny 规则；持久的待审批状态；带范围与可修改参数的回应 | G-49、G-99 | 工作流闸门的持久挂起模型、工具黑名单、策略档位 | 原设计验收场景 13–14 的前置条件 |
| CORE-REQ-08 | 已排队引导指令的撤销与修改 | G-46 | `SteerAgent`（只有入队） | 低；本轮未核实 HEAD 是否已支持 |
| CORE-REQ-09 | 会话复制（分叉）；用户发起的子会话 | G-19 | 委派提案机制 | 低 |
| CORE-REQ-10 | 进程外的运行时宿主，使运行在 Desktop 退出后继续，并可被重新连接 | 原设计验收场景 20 的字面含义 | 跨进程运行锁（`ErrRunHeld`）已区分"在别处运行" | 架构级，见 `OD-04` |
| CORE-REQ-11 | 协议层的图片输入 | G-44 | 无 | 低 |

## 4. Desktop 适配层工作（`ADP`）

| ID | 工作 | 依赖 | 阶段 |
|---|---|---|---|
| ADP-01 | 升级 Core 钉住版本；修复 `LSPStatus` 适配（多服务器）；跑通全部后端测试 | CORE-REQ-01 | P3 |
| ADP-02 | 事件桥 v2：按会话订阅、游标补读、快照、缺口修复；保留全局提示通道 | ADP-01 | P3 |
| ADP-03 | Hub 适配：`View`、`Command`、`SteerAgent` | ADP-01 | P3 |
| ADP-04 | 桥接 Core 已有的 LSP 查询：Hover、定义、引用、文档符号、工作区符号、重命名 | 无（钉住版本即可） | P4 |
| ADP-05 | 调试适配：程序调试与 Agent 调试两组 API 及其事件 | ADP-01 | P3（Agent）/ P6（程序） |
| ADP-06 | 编辑适配：`FileRevision`、`EditDiff`、写租约列表；文件内容 API | ADP-01、CORE-REQ-02 | P4 / P5 |
| ADP-07 | 原生菜单改造：关闭 Tab、重新打开已关闭的 Tab、切换模式、前进 / 后退、命令面板别名 | 无 | P1 |
| ADP-08 | 系统通知 | 无 | P2 |
| ADP-09 | 窗口位置与尺寸的保存与恢复（多显示器校验） | 无 | P7 |
| ADP-10 | 诊断、存储信息、认知状态等只读接口 | ADP-01 | P3 |
| ADP-11 | 多 Engine（多项目并行） | `OD-03` 批准 | — |

**重要**：`ADP-02`、`ADP-03`、`ADP-05`、`ADP-06` 在未合入 `main` 的分支 `integ/harness-final-desktop-20261111` 上已有实现（`CS-25`）。上表的"工作"对这四项而言是"整合该分支并补齐差额"，不是从零实现。

每个新增的 Wails 方法都必须同时具备：Go 实现、类型化的桥接方法、TypeScript 类型、非平凡行为的后端测试（Desktop `AGENTS.md` "Mandatory Go/backend rules"）。

## 5. 统计

| 类别 | 条目数（按主类别计） | 含义 |
|---|---|---|
| A（已具备） | 30 | 约四分之一的设计条目只需重组现有界面 |
| B（前端新建） | 30 | Tab、模式、导航、命令 / 键位、布局持久化、看板 / 列表等 |
| C（桥接已有能力） | 9 | 搜索界面、LSP 查询、通知、拖入文件等 |
| D（需 Core HEAD） | 19 | 事件、时间线、Hub、调试、认知、诊断、变更归属 |
| E（需 Core 新能力） | 10 | 文件读写、编辑器语言智能、命令审批、Git 扩展等 |
| F（平台 / 架构不支持） | 6 | 多窗口、多项目、跨平台 |
| X（删除或推迟） | 8 | 见各行说明 |
| UNKNOWN | 1 | G-45 |

共 113 行。混合类别的行按其首要类别计入（含 E 的行共 16 项）；数字用于把握比例，不是工作量估计。

**读这张表得到的三个判断**

1. **不依赖任何 Core 变更就能交付的部分（A + B + C，约 60%）集中在 Shell、Tab、Agents 工作区、Settings**。这部分可以立即开始，并且本身就构成一个比现状完整得多的版本。
2. **IDE 的核心（编辑、语言智能）全部落在 E 类**，即 Core 目前没有、需要新设计的能力。原设计把 "Core Integration" 排在 IDE 之后（Phase 4 在 Phase 3 之后），顺序应当反过来。
3. **D 类全部被一件事阻塞：Core 发版。** 它不需要新开发，只需要发布流程与一次适配。
