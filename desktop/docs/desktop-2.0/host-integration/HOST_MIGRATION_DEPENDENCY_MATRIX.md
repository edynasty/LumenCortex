# Host 迁移依赖矩阵与实施切片（DT-04 / DT-05 / DT-08）

> 状态：**DESIGN_FINALIZED / NOT_IMPLEMENTED**（2026-12-01，经 Gemini Neon 独立审核 `9a2ad98` 与总体规划者裁决修订；**尚未获生产代码实施授权，未改动任何 Go/TS 生产代码**）。本文接在 [BASELINE.md](BASELINE.md) 与 [ADAPTER_MIGRATION.md](ADAPTER_MIGRATION.md) 之后，把 Desktop 的 191 个绑定按 Core 冻结的 Host Contract 阶段拆成可执行的 Desktop 切片。逐绑定的语义分组与阶段**以 Core 经独立验收的覆盖矩阵为准**；本文不复制 191 行，只规定 Desktop 侧切片、安全红线、前置准入与验收门禁。

## 1. 输入的精确状态（2026-12-01 19:39 +08:00 核实）

| 输入 | 精确版本与位置 | 状态 | 本文怎样用 |
|---|---|---|---|
| ADR-0026 + HP-01–HP-24 | Core `DESIGN_DECISION_REGISTER.frozen.json` | **`FROZEN`** | 长期架构边界与阶段归属约束 |
| Core 基线补充 `HB-S01`–`S08` & `HP-P1C` C1–C5 | `host-platform-p1c-owner-approval-2026-12-01.md` | **`OWNER_APPROVED`**（2026-12-01） | 明确 P1C 覆盖范围、HB-UNK-01 与错误语义方向 |
| Core HP-P1 历史候选 | `feat/core-host-contract-v1` @ `6a826de` / `e1b169e`（25 方法） | 独立审核 **`REVISE_REQUIRED`**（`HP1-F01`–`F11`） | 历史参照，不作为接入基线 |
| **Core HP-P1C 最新提交实现** | `feat/core-host-contract-v1`（`wt/core-host-contract-v1`，**工作树已干净且已推 `origin`**）：生产提交 **`a407069261f6ade820cdcf58fcdd3547ece8dad2`**（tree `0e9399c7…`）、工程交接提交 **`dd0dbc8bb358d57ad3c6dc50be9d46ebe826ae9d`**（tree `34ed75af…`）；保留 v1.0 25 方法 + 新增 v1.1 18 方法（`hostapi/schema/host-api-v1.1.json`，合计 43 方法） | **工程自验候选（`NOT_INDEPENDENTLY_ACCEPTED`）**；证据 `bench/evidence/host-contract-v1-p1c-20261201/`；Desktop Adapter 验证 `NOT_RUN` | 用于核对切片边界；**未独立验收前严禁启动 `DT-04a` 代码实施** |
| **Core HP-P1C 独立验收与整改（2026-12-02 核实）** | 独立验收 `bench/evidence/host-contract-p1c-independent-acceptance-20261201/` 对 `dd0dbc8`：**`REVISE_REQUIRED`**（新 P1/P2 各 1，`HP1-F05` 重开），HP-P2 维持 `HOLD`；整改 `dd0dbc8..36ed3da`（tree `add6e1ef…`，已推 `origin`），交接 `bench/evidence/host-contract-p1c-final-remediation-20261201/` | **整改待复核（`NOT_INDEPENDENTLY_ACCEPTED`）** | `DT-04.0` ① 仍未满足；以复核 PASS 后的精确 SHA 为准 |
| **Core HP-P2–P5 / Daemon** | — | **`HOLD` / 未授权** | **不得提前视为可用**；不实施、不宣称通过 |
| Core 正式发布 Tag | `v0.1.4`（`42ee2342`） | **唯一已发布版本** | Desktop `go.mod` 当前钉住版本 |
| Desktop 生产基线 `5721539` & fixtures | `feat/desktop-2.0-host-baseline` | 独立复核 **`VERIFIED`**（`HBR-01`–`10`） | 每个迁移切片的真实 Core 回归基准 |

