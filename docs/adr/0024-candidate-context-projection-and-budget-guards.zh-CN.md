# ADR-0024：候选级上下文确定性投影、因果修复下界与精确预算守卫

- **状态：** Owner 已授权 R7 改为逐文件提交。R7R2 整改（`fc1c4368`）、后续 Carbon P3 收尾（`fix/adr-0024-r7r2-carbon-p3-20261121`）及对该收尾的 R7R2 终审整改（`fix/adr-0024-r7r2-opus-final-20261121`）待独立审查。规格修订 `v0.4-rc3.8` 状态为 `PENDING_OWNER_APPROVAL`。见[设计决策、Prior Art、平台边界与 Finding Ledger](../reports/adr-0024-r7-partial-commit.md)。
- **日期：** 2026-11-20（R7）；2026-11-21（R7R2 整改、Carbon P3 收尾及终审整改）
- **责任人：** Astra，Context Space 实施负责人
- **规格文档：** `LumenCortex-architecture-audit/design/handoffs/context-space-architecture-master.zh-CN.md`，草案 `v0.4-rc3.8` §4.6 场景 F，待 Owner 批准。已批准的输入规格 `v0.4-rc3.7` 已归档，SHA256 为 `5c9edaeb6b917d7cf508677036f17ab1911dd6b5f1a78ee25d8e0082f6cbb89f`。
- **源码基线：** Core `c73d17359f5d9dd16ef88b0de4525862593fddaa`（R1 基线 `b57655c`；R2 审查基线 `a8b478617fe15e8726d4009f94454b027b1a9ef9`；R3 审查基线 `2ba79ae4aedd35d597604168894c3d65167e9cde`；R4 审查基线 `aeb2e5014697fa544ee855c4d6277be4c074fc16`；R5 审查基线 `0b3b8e721163890ebb664abb4b5c9fc3ef39f4f1`；R6 审查基线 `bfc493634d819bc3be7d30d669bbb2fbef30212e`）
- **取代：** `internal/agent` 中原地修改 `presentSpecs` 与单一 `base` 静态预筛假设，以及 `internal/skills` 超 `32 KiB` 丢弃启用技能的旧行为；不回写任何历史数据库行或证据记录。
- **被取代：** 无

> **实施治理边界声明：** 本 ADR 记录 Context Space Architecture（`v0.4-rc3.7`，在 `v0.4-rc3.5`/`v0.4-rc3.6` 基础上完成两轮独立对抗性审查闭环升级）的实施契约，将冻结架构不变量直接映射为 Go 运行时代码接线与确定性测试，不推翻双平面核心架构。

## 1. 背景与问题

在基线 `c73d17359f5d9dd16ef88b0de4525862593fddaa` 上，LumenCortex 已具备 Cognitive Core v1.0（`ADR-0023`）、请求血缘与隐私撤回围栏（`ADR-0018`）、执行运行时预算（`ADR-0019`）、工作区信任隔离（`ADR-0013`）及原子组滑窗（`internal/window`）。但在持久化会话状态通往 Provider 请求的投影路径上，面对多模型容灾切换、重型 MCP/Skills 目录与多步完成门禁修复时仍存在六项结构性缺口：

1. **跨候选原地污染与预淘汰：** `Loop.Run`（`internal/agent/loop.go:313-336`）在候选筛选前原地修改 `specs` 并计算单一 `base`，导致 `200K` 主模型后的 `32K` 容灾模型被提前淘汰，或小模型压缩污染 `200K` 备选；`requestRefs`（`internal/agent/envelope.go:84-119`）哈希原始 `opts.SystemLayers` 而非当次实发层。
2. **乐观 Token 估算与无界门禁反馈：** `(len(json)+2)/3 + 4`（`internal/window/estimate.go:19-35`）低估高密度 JSON/转义符号，`presentFeedback`（`internal/agent/presentation.go:63-94`）对 `ProfileDetailed` 门禁打回无总上限，使被拒完成提案加门禁输出挤出待修复代码修改依据。
3. **修复上下文与 `TurnBoundary` 最小进展静默丢失：** 仅释放预算余量无法阻止 `window.Build` 单独装入极小的 `[OriginCompletionBlocked]` 或 `[OriginTurn]` 而丢弃前序修改或工具结果组；`TurnBoundary`（`internal/agent/send.go:183-194`）在容量预检前提前写库污染持久化历史，`BeforeModelCall` 暂停期注入 `Steer`（`send.go:302-326`）后未同步重算 `req.Echo`。
4. **快照因果归属盲区（`RC34-F01`、`RC34-F02`）：** `WorkspaceSnapshot`（`git status`）物理排除 `.gitignore` 文件且无执行前文件 Blob，`PreRef == PostRef` 不能证明零修改；而 `SnapshotFiles` 位于 `editing.Engine.Commit` 文件锁之外——当外部宿主先将文件从 `A` 改为 `B`，未曾读过该路径或刚 `Resume` 的 Agent 调用 `write_file(B)`（`internal/editing/engine.go:527-529` 因 `p.next == p.original` 跳过写盘 `wrote == false`）时，`PreRef(A) != PostRef(B)` 会把宿主改动误判为 Agent 修复进展，必须按 `ExecutionID` 绑定 Commit 实际落盘回执并原子封签。
5. **技能目录静默截断与运行中途快照撕裂（`REV-F02`、`RC33-F02`）：** `skills.Registry.Prompt`（`internal/skills/registry.go:305-311`）在超过 `32 KiB` 时直接跳过 `Included`，使尾部启用技能既不可发现也无法被 `read_skill` 读取；`ReadSkill` 每次重读磁盘 `SKILL.md` 且 `Registry` 缺少并发锁。
6. **失败信封缺失模型身份与引用槽位挤占（`RC3-NEW-06`、`REV-F03`、`REV-F05`、`RC33-F03`）：** `request_envelopes` 禁止非 `answered` 状态写 `decision_json`，`requestRefs` 未持久化候选 `ModelRef` 且混入未渲染的 `TaskState` 条目挤占 `128` 槽位，无终结符分片在截断时存在静默部分解码风险。

