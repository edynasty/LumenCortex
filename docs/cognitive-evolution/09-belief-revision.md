# 09 — L2：认识论状态与有界多源理由维护（Epistemic State & Bounded RecheckDNF）

- **状态**：`PROPOSED_PHASE4_CANDIDATE`（修订自 `ae33f58`，完整响应 Astra `CE-09/13/17` 与 Phase 4 §6 隐私-逻辑正交硬要求）
- **原型代码**：`internal/cogevo/eca/l2_epistemic.go`、`internal/cogevo/belief/graph.go`（已修复 `CE-13` $O(V^2)$ SCC 缺陷）
- **对应实验**：`EXP-005`、`EXP-010` Part 2

---

## 1. 理论基础（Theoretical Foundation）

L2 建立在 Doyle (1979) **理由维护系统（JTMS）**、Hansson (1994) **基底信念核收缩（Kernel Contraction）**与 LumenCortex `ADR-0018/0023` 隐私围栏契约之上：
1. **必要前提（合取 AND）vs. 独立充分理由（析取 OR）**：单个派生结论在单次会话中往往同时依赖多个必要文件/检查（任一变化则该条证明失效）；而在跨会话知识巩固中，多条独立会话分别提供充分证明（单条逻辑漂移不应误杀其余独立有效证明）；
2. **有根性（Well-Founded Support）**：循环自指的派生信念（$A \leftrightarrow B$）在没有有限无环外部物理证据接地时，绝不能自举为 `Applicable`；
3. **隐私传播与逻辑真值的正交不可约性（Phase 4 §6 核心公理）**：**逻辑支持失效 $\neq$ 隐私撤销**！某来源 $S_1$ 被用户撤回或物理擦除（`Withdrawn / Purged`）是一项**法律与权限级隐私传播义务**，绝不能因为另有来源 $S_2$ 在逻辑上仍能印证同一结论就绕过对包含 $S_1$ 血缘的派生项的隐藏与清理！

---

## 2. 真实问题（Real Problem）

1. **扁平合取支撑的结构坍缩（Opus `belief.Recheck`）**：`belief.Derived.Support []Locator` 只能表达单一合取子句，在跨会话多源印证中，任一冗余文件漂移导致 100% 假失效；
2. **闭世界假设导致的孤儿观察漏洞（Astra `CE-09`）**：原 `belief.direct` 对 `Obs` 仅查 `!w.Revoked(key)`，导致空支撑集与指向从未存在 `ghost:99` 的孤儿观察均返回 `Applicable`；
3. **纯 DNF 的隐私越权漏洞（Carbon Phase 3 自省纠偏 `S-2`）**：如果不将 `ProvenanceSessions` 隐私围栏从逻辑 DNF 中独立出来，只要 $S_2$ 逻辑有效，被擦除来源 $S_1$ 参与生成的派生项就会被错误放行；
4. **DNF 组合爆炸风险（§6）**：若允许派生节点在多跳归并中无界展开合取/析取，子句数可能呈指数增长；
5. **非随机缺失的 `note_write` 支撑样本（Astra `CE-17`）**：现有 TB2 中 228/400 次 `note_write` 失败（含 104 次超 512B、100 次无 Git/不可哈希、22 次非法路径），仅看成功写入样本存在选择偏差。

---

## 3. 形式化定义（Formal Definition）

### 3.1 五值逻辑格与二值隐私格（正交双通道）
每个派生项 $v \in V$ 携带三元组 $\langle \mathcal{J}(v),\; \mathcal{P}(v),\; (\text{ClaimKey}_v, p_v) \rangle$：
- $\mathcal{J}(v) = \{C_1, \dots, C_m\}$ 为有界 DNF 逻辑支撑集，强制硬上界 **$m \le 8$（`MaxDNFClauses`）且 $|C_k| \le 6$（`MaxDNFClauseWidth`）**；
- $\mathcal{P}(v) \subseteq \text{SessionID}$ 为该项创建/融合过程中**实际消费过的全部源会话血缘集合**；
- 逻辑状态 $\sigma_L(v) \in \{\text{Applicable}, \text{Unknown}, \text{Stale}, \text{Unsupported}, \text{Conflicted}\}$；
- 隐私状态 $\sigma_P(v) \in \{\text{PrivacyClear}, \text{PrivacyWithheld}\}$。