**与历史基线文档的说明**：`ADAPTER_MIGRATION.md` §1 曾写“HP-P0 未冻结”，那是 2026-12-01 早些时候的历史快照。当前 HP-P0 已冻结、HP-P1C 工程候选已提交至干净工作树，但**尚未完成独立验收**，因此 `DT-04a` 的代码准入条件仍未满足。

## 2. 绑定计数基线（来源：Core 覆盖矩阵）

| 状态 | 绑定数 | 含义 | Desktop 切片 |
|---|---:|---|---|
| `MAPPED_NEEDS_PARITY` | 8 | Host v1.0 覆盖该用例，需证明与旧绑定行为一致 | `DT-04b` |
| `PARTIAL` | 14 | v1.0 仅覆盖部分语义，由 HP-P1C v1.1 补齐或后置 | `DT-04c`（待 HP-P1C 独审通过） |
| `GAP` | 157 | v1.0 未覆盖，分属 P1C / P2 / P3 / P4 | `DT-04c` / `DT-05` |
| `RESOURCE_MIGRATION` | 5 | 终端 PTY 资源所有权迁移（HP-16） | `DT-05c`（HP-P4） |
| `DESKTOP_ONLY` | 7 | 原生窗口、菜单、文件框，永久归 Desktop | 不迁移 |

按阶段基线计数（全部 / 有生产调用）：`DESKTOP` 7/7、`HP-P1` 8/8、`HP-P1C` 20/16、`HP-P2` 25/22、`HP-P3` 65/61、`HP-P4` 66/63。14 个无生产调用绑定仅作兼容盘点，不新建 RPC，也不在本文删除。`DT-04.0` 准入核查时，以独立验收通过后的最新 `host-api-v1.1.json` 与 Core 覆盖矩阵核对精确逐项列表。

## 3. 历史 Handoff 映射偏差校正与阶段归属核定（修订 `DT-NEON-F04`）

初稿曾将下表笼统称为“四条 Core 文档冲突”，经核查源码与 Core 覆盖矩阵后，准确区分为**历史 handoff 映射偏差**、**预期 P1C 补齐项**与**阶段错配校正**：

| 绑定 | 历史 `DESKTOP_INTEGRATION_HANDOFF.md`（`e1b169e`） | 权威覆盖矩阵 / HP-P1C 真实语义 | 分类与 Desktop 正确处置 |
|---|---|---|---|
| `AcceptCheck`、`GetSessionChecks` 批准 | 误映射至 `checks.get` / `checks.approve` | `checks.approve` 是项目检查集批准（`Engine.ApproveChecks`），非会话检查结果接受（`Engine.AcceptCheck`）；HP-P1C `C3` 按 `HB-S04` 独立提供 `check_result` | **历史映射偏差（已由 P1C 收口）**：仅在 `DT-04c` 经独立验收的 `check_result` 方法迁移，绝不接入 `checks.approve` |
| `StartAgent`、`ContinueAgent` | 误映射至仅含基本字段的 v1.0 `execution.start` | HP-P1C `C2` 按 `HB-S03` 补齐运行约束与工具权限（`PERM-01`），但**明确将 `Debug` 排除至 HP-P4** 且禁止静默剥离 | **历史映射偏差 + Debug 边界缺口（`DT-NEON-F01`）**：必须严格执行 §4 规则 2a，绝不静默丢弃 `config.debug` |
| `CancelSubtree` | 误映射至只停根运行的 `execution.cancel` | HP-P1C `C2` 按 `HB-S03` 补齐闲置父会话下子孙运行的子树停止能力 | **历史映射偏差（已由 P1C 收口）**：在 `DT-04c` 经子树停止契约迁移并由 `SES-03` 验证 |
| `ApproveWorkflowGate` | 已正确标为 `not in v1`（并非文档冲突） | 属 `workflow_approval` 组，HP-P1C `C3` 补齐，actor 由宿主派生 | **预期 P1C 补齐项**：在 `DT-04c` 迁移并删除该处 `"desktop-user"` |
| **`ResolveThread`（`app.go:346`）** | 原 DT 初稿误将其 `"desktop-user"` 归入 `DT-04c` | Core 覆盖矩阵（`DESKTOP_CONTRACT_COVERAGE_MATRIX.md:37`）与 `HB-S04` 明确归属 **HP-P3 `task_edit`**，不在 HP-P1C 内 | **阶段归属校正（`DT-NEON-F04`）**：`DT-04c` 只删除 2 处 `"desktop-user"`（`ApproveWorkflowGate`、`AcceptCheck`）；**`ResolveThread` 的 actor 迁移正式归入 `DT-05b`（HP-P3）** |

