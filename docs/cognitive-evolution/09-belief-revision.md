# 09 — L2：Core `AssessCognition` 扩展、一致性快照模型与非对称良基不动点语义（Phase 6 收敛版）

- **状态**：`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`（Phase 6 按 Owner §6 裁决与双审 `P5-L2-01..08`、`ORACLE-A..D`、`P4-04/05/06` 修订；待 Carbon & Astra 独立审核）
- **Owner §6 冻结架构边界**：
  1. **扩展 Core 的 `AssessCognition`，不建立第二套独立认知判断权威**：Core（`runtime/cognitive_assessment.go`、`internal/knowledge/knowledge.go`、`internal/knowledge/semantics.go`）维持节点生命周期、结构化 `Assertion{Kind, Target, Key, Value}`、`ClaimsConflict` 与 `EvidenceLevel` 的唯一权威；L2 仅通过 [`l2_core_bridge.go`](../../internal/cogevo/eca/l2_core_bridge.go) 将其扩展至多跳依赖与多源析取图；
  2. **较弱证据不能覆盖较强证据**：完整继承 Core `runtime/cognitive_assessment.go:225` 的非对称规则（`v.EvidenceRank >= u.EvidenceRank` 才可攻击 `u`）；
  3. **被 Fence 的来源在有效冲突判定中视为不存在**（`P5-L2-04` / `D-P5-3`）：消除围栏来源对洁净主张的侧信道与围栏-物理删除窗期翻转；
  4. **逻辑支持与隐私撤销严格分离**（Owner 原则 #7）：逻辑印证永不解除 `PrivacyWithheld`；
  5. **不一致快照不得返回可用结论**：任何获取失败、撕裂读、工作区指纹漂移或暴露复核失败均 fail-closed（`Usable=false, SnapshotConsistent=false, SnapshotVerified=false`）。
- **核心代码与独立 Oracle**：
  - [`internal/cogevo/eca/l2_epistemic.go`](../../internal/cogevo/eca/l2_epistemic.go)（求值器、双读稳定校验、Tarjan SCC 线性 `EffectiveSources`）
  - [`internal/cogevo/eca/l2_sqlite_snapshot.go`](../../internal/cogevo/eca/l2_sqlite_snapshot.go)（非测试 SQLite WAL 快照适配器，含 `WorkspaceFingerprint` 校验与 `derived_origins` 失败即停）
  - [`internal/cogevo/eca/l2_core_bridge.go`](../../internal/cogevo/eca/l2_core_bridge.go)（Core `AssessCognition` 扩展桥接）
  - [`internal/cogevo/eca/l2_oracle_test.go`](../../internal/cogevo/eca/l2_oracle_test.go)、[`internal/cogevo/eca/l2_sqlite_snapshot_test.go`](../../internal/cogevo/eca/l2_sqlite_snapshot_test.go)、[`internal/cogevo/eca/l2_phase6_test.go`](../../internal/cogevo/eca/l2_phase6_test.go)

---

## 1. Phase 5 双审根因与 Phase 6 修复摘要

