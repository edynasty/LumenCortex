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

- **底层权威持久化验证**：`stepCount = 5`、`totalMessages = 10`、`totalToolCalls = 4`、`structuredRawArgsCalls = 4/4 (100%)`、`journalToolEndCount = 4/4 (100%)`、`hasAuthoritativeStepBindings = true`、`boundStepCount = 5/5 (100%)`、`taskStateSnapshotCount = 1`、`verificationRecordCount = 1`、`causalBoundVerificationSteps = 1`、`sessionFenced = false`。
- **对照未启用语义校验的默认路径**：`Verification == nil` 时 `verificationRecordCount = 0`，`VerifyPassedState` 诚实保持 `UNKNOWN`（证实 `VerificationRecord` 属于 opt-in 行为，且 Phase 2 绝不伪造）。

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

## 2. ACI-P3-02：完整离线经验学习闭环 8 场景实测（`TestACIPhase3_02`）

全部 8 个核心场景均由**真实未修改 Core `runtime.Engine` 执行并落盘 SQLite**驱动，**0 个手工构造 Schema**：

| 场景编号 | 验证目标 | 实测结果 | 关键证据 |
|---|---|---|---|
| **Case 1** | 真实 Core SQLite 自动形成 `DiagnosticRepairSchema` | **PASS** | `VerificationRecord=passed` 门禁通过；从真实 `RawArgs` 生成结构化只读 `ProbeArgs`（`LegacyUnstructured=false`）；单次验证严格停留在 `SchemaCandidate`（`VerificationPassCount=1`, `CrossScopeRevalidated=false`） |
| **Case 2** | 局部验证通过但无只读消歧探针（不可泛化） | **PASS** | 拒绝合成通用 Schema，精确返回 `ErrLearningNonGeneralizableNoProbe` |
| **Case 3** | 独立跨会话/跨谱系复现与升级 | **PASS** | 同会话/同谱系重复复现被 `ErrReplicationNotIndependent` 拦截；独立会话+独立谱系复现后 `VerificationPassCount=2`、`CrossScopeRevalidated=true` |
| **Case 4** | 后续同根因新任务策略迁移 | **PASS** | 新目标会话通过 `RunGroundedSessionPipeline` 触发合理 `SUGGEST_PRECEDENT` / `NEED_DISAMBIGUATION` 迁移（Locator-Only，无隐私越界） |
| **Case 5** | 跨版本失效（`confirmed_stale`）与污染先例抑制 | **PASS** | 版本绑定变更后 L2 判定 `confirmed_stale` 强抑制；污染先例强制拦截 |
| **Case 6** | 相似症状不同根因（错误类比）检测 | **PASS** | 独立会话探针输出不匹配 -> `ReplicateLearnedPrecedent` 记录反例、写入 `AvoidWhen` 并将 `Schema.State` 转为 `SchemaNeedsRevision` |
| **Case 7** | 反例触发 L2 认知修订（`StatusConflicted`） | **PASS** | 写入竞争反向 `Polarity=-1` L2 `EpistemicItem`，后续同症状任务被确定性抑制为 `ACISuppressCandidate (ReasonL2Conflicted)` |
| **Case 8** | 真实 Core `BeginPrivacyDeletion` + `PurgeStep` 隐私清除无干扰 | **PASS** | 清除源会话后，目标任务管线输出与零先例对照管线**逐字节一致**：`ReportSHA256 = 69ea3f5c420f28074c63c0537ad7f823a69ec75655422869d3c905addce13cf0` |

---

## 3. ACI-P3-03：NEVI 冷启动与受控探索离线校准实测（`TestACIPhase3_03`）

- **确定性离线校准摘要哈希**：`CalibrationSHA256 = 8d283de6dee2134afb0a387505a9ebc40c3a0f1dac11a29581dee7a57bd60cbe`
- **生产防火墙与默认静默**：
  - `NEVIModeUncalibratedReal` 在无有效校准数据时保持保守静默（`ReasonNEVIUnknownOrInsufficient`）；
  - `NEVIModeControlledExploration` 在 `ProductionRuntime == true` 或非 `dev_calibration` split 下强制 fail-closed 拒绝；
  - 仅在通过全部前置硬门禁（隐私、L2、L4、Applicability、Gate 8）且唯一阻断原因为 `ReasonNEVIUnknownOrInsufficient` 时进入倾向得分 $p_s \in [0.20, 0.80]$ 的预注册分层探索；
  - `FitNEVICalibration` 强制拒绝任何含 `validation_holdout` / Stage 1 / TB2 记录或重复决策键的输入，且在样本不足冷启动阈值时保持 `Calibrated = false`。
