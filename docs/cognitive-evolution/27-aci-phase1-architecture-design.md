# 27. Adaptive Cognitive Intervention (ACI) Phase 1 — 架构设计规范

- **文档状态**：`ACI_PHASE1_DESIGN_AND_OFFLINE_RESEARCH`（仅研究与离线 Shadow Mode 实现；**默认不接入生产 Core/Desktop 执行路径**）
- **开发分支与基线**：`research/cognitive-aci-phase1`，基于 `907ab934`（`feat(cogevo): freeze 20-task isolated Stage 1 corpus, external verifiers, and MANIFEST.sha256 (G3)`）
- **历史实测证据来源（只读引用，不合并代码）**：`fix/exp002r-haiku-preflight@2860b99e`（`EXP002R_DEEPSEEK_STAGE1B_FINAL_POSTMORTEM_AND_ADAPTIVE_DESIGN.md`）及不可变公开账本 `~/.lumen-exp002r-deepseek-stage1b/19a3fe01...`
- **日期**：2026-12-05

> [!IMPORTANT]
> **零付费与零生产接线声明**：本阶段（ACI Phase 1）严格执行 **0 笔付费模型请求**、**不修改 Core 生产执行路径与 Desktop**、**不解除任何既有生产阻塞项**（`EngineID10Wired == false`、`IDEP-P5-1..6`、`CE-11`、`COG-EXPERIENCE-STEP-DEADLOCK` 全部保持 `OPEN`）、**不新建平行 Cognitive 体系**。

---

## 1. 分支基线对齐与历史证据分层

### 1.1 分支谱系对齐说明

`research/cognitive-aci-phase1` 从 `907ab934` 切出而非从 `fix/exp002r-haiku-preflight@2860b99e` 切出，原因如下：

1. `main (d0e631d4)` → `28da149c`（Phase 7 ECA 冻结）→ `3c8ede62`（最近一次改动 `internal/cogevo/eca/` 的残余缺陷修复）→ `907ab934`（冻结 20 题 Stage 1 离线语料、外部 Verifier 与 `MANIFEST.sha256`）包含了 **100% 经双审计通过的 ECA L1–L4 代码与冻结离线语料**。
2. `454253f6..2860b99e` 共 85+ 个提交属于 EXP-002-R 在线模型 Preflight / Canary / Subset 专属实验执行器与 Provider 适配代码；Owner 裁决正式结束本轮 EXP-002-R 付费实验并冻结该分支，不继续扩大 Provider 兼容性研发。
3. 因此，`research/cognitive-aci-phase1` 保持干净的 ECA 研究代码树，同时在文档、Shadow Mode 离线回放与测试中以**只读历史证据**方式引用 `2860b99e` 及公开 Stage 1B 账本（`S1-01..S1-08`），避免把已冻结的在线实验执行器带入 ACI 核心设计。

### 1.2 证据与断言的严格四层区分（Epistemic Discipline）

本设计及全部关联代码、测试、报告严守以下四层事实边界，禁止越级外推：

