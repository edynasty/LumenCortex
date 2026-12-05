# HP-P1C 实施范围 — 唯一推荐，待 GPT-6.2/Owner 冻结并授权

**做一条路径：** 在 HP-P1 `6a826de` 的同一 `hostapi` / `host` / `hostclient` 和 RC3 Core 权威上，修 P1 Findings，再加入协商式 Host API **1.1** 的最小增量。不要建第二 Runtime、回执真相、任务账本、事件库、审批模型或配置 writer。此文方法名和字段为下一轮建议冻结的唯一目标，不是已存在 API。不动 Desktop 生产、不做 daemon、不开发完整产品 API。

## 0. 依赖、兼容及安全纠偏

按 C1 → (C2、C3、C4) → C5。C1 先落准入与读写边界；C2/C3 可独立实现但共享准入 guard；C4 消费 C1/C2 的稳定身份；C5 集中验收。P1 code diff 与 P1C new contract 作为两个逻辑切片，同一后继一次独立闭合。

- 原 25 个方法、v1.0 名称、Go import 路径、旧客户端源码、46 个 fixture 不重命名、不重生成。新入口只在 minor + required capability 协商通过后使用；新版客户端遇旧端必须拒绝有新约束的操作。响应可加可选字段，旧字段含义不改。`hostapi` 禁入 `runtime`/`internal`/`protocol` 或它们的 alias；schema/Go DTO/handler/typed client 一致。
- 三项显式纠偏：拒绝未绑定 `execution.cancel`，拒绝不符合 schema 的歧义请求；v1.0 的 raw transcript/Task State/事件只能用于明确定义的受信 Embedded 兼容，不能自动暴露给 Daemon。这些不是“原样兼容”；用冻结客户端及分发清单证明边界，登记 pre-release amendment，取得批准。已交付旧消费者若有破坏则由总体规划者明确安排安全拒绝/版本兼容，不保留不安全 fallback。
- 所有外发响应/详情按 scope、fence、grant、大小分别检查。不把 CLI/用户提供的原始输入全量记成诊断。信任、模型权限及编辑 guard 仍由 Core；本阶段不新开 secret 或文件写入路径。

## C1 — 修既有 HP-P1 权威、准入与取消（F01–F05、F10）

**代码范围：** `host/embedded.go`, `host/receipts.go`, `host/handlers.go`, `hostapi/{execution,methods,transport,errors}.go`, `hostclient/client.go`；Core 只动 `runtime/{engine,supervisor,agent,tasks}.go` 以及确有必要的现有 Start/终态事务接缝。用一个可信绑定构造器校验 supervisor 属于同一 Engine 实例；每个作用域仅对服务器当前 canonical workspace，按资源查询验证 session/归属。可用状态不由常量假装；客户端握手返回后自行确认 required 能力。

- **Start**：比较同一 command namespace/id 下的规范化 intent，拒绝冲突，保留原 command 对账。准入前工作在 request context 下，guard 须在入库决策重核当前 grant；取消获胜不得增 epoch/输入/工具/模型。提交赢后 handoff 到 supervisor-owned lifetime，独立 execution deadline 和原权限不变；返回丢失不重启。未提交的准备步骤不得发送业务 Provider/MCP 请求或触发用户工具；既有必要的只读准备与修复性 reconcile 不伪装为新命令准入。若准备路径需要执行外部请求，先证明可取消/无新的业务副作用，或移入提交后由原 owner 执行；不要改内部自动 Effort、重试/计费契约来绕过此门。
- **Process receipt**：只保存原 Run ID/epoch、准入和必要的不可变终态引用/投影；由现有 settlement 输出在 successor/删除抹去投影前捕获，不采用首次查询才缓存。`waiting_gate` 是此 run 已停、Session 待批；在协商的新 receipt 投影中以 `phase=settled` ＋ `settlementKind=waiting_for_approval`、不填虚假 outcome 表达。原 v1.0 返回不得把它渲染成成功或运行中；未能证明结果返回稳定 `RECONCILIATION_REQUIRED`，不是允许再次 Start。`outcome_unknown` 永不覆写。进程回执轮换/退出拒绝旧 namespace；P2 才做 durable receipt。
- **Exact Run Stop**：收紧 `execution.cancel` 要求非空 `runId`，新增协商入口 `execution.stopRun` 可同时带 opaque `sessionEpoch`，两者都给则必须匹配原身份。锁内只作用于该 Run 及该 Run 拥有的同步子生命周期，按原 Run Job stop 规则收尾，不扩展到无关 session-scoped 后继；结果只表明已请求而非已结束。其他 Engine 持有、准入尚未成功、stale 均明确分类，不向旧 ID/进程发信号、不 fallback。
- **Subtree Stop**：增 `execution.stopSubtree`（独立权限、命令不标可盲重发）；P1C 覆盖同一 supervisor，包含 idle parent 下本地活动后代。用 Core 持久关系发现目标，给 preview/命令绑定可核验的 Run ID/epoch 集合或等价决策 token，在原 supervisor 所有权规则内 compare-and-stop，未列/变更/foreign 不停止并单列报告。禁止把现有 `CancelSubtree` 枚举后无条件 `Cancel` 循环直接暴露为可重试远程控制。P3 才扩跨 owner、durable subtree 调度与工作树/恢复状态；绝不把 idle-parent 基本行为延迟到 P3。
- **验收**：F01/F02 原红探针转绿；拒绝错配 owner、陈旧真实 epoch、未绑定/响应丢失 stop、原 lease 拒绝；撤权 barrier 不能提交；重复 Start 只一次 `BeginRun` 与 provider，独立 Run stop 对 Session/job 边界正确。已有 `Start` 行为与冻结 Core Recovery 不回退。

