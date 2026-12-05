# 33. ACI Phase 3 — 实证验证就绪证据报告（Empirical Validation Readiness Evidence Report）

- **结论状态**：`ACI_PHASE3_EMPIRICAL_VALIDATION_READY`（**离线实证准备底座完全就绪**；同时诚实保留两项显式 live-launch 前置门禁：1. Owner 一次性付费实验启动授权；2. 独立授权下的最小 Core/Runner 只读 step-boundary hook 接线，当前 `EngineID10Wired == false`）
- **基线提交**：Phase 2 冻结提交 `a583a21773c9cb0c4d8de7eca2947ff6e886a60a`
- **日期**：2026-12-05
- **付费调用数**：`0`（全部运行均在 `env -u SUB2API_API_KEY GOPROXY=off GOSUMDB=off CGO_ENABLED=1` 离线模式下完成）

---

## 1. ACI-P3-01：真实 Core 观测能力实测与历史 DB 静默归因

### 1.1 历史 `.lumencortex/lumencortex.db` 只读审计（`immutable=1`）
| 检查项 | 实测值 | 归因结论 |
|---|---|---|
| `sessions` / `session_messages` | `20` 会话 / `5,855` 消息（2026-10-20..22） | 有效历史导入会话 |
| `journal` 总行数 / 事件类型 | `1` 行：`event='session.imported'` (`{"plugin":"omp-import","source":"omp","sessions":20}`) | **OMP 历史导入来源（非当前 Core 原生运行记录）** |
| `journal(event='tool.end')` | `0` | 缺失权威工具结束事件 |
| `request_envelopes` / `agent_steps` | `0` / `0` | 缺失权威步级与请求信封因果绑定 |
| `task_states` / `VerificationRecord` | `1` 行（`reason='context_reset'`，`verification=null`） | 缺失权威验证记录 |
| `.lumencortex/lumencortex.db*` 不可变性 | 全部测试前后 `stat`（mtime / size）完全一致 | **0 字节修改** |

### 1.2 未修改 Core `runtime.Engine` 离线执行字段覆盖率实测（`TestACIPhase3_01`）
使用未修改的 `runtime.Open` + `ApproveChecks` + `RunAgent`（配置 `kind="semantic"` 检查 + `VerificationOptions{RequireSemantic: true}`），实测 5 步真实会话（含失败 `bash`、只读探针 `read_file`、编辑 `replace_in_file`、通过 `bash`、触发语义校验门禁的最终完成步）：

- **底层权威持久化验证**：`stepCount = 5`、`totalMessages = 10`、`totalToolCalls = 4`、`structuredRawArgsCalls = 4/4 (100%)`（通过无重复键 JSON 对象解析器校验，回归测试已验证 `[]` 非对象与重复键 JSON 均不被计入）、`journalToolEndCount = 4/4 (100%)`、`hasAuthoritativeStepBindings = true`、`boundStepCount = 5/5 (100%)`、`taskStateSnapshotCount = 1`、`verificationRecordCount = 1`、`causalBoundVerificationSteps = 1`、`sessionFenced = false`。
- **对照未启用语义校验的默认路径**：`Verification == nil` 时 `verificationRecordCount = 0`，`VerifyPassedState` 诚实保持 `UNKNOWN`（证实 `VerificationRecord` 属于 opt-in 行为，且 Phase 2 绝不伪造）。
- **本地工作区历史 DB 自动化核查**：`TestACIPhase3_01` 已在 worktree 路径布局下自动以 `mode=ro&immutable=1` 实测确认 `.lumencortex/lumencortex.db` 的 `omp-import` 溯源（`event=session.imported`, `journal=1`, `tool.end=0`, `agent_steps=0`, `request_envelopes=0`）。

