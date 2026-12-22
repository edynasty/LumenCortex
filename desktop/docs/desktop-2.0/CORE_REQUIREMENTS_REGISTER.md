# Desktop → Core 需求登记（CORE-REQ）

> 状态：**DESIGN_FINALIZED / DOCUMENTATION**（2026-12-01，经 Gemini Neon 独立审核 `9a2ad98` 与总体规划者 Q1–Q5 裁决更新）。本文把 Desktop 全部 Core 需求汇总于一张权威台账，并映射到 Core 已冻结的 Host Contract 阶段。本文**不定义**公共 DTO、方法名或错误码：Core 是 Host Contract 的唯一权威（ADR-0026，HP-23）。**所有 Core 侧设计与实施授权均由 Core 聊天线负责，Desktop 不得修改 Core 仓库。**
>
> 原始出处保持不变、不删除：`CORE-REQ-01`–`11` 定义在 [LC_DESKTOP_FEATURE_GAP_MATRIX.md](LC_DESKTOP_FEATURE_GAP_MATRIX.md) §3；`CORE-REQ-12`–`15` 定义在工作区 `TODO.md`（不在 Git 里）；Host 迁移项 M-01–M-15 在 [host-integration/ADAPTER_MIGRATION.md](host-integration/ADAPTER_MIGRATION.md)。三处历史记录与本文最新状态有差时，以核实过的最新正式仓库状态为准。

## 1. Core 侧资料的精确状态（2026-12-01 19:39 +08:00 核实）

严格区分“已冻结设计”“已批准范围”“已提交工程自验实现”“已独立验收实现”“已正式发布版本”，**绝不将未独立验收实现提前视为稳定生产契约**：

| 资料 / 里程碑 | 精确版本与位置 | 当前状态 | Desktop 可以据此做什么 |
|---|---|---|---|
| **已正式发布版本** | Core tag `v0.1.4`（`42ee2342`） | **目前唯一已发布版本**；Desktop `go.mod` 当前钉住版本 | 正式依赖基线；`go.mod` 在 Core 发布新 SemVer Tag 前保持 `v0.1.4` |
| **已冻结架构设计** | `host-platform-20261201`（Core `404745b`）；ADR-0026 + `DESIGN_DECISION_REGISTER.frozen.json` | **FROZEN**（HP-01–HP-24 全部选 A） | 长期架构与阶段归属边界 |
| **已批准补齐范围** | `host-desktop-baseline-20261201`（`HB-S01`–`S08` 全选 A）+ `HP-P1C` C1–C5（`host-platform-p1c-owner-approval-2026-12-01.md`） | **OWNER_APPROVED**（2026-12-01） | 规划 `DT-04` 切片边界与语义预期 |
| **HP-P1 历史候选（已退回修订）** | `feat/core-host-contract-v1` @ `6a826de` / `e1b169e`（25 方法） | 2026-12-01 独立审核判 **`REVISE_REQUIRED`**（0 P0 / 5 P1 / 6 P2，`HP1-F01`–`F11`） | 仅作历史追踪；由下方 HP-P1C 候选承接修复 |
| **HP-P1C 最新提交实现** | `feat/core-host-contract-v1`（`wt/core-host-contract-v1`，**工作树已干净且已推 `origin`**）：生产提交 `a407069261f6ade820cdcf58fcdd3547ece8dad2`（tree `0e9399c7…`）、交接提交 `dd0dbc8bb358d57ad3c6dc50be9d46ebe826ae9d`（tree `34ed75af…`）；保留 v1.0 25 方法 + 新增 v1.1 18 方法（`hostapi/schema/host-api-v1.1.json`） | **工程自验候选（`NOT_INDEPENDENTLY_ACCEPTED`）**；证据见 `bench/evidence/host-contract-v1-p1c-20261201/`；Desktop Adapter 验证 `NOT_RUN` | 可读 schema 同步设计与切片；**不得提前接入 Desktop 生产代码**，须等 Core 独立验收 PASS 产出精确 Commit SHA 后开启 `DT-04.0` |
| **HP-P2–P5 / Daemon** | — | **`HOLD` / 未授权** | **不得提前视为可用**，不实施、不计入通过 |

## 2. 需求登记总表

列说明：**Host 阶段**对应 Core 覆盖矩阵（`DESKTOP_CONTRACT_COVERAGE_MATRIX.md` 的 group → phase）；"—"表示不在既有 Host Contract 分组内，属 Core 独立需求。**Desktop 当前做法**是该需求交付前的诚实现行行为。

