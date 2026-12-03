# 10 — 完成接地（Core `ClaimCoverage` 只读消费与六态显式分离 — Phase 6 收敛版）

- **状态**：`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`（`DF-5` + Owner §7；软提示原则已冻结，禁止未经授权升级为完成硬门；待 Carbon & Astra 独立审核）
- **核心代码与测试**：
  - [`internal/cogevo/eca/l3_metacog.go`](../../internal/cogevo/eca/l3_metacog.go)（`AssessCompletionGroundingFromCore`、`DiagnoseOfflineCorpusCompletion`、`declaresUnresolvedBlocker`）
  - [`internal/cogevo/eca/l3_loop_phase6_test.go`](../../internal/cogevo/eca/l3_loop_phase6_test.go)、[`internal/cogevo/eca/l3_l4_phase7_test.go`](../../internal/cogevo/eca/l3_l4_phase7_test.go)

---

## 1. Owner §7 六态严格分离模型

L3 完成接地严禁混淆运行时终止状态、模型自述、宿主验证状态与真实外部结果，所有输出显式拆分为六个正交维度：

| 维度 / 状态 | 代码字段 | 允许取值 | 权威来源 |
|---|---|---|---|
| **1. Runtime completed** | `RuntimeStatus` | `completed` / `failed` / `timeout` / `running` / `interrupted` | Core 运行时终止状态 |
| **2. Model claims success** | `ModelClaim` | `claims_success` / `declares_blocker` / `unclear` | 终末文本（经 `declaresUnresolvedBlocker` 否定词修正，`P5-L3-11`） |
| **3. Verification not run** | `VerificationOutcome = "not_run"` | 无 Core 必选主张/验证记录，或指纹陈旧/主张尚未落地 | Core `ClaimCoverage` / `VerificationRecord` |
| **4. Verification failed** | `VerificationOutcome = "failed"` | Core `cov.Rejected > 0` 或 `Verification.Status == "failed"` | Core `ClaimCoverage` / `VerificationRecord` |
| **5. Verification passed** | `VerificationOutcome = "passed"` | Core `cov.Complete() == true`（`Required > 0`）或当前指纹 `Verification.Status == "passed"` | Core `ClaimCoverage` / `VerificationRecord` |
| **6. Actual task outcome unknown** | `GroundTruthOutcome` | `reward_1` / `reward_0` / `unknown` | 仅当外部评估器返回 Reward 时已知，在线运行期恒为 `unknown` |

---

## 2. Phase 5 双审发现与 Phase 6 根因修复

| Finding ID | 原问题 | Phase 6 根因修复 |
|---|---|---|
| `P5-L3-01` (**P1**) | `AssessCompletionGroundingFromCore` 仅检 `cov.Stale == 0 && cov.Unsettled == 0`，忽略 `cov.Rejected`，将 Core 已拒绝必选主张误报为 `core_required_claims_confirmed` 且不发提示 | 直接消费 Core `cov.Complete()`、`cov.Missing`、`cov.Rejected`、`cov.Stale`、`cov.Unsettled`；`cov.Rejected > 0` 精确输出 `VerificationOutcome="failed"`、`VerificationState="core_claims_rejected"`、`RejectedClaimIDs` 并触发软提示 |
| `P5-L3-02` | 自写 switch 与 Core `verify.ClaimCoverage` 在 `ClaimRevalidated`、未固定指纹与空 `currentFingerprint` 上分歧，产生 `stale=[] unsettled=[]` | 完全镜像 Core `verify/claims.go:310-322`（调用 `c.Stale(currentFingerprint)` 与 `ClaimConfirmed || ClaimRevalidated`），保证 `MissingClaimIDs == cov.Missing` 且三类列表长度之和 1:1 等于 `len(cov.Missing)` |
| `P5-L3-03` (**P1**) | 正则完成状态机仍留在核心且产生全部 `EXP-011` Part 3 数值，`FromCore` 未在真实数据运行 | 将离线正则诊断重命名为 **`DiagnoseOfflineCorpusCompletion`** 并明确降格为“仅用于无宿主验证记录的历史语料回顾诊断”（`AssessCompletionGrounding` 仅保留弃用薄包装）；明确声明 `FromCore` 在 TB2 语料上的实证等级为 **`UNMEASURED`（`host_verified = N/A`，0 条记录）** |
| `P5-L3-04` | DF-5 必选主张提醒与 Core `agent/verifygate.go:208-213` 硬拒绝反馈重复且未定义调用点 | 明确调用点分工：Core `verifygate` 负责终态强门控，ECA `AssessCompletionGroundingFromCore` 仅作为**终态前（pre-completion）非阻塞软提示**或无必选主张的 `VerificationRecord` 软提醒；`BlocksCompletion` 恒为 `false` |
| `P5-L3-08`, `P5-L3-09`, `P5-L3-10`, Astra `F3-1/2/3/6` | `EXP-011` Part 3 混并任务产生辛普森悖论、未披露 72 无奖会话、`host_verified=0` 系硬编码常量、跨阶段 `IterativeEditCycles` 漂移、离线软提示 3/93 vs 3/93 灵敏度塌缩 | **撤回 `10:39-40` “R0 比 R1 更多迭代”与“R0 早早超时”无依据解释**（任务内分层对比：`completed_status` R0−R1 = `+1.90` 95% CI 跨零，`all_rewarded` R0−R1 = `−2.86` CI 不含零）；在 `EXP-012` 动态统计 `host_verified`（标注 `N/A`）、完整披露 72 无奖会话、对齐任务簇估计量、并同步报告离线软提示的灵敏度与 3/93 R1 潜在误报（禁止升级硬门） |
| `P5-L3-11`, **`P6-AUD-L3-02`** | 简单否定句已修，但 `, but`/`, however` 复合转折句吞掉后半句真实阻塞，按 `.` 切句又将 `"Nothing in runner.go remains broken."` 误判为阻塞并静默提示，且漏复数 `blockers` / `TODO remains` | Phase 7 改用 `reSentenceSplit`（不在文件扩展名 `.go`/`.py` 处断句）+ `reContrastiveSplit`（按 `, but`/`, however`/`yet`/`though` 切分转折子句）+ `FindAllStringIndex` 全量检查，并补入 `blockers?` 与 `todo remains?`（`TestPhase7L3_P6AUDL302_DeclaresUnresolvedBlockerAdversarial`） |
| **`P6-AUD-L3-03`** | 无必选主张落入 `VerificationRecord` 时，`Fingerprint:"fp1"` 在 `currentFingerprint==""` 下仍判 `passed`（与 `Claim.Stale("")==true` 不对称）；空 `Status` 拼出 `"core_verification_"` | 统一与 `Claim.Stale` 对称：`Fingerprint != "" && currentFingerprint == ""` 判为 `core_verification_stale_fingerprint` + `not_run` + 软提示；空 `Status` 归一为 `"core_verification_pending"`（`TestPhase7L3_P6AUDL303_VerificationFingerprintSymmetryAndPendingStatus`） |

---

## 3. 安全不变量与非声明边界

1. **`BlocksCompletion == false` 永久不变量**：未经 Owner 明确书面批准，绝不将任何 L3 软提示升级为完成硬门禁；
2. **不宣称完成率收益**：离线历史语料无真实宿主验证记录且离线软提示灵敏度极低（Youden $J \approx 0$），完成接地软提示对任务成功率的真实因果影响必须留待带宿主验证记录的在线对照实验检验。
