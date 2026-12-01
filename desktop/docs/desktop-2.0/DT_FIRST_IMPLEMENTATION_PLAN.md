# Desktop DT Roadmap — 首批双轨实施计划（Track A + Track B）

> 状态：**READY_FOR_IMPLEMENTATION_AUTHORIZATION**（2026-12-01；尚未修改任何生产代码，待 Owner / 总体规划者授权实施后按本计划启动）。  
> 开发基线：`feat/desktop-2.0-host-baseline` @ `5721539c755472fe6af64b59bb743c345a40cc4e`（经 `scripts/with-local-core.sh` 对既有开发 Core 参照 `6180347`；`go.mod` 维持 `v0.1.4`）。  
> **核心特征**：首批 Track A 与 Track B 的全部切片均为 **零新增 Core 依赖**，可与 Core HP-P1C 独立验收完全并行推进；Core HP-P1C 一旦独立验收 PASS 产出干净精确 Commit SHA，`DT-04.0` 即刻在独立工作树启动。

## 1. 工作包拆分与实施顺序

### 1.1 Track A — Workbench 核心收口 + Shiki 高亮 + `⌘L` 诚实选区引用

| 顺序 | 切片 | 核心交付与设计红线 | 关闭的 Finding | 测试层级 |
|---|---|---|---|---|
| **A-1** | **`DT-01a`（精简版）** | 仅合并 `frontend/src/app/command-titles.ts` 的双 50-case `switch` 为单一元数据表 `COMMAND_META: Record<CommandId, CommandMeta>`；**严禁改写** `frontend/src/app/useWorkspaceCommands.ts` 既有带 `never` 穷尽检查的 `switch`；不新建 Panels / SettingsPaneBody / Timeline 注册表 | `DT-NEON-F06`（部分） | `D-L1` |
| **A-2** | **`DT-01b` + `DT01-F01`** | 新增完整 schema 的 `native-menu.json`（含 `id / menu / command / accelerator: string\|null / labels: { "zh-CN", "en" } / separatorBefore?`），由 `menu.go`（`//go:embed`）与 `frontend/src/lib/native-menu.ts` 共同消费；重写 `frontend/src/lib/native-menu.test.ts` 分离校验**完整 12 项菜单集合**与**带快捷键 11 项子集**（不给 `reset-layout` 强加快捷键）并保留独立行为测试防止自证循环 | `DT-DR-04`、`DT01-F01` | `D-L2`（含定向 `go test`） |
| **A-3** | **`DT-01d` 局部错误隔离** | 新增 `ContributionBoundary`（包裹视图/编辑器/Inspector/面板槽位）：支持 `resetKeys`（`[mode, activeTabId, sessionId]`）自动复位、统一异步错误横幅/出口（区分 `capability_unsupported` / `permission_denied` / `runtime_error`）、可聚焦重试钮与 `role="alert"`、并补单测证明抛错卸载后释放 Monaco 模型与 `onRuntimeEvent` 订阅 | `DT-NEON-F06`（部分） | `D-L1` |
| **A-4** | **`DT-03b` Shiki 有限可行性门禁与接入** | **先跑 §4 有限可行性验证门禁（不提前宣称通过）**；仅在门禁全部达标后，新增 `frontend/src/lib/highlight.ts`（`shiki/core` + `shiki/engine/javascript` + 常用语言按需加载 + VS Code 浅/深主题），接入 `CodeBlock.tsx` 与三处 `ReviewDiffViewer.tsx`，随后删除 `frontend/src/lib/syntax.ts` 与 `frontend/src/components/code/SyntaxLine.tsx` | `DT-DR-03`（Patch/Chat 部分）、`REC-04` | `D-L2` |
| **A-5** | **`⌘L` 只读编辑器选区引用芯片** | 在 `CodeView.tsx` 导出当前选区快照（`path`、`startLine`、`endLine`、观测到的 `WorkspaceFile.Revision`、`checkoutLabel`、有界片段 `<= 8 KiB / 200 行`）；按 `⌘L` 时写入独立前端只读 **`EditorSelectionQuote`** 芯片列表（上限 8 条，显式标注“编辑器选区摘录”，带路径与行范围，提交时拼入用户消息文本）；**严禁塞入 `contextPaths`（`internal/backend/context.go:14-105` 不接受行范围/revision/工作树路径），严禁伪造 Core `Reference` 身份** | `REC-06`、`DT-D12` | `D-L2` |
| **A-6** | **`DT-01e` IDE 状态栏（衔接切片）** | 在 IDE 底部新增 24px 声明式状态栏：LSP 状态严格对齐 Active Worktree Tether `endpoint.sessionId`（修正 `useLSPController` 错绑 Agents 会话问题）；光标行列由 Monaco `onDidChangeCursorPosition` 写入独立轻量微 Store 供状态栏单独订阅（不触发 `AppShell` 重渲染）；消除与 `CodeView` 顶栏重复冗余的“只读”展示 | `DT-NEON-F06`（收尾） | `D-L2` |