| ID | 能力（Desktop 需要的产品结果） | 来源 / 触发 | 当前状态与裁决（2026-12-01 核实） | Host 阶段 / Core 对应 | Desktop 当前做法 | 阻塞的 DT 工作 |
|---|---|---|---|---|---|---|
| `CORE-REQ-01` | 可钉住的正式发布 Core SemVer 版本 | GAP 矩阵 23 行；Harness O-1；`OD-01`；Q2 | 未发布（仅 `v0.1.4`）。**Q2 裁决 `A_WITH_REVISION`**：隔离开发联调（`DT-04a`–`04c`）以独立验收 PASS 的精确 Core Commit SHA 为准入，无需等待正式发版；`go.mod` 与产品发布仍遵守统一版本规则 | 发布与钉住按 ADR-0026"Core 先发、Desktop 验证后再发" | `go.mod` 维持 `v0.1.4`；开发联调经 `scripts/with-local-core.sh` | **仅阻塞 `DT-08` 正式发版**（不再阻塞 `DT-04` 隔离联调） |
| `CORE-REQ-02` | 宿主文件读写：读（已有）；**写、CAS、WriteLease、新建 / 重命名 / 删除** | IDE 编辑与保存；Q4 | **读**：已入 RC3（`96c03ad`）与 Host v1 `files.read`。<br>**写**：**Q4 已裁决选 A——正式向 Core 聊天线立项**（由 Core 负责后续设计与实施授权） | 读：HP-P1（`file_read`）。写：HP-P3 `editing` 组 | 编辑器只读（I3-E1）；Track A 先交付基于只读选区的诚实 `⌘L` 选区引用芯片 | `DT-03e`（编辑与保存） |
| `CORE-REQ-03` | 外部文件变化通知 | G-62 | 未实现 | 未分配（建议并入 HP-P3 `file_navigation`） | 打开与操作时按 `Revision` 比对 | 无（可后置） |
| `CORE-REQ-04` | 搜索选项：正则、大小写、整词、Glob、上下文 | G-65 | 未实现（当前 `rg --fixed-strings`） | HP-P3 `file_navigation` | 仅固定字符串搜索 | `DT-03` 搜索增强 |
| `CORE-REQ-05` | Git：分支、领先 / 落后、获取 / 拉取、切换、合并状态、按 Hunk 应用 | G-07 / G-79 / G-82 | 未实现 | HP-P3 `repository` | 现有 7 个 Git 操作 | `DT-03` SCM 增强 |
| `CORE-REQ-06` | 面向编辑器的 LSP（未保存缓冲区、补全、签名、代码动作、格式化） | G-68 / G-74；`RC-DEF-02` | 未实现；`HP-17` 已定由宿主管理 | HP-P4 `lsp`（先磁盘态；未保存 overlay 独立契约） | 磁盘态跳转、引用、诊断（对齐 Tether 工作树） | `DT-03f` LSP 编辑体验 |
| `CORE-REQ-07` | 交互式工具审批（Allow / Ask / Deny，持久待审） | G-49 / G-99 | 未实现；需 Core ADR | —（HB-S04 只覆盖 workflow gate、check、task resolution） | 仅有 workflow gate 与检查接受 | 无（DT 首批不依赖） |
| `CORE-REQ-08` | 撤销 / 修改已排队的引导 | G-46 | 未实现 | — | 不做客户端排队（`RC-NEW-06` DEFER） | 引用总线的待发队列 |
| `CORE-REQ-09` | 会话分叉；用户发起的子会话 | G-19 | 未实现 | —（`task_control` 不含分叉） | 不提供 | 无 |
| `CORE-REQ-10` | Desktop 退出后运行继续，可重新连接 | 原验收场景 20；`OD-04` | 架构已冻结：HP-02 A；实现处于 HP-P2 `HOLD` | HP-P2（单工作区断连）/ HP-P3（多工作区） | Embedded：退出取消运行（`LIFE-01/02`） | `DT-05a/b` |
| `CORE-REQ-11` | 图片输入 | G-44 | 未实现 | — | 不提供 | 无 |
| `CORE-REQ-12` | 持久运行事件带工具对象与失败原因 | `m2-a7`；TODO score 42 | 部分收口于 HP-P1C 事件最小 payload，完整覆盖至 HP-P3 | HB-S02 / HP-10（HP-P1C 最小集，HP-P3 补全） | 时间线按稳定分类/原始类型回退展示 | `DT-02` 时间线可读性增强 |
| `CORE-REQ-13` | 运行中的回复文字实时到达（`M2-L18`） | `m1-s4` / `m2-a7`；TODO score 51 | 未实现 | HB-STREAM-01：**可选**未来能力 | 存储后重读 | 无（体验增强项） |
| `CORE-REQ-14` | 被调试程序的输出 | 模块 4；TODO score 47 | 未实现 | HP-P4 `dap` | 控制台写诚实固定说明 | `DT-03` / 模块 4 调试 |
| `CORE-REQ-15` | 启动的调试会话离开 `configuring` | `m4-d2`；TODO score 46 | 未实现 | HP-P4 `dap` | 仅限既有调试行为说明 | `DT-03` / 模块 4 调试 |
| **`CORE-REQ-16a`** | **认知投影 — Session Context Window Token 遥测（由原 `CORE-REQ-16` 拆分）**：基于 Core `internal/window` 暴露只读单轮模型上下文窗口占用（模型上下文上限、可用上限、投影模式 `full/compact`、按段标定 `exact/estimated/unknown`、最近压缩/重置点），**与工作区 Go 运行内存（`Health`）严格分离** | `DT-DR-01`、`DT-NEON-F10`、Q5 `A_SPLIT`；[COGNITIVE_WORKSPACE_DESIGN.md](COGNITIVE_WORKSPACE_DESIGN.md) | **Q5 裁决 `A_SPLIT`：正式提请 Core 聊天线排入 HP-P3**；当前 Embedded 与 Host v1.1 均未暴露 | **HP-P3 `cognitive`**（HP-18） | 不展示伪造上下文百分比；`Health.usedBytes/hardBytes` 仅作“宿主运行内存”留在“运行”页；上下文页如实展示累计 Token/请求数与“此 Core 版本未提供窗口占用” | `DT-02e`（不阻塞 Track B 的 `DT-02a/b`） |
| **`CORE-REQ-16b`** | **认知投影 — ContextGraph 与 Experience 稳定 Host DTO（由原 `CORE-REQ-16` 拆分）**：将上下文来源、关注度、`experience` 经验记忆引用与 `experience_counterexample` 反例告警、证据新鲜度收敛为受权限约束的只读 Host 契约（遵守 HP-18：不传隐藏推理、provider echo、凭证、原始内部图） | `DT-NEON-F05/F08/F10`、Q5 `A_SPLIT`；`RC-NEW-03` | **Q5 裁决 `A_SPLIT`：正式提请 Core 聊天线排入 HP-P3**；Embedded 侧已有 `GetContextGraph` | **HP-P3 `cognitive`**（HP-18） | Track B `DT-02b` 在 Embedded 下直接消费现有 `GetContextGraph` 呈现来源、`experience`、反例与新鲜度 | `DT-02e` / `DT-05b` Host 迁移（不阻塞 Track B） |
| **`CORE-REQ-16c`** | **认知投影 — 验证结论与恢复判断投影（由原 `CORE-REQ-16` 拆分）**：提供完成门禁（`RC-NEW-04`）所需权威“已验证”状态、Claims 检查闭合状态与中断恢复建议的只读 Host 投影 | `DT-NEON-F10`、Q5 `A_SPLIT`；`RC-NEW-04`、HP-08 | **Q5 裁决 `A_SPLIT`：正式提请 Core 聊天线排入 HP-P3** | **HP-P3 `check_evidence` / `cognitive`**（HP-08 / HP-18） | 仅由 Core 已有检查结果推导展示，不自行判定“已验证” | `DT-02e` / `DT-05b` |
| `CORE-REQ-17` | **声明式 UI 贡献**：同一 `pluginId` 下的 commands / views / settings / status / timeline 声明，由 Core 给出 desired / observed / `degraded` / `disabling` 状态、`instanceGeneration`、禁用原因，以及受权限约束的分页/取消数据动作契约 | DT-06；HP-21；`DT-NEON-F09` | HP-21 已冻结方向，协议未定义（Desktop 不提前定义竞争协议） | HP-P4 `plugin_management` | 侧栏仅显示 Core 已报告插件入口（`lib/plugins.ts`） | `DT-06` |
| **`CORE-REQ-18`** | **原子双侧 Git Diff 内容对（本轮新增）**：按指定路径与模式（Staged `HEAD..Index` / Unstaged `Index..Worktree` / 会话工作树）原子返回受尺寸与权限约束的 `original` 与 `modified` 双侧内容对、文件状态（修改/新增/删除/未跟踪/重命名 `oldPath`）、二进制标记、尺寸截断标记（如 4 MiB 上限）与统一 `snapshotRevision` | `DT-DR-03`、`DT-NEON-F10`、Q5 `A_SPLIT`；[IDE_COMPONENT_REUSE_PLAN.md](IDE_COMPONENT_REUSE_PLAN.md) | **Q5 裁决 `A_SPLIT`：正式提请 Core 聊天线排入 HP-P3**；当前 `GitDiff` 仅返回截断的 unified=3 补丁文本 | **HP-P3 `repository`** | 保留轻量 Patch Review（`ReviewDiffViewer` + Shiki）；**严禁**从截断补丁伪造双侧完整文件给 Monaco Diff | `DT-03a` Phase 2（IDE 全文件交互式 Monaco Diff） |
| **`CORE-REQ-19`** | **IDE 编辑器的磁盘态 LSP 诊断（DT-07 新增）**：宿主可"只附着"地读取一个文件的诊断——服务器未运行时不启动它、返回明确的"未运行"，而不是在宿主调用时启动语言服务器；结果带被诊断内容的 revision 或版本，并区分"已发布、无问题"与"截止时尚未发布" | `CP-F05`；[DT07_BATCH1_IMPLEMENTATION_RECORD.md](DT07_BATCH1_IMPLEMENTATION_RECORD.md) §3 | 未实现。Core `6180347`：`Engine.LSPDiagnostics` 走 `Manager.host()`（`byHost`），会按需启动语言服务器，不受工作区信任约束（run 在未信任工作区才是 `attachOnly`，ADR-0013）；`Client.Diagnostics` 等推送最多 350ms，超时返回 `[]`，结果无 revision | HP-P4 `lsp`（与 `CORE-REQ-06` 同组；本项只是磁盘态读取，不含未保存 overlay） | IDE 编辑器无诊断标记；Agents Inspector 手动 LSP 表单与 IDE 状态栏 LSP 状态保持原样 | `CP-F05`、`INN-03` |

