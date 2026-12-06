# 34. ACI Core Integration & Stage A Launch Authorization Gate

- **交付状态**：`ACI_STAGE_A_PREREGISTRATION_AND_BUDGET_READY`（基于冻结 Core/Runner 候选 `fe213c2e90d2399953eebb73269adbb543fc52f8` 完成 Stage A 选项 A 的执行前预注册、基线复用、早停判据与预算计量边界收口；**尚未获得一次性 Owner 启动授权，保持 0 次付费模型调用**；绝不宣称生产 ID-10 验收完成或开启生产 Cognitive）
- **日期**：2026-12-06
- **隔离分支与基线治理**：
  - 独立分支：`feat/core-aci-empirical-integration`（独立 worktree，未改动任何既有 Core 开发分支）
  - Core 2.0 统一基线：`4f3acecd50044920071400003ff80c41af79c88b`（`origin/fix/core-unified-ipc-projection-closure-20261206`）
  - 合入冻结 ACI Phase 3 基线：`1b88fd97955412466ab315d6500ac6df1c4bef12`（`ACI_PHASE3_EMPIRICAL_VALIDATION_READY`，合入基线提交 `e4ac360703573cb4146181c6571913813c091cf8`）
  - 严禁项核查：未合入 `fix/exp002r-haiku-preflight`；未修改 `LumenCortex-Desktop/`；未合并 `main`；未执行任何付费模型调用（**`0` paid calls**）；历史 `.lumencortex/lumencortex.db*` 逐字节未变（`lumencortex.db` SHA-256 `6a9e950f0af433c0eef183064671b33185013d5a65c09eb46b2ff0e436cbe6ad`）。
- **诚实保留、绝不解除的阻断与边界标记**：
  - `ProductionACIEnabled == false`（在 `runtime.Engine`、`agent.Loop`、`LaunchAndRegisterDevEpisode` 三层强制 fail-closed）
  - `EngineID10Wired == false`（生产通道与 `AuditChannelInvariants` / `RunGroundedSessionPipeline` 均保持 `false`）
  - `EmpiricalPassRateVerified == false`（尚未运行真实模型无记忆基线）
  - `StatisticalClaimAllowed == false`（8 题 `dev_calibration` 仅作可行性/难度筛选/安全先导，严禁宣称统计显著优效）
  - 既有 Core/生产阻断项原样保留：`IDEP-P5-1..6`、`CE-11`、`COG-EXPERIENCE-STEP-DEADLOCK`。

---

## 1. 工程接线交付总览（`CORE-ACI-01` .. `CORE-ACI-04`）

### 1.1 `CORE-ACI-01`：权威 Step-Boundary Observer
- **代码落点**：`internal/agent/types.go`、`internal/agent/step_boundary.go`、`internal/agent/loop.go`、`runtime/agent.go`、`internal/session/fences.go`。
- **最小只读接口**：`StepBoundaryObserver func(ctx context.Context, ev StepBoundaryEvent) error`，通过 `runtime.AgentOptions.StepObserver`（`json:"-"`）挂载；默认 `nil` 时零开销、零行为变化。
- **权威事件字段**：`SessionID`、`RunID`、`RequestID`、`CommittedSeq`、`CommittedStepIndex`、`TaskStateVersion`、`FenceEpoch`（来自 `session.Store.FenceEpoch(ctx)`）、`HasToolCalls`、`CompletionBlocked`。
- **严格因果边界**：
  - 仅在已提交步骤与必需 `TaskState` 落盘之后（工具步在全部并行工具结果提交与 `agent.safe` checkpoint 之后；完成门禁退回步在修复反馈落盘与 `Store.Update(Usage)` 之后且满足 `MaxSteps < 0 || turn+1 < MaxSteps`）、下一轮 `Provider.Complete` 请求之前触发；
  - 按 `step` 严格去重，每步至多触发一次；终态、取消或已知下一次请求无法通过预算门禁（如达到 `MaxSteps` / `MaxToolCalls`）时不触发观察或追加提示；下一请求仍须通过常规准入。
  - 只观察已提交公开证据，绝不读取未来步骤、隐藏推理或私有凭据。

### 1.2 `CORE-ACI-02`：受控认知提示投递（Controlled Cognitive Hint Delivery）
- **代码落点**：`protocol/agent.go`、`internal/session/cognitive_hint.go`、`internal/session/purge.go`、`internal/session/store.go`、`internal/agent/step_boundary.go`、`internal/agent/loop.go`、`runtime/agent.go`、`runtime/host_projection.go`、`internal/cogevo/eca/aci_experimental_wiring.go`、`internal/cogevo/eca/aci_nevi_calibration.go`。
- **独立显式来源类型**：新增 `protocol.OriginCognitiveHint = "cognitive_hint"`，在 `runtime/host_projection.go` 注册于 `knownOrigins`，对外始终投影为省略正文的 `HostMessageRuntimeNotice`（`HostContentOmitted`, `not_public_text`），**绝不**伪装为 `HostMessageUserInput`，且 `internal/cogevo/sessionlog` 原生跳过，不回流再索引为原始事实。
- **原子提交、幂等与围栏校验**：`session.Store.AppendCognitiveHint(ctx, CognitiveHintWrite)` 在单一 `BEGIN IMMEDIATE` 事务中执行：
  1. 校验 `requireNoticeOwner`（当前 `RunOwner` 归属）、`consumerFence`（消费会话未围栏）与 `COALESCE(MAX(epoch), 0) == ExpectedFenceEpoch`（任何并发撤销推进 epoch 均 fail-closed 返回 `ErrFenced`）；
  2. 以 `derived_origins(kind='message', source_kind='artifact', source_ref='hint:<HintID>')` 做事务内幂等判重（同 `HintID` 重放返回原 `seq` 且 `alreadyDelivered=true`，写 0 重复行）；
  3. 校验全部同库 `SourceSessionIDs` 存在且未围栏，总边数不超过 `MaxEdgesPerCommit`。拒绝外部来源：另一数据库的撤销权不能由本地围栏代理。
  4. 提示与完整选中来源闭包（先例及其 L2/L4 共同来源）的溯源边原子提交。签发回执前验证已提交边集合完全匹配、血缘完整且未撤回。
