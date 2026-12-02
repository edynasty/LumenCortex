# 07 — L4：自适应学习与诊断-修复模式（Learning Architecture & Diagnostic-Repair Schema）

- **状态**：`PROPOSED_PHASE4_CANDIDATE`（新建文档 — Phase 4 §9 核心重点；无第二套学习存储，100% 兼容现有 `knowledge.Experience` 与 `Assertion` 契约）
- **原型代码**：`internal/cogevo/eca/l4_learning.go`
- **依赖与兼容**：直接复用 `internal/knowledge/{experience,assertions}.go`（`ExperienceProposal`, `Assertion`, `SafeExperienceText`）；零数据库迁移，零新表
- **对应实验**：`EXP-010` Part 5；跨会话在线学习验证见 [`EXP-002-R`](experiments/EXP-002-R-cognitive-control-and-learning.md) M2（`NOT_READY`）

---

## 1. 理论基础（Theoretical Foundation）

L4 综合了四项经过严格边界审视的认知与机器学习理论，以突破传统“精确动作宏回放”无法跨任务迁移的死结：

1. **解释导向泛化（Explanation-Based Generalization, Mitchell et al. 1986）与对比片段学习**：仅从“零失败的完美轨迹”提取经验无法识别何种前提真正解决了何种障碍。真正的可迁移知识源自**对比片段（Contrastive Episode）**：`失败障碍 (Impasse) → 只读诊断探针 (Probe) → 参数化修复 (Repair) → 外部验证从 Failed 跃迁至 Passed (Verification)`；
2. **结构映射理论（Gentner 1983 Structure-Mapping）**：跨任务迁移的基础不是表层字符串或具体文件路径（如 `app/old_service/main.py`），而是**关系型结构签名** `(Toolchain, FailureStage, ErrorFamily)`（例如 `python | import | modulenotfounderror`）；
3. **主动认识论探针（Active Epistemic Probing）防过泛化**：抽象化必然引入“症状别名（Symptom Alias）”风险——两个截然不同的根因可能打印相同的报错行（如 `ModuleNotFoundError` 既可能是依赖未安装，也可能是虚拟环境路径错误或本地文件遮蔽）。因此，在任何参数化修复之前强制绑定一条**无副作用只读消歧探针（`DisambiguatingProbe`）**；探针未命中预期线索则立即安全弃权，从机制上阻断负迁移；
4. **因果混淆识别与干预式置信度估计（Pearl `do`-calculus / Beta-Bernoulli UCB）**：在历史日志中，**观察胜率（Observational Win-Rate）存在严重的选择偏差与辛普森悖论（Simpson's Paradox）**——一条实际有害（$-0.15$ 因果效应）的策略若碰巧只在简单任务中被记录，其历史胜率可高达 74%；而真正有益（$+0.25$ 因果效应）的策略若只在困难任务上启用，历史胜率反而只有 59%。因此 L4 必须严格区分**观察计数**与**干预后验（`BanditPosterior`）**，通过 Beta-UCB 排序而绝不凭观察胜率自动淘汰知识。

---

## 2. 真实问题（Real Problem）

逐行审计 LumenCortex 现有 Experience 系统（`runtime/experience_execution.go:167`、`internal/session/experience_actions.go:68-92`）揭示了导致其 **TB2 调用率 = 0%** 的三重结构死锁（已在 Phase 4 §10 逐一源码复核）：

1. **完美轨迹死锁（9–16 步矛盾）**：`ValidateExperience` 要求 `Trace.Failed() == false`（零失败动作），同时 `ExtractExperience` / `actionSteps` 只捕获精确回放步骤；在真实编码任务中，Agent 探索必然包含失败尝试，导致真实排障经验几乎无法自动沉淀；
2. **精确参数哈希导致 0% 路径漂移迁移**：`internal/session/experience_actions.go:68-92` 对每个工具调用计算精确 `ArgsSHA256` 并在回放时要求工具名与完整参数逐字节一致；只要新任务的目录名、文件名或变量名发生任何变化（路径漂移），精确动作宏的迁移率即跌为 **`0.0%`**；
3. **无反例细化机制与盲目效用混淆**：旧设计缺少在反例出现时保留负证据并收紧适用边界（`AvoidWhen`）的闭环，且若直接用历史观察成功率打分或自动剪枝，会被难度混淆效应误导，把真正有益的高难排障策略误删。

---

## 3. 形式化定义（Formal Definition）