## C2 — `execution.startIntent`（`execution.intent.v1`）

**代码范围：** `hostapi` 新 DTO/schema，`host` explicit mapping，Core `prepareRun`/tool selection/budget 的最小收紧接缝，不对外复制 `AgentOptions`。

- 请求仍含 Scope、command identity、input、agent/model/effort、required capabilities；`mode` 明确 `interactive` / `non_interactive`，不可用布尔零值猜意图。`policy` 与 `delegation` 是申请，不是 grant（`none` / `propose` / `isolated` 仍依原 ADR；不能获得未授权 profile/tool）。Host 计算有效模式、policy、delegation、模型/effort，Core 再应用原有 ceiling/trust/child restrictions；不支持的显式约束在 admission 前稳定拒绝，不偷偷换模型/降 Effort。
- `limits` 可选字段 `maxSteps`、`maxTokens`（每次模型输出，白名单 provider 能力）、`maxToolCallsPerStep`、`maxToolCalls`、`maxModelRequests`、`tokenBudget`、`costLimit`（明确 USD、固定精度或等价安全类型）；每个给出的上限严格为正且有文档或 schema 范围，缺省继承，禁用 `-1`/`0` 逃逸。既有 `opts.Budget` 是 override 而非 ceiling（`runtime/agent.go:1385-1421`），此入口不能直接映射为放宽；每项对可信配置、profile、父/持久合同取更严。Token/spend 按 Core 已有“发出前准入、最后一笔可能 overshoot”含义，不许当成保证最终不超的 cap；不提供关掉重试、超时或台账的字段。Denylist 去重、限制个数/字节，和 workspace policy/原策略并集；禁止 allowlist/grant/launch contract/调试句柄输入。回执或受限 Run View 返回可追溯的 effective 约束及降低原因，不暴露 prompt/provider secret。
- **不扩张**：`temperature` 出现在旧 DTO，当前生产前端构造未发送；附件、任意 workflow seed、Debug/控制器不属于 P1C。客户端若真请求这些，不得丢弃后重发；以未协商能力拒绝，归 P3（rich input）/P4（Debug），temperature 需要经实际调用者和批准再纳入扩展。Project/inline keys 均不可进入请求。
- **验收**：Core scripted provider 验证 wire `maxTokens`、步数/每步及全局工具调用次数、模型请求/Token/Cost 限额、互动模式；同一值传到 AgentOptions 不算通过。未知字段、无能力、明确不支持 Effort、旧客户端默认行为、继续时权限不扩大均有反例；请求不会重置原 Recovery 契约预算。

## C3 — 三类批准和唯一 Tool Policy

**代码范围：** `hostapi/workspace.go` 或独立 DTO 文件、`host/handlers.go`、`runtime/{approvals,checks,agent,taskstate}.go` 及现有 Store CAS（如需）；策略 loader/mutator 为 Core 所有，不挪 Desktop UI。

