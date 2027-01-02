# Agent Runtime（Agent 运行时）

Agent Runtime 负责一次任务从启动到结束的全过程：准备上下文、请求模型、执行工具、保存结果、处理取消和恢复。

## 受管 Goal 上限

受管 `read_skill` 保留原有的步骤与 Token 检查。`fitSkillResource` 限制序列化 JSON 为 $B=16384-256=16128$ 字节，为 Loop 截止信息预留 256 字节。超限资源从至多 $B$ 个 UTF-8 字节开始，将保留长度减半并回退到字符边界，直至转义后的 JSON 能容纳；标记截断，元数据本身放不下则拒绝。这是字节限制，不是上游 BPE 用量。进度、预算只追加到 Episode 会话尾部，不写进系统和工具前缀。缓存身份仅限会话；撤权、来源撤回、必要的上下文裁剪优先。

`Store.ClaimGoal` 按维度计算 $A=L-S-R-U$（批准、已结算、活动预留、不确定额，后三项互斥）。预留 1 次尝试、可用请求与 8 的较小值、可用工具与 8 的较小值、可用活动毫秒与 120000 的较小值；活动时长再受绝对截止减开始时间（UTC Unix 毫秒）约束。工具为零表示禁止，其他维度耗尽不启动。原生上限可更严。不向子执行、判断模型或派活复制额度。`settleCampaign` 按准入 Run、工具准入及唯一 Envelope 结算，确认未发送释放，未知冻结。开始 $s$、可证明结束 $e$、预留 $Q$ 时消耗 $\max(0,\min(e-s,Q))$ 毫秒，丢失活动区间则冻结 $Q$；等待不顺延截止。本档不提供 Token 和货币硬限制；上游输入加输出只包含一次输入缓存 Token，不以本地估算或目录价替代未知 Usage 和账单。

`goalEvidence` 将当前验收结果投影为位集 $W$。`finishGoal` 用 $W\setminus H\ne\emptyset$ 判断新增证据，更新 Episode 高水位 $H\gets H\cup W$。新增证据清零停滞计数，否则每次有效但未通过的尝试加 1，等待不变，达到 3 次阻塞。历史高水位不能代替当次验收。见 [ADR-0029](../adr/0029-managed-bots-and-continuous-goals.zh-CN.md)。

## Sentinel 上限

已批准的发现型 Watch 可在 `runtime_event` 上指定 `intervalSeconds`、起点 `at`，每个时槽只查指定来源和事件类型的一页。`maxItemsPerScan` 为 1–32，默认 32。空页或全为重复项时不调用分析模型。拒绝无法约束的 MCP 或 Shell 扫描。批准前查验 `limits`、`episodeLimits` 与 `window`；未指定窗口时只有固定终身额度，**不自动续额**。

显式批准 `window` 后，`routineWindowBounds` 按 UTC 自然日、周（周一起）或月分窗。`clampRoutineQuota` 各维度取终身剩余、可选窗口及 Episode 剩余与原生单次上限的最小值，`maxEpisodes` 限制每窗准入的不同 Episode 数。`settleCampaign` 按领取时所属窗口记实际增量，跨零点完成也不挪账。例如终身还剩 12 个请求、当日 2 个、本 Episode 5 个，则本次至多 2 个。窗口耗尽等到下一边界，不复活终身额度或 Episode 已耗尽、已熔断、撤销或副作用不明的任务。

仅受管私有 Run 可请求决定。`show_card` 必须在完整回复中单独调用，支持确认和 2–8 项单选。只允许 `action:continue`、`action:pause`、`action:reject`，不授权工具或回调。`stageCard` 取请求 TTL（60–604800 秒，默认 86400 秒）、原截止和授权到期中的最早值。`publishCard` 在剩余不足一秒时不发布。`withinCardLimit` 只检查同一会话中此前已发布的卡片：

- **Goal：**卡片总数 $N<8$，当前证据高水位 $H$ 下的卡片数 $N_H<2$，被拒绝的卡片数 $R_H=0$。新增证据不重置会话的 8 张上限。
- **直接 Turn：**无论一次性 Turn 还是持久对话，当前链 $C$ 中的卡片数须满足 $N_C<2$，被拒绝的卡片数须满足 $R_C=0$。仅计入 `goal_id IS NULL` 且 `run_epoch >= root.epoch` 的卡片，根 Turn 由该会话的 `bot_turn_limits` 固定。缺少根 Turn 则不发布。只有上轮结算后新准入的显式用户输入才开启新链并重设直接回合上限，续跑和重启均不重置。

在同一链或同一证据高水位下，第三次提问或被拒绝后再次提问，即使改了标题，也会以 `repeated_decision_request` 阻塞。同一对话中的新用户回合仍可提问。

`turnRemainder` 从原始额度（请求、工具各不超过 8）扣除最近一次显式用户回合及其所有续跑已回答请求及已启动工具回执。当前配置只能进一步收紧。原有 2 请求、1 工具的 Turn 经一次提问后仅剩 1 请求、0 工具，等待不延长原两分钟截止。Goal 保留 Episode、绝对截止、累计账本和停滞计数。`BeginRun` 同事务消费决定并追加一次运行时通知。回答和中断均不能代替验收。

批准 Routine 后为 `approved_disabled`。一个授权至多生成一个 Campaign。无人值守工具仅可显式批准 `show_card`，空列表即无工具。主动找活限定指定来源和类型的运行时事件，按 Task 或 Run 去重。`advanceRoutineTimer` 使用 60–31536000 秒的 UTC 实时间隔。到期时间 $d$、间隔 $p$ 与当前时间 $t\ge d$ 均以毫秒计，只取 $s=d+\lfloor(t-d)/p\rfloor p$，下一次为 $s+p$。例如每分钟一次，错过 12:01 和 12:02，12:03:15 只接纳 12:03。

每个 Home 至多 16 个渠道。单次发送上限 10 秒，租约 30 秒。`notify.NextRetry` 等待 $\max(\text{Retry-After},b+U[0,b/10))$，基准依次为 10 秒、1 分、5 分、30 分、2 小时。例如首次 Retry-After 30 秒优先。最多自动 6 次，含人工重试合计 7 次；到期不重试（默认 24 小时，待决定项取更早截止；测试 10 分钟）。过期 7 天后可清理历史。外发不保证仅一次，接收端按投递 ID 去重。见 [ADR-0029](../adr/0029-managed-bots-and-continuous-goals.zh-CN.md)。

## 跨工作区派活上限

`WorkspaceSpecs` 的顺序和 Schema 不随目标清单变化。`workspaceList` 每页 1–50 项，默认 20，满足 $\sum (|item|_{bytes}+1) \le 16384-512$ 时才追加完整 JSON 条目，预留游标空间。`WorkspaceReceipt` 最终列表最多 16384 字节，操作 JSON 最多 2048 字节；`sentinelReceipt` 同时要求 `window.Estimate(content) <= share`，单位是本地估计量而非上游 BPE Token。超限在提交动作前拒绝。`appendDispatchNotices` 在 4096 字节尾部内最多附加八条工单引用，不改系统指令或工具 Schema。

`dispatchCapacity` 仅在 $S_a<L_a$ 且各维度 $Q_d\le L_d-S_d$ 时准入下一次尝试。$S$ 为已结算量，$L$ 为批准上限，$Q$ 为工单最大值，$a$ 表示尝试次数，$d$ 为逻辑请求次数、工具次数、活跃毫秒。Routine 的单次和窗口额度分别检查，新 Episode 还须符合窗口次数上限。Home 结算后复核唯一交接，条件预留和正式持有不重复扣减。`Store.ClaimDispatch` 取 Unix 毫秒截止 $D=\min(D_{goal},D_{order},D_{authority},start+Q_{ms})$，无授权截止时省去该项。`settleDispatchBudget` 只加一次实测量 $E_d$；用量或清理不明时冻结 $U_d=\max(0,Q_d-E_d)$，即使差额为零也阻止新准入。无副作用的未执行准入不消耗尝试。OMP 必须显式同意外部降级，两个次数上限为零不代表实际用量为零，也不限制上游计费。

`CaptureDispatchBaseline` / `MeasureDispatchChanges` 对比 HEAD、索引和磁盘（含忽略文件）。变化路径去重为 $P$，每个 $p$ 取发生变化的各层中旧、新镜像大小之和的最大值 $s_p$（缺失按零）。文件数 $|P|$、变更字节 $\sum s_p$、带帧补丁字节 $\sum (17+|p|_{bytes}+s_p)$ 分别不得超过上限。帧含两个 64 位长度和以 NUL 结尾的路径，不是文本 diff 大小。各路径必须命中批准路径或其子路径。HEAD 改变、证据不完整或超限均不能通过。事后计量并非沙箱。

**已实现：Slice A（0051、Host 1.21）。** [ADR-0030 §2.1](../adr/0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md) 将物理计量与交付分开。`repository.MeasureDispatchWitness` 对照已批准基线 $H_0$ 和最终检出分类变更。`repository.SealCandidateTree` 用隔离索引构造提交 $C$，逐项核对字面路径、模式和 Blob ID（含删除），要求交付差异完全相等：

$$
T=\operatorname{Tree}(C),\qquad \Delta(H_0,T)=\Delta_{\mathrm{deliverable}}.
$$

`evaluator.CandidateVerification.VerifyCandidate` 为每项检查创建独立只读 Git 检出，使用固定依赖和私有临时目录。批准前，`Engine.DetermineBaselineAcceptance` 在 $H_0$ 上只判定业务检查，不启动 Worker、不扣验证预算，结果不拦截派单。批准后仅预检 Guard；Guard 失败或沙箱不可用则拒执。$C$ 上的 Guard 也必须全绿。只有非空终验 Acceptance 全绿，且 `dispatch.Candidate.AcceptsGoal` 确认基线为同一判据下的 `not_green` 或有显式 `allowPrePassingAcceptance`，Goal 才能完结。无 Acceptance 的工单可锚定 $C$，但没有业务验收证书。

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

## stdio ACP 服务

把外部 Agent 命令设为 `lcx acp`。stdin/stdout 每行一个 JSON-RPC 2.0 对象（输入帧上限 64 MiB），诊断只写 stderr。`initialize` 协商 Agent Client Protocol v1。`lcx --version` 和 `lcx -v` 单行显示产品版本及可用的 Git 信息。`lcx version --json` 返回完整提交号、提交时间、工作树修改标志、Go 工具链、平台和可执行文件路径。ACP 和这些版本探测都不会把启动目录当作工作区。

