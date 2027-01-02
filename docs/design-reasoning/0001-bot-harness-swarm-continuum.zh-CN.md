# DR-0001：从 Agent / Bot / Role 概念消歧到受托主体、有限工单与可验证合流架构

- **日期**：2026-12-31
- **推演参与方与语料来源**：产品架构设计者（LumenCortex Owner）、阶段一直觉推演会话，以及阶段二跨模型源码对抗复核（Opus / Astra / Carbon）；来源分类：`curated_session_and_codebase_audit`
- **核验代码基线**：`main @ 47c5579918fc5ccce6287f53865acfaf187d2e54`
- **关联权威文档**：[ADR-0009](../adr/0009-agent-catalog-and-model-lists.zh-CN.md)、[ADR-0019](../adr/0019-execution-runtime.zh-CN.md)、[ADR-0027](../adr/0027-anchorfold-light-context-architecture.zh-CN.md)、[ADR-0029](../adr/0029-managed-bots-and-continuous-goals.zh-CN.md)、[ADR-0030](../adr/0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md)
- **配套结构化分叉侧车**：[`0001.forks.jsonl`](0001.forks.jsonl)（`DR-0001-F1` 至 `DR-0001-F8`）
- **英文对等文档**：[English](0001-bot-harness-swarm-continuum.md)（章节编号与 `fork_id` 严格对齐）

---

## 1. 问题起源与直觉摩擦（Problem Genesis & Friction）

随着 LumenCortex 演进，配置、命令与桌面界面中同时出现了 `Agent`、`Bot`、`Role` 三个顶层名词。从产品心智与架构整洁度看，这组命名引发了三层直接摩擦：

1. **职责边界重叠**：三者似乎都在回答“由谁用什么模型和提示词去干活”，若在三处各自维护提示词、模型与工具权限，优先级覆盖规则将难以推理。
2. **轻重任务张力**：如果向极简方向把用户可见主入口收敛为 `Bot`，那么像生成会话标题（`title`）、提交摘要（`commit`）、图片转述（`vision`）这类单次轻量调用，以及大代码库探索、模块隔离修改这类“用后即焚”的任务该如何安置？
3. **规模化协同与人类注意力瓶颈**：当项目扩展到数十万行代码、需要多工种并行协作时，人类注意力极其稀疏——如何在同一套底层原语上同时兼容“开发者亲自在工作区指挥多工种执行”与“把长期研发目标委托给常驻 `Bot` 统筹交付”？

---

## 2. 第一阶段推演轨迹：产品直觉收敛（第 1–6 轮，保持当轮时间因果视角）

> 本节按每一轮当时的可见信息记录方案演进，不附加事后剧透标签；第一阶段方案中隐藏的源码与状态机冲突统一在第 3 节（第 7 轮二次证伪）中揭露并修正。

### 2.1 第 1 轮：基于传统 CLI 编码 Harness 的初次切分（关联 `DR-0001-F1`）

- **当轮可见上下文**：主流 CLI 编码工具（Claude Code、Codex CLI、OpenCode、`omp`）通常只保留一套专家目录加底层模型档位，不会并列三个顶层人格概念。
- **当轮提案**：
  1. 将 `Agent` 与 `Role` 合并为唯一的认知执行体注册表 `Agent Registry`，纯模型选择退化为底层 `Model Tier`；
  2. 将 `Bot` 定义为对接飞书、Telegram、Slack、Webhook 的无状态外部接入通道（`Channel Binding`），剥离其独立身份与认知状态，仅负责把外部消息转发给内部 `Agent`。

### 2.2 第 2 轮：锚定 Meta Muse 范式——区分常驻受托主体与单次职责契约（关联 `DR-0001-F1`）

- **新注入产品约束（`human_reframe`）**：设计者明确指出，此处的 `Bot` 对标的是 Meta Muse 这类常驻具身主体，且直观体感是“给 `Bot` 派活时带有 `Role`”。
- **方案修正**：
  无状态外部通道方案在 Meta Muse 产品边界下不再成立。用户需要的是一个关掉窗口后仍能跨天推进持续目标（`Goals`）、记住个人偏好并持有独立信任边界的受托个体。由此将“是谁（`Who`：有状态常驻 `Bot`）”与“这单活守什么规矩（`As What`：无状态职责契约）”拆开，识别出真正重叠的是静态专家 `Agent` 与派活时的职责 `Role`。

### 2.3 第 3 轮：首次查验仓库配置与三级路由初稿（关联 `DR-0001-F2`）

