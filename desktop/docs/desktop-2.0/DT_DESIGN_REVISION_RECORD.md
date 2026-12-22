# Desktop DT Roadmap — 审核后集中设计修订记录（2026-12-01）

> 状态：**DESIGN_FINALIZED / DOCUMENTATION_ONLY**。本文记录基于 Gemini Neon 独立审核（`review/desktop-2.0-dt-roadmap-neon` @ `9a2ad98cc7a93036f7508ecd4f5df8134c082846`，裁决 `PASS_WITH_REVISIONS`）与总体规划者终局裁决所完成的全部设计修订对照。  
> **严格边界**：本轮仅修订设计文档、生成 Finding 处置账本与首批双轨实施计划；**未修改任何 Desktop 生产代码，未修改任何 Core 代码，未删除任何分支或工作树，未合入 `main`，未升 `go.mod` 版本，未建 Tag 或 Release**。

## 1. 总体规划者 Q1–Q5 终局裁决

| 编号 | 裁决 | 核心内容 | 权威落点 |
|---|---|---|---|
| **Q1** | **采用修订后的双轨实施路线** | Track A（`DT-01a精简`、`DT-01b + DT01-F01`、`DT-01d`、`DT-03b Shiki 有限验证与接入`、`⌘L` 诚实选区引用，接 `DT-01e`）与 Track B（`HB-UNK-01`、`DT-02a` 自适应认知条、`DT-02b ContextInspector` + `experience`/反例与新鲜度、`DT-02d` 改名、`DT-02c` 只读租约）按文件所有权并行实施 | [DT_FIRST_IMPLEMENTATION_PLAN.md](DT_FIRST_IMPLEMENTATION_PLAN.md)、[DESKTOP_DECISION_REGISTER.md](DESKTOP_DECISION_REGISTER.md) §4 |
| **Q2** | **`A_WITH_REVISION`** | 正式 `go.mod` 维持 `v0.1.4` 并遵守统一产品版本发版规则；Core HP-P1C 经**独立验收 PASS** 产出干净精确 Commit SHA 后，即可经 `scripts/with-local-core.sh` 开启隔离开发联调（`DT-04a`–`04c`），**无需等待正式发版** | [HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) §4 规则 8 |
| **Q3** | **`A_WITH_ARCHIVE_AND_GUARDS`** | 历史分支/工作树清理作为**独立治理任务**执行，不阻塞产品开发；须先满足 `git bundle` + `SHA256SUMS` 冷归档校验、脏工作树未跟踪文件盘点、活动进程核查与 Owner 精确批次签字四步守卫 | [DESKTOP_DECISION_REGISTER.md](DESKTOP_DECISION_REGISTER.md) §4–§5 |
| **Q4** | **`A`** | `CORE-REQ-02` 宿主文件写入（CAS + WriteLease）**正式向 Core 聊天线立项**；后续设计与实施授权归 Core，Desktop 不修改 Core | [CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md) §2、§4 |
| **Q5** | **`A_SPLIT`** | `CORE-REQ-16` 拆分为 `16a`（Session Context Window Token 遥测）、`16b`（ContextGraph + Experience 稳定 Host DTO）、`16c`（验证与恢复判断投影），并新增 **`CORE-REQ-18`**（原子双侧 Git Diff 内容对），提请 Core 聊天线排入 HP-P3 | [CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md) §2、§4 |

## 2. 最新 Core 状态核实与历史状态清理（2026-12-01 19:39 +08:00）

相对 `48a60a2` 初稿文档中过时的“Core 基线补充未提交、HP-P1C 仅为提议”表述，已在全部相关文档中同步最新核实状态：

