# 26 — Research Convergence 残余 Finding 统一收敛台账（Residual Finding Register）

- **基准输入**：
  - Carbon Phase 7 最终架构审核（[`FINDING_LEDGER.md`](../../wt/cognitive-eca-phase7-audit-28da149c/docs/reviews/cognitive-evolution/phase7-architecture-final-review/FINDING_LEDGER.md)）：`P7-L2-01`、`P7-L2-02`、`P7-EXP002R-01`、`P7-DOC-01`（共 4 项）
  - Astra Phase 7 独立复验（[`FINDING_REVERIFICATION_MATRIX.md`](../../wt/cognitive-eca-astra-phase7-28da149c/docs/reviews/cognitive-evolution/astra-phase7/FINDING_REVERIFICATION_MATRIX.md)、[`EXP002R_READINESS.md`](../../wt/cognitive-eca-astra-phase7-28da149c/docs/reviews/cognitive-evolution/astra-phase7/EXP002R_READINESS.md)、[`slices/l2/REPORT.md`](../../wt/cognitive-eca-astra-phase7-28da149c/docs/reviews/cognitive-evolution/astra-phase7/slices/l2/REPORT.md)、[`slices/learning/LEARNING_SLICE_REPORT.md`](../../wt/cognitive-eca-astra-phase7-28da149c/docs/reviews/cognitive-evolution/astra-phase7/slices/learning/LEARNING_SLICE_REPORT.md)）：51 项矩阵中 **35 `CLOSED_VERIFIED`**、**10 `PARTIALLY_RESOLVED`**、**2 `PRODUCTION_BLOCKER`**、**1 `OPEN`**、**3 `ACCEPTED_LIMITATION`**，加上历史不变量 `CE-01`/`URC-17`（`UNVERIFIABLE`）及 `EXP-002-R` 准入缺口（`ADM-06` / `G2` / `G3` / `G4`）。
- **状态纪律**：
  - 本台账**绝不擅自关闭** Astra 或 Carbon 尚未认可的任何 Finding；
  - 凡在本次工程准备阶段修复的缺陷，最高标注为 **`CANDIDATE_FIXED_PENDING_AUDIT`**，等待 Astra 与 Carbon 独立复验；
  - 生产阻塞项**绝不降级或重新归类为研究限制**。

---

## 1. 跨审计重复根因去重映射

| 去重根因组 | 关联原始编号（完整保留） | 根因说明 |
|---|---|---|
| **RC-01（L2 桥接语义细节）** | Carbon `P7-L2-01`；Astra `L2-P6-02`（注记）& `slices/l2/REPORT.md` §6.6 | `ExtendCoreAssessment` 缺少多跳最弱前提 `EvidenceRank`/适用度上界传播、豁免了 `StatusQualified` 与空状态（而 Core 要求 `Status=="active"`）、且未将 `Experience.Origin.Source.SessionID` 纳入 provenance 会话集合。 |
| **RC-02（Core 2.0 文档 SHA 抄录与冲突树锚点）** | Carbon `P7-DOC-01`；Astra `P6-CORE20-01` | `14-core-2.0-integration.md` §10 中 `feat/core-host-contract-v1` 的 Commit SHA 漏写 1 位十六进制字符（39 位 vs 40 位 `9ccc20075de0f07d472e2d250348a4cb66df16c` 实测应为 `9ccc20075de0f07d472e2d250348a4cb66df616c`），且冲突树哈希需显式标注精确 ref 拼写与提交锚点。 |
| **RC-03（L2 输入规模与深链内存治理）** | Astra `L2-P6-09`（残余）；Astra `slices/l2/REPORT.md` §4 & §6.1；Owner §4 深链内存指令 | `g.oversized` 仅覆盖子句数与子句宽度，漏掉 `MaxGraphItems`/`MaxGraphLocators` 在诊断模式（`enforceBounds=false`）越界后仍通过 `EvalWithExposureGate`；同时 `\|S\|=N` 深链全量物化 `EffectiveSources` 缺乏显式资源上界与 fail-closed 保护。 |
| **RC-04（EXP-002-R 在线执行器、20 题仓与预算/快照完整门禁）** | Astra `ADM-06` / `EXP002R_READINESS.md`（G2/G3/G4）；Carbon `P7-EXP002R-01` | 现有 `exp002r-runner` 仅有离线预检与回环代理，缺少真实研究态配对分叉 Agent 执行器、20 题冻结隔离任务仓与外部 Verifier、Token 与请求分列硬门禁及 `StateSnapshot` 深拷贝 `RecoveryAttemptSteps`。 |
| **RC-05（生产 `ID-10` 端到端接线、清除与恢复投影）** | Astra `P6-ID10-08`、`P6-ID10-09`（及 `P6-ID10-03..07` 中生产交付面）、`IDEP-P5-2`、`CE-11`、`URC-04`、`DF-6` | 共享 Core 生产文件零改动约束下，生产 Engine 的 `OriginCognitiveHint` 原子落库、`purge.go` `copyFilter`、选择性行级恢复投影与 Window W2 同事务交付均未上线（`EngineID10Wired=false`）。 |

