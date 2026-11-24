# LumenCortex Desktop 2.0 独立产品愿景（Carbon Review）

> **审查角色**：独立首席产品设计师 & 桌面交互架构师（Carbon Independent Review）  
> **审查日期**：2026-11-24  
> **独立评审工作区**：`wt/desktop-2.0-review-carbon`（分支 `review/desktop-2.0-carbon`）  
> **冻结检查基线**：
> - `LumenCortex-Desktop` 工作树 `feat/desktop-2.0-workbench` @ `74b6c444dee60b7f396f05a2c9e6792e7c194368`
> - `LumenCortex-Desktop` 主线 `main` @ `4a6c2f3ebae95f7832f32f2bcac3471047fae508`（`go.mod` 钉住 Core `v0.1.4` = `42ee23424f8cfd3bfdcee4b1c9270bcb9bac6dba`）
> - `LumenCortex-Desktop` 未合入集成分支 `integ/harness-final-desktop-20261111` @ `27880d8`
> - `LumenCortex-Core` 主线 `main` @ `b21049cee148d9273313de2eadd4e2ad29bc10a1`
> - 本地安装对比基准：`/Applications/Devin.app`（`1.141.2` / `windsurf@3.14.30833`）+ `/opt/homebrew/bin/devin`（`3000.14.30821`）

---

## 1. 核心产品论断：为什么 LC 不能做成另一个 Devin Desktop

把市面上主流桌面 AI 开发环境放在一起看，会发现一个清晰却被忽视的结构性错位：

1. **Cursor / GitHub Copilot**：本质是**以代码编辑器为核心（Editor-First）**，Agent 只是侧栏或行内浮层里的副驾驶。一旦并发超过 2 个长程任务，开发者就会陷入“侧栏聊天框不够装、多会话上下文互相踩踏、验证证据缺失”的窘境。
2. **Devin Desktop（基于 Windsurf / VS Code Electron 分叉）**：把一个**云端/本地看板调度中心（Agent Command Center）硬塞进 VS Code 的外壳**。它虽然提升了多 Agent 并发的可见度，却不可避免地继承了三大包袱：
   - **进程与心理负担双膨胀**：底层依赖 Electron 43.8.8 + 多路 Node/TypeScript（3GB 堆上限 ×2）+ Codeium Language Server + `devin acp` 守护进程集群，界面视觉呈现“VS Code 传统面板 + Web Kanban 卡片 + 独立 Devin Settings”的三层拼贴感。
   - **悲观只读锁死（Pessimistic Session Lock）**：当 Agent 正在执行时，Devin 默认将对应会话置灰锁定以防止编辑冲突，把本应协作的工程过程变成“只能旁观等待”。
   - **黑盒对话流**：过程展示停留在聊天消息 + 终端/浏览器片段，缺乏**可验证的完成判据、可审计的上下文窗口投影（Context Projection）与文件级写租约（Write Lease）治理**。

**LumenCortex Desktop 2.0 的独特机会，在于它天然拥有一块 Devin 不具备的底座：以 Go Core 为单一真实事实来源（Single Source of Truth）的确定性 Agent Harness 与可观测认知层。**

LC 的核心代码基建已经决定了它不该去复制 Electron + VS Code 的扩展集市，而是应当成为：

> **One Runtime, Dual-Lens Cognitive Workbench（单一运行时 · 双透镜认知工作台）**  
> 一个本地优先（Local-First）、中文母语级（Chinese-First）、基于 Wails + WKWebView + Go Core 的高精度桌面认知工程环境——把**多 Agent 委派与可验证监督**，与**非阻塞人机共编的精密 IDE 工艺**，通过**工作树系留（Active Worktree Tether）**无缝缝合在同一个无重启外壳中。

---

## 2. 产品形态独立推演与四方案对比

在提出最终方案之前，我们脱离现有 `docs/desktop-2.0/` 与 `74b6c44` 的设计包袱，独立评估 4 种可能的桌面产品组织形态：

