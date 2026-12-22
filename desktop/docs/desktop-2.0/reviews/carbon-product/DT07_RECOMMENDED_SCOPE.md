# LumenCortex Desktop 2.0 — DT-07 第一批产品精修唯一推荐范围

> 状态：**INDEPENDENT_RECOMMENDATION（待总体规划者 / Owner 授权实施；本轮不自动进入编码）**  
> 候选基线：`feat/desktop-2.0-dt-implementation` @ `a19cf2c`（生产代码 `063c445`）。  
> **推荐原则**：按 **“用户日常体感收益 ÷ 工程成本”** 排序，严格守住 `Desktop → Stable Host Contract → Local IPC → Go Daemon → Core` 边界；优先用最小高回报闭环把 LC Desktop 推上“每日愿意打开使用的成熟 ADE”台阶，绝不阻塞 `DT-04`（Core HP-P1C 独审通过即刻并行启动），也不做任何越权或画蛇添足的扩展。

---

## 一、唯一推荐：DT-07 第一批（Batch 1）聚焦范围

**一句话定义 DT-07 Batch 1**：**“修好阅读、修好 `⌘L` 跨工作树安全感、还给 Diff 应有的屏效、清空 10 例红灯测试噪音”** — 全部 8 项零 Core 依赖，预计总工程量约 **3–5 天**，合并后组织 **1 次工作包级独立审核**（遵循 Desktop `D-L1 / D-L2` 治理，不逐微切片全量跑测）。

| 批次顺序 | 对应编号 | 交付内容与完成标准（Definition of Done） | 成本 | 测试层级 |
|---|---|---|---|---|
| **1** | **`CP-F01` + `INN-06`** | **消除回复与 `最终结果` 双份重复渲染**：`ThreadOutcome` 与最后助手消息去重；一致时收敛为单行交付尾条（含检查状态、一键复制、跳转变更/IDE）；多轮会话绝不回放旧轮 `session.final` | **S** | `D-L1` + `D-L2` |
| **2** | **`CP-F02`** | **替换手写 `Markdown.tsx`**：引入安全无原始 HTML 的成熟 Markdown 解析器（保留 Shiki `CodeBlock`），完整支持 GFM 表格（横向可滚）、有序/嵌套列表、引用块、斜体、链接与 ≥4 反引号围栏；美化用户气泡中的 `⌘L` 摘录展示 | **M** | `D-L1` + `D-L2` |
| **3** | **`CP-F03`（核心护栏）** | **修复 `⌘L` 按会话隔离与跨 Worktree 失配警示**：`quotes` 改为按 `sessionId || newDraftKey` 独立保存；检出失配时芯片亮琥珀色标注来源/目标差异并提供一键清理或切换；`FileEditor` 顶栏增`询问 Agent ⌘L`按钮 | **S–M** | `D-L1` + `D-L2` |
| **4** | **`CP-F04`** | **修复 Agents“变更”页屏效与视觉层级**：`DeliveryChecklist` 支持一键折叠为 36px 摘要条（默认审阅 Diff 时留出 ≥ 58% 屏高）；`还原`改为 `ghost` 危险语义不再实红抢眼；工具栏移除冗余绝对路径 | **M** | `D-L2` |
| **5** | **`CP-F06` + `CP-F07`** | **消除隐蔽快捷键与文案缺陷**：收口双挂载 `Composer` 的 `⌘/` 与 `⌘⇧M` 全局监听碰撞；将线程内输入框占位从`开始另一个任务`改为明确的跟进提示文案 | **S** | `D-L1` |
| **6** | **`CP-F11`** | **补齐对话代码块与窄屏阅读基本功**：本地化 `CodeBlock` 复制按钮并加可见反馈、行号与长代码块折叠/展开（消除 420px 嵌套滚轮陷阱）；`.thread-markdown` 对齐 14px 正文字号；恢复 `≤560px` 窄窗下助手复制/记住按钮 | **S–M** | `D-L2` |
| **7** | **`CP-F10`** | **修复 10 例既有 Playwright 选择器假红**：修正 `run-debug.spec.ts:110` `settled()` 选择器（`.view-line span span[class*="mtk"]:not(.mtk1)`）并解耦图版写盘副作用；修正 `shell-s4.spec.ts:232,239` 定位 `.composer textarea`，让 Playwright 回归套件恢复全绿信号 | **S** | `D-L2`（定向 2 spec） |