| 用例 | 公共入口/作用域 | 写入前置条件和权威 |
|---|---|---|
| 项目 Check Set | 原 `checks.get/approve` 保留；`checks.approveCurrent` 增量（独立能力） | 当前 set digest + approval epoch/未批准状态 CAS；传回摘要与新 epoch。`Engine.ApproveChecks` 现有重读不能代替提交时对同代的 CAS。|
| Session Check Acceptance | `checks.sessionView`, `checks.acceptResult` | session、check ID、expected spec digest + approval epoch + 当前 workspace fingerprint／可见 acceptance target；在 Core evaluator 持久化前重新验证，禁止把此动作当批准项目规则或任务已完成。|
| Workflow human gate | `workflow.summary`, `workflow.approveGate` | session、workflow/action/gate stable identity + Task State revision/Run/context 前置条件；在原 run lock/TaskState CAS 内重验仍 pending；不以 `any` 返回或任意种入 workflow；现有 Task Gate 不变，批准不启动模型或结算整个 session。|

同一授权请求不跨类复用，不接 `actor`, `approvedBy`；由 server principal 派生合法审计身份。前置条件匹配只许一个竞争胜者，拒绝有稳定 code/refusal/retry；`DecisionRef` 是审计关联，不是授权。P1C 用原 precondition/进程 receipts 正确拒绝重试；不冒充跨进程 exactly-once。

- **Tool Policy** `tools.policy.get/update`，独立读写能力，Workspace 范围，`disabledToolIds` ＋ `expectedRevision`，一个 Core-owned profile/store（在既有受保护状态范围内），严格 schema 和 bounded fetch，CAS 原子写。Desktop 的旧 `.lumencortex/tool-permissions.json` 作一次可信 Host 导入（验证 canonical path/no symlink、来源、旧格式/大小、原子指纹）；保留原文件作归档/迁移证据，不接受不可信项目内容扩大权限。以迁移标记/摘要拒绝已变更来源或双 writer；未完成可信导入存在旧策略时 fail closed，不静默采用空表。迁移后只由 Core writer 写，旧同机嵌入尚未切换不得并发写；外部编辑可检测，不承诺跨不合作进程 CAS。读取有效策略并入 admission，per-run deny 只减权限；运行中硬撤权按当前 Core 安全策略/既有 revoke 处理，禁止声称通过配置更新无条件 kill 或自动回放。
- **验收**：APR-01 等待 human gate 时零 model request，错误目标/过期 revision/伪造 actor 拒绝，正确批准后显式启动可执行；三类判定互不代替；PERM-01 禁用 `write_file` 后不出现在真实工具目录且直接尝试不产生写入，PERM-02 read-only 和 host ceiling 同样；策略迁移/竞写/权限撤销失败不提交，不改原 Core 规则。

## C4 — 公开投影、WS/SES 与 replay（F06–F09、F11）

**代码范围：** `hostapi/{types,workspace,events,errors}.go`, `hostapi/schema` 与 fixtures；`host/{handlers,events,errors}.go`，`hostclient/tracker.go`；Core 仅作有界读、现有 fence、稳定事件 run identity 的接缝。

