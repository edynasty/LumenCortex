# ADR-0027：AnchorFold + Light 上下文架构

- **状态：** Accepted（已接受）
- **日期：** 2026-12-27
- **负责人：** Core 维护者
- **取代：** 无；在 [ADR-0024](0024-candidate-context-projection-and-budget-guards.zh-CN.md) 基础上增加下述范围受限的修复例外。
- **被取代：** 无
- [English](0027-anchorfold-light-context-architecture.md) · [Agent 运行时](../reference/agent-runtime.zh-CN.md)

## 背景与决策

模型物理窗口大，并不意味着每次都要发送所有可用行。一次早期编辑或影响不确定的命令可能为后续完成门禁修复固定大部分历史。此时只裁掉少数组，会改变请求前缀却不能缓解压力。把运行时观察误作普通用户消息，也可能在工具回合中途终止推理回传。

**事实**仍来自获准读取的转录、执行回执和 Task State。**候选投影**使用可逆的窗口目标，用冻结锚点替代满足条件的已闭合探索。可按需提示相关且已移出窗口的证据位置。两类视图均不构成新转录、执行回执、验证结果或授权。

| 切片 | 状态 | 范围 |
|---|---|---|
| 1 | **Implemented / Validated**（已实现、已验证） | 请求专用来源、净节省门槛、可逆 `WorkingTokens` 和 ACP 本地命令 `/space`。验证仅指有针对性的离线路径，不代表已实测供应商费用。 |
| 2 | **Implemented / Validated**（已实现、已验证） | 有来源记录的标记、两操作探针、单锚点 Tail Fold、有条件的门禁前折叠修复例外。 |
| 3 | **Implemented / Validated**（已实现、已验证） | 仅召回已移出证据的两跳 MoveLight、独立记账及有效性优先的准入。`features.moveLight` 默认 `false`，等待受控基准评估。 |

## 切片 1：投影而非压缩

[`contextView`、`observeView`、`viewAnchor`](../../internal/agent/validity.go) 将实时 `ObserveValidity` 插入项和 `retiredView` 都标记为用户角色的 `protocol.OriginContextView`（`context_view`）。只在完整组之间插入；若末尾有 `OriginCompletionBlocked`，则插在它之前。[`protocol.EndsEcho`](../../protocol/echo.go) 对该来源返回 false。真实用户输入、steer、resume、turn 及导入边界仍会终止回传。绑定前缀的 echo 仍要求前缀和路由匹配。视图不进入 `session_messages`，不重置 `repairStateMachine`，不确认持久化 Runtime Notice。

`/space` 或 `/space status` 查看会话目标窗口（含排队中的更改）和已有持久化历史边界。用至少 8,000 的十进制 Token 数设置，例如 `/space 272k`、`/space 320k`、`/space 640k`、`/space 1m` 或 `/space 272000`。`/space auto` 和 `/space reset` 清除目标值（0），不重置上下文。这是本地控制操作，不发起模型回合。草稿在首次运行前仅把设置保留在内存中。已保存的会话由 `Engine.ContextSpace` 读取策略，`Engine.SetContextSpace` 将更改排入 `task_state_inbox`，在下一个步骤边界或 `Start` 时应用。它不替换或打断活动提示，也不改变在途请求。

`taskstate.State.WorkingTokens` 仅用于存储（公开 JSON 标记为 `-`，`storedState` 使用 `workingTokens,omitempty`），缺失表示 auto。克隆、内容比较和自动 shake 校验均保留该策略。切片 1 不引入 SQL 迁移，不修改目录中的 `Model.Context` 或冻结的 Host Schema。

`WorkingTokens` 变化时清除软起点 `windowStarts`。运行中的转录正文按物理 `l.maxContext()` 保留，不按 $W$ 缩小。软窗口形成约束时，通过 `window.Hold` 可逆地选择后缀；有压力时可自动缩短该后缀，不新增持久化 shake，也不自动生成交接。调整软窗口不推进 `WindowStartSeq` 或 `ShakeBeforeSeq`。只有历史仍可用、仍获授权且能放下时，扩窗才可使 `FirstSeq` 回到 0；扩窗不能撤销已有的持久化裁剪，也不能还原已被 shake 缩写的回执。显式 `/compact` 是独立的维护操作。

### 当前预算公式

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