- 提供绝对路径 `cwd` 和 `mcpServers`（通常为 `[]`）。`session/new` 只读有效模型目录并在内存预留 ID。首次 `session/prompt` 才打开工作区、写入首条输入，探针直接关闭不会建库。`session/list` 指定 `cwd` 时打开对应库，省略时只列本进程已打开的库；下一页把 `nextCursor` 作为 `cursor` 传回。
- `session/load` 在响应前按序回放可见消息、工具调用与结果，跳过已撤回内容和内部引导，不恢复隐藏推理。`session/resume` 只绑定，不回放。绑定响应后立即通知可用命令。`session/close` 取消当前回合并解除绑定，不删除历史。EOF、SIGINT、SIGTERM 会取消运行并关闭各工作区引擎。
- 同一进程重新加载或恢复仍绑定的会话时，保留有效的模型、推理档位、服务档与调试选择，不恢复已移除的模型或已被收回的授权。受信任配置启用调试后可直接使用 `/debug`，无需重启 ACP。
- **默认模式是 `full`，包括执行命令。** `LCX_ACP_DEFAULT_MODE=workspace` 允许直接编辑工作区，执行命令需通过 `session/request_permission`：仅本次、当前绑定内允许命令或拒绝。拒绝作为失败工具结果交回模型继续决策；取消会放弃审批并忽略迟到回复。角色权限上限仍生效，授权不扩展到 MCP 或调试器。只读探索用 `read-only`。
- 回合间用 `session/set_config_option` 切换 `mode`、`model`、`thought_level` 或 `service_tier`。手选模型只在该模型重试；[角色链](go-provider.zh-CN.md#yaml角色链与加速档)在本轮工具调用中优先保留已成功应答的候选。
- `/fast [on|off|flex|default|status]` 查看或切换服务档。`/debug [on|off|status]` 查看适配器状态并控制本会话授权。关闭时撤回授权、回收调试进程；草稿会话在首次调用模型时应用授权。`/review` 使用受保护、有界的 Git 状态和补丁（含未跟踪文件名）请求按严重度排序的审查报告；仅本回合限定为只读文件与检索工具，不改变日常会话模式。
- SSE 期间同一请求的 `agent_message_chunk` 共用 `messageId`。落库时只补缺失后缀。被丢弃的尝试标记 `_meta["lumencortex/streamReset"] = true`，重试使用新 ID。`agent_thought_chunk` 传递可见思考。`reasoning.persist` 默认 `true`，只保留已接纳回复的展示文本，供历史回放。隐藏推理、签名和密文不持久化；实时推送与展示存储可分别关闭。
- 客户端 `mcpServers` **追加到**全局及受信任工作区的 `mcp.yaml` 工具目录。`full` 直接启动校验通过的客户端服务，`workspace` 通过 `session/request_permission` 获取本轮或本次绑定内的启动授权。拒绝只跳过该客户端服务，不影响原有工具。已启用及已隔离的配置服务名均保留。详见 [MCP 配置](plugins-mcp-templates.zh-CN.md)。
- `session/new`、`session/load`、`session/resume` 在内置命令后列出已启用且可用的技能。工作区工具策略禁用 `read_skill` 时，技能命令不显示也不展开。提交提示或更改选择器时重新核对，准入或描述变化才刷新菜单。全局优先级为 `<globalDir>/skills`、`~/.agents/skills`、`skills.roots` 数组顺序（绝对路径或 `~/`，仅全局配置，只读）。可信项目的 `.lumencortex/skills`、`.agents/skills` 优先于全局。每根最多 512 项。`skills.disabled` 合并两侧禁用 ID，不进入提示、菜单或 `read_skill`。 在 Desktop 重新启用前，需先从 `skills.disabled` 移除该 ID；被拒绝的启用操作不会修改原有开关。
- 以 `/<skill-id> [补充指令]` 开始提示，让模型先调用 `read_skill`。这仍是保留图片附件的普通回合，不增加权限。`/fast`、`/debug`、`/review`、`/compact`、`/space` 为保留命令；未知名称和已存在的绝对路径按普通输入处理。
- 输入支持文本、资源链接（仅作标注，不自动下载）、嵌入文本和[图片](go-provider.zh-CN.md#图片输入)。图片用 `image`（`data`、`mimeType`）或 `resource`（`uri`、`blob`、`mimeType`）。标准 `initialize` 早于 `cwd`，仅在全局目录存在支持工具调用和图片的模型时声明 `image`。发送时按会话实际路由校验。历史回放只显示图片摘要，不回送 Base64。
- 同一会话一次只能运行一轮。`session/update` 发送助手文本、工具进度、限长脱敏的工具结果、最近请求的输入 Token 数 `used` 及模型上下文上限 `size`。发送 `session/cancel` 通知后，原请求等运行安全收尾再返回 `cancelled`；正常完成返回 `end_turn`，输出截断返回 `max_tokens`，达到步数或请求数上限返回 `max_turn_requests`。

- 有计量时，`session/prompt` 在 `usage` 中返回**本回合**用量，取消时也包含已结算部分。`inputTokens` 含缓存输入，`cachedReadTokens`、`cachedWriteTokens` 和 `thoughtTokens` 是分项，不另加。未知分项省略，已知的零保留。`usage_update.cost` 是按模型目录价估算的累计美元费用，不是实付账单；本轮或历史余额无法可靠计价时不报。
- `/compact` 延续不调用模型的确定性裁剪，目标保留约 30% 可用输入预算；`/compact [shake|summary|remote|trim] [侧重]` 可指定策略。即时更新占比估算，优先保留完整工具组、未读消息和修复证据，不删除转录、Task State 或有效性记录。
- `/space` 或 `/space status` 查看会话目标窗口（含排队中的更改）和已有持久化历史边界。用至少 8,000 的十进制 Token 数设置，例如 `/space 272k`、`/space 320k`、`/space 640k`、`/space 1m` 或 `/space 272000`。`/space auto` 和 `/space reset` 清除目标值（0），不重置上下文。这是本地控制操作，不发起模型回合。草稿在首次运行前仅把设置保留在内存中。已保存的会话由 `Engine.ContextSpace` 读取策略，`Engine.SetContextSpace` 将更改排入 `task_state_inbox`，在下一个步骤边界或 `Start` 时应用。它不替换或打断活动提示，也不改变在途请求。

窗口对 Base64 等连续高密度 ASCII 串提高权重。会话按模型路由记录最近一次实测输入与整份请求估算的比值，低估时收紧预算（最多按 2.5 倍计算），重启后仍生效。可跨步保持同一后缀，具体裁剪取决于下述维护规则和硬容量限制。校准用于预测，无法保证首次请求或内容突变时完全没有误差。

切模型时同步刷新模型、推理档位与上下文容量；手动锁定的推理档位也会限制可用的图片路由。真实回合通过 `session_info_update` 更新可见标题和最后活动时间，本地命令不创建空会话。认证失败、限流、上游暂不可用、配置和窗口超限各有明确提示，不转述网关错误正文。

[缓存策略](go-provider.zh-CN.md#提示词缓存与会话亲和)跟随当前路由。降级重发独立登记请求，不额外消耗 Agent 步。亲和键跨回合稳定，不包含原始会话 ID，显式请求头可覆盖。进度条表示当前窗口，`session/prompt.usage` 表示本回合，已知的目录成本为累计值。即便不同路由使用同一个上游模型名也不跨模型回传推理；仅插入运行时通知不会结束当前工具回合。

缓存仍可能有效时，追问逐字节复用 Task State 块和已有更新行。`session.contextCacheWarm` 在启动时检查上一次可能发出的主请求：必须已应答、有前缀记录、启用缓存且谱系完整。本地判据为 `0 ≤ Start − updated_at < T`。自动缓存（空 TTL）和 `5m` 的 `T = 300 秒`，`1h` 为 3600 秒，`24h` 为 86400 秒。它不代表上游实际命中。中断恢复、重置、压缩和约束决定改变时重新建立基线。

实际路由改变、禁用缓存或 `D ≥ max(2048, floor(U / 8))` 时，`run.preferNewHead` 优先使用当前块。`D` 是已准入的有效更新行与候选待准入更新行的 `window.Estimate` 之和（无待准入行时为 0，每行只计一次），`U` 是候选的 `UsableInput`，两者均为本地估算单位，不是上游 BPE Token。当前块溢出时仍可使用表达完整的旧投影。`candidateProjection.mandatoryLineage` 统计两个块的合并引用、笔记回执、通知等必要引用数 `R`。当 `R ≥ MaxEnvelopeRefs − 8 = 120` 时，`Loop.send` 在添加可选视图、检查消费预算和规划推理强度前，强制将继承旧基线的投影改用当前块重算。窗口丢失必要行时也必须使用当前块。即使较短的投影让旧行重新进入窗口，新基线仍与实际采用它的答复一起提交。预览、请求被拒或答复保存失败均不推进基线。

`projectCandidateForSend` 合并进度下界 `P` 与 `run.unseenInput`，得到 `F = min(P, Q, T, I, S)`。`Q` 是最后一条未答复的输入，`T` 是发起未读工具组的助手行，`I` 是首条未答复的用户图片，`S` 是首条未读追加指令。单位是从零起算的物理行号；忽略缺失项（−1），全缺失时取 −1。即使通知已将工具正文挤出内存，重试起点也不能越过 `F`，否则报告溢出。新指令可以取代旧读取任务，但 `projectCandidate` 去掉像素时仍保留本次工具图片的文字回执。完成门禁拒绝本身算一个步骤，修复时可保留拒绝行而舍弃被拒的提案。

仅在 R2/R3 中，若 `P = repair.BlockSeq`，`projectCandidateForSend` 将拒绝反馈固定到 `State`，不再要求消息窗口重复携带原行。用拒绝行之后首条保留的物理行 `P = afterBlock[0].Seq` 重算 `F`。必须有后续行，且不得放宽 `Q`、`T`、`I` 或 `S`。若原本非空的纠正意见被全部过滤掉，`candidatePrices.projectRows` 拒绝该投影。

`newestGroupSeq` 跳过尾部运行时通知、更新行和换模型标记，定位最后一个真实消息组的起点。`Loop.send` 在重试和故障转移时保留该组，直到收到答复或新的外部输入。窗口若只能放下通知、放不下未读工具组，则报告溢出。`Store.AdmitRequest` 在请求准入事务里只追加必要行，先更新、再换模型标记。未获准入的投影不留行，也不留退役提示。准入后才发生的上游错误不抹掉该次请求的历史。

### 上下文维护、标题与存储

[完整 YAML 示例](../configuration-example.md) 可放在全局目录。受信任项目可覆盖 `compaction`、`title`、`reasoning.persist` 与存储模式。辅助模型可能产生费用；请求数、Token 或费用设有硬上限时，不额外发起这些请求。

已计量的摘要和标题请求会计入下一次 ACP `usage_update.cost` 累计费用，不改变主回合 Token 数和窗口校准。交付或计价不确定时，省略累计费用。

- `compaction.enabled` 默认开启。水位按校准后的可用输入计算。`modelThresholds` 和 `keepRecentTokens` 控制触发时机与近期历史保留目标（公式见下文）。禁用自动维护也不能突破硬上限。
- `methodOrder` 默认 `shake`、`remote`、`summary`、`trim`。启用 `promptCache` 的路由默认跳过 `shake`，避免重写旧收据使缓存前缀失效；显式配置的顺序和手动命令不变。当前协议未声明无损远端压缩能力，跳过 `remote`，不发网络请求。`summary` 使用 `compaction.model`（默认 `@smol`）交接目标、决策、改动与待办；例如 `/compact summary 接口兼容性`。交接不作为验证证据。`trim` 不调用模型。重置上下文会清除交接与折叠边界。
- 显式指定的策略不可用或无进展时保持原窗口，不改用裁剪。仅自动维护按配置顺延。已提交的折叠边界跨回合复用；摘要从有权读取的原始消息、参数和收据限量取样，不使用折叠存根。设有请求数、Token 或费用硬预算时不调用辅助模型生成摘要。
- Desktop 的 `config.get` 返回 Markdown Agent 目录，不复制指令正文；正文在 Markdown 文件中编辑。Host API 1.9 之前的客户端仍可读取配置，但保存无法无损回写的文档时会收到 `VERSION_INCOMPATIBLE`，需升级客户端。
- `title.enabled` 默认开启。首个交互回合完成后后台生成标题，不阻塞答复、不覆盖手动命名。`title.model` 默认 `@smol`，无显式轻量模型时使用清洗后的首句；`title.icons` 支持 `none`（默认）、`emoji`。标题更新通过 `session_info_update` 通知。
- 首回合中断后，下一个完成的回合仍可生成标题。敏感内容不会以脱敏占位符存为标题。标题和摘要遵循候选模型的推理档位，未受信任的项目不能改写辅助模型路由。
- `reasoning.persist: false` 停止新增展示记录，不删除旧数据；实时推送由 `features.reasoningStream` 单独控制。历史展示文本不进入任何后续请求、摘要、恢复或子代理。
- Host API 1.9 在 `session.messageViews` 中增加可选 `displayThought`，Desktop 与正文分开展示，旧版协议不返回该字段。每条展示记录最多保存 64 KiB，Host 省略超过 16 KiB 的整段展示内容。已撤回消息不返回展示文本。
- Host API 1.11 新增流 `session.reply.watch`：运行中的会话正在写、尚未入库的回答。每一项是新增文字、撤回（该次尝试失败、被取消或将重试）或回答对应的转录行号。Desktop 在会话中实时显示，结束后读取已入库的行。实时副本有大小上限，只在运行期间存在于内存，不会成为事件、转录行或模型输入。仅当 `features.reasoningStream` 开启时才携带实时思考；正在写的工具调用只给出名称和大小。该流需要单独的能力 `sessions.reply.watch.v1`。旧版客户端或服务端仍在回答入库后显示。
- Desktop 将无正文的助手工具调用与对应收据归组。`detail_required` 只标识调用，不披露结果正文；它与超长省略、隐私撤回分别展示。
- `storage.mode: central` 按规范工作区路径分库，默认 `~/.local/state/lumencortex/workspaces/<key>/`，支持 `XDG_STATE_HOME`。仅全局 `storage.dir` 可改集中根目录。`workspace` 使用项目 `.lumencortex/`，首次建库写入忽略规则 `*`，拒绝读取被 Git 追踪的库。选择路径不搬迁数据，未显式指定时保留旧库发现规则。
- 禁用工具策略独立存于 `$XDG_STATE_HOME/lumencortex/tool-policies/<workspace-key>/`（默认根 `~/.local/state`），不随历史目录迁移。更换旧版自定义根目录前，请按原配置逐个打开工作区以承接旧策略；只读预览不迁移。无法核验旧策略时设置页拒绝切换。手改文件会绕过检查，此时请先恢复旧目录并打开工作区。宿主显式指定的 `RepoDir` 仍独立隔离。
- 工具禁用策略保存在全局指定的集中工作区目录，不随受信任项目的数据库模式切换。首次向集中目录保存策略之前，仍沿用项目内的旧禁用记录。

### 工作窗口与候选预算

[ADR-0027](../adr/0027-anchorfold-light-context-architecture.zh-CN.md) 记录架构决策。此处描述当前 Go 路径。实时与退役的有效性观察都使用 `OriginContextView`：只进入请求，不终止本回合 echo，不确认通知，插入位置在末尾门禁更正之前。

`WorkingTokens` 变化时清除软起点 `windowStarts`。运行中的转录正文按物理 `l.maxContext()` 保留，不按 $W$ 缩小。软窗口形成约束时，通过 `window.Hold` 可逆地选择后缀；有压力时可自动缩短该后缀，不新增持久化 shake，也不自动生成交接。调整软窗口不推进 `WindowStartSeq` 或 `ShakeBeforeSeq`。只有历史仍可用、仍获授权且能放下时，扩窗才可使 `FirstSeq` 回到 0；扩窗不能撤销已有的持久化裁剪，也不能还原已被 shake 缩写的回执。显式 `/compact` 是独立的维护操作。

| 符号 | 单位 | 含义 |
|---|---|---|
| $C,O,W$ | 上游 BPE Token | 物理容量 `cand.Context`、输出预留 `OutputBudget`、会话 `WorkingTokens`（0 = auto）。 |
| $X,G(X),K_{\text{cfg}}$ | 上游 BPE Token | 保护量的输入（$C$ 或 $W$）、分词与协议保护量、显式配置的 `keepRecentTokens`。仅当协议包为 `anthropic-messages` 且工具数大于 0 时，指示函数取 1。 |
| $P,S_{\text{eff}},T_{\text{retry}},H$ | 本地估算单位 | 校准后的物理输入池、门禁实际预留、`CapacityRetry` 后的候选转录上限（缺省无限制）、可用输入硬上限。 |
| $F,A,N,U$ | 本地估算单位 | 固定前缀 System + State + Tools、扣除保护量的软目标、前缀加必需后缀、可用输入。构建成功时 `Available` 为 $U-F$。 |
| $g,\text{Last}(g),s_{\text{repair}},s_{\text{unread}}$ | 原子组；序号 | 原子组、组末序号、生效的 `minRequiredSeq`、`unreadSeq`。$\min^+$ 忽略表示缺失的负值；**0 是有效序号**。没有必需组时 $N=F$。 |
| $\theta$；$M,K_0,K$ | 百分比；本地估算单位 | 触发百分比；水位、初始和实际近期历史保留目标。下文的节省量、投影用量与单步空间也用本地单位，不是计费量。 |

`internal/window/calibration.go` 的 `Calibration.Limit` 把 BPE 上限换算成本地单位。没有低估或上限非正时原值返回；否则，设上限为 $x$，最近一次整份请求实测量与估算量之比为 $r$（最高 2.5），返回 $\lceil x/r \rceil-1$，不取相等边界。余量是预算平衡项，不是上游实测 Token 数。

#### 1. 软窗口与弹性修复

设持久化值为 $w$（BPE Token），`taskstate.Decode` 和 `workingAperture` 在 $w\ge8{,}000$（`taskstate.MinWorkingTokens`）时取 $W=w$，否则取 $W=0$（自动）。ACP 拒绝过小的数字，并为每条 `/space` 回复分配独立的控制 `messageId`。`Engine.contextPlan` 在估算**和**显式 `/compact` 时都采用最后一条排队的目标或重置。实际压缩时在运行锁内保存生效目标，不消费收件箱编辑或通知。无变化时更改留在队列中，不创建新版本，也不发压缩事件。

`PlanMaintenance` 没有容量重试，在下文用本地单位的 $H_{\rm plan}=P-S_{\rm eff}(P,F,\dots)$ 代替 $H$。所有方法都扣除 `EffectiveGateSlack`，包括没有软目标的自动模式。无参数 `/compact` 在应用分组和下界约束前，历史保留目标为 $\max(0,\lfloor3U/10\rfloor-F)$ 个本地估算单位；估算可选不同的裁剪点。

`internal/agent/policy.go` → `GuardTokens`、`OutputBudget`、`BaseGateSlack`、`EffectiveGateSlack`、`workingAperture`、`usableInput`；`internal/agent/send.go` → `projectRows`。在 `WindowPrefixDecision` 之前分别对 `ModeFull` 和 `ModeCompact` 计算。`Engine.EstimateContextWindow` 通过 `runtime/compact.go` 的 `maintenanceInputs` 复用上次应答的前缀成本，不启动工具。空工具表 `[]` 计入 $F$，不触发工具保护量；目标模型的显式工具描述模式优先于采样模式，显式反馈格式优先决定门禁预留。预览不是请求回执。

$$
G(X) = \max(\lfloor X / 16 \rfloor, 512) + 512 \cdot \mathbb{I}[\text{pkg} = \text{anthropic-messages} \land n_{\text{tools}} > 0]
$$

$$
P = \text{cal.Limit}\big(C - O - G(C)\big), \qquad H = \min\big(P - S_{\text{eff}}(P, F, \dots),\ F + T_{\text{retry}}\big)
$$

$$
A = \text{cal.Limit}\big(W - G(W)\big), \qquad N = F + \sum_{\text{Last}(g) \ge \min^+(s_{\text{repair}}, s_{\text{unread}})} \text{tokens}(g)
$$

$$
U = \begin{cases} H, & W \le 0 \lor W \ge C \\ \min\big(H,\ \max(F + 1024,\ A,\ N)\big), & 0 < W < C \end{cases}, \qquad \text{EffectiveMargin} = C - O - U
$$

- 非修复时，将非负的 $P-F$ 除以 4 向下取整，最多预留 `BaseGateSlack`（紧凑反馈 1,950，详细反馈 7,718）。刚收到 `OriginCompletionBlocked` 时预留为零；后续从扣除 $F$ 和必需修复组后的剩余空间中恢复，最多到基础预留。1,024 单位的保底空间和修复借用均不能突破 $H$。必需历史仍放不下时，沿用溢出、故障转移和受控放宽下界规则。
- 用 `window.GroupTokens` 按完整组计入最近的助手交互、未读结果或尚未消费的用户输入。$N$ **不计** `epochSeq - 1`：早期 `note_write` 可以约束 State 表示方式，不能因此放大 $U$。
- $W$ 是输入目标，不是第二个物理容量；不从 $W$ 再扣 $O$ 或 $G(C)$。校准为 1:1、无额外工具保护量、$C=1{,}000{,}000$、$W=272{,}000$ 时，$A=255{,}000$，且 $255{,}000+7{,}718=262{,}718<272{,}000$。这是算例，不保证计费档位。
- HostAPI 1.5–1.11：`ContextLimit = C`，`UsableLimit = ContextLimit - OutputReserve - EffectiveMargin = U`，`Used = System + State + Tools + History <= UsableLimit`。发送的视图计入 History。上述恒等式不把估算值当成上游实测值。

#### 2. 水位与近期历史

`internal/agent/maintenance.go` → `maintenanceWatermark`、`keepRecentTokens`、`maintainWindow`；`internal/agent/compact.go` → `planSuffix`、`PlanMaintenance`。精确模型配置优先，其次是供应商通配符，最后是 `thresholdPercent`（默认 85，范围 10–100）。

$$
M = \left\lceil \frac{U \cdot \theta}{100} \right\rceil
$$

`config.Config.Resolve` 的上下文 $C$ 和输出预留 $O$ 用上游 Token 计量。显式 `limit.output` 优先。推断时先取 $O_0=\min(O_{family\ or\ fallback},\max(1,\lfloor C/2\rfloor))$。仅当 `limit.context` 缩小已知家族的原生窗口时，取 $O=\min(O_0,\max(1,\lfloor C/8\rfloor,L))$，其余取 $O=O_0$。$L$ 默认为 0；旧式 Messages 预算编码取已声明档位的最大最低输出，`config.LegacyThinkingBudget` 对低、中、高分别用 1024、4096、8192 思考 Token，另加 1024 输出 Token。放不下不绕过上限。推断预留不等于显式指定线上输出上限。

`Calibration.SoftTrigger` 仅调整自愿维护的**触发时间**。设同路由最近一次已接纳应答的请求本地估算为 $E$，实测输入为 $B$ 个上游 Token。自动窗口且无容量重试或修复时，若 $E>B\ge16{,}384$，取 $T=\max(M,\min(\lfloor0.95U\rfloor,\lceil1.10M\rceil,\lceil ME/B\rceil))$；其余情况 $T=M$。$T,M,U$ 均为本地估算单位。硬上限和裁剪后目标不放宽，强制裁剪不等待 $T$。

新回合在路由、窗口与前缀匹配时可复用最近一次已应答的历史起点，不因内存 Echo 消失而补回前缀。它不恢复 Echo 正文，也不把暂时缩窗变成永久裁剪。未读指令和修复证据仍须保留。预览、失败请求和无兼容凭据的旧记录不能建立该起点。

`Config.AuxiliaryCandidates` 只选指定模型或显式配置的可信角色，不借用隐式默认链。`Engine.auxiliaryCompletion` 共用截止时间 $D=\min(D_{caller},t_0+L)$，标题 $L=10$ 秒，摘要 $L=30$ 秒。调度时刻为 $t$，剩余 $n$ 个候选（含当前），`auxiliaryCall` 给非末位候选 $\min(5\,\mathrm{s},\lfloor(D-t)/n\rfloor)$，按纳秒取整；末位或唯一候选用剩余时间。取消后不再发起请求。每次请求独立结算，清理另限 5 秒。

$$
K_0 = \begin{cases}
\text{cal.Limit}(K_{\text{cfg}}), & K_{\text{cfg}} \text{ explicitly configured} \\
\min\!\big(\text{cal.Limit}(200{,}000),\ \max(\text{cal.Limit}(64{,}000),\ \lfloor (M - F)/4 \rfloor)\big), & W > 0 \text{ (default adaptive keep)} \\
\text{cal.Limit}(64{,}000), & W \le 0 \text{ (default keep)}
\end{cases}
$$

以上默认值指已解析的配置。直接传入未解析的 `agent.Options` 且 $W=0$、`KeepRecentTokens=0` 时，沿用 $K_0=0$ 的半窗回退。禁用自动维护、未达到 $T$ 或 $F \ge M$ 时，跳过自愿维护。否则通常取 $K=K_0$；若 $K_0 \le 0 \lor K_0 \ge M - F$，改取 $K = \min(\lfloor \text{Available}/2 \rfloor, \lfloor (M - F)/2 \rfloor)$，避免默认值过大锁死 8K 小窗口（F-06）。自适应分支判断的是 **$W$ 是否为正**，即使 $W \ge C$ 不限制软窗口也一样。完整组与受保护下界优先于保留目标。不带参数的 `/compact` 仍单独使用 30% 目标。

#### 3. 改写前缀前的净节省门槛

`internal/agent/maintenance.go` → `minCutSavings`、`maintainWindow`、`commitHandoff`。`plan.before` 和 `plan.kept` 分别计量拟裁剪前后可见的历史；已被 Hold 排除的行不重复计入收益。$\text{After}$ 是包含固定成本和替换开销的投影总量。

$$
\Delta_{\min}(U, F) = \min\!\big(16{,}384,\ \lceil \max(0, U - F) / 10 \rceil\big)
$$

$$
\Delta_{\text{net}} = F + \text{plan.before} - \text{After}
$$

有 Hold 时，`forcedCut := built.Dropped > 0 && (in.Hold.Start < 0 || built.FirstSeq > in.Hold.Start)`。重复报告已丢弃的组不等于再次裁剪。

| 操作 | 准入条件 |
|---|---|
| 自愿水位裁剪、shake 或交接 | 同时要求 $\Delta_{\text{net}} \ge \Delta_{\min}(U,F)$ **且** $\text{After}<M$。shake 必须重建投影，计入存根开销。`fitsView` 将可选视图也计入 $\text{After}$；若超过上限，则不发送该视图。 |
| 自愿自动摘要 | 调用模型前还要求 $\text{plan.before} - \text{plan.kept} \ge \max(\Delta_{\min}(U,F), 4{,}096)$。先计入必需的 `handoffText` 存根，提交前按返回正文重新计价；任一净收益条件不满足或需多丢一组时，拒绝替换。 |
| `forcedCut` | 不用自愿门槛阻止必要选窗；容量、来源、费用与修复约束仍有效。 |
| 显式 `/compact`、来源撤回重投影、`CapacityRetry` | 各有独立路径，不受自愿门槛阻挡。 |

例如，下界为序号 3 时可能固定超过 200K 单位的历史，仅能移除约 2K。若门槛为 16,384，调用摘要模型前就会放弃这次自愿裁剪。

#### 4. 单步工具结果空间

`internal/agent/calibration.go` → `followupRoom`、`stepRoom`；`internal/agent/loop.go` → `Loop.Run`。取已应答窗口的历史容量和按最新路由校准计算的后续空间；缺少预算记录时，后者回退到可用历史容量。

$$
\text{StepRoom} = \begin{cases}
\min(\text{Window.Available},\ \text{followupRoom}), & W \le 0 \lor W \ge C \\
\min\!\big(\text{Window.Available},\ \text{followupRoom},\ \max(A - F,\ 18{,}432)\big), & 0 < W < C
\end{cases}
$$

即使修复向 $H$ 借用空间，最后一项仍限制工具预览。该项的 18,432 单位下限不能覆盖前两项中更紧的限制。这是扣除助手消息、echo 和回执成本并在调用间分配**之前**的总池，不是单条结果的保证额度。

离线回归覆盖：`TestWorkingTokensProjection`（两种投影的预算）、`TestWorkingTokensAdaptiveRetention`、`TestEstimateContextWindowSampleGuards`、`TestVoluntaryCutPricesFinalObservation`、`TestWorkingTokensReversible`（1M → 272K → 640K → auto）、`TestWorkingTokensRepairRoom`、`TestWorkingTokensEarlyNote`；[自愿、强制与显式维护](../../internal/agent/maintenance_test.go)（`TestVoluntaryCutNeedsNetHeadroom`、`TestManualMaintenanceSummaryAndFallbacks`）、[8K 投影](../../internal/agent/context_space_stage3_test.go)（`TestProjectCandidate8KModelClampsCompactSlackWithoutFalseOverflow`）和[已观测窗口](../../runtime/context_graph_test.go)（`TestContextWindowProjectionLatestAnsweredAndReset`）。

**物理溢出，不是 `/space` 缩窗。** `run.projectMaintenance` 先按原子组计算普通后缀。开启维护且 $W=0$ 或 $W\ge C$（工作窗口和物理容量，单位均为上游 Token）时，若物理容量迫使起点越过上次应答起点，可在被排除的前缀中缩短同一候选已观察过的工具回执。不得越过未读结果、待处理图片、状态增量和活动修复底线。`window.ShakeRange` 只改候选副本。设 $A$ 为可用历史容量，$U$ 为可用输入，$T$ 为重新估价的输入，均为校准后的本地估算单位。仅当保留的完整组严格增多且 $T\le U-\lceil A/4\rceil$ 时采用，首次采用时可选视图也须满足该上限。有 Token 或费用硬限时不增加输入。沿用同一起点时复用投影，不重复扣留余量。较小候选不能推进持久维护边界。

`candidateProjection.observeHistory` 在有效性和 Light 之后，可从 `[WindowStartSeq, firstSeq)` 提取有类型的定位信息。已有视图成本为 $V$ 时，含外壳的上限为 $\min(512,\operatorname{ViewCap}(U)-V,U-T-V)$ 本地单位；不足 48、`fitsView` 或来源检查失败时舍弃提示，绝不挤掉历史组。不携带隐藏推理、命令参数、输出正文或可回放摘要。只有接纳回答才能沿用该拼接。两种操作都不改变原始行、`WindowStartSeq`、`ShakeBeforeSeq`、检查/工作流证据或修复账本。`projection.overflow` 区分新切窗与维持起点，并记录可否缩短、实际采用、额外保留组数、未交接原因和实际发出的提示。

### 探针与冻结尾部折叠（Tail Fold）

`probe` 标记探索，不是任务或验证结论。仅当所有工具路由的物理容量已知且不少于 32,000 Token，并且策略允许时才提供。`/space` 不改变工具目录。示例：先 `{"action":"open","goal":"检查解析器"}`，随后 `{"action":"close","outcome":"refuted","finding":"输入已成功解析"}`。打开必填 `goal`，关闭可填 `finding`；均为脱敏单行，各不超过 256 个 UTF-8 字节。按后进先出最多四层。同一助手步骤第二次调用返回工具错误。成功完成时将未关闭的探针记为放弃，不产生工作义务。

`Loop.closeProbe` 从打开操作所在助手行起，止于关闭操作所在助手行**之前**，不包括关闭步骤的任何同批调用。每段连续、完整且已结算的助手/工具组单独计价。不得跨越用户输入、引导、导入、恢复、通知、状态增量、投递、门禁反馈、待处理图片、未读或未结算工作及嵌套证书。缺授权、执行身份或文件残留证据时保留原行。

$$
\Delta_{\mathrm{fold}} = T_{\mathrm{raw}}([s_{\mathrm{from}}..s_{\mathrm{through}}]) - T_{\mathrm{anchor}} \ge 8{,}192
$$

两项均用本地 `window.Estimate` 单位：闭区间内原始公开消息的总和（不含运行期 echo 或像素），减去**整条** `OriginContextView` 锚点消息。等于门槛即可。`refuted` 和 `abandoned` 在关闭时折叠；`confirmed` 保留原文，启用维护且 `Loop.activateConfirmed` 检测到水位压力（$\mathrm{Used}\ge M$ 或容量裁剪）时，在头部维护前激活。这个门槛独立于自愿前缀裁剪。

`Loop.freezeProbe` 冻结不超过 1,024 个 UTF-8 字节：区间、组数、结论、模型标签、相对 HEAD 的路径与 blob 残留、覆盖不全或命令影响未知、最多八条序号/工具/执行/证据见证及溢出和未知计数。后续编辑不改写锚点。`session_context_marks` 保存证书，不替代转录。屏蔽区间内任一行或撤回依赖来源后，整条锚点替换为无正文标记。折叠不推进持久化下界，丢弃区间内观察和 echo，通知 ACK 仍用物理行，隐藏笔记回执时刷新状态。恢复和修复按原始执行历史计算因果下界，但获授权的门禁前折叠只按单锚计价。修复期间不得新增与 `MinRequiredSeq` 起的后缀相交的折叠。需要逐字修改内容时查看当前文件；锚点不是验证结果。

关闭事务检查整个会话中排队和运行的作业，包括上一轮在工作流门禁暂停后保留的作业。自动放弃与 `completed` 同时提交，不提前生效。恢复时先核对区间内每条原始序号及助手/工具配对，再接受锚点。回收先前裁掉的行时只保留当前基线的增量。折叠遮住必要回执时，从受治理的状态生成补偿更新，不读取被隐藏的工具输出。

中断的 `probe` 可能记为 `outcome_unknown`，但标记不能脱离结果单独提交。它无需工作区处置，不使检查失效，也不算经验动作。`probeCertificate.bindExecutions` 要求应准入的工具必须有执行行。允许省略记录的工具中，仅明确无变更的调用可按零影响处理。缺记录的 `job_wait`、`work_unit_update`、`eval`、`apply_experience` 或未分类调用每次增加一项未知，并标记 `partial=true`。

围栏覆盖来源边两端、从打开至关闭应答的请求和消息，以及残留的 `blob` **和** `headBlob`（含删除）。`Loop.activateConfirmed` 跳过被撤回的候选项。发送准入遇到过期折叠时，`Loop.send` 重载标记，用无正文墓碑重建一次；消费者会话围栏仍终止运行。放弃探针超时或无法签发证书不影响已接受的终答。只有当前回合的 echo 边界仍在时，折叠才能回收回合前的历史；已裁掉的助手回放载荷不能从磁盘恢复。

重试和恢复时，即使没有生效的锚点，`Store.AdmitRequest` 仍检查直接针对消息和请求的围栏。墓碑范围外的关闭应答被撤回时拒绝发送，因为只屏蔽正文仍会暴露工具参数。`/space` 排队期间，`Engine.contextPlan` 舍弃旧采样的软起点，即使重复执行 `/compact` 也从 `WindowStartSeq` 重新计价。

### MoveLight：提示已移出窗口的证据位置

旧会话若 `context_base_version > 0` 且没有重置标记，召回下界取保留的重置下界与最后一段连续 Task State 历史首行的窗口起点中较新者。历史有缺口时，可能少召回早期已压缩的证据。空有效性观察保留快照游标；没有游标的退役项继承上一条有效性游标，而非末尾 Light 游标。

`features.moveLight` **默认关闭**，等待受控基准评估。启用后，`Loop.observeLight` 仅在最终发送时、`Loop.observeView` 之后运行，不进入 `EstimateContextWindow`。没有切窗、有效折叠或实际缩减回执时，Light 消息、Token、读取调用、SQLite 查询及 git 操作均为零。切窗、新折叠、回执缩减范围变化或实际工具与任务焦点变化才会触发读取；重复空闲步骤不会。摇落后仍保留的短回执不属于已移出证据。重置前的历史不可召回。

`Engine.moveLight` 通过 `Store.LightFacts` 定位同会话的折叠、已完成执行及文件边、有支持记录的检查和获授权认知节点。`lightNeighborhood` 从可见的文件、符号、工作单元、笔记或声明目标出发。直接命中的事实可通过精确文件或结构化支持键再关联一项事实；仅工具重名不能连边。依次优先选折叠、工具匹配项、物理结束序号较新者，最后按稳定引用排序。最多 16 条线索、16 个不同文件。`lightFileCut` 在工作区快照之间两次采样目标 blob。`renderLight` 对已修改文件标 `[stale: …]`，对不完整证据标 `[unknown: …]`；指针不是证明。Light 不读取跨会话正文、展示思考或 Echo，视图不保存为消息，也不晋升为记忆。

$$
\text{ViewCap} = \max(1{,}536,\ \lfloor U / 50 \rfloor), \qquad \text{LightCap} = \min(2{,}048,\ \lfloor U / 100 \rfloor)
$$

$U$ 为上文的候选校准可用输入。$V$ 和 $L$ 分别是 `window.Estimate` 计算的有效性和 Light 成本，计入角色、来源和退役消息。三者均为本地估算单位，不是上游 BPE Token。`ViewCap(U)` 限制 $V+L$，`LightCap(U)` 在**同一总额内**限制 $L$。两者分别为退役预留空间，与自己的上一条插入项去重。`observeLight` 在末尾门禁反馈前至多增加一条完整 `OriginContextView`；子上限为零或无剩余空间时不增加指针。`fitsView` 还检查可用空间、`maintenance.maxAfter`、费用和推理余量。压力过高、引用超限或 Light 准入失败时，`Loop.send` 先卸载 Light，复核绑定前缀的 Echo，再只带有效性视图重试。两者均不改固定 State 消息，也不确认通知。`admitValidity` 在发送前核验最早围栏游标及所有来源，包括第二跳的桥梁。

关闭 Light 时，有效性配额仍只限制追加，不会逐出仍可准入的已持有前缀。启用时，工作区可能发生变更（包括执行 shell 命令）会触发对已有线索的复核。冷启动只使用成功派发的元数据；只有已呈现或有可见回执的笔记才能提供焦点。

每次读取最多 64 个折叠区间（含撤回屏障）、128 个已答复组、128 次执行、64 项检查和 32 个本地节点。每条工具回执都要有成功结果；摇落组的每条回执都必须已缩减。检查归属引入合格通过结果的步骤，不归属后续摘要编辑。本地节点必须整轮来源已移出，并有匹配的文件目标记录。准入时复核实际逐出范围、屏蔽行、执行时和折叠关闭时的文件版本围栏。

### 日常功能开关

全局或受信任工作区的 `lumencortex.yaml` 可以用 `features` 修改默认值。关闭的工具组在模型看到 Schema 前即被剔除。开关不能越过宿主授权或会话策略。

| 键 | 默认值和适用范围 |
| --- | --- |
| `lsp`、`notebooks`、`workUnits` | 语言服务与工作单元默认开。已有工作流或工作单元状态仍保留对应工具。笔记本默认 `auto`，`true` 常驻原生工具，`false` 同时关闭索引。 |
| `dap` | 默认 `off`；`on-demand`、`auto`、`always` 要求工作区受信任。[适配器命令](dap-debugger.zh-CN.md) 只读全局配置。 |
| `subagents` | ACP 默认开，单次 `agent`/`resume` 默认关，CLI 可用 `LCX_SUBAGENTS=0` 或 `1` 覆写。在 `agents` 中配置委派角色，各子任务独立计费和计预算。 |
| `cognition` | ACP 遵循持久化姿态，`agent`/`resume` 默认启用。开启是持久操作，`false` 不能关闭已开启的数据库。开启只允许显式读取；启动和宿主准备阶段不检索、复验或向首个请求插入知识定位信息。 |
| `moveLight` | 关闭。显式启用后只提示同会话已移出证据的两跳指针。CLI `agent`/`resume` 可用 `LCX_MOVE_LIGHT=0` 或 `1` 覆盖。 |
| `mcpDirect` | 默认关闭，按需选择原生 MCP 工具。`true` 直接提供全部许可的原生规格；显式允许列表始终只直出列表中获准的工具。 |
| `bashPipeProbe` | 默认开。关闭后不再探测 Bash 末条管道被掩盖的失败。 |
| CLI 首次退出自检 | `LCX_FIRST_EXIT_AUDIT=1` 启用，仅适用于自主 CLI 任务。 |
| `reasoningStream` | 默认开。`LCX_ACP_THOUGHT_STREAM=0` 或 `1` 可覆写是否实时发送思考，`reasoning.persist` 单独控制历史展示存储。 |

## 一次 Run 如何工作

中途追加的指令从**待处理**变为**已写入**时只进入一次历史。只有带上这条指令的主请求获得已接纳的回答，才算**已读**。取消、重启和缩窗重试都不能静默丢弃未读指令；所有候选模型都放不下时，运行明确报告容量不足。工具调用标识不合法时，不执行工具，但请求仍计入用量。

`projectCandidateForSend` 取 `F = min(P, I, S)` 保护必须保留的进展。P 是已有进展下界，I 是最早未获答复的图片，S 是最早已写入但未读的追加指令。单位是从零起算的物理消息序号，不是 Token。忽略缺失项（−1），全缺失时 F 为 −1。即使放宽修复下界或缩窗重试，起点也不能越过有效的 F；否则换用可容纳的候选或报告容量不足。

```text
任务目标
  -> 可选 Workflow Contract
  -> 根据任务和权限准备所需信息
  -> 按候选模型的上下文、输出预留和安全余量构造输入窗口
  -> 把有限上下文发送给模型
  -> 检查工具权限
  -> 执行文件、Shell、LSP、MCP 或子 Agent 工具
  -> 保存工具结果并更新索引
  -> 进入下一轮模型请求
  -> 完成或按原因中断
```

持久化历史和单次发送窗口是两件事。Go 使用系统内容、状态、对话记录和工具预算构造窗口，并不要求每轮自动注入整份 Active Subgraph。见 [Go 运行时证据索引](../operations/go-runtime-evidence.md)。

## 首步选择与可选验证

`agent.SystemPrompt` 要求先按任务领域和**交付意图**匹配可用技能目录，再探查工作区。提供 `read_skill` 时按需读取匹配项，不批量加载。技术媒介相同不代表要套用相同的展示形式：独立 SVG 插画可借用运动技巧而不加应用控件。仓库规则、强制工作流和适用的无障碍要求仍然有效。

创建独立产物时跳过无关目录调查；修改已有内容时优先定点读取、搜索或使用小 `limit` 的 `list_dir`，不倾倒 shell 目录清单。`limit` 是排序后最多返回的条数（整数 1–500，默认 500），不限制文件系统 I/O；结果预算还可能截短预览。优先选择能改变交付结果或支撑重要结论、成本最低且获准的观察。履行必要义务后，若继续检查只能重复已有证据，就停止并说明尚未验证的部分。

工作流可以规划本轮已提供的原生工具，或经本轮 `select_mcp` 能发现的获准工具。选页本身不满足任何结果条件，包括泛化的成功条件；新页从后续请求起才生效，并重新检查授权。Host 冷启动先发现工具，再判断可达性，最后才执行自动推理级别选择。

大体积技能分开读取。正文超过单次调用可用的对话预算时，`read_skill` 会提示超限而不返回残缺指令；可单独读取或扩大窗口。

用户明确免测时，模型不自行编写测试，也应跳过自行发起的浏览器预览、截图、脚本检查等核验循环，即使技能通常建议这些步骤。若明确要求交付测试文件但免核验，则只编写、不运行。这是行为指令，不是自然语言权限过滤器。`Loop.Run` 仍执行宿主策略、Workflow Contract 与必选 Checks。无工作流的交互回合修改工作区后仍可触发必选检查；失败会让工作保持未解决，而不阻止对话回复。免测既不添加也不解除门禁。

## 步数、取消和超时

`execution.budget.maxToolCalls` 限制整次运行，区别于每步上限 `MaxToolCallsPerStep`。设生效上限为 $L$，已占用量 `Spend.ToolCalls` 为 $U$，均按次计，不是 Token。`Spend.toolRoom` 在 $L>0$ 时返回 $R=\max(0,L-U)$，否则返回 $-1$（不限）。每步裁剪后还剩 $N$ 个调用时，`Loop.Run` 在有限额时仅保存前 $\min(N,R)$ 个，不限时全部保存；超出部分不执行，也不写结果。

`Loop.Run` 与 `callbackDispatcher.Call` 共用 `Spend.reserveTool`，顶层工具和 `eval`、`apply_experience` 的每个嵌套动作分别计次。$R\ne0$ 时 $U'=U+1$，后续失败也不退还；$R=0$ 时拒绝且 $U'=U$。例如仅剩两次时，`eval` 加一次嵌套读取即可用完。已入库的同批后续写入调用会得到配对的 `tool_not_started` 错误，不会执行。嵌套拒绝不增添转录行。`Spend.admitTools` 在下次模型请求前以 `interrupted/budget:tool_calls` 中断运行。

无人值守时，先明确验收条件，再设截止时间或请求上限。默认任务提示要求沿最短安全路径先交付可运行结果，逐项验收，有缺口就修复并复验。达标后，只有用户明确要求优化时才继续，且只保留有实测收益的改动。提示词不是验证器，必须满足的条件请配置为已批准的检查或工作流。交互回复仍只结束一轮对话。

调用 `Engine` 时，`Verification.RequireSemantic` 需要配置 `semantic` 检查或启用评审。`Verification.RequireIndependent` 必须显式开启 `AgentOptions.Review.Enabled`，仅配置检查或设置 `Verification.Review` 不会授权调用评审模型。缺少验收来源时，运行在自动推理强度判定和主模型请求前以 `failed/config` 结束，可更正选项后重新启动。已在等待的人工审批优先。任务需要的检查未获批准或批准失效时，以 `failed/spec_unapproved` 结束，不让模型代替宿主审批。开启验证后，完整提案先经过 `BeforeVerification`，再执行必需检查。每份提案的必需语义检查只计一次，非 Git 工作区也不会重复执行。
若补充语义检查改变了工作区指纹，先前通过的结果不再计入验收，复验受原修复次数限制。只读问答不会因为开启了咨询性评审就执行项目检查。

验证器和独立评审使用与主任务相同的有界目标（用户简报优先，否则用会话目标）。截断回复、带工具调用的回复、不是单个含 `passed` 和 `findings` 的 JSON 对象的回复均不能证明通过。字段名必须精确且唯一，单条发现内部也一样。最多保留 16 条发现，但排在其后的阻塞项也参与裁决。钩子要求继续后，只有提案、证据和已知工作区指纹一致，才可复用必需评审的通过结论；否则需要新证据，不重复调用评审。

`prepareReview` 用实际编码后的请求计算 `I = window.Estimate(request.Messages)`（本地估算 Token，不是上游计费 BPE）。模型上下文为 `C`，输出预留 `O = min(2048, 显式输出上限)`，未设时为 2048。只允许 `0 < I <= C - O`；`Loop.reviewAdmission` 与发送使用同一个模型和同一份请求，最多发送一次。无报价接口的自定义评审按 `max(1, window.Estimate(req))` 估算。`Final` 按 UTF-8 边界分为每段不超过 16 KiB 的片段；初始 `b = min(答案字节数, 128 KiB)`。上下文或 256 KiB JSON 限制放不下时，在本地按 `floor(b/2)` 递减，无可用候选则拒绝发送。局部输入首尾最多分别保留 `floor(b/2)` 和 `ceil(b/2)` 字节，向内对齐字符边界，记录未覆盖的左闭右开字节区间。仅 `full`、`chunked_full` 能决定验证通过，`partial_truncated` 不能。

`Engine.RunOutcome(ctx, sessionID, epoch)` 查询指定轮次，0 表示当前轮。没有回执时不沿用上一轮结果。`TaskCompleted` 表示回合结束；`VerificationPassed` 要求覆盖完整且有实际验证依据；`DeliverySucceeded` 还要求产物或交付契约核验通过、收尾成功且没有未决门禁。执行、产物、语义、报告四层分别记录证据关联与缺口。必需声明要匹配真实证据 ID；评审可读取批准检查的退出码、脱敏变更摘要和已读指令，不读取展示思考。

`BeforeVerification`、`AfterVerification`、`Stop` 和 `Completion` 钩子若按失败关闭策略报错，运行以 `interrupted/hook_denied` 中断，不让模型空转。安全钩子明确驳回时可在限额内纠正，超限仍拒绝并中断；普通非安全驳回保留原放行上限。新一次运行重新计算限额。

- Desktop 默认不指定步数上限。在「运行 → 最大步数」中填入正整数可设置上限，清空则跟随模型配置；模型未配置时不限步数。
- 原生交互会话中，如果同一组 1–4 步的工具调用、参数和结果连续出现三轮，且下一次请求的上下文和预算有余量，系统会提醒模型复用结果或换个方法。模型回复后，提示会出现在对话中。持续重复期间最多提醒一次。新指令、工作区变更或等待未完成的任务会打断计数。提醒不会中断运行、跳过检查或取代显式预算。
- `MaxSteps=0` 表示未指定；`-1` 表示不限制；正数由 Host 设置上限。
- `agent` 和 `resume` 的 `LCX_MAX_STEPS` 沿用上述取值。`LCX_MAX_TOKENS` 接受非负整数，`0` 沿用默认值。`LCX_MAX_TOOL_CALLS_PER_STEP` 可设正整数上限，`0` 和 `-1` 均保留模型配置中的上限。格式错误、越界或整数溢出时拒绝启动本次运行，不静默取消限制。
- 一轮模型响应和工具执行算一个 Step，HTTP 重试不额外消耗 Step。
- 主循环收到完整的非长度截断回复，但没有工具调用且正文为空或仅含空白时，每个 Step 最多向同一候选模型重发一次。首个空包不写转录、不回送推理；信封结算为 `unknown`，原因 `empty_response`（已发送，未保存回答），`llm.complete` 附带 `discarded: empty_response` 和请求 ID。两次请求均计入用量与花费。重发仍检查预算、取消和撤回围栏；输入与准入约束不变时沿用原前缀。第二次空回复照常入库，以 `interrupted/empty_response` 中断。长度截断不触发此重试，空的截断回复仍为 `interrupted/output_limit`。
- 达到步数上限时，状态为可恢复的 `interrupted/max_steps`，不能算成功。
- Host 取消、调用方取消和显式 Deadline 会传递到准备阶段、模型请求、重试等待、工具和受管理的子任务。
- Run 结束前会处理自己拥有的子任务和后台 Job。

## 工作单元验收

`work_unit_update` 的 `evidence` 对每个 `requiredEvidence` 项都要给出对应的 `requirement` 和非空的 `ref` 或 `summary`。例如：`{"id":"fix","status":"completed","evidence":[{"requirement":"调用路径","ref":"tx.go:18"}]}`。传入 `evidence` 会替换整份列表，省略则沿用已记录的证据。完成后不能删掉必需证据。引用用于说明发现，不代表检查通过。

只有处于 `active` 或 `verifying`、依赖已完成且证据齐全的单元，才会在申请完成时运行检查。带检查的新单元不能预设为 `completed`。普通任务或工作流终态阶段还有未完成单元，但不允许调用 `work_unit_update` 时，运行在下一次模型请求（包括自动推理强度判定）前以 `failed/config` 结束，保留未完成单元。已在等待的人工审批优先。前置阶段仍可推进到允许更新的阶段，普通对话也可保留未完成单元。

### 按请求核对用量

调用只读工具 `usage_status`，参数为 `{}`，可按 `self`、`descendants`、`activeChildSlots` 和 `childSlotLimit` 规划工作。不能指定会话 ID；`providerQuota: "unknown"` 表示没有供应商余额观测，不预占额度。`wait_subagent` 在终态时可返回该子任务及其后代的 `subtreeUsage`；活动中或已撤回时不返回。用量只作为工具回执，不改系统指令或 Task State。

`Store.UsageLedger` 对可见会话去重。每会话的上游输入、缓存读取（已含在输入内）、输出和总 Token 分别按 $X=\max(X_{会话},\sum X_{步骤})+\sum X_{辅助}$ 计算，单条回执 $T=\max(total,input+output)$。请求次数为 $\max(N_{会话},N_{步骤},N_{主请求+评审})+N_{辅助}$，排除已证明未发送的信封。`ExactUsagePrice` 仅采纳 `Cost.PriceUsage` 的精确目录价；`pricedUsd` 是已计价回执的美元之和，`unpricedTokens` 为总量减去已计价 Token。`WithCurrentStepPrice` 补入自身当前步骤的报价，不重复计入 Token。历史步骤缺报价时不重定价，缺失用量不补估算值，因此不是账单。`Store.ActiveChildSlots` 按已持有的锁计数，包含启动前的预占。

`agent_steps` 只记录被接纳的回答。用 `projection.requestId` 关联 `llm.complete`，再按会话、运行、用途、步骤和从零开始的尝试序号分组。每个请求只计一次，不能把步骤和事件相加。被丢弃的回复、辅助压缩各有独立请求；发送失败不另算一次完成。`inputUsage` 拆分输入，推理已包含在 `completionTokens` 中，不再加进 `totalTokens`。区分已知、推导、不可用及不适用缓存写入；旧行缺字段不代表实测零。用量回执只保存计数，不含推理文本。

## 工具与权限

已授权的 `read_file` 按内容而非后缀识别 PNG、JPEG、GIF、WebP（单图 10 MiB，批量源文件总量仍限 4 MiB）。回执含路径、`mediaType`、`width`、`height` 和 `bytes`。行范围、修订号和锚点仅适用于文本。顶层读取成功且当前模型支持图片时，可在整组工具共享的 4 张图片和结果预算内附图。纯文本模型、嵌套求值或名额用尽时只返回元数据。只有 `read_file` 和原生 MCP 调用可以提供工具图片。与用户附件不同，这些像素只在当次运行中使用，不写入转录文本、钩子、诊断或冷恢复。

**MCP 工作集（ADR-0021）。** `Engine.assembleTools` 绑定 `features.mcpDirect` 和当回合获准的 ClientMCP。`StepTools` 与 `discloseMCP` 在披露前先应用策略和授权。默认即使只有一个 MCP 工具也按需披露。宿主或工作流给出非 nil 允许列表，或 `mcpDirect: true` 时，直出获准的原生规格；拒绝选择器不会强制切换直出。无可用工具时不提供选择器。

`selectMCP` 精确匹配原生全名，或在名称和描述中匹配全部查询词，按原生名称排序。零基偏移后剩余 $n$ 项；$t_j$ 为按注册权限呈现的规格；$R_k$ 为前 $k$ 项名称和可选 `nextOffset` 的 JSON 回执字符串；$S$ 为 `Loop.Run` 扣除预留后的单调用份额；$P$ 为**换页前实际发送**的原生 MCP 规格。$E(x)$ 为 `window.Estimate(x)`，单位是本地估算值而非上游 BPE。`stepRoom` 已扣除旧页，只预留净增长：

$$G_k=\max\left(0,\sum_{j=1}^k E(t_j)-\sum_{p\in P} E(p)\right),\qquad k^*=\max\big(\{0\}\cup\{1\le k\le\min(6,n):G_k+E(R_k)\le S\}\big).$$

零表示工具报错、原页不变。每步最多一次成功选页，从同批份额预留 $G_{k^*}$，下一步**替换**而非累加。`stepOffer` 逐步重查可见性；`projectRows` 按候选实际发送的切片计 $B_{tools}=E(\text{presentStepTools}(\ldots))$，不沿用逐项估算。切页可能使绑定前缀的回放失效。`EffectivePrompt` 显示新运行的首步（`deferred` 不等于拒绝），`ToolSchemaCost` 计初始目录而非后续选页。报告不启动服务，运行启动时可能发现先前缺失的目录。动态客户端工具要求回合上下文、会话均匹配。每次新运行（含 Resume）都从未选页开始，回执不是授权。原生调用保留权限检查、执行记录和图像配对。

运行准入时按宿主和权限装配工具。独立 CLI 没有其他可召回来源时不提供 `recall`，没有 Agent 调度器时不提供唤醒工具，没有子任务或管理能力时不提供工作消息入口。`reference_suggest` 仅用于交互模式。新增历史等到下次运行再装配，实际读取仍检查撤权围栏。同一回复中的调用按声明顺序执行，逐次处理工作流与执行记录。

助手回复和它的全部工具结果必须整体进入下一次请求。可裁剪视图通常共享可用转录空间的一半。小窗口的单次调用可借用空闲容量，将总份额提高到最多 12,288 Token，前提是额外份额不挤占当前历史。回复、推理回送和消息封装始终计入预算；未用完的份额顺延给后续调用。

`read_file` 可能只返回较短的 UTF-8 预览（`truncated: true`）；锚点页放不下就报错，不登记未展示的行。`search_text`、`find_files` 和 `list_dir` 只保留完整条目。可减少文件数、缩小路径或行号范围继续读取。前台命令也可能缩短输出，有 `middle` 句柄时可用 `read_output` 回读。`job_wait`、`job_status`、`job_output`、`task_inspect`、`list_subagents` 和 `wait_subagent` 可缩短输出或详情，保留核心状态与身份；必要回执可能超过份额。预算不会拆分或改写已落库的组；切换模型或必需前缀增大后，不保证同一步仍能装下。

搜索、Job 和子会话的工作流判定、后置钩子与血缘检查使用原始回执，不依赖转录中的裁剪视图，也不会重复读取或确认消费。如果按路径分组能缩短 `search_text` 的转录，`lines` 中就用 `行号:字节列号|正文` 标记命中行，`行号|正文` 标记上下文，重叠行只出现一次。直接调用工具仍逐条返回匹配结果。

- `read_file` 保留 `path` 和可选的 `anchors`、`start_line`、`end_line`。也可只传 `files`，包含 1～8 个同样的对象。存在逐路径调用前守卫时只提供单读。整批参数校验后才打开文件。`results` 按原顺序返回从 0 开始的 `index`、`ok` 和文件视图或错误。源读取总量上限 4 MiB，编码后 JSON 上限 128 KiB（Eval 回调 64 KiB）。普通预览按 UTF-8 字符边界截断并标明 `truncated`，超过编辑上限的文件不给 `rev`。放不下的锚点页不会登记，需缩小行范围。单个普通读取仍以 128 KiB 文本为上限。
  是否为二进制只看读取内容中有无 NUL 字节，不看扩展名。4 MiB 以内检查整个文件，更大的文件只检查普通预览的前 128 KiB。遇到含 NUL 的块立即停止读取，返回错误，不返回正文也不登记编辑快照。结果预算不足时，单读错误可缩短过长的路径。批量读取时仅该项报错，按实际读取字节扣除源配额。检查二进制资产的元数据请用脚本或命令行。无 NUL 时，普通预览仍用替换字符显示无效 UTF-8 字节，锚点读取则要求有效的 UTF-8。
- `search_text` 默认对 `query` 作区分大小写的字面匹配。`regex: true` 选择 Go 正则，可用 `foo|bar` 表示多选；`ignore_case: true` 忽略大小写。`path` 限定目录或文件，`glob` 过滤路径，`context`（0～5）在 `before`、`after` 中给出上下文。每个命中行只计一次，行号和首个匹配的字节列从 1 开始。示例：`{"query":"func\\s+\\w+","regex":true,"glob":"src/**/*.go","context":1}`。
- `find_files` 的 `pattern` 与搜索用的 `glob` 都支持文件名、相对工作区或指定目录的路径、匹配零到多层目录的 `**` 和 `**/*.{ts,tsx}`。文件名查找包含点文件和被忽略的名称。内容检索跳过隐藏文件、二进制文件，读取项目内 `.gitignore`、`.ignore` 和 `.rgignore` 常用规则，不读全局 Git 配置。
- `edit_lines` 使用行锚点，`edit_go` 按 Go 符号编辑。新建首个 Go 文件后即可使用，不必重启。

检索统一使用 Go，不依赖 `rg`。两种检索都不跟随符号链接，不进入私有状态、`.git`、`.lumencortex`、`node_modules`、`dist`、`build`。`limit` 默认 200，最大 1000。遇到 `truncated` 请缩小路径或 glob。限制包括 20,000 个条目、64 层目录、512 KiB 结果、单文件 1 MiB、内容合计 32 MiB。正则和忽略大小写搜索还限制表达式复杂度及匹配工作量，跳过超过 64 KiB 的行。

前台 Bash 命令成功，但最后一条管道的前序阶段出现非零且非 141（SIGPIPE）的退出码时，`pipe` 列出各阶段退出码。例如 `false | head` 可返回 `exitCode: 0`、`OK: true`、`pipe: [1, 0]`。这是诊断提示，不开启 `pipefail`。用户自设 EXIT trap 或转后台时可能无法采集；缺少该字段不代表各阶段都成功。

非 Git 目录下，即使未安装 Git，也可用有界的元数据扫描区分工作树是否变化。缺少 Git 时，工作区或任一物理祖先目录存在 `.git` 就不回退；权限拒绝和执行异常仍按可能变化处理。扫描跳过私有状态和忽略的重目录，不跟随符号链接，超过 4096 个条目或 100 毫秒即放弃。不能确定时仍按可能变化处理。摘要不是内容证明，Bash 仍会使运行时证据因效果未知而失效。

有受管队列时，前台 `bash` 默认等待 `execution.softTimeoutSeconds`（60 秒），可用 `yield_sec` 显式改为 1–300 秒。等待计入总时限，不延长截止时间。让出后原进程转为 Job；`mode: "background"` 直接提交后台。可能转后台的命令不参与精确回放。`execution.leaseSeconds`（默认 3600 秒）从进程启动计时；显式 `timeout_sec` 受 `execution.shellMaxTimeoutSeconds` 限制，与运行硬截止一样不能续期。

`execution.watchdog` 在本地判断进度，不调用模型；兼容字段 `model` 仅在未指定 `enabled` 时决定是否默认启用。获准运行的进程仍存活、有新增输出且未检测到交互提示时，最多自动续期 `maxRenewals` 次（默认 4 次）。否则唤醒 `job_wait`，由所属会话在 120 秒内调用 `job_extend` 或 `job_cancel`。Host 提供实时 `job.lease_expiring` 提示，ACP 用 `session_info_update` 的 `_meta["lumencortex/leaseExpiring"]` 发送任务 ID 和 Unix 决策截止时间。仅宽限期已过且会话空闲时按 `lease_expired` 回收。

`auto` 模式通过 `use_extension` 调用：先 `action: "describe"`、`extension: "notebook"`（受信任且允许调试时也可选 `"debugger"`），再以 `action: "call"`、同一扩展名、`method`、`params` 执行。说明只进入结果，不改顶层工具前缀；`/debug off` 撤销调试授权。

`job_status` 与 `job_output` 返回相同的有界状态和输出视图，但保留各自的权限与工作流名称。允许其中任一入口、且无需独立调用前守卫时，`job_wait` 可直接返回最先完成任务的有界输出。等候超时不消费输出、不取消任务。读取失败时 `outputError` 与完成信息同时返回。

自主任务或带工作流的会话不能在本次运行的 Job 仍排队或执行时结束。若 Job 在模型生成回答期间结束，且终态通知仍待投递，Core 会驳回这次回答，下一步带上通知再报告。通知不代表已读输出，也不证明任务成功。进入已满足条件且 `allowedTools: []` 的报告阶段后，每步先在本地等本次运行的 Job，合计最多 60 秒，不超过普通工具截止点。等待不消耗模型请求或工具次数；等候超时不取消 Job，也不放宽验收、步数或预算限制。普通顶层对话和人工审批等待可以保留 Job。

`bash` 的某个输出流超出结果的显示上限时，结果会在该流里加上 `middle`（`handle`、`from`、`to`）。`read_output` 凭这个句柄分页取回中段，每页最多 32 KiB，也可以用 `find` 跳到下一处字面匹配。没有保存下来的字节标在 `lost` 里。每个流只保存前 16 MiB，每个 Session 最多 64 MiB；删除 Session、超过 `execution.jobRetentionDays`，或需要给新输出腾空间时，保存的内容会被清除。只有执行该命令的 Session 能读取，并且当前权限必须允许 `bash`。

### Agent 定义与主机并发

主会话 `agent` 用 `@default`，只读规划 `ask` 用 `@plan`。默认委派角色为只读搜索 `explore`（`@smol`）、隔离写入 `worker`（`@task`）、只读审查 `reviewer`（`@slow`）、机械修改 `sonic`（`@smol`，low）。`security-reviewer` 和 `thread-historian` 需显式启用。禁用角色不进入工具枚举；禁用默认角色后需指定可用角色。

按优先级从受信任项目 `.lumencortex/agents/`、`.agents/agents/` 和全局 `<globalDir>/agents/`、`~/.agents/agents/` 加载 `<id>.md`。用 YAML 前言声明 name、description、use、policy、model、effort、serviceTier、enabled，正文是 Markdown 指令。`agents.<id>` 只需覆写 enabled、model、effort 或 serviceTier。支持 128 个自定义角色，描述 4096 字节，正文 128 KiB，委派工具展示目录限 6 KiB。

共享 `.agents/agents` 中的不兼容文件逐项告警并跳过，原生目录仍严格校验。受信任项目的 Markdown 前言优先于全局覆盖。专职子代理显式配置的档位可以高于父级单步自动分类，但仍受父级显式上限、宿主限制和 `effort.subagentMax` 约束。Git 工作树不能隔离命令，委派的工作区写入者不继承完整 Shell 权限。

全局并发默认值 / 上限：Agent 16 / 64，每父会话子任务 8 / 32，后台命令 16 / 64，语言服务器 16 / 32。LSP 启动、请求、空闲分别 45、30、1800 秒。受信任工作区默认调试会话 3600 秒且允许求值，可显式关闭。GUI 启动的工具链可通过全局 `execution.pathPrepend` 与非敏感 `execution.env` 补齐环境。

Unix 下在登录 Shell 初始化 PATH 后再前插配置目录。工具子进程不再自动继承绑定给 Provider 的凭据；如特定受信任 MCP 服务需要凭据，请单独显式引用。

LSP、MCP 工具只有在对应服务可用且当前权限允许时才会提供。所有工具都经过同一个权限门禁。

权限策略：

- `read-only`：读取工具和当前 Run 自己的状态工具。
- `workspace`：读取和工作区写入，不允许 Host Shell 或外部 MCP 写入。
- `full`：允许已配置的读取、写入和执行工具。

`read_output` 也可使用 [MCP 大输出回执](plugins-mcp-templates.zh-CN.md#工具结果) 中的句柄读取完整的脱敏文本。

## Working Notebook

Run 可以保存自己的 Markdown 工作笔记，用于计划、检查清单、发现、实验、决定和交接。笔记是辅助工作记忆，不是 Task State；不能靠笔记声明任务完成，也不能把检查标记为通过。

笔记有版本控制和大小上限。冲突时必须重新读取，不允许覆盖其他版本。

## Session 和恢复

Session 保存消息、工具轮次、上下文历史、模型信息、Token/请求用量、状态和最终输出。

恢复时沿用原 Session 的历史和累计信息，但会创建新的 Run 身份。取消和失败原因会持久化；不能把中断伪装成完成。

## 任务交付检查

Host 可以提供明确的交付合同，指定文件、分支或提交要求。Core 在 Agent 执行结束后独立检查交付证据。

交付检查不是 Agent Loop 的完成门禁，也不等于语义正确性证明。执行状态与交付状态分开记录。只有 `verified` 才表示合同要求已被检查满足。

Host 可以主动要求模型补齐交付。设置 `LCX_DELIVERY_STOP_HOOK=1`（默认关闭）后，CLI 注册 `cli.delivery` Stop Hook：运行即将完成而合同状态为 `failed` 时，它驳回结束并列出缺少的内容。验证不可用、Hook 自身失败，或距 `LCX_DEADLINE` 不足 120 秒时，它放行；驳回次数受 Hook 上限约束。它通过 `Engine.ObserveDelivery` 读取合同，不加锁，也不写入任何记录。`delivery` 仍由运行结束后的检查决定。

`LCX_FIRST_EXIT_AUDIT=1`（默认关闭）让 CLI 在一次调用的主会话中至多追问一次：题面未明示的关键假设，是否有不依赖实现中同一假设的独立工具证据？仅在证据不足时，总共运行 1～2 个最小独立探针。若探针证伪假设或发现真实缺陷、遗漏，必须先修复交付物并重新验证，再结束。证据齐全时直接简短作答，不做投机性修改，也无需提交审计报告。`cli.first_exit_audit` 排在 `cli.delivery` 之后，交付拦截不消耗自审机会。钩子失败放行，仅在没有截止时间或剩余至少 240 秒时启用。
当前没有可用工具，或本次通过依赖唯一一次独立评审时，跳过可选自审，避免改写后的答案失去评审依据。咨询性评审本身不阻止自审。
进入交付预留时间、工具窗口有耗尽风险、剩余步数或模型请求数不足以做一次探针并回复、再用一次工具就无法进入下一轮，或预算已不足以再次接纳上一份输入时，跳过可选自审。Stop 提示 `detail.probeBudgetAvailable` 不预扣预算，真实用量、重试和修复仍可能触发上限；必需检查和宿主拒绝不受影响。
两者共享 Stop 上限：连续驳回三次后，自审不能强制追加下一轮。

## 资源诊断

`lcx health --resources` 显示本次 CLI 打开的 Engine，**不是**驻留 Daemon。宿主可调用 `Engine.ResourceSnapshot(ctx)`，也可以读取 `Engine.DiagnosticStats().Resources`（导出包清单中的 `stats.resources`）。Daemon 本地的 `WorkspaceManager.ResourceSnapshot` 对进程只采样一次，分别列出就绪和静默中的 Engine。Host IPC 契约不变。观测不进入模型上下文、任务状态或准入判断。

- `resource.ObserveProcess`：`heapAllocBytes` 为已分配的 Go 堆，`heapInuseBytes` 为使用中 Go span 的字节数，`sysBytes` 为 Go 运行时从系统取得的字节数。它们和当前 RSS（Linux 驻留页数 × 系统页字节数）、Darwin `physFootprintBytes` 存在重叠，不能相加，也不是工作区显式预留的 `reservedBytes`（默认软硬阈值 768 MiB / 1 GiB）。Daemon 准入仍默认使用 Go `HeapInuse`。
- `walkChildren`：`children.rssBytes` = 可达受管 PID 去重后的 RSS 之和，不含 Core。LSP、ACP 和后台 Job 从登记跟踪到回收。Darwin 包含专用进程组成员，Linux 经 `/proc` 遍历命令和守护进程的子树，不统计已被重新托管的后代。共享页可能被多个进程计入。`available` 且为零才表示实测为零；`unavailable` 表示没有平台支持，`unknown` 表示采样不完整（含取消、登记变动或超出 512 个进程）。缺失读数用 `null`，不以估算补齐。
- `resource.ObserveSQLite`：`databaseBytes` 和 `walBytes` 分别为库文件和 WAL 的长度；库存在但 WAL 不存在时 WAL 记零。连接忙或采样失败时 `pages` 为 `null`。`pageSizeBytes` 是每页字节数；`pageCount` 包含空闲页 `freelistCount`。设 `cacheSize` 为 $c$、页大小为 $p$，缓存名义目标为 $cp$ 字节（$c\ge0$）或 $-1024c$ 字节（$c<0$，按 KiB 计）。缓存设置不等于实占内存；驱动不暴露 `sqlite3_db_status`。不额外打开数据库连接，不执行检查点。

## 数据存储

默认使用工作区状态目录中的 SQLite 数据库，保存 Session、消息、步骤、知识图、事件、索引和笔记。SQLite WAL 支持独立读取者。

## 相关文档

- [执行流程](../architecture/execution-flow.zh-CN.md)
- [Workflow Contract](workflow-contract.zh-CN.md)
- [Provider 配置和重试](go-provider.zh-CN.md)
- [安全与信任](security-and-trust.zh-CN.md)
- [Agent Hub](agent-hub.zh-CN.md)