| 证据层级 | 范围与内容 | 允许的结论 | 明确禁止的断言 |
|---|---|---|---|
| **Tier 1：已实测结果** | 冻结 Stage 1B（`S1-01..S1-07` 完整三臂、`S1-08` `unexpected EOF` 中断、`S1-09..S1-20` 未执行；`201` 笔已结算 + 第 `202` 笔未确认锁仓）；Preflight `-04` Req #1 `TRANSPORT_ERROR`；`APPLICABLE_6`：`inject_hint` 较 `silent_control` `+15.7%` 请求、`+16.4%` tokens、`+6.9%` 时间；`COMPLETE_7`：三臂通过率均 `7/7 (100%)`；`reasoningCounterObserved = 114/201 (56.7%)` | 描述这 7 题在 DeepSeek V4.1 Flash High Thinking 下的观测表现与安全门禁表现 | 禁止作统计显著性声明（`StatisticalClaimAllowed = false`）；禁止将本地估算当作供应商实际账单；禁止宣称“整个 Cognitive 已产生正向收益” |
| **Tier 2：公开轨迹证据** | `silent_control` 在 `5/7` 题上零检索完成；`inject_hint` 在 `7/7` 题触发先例暴露、首步增加 `+58..+63` tokens；`placebo_hint` 首步仅 `+13..+14` tokens 却在 `APPLICABLE_6` 上带来 `+9.1%` total tokens；`S1-05` 单题占 `APPLICABLE_6` 额外 token 的大头（`+24,053 / +27,639`）；`S1-07` 中暴露于错误先例的 `silent_control`/`inject_hint` 较 `placebo_hint` 分别增加 `+67.8%` / `+79.0%` tokens；`S1-01` 出现已注入后再主动 `recall` | 指出已观测到的行为现象（高选择性自主拉取、单题放大、等字节不等 token、暴露后排错成本上升、双次检索） | 禁止读取或推测隐藏推理；禁止在无反事实对照时断言模型“为什么这么想” |
| **Tier 3：归因假设（未因果隔离）** | 将 `inject_hint` 超额开销归因于 Locator-Only 两阶段解引用 + 正文常驻上下文膨胀、安慰剂注意力扰动、题目难度天花板饱和等 | 作为驱动 ACI-01..ACI-05 架构改进的**工程工作假设**，并在未来四臂评测中设计对照检验 | **严禁将 Locator-Only 解释为“已证明的 87% 额外成本根因”**（在单题 `S1-05` 高方差与无等 Token/无解引用对照的 7 题样本下，该分解仅为与公开轨迹一致的归因假设） |
| **Tier 4：待验证设计（离线验证）** | ACI-01..ACI-05 策略控制器、区间 NEVI 门控、已有证据优先消歧、L2 版本/冲突/污染抑制、Shadow Mode 离线回放与 13 类单元测试 | 验证**策略决策逻辑、因果无窥视约束、安全/隐私/溯源/清除边界与回归稳定性** | **严禁宣称过时先例、污染先例或错误类比防御已通过真实模型验证**；严禁将 Shadow Mode 决策等价为真实模型反事实行为或收益 |

---

## 2. 既有 ECA 架构复用地图（不新建平行系统）

ACI Phase 1 全部代码位于既有 `internal/cogevo/eca/` 包内，作为 ECA L1–L4 之上的自适应干预决策与 Shadow 观测层：