### 1.2 Track B — 诚实 Cognitive Workspace

| 顺序 | 切片 | 核心交付与设计红线 | 关闭的 Finding | 测试层级 |
|---|---|---|---|---|
| **B-1** | **`HB-UNK-01` 未知状态独立分类** | 修订 `frontend/src/lib/session-phase.ts`（及对应展示标签）：当会话阶段或退出类别未知/不可解析时归入独立中性态 `unknown`（明确展示“状态未知，需刷新核实”），**彻底移出 `completed`、`idle` 与 `reviewReady` 漏斗**；补红/绿单测覆盖全部未知枚举与边界 | `DT-NEON-F05`（部分） | `D-L1` |
| **B-2** | **`DT-02a` 状态自适应统一认知条** | **严禁新增 40px 独立监控条，严禁展示 `Health` 伪造上下文 % 与虚构美元花费**；改造 `ThreadIntro.tsx`（空闲零新增行高，仅放紧凑点击芯片）与 `ThreadProgress.tsx`（运行期升级显示当前工具/子 Agent/检查摘要），阻塞或存在 `experience_counterexample` 时按需展开单行行动带；IDE 右侧窄 `AgentPanel`（`variant="panel"`）用 CSS `@container` 自适应为单行紧凑芯片；**对话页严禁调用 `StartHubEvents`**，运行期动作派生自已订阅 `runtime:event` + 按需点查 `GetHubView` | `DT-DR-01`（UI）、`DT-DR-02`、`DT-NEON-F03`、`REC-01` | `D-L2` |
| **B-3** | **`DT-02b` `ContextInspector` + `experience` / 反例 / 新鲜度** | 重构 `ContextEvidencePanel.tsx` 为 Lumen Glass 风格 `ContextInspector` 并挂入 Inspector“上下文”页（页 ID `window` 不变）；保留“运行”页中 `Health.usedBytes/hardBytes` 的“宿主运行内存”清晰标注；直接消费既有 `GetContextGraph` 专项展示 `experience` 经验节点、`experience_counterexample` 反例警示卡与证据新鲜度（`stale/current`）；修复刷新清屏（保留旧值 + 刷新态）、按错误码友好展示与上下文过期提示 | `DT-DR-01`（UI）、`DT-NEON-F05`、`DT-NEON-F08`、`REC-02` | `D-L2` |
| **B-4** | **`DT-02d` 改名 + `DT-02c` 只读租约徽标** | ① Agents 活动栏“上下文”页（ID `context` 不变）文案改名“线程与文件”；② 在 `FilesPanel.tsx` 行内增加纯只读租约持有人/TTL、文件状态与冲突徽标，**严禁挂载 `EditingPanel` 或提供未经授权的强制释放写动作**，删除废弃内部调试文件 `EditingPanel.tsx` 及 `EditingPanel.test.tsx` | `DT-NEON-F02`、`REC-03` | `D-L2` |

## 2. 并行开发分支、文件所有权矩阵与共享文件隔离规则

### 2.1 分支与工作树策略

获得实施授权后，均从 `feat/desktop-2.0-host-baseline`（`5721539`，合并或对齐本轮定稿文档后）分别拉出两条隔离工作树：
- Track A：`feat/desktop-2.0-dt-track-a`（工作树 `wt/desktop-2.0-dt-track-a`）
- Track B：`feat/desktop-2.0-dt-track-b`（工作树 `wt/desktop-2.0-dt-track-b`）

### 2.2 独占文件所有权矩阵（两条线严禁跨界修改）