- **新注入约束与初步取证**：设计者要求紧密结合 LC 现有代码，回答“顶层只留 `Bot` 后，`vision`、`commit`、`title` 和用后即焚任务放哪，以及 LLM 能否自己判断何时用 `Bot` 何时用 `Role`”。初步检索发现：
  - `config/roles.go` 中的 `RoleChain` 是纯 `provider/model[:effort]` 列表，无提示词或权限；
  - `config/agents.go` 中的 `explore / worker / reviewer` 是无状态子任务预设；
  - `internal/bot/` 是带私有目录、`SOUL.md`、`MEMORY.md` 与 `Goal` 的受管 `Bot Home`。
- **当轮提案**：
  提出按执行层级三分路由权：**L0 零循环辅助层**（设想将 `title`、`compaction`、`commit`、`vision`、`watchdog` 全部由 Core 代码硬路由到 `@slot`）、**L1 用后即焚层**（由主 LLM 在闭合枚举工具中自主调用无状态工种及 `StartBotTurn`）、**L2 常驻主体层**（由入口协议与授权门禁管控 `Bot / Goal`）。

### 2.4 第 4 轮：引入人类注意力稀疏约束，否决“全工种常驻 Bot Home”（关联 `DR-0001-F3`）

- **新注入规模化痛点（`human_reframe` + `invariant_violation`）**：在超大型项目中，人的注意力是第一瓶颈，通常希望直接点名前端或后端改一处，或由一个 ProjectManager 统筹多工种 Teamwork。
- **反例推演与阶段收敛**：
  若把前端、后端、测试分别建成独立的重型常驻 `Bot Home`：第一，`Bot Home` 的单跑者租约会导致“需要同时改 4 个后端子模块”时被迫串行排队；第二，多个独立 SQLite 状态库会让同一代码库的上下文记忆彼此割裂。因此决定采用 `config/agents.go` 的 `use: "both"`——**领域工种档案常驻，但每次拉起的是隔离 `git worktree` 中的用后即焚执行实例**。

### 2.5 第 5 轮：双角色控制席位多态与高主动性控制环假说（关联 `DR-0001-F4`）

- **新注入产品构想**：设计者提出两种使用姿态——（1）用户当 Boss 把项目外包给 `Bot`（PM 可任命团队、复制同职能个体、命名、解职，用户只看产出与成本，`Bot` 向上管理）；（2）用户自己在 ChatBox 当蜂后直控多工种工蜂；同时追问与 `agy` Swarm 的差异，以及为何中等体量的 Meta Muse 比 ChatGPT `Dot` 体感主动得多。
- **当轮提案**：
  1. **控制席位多态（Control Seat Polymorphism）**：人类在 ChatBox 坐镇（蜂后态）与常驻 `PM Bot` 代坐镇并通过 `Sentinel` 汇报损益（Boss 态）复用同一套团队调度原语，本轮初步假定底层工蜂对控制席位的指令严格按字面零偏差听命；
  2. **主动性控制环假说**：推断 `Bot` 的主动感主要来自“隔离沙箱内先探路执行到副作用边界再请示（`Act-Until-Boundary`）”与“目标验收证据缺口驱动自动续推”，因此倾向用敏捷中坚模型做主脑搭配高吞吐工蜂。

### 2.6 第 6 轮：转向“相对指令对齐”、连续体旋钮与双档 Boss 初稿（关联 `DR-0001-F4`、`DR-0001-F5`）

- **设计者纠偏（`human_reframe`）**：
  1. 否定第 5 轮的“工蜂严格字面听命”，指出真实代码现场很难绝对严格，应改为**“相对按指令来”**；
  2. 提出常规 `Harness` 与 `Swarm` 没有硬边界，可通过并发数量与是否开放共享信息板（`shared_board`）等配置平滑切换；
  3. 将 Boss 模式拆为两档：**Personal 档**（单个人 `Bot` 只派发 `Subagents`）与 **Company 档**（允许 `PM Bot` 派发并管理下属 `Bot`）。
- **第一阶段合成初稿（作为第 7 轮源码复核的待验靶标）**：
  当轮将上述直觉组装为一套看似完整的方案：
  - 认为 Personal 档基础链路已由现有 `workspace_dispatch` 支撑，并设想用内存 `WriteLeases` 锁定多 Worktree 路径边界、子代理遇契约偏离时发消息等待协调、开启拉取式自由文本 `shared_board` 同步发现；
  - 为实现 Company 档，重新设计了允许根 `PM Bot` 创建、克隆、解职磁盘具名子 `Bot Home`（`<stateDir>/bots/<childID>/`），让子 `Bot` 在各自 `MEMORY.md` 中沉淀领域经验、空闲时关闭内存 `Engine` 休眠，并设计了母子 `CampaignBudget` 静态预划拨与差额退回公式 $\Delta_{j,d} = \max(0, Q_{j,d} - S_{j,d} - U_{j,d})$。

