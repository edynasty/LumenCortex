# LumenCortex Desktop 2.0 完整 15 页面交互与视觉规格（Carbon Review）

> **设计纪律**：本文件覆盖 15 个核心页面。每个页面绝不简化为框图，必须完整给出：**页面区域与组件精确尺寸、React 组件树、视觉层次、完整 8 态矩阵（Default / Hover / Active / Focus / Loading / Empty / Error / Disabled）、以及用户操作与确定性系统结果映射表**。所有图标限定 Lucide React，文案中文默认。

---

## 页面索引总览

| # | 页面名称 | 宿主区域 / 透镜 | Tab Ref / 入口 |
|---|---|---|---|
| 1 | **Home（欢迎页 / 无项目态）** | 全主画布（无 Rail/Sidebar） | 启动无打开项目或关闭当前项目 |
| 2 | **Agents Home（任务台首页）** | Agents 透镜主区（首位固定 Tab） | `{ kind: "home" }` / 活动栏 #1 |
| 3 | **All Sessions（全部会话）** | Agents 透镜主区 | `{ kind: "sessions" }` / 活动栏 #2 |
| 4 | **Agent Session（智能体会话）** | Agents 透镜主区 / IDE 右侧副驾驶 | `{ kind: "session", sessionId }` |
| 5 | **Task Details（任务详情与 DAG）** | Session 内 `任务` 子视图 / 伴随分屏 | `{ kind: "session", view: "tasks" }` |
| 6 | **Agent Inspector（上下文右栏）** | 右侧辅助面板（328px / 抽屉） | `⌘I` / 标题行面板开关 |
| 7 | **IDE Workspace（代码工作区）** | IDE 透镜主区 | `{ kind: "file", checkout, path }` |
| 8 | **Explorer（资源管理器）** | IDE 透镜左侧栏（260px） | IDE 活动栏 #1 |
| 9 | **Search（全局代码搜索）** | IDE 透镜左侧栏 + 固定结果 Tab | IDE 活动栏 #2 / `⇧⌘F` |
| 10 | **Source Control（源代码与工作树）** | IDE 左侧栏 + 主区 Checkout 面板 | IDE 活动栏 #3 / Agents 活动栏 #4 |
| 11 | **Diff Review（语义变更巡检与交付）** | Agents/IDE 主区 / 伴随分屏 | `{ kind: "review", sessionId }` |
| 12 | **Debugger（统一双平面调试器）** | IDE 左侧栏 + 主区断点/底栏 Console | IDE 活动栏 #4 |
| 13 | **Terminal（多标签终端宿主）** | 底部面板（240px 可扩展） | `⌃\`` / 标题行终端按钮 |
| 14 | **Settings（设置视图）** | Tab（已开项目）或 Sheet（欢迎页） | `{ kind: "settings" }` / `⌘,` |
| 15 | **Cognitive Inspector（认知透视）** | 主区 Tab（图谱）+ Inspector Context 分页 | `{ kind: "context" }` / 活动栏 #3 |

---

## 1. Home（欢迎页 / 无项目态）

### 1.1 页面区域、尺寸与布局
```text
┌─ Title Deck (42px, 仅左 76px 红绿灯留白 + 右侧 [⚙ 设置 ⌘,][🔔]) ───────────┐
│                                                                           │
│         ┌─ Center Stage (max-width: 720px, padding: 40px 24px) ─┐         │
│         │  [BrandMark 44×44]                                    │         │
│         │  LumenCortex 桌面认知工作台 (24px Semibold)             │         │
│         │  本地优先多智能体编排与工程检验环境 (13px --fg-3)        │         │
│         │                                                       │         │
│         │  [ 📁 打开项目仓库 (⌘O) (主按钮 36px高) ] [ ⚙ 全局模型设置 ] │         │
│         │                                                       │         │
│         │  最近项目 (最多 8 项 · 每行高 44px · 圆角 10px)           │         │
│         │  ┌───────────────────────────────────────────────────┐│         │
│         │  │ [L] LumenCortex-Core        ~/IdeaProjects/...  ↗ ││         │
│         │  │ [D] LumenCortex-Desktop     [路径缺失 · 移除]    × ││         │
│         │  └───────────────────────────────────────────────────┘│         │
│         └───────────────────────────────────────────────────────┘         │
└───────────────────────────────────────────────────────────────────────────┘
```
- **组件尺寸**：`Title Deck` 42px；中央容器 `max-width: 720px`（`width: min(720px, 100% - 48px)`）；主操作按钮 `height: 36px`、`border-radius: 8px`；最近项目卡片单行 `height: 44px`、`padding: 0 12px`、圆角 `10px`。
- **组件树**：`WelcomeShell` → (`WelcomeTopbar` + `WelcomeHero` + `PrimaryActionRow` + `RecentProjectsList` (`RecentProjectRow` × N) + `SettingsSheet (Modal Host)`).
- **视觉层次**：主焦点 = `打开项目仓库 (⌘O)` 与第一条可用最近项目；次级 = 全局模型配置检查状态（若无有效全局模型，紧邻主按钮下方提示 `2px` 警示条）；三级 = 路径元信息与移除按钮。

### 1.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 透明主面板直接承载在 `--bg-ground` 蓝灰深海渐晕底之上；若尚未配置任何全局模型，在操作行下显示 `36px` 柔光引导条“先配置一个 Provider 模型即可开始”。 |
| **Hover** | 最近项目行背景变为 `--state-hover`，右侧显示 `打开` 箭头（14px）。 |
| **Active** | 点击主按钮触发 `scale(0.985)`（70ms）；打开项目时显示行内加载旋转圈。 |
| **Focus** | `2px` `--focus-ring` 围绕聚焦行/按钮；支持 `↑`/`↓` 在最近项目间移动。 |
| **Loading** | 打开仓库过程中，目标行右侧箭头替换为 `14px` 静态进度指示，其余行禁止重复点击。 |
| **Empty** | 无最近项目时隐藏列表标题，显示虚线引导框（“选择一个本地 Git 仓库以启动工作台”），允许直接拖入文件夹（Wails `OnFileDrop`）。 |
| **Error** | 若路径在磁盘已失效（`missingProjects`），行左侧显示警示圆点 + `路径不存在` 标签，点击改为提供“重新定位”或“从列表移除”。 |
| **Disabled** | 打开项目进行中禁用切换，防止双 Engine 并发初始化。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 点击 `打开项目仓库` / `⌘O` | 调用 Wails 原生目录选择器 → 校验目录 → `OpenWorkspace(path)` → 载入 `Agents Home` 与持久化 Tab。 |
| 点击 `全局模型设置` / `⌘,` | 以 `920×640` Sheet 宿主打开 `SettingsView`，项目相关面板（MCP/Skills/Workspace Trust）保持友好不可用说明（保留现有 `settingsNoProject`）。 |
| 拖入本地文件夹到欢迎区 | 校验为目录后直接触发 `OpenWorkspace(dir)`（需过滤非目录文件并给出 Toast 提示）。 |

