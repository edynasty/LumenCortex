# LumenCortex Desktop 2.0 独有认知工程 UX 创新提案（Carbon Review）

> **创新准则**：不堆砌噱头、不复刻 Devin 已有功能、不违规暴露隐藏思维链。以下 **6 项创新**均扎根于 `LumenCortex-Core` 已建成的独特能力（`WriteLease`、`Agent+DAP Dual Debugger`、`ContextGraph + ADR-0024`、`VerifyDelivery + WorktreeHandoff`、`Hub Worker Tree`），每一项均提供可执行规格、真实技术依赖与清晰的 `2.0 vs 2.1` 纳入裁决。

---

## 创新 1：基于写租约的“非锁死人机共编护栏”（Co-Editing Write-Lease Live Gutter）

1. **用户问题**：Devin Desktop 在 Agent 运行时会把整个会话加锁变灰，防止冲突只能“干等”；如果让用户无限制同时改代码，又极易与正在编辑同一文件的 Agent 互相覆盖造成静默丢代码。
2. **创新设计**：利用 Core `runtime/editing.go` 的路径级限时租约（`WriteLease`），把冲突控制粒度从“锁住整场对话/整个工作区”缩小到**“正在被写入的单个文件或目录前缀”**。人机共用工作树时，未持租约的文件人类可全速正常编码；被 Agent 持锁的文件在 IDE 侧呈现透明的租约护栏与一键接管通道。
3. **交互方式**：
   ```mermaid
   sequenceDiagram
     participant A as "Agent Run (Session #12)"
     participant C as "Go Core (editing.Leases)"
     participant IDE as "IDE 编辑器 & Explorer"
     A->>C: AcquireWriteLease(path="token.go", ttl=60s)
     C-->>IDE: 广播租约变动 -> Explorer 亮青色锁标 + 编辑器显示顶部租约条
     Note over IDE: auth_test.go 无租约 -> 用户继续自由编辑保存!
     Note over IDE: token.go 有租约 -> 暂为只读并显示 TTL 倒计时与 [请求释放]
     IDE->>C: 用户点击 [请求接管] 或 Agent 执行完成自动 ReleaseWriteLease
     C-->>IDE: 租约解除 -> 对比 FileRevision -> 编辑器自动恢复可写
   ```
4. **视觉呈现**：
   - Explorer 树中持锁文件右侧出现 `12px` 青蓝色锁定图标（`--lease: #38bdf8`）与 ToolTip（`Session #12 持有写租约 · 剩余 38s`）。
   - IDE 编辑器顶部浮现 `32px` `--lease-soft` 条带，行号槽左侧呈现 `2px` 静态青蓝竖线；其余 99% 未持锁文件保持正常可编辑。
5. **技术依赖**：Core HEAD 已有 `AcquireWriteLease` / `RenewWriteLease` / `ReleaseWriteLease` / `WriteLeases` / `FileRevision` / `EditDiff`（`runtime/editing.go:35-151`）；结合 `CORE-REQ-02` 的宿主 `CommitHostEdit(baseRev)` 即形成闭环。
6. **实施成本**：**M（约 1.5 人周）**（适配层桥接 + 编辑器只读护栏 + Explorer 租约角标）。
7. **产品价值**：**极高**——真正实现“多 Agent 后台开工的同时，开发者在同一代码库安全并行手写”，体验远超 Devin 的一刀切灰锁。
8. **是否纳入 Desktop 2.0**：**明确纳入 2.0（M4/M5 IDE 阶段核心差异化亮点）**。

---

## 创新 2：Agent 执行平面 × 程序 DAP 平面统一双栖调试器（Unified Dual-Plane Debugger）

1. **用户问题**：传统 IDE 的调试器（DAP）只看代码运行时变量；AI 工具即使有日志也只能“事后看尸体”。当 Agent 把程序改坏并在某单测死循环时，开发者不得不在“聊天气泡”和“命令行 gdb/dlv”之间反复横跳。
2. **创新设计**：将 Core HEAD 已实现的 `AgentDebugSnapshot / ControlAgentDebug`（控制 Agent 循环本身）与 `DAP Debugger`（控制程序进程）合二为一，并利用 Core 的 `Owner / Epoch` 与 `DebugTakeover` 机制支持**人机共享同一个调试断点会话并无缝交接控制权**。
3. **交互方式**：
   - 开发者在统一调试顶部条可切换断点面：**Agent 断点**（在每次 Tool Call 执行前、某特定工具触发前、或 Completion Gate 前暂停）与 **代码断点**（常规行号断点）。
   - 当 Agent 启动调试会话并将被测程序停在异常帧时，界面顶部显式显示 `当前控制权: Agent (Session #12)`；开发者点按 **[接管控制权 (Takeover)]**，调取 `DebugTakeover` 抢占 `Epoch`，立刻在同一个变量树与表达式框里亲自单步排查，查明原因后按 `⌘L` 把栈帧和变量直接发给 Agent 继续修复。