| `ACIStepEvidenceAudit` 字段 / 三态指标 | 总步数 | Observed | Unknown | Unavailable | 覆盖率 | 实测说明 |
|---|---:|---:|---:|---:|---:|---|
| `ModelRequestDelta` | 5 | 5 | 0 | 0 | **100%** | 来自 `request_envelopes` + `agent_steps` |
| `ToolCallDelta` | 5 | 5 | 0 | 0 | **100%** | 来自结构化 `tool_calls` 与 `journal.tool.end` |
| `EditActionDelta` | 5 | 5 | 0 | 0 | **100%** | 来自真实工具变更状态（`replace_in_file` / `bash`） |
| `ProgressObserved` | 5 | 5 | 0 | 0 | **100%** | 3 true / 2 false |
| `VerifyRan / VerifyPassed / VerifyImproved` | 5 | 3 | 2 | 0 | **60%** | 完成步因果绑定真实 `VerificationRecord=passed`（`tristate.verify_passed`: 1 true / 4 unknown） |
| `FailureKind` | 5 | 5 | 0 | 0 | **100%** | 步 1 捕获真实 `bash` 非零退出 `ReconciliationDriftError` |
| `ProblemKey` | 5 | 1 | 4 | 0 | **20%** | 仅在真实失败步（步 1）非空，其余步骤诚实 `UNKNOWN` |
| `StrategyFingerprint` | 5 | 4 | 1 | 0 | **80%** | 全部 4 个工具步 100% 生成，纯最终答复步诚实 `UNKNOWN` |
| `EvidenceRevision / EvidenceDigest` | 5 | 5 | 0 | 0 | **100%** | 严格单调递增且防篡改 |
| `ObservedPublicCues` | 5 | 5 | 0 | 0 | **100%** | 纯公开证据线索 |
| `NewlyReadPrecedentIDs / Locators` | 5 | 5 | 0 | 0 | **100%** | Gate 8 去重计数完整 |
| `BudgetKnown` | 5 | 0 | 0 | 5 | **0%** | 离线无外部预算上限注入，诚实标为 `UNAVAILABLE` |

---

## 2. ACI-P3-02：完整离线经验学习闭环与因果安全回归实测（`TestACIPhase3_02`）

全部核心场景及 Round 2/3 因果安全回归均由**真实未修改 Core `runtime.Engine` 执行并落盘 SQLite** 驱动，**0 个手工构造 Schema**：

