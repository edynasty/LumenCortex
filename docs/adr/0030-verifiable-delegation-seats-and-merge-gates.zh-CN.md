# ADR-0030：可验证工程交付内核、委托授权信封、正交作用域账本与 CAS 交付引用合流（v2.2）

> **已接受并实现（Core 内核切片 A–E；Desktop UI 延后至独立切片）。** [English](0030-verifiable-delegation-seats-and-merge-gates.md)。v2.2 的决策是：检查和发布都认同一个不可变提交，用户检出另行授权；控制回合与派活只从同一份余额分配。§4.2 按版本拆开的 SQL 已对应落地为迁移 `0051`–`0055`（Host API `1.21`–`1.25`）；§6 逐片规定上线前必须通过的反例。

## 基本信息

- **状态**：Accepted / Implemented（v2.2；Core 内核垂直切片 `Slice A`–`Slice E` 均已按 SQLite Schema `0051`–`0055` 与 Host API `1.21`–`1.25` **实现**；Desktop UI 延后至独立切片）
- **日期**：2027-01-01
- **负责人**：LumenCortex Owner 与 Core 维护者
- **核验代码基线**：`main @ 47c5579918fc5ccce6287f53865acfaf187d2e54`（SQLite Schema `0050`，Host API `1.20`）
- **增量修订（Amends，不整体废止既有切片）**：
  - [ADR-0029：受管 Bot Home、持久化 Goal 与持续执行](0029-managed-bots-and-continuous-goals.zh-CN.md)（增量规划切片 5–6：隔离索引候选树 `SealCandidateTree` 与 OS 沙箱化 `GuardChecks`/`AcceptanceChecks` 工程验收、委托授权信封 `bot_delegation_envelopes`、精简单库 `bot_roster_seats`、正交 `usage_known × effect_confirmed` 账本与统一状态归约器 `ReduceGoal`）
  - [ADR-0019：执行 Runtime](0019-execution-runtime.zh-CN.md) & [ADR-0005：Session Worktree 所有权](0005-session-worktree-ownership-and-deletion.zh-CN.md)（规划非检出 CAS 交付引用 `refs/lcx/delivery/<goalId>` 与显式 `CapGitWrite` 主检出应用分离、`work_unit_id` 绑定的 `blocked_contract_drift` 释槽退出、同根会话有界 `fact_*` 与选择性 ACK 首轮盲审隔离、以及按消息画布计量的细粒度 `@vision` 回退）
- **关联决策**：[ADR-0009](0009-agent-catalog-and-model-lists.zh-CN.md)、[ADR-0013](0013-project-inputs-and-workspace-trust.zh-CN.md)、[ADR-0017](0017-approved-checks-and-closed-episodes.zh-CN.md)、[ADR-0018](0018-request-provenance-and-fences.zh-CN.md)、[ADR-0023](0023-unified-cognitive-lifecycle.zh-CN.md)、[ADR-0025](0025-subagent-recovery-contract.zh-CN.md)、[ADR-0026](0026-host-platform-and-stable-host-contract.zh-CN.md)、[ADR-0027](0027-anchorfold-light-context-architecture.zh-CN.md)
- **推理溯源**：[DR-0001 v2](../design-reasoning/0001-bot-harness-swarm-continuum.zh-CN.md) 与 [`0001.forks.jsonl`](../design-reasoning/0001.forks.jsonl)
- **英文版本**：[English](0030-verifiable-delegation-seats-and-merge-gates.md)

---

## 1. 背景、源码阻塞事实与红队实证发现

以下七类约束来自 `main @ 47c5579918fc` 的源码与 SQLite、Git、Go 反例。它们解释设计动机，不是对计划代码的验收回执。

1. **预知回复 SHA-256 验收阻断开放式研发，且验收证明链横跨 6 处硬校验**：
   - `internal/dispatch/contract.go:25-55,86-124`、`runtime/dispatch.go:255-259`、`internal/session/dispatch_target_result.go:71-95` 与 `dispatch_home_result.go:43,160-164` 全链路绑定必填 `FinalSHA256` 并显式拒绝跨库 `RequiredKeys` / `Delivery`；
   - `runtime/dispatch_native.go:68-94,135` 未开放内置只读检索工具 `search_text`、`find_files`（`internal/toolset/toolset.go:416-420`），而 `runtime/dispatch.go:209` 硬编码 `session.CognitionDisabled`；
   - **红队实证陷阱**：（a）单个 `RequiredChecks` 同时充当每单回归守卫与母 Goal 完结判据时，基线已绿的检查会在首单合流后误判整个 Goal `completed`，基线为红的集成测试则会让拆分后的子单 3 次熔断；（b）`evaluator.Satisfies(..., true)` 在检查产生被 `.gitignore` 忽略的编译产物时会因 `IgnoredHash` 改变产生假阴性（`evaluator.go:174-195`）；（c）`CheckVerdict` 若直接序列化含工作树路径的原始 `Fingerprint`，32 项检查即突破 `0047` 的 `16,384 B` 上限并向 Home 泄漏目标仓路径；（d）无 OS 沙箱执行 `go test ./...` 等同于允许 Worker 借测试代码篡改主检出与 `.git/hooks`。
2. **工作树原位 `git commit` 与主检出 `git merge --ff-only` 均非原子事务**：
   - `internal/repository/dispatch_measure.go:238` 要求 Worker 退出时 `base.head == now.head`，原位 `git commit` 一旦在写库前崩溃，重启复测立即误判越界；`git add -A -- <Order.Paths>` 遇到 Worker 未创建的可选授权子目录直接以退出码 `128` 失败，且会误提交索引中既有暂存项；
   - **红队实证陷阱**：在用户主检出上执行 `git merge --ff-only` **不是原子操作**——当引用锁失败时 Git 返回 `128`、`HEAD` 未动但主检出磁盘文件与 `.git/index` 已被改写；普通快进会静默覆盖同名 ignored 本地文件、触发用户 `post-merge` 钩子、在同 `HEAD` 切分支后推进错误分支，且真实开发主检出常态带未提交草稿（`TargetDirty`）会阻止依赖清洁主检出的自动合流。
3. **一次性 `order_id` 启动死锁与多槽位状态机冲突**：
   - `0046_dispatch_home.sql:25,35,38-39` 含 `UNIQUE(order_id)`、`UNIQUE(attempt_id, execution_id, call_ref)` 及单活单索引，且 `internal/migrate/migrate.go:341`（`checkCognitionSchema`）硬编码要求 `v46+` 必有 `idx_dispatch_live` 与 `idx_dispatch_worker`；
   - `internal/session/dispatch_home_orders.go:75-81` 等 4 处强制校验 `o.issuer == client_id`，且 `dispatch_controller.go:34-53` 在零存量订单时不挂载控制面工具；
   - **红队实证陷阱**：（a）`dispatch_home_lease.go:166-193`（`dispatchAuthorized`）每秒复核 `g.State == "waiting_dispatch" && w.generation == g.Revision`，首单按 `wake_on_any` 唤醒母 Goal 的瞬间会令其余健康在途兄弟失去授权被取消；（b）SQLite 默认 `recursive_triggers = 0` 下多层触发器撤权只会把第 1 个槽位置为 `cancelling`；（c）控制回合醒来无新动作若回 `ready` 会在 750ms 内空转 3 次触发 `StallBreaker` 误杀全组；（d）冷目标激活 `dispatch_activation.go:21-105` 的 `openDone` 会将同目标并发工单与前台打开串行阻塞。
4. **克隆子 `Bot Home` 违反四条不变量，但工位表严禁制造第二份冗余账本**：
   - `internal/bot/memory.go:83-105` 拒收代码符号、`reserveHome(16)` 争抢工作区池、`goalSource.NextDue` 关停 `Engine` 后失联。同信任域工位必须留在 PM 单库，但工位表不应复制 `settled_*` 计数列，且唯一索引必须跨全部 Goal 约束 `UNIQUE(seat_id)`。
5. **账本守恒前提缺口（`unknown_tools`、超时清理溢出 $E_d > Q_d$、批次自计数与迟到 `cancel_<digest>`）**：
   - `campaign_budgets` 与 `routine_usage` 缺 `unknown_tools`；`routine_campaign_usage` 漏计控制回合 `routine_usage.unknown_*`，且在 `conditional -> held` 提升时若不排除本批自身 `conditional` 行会导致合法批次被自己挤掉；
   - `runtime/dispatch.go:151-163,266-268` 在超时后仍计入最长 30s 清理采样耗时导致实测 `WallMS` $> Q_{\text{ms}}$；且启动前取消的权威零消费回执 ID 为 `cancel_<digest>`（`runtime/dispatch_control.go:115-126`）而非 `result_<RunID>`。
6. **跨信任域副作用隔离与隐私撤回完整性**：
   - 不同 `Bot Home` 或重建后的新 `binding_id` 可指向同一物理 `workspace_id`（`bot_bindings.go:152-164`），物理未确认副作用必须在 **Target 工作区库**权威标记；且 `0046` `dispatch_private_delete` 未擦除扩展的 `readDeps`/`pinnedContracts`/`protectedPaths`。
7. **`@vision` Base64 估算放大 205 倍与 Host API 冻结契约**：
   - `internal/window/estimate.go:86-124` 仅对 `[]protocol.Message` 按图像画布块估算，传入 `protocol.ProviderRequest` 会按 Base64 JSON 字节放大百倍误拒；`hostapi/contract_test.go` 冻结 `v1.1..v1.20` 快照，且既有 `OrderDigest` 对旧版结构体 JSON 字段高度敏感。

---

## 2. 核心架构与运行时契约（D1–D6）

Home 决定谁有权做什么、还能分配多少预算。Target 记录实际执行、清理与物理隔离。Git 对象标识交付内容，Target 的检查证书证明获批检查针对哪个对象运行。告警、界面和模型消息只投影这些事实。**三个新增业务表**分属 B 的 `bot_dispatch_merges`、C 的 `bot_delegation_envelopes`、E 的 `bot_roster_seats`。`0051` 只服务 A。

```text
Owner → Home: frozen contract + grant → reservation → dispatch
                 ↑                                       ↓
       ReduceGoal(facts) ← receipt ← Target: ticket → witness → C → checks
                 ↑                                         ↓
              published ← ref CAS ← certified C or checked merge(H_k,C)
                 ↓
        explicit user authorization → Target checkout apply
```

### 2.1 D1：单张人工授权工单、精确封树与独立检查证明

**签署对象。** A 只接受人工批准的原生 `lcx` V2 工单。准备时解析并冻结工作区及 incarnation、目标分支、`BaseOID`、路径、检查、截止、预算、工具权限和执行配置摘要。审批必须能在重开客户端后完整复读。V1 的 `OrderDigest`、Evidence 编码和旧回执解码逐字节不动。V2 独立固定字段编码；摘要输入为 UTF-8 `v2:` 加规范 JSON，输出仍为 `sha256:<64hex>`，不在外部加 `v2:`（`host/dispatch_preflight.go:73`、`internal/session/dispatch_target.go:59`）。拒绝重复键、未知版本及未获批准的变动；列表按明确顺序编码，集合先排序去重，禁止浮点预算。授权绑定版本、修订与摘要，非审批字段不参与重算。`SpecVersion` 和 `acceptance_version` 持久化，绝不由零值猜版本。

- `GuardChecks` 必须覆盖每个封口/集成的精确提交（§2.4 同一 C 可沿用有效证明），`AcceptanceChecks` 只判定母 Goal 在指定终态快照上的业务结果，`AllowedChecks` 是所有自主执行检查的上限。每组 `0..32` 项，按 `(ID,SpecDigest,ApprovalEpoch)` 精确比较。`checks` 写单至少一个 Guard；空 Guard 不能产出工程通过证明。`checks` 工单的 Acceptance 可为 0 项，此时审批须明确提示「无业务验收判据」，不能仅凭 Guard 通过签发业务验收证书。创建 Goal 记录基线；已全绿时须 Owner 显式 `allowPrePassingAcceptance`。A 的终态快照是人工指定的单张工单提交 C；B 起是已发布的精确交付 OID，不能拿子单 Guard 代替。`run_pinned_checks` 只给反馈，不能代替终验。
- 默认保护 `.git/**`、`.lumencortex/**`、`PinnedContracts`、`evaluator.ResolveInputs` 及 `config.Check.Files` 解析的脚本与判据、任意深度的 `scripts/**`、`.github/**`，以及按任意层级文件名匹配的 `.gitattributes`、`vitest.config.*`、`vite.config.*`、`pnpm-lock.yaml`、`Makefile`、`GNUmakefile`、`Justfile`、`Taskfile.yml`、`package.json`、`pnpm-workspace.yaml`、`go.mod`、`go.sum`、`Cargo.toml`、`pyproject.toml`。`AllowProtectedEditPaths` 只接受 Owner 对可改配置逐项批准，不能放行 Git 元数据、执行中的判据或冻结契约；改变判据须另行审批。V2 开放 `search_text`、`find_files` 时仍受同一有效读范围限制。

#### 1.21 审批：验证时钟与依赖也是合同

`PrepareOrderRequestV2` 和 `workOrderV2` 同时收录 `limits.verifyMs` 与每项 `PinnedCheck.readOnlyDeps[] = {mount,artifactDigest,toolchainDigest}`。`config.Check` 的同版可选声明经 Target 审核和解析，合同只引用受管快照、规范相对挂载点及内容摘要，绝不接受模型给出的宿主目录。把依赖、锁文件、工具链、沙箱策略和缓存策略纳入检查定义摘要。拒绝链接逃逸、遮蔽跟踪内容或判据、可变共享目录及摘要不符。没有声明不等于可借用用户的 `node_modules`。

人工批准后、任何模型请求和 Worker 启动前，在同一隔离策略下预检 $H_0$ 的全部 Guard；缺依赖、基线不绿或能力不足返回具名拒执，释放未用预留。基线 Acceptance 只决定是否需要 `allowPrePassingAcceptance`，不能用其失败拦截派单。基线 Acceptance 在 Owner 批准前的 Prepare 阶段判定，作为审批材料按 `(BaseOID, CheckSetDigest, ApprovalEpoch)` 绑定缓存，不扣 `verifyMs`、不拦截派单；结论未知或过期时，即使终验 Acceptance 全绿，未经 Owner 显式批准 `allowPrePassingAcceptance` 也不得自动完结 Goal。Core 可从已核验基线预热**编译依赖**，冻结为只读快照；每项用独立副本或写时复制层，未命中则冷启动。只信已批准、按基线/工具链/依赖/平台隔离的内容寻址编译缓存，不复用测试通过记录（Go 用 `-count=1`）、脚本输出或其他候选的缓存。

`verifyMs` 为独立的本地检查时限，工程单须为 `1..86400000` 整数毫秒，无检查为 0。一次派单的基线预检、预热和终验共用一份，B 的发布操作由人工或信封另批一份，均受绝对截止限制；重启与重试不续期。`run_pinned_checks` 是 Worker 内的反馈工具，只用 Worker 时间，不能花终验余额。

$$
V_0=\mathrm{verifyMs},\quad 0<b_i\le\min(V_i,D-t_i),\qquad
V_{i+1}=V_i-b_i+\begin{cases} b_i-\min(b_i,\max(0,e_i)) & \text{closed}\\ 0 & \text{unknown}\end{cases}.
$$

`VerifyCommit` 的 $V$ 是单次批准剩余验证毫秒，$b_i$ 为本段预扣，$t_i$ 为 UTC 开始毫秒，$e_i$ 为单调时钟实耗。$D$ 按操作取最早绝对截止：派单取订单、Goal 与执行授权；独立发布取 Goal、当前发布批准或信封及仍适用的上级授权，**不继承自然到期的执行窗口**。批准时冻结上限 `bot_dispatch_merges.publish_deadline_ms`，各段及发出前只可按现行权限收紧。显式撤回仍阻断未发操作。没有正余额或已到期不得开始；先持久化扣款，结束按段 ID 最多退一次差额，崩溃不明不退。 `dispatch_tickets.verify_remaining_ms`（发布用 `bot_dispatch_merges.verify_remaining_ms`）记录余额，段身份与活动预扣同事务存 `verify_step`。`ClaimDispatch` 保留绝对截止，`runtime/dispatch.go` 在基线通过、实际启动 Worker 时才起算 `maxWallMs`；用 `worker_started_ms` 恢复，不重置。`WallMS` 和 §3.3 的 `observed_wall_ms` 仅计 Worker 及其清理，验证另报 `verifyMsUsed`，不是 Campaign 模型/工具或 `active_ms` 扣款。检查超时停止进程树、记录 `verify_timeout`、不签证；不能把 Worker 的成功回复改写成 `budget_deadline`。

#### 从物理变化到不可变提交

1. **取证一次。** `repository.CaptureDispatchBaseline` 在干净的受管隔离检出记录身份、`HEAD=H_0=BaseOID`、基线索引与磁盘。退出后先停止写者、确认清理并持独占租约。`MeasureDispatchChanges` 现只返回计数（`internal/repository/dispatch_measure.go:229–277`）；共用其底层快照生成仅存本地的 `DispatchWitness{Changes,BaseOID,Deliverable,Ignored}`。HEAD、索引、磁盘三层及运行峰值均计物理范围和额度，包含 ignored、暂存后复原等变化。身份、HEAD、授权、保护范围或上限不符、证据不完整均拒绝；不能借过滤放过越界暂存。
2. **明确交付集。** 以基线树对最终磁盘为准；索引仅作额外证据，不从 Worker 索引拷贝条目。已跟踪文件即使后来命中 ignore 仍按修改或删除处理；新增文件按独立 $H_0$ 检出中的冻结 ignore 规则（不读用户全局或可变本地规则）分类。若 `.gitignore` 有变化，Target 向获权审批人展示排除清单和两套规则的分类差异；基线可见、新规则忽略的仍交付，基线忽略、新规则可见的须由已签署的 `ignoredDecisions` 逐路径指定纳入或排除，否则停止签发并请求重新审批。其余基线 ignored 新文件排除。只提交新建/更新/删除的普通文件，拒绝链接、gitlink、路径别名、未获批的内容转换或有歧义的冲突。约定原始字节与 Git 模式一致，不能证明转换等价则拒绝。省略未创建的可选授权路径，不把目录前缀当成实际变更。
3. **字面路径封树。** 全程复用无钩子、禁过滤器与自动抓取的 `dispatchGit` 边界，禁 replace 对象。新建私有临时目录，`GIT_INDEX_FILE` 指向其中尚不存在的文件；仅对封树 pathspec 命令（`rm`、`add`）设 `GIT_LITERAL_PATHSPECS=1`；分类时移除该变量，从仓库根用 `git check-ignore --no-index -z --stdin` 传入 `./` 前缀的已校验相对路径，避免路径魔法。退出码 1 表示无匹配，其他非零值是错误。`git read-tree H_0` 后仅对上述实际文件执行 `git rm --cached --ignore-unmatch --`（先删）和 `git add -f --`（后加），空集合跳过，使用逐项 argv 或 NUL 分隔输入。`--` 单独使用仍会把 `[id].ts` 当作模式。任一步非零丢弃临时索引，不接受部分暂存。`git write-tree` 得 T。
4. **精确等价。** `git diff-tree --no-renames --no-abbrev -r -z H_0 T` 的原始差异必须逐项等于见证中的 `(原始路径字节, 增改删, 旧/新模式, 旧/新 Blob OID)`，并重新核验全树冻结契约与上限。即 $\Delta(H_0,T)=\Delta_{deliverable}$，不是仅要求路径属于白名单。期间内容变化、遗漏或多删一项都拒绝。Worker 的 HEAD 和真实索引不变。
5. **先造提交，后签证。** `PrepareDispatchTarget` 在任何操作前持久化 `dispatch_tickets.(base_oid,created_ms)`；票据键为 `(home,dispatch_id)`。`git commit-tree T -p H_0` 使用版本固定的作者与提交者、UTC 秒 `floor(created_ms/1000)`、固定消息 `lcx(dispatch): <dispatchID>`、禁签名；在 Target 同一票据 CAS 冻结 `(T,C,seal_state=prepared)`，此时 C 不是已交付成果。重启不得从变动的磁盘重封覆盖该身份。对象缺失且不能按冻结输入逐位重建则阻断。
6. **检查、锚定、结算。** 全部 Guard 通过并复核真实 Run、授权、期限与清理后，持久化 `verified` 和证书。Acceptance 部分通过不否决合格候选。先按 `dispatchEffect` 在 Target 留下有 fence 的 `issuing`，再用 `git update-ref refs/lcx/dispatch/<dispatchID> C ""` 仅创建一次；引用只能是 Core 生成的合法直接 ref。相同 C 只补记 `pinned`，不同 C 为 `outcome_unknown`，绝不覆盖。缺失时须仍获授权且证明操作可继续才创建。`pinned` 与 `RecordDispatchResult` 的成功事实同事务，崩溃后只有原始已完成 Run 的完整证明才可补记；单凭对象、引用、过期租约或半份证书不得推断成功或再次启动 Worker。

