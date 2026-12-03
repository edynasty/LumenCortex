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

定义**标准单边节点级反单调算子** $\Phi_{\text{std}} : 2^V \to 2^V$（Van Gelder–Ross–Schlipf 1991 / Dung 1995；Phase 7 采纳 Astra `L2-P6-05` 简化修正，移除 Phase 6 在目标侧多余的 $\text{Sup}(u, \mathrm{Ground}(D))$ 门控，并依 `L2-P6-06` 区分条目级披露隐私与洁净冲突接地能力）：
$$\Phi_{\text{std}}(D) = \Big\{ u \in V_{\text{non-own-fenced}} \;\Big|\; \exists v \in V_{\text{non-own-fenced}}:\; \text{attacks}(v, u) \land \text{Sup}_{\text{clean}}\big(v, \mathrm{Ground}_{\text{clean}}(D)\big) \Big\}$$

其中：
- `obsSessionID` 在剥离可选 `[callID]` 与 `@ordinal` 后取**末位** `:` / `#` 定界，兼容 Core `session/provenance.go:108` 允许含冒号的合法 `session_id`（修复 `L2-P6-01`）；
- $\text{attacks}(v, u)$ 严格对齐 Core `knowledge.ClaimsConflict`（同 `Scope`、同 `Assertion.Ref()`、不同 `ValueDigest()`、**半开区间 `ValidTime.Overlaps` 重叠**、`v.EvidenceRank >= u.EvidenceRank`，使用显式 `hasTop1/hasTop2` 布尔标记消除 `math.MinInt` 哨兵碰撞，修复 `L2-P6-02(b)`、`L2-P6-10`）；
- **混合子句反方（`L2-P6-06`）**：若反方 $v$ 自身写会话未围栏且存在纯洁净已接地子句（$\text{Sup}_{\text{clean}}$），则 $v$ 仍可对抗洁净对立方，而 $v$ 自身仍按全子句合取隐私闭包（INV-3）标为 `PrivacyWithheld`（`Usable=false`）；反之若 $v$ 自身写会话被围栏或仅能经围栏上游支撑，则 $v$ 在冲突检查中不可见；
- **反单调性证明**：若 $D_1 \subseteq D_2$，则 $\mathrm{Ground}_{\text{clean}}(D_2) \subseteq \mathrm{Ground}_{\text{clean}}(D_1)$，故 $\Phi_{\text{std}}(D_2) \subseteq \Phi_{\text{std}}(D_1)$。
- **Van Gelder (1991/1993) 交替不动点迭代**：
  - 初始 $L_0 = \emptyset$，$U_1 = \Phi_{\text{std}}(\emptyset)$；
  - 第 $t \ge 1$ 轮：$L_t = \Phi_{\text{std}}(U_t)$，$U_{t+1} = \Phi_{\text{std}}(L_t)$；
  - 序列满足 $\emptyset = L_0 \subseteq L_1 \subseteq \dots \subseteq L^* \subseteq U^* \subseteq \dots \subseteq U_2 \subseteq U_1$，有限步必收敛到唯一良基对 $(L^*, U^*)$。

### 3.4 终态赋值（Phase 7 同步标准单边 WFS）
设最终悲观接地集 $M_*^- = \mathrm{Ground}(U^*)$、乐观接地集 $M_*^+ = \mathrm{Ground}(L^*)$（逻辑接地对 `PrivacyStatus` 保持正交，Owner 原则 #7），对每个 $u \in V$ 赋予唯一逻辑状态：
1. 若 $\text{Withdrawn}(u)$：$\sigma_L(u) = \text{LogicWithdrawn}$；
2. 否则若 $\mathcal{J}(u) = \emptyset$：$\sigma_L(u) = \text{LogicUnsupported}$；
3. 否则若 $u \in U^* \land \text{Sup}(u, M_*^+)$（受攻击且乐观上存在可接地子句，避免把已陈旧/不可接地节点误标为 `LogicConflicted`）：$\sigma_L(u) = \text{LogicConflicted}$；
4. 否则若 $u \in M_*^-$：$\sigma_L(u) = \text{LogicApplicable}$；
5. 否则：经线性 $O(n+L)$ Pass 2 反向工作队列判定——若 $u$ 的**每一条**子句均含确定 `Stale` 或 `Withdrawn` 前提，则 $\sigma_L(u) = \text{LogicStale}$，否则 $\sigma_L(u) = \text{LogicUnknown}$。