| Finding ID | 原问题 | Phase 6 根因修复 |
|---|---|---|
| `P5-L2-01`, `P5-L2-02`, `ORACLE-A` | 运行期 8 子句 / 宽 6 截断对反方属**反保守上近似**（65 例假 `Applicable`、972 例排列翻转） | **删除全部运行期截断**：在入口 `NewEpistemicGraph(..., enforceBounds=true)` 严格拒绝越界条目（返回 `nil, ErrSupportBoundExceeded`）及全局上限（`MaxGraphItems=16384`、`MaxGraphLocators=131072`）；非严格诊断模式求值**全部子句与全部定位符**，实现 0 假可用、0 子句序翻转 |
| `P5-L2-03` | 未知反方（未执行检查/不可哈希文件/缺失观测）按闭世界视为未攻击且无显式提示 | 明确声明**闭世界冲突语义**（防止任意未验证声明否决已验证事实），并新增 `EpistemicVerdict.ContestedUnverified` 标注存在 `>= EvidenceRank` 的非围栏 `LogicUnknown` 反方 |
| `P5-L2-04`, `D-P5-3` | 被 Fence 反方仍将洁净主张判为 `Conflicted`，物理删除后又翻回 `Usable` | 先行计算静态正交隐私闭包 `priv[]`，再将 `priv[v] == PrivacyWithheld` 节点彻底排除在有效冲突参与集之外，洁净主张在围栏与删除窗期保持完全不变 |
| `P5-L2-05` | 裸 `EpistemicWorld` 仅读一次（违背文档双读校验描述），撕裂读仍返 `Usable=true` | `captureFromStaticWorld` 实现真实 **Capture + Re-Verify** 双读比对（任一键变动即 `Consistent=false` 全部 fail-closed），且保持 `SnapshotVerified=false`（诚实标注其非 MVCC，生产强制 `SnapshotWorld`） |
| `P5-L2-06`, `ORACLE-B` | Pass 2 陈旧传播重扫与 `EffectiveSources` 逐节点 BFS 均呈 $O(n^2)$（4× 链耗时 15.5×）且漏计 `evals` | Pass 2 改为 $O(n+L)$ 反向边工作队列；`EffectiveSources` 改为**非递归 Tarjan SCC 缩点 + 连续扁平位图拓扑 DP**（$O((n+E)\cdot W)$）并全额计入 `evals`，8,000 链耗时从 `1,705 ms` 降至 `~4 ms` |
| `P5-L2-07` | 旧 §4.3 终态公式要求 `Key(v) ∈ C*∪U*` 且 `v ∈ M*+` 字面互斥 | 重写为节点级交替不动点公式：直接以 $v \in U^* = \Phi(L^*)$ 判定 `LogicConflicted`，零字面矛盾 |
| `P5-L2-08`, Astra WAL 取消缺陷 | SQLite 适配器仅在 `_test.go`、吞 `derived_origins` 错、未验 `WorkspaceFingerprint`、取消吞 `context.Canceled` 且 `SnapshotVerified=true` | 移出至非测试 [`l2_sqlite_snapshot.go`](../../internal/cogevo/eca/l2_sqlite_snapshot.go)，`derived_origins` 失败即停，校验 `WorkspaceFingerprint`，`EvalWithExposureGate` 以多 `%w` 同时保留 `ErrSnapshotStale` 与 `context.Canceled` 并将全部条目 `SnapshotVerified=false` |
| `D-P5-2`, Owner §6 | 与 Core `AssessCognition` 的 `EvidenceLevel` 非对称性与多值 `Assertion` 不一致 | 新增 `EvidenceRank` 与 `ClaimValue` 字段，在每键 $O(\text{parties})$ 线性 `top1/top2` 追踪下同时支持二进制极性与 Core 多值非对称冲突，并提供 `ExtendCoreAssessment` 桥接 |

---

## 2. 一致性快照模型（`EvidenceSnapshot` / `SnapshotRevision` / `ValidateExposure`）

$$\mathcal{R} = \langle \text{StoreEpoch} \in \mathbb{N},\; \text{FenceEpoch} \in \mathbb{N},\; \text{WorkspaceFingerprint} \in \Sigma^* \rangle$$

1. **生产级路径（`SnapshotWorld` + `EvalWithExposureGate`）**：
   - `AcquireSnapshot` 在单个 SQLite WAL 只读事务（`BEGIN` ReadOnly）中读取 `MAX(source_fences.epoch)`、全部有效 `source_fences` 与全部 `derived_origins`（任何 SQL 错均 fail-closed），并同步捕获 `WorkspaceFingerprint`；
   - `ValidateExposure` 在返回任意 `Usable=true` 判定前再次核验 `ctx.Err()`、`WorkspaceFingerprint`、`source_fences.epoch` 与全部 `EffectiveSources` 均未新增围栏；若任一项失配或取消，则将**全部**条目置 `Usable=false, SnapshotConsistent=false, SnapshotVerified=false` 并返回包装 `ErrSnapshotStale`（及原始 `context.Canceled`）的错误；
   - **生产边界诚实声明（`IDEP-P5-3`）**：`EvalWithExposureGate` 保证了单次裁决前快照一致与暴露点复核，但“正文交付 + `derived_origins` 写提交”原子化需在 Core Engine 消费写路径一并完成（见 [`14-core-2.0-integration.md`](14-core-2.0-integration.md)）。
2. **离线测试路径（裸 `EpistemicWorld`）**：
   - `captureFromStaticWorld` 执行两遍完整键值读取（Capture + Re-Verify）并逐键比较相等性；任一键在读窗口内翻转即令 `Consistent=false` 全部 fail-closed；
   - `SnapshotVerified` 恒保持 `false`，明确警示调用方双读无法防无版本号 ABA（$0 \to 1 \to 0$），禁止用于生产判权。

---

## 3. 节点级非对称良基交替不动点形式化语义（扩展 Core `AssessCognition`）