- `session.messageViews`：有序分页、opaque cursor 或十进制 seq、稳定 kind（user input / assistant / tool call / tool result / runtime notice / task result / unknown）、适用字段、显式 content `visible/withheld/omitted/unavailable`；origin 不可由客户端冒充，恢复通知不是 user input。Tool args/output 仅在专门权限的 detail 读。允许不透明内容：可见用户/助手文本、受限且脱敏的 domain-specific 工具/事件扩展数据按公开 `contentType` 与大小返回，超界省略；不允许 Core row/protocol.Message、Task State/Provider JSON、hidden reasoning、provider echo、内部错误/命令授权进入结构化公共字段。原允许历史宿主显示 Withheld 的行为不扩大至新版读投影。
- `task.view` 只读：稳定 task/brief/note摘要、pending edit 数/明确状态、obligation 分类、主题 revision、typed notification ID + generation + terminal classification、delivery ACK 与 disposition 分离。修订 token 只作为注明的比较基线；`tv<storedVersion>` 不代表带 queued edits/动态 evidence 的完整视图或可直接作 CAS。`task.result.get` 仅为已授权小型只读投影/引用：使用现有 TaskMark/授权查询，禁止读等于 ACK/处置；若现有 pull 同时记录 disposition，不作为纯 GET 重用。P3 才做完整结果显式处置、Task/Hub 写和恢复调度，不新建账本；多页/大结果保留 stable handle、omitted/truncated 与后续授权路径。HB-RC3-04 的已观察投递语义在 P1C fixture 验证，完整产品对接 P3。
- `events.history`, `events.subscribeScoped`（同一个 Core Store/bus）、`events.detail`（相同 session/event identity，独立 detail grant，复用 `GetRuntimeEventDetails` 的前后 fence 与 withheld，不复制 transcript）。Catalog 区分 required/optional、durable/live/gap，公开 payload schema 只承诺 P1C 消费的 run/session/message/task/check 元数据，不导入 raw provider output；未知事件为受限 hint 或保守只读。新 cursor 绑定 workspace/session/filter/schema/当前 Store 实例边界；P1C 可只保证同实例一致，不宣称跨进程；P2/P3 补持久 Store incarnation。旧 cursor 在新 scope/filter 明确 reset，不能以零值冒充完整；filtered 和 unfiltered 不共享指针。Tracker 仅有已重建且 required 能力匹配时才解锁；gap/expiry 清失效状态不清安全门，received 与 applied 分开；await authoritative refresh，不把 event 当审批、投递消费或最终结果。收尾发布使用已捕获 Run ID；旧代不得清新代绑定。
- `workspace.activeRuns`（或同一能力下计算的最小组合读）：一个已绑定 canonical workspace，已分页 sessions + 有界本 owner 活动清单及按 Session 权威 `execution.get`，区别持久 state 与活跃观测、无伪原子 snapshot。WS-01 的同 workspace reopen 不替换 Engine/停 Run；attach/release、切换、多 Workspace 和 foreign inventory 是 P2/P3。`session.create/list/get/updateUi/delete` 复用 Core；`delete` 保留 lease/工作树 guard 与有意 discard 的匹配条件，不默默删除未验证资源；非幂等未获响应不重试。原 `files.read` 保持只读，走 Core guard。
- **验收**：短旧型/新型混合 transcript，JSON 精确 byte 上限、跨页无丢行、旧数据与未知变体、通知不启动 LLM；HB-RC3-03 paired tool＋恢复行一次；04 恰一条结果可读且 ACK != disposition；05 未授权直接 Start 仍拒绝，确有合法活跃 borrower 才验证 cleanup refusal。真实 Core 历史分页/剪枝/过滤切换、另一 Engine 写入后的权威重读、slow consumer gap、旧代 `run.stopped` 与当前 Run 区分。周期重连 G08/full filter cursor incarnation 跨进程属于 P2/P3，不提早加后台轮询。

## C5 — 出口证据与范围锁

L1 contract + frozen client 正/反例；L2 `hostapi`, `host`, `hostclient` 与实际 Core 代表性 fixture、外部 caller 编译；L3 相关 `-race`、确定性并发/撤权/cancel/receipt/隐私/工作树负例与受影响 Runtime 测试组。逐 F 先红后绿，缺失/跳过不标 PASS。不再运行 RC3 全仓 L4；P1C 非受影响路径继承原 RC3+HP-P1 审计证据。Desktop 独立主线提供实际 adapter 确认 WS/SES/APR/PERM 代表性用例，不在本任务改其生产/UI；没有旁路 retry 或第二 Engine。真实 native 打包、旧 binary + daemon 与全部 177 生产调用的覆盖属于 P5。

**禁止提前进入本包：** P2 IPC/认证/单实例/持久回执/credentials 与通用配置，P3 多工作区/周期重连/Hub/Task 编辑恢复/完整结果处置/Git/Worktree/Cognitive，P4 PTY/LSP/DAP/Eval/Notebook/shell/Plugin/Import。在资源与 MCP 时序不提前承诺跨 daemon crash 存活；P4 使用既有 Core Registry/安全控制和 Desktop 原生 presentation，不新增任意第三方执行。`CORE-REQ-02` 写入、`CORE-REQ-06` 未保存缓冲区 overlay、text delta、远程、正式发布均独立审批。Readiness 单见 [HP_P2_READINESS.md](HP_P2_READINESS.md)。