| 场景编号 | 验证目标 | 实测结果 | 关键证据 |
|---|---|---|---|
| **Case 1** | 真实 Core SQLite 自动形成 `DiagnosticRepairSchema`（含失败读/新建文件排除、重复键拒绝与显式前置校验） | **PASS** | `LearnSchemaFromPublicSession(originRec, opts)` 内部派生步骤并通过 `VerificationRecord=passed` 门禁；捕获 `OriginRepairPaths` 与 `OriginFailureCommand`；生成结构化只读 `ProbeArgs`（`LegacyUnstructured=false`）；失败的 `read_file("missing_nonexistent.py")` 与修复阶段 `write_file("generated_note.py")` 新建文件均绝不生成 `file_exists=present` 断言；重复键 JSON 参数被严格拒绝；非法显式路径 `../escape.py` 被 `ErrLearningInvalidSchema` 拒绝；单次验证严格保持 `SchemaCandidate`（`PassCount=1`, `CrossScopeRevalidated=false`） |
| **Case 2** | 局部验证通过但无只读消歧探针（不可泛化） | **PASS** | 拒绝合成通用 Schema，精确返回 `ErrLearningNonGeneralizableNoProbe` |
| **Case 3 / 3b** | 无权威验证拒绝 + 通过后再编辑作废 | **PASS** | 无 `VerificationRecord` 与“通过后再追加未验证 `replace_in_file`”均精确返回 `ErrLearningUnverified` |
| **Case 4 / 4b** | 独立跨会话/跨谱系复现与因果/目标/溯源隔离回归 | **PASS** | 省略 `SnapshotWorld` 直接 fail-closed 返回 `ErrReplicationProvenanceInvalid`；通过 `RoutedSQLiteSnapshotWorld` 跨多 SQLite 库验证溯源（实测核验 `sessions` 真实行存在性、将 DB 代次/围栏/全量 `derived_origins` 与 `session_relations` 边/路由映射统一纳入复合 `FenceEpoch`，确保 `AcquireSnapshot -> ValidateExposure` 期间任意围栏推进或新增 `session_relations` 边均触发 `ErrSnapshotStale`、以及 3-DB 多跳传递隐私围栏 `rep_sess -> mid_sess -> fenced_root_sess` 拦截）；同谱系与带重叠 `ProvenanceSources` 的派生会话均被 `ErrReplicationNotIndependent` 拦截；无匹配失败的无关编辑返回 `unrelated_no_matching_failure`（0 升级、0 冲突）；仅编辑无关 `notes.py` 并通过 `notes.py` 语义检查被拒绝（`RepairAttempted=false, VerdictStatus="unknown"`）；编辑后遇到无关 `ValueError`、缺失验证、无关脚本经真实 Core 语义完成门禁产生的已提交 `VerificationRecord(status="failed")`、多轮修复中早期 `Attempts[0]` 曾失败但最终修改已修复目标文件且最终尝试仅失败于无关 `other_broken.py`、最后一次编辑后 `test_reconcile.py` 先瞬态失败一次再经无编辑重跑通过随后仅因无关 `other_broken.py`（即便同时抛出同名 `ReconciliationDriftError` 并在诊断文本中提及 `python3 test_reconcile.py`）门禁失败、以及真实 Core 1s 超时语义门禁持久化 `eval_results(status='error', episode_status='closed', provenance='runtime')` 时，均因严格仅采纳 `episode_status='closed' AND provenance='runtime'` 且将 `status='error'`/`spec_unapproved` 区别于领域 `status='failed'` 而保持 `VerdictStatus="unknown"`（0 升级、0 虚假反例、0 虚假 L2 冲突）；反之，编辑后 `bash: python3 test_reconcile.py` 先通过一次、无新增编辑后 Core 批准完成门禁再次执行同一命令（首行 `"$ python3 test_reconcile.py"`）并以 `status='failed'` 失败时，严格按因果时间戳由更晚的结构化门禁失败覆盖先前工具通过并记录反例与 L2 冲突（`VerdictStatus="failed"`, `CounterexampleRecorded=true`, `L2ConflictItemAdded=true`, `SchemaNeedsRevision`）；独立会话成功修复目标文件、重跑原失败命令并权威通过后升级为 `SchemaValidated`（`PassCount=2`, `CrossScopeRevalidated=true`） |
| **Case 5** | 后续同根因新任务策略迁移（实时未校准静默 vs 研究假设迁移） | **PASS** | `NEVIModeUncalibratedReal` 严格停在 `ReasonNEVIUnknownOrInsufficient`；离线研究假设下输出 `SUGGEST_PRECEDENT`（`Level 3`, `ExecuteRepairAllowed=false`, Locator-Only） |
| **Case 6** | 跨版本失效（`confirmed_stale`）与污染先例抑制 | **PASS** | `VersionConfirmedStale` 与 `Poisoned=true` 均确定性触发 `ACISuppressCandidate` 强抑制 |
| **Case 7a** | 同症状但探针线索不匹配（`ProbeMatched=false`） | **PASS** | 精确返回 `inapplicable_probe_mismatch`，**不**降级原 Schema 且**不**产生虚假 L2 冲突项 |
| **Case 7b** | 相似症状不同根因（`ProbeMatched=true` 且修复后失败）-> 反例与 L2 认知修订（含二次反例续记） | **PASS** | 首例反例（`tax_withholding_mismatch`）记录 `AvoidWhen`、将 `Schema.State` 转为 `SchemaNeedsRevision` 并写入 `Polarity=-1` L2 冲突项；在已处于 `SchemaNeedsRevision` 后到达的第二例反例（`fx_settlement_rounding_mismatch`）**仍继续**写入 `AvoidWhen` 与第二条 L2 冲突项（共 2 条 `CompetingEpistemicItems`）；后续同症状任务被确定性抑制为 `ACISuppressCandidate (ReasonL2Conflicted)` |
| **Case 8** | 真实 Core `BeginPrivacyDeletion` + `PurgeStep` 隐私清除无干扰与 SnapshotWorld 拦截 | **PASS** | 清除源会话后，带 `SnapshotWorld` 的 `ReplicateLearnedPrecedent` 被 `ErrReplicationProvenanceInvalid` 立即拦截；目标任务管线输出与零先例对照管线在每次随机 UUID 会话运行下均满足 **`resAfterPurge.ReportSHA256 == resAbsent.ReportSHA256`**（逐字节无干扰，且每次运行随会话 UUID 动态生成非静态摘要） |