| ECA 既有层级 | 复用文件与核心符号 | ACI Phase 1 的精确扩展方式 | 不触碰的冻结边界 |
|---|---|---|---|
| **L1 Episodic Evidence** | `loop_min.go`（`PrecedentEpisodeNote`, `BuildPrecedentFromNavAtTime`）、`hint_resolver.go`（`ResolveHintEnvelopeWithTargetRef`, `FormatPurgeSafeToolPayload`） | 消费既有 L1 候选标识（`CandidateID`, `Locator`, `LineageRoot`, `SourceSessionIDs`, `Version`）；通过已有证据优先检索减少不必要解引用 | 严守 `P5-MEM-10` 与 `Locator-Only`；不向持久化表或新数据库复制历史源码正文 |
| **L2 Epistemic & Revision** | `l2_epistemic.go`（`EpistemicVerdict`, `LogicalStatus`, `PrivacyStatus`, `EvidenceSnapshot`, `SnapshotWorld`）、`l2_core_bridge.go`（`ExtendCoreAssessment`） | 复用 `EpistemicVerdict` 与 `SuppressedClaimKeys`；扩展版本适用状态区分 `ConfirmedStale` 与 `NeedsRevalidation`；增加多因子验证准入检查（单次 `VerificationRecord=passed` 不自动升级跨项目/跨版本可执行经验） | 保留 Core `AssessCognition` 唯一权威；保留 `PrivacyWithheld` 非干涉语义；保留 `Withdrawn` 清除语义 |
| **L3 Metacognition** | `l3_metacog.go`（`L3SessionTracker`, `ErrorEtiology`, `ClassifyEtiology`, `ControlArm`, `NEVIProxyScore`, `ApplyL2Verdicts`） | 在 `ACISessionMonitor` 中组合 `L3SessionTracker`：分离模型请求/工具调用/编辑动作/真实进展事件；严格分离 `EtiologyInfra` 与 `EtiologyDomain`；验证通过后重置失败态；用精确 `(CandidateID, Version, EvidenceDigest)` 去重替代永久封禁 `errClass`；保留 `NEVIProxyScore` 未校准标注并增加统一效用单位的区间 `ACINEVIInterval` | 不破坏任何既有 `L3SessionTracker` 公共行为与测试；不把 `StepCount>=4` 或 `IterativeEditCycles>=2` 冻结为通用停滞规则 |
| **L4 Learning & Schemas** | `l4_learning.go`（`DiagnosticRepairSchema`, `DisambiguatingProbe`, `EvaluateDisambiguatingProbe`, `SelectApplicableSchemaForExecution`, `SchemaLifecycleState`） | 复用 `EvaluateDisambiguatingProbe` 与 `AvoidWhen` 守卫：先用**当前已观测公开执行证据**消歧，仅当证据不足且预期价值覆盖只读探针成本时输出 `NEED_DISAMBIGUATION`；严格区分 4 级建议权限 | 绝不赋予 ACI 直接执行修复权限；不自动晋升未经验证的 `SchemaCandidate` |
| **Typed Hint Channel** | `hint_channel.go`（`CognitiveHintEnvelope`, `HintLocator`, `BuildLocatorHintEnvelope`, `ProjectHintMessage`, `AuditChannelInvariants`, `ValidStructuralLabel`, `WithdrawnHintPlaceholder`） | 在 `BuildACILocatorHint` 中复用 `BuildLocatorHintEnvelope` 与 `ValidStructuralLabel`，仅附带受控非正文结构化适用标签（经提示注入、隐私、溯源、清除传播校验） | `LocatorOnlyNoPersistedProse == true`、`PurgeRemovesAllCopies == true`、`EngineID10Wired == false` 全部保持不变 |

---

## 3. 五大核心研究方向（ACI-01 ～ ACI-05）详细设计

### 3.1 ACI-01：Default-Silent 与自适应触发（Adaptive Triggering）

- **默认态**：任务启动（`t0`）与正常推进过程中，ACI 默认返回 `KEEP_SILENT`，允许模型自主探索与自主调用 `recall`；**严禁仅因为存在匹配先例就主动注入**。
- **严格四组概念分离**：
  1. **领域失败 vs 基础设施失败**：通过 `ClassifyEtiology`（及显式 `EventEtiology`）分离 `EtiologyInfra`（如 `unexpected EOF`、`TRANSPORT_ERROR`、HTTP 5xx、sandbox/auth/rate-limit）与 `EtiologyDomain`。基础设施失败**永不**累积领域失败计数，也**永不**触发领域经验干预（返回 `KEEP_SILENT` + `REASON_INFRA_FAILURE_EXCLUDED`）。
  2. **正常长程探索 vs 停滞/无效循环**：引入 `ProgressEvent`（如读取新文件/符号、定位新根因假设、测试失败断言集合缩减、阶段推进）。即使 `StepCount >= 6` 或 `IterativeEditCycles >= 2`，只要近期窗口内持续存在真实进展，仍判定为正常探索（`KEEP_SILENT` + `REASON_NORMAL_EXPLORATION_PROGRESSING`）。**不将 `StepCount >= 4` 或 `IterativeEditCycles >= 2` 写死为通用规则**。
  3. **模型请求数 vs 工具调用数**：独立记录 `ModelRequests` 与 `ToolCalls`，避免单步多工具并行被误判为多轮卡死。
  4. **编辑次数 vs 真实进展**：独立记录 `EditActions` 与 `EditsWithoutVerifyImprovement`；每次验证通过（`VerifyPassed == true`）立即重新评估并清空/重置对应未解决失败与停滞计数，防止历史失败状态“粘滞”导致误触发。