> **为什么 Batch 1 必须先做这 7 组？** 它们全部命中用户每次打开 LC 都会遇到的核心日常路径（读回答、看表格/代码、用 `⌘L` 问 Agent、审变更、跑回归），零 Core 阻塞、改面可控且立竿见影地消除“半成品感”。

---

## 二、完整四分桶决策矩阵

### 桶 A — 应立即修复（即上方 **DT-07 Batch 1**，零 Core 依赖）

- `CP-F01` + `INN-06`（P1 `PRODUCT_BLOCKER`）：回复与 `ThreadOutcome` 整段双份重复渲染 → 去重 + 交付尾条
- `CP-F02`（P1 `PRODUCT_BLOCKER`）：84 行手写 `Markdown.tsx` 压扁表格/有序列表/4 反引号围栏 → 升级安全 GFM 解析
- `CP-F03` 核心（P1 `PRODUCT_BLOCKER`）：`⌘L` 摘录按会话隔离、跨 Worktree 失配警示、`FileEditor` 鼠标入口
- `CP-F04`（P1 `UX_DEFECT`）：Agents 变更页交付清单可折叠释放 Diff 高度、弱化实红`还原`、去绝对路径噪音
- `CP-F06`（P2 `UX_DEFECT`）：修复双常驻 `Composer` 全局 `⌘/` / `⌘⇧M` 快捷键冲突
- `CP-F07`（P2 `UX_DEFECT`）：修复会话跟进框误导占位文案`开始另一个任务`
- `CP-F10`（P2 `UX_DEFECT`）：修复 `run-debug.spec.ts` 9 例空行选择器与 `shell-s4` 筛选框误命中，清理假红
- `CP-F11`（P2 `UX_DEFECT`）：对话代码块行号/折叠/本地化复制、14px 正文字号对齐、恢复 560px 窄窗消息复制

### 桶 B — 可与 DT-04 并行推进（**DT-07 Batch 2**，零 Core 依赖，独立前端文件域，不碰 Go Adapter）

一旦 Core HP-P1C 独立验收 PASS 启动 `DT-04`（主要改 Go 适配层 `internal/backend/` 与 `app*.go`），以下高价值前端体验工作可完全无冲突并行推进：

- **`CP-F05` + `INN-03`（P1 `UX_DEFECT` / `INNOVATION`）**：将既有磁盘态 `bridge.lspDiagnostics` 接入 IDE Monaco `setModelMarkers` 波浪线，升级状态栏 LSP 为可点击诊断弹出层 + “让 Agent 修复诊断”一键摘录闭环
- **`CP-F08` + `INN-01`（P2 `UX_DEFECT` / `INNOVATION`）**：净化 `ContextInspector` 原始英文枚举（`needs_revision`/`record_checked`）与 160px 顶栏说明，置顶并去重`关注项`，让 `sourceRef` 可点跳 IDE，租约 `holder` 映射会话标题，主区低噪透出反例提示芯片
- **`CP-F09` + `INN-02` 其余部分（P2 `UX_DEFECT` / `INNOVATION`）**：补齐 Agents → IDE 一键`在 IDE 中打开`（`ReviewWorkspace`/`FilesPanel`/`PageBar`，闭环 `AC-S-08`）、IDE SCM 组头`全部暂存/取消暂存`、IDE Search 清空即清结果与清除钮、Untracked Diff 空态`打开文件`主钮、`DiffEditor` 支持 `⌘L`、芯片点击预览/回跳
- **`INN-04` 增强 + `ReviewDiffViewer` 词级高亮（P2）**：Diff 行号点击追加行级审阅意见 + 单行词级内联差异高亮
- **`INN-05`（P2 `INNOVATION`）**：`ThreadProgress` 子智能体数升级为轻量可点击快跳浮层（免切 Timeline 监管多 Agent）
- **`CP-F12`（P3 `POLISH`）**：消除 `ThreadProgress` 双重`执行中`、优化 1024–1180px 三栏协同防编辑器过窄、统一首页与侧栏“需要你”排序、补齐 2 处英文 ARIA 与 `FilesPanel` 错误分类横幅；同步完成既有文档债 `M2-L19`（更新 `ACCEPTANCE_MATRIX.md` 汇总）与 `M4-L17` 独审

### 桶 C — 需要 Core 后续阶段（严禁 Desktop 越权自建或伪造）