### 3.1 `DiagnosticRepairSchema` 七元组
$$\mathcal{S} = \langle \Sigma,\; P,\; \mathcal{A}_{\text{avoid}},\; \pi_{\text{probe}},\; \rho_{\text{repair}},\; \mathcal{V}_{\text{verify}},\; \langle \mathcal{P}_{\text{src}}, \mathcal{C}_{\text{neg}}, \mathcal{B} \rangle \rangle$$
其中：
- $\Sigma = (\text{Toolchain}, \text{FailureStage}, \text{ErrorFamily})$：结构签名（剥离具体文件路径与字面量）；
- $P \subseteq \text{knowledge.Assertion}$：1–3 条有界前提断言（直接复用 `MaxExperienceConditions = 3`）；
- $\mathcal{A}_{\text{avoid}}$：反例驱动的排除条件集（每次反例通过 $P \leftarrow P \land \neg C_{\text{counter}}$ 显式窄化）；
- $\pi_{\text{probe}} = (\text{Tool}, \text{CommandTemplate}, \text{ExpectedCue}, \text{SideEffectFree} = \texttt{true})$：强制只读消歧探针；
- $\rho_{\text{repair}} = (\text{Slots}, \text{StrategySteps}_{1..8}, \text{RiskLevel}, \text{RequiresHostGate})$：参数化修复策略（禁止具体路径、绝对路径与未受控高危操作）；
- $\mathcal{V}_{\text{verify}} = (\text{Assertion}, \text{ExpectedResult}, \text{CommandHint})$：必须从失败跃迁为通过的外部验证义务；
- $\mathcal{P}_{\text{src}}$：严格合取隐私血缘集合（对接 L2 隐私传播公理）；
- $\mathcal{C}_{\text{neg}}$：不可变反例记录数组（`CounterexampleRecord`）；
- $\mathcal{B} = (\text{ObsMatches}, \text{ObsSuccesses};\; \alpha, \beta)$：双轨统计后验，严格隔离观察计数与干预 Beta 后验（$\alpha_0 = \beta_0 = 1$）：
  $$\mathrm{UCB}_z(\mathcal{B}) = \min\!\left(1,\; \frac{\alpha}{\alpha+\beta} + z\sqrt{\frac{\alpha\beta}{(\alpha+\beta)^2(\alpha+\beta+1)}}\right)$$

### 3.2 完整七步学习闭环（Phase 4 §9 硬要求）
$$\text{Episode} \xrightarrow{\text{ExtractContrastive}} \text{Hypothesis} \xrightarrow{\text{BindProbe}} \text{Probe} \xrightarrow{\text{Parameterize}} \text{Repair} \xrightarrow{\text{Verify}} \text{Verification} \xrightarrow{\text{Interventional}} \text{Feedback} \xrightarrow{\text{AvoidWhen / Rev}} \text{Revision}$$

---

## 4. 核心算法（Core Algorithm）

实现于 `internal/cogevo/eca/l4_learning.go`：

1. **对比片段抽取（`ExtractContrastiveEpisode`）**：扫描单会话工具序列，允许前置探索失败，定位首个 `domain_execution` 失败 `FailIdx`、其后的只读探测 `ProbeIdx`、成功变更 `RepairIdx` 以及紧随变更的成功验证 `VerifyPassIdx`；
2. **模式合成与参数化（`SynthesizeSchema`）**：提取 `StructuralSignature`，通过 `sanitizeAndParameterize` 将相对路径抽象为 `{target_file}`、绝对路径抽象为 `{workspace_path}`，构造只读 `DisambiguatingProbe` 与 `ParameterizedRepair`，调用 `Validate()` 强制校验 `knowledge.SafeExperienceText` 与高危门控约束；
3. **零第二存储兼容适配器（`ToExperienceProposal`）**：将 `DiagnosticRepairSchema` 直接无损投影为现有 `knowledge.ExperienceProposal`（`Strategy` 按 `PROBE [...]` / `REPAIR: ...` / `VERIFY: ...` 编码，`AvoidWhen` 附加至 `Context`），并通过现有 `prop.Validate()` 契约校验——**彻底复用现有 Experience 存储与校验管线，绝不新建第二套学习数据库！**
4. **干预反馈与反例修订（`ApplyInterventionalFeedback`）**：
   - **探针未命中（`!probeMatched`）**：记录 `inapplicable_probe_mismatch` 作用域边界反例，**不惩罚**修复策略的 $\beta$（证明只读探针成功阻止了过泛化）；
   - **探针命中且验证通过（`verifiedSuccess`）**：$\alpha \leftarrow \alpha + 1$，合并去重 `ProvenanceSessions`；
   - **探针命中但验证失败（真反例）**：$\beta \leftarrow \beta + 1$，不可变追加 `CounterexampleRecord`，将 `distinguishingContext` 加入 `AvoidWhen` 窄化适用边界，递增 `DefinitionVersion` 并转入 `SchemaNeedsRevision`；
   - **低效用只警告不自删**：仅当干预暴露次数 $\ge 6$ 且 $\mathrm{UCB}_{1.28} < 0.35$ 时，标记为 **`SchemaLowUtilityAdvisory`（仅供人工/审查降权提示，绝不自动删除！）**。