---

## 2. 六类最终收敛台账

### 类别 1：EXP-002-R 实验阻塞（必须在本阶段工程闭环，进入双独立审核与 G4 申请）

| 原始编号 | 来源 | 级别 | 问题描述与实际影响 | 本阶段处置策略 | 目标状态（待审核） |
|---|---|---|---|---|---|
| **`ADM-06` / `G2-EXEC`** | Astra `EXP002R_READINESS.md` | **P0（实验阻塞）** | 尚无可执行的研究态配对分叉 Agent 运行器：无法执行“冻结工作区 → 运行至 $t^*$ → 冻结可观察状态 → 克隆隔离双臂/三臂 → 独立运行 → 相同外部 Verifier → 收集原始指标与配对统计”。 | 实现 `internal/cogevo/exp002r/` 真实研究态配对分叉执行器，打通本地隔离工具 + `AdmissionProxy` + Mock Provider 全链路 E2E 演练，强制零跨臂泄漏与零隐藏推理状态。 | `CANDIDATE_FIXED_PENDING_AUDIT` |
| **`G3-CORPUS`** | Astra `EXP002R_READINESS.md` | **P0（实验阻塞）** | 仅存在 4 个合成骨架，缺少 Stage 1 冻结的 20 题独立非 TB2 隔离任务仓、配套外部确定性行为 Verifier 与 `MANIFEST.sha256`。 | 构建并冻结 20 题独立非 TB2 隔离任务仓（覆盖全部 5 类先例场景）+ 外部防作弊 Verifier + 零模型参考红/绿/作弊验证 + `MANIFEST.sha256`。 | `CANDIDATE_FIXED_PENDING_AUDIT` |
| **`G2-BUDGET-TOKEN`** | Owner §8 / Astra `EXP002R_READINESS.md` | **P1（实验阻塞）** | 现有代理仅计量请求数，未与 Token 硬预算分列持久化；需完整验证 14 项预算/故障门禁（含代理异常退出恢复、Token 上限、超时、中途停止与 fail-closed 不确定状态）。 | 扩展 `AdmissionProxy` 与 `BudgetConfig`：独立持久化 `TotalTokens` 与 `MaxTokens`（与 `MaxRequests`、供应商美元账单三者严格分离），补齐全部 14 项 fail-closed 实测用例。 | `CANDIDATE_FIXED_PENDING_AUDIT` |
| **`P7-EXP002R-01`** | Carbon `FINDING_LEDGER.md` | **P3（实验状态安全）** | `AdmissionProxy.StateSnapshot()` 未深拷贝 `RecoveryAttemptSteps`，调用方修改返回值会污染代理内部单次恢复步数防线。 | 在 `StateSnapshot()` 中使用 `maps.Clone(p.state.RecoveryAttemptSteps)` 深拷贝并补单测。 | `CANDIDATE_FIXED_PENDING_AUDIT` |
| **`G4-AUTH`** | Astra `EXP002R_READINESS.md` / Owner §11 | **P0（付费准入阻塞）** | 缺少包含精确 Commit/Tree SHA、20 题与 Verifier 清单、单因子臂定义、请求/Token/费用核算、统计方法、停止/恢复/隐私边界的 Stage 1 Owner 书面授权申请。 | 产出 `STAGE1-OWNER-AUTHORIZATION-REQUEST.md`，保持 `EXP-002-R = NOT_READY` 与 `AllowPaidNetwork = false`。 | `PENDING_DUAL_AUDIT_AND_OWNER_SIGN_OFF` |

