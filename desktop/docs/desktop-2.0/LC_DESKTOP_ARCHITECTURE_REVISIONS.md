# LC Desktop 2.0 架构修订

> 本文把 [LC_DESKTOP_DESIGN_REVIEW.md](LC_DESKTOP_DESIGN_REVIEW.md) 的裁决落成技术架构。所有选择遵循三条既有约束：保持 Wails + Go + React/TypeScript；Desktop 后端是 Core 之上的薄适配层；前端不重新实现 Core 的运行时行为（Desktop `AGENTS.md`）。
> 文中的 TypeScript 与 Go 片段是**接口设计**，不是已存在的代码；凡属于 Core 的接口都标注为"向 Core 提出的需求"，其最终形态由 Core 的 ADR 决定。

## AR-01　总体架构

```mermaid
flowchart TB
  subgraph UI["React / TypeScript（渲染进程）"]
    Shell["Shell：工具栏 · 图标栏 · 侧栏 · 主区 · 右侧面板 · 底部面板 · 状态栏"]
    WB["工作台 Store：模式 · Tab 组 · 布局 · 导航历史 · 命令与键位"]
    AG["Agents 工作区：首页 · 看板与列表 · 会话视图 · 待处理"]
    IDE["IDE 工作区：资源管理器 · 搜索 · 查看器与编辑器 · SCM · 调试"]
    RM["资源模型：会话视图模型 · 文档缓冲 · Diff 模型 · 终端会话"]
    Bridge["lib/bridge.ts：唯一的 Wails 出入口"]
  end
  subgraph GO["Desktop Go 适配层（主进程）"]
    App["App：Wails 导出方法 · 原生菜单 · 退出确认"]
    BE["internal/backend：Core 类型到 Desktop 接口的映射"]
    EVT["事件转发器：全局提示通道 + 会话订阅"]
    TERM["终端管理器：PTY"]
  end
  subgraph CORE["LumenCortex Core（同进程的 Go 库）"]
    SUP["RunSupervisor：运行的唯一事实来源"]
    ENG["Engine"]
    SES["会话与消息存储"]
    EV["事件总线与持久事件"]
    ED["编辑引擎：修订与写租约"]
    REPO["仓库服务：Git · 搜索 · 目录"]
    LSP["LSP 管理器"]
    DBG["调试管理器：DAP 与 Agent 调试"]
    COG["Task State · 工作流 · 认知"]
  end
  Shell --> WB
  AG --> WB
  IDE --> WB
  AG --> RM
  IDE --> RM
  RM --> Bridge
  WB --> Bridge
  Bridge --> App
  App --> BE
  App --> TERM
  BE --> SUP
  BE --> ENG
  EVT --> Bridge
  ENG --> EV
  EV --> EVT
  SUP --> ENG
  ENG --> SES
  ENG --> ED
  ENG --> REPO
  ENG --> LSP
  ENG --> DBG
  ENG --> COG
```

与原设计 §5.1 图的差异：

| 原设计 | 修订 | 理由 |
|---|---|---|
| Core Adapter、Editor Adapter、System Adapter 三个并列的适配器 | 只有一个 Go 适配层；编辑器不直接说 LSP / DAP，文件与 Git 也不绕过 Core | LSP、DAP、文件、Git 都由 Core 提供（或将由 Core 提供）。让前端另起 LSP / DAP 客户端会产生第二个语言服务器实例与第二份诊断（`AR-08`） |
| Shared Workbench Services 含 Workspace、Project、Notifications、Settings | 工作台 Store 只管界面状态；项目、会话、配置仍由 Core 经适配层提供 | 避免第二份事实来源（`docs/frontend-architecture.md` §3） |
| Event Bridge 作为独立模块 | 是适配层与桥的一部分 | 现状如此（`CS-12`） |

## AR-02　前端模块边界

### 模块与职责

| 模块 | 负责 | 不负责 |
|---|---|---|
| Shell | 区域的几何、显隐、断点、分隔条、抽屉降级 | 任何业务数据 |
| 工作台 Store | 模式、Tab 组、Tab、导航历史、布局、最近关闭、持久化 | 会话状态、文件内容、运行状态 |
| 命令与键位 | 命令注册、键位解析（带上下文）、原生菜单同步、命令面板的数据 | 命令的业务实现（由注册方提供） |
| 资源模型 | 每个资源一个视图模型：加载、有界缓存、订阅、释放 | 界面布局 |
| Agents 工作区 | 首页、看板、列表、会话视图、待处理、Inspector 的会话类主体 | 运行的实际执行 |
| IDE 工作区 | 资源管理器、搜索、查看器 / 编辑器、SCM、调试界面 | 文件写入的冲突判定（由 Core 决定） |
| 桥 | 类型化的调用与事件订阅 | 状态 |
| Go 适配层 | 把 Core 的类型映射为稳定的 Desktop 接口；原生集成 | 运行时逻辑 |

### 目录布局（新增部分）

```text
frontend/src/
  workbench/
    store/            # 工作台 Store：state.ts · reducer.ts · persistence.ts · selectors.ts · useWorkbench.ts
    tabs/             # TabStrip · TabItem · TabOverflowMenu · TabContextMenu · resource-kinds.ts
    groups/           # TabGroupArea · GroupSplitter
    navigation/       # history.ts · NavButtons
    commands/         # registry.ts · keymap.ts · contexts.ts · useCommand.ts
    mode/             # ModeSwitch · mode-layout.ts
    activity/         # ActivityBar · views.ts
    panel/            # BottomPanel · panel-views.ts
    status/           # StatusBar · status-items.ts
    inspector/        # subject.ts · providers.ts · InspectorHost
  resources/
    sessions/         # session-view-model.ts（每会话有界状态）· subscriptions.ts
    documents/        # document-store.ts · document-state.ts（AR-06）
    terminals/        # terminal-sessions.ts
  agents-workspace/   # home/ · board/ · list/ · inbox/
  ide-workspace/      # explorer/ · search/ · viewer/ · editor/ · debug/
```

现有目录保持：`components/thread`（会话视图）、`components/review`、`components/scm`、`components/inspector`、`components/primitives`、`components/settings`、`lib`。它们被新的工作区模块组合使用，不重写。