---

## 5. 状态与数据结构（State & Data Structures）

核心类型全部位于 `internal/cogevo/eca/l4_learning.go`：
- `DiagnosticRepairSchema`、`StructuralSignature`、`DisambiguatingProbe`、`ParameterizedRepair`、`VerificationObligation`；
- `CounterexampleRecord`、`BanditPosterior`、`SchemaLifecycleState`（`candidate | validated | needs_revision | low_utility_advisory | rejected`）；
- `ToExperienceProposal() (knowledge.ExperienceProposal, error)`：直接桥接 Core 现有 `internal/knowledge` 包。

---

## 6. 安全不变量（Safety Invariants — Phase 4 §9 硬约束）

1. **绝不新建第二套学习存储**：所有持久化走现有 `knowledge.Experience` 与 `Assertion` 体系（`experienceProposalContractParityRate = 1.00`）；
2. **禁止自动高危执行**：`Validate()` 强制检查 `Repair.RiskLevel == "high" => Repair.RequiresHostGate == true`；任何高危操作必须通过既有 Host Approval / Sandbox / Workflow 审批，L4 永远仅作为 Soft Guidance 或经 Host 验证的参数化策略候选；
3. **禁止自动淘汰/删除**：`SchemaLowUtilityAdvisory` 仅做软标注，绝不自动删除或静默擦除历史模式与反例记录；
4. **强制无副作用探针与文本净化**：缺少 `SideEffectFree == true` 探针或包含绝对路径/敏感片段的模式直接被 `Validate()` 拒绝；
5. **严格遵守 L2 隐私撤销公理**：若 `ProvenanceSessions` 中任一源会话被围栏或物理删除，该模式立即进入 `PrivacyWithheld` 状态，严禁因另有其他验证会话而绕过删除义务；
6. **严禁把观察相关性伪装为因果收益**：`BanditPosterior` 显式拆分 `Observational*` 与干预 `Alpha/Beta`，任何非随机历史统计均不得称为因果提升。

---

## 7. 计算成本（Computational Cost）

- **对比片段抽取与模式合成**：单会话线性扫描 $O(|C|)$（`< 0.2 ms`），零模型调用；
- **结构签名匹配与 UCB 排序**：对 $M$ 条同签名候选仅需 $O(M)$ 标量计算（微秒级）；
- **探针开销**：在线运行时仅当候选模式匹配当前失败签名时，由模型或只读工具执行 1 次轻量只读检查（通常 $< 1\text{ s}$），避免盲目试错和破坏性编辑；
- **全套 20 场景 + 5 种子 × 400 轮混淆基准**：端到端执行耗时 `< 0.05 s`。

---

## 8. 可证伪假设（Falsifiable Hypotheses）

| ID | 假设陈述 | 层次 | 验证实验 | 证伪条件 | 当前状态 |
|---|---|---|---|---|---|
| **H-L4-1** | 精确参数宏在路径漂移场景下迁移率为 0%，而参数化 `DiagnosticRepairSchema` 在路径漂移下保持结构匹配并能在症状别名下凭只读探针安全弃权，且 100% 通过 `knowledge.ExperienceProposal.Validate()` | L1（算法与契约验证） | `EXP-010` Part 5 | 路径漂移迁移 $< 100\%$、症状别名误执行 $> 0\%$ 或契约校验失败 | **L1 合成验证 PASS**（`1.00 / 1.00 / 1.00`，明确**非生产有效性证明**） |
| **H-L4-2** | 在存在任务难度混淆（辛普森悖论）的历史数据中，观察胜率选择器会稳定选中真实有害策略，而干预式 `Beta-UCB` 稳定收敛至真实有益策略 | L1（反例仿真） | `EXP-010` Part 5 | 观察选择器未落入陷阱或 Beta-UCB 未能选出有益策略 | **L1 反例 5/5 种子证实**（观察选中有害 Schema A `5/5`，干预 UCB 选中有益 Schema B `5/5`，regret `0.0105`） |
| **H-L4-3** | 在真实模型跨会话任务流中，注入经前序会话验证提炼的 `DiagnosticRepairSchema` 相比裸会话与纯先例推送可提高修复成功率或降低恢复成本，且在反例任务上不引发负迁移 | L3（在线跨会话因果） | `EXP-002-R` M2 | 相比基线无显著改善，或在反例/别名任务上成功率下降 $\ge 2$ 题 | **`UNPROVEN`（待 `EXP-002-R` M2）** |