## 2. 目标与非目标

- **目标：**（1）单步只读不可变 Canonical Context；（2）无状态 Candidate-specific Projection 与 `{ModeFull, ModeCompact}` 二元模式；（3）不跨步锁死的 Demand-Driven Monotonic Projection；（4）统一整数 Token 预算（`EstimateBytes`、`ReserveTokensForBytes`、`GuardTokens`、`BaseGateSlack`、`EffectiveGateSlack`、`OutputBudget`、`UsableInput`）；（5）Repair Context 硬下界保护（`MinRequiredSeq`、`r.groups` 防裁剪钳位、`TurnBoundary` 纯内存试算与最小进展守卫、受控 `KindWindowOverflow`）；（6）绑定每 `ExecutionID` `CommitReceipt` 与 `;cm=proven|none|unknown` 封签的三值因果 `MutationEvidence`；（7）并发安全 Run 级不可变 `SkillSnapshot` 与双模 `read_skill`；（8）`RequestEnvelope` v2 带 `.~` 终结符无损 `ModelRef` 分片与 `10+7+111=128` 槽位优先级；（9）从 SQLite 逐位确定性恢复的 `Resume`。
- **非目标：** 修改 Cognitive Core（`ADR-0023`）事实、资格、Governor 或隐私语义；新建第二套 Memory、Transcript、Context Manager 或文件修改账本；新增任何 SQLite Migration（`0018+`）或修改 `agent_steps` 表结构；捆绑闭源 BPE 分词器；运行期自动推进持久化 `TaskState.WindowStartSeq`；持久化隐藏推理 `Echo` 以支持离线 `Full Projection Replay`。

## 3. 双平面正交架构

- **Plane A — 权威事实与治理平面（`internal/session`、`internal/taskstate`、`internal/cognition`、`internal/evaluator`、`internal/verify`）：** 掌管 `session_messages`、`request_envelopes`、`derived_origins`（`post_ref` 含 `;cm=*` 因果封签，`derived_from` 含 `call:`/`nested:` 精确工具调用身份，`R4-01`）、`source_fences`、带版本 CAS 的 `TaskState`（`WindowStartSeq` 运行期只读）、认知记忆/Experience 与完成门禁。
- **Plane B — 受预算约束投影平面（`runtime`、`internal/agent`、`internal/window`、`internal/skills`、`internal/toolset`）：** 对每次候选请求生成只读视图（`ModeFull`/`ModeCompact` 前缀 + 连续历史后缀），绝不改变宿主策略、运行配额、工具权限、认知事实或数据血缘。

## 4. 方案 F2：`ModeFull / ModeCompact` 与按需单调投影

LumenCortex 采纳 **方案 F2**——基于当步标量预算的无状态二元模式决策函数 `WindowPrefixDecision`（`RuleWindowPrefix`），按严格顺序判定：
1. **`candidate_profile`（`ModeCompact`）：** `toolPref == config.ProfileCompact`（最高优先级，无条件紧凑）。
2. **`fixed_prefix_budget`（`ModeCompact`）：** `toolPref == ""` 且 `fullFixed > usableFull / 2`（当显式配置 `ProfileDetailed` 时跳过本条 `50%` 启发式）。
3. **`newest_group_fit`（`ModeCompact`）：** `fullFixed + requiredTranscript > usableFull` 且 `compactFixed + requiredTranscript <= usableCompact`（对 `""` 与 `ProfileDetailed` 均生效的单步按需兜底；绝不跨步锁存，后续步骤体积回落后自动恢复 `ModeFull`）。
4. **`fits_full`（`ModeFull`）：** 其余情况（若 `compactFixed + requiredTranscript > usableCompact` 亦不满足，由第 7 步统一返回 `window.ErrOverflow` 触发 Failover）。

前缀缓存严格区分四层：**Prefix Stability**（常态下同候选 `[Tools, System]` 字节恒定）、**Prefix Identity**（`ToolSpecsDigest` + `sys:*`）、**Provider Cache Eligibility**（OpenAI 兼容端支持自动前缀匹配；Anthropic Wire 当前不发 `cache_control`）与 **Actual Cache Hit**（标记 `UNVERIFIED`，仅作无害性能副产物）。

## 5. Candidate-Specific Projection 与治理边界

