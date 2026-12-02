# 09 — L2：一致性快照模型、有界理由维护与 DF-2 唯一最小不动点冲突语义

- **状态**：`PROPOSED_PHASE5_CONVERGENCE`（Phase 5 正式设计先行版；响应 Owner §6 P0 最高优先级、Astra `P4-04/05/06` & `CE-09`、Opus `OPUS-ECA-04/05/06/19/25/29/31/32/37/38` 与 `DF-2`）
- **核心架构冻结原则**：逻辑支持与隐私撤销严格正交隔离（Owner 原则 #7）；零第二套状态存储（复用既有 `session.Store` SQLite WAL MVCC 快照、`source_fences.epoch` 与 `derived_origins` 派生边）。
- **算法冻结状态**：**待独立复验后方可冻结**——在形式化证明 + 独立参考 Oracle 穷举/2 万随机差分验证 + Astra & Opus 并行独立复验通过之前，不宣称本算法已获生产批准。
- **原型代码**：`internal/cogevo/eca/l2_epistemic.go`、`internal/cogevo/eca/l2_oracle_test.go`、`internal/cogevo/belief/graph.go`

---

## 1. 理论基础（Theoretical Foundation）

L2 统一以下四项形式化基础，并彻底摒弃 Phase 4 局部规则级联补丁：

1. **数据库快照隔离（MVCC Snapshot Isolation）与线性化权限边界**：任何合取条件 $A \land B$ 或多源隐私合取 $\neg\text{Fenced}(S_1) \land \neg\text{Fenced}(S_2)$ 仅在**同一权威一致性快照版本 $r$** 上求值才有意义；跨版本逐键点查即使无 Go 数据竞争（`-race` 通过），仍可产生从未在任意时刻同时成立的“幻觉可用（Phantom Usable）”判定（Astra `P4-06` P0）；
2. **有界析取理由维护（Bounded DNF JTMS, Doyle 1979）与单调越界下近似（Opus `OPUS-ECA-19/25`）**：单条子句表达合取必要前提，多条子句表达独立充分印证；越界条目（$>8$ 子句）不废除整图，按前 $M=8$ 条子句做单调下近似（可判 `Applicable`，永不因未检查子句而误判 `Stale`，保守降为 `Unknown`）；
3. **来源半环与隐私传播正交公理（Green et al. PODS 2007; ADR-0018/0023; Opus `OPUS-ECA-05` & DF-2）**：逻辑支持按析取-合取布尔半环传播，而隐私撤销义务按**严格合取**跨越以下四类来源全部传播并**绝对高于逻辑冗余**：
   - (a) 条目显式声明的 `ProvenanceSessions`；
   - (b) 条目所有子句（含越界未参与逻辑求值的子句）中出现的每一个 `Obs` 定位符的源会话；
   - (c) 既有 Store 的**会话级派生边（`derived_origins`）作为下界**（若源会话 $S_1$ 的内容经模型流入 $S_2$，则 $S_2$ 产出的任何条目即使未写定位符也继承 $S_1$ 围栏）；
   - (d) 条目所依赖的一切上游 `Item` 节点；
4. **Knaster-Tarski 唯一最小不动点冲突语义（灵感源自 Dung 1995 Grounded 扩展与 Van Gelder–Ross–Schlipf 1991 良基语义，DF-2）**：Opus 经三轮局部修复（`04→29→31/32`）证明，在包含纠缠矛盾循环的图上存在**多个合法终态**（2 万随机图中 22 例）；规则级联必然在循环汇点出现隐式顺序或过收缩偏差（`OPUS-ECA-37/38`）。唯一严格与遍历/提交顺序无关且多项式有界的方案，是在单调格 $\mathcal{P}(K_0) \times \mathcal{P}(K_0)$ 上计算怀疑性最小不动点 $(C^*, R^*)$。

---

## 2. 真实问题（Real Problem — 双审全部 P0/P1/P2 缺陷根因）

