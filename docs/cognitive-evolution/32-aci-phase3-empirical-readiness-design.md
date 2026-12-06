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

1. **观测覆盖度量化（`MeasurePublicSessionObservability`）**：对任意经 `LoadPublicSessionRecordsFromSQLite` 读取的真实会话，统计全部 12 项 `ACIStepEvidenceAudit` 字段与 5 项三态标志（`progress`/`failure`/`verify_ran`/`verify_passed`/`verify_improved`）的精确 `Observed` / `Unknown` / `Unavailable` 计数与底层表存在标记；结构化参数统计通过逐 token JSON 解析器（`decodeStrictJSONObjectNoDupKeys`）严格要求 `RawArgs` 为**无重复键**的 JSON 对象（拒绝 `[]` 与重复键 JSON）。
2. **真实 SQLite 经验形成（`LearnSchemaFromPublicSession(rec, opts)`）**：
   - **禁止外部游离步序列**：不再接受调用方传入的外部 `steps`，改为内部直接由 `ConvertPublicSessionToACISteps(rec)` 派生，防止用会话 A 的通过步背书未验证的会话 B；
   - **终态权威验证与后置变更失效门禁**：按序追踪已提交权威 `VerificationRecord(status="passed")`，任何发生在验证之后的 `EditActionDelta > 0` / `VerifyPassedState == ObsFalse` / 领域失败或变更工具调用均立即作废先前通过状态（返回 `ErrLearningUnverified`）；
   - **因果有界对比轨迹提取**：仅在 `Seq <= verifyStepSeq` 的已提交工具调用前缀上运行 `ExtractContrastiveEpisode`，并拒绝 `ResolveIdx` 之后再出现的未验证变更，无有效对比轨迹返回 `ErrLearningNoContrastiveEpisode`；同时提取已成功修改的 `OriginRepairPaths` 与原始失败命令 `OriginFailureCommand` 供复现阶段绑定核验；
   - **可泛化性门禁**：`RequireDisambiguatingProbe == true` 时，若会话虽局部通过验证但未执行结构化只读消歧探针（`ProbeIdx < 0` 或无无重复键 JSON 对象 `RawArgs`），拒绝形成通用 Schema（`ErrLearningNonGeneralizableNoProbe`）；
   - **真实 L4 Schema 合成与前置条件校验**：调用 `SynthesizeSchema(ep)` 并校验 `schema.Validate()`；调用方显式提供的 `Preconditions` 必须逐条通过 `knowledge.Validate()` 并深拷贝，未提供时仅从**首次修复编辑之前**且 `Outcome == monitor.OK` 的成功只读调用（`readProbeTools`）`RawArgs.path` 派生有界（`1..3`）`knowledge.AssertFileExists` 断言（失败读、新建 `write_file` 及修复后读取绝不生成 `present` 断言），完整保留源会话及 `ProvenanceSources` 闭包；
   - **单次验证不直接升级**：新形成的先例严格保持 `SchemaCandidate`、`VerificationPassCount == 1`、`CrossScopeRevalidated == false`。