- **治理边界：** `Policy`、`Delegation`、`ToolAllowlist/Denylist`、`Workflow`、`MaxSteps`、`MaxToolCallsPerStep`、`Budget`、`Deadline` 与 `Verification` 在 `Engine.prepareRun` 一次性锁定，Failover 严禁篡改；每个 `agent.Model` 独立携带自身 `Context`、`Output`、`ToolCalling`、`Efforts`、`Price`、`ProviderPkg` 与 `Presentation`（`ToolDescriptions`、`Feedback`）。
- **静态预筛（`CandidatesByStaticPrefix`）：** 仅检查 `ToolCalling`、健康度建议与最小静态可行性 `c.Context >= compactFixed(c) + GuardTokens(c) + OutputBudget(maxTokens, c)`。
- **7 步单向无环 `projectCandidate`：**（1）新切片构造 `Full` 与 `Compact` 两套静态前缀（零原地污染）；（2）计算 `fullFixed`、`compactFixed`、`outBudget`、`guard`、`poolBeforeSlack`、`requiredRepairTokens`、`requiredTranscript`；（3）计算 `baseSlackFull/Compact`；（4）计算 `effSlackFull/Compact`；（5）叠加 `r.transcriptCap[cand.Ref]` 得出 `marginFull/Compact` 与 `usableFull/Compact`；（6）无状态执行 `WindowPrefixDecision`；（7）对选定模式唯一调用一次 `window.Build`，执行 `built.FirstSeq <= minRequiredSeq` 下界硬守卫，并生成 `r.requestEcho(built, cand.Ref)`。
- **受约束紧凑呈现：** `<globalDir>/AGENTS.md` 零二次截断且严守 `toolset/path.go` 沙箱；受信项目指令 `> 12 KiB` 生成「首 `6 KiB` + CommonMark 围栏感知 1-based 标题/200 行大纲 + 尾 `2 KiB` + `read_file(..., anchors=true)` 指引」。预算触发 `ModeCompact` 下，`builtin/task/delegation` 与非只读外部工具 100% 保留原文，完整保留 `(MCP server: <id>)`，只读 `mcp:*/lsp` 默认保留全部代码围栏，仅满足四项正证条件时替换纯示例围栏为 `[example omitted]`。显式 `ProfileCompact`（`REV-F06`）强制保留 `read_file`、`write_file`、`replace_in_file`、`edit_lines`、`bash`、`eval` 六类内置工具防呆与分页前提。
- **结束轮次的来源（规范性；2026-12-23，取代接收边界来源）：** `endsEcho`（`internal/agent/transcript.go`）是对“哪些 `user` 行结束一个轮次”的唯一归类：用户消息、`steer`、`resume`、`turn` 与各 `imported*` origin。其余 `user` 行都由运行时写在它所打断的轮次内部，MUST NOT 清空运行内存中的 `Echo`。新 origin MUST 在引入它的同一变更中于此归类。轮次规则读取同一归类：`NeedsTurnBoundary` 会越过内部行（`TurnRow.internal`）继续判断，因此在内部行之后切换到另一模型时仍会追加 `OriginTurn`。该字段出现之前记录的决策不含内部行，重放结果不变。
- **绑定前缀的 `Echo`（2026-12-23）：** 当 Provider 会拿 `Echo` 与其前文做校验时（不带思考预算的签名思考块），适配器将其标记为 `BoundToPrefix`。运行保存产生它的那次请求的工具与消息摘要，只在前缀相同时发送；前缀变化后，或它使最新一组消息放不进窗口时即丢弃。不发送的 `Echo` 不占容量，窗口尚未触及的消息组也不例外：它不决定哪些行放得下，不会挤掉必需行，也不会触发修复下界松弛。投影不改动运行状态；失效的 `Echo` 在请求得到回复后才清除。
- **Task State 的两种表示（2026-12-24）：** “原块加更新行”与“当前块加停用的更新行”是同一候选的两种投影。前者溢出时，先按相同预算与下界试算后者，再考虑松弛或切换模型。静态预筛只在两种块都放不下时才淘汰模型。工具调用未配对等其他错误不会这样重试。

### 跨 Run 的 Task State 基线

`run.unseenInput` 取最后一条未答复的外部输入、发起未读工具组的助手行、首条未答复的用户图片和首条未读追加指令的最小序号，忽略不存在的项。即使最新更新行可以单独放下，也不能越过这条硬下界。改用当前块重算，仍放不下则报告溢出；容量重试和修复下界松弛都不得丢弃输入。

