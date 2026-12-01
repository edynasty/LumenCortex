# LumenCortex Desktop 2.0 — DT Roadmap 独立审核 Finding Ledger

> 审核基线：`docs/desktop-2.0-dt-roadmap` @ `48a60a2a45b30bfca49863c0aa4f74dbc714eb8f`（tree `3345de4079d583229ae7084336584ffac5d8d2e2`）；生产基线 `feat/desktop-2.0-host-baseline` @ `5721539c755472fe6af64b59bb743c345a40cc4e`。  
> 编号约定：ChatGPT 总体规划者既提六项使用 `DT-DR-01`～`DT-DR-06`（避免与 2026-11-24 历史 `LC_DESKTOP_DESIGN_REVIEW.md` 中的 `DR-01`～`DR-21` 冲突）；Gemini Neon 本轮独立新发现使用 `DT-NEON-F01`～`DT-NEON-F10`。  
> 归属说明：本轮为只读设计审核，**未修改待审文档或生产代码**；各 Finding 均标注责任归属，实际修订待总体规划者统一授权。

## 汇总统计

| 级别 | 数量 | ID 列表 |
|---|---:|---|
| **P0** | **0** | — |
| **P1** | **5** | `DT-DR-01`、`DT-DR-03`、`DT-DR-05`、`DT-NEON-F01`、`DT-NEON-F02` |
| **P2** | **8** | `DT-DR-02`、`DT-DR-04`、`DT-DR-06`、`DT-NEON-F03`、`DT-NEON-F04`、`DT-NEON-F05`、`DT-NEON-F06`、`DT-NEON-F07` |
| **P3** | **3** | `DT-NEON-F08`、`DT-NEON-F09`、`DT-NEON-F10` |
| **合计** | **16** | 其中 `DT-DR-01`～`06` 全部 **`CONFIRMED`**（且每项均发现超出原审查意见的深层源码/Git 事实）；独立新增 10 项 |

---

## 第一部分：既有审查意见核实（`DT-DR-01`～`DT-DR-06`）

### `DT-DR-01` — Context Budget 数据来源根本性错误（将 Engine 进程工作内存误作 Session 模型上下文 Token）

- **唯一 ID**：`DT-DR-01`
- **核实裁决**：**`CONFIRMED`**（且实际影响比原审查意见更严重：Core 生产路径几乎不调用内存预留，数值恒为 0）
- **标题**：Cognitive Overview 与 Context Inspector 误用 `Health.usedBytes / Health.budget.hardBytes` 作为 Session 上下文 Token 占用并标注“实际”
- **严重程度**：**P1**
- **分类**：数据语义错误 / 架构边界错误
- **具体文档位置**：
  - `docs/desktop-2.0/COGNITIVE_WORKSPACE_DESIGN.md:20, 42, 74, 82`
  - `docs/desktop-2.0/DESKTOP_EXECUTION_ROADMAP.md:111, 200`
- **代码路径及符号**：
  - Core (`d0e631d` & `6180347`)：`LumenCortex-Core/internal/resource/manager.go:14-87`（`Budget{SoftBytes: 768<<20, HardBytes: 1024<<20, MaxAgents: 4}`、`Manager.UsedBytes()`、`Manager.Reserve()`）；`LumenCortex-Core/runtime/engine.go:633-648, 871-873`（`Engine.Health()`、`Engine.ReserveWorkingMemory`；`6180347` 位于 `:594-608, 798-799`）
  - Core 真实上下文窗口：`LumenCortex-Core/internal/window/window.go:24-31`（`window.Budget{Context, Output, Margin}`、`Entry.EchoTokens`）；`LumenCortex-Core/internal/agent/policy.go:73, 1030-1045`（`SelectWindowPrefix`、`ModeFull` / `ModeCompact`）；`LumenCortex-Core/protocol/agent.go:128-134` & `protocol/usage.go:13-38`（`Usage.AccumulateTokens`、`InputUsage`）
  - Desktop：`frontend/src/components/inspector/WindowPane.tsx:33-48`（已明确标为 `labels.runtime` / `labels.workingMemory`）
- **当前事实**：
  1. **Engine Resource Budget 的真实含义**：`resource.Manager` 计量的是单个 Core `Engine`（工作区级）进程内显式预留的 Go 工作内存（默认 `768 MiB` 软限 / `1024 MiB` 硬限）及并发 Agent 槽位（默认 4），注释明确写明 *"disk-backed session/history bytes should not be reserved here"*（`manager.go:66-67`）。更关键的是，全 Core 仓库中 `Engine.ReserveWorkingMemory` / `e.resources.Reserve` 在 RC3 `d0e631d` 与 `6180347` 中均仅有定义与单测（`manager_test.go`），**零生产调用者**——正常运行时 `health.usedBytes` 恒为 `0 B`（`0%`）。
  2. **Session Context Space 的真实含义**：Core 真正的模型上下文窗口在 `internal/window` 与 `internal/agent/send.go` 中以 **Token** 计（`window.Budget{Context, Output, Margin}`），由固定前缀 `System` + 必选 `State`（Task State）+ 自 `TaskState.windowStartSeq` 起的 `Transcript`（含 `EchoTokens`）构成，并在每次请求前通过 `SelectWindowPrefix` 决定 `ModeFull` 或 `ModeCompact`。
  3. **本轮 Prompt Tokens vs 累计 Token Usage vs Compaction/Cache**：`session.Usage`（`protocol.Usage`）经 `AccumulateTokens` **跨所有请求单调累加**（20 步会话的 `PromptTokens` 可远超单轮上下文上限）；`InputUsage`（`ordinary`/`cacheRead`/`cacheWrite`）区分计费口径，但缓存命中的 Token **仍占用当轮模型上下文容量**；Compaction（`windowStartSeq` 前移或切入 `ModeCompact`）会缩减下一轮实际 Prompt 占用，但不会减少累计 `Usage.PromptTokens`。
  4. **当前是否存在安全可展示的 Session 级上下文占用投影**：**不存在**。Core 目前仅向 Desktop 暴露 `GetTaskState`、`GetContextGraph`（来源/证据拓扑，非 Token 容量）与 `Health`（工作区运行内存），没有暴露当轮 `window.Result` / `ContextWindow` 容量或分段 Token 占比。
- **风险或影响**：用户看到“上下文 0%（实际）”或误导性工作区内存比例，在真正逼近上下文窗口/触发 Compaction 时毫无感知，直接破坏 LC Cognitive Workspace 的可信度（“实际”标签反成虚假事实）。
- **推荐修订**：
  1. 在 Inspector 中将 `Health.usedBytes / softBytes / hardBytes` 保持明确标注为**工作区宿主运行内存（Runtime Working Memory）**，绝不与 Session LLM 上下文混用或换算百分比。
  2. 在 `CORE-REQ-16a` 交付权威 Session Context Window 投影前，Overview 与 Context Inspector 不显示伪造百分比（仅在需占位说明时标“上下文占用：此 Core 版本未提供”或直接省略该段）。
  3. 将 `CORE-REQ-16` 拆出 `CORE-REQ-16a`（基于现有 `internal/window` 暴露只读 Token 窗口投影：`modelContextLimit`、`usableLimit`、`projectionMode`、分段 `exact/estimated/unknown`、最近压缩/重置点），不重新设计 Core Cognitive 算法。
- **影响的工作包**：`DT-02a`、`DT-02b`、`DT-02e`、`CORE-REQ-16`
- **是否阻塞首批开发**：**阻塞 `DT-02a` / `DT-02b` 按现稿实施**（须先修订文档再开写）；不阻塞 `DT-01a/b`
- **是否需要 Core 协调**：是（纳入 `CORE-REQ-16a`，由 Core 在 HP-P3 定义权威只读投影）
- **验证方式**：源码审查确认 Overview/Context Inspector 零处将 `health.usedBytes` 渲染为上下文百分比；单元测试覆盖“无上下文窗口能力时显示不支持/省略，绝不显示 0% 实际”。
- **发现归属**：ChatGPT 总体规划者初提；Gemini Neon 独立核实并补充零调用者与 `internal/window` 证据（待授权后同步修订文档）。

---

### `DT-DR-02` — 模型费用缺少真实来源（`HubSpend` 甚至无 USD 字段）

- **唯一 ID**：`DT-DR-02`
- **核实裁决**：**`CONFIRMED`**（实际比原审查意见更彻底：`HubSpend` 根本没有金额字段）
- **标题**：`COGNITIVE_WORKSPACE_DESIGN.md` 计划在 Overview 展示 `花费 ≈$0.14（估算）`，但 Core 与 Desktop `HubSpend` 既无实际金额也无估算金额字段
- **严重程度**：**P2**
- **分类**：数据语义错误 / 契约幻觉
- **具体文档位置**：
  - `docs/desktop-2.0/COGNITIVE_WORKSPACE_DESIGN.md:64, 74, 84`
  - `docs/desktop-2.0/DESKTOP_EXECUTION_ROADMAP.md:111, 200`
- **代码路径及符号**：
  - Core RC3 (`d0e631d`)：`LumenCortex-Core/runtime/hub_control.go:82-91, 695-705`（`type HubSpend` 仅含 `Requests`、`PromptTokens`、`CompletionTokens`、`TotalTokens`、`InputUsage`、`CostKnown`；`sessionUsage()` 未赋值 `CostKnown`，故恒为 `false`）
  - Core `6180347`：`runtime/hub_control.go:81-89`（甚至不含 `InputUsage`，仅 5 字段，`CostKnown` 恒为 `false`）
  - Core 运行期预算：`LumenCortex-Core/internal/agent/budget.go:17-27, 80-98`（`agent.Spend` 仅存在于单次运行内存中用于 `budget.warning` 与 `RecordChildSpend`，未持久化到 `session.Usage` 也未通过 `HubSpend` 暴露）
  - Desktop：`frontend/src/lib/hub-types.ts:23-30`（`HubSpend` 无 `costUsd`/`estimatedCostUsd` 字段，且注释明确写明 *"cost is unknown because Core does not persist a price per request"*）；`frontend/src/components/timeline/timeline-copy.ts:155-163`（已有 `budget.spend` 渲染器如实只显示 Token 与请求数，未编造美元金额）