| 维度 | `48a60a2` 初稿历史记载 | 本轮实核最新正式状态 | 对 Desktop 的约束 |
|---|---|---|---|
| **HP-P1 历史候选** | `6a826de` / `e1b169e` “待独立审核” | 2026-12-01 独立审核判 **`REVISE_REQUIRED`**（`HP1-F01`–`F11`） | 不作为接入基线 |
| **HB-S01–S08 / HP-P1C 范围** | 记为“未提交、提议” | Owner 已批准 `HB-S01`–`S08` 全选 A 与 `HP-P1C` C1–C5（`host-platform-p1c-owner-approval-2026-12-01.md`） | 作为已批准阶段边界 |
| **HP-P1C 工程实现** | 未反映 | Core `feat/core-host-contract-v1`（`wt/core-host-contract-v1`）：生产提交 **`a407069261f6ade820cdcf58fcdd3547ece8dad2`**、交接提交 **`dd0dbc8bb358d57ad3c6dc50be9d46ebe826ae9d`**，**工作树已干净且已推 `origin`**；保留 v1.0 25 方法并新增 v1.1 18 方法（`host-api-v1.1.json`）；证据 `bench/evidence/host-contract-v1-p1c-20261201/`；Desktop Adapter 验证 `NOT_RUN` | **仅为工程自验候选，尚未独立验收**；不得提前接入生产代码，待独审 PASS 精确 SHA 后开启 `DT-04.0` |
| **HP-P2–P5 / Daemon** | 未授权 | **`HOLD` / 未授权** | **不得提前视为可用** |
| **Core 正式发布版本** | `v0.1.4` | 仍仅 **`v0.1.4`** | Desktop `go.mod` 维持 `v0.1.4` |

## 3. 十六项集中设计修订前后对照

