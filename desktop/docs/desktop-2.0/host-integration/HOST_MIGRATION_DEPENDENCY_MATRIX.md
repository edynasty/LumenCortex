# Host 迁移依赖矩阵与实施切片（DT-04 / DT-05）

> 状态：DESIGN_COMPLETE（2026-12-01）；**未实施，未获实施授权**。本文接在 [BASELINE.md](BASELINE.md) 与 [ADAPTER_MIGRATION.md](ADAPTER_MIGRATION.md) 之后，把 Desktop 的 191 个绑定按 Core 冻结的 Host Contract 阶段拆成可执行的 Desktop 切片。逐绑定的语义分组与阶段**以 Core 的覆盖矩阵为准**（`wt/core-host-desktop-baseline-design/docs/reports/host-desktop-baseline-20261201/DESKTOP_CONTRACT_COVERAGE_MATRIX.{md,json}`，Core 编写，**未提交、待批准**）；本文不复制 191 行，只写 Desktop 一侧的切片、前置条件与验收。

## 1. 输入的状态

| 输入 | 状态 | 本文怎样用 |
|---|---|---|
| ADR-0026 + 24 项 HP 决策（`DESIGN_DECISION_REGISTER.frozen.json`） | FROZEN | 方向与阶段归属的约束 |
| Host v1：`hostapi` / `hostclient` / `host`（Core `65ad445`、`6a826de`），25 个方法 | 实施者自验证（Core 门禁 gofmt/build/vet/contract 6/embedded 24/race 通过，见 Core `HOST_CONTRACT_V1_COMPATIBILITY_RESULTS.md`）；**未独立审核** | 设计切片；不接入生产 |
| Core 基线补充 HB-S01–S08、HP-P1C、覆盖矩阵、HB-RC3 根因 | Core 文档 worktree 未提交；`SHA256SUMS` 18/18 | 待批准输入 |
| Desktop 基线 `5721539` 的 fixtures | Desktop 自有，独立复核 VERIFIED（HBR-01–10） | 每个切片的验收 |

ADAPTER_MIGRATION.md §1 写"HP-P0 未冻结"，那是 2026-12-01 早些时候的事实。现在 P0 已冻结，但 P1 实现还未独立审核，所以"按冻结契约改绑定"的前提仍未满足：**冻结的是契约，没有通过审核的是实现**。

## 2. 计数（来自 Core 覆盖矩阵）

| 状态 | 绑定数 | 含义 | Desktop 切片 |
|---|---:|---|---|
| MAPPED_NEEDS_PARITY | 8 | v1 方法覆盖该用例，需证明与旧绑定行为一致 | DT-04b |
| PARTIAL | 14 | v1 只覆盖一部分（缺约束、缺子树、缺投影） | DT-04c（等 HP-P1C） |
| GAP | 157 | v1 没有；分到 P1C / P2 / P3 / P4 | DT-04c / DT-05 |
| RESOURCE_MIGRATION | 5 | 终端：资源所有权迁移（HP-16） | DT-05（P4） |
| DESKTOP_ONLY | 7 | 原生窗口、菜单、文件框，永远归 Desktop | 不迁移 |

按阶段（全部 / 有生产调用）：DESKTOP 7/7、HP-P1 8/8、HP-P1C 20/16、HP-P2 25/22、HP-P3 65/61、HP-P4 66/63。14 个无生产调用的绑定只作兼容盘点，不为它们建 RPC，也不在本文删除。

## 3. 两份 Core 文档之间的冲突（迁移前必须由 Core 消除）

Desktop 在核对时发现 Core 自己的两份文档对同一绑定给出不同映射。按 HP-23 Core 是契约权威，Desktop 不选边，**在 Core 给出单一答案前，这些绑定不迁移**：

| 绑定 | `DESKTOP_INTEGRATION_HANDOFF.md`（Core `e1b169e`） | Core 基线补充 | 若按 handoff 迁移的后果 |
|---|---|---|---|
| `AcceptCheck`、`GetSessionChecks` 的批准 | → `checks.get` / `checks.approve` | HB-S04：`checks.approve` 是**项目检查集**批准（`Engine.ApproveChecks`），不是会话检查结果的接受（`Engine.AcceptCheck`）；`check_result` 组 GAP，P1C | 用户点"接受这项检查"实际批准了整个项目检查集：权限语义改变 |
| `StartAgent`、`ContinueAgent` | → `execution.start` | HB-S03：v1 start 不接受 MaxSteps、MaxToolCallsPerStep、MaxTokens、Temperature、ToolDenylist、Delegation、Debug；`.lumencortex/tool-permissions.json` 未接入 | 丢失每次运行的约束；PERM-01 不再成立 |
| `CancelSubtree` | → `execution.cancel`（只取消根运行） | HB-S03：闲置父会话下仍在跑的子孙需要 subtree stop，P1C/P3 | Stop 按钮停不住子 Agent |
| `ApproveWorkflowGate` | 列为 not in v1 | `workflow_approval` GAP，P1C；actor 由宿主派生 | — |