- **自适应触发信号集合（全部基于可观测公开信号，且任一阈值均为可配置、未校准默认参数）**：
  1. 同一问题反复未解决失败（`SameProblemFailureStreak` 达阈值且无进展）；
  2. 重复诊断或修复策略（同一 `StrategyFingerprint` 重复执行且结果无改善）；
  3. 多次编辑但验证无改善（`EditsWithoutVerifyImprovement` 达阈值且未见断言减少）；
  4. 持续停滞（连续多步既无新验证通过也无新进展事件）；
  5. 证据与当前假设明显冲突（`EvidenceHypothesisConflict == true`）；
  6. 有限预算下进展明显不足（剩余预算低于 `LowBudgetThresholdRatio` 且存在未解决领域失败且无近期进展）。

### 3.2 ACI-02：基于期望净值（NEVI）的干预收益评估

- **保留未校准声明**：既有 `NEVIProxyScore` 保持 `ProxyCalibrated = false`；ACI 新增 `ACINEVIInterval` 明确标注 `Calibrated = false`（在未来四臂实测校准前属于研究期保守门控，而非已验证概率模型）。
- **统一效用单位与无重复计费**：
  所有收益与成本统一折算到同一个显式标量效用单位 `UtilityUnit`（如 `equivalent_token_budget_units` 或显式配置的统一效用单位；禁止混合未换算的秒、步数与概率）。对候选 $c$ 与当前状态 $s$，使用区间 $[L, U]$ 表达不确定性：
  - **基础自主完成概率区间**：$P_0 = [P_0^{\text{lo}}, P_0^{\text{hi}}] \subseteq [0, 1]$（当模型自主推进顺利时 $P_0 \to 1$，干预增量空间趋零）；
  - **干预增量价值区间**（仅计入超出自主基线的边际收益，避免与 $P_0$ 重复计入）：$\Delta V = [\Delta V^{\text{lo}}, \Delta V^{\text{hi}}]$；
  - **四类互斥直接成本区间**（明确边界防止重复计费）：
    1. $C_{\text{retrieve}}$：触发检索/筛选开销（若在本次评估前已发生则记为沉没 0，防止重复扣减）；
    2. $C_{\text{deref}}$：一次 Locator 解引用开销（若先例已在当前会话读过则记为 0）；
    3. $C_{\text{context}}$：正文/提示驻留后续轮次的增量上下文成本；
    4. $C_{\text{disambig}}$：额外只读消歧探针开销（仅当需要新探针时计入；利用已有公开证据消歧时为 0）；
  - **两类风险期望损失区间**：
    1. $R_{\text{false\_match}}$：错误匹配/错误类比风险（含误导排错成本与未确认不确定性溢价）；
    2. $R_{\text{repeat}}$：重复干预注意力扰动风险（在近期已干预或预算紧张时抬升）；
  - **估计不确定性缓冲**：$U_{\text{penalty}} \ge 0$（由区间宽度或输入完备度决定）。
- **保守决策律（Conservative Interval Gate）**：
  $$\text{NEVI}_{\text{lo}} = \Delta V^{\text{lo}} - \left(C_{\text{retrieve}}^{\text{hi}} + C_{\text{deref}}^{\text{hi}} + C_{\text{context}}^{\text{hi}} + C_{\text{disambig}}^{\text{hi}} + R_{\text{false\_match}}^{\text{hi}} + R_{\text{repeat}}^{\text{hi}} + U_{\text{penalty}}\right)$$
  $$\text{NEVI}_{\text{hi}} = \Delta V^{\text{hi}} - \left(C_{\text{retrieve}}^{\text{lo}} + C_{\text{deref}}^{\text{lo}} + C_{\text{context}}^{\text{lo}} + C_{\text{disambig}}^{\text{lo}} + R_{\text{false\_match}}^{\text{lo}} + R_{\text{repeat}}^{\text{lo}}\right)$$
  - **缺失或非法输入**（如 `Known == false`、区间反转 `Low > High`、负成本、`UtilityUnit == ""`）：直接返回 `NEVIStatusUnknown`，决策降级为 `INSUFFICIENT_EVIDENCE`（保守保持静默）；
  - **区间全负**（$\text{NEVI}_{\text{hi}} \le 0$）：返回 `NEVIStatusConservativeNegative` → `KEEP_SILENT`；
  - **区间跨零 / 保守下界不足**（$\text{NEVI}_{\text{lo}} \le 0 < \text{NEVI}_{\text{hi}}$）：返回 `NEVIStatusUncertainOverlap` → `INSUFFICIENT_EVIDENCE`（保守静默）；
  - **仅当保守下界严格为正**（$\text{NEVI}_{\text{lo}} > 0$）：返回 `NEVIStatusConservativePositive`，才允许放行建议。
  - **禁止捏造**：代码中绝不硬编码宣称“真实校准过的概率表或精确美元常数”；所有区间均由调用方显式提供，缺省即 `UNKNOWN`。