`taskstate.Decode` 和 `workingAperture` 将过小的持久化目标按自动模式处理。设存储值为 $w$（BPE Token），若 $w\ge8{,}000$（`taskstate.MinWorkingTokens`）则 $W=w$，否则 $W=0$。命令拒绝过小的数字。`Engine.contextPlan` 在估算与显式 `/compact` 时都采用最后一条排队的 `/space`（含重置）。实际压缩时在运行锁内保存生效值，不推进收件箱游标。无变化时编辑留在队列中，不新建版本。ACP 为每条控制回复分配独立的 `messageId`，不拼入正在输出的回答。

即使是自动模式，`PlanMaintenance` 也扣除 `EffectiveGateSlack`。没有容量重试时，本地硬上限为 $H_{\rm plan}=P-S_{\rm eff}(P,F,\dots)$；将它代入下文同一个 $U$ 公式中的 $H$。无参数 `/compact` 在应用分组和下界约束前，历史保留目标为 $\max(0,\lfloor3U/10\rfloor-F)$ 个本地估算单位。估算可选择不同的后缀。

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
- HostAPI 1.5–1.9：`ContextLimit = C`，`UsableLimit = ContextLimit - OutputReserve - EffectiveMargin = U`，`Used = System + State + Tools + History <= UsableLimit`。发送的视图计入 History。上述恒等式不把估算值当成上游实测值。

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

## 切片 2：Tail Fold（Implemented / Validated）

1. **记录意图，不复制对话。** [格式 35](../../internal/migrate/sql/0035_session_context_marks.sql) 增加以 `(session_id, revision)` 为主键的 `STRICT` 账本 `session_context_marks`。`Store.CommitToolResult` 核对 `RunOwner`、预期修订号与执行原因，同一事务提交执行结算、工具行、`open` 或 `close`、立即生效的 `fold` 或延迟生效的 `candidate` 及其 `fold_source`。`Store.AppendContextMarks` 负责水位激活。自动放弃只能由终态 `Store.Update` 与 `completed` 一起原子提交。`reset` 使此前标记失效。`Store.ContextMarks` 及请求准入复核每个冻结依赖的会话围栏和细粒度来源围栏；[清除流程](../../internal/session/purge.go) 删除所属标记，将依赖正文擦除为 `withdrawn`，不恢复原始行。`WorkingTokens` 仍在 Task State。
2. **仅提供 `probe(open|close)`。** 每个助手回合最多执行一次操作。打开时冻结目标，从所在原子组首行开始；关闭时确定结论（`refuted`、`abandoned`、`confirmed`），区间止于关闭操作所在组的**前一行**。不拆散工具交互，尤其是带写入的组。任务完成时未闭合的探针按放弃处理，不得阻塞完成。嵌套区间归并为互不重叠的覆盖范围，不叠加替换。
3. **以单个锚点替代一个连续区间。** 从 `From` 到 `Through` 两端均包含，只覆盖完整组。遇用户行、持久化通知、被撤回或未读内容、受保护依赖时，分段或放弃折叠。保留用户原文、通知身份与 ACK 边界、撤回墓碑。不得隐藏当前 State 依赖的回执；折叠 `note_write` 前，强制发送新增量或选用当前 State。前缀与后续行顺序不变，无空洞、重复覆盖或填充行。折叠本身不推进 `FirstSeq`、`WindowStartSeq` 或修复下界。
4. **在关闭时冻结证据。** 锚点的运行时事实总计不超过 **1 KiB**：区间、结论、有限的因果见证（最多 **8** 条序号、工具、执行和证据引用，另记剩余条数）、文件残留和影响未知的执行。未知变更仍是未知；不能根据磁盘现状推断作者，缺少必要残留或来源证据时不折叠。文件后来变化不得改写锚点字节。撤回或屏蔽优先：移除不安全内容，必要时只留无正文墓碑；模型撰写的文字不是证据。
5. **保持序号语义。** 在 `internal/window` 中，锚点的 `Entry.Through` 是含端点的末序号；普通行的 `Entry.Last()` 返回自身序号。`Result.Seqs` 与消息对齐（固定 System/State 位置为 −1，锚点为 `From`）。插入视图和定位通知用显式序号，判断覆盖、后缀裁剪和下界用区间末端。移除受影响的临时插入项，不把原始 echo 绑定到锚点。恢复时依据原始组和已提交标记重建；中断或部分完成的操作不能凭空产生已闭合区间。
6. **选择折叠时机。** 扣除锚点成本后，按第 5 组公式判断最低净节省量。反驳或放弃的探针在关闭时可折叠；确认的探针等待水位压力。没有合格区间时保留原行。

