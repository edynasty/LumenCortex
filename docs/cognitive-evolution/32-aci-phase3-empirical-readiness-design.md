# 32. ACI Phase 3 — 实证验证准备设计文档（Empirical Validation Readiness Design）

- **文档状态**：`ACI_PHASE3_DESIGN`（0 笔付费调用；不修改 Core 生产执行路径；不重构已冻结的 Phase 1 / Phase 2 ECA 架构）
- **基线提交**：冻结 Phase 2 `ACI_PHASE2_OFFLINE_PIPELINE_READY` @ `a583a21773c9cb0c4d8de7eca2947ff6e886a60a`（Phase 1 基线：`0167e75db707acaf997e6cc1df79a12b1fb24d69`）
- **分支 / 工作区**：`research/cognitive-aci-phase3`
- **日期**：2026-12-05

---

## 0. 目标与边界

ACI Phase 3 从认知架构建设转向**实证验证准备（Empirical Validation Readiness）**，针对 Phase 2 留下的三个研究缺口建立可验证、可审计、零泄露的离线与实证就绪底座，绝不通过伪造观测、放宽门禁或手造经验来“制造就绪”：

1. **ACI-P3-01（真实观测能力验证）**：核查最新 Core 候选与认知研究基线差异，查明 `.lumencortex/lumencortex.db` 2,374 步历史会话全量静默的真实根因，并以未修改的真实 `runtime.Engine` 离线执行验证全部 8 类持久化证据字段覆盖率与最小未来接线契约。
2. **ACI-P3-02（完整离线经验学习闭环）**：证明 `Failure -> Hypothesis -> Disambiguating Probe -> Repair -> Verification -> DiagnosticRepairSchema -> Independent Replication -> L2 Epistemic Revision -> Subsequent Task Transfer` 可**完全从真实 Core SQLite 会话自动形成并迁移**（禁止手工构造 Schema），完整覆盖 8 类正/负/抗干扰/隐私清除机制。
3. **ACI-P3-03（NEVI 冷启动与受控探索校准方案）**：保持 `NEVIModeUncalibratedReal` 生产保守静默默认不变，新增研究专用 `NEVIModeControlledExploration`（生产强阻断、`Calibrated=false`）与严格仅限 `dev_calibration` 划分的 IPW/Hajek 保守区间校准器。
4. **ACI-P3-04（高价值多文件评测语料与反泄露验证）**：构建并冻结 16 题（8 `dev_calibration` + 8 `validation_holdout`）多文件 Python 评测语料，与 Stage 1（20 题）及 TB2 W13（13 题）严格不相交，覆盖全部 8 类问题与风险原型，通过独立外部 Verifier 三向验证与程序化反答案泄露检测。
5. **ACI-P3-05（冻结完整未来四臂评测协议）**：在 `28-aci-future-4arm-evaluation-design.md` 中修复权限层级枚举混写（对齐 `Level 0..4`），完成校准/验证双阶段隔离、统计功效与 MME、安全熔断、缺失数据/基础设施失败处理、Prompt-Cache 隔离、Tokenizer 精确对齐与一次性 Owner 启动授权契约。

**硬边界保持不变**：0 笔付费调用、不重启 EXP-002-R、不修改 Core 生产路径（`internal/agent`、`internal/session`、`internal/toolset`、`internal/knowledge`、`internal/provider`、`runtime/`、`config/`、`protocol/`）、不修改 Desktop、不解除生产阻断项（`EngineID10Wired == false`、`IDEP-P5-1..6`、`CE-11`、`COG-EXPERIENCE-STEP-DEADLOCK`）。

---

## 1. ACI-P3-01：真实 Core 观测能力核查与最小未来接线契约

### 1.1 最新 Core 候选与认知基线差异核查
只读核查 `LumenCortex-Core` 远端与本地分支：
- `origin/main` @ `d0e631d4` 相对 Phase 2 基线 `a583a217` 为 **0 commits ahead**（`a583a217` 已包含 `origin/main` 全部历史）。
- 仅有的更新独立修复分支（`0f88d6a0` DT04-CR-18 scheduler、`612e89c8` child-launch-decision、`d36b6c08` DT04-CR-19 safety-scope）均属于调度/子代理安全范围修复，**不修改** `sessions`、`session_messages`、`journal`、`request_envelopes`、`agent_steps`、`task_states` 或 `VerificationRecord` 的持久化表结构与语义。