3. **独立复现、反例 L2 认知修订与策略迁移（`ReplicateLearnedPrecedent(ctx, artifact, repRec, req)`）**：
   - **强制 SnapshotWorld 溯源授权 + 多库路由 + 全闭包独立性**：内部由 `repRec` 派生步骤，合并 `SessionID + Session.ProvenanceSources` 全来源闭包；`req.SnapshotWorld` 为**强制项**（传入 `nil` 直接 fail-closed 返回 `ErrReplicationProvenanceInvalid`，并提供 `RoutedSQLiteSnapshotWorld` 支持跨多 SQLite 会话库检查：扫描全部已配置 DB 构建跨库传递祖先与围栏闭包、在路由 DB 的 `sessions` 表中核验每个来源会话的真实行存在性以拒绝伪造/缺失会话 ID、并将全部 DB 代次、围栏集合、全量 `derived_origins`/`session_relations` 溯源边及会话路由映射统一哈希为复合 64-bit `FenceEpoch`，确保 `AcquireSnapshot -> ValidateExposure` 期间任意围栏代次推进、新增 `session_relations`/`derived_origins` 边或路由变化均以 `ErrSnapshotStale` 失败）；任何来源闭包或谱系重叠均返回 `ErrReplicationNotIndependent`；
   - **严格因果四步链与目标/义务绑定**：强制按序验证 `匹配领域失败 (failSeq) -> 修复前匹配的成功只读探针 (failSeq < probeSeq < firstRepairSeq，且匹配探针工具与结构化路径) -> 命中学习目标路径的成功修复编辑 (Outcome == monitor.OK 且目标命中 OriginRepairPaths/expectedProbePath) -> 绑定同一失败义务的修复后权威裁决 (verifySeq >= lastMutatingSeq)`：
     - 无匹配领域失败 -> 返回 `unrelated_no_matching_failure`（零升级、零冲突）；
     - 探针线索不匹配（`ProbeMatched == false`）-> 返回 `inapplicable_probe_mismatch`（零升级、零冲突，不污染原 Schema）；
     - 仅编辑无关文件（如 `notes.py`）或修复失败 -> `repairAttempted = false`，返回 `verdictStatus = "unknown"`（零升级、零冲突）；
     - 探针匹配且已成功编辑目标文件，但缺少修复后权威验证（或虽有语义通过却未在最后一次编辑后重跑并通过 `requiredRecheckCmd`，且若最后一次编辑后对 `requiredRecheckCmd` 进行了多次重跑，以**最新一次**重跑结果为准——无编辑介入的后续通过重跑可覆盖先前的瞬态失败），或仅出现与学习失败签名/原失败义务命令无关的后置领域错误或无关失败 `VerificationRecord` -> 返回 `verdictStatus = "unknown"`（严格区分 `UNKNOWN` 与 `FAILED`，零升级、零虚假 L2 冲突）；
     - 探针匹配、已成功编辑目标文件、在最后一次编辑后重跑且**最新一次**执行通过同一失败义务命令且权威 `VerificationRecord == passed`（仅当原状态为 `SchemaCandidate`/`SchemaValidated`，且同样经 `laterUnboundOrUnapprovedGateDecision` 校验无更晚未审批/未执行检查或同运行未结算完成提案取消/超时，防止 Turn 1 通过后宿主撤销审批或 Turn 2 在完成门禁检查执行中被取消仍凭旧通过误升级 Schema；通过 `unsettledCompletionProposalsByRun` + `hasSameRunInterruptedCompletionGateProposal` 将 `verdictSeq` 之后未完成 `recordStep` 的纯文本完成提案按 `request_envelopes.run_id`/`step` 严格绑定到同一运行，并仅读取 Core `journalPayloadStrings` 白名单持久化字段与未裁剪的 `sessions.error_json`：模型调用期取消、跨运行 `semantic_unverified`/`output_limit` 退出、暂停于 `BeforeDelivery`/`AfterModelCall` 断点未恢复即取消（`debug.agent.state`）、或被 `BeforeDelivery` 钩子拒绝（`hook.BeforeDelivery(decision='deny')` / `sessions.error_json`）均保留先前有效裁决；而在 Phase 3 零 Core 生产改动边界下，由于未修改 Core 不落盘独立 `checks.gate_entered` 持久事件且裁剪 `runtime_events` 字符串 `error`，**凡同一运行已提交未结算纯文本完成提案且在无持久预交付暂停/拒绝记录下以 `cancelled`/`deadline` 退出（含门禁首检查中途取消或非安全 `AfterModelCall` 钩子等待取消），经 Owner 拍板一律保守 fail-closed 降级为 `unknown`（零误升级、零误记反例）**，将独立 `(run_id, step)` `checks.gate_entered` 持久事件登记至未来独立 Core PR）-> 推进 `VerificationPassCount`、发布完整复现来源闭包，仅在独立跨作用域复现后设置 `CrossScopeRevalidated = true`；
     - 探针匹配、已成功编辑目标文件且修复后出现绑定同一失败签名/义务的权威 `VerificationRecord == failed`（按尝试顺序归约，且**仅当更晚门禁决策绑定到同一义务或最新提交门禁决策无法绑定检查执行时才清除先前失败**：当学习到的失败义务存在精确命令 `requiredRecheckCmd` 时，只读读取 Core 持久化的顶层运行时门禁 `eval_results((work_unit_id IS NULL OR work_unit_id = '') AND provenance='runtime')`——**绝不在 SQL 中预过滤 `episode_status='closed'`**，按 `seq ASC` **严格仅追踪匹配该命令或其对应 `check_id` 的行状态与 `episode_status`**，经 `artifacts(kind='log')` 首行结构化命令头 `"$ <spec.Command>"`（严格排除工作单元检查及第 2 行起 stdout/stderr 诊断文本）与编辑后 `requiredRecheckCmd` 工具调用按因果时间戳比对：仅该被匹配义务最新行 `episode_status='closed'` 的 `status='failed'` 覆盖先前的工具通过并记录反例与 L2 冲突；同义务更晚出现的 `status='error'`（如门禁超时）、`spec_unapproved` 或非关闭状态（如 `scope_changed`/`interrupted`/`open`）均严格区别于领域失败并清除先前失败、保持 `UNKNOWN`，**绝不**制造反例或 L2 冲突，也不误判为通过，而无关检查在独立关闭或非关闭（`scope_changed`）episode 中均**绝不**擦除已绑定的精确命令反例；当无精确命令 `requiredRecheckCmd == ""` 时，`inspectCurrentGateAttemptEvalRows` 仅记录日志实际匹配学习失败签名的精确 `failedCheckIDs`，终态 `boundChecksSupersededInEvalResults` **严格按 `failedCheckIDs` 校验**（仅当该被绑定检查自身进入非关闭/非失败状态时才清除，绝不因后续关闭或 `scope_changed` episode 中仅包含无关超时检查而擦除有效无命令反例）；同时 `laterUnboundOrUnapprovedGateDecision` 对**通过与失败双向裁决**对称核查 Core 持久化的 `sessions.error_json`、`journal(checks.blocked_final, session.failed)` 以及按 `request_envelopes.run_id` 严格同运行绑定的 `runtime_events`（`hasSameRunInterruptedCompletionGateProposal`），若在 Turn 1 裁决后出现宿主撤销检查审批导致的 `spec_unapproved`、无对应 `eval_results` 行的未执行检查门禁决策、或**同一运行**在提交未结算完成提案后无持久预交付暂停/拒绝记录地以 `cancelled`/`deadline` 退出（Owner 拍板的零 Core 修改 fail-closed 契约），一律清除旧通过/旧失败并返回 `UNKNOWN`；反之，暂停于 `BeforeDelivery` 断点未恢复取消、模型调用期取消以及不同运行的 `semantic_unverified`/`output_limit` 退出绝不跨运行误配对或擦除既有合法通过/反例；反之无关门禁检查首行命令不匹配，绝不因抛出同名异常类或在诊断输出中提及 `requiredRecheckCmd` 而覆盖通过结论；且仅核查最新一次尝试 `Attempts[len-1]`，绝不回溯历史过时尝试）或匹配同一失败签名的修复后领域失败（同样可被后续无编辑介入且无更晚同命令门禁失败的 `requiredRecheckCmd` 通过重跑覆盖） -> 记录反例、写入 `AvoidWhen`、将 `Schema.State` 转为 `SchemaNeedsRevision`，并向 `L2 EpistemicGraph` 写入带完整来源闭包的竞争反向项（`Polarity = -1`）；即使 Schema 已处于 `SchemaNeedsRevision`，后续新反例仍继续完成探针归因、追加新 `AvoidWhen` 与新 L2 冲突项；
   - **真实隐私撤回与清除**：调用 Core 真实 `session.Store.BeginPrivacyDeletion` + `PurgeStep` 后，`SQLiteSnapshotWorld` / `RoutedSQLiteSnapshotWorld` 实时拦截对已撤回源的复现与检索，同一目标任务输出与零先例对照管线**逐字节一致的 `ReportSHA256`**（严格无干扰）。