#### 每个检查都从同一提交开始

`VerifyCommit` 接收真实 `SubjectOID`（C 或集成提交 $H_{int}$）。每一项从独立、一次性的 Git 仓库中以 detached HEAD 开始，验证目录所有权和 Git 绑定，`HEAD == SubjectOID`、索引树和磁盘跟踪内容等于其树，初始无未跟踪或 ignored 残留。`read-tree --reset -u T` 不切 HEAD，`write-tree` 不检查磁盘，二者均不能代替验证。只可清理本次创建的目录，`validateManagedWorktreePath` 不是所有权证明。用户和 Worker 检出绝不执行 `clean` 或 `reset`。

禁止以共享 `commondir` 的 linked worktree 作为检查边界。Core 在私有仓库中只物化当前 Subject 所需的对象和明确批准的历史，或只读挂载同等裁剪的对象快照；禁止暴露整个主仓的对象库、配置、分支、reflog、alternates 或远程凭证。用空模板、受控配置和干净环境建库，关闭 hook、filter、replace、外部 diff/merge、自动抓取和子模块递归；检查前后确认该仓不能发现宿主 refs 或配置。

- OS 沙箱强制候选源码、Git 元数据和批准的依赖只读，每项只写私有 scratch（空 `TMPDIR`、隔离 `GOCACHE` 等）或显式隔离的构建输出层；不共享可变缓存，不挂载用户主检出、私有 HOME 或凭证。默认断网，特批网络须同时满足获批定义和本次授权。macOS `sandbox-exec`、Linux `bwrap` 或 `landlock` 加网络隔离均需实际能力探测。不能隔离、需改源码、或后端缺失时拒绝自动检查与发布，仅保留明确标为未验证的候选。多步构建可作为一个完整获批命令，不能跨检查隐式传递产物。
- macOS 预检必须实际执行工具链与 Git，检查退出码和 stderr。系统 `xcrun_db` 未必服从 `TMPDIR`；优先固定真实工具路径，必要时仅给已验证系统缓存文件精确例外，禁止整目录放开系统临时路径。不能隔离缓存写入或诊断污染输出时视为后端不可用。
- 每项以新 `Evaluator` 强制运行，禁用缓存/人工结果复用。可采信的结果必须满足 `!verdict.Reused && ev.InRun(seq) && episode.Closed`，且 `EpisodeID` 属于本次验证、来源为 runtime、定义和审批代际未变。只有 `verdict.Passed` 才置位。Guard 必须每项置位；Acceptance 的有效失败只清该位。缺项、未闭合或无法核实不签该组证书，不把执行异常当作业务未通过。前后重新核验实际磁盘、HEAD、索引与输入，不把独立输出层计为源码变化，不放宽通用 `Satisfies`。`evaluator.SetDigest` 按 ID 排序而 `Decide` 按传入顺序执行；`generate → assert → restore` 不能与另一排列得出相反的通过证明。

#### 固定字段证书与跨库回执

`VerificationCertificate` 的字段集固定：`{SubjectOID,TreeOID,BaseOID,CheckSetDigest,ApprovalEpoch,PassedBitmap,VerificationID,EvidenceDigest}`。OID 为本仓对象格式的完整 40/64 位小写 hex，摘要为 `sha256:<64hex>`，`VerificationID` 为 32 位小写 hex，代际为正 int64，位图为 uint32；按检查 ID 升序编号，32 项时用 64 位中间量计算全通过掩码。`EvidenceDigest` 只覆盖本地按序绑定的检查证据清单（含 ID、SpecDigest、EpisodeID、seq、`OpaqueFingerprint`、沙箱策略与结果），不自哈希；审批代际和检查集合由签署合同核对。Guard 与 Acceptance 分别写 `certificate` 与 `acceptance_certificate`，后者不能借用前者的位图；部分通过的 Acceptance 只报告对应位，不构成全绿。

Target 保留受来源围栏约束的逐项细节。跨库保留 `0047` 身份、用量与清理字段，V2 可选扩展仅为 `verifyMsUsed`、证书、`MatchedKeyBitmap` 或 `StructuredDrift{ContractRev,WorkUnitID,ReasonCode,ArtifactSeq,PathsDigest}`（单个集合摘要替代无界 `PathHashes[]`；ID ≤128 字节，原因枚举 ≤64 字节）。不带绝对路径、逐项 Verdict、诊断散文或模型内部内容。编码后验证**完整 V2 回执** UTF-8 JSON `<4096 B`，标识和数值按字段上限预检；超限不能截断签发成功，改记有界失败并保留本地事实。V1 仍受 16,384 B 约束。`ValidateSpec`、`runtime/dispatch.go`、`dispatch.Evaluate`、`proveDispatchSuccess`、`FinishDispatch`、`dispatchAcceptsGoal` 必须按合同版本联合切换。`report_keys` 复用 `goalReport` 严格解析，`final_sha256` 仍只证明回答匹配；不得把两者当作工程验证。

### 2.2 D2：信封、自举与多槽协议

**一库一主体。** `bot_delegation_envelopes` 冻结 `(GoalID,BindingID,workspace_id,incarnation,scope_generation,TargetRef)`、真实 Principal 的 `client_id/generation/authority_revision`、`AllowedPaths/ReadOnlyPaths/ProtectedPaths`、`AllowedProfiles/AllowedHarnesses`、检查三界、网络授权、`MaxPerOrderLimits`（含 `verifyMs` 和单次发布验证上限）、激活与路由上限、`MaxCognitionMode`、`AllowAutoMerge/AllowSeatManagement` 及 `ExpiresMS`。`TargetRef` 只能是本 Goal 的受管交付引用。`workspace_order_derive` 使用真实 `issuer=client_id`，写 `envelope_id`、`work_unit_id` 和 `contract_rev`。在 `dispatchToolsFor` 中，活跃信封或有效授权工单任一存在即可挂载相应工具，不依赖已派第一单。检查有效期限必须使用当前时间，不能等 `expired` 更新触发。`workspace_list` 保留分页与 16,384 B 上限，写回执 2,048 B。`RosterSeat` 只保存身份、绑定、Profile、路径、状态与软上限（17 列，每 Home 最多 16 个活跃工位）。用量由预留聚合；跨 Goal 的 `idx_dispatch_seat_live` 排除重复活单。

每个 Goal 同时最多一个 `active` 信封；轮换在同一事务先使旧版过期/撤销，再激活新版，不能依赖后台过期扫描让出唯一索引。授权选择必须满足 `manual_approval_id` 与 `envelope_id` 恰一非空；外键与 SQL 约束不代替对主体、摘要、`allow_auto_merge`、时间和撤权状态的签发前复核。

**原子批次。** `workspace_dispatch` 在 Home 同一写事务缓存完整 `batch_id`、`batch_size`、唯一 `slot_no` 与成员身份，`1..8` 单，同一 Goal/Episode、同一目标与基线。`batch_size` 是成员数，不是最大槽号。非批模式直接比较原 `call_ref`；批模式验证 `d.call_ref = x.derived_from || '#' || d.slot_no` 及原执行/回合身份，不能按第一个 `#` 截断。整批 staged 后发生单项撤权，所有尚未派出的成员一起取消、释放，不能用剩余 staged 子集重新定义批次。`settleStagedDispatch` 按不可变全集、原清洁中断证据和 §3.2 复核；一个事务提升全部并写 start outbox，或全部释放。已提升后单槽撤权不伤健康兄弟。成功结算与适用的自动发布入队同事务；判断最后一槽时，已完成派活但仍有未结发布的兄弟仍算在途。Home 保证的是准入原子性，不承诺多个外部执行共同提交。

**跨库边界。** Home 对同库同工作区的批内、跨轮非终态写范围检查路径段交集。Target 在自己的 `PrepareDispatchTarget` 写事务复核工作区身份、OMP 围栏及跨 Home 的在途写范围。冻结的目标本地路径集由 `dispatch_tickets.write_paths` 持有（`[]` 只读，终结或撤回即擦除），无法证明范围的活单按整个工作区处理；不把 Target 检查冒充 Home 原子事务。无效即拒执并返回权威负回执；发生在发布前的其他写入仍由 §2.4 的集成检查覆盖。

**领取与撤权（D）。** 业务撤权 `authority_epoch` 与调度 `revision` 分离。`dispatchAuthorized` 的 SQL 条件是 `(state='paused' AND reason='waiting_dispatch') OR state IN ('ready','running')`；经 `readGoal` 投影的 Go 条件是 `waiting_dispatch/ready/running`，绝不匹配普通暂停。另须 `desired=active`、`Enabled`、Episode、策略与授权代次匹配，wait=waiting、预留=held、原 grant、适用的信封、租约和所有期限仍有效。`wake_on_any` 仅推进修订。真正暂停、取消、安全阻断使原代次失效；`recursive_triggers=0` 下停止原因显式批量撤权、保留清理租约并逐单持久化 cancel。`NextDispatchDue` 与 `ClaimDispatch` 同时考虑无主 queued/cancelling 和到期租约，不能被健康 owner 挡住；过期只能核实/清理，不能再次 Start。Home 同时至多 4 个派活 worker。冷目标 `managed_ready` 按引用共享，最后一个 worker 释放且无前台附着才 draining，给前台保留 2 个工作区名额。

**结果消费。** 派活与合流由非终态更新为终态时，同事务从同一 Episode 分配 `result_seq`，两表 `UNION ALL` 按序读取。新记录从非终态开始；`issuing/outcome_unknown` 不是假终态。Claim 记录 `observed_seq`；`appendDispatchNotices` 取 `(consumed_seq,observed_seq]` 中装入 4,096 B 尾部的连续前缀，不能只 `QueryRow`。保存实际最后注入的 `delivered_seq` 与 Run/Epoch；仅在请求确已带入且该回合安全消费后提交此前缀。未确认发送、页满、崩溃均不跳过未读项；按事实 ID 去重，恢复原回合或重新投递，不重放业务操作。每次提交和每次结果入库都在同一写事务重新归约，包括最后一个兄弟恰好退出和新批次已暂存的情形。

### 2.3 D3：副作用隔离、对账与纯状态归约

1. **先隔离，后执行。** 原生单未确认清理时保留该 `checkout_id`，不得签发交付、不得合流，但不阻塞无交集的独立检出。OMP 在 Target 的首个外部 `issuing` 写事务中再次核验其他活单与冻结，先置 `effect_unconfirmed=1` 再发出；与同一物理工作区的其他在途执行互斥。所有 Home 和绑定重建后的新派活都必须经过这个 Target 检查。崩溃、无回执、隐私擦除或租约到期都不解锁，只有确证清理或有身份的人工核销才能解除。升级时先隔离所有有检出的旧票据，校验旧回执身份和摘要后才能信任其清理位；Target 不可读或 incarnation 更换且旧副作用未结时拒绝继续。不得把 Home 冻结额当物理隔离。
   - **取消不等于已退出。** `dispatch_target.go:145–151` 先提交 `cancelled`，`runtime/dispatch_control.go:105–139` 随后才请求停止。每张分配过 Session 的票据先置 `executor_unconfirmed=effect_unconfirmed=1`，升级旧票据同理。禁止依赖 INSERT 的 `RETURNING` 读取 AFTER 触发器写入的值，须在事务内重读。取消、超时、换 owner 均不清位。隔离旧 owner，确认不会再启动且 Run、子进程和外部会话确已退出或从未启动后，才可按票据身份、终态与 fence CAS 清 `executor_unconfirmed`。清 `effect_unconfirmed` 还须证明检出与其他效果已清理，可同事务清两位。两次 OMP 门禁（准入与每次外部 issuing）都排斥活单、未证退出的执行者和未清理的 OMP；仅原生执行者已证退出、只余独立检出未清理时，才将隔离缩到该检出。
   - **本地清理证明不依赖 Home。** 升级或启动时 Target 按 `(home,dispatch_id)` 核对 `dispatch_tickets`、`dispatch_results`、必要的 `dispatch_effects`。只对已终止且检出、Run/Epoch、票据与结果身份相符、`ticket.digest == e.OrderDigest`、`result.digest == e.Digest == EvidenceDigest(e)`、`CleanupConfirmed` 为真且无遗留效果的票据 CAS 清隔离。此处不查询另一库的 authority，也不冲销 Home 的未知消费。无 Run 的取消须另证未启动和无遗留；仅 `cancelled` 或 ACK 不够。下条的 Home 记账核对仍不可省略。
   - **孤儿出口。** 物理工作区 Owner 经附着态 `worktrees.resolveDispatchHold` 查询当前票据证明后，以 `(workspace_id,incarnation,home,dispatch_id,checkout_id,expectedFence,digest)` 核销，原 Home 删除或解绑也可用。先隔离旧执行者，核实进程树、检出及外部会话已清理；有活租约、身份不符或证据不全则拒绝。原子记无正文 `effect_resolution`（命令、审批人、意图和证据摘要）、本地回执，递增 fence，除下述零启动情形外，未终态孤儿转 `cancelled`，两位同时清零。不伪造成功、消费或复活授权。既有 `bot.dispatch.effect.resolve` 只改 Home，不能作为 Target 清理证明。已证退出的原生孤儿只隔离自己的检出；活动票据仍与共享 OMP 互斥，未证清理的 OMP 阻止该工作区新执行直到核销。
   - **无结果时的零启动证明。** 已分配 `session_id/checkout_id` 但在创建 Session 或启动 Run 前崩溃也可核销。必须先封死迟到启动，按原票据、租约与执行记录证明从未启动、无模型或工具扣费、无外部发出且已清理；`run_id IS NULL`、空计数或 Owner 声明单独均不够。若没有 `dispatch_results`，自动或人工核销在同一 Target 事务中以 `RecordDispatchResult` 的校验与编码写唯一 `cancel_<sha256hex(home + NUL + dispatch_id)>`、原票据目标、订单摘要、`UsageKnown=true`、`CleanupConfirmed=true`、零执行用量及 `EvidenceDigest`，票据置 `settled` 并清两位。证据状态是取消，非成功。已有结果只核实并复用，冲突回滚；崩溃重试不得覆写。`ReconcileDispatch` 可据此向原 Home 返回结果，按下条核销一次。仅证清理时只能解除物理隔离，不能释放未知用量。
2. **分开核实两种摘要。** 以 `(home,dispatch_id)` 定位，复用 `targetForJob`、`readDispatchResult` 的 order、grant、Episode、harness、工作区、incarnation、已知 Run 一致性检查。必须同时满足 `ticket.digest == e.OrderDigest == home.order.digest` 及 `result.digest == e.Digest == EvidenceDigest(e)`，并匹配 ResultID。`dispatch_results.digest` 不是工单摘要。零启动 `cancel_<digest>`、准备拒执与 `result_<RunID>` 均按事实核算，不能按 ID 前缀猜测消耗。由冻结行驱动 `ReconcileFrozenDispatch` 主动查询；ACK 只是传输确认，既不触发重新执行也不能消灭核销义务。保留合成记录，原始权威回执留在 Target，Home 同事务记权威 ID、差额与去重操作回执。证据不完整仍冻结；后续人工清理证明单独幂等处理，不重复抵扣用量。
3. **增补不覆写授权。** `goal.budget.updateV2` 绑定原 Goal、Routine/Grant ID、修订和摘要、增补前后上限、审批人和唯一操作 ID。写 `bot_dispatch_commands` 并 CAS 单调增补，不改原 `Routine.spec/digest` 或重置已用量。`Routine.matches`、`admittedRoutine`、`advanceRoutineTimer` 和准入统一验证有效授权链；扩展有效期或子额度须显式另批，不得复活撤权、失效或其他原因阻断的任务。仅在原 Grant 仍有效且预算阻断解除、策略允许恢复时，按 Goal 的 `budget_exhausted` 状态及原具体原因（如 `budget_requests`）匹配并恢复 Routine；不是匹配字面原因 `budget_exhausted`。`watch` 无 Episode 回 `waiting_event`，有 Episode 才可调度。验收到下一次真实事件与 Claim。
4. **`session.ReduceGoal(current,facts,now) → Decision` 无 I/O。** 输入含审批与暂停、待发布操作、连续消费水位、活单、可用/暂占/冻结额度、未决副作用和当前交付证书。事务读取事实后写决定、必要命令和告警；外部执行者在事务外做 Git、Target 或模型调用，再提交新事实。`notification_events` 复用 `goal.blocked`、`goal.stalled`、`goal.budget_exhausted`、`goal.reconciliation_required`；按新告警事实推进来源修订并幂等写入，即使 Goal 主状态未变或健康槽继续运行；不得为发告警改掉等待原因。`GoalViewV2` 投影未解决事实，不依赖通知是否送达。

**待核销告警按事实存续。** `ReduceGoal` 在首个未决事实开启时递增修订并将新值写 `goals.reconcile_event_revision`，同一 Goal 的其他未决事实合并到这一代，普通状态更新不得改它。最后一项核销后置 NULL；SQL 只抑制该代未投递告警。`notification_goal` 不能因兄弟完工、等待切换而取消它。`internal/session/notification_deliveries.go:72` 的 `notificationWork.eligible` 必须同片增加专门分支：V2 `goal.reconciliation_required` 匹配未关闭的告警代次，而非 `goals.revision` 与三种终态。保留通道、授权、来源、显式取消和 TTL 限制，不改写正在发送的结果。主检出 `partial` 仅在 Target 有权威事实，独立投影给附着 Owner；不得假设它能在另一个 Home 事务内发通知。

### 2.4 D4：交付引用、显式应用和槽位释放

**两种操作，两处权威。** 交互式蜂后保留现场授权；Personal 与 Company 使用持久委托。三者复用见证、检查证书、范围与 Git 原语，不共用调度器。B 的 `bot_dispatch_merges` 只在 Home 记录发布，不再有 `checkout_apply` 模式。A 的手动订单只承诺候选；B 的手动发布独立审批准入，不要求原执行 grant 仍在有效期内；C 的自动发布依据活跃 `allow_auto_merge` 信封而非一次性执行 grant（发布行只绑定一种授权）。