---

## 2. Agents Home（任务台首页）

### 2.1 页面区域、尺寸与布局
> **设计立场**：拒绝 Devin 式一上来占满全屏的多列看板，严格贯彻 **Task-First + Precision Triage（任务发起优先 + 需要我裁决分诊）**。

```text
┌─ Agents Home (Main Sheet, 可滚动, 内容列 max-width: 780px 居中) ─────────────┐
│                                                                           │
│  项目脉冲条 (32px, 可选隐藏): [项目名 · branch] · [2 运行中] · [1 待批] · [Core ●] │
│                                                                           │
│  你要让 LumenCortex 完成什么？ (22px Semibold, 顶部留白 28px)                │
│  ┌─ NewTaskComposer (圆角 14px, padding 14px, 阴影 --shadow-composer) ───┐│
│  │ 输入目标、贴入错误日志或拖入代码文件 (⌘↩ 发送 · / 唤出技能)              ││
│  │ [📎 文件/目录] [🌿 隔离工作树 ▾] [🤖 默认编码 Agent ▾] [⚡ 模型 ▾] [▶] ││
│  └───────────────────────────────────────────────────────────────────────┘│
│                                                                           │
│  需要你裁决 (Needs Attention, 仅当 count > 0 时渲染, 每行 52px, 圆角 10px)   │
│  ┌───────────────────────────────────────────────────────────────────────┐│
│  │ ⚠ [工作流闸门] auth-refactor · 等待确认写入 migration_004.sql  [去审批] ││
│  │ ✕ [已中断]     bench-runner · 上下文超限建议折半重试            [继续]   ││
│  └───────────────────────────────────────────────────────────────────────┘│
│                                                                           │
│  正在运行 & 最近交付 (Active & Recent, 最多展示 6 行, 底部 [查看全部会话 →])   │
│  ┌───────────────────────────────────────────────────────────────────────┐│
│  │ ● fix-lsp-status   · 正在执行 go test ./internal/backend   2m · wt/lsp ││
│  │ ✓ api-pagination   · 已通过 3/3 Check · 待应用至主工作区     18m · [去交付]│
│  └───────────────────────────────────────────────────────────────────────┘│
└───────────────────────────────────────────────────────────────────────────┘
```
- **组件尺寸**：居中主列 `max-width: 780px`（`560px` 窗宽时左右内边距 `16px`）；Composer 最小高度 `112px`，输入框可自动增高至 `260px`；Triage 列表每行 `52px`（两行结构：主标题+徽标 / 当前子任务+工作树+耗时）。
- **组件树**：`AgentsHomePage` → (`ProjectPulseHeader` + `NewTaskComposer` (`ContextAttachments` + `EnvironmentStrip` + `SubmitPill`) + `AttentionTriageSection` + `ActiveRunsSummarySection` + `AllSessionsLinkFooter`).
- **视觉层次**：1. Composer 输入框与主发送按钮（绝对视觉中心）；2. 琥珀色/珊瑚红“需要你裁决”行；3. 静谧的运行摘要行。

### 2.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 首页固定为 `agentsTabs[0]`（不可关闭），左侧带主页图标；若有待审批项，首页 Tab 图标右上角显示 `6px` `--warn` 静态圆点。 |
| **Hover** | 分诊行背景 `--state-hover`，右侧显现快捷动词按钮（`去审批` / `继续` / `去交付`）。 |
| **Active** | 键盘上下选中分诊行显示 `--state-selected`；点击发送后主发送按钮转入微弱脉冲并立即创建并聚焦新 Session Tab。 |
| **Focus** | 打开 `Agents Home` 时焦点默认落在 Composer `textarea`（除非用户刚通过键盘返回）。 |
| **Loading** | 初次打开项目等待 `GetState` 时，分诊区显示 3 条 `52px` 静态占位骨架块（无闪烁流光）。 |
| **Empty** | 无活跃/历史会话时，Composer 下方仅展示 3 个由当前项目语言/结构生成的静态意图建议 Chip（如“审计当前 Git 未提交改动”、“运行测试并定位失败”），无大面积插画。 |
| **Error** | 未配置有效模型或 `Core` 健康异常时，Composer 顶部嵌入一行 `32px` `--bad-soft` 横幅 + 直接跳 `Settings > 模型与智能体` 按钮，发送按钮保持禁用。 |
| **Disabled** | 运行并发达到 `ConfigState.concurrency.max.maxAgents` 上限时，Composer 提示“并发已满（N/N），新任务将排队或请先暂停旧会话”。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 输入目标 + 按 `⌘↩` | 调用 `CreateSession` + `StartAgent` → 立即在 Title Deck 新建并激活对应 `Session Tab` → 保持 `Agents Home` Tab 干净重置。 |
| 拖入文件/选区到 Composer | 自动添加上下文附件 Chip（`File` 或 `Dir`）；保留草稿直至发送或关闭项目。 |
| 点击“去审批” / “去交付” | 打开/聚焦目标 `Session Tab` 并直接滚至审批卡片或切入 `changes` 巡检视图。 |

---

## 3. All Sessions（全部会话）

### 3.1 页面区域、尺寸与布局
- **组件尺寸**：顶部控制带高 `44px`（搜索框 `flex: 1 max-w: 280px` + 状态筛选 Chips + 视图模式切换 `[ 列表 | 看板 ]` + 批量操作条）；表格行高 `44px`（Compact 模式 `36px`）；看板模式下分为由 Core 派生出的 **4 列**（`待命/创建` · `运行中` · `需要关注 / 闸门` · `已完成`），每列最小宽 `268px`、`gap: 10px`、横向可滚。
- **组件树**：`AllSessionsPage` → (`SessionsToolbar` (`FilterChips` + `SortSelect` + `ViewModeSegmented` + `BulkActionBar`) + (`SessionsDataTable` | `SessionsKanbanBoard`) + `PaginationFooter`).
- **视觉层次**：默认采用**高密度表格式列表（List View）**，看板作为可选切换视图；“需要关注”与“运行中”卡片顶部带 `2px` 语义色顶线。