### 3.2 四阶段有根求值方程
1. **存在性门控（修复 `CE-09`）**：若 $\mathcal{J}(v) = \emptyset$ 则 $\sigma_L(v) = \text{Unsupported}$；若观测定位符 $l = \text{Obs}(r)$ 满足 $\neg \text{ObsExists}(r)$ 则 $\tilde{\sigma}(l) = \text{Unknown}$；
2. **有根逻辑不动点（Pass 1 & Pass 2）**：
   - Pass 1（最小不动点）：节点成为 `Applicable` 当且仅当存在至少一条有限无环接地子句 $C_k$，其所有基础定位符与引用节点均为 `Applicable`；
   - Pass 2（确定失效）：非 `Applicable` 节点成为 `Stale` 当且仅当**每一条**子句均含至少一个 `Stale` 定位符/节点；其余（含未接地环 $A \leftrightarrow B$ 与不可哈希文件）保持 `Unknown`；
3. **对称矛盾检测（Pass 3）**：若同一 `ClaimKey` 同时存在 $p_u = +1$ 与 $p_w = -1$ 且均为接地 `Applicable`，则双向标为 `Conflicted`；
4. **严格合取隐私传播（Pass 4 — 硬不变量）**：
   $$\sigma_P(v) = \text{PrivacyWithheld} \iff \big(\exists s \in \mathcal{P}(v): \text{Fenced}(s)\big) \lor \big(\exists u \in \text{ItemRefs}(v): \sigma_P(u) = \text{PrivacyWithheld}\big)$$
5. **最终可用判据**：
   $$\text{Usable}(v) \iff \big(\sigma_L(v) = \text{Applicable}\big) \land \big(\sigma_P(v) = \text{PrivacyClear}\big)$$
   **唯一合法解除路径**：只有当系统基于未围栏来源 $S_2$ **独立重新构造**出一个血缘彻底不含 $S_1$ 的新版本 $v'$（$\mathcal{P}(v') = \{S_2\}$）时，新结论方可恢复可用。

---

## 4. 四种候选方案深度对比与核心算法（§6 必选对比）

我们在 `l2_epistemic.go` 中实现并对比了四种候选算法：

| 候选算法 | 多源独立逻辑漂移 | 必要/充分组合与共享菱形依赖 | 矛盾与反证 | 循环有根性 | 孤儿/空支撑安全（`CE-09`） | **隐私撤销强制覆盖（§6）** | 防组合爆炸 | 综合裁决 |
|---|---|---|---|---|---|---|---|---|
| **A. 扁平合取 `belief.Recheck`**（Opus） | **FAIL (0%)** | PASS | FAIL (0%) | PASS | **FAIL (0%)** | **FAIL (0%)** | N/A | 淘汰 |
| **B. 无隐私分离纯 DNF**（Carbon Phase 3 初版） | PASS | PASS | PASS | PASS | PASS | **FAIL (0% — 隐私越权！)** | FAIL | **自我否决** |
| **C. 简化直连源计数器 `EvalSimpleSourceCounter`** | PASS | **FAIL (0% — 漏传菱形底座漂移)** | FAIL (0%) | **FAIL (0%)** | PASS | PASS | N/A | 仅作轻基线 |
| **D. `EvalBoundedDNFWithPrivacy`（ECA L2 推荐）** | **PASS (100%)** | **PASS (100%)** | **PASS (100%)** | **PASS (100%)** | **PASS (100%)** | **PASS (100%)** | **PASS（硬上限 8×6）** | **唯一推荐** |

---

## 5. 状态与数据结构（State & Data Structures）

见 `internal/cogevo/eca/l2_epistemic.go`：
- `EpistemicWorld`（扩展 `belief.World` 增加 `ObsExists(ref)` 与 `SessionPrivacyFenced(sessionID)`）；
- `EpistemicItem{ID, Version, ClaimKey, Polarity, ProvenanceSessions, Justifications}`；
- `EpistemicVerdict{Logical LogicalStatus, Privacy PrivacyStatus, Usable bool}`；
- 工程约束：不新建独立图数据库表，复用现有 `taskstate.Cite`、`check_episodes`、`source_fences` 与 `cognition_nodes`（若启用）在读取时按需装配子图重验。

---

## 6. 安全不变量（Safety Invariants）