### 1.2 历史本地 `.lumencortex/lumencortex.db` 全量静默根因
以严格只读 `immutable=1` 模式审计 `.lumencortex/lumencortex.db`（2026-10-20..22，20 会话，5,855 条消息）：
- `journal` 表仅 1 行：`event = 'session.imported'`，payload 为 `{"plugin":"omp-import","source":"omp","sessions":20}`；
- `journal(event='tool.end') = 0`，`request_envelopes = 0`，`agent_steps = 0`；
- `task_states` 仅 1 行（`reason = 'context_reset'`，`verification = null`）。

**结论**：历史 2,374 步全量静默的直接根因是**数据来源为 OMP 历史导入（`omp-import`）**，而非当前 Core 运行时缺少持久化表。Phase 2 在缺少 `journal.tool.end` / `agent_steps` / `request_envelopes` / `VerificationRecord` 时保持 `UNKNOWN` 与 100% 静默属于完全正确的 fail-closed 行为。

### 1.3 未修改 Core `runtime.Engine` 实测持久化契约（两项关键发现）
通过 `eca_test`（外部测试包，零依赖环）直接调用未修改的 `runtime.Open` + `ProviderFactory`（离线脚本化 Provider）+ `ApproveChecks` + `RunAgent`，实测确认：
1. **默认即可原生持久化的权威表**：`sessions`、`session_messages`（含结构化 JSON `tool_calls[].arguments`）、`journal(tool.end)`（记录每步真实工具成败与退出状态）、`request_envelopes(state='answered', answered_seq)`、`agent_steps(projection.requestId, toolCalls, taskStateVersion)` 与 `task_states`。
2. **发现 A — `VerificationRecord` 的 Opt-In 激活条件**（见 `internal/agent/verifygate.go:254-265`、`runtime/verification.go:380`、`runtime/eval_scenarios_owner44_test.go:71-84`）：
   - 当配置仅包含 `kind: "test"` 且 `VerificationOptions.RequireSemantic == false`（或 `Verification == nil`）时，Core 走既有 completion path：通过时不写 `VerificationRecord`（仅在失败时经 `requiredCheckRepair` 写失败记录），因此历史/默认运行下 `VerifyPassed` 保持诚实 `UNKNOWN`；
   - 当配置了经用户/宿主审批的 `kind: "semantic"` 检查（显式声明 `"files": []` 或绑定文件）**且** `AgentOptions.Verification = &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 2}` 时，未修改 Core `runtime.Engine` 会在候选完成步执行真实检查，将权威 `VerificationRecord(status="passed"|"failed")` 持久化到 `task_states` 并经 `agent_steps.taskStateVersion` 与 `request_envelopes` 因果绑定至精确步号。
3. **发现 B — 真实 Core 工具名与 `BudgetKnown` 边界**：
   - Core 真实文件编辑工具为 `replace_in_file` / `write_file` / `apply_patch` / `edit_lines` / `edit_go`（结构化 JSON 参数）；
   - `BudgetKnown` 在无真实外部计费/预算上限注入时保持 `0/N`（100% `UNAVAILABLE`），与 Phase 2 诚实三态契约一致。

### 1.4 最小未来 Core / Runner Live-Wiring 契约（Phase 3 严禁修改 Core，仅冻结最小接口需求）
当前 `EngineID10Wired == false`。未来经 Owner 单独授权启动 Stage A / Stage B 在线实证实验前，仅需在既有 `exp002r-runner` / `runtime.Engine` 边界补齐以下**最小只读步边界契约**（严禁侵入认知推理，严禁越权写状态）：
1. **Read-Only Step-Boundary Observer / Hook**：在每次 `agent_steps` + `task_states` 提交之后（下一轮模型请求之前），向外部受控评估器提供 `(sessionID, committedSeq, committedStepIndex, snapshotDBPath)`；
2. **受控消息注入通道（仅限研究评估 Runner）**：当且仅当 ACI 控制器（或 Arm 4 Shadow Twin）在已提交证据上返回 `NEED_DISAMBIGUATION`（`Level 2`）或 `SUGGEST_PRECEDENT`（`Level 1/3`）时，允许评估 Runner 在下一轮请求前以独立、可审计、明确标记 origin 的用户/元提示信封追加 Locator-Only 提示，同时原样持久化进 `session_messages` 与暴露审计日志；
3. **强制开启语义校验配置**：在评估 Runner 中为每个任务工作区注册并审批对应的外部 `kind: "semantic"` 检查及 `VerificationOptions{RequireSemantic: true}`，确保每次完成/失败都产生权威 `VerificationRecord`。