### 3.1 静态正交隐私预闭包（先于冲突求解）
设快照 $\mathcal{S}^{(\mathcal{R})}$ 给定被围栏会话集合 $F_0$ 与会话派生边 $\text{DerivedFrom}$。先计算传递被围栏会话集 $F^*$（若 $S_2$ 派生自 $S_1 \in F^*$，则 $S_2 \in F^*$）。对每个条目 $u \in V$：
- 直接来源 $S_{\text{dir}}(u) = \text{ProvenanceSessions}(u) \cup \{ \text{sess}(l) \mid l \in \text{Obs}(\mathcal{J}(u)) \}$；
- 经全子句 `Item` 引用边做线性反向 BFS，得严格合取隐私状态 $\sigma_P(u) = \text{PrivacyWithheld}$ 当且仅当 $u$ 可达任一 $s \in F^*$；
- $\sigma_P$ 仅依赖静态图与快照围栏，**完全独立于逻辑冲突与 DNF 析取印证**（严格保持 INV-3）。

### 3.2 有效攻击关系（对齐 Core `AssessCognition` 与 Owner §6）
定义洁净非撤回冲突参与集 $V_{\text{clean}} = \{ u \in V \mid \neg\text{Withdrawn}(u) \land \sigma_P(u) = \text{PrivacyClear} \land \text{HasClaim}(u) \}$。
对 $v, u \in V_{\text{clean}}$，定义**有效攻击关系** $\text{attacks}(v, u)$ 成立当且仅当：
1. $\text{ClaimKey}(v) = \text{ClaimKey}(u) \neq \text{""}$；
2. 声明值互斥：若启用多值 `ClaimValue` 则 $\text{ClaimValue}(v) \neq \text{ClaimValue}(u)$（对应 Core `knowledge.ClaimsConflict` 的 `ValueDigest` 不等），否则二进制极性 $\text{Polarity}(v) = -\text{Polarity}(u) \neq 0$；
3. **证据强度非对称（Core `runtime/cognitive_assessment.go:225`）**：$\text{EvidenceRank}(v) \ge \text{EvidenceRank}(u)$（对应 Core `knowledge.EvidenceLevel`：`Current=3 > Unknown=2 > CandidateOnly=1 > 0`）。

### 3.3 反单调攻击算子 $\Phi$ 与唯一良基不动点 $(L^*, U^*)$
对任意阻断集 $B \subseteq V$，记 $\mathrm{Ground}(B) \subseteq V$ 为以线性 Kahn 队列计算的、在不允许 $B \cup \text{Withdrawn}$ 节点入队时从所有有效叶定位符（**无运行期子句截断**）可推出的 Horn 最小不动点。记 $\text{Sup}(u, M)$ 表示 $\neg\text{Withdrawn}(u)$ 且 $u$ 存在至少一条完整子句其全部 `Item` 前提均在 $M$ 中且全部叶前提为 `Applicable`。

定义**节点级反单调算子** $\Phi : 2^V \to 2^V$：
$$\Phi(D) = \Big\{ u \in V_{\text{clean}} \;\Big|\; \text{Sup}\big(u, \mathrm{Ground}(D)\big) \;\land\; \exists v \in V_{\text{clean}}:\; \text{attacks}(v, u) \land \text{Sup}\big(v, \mathrm{Ground}(D)\big) \Big\}$$

- **反单调性证明**：若 $D_1 \subseteq D_2$，则 $\mathrm{Ground}(D_2) \subseteq \mathrm{Ground}(D_1)$；由于 Horn 子句为正单调，$\text{Sup}(\cdot, \mathrm{Ground}(D_2)) \subseteq \text{Sup}(\cdot, \mathrm{Ground}(D_1))$，故 $\Phi(D_2) \subseteq \Phi(D_1)$。
- **Van Gelder (1993) 交替不动点迭代**：
  - 初始 $L_0 = \emptyset$，$U_1 = \Phi(\emptyset)$；
  - 第 $t \ge 1$ 轮：$L_t = \Phi(U_t)$，$U_{t+1} = \Phi(L_t)$；
  - 由于 $\Phi^2$ 在有限格 $(2^V, \subseteq)$ 上严格单调递增，序列满足 $\emptyset = L_0 \subseteq L_1 \subseteq \dots \subseteq L^* \subseteq U^* \subseteq \dots \subseteq U_2 \subseteq U_1$，至多 $|U_1| + 1$ 轮必然收敛到唯一良基对 $(L^*, U^*)$（其中 $L^* = \Phi(U^*)$、$U^* = \Phi(L^*)$；若 $L_t = U_t$ 当轮即提前收束，如 `OPUS-ECA-38` $K=2000$ 在 **Round 1** 完成）。