1. **隐私高于逻辑（Privacy Supremacy）**：`PrivacyWithheld` 恒使 `Usable = false`，不可被逻辑多源印证覆盖；
2. **闭世界拒认无据项**：空支撑集必返 `Unsupported`，未观测 `Obs` 必返 `Unknown`，永不返回 `Applicable`；
3. **逻辑失效 $\neq$ 逻辑证伪（吸收 Astra `CE-09`）**：文件哈希改变或检查过期产生 `Stale`（证明失效），**不等于**证明原命题为假；真正的反证需由带负向极性的接地观察或失败闭环检查表达；
4. **组合有界性**：超出 `MaxDNFClauses=8` 或 `MaxDNFClauseWidth=6` 的写入在入口 `NewEpistemicGraph` 即 fail-closed 返回 `ErrSupportBoundExceeded`。

---

## 7. 计算成本（Computational Cost）

- 每个节点最多 $8 \times 6 = 48$ 个定位符；单次按需子图重验仅覆盖与当前查询/笔记相关的可达子图，时间复杂度受限为 $O(|V_{\text{sub}}| \cdot d_{\text{dag}})$（线性主路径），1,000 节点图完整重验约 $0.26\text{ms}$；
- `belief/graph.go` 的 Tarjan SCC 已在 Commit 1 修复 `slices.Contains` $O(V^2)$ 缺陷为哈希集 $O(V+E)$（`CE-13`）。

---

## 8. 可证伪假设（Falsifiable Hypotheses）

- **H-L2-1（算法反例完备性）**：在涵盖 8 类逻辑与隐私反例的 800 组确定性测试中，`EvalBoundedDNFWithPrivacy` 必须 100% 满足全部不变量，且单子句情形退化结果与修复后的 `belief.Recheck` 一致。
- **H-L2-2（生产行为收益，待 `EXP-002-R` Stratum S 过时先例池）**：在历史知识已因重构失效的任务上，带 `RecheckDNF` 实时标注 `[STALE/CONFLICT]` 的臂相比无核验臂能显著降低模型盲抄过时方案的错误率。

---

## 9. 实验结果（Experimental Results — `EXP-010` Part 2）

> **严谨边界声明（§6）**：下表 100% 准确率**仅证明算法在 8 类形式化场景下的逻辑与隐私正确性（Algorithmic Correctness），绝不构成生产有效性或任务提分证明！**

| 算法 | 单子句合取 | 多源逻辑漂移 | 共享菱形依赖 | 矛盾检测 | 循环有根 | 版本漂移 | 孤儿/空支撑安全 | **隐私撤销覆盖** | 组合上限保护 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---|
| `flat_conjunctive_belief_recheck` | 1.00 | **0.00** | 1.00 | **0.00** | 1.00 | 1.00 | **0.00** | **0.00** | `false` |
| `naive_dnf_without_privacy_separation` | 1.00 | 1.00 | 1.00 | 1.00 | 1.00 | 1.00 | 1.00 | **0.00** | `false` |
| `simple_direct_source_counter` | 1.00 | 1.00 | **0.00** | **0.00** | **0.00** | 1.00 | 1.00 | 1.00 | `false` |
| **`eca_bounded_dnf_with_privacy`** | **1.00** | **1.00** | **1.00** | **1.00** | **1.00** | **1.00** | **1.00** | **1.00** | **`true`** |

---

## 10. 已知限制（Known Limitations）

1. **写入端支撑采集仍是真实瓶颈**：真实 TB2 语料中大量笔记因缺少 Git 或 512B 上限被拒绝，且 `eval_results / claims` 人口极少；只有 `ID-08`（纯 Go `GitBlobSHA1` + `session#seq` 引用）落地后，真实支撑图才有充足输入；
2. **对称矛盾检测依赖规范化 `ClaimKey`**：对于自由文本笔记中语义相反但未绑定同一 `ClaimKey` 的陈述，确定性算法无法自动识别矛盾；
3. **版本漂移保守性**：对 `Item` 依赖做精确版本 pin 校验意味着无害元数据修订仍会触发 `Stale`（需与 Core 分离逻辑版本与存储层元数据修订）。

---

## 11. 尚未解决的问题（Open Problems）

1. **安全自动重铸（Clean Re-Derivation After Purge）**：当多源结论因 $S_1$ 被擦除而进入 `PrivacyWithheld` 时，是否应在后台基于仍有效的未围栏源 $S_2$ 自动重新提取一个洁净副本，以及如何证明重铸过程零信息泄漏自 $S_1$？
2. **子句淘汰策略**：当一个高复用规则积累超过 `MaxDNFClauses=8` 个独立印证源时，应按时间最新还是检查强度最高保留前 8 条子句？