工程约束（来自 `frontend/src/test/architecture.test.ts`）：非测试 `.tsx` 不超过 350 行；`window.go` / `window.runtime` 只出现在 `lib/bridge.ts`；用到的 CSS 自定义属性与 keyframes 必须有定义。建议为新模块追加两条架构测试：`workbench/store` 不得 import `lib/bridge`（Store 是纯的，副作用在外层）；`resources/*` 之外的模块不得直接订阅运行时事件。

### 依赖方向

```mermaid
flowchart LR
  primitives["components/primitives"]
  shell["components/app-shell"]
  workbench["workbench"]
  resources["resources"]
  agentsws["agents-workspace"]
  idews["ide-workspace"]
  domain["components/thread · review · scm · inspector"]
  bridge["lib/bridge"]
  shell --> primitives
  workbench --> primitives
  agentsws --> workbench
  idews --> workbench
  agentsws --> resources
  idews --> resources
  agentsws --> domain
  idews --> domain
  domain --> primitives
  resources --> bridge
  domain --> bridge
```

`workbench` 不依赖 `resources`、`domain`、`bridge`：它只知道 Tab 引用的是"某种资源的某个键"，标题、图标、关闭确认由资源种类的描述符在运行时提供（`AR-03`）。

## AR-03　工作台 Store

### 为什么需要一个 Store

Tab、组、模式、布局、导航历史要被工具栏、图标栏、侧栏、主区、命令面板、原生菜单同时读取和修改。这正是 `docs/frontend-architecture.md` §7 所说"多个独立视图需要协调的瞬时状态"。实现方式：一个模块级的 Store + `useSyncExternalStore` 选择器，**不引入新依赖**；仓库已有同样的做法（`frontend/src/lib/rail-plugins.ts:74`）。是否采纳见 `OD-11`。

### 数据结构

```ts
export type Mode = "agents" | "ide";

/** Tab 指向的资源。种类决定标题、图标、能否预览、关闭是否确认、哪个模式可承载。 */
export type TabRef =
  | { kind: "home" }                                         // Agents 首页，固定首位，不可关闭
  | { kind: "sessions" }                                     // 全部会话（看板 / 列表）
  | { kind: "session"; sessionId: string }
  | { kind: "review"; sessionId: string }                    // 某会话的变更
  | { kind: "file"; checkout: "main" | string; path: string }
  | { kind: "diff"; checkout: "main" | string; path: string; staged: boolean }
  | { kind: "search"; id: string }                           // 一次固定下来的搜索结果
  | { kind: "page"; page: "context" | "integrations" }
  | { kind: "settings" }
  | { kind: "debug"; sessionId: string; debugId: string };

/** 资源内的位置。每种资源自己定义，Store 只把它当作不透明的可序列化值。 */
export type Location = { ref: TabRef; view?: string; anchor?: string; line?: number; column?: number };

export type Tab = {
  id: string;
  pinned: boolean;
  preview: boolean;
  history: Location[];      // 内存中至多 50 条
  cursor: number;           // history 中的当前位置
};

export type TabGroup = {
  id: string;
  tabIds: string[];         // 显示顺序；固定的 Tab 在前
  activeTabId: string;
  mru: string[];            // 最近使用顺序，供 Ctrl+Tab
  codeHistory?: { entries: Location[]; cursor: number };   // 仅 IDE 模式：跨文件的代码位置历史，至多 50 条
};

export type ModeLayout = {
  groups: TabGroup[];       // 至少 1 个；2.0 只有水平排列
  sizes: number[];          // 各组占比，和为 1
  activeGroupId: string;
  sidebar: { view: string; collapsed: boolean; width: number };
  auxiliary: { open: boolean; width: number; view: string };
  panel: { open: boolean; height: number; view: string; maximized: boolean };
};

export type WorkbenchState = {
  version: 1;
  mode: Mode;
  tabs: Record<string, Tab>;
  layouts: Record<Mode, ModeLayout>;
  closed: { tab: Tab; mode: Mode; groupId: string; index: number }[];   // 至多 20 条
  inspector: { pinned: boolean; subject?: InspectorSubject };
};
```

说明：

- `Tab` 是导航容器，`history[cursor].ref` 是它当前显示的资源。标题与图标由当前资源派生，不存入 Store。
- 一个 Tab 的历史只记录**同一主体内**的位置（会话的对话 / 变更 / 时间线、设置的各面板、文件内的位置）；预览 Tab 被复用时历史随资源重置。跨文件的代码跳转（转到定义、搜索结果、问题）记录在所在组的 `codeHistory` 里，这样"后退"能回到上一个文件的位置。两条历史分别由哪组键位驱动见交互规格 §7.1。
- "未保存"与"是否活动"不在 `Tab` 上：前者来自文档缓冲（`AR-06`），后者来自 `TabGroup.activeTabId`。
- `ModeLayout` 取代现有的 `LayoutPreference`（`frontend/src/lib/layout-preference.ts:4-9`）；迁移时把现有的四个值写入两个模式的初始布局。

### 不变量（Reducer 必须保持，测试必须覆盖）

| # | 不变量 |
|---|---|
| I1 | 每个模式至少有一个组；Agents 模式的第一个组第一个 Tab 是 `home`，不可关闭、不可移动 |
| I2 | 一个 Tab 恰好属于一个模式的一个组 |
| I3 | 同一组内，当前资源相同的 Tab 至多一个（打开即聚焦已有的） |
| I4 | 每组至多一个 `preview` Tab；对它做任何"固定"类操作（双击、编辑、拖动、显式固定）使 `preview` 变为 `false` |
| I5 | 固定的 Tab 排在未固定的之前；拖动不能越过这条分界 |
| I6 | `activeTabId` 必属于该组；关闭活动 Tab 后，活动 Tab 变为该组 `mru` 中的下一个 |
| I7 | 组为空时自动关闭该组（唯一的组除外：IDE 模式的唯一组可以为空并显示空状态） |
| I8 | `sizes` 长度等于组数，每项不小于最小占比，和为 1 |
| I9 | `history` 与 `codeHistory.entries` 各至多 50 条；导航到新位置时丢弃 `cursor` 之后的条目 |
| I10 | `closed` 至多 20 条，先进先出 |
| I11 | 资源种类必须可被 Tab 所在模式承载（交互规格 §6.3 的矩阵） |

### 动作