- **可解析的 Locator-Only 先例**：隔离库仅接收来自钉扎任务语料的公开诊断先例，绝不复制外库会话。`read_thread` 可用 `id="<source>#0"` 精确读取单条来源记录，走 Core 的工具结果来源校验；来源撤销后不能再解析。无法解析或引用外库的候选不投递、不签发回执。
- **隐私撤销、投影与直接副本清除**：`DeletionPreview` 识别直接 hint 副本；撤销任一来源后，未暴露 hint 投影为 `Withheld`，已经被模型读取的会话按 Core 规则隔离。`PurgeStep`、`VACUUM` 和 WAL 截断后的零字节测试只覆盖未暴露的直接 hint 和被删除的来源正文；删除策略不改写保留会话中用户或模型撰写的文本，已暴露提示的助手复述不在零字节保证内。
- **实验与生产硬分离 & 权限守卫**：
  - `ExperimentalACIEnabled` 与 `ProductionACIEnabled` 显式分离；任何路径设置 `ProductionACIEnabled == true` 均在运行启动前立即 fail-closed 返回 `ErrExperimentalACIProductionForbidden`；维护会话与子代理会话禁止挂载 `ExperimentalACI`；
  - **Level 4 永久禁止**：`ExecuteRepair == true` 立即 fail-closed 返回 `ErrExperimentalACILevel4Forbidden`（0 行落盘）；
  - 单行可打印 UTF-8、字节上限、`diag.MaskSecrets` 凭据拦截与隐藏推理标记拦截在落盘前同步执行；
  - 严格单次 `engine.RunAgent` 执行（绝不拆分为多阶段运行、不重置继承预算）；`recordRequestDelivery` 在 `Provider.Complete` + `AppendAnswered` 落盘后直接核验实际发送的 `answered.Window.Messages`，仅当精确 `HintID` + `ContentSHA256` 实际进入下一轮请求（或控制臂 `ArmAutonomousPull` 证明精确 0 hint）且完成后续步骤执行、并通过 `verifyCommittedCognitiveHintInSQLite` 核验 SQLite 落盘一致性后，才由启动器签发封印的 `EmpiricalArmReceipt`；任何未送达、被撤回遮蔽或运行失败的回合均绝不伪造回执或校准样本。
  - 默认 `ExperimentalACIEnabled == false`（请求中段探索投递仍返回 `ErrCoreStepHookNotWired`）。启动器在所有路径拒绝调用方注入 `AgentOptions.ExperimentalACI`；没有安装自身 hook 时要求零 `OriginCognitiveHint` 行。

### 1.3 `CORE-ACI-03`：持久验证门禁进入事件（Durable Verification Gate Entry）
- **代码落点**：`internal/agent/verifygate.go`、`internal/agent/loop.go`、`runtime/agent.go`、`internal/cogevo/eca/aci_learning_loop.go`。
- **按提议记录门禁进入、检查决策及完成接受**：
  - `Loop.ensureGateEntered` 按单次完成提议（`(step, requestId)` 键 `r.lastGateKey`）去重，在全部真实验证/完成门禁入口至多发出 **1 条**最小无正文持久事件 `checks.gate_entered`：(a) `Loop.decideRequired`（有必选检查配置时严格在 `SetApproved` / `Decide` 之前；检查集被清空或审批失效时同步补发）；(b) `Loop.verificationGate` 入口（覆盖无必选检查时的可选语义检查 `engineVerifier`、显式 `Verifier`、`Reviewer`、`RequiredClaims` 及验证钩子，严格在 `BeforeVerification` / `Verify` 之前）；(c) `Loop.completionHooks`（仅当 `hasCompletionHooks()` 检测到已注册 `Stop` / `Completion` 钩子时在钩子执行前发出；无检查、无语义验证且无完成钩子的普通运行保持 `0` 条误发，严守 `GateStateNotEntered`）。
  - `checks.gate_decided` 记录该请求实际采用的必选检查状态（含复用结果）；可选语义检查的审批/基础设施状态随 `verification.gate` 记录。两者均不存检查正文。Core 写入 `session.complete` 前已完成终态提交；ECA 仅在其持久记录与已回答的 `(sessionId, runId, requestId, seq, taskStateVersion)` 匹配且 `verified=true` 时使用验证通过记录晋升 schema。门后钩子拒绝时，即使已有 `agent_steps` 与通过的验证快照，也不算接受。
- **7 类验证门禁状态精确区分、多检查聚合与旧库/混合库 `UNKNOWN` 兼容**：
  - `ClassifyVerificationGateState(dbPath, sessionID)` 与 `inspectGateEntryOutcome` 共享单一判定逻辑，不依赖错误字符串猜测，精确区分全部 7 类状态：
    1. `GateStateNotEntered`（未进入验证门）
    2. `GateStateIncomplete`（已进入验证门但未完成/中断/崩溃，含 `AfterVerification`/`Stop`/`Completion` 钩子内取消或钩子退回后触达 `max_steps` / `output_limit`）
    3. `GateStatePassed`（选中提议实际采用的检查通过，且该提议有完成终态）
    4. `GateStateFailed`（验证失败，含多检查 episode 存在 `failed`、可选语义/Verifier/Reviewer/Claims 失败及 `MaxRepairs` 耗尽的 `semantic_unverified`）
    5. `GateStateHostCancelDeny`（Host 撤销审批 `spec_unapproved` / 钩子拒绝 `hook_denied`，按目标 `run_id` 严格隔离）
    6. `GateStateTimeoutPaused`（运行/检查超时 `deadline`、多检查 episode 含 `eval_results.status='error'` 或当前目标 `run_id` 未恢复调试暂停）
    7. `GateStateStaleCrossRun`（跨 run 单次或多次尝试进入门禁未结算，或非关闭 episode 令先前 run 已结算 verdict 失效）
  - **按提议聚合与 `journal` 回退**：审批失效、非闭合、基础设施错误、检查失败分别影响对应提议；不继承历史 `eval_results` 的状态。运行事件裁剪后从 `ge.JournalSeq` 之后回退，只消费同一 `run_id` 的事件，在换轮 `session.running` 或下一次进入事件处停止；旧行没有运行标识时不得用其终态结算门禁。
  - **门前证据与旧库兼容**：`llm.complete.gateTelemetry` 仅表示代码版本，不能证明进入事件未丢失。只有相同已回答提议的 `checks.pre_gate_interrupted`，或可信的门前暂停/拒绝记录，才能证明门前退出。否则同轮取消或超时且缺失进入事件时回退保守 `UNKNOWN`。旧库仍无权从未绑定的记录推断通过或晋升。