## 4. 不变的迁移规则与安全红线（含 `DT-NEON-F01` 闭环）

1. **单一 owner。** Embedded 期间，Desktop `backend.Runtime` 仍打开并持有唯一的 `*lcx.Engine` 与 `*lcx.RunSupervisor`；`host.NewEmbedded(host.Config{Engine, Supervisor, Principal, Grants})` 包在同一对对象上。绝不开第二个 Engine，绝不让 Host 与直连路径各持一份 Supervisor。
2. **禁止失败回落 + 受登记的受信 Embedded 过渡清单（`directAllowlist`）。**
   - 任一绑定一旦迁移走 `hostclient`，当 Host 返回拒绝、`UNSUPPORTED`、`PERMISSION_DENIED`、`RECONCILIATION_REQUIRED` 或任何错误时，必须把该结果如实交给页面，**严禁在 Host 拒绝或失败后回落（fallback）到直连 `Engine`/`RunSupervisor`**。
   - 迁移完成前尚未迁走的高阶段/受限绑定，必须集中登记在 Go 代码中的一份机器可校验清单 **`directAllowlist`**（每条记录绑定名、归属阶段、预期清零切片、允许触发前置条件），由源码扫描/单测强校验；清单外任何直连 Runtime 调用均使测试失败。
   - **Daemon profile 零 Runtime 旁路红线**：在 Daemon 模式下，`backend.Runtime` 严禁存在任何直接调用 `*lcx.Engine`、`*lcx.RunSupervisor`、直读本地 Core SQLite 或直写宿主配置/凭证的旁路；未覆盖的高阶段能力必须经能力门控或 Host 显式返回 `UNSUPPORTED`，绝不偷偷启动或借用本地 Embedded Runtime。
2a. **D4-1 Agent Debug 迁移安全边界（强制关闭 `DT-NEON-F01`）。**
   - 源码事实：Desktop 当前在 `frontend/src/lib/agent-pause-points.ts:15-33, 185-216` 对每次 `StartAgent`/`ContinueAgent` 经过 `withRunDebug` 注入 `config.debug`，并在 `internal/backend/runtime.go:81, 440-459` 构造 `lcx.AgentDebugConfig`。Core HP-P1C `C2` 明确排除 `Debug`（延至 HP-P4）并禁止静默剥离。
   - **四项硬规则**：
     1. **严禁静默丢弃 `config.debug`**：无论是前端移除、Go Adapter 忽略还是 Host 静默吞掉 `config.debug`，均视为阻塞级功能破坏。
     2. **事前确定性分离判定**：进入 `DT-04c` 前，必须通过调用链核查与 Go/TS 测试证明能否**在发起调用之前**确定性区分“无调试意图的普通 Start/Continue”（未启用任何 pause point / stepping 且显式无 `debug` 载荷）与“携带调试意图的 Start/Continue”。路由判定必须纯粹由调用前输入意图决定，**绝不允许先调 Host 被拒后再回落直连**。
     3. **二选一安全过渡方案**：
        - **方案 I（可安全确定性分离时）**：普通 `Start/Continue` 经 `hostclient` 迁移；带 `debug` 意图的 `Start/Continue` 在 `directAllowlist` 中明确登记为受信 Embedded 过渡边界 **`P4_DEFERRED_DEBUG_START`**（直接走受信 Embedded 路径，不先调 Host），并补齐双向回归测试：① 启用断点/暂停点时 D4-1 仍正常暂停；② 普通请求走 Host 且撤销 grant 时只报错不回落直连。
        - **方案 II（无法安全分离时）**：**宁可延后整个 `start_run`（`StartAgent` / `ContinueAgent`）用例迁移**，将其整体保留在 `directAllowlist` 直至 Core 覆盖调试启动意图或进入 HP-P4，绝不为追求形式迁移率牺牲 D4-1 正确性。
     4. **Daemon profile 下的调试红线**：Daemon 模式下绝不允许通过 Embedded Runtime 旁路执行带调试的启动；在 Core HP-P4 `agent_debug` 交付前，若用户在 Daemon 模式下携带调试意图发起运行，由能力快照与 Host 显式返回 `UNSUPPORTED` 并告知“当前 Daemon 契约版本尚不支持 Agent 执行调试（待 HP-P4）”，绝不静默降级为无调试运行。