| # | 修订主题 | 关联 Finding | 原方案问题（`48a60a2`） | 定稿修订方案 | 落地文档与章节 |
|---|---|---|---|---|---|
| **1** | **删除伪造上下文占用率** | `DT-DR-01` | 将工作区 Go 进程内存 `Health.usedBytes / hardBytes`（全 Core 零生产调用者，恒 0）作 Session LLM Token 上下文 % 并标“实际” | 彻底删除；`Health` 归位“运行”页并标为“宿主运行内存”；`CORE-REQ-16a` 就绪前绝不展示伪造上下文 % | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) §2–§4；[CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md) §2 |
| **2** | **删除无来源费用估算** | `DT-DR-02` | Overview 展示 `花费 ≈$0.14（估算）`，而 `HubSpend` 无 USD 字段且 `costKnown` 恒 `false` | 彻底删除美元估算；仅按真实字段展示请求数与 Token（含缓存输入如有）；绝不在前端用本地配置乘 Token 猜价 | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) §2–§3 |
| **3** | **状态自适应统一认知条** | `DT-NEON-F03` | 叠加独立 40px 6 段监控条，重复 `ThreadIntro`/`ThreadProgress`/Focus Pulse，且有抢占唯一窗口级 `StartHubEvents` 流风险 | 取消常驻监控条；改为复用 `ThreadIntro`（空闲零增高）、`ThreadProgress`（运行升级）、阻塞/反例单行行动带与 Focus Pulse；对话页严禁调 `StartHubEvents`，改用已订阅 `runtime:event` + 按需点查 `GetHubView` | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) §2 |
| **4** | **窄 `AgentPanel` 容器适配** | `DT-NEON-F03` | 仅用窗口视口 560px 断点，遗漏 1440px 窗口下 IDE 右侧仅 300–400px 的 `AgentPanel`（`variant="panel"`） | 使用 CSS Container Queries（`@container`）按实际容器宽度自适应；窄态收敛为单行紧凑芯片（状态 + 当前动作/阻塞 + 跳转图标） | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) §2.3 |
| **5** | **`ContextInspector` 与 `experience` / 反例 / 新鲜度** | `DT-NEON-F05`、`DT-NEON-F08` | 原样挂载调试风格 `ContextEvidencePanel`（刷新清空、裸露原始错误、无过期标记、未呈现已有 `experience`） | 重构为 Lumen Glass `ContextInspector`，直接消费既有 `GetContextGraph`，专项突出 `experience` 记忆节点、`experience_counterexample` 反例警示与证据新鲜度（`stale/current`），保留刷新旧值并按错误码友好展示 | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) §3 |
| **6** | **`HB-UNK-01` 未知状态产品语义** | `DT-NEON-F05` | `session-phase.ts:36-38, 55-56, 79` 将未知状态归入 `completed` / `idle` / `reviewReady` 漏斗 | 完成 `HB-UNK-01` 产品语义定稿：未知阶段与未知退出类别归入独立中性分类 `unknown`（明确标注“状态未知，需刷新核实”），**绝不归入 `completed`、`idle` 或 `reviewReady`**，并设红/绿单测 | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) §5 |
| **7** | **否决挂载 `EditingPanel` 改为只读租约** | `DT-NEON-F02` | 直接挂载内部调试组件 `EditingPanel`（含无确认写操作 `releaseWriteLease`、4096 字符框、已删 `.pd-*` 样式、卸载丢 `edit.*` 事件） | **正式否决直接挂载**；改为在 Inspector“文件”页提供纯只读租约持有人/TTL、文件状态与冲突徽标，**严禁引入未经授权的强制释放写动作**，并在 `DT-02c` 清理废弃调试组件 | [COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) §4 |
| **8** | **原生菜单 12 项与 11 快捷键分离校验** | `DT-DR-04`、`DT01-F01` | `native-menu.json` 缺 `accelerator`/`labels`；把 12 项菜单与 11 项带快捷键菜单混为一谈（`reset-layout` 无快捷键）且测试存在自证循环 | 补全 `native-menu.json` schema（`id/menu/command/accelerator: string\|null/labels/separatorBefore`）；分开验证“完整 12 项菜单集合（`menu.go` ↔ `native-menu.ts`）”与“带快捷键 11 项子集（↔ `default-keybindings.ts` `native: true`）”，保留独立行为断言，不强行给 `reset-layout` 加快捷键 | [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) §2、§7 |
| **9** | **`DT-01a` 精简：保留命令执行 `switch`** | `DT-NEON-F06` | 计划把 `useWorkspaceCommands.ts` 改写为每次重建 50 键闭包的 `Record<CommandId, Handler>` | 仅归并 `frontend/src/app/command-titles.ts` 的双 50-case 标题/分类元数据表；**保留 `useWorkspaceCommands.ts` 既有带 `never` 穷尽检查的类型安全 `switch`**，待 HP-21 外部命令落地前再在入口加分发钩子 | [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) §2、§7 |
| **10** | **取消/推迟无消费者注册表** | `DT-NEON-F06` | 提前为 2 个异构底部面板、`SettingsPaneBody`（70 行类型安全 props 适配）与 90 行 `describeRow` 造抽象表（且前缀匹配有掩蔽风险） | 取消/推迟 Panels、SettingsPaneBody、Timeline（原 `DT-01f`）注册表重构至 `DT-06`（有真实外部插件消费者时再引入），聚焦真实收益项 | [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) §2、§7 |
| **11** | **加固 `ContributionBoundary`** | `DT-NEON-F06` | 仅包裹 React `ErrorBoundary`，缺切换复位、异步错误与卸载清理 | `DT-01d` 明确要求 `resetKeys`（`[mode, activeTabId, sessionId]`）自动复位、统一异步错误出口（区分能力不支持/拒权/运行错）、可聚焦重试钮与 `role="alert"`、以及抛错卸载后 Monaco 模型与 `onRuntimeEvent` 订阅清理单测 | [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) §4 |
| **12** | **修正 IDE 状态栏数据源** | `DT-NEON-F06` | 直接复用绑定 Agents `selectedSessionId` 的 `useLSPController`；光标行列无数据源或致 `AppShell` 高频重渲染 | `DT-01e` 明确 LSP 状态绑定 Active Worktree Tether `endpoint.sessionId`；光标行列由 Monaco `onDidChangeCursorPosition` 写入轻量外部微 Store，仅状态栏独立订阅；避免与 `FileEditor` 顶栏重复冗余的“只读”标签 | [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) §3 |
| **13** | **分离全文件 Monaco Diff 与轻量 Patch Review** | `DT-DR-03` | 拟用截断的 unified=3 `GitDiff` 补丁强驱双侧完整文件 Monaco Diff 编辑器 | **彻底分离两层**：第一层为轻量 Patch Review（`ReviewDiffViewer`，适用于 Agents 变更页与 SCM 快速补丁审阅）；第二层为 IDE 内全文件交互式 Monaco Diff，必须等待 Core `CORE-REQ-18` 原子双侧内容对，绝不从补丁伪造双侧文件 | [IDE_COMPONENT_REUSE_PLAN.md](IDE_COMPONENT_REUSE_PLAN.md) §3–§4 |
| **14** | **Shiki 首选候选 + 有限可行性验证门禁** | `DT-DR-03` | 原 `DT-03b` 用 `monaco.editor.colorize` 渲染对话代码块，将把 7.3 MiB + 2 Workers + 400+ MiB RSS 拖入 Agents 模式击穿 C3 | 确定 **Shiki（`shiki/core` + JS 引擎）** 为对话代码块与 Patch Review 的首选统一轻量高亮候选，并设置前置**有限可行性验证门禁**（实测 gzip 体积增量、冷启动 ms、WKWebView 兼容、Agents 零 Monaco/Worker 增量），**不提前宣称性能已通过**，过关后方替换并删除 `lib/syntax.ts` | [IDE_COMPONENT_REUSE_PLAN.md](IDE_COMPONENT_REUSE_PLAN.md) §4；[DT_FIRST_IMPLEMENTATION_PLAN.md](DT_FIRST_IMPLEMENTATION_PLAN.md) §4 |
| **15** | **前置 `⌘L` 只读编辑器诚实选区引用** | `REC-06`、`DT-D12` | 将 `⌘L` 选区引用与 `DT-03` 后期写能力捆绑；且未核实现有附件契约是否支持 revision/行号 | 提前至 Track A；经源码核实 `internal/backend/context.go:14-105` 仅接受工作区相对路径（拒绝 `path:L1-L2@rev` 与工作树路径），故采用独立前端只读 `EditorSelectionQuote` 芯片显式标为编辑器选区摘录并在提交时拼入用户消息，**不塞入 `contextPaths`、不伪造 Core `Reference` 身份** | [IDE_COMPONENT_REUSE_PLAN.md](IDE_COMPONENT_REUSE_PLAN.md) §5；[DT_FIRST_IMPLEMENTATION_PLAN.md](DT_FIRST_IMPLEMENTATION_PLAN.md) §2 |
| **16** | **完善插件生命周期与有界数据外壳设计** | `DT-NEON-F09` | 仅列 5 种静态渲染器名，缺 `degraded`/`disabling` 过渡态、分页/取消、`generation` 与布局清理 | 在 `WORKBENCH_EXTENSION_DESIGN.md` §6 补齐 `desired/observed/degraded/disabling` 状态机、`instanceGeneration` 防陈旧回调、统一有界 **Typed Data Shell**（cursor 分页、过滤、AbortSignal 取消、上限）及插件禁用/移除时的显式布局清理；**不提前定义 HP-21 公共协议** | [WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md) §6 |