---

## 3. 第二阶段源码与状态机二次证伪（第 7 轮：跨模型对抗复核）

将第 6 轮“表面已自洽收敛”的架构初稿放入 `main @ 47c5579918fc` 的真实 Go 实现、并发锁边界与计费数学模型中进行盲审对账后，暴露出 **5 处硬性冲突**（含 1 处违反反证回归门禁的概念回潮），迫使架构完成真正彻底的二次压缩。

### 3.1 证伪一：推翻 Company 档“克隆独立子 `Bot Home` 沉淀领域记忆”（`DR-0001-F5`，触发反证回归门禁）

- **反证回归违规**：第 4 轮刚以“单跑者排队 + 多 SQLite 库记忆割裂”否决了按工种建 `Bot Home`，第 6 轮却以 `FE-Alice` / `BE-Order` 子 `Bot Home` 的名义换皮重现，且未消解原反例。
- **四条源码硬反证（`code_probe` + `invariant_violation`）**：
  1. **`MEMORY.md` 禁止写入代码与领域知识**：`internal/bot/memory.go:83-105`（`validContent`、`prose`、`transient`）强制限定 `MEMORY.md` 只能存储 Owner 确认的 $\le 256\text{B}$ 单行 `Preference:` / `Fact:` 散文，正则直接拒绝 `/`、`_`、`:`、反引号以及 `func`、`package`、`task`、`workspace`、`tool` 等全部代码工程词汇；同时 [ADR-0029](../adr/0029-managed-bots-and-continuous-goals.zh-CN.md) 明令禁止将代码知识导入 `Bot Memory`，且派活运行显式设为 `session.CognitionDisabled`（`runtime/dispatch.go:209`）。
  2. **守护进程池争抢与启动风暴**：`internal/daemon/bot_manager.go:49-69,137-148`（`restore`、`WorkspaceManager.reserveHome`）在启动时恢复所有 `Enabled` Home，并与用户打开的普通项目工作区共享默认 `16` 个引擎容量池，多子 Home 极易触发 `CodeCapacityExceeded`。
  3. **“关闭 `Engine` 休眠后自唤醒”存在循环依赖**：`internal/daemon/goal_controller.go:24-63`（`goalSource.NextDue`）必须通过正在运行的私有 `Engine.BotStore()` 查询到期 Goal、Watch、Card、Routine 与 Dispatch；关闭 `Engine` 后调度发现源随之消失，无法自行醒来。
  4. **单在途派活锁阻止休眠与并发**：`internal/daemon/dispatch_controller.go:108` 限制单 Home 同一时刻仅 1 个活跃派活工单，且监控协程需持续持有 `BotStore` 轮询续租，派活期间关闭 Home 会直接中断在途任务。
- **重构结论**：
  **`1 个 Bot Home = 1 个独立人类信任、撤权与私有偏好委托主体（Principal）`**，绝不用于同一信任域内的工种扩容。Company 模式下任命、克隆、命名、解职 `FE-Alice`、`BE-Order-1/2`，统一收敛为 `PM Bot` 单一 SQLite 库内的轻量**编制工位表（`RosterSeat`）**；Owner 个人偏好存 `PM MEMORY.md`，代码架构与模块经验统一归口目标工作区的 **`Cognitive Core`**。仅当存在跨委托人隔离、财务与研发凭证物理隔离等真实多信任主体需求时，才实例化独立 `Bot Home`。

### 3.2 证伪二：推翻“现有 `workspace_dispatch` 已打通子代理扇出与工程验收”（`DR-0001-F6`）

- **源码实证（`code_probe`）**：
  1. **原生派活工具面高度受限且禁扇出**：`runtime/bot_home.go:83` 设 `disableSubagents: true`；`runtime/dispatch_native.go:88-94,135` 仅开放 `list_dir`、`read_file` 及 3 个文件编辑工具（无代码搜索、无受管检查执行、`WorkUnitToolsEnabled() == false`）。
  2. **`Verified` 仅证明回答文本哈希一致，不证明代码工程正确**：`internal/dispatch/contract.go:28`（`ValidateSpec`）要求派单前必填预知最终回复文本的 `FinalSHA256`；`runtime/dispatch.go:259`（`ev.Verified = ev.FinalSHA256 == job.Order.FinalSHA256`）与 `internal/session/dispatch_home_result.go:162`（`dispatchAcceptsGoal`）比较的只是最终回答字符串摘要。开放式编码任务既无法预先算出回答哈希，也存在“回复了 `accepted` 文本但代码未编过”的伪阳性风险。
  3. **执行失败缺乏容错回路**：`internal/session/dispatch_home_result.go:114` 对任何 `outcome != "succeeded"` 的派活结果直接将母 Goal 置为 `blocked`，只有 `succeeded` 但未满足验收时才走第 136–144 行的 `stall_count`（`<3` 次重回 `ready`）。
