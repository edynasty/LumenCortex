# LumenCortex Desktop 2.0 完整信息架构（Carbon Review）

> 本文件独立定义 LumenCortex Desktop 2.0 的对象模型、11 大界面结构域、空间几何拓扑、4 档响应式断点规则以及跨透镜持久化 Schema，全部受 Go Core 单一事实来源约束。

---

## 1. 领域对象与层级关系（Object Hierarchy）

```mermaid
flowchart TD
  APP["Application (单窗口 macOS Wails 宿主)"]
  LOCAL_PREF["本机界面偏好 (Theme · Density · Layout · Tab Sets)"]
  PROJ["Project (单一打开仓库 · Go Engine 实例)"]
  CONF_G["Global Config (UserConfigDir/lumencortex.json)"]
  CONF_P["Project Config (repo/lumencortex.json · 受 Trust 门控)"]

  CHK_M["Main Checkout (主工作区)"]
  CHK_W["Session Worktree Checkout (ADR-0005 隔离工作树)"]

  SES["Agent Session (SQLite 持久化 · RunLock 保护)"]
  HUB["Hub Worker Tree (父子会话 · Task Leases)"]
  TS["TaskState (Goal · WorkUnits · Checks · Delivery · Progress)"]
  COG["Cognitive Layer (ContextGraph · Notes · Assertions · Experience)"]
  EDIT["Editing Engine (FileRevision CAS · EditDiff · WriteLeases)"]
  DEV["IDE Tools (CodeMirror Buffers · LSP · Dual Debug · Multi-PTY)"]

  APP --> LOCAL_PREF
  APP --> PROJ
  PROJ --> CONF_G
  PROJ --> CONF_P
  PROJ --> CHK_M
  PROJ --> CHK_W
  PROJ --> SES
  SES --> HUB
  SES --> TS
  SES --> COG
  CHK_M --> EDIT
  CHK_W --> EDIT
  CHK_M --> DEV
  CHK_W --> DEV
```

**关键架构约束**：
- **Workspace = Project（单项目引擎边界）**：Desktop 2.0 不做多项目同开；切换项目触发受 Running-Guard 保护的 `OpenWorkspace`，彻底卸载旧项目的 Engine、WriteLease 状态与未提交设置草稿，从工作台 Store 恢复目标项目的 Tab 与布局。
- **Checkout 作为 IDE 透镜的一等上下文锚点**：所有文件树、全文搜索、Git 变更、LSP 诊断、终端工作目录均显式绑定到一个 `CheckoutRef`（`"main"` 或某隔离会话的 `sessionId` worktree）。

---

## 2. Application Shell 空间拓扑图（`1440 × 900` 标准参考视口）