`CORE-REQ-16a/b/c`、`17`、`18`、`19` 均为 Desktop 向 Core 提出的**产品需求说明**，不构成提前定义公共协议；具体方法名、DTO 结构与错误码全部归 Core 聊天线设计与定稿。

## 3. Host 迁移协同项与前端隐性 Core 耦合登记（`DT-NEON-F01` / `DT-NEON-F10`）

除上表需求外，以下 3 项跨仓耦合点必须在 Host 迁移（`DT-04` / `DT-05`）期间与 Core 保持显式对齐：

| 项 | Desktop 位置与现状 | 风险 / 依赖 | 处置与归属 |
|---|---|---|---|
| **D4-1 Agent Debug 启动意图（`DT-NEON-F01`）** | `frontend/src/lib/agent-pause-points.ts:15-33, 185-216` 在每次 `StartAgent`/`ContinueAgent` 通过 `withRunDebug` 注入 `config.debug`；`internal/backend/runtime.go:81, 440-459` 映射为 `lcx.AgentDebugConfig` | Core HP-P1C `C2` 明确排除 `Debug`（归 HP-P4 `agent_debug`）并禁止静默剥离 | Desktop 绝不静默丢弃 `config.debug`；`DT-04c` 按 [HOST_MIGRATION_DEPENDENCY_MATRIX.md](host-integration/HOST_MIGRATION_DEPENDENCY_MATRIX.md) §4 规则 2a 保留受登记的 Embedded 过渡边界或整体延后 `start_run` 迁移，直至 Core HP-P4 `agent_debug`（或显式前置能力）交付 |
| **Pause Points 硬编码内部事件/工具枚举（`DT-NEON-F10`）** | `frontend/src/lib/agent-pause-points.ts:59-72` 直接写死 Core 内部事件名与工具名字符串 | Core 内部事件或工具重命名将导致断点条件静默失效 | 随 HP-P1C/HP-P4 迁移核对稳定事件/暂停点枚举（长期应由 Core 能力或 schema 声明） |
| **执行能力进程级永久缓存（`DT-NEON-F10`）** | `frontend/src/lib/execution-capability.ts:11-39` 首次探测后整个进程生命周期永不刷新 | 接入 Host 能力快照、切换工作区或 Daemon 权限变更后 UI 展示过期能力 | 在 `DT-04b` / `DT-04c` 替换为按 Host `Capability` 快照与工作区生命周期刷新，同步更新 `ADAPTER_MIGRATION.md` |

