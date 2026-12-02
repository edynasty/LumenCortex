# 07 — L4：证据接地自适应学习与诊断-修复候选（Learning Architecture — DF-7 & DF-3）

- **状态**：`PHASE5_CONVERGED_CANDIDATE`（`DF-7` & `DF-3` 实施范围；**L4 学习内容与 `Beta-UCB` 均不冻结**；跨会话在线因果迁移严格保持 `UNPROVEN_OFFLINE_REQUIRES_EXP002R`）
- **原型代码**：[`internal/cogevo/eca/l4_learning.go`](../../internal/cogevo/eca/l4_learning.go)、[`internal/cogevo/eca/loop_min.go`](../../internal/cogevo/eca/loop_min.go)
- **Core 既有缺陷移交**：生产精确动作宏 9–16 步死锁已独立成文移交，不在本研究分支修改生产代码，见 [`19-core-defect-cog-experience-step-deadlock.md`](19-core-defect-cog-experience-step-deadlock.md)
- **对应实验**：[`EXP-011`](experiments/EXP-011-phase5-convergence-validation.md) Part 5（多因同症/过期教训消歧反例、DF-3 四边闭环、Beta-UCB 失效模式验证）

---

## 1. Phase 5 核心收敛：九阶段学习归因边界与 `DF-7` 四层证据学习

Owner §10 与 Opus（`OPUS-ECA-14/15/17/18/22/30/36`）、Astra（`P4-10/11/12/13`）明确指出：**绝不得将“路径槽位替换 (`{target_file}`)”混同为“真实跨任务迁移”**，也不得在缺乏在线反事实反馈下冻结 `Beta-UCB` 为自动经验选择器。

### 1.1 九阶段学习归因台账（Owner §10 强制区分）

| 阶段 | 含义 | Phase 5 离线验证状态（`EXP-011` Part 5） |
|---|---|---|
| 1. 片段闭合 (`Episode Closure`) | 严格递增 `Batch` 的 `attention.Resolve` 因果三元组 + `CausalPrecedentLinked` | **离线已验证**（拒绝 `echo > notes.txt + go test` 与倒序 `Batch`） |
| 2. 假设结构化 (`Hypothesis Structuring`) | 提炼 `SchemaCandidate` + 由真实探针输出派生 `ExpectedCue` | **离线已验证**（单片段仅候选态，异探针输出产异线索） |
| 3. 参数化泛化 (`Parameter Generalization`) | 将具体路径替换为 `{target_file}` / `{workspace_path}` | **仅合成契约验证（不宣称为真实跨任务迁移！）** |
| 4. 检索匹配 (`Retrieval Matching`) | `DF-3` Edge 1：L1 `NavIndex` 段落检索 → `PrecedentCandidate` | **离线已验证** |
| 5. 消歧探针检验 (`Disambiguating Probe`) | `EvaluateDisambiguatingProbe` 区分同症异因并受 `AvoidWhen` 守卫 | **离线已验证**（20/20 命中 A、20/20 拒 B、20/20 拦过期教训） |
| 6. 模型采纳 (`Model Adoption`) | 模型是否先执行只读探针再决定是否修复 | **`NOT_TESTED_OFFLINE`（待 `EXP-002-R`）** |
| 7. 真实任务迁移 (`Real Task Transfer`) | 跨真实仓库/任务流的正向解决率与成本净收益 | **`NOT_TESTED_OFFLINE`（待 `EXP-002-R`）** |
| 8. 验证反馈归因 (`Verification Feedback`) | `repairAttempted` 门控 + 反例会话并入 `ProvenanceSessions` + L2 Edge 4 | **离线不变量已验证**（未执行修复零信用、反例隐私完整） |
| 9. 信念修订与边界收窄 (`Revision & Scope`) | `AvoidWhen` 追加 + `DefinitionVersion++` + L2 对立极性冲突 + 零自删 | **离线已验证** |

### 1.2 `DF-7` 四层证据接地学习阶梯（不新建第二套学习存储）
1. **Tier 1（Raw Evidence）**：L1 原始 `Session Store` 与可丢弃按需索引；
2. **Tier 2（Verified Claims & Notes）**：Core `internal/verify.Claim` 与 `note_write`；
3. **Tier 3（`PrecedentEpisodeNote`）**：`DF-3` Edge 3 由 `CloseEpisodeNote` 将 `attention.Resolve` 闭合三元组锚定至精确 `Fail/Change/Success` 定位符，由模型撰写或审阅解释（非模板堆砌）；
4. **Tier 4（`CrossTaskStrategy`）**：`PromoteCrossTaskStrategy` 强制要求**来自 $\ge 2$ 个不同 `TaskID`** 的独立验证片段才允许晋升（同任务重复 2 次不晋升！），并保留全部合取来源 `ProvenanceSource`。

---

## 2. Phase 5 算法缺陷修订（完整响应双审）