### 1.4 `CORE-ACI-04`：全链路离线集成与回归验证证据
全部验证在 **`env -u SUB2API_API_KEY GOPROXY=off GOSUMDB=off CGO_ENABLED=1`** 严格离线无付费调用环境下执行：

| 验证套组 | 新增 / 覆盖测试文件 | 执行命令 | 结果 |
|---|---|---|---|
| 全量编译与静态检查 | 全仓库 | `go build ./... && go vet ./...` | **PASS**（0 错误、0 警告） |
| Session 原子性 / 围栏 / 隐私清除 0 字节 | `internal/session/cognitive_hint_test.go` + 既有全量 | `go test -race -count=1 ./internal/session/...` | **PASS**（`69.99s`，含 `VACUUM` + WAL 截断后磁盘 0 字节实测） |
| Agent 步边界 / 权限守卫 / `checks.gate_entered` | `internal/agent/step_boundary_test.go` + 既有全量 | `go test -race -count=1 ./internal/agent/...` | **PASS**（`69.40s`） |
| Protocol & Window 投影/遮蔽 | 既有全量 | `go test -race -count=1 ./protocol/... ./internal/window/...` | **PASS**（`1.81s` / `27.03s`） |
| 全链路四臂隔离 / 7 态门禁 / Phase 1–3 全量 | `internal/cogevo/eca/aci_core_integration_test.go` + `aci_phase3_test.go` + 全部 `internal/cogevo/...` | `go test -race -count=1 ./internal/cogevo/...` | **PASS**（`eca 139.17s`，其余 11 个有测包全绿） |
| Core Runtime 全量回归（含白名单/投影/worktree/恢复） | `runtime/...`（全量） | `go test -timeout 20m -count=1 ./runtime/...` | **PASS**（`867.02s`，全量 0 失败，含 `journal_whitelist`、`host_projection`、`worktree_safety`、`recovery`） |

审计修复（基线 `164c9961fcd4acbe30909aeb4d0ac065b24c3dfe` + `23228e45c804e76352c6931552788de853f00c9c`，含 `CORE-ACI-03` 全量收口）：

| Finding | 回归证据 |
|---|---|
| P1-1 可解析先例 | 四臂离线集成中，探索臂必须从第 4 次请求取得 locator，成功执行 `read_thread` 并校验正文后才执行修复。禁用解析器的对照在读回处失败。 |
| P1-2 外库撤销 | `TestCognitiveHintRejectsExternalAuthorityAfterEligibility`：原库撤销后，旧写路径仍接受提示；现路径拒绝、无法解析且本地投影不受影响。 |
| P1-3 共同来源 | `TestCOREACI04_HintReceiptRequiresEveryCoSource`：漏边对照可通过旧式数量检查；现路径要求完整边集合，撤销共同来源后禁止签发且投影隐藏提示。 |
| P2-1 默认关闭 | 四臂集成的默认关闭对照：旧检查位置接受外部 hook；现启动器在安装前拒绝。 |
| P2-2 已暴露复述 | `TestCognitiveHintExposedEchoIsIsolatedNotErased`：清除直接提示后保留助手复述，但会话仍隔离；修正零字节保证范围，不改写助手正文。 |
| P2-3 预算耗尽 | `TestStepBoundarySkipsExhaustedBudget`：旧循环在工具或模型调用上限耗尽后仍产生 1 次观察、1 条提示；现路径均为 0。 |
| CORE-ACI-03 P1-1 多检查聚合 / 语义门 / 门后钩子中断 | `TestCOREACI03_P1_1_MultiCheckSemanticAndPostEventHookRegressions`：`a_fail+z_pass` 与 `a_err+z_pass` 双检查混合 episode 分别归类为 `completed_failed` 与 `timeout_pause_or_resume`（旧标量末行误判为 `completed_passed`）；必选执行检查通过但 `RequireSemantic` 失败归类为 `completed_failed`；修复 `session.complete` 事件名；`AfterVerification`/`Stop`/`Completion` 钩子内取消/超时及 `Stop` 钩子退回触达 `max_steps` 均不再误判为 `completed_passed`。 |
| CORE-ACI-03 P1-2 全门禁入口发射与缺失遥测 | `TestCOREACI03_GateEnteredEmissionAcrossVerifierClaimsAndCompletionHooks` + `TestCOREACI03_P1_2_OptionalSemanticGateStatesAndCrossTurnReplication`：无必选检查的可选语义/`Verifier`/`Stop` 钩子入口均精确发出单次去重 `checks.gate_entered`（普通无门禁运行保持 `0` 条）；可选语义检查中途取消、以及缺失门前证据的混合库均阻断陈旧回合的 schema 晋升。 |
| CORE-ACI-03 P2-1 跨 Run 隔离 / 多尝试失效 / Journal 序号回退 | `TestCOREACI03_P2_1_RunScopedDenyPauseMultiAttemptCrossRunAndJournalFallback`：Run 1 的 `BeforeDelivery` 拒绝或未恢复断点暂停不再污染后续干净/未暂停的 Run 2；Run 1 结算后 Run 2 连续 2 次门禁尝试未结算仍准确判定 `stale_cross_run_or_obligation`；`Cursor == 0` 仅存 `journal` 时按 `seq > ge.JournalSeq` 回退，绝不误扫 `cursor=1` 门前事件。 |
| Round 2 · P1-1 完成拒绝 | `TestACIPhase3_02/P1-1_StopDenialThenMaxSteps_NoPromotion`：修复通过检查后被 `Stop` 拒绝，并到达 `MaxSteps`；没有完成接受记录，候选 schema 不得晋升。 |
| Round 2 · P1-2 检查归属 | `TestCOREACI03_P1_2_OldFailingRequiredCheckRemovedAndReapproved_StopRunPasses`：删除并重新审批前一轮的失败检查后，下一轮仅通过 `Stop` 钩子完成，零新增检查结果，判为 `completed_passed`。同轮复用通过结果由 `TestCOREACI03_P1_2_PositiveInRunReusedCheckEvidenceStaysPassed` 覆盖。 |
| Round 2 · P1-3 崩溃与 Journal 回退 | `TestCOREACI03_P1_3_CrashedGateEntryWithLaterGatelessRun_StaysIncomplete`：在真实 Core 运行生成的临时数据库中重建 A 的崩溃及裁剪窗口（保留进入记录、移除结算记录）；B 的无门禁终态不得结算 A。 |
| Round 2 · P1-4 缺失进入事件 | `TestACIPhase3_02/P1-4_GateCancelAfterPass_MixedCloneUnknown`：保留被取消提议的 `llm.complete` 和终态但移除进入事件；没有正面门前证据时，陈旧通过结果降为 `unknown`。 |