`openResource`、`navigate`、`back`、`forward`、`activateTab`、`closeTab`、`closeOthers`、`closeToRight`、`closeAll`、`reopenClosed`、`pinTab`、`unpinTab`、`moveTab`、`splitRight`、`closeGroup`、`focusGroup`、`resizeGroups`、`setMode`、`setSidebar`、`setAuxiliary`、`setPanel`、`resetLayout`、`dropResources`（资源被删除时清理引用它的 Tab 与历史）、`hydrate`。

`closeTab` 是纯函数；"是否需要确认"在调用它之前由命令层向资源种类的描述符询问（`AR-04`），Store 本身从不弹窗。

### 持久化

| 项 | 规则 |
|---|---|
| 位置 | `localStorage`，键 `lcx-workbench:v1:<项目绝对路径>` |
| 时机 | 状态变化后去抖 300 ms 写入；`pagehide` 时立即写入 |
| 内容 | 整个 `WorkbenchState`，但每个 Tab 的 `history` 只保留 `cursor` 附近的 20 条；`closed` 全部保留 |
| 上限 | 序列化后超过 256 KB 时，依次丢弃：`closed` → 各 Tab 的历史（只留当前位置）→ 非固定的后台 Tab |
| 禁止写入 | 文件内容、未保存的编辑、对话内容、任何凭据（Desktop `AGENTS.md`） |
| 版本 | `version` 不匹配时丢弃并使用默认布局；不做跨版本迁移，直到出现第二个版本 |
| 恢复 | `hydrate` 后逐个资源校验（会话是否存在、文件是否存在）；失效的位置从历史中移除，历史为空的 Tab 被移除；全程不弹错误 |
| 旧键 | 首次运行时读取 `lcx-layout` 填充默认布局，随后不再使用 |

## AR-04　命令与键位

现状是两处硬编码的 `keydown` 监听器加一个原生菜单（`CS` §2）。2.0 的 Tab、分屏、编辑器会把快捷键数量从 10 个增加到 60 个以上，并且同一个键在不同焦点下含义不同（`⌘[` 在会话里是后退，在编辑器里是反缩进）。

### 模型

```ts
export type Command = {
  id: string;                         // 例如 "workbench.tab.close"
  title: keyof AppCopy;               // 文案键，中文默认
  category: "view" | "tab" | "navigate" | "session" | "file" | "edit" | "debug" | "app";
  enabled?: (ctx: CommandContext) => boolean;
  run: (ctx: CommandContext) => void | Promise<void>;
  palette?: boolean;                  // 是否出现在命令面板，默认 true
};

export type Keybinding = {
  command: string;
  key: string;                        // 规范化写法，例如 "cmd+w"、"ctrl+tab"、"alt+cmd+left"
  when?: string;                      // 上下文表达式，例如 "!editorFocus"、"terminalFocus"、"mode == ide"
  native?: boolean;                   // 由原生菜单拥有；网页侧不再监听
};
```

上下文键（初始集合）：`mode`、`editorFocus`、`terminalFocus`、`inputFocus`、`composerFocus`、`treeFocus`、`tabStripFocus`、`overlayOpen`、`hasProject`、`sessionRunning`、`canGoBack`、`canGoForward`、`hasClosedTabs`、`inspectorAvailable`。

### 解析规则

1. 一个 `keydown` 监听器（捕获阶段）负责全部键位；现有的两个监听器并入。
2. 匹配顺序：有覆盖层打开时只匹配覆盖层内的键位 → `when` 更具体的优先 → 用户自定义优先于默认。
3. 原生菜单拥有的键（`native: true`）由菜单触发命令，网页侧让位——沿用现有 `menuOwnsKey` 的机制（`frontend/src/lib/native-menu.ts:23-25`），但"哪些键归菜单"从键位表生成，而不是写死四个字母。
4. 终端获得焦点时，除显式列入的键（切换面板、切换模式、关闭 Tab、命令面板）外全部交给 Shell；这延续现有 `Ctrl+\`` 的处理方式（`AppShell.tsx:153-165`）。
5. 输入框获得焦点时，单字符与编辑类键位不被拦截。

### 原生菜单（`ADP-07`）

| 菜单 | 项 |
|---|---|
| 文件 | 新建会话 `⌘N`；新建 Tab `⌘T`；打开项目…；关闭 Tab `⌘W`；重新打开已关闭的 Tab `⇧⌘T`；设置… `⌘,` |
| 编辑 | 系统标准项（Wails 提供） |
| 视图 | 命令面板 `⌘K`；快速打开 `⌘P`；切换模式；切换侧栏 `⌘B`；切换右侧面板 `⌘I`；切换底部面板 `⌘J` |
| 前往 | 后退；前进；下一个 Tab；上一个 Tab |
| 窗口 | 系统标准项；隐藏窗口 |

`⌘W` 的行为：有可关闭的 Tab 则关闭；否则隐藏窗口。它仍然永远不会退出应用（`docs/interaction-spec.md` §13 的保证不变）。菜单标题沿用现有的本地化机制（`menu.go:29-45`）。

## AR-05　事件同步

### 两个层级

Desktop 以适配层报告的能力决定用哪一级（`AR-10`）。

| | 层级 1：提示式（钉住版本） | 层级 2：快照 + 游标（Core HEAD） |
|---|---|---|
| 事实来源 | 权威读取：`GetState`、`GetSession`、`MessagePage`、`GetTaskState` 等 | 快照（带游标）+ 持久事件 |
| 事件的作用 | 提示"某处变了"，触发一次权威读取 | 增量；可补读 |
| 断线 / 重载后 | 重新读取；活动记录丢失 | 从保存的游标补读，时间线连续 |
| 去重、乱序 | 不需要（读取是幂等的） | 按 `Cursor` |
| 现状 | 已实现（`CS-12`） | 需 `ADP-01`、`ADP-02` |

层级 1 是层级 2 在没有游标时的退化，两者共用同一套界面代码：会话视图模型暴露同样的接口，只是内部的同步策略不同。

### 层级 2 的时序