这四行是 PERM-01、APR-01、SES-03 fixtures 会抓到的情况。Desktop 的处理：在 DT-04c 之前保持直连路径，不为"能编译"而接入 handoff 的映射。

## 4. 不变的迁移规则

1. **单一 owner。** Desktop `backend.Runtime` 仍然打开并持有唯一的 Engine 与 RunSupervisor；`host.NewEmbedded(host.Config{Engine, Supervisor, Principal, Grants})` 包在同一对对象上。不开第二个 Engine，不让 Host 与直连路径各持一份 Supervisor。
2. **已迁移的绑定不回退。** 某个绑定改经 `hostclient` 之后，Host 返回拒绝、`unsupported`、`RECONCILIATION_REQUIRED` 时，把它当结果交给页面（"不可用 / 需要重新读取"），**不**改调 `Engine` 直连方法。尚未迁移的绑定集中留在 `backend.Runtime`，有清单（本文 §5 每片的"仍直连"列），HP-P5 前清零。
3. **页面类型先不动。** 第一轮替换只发生在 `lib/bridge.ts` 之下（Go 适配层）。`frontend/src/types.ts` 的展示模型保留；页面 DTO 改为契约投影是之后一次有意的基线更新（`-update-host-baseline`，评审看 diff）。
4. **能力门控。** 页面按 `Capability(name).Usable()` 显示操作，`supported / available / permitted` 分开写；不可用写原因，不隐藏成"没有这个功能"。
5. **错误按码。** 迁移过的绑定按 `hostapi.CodeOf(err)` 分类；`lib/core-errors.json` 的文本匹配只留给未迁移绑定，随迁移逐行删除（M-05）。
6. **旧证据不改。** `wails-binding-baseline.json`（5721539 / Core 6180347）与原 fixtures 保留为历史基线；新 Core 参照得到的新基线另存一份，差异逐项评审。不得为了变绿重新生成旧基线。
7. **不计入通过的东西。** Vitest 的 bridge 替身、Playwright 的整壳替身、Core 自己的 `host` 测试，都不是"Desktop 经 Host 的真实行为"证据；只有 Desktop Go fixtures 走真实 `host.Embedded` + 真实 Core + SQLite 才算。

## 5. 切片