**闭世界标注（`P5-L2-03`）**：当 $\sigma_L(u) = \text{LogicApplicable}$ 且存在非自身围栏且具至少一条非围栏非陈旧子句的 $v$ 满足 $\sigma_L(v) = \text{LogicUnknown}$ 与 $\text{attacks}(v, u)$ 时，设置 `ContestedUnverified = true`。

---

## 4. 核心定理、算法选型对比与诚实性能保证

1. **定理 1（唯一性与 100% 顺序无关性）**：因无运行期截断、`NewEpistemicGraph` 深拷贝切片防止准入后篡改（`L2-P6-09`）、且 $\Phi_{\text{std}}$ 仅依赖集合语义，$(L^*, U^*)$ 与节点顺序、子句顺序、定位符顺序、键遍历顺序 100% 无关（消除 `P5-L2-02`、`ORACLE-A`）。
2. **定理 2（对独立稳定击败模型 Oracle 的可靠性 — 修正 `L2-P6-05` 措辞）**：称 $S \subseteq V$ 为**稳定击败模型**当且仅当 $S = \Phi_{\text{std}}(S)$。由反单调性归纳得 $L^* \subseteq S \subseteq U^*$，故对所有存在至少一个稳定模型的图，L2 标为 `LogicApplicable` 的条目在**每一个**稳定模型中均成立（**0 例不安全假可用**）。*语义边界注记*：仅在无围栏/无混合子句图上，$\Phi_{\text{std}}$ 的稳定击败模型集合与 Phase 6 旧双边算子一一对应；在启用 `L2-P6-06` 混合洁净/围栏子句新参与语义的图上（Astra 独立实测 `44/4,000` 图），两者模型计数相等但 `AlwaysApp` 真原子集合可能按新参与语义不同，因此不宣称跨两代参与语义的无条件字面双射。
3. **定理 3（多项式精确认证与 `ORACLE-C` 零模型语义）**：令未决计数为 $|\{u \mid u \in U^* \setminus L^* \land \text{Sup}(u, M_*^+)\}|$。当未决计数为 `0`（`GraphHasUndecidedCycle == false`）时，必有 $M_*^- = M_*^+$ 且存在唯一稳定模型、0 保守漏判；任何无稳定模型（奇环）或多稳定模型（偶环）图必触发 `GraphHasUndecidedCycle == true`。`GraphHasUndecidedCycle` 为**全图全局证书**（供高严格调用方选择全局拒收），奇环在局部逻辑状态上仅局域化于环及其下游，不污染无关连通分量。
4. **定理 4（重新定义的诚实性能保证 — 修正 `L2-P6-04`，废除无条件线性声明）**：
   设节点数 $n$、总定位符数 $L$、跨节点引用边数 $E$、可达会话数 $|S|$、会话派生边数 $E_S$、位图字宽 $W = \lceil |S|/64 \rceil$：
   - **Pass 1（标准三值 WFS 冲突求解）**：每轮 $O(n+L)$（带 `ValidTime` 边界的键按同键成对检查 $O(\sum_k |V_k|^2)$，常规键按 `top1/top2` 线性扫描），总计 $O((R+1)(n+L))$；
   - **Pass 2（陈旧反向工作队列）**：严格 $O(n+L)$；
   - **Pass 4（`EffectiveSources` 传递闭包）**：对**会话派生图**与**节点引用图**统一使用迭代 Tarjan SCC 缩点 + 扁平位图拓扑 DP（消除 `sessClosure` 逐会话 BFS 的 $\Theta(S^2)$ 退化），并通过单块连续 `[]string` arena 与相同子位图零拷贝复用减少堆分配：
     - **位图传播时间/空间**：$O\big((S + E_S + n + E) \cdot W\big)$；
     - **逐节点 `EffectiveSources []string` 输出物化**：$O\!\left(\sum_{i=1}^n |\text{EffSrc}(i)|\right) \subseteq O(n \cdot |S|)$；
     - **诚实分域保证**：
       - 在 Core 常规有界会话域（$|S| = O(1)$，如 Core `MaxRevokeSessions = 256` 对应 $W \le 4$）下，端到端时间与空间对 $n$ 为**线性 $O(n + E)$**；
       - 在对抗性无界不同会话深链（$|S| = \Theta(n)$）下，逐节点物化 `[]string` 存在信息论下界 $\Omega(n^2)$，此时时间与堆分配均为 **$\Theta(n \cdot |S|)$**，且**所有内层位图字循环与切片元素物化均如实计入 `evals`**（不再虚报假线性 `4.00×`）；
       - **显式输入规模、资源上限与 Fail-Closed 保护（Research Convergence 收敛）**：权威暴露入口 `EvalWithExposureGate` 对所有图（含 `enforceBounds=false` 诊断模式构造的越界图，`L2-P6-09`）强制执行显式上限并 fail-closed 拒收：`MaxGraphItems = 16,384`、`MaxGraphLocators = 131,072`、`MaxGraphDistinctSessions = 1,024`（4× Core `MaxRevokeSessions`）及单次评估 `EffectiveSources` 物化条目上界 `MaxSourceClosureEntries = 262,144`（超限即在堆分配前返回 `ErrResourceLimitExceeded`，全部条目强制 `Usable=false, SnapshotConsistent=false, SnapshotVerified=false`）。不再对无边界对抗深链继续投入性能优化。