- **重构结论**：
  先证明一张人工授权的原生工单确实交付了通过检查的内容。回复匹配和 `report_keys` 只证明相应输出；工程检查冻结 `(ID, SpecDigest, ApprovalEpoch)`，区分 `GuardChecks`、Goal 的 `AcceptanceChecks` 与权限上限 `AllowedChecks`。`SealCandidateTree` 封树后先生成确定提交，再逐项独立验证。清理已确认、未越界的失败才有资格进入按决策批次计数的 `StallBreaker` 重试。

### 3.3 证伪三：推翻跨 Worktree 的内存 `WriteLeases` 围栏、占槽等待漂移与自由文本 `shared_board`（`DR-0001-F4`、`DR-0001-F7`）

- **源码与并发反例（`code_probe` + `invariant_violation`）**：
  1. **内存 `WriteLeases` 在多 `git worktree` 下是空操作**：`internal/editing/store.go:484-494`（`LeaseStore.checkLocked`）是按物理路径匹配的纯内存排他锁，且 `requiredLeaseID == ""` 时只要无他人持锁即放行——`/wt/a/api.go` 与 `/wt/b/api.go` 物理路径不相交，既不会报冲突，也不是持久化的写入白名单围栏。
  2. **无文件重叠仍会发生静默语义撕裂，且主检出 `git merge --ff-only` 并非原子事务**：`runtime/worktree_handoff.go:152-231`（`ApplySessionWorktree`）仅检查文件交集（`OverlappingFiles`），跨包签名或契约单位失配在零文件重叠下仍会破坏编译与语义；同时红队 Git 实测证明主检出通常含用户未提交草稿，且 `git merge --ff-only` 在引用锁失败（exit 128）时会出现 `HEAD` 未动但工作树与索引已被改写的半应用现场、覆盖同名被忽略本地文件并触发用户 `post-merge` 钩子。
  3. **占槽发消息等待 `contract_drift` 会引发槽位死锁**：父会话并发子槽位有硬上限（默认 `8`、硬上限 `32`，`config/types.go:214`），且 `runtime/tasks.go:572`（`workerPrompt`）当前写死 `"never deviate or add scope"`。若 8 个子代理遇契约冲突占着槽位轮询等待回复，父级将因拿不到新 `ChildSlot` 无法拉起接口修订任务而死锁。
  4. **自由文本全员 `shared_board` 的 $O(N^2)$ 放大与独立审查污染**：`internal/session/worker_messages.go:54-92` 已支持同 `RootID` 下兄弟子代理定向互发消息（上限 1,000 条）。若改为 $N=32$ 个子代理全员拉取每人 $b=256$ Token 的公共看板，仅首轮消费即放大至 $N(N-1)b = 253,952$ 输入 Token 且每次 `board_read` 多花一轮完整上下文推理；更严重的是，独立 `reviewer` 若读取同伴猜测或 Worker 自评，将丧失对抗审查的独立性。
- **重构结论**：
  - **把写入范围、交付发布与用户应用分开**：`PathFence` 持久约束仓库相对路径，排除 `ProtectedPaths`。每批从最新交付 OID 固定 `H0`；Target 按引用持 `mergeQueueLeaseID` 串行执行 `VerifyAndPublishDeliveryRef`。若 `H_k = H0` 且证明有效，直接发布同一 `C`；否则在隔离 Git 配置下用 `git merge-tree` 合成，核对变更范围与全树 `PinnedContracts`，先生成 `H_int` 再验证该提交。Home 的 `bot_dispatch_merges` 只记发布：落盘 `issuing` 后 CAS 更新 `refs/lcx/delivery/<goalId>`，不触碰用户检出。
  - **将 `contract_drift` 定义为释放槽位且跨库零自由文本注入的版本化退出态**：同步更新 `workerPrompt`，子代理必须变更共享契约时封口围栏内干净进度并以绑定 Core `work_unit_id` 与 `contract_rev` 的结构化 `blocked_contract_drift` 立即退出释放 `ChildSlot`（自由文本详情仅留存 Target 供人类检视，防止污染 PM Home）。
  - **有界事实与首轮盲审**：同根 `worker_messages` 按依赖投递 `path@rev` 类型化事实，事件数和扇出投递量均有全 `RootID` 上限，注入受每轮预算约束。独立派活由 PM 中继。首轮判决前屏蔽同伴消息，只按实际注入的 `seq IN (...)` 选择性确认。

