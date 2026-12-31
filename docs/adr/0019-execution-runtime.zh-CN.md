# ADR-0019：执行 Runtime——超时、Deadline、后台任务和诊断

> 现行修订：受管 Agent 命令默认 60 秒让出（`yield_sec` 可选 1–300 秒），原进程以 3600 秒可续租约继续。可续租任务替代旧前台默认硬杀逻辑。显式硬超时、运行截止、取消和撤回仍优先；到期时按本地新增输出及交互状态判断是否可续期，否则通知所属会话在宽限期内处置。不以静默判定死锁。[运行说明](../agent-runtime.zh-CN.md)。

## 目标
统一 Agent 工具和后台命令的生命周期，让超时、取消、恢复和资源归属清楚。

## 决策
- 工具调用有独立超时，Run 可以有整体 Deadline。
- 取消传递给受管理的子进程和子任务。
- 后台 Job 由持久化记录管理，不能只靠内存 Goroutine。
- Job 状态使用原子状态变更，重启后能识别排队、运行和结果未知的任务。
- Run 结束时清理自己拥有的 Job。
- 完成门禁不能忽略仍在运行的自有 Job。
- `Loop.waitForReportJobs` 在收集下一轮输入前，为已就绪且 `allowedTools: []` 的工作流报告阶段在本地等待。所有自有 Job 共享 60 秒，且不超过 `runClock.toolDeadline`。只等终态，不读取输出，不写 ACK 或工作流事实，不调用工具。`Loop.jobsCorrection` 先读活动 Job，再用 `Store.PendingRunJobNotice` 检查本次运行待投递的通知；Job 退出活动集合和写入终态通知在同一事务内完成。仍待投递时驳回旧答案，沿用 ADR-0025 的投递次数限制。
- 未注册可用的 `RunSupervisor` 时，常规到期扫描和计时器只考虑 Shell 任务。启动时仍执行 `skip` 策略；过期的 `run_once` Agent 任务保持待执行，不抢占。注册执行器后立即唤醒调度器。抢占后执行器退出，只有已确认未受理时才归还该次任务。
- 前台命令的输出只有在结果放不下时才另存一份。结果用 `middle` 给出可取回的字节区间和句柄，用 `lost` 标出没有保存的区间；`read_output` 按字节区间读取。结果放得下的输出不落盘，结果也不变。
- 前台 Bash 命令成功，但最终管道有前序阶段退出码非零且非 141 时，可用 `pipe` 透出各阶段退出码，不改变 `exitCode` 或 `OK`。EXIT trap 用私有临时文件，不传递常驻进程可继承的管道描述符。采集失败、用户替换 trap、转后台均可省略该提示。
- 可裁剪的结果视图（含 Job 输出和子代理详情）通常共享半个可用转录窗口；单次调用可在不挤掉当前历史时借空闲容量将总份额增至最多 12,288 Token。保留必要的身份与状态回执。
- 另存的输出只属于执行命令的 Session：读取要有 `bash` 权限，并且签发句柄的工具结果仍然可见。来源被撤回后不能再读，其他 Session 的 `read_thread` 和认知维护也看不到读取的内容。删除 Session 时先删文件再删记录，其他 Session 中提到被删 Session 的副本也一并删除。
- 诊断信息有大小和保留限制，敏感内容不能写入日志。

## 按需读取用量

`usage_status` 仅用于规划，不共享硬预算。`Store.UsageLedger` 分别统计自身与可达且未撤回的子代理和执行任务，每个会话只计一次。每会话的上游输入、缓存读取（已含在输入内）、输出与总 Token 分别按 $X=\max(X_{会话},\sum X_{步骤})+\sum X_{辅助}$ 计量，每条回执 $T=\max(total,input+output)$。请求次数 $N=\max(N_{会话},N_{步骤},N_{主请求+评审})+N_{辅助}$，排除已证明未发送的信封。`ExactUsagePrice` 只接纳应答时 `Cost.PriceUsage` 返回的有限非负精确目录价，$USD=\sum_{已计价} USD_i$，$unpricedTokens=T-\sum_{已计价}T_i$。`WithCurrentStepPrice` 把自身当前已接纳但未结束的步骤纳入已计价集合，不重复计入 Token。不采用本地估算、内联费用或事后重定价。`Store.ActiveChildSlots` 只计已持有的子槽锁，不按状态猜测，也不预占名额。

## 只读资源观测

`Engine.DiagnosticStats().Resources` 和 `WorkspaceManager.ResourceSnapshot` 按需采样，不接入准入路径或模型输入。`resource.ObserveProcess` 每个进程只读一次 Go `HeapAlloc`、`HeapInuse`、`Sys`，不能按工作区重复累计，也不能与 RSS、Darwin `phys_footprint` 相加。Linux RSS = 驻留页数 × 系统页字节数。`walkChildren` 从已登记且仍受管的 LSP、ACP、后台 Job 及其守护进程出发，对可达 PID 去重后累加 RSS。Darwin 还枚举专用进程组，Linux 沿守护进程和命令的子树遍历，不含脱离或被重新托管的成员。跨进程共享页仍可能重复计入。不支持的平台为 `unavailable`；登记变动、取消、读取不完整或超出 512 个进程为 `unknown`，不能当作零。