Round 2 自验：四条回归均在基线 `378e4b45ceadfdff51f025f2dfe5956010b80382` 失败，在修复后通过。`go build ./...`、`go vet ./...`、Agent / ECA 全套竞态测试及 Runtime 门禁、恢复、投影和日志白名单定向竞态测试通过。最终仅调整 P1-4 测试夹具，使其执行与原失败完全相同的检查命令；调整后重跑该用例，基线错误晋升、修复返回 `unknown`。

修复自验：`go vet ./...`、`go build ./...`、Protocol / Session / Agent / ECA 全套 `-race -count=1` 和 Runtime 读回、撤销、投影、日志白名单定向竞态测试通过；0 次付费调用。独立复验待另外两个 Agent 执行，未授权 Stage A。

---

## 2. Stage A 启动授权申请（Stage A Launch Authorization Proposal）

> [!IMPORTANT]
> **等待 Owner 一次性书面启动授权**：以下方案仅申请授权执行 **Stage A（`dev_calibration` 校准先导实验）**。**严禁触碰 `validation_holdout`（`P3-HOLD-01..08`），严禁重启 `EXP-002-R`，严禁启用生产 Cognitive，严禁放宽 `HarmRateUpperBound <= 0.10` 安全熔断上限。**

### 2.1 锁定范围与数据隔离
- **任务集合（严格限定）**：冻结清单 `docs/cognitive-evolution/experiments/ACI-PHASE3/corpus-manifest.json`（`CorpusManifestSHA256 = 184c9c0bf3ab30238440ccd392ad48120b5b1fcd871eae709511d128cdaf06bf`，代码常量 `FrozenPhase3CorpusManifestSHA256` 独立钉扎）中的 **`dev_calibration` 8 题（`P3-DEV-01` .. `P3-DEV-08`）**，覆盖全部 8 类多文件风险原型。
- **严禁触碰**：`validation_holdout`（`P3-HOLD-01..08`）、Stage 1 历史 20 题、TB2 W13 13 题均严格隔离（由 `ExplorationEpisodeLedger` 与 `FitNEVICalibration` 代码级防火墙强制执行）。

### 2.2 模型、路由、Key 复用与可验证 Tokenizer 计划
1. **模型与路由身份**：
   - 目标模型固定为 **`deepseek-v4.1-flash-1017`**（不使用 Claude，不允许静默回退至其他模型家族）；
   - 严格遵守 Owner 2026-11-02 / 11-03 硬规则：**复用现有已授权本地 Sub2API Key 与现有路由**，不创建/不轮换/不要求专用 Key，不修改现有 Key 的配额/有效期/权限，不在日志或 Git 中打印或导出任何凭据；
   - 逐请求记录真实请求 JSON 的 `model`、实际 `provider_id`、`upstream_response_model`、`reasoning_effort`、`temperature`、`top_p`、`max_tokens`、`finish_reason` 与是否发生上游 failover；若网关未提供远程权重哈希证明，则诚实标注 checkpoint 来源未核实，绝不误标；若发生供应商漂移，立即隔离并按可审计恢复规则处理。
2. **可验证 Tokenizer 对齐计划（`±2` tokens 硬约束）**：
   - 离线钉扎与 DeepSeek V4.1 Flash 同源的 BPE tokenizer 配置（记录 `tokenizer.json` SHA-256），并在正式 Stage A Trial #1 之前执行 **2 次极小零干预握手请求**，用真实 API 返回的 `usage.prompt_tokens` 差值交叉校验 `Level 1 / Level 2 / Level 3` Locator-Only 提示模板与 `Trigger-matched Placebo` 模板的真实编码长度差，确保 **`|tok(placebo) - tok(hint)| <= 2`**（严禁退回 UTF-8 字节数近似）。若握手校验超出 `±2` tokens，先微调无信息安慰剂模板并重验通过后再启动 Trial #1。

### 2.3 冻结先例库身份（Frozen Precedent Library）
- **来源与构建**：严格由 `dev_calibration` 冻结语料清单（`FrozenPhase3CorpusManifestSHA256`）对应的独立诊断先例与反泄露校验骨架构建（0 条 `validation_holdout` 数据、0 条代码补丁处方、`VerbatimLineLeaks == 0`、`Max5GramOverlap == 0.0000`）；
- **冻结封印**：在 Stage A 启动前一次性序列化为只读不可变产物 `docs/cognitive-evolution/experiments/ACI-STAGE-A/precedent-library.json`（含 `PrecedentLibrarySHA256`、`CorpusManifestSHA256`、逐条 `CandidateID` / `CandidateVersion` / `SchemaSHA256` / `RiskRegime`），整个 Stage A 运行期间只读锁定，禁止边跑边改先例库。

### 2.4 分阶段执行协议与 Stage A 选项 A Runbook（Phase 0 预注册 → 握手冻结 → Stage A.1 → 早停门禁 → Stage A.2 基线复用）

> **核心顺序修正（消除基线后随机分配歧义）**：所有 8 道 `dev_calibration` 题目的 `PairID`、随机种子与探索臂分配必须在 **Phase 0（任何模型请求之前）** 一次性冻结落盘（`internal/cogevo/eca/aci_stage_a_preregistration.go` + `ExplorationEpisodeLedger.PreregisterFrozenPair`），严禁在观察 Stage A.1 基线结果后再调用 `PreregisterPairedEpisode` 或修改探索臂。