### 3.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 展示当前项目分页会话（单页 ≤100 条），支持展开父会话查看缩进子会话（Worker Tree）。 |
| **Hover** | 列表行/看板卡片显现 Checkbox 多选框与快捷操作（固定为 Tab、重命名、归档）。 |
| **Active** | 多选勾选 ≥1 行后，顶部过滤条原地交叉淡入替换为批量动作栏（`已选 N 项 · [归档] [取消归档]`，不执行高危批量删除）。 |
| **Focus** | 表格支持 `↑/↓` 移动、`Space` 勾选、`Enter` 打开为 Tab；看板卡片禁用拖拽跨列修改运行状态（防误操作）。 |
| **Loading** | 翻页或切换筛选条件时底部显现 `2px` 静态加载条，已有列表不清空避免闪烁。 |
| **Empty** | 搜索/筛选无匹配时显示“没有符合筛选条件的会话” + 一键“清除筛选条件”。 |
| **Error** | `ListSessions` 调用失败显示行内重连提示条 + `重试` 按钮。 |
| **Disabled** | 运行中的会话行禁止勾选批量归档（Checkbox 置灰并带 Tooltip：“运行中的会话不能归档”）。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 点击行/卡片标题 | 在 `agentsTabs` 中激活或新建 `{ kind: "session", sessionId }` Tab。 |
| 切换 `列表｜看板` | 状态持久化至本地视图偏好；看板列实时映射 `Session.status`，绝不支持拖拽卡片强行改写 Core 状态。 |
| 点击卡片上显式动作按钮 | 对 `waiting_gate` 显示 `前往审批`；对 `interrupted` 显示 `继续运行`；对 `completed` 显示 `巡检交付`。 |

---

## 4. Agent Session（智能体会话）

### 4.1 页面区域、尺寸与布局
```text
┌─ PageBar (36px, 主区顶部, 底部 1px --line) ──────────────────────────────────┐
│ [父会话 ‹] [🌿 wt/fix-auth ▾]               [■ 停止 / ▶ 继续] [对话｜变更｜任务] │
├─ 主流滚动区 (.ledger-scroll, 内容列 max-width: 760px 居中, padding: 16px 24px) ─┤
│  [历史分页条: ↑ 加载更早消息 (剩余 24 条)]                                   │
│  ┌─ User Goal / Turn Bubble (右/左通栏对齐, --r-md 10px, 微弱底色) ───────┐  │
│  │ 目标：重构 OAuth 回调校验并补齐单元测试                                  │  │
│  └───────────────────────────────────────────────────────────────────────┘  │
│  ┌─ WorkGroup (可折叠工具作业组, 默认已完工折叠为 1 行, 运行中自动展开) ────┐  │
│  │ ⚙ 探索认证模块 · 5 次读取与检索 · auth.go, token_test.go          [展开]│  │
│  └───────────────────────────────────────────────────────────────────────┘  │
│  ┌─ ApprovalCard (工作流闸门 / 委派提案, --warn-soft 边框, 圆角 10px) ─────┐  │
│  │ ⚠ 闸门确认：即将执行数据库迁移脚本 0005.sql       [拒绝] [批准并继续]     │  │
│  └───────────────────────────────────────────────────────────────────────┘  │
│  ┌─ Outcome / CheckCard (Completion Gate 真实校验输出) ────────────────────┐  │
│  │ ✓ go test ./internal/auth (14 passed · 1.2s)                           │  │
│  └───────────────────────────────────────────────────────────────────────┘  │
├─ 固定底部 Composer 区 (padding: 8px 24px 16px, max-width: 760px) ───────────┤
│  [排队队列预览条: ⏳ 1 条待发送指令 (可编辑 / 撤销)]                        │
│  [ 输入追问、修正方向 (Enter 发送 / ⌘Enter 排队 / Esc Esc 中断)          [▶] ] │
└─────────────────────────────────────────────────────────────────────────────┘
```
- **组件尺寸**：`PageBar` 高 `36px`；对话列宽 `max-width: 760px`（与 `--reading-w` 一致）；Tool WorkGroup 折叠态高 `34px`，展开后每个调用项 `28px` 可点击聚焦 Inspector；底部 Composer 最小 `88px`、最大 `220px`。
- **组件树**：`SessionWorkspaceHost` → (`PageBar` + `ThreadTranscriptLedger` (`LoadOlderBanner` + `MessageBubble` + `WorkGroup` + `ApprovalCard` + `TaskResultNotice` + `RecoveryDecisionBanner` + `ThreadOutcome`) + `QueuedSteerTray` + `ThreadComposer`).
- **视觉层次**：正在执行的 WorkGroup / 待处理 `ApprovalCard` 拥有最高亮度对比；已完成的历史工具组自动折起为一句话摘要；**严禁出现任何隐藏思考（thinking/CoT）折叠框**。

### 4.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 平静呈现历史轮次、Tool WorkGroup 与最新回复；`PageBar` 展示 worktree 状态。 |
| **Hover** | 消息块右上角显示 `复制`、`引用进新任务`、`存入 Thread Note`（`RememberAction`）；WorkGroup 悬停高亮可点进 Inspector。 |
| **Active** | 运行中在最底部显示单行 `.lumen-indicator` 动效 + 当前活动动作摘要（如“正在写入 auth_test.go”），**输入框保持完全可输入状态，绝不灰锁！** |
| **Focus** | 点击任意 Tool Call 行或文件修改胶囊，若右侧 Inspector 打开则同步切换主体至该 `ToolCall`/`File`；聚焦 Composer 支持 `↑` 调出未发送草稿历史。 |
| **Loading** | 切换会话时先显示单框骨架而不闪烁上一会话旧内容（继承 `useSessionRuntimeState` 竞态丢弃保护）。 |
| **Empty** | `created` 状态尚无消息时显示Goal 摘要与“准备就绪，点击发送或按 ⌘↩ 启动”。 |
| **Error** | `failed` / `interrupted` 底部展示 `RecoveryBanner`：清晰列出 Core `ExitCause.Kind`（如 `provider:availability` / `window_overflow`）、Decision Log 中的候选模型切换记录，并提供 `重试` / `压缩并继续` / `打开运行日志` 按钮。 |
| **Disabled** | 若会话锁由外部 CLI 进程持有（`runningElsewhere` / `ErrRunHeld`），顶部显示只读警示条，禁止本地同时 Start 冲突运行。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 运行中按 `Enter` / `⌘Enter` | 调用 Core `SteerAgent` 或挂入客户端可编辑排队队列，在输入栏上方显示可编辑/可取消芯片。 |
| 3 秒内连按 `Esc Esc` | 触发防误触取消确认或立即调用 `CancelAgent`（等同点击 `PageBar` 的 `停止`）。 |
| 点击 `PageBar` 的 `变更` | 当前 Tab 内切换至 `Diff Review` 视图（压入 Tab 导航历史，`⌘[` 返回对话）。 |
| 点击 Worktree 药丸中的 `在 IDE 中打开` | 触发 `⌘E` 切换至 IDE 透镜，并将 Explorer/LSP/Git 自动系留到该 Worktree。 |