### 3.1 DT-04b / DT-04c 消费者实测的 Host 契约缺口（`DT04-CR-01`-`10`，2026-12-02，Core `1ef291d`）

**Core 裁决（2026-12-02，`bench/evidence/host-platform-consumer-gate-ruling-20261202/`）**：`CR-01` / `02` / `09` 由 Core 做最小补齐（候选须独立验收）；`CR-03` P3、`CR-04` P2/P4、`CR-05` P3、`CR-07` 可选 P3，均不再是 HB-S08 前置；`CR-06` Desktop 改为通用安全拒绝（已执行）；`CR-08` P2，保守语义不变。`CR-10` 为裁决之后登记，待 Core 处置。Desktop 执行记录见 `host-integration/DT04_IMPLEMENTATION_RECORD.md` §4.9。

**Core `9ccc2007`（Host API 1.2，消费者接受候选）之后的 Desktop 状态（2026-12-02，`DT04_IMPLEMENTATION_RECORD.md` §4.15–§4.19）**：`CR-01` 关闭（会话行经 `session.rows.*`）；`CR-02` 标题 / 置顶 / 归档关闭，`delegation` 写入仍缺（Core V12-01 P2），带委托的补丁为登记的 Embedded 预派发；`CR-09` 关闭（`execution.startIntent` + `CapStartRefusals` + 回执对账；Debug 启动仍为 `P4_DEFERRED_DEBUG_START`）；`CR-08` 未变（保守语义，线程 Stop 现在显示 `StopOutcome`）；`CR-15` 仍开放，但 Desktop 已改为按已审阅的精确类型判定，不再依赖族名；`CR-03`/`04`/`05`/`07`/`10`/`11`（丰富删除对话框）/`12`/`13`（搜索）/`14` 不变。