### 4.1 算法方案对比（Core 现有判断 vs 朴素 BFS vs 双 Tarjan SCC + 位图 DP）

| 方案 | 多跳冲突传播 | 派生会话环/深链 | `|S|=O(1)` 复杂度 | `|S|=N` 复杂度 | 代码复杂度与选型结论 |
|---|---|---|---|---|---|
| **Core `AssessCognition`**（`runtime/cognitive_assessment.go:223`） | **无**（仅单层成对检查，上限 16 节点） | 依赖 `Store.RevokeSession` 预展开 | $O(n^2)$（$n \le 16$） | $O(n^2)$ | **生产单层唯一权威**；L2 经 `ExtendCoreAssessment` 扩展而非替代 |
| **朴素逐节点/逐会话 BFS**（Phase 5 旧实现） | 有 | $\Theta(S^2 + N^2)$ | $\Theta(N^2)$（8k 链 `1,705 ms`） | $\Theta(N^2)$ | 淘汰（即使少会话也二次退化） |
| **双 Tarjan SCC + 扁平位图 DP + 单 Arena**（Phase 7 采纳） | 有（标准三值 WFS $\Phi_{\text{std}}$） | $O((S+E_S)\cdot W)$ | **$O(n + E)$**（8k 链 `~3–4 ms`） | $\Theta(n\cdot |S|)$（输出敏感下界，单 Arena 降内存 $>3.5\times$） | 共用单一 50 行 `tarjanSCC` 与标准库 `math/bits`，最简且覆盖全部图拓扑 |

---

## 5. 对 `OPUS-ECA-37` 与唯一稳定模型保守漏判的修正归因（`L2-P6-05`）