### 类别 2：研究原型安全与正确性阻塞（本阶段定向修复并红绿验证）

| 原始编号 | 来源 | 级别 | 问题描述与实际影响 | 本阶段处置策略 | 目标状态（待审核） |
|---|---|---|---|---|---|
| **`P7-L2-01`** *(含 `L2-P6-02` 注记 & `slices/l2` §6.6)* | Carbon `FINDING_LEDGER.md` / Astra | **P2** | (1) `ExtendCoreAssessment` 缺少沿 `Dependencies` 的多跳最弱前提 `EvidenceRank`/适用度上界传播（高秩节点依赖 `CandidateOnly` 仍保留高秩并击败独立 `Current` 事实）；(2) 豁免了 `StatusQualified`/空状态（Core 要求 `Status=="active"`）；(3) 遗漏 `n.Experience.Origin.Source.SessionID` 来源会话。 | 在 `l2_core_bridge.go` 实现依赖闭包最弱前提 `EvidenceRank` 与 `BaseApplicability` 传播（固定点迭代，处理任意深度与环），移除 `StatusQualified` 豁免以严格对齐 Core `Status=="active"`，并将 `n.Experience.Origin.Source.SessionID` 纳入 `ProvenanceSessions`。 | `CANDIDATE_FIXED_PENDING_AUDIT` |
| **`L2-P6-09`（残余）** | Astra `FINDING_REVERIFICATION_MATRIX.md` / `slices/l2` §6.1 | **P2/P3** | 诊断模式（`enforceBounds=false`）下条目数 `> MaxGraphItems`（实测 16,385）或定位符数 `> MaxGraphLocators` 时未置位 `g.oversized`，导致 `EvalWithExposureGate` 返回 `err=nil` 放行；同时深链高基数会话（`|S|=N`）无显式资源上限与 fail-closed 拒绝。 | 将 `MaxGraphItems`、`MaxGraphLocators`、`MaxGraphDistinctSessions` 与估算源闭包物化上界（`MaxSourceClosureEntries`）统一纳入 `g.oversized` 与生产准入 fail-closed 检查，确保任何越界图在 `EvalWithExposureGate` 严格拒绝返回错误；建立明确的输入规模与资源上限契约。 | `CANDIDATE_FIXED_PENDING_AUDIT` |
| **`P6-AUD-L4-03`（残余）** | Astra `FINDING_REVERIFICATION_MATRIX.md` / `slices/learning` §5.2 | **P2** | 调用 `SynthesizeSchema` / `ApplyInterventionalFeedback` 时若调用方省略 `LineageRoot`（为空），不同 `SessionID` 的同源兄弟会话仍可能被错误晋升为 `SchemaValidated`。 | 收紧 `l4_learning.go` 晋升边界：当 `OriginLineageRoots` 缺少显式确认血缘或反馈缺少非空 `LineageRoot`（`LineageRoot == ""`）时，**fail-closed 拒绝自动晋升**（记录 `lineage_root_missing_fail_closed` 原因并保持 `SchemaCandidate`），并更新 `07-learning-architecture.md` 契约说明。 | `CANDIDATE_FIXED_PENDING_AUDIT` |
| **`L2-P6-08`（残余）** | Astra `FINDING_REVERIFICATION_MATRIX.md` / `slices/l2` §6.2 | **P2** | `CollectKeys().Sessions` 仅列出直接会话，未展开派生祖先；虽现有 `SQLiteSnapshotWorld` 与 `DerivedSessionWorld` 端到端安全，但严格按 `SnapshotKeys` 取数的第三方实现可能漏查祖先。 | 新增 `ExpandSessionKeys(base []string, w DerivedSessionWorld) []string` 辅助并在 `SnapshotKeys` / `SnapshotWorld` 接口契约文档明确要求世界侧必须展开完整派生祖先闭包（或在取数前调用 `ExpandSessionKeys`），补单测验证。 | `CANDIDATE_FIXED_PENDING_AUDIT` |
| **`P6-ID10-03` / `04` / `05` / `06` / `07`** | Astra `FINDING_REVERIFICATION_MATRIX.md` | **P2/P3** | Astra 对 Phase 7 候选源码/自测已核查结构化标签、定位符去重、无效步号/TTL、Window W2 复查及多源信封登记，但部分项因“未以独立探针覆盖所有宿主入口”及“研究层非 Engine 原子事务”评为 `PARTIALLY_RESOLVED`。 | (1) 研究态明确登记：`EXP-002-R` 隔离执行器仅使用明确授权、隔离、零真实敏感信息的合成先例库，并在每次定位符解析时通过研究态隔离 `LocatorResolver` 强制校验白名单任务归属、实时撤销状态与零越权读取，**绝不偷偷引入生产路径或绕过 `ID-10`**；(2) 宿主/Engine 原子交付面保留在类别 3（`IDEP-P5-2`），不擅自关闭。 | `RESEARCH_ISOLATION_ENFORCED_PROD_OPEN` |