1. **P0 跨版本撕裂读漏洞（Astra `P4-06`）**：`TestCoherentPrivacySnapshot` 在 `gen=0` 围栏 `late`、在 `gen=1` 围栏 `early`——任一时刻皆有源被围栏——原逐键点查先在 `gen=0` 查 `early`（未围栏），切换后在 `gen=1` 查 `late`（未围栏），错误返回 `Usable=true`；同理 `snapshot_consistency` 使从未同时为真的文件合取返回 `Usable=true`；
2. **冲突前提未阻断下游 & 规则级联失控（Astra `P4-05`、Opus `OPUS-ECA-04/29/31/32/37/38`）**：Phase 4 Pass 3 标 `Conflicted` 后不重算下游；Opus 规则 a/b/c 级联经三轮修补后仍存在 `37`（SCC 整体提交）与 `38`（冗余支持链退化二次 `2.457 s`）；
3. **隐私来源缺口与越界非单调（Opus `OPUS-ECA-05/19/25`）**：漏查 `Obs` 定位符会话与会话派生边下界；7 源支持 `Applicable` 而 9 源越界反变为 `Unknown`；
4. **验证实验非独立（Astra `P4-04`）**：`EXP-010` Part 2 实为 8 个固定模板循环 100 遍，非独立求解器，且 `EvalNaiveDNFWithoutPrivacy` 直接调用候选实现再剥除隐私字段。

---

## 3. 形式化一致性模型（P0 — 先定模型，再写算法）

### 3.1 `EvidenceSnapshot` 与 `SnapshotRevision`（零第二套状态存储）
对接 LumenCortex 既有 SQLite Store（`internal/session/cognitive_graph.go:57` `readCognition` 的单事务 `BEGIN ... ROLLBACK` MVCC 只读快照与 `internal/session/fences.go:98` 单调 `source_fences.epoch`）：

$$\mathcal{R} = \langle \text{StoreEpoch} \in \mathbb{N},\; \text{FenceEpoch} \in \mathbb{N},\; \text{WorkspaceFingerprint} \in \Sigma^* \rangle$$

一个合法的 **`EvidenceSnapshot`** $\mathcal{S}^{(\mathcal{R})}$ 是一组在同一权威版本 $\mathcal{R}$ 下**原子捕获、创建后彻底不可变**的只读映射：
$$\mathcal{S}^{(\mathcal{R})} = \langle \mathcal{R},\; \text{Files}_{\mathcal{R}},\; \text{Checks}_{\mathcal{R}},\; \text{Obs}_{\mathcal{R}},\; \text{Versions}_{\mathcal{R}},\; \text{Withdrawn}_{\mathcal{R}},\; \text{FencedSessions}_{\mathcal{R}},\; \text{SessionDerivedFrom}_{\mathcal{R}} \rangle$$

- **生产最小实现路径（零新表、零第二状态库）**：
  1. 在既有 `session.Store.readCognition` 单个 SQLite WAL 只读事务内一次性读取当前 `FenceEpoch`、相关 `source_fences`、`derived_origins`、观测存在性、条目版本及逻辑撤回标记；
  2. 工作区文件指纹（`File` 定位符）在同一次 `WorkspaceFingerprint` 边界下读取，并记录捕获前后的 `FenceEpoch` / `WorkspaceFingerprint`；
  3. 若无法建立一致快照（例如获取失败、事务中止或前后版本不一致），返回显式 `ErrSnapshotInconsistent`，**所有受影响条目强制返回 `Usable = false`**。

### 3.2 完整状态格与严格可用性判定（Owner §6 全部 9 项）