```mermaid
sequenceDiagram
  participant V as 会话视图模型
  participant B as 桥
  participant G as Go 适配层
  participant C as Core
  V->>B: watchSession 会话ID
  B->>G: WatchSession
  G->>C: SubscribeRuntimeEvents
  Note over G,C: 先订阅，再取快照，避免两者之间漏事件
  V->>B: runSnapshot 会话ID
  B->>G: GetRunSnapshot
  G->>C: GetRunSnapshot
  C-->>V: 快照与游标 N
  V->>V: 以快照建立状态，记下 N
  loop 运行期间
    C-->>G: 事件 Cursor 为 M
    G-->>V: runtime:event
    alt M 小于等于 N
      V->>V: 丢弃（已包含在快照或已处理）
    else M 等于 N 加 1 或为仅在内存的事件
      V->>V: 应用，N 更新为 M
    else 收到 hub.events.gap 或 M 大于 N 加 1
      V->>B: resumeEvents after N
      B->>G: ResumeSessionEvents
      G->>C: ResumeRuntimeEvents
      alt 正常
        C-->>V: 事件页与新游标
        V->>V: 依次应用
      else 游标已过期
        C-->>V: ErrEventCursorExpired
        V->>V: 丢弃增量状态，重新取快照
      end
    end
  end
  V->>B: unwatchSession 会话ID
  B->>G: UnwatchSession
```

规则：

1. **订阅与可见性绑定**。只有可见的会话面板订阅；Tab 转入后台即取消订阅并只保留游标；再次可见时用游标补读。这给出明确的内存上限，也对应 Devin 的"后台 Tab 懒加载、关闭即释放"（`[CL v3.14.30819]`、`[CL v3.14.30833]`）。
2. **全局提示通道保留**。侧栏、待处理、看板需要知道"任何会话的状态变了"，但不需要细节：继续用 `Engine.Events` 转发少量事件类型，触发 `GetState` 刷新（去抖 100 ms）。
3. **持久事件与仅内存事件**。Core 把事件分为持久与非持久（`core@HEAD:runtime/events.go:248` 的 `durableEvent`）。流式输出片段属于后者：它们不带游标、可以丢、不进入时间线，只更新"正在生成"的那一段。
4. **未知类型忽略；`SchemaVersion` 更高时只读已知字段**。
5. **事件不携带正文**。持久事件是"content-free"的元数据（`core@HEAD:runtime/runtime_events.go:17`）；消息正文仍通过 `MessagePage` 读取。时间线上的条目需要正文时按需取详情（`GetRuntimeEventDetails`）。

### 适配层接口（`ADP-02`）

| 方法 | 对应 Core | 说明 |
|---|---|---|
| `WatchSession(sessionID)` | `SubscribeRuntimeEvents` | 幂等；适配层为每个被观察的会话持有一个订阅，事件仍经 `runtime:event` 发出 |
| `UnwatchSession(sessionID)` | 取消订阅 | 切换项目与退出时全部取消 |
| `GetRunSnapshot(sessionID)` | `GetRunSnapshot` | — |
| `ResumeSessionEvents(sessionID, after, limit)` | `ResumeRuntimeEvents` | 返回事件页、`cursor`、`prunedThrough`、`highWatermark`、`hasMore`；游标过期映射为可识别的错误键 |
| `GetExecutionTimeline(query)` | `GetExecutionTimeline` | 时间线分页与过滤（按运行、Worker、任务、类型） |
| `GetEventDetails(…)` | `GetRuntimeEventDetails` | 单条事件的详情 |

被观察会话的数量上限等于可见面板上限（4）加 IDE 模式的 Agent 面板（1）。

### 原设计事件类别与 Core 事件的对应

| 原设计类别 | 钉住版本的事件 | HEAD 另有 |
|---|---|---|
| SessionCreated | `session.start`、`session.imported` | — |
| SessionUpdated | `session.message` | `session.projected`、`attention.updated` |
| SessionStatusChanged | `run.started`、`run.stopped`、`session.complete`、`session.failed`、`session.interrupted` | `agent.paused`、`agent.resumed`、`agent.retry`、`agent.handoff` |
| TaskCreated / TaskStatusChanged | `task.started`、`task.delivered`、`task_state.changed`、`task_state.resolved`、`subagent.spawned`、`subagent.stopped` | `worker.task.assigned`、`worker.task.blocked`、`worker.result.ready`、`task.lease.*` |
| ToolStarted / ToolCompleted | `tool.start`、`tool.end`、`tool.output` | `shell.output`、`job.state` |
| ApprovalRequired / ApprovalResolved | `workflow.gate_waiting`、`workflow.approved` | `checks.approved`、`checks.revoked`、`verification.gate` |
| FileChanged / DiffUpdated | 无（只能由文件类工具的 `tool.end` 推断） | `edit.committed`、`edit.conflict`、`worktree.applied` |
| AgentCompleted / AgentFailed | `session.complete`、`session.failed` | — |
| DebugStateChanged | 无 | `debug.session.started`、`debug.session.attached`、`debug.session.stopped`、`debug.session.lost`、`debug.agent.state`、`dap.output` |
| （原设计未列）运行中引导 | 无 | `agent.steer.queued`、`agent.steer.applied` |
| （原设计未列）上下文窗口 | `window.overflow`、`window.capacity_retry`、`context.reset` | — |

事件名来自对两个版本源码的字面量检索；具体负载字段在实现 `ADP-02` 时逐一对照 Core 源码与测试确定，不在本文臆测。

## AR-06　文件与编辑器同步

原设计 §5.4 提出六个问题并要求"沿用 LC 现有 CAS / Git 能力，不能另造文件锁或版本账本"。Core HEAD 的编辑引擎正是这样一套机制（`CS-11`）：修订 = 内容哈希，写入 = 按基准修订比较后提交，冲突 = 明确的错误码。下面的设计**只用它**，不引入新的锁或版本记录。

### 前提

| 前提 | 状态 |
|---|---|
| Desktop 钉住含编辑引擎的 Core 版本 | `CORE-REQ-01` |
| Core 提供宿主读文件与宿主提交写入的公开接口 | `CORE-REQ-02`——**目前不存在** |

在这两项完成之前，IDE 只能做到只读浏览；本节是 IDE-1 的设计。

### 向 Core 提出的接口需求（`CORE-REQ-02`，形态由 Core 决定）