### 3.4 终态赋值（彻底修正 `P5-L2-07` 公式矛盾）
设最终悲观接地集 $M_*^- = \mathrm{Ground}(U^*)$，对每个 $u \in V$ 赋予唯一逻辑状态：
1. 若 $\text{Withdrawn}(u)$：$\sigma_L(u) = \text{LogicWithdrawn}$；
2. 否则若 $\mathcal{J}(u) = \emptyset$：$\sigma_L(u) = \text{LogicUnsupported}$；
3. 否则若 $u \in U^*$（即 $u \in \Phi(L^*)$，包含确定击败集 $L^*$ 与纠缠未决集 $U^* \setminus L^*$）：$\sigma_L(u) = \text{LogicConflicted}$；
4. 否则若 $u \in M_*^-$：$\sigma_L(u) = \text{LogicApplicable}$；
5. 否则：经线性 $O(n+L)$ Pass 2 反向工作队列判定——若 $u$ 的**每一条**子句均含确定 `Stale` 或 `Withdrawn` 前提，则 $\sigma_L(u) = \text{LogicStale}$，否则 $\sigma_L(u) = \text{LogicUnknown}$。

**闭世界标注（`P5-L2-03`）**：当 $\sigma_L(u) = \text{LogicApplicable}$ 且存在非围栏 $v \in V_{\text{clean}}$ 满足 $\sigma_L(v) = \text{LogicUnknown}$ 与 $\text{attacks}(v, u)$ 时，设置 `ContestedUnverified = true`（不阻塞已验证事实，同时向调用方显式暴露存在未验证潜在反方）。

---

## 4. 核心定理与复杂度证明

1. **定理 1（唯一性与 100% 顺序无关性）**：因无运行期截断且 $\Phi$ 仅依赖集合包含与键内最大秩 `top1/top2`，$(L^*, U^*)$ 与节点顺序、子句顺序、定位符顺序、键遍历顺序 100% 无关（彻底消除 `P5-L2-02` 与 `ORACLE-A`）。
2. **定理 2（对独立稳定击败模型 Oracle 的可靠性）**：称集合 $S \subseteq V$ 为**稳定击败模型（Stable Defeat Model）**当且仅当 $S = \Phi(S)$。由数学归纳法，对任意满足 $S = \Phi(S)$ 的模型，恒有 $L^* \subseteq S \subseteq U^*$，因此 $\mathrm{Ground}(U^*) \subseteq \mathrm{Ground}(S)$。故对所有存在至少一个稳定模型的图，L2 标为 `LogicApplicable` 的条目在**每一个**稳定模型中均成立（**0 例不安全假可用**）。
3. **定理 3（多项式精确认证与 `ORACLE-C` 零模型语义）**：若 $L^* = U^*$（`GraphHasUndecidedCycle == false`），则 $\Phi(L^*) = U^* = L^*$ 本身就是**唯一**稳定模型，且 L2 与暴力 $2^{|U_1|}$ Oracle 达到 **100% 精确重合（0 保守漏判）**。逆否命题：任何无稳定模型（奇环）或多稳定模型（偶环）图必满足 $U^* \setminus L^* \neq \emptyset$（`GraphHasUndecidedCycle == true`、`WFSUndecidedCount > 0`）。对于无稳定模型图，本求值器遵循标准三值良基语义（Van Gelder–Ross–Schlipf 1991）：将奇环本身局域化在 $U^* \setminus L^*$（判为 `LogicConflicted`，阻断依赖它的下游），而不引发无关子图全局爆炸，同时通过 `GraphHasUndecidedCycle` 字段允许高严格调用方选择全局拒收。
4. **定理 4（端到端多项式复杂度 — 修正 `P5-L2-06` 与 `ORACLE-B`）**：
   - 每轮冲突迭代：`Ground` 为 $O(n+L)$，`phiFromGrounded` 经每键 `top1/top2` 线性扫描为 $O(n+L)$，总冲突求解 $O((R+1)(n+L))$（$R \le |U_1| + 1$，无冲突或冗余链 $R \le 1$）；
   - Pass 2 陈旧传播：反向边计数工作队列严格 $O(n+L)$；
   - Pass 4 `EffectiveSources` 传递闭包：非递归 Tarjan SCC 缩点 + 连续扁平位图拓扑 DP，时间 $O((n+E)\cdot W + (S+E_S)\cdot W)$（$W = \lceil S/64 \rceil$），且当子 SCC 位图相同时零拷贝复用不可变切片，**所有边遍历与合并步骤均如实计入 `evals`**；
   - 实测回归（`TestPhase6L2_P5L206_OracleB_LinearStaleAndEffectiveSourcesScaling`）：4,000 节点陈旧链 `evals` 倍增比从 `3.99x` 降至 `2.00x`；8,000 节点深链 `EffectiveSources` 从 `1,705 ms`（15.5× 二次）降至 `~4.1 ms`（`evalsRatio=4.00x` 线性）。