| 区域 | Track A 独占文件（Track B 禁止改动） | Track B 独占文件（Track A 禁止改动） |
|---|---|---|
| **Go / 原生菜单** | `menu.go`、新增 `native-menu.json`（及 Go 嵌入测试） | — |
| **命令与键位** | `frontend/src/app/command-titles.ts`、`command-titles.test.ts`、`frontend/src/lib/native-menu.ts`、`native-menu.test.ts`、`frontend/src/workbench/commands/default-keybindings.test.ts` | — |
| **错误边界与状态栏** | 新增 `frontend/src/workbench/ContributionBoundary.tsx`（及测试）、新增 `frontend/src/components/ide/IDEStatusBar.tsx`、新增 `frontend/src/workbench/ide/editor-cursor-store.ts`、`frontend/src/app/hooks/useLSPController.ts`（含测试） | — |
| **高亮与 Diff / 编辑器 / 选区引用** | 新增 `frontend/src/lib/highlight.ts`（及测试）、删除 `frontend/src/lib/syntax.ts` 与 `frontend/src/components/code/SyntaxLine.tsx`、`frontend/src/components/thread/CodeBlock.tsx`、`frontend/src/components/review/ReviewDiffViewer.tsx`、`frontend/src/components/ide/code/CodeView.tsx`、`frontend/src/components/composer/ContextAttachments.tsx`、`frontend/src/components/composer/Composer.tsx`、新增 `frontend/src/app/hooks/useEditorSelectionQuotes.ts`、`frontend/package.json`（Shiki 依赖） | — |
| **会话阶段与认知条** | — | `frontend/src/lib/session-phase.ts`（及测试）、`frontend/src/components/thread/ThreadIntro.tsx`、`frontend/src/components/thread/ThreadProgress.tsx`、`frontend/src/components/thread/ThreadWorkspace.tsx`、`frontend/src/app/AgentPanel.tsx`、`frontend/src/components/agent-panel/AgentPanelFrame.tsx` |
| **Inspector 与租约** | — | `frontend/src/components/inspector/ContextEvidencePanel.tsx`（重构为 `ContextInspector` 及测试）、`frontend/src/components/inspector/WindowPane.tsx`、`frontend/src/components/inspector/Inspector.tsx`、`frontend/src/app/AgentsInspector.tsx`、`frontend/src/components/inspector/FilesPanel.tsx`（及测试）、删除 `frontend/src/components/inspector/EditingPanel.tsx` 与 `EditingPanel.test.tsx` |

### 2.3 共享状态与接线文件（严禁双轨并发改写，实行串行合并协议）

以下 **5 类共享文件**可能同时被 Track A 与 Track B 触及，**必须执行隔离写规则**：

| 共享文件 | Track A 改动面 | Track B 改动面 | 防冲突规则 |
|---|---|---|---|
| `frontend/src/lib/i18n/app-copy.ts` | 菜单标签同步、错误边界重试文案、`⌘L` 选区摘录芯片文案、IDE 状态栏文案 | `HB-UNK-01` 未知态文案、自适应认知条、`ContextInspector`、反例与新鲜度、“线程与文件”改名、只读租约徽标 | **按命名空间分段追加**：Track A 仅改 `workbench/editor/composer` 区块；Track B 仅改 `cognitive/inspector/sessionPhase` 区块；Track B 在 Track A Wave 1 合并后 rebase 落入 |
| `frontend/src/App.tsx` & `frontend/src/app/WorkspaceView.tsx` | 包裹顶层槽位 `ContributionBoundary`、接入 `IDEStatusBar` 与 Tether LSP、接通 `⌘L` 选区引用流 | 接入 `DT-02a` 认知数据连线与 `DT-02b` Inspector 页签文案 | **Track A 先行合并接线，Track B rebase 后再挂入认知接线**；Wave 1 纯逻辑/独立组件阶段双方均不改 `App.tsx` |
| `frontend/src/app/ConversationView.tsx` | `⌘L` 芯片展示/注入 Composer 的 prop 透传 | 自适应认知条与 `variant="panel"` 容器查询外框 | 同上：Track B 负责 `variant="panel"` `@container` 容器与认知条挂载；Track A 的 `⌘L` 优先通过 `Composer` / `useEditorSelectionQuotes` 独立 hook 注入，最小化 `ConversationView.tsx` 改动面 |
| `frontend/src/workbench/contributions/views.ts` | 视 `DT-01` 补充 `requires` 可选字段（不改已有 ID） | `DT-02d` 仅更新 `context` 视图显示名称 Key（不改 ID） | `views.ts` 仅允许一次微改，随 Track B 在 Track A 之后 rebase 提交 |
| `frontend/src/types.ts` | 避免修改共享核心类型；`EditorSelectionQuote` 放在独立模块 `useEditorSelectionQuotes.ts` | 避免修改 Core 映射类型；认知视图衍生类型放在 `components/inspector/cognitive-types.ts` | **两条线默认零修改 `types.ts`**，杜绝无谓合并冲突 |