4. **视觉呈现**：
   ```text
   ┌─ Dual-Plane Debug Bar (38px) ─────────────────────────────────────────────────┐
   │ [控制权: 👤 用户已接管 (Epoch #4)]  [▶ 继续 F5] [↷ 步过 F10] [↓ 步入 F11] [⏏ 交还Agent] │
   └───────────────────────────────────────────────────────────────────────────────┘
   ```
   - 左侧手风琴上方为 `Agent 状态断点`（紫靛 `--evidence` 点），下方紧邻 `DAP 线程 / 栈帧 / 变量`（琥珀 `--warn` 当前行高亮）。
5. **技术依赖**：Core HEAD 已有 `runtime/agent_debugger.go`（`RunID + Revision` 防过期）、`runtime/dap_debugger.go`（`DebugStart`, `DebugControlAndWait`, `DebugTakeover`, `SetDebugGrant`）及 `runtime/dap_view.go`；桌面未合入分支 `27880d8` 已有大量 Go 适配与单元测试基础。
6. **实施成本**：**M–L（约 2–2.5 人周）**（整合 `27880d8` 适配层 + 统一 IDE 调试面板 + 编辑器断点槽）。
7. **产品价值**：**极高**——市场上尚无其他 IDE 具备“Agent 运行时断点 + 原生程序 DAP 接管”双栖调试体验，是解决复杂 Bug 定位的硬核武器。
8. **是否纳入 Desktop 2.0**：**Agent 运行调试纳入 2.0（M3）；完整双栖接管随 IDE 调试纳入 2.0 收官（M5）**。

---

## 创新 3：可观测上下文预算 X 光透视与验证记忆工作台（Context Budget X-Ray & Verified Memory Lens）

1. **用户问题**：为什么模型在长对话第 15 轮突然“忘记了开头的需求”或出现幻觉？传统 IDE 给的只是一个黑盒或者模糊的 `128k` 百分比圆环，既看不清上下文里到底塞了什么，也不知道某条被检索出的知识到底过时没有。
2. **创新设计**：在不触碰任何隐藏 Chain of Thought 的前提下，基于 Core `ADR-0024`（`projectRun` 上下文投影）与 `GetContextGraph`、`CognitiveMemory`、`VerifyCognitiveNode`、`ExtractExperience` 构建可视化透视层：把每次请求真正发给模型的结构拆解成清晰的**Token 分块条**，并在双列认知图谱上为每条笔记/文件节点标出 **`Validation` 与 `Freshness`**。
3. **交互方式**：
   - 在任意会话 Inspector 打开 `上下文(Window)` 或主区进入 `认知图谱`：
     - **X-Ray 预算条**：横向堆叠展示 `System (固定)`、`TaskState (Goal+WorkUnits)`、`ThreadNotes (笔记)`、`Recent Tool Groups` 与 `被裁剪历史 (PrunedThrough Seq #18)`。点击任一块可直接定位到对应的消息或笔记，理解为什么旧记录被滑窗丢弃，并一键点选“将此关键结论钉入 Task Notes（防止滑出窗口）”。
     - **经验安全采纳流**：每次成功交付后，用户可点 `提取经验提案`（调用 `ExtractExperience`），在对比弹窗里审阅提炼出的项目规律并手动点 `验证并采纳`（`ValidateExperience` / `AdoptExperience`），杜绝静默污染系统提示词。
4. **视觉呈现**：
   - `14px` 高圆角分段进度带，严格使用设计系统定调的蓝/绿/靛/灰 4 色编码；`stale`（已过时）或 `unverified` 节点展示虚线边框 + `需核验` 琥珀色徽标。