---

## 2. ACI-P3-02：完整离线经验学习闭环设计（`aci_learning_loop.go`）

核心实现位于 `internal/cogevo/eca/aci_learning_loop.go`：

1. **观测覆盖度量化（`MeasurePublicSessionObservability`）**：对任意经 `LoadPublicSessionRecordsFromSQLite` 读取的真实会话，统计全部 12 项 `ACIStepEvidenceAudit` 字段与 5 项三态标志（`progress`/`failure`/`verify_ran`/`verify_passed`/`verify_improved`）的精确 `Observed` / `Unknown` / `Unavailable` 计数与底层表存在标记；结构化参数统计严格要求 `RawArgs` 解析为 JSON 对象（拒绝 `[]` 等非对象 JSON）。
2. **真实 SQLite 经验形成（`LearnSchemaFromPublicSession(rec, opts)`）**：
   - **禁止外部游离步序列**：不再接受调用方传入的外部 `steps`，改为内部直接由 `ConvertPublicSessionToACISteps(rec)` 派生，防止用会话 A 的通过步背书未验证的会话 B；
   - **终态权威验证与后置变更失效门禁**：按序追踪已提交权威 `VerificationRecord(status="passed")`，任何发生在验证之后的 `EditActionDelta > 0` / `VerifyPassedState == ObsFalse` / 领域失败或变更工具调用均立即作废先前通过状态（返回 `ErrLearningUnverified`）；
   - **因果有界对比轨迹提取**：仅在 `Seq <= verifyStepSeq` 的已提交工具调用前缀上运行 `ExtractContrastiveEpisode`，并拒绝 `ResolveIdx` 之后再出现的未验证变更，无有效对比轨迹返回 `ErrLearningNoContrastiveEpisode`；
   - **可泛化性门禁**：`RequireDisambiguatingProbe == true` 时，若会话虽局部通过验证但未执行结构化只读消歧探针（`ProbeIdx < 0` 或无结构化 JSON 对象 `RawArgs`），拒绝形成通用 Schema（`ErrLearningNonGeneralizableNoProbe`）；
   - **真实 L4 Schema 合成与前置条件校验**：调用 `SynthesizeSchema(ep)` 并校验 `schema.Validate()`；调用方显式提供的 `Preconditions` 必须逐条通过 `knowledge.Validate()` 并深拷贝，未提供时仅从 `Outcome == monitor.OK` 的成功只读调用 `RawArgs.path` 派生有界（`1..3`）`knowledge.AssertFileExists` 断言（失败读绝不生成 `present` 断言），完整保留源会话及 `ProvenanceSources` 闭包；
   - **单次验证不直接升级**：新形成的先例严格保持 `SchemaCandidate`、`VerificationPassCount == 1`、`CrossScopeRevalidated == false`。
