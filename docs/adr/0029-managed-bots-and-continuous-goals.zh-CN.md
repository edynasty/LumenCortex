# ADR-0029：受管 Bot Home、持久化 Goal 与持续执行

- **状态：** Accepted（接受架构契约，各切片另行验收）
- **日期：** 2026-12-29
- **负责人：** LumenCortex Owner 与 Core 维护者
- **取代 / 被取代：** 无（增量修订草案见 [ADR-0030](0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md)，切片 5–6 **计划中**）
- **相关决策：** ADR-0013、0016、0017、0018、0019、0021、0023、0025、0026、0027、0028、0030
- **英文原文：** [Managed Bot Homes, durable Goals and continuous execution](0029-managed-bots-and-continuous-goals.md)

## 背景与决策

Session 记录对话，Run 记录一次执行，Agent 是执行预设。三者都不代表一个能在客户端离线后继续受托、跨项目工作、积累稳定偏好的长期主体。定时发送提示词不能证明进展、核对中断前的副作用或约束累计费用。永久保留 Attachment 则混淆客户端与执行者的生命周期，并可能启动无关调度。

Muse 是 daemon profile 内首个全局、多工作区 Bot。五条不变量：**Bot 是长期主体；Goal 是跨 Run 控制对象；恢复先核对副作用；授权、预算、验收和熔断归 Core；外部 Harness 以真实能力为准。**

复用 Engine、RunSupervisor、Loop、SQLite 迁移、锁、执行证据、Scheduler 与 daemon IPC。不另建 Run 真相、调度器、Provider Runtime 或公网控制端点。外部业务通过授权的 MCP 和 Skills 集成，Core 不内置各 SaaS 的 OAuth。持续模式是会话级开关，默认面向 Bot / 后台，不全局开启普通交互会话；开关本身不授权 Goal。只有获批的 Routine 可以主动找活。

## Home、身份和可见性

`<stateDir>/bots/<botID>/` 下：

| 路径 | 职责 |
| --- | --- |
| `bot.json` | 版本、稳定身份、显示名、期望启用状态、Agent、修订号和数据库身份；不是授权 |
| `SOUL.md` | Owner 定义的人格、风格与长期行为偏好，低于 Core 规则 |
| `MEMORY.md` | 经确认的稳定偏好和长期事实 |
| `skills/<name>/SKILL.md` | 标明来源的私有执行知识，不能授予权限 |
| `work/` | 私有 Engine 工作区，不作为普通项目开放 |
| `state/` | 显式绑定的 Core 状态目录，含 `lumencortex.db` |

校验 ID、私有权限、规范路径和目录身份，拒绝链接、半初始化、身份不符及数据库替换。文档限长、敏感检查、加锁比较预期摘要并私有原子发布，返回新摘要与修订。冲突先重读；发布结果未知先核对。可明确清空 Memory。禁止自动导入、凭证、对话、推理、任务进度（Goal / Task State）和代码知识（Cognitive Core）。引入外部事实前须能记录来源和处理撤回。

`disabled → starting → ready`；启动失败为 `faulted`，授权失效为 `blocked`，显式恢复或重新授权后才可继续；停用经过 `stopping`。daemon 关闭释放所有权但不修改长期启用意图。常驻 Home 不伪造 Attachment，不出现在项目接口、列表或事件中；普通文件工具不能访问。共享池容量、静默和排空流程。不能自动信任 `work/`、继承项目指令、启动未授权 MCP、任意 Shell 或旧调度。恢复所有权、核对后才准入。切片 1 仅手动有界原生 Turn。

Turn 有独立 ID、来源、授权修订和可选绑定。模型消费之前持久化意图并取得租约；**在现有 BeginRun 事务中**关联 `(sessionID, runID, epoch)`。准入后由 Supervisor 托管，不依赖连接。依据权威结算，不从执行者消失推断成功。Home 库存控制记录、绑定、操作和引用，不复制对话。目标 Engine 拥有实际 Run 和副作用；跨库用意图、唯一准入和工作区、数据库实例、Session、Run、epoch、dispatchID 核对，不做跨库外键或事务。

## 三类租约与撤销