---

## 3. ACI-P3-03：NEVI 冷启动与受控探索校准设计（`aci_nevi_calibration.go`）

核心实现位于 `internal/cogevo/eca/aci_nevi_calibration.go`：

1. **生产默认不变**：`NEVIModeUncalibratedReal` 在无有效校准数据时继续严格保守静默（`ReasonNEVIUnknownOrInsufficient`），**绝不**通过降低阈值或硬编码乐观先验绕过门禁。
2. **研究专用受控探索模式（`NEVIModeControlledExploration`）与不可变注册账本（`ExplorationEpisodeLedger`）**：
   - **受信任启动边界、会话级 SQLite 证明与实证/仿真隔离**：`NewExplorationEpisodeLedger(cfg, manifest, expectedManifestSHA256)` 与 `NewOfflineSimulationEpisodeLedger(...)` 均钉扎至独立常量 `FrozenPhase3CorpusManifestSHA256` 并生成不可导出的 32 字节私密封印密钥，但**严格分离实证与仿真账本**：
     - 实证账本仅允许经 `LaunchAndRegisterDevEpisode(ctx, DevEpisodeLaunchOptions)` 启动注册：受信任启动器在 `sync.Mutex` 锁保护下先对可选预注册 `PairID` 执行**启动前原子槽位预占**（`BaselineReserved`/`ExploreReserved`，失败自动释放，阻断并发双启动竞态覆写），校验可选调用方 `StateDir` 无既有 `lumencortex.db*` 及可选 `WorkspaceDir` 与钉扎 `dev_calibration` 题目 `InitialFileSHA256` 一致，随后在启动器私有 `0700` 隔离运行根目录（`materializeIsolatedDevRunDirs`）内同时创建私有隔离工作区 `ws/` 与私有运行时状态目录 `state/`（运行期间**绝不**将实时 SQLite 或工作区绑定写入调用方目录，且在 Verifier 封印完成前不释放路径；说明：在单用户本地开发信任边界内，该设计结合下述逐文件变更归因校验防范共享目录串改与未归因外部修改，而面向同 UID 恶意进程的 OS/容器级隔离属于未来 Stage A/B Harbor 容器运行器职责）；配对基线须先经 `PreregisterPairedEpisode(taskID, stratumKey)` 在任一结果产生前预注册唯一 1:1 `PairID`（每对最多绑定 1 个 `BaselineControl` 与 1 个探索会话，阻断事后以失败基线替换通过基线或跨治疗复用同一基线）；随后在 `NewSession`/`RunAgent` **之前**预分配 `(AssignedArm, Propensity, IsBaselineControl)`，连同 `PairID` 与私密 128-bit `LaunchNonce` + keyed `Attestation`（`att-v5`）写入 Core `sessions.metadata_json` 并严格执行**单回合运行**；**诚实的核心钩子门禁（`ErrCoreStepHookNotWired`）**：由于 Phase 3 严禁改动 Core 生产包（`EngineID10Wired == false`），若以普通 `AgentOptions.Input` 投递跨会话定位器会丢失 Core `session_messages` 来源血缘与隐私撤回边，且分阶段重启 `RunAgent` 会重置继承的 profile/全局 Core 预算上限，因此调用 `LaunchAndRegisterDevEpisode` 时凡设置 `ExplorationPipelineConfig != nil || EligibleStepIndex > 0` 均确定性 fail-closed 返回 `ErrCoreStepHookNotWired`（同时包装 `ErrCalibrationSplitContamination`），而纯投影契约 `BuildControlledExplorationPayload`（严格仅发射经控制字符/空白校验的 `cand.Locator.Canonical()`，绝不拼入 `CandidateID`/`CandidateVersion`/换行；`ArmAutonomousPull` 返回空串）与 `EmpiricalArmReceipt` 校验门禁保留给未来独立授权的 Core 类型化来源绑定步边界钩子 PR（未接入前实证 `BuildEmpiricalOutcomeRecord` 与 `FitNEVICalibration` 继续 fail-closed 拒绝无 Core 签发 `EmpiricalArmReceipt` 的会话）；运行结束后在私有工作区内捕获最终文件快照并执行双进程 Seatbelt 外部 Verifier 封印 `FinalFilesSHA256`/`VerifierPassed`/`VerifierInfraFailed`，同时由 `verifyWorkspaceMutationsAttributedToSession` **直接查询 Core 持久化 SQLite `derived_origins` 表的已提交因果封印文件溯源边（`kind = 'file'` 关联 `kind = 'execution'`，完全不再解析工具展示文本 JSON，且绝不采信仅基于工作区前后快照差分的 `ws:...` 边）**校验每个变更/删除文件的最终磁盘 Git blob SHA-1 摘要（或删除标记 `"-"`）与该会话最新已提交溯源边精确一致：**仅**采信 Core 文件级工具带有因果三明治封印的边（`post_ref` 以 `files:` 开头且以 `;cm=proven` 结尾，`lineage_complete=1`、`coverage='complete'`、`outcome='completed'`，如 `apply_patch`/`write_file`/`replace_in_file`/`edit_lines`——天然兼容 `AgentOptions.Deadline` 文本附加注记）；无操作 `old_text == new_text`（`;cm=none`、0 文件边）、提交前失败（0 文件边）、`;cm=unknown` 脏写，以及工作区级工具（`bash`/`lsp_rename`/`edit_go`，其 `ChangedPaths` 明确包含前后快照之间的并发外部写入）均视为归因未证明、获零信用并清除同路径既有信用，写入后再遭外部覆写亦因 blob 摘要不匹配而 fail-closed 拦截；关闭引擎后复核 Core `workspace_binding`、`sessions.metadata_json`、`journal` 无 worktree 事件及**严格单回合不变量（`startRuns <= 1`, `distinctRuns <= 1`）**与 `Spend` 一致性，最终以 `seal-v9` 封印证据截止点并对所有对外返回的 `ExplorationEpisodeRegistration` 做深拷贝（`cloneRegistration`）；
     - 离线仿真仅允许使用 `NewOfflineSimulationEpisodeLedger` + `RegisterSimulatedEpisode`（实证账本拒绝调用，探索门禁拒绝仿真账本）；校准产物升级至 **`aci-nevi-calibration-v3`**，强制携带非省略显式 `Provenance`（`empirical_dev_calibration` vs `offline_simulation_only`）与一致性 `SimulationOnly` 标记，`VerifyCalibrationArtifactHash` 与实证 NEVI 转换接口 `ConvertArtifactStratumToNEVIInput` 均 fail-closed 拒绝历史 `v1`/`v2` 与 `offline_simulation_only` 产物；`ProductionMode == true` 或 `NoMemoryPropensity > 0` 时立即 fail-closed 拒绝；
   - **真实全链路后置门禁、权威 SQLite 重载与单一 Gate 8 预算源**：`EvaluateControlledExplorationOpportunity(ctx, ledger, pipelineCfg, targetRec, stepIndex)` 严格从不可变 `ledger` 查表获取会话归属，复核 Core `metadata(key='workspace_binding')` 与 `sessions.metadata_json` 后直接从 `reg.DBPath` **重新加载权威 `PublicSessionRecord`**，逐项比对调用方 `targetRec` 的消息、工具调用、已提交任务状态、步绑定与衍生步骤是否与权威库完全一致（防止保留合法会话头却替换 `Msgs`/`Calls`/`TaskStates`），并严格在重新加载的权威记录上以强制 `NEVIModeUncalibratedReal` 执行真实 `RunGroundedSessionPipeline`，复用 `pipelineCfg.ACIConfig.MaxHintMetadataTags` 作为唯一 Gate 8 标签上限（无独立旁路上限）；绑定到精确评估通过的候选对象及其 `CandidateContentSHA256`，**仅当**全部硬门禁通过且**唯一**阻断点为 `ReasonNEVIUnknownOrInsufficient` 时才允许按已锁定实验臂返回探索决定；
   - **与 Stratum 无关的 Episode 级预注册锁臂**：`assignPreRegisteredExplorationArm` 仅基于 `(RandomizationSeed, SplitID, TaskID, SessionID)` 的确定性 SHA-256 哈希在 `{ArmACIExplore=0.40, ArmTriggerMatchedPlacebo=0.25, ArmAutonomousPull=0.35}` 间锁臂，改变 `StratumKey` 绝不能切换实验臂。
