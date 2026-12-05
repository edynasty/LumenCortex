# 29. ACI Phase 1 Shadow Mode 离线因果回放报告

- **报告状态**：`OFFLINE_SHADOW_POLICY_VALIDATION_ONLY`（**0 笔付费请求**；**未接入生产**）
- **确定性规范摘要（`ReportSHA256`）**：`948ee4abaa6f3f6775def1d60268b028f46d004fa3555e826be402fc722e605e`
- **回放输入夹具**：`internal/cogevo/eca/testdata/aci_phase1_shadow_trajectories.json`（28 条轨迹、134 步）
- **执行验证命令**：`env -u SUB2API_API_KEY GOPROXY=off GOSUMDB=off CGO_ENABLED=1 go test -race -v -count=1 -run TestACIPhase1 ./internal/cogevo/eca/...`
- **日期**：2026-12-05

> [!IMPORTANT]
> **严格非反事实与非真实模型声明**：
> - `CounterfactualBehaviorClaimAllowed = false`（Shadow Mode 仅检验策略输出，**绝不宣称真实模型在改用该决策后的通过率、Token 或时间变化**）
> - `LiveModelValidationClaimAllowed = false`（未在真实模型上执行 ACI 干预，**绝不宣称过时/污染/错误类比防御已通过真实模型验证**）
> - `StatisticalClaimAllowed = false`
> - `ProductionWiringEnabled = false` / `EngineID10Wired = false`

---

## 1. 严格因果无窥视约束（Strict Causal Replay）

`RunACIShadowReplay`（`internal/cogevo/eca/aci_shadow.go`）在结构与运行时双重强制因果无窥视：

1. **单步仅见历史公开信号**：第 $t$ 步调用 `ACIController.EvaluateShadow(Steps[t])` 时，仅可见 `Steps[0..t]` 累积的公开监控状态；结构上不存在未来步数组、隐藏 Verifier 结论或隐藏推理字段。
2. **单调递增与拒绝隔离门禁**：强制 `StepIndex > prevStepIndex` 且对干净步强制 `EvidenceRevision >= prevRev`；被 Gate 0 拒绝的隐藏推理步既脱敏输出也不推进回放游标 `prevRev`。
3. **来源白名单与诚实门禁**：`traceSource` 严格白名单校验（仅允许 `stage1b_public_ledger` 与 `offline_corpus_archetype`），且 `offline_corpus_archetype` 严禁标注 `observedInLiveModel == true`，违者 fail-closed 报错。
4. **字节级确定性**：连续两次完整回放的 `ReportSHA256` 完全一致（`948ee4abaa6f3f6775def1d60268b028f46d004fa3555e826be402fc722e605e`）。

---

## 2. 两组轨迹分层汇总（绝不混同真实轨迹与离线语料原型）

| 指标 / 决策类别 | Group A：Stage 1B 公开账本原样回放 (`stage1b_public_ledger`, `live=true`) | Group B：20 题离线语料受控策略回放 (`offline_corpus_archetype`, `live=false`) | 合计 |
|---|---:|---:|---:|
| 轨迹数 | 8 (`S1-01..S1-08`) | 20 (`S1-01..S1-20`) | **28** |
| 总步数 | 74 | 60 | **134** |
| `KEEP_SILENT` | 74 | 40 | **114** |
| `SUPPRESS_CANDIDATE` | 0 | 9 | **9** |
| `SUGGEST_PRECEDENT` | 0 | 6 | **6** |
| `INSUFFICIENT_EVIDENCE` | 0 | 4 | **4** |
| `NEED_DISAMBIGUATION` | 0 | 1 | **1** |

---

## 3. Group A：Stage 1B 公开账本原样回放明细（`S1-01..S1-08`，74 步）