- Engine Reference 只为当前操作持有确切工作区实例及其数据库代际，不是权限或 Attachment。获取与最终空闲回收、主动关闭封口共用锁，释放幂等，最后一次释放重置空闲时间。不能按短 TTL 强收活跃引用，等定时、事件或卡片时释放。静默拒绝新引用，停机先取消并等释放再销毁。
- 持久化单跑者租约有所有者、有限期限及单调递增 Fence。切片 1 在 Home 内串行手动 Turn。后续 Goal 在同一事务中核验修订、准入条件和授权，递增 Fence，创建唯一未完成 Attempt 并预留预算。关键提交和副作用校验所有者、Attempt、Fence、授权版本。过期进入核对，不能直接重跑。
- 两者均不替代现有 Session Run Lock。有效权限是当前主体、来源授权与代际、Bot / Goal 授权、精确工作区 Scope 和 Trust、Agent 上限、Harness 能力及调用策略的交集。不复制 Token。绑定仅表示依赖，不授权文件访问或派活。准入和受保护动作前检查当前权限。显式撤信、全量配置、外部改文件、授权或范围变化、到期和实例替换均需处理，不依赖下一次 RPC。先使旧版本失效、阻塞绑定和待执行动作，再精确取消相关 Run / Job、作废旧卡片、核对结算并释放。重新信任不自动复活旧动作。

## 切片 2 的原生执行上限

受管 `read_skill` 的 `fitSkillResource` 限制 JSON 正文为 $B=16384-256=16128$ 字节（总上限减 Loop 截止信息预留），与现有 Token 检查分别生效。必要时从至多 $B$ 字节开始，将保留前缀长度减半并向下取 UTF-8 边界，直至转义后的截断结果可容纳。空内容仍超限则拒绝。不能为命中缓存而重写已发送的工具结果。

`Store.ClaimGoal` 按维度使用 $A_d=L_d-S_d-R_d-U_d$，即批准总额减去互斥的已结算、活动预留、不确定额度。唯一活动 Attempt 预留 1 次 Run、$Q_r=\min(8,A_r)$ 次逻辑请求、$Q_t=\min(8,A_t)$ 次技能读取及 $Q_m=\min(120000,A_m,D-s)$ 毫秒；$s$ 为开始、$D$ 为绝对截止，均为 UTC Unix 毫秒。次数、请求或时间为零拒绝准入；工具为零只禁止工具。更严的原生上限仍生效。固定 300 秒租约覆盖执行及清理，过期不得接管重跑。决策模型、子任务与派活未开放，不复制预留。

`settleCampaign` 按已准入 Run 和唯一 Envelope 结算，确认未发送则释放，发送不确定则冻结；工具按准入计次。可证明结束于 $e$ 的活动毫秒 $S_m=\max(0,\min(e-s,Q_m))$，丢失执行期间证据则冻结 $Q_m$，等待不顺延 $D$。上游输入、输出 Token 各计一次，缓存读写为输入子集，不加到总数；无法观测的 Usage 和账单为未知，不能当零。本档不提供 Token 或货币硬限额，目录估价不等于真实账单。

`goalEvidence` 得到当前验收位集 $W$，`finishGoal` 在本 Episode 内记录 $H'=H\cup W$。若 $W\setminus H$ 非空，停滞计数清零；否则有效但未通过的一次尝试加 1，纯等待不变，达到 3 次停止。验收只用当前证据，不用历史并集；先验收再判断耗尽，Watch 完成一轮不续费。JSON 字段契约只验证交付格式，不证明陈述为真。

## Goal、决策和恢复

`draft → 授权 → ready → running → evaluating`；仅 `ready` 可竞争执行。评估可回到 `ready`，进入 `waiting_schedule`、`waiting_event`、`awaiting_card`、`blocked`、`budget_exhausted`，或终结为 `completed` / `failed`。`paused` 暂停准入，取消经 `cancelling` 清理后进入 `cancelled`。丢失所有权进入 `recovering`；迟到回调不得复活终态。

Continuous 通过多次有界 Attempt 推进，使用真实运行时通知，不伪造用户回合。Watch 持久化来源、事件 ID、游标和去重键，关联事件组成 Episode，验收后回到等待；没有事件不请求模型。既有 Scheduler 唤醒控制器而非直接授权 Agent。

Core 按顺序判断：取消 / 暂停 / 排空、租约与实例、授权与信任、未决副作用、结算、版本化验收、剩余预算与时间、StallBreaker、卡片和依赖。然后才允许模型在合法集合内建议继续、等待、请求卡片、提议 Routine、提议完成或报告阻塞；提交前再校验，非法建议安全停止。按授权时声明的组合检查任务结果、指定验证、产物、交付、外部事实和 Owner 决定。Run 完成、模型自述、diff 或 ACP `end_turn` 均不能单独证明验收。预算刚好耗尽不抹去已证明的完成事实。