3. **独立复现、反例 L2 认知修订与策略迁移（`ReplicateLearnedPrecedent(ctx, artifact, repRec, req)`）**：
   - **内部派生 + 全闭包独立性 + 可选 SnapshotWorld 授权**：内部由 `repRec` 派生步骤，合并 `SessionID + Session.ProvenanceSources` 全来源闭包；传入 `req.SnapshotWorld` 时先对原先例与复现会话的传递派生闭包完成快照与暴露授权检查（任一源已被围栏/撤回则立即返回 `ErrReplicationProvenanceInvalid`，零状态变更）；任何来源闭包或谱系重叠均返回 `ErrReplicationNotIndependent`；
   - **严格因果四步链**：强制按序验证 `匹配领域失败 (failSeq) -> 修复前匹配的成功只读探针 (failSeq < probeSeq < firstRepairSeq，且匹配探针工具与结构化路径) -> 修复编辑 (firstRepairSeq..lastMutatingSeq) -> 修复后权威裁决 (verifySeq >= lastMutatingSeq)`：
     - 无匹配领域失败 -> 返回 `unrelated_no_matching_failure`（零升级、零冲突）；
     - 探针线索不匹配（`ProbeMatched == false`）-> 返回 `inapplicable_probe_mismatch`（零升级、零冲突，不污染原 Schema）；
     - 探针匹配且已编辑但缺少修复后权威验证或失败证据 -> 返回 `verdictStatus = "unknown"`（严格区分 `UNKNOWN` 与 `FAILED`，零升级、零 L2 冲突）；
     - 探针匹配、已编辑且修复后权威验证通过（仅当原状态为 `SchemaCandidate`/`SchemaValidated`）-> 推进 `VerificationPassCount`、发布完整复现来源闭包，仅在独立跨作用域复现后设置 `CrossScopeRevalidated = true`；
     - 探针匹配、已编辑且修复后出现权威失败（`VerifyPassedState == ObsFalse` 或修复后领域失败）-> 记录反例、写入 `AvoidWhen`、将 `Schema.State` 转为 `SchemaNeedsRevision`，并向 `L2 EpistemicGraph` 写入带完整来源闭包的竞争反向项（`Polarity = -1`）；即使 Schema 已处于 `SchemaNeedsRevision`，后续新反例仍继续完成探针归因、追加新 `AvoidWhen` 与新 L2 冲突项；
   - **真实隐私撤回与清除**：调用 Core 真实 `session.Store.BeginPrivacyDeletion` + `PurgeStep` 后，`SQLiteSnapshotWorld` 实时拦截对已撤回源的复现与检索，同一目标任务输出与零先例对照管线**逐字节一致的 `ReportSHA256`**（严格无干扰）。

---

## 3. ACI-P3-03：NEVI 冷启动与受控探索校准设计（`aci_nevi_calibration.go`）

核心实现位于 `internal/cogevo/eca/aci_nevi_calibration.go`：

1. **生产默认不变**：`NEVIModeUncalibratedReal` 在无有效校准数据时继续严格保守静默（`ReasonNEVIUnknownOrInsufficient`），**绝不**通过降低阈值或硬编码乐观先验绕过门禁。
2. **研究专用受控探索模式（`NEVIModeControlledExploration`）**：
   - **硬生产防火墙与 Manifest 划分校验**：`ProductionMode == true`、非 `dev_calibration` 划分、或 `taskID` 不在经 SHA-256 校验的 `Phase3CorpusManifest` `dev_calibration` 列表中时立即 fail-closed 拒绝；禁止中途分配 `ArmNoMemoryControl`（`NoMemoryPropensity` 必须为 `0`）；
   - **真实全链路后置门禁**：`EvaluateControlledExplorationOpportunity` 直接在函数内部以强制 `NEVIModeUncalibratedReal` 执行真实 `RunGroundedSessionPipeline`，并绑定到精确评估通过的候选对象及其 `CandidateContentSHA256`（不信任调用方合成的 `GroundedStepResult` 或可替换候选）；**仅当**全部硬门禁通过且**唯一**阻断点为 `ReasonNEVIUnknownOrInsufficient` 时才进入探索分配；
   - **Episode 级预注册锁臂随机化**：按 `(RandomizationSeed, SplitID, TaskID, SessionID, StratumKey)` 的确定性 SHA-256 哈希在 `{ArmACIExplore=0.40, ArmTriggerMatchedPlacebo=0.25, ArmAutonomousPull=0.35}` 间做 **episode 级锁臂**（同一会话的多步机会永不中途切换实验臂）。