- **`CP-C01`（`CORE-REQ-02` 写入，HP-P3）**：IDE 编辑器可写、CAS 保存、WriteLease 协同编辑、文件新建/重命名/删除（`DT-03e`）
- **`CP-C02`（`CORE-REQ-18`，HP-P3）**：原子双侧 Git Diff 内容对解锁 IDE 全文件交互式 Monaco Diff（`DT-03a` Phase 2）
- **`CP-C03`（`CORE-REQ-16a/b/c`，HP-P3）**：真实单轮 Session Token 窗口分段、稳定 ContextGraph/Experience Host DTO、权威验证与恢复投影（`DT-02e`）
- **`CP-C04`（`CORE-REQ-04/05/06/13/14/15`，HP-P3/P4）**：正则/大小写/Glob 搜索、Git 分支与 Hunk 应用、未保存缓冲区 LSP 补全/代码动作、运行回复实时流式到达（`M2-L18`）、DAP 程序输出与离开 `configuring`
- **`CP-C05`（HP-P1C 独审 → `DT-04`；HP-P2 → `DT-05`）**：Stable Host Contract 迁移、D4-1 `config.debug` 边界迁移、Daemon 关窗不中断与多工作区重连

### 桶 D — 不值得实施（明确拒绝的伪需求与过度设计）

| 拒绝项 | 明确拒绝理由 |
|---|---|
| **1. Desktop 绕过 Core 自写本地文件以让 Monaco 可编辑** | 违反 Core 权限与 WriteLease/CAS 单一权威（ADR-0026 / HP-23），制造并发覆盖风险；必须等 `CORE-REQ-02` |
| **2. 从截断 `GitDiff` 伪造双侧完整文件喂给 Monaco Diff** | 已被 `DT-DR-03` 证伪；缺上下文行且大文件截断错位，必须等 `CORE-REQ-18` |
| **3. 强行加载 C++ / Ruby Shiki 语法或换回 `monaco.editor.colorize`** | C++（~590ms）/ Ruby（~130ms）阻塞主线程，Monaco 着色击穿 Agents 零 Monaco 的 C3 内存底线；维持诚实纯文本降级最合理 |
| **4. 新增第三个全局模式（如“Cognitive 模式”或“Review 模式”）或大盘监控页** | 违背“agent-first rather than dashboard-first”与双透镜精简原则，制造更多模式切换负担 |
| **5. 提前为 Panels / SettingsPaneBody / Timeline 建无消费者插件注册表** | 已被 Neon 审核与定稿明确推迟至 `DT-06`（HP-21 落地后再做），零近期用户价值 |
| **6. 手机端、远程连接、云端 Relay、跨设备同步、插件市场、Node 后端或自研编辑器/终端** | 明确超出项目不可突破边界 |
| **7. 直接更新截图基线掩盖 `run-debug.spec.ts` 失败或绕过 macOS TCC** | 违背证据诚实与安全红线；必须修真实选择器并由 Owner 在授权会话补跑人工/辅助功能验收 |

---

## 三、配套验证与 `MANUAL_UAT` 交接清单

1. **自动化验证纪律（Desktop `D-L1 / D-L2`）**：
   - Batch 1 完成后跑 `tsc --noEmit` + `vite build` + 定向 Vitest（含 `ThreadOutcome` 去重、`Markdown` 表格/有序列表/4 反引号、`useEditorSelectionQuotes` 按会话隔离与失配判定、`Composer` 快捷键隔离）+ 定向 Playwright（`run-debug.spec.ts` 全绿、`shell-s4.spec.ts` 全绿、新增/更新变更页 Diff 高度与 `⌘L` 跨检出回归断言），随后组织 **1 次工作包级独立审核**。
2. **必须由 Owner 实机闭合的 `MANUAL_UAT_REQUIRED` 最小清单（`CP-U01`–`U04`）**：
   - [ ] 在具备 macOS Accessibility 权限的终端重跑 4 个受阻打包探针：`m3-tether`、`m3-panel`、`m3-editor`、`m2-a5`（`CP-U01`）；
   - [ ] 前台实机验证打包应用焦点态渲染、12 项原生菜单栏点击、浮层毛玻璃与原生窗口截图（`CP-U02`）；
   - [ ] 中文输入法（V4 IME）在 Monaco、Composer、设置搜索与终端实机验证 + 系统快捷键冲突核查（`CP-U03`）；
   - [ ] DT-07 收口期按 `ACCEPTANCE_MATRIX.md` §4 抽核 VoiceOver 与动效观感（`CP-U04`）。