3. **强制账本防火墙、硬有害率天花板、`InfraFailed` 最坏情况保留与保守 IPW/Hajek 校准器（`FitNEVICalibration`）**：
   - `NEVICalibrationFitConfig.Validate()` 强制全部参数有限且合法，并对 `MaxAllowedHarmRateUpper` 施加预注册硬天花板 **`PreregisteredMaxHarmRateUpper = 0.10`**（拒绝 `MaxAllowedHarmRateUpper = 1.0` 等放宽配置及 `NaN`/`Inf`）；
   - `FitNEVICalibration(records, cfg, ledger, fittedAt)` **强制要求非 nil `ledger`**（彻底消除 `nil` manifest 绕过，阻断 holdout/TB2 任务 ID 或未注册/篡改 `(TaskID, SessionID, StratumKey, AssignedArm, Propensity)` 的校准记录），拒绝重复 `(TaskID, SessionID)`；
   - **保守 `InfraFailed` 处理**：`InfraFailed == true` 的 `ArmACIExplore` episode **绝不静默丢弃**——被排除出通过率分子分母的同时，按最坏情况计入有害率分母与分子（当 `BaselinePassed` 已知为 `true` 或缺失时按保守上界计入），彻底防止通过标注基础设施失败掩盖高有害率；
   - 样本量（独立有效 episode 数）不足冷启动阈值（`MinSamplesPerArmPerStratum = 20`）时保持 `Calibrated = false`；
   - 采用 episode 级 Hajek IPW + **Kish 有效样本量（ESS）** + **正确加权两样本 Hoeffding 差值下界** $\sqrt{\frac{1}{2}\ln(2/\alpha)(\sum w_{t,i}^2 + \sum w_{c,j}^2)}$（绝不人为乘 `0.5` 缩窄）计算 `PassLiftInterval`；
   - 单独对显式配对有害事件 $H = \mathbf{1}[\text{BaselinePassed} \land \neg\text{VerifierPassed}]$ 估计 `HarmRatePoint` 与单侧保守上界 `HarmRateUpperBound`（缺少配对 `BaselinePassed` 时置 `HarmIdentifiable = false`、`HarmRateUpperBound = 1.0`、`SafetyBlocked = true`）；**即使净通过率增益为正**，只要 `HarmRateUpperBound > 0.10` 仍强制置 `SafetyBlocked = true`；
   - 通过摘要钉扎的 `ConvertArtifactStratumToNEVIInput(art, expectedDigest, stratumKey)` 转换 NEVI 输入（**移除调用方 `vTaskTokens` 覆盖参数**，严格使用已封印的 `art.Config.TaskSuccessValueTokens`），先验 `VerifyCalibrationArtifactHash` + 精确摘要匹配 + `Calibrated && HarmIdentifiable && !SafetyBlocked`，并消除 `FalseMatchRisk` 对负向 `PassLift` 的重复扣除（保证 `EvaluateACINEVI(in).NetLow == ConservativeNEVILowTok`）。