## 3. 共同依赖与分波次合并顺序

```text
基线 feat/desktop-2.0-host-baseline (5721539)
  │
  ├─► Wave 1（可 100% 并发，零共享文件冲突）
  │     ├─ Track A: A-1 (DT-01a精简) → A-2 (DT-01b+DT01-F01) → A-3 (ContributionBoundary 独立组件) → A-4 门禁 (Shiki 实测)
  │     └─ Track B: B-1 (HB-UNK-01) → B-3 内部重构 (ContextInspector 独立组件) → B-4 只读租约纯组件
  │
  ├─► 合并点 M1：Track A Wave 1（含 A-4 Shiki 接入 + A-5 ⌘L + A-3/A-6 顶层接线）
  │     └─ 跑 Track A D-L2 验证 + Track A 工作包级独立审核（1 次） → 合入集成基线
  │
  └─► Wave 2 & 合并点 M2：Track B 基于 M1 rebase 后完成最终接线
        ├─ 完成 B-2 (DT-02a 自适应认知条 + @container) + B-3/B-4 挂入 Inspector & 改名“线程与文件”
        └─ 跑 Track B D-L2 验证 + Track B 工作包级独立审核（1 次） → 合入集成基线
```

> **并行触发说明（Core 线）**：上述 Wave 1 / Wave 2 全程不依赖 Core 改动。期间只要 Core HP-P1C 独立审核 PASS 产出干净精确 Commit SHA，即可另开隔离工作树启动 `DT-04.0` → `DT-04a`（不打断 Track A / Track B 的前端实施）。

## 4. `DT-03b` Shiki 有限可行性验证门禁（先验证，再接入，不提前宣称通过）

在删除 `frontend/src/lib/syntax.ts` 或修改 `CodeBlock.tsx` / `ReviewDiffViewer.tsx` 之前，Track A 必须先完成一次限时（半天内）的**Shiki 有限可行性验证**并记录实测数据：

| 门禁项 | 通过阈值（实测证明） | 测量方法 |
|---|---|---|
| **1. 零 Monaco / Worker 泄露（C3 硬底线）** | Agents 模式加载含代码块的会话时，`vite build` 产出的 Agents 入口与运行时加载列表中 **0 个 Monaco chunk、0 个 Web Worker、0 个 WASM 文件** | `vite build` 产物分析 + 静态依赖图检查 + 运行时网络/chunk 断言 |
| **2. 打包体积增量可控** | `shiki/core` + `shiki/engine/javascript` + 首批常用语言（按需动态 `import()`）对**首屏主 chunk 增量为 0**，高亮器公共 chunk 约 `<= 160 KB gzip`（每门语言独立按需 chunk） | `vite build` 实测 gzip 字节对比 |
| **3. 冷启动与交互延迟** | 单次常规代码块（100 行）首次异步高亮耗时 `<= 80 ms`，后续命中缓存 `<= 10 ms`；渲染前同步展示无色等宽文本，零阻塞消息流滚动 | Vitest / 浏览器实测计时 |
| **4. WKWebView 兼容性** | 在 macOS 打包应用 / WKWebView 下验证 `shiki/engine/javascript` 正则特性（含 Unicode / lookbehind）无运行时异常，浅/深主题对比度清晰 | 定向 WKWebView 探针或最小打包验证 |

**不达标时的停止与回退规则**：若任一项门禁未过（例如 WKWebView 正则引擎不兼容某语言语法或体积远超预算），立即停止全量替换并上报实测数据，由规划者决定裁剪语言集、回退降级方案或选定替代轻量高亮器，**绝不强行合入或退回 `monaco.editor.colorize`**。

### 4.1 实测结果（2026-12-01，分支 `feat/desktop-2.0-dt-implementation`）

实现：`@shikijs/core` + `@shikijs/engine-javascript/raw` + `@shikijs/langs-precompiled`（预编译语法，运行时不编译正则）+ `@shikijs/themes` 的 Light+/Dark+，均 4.6.0 精确版本；全部经动态 `import()`；超过 100 行的代码按 100 行切片并携带 `GrammarState`，切片之间让出主线程。