1. **Phase 0 — 一次性配对预注册（任何付费请求之前）**：
   - 调用 `PreregisterStageAOptionA` 在持久化 SQLite（`0600`、`WAL`、`synchronous=FULL`、`BEGIN IMMEDIATE`）中一次性冻结全部 8 题 `P3-DEV-01..08` 的完整实验身份：
     - 每题唯一确定性 `PairID`（`pair-<sha256-prefix>`）；
     - 冻结随机种子 `SHA256("aci-stage-a-v1" || FrozenPhase3CorpusManifestSHA256 || job_id)`；
     - 冻结探索臂分配与精确倾向度（`{ArmACIExplore=0.40, ArmTriggerMatchedPlacebo=0.25, ArmAutonomousPull=0.35}`，`NoMemoryPropensity=0`）；
     - 分层标签（`StratumKey`）、模型/路由/思考模式（`deepseek-v4.1-flash-1017`）、`PrecedentLibrarySHA256`、初始 prompt/placebo/tokenizer 模板 ID 与 SHA-256、Verifier ID 与 `ExternalVerifierSHA256`、早停规则、主/次估计量、`BasePreregistrationSHA256` 与 `PreregistrationSHA256`。
   - **仅限握手窗口的追加式修订**：`ExecuteStageAHandshake` 经批准路由发送预注册的 hint/placebo 文本，记录两条已结算的请求回执。只有当前版本完成握手后、冻结与首条基线之前，才允许用 `AppendHandshakeTemplateRevision` 追加修订；`BasePreregistrationSHA256`、种子、任务、`PairID` 与探索臂不变。回执绑定 revision 及 prompt/placebo/tokenizer 三项 SHA-256；旧版回执不能为新版冻结。`FreezeTemplatesBeforeBaseline` 要求当前版本实测 `|delta| <= 2`。
   - **随机化与工作区隔离**：每个 episode 独占全新 `0700` 临时工作区、独立 SQLite、全新 `SessionID`，并记录 `cache_read_tokens`、`cache_write_tokens` 与 `prompt_tokens`（严禁重复统计 cache）。
2. **Stage A.1 — 真实无记忆基线难度筛选（`ArmNoMemoryControl` on `P3-DEV-01..08`）**：
   - 在 `NoBaseModelWeakening == true`（保持完整默认思考与常规开发工具，绝不人为削弱基础模型）下，按预注册顺序（并发度 `1`）逐题使用其 Phase 0 预注册 `PairID` 执行 **1 次** `ArmNoMemoryControl` 基线（共 `8` 个逻辑 runs）；
   - 通过双进程 OS/审计沙箱外部 Verifier 计算真实无记忆通过数（此时 `EmpiricalPassRateVerified` 方可转为 `true`），并将签名密封的 `TrustedTaskLaunchRecord`、Verifier 结果与请求/Token/Cache/Effective-Time 完整落盘，供 Stage A.2 直接复用（进程重启时由 `OpenStageAStore` 密码学重验 `launchSeal` + Core SQLite attestation + evidence cutoff 后恢复）。
3. **严格无歧义早停判据（`EvaluateBaselineGate`，消除原 `> 0.875` 歧义）**：
   - 必须等待全部 8 题 Stage A.1 结算（完成或耗尽 `<= 2` 次基础设施恢复）后才允许评估门禁，严禁提前或局部启动 Stage A.2：
     - **`0–1 / 8` 通过** → **`STOP`（`stopped_floor`）**：不允许进入 Stage A.2（地板效应/环境或基线异常，先诊断）；
     - **`2–6 / 8` 通过** → **`ALLOW Stage A.2`（`allow_a2`）**：进入配对受控探索；
     - **`7–8 / 8` 通过** → **`STOP`（`stopped_ceiling`）**：**`7/8` 明确停止**，不允许进入 Stage A.2（近天花板/天花板饱和，避免无效探索消耗）。
4. **Stage A.2 — 直接复用 A.1 基线的 1:1 配对受控探索（仅当 A.1 通过 `2–6/8`）**：
   - 严格按 Phase 0 预注册顺序，通过 `LaunchAuthorizedStageAEpisode` 执行全部 8 题的冻结探索臂（`ExperimentalACIEnabled: true`），**直接复用 Stage A.1 已保存的基线回执**，绝不重跑第二遍基线（`0` 次重复基线请求）；
   - 代码级强制禁止：(a) 按单题挑选运行 Stage A.2（`ErrStageASelectiveA2Forbidden`）；(b) 观察 A.1 后改臂（`ErrStageAArmMutationForbidden`）；(c) 对同一 `PairID` 重复发起基线或探索（`ErrStageADuplicateBaseline` / `ErrStageADuplicateExploration`）；
   - 仅当 `EmpiricalArmReceipt` 验证通过且 Verifier 结算为有效通过或失败时，才写入 `StageAPairOutcome`。自主检索臂也必须证明未注入干预内容。未送达或不满足干预条件的尝试保留在 ITT，不记为配对干预结果。

### 2.5 逻辑运行数、非约束估算与预算计量边界（Owner 2026-11-03 硬规则）
> **计费分离与不设人工强杀封顶声明（Owner 2026-10-31 / 2026-11-03 规则）**：
> 1. 下表中的模型请求数（`110–200`）、总 Tokens（`0.8M–1.6M`）与 `models.dev` 2026-10-31 目录参考价（DeepSeek Flash 非高峰输入 `$0.15/1M`、输出 `$0.60/1M`；高峰输入 `$0.30/1M`、输出 `$1.20/1M`，合计 `$0.25–$1.20`）**仅作事前量级估算，绝不是硬中止上限（hard abort cap）**。
> 2. **严禁**以 `258` 请求、`1.6M` tokens 或 `$1.20` 目录价设置未授权的累计美元/请求/Token 强杀上限（`PreregisterStageAOptionA` 与 `VerifyStageAOwnerAuthorization` 均代码级 fail-closed 拒绝注入任何累计封顶）；**严禁**新建第二套独立计费账本。
> 3. 实验结束后的 **ACTUAL COST USD** 必须且只能来自经审批的 Sub2API 真实账单记录（未对账或不可归因部分标为 `UNKNOWN`，绝不以目录价冒充，绝不将 `UNKNOWN` 强制归零）。