---

## 4. ACI-P3-04：高价值多文件评测语料与反泄露设计（`aci_p3_corpus.go`）

核心实现位于 `internal/cogevo/eca/aci_p3_corpus.go`，冻结清单位于 `docs/cognitive-evolution/experiments/ACI-PHASE3/corpus-manifest.json`：

- **规模与划分**：16 道独立多文件 Python 任务（每题 3–4 个真实交互模块文件），严格拆分为 8 题 `dev_calibration`（`P3-DEV-01..08`）与 8 题 `validation_holdout`（`P3-HOLD-01..08`），各覆盖全部 8 类问题/风险原型。
- **三重不相交验证（`VerifyCorpusDisjointness`）**：与 Stage 1（20 题）不相交、与 TB2 W13（13 题）不相交、且 `dev_calibration` 与 `validation_holdout` 之间源码模块与测试文件 0 重叠。
- **双进程隔离外部 OS/审计沙箱 Verifier 与独立钉扎摘要封印（`VerifyPhase3TaskFromPinnedManifest` / `VerifyPinnedCorpusManifest` / `VerifyPhase3TaskWithExternalVerifier`）**：每题 Verifier 采用**双进程隔离**架构且强制要求 OS 级沙箱可用（非 darwin 或缺少 `/usr/bin/sandbox-exec` 时 fail-closed 拒绝，绝不静默降级）：
  - **可信驱动进程 A**（`_trusted/_trusted_verifier_driver.py`）：独占 `fd 3` 每运行 128-bit 随机完成哨兵与 `external_verifier.py`，永不将非可信任务工作区加入 `sys.path`，仅通过 `sys.meta_path` JSON-RPC 代理调用工作进程导出对象；在写出 `PASS:<token>`（退出 `0`）或干净负例 `VERIFY_FAIL:<token>:<exc>`（退出 `42`）之前，均强制调用 `close_strict()` 等待进程 B 返回显式 `{"ok": true, "shutdown": true}` 确认并以退出码 `0` 干净退出（任何关闭超时或非零退出码均转判为 `99` 基础设施异常）；
  - **非可信工作进程 B**（`_worker_bin/_untrusted_worker.py`）：由进程 A 经 `/usr/bin/sandbox-exec` 拉起（OS 级 `deny network*`、`deny process-fork`、禁止工作区外 `file-write*`、禁止 `file-read*` 访问 `_trusted/`、`close_fds=True` 完全隔离 `fd 3` 与完成哨兵），叠加 `sys.addaudithook` 限制读根仅限工作区/stdlib、阻断网络/子进程/FFI/工作区外写删、强制干净相对路径防 `../` 逃逸、64 KiB 有界输出、进程组超时强杀，并以显式 `AllowedFailureExceptions` 白名单区分干净负例 `42` 与提前 `sys.exit(0)`/`os._exit(0)`/栈帧或 `fd 3` 哨兵伪造/越权读写/`TypeError`/`SyntaxError`/`ImportError` 等 `99` 基础设施异常；
  - `VerifyPinnedCorpusManifest` 在逐字节校验全载荷 SHA-256 之上强制比对独立钉扎常量 `FrozenPhase3CorpusManifestSHA256`（`184c9c0bf3ab30238440ccd392ad48120b5b1fcd871eae709511d128cdaf06bf`），彻底阻断篡改后自洽重哈希。
- **双层反答案泄露检测（`VerifyPrecedentAntiLeakage` + 语义审阅）**：对每题非空先例草稿执行：
  - 程序化词法检测：与 `GoodPatch` 及 `VerifierScript` 的逐行精确匹配泄露数 `VerbatimLineLeaks == 0`，词级 5-gram 包含率 `MaxFiveGramOverlap <= 0.15`（实际全集 `0.0000`）；
  - 人工语义反泄露审阅：确保所有先例仅提供可迁移的诊断不变量与排查方向，不直接给出目标题的算法或顺序修复处方（Round 2 收紧 `P3-DEV-03`，Round 3 进一步将 `P3-HOLD-02`、`P3-DEV-02`、`P3-HOLD-01/03/06` 收紧为纯诊断框架）。
- **诚实标记**：`EmpiricalPassRateVerified = false`、`AllowPaidNetwork = false`、`NoBaseModelWeakening = true`（`30%–75%` 仅标注为开发集筛选目标，绝不宣称已实测达成）。