---

## 5. 对 Astra 1,516 项保守漏判的重新解释（实现缺陷 vs WFS 理论保守性）

Astra 在 `T-10000-teststream` 上观测到 1,516 项“所有稳定模型中皆可用、但被 L2 标为非 `Applicable`”的保守漏判（其中 **1,448 / 1,516 = 95.5%** 出现在**唯一稳定模型图**上，仅 68 项出现在多稳定模型图上），并准确指出 Phase 5 文档 Theorem 5 将其泛称为“多终态纠缠”并不准确。现做精确理论与实现拆解：

1. **区分实现缺陷 vs 理论保守性**：
   - **已清除的实现缺陷（0 残余）**：运行期 8 子句 / 宽 6 截断导致的 461 例保守损失与 65 例假可用（`P5-L2-01/02`）、Pass 2 / `EffectiveSources` 二次退化（`P5-L2-06`/`ORACLE-B`）、裸世界单读漏检（`P5-L2-05`）均已在 Phase 6 彻底修复；
   - **WFS 三值语义的固有理论保守性（`1,448 + 68 = 1,516` 项）**：即使图只有唯一稳定模型（如 `OPUS-ECA-37` 最小反例），当一个**奇冲突环**（在全局稳定模型中必须靠另一条偶环分支破坏以维持全局存在性）与偶冲突环耦合时，全局稳定模型语义（ASP / Stable Models）必须执行跨分支回溯（*proof by contradiction / case-splitting*）淘汰破坏奇环存在性的分支，该判定问题是 **co-NP-complete**（Marek & Truszczyński 1991）。多项式时间的三值良基语义（WFS）按数学定理仅计算所有稳定模型交集的可靠多项式下近似（$\text{WFS} \subseteq \bigcap \text{SM}$），因此拒绝通过指数级分支猜测来推出依赖耦合环的节点。
2. **Owner §6 工程决策（不引入 NP-hard 通用逻辑求解器）**：
   - 在真实软件工程工作区中，深度耦合奇偶自指冲突环几乎不出现；一旦出现，保守要求补充外部验证证据（`LogicConflicted`/`LogicUnknown`）远优于引入不可预测耗时或复杂 SAT/ASP 求解器；
   - 当图无耦合未决环时（`GraphHasUndecidedCycle == false`，在 1,500 组含非对称秩与围栏的随机图中占 `1,421 / 1,500 = 94.7%`），定理 3 保证 L2 与暴力 $2^{|U_1|}$ 稳定模型 Oracle **零误差、零漏判**。

---

## 6. 独立验证记录与已知边界

- **独立 Oracle 覆盖**：
  - `T-4096`（OR 子句 2 键穷举）：`unsafe=0, zeroModel=256, multiModel=256, skeptical=448`；
  - `T-10000-teststream`（历史对照流）：`unsafe=0, orderErrors=0, zeroModel=3171, uniqueModel=6587, multiModel=242`；
  - **Phase 6 新增独立非对称 + 多值 + 围栏暴力 $2^{|U_1|}$ Oracle**（`l2_phase6_test.go`，独立重写零共享代码）：1,500 组随机图 **`unsafe=0, exactCertViolations=0, orderErrors=0`** + 1,000 组越界图（9–11 子句、宽 1–8）**`unsafe=0, clauseFlips=0`**；
  - Core `AssessCognition` 桥接回归：`TestPhase6L2_Owner6_AsymmetricEvidenceRankAndCoreBridge` 覆盖弱压不动强、多值冲突、多跳传播、围栏不可见与禁止 `CandidateOnly → Current` 提升；
  - 非测试 SQLite WAL 回归：`TestPhase5L2RealSQLiteStoreSnapshotConsistency` + `TestPhase6L2_P5L208_SQLiteNonTestAdapterFingerprintAndErrorFailClosed` + `TestPhase6L2_P5L208_ValidateExposureCancelSemantics`。
- **仍留待生产集成（已登记 `IDEP-P5-3`）**：将 `SQLiteSnapshotWorld` 与 Core `runtime.Engine` 的实际写提交路径原子绑定（确保暴露交付与 `derived_origins` 写入同成败），并接入真实的 Core `AssessCognition` 调用点。