---

## 9. 实验结果（Experimental Results）

来源：`docs/cognitive-evolution/experiments/EXP-010/results/exp010-results.json`（Part 5，20 个结构迁移与别名反例场景 + 5 种子 × 400 轮辛普森悖论混淆仿真）：

### 9.1 迁移、探针消歧与 Experience 契约兼容（L1 算法与契约验证）

| 验证维度 | LC 精确动作宏基线 | ECA `DiagnosticRepairSchema` | 说明 |
|---|---:|---:|---|
| 9–16 步探索含失败轨迹死锁复现 | **确认死锁 (`true`)** | 解锁（对比片段显式接纳探索失败） | 复现 `Trace.Failed() == false` 阻断 |
| 跨目录/路径漂移迁移率（20 场景） | **0.0%** | **100.0%** | `ArgsSHA256` 逐字节失配 vs `{target_file}` 结构槽 |
| 症状别名（不同根因同报错）安全弃权率 | N/A | **100.0%** | 只读 `DisambiguatingProbe` 阻断负迁移 |
| `knowledge.ExperienceProposal.Validate()` 兼容率 | — | **100.0%** | 零第二存储，原生通过 Core 校验 |
| 反例保留 + `AvoidWhen` 窄化 + 零自动删除 | — | **PASS (`true`)** | 完整验证 `SchemaNeedsRevision` → `SchemaLowUtilityAdvisory` |

### 9.2 观察胜率 vs. 干预式 Beta-UCB 混淆反例（5 种子 × 400 轮）

| 维度 | Schema A（真实有害：`-0.15`） | Schema B（真实有益：`+0.25`） | 选中结果（5/5 种子） |
|---|---:|---:|---|
| 历史观察胜率（样本种子，存在难度混淆） | **73.75%**（90% 记录在简单任务） | 59.00%（95% 记录在困难任务） | 观察选择器误选 **`Schema_A_HARMFUL`（5/5 次！）** |
| 干预式 `Beta-UCB` 后验均值 | 33.33% | **73.82%** | `Beta-UCB` 稳定选中 **`Schema_B_HELPFUL`（5/5 次，regret `0.0105`）** |

---

## 10. 已知限制（Known Limitations）

1. **合成验证边界**：`EXP-010` Part 5 的 100% 指标属于 L1 算法契约与数学反例证明，**绝不能解释为真实模型上的跨任务迁移成功率**；
2. **规则化参数抽取覆盖有限**：当前 `SynthesizeSchema` 采用确定性词法规则剥离路径与分类工具链，对复杂多文件重构型修复只能提取粗粒度骨架，真实复杂语义泛化仍需模型参与假设提名（并受 Framework 外部探针与验证门控）；
3. **尚未评估模型基底漂移（`P10`）**：当底层 LLM 模型版本变更后，已验证 Schema 的迁移有效性是否退化尚未通过真实多模型回放测试。

---

## 11. 尚未解决的问题（Open Questions）

1. 在 `EXP-002-R` M2 跨会话在线实验中，模型拿到 `PROBE → REPAIR → VERIFY` 结构化提示后，是会忠实先执行只读探针再决定是否修复，还是会跳过探针直接照搬修复步骤导致症状别名失败？
2. 当一个 `StructuralSignature` 下存在多条竞争分支（`CompetingBranchIDs`）时，L3 应如何仅凭只读探针结果在零模型额外推理下选择唯一最匹配分支？
3. 在不触发 ADR-0023 数据库迁移的前提下，`AvoidWhen` 与 `BanditPosterior` 干预计数在进入生产候选（`ID-14`）时应以附加 JSON 字段落地还是先保持在研究侧遥测账本中？