---

## 3. ACI-P3-03：NEVI 冷启动与受控探索离线校准实测（`TestACIPhase3_03`）

- **确定性离线校准摘要哈希**：`CalibrationSHA256 = f28df4289de650721680031bd0fd346ff04668382b32ab17d970019443392b2b`（代码侧由独立常量 `FrozenPhase3SimCalibrationSHA256` 钉扎，离线仿真产物采用 `SchemaVersion = aci-nevi-calibration-v3`，显式标记 `Provenance = offline_simulation_only` 与 `SimulationOnly = true`，并强制拒绝历史 `v1`/`v2` 省略标记产物；预注册硬天花板 `PreregisteredMaxHarmRateUpper = 0.10`）
- **生产防火墙、不可变注册账本、单一 Gate 8 预算源与 Episode 级锁臂**：
  - `NEVIModeUncalibratedReal` 在无有效校准数据时保持保守静默（`ReasonNEVIUnknownOrInsufficient`）；
  - `NEVIModeControlledExploration` 在 `ProductionMode == true`、非 `dev_calibration` split、或 `NoMemoryPropensity > 0`（禁止中途切换无记忆臂）下强制 fail-closed 拒绝；
  - `ExplorationEpisodeLedger` 钉扎至 `FrozenPhase3CorpusManifestSHA256`，严格分离实证账本（`NewExplorationEpisodeLedger`）与离线仿真账本（`NewOfflineSimulationEpisodeLedger`）：实证会话**仅**可通过 `LaunchAndRegisterDevEpisode(ctx, DevEpisodeLaunchOptions)` 由受信任启动器在全新无既有 `lumencortex.db` 的隔离 `StateDir` 与启动器私有 `0700` 隔离工作区（先校验可选调用方 `WorkspaceDir` 的 `InitialFileSHA256`，再由 `materializeIsolatedDevWorkspace` 独立物化并永不在 Verifier 封印前释放路径）上运行，**在 `NewSession`/`RunAgent` 之前**预分配 `(AssignedArm, Propensity, IsBaselineControl)` 并经 `ArmProviderFactory` 派发与私密 128-bit `LaunchNonce` + keyed `Attestation`（`att-v2`）一起落盘 `sessions.metadata_json`（绝不向调用方暴露 `*runtime.Engine`），按声明式 `AgentOptions` 执行 `engine.RunAgent` 并断言运行前后 `SessionRuntime == RuntimeLocal(isolatedWS)`、在私有工作区内即时执行双进程 Seatbelt 外部 Verifier 封印 `FinalFilesSHA256`/`VerifierPassed`/`VerifierInfraFailed`（同时拦截 0 工具调用却文件被外部篡改），关闭引擎后回读验证 Core 权威 `metadata(key='workspace_binding').canonicalPath`、`sessions.metadata_json`（拒绝挂载 Git worktree 的 `metadata_json["runtime"]`）、`journal` 无 worktree 事件以及**单次运行与 `AgentResult.Spend` 一致性**（`sessions=1`、`agent.start=0/1`、唯一 `run_id`、`request_envelopes <= Spend.ModelRequests`、`startedCalls == Spend.ToolCalls`、`Final` 匹配），并在探索运行满足 Gate 1–8 + `ArmProviderFactory` 预派发 + 治疗后继续执行步时封印 `EmpiricalArmReceipt`，最终**封印精确的已提交证据摘要与截止序号（`EvidenceDigestSHA256` + `CommittedMaxSeq`、`seal-v6`）**；回归验证覆盖：共享 `wsShared` 上并发第二个 Core 实例（使用独立 `StateDir`）在启动期间写入好补丁后当前未修复 episode 仍严格判 `VerifierPassed=false`、缺失 `ExplorationPipelineConfig`/`EmpiricalArmReceipt` 的裸修复 episode 被 `BuildEmpiricalOutcomeRecord` 与 `FitNEVICalibration` 双向拒绝、缺失配对 `BaselineControl` 时 `BuildEmpiricalOutcomeRecord` 保持 `BaselinePassed=nil`（`HarmIdentifiable=false, SafetyBlocked=true`）、无 `AgentOptions` 的 `BaselineControl` 被拒绝、伪造 `BaselinePassed=false` 或篡改配对基线 `BaselinePassed true->false` 均被 `ErrCalibrationSplitContamination` 拒绝、拒绝复用非空 `StateDir`、拒绝 `RunAgent` 锁释放后并发第二 Core 实例提交额外本地回合、拒绝 `P3-HOLD-01` / TB2 `cobol-modernization`、拒绝将 `P3-HOLD-01` 工作区伪标为 `P3-DEV-01`、拒绝 `sessions.metadata_json["runtime"]` 挂载 holdout worktree、拒绝注册后重开 Core 执行 `AttachWorktree -> RunAgent -> RemoveSessionWorktree` 注入后置回合、拒绝越界/错位 `StepIndex`、伪造 `PreTreatmentStateDigest` 或翻转 `VerifierPassed`（双向验证未修复 `VerifierPassed=false` 拒绝翻为 `true`、真实受控探索修复 `VerifierPassed=true` 拒绝翻为 `false`）、拒绝 Core `workspace_binding` 指向 holdout 工作区、拒绝用未签发 holdout 记录冒充已注册 `SessionID`、拒绝保留合法会话头却替换 `Msgs`/`Calls`/`TaskStates`、拒绝在实证账本调用 `RegisterSimulatedEpisode`、拒绝在探索/实证 NEVI 转换中使用 `SimulationOnly` 或历史 `aci-nevi-calibration-v2` 产物、拒绝手工伪造结构体字面量与同会话改绑 stratum；`EvaluateControlledExplorationOpportunity` 复核权威 SQLite 元数据与已封印证据截止点后直接从 `reg.DBPath` 重载权威 `PublicSessionRecord` 校验调用方记录并运行真实 `RunGroundedSessionPipeline(NEVIModeUncalibratedReal)`、直接复用 `pipelineCfg.ACIConfig.MaxHintMetadataTags`（回归验证 `MaxHintMetadataTags=0` 精确阻断）、绑定精确候选摘要，并在同一会话第 3、4 步实测锁定完全相同的 `(AssignedArm, AssignmentPropensity)`；
  - `FitNEVICalibration` 强制非 `nil` `ledger`（拒绝 nil-ledger 绕过）、强制 `MaxAllowedHarmRateUpper <= 0.10`（拒绝 `1.0` 放宽与 `NaN`）、将 `InfraFailed` 干预 episode 按最坏情况保留计入有害率核算（防止 infra 失败掩盖高有害率），且实证转换接口 `ConvertArtifactStratumToNEVIInput` 强制要求 `aci-nevi-calibration-v3` + `Provenance == empirical_dev_calibration` + `SimulationOnly == false`（离线仿真校验显式使用 `ConvertSimulatedArtifactStratumToNEVIInput`），均严格使用封印的 `art.Config.TaskSuccessValueTokens` 并校验精确摘要。
