# 10 — L3：元认知监控与基于 Core 权威状态的软完成接地（Metacognition & DF-5 Core-Grounded Completion）

- **状态**：`PHASE5_CONVERGED_CANDIDATE`（`DF-5` 实施范围；原则 #5/#9/#10 已冻结；所有在线效用保持 `UNPROVEN_OFFLINE_REQUIRES_EXP002R`）
- **原型代码**：[`internal/cogevo/eca/l3_metacog.go`](../../internal/cogevo/eca/l3_metacog.go)（`AssessCompletionGroundingFromCore`）、[`internal/cogevo/monitor/{monitor,replay}.go`](../../internal/cogevo/monitor/monitor.go)
- **权威 Core 契约依赖**：`internal/taskstate/verification.go`（`State.ClaimCoverage`、`VerificationRecord`）、`internal/verify`（`Claim`、`ClaimConfirmed`）
- **对应实验**：`EXP-003`、`EXP-010`（Phase 4 冻结快照）、[`EXP-011`](experiments/EXP-011-phase5-convergence-validation.md) Part 3

---

## 1. Phase 5 关键收敛（`DF-5`：禁止第二套正则完成状态机）

Phase 4 暴露出两项关键缺陷（`OPUS-ECA-08/26`、Astra `P4-07`）：
1. **正则状态机脆弱性与 `echo pytest` 假验证漏洞**：在 `bash` 中打印 `echo pytest tests/a.py passed` 会误命中旧 `reECAVerify` 并翻转 `ObservedVerifyPass = true`，同时在 `CORPUS-F1` TB2 `completed` 切片上，`unresolved_domain_failure` 对 `reward=1` 产生 50% 误报；
2. **分母混用（`6.15 vs 6.25` 与 `N=35/66` 混置同一表格）**：Phase 4 在 `EXP-010` 中将全量有奖样本（`93 vs 93`）的 `meanIterativeEditCycles` 与仅限 `completed` 切片（`35 vs 66`）的计数放在同一列呈现，误导读者以为两者同一分母！

Phase 5 按 **`DF-5`** 作出架构级收敛：
- **唯一验证权威回归 Core Task State**：新增 [`AssessCompletionGroundingFromCore`](../../internal/cogevo/eca/l3_metacog.go)，直接消费 Core 既有的 `taskstate.State.ClaimCoverage(currentFingerprint)` 与 `taskstate.VerificationRecord`：
  - 若存在 Host/User 声明的 `Required` Claim，且任意项在当前 `currentFingerprint` 下为 `Stale` 或 `Unsettled`，产出至多一条软提示（`BlocksCompletion = false`）列出具体未确认 Claim ID；
  - 若无 Required Claim 但存在 `VerificationRecord`，仅在其状态非 `passed` 或指纹过时时产出软提示；
  - 若 Host 两者均未声明（例如无 Host 检查的 TB2 Harbor），返回 `no_host_verification_record` 且**不虚构第二套正则完成状态机**；
- **堵死 `echo` 伪验证漏洞（`P4-07` / `OPUS-ECA-08`）**：`ObserveCall` 中 `echo`/`printf`/`cat`/`head`/`tail` 既不可置位 `ObservedVerifyPass`（离线回放仅认 `eval_*` 权威工具），也不可清除 `TrailingDomainFailure`；
- **硬不变量不变**：`BlocksCompletion` 恒为 `false`（Owner 原则 #9/#10）；`IterativeEditCycles` 永仅作描述性遥测；模型声明 `declares_blocker` 时绝不催促。

---

## 2. `CORPUS-F1` TB2 全四群体分层审计（修正 `P4-07` / `OPUS-ECA-08` 分母混用）

来源：[`exp011-results.json`](experiments/EXP-011/results/exp011-results.json) Part 3（`258` 会话 / `14` 独立任务，按 **14 任务聚类自助法 [2,000 次确定性重抽样]** 计算 `R0 - R1` 均差的 95% 置信区间，不把同任务多次试验当作独立样本！）：

| 群体定义 | `N(R=0)` | `N(R=1)` | 任务数 | `meanIterCycles (R=0)` | `meanIterCycles (R=1)` | 差值 `R0 - R1` | 任务聚类 Bootstrap 95% CI | `trailingFail (R0 / R1)` | `softHintAdvised (R0 / R1)` |
|---|---:|---:|---:|---:|---:|---:|---|---:|---:|
| **Pop 1: `all_rewarded`**（全部有奖） | 93 | 93 | 14 | `6.53` | `6.59` | `-0.06` | **`[-3.89, +3.62]`（跨越 0）** | `4 / 3` | `3 / 3` |
| **Pop 2: `completed_status`**（仅正常结束） | 35 | 66 | 14 | `10.46` | `4.83` | `+5.62` | **`[+0.62, +10.25]`** | `3 / 1` | `2 / 1` |
| **Pop 3: `model_claims_success`**（口头宣称成功） | 25 | 54 | 13 | `11.32` | `5.76` | `+5.56` | **`[-0.81, +12.28]`（跨越 0）** | `1 / 1` | `1 / 1` |
| **Pop 4: `host_verified`**（含 Core `ClaimCoverage`/`VerificationRecord`） | 0 | 0 | 0 | — | — | — | TB2 Harbor 不写入 Core Task State | `0 / 0` | `0 / 0` |

> [!IMPORTANT]
> **严谨统计解读（回应 Opus `OPUS-ECA-08` & Astra `P4-07`）**：
> 1. 在 `all_rewarded` 全量（含超时/中途中断）上，`R=0` 与 `R=1` 的平均迭代编辑周期几乎相等（`6.53 vs 6.59`，95% CI `[-3.89, +3.62]`），因为大量 `R=0` 试验是早早失败或超时中断的；
> 2. 在 `completed_status` 子群上，未解出但跑完的 `R=0` 确实经历了更多迭代修改（`10.46 vs 4.83`，95% CI `[+0.62, +10.25]`），但成功任务平均仍需 **`4.83` 轮**失败后编辑修改！因此 **`IterativeEditCycles` 绝不可作为机械“死循环拦截”门槛**，否则会误杀大批正常调试的成功任务；
> 3. 收紧离线默认软提示为高特异性 `trailing_domain_failure` 后，误报率大幅下降（`completed_status` 上 `2/35` vs `1/66`，`HardBlocksInjected = 0`），而真实生产能力依赖 `DF-5` 的 `AssessCompletionGroundingFromCore` 读取 Core `ClaimCoverage`。

---

## 3. 安全不变量、计算成本与开放问题

- **安全不变量**：(1) `BlocksCompletion == false` 恒成立（硬阻断只属于 Host/User Workflow Required Checks）；(2) `echo pytest` 永不伪造验证通过（`EchoPytestFalseVerifyBlockedPass = true`）；(3) `DF5CoreClaimCoveragePass = true`（已验证 confirmed / stale / unsettled / blocker-exempt / empty-host 五种分支）；(4) 监控原语 `monitor.Replay` 遵守 `ResetOnOK` & `IgnoreDenied`（`CE-07` 修复已覆盖）。
- **计算成本**：每步 $O(1)$ 状态更新与 Core `ClaimCoverage` 遍历（$< 0.05\text{ ms}$，零模型调用）。
- **开放问题**：软完成接地提示在真实模型上是否会减少虚假完成、还是会诱发“过度修改破坏原正确解”，留待 [`EXP-002-R`](experiments/EXP-002-R-cognitive-control-and-learning.md) 配对分叉实验证伪。