- **当前事实**：Core 依据 ADR-0019 §6 明确不持久化每请求价格；`HubSpend` 既没有 `costUsd` 也没有 `estimatedCostUsd`，且 `costKnown` 永远是 `false`。Desktop 端也没有任何可信上游计费账单来源。工作区 `AGENTS.md`（Model price reference and actual-spend separation）亦明令禁止将目录估算伪装成实际花费。
- **风险或影响**：按现设计无法实现（字段根本不存在）；若实施者为迎合文档而在前端用 `lumencortex.json` 配置价格乘以累计 Token 自行估算，会漏算缓存折扣、分时费率、跨模型切换与失败重试，制造虚假金额。
- **推荐修订**：
  1. Overview 摘要中彻底移除 `花费 ≈$0.14（估算）` 设想。
  2. 改展示 Core 已真实提供的 **`请求数 + 累计 Token`（如 `4 次请求 · 18.2k tokens`）**，并在接入 RC3 `InputUsage` 且 `readCoveredInput > 0` 时展示缓存读取命中信息；金额仅在未来 Core 提供带明确来源/可信度标记的权威字段时才按条件展示，否则不展示或标“费用未知”。
- **影响的工作包**：`DT-02a`、`DT-02e`
- **是否阻塞首批开发**：**阻塞 `DT-02a` 按现稿实施**（需先改设计稿）；不阻塞 `DT-01a/b`
- **是否需要 Core 协调**：否（当前展示真实请求与 Token；未来若需费用视图另归 Core 权威契约）
- **验证方式**：单元测试验证 `HubSpend` 下仅渲染真实请求/Token，绝不输出伪造 `$` 估算值。
- **发现归属**：ChatGPT 总体规划者初提；Gemini Neon 独立核实并补证无字段与 `timeline-copy.ts` 先例。

---

### `DT-DR-03` — Monaco Diff 缺少完整双侧文本输入，且 `DT-03b` 以 `monaco.editor.colorize` 实质击穿 C3 懒加载承诺

- **唯一 ID**：`DT-DR-03`
- **核实裁决**：**`CONFIRMED`**（并发现两处额外硬伤：① `engine.ts:12` 导入的仅是 `.diff` 语法包而非 Diff Editor 服务；② `DT-03b` 在对话代码块中调用 `monaco.editor.colorize` 会在 Agents 首条含代码回复时运行时拉起 7.3 MiB Monaco + 2 个 Worker + 高内存）
- **标题**：`DT-03a` 缺乏安全完整的双侧文件读取契约，且 `DT-03b` 用 Monaco 给对话代码块着色破坏 Agents 零 Monaco 边界（C3）
- **严重程度**：**P1**
- **分类**：架构与契约缺口 / 性能与内存回归 / 开源组件选型不当
- **具体文档位置**：
  - `docs/desktop-2.0/IDE_COMPONENT_REUSE_PLAN.md:12-13, 31-32, 45-46, 57-59`
  - `docs/desktop-2.0/DESKTOP_EXECUTION_ROADMAP.md:112, 149-150`
- **代码路径及符号**：
  - Core：`LumenCortex-Core/internal/repository/service.go:20, 72-78, 223-266`（`MaxDiffBytes = 1<<20`、`GitDiff{Path, Content, Bytes, Truncated, Staged}`、仅执行 `git diff --no-ext-diff --no-color --unified=3 [--cached]`；`parseStatus:233-236` 仅保留单一 `Path` 而丢失重命名 `OldPath`）；`LumenCortex-Core/runtime/workspace_file.go:24-77`（`ReadWorkspaceFile`/`SessionReadWorkspaceFile` 仅读工作区磁盘单侧，4 MiB 上限，无法读 `HEAD` 或 Git Index `:0:<path>`）
  - Desktop：`frontend/src/components/ide/code/engine.ts:4-5, 12, 50-85, 124-155`（`@codingame/monaco-vscode-diff-default-extension` 是 `.diff`/`.patch` TextMate 语法扩展，不是 Diff Editor 服务；`TOKEN_COLORS` 无任何 `diffEditor.*` token）；`frontend/src/components/ide/editors.tsx:168-264`；`frontend/src/components/review/ReviewDiffViewer.tsx:55-139`；`frontend/src/components/thread/CodeBlock.tsx:11-44`；`frontend/src/lib/syntax.ts:1-72`
  - 既有实测证据：`docs/desktop-2.0/module-3-ide/VSCODE_PROBE.md:49, 54, 106`（懒加载工作台 11.2 MB、冷启动 486ms+1143ms、RSS 增量 +492/+505 MiB）；`docs/desktop-2.0/module-3-ide/DESIGN.md:302`（生产 `I3-E1` 编辑器 chunk 7.3 MiB，C3 旨在防止其进入 Agents 路径）
- **当前事实**：
  1. **缺少完整双侧文本**：`GitDiff.Content` 是 3 行上下文的 Unified Patch（且超 1 MiB 截断），不是完整双侧文件。`Staged` 对比 `HEAD` 与 `Index`，`Unstaged` 对比 `Index` 与 `Worktree`；现有 `ReadWorkspaceFile` 只能读 `Worktree`，根本读不到 `HEAD` 与 `Index`，也读不到已删除文件旧内容、重命名原路径（`GitFileStatus` 无 `oldPath`）或未跟踪文件的单侧完整新增视图（`git diff` 对 `??` 返回空）。
  2. **并发竞态与 Revision 一致性**：在 Active Worktree Tether 下 Agent 可能并发修改文件；即便前端拼凑两次独立读取，也存在 TOCTOU 竞态（旧侧与新侧来自不同快照），且无原子 `snapshotRevision` 证明一致。
  3. **不可从截断 Patch 伪造完整文件**：试图把 `--unified=3` Patch 反推成 Monaco 的 original/modified model 会丢失上下文行号、折叠区、完整语法状态与截断区间，反而比现有 Patch Viewer 更不准确。
  4. **对话代码块用 `monaco.editor.colorize` 击穿 C3**：虽然 `DT-03b` 用“静态 chunk 不含 `monaco`”过构建检查，但编码 Agent 几乎每条回复都含代码块——用户打开第一个对话就会在 **Agents 模式**下运行时拉起 7.3 MiB Monaco + 20 个语法包 + `TextMateWorker` + `EditorWorker` + VS Code Theme/Extension 服务，造成数百 MiB RSS 与 >1s 首次着色抖动，且在 Agents "变更"页（`ReviewWorkspace`）和 SCM 页同样引入 Monaco 内存税。
- **风险或影响**：`DT-03a` 按现有接口无法安全实施；`DT-03b` 实施后会直接恶化 Agents 主场景启动延迟与内存占用，违背 `LC-D13` C2/C3 本意。
- **推荐修订（唯一方案）**：
  1. **立即解耦 `DT-03b`（对话代码块 + Patch Viewer 着色）**：采用 **`shiki`（`shiki/core` + `shiki/engine/javascript` + 按需懒加载 TextMate 语言包 + VS Code `dark-plus`/`light-plus` 主题）** 替代 `lib/syntax.ts` 与 `SyntaxLine.tsx`。零 WASM、零 Web Worker、零 Monaco 依赖，保持与 VS Code 相同的 TextMate 语法质量，满足 `LC-D20`（不自写高亮器）且真正守住 `LC-D13` C3（Agents 模式彻底零 Monaco）。
  2. **区分“Patch Review”与“全文件交互式 Diff 编辑器”**：
     - **近期（零 Core 阻塞）**：Agents 会话"变更"页、SCM 列表与 IDE 差异暂保留 Patch Viewer 语义（基于 `ReviewDiffViewer` + Shiki 高亮 + 可选词级内联 diff，或评估成熟轻量 Patch 组件 `@pierre/diffs` / `@git-diff-view/react`），保证截断/二进制/删除/重命名场景 100% 诚实。
     - **中期（登记为新正式 Core 需求 `CORE-REQ-18`）**：向 Core 申请原子、有界、受权限约束的 **双侧文件对比接口（Two-Sided Git Diff Pair）**（支持 `HEAD..Index`、`Index..Worktree`、新增/删除/重命名 `oldPath`/未跟踪、二进制与大小上限标记、单一快照 `revision` 避免竞态）。待该契约就位后，再在 **IDE 模式**内复用已加载的 Monaco 引擎接入 `createDiffEditor`（补齐 `diffEditor.*` 主题 token），为后续 `CORE-REQ-02` 右侧可编辑 Diff 铺路。
- **影响的工作包**：`DT-03a`、`DT-03b`、`CORE_REQUIREMENTS_REGISTER.md`（新增 `CORE-REQ-18`）
- **是否阻塞首批开发**：**阻塞原版 `DT-03a/b` 实施**；改为 Shiki 方案后 `DT-03b` 可立即无阻塞实施
- **是否需要 Core 协调**：全文件 Monaco Diff（`DT-03a` Phase 2）需要 Core 接收 `CORE-REQ-18`；Shiki 升级零 Core 依赖
- **验证方式**：Agents 打开含 10 个代码块的会话时 DevTools/打包探针确认零 Monaco chunk 加载、零 TextMateWorker 启动；`lib/syntax.ts` 彻底删除；IDE 全文件 Diff 仅在 `CORE-REQ-18` 真实 Core fixture 通过后才准入。
- **发现归属**：ChatGPT 总体规划者初提；Gemini Neon 独立核实 `service.go`/`workspace_file.go`/`engine.ts` 并补证 `DT-03b` 击穿 C3 及给出 Shiki + 两层 Diff 唯一方案。

---

### `DT-DR-04` — 原生菜单与 native keybinding 数量关系逻辑错误及自证测试隐患

- **唯一 ID**：`DT-DR-04`
- **核实裁决**：**`CONFIRMED`**（并发现 `native-menu.json` 缺少 `accelerator` 与双语 `labels` 字段，会导致 Go 端仍需硬编码）
- **标题**：`WORKBENCH_EXTENSION_DESIGN.md` 错误要求 12 个原生菜单项与 11 个 `native` 快捷键双向相等，且拟议测试从同一 JSON 自证
- **严重程度**：**P2**
- **分类**：测试完整性缺陷 / 规范逻辑错误
- **具体文档位置**：
  - `docs/desktop-2.0/WORKBENCH_EXTENSION_DESIGN.md:14, 65, 70, 105, 117`
  - `docs/desktop-2.0/REVIEW_LEDGER.md`（`DT01-F01` 条目）
- **代码路径及符号**：
  - Desktop Go：`menu.go:20-31, 47-64, 68-102, 137-148`（12 项自定义菜单；`:93` `view.AddText(l.resetLayout, nil, command(menuCommandResetLayout))` 无快捷键；`:138` `runtime.GOOS != "darwin"` 返回 `false`）；`menu_test.go:67-83`（Go 端独立验证全部 12 项及 `Reset Layout` 的空 accelerator `""`）
  - Desktop TS：`frontend/src/lib/native-menu.ts:25-39`（映射全部 12 项含 `reset-layout`）；`frontend/src/lib/native-menu.test.ts:10-13, 47-51`（手抄 11 项子集以凑平双向相等，漏测 `reset-layout`）；`frontend/src/workbench/commands/default-keybindings.ts:56-117`（11 条 `native: true`）；`frontend/src/workbench/commands/keymap.ts:11-12, 255-275`（`nativeMenuInstalled()` 为真时 WebView 让出 `native: true` 按键避免双重触发）
