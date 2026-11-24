# Agents / IDE 交互架构、Activity Bar 与 Agent 体验设计（Carbon Review）

> 本文件深度解答四大高频交互命题：① 模式如何无感切换与上下文系留；② 左侧 Activity Bar 如何克制高效；③ 多 Agent 协同与可观测过程如何在**不暴露隐藏思维链**的前提下做到比 Devin 更透明、更让人放心。

---

## 1. Mode Switching（Agents ↔ IDE 透镜切换机制）

### 1.1 控件选型对比与最终定案
原设计及 Devin 采用**顶部下拉框（`"Agents ⌄"`）**；基线评审 `OD-08` 建议分段控件配 `⌥⌘A`。我们独立重新审视两种形态：

| 方案 | 点击成本 | 视觉可见度 | 交叉告警能力 | 键盘手感 | Carbon 裁决 |
|---|---|---|---|---|---|
| **顶部下拉框（Devin）** | 2 次点击 | 收起时隐藏另一个模式的名称，新用户不知道还有 IDE 模式 | 差（只能点开看或靠全局数字） | 需记忆不直觉组合 | **淘汰** |
| **活动栏底部强切图标** | 1 次点击 | 容易与普通导航视图混淆 | 一般 | 与页面切换混淆 | **淘汰** |
| **Title Deck 分段透镜开关 `[ Agents ｜ IDE ]` + `⌘E`** | **1 次点击** | **两种透镜永久同框可见**，当前透镜使用 `--surface-content-solid` + 微阴影突出 | **极佳：非当前透镜有阻塞审批或调试命中断点时，其文字右侧自动亮起 6px 静态提示点！** | **`⌘E` 单手一键往返**（另设 `⌃⌘1` / `⌃⌘2` 确定直达） | **最终采纳** |

**为什么选 `⌘E` 而不是 `⌘.` 或 `⌥⌘A`？**
- `⌘.` 在 macOS 系统与所有终端里是通用中断（Interrupt / Cancel），绝不可劫持；
- `⌥⌘A` 跨三个修饰键且在部分全选场景容易手误；
- **`⌘E`（Environment / Editor）** 左手单手拇指+中指即可舒适盲按，且在 Electron/原生 IDE 圈无主流菜单冲突（注：需保留在 macOS `视图 (View)` 菜单中同步展示，若编辑器内偶用行尾跳转，macOS 原生多用 `⌃E` 而非 `⌘E`）。

### 1.2 模式切换的“状态纯函数”原则与布局独立性
汲取 Devin 曾出现过的“切模式后状态栏消失、窗口按钮丢失”教训，Carbon 规定：
1. **外框绝对不变**：`42px Title Deck`、`48px Rail`、`24px Status Strip` 在切换瞬间**不做任何位移动画与卸载重建**。
2. **按 `(Project × Lens)` 独立持久化的几何**：
   - `Agents` 透镜可以保持：`Sidebar 260px 展开` + `Inspector 340px 展开` + `Bottom Panel 收起`。
   - `IDE` 透镜可以保持：`Sidebar 240px 展开` + `Inspector (Co-Pilot) 收起或 320px` + `Bottom Panel (Terminal) 220px 展开`。
   - 两套布局互不污染，切回立刻还原你上次在该透镜下的顺手姿势。
3. **运行零中断**：Go Core `RunSupervisor` 与前端 `resources/sessions` 事件流订阅独立于透镜状态存在。你在 `IDE` 改代码时，后台 4 个 Agent 继续运行并在 `Focus Pulse` 胶囊上实时汇报推进。

---

## 2. Active Worktree Tether（工作树上下文自动系留流）

这是解决“切到 IDE 后不知道在看哪个分支的代码、改错主分支”的核心桥梁交互：

```mermaid
sequenceDiagram
  actor User as 开发者
  participant AG as "Agents 透镜 (Session #12)"
  participant WB as "Workbench Store (Tether)"
  participant IDE as "IDE 透镜 (Explorer/LSP/Git)"
  participant CORE as "Go Core (Worktree & Leases)"

  User->>AG: 正在检查 Session #12 (隔离工作树 wt/fix-auth)
  User->>WB: 按下 ⌘E 或点击 "在 IDE 中打开"
  WB->>WB: 记录 activeCheckout = "session_12" (系留绑定)
  WB->>IDE: 激活 ideTabs · 右侧 Co-Pilot 锁定 Session #12
  IDE->>CORE: SessionListDir("session_12") · SessionGitStatus · WriteLeases()
  CORE-->>IDE: 返回 wt/fix-auth 文件树、Git 变更与当前写租约清单
  User->>IDE: 打开 config.go (无租约 -> 可写) 并划选代码按 ⌘L
  IDE->>AG: 通过右侧 Co-Pilot 向 Session #12 发送 SteerAgent 指令
  User->>WB: 再次按 ⌘E 返回 Agents 透镜
  WB-->>AG: 自动刷新最新 Diff 与 Check 状态，零上下文丢失
```