CampaignBudget 跨 Run、重试、判断模型、子任务和派活。各维度可用额为授权上限扣除已结算、已预留和不确定额。执行前事务预留，凭证唯一结算，只释放可证明未用额度。约束尝试、模型请求、工具、Token、费用、活跃时长、绝对截止时间、派活总数及并发。等待不推迟截止；重连、重启和新事件不续费。区分上游 Usage、估算和实际账单，缓存不重复累计，未知不计作零，无法证明的严格上限拒绝执行。默认连续三次 Attempt 没有新增可验证进展即 `blocked / stall_no_progress`。文字、调用和改计划不算进展，纯等待不计数；仅新证据或明确授权可复位。

重启先核验所有权、库绑定和授权，执行原有 Session / Execution 恢复，关联未结意图、Run、请求、Job 与 Outcome；检查副作用并结算，最后开放调度。未准入不算成功；仍在运行则观察。副作用未知、目标改变或费用无法核对时阻塞。只有证明未执行或已验证幂等时才允许重试。隐藏推理不得进入提示、状态、记忆或恢复输入。

## 上下文、Sentinel 与派活

**Routine 子额度。** 默认只有终身总额。仅已审核的 Watch 契约可绑定 UTC 自然日、周（周一起）、月窗口。逐维预留 $\min(A_{lifetime}, A_{window}, A_{episode}, L_{attempt})$，未指定的子额度不参与。实际增量按授权、原领取窗口、Episode 唯一入账。暂停和重启不重置，换窗不解除费用不明或熔断。定时发现每个到期槽最多读取批准的一页（1–32 条），空页不分析。见[运行时示例](../reference/agent-runtime.zh-CN.md#sentinel-上限)。

**Sentinel 准入。** `stageCard` 取创建时间加 TTL（60–604800 秒，默认 86400）、原 Turn 或 Campaign 截止、授权到期中的最早值。`publishCard` 要求至少还剩 1000 毫秒。`withinCardLimit` 只统计同一会话中此前已发布的卡片：

- **Goal：**要求 $N<8$、$N_H<2$ 且 $R_H=0$。$N$ 为卡片总数，$N_H$ 为当前证据高水位 $H$ 下的卡片数，$R_H$ 为该水位下被拒绝的卡片数。
- **直接 Turn（一次性或持久对话）：**要求 $N_C<2$ 且 $R_C=0$。卡片数和被拒绝的卡片数只统计当前链 $C$：`goal_id IS NULL` 且 `run_epoch >= root.epoch`，根 Turn 由该会话的 `bot_turn_limits` 固定。缺少根 Turn 则不发布。只有上轮结算后新准入的显式用户输入才开启新链，续跑和重启均不重置。

数量或拒绝条件不满足时，以 `repeated_decision_request` 阻塞。`turnRemainder` 从固定上限中扣除同一直接回合链中已回答的请求及已启动的工具回执；发送不明则阻塞。回答不补额度、不算验收证据。

**触发与投递。** `advanceRoutineTimer` 用 UTC 毫秒计算。已到期槽 $d$、当前时间 $t\ge d$、批准间隔 $p$（60–31536000 秒换算为毫秒），只接纳 $s=d+\lfloor(t-d)/p\rfloor p$，下次为 $s+p$，不批量补跑。`notify.NextRetry` 第 2–6 次取 Retry-After 和带抖动的基准延迟的较大值；基准依次为 10 秒、1 分、5 分、30 分、2 小时，加基准的 $[0,10\%)$ 均匀抖动。不得到期后重试；显式末次重试仍受总计 7 次限制。见[运行时规则](../reference/agent-runtime.zh-CN.md#sentinel-上限)。

实际与可展示提示共用装配路径。每 Run 固定 SOUL、授权 Skills 和 Memory 快照，系统层和工具前缀稳定，动态进度、预算和事件尾部追加，MCP 按需披露为动态后缀，限制工具结果。隔离允许时复用执行会话；亲和仅限会话，沿用现有降级和计量。不预热、不跨会话共享身份、不为缓存延迟撤权。

`show_card` 首版仅 `confirm` 和 `choice`。`pending` 与 `awaiting_card` 同事务持久化，结算当前 Run，释放槽位和引用。响应需鉴权、修订匹配、幂等，并重新核对动作摘要、资源、信任和预算。竞争响应只接受一次；超时、拒绝、取消或失效均不得执行。恢复待决决定，不保留 ACP 实时权限回调。`propose_routine` 仅提议；Owner 另行授权触发条件、范围、Harness、验收和预算，实质变化需重批。获批并启用后才生成 Goal，暂停、阻塞或撤销停止触发；禁止借 Wakeup 或 MCP 绕过。脱敏系统通知和 Owner 配置的 HTTPS webhook 持久化入队，按事件 ID 去重、有限重试。投递失败不重做业务，响应不授权。

`workspace_list` 仅枚举授权目标，不冷启动。`workspace_dispatch` 持久化意图、核对身份能力、预留额度、持有目标并唯一提交；冷启动需明确允许。`workspace_steer` 不支持则明示；`workspace_cancel` 精确指向执行。冻结的 `harness` 选择 `lcx` 或经 ACP 执行的 `omp`。约束墙钟、路径、变更文件数和 diff 字节；结合可得退出码（不能伪造零）、ACP 停止原因和独立验收。diff 检测不是沙箱，不虚构原生工具、Token 限额、插话能力或账单。

`WorkspaceSpecs` 的顺序和 Schema 不随目标清单变化。`workspaceList` 每页 1–50 项，默认 20，满足 $\sum (|item|_{bytes}+1) \le 16384-512$ 时才追加完整 JSON 条目，预留游标空间。`WorkspaceReceipt` 最终列表最多 16384 字节，操作 JSON 最多 2048 字节；`sentinelReceipt` 同时要求 `window.Estimate(content) <= share`，单位是本地估计量而非上游 BPE Token。超限在提交动作前拒绝。`appendDispatchNotices` 在 4096 字节尾部内最多附加八条工单引用，不改系统指令或工具 Schema。

`dispatchCapacity` 仅在 $S_a<L_a$ 且各维度 $Q_d\le L_d-S_d$ 时准入下一次尝试。$S$ 为已结算量，$L$ 为批准上限，$Q$ 为工单最大值，$a$ 表示尝试次数，$d$ 为逻辑请求次数、工具次数、活跃毫秒。Routine 的单次和窗口额度分别检查，新 Episode 还须符合窗口次数上限。Home 结算后复核唯一交接，条件预留和正式持有不重复扣减。`Store.ClaimDispatch` 取 Unix 毫秒截止 $D=\min(D_{goal},D_{order},D_{authority},start+Q_{ms})$，无授权截止时省去该项。`settleDispatchBudget` 只加一次实测量 $E_d$；用量或清理不明时冻结 $U_d=\max(0,Q_d-E_d)$，即使差额为零也阻止新准入。无副作用的未执行准入不消耗尝试。OMP 必须显式同意外部降级，两个次数上限为零不代表实际用量为零，也不限制上游计费。

`CaptureDispatchBaseline` / `MeasureDispatchChanges` 对比 HEAD、索引和磁盘（含忽略文件）。变化路径去重为 $P$，每个 $p$ 取发生变化的各层中旧、新镜像大小之和的最大值 $s_p$（缺失按零）。文件数 $|P|$、变更字节 $\sum s_p$、带帧补丁字节 $\sum (17+|p|_{bytes}+s_p)$ 分别不得超过上限。帧含两个 64 位长度和以 NUL 结尾的路径，不是文本 diff 大小。各路径必须命中批准路径或其子路径。HEAD 改变、证据不完整或超限均不能通过。事后计量并非沙箱。

## 兼容性、影响与验收

Host 仅增量新增 daemon 专用 Minor，显式授权、查询重新鉴权、沿用命令命名空间、ID、敏感意图摘要和持久回执。同命令同意图返回安全结果，异意图冲突。全局回执无 Memory 或提示正文。旧授权不扩大，Embedded 不创建第二个所有者，Desktop 仍走 UDS。存在 Bot 数据时保护降级。代价是常驻资源和不确定结果需要人工核对，避免无限 Loop、重复调度和盲目重试。

| 切片 | 验收证据 |
| --- | --- |
| 1. Home 与租约 | 私有创建、CAS 竞争、迁移、并发启用、CLI / IPC 原生 Turn、断连、重启不重放、回收与关闭竞态、精确撤销、排空、旧版隔离 |
| 2. Goal | 跨 Run 验收、累计预算、熔断、Watch 空闲零消耗、去重、过期 Fence、未知副作用恢复和实际请求前缀稳定 |
| 3. Sentinel | 待决卡片重启、并发回答、过期、独立批准、撤销 Routine 和通知去重 |
| 4. 派活与 Desktop（已实现、已验证） | 授权原生及 OMP ACP 执行、不支持的插话、墙钟和 diff 上限、精确取消、独立验收与 DT-08 |
| 5. 单工单验证、交付发布及委托预算（**计划中**，A–C） | 重开审批后核对原合同；证明检查对象即交付对象；连续派活继承最新交付；发布后独立应用；验证授权、双向交接、核销与增补后的下一次真实调度。 |
| 6. 多槽与工位协作（**计划中**，D–E） | 兄弟槽独立存活与撤权、并发结果不漏读、跨 Goal 工位互斥、全根事实限流、首轮盲审、逐图撤回与 Desktop `0 coreCalls`。 |

## 计划中增量修订摘要（切片 5–6）

切片 1–4 沿用 `47c5579918fc` 的基线，不把新增验收条件追溯为已有能力。[ADR-0030 v2.2](0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md) 仍为 **Proposed**；A–E 均计划中。§2.1–2.6（D1–D6）定义决策，§3 给出方程，§4.1 规定 Goal 归约顺序，§4.2 按切片升级 Schema `0051`–`0055`（共三张新增业务表），Host API 逐片新增 Minor `1.21`–`1.25`；路线与验收以 §6 为准。

1. **A · 人工授权的原生单工单。** 保留 V1 摘要，V2 支持重查完整待批合同。`AllowedChecks` 限制可执行集合，`GuardChecks` 守住工程不变量，`AcceptanceChecks` 判断 Goal 验收。花费模型预算前用冻结的只读依赖预检基线 Guard。`verifyMs` 不占 Worker 的 `maxWallMs`，仍受父截止时间硬限。撤回后按 reservation 冻结的额度清理、结算。Target 精确封树，隔离验证确定提交 `C`，再创建候选引用。跨库只传有界、无路径的 `VerificationCertificate` 作为验证凭证。执行边界见 [ADR-0019](0019-execution-runtime.zh-CN.md)。
2. **B · 发布不等于应用。** 每批 `H0` 取最新交付 OID，`VerifyAndPublishDeliveryRef` 在 Target 按引用持 `mergeQueueLeaseID` 串行执行。`H_k = H0` 且证明有效时直接 CAS 到同一 `C`，否则在隔离 Git 配置下合成并验证实际 `H_int` 后再 CAS。两条路径均先在 Home 的 `bot_dispatch_merges` 记录 `issuing`，不在此表记录检出应用。人工发布依据当前独立批准，不要求原执行 grant 仍有效。只换 OID 不算树进展。无人值守交付不写用户检出；Target 的 `worktrees.verifyAndApply` 另取人类授权。GC 保留未决应用回执，核销前禁止同检出重试，支持显式人工核销。
3. **B–C · 等待不等于终止。** `waiting_dispatch`、`waiting_publish` 和 `waiting_reconcile` 均为 `paused` 原因，不走终止性的 `blocked`。等待人工发布不调用模型。`ReduceGoal` 区分暂占与耗尽，先处理获授权的零模型发布和核销；解除暂占后重新归约 Goal。待核销事实未解时，常规 Goal 状态变化不得压掉 `goal.reconciliation_required` 告警。
4. **C · 委托与预算。** `bot_delegation_envelopes` 保留真实 `client_id`，无预置单也可按信封派生。`ClaimGoal` 与派活共用 `AvailableBudget`，双向扣除对方占用；同事务把当前 Attempt 从预留转为结算，提升时只排除本批自身预留。`usage_known × effect_confirmed` 正交：未知用量按上界留账，不冻结无关健康槽。Home 从 `frozen` 主动核对订单摘要与重算的证据摘要，覆盖取消、准备拒执和正常结果。Routine 增补是绑定原批准摘要的新授权，不改原 Spec，须能通过下一次 Timer/Event、创建 Episode 并成功 Claim。
5. **C · 物理隔离由 Target 负责。** OMP 在 `issuing` 同事务中跨 Home 锁定共享工作区，原生检出未确认只锁自身 `checkout_id`。升级时补查历史未决操作。即使原 Home 不可用，Target 也可凭本地票据与结果证明清理已完成，或由工作区 Owner 核实后显式核销。解除物理锁不等于结清未知用量。
6. **D–E · 调度与工位。** D 在完整批次上原子准入或释放，跨轮互斥写路径；`authority_epoch` 与调度 `revision` 分离。逐条编号终态事实，`consumed_seq` 只推进到实际消费的连续前缀；撤销末槽或取消合流后，即使没有 Worker 也须唤醒归约。E 在同一 PM Home 内引入跨 Goal 互斥的 `bot_roster_seats`，不复制账本或建立子 Home；按整个 `RootID` 限制事件数和扇出投递量，盲审只确认已注入消息，认知访问受授权约束。受管 `@vision` 预检每图一次请求加一次主请求，撤回沿附件血缘传递至派生产物。全局重放须凭业务变更同事务保存的原操作回执，不能以当前 Goal 状态推断原结果。

待定：池上限之外的常驻配额、独立工作区 Goal、Watch 续期窗口、来源遗忘、无桌面通知适配和各引擎计量。未决不表示授权。随各切片交付同步 Host 契约、CLI 帮助及对应参考资料。