按真实消费字段逐一比对 HP-P1C DTO 与页面读取后，下列缺口使对应绑定不能无损迁移。Desktop **保留现有 Embedded 直连、不部分迁移、不在 Desktop 侧补造字段**，状态在 `host-integration/direct-allowlist.json` 记为 `BLOCKED`（`07` 为已登记的过渡调用；`06`、`08` 的绑定已迁移，缺口由 Desktop 以文档化方式承接）。这些是 Core 契约修订请求，不是 HP-P1C 回归。

| ID | 绑定 | 缺口（Core `1ef291d`） | 页面实际读取 | 请求 |
|---|---|---|---|---|
| `DT04-CR-01` | `ListSessions`、`GetSession` | `hostapi.SessionView` 无 `provider`、`model`、`metadata`、`usage`、错误消息与时间（只有 `errorKind`） | 会话列表 / 看板的模型列、线程头、运行时徽标（`session-runtime.ts` 读 worktree 路径 / 分支 / base / head）、委托（`session-ui.ts` 读 `ui.delegation`、`subagent.parentSessionId/mode`）、`sessionCause`（错误消息与时间）、用量 | 在 `SessionView` 投影这些公开字段（或独立的 typed runtime / usage / cause 视图），不暴露原始 metadata |
| `DT04-CR-02` | `UpdateSessionUI` | `UpdateSessionUIRequest` 无 `delegation`；响应是缺字段的 `SessionView` | 委托开关；返回值替换列表行 | 增加 `delegation`（沿 Core 现有 grant 规则），响应满足 `CR-01` |
| `DT04-CR-03` | `GetSubagentTree` | `SubagentNodeView` 无 `mode`、`runtime`、`delivery`、`review`、`usage` | 子代理树、任务层（`node.runtime`、`node.mode`） | 投影这些字段 |
| `DT04-CR-04` | `Plugins` | `PluginView` 无 `importSource`、`error`、`lastFailureAt`；`PluginCatalogView` 无 `statePath`、`stateError` | 会话导入入口（`plugins.ts` 读 `importSource.id`）、插件设置页的错误与状态路径 | 投影这些字段 |
| `DT04-CR-05` | `SessionReadWorkspaceFile` | `runtime.ErrWorktreeMissing` 未进入 `host/errors.go` 映射，落为 `INTERNAL` | 编辑器"工作树已删除"状态 | 映射为稳定码（例如 `PRECONDITION_FAILED` 带可区分 details） |
| `DT04-CR-06` | `ReadWorkspaceFile`（已迁移） | `toolset.ErrProtectedPath` 与 `ErrPathEscape` 同为 `PERMISSION_DENIED`，且与"未授权能力"同码 | 编辑器以一句话说明两类；未授权由 Desktop 以新鲜握手区分 | 可选：details 区分 grant 拒绝 / 受保护 / 越界 |
| `DT04-CR-07` | `ReadWorkspaceFile`（已迁移） | `PAYLOAD_TOO_LARGE` 不带文件大小，v1.1 无目录列举方法 | "文件过大（N MB）" | 在 details 带 `size`；之前 Desktop 在 Host 答复后以登记的 `Engine.ListDir` 读取大小 |
| `DT04-CR-08` | `CancelSubtree`（已迁移） | `StopTargetView.State` 的取值（`active_here`、`requested`、`not_admitted` …）未在 `hostapi` 或 v1.1 schema 中枚举，只是 `runtime.HostStop*` 常量 | 选择要停止的目标、统计已停止的会话 | 在 `hostapi` 与 schema 中声明 state 枚举；之前 Desktop 引用 `runtime.HostStop*` 导出常量（编译期绑定，不写字面量） |
| `DT04-CR-09` | `StartAgent`、`ContinueAgent` | 启动拒绝经 `mapError` 变为固定文本码：未知模型 / 模型不支持工具调用 / effort 无效 / 未知 Agent / Agent 不适用于对话 / Agent 用途不符同为 `INVALID_ARGUMENT`，工具策略源已变更为 `PRECONDITION_FAILED`，未映射错误（如 provider 配置）为 `INTERNAL`；回执不带会话行；`StartIntentRequest` 无 temperature | `errorRecoveryKind`（未知模型 / 不支持工具调用 → 打开 provider 设置）、`error-presentation.ts` 的本地化启动错误；启动后以返回的会话替换列表行 | 拒绝 details 带稳定的原因（或细分码）；回执附可用的会话视图（依赖 `DT04-CR-01`）；是否支持 temperature 由 Core 决定 |
| `DT04-CR-10` | `GetSessionChecks`、`AcceptCheck` | `checks.sessionView` 不带检查命令（`spec.command`）、结果的 artifact 哈希、配置警告（含信任入口）；`checks.acceptResult` 必须以该视图的 acceptance target 为前提，两者只能一起迁移 | 检查面板显示命令、日志 / diff artifact 链接、配置警告与“信任工作区”动作；接受检查 | `SessionCheckView` 带命令（或其展示摘要）、`CheckResultView` 带 artifact 哈希、视图带配置警告；之前保持直连，不由 Desktop 以第二次读取拼装 |
| `DT04-CR-11` | `DeleteSession` | `host/errors.go` 把 `ErrSessionHasDependents`、`ErrDiscardStale` 与 `ErrWorktreeDirty` / `Unapplied` / `Ignored` / `Ownership` 一律映射为不带 details 的 `PRECONDITION_FAILED`；`ErrWorktreeBorrowed` 未映射（落为 `INTERNAL`） | 清理对话框列出依赖会话、区分“被借用 / 有改动”与“有依赖”，并用 Core 新的 `WorktreeInspection` 替换自身状态（`WorktreeCleanupDialog.tsx`） | `session.delete` 的拒绝带稳定子类与必要 details（依赖会话 ID、最新检查结果或其展示摘要），借用映射为稳定码；之前保持直连 |
| `DT04-CR-12` | `GetTaskState` | `task.view` 无上下文引用与 `windowStartSeq`。v1.0 `task.state.get` 带完整 state（含二者），但：版本只有不透明 `revision`（契约写明不按大小比较），`evidenceError` 只是布尔（契约不公开原始错误），state 超过 512 KiB 时拒绝为 `PAYLOAD_TOO_LARGE`（要求改用 `task.view`） | 上下文面板 / `ContextDetail` / 上下文图引用计数；`TaskStatePanel` 历史窗口；`useContextNotes.ts` 按数值版本丢弃旧回复（`>` 比较）；`TaskStatePanel.tsx` 与 `delivery-model.ts` 显示证据错误文本 | 需 Core 裁定：(a) 证据错误的公开展示（稳定类别或可展示摘要），或确认页面改为通用说明；(b) 超限 state 的读取路径（`task.view` 补引用与历史窗口起点，或 `task.state.get` 的有界降级）。版本排序可由 Desktop 侧改为 revision 相等 + 本地请求序号，不向 Core 要求。之前保持直连，不做部分迁移 |
| `DT04-CR-13` | `ResumeRuntimeEvents`（仅搜索） | `events.history` 没有文本搜索参数。无搜索的读取已迁移：时间线历史走 `GetEventsHistory`（`events.history`），Hub 流走 `events.subscribeScoped` + `events.history` + `hostclient.Tracker`（`StartHubEvents`，均 MIGRATED_HOST） | 时间线搜索框（`useTimelineEvents.ts` 在调用前按是否有搜索分流；Host 历史读取被拒绝时不回落到搜索入口） | `EventsHistoryRequest` 带有界文本搜索（语义与 Core `RuntimeEventQuery.Search` 一致）；之前 `ResumeRuntimeEvents` 为登记的 `EMBEDDED_TRANSITION`，只用于搜索，Daemon 配置下没有时间线搜索 |
| `DT04-CR-15` | `StartHubEvents`（已迁移） | Core `1ef291d` 的非测试源码发出数十种 `hostapi` 事件类目录（82 项）未收录的事件类型（源码 grep 估计约 50 种，如 `agent.paused`、`agent.steer.applied`、`checkpoint.saved`、`workflow.gate_waiting`、`session.failed`）；Host 把未发布类别的事件按 required 处理 | Hub 流：客户端只能用"已处理事件族"判定这些事件可忽略与否，事件族之外的新类型会令流停止并重建 | 为 Core 实际发出的事件类型发布类别（或说明未收录类型不会出现在 v1.1 事件面上），使客户端可按契约而不是按族名判定 |
| `DT04-CR-14` | `GetState` | 无存储健康投影；会话列表另依赖 `DT04-CR-01` | 存储压力条与 Inspector 读 `health.database`、`usedBytes`、`budget.softBytes` / `hardBytes` / `maxAgents`（`App.tsx`、Inspector） | 只读的存储健康视图（数据库状态、已用字节、软 / 硬预算、Agent 上限或其展示摘要）；之前 `GetState` 保持直连 |
| `DT04-CR-16` | `ControlHub`（steer）、`StartHubEvents`（已迁移） | Core `9ccc2007` 的持久事件经 `session.projectJournalPayload` 只保留白名单字符串字段，`commandId` 不在 `journalPayloadStrings` 中：真实 Host 投递的 `agent.steer.applied` / `agent.steer.queued` 只剩 `steerSeq`、`requestSeq`（独立审核 `HB-D03`，`13-steer-host-negative.log`；本轮在 `9ccc2007` 上复现）；`HubCommandResult` 也不返回已排队 steer 的 `steerSeq` | Timeline 的指令行按 `commandId` 对应"已排队 → 已应用"。之前 Desktop 不按顺序或时间猜测：收到不可关联的 applied 时把该会话已排队的行标为"状态未知" | 二选一的最小有界修正：持久事件保留 `commandId`（≤128 的标识符，已有 `QueueSteerMessage` 上限），或 steer 的命令结果返回 `steerSeq`；P2，非 HB-S08 阻塞，交 Core 规划者裁决 |
| `DT04-CR-17` | `ControlHub`（`retry`） | Core `9ccc2007` 未持久化或向 Hub Retry 暴露原 `execution.startIntent` 的 `HostIntentLimits`（`maxSteps`、`maxToolCallsPerStep`、`maxTokens`、`toolDenylist`、`policy`、`effort`），导致 Hub Retry 无法忠实复现原运行限制（独立审核 `HB-D14`、`SR-08`） | Timeline 对顶层会话拒绝直接 Hub Retry，引导用户进入对话查看并手动确认以当前运行设置继续新回合，绝不声称继承原运行限制 | Core 如需支持忠实 Retry，须在运行记录 / Hub Retry 契约中持久化并复放原 `HostIntentLimits` 与权威约束；P2，非 HB-S08 阻塞，交 Core 规划者裁决 |
| `DT04-CR-18` | `OpenWorkspace`（Embedded 过渡，候选 Engine 启动） | Core `9ccc2007` 的 `lcx.Open(ctx, opts)`（`runtime/engine.go:492-501`）在返回前无条件调用 `engine.bindScheduledJobs` 与 `engine.schedules.Start(ctx)`（含 `applyMissed` 与 `go s.loop`），`lcx.Options` 不提供延迟启动 Scheduler 选项（Round 3 `TestR3A3_Core9ccc200_OpenStartsSchedulerBeforeReturn` 与 Sol Round 3 `R3-SOL-03` `scheduler-failed-open.review.go.txt` 实证：跨项目 `OpenWorkspace(B)` 在 `lcx.Open` 后、握手提交前失败时，已导致 B 的过期调度任务写入 `due_fired`） | Desktop 已在同目录 Debug 重建中先校验 `ActiveRuns == 0 && activeHandoffs == 0` 再调 `lcx.Open`，并在跨项目打开前前置校验 `ctx.Err()` 与目录存在性；绝不在 Desktop 中绕过 Core Scheduler 或伪称取消 ctx 可回滚持久作业。按 Sol Round 3 裁决，该缺陷明确标记为 **`BLOCKED_BY_CORE_DT04_CR18`** | **P1 Core Blocker（`BLOCKED_BY_CORE_DT04_CR18`）**：Core 须在 `lcx.Options` 增加 `DeferScheduler bool` 与显式 `Engine.StartScheduler(ctx)`（由调用方在原子发布新工作区 owner 后再启动调度循环，或提供等价的只读预检/未提交零副作用机制）；HB-S08 最终签收依赖 Core 侧完成此修复，交 Core 聊天线与 Owner 裁决 |
| `DT04-CR-19` | `DeleteSession`（Host `session.delete`）、`RemoveSessionWorktree`（Embedded） | Core `9ccc200` 的清理请求没有可在 mutation 锁内比较的目标身份。普通清理不比较 checkout 路径、HEAD、状态摘要；`Discard` 只在 owner 分支比较 head/digest，local 分支可直接把它当作无清理。 | Desktop 使用不同的 Delete/Remove 检查 token；已知目标变化在派发前返回 `stale`。Delete 比较 Host 可见的 runtime kind/branch；Remove 通过既有 Embedded 路径重新检查。不新增旁路。 | **P2 / 未关闭：`PARTIAL_BLOCKED_BY_CORE_DT04_CR19`。** Core 须在现有 run lock / lease 内核对期望 session、运行时种类、checkout 身份和必要的 head/digest；明确拒绝把 owner discard 应用于 local 目标。Desktop 的预检查不能证明普通清理或身份切换时的原子性。此项阻塞 Gate A 的完整关闭，与 Gate B 的 CR-18 独立。 |