### 3.4 证伪四：推翻母子 `CampaignBudget` 静态预划拨，隔离有界账单未知与副作用未知（`DR-0001-F8`）

- **源码与账本反例（`code_probe` + `invariant_violation`）**：
  1. **静态预划拨导致囤积饥饿与跨库事务裂缝**：开局按工位预扣额度会让等待态下游工位占死配额，导致关键路径工位提前报预算耗尽；且跨独立 SQLite 库不存在原子转账事务（[ADR-0029](../adr/0029-managed-bots-and-continuous-goals.zh-CN.md)）。
  2. **零回收额与全局停机是两件事**：在 `internal/session/dispatch_home_lease.go:69-74`（`settleDispatchBudget`）中，异常中断会令未知额 $U = \max(0, Q - S)$，代入第 6 轮回收式恒得 $\Delta = \max(0, Q - S - U) \equiv 0$；同时 `internal/session/goal_attempt.go:14`（`CampaignBudget.Exhausted`）与 `dispatch_home_lease.go:22` 只要见 `UnknownRequests > 0 || UnknownMS > 0` 就返回 `budget_unknown` 全局锁死整个母 Goal——哪怕只有 1 个非关键探路子任务超时断连、总预算还剩九成，其余健康分支也全部停摆。 例：$Q=10,S=3,U=7$ 时 $S+U=Q$ 正好守恒，回收零不是缺陷。F8 直接违反的是 `disjoint_progress`：在仍有独立可用余额时阻断无关工作。
  3. **`omp` 未计量维度与耗尽后无法调模型发卡**：`internal/dispatch/contract.go:53` 强制 `OMP` 工单 `Requests == 0 && Tools == 0 && ExternalFallback == true`，无法与原生请求计数混入同一整数守恒式；且一旦母预算归零，`ClaimGoal` 拒绝模型准入，PM Bot 无法再跑一轮推理去调 `show_card` 申请加钱。
- **收敛方向（计划中）**：
  - **统一双向准入。** `ClaimGoal` 与派活共用 `AvailableBudget`，都扣除其他控制回合及工单的预留。当前 Attempt 在同事务从预留转为结算；`conditional → held` 只排除本批自己的预留。Goal、Routine 与适用的工位上限共用口径，`billed_active_ms` 钳位，清理超时另记 `overrun_ms`。
  - **分离用量与副作用。** `usage_known × effect_confirmed` 两轴独立。撤回可能擦除工单正文，清理与结算因此取 reservation 冻结的额度。未知用量按剩余上界入账，不锁死无关槽位；外部 `OMP` 请求与工具次数标为 `unmetered`，另限 `ext_dispatches` 与 `ext_wall_ms`。OMP 在 `issuing` 时跨 Home 锁定共享工作区，原生检出未确认只锁自身。即使原 Home 不可用，Target 也可凭本地清理证明或 Owner 显式核销解除物理锁。Home 另从 `frozen` 核对订单摘要与重算的证据摘要。
  - **先处理未结事实，再判断耗尽。** 等派活、人工发布或核销时，不能撤掉完成工作所需的授权。三者是 `paused` 原因（`waiting_dispatch`、`waiting_publish`、`waiting_reconcile`），不走终止性的 `blocked`。允许已授权的零模型操作，暂占解除后重新归约。核销事实未解时，常规 Goal 状态变化不得压掉告警。Routine 增补是绑定原批准摘要的独立授权，不改原 Spec；验收须走通下一次真实触发、创建 Episode 和 Claim。

### 3.5 证伪五：校准辅助路由边界与可测量的主动性指标（`DR-0001-F2`）

- **源码事实修正**：
  - `watchdog` 是纯本地租约判断，不发送任何模型请求（`runtime/auxiliary.go:44`）；
  - `Engine.auxiliaryCompletion`（`runtime/auxiliary.go:34`）在 `hasModelLimit(r.Budget)` 为真时直接拒执且不写 `source_fences`；
  - `StartBotTurn`（`runtime/bot_home.go:91-169`）运行在 `Bot Home` 内并加载 `SOUL.md` / `MEMORY.md`，属于 L2 主体单轮交互而非无状态 L1 Worker；
  - `usage_status`（`runtime/subagents.go:146-158`）提供本地账本已定价 USD、未定价 Token 与槽位观测，`ProviderQuota` 显式返回 `"unknown"`。