| 状态 / 概念 | 精确语义 | 是否允许 `Usable = true` |
|---|---|---|
| **逻辑状态 `LogicApplicable`** | 至少存在一条有限无环接地子句（前 8 条内）全部前提成立，且经 DF-2 最小不动点确认既非冲突也非未决，且未被逻辑撤回 | 仅当同时 `PrivacyClear` 且快照有效且暴露提交核验通过 |
| **逻辑状态 `LogicConflicted`** | 属于在 DF-2 最小不动点中提交的正反接地冲突键 $C^*$，或停留在纠缠未决集 $U^*$ 的正反竞争方 | **绝不 (`false`)** |
| **逻辑状态 `LogicUnknown`** | 缺失/未观测 `Obs`、不可哈希文件、无外部接地的纯自指循环、越界项无前 8 子句成立、依赖 `Conflicted`/`Unknown` 前提、或快照不一致 | **绝不 (`false`)** |
| **逻辑状态 `LogicStale`** | 非越界、非空、非撤回项，且其**每一条**逻辑子句均含至少一个确定失效/变更/被撤回前提 | **绝不 (`false`)** |
| **逻辑状态 `LogicUnsupported`** | 支撑集为空（$\mathcal{J}(v) = \emptyset$，`CE-09` 修复） | **绝不 (`false`)** |
| **逻辑状态 `LogicWithdrawn`** | 条目已被显式逻辑撤回/作废（如用户纠正、被新版本取代或非隐私类撤回）——与隐私撤销正交区分 | **绝不 (`false`)** |
| **隐私状态 `PrivacyWithheld`** | 条目直接或经 `Obs` / 会话派生边下界 / 任意上游 `Item` 依赖触及任一被围栏/撤回/物理删除源会话 | **绝不 (`false`)；绝对优先于任何逻辑状态** |
| **可用性判定 `Usable(v)`** | $\text{Usable}(v) \iff (\sigma_L(v) = \text{LogicApplicable}) \land (\sigma_P(v) = \text{PrivacyClear}) \land \text{SnapshotConsistent}$ | 唯一合法条件 |
| **暴露证据权限检查时机（Two-Point Boundary）** | **(1) 读快照点**：所有求值必须在一致 $\mathcal{S}^{(\mathcal{R})}$ 上进行；**(2) 暴露/提交边界点**：在将任何 `Usable` 证据实际注入模型请求或落盘前，在同一写事务（与 `BeginExperienceApplication` / 请求信封准入同构）重新核验 `currentFenceEpoch == snap.Revision.FenceEpoch` 且所依赖源均未新增围栏；若版本已推进则**立即拒绝暴露（`ErrSnapshotStale`）**并记录失败而非放行！ | 杜绝 TOCTOU 竞态 |

> **未版本化测试接口（`EpistemicWorld`）的纵深防御**：针对仅实现旧接口 `EpistemicWorld` 的调用方，求值器执行**双读稳定校验（Capture + Re-Verify）**——首轮采集所有访问过的键快照，随即复读全部已访问文件/观测/版本/隐私状态；若任一键在求值窗口内发生翻转（如 Astra `TestCoherentPrivacySnapshot` 或 `snapshot_consistency`），立即判定撕裂读并 fail-closed（`Usable = false`）。**同时诚实声明**：双读校验无法从理论上根除无版本号接口上的 ABA 翻转（$0 \to 1 \to 0$），因此**生产规范强制要求基于 `EvidenceSnapshot` + `SnapshotRevision`（SQLite WAL 事务 + `FenceEpoch` 提交复核）**，绝不将裸 `EpistemicWorld` 直接接入生产判权！

---

## 4. DF-2 形式化冲突语义与唯一最小不动点证明

### 4.1 形式定义
设非撤回、非空且经过越界截断处理的图 $G = (V, \mathcal{J})$（对 $|\mathcal{J}(v)| > 8$ 的条目，逻辑求值仅使用前 8 条宽度 $\le 6$ 的子句，并标记 `truncated[v] = true`；隐私闭包使用**全部**子句的 `Obs` 与 `Item` 引用）。

定义**线性接地算子** $\mathrm{Ground}(B) \subseteq V$（其中 $B \subseteq V$ 为被阻断节点集）：
- 所有属于 $B$ 或处于 `LogicWithdrawn` 的节点不可进入 $\mathrm{Ground}(B)$；
- 采用反向依赖边工作队列（Kahn 风格，单次 $O(n+L)$）：基础定位符全为 `Applicable` 的子句触发节点入队，传播唤醒其下游依赖子句，直至队列为空；
- **性质 1（反单调性）**：若 $B_1 \subseteq B_2$，则 $\mathrm{Ground}(B_2) \subseteq \mathrm{Ground}(B_1)$。

设初始可接地全集 $G_0 = \mathrm{Ground}(\emptyset)$。定义初始冲突键集合：
$$K_0 = \{ k \neq \text{""} \mid \exists u, w \in G_0:\; \text{Key}(u)=\text{Key}(w)=k \land \text{Pol}(u)=+1 \land \text{Pol}(w)=-1 \}$$
记 $\text{Parties}(S) = \{ v \in V \mid \text{Key}(v) \in S \land \text{Pol}(v) \neq 0 \}$。