5. **技术依赖**：Core HEAD 已有 `GetContextGraph`（`runtime/context_graph.go`）、`CognitiveMemory` / `MaintainCognitiveMemory`（`runtime/cognitive_lifecycle.go`）、`VerifyCognitiveNode`（`runtime/cognitive_graph.go`）、`ExtractExperience`（`runtime/experience.go`）及 `projectRun`（`runtime/projection.go`）。
6. **实施成本**：**M（约 1.5 人周）**（扩展现有 `ContextGraphView.tsx` + 新增 `ContextBudgetXRay` 组件 + 桥接 4 个只读/确认 API）。
7. **产品价值**：**高**——把抽象的“Cognitive Core”转化为工程师每天排查长程失忆、优化 Token 效率的直观工具。
8. **是否纳入 Desktop 2.0**：**明确纳入 2.0（M3 认知工作区）**；自动后台跨项目经验聚类推演留待 2.1。

---

## 创新 4：证据门禁驱动的“语义巡检与工作树落地台”（Evidence-Gated Land & Handoff Studio）

1. **用户问题**：AI 经常写出“看起来全绿”的代码，但开发者合入主分支时才发现：测试没跑全、目标分支已有人推进提交导致覆盖冲突、或者不知道哪几行改动对应哪一个子目标。
2. **创新设计**：把 Core 的 `VerifyDelivery`（不重启 Agent 的只读校验）、`WorktreeHandoffPlan`（双向状态/提交/重叠文件预检）和 `ApplySessionWorktree` 整合为一个连贯的**“交付前飞行检查台（Pre-Land Flight Check）”**，代替传统粗暴的 `git merge`。
3. **交互方式**：
   - 打开 `Diff Review` 视图时，顶部呈现三段飞行检查灯：**① 校验门禁**（例如 `go test` / `tsc` 是否在最新代码上通过 `VerifyDelivery === verified`）；**② 分支清洁度**（源 worktree 与目标 `main` 是否有未提交脏文件）；**③ 重叠冲突预判**（`OverlappingFiles.length === 0`）。
   - 若门禁通过且零冲突，主按钮 `[应用 N 个提交到 main]` 亮绿；若发现 `OverlappingFiles`（如 `App.tsx` 同时在 main 和 worktree 被修改），界面直接在对应文件名旁标红“双向重叠”并允许点击对比两边变化，彻底消灭盲目合并。
4. **视觉呈现**：`44px` 顶部判决栏（3 颗状态灯 + 语义分组树 + 一键复验钮），清晰克制。
5. **技术依赖**：Core HEAD 已有 `VerifyDelivery`（`runtime/delivery.go`）、`WorktreeHandoffPlan` / `ApplySessionWorktree`（`runtime/worktree_handoff.go`）、`WorktreeConflicts`（`runtime/worktree_conflicts.go`）。现有 Desktop 已有基础 `WorktreeHandoffCard.tsx` 可直接进化。
6. **实施成本**：**S–M（约 1 人周）**。
7. **产品价值**：**极高**——是 LC“完成由运行时决定，不由模型自称”哲学在 UX 端的最强兑现。
8. **是否纳入 Desktop 2.0**：**明确纳入 2.0（M3 交付核心链路）**。

---

## 创新 5：注意力加权分诊与跨透镜“焦点脉冲”（Attention-Weighted Mission Triage & Focus Pulse）

1. **用户问题**：当同时运行 5–8 个会话（含子 Agent）时，传统侧栏要么按时间排把阻塞的旧会话淹没在底部，要么到处闪烁红点把用户逼疯；而一旦切去 IDE 全神贯注写代码，又完全不知道后台哪个 Agent 正在等自己批准闸门。
2. **创新设计**：构建基于优先级的**宁静注意力调度模型**：
   - 在 `Agents Home` 与侧栏顶部聚合所有处于 `waiting_gate`、`failed`、`interrupted` 且尚未查看的会话为精确分诊行；
   - 在 `IDE` 透镜右上角 Title Deck 仅展示**唯一一个**高度克制的 **`Focus Pulse` 胶囊**（例如 `2 运行 · 1 待批`），平时静默无动画，仅当有新闸门阻塞时轻点亮 1 颗琥珀色圆点，点击就地浮出极简 Popover 让用户直接浏览待批要点或一键 `⌘E` 跳转审批，不中断手头编码窗口。