`ToolContext` 在工具路由容量未知或小于 32,000 Token 时不提供 `probe`。`Loop.prepareProbe` 按后进先出限制四层，两项标签均脱敏、单行、各不超过 256 个 UTF-8 字节。`Loop.freezeProbe` 用持久化执行边指向的路径而非模型建议的目标，与固定的 HEAD 比对并冻结 `ResidueAtClose`。明确标注命令外部影响未知。格式 v1 保存原样 UTF-8 锚点、SHA-256 摘要和有效的 `witness_json`（≤4,096 字节）。`window.ApplyFolds` 每段投影一条用户角色的 `OriginContextView`。`Result.PhysicalRange` 和 `IndexAfter` 使用物理坐标，也覆盖锚内序号。即使 `FirstSeq` 不变，前缀身份也计入可见证书；交接按流读取原始公开行，不读锚点。

`probe` 不产生工作区影响，不占用经验回放步骤，不使已通过的检查失效。未提交执行仍按 `outcome_unknown` 对账；原子结算排除了孤立标记，无需 Host 处置。对其他调用，`probeCertificate.bindExecutions` 仅允许明确无变更的 `tierNone` 工具在缺执行行时按零影响处理。未记录的 `job_wait`、`work_unit_update`、`eval`、`apply_experience` 或未分类 `tierNone` 调用每次增加一项未知，并标记 `partial=true`。若缺失的是**必需**执行记录，则不签发证书。

冻结、重载、Light 召回和准入都检查来源与目标引用、探针区间内的请求和消息（含关闭应答），以及残留中的 `blob` 和 `headBlob`（含删除），并覆盖冻结依赖会话。丢弃不安全的待激活证书。若准入时证书刚被围栏撤回，`Loop.send` 可用无正文标记替换后重建请求**一次**再发送；消费者会话围栏仍终止运行。自动放弃时取证失败或超时不能否决已接受的终答，此时只关闭、不签证。若当前回合边界已被裁掉，`Loop.refreshMarks` 不得恢复缺少运行期 echo 的更早行；边界还在时可回收回合前历史。

即使已无生效的折叠修订号，`Store.AdmitRequest` 仍复核物理窗口内被直接围栏撤回的消息与应答。只有实际投影为墓碑的整个区间才能隐藏助手的工具参数。关闭应答位于折叠**之外**；若被撤回，拒绝请求，不发送其中的发现。窗口编辑尚在队列时，`Engine.contextPlan` 还会舍弃上次采样的软起点，即使重复压缩也从 `WindowStartSeq` 重新计价。

### 5. 折叠净节省量（Implemented / Validated）

$$
\Delta_{\mathrm{fold}} = T_{\mathrm{raw}}([s_{\mathrm{from}}..s_{\mathrm{through}}]) - T_{\mathrm{anchor}} \ge \Delta_{\mathrm{fold,min}} = 8{,}192
$$

`Loop.closeProbe` 逐条累计一个互不重叠的闭区间内原始公开消息的 `window.Estimate`，不含运行期 echo 和像素，再扣除完整 `window.Estimate(contextView(anchor))`，含角色和来源。两项成本与 `minFoldSavings` 都是本地估算单位，不是上游 BPE 或字节。等于门槛即可，各段不可合算，也不套用 `minCutSavings`。启用水位维护时，`Loop.activateConfirmed` 在压力下（$\mathrm{Used}\ge M$，含裁剪前已溢出）先激活关闭时的同一份证书，再处理外层前缀。只有 `candidate` 时不改变请求。

### Owner 已批准的保真度例外（Implemented / Validated，仅切片 2）

较晚到来的门禁拒绝，可能使一个**门禁前已关闭且已折叠**、仍有授权的区间落入必需修复后缀。仅在覆盖完整且保有上述冻结因果见证时，允许维持该折叠。模型此时看到的是**锚点而非逐字原始编辑**，可能需要检查当前文件或重新读取授权历史。例外仅限呈现形式，不放宽因果下界。实时运行和恢复均从原始 `historyGroups` 推导 `repairStateMachine`、`MinRequiredSeq` 和变更证据。修复生效期间，不得新增与 `MinRequiredSeq` 及之后受保护后缀相交的折叠；不得隐藏门禁反馈、未读行或新修复进展。来源校验失败时不能适用例外。仍沿用原有溢出与显式下界放宽规则。

## 切片 3：MoveLight（Implemented / Validated）