**人工窗口。** A 的单工单终验与 B 起的交付模式在 Goal 创建时固定，不改写进行中的 A。手动交付模式的候选已签证、无其他可执行动作时，持久化 `paused / waiting_publish`，通过 `bot_dispatches` 的成功证据及 `GoalViewV2` 指明待决 C。未批准前不造空合流行、不领模型回合、不计停滞。`bot.dispatch.merge` 核对 Owner、当前目标与来源、合同和证书、授权代际及 Goal 修订，签署 `(dispatch_id,C,target_ref,expected_old_oid,verifyMs,expiry,operation_id)`，原子写 `bot_dispatch_commands` 与合流行。显式撤回源单是对当时未发操作的止损信号，不等同于自然到期；已撤回的审批不可重放。即使尚无合流行，源单显式撤回也使该候选退出待审批集合，按当前 Episode 重新归约。`bot.dispatch.cancelMerge` 以相同身份与版本 CAS 拒绝待批候选或取消未发批准；用无正文业务回执记拒绝，重启不能把同一候选再次列为待批。批准、拒绝、到期、撤权或来源失效必须重新归约。

1. **批次基线。** 首次从冻结目标分支的批准 OID 仅创建一次非检出 `refs/lcx/delivery/<goalId>`，已有引用必须核对所属 Goal 与工作区。每个决策批次取该引用当前 OID 为 $H_0$，写入订单和 Target 票据；`plannedWorktree` 与 `createDispatchCheckout` 都使用该 OID，不再于 `runtime/dispatch.go:55`、`dispatch_checkout.go:45` 重解析用户 `HEAD`。下一批看到上一批已发布成果。
2. **快路径与三路合成。** Target 按物理仓库与引用持排他 `mergeQueueLeaseID`，持久化 owner、fence、租期，接管先核销未决操作。不占主检出锁，不跨 Git I/O 持 SQLite 写锁。两条路径都先复核授权、清理、输入、相对 $H_k$ 的差异范围、模式、保护项及全树 `PinnedContracts` 的 Blob OID；树未变记 `no_change`，不制造空推进。
   - 若 $H_k=H_0$ 且 C 的唯一父为 $H_0$，原证书的 Subject、树、检查集合、审批代际、依赖和沙箱策略仍精确匹配，则令 $H_{int}=C$，直接进入相同的 `issuing` 与 CAS；不制造合流提交、不重复跑 Guard。缺少 Goal 要求的 Acceptance 只在 C 上补验；失效的 Guard 必须在重新获批后重验。不能因树相同跨 OID 借证。
   - 否则须有 Git ≥ 2.38 且探测通过 `merge-tree --write-tree`。在独立、无用户配置的对象仓执行 `git merge-tree --write-tree H_k C`，禁自定义 merge/filter 驱动、外部命令、钩子、系统/全局配置、替换对象和自动抓取；先检查两侧和合并基的属性及有效配置，发现外部驱动或无法排除时拒绝，不能只禁钩子。冲突或失败不签发。对合成树重复范围与全树校验，以固定身份、时间、消息及有序父 `-p H_k -p C` 生成 $H_{int}$，在该提交上独立跑 Guard 和所需 Acceptance。导入经核实对象后方可 CAS。两条路径都只在目标 OID 发布后采用 Acceptance。
3. **发出界限。** `verifying → issuing` 用一条带 owner、fence、未过期租约及预期状态的条件更新，在同一事务复核当前业务授权、绑定代次、策略、来源、期限、证书与目标隔离的最新证明，写入 `(target_ref,expected_old_oid,candidate_oid,candidate_tree)`。更新行数非 1 不执行。Target 持有物理隔离与排他引用租约，再核对实际工作区；不能假设两个库有共同事务。此前撤权取消 staged/queued/verifying 并使 fence 失效；此后保留 issuing 现场并核实，不因撤权伪造取消，也不准未经重新授权重发。只用禁钩子的 `git update-ref <target_ref> <H_int> <H_k>` 发布。
4. **按当前引用恢复。** 已等于候选或在受管单调发布链上证明候选为祖先，补记 `applied`；仍等于 $H_k$ 且授权、租约和证书重新核实通过，重发同一 CAS；已前进但不含候选，旧操作记 `superseded_base`，从新基线重新取得批准或复核信封，以新操作重合成并重验。引用丢失、历史重写、对象缺失、祖先查询错误或身份不明记 `outcome_unknown`，阻断该通道，不能把命令错误当作“非祖先”。若仍为 $H_k$ 但授权已失效，先隔离旧 owner，确认旧 Git 进程已退出且不能迟到写入；仅在受管历史与操作记录共同证明未生效后才按原 fence 的 CAS 结为 `cancelled`。不能证明则保留 `outcome_unknown`。`bot.dispatch.resolveMerge` 要求当前人工权限、`merge_id`、预期 fence、实际 OID 及核实证据摘要；重新取独占锁并复读引用后，只允许按上述证据补记 `applied`、`cancelled` 或 `superseded_base`，不执行 Git 写入、不恢复旧授权。仅凭租约过期或引用相等不得解锁。
5. **显式应用。** `worktrees.verifyAndApply` 是 Target 的独立命令，针对确切 `DeliveryOID` 而非某个 dispatch；即使原 Goal 完成也按当前人类授权、来源与有效证明判断。持工作区写租约，以稳定检出身份保存 `host_command_receipts.(apply_checkout,apply_state,apply_proof)`，含分支、旧 HEAD、`PreIndexTree`、受影响磁盘前像摘要和待应用 OID。复核正确分支、索引和工作树干净、无 ignored 重名，写前记 `issuing`，用 `git -c core.hooksPath=/dev/null merge --ff-only --no-overwrite-ignore <DeliveryOID>`。目标正常分叉时先拒绝，另行合成新集成提交、重验并重新确认，不静默更换审批对象。
6. **不承诺跨外部 Git 进程原子性。** 无论命令返回码，或重启发现 issuing，都比较分支名、原分支指向、HEAD、索引和磁盘。全匹配后像才是 `applied`；全匹配前像且确证未执行才是 `unchanged`；已知部分改变为 `partial`，同 HEAD 切分支、无法还原因果等为 `outcome_unknown`。保留现场、发出核销通知，禁止自动 reset/重试/清理回执；仅人工核对后以 `worktrees.resolveApply` 解锁。不能把命令成功当作更新了正确分支。

#### 应用回执与引用寿命（B 同片）

`internal/session/host_receipts.go` 与 `internal/migrate/migrate.go` 必须同步迁移。记 `U = apply_state IN ('issuing','partial','outcome_unknown')`，仅对有 `0052` 列的工作区表生成此谓词，不给全局 Control 库或旧版库拼入不存在的列。

- 写前为 `admitted / cleanup_pending / issuing`（可无 `run_id`）；半写、结果不明为 `settled / outcome_unknown / partial|outcome_unknown`。`CheckHostReceiptAdmissionIn` 的主体和全库两处均按旧未决条件 **OR U** 逐行计一次。`cleanReceiptPredicate` 保留 H1 等旧约束，再加 `AND (r.apply_state IS NULL OR r.apply_state NOT IN ('issuing','partial','outcome_unknown'))`。`RotateHostNamespace`、回收、维护、`CompactRetiredHostReceipts` 共用它；跳过未决行而非让 `apply_keep_unresolved` 中止整批，后者仅防误删。
- `AcknowledgeHostReceiptOutcomeUnknownIn` 在通用 ACK/墓碑判断前拒绝 U。`ReconcileOrphanedHostReceipts` 先枚举 U（含 `admitted` 无 Run），事务外按第 6 步取证，再按原回执、状态和证明 CAS 写回；启动核实前禁止通用恢复覆盖。`refuseActiveReceipts` 仅在版本 ≥52 时并入 U，并在跨过 52 之前检查，不等到降至 31 以下。
- `worktrees.resolveApply` 是原回执上的受权核销，允许已退役 namespace 的原义务。核对当前 Owner、原身份元组、预期状态与证明摘要，禁止 Git 写入。以原行内的专用核销回执保存唯一命令 ID、actor、意图摘要及结果，原子改 `resolved`、清 disposition 并保留原始结果。它只能释放一条已有义务，不走新增行准入，容量满时也能恢复；同 ID 异意图拒绝，不能复用原执行 ID。其余命令不得绕过容量限制。

**引用保留。** `refs/lcx/*` 是本地交付引用，不是保密边界。Core 只显式推送用户选择的分支，禁止 mirror 和包含该命名空间的通配 refspec，提醒外部 `git push --mirror` 仍会外传这些引用。候选在发布/拒绝终结、交付引用在 Goal 关闭且应用或明确放弃后才可回收；所有者配置的保留期到期且没有重试、核销、未决应用或证据依赖后，在同一引用租约下按预期旧 OID 条件删除。身份不符保留并告警；不触碰用户 refs，不强制 GC，删引用不等于擦除 Git 历史。

**漂移与盲审。** `report_contract_drift` 只保存已核实的范围内进度，不能把未验证进度发布为成功；立即释放 `ChildSlot`，数据库用 `blocked` 加 `reason='contract_drift'`，对外投影 `blocked_contract_drift`。Core 从受管任务身份继承 `work_unit_id`，重试/升版不得任意新建单元。按 `(work_unit_id,contract_rev)` 去重并 CAS 升版；两个不同版本连续漂移转单写者或人工。仅父级 `hub.respawnDriftedTask` 可重派。

同一 `RootID` 交互树才使用 `fact_*`。每个收件行独立 `factmsg_<random16>`；按收件人、锚点和类型折叠未投递旧修订，跨独立派活会话由 PM 中继。仅盲审角色且 `first_review_verdict_seq IS NULL` 时，查询、待投递判断、收件箱和 `steer.go` 一律屏蔽非父消息；写入首次有效判决后才解封。`MarkWorkerMessagesDelivered` 和 `AckWorkerMessages` 仅操作该接收者实际注入的 `seq IN (...)`，不按累计 through 确认。

### 2.5 D5：工种、认知与逐附件 `@vision`

Profile 从 Target 批准的 `config.Agents` 解析；空 Profile 保留原生默认执行姿态。工单掩码只能收窄项目开关：`disabled` 禁自动召回与认知工具；`read_only` 禁自动召回，只给 `recall_experiences`、`assess_cognition`；`read_propose` 才能按来源围栏开放 `adopt_experience`、`propose_experience`。后者衍生的检查同样受沙箱与白名单限制。

`internal/agent/loop.go` 两处图像门禁保留 `imageSlots`，仅在批准的 `@vision` 授信链、有效项目开关与可用路由下回退。`runtime/vision_fallback.go` 用 `window.Estimate(visionReq.Messages)` 计本地画布单位，非 Base64 请求字节或上游计费 Token。

$$
N_{req}=1+n,\quad 0\le n\le4,\qquad N_{req}\le R_{req}^{free}.
$$

`AdmitRequest` 先按当前 Run 和原租约检查可用请求次数 $R_{req}^{free}$。$n$ 是实际需要回退的图片数，另留一次 `PurposeMain`；原生多模态直送或无图时 $n=0$。不足则在发送前整组拒绝，不先消费部分图片。 `internal/session/provenance.go` 注册 `PurposeVision="vision"` 和 `SourceAttachment="attachment"`。在 `requests.go:288` 对 `manual`（含 `bot_chats`）和原生 `target` 只额外允许受权的 `PurposeVision`，不移除 Run、Turn/Ticket、Epoch、来源或策略门禁。先检查整组余量，再由同一 Run 串行逐项准入，不预扣两次。四图回退需五次请求：Target 走 `admitDispatchUnit` 累计 `dispatch_tickets.requests`，Home 只在结算时汇入 Campaign；受管控制回合走 `admitCampaignUnit` 及 `campaign_ledger`，纯手动会话只用自身 Run 的请求上限和 Usage，不伪造 Goal。每次使用独立逻辑 ID；已答不重发，未证发送结果记未知并停止，仅确证未发送可释放。发送前复查剩余组、租约及来源，不把一次预检当作后续授权。

**落表与撤回。** `attachment_ref=sessionID:msgSeq:imgIdx:imgSHA256`，索引从 0 起，末段为已校验图片解码后原始文件字节的 SHA-256（64 位小写 hex）；从右解析以兼容含冒号的会话 ID。每个视觉请求只读一图，`first_seq=last_seq=msgSeq`，在 `refs_json` 写 `att:<sha256hex(attachment_ref)>`。准入写事务按原消息和位置复核完整身份，不能仅信摘要。

- **先保存工具图身份。** `loop.go:1502–1524` 目前只提交文本。`takeToolImages` 完成授权、张数、格式与预算检查后，把有序摘要交给 `CommitToolResult`，与工具消息的 `session_id,seq`、Run/调用身份和来源边同事务冻结。`session_messages.tool_image_digests` 是按原位置排列的 1–4 个 64 位小写 hex 的紧凑 JSON 数组，逐项由 Core 校验，旧消息或无图用 NULL。验证时同时核对工具调用和当前 Run 的原图；像素仅在 Run 内存中，绝不写入消息、钩子或日志。在 `send.go:591` 的 `withoutToolImages` 前为获准回退的图片构建视觉输入；重启后只能复用有完整证明且未撤回的描述，不能从摘要恢复像素或冒充新图。
- **以实际发出的投影为准。** `agent/envelope.go:495–554` 在裁剪与候选选择后，将每张直送图的 `att:` 和每份代述的 `caption:<64hex>`（产物摘要）加入 `PurposeMain.refs_json`，包括 $n=0$ 的原生多模态直送；未选中的图片不记。两者均适配 `refRE` 的 96 字节上限。与已有引用一起检查 `MaxEnvelopeRefs`、编码长度和来源预算，超限则发送前拒绝或重新投影并重验，绝不单独截断引用。撤回时从完整身份计算 `att:`，可直接命中主请求，无须经过视觉子请求。
- `0055` 将 `0004.artifacts.kind` 扩展为含 `vision_caption`。`SettleVisionCaption` 在同一事务复核 fence、结算已答非主请求，写入按会话和内容摘要寻址的规范 `{attachment_ref,request_id,text}`（UTF-8，封装后 ≤16 KiB，正文为已接受的描述），并写两条 `derived_origins(kind='artifact',target_ref=hash)`，来源分别为原 `attachment` 与 `request`，标记血缘完整。即使两张图片文字相同，包装摘要也不同。只准受权投影消费，检查日志 API 不可按 hash 旁读。`AppendAnswered` 仍只接纳主请求，`decision_json` 永不承载正文，失败、未知或撤回不产生可见描述；显示思考、隐藏推理、签名及 Echo 均不入库或回放到这条通道。
- `source_fences(scope_kind='source',scope_ref='attachment:'||attachment_ref)` 经视觉请求引用、产物边、主请求引用、回答序号及后续派生边传播。`rawSourcesFenced`（含 `requests.go:414` 的物理窗口与 history splice）、`context_marks.go` 的 `contextEvidenceFenced` / `contextFoldsFenced`、准入重试、Resume、缓存、显示与导出都在同一快照检查实际来源闭包。按投影中实际引用的图片或产物匹配，不能因同会话存在一条边就误伤所有消息；也不能只看 `answered_seq`（视觉请求无回答行）。缺边、失源或闭包不完整则拒用。先阻断再清理描述正文与派生缓存，保留最小审计身份；仅该图及其后代失效，引用四图的联合回答整体失效，其他三份独立描述仍可用。

### 2.6 D6：版本、权限和业务回执

采用 §4.2 的连续 Schema 与 §4.3 的独立 Host minor。`IsBotMethod`、`IsGoalMethod`、`IsDispatchMethod`、Roster 分类器、`DispatchRequired`、工作区命令附加能力、解码、注册、SDK、Desktop 与执行时复核同批更新。不能用“分类成功”代替逐方法授权。`MethodAvailableAt` 仅比较协商版本；不得向已公开的同一 minor 追加方法或改动 `host-api-v1.1..v1.20.json`。

全局命令先预留 `RunGlobalDurable`；把 `NativeCommandID(namespace,command,Home incarnation)`、actor、动作、`contract_minor`、意图摘要和当时的无正文结果与业务变更同事务写入 Home `bot_dispatch_commands`。包括随机 ID 的 `goal.createV2`、预算增补、信封、Roster 和发布。重试先核对原身份和意图，按方法还原原始结果，不从可变 Goal/Seat 当前值推断。`internal/daemon/bot_receipts.go` 在通用 orphan 处理前按方法和原 Home 恢复；缺乏证明才 `outcome_unknown`。全局 `host_command_receipts` 与 Home 是两个数据库，不能把前者算成两份凭据。工作区应用只认 Target 本地回执。

## 3. 公式、计量单位与代码落点

### 3.1 五重权限交集与双界检查信封派生证明（`session.verifyDerivedOrderAgainstEnvelope`）

$$
\text{Authority}_{\text{eff}} = \text{Auth}_{\text{Principal}} \cap \text{Auth}_{\text{OrderGrant}} \cap \text{Auth}_{\text{WorkspaceTrust}} \cap \text{Auth}_{\text{ProfileCeiling}} \cap \text{Auth}_{\text{HarnessCap}}
$$

对基于活跃信封 $\mathcal{E}$ 派生的工单 $o$（固定继承 $o.\text{Issuer} = \mathcal{E}.\text{ClientID}$、$o.\text{GoalID} = \mathcal{E}.\text{GoalID}$ 与 Core 管理的 `work_unit_id`）：

$$
\text{ValidDerived}(o, \mathcal{E}, t) \iff \begin{cases}
\mathcal{E}.\text{state} = \text{'active'} \;\land\; t < \min(D_g, E_{\text{env}}) \;\land\; o.\text{BindingID} = \mathcal{E}.\text{BindingID} \\
\text{PathSubset}(o.\text{Paths},\ \mathcal{E}.\text{AllowedPaths}) \;\land\; \text{PathDisjoint}(o.\text{Paths},\ \mathcal{E}.\text{ProtectedPaths}) \\
o.\text{Profile} \in \mathcal{E}.\text{AllowedProfiles} \;\land\; o.\text{Harness} \in \mathcal{E}.\text{AllowedHarnesses} \\
\text{rank}(o.\text{CognitionMode}) \le \text{rank}(\mathcal{E}.\text{MaxCognitionMode}) \;\land\; (o.\text{Limits.ExternalFallback} \implies \mathcal{E}.\text{MaxPerOrderLimits.ExternalFallback}) \\
\forall c \in \mathcal{C}_{\text{int}}:\ 0 \le o.\text{Limits}_c \le \mathcal{E}.\text{MaxPerOrderLimits}_c \\
o.\text{GuardChecks} \subseteq \mathcal{E}.\text{AllowedChecks} \;\land\; \big(\neg\text{IsReadOnly}(o) \implies \mathcal{E}.\text{GuardChecks} \subseteq o.\text{GuardChecks}\big)
\end{cases}
$$

以上各行取逻辑与，先核对 §2.2 的全部身份、路径规范化及有效期。$D_g,E_{env},t$ 为 UTC 毫秒。读取限 `AllowedPaths ∪ ReadOnlyPaths`，写入另取 Seat 路径交集；保护列表只扣除 §2.1 允许且已签署的逐项例外。只读单写集为空。还要求 `o.GuardChecks ⊆ o.AllowedChecks ⊆ envelope.AllowedChecks`，`run_pinned_checks` 只能选其中已获批项，母 Goal 的 Acceptance 也不得超出其批准集合。无信封时由人工签署相同上限。

### 3.2 一个分配器，按作用域排除被替换的预留