Astra 在 Phase 6 独立审计中以洁净室参考 Oracle 证伪了 Phase 6 文档原 §5 将 `OPUS-ECA-37` 及 `T-10000` 唯一模型 `1,448` 项漏判全归因于“co-NP 奇偶环回溯”的结论：
1. **真实根因**：Phase 6 在 $\Phi_{\text{cand}}$ 中额外要求被攻击目标自身在 $\mathrm{Ground}(U_t)$ 中受支持，导致已被无条件事实击败的反方无法进入 $L_t$ 并在下一半步复活，造成 **`79.7%`（`1,154 / 1,448`）** 的非必要唯一模型漏判；
2. **Phase 7 升级结果**：采用更简单的标准三值良基算子 $\Phi_{\text{std}}$（零回溯、零 SAT/ASP、多项式时间）后：
   - **`OPUS-ECA-37` 在 2 轮内精确解出 `i5 = Applicable, i12 = Applicable, WFSUndecidedCount = 0`**；
   - **`T-4096-OR` 唯一模型保守漏判从 `448` 降至 `192`**（紧度由 `85.42%` 升至 `93.75%`）；
   - 残余极少数漏判（真正需要跨偶环/奇环反证法回溯的 co-NP 耦合环与多模型对称偶环 `OPUS-ECA-31`）方属三值 WFS 固有理论保守性，继续遵循 Owner §6 不引入 NP-hard SAT/ASP 求解器。

---

## 6. Core `AssessCognition` 桥接对齐、快照门禁与独立复验要求

1. **`ExtendCoreAssessment` 五项 Core 对齐（`L2-P6-02`）**：
   - 合法接受 `0..16` 个 Core `Dependencies`（`CoreMaxNodeDependencies = 16`，超 16 或 `ExtraJustifications` 超 `MaxDNFClauses/Width` 返 `ErrSupportBoundExceeded`）；
   - `Scope` 使用 JSON 7 元组无碰撞编码，并透传 `Times.Valid` 执行精确 `ValidTime.Overlaps`；
   - `ExtraJustifications` 与 `baseCheckID + Dependencies` 严格合取，**绝不覆盖 Core 失败检查将 `Stale` 提权为 `Current`**；
   - `Current(3) > Unknown(2) > CandidateOnly(1)` 按 Core `AssessCognition:225` 参与非对称冲突，输出时强制将未验证 `CandidateOnly`/`Unknown` 钳位为 `Usable = false`；
   - 非会话原因（如 `scope_denied`）的 `BaseApplicability == knowledge.Withdrawn` 保持 `knowledge.Withdrawn`，不降级为 `Unknown`。
2. **生产快照与暴露门加固（`L2-P6-07/08/09`）**：
   - `EvalWithExposureGate` 拦截 `g.oversized`（返回 `ErrSupportBoundExceeded`），且**无论 `anyUsable` 真假均无条件执行 `ValidateExposure`**（绝不吞掉中段 `context.Canceled` 或指纹漂移）；
   - `SQLiteSnapshotWorld` 补齐 `session_relations` 与 `child_session` 联合查询（对齐 `internal/session/fences.go:146-148`），空初始 `WorkspaceFingerprint == ""` 亦强制复核，防御性克隆输入 map 并支持 `Revoked` 字段；
   - 独立 Oracle（`l2_phase6_test.go` `independentStableDefeatOracle` 及 `l2_phase7_test.go`）不共享 `l2_epistemic.go` 任何内部辅助函数。
3. **独立复验要求（供 Carbon & Astra）**：
   - 独立重跑 `go test -race -count=1 -v -run "TestPhase7L2|TestPhase6L2|TestPhase5L2" ./internal/cogevo/eca`；
   - 以外部洁净室参考 Oracle 验证含冒号 `session_id`、5 项 Core 桥接用例、混合洁净+围栏反方、`OPUS-ECA-37`（`undecided=0`）、`T-4096-OR`（`<=192` 漏判、`0` unsafe、`0` certViol）、`SQLiteSnapshotWorld` 空指纹漂移 & `session_relations`、`!anyUsable` 中途取消以及 `|S|=N` 诚实 `evals` 与派生链 SCC 扩展；
   - 生产原子暴露提交与 Core `AssessCognition` 接线继续保持 `BLOCKED`（登记于 `IDEP-P5-3`）。