- `session.contextCacheWarm`：启动时按准入顺序取上次可能已发出的主请求（排除确定未发出的失败），计算 `age = now − updated_at`，要求 `0 ≤ age < T`。启用缓存时，空 TTL 或 `5m` 取 `T = 300 秒`，`1h` 取 3600 秒，`24h` 取 86400 秒。未知 TTL、禁用缓存、缺少测量、谱系不完整或前次请求未应答均按冷启动处理。这不能证明上游命中。中断恢复、重置、压缩和约束决定改变均使旧基线失效。
- `run.preferNewHead`：实际线路变化、拒绝或禁用缓存，或 `D ≥ max(2048, floor(U / 8))` 时，优先使用当前块。`D = Σ window.Estimate(已准入的有效更新行) + window.Estimate(待准入更新行)`（无待准入行时后项为 0，每行只计一次），`U = candidateProjection.UsableInput`，单位均为本地估算量，不是上游 BPE Token。当前块溢出时，只有仍包含全部必要行的旧投影可以继续使用。`candidateProjection.mandatoryLineage` 计算合并状态、回执和物理通知后的必要引用数 `R`。当 `R ≥ MaxEnvelopeRefs − 8 = 120` 时，`Loop.send` 在添加可选视图、检查消费预算和规划推理强度前强制重新投影。此举避免截断合并集合；单块自身超限仍遵循 §10。
- `run.restoreEpoch` 以最新绝对更新和其后每个必要笔记回执的发起助手行为依赖边界。`sessions.context_base_seq` 包含起始行，区分有效的版本零与没有基线（`NULL`）。`Store.AppendAnchoredAnswer` 在答复事务内提交新版本及答复序号。`run.advanceEpoch` 按已应答投影推进，不根据重新计算的窗口起点推断。不重建 Echo 或展示推理。

## 6. Context Budget 与 JSON 序列化膨胀守卫

- **`EstimateBytes(b []byte) int`：** 空切片为 `0`；非空单遍统计 `A`（ASCII 字母与空格，权重 `4`）、`S`（其余 ASCII `<0x80`，权重 `7`）、`U`（多字节 UTF-8 `>=0x80`，权重 `6`），返回 `floor((4*A + 7*S + 6*U + 11)/12) + 4`；`window.Estimate` 与 `provider/{anthropic,openai}` `Echo` 统一调用。`EchoTokens` 仅在 `GroupTokens` 计入一次，且只计入会收到该 `Echo` 的模型；遇结束轮次的行即清零，绝不重复计费。
- **`ReserveTokensForBytes(n int) int`：** `n <= 0` 返回 `0`，否则 `floor((7*n + 11)/12) + 4`（`1456 -> 854`、`2458 -> 1438`、`12346 -> 7206`），对任意 `<= n` 字节切片恒为 `EstimateBytes` 上界。
- **`presentFeedback` 双重字节守卫：** 净化非法 UTF-8 与控制字节，施加原始 UTF-8 上限 `1200B`（紧凑）/ `6144B`（详细）与实测 `OriginCompletionBlocked` JSON 序列化上限 `MaxCompactGateJSONBytes = 2458` / `MaxDetailedGateJSONBytes = 12346`（外壳 `58B`）。
- **闭式预算余量与 `8K` 模型兼容性（`F-06`）：** `GuardTokens = max(ctx/16, 512) + 512*[pkg=="anthropic-messages" && nTools>0]`；`BaseGateSlack = 1950`（紧凑）/ `7718`（详细，含 `ProposalReserveTokens = 512`）。LumenCortex 明确继续支持 `8K`（`Context >= 8000`）窗口模型：当候选 `cand.Context < verbatimCompactFixed + guard + outBudget`（如 `8K` 模型挂载 `Policy: "full"` 全量内置工具）时，`ModeCompact` 自动启用经 `REV-F06` 验证的安全内置紧凑工具描述以通过静态准入；常态非修复期（`!repair.Active`）`EffectiveGateSlack` 取 `min(baseSlack, max(0, (poolBeforeSlack - candFixed) / 4))`（`>=32K` 模型保持完整 `1950/7718`，`8K` 模型保留 `75%` 前缀后对话容量），阻断首步（`repair.Active && repair.NewestIsBlock`）释放为 `0`，多步修复期取 `min(baseSlack, max(0, poolBeforeSlack - candFixed - requiredRepairTokens))`。`CapacityRetry` 通过 `r.transcriptCap[cand.Ref]` 提高对应候选 `Margin`，不覆盖原始预算且不跨候选污染。

## 7. 滑窗选择、结合律增量历史折叠与固定 Gate State 滚动修复松弛