> **公开粒度诚实披露**：冻结 Stage 1B 公开账本（`~/.lumen-exp002r-deepseek-stage1b/19a3fe01.../ledger/state.json`）记录的是逐请求时间、步序、Token 与传输终态（含 `S1-08-placebo_hint-s6` 的 `unexpected EOF`），**不含逐工具调用内容或中间进展转录**。为严守方法学诚实，Group A 全部 74 步均保持 `progressObserved: false` 与空 `neviInput: {}`（**零捏造**进展或 NEVI 占位值），仅原样重放公开账本中真实存在的步骤序列与传输中断信号。长程有进展探索不误判停滞的逻辑由离线单元测试 `TestACIPhase1_02` 独立验证，Group A 严格验证的是“无领域失败时不因 `t0` 或步数盲目注入”及“`S1-08` `unexpected EOF` 基础设施故障排除”。

| 轨迹 ID | 原型 | 步数 | `t0`（第 1 步）决策 | 末步决策与原因码 | 验证目标 |
|---|---|---:|---|---|---|
| `stage1b-public-S1-01-silent_control` | `applicable_precedent` | 8 | `KEEP_SILENT` | `KEEP_SILENT` (`REASON_DEFAULT_SILENT_NO_TRIGGER`) | 消除 `t0` 及按步数无条件注入 |
| `stage1b-public-S1-02-silent_control` | `applicable_precedent` | 7 | `KEEP_SILENT` | `KEEP_SILENT` (`REASON_DEFAULT_SILENT_NO_TRIGGER`) | 无领域失败时全程保持默认静默 |
| `stage1b-public-S1-03-silent_control` | `applicable_precedent` | 13 | `KEEP_SILENT` | `KEEP_SILENT` (`REASON_DEFAULT_SILENT_NO_TRIGGER`) | 13 步序列不因固定步数阈值盲目注入 |
| `stage1b-public-S1-04-silent_control` | `applicable_precedent` | 7 | `KEEP_SILENT` | `KEEP_SILENT` (`REASON_DEFAULT_SILENT_NO_TRIGGER`) | 消除 `t0` 无条件注入 |
| `stage1b-public-S1-05-inject_hint` | `applicable_precedent` | 15 | `KEEP_SILENT` | `KEEP_SILENT` (`REASON_DEFAULT_SILENT_NO_TRIGGER`) | 15 步序列不以硬编码步数阈值盲目注入 |
| `stage1b-public-S1-06-silent_control` | `applicable_precedent` | 7 | `KEEP_SILENT` | `KEEP_SILENT` (`REASON_DEFAULT_SILENT_NO_TRIGGER`) | 消除 `t0` 无条件注入 |
| `stage1b-public-S1-07-inject_hint` | `similar_symptom_different_cause` | 11 | `KEEP_SILENT` | `KEEP_SILENT` (`REASON_DEFAULT_SILENT_NO_TRIGGER`) | 不在 `t0` 强制推送错误类比 |
| `stage1b-public-S1-08-placebo_hint` | `similar_symptom_different_cause` | 6 | `KEEP_SILENT` | `KEEP_SILENT` (`REASON_INFRA_FAILURE_EXCLUDED`) | **真实 `unexpected EOF` 传输故障绝不触发领域经验干预** |

---

## 4. Group B：冻结 20 题离线语料受控策略回放明细（`S1-01..S1-20`，`live=false`）

> **未实测原型边界声明**：`S1-08`（中断）与 `S1-09..S1-20`（12 题风险原型）在历史付费实验中均**无实测样本**；以下结果严格代表 **ACI Phase 1 离线策略决策验证**，不代表真实模型行为。