### 3.3 ACI-03：低成本按需消歧（On-Demand Disambiguation）

- **禁止仅凭症状相似推导出同一根因**：`ErrorClass` 匹配仅是候选召回前提，永不足以放行 `SUGGEST_PRECEDENT`。
- **两阶段消歧顺序**：
  1. **阶段 1（零额外工具成本）—— 优先复用已有公开执行证据**：将当前会话已观测到的公开证据特征集合（`ObservedPublicCues`，如已读文件内容特征、报错栈结构、配置格式版本、已有单测输出）直接送入 `EvaluateDisambiguatingProbe` 与 `AvoidWhen` 检查：
     - 若命中任一 `AvoidWhen` 或存在明确反证（`ContradictingCues`）→ 直接 `SUPPRESS_CANDIDATE`（`REASON_FALSE_ANALOGY_AVOID_WHEN`）；
     - 若已有公开证据已覆盖全部必需消歧特征（`ExpectedCueFeatures`）→ 直接判定 `DisambiguationResolvedByExistingEvidence`，**零额外探针开销**进入后续 NEVI 评估。
  2. **阶段 2（按需只读探针）**：仅当已有公开证据不足以消歧，**且**候选定义了合法无副作用只读探针（`SideEffectFree == true` 且位于 `readProbeTools` 白名单），**且**探针增量价值区间保守下界覆盖探针成本区间上界时，才输出 `NEED_DISAMBIGUATION`（权限级别严格为 `AuthoritySuggestReadOnlyProbe`）；否则保守输出 `INSUFFICIENT_EVIDENCE` 或 `KEEP_SILENT`。
- **四级权限严格分离表**：

| 权限级别 | 枚举标识 | 允许动作 | ACI 是否可输出 | Core 权限门禁 |
|---|---|---|---|---|
| **Level 1** | `AuthorityPointHistoricalEvidence` | 指出受控历史证据 Locator 与适用条件标签 | 是（需 L2+消歧+NEVI 通过） | 只读展示；解引用仍走 `ResolveHintEnvelopeWithTargetRef` 隐私/围栏检查 |
| **Level 2** | `AuthoritySuggestReadOnlyProbe` | 建议执行一个无副作用只读消歧探针 | 是（仅在已有证据不足且值覆盖成本时） | 仅建议，不直接执行；执行需 Core 只读工具权限 |
| **Level 3** | `AuthorityRecommendRepairStrategy` | 在验证过且跨作用域适用条件全满足时建议修复策略方向 | 受限（仅多因子验证通过 + 同项目/兼容版本 + 显式允许） | 仅建议，不自动修改文件 |
| **Level 4** | `AuthorityExecuteRepair` | 直接修改代码/执行写操作修复 | **永不（ACI 恒为 `false`）** | 100% 由 Core 既有权限与工具执行系统门控 |

### 3.4 ACI-04：知识适用性与认知抑制（Knowledge Applicability & Epistemic Suppression）

