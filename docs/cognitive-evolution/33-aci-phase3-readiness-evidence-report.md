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
| **Case 4 / 4b** | 独立跨会话/跨谱系复现与因果/目标/溯源隔离回归 | **PASS** | 省略 `SnapshotWorld` 直接 fail-closed 返回 `ErrReplicationProvenanceInvalid`；通过 `RoutedSQLiteSnapshotWorld` 跨多 SQLite 库验证溯源（实测核验 `sessions` 真实行存在性、将 DB 代次/围栏/全量 `derived_origins` 与 `session_relations` 边/路由映射统一纳入复合 `FenceEpoch`，确保 `AcquireSnapshot -> ValidateExposure` 期间任意围栏推进或新增 `session_relations` 边均触发 `ErrSnapshotStale`、以及 3-DB 多跳传递隐私围栏 `rep_sess -> mid_sess -> fenced_root_sess` 拦截）；同谱系与带重叠 `ProvenanceSources` 的派生会话均被 `ErrReplicationNotIndependent` 拦截；无匹配失败的无关编辑返回 `unrelated_no_matching_failure`（0 升级、0 冲突）；仅编辑无关 `notes.py` 并通过 `notes.py` 语义检查被拒绝（`RepairAttempted=false, VerdictStatus="unknown"`）；编辑后遇到无关 `ValueError`、缺失验证、无关脚本经真实 Core 语义完成门禁产生的已提交 `VerificationRecord(status="failed")`、多轮修复中早期 `Attempts[0]` 曾失败但最终修改已修复目标文件且最终尝试仅失败于无关 `other_broken.py`、最后一次编辑后 `test_reconcile.py` 先瞬态失败一次再经无编辑重跑通过随后仅因无关 `other_broken.py`（即便同时抛出同名 `ReconciliationDriftError` 并在诊断文本中提及 `python3 test_reconcile.py`）门禁失败、以及真实 Core 1s 超时语义门禁持久化顶层 `eval_results((work_unit_id IS NULL OR work_unit_id = '') AND provenance='runtime')`（覆盖有精确命令、`OriginFailureCommand=""`、**真正无命令（`repFailCmd == ""` 且 `OriginFailureCommand == ""`）同时并存无关工作单元失败 `work_unit_id='wu-unrelated', status='failed'` 日志携带 `ReconciliationDriftError`**、**同 `check_id='slow_reconcile'` 较早 `episode_status='closed', status='failed'` 失败行被更晚 `episode_status='scope_changed'` 行覆盖**、**真实两步门禁会话中 Step A 已绑定 `python3 test_reconcile.py` 的关闭失败（正对照确认返回 `failed`），随后 Step B 在无编辑/无通过重跑条件下记录更晚 `episode_status='scope_changed'` 尝试时清除 Step A 先前记录的失败**、以及**宿主在 Turn 2 前撤销检查审批导致 Core 在执行任何检查前即以 `spec_unapproved` 退出（0 条新 `eval_results` 行）**六类路径）时，均因按义务绑定尝试顺序归约、不在 SQL 中预过滤 `episode_status='closed'` 及 `laterUnboundOrUnapprovedGateDecision` 双向门禁校验而保持 `VerdictStatus="unknown"`（0 升级、0 虚假反例、0 虚假 L2 冲突）；同时针对同运行/跨运行门禁取消与 `hasSameRunInterruptedCompletionGateProposal`（按 `request_envelopes.run_id` 与 Core 白名单 `runtime_events` / `sessions.error_json` 绑定）逐项验证七组真实 Core 对照回归（Parts A–G）的精确结果：**Parts A / C / F**（Turn 2 模型调用期取消；Turn 2 提交纯文本回复后暂停于 `BeforeDelivery` 断点并在未恢复下取消，持久化 `debug.agent.state(status='paused', phase='BeforeDelivery')` 且 0 次新检查；以及 3 回合“Turn 1 通过 -> Turn 2 模型调用期取消 -> Turn 3 `FinishLength` 触发 `output_limit`”）均保留 **`VerdictStatus="passed"`**（`VerifiedSuccess=true, LifecycleAfter=SchemaValidated`）；**Part E**（Turn 1 耗尽 `MaxRepairs=1` 触发 `semantic_unverified` 遗留未映射 `agent_steps` 提案后 Turn 2 模型调用期取消）保留 **`VerdictStatus="failed"`**（`CounterexampleRecorded=true, L2ConflictItemAdded=true`）；**Parts B / D / G**（Turn 2 在审批有效下于完成门禁必选检查 `Evaluator.runCommand` 执行中被取消且 0 条新 `eval_results`/0 条 `checks.blocked_final`；Turn 2 暂停于 `BeforeDelivery` 后经 `ControlAgentDebug(Action='continue')` 恢复进入必选检查再被取消；以及 Owner 拍板的零 Core 修改 fail-closed 边界回归——Turn 2 在非安全 `AfterModelCall` 钩子等待取消时被取消，Core 白名单裁剪 `error` 且未落盘 `checks.gate_entered`）均返回 **`VerdictStatus="unknown"`**（`VerifiedSuccess=false, LifecycleAfter=SchemaCandidate`，0 误升级、0 误记反例与 L2 冲突）；同时实测**精确命令义务下后续 `unrelated_slow_check(episode_status='scope_changed')` 不擦除已绑定 `reconcile` 关闭失败**，以及**真正无命令义务（`OriginFailureCommand=""` 且以 `read_file` 失败触发 `repFailCmd=""`，真实命中 `boundChecksSupersededInEvalResults`）下 Step A 命中 `reconcile` 关闭失败后，后续无论关闭还是 `scope_changed` episode 仅包含无关超时检查 `unrelated_slow_check(status='error')` 均不误清除有效反例（保留 `VerdictStatus="failed"`, `CounterexampleRecorded=true`, `L2ConflictItemAdded=true`）**；反之，编辑后 `bash: python3 test_reconcile.py` 先通过一次、无新增编辑后 Core 批准完成门禁再次执行同一命令（首行 `"$ python3 test_reconcile.py"`）并以最新关闭 episode `status='failed'` 失败时，严格按因果时间戳由更晚的结构化门禁失败覆盖先前工具通过并记录反例与 L2 冲突（`VerdictStatus="failed"`, `CounterexampleRecorded=true`, `L2ConflictItemAdded=true`, `SchemaNeedsRevision`）；独立会话成功修复目标文件、重跑原失败命令并权威通过后升级为 `SchemaValidated`（`PassCount=2`, `CrossScopeRevalidated=true`） |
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
  - `ExplorationEpisodeLedger` 钉扎至 `FrozenPhase3CorpusManifestSHA256`，由 `sync.Mutex` 全面保护全部并发读写并严格分离实证账本（`NewExplorationEpisodeLedger`）与离线仿真账本（`NewOfflineSimulationEpisodeLedger`）：实证会话**仅**可通过 `LaunchAndRegisterDevEpisode(ctx, DevEpisodeLaunchOptions)` 由受信任启动器在私有 `0700` 隔离运行根目录（`materializeIsolatedDevRunDirs` 同时创建私有 `ws/` 与私有实时 `state/`，运行期不写入调用方 `WorkspaceDir`/`StateDir` 且在 Verifier 封印前不释放路径；同时明确边界：单用户本地库防共享目录串改与未归因外部修改，同 UID 恶意进程隔离由未来 Harbor/Docker 容器运行器承担）上执行；配对基线须先经 `PreregisterPairedEpisode` 预注册唯一 1:1 `PairID` 并在启动前原子预占槽位（`BaselineReserved`/`ExploreReserved`，失败自动回滚）；启动器在 `NewSession`/`RunAgent` **之前**预分配 `(AssignedArm, Propensity, IsBaselineControl)` 并连同 `PairID`、`LaunchNonce` 与 keyed `Attestation`（`att-v5`）落盘 `sessions.metadata_json`；**诚实门禁**：在 Phase 3（`EngineID10Wired == false`，零 Core 生产修改）下，调用 `LaunchAndRegisterDevEpisode` 请求步边界受控探索投递（`ExplorationPipelineConfig != nil || EligibleStepIndex > 0`）确定性 fail-closed 返回 `ErrCoreStepHookNotWired` + `ErrCalibrationSplitContamination`（绝不以普通 `AgentOptions.Input` 发送跨会话定位器以免丢失 Core `session_messages` 溯源/撤回边，也绝不拆分多阶段 `RunAgent` 以免重置继承的 profile/全局预算）；同时 `BuildControlledExplorationPayload` 验证纯 Locator-Only 投影契约（含换行/注入文本的 `CandidateVersion` 绝不泄入载荷、控制字符定位器被拒、`ArmAutonomousPull` 返回空串），且实证 `BuildEmpiricalOutcomeRecord` 与 `FitNEVICalibration` 在无 Core 签发 `EmpiricalArmReceipt` 时持续 fail-closed 拦截；在私有工作区内捕获最终文件并经双进程 Seatbelt 外部 Verifier 封印，同时由 `verifyWorkspaceMutationsAttributedToSession` **直接校验 Core SQLite `derived_origins` 已提交因果封印文件级 Git blob SHA-1 溯源边**（严格要求 `post_ref` 为 `files:...;cm=proven` + `lineage_complete=1` + `coverage='complete'` + `outcome='completed'`；工作区级 `ws:...` 快照差分因无法排除快照间并发外部写入而保持归因未证明并 fail-closed，彻底替代展示文本 JSON 解析），关闭引擎后复核**严格单回合不变量（`startRuns <= 1`, `distinctRuns <= 1`）**与 `Spend` 一致性，以 `seal-v9` 封印证据截止点并对返回注册做深拷贝（`cloneRegistration`）；回归验证全面覆盖：请求步边界投递确定性触发 `ErrCoreStepHookNotWired`、无 `EmpiricalArmReceipt` 的 `BuildEmpiricalOutcomeRecord`/`FitNEVICalibration` 双向 fail-closed、纯 Locator-Only 投影阻断 `CandidateVersion` 注入与控制字符定位器、并发两协程争抢同一 `PairID` 基线在 `-race` 下严格 1 胜 1 拒、`apply_patch` 仅创建 `README.md` / 因 `old_text` 不存在提交前失败 / **无操作 `old_text == new_text`（`Outcome=OK` 但 `;cm=none` 0 文件边）** / **真实 `write_file` 写入错误字节后遭外部覆写（最终 Git blob SHA-1 不匹配）** / **空 `lsp_rename`（`{"changes":{}}`）叠加快照间外部写入 `fees.py`（仅产出 `ws:...` 快照差分边、无 `;cm=proven` 因果封印）**均被 `ErrCalibrationSplitContamination` 拦截（而真实提交更新 `fees.py` 的 `apply_patch` 与**启用 `AgentOptions.Deadline`（触发 `deadline.go` 尾部注记）的 `apply_patch`** 均正常通过）、篡改返回注册副本不影响账本内部状态、无 `PairID`/重复 `PairID`/基线注册探索臂均被拒、只读工具调用遭遇外部写 `fees.py` 被拒、共享 `wsShared` 并发第二 Core 实例不窃取通过信用、复用非空 `StateDir`/二次本地回合/挂载 worktree 注入/伪标 holdout 目录/历史 `v2` 与 `SimulationOnly` 产物均 fail-closed；`EvaluateControlledExplorationOpportunity` 复核权威 SQLite 元数据（`att-v5` + 单回合）与已封印证据截止点后直接从 `reg.DBPath` 重载权威 `PublicSessionRecord` 校验调用方记录并运行真实 `RunGroundedSessionPipeline(NEVIModeUncalibratedReal)`、直接复用 `pipelineCfg.ACIConfig.MaxHintMetadataTags`、绑定精确候选摘要，并在同一会话第 3、4 步实测锁定完全相同的 `(AssignedArm, AssignmentPropensity)`；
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
  1. `EngineID10Wired == false`（及未来 Core `checks.gate_entered` 持久门禁进入事件）：Phase 3 严格保持对 Core 生产执行路径 **0 编辑**；启动任何真实在线 Stage A/B 付费实验前，须在独立授权的下一步完成 `32-aci-phase3-empirical-readiness-design.md` §1.4 定义的**最小只读 step-boundary hook 接线**（并可同步在 Core `requiredChecksAndVerdicts` 入口落盘带 `(run_id, step)` 的 `checks.gate_entered` 持久事件，以进一步放宽当前 Owner 拍板的 `AppendAnswered -> requiredChecksAndVerdicts` 窗口无断点取消保守 fail-closed 策略）。
  2. `EmpiricalPassRateVerified == false`：尚未执行真实模型无记忆基线，绝不宣称 `30%–75%` 难度带已实测达成。
  3. `StatisticalClaimAllowed == false`（对当前 $N=8$ holdout Pilot 与 $N=32$ 探索档）：确认性显著性优效结论须在扩展 holdout（$N = 64$ 针对 $+20\text{ pp}$ 或 $N = 112$ 针对 $+15\text{ pp}$ MME）上获得。
  4. **既有 Core/生产阻断项原样保留**：`IDEP-P5-1..6`、`CE-11`、`COG-EXPERIENCE-STEP-DEADLOCK` 均未解除；未合并 `main`；未执行任何付费调用或自动启动实验。