```text
┌─ Title Deck (42px, data-chrome="mac-inset") ───────────────────────────────────────────────────────────────────────────┐
│ [● ● ● 76px] [侧栏⌘B] [Agents｜IDE (⌘E)] [←][→] │ [🏠 任务台][💬 auth修复 ×][⚙ 设置 ×][＋][▾]  ··拖拽保留≥96px·· │ [2运行·1待批] [⌘K] [🔔] [⌃`] [⌘I] │
├───┬──────────────────┬─────────────────────────────────────────────────────────┬───────────────────────────────────────┤
│   │ Sidebar (260px)  │ Primary Workspace (flex: 1, min 460px)                  │ Contextual Inspector / Co-Pilot       │
│ A │ 200px ~ 420px    │ ┌─ PageBar / SplitBar (36px / 28px, 按需渲染) ────────┐ │ (328px, range 280px ~ 520px)          │
│ c │                  │ │ Checkout Pill · 父子面包屑      [停止] [对话｜变更]   │ │                                       │
│ t │ (按 Lens 自动切  │ ├───────────────────────────┬───────────────────────────┤ │ Agents 透镜:                           │
│ i │  换导航内容，宽  │ │ Primary Pane              │ Companion Split (可选 ⌘\) │ │   Subject: Session / WorkUnit /       │
│ v │  度按 Project×   │ │ (当前活动 Tab 内容)       │ (独立 28px 轻量头 · 无    │ │   ToolCall / Cognitive / File         │
│ i │  Lens 独立持久化)│ │                           │  第二行 Tab 条)           │ │   [Task|Files|Context|Checks|Run]     │
│ t │                  │ │                           │                           │ │                                       │
│ y │                  │ │                           │                           │ │ IDE 透镜:                              │
│   │                  │ │                           │                           │ │   与 Active Checkout 系留的           │
│ R │                  │ │                           │                           │ │   Live Agent Co-Pilot + Lease 状态    │
│ a │                  │ ├───────────────────────────┴───────────────────────────┤ │                                       │
│ i │                  │ │ Bottom Panel Host (240px, range 140px ~ max)          │ │                                       │
│ l │                  │ │ [Terminal (PTY 1..8)] [Problems] [Output] [Debug]     │ │                                       │
│   │                  │ └───────────────────────────────────────────────────────┘ │                                       │
│48 │                  │                                                           │                                       │
├───┴──────────────────┴─────────────────────────────────────────────────────────┴───────────────────────────────────────┤
│ Status Strip (24px)  ● Core 就绪 │ wt/fix-auth (Session #12) │ 1 WriteLease     │ Checks 3/4 · LSP Go · UTF-8 · Ln 42:8 │
└────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────┘
```

---

## 2.5 前端模块与 Shell 组件树（Mermaid Component Tree）

```mermaid
flowchart TD
  APP["AppRoot (主题 · 文案 · 能力探测 Capabilities)"]
  SHELL["CarbonAppShell (42px Title Deck · 48px Rail · 24px Status Strip)"]
  DECK["TitleDeck (拖拽保留 ≥96px · FocusPulse · 通知铃铛 · ⌘K)"]
  LENS_SW["LensSwitcher (Agents｜IDE ⌘E)"]
  TABS["TabStrip (分透镜 Tab 集 · Preview · 溢出检索 · 指针拖拽)"]
  RAIL["ActivityRail (48px 按透镜切上区视图 · 插件 · 设置)"]
  SIDEBAR["SidebarHost (260px · 200-420px · <880px 降级 Drawer)"]
  MAIN["MainCanvas (Primary Pane + ⌘\\ Companion Split)"]
  PAGEBAR["PageBar (36px · 仅会话 Tab 显示)"]
  INSP["InspectorHost (328px Subject Protocol / IDE Co-Pilot)"]
  BOTTOM["BottomPanelHost (多 PTY 终端 · 问题 · 输出 · 调试控制台)"]
  STATUS["StatusStrip (24px Core状态 · Checkout系留 · Lease · LSP/Check)"]

  APP --> SHELL
  SHELL --> DECK
  SHELL --> RAIL
  SHELL --> SIDEBAR
  SHELL --> MAIN
  SHELL --> INSP
  SHELL --> BOTTOM
  SHELL --> STATUS
  DECK --> LENS_SW
  DECK --> TABS
  MAIN --> PAGEBAR
```

---

## 3. 11 大结构域详细规格

| # | 结构域 | 职责与核心设计决策 | 尺寸与位置约束 |
|---|---|---|---|
| **1** | **Application Shell** | 固定外框拓扑；面板过渡由 CSS `@property` 驱动但不做多屏换位；所有面板共享同一套语义材质层级（`Window Ground → Sheet → Card → Float`）。 | `MinWindow: 560×540`；`--pane-gap: 6px` |
| **2** | **Navigation** | 分层确定性导航：① 左侧 `Activity Rail` 决定语义领域；② `Title Deck` 上 `Agents｜IDE` 决定观察透镜；③ 每个 Tab 持有独立有界栈（`≤50` 步），工具栏 `⌘[` / `⌘]` 驱动活动 Tab 内位置回退；④ `IDE` 模式下额外维护跨文件光标跳转历史。 | 历史栈上限 50；持久化保留游标前 15 + 后 5 步 |
| **3** | **Header / Title Deck** | 合并原系统标题栏、窗口拖拽区、透镜开关、全局前进/后退、Workbench Tab Strip 与全局浮层触发器为**唯一 `42px` 顶行**。**硬性不变量**：Tab 条与右端工具区之间必须锁定 `flex: 1 0 var(--drag-reserve-min)`（宽屏 `96px`、窄屏 `48px`），确保任何时候都能流畅拖动窗口。 | 高 `42px`（`mac-inset`）；左红绿灯留白 `76px` |
| **4** | **Activity Bar (Rail)** | **按透镜映射的纯导航导轨**，绝不显示未实现的灰色占位图标。**Agents 透镜（4项）**：任务台(`home`) · 会话与编排(`sessions`) · 认知图谱(`context`) · 变更交付(`review`)；**IDE 透镜（5项）**：资源管理器(`explorer`) · 全局搜索(`search`) · 源代码管理(`scm`) · 统一调试(`debug`) · 认知透视(`context`)。底部固定：**Pinned Core Plugins** + **Settings (`⌘,`)**。不再把 `Agents` 配置页放在导轨上（收编进 Settings）。 | 宽 `48px`；按钮 `36×36`；垂直间距 `4px`；左侧 `2.5px` 指示条 |
| **5** | **Sidebar** | 上下文视图宿主，内容严格随 `(Lens, ActivityView)` 切换。Agents 模式下承载：项目切换头 + `新建任务` + 筛选条 + 分组会话树（需要关注 / 运行中 / 置顶 / 最近 / 已归档，子会话缩进挂载）；IDE 模式下承载 Explorer 文件树、Search 查询树、SCM 改动列表、Debug 调用栈或 Cognitive 检索列表。 | 默认 `260px`（`200px–420px`）；`<880px` 降级为左抽屉 |
| **6** | **Tab Bar** | 置于 Title Deck 内的**圆角精雕矩形 Tab（`8px` 圆角，非 `999px` 大胶囊）**。**按透镜维护两套独立 Tab 集（`agentsTabs` / `ideTabs`）**，永不混杂。支持 Pin、溢出下拉（带模糊搜索框）、右键菜单、指针拖拽排序及移入伴随分屏、延迟重排防误关闭。IDE 模式额外支持单槽 Preview Tab（斜体标题）。 | 高 `28px`；宽 `96–200px`（活动态最小 `112px`，固定态最多显示 8 字） |
| **7** | **Main Workspace** | **1 主视图 + 可选 1 伴随分屏（Companion Split `⌘\`）**。伴随分屏仅在窗口 `≥1040px` 可用，顶部仅有 `28px` 极简上下文条（标题 + 交换 `⇄` + 升级为主 Tab `↗` + 关闭 `×`），解决 `Session + Diff`、`Code + Code`、`Session A + B` 并排，**无需新增第二行完整 Tab 条**。当活动对象为会话时，主区顶部渲染 `36px` `PageBar`（父子面包屑 · 运行工作树药丸 · 停止/继续 · `对话｜变更｜时间线`）。 | 主面板最小宽 `460px`（分屏时单侧最小 `380px`） |
| **8** | **Auxiliary Panel** | 复用单一右侧 Sheet。**Agents 透镜**：由 **Inspector Subject Protocol** 驱动，自动跟随主区当前点击的 `Session`、`WorkUnit`、`ToolCall`、`File` 或 `CognitiveNode`（可点击图钉钉住主体）；分页精简为 5 项（`任务 · 文件与租约 · 上下文窗口 · 检查 · 运行控制`）。**IDE 透镜**：直接切换为绑定当前 Checkout 的 **Agent Co-Pilot** 面板（可随时折叠）。 | 默认 `328px`（`280px–520px`）；`<1240px` 降级为右抽屉 |
| **9** | **Bottom Panel** | 多功能底栏宿主，贯穿 Main Workspace 下方（或全宽视分屏）。内置 4 个可切换页签：**终端（支持 ≤8 个多 PTY 实例切换）** · **问题（Core LSP 诊断汇总）** · **输出（运行时/构建/Hook 日志）** · **调试控制台（DAP REPL）**。Agents 透镜默认收起，打开一次后保活不销毁 PTY。 | 默认 `240px`（`140px ~ calc(100% - 180px)`）；支持一键最大化 |
| **10** | **Status Bar** | 固定 `24px` 极安静底部遥测带，**在两种透镜下均常驻**（解决 Agents 模式下状态栏时隐时现的跳跃感，但内容密度随透镜裁剪）。左侧：`Core 健康状态点` + `Active Checkout / Worktree 系留徽标` + `活跃 WriteLease 计数`；右侧：`LSP 就绪状态` + `Check 验证通过率` + `当前会话默认模型` + （IDE 独有）`Ln:Col / 缩进 / 编码`。 | 高 `24px`；字号 `11px` `tabular-nums` |
| **11** | **Settings** | **双宿主单例**：已打开项目时作为主区普通 Tab 在当前透镜打开（不强制切模式）；欢迎页无项目时退化为 `920×640` 模态 Sheet。内置 6 大领域分类 + `⌘F` 全局设置项即时检索 + 4 级作用域标签（`本机 / 全局 / 项目 / 会话`）+ 显式草稿保存栏。 | 内容列最大宽 `760px`（Provider 表格式配置允许放宽至 `960px`） |

---

## 4. 四档强制宽度断点适配矩阵（1440 / 1180 / 820 / 560 px）

Desktop `AGENTS.md` 强制要求所有界面在 `1440`、`1180`、`820`、`560` px 四个宽度下完全可用。Carbon 规格明确每个宽度下的精确几何行为：

| 宽度档位 | Title Deck（42px） | Rail（48px） | Sidebar | Main Workspace & Split | Auxiliary / Inspector | Bottom Panel | Status Strip |
|---|---|---|---|---|---|---|---|
| **`1440px`（宽屏标准）** | 完整显示：左侧全部控件 + 最多 ~5 个完整 Tab + `96px` 拖拽保留 + 右侧完整按钮 + Focus Pulse | 固定常驻左侧 | 停靠（`260px`），用户可调 `200–420px` | 完整主区 + 允许打开 `⌘\` 伴随分屏（每侧 `≥380px`） | 停靠右侧（`328px`），允许调至 `520px` | 停靠底部（`240px`） | 完整左右 6 项遥测 |
| **`1180px`（中屏笔记本）** | 保留全部控件；拖拽保留 `96px`；Tab 超过空间即触发横向滚动与 `All Tabs ▾` | 固定常驻左侧 | 停靠（`240px`），若伴随分屏开启则自动压缩至 `210px` | 允许 `⌘\` 伴随分屏（前提：Sidebar 收起或 Inspector 关闭） | **默认以右抽屉（Drawer）形式按需浮现**（`<1240px` 不挤压代码区） | 停靠底部 | 完整展示；Focus Pulse 文字缩短为纯计数 |
| **`820px`（半屏/窄窗）** | Focus Pulse 折叠为状态圆点；`PageBar` 右侧分段控件文字切换为紧凑图标；拖拽保留 `64px` | 固定常驻左侧 | **自动收为左抽屉**（`⌘B` 唤出，覆盖层带 `8px` 阴影） | **禁止 `⌘\` 伴随分屏**（自动合并回主 Tab 历史，避免双栏各 300px 不可读） | 右抽屉（最大宽度 `min(340px, 100%-48px)`） | 停靠底部（最大高度放宽至 `calc(100% - 140px)`） | 隐藏模型名与编码，仅保留 Core 点 + Checkout + Gate/LSP 摘要 |
| **`560px`（最小兼容窗）** | `mac-inset` 交通灯后直接放 `[☰] [Lens 图标] [Tab 最小宽 72px] [48px 拖拽] [⌘K] [⋯]`；`←/→` 移入 `⋯` 菜单 | **移入左抽屉内部左侧**，主工作区 100% 占满全宽 | 左抽屉内含 `Rail + Sidebar` | 单栏全宽无外边距（`--pane-gap: 0px`，主区直角贴边） | 右抽屉（占窗宽 `88%`） | 可最大化覆盖主区（保留 Title Deck） | 单行超精简：仅显示 `Checkout 分支` + `Gate 状态` |

---

## 5. 跨透镜持久化与状态还原架构（`lcx-workbench:v2`）

沿用现有无外部依赖的 `useSyncExternalStore` 模块级 Store 理念（`frontend/src/workbench/store/`），将 Schema 升级为 **v2（完全向后兼容 v1 迁移）**：

```ts
export type WorkbenchLens = "agents" | "ide";

export type LensLayout = {
  sidebarCollapsed: boolean;
  sidebarWidth: number;
  inspectorOpen: boolean;
  inspectorPinnedSubject?: InspectorSubjectRef | null;
  inspectorWidth: number;
  bottomOpen: boolean;
  bottomActiveTab: "terminal" | "problems" | "output" | "debug-console";
  bottomHeight: number;
  companionSplitRatio?: number; // 0.35 ~ 0.65，仅当 companionSplit 打开时存在
};

export type PersistedWorkbenchV2 = {
  version: 2;
  activeLens: WorkbenchLens;
  activeCheckout: "main" | string; // "main" 或绑定的 worktree sessionId
  agents: {
    tabs: Tab[];
    activeTabId: string;
    mru: string[];
    closed: ClosedTab[];
    companionTabId?: string | null;
    sidebarView: "home" | "sessions" | "context" | "review";
    layout: LensLayout;
  };
  ide: {
    tabs: Tab[];
    activeTabId: string;
    previewTabId?: string | null;
    mru: string[];
    closed: ClosedTab[];
    companionTabId?: string | null;
    sidebarView: "explorer" | "search" | "scm" | "debug" | "context";
    layout: LensLayout;
  };
  nextId: number;
};
```

**存储键与安全不变量**：
- 键名：`lcx-workbench:v2:<normalizedProjectPath>`（容量硬上限 `256 KiB`，超限时逐级丢弃 `closed` 历史 → 裁剪非活动 Tab 历史至当前位置 → 裁剪非固定旧 Tab）。
- **严禁存储内容**：绝不存消息正文、文件内容、未保存草稿内容、环境变量或 API 密钥；草稿由独立的受限会话缓冲与 Go Core 状态机制处理。
- **v1 自动迁移规则**：启动读取若只发现 `lcx-workbench:v1:<project>`，则自动把原 `tabs` 迁入 `agents.tabs`，把 `home/new-task` 升级为 `Agents Home`，并在 Core `GetState` 返回后逐个校验每个 `sessionId` 是否仍存在（不存在的会话 Tab 不进入“最近关闭”，防止幽灵引用）。