3. **页面展示类型先不动。** 第一轮替换只发生在 `lib/bridge.ts` 之下（Go 适配层）。`frontend/src/types.ts` 展示模型保持稳定；页面 DTO 切为契约投影须作为后续显式基线更新（`-update-host-baseline`，逐字段评审 diff）。
4. **动态能力门控（消除永久缓存 — `DT-NEON-F10`）。** 页面按 `Capability(name).Usable()` 区分 `supported / available / permitted`，不可用写明确原因；在 `DT-04b`/`04c` 中将 `frontend/src/lib/execution-capability.ts:11-39` 的进程级永久缓存替换为随 Host 能力快照与工作区切换刷新的显式探测，并登记 `agent-pause-points.ts:59-72` 硬编码枚举与 Core 稳定事件名的对齐核查。
5. **错误按码。** 已迁移绑定按 `hostapi.CodeOf(err)` 分类；`lib/core-errors.json` 文本匹配仅留给尚未迁移的绑定，随迁移逐行清理（M-05）。
6. **历史证据不可篡改。** `wails-binding-baseline.json`（`5721539` / Core `6180347`）与原 fixtures 永久保留；新 Core 参照产生的新基线另存对照、逐项评审，严禁为变绿覆写旧基线。
7. **真实 Core 证据准绳（Desktop D-L3）。** Vitest 的 bridge mock、Playwright 的 `visual/app-stub.ts` 与 Core 自跑测试均不等于“Desktop 经 Host 的真实集成证据”；只有 Desktop Go fixtures 走真实 `host.Embedded`（或 Daemon）+ 真实 Core + SQLite + 受影响打包探针才构成 D-L3 通过证据。
8. **开发联调准入与正式发版解耦（Q2 `A_WITH_REVISION` / `DT-DR-05`）。**
   - `DT-04a`–`DT-04c` 的开发联调准入条件 = **Core HP-P1C 独立验收 PASS 且工作树干净的精确 Commit SHA**（经 `scripts/with-local-core.sh` 在隔离开发分支指向该 SHA），**无需等待 Core 正式发版**。
   - 正式 `go.mod` 与产品发布仍严格遵守 Owner 统一产品版本规则：Core 发布正式 SemVer Tag（`CORE-REQ-01`）并获发布授权前，`go.mod` 维持 `v0.1.4`，不提交 `replace`，不发布。

## 5. 实施切片（`DT-04.0`–`DT-08`）