- **受管 `@vision` 的推论**：四张图需要四次 vision 加一次 main，不能按一轮一次计费。整批按当前 Run 预算做有界预检，用 `window.Estimate(visionReq.Messages)` 估算画布而非 Base64 字节。围栏命中 `attachment_ref` 时，须沿派生血缘阻断描述及下游产物的重放。
- **收敛表达**：用**「谁提议 / 谁准入 / 谁执行」三维权限矩阵**替代按任务长短划分的 L0/L1/L2 硬分层；同时保留第 5 轮的 `Act-Until-Boundary` 与 `Goal` 证据高水位续推机制（`internal/session/goal_decision.go`），但撤回未经控制变量实测的“中等模型必然优于大模型”因果断言，改以**首次有效进展耗时、单次验收所需人类介入次数、无效重试率与单位交付总成本**作为可实测评价指标。

### 3.6 实证二次修订：什么才算同一份交付（`DR-0001-F6`、`DR-0001-F7`、`DR-0001-F8`）

- **路径范围不是内容证明。** 删除 `src/[id].ts` 时，非字面 pathspec 还能命中 `src/i.ts`；修改 `.gitignore` 更可能改变普通 `git add` 接受的文件。Target 从同一次 HEAD、索引、磁盘快照生成 `DispatchWitness`，按 `H0` 的 ignore 规则选取交付集，新增 ignored 只计量，已跟踪变更不漏交。隔离索引只对选中的字面路径执行 `git add -f --`，逐项核对树差异的路径、模式和对象，含删除。任意深度的构建配置与 `.gitattributes` 均受保护。
- **干净的终态不证明检查独立。** 一项检查改写输入，另一项读取，最后恢复，仍可留下干净索引。花费模型预算前用冻结的只读依赖预检基线 Guard。验证独立计 `verifyMs`，不占 Worker 的 `maxWallMs`，仍受父截止时间硬限。先构造 `C`，再逐项从 detached `HEAD=C` 重新检查，使用独立 Git 元数据、OS 强制只读的输入、私有 scratch 和各自的缓存副本。候选引用只可创建；仅有界、无路径的 `VerificationCertificate` 跨库作为验证凭证。
- **发布与应用有不同的恢复条件。** 共用派活唯一键会挡住发布后的合法应用。人工发布凭当前独立批准和证明，不要求原执行 grant 仍有效。发布恢复按引用分三种：已包含则补记，仍在原值则复核后重试，已推进但未包含则重新合成、验证。只换 OID 不算树进展。Target 的 `worktrees.verifyAndApply` 另取人类授权；主线推进须再合成、再验证。应用非原子，GC 保留未决回执；`partial` / `outcome_unknown` 未核销前阻止同检出重试，支持显式人工核销。
- **观察到不等于可用或已消费。** 请求上限 3、已用 2、兄弟持有 1 时，控制回合不能再领 1；观察到两条结果却只消费一条时，游标也不能跳到 2。撤销末槽或取消合流后，不能让未读结果等一个已不存在的 Worker 来唤醒。这些反例约束的是新并发设计，并不证明并发能力已经实现。

---

## 4. 架构收敛增量与权威文档映射（Architectural Delta & Canonical Mapping）

遵循[文档编写和维护规范](../operations/documentation-guide.zh-CN.md)“一个问题只保留一个权威说明”，本节仅给出经第 7 轮与红队实证压缩后的最小对象视图、现状边界及拟回写至权威 ADR 的修订清单；具体契约生效后以对应 ADR 与组件文档为准。

### 4.1 压缩后的「2 配置 + 3 运行时对象」模型

- **静态配置目录（2 个对象）**：
  1. **`Model Route`（算力路由，`config/roles.go`、`config/lease.go`）**：模型候选与故障切换链及显式授信的辅助调用路由。
  2. **`Agent Profile`（工种预设，`config/agents.go`）**：专业指令、适用场景（`conversation | delegation | both`）与工具/委派权限天花板。
- **运行时概念（3 类，不等同于三份权威状态；下列扩展均为目标设计）**：
  1. **`Principal`（责任与信任主体，Human 或 `internal/bot.Home`）**：持有身份（`SOUL.md`）、Owner 确认偏好（`MEMORY.md`）与授权委托边界；同信任域团队编制由单库精简 `RosterSeat` 投影表达。
  2. **`Goal / WorkOrder`（持续责任与冻结授权合同，`internal/session/goals.go`、`internal/dispatch/`）**：在派发时冻结五重权限交集（$\text{Principal} \cap \text{OrderGrant} \cap \text{WorkspaceTrust} \cap \text{ProfileCeiling} \cap \text{HarnessCapability}$）、相对路径白名单 `PathFence` 与 `ProtectedPaths`、`GuardChecks` / `AcceptanceChecks` / `AllowedChecks`、契约版本 `contractRev` 与按次预算切片。
  3. **`Run`（执行事实与证据，`runtime/`）**：统一执行内核上的单次或并发运行实例；并发宽度、信息隔离（独立 `reviewer` 首轮盲审）与纯对象合成 + OS 沙箱检查 + Git CAS 交付引用合流门禁由任务依赖与证据独立性驱动。