- **形态 A：极简对话 + 右侧 Inspector（LC Desktop 1.x 演化路径）**
  - 优点：极低心智负担，完全符合“Task-First”。
  - 致命伤：无原生多文件代码浏览/编辑、无全局代码搜索、无双平面调试，无法承接 Core HEAD 已具备的 `editing`、`LSP`、`DAP` 能力，用户仍需频繁切去 VS Code，上下文撕裂。
- **形态 B：Devin 式“重型看板首页 + 完整 VS Code 分叉”**
  - 优点：多 Agent 状态一眼全览；IDE 生态直接继承 VS Code。
  - 致命伤：违背 LC 轻量化原生技术栈（Go + Wails + React，无 Electron/Monaco/Node 插件宿主）；看板作为默认首页会迫使只跑 1–2 个任务的开发者每次启动都穿过“项目管理面板”，违背 LC“从意图出发”的规范；双套设置系统长期维护灾难。
- **形态 C：单一混排全能工作台（不区分 Agents / IDE 模式，所有面板常驻）**
  - 优点：不存在任何“模式切换”概念，所有按钮永远在同一个位置。
  - 致命伤：监督态与工艺态的空间几何天然互斥。Agent 监督需要 `760px` 居中阅读流 + 审批闸门 + 任务图谱；代码工艺需要全宽多缓冲代码编辑 + 树形文件栏 + 问题/终端底栏 + 变量调试树。在 `1440px` 甚至还勉强可塞，一旦缩到 `1180px`、`820px`、`560px`（LC 强制 4 个响应式断点），混排工作台必然彻底坍塌。
- **形态 D（Carbon 独立推荐方案）：单一运行时 · 双透镜认知工作台（One Runtime, Dual-Lens Cognitive Workbench）**
  - **结构**：一个永恒不动的极窄原生外壳（`42px` 标题甲板 + `48px` 活动导轨 + `24px` 遥测状态底条），内部承载**两个上下文系留的观察透镜（Lens）**：
    1. **Agents 透镜（`⌘E` 默认起点）**：面向**意图编排、任务分诊、执行时间线、证据验证、工作树交付与认知图谱**；默认落地页是“任务分诊与 Composer 首页（Agents Home）”，而非重型 Jira 看板。
    2. **IDE 透镜（`⌘E` 即时穿透）**：面向**只读/可写代码浏览、文件写租约协同编辑、跨文件语义搜索、Git/Worktree 分支管理、多终端与双平面调试（Agent Step + Program DAP）**；右侧栏化身为**活体会话副驾驶（Live Session Co-Pilot）**，保持与当前工作树对应的 Agent 对话永不掉线。

### 四种产品形态决策矩阵