### 类别 3：Core 生产集成阻塞（严禁改动共享生产文件，绝不重新分类为研究限制）

| 原始编号 | 来源 | 级别 | 问题描述与实际影响 | 归属集成依赖 | 强制状态 |
|---|---|---|---|---|---|
| **`P6-ID10-08`** | Astra / `CE-11` / `URC-04` | **P1（生产阻塞）** | `internal/session/purge.go:502-510` `copyFilter` 未纳入 `'cognitive_hint'` 行清理；未格式化写入与共享 Core 通用物理清除尚未接线。 | **`IDEP-P5-2`** | **`PRODUCTION_BLOCKER_OPEN`** |
| **`P6-ID10-09`** | Astra / `CE-11` / `P5-MEM-13/14` | **P2（生产阻塞）** | Core `Store.Projection` 命名目标行后返回保守 `incomplete_lineage` 而非选择性 `Withheld=[1]`；生产恢复、压缩及 `OriginCognitiveHint` 进入 Engine 的原子交付与 `Echo` 豁免未接线（`EngineID10Wired=false`）。 | **`IDEP-P5-2`** | **`PRODUCTION_BLOCKER_OPEN`** |
| **`P6-AUD-DEADLOCK-01`** | Astra / `OPUS-ECA-21` / `URC-14` | **P2（生产开放缺陷）** | Core 生产代码 `MaxExperienceSteps=16` 与 `apply_experience <= 8` 及精确 `ArgsDigest` 契约仍未统一（已移交方案 A2 规范 [`19`](19-core-defect-cog-experience-step-deadlock.md)）。 | **`IDEP-P5-5`** | **`OPEN`** |
| **`IDEP-P5-1/3/4/6`** | Core 2.0 Integration Ledger | **集成前置** | L1 权威读 API（`IDEP-P5-1`）、L2 WAL 快照与 `AssessCognition` 生产桥接（`IDEP-P5-3`）、Engine `NavIndex`/`L3SessionTracker` 生命周期接线（`IDEP-P5-4`）、Core 2.0 三处继承 `ID-09` 文件冲突解决（`IDEP-P5-6`）。 | **`IDEP-P5-1,3,4,6`** | **`BLOCKED`（待 Core 2.0 协调）** |

### 类别 4：非阻塞工程缺陷（选择性低风险修补或文档精确修订）