**四类事实各有权威。** 授权以冻结合同、批准摘要和代际为准；额度以 Home 预留与结算账本为准；实际执行及副作用以 Target 票据、操作和结果为准；验证与交付以精确 Git OID、证书及交付引用为准。模型回复、断连估算和当前工作树都不能替代对应证据。

### 4.2 实现状态与权威 ADR 修订映射表

| 能力项 | 当前基线状态（`47c55799`） | 权威代码 / 文档落点 | 后续演进与 ADR 修订边界 |
|---|---|---|---|
| **算力路由与 `title`/`compaction` 辅助调用** | **已实现** | `config/roles.go`、`config/lease.go`、`runtime/auxiliary.go` | 受管 `@vision` 转述（`window.Estimate(Messages)` + 逐图 `attachment_ref` 撤回边）及 `@commit` 为**计划中** |
| **无状态工种目录与同根兄弟消息** | **已实现** | `config/agents.go`、`internal/session/worker_messages.go`（[ADR-0009](../adr/0009-agent-catalog-and-model-lists.zh-CN.md)、[ADR-0019](../adr/0019-execution-runtime.zh-CN.md)） | 全根限流的 `path@rev` 类型化事实与选择性 `seq IN (...)` ACK 首轮盲审为**计划中** |
| **Bot Home、持久会话、Goal、Sentinel 与单工单派活** | **已实现** | `internal/bot/`、`runtime/bot_home.go`、`runtime/dispatch*.go`（[ADR-0029](../adr/0029-managed-bots-and-continuous-goals.zh-CN.md)） | 当前 `workspace_dispatch` 仅校验 `FinalSHA256` 文本摘要且单 Home 限 1 在途派活 |
| **候选验证与交付** | **计划中（A、B）** | [ADR-0030 v2.2](../adr/0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md) §2.1、§2.4（D1、D4）；修订 ADR-0019/0029 | 基线未变且证明有效时直接 CAS 到已验证的 `C`；否则先验证 `H_int`。显式应用另行授权。 |
| **委托、预算与多槽** | **计划中（C、D）** | ADR-0030 §2.2–2.4（D2–D4）、§3 方程；修订 ADR-0029 | 保留 `client_id` 的信封可零预置单派生；双向预算交接、正交核销、授权代际与实际消费前缀。 |
| **工位、认知、盲审、模态与分片兼容** | **计划中（E；兼容要求贯穿 A–E）** | ADR-0030 §2.2、§2.4–2.6（D2、D4–D6）、§4.2 分片迁移 | 单库 `RosterSeat`、全根有界事实、逐图撤回；三张新增业务表是五片总计，不是一次迁移。 |

---

## 5. 结构化决策分叉总表（Decision Fork Ledger）

分叉与源码锚点见 [`0001.forks.jsonl`](0001.forks.jsonl)。按[语料 v2 约定](README.zh-CN.md)，条件反转只在已采纳方案上做**单轴 patch**，不退回整套被拒方案。例如 F7 只在同一物理检出内改用要求 `requiredLeaseID` 的锁；跨树集成检查、盲审与禁止全员自由文本看板仍然有效。