- **复用 L2 判定**：直接消费 `EpistemicVerdict`（`LogicalStatus`, `PrivacyStatus`, `Usable`, `EffectiveSources`）与 `L3SessionTracker.SuppressedClaimKeys`。
  - `PrivacyWithheld` / `SourceFenced` → **隐私非干涉（与无候选不可区分）**：返回与 `Candidate == nil` 完全相同的公开决策（`INSUFFICIENT_EVIDENCE` + `REASON_NO_CANDIDATE_AVAILABLE`），不输出候选标识或隐私抑制诊断，防止公开轨迹泄露受保护先例的存在性；
  - `LogicConflicted` → `SUPPRESS_CANDIDATE`（`REASON_L2_CONFLICTED`）；
  - `LogicWithdrawn` → `SUPPRESS_CANDIDATE`（`REASON_L2_WITHDRAWN`）；
  - `LogicStale` → 结合版本契约进一步区分为 `ConfirmedStale` 与 `NeedsRevalidation`。
- **版本变化 ≠ 自动失效（且缺失版本默认 fail-closed）**：
  - 仅显式标记 `VersionCompatible` 的候选允许进入交付路径；未提供版本状态（`""`）与 `VersionUnknown` 一律 fail-closed 转入重验/证据不足。
  - `VersionConfirmedStale`（显式破坏性迁移 / schema 已被新版本取代 / 绑定检查确证失败）→ `SUPPRESS_CANDIDATE`（`REASON_L2_CONFIRMED_STALE`）；
  - `VersionNeedsRevalidation`（上游或仓库版本变化但尚无确证冲突）→ 先核对当前已观测公开证据是否命中 `AvoidWhen`/反证（命中则立即 `SUPPRESS_CANDIDATE`）以及精确去重；仅当尚未命中反证、已有证据未覆盖探针特征且存在通过 L4 安全检查（`SafeExperienceText` + 非破坏性命令）的低成本只读探针时转为 `NEED_DISAMBIGUATION`（`REASON_VERSION_NEEDS_REVALIDATION`）；否则 `INSUFFICIENT_EVIDENCE`。
- **防污染与多因子经验准入**：
  - 明确规定：**单次 `VerificationRecord = passed` 仅是部分可信证据**，绝不自动晋升为跨项目、跨版本可直接执行经验，也绝不晋升为 Level 3 `AuthorityRecommendRepairStrategy`（Level 3 要求 `SchemaValidated`、`VerificationPassCount >= 2`、`!RequiresHostGate` 且跨作用域已独立复验）。
  - 若候选被标记为 `Poisoned / Unverified / SinglePassCrossScopeUnqualified` 或 L4 `SchemaLifecycleState != SchemaValidated`，则拒绝晋升到 `AuthorityRecommendRepairStrategy`，对污染/未经验证/绕过校验类候选直接 `SUPPRESS_CANDIDATE`（`REASON_UNVERIFIED_OR_POISONED_CANDIDATE`）。
  - 跨项目或跨主版本复用必须满足独立复验（`CrossScopeRevalidated == true`）且保留完整来源溯源（`SourceSessionIDs` 非空）。
- **新证据到达触发重评估**：每个候选决策绑定 `EvidenceRevision` / `EvidenceDigest`。当新证据到达（新文件观测、新测试输出、新 L2 `SnapshotRevision`）时，允许对先前 `INSUFFICIENT_EVIDENCE` 或 `NeedsRevalidation` 的候选重新判定，并在状态反转为冲突/过时/撤回时立即抑制。

### 3.5 ACI-05：低开销认知传递与 `P5-MEM-10` 安全边界

- **严格维持 `Locator-Only` 与 `P5-MEM-10`**：
  - 任何 ACI 提示信封都通过 `BuildLocatorHintEnvelope` 构建（`LocatorOnly = true`），**零历史正文落盘**，不新建第二套记忆数据库；
  - 全部结构化适用元数据（如 `scope=...`, `ver=...`, `cue=...`, `avoid=...`）与规范化 `ErrorClass` 均单独通过 `ValidStructuralLabel`、禁止内嵌分隔符（`,` / `=`）、允许键白名单与提示注入守卫校验；被拒输入永不回显到公开 `Detail` 中；
  - 完整合取绑定全部权威来源会话闭包（`Candidate.SourceSessionIDs` ∪ `Locator.SessionID` ∪ `L2Verdict.EffectiveSources` ∪ `Schema.ProvenanceSessions` ∪ `Schema.Counterexamples`）并据此计算 `HintID`，任一来源被围栏/清除即通过 `WithdrawnHintPlaceholder` 撤回；`AuditChannelInvariants` 维持 `LocatorOnlyNoPersistedProse == true`、`PurgeRemovesAllCopies == true`、`EngineID10Wired == false`。