- **零正文 `HistoryGroupMeta`、$O(1)$ 结合律增量折叠与运行期/`Resume` 全结构恒等（`F-02`、`R2-04`）：** 消息正文缓冲 `r.transcript` 严格有界于 `l.maxContext()`。完整 `RepairContext`（含活跃 `GateFeedback`、`ProposalSeq`、`BlockCount`、`Stage`、`OriginalMinRequiredSeq`、`OriginalEvidence`、`PostBlockCausalFloorSeq` 与有界因果进展台账 `CausalProgress`）由单一前向结合律状态机 `repairStateMachine` 在 `HistoryGroupMeta`（上限 `MaxInMemoryHistoryGroups = 2048`）上确定性导出。当已结算组数达到 `2048` 时，最老 `1024` 组增量折叠进 `r.baseSM`（`r.load` 单遍加载执行完全相同的折叠），实现步内 $O(1)$ 内存/耗时与零候选级 SQLite 查询，并保证连续运行、进程重启与冷启动 `Resume` 的完整状态 `DeepEqual` 一致；新外部用户输入（`Origin == ""` 或 `OriginImported`）重置 `baseSM` 与 `historyGroups`。
- **带 Failover 优先守卫与固定 Gate State 的三级受控 Floor Relaxation — 方案 B（`F-03`、`R2-02`、`R2-03`、`R3-03`、`R3-04`、`R4-01`）：**（1）Pass 1 先在当前候选校验严格 `built.FirstSeq <= minRequiredSeq`；（2）溢出时必须优先尝试全部更大窗口候选（含 `down.ready` 恢复候选），严禁小模型提前松弛；（3）唯全部更大候选均耗尽/不可用时由 `SelectMaxAvailableCandidate` 选定最大可用候选（回退切换记录 `RuleFailoverFloorFallback`），按三级单调顺序松弛：**Stage R1** 在 `Messages` 原文保留 `[BlockSeq .. LastSeq]` 并仅在 `State` 追加 `[Context Window Notice — Floor Relaxation]`（不重复复制 `GateFeedback`）；**Stage R2**（当 `[BlockSeq .. LastSeq]` 超窗时）将受 `presentFeedback` 封顶的固定 Gate State + 因果修复进展台账 + 省略范围通知注入 `State`，并严格仅在 `Seq > BlockSeq` 子集上锚定 `PostBlockCausalFloorSeq`（裁除阻断后旧只读/对话组，完整保留阻断后 `Proven/Unknown` 组）；**Stage R3**（当阻断后因果组本身亦超窗时）在 `State` 保持固定 Gate State + 因果台账的前提下，将 `Seq > BlockSeq` 滚动收紧至容纳最新原子组的最大后缀，持久化 `GatePinnedInState = true` 的可重放决策 `RuleWindowFloorRelaxed`（接入 `ReplayDecision` 与 `VerifyStep`）；因果台账每条记录严格按持久化的 `ToolCallID`（及 `eval`/`apply_experience` 嵌套回调的 `ParentToolCallID`）精确绑定，绝不从工具名或准入顺序推断，缺失或无法匹配的记录保持未绑定 `MutationUnknown`（`R3-03`、`R4-01`）；通知只在保证下界不晚于最新原子步（最新的助手组或完成门禁组，`latestAtomicStepSeq`）时声称该步已保留，否则写明它可能被省略（`R3-04`：`Resume` 追加用户行后，单个超过窗口的工具结果可能被省略，而在线运行会直接失败；该分歧仍为 P3 未决）；（4）`State` 重检提示为上下文披露（非运行时工具硬阻断器，陈旧行/文本覆写由 `editing.Engine` CAS 拦截，任务完成由最终门禁重验把关，`R2-03`）；（5）若连固定 Gate State + 最新原子组也无法容纳，则受控终止为 `StatusFailed / KindWindowOverflow`（`T3-A2`）。
- **固定的窗口起点（2026-12-24）：** 窗口装满后，“能装下的最长后缀”几乎每步都会丢掉最旧的一组，整段历史的缓存前缀随之失效。因此 `window.Build` 接受一个 `Hold`。全部装得下时行为不变；一旦装不下，窗口一次裁到消息预算的一半，此后各步都从同一行开始，直到从该行起的内容再次装不下。
  - 起点只存在于运行内存 `runTranscript.windowStarts`，按“模型 + 实际发送的工具与系统消息摘要”各存一份；投影模式、工具列表或系统提示一旦改变该摘要，起点即各自独立。`TaskState.WindowStartSeq` 与原始消息均不改动，新的运行从没有起点开始。
  - 只有得到回复的请求才记录起点。预演、未作答的故障转移候选、被拒绝的准入、钩子拒绝以及由此引起的重新投影都只读取起点，不作任何改动。
  - `Hold` 不会让原本装得下的请求溢出。`minRequiredSeq` 会把更晚的起点往前移，也限制每次裁切最多裁到哪里；尚未随任何已答复请求发送过的行，以及 Task State 原块所需的更新行，同样限制裁切。起点越过该更新行时发送当前块；当前块溢出时，起点退回到该行。下界松弛（R1–R3）装入所有放得下的行，既不读取也不记录起点。绑定前缀的 `Echo` 仍先于消息行被放弃；容量重试在缩小后的预算内裁切。该预算取“最长后缀”所含内容的一半；若这一半不小于被拒请求，则取实际发送内容的一半，因此“最长后缀”能做成的重试不会因起点而丢失。
  - `window.dropped` 以 `held` 字段记录 `Hold`，按从最新一组往前数的组数表示，不依赖消息正文即可重放；没有该字段的旧决策按“最长后缀”重放。步骤记录、决策与 `BeforeCompact`/`AfterCompact` 的丢弃组数都从 `WindowStartSeq` 起算，并包含运行已不在内存中保留的组。