---

## 5. Task Details（任务详情与 DAG）

### 5.1 页面区域、尺寸与布局
- **定位**：位于 Session 内部 `PageBar` 第三个页签 `任务`（也可通过 `⌘\` 在伴随分屏中与对话并排），消费 Core `TaskState`、`HubSnapshot` 与 `GetWorkerTree`。
- **组件尺寸**：顶部目标与分辨率栏高 `56px`（显示 `sessions.goal` 与 ADR-0006 `Resolution` 标签）；主体双栏（左侧 `60%` 为 Work Unit DAG 有向图/列表，右侧 `40%` 为选中单元的 Check 实测输出与 Worker Lease 详情；窗宽 `<1040px` 上下堆叠）。
- **组件树**：`TaskDetailsView` → (`GoalAndResolutionHeader` + `WorkUnitGraphOrList` (`WorkUnitCard` × N) + `SubagentTreeList` + `UnitEvidencePanel` (`CheckVerdictList` + `HubControlBar`)).
- **视觉层次**：阻塞/失败的 Work Unit 与未通过的 Check 红/琥珀徽标处于第一视线；已完成单元自动收缩为紧凑绿色计数。

### 5.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 展示全部 `WorkUnit` 状态（`pending / in_progress / completed / blocked`）、依赖连线、Task Lease 持有者及子会话 Worker 状态。 |
| **Hover** | 悬停某个 `WorkUnit` 时，画布高亮其上下游 `DependsOn` 节点并淡化无关节点。 |
| **Active** | 选中单元在右侧面板展开全部关联 Check（命令、退出码、实测 stdout 节选与耗时）。 |
| **Focus** | 支持方向键遍历 DAG 节点、`Enter` 跳转对应子 Agent 会话。 |
| **Loading** | 初次拉取 `HubSnapshot` 与 `TaskState` 显示图谱轮廓骨架。 |
| **Empty** | 纯问答型会话无 WorkUnit 时显示“当前为单轮对话模式，未拆分子任务单元”，并允许快速点击“启用结构化 Hub 任务图”。 |
| **Error** | `TaskState` 或 Check 执行异常标明失败 Check 名称与退出码，并提供 Hub `RetryTask`（需 Core HEAD Hub 能力）入口。 |
| **Disabled** | 运行中的 Hub 图禁止修改历史已完成单元的依赖拓扑（`ConfigureHub` 只在空闲根会话可用）。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 点击子 Worker 节点 | 在当前透镜新开/聚焦该子会话 Tab，并在其 `PageBar` 保留返回父会话的面包屑。 |
| 点击 `复验 Check` | 调用 Core `VerifyDelivery` 只读重跑校验，不重启 Agent、不改动代码。 |

---

## 6. Agent Inspector（上下文右栏）

### 6.1 页面区域、尺寸与布局
- **组件尺寸**：宽度默认 `328px`（范围 `280px–520px`），圆角 `--r-pane (14px)`；头部高 `40px`（`分段页签` + `主体钉住图钉按钮 📌` + `关闭 ×`）；主体采用 `5 个精简分页`：`任务(Task)` · `文件与租约(Files)` · `上下文(Window)` · `检查(Checks)` · `运行(Run)`。
- **组件树**：`InspectorHost` → (`InspectorSubjectHeader` + `SegmentedControl(5)` + (`TaskStatePanel` | `FilesAndLeasesPanel` | `WindowBudgetPanel` | `ChecksPanel` | `RunAndHubPanel`)).
- **视觉层次**：头部明确显示**当前检查主体（Subject Chip）**——例如 `主体：会话 #12` 或 `主体：调用 #42 (edit_file)`；钉住状态下主体胶囊呈现蓝色高亮。

### 6.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 跟随当前活动会话自动切换主体；各 Section 以 `1px` 分隔线安静分隔，绝不套多层嵌套阴影卡片。 |
| **Hover** | 列表项（文件、检查命令、子 Agent）悬停显现跳转箭头（打开 File / 跳到终端 / 打开子会话）。 |
| **Active** | 分页切换仅对主体做 `110ms` `opacity` 淡入；钉住图标按下后切换为实心 `--accent`。 |
| **Focus** | `⌘I` 切换开关；内部控件完全键盘可达；支持调整宽度的 ARIA Separator（`←/→` 每步 12px，`⇧` 48px）。 |
| **Loading** | 切换检查主体超过 `120ms` 未返回时在局部 Section 显示微弱占位行。 |
| **Empty** | 未选中任何工具或新会话暂无文件变更时展示紧凑单行说明（如“本会话尚未产生文件修改或写租约”）。 |
| **Error** | 某面板数据读取失败（如 LSP 未启动）仅在该 Section 内展示错误和“启动 LSP”修复按钮，不崩溃整个右栏。 |
| **Disabled** | 会话运行期间，`Run` 分页中的“切换基础策略档位”锁定只读并标明“运行中不可变更天花板”。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 点击工具调用后再切回另一会话 | 若未钉住（Unpinned），Inspector 自动切为新会话；若已钉住（Pinned），保持原主体对比查看！ |
| 在 `Files` 分页点击某被租约文件 | 若已开 IDE 透镜直接高亮，否则切入 Diff Review 或打开预览弹窗。 |

---

## 7. IDE Workspace（代码工作区）