| 门禁 | 结果 | 证据 |
|---|---|---|
| 1 零 Monaco / Worker / WASM | **通过（Chromium 开发服务器）**：打开含 tsx/css/go 三个代码块的会话，三块均着色；资源列表中 Monaco/codingame/worker/wasm 为 0，未构造任何 `Worker`。生产构建：Shiki 各 chunk 无任何 import 指向 Monaco chunk；与基线相比没有新增或删除 Monaco 相关产物 | 浏览器 `performance.getEntriesByType("resource")` + `Worker` 构造计数；`vite build` 产物对比（基线 = 本切片前 HEAD） |
| 2 体积 | **通过**：入口 chunk 中无 Shiki 库代码（`ShikiError`/`EmulatedRegExp` 计数 0）；入口 +1.7 KB gzip 为 LC 自身的加载与视图代码。共享高亮 chunk 合计约 45.6 KB gzip（core 37.4、正则运行时 2.8、两主题 4.4、raw 引擎 1.0），每门语言独立 chunk（TS 17.1 KB gzip） | `vite build` + gzip 字节 |
| 3 延迟 | **通过（Chromium）**：100 行首次（含加载 core 与 TS 语法）79 ms；预热后 100 行 9.4 ms；缓存 0.0 ms；1000 行总 179 ms、主线程最长阻塞 50 ms；20 门语言首次使用每门 2–46 ms、最长阻塞 45 ms。**裁剪**：C++（首次使用阻塞约 590 ms）与 Ruby（约 130 ms）超出预算，不加载语法，按纯文本显示 | 浏览器内 `performance.now()` + 1 ms 间隔计时器测最长阻塞。Vitest 只验证缓存与切片正确性，不做墙钟断言（并行运行下不确定） |
| 4 WKWebView | **待验证**：预编译语法使用 RegExp `v` 标志（WebKit 17 / macOS 14 起支持）；不支持时该语言加载失败并降级为纯文本。需在打包应用中验证（DT-L4 步骤） | — |

对比度：Light+/Dark+ 中 10 个颜色在代码块表面低于 4.5:1，经 Shiki `colorReplacements` 沿原色相调整明度（`lib/highlight-colours.ts`）；`visual-tests/app.spec.ts` 对两主题全部 token 颜色按替换后结果检验。

## 5. 测试验证与独立审核纪律（遵循 Desktop D-L0～D-L4）

- **禁止微切片全量跑测**：`A-1`、`A-3`、`B-1` 仅跑 `D-L1`（`tsc --noEmit` + 定向 Vitest 红/绿用例）；`A-2` 改了 `menu.go` 仅补跑定向 `go test -run TestMenu .`，不跑无关 Go 包与全量 `TestHostBaseline*`。
- **确定性 UI 测试**：`D-L2` 定向 Playwright 只验证行为与布局几何断言（如 1440/1024/560 与 IDE 340px `AgentPanel` 无横向溢出、无 40px 重复条、`⌘L` 芯片渲染），**必须使用固定时钟与确定性夹具**，禁止因动态相对时间导致截图假失败。
- **视觉问题复现上限**：遵循 `LC-D20`，单一视觉问题最多有效复现 3 次，超限记为已知限制而非死循环。
- **工作包级独立审核**：Track A 出口（M1）与 Track B 出口（M2）各组织 **1 次**独立审核（由未参与该 Track 编码的审核者执行），覆盖本 Track 全部变更与对应 Finding 闭环证据。

## 6. 正式 Core 协同清单（转交 Core 聊天线，Desktop 不改 Core）

本双轨实施的同时，以下事项归 Core 聊天线按其节奏推进：
1. **最高优（解阻 `DT-04.0`）**：对已提交干净候选 `a407069` / `dd0dbc8` 完成独立审核并给出 PASS 精确 Commit SHA。
2. **已立项（Q4 选 A）**：`CORE-REQ-02` 宿主文件写入（CAS + WriteLease，HP-P3 `editing`）。
3. **已拆分提请（Q5 `A_SPLIT`）**：`CORE-REQ-16a`（Session Token 窗口遥测）、`CORE-REQ-16b`（ContextGraph + Experience 稳定 DTO）、`CORE-REQ-16c`（验证与恢复投影）及 **`CORE-REQ-18`**（原子双侧 Git Diff 内容对），提请纳入 HP-P3。
4. **阶段边界确认**：`ResolveThread` 归 HP-P3 `task_edit`；D4-1 `config.debug` 归 HP-P4 `agent_debug`（之前由 Desktop 按规则 2a 保护）。