- **当前事实**：
  1. 原生菜单有 **12 项**，带快捷键的菜单子集有 **11 项**，`reset-layout` 刻意不设 accelerator（`menu.go:93` 传 `nil`）。两者数量不等是正确产品行为。
  2. `WORKBENCH_EXTENSION_DESIGN.md:70` 写“命令表里每个 `native` 键必须在菜单表里，**反之亦然**”存在直接逻辑矛盾——按字面执行必然在 `reset-layout` 上失败，或诱使实现者给 `reset-layout` 强加快捷键。
  3. 平台差异与去重：`SetMenuLocale` 仅在 `darwin` 返回 `true`，非 macOS 下 `nativeMenuInstalled()` 为 `false`，WebView 键位监听器接管全部 11 项，无重复触发；macOS 下若某菜单项带 accelerator 却忘了在 `default-keybindings.ts` 标 `native: true`，则会导致 macOS 原生菜单和 WebView 同时触发两次命令。
  4. **额外发现**：`WORKBENCH_EXTENSION_DESIGN.md:65` 定义的 `native-menu.json` 仅有 `{menu, command, order, separatorBefore?}`，缺少 **`id`（Go emit 名）、`accelerator`（nullable）、`label`（zh-CN/en 或关联键）**，若不补全，Go `menu.go` 仍需维护平行的 12 项 switch；同时 `:105` 写“测试改为从 JSON 推导”，若所有测试都动态遍历同一 JSON 而无独立行为预期，将退化为自证式测试（改坏 JSON 不会红）。
- **风险或影响**：DT-01b 实施时要么破坏“不给 `reset-layout` 设快捷键”的正确设计，要么写出无法捕获真实漂移的自证测试。
- **推荐修订**：
  1. 将校验不变量更正为两条分离断言：
     - **完整菜单集（12 项）**：每个菜单项的 `command` 必须存在于 `CommandId`，`menuCommandId` 穷尽映射全部菜单项。
     - **带快捷键子集（11 项）**：`{ menuItems where accelerator != null }` 与 `{ DEFAULT_KEYBINDINGS where native === true }` **严格双向相等且键组合语义一致**；明确断言 `reset-layout` 属于菜单集、不属于 `native` 键位集且 `accelerator === null`。
  2. 在 `native-menu.json` 中显式纳入 `id`、`menu`、`command`、`accelerator`（可为 `null`）、`labels: { "zh-CN", "en" }`、`separatorBefore`，真正消除 Go/TS 平行维护；同时保留 `menu_test.go` 与 TS 测试中对关键行为契约（如 `⌘W`、`⇧⌘T`、`⌃⌘1/2`、`reset-layout` 无快捷键、非 darwin 降级）的**独立显式断言**，杜绝纯自证。
- **影响的工作包**：`DT-01b`、`REVIEW_LEDGER.md`（`DT01-F01` 修订说明）
- **是否阻塞首批开发**：**需在 `DT-01b` 写代码前修正该不变量（10 分钟文档修订），不阻塞启动**
- **是否需要 Core 协调**：否
- **验证方式**：红/绿验证——在 `native-menu.json` 中临时移除 `reset-layout` 或给 `reset-layout` 错误加 accelerator 或漏标一条 `native: true`，Go 与 TS 测试均确定性失败。
- **发现归属**：ChatGPT 总体规划者初提；Gemini Neon 独立核实并补充 JSON schema 缺口与自证风险。

---

### `DT-DR-05` — Host Adapter 迁移过度串行依赖正式发版，且设计包未反映 Core 最新独立审核与 HP-P1C 授权状态

- **唯一 ID**：`DT-DR-05`
- **核实裁决**：**`CONFIRMED`**（且核实出 `48a60a2` 相对 Core 实时状态已滞后一个关键决策周期）
- **标题**：`DESKTOP_EXECUTION_ROADMAP.md` 与 `HOST_MIGRATION_DEPENDENCY_MATRIX.md` 将隔离开发联调绑定至 Core 正式发版，且遗漏 16:02 HP-P1 `REVISE_REQUIRED` 审核与 16:08 Owner `HP-P1C` 授权
- **严重程度**：**P1**
- **分类**：开发优先级与依赖治理缺陷 / 基线事实陈旧
- **具体文档位置**：
  - `docs/desktop-2.0/DESKTOP_EXECUTION_ROADMAP.md:27-28, 86, 123, 191`
  - `docs/desktop-2.0/DESKTOP_DECISION_REGISTER.md:53`（Q2）
  - `docs/desktop-2.0/CORE_REQUIREMENTS_REGISTER.md:12-13`
  - `docs/desktop-2.0/host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md:10-14, 55-58`
- **代码路径及符号**：
  - Core HP-P1 独立审核：`bench/evidence/host-contract-v1-independent-review-20261201/HOST_CONTRACT_V1_INDEPENDENT_REVIEW.md:7, 24-38`（16:02，裁决 **`REVISE_REQUIRED`**，0 P0 / 5 P1 / 6 P2：`HP1-F01..F11`）
  - Core HP-P1C 授权：`wt/core-host-contract-v1/docs/adr/governance/host-platform-p1c-owner-approval-2026-12-01.md:3-19` & `wt/core-host-contract-v1/docs/reports/host-contract-p1c-20261201/DESIGN_DECISION_REGISTER.accepted.json`（16:08–16:09，Owner 批准 `HB-S01..08` 全选 A、授权实施 `HP-P1C` `C1..C5` 与三项发布前纠偏、`HP-P2` 保持 `HOLD`）
  - Core 当前未提交工作树：`wt/core-host-contract-v1`（HEAD 仍为 `e1b169e`，工作树内正在进行大量 HP-P1C 生产与测试修改）
- **当前事实**：
  1. Opus 在 17:04 提交 `48a60a2` 时仍把 `feat/core-host-contract-v1` 写成“未独立审核”，把 `HB-S01..08` / `HP-P1C` 写成“未提交、待批准”。实际上 HP-P1 已在 16:02 被判 **`REVISE_REQUIRED`**，而 `HB-S01..08` 与 `HP-P1C` 已在 16:08 获 Owner 授权并正在 `wt/core-host-contract-v1` 实施中（但尚未提交、尚未独立验收）。
  2. `DESKTOP_EXECUTION_ROADMAP.md:123` 与 Q2 要求“等 Core 发布含 Host v1 的正式版本”才切换开发参照或启动 DT-04，人为将 **隔离开发联调**（本可用 `scripts/with-local-core.sh` 指向经独立验收的精确 Core Commit SHA）与 **正式发版钉住**（`go.mod` SemVer Tag，仅用于 DT-08 发布）绑死在同一道串行门上。
  3. 同时，**反向风险也必须守住**：当前 `wt/core-host-contract-v1` 是脏工作树且 HP-P1C 未独立验收，绝不可提前接入；`6a826de` 已被判 `REVISE_REQUIRED`（含 5 个 P1 准入/回执/取消缺陷），也不应单独针对 `6a826de` 开 `DT-04b`。
- **风险或影响**：若按原路线死等正式发布，Desktop 会在 Core HP-P1C 独立验收通过后仍被迫空转；反之若未区分“活动脏工作树 / 已提交未验收 / 已独立验收精确 Commit / 正式发布 Tag”，则可能把未稳定契约引入 Desktop。
- **推荐修订**：建立清晰的三级接入纪律重定 `DT-04.0`～`DT-04c` 准入条件：
  1. **未验收候选 / 活动脏工作树**（如当前 `6a826de` `REVISE_REQUIRED` 与脏 `wt/core-host-contract-v1`）：仅允许只读设计核对，**禁止**写 Desktop Adapter 代码。
  2. **经独立验收的精确提交（HP-P1C PASS Commit SHA）**：经授权即可在 Desktop 隔离集成开发分支上通过 `scripts/with-local-core.sh` 连续推进 `DT-04a`（切换 RC3+P1C 基线与 `HB-RC3-01..05` 处理）→ `DT-04b`（8 个 v1 映射绑定）→ `DT-04c`（HP-P1C 组），**无需等待 Core 打正式 Tag/发版**；正式 `go.mod` 仍保持 `v0.1.4` 不动。
  3. **正式发布版本（Core SemVer Tag）**：用于 `DT-08` 更新 `go.mod` 正式 pin 与 `--mode release` 验收。
- **影响的工作包**：`DT-04.0`、`DT-04a`、`DT-04b`、`DT-04c`、`DT-08`、Q2
- **是否阻塞首批开发**：不阻塞 `DT-01`/`DT-02`/`DT-03b`；**必须在开启任何 DT-04 切片前更新准入矩阵**
- **是否需要 Core 协调**：是（等待 Core HP-P1C 提交并通过独立验收给出精确 Commit SHA）
- **验证方式**：`DT-04.0` 登记精确的 Core HP-P1C 独立验收报告路径与 Commit SHA，且确认工作树 clean、非脏目录。
- **发现归属**：ChatGPT 总体规划者初提；Gemini Neon 独立核实 16:02/16:08 实时文档与脏工作树事实。

---

### `DT-DR-06` — Git 分支清理方案证据严重不足（15/16 候选分支被 `REVIEW_LEDGER.md` 引用且无远端备份）

- **唯一 ID**：`DT-DR-06`
- **核实裁决**：**`CONFIRMED`**（已通过脚本逐分支核验证据链断裂事实）
- **标题**：Q3 选项 A 仅凭 `git cherry` 补丁等价即宣称删除 16 个历史分支“零信息损失”，忽略 `REVIEW_LEDGER.md` 审计溯源与 4 个含未跟踪文件的工作树
- **严重程度**：**P2**
- **分类**：Git 治理与证据完整性风险
- **具体文档位置**：
  - `docs/desktop-2.0/DESKTOP_DECISION_REGISTER.md:54, 65, 77`（Q3 与 §5 表 B）
  - `docs/desktop-2.0/DESKTOP_EXECUTION_ROADMAP.md:192`
- **代码路径及符号**：
  - Desktop 仓库本地分支与工作树（`LumenCortex-Desktop`）；`docs/desktop-2.0/REVIEW_LEDGER.md`