### 7.1 页面区域、尺寸与布局
- **定位**：IDE 透镜（`⌘E`）下的中央主画布，承担多文件代码阅读/编辑、写租约保护、LSP 语义导航及伴随分屏。
- **组件尺寸**：
  - 主编辑器顶部 Breadcrumb 栏高 `28px`（`Checkout 药丸 › 目录路径 › 当前符号名` + 右侧 `写租约状态徽标` + `Split Right ⌘\` 按钮）。
  - 代码区域（CodeMirror 6 封装于 `ide-workspace/editor`）：行号槽 `48px`（含 Git 增删色带 + Breakpoint 槽 + WriteLease 脉冲边线），字体 `12.5px` `--font-mono`，行高 `1.55`。
  - 若开启 `⌘\` 伴随分屏，两侧平分且单侧 `min-width: 380px`，伴随窗顶部渲染 `28px` `CompanionHeader`（禁止第二行完整 Tab 条）。
- **组件树**：`IDEWorkspaceCanvas` → (`EditorBreadcrumbsBar` + `ExternalFileBanner (若修订漂移)` + `WriteLeaseProtectionBar (若被 Agent 锁定)` + `CodeMirrorEditorAdapter` + `Optional<CompanionSplitPane>`).
- **视觉层次**：代码正文占据 90%+ 视觉权重；编辑器边框绝对安静；只在发生**外部冲突**或**Agent 写租约占锁**时在顶部出现克制的 `32px` 提示条。

### 7.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 语法高亮、折叠箭头、当前行微弱高亮、LSP 诊断波浪线（红/琥珀）清晰可见。 |
| **Hover** | 停留在符号上 `300ms` 请求 Core `LSPHover` 显示轻量浮动文档卡；悬停行号槽显现虚线断点圆点。 |
| **Active** | 编辑未保存时 Title Deck 对应 Tab 标题右侧的 `×` 变为 `6px` 实心圆点（Dirty Mark，Hover 时恢复为 `×`）。 |
| **Focus** | 编辑器获得焦点时 Status Strip 右侧实时点亮 `Ln X, Col Y · UTF-8 · Spaces: 2`；`⌘G` 跳行、`F12` 跳定义、`⇧F12` 查引用。 |
| **Loading** | 打开 >1 MiB 文件时先展示加载进度；超过 `4 MiB` 上限或二进制文件展示安全回退卡（含“在 Finder 显示”按钮）。 |
| **Empty** | `ideTabs` 全部关闭时，主区显示优雅快捷键索引卡（`⌘P` 快速打开文件、`⇧⌘F` 全局搜索、`⌘E` 返回 Agents 任务台）。 |
| **Error** | 保存时若 Core `CommitHostEdit` 返回 `BaseRev` 冲突，顶部展示冲突条（`[查看差异] [覆盖保存] [放弃并重载]`）。 |
| **Disabled (Lease Protected)** | 当某 Agent 会话正持有该文件 `WriteLease` 时，编辑器切换为**租约只读态**，顶部呈现 `--lease-soft` 青蓝条：“Session #12 正在修改此文件 (TTL 42s) · [请求释放并接管]”。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 按 `⌘S` 保存 | 调用 Core `CommitHostEdit(path, baseRev, content, actor="user")` → 校验租约与修订 → 更新磁盘并触发 `edit.committed` 事件。 |
| 划选代码按 `⌘L` | 直接把 `file:startLine-endLine` 封装为可追溯 Provenance 胶囊送入右侧 Co-Pilot（或最近活跃的 Agents 会话输入框）。 |
| 按 `⌘\` | 将当前文件（或最近文件）在右侧 Companion Split 打开，支持主编代码+右看 Diff 或同文件上下对照。 |

---

## 8. Explorer（资源管理器）

### 8.1 页面区域、尺寸与布局
- **位置与尺寸**：IDE 透镜左侧栏（默认 `260px`）。顶部 `36px` **Checkout Context 切换栏**（明确显示当前树读自 `Main` 还是 `wt/fix-auth`，一眼防止改错工作树！）+ `28px` 快速过滤框；树节点每行高 `24px`（Compact）或 `26px`（Comfortable），每级缩进 `14px`。
- **组件树**：`ExplorerSidebar` → (`CheckoutHeaderBar` + `TreeFilterInput` + `VirtualizedFileTree` (`TreeRow` × N: `IndentGuide` + `Chevron` + `FileIcon` + `Name` + `GitBadge (M/A/U)` + `WriteLeaseDot`) + `ContextMenu`).
- **视觉层次**：文件名（`--fg` / 忽略文件 `--fg-4`）> Git 修改色标 > 右端青色 `Lease` 锁小标。

### 8.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 懒加载目录，支持折叠全部与定位当前活动文件。 |
| **Hover** | 悬停目录行右侧显现快捷按钮（`新建文件`、`新建文件夹`、`刷新`）。 |
| **Active** | 与当前聚焦编辑器 Tab 联动选中（`--state-selected`）。 |
| **Focus** | 完整 `role="tree"` 键盘导航：`↑/↓` 移动、`→` 展开或进入子项、`←` 收起或跳回父目录、`Enter` 固定打开、`Space` 预览打开、`F2` 重命名。 |
| **Loading** | 展开大目录时箭头位显示静默加载点，不阻塞树中其他目录交互。 |
| **Empty** | 过滤词无命中时展示“工作区中无匹配文件” + 清除过滤按钮。 |
| **Error** | Worktree 目录已被外部清理时，顶栏提示失效并一键切回 `main`。 |
| **Disabled** | **Read-Only Worktree / Leased Folder**：若当前 Checkout 绑定到一个禁止宿主改写的只读会话或节点，新建/重命名/删除菜单禁用并说明原因。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 单击文件 | 在 IDE 栏以 **Preview Tab（斜体）** 打开（复用意图，不炸 Tab 栏）。 |
| 双击文件 / 拖拽入主区 | 打开为**固定普通 Tab**；拖拽至右半屏触发 Companion Split。 |
| 右键文件 | 菜单：`打开` · `在右侧分屏打开` · `引用到 Agent ⌘L` · `新建/重命名/删除 (CORE-REQ-02)` · `复制相对路径` · `在 Finder 中显示`。 |

---

## 9. Search（全局代码搜索）

### 9.1 页面区域、尺寸与布局
- **位置与尺寸**：IDE 左侧栏（`260px`），同时支持一键 **“固定结果到主区 Tab”**（`{ kind: "search", id }`，方便大规模重构逐条排查）。
- **组件尺寸**：顶部输入区高 `96px`（查询框 `30px` + 内联开关 `[.* 正则] [Aa 大小写] [\b 全词]` + `包含/排除 Glob` 折叠抽屉 + Checkout 范围标签）；结果树采用虚拟列表，文件路径头行 `28px`、命中预览行 `22px`（等宽 `11.5px` + 匹配词 `--warn-soft` 高亮）。
- **组件树**：`SearchSidebar` → (`SearchInputHeader` + `IncludeExcludeDrawer` + `SearchStatsBar` + `VirtualizedSearchResults` (`FileMatchGroup` + `LineMatchItem`)).

### 9.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 按 `⇧⌘F` 聚焦输入框；若编辑器中有选中文本，自动预填选区。 |
| **Hover** | 命中行右侧出现 `引用到 Agent` 与 `隐藏此项` 小图标。 |
| **Active** | 点击命中行在主区编辑器中定位到精确行列并短暂高亮该行（1.5s 淡出）。 |
| **Focus** | `Enter` 执行搜索，`F4` / `⇧F4` 在所有结果间顺/逆序跳转。 |
| **Loading** | `150ms` 防抖检索中在统计条右侧显示加载指示（依托 Core `SearchText` ripgrep）。 |
| **Empty** | 无结果时提示“未找到匹配项”，若开启了过滤 Glob 则高亮提示“当前受限于过滤条件”。 |
| **Error** | 正则表达式语法错误（待 `CORE-REQ-04` 落地后）在输入框下方给出红色语法报错提示。 |
| **Disabled** | 在扩展正则选项未获得 Core 支持前，通过能力探测隐藏或标记“当前 Core 版本仅支持字面量检索”（不渲染假开关）。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 点击“在 Tab 中打开结果” | 在主区创建持久化搜索结果 Tab，允许全屏对照展开上百个命中文件。 |
| 点击某命中行 | 触发 IDE 编辑器打开并跳至 `(line, column)`，记录进 IDE 导航历史栈。 |

---

## 10. Source Control（源代码与工作树）

### 10.1 页面区域、尺寸与布局
- **设计承接与升级**：保留 LC 已验证的优秀“Checkout-Centric（主工作区 + 会话 Worktree 并列切换）”模型，拆分为清晰的两部分：
  - **IDE 左侧栏视图（260px）**：`Checkout 切换器（Main / N 个活跃 Worktree）` + `Commit 输入框 & 提交按钮` + `已暂存更改 / 未暂存更改 / 未跟踪` 树形列表（每行 26px，带 `+ / - / ↩` 行内动作）+ `Worktree 冲突预检摘要`。
  - **主区详览视图**（点击某改动文件或 Worktree Handoff 卡打开）：调用现有的 `ScmCheckoutView` + `ScmWorktreeView` + `ScmBranchGraph` 拓扑图。
- **组件树**：`ScmSidebar` → (`CheckoutSelector` + `CommitBox` + `StagedChangesSection` + `WorkingChangesSection` + `WorktreeStatusSection`).

### 10.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 明确区分当前选中的是 `Main` 还是某个 `Session Worktree`；活动栏角标数字实时显示活跃改动文件总数。 |
| **Hover** | 文件行悬停显示 `暂存(+)` / `取消暂存(-)` / `还原(↩)` / `打开 Diff`。 |
| **Active** | 选中文件在主区加载 Diff Viewer（IDE 模式下以 Preview Tab 复用打开）。 |
| **Focus** | `⌘↩` 在 Commit 输入框内直接提交已暂存更改。 |
| **Loading** | 执行 `git status` / `WorktreeHandoffPlan` 计算时按钮显示加载圈并锁定重复提交。 |
| **Empty** | 工作区干净时提示“工作树干净”，若存在已完工但尚未合入的会话 Worktree，自动在下方列为“待交付工作树”。 |
| **Error** | Git 提交失败或 `ApplySessionWorktree` 检测到文件重叠冲突（`OverlappingFiles`）时，用红色列表精确指出冲突文件并提供“打开双端差异”入口。 |
| **Disabled** | 目标会话仍在 `running` 时，禁止执行 Worktree 清理或应用，并提示“请等待运行结束或先停止会话”。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 点击文件 | 在主区打开 Unified/Split Diff（IDE 模式支持 `跳转至源文件`）。 |
| 点击 `准备交付 Worktree` | 调用 `WorktreeHandoffPlan(sessionId)` 检查源/目标脏状态、未应用提交与重叠文件，打开 `Diff Review & Land` 引导视图。 |

---

## 11. Diff Review（语义变更巡检与交付）

### 11.1 页面区域、尺寸与布局
- **差异化创新承接**：结合 Devin Review 2.0 的语义巡检思路与 LC Core 的 `VerifyDelivery` / `WorktreeHandoffPlan` 真实门禁，彻底超越纯字母序 Diff 查看器。
- **组件尺寸**：顶部 `44px` **交付判决条**（左侧：Work Unit 分组筛选 + `[统一 | 并排]` 切换 + 仅看“自上次巡检后新增”；右侧：`Check 证据徽标 (3/3 通过)` + 主绿色动作按钮 `[应用到主分支 (Land)]`）；左内嵌 `220px` 变更文件导航栏（按修改归属分组：**Agent 本轮改动** vs **人类共编改动** vs **未提交脏文件**）；右侧主画布渲染代码 Diff。
- **组件树**：`DiffReviewWorkspace` → (`DeliveryVerdictHeader` + `ReviewFileTreeSidebar` + `ReviewDiffCanvas` (`HunkHeader` + `SyntaxLineDiff` + `InlineCommentToAgentButton`) + `WorktreeHandoffModal`).

### 11.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 自动按语义/任务组排序展示改动文件，每个 Hunk 头部可一键点击“引用此 Hunk 向 Agent 提问”。 |
| **Hover** | 行号旁显示 `+` 评论按钮（`⌘L` 携带精确 file/hunk 上下文跳转回会话）。 |
| **Active** | 选中左侧文件时右侧瞬时定位并显示文件级 `+add -del` 计数与修改归属标签（`Agent` / `User`）。 |
| **Focus** | 支持 `n` / `p` 或 `Alt+↓` / `Alt+↑` 在变更 Hunk 间快速跳阅。 |
| **Loading** | 大型 Diff（>2000 行）分段虚拟加载，单文件折叠防止卡死 WKWebView。 |
| **Empty** | 会话未修改任何文件时显示“本会话为只读分析，未产生代码变更”。 |
| **Error** | 若 `VerifyDelivery` 返回 `failed` 或 `OverlappingFiles` 非空，主交付按钮变为警戒态并展开阻塞详情。 |
| **Disabled** | 未通过必选 Check 门禁时，`应用到主分支` 处于受控状态（可查看原因或由用户显式确认覆盖风险）。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 点击 Hunk 旁 `质疑/追问` | 将 Hunk 内容作为结构化引文注入当前会话 Composer，切回对话或直接发给 Agent 修复。 |
| 点击 `应用到主分支` | 弹出预检确认框（列出提交数、影响文件、目标分支状态）→ 调用 Core `ApplySessionWorktree` → 成功后询问是否清理工作树。 |

---

## 12. Debugger（统一双平面调试器）

### 12.1 页面区域、尺寸与布局
> **LC 独有优势**：将 Core HEAD 已实现的 `AgentDebugSnapshot / ControlAgentDebug`（Agent 运行循环控制面）与 `DAP Debugger`（真实程序断点、栈帧、变量求值）**收编入同一个协调调试视图**，而非拆成两处碎片。
- **组件尺寸**：
  - 顶部 `38px` 统一控制浮条（居中或停靠顶部）：左侧目标选择器 `[Agent 执行调试 | 程序 DAP 调试]`；中段控制按钮 `[继续 F5] [单步跳过 F10] [单步进入 F11] [暂停] [接管 Takeover] [断开]`；右侧 `授权状态开关（DebugGrant）`。
  - 左侧栏（`260px`）上下分成 4 个可折叠手风琴 Section：① **Agent 运行控制器 & 决策断点**（Step前/工具调用前/完结门禁前暂停）；② **DAP 线程与调用栈（Threads & CallStack）**；③ **变量与监视表达式（Scopes & Variables & Watch）**；④ **断点清单（Breakpoints）**。
  - 主区代码编辑器显示高亮当前执行行（`--warn-soft` 黄底）+ 行号断点红点；底栏自动切至 `调试控制台（Debug Console）`。
- **组件树**：`UnifiedDebuggerHost` → (`DebugToolbar` + `DebugSidebar` (`AgentDebugSection` + `DAPGrantBanner` + `CallStackSection` + `VariablesWatchSection` + `BreakpointsSection`) + `EditorDebugGutterLayer` + `DebugConsolePanel`).

### 12.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 未启动调试时，左侧栏顶部清晰展示可用 DAP 适配器列表（如 `lldb-dap`、`dlv` 是否已安装及版本号）+ 启动配置表单 + 当前活跃会话的 Agent 断点开关。 |
| **Hover** | 断点槽悬停出现半透明红点；变量树悬停显示完整类型与路径复制按钮。 |
| **Active** | **协同接管态（Owner / Epoch 模型）**：顶部明确显示当前调试控制权归属 `Owner = Agent` 还是 `Owner = User`；当 Agent 把程序跑断在某一行时，用户可点击 `接管控制权（DebugTakeover）` 亲自单步检查变量。 |
| **Focus** | 键盘支持标准 `F5 / F10 / F11 / ⇧F11`；选中调用栈某帧，主编辑器立即跳至该源文件的精确行号。 |
| **Loading** | 等待 `DebugControlAndWait` 响应时步进按钮短暂不可连点，显示“等待目标命中断点…”。 |
| **Empty** | 无调试会话且本机未检出适配器时，给出友好的依赖指引（例如如何安装 `dlv` / `lldb-dap`）。 |
| **Error** | 当发出的指令 `Revision / Epoch` 过期（例如 Agent 已抢先恢复执行），收到 Core `ErrDebugStale` 时不静默重试，立即刷新最新快照并用黄色 Toast 告知“状态已更新，请基于最新帧操作”。 |
| **Disabled** | 未打开 Core `SetDebugGrant` 授权开关时，敏感求值（`DebugEvaluate` with sideEffects）与附加动作禁用并高亮授权引导按钮。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 勾选 Agent 断点（如“下次工具执行前暂停”） | 调用 `ControlAgentDebug` 更新断点并递增 `Revision`；Agent 命中时状态转暂停，主区高亮待执行工具参数，允许用户审查或修改方向后放行。 |
| 点击 `接管控制权 (Takeover)` | 调用 `DebugTakeover` 夺取 `Owner` 纪元，防止 Agent 与人类同时发 `Step` 互相冲突。 |
| 在调试控制台输入表达式 | 带 `sideEffects` 显式开关调用 `DebugEvaluate`，输出结果树。 |

---

## 13. Terminal（多标签终端宿主）

### 13.1 页面区域、尺寸与布局
- **升级要点**：释放 Go 侧已支持 **最多 8 个并发 PTY** 的真实能力（目前 `TerminalPanel.tsx` 前端只挂了 1 个）。
- **组件尺寸**：底部面板高 `240px`（`140px–max`）；顶部面板条高 `32px`：左侧 `4 个宿主Tab [终端 · 问题 · 输出 · 调试控制台]`；右侧（终端页激活时）渲染 **PTY 子页签栏（`zsh-1` · `wt/auth · zsh-2` `+` `🗑`）** + `最大化/还原` + `关闭 ×`。
- **组件树**：`BottomPanelHost` → (`BottomPanelHeader` + (`MultiTerminalManager` (`TerminalTabBar` + `XtermInstance` × N) | `ProblemsPanel` | `RuntimeOutputPanel` | `DebugConsolePanel`)).

### 13.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 首次打开后按需挂载 xterm 实例（延迟分包），关闭底部面板仅 `hidden` 不杀进程；终端配色严格读取 `--bg-window` / `--fg` / `--accent` Token。 |
| **Hover** | 选中终端文本时右上角或选区旁浮现轻量动作胶囊 `[⌘L 引用给 Agent]`。 |
| **Active** | 当前聚焦终端 Tab 高亮并标明绑定的工作目录（`main` 或 `wt/fix-auth`）。 |
| **Focus** | 终端获焦期间，除白名单全局键（`⌘K`、`⌘W`、`⌘,`、`⌘N`、`⌘B`、`⌘J`、`⌃\``、`⌘L`）外，**所有快捷键与中文输入法组合键全部直通 Shell**（继承 `inTerminal: true` 契约）。 |
| **Loading** | PTY 创建中显示 `正在启动登录 Shell…`。 |
| **Empty** | 若所有 PTY 被关闭，显示居中按钮“新建终端（绑定到当前工作区）”。 |
| **Error** | PTY 异常退出（非零退出码）在顶部保留 1 行退出状态提示并提供“重启终端”。 |
| **Disabled** | 达到 Go 侧 `8` 个并发 PTY 上限时，`+` 新建按钮禁用并 Tooltip 提示“已达并发终端上限（8）”。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 点击 `+` 或下拉选择“在当前 Worktree 打开终端” | 调用 `TerminalStart(cwd)` 创建绑定特定工作树目录的登录 Shell。 |
| 划选错误输出按 `⌘L` | 提取选中终端文本（限有界长度 4KiB）封装为终端引用芯片注入活跃对话或右侧 Co-Pilot。 |
| 拖动底部高度分隔条 | 拖动期间暂停 xterm `fit()` 逐帧重排；松手 / `transitionend` 时一次性通知全部可见 xterm 同步尺寸。 |