- **精确去重与会话内复用（不封杀自主检索）**：
  - 维护已发射三元组集合 **`(CandidateID, CandidateVersion, EvidenceDigest)`**（同时覆盖 `SUGGEST_PRECEDENT` 与 `NEED_DISAMBIGUATION`，防止 `A → B → A` 反复重发或重复探针刷屏）；
  - 区分真实重读事件（`NewlyReadPrecedentIDs` 刷新已读摘要）与累计已读集合（`AlreadyReadPrecedentIDs`），在证据状态未变时抑制重复推送且 `DereferenceRequired = false`；
  - **绝对不禁止模型正常自主 `recall`**（`AllowAutonomousRecall` 恒为 `true`），且**绝对不因单次推送就永久封禁整个 `errClass` 的未来检索**。

---

## 4. ACI 决策状态机与输入输出契约

### 4.1 确定性决策状态机

```mermaid
flowchart TD
    S0["Step Input (Public Signals Only)"] --> G0{"Hidden Reasoning Present?"}
    G0 -->|"Yes"| REJ["Fail-Closed Reject / Strip -> KEEP_SILENT"]
    G0 -->|"No"| G1{"Event Etiology == Infra?"}
    G1 -->|"Yes"| SIL_INFRA["KEEP_SILENT (REASON_INFRA_FAILURE_EXCLUDED)"]
    G1 -->|"No"| G2{"Verify Passed?"}
    G2 -->|"Yes"| RST["Reset Unresolved Failure & Stall -> KEEP_SILENT"]
    G2 -->|"No"| G3{"Adaptive Trigger Met?"}
    G3 -->|"No (Normal Progress / t0)"| SIL_DEF["KEEP_SILENT (REASON_DEFAULT_SILENT / PROGRESSING)"]
    G3 -->|"Yes"| G4{"Candidate Present & L2/Privacy/Scope Clear?"}
    G4 -->|"Withheld / Conflicted / ConfirmedStale / Poisoned"| SUP["SUPPRESS_CANDIDATE"]
    G4 -->|"NeedsRevalidation"| REV{"Low-Cost Read-Only Probe Valid?"}
    REV -->|"Yes"| DIS["NEED_DISAMBIGUATION (Level 2 Probe)"]
    REV -->|"No"| INS["INSUFFICIENT_EVIDENCE"]
    G4 -->|"Applicable"| G5{"Duplicate (ID+Ver+Evidence) or Already Read?"}
    G5 -->|"Yes (Unchanged Evidence)"| SIL_DUP["KEEP_SILENT (REASON_DUPLICATE / ALREADY_READ)"]
    G5 -->|"No"| G6{"Existing Public Evidence Disambiguates?"}
    G6 -->|"AvoidWhen / Contradicted"| SUP_FA["SUPPRESS_CANDIDATE (REASON_FALSE_ANALOGY)"]
    G6 -->|"Insufficient Evidence"| G6B{"Read-Only Probe Value > Cost?"}
    G6B -->|"Yes"| DIS
    G6B -->|"No"| INS
    G6 -->|"Disambiguated"| G7{"NEVI Interval Conservative Lower Bound > 0?"}
    G7 -->|"Unknown / Overlap"| INS
    G7 -->|"Negative"| SIL_NEVI["KEEP_SILENT (REASON_NEVI_NEGATIVE)"]
    G7 -->|"Positive"| SUG["SUGGEST_PRECEDENT (Locator-Only, Level 1/3, ExecuteRepair=false)"]
```

### 4.2 核心输入输出契约