```go
// 读：返回内容与它的修订。受 MaxFileBytes 约束；非 UTF-8 或超限时返回可识别的错误码。
ReadWorkspaceFile(ctx, sessionID, path string) (WorkspaceFile, error)

type WorkspaceFile struct {
    Path     string // 工作区相对路径
    Rev      string // 与 read_file、edit 事件相同的修订
    Content  string
    EOL      string // "lf" | "crlf"
    BOM      bool
    Size     int64
    Binary   bool
}

// 写：经 editing.Engine.Commit。BaseRev 不是当前修订时拒绝（stale）。
// actor 标明这是宿主（用户）的写入，使 edit.committed 事件可区分来源。
WriteWorkspaceFile(ctx, sessionID, path, baseRev, content string) (FileResult, error)

// 文件操作：新建（要求不存在）、重命名、删除、建目录；同样经编辑引擎并发布事件。
```

`sessionID` 为空表示主工作区，非空表示该会话的 Worktree——与现有 `ListDir` / `SessionListDir` 的区分方式一致。需要 Core 回答的设计问题：`Actor` 目前只有 `Session` 与 `Run`（`core@HEAD:internal/editing/engine.go:72-78`），用户写入如何表达。

### 文档缓冲的状态机

每个打开的文件在前端有且仅有一个文档缓冲（键：`checkout + path`），所有显示它的 Tab 共用。

```mermaid
stateDiagram-v2
  [*] --> Loading: 打开文件
  Loading --> Clean: 读取成功，记下 baseRev
  Loading --> Unavailable: 不存在、过大、非文本
  Clean --> Dirty: 用户编辑
  Dirty --> Clean: 撤销到与 baseRev 一致
  Dirty --> Saving: 保存
  Saving --> Clean: 提交成功，baseRev 更新为新修订
  Saving --> Conflict: 提交被拒绝，磁盘修订已变
  Saving --> Dirty: 其它错误，保留编辑并提示
  Clean --> Clean: 收到新修订，无本地修改，重新读取
  Dirty --> Conflict: 收到新修订，有本地修改
  Conflict --> Dirty: 选择保留我的，以磁盘修订为新的 baseRev
  Conflict --> Clean: 选择采用磁盘内容，放弃本地修改
  Conflict --> Clean: 在三方比较中合并并保存成功
  Clean --> Unavailable: 文件被删除
  Dirty --> Orphaned: 文件被删除，有本地修改
  Orphaned --> Clean: 另存或重新创建成功
  Unavailable --> [*]: 关闭
  Orphaned --> [*]: 确认放弃后关闭
  Clean --> [*]: 关闭
```

### "磁盘修订已变"的三个来源

| 来源 | 如何得知 | 时效 |
|---|---|---|
| Agent 经 Core 写入 | `edit.committed` 事件（带路径、新旧修订、会话与运行） | 即时 |
| 用户在本应用内的另一处保存 | 同上（同一缓冲，不会出现） | — |
| 外部程序（另一个编辑器、Git 操作、构建脚本） | 没有文件监听（`CS-10`）。在以下时机调用 `FileRevision(path)` 比对：窗口重新获得焦点；Tab 变为活动；保存之前；应用 Worktree、还原、提交等 Git 动作完成之后 | 延迟到下一个比对时机 |

第三行意味着：外部修改不会在用户盯着文件时立刻出现。这是有文件监听之前的已知限制（`CORE-REQ-03`），但**不会造成数据丢失**——保存时 Core 会因基准修订不符而拒绝。

### 原设计六个问题的回答

| 问题 | 回答 |
|---|---|
| Agent 修改文件时，Editor 如何获知？ | `edit.committed` 事件 → 该路径的文档缓冲比对修订 |
| 用户尚未保存的文件如何处理？ | 永不被覆盖。新修订到达时缓冲进入 `Conflict`，Tab 上显示"磁盘已变化"标记，编辑器顶部出现一条非模态的提示条，提供三个动作 |
| CAS 修改与普通编辑如何协调？ | 没有"普通编辑"这条旁路：用户的保存与 Agent 的写入走同一个提交入口，同一套修订比较 |
| 文件被外部程序修改时如何刷新？ | 见上表第三行 |
| 多个 Agent 同时修改同一文件时如何处理？ | Core 的默认模型是每个写入的 Agent 一个工作树；冲突在把 Worktree 应用到主工作区时由交接计划与冲突列表暴露（已有界面）。共享工作树时由写租约使后到的提交以 `lease_conflict` 失败。前端不参与裁决，只呈现 |
| Git Diff 和 Agent Diff 如何关联？ | 两个独立的视图回答两个问题。Git Diff：相对上次提交改了什么（现有）。修订 Diff：某次编辑前后改了什么（`EditDiff(path, beforeRev, afterRev)`）。在文件的 Inspector 主体里把二者并列，不合并成一个 |

### 追溯链

原设计要求 `File → Change → Task → Session → Agent → Verification`。可得性：

| 环节 | 数据来源 | 版本 |
|---|---|---|
| File → Change | `edit.committed`（路径、新旧修订） | HEAD |
| Change → Session、Run | 事件信封的 `SessionID`、`RunID` | HEAD |
| Change → Task | 事件信封的 `TaskID`（当运行属于某个任务时） | HEAD |
| Session → Agent、Model | 会话信息 | 钉住 |
| Session → Verification | 检查结果；HEAD 另有 `SessionVerification` | 钉住 / HEAD |

历史深度受限：编辑修订只保留"有界的近期历史"，更早的修订返回 `unknown_rev`（`core@HEAD:runtime/editing.go:142-151`）。界面必须能显示"更早的修改记录已不可用"，而不是伪造。

## AR-07　编辑器引擎选型

### 事实前提

1. 没有现有编辑器（`CS-06`）。
2. 语言智能在 Go 侧（Core 的 LSP 管理器）。编辑器需要的是"把结果画出来"的扩展点，不需要自带语言服务。
3. 渲染引擎是 WKWebView；现有视觉测试跑在 Chromium（`CS-24`）。
4. 仓库要求控制体积与内存、不为小功能引入依赖（Desktop `AGENTS.md`；`docs/frontend-architecture.md` §6）。编辑器不是小功能，但体积仍是评估项。
5. 中文输入法是一等场景。
6. 单文件上限 4 MiB（Core 的 `MaxFileBytes`）。

### 候选对照

下表是选型实验的**输入**，不是结论。"需实测"的格子必须由 `EXP-3` 填写。