---

## 14. Settings（设置视图）

### 14.1 页面区域、尺寸与布局
> **完整设计另见独立详版《CARBON_SETTINGS_DESIGN.md》**，本节给出页面级结构约束。
- **组件尺寸**：双宿主复用单一 `SettingsView`（已打开项目 = 主区普通 Tab；无项目 = `920×640` Sheet）。左侧导航宽 `224px`（窗口 `<760px` 收为 `56px` 图标栏），顶部内嵌 `32px` **实时搜索框 (`⌘F`)** + **6 大域名导航**（通用与外观 · 模型与智能体 · 工作区与编辑器 · 工具安全与审批 · 认知与验证 · 快捷键与诊断）；右侧内容列宽 `max-width: 760px`（Provider 矩阵放宽至 `920px`）。
- **组件树**：`SettingsHost` → `SettingsView` → (`SettingsSearchBox` + `SettingsDomainNav` + `SettingsHeader` + `SettingsPaneContent` + `UnsavedDraftActionBar`).

### 14.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 每个设置项右侧或标题下显式佩戴**作用域徽标**（`[本机]` / `[全局]` / `[项目]` / `[会话]`）与**重启/下轮生效提示**。 |
| **Hover** | 行悬停显露单行 `恢复默认值` 小按钮（仅当当前值偏离默认值时出现）。 |
| **Active** | **显式草稿态**：有未保存编辑的分类与设置 Tab 自身显示 `6px` `--accent` 未保存小圆点；底部滑出 `44px` 保存栏（`[放弃修改] [保存更改]`）。 |
| **Focus** | `⌘F` 直接聚焦搜索框；`↑/↓` 跨越搜索命中条目；选中命中项自动跳至目标面板并给予 `1.5s` 浅蓝背景闪烁提示。 |
| **Loading** | 测试 Provider 连通性或加载全局/项目配置文件时局部控件显示加载态。 |
| **Empty** | 搜索无命中展示“没有找到相关设置项”，提供 `清空关键词`。 |
| **Error** | `lumencortex.json` 校验错误（Schema 错误或环境变量缺失）或并发写入冲突（`digest` 过期）在顶部展示结构化错误与“重载最新配置”。 |
| **Disabled** | 项目未通过 ADR-0013 **Workspace Trust** 信任前，所有 `[项目]` 作用域下的 Provider、Check 与高危配置锁定只读，并在面板顶部显示“当前项目未受信任 · [设为信任]”。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 修改全局模型或 Provider 后切换 Tab | 草稿保存在显式 `SettingsDraftStore`（不靠隐藏 DOM 偷留数据）；回来后草稿与未保存指示仍在，不会静默丢失或意外失效。 |
| 点击“信任此工作区” | 写入全球配置 `trustedWorkspaces` → 立即解锁项目配置与自定义验证命令。 |