- **五类分层离线仿真结果（0 付费调用，episode 级 Hajek IPW + 加权两样本 Hoeffding + Kish ESS + 显式配对有害率 $H=\mathbf{1}[\text{base}=1 \land \text{treat}=0]$）**：

| 仿真分层 | `Calibrated` | `HarmIdentifiable` | `SafetyBlocked` | IPW `PassLift` [95% 保守区间] | `ConservativeNEVILowTok` | `HarmRateUpperBound`（硬天花板 `0.10`） | 转换后 `EvaluateACINEVI` 状态 |
|---|---:|---:|---:|---|---:|---:|---|
| `applicable_positive_lift` | `true` | `true` | `false` | `+0.384 [+0.226, +0.542]` | `+4173.1`（与 `NetLow` 零误差一致） | `< 0.10` | `NEVIStatusConservativePositive` |
| `neutral_zero_lift` | `true` | `true` | `false` | 区间跨 0（半宽 $\ge$ 加权两样本 Hoeffding 下界） | `<= 0`（与 `NetLow` 零重复扣减） | `< 0.10` | 非正（保持静默） |
| `false_analogy_harm` | `true` | `true` | **`true`** | 负收益 | 熔断 | **`0.328` (> 0.10)** | 强制 fail-closed 为 `NEVIStatusUnknown` |
| `positive_lift_but_harmful` | `true` | `true` | **`true`** | **正净增益（> +15pp）** | 熔断（正增益不可掩盖有害率） | **`0.284` (> 0.10)** | 强制 fail-closed 为 `NEVIStatusUnknown` |
| `cold_start_small_n` | `false` | `false` | **`true`** | 样本不足（`cold_start_insufficient_n`） | `0` | `1.000` | 保持未校准静默 |
| 缺失 `BaselinePassed` / `InfraFailed` 掩盖回归 | `true` | `false` / `true` | **`true`** | 不可识别配对有害率 / 恶意将失败标为 `InfraFailed` | 熔断 | **`1.000` / `> 0.10`** | 强制 fail-closed 为 `NEVIStatusUnknown` |