实现于 [`internal/cogevo/eca/l4_learning.go`](../../internal/cogevo/eca/l4_learning.go) 与 [`loop_min.go`](../../internal/cogevo/eca/loop_min.go)：
1. **严格因果片段闭合（`OPUS-ECA-14` / `P4-10`）**：`ExtractContrastiveEpisode` 强制使用 `attention.Resolve` + 严格递增 `Batch` + `CausalPrecedentLinked`，彻底拒绝 `echo > notes.txt` + 无关 `go test` 或倒序 `Batch`；
2. **单片段仅候选态 & 观察驱动探针线索（`OPUS-ECA-15` / `P4-10`）**：`SynthesizeSchema` 恒初始化为 **`SchemaCandidate`**（需另一独立会话验证复现后才升 `SchemaValidated`）；`ExpectedCue` 直接从 `ep.Calls[ep.ProbeIdx].Result` 经安全净化派生（修复 `KEY=/abs/path` 净化边界），不同探针观测必得不同线索；
3. **破坏性修复完整高危覆盖（`OPUS-ECA-15/30`）**：吸收 Opus `reDestructiveRepair`，覆盖长参数 `rm --recursive --force`、`git checkout . / -- / -f`、`git restore`、`git reset --hard`、`curl | sh` 等，全部强制 `RiskLevel = "high"` 且 `RequiresHostGate = true`；
4. **真实消歧探针评估（Owner §10 / `OPUS-ECA-22`）**：新增 `EvaluateDisambiguatingProbe`，同时校验 `AvoidWhen` 排除守卫与实际探针输出是否匹配 `ExpectedCue`；
5. **反馈归因与反例隐私闭环（Astra `P4-11`）**：`ApplyInterventionalFeedback` 在 `!repairAttempted` 时绝不增加 `Alpha` 或晋升状态；凡记录反例或 `AvoidWhen` 守卫均将贡献 `sessionID` 并入 `ProvenanceSessions`，确保后续吊销该反例源会话时隐私传播完整；
6. **无损投影拒绝静默截断（Astra `P4-12`）**：`ToExperienceProposal` 当 `len(StrategySteps) + PROBE/VERIFY > 8` 或 `Context + AvoidWhen > 1024 B` 时显式返回 **`ErrProposalCapacityExceeded`**，绝不静默丢弃修复步骤或排除条件；
7. **DF-3 四边最小闭环（`OPUS-ECA-27`）**：`RunMinimalClosedLoopStep` 实码打通 `L1 Navigate → L3 Decide → DF-6 Typed Hint → CloseEpisodeNote → EmitL2CounterexampleItem → L2 EvalSnapshot (LogicConflicted)`。

---

## 3. 为什么 `Beta-UCB` 保持 `NOT_FROZEN`（修正 `P4-13` 并实证三大失效模式）

1. **修正 `P4-13` 数学口径**：
   - 在 Easy(50%: Null=0.90, A=0.75, B=0.95) / Hard(50%: Null=0.30, A=0.15, B=0.55) 混合世界中，Schema B 的真实均匀混合因果提升严格为 **`+0.15`**（$(+0.05+0.25)/2$，修正 Phase 4 误标 `+0.25`）；
   - 显式加入 `Null_NoIntervention` 第三臂（`OPUS-ECA-17`），分离 `ExpectedPseudoRegret >= 0`（样本种子 `0.0256`）与带 Bernoulli 噪声的 `InterventionalRegretVsOracle`；
   - 将固定 $z=1.5$ 升级为 anytime 置信界 $z(t)=\sqrt{2\ln\max(t,2)}$（`InterventionalUCBAt`），`5/5` 种子（及 50 种子复验中 **`50/50`**）均稳定纠偏观察选择器（观察误选有害 A `5/5`）。
2. **显式反例证明为何不得冻结 `Beta-UCB`（`SimulateBetaUCBFailureModes`，`EXP-011` Part 5）**：
   - **失效模式 1 — 固定 $z$ 饥饿锁死**：在 50 种子对比中，固定 $z=1.5$ 在 **`2/50` 种子**上因最优臂 B 首拉失败一次即永久锁死在 `Null` 臂（验证了我们在 Phase 5 自测中实捉的真实现象）；
   - **失效模式 2 — 非平稳漂移严重滞后（`OPUS-ECA-36`）**：当代码库演进使 Schema B 在 `t=200` 从 `+0.15` 退化为 `-0.25`（低于 `Null=0.60`）时，平稳 `Beta-UCB` 在后半段仍有 **`43.0%`** 的步数继续拉取已退化的 Schema B（后半段期望遗憾高达 **`0.1075`**）；
   - **失效模式 3 — 选择性采纳混淆（`OPUS-ECA-18`）**：当一条**真实因果提升 = `0.00`** 的安慰剂提示被模型选择性地在 85% 简单题上采纳、15% 困难题上忽略时，朴素“采纳 vs 忽略”归因会凭空捏造出 **`+0.4525`** 的虚假正向提升！

因此，`Beta-UCB` 在 Phase 5 **严格保留为非冻结研究候选**，仅作因果混淆反例教学与后续在线评估对比项，绝不作为生产自动经验选择器。

---

## 4. 安全不变量与开放问题

- **安全不变量**：(1) 零第二套学习存储；(2) 高危修复强制 `RequiresHostGate=true`（绝不自动高危执行）；(3) 零自动删除/剪枝（仅软标记 `SchemaLowUtilityAdvisory`）；(4) 反例会话完整纳入合取隐私血缘；(5) 任何溢出拒绝静默截断。
- **开放问题**：模型在 [`EXP-002-R`](experiments/EXP-002-R-cognitive-control-and-learning.md) 配对分叉任务中收到 `PROBE → REPAIR → VERIFY` 提示后，实际先执行探针的遵从率以及跨真实仓库任务的净收益，均须待在线实验实测。