## 4. 正式向 Core 聊天线交接的需求摘要

供 Core 聊天线统一排期、设计与授权（Desktop 不改 Core）：

1. **HP-P1C 独立验收（阻塞 `DT-04.0`）**：对已提交的干净候选 `a407069` / `dd0dbc8` 完成独立审核并产出 PASS 精确 Commit SHA（无需等待正式发版即可解锁 Desktop 隔离联调）。
2. **`CORE-REQ-02` 写入（Q4 选 A 正式立项）**：宿主文件写、CAS、WriteLease、新建/重命名/删除（HP-P3 `editing`）。
3. **`CORE-REQ-16a / 16b / 16c`（Q5 `A_SPLIT` 提请纳入 HP-P3）**：Session Context Window Token 遥测（`internal/window`）、ContextGraph + Experience 稳定 Host DTO、验证结论与恢复判断投影。
4. **`CORE-REQ-18`（Q5 `A_SPLIT` 新增提请纳入 HP-P3）**：原子、有界双侧 Git Diff 内容对（解锁 IDE 全文件 Monaco Diff）。
5. **D4-1 `config.debug` 路径确认**：确认带调试启动意图归属 HP-P4 `agent_debug`（Desktop 在此之前按受登记过渡边界/延后迁移策略守护 D4-1，绝不静默剥离）。