| 原始编号 | 来源 | 级别 | 问题描述 | 本阶段处置策略 | 目标状态（待审核） |
|---|---|---|---|---|---|
| **`P7-L2-02`** | Carbon `FINDING_LEDGER.md` | **P3** | `hasCleanNonStaleClause` 仅检查 `ownFenced` 与 `clause.fencedObs`，未排除依赖上游 `PrivacyWithheld` `Item` 的子句（仅影响诊断标签 `ContestedUnverified`，不影响 `Logical`/`Privacy`/`Usable`）。 | 在 `l2_epistemic.go` 中检查子句 `Item` 依赖是否已 `PrivacyWithheld`，补单测验证。 | `CANDIDATE_FIXED_PENDING_AUDIT` |
| **`L2-P6-05`（文档注记）** | Astra `FINDING_REVERIFICATION_MATRIX.md` / `slices/l2` §6.3 | **P2（文档级）** | `09-belief-revision.md` 定理 2 括号称新单边算子与 Phase 6 双边算子“二值稳定模型集合严格一一双射”；Astra 实测 `44/4,000` 含混合围栏子句的图中模型数相同但真原子集合不同（`unsafe=0`）。 | 精确修订 `09-belief-revision.md` 定理 2 表述：移除无条件严格双射宣称，明确限定无围栏/非混合子句图上的等价性，并如实记录混合子句图上的新参与语义差异与 0 不安全性质。 | `CANDIDATE_FIXED_PENDING_AUDIT` |
| **`P7-DOC-01` / `P6-CORE20-01`** | Carbon / Astra | **P3（文档级）** | `14-core-2.0-integration.md` §10 中 `feat/core-host-contract-v1` Commit SHA 漏写 1 位（`...66df16c` vs 实测 40 位 SHA），且冲突树哈希需绑定精确命令引用拼写与最新提交锚点。 | 修正完整 40 位 SHA，在最终冻结提交后重新执行三分支 `git merge-tree --write-tree` 并记录精确 ref 与树哈希。 | `CANDIDATE_FIXED_PENDING_AUDIT` |
| **Astra L2/L3/L4 切片 P3 观察** | `slices/l2` §6.4/6.5/6.7；`slices/learning` §5.1/5.3 | **P3（观察）** | (1) `Obs` 已撤销且物理缺失先判 `ObsExists` 返回 `Unknown`（非 `Stale`，均 `Usable=false`）；(2) `EvalBoundedDNFWithPrivacy` 丢弃错误细节（需原因时应调 `EvalWithExposureGate`）；(3) `sudo/timeout/nice` 包装前缀与 `fix-runner` 保守剥离。 | 顺手将 `Obs` 撤销优先判 `Stale`（与 File/Check/Item 审计语义统一）并记录其余非阻塞观察；不做无边界正则扩张。 | `DOCUMENTED_OR_MINOR_FIX` |

### 类别 5：已接受理论与历史限制（冻结边界，不再继续离线攻坚）

| 原始编号 | 来源 | 性质 | 冻结适用边界 |
|---|---|---|---|
| **`L1-AUD-04`** | Astra 矩阵 §2.5 | 已接受限制 | L1 索引单单元 64 KiB 截断上界；超过上界的大输出不保证索引召回。 |
| **`L1-AUD-05`** | Astra 矩阵 §2.5 | 已接受限制 | 嵌套路径与 300 B 伙伴调用头预算权衡；不保证保留任意深度的嵌套路径。 |
| **`L1-AUD-06`** | Astra 矩阵 §2.5 | 已接受限制 | 检索词切分与高频词退化边界；未覆盖纯常见词查询的退化保证。 |
| **WFS 保守漏判边界** | Owner §4 / Astra `slices/l2` §3 | 已接受理论限制 | 三值 WFS 仅捕获多项式可证安全下界（32,192 图 `unsafe=0`，紧度 `97.47%`），接受固有保守漏判，**不再追求稳定模型全集枚举**。 |
| **L2 深链内存复杂度边界** | Owner §4 / Astra `slices/l2` §4 | 已接受算法边界 | `\|S\|=N` 场景输出本身为 $\Theta(N\cdot\|S\|)$；以显式输入规模、会话数与源闭包物化硬上界 + fail-closed 拒绝管理，不再做无边界性能优化。 |
| **`CE-01` / `URC-17`** | Astra 历史不变量 | 永久不可验证 | 2026-12-02 历史 7 组 DB 事发前原始字节无法由后续 F1 快照证实，永久保持 `UNVERIFIABLE`。 |

### 类别 6：必须通过真实模型实验验证的假设（离线不可证，交由 `EXP-002-R` 检验）