- **当前事实**（2026-12-01 实测 16 个表 B 分支）：
  1. `git cherry feat/desktop-2.0-host-baseline <b>` 确为 0 条 `+` 行（补丁等价成立），且修改的文件路径在基线中均存在。
  2. **关键证据丢失风险**：经脚本交叉检索，16 个分支中有 **15 个**（除 `lab/desktop-2.0-vscode-probe` 外全部 15 个 `review/desktop-2.0-*` 分支）的分支名和 **48 个原始审核 Commit SHA** 被直接记录在 `docs/desktop-2.0/REVIEW_LEDGER.md` 中作为独立审核与修复证据（例如 `review/desktop-2.0-d4-2a` 有 11 个 SHA 被引用、`a2-8` 有 7 个、`m2-a5` 有 5 个、`s2r` 有 4 个、`r3-independent` 的 `5b72791` 等）。因为合入主线采用的是 `cherry-pick`（生成了新 SHA），且远端 `origin` **不包含**这 16 个分支中的任何一个——一旦删除这些本地分支并在后续 `git gc` 回收不可达对象，**`REVIEW_LEDGER.md` 中的全部原始审核提交 SHA、原始父图谱与审核提交元数据将永久失效**！
  3. **未跟踪文件风险**：16 个分支对应工作树中有 **4 个并非干净工作树**：
     - `wt/desktop-2.0-review-r3`（`review/desktop-2.0-r3-independent`）：含 3 项未跟踪内容，包括独立审核配置 `frontend/playwright.review.config.ts` 与 `frontend/vite.review.config.ts`；
     - `wt/desktop-2.0-review-m2a2`：含 Wails 生成物 3 项；
     - `wt/desktop-2.0-review-m2a4`：含 `frontend/wailsjs/`；
     - `wt/desktop-2.0-review-i3e1`：含 `frontend/node_modules`。
  4. **活动进程/外部工具检查缺失**：未核查是否有运行中/挂起的 Paseo 会话、IDE 窗口或本地脚本仍指向这些 `wt/desktop-2.0-review-*` 路径。
- **风险或影响**：盲目执行 Q3 选项 A 将破坏 Desktop 2.0 历史审计链的可验证性，并误删 `wt/desktop-2.0-review-r3` 中未提交的审核配置文件。
- **推荐修订**：将 Q3 改为 **`A_WITH_ARCHIVE_AND_GUARDS`**：
  1. **删除前必须先归档**：将拟清理批次的全部精确分支名与完整 40 位 SHA 写入清单，打包生成只读可验证归档 **`git bundle create`**（存放于本地/受控归档目录并记录 `SHA256SUMS` 与 `git bundle verify` 证据），确保 `REVIEW_LEDGER.md` 所有历史 SHA 永远可离线还原核验。
  2. **先清工作树、后删分支，并逐个排查未跟踪文件**：对上述 4 个含未跟踪文件的工作树逐一确认（特别是 `wt/desktop-2.0-review-r3` 的两份 `*.review.config.ts` 决定归档或舍弃）；清理前检查 `lsof` / Paseo 活动工作区，确认无活动 Agent 或外部工具占用路径。
  3. **按批经 Owner 对精确清单（分支名 + SHA + 归档校验值）逐批授权**；不建破坏性 Tag、不 force push、不重写历史。
- **影响的工作包**：`DT-00` 治理清理、Q3
- **是否阻塞首批开发**：**不阻塞**（分支清理与开发正交，可延后或按归档守卫执行）
- **是否需要 Core 协调**：否
- **验证方式**：归档 bundle 执行 `git bundle verify` exit 0 且 `git bundle list-heads` 逐一匹配 16 个目标 SHA；清理前确认 0 进程占用、0 未审定未跟踪文件。
- **发现归属**：ChatGPT 总体规划者初提；Gemini Neon 独立跑脚本量化 15/16 Ledger 引用与 4/16 脏工作树事实。

---

## 第二部分：Gemini Neon 独立新发现（`DT-NEON-F01`～`DT-NEON-F10`）

### `DT-NEON-F01` — `DT-04c` 迁移 `StartAgent`/`ContinueAgent` 会与 D4-1 Agent 调试（`withRunDebug`）冲突并导致功能回归

- **唯一 ID**：`DT-NEON-F01`
- **标题**：Desktop 每次运行启动均通过 `withRunDebug` 注入 `AgentConfig.Debug`，而 Core HP-P1C C2 明确排除 `Debug` 至 HP-P4，按原 `DT-04c` 迁移将破坏 D4-1
- **严重程度**：**P1**
- **分类**：Desktop ↔ Core 隐性耦合 / 兼容性与生命周期回归
- **具体文档位置**：
  - `docs/desktop-2.0/host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md:35, 44, 58`
- **代码路径及符号**：
  - Desktop 前端：`frontend/src/lib/agent-pause-points.ts:185-216`（`withRunDebug`、`startAgentRun`、`continueAgentRun`：每条从 Desktop 发起的启动/续跑都会自动附带 `config.debug = { pauseOnStart, breakpoints }`）；`frontend/src/app/hooks/useAgentActions.ts:4, 68, 123`；`frontend/src/app/agent-config.ts:8-25`（生产前端实际传递 `modelRef, effort, policy, maxSteps, maxToolCallsPerStep: 8, delegation, agent`，**不传** `temperature` 与 `maxTokens`）
  - Desktop Go：`internal/backend/runtime.go:81, 440-459`（`AgentConfig.Debug *lcx.AgentDebugOptions` 直接映射到 `lcx.AgentOptions.Debug`）
  - Core HP-P1C 授权范围：`wt/core-host-contract-v1/docs/reports/host-contract-p1c-20261201/HP_P1C_IMPLEMENTATION_SCOPE.md:29`（C2 明确规定：*"Debug/控制器不属于 P1C。客户端若真请求这些，不得丢弃后重发；以未协商能力拒绝，归 P3（rich input）/P4（Debug）"*）
- **当前事实**：Opus 在 `HOST_MIGRATION_DEPENDENCY_MATRIX.md:58` 将 `start_run`（`StartAgent`/`ContinueAgent`）整体划入 `DT-04c`（要求“P1C 组零直连”），同时在 §4 #2 禁止已迁移绑定回落直连。但 Desktop 已验收的 D4-1 Agent 执行调试（暂停点、`pauseOnStart`）正是通过 `StartAgent`/`ContinueAgent` 的 `config.debug` 字段触发的！HP-P1C `execution.startIntent` 不接受 `Debug` 且禁止静默丢弃。
- **风险或影响**：若在 `DT-04c` 直接把 `StartAgent`/`ContinueAgent` 全部切到 `execution.startIntent`，要么 D4-1 Agent 调试在 P1C～P3 整个期间完全报废（被拒绝），要么实现者违规静默丢弃 `config.debug` 或偷偷回落直连破坏单一路径规则。
- **推荐修订**：
  1. 在 `DT-04c` 明确拆分 `start_run` 的路由边界（**非失败回落，而是前置能力路由**）：
     - 无 `config.debug` 的常规启动/续跑（99% 场景）：全部经 `hostclient` → `execution.startIntent`（`execution.intent.v1`），零直连。
     - 显式携带 `config.debug` 的 D4-1 调试启动：在 `HP-P4`（`agent_debug` 能力就绪）前，显式标记为 **`P4_DEFERRED_DEBUG_START`** 留在受审定的 Embedded 直连清单中（并在 Daemon profile 下明确报 `UNSUPPORTED`，绝不静默丢弃 `debug` 参数），待 `HP-P4` 一次性迁移清零；**或**由 Core 在 HP-P1C 之后为 `startIntent` 单独增补窄范围 `execution.debug_intent.v1` 能力。
  2. 同时更正 `HOST_MIGRATION_DEPENDENCY_MATRIX.md:35` 对 `Temperature`/`MaxTokens` 的描述：核实生产前端 `buildAgentConfig` 并不发 `temperature`/`maxTokens`，避免为无真实调用者的字段过度阻塞迁移。
- **影响的工作包**：`DT-04c`、`DT-05c`、`CORE_REQUIREMENTS_REGISTER.md`
- **是否阻塞首批开发**：不阻塞 `DT-01`/`DT-02`/`DT-03`；**阻塞 `DT-04c` 进入实施**
- **是否需要 Core 协调**：是（确认 D4-1 `config.debug` 是留到 HP-P4 随 `agent_debug` 统一迁，还是提前定义窄 capability）
- **验证方式**：`DT-04c` 新增负例测试：携带 `config.debug` 时绝不静默剥离并误启动无断点运行；无 `debug` 时 100% 走 `execution.startIntent`。
- **发现归属**：Gemini Neon 独立发现。

---

### `DT-NEON-F02` — `DT-02c` 直接挂载 `EditingPanel` 破坏只读投影边界、引入危险无确认写操作、存在已删除 CSS 类名与卸载丢事件缺陷

- **唯一 ID**：`DT-NEON-F02`
- **标题**：将内部调试组件 `EditingPanel` 直接挂入 Inspector“文件”页存在写权限越界、样式损坏与事件归零三大缺陷
- **严重程度**：**P1**
- **分类**：产品体验缺陷 / 安全与权限边界违背 / 组件质量缺陷
- **具体文档位置**：
  - `docs/desktop-2.0/COGNITIVE_WORKSPACE_DESIGN.md:9, 29, 65, 109`
  - `docs/desktop-2.0/DESKTOP_EXECUTION_ROADMAP.md:61, 95, 153`
- **代码路径及符号**：
  - Desktop：`frontend/src/components/inspector/EditingPanel.tsx:13-92`（`:26-32` 仅在挂载期间监听 `onRuntimeEvent`；`:58, 76-77, 89` 引用已被删除的 `.pd-breakpoints`、`.pd-row`、`.pd-value`；`:63` 无任何确认或所有权校验直接调 `bridge.releaseWriteLease`；`:66-73` 提供 4096 字符手工输入路径查 revision 的开发者调试表单）
  - Desktop：`frontend/src/components/inspector/Inspector.tsx:157-162`（切换 Inspector 分页时直接条件卸载非当前分页：`{tab === "files" && filesPanel}`）
  - 历史台账证据：`docs/desktop-2.0/REVIEW_LEDGER.md:172`（`M2-L20` 记录 `program-debug.css` 已在 D4-2a 删除，导致 `.pd-breakpoints` 失去全部样式）