`session.AvailableBudget` 是 `ClaimGoal`、`dispatchCapacity`、`settleStagedDispatch` 和预算展示共用的计算。作用域 $x$ 为 Goal 终身、适用的 `(RoutineGrant,Episode)`、`(RoutineGrant,UTC window)` 和 Seat 终身。归属在 Claim/首次预留时冻结，跨日结算不迁窗。$d$ 是维度：控制回合和原生单按 `attempts,requests,tools,active_ms`；V2 OMP 按 `attempts,ext_dispatches,ext_wall_ms`，不伪造原生 Token 消耗。次数为整数，时长为毫秒；仅 Seat 软上限零表示本层不限制，硬上限零禁止该资源。沿用 V1 已签署的额度映射，V2 新维度须显式批准。

$$
R_{x,d}^{\neg B}=\sum_{a\in LiveAttempts(x)}Q_{a,d}
 +\sum_{k\in (Conditional(x)\cup Held(x))\setminus B}Q_{k,d},\quad
A_{x,d}^{\neg B}=L_{x,d}-S_{x,d}-U_{x,d}-R_{x,d}^{\neg B},\qquad
\forall x,d:\ \sum_{j\in B\cap x}Q_{j,d}\le A_{x,d}^{\neg B}.
$$

$L,S,U,R,Q$ 分别为有效上限、已结算、未知冻结、活动预留、单项上限。$B$ 为本次替换的确切成员 ID 集合；新 Claim/初次准入不排除任何已有行。控制回合结算和派活提升在同一事务：先把交棒 Attempt 从活动集合转入 $S,U$ 再算余额，或用等价的原子投影（`goal_decision.go:223,246,299`）。不得用已消费后的余额再扣完整 Attempt；若暂存依赖交棒，须先锁住该 Attempt 后续支出。`routine_campaign_usage` 已含派活的活动或结算贡献与控制结算，按 `attempt_id/dispatch_id` 去重；另补未结算控制回合的预留，不重复求和。所有作用域都通过且权限、期限、路径仍有效才能提交。例：限 10、已用 2、兄弟占 6，本轮最多 2，不能另发 8；自己的 2 提升时也不能再扣一次。

### 3.3 按差额结算，独立解除物理隔离

**清理不能依赖正文。** 从 A 起，`ClaimDispatch`、`settleDispatchBudget` 以及 C 的 `ReconcileFrozenDispatch` 在事务中按 `dispatch_id` 和 Episode 读取 `bot_dispatch_reservations.(max_requests,max_tools,max_ms,max_verify_ms)`，C 起还读 `max_ext_dispatches,max_ext_ms`。这是 $Q_d$ 的唯一权威。`dispatch_private_delete` 的 V2 `limits` 只投影已知数值作兼容性诊断，禁止复制未知键、用它重算摘要或授权。预留缺失或身份不符须冻结核查，不能当作零。`cancelling/reconciling` 可续独立的有界清理租约，绝不延长执行权；只核实、清理、结算，不再 Start。

$$
E_{ms}=\min(Q_{ms},\max(0,observed\_wall\_ms)),\qquad overrun_{ms}=\max(0,observed\_wall\_ms-Q_{ms}).
$$