## 5. 维护规则

- 新需求先在本表登记（ID、来源、触发、Desktop 当前做法），再到工作区 `TODO.md` 写一行指向本文；不再新开第四处。
- 状态严格区分“已冻结设计”“已批准”“工程自验”“独立验收通过”“已发布”，必须附精确 Commit / 报告路径。
- Core 交付契约并独立验收后，由 Desktop 在真实 Core 环境下验收产品 UI 行为（HP-22 / HP-23）。

## 6. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-12-01（初稿 `48a60a2`） | 建立：合并 `CORE-REQ-01`–`15`，新增 `CORE-REQ-16`、`17` |
| 2026-12-01（Neon 审核后定稿） | 同步 Core HP-P1C 最新提交 `a407069`/`dd0dbc8`（干净树、工程自验未独审、HP-P2 HOLD）；记录 Q2/Q4/Q5 裁决：`CORE-REQ-02` 写入正式向 Core 立项，`CORE-REQ-16` 拆为 `16a/16b/16c`，新增 `CORE-REQ-18`（原子双侧 Git Diff 内容对）；登记 D4-1 `config.debug` 与 2 处前端隐性 Core 耦合 |
| 2026-12-02（DT-07 Batch 1） | 新增 `CORE-REQ-19`（`CP-F05` 准入核实结论 BLOCKED_BY_CORE）；记录 HP-P1C 验收修复候选 `36ed3da` 已推 `origin`，但未在 Core 仓库找到正式独立 PASS 记录，`DT-04.0` 仍未启动 |
| 2026-12-02（HB-S08 Round 2 Remediation） | 新增 `DT04-CR-17`（忠实 Hub Retry 需 Core 持久化/复放 `HostIntentLimits`；关联 `HB-D14`、`SR-08`） |
| 2026-12-03（HB-S08 Round 3 Remediation） | 新增 `DT04-CR-18`（`lcx.Options.DeferScheduler` + `Engine.StartScheduler`，解决 `lcx.Open` 返回前无条件启动调度器边界；关联 Round 3 工作包 A3） |
| 2026-12-03（HB-S08 Round 4 Remediation） | 同步 Sol Round 3 `R3-SOL-03` 实证（`scheduler-failed-open.review.go.txt`），将 `DT04-CR-18` 状态更新为 P1 Core Blocker（`BLOCKED_BY_CORE_DT04_CR18`），不再标记为非阻塞 P2 |
| 2026-12-03（HB-S08 Round 5 Remediation，工作包 D） | 新增 `DT04-CR-19`（破坏性清理缺目标身份 CAS；`planCleanup` 对 local 目标忽略 `Discard`；Desktop 在派发前拒绝不可证明的破坏路径并登记真实限制） |