| 切片 | 内容 | 前置准入条件 | 仍在 `directAllowlist` | 验收（Desktop D-L3 / D-L4 风险驱动） | 停止条件 |
|---|---|---|---|---|---|
| **`DT-04.0` 准入门禁** | 无生产代码。核对四件事并登记：① Core HP-P1C 独立验收 PASS 报告与干净精确 Commit SHA（当前 `a407069`/`dd0dbc8` 尚待独审）；② 核对 `host-api-v1.1.json` 覆盖矩阵与 `directAllowlist` 初始表；③ 确定 D4-1 `config.debug` 方案 I / 方案 II 判定；④ Owner 确认 `HB-RC3-03` 用户可见消息变化 | Core HP-P1C 独立审核 PASS | 全部（184 非 DESKTOP 绑定） | 写入 [../DESKTOP_DECISION_REGISTER.md](../DESKTOP_DECISION_REGISTER.md) 与 `ADAPTER_MIGRATION.md` | 任一准入项未满足即**绝不开工 `DT-04a`** |
| **`DT-04a` Core 参照切换至 HP-P1C 精确 Commit** | 经 `scripts/with-local-core.sh` 将隔离分支本地 Core 从 `6180347` 切至经独审的 HP-P1C 精确 Commit SHA。逐项处理 `HB-RC3-01`–`05`（见 §6），保留旧断言负例；`go.mod` 保持 `v0.1.4` | `DT-04.0` 全过；`HB-RC3-03` 获签核 | 全部 | **D-L3**：`go test ./...`（指向精确 SHA）；`TestHostBaseline*` 全部；15 漂移绑定消费者定向 Vitest；`tsc --noEmit` | 4 项旧差异与 15 处漂移逐项闭环，新基线 diff 经评审通过 |
| **`DT-04b` 首批 8 个已映射绑定** | `ListSessions`、`GetSession`、`CreateSession`、`UpdateSessionUI`、`GetSubagentTree`、`Plugins`、`ReadWorkspaceFile`、`SessionReadWorkspaceFile` 经 `hostclient` → `host.Embedded`；开始替换 `execution-capability.ts` 永久缓存 | `DT-04a` PASS | 其余非 DESKTOP 绑定 | **D-L3**：`WS-01`、`SES-01` fixtures 原样通过；`[]` vs `null`、修订、`contentOmitted`、符号链接拒绝；**撤权负例**：撤掉 Host grant 时 UI 诚实报错且**零回落直连**；静态扫描证明 8 绑定零直连 | 8 绑定移出 `directAllowlist`；fixtures + 撤权负例全绿；与 `DT-04a` 合并完成 1 次工作包级独审 |
| **`DT-04c` HP-P1C 组** | 迁移 `workspace_view`、`session_delete`、`message_history`、`stop_run`（含 `CancelSubtree`）、`workflow_approval`、`check_result`、`tool_policy`、`task_view`、`session_events`；按规则 2a 处理 `start_run`（含 `P4_DEFERRED_DEBUG_START` 或整体延后）；删除 **2 处** `"desktop-user"`（`ApproveWorkflowGate`、`AcceptCheck`，`ResolveThread` 归 `DT-05b`）；类型化 workflow summary（M-12）；已迁移绑定错误改按码（M-05）；接入 `HB-UNK-01` | `DT-04b` PASS；Core HP-P1C 独审 PASS | P2–P4 组 + 视方案登记的 `P4_DEFERRED_DEBUG_START`（或整个 `start_run`） | **D-L3**：`SES-02/03/04`、`APR-01`、`PERM-01/02`、`TAB-01` 与 `HB-UNK-01` 原样通过；D4-1 断点与普通请求撤权双向负例；事件 tracker：`MarkApplied` 仅在 UI 状态更新后，gap / 过期 / 未知 required 事件转只读重建；静态校验仅允许 `directAllowlist` 内直连 | P1C 覆盖组（按规则 2a 界定）零未登记直连；`DT-04c` 里程碑独审 PASS |
| **`DT-05a` Daemon 传输（HP-P2）** | 仅换 `Transport`：同一 `hostclient` 走 UDS；单工作区 attach / detach；`LIFE-02` Daemon 变体（退出不停运行）与退出文案；凭证交宿主（M-07）；配置单写者（M-08）；**Daemon profile 零 Runtime 旁路**（未覆能力如 D4-1 debug 返回显式 `UNSUPPORTED`） | Core HP-P2 解除 `HOLD`、独立验收 PASS 且获授权 | Embedded 仍按阶段保留；**Daemon profile 零直连** | **D-L3**：原 fixtures 增 Daemon 列；真实进程断连 / kill / 重连；准入前断连不执行；Daemon profile 静态 + 运行时零 Runtime 旁路校验 | Daemon 模式下 legacy backend 不可达；里程碑独审 PASS |
| **`DT-05b` 多工作区、任务与认知（HP-P3）** | 多工作区切换（`LIFE-01` Daemon 变体）、Hub、Task State 编辑与结案（**正式迁移 `ResolveThread` actor，删除第 3 处 `"desktop-user"`**）、proposal、子任务控制、Git / 工作树（含 `CORE-REQ-18` 解锁 IDE 全文件 Monaco Diff）、文件读写（`CORE-REQ-02`）、文件导航、认知投影（`CORE-REQ-16a/b/c`）、技能 | Core HP-P3 独立验收 PASS | P4 组 | **D-L3**：双工作区共用单 Daemon，旧 run/epoch 不变；`ResolveThread` 宿主派生 actor 验证；`HB-RC3-04/05` 定向 | P3 组零直连，`ResolveThread` `"desktop-user"` 清零 |
| **`DT-05c` 后台资源、调试与插件（HP-P4）** | PTY（M-13，8 终端上限、offset/generation、输入不重放）、LSP / DAP（M-10）、**D4-1 `agent_debug` 正式迁入 Host 并清零 `P4_DEFERRED_DEBUG_START`**、Notebook / Eval（M-09）、MCP、插件管理与声明式贡献（M-14 / `DT-06`） | Core HP-P4 独立验收 PASS | **无（清零）** | **D-L3**：`TAB-01` 关 Tab 仍零写调用；资源关闭与 Tab 关闭分离；DAP 失联不自动续跑；D4-1 经 Host/Daemon 断点端到端通过 | `directAllowlist` 彻底清零；全部依赖行闭环或获批准下线 |
| **`DT-08` 正式切换与发布（HP-P5）** | 默认 Daemon Client；删除 `backend.Runtime` 全部 Engine 直连；`go.mod` 升级至正式发布的 Core SemVer Tag（`CORE-REQ-01`）；旧打包 App → 新 Daemon 兼容验证 | 全部上游通过 + Core 正式 SemVer 发布 + Owner 发布授权 | 无 | **D-L4**：`scripts/release-check.sh --mode release` + HP-22 独立验收 + 打包签名校验 + Owner MANUAL_UAT 清单一次走查 | 零 Runtime / DB / 配置旁路；正式发布签核通过 |