- **`TurnBoundary` 试算与 `BeforeModelCall` 闭环：** `canonicalStepInput.previewRows` 按需依次对更新行、`OriginTurn` 试算，仅在换模型预演中清零尾段 Echo 成本。`newestGroupSeq` 跳过运行时通知、更新行和换模型标记。`Loop.send` 在重试和故障转移时始终以追加尾行前的真实消息组起点为硬下界，直到收到答复或新的外部输入。`BeforeModelCall` 的编辑替换提案；通知抢先到达时回滚准入，在通知之后重新编号。`Store.AdmitRequest` 将实际采用的尾行、请求信封和通知 ACK 一起提交。使用当前块时不插入待准入更新。上游失败且投递结果未知时，已准入的更新保留，重试不重复追加。
- `projectCandidateForSend` 合并已有进度下界 P 与 `run.unseenInput`，取 `F = min(P, Q, T, I, S)`。Q 是最后一条未答复的输入，T 是发起未读工具组的助手行，I 是首条未获答复的用户图片，S 是首条已写入但未读的追加指令。单位是从零起算的物理消息序号，不是 Token。忽略缺失项（−1），全缺失时 F 为 −1。裁剪正文不解除 T。即使放宽修复下界或缩窗重试，起点也不能越过有效的 F；否则换用可容纳的候选或报告容量不足。重试因旧进度要求放不下时，`Loop.send` 先检查是否有新的追加指令取代旧任务。`projectCandidate` 可去掉工具图片的像素，但不能丢掉文字回执。`newestGroupSeq` 将完成门禁拒绝视作原子步骤，不当作通知跳过。
  - 仅在 R2/R3 中，若 P 恰为拒绝行 B（`repair.BlockSeq`），固定到 `State` 的门禁反馈已满足该进度要求。以 B 后首条保留的物理行 `P = afterBlock[0].Seq` 重算 F；没有后续行则不能采用该投影。Q、T、I、S 均不变，B 及之前仍有未读输入时依然不能越过。若选中的呈现模式将原本非空的纠正意见全部过滤掉，`candidatePrices.projectRows` 拒绝该投影。

**物理溢出，不是 `/space` 缩窗。** `run.projectMaintenance` 先按原子组计算普通后缀。开启维护且 $W=0$ 或 $W\ge C$（工作窗口和物理容量，单位均为上游 Token）时，若物理容量迫使起点越过上次应答起点，可在被排除的前缀中缩短同一候选已观察过的工具回执。不得越过未读结果、待处理图片、状态增量和活动修复底线。`window.ShakeRange` 只改候选副本。设 $A$ 为可用历史容量，$U$ 为可用输入，$T$ 为重新估价的输入，均为校准后的本地估算单位。仅当保留的完整组严格增多且 $T\le U-\lceil A/4\rceil$ 时采用，首次采用时可选视图也须满足该上限。有 Token 或费用硬限时不增加输入。沿用同一起点时复用投影，不重复扣留余量。较小候选不能推进持久维护边界。

`candidateProjection.observeHistory` 在有效性和 Light 之后，可从 `[WindowStartSeq, firstSeq)` 提取有类型的定位信息。已有视图成本为 $V$ 时，含外壳的上限为 $\min(512,\operatorname{ViewCap}(U)-V,U-T-V)$ 本地单位；不足 48、`fitsView` 或来源检查失败时舍弃提示，绝不挤掉历史组。不携带隐藏推理、命令参数、输出正文或可回放摘要。只有接纳回答才能沿用该拼接。两种操作都不改变原始行、`WindowStartSeq`、`ShakeBeforeSeq`、检查/工作流证据或修复账本。`projection.overflow` 区分新切窗与维持起点，并记录可否缩短、实际采用、额外保留组数、未交接原因和实际发出的提示。

## 8. `MutationEvidence`、原子 No-Replace 创建零误删安全与 `CommitReceipt` 因果封签

1. **逐文件发布与失败结果。** 整批预检后按规范路径逐个处理，遇首错停止，已发布的创建、更新、删除均保留。显式重建文件须发起新的创建操作，通过私有暂存和单路径 no-replace 发布。每项收据说明是否执行、写入、核验，及外部改动、不支持和不确定状态。仅核实的现存内容可获 `NewRev`，仅核实的字节或不存在状态可获 `NewSHA256`。受影响的过时快照失效。有已知或可能副作用的失败设置 `DirtyFailure`。Agent 错误包含实际逐文件状态、出错原因、省略数量和重读指引。工具提交错误按序列化后 4096 字节封顶；极限溢出回退优先从路径前缀缩短以保留全部失败/未决文件行及文件名身份，仅在物理不可容纳时保留最大可容纳失败前缀并通过 `filesOmitted` 与 `filesOmittedByState` 显式披露省略项；失败行只有在最短路径预算（64 字节）下仍放不下时才省略；缩短后保留的路径尾部若同时匹配本次提交的其他路径，该行附带两条路径分歧处的片段（片段不超过 48 字节时），无回执行的拒绝保留其缩短后的路径；保留的工具错误和嵌套部分结果展示上限为 8192 字节，受保护来源字段超预算时显式处理溢出。对新产生的路径、诊断和 LSP 错误做净化。历史行保留原义。普通既有文件描述符写入仍有 `PRE-01/02` 边界。只有单个新路径具有原子发布语义。进程中断或掉电可遗留暂存文件或尚未记录的已发布前缀，按既有执行准入记录恢复。
   - *R7R2 补充。* 同一计划内经硬链接或大小写变体（仅在目录实际折叠大小写时比较）指向同一物理文件的两个目标，在加锁、租约和写入前整体拒绝。准备阶段发现的陈旧修订或过期会话读取记为 `failed_before_write` 并保留原错误码；`external_modification_detected` 只用于 LC 进入发布后观测到的外部改动。`PRE-02` 的截断—写入竞争可能是静默的：外部进程在 `Truncate(0)` 与 `Write` 之间追加的字节可被覆盖，而文件仍报告 `published_verified`。部分提交后整批盲目重放非幂等编辑（如锚点插入）会重复已提交的修改；"只重做未完成部分"是给 Agent 的指引，不是机制保证。