## 4. Host 迁移专项修订（关闭 `DT-NEON-F01`、`DT-NEON-F04`、`DT-DR-05`）

详见 [host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md)：

1. **D4-1 Agent Debug 硬边界（`DT-NEON-F01`）**：严禁静默丢弃 `config.debug`；在 `DT-04c` 前判定能否在调用前确定性分离“无调试意图的普通 Start/Continue”与“带调试意图的 Start/Continue”——若可安全分离，带调试启动明确登记在 `directAllowlist` 的 `P4_DEFERRED_DEBUG_START` 走受信 Embedded 路径；若无法证明安全分离，宁可整体延后 `start_run` 用例迁移。
2. **严禁失败回落 & Daemon 零旁路**：任何经 `hostclient` 迁移的绑定在 Host 拒绝或报错后绝不允许回落直连 Runtime；所有尚未迁移的受信 Embedded 路径集中登记在机器可校验的 `directAllowlist`；Daemon profile 严禁任何 Runtime/Engine/SQLite/配置旁路（HP-P4 前 Daemon 下请求调试须显式返回 `UNSUPPORTED`）。
3. **`ResolveThread` 阶段校正（`DT-NEON-F04`）**：`app.go:346` 归属 **HP-P3 `task_edit`（`DT-05b`）**；`DT-04c` 只删除 2 处 `"desktop-user"`（`ApproveWorkflowGate`、`AcceptCheck`）。同步将原 §3“四条文档冲突”修正为准确的“历史 handoff 映射偏差校正与阶段核定”。
4. **联调准入与正式发版解耦（Q2 `A_WITH_REVISION`）**：`DT-04.0` 以**经独立验收 PASS 且工作树干净的 Core HP-P1C 精确 Commit SHA** 为准入，不等待正式发版；正式 `go.mod`（维持 `v0.1.4`）与产品发布仍严格遵守统一产品版本规则。
5. **消除隐性前端耦合（`DT-NEON-F10`）**：登记替换 `frontend/src/lib/execution-capability.ts` 进程级永久缓存及对齐 `agent-pause-points.ts` 硬编码枚举的 `DT-04` 责任。