**防呆保护（Main vs Worktree 误操作预防）**：
- 当 `activeCheckout !== "main"`（即处于某会话的 Worktree 系留态）时，IDE 透镜的 Explorer 顶部条与底部 Status Strip 左段会呈现**温和的冰蓝色系留标识（`wt/fix-auth · 来自 Session #12  [切回 Main]`）**，避免用户在不知情的情况下在隔离工作树或主分支之间改混代码。

---

## 3. Activity Bar（左侧导轨完整规范）

### 3.1 图标拓扑与尺寸设计
- **宽度**：`48px`（从现 `52px` 微收紧 4px，更加锐利精致）；按钮命中热区 `36×36px`，垂直间距 `4px`，按钮图标 `18px`（Lucide `strokeWidth: 1.75`）。
- **激活指示**：左侧贴窗口边缘 `2.5px` 宽、高 `18px` 圆头竖线（`--accent`），配按钮浅底色（`--state-selected`）与图标亮色（`--accent-fg`）。

| 分区 | Agents 透镜视图（4 项） | IDE 透镜视图（5 项） | 徽标规则（宁静优先） |
|---|---|---|---|
| **上区（核心工作视图）** | 1. **任务台** (`home` / `inbox`)<br>2. **会话与编排** (`layers`)<br>3. **认知图谱** (`network`)<br>4. **变更交付** (`git-pull-request`) | 1. **资源管理器** (`folder-tree`)<br>2. **全局搜索** (`search`)<br>3. **源代码管理** (`git-branch`)<br>4. **统一调试** (`bug`)<br>5. **认知透视** (`network`) | **只在必须人类介入处放数字徽标**（如待审批 `2`）；其余如存在活跃 worktree、有改动文件或有活跃 WriteLease 只放 `6px` 静态圆点。**严禁出现未完结任务总数大红点焦虑轰炸！** |
| **中区（插件挂载）** | Core Pinned Plugins（如导入源插件，分割线隔开，最多显式展示 3 个，其余收进设置） | 同左（共用跨透镜快捷入口） | 无自动闪烁徽标 |
| **下区（系统锚点）** | **Settings (`⌘,`)** | **Settings (`⌘,`)** | 若存在未保存配置草稿，右下角显示 `6px` `--accent` 小点 |

### 3.2 关键行为细节
1. **折叠与恢复规则**：点击**当前已经选中的视图图标**，直接切换左侧 Sidebar 展开/折叠（等效 `⌘B`）；点击**非当前图标**，若 Sidebar 处于折叠状态则自动展开并切换到该视图。
2. **Tooltip 规格**：悬停 `400ms` 在图标右侧 `6px` 出现浮层，展示`视图中文名 + 快捷键`（例：`资源管理器`）；已激活且与页面标题同义时通过 `aria-describedby` 防屏幕阅读器重复朗读。
3. **为什么 2.0 不支持活动栏任意拖拽重排？**：视图数量严格控制在 4–5 个，固定空间记忆位置远比“用户不小心把搜索拖丢了然后到处找”更有价值；仅保留中区 Core 插件的“固定/隐藏”右键开关（已有 `useHiddenPluginIds`）。

---

## 4. LC 核心差异化：全流程可观测 Agent 体验（Zero Hidden CoT）

> **核心挑战**：既要让人类在 3 秒内看懂“Agent 正在干什么、卡在哪、凭什么说完成了”，又要绝对禁止展示或猜测隐藏的 Chain of Thought。

Carbon 将 Agent 执行流重构为**三层可观测信息体系（Three-Tier Observable Telemetry）**：

### 4.1 全维度信息映射表（覆盖全部 11 项执行要素）