2. **逐 `ExecutionID` 私有 `commitRecorder`：** 在 `loop.go` 与 `callback.go` 每次准入分配 `x.id` 后通过 `WithCommitRecorder` 注入 `toolCtx`（嵌套回调覆盖隔离，模型参数与工具输出无法伪造），由 `toolset.commitPlan` 回填回执并按 `anyWrote || receipt.DirtyFailure` 设置 `MutatesWorkspace`。
3. **`postFiles` 斜杠规范键匹配与 `;cm=*` 原子封签（`F-09`）：** 统一以区分大小写的 `filepath.ToSlash(path)` 规范路径键（绝不依赖切片下标位置，重复规范键保守判 `;cm=unknown`）配对 `preByPath`、`postByPath` 与 `receipt.Files`，随 `CommitToolResult / SettleExecution` 单事务写入 `derived_origins.post_ref`（`DirtyFailure` 升格 `OutcomeUnknown` 并封签 `;cm=unknown`）。
4. **纯函数分类与同组 `Unknown` 一票否决（`F-04`）：** 全部内置 `tierWorkspace`（`bash`、`edit_go`、`lsp_rename`、`eval_artifact` 及全部 `debug_*` 调试器工具）、全部已准入外部 `mcp__*`、外部导入工具调用组（`OriginImported`）及历史无 `;cm=` 旧行统一归为 `MutationUnknown`；编译期固定内置只读/委派 `tierAdmit` 工具在零文件边且非 `OutcomeUnknown` 时为 `MutationNone`；按 `Unknown > Proven > None` 聚合同一 `answered_seq`。

## 9. Skills Run 快照与渐进发现

- `skills.Registry` 增加 `sync.RWMutex`、`os.CreateTemp` 唯一临时文件原子写盘、单根 `MaxSkills = 128` 截断告警，以及包含预读 `SKILL.md` 原文的 `PromptResult{Eligible []SnapshottedSkill, Text (<=32KiB), CompactText (<=8KiB)}`。
- `Engine.prepareRun` 构造唯一不可变 `skillReader`（`ordered`、`byID`），由 `SystemPrompt`、`ListSkills` 与 `ReadSkill` 严格共享；`ReadSkill(ctx, id, ""|"SKILL.md")` 直接返回内存快照正文，彻底免疫运行中途外部 `Save/Delete/SetEnabled`；附属相对文件继续经白名单与 `skills.ReadResource` 符号链接隔离读取。
- `toolset/skills.go` 注册无顶层 `required`/`oneOf` 的扁平双模 Schema `{id, path, query, offset}`，强制参数互斥、`MaxSkillCatalogPage = 50` 与 `MaxSkillCatalogResponseBytes = 16384`（首条超限通过 `DescriptionTruncated: true` 保底返回）。

## 10. `RequestEnvelope` v2、无损模型分片与血缘优先级

- `config` 强制校验 UTF-8 字节上限 `MaxProviderIDBytes = 64`、`MaxModelKeyBytes = 192`（原始 `<= 257B`，转义后 `<= 769B`）。
- `EncodeEnvelopeModelRef` 输出单条 `model:<escaped>`（`<= 90B`）或按完整 UTF-8 码点切分、以唯一末片终结符 `model~<K-1>.~` 收尾的有序分片 `model~0~..model~9.~`（严格证明 $2 \le K \le 10$）；`DecodeEnvelopeModelRef` 离线无配置还原并在缺失末片时返回 `ErrIncompleteModelRefChunks`，覆盖 `PurposeMain`、`PurposeAutoEffort` 与 `PurposeReview`（含失败/未知信封）。
- `PurposeMain` `requestRefs`（`projectionVersion = 2`）严格按优先级排列：**P0** `ModelRef`（`<=10` 永不截断）、**P1** `proj:mode:<full|compact>`（`1`）、**P2** `sys:*`（实发 `SentLayers`，`<=5`）、**P3** `ts:v<ver>`（`1`）、**P4** `taskstate.RenderBlock.ItemRefs`（仅含 `startByteOffset < cutoff` 实渲项，剩余 `111` 槽位）。超 `128` 条仅截断 P4 尾部并诚实置 `LineageComplete = false`；`128 × 96B` 序列化上限为 `12,673B < 16,384B`。
- `projectionVersion = 3`（2026-11-24，`f5f2443`；2026-12-23 修订）标记这样的 `PurposeMain` 请求：至少一条由本次运行写入的 Note 经由 `[FirstSeq, LastSeq]` 内的 `note_write` 结果到达模型，而不在 Task State 块内（ADR-0010「运行内固定的块」）。顺序、槽位与上限同版本 2；此时 P4 含固定块与当前 `taskstate.RenderBlock.ItemRefs` 两者的引用。修订之前记录的版本 3 信封对应以 Note 回执说明行结尾的块。已按版本 2 记录的信封含义不变。
- `projectionVersion = 4` 仅在版本 3 的渲染引用遗漏当前有效回执所代表的 Note 时使用。按 Task State 中的 Note 顺序在 P4 末尾补齐缺少的 `ts:note:*`，每项只计一次，沿用原有上限与血缘不完整标记。这不是历史工具输出清单。回退到当前块时不再补回执引用。既有信封的含义不变。