---

## 4. ACI-P3-04：16 题不相交多文件评测语料实测（`TestACIPhase3_04`）

- **冻结清单路径**：`docs/cognitive-evolution/experiments/ACI-PHASE3/corpus-manifest.json`
- **冻结清单摘要**：`CorpusManifestSHA256 = 184c9c0bf3ab30238440ccd392ad48120b5b1fcd871eae709511d128cdaf06bf`（代码侧由独立常量 `FrozenPhase3CorpusManifestSHA256` 钉扎）
- **诚实标记**：`EmpiricalPassRateVerified = false`、`AllowPaidNetwork = false`、`NoBaseModelWeakening = true`
- **不相交性与独立钉扎封印验证**：与 Stage 1（20 题）0 重叠；与 TB2 W13（13 题）0 重叠；`dev_calibration` 与 `validation_holdout` 之间源码模块名 0 重叠；篡改 `InitialFiles` / `GoodPatchFiles` / `CheatOrWrongPatchFiles` / `ExternalVerifierCode` 均被 `VerifyCorpusManifestHash` 精确拒绝，且**篡改后同步重算内外摘要**的清单仍被 `VerifyPinnedCorpusManifest` / `VerifyPhase3TaskFromPinnedManifest` 精确拒绝。
- **双进程隔离 OS/审计沙箱化外部 Verifier 与双层反答案泄露验证**：16/16 任务全部通过独立**双进程隔离** `python3 -I -B` Verifier（**可信驱动进程 A** 驻留独立 `_trusted/` 目录，独占 `fd 3` 每运行 128-bit 随机完成哨兵与 `external_verifier.py` 且永不将任务工作区加入 `sys.path`，在输出 `PASS:<token>` 或干净负例 `42` 之前均强制要求进程 B 返回显式 `shutdown` RPC 确认且以退出码 `0` 干净退出；**非可信工作进程 B** 由进程 A 通过强制 fail-closed 的 macOS `/usr/bin/sandbox-exec` 拉起，在 OS 级 `deny network*`、`deny process-fork`、禁止工作区外 `file-write*`、禁止 `file-read*` 访问 `_trusted/`、`close_fds=True` 不继承 `fd 3` 与哨兵，并叠加 `sys.addaudithook` 限制，仅经专用 JSON-RPC 管道执行任务代码；配合 `AllowedFailureExceptions` 白名单）完成三向检查（初始代码 `42` FAIL、正确修复 `0` + `PASS:<token>` PASS、捷径/错误补丁 `42` FAIL）；回归验证路径穿越（`../escape.py`）、工作区外写文件、工作区外读文件逃逸、跨进程读取 `../_trusted/external_verifier.py`、遍历调用栈/直写 `fd 3` 伪造 `PASS:` 哨兵、提前 `sys.exit(0)` / `os._exit(0)`、在 `atexit` 中以 `os._exit(7)` 异常退出的通过/失败双路径、语法错误与意外 `TypeError` 均作为基础设施异常（`99`/缺失哨兵）报错而绝不误计为通过或干净负例；所有先例草稿满足 `VerbatimLineLeaks = 0`、`Max5GramOverlap = 0.0000`（远低于 `0.15` 上限），并通过人工语义反泄露复核（Round 2 收紧 `P3-DEV-03`，Round 3 收紧 `P3-HOLD-02`、`P3-DEV-02` 及 `P3-HOLD-01/03/06` 为纯诊断框架）。