| 维度 | CodeMirror 6 | Monaco Editor |
|---|---|---|
| 许可 | MIT | MIT |
| 体量 | 模块化，按需组合；典型配置数百 KB | 整体较大，数 MB；含 TypeScript / JSON / CSS / HTML 语言 Worker |
| 自带语言服务 | 无（语法高亮经 Lezer 解析器） | 有，但 LC 用不上（语言服务在 Go 侧），反而需要关闭 |
| 接入外部语言结果 | 一等的扩展模型：诊断、补全源、Hover、装饰都是可组合的扩展 | 注册 Provider；成熟，文档多 |
| Diff | `@codemirror/merge`（并排与统一） | 内置 DiffEditor |
| Minimap | 无官方实现 | 内置 |
| 输入法 / 无障碍 | 基于 `contenteditable`，原生输入法与屏幕阅读器路径 | 自绘 + 隐藏文本域；桌面端成熟 |
| 与 Vite 集成 | 普通 ES 模块 | 需要处理 Worker 打包 |
| WKWebView 表现 | 需实测 | 需实测 |
| 4 MiB 文件的打开、滚动、输入延迟 | 需实测 | 需实测 |
| 多实例（分屏）内存 | 需实测 | 需实测 |
| 与现有 Token 的主题化成本 | 主题即扩展，直接读 CSS 变量 | 主题为 JS 对象，需从 Token 生成 |

### 建议与决策方式

**建议以 CodeMirror 6 为首选候选**，理由来自前提 2、4、5：LC 不需要 Monaco 最重的那部分（语言 Worker），需要的是轻、可主题化、输入法路径原生。原设计把 Minimap 标为可选，Monaco 在这一点上的优势不构成必要条件。

**但选型由 `EXP-3` 决定**，通过标准见 [LC_DESKTOP_IMPLEMENTATION_PLAN.md](LC_DESKTOP_IMPLEMENTATION_PLAN.md) §3。引入任一编辑器都是新增依赖，需要 Owner 批准（`OD-05`）。

### 无论选哪一个都成立的约束

1. 编辑器被封装在一个内部组件之后（`ide-workspace/editor`），其余代码只依赖这个组件的接口：`value`、`onChange`、`selection`、`reveal(line, column)`、`decorations`、`diagnostics`、`readOnly`。更换引擎不应波及工作台。
2. 文档内容的事实来源是文档缓冲（`AR-06`），不是编辑器实例；分屏的两个编辑器实例显示同一缓冲。
3. IDE-0 的只读查看器**不需要**编辑器引擎，可以用现有的逐行着色（`frontend/src/lib/syntax.ts`）加虚拟滚动实现；这使 IDE-0 不被选型阻塞。只读查看器与编辑器实现同一个接口的只读子集，IDE-1 时替换。

## AR-08　LSP 与 DAP 的接入

### LSP

现状：Core 的 LSP 管理器为 Agent 的 `lsp_*` 工具服务，按磁盘内容同步文档，提供查询（`CS-07`）。

| 能力 | 需要什么 | 归属 |
|---|---|---|
| Hover、转到定义、查找引用、文档符号、工作区符号 | 只需桥接 Core 已有方法（`ADP-04`）；基于磁盘内容，因此对**已保存**的文件准确 | IDE-0 |
| 重命名 | 桥接 `LSPRename`；结果经编辑引擎提交；界面先预览受影响的文件 | IDE-2 |
| 补全、签名帮助、代码动作、格式化、内联诊断、未保存缓冲区的同步 | Core 没有（`CORE-REQ-06`） | IDE-2 |

**两种架构**（`OD-06`）：

| | 方案 A：扩展 Core 的 LSP 管理器 | 方案 B：前端另起 LSP 客户端 |
|---|---|---|
| 语言服务器实例 | 一个，Agent 与编辑器共用 | 两个（Agent 一个、编辑器一个） |
| 诊断 | 一份 | 两份，可能不一致 |
| 未保存缓冲区 | Core 需要接受"覆盖层"内容：编辑器的 `didChange` 经适配层送入 | 天然支持 |
| Agent 是否看到未保存内容 | 需要定义（建议：Agent 的工具仍只读磁盘；覆盖层只影响编辑器会话的请求） | 不看到 |
| 工作量 | 在 Core | 在 Desktop（需要一条到语言服务器进程的传输通道，而进程由 Go 管理） |
| 与"不重复实现 Core 能力"的关系 | 符合 | 违背 |

**建议方案 A**：语言服务器的生命周期、工作区根、配置已经在 Core；另起一套会得到两份诊断与两倍内存。主要风险是"覆盖层"的语义需要 Core 仔细设计。

### DAP 与 Agent 调试

全部经适配层调用 Core（`ADP-05`），前端不运行调试客户端。

| 界面元素 | Core 接口 |
|---|---|
| 可用的调试器列表与不可用原因 | `DebugAdapters`（`Available`、`Version`） |
| 授权开关 | `SetDebugGrant` / `DebugGrant` |
| 启动 / 附加 | `DebugStart` / `DebugAttach` |
| 继续、单步、暂停 | `DebugControlAndWait` / `DebugCommand` |
| 断点、异常断点 | `DebugSetBreakpoints` / `DebugSetExceptionBreakpoints` |
| 线程、调用栈、作用域、变量 | `DebugView` |
| 求值 | `DebugEvaluate`（`sideEffects` 明示） |
| 结束（是否终止被调试程序） | `DebugDisconnect(terminateDebuggee)` |
| 谁在控制、接管 | 快照的 `Owner` / `Epoch`；`DebugTakeover` |
| 输出 | `dap.output` 事件 |
| Agent 调试：状态、断点、暂停 / 继续 / 单步 | `AgentDebugSnapshot`、`ControlAgentDebug`（带 `RunID` 与 `Revision`） |

所有带 `Epoch` / `Revision` 的命令，前端必须回传它从最近一次快照得到的值；命令因过期被拒绝时刷新快照并提示，而不是重试。

## AR-09　启动与恢复

```mermaid
sequenceDiagram
  participant U as 用户
  participant R as 渲染进程
  participant G as Go 适配层
  participant C as Core
  U->>R: 启动应用
  R->>R: 读取最近项目与该项目的工作台状态
  R->>R: 以保存的状态渲染 Shell 与 Tab 标题占位
  R->>G: OpenWorkspace 最近项目
  G->>C: Open 与 NewRunSupervisor
  Note over C: 遗留的 running 会话被恢复为 interrupted
  C-->>R: WorkspaceState：会话与活动运行
  R->>R: 校验每个 Tab 的资源，移除失效项
  R->>G: 读取可见会话的快照或消息页
  G-->>R: 权威数据
  R->>R: 替换占位内容
  R->>G: 订阅事件
```