- **三类分层离线仿真结果（0 付费调用）**：

| 仿真分层 | `Calibrated` | `SafetyBlocked` | IPW `PassLift` [95% 保守区间] | `ConservativeNEVILowTok` | `HarmRateUpperBound` | 转换后 `EvaluateACINEVI` 状态 |
|---|---:|---:|---|---:|---:|---|
| `applicable_positive_lift` | `true` | `false` | `+0.233 [+0.077, +0.389]` | `+1169.8` | `< 0.10` | `NEVIStatusConservativePositive` |
| `neutral_zero_lift` | `true` | `false` | 区间跨 0 | `<= 0` | `< 0.10` | 非正（保持静默） |
| `false_analogy_harm` | `true` | **`true`** | 负收益 | 熔断 | **`0.414` (> 0.10 上限)** | 强制 fail-closed 为 `NEVIStatusUnknown` |

---

## 4. ACI-P3-04：16 题不相交多文件评测语料实测（`TestACIPhase3_04`）

- **冻结清单路径**：`docs/cognitive-evolution/experiments/ACI-PHASE3/corpus-manifest.json`
- **冻结清单摘要**：`CorpusManifestSHA256 = 646001e6e6b7b74e7d5b2da0cd2d72b63b0c8af18d306da944df4ff1705399b4`
- **诚实标记**：`EmpiricalPassRateVerified = false`、`AllowPaidNetwork = false`、`NoBaseModelWeakening = true`
- **不相交性验证**：与 Stage 1（20 题）0 重叠；与 TB2 W13（13 题）0 重叠；`dev_calibration` 与 `validation_holdout` 之间源码模块名 0 重叠。
- **反答案泄露与外部 Verifier 三向验证**：16/16 任务全部通过独立外部 `python3` Verifier 三向检查（初始代码 FAIL、正确修复 PASS、捷径/错误补丁 FAIL），且 `VerbatimLineLeaks = 0`、`Max5GramOverlap = 0.0000`（远低于 `0.15` 上限）。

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
- 固化 Stage A（`dev_calibration`）与 Stage B（`validation_holdout`）隔离、ITT 主估计量、精确样本量与统计功效表（诚实标注 $N=8$ holdout `StatisticalClaimAllowed = false`，确认功效需 $N \ge 32/64$）、安全熔断、$\le 2$ 次上游恢复重跑 + Manski/Lee 边界、平衡区组随机化 + Prompt-Cache 隔离、`±2` token 对齐、既有 `exp002r-runner`/`runtime.Engine` 复用、固定模型 `deepseek-v4.1-flash-1017`（复用现有 Sub2API key）与一次性 Owner 启动授权门禁。

---

## 6. 诚实的就绪状态评估与显式保留的阻断项

- **Phase 3 交付状态**：**`ACI_PHASE3_EMPIRICAL_VALIDATION_READY`** — 全部五项 Phase 3 实证验证准备工作（真实 Core 观测与历史 DB 归因、真实 SQLite 8 场景经验学习闭环、NEVI 冷启动与受控探索离线校准、16 题不相交多文件语料与外部 Verifier/反泄露冻结清单、完整冻结四臂评测协议 v2）均已完成并通过离线 `-race` 全量验证。
- **诚实保留、绝不解除的生产与实证上线前置门禁**：
  1. `EngineID10Wired == false`：Phase 3 严格保持对 Core 生产执行路径 **0 编辑**；启动任何真实在线 Stage A/B 付费实验前，须在独立授权的下一步完成 `32-aci-phase3-empirical-readiness-design.md` §1.4 定义的**最小只读 step-boundary hook 接线**。
  2. `EmpiricalPassRateVerified == false`：尚未执行真实模型无记忆基线，绝不宣称 `30%–75%` 难度带已实测达成。
  3. `StatisticalClaimAllowed == false`（对当前 $N=8$ holdout Pilot）：确认性显著性优效结论须在扩展 holdout（$N \ge 32/64$）上获得。
  4. **既有 Core/生产阻断项原样保留**：`IDEP-P5-1..6`、`CE-11`、`COG-EXPERIENCE-STEP-DEADLOCK` 均未解除；未合并 `main`；未执行任何付费调用或自动启动实验。