## 5. Desktop 测试治理修订（`D-L0`～`D-L4`，关闭 `DT-NEON-F07`）

- 正式删除对 Core 专属 `lc-testing` 的错误引用，在 [DESKTOP_EXECUTION_ROADMAP.md](DESKTOP_EXECUTION_ROADMAP.md) §9 建立 Desktop 风险驱动分层矩阵 **D-L0～D-L4**。
- 前端微切片（`D-L1` / `D-L2`）不再要求每次跑全量 Go、全量 Playwright、完整打包与逐微切片独立审核；动态截图/布局测试使用冻结时钟与确定性夹具；既有模块 PASS 证据按影响范围继承；独立审核按工作包（Track A / Track B / Host 里程碑）集中组织。

## 6. 本轮修订与新增文档清单（共 12 份，零生产代码改动）

| 类别 | 文件 |
|---|---|
| **修订既有 DT 设计文档（7 份）** | [DESKTOP_EXECUTION_ROADMAP.md](DESKTOP_EXECUTION_ROADMAP.md)、[WORKBENCH_EXTENSION_DESIGN.md](WORKBENCH_EXTENSION_DESIGN.md)、[COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md)、[IDE_COMPONENT_REUSE_PLAN.md](IDE_COMPONENT_REUSE_PLAN.md)、[CORE_REQUIREMENTS_REGISTER.md](CORE_REQUIREMENTS_REGISTER.md)、[DESKTOP_DECISION_REGISTER.md](DESKTOP_DECISION_REGISTER.md)、[host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) |
| **同步索引与审核台账（2 份）** | [README.md](README.md)（§0）、[REVIEW_LEDGER.md](REVIEW_LEDGER.md)（DT 路线与 Neon 审核处置） |
| **新增定稿交付文档（3 份）** | [DT_DESIGN_REVISION_RECORD.md](DT_DESIGN_REVISION_RECORD.md)（本文）、[DT_FINDING_DISPOSITION.md](DT_FINDING_DISPOSITION.md)、[DT_FIRST_IMPLEMENTATION_PLAN.md](DT_FIRST_IMPLEMENTATION_PLAN.md) |