## 6. `DT-04a` 的逐项处理（依据 Core `HB_RC3_ROOT_CAUSE.md`）

| ID | Core 结论 | Desktop 处理（`DT-04a`） | 需要 Owner？ |
|---|---|---|---|
| `HB-RC3-01` | 公共边界兼容缺口（`TaskBounds`、`TaskMark`、`Notifications`、`Gate.MarshalJSON` 修正等），非 Core 回归 | 旧基线保留；新基线逐字段评审；页面消费者对新增字段宽容读取，未知值保守显示；不在 Desktop 吸收为“契约” | 否 |
| `HB-RC3-02` | 配置 Schema 有意演进 | Desktop 镜像从 Core canonical source 同步（字节一致），不手工分叉；保留“不同即失败”的身份测试 | 否 |
| `HB-RC3-03` | RC3 恢复时追加 `role=user` 的 runtime notice（`OriginRuntimeNotice`），有意设计 | 断言更新为 RC3 的六行序列并区分 notice 与真实用户输入；页面将 runtime notice 展示为系统提示而非“你说的话” | **是**（用户可见对话内容变化） |
| `HB-RC3-04` | 任务结果首次投递改为带 `TaskResultHeader` 的 runtime notice；结果未丢 | 过滤条件兼容旧 `task_result` 与新 header；保留“恰好一次”语义 | 否 |
| `HB-RC3-05` | RC3 对缺少可信 launch authority 的子执行直接启动 fail-closed | 保留“直接 Start 被拒且无副作用”为负例；Desktop 移除该重启入口，改走 HP-P3 正式子任务控制 | 否（安全收紧） |

## 7. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-12-01（初稿 `48a60a2`） | 建立：191 绑定切片归属、四条冲突、DT-04.0–DT-08 与 `HB-RC3` 处理 |
| 2026-12-01（Neon 审核后定稿） | 同步 Core HP-P1C 最新提交 `a407069`/`dd0dbc8`（干净树、未独审、HP-P2 HOLD）；关闭 `DT-NEON-F01`（D4-1 `config.debug` 严禁静默丢弃、事前分离/`P4_DEFERRED_DEBUG_START`/延后迁移、禁失败回落、Daemon 零旁路）与 `DT-NEON-F04`（§3 准确分类、`ResolveThread` actor 迁移移至 HP-P3 `DT-05b`）；落实 Q2 `A_WITH_REVISION`（独立验收精确 Commit 准入 vs 正式发版解耦）；改用 Desktop D-L3/D-L4 取代 Core `lc-testing` 引用 |