`Engine.prepareRun` 仅在显式启用时绑定 `Engine.moveLight`。`Loop.observeLight` 只在最终候选上运行，不进入 `EstimateContextWindow` 或前缀求解。没有物理逐出、有效折叠或实际缩减的回执时，Light 不插入消息，不调用读者，不访问 SQLite 或 git。`window.Result.Shaken` 只记录实际缩减的回执，而非 `ShakeBeforeSeq` 前的全部行。重置前的历史不可召回。新的切窗、折叠、回执缩减、焦点文件或符号变化、编辑或结构化任务目标变化会触发读取；步骤号、普通 Task State 版本变化和重复空闲答复不会。

`Store.LightFacts` 有界读取同会话元数据：有效折叠的物理范围及残留、已结算的文件与执行记录、绑定到支持步骤的通过检查，以及支持行已移出的获授权本地认知节点。不读取消息或节点正文、展示思考及供应商私有数据，不晋升记录。不可用、失败、屏蔽和撤回的来源不得提供线索。`lightNeighborhood` 从可见焦点按精确路径或结构化支持键找到直接命中项，只通过这批命中项再走一跳。已呈现的 State 条目不能充当桥梁。依次按折叠优先、工具匹配优先、`Through` 降序、不透明引用升序排列，不用时间衰减评分。最多采样 16 条线索、16 个不同文件。`lightFileCut` 在两次工作区快照之间两次采样目标文件。`renderLight` 对已变化的 blob 标 `[stale: …]`，证据不足标 `[unknown: …]`，不将指针当作证明。读取期间发生漂移则舍弃本次观察。

读取有意限制范围：最近至多 64 个折叠区间（已撤回区间作为屏障也计入）、128 个已答复组、128 次执行、64 项检查及 32 个本地节点。整个交互组必须已切出、已折叠或其所有工具回执均被实际缩减。支持缺失或不安全时拒绝整段折叠。检查依据精确的步骤、单元结果和合格评测关联，不比较评测序号和转录序号是否相同。认知来源绑定 Run，要求该轮全部支持行已移出、本地叶节点有效可见，且结构化目标有文件边佐证。不跟随别名，不晋升、引入或推断依赖。`v:lf:<kind>:<through>:<digest>` 绑定会话、重置代次及证据，不携带正文。

`Store.LightFocus` 只从成功派发的元数据恢复可见焦点。笔记必须有已呈现的条目引用或可见的本轮写入回执。工作区可能变更时（包括不带路径的 shell 调用），重新核验已携带的线索。每条工具回执都要有对应的成功步骤结果；同组存在拒绝或缺失的结果时，排除整组。检查只归属首次引入该决定的单元更新，不归属沿用旧通过结果的更新。`admitLight` 按最终切窗、已选折叠版本、实际缩减行和屏蔽行重新验证 `LightWindow` 资格。围栏既检查执行时的 blob，也检查 `residueAtClose` 记录的精确版本。

旧会话若没有重置标记且 `context_base_version > 0`，召回下界取保留的重置下界与最后一段连续 Task State 历史首行的窗口起点中较新者。缺口前固定保留的行不能证明历史连续。宁可少召回更早的已压缩证据，也不召回重置前内容。空有效性读取携带快照围栏；退役项没有游标时继承最近的**有效性**游标，不取 Light 的游标。

### 视图配额（Implemented / Validated，切片 3）

$$
\text{ViewCap} = \max(1{,}536,\ \lfloor U / 50 \rfloor), \qquad \text{LightCap} = \min(2{,}048,\ \lfloor U / 100 \rfloor)
$$

$U$ 是公式组 1 的候选校准可用输入。$V$ 和 $L$ 分别是有效性和 Light 的完整消息 `window.Estimate` 之和，计入角色、来源和退役通知。均为本地估算单位，**不是**上游 BPE Token。[`validity.go`](../../internal/agent/validity.go) 的 `ViewCap(U)` 与 `LightCap(U)` 要求 $V+L\le\text{ViewCap}$、$L\le\text{LightCap}$；子上限不增加总空间。`Loop.observeView` 为自身退役预留空间，优先分配，不受已携带的 Light 影响。`Loop.observeLight` 也为自身退役预留空间，只接收完整行。子上限为零或无剩余空间时不增加线索。`candidateProjection.fitsView` 还检查物理用量、`maintenance.maxAfter`、费用和推理额度是否保持不变。

共享准入上限仅在启用时生效。关闭 Light 时，有效性配额仍只约束追加；只要请求仍能容纳，降低 $U$ 本身不会逐出已持有的观察。