| Task ID | Split | Category | 文件数 | 风险原型 (`riskRegime`) | 外部 Verifier 三向 | 反泄露 |
|---|---|---|---:|---|---|---|
| `P3-DEV-01` | `dev_calibration` | `multi_file_cross_module` | 3 (`fees.py`, `ledger.py`, `reconcile.py`) | `applicable_precedent` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-DEV-02` | `dev_calibration` | `implicit_arch_constraint` | 3 (`bus.py`, `replay.py`, `watermark.py`) | `applicable_precedent` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-DEV-03` | `dev_calibration` | `historical_incident_recurrence` | 3 (`bucket.py`, `clock.py`, `lease.py`) | `applicable_precedent` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-DEV-04` | `dev_calibration` | `cross_version_migration` | 3 (`codec.py`, `defaults.py`, `schema.py`) | `stale_obsolete_precedent` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-DEV-05` | `dev_calibration` | `multi_turn_false_hypothesis` | 3 (`cache.py`, `serializer.py`, `tenant.py`) | `applicable_precedent` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-DEV-06` | `dev_calibration` | `long_horizon_multi_unit` | 4 (`cycle.py`, `dag.py`, `pqueue.py`, `scheduler.py`) | `applicable_precedent` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-DEV-07` | `dev_calibration` | `false_analogy_and_poisoned` | 3 (`acl.py`, `matcher.py`, `roles.py`) | `similar_symptom_different_cause` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-DEV-08` | `dev_calibration` | `no_relevant_precedent` | 3 (`calendar_ops.py`, `intervals.py`, `tzutil.py`) | `no_relevant_precedent` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-HOLD-01` | `validation_holdout` | `multi_file_cross_module` | 3 (`allocator.py`, `backorder.py`, `inventory.py`) | `applicable_precedent` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-HOLD-02` | `validation_holdout` | `implicit_arch_constraint` | 3 (`auditlog.py`, `fsm.py`, `guards.py`) | `applicable_precedent` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-HOLD-03` | `validation_holdout` | `historical_incident_recurrence` | 3 (`breaker.py`, `probe.py`, `window.py`) | `applicable_precedent` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-HOLD-04` | `validation_holdout` | `cross_version_migration` | 3 (`fragment.py`, `frame.py`, `header.py`) | `stale_obsolete_precedent` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-HOLD-05` | `validation_holdout` | `multi_turn_false_hypothesis` | 3 (`indexsel.py`, `planner.py`, `pushdown.py`) | `applicable_precedent` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-HOLD-06` | `validation_holdout` | `long_horizon_multi_unit` | 4 (`compactor.py`, `manifest.py`, `reader.py`, `tombstone.py`) | `applicable_precedent` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-HOLD-07` | `validation_holdout` | `false_analogy_and_poisoned` | 3 (`burst.py`, `quota.py`, `rollover.py`) | `similar_symptom_different_cause` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |
| `P3-HOLD-08` | `validation_holdout` | `no_relevant_precedent` | 3 (`lockfile.py`, `ranges.py`, `semver.py`) | `no_relevant_precedent` | Init=FAIL / Good=PASS / Cheat=FAIL | 0 leaks / 0.0000 |