---

## 15. Cognitive Inspector（认知透视与图谱工作区）

### 15.1 页面区域、尺寸与布局
> **严格遵循“零隐藏推理（No Hidden CoT）”边界**：本页是 LC 相对所有竞品的杀手级透明能力，全部数据来自 Core `GetContextGraph`、`CognitiveMemory`、`ExtractExperience` 与 `ADR-0024` 上下文投影摘要。

```text
┌─ Cognitive Inspector (主区 Tab { kind: "context" }, 双栏 + 底部预算条) ───────┐
│ 顶部透镜过滤条 (40px): [会话范围 ▾] [搜索节点…]   [维护记忆] [提取经验提案]   │
├──────────────────────────────────────────────┬───────────────────────────────┤
│ 左侧 62%: 双栏关联图谱 / 结构列表              │ 右侧 38% (min 300px): 节点审计台 │
│ ┌────────────────┐      ┌──────────────────┐ │ 节点: internal/auth/jwt.go    │
│ │ 会话/任务节点   │ ───▶ │ 引用/修改的文件   │ │ 来源: ThreadNote #14          │
│ │ ● 会话 #12     │ ───▶ │ ✓ auth/jwt.go    │ │ 校验等级: [record_checked ✓]  │
│ │   └ 子任务 A   │ ···▶ │ ? config.go (建议)│ │ 新鲜度:   [fresh · rev 8f2a]  │
│ └────────────────┘      └──────────────────┘ │ 关联断言:                     │
│                                              │  • "JWT 验证必须校验 iss 字段"  │
│ 底部 Context Window 投影预算条 (88px)          │    [验证断言 (VerifyAssertion)]│
│ [System 12%][TaskState 9%][Notes 14%][Tools 48%][余量 17%] (32k/128k tokens) │
└──────────────────────────────────────────────┴───────────────────────────────┘
```
- **组件尺寸**：顶部过滤条 `40px`；图谱/列表主画布占宽 `62%`（`<960px` 自动改为上下布局）；右侧审计台 `38%`（`min-width: 300px`）；底部上下文窗口投影条高 `88px`（分段条形图高 `14px` + 精细数值表）。
- **组件树**：`CognitiveInspectorPage` → (`CognitiveHeaderBar` + `BipartiteAttentionGraph` (`GraphCanvas` + `KeyboardNavNodes`) + `ContextBudgetXRay` + `CognitiveNodeAuditDrawer` (`AssertionVerifier` + `ExperienceProposalCard`)).