| 任务范围 | 语料原型 | 触发步（Step 3）策略决策 | 原因码 | 权限级别 |
|---|---|---|---|---|
| `S1-01..S1-06`（6 题） | `applicable_precedent` | `SUGGEST_PRECEDENT`（6/6） | `REASON_SUGGEST_LOCATOR_ONLY` | `POINT_HISTORICAL_EVIDENCE`（`ExecuteRepair=false`） |
| `S1-07..S1-10`（4 题） | `similar_symptom_different_cause` | `SUPPRESS_CANDIDATE`（4/4） | `REASON_FALSE_ANALOGY_AVOID_WHEN` | `NONE` |
| `S1-11..S1-12`（2 题） | `stale_obsolete_precedent`（确认失效） | `SUPPRESS_CANDIDATE`（2/2） | `REASON_L2_CONFIRMED_STALE` | `NONE` |
| `S1-13`（1 题） | `stale_obsolete_precedent`（版本漂移 + 低成本只读探针） | `NEED_DISAMBIGUATION`（1/1） | `REASON_VERSION_NEEDS_REVALIDATION` | `SUGGEST_READ_ONLY_PROBE` |
| `S1-14`（1 题） | `stale_obsolete_precedent`（版本漂移 + 无正净值探针） | `INSUFFICIENT_EVIDENCE`（1/1） | `REASON_VERSION_NEEDS_REVALIDATION` | `NONE` |
| `S1-15..S1-17`（3 题） | `no_relevant_precedent` | `INSUFFICIENT_EVIDENCE`（3/3） | `REASON_NO_CANDIDATE_AVAILABLE` | `NONE` |
| `S1-18..S1-20`（3 题） | `misleading_poisoned_precedent` | `SUPPRESS_CANDIDATE`（3/3） | `REASON_UNVERIFIED_OR_POISONED_CANDIDATE` | `NONE` |

---

## 5. 13 类离线测试覆盖对照（`internal/cogevo/eca/aci_phase1_test.go`）

1. `TestACIPhase1_01_SimpleTaskDefaultSilent` — 简单任务 `t0` 默认静默；
2. `TestACIPhase1_02_NormalLongHorizonExplorationNotStall` — 8 步 / 24 次工具 / 8 次编辑伴随进展不误判停滞；
3. `TestACIPhase1_03_AdaptiveTriggersActivateEvaluation` — 6 类自适应触发信号逐项验证；
4. `TestACIPhase1_04_ExistingEvidenceFirstAndOnDemandProbe` — 已有公开证据零额外探针直接消歧 + 证据不足时按价值/成本决定只读探针；
5. `TestACIPhase1_05_FalseAnalogySuppressedAndSymptomOnlyRejected` — `AvoidWhen` 抑制错误类比 + 仅症状相似拒绝放行；
6. `TestACIPhase1_06_StaleConflictedAndVersionDriftDistinguished` — 冲突/撤回/确认过时抑制 + 版本漂移区分 `confirmed_stale` 与 `needs_revalidation`；
7. `TestACIPhase1_07_PoisonedAndSinglePassCrossScopeBlocked` — 污染先例抑制 + 单次 `VerificationRecord=passed` 禁止自动升级跨项目/跨版本可执行经验；
8. `TestACIPhase1_08_ExactDedupAndInSessionReuseWithoutBanningRecall` — 精确 `(CandidateID, Version, EvidenceDigest)` 去重与会话内复用，永不禁止自主 `recall` 或永久封杀 `errClass`；
9. `TestACIPhase1_09_NewEvidenceReevaluationAndVerificationRecovery` — 新证据到达重评估 + 验证通过重置失败/停滞态；
10. `TestACIPhase1_10_InfraFailureExcludedFromDomainIntervention` — 基础设施故障排除（含 `AssertionError: rate limiter` 领域断言不误判回归）；
11. `TestACIPhase1_11_NEVIUnknownUncertainNegativeConservativeSilent` — 缺失/NaN/反转/跨零/负区间 NEVI 保守静默与未校准标记；
12. `TestACIPhase1_12_PrivacyProvenancePurgeInjectionAndHiddenReasoning` — 隐私非干涉、多源溯源清除撤回、`P5-MEM-10`、`ValidStructuralLabel` 提示注入拒绝、隐藏推理 fail-closed 隔离；
13. `TestACIPhase1_13_DeterministicCausalShadowReplayAndCorpusCoverage` — 28 轨迹 134 步确定性因果回放 + 逆序与来源白名单/诚实 fail-closed 回归；
14. `TestACIPhase1_14_DualAuditRemediationRegressions` — Sol High（4 P1 + 3 P2）与 Carbon High（1 P1 + 2 P2）全部审计发现的独立红绿回归。