3. **交互方式**：点击 `Focus Pulse` → 浮层展示阻塞项摘要（例如 `auth-refactor 等待写入 0005.sql`）+ `[就地预览审批]` 或 `[打开会话]`；批准后胶囊即时回退为静谧灰字运行计数。
4. **视觉呈现**：Title Deck 右段高 `26px` 微缩胶囊，文字用 `11px tabular-nums`，零闪烁红警、零桌面弹窗狂轰滥炸。
5. **技术依赖**：Core `HubSnapshot` + `GetWorkerTree` + 持久化 `attention.updated` 事件 + 现有 `useRunAnnouncement` 逻辑拓展。
6. **实施成本**：**S（约 0.5–1 人周）**。
7. **产品价值**：**高**——以 5% 的像素面积彻底解决多 Agent 并行的“后台焦虑”与“通知疲劳”。
8. **是否纳入 Desktop 2.0**：**明确纳入 2.0（M1/M2）**。

---

## 创新 6：`⌘L` 全域血统引文与动态引导排队（Universal Provenance Quote-to-Task & Live Steer Queue）

1. **用户问题**：在代码里看到一段可疑函数、在 Diff 里看到一行多余改动、或在终端里炸出 20 行栈追踪时，传统做法是手动复制→切会话→粘贴→手动打字解释文件行号。并且当 Agent 正在中途狂奔时，用户输入新建议往往只能干等或者硬打断重来。
2. **创新设计**：把 **`⌘L` 打造为贯穿双透镜、终端、Diff 与调试器的唯一上下文提取总线**——选区自动带上结构化血统元数据（`checkout` + `path` + `startLine-endLine` + 对应时刻的 `FileRevision` 指纹）；同时在会话底部提供运行中可随时编辑/撤回的 **Steer 引导排队区**。
3. **交互方式**：
   - 在 IDE 编辑器 / Terminal / Diff / Debug 控制台划选任意文本按 **`⌘L`**：自动将带血统标记的缩略芯片送入当前已系留的活跃会话（或右侧 Co-Pilot）Composer，**不强制把用户切走离开原页面**（除非用户按 `⇧⌘L` 显式跳过去）。
   - 如果该 Agent 正在运行中：用户按 `Enter` 可作为 **`SteerAgent` 引导指令**注入下一轮，或者按 `⌘↩` 留在“本地待发队列”里允许继续修改/撤回直到发送时刻。
4. **视觉呈现**：输入框内呈现 `12px` 单行可点检芯片（`📄 auth.go:42-58 @ 8f2a` 或 `>_ zsh · L104-120`），鼠标悬停可展开预览所引用行原文。
5. **技术依赖**：Core HEAD `FileRevision`（`runtime/editing.go:134`）、`SteerAgent`（Core `Hub` 引导能力）以及 `CORE-REQ-08`（若需对已入队服务端指令做修改/撤回，否则客户端暂存队列立即可实现）。
6. **实施成本**：**S–M（约 1 人周）**。
7. **产品价值**：**极高**——将代码阅读/终端排错与 Agent 协作之间的摩擦压缩到零。
8. **是否纳入 Desktop 2.0**：**`⌘L` 跨区引文芯片 + 客户端可编辑队列纳入 2.0（M2/M4）；Core 级服务端已提交队列撤回在 M3/2.1 随 `CORE-REQ-08` 跟进**。

---

## 综合纳入清单（2.0 vs 2.1）

| 创新编号 | 名称 | 2.0 / 2.1 裁决 | 核心理由 |
|---|---|---|---|
| **INN-01** | Write-Lease 非锁死共编护栏 | **纳入 2.0** | Core `editing.go` 已就绪，解决 Devin 最大痛点 |
| **INN-02** | Agent + DAP 双栖统一调试器 | **纳入 2.0（分两步）** | Core `agent_debugger` + `dap_debugger` 均已就绪且 `27880d8` 已有适配层 |
| **INN-03** | Context X-Ray 与验证记忆台 | **纳入 2.0** | 直接把 LC 独有 Cognitive Core 从黑盒变为日常可用能力 |
| **INN-04** | 证据门禁 Worktree 交付台 | **纳入 2.0** | 强绑定 LC 运行时裁决哲学，投入极低、回报极高 |
| **INN-05** | 注意力分诊与 Focus Pulse | **纳入 2.0** | 解决多 Agent 注意力过载的基础体验保障 |
| **INN-06** | `⌘L` 血统引文与动态引导队列 | **纳入 2.0** | 极大幅度提升人机协作频率与效率，技术路径清晰 |
| *(反面否决)* | 全自动后台跨项目认知图谱演化 & 自动修改系统提示词 | **推迟至 2.1+** | 缺少跨项目持久化索引机制，且易打破可审计/人类确认红线 |