`resource.ObserveSQLite` 分开报告库文件和 WAL 长度、页数、当前连接的缓存设置。页大小为 $p$ 字节，`cache_size` 为 $c$，则名义目标为 $cp$ 字节（$c\ge0$）或 $-1024c$ 字节（$c<0$），不是实占量；驱动不暴露 `sqlite3_db_status`。连接忙时不报告页信息。`Manager.UsedBytes` 只统计尚未释放的显式预留，默认软硬阈值为 768 MiB / 1 GiB；Daemon 准入仍按 Go `HeapInuse` 估算。观测不调整计数，不增加硬限制。详见[运行参考](../agent-runtime.zh-CN.md#资源诊断)。

## 单次运行的工具调用预算

设上限 $L$ 为 `maxToolCalls`，已占用量 $U$ 为 `Spend.ToolCalls`，单位均为次，不是 Token。`Spend.toolRoom` 在 $L>0$ 时返回 $R=\max(0,L-U)$，否则返回 $-1$（不限）。每步上限裁剪后还剩 $N$ 个调用时，`Loop.Run` 在有限额时仅保存前 $\min(N,R)$ 个，不限时全部保存。超出部分不落库、不执行，发出 `tools.deferred`（原因 `budget:tool_calls`）。保存调用并不预占名额。

`Loop.Run` 与 `callbackDispatcher.Call` 共用 `Spend.reserveTool`。顶层调用和 `eval`、`apply_experience` 的每个嵌套动作在副作用准入前分别申请一次：$R\ne0$ 时 $U'=U+1$，后续失败不退还；否则拒绝且 $U'=U$。回调耗尽名额后，已入库而因额度不足被拒的同批调用逐一配对写入 `tool_not_started` 错误，不准入、不执行。嵌套拒绝仅记入回调日志，不增添转录行。$R=0$ 时，`Spend.admitTools` 在下一次模型请求前以 `budget:tool_calls` 中断运行。

## 独立评审准入与覆盖范围

`prepareReview` 用实际编码后的请求计算 `I = window.Estimate(request.Messages)`（本地估算 Token，不是上游计费 BPE）。模型上下文为 `C`，输出预留 `O = min(2048, 显式输出上限)`，未设时为 2048。只允许 `0 < I <= C - O`；`Loop.reviewAdmission` 与发送使用同一个模型和同一份请求，最多发送一次。无报价接口的自定义评审按 `max(1, window.Estimate(req))` 估算。`Final` 按 UTF-8 边界分为每段不超过 16 KiB 的片段；初始 `b = min(答案字节数, 128 KiB)`。上下文或 256 KiB JSON 限制放不下时，在本地按 `floor(b/2)` 递减，无可用候选则拒绝发送。局部输入首尾最多分别保留 `floor(b/2)` 和 `ceil(b/2)` 字节，向内对齐字符边界，记录未覆盖的左闭右开字节区间。仅 `full`、`chunked_full` 能决定验证通过，`partial_truncated` 不能。

## 交付窗口与后台任务

`LCX_DEADLINE` 是硬截止时间。默认收尾区取总预算的十分之一，限制在 30～120 秒内且不超过总预算的一半。普通工具的截止点提前最近三次成功请求中最长耗时的 1.5 倍，不含重试等待；至少留 10 秒，若收尾区更短则以收尾区为上限。窗口关闭后，后续快速回复不能重新打开它。风险提示也采用同一滚动峰值；启动、收尾区外首次触发风险、进入收尾区时分别追加通知，不改写固定前缀。

若一次非交互请求在普通窗口关闭前发出，返回时已无普通窗口，本条回复已生成且未指定 `yield_sec` 的前台 `bash` 共享一次截止点：回复到达后 5 秒和总截止前 10 秒取较早者，至少须有一整秒。到达时刻在完成事件落盘前，落盘占用同一窗口。后续命令不续期，重试等待、后台提交、等待和子任务不借用此窗口。模型启动只读子代理时记录普通工具截止点；由父运行恢复时可收紧，不可放宽。启动前仍检查绝对截止时间；运行中被中断的命令仍按效果未知处理。

有受管队列时可用 `yield_sec`（1～300）缩短默认 300 秒的前台等待。转后台沿用原进程和剩余超时。`job_wait` 只在当前允许 `job_status` 或 `job_output` 且无独立调用前守卫时，沿用归属和已读登记路径读取最先完成任务的输出。等待超时不取消任务，读取失败不登记消费成功。

## 实现原理
使用受管理进程启动器、持久化 Job 表、状态 CAS、取消信号和有限清理时间。进程死亡后无法确认结果时标记 `outcome_unknown`，不能假装成功。

另存的输出放在状态目录的 `outputs/` 下，文件名就是索引，不需要新表或迁移。每个流保存前 8 MiB，每个 Session 最多 64 MiB、64 个文件，整个目录最多 512 个文件，保留天数沿用 `execution.jobRetentionDays`。达到上限或写盘失败只会让保存的内容变短，不影响命令的退出码和状态。