3. **严格 Split 防火墙、显式配对有害率与保守 IPW/Hajek 校准器（`FitNEVICalibration`）**：
   - 校验配置全部参数有限且合法（含 `MaxAllowedHarmRateUpper = 0.10` 与文档 `28`/`33` 严格一致，拒绝 `NaN`/`Inf`）；
   - 拒绝任何非 `dev_calibration` 划分（含伪标为 dev 的 `P3-HOLD-*` / `S1-*` 任务 ID）、拒绝按 `(TaskID, SessionID)` 重复的 episode（彻底阻断步级伪重复与多臂复用）、并逐条复核每条记录的 `(AssignedArm, Propensity)` 与预注册种子一致；
   - 样本量（独立 episode 数）不足冷启动阈值（`MinSamplesPerArmPerStratum = 20`）时保持 `Calibrated = false`；
   - 采用 episode 级 Hajek IPW + **Kish 有效样本量（ESS）** + **正确加权两样本 Hoeffding 差值下界** $\sqrt{\frac{1}{2}\ln(2/\alpha)(\sum w_{t,i}^2 + \sum w_{c,j}^2)}$（绝不人为乘 `0.5` 缩窄）计算 `PassLiftInterval`；
   - 单独对显式配对有害事件 $H = \mathbf{1}[\text{BaselinePassed} \land \neg\text{VerifierPassed}]$ 估计 `HarmRatePoint` 与单侧保守上界 `HarmRateUpperBound`（缺少配对 `BaselinePassed` 时置 `HarmIdentifiable = false`、`HarmRateUpperBound = 1.0`、`SafetyBlocked = true`）；**即使净通过率增益为正**，只要 `HarmRateUpperBound > 0.10` 仍强制置 `SafetyBlocked = true`；
   - 通过摘要钉扎的 `ConvertArtifactStratumToNEVIInput(art, expectedDigest, stratumKey, vTaskTokens)` 转换 NEVI 输入，先验 `VerifyCalibrationArtifactHash` + 精确摘要匹配 + `Calibrated && HarmIdentifiable && !SafetyBlocked`，并消除 `FalseMatchRisk` 对负向 `PassLift` 的重复扣除（保证 `EvaluateACINEVI(in).NetLow == ConservativeNEVILowTok`）。

---

## 4. ACI-P3-04：高价值多文件评测语料与反泄露设计（`aci_p3_corpus.go`）

核心实现位于 `internal/cogevo/eca/aci_p3_corpus.go`，冻结清单位于 `docs/cognitive-evolution/experiments/ACI-PHASE3/corpus-manifest.json`：

- **规模与划分**：16 道独立多文件 Python 任务（每题 3–4 个真实交互模块文件），严格拆分为 8 题 `dev_calibration`（`P3-DEV-01..08`）与 8 题 `validation_holdout`（`P3-HOLD-01..08`），各覆盖全部 8 类问题/风险原型。
- **三重不相交验证（`VerifyCorpusDisjointness`）**：与 Stage 1（20 题）不相交、与 TB2 W13（13 题）不相交、且 `dev_calibration` 与 `validation_holdout` 之间源码模块与测试文件 0 重叠。
- **独立外部沙箱 Verifier 与全载荷摘要封印（`VerifyPhase3TaskWithExternalVerifier` / `VerifyTaskPayloadDigests`）**：每题 Verifier 运行在工作区外独立沙箱化 `python3 -I -B` 中（`sys.addaudithook` 阻断网络、子进程/FFI 与工作区外写/删、强制干净相对路径防 `../` 逃逸、64 KiB 有界输出、进程组超时强杀，哨兵退出码 `42` 严格区分领域断言失败与 `99`/超时/信号等基础设施异常）；`VerifyCorpusManifestHash` 逐字节校验 `InitialFiles`、`GoodPatchFiles`、`CheatOrWrongPatchFiles`、`ExternalVerifierCode` 与全部先例草稿摘要，确保载荷无法在摘要不变的情况下被篡改。
- **双层反答案泄露检测（`VerifyPrecedentAntiLeakage` + 语义审阅）**：对每题非空先例草稿执行：
  - 程序化词法检测：与 `GoodPatch` 及 `VerifierScript` 的逐行精确匹配泄露数 `VerbatimLineLeaks == 0`，词级 5-gram 包含率 `MaxFiveGramOverlap <= 0.15`（实际全集 `0.0000`）；
  - 人工语义反泄露审阅：确保所有先例仅提供可迁移的诊断不变量与排查方向，不直接给出目标题的算法修复处方（Round 2 已收紧 `P3-DEV-03` 为纯诊断框架）。
- **诚实标记**：`EmpiricalPassRateVerified = false`、`AllowPaidNetwork = false`、`NoBaseModelWeakening = true`（`30%–75%` 仅标注为开发集筛选目标，绝不宣称已实测达成）。