- **当前事实**：
  1. **违背 DT-02 自身只读原则**：`COGNITIVE_WORKSPACE_DESIGN.md:9` 与总路线 `:95` 明确定义认知投影“只读、数据只来自 Core 的读接口”，但 `EditingPanel.tsx:63` 直接暴露了写操作 `bridge.releaseWriteLease({ path, holder })`，且无确认框、无“该租约正被活动 Agent 持有”的护栏提示，误点会破坏运行中 Agent 的文件写锁！
  2. **样式已残缺**：`EditingPanel` 使用的 `.pd-breakpoints`/`.pd-row`/`.pd-value` 类在 D4-2a 删除 `program-debug.css` 后已无任何样式定义，挂上去即渲染为浏览器默认无样式列表。
  3. **事件必然归零**：`EditingPanel` 注释自己写明 *"Core does not persist edit events, so the list is what this run observed"*，而 `Inspector` 仅在用户停留在“文件”页时才挂载 `filesPanel`——用户运行完任务再切到“文件”页时，`EditingPanel` 永远显示 0 条提交/冲突记录！
  4. **产品形态错误**：4096 字符手工 revision 查询框属于内部 Harness 开发调试工具，不符合日常“文件”页的 Lumen Glass 体验与 `RC-NEW-01`（WriteLease 共编护栏：仅在文件行/编辑器头针对有活跃租约或冲突的文件展示清晰护栏）。
- **风险或影响**：将未清理的内部调试工具直接挂进面向用户的 Inspector，既破坏视觉一致性，又提供无保护的强制释放写锁入口，且绝大多数时刻展示空事件列表。
- **推荐修订**：
  1. **否决“直接挂载 `EditingPanel`”**。
  2. 改为按 `RC-NEW-01` 设计轻量、**只读优先**的文件租约徽标与变更冲突提示：在“文件”页的既有文件列表中，仅当 `WriteLeases` 命中该文件时显示紧凑租约标记（持有者 + TTL）；若确需提供“强制释放过期/卡死租约”动作，必须放入显式二级危险确认（含持有人/活跃状态警告与权限检查），并移除 4096 字符手工 revision 输入框与废弃 `.pd-*` 类名。
  3. 将 `edit.committed`/`edit.conflict` 的有界内存缓冲（例如最近 50 条）提升到窗口级会话事件钩子中（而非随 Inspector 分页卸载丢失），或在 `DT-03e` 编辑器可写阶段随共编护栏统一落地；`DT-02c` 删除原 `EditingPanel` 调试残留。
- **影响的工作包**：`DT-02c`、`DT-03e`
- **是否阻塞首批开发**：不阻塞 `DT-01`/`DT-02a`；**阻塞 `DT-02c` 按原方案实施**
- **是否需要 Core 协调**：否（当前只读 `WriteLeases` 已有；持久 edit 历史非必需）
- **验证方式**：组件测试确认切换 Inspector 分页后已观察到的编辑冲突不丢失；确认“文件”页不存在未确认的 `releaseWriteLease` 按钮与无样式 `.pd-*` 类名。
- **发现归属**：Gemini Neon 独立发现。

---

### `DT-NEON-F03` — 40px 独立 Cognitive Overview 摘要行与既有 `ThreadIntro`/`ThreadProgress`/`Focus Pulse` 高度重叠且遗漏 IDE 窄 Agent 面板

- **唯一 ID**：`DT-NEON-F03`
- **标题**：在会话标题下新增 40px 常驻 6 段监控条造成 ~236px 顶部 Chrome 堆叠，且未设计 IDE 右侧窄 Agent 面板（`variant="panel"`）的布局与响应式方案
- **严重程度**：**P2**
- **分类**：产品体验与交互设计缺陷
- **具体文档位置**：
  - `docs/desktop-2.0/COGNITIVE_WORKSPACE_DESIGN.md:56, 69-86, 99`
  - `docs/desktop-2.0/DESKTOP_EXECUTION_ROADMAP.md:111, 200`
- **代码路径及符号**：
  - Desktop：`frontend/src/components/thread/ThreadWorkspace.tsx:209-235`（顶部已有 `ThreadIntro` + `notice` + `runningElsewhere` + `ThreadProgress`）；`frontend/src/components/thread/ThreadIntro.tsx:26-48`（已含 `PhaseMark` + `statusLabel` + `resolution` + `statusDetail` + `provider` + `model` + `RuntimeIdentity`）；`frontend/src/components/thread/ThreadProgress.tsx:18-47`（运行/待批时已展示 Plan + 当前动作 + 状态 + 子 Agent 数）；`frontend/src/components/app-shell/PageBar.tsx:75`（36px 顶栏）
  - IDE 右侧面板：`frontend/src/app/AgentPanel.tsx:136-162` & `frontend/src/app/ConversationView.tsx:26, 58, 160`（IDE 右侧常驻 Agent 面板直接复用 `<ConversationView variant="panel">` → `<ThreadWorkspace>`）
  - Hub 流约束：`app_hub.go:48-102`（一窗仅一条 `hub:event` 流，切换会替换前一条；而 `GetHubView` 为只读点查）
- **当前事实**：
  1. 在 `DT-DR-01`（上下文 62% 错误）和 `DT-DR-02`（花费 $0.14 不存在）被剔除后，原 40px 摘要行的 6 段中：第 1 段“状态”与 `ThreadIntro`/`ThreadProgress`/Tab/侧栏四重重复，第 3 段“需要你”与 Focus Pulse/侧栏/ApprovalCard 三重重复；真正增量的仅是“正在执行的工具名”、“必需检查进度（如 2/3）”和“累计请求/Token”。
  2. 为这 2～3 项轻量事实强塞一条常驻 40px 横条，会使 Agents 会话顶部叠加 `Titlebar(40) + PageBar(36) + ThreadIntro(~64) + Overview(40) + ThreadProgress(~56) = ~236px` 的控制与监控区，滑向 `AGENTS.md:22` 反对的“dashboard-first”观感。
  3. **`AgentPanel` 盲区**：IDE 右侧常驻 Agent 面板（宽度约 300–400px，哪怕在 1440px 大屏窗口里）复用了同一个 `ThreadWorkspace`。原设计只定义了“560px 窗口宽度以下折叠”，用视口宽度断点无法拯救 1440px 窗口里的 340px Agent 面板，导致 6 段监控条在 IDE 右栏严重拥挤或截断失效。
  4. **Hub 流隐性竞争风险**：原设计要求 Overview 显示 `HubView` 的当前工具与花费，若实现者为了实时刷新而在对话页启动 `StartHubEvents`，会顶掉时间线/其他视图的唯一窗口级 Hub 流（`app_hub.go:94-102` `setHubStream` 会关闭前一个流！）。Overview 必须只消费既有的全局 `runtime:event`（`tool.start`/`tool.end`/`budget.spend`）并仅按需点查 `GetHubView`（不抢占 `StartHubEvents`）。
- **风险或影响**：界面信息密度失衡、IDE 伴随编程体验变差、且可能因误用 `StartHubEvents` 破坏时间线 Hub 订阅。
- **推荐修订**：采用 **状态自适应统一认知条（Unified Adaptive Status Strip）** 替代独立 40px 监控条（详见 [PRODUCT_DESIGN_RECOMMENDATIONS.md](PRODUCT_DESIGN_RECOMMENDATIONS.md) §1）：
  - **空闲/已完成且无待办**：零额外高度，仅在 `ThreadIntro` 既有 meta 行末尾附加轻量可点击芯片（如 `检查 2/3`、`18.2k tok`，有则显、无则隐），点击直达 Inspector 对应分页。
  - **运行中**：升级既有 `ThreadProgress`（合并而非叠加），单行展示“当前步骤/当前工具 + 子 Agent 数 + 检查摘要”，点击展开或打开 Inspector 任务页概览卡。
  - **等待审批/失败/中断/恢复**：以带明确行动按钮的统一状态提示条呈现阻塞原文与一键处理入口。
  - **IDE 窄面板（`variant="panel"` 或 CSS `@container (max-width: 480px)`）**：折叠为单行紧凑芯片（状态 + 当前工具/阻塞 + 一键在 Agents 中打开详情），零额外 40px 横条。
  - **数据订阅规则**：明确禁止对话页 Overview 调用 `StartHubEvents`，实时工具态消费既有 `runtime:event`，打开/回合结束时按需只读 `GetHubView`。
- **影响的工作包**：`DT-02a`
- **是否阻塞首批开发**：**阻塞 `DT-02a` 按现稿实施**（需先采纳精简交互稿再写代码）
- **是否需要 Core 协调**：否
- **验证方式**：在 1440/1024/560 视口及 1440 窗口下的 320px IDE `AgentPanel` 中验证无溢出、无双条叠加、且 `StartHubEvents` 调用次数在对话页保持为 0。
- **发现归属**：Gemini Neon 独立发现。

---

### `DT-NEON-F04` — `HOST_MIGRATION_DEPENDENCY_MATRIX.md` 存在 `ResolveThread` 阶段误配（P1C 无法清零三处 `desktop-user`）及 §3 四项“冲突”定性失准

- **唯一 ID**：`DT-NEON-F04`
- **标题**：`DT-04c` 要求删除全部三处 `"desktop-user"`，但 `ResolveThread` 属于 HP-P3 而非 HP-P1C；且 §3 把契约缺口与历史近似映射混称为“两份 Core 文档冲突”
- **严重程度**：**P2**
- **分类**：跨仓库契约映射错误 / 文档内部自相矛盾
- **具体文档位置**：
  - `docs/desktop-2.0/host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md:28-39, 58`
  - 内部矛盾参照：`docs/desktop-2.0/COGNITIVE_WORKSPACE_DESIGN.md:46`
- **代码路径及符号**：
  - Desktop：`app.go:321`（`ApproveWorkflowGate`）、`app.go:346`（`ResolveThread`）、`app.go:366`（`AcceptCheck`）；`docs/desktop-2.0/host-integration/ADAPTER_MIGRATION.md:28`（`M-11` 列出此三处）
  - Core 覆盖矩阵与范围：`wt/core-host-desktop-baseline-design/docs/reports/host-desktop-baseline-20261201/DESKTOP_CONTRACT_COVERAGE_MATRIX.md:31-32, 37`（`workflow_approval` 和 `check_result` 归 `HP-P1C`，`task_edit` / `ResolveThread` 归 **`HP-P3`**）；`wt/core-host-contract-v1/docs/reports/host-contract-v1-20261201/DESKTOP_INTEGRATION_HANDOFF.md:29, 33, 43`；`wt/core-host-contract-v1/docs/reports/host-contract-p1c-20261201/HP_P1C_IMPLEMENTATION_SCOPE.md:19-20, 38-42, 52`