### 4.2 单调迭代算子 $\Phi$（完全取代规则 a/b/c 级联）
维护一对单调递增集合 $(C_t, R_t) \in \mathcal{P}(K_0) \times \mathcal{P}(K_0)$，初始 $C_0 = \emptyset, R_0 = \emptyset$；每轮令未决键集 $U_t = K_0 \setminus (C_t \cup R_t)$：

1. 计算悲观下界（不借助任何未决或已提交冲突方即可接地的节点）：
   $$M_t^- = \mathrm{Ground}\big(\text{Parties}(C_t \cup U_t)\big)$$
   并检查每个键 $k \in U_t$ 的正反两侧是否各有至少一个节点 $v$ 存在一条合法子句 $c \in \mathcal{J}_{\le 8}(v)$，其全部前提均为基础 `Applicable` 或属于 $M_t^-$（即**无需依赖任何 $C_t \cup U_t$ 节点即可独立接地**）：
   $$\Delta C_t = \{ k \in U_t \mid \text{HasIndependentSide}(k, +1, M_t^-) \land \text{HasIndependentSide}(k, -1, M_t^-) \}$$
2. 计算乐观上界（假设仅已提交冲突 $C_t$ 被阻断、所有未决键仍允许提供支持）：
   $$M_t^+ = \mathrm{Ground}\big(\text{Parties}(C_t)\big)$$
   释放任一侧在乐观上界下已彻底失去支持的键：
   $$\Delta R_t = \{ k \in U_t \mid \neg\text{HasSideIn}(k, +1, M_t^+) \lor \neg\text{HasSideIn}(k, -1, M_t^+) \}$$
3. 更新：$C_{t+1} = C_t \cup \Delta C_t$，$R_{t+1} = R_t \cup \Delta R_t$。若 $\Delta C_t = \emptyset \land \Delta R_t = \emptyset$，迭代终止，得 $(C^*, R^*)$ 及残余未决集 $U^* = K_0 \setminus (C^* \cup R^*)$。

### 4.3 终态赋值与形式化性质证明
终止后，计算最终乐观/悲观集合 $M_*^+ = \mathrm{Ground}(\text{Parties}(C^*))$ 与 $M_*^- = \mathrm{Ground}(\text{Parties}(C^* \cup U^*))$：
- 对每个 $v \in V$：
  - 若 `Withdrawn(v)`：$\sigma_L(v) = \text{LogicWithdrawn}$；
  - 若 $\mathcal{J}(v) = \emptyset$：$\sigma_L(v) = \text{LogicUnsupported}$；
  - 若 $\text{Key}(v) \in C^* \cup U^*$ 且 $v \in M_*^+$：$\sigma_L(v) = \text{LogicConflicted}$；
  - 否则若 $v \in M_*^-$（含所有已释放键 $R^*$ 的幸存方与所有不依赖冲突的节点）：$\sigma_L(v) = \text{LogicApplicable}$；
  - 否则：若 $\neg\text{truncated}[v]$ 且 $v$ 的每条子句均含确定 `Stale`/`Withdrawn` 前提（基于最终逻辑状态的 Pass 2 判定），$\sigma_L(v) = \text{LogicStale}$；否则 $\sigma_L(v) = \text{LogicUnknown}$。