两类消息都以 `OriginContextView` 放在 `viewAnchor`，位于末尾门禁反馈之前，不进入固定 State 槽位。两者独立去重、封存和退役。`runView.forWindow` 丢弃锚在被折叠组内的插入项，窗口起点变化时重置。`Loop.admit` 记录插入项摘要（`v:after:` 或 `v:light:`）、包含桥梁在内的来源引用，以及全部观察中**最小**的围栏游标。`admitValidity` 在信封事务内校验游标并复核 Light 依赖。容量不足、引用或边超限、Light 准入失败时，`Loop.send` 先卸载 Light，重新计价受影响的前缀绑定 echo，再仅用有效性视图重试。`tryLatest` 优先保留尾部更正。无需额外模型回合、改变物理覆盖范围、迁移数据库或修改 Host API。

### 物理溢出定位信息的来源边界

溢出提示不是 Tail Fold、探针见证或 MoveLight 裁决，不为非 Git 工作区开启认证。`candidateProjection.observeHistory` 只使用有效性和 Light 剩余的 `ViewCap`。以校准后的本地估算单位计，可用输入为 $U$、物理输入为 $T$、已有视图成本为 $V$，含外壳的余额为 $\min(512,\operatorname{ViewCap}(U)-V,U-T-V)$。不足 48、准入失败、余量或预算不足时省略。`v:history:S` 保守标记从持久起点 $S$ 到物理起点（不含）的整个隐藏区间；准入锁内复核来源，被撤回行不享受豁免。事后暴露查询和撤回也计入该区间。折叠变化使拼接失效，不把折叠正文或隐藏回执正文当作定位信息。

## 备选方案与影响

- 缩小模型目录容量或在缩窗时推进持久化边界，会丧失重新扩窗的能力。保留按物理容量限定的转录意味着小窗口仍占用内存，修复时可能超过偏好目标。
- 等槽占位浪费空间，反复渲染锚点会改变前缀字节。单个冻结区间需要显式序号映射。延迟门禁拒绝后自动展开全部旧工作，可能挤掉待修复的证据；上述有条件例外则牺牲了逐字细节。
- 再建记忆库会重复事实来源，始终检索则在没有移出内容时也消耗预算。保留[来源围栏](0018-request-provenance-and-fences.zh-CN.md)、[认知治理](0023-unified-cognitive-lifecycle.zh-CN.md)和[通知投递](0025-subagent-recovery-contract.zh-CN.md)约束。持久化展示思考、隐藏推理、签名、加密项、失败尝试、echo 载荷均不得进入折叠、Light、摘要、交接、重放或恢复。可回传的本回合 echo 仅在运行内存中存在。

## 证据与局限

离线回归覆盖：`TestWorkingTokensProjection`（两种投影的预算）、`TestWorkingTokensAdaptiveRetention`、`TestEstimateContextWindowSampleGuards`、`TestVoluntaryCutPricesFinalObservation`、`TestWorkingTokensReversible`（1M → 272K → 640K → auto）、`TestWorkingTokensRepairRoom`、`TestWorkingTokensEarlyNote`；[自愿、强制与显式维护](../../internal/agent/maintenance_test.go)（`TestVoluntaryCutNeedsNetHeadroom`、`TestManualMaintenanceSummaryAndFallbacks`）、[8K 投影](../../internal/agent/context_space_stage3_test.go)（`TestProjectCandidate8KModelClampsCompactSlackWithoutFalseOverflow`）和[已观测窗口](../../runtime/context_graph_test.go)（`TestContextWindowProjectionLatestAnsweredAndReset`）。

[`TestValidityHeldWindowControl` 和 `TestValidityHeldQuotaRetiresInPlace`](../../internal/agent/validity_test.go) 覆盖请求专用插入项。[`TestResponsesContextViewPreservesCurrentTurn`](../../provider/openai/responses_boundaries_test.go) 区分保留两条加密项与遇到真实回合边界的行为。[`TestRequestToolUseAndToolResultMerging`](../../provider/anthropic/wire_test.go) 和 [`TestReasoningContentEcho`](../../provider/openai/echo_test.go) 覆盖适配器配对。

[折叠回归](../../internal/agent/probe_test.go) 对照原始修复状态、实时运行和分批恢复，覆盖锚点内下界、echo 对齐、笔记可见性、撤回投影与原始交接。[证书测试](../../internal/agent/probe_anchor_test.go) 覆盖固定残留和有界见证。[视图测试](../../internal/agent/movelight_test.go) 与 [SQLite 回放](../../runtime/movelight_integration_test.go) 覆盖零开销条件、优先级、两跳支持、冻结锚点与过期文件。离线测试**不能证明**缓存命中、实际节费或修复成功率提升。