- **当前事实**：
  1. **`M-11` 阶段错误**：`HOST_MIGRATION_DEPENDENCY_MATRIX.md:58` 写 `DT-04c`（HP-P1C 组）将“删除三处 `'desktop-user'`（M-11）”，但 HP-P1C `C3` 只包含 `workflow.approveGate` 和 `checks.acceptResult`，**不包含 `ResolveThread`**（`ResolveThread` 在 `HB-S04` 与 `DESKTOP_CONTRACT_COVERAGE_MATRIX.md:37` 均归 **HP-P3 `task_edit`**，连 Opus 自己在 `COGNITIVE_WORKSPACE_DESIGN.md:46` 都写的是“HP-P3 `task_edit` 的服务端派生 actor”！）。因此 `DT-04c` 只能删除 2 处，第 3 处 `ResolveThread` 必须归属 `DT-05b`（HP-P3）。
  2. **§3 四项“Core 文档冲突”定性失准**（详见主报告 §4）：
     - `AcceptCheck` / `GetSessionChecks`：**历史 handoff 错误近似映射 + 已在 HP-P1C C3 设计闭合的契约缺口**（Core 独审已明确纠正 `DESKTOP_INTEGRATION_HANDOFF.md:33`）。
     - `StartAgent` / `ContinueAgent`：**历史 handoff 遗漏安全约束 + HP-P1C C2/C3 部分闭合的契约缺口**（核心 limits/denylist/delegation/tool-policy 归 P1C，`Debug` 归 P4，`attachments` 归 P3）。
     - `CancelSubtree`：**不是文档冲突**（handoff `:29` 本就写明 subtree cancel not in v1）；实质是 v1.0 缺陷 `HP1-F03`（空 `runId` 退化）+ idle-parent subtree 缺口，已在 HP-P1C C1 以 `execution.stopRun` + `execution.stopSubtree` 闭合设计。
     - `ApproveWorkflowGate`：**完全不是文档冲突**（handoff `:43` 与 Supplement 均写明 not in v1 / GAP）；是单纯的契约缺口，已在 HP-P1C C3 以 `workflow.summary` + `workflow.approveGate` 闭合设计。
- **风险或影响**：误把 Core 已在 HP-P1C 明确解决的缺口继续当作“等待 Core 消除文档冲突的阻塞项”，并在 `DT-04c` 设下不可能完成的“删除全部三处 `desktop-user`”停止条件。
- **推荐修订**：更正 `HOST_MIGRATION_DEPENDENCY_MATRIX.md` §3 为“历史 Handoff 映射纠偏与 HP-P1C 闭合状态表”（关联 `HP1-F03`、`C1`/`C2`/`C3` 及剩余 P4 `Debug` 边界）；将 `DT-04c` 改为“删除 2 处 `desktop-user`（`ApproveWorkflowGate`、`AcceptCheck`），`ResolveThread` 随 `DT-05b`（HP-P3）清理”。
- **影响的工作包**：`DT-04.0`、`DT-04c`、`DT-05b`
- **是否阻塞首批开发**：不阻塞 `DT-01`/`DT-02`/`DT-03`；**阻塞 `DT-04c` 验收条件定义**
- **是否需要 Core 协调**：否（Core 范围已由 HP-P1C 授权文件明确）
- **验证方式**：对照 `HP_P1C_IMPLEMENTATION_SCOPE.md` 逐项核对 `DT-04c` 与 `DT-05b` 停止条件，无跨阶段承诺。
- **发现归属**：Gemini Neon 独立发现。

---

### `DT-NEON-F05` — 遗漏 `GetContextGraph` 已有 `experience` 记忆节点，且对 `session-phase.ts` 满足 HP-08 的表述自相矛盾

- **唯一 ID**：`DT-NEON-F05`
- **标题**：`COGNITIVE_WORKSPACE_DESIGN.md` 误判 Core 尚无任何记忆引用投影，并错误宣称 `session-phase.ts` 已遵循 HP-08 未知状态不归入完成/空闲
- **严重程度**：**P2**
- **分类**：源码事实失察 / 文档内部自相矛盾
- **具体文档位置**：
  - `docs/desktop-2.0/COGNITIVE_WORKSPACE_DESIGN.md:32, 43, 59, 79, 94`
  - 内部矛盾参照：`docs/desktop-2.0/host-integration/ADAPTER_MIGRATION.md:51`（`HB-UNK-01`）
- **代码路径及符号**：
  - Core (`d0e631d` & `6180347`)：`LumenCortex-Core/runtime/context_graph.go:220-250, 371-375`（当 `cognitionReadAllowed(ctx)` 为真时，`GetContextGraph` 已调用 `e.store.ExperienceContext(ctx, reader)`，向 `Nodes` 写入 `Kind: "experience"`、`SourceRef: "cognition:<id>@<ver>"`、`Status: x.State`、`Validation: x.Confidence`、`Freshness: "requires_condition_check"`，并向 `Attention` 写入 `experience_counterexample` / `experience_condition_check`）
  - Desktop：`frontend/src/lib/session-phase.ts:36-38, 44-58, 79`（`phaseFolder("unknown")` 落入 `default: return "completed"`；`PHASE_GLYPH.unknown` 使用 `{ icon: "idle", tone: "is-idle" }`；`reviewReady(readyForReview, "unknown")` 返回 `true` 而非 `false`）
  - Core 批准记录：`wt/core-host-contract-v1/docs/reports/host-contract-p1c-20261201/DESIGN_DECISION_REGISTER.accepted.json`（`HB-S05` 已获 Owner 批准 `ACCEPTED`，允许将 `HB-UNK-01` 从 `completed` 改为独立中性“未知/待核验”分类）
- **当前事实**：
  1. Core 的 `GetContextGraph` 在 `6180347` 和 RC3 `d0e631d` 中**已经包含**长期认知经验（`experience`）引用节点与反例告警；Desktop 的 `DT-02b` 挂载 `GetContextGraph` 时本来就能、也应当正确分类展示 `experience` 来源（标明条件校验与反例警示），而不是等到遥远的 `CORE-REQ-16` 才认识记忆节点——只是需要 Core 在 `CORE-REQ-16b` 中将其稳定化为 Host Contract DTO 并补充授权范围元数据。
  2. `session-phase.ts` 目前**违反** HP-08（将未知状态归入“已结束”文件夹、使用 `idle` 图标、不阻止 `reviewReady`）。Owner 已在 `HB-S05` 批准修正这一语义，但 `COGNITIVE_WORKSPACE_DESIGN.md:94` 误以为 `session-phase.ts` 已经合规，漏掉了这处关键 UI 修正。
- **风险或影响**：① `DT-02b` 渲染 `GetContextGraph` 时未对已存在的 `experience` 节点和 `experience_counterexample` 高优注意项做专门产品化表达（退化为生硬调试文本），白白丢失 LC Cognitive Core 最大的差异化亮点；② 未知会话状态继续误归入“已结束”与“可审阅”，违反 HP-08 与 `HB-S05`。
- **推荐修订**：
  1. 在 `DT-02b` 明确支持渲染 `GetContextGraph` 既有的 `experience` 节点（以“经验记忆 · 需条件核验 / 存在反例”清晰区分于普通文件与笔记，绝不与 `Notes` 混淆），同时在 `CORE-REQ-16b` 要求 Core 将其升级为带授权范围字段的稳定 Host DTO。
  2. 将 `HB-UNK-01`（按已批准 `HB-S05` 修正 `session-phase.ts`：新增独立中性 `unknown` 文件夹/归类，`reviewReady` 排除 `unknown`，不使用 `idle` 图标）纳入 `DT-02a` 或 `DT-04a` 实施范围，并更新相关 Vitest 断言（记录测试变更表）。
- **影响的工作包**：`DT-02a`、`DT-02b`、`DT-04c`、`CORE-REQ-16`
- **是否阻塞首批开发**：不阻塞 `DT-01`；**应在 `DT-02a/b` 开工前修正设计文档**
- **是否需要 Core 协调**：`HB-UNK-01` 无需（`HB-S05` 已批准）；`experience` DTO 稳定化纳入 `CORE-REQ-16b`
- **验证方式**：Vitest 覆盖 `sessionPhase("future_status", false)` 不进入 `completed`、`reviewReady(true, "future_status") === false`；`ContextInspector` 渲染 `kind: "experience"` 节点与反例告警。
- **发现归属**：Gemini Neon 独立发现。

---

### `DT-NEON-F06` — `DT-01` 存在局部过度抽象（Panels / Settings / Timeline / Handler Map），而真正关键的 `ContributionBoundary` 与 IDE 状态栏数据源存在设计缺口

- **唯一 ID**：`DT-NEON-F06`
- **标题**：Workbench 贡献模型在 3 个低收益点位过度抽象，同时 `DT-01d` 遗漏异步错误与清理语义、`DT-01e` 状态栏的 LSP 绑定错位且光标数据未接通
- **严重程度**：**P2**
- **分类**：过度设计 / 架构与交互实现缺口
- **具体文档位置**：
  - `docs/desktop-2.0/WORKBENCH_EXTENSION_DESIGN.md:34-36, 43-55, 64-72, 84, 104-109`
- **代码路径及符号**：
  - 过度抽象证据：
    - `frontend/src/app/WorkspacePanel.tsx:31-84`（底部面板仅 `terminal` / `console` 两个异构组件，各自依赖完全不同的 props）
    - `frontend/src/components/settings/SettingsNav.tsx:15-53`（已有声明式分组表 `NAV` 与 `SETTINGS_PANES`）与 `SettingsPaneBody.tsx:18-89`（类型安全的 70 行 `switch`）
    - `frontend/src/components/timeline/timeline-copy.ts:81-174`（90 行纯函数 `switch`，含前缀包含关系如 `agent.handoff` vs `agent.handoff.failed` `:122-125`）
    - `frontend/src/app/useWorkspaceCommands.ts:312-478`（已有 `never` 穷尽检查且共享闭包上下文与多 case 穿透）
  - 真实缺口证据：
    - `frontend/src/App.tsx:156-162` & `frontend/src/app/hooks/useLSPController.ts:15-46`（`useLSPController` 绑定的是 Agents 当前选中会话 `selected`，**而非** IDE 的 Active Worktree Tether `useTether`！）
    - `frontend/src/components/ide/code/CodeView.tsx:65-67, 137-161`（只提供了命令式 DOM 查询 `cursorLineIn`，从未订阅 `editor.onDidChangeCursorPosition`，也未处理多编辑器组切换/Diff 页清空）