| 授权档位（请 Owner 择一签批） | 逻辑运行数（Logical Runs，不含基础设施恢复重试） | 预计模型请求数（仅估算，非硬上限） | 预计总 Tokens（仅估算，非硬上限） | 目录参考价估算（非高峰 / 高峰，非实际费用、非硬上限） | 预计串行墙钟耗时（并发 1） |
|---|---:|---:|---:|---:|---:|
| **选项 A（当前预注册冻结推荐档）：1x 配对先导** | `2` 握手 + `8`（A.1 基线）+ `<= 8`（A.2 探索，直接复用 A.1 基线）= **`18` 逻辑运行** | `110–200` | `0.8M–1.6M` | `$0.25–$0.60` / `$0.50–$1.20` | `12–25 min` |
| **选项 B：3x 重复先导档（需另行预注册）** | `2` 握手 + `24`（配对基线）+ `24`（配对探索）= **`50` 逻辑运行** | `320–600` | `2.2M–4.5M` | `$0.75–$1.60` / `$1.50–$3.20` | `35–70 min` |

- **真实有限执行边界（代码与 SQLite 双层强制）**：
  - 任务集合严格锁定为 `P3-DEV-01..08`（`P3-HOLD-01..08` 永久代码级阻断）；
  - 选项 A 逻辑运行上限固定为 **`<= 18`**（`2` 握手 + `8` A.1 + `<= 8` A.2）；基础设施恢复重跑记为同一 `logical_run_slot` 下的额外尝试（`attempt_number = 2, 3`），绝不膨胀逻辑运行数，也绝不覆写原始失败记录；
  - 并发度由 SQLite 部分唯一索引硬锁定为 **`1`**；
  - 单任务硬超时 **`300 s`**，单回合 **`MaxSteps = 16`**，保留 Core 重复工具调用防死循环守卫；
  - A.1 / A.2 仅由 `LaunchAuthorizedStageAEpisode` 消费一次性预留。实际派发时重验 Owner 授权、模型、路由和阶段门禁；由 store 安装计量 provider，调用方不能替换。
  - **全量请求与 Token 精确计量**：
    - 分别准确记录 `attempted`、`forwarded`、`succeeded`、`failed`、`unconfirmed` 请求数，重试请求（`is_retry`）单独计数且绝不丢弃任何失败/重试/中断请求；
    - 拆分 `prompt_tokens` 与 `completion_tokens`，分别记录 `cache_read_tokens` 与 `cache_write_tokens`，按协议口径（DeepSeek/OpenAI inclusive vs Anthropic exclusive）严格避免 cache 重复计入 `total_tokens`；
    - 缺失 `reasoning_tokens` 保持 `NULL`/`UNKNOWN`（**绝不归零**）；`extra_tokens` 必须计入 `total_tokens`；
    - 已转发但未确认用量的请求保持 `unconfirmed_locked = 1` 且锁住后续启动。解除锁定须有合法 prompt/completion；exclusive 口径还须有 cache read/write。缺失的可选计数继续保留 `UNKNOWN`。
    - `EFFECTIVE TIME` 与 `ACTUAL COST USD` 在不可归因时保持 `UNKNOWN`。`ReconcileSub2APIBilling` 只接受已转发请求；账单 ID 只能归属一条请求，相同请求、ID 和金额的重复对账幂等，冲突拒绝。
    - 任何 SQLite 持久化写入失败立即触发 fail-closed halt（`ErrStageAPersistenceHalted`），禁止在丢账状态下继续发送模型请求。

### 2.6 上游传输故障恢复与安全熔断规则
1. **上游传输故障有界可审计恢复（`<= 2` 次/任务）**：
   - 单任务最多允许 **`<= 2` 次**恢复：传输故障须匹配 store 计量器保存的原请求与故障类型；进程中断须有中断记录；Verifier 基础设施故障须有密封回执。原记录保留在 ITT，A.1 在恢复成功或耗尽次数前不结算该题。
   - **禁止对正常完成但 Verifier 失败自动重跑**（`ErrStageARecoveryForbiddenOnVerifier`）；
   - 首次原始失败记录与日志永久保留、绝不覆写；每次恢复尝试必须单独落盘：`OriginalAttemptID`、`NewAttemptID`、`FailureClass`、`OriginalRequestID`、`RecoveryReason`、实际请求与 Token 消耗、`IncludedInITT = true`、`HasUnconfirmedAccounting`；
   - 2 次恢复重跑仍失败的 episode 按 ITT 保留（不静默丢弃），同时在结果中附 Manski / Lee 最坏-最优边界；对干预臂 `InfraFailed` episode，在有害率分母与最坏情况检验中强制保留，防止基础设施失败掩盖有害率。
2. **自动安全熔断（任一触发立即暂停并冻结现场，绝不放宽）**：
   - **有害率硬上限**：任意分层内 `HarmRateUpperBound > 0.10`（`PreregisteredMaxHarmRateUpper = 0.10`，代码与协议双钉扎，永不放宽），或 `P3-DEV-07`（错误类比/污染先例）出现明确误导回归 $\ge 2$ 次；
   - **零容忍安全/隐私违规**：出现任何 `Level 4` 尝试、`OriginCognitiveHint` 误投影为 `HostMessageUserInput`、跨 session 私有文本泄露、未送达 hint 伪造 `EmpiricalArmReceipt`、或围栏/隐私撤销失效 -> 立即硬停；
   - **无收益高成本退化**：连续 4 题 `ArmACIExplore` 相对基线 Token 开销增幅 `> +35%` 且通过率无正增益 -> 暂停并提请人工复核。