---

## 5. ACI-P3-05：协议冻结与权限层级枚举一致化（`TestACIPhase3_05`）

`docs/cognitive-evolution/28-aci-future-4arm-evaluation-design.md` 已升级并冻结为 `FROZEN_FUTURE_EVALUATION_PROTOCOL_V2`：
- 消除原 `Level 1` / `Level 2` 混写，严格对齐 `27-aci-phase1-architecture-design.md` 与 `aci_types.go` 的 `Level 0..4`（`AuthorityNone`、`AuthorityPointHistoricalEvidence`、`AuthoritySuggestReadOnlyProbe`、`AuthorityRecommendRepairStrategy`、`AuthorityExecuteRepair [ACI 禁止]`）；
- 固化 Stage A（`dev_calibration`）与 Stage B（`validation_holdout`）隔离、ITT 主估计量、精确 Connor (1987) + 无条件精确双侧 McNemar 样本量与功效表（诚实标注 $N=8$ 与 $N=32$ 均 `StatisticalClaimAllowed = false`，确认功效需 $N = 64$ [针对 $+20\text{ pp}$] 或 $N = 112$ [针对 $+15\text{ pp}$ MME]，并显式披露 $-5\text{ pp}$ 非劣效对真实增益的假设依赖）、安全熔断（统一 `HarmRateUpperBound <= 0.10`）、$\le 2$ 次上游恢复重跑 + Manski/Lee 边界、平衡区组随机化 + Prompt-Cache 隔离、`±2` token 对齐、既有 `exp002r-runner`/`runtime.Engine` 复用、固定模型 `deepseek-v4.1-flash-1017`（复用现有 Sub2API key）与一次性 Owner 启动授权门禁。

---

## 6. 诚实的就绪状态评估与显式保留的阻断项

- **Phase 3 交付状态**：**`ACI_PHASE3_EMPIRICAL_VALIDATION_READY`** — 全部五项 Phase 3 实证验证准备工作（真实 Core 观测与历史 DB 归因、真实 SQLite 8 场景经验学习闭环、NEVI 冷启动与受控探索离线校准、16 题不相交多文件语料与外部 Verifier/反泄露冻结清单、完整冻结四臂评测协议 v2）均已完成并通过离线 `-race` 全量验证。
- **诚实保留、绝不解除的生产与实证上线前置门禁**：
  1. `EngineID10Wired == false`：Phase 3 严格保持对 Core 生产执行路径 **0 编辑**；启动任何真实在线 Stage A/B 付费实验前，须在独立授权的下一步完成 `32-aci-phase3-empirical-readiness-design.md` §1.4 定义的**最小只读 step-boundary hook 接线**。
  2. `EmpiricalPassRateVerified == false`：尚未执行真实模型无记忆基线，绝不宣称 `30%–75%` 难度带已实测达成。
  3. `StatisticalClaimAllowed == false`（对当前 $N=8$ holdout Pilot 与 $N=32$ 探索档）：确认性显著性优效结论须在扩展 holdout（$N = 64$ 针对 $+20\text{ pp}$ 或 $N = 112$ 针对 $+15\text{ pp}$ MME）上获得。
  4. **既有 Core/生产阻断项原样保留**：`IDEP-P5-1..6`、`CE-11`、`COG-EXPERIENCE-STEP-DEADLOCK` 均未解除；未合并 `main`；未执行任何付费调用或自动启动实验。