- **当前事实**：
  1. **过度抽象**：把 10 个性质截然不同的点硬套 9 个统一字段，导致 `Panels`（2 项）、`SettingsPaneBody`（11 项异构 props）、`Timeline renderers`（纯字符串映射函数，且“前缀匹配”极易引发 `agent.handoff` 误吃 `agent.handoff.failed` 的优先级 bug）以及 `useWorkspaceCommands` 的执行器对象化（每次执行重建 50 键对象或引入复杂上下文传递）在**尚无任何 HP-21 外部消费者**的情况下平添维护成本、削弱 TypeScript 类型收窄。
  2. **`DT-01d` `ContributionBoundary` 隔离不完整**：React ErrorBoundary 无法捕获异步 Promise 拒绝、事件回调异常和 Wails 订阅报错；也未规定错误态在切换 `sessionId`/`tabId`/模式时自动重置、或崩溃卸载时保证 `CodeView` 释放 Monaco 模型引用与解除 `onRuntimeEvent` 订阅。
  3. **`DT-01e` 状态栏数据源错位与虚标**：① LSP 状态直接取 `useLSPController` 会把 Agents 当前会话的 LSP 状态显示在钉住于另一工作树的 IDE 状态栏里，违背 Active Worktree Tether 一致性；② “只读标记”已在 `FileEditor` 页头（`editors.tsx:71`）展示；③ “光标位置来自 Monaco 的只读模型”目前在 `CodeView.tsx` 中根本未订阅接通，且若不经 rAF/节流或外部 Store 隔离，每次光标移动都会触发 `AppShell` 全树重渲染。
- **风险或影响**：把宝贵工程时间浪费在零收益内部重构（`DT-01c`/`DT-01f`）上，而在真正影响稳定性（`DT-01d`）和 IDE 正确性（`DT-01e`）的地方留下运行时 bug。
- **推荐修订**：
  1. **收敛 DT-01 范围**：
     - **保留并简化**：`DT-01a` 仅合并 `command-titles.ts` 的 `commandTitle` + `commandCategory` 为单一静态元数据表 `COMMAND_META: Record<CommandId, CommandMeta>`，保留 `useWorkspaceCommands.ts` 既有的 `never` 穷尽 `switch`（待 HP-21 落地外部命令时再加外部命令路由器即可）；`DT-01b` 做完整 `native-menu.json`（含 `DT-DR-04` 修正）；`DT-01d` 补齐 `resetKeys`（跟随 `tabId`/`sessionId`/`mode`）、异步错误展示约定与资源释放测试。
     - **取消/推迟**：取消 `DT-01f`（Timeline 注册表）与 `DT-01c` 中的 Panels/SettingsPaneBody 强制组件表化（`SettingsNav.tsx` 已有声明表，无需强拆 `SettingsPaneBody` 的类型安全 props）；留待 `DT-06`（HP-21 定义真实外部扩展点后）按需对接，不再预先建设空架子（契合 Core `PLUGIN_PLATFORM_EVOLUTION.md:65`：“没有具体消费者的贡献点登记 reserved，不生成空运行系统”）。
  2. **修正 `DT-01e` 状态栏**：状态栏的 LSP 项必须对齐 IDE 当前 Tether 检出（`endpoint.sessionId`，而非 Agents 的 `selectedSessionId`）；光标位置经局部 `useSyncExternalStore` 微型 store + `onDidChangeCursorPosition` 订阅供状态栏单组件订阅（避免触发 `AppShell` 重渲染），并在非文件编辑器时隐藏。
- **影响的工作包**：`DT-01a`、`DT-01c`、`DT-01d`、`DT-01e`、`DT-01f`、`DT-06`
- **是否阻塞首批开发**：**简化方案可直接指导首批 `DT-01a/b/d` 实施**，省去无效重构
- **是否需要 Core 协调**：否
- **验证方式**：`DT-01d` 单测验证切会话自动重置错误边界且崩溃组件卸载时清理订阅；`DT-01e` 验证 IDE 钉住 Worktree A 时状态栏 LSP 查询指向 Worktree A 而非 Agents 的 Session B，且移动光标不引起 `AppShell` 重渲染。
- **发现归属**：Gemini Neon 独立发现。

---

### `DT-NEON-F07` — 测试与验收治理存在过度微切片仪式感，且错误引用仅适用于 Core 的 `lc-testing` 规范

- **唯一 ID**：`DT-NEON-F07`
- **标题**：按 10+ 微切片逐片执行 Playwright 双主题视觉截图、Host 基线与独立审核将重演多日抖动循环，且引用的 `lc-testing` 明确声明不适用于 Desktop
- **严重程度**：**P2**
- **分类**：测试与验收治理缺陷 / 研发成本过高
- **具体文档位置**：
  - `docs/desktop-2.0/DESKTOP_EXECUTION_ROADMAP.md:142-173`
  - `docs/desktop-2.0/WORKBENCH_EXTENSION_DESIGN.md:102-111`
  - `docs/desktop-2.0/COGNITIVE_WORKSPACE_DESIGN.md:113`
  - `docs/desktop-2.0/host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md:62`
- **代码路径及符号**：
  - Core Skill：`wt/cognitive-evolution/.agents/skills/lc-testing/SKILL.md:3`（原文：*"Not for Desktop, and never authorizes paid model requests or benchmarks."*）
  - Desktop 历史证据：`docs/desktop-2.0/REVIEW_LEDGER.md`（已有 25+ 个 `review/desktop-2.0-*` 审核分支，且 `M1-L10`/`M2-L04`/`M2-L12` 均因重型打包探针与动态环境导致多轮追踪）；`frontend/src/components/inspector/ContextEvidencePanel.tsx:29`（直接渲染 `new Date(graph.capturedAt).toLocaleTimeString()`，动态时间若进截图必导致像素漂移）
- **当前事实**：
  1. 路线图把 DT-01～DT-03 拆成 13 个微切片，且 §9 规定**每片**都跑 Go build/vet + `with-local-core.sh` Go 测试 + `TestHostBaseline*` + 受影响 Playwright 与双主题截图 + **每片一次独立审核**。例如纯前端重构 `DT-01a` 或 `DT-01d` 并未改动任何 Go 代码，强制跑 Go + `with-local-core.sh` + 双主题截图 + 独立审核纯属仪式浪费。
  2. `COGNITIVE_WORKSPACE_DESIGN.md:113` 要求 `DT-02a`～`DT-02d` 每片都跑 `2 主题 × 3 宽度 = 6 张` Playwright 截图 + 打包应用截图，却未规定冻结动态时间/相对时间/实时耗时字段，极易重演“花两三天追微小截图差异”。
  3. 路线图反复写“按 `lc-testing` 定向回归”，但 `lc-testing` 是 Core Go 专用 Skill，Desktop 至今缺少自己的风险分层测试矩阵（D-L0～D-L4）。
- **风险或影响**：拉长每个工作包的交付周期 2～4 倍，持续制造几十个一次性审核工作树，消磨团队与 Owner 的验收精力。
- **推荐修订**：在 `DESKTOP_EXECUTION_ROADMAP.md` §9 建立 **Desktop 风险驱动测试矩阵（D-L0～D-L4）** 并合并审核粒度（详见主报告 §5）：
  - **D-L1（纯 TS 内部重构/纯逻辑）**：`tsc --noEmit` + 定向 Vitest；**免跑 Go、免跑 Playwright 截图、免单独发起独立审核**。
  - **D-L2（新 UI 组件/样式/交互）**：`tsc` + 定向 Vitest + 定向 Playwright 行为断言（动态时间/随机数须在夹具中固定）；**仅在布局结构变化的里程碑截 1 组代表性截图**（双主题 × 关键断点，不逐微切片重复刷图）。
  - **D-L3（Go 绑定/Host Adapter/权限/生命周期/资源回收）**：真实 Core Go fixtures（`TestHostBaseline*` + `-race` + 负例红绿）+ 定向 `ui-probe`。
  - **独立审核粒度**：按**工作包**（`DT-01`、`DT-02`、`DT-03`、`DT-04a/b`、`DT-04c`）聚合审核，而非每个微切片单开审核分支与工作树；严格继承既有 PASS 证据，不重复跑未受影响的旧模块。
- **影响的工作包**：`DT-00`（治理规则）、`DT-01`～`DT-08` 全程
- **是否阻塞首批开发**：建议在首批开发启动时同步生效（降低交付阻力）
- **是否需要 Core 协调**：否
- **验证方式**：首轮按合并工作包执行审核，对比审核分支数与单次门禁耗时显著下降且高风险不变量零降级。
- **发现归属**：Gemini Neon 独立发现。

---

### `DT-NEON-F08` — `ContextEvidencePanel.tsx` 违背 DT-02 自身状态矩阵规范，不可直接“原样挂载”

- **唯一 ID**：`DT-NEON-F08`
- **标题**：`ContextEvidencePanel` 刷新时清空旧数据、暴露原始 Go 错误、无过期提示且沿用内部调试样式，违反 `COGNITIVE_WORKSPACE_DESIGN.md` §6
- **严重程度**：**P3**
- **分类**：局部实现缺口 / 视觉与状态一致性缺陷
- **具体文档位置**：
  - `docs/desktop-2.0/COGNITIVE_WORKSPACE_DESIGN.md:57, 93-98, 108`
- **代码路径及符号**：
  - Desktop：`frontend/src/components/inspector/ContextEvidencePanel.tsx:15, 22-40`（`:15` `setGraph(undefined)` 刷新清屏；`:26` 原始错误串直出；`:29` 无实时事件比对，无过期提示；`:32-40` 直接输出内部枚举 `record_checked` / `requires_condition_check` 与 `ri-evidence` 调试样式）
  - Core：`LumenCortex-Core/runtime/context_graph.go:265-267`（并发变更返回 `"context changed during projection; refresh"`）
- **当前事实**：`DT-02b` 计划把现有 `ContextEvidencePanel` 直接挂入 Inspector“上下文”页，但该组件是早期内部 Harness 视图原型，不满足 `COGNITIVE_WORKSPACE_DESIGN.md` §6 定义的加载保留旧值、过期提示、能力缺失降级、国际化文案与 Lumen Glass 视觉规范。
- **风险或影响**：用户刷新时界面闪烁清屏、读到未本地化的内部常量字符串、且运行中会话不会提示快照已过期。
- **推荐修订**：在 `DT-02b` 将 `ContextEvidencePanel` 升级为产品级 `ContextInspector`：保留上一次 `graph` 直到新结果到达（仅首次无数据时显骨架）、监听 `runtime:event` 计算 `stale` 提示、将 `context changed during projection` 自动或一键刷新、将 `validation`/`freshness`/`reason` 枚举集中映射到 `AppCopy` 双语词表并按 `InspectorSection`/`InspectorRow` Lumen Glass 样式呈现。
- **影响的工作包**：`DT-02b`
- **是否阻塞首批开发**：不阻塞 `DT-01`；作为 `DT-02b` 的具体实施验收项即可
- **是否需要 Core 协调**：否
- **验证方式**：Vitest 覆盖刷新保旧值、运行中事件触发过期提示、无能力返回“不支持”、未知枚举原样中性展示。
- **发现归属**：Gemini Neon 独立发现。