## 11. 确定性 `Resume` 与五级重放边界

- `CommitToolResult` 前崩溃由 `Store.Reconcile` 补写 `OriginToolInterrupted` 与 `outcome_unknown`（恢复为 `MutationUnknown`）；提交后崩溃通过 `Store.ListAnsweredExecutions` 逐位恢复 `;cm=*`、`MutationEvidence` 与 `MinRequiredSeq`；新 `Resume` Run 在 `prepareRun` 重建最新合法 `SkillSnapshot`。
- 五级验证边界：100% 支持（1）**Decision Replay**（`VerifyStep` / `ReplayDecision` 含 `RuleWindowPrefix`、`CompactFixedByModel`、`RuleWindowFloorRelaxed` 与 `RuleFailoverFloorFallback`）与（2）**Request Envelope Verification**（离线 SQLite），同内存快照支持（3）**Static Projection Verification**；明确不支持离线持久化私有 `Echo` 的（4）**Full Projection Replay** 与跨非确定性采样的（5）**Full Run Replay**。

## 12. 安全边界与数据库兼容性

- **安全与隐私：** 100% 保持 `ADR-0018` `consumerFence`、`OriginKnowledge` 血缘与 `window.Withhold`，保持 `ADR-0013` 未受信工作区隔离与 `toolset/path.go` 路径沙箱，`commitRecorder` 使用私有 Context 键杜绝伪造。
- **零数据库迁移：** SQLite `0001`–`0017` 零改动；`derived_origins.post_ref`（`<= 94B <= 512B`）合法通过 `checkLooseRef`、严守单次副作用工具精确 **2 次写库**，无 `;cm=` 历史旧行保守归入 `MutationUnknown`。

## 13. 模块唯一责任、替代方案与风险边界

- **唯一责任模块：** `internal/window`（字节估算与连续后缀构建）、`internal/skills` + `runtime/skills.go` + `internal/toolset/skills.go`（Run 技能快照与分页目录）、`runtime/prompt.go`（系统层与围栏大纲）、`internal/taskstate`（`RenderBlock`）、`internal/editing` + `internal/toolset` + `internal/agent/execution.go`（`CommitReceipt` 与 `;cm=*`）、`internal/session`（`ListAnsweredExecutions`）、`internal/agent`（7 步投影、修复下界、信封 v2 与重放）。
- **否决方案（1–10）：** 自动推进持久化 `WindowStartSeq`；拆出 `BeginRun` 跨会话 Notice；五区/`60%` 固定比例；光学图像压缩句柄；四级有状态 `r.degradeLevel`/`RepairAnchor`；凭 `git status` 判 `tierWorkspace` `Proven/None`；单向 `model:sha256:` 或 `agent_steps` 双写；按当前 `ToolSpec.Permission` 分类历史 `mcp__*`；无 `CommitReceipt` 仅凭 `PreRef != PostRef` 判 `Proven` 或依赖非持久 `edit.committed`；新增 `0018` 迁移或第二套文件账本。
- **风险与 `UNVERIFIED` 限制：** 闭源 BPE 分词误差与线上缓存命中率标记为 `UNVERIFIED`（由 `GuardTokens + CapacityRetry + Failover` 兜底）；共享工作树场景 C1 按真实覆写归因；技能附属参考文件保持白名单按需磁盘读取。

## 14. 三阶段实施计划与 `T1–T12` 验收映射

- **Phase A：** 提交中英文 `ADR-0024`、ADR 索引与接线/追踪报告 `docs/reports/adr-0024-context-space-implementation-2026-11-18.md`，通过基线编译、`go vet` 与包级回归。
- **Phase B：** 按原子子提交完成生产实现：（B-Stage 1）`window` 估算、`taskstate.RenderBlock`、`SkillSnapshot` + 双模 `read_skill`、项目指令大纲；（B-Stage 2）`config` UTF-8 字节上限、候选 `Presentation`/`ProviderPkg`、`stepspecs`、`presentation`（含 `REV-F06` 与反馈双守卫）、`policy`（含 `ReplayDecision`）、`envelope` v2；（B-Stage 3）`editing.CommitReceipt`、`postFiles` `;cm=*`、`ListAnsweredExecutions`、`deriveRepairContext`、`r.groups` 防裁剪、7 步 `projectCandidate`、`TurnBoundary` 试算与 `BeforeModelCall` 重建。
- **Phase C：** 完整实现并跑通 `T1–T12` 离线确定性验收矩阵（含 `RC34-F02` 全部 10 项因果并发与崩溃恢复测试），完成 macOS ARM64 与 Linux ARM64 全量 `build/vet/test/race` 及 Windows AMD64 交叉编译，执行 Cognitive Core 与全模块回归，并由独立审查流程完成代码盲审与 Finding 闭环。

[English](0024-candidate-context-projection-and-budget-guards.md) · [ADR-0018](0018-request-provenance-and-fences.zh-CN.md) · [ADR-0023](0023-unified-cognitive-lifecycle.zh-CN.md)。
