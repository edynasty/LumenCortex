# 数据模型与持久化

Core 使用 SQLite 保存 Agent 执行状态和认知数据。数据库位于工作区状态目录，不应与项目源码混在一起。

<p align="center">
  <img src="../assets/architecture/persistence-data-flow.zh-CN.png" alt="SQLite WAL 0001–0056 与工作树持久化架构图" width="100%">
</p>

_关键实现锚点：ContextEpoch 迁移 `internal/migrate/sql/0056_context_base_seq.sql:1-8` · 纪元读写 `internal/session/context_epoch.go:60-107` · 重启失败关闭对账 `runtime/engine.go:686-706` · 展示思考隔离 `internal/session/display_thoughts.go:15-104`。_

## 受管目标（Home 库）

`goals` 绑定私有控制会话、不可变验收和授权修订。Continuous 复用同一 Episode 和会话。Watch 在同一事务推进游标并写去重收件箱，每个事件隔离为一个 Episode。会话开关不授予执行权。`goal_attempts` 保存唯一未结预留与单调递增的 Fence。原生 Run 证据、副作用核对和累计账本共同决定下一状态，客户端回执不能替代验收。副作用不明时阻止重放，Owner 核对只记录事实，不重新执行。见[受管 Goal 上限](agent-runtime.zh-CN.md#受管-goal-上限)。

## 待决卡片与 Routine（Home 库）

对带窗口或 Episode 子额度的 Routine，`routine_usage` 将每次尝试关联到授权、Episode 和原始 UTC 窗口。重开 Home、重新启用或换窗均不覆盖累计账本，不释放未核对额度。

卡片与工具结果一同暂存，只有安全收束后才开放回答。直接 Turn 存储 `awaiting_card`；Goal 以 `paused` 加原因 `awaiting_card` 持久化并投影为待决状态。决定和至多一个续跑意图同事务提交。直接续跑在原会话取得新 Fence 和 Epoch，不刷新额度。隐私撤回清除展示内容与选项决定。不可变提议、批准、启用分离，授权固定来源、范围、验收和全生命周期上限。通知按事件和渠道修订单独投递，发送不明不重做业务迁移。

## 派活账本（0046–0047）

0046 在 Home 分开保存工单、执行授权、唯一派活、等待、指令、回执、事件、发件箱和预留。0047 在 Target 以 Home 实例及派活 ID 守住唯一票据，先记副作用阶段，再确认执行与结果。中断后只认相同身份的证据；先于启动到达的取消也留下墓碑。Home 确认后重送 ACK 不重复结算。含记录时降级保护保留防重放依据。

`dispatchCapacity` 仅在 $S_a<L_a$ 且各维度 $Q_d\le L_d-S_d$ 时准入下一次尝试。$S$ 为已结算量，$L$ 为批准上限，$Q$ 为工单最大值，$a$ 表示尝试次数，$d$ 为逻辑请求次数、工具次数、活跃毫秒。Routine 的单次和窗口额度分别检查，新 Episode 还须符合窗口次数上限。Home 结算后复核唯一交接，条件预留和正式持有不重复扣减。`Store.ClaimDispatch` 取 Unix 毫秒截止 $D=\min(D_{goal},D_{order},D_{authority},start+Q_{ms})$，无授权截止时省去该项。`settleDispatchBudget` 只加一次实测量 $E_d$；用量或清理不明时冻结 $U_d=\max(0,Q_d-E_d)$，即使差额为零也阻止新准入。无副作用的未执行准入不消耗尝试。OMP 必须显式同意外部降级，两个次数上限为零不代表实际用量为零，也不限制上游计费。

`CaptureDispatchBaseline` / `MeasureDispatchChanges` 对比 HEAD、索引和磁盘（含忽略文件）。变化路径去重为 $P$，每个 $p$ 取发生变化的各层中旧、新镜像大小之和的最大值 $s_p$（缺失按零）。文件数 $|P|$、变更字节 $\sum s_p$、带帧补丁字节 $\sum (17+|p|_{bytes}+s_p)$ 分别不得超过上限。帧含两个 64 位长度和以 NUL 结尾的路径，不是文本 diff 大小。各路径必须命中批准路径或其子路径。HEAD 改变、证据不完整或超限均不能通过。事后计量并非沙箱。

**已实现：Slice A（0051、Host 1.21）。** [ADR-0030 §2.1](../adr/0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md) 将物理计量与交付分开。`repository.MeasureDispatchWitness` 对照已批准基线 $H_0$ 和最终检出分类变更。`repository.SealCandidateTree` 用隔离索引构造提交 $C$，逐项核对字面路径、模式和 Blob ID（含删除），要求交付差异完全相等：

$$
T=\operatorname{Tree}(C),\qquad \Delta(H_0,T)=\Delta_{\mathrm{deliverable}}.
$$

`session.Store.CachedBaselineAcceptance` 从同一 Goal、同一绑定下受工单摘要保护的 `bot_work_orders.spec` 读取判定。仅当基线 OID、Acceptance 检查集摘要、审批代次全部相同时才复用。结论缺失或过期视为 `unknown`，不等于 `not_green`。`evaluator.CandidateVerification.VerifyCandidate` 把本次 Guard 和已配置的 Acceptance 证据绑定到 $C$。`session.Store.IssueCandidate` 同时持久化 `verified` 与 `candidate_pin/issuing`。`RunSupervisor.ReconcileDispatch` 核验原始已完成 Run 与直接引用，仅在当前仍获授权时才可补建缺失引用。异值或符号引用保持原样，以 `blocked/outcome_unknown` 和实际用量结算。`session.Store.RecordDispatchResult` 同事务写入 `pinned`、确认和成功回执。恢复不重启 Worker。

`session.Store.ClaimDispatch` 和 `settleDispatchBudget` 按派单与 Episode 读取冻结的 `bot_dispatch_reservations`。Worker `maxWallMs` 从 `BeginRun` 起算，包含清理。Guard 预检和终验共用 `limits.verifyMs`（工程检查 1–86,400,000 毫秒，无检查为 0）；运行中反馈使用 Worker 时间。验证不计入 Campaign 活跃时长。

$$
V_0=\mathrm{verifyMs},\quad b_i=\min(V_i,D-t_i)>0,\qquad
V_{i+1}=V_i-b_i+\begin{cases} b_i-\min(b_i,\max(0,e_i)) & \text{closed}\\ 0 & \text{unknown}\end{cases}.
$$

`session.Store.ReserveVerification` 在写事务内读取余额 $V_i$ 和 UTC 起始时刻 $t_i$。$D$ 为订单、Goal、执行授权中最早的绝对截止时刻（UTC 毫秒）。无正区间则在启动前返回 `verify_timeout`。同一事务从 `dispatch_tickets.verify_remaining_ms` 扣减 $b_i$ 并写 `verify_step`。`session.Store.CloseVerification` 以单调时钟计量实际毫秒数 $e_i$，仅原 Store 可闭合同一笔预扣一次。重开库将失主的预扣封存为 `unknown`，不退款；尚有活跃 Run 的预扣不动。终验 `verify_timeout` 与 Worker `budget_deadline` 分开记录，均不签证。

**已实现：Slice B（0052、Host 1.22）。** 交付 Goal 在 `paused / waiting_publish` 等待，不启动模型回合。`bot.dispatch.merge` 单独批准发布。`session.Store.MergeCommand` 同事务写入决策与 `manual_approval_id = operation_id`。发布截止时间（Unix 毫秒）为 $D_p=\min(D_{goal},D_{approval},D_{authority})$；未设置上级期限视为 $+\infty$。不继承已用完的 Worker 时钟；显式撤权阻止未发操作。

`runtime.Engine.VerifyAndPublishDeliveryRef` 持物理引用租约。当 $H_k=H_0$ 且候选是合法单父提交时，`repository.DeliveryLease.Synthesize` 返回 $H_{int}=C$。仅 OID、树、审批、检查及策略完全匹配时复用证明。否则重新验证；换基后验证有序父为 $(H_k,C)$ 的合成提交。复用不扣时；`session.Store.ReserveMergeVerification` 仅在 $b=\min(V,D_p-t)>0$ 时预扣 $b$ 毫秒。`CloseMergeVerification` 仅在当前 fence 下退还本次活区间的剩余时间；崩溃不退。`IssueMerge` 在引用 CAS 前提交 `issuing`，`FinishMerge` 记录实际观察。只有已发布且 Acceptance 成立才能完成 Goal。历史无法证明则保留 `outcome_unknown`，不得重试或伪造取消。

`runtime.Engine.VerifyAndApply` 另在 `host_command_receipts` 记录分支、HEAD、索引树和磁盘证据。令 $U=\{\text{issuing},\text{partial},\text{outcome_unknown}\}$，当 `apply_state` 属于 $U$ 时，禁止通用 ACK、回收和降级。半应用现场绝不自动修复。

**已实现：Slice C（0053、Host 1.23）。** `session.Store.EnvelopeCommand` 原子轮换，每个 Goal 至多一份活跃信封。`session.verifyDerivedOrderAgainstEnvelope` 核对真实签发人、授权代次、工作区实例、范围、检查与期限。无需预置订单即可在首轮派生。末单耗尽模型请求后仍可发布，但签发时人工批准与活跃信封必须恰有一种。

`session.AvailableBudget` 与 `dispatchCapacity` 逐作用域检查。交棒回合只结算一次，提升预留仅排除被替换的那一行。`dispatchAccount.withEvidence`、`settleDispatchBudget` 与 `session.Store.ReconcileFrozenDispatch` 按原预留及 UTC 窗归属结算：

$$
A_{x,d}^{\neg B}=L_{x,d}-S_{x,d}-U_{x,d}-R_{x,d}^{\neg B},\qquad
\sum_{j\in B\cap x}Q_{j,d}\le A_{x,d}^{\neg B}.
$$

$$
E_{ms}=\min(Q_{ms},\max(0,observed\_wall\_ms)),\quad U'_d=(1-u)(Q_d-E_d),\quad
(\Delta S_d,\Delta U_d)=(E_d-S_d,U'_d-U_d),\quad W(DeliveryOID,ContractRev,ApprovalEpoch)=2^K-1.
$$

准入按作用域 $x$、次数或毫秒维度 $d$，从上限扣已结算、未知和活动预留，仅排除本次替换的 $B$ 自身；包含控制回合。核销式的旧值仅指该行，$u$ 表示用量已知，零启动令 $E=0,u=1$；只钳位计费时长，清理未证独立隔离。完结须当前快照通过全部 $1..62$ 项且无在途写者、待发布或未决副作用，不能累加旧提交的通过位。

$L=10,S=2,U=0,R=6$ 时仅剩 2。用量已知、效果未确认时冻结该行，不冻结未用余额；用量未知时即使已清理，也保留 $Q-E$。次数超限为协议错误，非负实耗超过计费时长的部分记 `overrun_ms`。`session.ReduceGoal` 分开处理 `waiting_dispatch`、`waiting_publish` 和 `waiting_reconcile`（落库均为暂停且无到期时间）。仅当前完整验收位图可完结。`session.Store.UpdateGoalBudgetV2` 比较旧上限、修订与耗尽原因，保留签约摘要；空闲 watch 不凭空创建 Episode。

Target 将执行者退出和检出清理分开；取消不证明任一事实。`session.Store.ResolveDispatchHold` 封住旧 owner 并在本地结算命令；只有已证未启动才能补签缺失的零用量取消回执。`report_contract_drift` 停止受管 Worker，不认证其输出。`runtime.RunSupervisor.RespawnDriftedTask` 沿用父级工作单元；第二个版本仍漂移须转人工。

**已实现：Slice D（0054、Host 1.24）。** `session.startGroup` 接受同一 Goal、Episode、Target、基线下 1–8 个不同槽位。成员数不等于最大槽号。`session.settleStagedDispatch` 按完整原始调用核对，包括 ID 内的 `#`。提升时 `session.revalidateGroup` 调用 `session.AvailableBudget`，计数或毫秒逐维满足：

$$
Q_{B,d}=\sum_{i\in B}Q_{i,d}\le L_d-S_d-U_d-R_{\neg B,d}.
$$

只排除本批将被替换的原条件预留。提升失败整批释放；提升后逐槽结算一次。`session.Store.ClaimMerge` 对同一交付引用按可运行操作的入队时间、槽号、插入顺序串行仲裁。未核销的签发阻断该引用；冲突补偿不倒退兄弟已发布的提交。

`session.appendDispatchNotices` 在 Claim 快照内取 4,096 字节能容纳的最长连续前缀。`session.consumeDispatchPage` 只在携带该页的主请求安全结算时推进：$C_{old}\le D\le O\le R$，有凭证时 $C_{new}=D$，否则 $C_{new}=C_{old}$（依次为 `consumed_seq`、`delivered_seq`、`observed_seq`、`result_seq`，单位为 Episode 内序号）。`session.projectBatches` 按已结决策计停滞，不按 Worker 数或唤醒次数计。调度修订不等于授权代次。

**已实现：Slice E（0055、Host 1.25）。** `checkSeatCapacity` 从预留账本核算终身上限，零表示不限。跨 Goal 同一工位最多一张活单。`dispatchCognitionTools` 取项目开关与工单掩码的交集，不自动召回。审查员提交完整判决前只能看到父消息。`SendWorkerFact` 每发送者每 Run 最多 4 次、每次最多 8 人；先折叠排队中的旧修订，根下 1,000 行给直达消息预留 32 行。`applyWorkerMessages` 的事实后缀受 1,024 本地单位与剩余视图容量限制，仅确认选中的序号。

`suggestSlots` / `slotHint` 取同一 Goal 最近至多 31 个已发布且有正耗时的样本。以 Worker 活跃时长 $T_w$ 与串行验证扣时 $C_m$ 的中位数（毫秒）计算 $\min(8,\max(1,\lfloor T_w/C_m\rfloor))$，无样本或 $C_m\le0$ 取 1。证书复用不计时，建议值不授权。`SendWorkerFact` 要求根下行数 $N_{root}+N_{new}-N_{coalesced}\le 1000-32$；`applyWorkerMessages` 每步最多注入 $\min(1024,\mathrm{ViewCap}-V_{used})$ 个本地单位，暂停后第二次收件共享该额度。`llm.complete` 分列本页注入量、实际 Usage 与已知缓存读取量。

没有直送路由且显式授权 `@vision` 时，`prepareVision` 在首次发送前检查整组请求数：

$$
N_{req}=1+n,\quad 0\le n\le4,\qquad N_{req}\le R_{req}^{free}.
$$

`AdmitRequest` 先按当前 Run 和原租约检查可用请求次数 $R_{req}^{free}$。$n$ 是实际需要回退的图片数，另留一次 `PurposeMain`；原生多模态直送或无图时 $n=0$。不足则在发送前整组拒绝，不先消费部分图片。串行逐请求记账，不重复预扣，未知停止。工具消息同事务冻结 `session_messages.tool_image_digests`，像素只存于 Run。主请求按实际投影保留直送图 `att:` 与代述 `caption:` 引用。`SettleVisionCaption` 用 `artifacts.kind='vision_caption'` 和附件来源边；`rawSourcesFenced` 与折叠读取都查传递撤回。`window.Estimate(visionReq.Messages)` 为本地单位，非实际计费 Token。

## ContextEpoch 起始序号（格式 56）

[`0056_context_base_seq.sql`](../../internal/migrate/sql/0056_context_base_seq.sql) 新增可空列 `sessions.context_base_seq INTEGER NULL CHECK(context_base_seq>=0)`，记录 `ContextEpoch` 可复用状态头的包含式消息下界，用于区分有效的版本 `0` 基线与未初始化或已失效的旧记录（`NULL`）。`Store.AppendAnchoredAnswer` 在提交已采纳答复的同一事务内写入新版本与答复序号；只要任意行存在非 `NULL` 的 `context_base_seq`（包括 `0`），`0056_context_base_seq.down.sql` 即拒绝降级。

## 主要数据

| 数据 | 用途 |
|---|---|
| Session | 一次持续对话/任务的身份和状态 |
| Session Messages | 模型消息和工具结果 |
| Agent Steps | 每轮执行记录 |
| Runtime Events | 生命周期事件和查询游标 |
| Graph Nodes / Edges | 知识节点和关系 |
| Cognitive Commits / Refs | 认知图版本和引用 |
| Search Documents / Symbols | 文本和代码符号索引 |
| Journal | 需要持久化的运行记录 |
| Jobs | 后台命令状态和输出位置 |
| Notebooks | Run 自己的工作笔记 |

## 一致性

关键状态变更使用 SQLite 事务或 CAS（比较并交换）保护，避免并发 Run 覆盖较新的状态。

WAL 允许读取者并行访问数据库。迁移由统一 Migration Registry 管理，不允许不同模块各自维护一套 Schema 版本。

## 历史和恢复

Session 历史使用增量写入，不会每个 Step 都删除并重写全部消息。Core 重启后可以读取已持久化历史，但不能把没有保存的进程内状态假装恢复。

本地 Daemon 的持久状态目录（`--state-dir`）保存 `clients.json`、`global_receipts.db` 和 `receipt_hmac.key`，每个 Workspace 的回执保存在自己的 `lumencortex.db`。Daemon 独占持有 `<state>/daemon-state.lock`，与 runtime 目录和端点无关；崩溃后释放锁只证明状态目录可以移交，不证明资源已清理。`lcx daemon client` 管理命令不取该锁，也不做全库恢复。

`workspace.close` 和 `mcp.config.update` 在触及相关 Engine 前登记持久清理义务。`cleanup_pending` 占用未决额度，只有确认相关资源已释放（包括已经移出 Registry 但仍在释放的 MCP 客户端），或证明操作没有启动，才能结算。普通确认、回执写入及 GC 均不能释放义务。原所有者消失或历史记录无法核实时，后继 Daemon 保留义务，不按 PID 或状态锁推断成功。缺少已落盘结果时，验证清理后仍按 `outcome_unknown` 处理。

从备份恢复：Workspace 数据库与 `global_receipts.db` 是两个独立的 SQLite 库，两者的备份不是一个原子快照，也没有跨库的恰好一次保证。连续性栅栏能拒绝（`RECONCILIATION_REQUIRED`）单独回拨或重建的 Workspace 库，以及 Workspace 保有历史时被删除的 `global_receipts.db`，但不能发现两库被一起回拨到彼此一致的旧点。此时在任何客户端重新接入前：先断开所有消费者并停止 Daemon；恢复两类数据；在恢复后的状态上对备份时已存在的每个客户端身份执行 `lcx daemon client revoke <clientId>`（Daemon 可保持停止；只重新握手无效，恢复后的状态会把原命令命名空间还给同一客户端）；用 `lcx daemon client list` 核对旧身份均为 `revoked`；再注册新身份、下发新 Token，然后启动 Daemon 让消费者重连。备份之后已发生、快照未记录的外部效果（文件、进程、远程调用）须依据 Session/Run 状态和外部系统独立核账，Core 不会自动重放。

## 探针标记与冻结区间（格式 35）

[`0035_session_context_marks.sql`](../../internal/migrate/sql/0035_session_context_marks.sql) 新增只追加的 `STRICT` 账本 `session_context_marks`（[ADR-0027](../adr/0027-anchorfold-light-context-architecture.zh-CN.md)）。所属 `session_id` 级联删除。`(session_id, revision)` 确定顺序，`(session_id, cause, ordinal)` 防重复写入。`CommitToolResult` 核对 Run 和 epoch、预期修订号与执行绑定，在同一事务中提交探针、工具结果、执行结算与来源关联。`open_seq` 标识探针；`[from_seq, through_seq]` 为闭区间。`close` 止于自身助手组之前。重置追加 `reset` 屏障。`WorkingTokens` 仍用 `task_states` 与 `task_state_inbox`。有标记时拒绝降级。

每个完整分段必须满足 `Loop.closeProbe` 的 $\Delta_{\mathrm{fold}}=T_{\mathrm{raw}}([s_{\mathrm{from}}..s_{\mathrm{through}}])-T_{\mathrm{anchor}}\ge8{,}192$ 本地 `window.Estimate` 单位：原始公开物理行减去整条锚点消息，不含运行期 echo 和像素。`fold` 立即生效，确认的 `candidate` 等待水位压力。两者均冻结格式 v1 的 UTF-8 `anchor`（≤1,024 字节）、`anchor_digest`（SHA-256）和 `witness_json`（有效 JSON，≤4,096 字节，最多八条执行引用），不覆盖 `session_messages`。

`fold_source` 将 `source_revision` 关联到有索引的 `target_session_id`，目标端不设级联外键。目标缺失、命中会话围栏或其细粒度来源围栏时，投影和准入均抑制依赖内容。隐私清除删除被删会话的自有标记，将存续会话的依赖标签、锚点、摘要及见证擦除为 `withdrawn`。保留物理覆盖范围，防止回退到原文。这是唯一允许的原位擦除例外。`Patch.Abandon` 与 `completed` 一起提交或回滚；只有激活候选证书能独立提交。

## 数据边界

- 读取必须检查 Session 和来源权限。
- 删除必须清理关联数据和派生数据。
- 事件通知不是权限凭证。
- Artifact 字节通过所属 Session 的授权 API 读取。
- 任何缓存或索引都不能成为绕过权威数据库状态的第二数据源。