---

### `DT-NEON-F09` — `DT-06` 插件平台接缝缺少生命周期过渡态（draining/degraded）、声明式视图数据协议与布局垃圾回收约束

- **唯一 ID**：`DT-NEON-F09`
- **标题**：`WORKBENCH_EXTENSION_DESIGN.md` §5–§6 对外部插件贡献只考虑“存在/消失”二态，缺少对 `degraded`/`disabling` 过渡态、数据分页/取消与持久化布局清理的设计
- **严重程度**：**P3**
- **分类**：插件架构长期扩展性缺陷
- **具体文档位置**：
  - `docs/desktop-2.0/WORKBENCH_EXTENSION_DESIGN.md:78-85, 96-98`
- **代码路径及符号**：
  - Core 规范参照：`wt/core-host-contract-v1/docs/reports/host-platform-20261201/PLUGIN_PLATFORM_EVOLUTION.md:71-75`（状态机 `installed_disabled → enabling → active/degraded → disabling → disabled → removing → removed`，含 `instance generation`、partial active 与 draining）；`frontend/src/lib/plugins.ts:21-36`（Desktop 已有 `registered/running/disabled/stopped/failed` 五态）
- **当前事实**：
  1. §5 把外部插件贡献简化为“快照到达整体重算、消失即注销”，未对齐 Core 插件生命周期中的 `enabling`、`degraded`（如后台可用但部分权限/MCP 失败）、`disabling`（draining 期间禁用新触发但保留在途状态反馈）。
  2. §6 列出 5 种可信渲染器（列表/表格/树/Markdown/表单），但未说明交互式数据契约边界（加载中/分页游标/刷新取消/错误码归因/有界条数上限），否则第一个真实集成插件（如 GitHub PR 列表）就会发现纯静态声明渲染不够用而被迫退回特化硬编码。
  3. §5 写“不认识的贡献 ID 在布局持久化中原样保留一个版本周期”，但现有 `lcx-workbench:v2` 没有版本周期计数或归档时间戳，实际无法实现“保留一个周期后清理”。
- **风险或影响**：到 `DT-06`（HP-P4）落地时会出现 Desktop 与 Core 生命周期脱节、声明式渲染器撑不住真实分页列表、以及卸载插件后陈旧 Tab 占位无限堆积。
- **推荐修订**：不提前发明与 HP-21 竞争的协议，但在 `WORKBENCH_EXTENSION_DESIGN.md` §6 补清 Desktop 侧宿主契约预期：① 外部贡献项携带 `state: active | degraded | disabling | unavailable` 与 `generation`（仅 `active` 可触发新 action，`disabling` 显式只读+提示）；② 声明式视图宿主统一提供标准有界数据外壳（cursor 分页、AbortSignal 取消、刷新、最大条数上限、稳定错误码展示）；③ 未知/卸载贡献的持久化占位在用户主动关闭 Tab 或按 `removed` 终态通知时清理，而非依赖虚构的“一个版本周期”。
- **影响的工作包**：`DT-06`（远期）、`WORKBENCH_EXTENSION_DESIGN.md` §6
- **是否阻塞首批开发**：否（P3，不阻塞 DT-01～DT-04）
- **是否需要 Core 协调**：在 HP-P4 定义 HP-21 schema 时同步对齐
- **验证方式**：HP-21 冻结评审时核对五项状态与有界数据外壳对齐。
- **发现归属**：Gemini Neon 独立发现。

---

### `DT-NEON-F10` — `CORE_REQUIREMENTS_REGISTER.md` 存在需求打包过粗及两处隐性 Desktop ↔ Core 运行态耦合未登记

- **唯一 ID**：`DT-NEON-F10`
- **标题**：`CORE-REQ-16` 混装三类无关契约；`agent-pause-points.ts` 硬编码 Core 内部调试常量；`useExecutionEnabled` 进程级永固缓存不兼容 Daemon 重连/切换
- **严重程度**：**P3**
- **分类**：隐性 Core 耦合 / 需求管理粒度问题
- **具体文档位置**：
  - `docs/desktop-2.0/CORE_REQUIREMENTS_REGISTER.md:37`
  - `docs/desktop-2.0/host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md:59-61`
- **代码路径及符号**：
  - `frontend/src/lib/agent-pause-points.ts:15-33`（手写拷贝 Core `internal/agent/debug_control.go` 的 10 个 `ValidDebugEvent` 名称与 `MAX_PAUSE_POINTS = 64`，无跨仓库契约测试守护）
  - `frontend/src/lib/execution-capability.ts:10-40`（`answer` 与 `pending` 模块级永固缓存：`evalConfig()` 进程生命周期只读一次，切项目或 Daemon 能力变化/重连后永远不更新）
  - `docs/desktop-2.0/CORE_REQUIREMENTS_REGISTER.md:37`（将 Token 窗口分段、记忆引用、证据验证、完成门禁、恢复判断全部塞入单一 `CORE-REQ-16`）
- **当前事实**：
  1. `CORE-REQ-16` 颗粒度过粗：实际上“Session Token 窗口投影（`16a`）”、“ContextGraph/Experience 稳定投影（`16b`）”与“交付验证/恢复可判定性（`16c`）”在 Core 内部分属 `internal/window`、`runtime/context_graph.go` 和 `runtime/verification.go` 三个不同子系统，打包成一条需求会导致验收和排期互相绑架；同时缺少 DR-03 暴露的 **`CORE-REQ-18`（原子双侧 Git Diff 内容读取）**。
  2. `lib/agent-pause-points.ts` 直接镜像 Core 内部常量（10 个事件名 + 64 上限），属于未记入 `ADAPTER_MIGRATION.md` 的隐性前端 ↔ Core 内部耦合。
  3. `lib/execution-capability.ts` 将 `evalConfig()` 视为进程常量只读一次；在 Embedded 下因依赖环境变量 `LCX_EVAL_ENABLED=1` 暂时成立，但迁入 Host Contract 能力发现（`DT-04`/`DT-05`）和 Daemon 重连/工作区切换后，能力快照是**按连接/按工作区动态协商**的，永固缓存会导致 Notebook 视图状态失真。
- **风险或影响**：Core 需求难以分片交付；`DT-05` Daemon 重连或工作区切换后能力门控出现陈旧误判；Core 增改调试边界事件名时前端无编译/测试告警。
- **推荐修订**：
  1. 在 `CORE_REQUIREMENTS_REGISTER.md` 中将 `CORE-REQ-16` 拆分为 `16a` / `16b` / `16c`，并新增 **`CORE-REQ-18`（原子双侧 Git Diff 文件内容读取）**。
  2. 在 `ADAPTER_MIGRATION.md` 补录两处前端隐性耦合：`agent-pause-points.ts` 的调试边界枚举（HP-P4 改为消费能力/目录或加 Go/TS 契约守护测试），以及 `execution-capability.ts`（在 `DT-04`/`DT-05` 替换为跟随 Host handshake/workspace 刷新的能力快照订阅，移除进程级永固缓存）。
- **影响的工作包**：`CORE_REQUIREMENTS_REGISTER.md`、`DT-02`、`DT-03a`、`DT-04`/`DT-05`
- **是否阻塞首批开发**：否（P3，可与实施并行修订文档与台账）
- **是否需要 Core 协调**：`CORE-REQ-16a/b/c` 与 `CORE-REQ-18` 需正式向 Core 登记
- **验证方式**：文档核对确认拆分清晰；`DT-05a` 增加 Daemon 重连后能力变化刷新测试。
- **发现归属**：Gemini Neon 独立发现。

---

## 第三部分：单独登记的产品与交互建议（非阻塞缺陷）

下列建议属于**产品体验增强与架构演进建议**，不计入 P0–P3 缺陷等级，详细方案与权衡见 [PRODUCT_DESIGN_RECOMMENDATIONS.md](PRODUCT_DESIGN_RECOMMENDATIONS.md)：

| 编号 | 领域 | 建议摘要 | 推荐优先级 |
|---|---|---|---|
| `REC-01` | Cognitive Workspace | 引入**状态自适应统一认知条**（合并 `ThreadIntro`/`ThreadProgress`，彻底消除 40px 独立监控栏），并为 IDE 窄 `AgentPanel` 提供 `@container` 单行微芯片 | 高（随 `DT-02a` 采纳） |
| `REC-02` | Cognitive Workspace | 突出 LC 独有差异化：**Experience 经验反例卡片 + 证据新鲜度徽标 + 交付门禁一键定位**（直接消费 Core 既有 `GetContextGraph` 能力，而非做监控大屏） | 高（随 `DT-02b` 采纳） |
| `REC-03` | Cognitive Workspace | 明确区分 Agents 活动栏“线程与文件（项目任务引用图）”与 Inspector“上下文（本会话上下文与来源）”，同时把“工作区运行内存”收进 Inspector 底部折叠区或“运行”页，防止术语混用 | 中（随 `DT-02b/d` 采纳） |
| `REC-04` | IDE 复用 | 短期在 `ReviewDiffViewer` 中加入 **Shiki 语法高亮 + 词级行内差异（word-level diff）+ Hunk 折叠**，让 Agents 变更审阅体验逼近 Devin/GitHub，同时保持 Agents 零 Monaco | 高（随 `DT-03b` 采纳） |
| `REC-05` | Plugin Platform | 分三阶段演进（P4a 可信声明式只读投影 + 参数化 Host Action → P4b 结构化表单与受控 Composer 附着 → 远期经安全验收的隔离渲染），并引入 Paseo 式单插件双端身份对齐与 Orca 式 `generation` 防抖 | 中（随 `DT-06` / HP-P4 规划） |
| `REC-06` | IDE 体验 | 在 `DT-03e` 可写编辑器就绪前，先补齐 **`⌘L` 选区引用到 Agent（`RC-NEW-06` / `LC-D12`）**——因为只读 Monaco 编辑器已支持文本选择，`⌘L` 携带文件路径 + 行范围 + `WorkspaceFile.Revision` 零 Core 写依赖即可大幅提升人机协作效率！ | 高（可提前至 `DT-03` 早期） |