| # | 执行要素 | 核心数据源（Go Core） | 界面呈现位置与交互方式 | 信息降噪设计 |
|---|---|---|---|---|
| 1 | **Agent 当前状态** | `Session.status` + `ExitCause` + `RunSupervisor` | 侧栏行双行摘要 + 会话 `PageBar` + Focus Pulse | 用确切语义词代替“思考中”：**`正在读取` / `等待工具授权` / `等待闸门审批` / `重试故障转移` / `已由校验通过`** |
| 2 | **Task / Work Units** | `task_states.workUnits` + `Resolution` | 会话顶部进度摘要条 + `任务` 子页 DAG + Inspector `任务` 分页 | 默认只展开当前正在推进的 Work Unit；已完工单元收折成 `✓ 3/5 单元完成` |
| 3 | **Tool Invocation** | transcript tool rows + `RuntimeEventDetails` | 会话主流行内折叠为 **WorkGroup（作业组）** | 连续 6 次只读/grep 操作合并为一条 **`探索 auth 路径 · 6 次检索 · 1.4s`**，点开才看单条参数与返回片段 |
| 4 | **Approval** | Workflow Human Gates + `ProposedTask` + (`CORE-REQ-07` 命令规则) | 会话内高亮 `ApprovalCard` + `Agents Home` 分诊行 | 明确列出：**谁请求**、**打算改哪个文件/执行哪条命令**、**所处策略天花板**、**拒绝后对任务图的影响** |
| 5 | **Execution Timeline** | `GetExecutionTimeline`（Core HEAD 持久化时间线） | 会话内切换到“时间线”或 Inspector 事件流 | 可按类型过滤（仅工具 / 仅状态跃迁 / 仅错误与重试），支持点击锚定滚动到对应对话消息 |
| 6 | **Runtime Context** | `ContextGraphView` + `ADR-0024` `projectRun` 摘要 | Inspector `上下文` 分页 + `Cognitive Inspector` 底部预算条 | 实时以进度带分解：`System` / `TaskState` / `Notes` / `Window Tools` Token 占比与被截断阈值 |
| 7 | **Memory Retrieval** | `ThreadNotes` + `CognitiveMemory` + `ExperienceMatch` | 会话内微弱引文行“引用了 2 条项目笔记 / 1 条历史经验” | 标明每条记忆的 `Freshness` 与是否经过校验，避免盲目采信过期上下文 |
| 8 | **Evidence** | `CognitiveNode.Validation` + `VerifyDelivery` + Check Output | 对话内 `CheckCard` + `Cognitive Inspector` 节点审计台 | 只认实测输出（测试通过数、退出码、文件摘要哈希），绝不把 LLM 口头承诺渲染成绿色勾 |
| 9 | **File Changes** | `GitStatus` + `EditDiff` + `WriteLeases` | `Files` 分页 + Diff Review 归属分组 + IDE 编辑器边线 | 明确区分 **Agent 改动 vs 用户改动 vs 外部变动**；展示实时持有的文件 `WriteLease` 倒计时 |
| 10 | **Verification** | `DeliveryContract` + `VerifyDelivery` | `PageBar` 完成态胶囊 + `Diff Review` 顶部裁决条 | 分为 `Pending` / `Verified` / `Failed` / `Unavailable`；支持用户点击一键只读复验 |
| 11 | **Failure Recovery** | `ExitCause` + `ModelDecisionLog` + `Progress.FailureSignature` | 会话底部 `RecoveryBanner` | 直接露出真实原因与系统已自动做过的挽救（例如：`第4步遇 429 超时，已从 model-a 故障转移至 model-b` 或 `同一失败连续出现 2 次已熔断暂停`） |

### 4.2 工作作业组（WorkGroup）折叠与审批状态机

```mermaid
stateDiagram-v2
  [*] --> Idle: "Session created"
  Idle --> ActiveRunning: "StartAgent (RunLock Acquired)"
  ActiveRunning --> StreamingTools: "执行工具组 (WorkGroup 自动展开)"
  StreamingTools --> WaitingGate: "命中 Workflow Gate / 提案审批"
  StreamingTools --> InterruptedRecoverable: "超时 / MaxSteps / 连续同错熔断 / 用户取消"
  StreamingTools --> FailedTerminal: "Auth错误 / BadRequest / 配置失效"
  StreamingTools --> GateChecking: "Agent 提交完成提案 (Completion Gate)"

  WaitingGate --> ActiveRunning: "用户批准并恢复 (ApproveWorkflowGate + Start)"
  WaitingGate --> Idle: "用户拒绝 (记录决策到 TaskState)"

  GateChecking --> ActiveRunning: "检查未过 -> 注入 completion_blocked 行继续修正"
  GateChecking --> CompletedVerified: "检查全部通过 (completed + VerifyDelivery)"

  InterruptedRecoverable --> ActiveRunning: "用户点击继续 / 压缩上下文重试"
  CompletedVerified --> ActiveRunning: "用户发送新一轮追问"
```

**细节打磨——为什么这套体验比 Devin 更容易让工程师放心？**
- 当 Devin 报错停下来时，用户往往只能看着长长的终端日志猜它刚才是不是死循环了；
- 当 LumenCortex 停下来时，它依托 Go Core 给出**结构化停机诊断**：`为什么停（ExitCause）`、`卡在哪个 Work Unit`、`上一步哪个 Check 失败`、`自动重试/降级模型做了什么（Decision Log）`、`当前还占着哪些 WriteLease`，并把一键修复动作摆在手边。**透明来自于工程结构，而不是窥探不可靠的思维链文本。**