| 分叉 ID | 证伪源类型 | 被拒钢人方案（Rejected Branch） | 收敛采纳方案（Chosen Branch） | 条件反转边界（`reconsider_when`） |
|---|---|---|---|---|
| **`DR-0001-F1`** | `human_reframe` | 将 `Bot` 作为无状态外部 IM/Webhook 转发通道 | `Bot` 为持有 `SOUL/MEMORY/Goal` 与信任边界的有状态受托主体（Principal） | 仅做纯无状态单次 CLI 调用且外部聊天仅作字节转发、无跨会话委托责任时 |
| **`DR-0001-F2`** | `code_probe` | 按耗时硬分 L0/L1/L2，将 `watchdog`/`vision` 归入 `auxiliaryCompletion`、`StartBotTurn` 归入无状态 L1 | 拆分为「提议 / 准入 / 执行」权限矩阵；`watchdog` 纯本地，`vision` 计入预算与逐图 `source_fences`，`StartBotTurn` 归回 Bot Home 单轮交互 | 仅当 `auxiliaryCompletion` 未来接入会话预算扣减与逐附件来源撤回围栏事务后 |
| **`DR-0001-F3`** | `invariant_violation` | 为每个开发工种建立常驻重型 `Bot Home` | 工种档案（`Agent Profile`）常驻，执行实例在隔离 `git worktree` 中并发即焚 | 不同角色归属不同人类委托人或合规域，需物理隔离凭据与独立撤权时 |
| **`DR-0001-F4`** | `invariant_violation` | 字面零偏差机械听命，或遇契约漂移占着 `ChildSlot` 轮询等回复 | `PathFence` + 冻结 Check 硬围栏内战术自治；遇契约冲突绑定 `work_unit_id` 以结构化 `blocked_contract_drift` 终态退出释放槽位 | 仅当运行时具备零槽位/零锁占用的挂起续体（suspended continuation）机制时 |
| **`DR-0001-F5`** | `code_probe`（反迎合二次证伪） | Company 模式下克隆独立磁盘子 `Bot Home`，用 `MEMORY.md` 存领域知识并按需关闭 `Engine` 休眠 | `PM Bot` 单 SQLite 库内维护精简 `RosterSeat` 工位表；偏好存 `MEMORY.md`，代码领域知识存工作区 `Cognitive Core` | 多委托人物理隔离场景，且守护进程已在 `Engine` 之外建立独立冷唤醒到期索引后 |
| **`DR-0001-F6`** | `code_probe` | 以预批 `FinalSHA256` 和 `Verified` 证明工程正确 | 精确封树、确定提交逐项独立验证，分离 `GuardChecks` 与 `AcceptanceChecks` | 仅确定性固定文本可改用回复摘要，不证明代码正确 |
| **`DR-0001-F7`** | `invariant_violation` | 跨树内存 `WriteLeases`、无重叠即合流与全员 `shared_board` | 持久 `PathFence`、实际集成提交验证、交付引用 CAS 与有界盲审事实流 | 仅同一物理检出内协作写入可用显式 `requiredLeaseID` 的 `LeaseStore` |
| **`DR-0001-F8`** | `code_probe` | 按子身份静态预划拨母预算，且任一子任务 `Unknown > 0` 全局锁死母 Goal | 单母账本排除自身批次祖先链预留 + 钳位计费时长 + 正交 `usage_known × effect_confirmed` 冻结与 `OMP` `ext_*` 配额 | 对接无支出上界或非幂等高危外部财务副作用时，仍须保留任意未知态立即全局停机 |

---

## 6. 已知限制、待实测假设与落地优先级

1. **待实测工程假设（未在本次只读复核中做基准测试）**：
   - **合流检查吞吐**：需在混合 Go 与 TypeScript 仓库中实测逐项独立的 OS 沙箱检查、合成及排队开销。并发拐点是待校准估计，不是无排队保证；公式见 ADR-0030 §3。
   - **同工种并发扇出的上游缓存亲和性**：当前 `internal/agent/loop.go:307` 按 `SessionID` 生成路由亲和键，并发拉起多个相同 Profile 的 Worker 时是否存在上游前缀冷启动放大、以及同根同前缀共享亲和键能否降低实际账单，需通过真实 Provider 回执测量。
   - **公开基线与语料规模**：公开复核前须确认基线可达。`DR-0001` 是单一种子家族，按语料 v2 仅作 `split="test"`。候选位置、篇幅和 ID 策略须在具体导出集上实测；不能由反序或重哈希推出普遍零分。L3 导出与回归门禁仍为计划，不是运行时验收。
2. **垂直实施路线与验收**（[ADR-0030 v2.2 §6](../adr/0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md)，**Proposed**；A–E 均计划中，`G01`–`G12` 是待满足的条件）：
   - **A · `0051` / Host `1.21`**：人工授权原生单工单，重开审批、精确封树、独立验证和候选引用恢复。
   - **B · `0052` / Host `1.22`**：连续交付基线、交付引用 CAS 与独立的显式工作区应用。
   - **C · `0053` / Host `1.23`**：信封派生、双向预算交接、正交账本、Target 物理隔离与授权增补。
   - **D · `0054` / Host `1.24`**：完整批次准入、多槽撤权、授权代际与按实际连续消费前缀唤醒。
   - **E · `0055` / Host `1.25`**：精简工位、认知、全根有界事实与首轮盲审、受管 `@vision` 和 Desktop 三姿态（`0 coreCalls`）。