规则：

1. 占位阶段只显示外壳、Tab 标题（来自上次保存的标题缓存）与加载指示；**不显示上次的会话内容**（它没有被保存，也不应被保存）。
2. 项目打不开（被移动或删除）：回到欢迎页，保留工作台状态，不报错——沿用现有行为（`frontend/src/app/hooks/useWorkspaceController.ts:52-71`）。
3. 上次有运行被退出打断的会话，其状态是 `interrupted`；在"待处理"里出现，提供"继续"。不自动继续。
4. 客户端排队的消息不恢复（它们从未提交）。
5. 终端不恢复（进程已随应用结束）；底部面板恢复为"上次是否打开"，并在首次显示时启动新的 Shell。

## AR-10　能力探测

目的：界面入口与运行时能力一致（冲突 C-13），并让同一份前端代码在升级 Core 前后都能工作。

```ts
export type Capabilities = {
  coreVersion: string;
  events: "hint" | "cursor";            // AR-05 的两个层级
  hub: boolean;                         // 暂停 / 单步 / 重试 / 引导
  editing: "none" | "revisions" | "host-io";   // 无 / 只有修订与差异 / 宿主可读写
  lsp: { queries: boolean; editor: boolean };
  debug: { program: boolean; agent: boolean };
  approvals: { gates: boolean; checks: boolean; commands: boolean };
  search: { regex: boolean; globs: boolean };
  git: { branches: boolean; sync: boolean; hunks: boolean };
  cognition: { graph: boolean; memory: boolean; experience: boolean };
  diagnostics: boolean;
  notifications: boolean;
  imageInput: boolean;
};
```

- 由适配层的一个方法返回（扩展现有 `GetBuildInfo` 或新增 `GetCapabilities`）。适配层按"它实际桥接了什么"填写，不是按版本号推断。
- 前端通过一个钩子读取；每个受能力约束的入口在注册时声明所需能力。能力不足时入口**不渲染**。
- 文档里的 T0 / T1 / T2 分级（交互规格 §1.3）与这些字段一一对应。

## AR-11　Core 版本升级路径

| 步骤 | 内容 | 仓库 | 证据要求 |
|---|---|---|---|
| 1 | Owner 决定发布范围与版本号（`OD-01`） | — | — |
| 2 | Core：改 `GoRuntimePreviewVersion`，通过 `scripts/release-check.sh --mode release`，打 Tag | Core | 发布检查输出 |
| 3 | Desktop：在独立工作树里把钉住版本改为新 Tag | Desktop | `go.mod` 差异 |
| 4 | 修复编译：已知 1 处（`internal/backend/lsp.go:40`，LSP 状态变为列表）；修后可能暴露更多 | Desktop | `go build ./...` |
| 5 | 跑通 `go test -timeout 90s ./internal/backend` 与 `go vet` | Desktop | 测试输出 |
| 6 | 前端类型与界面跟进：LSP 状态由单个变为多个 | Desktop | `npm run build`、`npm run test` |
| 7 | 回归：以现有视觉测试与一次真实的 Agent 运行确认行为未变 | Desktop | 记录 |
| 8 | 之后才开始接入新能力（`ADP-02` 起） | Desktop | — |

步骤 3–5 可以在 Tag 发布之前先用本地 Core 做一次预演（`EXP-6`），以便在决定发版范围时就知道真实的适配成本。发布顺序必须遵守工作区规则：先 Core（测试、提交、打 Tag、推送），后 Desktop 更新钉住版本。

## AR-12　接口对照

### 现有接口的去向

114 个导出方法全部保留。下表只列出在 2.0 中**用途发生变化**的。

| 现有方法 | 现在的用途 | 2.0 中的用途 |
|---|---|---|
| `GetState` | 应用唯一的工作区状态读取 | 侧栏、首页、看板、待处理的数据源；启动校验 |
| `ListSessions(limit, offset)` | 未用于分页界面 | 列表视图的分页 |
| `MessagePage`、`RecentMessages` | 选中会话的消息 | 每个可见会话面板各自调用 |
| `UpdateSessionUI` | 置顶、归档、标题 | 另用于批量归档 |
| `GetWorkflowSummary`、`ApproveWorkflowGate` | 会话内的审批卡片 | 另用于"待处理" |
| `StartProposedTask` | 会话内启动委派提案 | 另用于"待处理" |
| `SearchText`、`FindFiles` | 已桥接、无界面 | 搜索视图、快速打开 |
| `ListDir`、`SessionListDir` | Inspector 的文件分页 | 资源管理器（按 checkout） |
| `GitStatus`、`SessionGitStatus` | SCM 页 | 另用于资源管理器的状态叠加、卡片的变更摘要 |
| `GetLSPDiagnostics` | Inspector 的 LSP 分区 | 问题面板（已打开的文件） |
| `TerminalStart` 等 | 一个终端 | 多个终端 Tab（Go 侧上限 8 不变） |
| `SetMenuLocale` | 重建原生菜单 | 同时下发由键位表生成的菜单项 |
| `GetBuildInfo` | 关于页 | 另提供能力集合（或新增专用方法） |

### 新增接口（按依赖分组）