| 评估维度 | 形态 A：纯对话+Inspector | 形态 B：Devin 看板+VS Code | 形态 C：单一混排无模式 | **形态 D：Carbon 双透镜工作台** |
|---|---|---|---|---|
| 日常 1–3 任务启动效率 | 极高 | 偏低（先看看板） | 中（界面噪音多） | **极高（Task-First + 轻分诊）** |
| 多 Agent 并发管理（4–8 路） | 差（单路由切换盲视） | 强（看板/树） | 中（屏幕拥挤） | **强（分诊区 + 独立全部会话页）** |
| 代码工艺与最后一公里接管 | 无（必须切外部编辑器） | 强（完整 VS Code） | 中（窄屏挤压代码区） | **强（全宽代码区 + 伴随分屏 `⌘\` + Co-Pilot）** |
| 1440/1180/820/560 响应式可用性 | 好 | 差（<900px 几乎不可用） | 极差 | **极佳（每透镜独立断点降级规则）** |
| 与 Go Core 架构契合度 | 高 | 极低（需 Electron+Node 宿主） | 中 | **100% 契合（纯薄适配器消费 Core）** |
| LC 差异化能力（Cognitive/Lease/DAP）体现 | 弱（挤在 5 个小分页里） | 无法发挥（无对应概念） | 容易堆成“11 层巨型瀑布页” | **极强（一等公民交互深度融合）** |
| 长期工程可维护性 | 高 | 极低（维护编辑器分叉） | 中低 | **高（Shared Store + CodeMirror 6 抽象）** |

**明确结论**：**双透镜（Agents / IDE）是 LC Desktop 2.0 唯一合理的顶层产品形态**，但前提是必须推翻“两个模式彼此割裂、切换像打开两个软件”的粗糙实现，改用**Active Worktree Tether（工作树上下文系留）**与**独立模式 Tab 集**将二者缝合为同一引擎的两个观察切面。

---

## 3. 双透镜的职责边界与工作树系留模型

为彻底杜绝“Agents 模式里有源码树、IDE 模式里又有一份半残聊天页”的功能重复，Carbon 规定严格的**透镜职责边界**：

| 关注点 | Agents 透镜（监督与编排平面） | IDE 透镜（代码与调试平面） | 跨透镜共享不变量 |
|---|---|---|---|
| **核心心智对象** | Session、Work Unit、Approval Gate、Cognitive Context、Delivery Verification | Checkout（Main / Worktree）、File Buffer、WriteLease、LSP Symbol、DAP Frame | Go Core `Engine` + `RunSupervisor` 永远唯一 |
| **主区内容** | Agents Home、All Sessions（列表/看板）、Agent Session、Task Details、Diff Review、Cognitive Graph | CodeMirror 6 代码编辑/只读查看器、Diff Editor、Search 固定结果、Dual Debugger | 伴随分屏 `⌘\` 可跨类型组合（如 Session + Diff） |
| **左侧活动栏** | 任务台 · 会话与编排 · 认知图谱 · 变更交付 | 资源管理器 · 全局搜索 · 源代码管理 · 统一调试 · 认知透视 | 底部固定区共用：Pinned Plugins + Settings |
| **右侧栏（Inspector 槽）** | Contextual Inspector（Task · Files · Context Window · Checks · Run/Hub，可钉住主体） | 活体 Session Co-Pilot（直接操作当前工作树关联的 Agent）+ 符号/租约速览 | 宽度按 `Project × Lens` 各自持久化 |
| **底部面板** | 默认收起（用户手动 `⌃\` 呼出后保持挂载） | 多标签终端（≤8 PTY）· LSP 问题 · 运行输出 · 调试控制台 | PTY 会话与 Core 事件订阅跨切换不断开 |
| **Tab 集合** | `agentsTabs`（首位固定：任务台 Home） | `ideTabs`（首位无固定；支持单槽 Preview Tab） | 会话与文件 ViewModel 按资源键全局缓存，零重复拉取 |

### 关键机制：Active Worktree Tether（工作树系留）

当用户在 **Agents 透镜**中正在监督会话 `Session #12`（它运行在隔离工作树 `wt/fix-auth` 上），按下 **`⌘E`** 切入 **IDE 透镜**：
1. **Checkout 自动系留**：IDE 透镜的 Explorer、Search、Source Control、LSP 查询与 Terminal 工作目录**自动绑定到 `wt/fix-auth`**，并在顶部 Status Bar 与 Explorer 顶部显式展示蓝色 worktree 系留药丸（`wt/fix-auth · 来自 Session #12`），可一键切回 `main`。
2. **Co-Pilot 自动跟随**：IDE 右侧栏自动对接 `Session #12` 的实时运行流，开发者一边修改 `auth_middleware.go`，一边直接在右侧通过 `⌘L` 划选代码投喂给 `Session #12` 的 `SteerAgent` 队列。
3. **非锁死写租约协同**：如果 `Session #12` 正持有 `token.go` 的 `WriteLease`，IDE 编辑器仅把 `token.go` 标为**受租约保护的只读态（附带一键“向 Agent 请求接管 / Release Lease”动作）**，而仓库中的其他所有文件依然**完全可自由编辑**——彻底消除 Devin 的全局灰屏锁死挫败感。

---

## 4. 总体系统架构图（Carbon 愿景视角）