| 假设 ID | 核心科学问题 | 离线现状 | 对应在线验证设计 |
|---|---|---|---|
| **`HYP-M1-PRIMARY`** | 在同等主动 `Recall` 工具底座下，于 $t^*$ 主动推送 Locator-only 历史先例提示（`inject_hint`）相对静默对照（`silent_control`）能否净提升独立 Verifier 通过率？ | 离线无法验证真实模型采纳、验证与纠偏行为。 | `EXP-002-R` Stage 1（20 题工程可行性/安全/计量试点）→ Stage 2（`N=120` 独立留出集，精确双侧配对符号检验）。 |
| **`HYP-M1-PLACEBO`** | 相对逐字节等长无信息安慰剂信封（`placebo_hint`），真实定位信息内容是否产生独立净增益（排除纯格式重聚焦效应）？ | 离线仅验证过等字节通道与零正文约束。 | `EXP-002-R` 次要机制对比（Holm-Bonferroni 校正）。 |
| **`HYP-NEVI-CAL`** | `NEVI` 理论估计量及其 `14.4 / 8.31 nats` 门控阈值是否对应真实的模型边际收益拐点？ | **`UNPROVEN / NOT_FROZEN`**。 | 收集 Stage 1/2 真实模型响应、定位符读取率、Token/时延/费用曲线后再评估校准。 |
| **`HYP-M2-SCHEMA`** | `DiagnosticRepairSchema`（含消歧探针与 `Beta-UCB` 抑制）能否跨任务真实提升修复成功率而不引入误迁移退化？ | **`NOT_FROZEN`**（真实 F1 仅 1/1 自匹配，零跨任务验证）。 | 严格隔离至独立 M2 队列，在 M1 验证通过后再单独预注册。 |
| **`HYP-L3-GROUNDING`** | 软完成接地提示（`DF-5`）在实际长程模型对话中是否减少未验证过早收尾，且不引发冗余循环？ | 离线 TB2 无 Core `ClaimCoverage`/`VerificationRecord`（0/258）。 | 后续结合 Core 2.0 `IDEP-P5-4` 与真实模型观测评估。 |
| **`HYP-COST-CACHE`** | 真实 DeepSeek V4.1 Flash 路由下追加式 `OriginCognitiveHint` 的前缀缓存命中率、Total Tokens、Effective Time 与实际 Sub2API 账单开销如何？ | 离线 Mock 无法代表真实供应商缓存与计费。 | Stage 1 工程试点重点计量与对账项（实际费用仅取自授权 Sub2API/上游账单记录）。 |

---

## 3. 实验依赖与阻塞映射核查（Owner §4 硬要求）

> 若实验实际依赖某个未修复机制，必须纳入实验准入门禁，绝不绕行。

1. **`EXP-002-R` Stage 1 是否依赖生产 `ID-10`（`IDEP-P5-2`）？**
   - **否，前提是严格限定在独立研究隔离环境**：Stage 1 运行于独立研究态执行器（`internal/cogevo/exp002r/`），不挂载 Core 生产 Engine/Desktop/CLI，不访问用户真实 `lumencortex.db` 或任何真实敏感会话；全部历史先例来自冻结、明确授权、零 PII 的合成任务先例库，且研究态 `LocatorResolver` 在工具调用期强制执行任务隔离白名单与实时撤销检查。
   - 若未来任何实验臂试图使用真实用户历史库或接入生产 Engine，则自动受 **`IDEP-P5-2` (`PRODUCTION_BLOCKER_OPEN`)** 硬阻断，禁止准入。
2. **`EXP-002-R` Stage 1 是否依赖 `COG-EXPERIENCE-STEP-DEADLOCK`（`IDEP-P5-5`）？**
   - **否**：Stage 1 单因子实验仅验证 L1 Locator-only 历史先例主动提示（M1），不启用 `apply_experience` 生产执行路径。
3. **`EXP-002-R` Stage 1 是否依赖 L4 `DiagnosticRepairSchema` / `Beta-UCB`？**
   - **否**：遵循 Owner §6 单因子原则，Stage 1 严禁混入 L4 跨会话 Schema 修改或 `Beta-UCB` 动态调参。