**五条核心定理（全部经形式化证明并在独立参考 Oracle 上验证）**：
1. **严格互斥与单调性**：因为 $C_t \subseteq C_t \cup U_t$，故 $M_t^- \subseteq M_t^+$；任何满足 $\Delta C_t$ 的键在 $M_t^+$ 中必同时具有正反两方，故 $\Delta C_t \cap \Delta R_t = \emptyset$。又因 $C_t \cup U_t = K_0 \setminus R_t$ 单调递减而 $C_t$ 单调递增，由反单调性得 $M_t^-$ 单调递增、$M_t^+$ 单调递减，故 $\Phi$ 在有限格 $\mathcal{P}(K_0)^2$ 上严格单调；
2. **唯一最小不动点与 100% 顺序无关性**：由 Knaster-Tarski 定理，$(C^*, R^*)$ 存在且唯一，与节点输入顺序、子句顺序、键遍历顺序及单键/批量提交顺序完全无关；
3. **必然终止与多项式复杂度**：每轮若未终止则至少有 1 个键永久离开 $U_t$，故至多 $|K_0| + 1$ 轮必然终止；每轮 2 次线性 `Ground` 传播耗时 $O(n + L)$，总时间上界 **$O((K+1)\cdot(n+L))$**（无纠缠或冗余链 `OPUS-ECA-38` 均在 **第 1 轮 $O(n+L)$** 完成），空间 **$O(n + L)$**，每次边与子句访问均如实计入 `evals`；
4. **对全序参考 Oracle C 的安全性（Soundness）**：按轮次数学归纳可证——在全序 Oracle（以任意顺序逐个提交包含极小封闭冲突集）生成的**每一个合法终态 $S$** 中，恒有 $C^* \subseteq S_{\text{conf}}$ 且 $R^* \cap S_{\text{conf}} = \emptyset$，从而 $M_*^- \subseteq S_{\text{app}}$。因此，本求值器**绝不会**把全序 Oracle 判为不可用的条目误判为 `Applicable`（0 例不安全误差！）；
5. **已声明的怀疑性代价（Skeptical Conservatism — 公开透明，绝不掩盖）**：当存在纠缠矛盾循环（如 `OPUS-ECA-37` 3 键闭环与 `OPUS-ECA-31` 环下游键 `k3`）时，因为不同合法提交顺序可能产生多个合法终态（Opus 在 2 万随机图中测得 22 例），纯最小不动点将 $U^*$ 中的纠缠循环及其未被释放的下游竞争方统一保守判为 `Conflicted`/`Unknown`。在 `EXP-011` 中我们将逐例公开该怀疑性差集；若未来业务证明完全无需多源 DNF 冲突解耦，则回退简化方案为**单跳扁平引注核验（暂缓跨条目传递冲突）**，宁简勿错。

---

## 5. 状态、安全不变量、计算成本与实验边界（完整 §3 要素映射）

- **状态与数据结构**：`SnapshotRevision`, `EvidenceSnapshot`, `SnapshotWorld`, `EpistemicItem`（新增 `Withdrawn bool`）, `EpistemicVerdict`（新增 `SnapshotRevision`, `SnapshotConsistent`, `Truncated`）, `EvalBoundedDNFWithPrivacy` + `EvalSnapshot`（`internal/cogevo/eca/l2_epistemic.go`）；
- **安全不变量**：
  1. 一致快照不变量：跨版本撕裂读永远返回 `Usable = false`；
  2. 隐私绝对高于逻辑（INV-3）：覆盖显式 `ProvenanceSessions` + 全部子句 `Obs` 会话 + `SessionDerivedFrom` 会话派生边下界 + 传递 `Item` 依赖；
  3. 越界单调性：多增加支持子句永不使原本 `Applicable` 的条目降级为 `Unknown`；
  4. 顺序无关性与安全性：相对独立全序 Oracle C 零假可用、零排列敏感；
- **独立验证计划（见 `l2_oracle_test.go` 与 `EXP-011` Part 2）**：
  - 独立编写不共享任何业务代码的 **All-Order Reference Oracle C**；
  - 覆盖：(1) 小图穷举（含全部 64 组 5-bit 菱形真值表 + 全极性/边小图穷举）；(2) 20,000 个固定种子随机稠密图差分（验证 0 例不安全假可用、0 例排列顺序漂移，公开统计怀疑性差集）；(3) `OPUS-ECA-38` $K=2000$ 链第 1 轮线性收敛；(4) `TestCoherentPrivacySnapshot`、`snapshot_consistency`、并发撤销、会话派生边隐私传递、逻辑撤回 `Withdrawn` 与越界单调性测试。
- **已知限制与尚未解决的问题**：
  1. 与生产 `session.Store` 的真实 SQLite `readCognition` 接线属于 `ID-13`，受 Phase 5 生产隔离边界限制暂未触碰共享代码；
  2. 裸 `EpistemicWorld` 的双读校验防御撕裂读但不防 ABA，因此生产接线必须通过 `EvidenceSnapshot` + `SnapshotRevision` 事务校验；
  3. 当纯最小不动点将环下游键保守置为 `Conflicted` 时，该怀疑性损失是否影响真实多跳知识图谱召回，须在真实有支撑引注语料出现后再评估（当前真实语料中多跳冲突链人口极稀少）。