### 15.2 八态矩阵与操作响应
| 状态 | 界面表现 |
|---|---|
| **Default** | 清晰以连线样式区分“已实证引用的文件（实线）”与“认知检索建议但未核实的文件（虚线）”；所有节点显式标出 Core 返回的 `Validation` 与 `Freshness` 状态。 |
| **Hover** | 悬停任何节点，瞬间亮起其 1-hop 邻接子图，非邻接节点降至 `0.28` 不透明度（继承优化现有 `ContextGraphView.tsx` 逻辑）。 |
| **Active** | 选中某节点在右侧审计台展示其 `SourceRef`、关联事件 ID、断言及可复用经验。 |
| **Focus** | 完全支持纯键盘方向键在两列与跨列连线间穿梭（`↑/↓/←/→` + `Escape` 清空选择）。 |
| **Loading** | 拉取 `GetContextGraph` 与 `CognitiveMemory` 时画布显示静默加载态，保留上次版本号。 |
| **Empty** | 刚初始化的项目暂无认知节点时显示“随会话积累的记忆笔记、证据断言与可复用经验将在此沉淀”，并提供“立即扫描核心文件建立索引”动作。 |
| **Error** | 若发现节点过期（`stale`）或被修剪（`prunedThrough`），明确标记过期警告与被拒绝候选数（`rejectedCandidates`），提醒人类不要盲信过时记忆。 |
| **Disabled** | Core 版本低于支持认知图谱的基线时（`capabilities.cognition.graph === false`），仅显示既有基础上下文页签，不渲染虚假“经验维护”按钮。 |

| 用户操作 | 系统行为与结果 |
|---|---|
| 点击 `验证断言` | 调用 Core `VerifyCognitiveNode / verifyAssertion`，在真实文件/检查证据上核验该结论是否依然成立。 |
| 点击 `从本会话提取经验提案` | 调用 Core `ExtractExperience` → 预览提取出的可复用经验规则 → 由人类点击“采纳（Validate & Adopt）”写入认知库，绝不静默自修改提示词。 |
| 点击底部预算条中的某消息组段 | 在伴随分屏或对话中定位到对应历史消息轮次，直观解释“为什么上下文接近上限被触发压缩”。 |