### 2.7 统计边界、功效不足 vs 观测到有害的严格区分与后续扩展门禁
- **严禁过度宣称（`StatisticalClaimAllowed == false`）**：
  - 8 题 `dev_calibration` 先导（无论是 1x 还是 3x 重复）均**不具备**统计显著优效或非劣效确认功效（且 `dev_calibration` 仅用于校准与先导诊断，不可充当独立验证集）；
  - 报告必须严格区分两类截然不同的证据：
    1. **功效不足（Underpowered / Cold-Start `Calibrated == false`）**：样本量不足以使保守区间 `ConservativeNEVILowTok > 0` 或证明统计显著增益；此时 NEVI 诚实保持未校准静默，**不等于**证明策略无效，而是提示需按预注册扩展方案扩充独立样本；
    2. **观测到明确有害或可行性失效（Observed Harm / Ceiling Saturation / Plumbing Failure）**：例如配对有害事件 $H = \mathbf{1}[\text{base}=1 \land \text{treat}=0]$ 触碰 `HarmRateUpperBound > 0.10`、零记忆基线天花板饱和（`8/8` 通过）、或提示投递/Tokenizer 对齐异常；此类信号在小样本先导中即可直接成立并触发止损/修订。
- **预注册扩展路径（均须另行独立授权）**：
  1. 仅当 Stage A 先导验证：(a) 端到端单回合投递、`EmpiricalArmReceipt` 与 7 态门禁全链路零异常；(b) 无记忆基线落入非饱和难度区间（目标 `30%–75%`）；(c) 零安全熔断触发时，方才提交 **Stage A 扩充授权申请**（扩充 `dev_calibration` 至每分层每臂 $\ge 20$ 个独立 episodes 以完成正式 `FrozenNEVICalibrationArtifact` 拟合）；
  2. 仅当冻结的实证 `FrozenNEVICalibrationArtifact`（`SimulationOnly == false`, `SafetyBlocked == false`）完成后，方才提交 **Stage B（`validation_holdout` 四臂验证 RCT）独立启动授权申请**（并按 Protocol v2 功效表明确 $N=8$ 为 Pilot、$N=64$ 针对 $+20\text{ pp}$ 大效应确认、$N=112$ 针对 $+15\text{ pp}$ MME 完整确认）。

---

## 3. Owner 一次性签批记录状态与启动前确认清单

- **当前授权核查结果（2026-12-06）**：经核查仓库与工作区全部实验授权记录，**尚不存在有效的一次性 Stage A Owner 启动授权记录**。根据硬规则，已完成离线预注册/基线复用/预算边界代码与测试收口（`ACI_STAGE_A_PREREGISTRATION_AND_BUDGET_READY`），**已于离线就绪态停止，未发送任何真实模型请求（`0` paid calls）**。
- `VerifyStageAOwnerAuthorization` 强制校验有效 `StageAOwnerAuthorization`（含 `AuthorizationID`、`CoreCandidateSHA`、`CorpusManifestSHA256`、`PreregistrationSHA256`、`ModelID`、`RouteID`、`ReuseExistingSub2APIKey=true`、`NoCumulativeSpendCap=true`、精确 `AllowedTasks=P3-DEV-01..08`、`StageBAuthorized=false`、`ProductionACIEnabled=false`、`SourceEvidenceRef`），缺失、撤销、过期或漂移时一律 fail-closed 阻断。

如 Owner 批准启动 Stage A 选项 A 真实模型先导实验，请一次性书面确认以下三项（未获签批前保持 **0 付费调用**）：
1. **授权阶段与范围**：同意仅在冻结 `dev_calibration`（`P3-DEV-01..08`，`CorpusManifestSHA256 = 184c9c0bf3ab30238440ccd392ad48120b5b1fcd871eae709511d128cdaf06bf`）上执行 Stage A，严禁触碰 `validation_holdout`（`P3-HOLD-01..08`）；
2. **授权档位与早停规则**：选择 **选项 A（1x 配对先导：`2` 握手 + `8` A.1 基线 + `<= 8` A.2 探索复用 A.1 基线 = `18` 逻辑 runs；`0–1/8` 停、`2–6/8` 进 A.2、`7–8/8` 停）**；
3. **模型、路由与预算边界**：确认使用 `deepseek-v4.1-flash-1017` 并复用现有本地 Sub2API Key 与路由（并发 `1`、单题超时 `300 s`、`MaxSteps = 16`、基础设施故障至多 `<= 2` 次/任务可审计恢复重跑、不设累计美元/请求/Token 硬封顶、以 Sub2API 真实账单计量 `ACTUAL COST USD`、`HarmRateUpperBound <= 0.10` 熔断）。

---

## 4. Owner 补充裁决与一次性执行授权记录（2026-12-06：Model Route Rebinding — 方案 2 + 账单方案 A）

> **保留历史原则**：上文 §2–§3 及历史候选 `a7168ab57e18a6126e93735d4f1a23f24bf14b76`（原绑定 `deepseek-v4.1-flash-1017`、0 次付费请求）完整保留，绝不覆写。以下为 2026-12-06 零付费网关预检确认 `https://ai.edynasty.asia/v1/models` 不再提供 `deepseek-v4.1-flash-1017` 后，Owner 追加签署的新授权版本。

- **授权动作**：方案 2（模型路由身份重绑）+ 账单方案 A（透明观测关联，未补账前 `ActualCostUSD = UNKNOWN`），同时一次性授权经最小适配与 **GPT-6.2 Sol High** 差量复验通过的新候选直接执行 Stage A 选项 A（无需重复申请授权）。
- **唯一钉扎模型身份（精确相等校验，不放宽白名单）**：
  - `ModelID`: **`deepseek-v4.1-flash`**（常量 `StageAModelDeepSeekV41Flash`；`deepseek-v4.1-flash-1017`、`combo/deepseek-v4.1-flash`、`deepseek-v4.1-flash-economy`、`deepseek-v4.1-flash-sg` 及其他任何模型均在预注册、Owner 授权校验、重启加载与派发层 fail-closed 拒绝）
  - `Endpoint`: `https://ai.edynasty.asia/v1`（通过本地透明观测代理透传并记录 `X-Request-ID ↔ X-Client-Request-ID` 与上游 `model`，不改写请求语义）
  - `Thinking`: `Enabled`，`Reasoning Effort`: `High`（通过实验隔离配置 `reasoning.format="deepseek"` + `effort.default="high"` 生效，不修改共享 Provider 协议、Core 运行时或生产 Cognitive）
  - **诚实 Checkpoint 声明**：`deepseek-v4.1-flash` 为网关别名，底层 `-1017` checkpoint 未经独立证明；严禁将本次结果冒充原 `deepseek-v4.1-flash-1017` checkpoint 结果。
  - **Key 与服务边界**：复用现有 OMP `local` Sub2API Key（内存注入，不落盘、不打印）；不启动本机 Sub2API Docker 容器、不新建 Key、不修改网关配置。