```mermaid
flowchart TB
  subgraph USER["开发者认知闭环 (Human-in-the-Loop)"]
    U1["意图发起与任务分诊 (Agents 透镜 ⌘E)"]
    U2["人机共编与精确接管 (IDE 透镜 ⌘E)"]
    U3["证据验收与认知审计 (Cognitive & Delivery)"]
  end

  subgraph SHELL["Carbon 原生壳 (42px Title Deck · 48px Rail · 24px Status Strip)"]
    S_TAB["分透镜标题行标签组 (Protected Drag Reserve ≥96px)"]
    S_SPLIT["按需伴随分屏 (⌘\\ Companion Split)"]
    S_TETHER["Active Worktree Tether (Checkout 绑定桥)"]
    S_INSP["Subject-Driven Inspector / Co-Pilot (⌘I)"]
    S_DOCK["多页底栏 Host (PTY · Problems · Output · Debug Console)"]
  end

  subgraph CORE["Go Core 唯一事实底座 (LumenCortex-Core)"]
    C_SUP["RunSupervisor & Hub (并发 · 引导 · Worker 树 · Task Lease)"]
    C_TS["TaskState & Delivery (Work Units · Checks · VerifyDelivery)"]
    C_COG["Cognitive Core (ContextGraph · ADR-0024 Projection · Memory · Experience)"]
    C_EDIT["Editing & Leases (CAS FileRevision · EditDiff · WriteLeases)"]
    C_TOOL["Toolchain (Git Worktree · Ripgrep · LSP · Dual Agent/DAP Debug)"]
  end

  U1 --> S_TAB
  U2 --> S_TAB
  U3 --> S_INSP
  S_TAB <--> S_SPLIT
  S_TAB --> S_TETHER
  S_TETHER --> S_INSP
  S_TETHER --> S_DOCK
  S_TAB -->|Typed Wails Bridge| C_SUP
  S_INSP -->|Typed Wails Bridge| C_TS
  S_INSP -->|Typed Wails Bridge| C_COG
  S_SPLIT -->|BaseRev + WriteLease| C_EDIT
  S_DOCK -->|LSP / DAP / PTY / Worktree| C_TOOL
```

---

## 5. 五项不可妥协的设计铁律（Carbon Charter）

1. **Observable State Only（零隐藏思维链原则）**：严格遵守 Core/Desktop `AGENTS.md` 硬边界——思维过程属于瞬态，禁止在任何 UI、本地缓存或恢复逻辑中展示、摘要、重放或持久化模型隐藏 `thinking` / `redacted_thinking`。所有“透明感”均来自**可观测证据**：工具调用 WorkGroup、Task State 版本变更、Context Projection 预算分布、Check 实测输出与 Decision Log（模型故障转移/上下文折半重试记录）。
2. **Runtime Verdict Over Model Claim（运行时裁决高于模型自称）**：永远不允许界面仅凭模型最后一句话的文字就把任务标为“已完成”。只有 Core `VerifyDelivery` 与检查闸门通过，Worktree 交付按钮才点亮绿色；否则明确标示 `阻塞原因` 或 `等待人工确认`。
3. **Never Starve Native Window Ergonomics（不牺牲原生窗口手感）**：标题栏可以放 Tab，但绝不允许 Tab 挤死窗口拖拽区（硬保底 `96px` 拖拽留白），绝不允许 `200px` 肥大胶囊破坏齐整视线，绝不允许未确认退出直接杀死正在运行的 Go Goroutine。
4. **Co-Creation Without Global Locks（写租约替代粗暴锁屏）**：用细粒度路径级 `WriteLease` + `CAS BaseRev` 取代 Devin 式“会话运行即全盘变灰只读”，把冲突控制精度从“整场对话”缩小到“正在被写入的单个文件”。
5. **Thin UI, Authoritative Core（绝不在前端重复造 Core）**：React 只负责渲染与瞬时工作台状态（Tab、分屏、面板几何）；凡涉及文件读写修订、写租约、Git 合并预检、LSP、DAP、事件游标补读，缺失接口一律正式立项 `CORE-REQ-*`，绝不在前端或 Node 层伪造第二套真相。