$$
(S'_d,U'_d,state')=\begin{cases}
(0,0,\mathrm{released}) & zeroStart\land u\land e\\
(E_d,0,\mathrm{settled}) & \neg zeroStart\land u\land e\\
(E_d,Q_d-E_d,\mathrm{frozen}) & \neg u\\
(E_d,0,\mathrm{frozen}) & u\land\neg e
\end{cases}
\qquad (\Delta S_d,\Delta U_d)=(S'_d-S_d,U'_d-U_d).
$$

`session.settleDispatchBudget` 与 `Store.ReconcileFrozenDispatch` 使用同一转换。$u$ 为 `usage_known`，$e$ 为 `effect_confirmed`（含清理），右侧旧值为该预留原贡献，不是整个 Goal 的和。首次释放活动预留，核销只改差额。只对计费时长钳位，保留 `overrun_ms`；计数用已证实的下界，超出预留属于协议错误，保留原值、阻断并核查，不能截小成合法用量。有效未知行满足 $S'_d+U'_d=Q_d$。合成断连 $E=0,U'=Q$，观测时长只入 `provisional_ms`。后到权威零启动回执冲销全部冻结；部分已知 2、未知 3 后核定为 4，差额为 $(+2,-3)$ 而非再加 4。`usage_known=1,effect_confirmed=0` 不再冻结额度，但仍保留物理隔离。

### 3.4 当前验收与历史进度分开（`session.ReduceGoal`）

$$
1\le K\le62,\quad W_{want}=2^K-1,\quad W_{now}=W(DeliveryOID,ContractRev,ApprovalEpoch),\quad
newBits=W_{now}\mathbin{\&}\neg highWater,\quad highWater'=highWater\mathbin{\vert}W_{now}.
$$

只对母 Goal 的验收项编号，位运算限 $K$ 位；A 用指定 C，文本验收用当前授权结果身份。完结须当前 $W_{now}=W_{want}$、无待合流、在途写者或未核实副作用，且满足 §4.1；不可 OR 两个不同提交的通过位。`goal_episodes.high_water` 仅防重复计进度，合同切换另建验收基线。每个**已结清决策批次**按批次身份幂等归约一次；新位、已发布的树改变或同单元合法漂移升版（连续少于 2 次）清零，否则加一。无单的真实决策用 Attempt ID；单纯等兄弟、分页和重复投递不计决策。`no_change`、仅换父提交、重复报告不算进度。连续三次且无在途工作，阻断为 `stall_no_progress`。

### 3.5 事实扇出、提示词与合流排队

$$
N_{emit}\le4\cdot8=32\quad(\text{per sender per turn}),\qquad N_{root}+N_{new}-N_{coalesced}\le1000-N_{directReserve}.
$$

`internal/session/worker_messages.go` 按同一 Root 的实际计数口径在同一写事务折叠、预留直达消息容量、准入或拒绝整次 fan-out。32 个发送者即可产生 1,024 行，不能拿单发送者上界证明安全。只追加末尾差量，不重排稳定提示前缀；事实注入上限为 `min(1024, 剩余 ViewCap)` 个 `window.Estimate` 本地单位，未装入的消息不能 ACK。按页记录注入量、缓存命中和真实 Usage，本地估算不是计费 Token。以相同单位测得中位工作时长 $T_w$、串行合流检查时长 $C_m$ 时，建议槽数 $\min(8,\max(1,\lfloor T_w/C_m\rfloor))$，无样本或 $C_m\le0$ 时取 1；这是启发式，不是吞吐保证或绕过 worker 上限的授权。

## 4. 归约、分片迁移与外部契约

### 4.1 `ReduceGoal` 的决策顺序

每次先追加事实、更新账本和隔离、发必要告警，再从上到下选调度决定。已有 `active_attempt` 时只交由其 fenced 收尾或撤销流程写终态，绝不由异步回执清空 owner 或另发 Claim。沿用 `0040` 的 `ready ⇔ due_ms IS NOT NULL` 与 `active_attempt` 约束。`N_live` 计入已暂存、执行、清理和未结发布。

**等待不是停止。** 三种等待均存 `desired='active', state='paused', due_ms=NULL`，用 `reason` 区分；`readGoal` 和 `GoalViewV2` 无损投影。只在仍有健康运行槽时使用 `waiting_dispatch`，不会把它们切入另两种等待。`waiting_publish` 等人工，`waiting_reconcile` 等证据，不领模型、不计停滞、不撤权；`blocked` 留给确实必须停止的情况。`NextDispatchDue` 和发布/核销 worker 独立回收过期租约、处理取消与有界退避，不依赖 Goal 的模型 due。`waitAvailable` 不再把全部冻结行当作全局禁令。

**每次变更都须有出口。** B 即实现单槽归约子集。SQL 在合流终结、撤回最后一个授权槽或 C 的信封停止时，把受影响的等待 Goal 标记 `ready / reduce_pending` 并写 `due_ms`。信封先取消未发合流再撤 grants，保留已发证据，末尾再按全量事实兜底，不依赖 SQLite 同类触发器顺序。该标记只要求零模型归约，绝不是领模型的许可：常规写入者在原事务末重算；`ClaimGoal` 在额度判定前及重启扫描必须先清算遗留标记。撤权与末单完成同回合时，由原 Attempt 的 fenced 收尾归约。恢复还扫描无有效等待对象的旧等待行。**账本核销、补款、人工决定、最后一张回执**都在同一事务重新归约；复核原授权、策略和期限后才能离开等待，不能要求对 `blocked` 执行无效 `resume`。

| 优先事实 | 决定及唤醒来源 |
|---|---|
| 真正暂停、取消、安全阻断或整个 Goal 失权 | 停新操作，清理并核实已发副作用。单单或信封撤回只停止对应工作；其余按下列事实判断。 |
| 仅剩待核销效果、`issuing/outcome_unknown` 或 `budget_unknown`，无其他可执行动作 | `paused / waiting_reconcile`，保留对应隔离与告警；主动核对或使用明确的人工入口。若仍有健康工作，只隔离受影响范围，继续向下归约。 |
| 已签证候选 | 有效批准下优先执行无模型 `VerifyAndPublishDeliveryRef`，仍核对清理、期限和检查预算。手动模式无待发批准且无运行兄弟时进入 `paused / waiting_publish`；不为等人工先写 `budget_exhausted`。 |
| 当前验收达成且 `N_live=0`、无未决效果 | 事务记录最终证据并明确处理尾页（标为终态归档，不伪装已发给模型）；`continuous → completed`，`watch` 结清 Episode 后回 `waiting_event`。未知用量保留核销。 |
| `watch` 无活动 Episode | `waiting_event`；增补不是事件，不生成空 Episode。 |
| 有未读 `result_seq > consumed_seq`（含未入页的旧结果）且能负担控制回合 | `ready`，下次 Claim 从连续水位续读；即使本轮又派了新单，也不覆盖该唤醒。 |
| 无新动作且 `N_live>0`，或余额仅被兄弟暂占 | `paused / waiting_dispatch`，不记停滞。兄弟完成、撤权、持久重试或核销触发重算。 |
| 无有效工作可等 | 若已无继续执行的授权或可审批候选，明确 `blocked / dispatch_revoked` 或 `envelope_revoked`；仅因冻结无余额走 `waiting_reconcile`，真正耗尽走 `budget_exhausted / budget_<dimension>`，纯停滞按 §3.4。其他可付费行动才回 `ready`。 |

### 4.2 SQLite `0051`–`0055`：每片一个版本和独立 DOWN

以下为可抽取的设计 SQL。每对依次为 `internal/migrate/sql/<name>.sql` 与 `internal/migrate/sql/down/<name>.down.sql` 的正文，不写事务或 `user_version`；由迁移器包裹。每步开启外键，并按 `recursive_triggers=0` 验收。DOWN 只允许无损状态；临时 `keep_*` 表的 CHECK 失败须回滚整个版本，不删除证据换取可降级性。旧库在停止领取的维护窗口内升级，先完成回填和校验再开放新能力；未升级的 Target 不接收新合同。

`internal/migrate/migrate.go:341` 的 `checkCognitionSchema` 保留外层 `?1 < 46 OR …`。A–C 不删旧索引。**到 D 才替换**旧双索引谓词，E 再增最后一行；不得把 E 的依赖带入 A。各片同提交追加自己 `?1 < version OR …` 的列、表、触发器和索引定义检查，除名称和 partial/unique 外校验索引键序及 WHERE 语义，低版本仍按自己的契约验库。

```text
((?1<54 AND (SELECT count(*) FROM pragma_index_list('bot_dispatches')
 WHERE name IN ('idx_dispatch_live','idx_dispatch_worker') AND "unique"=1 AND partial=1)=2)
 OR (?1>=54 AND (SELECT count(*) FROM pragma_index_list('bot_dispatches')
 WHERE name IN ('idx_dispatch_goal_slot','idx_dispatch_batch') AND "unique"=1 AND partial=1)=2
 AND EXISTS(SELECT 1 FROM pragma_index_list('bot_dispatches') WHERE name='idx_dispatch_owner' AND "unique"=0 AND partial=1)
 AND NOT EXISTS(SELECT 1 FROM pragma_index_list('bot_dispatches') WHERE name IN ('idx_dispatch_live','idx_dispatch_worker'))))
AND (?1<55 OR EXISTS(SELECT 1 FROM pragma_index_list('bot_dispatches') WHERE name='idx_dispatch_seat_live' AND "unique"=1 AND partial=1))
```

#### Slice A · `0051_candidate_verification`

不依赖发布、信封、批次或 Seat。`0047.final_digest` 在 V2 非回答验收时为明确空字符串，不推断版本。撤回后只凭预留和不含正文的身份完成清理，不重新计算已擦除正文的摘要。

**UP**

```sql
ALTER TABLE goals ADD COLUMN acceptance_version INTEGER NOT NULL DEFAULT 1 CHECK(acceptance_version IN (1,2));

ALTER TABLE bot_work_orders ADD COLUMN spec_version INTEGER NOT NULL DEFAULT 1 CHECK(spec_version IN (1,2));

ALTER TABLE bot_dispatch_commands ADD COLUMN contract_minor INTEGER NOT NULL DEFAULT 0 CHECK(contract_minor=0 OR contract_minor>=21);

ALTER TABLE dispatch_tickets ADD COLUMN spec_version INTEGER NOT NULL DEFAULT 1 CHECK(spec_version IN (1,2));
ALTER TABLE dispatch_tickets ADD COLUMN acceptance_mode TEXT NOT NULL DEFAULT 'final_sha256' CHECK(acceptance_mode IN ('final_sha256','checks','report_keys'));
ALTER TABLE dispatch_tickets ADD COLUMN base_oid TEXT NOT NULL DEFAULT '';
ALTER TABLE dispatch_tickets ADD COLUMN created_ms INTEGER NOT NULL DEFAULT 0 CHECK(created_ms>=0);
ALTER TABLE dispatch_tickets ADD COLUMN candidate_tree TEXT NOT NULL DEFAULT '';
ALTER TABLE dispatch_tickets ADD COLUMN candidate_oid TEXT NOT NULL DEFAULT '';
ALTER TABLE dispatch_tickets ADD COLUMN seal_state TEXT NOT NULL DEFAULT 'none' CHECK(seal_state IN ('none','prepared','verified','pinned','blocked','outcome_unknown'));
ALTER TABLE dispatch_tickets ADD COLUMN certificate TEXT CHECK(certificate IS NULL OR (json_valid(certificate) AND json_type(certificate)='object' AND length(CAST(certificate AS BLOB))<4096));

ALTER TABLE dispatch_tickets ADD COLUMN acceptance_certificate TEXT CHECK(acceptance_certificate IS NULL OR (json_valid(acceptance_certificate) AND json_type(acceptance_certificate)='object' AND length(CAST(acceptance_certificate AS BLOB))<4096));

ALTER TABLE bot_dispatch_reservations ADD COLUMN max_verify_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_verify_ms BETWEEN 0 AND 86400000);
ALTER TABLE dispatch_tickets ADD COLUMN worker_started_ms INTEGER NOT NULL DEFAULT 0 CHECK(worker_started_ms>=0);
ALTER TABLE dispatch_tickets ADD COLUMN verify_remaining_ms INTEGER NOT NULL DEFAULT 0 CHECK(verify_remaining_ms BETWEEN 0 AND 86400000);
ALTER TABLE dispatch_tickets ADD COLUMN verify_step TEXT CHECK(verify_step IS NULL OR (json_valid(verify_step) AND json_type(verify_step)='object'));

DROP TRIGGER dispatch_private_delete;
CREATE TRIGGER dispatch_private_delete AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active'
  AND order_id IN (SELECT order_id FROM bot_work_orders WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref));
 -- Only trusted identity and numeric cleanup inputs survive. Never copy unknown V2 keys.
 UPDATE bot_work_orders SET spec=CASE WHEN spec_version=1 THEN json_set(spec,'$.objective','', '$.paths',json('[]'))
  ELSE json_object('goalId',goal_id,'bindingId',binding_id,'harness',CASE json_extract(spec,'$.harness') WHEN 'omp' THEN 'omp' WHEN 'lcx' THEN 'lcx' END,
   'limits',json_object('maxRequests',CAST(json_extract(spec,'$.limits.maxRequests') AS INTEGER),
    'maxTools',CAST(json_extract(spec,'$.limits.maxTools') AS INTEGER),
    'maxWallMs',CAST(json_extract(spec,'$.limits.maxWallMs') AS INTEGER),
    'verifyMs',CAST(json_extract(spec,'$.limits.verifyMs') AS INTEGER),
    'deadlineMs',CAST(json_extract(spec,'$.limits.deadlineMs') AS INTEGER))) END
  WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
 UPDATE bot_dispatch_instructions SET body='' WHERE dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref));
 UPDATE goals SET
  objective=CASE WHEN NEW.scope_kind='privacy' THEN '' ELSE objective END,
  acceptance=CASE WHEN NEW.scope_kind='privacy' THEN '{}' ELSE acceptance END,
  state=CASE WHEN active_attempt IS NOT NULL THEN 'recovering' WHEN state IN ('completed','failed','cancelled') THEN state ELSE 'blocked' END,
  reason='session_fenced',due_ms=NULL,revision=revision+1
  WHERE acceptance_version=2 AND (reason<>'session_fenced' OR (NEW.scope_kind='privacy' AND (objective<>'' OR acceptance<>'{}')))
   AND goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
    UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
    UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
END;
```

**DOWN**

```sql
CREATE TEMP TABLE keep_51(ok INTEGER CHECK(ok=1));
INSERT INTO keep_51 SELECT
 NOT EXISTS(SELECT 1 FROM goals WHERE acceptance_version<>1)
 AND NOT EXISTS(SELECT 1 FROM bot_work_orders WHERE spec_version<>1)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=21)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_reservations WHERE max_verify_ms<>0)
 AND NOT EXISTS(SELECT 1 FROM dispatch_tickets WHERE worker_started_ms<>0 OR verify_remaining_ms<>0 OR verify_step IS NOT NULL OR spec_version<>1 OR acceptance_mode<>'final_sha256' OR base_oid<>'' OR created_ms<>0 OR candidate_tree<>'' OR candidate_oid<>'' OR seal_state<>'none' OR certificate IS NOT NULL OR acceptance_certificate IS NOT NULL);
DROP TABLE keep_51;

DROP TRIGGER dispatch_private_delete;
CREATE TRIGGER dispatch_private_delete AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref));
 UPDATE bot_work_orders SET spec=json_set(spec,'$.objective','', '$.paths',json('[]')) WHERE goal_id IN
  (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
 UPDATE bot_dispatch_instructions SET body='' WHERE dispatch_id IN
  (SELECT d.dispatch_id FROM bot_dispatches d JOIN bot_work_orders o USING(order_id) WHERE json_extract(o.spec,'$.objective')='');
END;

ALTER TABLE dispatch_tickets DROP COLUMN verify_step;
ALTER TABLE dispatch_tickets DROP COLUMN verify_remaining_ms;
ALTER TABLE dispatch_tickets DROP COLUMN worker_started_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN max_verify_ms;
ALTER TABLE dispatch_tickets DROP COLUMN acceptance_certificate;
ALTER TABLE dispatch_tickets DROP COLUMN certificate;
ALTER TABLE dispatch_tickets DROP COLUMN seal_state;
ALTER TABLE dispatch_tickets DROP COLUMN candidate_oid;
ALTER TABLE dispatch_tickets DROP COLUMN candidate_tree;
ALTER TABLE dispatch_tickets DROP COLUMN created_ms;
ALTER TABLE dispatch_tickets DROP COLUMN base_oid;
ALTER TABLE dispatch_tickets DROP COLUMN acceptance_mode;
ALTER TABLE dispatch_tickets DROP COLUMN spec_version;
ALTER TABLE bot_dispatch_commands DROP COLUMN contract_minor;
ALTER TABLE bot_work_orders DROP COLUMN spec_version;
ALTER TABLE goals DROP COLUMN acceptance_version;
```

#### Slice B · `0052_delivery_publication`

人工批准用 `manual_approval_id=operation_id` 指向同事务的 `bot_dispatch_commands` 发布回执，不拿执行 grant 充当当前批准。B 要求人工批准，C 引入信封后强制恰好一种来源；任何重派或改基都用新 operation。Target 按仓库身份串行修改引用，Home 索引只排斥本 Home 的竞争。未决应用必须同时有稳定 `apply_checkout` 和有界无路径 `apply_proof`。

**UP**

```sql
CREATE TABLE bot_dispatch_merges (
 merge_id TEXT PRIMARY KEY, operation_id TEXT NOT NULL UNIQUE,
 goal_id TEXT NOT NULL, episode_id TEXT NOT NULL,
 dispatch_id TEXT NOT NULL REFERENCES bot_dispatches(dispatch_id),
 binding_id TEXT NOT NULL REFERENCES bot_workspace_bindings(binding_id),
 manual_approval_id TEXT REFERENCES bot_dispatch_commands(operation_id)
  CHECK(manual_approval_id IS NULL OR manual_approval_id=operation_id),
 target_ref TEXT NOT NULL, source_commit TEXT NOT NULL, source_tree TEXT NOT NULL,
 expected_old_oid TEXT NOT NULL DEFAULT '', candidate_oid TEXT NOT NULL DEFAULT '', candidate_tree TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL CHECK(state IN ('staged','queued','verifying','issuing','applied','no_change',
  'superseded_base','conflict','check_failed','outcome_unknown','cancelled','blocked')),
 reason TEXT NOT NULL DEFAULT '',
 certificate TEXT CHECK(certificate IS NULL OR (json_valid(certificate) AND json_type(certificate)='object' AND length(CAST(certificate AS BLOB))<4096)),
 acceptance_certificate TEXT CHECK(acceptance_certificate IS NULL OR (json_valid(acceptance_certificate) AND json_type(acceptance_certificate)='object' AND length(CAST(acceptance_certificate AS BLOB))<4096)),
 owner TEXT NOT NULL DEFAULT '', fence INTEGER NOT NULL DEFAULT 0 CHECK(fence>=0),
 lease_ms INTEGER NOT NULL DEFAULT 0 CHECK(lease_ms>=0), created_ms INTEGER NOT NULL, settled_ms INTEGER,
 publish_deadline_ms INTEGER NOT NULL CHECK(publish_deadline_ms>created_ms),
 FOREIGN KEY(goal_id,episode_id) REFERENCES goal_episodes(goal_id,episode_id),
 CHECK((state IN ('staged','queued','verifying','issuing','outcome_unknown'))=(settled_ms IS NULL)),
 CHECK(state NOT IN ('issuing','applied') OR (expected_old_oid<>'' AND candidate_oid<>'' AND candidate_tree<>'' AND certificate IS NOT NULL))
) STRICT;
CREATE UNIQUE INDEX idx_dispatch_merge_active ON bot_dispatch_merges(dispatch_id)
 WHERE state IN ('staged','queued','verifying','issuing','outcome_unknown','applied','no_change');
CREATE UNIQUE INDEX idx_merge_ref_owner ON bot_dispatch_merges(binding_id,target_ref)
 WHERE state IN ('verifying','issuing','outcome_unknown');
CREATE INDEX idx_dispatch_merge_goal ON bot_dispatch_merges(goal_id,state,created_ms);

ALTER TABLE bot_dispatch_merges ADD COLUMN verify_remaining_ms INTEGER NOT NULL DEFAULT 0 CHECK(verify_remaining_ms BETWEEN 0 AND 86400000);
ALTER TABLE bot_dispatch_merges ADD COLUMN verify_step TEXT CHECK(verify_step IS NULL OR (json_valid(verify_step) AND json_type(verify_step)='object'));

CREATE TRIGGER merge_manual_required BEFORE INSERT ON bot_dispatch_merges
WHEN NEW.manual_approval_id IS NULL BEGIN
 SELECT RAISE(ABORT,'manual publication approval required');
END;
CREATE TRIGGER merge_approval_identity BEFORE INSERT ON bot_dispatch_merges
WHEN NEW.manual_approval_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands
 WHERE operation_id=NEW.manual_approval_id AND action='bot.dispatch.merge' AND contract_minor>=22) BEGIN
 SELECT RAISE(ABORT,'unrecognized publication approval');
END;
CREATE TRIGGER merge_approval_immutable BEFORE UPDATE OF manual_approval_id,operation_id,dispatch_id,goal_id,episode_id,binding_id,target_ref,source_commit,source_tree,publish_deadline_ms ON bot_dispatch_merges BEGIN
 SELECT RAISE(ABORT,'immutable publication identity');
END;
CREATE TRIGGER merge_terminal_wake AFTER UPDATE OF state ON bot_dispatch_merges
WHEN OLD.settled_ms IS NULL AND NEW.settled_ms IS NOT NULL BEGIN
 UPDATE goals SET state='ready',due_ms=CAST(unixepoch('subsec')*1000 AS INTEGER),reason='reduce_pending',revision=revision+1
  WHERE goal_id=NEW.goal_id AND episode_id=NEW.episode_id AND state='paused' AND desired='active' AND reason IN ('waiting_dispatch','waiting_publish','waiting_reconcile');
END;

DROP TRIGGER dispatch_grant_stop;
CREATE TRIGGER dispatch_grant_stop AFTER UPDATE OF state ON bot_execution_grants
WHEN NEW.state='revoked' AND OLD.state='active' BEGIN
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE grant_id=NEW.grant_id AND state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='grant_revoked',control_revision=control_revision+1
  WHERE grant_id=NEW.grant_id AND state IN ('staged','queued','admitting','running','reconciling');
 UPDATE goals SET state='blocked',reason='dispatch_revoked',revision=revision+1
  WHERE acceptance_version=1 AND state='paused' AND reason='waiting_dispatch' AND goal_id IN
   (SELECT goal_id FROM bot_dispatches WHERE grant_id=NEW.grant_id AND state='cancelling');

 UPDATE goals SET state='ready',due_ms=CAST(unixepoch('subsec')*1000 AS INTEGER),reason='reduce_pending',revision=revision+1
  WHERE acceptance_version=2 AND state='paused' AND desired='active' AND reason IN ('waiting_dispatch','waiting_publish','waiting_reconcile')
   AND EXISTS(SELECT 1 FROM bot_dispatches d WHERE d.grant_id=NEW.grant_id AND d.goal_id=goals.goal_id
    AND (d.state IN ('cancelling','cancelled') OR (goals.reason='waiting_publish' AND d.state='succeeded' AND d.episode_id=goals.episode_id)))
   AND NOT EXISTS(SELECT 1 FROM bot_dispatches s JOIN bot_execution_grants a USING(grant_id)
    WHERE s.goal_id=goals.goal_id AND a.state='active' AND s.state IN ('staged','queued','admitting','running','reconciling'))
   AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges m WHERE m.goal_id=goals.goal_id AND m.settled_ms IS NULL);
END;

ALTER TABLE host_command_receipts ADD COLUMN apply_checkout TEXT;
ALTER TABLE host_command_receipts ADD COLUMN apply_state TEXT CHECK(apply_state IN ('issuing','applied','partial','outcome_unknown','unchanged','resolved'));
ALTER TABLE host_command_receipts ADD COLUMN apply_proof TEXT
 CHECK(apply_proof IS NULL OR (json_valid(apply_proof) AND json_type(apply_proof)='object' AND length(CAST(apply_proof AS BLOB))<=4096))
 CHECK(apply_state IS NULL OR (method='worktrees.verifyAndApply' AND coalesce(length(apply_checkout),0)>0 AND apply_proof IS NOT NULL AND
  CASE apply_state WHEN 'issuing' THEN phase='admitted' AND disposition='cleanup_pending'
   WHEN 'partial' THEN phase='settled' AND disposition='outcome_unknown'
   WHEN 'outcome_unknown' THEN phase='settled' AND disposition='outcome_unknown'
   ELSE phase IN ('settled','tombstone') AND disposition='' END));

CREATE UNIQUE INDEX idx_apply_unresolved ON host_command_receipts(apply_checkout)
 WHERE apply_state IN ('issuing','partial','outcome_unknown');
CREATE TRIGGER apply_keep_proof BEFORE UPDATE ON host_command_receipts
WHEN OLD.apply_state IN ('issuing','partial','outcome_unknown') AND
 (NEW.apply_state IS NULL OR NEW.apply_checkout IS NOT OLD.apply_checkout OR NEW.apply_proof IS NOT OLD.apply_proof
  OR (OLD.apply_state IN ('partial','outcome_unknown') AND NEW.apply_state NOT IN ('partial','outcome_unknown','resolved'))) BEGIN
 SELECT RAISE(ABORT,'preserve checkout evidence');
END;
CREATE TRIGGER apply_keep_unresolved BEFORE DELETE ON host_command_receipts
WHEN OLD.apply_state IN ('issuing','partial','outcome_unknown') BEGIN
 SELECT RAISE(ABORT,'checkout requires reconciliation');
END;

CREATE TRIGGER merge_goal_stop AFTER UPDATE OF state,desired ON goals WHEN NEW.desired<>'active' OR NEW.state IN ('blocked','cancelled','failed','completed','budget_exhausted') BEGIN
 UPDATE bot_dispatch_merges SET state='cancelled',reason='goal_stopped',fence=fence+1,settled_ms=CAST(unixepoch('subsec')*1000 AS INTEGER)
  WHERE state IN ('staged','queued','verifying') AND goal_id=NEW.goal_id;
END;

CREATE TRIGGER merge_grant_stop AFTER UPDATE OF state ON bot_execution_grants WHEN NEW.state='revoked' AND OLD.state='active' BEGIN
 UPDATE bot_dispatch_merges SET state='cancelled',reason='grant_revoked',fence=fence+1,settled_ms=CAST(unixepoch('subsec')*1000 AS INTEGER)
  WHERE state IN ('staged','queued','verifying') AND dispatch_id IN
   (SELECT dispatch_id FROM bot_dispatches WHERE grant_id=NEW.grant_id);
END;

CREATE TRIGGER merge_private_stop AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_dispatch_merges SET state='cancelled',reason='session_fenced',fence=fence+1,settled_ms=CAST(unixepoch('subsec')*1000 AS INTEGER)
  WHERE state IN ('staged','queued','verifying') AND goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
END;
```

**DOWN**

```sql
CREATE TEMP TABLE keep_52(ok INTEGER CHECK(ok=1));
INSERT INTO keep_52 SELECT
 NOT EXISTS(SELECT 1 FROM bot_dispatch_merges)
 AND NOT EXISTS(SELECT 1 FROM goals WHERE reason IN ('reduce_pending','waiting_publish','waiting_reconcile'))
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=22)
 AND NOT EXISTS(SELECT 1 FROM host_command_receipts WHERE method='worktrees.verifyAndApply' OR method='worktrees.resolveApply' OR apply_state IS NOT NULL OR apply_checkout IS NOT NULL OR apply_proof IS NOT NULL);
DROP TABLE keep_52;

DROP TRIGGER dispatch_grant_stop;
CREATE TRIGGER dispatch_grant_stop AFTER UPDATE OF state ON bot_execution_grants
WHEN NEW.state='revoked' AND OLD.state='active' BEGIN
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE grant_id=NEW.grant_id AND state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='grant_revoked',control_revision=control_revision+1
  WHERE grant_id=NEW.grant_id AND state IN ('staged','queued','admitting','running','reconciling');
 UPDATE goals SET state='blocked',reason='dispatch_revoked',revision=revision+1
  WHERE state='paused' AND reason='waiting_dispatch' AND goal_id IN
   (SELECT goal_id FROM bot_dispatches WHERE grant_id=NEW.grant_id AND state='cancelling');
END;
DROP TRIGGER merge_terminal_wake;
DROP TRIGGER merge_approval_identity;
DROP TRIGGER merge_approval_immutable;
DROP TRIGGER merge_manual_required;
DROP TRIGGER merge_private_stop;
DROP TRIGGER merge_grant_stop;
DROP TRIGGER merge_goal_stop;
DROP TRIGGER apply_keep_proof;
DROP TRIGGER apply_keep_unresolved;
DROP INDEX idx_apply_unresolved;

ALTER TABLE host_command_receipts DROP COLUMN apply_proof;
ALTER TABLE host_command_receipts DROP COLUMN apply_state;
ALTER TABLE host_command_receipts DROP COLUMN apply_checkout;

DROP TABLE bot_dispatch_merges;
```

#### Slice C · `0053_delegation_accounting`

先前 `frozen` 行按不确定处理，已知贡献不重复加。所有旧检出先隔离；同版 Go 按 §2.3 验证历史证据后解除已证清理的隔离。启动和恢复都扫描未决项。旧控制回合若有未映射的 `campaign_ledger` 未知扣款，必须逐项核对并只补未计入的差额，不能猜测历史用量。`routine_campaign_usage` 的调用方必须同片改用具名列。

**往返界限。** 347 个对象的完全往返只描述从无相关业务事实的 `0050` 库执行十段 SQL。历史票据只要 `session_id IS NOT NULL`，即使已成功，也先置 `executor_unconfirmed=effect_unconfirmed=1`；单跑 SQL 后立刻 DOWN 必须拒绝。Target 校验并清除隔离后，仍须逐项满足各版 `keep_*`（如无未知余额、未决告警、人工核销证据或新命令）。不得为了降级抹除历史。

**UP**

```sql
CREATE TABLE bot_delegation_envelopes (
 envelope_id TEXT PRIMARY KEY,
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
 bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id),
 authority_revision INTEGER NOT NULL CHECK(authority_revision>0),
 goal_id TEXT NOT NULL REFERENCES goals(goal_id),
 binding_id TEXT NOT NULL REFERENCES bot_workspace_bindings(binding_id),
 scope_generation INTEGER NOT NULL,
 workspace_id TEXT NOT NULL,
 incarnation TEXT NOT NULL,
 target_ref TEXT NOT NULL DEFAULT '',
 spec TEXT NOT NULL CHECK(json_valid(spec) AND json_type(spec)='object'),
 digest TEXT NOT NULL,
 actor TEXT NOT NULL DEFAULT '',
 client_id TEXT NOT NULL DEFAULT '',
 generation TEXT NOT NULL DEFAULT '',
 expires_ms INTEGER NOT NULL,
 state TEXT NOT NULL DEFAULT 'draft' CHECK(state IN ('draft','active','revoked','expired')),
 reason TEXT NOT NULL DEFAULT '',
 created_ms INTEGER NOT NULL
) STRICT;
CREATE UNIQUE INDEX idx_delegation_active_goal ON bot_delegation_envelopes(goal_id) WHERE state='active';
CREATE INDEX idx_delegation_envelope_goal ON bot_delegation_envelopes(goal_id,binding_id,state);

ALTER TABLE bot_work_orders ADD COLUMN envelope_id TEXT REFERENCES bot_delegation_envelopes(envelope_id);
ALTER TABLE bot_work_orders ADD COLUMN work_unit_id TEXT NOT NULL DEFAULT '';
ALTER TABLE bot_work_orders ADD COLUMN contract_rev INTEGER NOT NULL DEFAULT 0 CHECK(contract_rev>=0);

DROP TRIGGER merge_manual_required;
ALTER TABLE bot_dispatch_merges ADD COLUMN envelope_id TEXT REFERENCES bot_delegation_envelopes(envelope_id)
 CHECK((manual_approval_id IS NOT NULL) <> (envelope_id IS NOT NULL));
CREATE TRIGGER merge_envelope_binding BEFORE INSERT ON bot_dispatch_merges
WHEN NEW.envelope_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM bot_delegation_envelopes e
 JOIN bot_work_orders o ON o.envelope_id=e.envelope_id JOIN bot_dispatches d ON d.order_id=o.order_id
 WHERE e.envelope_id=NEW.envelope_id AND e.state='active' AND e.goal_id=NEW.goal_id
 AND e.binding_id=NEW.binding_id AND e.target_ref=NEW.target_ref AND d.dispatch_id=NEW.dispatch_id
 AND d.goal_id=NEW.goal_id AND d.episode_id=NEW.episode_id) BEGIN
 SELECT RAISE(ABORT,'unbound publication envelope');
END;
CREATE TRIGGER merge_envelope_immutable BEFORE UPDATE OF envelope_id ON bot_dispatch_merges BEGIN
 SELECT RAISE(ABORT,'immutable publication envelope');
END;
ALTER TABLE goals ADD COLUMN reconcile_event_revision INTEGER CHECK(reconcile_event_revision IS NULL OR reconcile_event_revision>0);

ALTER TABLE routines ADD COLUMN contract_version INTEGER NOT NULL DEFAULT 1 CHECK(contract_version IN (1,2));

ALTER TABLE campaign_budgets ADD COLUMN unknown_tools INTEGER NOT NULL DEFAULT 0 CHECK(unknown_tools>=0);
ALTER TABLE campaign_budgets ADD COLUMN unknown_attempts INTEGER NOT NULL DEFAULT 0 CHECK(unknown_attempts>=0);
ALTER TABLE campaign_budgets ADD COLUMN max_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_dispatches>=0);
ALTER TABLE campaign_budgets ADD COLUMN max_ext_wall_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_wall_ms>=0);
ALTER TABLE campaign_budgets ADD COLUMN ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(ext_dispatches>=0);
ALTER TABLE campaign_budgets ADD COLUMN ext_wall_ms INTEGER NOT NULL DEFAULT 0 CHECK(ext_wall_ms>=0);
ALTER TABLE campaign_budgets ADD COLUMN unknown_ext_ms INTEGER NOT NULL DEFAULT 0 CHECK(unknown_ext_ms>=0);
ALTER TABLE campaign_budgets ADD COLUMN unknown_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(unknown_ext_dispatches>=0);

ALTER TABLE routine_usage ADD COLUMN unknown_tools INTEGER NOT NULL DEFAULT 0 CHECK(unknown_tools>=0);

ALTER TABLE bot_dispatch_reservations ADD COLUMN usage_known INTEGER NOT NULL DEFAULT 1 CHECK(usage_known IN (0,1));
ALTER TABLE bot_dispatch_reservations ADD COLUMN effect_confirmed INTEGER NOT NULL DEFAULT 1 CHECK(effect_confirmed IN (0,1));
ALTER TABLE bot_dispatch_reservations ADD COLUMN reconciled_from_result_id TEXT;

ALTER TABLE bot_dispatch_reservations ADD COLUMN provisional_ms INTEGER NOT NULL DEFAULT 0 CHECK(provisional_ms>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN overrun_ms INTEGER NOT NULL DEFAULT 0 CHECK(overrun_ms>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN unknown_attempts INTEGER NOT NULL DEFAULT 0 CHECK(unknown_attempts>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN max_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_dispatches>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN max_ext_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_ms>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(ext_dispatches>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN unknown_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(unknown_ext_dispatches>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN ext_wall_ms INTEGER NOT NULL DEFAULT 0 CHECK(ext_wall_ms>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN unknown_ext_ms INTEGER NOT NULL DEFAULT 0 CHECK(unknown_ext_ms>=0);

ALTER TABLE dispatch_tickets ADD COLUMN contract_rev INTEGER NOT NULL DEFAULT 0 CHECK(contract_rev>=0);
ALTER TABLE dispatch_tickets ADD COLUMN effect_unconfirmed INTEGER NOT NULL DEFAULT 0 CHECK(effect_unconfirmed IN (0,1));

CREATE INDEX idx_work_order_envelope ON bot_work_orders(envelope_id) WHERE envelope_id IS NOT NULL;
CREATE INDEX idx_work_order_unit ON bot_work_orders(goal_id,work_unit_id) WHERE work_unit_id<>'';
CREATE INDEX idx_target_omp_hold ON dispatch_tickets(workspace_id) WHERE harness='omp' AND effect_unconfirmed=1;

UPDATE bot_dispatch_reservations SET usage_known=0,effect_confirmed=0,unknown_attempts=1-attempts WHERE state='frozen';
UPDATE campaign_budgets SET unknown_attempts=coalesce((SELECT sum(r.unknown_attempts)
 FROM bot_dispatch_reservations r JOIN bot_dispatches d USING(dispatch_id)
 WHERE d.goal_id=campaign_budgets.goal_id AND r.state='frozen'),0), unknown_tools=coalesce((SELECT sum(r.unknown_tools)
 FROM bot_dispatch_reservations r JOIN bot_dispatches d USING(dispatch_id)
 WHERE d.goal_id=campaign_budgets.goal_id AND r.state='frozen'),0);
-- Quarantine first. Release only from verified local Target evidence, not from Home availability.
ALTER TABLE dispatch_tickets ADD COLUMN effect_resolution TEXT CHECK(effect_resolution IS NULL OR
 (json_valid(effect_resolution) AND json_type(effect_resolution)='object' AND length(CAST(effect_resolution AS BLOB))<=2048));
ALTER TABLE dispatch_tickets ADD COLUMN executor_unconfirmed INTEGER NOT NULL DEFAULT 0
 CHECK(executor_unconfirmed IN (0,1) AND (executor_unconfirmed=0 OR (session_id IS NOT NULL AND effect_unconfirmed=1)));
UPDATE dispatch_tickets SET executor_unconfirmed=1,effect_unconfirmed=1 WHERE session_id IS NOT NULL;
CREATE TRIGGER target_hold_init AFTER INSERT ON dispatch_tickets WHEN NEW.session_id IS NOT NULL BEGIN
 UPDATE dispatch_tickets SET executor_unconfirmed=1,effect_unconfirmed=1
  WHERE home=NEW.home AND dispatch_id=NEW.dispatch_id;
END;
CREATE TRIGGER target_hold_admit BEFORE INSERT ON dispatch_tickets
WHEN NEW.state='preparing' AND EXISTS(SELECT 1 FROM dispatch_tickets t WHERE t.workspace_id=NEW.workspace_id
 AND ((t.harness='omp' AND (t.effect_unconfirmed=1 OR t.state IN ('preparing','running')))
 OR (NEW.harness='omp' AND (t.executor_unconfirmed=1 OR t.state IN ('preparing','running'))))) BEGIN
 SELECT RAISE(ABORT,'shared workspace busy');
END;
CREATE TRIGGER target_hold_issue BEFORE INSERT ON dispatch_effects
WHEN NEW.stage='issuing' AND NEW.effect IN ('acp_launch','acp_session','acp_prompt') BEGIN
 SELECT CASE WHEN NOT EXISTS(SELECT 1 FROM dispatch_tickets t WHERE t.home=NEW.home AND t.dispatch_id=NEW.dispatch_id
  AND t.harness='omp' AND t.state IN ('preparing','running') AND NOT EXISTS(
   SELECT 1 FROM dispatch_tickets s WHERE s.workspace_id=t.workspace_id AND (s.home<>t.home OR s.dispatch_id<>t.dispatch_id)
    AND ((s.harness='omp' AND s.effect_unconfirmed=1) OR s.executor_unconfirmed=1 OR s.state IN ('preparing','running')))) THEN RAISE(ABORT,'shared workspace not exclusive') END;
 UPDATE dispatch_tickets SET effect_unconfirmed=1 WHERE home=NEW.home AND dispatch_id=NEW.dispatch_id;
END;

DROP VIEW routine_campaign_usage;
CREATE VIEW routine_campaign_usage AS
 SELECT grant_id,episode_id,window_ms,attempt_id,NULL AS dispatch_id,attempts,
  requests+unknown_requests AS requests, tools+unknown_tools AS tools, active_ms+unknown_ms AS active_ms,
  0 AS ext_dispatches, 0 AS ext_wall_ms FROM routine_usage
 UNION ALL
 SELECT grant_id,episode_id,window_ms,NULL,dispatch_id,
  CASE WHEN state IN ('conditional','held') THEN 1 ELSE attempts+unknown_attempts END,
  CASE WHEN state IN ('conditional','held') THEN max_requests ELSE requests+unknown_requests END,
  CASE WHEN state IN ('conditional','held') THEN max_tools ELSE tools+unknown_tools END,
  CASE WHEN state IN ('conditional','held') THEN max_ms ELSE active_ms+unknown_ms END,
  CASE WHEN state IN ('conditional','held') THEN max_ext_dispatches ELSE ext_dispatches+unknown_ext_dispatches END,
  CASE WHEN state IN ('conditional','held') THEN max_ext_ms ELSE ext_wall_ms+unknown_ext_ms END
 FROM bot_dispatch_reservations WHERE grant_id IS NOT NULL AND state<>'released';

DROP TRIGGER notification_goal;
CREATE TRIGGER notification_goal AFTER UPDATE OF state,reason ON goals WHEN OLD.state<>NEW.state OR OLD.reason<>NEW.reason OR NEW.reason='session_fenced' BEGIN
 UPDATE notification_deliveries SET state='suppressed',reason='goal_changed',revision=revision+1,due_ms=NULL
 WHERE event_id IN (SELECT event_id FROM notification_events WHERE goal_id=NEW.goal_id AND
  ((source_kind='goal' AND (event_type<>'goal.reconciliation_required' OR NEW.reconcile_event_revision IS NULL
    OR source_revision<>NEW.reconcile_event_revision)) OR (source_kind='card' AND NEW.state='cancelled')
    OR NEW.desired='cancelled' OR NEW.reason='session_fenced'))
 AND state IN ('queued','retry_wait','delivery_unknown');
 INSERT OR IGNORE INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,binding_id,session_id,goal_id)
 SELECT 'goal',NEW.goal_id,NEW.revision,
 CASE WHEN NEW.reason='stall_no_progress' THEN 'goal.stalled'
      WHEN NEW.reason IN ('effect_outcome_unknown','budget_unknown','effect_unconfirmed','merge_partial') THEN 'goal.reconciliation_required'
      ELSE 'goal.'||NEW.state END,
 NEW.bot_id,NEW.authority_revision,NEW.binding_id,NEW.control_session_id,NEW.goal_id
 WHERE NEW.state IN ('completed','blocked','budget_exhausted')
 AND (NEW.acceptance_version=1 OR NEW.reason NOT IN ('effect_outcome_unknown','budget_unknown','effect_unconfirmed','merge_partial'))
 AND NEW.reason<>'session_fenced' AND NEW.objective<>'';
END;

CREATE TRIGGER notification_reconcile AFTER UPDATE OF reconcile_event_revision ON goals
WHEN OLD.reconcile_event_revision IS NOT NEW.reconcile_event_revision BEGIN
 UPDATE notification_deliveries SET state='suppressed',reason='reconciliation_closed',revision=revision+1,due_ms=NULL
 WHERE state IN ('queued','retry_wait','delivery_unknown') AND event_id IN
  (SELECT event_id FROM notification_events WHERE source_kind='goal' AND source_id=NEW.goal_id
   AND event_type='goal.reconciliation_required' AND source_revision=OLD.reconcile_event_revision);
 INSERT OR IGNORE INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,binding_id,session_id,goal_id)
 SELECT 'goal',NEW.goal_id,NEW.reconcile_event_revision,'goal.reconciliation_required',NEW.bot_id,
  NEW.authority_revision,NEW.binding_id,NEW.control_session_id,NEW.goal_id
 WHERE NEW.reconcile_event_revision IS NOT NULL AND NEW.desired<>'cancelled'
  AND NEW.reason<>'session_fenced' AND NEW.objective<>'';
END;

CREATE TRIGGER delegation_envelope_stop AFTER UPDATE OF state ON bot_delegation_envelopes
WHEN NEW.state IN ('revoked','expired') AND OLD.state IN ('draft','active') BEGIN
 UPDATE bot_dispatch_merges SET state='cancelled',reason='envelope_revoked',fence=fence+1,settled_ms=CAST(unixepoch('subsec')*1000 AS INTEGER)
  WHERE state IN ('staged','queued','verifying') AND (envelope_id=NEW.envelope_id OR dispatch_id IN
   (SELECT d.dispatch_id FROM bot_dispatches d JOIN bot_work_orders o USING(order_id) WHERE o.envelope_id=NEW.envelope_id));
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1
  WHERE state='active' AND order_id IN (SELECT order_id FROM bot_work_orders WHERE envelope_id=NEW.envelope_id);
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT d.dispatch_id FROM bot_dispatches d JOIN bot_work_orders o USING(order_id) WHERE o.envelope_id=NEW.envelope_id AND d.state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='envelope_revoked',control_revision=control_revision+1
  WHERE state IN ('staged','queued','admitting','running','reconciling') AND order_id IN
   (SELECT order_id FROM bot_work_orders WHERE envelope_id=NEW.envelope_id);
 INSERT OR IGNORE INTO bot_dispatch_outbox(dispatch_id,kind)
  SELECT d.dispatch_id,'cancel' FROM bot_dispatches d JOIN bot_work_orders o USING(order_id)
   WHERE o.envelope_id=NEW.envelope_id AND d.state='cancelling';
 UPDATE goals SET state='ready',due_ms=CAST(unixepoch('subsec')*1000 AS INTEGER),reason='reduce_pending',revision=revision+1
  WHERE OLD.state='active' AND goal_id=NEW.goal_id AND state='paused' AND desired='active' AND reason IN ('waiting_dispatch','waiting_publish','waiting_reconcile')
   AND NOT EXISTS(SELECT 1 FROM bot_dispatches d JOIN bot_execution_grants a USING(grant_id)
    WHERE d.goal_id=NEW.goal_id AND a.state='active' AND d.state IN ('staged','queued','admitting','running','reconciling'))
   AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE goal_id=NEW.goal_id AND settled_ms IS NULL);
END;

CREATE TRIGGER envelope_private_stop AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_delegation_envelopes SET state='revoked',reason='session_fenced',spec='{}',revision=revision+1
  WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
END;

CREATE TRIGGER envelope_goal_stop AFTER UPDATE OF state,desired ON goals
WHEN NEW.desired='cancelled' OR NEW.state IN ('cancelled','failed','completed') BEGIN
 UPDATE bot_delegation_envelopes SET state='revoked',reason='goal_stopped',revision=revision+1
  WHERE goal_id=NEW.goal_id AND state IN ('draft','active');
END;
CREATE TRIGGER envelope_authority_stop AFTER UPDATE ON bot_authority
WHEN NEW.revoked OR NEW.revision<>OLD.revision OR NEW.generation<>OLD.generation OR NEW.client_id<>OLD.client_id BEGIN
 UPDATE bot_delegation_envelopes SET state='revoked',reason='authority_revoked',revision=revision+1
  WHERE bot_id=NEW.bot_id AND state IN ('draft','active');
END;
CREATE TRIGGER envelope_binding_stop AFTER UPDATE ON bot_workspace_bindings
WHEN NEW.state<>'active' OR NEW.db_incarnation<>OLD.db_incarnation OR NEW.scope_generation<>OLD.scope_generation BEGIN
 UPDATE bot_delegation_envelopes SET state='revoked',reason='binding_changed',revision=revision+1
  WHERE binding_id=NEW.binding_id AND state IN ('draft','active');
END;
```

**DOWN**

```sql
CREATE TEMP TABLE keep_53(ok INTEGER CHECK(ok=1));
INSERT INTO keep_53 SELECT
 NOT EXISTS(SELECT 1 FROM bot_delegation_envelopes)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=23)
 AND NOT EXISTS(SELECT 1 FROM bot_work_orders WHERE envelope_id IS NOT NULL OR work_unit_id<>'' OR contract_rev<>0)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE envelope_id IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM routines WHERE contract_version<>1)
 AND NOT EXISTS(SELECT 1 FROM campaign_budgets WHERE unknown_tools<>0 OR unknown_attempts<>0 OR max_ext_dispatches<>0 OR max_ext_wall_ms<>0 OR ext_dispatches<>0 OR ext_wall_ms<>0 OR unknown_ext_ms<>0 OR unknown_ext_dispatches<>0)
 AND NOT EXISTS(SELECT 1 FROM routine_usage WHERE unknown_tools<>0)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_reservations WHERE state='frozen' OR usage_known<>1 OR effect_confirmed<>1 OR reconciled_from_result_id IS NOT NULL
  OR provisional_ms<>0 OR overrun_ms<>0 OR unknown_attempts<>0 OR max_ext_dispatches<>0 OR max_ext_ms<>0
  OR ext_dispatches<>0 OR unknown_ext_dispatches<>0 OR ext_wall_ms<>0 OR unknown_ext_ms<>0)
 AND NOT EXISTS(SELECT 1 FROM goals WHERE reconcile_event_revision IS NOT NULL OR reason='waiting_reconcile')
 AND NOT EXISTS(SELECT 1 FROM dispatch_tickets WHERE contract_rev<>0 OR executor_unconfirmed<>0 OR effect_unconfirmed<>0 OR effect_resolution IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM host_command_receipts WHERE method IN ('hub.respawnDriftedTask','worktrees.resolveDispatchHold'));
DROP TABLE keep_53;

DROP TRIGGER envelope_binding_stop;
DROP TRIGGER envelope_authority_stop;
DROP TRIGGER envelope_goal_stop;
DROP TRIGGER envelope_private_stop;
DROP TRIGGER delegation_envelope_stop;

DROP TRIGGER notification_reconcile;
DROP TRIGGER notification_goal;
CREATE TRIGGER notification_goal AFTER UPDATE OF state,reason ON goals WHEN OLD.state<>NEW.state OR NEW.reason='session_fenced' BEGIN
 UPDATE notification_deliveries SET state='suppressed',reason='goal_changed',revision=revision+1,due_ms=NULL
 WHERE event_id IN (SELECT event_id FROM notification_events WHERE goal_id=NEW.goal_id AND
  (source_kind='goal' OR (source_kind='card' AND NEW.state='cancelled') OR NEW.reason='session_fenced'))
 AND state IN ('queued','retry_wait','delivery_unknown');
 INSERT INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,binding_id,session_id,goal_id)
 SELECT 'goal',NEW.goal_id,NEW.revision,
 CASE WHEN NEW.reason='stall_no_progress' THEN 'goal.stalled' WHEN NEW.reason IN ('effect_outcome_unknown','budget_unknown') THEN 'goal.reconciliation_required' ELSE 'goal.'||NEW.state END,
 NEW.bot_id,NEW.authority_revision,NEW.binding_id,NEW.control_session_id,NEW.goal_id
 WHERE NEW.state IN ('completed','blocked','budget_exhausted') AND NEW.reason<>'session_fenced' AND NEW.objective<>'';
END;

DROP VIEW routine_campaign_usage;
CREATE VIEW routine_campaign_usage AS
 SELECT grant_id,episode_id,window_ms,attempts,requests,tools,active_ms FROM routine_usage
 UNION ALL SELECT grant_id,episode_id,window_ms,attempts,requests,tools,active_ms FROM bot_dispatch_reservations WHERE grant_id IS NOT NULL;

DROP TRIGGER target_hold_issue;
DROP TRIGGER target_hold_admit;
DROP TRIGGER target_hold_init;
DROP TRIGGER merge_envelope_immutable;
DROP TRIGGER merge_envelope_binding;
DROP INDEX idx_target_omp_hold;
DROP INDEX idx_work_order_unit;
DROP INDEX idx_work_order_envelope;

ALTER TABLE goals DROP COLUMN reconcile_event_revision;
ALTER TABLE dispatch_tickets DROP COLUMN executor_unconfirmed;
ALTER TABLE dispatch_tickets DROP COLUMN effect_resolution;
ALTER TABLE dispatch_tickets DROP COLUMN effect_unconfirmed;
ALTER TABLE dispatch_tickets DROP COLUMN contract_rev;
ALTER TABLE bot_dispatch_reservations DROP COLUMN unknown_ext_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN ext_wall_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN unknown_ext_dispatches;
ALTER TABLE bot_dispatch_reservations DROP COLUMN ext_dispatches;
ALTER TABLE bot_dispatch_reservations DROP COLUMN max_ext_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN max_ext_dispatches;
ALTER TABLE bot_dispatch_reservations DROP COLUMN unknown_attempts;
ALTER TABLE bot_dispatch_reservations DROP COLUMN overrun_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN provisional_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN reconciled_from_result_id;
ALTER TABLE bot_dispatch_reservations DROP COLUMN effect_confirmed;
ALTER TABLE bot_dispatch_reservations DROP COLUMN usage_known;
ALTER TABLE routine_usage DROP COLUMN unknown_tools;
ALTER TABLE campaign_budgets DROP COLUMN unknown_ext_dispatches;
ALTER TABLE campaign_budgets DROP COLUMN unknown_ext_ms;
ALTER TABLE campaign_budgets DROP COLUMN ext_wall_ms;
ALTER TABLE campaign_budgets DROP COLUMN ext_dispatches;
ALTER TABLE campaign_budgets DROP COLUMN max_ext_wall_ms;
ALTER TABLE campaign_budgets DROP COLUMN max_ext_dispatches;
ALTER TABLE campaign_budgets DROP COLUMN unknown_attempts;
ALTER TABLE campaign_budgets DROP COLUMN unknown_tools;
ALTER TABLE routines DROP COLUMN contract_version;
ALTER TABLE bot_dispatch_merges DROP COLUMN envelope_id;
ALTER TABLE bot_work_orders DROP COLUMN contract_rev;
ALTER TABLE bot_work_orders DROP COLUMN work_unit_id;
ALTER TABLE bot_work_orders DROP COLUMN envelope_id;

DROP TABLE bot_delegation_envelopes;
CREATE TRIGGER merge_manual_required BEFORE INSERT ON bot_dispatch_merges
WHEN NEW.manual_approval_id IS NULL BEGIN
 SELECT RAISE(ABORT,'manual publication approval required');
END;
```

#### Slice D · `0054_dispatch_batches`

`0046` 单槽未读 `ready` 回执迁为连续前缀；B/C 结束发布须已在原事务完成单槽归约，未结发布随其终结分配序号。更换索引、领取、结果注入、撤销和水位必须同片。

**UP**

```sql
ALTER TABLE goals ADD COLUMN authority_epoch INTEGER NOT NULL DEFAULT 1 CHECK(authority_epoch>0);

ALTER TABLE goal_episodes ADD COLUMN result_seq INTEGER NOT NULL DEFAULT 0 CHECK(result_seq>=0);
ALTER TABLE goal_episodes ADD COLUMN consumed_seq INTEGER NOT NULL DEFAULT 0 CHECK(consumed_seq>=0);

ALTER TABLE goal_attempts ADD COLUMN observed_seq INTEGER NOT NULL DEFAULT 0 CHECK(observed_seq>=0);
ALTER TABLE goal_attempts ADD COLUMN delivered_seq INTEGER NOT NULL DEFAULT 0 CHECK(delivered_seq>=0);

ALTER TABLE bot_dispatches ADD COLUMN batch_id TEXT NOT NULL DEFAULT '';
ALTER TABLE bot_dispatches ADD COLUMN batch_size INTEGER NOT NULL DEFAULT 1 CHECK(batch_size BETWEEN 1 AND 8);
ALTER TABLE bot_dispatches ADD COLUMN slot_no INTEGER NOT NULL DEFAULT 1 CHECK(slot_no BETWEEN 1 AND 8);
ALTER TABLE bot_dispatches ADD COLUMN result_seq INTEGER CHECK(result_seq>0);

ALTER TABLE bot_dispatch_merges ADD COLUMN result_seq INTEGER CHECK(result_seq>0);
ALTER TABLE bot_dispatch_merges ADD COLUMN ordinal INTEGER NOT NULL DEFAULT 1 CHECK(ordinal BETWEEN 1 AND 8);

ALTER TABLE bot_dispatch_waits ADD COLUMN authority_epoch INTEGER NOT NULL DEFAULT 1 CHECK(authority_epoch>0);

DROP INDEX idx_dispatch_live;
DROP INDEX idx_dispatch_worker;
CREATE UNIQUE INDEX idx_dispatch_goal_slot ON bot_dispatches(goal_id,slot_no)
 WHERE state NOT IN ('cancelled','blocked','failed','succeeded');
CREATE INDEX idx_dispatch_owner ON bot_dispatches(owner) WHERE owner<>'';
CREATE UNIQUE INDEX idx_dispatch_batch ON bot_dispatches(goal_id,batch_id,slot_no) WHERE batch_id<>'';
CREATE UNIQUE INDEX idx_dispatch_notice ON bot_dispatches(episode_id,result_seq) WHERE result_seq IS NOT NULL;
CREATE UNIQUE INDEX idx_merge_notice ON bot_dispatch_merges(episode_id,result_seq) WHERE result_seq IS NOT NULL;

-- Import unseen 0046 notices only. A live v50 Home has at most one live dispatch per Goal.
WITH pending AS (SELECT d.dispatch_id,row_number() OVER (PARTITION BY d.episode_id ORDER BY d.created_ms,d.dispatch_id) n
 FROM bot_dispatches d JOIN bot_dispatch_waits w USING(dispatch_id) WHERE w.state='ready')
UPDATE bot_dispatches SET result_seq=(SELECT n FROM pending WHERE pending.dispatch_id=bot_dispatches.dispatch_id)
 WHERE dispatch_id IN (SELECT dispatch_id FROM pending);
UPDATE goal_episodes SET result_seq=coalesce((SELECT max(d.result_seq) FROM bot_dispatches d WHERE d.episode_id=goal_episodes.episode_id),0);
CREATE TRIGGER dispatch_notice AFTER UPDATE OF state ON bot_dispatches
WHEN OLD.result_seq IS NULL AND OLD.state NOT IN ('cancelled','blocked','failed','succeeded')
 AND NEW.state IN ('cancelled','blocked','failed','succeeded') BEGIN
 UPDATE goal_episodes SET result_seq=result_seq+1 WHERE episode_id=NEW.episode_id;
 UPDATE bot_dispatches SET result_seq=(SELECT result_seq FROM goal_episodes WHERE episode_id=NEW.episode_id)
  WHERE dispatch_id=NEW.dispatch_id;
END;
CREATE TRIGGER merge_notice AFTER UPDATE OF state ON bot_dispatch_merges
WHEN OLD.settled_ms IS NULL AND NEW.settled_ms IS NOT NULL AND OLD.result_seq IS NULL BEGIN
 UPDATE goal_episodes SET result_seq=result_seq+1 WHERE episode_id=NEW.episode_id;
 UPDATE bot_dispatch_merges SET result_seq=(SELECT result_seq FROM goal_episodes WHERE episode_id=NEW.episode_id)
  WHERE merge_id=NEW.merge_id;
END;
CREATE TRIGGER batch_aborted AFTER UPDATE OF state ON bot_dispatches
WHEN OLD.batch_id<>'' AND OLD.state='staged' AND NEW.state='cancelled' BEGIN
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE goal_id=OLD.goal_id AND batch_id=OLD.batch_id);
 UPDATE bot_dispatches SET state='cancelled',reason='batch_aborted',control_revision=control_revision+1
  WHERE goal_id=OLD.goal_id AND batch_id=OLD.batch_id AND state='staged';
END;
CREATE TRIGGER dispatch_epoch_stop AFTER UPDATE OF desired,state ON goals
WHEN OLD.desired='active' AND (NEW.desired<>'active' OR (NEW.state IN ('blocked','cancelled','failed','completed','budget_exhausted')
 AND OLD.state NOT IN ('blocked','cancelled','failed','completed','budget_exhausted'))) BEGIN
 UPDATE goals SET authority_epoch=authority_epoch+1 WHERE goal_id=NEW.goal_id;
END;

DROP TRIGGER dispatch_goal_stop;
CREATE TRIGGER dispatch_goal_stop AFTER UPDATE OF state,desired ON goals
WHEN NEW.desired<>'active' OR NEW.state IN ('blocked','cancelled','failed','completed','budget_exhausted') BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE goal_id=NEW.goal_id);
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE goal_id=NEW.goal_id AND state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='goal_stopped',control_revision=control_revision+1
  WHERE goal_id=NEW.goal_id AND state IN ('staged','queued','admitting','running','reconciling');
 INSERT OR IGNORE INTO bot_dispatch_outbox(dispatch_id,kind)
  SELECT dispatch_id,'cancel' FROM bot_dispatches WHERE goal_id=NEW.goal_id AND state='cancelling';
END;

DROP TRIGGER dispatch_authority_stop;
CREATE TRIGGER dispatch_authority_stop AFTER UPDATE ON bot_authority
WHEN NEW.revoked OR NEW.revision<>OLD.revision OR NEW.generation<>OLD.generation OR NEW.client_id<>OLD.client_id BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active';
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='authority_revoked',control_revision=control_revision+1
  WHERE state IN ('staged','queued','admitting','running','reconciling');
 INSERT OR IGNORE INTO bot_dispatch_outbox(dispatch_id,kind)
  SELECT dispatch_id,'cancel' FROM bot_dispatches WHERE state='cancelling';
END;

DROP TRIGGER dispatch_binding_stop;
CREATE TRIGGER dispatch_binding_stop AFTER UPDATE ON bot_workspace_bindings
WHEN NEW.state<>'active' OR NEW.db_incarnation<>OLD.db_incarnation OR NEW.scope_generation<>OLD.scope_generation BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE binding_id=NEW.binding_id);
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT d.dispatch_id FROM bot_dispatches d JOIN bot_work_orders o USING(order_id) WHERE o.binding_id=NEW.binding_id AND d.state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='binding_changed',control_revision=control_revision+1
  WHERE state IN ('staged','queued','admitting','running','reconciling') AND order_id IN
   (SELECT order_id FROM bot_work_orders WHERE binding_id=NEW.binding_id);
 INSERT OR IGNORE INTO bot_dispatch_outbox(dispatch_id,kind)
  SELECT d.dispatch_id,'cancel' FROM bot_dispatches d JOIN bot_work_orders o USING(order_id)
   WHERE o.binding_id=NEW.binding_id AND d.state='cancelling';
END;

ALTER TABLE dispatch_tickets ADD COLUMN write_paths TEXT CHECK(write_paths IS NULL OR (json_valid(write_paths) AND json_type(write_paths)='array'));
CREATE TRIGGER target_paths_private AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE dispatch_tickets SET write_paths=NULL WHERE session_id=NEW.scope_ref;
END;
CREATE TRIGGER target_paths_clear AFTER UPDATE OF state ON dispatch_tickets WHEN NEW.state IN ('cancelled','settled') BEGIN
 UPDATE dispatch_tickets SET write_paths=NULL WHERE home=NEW.home AND dispatch_id=NEW.dispatch_id;
END;
```

**DOWN**

```sql
CREATE TEMP TABLE keep_54(ok INTEGER CHECK(ok=1));
INSERT INTO keep_54 SELECT
 NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=24)
 AND NOT EXISTS(SELECT 1 FROM dispatch_tickets WHERE write_paths IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM goals WHERE authority_epoch<>1)
 AND NOT EXISTS(SELECT 1 FROM goal_episodes WHERE result_seq<>0 OR consumed_seq<>0)
 AND NOT EXISTS(SELECT 1 FROM goal_attempts WHERE observed_seq<>0 OR delivered_seq<>0)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatches WHERE batch_id<>'' OR batch_size<>1 OR slot_no<>1 OR result_seq IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE result_seq IS NOT NULL OR ordinal<>1)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_waits WHERE authority_epoch<>1)
 AND NOT EXISTS(SELECT 1 FROM (SELECT count(*) n FROM bot_dispatches WHERE owner<>'') WHERE n>1);
DROP TABLE keep_54;

DROP TRIGGER target_paths_clear;
DROP TRIGGER target_paths_private;
ALTER TABLE dispatch_tickets DROP COLUMN write_paths;

DROP TRIGGER dispatch_epoch_stop;
DROP TRIGGER batch_aborted;
DROP TRIGGER merge_notice;
DROP TRIGGER dispatch_notice;

DROP TRIGGER dispatch_goal_stop;
CREATE TRIGGER dispatch_goal_stop AFTER UPDATE OF state,desired ON goals
WHEN NEW.desired<>'active' OR NEW.state IN ('blocked','cancelled','failed','completed','budget_exhausted') BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE goal_id=NEW.goal_id);
END;

DROP TRIGGER dispatch_authority_stop;
CREATE TRIGGER dispatch_authority_stop AFTER UPDATE ON bot_authority
WHEN NEW.revoked OR NEW.revision<>OLD.revision OR NEW.generation<>OLD.generation OR NEW.client_id<>OLD.client_id BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active';
END;

DROP TRIGGER dispatch_binding_stop;
CREATE TRIGGER dispatch_binding_stop AFTER UPDATE ON bot_workspace_bindings
WHEN NEW.state<>'active' OR NEW.db_incarnation<>OLD.db_incarnation OR NEW.scope_generation<>OLD.scope_generation BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE binding_id=NEW.binding_id);
END;

DROP INDEX idx_merge_notice;
DROP INDEX idx_dispatch_notice;
DROP INDEX idx_dispatch_batch;
DROP INDEX idx_dispatch_owner;
DROP INDEX idx_dispatch_goal_slot;

ALTER TABLE bot_dispatch_waits DROP COLUMN authority_epoch;
ALTER TABLE bot_dispatch_merges DROP COLUMN ordinal;
ALTER TABLE bot_dispatch_merges DROP COLUMN result_seq;
ALTER TABLE bot_dispatches DROP COLUMN result_seq;
ALTER TABLE bot_dispatches DROP COLUMN slot_no;
ALTER TABLE bot_dispatches DROP COLUMN batch_size;
ALTER TABLE bot_dispatches DROP COLUMN batch_id;
ALTER TABLE goal_attempts DROP COLUMN delivered_seq;
ALTER TABLE goal_attempts DROP COLUMN observed_seq;
ALTER TABLE goal_episodes DROP COLUMN consumed_seq;
ALTER TABLE goal_episodes DROP COLUMN result_seq;
ALTER TABLE goals DROP COLUMN authority_epoch;

CREATE UNIQUE INDEX idx_dispatch_live ON bot_dispatches(goal_id) WHERE state NOT IN ('cancelled','blocked','failed','succeeded');
CREATE UNIQUE INDEX idx_dispatch_worker ON bot_dispatches((1)) WHERE owner<>'';
```

#### Slice E · `0055_roster_and_review`

Seat 不复制额度事实；盲审水位与认知掩码不改变 V1 默认。`0004.artifacts` 原 CHECK 只允许 `log/diff`。同一事务重建原表以容纳 `vision_caption`，不新增永久产物表。预检暂存空间，逐行原样搬运已有内容；禁止直接改 `sqlite_schema`。新增类型需同步所有产物读取、导出、保留、撤回与访问控制。

**UP**

```sql
CREATE TABLE bot_roster_seats (
 seat_id TEXT PRIMARY KEY,
 bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id),
 authority_revision INTEGER NOT NULL CHECK(authority_revision>0),
 binding_id TEXT NOT NULL REFERENCES bot_workspace_bindings(binding_id),
 origin_session_id TEXT NOT NULL DEFAULT '',
 display_name TEXT NOT NULL CHECK(length(CAST(display_name AS BLOB))<=160),
 profile_id TEXT NOT NULL,
 paths_json TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(paths_json) AND json_type(paths_json)='array'),
 state TEXT NOT NULL DEFAULT 'active' CHECK(state IN ('active','paused','archived')),
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
 max_requests INTEGER NOT NULL DEFAULT 0 CHECK(max_requests>=0),
 max_tools INTEGER NOT NULL DEFAULT 0 CHECK(max_tools>=0),
 max_active_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_active_ms>=0),
 max_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_dispatches>=0),
 max_ext_wall_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_wall_ms>=0),
 created_ms INTEGER NOT NULL,
 updated_ms INTEGER NOT NULL
) STRICT;
CREATE INDEX idx_roster_seat_bot ON bot_roster_seats(bot_id,state);
CREATE INDEX idx_roster_seat_binding ON bot_roster_seats(binding_id,state);

ALTER TABLE bot_dispatches ADD COLUMN seat_id TEXT REFERENCES bot_roster_seats(seat_id);

ALTER TABLE dispatch_tickets ADD COLUMN cognition_mode TEXT NOT NULL DEFAULT 'disabled' CHECK(cognition_mode IN ('disabled','read_only','read_propose'));

ALTER TABLE session_messages ADD COLUMN tool_image_digests TEXT CHECK(tool_image_digests IS NULL OR
 (role='tool' AND json_valid(tool_image_digests) AND json_type(tool_image_digests)='array'
 AND json_array_length(tool_image_digests) BETWEEN 1 AND 4 AND length(CAST(tool_image_digests AS BLOB))<=269));
ALTER TABLE sessions ADD COLUMN first_review_verdict_seq INTEGER CHECK(first_review_verdict_seq IS NULL OR first_review_verdict_seq>=0);
ALTER TABLE worker_messages ADD COLUMN msg_kind TEXT NOT NULL DEFAULT 'direct' CHECK(msg_kind IN ('direct','fact_interface_frozen','fact_finding','fact_blocker'));
ALTER TABLE worker_messages ADD COLUMN anchor_path TEXT NOT NULL DEFAULT '';
ALTER TABLE worker_messages ADD COLUMN anchor_rev TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX idx_dispatch_seat_live ON bot_dispatches(seat_id) WHERE seat_id IS NOT NULL AND state NOT IN ('cancelled','blocked','failed','succeeded');

CREATE INDEX idx_worker_messages_facts ON worker_messages(session_id,recipient_id,msg_kind,seq);

CREATE TRIGGER delegation_seat_archive_guard BEFORE UPDATE OF state ON bot_roster_seats
WHEN NEW.state='archived' AND EXISTS(
 SELECT 1 FROM bot_dispatches WHERE seat_id=NEW.seat_id AND state NOT IN ('cancelled','blocked','failed','succeeded')
) BEGIN
 SELECT RAISE(ABORT,'roster seat has active dispatches');
END;

CREATE TRIGGER seat_authority_stop AFTER UPDATE ON bot_authority
WHEN NEW.revoked OR NEW.revision<>OLD.revision OR NEW.generation<>OLD.generation OR NEW.client_id<>OLD.client_id BEGIN
 UPDATE bot_roster_seats SET state='paused',revision=revision+1 WHERE bot_id=NEW.bot_id AND state='active';
END;
CREATE TRIGGER seat_binding_stop AFTER UPDATE ON bot_workspace_bindings
WHEN NEW.state<>'active' OR NEW.db_incarnation<>OLD.db_incarnation OR NEW.scope_generation<>OLD.scope_generation BEGIN
 UPDATE bot_roster_seats SET state='paused',revision=revision+1 WHERE binding_id=NEW.binding_id AND state='active';
END;
CREATE TRIGGER seat_private_stop AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_roster_seats SET display_name='',paths_json='[]',profile_id='',
  state=CASE WHEN state='active' THEN 'paused' ELSE state END,revision=revision+1
  WHERE origin_session_id=NEW.scope_ref OR (NEW.scope_kind='privacy' AND origin_session_id='' AND bot_id IN
   (SELECT bot_id FROM goals WHERE control_session_id=NEW.scope_ref UNION SELECT bot_id FROM bot_chats WHERE session_id=NEW.scope_ref));
 UPDATE worker_messages SET anchor_path='',anchor_rev='',body=CASE WHEN msg_kind='direct' THEN body ELSE '[withdrawn]' END
  WHERE session_id=NEW.scope_ref OR sender_id=NEW.scope_ref OR recipient_id=NEW.scope_ref;
END;

ALTER TABLE artifacts RENAME TO artifacts_migrating;
CREATE TABLE artifacts (
  session_id TEXT NOT NULL,
  hash TEXT NOT NULL CHECK (length(hash) = 71 AND substr(hash,1,7) = 'sha256:'),
  kind TEXT NOT NULL CHECK (kind IN ('log','diff','vision_caption')),
  size INTEGER NOT NULL CHECK (size >= 0),
  truncated INTEGER NOT NULL DEFAULT 0 CHECK (truncated IN (0,1)),
  created_at TEXT NOT NULL,
  data BLOB NOT NULL,
  CHECK (kind<>'vision_caption' OR (truncated=0 AND size=length(data) AND size BETWEEN 1 AND 16384)),
  PRIMARY KEY (session_id, hash),
  FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
) STRICT;
INSERT INTO artifacts(session_id,hash,kind,size,truncated,created_at,data)
 SELECT session_id,hash,kind,size,truncated,created_at,data FROM artifacts_migrating;
DROP TABLE artifacts_migrating;
```

**DOWN**

```sql
CREATE TEMP TABLE keep_55(ok INTEGER CHECK(ok=1));
INSERT INTO keep_55 SELECT
 NOT EXISTS(SELECT 1 FROM bot_roster_seats)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=25)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatches WHERE seat_id IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM dispatch_tickets WHERE cognition_mode<>'disabled')
 AND NOT EXISTS(SELECT 1 FROM sessions WHERE first_review_verdict_seq IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM worker_messages WHERE msg_kind<>'direct' OR anchor_path<>'' OR anchor_rev<>'')
 AND NOT EXISTS(SELECT 1 FROM artifacts WHERE kind='vision_caption')
 AND NOT EXISTS(SELECT 1 FROM session_messages WHERE tool_image_digests IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM request_envelopes WHERE purpose='vision')
 AND NOT EXISTS(SELECT 1 FROM request_envelopes r, json_each(r.refs_json) j
  WHERE j.value GLOB 'att:*' OR j.value GLOB 'caption:*')
 AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref LIKE 'attachment:%')
 AND NOT EXISTS(SELECT 1 FROM derived_origins WHERE source_kind='attachment');
DROP TABLE keep_55;

ALTER TABLE artifacts RENAME TO artifacts_migrating;
CREATE TABLE artifacts (
  session_id TEXT NOT NULL,
  hash TEXT NOT NULL CHECK (length(hash) = 71 AND substr(hash,1,7) = 'sha256:'),
  kind TEXT NOT NULL CHECK (kind IN ('log','diff')),
  size INTEGER NOT NULL CHECK (size >= 0),
  truncated INTEGER NOT NULL DEFAULT 0 CHECK (truncated IN (0,1)),
  created_at TEXT NOT NULL,
  data BLOB NOT NULL,
  PRIMARY KEY (session_id, hash),
  FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
) STRICT;
INSERT INTO artifacts(session_id,hash,kind,size,truncated,created_at,data)
 SELECT session_id,hash,kind,size,truncated,created_at,data FROM artifacts_migrating;
DROP TABLE artifacts_migrating;

DROP TRIGGER seat_private_stop;
DROP TRIGGER seat_binding_stop;
DROP TRIGGER seat_authority_stop;
DROP TRIGGER delegation_seat_archive_guard;

DROP INDEX idx_worker_messages_facts;
DROP INDEX idx_dispatch_seat_live;

ALTER TABLE worker_messages DROP COLUMN anchor_rev;
ALTER TABLE worker_messages DROP COLUMN anchor_path;
ALTER TABLE worker_messages DROP COLUMN msg_kind;
ALTER TABLE sessions DROP COLUMN first_review_verdict_seq;
ALTER TABLE session_messages DROP COLUMN tool_image_digests;
ALTER TABLE dispatch_tickets DROP COLUMN cognition_mode;
ALTER TABLE bot_dispatches DROP COLUMN seat_id;

DROP TABLE bot_roster_seats;
```

### 4.3 Host 按 minor 发布，V2 审批可复读

以下是必需能力的**并集**，不降低既有父级和运行时门禁。`Q` 为绑定与派活查询，`Detail` 允许复读批准内容，`Exec` 允许显式管理和执行；`Attached` 是启动执行或修改检出的附着命令前提。OMP 执行必再加 `External`。只读方法无业务回执；Home 命令一律按 §2.6，工作区命令一律写本地 `host_command_receipts`。

```text
Q        = CapBotInspect + CapBotBindingManage + CapDispatchInspect
Detail   = Q + CapBotInteract + CapBotMemoryRead + CapGoalInspect
Exec     = Detail + CapDispatchExecute + CapBotManage + CapGoalManage
           + CapGoalAuthorize + CapWorkspace + CapExecutionIntent
External = CapDispatchExternal + CapExternalHarness + CapDaemonDetach
Attached = CapWorkspace + CapDaemonDetach + CapReceiptsDurable + CapExecutionRead + CapExecutionIntent
Control  = Q + CapBotManage + CapGoalAuthorize + CapDispatchControl
Resolve  = Q + CapBotManage + CapGoalAuthorize + CapDispatchResolve
HoldRead = CapWorkspace + CapDaemonDetach + CapExecutionRead + CapWorktreesManage
HoldCAS  = HoldRead + CapReceiptsDurable + CapDispatchResolve
```

| 版本 | RPC（同组省略重复前缀） | 必需能力 | 请求 → 结果 |
|---|---|---|---|
| 1.21 A | `goal.createV2` | `CapGoalManage + CapGoalAuthorize` | `GoalCreateRequestV2 → GoalResult` |
| 1.21 A | `goal.getV2 / goal.budget.getV2` | `CapGoalInspect` | `GoalQuery → GoalViewV2 / GoalBudgetViewV2` |
| 1.21 A | `bot.dispatch.prepareOrderV2 / authorizeV2 / startV2 / revokeV2` | `Exec / Exec / Exec / Control` | `PrepareOrderRequestV2 / OrderCASV2 → OrderReceiptV2 / DispatchReceiptV2` |
| 1.21 A | `bot.dispatch.workOrderV2 / evidenceV2` | `Detail` | `OrderQueryV2 / DispatchQueryV2 → WorkOrderV2 / EvidenceV2` |
| 1.22 B | `goal.createDelivery` | `CapGoalManage + CapGoalAuthorize` | `GoalCreateRequestV2 → GoalResult` |
| 1.22 B | `bot.dispatch.merge / merges / cancelMerge / resolveMerge` | `Exec / Detail / Control / Resolve` | `DispatchMergeRequest / MergeQuery / MergeDecision / MergeResolution → DispatchMergeView / MergePage` |
| 1.22 B | `worktrees.verifyAndApply / worktrees.resolveApply` | `Attached + CapWorktreesManage + CapGitWrite` | `WorktreesVerifyApplyRequest / ApplyResolution → WorktreesVerifyApplyView` |
| 1.22 B | `worktrees.pendingApply` | `Attached + CapWorktreesManage + CapGitWrite` | `WorktreesPendingApplyRequest → WorktreesVerifyApplyView` |
| 1.23 C | `goal.budget.updateV2` | `CapGoalManage + CapGoalAuthorize` | `GoalBudgetUpdateRequestV2 → GoalResult` |
| 1.23 C | `bot.delegation.prepare / authorize / revoke / list` | `Exec / Exec / Control / Detail` | `PrepareEnvelopeRequest / EnvelopeCAS / EnvelopeQuery → EnvelopeResult / EnvelopePage` |
| 1.23 C | `worktrees.dispatchHolds / worktrees.resolveDispatchHold` | `HoldRead / HoldCAS` | `DispatchHoldQuery / DispatchHoldResolution → DispatchHoldPage / DispatchHoldReceipt` |
| 1.23 C | `hub.respawnDriftedTask` | `Attached + CapHubControl + CapWP8HubView + CapSessionsRead + CapSessionsWrite + CapExecutionStart` | `HubRespawnDriftedRequest → HubCommandOutcome` |
| 1.24 D | `bot.dispatch.startBatch` | `Exec` | `DispatchStartBatchRequest → DispatchBatchResult` |
| 1.25 E | `bot.roster.appoint / clone / update / archive / list` | `Exec / Exec / Exec / Exec / Detail` | `RosterSeatAppointRequest / SeatCAS / SeatQuery → SeatReceipt / SeatPage` |

`Control` 与 `Resolve` 继承 `hostapi/dispatch.go` 1.18 的主能力及 `DispatchRequired` 附加项。`bot.dispatch.revokeV2` 与 `bot.delegation.revoke` 只需 Control；`bot.dispatch.resolveMerge` 只需 Resolve 和已核实的事实。三者和 `cancelMerge` 都不能被通用命令中间件再加 `CapDispatchExecute`、`CapExecutionIntent`、外部执行权或正文读取权。`worktrees.resolveDispatchHold` 只对当前工作区 Owner 开放，不能套用原 Home `visibleDispatch` 的 issuer 校验，也不启用 Git 写入或外部执行。日志与响应均只含必要状态和摘要。既有 Authorization、调用者身份与绑定门禁仍然适用；对已撤掉的权限只允许范围内止损，不允许重派。

`workOrderV2` 按 `order_id` 返回同一次审批所见的完整版本、修订、摘要、路径、工具与限制、基线、`verifyMs`、`readOnlyDeps`、`ignoredDecisions`、检查定义标识和授权状态。先验权限和来源；撤回后不回放正文。`authorizeV2/startV2` 绑定 `expectedRevision,expectedDigest`；旧 `workOrder/authorize/start` 遇 V2 明确拒绝，不能把缺字段当同意。V2 只允许使用当前 minor 已公开的字段；能力扩展采用新 DTO/方法或预先定义的版本化载荷，旧客户端遇未知版本拒绝审批。`list` 走分页。`goal.getV2` 只投影无正文状态，复读敏感细节另需 `Detail`。工作区方法另验真实附着、当前人类或父会话、身份和范围；子会话不能代父级重派。每片各冻结 `v121Catalog`–`v125Catalog` 相应快照，旧协商版本看不到后续方法。

### 4.4 Desktop：三种姿态，同一权限边界

- 全局方法走 `desktop/internal/backend/muse.go` 的 `museOperations` 闭集、`muse-types.ts` 与 `app_agents_hub.go:MuseCall`。附着态 `VerifyAndApplySessionWorktree`、`ResolveWorktreeApply`、`DispatchHolds` 与 `ResolveDispatchHold` 归 `app_sessions.go`，`RespawnDriftedHubTask` 归 `app_agents_hub.go`，同步三份绑定基线。每片遵守 `DT-08`：`0 coreCalls`，无 Desktop 直连 SQLite、Git 或 Core 私有包。
- Personal / Company 在 `MuseView.tsx` 分列“已封候选”“已验证发布”“已应用到分支”。A 可重开复读；B 显示差异、原分支、目标 OID 和未决恢复入口。脏主检出不影响发布，应用前重新确认；`partial/outcome_unknown` 只给人工核对入口。C 起按 `GoalViewV2` 区分暂占、耗尽、等待批准与待核销；独立打开 Target 也能列出和核销孤儿隔离。Queen Bee 在 `AgentsPage.tsx` 只从本地读取漂移细节，父级重派。所有操作按协商版本和权限展示，覆盖 `1440 / 1180 / 820 / 560 px`、分页和错误态。

## 5. 否决方案与最小反例

1. **白名单不是交付证明。** 普通 pathspec 删除 `src/[id].ts`、`src/[user]/edit.ts` 会把同目录 `i.ts`、`d.ts`、`u/edit.ts` 也当目标。五项都在授权目录内，只有字面路径加精确见证能要求恰好两项删除。
2. **相同树不等于相同执行环境。** 仅 `read-tree -u` 时 `git rev-parse HEAD` 仍可读到旧提交；共享 ignored 哨兵可让第二个检查依赖第一个检查。先造 C，每项独享只读源码和空输出层，不改通用 `Satisfies`。
3. **快进不是跨文件事务。** 引用锁失败可留下旧 HEAD、新索引和新磁盘；另一个进程还能在同 OID 切分支。默认只发布非检出引用。应用有单独、不可提前清理的恢复证明。
4. **单一通过位与单一冻结位都不够。** 旧提交通过 A、新提交只通过 B 不代表任何提交同时通过 A+B。用量已知但清理未证，也不等于整单应重复冻结。用当前证书和两条独立事实替代隐式推断。
5. **不再造调度中心。** 不克隆子 Home，不在 Seat 维护余额副本，不另建告警或 Home 隔离表。派活归 Home，物理副作用归 Target，交付内容归 Git。只有主检出应用需要用户工作树写权限。

## 6. 垂直路线与硬门禁（计划中）

每片须在前一片之上独立编译、启动、协商、升级及恢复；不得引用后一片的列、DTO、任务或 UI。以下是验收条件，不是现有测试或通过声明。

| 切片 | 最小独立闭环 | 门禁 |
|---|---|---|
| A · 0051 / 1.21 | 人工授权单张原生工单 → 字面精确封树 → 对 C 沙箱检查 → 候选引用、回执及单张工单终验。无信封、自动发布、批次、Seat、认知或视觉。 | A 专项、G11–12 |
| B · 0052 / 1.22 | 人工等待与发布、原提交快路径、三路对象合成、检查 $H_{int}$、CAS、独立主检出应用及人工核销。单槽直接消费持久发布结果。 | G09–12 |
| C · 0053 / 1.23 | 无预置单信封自举、单槽自主发布、统一准入与归约、OMP 隔离、预算增补和漂移重派。 | G05–08（单槽）、G11–12 |
| D · 0054 / 1.24 | 2–8 槽批次、并发领取、代际、水位、冷目标共享、成批停滞判定。 | G01、G03–08（多槽）、G11–12 |
| E · 0055 / 1.25 | 工位、认知、盲审与逐附件视觉。 | G02、G06（Seat）、G11–12、E 专项 |

### Slice A：必须先有可失败的用例

- `TestSealCandidateLiteralBracketDeletion` — §5 的五文件样本只删两项，保留其余字节和模式。
- `TestSealCandidateIgnoredArtifactFiltering` — 新增 ignored 不入树，已跟踪且匹配 ignore 的变更仍入树；越界预暂存阻断。
- `TestSealCandidateExactDelta` — 省略可选目录；同白名单下替换文件、模式或 Blob 即拒绝。
- `TestVerifyCandidateHeadMatchesSubject` — 检查读到 C；仅索引为 T、HEAD 仍为基线时拒绝。
- `TestVerifyCandidateCheckOrderIndependence` — 生成、断言、恢复重排不能使依赖前序修改的检查通过。
- `TestVerifyCandidateIgnoredCacheIsolation` — 每项从空缓存或同一只读基线的独立副本启动；无 OS 隔离禁自动检查及签发。
- `TestVerifyCandidateRejectsReusedVerdict` — Guard 全绿且两项 Acceptance 仅一项通过时，候选能锚定、Goal 不能完结。拒绝 Reused、旧 Episode 和未闭合结果；32 项完整 V2 回执仍小于 4,096 B。
- `TestSealCandidateCrashAfterRefBeforeTicket` — 同 C 补记、异 C 阻断，跨秒重试不二次启动。
- `TestV2OrderApprovalAfterClientRestart` — 重开复读全部字段、旧客户端不能盲批、漂移拒绝。
- `TestV51MinimalMigrationAndLegacyDigest` — 仅 0051 即可启库；V1 摘要逐字节相同；有 V2 数据时拒绝 DOWN。
- `TestVerificationBudgetSurvivesRestart` — 预检、终验不压缩 Worker 时限；跨进程不重复退款，超绝对截止拒执。
- `TestGuardPreflightRequiresPinnedDeps` — 缺少 Vitest、依赖摘要漂移或基线红，零模型请求；已批准只读依赖可执行。
- `TestSealCandidateIgnoreRuleChange` — 双向切换 ignore，明确批准原先被忽略的文件，既不漏交也不夹带。覆盖 `check-ignore` 继承 literal 环境报 128 的情况，不能把错误当作未忽略。
- `TestProtectNestedCheckInputs` — 拒绝未经批准的 `desktop/frontend/package.json`、`desktop/go.mod`、`vitest.config.ts` 和嵌套 `.gitattributes`。
- `TestVerifyPrivateGitMetadata` — 主仓私有分支和配置不可读；验证 macOS `xcrun_db` 诊断，不放开临时目录。
- `TestV2CleanupAfterSourceFence` — 在途撤回后保留数值上限，未知嵌套键被擦除；按预留而非已删正文核算。

### G01–G12：按适用切片持续回归

- **G01** — 含 `#` 的同一次调用派 2–8 单；撤回一个 staged 成员或失败即整批释放，无 start 残留；已发布后只撤单槽。
- **G02** — 8 个连接跨 Goal 抢同一 `seat_id` 只有一个成功；有活单不得归档。
- **G03** — 槽 A 已成功且 `verifying` 时撤销槽 B，A 的发布不被取消。槽 1 `wake_on_any` 后兄弟继续通过 `CheckDispatch`。普通暂停才撤权；禁递归触发器时全撤权仍逐单 cancel。健康 owner 不饿死 queued 与过期租约。覆盖单张成功后撤回待发布 grant、仅有合流时撤回信封、合流与另一在途槽同时撤回；另覆盖人工批准前尚无合流行即撤回源单；不得留下无唤醒源的 `waiting_dispatch` 或 `waiting_publish`。
- **G04** — 派活和合流乱序到达；覆盖页满、发送前崩溃、回合结束同时末单完成及同时暂存新批。只消费实际送达前缀，不丢唤醒、不空转熔断。
- **G05** — 同时覆盖 §3.2 的 10/2/6 余额、原 Attempt 交棒及批次自排除，秒跨 UTC 窗仍用原归属。
- **G06** — 覆盖四种已知量/已确认组合、旧 frozen、未知工具与外部额度、超时清理、迟到取消/拒执、错误摘要和重复 ACK；两 Home 重绑同一工作区仍受 OMP 先隔离约束。原 Home 缺失时，已证清理自动解除、无证据走附着态核销；在 `cancelled` 提交与 Run 退出间插入另一 Home 的 OMP 准入和 issuing，均须拒绝。原生已证退出、仅剩检出清理时允许 OMP；未清理 OMP 仍须阻止新执行。另测预留 Session 后零启动崩溃，结果只补签一次且 Home 可核销；仅证清理不能释放未知额度。
- **G07** — 尾单耗尽模型额度仍可发布；业务未达成时不能完成。两版本各过半、空树推进、重复漂移都不能刷完结或进度。手动候选等待三轮调度仍零模型、零停滞；原订单 10:00 自然到期，Goal 到 12:00，10:05 获批至 11:00 且基线已推进，须能三路合成并重验，11:00 不得新发。
- **G08** — 按具体预算原因增补，保留旧签约摘要。无 Episode 的 `watch` 回 `waiting_event`，下一事件可 Claim；已撤权和其他阻断不复活。核销期间兄弟正常结算不抑制告警；最后一项核销才关闭并恢复归约。
- **G09** — 100+ 脏文件不阻塞发布；显式应用注入 ref 锁失败，识别 `partial`，保留磁盘和回执，重复命令不能自动修复。同库另四条可回收记录仍须正常回收；跨 namespace 退役、压缩、通用 ACK、容量达到上限和无 Run 重启均保留现场，专用核销后才解除。
- **G10** — `issuing` 后撤权、引用仍为旧值，覆盖已证未生效与不明两种恢复。同 HEAD 切分支、ignored 重名、伪造辅助目录、冻结契约变化、失租与 issuing 前后撤权均须可区分；覆盖引用已达、已超越、换基、丢失和祖先查询失败。另测基线未动时只 CAS 到 C、证明漂移必重验、旧 Git/自定义驱动拒绝且驱动无执行记录、待核销引用不能被清理或随内置推送外传。
- **G11** — 分别撤回 Home、Target 和单附件；覆盖订单、信封、Seat、任务路径、事实正文、来源边与显示缓存；不泄漏 `readDeps/pinnedContracts/protectedPaths`，不得清除副作用隔离或重放身份。
- **G12** — 每片验证空库与旧库升级、索引损坏拒启、故障回滚、无损 DOWN 与有新数据拒降级。V1 摘要、历史回执、冻结快照兼容；逐方法去掉每个必需能力均拒绝，原 Home 事务提交后全局回执崩溃也只产生一次业务效果。分别用无执行权限的 Control 与 Resolve 成功止损和核销，互换能力或缺少附加权限必须失败。

**E 专项。** 多发送者并发折叠、根容量与直达预留，盲审同一页穿插隐藏和已见消息，选择性 ACK 不越序。`512×512` 噪声 PNG 不得按 Base64 估算；在同一消息撤回四图之一，仅相应后代失效，四图回退按 4+1 结算。`request_limit=1` 时四图回退零发送，原生直送仍可一次完成。覆盖 manual/target、图片同文、折叠后撤回、失败和重启；检查接口不能读出描述。实跑 `read_file` 与获权 MCP 工具返回图片，验证回退早于剥离、重启无像素。直送四图后撤一图须封锁联合回答，未采用的同消息图片撤回不误伤。引用满不得无边发送。

## 7. 同步边界

[ADR-0029](0029-managed-bots-and-continuous-goals.zh-CN.md) · [ADR-0019](0019-execution-runtime.zh-CN.md) · [ADR](README.zh-CN.md) · [DR-0001](../design-reasoning/0001-bot-harness-swarm-continuum.zh-CN.md) · [L1–L3](../design-reasoning/README.zh-CN.md) · [Runtime](../reference/agent-runtime.zh-CN.md) · [Data model](../reference/data-model.zh-CN.md) · [`0001.forks.jsonl`](../design-reasoning/0001.forks.jsonl)

组件文档现在仅标出计划公式，不改变当前实现说明。各切片随代码同步 `agent-runtime`、`data-model`、`host-boundary`、`validation`、`standalone-readiness`、冻结快照和 Desktop 基线。语料用于设计评测，不是运行时授权源。