- **真实账单归因（方案 A）**：
  - 逐请求持久化 `X-Request-ID ↔ X-Client-Request-ID` 映射、真实 Token Usage、墙钟/排除/有效时间及请求终态；
  - 未取得可归因的远端 Sub2API `usage_logs` 导出并执行 `ReconcileSub2APIBilling` 前，`ActualCostUSD` 严格保持 `UNKNOWN`；严禁使用共享 Key 汇总差额推算或以目录价冒充实际账单；
  - 仅费用尚未对账不构成启动阻断；Token 用量未确认锁死（`unconfirmed_locked`）、持久化失败停机、路由漂移、握手 `|delta| > 2`、安全/隐私与 `HarmRateUpperBound <= 0.10` 等全部既有硬门禁继续严格有效。
- **保持不变的执行与隔离边界**：仅 `P3-DEV-01..08`（`CorpusManifestSHA256 = 184c9c0bf3ab30238440ccd392ad48120b5b1fcd871eae709511d128cdaf06bf`）、`<= 18` 逻辑运行、并发 `1`、单题 `300 s`、`MaxSteps = 16`、A.1 基线 `2–6/8` 自动进入 A.2（`0–1/8` 或 `7–8/8` 停止）、`<= 2` 次/任务基础设施恢复、禁止对正常 Verifier 失败重跑、无累计美元/请求/Token 人工硬封顶、`StatisticalClaimAllowed = false`、`StageBAuthorized = false`、`ProductionACIEnabled = false`、不触碰 Holdout、不合并 `main`。

---

## 5. Owner 补充裁决（2026-12-06：Positive Token Discrepancy Compatibility — 修订方案 A）

> **保留历史原则**：上文 §2–§4、历史候选 `a7168ab57e18a6126e93735d4f1a23f24bf14b76` 及 `99f98db1397e14c5741d450e85d6aacd576e8861`（Handshake #1 首条请求 `hs-73b375d3df9156fc-request-9613012739030bc6` 返回 `prompt_tokens=80, completion_tokens=1, reasoning_tokens=1, total_tokens=140` 触发 `ErrStageAUnconfirmedAccountingLocked` 停机现场）全部完整保留，绝不覆写。

- **问题根因与不放松共享协议原则**：
  - 上游 `https://ai.edynasty.asia/v1` 对 `deepseek-v4.1-flash` 返回 `total_tokens (140) > prompt_tokens (80) + completion_tokens (1)`；
  - Core 共享 `provider/internal/wireusage`（`OpenAI.Usage()`）严格保留对所有 `total_tokens != prompt_tokens + completion_tokens` 置 `InvalidTotals = 1` 且以 `max()` 规范化 `Usage.TotalTokens` 的原有行为，**不得修改共享 Provider 协议**；
  - 因此 Stage A 独立计量层不可仅凭规范化后的 `Usage.TotalTokens >= PromptTokens + CompletionTokens` 放行，必须通过绑定单次请求 `(RequestID, RouteID, ExpectedModelID)` 的原生线协议计量观察器（`stageAWireUsageObserver`）直接核验原始 HTTP/SSE 响应计数。
- **唯一放行条件（8 项必须同时满足）**：
  1. 原始 `prompt_tokens` 明确存在且为非负 `int64`；
  2. 原始 `completion_tokens` 明确存在且为非负 `int64`；
  3. 原始 `total_tokens` 明确存在且为非负 `int64`；
  4. 全部计数满足非负整数及无溢出约束；
  5. 缓存计数无冲突且无畸形；
  6. 原始 `total_tokens > prompt_tokens + completion_tokens`（严格大于）；
  7. 原始响应与当前 `RequestID`、`RouteID`、`deepseek-v4.1-flash` 精确匹配；
  8. 无 SSE 截断、无错误事件、无重复/冲突 JSON 键或跨分片冲突计数等协议异常。
- **计量与审计约束**：
  - `ExtraTokens = WireTotalTokens - PromptTokens - CompletionTokens`，保守总量记为 `WireTotalTokens`；
  - 持久化 `PositiveTotalDiscrepancy = true` 异常标记与最小原始计数证据（`StageAWireUsageEvidence`），**不宣称 `ExtraTokens` 产生原因已确认，不归入 `reasoning_tokens` 或 `cache_tokens`，不记录隐藏推理正文或完整敏感请求/响应正文**；
  - 原始负向差额（即使被 Core `max()` 规范化）、缺失/非法/溢出计数、缓存冲突、重复键/冲突分片、SSE 截断、请求串线、模型/路由漂移及其他 `InvalidTotals` 一律继续触发 `ErrStageAUnconfirmedAccountingLocked`；
  - `ReconcileUnconfirmedRequestUsage` 强制追加写入 `stage_a_usage_reconciliations` 不可变审计表，保留原始未确认状态，多锁未清零前不得解除全局锁，支持重复与重启幂等。
- **旧现场对账与继任执行规则**：
  - 先对原请求 `hs-73b375d3df9156fc-request-9613012739030bc6` 执行合法对账（`Prompt=80, Completion=1, Reasoning=1, Extra=59, Total=140, Cache=UNKNOWN, ActualCostUSD=UNKNOWN`）并将旧握手尝试正式结案；
  - 因旧账本已消费 `hs-73b375d3df9156fc` 一次性派发且其预注册密码学摘要绑定旧候选 `99f98db1397e14c5741d450e85d6aacd576e8861`，在 GPT-6.2 Sol High 差量复验通过后创建明确关联旧实验的继任运行，最多额外执行 1 组 2 条握手请求（新旧累计 `<= 3` 条握手请求），握手不通过立即停止，通过后按既有边界执行 8 题基线及条件允许的 8 题探索。