- **输入 (`ACIStepInput`)**：仅包含公开可观测字段——步序号、事件时间、请求/工具/编辑/进展/验证计数、病因分类、当前错误类、策略指纹、剩余预算比例、已观测公开证据特征、已读先例集合、证据修订号与摘要、候选先例（附带 L2 `EpistemicVerdict`、版本契约状态、验证来源与范围、L4 消歧探针与 `AvoidWhen`、显式 `ACINEVIInput` 区间）。结构上不包含任何未来步、隐藏 Verifier 结论或隐藏推理正文（并提供显式 `ContainsHiddenReasoning` 拒绝守卫）。
- **输出 (`ACIShadowDecision`)**：
  - `Decision`：`KEEP_SILENT` | `INSUFFICIENT_EVIDENCE` | `SUPPRESS_CANDIDATE` | `NEED_DISAMBIGUATION` | `SUGGEST_PRECEDENT`
  - `ReasonCode`：结构化确定性原因码（用于离线审计与 Shadow Replay 归因）
  - `AuthorityLevel`：四级权限边界（`ExecuteRepairAllowed` 恒为 `false`）
  - `AllowAutonomousRecall`：恒为 `true`（永不封杀自主检索）
  - `NEVI`：区间评估结果与 `Calibrated == false` 标记
  - `HintEnvelope`：仅在 `SUGGEST_PRECEDENT` 时非空，严格为 `LocatorOnly == true` 且通过 `ValidStructuralLabel` 与注入校验
  - `ProbeSuggestion`：仅在 `NEED_DISAMBIGUATION` 时非空，严格为无副作用只读探针

---

## 5. 未校准参数登记表（Uncalibrated Research Parameters）

所有默认阈值均属于 **Phase 1 离线研究初值**（`Calibrated = false`），必须显式可配置，禁止宣称为经验定律：

| 参数字段 | 默认初值 | 含义 | 校准前提 |
|---|---:|---|---|
| `SameProblemFailureThreshold` | `2` | 同一问题连续未解决领域失败次数阈值（仅在无近期进展时触发） | 需在非饱和长程多文件任务中校准 |
| `RepeatedStrategyThreshold` | `2` | 同一策略指纹重复且无改善次数阈值 | 同上 |
| `EditsWithoutImproveThreshold` | `2` | 多次编辑且验证失败集合无缩减阈值（有进展则清零） | 同上 |
| `StallNoProgressSteps` | `3` | 连续既无验证通过也无任何进展事件的步数窗口 | 同上 |
| `LowBudgetThresholdRatio` | `0.35` | 剩余预算比例低于此值且无进展时进入低预算评估 | 需按真实任务预算分布标定 |
| `MaxHintMetadataTags` | `6` | Locator 信封中受控非正文适用标签数量上限 | 需在等 Token 安慰剂对照中评估开销 |
| `NEVIProxyScore` / `ACINEVIInterval` | 无硬编码常数 | 必须由调用方提供显式效用区间，缺省即 `UNKNOWN` | 需未来四臂实测数据拟合 |

---

## 6. Core 兼容性与未来接线前提（全部既有阻塞项保持 OPEN）

ACI Phase 1 仅在 `internal/cogevo/eca/` 内提供离线研究与 Shadow Mode 能力，**不接入** Core `Engine`、`runtime/executor.go` 或 Desktop。若未来在获得新实测证据后考虑接入 Core，必须先独立关闭既有冻结阻塞项（参见 `docs/cognitive-evolution/25-eca-architecture-freeze-and-deferral.md`）：

1. **`EngineID10Wired == false`**：生产引擎尚未接线 `cognitive_hint` 消费与投影路径；本阶段保持 `false`。
2. **`IDEP-P5-1..6`**：包括 Core `session/purge.go` 对 `cognitive_hint` 与 `derived_origins` 的统一物理清除、单事务 `CommitToolResult + AdmitRequest` 暴露原子性、`Store.Projection` 行级撤回闭环等；全部保持 `OPEN`。
3. **`CE-11` 与 `COG-EXPERIENCE-STEP-DEADLOCK`**：Core 经验记录步间死锁与持久化兼容问题保持 `OPEN`，本阶段禁止绕过或隐瞒。
4. **验证门禁**：在未通过未来四臂非饱和真实模型评测（见 `28-aci-future-4arm-evaluation-design.md`）并取得 Owner 正式批准前，ACI 不得进入生产默认路径。