| 切片 | 内容 | 前置条件 | 仍直连 | 验收（风险驱动，不跑全量） | 停止条件 |
|---|---|---|---|---|---|
| **DT-04.0 准入** | 无代码。核对三件事并记账：P1 独立审核结论（精确 `6a826de` 或其修复）；Owner 对 HB-S01–S08 / HP-P1C 的批准；Desktop 本地 Core 参照的选择（§6） | — | 全部 | 记录在 [../DESKTOP_DECISION_REGISTER.md](../DESKTOP_DECISION_REGISTER.md) | 任一项未满足即不开 DT-04a |
| **DT-04a Core 参照切到 RC3 系** | 本地 Core 从 `6180347` 换到 Host 候选（RC3 `d0e631d` 之上）。处理 HB-RC3-01–05：按 Core 根因结论逐项改 Desktop（见 §6 表）；保留每个旧断言的负例 | DT-04.0；Owner 批准 HB-RC3-03 的消息序列改变为有意语义 | 全部 | `go test ./...`（经 `with-local-core.sh` 指向精确候选 SHA）；`host_baseline_*` 全部；15 个漂移绑定的页面消费者 Vitest；`tsc --noEmit` | 4 个旧失败与 15 个漂移逐项有结论（改 Desktop / 保留负例 / 报 Core），新基线评审通过 |
| **DT-04b 8 个已映射绑定** | `ListSessions`、`GetSession`、`CreateSession`、`UpdateSessionUI`、`GetSubagentTree`、`Plugins`、`ReadWorkspaceFile`、`SessionReadWorkspaceFile` 改经 `hostclient` → `host.Embedded` | DT-04a；P1 独立审核 PASS | 其余 183 | WS-01、SES-01 fixtures 原样通过；`[]` vs `null`、标题、修订、`contentOmitted`、符号链接拒绝；把 Host 方法 grant 撤掉时页面显示"不可用"而**不**回落直连（负例） | 8 个绑定零直连调用（源码扫描测试）；fixtures 全绿 |
| **DT-04c P1C 组** | `workspace_view`、`session_delete`、`message_history`、`start_run`、`stop_run`、`workflow_approval`、`check_result`、`tool_policy`、`task_view`、`session_events`；删除三处 `"desktop-user"`（M-11）；类型化 workflow summary（M-12）；这些绑定的错误改按码（M-05） | Core HP-P1C 实施并独立审核 | P2–P4 组 | SES-02/03/04、APR-01、PERM-01/02、TAB-01 原样通过；HB-UNK-01 的新断言（若 Owner 批准）；事件 tracker：`MarkApplied` 只在 UI 状态更新后，gap / 过期 / 未知 required 事件转只读并重建 | P1C 组零直连；§3 四行冲突消除 |
| **DT-05a Daemon 传输（HP-P2）** | 只换 `Transport`：同一 `hostclient` 走 UDS；单工作区 attach / detach；LIFE-02 的 Daemon 目标变体（退出不停运行）；退出文案；凭证交给宿主（M-07）；配置单写者（M-08） | Core HP-P2 实施并审核；Owner 批准 Daemon profile | P3/P4 组 | 同一组 fixtures 加 Daemon 列；真实进程断开 / kill / 重连；准入前断开不执行 | P2 组零直连；Daemon profile 下 legacy backend 不可达 |
| **DT-05b 多工作区与任务（HP-P3）** | 多工作区切换（LIFE-01 Daemon 变体）、Hub、Task State 编辑 / 结案、proposal、子任务控制、Git / 工作树、文件导航、认知投影（`CORE-REQ-16`）、技能 | Core HP-P3 | P4 组 | 两个工作区同一 Daemon，旧 run / epoch 不变；HB-RC3-04/05 定向 | P3 组零直连 |
| **DT-05c 资源（HP-P4）** | PTY（M-13，保留 8 个上限、offset / generation、输入不重放）、LSP / DAP（M-10）、Notebook / Eval（M-09）、MCP、插件管理与声明式贡献（M-14，DT-06） | Core HP-P4 | 无 | Tab 关闭仍零写调用（TAB-01）；资源关闭与 Tab 关闭分开；DAP 失联不自动继续 | 全部 Core 依赖行有契约用例或批准下线 |
| **DT-08 切换（HP-P5）** | 默认 Daemon Client；删除 `backend.Runtime` 的 Engine 直连；旧打包 App → 新 Daemon 的兼容；一次完整 L4 | 全部上游 | 无 | 按 lc-testing 与 HP-22 的一次完整门禁 | 零 Runtime / DB / 配置旁路 |

## 6. DT-04a 的逐项处理（依据 Core `HB_RC3_ROOT_CAUSE.md`）

| ID | Core 结论 | Desktop 处理（DT-04a） | 需要 Owner？ |
|---|---|---|---|
| HB-RC3-01 | 公共边界兼容缺口（TaskBounds、TaskMark、Notifications、`Gate.MarshalJSON` 修正等），不是 Core 回归 | 旧基线保留；新基线逐字段评审；页面消费者对新增字段宽容读取，未知值保守显示；不在 Desktop 吸收为"契约" | 否 |
| HB-RC3-02 | 配置 Schema 有意演进 | Desktop 镜像从 Core canonical source 同步（字节相同），不手工分叉；保留"不同即失败"的身份测试 | 否 |
| HB-RC3-03 | RC3 恢复时追加 `role=user` 的 runtime notice（`OriginRuntimeNotice`），有意 | 断言改为 RC3 的六行序列并区分 notice 与真实用户输入；页面把 runtime notice 显示为系统提示而不是"你说的话" | **是**：这是用户可见的对话内容变化 |
| HB-RC3-04 | 任务结果首次投递改为带 `TaskResultHeader` 的 runtime notice；结果没丢 | 过滤条件同时接受旧 `task_result` 与新 header；保留"恰好一次" | 否 |
| HB-RC3-05 | RC3 对缺少可信 launch authority 的子执行直接启动 fail-closed | 保留"直接 Start 被拒且无副作用"为负例；Desktop 不再提供该重启入口，改为 P3 的正式子任务控制 | 否（安全方向收紧） |

## 7. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-12-01 | 建立：8 / 14 / 157 / 5 / 7 的切片归属、四条 Core 文档冲突、DT-04.0–DT-08 切片与停止条件、HB-RC3 逐项处理 |