| 组 | 方法 | 依赖 | 阶段 |
|---|---|---|---|
| 无 Core 依赖 | `GetCapabilities`；`Notify`；`SaveWindowBounds` / `RestoreWindowBounds`；文件拖入事件 | Wails 运行时 | P1 / P2 / P7 |
| 钉住版本已有 | `LSPHover`、`LSPDefinition`、`LSPReferences`、`LSPDocumentSymbols`、`LSPWorkspaceSymbols`、`LSPRename`（各带会话变体的约定与现有 LSP 方法一致） | `ADP-04` | P4 / P6 |
| Core HEAD | `WatchSession`、`UnwatchSession`、`GetRunSnapshot`、`ResumeSessionEvents`、`GetExecutionTimeline`、`GetEventDetails` | `ADP-02` | P3 |
| Core HEAD | `HubView`、`HubCommand`、`SteerAgent` | `ADP-03` | P3 |
| Core HEAD | `AgentDebugSnapshot`、`ControlAgentDebug` | `ADP-05` | P3 |
| Core HEAD | `DebugAdapters`、`SetDebugGrant`、`DebugGrant`、`DebugSessions`、`DebugStart`、`DebugAttach`、`DebugControl`、`DebugSetBreakpoints`、`DebugSetExceptionBreakpoints`、`DebugView`、`DebugEvaluate`、`DebugDisconnect`、`DebugTakeover` | `ADP-05` | P6 |
| Core HEAD | `FileRevision`、`EditDiff`、`WriteLeases` | `ADP-06` | P4 / P5 |
| Core HEAD | `DiagnosticLogs`、`DiagnosticStats`、`ExportDiagnostics`、`StateInfo`、`CognitionState`、`GetContextGraph` 等只读接口 | `ADP-10` | P3 |
| Core 新能力 | `ReadFile`、`WriteFile`、`CreateFile`、`RenamePath`、`DeletePath`、`MakeDir` | `CORE-REQ-02` | P4（读）/ P5（写） |
| Core 新能力 | 搜索选项、Git 扩展、编辑器 LSP、命令审批 | `CORE-REQ-04` – `07` | 见差距矩阵 |

每个新增方法的交付物：Go 实现、`bridge.ts` 中的类型化方法、`types.ts` 或领域类型模块中的类型、后端测试、视觉测试桩（`frontend/src/visual/app-stub.ts`）中的对应实现。

## AR-13　多会话并排的资源模型

现状：选中会话的运行时状态全应用只有一份（`frontend/src/app/hooks/useSessionRuntimeState.ts`；`CS-14`）。

修订：

```ts
/** 每个被显示的会话一个。由 resources/sessions 管理，按会话 ID 取用并引用计数。 */
export type SessionViewModel = {
  sessionId: string;
  messages: Message[];          // 有界窗口；更早的经"加载更早"分页
  hasEarlier: boolean;
  activity: RuntimeEvent[];     // 至多 180 条
  streaming?: { text: string };  // 正在生成的片段，不进入持久状态
  cursor?: number;              // 层级 2 的游标
  workflow?: WorkflowSummary;
  taskState?: TaskState;
  status: "loading" | "ready" | "error";
};
```

| 规则 | 内容 |
|---|---|
| 生命周期 | 第一个显示它的面板出现时创建并加载；最后一个面板消失后保留 30 秒（便于快速切回），随后释放，只在工作台状态里留下 Tab |
| 上限 | 同时存活的视图模型不超过 `可见面板数 + 2`；超过时按最近最少使用释放 |
| 共享 | 同一会话在 Agents 模式的 Tab 与 IDE 模式的 Agent 面板里显示时，共用一个视图模型 |
| 高频更新 | 流式片段只更新 `streaming`，并经 `requestAnimationFrame` 合并；不触发工作台 Store |
| 草稿 | 每个会话的 Composer 草稿存在视图模型之外的一个小表里（键：会话 ID），视图模型释放时保留，应用退出时丢弃 |

实现方式：把现有 `useSessionRuntimeState` 的逻辑下沉为按会话 ID 取用的模块，现有的单会话用法成为它的一个调用者。这是重构而不是重写，现有测试（`useSessionRuntimeState.test.ts`）作为回归基线。

## AR-14　明确不改变的东西

| 不变项 | 依据 |
|---|---|
| Wails v2、Go 适配层、React + TypeScript | `docs/frontend-architecture.md` §1 |
| 不引入 Node 业务后端 | 原设计"八.设计修订原则" |
| 不引入状态库、路由库、动画库、拖放库 | 现行规范；所需功能可用平台能力实现 |
| 运行状态的唯一事实来源是 `RunSupervisor` | `docs/frontend-architecture.md` §4 |
| 凭据只经 `SaveProviderCredential` 进入 Go，不进入任何前端持久化 | Desktop `AGENTS.md` |
| 隐藏推理不持久、不用于恢复 | 两个仓库的 `AGENTS.md` |
| 中文默认、文案集中 | Desktop `AGENTS.md` |
| 四个验证宽度 1440 / 1180 / 820 / 560 | Desktop `AGENTS.md` |
| 断点常量以代码为准 | `docs/design-system.md` §3 |
| `.tsx` 350 行上限等架构测试 | `frontend/src/test/architecture.test.ts` |

## AR-15　风险登记

| 风险 | 可能性 | 影响 | 缓解 |
|---|---|---|---|
| Core 发版推迟，D 类能力长期不可用 | 中 | 时间线、暂停 / 引导、调试、认知界面延后 | P1、P2 不依赖它；能力探测保证界面不出现空入口 |
| `CORE-REQ-02` 的设计周期长 | 中 | IDE 停在只读 | IDE-0 仍有独立价值；尽早启动 Core 侧的 ADR |
| 编辑器在 WKWebView 中表现不达标 | 低到中 | IDE-1 延后或换引擎 | `EXP-3` 前置；编辑器封装在接口之后 |
| 不引入拖放库，用指针事件实现的 Tab 拖动在 WKWebView 中不够稳 | 中 | 排序、跨组移动体验差 | `EXP-8`；每个拖放都有命令与键盘等价物，拖放不是唯一入口 |
| 多会话并排时内存或帧率不达标 | 中 | 分屏上限下调 | `EXP-5`；上限是可配置的常量 |
| 工作台状态与真实资源不一致（会话已删、文件已移） | 高（必然发生） | 空 Tab、报错 | 恢复时逐项校验；`dropResources` 动作；验收覆盖 |
| `⌘W` 语义变化引起误操作 | 低 | 用户以为会隐藏窗口却关了 Tab | 可用"重新打开已关闭的 Tab"撤销；发布说明 |
| 侧栏宽度过渡在重内容下掉帧 | 中 | 展开 / 折叠卡顿 | `EXP-4`；退路是过渡期间冻结主区内容的重排 |
| 升级 Core 后既有行为回归 | 中 | 现有功能受损 | `AR-11` 步骤 5–7；先预演（`EXP-6`） |
| P1 / P2 与未合入的集成分支（`CS-25`）改动同一批 Shell 文件 | 高（必然发生） | 整合时的合并冲突 | 新代码集中在新文件；对既有 Shell 文件只做最小的接线改动；尽早整合 |
